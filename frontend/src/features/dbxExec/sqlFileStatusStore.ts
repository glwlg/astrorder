import { create } from 'zustand'
import type { Session } from '../../domain/types'
import { stripSqlLocationSuffix } from '../sidecar/sqlFormats'
import { buildWorkspaceScopeKey, type ProjectDatabaseIdentity } from './projectDbStore'
import type { PersistedRunbookStepState } from './runbookExtractor'

export const SQL_FILE_STATUS_STORAGE_KEY = 'astrorder:sql-file-exec-status:v1'
export const MAX_PERSISTED_SQL_FILE_ENTRIES = 500

export interface SqlFileStatusRecord extends PersistedRunbookStepState {
  status: 'succeeded' | 'failed'
  targetId: string
  canonicalFileKey: string
  sourcePath?: string
  /** Filesystem mtime (Unix ms) of the SQL file at the time this execution/check occurred. */
  fileMtimeMs?: number
  updatedAt: number
}

export type SqlFileStatusMap = Record<string, SqlFileStatusRecord>
export type SqlFileMtimeMap = Record<string, number>

export const EMPTY_SQL_FILE_STATUSES: SqlFileStatusMap = Object.freeze({})
export const EMPTY_SQL_FILE_MTIMES: SqlFileMtimeMap = Object.freeze({})

export interface SqlFileStatusEvaluation {
  effectiveRecord: SqlFileStatusRecord | undefined
  isStale: boolean
  previousRecord?: SqlFileStatusRecord
}

export function buildSqlFileMtimeKey(scopeKey: string, canonicalFileKey: string): string {
  const safeScope = scopeKey || 'global'
  return `${safeScope}\u0000${canonicalFileKey}`
}

/**
 * Evaluates whether a persisted SQL file execution record still applies to the file currently on disk
 * by matching canonical path + file modification time (`fileMtimeMs`).
 *
 * - Records with `fileMtimeMs`: must match the current disk `mtime` exactly (catches edits, reverts, and branch switches).
 * - Legacy records without `fileMtimeMs`: invalidated if the file's disk `mtime` is newer than `completedAt`/`updatedAt`.
 */
export function evaluateSqlFileStatus(
  record: SqlFileStatusRecord | undefined,
  currentFileMtimeMs: number | undefined,
): SqlFileStatusEvaluation {
  if (!record) {
    return { effectiveRecord: undefined, isStale: false }
  }
  if (
    typeof currentFileMtimeMs !== 'number' ||
    !Number.isFinite(currentFileMtimeMs) ||
    currentFileMtimeMs <= 0
  ) {
    return { effectiveRecord: record, isStale: false }
  }
  if (
    typeof record.fileMtimeMs === 'number' &&
    Number.isFinite(record.fileMtimeMs) &&
    record.fileMtimeMs > 0
  ) {
    if (record.fileMtimeMs === currentFileMtimeMs) {
      return { effectiveRecord: record, isStale: false }
    }
    return { effectiveRecord: undefined, isStale: true, previousRecord: record }
  }
  // Legacy record persisted prior to fileMtimeMs tracking: invalidate if file changed after execution.
  const executedAt = record.completedAt ?? record.updatedAt ?? 0
  if (executedAt > 0 && currentFileMtimeMs > executedAt) {
    return { effectiveRecord: undefined, isStale: true, previousRecord: record }
  }
  return { effectiveRecord: record, isStale: false }
}

export function formatSqlFileMtimeLabel(mtimeMs?: number): string {
  if (typeof mtimeMs !== 'number' || !Number.isFinite(mtimeMs) || mtimeMs <= 0) return ''
  const d = new Date(mtimeMs)
  if (Number.isNaN(d.getTime())) return ''
  const pad = (n: number) => String(n).padStart(2, '0')
  return `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())} ${pad(d.getHours())}:${pad(d.getMinutes())}:${pad(d.getSeconds())}`
}

export interface CanonicalSqlFileKeyInput {
  sourcePath?: string | null
  displayPath?: string | null
  workspaceRoots?: ReadonlyArray<string | null | undefined>
  resolvedPaths?: Record<string, string> | null
}

function isWindowsStylePath(path: string): boolean {
  return /^[a-zA-Z]:\//.test(path) || path.startsWith('//')
}

function isAbsoluteLocalPath(path: string): boolean {
  const trimmed = path.trim()
  if (!trimmed || /^\/api\//i.test(trimmed)) return false
  return /^[a-zA-Z]:[/\\]/.test(trimmed) || trimmed.startsWith('/') || trimmed.startsWith('\\\\')
}

function normalizePathForKey(raw: string): string {
  const cleaned = stripSqlLocationSuffix(raw).trim()
  if (!cleaned) return ''
  const slash = cleaned.replace(/\\/g, '/')
  const isUnc = slash.startsWith('//')
  const collapsed = isUnc
    ? `//${slash.slice(2).replace(/\/{2,}/g, '/')}`
    : slash.replace(/\/{2,}/g, '/')
  const trimmed = collapsed.length > 1 ? collapsed.replace(/\/+$/, '') : collapsed
  return isWindowsStylePath(trimmed) ? trimmed.toLowerCase() : trimmed
}

function normalizeRelativeDisplayPath(raw: string, caseInsensitive: boolean): string {
  const cleaned = stripSqlLocationSuffix(raw).trim()
  if (!cleaned) return ''
  const slash = cleaned
    .replace(/\\/g, '/')
    .replace(/\/{2,}/g, '/')
    .replace(/^\.\//, '')
    .replace(/\/+$/, '')
  return caseInsensitive ? slash.toLowerCase() : slash
}

function splitParentAndBase(normPath: string): { parent: string; base: string } {
  const idx = normPath.lastIndexOf('/')
  if (idx <= 0) return { parent: '', base: normPath.replace(/^\/+/, '') }
  return {
    parent: normPath.slice(0, idx),
    base: normPath.slice(idx + 1),
  }
}

function matchesWorkspaceBasenamePrefix(dirName: string, workspaceBase: string): boolean {
  const baseLower = workspaceBase.toLowerCase()
  if (baseLower.length < 3) return false
  const dirLower = dirName.toLowerCase()
  return (
    dirLower === baseLower ||
    dirLower.startsWith(`${baseLower}-`) ||
    dirLower.startsWith(`${baseLower}_`) ||
    dirLower.startsWith(`${baseLower}.`)
  )
}

function isLikelyWorktreeOrCloneRoot(prefix: string, normalizedRoots: string[]): boolean {
  if (!prefix) return false
  if (
    /^\/(?:tmp|private\/tmp|var\/tmp)(?:\/|$)/i.test(prefix) ||
    /^[a-z]:\/(?:users\/[^/]+\/appdata\/local\/temp|windows\/temp|temp|tmp)(?:\/|$)/i.test(prefix)
  ) {
    return true
  }
  if (/(?:^|\/)(?:\.worktrees|\.git\/worktrees|worktrees)(?:\/|$)/i.test(prefix)) {
    return true
  }
  const { parent: prefixParent, base: prefixBase } = splitParentAndBase(prefix)
  if (!prefixBase) return false
  for (const root of normalizedRoots) {
    const { parent: rootParent, base: rootBase } = splitParentAndBase(root)
    if (!rootBase) continue
    if (matchesWorkspaceBasenamePrefix(prefixBase, rootBase)) {
      return true
    }
    if (
      prefixParent &&
      rootParent &&
      prefixParent.toLowerCase() === rootParent.toLowerCase() &&
      prefixBase.toLowerCase().startsWith(rootBase.toLowerCase())
    ) {
      return true
    }
  }
  return false
}

export function collectSqlWorkspaceRoots(
  session?: Pick<Session, 'workspace' | 'worktree_root_workspace'> | null,
  shadowWorktreePaths?: ReadonlyArray<string | null | undefined>,
): string[] {
  const seen = new Set<string>()
  const out: string[] = []
  const candidates = [
    session?.workspace,
    session?.worktree_root_workspace,
    ...(shadowWorktreePaths || []),
  ]
  for (const raw of candidates) {
    if (!raw) continue
    const norm = normalizePathForKey(raw)
    if (!norm || norm === '/' || seen.has(norm)) continue
    seen.add(norm)
    out.push(norm)
  }
  // Longest first so nested worktree roots match before their parent repo root.
  out.sort((a, b) => b.length - a.length)
  return out
}

export function resolveSqlFileScopeKey(
  identity?: ProjectDatabaseIdentity | null,
  session?: Pick<Session, 'id' | 'workspace' | 'worktree_root_workspace' | 'connection_id' | 'source_id'> | null,
): string {
  if (identity?.workspaceKey) return identity.workspaceKey
  const ws = session?.worktree_root_workspace || session?.workspace
  if (ws) {
    const wsKey = buildWorkspaceScopeKey(ws, session?.connection_id, session?.source_id)
    if (wsKey) return wsKey
  }
  if (identity?.projectKey) return identity.projectKey
  if (session?.id) return `session:${session.id}`
  return 'global'
}

/**
 * Resolves a canonical SQL file identifier so the same logical SQL file shares execution status
 * across repeated messages, worktrees, and isolated shadow clones, while never colliding files
 * with the same basename in different directories or external repos.
 */
export function resolveCanonicalSqlFileKey(input: CanonicalSqlFileKeyInput): string {
  const rawSource = (input.sourcePath || '').trim()
  const rawDisplay = (input.displayPath || '').trim()

  const normSource = normalizePathForKey(rawSource)
  const sourceIsWin = isWindowsStylePath(normSource)

  const normalizedRoots: string[] = []
  if (input.workspaceRoots?.length) {
    const seen = new Set<string>()
    for (const raw of input.workspaceRoots) {
      if (!raw) continue
      const norm = normalizePathForKey(raw)
      if (!norm || norm === '/' || seen.has(norm)) continue
      seen.add(norm)
      normalizedRoots.push(norm)
    }
    normalizedRoots.sort((a, b) => b.length - a.length)
  }

  // 1. Reverse-lookup in backend `resolved_paths` map (relative repo path -> worktree/shadow abs path).
  if (normSource && input.resolvedPaths) {
    for (const [relKey, absTarget] of Object.entries(input.resolvedPaths)) {
      if (!relKey || !absTarget || isAbsoluteLocalPath(relKey)) continue
      if (normalizePathForKey(absTarget) === normSource) {
        const cleanRel = normalizeRelativeDisplayPath(relKey, sourceIsWin)
        if (cleanRel && !cleanRel.startsWith('..')) {
          return `rel:${cleanRel}`
        }
      }
    }
  }

  // 2. Strip known workspace / worktree / shadow-checkout root prefixes.
  if (normSource) {
    for (const root of normalizedRoots) {
      const rootPrefix = `${root}/`
      const matched = sourceIsWin
        ? normSource.startsWith(rootPrefix.toLowerCase())
        : normSource.startsWith(rootPrefix)
      if (matched) {
        let rel = normSource.slice(rootPrefix.length)
        rel = rel.replace(/^(?:\.worktrees|\.git\/worktrees)\/[^/]+\//i, '')
        if (rel) {
          return `rel:${rel}`
        }
      }
    }
  }

  // 3. Match relative displayPath suffix when sourcePath lives inside a temp/worktree/isolated clone.
  if (normSource && rawDisplay && !isAbsoluteLocalPath(rawDisplay)) {
    const normDisplay = normalizeRelativeDisplayPath(rawDisplay, sourceIsWin)
    if (normDisplay && !normDisplay.startsWith('..') && normDisplay.includes('/')) {
      const suffix = `/${normDisplay}`
      if (normSource.endsWith(suffix)) {
        const prefix = normSource.slice(0, normSource.length - suffix.length)
        if (isLikelyWorktreeOrCloneRoot(prefix, normalizedRoots)) {
          return `rel:${normDisplay}`
        }
      }
    }
  }

  // 4. Handle bare isolated temp clone path (e.g. `/tmp/opscore-relay-hardening/backend/migrations/...`)
  //    even when no relative displayPath hint was passed (such as right-click context menu runs).
  if (normSource && normalizedRoots.length > 0) {
    const tmpMatch =
      normSource.match(/^\/(?:tmp|private\/tmp|var\/tmp)\/([^/]+)\/(.+)$/i) ||
      normSource.match(
        /^[a-z]:\/(?:users\/[^/]+\/appdata\/local\/temp|windows\/temp|temp|tmp)\/([^/]+)\/(.+)$/i,
      )
    if (tmpMatch) {
      const cloneDir = tmpMatch[1]
      const rest = tmpMatch[2]
      if (rest.includes('/')) {
        for (const root of normalizedRoots) {
          const { base: rootBase } = splitParentAndBase(root)
          if (rootBase && matchesWorkspaceBasenamePrefix(cloneDir, rootBase)) {
            return `rel:${rest}`
          }
        }
      }
    }
  }

  // 5. Already-relative path (or missing sourcePath with relative displayPath).
  if (normSource && !isAbsoluteLocalPath(rawSource)) {
    return `rel:${normalizeRelativeDisplayPath(rawSource, false)}`
  }
  if (!normSource && rawDisplay) {
    if (isAbsoluteLocalPath(rawDisplay)) {
      return `abs:${normalizePathForKey(rawDisplay)}`
    }
    return `rel:${normalizeRelativeDisplayPath(rawDisplay, false)}`
  }

  // 6. External absolute path outside workspace & clones.
  return normSource ? `abs:${normSource}` : ''
}

export function buildSqlFileStatusEntryKey(
  scopeKey: string,
  targetId: string | null | undefined,
  canonicalFileKey: string,
): string {
  const safeScope = scopeKey || 'global'
  const safeTarget = targetId || '__unbound__'
  return `${safeScope}\u0000${safeTarget}\u0000${canonicalFileKey}`
}

function pruneEntries(entries: SqlFileStatusMap): SqlFileStatusMap {
  const keys = Object.keys(entries)
  if (keys.length <= MAX_PERSISTED_SQL_FILE_ENTRIES) return entries
  const sorted = keys
    .map((key) => ({ key, ts: entries[key]?.updatedAt || entries[key]?.completedAt || 0 }))
    .sort((a, b) => b.ts - a.ts)
    .slice(0, MAX_PERSISTED_SQL_FILE_ENTRIES)
  const pruned: SqlFileStatusMap = {}
  for (const item of sorted) {
    pruned[item.key] = entries[item.key]
  }
  return pruned
}

export function loadPersistedSqlFileStatuses(): SqlFileStatusMap {
  if (typeof window === 'undefined' || !window.localStorage) return {}
  try {
    const raw = window.localStorage.getItem(SQL_FILE_STATUS_STORAGE_KEY)
    if (!raw) return {}
    const parsed = JSON.parse(raw)
    if (!parsed || typeof parsed !== 'object' || Array.isArray(parsed)) return {}
    const out: SqlFileStatusMap = {}
    for (const [key, value] of Object.entries(parsed as Record<string, unknown>)) {
      if (!value || typeof value !== 'object' || Array.isArray(value)) continue
      const rec = value as Partial<SqlFileStatusRecord>
      if (rec.status !== 'succeeded' && rec.status !== 'failed') continue
      out[key] = {
        ...rec,
        status: rec.status,
        targetId: typeof rec.targetId === 'string' ? rec.targetId : '__unbound__',
        canonicalFileKey: typeof rec.canonicalFileKey === 'string' ? rec.canonicalFileKey : '',
        fileMtimeMs:
          typeof rec.fileMtimeMs === 'number' && Number.isFinite(rec.fileMtimeMs) && rec.fileMtimeMs > 0
            ? rec.fileMtimeMs
            : undefined,
        updatedAt: typeof rec.updatedAt === 'number' ? rec.updatedAt : rec.completedAt || 0,
      }
    }
    return pruneEntries(out)
  } catch {
    return {}
  }
}

function savePersistedSqlFileStatuses(entries: SqlFileStatusMap): void {
  if (typeof window === 'undefined' || !window.localStorage) return
  try {
    if (Object.keys(entries).length === 0) {
      window.localStorage.removeItem(SQL_FILE_STATUS_STORAGE_KEY)
      return
    }
    window.localStorage.setItem(SQL_FILE_STATUS_STORAGE_KEY, JSON.stringify(entries))
  } catch {
    // Ignore storage quota or private-mode errors.
  }
}

interface SqlFileStatusStoreState {
  entries: SqlFileStatusMap
  observedMtimes: SqlFileMtimeMap
  setFileStatus: (
    scopeKey: string,
    targetId: string | null | undefined,
    canonicalFileKey: string,
    record: Omit<SqlFileStatusRecord, 'targetId' | 'canonicalFileKey' | 'updatedAt'> & {
      updatedAt?: number
    },
  ) => void
  setObservedFileMtimes: (scopeKey: string, mtimesByCanonicalKey: Record<string, number>) => void
  clearFileStatus: (
    scopeKey: string,
    targetId: string | null | undefined,
    canonicalFileKey: string,
  ) => void
  clearFileStatuses: (
    scopeKey: string,
    targetId: string | null | undefined,
    canonicalFileKeys: ReadonlyArray<string>,
  ) => void
  reloadFromStorage: () => void
  resetAll: () => void
}

export const useSqlFileStatusStore = create<SqlFileStatusStoreState>((set) => ({
  entries: loadPersistedSqlFileStatuses(),
  observedMtimes: {},

  setFileStatus: (scopeKey, targetId, canonicalFileKey, record) => {
    if (!canonicalFileKey) return
    const safeTarget = targetId || '__unbound__'
    const entryKey = buildSqlFileStatusEntryKey(scopeKey, safeTarget, canonicalFileKey)
    const now = record.updatedAt ?? record.completedAt ?? Date.now()
    const validMtime =
      typeof record.fileMtimeMs === 'number' &&
      Number.isFinite(record.fileMtimeMs) &&
      record.fileMtimeMs > 0
        ? record.fileMtimeMs
        : undefined
    const fullRecord: SqlFileStatusRecord = {
      ...record,
      targetId: safeTarget,
      canonicalFileKey,
      fileMtimeMs: validMtime,
      completedAt: record.completedAt ?? now,
      updatedAt: now,
    }
    set((state) => {
      const next = pruneEntries({
        ...state.entries,
        [entryKey]: fullRecord,
      })
      savePersistedSqlFileStatuses(next)
      if (validMtime !== undefined) {
        const mtimeKey = buildSqlFileMtimeKey(scopeKey, canonicalFileKey)
        if (state.observedMtimes[mtimeKey] !== validMtime) {
          return {
            entries: next,
            observedMtimes: {
              ...state.observedMtimes,
              [mtimeKey]: validMtime,
            },
          }
        }
      }
      return { entries: next }
    })
  },

  setObservedFileMtimes: (scopeKey, mtimesByCanonicalKey) => {
    const keys = Object.keys(mtimesByCanonicalKey)
    if (keys.length === 0) return
    set((state) => {
      let changed = false
      let next = state.observedMtimes
      for (const canonicalKey of keys) {
        if (!canonicalKey) continue
        const mtime = mtimesByCanonicalKey[canonicalKey]
        if (typeof mtime !== 'number' || !Number.isFinite(mtime) || mtime <= 0) continue
        const mtimeKey = buildSqlFileMtimeKey(scopeKey, canonicalKey)
        if (next[mtimeKey] !== mtime) {
          if (!changed) {
            next = { ...state.observedMtimes }
            changed = true
          }
          next[mtimeKey] = mtime
        }
      }
      return changed ? { observedMtimes: next } : state
    })
  },

  clearFileStatus: (scopeKey, targetId, canonicalFileKey) => {
    if (!canonicalFileKey) return
    const entryKey = buildSqlFileStatusEntryKey(scopeKey, targetId, canonicalFileKey)
    set((state) => {
      if (!(entryKey in state.entries)) return state
      const next = { ...state.entries }
      delete next[entryKey]
      savePersistedSqlFileStatuses(next)
      return { entries: next }
    })
  },

  clearFileStatuses: (scopeKey, targetId, canonicalFileKeys) => {
    if (canonicalFileKeys.length === 0) return
    set((state) => {
      let changed = false
      const next = { ...state.entries }
      for (const fileKey of canonicalFileKeys) {
        if (!fileKey) continue
        const entryKey = buildSqlFileStatusEntryKey(scopeKey, targetId, fileKey)
        if (entryKey in next) {
          delete next[entryKey]
          changed = true
        }
      }
      if (!changed) return state
      savePersistedSqlFileStatuses(next)
      return { entries: next }
    })
  },

  reloadFromStorage: () => {
    set({ entries: loadPersistedSqlFileStatuses() })
  },

  resetAll: () => {
    savePersistedSqlFileStatuses({})
    set({ entries: {}, observedMtimes: {} })
  },
}))

if (typeof window !== 'undefined' && typeof window.addEventListener === 'function') {
  window.addEventListener('storage', (event) => {
    if (event.key === SQL_FILE_STATUS_STORAGE_KEY || event.key === null) {
      useSqlFileStatusStore.getState().reloadFromStorage()
    }
  })
}
