import { createContext, useCallback, useEffect, useMemo, useRef, useState } from 'react'
import type { GitWorktreeEntry, Message, Session } from '../../domain/types'
import { useGitWorktrees } from '../../hooks/useGitWorktrees'

const STORAGE_KEY = 'astrorder:active-worktree-view:v1'
const MAX_SCANNED_MESSAGES = 200
const MAX_SHADOW_CANDIDATES = 12
const MAX_RESOLVED_PATH_HINTS_PER_SESSION = 16
const MAX_RESOLVED_PATH_SESSIONS = 32

/**
 * Exposes verified linked worktree / isolated clone paths discovered for the current
 * session so descendant MarkdownContent blocks can re-resolve relative paths once
 * backend shadow-checkout verification completes.
 */
export const ShadowWorktreesContext = createContext<string[]>([])

const IGNORED_TEMP_PREFIXES = [
  '.',
  'systemd-private-',
  'v8-compile-cache',
  'xdg-',
  'npm-',
  'uv-',
  'pip-',
  'go-build',
  'pulse-',
  'ssh-',
  'tmux-',
  'hsperfdata_',
  'snap-private-tmp',
]

const NON_DIR_FILE_EXT_RE = /\.(?:log|txt|json|ya?ml|lock|png|jpe?g|webp|gif|svg|pdf|zip|tar|gz|tgz|sql|sh|bash|py|go|tsx?|jsx?|md|csv|tsv|tmp|pid|sock|err|out|html|css|xml|ini|env|exe|dll|so|dylib)$/i

export function normalizeWorktreePath(raw?: string | null): string {
  const trimmed = (raw || '').trim()
  if (!trimmed) return ''
  let normalized = trimmed.replace(/\\/g, '/')
  while (normalized.length > 1 && normalized.endsWith('/')) {
    if (/^[a-zA-Z]:\/$/.test(normalized)) break
    normalized = normalized.slice(0, -1)
  }
  if (/^[a-zA-Z]:\//.test(normalized)) {
    normalized = normalized.toLowerCase()
  }
  return normalized
}

function normalizeFsPath(raw?: string | null): string {
  return normalizeWorktreePath(raw)
}

export function sameWorktreePath(a?: string | null, b?: string | null): boolean {
  const na = normalizeFsPath(a)
  const nb = normalizeFsPath(b)
  return Boolean(na && nb && na === nb)
}

function isLeftPathBoundaryAt(haystack: string, idx: number, needle: string): boolean {
  if (idx <= 0) return true
  const ch = haystack[idx - 1]
  if (!/[A-Za-z0-9_.\-/\\]/.test(ch)) return true
  const prefix = haystack.slice(Math.max(0, idx - 18), idx).toLowerCase()
  // Allow Markdown file:// URL links such as `file:///tmp/repo-wt/a.sql` or `file:///C:/Temp/repo-wt/a.sql`
  if (needle.startsWith('/') && (prefix.endsWith('file://') || prefix.endsWith('file://localhost'))) {
    return true
  }
  if (/^[a-z]:\//i.test(needle) && (prefix.endsWith('file:///') || prefix.endsWith('file://localhost/'))) {
    return true
  }
  return false
}

function isRightPathBoundary(ch: string | undefined): boolean {
  if (!ch) return true
  return !/[A-Za-z0-9_.-]/.test(ch)
}

function findLastPathMentionIndex(haystack: string, needle: string): number {
  if (!needle || !haystack) return -1
  let searchFrom = haystack.length
  while (searchFrom >= needle.length) {
    const idx = haystack.lastIndexOf(needle, searchFrom - needle.length)
    if (idx === -1) return -1
    const right = idx + needle.length < haystack.length ? haystack[idx + needle.length] : undefined
    if (isLeftPathBoundaryAt(haystack, idx, needle) && isRightPathBoundary(right)) {
      return idx
    }
    searchFrom = idx + needle.length - 1
  }
  return -1
}

function worktreeSearchNeedles(normPath: string): string[] {
  const needles = [normPath]
  if (normPath.startsWith('/private/tmp/')) {
    needles.push(`/tmp/${normPath.slice('/private/tmp/'.length)}`)
  } else if (normPath.startsWith('/tmp/')) {
    needles.push(`/private/tmp/${normPath.slice('/tmp/'.length)}`)
  }
  return needles
}

const messageSearchTextCache = new WeakMap<Message, string>()
const messageShadowCandidatesCache = new WeakMap<Message, string[]>()

function extractMessageSearchText(msg: Message): string {
  const cached = messageSearchTextCache.get(msg)
  if (cached !== undefined) return cached
  const parts: string[] = []
  if (msg.text) parts.push(msg.text)
  if (msg.tool) {
    try {
      parts.push(JSON.stringify(msg.tool))
    } catch {
      // ignore unserializable tool payload
    }
  }
  // Collapse JSON-escaped backslashes (`\\` -> `/`) so Windows paths inside tool JSON still match
  const text = parts.join('\n').replace(/\\+/g, '/')
  messageSearchTextCache.set(msg, text)
  return text
}

function extractMessageRawShadowCandidates(msg: Message): string[] {
  const cached = messageShadowCandidatesCache.get(msg)
  if (cached !== undefined) return cached
  const haystack = extractMessageSearchText(msg)
  if (!haystack) {
    messageShadowCandidatesCache.set(msg, [])
    return []
  }
  const found: string[] = []
  const seen = new Set<string>()
  extractCandidateShadowCheckoutPathsFromText(haystack, null, found, seen)
  messageShadowCandidatesCache.set(msg, found)
  return found
}

function shouldIgnoreTempLeaf(leaf: string, followedBySlash: boolean): boolean {
  const lower = leaf.toLowerCase()
  if (!leaf || leaf.length < 2) return true
  if (IGNORED_TEMP_PREFIXES.some((prefix) => lower.startsWith(prefix))) return true
  if (!followedBySlash && NON_DIR_FILE_EXT_RE.test(lower)) return true
  return false
}

function extractCandidateShadowCheckoutPathsFromText(
  haystack: string,
  currentWorkspace: string | null | undefined,
  candidates: string[],
  seen: Set<string>,
): void {
  if (!haystack || candidates.length >= MAX_SHADOW_CANDIDATES) return
  const pushCandidate = (rawPath: string) => {
    const norm = normalizeFsPath(rawPath)
    if (!norm || sameWorktreePath(norm, currentWorkspace) || seen.has(norm)) return
    seen.add(norm)
    candidates.push(rawPath.replace(/\/+$/, ''))
  }

  const posixTempRe = /(?:^|[^A-Za-z0-9_.-])((?:\/(?:tmp|var\/tmp|private\/tmp))\/([A-Za-z0-9][A-Za-z0-9._-]{1,80}))(?=$|[/"'`)\s,;:>\]}])/g
  const posixWorktreeRe = /(?:^|[^A-Za-z0-9_.-])(\/(?:[A-Za-z0-9._-]+\/)+?(?:[A-Za-z0-9._-]+-worktrees|\.?worktrees)\/[A-Za-z0-9._-]+)(?=$|[/"'`)\s,;:>\]}])/g
  const winTempOrWorktreeRe = /(?:^|[^A-Za-z0-9_.-])([a-zA-Z]:\/(?:[^/\s"'`<>|]+\/)*(?:Temp|tmp|[^/\s"'`<>|]+-worktrees|\.?worktrees)\/([A-Za-z0-9][A-Za-z0-9._-]{1,80}))(?=$|[/"'`)\s,;:>\]}])/gi

  for (const match of haystack.matchAll(posixTempRe)) {
    const full = match[1]
    const leaf = match[2]
    const endPos = (match.index ?? 0) + match[0].length
    const followedBySlash = haystack[endPos] === '/'
    if (shouldIgnoreTempLeaf(leaf, followedBySlash)) continue
    pushCandidate(full)
    if (candidates.length >= MAX_SHADOW_CANDIDATES) return
  }

  for (const match of haystack.matchAll(posixWorktreeRe)) {
    pushCandidate(match[1])
    if (candidates.length >= MAX_SHADOW_CANDIDATES) return
  }

  for (const match of haystack.matchAll(winTempOrWorktreeRe)) {
    const full = match[1]
    const leaf = match[2]
    const endPos = (match.index ?? 0) + match[0].length
    const followedBySlash = haystack[endPos] === '/'
    if (shouldIgnoreTempLeaf(leaf, followedBySlash)) continue
    pushCandidate(full)
    if (candidates.length >= MAX_SHADOW_CANDIDATES) return
  }
}

/**
 * Extracts candidate external checkout root directories (e.g. `/tmp/opscore-jobscheduler`,
 * `/repo-worktrees/feat-x`, `C:/Users/.../Temp/repo-fix`) referenced in recent messages/tools
 * so the backend can verify whether they are linked worktrees or same-repo isolated clones.
 */
export function extractCandidateShadowCheckoutPaths(
  messages: Message[],
  currentWorkspace?: string | null,
  extraResolvedPaths?: readonly string[],
): string[] {
  const candidates: string[] = []
  const seen = new Set<string>()

  const start = Math.max(0, messages.length - MAX_SCANNED_MESSAGES)
  for (let i = messages.length - 1; i >= start && candidates.length < MAX_SHADOW_CANDIDATES; i -= 1) {
    const rawCandidates = extractMessageRawShadowCandidates(messages[i])
    for (const rawPath of rawCandidates) {
      const norm = normalizeFsPath(rawPath)
      if (!norm || sameWorktreePath(norm, currentWorkspace) || seen.has(norm)) continue
      seen.add(norm)
      candidates.push(rawPath)
      if (candidates.length >= MAX_SHADOW_CANDIDATES) break
    }
  }

  if (extraResolvedPaths?.length && candidates.length < MAX_SHADOW_CANDIDATES) {
    for (let i = extraResolvedPaths.length - 1; i >= 0 && candidates.length < MAX_SHADOW_CANDIDATES; i -= 1) {
      const normalized = (extraResolvedPaths[i] || '').replace(/\\+/g, '/')
      if (!normalized) continue
      extractCandidateShadowCheckoutPathsFromText(normalized, currentWorkspace, candidates, seen)
    }
  }
  return candidates
}

/**
 * Matches backend-verified resolved file paths (returned by `/api/v1/files/exists` via
 * `resolved_paths`) against active linked worktrees / isolated clones as a secondary signal
 * when recent messages only cite relative paths (e.g. `backend/migrations/.../011.sql`).
 */
export function detectWorktreeFromResolvedPaths(
  resolvedPaths: readonly string[],
  worktrees: GitWorktreeEntry[],
  currentWorkspace?: string | null,
): GitWorktreeEntry | null {
  if (!resolvedPaths.length || !worktrees.length) return null
  const linked = worktrees
    .filter((wt) => !wt.bare && !wt.prunable && Boolean(wt.path) && !sameWorktreePath(wt.path, currentWorkspace))
    .map((wt) => {
      const norm = normalizeFsPath(wt.path)
      return {
        entry: wt,
        needles: worktreeSearchNeedles(norm),
        caseInsensitive: /^[a-zA-Z]:[\\/]/.test(wt.path),
      }
    })
    .filter((item) => item.needles[0].length >= 2)
    .sort((a, b) => b.needles[0].length - a.needles[0].length)

  if (!linked.length) return null

  for (let i = resolvedPaths.length - 1; i >= 0; i -= 1) {
    const normResolved = normalizeFsPath(resolvedPaths[i])
    if (!normResolved) continue
    const lowerResolved = normResolved.toLowerCase()

    let bestEntry: GitWorktreeEntry | null = null
    let bestLen = -1
    for (const item of linked) {
      const target = item.caseInsensitive ? lowerResolved : normResolved
      for (const rawNeedle of item.needles) {
        const needle = item.caseInsensitive ? rawNeedle.toLowerCase() : rawNeedle
        if (target === needle || target.startsWith(`${needle}/`)) {
          if (needle.length > bestLen) {
            bestEntry = item.entry
            bestLen = needle.length
          }
        }
      }
    }
    if (bestEntry) return bestEntry
  }
  return null
}

/**
 * Detects whether the Agent is actively operating inside a registered linked Git worktree
 * or verified same-repo isolated clone by matching paths referenced in recent messages/tool payloads.
 * Only active (non-bare, non-prunable) checkouts distinct from `currentWorkspace` match.
 */
export function detectActiveShadowWorktree(
  messages: Message[],
  worktrees: GitWorktreeEntry[],
  currentWorkspace?: string | null,
  extraResolvedPaths?: readonly string[],
): GitWorktreeEntry | null {
  const linked = worktrees
    .filter((wt) => !wt.bare && !wt.prunable && Boolean(wt.path) && !sameWorktreePath(wt.path, currentWorkspace))
    .map((wt) => {
      const norm = normalizeFsPath(wt.path)
      return {
        entry: wt,
        norm,
        needles: worktreeSearchNeedles(norm),
        caseInsensitive: /^[a-zA-Z]:[\\/]/.test(wt.path),
      }
    })
    .filter((item) => item.norm.length >= 2)
    .sort((a, b) => b.norm.length - a.norm.length)

  if (!linked.length) return null

  const start = Math.max(0, messages.length - MAX_SCANNED_MESSAGES)
  for (let i = messages.length - 1; i >= start; i -= 1) {
    const rawHaystack = extractMessageSearchText(messages[i])
    if (!rawHaystack) continue
    let lowerHaystack: string | null = null

    let bestEntry: GitWorktreeEntry | null = null
    let bestIndex = -1
    let bestLen = -1

    for (const item of linked) {
      let haystack = rawHaystack
      if (item.caseInsensitive) {
        if (lowerHaystack === null) lowerHaystack = rawHaystack.toLowerCase()
        haystack = lowerHaystack
      }
      for (const rawNeedle of item.needles) {
        const needle = item.caseInsensitive ? rawNeedle.toLowerCase() : rawNeedle
        const idx = findLastPathMentionIndex(haystack, needle)
        if (idx === -1) continue
        if (idx > bestIndex || (idx === bestIndex && needle.length > bestLen)) {
          bestEntry = item.entry
          bestIndex = idx
          bestLen = needle.length
        }
      }
    }

    if (bestEntry) return bestEntry
  }

  if (extraResolvedPaths?.length) {
    return detectWorktreeFromResolvedPaths(extraResolvedPaths, worktrees, currentWorkspace)
  }
  return null
}

const DEFAULT_RECENT_OCCUPANCY_WINDOW_MS = 60 * 60 * 1000
const MANAGED_WORKTREE_RE = /^(.+?)\/\.worktrees\/[^/]+$/i

const overrideListeners = new Set<() => void>()
const optimisticWorktreeBySession = new Map<string, GitWorktreeEntry>()
const resolvedPathHintListeners = new Set<() => void>()
const resolvedPathHintsBySession = new Map<string, string[]>()

function notifyResolvedPathHintListeners() {
  for (const listener of resolvedPathHintListeners) {
    try {
      listener()
    } catch {
      // ignore subscriber errors
    }
  }
}

export function reportSessionResolvedPaths(
  agentId: string | null | undefined,
  sessionId: string | null | undefined,
  paths: readonly string[],
): void {
  const a = (agentId || '').trim()
  const s = (sessionId || '').trim()
  if (!a || !s || !paths.length) return
  const key = `${a}::${s}`
  const existing = resolvedPathHintsBySession.get(key) || []
  const existingNorm = new Set(existing.map((p) => normalizeFsPath(p)))
  const added: string[] = []
  for (const raw of paths) {
    const trimmed = (raw || '').trim()
    const norm = normalizeFsPath(trimmed)
    if (!norm || existingNorm.has(norm)) continue
    existingNorm.add(norm)
    added.push(trimmed)
  }
  if (!added.length) return
  const merged = [...existing, ...added].slice(-MAX_RESOLVED_PATH_HINTS_PER_SESSION)
  if (!resolvedPathHintsBySession.has(key) && resolvedPathHintsBySession.size >= MAX_RESOLVED_PATH_SESSIONS) {
    const oldestKey = resolvedPathHintsBySession.keys().next().value
    if (oldestKey) resolvedPathHintsBySession.delete(oldestKey)
  }
  resolvedPathHintsBySession.set(key, merged)
  notifyResolvedPathHintListeners()
}

export function clearSessionResolvedPaths(agentId?: string, sessionId?: string): void {
  if (!agentId || !sessionId) {
    if (resolvedPathHintsBySession.size > 0) {
      resolvedPathHintsBySession.clear()
      notifyResolvedPathHintListeners()
    }
    return
  }
  const key = `${agentId.trim()}::${sessionId.trim()}`
  if (resolvedPathHintsBySession.delete(key)) {
    notifyResolvedPathHintListeners()
  }
}

function getSessionResolvedPaths(sessionKey: string): string[] {
  if (!sessionKey) return []
  return resolvedPathHintsBySession.get(sessionKey) || []
}

function subscribeResolvedPathHints(listener: () => void): () => void {
  resolvedPathHintListeners.add(listener)
  return () => {
    resolvedPathHintListeners.delete(listener)
  }
}

function notifyOverrideListeners() {
  for (const listener of overrideListeners) {
    try {
      listener()
    } catch {
      // ignore subscriber errors
    }
  }
}

export function subscribeWorktreeOverrides(listener: () => void): () => void {
  overrideListeners.add(listener)
  return () => {
    overrideListeners.delete(listener)
  }
}

function readStoredOverrides(): Record<string, string> {
  if (typeof window === 'undefined') return {}
  try {
    const raw = window.sessionStorage.getItem(STORAGE_KEY)
    if (!raw) return {}
    const parsed = JSON.parse(raw) as unknown
    if (!parsed || typeof parsed !== 'object') return {}
    const result: Record<string, string> = {}
    for (const [k, v] of Object.entries(parsed as Record<string, unknown>)) {
      if (typeof v === 'string' && v.trim()) result[k] = v
    }
    return result
  } catch {
    return {}
  }
}

export function getStoredWorktreeOverrides(): Record<string, string> {
  return readStoredOverrides()
}

function writeStoredOverrides(next: Record<string, string>) {
  if (typeof window === 'undefined') return
  try {
    window.sessionStorage.setItem(STORAGE_KEY, JSON.stringify(next))
  } catch {
    // ignore storage quota errors
  }
}

export function setSessionWorktreeOverride(
  sessionKey: string,
  path: string,
  metadata?: { branch?: string; head?: string; is_clone?: boolean },
): void {
  if (!sessionKey || !path) return
  const next = { ...readStoredOverrides(), [sessionKey]: path }
  writeStoredOverrides(next)
  if (metadata) {
    optimisticWorktreeBySession.set(sessionKey, {
      path,
      head: metadata.head || '',
      branch: metadata.branch || '',
      detached: false,
      bare: false,
      is_main: false,
      is_current: true,
      is_clone: Boolean(metadata.is_clone),
      locked: false,
      prunable: false,
      status_loaded: false,
      dirty: false,
      changed_files: 0,
      ahead: 0,
      behind: 0,
    })
  }
  notifyOverrideListeners()
}

export function clearSessionWorktreeOverride(sessionKey: string): void {
  if (!sessionKey) return
  const prev = readStoredOverrides()
  optimisticWorktreeBySession.delete(sessionKey)
  if (sessionKey in prev) {
    const next = { ...prev }
    delete next[sessionKey]
    writeStoredOverrides(next)
  }
  notifyOverrideListeners()
}

export interface SessionOccupancyItem {
  session: Session
  sessionKey: string
  isCurrent: boolean
  isRunning: boolean
  isRecentlyActive: boolean
  isIsolated: boolean
  worktreePath: string | null
  worktreeBranch: string | null
}

export interface WorkspaceOccupancyResult {
  mainWorkspace: string
  connectionId: string
  occupyingSessions: SessionOccupancyItem[]
  sharedMainSessions: SessionOccupancyItem[]
  hasConflict: boolean
}

function inferMainWorkspaceRoot(session: Session): string {
  if (session.worktree_root_workspace) {
    return normalizeWorktreePath(session.worktree_root_workspace)
  }
  const norm = normalizeWorktreePath(session.workspace)
  if (!norm) return ''
  const match = norm.match(MANAGED_WORKTREE_RE)
  if (match?.[1]) {
    return match[1]
  }
  return norm
}

function resolveSessionIsolation(
  session: Session,
  projectRoot: string,
  overrides: Record<string, string>,
): { isIsolated: boolean; worktreePath: string | null; worktreeBranch: string | null } {
  const key = `${session.agent_id}::${session.id}`
  const overridePath = overrides[key]
  if (overridePath && !sameWorktreePath(overridePath, projectRoot)) {
    const optimistic = optimisticWorktreeBySession.get(key)
    return {
      isIsolated: true,
      worktreePath: overridePath,
      worktreeBranch: optimistic?.branch || session.worktree_branch || null,
    }
  }
  if (session.worktree_root_workspace && session.workspace && !sameWorktreePath(session.worktree_root_workspace, session.workspace)) {
    return {
      isIsolated: true,
      worktreePath: session.workspace,
      worktreeBranch: session.worktree_branch || null,
    }
  }
  if (session.workspace && !sameWorktreePath(session.workspace, projectRoot)) {
    return {
      isIsolated: true,
      worktreePath: session.workspace,
      worktreeBranch: session.worktree_branch || null,
    }
  }
  return { isIsolated: false, worktreePath: null, worktreeBranch: null }
}

/**
 * Inspects active sessions sharing the same normalized project workspace & connection
 * to warn when >= 2 sessions occupy the shared main workspace without isolated worktrees.
 */
export function computeWorkspaceOccupancy(
  currentSession: Session,
  allSessions: Session[],
  options?: {
    nowMs?: number
    currentDirty?: boolean
    recentWindowMs?: number
    activeOverrides?: Record<string, string>
  },
): WorkspaceOccupancyResult {
  const mainWorkspace = inferMainWorkspaceRoot(currentSession)
  const connectionId = (currentSession.connection_id || 'local').trim()
  if (!mainWorkspace) {
    return {
      mainWorkspace: '',
      connectionId,
      occupyingSessions: [],
      sharedMainSessions: [],
      hasConflict: false,
    }
  }

  const nowMs = options?.nowMs ?? Date.now()
  const currentDirty = Boolean(options?.currentDirty)
  const recentWindowMs = options?.recentWindowMs ?? DEFAULT_RECENT_OCCUPANCY_WINDOW_MS
  const overrides = options?.activeOverrides ?? {}

  const currentKey = `${currentSession.agent_id}::${currentSession.id}`
  const currentIsolation = resolveSessionIsolation(currentSession, mainWorkspace, overrides)

  // Deduplicate by sessionKey and always ensure currentSession is represented once.
  const sessionMap = new Map<string, Session>()
  sessionMap.set(currentKey, currentSession)
  for (const s of allSessions) {
    if (!s || s.ephemeral) continue
    const key = `${s.agent_id}::${s.id}`
    if (key === currentKey) continue
    const sConn = (s.connection_id || 'local').trim()
    if (sConn !== connectionId) continue
    const sRoot = inferMainWorkspaceRoot(s)
    if (!sRoot || !sameWorktreePath(sRoot, mainWorkspace)) continue
    sessionMap.set(key, s)
  }

  const occupyingSessions: SessionOccupancyItem[] = []
  for (const [key, s] of sessionMap.entries()) {
    const isCurrent = key === currentKey
    const isRunning = s.status === 'running' || s.status === 'waiting_approval' || s.live === true
    const ts = Date.parse(s.last_user_at || s.updated_at || '')
    const isRecentlyActive = Number.isFinite(ts) && nowMs - ts >= -60_000 && nowMs - ts <= recentWindowMs
    const isolation = isCurrent ? currentIsolation : resolveSessionIsolation(s, mainWorkspace, overrides)

    const shouldInclude =
      isCurrent ||
      isRunning ||
      (currentDirty && isRecentlyActive) ||
      (isolation.isIsolated && isRecentlyActive)

    if (!shouldInclude) continue

    occupyingSessions.push({
      session: s,
      sessionKey: key,
      isCurrent,
      isRunning,
      isRecentlyActive,
      isIsolated: isolation.isIsolated,
      worktreePath: isolation.worktreePath,
      worktreeBranch: isolation.worktreeBranch,
    })
  }

  occupyingSessions.sort((a, b) => {
    if (a.isCurrent !== b.isCurrent) return a.isCurrent ? -1 : 1
    if (a.isIsolated !== b.isIsolated) return a.isIsolated ? 1 : -1
    if (a.isRunning !== b.isRunning) return a.isRunning ? -1 : 1
    return (b.session.updated_at || '').localeCompare(a.session.updated_at || '')
  })

  const sharedMainSessions = occupyingSessions.filter(
    (item) => !item.isIsolated && (item.isCurrent || item.isRunning || (currentDirty && item.isRecentlyActive)),
  )

  return {
    mainWorkspace,
    connectionId,
    occupyingSessions,
    sharedMainSessions,
    hasConflict: !currentIsolation.isIsolated && sharedMainSessions.length >= 2,
  }
}

export function suggestManagedWorktreeName(session: Session): string {
  const rawTitle = (session.title || '')
    .toLowerCase()
    .replace(/[^a-z0-9._-]+/g, '-')
    .replace(/^-+|-+$/g, '')
    .slice(0, 28)
  const rawId = (session.id || '')
    .toLowerCase()
    .replace(/[^a-z0-9-]+/g, '-')
    .replace(/^-+|-+$/g, '')
    .slice(-8)
  if (rawTitle && rawTitle.length >= 3) {
    return rawId ? `${rawTitle}-${rawId}` : rawTitle
  }
  return rawId ? `session-${rawId}` : `session-${Date.now().toString(36)}`
}

export function useSessionActiveWorktree(params: {
  session: Session | null
  messages: Message[]
  messagesLoading?: boolean
  enabled?: boolean
}) {
  const { session, messages, messagesLoading = false, enabled = true } = params
  const sessionKey = session ? `${session.agent_id}::${session.id}` : ''
  const queryEnabled = enabled && Boolean(session?.workspace?.trim())

  const [resolvedHintsRevision, setResolvedHintsRevision] = useState(0)
  useEffect(() => {
    return subscribeResolvedPathHints(() => {
      setResolvedHintsRevision((n) => n + 1)
    })
  }, [])

  const resolvedPathHints = useMemo(() => {
    void resolvedHintsRevision
    return queryEnabled ? getSessionResolvedPaths(sessionKey) : []
  }, [queryEnabled, resolvedHintsRevision, sessionKey])

  const prevCandidatePathsRef = useRef<string[]>([])
  const candidatePaths = useMemo(() => {
    const next = queryEnabled ? extractCandidateShadowCheckoutPaths(messages, session?.workspace, resolvedPathHints) : []
    const prev = prevCandidatePathsRef.current
    if (prev.length === next.length && prev.every((item, idx) => item === next[idx])) {
      return prev
    }
    prevCandidatePathsRef.current = next
    return next
  }, [messages, queryEnabled, resolvedPathHints, session?.workspace])

  const worktreesQuery = useGitWorktrees({
    workspace: session?.workspace,
    connectionId: session?.connection_id,
    sessionId: session?.id,
    includeStatuses: false,
    candidatePaths,
    enabled: queryEnabled,
  })

  // Refresh worktree list once whenever a NEW message in the SAME session mentions a worktree / isolated checkout.
  // Seed the ref on session switch / initial history load without firing a duplicate refetch right after mount.
  const lastWorktreeMentionSessionRef = useRef<string>('')
  const lastWorktreeMentionIdRef = useRef<string>('')
  const latestWorktreeMentionId = useMemo(() => {
    if (!queryEnabled || !messages.length) return ''
    const start = Math.max(0, messages.length - 6)
    const mentionRe = /worktree|工作树|隔离副本|隔离分支|git\s+clone/i
    for (let i = messages.length - 1; i >= start; i -= 1) {
      const m = messages[i]
      if (mentionRe.test(extractMessageSearchText(m))) return m.id
    }
    return ''
  }, [messages, queryEnabled])

  useEffect(() => {
    if (!queryEnabled) return
    if (lastWorktreeMentionSessionRef.current !== sessionKey) {
      lastWorktreeMentionSessionRef.current = sessionKey
      lastWorktreeMentionIdRef.current = latestWorktreeMentionId
      return
    }
    if (!latestWorktreeMentionId) return
    if (!lastWorktreeMentionIdRef.current) {
      // Initial history hydration for this session: worktreesQuery is already fetching/fresh.
      lastWorktreeMentionIdRef.current = latestWorktreeMentionId
      return
    }
    if (lastWorktreeMentionIdRef.current === latestWorktreeMentionId) return
    lastWorktreeMentionIdRef.current = latestWorktreeMentionId
    if (worktreesQuery.isSuccess) {
      void worktreesQuery.refetch()
    }
  }, [latestWorktreeMentionId, queryEnabled, sessionKey, worktreesQuery])

  const linkedWorktrees = useMemo(() => {
    const all = worktreesQuery.data?.worktrees || []
    return all.filter(
      (wt) => !wt.bare && !wt.prunable && Boolean(wt.path) && !sameWorktreePath(wt.path, session?.workspace),
    )
  }, [session?.workspace, worktreesQuery.data?.worktrees])

  const currentWorktree = useMemo<GitWorktreeEntry | null>(() => {
    const data = worktreesQuery.data
    if (!data?.is_git_repo || !data.is_worktree || !session?.workspace) return null
    if (data.main_workspace && sameWorktreePath(data.main_workspace, session.workspace)) return null
    const matched = (data.worktrees || []).find(
      (wt) => !wt.bare && !wt.prunable && sameWorktreePath(wt.path, session.workspace),
    )
    if (matched) return matched
    return {
      path: session.workspace,
      head: '',
      branch: data.current_branch || session.worktree_branch || '',
      detached: false,
      bare: false,
      is_main: false,
      is_current: true,
      is_clone: false,
      locked: false,
      prunable: false,
      status_loaded: false,
      dirty: false,
      changed_files: 0,
      ahead: 0,
      behind: 0,
    }
  }, [session?.workspace, session?.worktree_branch, worktreesQuery.data])

  const resolvedMainWorkspace = useMemo(
    () => (worktreesQuery.data?.main_workspace || '').trim() || null,
    [worktreesQuery.data?.main_workspace],
  )

  const linkedWorktreePaths = useMemo(
    () => linkedWorktrees.map((wt) => wt.path),
    [linkedWorktrees],
  )

  const detectedWorktree = useMemo(
    () =>
      queryEnabled
        ? detectActiveShadowWorktree(messages, linkedWorktrees, session?.workspace, resolvedPathHints)
        : null,
    [linkedWorktrees, messages, queryEnabled, resolvedPathHints, session?.workspace],
  )

  const [overrideBySession, setOverrideBySession] = useState<Record<string, string>>(() => readStoredOverrides())
  const [overrideRevision, setOverrideRevision] = useState(0)
  const [dismissedBySession, setDismissedBySession] = useState<Record<string, string>>({})

  useEffect(() => {
    return subscribeWorktreeOverrides(() => {
      setOverrideBySession(readStoredOverrides())
      setOverrideRevision((n) => n + 1)
      if (queryEnabled) {
        void worktreesQuery.refetch()
      }
    })
  }, [queryEnabled, worktreesQuery])

  const overridePath = sessionKey ? overrideBySession[sessionKey] : undefined
  const activeWorktree = useMemo(() => {
    if (!overridePath) return null
    const found = linkedWorktrees.find((wt) => sameWorktreePath(wt.path, overridePath))
    if (found) {
      if (sessionKey) optimisticWorktreeBySession.delete(sessionKey)
      return found
    }
    if (sessionKey) {
      const optimistic = optimisticWorktreeBySession.get(sessionKey)
      if (optimistic && sameWorktreePath(optimistic.path, overridePath)) {
        return optimistic
      }
    }
    // Preserve stored worktree override while the worktree list is still loading after a reload.
    if (worktreesQuery.isLoading) {
      return {
        path: overridePath,
        head: '',
        branch: session?.worktree_branch || '',
        detached: false,
        bare: false,
        is_main: false,
        is_current: true,
        is_clone: false,
        locked: false,
        prunable: false,
        status_loaded: false,
        dirty: false,
        changed_files: 0,
        ahead: 0,
        behind: 0,
      }
    }
    return null
  }, [linkedWorktrees, overridePath, overrideRevision, session?.worktree_branch, sessionKey, worktreesQuery.isLoading])

  const worktreeDetecting = Boolean(
    queryEnabled &&
      !activeWorktree &&
      !currentWorktree &&
      !detectedWorktree &&
      (messagesLoading || worktreesQuery.isLoading),
  )

  const switchToWorktree = useCallback(
    (path: string) => {
      if (!sessionKey || !path) return
      setSessionWorktreeOverride(sessionKey, path)
    },
    [sessionKey],
  )

  const resetToMain = useCallback(() => {
    if (!sessionKey) return
    clearSessionWorktreeOverride(sessionKey)
  }, [sessionKey])

  const dismissBanner = useCallback(() => {
    if (!sessionKey || !detectedWorktree) return
    setDismissedBySession((prev) => ({
      ...prev,
      [sessionKey]: detectedWorktree.path,
    }))
  }, [detectedWorktree, sessionKey])

  const refreshWorktrees = useCallback(() => {
    if (queryEnabled) {
      void worktreesQuery.refetch()
    }
  }, [queryEnabled, worktreesQuery])

  const bannerDismissed = Boolean(
    sessionKey &&
      detectedWorktree &&
      dismissedBySession[sessionKey] &&
      sameWorktreePath(dismissedBySession[sessionKey], detectedWorktree.path),
  )

  const effectiveSession = useMemo(() => {
    if (!session || !activeWorktree) return session
    return {
      ...session,
      workspace: activeWorktree.path,
      worktree_root_workspace: session.worktree_root_workspace || resolvedMainWorkspace || session.workspace || undefined,
      worktree_branch: activeWorktree.branch || session.worktree_branch || undefined,
    }
  }, [activeWorktree, resolvedMainWorkspace, session])

  return {
    linkedWorktrees,
    linkedWorktreePaths,
    currentWorktree,
    resolvedMainWorkspace,
    detectedWorktree,
    activeWorktree,
    worktreeDetecting,
    isSwitched: Boolean(activeWorktree),
    bannerDismissed,
    switchToWorktree,
    resetToMain,
    dismissBanner,
    refreshWorktrees,
    effectiveSession,
  }
}
