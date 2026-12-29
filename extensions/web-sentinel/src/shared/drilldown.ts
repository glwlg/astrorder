import {
  DEFAULT_AUTH_REDIRECT_PATTERNS,
  extractJsonPath,
  isLikelyAuthRedirect,
  matchesUrlPattern,
  renderClientTemplate,
} from './engine'
import { normalizeWebUrl } from './scrape'
import type {
  CapturedItemRecord,
  ExecuteActionPayload,
  RuleItemMeta,
  SentinelActionKind,
  SentinelActionStep,
  SentinelActionStepType,
  SentinelActionStyle,
  SentinelActionTemplate,
  SentinelApiReplaySpec,
  SentinelFormField,
  WatchDrilldownField,
  WatchDrilldownProfile,
  WatchDrilldownSubField,
  WatchRule,
  WatchRuleCatalogEntry,
  WatchRuleCatalogField,
  WatchRuleCatalogSubtype,
} from './types'

export const MAX_DRILLDOWN_ITEMS_PER_TICK = 10
export const MAX_PENDING_DETAIL_REFRESH_PER_TICK = 3
export const DEFAULT_REFRESH_INTERVAL_MIN = 10
export const AUTH_EXPIRED_ERROR = '目标页面登录已过期，请先重新登录后重试'
export const SELECTOR_NOT_FOUND_ERROR = '未找到页面操作按钮（选择器已变化）'

const COMMON_ID_KEYS = [
  'id',
  'item_id',
  'itemid',
  'task_id',
  'taskid',
  'affair_id',
  'affairid',
  'flow_id',
  'flowid',
  'process_id',
  'processid',
  'order_id',
  'orderid',
  'ticket_id',
  'ticketid',
  'doc_id',
  'docid',
  'record_id',
  'recordid',
  'sn',
  'uuid',
]

const COMMON_TITLE_KEYS = [
  'title',
  'subject',
  'taskName',
  'processName',
  'name',
  'summary',
  'affairTitle',
  'docTitle',
]

const COMMON_URL_KEYS = [
  'detail_url',
  'detailUrl',
  'pc_url',
  'pcUrl',
  'open_url',
  'openUrl',
  'form_url',
  'formUrl',
  'jump_url',
  'jumpUrl',
  'url',
  'link',
  'href',
]

function randomShortId(prefix: string): string {
  return `${prefix}_${Date.now().toString(36)}_${Math.random().toString(36).slice(2, 6)}`
}

export function createEmptyDrilldownSubField(
  partial?: Partial<WatchDrilldownSubField>,
): WatchDrilldownSubField {
  return {
    id: randomShortId('dsf'),
    name: '',
    selector: '',
    extractType: 'text',
    attrName: '',
    ...partial,
  }
}

export function createEmptyDrilldownField(
  partial?: Partial<WatchDrilldownField>,
): WatchDrilldownField {
  return {
    id: randomShortId('df'),
    name: '',
    selector: '',
    extractType: 'text',
    attrName: '',
    ...partial,
  }
}

export function createEmptyActionStep(
  partial?: Partial<SentinelActionStep>,
): SentinelActionStep {
  return {
    type: 'click',
    selector: '',
    optional: false,
    ...partial,
  }
}

export function createEmptyActionTemplate(
  partial?: Partial<SentinelActionTemplate>,
): SentinelActionTemplate {
  return {
    id: randomShortId('act'),
    label: '',
    kind: 'dom_steps',
    style: 'primary',
    high_risk: false,
    supports_input: false,
    requires_input: false,
    input_selector: '',
    default_input: '',
    input_placeholder: '',
    steps: [],
    ...partial,
  }
}

export function createEmptyDrilldownProfile(
  partial?: Partial<WatchDrilldownProfile>,
): WatchDrilldownProfile {
  return {
    id: randomShortId('sub'),
    name: '新详情分型',
    matchUrlPattern: '',
    matchKeyword: '',
    matchField: '',
    matchFieldPattern: '',
    detailMode: 'tab',
    linkField: '',
    detailUrlTemplate: '',
    clickTargetSelector: '',
    autoExtractBody: true,
    captureScreenshot: false,
    refreshPendingDetails: false,
    refreshIntervalMin: DEFAULT_REFRESH_INTERVAL_MIN,
    fields: [],
    actions: [],
    ...partial,
  }
}

export function normalizeMultilineDetailText(raw: string, maxLen = 2000): string {
  const normalized = (raw || '')
    .replace(/\r\n?/g, '\n')
    .split('\n')
    .map((line) => line.replace(/[ \t\f\v\u00a0]+/g, ' ').trim())
    .filter((line, idx, arr) => line.length > 0 || (idx > 0 && arr[idx - 1].length > 0))
    .join('\n')
    .replace(/\n{3,}/g, '\n\n')
    .trim()
  if (maxLen > 0 && normalized.length > maxLen) {
    return normalized.slice(0, maxLen).trimEnd()
  }
  return normalized
}

export function formatCompositeListRows(
  rows: Array<Array<string | null | undefined>>,
  joiner = ' · ',
  maxItems = 30,
): string {
  const sep = joiner === '' ? ' ' : joiner
  const limit = Math.max(1, Math.min(100, Number(maxItems) || 30))
  const lines: string[] = []
  for (const row of rows || []) {
    if (lines.length >= limit) break
    const parts = (row || [])
      .map((cell) => String(cell ?? '').replace(/\s+/g, ' ').trim())
      .filter(Boolean)
    if (parts.length > 0) {
      lines.push(parts.join(sep))
    }
  }
  return lines.join('\n').slice(0, 2000).trimEnd()
}

export function sanitizeFormFields(raw: unknown): SentinelFormField[] {
  if (!Array.isArray(raw)) return []
  const out: SentinelFormField[] = []
  const seen = new Set<string>()
  for (const entry of raw) {
    if (!entry || typeof entry !== 'object') continue
    const obj = entry as Record<string, unknown>
    const key = String(obj.key ?? obj.label ?? '').replace(/\s+/g, ' ').trim().slice(0, 64)
    if (!key) continue
    const lowerKey = key.toLowerCase()
    if (seen.has(lowerKey)) continue
    const rawOpts = Array.isArray(obj.options) ? obj.options : []
    const opts: string[] = []
    const seenOpt = new Set<string>()
    for (const o of rawOpts) {
      const txt = String(o ?? '').replace(/\s+/g, ' ').trim().slice(0, 80)
      if (!txt || seenOpt.has(txt)) continue
      seenOpt.add(txt)
      opts.push(txt)
      if (opts.length >= 40) break
    }
    if (opts.length === 0) continue
    seen.add(lowerKey)
    const label = String(obj.label ?? key).replace(/\s+/g, ' ').trim().slice(0, 64) || key
    const selector = String(obj.selector ?? '').trim().slice(0, 320)
    const currentValue = String(obj.current_value ?? obj.currentValue ?? '').replace(/\s+/g, ' ').trim().slice(0, 80)
    const placeholder = String(obj.placeholder ?? '').replace(/\s+/g, ' ').trim().slice(0, 80)
    out.push({
      key,
      ...(label !== key ? { label } : { label }),
      kind: 'select',
      ...(selector ? { selector } : {}),
      options: opts,
      ...(currentValue ? { current_value: currentValue } : {}),
      ...(obj.required ? { required: true } : {}),
      ...(placeholder ? { placeholder } : {}),
    })
    if (out.length >= 16) break
  }
  return out
}

export function mergeFormFields(
  base?: SentinelFormField[],
  incoming?: SentinelFormField[],
): SentinelFormField[] {
  const cleanBase = sanitizeFormFields(base)
  const cleanInc = sanitizeFormFields(incoming)
  if (cleanInc.length === 0) return cleanBase
  if (cleanBase.length === 0) return cleanInc
  const byKey = new Map<string, SentinelFormField>()
  const order: string[] = []
  for (const f of cleanBase) {
    const lk = f.key.toLowerCase()
    byKey.set(lk, f)
    order.push(lk)
  }
  for (const f of cleanInc) {
    const lk = f.key.toLowerCase()
    if (!byKey.has(lk)) order.push(lk)
    byKey.set(lk, f)
  }
  return order.slice(0, 16).map((lk) => byKey.get(lk)!)
}

export function sanitizeFormValues(raw: unknown): Record<string, string> {
  if (!raw || typeof raw !== 'object' || Array.isArray(raw)) return {}
  const out: Record<string, string> = {}
  for (const [k, v] of Object.entries(raw as Record<string, unknown>)) {
    const ck = String(k || '').replace(/\s+/g, ' ').trim().slice(0, 64)
    const cv = String(v ?? '').replace(/\s+/g, ' ').trim().slice(0, 200)
    if (ck && cv) {
      out[ck] = cv
    }
  }
  return out
}

export function computeDetailContentHash(
  fields?: Record<string, string>,
  body?: string,
  formFields?: SentinelFormField[],
): string {
  const entries = Object.entries(fields || {})
    .map(([k, v]) => [k.trim(), (v || '').replace(/\r\n?/g, '\n').trim()] as const)
    .filter(([k, v]) => k.length > 0 && v.length > 0)
    .sort(([a], [b]) => (a < b ? -1 : a > b ? 1 : 0))
  const cleanBody = (body || '').replace(/\r\n?/g, '\n').trim()
  const cleanForms = sanitizeFormFields(formFields)
  if (entries.length === 0 && !cleanBody && cleanForms.length === 0) return ''
  const formSig = cleanForms
    .map((f) => `${f.key}:${f.required ? '1' : '0'}:${f.current_value || ''}:${f.options.join('|')}`)
    .sort()
    .join('\u001d')
  const serialized =
    entries.map(([k, v]) => `${k}=${v}`).join('\u001e') +
    '\u001f' +
    cleanBody +
    (formSig ? '\u001c' + formSig : '')
  return stableItemHash(serialized)
}

export function clampRefreshIntervalMin(raw?: number): number {
  const n = Number(raw)
  if (!Number.isFinite(n) || n <= 0) return DEFAULT_REFRESH_INTERVAL_MIN
  return Math.max(2, Math.min(180, Math.round(n)))
}

// ============================================================================
// Stable Deterministic Item ID & Auto-Reconciliation Tracking
// ============================================================================

export function stableItemHash(input: string): string {
  let h1 = 2166136261
  let h2 = 0x811c9dc5 ^ 0x9e3779b9
  for (let i = 0; i < input.length; i++) {
    const ch = input.charCodeAt(i)
    h1 ^= ch
    h1 = Math.imul(h1, 16777619)
    h2 ^= ch + i
    h2 = Math.imul(h2, 2246822519)
  }
  return (h1 >>> 0).toString(16).padStart(8, '0') + (h2 >>> 0).toString(16).padStart(8, '0')
}

export function lookupFieldCaseInsensitive(
  fields: Record<string, string> | undefined,
  fieldName: string,
): string {
  if (!fields || !fieldName.trim()) return ''
  const key = fieldName.trim()
  if (fields[key] !== undefined) return String(fields[key] || '').trim()
  const lower = key.toLowerCase()
  for (const [k, v] of Object.entries(fields)) {
    if (k.toLowerCase() === lower) {
      return String(v || '').trim()
    }
  }
  return ''
}

export function computeStableItemId(
  ruleId: string,
  item: { text: string; detailUrl?: string; fields?: Record<string, string> },
): string {
  const cleanRuleId = (ruleId || 'rule').trim()
  if (item.fields) {
    for (const idKey of COMMON_ID_KEYS) {
      const val = lookupFieldCaseInsensitive(item.fields, idKey)
      if (val && val.length <= 160) {
        return `wsi_${stableItemHash(`${cleanRuleId}|id:${val}`)}`
      }
    }
  }
  const cleanUrl = (item.detailUrl || '').trim()
  if (cleanUrl && /^https?:\/\//i.test(cleanUrl)) {
    return `wsi_${stableItemHash(`${cleanRuleId}|url:${cleanUrl}`)}`
  }
  const normalizedText = (item.text || '').replace(/\s+/g, ' ').trim()
  return `wsi_${stableItemHash(`${cleanRuleId}|txt:${normalizedText}`)}`
}

export const FAILED_DETAIL_RETRY_MS = 90_000

export function computeDetailRetryDelayMs(refreshIntervalMin: number | undefined, failed: boolean): number {
  const fullMs = clampRefreshIntervalMin(refreshIntervalMin) * 60_000
  if (!failed) return fullMs
  return Math.min(fullMs, FAILED_DETAIL_RETRY_MS)
}

export function extractPopulatedFieldKeys(fields?: Record<string, string>): string[] {
  return Object.entries(fields || {})
    .map(([k, v]) => [k.trim(), (v || '').trim()] as const)
    .filter(([k, v]) => k.length > 0 && v.length > 0)
    .map(([k]) => k)
    .sort()
}

export interface DetailRegressionCheckResult {
  accept: boolean
  reason?: 'empty' | 'unchanged' | 'partial_regression'
  fieldKeys: string[]
  fieldCount: number
  bodyLen: number
}

/**
 * Guards periodic detail refreshes against overwriting a previously complete
 * detail capture with a degraded/partial async render (e.g. Weaver OA sign list
 * or dropdown not finished loading yet).
 */
export function evaluateRefreshedDetailCandidate(
  prev: Pick<RuleItemMeta, 'detailHash' | 'detailFieldCount' | 'detailFieldKeys' | 'detailBodyLen'> | undefined,
  next: {
    drilledFields?: Record<string, string>
    detailBody?: string
    detailHash: string
  },
): DetailRegressionCheckResult {
  const fieldKeys = extractPopulatedFieldKeys(next.drilledFields)
  const fieldCount = fieldKeys.length
  const bodyLen = (next.detailBody || '').trim().length

  if (!next.detailHash || (fieldCount === 0 && bodyLen === 0)) {
    return { accept: false, reason: 'empty', fieldKeys, fieldCount, bodyLen }
  }
  if (prev?.detailHash && next.detailHash === prev.detailHash) {
    return { accept: false, reason: 'unchanged', fieldKeys, fieldCount, bodyLen }
  }

  const prevCount = prev?.detailFieldCount || 0
  if (prevCount > 0 && fieldCount < prevCount) {
    const nextKeySet = new Set(fieldKeys.map((k) => k.toLowerCase()))
    const prevKeys = prev?.detailFieldKeys || []
    const lostKnownField =
      prevKeys.length > 0
        ? prevKeys.some((k) => !nextKeySet.has(k.toLowerCase()))
        : true
    if (lostKnownField) {
      return { accept: false, reason: 'partial_regression', fieldKeys, fieldCount, bodyLen }
    }
  }

  const prevBodyLen = prev?.detailBodyLen || 0
  if (prevCount === 0 && fieldCount === 0 && prevBodyLen >= 200 && bodyLen < Math.floor(prevBodyLen * 0.6)) {
    return { accept: false, reason: 'partial_regression', fieldKeys, fieldCount, bodyLen }
  }

  return { accept: true, fieldKeys, fieldCount, bodyLen }
}

export function isDirectDetailUrl(
  url: string | undefined,
  rule: WatchRule | undefined,
): boolean {
  const clean = (url || '').trim()
  if (!clean || !/^https?:\/\//i.test(clean)) return false
  return !isPortalListUrl(clean, rule)
}

export function isLikelyIntermediateRedirectUrl(url: string | undefined): boolean {
  const clean = (url || '').trim().toLowerCase()
  if (!clean || !/^https?:\/\//i.test(clean)) return true
  try {
    const u = new URL(clean)
    const pathAndQuery = `${u.pathname}${u.search}`.toLowerCase()
    if (
      /(?:^|\/)(?:sso|cas|oauth|authorize|redirect|jump|transfer|dispatch|openurl|logincheck|oalogin|ticket|ssologin)(?:\/|\?|$|\.)/i.test(
        pathAndQuery,
      ) ||
      /\/transit\/agent(?:\/|\?|$)/i.test(pathAndQuery)
    ) {
      return true
    }
    // Unconsumed SSO handoff query tokens before SPA replaces URL with the final detail hash route
    if (
      /(?:^|[?&])(?:ssotoken|sso_token|ticket|authcode)=/i.test(u.search) &&
      !/(?:^|[?&#/])(?:requestid|detail|id)=/i.test(u.hash)
    ) {
      return true
    }
    return false
  } catch {
    return false
  }
}

export interface TabCreationGuardContext {
  targetTabId: number
  targetWindowId?: number
  targetTabIndex?: number
  targetUrl?: string
  hasPendingManagedCreate?: boolean
}

function extractUrlHostname(raw: string | undefined): string {
  const clean = (raw || '').trim()
  if (!clean || !/^https?:\/\//i.test(clean)) return ''
  try {
    return new URL(clean).hostname.toLowerCase()
  } catch {
    return ''
  }
}

export function isSameHostUrl(urlA: string | undefined, urlB: string | undefined): boolean {
  const hostA = extractUrlHostname(urlA)
  const hostB = extractUrlHostname(urlB)
  return Boolean(hostA && hostB && hostA === hostB)
}

function isInternalBrowserUrl(initUrl: string): boolean {
  return (
    initUrl.startsWith('chrome://') ||
    initUrl.startsWith('chrome-extension://') ||
    initUrl.startsWith('edge://') ||
    initUrl.startsWith('brave://') ||
    initUrl.startsWith('devtools://') ||
    initUrl.startsWith('about:newtab')
  )
}

/**
 * Verifies that a newly created browser tab actually belongs to a click/open
 * triggered from `targetTabId`, preventing unrelated user tabs or concurrent
 * extension tabs from being hijacked as a drilldown detail tab while still
 * allowing Edge/Chrome `noopener` end-of-strip tabs and OA popup windows.
 */
export function isTabCreatedByTarget(
  createdTab: {
    id?: number
    openerTabId?: number
    windowId?: number
    index?: number
    pendingUrl?: string
    url?: string
  },
  ctx: TabCreationGuardContext,
): boolean {
  if (createdTab.id === undefined || createdTab.id === ctx.targetTabId) return false
  if (createdTab.openerTabId !== undefined) {
    return createdTab.openerTabId === ctx.targetTabId
  }
  if (ctx.hasPendingManagedCreate) return false

  const initUrl = (createdTab.pendingUrl || createdTab.url || '').trim().toLowerCase()
  if (isInternalBrowserUrl(initUrl)) {
    return false
  }

  const isBlankInitial = initUrl === '' || initUrl === 'about:blank'
  const sameHost = isSameHostUrl(ctx.targetUrl, initUrl)
  const sameWindow =
    ctx.targetWindowId === undefined ||
    createdTab.windowId === undefined ||
    createdTab.windowId === ctx.targetWindowId

  if (sameWindow) {
    // Adjacent insertion (standard rel="noopener" next-to-current)
    if (ctx.targetTabIndex !== undefined && createdTab.index !== undefined && createdTab.index === ctx.targetTabIndex + 1) {
      return true
    }
    // Edge Vertical Tabs / tab groups / background tabs often append `noopener` or blank `window.open` at strip end
    if (isBlankInitial || sameHost) {
      return true
    }
    return false
  }

  // Popup window opened via `window.open(url, '_blank', 'width=...,height=...')` (different windowId, no openerTabId)
  return isBlankInitial || sameHost
}

/**
 * Edge/Chromium sometimes assigns `openerTabId` to the window's active tab instead of
 * the background portal tab when an inactive tab executes `window.open('', '_blank')`.
 * Watch such same-window blank/same-host tabs via `tabs.onUpdated` and only claim them
 * once their URL actually lands on the target host (never hijacking unrelated user tabs).
 */
export function shouldWatchPendingCreatedTab(
  createdTab: {
    id?: number
    openerTabId?: number
    windowId?: number
    pendingUrl?: string
    url?: string
  },
  ctx: TabCreationGuardContext,
): boolean {
  if (createdTab.id === undefined || createdTab.id === ctx.targetTabId) return false
  if (ctx.hasPendingManagedCreate) return false
  const sameWindow =
    ctx.targetWindowId === undefined ||
    createdTab.windowId === undefined ||
    createdTab.windowId === ctx.targetWindowId
  if (!sameWindow) return false
  const initUrl = (createdTab.pendingUrl || createdTab.url || '').trim().toLowerCase()
  if (isInternalBrowserUrl(initUrl)) return false
  return initUrl === '' || initUrl === 'about:blank' || isSameHostUrl(ctx.targetUrl, initUrl)
}

export function validateExtractedDetailResult(params: {
  finalUrl: string
  fields: Record<string, string>
  body: string
  configuredFieldCount: number
  rule: WatchRule | undefined
  portalDiagnostic?: string
}): { valid: boolean; diagnostic?: string } {
  const matchedFieldCount = Object.keys(params.fields || {}).length
  const hasBody = Boolean((params.body || '').trim())
  if (isPortalListUrl(params.finalUrl, params.rule) && matchedFieldCount === 0) {
    return {
      valid: false,
      diagnostic:
        params.portalDiagnostic || '打开的页面仍停留在来源列表页，未成功跳转到详情页',
    }
  }
  if (params.configuredFieldCount > 0 && matchedFieldCount === 0) {
    return {
      valid: false,
      diagnostic: '详情页未匹配到任何已配置的详情字段，已跳过以防非详情页内容污染',
    }
  }
  if (matchedFieldCount === 0 && !hasBody) {
    return {
      valid: false,
      diagnostic: '详情页未提取到有效字段或正文内容',
    }
  }
  return { valid: true }
}

const PRIORITY_SOURCE_FIELD_KEYS = [
  'id',
  'affairId',
  'objectId',
  'requestId',
  'requestid',
  'taskId',
  'workItemId',
  'billCode',
  'appName',
]

export function compactSourceFields(fields?: Record<string, string>): Record<string, string> | undefined {
  if (!fields) return undefined
  const out: Record<string, string> = {}
  const keys = Object.keys(fields)
  const ordered = [
    ...PRIORITY_SOURCE_FIELD_KEYS.filter((k) => Object.prototype.hasOwnProperty.call(fields, k)),
    ...keys.filter((k) => !PRIORITY_SOURCE_FIELD_KEYS.includes(k)),
  ]
  for (const k of ordered) {
    if (Object.keys(out).length >= 16) break
    const v = String(fields[k] ?? '').trim()
    if (!v || v.length > 240) continue
    out[k] = v
  }
  return Object.keys(out).length > 0 ? out : undefined
}

export function buildItemMetaMap(
  ruleId: string,
  items: string[],
  itemRecords?: CapturedItemRecord[],
  prevMeta?: Record<string, RuleItemMeta>,
): Record<string, RuleItemMeta> {
  const recordMap = new Map<string, CapturedItemRecord>()
  for (const rec of itemRecords || []) {
    const key = (rec.text || '').trim()
    if (key && !recordMap.has(key)) {
      recordMap.set(key, rec)
    }
  }

  const next: Record<string, RuleItemMeta> = {}
  for (const rawText of (items || []).slice(0, 200)) {
    const text = (rawText || '').trim()
    if (!text) continue
    const rec = recordMap.get(text)
    const existing = prevMeta?.[text]
    const detailUrl = rec?.detailUrl || existing?.detailUrl
    const sourceFields = compactSourceFields(rec?.fields) || existing?.sourceFields
    const title = (rec?.title || existing?.title || text).trim().slice(0, 180)
    const itemId =
      existing?.itemId ||
      computeStableItemId(ruleId, {
        text,
        detailUrl,
        fields: rec?.fields || sourceFields,
      })
    next[text] = {
      itemId,
      title,
      ...(detailUrl ? { detailUrl } : {}),
      ...(sourceFields ? { sourceFields } : {}),
      ...(existing?.detailHash ? { detailHash: existing.detailHash } : {}),
      ...(existing?.detailFieldCount !== undefined ? { detailFieldCount: existing.detailFieldCount } : {}),
      ...(existing?.detailFieldKeys?.length ? { detailFieldKeys: existing.detailFieldKeys } : {}),
      ...(existing?.detailBodyLen !== undefined ? { detailBodyLen: existing.detailBodyLen } : {}),
      ...(existing?.detailRefreshedAt ? { detailRefreshedAt: existing.detailRefreshedAt } : {}),
      ...(existing?.detailRetryAfter ? { detailRetryAfter: existing.detailRetryAfter } : {}),
      ...(existing?.detailDiagnostic ? { detailDiagnostic: existing.detailDiagnostic } : {}),
    }
  }
  return next
}

export function resolveRemovedItems(
  ruleId: string,
  removedItemTexts: string[] | undefined,
  prevMeta?: Record<string, RuleItemMeta>,
): { removed_item_ids: string[]; removed_item_titles: string[] } {
  const ids: string[] = []
  const titles: string[] = []
  const seenIds = new Set<string>()

  for (const rawText of removedItemTexts || []) {
    const text = (rawText || '').trim()
    if (!text) continue
    const meta = prevMeta?.[text]
    const itemId = meta?.itemId || computeStableItemId(ruleId, { text })
    if (seenIds.has(itemId)) continue
    seenIds.add(itemId)
    ids.push(itemId)
    titles.push((meta?.title || text).slice(0, 180))
  }
  return { removed_item_ids: ids, removed_item_titles: titles }
}

// ============================================================================
// XHR Item Record Extraction & Link Resolution
// ============================================================================

function flattenRecordFields(
  obj: Record<string, unknown>,
  prefix = '',
  depth = 0,
  out: Record<string, string> = {},
): Record<string, string> {
  if (depth > 2) return out
  for (const [k, v] of Object.entries(obj)) {
    if (Object.keys(out).length >= 45) break
    if (v === null || v === undefined) continue
    const fullKey = prefix ? `${prefix}.${k}` : k
    if (typeof v === 'string' || typeof v === 'number' || typeof v === 'boolean') {
      const s = String(v).trim()
      if (s) out[fullKey] = s.slice(0, 500)
    } else if (typeof v === 'object' && !Array.isArray(v)) {
      flattenRecordFields(v as Record<string, unknown>, fullKey, depth + 1, out)
    }
  }
  return out
}

function isPlausibleHref(raw: string): boolean {
  const s = (raw || '').trim()
  if (!s) return false
  if (/^https?:\/\//i.test(s)) return true
  if (s.startsWith('/') && !s.startsWith('//') && s.length > 1) return true
  if (s.startsWith('//') && s.length > 4) return true
  return false
}

export function resolveItemDetailUrl(
  record: Pick<CapturedItemRecord, 'detailUrl' | 'fields'> | undefined,
  linkField?: string,
  baseUrl?: string,
): string {
  const cleanBase = (baseUrl || '').trim()
  const tryNormalize = (raw: string): string => {
    const trimmed = (raw || '').trim()
    if (!trimmed || trimmed.startsWith('#') || /^javascript:/i.test(trimmed)) return ''
    if (/^https?:\/\//i.test(trimmed)) return trimmed
    if (cleanBase && isPlausibleHref(trimmed)) {
      const resolved = normalizeWebUrl(trimmed, cleanBase)
      return /^https?:\/\//i.test(resolved) ? resolved : ''
    }
    return ''
  }

  if (record && linkField?.trim()) {
    const rawByField = lookupFieldCaseInsensitive(record.fields, linkField)
    const normalized = tryNormalize(rawByField)
    if (normalized) return normalized
  }

  if (record?.detailUrl) {
    const normalized = tryNormalize(record.detailUrl)
    if (normalized) return normalized
  }

  if (record?.fields) {
    for (const key of COMMON_URL_KEYS) {
      const raw = lookupFieldCaseInsensitive(record.fields, key)
      if (!raw) continue
      const normalized = tryNormalize(raw)
      if (normalized) return normalized
    }
  }

  return ''
}

function formatXhrArrayEntryText(entry: unknown, itemField?: string): string {
  if (entry === null || entry === undefined) return ''
  if (typeof entry === 'string' || typeof entry === 'number' || typeof entry === 'boolean') {
    return String(entry).trim()
  }
  if (typeof entry === 'object') {
    const rec = entry as Record<string, unknown>
    if (itemField && itemField.trim()) {
      const fields = itemField
        .split(',')
        .map((s) => s.trim())
        .filter(Boolean)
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
}

export function extractXhrItemRecords(
  value: unknown,
  itemField?: string,
  baseUrl?: string,
): CapturedItemRecord[] {
  if (!Array.isArray(value)) return []
  const records: CapturedItemRecord[] = []
  const seenText = new Set<string>()

  value.forEach((entry, idx) => {
    const text = formatXhrArrayEntryText(entry, itemField)
    if (!text || seenText.has(text)) return
    seenText.add(text)

    if (entry && typeof entry === 'object' && !Array.isArray(entry)) {
      const recObj = entry as Record<string, unknown>
      const fields = flattenRecordFields(recObj)
      let title = ''
      for (const tk of COMMON_TITLE_KEYS) {
        const val = lookupFieldCaseInsensitive(fields, tk)
        if (val) {
          title = val
          break
        }
      }
      if (!title) title = text
      const detailUrl = resolveItemDetailUrl({ fields }, undefined, baseUrl)
      records.push({
        text,
        title: title.slice(0, 180),
        ...(detailUrl ? { detailUrl } : {}),
        fields,
        rowIndex: idx,
      })
    } else {
      records.push({
        text,
        title: text.slice(0, 180),
        fields: {},
        rowIndex: idx,
      })
    }
  })

  return records
}

// ============================================================================
// Multi-Type Portal Drilldown Profile Matching
// ============================================================================

export function matchesTextRule(text: string, pattern: string): boolean {
  const raw = (pattern || '').trim()
  if (!raw) return true
  const haystack = (text || '').trim()
  if (!haystack) return false

  if (raw.startsWith('/') && raw.lastIndexOf('/') > 0) {
    const lastSlash = raw.lastIndexOf('/')
    const body = raw.slice(1, lastSlash)
    const flags = raw.slice(lastSlash + 1)
    try {
      return new RegExp(body, flags || 'i').test(haystack)
    } catch {
      return haystack.toLowerCase().includes(raw.toLowerCase())
    }
  }

  const tokens = raw
    .split(/[|,，]/)
    .map((s) => s.trim())
    .filter(Boolean)
  if (tokens.length === 0) return true

  const lowerHaystack = haystack.toLowerCase()
  return tokens.some((tok) => {
    if (tok.includes('*')) {
      const escaped = tok.replace(/[.+?^${}()|[\]\\]/g, '\\$&').replace(/\*/g, '.*')
      try {
        return new RegExp(escaped, 'i').test(haystack)
      } catch {
        return lowerHaystack.includes(tok.replace(/\*/g, '').toLowerCase())
      }
    }
    return lowerHaystack.includes(tok.toLowerCase())
  })
}

function hasAnyMatchConstraint(profile: WatchDrilldownProfile): boolean {
  return Boolean(
    profile.matchUrlPattern?.trim() ||
      profile.matchKeyword?.trim() ||
      profile.matchField?.trim() ||
      profile.matchFieldPattern?.trim(),
  )
}

export interface ProfileMatchContext {
  itemText: string
  title?: string
  detailUrl?: string
  fields?: Record<string, string>
  pageUrl?: string
}

export interface ProfileMatchResult {
  profile: WatchDrilldownProfile
  resolvedDetailUrl: string
}

export function interpolateDetailUrlTemplate(
  template: string | undefined,
  ctx: Pick<ProfileMatchContext, 'fields' | 'title' | 'itemText' | 'pageUrl'>,
): string {
  const raw = (template || '').trim()
  if (!raw || raw.startsWith('#') || /^javascript:/i.test(raw)) return ''

  let missingPlaceholder = false
  const interpolated = raw.replace(/\{\{\s*([a-zA-Z0-9_.-]+)\s*\}\}/g, (_, key: string) => {
    const k = key.trim()
    let val = lookupFieldCaseInsensitive(ctx.fields, k)
    if (!val) {
      const lower = k.toLowerCase()
      if (lower === 'title') {
        val = (ctx.title || '').trim()
      } else if (lower === 'itemtext' || lower === 'item_text') {
        val = (ctx.itemText || '').trim()
      }
    }
    if (!val) {
      missingPlaceholder = true
      return ''
    }
    return val
  })

  if (missingPlaceholder) return ''
  const trimmed = interpolated.trim()
  if (!trimmed || trimmed.startsWith('#') || /^javascript:/i.test(trimmed)) return ''
  if (/^https?:\/\//i.test(trimmed)) {
    try {
      return new URL(trimmed).href
    } catch {
      return trimmed
    }
  }
  const base = (ctx.pageUrl || '').trim()
  if (base && /^https?:\/\//i.test(base)) {
    try {
      const resolved = new URL(trimmed.startsWith('//') ? `https:${trimmed}` : trimmed, base).href
      return /^https?:\/\//i.test(resolved) ? resolved : ''
    } catch {
      return ''
    }
  }
  return ''
}

export function interpolateStepTemplate(
  template: string | undefined,
  vars: Record<string, string>,
  jsonEscape = false,
): string {
  const raw = (template || '').trim()
  if (!raw) return ''
  let missing = false
  const out = raw.replace(/\{\{\s*([a-zA-Z0-9_.-]+)\s*\}\}/g, (_, key: string) => {
    const val = lookupFieldCaseInsensitive(vars, key.trim())
    if (!val) {
      missing = true
      return ''
    }
    return jsonEscape ? JSON.stringify(val).slice(1, -1) : val
  })
  return missing ? '' : out
}

export function extractStepVarsFromValue(
  saveAs: string | undefined,
  rawVal: string,
  parseQueryParams = true,
): Record<string, string> {
  const out: Record<string, string> = {}
  const key = (saveAs || '').trim()
  const val = (rawVal || '').trim()
  if (!key || !val) return out
  out[key] = val
  if (parseQueryParams && val.includes('?')) {
    try {
      const parsed = new URL(val, 'http://sentinel.local')
      parsed.searchParams.forEach((paramVal, paramKey) => {
        if (paramKey && paramVal) {
          out[`${key}.${paramKey}`] = paramVal
        }
      })
    } catch {
      // ignore non-URL values
    }
  }
  return out
}

export function matchDrilldownProfile(
  profiles: WatchDrilldownProfile[] | undefined,
  ctx: ProfileMatchContext,
): ProfileMatchResult | null {
  if (!profiles || profiles.length === 0) return null

  const searchableText = [
    ctx.itemText || '',
    ctx.title || '',
    ...Object.entries(ctx.fields || {}).map(([k, v]) => `${k} ${v}`),
  ]
    .filter(Boolean)
    .join(' ')

  const resolveProfileDetailUrl = (profile: WatchDrilldownProfile): string => {
    const direct = resolveItemDetailUrl(
      { detailUrl: ctx.detailUrl, fields: ctx.fields || {} },
      profile.linkField,
      ctx.pageUrl,
    )
    if (direct) return direct
    if (profile.detailUrlTemplate?.trim()) {
      return interpolateDetailUrlTemplate(profile.detailUrlTemplate, ctx)
    }
    return ''
  }

  const specificProfiles = profiles.filter(hasAnyMatchConstraint)
  const catchAllProfiles = profiles.filter((p) => !hasAnyMatchConstraint(p))

  for (const profile of specificProfiles) {
    const resolvedDetailUrl = resolveProfileDetailUrl(profile)

    if (profile.matchUrlPattern?.trim()) {
      if (!resolvedDetailUrl || !matchesUrlPattern(resolvedDetailUrl, profile.matchUrlPattern)) {
        continue
      }
    }

    if (profile.matchKeyword?.trim()) {
      if (!matchesTextRule(searchableText, profile.matchKeyword)) {
        continue
      }
    }

    if (profile.matchField?.trim()) {
      const fieldVal = lookupFieldCaseInsensitive(ctx.fields, profile.matchField)
      if (!fieldVal) continue
      if (profile.matchFieldPattern?.trim() && !matchesTextRule(fieldVal, profile.matchFieldPattern)) {
        continue
      }
    } else if (profile.matchFieldPattern?.trim()) {
      const allFieldValues = Object.values(ctx.fields || {}).join(' ')
      if (!matchesTextRule(allFieldValues, profile.matchFieldPattern)) {
        continue
      }
    }

    return { profile, resolvedDetailUrl }
  }

  if (catchAllProfiles.length > 0) {
    const fallback = catchAllProfiles[0]
    const resolvedDetailUrl = resolveProfileDetailUrl(fallback)
    return { profile: fallback, resolvedDetailUrl }
  }

  return null
}

// ============================================================================
// Clean Detail Fields Merging & Portal List URL Detection
// ============================================================================

const NOISY_INTERNAL_FIELD_KEYS = new Set([
  'id',
  'objectid',
  'subobjectid',
  'affairid',
  'affairread',
  'attachment',
  'hasattachments',
  'hasattachment',
  'g_l_index',
  'dealtime',
  'completetime',
  'expectedprocesstime',
  'importance',
  'objectstate',
  'substate',
  'state',
  'top',
  'istop',
  'workflow',
  'templateid',
  'subapp',
  'app',
  'bodytype',
  'extprops',
  'isdelete',
  'deleted',
  'read',
  'isread',
  'readflag',
  'finish',
  'isfinish',
  'archived',
  'isarchived',
  'track',
  'istrack',
  'overtime',
  'isovertime',
  'hasten',
  'hastentimes',
  'urgent',
  'nodepolicy',
  'identifier',
  'addition',
  'sort',
  'order',
  'version',
  'rowindex',
  'rownum',
  '__typename',
  'avatar',
  'icon',
  'photo',
  'preapprover',
  'forwardmember',
  'receiveaccountid',
  'accountid',
  'orgaccountid',
  'formid',
  'formrecordid',
  'formappmainid',
  'activityid',
  'processid',
  'caseid',
  'memberid',
  'senderid',
  'startmemberid',
  'startdepartmentid',
  'tenantid',
  'corpid',
  'appid',
  'userid',
  'deptid',
  'orgid',
  'creatorid',
  'updaterid',
  'modifierid',
  'backfromid',
  'flag',
  'flags',
  'mask',
  'bitmask',
])

const DISPLAYNAME_KEY_LABELS: Record<string, string> = {
  startmember: '发起人',
  sender: '发起人',
  startuser: '发起人',
  creator: '发起人',
  applicant: '申请人',
  startdepartment: '发起部门',
  startdept: '发起部门',
  department: '部门',
  dept: '部门',
  member: '当前处理人',
  approver: '当前处理人',
  handler: '当前处理人',
  receiver: '接收人',
  currentmember: '当前处理人',
  startaccount: '所属单位',
  receiveaccount: '接收单位',
}

function mapDisplayNameKey(rawKey: string): string | null {
  const m = rawKey.match(/^(.+?)___displayname(?:\.(.+))?$/i)
  if (!m) return null
  const baseRaw = m[1].trim()
  const subRaw = (m[2] || '').trim().toLowerCase()
  if (subRaw && !['name', 'label', 'title', 'text', 'displayname'].includes(subRaw)) {
    return ''
  }
  const stripped = baseRaw.replace(/(?:Id|_id)$/i, '') || baseRaw
  const normalized = stripped.toLowerCase().replace(/[^a-z0-9]/g, '')
  return DISPLAYNAME_KEY_LABELS[normalized] || stripped
}

function isNoisyInternalRawField(key: string, value: string): boolean {
  const k = key.trim()
  if (!k) return true
  const lower = k.toLowerCase()
  if (NOISY_INTERNAL_FIELD_KEYS.has(lower)) return true
  if (k.startsWith('_') || lower.startsWith('g_l_')) return true
  // Filter camelCase *Id / *ID or snake/dot *_id / *.id raw foreign-key IDs
  if (/(?:Id|ID)$/.test(k) || /(?:^|[_.-])id$/i.test(k)) {
    return true
  }
  // For pure ASCII technical keys, filter raw boolean/sentinel flags and 10+ digit snowflake/epoch IDs
  const isAsciiKey = /^[a-zA-Z0-9_.-]+$/.test(k)
  if (isAsciiKey) {
    const valLower = value.trim().toLowerCase()
    if (
      valLower === 'true' ||
      valLower === 'false' ||
      valLower === 'null' ||
      valLower === 'undefined' ||
      valLower === '[object object]'
    ) {
      return true
    }
    if (/^-?\d{10,}$/.test(value.trim())) {
      return true
    }
  }
  return false
}

/**
 * Merges detail-page extracted fields with cleaned human-readable list-level fields.
 * Prioritizes `drilledFields` first and strips noisy internal GraphQL/DB columns
 * (`affairRead`, `g_l_index`, `receiveAccountId`, raw `*Id`, etc.) while keeping
 * human-readable `*displayname*` fields mapped cleanly. Never mutates `rawFields`.
 */
export function cleanFallbackListFields(
  rawFields: Record<string, string> | undefined,
  drilledFields: Record<string, string> | undefined,
): Record<string, string> {
  const out: Record<string, string> = {}
  const seenLower = new Set<string>()

  const put = (key: string, val: string) => {
    const k = key.trim()
    const v = val.trim()
    if (!k || !v) return
    const lk = k.toLowerCase()
    if (seenLower.has(lk)) return
    seenLower.add(lk)
    out[k] = v
  }

  // 1. Detail-page extracted fields ALWAYS take top priority
  for (const [k, v] of Object.entries(drilledFields || {})) {
    if (typeof v === 'string' && v.trim()) {
      put(k, v)
    }
  }

  // 2. Append cleaned human-readable list-level fields
  for (const [k, rawVal] of Object.entries(rawFields || {})) {
    if (typeof rawVal !== 'string') continue
    const val = rawVal.trim()
    if (!val) continue

    const mappedDisplay = mapDisplayNameKey(k)
    if (mappedDisplay !== null) {
      if (mappedDisplay) put(mappedDisplay, val)
      continue
    }

    if (isNoisyInternalRawField(k, val)) continue
    put(k, val)
  }

  return out
}

function normalizeOriginPath(raw: string): string {
  try {
    const u = new URL(raw.trim())
    const path = u.pathname.replace(/\/+$/, '') || '/'
    return `${u.origin.toLowerCase()}${path}`
  } catch {
    return ''
  }
}

function extractHashRoute(raw: string): string {
  try {
    const h = new URL(raw.trim()).hash || ''
    if (!h.startsWith('#/')) return ''
    return h.split('?')[0].replace(/\/+$/, '').toLowerCase()
  } catch {
    return ''
  }
}

function hasDistinctDetailHash(candidateUrl: string, portalUrl: string): boolean {
  const candHash = extractHashRoute(candidateUrl)
  if (!candHash) return false
  const portalHash = extractHashRoute(portalUrl)
  if (portalHash && candHash !== portalHash) return true
  if (!portalHash && /\/(?:detail|summary|view|form|approve|approval|ticket|doc|task)\b/i.test(candHash)) {
    return true
  }
  return false
}

function isPortalSubPath(candOriginPath: string, baseOriginPath: string): boolean {
  if (!candOriginPath || !baseOriginPath) return false
  if (candOriginPath === baseOriginPath) return true
  if (!candOriginPath.startsWith(`${baseOriginPath}/`)) return false
  const slashIdx = baseOriginPath.indexOf('/', baseOriginPath.indexOf('://') + 3)
  const basePath = slashIdx >= 0 ? baseOriginPath.slice(slashIdx).toLowerCase() : '/'
  if (!basePath || basePath === '/') return false
  const suffix = candOriginPath.slice(baseOriginPath.length + 1).toLowerCase()
  if (/(?:^|\/)(?:detail|summary|view|form|approve|approval|ticket|doc|workflow|req)(?:\/|$)/i.test(suffix)) {
    return false
  }
  if (/(?:^|\/)(?:portal|home|index|main|workspace|dashboard|workbench)$/i.test(basePath)) {
    return true
  }
  return /(?:^|\/)(?:portal|spacemenu|menu|home|index|list|todo|pending|inbox|dashboard|workbench|workspace)(?:\/|$)/i.test(
    suffix,
  )
}

/**
 * Returns true when `url` is empty or points at the rule's portal/list page
 * rather than a drilled-down detail page.
 */
export function isPortalListUrl(
  url: string | undefined,
  rule: WatchRule | undefined,
): boolean {
  const cleanUrl = (url || '').trim()
  if (!cleanUrl) return true
  if (!rule) return false

  const profiles = rule.drilldownProfiles || []
  const profilesWithUrlPattern = profiles.filter((p) => Boolean(p.matchUrlPattern?.trim()))
  if (profilesWithUrlPattern.some((p) => matchesUrlPattern(cleanUrl, p.matchUrlPattern))) {
    return false
  }

  const candOriginPath = normalizeOriginPath(cleanUrl)
  const targetUrl = (rule.targetUrl || '').trim()
  if (candOriginPath && targetUrl && /^https?:\/\//i.test(targetUrl)) {
    const targetOriginPath = normalizeOriginPath(targetUrl)
    if (
      targetOriginPath &&
      isPortalSubPath(candOriginPath, targetOriginPath) &&
      !hasDistinctDetailHash(cleanUrl, targetUrl)
    ) {
      return true
    }
  }

  const pattern = (rule.urlPattern || '').trim()
  if (pattern && pattern !== '*' && pattern !== '<all_urls>') {
    const strippedWildcard = pattern.replace(/\*+$/, '').trim()
    const hashBase = targetUrl || (strippedWildcard && /^https?:\/\//i.test(strippedWildcard) ? strippedWildcard : '')
    if (hashBase && hasDistinctDetailHash(cleanUrl, hashBase)) {
      return false
    }
    if (profilesWithUrlPattern.length > 0 && matchesUrlPattern(cleanUrl, pattern)) {
      return true
    }
    if (
      candOriginPath &&
      strippedWildcard &&
      /^https?:\/\//i.test(strippedWildcard) &&
      !strippedWildcard.includes('*')
    ) {
      const patOriginPath = normalizeOriginPath(strippedWildcard)
      if (patOriginPath && isPortalSubPath(candOriginPath, patOriginPath)) {
        return true
      }
    }
  }

  return false
}

// ============================================================================
// Catalog Serialization (Exact Go Backend JSON Contract)
// ============================================================================

function normalizeStepType(raw: unknown): SentinelActionStepType {
  if (raw === 'fill' || raw === 'wait' || raw === 'click' || raw === 'select') return raw
  return 'click'
}

function normalizeActionKind(raw: unknown): SentinelActionKind {
  return raw === 'api_replay' ? 'api_replay' : 'dom_steps'
}

function normalizeActionStyle(raw: unknown): SentinelActionStyle {
  if (raw === 'primary' || raw === 'danger' || raw === 'default') return raw
  return 'default'
}

export function serializeActionStep(step: Partial<SentinelActionStep>): SentinelActionStep {
  const type = normalizeStepType(step.type)
  const out: SentinelActionStep = {
    type,
    optional: Boolean(step.optional),
  }
  if (type === 'wait') {
    out.ms = Math.max(0, Math.min(15_000, Number(step.ms) || 300))
    return out
  }
  out.selector = String(step.selector || '').trim()
  const fieldKey = String(step.field_key || '').trim()
  if (fieldKey) {
    out.field_key = fieldKey
  }
  if (type === 'fill' || type === 'select') {
    const defaultFrom = type === 'select' ? 'static' : 'user_input'
    out.value_from =
      step.value_from === 'static' || step.value_from === 'user_input' || step.value_from === 'form_field'
        ? step.value_from
        : defaultFrom
    if (out.value_from === 'static' || out.value_from === 'form_field' || step.static_value) {
      out.static_value = String(step.static_value || '')
    }
  }
  return out
}

export function serializeActionTemplate(
  raw: Partial<SentinelActionTemplate> & Record<string, unknown>,
): SentinelActionTemplate {
  const kind = normalizeActionKind(raw.kind)
  const rawSteps: unknown[] = Array.isArray(raw.steps) ? raw.steps : []
  const steps = rawSteps
    .filter((s): s is Partial<SentinelActionStep> => Boolean(s && typeof s === 'object'))
    .map((s) => serializeActionStep(s))

  const apiRaw = (raw.api_replay || raw.apiReplay) as Partial<SentinelApiReplaySpec> | undefined
  let apiReplay: SentinelApiReplaySpec | undefined
  if (kind === 'api_replay' || apiRaw?.url) {
    const cleanHeaders: Record<string, string> = {}
    if (apiRaw?.headers && typeof apiRaw.headers === 'object') {
      for (const [k, v] of Object.entries(apiRaw.headers)) {
        if (k.trim() && v !== undefined && v !== null) {
          cleanHeaders[k.trim()] = String(v)
        }
      }
    }
    apiReplay = {
      url: String(apiRaw?.url || '').trim(),
      method: String(apiRaw?.method || 'POST').toUpperCase(),
      headers: cleanHeaders,
      body_template: String(apiRaw?.body_template || ''),
    }
  }

  const out: SentinelActionTemplate = {
    id: String(raw.id || randomShortId('act')).trim(),
    label: String(raw.label || '').trim(),
    kind,
    style: normalizeActionStyle(raw.style),
    high_risk: Boolean(raw.high_risk ?? raw.highRisk),
    supports_input: Boolean(raw.supports_input ?? raw.supportsInput),
    requires_input: Boolean(raw.requires_input ?? raw.requiresInput),
    input_selector: String(raw.input_selector ?? raw.inputSelector ?? '').trim(),
    default_input: String(raw.default_input ?? raw.defaultInput ?? ''),
    input_placeholder: String(raw.input_placeholder ?? raw.inputPlaceholder ?? ''),
    steps,
  }
  if (apiReplay) {
    out.api_replay = apiReplay
  }
  return out
}

export function buildRuleCatalogEntry(rule: WatchRule): WatchRuleCatalogEntry {
  const subtypes: WatchRuleCatalogSubtype[] = (rule.drilldownProfiles || []).map((p) => {
    const fields: WatchRuleCatalogField[] = (p.fields || [])
      .filter((f) => f.name?.trim() || f.selector?.trim())
      .map((f) => ({
        name: (f.name || '').trim() || f.selector.trim(),
        selector: (f.selector || '').trim(),
        extract_type: f.extractType || 'text',
        attr_name: (f.attrName || '').trim(),
        ...(f.extractType === 'list' && Array.isArray(f.subFields) && f.subFields.length > 0
          ? {
              sub_fields: f.subFields
                .filter((sf) => sf.name?.trim() || sf.selector?.trim())
                .map((sf) => ({
                  name: (sf.name || '').trim() || sf.selector.trim(),
                  selector: (sf.selector || '').trim(),
                  extract_type: sf.extractType || 'text',
                  attr_name: (sf.attrName || '').trim(),
                })),
            }
          : {}),
        ...(f.extractType === 'list' && f.joiner ? { joiner: f.joiner } : {}),
        ...(f.extractType === 'list' && f.maxItems ? { max_items: f.maxItems } : {}),
      }))

    const actions = (p.actions || [])
      .filter((a) => a.label?.trim() || a.steps?.length > 0 || a.api_replay?.url?.trim())
      .map((a) => serializeActionTemplate(a as unknown as Partial<SentinelActionTemplate> & Record<string, unknown>))

    const detailUrlTemplate = (p.detailUrlTemplate || '').trim()

    return {
      id: (p.id || '').trim() || randomShortId('sub'),
      name: (p.name || '').trim() || '默认分型',
      match_url_pattern: (p.matchUrlPattern || '').trim(),
      match_keyword: (p.matchKeyword || '').trim(),
      match_field: (p.matchField || '').trim(),
      match_field_pattern: (p.matchFieldPattern || '').trim(),
      detail_mode: p.detailMode === 'fetch' || p.detailMode === 'click_row' ? p.detailMode : 'tab',
      link_field: (p.linkField || '').trim(),
      ...(detailUrlTemplate ? { detail_url_template: detailUrlTemplate } : {}),
      click_target_selector: (p.clickTargetSelector || '').trim(),
      auto_extract_body: Boolean(p.autoExtractBody),
      ...(p.refreshPendingDetails
        ? {
            refresh_pending_details: true,
            refresh_interval_min: clampRefreshIntervalMin(p.refreshIntervalMin),
          }
        : {}),
      fields,
      actions,
    }
  })

  return {
    id: rule.id,
    name: rule.name,
    enabled: Boolean(rule.enabled),
    url_pattern: rule.urlPattern || '',
    target_url: rule.targetUrl || '',
    capture_mode: rule.captureMode,
    auth_redirect_patterns: rule.authRedirectPatterns || DEFAULT_AUTH_REDIRECT_PATTERNS,
    subtypes,
    updated_at: rule.updatedAt || rule.createdAt || new Date().toISOString(),
  }
}

export function buildRuleCatalog(rules: WatchRule[]): WatchRuleCatalogEntry[] {
  return (rules || []).map(buildRuleCatalogEntry)
}

// ============================================================================
// Safe Remote Action Execution Helpers (Pre-flight Validation, Auth & Replay)
// ============================================================================

export type ParsedExecuteActionResult =
  | { ok: true; payload: ExecuteActionPayload; effectiveInput: string }
  | { ok: false; error_code: string; error: string }

export function parseExecuteActionPayload(raw: unknown): ParsedExecuteActionResult {
  if (!raw || typeof raw !== 'object') {
    return { ok: false, error_code: 'invalid_payload', error: '缺少远程动作参数' }
  }
  const obj = raw as Record<string, unknown>
  const rawAction = obj.action
  if (!rawAction || typeof rawAction !== 'object') {
    return { ok: false, error_code: 'invalid_action', error: '缺少动作定义（action）' }
  }

  const action = serializeActionTemplate(rawAction as Partial<SentinelActionTemplate> & Record<string, unknown>)
  const userInput = typeof obj.user_input === 'string' ? obj.user_input : ''
  const effectiveInput = userInput.trim() ? userInput : action.default_input || ''
  const formValues = sanitizeFormValues(obj.form_values)
  const formFields = sanitizeFormFields(obj.form_fields)

  if (action.requires_input && !effectiveInput.trim()) {
    return {
      ok: false,
      error_code: 'input_required',
      error: `执行「${action.label || '该操作'}」前必须填写输入内容`,
    }
  }

  if (action.kind === 'api_replay') {
    if (!action.api_replay?.url?.trim()) {
      return {
        ok: false,
        error_code: 'invalid_action',
        error: '接口回放动作缺少目标 URL',
      }
    }
  } else {
    const steps = resolveExecutableSteps(action, effectiveInput, formValues, formFields)
    if (steps.length === 0) {
      return {
        ok: false,
        error_code: 'invalid_action',
        error: 'DOM 动作未配置任何执行步骤',
      }
    }
  }

  return {
    ok: true,
    effectiveInput,
    payload: {
      rule_id: typeof obj.rule_id === 'string' ? obj.rule_id.trim() : undefined,
      subtype_id: typeof obj.subtype_id === 'string' ? obj.subtype_id.trim() : undefined,
      item_id: typeof obj.item_id === 'string' ? obj.item_id.trim() : undefined,
      item_title: typeof obj.item_title === 'string' ? obj.item_title.trim() : undefined,
      detail_url: typeof obj.detail_url === 'string' ? obj.detail_url.trim() : undefined,
      action,
      user_input: userInput,
      ...(Object.keys(formValues).length > 0 ? { form_values: formValues } : {}),
      ...(formFields.length > 0 ? { form_fields: formFields } : {}),
      auth_redirect_patterns:
        typeof obj.auth_redirect_patterns === 'string' ? obj.auth_redirect_patterns.trim() : undefined,
    },
  }
}

export function resolveExecutableSteps(
  action: SentinelActionTemplate,
  userInput = '',
  formValues?: Record<string, string>,
  formFields?: SentinelFormField[],
): SentinelActionStep[] {
  const normalized = (action.steps || []).map((s) => serializeActionStep(s))
  const hasFillStep = normalized.some((s) => s.type === 'fill')
  const effectiveVal = userInput.trim() ? userInput : action.default_input || ''

  const cleanValues = sanitizeFormValues(formValues)
  const cleanFields = sanitizeFormFields(formFields)
  const valueEntries = Object.entries(cleanValues)

  let steps = [...normalized]
  if (valueEntries.length > 0) {
    const fieldByLowerKey = new Map<string, SentinelFormField>()
    const fieldBySelector = new Map<string, SentinelFormField>()
    for (const f of cleanFields) {
      fieldByLowerKey.set(f.key.toLowerCase(), f)
      if (f.label) fieldByLowerKey.set(f.label.toLowerCase(), f)
      if (f.selector) fieldBySelector.set(f.selector.trim(), f)
    }
    const valueByLowerKey = new Map<string, { key: string; value: string }>()
    for (const [k, v] of valueEntries) {
      valueByLowerKey.set(k.toLowerCase(), { key: k, value: v })
    }

    const consumedLowerKeys = new Set<string>()
    steps = steps.map((step) => {
      if (step.type !== 'select') return step
      const fk = (step.field_key || '').trim().toLowerCase()
      let hit = fk ? valueByLowerKey.get(fk) : undefined
      if (!hit && step.selector) {
        const matchedField = fieldBySelector.get(step.selector.trim())
        if (matchedField) {
          hit =
            valueByLowerKey.get(matchedField.key.toLowerCase()) ||
            (matchedField.label ? valueByLowerKey.get(matchedField.label.toLowerCase()) : undefined)
        }
      }
      if (!hit && step.selector) {
        hit = valueByLowerKey.get(step.selector.trim().toLowerCase())
      }
      if (!hit) return step
      consumedLowerKeys.add(hit.key.toLowerCase())
      return {
        ...step,
        field_key: hit.key,
        value_from: 'form_field',
        static_value: hit.value,
        optional: false,
      }
    })

    const extraSelectSteps: SentinelActionStep[] = []
    for (const [k, v] of valueEntries) {
      const lk = k.toLowerCase()
      if (consumedLowerKeys.has(lk)) continue
      const meta = fieldByLowerKey.get(lk)
      extraSelectSteps.push({
        type: 'select',
        selector: meta?.selector || '',
        field_key: meta?.key || k,
        value_from: 'form_field',
        static_value: v,
        optional: false,
      })
    }

    if (extraSelectSteps.length > 0) {
      const firstClickIdx = steps.findIndex((s) => s.type === 'click')
      if (firstClickIdx >= 0) {
        steps = [...steps.slice(0, firstClickIdx), ...extraSelectSteps, ...steps.slice(firstClickIdx)]
      } else {
        steps = [...extraSelectSteps, ...steps]
      }
    }
  }

  if (!hasFillStep && action.input_selector?.trim() && (action.requires_input || effectiveVal.trim())) {
    return [
      {
        type: 'fill',
        selector: action.input_selector.trim(),
        value_from: 'user_input',
        optional: !action.requires_input,
      },
      ...steps,
    ]
  }
  return steps
}

export function collectPreFlightSelectors(steps: SentinelActionStep[]): SentinelActionStep[] {
  return (steps || []).filter((step) => step.type !== 'wait' && !step.optional)
}

export type PreFlightValidationResult =
  | { ok: true; checkedCount: number }
  | { ok: false; error_code: 'selector_not_found'; missing_selector: string; error: string }

export function validatePreFlightSelectors(
  steps: SentinelActionStep[],
  selectorExists: (selector: string) => boolean,
  formFieldLabelExists?: (label: string) => boolean,
): PreFlightValidationResult {
  const required = collectPreFlightSelectors(steps)
  for (const step of required) {
    const sel = (step.selector || '').trim()
    const fieldKey = (step.field_key || '').trim()
    let found = false
    if (sel) {
      try {
        found = selectorExists(sel)
      } catch {
        found = false
      }
    }
    if (!found && step.type === 'select' && fieldKey && formFieldLabelExists) {
      try {
        found = formFieldLabelExists(fieldKey)
      } catch {
        found = false
      }
    }
    if (!found) {
      return {
        ok: false,
        error_code: 'selector_not_found',
        missing_selector: sel || fieldKey,
        error:
          step.type === 'select' && fieldKey
            ? `未找到下拉框「${fieldKey}」（选择器已变化或页面未渲染完成）`
            : SELECTOR_NOT_FOUND_ERROR,
      }
    }
  }
  return { ok: true, checkedCount: required.length }
}

export function renderApiReplaySpec(
  spec: SentinelApiReplaySpec,
  vars: Record<string, string>,
): { url: string; method: string; headers: Record<string, string>; body?: string } {
  const url = renderClientTemplate(spec.url || '', vars).trim()
  const upperMethod = (spec.method || 'POST').toUpperCase()
  const method = ['GET', 'POST', 'PUT', 'PATCH', 'DELETE'].includes(upperMethod) ? upperMethod : 'POST'

  const headers: Record<string, string> = {}
  for (const [k, v] of Object.entries(spec.headers || {})) {
    if (k.trim()) {
      headers[k.trim()] = renderClientTemplate(String(v), vars)
    }
  }

  let body: string | undefined
  if (method !== 'GET' && spec.body_template !== undefined && spec.body_template !== '') {
    const trimmed = spec.body_template.trim()
    const looksJson = trimmed.startsWith('{') || trimmed.startsWith('[')
    if (looksJson) {
      const escapedVars: Record<string, string> = {}
      for (const [k, v] of Object.entries(vars)) {
        escapedVars[k] = JSON.stringify(v).slice(1, -1)
      }
      body = renderClientTemplate(spec.body_template, escapedVars)
    } else {
      body = renderClientTemplate(spec.body_template, vars)
    }
  }

  return { url, method, headers, body }
}

export function checkActionAuthExpired(
  requestedUrl: string,
  finalUrl: string,
  pageTitle: string,
  bodySnippet: string,
  authRedirectPatterns?: string,
): string | null {
  const direct = isLikelyAuthRedirect(
    requestedUrl,
    finalUrl,
    pageTitle,
    bodySnippet,
    authRedirectPatterns,
  )
  if (direct) return direct

  // Also catch reused tabs whose URL already points at an auth/login route when requestedUrl was omitted
  const reqLower = (requestedUrl || '').toLowerCase()
  const finalLower = (finalUrl || '').toLowerCase()
  if (finalLower && !reqLower) {
    const patterns = (authRedirectPatterns || DEFAULT_AUTH_REDIRECT_PATTERNS)
      .split(',')
      .map((s) => s.trim().toLowerCase())
      .filter(Boolean)
    for (const p of patterns) {
      if (finalLower.includes(p)) {
        return `当前页面位于登录地址（匹配 ${p}）`
      }
    }
  }
  return null
}
