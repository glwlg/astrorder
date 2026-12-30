import type {
  ApiReplayConfig,
  CapturedXhrArrayCandidate,
  CapturedXhrFieldOption,
  CapturedXhrScalarCandidate,
} from './types'

export interface ArrayPathCandidate {
  path: string
  count: number
  sampleKeys: string[]
  sampleRecord?: Record<string, unknown>
}

export interface DetectedPaginationParam {
  location: 'query' | 'body_json' | 'body_form' | 'path'
  name: string
  currentValue: number
  step: number
}

const PAGE_PARAM_PRIORITY = [
  'page',
  'pageno',
  'pagenum',
  'pageindex',
  'page_num',
  'page_no',
  'current',
  'currentpage',
  'pn',
  'p',
  'offset',
  'start',
  'from',
]

/**
 * Recursively scans a JSON response and returns candidate arrays of object records
 * ordered by likelihood (largest arrays with richest object fields first).
 */
export function extractArrayCandidates(data: unknown, maxDepth = 8): ArrayPathCandidate[] {
  const out: ArrayPathCandidate[] = []

  const walk = (node: unknown, path: string, depth: number) => {
    if (depth > maxDepth || node === null || node === undefined) return
    if (Array.isArray(node)) {
      const objItems = node.filter(
        (item): item is Record<string, unknown> =>
          item !== null && typeof item === 'object' && !Array.isArray(item),
      )
      if (objItems.length >= 2) {
        const keySet = new Set<string>()
        for (const rec of objItems.slice(0, 5)) {
          for (const k of Object.keys(rec)) {
            keySet.add(k)
          }
        }
        if (keySet.size >= 2) {
          out.push({
            path: path || '$',
            count: objItems.length,
            sampleKeys: Array.from(keySet).slice(0, 20),
            sampleRecord: objItems[0],
          })
        }
      }
      return
    }
    if (typeof node === 'object') {
      const entries = Object.entries(node as Record<string, unknown>)
      for (const [k, v] of entries) {
        const nextPath = path ? `${path}.${k}` : k
        walk(v, nextPath, depth + 1)
      }
    }
  }

  walk(data, '', 0)
  out.sort((a, b) => b.count * Math.min(b.sampleKeys.length, 10) - a.count * Math.min(a.sampleKeys.length, 10))
  return out.slice(0, 8)
}

function rankPageKey(key: string): number {
  const leaf = (key.split('.').pop() || key).toLowerCase().replace(/[^a-z0-9_]/g, '')
  const idx = PAGE_PARAM_PRIORITY.indexOf(leaf)
  if (idx >= 0) return idx
  if (leaf.includes('page') && !leaf.includes('size') && !leaf.includes('limit') && !leaf.includes('total')) {
    return 50
  }
  return 999
}

function inferStep(name: string, sizeHint?: number): number {
  const leaf = (name.split('.').pop() || name).toLowerCase()
  if (leaf === 'offset' || leaf === 'start' || leaf === 'from') {
    return sizeHint && sizeHint > 0 ? sizeHint : 20
  }
  return 1
}

function findPageSizeHint(map: Record<string, unknown>): number | undefined {
  for (const [k, v] of Object.entries(map)) {
    const lower = k.toLowerCase()
    if (lower.includes('size') || lower.includes('limit') || lower === 'ps' || lower === 'per_page' || lower === 'rows') {
      const n = Number(v)
      if (Number.isFinite(n) && n >= 5 && n <= 200) return Math.round(n)
    }
  }
  return undefined
}

/**
 * Inspects a recorded request URL & optional POST body to identify its pagination parameter.
 */
export function detectPaginationParam(
  url: string,
  method = 'GET',
  body?: string,
): DetectedPaginationParam | null {
  let best: (DetectedPaginationParam & { rank: number }) | null = null

  const consider = (
    location: DetectedPaginationParam['location'],
    name: string,
    rawVal: unknown,
    sizeHint?: number,
  ) => {
    const rank = rankPageKey(name)
    if (rank >= 999) return
    const n = Number(rawVal)
    if (!Number.isFinite(n) || n < 0 || n > 100000) return
    if (!best || rank < best.rank) {
      best = {
        location,
        name,
        currentValue: Math.round(n),
        step: inferStep(name, sizeHint),
        rank,
      }
    }
  }

  // 1. Check URL query params
  try {
    const parsed = new URL(url, 'https://placeholder.local')
    const queryObj: Record<string, string> = {}
    parsed.searchParams.forEach((v, k) => {
      queryObj[k] = v
    })
    const sizeHint = findPageSizeHint(queryObj)
    for (const [k, v] of Object.entries(queryObj)) {
      consider('query', k, v, sizeHint)
    }
  } catch {
    // ignore invalid URL
  }

  // 2. Check POST body (JSON or form-urlencoded)
  if (body && body.trim() && method.toUpperCase() !== 'GET') {
    const trimmed = body.trim()
    if (trimmed.startsWith('{')) {
      try {
        const obj = JSON.parse(trimmed) as Record<string, unknown>
        const sizeHint = findPageSizeHint(obj)
        const scanObj = (cur: Record<string, unknown>, prefix: string, depth: number) => {
          if (depth > 3) return
          for (const [k, v] of Object.entries(cur)) {
            const fullKey = prefix ? `${prefix}.${k}` : k
            if (typeof v === 'number' || (typeof v === 'string' && /^\d+$/.test(v.trim()))) {
              consider('body_json', fullKey, v, sizeHint)
            } else if (v && typeof v === 'object' && !Array.isArray(v)) {
              scanObj(v as Record<string, unknown>, fullKey, depth + 1)
            }
          }
        }
        scanObj(obj, '', 0)
      } catch {
        // ignore invalid JSON
      }
    } else if (trimmed.includes('=')) {
      const sp = new URLSearchParams(trimmed)
      const formObj: Record<string, string> = {}
      sp.forEach((v, k) => {
        formObj[k] = v
      })
      const sizeHint = findPageSizeHint(formObj)
      for (const [k, v] of Object.entries(formObj)) {
        consider('body_form', k, v, sizeHint)
      }
    }
  }

  const found = best as (DetectedPaginationParam & { rank: number }) | null
  if (!found) return null
  const { rank: _rank, ...result } = found
  return result
}

function setNestedJsonValue(obj: Record<string, unknown>, dottedKey: string, val: unknown): void {
  const parts = dottedKey.split('.').filter(Boolean)
  if (parts.length === 0) return
  let cur: Record<string, unknown> = obj
  for (let i = 0; i < parts.length - 1; i++) {
    const part = parts[i]
    if (!cur[part] || typeof cur[part] !== 'object' || Array.isArray(cur[part])) {
      cur[part] = {}
    }
    cur = cur[part] as Record<string, unknown>
  }
  const last = parts[parts.length - 1]
  cur[last] = typeof cur[last] === 'string' ? String(val) : val
}

export interface ReplayTemplateContext {
  params?: Record<string, string>
  row?: Record<string, string>
}

function lookupTemplateVar(
  rawExpr: string,
  pageValue: number,
  ctx?: ReplayTemplateContext,
): string | undefined {
  const key = rawExpr.trim()
  if (!key) return undefined
  if (key === 'page') return String(pageValue)
  if (key.startsWith('param.')) {
    const k = key.slice('param.'.length).trim()
    if (ctx?.params && Object.prototype.hasOwnProperty.call(ctx.params, k)) {
      return String(ctx.params[k] ?? '')
    }
    return undefined
  }
  if (key.startsWith('row.')) {
    const k = key.slice('row.'.length).trim()
    if (ctx?.row && Object.prototype.hasOwnProperty.call(ctx.row, k)) {
      return String(ctx.row[k] ?? '')
    }
    return undefined
  }
  if (ctx?.params && Object.prototype.hasOwnProperty.call(ctx.params, key)) {
    return String(ctx.params[key] ?? '')
  }
  if (ctx?.row && Object.prototype.hasOwnProperty.call(ctx.row, key)) {
    return String(ctx.row[key] ?? '')
  }
  return undefined
}

const TEMPLATE_TOKEN_RE = /\{\{\s*([^{}]+?)\s*\}\}/g

function interpolateUrlTemplate(
  template: string,
  pageValue: number,
  ctx?: ReplayTemplateContext,
): string {
  const qIdx = template.indexOf('?')
  return template.replace(TEMPLATE_TOKEN_RE, (match, expr: string, offset: number) => {
    const resolved = lookupTemplateVar(expr, pageValue, ctx)
    if (resolved === undefined) return match
    // URL-encode substitutions inside query string so spaces/Chinese/special chars stay valid
    if (qIdx >= 0 && offset > qIdx) {
      return encodeURIComponent(resolved)
    }
    return resolved
  })
}

function interpolatePlainTemplate(
  template: string,
  pageValue: number,
  ctx?: ReplayTemplateContext,
): string {
  return template.replace(TEMPLATE_TOKEN_RE, (match, expr: string) => {
    const resolved = lookupTemplateVar(expr, pageValue, ctx)
    return resolved === undefined ? match : resolved
  })
}

function isJsonLiteralValue(raw: string): boolean {
  const trimmed = raw.trim()
  if (!trimmed) return false
  if (trimmed === 'true' || trimmed === 'false' || trimmed === 'null') return true
  if (/^-?(?:0|[1-9]\d*)(?:\.\d+)?(?:[eE][+-]?\d+)?$/.test(trimmed)) return true
  if ((trimmed.startsWith('[') && trimmed.endsWith(']')) || (trimmed.startsWith('{') && trimmed.endsWith('}'))) {
    try {
      JSON.parse(trimmed)
      return true
    } catch {
      return false
    }
  }
  return false
}

/**
 * Context-aware JSON template interpolation:
 * - Inside a JSON string ("{{item_id}}"): JSON-escapes the value without outer quotes.
 * - Outside a JSON string ("itemId": {{item_id}}): keeps numeric/boolean/JSON literals unquoted,
 *   and safely JSON-stringifies arbitrary string values so JSON.parse always succeeds.
 */
function interpolateJsonBodyTemplate(
  body: string,
  pageValue: number,
  ctx?: ReplayTemplateContext,
): string {
  let out = ''
  let inString = false
  let escaped = false
  let i = 0
  while (i < body.length) {
    const ch = body[i]
    if (ch === '{' && body[i + 1] === '{') {
      const closeIdx = body.indexOf('}}', i + 2)
      if (closeIdx > i + 2) {
        const expr = body.slice(i + 2, closeIdx)
        const resolved = lookupTemplateVar(expr, pageValue, ctx)
        if (resolved !== undefined) {
          if (inString) {
            out += JSON.stringify(resolved).slice(1, -1)
          } else {
            out += isJsonLiteralValue(resolved) ? resolved.trim() : JSON.stringify(resolved)
          }
          i = closeIdx + 2
          continue
        }
      }
    }
    if (inString) {
      if (escaped) {
        escaped = false
      } else if (ch === '\\') {
        escaped = true
      } else if (ch === '"') {
        inString = false
      }
    } else if (ch === '"') {
      inString = true
    }
    out += ch
    i++
  }
  return out
}

/**
 * Builds the concrete fetch request for 1-based pageIndex (1, 2, 3...) based on ApiReplayConfig.
 * Supports {{page}}, {{paramKey}}, {{param.key}}, and {{row.col}} placeholders in URL, body & headers.
 */
export function buildReplayRequest(
  config: ApiReplayConfig,
  pageIndex: number,
  ctx?: ReplayTemplateContext,
): { url: string; method: 'GET' | 'POST'; headers: Record<string, string>; body?: string } {
  const pageValue = (config.startPage ?? 1) + Math.max(0, pageIndex - 1) * (config.pageStep || 1)
  const headers: Record<string, string> = {}
  for (const [k, v] of Object.entries(config.headers || {})) {
    headers[k] = interpolatePlainTemplate(String(v ?? ''), pageValue, ctx)
  }
  let url = interpolateUrlTemplate(config.urlTemplate || '', pageValue, ctx)
  let body: string | undefined
  if (config.bodyTemplate) {
    const trimmedBody = config.bodyTemplate.trim()
    if (trimmedBody.startsWith('{') || trimmedBody.startsWith('[')) {
      body = interpolateJsonBodyTemplate(config.bodyTemplate, pageValue, ctx)
    } else {
      body = interpolatePlainTemplate(config.bodyTemplate, pageValue, ctx)
    }
  }

  if (config.pageParamName) {
    if (config.pageParamLocation === 'query') {
      try {
        const parsed = new URL(url)
        parsed.searchParams.set(config.pageParamName, String(pageValue))
        url = parsed.toString()
      } catch {
        // leave template URL as-is
      }
    } else if (config.pageParamLocation === 'body_json' && body) {
      try {
        const obj = JSON.parse(body) as Record<string, unknown>
        setNestedJsonValue(obj, config.pageParamName, pageValue)
        body = JSON.stringify(obj)
      } catch {
        // leave body as-is
      }
    } else if (config.pageParamLocation === 'body_form' && body) {
      const sp = new URLSearchParams(body)
      sp.set(config.pageParamName, String(pageValue))
      body = sp.toString()
    }
  }

  return {
    url,
    method: config.method === 'POST' ? 'POST' : 'GET',
    headers,
    body,
  }
}

export function resolveJsonPath(obj: unknown, path: string): unknown {
  const clean = (path || '').trim()
  if (!clean || clean === '$') return obj
  const parts = clean.replace(/^\$\.?/, '').split('.').filter(Boolean)
  let cur: unknown = obj
  for (const part of parts) {
    if (cur === null || cur === undefined) return undefined
    if (Array.isArray(cur)) {
      const idx = Number(part)
      cur = Number.isInteger(idx) ? cur[idx] : undefined
    } else if (typeof cur === 'object') {
      cur = (cur as Record<string, unknown>)[part]
    } else {
      return undefined
    }
  }
  return cur
}

function scalarToString(val: unknown): string {
  if (val === null || val === undefined) return ''
  if (typeof val === 'string') return val.trim()
  if (typeof val === 'number' || typeof val === 'boolean') return String(val)
  if (Array.isArray(val)) {
    return val
      .map((item) => (typeof item === 'object' ? '' : scalarToString(item)))
      .filter(Boolean)
      .join(', ')
  }
  return ''
}

/**
 * Extracts normalized string rows from a replayed JSON API response.
 */
export function extractApiRows(
  payload: unknown,
  arrayPath: string,
  fieldMap: Array<{ name: string; jsonPath: string }>,
): Array<Record<string, string>> {
  const arr = resolveJsonPath(payload, arrayPath)
  if (!Array.isArray(arr)) return []

  const rows: Array<Record<string, string>> = []
  for (const item of arr) {
    if (!item || typeof item !== 'object') continue
    const rec = item as Record<string, unknown>
    const row: Record<string, string> = {}
    if (fieldMap.length > 0) {
      for (const f of fieldMap) {
        const col = f.name.trim() || f.jsonPath.trim()
        if (!col) continue
        row[col] = scalarToString(resolveJsonPath(rec, f.jsonPath))
      }
    } else {
      // Auto-flatten top-level scalar fields
      for (const [k, v] of Object.entries(rec)) {
        const str = scalarToString(v)
        if (str) row[k] = str
      }
    }
    if (Object.values(row).some((v) => v.trim() !== '')) {
      rows.push(row)
    }
  }
  return rows
}

/**
 * Extracts scalar fields from a single JSON object response (used by detail API replay
 * when the detail endpoint returns a single record rather than a sub-table array).
 */
export function extractApiScalarFields(
  payload: unknown,
  fieldMap: Array<{ name: string; jsonPath: string }>,
): Record<string, string> {
  if (!payload || typeof payload !== 'object') return {}
  const row: Record<string, string> = {}
  if (fieldMap.length > 0) {
    for (const f of fieldMap) {
      const col = f.name.trim() || f.jsonPath.trim()
      if (!col) continue
      const val = scalarToString(resolveJsonPath(payload, f.jsonPath))
      if (val) row[col] = val
    }
    return row
  }
  const rec = payload as Record<string, unknown>
  for (const [k, v] of Object.entries(rec)) {
    const val = scalarToString(v)
    if (val) row[k] = val
  }
  return row
}

const PRIMARY_FIELD_HINTS = [
  'title',
  'subject',
  'name',
  'taskname',
  'affairname',
  'processname',
  'summary',
  'content',
  'sendername',
  'applicant',
  'creator',
  'author',
  'status',
  'state',
  'price',
  'amount',
  'createdate',
  'createtime',
  'updatetime',
]

const NOISY_SCALAR_KEYS = new Set([
  'code',
  'status',
  'statuscode',
  'ret',
  'errcode',
  'errno',
  'success',
  'ok',
  'msg',
  'message',
  'errmsg',
  'traceid',
  'requestid',
  'reqid',
  'timestamp',
  'servertime',
  'cost',
  'duration',
  'pagesize',
  'pagenum',
  'pageno',
  'page',
  'size',
  'limit',
])

const VOLATILE_QUERY_KEYS = new Set([
  '_',
  '_t',
  't',
  'ts',
  'timestamp',
  'time',
  'nonce',
  'rand',
  'random',
  'r',
  'requestid',
  'traceid',
  'callback',
  'page',
  'pageno',
  'pagenum',
  'pageindex',
  'pagesize',
  'limit',
  'offset',
  'cursor',
])

function fieldPriorityScore(key: string): number {
  const leaf = (key.split('.').pop() || key).toLowerCase().replace(/[^a-z0-9]/g, '')
  const exactIdx = PRIMARY_FIELD_HINTS.indexOf(leaf)
  if (exactIdx >= 0) return exactIdx
  for (let i = 0; i < PRIMARY_FIELD_HINTS.length; i++) {
    if (leaf.includes(PRIMARY_FIELD_HINTS[i])) return 30 + i
  }
  if (leaf === 'id' || leaf.endsWith('id')) return 200
  return 100
}

function flattenRecordFields(
  rec: Record<string, unknown>,
  maxDepth = 2,
): Record<string, string> {
  const out: Record<string, string> = {}
  const visit = (obj: Record<string, unknown>, prefix: string, depth: number) => {
    for (const [k, v] of Object.entries(obj)) {
      if (v === null || v === undefined) continue
      const fullKey = prefix ? `${prefix}.${k}` : k
      if (typeof v === 'string' || typeof v === 'number' || typeof v === 'boolean') {
        const s = String(v).trim()
        if (s !== '') out[fullKey] = s.slice(0, 120)
      } else if (depth < maxDepth && typeof v === 'object' && !Array.isArray(v)) {
        visit(v as Record<string, unknown>, fullKey, depth + 1)
      }
    }
  }
  visit(rec, '', 1)
  return out
}

/**
 * Deeply inspects any JSON API payload for the interactive RuleEditor XHR picker:
 * - arrayCandidates: arrays of object records (depth up to 8, count >= 1) with sample values per field
 * - scalarCandidates: numeric counters / notable scalar values (e.g. total, unreadCount)
 */
export function inspectJsonForMonitor(
  data: unknown,
  maxDepth = 8,
): {
  arrayCandidates: CapturedXhrArrayCandidate[]
  scalarCandidates: CapturedXhrScalarCandidate[]
} {
  const arrayCandidates: CapturedXhrArrayCandidate[] = []
  const scalarCandidates: CapturedXhrScalarCandidate[] = []

  const walk = (node: unknown, path: string, depth: number) => {
    if (depth > maxDepth || node === null || node === undefined) return
    if (Array.isArray(node)) {
      const objItems = node.filter(
        (item): item is Record<string, unknown> =>
          item !== null && typeof item === 'object' && !Array.isArray(item),
      )
      if (objItems.length >= 1) {
        const sampleItems = objItems.slice(0, 6).map((item) => flattenRecordFields(item, 2))
        const sampleByKey = new Map<string, string>()
        for (const flat of sampleItems) {
          for (const [k, val] of Object.entries(flat)) {
            if (!sampleByKey.has(k) && val) {
              sampleByKey.set(k, val)
            }
          }
        }
        // Also include keys that were empty in first rows so user can still pick them
        for (const item of objItems.slice(0, 3)) {
          for (const k of Object.keys(item)) {
            const v = item[k]
            if (!sampleByKey.has(k) && (v === null || v === undefined || typeof v !== 'object')) {
              sampleByKey.set(k, '')
            }
          }
        }
        if (sampleByKey.size >= 1) {
          const fields: CapturedXhrFieldOption[] = Array.from(sampleByKey.entries())
            .map(([key, sample]) => ({
              key,
              sample,
              isPrimary: fieldPriorityScore(key) < 50,
            }))
            .sort((a, b) => {
              const sa = fieldPriorityScore(a.key)
              const sb = fieldPriorityScore(b.key)
              if (sa !== sb) return sa - sb
              // Prefer keys that have a non-empty sample
              if (Boolean(a.sample) !== Boolean(b.sample)) return a.sample ? -1 : 1
              return a.key.localeCompare(b.key)
            })
            .slice(0, 30)
          arrayCandidates.push({
            path: path || '$',
            count: objItems.length,
            fields,
            sampleItems,
          })
        }
      }
      return
    }

    if (typeof node === 'object') {
      for (const [k, v] of Object.entries(node as Record<string, unknown>)) {
        const nextPath = path ? `${path}.${k}` : k
        if (v === null || v === undefined) continue
        if (typeof v === 'number' && Number.isFinite(v)) {
          const lk = k.toLowerCase().replace(/[^a-z0-9]/g, '')
          if (!NOISY_SCALAR_KEYS.has(lk) || /total|count|num|unread|pending|todo/i.test(lk)) {
            scalarCandidates.push({
              path: nextPath,
              value: String(v),
              isNumeric: true,
            })
          }
        } else if (typeof v === 'string') {
          const trimmed = v.trim()
          const lk = k.toLowerCase().replace(/[^a-z0-9]/g, '')
          if (trimmed && trimmed.length <= 120 && !NOISY_SCALAR_KEYS.has(lk)) {
            scalarCandidates.push({
              path: nextPath,
              value: trimmed,
              isNumeric: /^-?\d+(?:\.\d+)?$/.test(trimmed),
            })
          }
        } else {
          walk(v, nextPath, depth + 1)
        }
      }
    }
  }

  walk(data, '', 0)

  arrayCandidates.sort((a, b) => {
    const scoreA = (a.count >= 2 ? 100 : 10) + a.count * Math.min(a.fields.length, 10)
    const scoreB = (b.count >= 2 ? 100 : 10) + b.count * Math.min(b.fields.length, 10)
    return scoreB - scoreA
  })
  scalarCandidates.sort((a, b) => {
    const numA = a.isNumeric ? 0 : 1
    const numB = b.isNumeric ? 0 : 1
    if (numA !== numB) return numA - numB
    const countHintA = /total|count|num|unread|pending|todo/i.test(a.path) ? 0 : 1
    const countHintB = /total|count|num|unread|pending|todo/i.test(b.path) ? 0 : 1
    return countHintA - countHintB
  })

  return {
    arrayCandidates: arrayCandidates.slice(0, 8),
    scalarCandidates: scalarCandidates.slice(0, 14),
  }
}

/**
 * Converts a concrete captured API URL into a resilient wildcard/substring pattern
 * for WatchRule.xhrUrlPattern (preserves GraphQL operation names while stripping volatile timestamps/page params).
 */
export function buildSmartXhrUrlPattern(rawUrl: string): string {
  const trimmed = (rawUrl || '').trim()
  if (!trimmed) return ''
  try {
    const u = new URL(trimmed)
    const pathname = u.pathname || '/'
    const rawSearch = u.search.replace(/^\?/, '')
    if (!rawSearch) return pathname

    const parts = rawSearch.split('&').filter(Boolean)
    const kept: string[] = []
    let droppedAny = false
    for (const part of parts) {
      const eq = part.indexOf('=')
      if (eq < 0) {
        // Bare query token (common in enterprise GraphQL: /graphql?ctpAffairQueryPost)
        kept.push(part)
        continue
      }
      const k = decodeURIComponent(part.slice(0, eq)).toLowerCase().replace(/[^a-z0-9_]/g, '')
      if (VOLATILE_QUERY_KEYS.has(k)) {
        droppedAny = true
        continue
      }
      // Keep short meaningful discriminator params (action/op/method/type/cmd)
      if (kept.length < 2 && part.length <= 64) {
        kept.push(part)
      } else {
        droppedAny = true
      }
    }
    if (kept.length === 0) {
      return `${pathname}*`
    }
    if (!droppedAny) {
      return `${pathname}?${kept.join('&')}`
    }
    return `${pathname}*${kept.join('*')}*`
  } catch {
    return trimmed
  }
}
