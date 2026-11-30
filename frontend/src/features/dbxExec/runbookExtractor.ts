import type { DbxExecuteResult, DbxSqlClassification, ProjectDatabaseTarget } from '../../api/client'
import {
  buildSqlSnippetFilename,
  extractSqlFileName,
  isSqlFilePath,
  isSqlLanguage,
  stripSqlLocationSuffix,
} from '../sidecar/sqlFormats'
import type { InlineSqlRunRecord } from './InlineSqlResultCard'
import { formatTargetLabel } from './projectDbStore'
import { classifySql } from './sqlSafety'

export type SqlStepRiskHint = 'read_only' | 'write' | 'destructive' | 'unknown'

export interface SqlRunbookStep {
  /** Matches useInlineSqlExecutor runKey (`file:<cleanResolvedPath>` or `snippet:<hash>`) */
  runKey: string
  /** Normalized deduplication key (`file:<comparablePath>` or `snippet:<hash>`) */
  dedupKey: string
  /** Deterministic persistence key derived from message text (stable across async worktree resolution) */
  persistKey: string
  /** 1-based execution order */
  order: number
  kind: 'file' | 'snippet'
  /** Display label: file basename (e.g. `010_migrate.sql`) or concise SQL snippet summary */
  label: string
  /** Optional context hint (e.g. relative directory or leading SQL comment) */
  subtitle?: string
  /** Resolved SQL file path (location suffixes stripped) for `file` steps */
  sourcePath?: string
  /** Original/relative display path from Markdown for `file` steps */
  displayPath?: string
  /** Normalized SQL source text for `snippet` steps */
  sql?: string
  /** Exact static classification for `snippet` steps */
  classification?: DbxSqlClassification
  /** Safety hint used for UI badge (`只读` / `写/DDL`) before a file is read */
  riskHint: SqlStepRiskHint
  /** True when `riskHint` is only a filename heuristic (real SQL is always checked before execution) */
  riskEstimated?: boolean
}

export interface ExtractSqlRunbookOptions {
  workspace?: string | null
  resolvedPaths?: Record<string, string> | null
  rootFiles?: Set<string> | null
  resolvePath?: (raw: string) => string
  /**
   * When true (used by MarkdownContent on already-autolinked markdown), only extract
   * file steps from explicit Markdown links and `file://` URLs so the step list stays
   * 1:1 aligned with executable SQL links rendered in the message.
   */
  onlyLinkedFiles?: boolean
}

export function hashSqlSnippet(value: string): string {
  let hash = 2166136261
  for (let i = 0; i < value.length; i += 1) {
    hash ^= value.charCodeAt(i)
    hash = Math.imul(hash, 16777619)
  }
  return (hash >>> 0).toString(36)
}

export function normalizeComparableSqlPath(raw: string): string {
  const slash = raw.trim().replace(/\\/g, '/').replace(/\/+$/, '')
  return /^[a-zA-Z]:\//.test(slash) ? slash.toLowerCase() : slash
}

const SHELL_COMMAND_PREFIX_RE =
  /^(?:bash|sh|zsh|fish|python3?|node|npm|npx|pnpm|yarn|uv|go|git|docker|kubectl|helm|kustomize|curl|wget|rm|cp|mv|cat|head|tail|grep|rg|find|ls|cd|chmod|chown|sudo|env|powershell|pwsh|cmd|make|cargo|pytest|vitest|psql|mysql|mariadb|sqlite3|sqlcmd|pg_dump|pg_restore|clickhouse-client)\s+/i
const SHELL_SYNTAX_RE = /(?:&&|\|\||[|;`$<>]|\s--?[a-zA-Z0-9])/
const EXPLICIT_MD_LINK_RE = /\[([^\]\r\n]*)\]\((<[^>\r\n]+>|[^)\s\r\n]+)(?:\s+"[^"]*")?\)/g
const GENERIC_ACTION_LINK_RE = /^(?:查看|打开|查看文件|源文件|打开文件|view|open|link)$/i
const FENCE_OPEN_RE = /^([ \t]*)(`{3,}|~{3,})\s*([^\s`~]*)/
const READONLY_FILENAME_RE =
  /(?:^|[_\-.])(?:verify|verification|check|checks|inspect|query|queries|select|readonly|read_only|status|diff|report|audit_query|healthcheck)(?:[_\-.]|$)/i
const DESTRUCTIVE_FILENAME_RE =
  /(?:^|[_\-.])(?:drop|truncate|alter|ddl|migrat\w*|schema|init|rollback|reset|cleanup|purge)(?:[_\-.]|$)|^\d{2,4}[_\-.]/i

function isAbsoluteLocalPath(raw: string): boolean {
  const trimmed = raw.trim()
  if (!trimmed || /^\/api\//i.test(trimmed)) return false
  return /^[a-zA-Z]:[/\\]/.test(trimmed) || trimmed.startsWith('/') || trimmed.startsWith('\\\\')
}

function splitRelativeSuffix(raw: string): { path: string; suffix: string } {
  const hashMatch = raw.match(/^(.*?)(#L\d+(?:-L?\d+)?)$/i)
  if (hashMatch) return { path: hashMatch[1], suffix: hashMatch[2] }
  const colonMatch = raw.match(/^(.*?)(:\d+(?::\d+)?)$/)
  if (colonMatch) return { path: colonMatch[1], suffix: colonMatch[2] }
  return { path: raw, suffix: '' }
}

function parseLinkTargetPath(raw: string | undefined): string {
  if (!raw) return ''
  let cleaned = raw.trim()
  if (cleaned.startsWith('<') && cleaned.endsWith('>')) {
    cleaned = cleaned.slice(1, -1).trim()
  }
  if (/^file:\/\//i.test(cleaned)) {
    try {
      const fileUrl = new URL(cleaned)
      let pathname =
        fileUrl.hostname && fileUrl.hostname !== 'localhost'
          ? `//${fileUrl.hostname}${fileUrl.pathname}`
          : fileUrl.pathname
      if (/^\/[a-zA-Z]:[/\\]/.test(pathname)) pathname = pathname.slice(1)
      return decodeSafe(pathname)
    } catch {
      return cleaned
    }
  }
  const hashIdx = cleaned.indexOf('#')
  if (hashIdx > 0 && !/^(?:https?|mailto):/i.test(cleaned)) {
    const tail = cleaned.slice(hashIdx)
    if (/^#L\d+(?:-L?\d+)?$/i.test(tail)) {
      cleaned = cleaned.slice(0, hashIdx)
    }
  }
  return decodeSafe(cleaned)
}

function decodeSafe(value: string): string {
  try {
    return decodeURIComponent(value.replace(/%(?![\da-f]{2})/gi, '%25'))
  } catch {
    return value
  }
}

function isLocalNonWebPath(raw: string, parsed: string): boolean {
  if (!raw || !parsed) return false
  if (/^(?:https?|mailto|javascript|data):/i.test(parsed)) return false
  if (/^file:\/\//i.test(raw) || /^[a-zA-Z]:[/\\]/.test(parsed)) return true
  if (/^(?:[a-z][a-z\d+.-]*:|\/\/|\/api\/|#)/i.test(parsed)) return false
  return true
}

interface ExplicitLinksIndex {
  lineAbsPaths: Map<number, string[]>
  allAbsPaths: string[]
}

function indexExplicitAbsoluteLinks(lines: string[]): ExplicitLinksIndex {
  const lineAbsPaths = new Map<number, string[]>()
  const allAbsPaths: string[] = []
  const seenAll = new Set<string>()
  let fenceChar: '`' | '~' | null = null
  let fenceLen = 0

  for (let i = 0; i < lines.length; i += 1) {
    const line = lines[i]
    if (fenceChar) {
      const closeRe = new RegExp(`^\\s*${fenceChar}{${fenceLen},}\\s*$`)
      if (closeRe.test(line)) {
        fenceChar = null
        fenceLen = 0
      }
      continue
    }
    const openMatch = line.match(FENCE_OPEN_RE)
    if (openMatch) {
      fenceChar = openMatch[2][0] as '`' | '~'
      fenceLen = openMatch[2].length
      continue
    }

    for (const match of line.matchAll(EXPLICIT_MD_LINK_RE)) {
      const rawTarget = (match[2] || '').trim()
      if (!rawTarget) continue
      const parsed = parseLinkTargetPath(rawTarget)
      if (!parsed || /^https?:\/\//i.test(parsed) || !isAbsoluteLocalPath(parsed)) continue
      const cleanAbs = stripSqlLocationSuffix(splitRelativeSuffix(parsed).path)
      if (!isAbsoluteLocalPath(cleanAbs)) continue

      const list = lineAbsPaths.get(i)
      if (list) list.push(cleanAbs)
      else lineAbsPaths.set(i, [cleanAbs])

      const norm = normalizeComparableSqlPath(cleanAbs)
      if (!seenAll.has(norm)) {
        seenAll.add(norm)
        allAbsPaths.push(cleanAbs)
      }
    }
  }

  return { lineAbsPaths, allAbsPaths }
}

function matchExplicitAbsolutePath(relativePath: string, candidates?: string[]): string | null {
  if (!candidates?.length) return null
  const { path: baseRel } = splitRelativeSuffix(relativePath.trim())
  if (!baseRel || isAbsoluteLocalPath(baseRel)) return null
  const cleanRel = baseRel.replace(/\\/g, '/').replace(/^\.\//, '').replace(/^\/+/, '')
  if (!cleanRel) return null

  const matched: string[] = []
  const seen = new Set<string>()
  for (const absPath of candidates) {
    const normAbs = normalizeComparableSqlPath(absPath)
    const isWin = /^[a-zA-Z]:\//.test(normAbs)
    const suffixNeedle = `/${isWin ? cleanRel.toLowerCase() : cleanRel}`
    if (normAbs.endsWith(suffixNeedle)) {
      if (!seen.has(normAbs)) {
        seen.add(normAbs)
        matched.push(absPath)
      }
    }
  }
  return matched.length === 1 ? matched[0] : null
}

function looksLikeBacktickedSqlPath(raw: string): { valid: boolean; hasSlash: boolean } {
  const trimmed = raw.trim()
  if (!trimmed) return { valid: false, hasSlash: false }
  if (SHELL_COMMAND_PREFIX_RE.test(trimmed) || SHELL_SYNTAX_RE.test(trimmed)) {
    return { valid: false, hasSlash: false }
  }
  if (/^(?:https?|mailto|javascript|data):/i.test(trimmed)) {
    return { valid: false, hasSlash: false }
  }
  if (!isSqlFilePath(trimmed)) {
    return { valid: false, hasSlash: false }
  }
  const hasSlash = /[\\/]/.test(trimmed)
  if (hasSlash) {
    const firstSlash = trimmed.search(/[\\/]/)
    const firstSpace = trimmed.search(/\s/)
    if (firstSpace !== -1 && firstSpace < firstSlash) {
      return { valid: false, hasSlash: true }
    }
    return { valid: true, hasSlash: true }
  }
  if (/\s/.test(trimmed)) return { valid: false, hasSlash: false }
  return { valid: true, hasSlash: false }
}

export function inferSqlFileRiskHint(basename: string): SqlStepRiskHint {
  const stem = basename.replace(/\.[^.]+$/, '')
  if (READONLY_FILENAME_RE.test(stem)) {
    return 'read_only'
  }
  if (DESTRUCTIVE_FILENAME_RE.test(stem)) {
    return 'destructive'
  }
  return 'write'
}

export function summarizeSqlSnippet(sql: string, hash: string): { label: string; subtitle?: string } {
  const lines = sql
    .replace(/\r\n/g, '\n')
    .split('\n')
    .map((line) => line.trim())
    .filter(Boolean)

  let leadingComment: string | undefined
  const codeLines: string[] = []
  let inBlockComment = false

  for (const line of lines) {
    if (inBlockComment) {
      if (line.includes('*/')) inBlockComment = false
      continue
    }
    if (line.startsWith('--')) {
      if (!leadingComment) {
        const text = line.replace(/^--+\s*/, '').trim()
        if (text) leadingComment = text
      }
      continue
    }
    if (line.startsWith('/*')) {
      if (!leadingComment) {
        const text = line
          .replace(/^\/\*+\s*/, '')
          .replace(/\*+\/\s*$/, '')
          .trim()
        if (text) leadingComment = text
      }
      if (!line.includes('*/')) inBlockComment = true
      continue
    }
    codeLines.push(line)
  }

  const primary = codeLines.join(' ').replace(/\s+/g, ' ').trim()
  if (primary) {
    let label = primary
    if (primary.length > 72) {
      const cut = primary.slice(0, 71)
      const lastSpace = cut.lastIndexOf(' ')
      label = `${(lastSpace >= 40 ? cut.slice(0, lastSpace) : cut).trimEnd()}…`
    }
    return { label, subtitle: leadingComment }
  }
  return {
    label: leadingComment
      ? leadingComment.length > 72
        ? `${leadingComment.slice(0, 71)}…`
        : leadingComment
      : buildSqlSnippetFilename(sql, hash),
  }
}

function parentDirHint(displayPath: string, basename: string): string | undefined {
  const normalized = displayPath.replace(/\\/g, '/')
  if (normalized === basename) return undefined
  const idx = normalized.lastIndexOf('/')
  if (idx <= 0) return undefined
  return normalized.slice(0, idx)
}

// Left-to-right token matcher on a single non-fenced markdown line:
// 1) Image `![alt](target)` (skipped)
// 2) Explicit link `[label](target)`
// 3) Inline backtick `` `...` ``
// 4) Bare `file://...` URL
const LINE_TOKEN_RE =
  /!\[[^\]\r\n]*\]\((?:<[^>\r\n]+>|[^)\s\r\n]+)(?:\s+"[^"]*")?\)|\[([^\]\r\n]*)\]\((<[^>\r\n]+>|[^)\s\r\n]+)(?:\s+"[^"]*")?\)|`([^`\r\n]+)`|(file:\/\/[^\s)\]>,;，；）】]+)/gi

export function extractSqlRunbookSteps(
  markdown: string,
  options?: ExtractSqlRunbookOptions,
): SqlRunbookStep[] {
  if (!markdown || !markdown.trim()) return []

  const normalizedMd = markdown.replace(/\r\n/g, '\n')
  const lines = normalizedMd.split('\n')
  const explicitLinks = indexExplicitAbsoluteLinks(lines)
  const steps: SqlRunbookStep[] = []
  const seenDedupKeys = new Set<string>()
  const seenPersistKeys = new Set<string>()

  const resolveFilePath = (rawTarget: string, parsedPath: string, lineIndex: number): string => {
    const cleanedBase = stripSqlLocationSuffix(parsedPath)
    if (!cleanedBase) return ''

    if (!isAbsoluteLocalPath(cleanedBase)) {
      const sameLineAbs = matchExplicitAbsolutePath(cleanedBase, explicitLinks.lineAbsPaths.get(lineIndex))
      if (sameLineAbs) return stripSqlLocationSuffix(sameLineAbs)
    }

    if (options?.resolvePath) {
      const resolved = stripSqlLocationSuffix(options.resolvePath(parsedPath))
      if (resolved) return resolved
    }

    if (!isAbsoluteLocalPath(cleanedBase)) {
      const msgAbs = matchExplicitAbsolutePath(cleanedBase, explicitLinks.allAbsPaths)
      if (msgAbs) return stripSqlLocationSuffix(msgAbs)

      if (options?.resolvedPaths) {
        const direct = options.resolvedPaths[parsedPath] || options.resolvedPaths[cleanedBase]
        if (direct) return stripSqlLocationSuffix(direct)
      }

      if (options?.workspace) {
        const sep = options.workspace.includes('\\') ? '\\' : '/'
        const trimmedWs = options.workspace.replace(/[/\\]+$/, '')
        const cleanRel = cleanedBase.replace(/^\.[\\/]/, '')
        return `${trimmedWs}${sep}${cleanRel}`
      }
    }

    void rawTarget
    return cleanedBase
  }

  const pushFileStep = (rawTarget: string, parsedPath: string, linkLabel: string | undefined, lineIndex: number) => {
    const cleanParsed = stripSqlLocationSuffix(parsedPath)
    if (!cleanParsed || !isSqlFilePath(cleanParsed)) return

    const resolvedPath = resolveFilePath(rawTarget, parsedPath, lineIndex)
    if (!resolvedPath || !isSqlFilePath(resolvedPath)) return

    const dedupKey = `file:${normalizeComparableSqlPath(resolvedPath)}`
    if (seenDedupKeys.has(dedupKey)) return
    seenDedupKeys.add(dedupKey)

    const basename = extractSqlFileName(resolvedPath)
    const strippedLabel = linkLabel ? linkLabel.trim().replace(/^`+|`+$/g, '').trim() : ''
    const labelClean =
      strippedLabel && !GENERIC_ACTION_LINK_RE.test(strippedLabel) && isSqlFilePath(strippedLabel)
        ? stripSqlLocationSuffix(strippedLabel)
        : ''
    const labelHasDir = /[\\/]/.test(labelClean)
    const parsedHasDir = /[\\/]/.test(cleanParsed)
    const displayPath =
      (labelClean && (labelHasDir || !parsedHasDir) ? labelClean : cleanParsed) || resolvedPath

    const persistCandidates = [
      `step:file:${normalizeComparableSqlPath(displayPath)}`,
      `step:file:${normalizeComparableSqlPath(cleanParsed)}`,
      `step:file:${normalizeComparableSqlPath(resolvedPath)}`,
    ]
    const persistKey =
      persistCandidates.find((candidate) => !seenPersistKeys.has(candidate)) || persistCandidates[2]
    seenPersistKeys.add(persistKey)

    steps.push({
      runKey: `file:${resolvedPath}`,
      dedupKey,
      persistKey,
      order: steps.length + 1,
      kind: 'file',
      label: basename,
      subtitle: parentDirHint(displayPath, basename),
      sourcePath: resolvedPath,
      displayPath,
      riskHint: inferSqlFileRiskHint(basename),
      riskEstimated: true,
    })
  }

  const pushSnippetStep = (rawSql: string) => {
    const normalizedSql = rawSql.replace(/\r\n/g, '\n').trim()
    if (!normalizedSql) return
    const hash = hashSqlSnippet(normalizedSql)
    const dedupKey = `snippet:${hash}`
    if (seenDedupKeys.has(dedupKey)) return
    seenDedupKeys.add(dedupKey)

    const classification = classifySql(normalizedSql)
    const { label, subtitle } = summarizeSqlSnippet(normalizedSql, hash)
    const riskHint: SqlStepRiskHint = classification.read_only_allowed
      ? 'read_only'
      : classification.risk_level

    steps.push({
      runKey: dedupKey,
      dedupKey,
      persistKey: dedupKey,
      order: steps.length + 1,
      kind: 'snippet',
      label,
      subtitle,
      sql: normalizedSql,
      classification,
      riskHint,
      riskEstimated: false,
    })
  }

  let fenceChar: '`' | '~' | null = null
  let fenceLen = 0
  let fenceIndent = 0
  let fenceLang = ''
  let fenceBody: string[] = []

  const stripFenceIndent = (rawLine: string, indent: number): string => {
    if (indent <= 0) return rawLine
    let removed = 0
    let idx = 0
    while (idx < rawLine.length && removed < indent) {
      if (rawLine[idx] === ' ') {
        removed += 1
        idx += 1
      } else if (rawLine[idx] === '\t') {
        removed += 4
        idx += 1
      } else {
        break
      }
    }
    return rawLine.slice(idx)
  }

  for (let lineIdx = 0; lineIdx < lines.length; lineIdx += 1) {
    const line = lines[lineIdx]

    if (fenceChar) {
      const closeRe = new RegExp(`^\\s*${fenceChar}{${fenceLen},}\\s*$`)
      if (closeRe.test(line)) {
        if (isSqlLanguage(fenceLang)) {
          pushSnippetStep(fenceBody.join('\n'))
        }
        fenceChar = null
        fenceLen = 0
        fenceIndent = 0
        fenceLang = ''
        fenceBody = []
      } else {
        fenceBody.push(stripFenceIndent(line, fenceIndent))
      }
      continue
    }

    const openMatch = line.match(FENCE_OPEN_RE)
    if (openMatch) {
      const indentStr = openMatch[1] || ''
      fenceIndent = indentStr.replace(/\t/g, '    ').length
      fenceChar = openMatch[2][0] as '`' | '~'
      fenceLen = openMatch[2].length
      fenceLang = (openMatch[3] || '').trim()
      fenceBody = []
      continue
    }

    LINE_TOKEN_RE.lastIndex = 0
    for (const match of line.matchAll(LINE_TOKEN_RE)) {
      // Skip markdown images `![...](...)`
      if (match[0].startsWith('![')) continue

      // Explicit markdown link `[label](target)`
      if (match[2] !== undefined) {
        const label = (match[1] || '').trim()
        const rawTarget = (match[2] || '').trim()
        const parsed = parseLinkTargetPath(rawTarget)
        if (isLocalNonWebPath(rawTarget, parsed) && isSqlFilePath(parsed)) {
          pushFileStep(rawTarget, parsed, label, lineIdx)
        }
        continue
      }

      // Inline backtick `` `...` ``
      if (match[3] !== undefined) {
        if (options?.onlyLinkedFiles) continue
        const inner = match[3].trim()
        const check = looksLikeBacktickedSqlPath(inner)
        if (!check.valid) continue
        if (!check.hasSlash) {
          const cleanBare = stripSqlLocationSuffix(inner)
          const hasExplicitMatch = Boolean(
            matchExplicitAbsolutePath(cleanBare, explicitLinks.lineAbsPaths.get(lineIdx)) ||
              matchExplicitAbsolutePath(cleanBare, explicitLinks.allAbsPaths),
          )
          const hasResolved = Boolean(options?.resolvedPaths?.[cleanBare] || options?.resolvedPaths?.[inner])
          const hasRoot = Boolean(options?.rootFiles?.has(cleanBare))
          const allowUncheckedBare = options?.rootFiles === undefined
          if (!hasExplicitMatch && !hasResolved && !hasRoot && !allowUncheckedBare) {
            continue
          }
        }
        pushFileStep(inner, inner, inner, lineIdx)
        continue
      }

      // Bare `file://...` URL
      if (match[4] !== undefined) {
        const rawUrl = match[4].trim()
        const parsed = parseLinkTargetPath(rawUrl)
        if (isLocalNonWebPath(rawUrl, parsed) && isSqlFilePath(parsed)) {
          pushFileStep(rawUrl, parsed, undefined, lineIdx)
        }
      }
    }
  }

  // Handle unclosed SQL fence at EOF gracefully (e.g. during streaming or truncated message)
  if (fenceChar && isSqlLanguage(fenceLang) && fenceBody.length > 0) {
    pushSnippetStep(fenceBody.join('\n'))
  }

  return steps
}

export type RunbookStepStatus =
  | 'pending'
  | 'running'
  | 'succeeded'
  | 'failed'
  | 'skipped'
  | 'halted'

export interface PersistedRunbookStepState {
  status: Exclude<RunbookStepStatus, 'running'>
  summaryText?: string
  error?: string
  elapsedMs?: number
  rowCount?: number
  affectedRows?: number | null
  statementCount?: number
  targetLabel?: string
  targetIsProd?: boolean
  completedAt?: number
  manual?: boolean
  riskLevel?: 'read_only' | 'write' | 'destructive'
}

export type RunbookPersistedMap = Record<string, PersistedRunbookStepState>

const STORAGE_PREFIX = 'astrorder:sql-runbook:'

export function buildRunbookStorageKey(sessionId: string | undefined, messageKey: string): string {
  return `${STORAGE_PREFIX}${sessionId || 'anon'}:${messageKey}`
}

export function loadPersistedRunbookState(storageKey: string): RunbookPersistedMap {
  if (typeof window === 'undefined' || !window.sessionStorage) return {}
  try {
    const raw = window.sessionStorage.getItem(storageKey)
    if (!raw) return {}
    const parsed = JSON.parse(raw)
    if (!parsed || typeof parsed !== 'object' || Array.isArray(parsed)) return {}
    return parsed as RunbookPersistedMap
  } catch {
    return {}
  }
}

export function savePersistedRunbookState(storageKey: string, state: RunbookPersistedMap): void {
  if (typeof window === 'undefined' || !window.sessionStorage) return
  try {
    if (Object.keys(state).length === 0) {
      window.sessionStorage.removeItem(storageKey)
      return
    }
    window.sessionStorage.setItem(storageKey, JSON.stringify(state))
  } catch {
    // Ignore storage quota or private-mode errors.
  }
}

export function summarizeRunResult(
  result?: DbxExecuteResult,
  error?: string,
): {
  summaryText: string
  elapsedMs?: number
  rowCount?: number
  affectedRows?: number | null
  statementCount?: number
  error?: string
} {
  if (error) {
    return { summaryText: error, error }
  }
  if (!result) {
    return { summaryText: '执行完成' }
  }
  const stmts = result.results || []
  const stmtError = stmts.find((s) => Boolean(s.error))?.error
  if (!result.ok || result.error || stmtError) {
    const errMsg = result.error || stmtError || '执行失败'
    return {
      summaryText: errMsg,
      elapsedMs: result.total_elapsed_ms,
      statementCount: stmts.length,
      error: errMsg,
    }
  }

  const hasResultSet = stmts.some((s) => (s.columns?.length || 0) > 0)
  const totalRows = stmts.reduce((acc, s) => acc + (s.row_count || 0), 0)
  const affectedList = stmts
    .map((s) => s.affected_rows)
    .filter((n): n is number => typeof n === 'number')
  const totalAffected =
    affectedList.length > 0 ? affectedList.reduce((acc, n) => acc + n, 0) : null

  const parts: string[] = []
  if (hasResultSet) {
    parts.push(`返回 ${totalRows} 行${result.truncated ? '（已截断）' : ''}`)
  } else if (totalAffected !== null) {
    parts.push(`影响 ${totalAffected} 行`)
  } else if (stmts.length > 1) {
    parts.push(`${stmts.length} 条语句已通过`)
  } else {
    parts.push('执行完成')
  }
  if (typeof result.total_elapsed_ms === 'number') {
    parts.push(`${result.total_elapsed_ms} ms`)
  }

  return {
    summaryText: parts.join(' · '),
    elapsedMs: result.total_elapsed_ms,
    rowCount: hasResultSet ? totalRows : undefined,
    affectedRows: totalAffected,
    statementCount: stmts.length,
  }
}

export function recordToPersistedState(record: InlineSqlRunRecord): PersistedRunbookStepState {
  const result = record.result
  const stmtErr = (result?.results || []).find((s) => Boolean(s.error))?.error
  const isError = Boolean(record.error || (result && (!result.ok || result.error || stmtErr)))
  const metrics = summarizeRunResult(result, record.error)
  const targetLabel = formatTargetLabel(record.target)
  const targetIsProd = result ? result.is_prod : record.target.is_prod
  const riskLevel = result?.classification?.risk_level || classifySql(record.sql).risk_level

  return {
    status: isError ? 'failed' : 'succeeded',
    summaryText: metrics.summaryText,
    error: isError ? metrics.error || record.error || '执行失败' : undefined,
    elapsedMs: metrics.elapsedMs,
    rowCount: metrics.rowCount,
    affectedRows: metrics.affectedRows,
    statementCount: metrics.statementCount,
    targetLabel,
    targetIsProd,
    completedAt: Date.now(),
    riskLevel,
  }
}

export function truncateSingleLine(text: string, maxLen = 120): string {
  const clean = text.replace(/\r?\n/g, ' ').replace(/\s+/g, ' ').trim()
  return clean.length > maxLen ? `${clean.slice(0, maxLen - 1)}…` : clean
}

export interface RunbookSummaryStepInput {
  step: SqlRunbookStep
  status: RunbookStepStatus
  persisted?: PersistedRunbookStepState
  liveRun?: InlineSqlRunRecord
}

export function formatRunbookSummaryMarkdown(params: {
  items: RunbookSummaryStepInput[]
  activeTarget?: ProjectDatabaseTarget | null
}): string {
  const { items, activeTarget } = params
  const executedTarget =
    items.find((it) => it.liveRun?.target)?.liveRun?.target ||
    activeTarget ||
    null

  let targetText = ''
  const persistedTargetItem = items.find((it) => it.persisted?.targetLabel)
  if (persistedTargetItem?.persisted?.targetLabel) {
    targetText = `${persistedTargetItem.persisted.targetLabel}${persistedTargetItem.persisted.targetIsProd ? ' [PROD]' : ''}`
  } else if (executedTarget) {
    targetText = `${formatTargetLabel(executedTarget)}${executedTarget.is_prod ? ' [PROD]' : ''}`
  }

  const succeededItems = items.filter((it) => it.status === 'succeeded')
  const failedItems = items.filter((it) => it.status === 'failed')
  const skippedItems = items.filter((it) => it.status === 'skipped')
  const haltedItems = items.filter((it) => it.status === 'halted')

  const lines: string[] = []
  const targetSuffix = targetText ? `（目标库：\`${targetText}\`）` : ''

  if (failedItems.length === 0) {
    lines.push(`已完成以下 ${succeededItems.length} 项 SQL 执行${targetSuffix}：`)
  } else {
    const targetPart = targetText ? `目标库：\`${targetText}\`，` : ''
    lines.push(
      `SQL 交付清单执行汇报（${targetPart}已通过 ${succeededItems.length}/${items.length}，失败 ${failedItems.length}）：`,
    )
  }

  for (const item of items) {
    if (
      failedItems.length === 0 &&
      item.status === 'pending' &&
      succeededItems.length > 0 &&
      haltedItems.length === 0 &&
      skippedItems.length === 0
    ) {
      continue
    }

    const label = `\`${item.step.label}\``
    if (item.status === 'succeeded') {
      const detail = item.persisted?.manual
        ? '已手动确认完成'
        : item.persisted?.summaryText || '执行通过'
      lines.push(`${item.step.order}. ✓ ${label} — ${detail}`)
    } else if (item.status === 'failed') {
      const err = truncateSingleLine(item.persisted?.error || item.liveRun?.error || '执行失败')
      lines.push(`${item.step.order}. ✗ ${label} — 失败：${err}`)
    } else if (item.status === 'skipped') {
      lines.push(`${item.step.order}. ⊘ ${label} — 已跳过`)
    } else if (item.status === 'halted') {
      lines.push(`${item.step.order}. ⏸ ${label} — 未执行（前置步骤失败已中止）`)
    } else if (item.status === 'running') {
      lines.push(`${item.step.order}. ⋯ ${label} — 执行中`)
    } else {
      lines.push(`${item.step.order}. ○ ${label} — 待执行`)
    }
  }

  return lines.join('\n')
}
