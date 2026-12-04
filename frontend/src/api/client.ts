import type {
  Agent,
  AgentKind,
  AgentCommand,
  AgentMention,
  Attachment,
  AuthSession,
  BootstrapPayload,
  Command,
  ConnectionHistoryEntry,
  CommandPayload,
  ConnectionsPayload,
  RuntimePayload,
  Session,
  SessionHandoffContext,
  SessionSwarm,
  SessionSchedule,
  SessionScheduleInput,
  SessionSchedulePatch,
  SessionSchedulePreview,
  SessionScheduleRunResult,
  SshConnection,
  SshConnectionSettings,
  Task,
} from '../domain/types'
import { clientPerf } from '../perf/clientPerf'
import { isDesktopEnvironment } from '../desktop/adapter'

const API_PREFIX = '/api/v1'
export interface UpgradeJob {
  id: string
  title: string
  status: 'running' | 'completed' | 'failed' | 'cancelled'
  detail: string
  log: string
  created_at: string
  current: number
  total: number
  target: string
}
import type { PreferencePatch, WorkspacePreferences } from '../hooks/useWorkspacePreferences'

export interface SessionModelBinding { model: string; provider: string | null; deferred?: boolean; branch?: string; effort?: string | null; supported_efforts?: string[]; read_only?: boolean; model_read_only?: boolean; reasoning_read_only?: boolean; detail?: string }
export interface CodexConnectionStatus { kind: 'codex'; state: 'disconnected' | 'connecting' | 'connected' | 'error' | 'authentication_required'; available: boolean; agent_id: string; session_count: number; auth_required: boolean; detail: string; daemon_mode: boolean }
export interface IdleReconnectSettings {
  enabled: boolean
  window_start: string
  window_end: string
  min_idle_min: number
}
export interface IdleReconnectTargetResult {
  connection_id: string
  kind: string
  status: 'reconnected' | 'skipped_busy' | 'failed'
  detail?: string
}
export interface IdleReconnectRunSummary {
  trigger: 'scheduled' | 'manual'
  started_at: string
  finished_at: string
  status: 'completed' | 'partial' | 'skipped_busy' | 'skipped_empty' | 'failed'
  message: string
  reconnected: number
  skipped_busy: number
  failed: number
  results?: IdleReconnectTargetResult[]
}
export interface IdleReconnectStatusResponse {
  settings: IdleReconnectSettings
  running: boolean
  last_run_date?: string
  last_run?: IdleReconnectRunSummary
  next_window_at?: string
  busy_reason?: string
}
export interface GatewayProfile {
  statistics_url?: string
  gateway_type: 'opencodex' | 'magpie'
  management_url: string
  inference_url: string
  target_overrides: Record<string, string>
  masked_key: string
  masked_management_key?: string
  api_key?: string
}

export interface SystemOneConfig {
  mode: 'gateway' | 'official'
  model: string
  configured: boolean
  masked_key: string
  gateway_type: string
  gateway_url: string
  gateway_configured: boolean
}
export type BrowserEngine = 'browser_use' | 'jev_ultrafast'
export interface SystemOneConfigPatch {
  mode?: SystemOneConfig['mode']
  model?: string
  api_key?: string | null
}
export interface SystemOneTestDetails {
  component: string
  confidence?: number
  usage?: { input_tokens?: number; output_tokens?: number }
}

export interface OcxUsageBreakdown {
  provider: string
  model?: string
  requests: number
  attemptCount: number
  measuredRequests: number
  reportedRequests: number
  estimatedRequests: number
  totalTokens: number
  inputTokens: number
  outputTokens: number
  cachedInputTokens: number
  cacheReadInputTokens: number
  cacheCreationInputTokens: number
  cacheHitRate: number | null
  cacheObservedInputTokens: number
  priceCoverageRatio: number
  pricedRequests: number
  unpricedRequests: number
  shareRatio: number
  estimatedCostUsd: number
}
export interface MagpieQuotaWindow { name: string; used?: number; remaining?: number; resetsAt?: string; unlimited?: boolean; display?: string; text?: boolean; balance?: number }
export interface MagpieQuota { provider: string; name: string; kind: string; user?: string; plan?: string; alias?: string; from?: string; balance?: string; error?: string; asOf?: string; readAt?: string; readDeferred?: boolean; windows: MagpieQuotaWindow[] }
export interface DirectUsageAgentSummary {
  agentId: string
  name: string
  kind: string
  connectionId: string
  connectionName: string
  sessions: number
  requests: number
  totalTokens: number
  inputTokens: number
  outputTokens: number
  cacheReadInputTokens: number
  cacheCreationInputTokens: number
  reasoningOutputTokens: number
  cacheHitRate: number
  shareRatio: number
}
export interface UsageServerOption {
  id: string
  name: string
}
export interface DirectUsageSessionRow {
  sessionId: string
  agentId: string
  agentName: string
  agentKind: string
  connectionId?: string
  connectionName: string
  title: string
  workspace: string
  model: string
  updatedAt: string
  requests: number
  inputTokens: number
  outputTokens: number
  cacheReadInputTokens: number
  cacheCreationInputTokens: number
  reasoningOutputTokens: number
  totalTokens: number
}
export interface OcxUsageResponse {
  gatewayType?: 'magpie' | 'opencodex' | 'direct' | 'sessions'
  bucket?: 'hour' | 'day' | 'week'
  range: string
  surface: string
  connectionId?: string
  since: number
  generatedAt: string
  summary: Record<string, number>
  days: Array<{ date: string; requests: number; measuredRequests?: number; reportedRequests?: number; totalTokens: number; inputTokens?: number; outputTokens?: number; cacheReadInputTokens?: number; reasoningOutputTokens?: number; estimatedCostUsd?: number; models?: Array<{ model: string; provider: string; requests: number; totalTokens: number; inputTokens?: number; outputTokens?: number }> }>
  models: OcxUsageBreakdown[]
  providers: OcxUsageBreakdown[]
  accounts: Array<{ accountLogLabel: string; ambiguous: boolean; requests: number; attemptCount: number; measuredAttempts: number; reportedAttempts: number; estimatedAttempts: number; unmeteredAttempts: number; inputTokens: number; outputTokens: number; cacheReadInputTokens: number; cacheCreationInputTokens: number; reasoningOutputTokens: number; totalTokens: number; usageCoverageRatio: number; estimatedCostUsd: number; pricedAttempts: number; unpricedAttempts: number; priceCoverageRatio: number }>
  servers?: UsageServerOption[]
  directAgents?: DirectUsageAgentSummary[]
  directSessions?: DirectUsageSessionRow[]
  daemonUpgradeRequired?: boolean
  historyTruncated?: boolean
  truncatedPrefixBytes?: number
  entriesTruncated?: boolean
  entriesDropped?: number
  snapshotWindowStart?: number
  snapshotWindowEnd?: number
}
export interface OcxQuotaWindow { label: string; percent: number; resetAt?: number }
export interface OcxModelQuotaReport {
  provider: string
  label: string
  quota?: { fiveHourPercent?: number; fiveHourResetAt?: number; weeklyPercent?: number; weeklyResetAt?: number; monthlyPercent?: number; monthlyResetAt?: number; customWindows?: OcxQuotaWindow[] }
}
export interface OcxModelQuotaAccount { id: string; email?: string; logLabel?: string; plan?: string; paused?: boolean; error?: string; last?: boolean; asOf?: string; readAt?: string; readDeferred?: boolean; quota?: { customWindows?: OcxQuotaWindow[]; shortPercent?: number; shortResetAt?: number; weeklyPercent?: number; weeklyResetAt?: number } | null }
export interface OcxModelQuotaResponse { model: string; providers: string[]; reports: OcxModelQuotaReport[]; accounts: OcxModelQuotaAccount[]; paused?: boolean }

export type AgentUsageRange = '24h' | '7d' | '30d' | 'all'
export interface AgentUsageReport {
  range: AgentUsageRange
  summary: { calls: number; succeeded: number; failed: number; active_agents: number }
  agents: Array<{ agent_id: string; name: string; runtime: string; calls: number; succeeded: number; failed: number }>
  capabilities: Array<{ capability: string; calls: number; succeeded: number; failed: number }>
  recent: Array<{ capability: string; agent_id: string; name: string; runtime: string; success: boolean; duration_ms: number; occurred_at: string }>
}

export interface QrCreateResponse {
  id: string
  scan_secret: string
  expires_at: string
  confirmation_code: string
}

export interface QrPollResponse {
  status: 'pending' | 'approved' | 'rejected' | 'expired'
  authenticated?: boolean
}

export interface QrInspectResponse {
  status: 'pending' | 'approved' | 'rejected' | 'expired'
  expires_at: string
  confirmation_code: string
  device?: string
}

export interface QrApproveResponse {
  status: 'approved' | 'rejected' | 'expired'
}

export interface KernelProcessInfo {
  pid?: number
  creation_time?: number | string
}

export interface KernelAppStatus {
  state: string
  healthy: boolean
  process?: KernelProcessInfo
}

export interface KernelDaemonStatus {
  state: string
  active_sessions?: Record<string, unknown>
  process?: KernelProcessInfo
}

export interface KernelUpdateStatus {
  update_available: boolean
  [key: string]: unknown
}

export interface KernelStatusResponse {
  app: KernelAppStatus
  daemon: KernelDaemonStatus
  update: KernelUpdateStatus
}

export type KernelTarget = 'app' | 'daemon'
export type KernelAction = 'restart' | 'update'

export interface AppUpdateConfig {
  repo: string
  api_base?: string
  download_mirror?: string
  auto_check: boolean
  include_prerelease: boolean
}

export interface AppUpdateAsset {
  filename: string
  url: string
  sha256?: string
  size: number
  kind: string
  platform: string
  arch: string
}

export interface AppUpdateRelease {
  tag: string
  version: string
  name: string
  notes: string
  html_url: string
  published_at?: string
  prerelease: boolean
  asset?: AppUpdateAsset | null
  manual_asset?: AppUpdateAsset | null
}

export interface AppUpdateDownloadState {
  state: 'idle' | 'downloading' | 'verifying' | 'ready' | 'applying' | 'error' | string
  version?: string
  filename?: string
  file_path?: string
  sha256?: string
  downloaded_bytes: number
  total_bytes: number
  percent: number
  error?: string
  updated_at?: string
}

export interface AppUpdateStatusResponse {
  current_version: string
  commit: string
  build_date: string
  platform: string
  arch: string
  packaged: boolean
  can_self_update: boolean
  unsupported_reason?: string
  config: AppUpdateConfig
  checking: boolean
  last_checked_at?: string
  check_error?: string
  update_available: boolean
  release?: AppUpdateRelease | null
  download: AppUpdateDownloadState
  daemon_update_pending: boolean
  daemon_update_message?: string
}

export interface CapabilityDispatchJobItem {
  item_id: string
  source_agent: string
  label?: string
}

export interface CapabilityDispatchJobReport {
  item_id: string
  item_label?: string
  target_id: string
  target_name?: string
  agent: string
  ok: boolean
  installed_path?: string
  message: string
}

export interface CapabilityDispatchJob {
  id: string
  status: 'running' | 'completed' | 'partial' | 'failed'
  capability_type: 'skill' | 'mcp' | 'plugin' | string
  source_target_id: string
  source_target_name?: string
  items: CapabilityDispatchJobItem[]
  target_matrix: Array<{ target_id: string; agent: string }>
  total_steps: number
  completed_steps: number
  success_count: number
  failed_count: number
  current_label?: string
  reports: CapabilityDispatchJobReport[]
  created_at: string
  updated_at: string
  finished_at?: string
}
export type KernelOperationStatus = 'queued' | 'running' | 'success' | 'failed'

export interface KernelOperationPayload {
  target: KernelTarget
  action: KernelAction
  confirm_active: true
}

export interface KernelOperationCreatedResponse {
  id: string
  status: 'queued'
  target: KernelTarget
  action: KernelAction
}

export interface KernelOperationResponse {
  id: string
  status: KernelOperationStatus
  target: KernelTarget
  action: KernelAction
  error?: string
  detail?: string
}
export class ApiError extends Error {
  readonly status: number
  readonly detail: string
  readonly code?: string

  constructor(status: number, detail: string, code?: string) {
    super(detail)
    this.name = 'ApiError'
    this.status = status
    this.detail = detail
    this.code = code
  }
}

async function parseResponseWithSize(response: Response): Promise<{ payload: unknown; bytes: number }> {
  if (response.status === 204) return { payload: undefined, bytes: 0 }
  try {
    const raw = await response.text()
    if (!raw) return { payload: undefined, bytes: 0 }
    try {
      return { payload: JSON.parse(raw) as unknown, bytes: raw.length }
    } catch {
      return { payload: raw, bytes: raw.length }
    }
  } catch {
    return { payload: undefined, bytes: 0 }
  }
}

const materializedWailsForms = new WeakSet<FormData>()

function isWailsDesktopHost(): boolean {
  return typeof window !== 'undefined' && window.location?.hostname === 'wails.localhost'
}

/**
 * WebView2's intercepted custom-scheme (wails.localhost) multipart handler omits
 * disk-backed File stream bytes when passed directly inside FormData. Reading the
 * bytes into an in-memory Blob before sending guarantees non-empty uploads across
 * all endpoints (.zip archives, videos, images, audio, workspace files).
 */
export async function materializeUploadBlob(blob: Blob, fallbackType?: string): Promise<Blob> {
  if (!isWailsDesktopHost()) {
    return fallbackType && blob.type !== fallbackType ? new Blob([blob], { type: fallbackType }) : blob
  }
  let bytes: ArrayBuffer
  try {
    bytes = await blob.arrayBuffer()
  } catch {
    throw new Error('无法读取本地文件内容（不支持直接拖拽文件夹，请打包为 .zip 后上传）')
  }
  return new Blob([bytes], { type: fallbackType || blob.type })
}

export function markFormDataMaterialized(form: FormData): void {
  materializedWailsForms.add(form)
}

async function materializeWailsFormData(form: FormData): Promise<FormData> {
  if (!isWailsDesktopHost() || materializedWailsForms.has(form)) {
    return form
  }
  const rebuilt = new FormData()
  for (const [key, value] of form.entries()) {
    if (value instanceof Blob) {
      const materialized = await materializeUploadBlob(value)
      if (value instanceof File) {
        rebuilt.append(key, materialized, value.name)
      } else {
        rebuilt.append(key, materialized)
      }
    } else {
      rebuilt.append(key, value)
    }
  }
  materializedWailsForms.add(rebuilt)
  return rebuilt
}

export async function authenticatedApiFetch(path: string, init: RequestInit = {}): Promise<Response> {
  const headers = new Headers(init.headers)
  headers.set('Accept', 'application/json')
  const sameOrigin = typeof window !== 'undefined' && new URL(path, window.location.href).origin === window.location.origin
  let localToken: string | null = null
  try {
    if (sameOrigin && typeof localStorage !== 'undefined' && typeof localStorage.getItem === 'function') {
      localToken = localStorage.getItem('astrorder:token')
    }
  } catch {}
  if (localToken && !headers.has('Authorization')) {
    headers.set('Authorization', `Bearer ${localToken}`)
  }
  const body = init.body instanceof FormData ? await materializeWailsFormData(init.body) : init.body
  return fetch(path, {
    ...init,
    body,
    credentials: sameOrigin ? 'include' : 'omit',
    headers,
  })
}

/**
 * Resolves a WebSocket authentication token.
 * - Uses localStorage token if the user logged in manually.
 * - In packaged desktop mode where HTTP auth is handled via Go-side proxy +
 *   HttpOnly cookie (no secret in JS), mints a short-lived single-use WS ticket
 *   so direct ws://127.0.0.1:<port> connections authenticate seamlessly.
 * - In regular browser/PWA mode, returns null so same-origin cookies apply.
 */
export async function resolveWsAuthToken(): Promise<string | null> {
  try {
    if (typeof localStorage !== 'undefined' && typeof localStorage.getItem === 'function') {
      const localToken = localStorage.getItem('astrorder:token')
      if (localToken) return localToken
    }
  } catch {}
  if (!isDesktopEnvironment()) return null
  try {
    const res = await api.issueWsTicket()
    return res?.ticket || null
  } catch {
    return null
  }
}

export async function request<T>(path: string, init: RequestInit = {}): Promise<T> {
  const startedAt = typeof performance !== 'undefined' ? performance.now() : Date.now()
  const method = (init.method || 'GET').toUpperCase()
  let status = 0
  let bytes = 0
  try {
    const response = await authenticatedApiFetch(`${API_PREFIX}${path}`, init)
    status = response.status
    const parsed = await parseResponseWithSize(response)
    bytes = parsed.bytes
    const payload = parsed.payload
    if (!response.ok) {
      const detail =
        typeof payload === 'object' && payload !== null && 'detail' in payload && typeof payload.detail === 'string'
          ? payload.detail
          : `请求失败（${response.status}）`
      throw new ApiError(response.status, detail, payload && typeof payload === 'object' && 'code' in payload && typeof payload.code === 'string' ? payload.code : undefined)
    }
    return payload as T
  } finally {
    const now = typeof performance !== 'undefined' ? performance.now() : Date.now()
    clientPerf.recordApiTiming(method, path, status, Math.max(0, now - startedAt), bytes)
  }
}

function jsonRequest<T>(path: string, body: unknown, method = 'POST'): Promise<T> {
  return request<T>(path, {
    method,
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify(body),
  })
}

function sessionPath(sessionId: string): string {
  return `/sessions/${encodeURIComponent(sessionId)}`
}

export interface BrowserTab {
  id: string
  title: string
  url: string
  active: boolean
}

export interface BrowserLog {
  type: 'error' | 'warn' | 'log' | 'info' | 'network_error'
  text: string
  time: number
}

export interface BrowserSnapshot {
  url: string
  title: string
  screenshot: string
  mime_type: string
  revision: number
  captured_at: number
  tabs?: BrowserTab[]
  active_target_id?: string
  target_id?: string
  error_count?: number
}

export interface RtkStatus {
  installed: boolean
  version: string | null
  executable: string | null
  detail?: string
  agents: Array<{ kind: string; name: string; enabled: boolean; supported: boolean; detail?: string }>
  daily: Array<{ date: string; commands: number; input_tokens: number; output_tokens: number; saved_tokens: number }>
  summary: { total_commands: number; total_input: number; total_output: number; total_saved: number; avg_savings_pct: number }
}

export interface LocalVoicePluginStatus {
  id: string
  name: string
  enabled: boolean
  state: 'disabled' | 'installing' | 'starting' | 'running' | 'stopping' | 'error'
  available: boolean
  progress: number | null
  error: string | null
  pid: number | null
  device: string
  model: string
}

export const api = {
  setSessionGoalStatus: (sessionId: string, agentId: string, status: 'paused' | 'active') => jsonRequest<{ goal: Record<string, unknown>; source: string }>(`/sessions/${encodeURIComponent(sessionId)}/goal?agent_id=${encodeURIComponent(agentId)}`, { status }, 'PUT'),
  setSessionGoal: (sessionId: string, agentId: string, objective: string) => jsonRequest<{ goal: Record<string, unknown>; source: string }>(`/sessions/${encodeURIComponent(sessionId)}/goal?agent_id=${encodeURIComponent(agentId)}`, { objective }, 'PUT'),
  clearSessionGoal: (sessionId: string, agentId: string) => request<{ goal: null; source: string }>(`/sessions/${encodeURIComponent(sessionId)}/goal?agent_id=${encodeURIComponent(agentId)}`, { method: 'DELETE' }),
  transcribeAudio: (file: File, signal?: AbortSignal) => {
    const body = new FormData()
    body.append('file', file)
    return request<{ text: string }>('/audio/transcriptions', { method: 'POST', body, signal })
  },
  getLocalVoicePlugin: () => request<LocalVoicePluginStatus>('/audio/local-plugin'),
  setLocalVoicePlugin: (enabled: boolean) => jsonRequest<LocalVoicePluginStatus>('/audio/local-plugin', { enabled }, 'PUT'),
  getRtk: (id: string, days: string) => request<RtkStatus>(`/rtk/${encodeURIComponent(id)}?days=${encodeURIComponent(days)}`),
  installRtk: (id: string) => request<RtkStatus>(`/rtk/${encodeURIComponent(id)}/install`, { method: 'POST' }),
  upgradeRtk: (id: string) => request<RtkStatus>(`/rtk/${encodeURIComponent(id)}/upgrade`, { method: 'POST' }),
  setRtkAgent: (id: string, kind: string, enabled: boolean) => request<RtkStatus>(`/rtk/${encodeURIComponent(id)}/agents/${encodeURIComponent(kind)}`, { method: 'PUT', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify({ enabled }) }),
  getBrowserScreenshot: (agentId: string, sessionId: string, refresh = false, targetId?: string) => request<BrowserSnapshot>(
    `/browser/screenshot?agent_id=${encodeURIComponent(agentId)}&session_id=${encodeURIComponent(sessionId)}&refresh=${refresh}${targetId ? '&target_id=' + encodeURIComponent(targetId) : ''}`
  ),
  navigateBrowser: (agentId: string, sessionId: string, url: string, targetId?: string) => jsonRequest<BrowserSnapshot>('/browser/navigate', { agent_id: agentId, session_id: sessionId, url, target_id: targetId }),
  selectBrowserTab: (agentId: string, sessionId: string, targetId: string) => jsonRequest<BrowserSnapshot>('/browser/tabs/select', { agent_id: agentId, session_id: sessionId, target_id: targetId }),
  newBrowserTab: (agentId: string, sessionId: string, url?: string) => jsonRequest<BrowserSnapshot>('/browser/tabs/new', { agent_id: agentId, session_id: sessionId, url }),
  closeBrowserTab: (agentId: string, sessionId: string, targetId: string) => jsonRequest<BrowserSnapshot>('/browser/tabs/close', { agent_id: agentId, session_id: sessionId, target_id: targetId }),
  interactBrowser: (
    agentId: string,
    sessionId: string,
    action: 'click' | 'wheel' | 'text' | 'back' | 'forward',
    params?: { x?: number; y?: number; ratio_x?: number; ratio_y?: number; delta_y?: number; text?: string; targetId?: string }
  ) => jsonRequest<BrowserSnapshot>('/browser/interact', {
    agent_id: agentId,
    session_id: sessionId,
    action,
    target_id: params?.targetId,
    x: params?.x,
    y: params?.y,
    ratio_x: params?.ratio_x,
    ratio_y: params?.ratio_y,
    delta_y: params?.delta_y,
    text: params?.text,
  }),
  getBrowserPageContent: (agentId: string, sessionId: string, targetId?: string) => request<{
    title: string
    url: string
    text: string
    session_key: string
    target_id: string
  }>(`/browser/page-content?agent_id=${encodeURIComponent(agentId)}&session_id=${encodeURIComponent(sessionId)}${targetId ? '&target_id=' + encodeURIComponent(targetId) : ''}`),
  getBrowserDiagnostics: (agentId: string, sessionId: string, targetId?: string) => request<{
    session_key: string
    target_id?: string
    logs: BrowserLog[]
  }>(`/browser/diagnostics?agent_id=${encodeURIComponent(agentId)}&session_id=${encodeURIComponent(sessionId)}${targetId ? '&target_id=' + encodeURIComponent(targetId) : ''}`),
  getPreferences: () => request<WorkspacePreferences>('/preferences'),
  importPreferences: (values: PreferencePatch) => jsonRequest<WorkspacePreferences>('/preferences/import', values),
  updatePreferences: (values: PreferencePatch) => jsonRequest<WorkspacePreferences>('/preferences', values, 'PATCH'),
  getAgentSessionCLI: (agentId: string) => request<{ ready: boolean; message: string; home: string }>(`/capabilities/session-cli?agent_id=${encodeURIComponent(agentId)}`),
  configureAgentSessionCLI: (agentId: string) => jsonRequest<{ ready: boolean; message: string; home: string }>('/capabilities/session-cli', { agent_id: agentId }),
  getObservations: (agentId: string, sessionId?: string) => request<{ status: { installed?: boolean; trusted?: boolean; needs_review?: boolean; last_event_at?: number }; items: { id: string; event: string; label: string; observed_at: number; tool_name?: string }[] }>(`/agents/${encodeURIComponent(agentId)}/observations${sessionId ? '?session_id='+encodeURIComponent(sessionId) : ''}`),
  installObserver: (agentId: string) => jsonRequest<{ ok: boolean; installed?: boolean; trusted?: boolean; needs_review?: boolean; error?: string; trust_error?: string; rewrite?: { files: number; handlers: number } }>(`/agents/${encodeURIComponent(agentId)}/observer`, {}),
  getAuthSession: () => request<AuthSession>('/auth/session'),
  login: (token: string) => jsonRequest<AuthSession>('/auth/session', { token }),
  logout: () => request<void>('/auth/session', { method: 'DELETE' }),
  issueWsTicket: () => request<{ ticket: string; expires_in: number }>('/auth/ws-ticket', { method: 'POST' }),
  getPushSettings: () => request<{ public_key: string }>('/notifications/push'),
  savePushSubscription: (subscription: { endpoint: string; keys: Record<string, string>; origin: string; mobile: boolean }) =>
    jsonRequest<{ enabled: boolean }>('/notifications/push', subscription, 'PUT'),
  deletePushSubscription: (endpoint: string) => jsonRequest<{ enabled: boolean }>('/notifications/push', { endpoint }, 'DELETE'),
  testPushSubscription: (endpoint: string) => jsonRequest<{ accepted: boolean }>('/notifications/push/test', { endpoint }),
  createQrSession: () => jsonRequest<QrCreateResponse>('/auth/qr/create', {}),
  pollQrSession: (id: string) => jsonRequest<QrPollResponse>('/auth/qr/poll', { id }),
  inspectQrSession: (id: string, scan_secret: string) => jsonRequest<QrInspectResponse>('/auth/qr/inspect', { id, scan_secret }),
  approveQrSession: (id: string, scan_secret: string, decision: 'approve' | 'reject') => jsonRequest<QrApproveResponse>('/auth/qr/approve', { id, scan_secret, decision }),
  getKernelStatus: () => request<KernelStatusResponse>('/services/kernels/status'),
  createKernelOperation: (payload: KernelOperationPayload) =>
    jsonRequest<KernelOperationCreatedResponse>('/services/kernels/operations', payload),
  getKernelOperation: (id: string) =>
    request<KernelOperationResponse>(`/services/kernels/operations/${encodeURIComponent(id)}`),
  getAppUpdateStatus: () => request<AppUpdateStatusResponse>('/services/updates/status'),
  checkAppUpdate: () => jsonRequest<AppUpdateStatusResponse>('/services/updates/check', {}),
  downloadAppUpdate: () => jsonRequest<AppUpdateStatusResponse>('/services/updates/download', {}),
  applyAppUpdate: (desktopPid?: number) =>
    jsonRequest<AppUpdateStatusResponse>('/services/updates/apply', {
      confirm: true,
      ...(desktopPid && desktopPid > 0 ? { desktop_pid: desktopPid } : {}),
    }),
  saveAppUpdateConfig: (config: AppUpdateConfig) =>
    jsonRequest<AppUpdateStatusResponse>('/services/updates/config', config, 'PUT'),
  getBootstrap: () => request<BootstrapPayload>('/bootstrap'),
  getPresence: () => request<{ items: Array<{ agent_id: string; id: string; last_user_at: string }>; open?: Array<{ agent_id: string; id: string }>; live?: Array<{ agent_id: string; id: string }> }>('/presence'),
  getAgents: () => request<{ items: Agent[] }>('/agents'),
  getSessionModel: (sessionId: string, agentId: string) => request<SessionModelBinding>(`${sessionPath(sessionId)}/model?agent_id=${encodeURIComponent(agentId)}`),
  getOpenSessions: () => request<{ known_agent_ids: string[]; items: { agent_id: string; id: string }[]; live?: { agent_id: string; id: string }[] }>('/open-sessions'),
  getSessions: (agentId?: string) => {
    const query = agentId ? `?agent_id=${encodeURIComponent(agentId)}` : ''
    return request<{ items: Session[] }>(`/sessions${query}`)
  },
  renewSessionView: (sessionId: string, agentId: string) =>
    request<{ ok: boolean }>(`${sessionPath(sessionId)}/view-lease?agent_id=${encodeURIComponent(agentId)}`, { method: 'POST' }),
  syncSession: (sessionId: string, agentId: string) =>
    request<Session>(`${sessionPath(sessionId)}/sync?agent_id=${encodeURIComponent(agentId)}`, { method: 'POST' }),
  refreshSessionActivity: (agentId?: string) => {
    const query = agentId ? `?agent_id=${encodeURIComponent(agentId)}` : ''
    return request<{ updated: number; agents: { agent_id: string; kind: string; updated?: number; error?: string }[] }>(
      `/sessions/refresh-activity${query}`,
      { method: 'POST' },
    )
  },
  getMessages: (sessionId: string, agentId: string, before?: string, limit = 50) => {
    const query = new URLSearchParams({ agent_id: agentId, limit: String(limit) })
    if (before) query.set('before', before)
    return request<{ items: import('../domain/types').Message[]; next_cursor: string | null }>(
      `${sessionPath(sessionId)}/messages?${query.toString()}`,
    )
  },
  getCommands: (sessionId: string, agentId: string) =>
    request<{ items: Command[] }>(
      `${sessionPath(sessionId)}/commands?agent_id=${encodeURIComponent(agentId)}`,
    ),
  getBackgroundProcesses: (sessionId: string, agentId: string) =>
    request<{ items: Task[] }>(
      `${sessionPath(sessionId)}/background-processes?agent_id=${encodeURIComponent(agentId)}`,
    ),
  getTasks: (sessionId: string, agentId: string) =>
    request<{ items: Task[] }>(
      `${sessionPath(sessionId)}/tasks?agent_id=${encodeURIComponent(agentId)}`,
    ),
  getSessionSwarm: (
    sessionId: string,
    agentId: string,
    options?: { memberConversationId?: string; memberLimit?: number },
  ) => {
    const query = new URLSearchParams({ agent_id: agentId })
    if (options?.memberConversationId) {
      query.set('member_conversation_id', options.memberConversationId)
    }
    if (options?.memberLimit) {
      query.set('member_limit', String(options.memberLimit))
    }
    return request<SessionSwarm>(`${sessionPath(sessionId)}/swarm?${query.toString()}`)
  },
  listAllSchedules: () => request<{ items: SessionSchedule[] }>('/schedules'),
  listSessionSchedules: (sessionId: string, agentId: string) =>
    request<{ items: SessionSchedule[] }>(
      `${sessionPath(sessionId)}/schedules?agent_id=${encodeURIComponent(agentId)}`,
    ),
  createSessionSchedule: (sessionId: string, payload: SessionScheduleInput) =>
    request<SessionSchedule>(`${sessionPath(sessionId)}/schedules`, {
      method: 'POST',
      body: JSON.stringify(payload),
    }),
  updateSessionSchedule: (scheduleId: string, payload: SessionSchedulePatch) =>
    request<SessionSchedule>(`/schedules/${encodeURIComponent(scheduleId)}`, {
      method: 'PATCH',
      body: JSON.stringify(payload),
    }),
  deleteSessionSchedule: (scheduleId: string) =>
    request<{ deleted: boolean; id: string }>(`/schedules/${encodeURIComponent(scheduleId)}`, {
      method: 'DELETE',
    }),
  runSessionScheduleNow: (scheduleId: string) =>
    request<SessionScheduleRunResult>(`/schedules/${encodeURIComponent(scheduleId)}/run`, {
      method: 'POST',
    }),
  previewSessionSchedule: (payload: {
    schedule_kind: string
    cron_expr?: string
    interval_minutes?: number
    daily_time?: string
    weekday_mask?: number
    run_at?: string
    timezone?: string
    count?: number
  }) =>
    request<SessionSchedulePreview>('/schedules/preview', {
      method: 'POST',
      body: JSON.stringify(payload),
    }),
  uploadAttachment: async (file: File) => {
    const desktop = (window as unknown as { astrorderDesktop?: { getPathForFile?: (file: File) => string | Promise<string> } }).astrorderDesktop
    const sourcePathPromise = desktop?.getPathForFile?.(file)
    const form = new FormData()
    // WebView2's intercepted multipart stream can omit disk-backed File bytes.
    // Materialize them before fetch while resolving the path from the original.
    const upload = await materializeUploadBlob(file)
    form.append('file', upload, file.name)
    markFormDataMaterialized(form)
    const sourcePath = await sourcePathPromise
    if (sourcePath) form.append('source_path', sourcePath)
    return request<Attachment>('/attachments', { method: 'POST', body: form })
  },
  createCommand: (payload: CommandPayload) => jsonRequest<Command>('/commands', payload),
  editQueuedCommand: (commandId: string, agentId: string, sessionId: string, text: string) =>
    jsonRequest<Command>(`/commands/${encodeURIComponent(commandId)}`, { agent_id: agentId, session_id: sessionId, text }, 'PATCH'),
  sendQueuedCommand: (commandId: string, agentId: string, sessionId: string) =>
    jsonRequest<Command>(`/commands/${encodeURIComponent(commandId)}/send`, { agent_id: agentId, session_id: sessionId }),
  deleteQueuedCommand: (commandId: string, agentId: string, sessionId: string) => {
    const query = new URLSearchParams({ agent_id: agentId, session_id: sessionId })
    return request<Command>(`/commands/${encodeURIComponent(commandId)}?${query.toString()}`, { method: 'DELETE' })
  },
  startUpgradeJob: (agentIds: string[], title: string) =>
    jsonRequest<UpgradeJob>('/agents/upgrade/jobs', { agent_ids: agentIds, title }),
  getUpgradeJobs: () => request<{ items: UpgradeJob[] }>('/agents/upgrade/jobs'),
  cancelUpgradeJob: (id: string) =>
    jsonRequest<{ cancelled: boolean }>(`/agents/upgrade/jobs/${encodeURIComponent(id)}/cancel`, {}),
  upgradeAgentStream: async (
    agentId: string,
    onChunk: (chunk: string) => void,
    onInit?: (cmd: string) => void,
    signal?: AbortSignal,
  ): Promise<{ ok: boolean; exit_code: number }> => {
    let localToken: string | null = null
    try {
      if (typeof localStorage !== 'undefined' && typeof localStorage.getItem === 'function') {
        localToken = localStorage.getItem('astrorder:token')
      }
    } catch {}
    const res = await fetch(`${API_PREFIX}/agents/${encodeURIComponent(agentId)}/upgrade`, {
      method: 'POST',
      headers: {
        ...(localToken ? { 'Authorization': `Bearer ${localToken}` } : {}),
      },
      signal,
    })
    if (!res.ok) {
      const body = await res.json().catch(() => null)
      throw new Error(body?.detail || body?.error?.message || `升级请求失败: ${res.status} ${res.statusText}`)
    }
    if (!res.headers.get('Content-Type')?.includes('application/x-ndjson')) {
      throw new Error('升级接口未返回执行结果，请更新大内核后重试')
    }
    const reader = res.body?.getReader()
    if (!reader) throw new Error('流式读取不可用')
    const decoder = new TextDecoder()
    let buffer = ''
    let result: { ok: boolean; exit_code: number } | null = null
    const consume = (line: string) => {
      if (!line.trim()) return
      let item
      try { item = JSON.parse(line) }
      catch { throw new Error('升级流包含无效结果') }
      if (item.type === 'init' && item.command) onInit?.(item.command)
      else if (item.type === 'chunk' && item.data) onChunk(item.data)
      else if (item.type === 'error') throw new Error(item.error || '升级遇到错误')
      else if (item.type === 'done') {
        if (!Number.isInteger(item.exit_code) || typeof item.ok !== 'boolean') throw new Error('升级完成结果无效')
        result = { ok: item.ok && item.exit_code === 0, exit_code: item.exit_code }
      }
    }
    try {
      while (true) {
        const { done, value } = await reader.read()
        if (done) break
        buffer += decoder.decode(value, { stream: true })
        const lines = buffer.split('\n')
        buffer = lines.pop() || ''
        for (const line of lines) consume(line)
      }
      consume(buffer + decoder.decode())
      if (!result) throw new Error('升级流已结束，但未收到完成结果，请确认目标状态后重试')
      return result
    } finally {
      await reader.cancel().catch(() => {})
      reader.releaseLock()
    }
  },
  getUpgradeTargets: () =>
    request<{
      items: Array<{
        id: string
        name: string
        kind: AgentKind
        status: string
        connection_id: string
        current_version: string
        latest_version: string
        has_update: boolean
        version_error?: string
      }>
    }>('/agents/upgrade/targets'),
  createSession: (payload: { agent_id: string; workspace?: string | null; title?: string | null; project_id?: string | null; project_name?: string | null; parent_session_id?: string | null; ephemeral?: boolean; blackboard_scope?: 'session' | 'swarm' | 'group'; blackboard_scope_id?: string | null; worktree?: import('../domain/types').SessionWorktreePayload | null }) =>
    jsonRequest<Session>('/sessions', payload),
  forkSession: (sessionId: string, { worktree, branch_name, ...payload }: { agent_id: string; title?: string | null; worktree?: boolean; branch_name?: string | null; worktree_path?: string | null; worktree_base_ref?: string | null; worktree_layout?: 'sibling' | 'inside'; worktree_copy_files?: string[]; target_message_id?: string | null; turn_index?: number | null }) =>
    jsonRequest<Session>(`${sessionPath(sessionId)}/fork`, { ...payload, create_worktree: worktree, worktree_branch: branch_name }),
  branchSessionWithContext: (sessionId: string, payload: { agent_id: string; title?: string | null; target_message_id?: string | null; create_worktree?: boolean; worktree_branch?: string | null; worktree_path?: string | null; worktree_base_ref?: string | null; worktree_layout?: 'sibling' | 'inside'; worktree_copy_files?: string[]; worktree?: import('../domain/types').SessionWorktreePayload | null }) =>
    jsonRequest<Session>(`${sessionPath(sessionId)}/context-branch`, payload),
  handoffSession: (sessionId: string, sourceAgentId: string, targetAgentId: string, operationId: string, selection: { provider: string; model: string; effort: string }) =>
    jsonRequest<Session>(`${sessionPath(sessionId)}/handoff`, { operation_id: operationId, source_agent_id: sourceAgentId, target_agent_id: targetAgentId, ...selection }),
  getSessionHandoffContext: (sessionId: string, agentId: string) =>
    request<SessionHandoffContext>(`${sessionPath(sessionId)}/handoff-context?agent_id=${encodeURIComponent(agentId)}`),
  cancelHandoff: async (operationId: string) => {
    const result = await jsonRequest<{ cancelled: boolean }>(`/handoffs/${encodeURIComponent(operationId)}/cancel`, {})
    if (!result.cancelled) throw new Error('转交任务已结束，无法取消')
  },
  updateSession: (sessionId: string, payload: { agent_id: string; title?: string | null; workspace?: string | null; status?: string | null }) =>
    jsonRequest<Session>(sessionPath(sessionId), payload, 'PATCH'),
  deleteSession: (sessionId: string, agentId: string, options?: { remove_worktree?: boolean; delete_worktree_branch?: boolean; force_remove_worktree?: boolean }) => {
    const params = new URLSearchParams({ agent_id: agentId })
    if (options?.remove_worktree) params.set('remove_worktree', '1')
    if (options?.delete_worktree_branch) params.set('delete_worktree_branch', '1')
    if (options?.force_remove_worktree) params.set('force_remove_worktree', '1')
    return request<{ ok: boolean; id: string; worktree_removed?: boolean; worktree_branch_deleted?: boolean; worktree_error?: string }>(`${sessionPath(sessionId)}?${params.toString()}`, {
      method: 'DELETE',
    })
  },
  listGitWorktrees: (params: { workspace?: string | null; session_id?: string | null; connection_id?: string | null; include_statuses?: boolean; candidate_paths?: string[] }, signal?: AbortSignal) => {
    const q = new URLSearchParams()
    if (params.workspace) q.set('workspace', params.workspace)
    if (params.session_id) q.set('session_id', params.session_id)
    if (params.connection_id) q.set('connection_id', params.connection_id)
    if (params.include_statuses === false) q.set('include_statuses', '0')
    if (params.candidate_paths?.length) {
      for (const p of params.candidate_paths) {
        if (p.trim()) q.append('candidate_path', p.trim())
      }
    }
    return request<import('../domain/types').GitWorktreesResponse>(`/git/worktrees?${q.toString()}`, { signal })
  },
  createGitWorktree: (payload: { workspace?: string | null; session_id?: string | null; connection_id?: string | null; branch: string; base_ref?: string | null; create_branch?: boolean; target_path?: string | null; layout?: 'sibling' | 'inside'; copy_files?: string[] }) =>
    jsonRequest<import('../domain/types').GitWorktreeAddResult>('/git/worktrees', payload),
  removeGitWorktree: (payload: { workspace?: string | null; session_id?: string | null; connection_id?: string | null; target_path: string; force?: boolean; delete_branch?: boolean }) =>
    jsonRequest<import('../domain/types').GitWorktreeRemoveResult>('/git/worktrees/remove', payload),
  pruneGitWorktrees: (payload: { workspace?: string | null; session_id?: string | null; connection_id?: string | null }) =>
    jsonRequest<import('../domain/types').GitWorktreePruneResult>('/git/worktrees/prune', payload),
  mergeGitWorktree: (payload: { workspace?: string | null; session_id?: string | null; connection_id?: string | null; source_branch: string; target_branch?: string | null; strategy?: 'merge' | 'ff_only' | 'squash'; force?: boolean }) =>
    jsonRequest<import('../domain/types').GitWorktreeMergeResult>('/git/worktrees/merge', payload),
  bootstrapGitWorktree: (payload: { workspace?: string | null; session_id?: string | null; connection_id?: string | null; target_path?: string | null; copy_files?: string[] }) =>
    jsonRequest<import('../domain/types').GitWorktreeBootstrapResult>('/git/worktrees/bootstrap', payload),
  getBlackboard: (namespace = 'global') =>
    request<{ namespace: string; items: Record<string, unknown>; count: number }>(`/blackboard?namespace=${encodeURIComponent(namespace)}`),
  setBlackboard: (key: string, value: unknown, namespace = 'global') =>
    jsonRequest<{ ok: boolean; key: string; value: unknown }>('/agent/invoke', {
      capability: 'blackboard.set',
      input: { namespace, key, value },
    }),
  deleteBlackboard: (key: string, namespace = 'global') =>
    jsonRequest<{ ok: boolean; key: string }>('/agent/invoke', {
      capability: 'blackboard.delete',
      input: { namespace, key },
    }),
  getTelemetry: (key?: string) =>
    jsonRequest<{ items?: Record<string, any>; report?: any; exists?: boolean }>('/agent/invoke', {
      capability: 'swarm.telemetry.get',
      input: { key },
    }),

  listSos: () =>
    jsonRequest<{ items: any[]; count: number }>('/agent/invoke', {
      capability: 'swarm.sos.list',
      input: {},
    }),
  listBotGroups: () =>
    request<{ items: import('../domain/types').BotGroup[]; count: number }>('/bot-groups'),
  getBotGroup: (groupId: string) =>
    request<{ group: import('../domain/types').BotGroup }>(`/bot-groups/${encodeURIComponent(groupId)}`),
  createBotGroup: (payload: { name: string; description?: string | null; members: import('../domain/types').BotGroupMember[]; max_hops?: number }) =>
    jsonRequest<{ group: import('../domain/types').BotGroup; ok: boolean }>('/bot-groups', payload),
  updateBotGroup: (groupId: string, payload: Partial<{ name: string; description: string; members: import('../domain/types').BotGroupMember[]; max_hops: number; member_mutes: Record<string, boolean> }>) =>
    jsonRequest<{ group: import('../domain/types').BotGroup; ok: boolean }>(`/bot-groups/${encodeURIComponent(groupId)}`, payload, 'PATCH'),
  deleteBotGroup: (groupId: string) =>
    request<{ ok: boolean; id: string }>(`/bot-groups/${encodeURIComponent(groupId)}`, { method: 'DELETE' }),
  listGroupMessages: (groupId: string) =>
    request<{ items: import('../domain/types').GroupMessage[]; count: number }>(`/bot-groups/${encodeURIComponent(groupId)}/messages`),
  getGroupArtifacts: (groupId: string) =>
    request<import('../domain/types').GroupFiles>(`/bot-groups/${encodeURIComponent(groupId)}/artifacts`),
  recheckGroupArtifacts: (groupId: string) =>
    request<import('../domain/types').GroupFiles>(`/bot-groups/${encodeURIComponent(groupId)}/artifacts`, { method: 'POST' }),
  sendGroupMessage: (groupId: string, payload: { text: string; attachment_ids?: string[]; target_agent_id?: string | null; target_member_id?: string | null; mentions?: string[] }) =>
    jsonRequest<{ ok: boolean; message: import('../domain/types').GroupMessage; target_agent_id: string | null; target_member_id?: string | null; history_count: number }>(`/bot-groups/${encodeURIComponent(groupId)}/messages`, payload),
  stopGroup: (groupId: string) =>
    jsonRequest<{ ok: boolean; group: import('../domain/types').BotGroup }>(`/bot-groups/${encodeURIComponent(groupId)}/stop`, {}),
  retryGroup: (groupId: string) =>
    jsonRequest<{ ok: boolean; group: import('../domain/types').BotGroup }>(`/bot-groups/${encodeURIComponent(groupId)}/retry`, {}),
  recoverGroup: (groupId: string) =>
    jsonRequest<{ ok: boolean; group: import('../domain/types').BotGroup }>(`/bot-groups/${encodeURIComponent(groupId)}/recover`, {}),
  batchDeleteSessions: (sessions: Array<{ agent_id: string; id: string }>) =>
    jsonRequest<{ ok: boolean; deleted: Array<{ agent_id: string; id: string }>; failed: Array<{ agent_id: string; id: string; error: string }> }>(
      '/sessions/batch-delete',
      { sessions },
    ),
  deleteProject: (payload: {
    project_key?: string
    project_id?: string
    source_id?: string
    workspace?: string | null
    session_keys?: Array<{ agent_id: string; id: string }>
    delete_sessions?: boolean
  }) =>
    jsonRequest<{ ok: boolean; deleted_sessions: Array<{ agent_id: string; id: string }> }>(
      '/projects/delete',
      payload,
    ),
  createProject: (payload: {
    workspace: string
    name?: string
    connection_id?: string | null
    agent_id?: string | null
  }) =>
    jsonRequest<{ project: import('../domain/types').Project }>(
      '/projects',
      payload,
    ),
  getSessionModels: (sessionId: string, agentId: string) => request<{ items: { provider: string; model: string; label: string }[] }>(`${sessionPath(sessionId)}/models?agent_id=${encodeURIComponent(agentId)}`),
  getAgentCommands: (sessionId: string, agentId: string) => request<{ items: AgentCommand[] }>(`${sessionPath(sessionId)}/agent-commands?agent_id=${encodeURIComponent(agentId)}`),
  getAgentMentions: (sessionId: string, agentId: string) => request<{ items: AgentMention[] }>(`${sessionPath(sessionId)}/agent-mentions?agent_id=${encodeURIComponent(agentId)}`),
  setSessionModel: (sessionId: string, agentId: string, provider: string, model: string) => jsonRequest<{ provider: string; model: string; deferred?: boolean; effort?: string | null; reasoning_read_only?: boolean; supported_efforts?: string[] }>(`${sessionPath(sessionId)}/model`, { agent_id: agentId, provider, model }),
  setSessionReasoning: (sessionId: string, agentId: string, effort: string) => jsonRequest<{ effort: string; provider?: string; model?: string }>(`${sessionPath(sessionId)}/reasoning`, { agent_id: agentId, effort }),
  respondUserInput: (sessionId: string, payload: { id: string; agent_id: string; request_id: string; answers: Record<string, { answers: string[] }> }) => jsonRequest<{ accepted: boolean; request_id: string }>(`${sessionPath(sessionId)}/user-input`, payload),
  getSessionApprovalMode: (sessionId: string, agentId: string) => request<{ mode: import('../domain/types').ApprovalMode }>(`${sessionPath(sessionId)}/approval-mode?agent_id=${encodeURIComponent(agentId)}`),
  setSessionApprovalMode: (sessionId: string, agentId: string, mode: import('../domain/types').ApprovalMode) => jsonRequest<{ mode: import('../domain/types').ApprovalMode }>(`${sessionPath(sessionId)}/approval-mode`, { agent_id: agentId, mode }),
  getRuntime: () => request<RuntimePayload>('/runtime'),
  launchRuntime: (kind: string, workspace: string) =>
    jsonRequest<{ agent_id: string; status: string }>('/runtime/launch', { kind, workspace }),
  getUserActivity: () => request<{ items: Array<{ agent_id: string; id: string; last_user_at: string }>; live?: Array<{ agent_id: string; id: string }> }>('/user-activity'),
  getNetworkConfig: () =>
    request<{ public_url: string; allowed_origins: string[]; local_ip: string; port: number; token: string }>('/network/config'),
  updateNetworkConfig: (payload: { public_url?: string; allowed_origins?: string[] }) =>
    jsonRequest<{ public_url: string; allowed_origins: string[]; local_ip: string; port: number; token: string }>('/network/config', payload),
  getSystemOneConfig: () =>
    request<SystemOneConfig>('/services/jev/config'),
  getBrowserEngine: () => request<{ engine: BrowserEngine }>('/services/browser/config'),
  updateBrowserEngine: (engine: BrowserEngine) =>
    jsonRequest<{ engine: BrowserEngine }>('/services/browser/config', { engine }),
  updateSystemOneConfig: (payload: SystemOneConfigPatch) =>
    jsonRequest<SystemOneConfig>('/services/jev/config', payload),
  getSystemOneModels: () => request<{ items: Array<{ id: string; label: string }>; gateway_type: string; gateway_url: string }>('/services/jev/models'),
  getLlmConfig: () =>
    request<{ configured: boolean; masked_key: string; base_url: string; model: string; reasoning: string }>('/services/llm/config'),
  updateLlmConfig: (payload: { base_url: string; api_key?: string | null; model: string; reasoning: string }) =>
    jsonRequest<{ configured: boolean; masked_key: string; base_url: string; model: string; reasoning: string }>('/services/llm/config', payload),
  testLlmConnection: (payload: { base_url: string; api_key?: string | null; model: string; reasoning: string }) =>
    jsonRequest<{ ok: boolean; model: string; reply: string }>('/services/llm/test', payload),
  getAiProviders: () => request<AiProvidersConfig>('/services/providers'),
  saveAiProvider: (payload: AiProviderPatch) =>
    jsonRequest<{ config: AiProvidersConfig; provider: AiProvider }>('/services/providers', payload),
  deleteAiProvider: (id: string) =>
    request<AiProvidersConfig>(`/services/providers/${encodeURIComponent(id)}`, { method: 'DELETE' }),
  setDefaultAiProvider: (payload: { provider_id: string; model: string; reasoning?: string }) =>
    jsonRequest<AiProvidersConfig>('/services/providers/default', payload, 'PUT'),
  fetchAiProviderModels: (payload: { provider_id?: string; protocol?: AiProviderProtocol; base_url?: string; api_key?: string; agent_id?: string }) =>
    jsonRequest<AiProviderModelsResponse>('/services/providers/models', payload),
  testAiProvider: (payload: { provider_id?: string; protocol?: AiProviderProtocol; base_url?: string; api_key?: string; agent_id?: string; model?: string; reasoning?: string }) =>
    jsonRequest<AiProviderTestResponse>('/services/providers/test', payload),
  curateHandoffWithSystemOne: (sessionId: string, agentId: string) =>
    jsonRequest<{ ok: boolean; summary: string; phase: string; blocker: string }>('/sessions/handoff-curate', { session_id: sessionId, agent_id: agentId }),
  testSystemOneConnection: (payload: SystemOneConfigPatch) =>
    jsonRequest<{ ok: boolean; details: SystemOneTestDetails }>('/services/jev/test', payload),
  detectQuickConfirm: (text: string) =>
    jsonRequest<{
      configured: boolean
      source: 'decision_model' | 'unconfigured' | 'fallback'
      needs_confirm: boolean
      kind?: string
      confidence?: number
    }>('/services/jev/quick-confirm', { text }),
  getConnections: () => request<ConnectionsPayload>('/connections'),
  getEnvironments: () => request<{ items: Array<{ id: string; name: string; method: 'local' | 'ssh'; discovered: boolean; os?: string; agents: Array<{ kind: AgentKind; available: boolean; state: string; detail: string; executable?: string; daemon_mode?: boolean; registered_in_daemon?: boolean; plugin_enabled?: boolean }> }> }>('/environments'),
  discoverEnvironment: (id: string) => request(`/environments/${encodeURIComponent(id)}/discover`, { method: 'POST' }),
  changeEnvironmentAgent: (id: string, kind: string, connect: boolean) => request(`/environments/${encodeURIComponent(id)}/agents/${kind}/${connect ? 'connect' : 'disconnect'}`, { method: 'POST' }),
  restartEnvironmentAgent: (id: string, kind: string, confirmActive = false) =>
    jsonRequest(`/environments/${encodeURIComponent(id)}/agents/${kind}/restart`, { confirm_active: confirmActive }),
  getIdleReconnectSettings: () =>
    request<IdleReconnectStatusResponse>('/connections/idle-reconnect'),
  updateIdleReconnectSettings: (settings: IdleReconnectSettings) =>
    jsonRequest<IdleReconnectStatusResponse>('/connections/idle-reconnect', settings, 'PUT'),
  runIdleReconnectNow: () =>
    request<IdleReconnectStatusResponse>('/connections/idle-reconnect/run', { method: 'POST' }),
  getCodexConnection: () => request<CodexConnectionStatus>('/connections/codex'),
  connectCodex: () => request<CodexConnectionStatus>('/connections/codex/connect', { method: 'POST' }),
  disconnectCodex: () => request<CodexConnectionStatus>('/connections/codex/disconnect', { method: 'POST' }),
  getConnectionHistory: (connectionId: string, before?: string) =>
    request<{ items: ConnectionHistoryEntry[]; next_cursor: string | null }>(
      `/connections/${encodeURIComponent(connectionId)}/history?limit=50${before ? `&before=${encodeURIComponent(before)}` : ''}`,
    ),
  connectLocalHermes: () => request<ConnectionsPayload>('/connections/local/connect', { method: 'POST' }),
  disconnectLocalHermes: () => request<ConnectionsPayload>('/connections/local/disconnect', { method: 'POST' }),
  saveSshConnection: (settings: SshConnectionSettings) =>
    jsonRequest<SshConnection>('/connections/ssh', settings, 'PUT'),
  updateSshConnection: (connectionId: string, settings: SshConnectionSettings) =>
    jsonRequest<SshConnection>(`/connections/ssh/${encodeURIComponent(connectionId)}`, settings, 'PUT'),
  testSshConnection: (connectionId?: string) =>
    request<ConnectionsPayload>(
      connectionId ? `/connections/ssh/${encodeURIComponent(connectionId)}/test` : '/connections/ssh/test',
      { method: 'POST' },
    ),
  connectSshConnection: (connectionId?: string) =>
    request<ConnectionsPayload>(
      connectionId ? `/connections/ssh/${encodeURIComponent(connectionId)}/connect` : '/connections/ssh/connect',
      { method: 'POST' },
    ),
  disconnectSshConnection: (connectionId?: string) =>
    request<ConnectionsPayload>(
      connectionId ? `/connections/ssh/${encodeURIComponent(connectionId)}/disconnect` : '/connections/ssh/disconnect',
      { method: 'POST' },
    ),
  deleteSshConnection: (connectionId: string) =>
    request<ConnectionsPayload>(`/connections/ssh/${encodeURIComponent(connectionId)}`, { method: 'DELETE' }),
  getSessionUsage: (sessionId: string, agentId?: string) =>
    request<{
      ok: boolean
      session_id: string
      model: string
      context_window: number
      last_input_tokens: number
	  context_available?: boolean
	  source?: string
      used_percentage: number
      total_tokens: number
      input_tokens: number
      output_tokens: number
      cached_tokens: number
      reasoning_tokens: number
      cache_hit_rate: number
      speed?: number | null
    }>(`/sessions/${encodeURIComponent(sessionId)}/usage${agentId ? '?agent_id=' + encodeURIComponent(agentId) : ''}`),
  getAgentUsage: (range: AgentUsageRange) => request<AgentUsageReport>(`/agent/usage?range=${encodeURIComponent(range)}`),
  getAnalyticsConfig: () => request<{ statistics_url?: string; gateway_type: 'opencodex' | 'magpie'; management_url: string; inference_url: string; target_overrides: Record<string, string>; masked_key: string; masked_management_key?: string; gateway_profiles?: Record<string, GatewayProfile> }>('/analytics/config'),
  updateAnalyticsConfig: (payload: { statistics_url?: string; gateway_type: 'opencodex' | 'magpie'; management_url: string; inference_url: string; target_overrides: Record<string, string>; api_key?: string; management_key?: string; clear_management_key?: boolean; gateway_profiles?: Record<string, any> }) => jsonRequest<{ statistics_url?: string; gateway_type: 'opencodex' | 'magpie'; management_url: string; inference_url: string; target_overrides: Record<string, string>; masked_key: string; masked_management_key?: string; gateway_profiles?: Record<string, GatewayProfile> }>('/analytics/config', payload, 'PUT'),
  getModelSyncTargets: () => request<{ items: Array<{ id: string; kind: 'local' | 'wsl' | 'ssh'; name: string; state?: string; agents: string[] }> }>('/model-sync/targets'),
  previewModelSync: (targets: Array<{ target_id: string; agents: string[] }>) => jsonRequest<{
    catalog_fingerprint: string
    model_count: number
    targets: Array<{
      target_id: string
      agents: string[]
      reload_pending: boolean
      hermes: { dynamic: boolean; status: string }
      model_diff?: { added?: string[] | null; removed?: string[] | null; kept_count?: number | null }
      changes?: Array<{ file: string; changed: boolean; current_sha256: string; expected_sha256: string; diff?: string }> | null
    }>
  }>('/model-sync/preview', { targets }),
  startModelSync: (targets: Array<{ target_id: string; agents: string[] }>) => jsonRequest<{ id: string; status: string }>('/model-sync/jobs', { targets }),
  getModelSyncJobs: () => request<{ items: Array<{ id: string; status: 'running' | 'success' | 'failed' | 'cancelled'; error?: string; targets: Array<{ target_id: string; status: string; changed?: string[]; reload_pending?: boolean; error?: string }> | null }> }>('/model-sync/jobs'),
  cancelModelSync: (id: string) => request<{ cancelled: boolean }>(`/model-sync/jobs/${encodeURIComponent(id)}/cancel`, { method: 'POST' }),

  // OpenViking 记忆与知识库相关接口
  getMemoryConfig: () => request<{ url: string; masked_key: string }>('/memory/config'),
  updateMemoryConfig: (payload: { url: string; api_key?: string }) => jsonRequest<{ url: string; masked_key: string }>('/memory/config', payload, 'POST'),
  getMemoryHealth: () => request<{ healthy: boolean; status: string; version?: string }>('/memory/health'),
  getMemoryTree: (uri = 'viking://') => request<{ uri: string; items: Array<{ uri: string; size: number; isDir: boolean; modTime: string; rel_path?: string; abstract?: string }> }>(`/memory/tree?uri=${encodeURIComponent(uri)}`),
  getMemoryLs: (uri = 'viking://') => request<{ uri: string; items: Array<{ uri: string; size: number; isDir: boolean; modTime: string; rel_path?: string; abstract?: string }> }>(`/memory/ls?uri=${encodeURIComponent(uri)}`),
  getMemoryContent: (uri: string) => request<{ uri: string; content: string }>(`/memory/content?uri=${encodeURIComponent(uri)}`),
  searchMemory: (payload: { query: string; scope?: string; limit?: number }) => jsonRequest<{ items: Array<{ uri: string; score: number; abstract?: string; level?: number; context_type?: string }> }>('/memory/search', payload, 'POST'),
  getMemoryTargets: () => request<{ items: Array<{ id: string; kind: 'local' | 'wsl' | 'ssh'; name: string; state?: string; agents: string[] }> }>('/memory/targets'),
  getMemoryTargetStatus: (targetId: string) => request<{ target_id: string; ovcli_status: string; hooks_enabled: boolean; plugin_installed?: boolean; target_url: string; hermes_status?: string; hermes_endpoint?: string; raw_output?: string }>(`/memory/targets/${encodeURIComponent(targetId)}/status`),
  applyMemoryConfig: (targetIds: string[]) => jsonRequest<{ items: Array<{ target_id: string; success: boolean; detail: string }> }>('/memory/apply', { target_ids: targetIds }, 'POST'),

  // Skills 管理相关
  getSkillsTargets: () => request<{ targets: Array<{ id: string; kind: 'local' | 'wsl' | 'ssh'; name: string; skills_count: number; skills: Array<{ name: string; path?: string; scope?: string; agents?: string[]; source?: string; sourceUrl?: string }> }> }>('/skills/targets'),
  getSessionSkills: (params: { agent_id?: string; agent_kind?: string; connection_id?: string | null; workspace?: string | null; refresh?: boolean }) => {
    const query = new URLSearchParams()
    if (params.agent_id) query.set('agent_id', params.agent_id)
    if (params.agent_kind) query.set('agent_kind', params.agent_kind)
    if (params.connection_id) query.set('connection_id', params.connection_id)
    if (params.workspace) query.set('workspace', params.workspace)
    if (params.refresh) query.set('refresh', '1')
    const qs = query.toString()
    return request<{
      target_id: string
      agent_family?: string
      workspace?: string
      items: Array<{
        name: string
        display_name?: string
        description: string
        path?: string
        scope: string
        origin: 'workspace' | 'user' | 'official' | 'plugin' | 'system'
        is_user: boolean
        tier: number
        source?: string
        plugin_id?: string
        agents?: string[]
      }>
    }>(`/skills/session${qs ? `?${qs}` : ''}`)
  },
  searchCommunitySkills: (q: string) => request<{ query: string; items: Array<{ pkg: string; name: string; repo: string; installs: string; url: string }> }>(`/skills/search?q=${encodeURIComponent(q)}`),
  installSkill: (payload: { target_ids: string[]; package_source: string; skill_name?: string }) => jsonRequest<{ results: Array<{ target_id: string; success: boolean; package: string; skill?: string; output?: string; error?: string }> }>('/skills/install', payload, 'POST'),
  removeSkill: (payload: { target_id: string; skill_name: string }) => jsonRequest<{ target_id: string; success: boolean; skill: string; output?: string }>('/skills/remove', payload, 'POST'),

  // 能力中心 (Capabilities: Skills, MCP, Plugins, Marketplaces)
  getCapabilitiesTargets: () => request<Array<{ id: string; kind: string; name: string }>>('/capabilities/targets'),
  getCapabilitiesSummary: (targetId: string, agent?: string) => {
    const query = new URLSearchParams({ target_id: targetId })
    if (agent && agent !== 'all') query.set('agent', agent)
    return request<{
      target_id: string
      target_name: string
      kind: string
      counts: { skills: number; mcp: number; plugins: number; marketplaces: number }
      skill_agents?: Array<{ id: string; label: string }>
      skills: Array<{ name: string; path?: string; scope?: string; agents?: string[]; source?: string; sourceUrl?: string; description?: string; agent?: string; category?: string; content?: string }>
      mcp_servers: Array<{
        name: string
        agent: string
        enabled: boolean
        transport: string
        url?: string
        command?: string
        args?: string[]
        headers?: Record<string, string>
        env?: Record<string, string>
        tools?: string[]
        source?: string
      }>
      plugins: Array<{ id: string; name: string; full_name?: string; agent: string; marketplace?: string; enabled: boolean; source?: string; config?: Record<string, any> }>
      marketplaces: Array<{ id: string; name: string; agent?: string; source_type: string; source: string; last_updated?: string; description?: string }>
    }>(`/capabilities/summary?${query.toString()}`)
  },
  searchMarketCapabilities: (q: string) => request<{ query: string; items: Array<{ pkg: string; name: string; repo: string; installs: string; url: string }> }>(`/skills/search?q=${encodeURIComponent(q)}`),

  // MCP 完整生命周期
  updateMcpServer: (payload: { target_id: string; agent: string; action: 'save' | 'toggle' | 'delete'; server: Record<string, any> }) =>
    jsonRequest<{ ok: boolean; action: string; agent: string; server: string }>('/capabilities/mcp/update', payload, 'POST'),
  pingMcpServer: (payload: { target_id: string; server: Record<string, any> }) =>
    jsonRequest<{ ok: boolean; status_code?: number; latency_ms: number; message: string }>('/capabilities/mcp/ping', payload, 'POST'),

  // 插件生命周期
  updatePluginState: (payload: { target_id: string; agent: string; action: 'toggle' | 'uninstall' | 'install' | 'import'; plugin_name?: string; source?: string; enabled?: boolean }) =>
    jsonRequest<{ ok: boolean; action: string; agent: string; plugin: string; output?: string }>('/capabilities/plugins/update', payload, 'POST'),

  // 市场源生命周期
  updateMarketplace: (payload: { target_id: string; agent: string; action: 'add' | 'pull' | 'delete'; market: Record<string, any> }) =>
    jsonRequest<{ ok: boolean; action: string; agent: string; marketplace: string }>('/capabilities/marketplaces/update', payload, 'POST'),

  // 真实跨端/跨 Agent 动态分发
  dispatchCapability: (payload: {
    capability_type: 'skill' | 'mcp' | 'plugin'
    source_target_id: string
    source_agent: string
    item_id: string
    target_matrix: Array<{ target_id: string; agent: string }>
    item_data?: Record<string, any>
  }) => jsonRequest<{
    ok: boolean
    capability_type: string
    item_id: string
    total_targets: number
    success_count: number
    reports: Array<{ target_id: string; target_name?: string; agent: string; ok: boolean; installed_path?: string; message: string }>
  }>('/capabilities/dispatch', payload, 'POST'),

  startCapabilityDispatchJob: (payload: {
    capability_type: 'skill' | 'mcp' | 'plugin'
    source_target_id: string
    items: Array<{ item_id: string; source_agent: string; label?: string }>
    target_matrix: Array<{ target_id: string; agent: string }>
  }) => jsonRequest<CapabilityDispatchJob>('/capabilities/dispatch/jobs', payload, 'POST'),

  listCapabilityDispatchJobs: () =>
    request<{ jobs: CapabilityDispatchJob[] }>('/capabilities/dispatch/jobs'),

  clearCapabilityDispatchJobs: () =>
    jsonRequest<{ cleared: number; jobs: CapabilityDispatchJob[] }>('/capabilities/dispatch/jobs/clear', {}, 'POST'),

  getAnalyticsQuotas: () => request<{ gatewayType: string; data: MagpieQuota[] }>('/analytics/quotas'),
  getAnalyticsUsage: (params: { range: 'today' | 'all' | '30d' | '7d'; surface: 'all' | 'codex' | 'hermes' | 'grok' | 'antigravity' | 'claude'; source?: 'all' | 'direct' | 'gateway' | 'sessions'; connection_id?: string; since?: number; until?: number }) => {
    const query = new URLSearchParams({ range: params.range, surface: params.surface })
    if (params.source) query.set('source', params.source)
    if (params.connection_id && params.connection_id !== 'all') query.set('connection_id', params.connection_id)
    if (params.since !== undefined) query.set('since', String(params.since))
    if (params.until !== undefined) query.set('until', String(params.until))
    return request<OcxUsageResponse>(`/analytics/usage?${query.toString()}`)
  },
  getModelQuota: (model: string, agentId?: string) => request<OcxModelQuotaResponse>(`/analytics/model-quota?model=${encodeURIComponent(model)}${agentId ? `&agent_id=${encodeURIComponent(agentId)}` : ''}`),
  writeFile: (payload: { path: string; content: string; session_id: string; connection_id?: string | null }) =>
    jsonRequest<{ status: string; path: string }>('/system/write-file', payload),
  openFile: (path: string, action: 'open' | 'reveal' = 'open') =>
    jsonRequest<{ status: string; opened: string }>('/system/open-file', { path, action }),
  searchFiles: (params: { q?: string; sessionId?: string; connectionId?: string; limit?: number }) => {
    const query = new URLSearchParams()
    if (params.q) query.set('q', params.q)
    if (params.sessionId) query.set('session_id', params.sessionId)
    if (params.connectionId) query.set('connection_id', params.connectionId)
    if (params.limit) query.set('limit', String(params.limit))
    return request<{ root: string; items: Array<{ path: string; name: string; size: number }> }>(`/files/search?${query.toString()}`)
  },
  getWorkspaceRootFiles: (sessionId: string, workspace: string, connectionId?: string | null) => {
    const query = new URLSearchParams({ session_id: sessionId, path: workspace, depth: '1' })
    if (connectionId) query.set('connection_id', connectionId)
    return request<{ root: string; items: Array<{ name: string; is_dir: boolean }> }>(`/files/tree?${query.toString()}`)
  },
  checkWorkspaceFiles: (
    workspace: string,
    paths: string[],
    connectionId?: string | null,
    sessionId?: string | null,
    options?: { fresh?: boolean },
  ) =>
    jsonRequest<{
      existing: string[]
      resolved_paths?: Record<string, string>
      mtimes?: Record<string, number>
    }>('/files/exists', {
      workspace,
      paths,
      connection_id: connectionId,
      ...(sessionId ? { session_id: sessionId } : {}),
      ...(options?.fresh ? { fresh: true } : {}),
    }),
  createDirectory: (parentPath: string, name: string, connectionId?: string | null) =>
    jsonRequest<{ ok: boolean; path: string }>('/files/mkdir', { parent_path: parentPath, name, connection_id: connectionId }),
  renameFile: (payload: { path: string; name: string; session_id?: string; connection_id?: string | null }) =>
    jsonRequest<{ ok: boolean; path: string; name: string }>('/files/rename', payload, 'POST'),
  deleteFile: (payload: { path: string; session_id?: string; connection_id?: string | null }) =>
    jsonRequest<{ ok: boolean; path: string }>('/files/delete', payload, 'POST'),
  uploadFile: async (payload: {
    file: File
    parent?: string
    session_id?: string
    connection_id?: string | null
    overwrite?: boolean
  }): Promise<{ ok: boolean; path: string; name: string; size: number }> => {
    const form = new FormData()
    const upload = await materializeUploadBlob(payload.file)
    form.append('file', upload, payload.file.name)
    markFormDataMaterialized(form)
    if (payload.parent) form.append('parent', payload.parent)
    if (payload.session_id) form.append('session_id', payload.session_id)
    if (payload.connection_id) form.append('connection_id', payload.connection_id)
    if (payload.overwrite) form.append('overwrite', 'true')
    const response = await authenticatedApiFetch('/api/v1/files/upload', {
      method: 'POST',
      body: form,
    })
    if (!response.ok) {
      let detail = `上传文件失败 (${response.status})`
      try {
        const parsed = (await response.json()) as { detail?: string }
        if (parsed.detail) detail = parsed.detail
      } catch {}
      throw new ApiError(response.status, detail)
    }
    return (await response.json()) as { ok: boolean; path: string; name: string; size: number }
  },

  // 备份管理
  listBackupTargets: () => request<{ items: BackupTarget[]; default_destination_dir: string }>('/backups/targets'),
  browseBackupPath: (connectionId: string, targetPath?: string) => {
    const query = new URLSearchParams({ connection_id: connectionId })
    if (targetPath) query.set('path', targetPath)
    return request<BackupBrowseResponse>(`/backups/browse?${query.toString()}`)
  },
  listBackupJobs: () => request<{ items: BackupJob[] }>('/backups/jobs'),
  createBackupJob: (payload: BackupJobPayload) => jsonRequest<BackupJob>('/backups/jobs', payload, 'POST'),
  cloneBackupJob: (id: string, payload: BackupJobPayload & { copy_versions: boolean }) =>
    jsonRequest<BackupJob>(`/backups/jobs/${encodeURIComponent(id)}/clone`, payload),
  updateBackupJob: (id: string, payload: BackupJobPayload) => jsonRequest<BackupJob>(`/backups/jobs/${encodeURIComponent(id)}`, payload, 'PUT'),
  deleteBackupJob: (id: string, deleteFiles: boolean) =>
    request<{ deleted: boolean }>(`/backups/jobs/${encodeURIComponent(id)}?delete_files=${deleteFiles ? 'true' : 'false'}`, { method: 'DELETE' }),
  runBackupJob: (id: string, note: string) =>
    jsonRequest<{ version: BackupVersion }>(`/backups/jobs/${encodeURIComponent(id)}/run`, { note }, 'POST'),
  listBackupVersions: (jobId: string) =>
    request<{ items: BackupVersion[] }>(`/backups/jobs/${encodeURIComponent(jobId)}/versions`),
  updateBackupVersionNote: (versionId: string, note: string) =>
    jsonRequest<BackupVersion>(`/backups/versions/${encodeURIComponent(versionId)}`, { note }, 'PATCH'),
  deleteBackupVersion: (versionId: string, deleteFiles: boolean) =>
    request<{ deleted: boolean }>(`/backups/versions/${encodeURIComponent(versionId)}?delete_files=${deleteFiles ? 'true' : 'false'}`, { method: 'DELETE' }),
  openBackupVersionFolder: (versionId: string) =>
    jsonRequest<{ opened: boolean; path: string }>(`/backups/versions/${encodeURIComponent(versionId)}/open`, {}, 'POST'),
  getBackupRestorePlan: (versionId: string) =>
    request<BackupRestorePlan>(`/backups/versions/${encodeURIComponent(versionId)}/restore`),
  restoreBackupVersion: (versionId: string, confirmation: string) =>
    jsonRequest<BackupRestoreResult>(`/backups/versions/${encodeURIComponent(versionId)}/restore`, { confirmation }),

  // 插件配置（数据库持久化）
  getPluginSettings: () => request<PluginSettingsResponse>('/plugins/settings'),
  updatePluginSettings: (payload: {
    enabled?: Record<string, boolean>
    configs?: Record<string, Record<string, unknown>>
    import_only?: boolean
  }) => jsonRequest<PluginSettingsResponse>('/plugins/settings', payload, 'PUT'),

  // 工具链与 Agent 体检 / 辅助安装（本机 / WSL / SSH）
  getToolchainTargets: () => request<{ items: ToolchainTarget[] }>('/toolchain/targets'),
  getToolchainStatus: (environment = 'local') =>
    request<ToolchainReport>(`/toolchain/status?environment=${encodeURIComponent(environment)}`),
  getToolchainAgentEngines: () => request<{ items: ToolchainAgentEngineSpec[] }>('/toolchain/agent-engines'),
  getToolchainNetwork: () => request<ToolchainNetworkSettings>('/toolchain/network'),
  saveToolchainNetwork: (payload: { environment_id?: string; proxy_url: string; mirror: string }) =>
    jsonRequest<ToolchainNetworkSettings>('/toolchain/network', payload, 'PUT'),
  validateToolchainExecutable: (payload: { environment_id: string; tool_id: string; path: string }) =>
    jsonRequest<ToolchainValidateResult>('/toolchain/validate', payload, 'POST'),
  saveToolchainExecutable: (payload: { environment_id: string; tool_id: string; path: string }) =>
    jsonRequest<ToolchainSaveExecutableResult>('/toolchain/executable', payload, 'PUT'),
  startToolchainInstallJob: (payload: {
    environment_id: string
    tool_ids: string[]
    recipe_id?: string
    custom_command?: string
    include_deps?: boolean
    proxy_url?: string
    mirror?: string
    save_network?: boolean
    title?: string
  }) => jsonRequest<ToolchainInstallJob>('/toolchain/install/jobs', payload, 'POST'),
  getToolchainInstallJobs: () => request<{ items: ToolchainInstallJob[] }>('/toolchain/install/jobs'),
  getToolchainInstallJob: (id: string) =>
    request<ToolchainInstallJob>(`/toolchain/install/jobs/${encodeURIComponent(id)}`),
  cancelToolchainInstallJob: (id: string) =>
    jsonRequest<ToolchainInstallJob>(`/toolchain/install/jobs/${encodeURIComponent(id)}/cancel`, {}, 'POST'),
  configureOnboarding: (payload: OnboardingConfigureRequest) =>
    jsonRequest<OnboardingConfigureResult>('/toolchain/onboarding/configure', payload, 'POST'),
  startToolchainOAuth: (payload: ToolchainOAuthStartRequest) =>
    jsonRequest<ToolchainOAuthSession>('/toolchain/oauth/start', payload, 'POST'),
  getToolchainOAuthStatus: (id: string) =>
    request<ToolchainOAuthSession>(`/toolchain/oauth/status?id=${encodeURIComponent(id)}`),
  cancelToolchainOAuth: (id: string) =>
    jsonRequest<ToolchainOAuthSession>('/toolchain/oauth/cancel', { id }, 'POST'),

  // 侧边栏外链集成（数据库持久化）
  listIntegrations: () => request<{ items: IntegrationItem[] }>('/integrations'),
  createIntegration: (payload: IntegrationPayload) => jsonRequest<IntegrationItem>('/integrations', payload, 'POST'),
  updateIntegration: (id: string, payload: Partial<IntegrationPayload>) =>
    jsonRequest<IntegrationItem>(`/integrations/${encodeURIComponent(id)}`, payload, 'PUT'),
  deleteIntegration: (id: string) =>
    request<{ deleted: boolean; id: string }>(`/integrations/${encodeURIComponent(id)}`, { method: 'DELETE' }),
  reorderIntegrations: (ids: string[]) =>
    jsonRequest<{ items: IntegrationItem[] }>('/integrations/reorder', { ids }, 'POST'),
  fetchIntegrationMeta: (url: string) =>
    jsonRequest<IntegrationMetaResponse>('/integrations/fetch-meta', { url }, 'POST'),

  // 按轮次代码检查点（Turn Checkpoints）
  listCheckpoints: (sessionId: string, agentId?: string) =>
    request<{ items: SessionCheckpoint[] }>(
      `${sessionPath(sessionId)}/checkpoints${agentId ? `?agent_id=${encodeURIComponent(agentId)}` : ''}`,
    ),
  createCheckpoint: (
    sessionId: string,
    payload: { agent_id: string; label?: string; kind?: string; command_id?: string },
  ) =>
    jsonRequest<{ checkpoint: SessionCheckpoint; created: boolean }>(
      `${sessionPath(sessionId)}/checkpoints`,
      payload,
    ),
  diffCheckpoints: (
    sessionId: string,
    params: { agent_id?: string; from: string; to?: string; path?: string },
  ) => {
    const query = new URLSearchParams({ from: params.from })
    if (params.agent_id) query.set('agent_id', params.agent_id)
    if (params.to) query.set('to', params.to)
    if (params.path) query.set('path', params.path)
    return request<CheckpointDiffResponse>(`${sessionPath(sessionId)}/checkpoints/diff?${query.toString()}`)
  },
  restoreCheckpoint: (sessionId: string, checkpointId: string, agentId?: string, path?: string) =>
    jsonRequest<CheckpointRestoreResponse>(
      `${sessionPath(sessionId)}/checkpoints/${encodeURIComponent(checkpointId)}/restore`,
      {
        ...(agentId ? { agent_id: agentId } : {}),
        ...(path ? { path } : {}),
      },
    ),
  deleteCheckpoint: (sessionId: string, checkpointId: string, agentId?: string) =>
    request<{ ok: boolean }>(
      `${sessionPath(sessionId)}/checkpoints/${encodeURIComponent(checkpointId)}${agentId ? `?agent_id=${encodeURIComponent(agentId)}` : ''}`,
      { method: 'DELETE' },
    ),

  // 跨会话历史消息全文检索
  searchMessages: (query: string, limit = 20) => {
    const params = new URLSearchParams({ q: query, limit: String(limit) })
    return request<{ query: string; items: MessageSearchHit[] }>(`/sessions/search?${params.toString()}`)
  },

  // DBX 项目关联数据库与对话内原地执行 SQL
  listDbxConnections: () =>
    request<{ connections: DbxConnectionSummary[] }>('/plugins/dbx-exec/connections'),
  listDbxDatabases: (connectionId: string) =>
    request<{ databases: string[] }>(`/plugins/dbx-exec/databases?connection_id=${encodeURIComponent(connectionId)}`),
  listDbxSchemas: (connectionId: string, database?: string) => {
    const q = new URLSearchParams({ connection_id: connectionId })
    if (database) q.set('database', database)
    return request<{ schemas: string[] }>(`/plugins/dbx-exec/schemas?${q.toString()}`)
  },
  getProjectDatabaseBindings: () =>
    request<{ bindings: ProjectDatabaseBinding[] }>('/plugins/dbx-exec/bindings'),
  saveProjectDatabaseBinding: (binding: ProjectDatabaseBinding) =>
    jsonRequest<{ binding: ProjectDatabaseBinding; bindings: ProjectDatabaseBinding[] }>(
      '/plugins/dbx-exec/bindings',
      binding,
      'PUT',
    ),
  deleteProjectDatabaseBinding: (projectKey: string) =>
    request<{ deleted: boolean; bindings: ProjectDatabaseBinding[] }>(
      `/plugins/dbx-exec/bindings?project_key=${encodeURIComponent(projectKey)}`,
      { method: 'DELETE' },
    ),
  executeDbxSql: (payload: DbxExecuteRequest, signal?: AbortSignal) =>
    request<DbxExecuteResult>('/plugins/dbx-exec/query', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify(payload),
      signal,
    }),
  cancelDbxSql: (queryId: string) =>
    jsonRequest<{ ok: boolean; query_id: string }>('/plugins/dbx-exec/cancel', { query_id: queryId }),

  // 办公文档预览（Word / Excel / CSV）
  previewDocx: (params: { path: string; sessionId?: string; connectionId?: string | null }) => {
    const q = new URLSearchParams({ path: params.path })
    if (params.sessionId) q.set('session_id', params.sessionId)
    if (params.connectionId) q.set('connection_id', params.connectionId)
    return request<DocxPreviewResponse>(`/office/preview/docx?${q.toString()}`)
  },
  previewSheet: (params: {
    path: string
    sessionId?: string
    connectionId?: string | null
    maxRows?: number
    maxCols?: number
  }) => {
    const q = new URLSearchParams({ path: params.path })
    if (params.sessionId) q.set('session_id', params.sessionId)
    if (params.connectionId) q.set('connection_id', params.connectionId)
    if (params.maxRows) q.set('max_rows', String(params.maxRows))
    if (params.maxCols) q.set('max_cols', String(params.maxCols))
    return request<SheetPreviewResponse>(`/office/preview/sheet?${q.toString()}`)
  },
  previewPptx: (params: { path: string; sessionId?: string; connectionId?: string | null }) => {
    const q = new URLSearchParams({ path: params.path })
    if (params.sessionId) q.set('session_id', params.sessionId)
    if (params.connectionId) q.set('connection_id', params.connectionId)
    return request<PptxPreviewResponse>(`/office/preview/pptx?${q.toString()}`)
  },
  refineOfficeSelection: (payload: OfficeRefineRequest) =>
    jsonRequest<OfficeRefineResponse>('/office/refine', payload, 'POST'),
  saveOfficeExport: (payload: OfficeExportSaveRequest) =>
    jsonRequest<OfficeExportSaveResponse>('/office/export/save', payload, 'POST'),
  getOfficeProfile: () =>
    request<OfficePersonaProfile>('/office/profile'),
  saveOfficeProfile: (payload: OfficePersonaProfile) =>
    jsonRequest<OfficePersonaProfile>('/office/profile', payload, 'PUT'),
  listRecentOfficeDocs: (params?: { workspace?: string; limit?: number }) => {
    const q = new URLSearchParams()
    if (params?.workspace) q.set('workspace', params.workspace)
    if (params?.limit) q.set('limit', String(params.limit))
    const suffix = q.toString() ? `?${q.toString()}` : ''
    return request<{ items: RecentOfficeDoc[] }>(`/office/recent-docs${suffix}`)
  },
  extractOfficeSources: (payload: OfficeSourcesExtractRequest) =>
    jsonRequest<OfficeSourcesExtractResponse>('/office/sources/extract', payload, 'POST'),
  synthesizeOfficeSources: (payload: OfficeSourcesSynthesizeRequest) =>
    jsonRequest<OfficeSourcesSynthesizeResponse>('/office/sources/synthesize', payload, 'POST'),

  // 个人办公待办（统一待办中心）
  listTodos: () =>
    request<{ items: OfficeTodoItem[]; open_count: number }>('/todos'),
  createTodo: (payload: OfficeTodoCreateRequest) =>
    jsonRequest<OfficeTodoItem>('/todos', payload, 'POST'),
  patchTodo: (id: string, payload: OfficeTodoPatchRequest) =>
    jsonRequest<OfficeTodoItem>(`/todos/${encodeURIComponent(id)}`, payload, 'PATCH'),
  deleteTodo: (id: string) =>
    request<{ ok: boolean; id: string }>(`/todos/${encodeURIComponent(id)}`, { method: 'DELETE' }),

  // 音频转写（会议录音 / 音频文件上传）
  transcribeAudioFile: async (file: File | Blob, fileName?: string): Promise<{ text: string }> => {
    const resolvedName = fileName || (file instanceof File ? file.name : 'recording.webm')
    const ext = resolvedName.toLowerCase().split('.').pop() || ''
    const extMimeMap: Record<string, string> = {
      mp3: 'audio/mpeg',
      m4a: 'audio/mp4',
      mp4: 'audio/mp4',
      wav: 'audio/wav',
      webm: 'audio/webm',
      ogg: 'audio/ogg',
      flac: 'audio/flac',
      aac: 'audio/aac',
    }
    const rawType = (file.type || '').split(';')[0].trim().toLowerCase()
    const normalizedType = extMimeMap[ext] || (rawType === 'audio/mp3' ? 'audio/mpeg' : rawType) || 'audio/webm'
    const normalizedBlob = await materializeUploadBlob(file, normalizedType)
    const form = new FormData()
    form.append('file', normalizedBlob, resolvedName)
    markFormDataMaterialized(form)
    const response = await authenticatedApiFetch('/api/v1/audio/transcriptions', {
      method: 'POST',
      body: form,
    })
    if (!response.ok) {
      let detail = `音频转写失败 (${response.status})`
      try {
        const parsed = (await response.json()) as { detail?: string }
        if (parsed.detail) detail = parsed.detail
      } catch {}
      throw new ApiError(response.status, detail)
    }
    return (await response.json()) as { text: string }
  },

  // 会议纪要与行动项闭环
  listMeetings: () =>
    request<{ items: MeetingRecord[] }>('/meetings'),
  saveMeeting: (record: Partial<MeetingRecord> & { title: string }) =>
    jsonRequest<MeetingRecord>('/meetings', record, 'POST'),
  deleteMeeting: (id: string) =>
    request<{ ok: boolean; id: string }>(`/meetings?id=${encodeURIComponent(id)}`, { method: 'DELETE' }),
  summarizeMeeting: (payload: MeetingSummarizeRequest) =>
    jsonRequest<MeetingSummarizeResponse>('/meetings/summarize', payload, 'POST'),
  listMeetingActionItems: (status?: 'open' | 'done' | 'all') => {
    const suffix = status && status !== 'all' ? `?status=${encodeURIComponent(status)}` : ''
    return request<{ items: MeetingActionItem[]; open_count: number }>(`/meetings/action-items${suffix}`)
  },
  patchMeetingActionItem: (payload: MeetingActionItemPatchRequest) =>
    jsonRequest<MeetingActionItem>('/meetings/action-items', payload, 'PATCH'),
  getMeetingSettings: () =>
    request<MeetingSettings>('/meetings/settings'),
  saveMeetingSettings: (payload: Partial<MeetingSettings>) =>
    jsonRequest<MeetingSettings>('/meetings/settings', payload, 'PUT'),
  testMeetingSettings: (payload?: Partial<MeetingSettings>) =>
    jsonRequest<MeetingSettingsTestResponse>('/meetings/settings/test', payload || {}, 'POST'),

  // 智能工作复盘 / 周报工作台
  collectDigest: (payload: DigestCollectRequest) =>
    jsonRequest<DigestBundle>('/digest/collect', payload, 'POST'),
  generateDigest: (payload: DigestGenerateRequest) =>
    jsonRequest<DigestGenerateResponse>('/digest/generate', payload, 'POST'),
  listDigestHistory: () =>
    request<{ items: DigestHistoryRecord[] }>('/digest/history'),
  saveDigestHistory: (record: Partial<DigestHistoryRecord> & { title: string; markdown: string }) =>
    jsonRequest<DigestHistoryRecord>('/digest/history', record, 'POST'),
  deleteDigestHistory: (id: string) =>
    request<{ ok: boolean; id: string }>(`/digest/history?id=${encodeURIComponent(id)}`, { method: 'DELETE' }),
  listDigestTemplates: () =>
    request<{ items: DigestTemplate[] }>('/digest/templates'),
  saveDigestTemplate: (template: Partial<DigestTemplate> & { name: string; system_prompt: string }) =>
    jsonRequest<DigestTemplate>('/digest/templates', template, 'PUT'),
  deleteDigestTemplate: (id: string) =>
    request<{ ok: boolean; id: string }>(`/digest/templates?id=${encodeURIComponent(id)}`, { method: 'DELETE' }),

  // Bot（1 Bot = 1 工作区 + AGENTS.md + Skills）
  listBots: () =>
    request<{ items: BotSummary[] }>('/bots'),
  getBot: (id: string) =>
    request<{ bot: BotSummary }>(`/bots/${encodeURIComponent(id)}`),
  createBot: (payload: CreateBotRequest) =>
    jsonRequest<{ bot: BotSummary; warnings?: string[] }>('/bots', payload, 'POST'),
  updateBot: (id: string, payload: UpdateBotRequest) =>
    jsonRequest<{ bot: BotSummary }>(`/bots/${encodeURIComponent(id)}`, payload, 'PATCH'),
  deleteBot: (id: string) =>
    request<{ ok: boolean; deleted: string; message?: string }>(`/bots/${encodeURIComponent(id)}`, { method: 'DELETE' }),
  getBotDocs: (id: string) =>
    request<BotDocsResponse>(`/bots/${encodeURIComponent(id)}/docs`),
  saveBotAgentsMd: (id: string, content: string) =>
    jsonRequest<{ ok: boolean; path: string; content: string }>(`/bots/${encodeURIComponent(id)}/agents-md`, { content }, 'PUT'),
  saveBotSkill: (id: string, skillSlug: string, content: string) =>
    jsonRequest<{ ok: boolean; skill: BotSkillDoc }>(`/bots/${encodeURIComponent(id)}/skills/${encodeURIComponent(skillSlug)}`, { content }, 'PUT'),
  optimizeBotConfig: (payload: OptimizeBotRequest) =>
    jsonRequest<OptimizeBotResponse>('/bots/optimize', payload, 'POST'),
  distillSessionToBot: (payload: DistillBotRequest) =>
    jsonRequest<DistillBotResponse>('/bots/distill', payload, 'POST'),
  invokeBot: (id: string, payload: InvokeBotRequest) =>
    jsonRequest<InvokeBotResponse>(`/bots/${encodeURIComponent(id)}/invoke`, payload, 'POST'),
  uploadBotInboxFiles: async (id: string, files: File[]) => {
    const form = new FormData()
    for (const file of files) {
      const upload = await materializeUploadBlob(file)
      form.append('files', upload, file.name)
    }
    markFormDataMaterialized(form)
    const response = await authenticatedApiFetch(`/api/v1/bots/${encodeURIComponent(id)}/upload`, {
      method: 'POST',
      body: form,
    })
    if (!response.ok) {
      let detail = `上传素材失败 (${response.status})`
      try {
        const parsed = (await response.json()) as { detail?: string }
        if (parsed.detail) detail = parsed.detail
      } catch {}
      throw new ApiError(response.status, detail)
    }
    return (await response.json()) as { ok: boolean; files: UploadedBotInboxFile[] }
  },
  getTailcatStatus: () =>
    request<{ tailcat: TailcatStatus; shares: BotShareView[] }>('/bots/tailcat/status'),
  installTailcat: () =>
    jsonRequest<{ ok: boolean; tailcat: TailcatStatus }>('/bots/tailcat/install', {}, 'POST'),
  listBotShares: () =>
    request<{ items: BotShareView[] }>('/bots/shares'),
  getBotShares: (id: string) =>
    request<{ shares: BotShareView[]; share: BotShareView | null; tailcat: TailcatStatus }>(`/bots/${encodeURIComponent(id)}/shares`),
  getBotShare: (id: string) =>
    request<{ shares: BotShareView[]; share: BotShareView | null; tailcat: TailcatStatus }>(`/bots/${encodeURIComponent(id)}/shares`),
  startBotShare: (id: string, payload: StartBotShareRequest) =>
    jsonRequest<{ ok: boolean; share: BotShareView; shares?: BotShareView[] }>(`/bots/${encodeURIComponent(id)}/shares`, payload, 'POST'),
  stopBotShareItem: (id: string, shareId: string) =>
    request<{ ok: boolean; stopped: boolean; share_id: string }>(`/bots/${encodeURIComponent(id)}/shares/${encodeURIComponent(shareId)}`, { method: 'DELETE' }),

  // 密钥管理（加密保险库 + 零明文代理网关 + 插件扩展 Provider）
  listSecrets: () =>
    request<{ items: SecretView[]; providers?: SecretProviderSpec[] }>('/secrets'),
  getSecret: (id: string) =>
    request<SecretView>(`/secrets/${encodeURIComponent(id)}`),
  createSecret: (payload: CreateSecretRequest) =>
    jsonRequest<SecretView>('/secrets', payload, 'POST'),
  updateSecret: (id: string, payload: UpdateSecretRequest) =>
    jsonRequest<SecretView>(`/secrets/${encodeURIComponent(id)}`, payload, 'PATCH'),
  deleteSecret: (id: string) =>
    request<{ ok: boolean; deleted: SecretView }>(`/secrets/${encodeURIComponent(id)}`, { method: 'DELETE' }),
  testSecret: (id: string) =>
    jsonRequest<SecretTestResult>(`/secrets/${encodeURIComponent(id)}/test`, {}, 'POST'),
  listSecretAudit: (params?: { limit?: number; secret_id?: string }) => {
    const q = new URLSearchParams()
    if (params?.limit) q.set('limit', String(params.limit))
    if (params?.secret_id) q.set('secret_id', params.secret_id)
    const suffix = q.toString() ? `?${q.toString()}` : ''
    return request<{ items: SecretAuditRecord[] }>(`/secrets/audit${suffix}`)
  },
  stopBotShare: (id: string) =>
    request<{ ok: boolean; stopped: boolean; stopped_count?: number }>(`/bots/${encodeURIComponent(id)}/shares`, { method: 'DELETE' }),
}

export interface PluginSettingsResponse {
  enabled: Record<string, boolean>
  configs: Record<string, Record<string, unknown>>
}

export interface ToolchainTarget {
  id: string
  kind: 'local' | 'wsl' | 'ssh'
  name: string
  connection_id?: string
  distro?: string
  state?: string
}

export interface ToolchainRecipe {
  id: string
  label: string
  mode: 'background' | 'interactive'
  command: string
  shell?: string
  requires_sudo?: boolean
  note?: string
}

export interface ToolchainItemStatus {
  id: string
  kind: 'tool' | 'agent'
  group?: 'core' | 'extra'
  plugin_id?: string
  name: string
  description: string
  installed: boolean
  in_path?: boolean
  path_hint?: string
  readiness?: 'missing' | 'broken' | 'needs_setup' | 'ready'
  readiness_detail?: string
  auth_configured?: boolean
  version?: string
  executable?: string
  custom_executable?: string
  configured_executable?: string
  registered_in_daemon?: boolean
  requires_daemon_restart?: boolean
  dependencies?: string[]
  missing_dependencies?: string[]
  auth_command?: string
  auth_hint?: string
  docs_url?: string
  recipes: ToolchainRecipe[]
  detail?: string
}

export interface ToolchainNetworkProfile {
  proxy_url: string
  mirror: string
}

export interface ToolchainNetworkSettings {
  default: ToolchainNetworkProfile
  by_environment?: Record<string, ToolchainNetworkProfile>
}

export interface ToolchainAgentEngineSpec {
  kind: string
  plugin_id: string
  name: string
  short_label: string
  description: string
  aliases?: string[]
  binaries: string[]
  dependencies?: string[]
  auth_command?: string
  auth_hint?: string
  docs_url?: string
  related_plugins?: string[]
  capabilities: {
    supports_ssh: boolean
    supports_rtk: boolean
    supports_session_cli: boolean
    supports_accounts_pool: boolean
  }
}

export interface ToolchainReport {
  environment_id: string
  target_kind: 'local' | 'wsl' | 'ssh'
  target_name: string
  os: string
  arch?: string
  checked_at: string
  items: ToolchainItemStatus[]
}

export interface ToolchainValidateResult {
  valid: boolean
  resolved_path?: string
  version?: string
  output?: string
  error?: string
}

export interface ToolchainSaveExecutableResult {
  saved: boolean
  requires_daemon_restart: boolean
  message: string
  item: ToolchainItemStatus
}

export interface ToolchainInstallJob {
  id: string
  title: string
  environment_id: string
  tool_ids: string[]
  status: 'running' | 'completed' | 'failed' | 'cancelled'
  detail: string
  log: string
  created_at: string
  current: number
  total: number
  target: string
  report?: ToolchainReport
}

export type IntegrationIconType = 'auto' | 'builtin' | 'image' | 'emoji'
export type IntegrationOpenMode = 'embed' | 'external'

export interface IntegrationItem {
  id: string
  name: string
  url: string
  icon_type: IntegrationIconType
  icon_value: string
  auto_icon_value?: string
  open_mode: IntegrationOpenMode
  visible: boolean
  order: number
  created_at: string
  updated_at: string
}

export interface IntegrationPayload {
  name?: string
  url: string
  icon_type?: IntegrationIconType
  icon_value?: string
  auto_icon_value?: string
  open_mode?: IntegrationOpenMode
  visible?: boolean
}

export interface IntegrationMetaResponse {
  title: string
  icon_data_url: string
  icon_source_url: string
  warning?: string
}

export interface BackupRestorePlan {
  version_id: string
  connection_id: string
  target_path: string
  source_kind: 'directory' | 'file'
  post_restore_command: string
  post_restore_restart_agent?: BackupRestoreAgentTarget
  restore_agent_environment_name?: string
  hook_shell: string
  confirmation: string
}

export interface BackupRestoreAgentTarget {
  environment_id: string
  kind: AgentKind
}

export interface BackupRestoreResult {
  file_count: number
  hook_status: 'skipped' | 'success' | 'failed'
  hook_error?: string
}

export interface BackupTarget {
  id: string
  kind: 'local' | 'ssh' | 'wsl'
  name: string
  state: string
  detail?: string
  workspace?: string
  connection_id: string
}

export interface BackupVersion {
  id: string
  job_id: string
  version_number: number
  version_label: string
  trigger_kind: 'manual' | 'scheduled' | string
  note: string
  status: 'running' | 'success' | 'failed' | string
  error_detail: string | null
  local_path: string
  source_kind: 'file' | 'directory' | 'unknown' | string
  file_count: number
  total_bytes: number
  manifest_sha256: string | null
  created_at: string
  finished_at: string | null
  exists_on_disk: boolean
}

export interface BackupJob {
  id: string
  name: string
  connection_id: string
  source_path: string
  destination_dir: string
  post_restore_command: string
  post_restore_restart_agent?: BackupRestoreAgentTarget
  schedule_enabled: boolean
  schedule_mode: 'manual' | 'interval' | 'daily' | 'weekly' | string
  interval_minutes: number
  daily_time: string
  weekday: number
  retention_count: number
  last_run_at: string | null
  last_status: 'running' | 'success' | 'failed' | null | string
  last_error: string | null
  next_run_at: string | null
  created_at: string
  updated_at: string
  target_name: string
  target_kind: 'local' | 'ssh' | 'wsl' | string
  target_state: string
  version_count: number
  latest_version: BackupVersion | null
  is_running: boolean
}

export interface BackupJobPayload {
  name: string
  connection_id: string
  source_path: string
  destination_dir: string
  post_restore_command?: string
  post_restore_restart_agent?: BackupRestoreAgentTarget | null
  schedule_enabled: boolean
  schedule_mode: 'manual' | 'interval' | 'daily' | 'weekly' | string
  interval_minutes: number
  daily_time: string
  weekday: number
  retention_count: number
}

export interface BackupBrowseEntry {
  name: string
  path: string
  is_dir: boolean
  size: number
}

export interface BackupBrowseResponse {
  connection_id: string
  root: string
  parent: string | null
  drives: string[]
  items: BackupBrowseEntry[]
}

export interface SessionCheckpointFile {
  path: string
  status: string
  insertions: number
  deletions: number
}

export interface SessionCheckpoint {
  id: string
  agent_id: string
  session_id: string
  turn_number: number
  kind: 'auto_before' | 'auto_after' | 'manual' | 'pre_restore' | string
  command_id?: string
  label: string
  workspace: string
  repo_root: string
  branch: string
  head_sha: string
  tree_sha: string
  commit_sha: string
  ref_name: string
  prev_tree_sha?: string
  files_changed: number
  insertions: number
  deletions: number
  files: SessionCheckpointFile[]
  created_at: string
}

export interface CheckpointDiffResponse {
  from_tree: string
  to_tree: string
  files_changed: number
  insertions: number
  deletions: number
  files: SessionCheckpointFile[]
  diff: string
  truncated?: boolean
}

export interface CheckpointRestoreResponse {
  ok: boolean
  restored: SessionCheckpoint
  restored_path?: string
  removed_files: number
  backup: SessionCheckpoint | null
}

export interface MessageSearchHit {
  id: string
  agent_id: string
  session_id: string
  role: string
  snippet: string
  created_at: string
  session_title: string
  project_name?: string
  workspace?: string
  agent_kind?: string
  agent_name?: string
}

export interface DbxConnectionSummary {
  id: string
  name: string
  db_type: string
  host?: string
  port?: number
  database?: string
  schema?: string
  environment?: string
  is_prod: boolean
  production_databases?: string[]
  connected?: boolean
}

export interface ProjectDatabaseTarget {
  id: string
  connection_id: string
  connection_name: string
  db_type?: string
  database: string
  schema?: string
  label?: string
  is_prod: boolean
  is_default: boolean
}

export interface ProjectDatabaseBinding {
  project_key: string
  workspace_key?: string
  project_label?: string
  targets: ProjectDatabaseTarget[]
  updated_at?: string
}

export interface DbxSqlClassification {
  risk_level: 'read_only' | 'write' | 'destructive'
  statement_count: number
  primary_verb: string
  warnings?: string[]
  read_only_allowed: boolean
}

export interface DbxColumnMeta {
  name: string
  data_type?: string
}

export interface DbxStatementResult {
  index: number
  sql?: string
  columns?: DbxColumnMeta[]
  rows?: unknown[][]
  row_count: number
  affected_rows?: number | null
  elapsed_ms: number
  truncated?: boolean
  message?: string
  error?: string
}

export interface DbxExecuteRequest {
  connection_id: string
  database?: string
  schema?: string
  sql: string
  source_kind?: 'snippet' | 'file'
  source_name?: string
  project_key?: string
  workspace_key?: string
  session_id?: string
  confirmed?: boolean
  max_rows?: number
  timeout_secs?: number
  query_id?: string
}

export interface DbxExecuteResult {
  ok: boolean
  query_id?: string
  connection_id: string
  connection_name?: string
  database?: string
  schema?: string
  is_prod: boolean
  classification: DbxSqlClassification
  results: DbxStatementResult[]
  total_elapsed_ms: number
  truncated?: boolean
  error?: string
}

export interface DocxOutlineItem {
  id: string
  level: number
  text: string
}

export interface DocxRun {
  text: string
  bold?: boolean
  italic?: boolean
  underline?: boolean
  strike?: boolean
  code?: boolean
  color?: string
  href?: string
}

export interface DocxTableCell {
  runs: DocxRun[]
  text: string
  colspan?: number
  rowspan?: number
  is_header?: boolean
}

export interface DocxTableRow {
  cells: DocxTableCell[]
  is_header?: boolean
}

export interface DocxBlock {
  id: string
  kind: 'heading' | 'paragraph' | 'list_item' | 'table' | 'image' | 'hr'
  level?: number
  ordered?: boolean
  align?: string
  runs?: DocxRun[]
  rows?: DocxTableRow[]
  image_data_uri?: string
  image_alt?: string
}

export interface DocxStats {
  words: number
  paragraphs: number
  tables: number
  images: number
  headings: number
}

export interface DocxPreviewResponse {
  path: string
  name: string
  title: string
  outline: DocxOutlineItem[]
  blocks: DocxBlock[]
  plain_paragraphs: string[]
  stats: DocxStats
}

export interface SheetTabPreview {
  name: string
  columns: string[]
  rows: unknown[][]
  total_rows: number
  total_cols: number
  truncated: boolean
}

export interface SheetPreviewResponse {
  path: string
  name: string
  format: 'xlsx' | 'csv' | 'tsv' | string
  encoding: string
  sheets: SheetTabPreview[]
}

export interface PptxParagraph {
  text: string
  level?: number
  bold?: boolean
}

export interface PptxTable {
  rows: string[][]
}

export interface PptxSlidePreview {
  index: number
  title: string
  paragraphs: PptxParagraph[]
  tables?: PptxTable[]
  images?: string[]
  notes?: string
}

export interface PptxStats {
  slide_count: number
  words: number
  tables: number
  images: number
}

export interface PptxPreviewResponse {
  path: string
  name: string
  title: string
  slide_count: number
  slides: PptxSlidePreview[]
  stats: PptxStats
}

export interface OfficeRefineRequest {
  document_title?: string
  selected_text: string
  context_before?: string
  context_after?: string
  instruction: string
  mode?: 'llm' | 'prompt_only'
  provider_id?: string
  model?: string
}

export interface OfficeRefineResponse {
  ok: boolean
  mode: 'llm' | 'prompt_only' | string
  llm_configured: boolean
  model?: string
  rewritten_text: string
  assembled_prompt: string
  message?: string
}

export interface OfficeExportSaveRequest {
  format: 'md' | 'docx' | 'pptx' | 'xlsx'
  workspace?: string
  session_id?: string
  connection_id?: string | null
  sub_dir?: string
  file_name?: string
  title?: string
  subtitle?: string
  markdown?: string
  diagrams?: Array<{ index: number; png_base64: string; width: number; height: number }>
  sheets?: Array<{ name: string; columns: string[]; rows: unknown[][] }>
  overwrite?: boolean
}

export interface OfficeExportSaveResponse {
  ok: boolean
  path: string
  name: string
  size: number
}

export type OfficeWritingStyle = 'concise_exec' | 'formal_doc' | 'friendly_sync' | 'client_facing'

export interface OfficePersonaProfile {
  display_name: string
  role: string
  department: string
  default_audience: string
  writing_style: OfficeWritingStyle | string
  tone_rules: string
  glossary: string
  avoid_words: string
  auto_inject_chat: boolean
}

export interface RecentOfficeDoc {
  path: string
  name: string
  ext: string
  size: number
  mod_time: string
  workspace: string
  project_key?: string
  project_name?: string
}

export interface OfficeSourcesExtractRequest {
  paths: string[]
  session_id?: string
  connection_id?: string | null
  max_chars_per_doc?: number
}

export interface OfficeExtractedSource {
  index: number
  path: string
  name: string
  kind: 'docx' | 'sheet' | 'pptx' | 'markdown' | 'text' | 'pdf' | 'unsupported' | string
  excerpt: string
  char_count: number
  truncated: boolean
  error?: string
}

export interface OfficeSourcesExtractResponse {
  ok: boolean
  sources: OfficeExtractedSource[]
  assembled_context: string
}

export interface OfficeSourcesSynthesizeRequest {
  paths?: string[]
  action: 'summary' | 'compare' | 'table' | 'ppt_outline' | 'review' | 'draft' | 'custom' | string
  title?: string
  instruction?: string
  session_id?: string
  connection_id?: string | null
  provider_id?: string
  model?: string
  mode?: 'llm' | 'prompt_only'
}

export interface OfficeSourcesSynthesizeResponse {
  ok: boolean
  mode: 'llm' | 'prompt_only' | string
  llm_configured: boolean
  model?: string
  title: string
  markdown: string
  assembled_prompt: string
  sources: OfficeExtractedSource[]
  message?: string
}

export interface OfficeTodoItem {
  id: string
  text: string
  status: 'open' | 'done' | string
  priority: 'high' | 'medium' | 'low' | string
  due_date?: string
  owner?: string
  project_key?: string
  note?: string
  created_at?: string
  updated_at?: string
}

export interface OfficeTodoCreateRequest {
  text: string
  priority?: 'high' | 'medium' | 'low'
  due_date?: string
  owner?: string
  project_key?: string
  note?: string
}

export interface OfficeTodoPatchRequest {
  text?: string
  status?: 'open' | 'done'
  priority?: 'high' | 'medium' | 'low'
  due_date?: string
  owner?: string
  project_key?: string
  note?: string
}

export interface MeetingActionItem {
  id: string
  meeting_id: string
  meeting_title: string
  text: string
  owner?: string
  due_date?: string
  priority?: 'high' | 'medium' | 'low' | string
  status: 'open' | 'done' | string
  created_at?: string
  updated_at?: string
}

export interface MeetingTranscriptSegment {
  id: string
  timestamp: string
  seconds: number
  speaker?: string
  text: string
  kind?: 'speech' | 'note' | string
  bookmarked?: boolean
}

export interface MeetingTopic {
  timestamp?: string
  title: string
  detail: string
}

export interface MeetingRecord {
  id: string
  title: string
  meeting_date: string
  duration_seconds?: number
  project_key?: string
  workspace?: string
  participants?: string[]
  transcript?: string
  segments?: MeetingTranscriptSegment[]
  minutes_markdown: string
  summary?: string
  topics?: MeetingTopic[]
  decisions?: string[]
  risks?: string[]
  action_items: MeetingActionItem[]
  model?: string
  created_at?: string
  updated_at?: string
}

export type AiProviderProtocol = 'openai' | 'gemini' | 'agent'
export type AiProviderVendor = '' | 'magpie' | 'opencodex'

export interface AiProvider {
  id: string
  name: string
  protocol: AiProviderProtocol
  vendor?: AiProviderVendor | string
  base_url: string
  api_key_set: boolean
  masked_key?: string
  agent_id?: string
  agent_kind?: string
  models: string[]
  enabled: boolean
  management_url?: string
  management_key_set?: boolean
  masked_management_key?: string
  statistics_url?: string
  target_overrides?: Record<string, string>
}

export interface AiProvidersConfig {
  providers: AiProvider[]
  default_provider_id: string
  default_model: string
  default_reasoning: 'none' | 'low' | 'medium' | 'high' | string
  effective_configured: boolean
  effective_model?: string
  effective_provider_name?: string
}

export interface AiProviderPatch {
  id?: string
  name: string
  protocol: AiProviderProtocol
  vendor?: AiProviderVendor | string
  base_url?: string
  api_key?: string | null
  clear_api_key?: boolean
  agent_id?: string
  agent_kind?: string
  models?: string[]
  enabled?: boolean
  management_url?: string
  management_key?: string | null
  clear_management_key?: boolean
  statistics_url?: string
  target_overrides?: Record<string, string>
  set_as_default?: boolean
  default_model?: string
}

export interface OnboardingConfigureRequest {
  environment_id?: string
  agent_kind: string
  agent_id?: string
  api_key?: string
  base_url?: string
  provider_name?: string
  protocol?: AiProviderProtocol
  model?: string
  skip_key?: boolean
  inject_capabilities?: boolean
  sync_universal_llm?: boolean
  workspace?: string
}

export interface OnboardingConfigureResult {
  ok: boolean
  environment_id: string
  agent_id: string
  agent_kind: string
  workspace: string
  credentials_written: boolean
  universal_llm_mode?: 'api_key' | 'agent' | ''
  cli_ready: boolean
  injected_skills: string[]
  warnings?: string[]
  requires_daemon_restart: boolean
}

export type ToolchainOAuthStatus = 'starting' | 'waiting_user' | 'succeeded' | 'failed' | 'cancelled'

export interface ToolchainOAuthStartRequest {
  environment_id?: string
  agent_kind: string
  mode?: 'browser' | 'device'
  open_browser?: boolean
}

export interface ToolchainOAuthSession {
  id: string
  environment_id: string
  agent_kind: string
  mode: 'browser' | 'device' | string
  status: ToolchainOAuthStatus
  detail?: string
  auth_url?: string
  device_code?: string
  browser_opened?: boolean
  output?: string
  error?: string
  created_at?: string
  updated_at?: string
  completed_at?: string
  auth_configured?: boolean
  agent_status?: ToolchainItemStatus
}

export interface AiProviderModelsResponse {
  ok: boolean
  models: string[]
  count: number
}

export interface AiProviderTestResponse {
  ok: boolean
  model?: string
  reply?: string
  latency_ms?: number
}

export interface MeetingSettings {
  model_source: 'global' | 'provider' | 'custom' | string
  provider_id?: string
  provider_name?: string
  base_url: string
  api_key?: string
  api_key_clear?: boolean
  api_key_set: boolean
  api_key_preview?: string
  model: string
  reasoning?: string
  auto_summarize: boolean
  auto_summarize_interval_sec: number
  summary_style: 'concise' | 'detailed' | 'technical' | string
  effective_model?: string
  effective_provider_name?: string
  effective_configured: boolean
  global_model?: string
  global_provider_name?: string
  global_configured: boolean
}

export interface MeetingSettingsTestResponse {
  ok: boolean
  model?: string
  latency_ms: number
  error?: string
}

export interface MeetingSummarizeRequest {
  title?: string
  meeting_date?: string
  participants?: string[]
  transcript: string
  extra_notes?: string
  mode?: 'llm' | 'prompt_only'
  summary_style?: string
  incremental?: boolean
  new_transcript?: string
  previous_summary?: string
  previous_topics?: MeetingTopic[]
  previous_decisions?: string[]
  previous_risks?: string[]
  previous_action_items?: MeetingActionItem[]
}

export interface MeetingSummarizeResponse {
  ok: boolean
  mode: 'llm' | 'prompt_only' | string
  llm_configured: boolean
  model?: string
  title: string
  summary: string
  topics?: MeetingTopic[]
  decisions: string[]
  risks: string[]
  action_items: MeetingActionItem[]
  minutes_markdown: string
  assembled_prompt: string
  message?: string
}

export interface MeetingActionItemPatchRequest {
  meeting_id?: string
  item_id: string
  status?: 'open' | 'done'
  text?: string
  owner?: string
  due_date?: string
  priority?: 'high' | 'medium' | 'low'
}

export interface DigestCollectRequest {
  from?: string
  to?: string
  project_keys?: string[]
  include_sessions?: boolean
  include_git?: boolean
  include_tasks?: boolean
  include_checkpoints?: boolean
  include_sql_audit?: boolean
  include_meetings?: boolean
  include_office_docs?: boolean
  local_only?: boolean
}

export interface DigestItem {
  item_id: string
  kind: 'session' | 'git_commit' | 'task' | 'checkpoint' | 'sql_audit' | 'meeting' | 'office_doc' | string
  project_key: string
  project_name: string
  title: string
  summary: string
  timestamp: string
  meta?: Record<string, unknown>
  selected: boolean
}

export interface DigestProjectOption {
  project_key: string
  project_name: string
  workspace?: string
}

export interface DigestProjectGroup {
  project_key: string
  project_name: string
  workspace?: string
  session_count: number
  commit_count: number
  task_count: number
  sql_audit_count: number
  meeting_count?: number
  office_doc_count?: number
  files_changed: number
  insertions: number
  deletions: number
  items: DigestItem[]
}

export interface DigestSummaryStats {
  project_count: number
  session_count: number
  commit_count: number
  task_count: number
  checkpoint_count: number
  sql_audit_count: number
  meeting_count?: number
  office_doc_count?: number
  files_changed: number
  insertions: number
  deletions: number
}

export interface DigestBundle {
  from: string
  to: string
  generated_at: string
  llm_configured: boolean
  llm_model?: string
  projects: DigestProjectGroup[]
  available_projects: DigestProjectOption[]
  stats: DigestSummaryStats
}

export interface DigestTemplate {
  id: string
  name: string
  description: string
  audience: string
  built_in: boolean
  system_prompt: string
  updated_at?: string
}

export interface DigestGenerateRequest {
  from?: string
  to?: string
  template_id: string
  custom_prompt?: string
  title?: string
  items: DigestItem[]
  manual_notes?: string
  refine_instruction?: string
  existing_markdown?: string
  mode?: 'llm' | 'prompt_only'
  provider_id?: string
  model?: string
}

export interface DigestGenerateResponse {
  ok: boolean
  mode: 'llm' | 'prompt_only' | string
  llm_configured: boolean
  model?: string
  template_id: string
  template_name: string
  title: string
  markdown: string
  assembled_prompt: string
  message?: string
}

export interface DigestHistoryRecord {
  id: string
  title: string
  template_id: string
  template_name: string
  from: string
  to: string
  markdown: string
  model?: string
  project_names?: string[]
  item_count: number
  created_at: string
  updated_at: string
}

export interface BotSkillSummary {
  slug: string
  name: string
  description: string
  path: string
}

export interface BotSkillDoc extends BotSkillSummary {
  content: string
  files?: string[]
}

export interface BotPreset {
  id: string
  label: string
  title?: string
  prompt: string
}

export interface UploadedBotInboxFile {
  name: string
  path: string
  size: number
}

export type BotApprovalMode = 'full_access' | 'auto' | 'manual'

export interface BotSecretBinding {
  secret_id: string
  alias: string
  allow_env_exec?: boolean
  env_map?: Record<string, string>
}

export interface SecretTokenExchangeConfig {
  url: string
  method?: 'POST' | 'GET'
  content_type?: 'json' | 'form'
  headers?: Record<string, string>
  body_template?: string
  token_path?: string
  expires_in_path?: string
  inject_in?: 'header_bearer' | 'header' | 'query'
  inject_name?: string
}

export interface SecretProviderFieldSpec {
  key: string
  label: string
  sensitive: boolean
  env_name?: string
  required?: boolean
  placeholder?: string
}

export interface SecretProviderErrorHint {
  match: string
  hint: string
}

export interface SecretProviderSpec {
  id: string
  plugin_id: string
  plugin_name: string
  name: string
  description?: string
  icon?: string
  default_slug?: string
  default_allowed_hosts?: string[]
  fields: SecretProviderFieldSpec[]
  token_exchange?: SecretTokenExchangeConfig
  test_endpoint?: string
  error_hints?: SecretProviderErrorHint[]
  usage_examples?: string
}

export interface SecretFieldMeta {
  key: string
  label?: string
  sensitive: boolean
  env_name?: string
  public_value?: string
  masked_preview?: string
  has_value: boolean
}

export interface BoundBotRef {
  bot_id: string
  bot_name: string
  bot_slug: string
  alias: string
  allow_env_exec?: boolean
}

export interface SecretView {
  id: string
  slug: string
  name: string
  provider_id?: string
  description?: string
  enabled: boolean
  allowed_hosts: string[]
  fields: SecretFieldMeta[]
  token_exchange?: SecretTokenExchangeConfig
  created_at: string
  updated_at: string
  last_used_at?: string
  bound_bots: BoundBotRef[]
}

export interface SecretFieldInput {
  key: string
  label?: string
  sensitive: boolean
  env_name?: string
  value?: string
  clear?: boolean
}

export interface CreateSecretRequest {
  name: string
  slug?: string
  provider_id?: string
  description?: string
  enabled?: boolean
  allowed_hosts?: string[]
  fields: SecretFieldInput[]
  token_exchange?: SecretTokenExchangeConfig
}

export interface UpdateSecretRequest {
  name?: string
  slug?: string
  provider_id?: string
  description?: string
  enabled?: boolean
  allowed_hosts?: string[]
  fields?: SecretFieldInput[]
  token_exchange?: SecretTokenExchangeConfig
  clear_token_exchange?: boolean
}

export interface SecretAuditRecord {
  id: string
  timestamp: string
  secret_id?: string
  secret_name?: string
  alias?: string
  action: string
  bot_id?: string
  bot_name?: string
  session_key?: string
  target?: string
  allowed: boolean
  status: string
  detail?: string
}

export interface SecretTestResult {
  ok: boolean
  message: string
  hint?: string
  expires_in?: number
  meta?: Record<string, string>
}

export interface BotAgentConfig {
  agent_id: string
  provider?: string
  model?: string
  effort?: string
  is_default?: boolean
}

export interface BotProfile {
  id: string
  slug: string
  name: string
  description: string
  icon?: string
  workspace: string
  connection_id?: string
  default_agent_id: string
  default_provider?: string
  default_model?: string
  default_effort?: string
  agent_configs?: BotAgentConfig[]
  default_approval_mode?: BotApprovalMode
  default_notify_caller?: boolean
  presets?: BotPreset[]
  secret_bindings?: BotSecretBinding[]
  office_mode?: boolean
  tags?: string[]
  source_session_key?: string
  source_session_title?: string
  created_at: string
  updated_at: string
}

export type BotShareSecurityMode = 'approval' | 'read_only' | 'bot_default'

export interface TailcatStatus {
  installed: boolean
  path?: string
  version?: string
  source?: string
  install_dir?: string
  platform?: string
  error?: string
}

export interface BotShareBrief {
  id: string
  recipient?: string
  address: string
  security_mode: BotShareSecurityMode
  allow_files: boolean
  call_count: number
  max_calls: number
  job_count?: number
  note?: string
  started_at: string
  expires_at?: string
  agent_prompt?: string
}

export interface BotShareJobBrief {
  job_id: string
  session_key: string
  agent_id: string
  session_id: string
  title: string
  status: string
  created_at: string
  updated_at: string
  inbox_dir?: string
}

export interface BotShareView {
  id: string
  bot_id: string
  bot_slug: string
  bot_name: string
  recipient?: string
  status: string
  address: string
  mcp_port: number
  http_port: number
  security_mode: BotShareSecurityMode
  allow_files: boolean
  max_calls: number
  call_count: number
  note?: string
  started_at: string
  expires_at?: string
  last_activity_at?: string
  agent_prompt: string
  mcp_claude_cmd: string
  mcp_codex_cmd: string
  http_forward_cmd: string
  jobs: BotShareJobBrief[]
}

export interface StartBotShareRequest {
  recipient?: string
  ttl_minutes?: number
  max_calls?: number
  security_mode?: BotShareSecurityMode
  allow_files?: boolean
  note?: string
}

export interface BotSummary extends BotProfile {
  has_agents_md: boolean
  agents_md_excerpt?: string
  skills: BotSkillSummary[]
  session_count: number
  running_count: number
  last_active_at?: string
  active_share?: BotShareBrief
  active_shares?: BotShareBrief[]
  active_share_count?: number
}

export interface BotDocsResponse {
  bot: BotProfile
  agents_md_path: string
  agents_md_exists: boolean
  agents_md: string
  skills: BotSkillDoc[]
  referenced_skills?: string[]
}

export interface CreateBotRequest {
  name: string
  slug?: string
  description?: string
  icon?: string
  workspace: string
  connection_id?: string
  default_agent_id: string
  default_provider?: string
  default_model?: string
  default_effort?: string
  agent_configs?: BotAgentConfig[]
  default_approval_mode?: BotApprovalMode
  default_notify_caller?: boolean
  presets?: BotPreset[]
  secret_bindings?: BotSecretBinding[]
  office_mode?: boolean
  tags?: string[]
  source_session_key?: string
  source_session_title?: string
  write_agents_md?: boolean
  agents_md?: string
  write_skill?: boolean
  skill_slug?: string
  skill_md?: string
}

export interface UpdateBotRequest {
  name?: string
  slug?: string
  description?: string
  icon?: string
  workspace?: string
  connection_id?: string
  default_agent_id?: string
  default_provider?: string
  default_model?: string
  default_effort?: string
  agent_configs?: BotAgentConfig[]
  default_approval_mode?: BotApprovalMode
  default_notify_caller?: boolean
  presets?: BotPreset[]
  secret_bindings?: BotSecretBinding[]
  office_mode?: boolean
  tags?: string[]
}

export interface OptimizeBotRequest {
  name: string
  description?: string
  instructions?: string
  workspace?: string
  default_agent_id?: string
  existing_agents_md?: string
  mode?: 'llm' | 'template'
  provider_id?: string
  model?: string
}

export interface OptimizeBotResponse {
  ok: boolean
  mode: 'llm' | 'template' | string
  llm_configured: boolean
  model?: string
  suggested_name: string
  suggested_slug: string
  suggested_description: string
  suggested_tags: string[]
  agents_md: string
  message?: string
}

export interface DistillBotRequest {
  session_key?: string
  agent_id?: string
  session_id?: string
  bot_id?: string
  name?: string
  hint?: string
  max_messages?: number
  generate_skill?: boolean
  mode?: 'llm' | 'template'
  provider_id?: string
  model?: string
}

export interface DistillBotResponse {
  ok: boolean
  mode: 'llm' | 'template' | string
  llm_configured: boolean
  model?: string
  source_session_key: string
  source_session_title: string
  workspace: string
  connection_id?: string
  default_agent_id: string
  suggested_name: string
  suggested_slug: string
  suggested_description: string
  suggested_tags: string[]
  agents_md: string
  skill_generated?: boolean
  skill_slug?: string
  skill_name?: string
  skill_description?: string
  skill_md?: string
  existing_agents_md?: string
  has_existing_agents_md: boolean
  existing_skills: BotSkillSummary[]
  used_skills?: string[]
  message_count: number
  message?: string
}

export interface StagedBotFile {
  source_path: string
  target_path: string
  name: string
  size: number
}

export interface InvokeBotRequest {
  title?: string
  prompt: string
  attach_paths?: string[]
  caller_session_key?: string
  caller_workspace?: string
  caller_connection_id?: string
  notify_caller?: boolean
  operation_id?: string
  agent_id?: string
  model?: string
  provider?: string
  effort?: string
  approval_mode?: BotApprovalMode
}

export interface InvokeBotResponse {
  ok: boolean
  bot: BotProfile
  job_id: string
  inbox_dir?: string
  staged_files?: StagedBotFile[]
  session?: {
    key?: string
    id?: string
    agent_id?: string
    title?: string
    workspace?: string
    connection_id?: string
    status?: string
  }
  receipt?: Record<string, unknown>
  operation_id?: string
  stage?: string
  message?: string
}

export type ApiClient = typeof api
