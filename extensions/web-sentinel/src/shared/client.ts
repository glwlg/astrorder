import { renderClientTemplate } from './engine'
import type {
  AICleanResponse,
  AIHealResponse,
  AIPlanResponse,
  AstrorderTargets,
  EventDiffPayload,
  ExtensionSettings,
  IngestItemPayload,
  PageSniffResult,
  RemoteCommand,
  RemoteSyncedConfig,
  SeriesIngestResponse,
  SyncedConfigSnapshot,
  WatchRuleCatalogEntry,
  WebhookActionConfig,
} from './types'

function normalizeBaseUrl(raw: string): string {
  return (raw || '').trim().replace(/\/+$/, '')
}

function bridgeHeaders(token: string): Record<string, string> {
  return {
    'Content-Type': 'application/json',
    Authorization: `Bearer ${(token || '').trim()}`,
    'X-Web-Sentinel-Token': (token || '').trim(),
  }
}

async function readJsonResponse<T>(resp: Response): Promise<T> {
  const text = await resp.text()
  let parsed: unknown = null
  if (text) {
    try {
      parsed = JSON.parse(text)
    } catch {
      parsed = { detail: text }
    }
  }
  if (!resp.ok) {
    const detail =
      parsed && typeof parsed === 'object' && 'detail' in parsed
        ? String((parsed as { detail?: unknown }).detail || resp.statusText)
        : `HTTP ${resp.status} ${resp.statusText}`
    throw new Error(detail)
  }
  return parsed as T
}

export async function pingAstrorder(settings: ExtensionSettings): Promise<{
  ok: boolean
  server_time?: string
  plugin_enabled?: boolean
}> {
  const base = normalizeBaseUrl(settings.serverUrl)
  if (!base) throw new Error('请先填写星序服务地址')
  if (!settings.pairingToken.trim()) throw new Error('请先填写配对 Token')
  const resp = await fetch(`${base}/api/v1/web-sentinel/bridge/ping`, {
    method: 'GET',
    headers: bridgeHeaders(settings.pairingToken),
  })
  return readJsonResponse(resp)
}

export async function fetchAstrorderTargets(settings: ExtensionSettings): Promise<AstrorderTargets> {
  const base = normalizeBaseUrl(settings.serverUrl)
  if (!base || !settings.pairingToken.trim()) {
    throw new Error('请先配置星序服务地址与配对 Token')
  }
  const resp = await fetch(`${base}/api/v1/web-sentinel/bridge/targets`, {
    method: 'GET',
    headers: bridgeHeaders(settings.pairingToken),
  })
  return readJsonResponse<AstrorderTargets>(resp)
}

export interface BridgeIngestPayload {
  rule_id?: string
  rule_name: string
  source: string
  page_url: string
  page_title: string
  selector?: string
  matched_count?: number
  diff?: EventDiffPayload
  fields?: Record<string, string>
  items?: IngestItemPayload[]
  detail_refresh?: boolean
  removed_item_ids?: string[]
  removed_item_titles?: string[]
  active_snapshot?: boolean
  active_item_ids?: string[]
  active_item_titles?: string[]
  reconcile_only?: boolean
  raw_text?: string
  screenshot_base64?: string
  data_file_name?: string
  data_file_type?: string
  data_file_content?: string
  scrape_rows?: number
  scrape_pages?: number
  auth_expired?: boolean
  fingerprint?: string
  timestamp: string
  actions: {
    agent?: {
      enabled: boolean
      mode?: string
      session_key?: string
      agent_id?: string
      workspace?: string
      bot?: string
      session_title?: string
      prompt_template?: string
      attach_screenshot?: boolean
    }
    todo?: {
      enabled: boolean
      title_template?: string
      priority?: string
      due_today?: boolean
      owner?: string
      project_key?: string
    }
    dynamic_island?: {
      enabled: boolean
      kind?: string
      title_template?: string
      message_template?: string
    }
    im?: {
      enabled: boolean
      channel?: string
      target?: string
      message_template?: string
      send_screenshot?: boolean
    }
  }
}

export async function sendEventToAstrorder(
  settings: ExtensionSettings,
  payload: BridgeIngestPayload,
): Promise<{ ok: boolean; event?: { id: string; actions?: Array<{ kind: string; status: string; detail?: string; error?: string }> } }> {
  const base = normalizeBaseUrl(settings.serverUrl)
  if (!base || !settings.pairingToken.trim()) {
    throw new Error('未配置星序连接（请在「连接与设置」填入服务地址与配对 Token）')
  }
  const resp = await fetch(`${base}/api/v1/web-sentinel/bridge/events`, {
    method: 'POST',
    headers: bridgeHeaders(settings.pairingToken),
    body: JSON.stringify(payload),
  })
  return readJsonResponse(resp)
}

export async function syncRuleCatalog(
  settings: ExtensionSettings,
  rules: WatchRuleCatalogEntry[],
): Promise<{ ok: boolean; count?: number }> {
  const base = normalizeBaseUrl(settings.serverUrl)
  if (!base || !settings.pairingToken.trim()) {
    return { ok: false }
  }
  const resp = await fetch(`${base}/api/v1/web-sentinel/bridge/catalog`, {
    method: 'POST',
    headers: bridgeHeaders(settings.pairingToken),
    body: JSON.stringify({ rules }),
  })
  return readJsonResponse<{ ok: boolean; count?: number }>(resp)
}

export async function sendCustomWebhook(
  config: WebhookActionConfig,
  templateVars: Record<string, string>,
): Promise<{ status: number; detail: string }> {
  const url = (config.url || '').trim()
  if (!url) throw new Error('Webhook URL 为空')
  let headers: Record<string, string> = { 'Content-Type': 'application/json' }
  if (config.headersJson && config.headersJson.trim()) {
    try {
      const parsed = JSON.parse(config.headersJson) as Record<string, unknown>
      for (const [k, v] of Object.entries(parsed)) {
        if (typeof v === 'string') headers[k] = v
      }
    } catch {
      throw new Error('Webhook Headers JSON 格式错误')
    }
  }
  const escapedVars: Record<string, string> = {}
  for (const [k, v] of Object.entries(templateVars)) {
    escapedVars[k] = JSON.stringify(v).slice(1, -1)
  }
  const body = config.bodyTemplate?.trim()
    ? renderClientTemplate(config.bodyTemplate, escapedVars)
    : JSON.stringify(templateVars)

  const resp = await fetch(url, {
    method: config.method === 'PUT' ? 'PUT' : 'POST',
    headers,
    body,
  })
  if (!resp.ok) {
    throw new Error(`Webhook HTTP ${resp.status}`)
  }
  return { status: resp.status, detail: `HTTP ${resp.status}` }
}

export async function requestAIPlan(
  settings: ExtensionSettings,
  payload: {
    goal: string
    mode?: 'scrape' | 'monitor'
    sniff: PageSniffResult
  },
): Promise<AIPlanResponse> {
  const base = normalizeBaseUrl(settings.serverUrl)
  if (!base || !settings.pairingToken.trim()) {
    throw new Error('请先在「设置」连接星序后再使用 AI 一句话配置')
  }
  const resp = await fetch(`${base}/api/v1/web-sentinel/bridge/ai/plan`, {
    method: 'POST',
    headers: bridgeHeaders(settings.pairingToken),
    body: JSON.stringify({
      goal: payload.goal,
      intent: payload.mode === 'monitor' ? 'watch' : 'scrape',
      page_url: payload.sniff.pageUrl,
      page_title: payload.sniff.pageTitle,
      dom_outline: payload.sniff.domOutline,
      candidates: payload.sniff.candidates.map((c, idx) => ({
        id: `cand_${idx + 1}`,
        kind: c.kind === 'ecommerce_grid' ? 'product_grid' : c.kind,
        label: c.label,
        item_selector: c.itemSelector,
        matched_count: c.matchedCount,
        has_real_links: Boolean(c.hasRealLinks),
        sample_text: c.sampleText,
        detected_fields: c.fields.map((f) => ({
          name: f.name,
          selector: f.selector,
          extract_type: f.extractType,
          sample: f.sample || '',
        })),
      })),
      next_buttons: payload.sniff.nextPageCandidates.map((n) => ({
        text: n.label,
        selector: n.selector,
        disabled: false,
      })),
      recent_apis: (payload.sniff.recordedApis || []).slice(0, 6).map((a) => ({
        id: a.id,
        url: a.url,
        method: a.method,
        status: a.status,
        array_paths: a.arrayPaths,
      })),
    }),
  })
  const parsed = await readJsonResponse<AIPlanResponse>(resp)
  if (!parsed.task_name && parsed.name) {
    parsed.task_name = parsed.name
  }
  return parsed
}

export async function requestAIHeal(
  settings: ExtensionSettings,
  payload: {
    pageUrl: string
    pageTitle: string
    brokenSelector: string
    expectedSample: string
    domOutline: string
    candidateSelectors: string[]
  },
): Promise<AIHealResponse> {
  const base = normalizeBaseUrl(settings.serverUrl)
  if (!base || !settings.pairingToken.trim()) {
    throw new Error('未配置星序连接')
  }
  const resp = await fetch(`${base}/api/v1/web-sentinel/bridge/ai/heal`, {
    method: 'POST',
    headers: bridgeHeaders(settings.pairingToken),
    body: JSON.stringify({
      page_url: payload.pageUrl,
      page_title: payload.pageTitle,
      old_selector: payload.brokenSelector,
      rule_name: payload.expectedSample,
      sample_before: payload.expectedSample,
      dom_outline: payload.domOutline,
      candidates: payload.candidateSelectors.map((sel, i) => ({
        id: `c_${i}`,
        kind: 'list',
        item_selector: sel,
        matched_count: 1,
      })),
    }),
  })
  const parsed = await readJsonResponse<AIHealResponse>(resp)
  if (!parsed.healed_selector && parsed.new_selector) {
    parsed.healed_selector = parsed.new_selector
  }
  return parsed
}

export async function requestAIClean(
  settings: ExtensionSettings,
  payload: {
    columns: string[]
    rows: Array<Record<string, string>>
    goal?: string
  },
): Promise<AICleanResponse> {
  const base = normalizeBaseUrl(settings.serverUrl)
  if (!base || !settings.pairingToken.trim()) {
    throw new Error('请先在「设置」连接星序后再使用 AI 清洗拆列')
  }
  const resp = await fetch(`${base}/api/v1/web-sentinel/bridge/ai/clean`, {
    method: 'POST',
    headers: bridgeHeaders(settings.pairingToken),
    body: JSON.stringify({
      columns: payload.columns,
      rows: payload.rows,
      instruction: payload.goal || '',
    }),
  })
  const parsed = await readJsonResponse<AICleanResponse>(resp)
  if (!parsed.summary && parsed.explanation) {
    parsed.summary = parsed.explanation
  }
  return parsed
}

export async function ingestPriceSeries(
  settings: ExtensionSettings,
  payload: {
    sourceRule?: string
    pageUrl: string
    rows: Array<Record<string, string>>
  },
): Promise<SeriesIngestResponse> {
  const base = normalizeBaseUrl(settings.serverUrl)
  if (!base || !settings.pairingToken.trim()) {
    throw new Error('请先在「设置」连接星序')
  }
  const resp = await fetch(`${base}/api/v1/web-sentinel/bridge/series/ingest`, {
    method: 'POST',
    headers: bridgeHeaders(settings.pairingToken),
    body: JSON.stringify({
      source_rule: payload.sourceRule || '',
      page_url: payload.pageUrl,
      rows: payload.rows,
    }),
  })
  return readJsonResponse<SeriesIngestResponse>(resp)
}

export async function pollRemoteCommands(
  settings: ExtensionSettings,
  tabs: Array<{ id: number; title: string; url: string; active?: boolean }>,
  waitSec = 0,
): Promise<{ ok: boolean; commands: RemoteCommand[] }> {
  const base = normalizeBaseUrl(settings.serverUrl)
  if (!base || !settings.pairingToken.trim()) {
    return { ok: false, commands: [] }
  }
  const clampedWait = Math.max(0, Math.min(30, Math.floor(Number.isFinite(waitSec) ? waitSec : 0)))
  const ctrl = new AbortController()
  const timer = setTimeout(() => ctrl.abort(), Math.max(10_000, (clampedWait + 10) * 1000))
  const query = clampedWait > 0 ? `?wait=${clampedWait}` : ''
  try {
    const resp = await fetch(`${base}/api/v1/web-sentinel/bridge/commands/poll${query}`, {
      method: 'POST',
      headers: bridgeHeaders(settings.pairingToken),
      body: JSON.stringify({ tabs, wait_sec: clampedWait }),
      signal: ctrl.signal,
    })
    return await readJsonResponse<{ ok: boolean; commands: RemoteCommand[] }>(resp)
  } finally {
    clearTimeout(timer)
  }
}

export async function postRemoteCommandResult(
  settings: ExtensionSettings,
  cmdId: string,
  result: { ok: boolean; data?: unknown; error?: string },
): Promise<void> {
  const base = normalizeBaseUrl(settings.serverUrl)
  if (!base || !settings.pairingToken.trim()) return
  await fetch(`${base}/api/v1/web-sentinel/bridge/commands/${encodeURIComponent(cmdId)}/result`, {
    method: 'POST',
    headers: bridgeHeaders(settings.pairingToken),
    body: JSON.stringify(result),
  })
}

export async function fetchSyncedConfig(
  settings: ExtensionSettings,
): Promise<{ ok: boolean; exists: boolean; config: RemoteSyncedConfig | null }> {
  const base = normalizeBaseUrl(settings.serverUrl)
  if (!base || !settings.pairingToken.trim()) {
    throw new Error('请先配置星序服务地址与配对 Token')
  }
  const resp = await fetch(`${base}/api/v1/web-sentinel/bridge/config`, {
    method: 'GET',
    headers: bridgeHeaders(settings.pairingToken),
  })
  return readJsonResponse<{ ok: boolean; exists: boolean; config: RemoteSyncedConfig | null }>(resp)
}

export type PushSyncedConfigResult =
  | { ok: true; conflict: false; config: RemoteSyncedConfig }
  | { ok: false; conflict: true; config: RemoteSyncedConfig | null; detail?: string }

export async function pushSyncedConfig(
  settings: ExtensionSettings,
  payload: SyncedConfigSnapshot & { base_revision: number; force?: boolean },
): Promise<PushSyncedConfigResult> {
  const base = normalizeBaseUrl(settings.serverUrl)
  if (!base || !settings.pairingToken.trim()) {
    throw new Error('请先配置星序服务地址与配对 Token')
  }
  const resp = await fetch(`${base}/api/v1/web-sentinel/bridge/config`, {
    method: 'POST',
    headers: bridgeHeaders(settings.pairingToken),
    body: JSON.stringify(payload),
  })
  if (resp.status === 409) {
    let parsed: { detail?: string; config?: RemoteSyncedConfig | null } = {}
    try {
      parsed = (await resp.json()) as { detail?: string; config?: RemoteSyncedConfig | null }
    } catch {
      // ignore malformed conflict payload
    }
    return {
      ok: false,
      conflict: true,
      config: parsed.config ?? null,
      detail: parsed.detail,
    }
  }
  const data = await readJsonResponse<{ ok: boolean; config: RemoteSyncedConfig }>(resp)
  return { ok: true, conflict: false, config: data.config }
}
