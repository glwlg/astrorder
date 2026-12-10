import type {
  CapturedSnapshot,
  EventDiffPayload,
  ExtensionSettings,
  RuleState,
  WatchRule,
} from './types'

export const DEFAULT_AUTH_REDIRECT_PATTERNS = 'login,signin,sso,cas/login,oauth,authorize,auth/login,passport'

export function matchesUrlPattern(url: string, pattern: string): boolean {
  const target = (url || '').trim()
  const raw = (pattern || '').trim()
  if (!raw || raw === '*' || raw === '<all_urls>') return true
  if (!target) return false
  if (raw.startsWith('/') && raw.lastIndexOf('/') > 0) {
    const lastSlash = raw.lastIndexOf('/')
    const body = raw.slice(1, lastSlash)
    const flags = raw.slice(lastSlash + 1)
    try {
      return new RegExp(body, flags || 'i').test(target)
    } catch {
      return target.toLowerCase().includes(raw.toLowerCase())
    }
  }
  if (raw.includes('*')) {
    const escaped = raw.replace(/[.+?^${}()|[\]\\]/g, '\\$&').replace(/\*/g, '.*')
    try {
      return new RegExp(`^${escaped}$`, 'i').test(target) || new RegExp(escaped, 'i').test(target)
    } catch {
      return target.toLowerCase().includes(raw.replace(/\*/g, '').toLowerCase())
    }
  }
  return target.toLowerCase().includes(raw.toLowerCase())
}

export function extractNumber(text: string): number | null {
  if (!text) return null
  const cleaned = text.replace(/,/g, '')
  const match = cleaned.match(/-?\d+(?:\.\d+)?/)
  if (!match) return null
  const parsed = Number.parseFloat(match[0])
  return Number.isFinite(parsed) ? parsed : null
}

export function applyRedaction(text: string, patterns: string[]): string {
  if (!text) return ''
  let out = text
  for (const raw of patterns || []) {
    const trimmed = (raw || '').trim()
    if (!trimmed) continue
    try {
      const re = new RegExp(trimmed, 'gi')
      out = out.replace(re, '[已脱敏]')
    } catch {
      // Ignore malformed user regexes rather than crashing capture
    }
  }
  return out
}

export function redactSnapshot(
  snapshot: CapturedSnapshot,
  patterns: string[],
): CapturedSnapshot {
  if (!patterns || patterns.length === 0) return snapshot
  const redactedFields: Record<string, string> = {}
  for (const [k, v] of Object.entries(snapshot.fields || {})) {
    redactedFields[k] = applyRedaction(v, patterns)
  }
  const redactedRecords = snapshot.itemRecords
    ? snapshot.itemRecords.map((rec) => {
        const cleanRecFields: Record<string, string> = {}
        for (const [k, v] of Object.entries(rec.fields || {})) {
          cleanRecFields[k] = applyRedaction(v, patterns)
        }
        return {
          ...rec,
          text: applyRedaction(rec.text, patterns),
          title: applyRedaction(rec.title, patterns),
          fields: cleanRecFields,
        }
      })
    : undefined
  return {
    ...snapshot,
    text: applyRedaction(snapshot.text, patterns),
    items: (snapshot.items || []).map((item) => applyRedaction(item, patterns)),
    ...(redactedRecords ? { itemRecords: redactedRecords } : {}),
    fields: redactedFields,
  }
}

export function extractJsonPath(data: unknown, pathExpr: string): unknown {
  const expr = (pathExpr || '').trim()
  if (!expr) return data
  const normalized = expr.replace(/^\$\.?/, '')
  if (!normalized) return data

  const tokens = normalized.split('.').filter(Boolean)
  let current: unknown = data

  for (const token of tokens) {
    if (current === null || current === undefined) return undefined
    const arrMatch = token.match(/^([^\[]*)\[(\d*)\]$/)
    if (arrMatch) {
      const prop = arrMatch[1]
      const idxStr = arrMatch[2]
      if (prop) {
        if (typeof current !== 'object' || current === null) return undefined
        current = (current as Record<string, unknown>)[prop]
      }
      if (!Array.isArray(current)) return undefined
      if (idxStr === '') {
        // Return array as-is so subsequent tokens or caller can map over it
        continue
      }
      current = current[Number.parseInt(idxStr, 10)]
    } else if (Array.isArray(current)) {
      current = current.map((entry) =>
        entry && typeof entry === 'object' ? (entry as Record<string, unknown>)[token] : undefined,
      )
    } else if (typeof current === 'object') {
      current = (current as Record<string, unknown>)[token]
    } else {
      return undefined
    }
  }
  return current
}

export function normalizeXhrValue(
  value: unknown,
  itemField?: string,
): { text: string; items: string[] } {
  if (value === null || value === undefined) {
    return { text: '', items: [] }
  }
  if (Array.isArray(value)) {
    const items = value
      .map((entry) => {
        if (entry === null || entry === undefined) return ''
        if (typeof entry === 'string' || typeof entry === 'number' || typeof entry === 'boolean') {
          return String(entry).trim()
        }
        if (typeof entry === 'object') {
          const rec = entry as Record<string, unknown>
          if (itemField && itemField.trim()) {
            const fields = itemField.split(',').map((s) => s.trim()).filter(Boolean)
            const parts = fields
              .map((f) => extractJsonPath(rec, f))
              .filter((v) => v !== undefined && v !== null && String(v).trim() !== '')
              .map((v) => String(v).trim())
            if (parts.length > 0) return parts.join(' · ')
          }
          const summaryKeys = ['title', 'name', 'subject', 'taskName', 'processName', 'summary', 'id']
          const picked = summaryKeys
            .map((k) => rec[k])
            .filter((v) => typeof v === 'string' || typeof v === 'number')
            .slice(0, 3)
            .map((v) => String(v).trim())
          if (picked.length > 0) return picked.join(' · ')
          return JSON.stringify(rec).slice(0, 180)
        }
        return String(entry)
      })
      .filter(Boolean)
    return { text: items.join('\n'), items }
  }
  if (typeof value === 'object') {
    const json = JSON.stringify(value)
    return { text: json.slice(0, 2000), items: [] }
  }
  const str = String(value).trim()
  return { text: str, items: str ? [str] : [] }
}

function parseMinutes(hhmm: string): number | null {
  const m = (hhmm || '').trim().match(/^(\d{1,2}):(\d{2})$/)
  if (!m) return null
  const h = Number.parseInt(m[1], 10)
  const min = Number.parseInt(m[2], 10)
  if (h < 0 || h > 23 || min < 0 || min > 59) return null
  return h * 60 + min
}

export function getQuietHoursReason(now: Date, settings: ExtensionSettings): string | null {
  if (settings.workdaysOnly) {
    const day = now.getDay()
    if (day === 0 || day === 6) {
      return '已开启「仅工作日巡检」，周末自动暂停'
    }
  }
  if (!settings.quietHoursEnabled) return null
  const start = parseMinutes(settings.quietStart)
  const end = parseMinutes(settings.quietEnd)
  if (start === null || end === null || start === end) return null
  const cur = now.getHours() * 60 + now.getMinutes()
  const inWindow = start < end ? cur >= start && cur < end : cur >= start || cur < end
  if (inWindow) {
    return `夜间免打扰时段（${settings.quietStart}–${settings.quietEnd}）暂停巡检`
  }
  return null
}

export function isWithinQuietHours(now: Date, settings: ExtensionSettings): boolean {
  return getQuietHoursReason(now, settings) !== null
}

export function isLikelyAuthRedirect(
  requestedUrl: string,
  finalUrl: string,
  pageTitle: string,
  bodySnippet: string,
  customPatterns?: string,
): string | null {
  const patterns = (customPatterns || DEFAULT_AUTH_REDIRECT_PATTERNS)
    .split(',')
    .map((s) => s.trim().toLowerCase())
    .filter(Boolean)

  const reqLower = (requestedUrl || '').toLowerCase()
  const finalLower = (finalUrl || '').toLowerCase()
  if (finalLower && reqLower && finalLower !== reqLower) {
    for (const p of patterns) {
      if (!reqLower.includes(p) && finalLower.includes(p)) {
        return `页面重定向至登录地址（匹配 ${p}）`
      }
    }
  }
  const titleLower = (pageTitle || '').toLowerCase()
  if (
    titleLower.includes('登录') ||
    titleLower.includes('sign in') ||
    titleLower.includes('log in') ||
    titleLower.includes('统一身份认证') ||
    titleLower.includes('单点登录')
  ) {
    return `页面标题提示需要重新登录（${pageTitle}）`
  }
  const snippetLower = (bodySnippet || '').toLowerCase()
  if (
    snippetLower.includes('type="password"') &&
    (snippetLower.includes('登录') || snippetLower.includes('sign in') || snippetLower.includes('sso'))
  ) {
    return '页面出现密码登录表单，当前登录态可能已过期'
  }
  return null
}

function stableHash(input: string): string {
  let hash = 2166136261
  for (let i = 0; i < input.length; i++) {
    hash ^= input.charCodeAt(i)
    hash = Math.imul(hash, 16777619)
  }
  return (hash >>> 0).toString(16).padStart(8, '0')
}

function numericSkeleton(line: string): string {
  return (line || '').replace(/-?\d+(?:[.,]\d+)?/g, '#').replace(/\s+/g, ' ').trim()
}

/**
 * Returns true when an "added" line is actually just an existing counter/badge line
 * whose number decreased (e.g. "待办 5" -> "待办 4", "5" -> "4", "共 5 条" -> "共 4 条").
 */
export function isOnlyDecreasedCounterLine(addedLine: string, removedItems: string[]): boolean {
  const newNum = extractNumber(addedLine)
  if (newNum === null) return false
  const skel = numericSkeleton(addedLine)
  if (!skel.includes('#')) return false
  for (const rem of removedItems) {
    if (numericSkeleton(rem) !== skel) continue
    const oldNum = extractNumber(rem)
    if (oldNum !== null && newNum <= oldNum) {
      return true
    }
  }
  return false
}

function isTransientLoadingText(text: string): boolean {
  const trimmed = (text || '').trim().toLowerCase()
  if (!trimmed) return true
  return /^(加载中|正在加载|loading|please wait|刷新中)[.。…]*$/i.test(trimmed)
}

const TRANSIENT_EMPTY_GRACE_MS = 15_000

export interface EvaluationOutcome {
  shouldTrigger: boolean
  isBaseline: boolean
  reason: string
  diff: EventDiffPayload
  fingerprint: string
  nextState: RuleState
}

export function looksLikeHtmlPayload(text: string): boolean {
  const trimmed = (text || '').trimStart().slice(0, 128).toLowerCase()
  return (
    trimmed.startsWith('<!doctype') ||
    trimmed.startsWith('<html') ||
    trimmed.startsWith('<head') ||
    trimmed.startsWith('<body') ||
    trimmed.startsWith('<script') ||
    trimmed.startsWith('<?xml')
  )
}

export function evaluateSnapshot(
  rule: WatchRule,
  prev: RuleState | undefined,
  snapshot: CapturedSnapshot,
  nowMs = Date.now(),
): EvaluationOutcome {
  const prevState: RuleState = prev || { triggerCount: 0 }
  const cleanText = (snapshot.text || '').trim()
  const rawItems =
    snapshot.items && snapshot.items.length > 0
      ? snapshot.items
      : cleanText
        ? cleanText.split(/\r?\n/)
        : []
  const cleanItems = Array.from(
    new Set(rawItems.map((s) => s.trim()).filter(Boolean)),
  )
  const curNum = extractNumber(cleanText)
  const fpSource =
    rule.captureMode === 'list' || cleanItems.length > 1
      ? cleanItems.join('\n')
      : cleanText
  const fingerprint = stableHash(fpSource)

  const isFirst = prevState.lastCheckedAt === undefined && prevState.lastFingerprint === undefined

  // Protect against SPA refresh / loading-skeleton flicker (5 items -> 0 items for 500ms -> 4 items)
  const isTransientEmpty =
    !isFirst &&
    (cleanItems.length === 0 || isTransientLoadingText(cleanText)) &&
    (prevState.lastNonEmptyItems?.length || 0) > 0
  if (isTransientEmpty) {
    const emptySince = prevState.emptySinceAt || nowMs
    const withinGrace = nowMs - emptySince < TRANSIENT_EMPTY_GRACE_MS
    if (withinGrace) {
      return {
        shouldTrigger: false,
        isBaseline: false,
        reason: '页面短暂空态/加载中，保持基线防止误报',
        diff: { before: prevState.lastText || '', after: cleanText, summary: '加载中/空态防抖' },
        fingerprint: prevState.lastFingerprint || fingerprint,
        nextState: {
          ...prevState,
          emptySinceAt: emptySince,
          lastCheckedAt: nowMs,
          lastXhrRequest: snapshot.xhrRequest || prevState.lastXhrRequest,
          lastStatus: 'ok',
          lastError: undefined,
        },
      }
    }
  }

  const baselineItems =
    prevState.lastItems && prevState.lastItems.length > 0
      ? prevState.lastItems
      : prevState.lastNonEmptyItems || []

  const baseNextState: RuleState = {
    ...prevState,
    lastText: cleanText,
    lastItems: cleanItems,
    lastNonEmptyItems: cleanItems.length > 0 ? cleanItems : [],
    emptySinceAt: undefined,
    lastNumber: curNum,
    lastFingerprint: fingerprint,
    lastCheckedAt: nowMs,
    lastXhrRequest: snapshot.xhrRequest || prevState.lastXhrRequest,
    lastStatus: 'ok',
    lastError: undefined,
  }

  if (isFirst && rule.ignoreFirstSnapshot) {
    return {
      shouldTrigger: false,
      isBaseline: true,
      reason: '已建立首次基线快照',
      diff: { after: cleanText, summary: '已建立首次监控基线' },
      fingerprint,
      nextState: baseNextState,
    }
  }

  // Compute Set Diff for list/line items
  const prevSet = new Set(baselineItems)
  const curSet = new Set(cleanItems)
  const rawAddedItems = cleanItems.filter((item) => !prevSet.has(item))
  const removedItems = baselineItems.filter((item) => !curSet.has(item))

  // Filter out lines that only reflect a counter decreasing (e.g. "待办 5" -> "待办 4")
  const addedItems = rawAddedItems.filter((item) => !isOnlyDecreasedCounterLine(item, removedItems))

  const prevNum = prevState.lastNumber ?? null
  const numDelta =
    prevNum !== null && curNum !== null ? Number((curNum - prevNum).toFixed(4)) : undefined

  const diff: EventDiffPayload = {
    before: prevState.lastText || '',
    after: cleanText,
    added_items: addedItems.length > 0 ? addedItems : undefined,
    removed_items: removedItems.length > 0 ? removedItems : undefined,
    numeric_before: prevNum !== null ? prevNum : undefined,
    numeric_after: curNum !== null ? curNum : undefined,
    numeric_delta: numDelta,
  }

  // Evaluate configured condition
  let matched = false
  let reason = ''
  const changed = prevState.lastFingerprint !== fingerprint

  switch (rule.conditionType) {
    case 'list_added': {
      // Guard: if a single-value DOM counter simply dropped (e.g. 5 -> 4), never treat as added
      const singleCounterDropped =
        rule.captureMode === 'dom' &&
        baselineItems.length <= 1 &&
        cleanItems.length <= 1 &&
        prevNum !== null &&
        curNum !== null &&
        curNum <= prevNum

      if (!singleCounterDropped && addedItems.length > 0) {
        matched = true
        reason = `新增 ${addedItems.length} 项：${addedItems[0].slice(0, 64)}${addedItems.length > 1 ? ' 等' : ''}`
      }
      break
    }

    case 'number_increased':
      if (prevNum !== null && curNum !== null && curNum > prevNum) {
        matched = true
        reason = `数值增大：${prevNum} → ${curNum}（+${numDelta}）`
      } else if (prevNum === null && curNum !== null && curNum > 0 && !rule.ignoreFirstSnapshot) {
        matched = true
        reason = `检测到数值 ${curNum}`
      }
      break

    case 'number_gt': {
      const threshold = Number.parseFloat(rule.conditionValue || '0')
      if (curNum !== null && Number.isFinite(threshold) && curNum > threshold && changed) {
        matched = true
        reason = `数值 ${curNum} 大于阈值 ${threshold}`
      }
      break
    }

    case 'number_lt': {
      const threshold = Number.parseFloat(rule.conditionValue || '0')
      if (curNum !== null && Number.isFinite(threshold) && curNum < threshold && changed) {
        matched = true
        reason = `数值 ${curNum} 小于阈值 ${threshold}`
      }
      break
    }

    case 'contains': {
      const kw = (rule.conditionValue || '').trim()
      if (kw && cleanText.toLowerCase().includes(kw.toLowerCase()) && changed) {
        matched = true
        reason = `内容出现关键词「${kw}」`
      }
      break
    }

    case 'not_contains': {
      const kw = (rule.conditionValue || '').trim()
      if (kw && !cleanText.toLowerCase().includes(kw.toLowerCase()) && changed) {
        matched = true
        reason = `内容不再包含关键词「${kw}」`
      }
      break
    }

    case 'regex': {
      const expr = (rule.conditionValue || '').trim()
      if (expr && changed) {
        try {
          if (new RegExp(expr, 'i').test(cleanText)) {
            matched = true
            reason = `内容命中正则 /${expr}/`
          }
        } catch {
          matched = false
        }
      }
      break
    }

    default: // any_change
      if (changed) {
        matched = true
        if (addedItems.length > 0) {
          reason = `新增 ${addedItems.length} 项：${addedItems[0].slice(0, 64)}`
        } else if (prevNum !== null && curNum !== null && prevNum !== curNum) {
          reason = `数值变化：${prevNum} → ${curNum}`
        } else {
          reason = `元素内容已变更：${cleanText.slice(0, 90)}`
        }
      }
      break
  }

  diff.summary = reason || '无变更'

  if (!matched) {
    return {
      shouldTrigger: false,
      isBaseline: false,
      reason: '未满足触发条件',
      diff,
      fingerprint,
      nextState: baseNextState,
    }
  }

  // Cooldown check (prevent rapid duplicate spam)
  const cooldownMs = Math.max(0, (rule.cooldownSec || 0) * 1000)
  if (
    cooldownMs > 0 &&
    prevState.lastTriggeredAt &&
    nowMs - prevState.lastTriggeredAt < cooldownMs &&
    prevState.lastFingerprint === fingerprint
  ) {
    return {
      shouldTrigger: false,
      isBaseline: false,
      reason: '冷却期内跳过重复告警',
      diff,
      fingerprint,
      nextState: baseNextState,
    }
  }

  return {
    shouldTrigger: true,
    isBaseline: false,
    reason,
    diff,
    fingerprint,
    nextState: {
      ...baseNextState,
      lastTriggeredAt: nowMs,
      lastStatus: 'changed',
      triggerCount: (prevState.triggerCount || 0) + 1,
    },
  }
}

export function renderClientTemplate(
  tmpl: string,
  vars: Record<string, string>,
): string {
  return (tmpl || '').replace(/\{\{\s*([a-zA-Z0-9_.-]+)\s*\}\}/g, (_, key: string) => {
    return vars[key] ?? ''
  })
}

function isOpenableHttpUrl(raw: string | undefined): boolean {
  const s = (raw || '').trim()
  if (!s || !/^https?:\/\//i.test(s) || s.includes('*')) return false
  try {
    new URL(s)
    return true
  } catch {
    return false
  }
}

function normalizePatternToOpenableUrl(pattern: string | undefined): string {
  const s = (pattern || '').trim()
  if (!s || s.startsWith('/')) return ''
  if (isOpenableHttpUrl(s)) return s
  if (/^https?:\/\//i.test(s) && s.includes('*')) {
    const prefix = s.slice(0, s.indexOf('*')).trim()
    if (isOpenableHttpUrl(prefix)) return prefix
  }
  return ''
}

function isXhrApiEndpointUrl(rule: WatchRule, url: string, apiUrl?: string): boolean {
  if (rule.captureMode !== 'xhr') return false
  const clean = url.trim()
  if (!clean) return false
  if (apiUrl && clean === apiUrl.trim()) return true
  const xhrPat = (rule.xhrUrlPattern || '').trim()
  if (xhrPat && xhrPat !== '*' && matchesUrlPattern(clean, xhrPat)) return true
  return false
}

/**
 * Resolves the human-browsable effective webpage URL for notifications, logs,
 * and Astrorder links. For XHR/Fetch rules, strictly prefers the live webpage
 * or configured effective page URL (`urlPattern` / non-API `targetUrl`) over
 * the replayed JSON/GraphQL API endpoint URL.
 */
export function resolveRulePageUrl(
  rule: WatchRule,
  candidateUrl?: string,
  apiUrl?: string,
): string {
  const liveOk = isOpenableHttpUrl(candidateUrl) && !isXhrApiEndpointUrl(rule, candidateUrl!, apiUrl)
  if (liveOk) return candidateUrl!.trim()

  const patternUrl = normalizePatternToOpenableUrl(rule.urlPattern)
  const patternOk = Boolean(patternUrl) && !isXhrApiEndpointUrl(rule, patternUrl, apiUrl)
  const targetOk = isOpenableHttpUrl(rule.targetUrl) && !isXhrApiEndpointUrl(rule, rule.targetUrl, apiUrl)

  // If urlPattern uses a wildcard and targetUrl is a more specific matching page URL, prefer targetUrl
  if (
    targetOk &&
    patternOk &&
    (rule.urlPattern || '').includes('*') &&
    matchesUrlPattern(rule.targetUrl, rule.urlPattern)
  ) {
    return rule.targetUrl.trim()
  }
  if (patternOk) return patternUrl
  if (targetOk) return rule.targetUrl.trim()

  // Last-resort fallback (e.g. pure GET JSON API rule with no effective page URL)
  if (isOpenableHttpUrl(rule.targetUrl)) return rule.targetUrl.trim()
  if (isOpenableHttpUrl(candidateUrl)) return candidateUrl!.trim()
  return ''
}
