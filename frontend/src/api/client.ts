import { optimizeImageForUpload } from './attachmentImage'
import { getDeviceClientId, getDeviceLabel, type ActiveDeviceViewer } from '../domain/deviceHandoff'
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
  SessionReadMarker,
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

export interface McpGatewaySettings {
  custom_base_url: string
}

export interface McpGatewayNetworkInfo {
  listen_addr: string
  port: string
  local_base_url: string
  lan_base_url?: string
  public_url?: string
  custom_base_url?: string
  effective_lan_base_url: string
  lan_accessible: boolean
  lan_ips: string[]
}

export interface McpGatewayAccount {
  id: string
  name: string
  note?: string
  enabled: boolean
  upstream_url_override?: string
  header_keys: string[]
  masked_headers: Record<string, string>
  query_param_keys: string[]
  masked_query_params: Record<string, string>
  masked_preview: string
  call_count: number
  error_count: number
  last_status?: number
  last_used_at?: string
  last_error?: string
  created_at: string
  updated_at: string
}

export interface McpGatewayService {
  id: string
  slug: string
  display_name: string
  description?: string
  upstream_url: string
  enabled: boolean
  require_auth: boolean
  auto_failover: boolean
  static_headers: Record<string, string>
  active_account_id: string
  accounts: McpGatewayAccount[]
  gateway_token_masked: string
  total_calls: number
  total_errors: number
  last_call_at?: string
  last_status?: number
  last_latency_ms?: number
  created_at: string
  updated_at: string
}

export interface McpGatewayCallLog {
  id: string
  timestamp: string
  service_id: string
  service_slug: string
  account_id?: string
  account_name?: string
  method: string
  rpc_method?: string
  client_hint?: string
  status_code: number
  latency_ms: number
  failover?: boolean
  failover_detail?: string
  error?: string
}

export interface McpGatewayStateResponse {
  settings: McpGatewaySettings
  network: McpGatewayNetworkInfo
  services: McpGatewayService[]
  logs: McpGatewayCallLog[]
}

export interface McpGatewayAccountInput {
  id?: string
  name: string
  note?: string
  enabled?: boolean
  upstream_url_override?: string
  headers?: Record<string, string>
  query_params?: Record<string, string>
}

export interface McpGatewayCreateRequest {
  slug: string
  display_name: string
  description?: string
  upstream_url: string
  enabled?: boolean
  require_auth?: boolean
  auto_failover?: boolean
  static_headers?: Record<string, string>
  accounts: McpGatewayAccountInput[]
  active_index?: number
}

export interface McpGatewayUpdateRequest {
  slug?: string
  display_name?: string
  description?: string
  upstream_url?: string
  enabled?: boolean
  require_auth?: boolean
  auto_failover?: boolean
  static_headers?: Record<string, string>
  active_account_id?: string
  accounts?: McpGatewayAccountInput[]
}

export interface McpGatewayProbeResult {
  ok: boolean
  account_id?: string
  account_name?: string
  status_code?: number
  latency_ms: number
  protocol_version?: string
  server_name?: string
  server_version?: string
  tools_count: number
  tools: string[]
  message: string
}

export interface McpGatewayDispatchReport {
  target_id: string
  target_name?: string
  agent: string
  gateway_url?: string
  ok: boolean
  message: string
}

export interface McpGatewayDispatchResponse {
  ok: boolean
  service_id: string
  server_name: string
  total_targets: number
  success_count: number
  reports: McpGatewayDispatchReport[]
}

export interface McpGatewayImportRequest {
  target_id: string
  agent: string
  server_name: string
  slug?: string
  display_name?: string
  account_name?: string
  append_to_service_id?: string
  replace_source_mcp?: boolean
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
  custom_url?: string
  custom_model?: string
  default_url?: string
  default_model?: string
  effective_url?: string
  effective_model?: string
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
  custom_url?: string
  custom_model?: string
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
  adopted?: boolean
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
  adopted?: boolean
  skipped_navigation?: boolean
  redaction?: BrowserRedactionSummary
}

export interface BrowserRedactionHitItem {
  placeholder: string
  compact_label?: string
  category: string
  category_group: 'custom' | 'secret' | 'pii' | 'selector' | string
  category_label: string
  rule_name: string
  value_hash: string
  value_preview: string
  count: number
}

export interface BrowserRedactionSummary {
  enabled: boolean
  redacted: boolean
  count: number
  unique_values: number
  categories?: Record<string, number>
  placeholders?: string[]
  notice?: string
  items?: BrowserRedactionHitItem[]
}

export interface BrowserRedactionBuiltinRules {
  password_inputs: boolean
  secrets_and_tokens: boolean
  vault_secrets: boolean
  phone: boolean
  id_card: boolean
  bank_card: boolean
  email: boolean
  private_ip: boolean
}

export interface BrowserRedactionCustomTerm {
  id: string
  pattern: string
  category: 'company' | 'project' | 'person' | 'domain' | 'custom'
  label?: string
  is_regex: boolean
  case_sensitive: boolean
  enabled: boolean
  note?: string
}

export interface BrowserRedactionSiteRule {
  id: string
  host_pattern: string
  selectors: string[]
  full_page_mask: boolean
  disabled: boolean
  enabled: boolean
  note?: string
}

export interface BrowserRedactionFileSandboxMount {
  id: string
  source_path: string
  mount_path?: string
  note?: string
  enabled: boolean
}

export interface BrowserRedactionFileSandboxConfig {
  enabled: boolean
  extensions: string[]
  max_file_mb: number
  readonly_redacted: boolean
  redact_filenames?: boolean
  mounts: BrowserRedactionFileSandboxMount[]
}

export interface BrowserRedactionConfig {
  config_version?: number
  enabled: boolean
  scope: 'model_only' | 'all'
  render_mode: 'inline' | 'label' | 'mask'
  show_banner: boolean
  builtin_rules: BrowserRedactionBuiltinRules
  custom_terms: BrowserRedactionCustomTerm[]
  site_rules: BrowserRedactionSiteRule[]
  file_sandbox?: BrowserRedactionFileSandboxConfig
  updated_at?: string
}

export interface FileSandboxMountStatus {
  id: string
  source_path: string
  posix_source_path: string
  mount_path: string
  windows_mount_unc?: string
  note?: string
  mounted: boolean
  exec_command: string
  error?: string
}

export interface FileSandboxStatus {
  supported: boolean
  runtime: string
  wsl_distro?: string
  binary_found: boolean
  binary_path?: string
  fuse_available: boolean
  bwrap_available: boolean
  config_file_path?: string
  detail?: string
  mounts: FileSandboxMountStatus[]
}

export interface BrowserRedactionEvent {
  id: string
  created_at: string
  created_at_ms: number
  agent_id: string
  agent_name: string
  session_key: string
  channel: string
  kind: string
  url: string
  domain: string
  title: string
  hit_count: number
  unique_values: number
  categories: Record<string, number>
  items: BrowserRedactionHitItem[]
}

export interface BrowserRedactionDailyPoint {
  date: string
  label: string
  redacted: number
  checked: number
}

export interface BrowserRedactionFlowNode {
  id: string
  label: string
  hits: number
  checked: number
  hit_requests: number
}

export interface BrowserRedactionFlowEdge {
  source: string
  target: string
  hits: number
}

export interface BrowserRedactionSourceCard {
  id: string
  label: string
  kind: string
  checked: number
  hit_requests: number
  total_hits: number
}

export interface BrowserRedactionValueGroup {
  placeholder: string
  value_hash: string
  value_preview: string
  category: string
  category_group: string
  category_label: string
  rule_name: string
  total_hits: number
  request_count: number
  domains: string[]
  last_seen_at: string
}

export interface BrowserRedactionStatsResponse {
  days: number
  enabled: boolean
  scope: 'model_only' | 'all' | string
  render_mode: 'label' | 'mask' | string
  total_redacted: number
  unique_values: number
  total_checked: number
  hit_requests: number
  screenshot_hits: number
  text_hits: number
  file_hits?: number
  protected_domains: number
  daily_series: BrowserRedactionDailyPoint[]
  flow_sources: BrowserRedactionFlowNode[]
  flow_targets: BrowserRedactionFlowNode[]
  flow_edges: BrowserRedactionFlowEdge[]
  agent_cards: BrowserRedactionSourceCard[]
  domain_cards: BrowserRedactionSourceCard[]
  category_counts: Record<string, number>
  agents: string[]
  domains: string[]
  events: BrowserRedactionEvent[]
  value_groups: BrowserRedactionValueGroup[]
}

export interface BrowserRedactionTestResponse {
  redacted_text: string
  summary: BrowserRedactionSummary
  preview_image: string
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
  sleeping?: boolean
  available: boolean
  progress: number | null
  error: string | null
  pid: number | null
  device: string
  model: string
}

export type TTSEngineMode = 'auto' | 'cloud' | 'local' | 'system'

export interface TTSVoicePreset {
  id: string
  sid: number
  name: string
  gender: 'female' | 'male'
  style: string
}

export interface LocalTTSPluginStatus {
  id: string
  name: string
  model: string
  model_id: string
  enabled: boolean
  state: 'disabled' | 'installing' | 'ready' | 'error'
  available: boolean
  supported: boolean
  progress: number | null
  error: string | null
  num_speakers: number
  sample_rate: number
  download_mb: number
}

export interface TTSConfigResponse {
  engine: TTSEngineMode
  effective_engine: TTSEngineMode | 'none'
  cloud_configured: boolean
  cloud_provider_id?: string
  cloud_provider_name?: string
  cloud_base_url?: string
  cloud_api_key_set: boolean
  cloud_api_key_masked?: string
  cloud_model?: string
  cloud_voice?: string
  cloud_male_voice?: string
  cloud_female_voice?: string
  cloud_language?: string
  cloud_format?: string
  local_male_sid: number
  local_female_sid: number
  default_voice: string
  default_rate: number
  local_plugin?: LocalTTSPluginStatus | null
  local_voices: TTSVoicePreset[]
  system_supported: boolean
}

export interface TTSConfigPatch {
  engine?: TTSEngineMode
  cloud_provider_id?: string
  cloud_base_url?: string
  cloud_api_key?: string
  clear_cloud_api_key?: boolean
  cloud_model?: string
  cloud_voice?: string
  cloud_male_voice?: string
  cloud_female_voice?: string
  cloud_language?: string
  cloud_format?: string
  local_male_sid?: number
  local_female_sid?: number
  default_voice?: string
  default_rate?: number
}

export interface TTSSynthesizeRequest {
  text: string
  voice?: string
  rate?: number
  engine?: TTSEngineMode
  model?: string
  language?: string
}

export interface TTSSynthesizeResult {
  blob: Blob
  contentType: string
  engine: string
  elapsedMs: number
}

export interface ATVVDeviceInfo {
  device_path: string
  name: string
  mac?: string
  vid?: string
  pid?: string
  profile?: string
  protocol?: string
}

export interface BLERemoteProfileOption {
  id: string
  label: string
  protocol: string
  description?: string
}

export interface BLERemoteVoiceStatus {
  supported: boolean
  enabled: boolean
  auto_submit: boolean
  profile?: string
  available_profiles?: BLERemoteProfileOption[]
  state: 'disabled' | 'scanning' | 'connected' | 'recording' | 'transcribing' | 'error'
  device?: ATVVDeviceInfo | null
  protocol_version?: string
  interaction_model?: string
  last_transcript?: string
  error?: string
  discovered_count: number
  discovered_devices?: ATVVDeviceInfo[]
}

export interface VoiceprintPluginStatus {
  id: string
  name: string
  enabled: boolean
  state: 'disabled' | 'installing' | 'ready' | 'error'
  available: boolean
  progress: number | null
  error: string | null
  vad_model: string
  model: string
  profile_count: number
  system_audio_supported: boolean
}

export interface AudioCompanionInfo {
  id: string
  name: string
  hostname?: string
  platform?: string
  version?: string
  system_audio_supported: boolean
  mic_supported: boolean
  connected_at: string
  last_seen_at: string
  capturing: boolean
  capture_mode?: string
}

export interface AudioCompanionsResponse {
  companions: AudioCompanionInfo[]
  binary_available: boolean
}

export interface NativeRecordingSegmentDTO {
  id: string
  start_sec: number
  end_sec: number
  text: string
  speaker?: string
  cluster_id?: string
  profile_id?: string
  track?: string
  bookmarked?: boolean
}

export interface NativeRecordingStatusResponse {
  state: 'idle' | 'recording' | 'paused' | 'stopping'
  session_id?: string
  meeting_id?: string
  title?: string
  mode?: string
  effective_mode?: string
  companion_id?: string
  companion_name?: string
  vad_engine?: string
  elapsed_seconds: number
  rms: number
  live_text?: string
  live_start_sec?: number
  segment_count: number
  segments?: NativeRecordingSegmentDTO[]
  notices?: string[]
  completed?: boolean
  last_error?: string
}

export interface SpeakerProfile {
  id: string
  name: string
  sample_count: number
  dim: number
  created_at: string
  updated_at: string
}

export interface MeetingTranscribeResponse {
  session_id: string
  text: string
  duration_seconds: number
  vad_engine: string
  voiceprint_ready: boolean
  segments: MeetingTranscriptSegment[]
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
  getTTSConfig: () => request<TTSConfigResponse>('/audio/tts-config'),
  updateTTSConfig: (patch: TTSConfigPatch) => jsonRequest<TTSConfigResponse>('/audio/tts-config', patch, 'PUT'),
  getLocalTTSPlugin: () => request<LocalTTSPluginStatus>('/audio/tts-plugin'),
  setLocalTTSPlugin: (enabled: boolean) => jsonRequest<LocalTTSPluginStatus>('/audio/tts-plugin', { enabled }, 'PUT'),
  synthesizeTTS: async (payload: TTSSynthesizeRequest, signal?: AbortSignal): Promise<TTSSynthesizeResult> => {
    const startedAt = typeof performance !== 'undefined' ? performance.now() : Date.now()
    const response = await authenticatedApiFetch('/api/v1/audio/tts', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify(payload),
      signal,
    })
    if (!response.ok) {
      let detail = `语音合成失败 (HTTP ${response.status})`
      try {
        const errBody = await response.json() as { detail?: string; error?: string }
        if (errBody?.detail) detail = errBody.detail
        else if (errBody?.error) detail = errBody.error
      } catch {
        // ignore parse error
      }
      throw new Error(detail)
    }
    const blob = await response.blob()
    const endedAt = typeof performance !== 'undefined' ? performance.now() : Date.now()
    return {
      blob,
      contentType: response.headers.get('Content-Type') || blob.type || 'audio/wav',
      engine: response.headers.get('X-Astrorder-TTS-Engine') || '',
      elapsedMs: Math.max(0, Math.round(endedAt - startedAt)),
    }
  },
  getBLERemoteVoice: () => request<BLERemoteVoiceStatus>('/audio/ble-remote'),
  setBLERemoteVoice: (payload: { enabled?: boolean; auto_submit?: boolean; profile?: string }) =>
    jsonRequest<BLERemoteVoiceStatus>('/audio/ble-remote', payload, 'PUT'),
  triggerBLERemoteVoice: (action: 'start' | 'stop') =>
    jsonRequest<{ ok: boolean; status: BLERemoteVoiceStatus }>('/audio/ble-remote/trigger', { action }, 'POST'),
  getVoiceprintPlugin: () => request<VoiceprintPluginStatus>('/audio/voiceprint-plugin'),
  setVoiceprintPlugin: (enabled: boolean) => jsonRequest<VoiceprintPluginStatus>('/audio/voiceprint-plugin', { enabled }, 'PUT'),
  getAudioCompanions: () => request<AudioCompanionsResponse>('/audio/companions'),
  getNativeRecordingStatus: () => request<NativeRecordingStatusResponse>('/audio/native-recording/status'),
  startNativeRecording: (payload: { mode?: string; companion_id?: string; meeting_id?: string; title?: string; offset_sec?: number }) =>
    jsonRequest<NativeRecordingStatusResponse>('/audio/native-recording/start', payload, 'POST'),
  controlNativeRecording: (action: 'pause' | 'resume' | 'bookmark' | 'stop') =>
    jsonRequest<NativeRecordingStatusResponse>(`/audio/native-recording/${action}`, {}, 'POST'),
  listSpeakerProfiles: () => request<{ items: SpeakerProfile[] }>('/audio/speaker-profiles'),
  enrollSpeakerProfileFromSession: (payload: {
    name: string
    session_id: string
    cluster_id?: string
    segment_id?: string
  }) => jsonRequest<SpeakerProfile>('/audio/speaker-profiles', payload, 'POST'),
  enrollSpeakerProfileFromAudio: async (name: string, file: File | Blob, fileName?: string): Promise<SpeakerProfile> => {
    const resolvedName = fileName || (file instanceof File ? file.name : 'sample.wav')
    const fd = new FormData()
    fd.append('name', name)
    fd.append('file', file, resolvedName)
    return request<SpeakerProfile>('/audio/speaker-profiles', { method: 'POST', body: fd })
  },
  renameSpeakerProfile: (id: string, name: string) =>
    jsonRequest<SpeakerProfile>('/audio/speaker-profiles', { id, name }, 'PATCH'),
  deleteSpeakerProfile: (id: string) =>
    request<{ ok: boolean; id: string }>(`/audio/speaker-profiles?id=${encodeURIComponent(id)}`, { method: 'DELETE' }),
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
  listUnownedBrowserTabs: () => request<{ tabs: BrowserTab[] }>('/browser/tabs/unowned'),
  adoptBrowserTab: (agentId: string, sessionId: string, targetId: string) => jsonRequest<BrowserSnapshot>('/browser/tabs/adopt', { agent_id: agentId, session_id: sessionId, target_id: targetId }),
  detachBrowserTab: (agentId: string, sessionId: string, targetId: string) => jsonRequest<BrowserSnapshot>('/browser/tabs/detach', { agent_id: agentId, session_id: sessionId, target_id: targetId }),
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
  getBrowserRedactionConfig: () => request<BrowserRedactionConfig>('/browser/redaction/config'),
  saveBrowserRedactionConfig: (config: BrowserRedactionConfig) =>
    request<BrowserRedactionConfig>('/browser/redaction/config', {
      method: 'PUT',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify(config),
    }),
  getBrowserRedactionStats: (params?: {
    days?: number
    agent_id?: string
    category?: string
    domain?: string
    search?: string
    limit?: number
  }) => {
    const qs = new URLSearchParams()
    if (params?.days) qs.set('days', String(params.days))
    if (params?.agent_id) qs.set('agent_id', params.agent_id)
    if (params?.category && params.category !== 'all') qs.set('category', params.category)
    if (params?.domain) qs.set('domain', params.domain)
    if (params?.search) qs.set('search', params.search)
    if (params?.limit) qs.set('limit', String(params.limit))
    const query = qs.toString()
    return request<BrowserRedactionStatsResponse>(`/browser/redaction/stats${query ? `?${query}` : ''}`)
  },
  testBrowserRedaction: (payload: { text: string; url?: string; config?: BrowserRedactionConfig }) =>
    jsonRequest<BrowserRedactionTestResponse>('/browser/redaction/test', payload),
  clearBrowserRedactionEvents: () =>
    request<{ ok: boolean }>('/browser/redaction/events', { method: 'DELETE' }),
  getBrowserRedactionSandboxStatus: () =>
    request<FileSandboxStatus>('/browser/redaction/sandbox/status'),
  mountBrowserRedactionSandbox: (payload: {
    id?: string
    source_path: string
    mount_path?: string
    note?: string
  }) =>
    jsonRequest<{ ok: boolean; status: FileSandboxStatus; config: BrowserRedactionConfig }>(
      '/browser/redaction/sandbox/mount',
      payload,
    ),
  unmountBrowserRedactionSandbox: (payload: { id: string; remove?: boolean }) =>
    jsonRequest<{ ok: boolean; status: FileSandboxStatus; config: BrowserRedactionConfig }>(
      '/browser/redaction/sandbox/unmount',
      payload,
    ),
  getPreferences: () => request<WorkspacePreferences>('/preferences'),
  importPreferences: (values: PreferencePatch) => jsonRequest<WorkspacePreferences>('/preferences/import', values),
  updatePreferences: (values: PreferencePatch) => jsonRequest<WorkspacePreferences>('/preferences', values, 'PATCH'),
  getSessionReadMarkers: () => request<{ markers: Record<string, SessionReadMarker> }>('/sessions/read-markers'),
  markSessionsRead: (markers: Record<string, SessionReadMarker>) =>
    jsonRequest<{ markers: Record<string, SessionReadMarker>; updated: Record<string, SessionReadMarker> }>(
      '/sessions/read-markers',
      { markers },
    ),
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
  getPresence: () => request<{ items: Array<{ agent_id: string; id: string; last_user_at: string }>; open?: Array<{ agent_id: string; id: string }>; live?: Array<{ agent_id: string; id: string }>; viewers?: ActiveDeviceViewer[] }>('/presence'),
  getAgents: () => request<{ items: Agent[] }>('/agents'),
  getSessionModel: (sessionId: string, agentId: string) => request<SessionModelBinding>(`${sessionPath(sessionId)}/model?agent_id=${encodeURIComponent(agentId)}`),
  getOpenSessions: () => request<{ known_agent_ids: string[]; items: { agent_id: string; id: string }[]; live?: { agent_id: string; id: string }[] }>('/open-sessions'),
  getSessions: (agentId?: string) => {
    const query = agentId ? `?agent_id=${encodeURIComponent(agentId)}` : ''
    return request<{ items: Session[] }>(`/sessions${query}`)
  },
  renewSessionView: (sessionId: string, agentId: string) => {
    const params = new URLSearchParams({
      agent_id: agentId,
      client_id: getDeviceClientId(),
      device_label: getDeviceLabel(),
    })
    return request<{ ok: boolean }>(`${sessionPath(sessionId)}/view-lease?${params.toString()}`, { method: 'POST' })
  },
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
  migrateSessionSchedules: (payload: {
    from_agent_id: string
    from_session_id: string
    to_agent_id: string
    to_session_id: string
  }) =>
    jsonRequest<{ ok: boolean; migrated: number; items: SessionSchedule[] }>('/schedules/migrate', payload, 'POST'),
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
    const prepared = await optimizeImageForUpload(file)
    const upload = await materializeUploadBlob(prepared.file)
    form.append('file', upload, prepared.file.name)
    markFormDataMaterialized(form)
    const sourcePath = await sourcePathPromise
    if (sourcePath && (!prepared.optimized || prepared.file.name === file.name)) {
      form.append('source_path', sourcePath)
    }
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
  createSession: (payload: { agent_id: string; workspace?: string | null; title?: string | null; project_id?: string | null; project_name?: string | null; parent_session_id?: string | null; ephemeral?: boolean; provider?: string | null; model?: string | null; effort?: string | null; blackboard_scope?: 'session' | 'swarm' | 'group'; blackboard_scope_id?: string | null; worktree?: import('../domain/types').SessionWorktreePayload | null; noosphere_disable_capsule?: boolean; noosphere_realm_id?: string | null; migrate_schedules_from_agent_id?: string | null; migrate_schedules_from_session_id?: string | null }) =>
    jsonRequest<Session & { migrated_schedules_count?: number }>('/sessions', payload),
  forkSession: (sessionId: string, { worktree, branch_name, ...payload }: { agent_id: string; title?: string | null; worktree?: boolean; branch_name?: string | null; worktree_path?: string | null; worktree_base_ref?: string | null; worktree_layout?: 'sibling' | 'inside'; worktree_copy_files?: string[]; target_message_id?: string | null; turn_index?: number | null }) =>
    jsonRequest<Session>(`${sessionPath(sessionId)}/fork`, { ...payload, create_worktree: worktree, worktree_branch: branch_name }),
  branchSessionWithContext: (sessionId: string, payload: { agent_id: string; title?: string | null; target_message_id?: string | null; create_worktree?: boolean; worktree_branch?: string | null; worktree_path?: string | null; worktree_base_ref?: string | null; worktree_layout?: 'sibling' | 'inside'; worktree_copy_files?: string[]; worktree?: import('../domain/types').SessionWorktreePayload | null }) =>
    jsonRequest<Session>(`${sessionPath(sessionId)}/context-branch`, payload),
  handoffSession: (sessionId: string, sourceAgentId: string, targetAgentId: string, operationId: string, selection: { provider: string; model: string; effort: string; archive_source?: boolean; migrate_schedules?: boolean }) =>
    jsonRequest<Session & { migrated_schedules_count?: number }>(`${sessionPath(sessionId)}/handoff`, { operation_id: operationId, source_agent_id: sourceAgentId, target_agent_id: targetAgentId, ...selection }),
  getSessionHandoffContext: (sessionId: string, agentId: string) =>
    request<SessionHandoffContext>(`${sessionPath(sessionId)}/handoff-context?agent_id=${encodeURIComponent(agentId)}`),
  cancelHandoff: async (operationId: string) => {
    const result = await jsonRequest<{ cancelled: boolean }>(`/handoffs/${encodeURIComponent(operationId)}/cancel`, {})
    if (!result.cancelled) throw new Error('转交任务已结束，无法取消')
  },
  updateSession: (sessionId: string, payload: { agent_id: string; title?: string | null; workspace?: string | null; status?: string | null }) =>
    jsonRequest<Session>(sessionPath(sessionId), payload, 'PATCH'),
  archiveSession: (sessionId: string, agentId: string) =>
    jsonRequest<{ ok: boolean; session: Session; worker_closed?: boolean }>(
      `${sessionPath(sessionId)}/archive?agent_id=${encodeURIComponent(agentId)}`,
      { agent_id: agentId },
    ),
  unarchiveSession: (sessionId: string, agentId: string) =>
    jsonRequest<{ ok: boolean; session: Session }>(
      `${sessionPath(sessionId)}/unarchive?agent_id=${encodeURIComponent(agentId)}`,
      { agent_id: agentId },
    ),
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
  renameProject: (payload: {
    project_key?: string
    project_id?: string
    source_id?: string
    connection_id?: string | null
    agent_id?: string | null
    workspace?: string | null
    name: string
  }) =>
    jsonRequest<{
      ok: boolean
      project: import('../domain/types').Project
      projects?: import('../domain/types').Project[]
    }>('/projects/rename', payload),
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
  setEmbeddingAiProvider: (payload: { provider_id: string; model: string }) =>
    jsonRequest<AiProvidersConfig>('/services/providers/embedding', payload, 'PUT'),
  testEmbeddingAiProvider: (payload?: { provider_id?: string; model?: string }) =>
    jsonRequest<AiProviderTestEmbeddingResponse>('/services/providers/test-embedding', payload || {}, 'POST'),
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

  // MCP 网关（统一上游代理、多账号 Key 热切与跨机下发）
  getMcpGatewayState: () => request<McpGatewayStateResponse>('/mcp-gateway/state'),
  updateMcpGatewaySettings: (payload: { custom_base_url: string }) =>
    jsonRequest<{ settings: McpGatewaySettings; network: McpGatewayNetworkInfo }>('/mcp-gateway/settings', payload, 'PATCH'),
  createMcpGatewayService: (payload: McpGatewayCreateRequest) =>
    jsonRequest<McpGatewayService>('/mcp-gateway/services', payload, 'POST'),
  updateMcpGatewayService: (id: string, payload: McpGatewayUpdateRequest) =>
    jsonRequest<McpGatewayService>(`/mcp-gateway/services/${encodeURIComponent(id)}`, payload, 'PATCH'),
  deleteMcpGatewayService: (id: string) =>
    request<{ ok: boolean; id: string }>(`/mcp-gateway/services/${encodeURIComponent(id)}`, { method: 'DELETE' }),
  switchMcpGatewayAccount: (id: string, accountId: string) =>
    jsonRequest<McpGatewayService>(`/mcp-gateway/services/${encodeURIComponent(id)}/switch-account`, { account_id: accountId }, 'POST'),
  rotateMcpGatewayToken: (id: string) =>
    jsonRequest<{ service: McpGatewayService; gateway_token: string }>(`/mcp-gateway/services/${encodeURIComponent(id)}/rotate-token`, {}, 'POST'),
  getMcpGatewayToken: (id: string) =>
    request<{ service_id: string; slug: string; gateway_token: string; local_url: string; lan_url: string; require_auth: boolean }>(`/mcp-gateway/services/${encodeURIComponent(id)}/token`),
  probeMcpGatewayService: (id: string, accountId?: string) =>
    jsonRequest<McpGatewayProbeResult>(`/mcp-gateway/services/${encodeURIComponent(id)}/probe`, accountId ? { account_id: accountId } : {}, 'POST'),
  dispatchMcpGatewayService: (id: string, payload: { server_name?: string; targets: Array<{ target_id: string; agent: string }> }) =>
    jsonRequest<McpGatewayDispatchResponse>(`/mcp-gateway/services/${encodeURIComponent(id)}/dispatch`, payload, 'POST'),
  importMcpGatewayService: (payload: McpGatewayImportRequest) =>
    jsonRequest<{ service: McpGatewayService; replaced_source: boolean; replace_message?: string }>('/mcp-gateway/import', payload, 'POST'),
  clearMcpGatewayLogs: (serviceId?: string) =>
    jsonRequest<{ ok: boolean }>('/mcp-gateway/logs/clear', serviceId ? { service_id: serviceId } : {}, 'POST'),

  // 系统共享 / 微信转发收件箱（Windows Share Target）
  listShareInbox: (status: 'pending' | 'all' = 'pending') =>
    request<{ ok: boolean; items: ShareInboxItem[]; pending_count: number; notice?: ShareInboxNotice | null }>(`/share-inbox?status=${status}`),
  getShareInboxStatus: () =>
    request<{ ok: boolean; status: ShareTargetStatus }>('/share-inbox/status'),
  promoteShareInboxAttachments: (id: string, fileIds?: string[]) =>
    jsonRequest<{ ok: boolean; attachments: Attachment[] }>(
      `/share-inbox/${encodeURIComponent(id)}/promote-attachments`,
      fileIds && fileIds.length > 0 ? { file_ids: fileIds } : {},
      'POST',
    ),
  dismissShareInboxItem: (id: string, payload?: { status?: 'routed' | 'dismissed'; routed_target?: string }) =>
    jsonRequest<{ ok: boolean; item: ShareInboxItem }>(
      `/share-inbox/${encodeURIComponent(id)}/dismiss`,
      payload || { status: 'dismissed' },
      'POST',
    ),
  deleteShareInboxItem: (id: string) =>
    request<{ ok: boolean; deleted_id: string }>(`/share-inbox/${encodeURIComponent(id)}`, { method: 'DELETE' }),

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
  openFile: (
    path: string,
    action: 'open' | 'reveal' = 'open',
    options?: { sessionId?: string | null; connectionId?: string | null },
  ) =>
    jsonRequest<{ status: string; opened: string; staged?: boolean }>('/system/open-file', {
      path,
      action,
      ...(options?.sessionId ? { session_id: options.sessionId } : {}),
      ...(options?.connectionId ? { connection_id: options.connectionId } : {}),
    }),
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
  getOfficeRouting: () =>
    request<OfficeCommandCenterSettings>('/office/routing'),
  saveOfficeRouting: (payload: OfficeCommandCenterSettings) =>
    jsonRequest<OfficeCommandCenterSettings>('/office/routing', payload, 'PUT'),
  getOfficeGovernance: () =>
    request<ProjectGovernanceConfig>('/office/governance'),
  saveOfficeGovernance: (payload: ProjectGovernanceConfig) =>
    jsonRequest<ProjectGovernanceConfig>('/office/governance', payload, 'PUT'),
  listWorkspaceWatches: () =>
    request<WorkspaceWatchListResponse>('/workspace-watches'),
  addWorkspaceWatch: (payload: WorkspaceWatchCreateRequest) =>
    jsonRequest<{ ok: boolean; item: WorkspaceWatchRule }>('/workspace-watches', payload, 'POST'),
  updateWorkspaceWatch: (id: string, payload: WorkspaceWatchUpdateRequest) =>
    jsonRequest<{ ok: boolean; item: WorkspaceWatchRule }>(
      `/workspace-watches/${encodeURIComponent(id)}`,
      payload,
      'PATCH',
    ),
  deleteWorkspaceWatch: (id: string) =>
    request<{ ok: boolean; deleted: boolean; item: WorkspaceWatchRule }>(
      `/workspace-watches/${encodeURIComponent(id)}`,
      { method: 'DELETE' },
    ),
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
    jsonRequest<OfficeTodoPatchResponse>(`/todos/${encodeURIComponent(id)}`, payload, 'PATCH'),
  deleteTodo: (id: string) =>
    request<{ ok: boolean; id: string }>(`/todos/${encodeURIComponent(id)}`, { method: 'DELETE' }),
  submitTodoFeedback: (id: string, payload: TodoFeedbackSubmitRequest) =>
    jsonRequest<TodoFeedbackSubmitResponse>(`/todos/${encodeURIComponent(id)}/feedback`, payload, 'POST'),
  listTodoFeedbacks: (params?: { todo_id?: string; decision?: string; limit?: number }) => {
    const q = new URLSearchParams()
    if (params?.todo_id) q.set('todo_id', params.todo_id)
    if (params?.decision) q.set('decision', params.decision)
    if (params?.limit) q.set('limit', String(params.limit))
    const suffix = q.toString() ? `?${q.toString()}` : ''
    return request<{ items: TodoFeedbackRecord[]; total: number }>(`/todos/feedback${suffix}`)
  },

  transcribeMeetingAudio: async (file: File | Blob, fileName?: string): Promise<MeetingTranscribeResponse> => {
    const resolvedName = fileName || (file instanceof File ? file.name : 'meeting.wav')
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
    const mime = file.type && file.type.startsWith('audio/') ? file.type : extMimeMap[ext] || 'audio/wav'
    const normalized = file instanceof File && file.type === mime ? file : new File([file], resolvedName, { type: mime })
    const form = new FormData()
    form.append('file', normalized, resolvedName)
    return request<MeetingTranscribeResponse>('/audio/transcribe-meeting', { method: 'POST', body: form })
  },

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
    jsonRequest<MeetingActionItemPatchResponse>('/meetings/action-items', payload, 'PATCH'),
  deleteMeetingActionItem: (meetingId: string, itemId: string) => {
    const q = new URLSearchParams()
    if (meetingId) q.set('meeting_id', meetingId)
    q.set('item_id', itemId)
    return request<{ ok: boolean; item_id: string }>(`/meetings/action-items?${q.toString()}`, {
      method: 'DELETE',
    })
  },
  submitMeetingActionFeedback: (payload: MeetingActionItemFeedbackRequest) =>
    jsonRequest<MeetingActionItemFeedbackResponse>('/meetings/action-items/feedback', payload, 'POST'),
  getMeetingSettings: () =>
    request<MeetingSettings>('/meetings/settings'),
  saveMeetingSettings: (payload: Partial<MeetingSettings>) =>
    jsonRequest<MeetingSettings>('/meetings/settings', payload, 'PUT'),
  testMeetingSettings: (payload?: Partial<MeetingSettings>) =>
    jsonRequest<MeetingSettingsTestResponse>('/meetings/settings/test', payload || {}, 'POST'),

  // 识海 · Noosphere（个人数字灵魂与全域心智中枢）
  getNoosphereOverview: (realmId?: string) => {
    const q = new URLSearchParams()
    if (realmId) q.set('realm_id', realmId)
    const qs = q.toString()
    return request<NoosphereOverviewResponse>(`/noosphere/overview${qs ? `?${qs}` : ''}`)
  },
  getSelfUnread: () => request<{ unread: number }>('/noosphere/self/messages?summary=1'),
  getSelfMessages: (before: number, topicId?: string) => request<{ items: SelfMessage[]; more: boolean; revision: number; realms: Record<string, string> }>(`/noosphere/self/messages?before=${before}${topicId ? `&topic_id=${encodeURIComponent(topicId)}` : ''}`),
  readSelfMessage: (id: string) => jsonRequest<{ ok: true }>('/noosphere/self/messages/read', { id }),
  replySelfMessage: (payload: { id: string; reply_to: string; text: string }) =>
    jsonRequest<{ ok: true }>('/noosphere/self/messages/reply', payload),
  getStudyArtifact: (id: string) => request<StudyArtifact>(`/noosphere/self/artifacts/${encodeURIComponent(id)}`),
  tryStudyArtifact: (id: string, input: string) => jsonRequest<{ result: string }>(`/noosphere/self/artifacts/${encodeURIComponent(id)}`, { input }),
  getSelfFlow: (realm: string) => request<SelfFlow>(`/noosphere/self?flow=1&realm_id=${encodeURIComponent(realm)}`),
  updateSelfFlow: (realm: string, action: NoosphereSelfAction) =>
    jsonRequest<SelfFlow>(`/noosphere/self?flow=1&realm_id=${encodeURIComponent(realm)}`, action, 'PATCH'),
  getNoosphereSelf: () => request<NoosphereSelf>('/noosphere/self'),
  updateNoosphereSelf: (payload: NoosphereSelfAction) =>
    jsonRequest<NoosphereSelf>('/noosphere/self', payload, 'PATCH'),
  saveNoosphereIdentity: (payload: Partial<NoosphereIdentity>) =>
    jsonRequest<{ ok: boolean; identity: NoosphereIdentity }>('/noosphere/identity', payload, 'PUT'),
  upsertNoosphereRealm: (payload: Partial<NoosphereRealm> & { name: string }) =>
    jsonRequest<{ ok: boolean; realm: NoosphereRealm }>('/noosphere/realms', payload, 'POST'),
  ensureNoosphereWorkspaces: (payload?: { connection_id?: string; hint_workspace?: string }) =>
    jsonRequest<{ ok: boolean; items: NoosphereRealmWorkspaceStatus[] }>('/noosphere/workspaces/ensure', payload || {}, 'POST'),
  getNoosphereRealmWorkspace: (
    realmId: string,
    opts?: { connection_id?: string; hint_workspace?: string; rebuild?: boolean },
  ) => {
    const q = new URLSearchParams()
    if (opts?.connection_id) q.set('connection_id', opts.connection_id)
    if (opts?.hint_workspace) q.set('hint_workspace', opts.hint_workspace)
    if (opts?.rebuild) q.set('rebuild', 'true')
    const qs = q.toString()
    return request<{ ok: boolean; workspace: NoosphereRealmWorkspaceStatus }>(
      `/noosphere/realms/${encodeURIComponent(realmId)}/workspace${qs ? `?${qs}` : ''}`,
    )
  },
  saveNoosphereRealmAgentsMD: (
    realmId: string,
    payload: { content?: string; rebuild?: boolean; connection_id?: string; hint_workspace?: string },
  ) =>
    jsonRequest<{ ok: boolean; workspace: NoosphereRealmWorkspaceStatus }>(
      `/noosphere/realms/${encodeURIComponent(realmId)}/agents-md`,
      payload,
      'PUT',
    ),
  ensureNoosphereRealmNightlySchedule: (
    realmId: string,
    payload: { agent_id?: string; session_id?: string; run_now?: boolean },
  ) =>
    jsonRequest<{ ok: boolean; created: boolean; schedule: SessionSchedule; run_result?: unknown }>(
      `/noosphere/realms/${encodeURIComponent(realmId)}/nightly-schedule`,
      payload,
      'POST',
    ),
  upsertNoosphereEntity: (
    payload: Partial<NoosphereEntity> & {
      name: string
      replace_linked_paths?: boolean
      replace_attributes?: boolean
    },
  ) =>
    jsonRequest<{ ok: boolean; entity: NoosphereEntity }>('/noosphere/entities', payload, 'POST'),
  deleteNoosphereEntity: (id: string) =>
    jsonRequest<{ ok: boolean; deleted_id: string }>(`/noosphere/entities?id=${encodeURIComponent(id)}`, {}, 'DELETE'),
  upsertNoosphereRelation: (payload: Partial<NoosphereRelation> & { from_id: string; to_id: string; rel: string }) =>
    jsonRequest<{ ok: boolean; relation: NoosphereRelation }>('/noosphere/relations', payload, 'POST'),
  deleteNoosphereRelation: (id: string) =>
    jsonRequest<{ ok: boolean; deleted_id: string }>(`/noosphere/relations?id=${encodeURIComponent(id)}`, {}, 'DELETE'),
  getNoosphereScheduleRadar: (realmId?: string, days = 14) => {
    const q = new URLSearchParams()
    if (realmId) q.set('realm_id', realmId)
    if (days > 0) q.set('days', String(days))
    const qs = q.toString()
    return request<NoosphereScheduleRadarResponse>(`/noosphere/schedule-radar${qs ? `?${qs}` : ''}`)
  },
  captureNoosphereMemory: (payload: NoosphereCaptureRequest) =>
    jsonRequest<{ ok: boolean; memory: NoosphereMemory }>('/noosphere/capture', payload, 'POST'),
  updateNoosphereMemory: (payload: NoosphereCaptureRequest & { id: string }) =>
    jsonRequest<{ ok: boolean; memory: NoosphereMemory }>('/noosphere/memories', payload, 'PUT'),
  deleteNoosphereMemory: (id: string) =>
    jsonRequest<{ ok: boolean; deleted_id: string }>(`/noosphere/memories?id=${encodeURIComponent(id)}`, {}, 'DELETE'),
  upsertNoospherePrinciple: (payload: Partial<NoospherePrinciple> & { title: string; statement: string }) =>
    jsonRequest<{ ok: boolean; principle: NoospherePrinciple }>('/noosphere/principles', payload, 'POST'),
  deleteNoospherePrinciple: (id: string) =>
    jsonRequest<{ ok: boolean; deleted_id: string }>(`/noosphere/principles?id=${encodeURIComponent(id)}`, {}, 'DELETE'),
  listNoosphereProposals: (realmId?: string, status = 'pending') => {
    const q = new URLSearchParams()
    if (realmId) q.set('realm_id', realmId)
    if (status) q.set('status', status)
    const qs = q.toString()
    return request<{ ok: boolean; items: NoosphereProposal[]; total: number }>(`/noosphere/proposals${qs ? `?${qs}` : ''}`)
  },
  resolveNoosphereProposal: (id: string, action: 'accept' | 'dismiss', overrides?: Record<string, unknown>) =>
    jsonRequest<{ ok: boolean; proposal: NoosphereProposal; committed?: unknown }>(
      '/noosphere/proposals/resolve',
      { id, action, overrides },
      'POST',
    ),
  batchResolveNoosphereProposals: (payload: {
    realm_id?: string
    ids?: string[]
    all_pending?: boolean
    action: 'accept' | 'dismiss'
  }) =>
    jsonRequest<{ ok: boolean; action: string; resolved: number; skipped: number; failed_ids?: string[] }>(
      '/noosphere/proposals/batch-resolve',
      payload,
      'POST',
    ),
  listNoosphereVoiceSamples: (realmId?: string, target?: string) => {
    const q = new URLSearchParams()
    if (realmId) q.set('realm_id', realmId)
    if (target) q.set('target', target)
    const qs = q.toString()
    return request<{ ok: boolean; items: NoosphereVoiceSample[]; total: number }>(`/noosphere/style/samples${qs ? `?${qs}` : ''}`)
  },
  addNoosphereVoiceSample: (payload: {
    realm_id?: string
    target_entity_id?: string
    target_name?: string
    audience_role?: 'familiar' | 'leadership' | 'vendor' | 'team' | 'peer'
    channel?: string
    sample_text: string
    note?: string
  }) => jsonRequest<{ ok: boolean; sample: NoosphereVoiceSample }>('/noosphere/style/samples', payload, 'POST'),
  deleteNoosphereVoiceSample: (id: string) =>
    jsonRequest<{ ok: boolean; deleted_id: string }>(`/noosphere/style/samples/${encodeURIComponent(id)}`, {}, 'DELETE'),
  assimilateNoosphere: (payload?: { realm_id?: string; since?: string; auto_commit?: boolean }) =>
    jsonRequest<NoosphereAssimilateResponse>('/noosphere/assimilate', payload || {}, 'POST'),
  getNoosphereSessionContext: (params?: { agent_id?: string; session_id?: string; project_name?: string; project_key?: string; workspace?: string }) => {
    const q = new URLSearchParams()
    if (params?.agent_id) q.set('agent_id', params.agent_id)
    if (params?.session_id) q.set('session_id', params.session_id)
    if (params?.project_name) q.set('project_name', params.project_name)
    if (params?.project_key) q.set('project_key', params.project_key)
    if (params?.workspace) q.set('workspace', params.workspace)
    const qs = q.toString()
    return request<NoosphereSessionContext>(`/noosphere/session-context${qs ? `?${qs}` : ''}`)
  },
  setNoosphereSessionContext: (payload: { agent_id: string; session_id: string; project_name?: string; project_key?: string; workspace?: string; disabled: boolean }) =>
    jsonRequest<NoosphereSessionContext>('/noosphere/session-context', payload, 'POST'),
  getNoosphereCapsule: (params?: { realm_id?: string; project?: string; q?: string; max_chars?: number }) => {
    const q = new URLSearchParams()
    if (params?.realm_id) q.set('realm_id', params.realm_id)
    if (params?.project) q.set('project', params.project)
    if (params?.q) q.set('q', params.q)
    if (params?.max_chars) q.set('max_chars', String(params.max_chars))
    const qs = q.toString()
    return request<NoosphereCapsuleResponse>(`/noosphere/capsule${qs ? `?${qs}` : ''}`)
  },
  mirrorNoosphere: (payload: NoosphereMirrorRequest) =>
    jsonRequest<NoosphereMirrorResponse>('/noosphere/mirror', payload, 'POST'),
  exportNoosphereVault: (format: 'json' | 'markdown' = 'json') =>
    request<{ ok: boolean; format: string; vault?: NoosphereVaultSnapshot; markdown?: string }>(
      `/noosphere/vault/export?format=${format}`,
    ),
  importNoosphereVault: (vault: NoosphereVaultSnapshot, replace = false) =>
    jsonRequest<{ ok: boolean; vault: NoosphereVaultSnapshot }>('/noosphere/vault/import', { vault, replace }, 'POST'),

  // 识海 V3：承诺追踪、每日简报、OA/异常预审、夜间整理、多视角推演、决策日志与定时配置
  getNoosphereLoops: (realmId?: string) =>
    request<NoosphereOpenLoopsResponse>(`/noosphere/loops${realmId ? `?realm_id=${encodeURIComponent(realmId)}` : ''}`),
  resolveNoosphereLoop: (payload: {
    loop_id: string
    realm_id?: string
    action: 'close' | 'draft_nudge' | 'snooze' | 'delegate' | 'restore'
    note?: string
  }) =>
    jsonRequest<NoosphereResolveLoopResponse>('/noosphere/loops/resolve', payload, 'POST'),
  getNoosphereBriefings: (realmId?: string, limit = 8) => {
    const q = new URLSearchParams()
    if (realmId) q.set('realm_id', realmId)
    q.set('limit', String(limit))
    return request<{ ok: boolean; items: NoosphereBattleBriefing[]; total: number }>(`/noosphere/briefings?${q.toString()}`)
  },
  generateNoosphereBriefing: (payload: {
    realm_id?: string
    kind?: 'pre_meeting' | 'morning' | 'evening'
    topic?: string
    participants?: string[]
    broadcast_avatar?: boolean
    allow_external_llm?: boolean
  }) => jsonRequest<{ ok: boolean; briefing: NoosphereBattleBriefing }>('/noosphere/briefings/generate', payload, 'POST'),
  getNoospherePreFlight: (realmId?: string, status = 'pending', limit?: number) => {
    const q = new URLSearchParams()
    if (realmId) q.set('realm_id', realmId)
    if (status) q.set('status', status)
    if (typeof limit === 'number' && limit > 0) q.set('limit', String(limit))
    return request<{ ok: boolean; items: NoospherePreFlightPack[]; total: number; pending_count?: number }>(
      `/noosphere/preflight?${q.toString()}`,
    )
  },
  listNoospherePreFlights: (realmId?: string, status = 'all', limit = 40) => {
    const q = new URLSearchParams()
    if (realmId) q.set('realm', realmId)
    if (status) q.set('status', status)
    if (limit > 0) q.set('limit', String(limit))
    return request<{ ok: boolean; items: NoospherePreFlightPack[]; total?: number; pending_count?: number }>(
      `/noosphere/preflight?${q.toString()}`,
    )
  },
  createNoospherePreFlight: (payload: {
    realm_id?: string
    source?: string
    autonomy_level?: 'L2' | 'L3'
    title: string
    summary: string
    project_name?: string
    mode?: 'llm' | 'local'
    provider_id?: string
    model?: string
    allow_external_llm?: boolean
  }) => jsonRequest<{ ok: boolean; created: boolean; pack: NoospherePreFlightPack }>('/noosphere/preflight', payload, 'POST'),
  actOnNoospherePreFlight: (id: string, payload: NoospherePreFlightActRequest) =>
    jsonRequest<{ ok: boolean; execution_ok?: boolean; pack: NoospherePreFlightPack }>(
      `/noosphere/preflight/${encodeURIComponent(id)}/act`,
      payload,
      'POST',
    ),
  getNoosphereConnectors: async () => {
    const res = await request<{
      ok: boolean
      connectors?: NoosphereConnectorInfo[]
      items?: NoosphereConnectorInfo[]
      total?: number
    }>('/noosphere/connectors')
    const list = res.connectors ?? res.items ?? []
    return {
      ok: res.ok,
      connectors: list,
      items: list,
      total: res.total ?? list.length,
    }
  },
  listNoosphereToolMounts: (realmId?: string) => {
    const q = new URLSearchParams()
    if (realmId) q.set('realm', realmId)
    const qs = q.toString()
    return request<{ ok: boolean; items: NoosphereToolMount[]; total?: number }>(
      `/noosphere/mounts${qs ? `?${qs}` : ''}`,
    )
  },
  upsertNoosphereToolMount: (payload: Partial<NoosphereToolMount> & { connector_id: string }) =>
    jsonRequest<{ ok: boolean; mount: NoosphereToolMount }>('/noosphere/mounts', payload, 'POST'),
  deleteNoosphereToolMount: (id: string) =>
    jsonRequest<{ ok: boolean; deleted_id: string }>(`/noosphere/mounts/${encodeURIComponent(id)}`, {}, 'DELETE'),
  listNoosphereDecisionCases: (params?: { realmId?: string; mountId?: string; limit?: number }) => {
    const q = new URLSearchParams()
    if (params?.realmId) q.set('realm', params.realmId)
    if (params?.mountId) q.set('mount_id', params.mountId)
    if (params?.limit && params.limit > 0) q.set('limit', String(params.limit))
    const qs = q.toString()
    return request<{
      ok: boolean
      items: NoosphereDecisionCase[]
      total?: number
      stats_by_mount?: Record<string, NoosphereAgreementStats>
    }>(`/noosphere/decision-cases${qs ? `?${qs}` : ''}`)
  },
  resetNoosphereDecisionCases: (params?: { realm?: string; mountId?: string; connectorId?: string }) => {
    const q = new URLSearchParams()
    if (params?.realm) q.set('realm', params.realm)
    if (params?.mountId) q.set('mount_id', params.mountId)
    if (params?.connectorId) q.set('connector_id', params.connectorId)
    const qs = q.toString()
    return request<{ ok: boolean; removed: number }>(`/noosphere/decision-cases${qs ? `?${qs}` : ''}`, {
      method: 'DELETE',
    })
  },
  reevaluateNoospherePreFlight: (
    id: string,
    payload?: {
      mode?: 'llm' | 'local'
      provider_id?: string
      model?: string
      allow_external_llm?: boolean
      refresh_detail?: boolean
    },
  ) =>
    jsonRequest<{ ok: boolean; pack: NoospherePreFlightPack }>(
      `/noosphere/preflight/${encodeURIComponent(id)}/reevaluate`,
      payload || {},
      'POST',
    ),
  getNoosphereDreamRuns: (realmId?: string, limit = 6) => {
    const q = new URLSearchParams()
    if (realmId) q.set('realm_id', realmId)
    q.set('limit', String(limit))
    return request<{
      ok: boolean
      items: NoosphereDreamRun[]
      total: number
      nightly_schedule?: NoosphereNightlyScheduleStatus
    }>(`/noosphere/dream/runs?${q.toString()}`)
  },
  runNoosphereDream: (payload?: { realm_id?: string; trigger?: 'manual' | 'scheduled'; since?: string; warm_briefing?: boolean }) =>
    jsonRequest<{ ok: boolean; run: NoosphereDreamRun }>('/noosphere/dream/run', payload || {}, 'POST'),
  getNoosphereCouncilRuns: (realmId?: string, limit = 15) => {
    const q = new URLSearchParams()
    if (realmId) q.set('realm_id', realmId)
    q.set('limit', String(limit))
    return request<{ ok: boolean; items: NoosphereCouncilRun[]; total: number }>(`/noosphere/council/runs?${q.toString()}`)
  },
  deliberateNoosphereCouncil: (payload: {
    realm_id?: string
    prompt: string
    mode?: 'llm' | 'local'
    allow_external_llm?: boolean
    preflight_id?: string
  }) => jsonRequest<{ ok: boolean; run: NoosphereCouncilRun }>('/noosphere/council/deliberate', payload, 'POST'),
  getNoosphereDecisions: (realmId?: string, status = '') => {
    const q = new URLSearchParams()
    if (realmId) q.set('realm_id', realmId)
    if (status) q.set('status', status)
    return request<NoosphereDecisionsResponse>(`/noosphere/decisions${q.toString() ? `?${q.toString()}` : ''}`)
  },
  createNoosphereDecision: (payload: {
    realm_id?: string
    title: string
    verdict: string
    stance_summary?: string
    ready_script?: string
    linked_principle_ids?: string[]
    linked_entity_ids?: string[]
    council_run_id?: string
    review_days?: number
  }) =>
    jsonRequest<{ ok: boolean; decision: NoosphereDecisionRecord; stats: NoosphereDecisionCalibrationStats }>(
      '/noosphere/decisions',
      payload,
      'POST',
    ),
  calibrateNoosphereDecision: (id: string, payload: { outcome: 'accurate' | 'partial' | 'regret'; lesson?: string }) =>
    jsonRequest<{
      ok: boolean
      decision: NoosphereDecisionRecord
      updated_principles: NoospherePrinciple[]
      stats: NoosphereDecisionCalibrationStats
    }>(`/noosphere/decisions/${encodeURIComponent(id)}/calibrate`, payload, 'POST'),
  getNoosphereSchedule: () => request<{ ok: boolean; schedule: NoosphereScheduleConfig }>('/noosphere/schedule'),
  updateNoosphereSchedule: (cfg: NoosphereScheduleConfig) =>
    jsonRequest<{ ok: boolean; schedule: NoosphereScheduleConfig }>('/noosphere/schedule', cfg, 'PUT'),

  // V4 100× Noosphere Engines
  searchNoosphereGraphRAG: (payload: NoosphereGraphRAGRequest) =>
    jsonRequest<NoosphereGraphRAGResponse>('/noosphere/graphrag', payload, 'POST'),
  getNoosphereEntityPulse: (entityId: string) =>
    request<{ ok: boolean; pulse: NoosphereEntityPulse }>(`/noosphere/entities/${encodeURIComponent(entityId)}/pulse`),
  simulateNoosphereDomino: (payload: NoosphereDominoRequest) =>
    jsonRequest<NoosphereDominoResponse>('/noosphere/domino', payload, 'POST'),
  getNoosphereStandingOrders: (realmId?: string) =>
    request<{ ok: boolean; orders: NoosphereStandingOrder[]; logs: NoosphereReflexRunLog[] }>(
      `/noosphere/standing-orders${realmId ? `?realm_id=${encodeURIComponent(realmId)}` : ''}`,
    ),
  upsertNoosphereStandingOrder: (order: Partial<NoosphereStandingOrder>) =>
    jsonRequest<{ ok: boolean; order: NoosphereStandingOrder }>('/noosphere/standing-orders', order, 'POST'),
  deleteNoosphereStandingOrder: (orderId: string) =>
    request<{ ok: boolean; deleted_id: string }>(`/noosphere/standing-orders/${encodeURIComponent(orderId)}`, {
      method: 'DELETE',
    }),
  runNoosphereStandingOrder: (orderId: string) =>
    jsonRequest<{ ok: boolean; log: NoosphereReflexRunLog }>(
      `/noosphere/standing-orders/${encodeURIComponent(orderId)}/run`,
      {},
      'POST',
    ),
  getNoosphereStyleDNA: (realmId?: string) =>
    request<{ ok: boolean; style_dna: NoosphereStyleDNAProfile }>(
      `/noosphere/style-dna${realmId ? `?realm_id=${encodeURIComponent(realmId)}` : ''}`,
    ),
  draftNoosphereGhostwrite: (payload: NoosphereGhostwriteRequest) =>
    jsonRequest<NoosphereGhostwriteResponse>('/noosphere/ghostwrite', payload, 'POST'),
  getNoosphereSayDoGap: (realmId?: string, days = 14) => {
    const q = new URLSearchParams()
    if (realmId) q.set('realm_id', realmId)
    q.set('days', String(days))
    return request<NoosphereSayDoGapReport>(`/noosphere/say-do-gap?${q.toString()}`)
  },
  getNoosphereWarRoomMissions: (realmId?: string) =>
    request<{ ok: boolean; missions: NoosphereWarRoomMission[] }>(
      `/noosphere/warroom${realmId ? `?realm_id=${encodeURIComponent(realmId)}` : ''}`,
    ),
  launchNoosphereWarRoom: (payload: NoosphereLaunchWarRoomRequest) =>
    jsonRequest<{ ok: boolean; mission: NoosphereWarRoomMission }>('/noosphere/warroom', payload, 'POST'),
  getNoosphereMeetingWhispers: (meetingId?: string) =>
    request<{ ok: boolean; whispers: NoosphereMeetingWhisper[] }>(
      `/noosphere/meeting-copilot${meetingId ? `?meeting_id=${encodeURIComponent(meetingId)}` : ''}`,
    ),
  evaluateNoosphereMeetingUtterance: (payload: {
    meeting_id?: string
    realm_id?: string
    speaker?: string
    text: string
    seconds?: number
  }) => jsonRequest<NoosphereMeetingCoPilotResponse>('/noosphere/meeting-copilot', payload, 'POST'),

  // 识海 · L2 经验知识库、统一混合召回与向量索引
  listNoosphereKnowledge: (params?: {
    realm_id?: string
    project_key?: string
    kind?: string
    status?: string
    q?: string
    limit?: number
  }) => {
    const q = new URLSearchParams()
    if (params?.realm_id) q.set('realm_id', params.realm_id)
    if (params?.project_key) q.set('project_key', params.project_key)
    if (params?.kind) q.set('kind', params.kind)
    if (params?.status) q.set('status', params.status)
    if (params?.q) q.set('q', params.q)
    if (typeof params?.limit === 'number' && params.limit > 0) q.set('limit', String(params.limit))
    const qs = q.toString()
    return request<{ ok: boolean; items: NoosphereKnowledgeItem[]; total: number }>(
      `/noosphere/knowledge${qs ? `?${qs}` : ''}`,
    )
  },
  getNoosphereKnowledge: (id: string) =>
    request<{ ok: boolean; item: NoosphereKnowledgeItem }>(
      `/noosphere/knowledge/${encodeURIComponent(id)}`,
    ),
  upsertNoosphereKnowledge: (payload: NoosphereKnowledgeUpsertRequest) =>
    jsonRequest<{ ok: boolean; item: NoosphereKnowledgeItem }>('/noosphere/knowledge', payload, 'POST'),
  updateNoosphereKnowledge: (id: string, payload: Partial<NoosphereKnowledgeUpsertRequest>) =>
    jsonRequest<{ ok: boolean; item: NoosphereKnowledgeItem }>(
      `/noosphere/knowledge/${encodeURIComponent(id)}`,
      payload,
      'PUT',
    ),
  setNoosphereKnowledgeStatus: (
    id: string,
    payload: { status?: 'active' | 'stale' | 'superseded'; verify?: boolean },
  ) =>
    jsonRequest<{ ok: boolean; item: NoosphereKnowledgeItem }>(
      `/noosphere/knowledge/${encodeURIComponent(id)}/status`,
      payload,
      'POST',
    ),
  deleteNoosphereKnowledge: (id: string) =>
    request<{ ok: boolean; deleted_id: string }>(
      `/noosphere/knowledge/${encodeURIComponent(id)}`,
      { method: 'DELETE' },
    ),
  noosphereRecall: (payload: NoosphereRecallRequest) =>
    jsonRequest<NoosphereRecallResponse>('/noosphere/recall', payload, 'POST'),
  getNoosphereEmbeddingStatus: () =>
    request<NoosphereEmbeddingStatus>('/noosphere/embeddings/status'),
  reindexNoosphereEmbeddings: (payload?: { force?: boolean; realm_id?: string }) =>
    jsonRequest<NoosphereEmbeddingReindexResponse>('/noosphere/embeddings/reindex', payload || {}, 'POST'),

  // 识海 · 化身（Jarvis 语音总调度与桌面悬浮化身控制面）
  getConciergeState: () => request<ConciergeLiveState>('/concierge/state'),
  getConciergeMobileState: (realmId?: string) =>
    request<ConciergeMobileStateSnapshot>(`/concierge/mobile/state${realmId ? `?realm_id=${encodeURIComponent(realmId)}` : ''}`),
  setConciergeMobileListening: (payload: { phase: 'recording' | 'transcribing' | 'idle'; text?: string }) =>
    jsonRequest<{ ok: boolean; state: ConciergeLiveState }>('/concierge/mobile/listening', payload, 'POST'),
  getConciergeTargets: () => request<ConciergeTargetsResponse>('/concierge/targets'),
  getConciergeAgentsMD: () => request<ConciergeAgentsMDResponse>('/concierge/agents-md'),
  saveConciergeAgentsMD: (payload: { mode?: '' | 'init' | 'append_noosphere'; content?: string }) =>
    jsonRequest<ConciergeAgentsMDResponse>('/concierge/agents-md', payload, 'PUT'),
  updateConciergeSettings: (
    patch: Partial<ConciergeSettings> & {
      realm_session_realm_id?: string
      live_duplex_api_key?: string
      clear_live_duplex_api_key?: boolean
    },
  ) =>
    jsonRequest<{ ok: boolean; settings: ConciergeSettings; state: ConciergeLiveState }>('/concierge/settings', patch, 'PUT'),
  getLiveDuplexStatus: () => request<LiveDuplexStatusResponse>('/live/duplex/status'),
  sendConciergeUtterance: (payload: {
    text: string
    source?: string
    realm_id?: string
    auto_route_realm?: boolean
    voice_mode?: boolean
  }) =>
    jsonRequest<ConciergeUtteranceResponse>('/concierge/utterance', payload, 'POST'),
  newConciergeSession: (payload?: {
    prompt?: string
    source?: string
    realm_id?: string
    reset_all?: boolean
  }) =>
    jsonRequest<ConciergeUtteranceResponse>('/concierge/session/new', payload || {}, 'POST'),
  resolveConciergeDecision: (payload: { decision_id: string; action: 'approve' | 'reject' | 'todo'; note?: string }) =>
    jsonRequest<{ ok: boolean; spoken_reply: string; should_speak: boolean; state: ConciergeLiveState }>(
      '/concierge/decisions/resolve',
      payload,
      'POST',
    ),
  dismissConciergeBriefing: (id = '') =>
    jsonRequest<{ ok: boolean; state: ConciergeLiveState }>('/concierge/briefings/dismiss', { id }, 'POST'),
  clearConciergeJobs: () =>
    jsonRequest<{ ok: boolean; state: ConciergeLiveState }>('/concierge/jobs/clear', {}, 'POST'),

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

export interface OfficeCommandCenterSettings {
  enabled: boolean
  session_key: string
  silent: boolean
  oa_only: boolean
  prompt_template?: string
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
  linked_session_key?: string
  source_path?: string
  reminder_at?: string
  reminder_channel?: string
  reminder_target?: string
  reminder_sent_at?: string
  recurrence?: string
  last_decision?: TodoFeedbackDecision | string
  last_decision_note?: string
  last_decision_at?: string
  created_at?: string
  updated_at?: string
}

export type TodoFeedbackDecision = 'accepted' | 'fix_in_execution' | 'out_of_scope'

export interface TodoFeedbackRecord {
  id: string
  todo_id: string
  todo_text: string
  project_key?: string
  linked_session_key?: string
  source_path?: string
  decision: TodoFeedbackDecision | string
  decision_label: string
  reason?: string
  source?: string
  notified_session?: string
  created_at: string
}

export interface TodoFeedbackSubmitRequest {
  decision: TodoFeedbackDecision
  reason?: string
  note?: string
  apply_todo_effect?: boolean
  notify_hub?: boolean
  target_session_key?: string
}

export interface TodoFeedbackSubmitResponse {
  ok: boolean
  feedback: TodoFeedbackRecord
  item: OfficeTodoItem
  notified_session?: string
  notify_error?: string
}

export interface WorkspaceWatchRule {
  id: string
  name?: string
  path: string
  connection_id?: string
  recursive: boolean
  debounce_seconds: number
  ignore_patterns?: string[]
  target_session_key?: string
  project_name?: string
  enabled: boolean
  created_at: string
  updated_at: string
  last_scan_at?: string
  last_event_at?: string
  last_error?: string
}

export interface WorkspaceWatchEvent {
  id: string
  rule_id: string
  rule_name?: string
  path: string
  relative_path: string
  event_type: 'created' | 'modified' | string
  project_name?: string
  sensitivity: 'high' | 'normal' | string
  hit_sensitivity: boolean
  matched_rules?: string[]
  target_session_key?: string
  delivered: boolean
  error?: string
  detected_at: string
}

export interface WorkspaceWatchListResponse {
  items: WorkspaceWatchRule[]
  total: number
  default_session_key?: string
  recent_events?: WorkspaceWatchEvent[]
}

export interface WorkspaceWatchCreateRequest {
  path: string
  name?: string
  connection_id?: string
  recursive?: boolean
  debounce_seconds?: number
  ignore_patterns?: string[]
  target_session_key?: string
  project_name?: string
  enabled?: boolean
}

export interface WorkspaceWatchUpdateRequest {
  name?: string
  path?: string
  connection_id?: string
  recursive?: boolean
  debounce_seconds?: number
  ignore_patterns?: string[]
  target_session_key?: string
  project_name?: string
  enabled?: boolean
}

export interface ProjectGovernanceConfig {
  sensitivity_rules: string[]
  project_sensitivity: Record<string, string>
  project_shared_profiles: Record<string, string[]>
  tag_shared_profiles: Record<string, string[]>
  shared_profile_max_chars: number
  agent_masked?: Record<string, boolean>
  self_hosted_models?: string[]
}

export interface OfficeTodoCreateRequest {
  text: string
  priority?: 'high' | 'medium' | 'low'
  due_date?: string
  owner?: string
  project_key?: string
  note?: string
  linked_session_key?: string
  source_path?: string
  reminder_at?: string
  reminder_channel?: string
  reminder_target?: string
  recurrence?: string
}

export interface OfficeTodoPatchRequest {
  text?: string
  status?: 'open' | 'done'
  priority?: 'high' | 'medium' | 'low'
  due_date?: string
  owner?: string
  project_key?: string
  note?: string
  linked_session_key?: string
  source_path?: string
  reminder_at?: string
  reminder_channel?: string
  reminder_target?: string
  recurrence?: string
}

export type OfficeTodoPatchResponse = OfficeTodoItem & {
  next_item?: OfficeTodoItem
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
  ownership?: 'mine' | 'owed_to_me' | 'others' | string
  track_in_inbox?: boolean
  project_key?: string
  note?: string
  linked_session_key?: string
  source_path?: string
  reminder_at?: string
  reminder_channel?: string
  reminder_target?: string
  reminder_sent_at?: string
  recurrence?: string
  last_decision?: TodoFeedbackDecision | string
  last_decision_note?: string
  last_decision_at?: string
  created_at?: string
  updated_at?: string
}

export type MeetingActionItemPatchResponse = MeetingActionItem & {
  next_item?: MeetingActionItem
}

export interface MeetingActionItemFeedbackRequest {
  meeting_id?: string
  item_id: string
  decision: TodoFeedbackDecision
  reason?: string
  note?: string
  apply_todo_effect?: boolean
  notify_hub?: boolean
  target_session_key?: string
}

export interface MeetingActionItemFeedbackResponse {
  ok: boolean
  feedback: TodoFeedbackRecord
  item: MeetingActionItem
  notified_session?: string
  notify_error?: string
}

export interface MeetingTranscriptSegment {
  id: string
  timestamp: string
  seconds: number
  speaker?: string
  cluster_id?: string
  profile_id?: string
  track?: string
  text: string
  kind?: 'speech' | 'note' | string
  bookmarked?: boolean
}

export interface MeetingTopic {
  timestamp?: string
  title: string
  detail: string
}

export interface MeetingAttachment {
  id: string
  name: string
  media_type: string
  url: string
  size_bytes?: number
  created_at?: string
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
  attachments?: MeetingAttachment[]
  model?: string
  completed?: boolean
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
  sensitive_safe?: boolean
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
  embedding_provider_id?: string
  embedding_model?: string
  effective_embedding_configured?: boolean
  effective_embedding_model?: string
  effective_embedding_provider_name?: string
}

export interface AiProviderTestEmbeddingResponse {
  ok: boolean
  provider_id?: string
  provider_name?: string
  model?: string
  dims?: number
  latency_ms: number
  error?: string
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
  sensitive_safe?: boolean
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
  owner_name?: string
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
  skipped_noop?: boolean
  retry_needed?: boolean
}

export interface MeetingActionItemPatchRequest {
  meeting_id?: string
  item_id: string
  status?: 'open' | 'done'
  text?: string
  owner?: string
  due_date?: string
  priority?: 'high' | 'medium' | 'low'
  ownership?: 'mine' | 'owed_to_me' | 'others'
  track_in_inbox?: boolean
  project_key?: string
  note?: string
  linked_session_key?: string
  source_path?: string
  reminder_at?: string
  reminder_channel?: string
  reminder_target?: string
  recurrence?: string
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
  auto_archive_days?: number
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
  archived_session_count?: number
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
  auto_archive_days?: number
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
  auto_archive_days?: number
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

export interface SelfDeliverable {
  kind: 'session' | 'file' | 'project' | 'bot' | 'proposal' | string
  label: string
  target: string
}

export type SelfDelegationTier = 'l1_private' | 'l2_standard' | 'l3_complex'

export interface SelfDelegationRoute {
  tier: SelfDelegationTier
  label?: string
  agent_id?: string
  provider?: string
  model?: string
  effort?: string
  purpose?: string
}

export interface SelfChannelTags {
  agent_masked: Record<string, boolean>
  self_hosted_models: string[]
}

export interface SelfDelegatedSession {
  key: string
  agent_id: string
  session_id: string
  title: string
  status: string
  updated_at?: string
  tokens?: number
}

export interface SelfRunRecord {
  id: string
  generation: number
  topic_id?: string
  trigger?: string
  started_at: number
  finished_at?: number
  requests: number
  tool?: 'latest' | 'formula' | 'extract' | 'search' | 'recall'
  state: 'running' | 'completed' | 'cancelled' | 'failed' | 'discarded' | 'uncertain'
  summary?: string
  book_id?: string
}

export interface SelfFlow {
  revision: number
  enabled: boolean
  running?: boolean
  last_run?: number
  trigger?: string
  status?: string
  runs?: SelfRunRecord[]
  topics: (Pick<NonNullable<NoosphereSelf['activity']>['topics'][number],
    'id' | 'title' | 'realm_id' | 'user' | 'follow' | 'due' | 'snoozed' | 'research' | 'note' | 'previous' |
    'question' | 'basis' | 'draft' | 'checked_at' | 'aside_only' | 'urgent' | 'deliverables'> & { realm: string; origin: string; contacted: boolean })[]
  released: { id: string; realm_id?: string; realm?: string; title: string; at: number; faded?: boolean }[]
  latest_dream?: SelfDream | null
  latest_postcard?: SelfPostcard | null
  travel_running?: boolean
  travel_dest?: string
}

export interface SelfMessage {
  follow?: boolean
  aside_only?: boolean
  has_correction?: boolean
  cursor: number
  id: string
  topic_id: string
  realm_id: string
  title: string
  body: string
  role: 'assistant' | 'user' | 'receipt'
  reply_to?: string
  origin: string
  created_at: number
  read_at: number
}

export interface StudyArtifact {
  public_query?: string
  references?: { title: string; url: string; fetched_at: number; excerpt_sha256: string; quote: string }[]
  title: string
  kind: 'note' | 'source' | 'experiment' | 'formula' | 'extract'
  method: string
  limits: string
  model: string
  sources: string[]
  evidence: string
  page?: string
  excerpt?: string
  program?: string
  output?: string
  cases?: { input: string; want: string }[]
  results?: string[]
}

export type SelfSense = 'projects' | 'todos' | 'meetings' | 'calendar' | 'tools'

export interface SelfSleepChange {
  kind: 'merge_memories' | 'supersede_memories' | 'merge_principles' | 'merge_knowledge'
  realm_id: string
  keep_id?: string
  keep_title?: string
  absorbed_ids: string[]
  absorbed_titles?: string[]
  reason: string
}

export interface SelfSleepRun {
  id: string
  day: string
  trigger: 'auto' | 'manual'
  started_at: number
  finished_at: number
  summary: string
  memories_before: number
  memories_after: number
  principles_before: number
  principles_after: number
  knowledge_before: number
  knowledge_after: number
  changes?: SelfSleepChange[]
  undone?: boolean
}

export interface SelfDream {
  id: string
  day: string
  created_at: number
  title: string
  scene: string
  whisper?: string
  seeds?: string[]
  topic_idea?: string
  image_url?: string
  image_model?: string
  image_status?: 'ready' | 'skipped' | 'failed'
  kept_as_topic?: boolean
}

export interface SelfPostcard {
  id: string
  day: string
  created_at: number
  destination: string
  country?: string
  weather?: string
  local_time?: string
  happening?: string
  title: string
  note: string
  souvenir?: string
  image_url?: string
  image_model?: string
  image_status?: 'ready' | 'skipped' | 'failed'
  bookmarked?: boolean
  kept_as_topic?: boolean
}

export interface SelfTravelView {
  enabled: boolean
  running: boolean
  current_dest?: string
  last_at?: number
  status?: string
  postcards?: SelfPostcard[]
}

export interface SelfSleepView {
  enabled: boolean
  dream_enabled: boolean
  start_hour: number
  end_hour: number
  running: boolean
  last_day?: string
  last_at?: number
  status?: string
  can_undo_id?: string
  history?: SelfSleepRun[]
  dreams?: SelfDream[]
}

export type SelfApprovalMode = 'read_only' | 'auto' | 'full_access'

export interface NoosphereSelf {
  long_review?: {
    realm_id: string; enabled: boolean; preview: string; ready: boolean; checked_at?: number; seen?: string
    cases: { decided_at: number; title: string; verdict: string; outcome: 'accurate' | 'partial' | 'regret'; lesson?: string }[]
    answer?: { insight: string; earlier: number; later: number; change?: string; goal?: string; question?: string }
  }
  signals?: { ref: string; realm_id: string; source: string; text: string }[]
  books?: { topic_id?: string; id: string; title: string; status: string; created_at: number; sha256: string; kept: boolean }[]
  available_agents?: { id: string; name: string; kind: string; connection_id?: string; status?: string; masked_gateway?: boolean }[]
  channel_tags?: SelfChannelTags
  activity?: {
    running?: boolean
    agent_id?: string
    agent_kind?: string
    agent_name?: string
    agent_provider?: string
    agent_model?: string
    agent_effort?: string
    approval_mode?: SelfApprovalMode
    native_session_active?: boolean
    daily_token_budget?: number
    tokens_used?: number
    delegation_routes?: SelfDelegationRoute[]
    delegated_sessions?: SelfDelegatedSession[]
    senses?: SelfSense[]
    agent_runs?: SelfRunRecord[]
    study?: boolean
    experiments?: boolean
    messaging?: boolean
    quiet_until?: number
    enabled: boolean
    daily_limit: number
    used: number
    moods: number
    last_run?: number
    trigger?: string
    status?: string
    sleep?: SelfSleepView
    travel?: SelfTravelView
    topics: {
      public_query?: string; agent_session?: string; signal_ref?: string; goal_ref?: string; realm_id?: string; follow?: boolean; aside_only?: boolean; correction?: string; feedback_at?: number
      basis?: string; checked_at?: number; previous?: string; question?: string; unchanged?: number; urgent?: boolean; deliverables?: SelfDeliverable[]
      id: string; title: string; user: boolean; note?: string; draft?: string; due?: number; snoozed?: boolean; research?: boolean; page?: string
    }[]
  }
  generation: number
  revision: number
  paused: boolean
  stale: boolean
  realm_ids: string[]
  sources: Record<string, string>
  facts: { source: string; text: string; realm_id?: string; goal_ref?: string }[]
  reflection?: { understanding: string; question: string; model: string }
  model?: string
  preview?: string
}

export type NoosphereSelfAction = { revision: number } & (
  | { action: 'initialize' | 'refresh'; realm_ids: string[]; senses?: SelfSense[] }
  | {
    action: 'set_agent'
    agent_id: string
    agent_provider?: string
    agent_model?: string
    agent_effort?: string
    approval_mode?: SelfApprovalMode | ''
  }
  | { action: 'set_senses'; senses: SelfSense[]; realm_ids?: string[] }
  | { action: 'pause' | 'resume' | 'rotate' }
  | { action: 'reflect'; preview: string }
  | { action: 'preview_review' | 'stop_review'; realm_id: string }
  | { action: 'allow_review' | 'dismiss_review' | 'propose_insight' | 'propose_goal'; realm_id: string; preview: string }
  | { action: 'enable'; preview: string; daily_limit: number; daily_token_budget?: number; unmetered?: true }
  | { action: 'set_budget'; daily_token_budget?: number; daily_limit?: number }
  | { action: 'set_routes'; delegation_routes: SelfDelegationRoute[] }
  | { action: 'set_channel_tags'; agent_masked?: Record<string, boolean>; self_hosted_models?: string[] }
  | { action: 'clear_topics' }
  | { action: 'disable' }
  | { action: 'remember'; topic: string; hours: number; immediate?: boolean; realm_id?: string }
  | { action: 'watch_goal'; goal_ref: string; topic: string; realm_id: string }
  | { action: 'allow_messages' | 'mute_messages' | 'quiet' | 'unquiet' }
  | { action: 'snooze'; topic_id: string; hours: number }
  | { action: 'release' | 'revisit' | 'reopen'; topic_id: string }
  | { action: 'continue'; topic_id: string; message_id: string }
  | { action: 'feedback'; topic_id: string; message_id?: string; feedback: 'follow' | 'unfollow' | 'less' | 'normal' | 'correct' | 'withdraw'; correction?: string }
  | { action: 'allow_study' | 'stop_study' | 'allow_experiments' | 'stop_experiments' }
  | { action: 'research' | 'stop_research'; topic_id: string; page?: string; agent_session?: string }
  | { action: 'search'; topic_id: string; public_query: string }
  | { action: 'allow_agent'; topic_id: string }
  | { action: 'stop_agent'; topic_id: string; agent_session: string }
  | { action: 'keep_artifact' | 'delete_artifact'; artifact_id: string }
  | { action: 'sleep_config'; sleep_enabled?: boolean; dream_enabled?: boolean; sleep_start_hour?: number; sleep_end_hour?: number }
  | { action: 'sleep_now' | 'dream_now' }
  | { action: 'sleep_undo'; sleep_id?: string }
  | { action: 'dream_keep' | 'dream_dismiss' | 'dream_forget'; dream_id: string }
  | { action: 'travel_config'; travel_enabled?: boolean }
  | { action: 'travel_now'; destination?: string }
  | { action: 'travel_bookmark' | 'travel_keep' | 'travel_dismiss' | 'travel_delete'; postcard_id: string }
)

export interface NoosphereIdentity {
  owner_name: string
  tagline?: string
  bio?: string
  voice_style?: string
  core_values?: string[]
  primary_language?: string
  created_at: string
  updated_at: string
}

export interface NoosphereWorkspaceMount {
  label: string
  workspace: string
  connection_id?: string
  project_key?: string
}

export interface NoosphereRealmWorkspaceStatus {
  realm_id: string
  realm_name: string
  slug: string
  workspace: string
  connection_id?: string
  agents_md_path: string
  agents_md?: string
  exists: boolean
  agents_md_exists: boolean
  created_workspace?: boolean
  created_agents_md?: boolean
  managed: boolean
}

export interface NoosphereRealm {
  id: string
  slug: string
  name: string
  subtitle?: string
  description?: string
  accent: 'cobalt' | 'orange' | 'teal' | 'mustard' | 'indigo' | 'slate' | string
  isolation: 'strict' | 'shared' | string
  project_tags?: string[]
  project_names?: string[]
  workspace_mounts?: NoosphereWorkspaceMount[]
  managed_workspace?: string
  managed_connection_id?: string
  auto_inject_capsule: boolean
  auto_assimilate: boolean
  sensitivity?: string
  sort_order: number
  archived?: boolean
  created_at: string
  updated_at: string
}

export interface NoosphereEntity {
  id: string
  realm_id: string
  kind: string
  name: string
  aliases?: string[]
  summary?: string
  status?: string
  importance: number
  is_self?: boolean
  attributes?: Record<string, unknown>
  tags?: string[]
  linked_project?: string
  linked_session_keys?: string[]
  linked_paths?: string[]
  source_ref?: string
  first_seen_at?: string
  last_active_at?: string
  created_at: string
  updated_at: string
}

export interface NoosphereRelation {
  id: string
  realm_id: string
  from_id: string
  to_id: string
  rel: string
  label?: string
  weight: number
  note?: string
  since?: string
  until?: string
  created_at: string
  updated_at: string
}

export interface NoosphereProvenance {
  source_type?: string
  source_id?: string
  source_title?: string
  source_path?: string
  quote?: string
}

export interface NoosphereMemory {
  id: string
  realm_id: string
  kind: string
  title: string
  content: string
  impact: 'high' | 'medium' | 'low' | string
  status?: 'active' | 'superseded' | 'resolved' | string
  supersedes_id?: string
  superseded_by_id?: string
  superseded_reason?: string
  occurred_at: string
  scheduled_date?: string
  time_range?: string
  time_blocking?: boolean
  entity_ids?: string[]
  tags?: string[]
  provenance?: NoosphereProvenance
  pinned?: boolean
  created_at: string
  updated_at: string
}

export interface NoospherePrinciple {
  id: string
  realm_id?: string
  category: 'redline' | 'heuristic' | 'boundary' | 'voice' | 'value' | string
  title: string
  statement: string
  rationale?: string
  confidence: number
  evidence_count: number
  evidence_memory_ids?: string[]
  tags?: string[]
  active: boolean
  created_at: string
  updated_at: string
}

export interface NoosphereProposal {
  id: string
  realm_id: string
  kind: 'entity' | 'relation' | 'memory' | 'principle' | 'project_binding' | string
  status: 'pending' | 'accepted' | 'dismissed' | string
  title: string
  summary: string
  confidence: number
  dedupe_key?: string
  payload?: Record<string, unknown>
  provenance?: NoosphereProvenance
  created_at: string
  resolved_at?: string
}

export interface NoosphereLiveSessionLink {
  key: string
  agent_id: string
  session_id: string
  title: string
  status: string
  project_name?: string
  updated_at: string
}

export interface NoosphereLiveTodoLink {
  id: string
  source: 'personal' | 'meeting'
  meeting_id?: string
  meeting_title?: string
  text: string
  priority: string
  due_date?: string
  owner?: string
  project_key?: string
  note?: string
  linked_session_key?: string
  source_path?: string
  last_decision?: string
}

export interface NoosphereMeta {
  last_assimilated_at?: string
  last_auto_run_at?: string
  last_imported_at?: string
  last_dreamed_at?: string
  last_morning_brief_at?: string
  last_evening_brief_at?: string
  total_confirmed: number
  total_dismissed: number
}

export interface NoosphereOverviewStats {
  realm_count: number
  entity_count: number
  relation_count: number
  memory_count: number
  principle_count: number
  pending_proposals: number
  live_session_count: number
  open_todo_count: number
  sync_score: number
  realm_vitality?: Record<string, number>
  real_calibration_rate?: number
  calibrated_decisions?: number
  due_decision_count?: number
  pending_preflight_count?: number
  open_loop_count?: number
  unread_self_messages?: number
  self_draft_count?: number
  self_latest_thought_at?: number
}

export interface NoosphereCrossRealmScheduleHint {
  source: 'realm_memory' | 'todo' | 'meeting_action' | string
  realm_id?: string
  realm_name?: string
  accent?: string
  title: string
  date_label?: string
  scheduled_date?: string
  time_range?: string
  priority?: string
}

export interface NoosphereScheduleRadarResponse {
  ok: boolean
  realm_id?: string
  days: number
  items: NoosphereCrossRealmScheduleHint[]
  generated_at: string
}

export interface NoosphereOverviewResponse {
  ok: boolean
  active_realm_id: string
  identity: NoosphereIdentity
  meta: NoosphereMeta
  realms: NoosphereRealm[]
  entities: NoosphereEntity[]
  relations: NoosphereRelation[]
  memories: NoosphereMemory[]
  principles: NoospherePrinciple[]
  proposals: NoosphereProposal[]
  live_sessions: NoosphereLiveSessionLink[]
  live_todos: NoosphereLiveTodoLink[]
  cross_realm_conflicts?: NoosphereCrossRealmScheduleHint[]
  mounts?: NoosphereToolMount[]
  connectors_count?: number
  preflight_packs?: NoospherePreFlightPack[]
  vault_checksum?: string
  stats: NoosphereOverviewStats
  generated_at: string
}

export interface NoosphereSessionContext {
  ok: boolean
  session_key?: string
  status: 'pending' | 'injected' | 'disabled' | 'none'
  matched: boolean
  realm_id?: string
  realm_name?: string
  isolation?: string
  auto_inject_capsule: boolean
  disabled_by_user?: boolean
  command_id?: string
  char_count?: number
  principle_count?: number
  entity_count?: number
  memory_count?: number
  injected_at?: string
}

export interface NoosphereCapsuleResponse {
  ok: boolean
  realm_id?: string
  realm_name?: string
  isolation?: string
  text: string
  char_count: number
  principle_count: number
  entity_count: number
  relation_count?: number
  memory_count: number
  section_chars?: Record<string, number>
}

export interface NoosphereAssimilateResponse {
  ok: boolean
  realm_id?: string
  created_proposals: number
  skipped_existing: number
  scanned_feedbacks: number
  scanned_meetings: number
  scanned_sessions: number
  proposals: NoosphereProposal[]
  assimilated_at: string
}

export interface NoosphereMirrorRequest {
  realm_id?: string
  prompt: string
  mode?: 'llm' | 'local'
  save_as_memory?: boolean
  allow_external_llm?: boolean
}

export interface NoosphereMirrorResponse {
  ok: boolean
  mode: 'llm' | 'local' | string
  llm_configured: boolean
  model?: string
  realm_id?: string
  realm_name?: string
  answer: string
  matched_principles: NoospherePrinciple[]
  matched_entities: NoosphereEntity[]
  matched_memories: NoosphereMemory[]
  capsule_prompt: string
  saved_memory?: NoosphereMemory
  security_channel?: 'local_only' | 'masked_gateway' | 'external_unmasked' | string
  security_blocked_external?: boolean
  security_warning?: string
}

export interface NoosphereCaptureRequest {
  id?: string
  realm_id?: string
  kind?: string
  title?: string
  content: string
  impact?: string
  occurred_at?: string
  scheduled_date?: string
  time_range?: string
  time_blocking?: boolean
  tags?: string[]
  entity_ids?: string[]
  pinned?: boolean
}

export interface NoosphereVaultSnapshot {
  schema: string
  exported_at: string
  checksum: string
  identity: NoosphereIdentity
  realms: NoosphereRealm[]
  entities: NoosphereEntity[]
  relations: NoosphereRelation[]
  memories: NoosphereMemory[]
  principles: NoospherePrinciple[]
  meta: NoosphereMeta
}

export interface ConciergeSettings {
  skin: 'orb' | 'bot' | string
  voice_policy: 'remote_voice_only' | 'always' | 'muted' | string
  tts_voice: 'male' | 'female' | string
  tts_rate: number
  l1_auto_execute: boolean
  l2_auto_draft: boolean
  l3_always_confirm: boolean
  route_remote_to_concierge: boolean
  avatar_enabled: boolean
  voiceprint_gate_enabled?: boolean
  owner_voiceprint_id?: string
  owner_voiceprint_name?: string
  bound_project_key?: string
  bound_project_name?: string
  bound_workspace?: string
  bound_connection_id?: string
  bound_agent_id?: string
  bound_model?: string
  bound_provider?: string
  bound_effort?: string
  steward_session_key?: string
  steward_session_title?: string
  active_realm_id?: string
  realm_session_keys?: Record<string, string>
  realm_session_titles?: Record<string, string>
  live_duplex_enabled?: boolean
  live_duplex_model?: string
  live_duplex_voice?: string
  live_duplex_thinking_level?: 'low' | 'medium' | 'high' | string
  live_duplex_screen_vision?: boolean
  live_duplex_google_search?: boolean
  live_duplex_provider_id?: string
  live_duplex_base_url?: string
  live_duplex_api_key_set?: boolean
  live_duplex_masked_key?: string
}

export interface LiveDuplexStatusResponse {
  ok: boolean
  ready: boolean
  key_source: string
  model: string
  voice: string
  thinking_level: string
  screen_vision: boolean
  google_search: boolean
  provider_id: string
  available_models: string[]
  available_voices: string[]
  gemini_providers?: Array<{ id: string; name: string; base_url?: string; enabled: boolean }>
}

export interface ConciergeTargetsResponse {
  ok: boolean
  projects: Array<{ key: string; name: string; workspace?: string; connection_id?: string; tags?: string[] }>
  agents: Array<{ id: string; name: string; kind: string; connection_id?: string; status?: string }>
}

export interface ConciergeAgentsMDResponse {
  ok: boolean
  bound: boolean
  workspace?: string
  connection_id?: string
  path?: string
  exists: boolean
  has_noosphere_section: boolean
  content: string
  recommended_section: string
  default_template: string
}

export interface ConciergeJob {
  id: string
  title: string
  prompt?: string
  realm_id?: string
  realm_name?: string
  realm_accent?: string
  target_kind: string
  target_name?: string
  agent_id?: string
  session_id?: string
  session_key?: string
  watch_id?: string
  bot_id?: string
  autonomy_level: string
  channel_tag?: string
  status: 'running' | 'completed' | 'failed' | 'waiting_approval' | 'canceled' | string
  brief_summary?: string
  error?: string
  created_at: string
  updated_at: string
  completed_at?: string
}

export interface ConciergeDecision {
  id: string
  source: 'agent_approval' | 'concierge_l3' | string
  level: string
  title: string
  summary: string
  detail?: string
  realm_id?: string
  realm_name?: string
  agent_id?: string
  session_id?: string
  session_key?: string
  approval_id?: string
  created_at: string
}

export interface ConciergeBriefing {
  id: string
  kind: string
  job_id?: string
  realm_id?: string
  realm_name?: string
  realm_accent?: string
  session_key?: string
  title: string
  summary: string
  spoken_text?: string
  should_speak: boolean
  dismissed?: boolean
  created_at: string
}

export interface ConciergeProgressCue {
  id: string
  turn_id?: string
  watch_id?: string
  seq: number
  stage: string
  text: string
  should_speak: boolean
  mobile_should_speak?: boolean
  source: string
  created_at: string
}

export interface ConciergeLiveState {
  avatar_state: 'idle' | 'listening' | 'working' | 'approval' | 'briefing' | string
  listening_text?: string
  listening_phase?: string
  last_user_text?: string
  last_reply?: {
    id: string
    text: string
    should_speak: boolean
    mobile_should_speak?: boolean
    source: string
    actions_count: number
    created_at: string
  }
  progress_cue?: ConciergeProgressCue | null
  settings: ConciergeSettings
  active_jobs: ConciergeJob[]
  recent_jobs: ConciergeJob[]
  pending_decisions: ConciergeDecision[]
  briefings: ConciergeBriefing[]
  counts: {
    active_jobs: number
    pending_decisions: number
    unread_briefings: number
  }
  meeting_silent: boolean
  bound_mode?: boolean
  steward_busy?: boolean
  steward_session_key?: string
  steward_session_title?: string
  active_realm_id?: string
  realm_session_keys?: Record<string, string>
  realm_session_titles?: Record<string, string>
  last_routed_realm_id?: string
  last_routed_realm_name?: string
  last_routing_source?: string
  updated_at: string
}

export interface ConciergeUtteranceResponse {
  ok: boolean
  spoken_reply: string
  should_speak: boolean
  routed_realm_id?: string
  routed_realm_name?: string
  routing_source?: 'decision_model' | 'explicit' | 'heuristic' | 'default' | string
  routing_confidence?: number
  dispatched_jobs?: ConciergeJob[]
  pending_decisions?: ConciergeDecision[]
  state: ConciergeLiveState
}

export interface NoosphereScheduleConfig {
  dream_hour: number
  dream_minute: number
  morning_hour: number
  morning_minute: number
  evening_hour: number
  evening_minute: number
  enable_dreamer: boolean
  enable_briefings: boolean
  enable_sensory: boolean
  im_bridge_enabled?: boolean
  im_bridge_channel?: string
  im_push_briefings?: boolean
  im_push_l3?: boolean
}

export interface NoosphereOpenLoop {
  id: string
  realm_id: string
  category: 'owed_to_me' | 'my_commitments' | 'stalled_loops' | 'delegated_loops'
  tracking_mode?: 'active' | 'delegated'
  title: string
  counterparty?: string
  due_date?: string
  overdue_days?: number
  stalled_days?: number
  status_label: string
  severity: 'high' | 'medium' | 'low'
  source: 'meeting' | 'personal_todo' | 'memory' | 'entity'
  source_id?: string
  meeting_id?: string
  meeting_title?: string
  entity_id?: string
  entity_name?: string
  project_key?: string
  context?: string
  draft_nudge?: string
  created_at?: string
}

export interface NoosphereEntityGravityAlert {
  entity_id: string
  entity_name: string
  severity: 'overdue' | 'due_soon' | 'stalled'
  badge_text: string
  loop_id: string
  overdue_days?: number
}

export interface NoosphereOpenLoopsResponse {
  ok: boolean
  realm_id: string
  owed_to_me: NoosphereOpenLoop[]
  my_commitments: NoosphereOpenLoop[]
  stalled_loops: NoosphereOpenLoop[]
  delegated_loops?: NoosphereOpenLoop[]
  counts: {
    owed_to_me: number
    my_commitments: number
    stalled_loops: number
    delegated_loops?: number
    total: number
  }
  entity_alerts: Record<string, NoosphereEntityGravityAlert>
  generated_at: string
}

export interface NoosphereResolveLoopResponse {
  ok: boolean
  loop_id: string
  action: string
  draft_nudge?: string
  closed?: boolean
  loop?: NoosphereOpenLoop
  message?: string
}

export interface NoosphereBriefingBullet {
  label: string
  detail: string
  entity_id?: string
  severity?: 'high' | 'medium' | 'normal'
}

export interface NoosphereBattleBriefing {
  id: string
  realm_id: string
  realm_name?: string
  kind: 'pre_meeting' | 'morning' | 'evening'
  title: string
  subtitle?: string
  summary: string
  topic?: string
  participants?: string[]
  key_people: NoosphereBriefingBullet[]
  open_loops: NoosphereBriefingBullet[]
  redlines: NoosphereBriefingBullet[]
  opening_script?: string
  recommended_actions: string[]
  source?: 'auto' | 'session_published' | string
  source_session_key?: string
  security_channel?: string
  generated_at: string
  broadcasted?: boolean
}

export interface NoosphereDecisionOptionSpec {
  id: string
  label: string
  style?: 'primary' | 'danger' | 'secondary' | 'ghost' | string
  high_risk?: boolean
  requires_input?: boolean
  supports_input?: boolean
  default_input?: string
  input_placeholder?: string
  no_external_exec?: boolean
  exec_payload?: Record<string, unknown>
}

export interface NoosphereConnectorSubtype {
  id: string
  name: string
  actions?: NoosphereDecisionOptionSpec[]
}

export interface NoosphereConnectorResource {
  id: string
  name: string
  description?: string
  kind?: string
  subtypes?: NoosphereConnectorSubtype[]
  meta?: Record<string, unknown>
}

export interface NoosphereConnectorInfo {
  id: string
  name: string
  description?: string
  icon?: string
  available: boolean
  unavailable_reason?: string
  resources: NoosphereConnectorResource[]
}

export interface NoosphereAgreementStats {
  total: number
  agreed: number
  overridden: number
  agreement_rate: number
  consecutive_agreed: number
  ready_for_auto: boolean
  last_decided_at?: string
}

export interface NoosphereToolMount {
  id: string
  realm_id: string
  connector_id: string
  connector_name?: string
  resource_id: string
  resource_name?: string
  subtype_id?: string
  subtype_name?: string
  enabled: boolean
  reasoning_tier: 'fast' | 'flagship' | string
  escalate_to_flagship: boolean
  autonomy_mode: 'manual' | 'auto_high_confidence' | string
  auto_min_confidence: number
  notify_im: boolean
  im_channel?: string
  playbook_hint?: string
  stats?: NoosphereAgreementStats
  subtype_stats?: Record<string, NoosphereAgreementStats>
  created_at?: string
  updated_at?: string
}

export interface NoosphereDecisionCase {
  id: string
  realm_id: string
  mount_id?: string
  connector_id?: string
  connector_name?: string
  resource_id?: string
  resource_name?: string
  subtype_id?: string
  subtype_name?: string
  ticket_id?: string
  item_id?: string
  item_title: string
  item_summary?: string
  detail_fields?: Record<string, string>
  brain_option_id?: string
  brain_option_label?: string
  brain_confidence?: number
  brain_reason?: string
  user_option_id: string
  user_option_label?: string
  user_input?: string
  user_reason?: string
  agreed: boolean
  auto_executed?: boolean
  created_at: string
}

export interface NoosphereFormFieldSpec {
  key: string
  label?: string
  kind?: 'select' | string
  selector?: string
  options: string[]
  current_value?: string
  required?: boolean
  placeholder?: string
}

export interface NoospherePreFlightActRequest {
  option_id?: string
  user_input?: string
  form_values?: Record<string, string>
  user_reason?: string
  action?: 'approve' | 'reject' | 'defer' | 'wait' | 'dispatch_fix' | 'escalate_council' | 'dismiss' | string
  note?: string
  retry_only?: boolean
}

export interface NoospherePreFlightPack {
  id: string
  realm_id: string
  source: 'oa_sentinel' | 'web_sentinel' | 'session_approval' | 'gitlab_ci' | 'im_bridge' | 'bastion_ssh' | 'todos' | 'meetings' | 'learning_radar' | 'workspace_watch' | 'session_error' | 'manual' | string
  autonomy_level: 'L2' | 'L3'
  status: 'pending' | 'approved' | 'rejected' | 'dispatched' | 'escalated' | 'dismissed' | 'resolved' | 'auto_reconciled' | string
  title: string
  summary: string
  triggered_redlines?: string[]
  matched_principles?: string[]
  matched_entity_ids?: string[]
  matched_entity_names?: string[]
  precedent_summary?: string
  scope_relevance?: 'owned' | 'related' | 'out_of_scope' | string
  confidence?: number
  evaluation_mode?: 'decision_model' | 'flagship' | 'llm' | 'local' | string
  evaluation_model?: string
  evaluation_note?: string
  security_channel?: string
  security_blocked_external?: boolean
  recommendation: string
  recommended_action: 'approve' | 'reject' | 'wait' | 'review' | 'dispatch_fix' | 'escalate_council' | 'dismiss' | string
  wait_condition?: string
  draft_reason?: string
  project_name?: string
  workspace?: string
  session_key?: string
  approval_id?: string
  approval_tool?: string
  created_at: string
  resolved_at?: string
  resolution_note?: string
  // Generic Tool Connector & Decision Ticket fields
  mount_id?: string
  connector_id?: string
  connector_name?: string
  resource_id?: string
  resource_name?: string
  subtype_id?: string
  subtype_name?: string
  source_url?: string
  item_id?: string
  detail_fields?: Record<string, string>
  form_fields?: NoosphereFormFieldSpec[]
  detail_body?: string
  detail_refreshed_at?: string
  detail_refresh_note?: string
  screenshot_url?: string
  options?: NoosphereDecisionOptionSpec[]
  recommended_option_id?: string
  recommended_option_label?: string
  reasoning_tier?: 'fast' | 'flagship' | 'escalated' | 'local' | string
  draft_input?: string
  draft_form_values?: Record<string, string>
  agreement_stats?: NoosphereAgreementStats
  chosen_option_id?: string
  chosen_option_label?: string
  user_input?: string
  form_values?: Record<string, string>
  user_reason?: string
  agreed_with_brain?: boolean
  auto_executed?: boolean
  timing_drift?: boolean
  user_deferred_at?: string
  user_deferred_reason?: string
  defer_count?: number
  execution_status?: '' | 'pending' | 'running' | 'succeeded' | 'failed' | 'skipped' | string
  execution_detail?: string
  execution_error?: string
  execution_error_code?: string
  execution_screenshot_url?: string
}

export interface NoosphereNightlyScheduleStatus {
  exists: boolean
  enabled: boolean
  schedule_id?: string
  name?: string
  realm_id?: string
  realm_name?: string
  agent_id?: string
  session_id?: string
  session_key?: string
  daily_time?: string
  timezone?: string
  last_run_at?: string
  next_run_at?: string
  last_status?: string
}

export interface NoosphereDreamRun {
  id: string
  realm_id: string
  trigger: 'scheduled' | 'manual'
  scanned_sessions: number
  scanned_meetings: number
  scanned_feedbacks: number
  created_proposals: number
  latent_relations_found: number
  principle_conflicts_found: number
  briefing_warmed: boolean
  highlights: string[]
  proposals: NoosphereProposal[]
  ran_at: string
}

export interface NoosphereCouncilSeat {
  role: 'guardian' | 'pragmatist' | 'devil_advocate'
  title: string
  stance: string
  accent: 'orange' | 'cobalt' | 'amber'
  points: string[]
  cited_principles?: string[]
  cited_entities?: string[]
  risk_score?: number
}

export interface NoosphereCouncilMatrix {
  verdict: string
  alignment_score: number
  checklist: string[]
  ready_script: string
  recommended_review_days: number
  key_risks?: string[]
}

export interface NoosphereCouncilRun {
  id: string
  realm_id: string
  realm_name?: string
  prompt: string
  mode: 'llm' | 'local'
  model?: string
  security_channel?: string
  security_blocked_external?: boolean
  security_warning?: string
  duration_ms: number
  seats: NoosphereCouncilSeat[]
  matrix: NoosphereCouncilMatrix
  matched_principles: NoospherePrinciple[]
  matched_entities: NoosphereEntity[]
  matched_memories: NoosphereMemory[]
  decision_id?: string
  created_at: string
}

export interface NoosphereConfidenceSnapshot {
  timestamp: string
  confidence: number
  decision_id?: string
  outcome?: string
  delta?: number
}

export interface NoosphereDecisionRecord {
  id: string
  realm_id: string
  title: string
  verdict: string
  stance_summary?: string
  ready_script?: string
  linked_principle_ids?: string[]
  linked_principle_titles?: string[]
  linked_entity_ids?: string[]
  linked_entity_names?: string[]
  council_run_id?: string
  memory_id?: string
  review_days: number
  decided_at: string
  review_due_at: string
  outcome: 'pending' | 'accurate' | 'partial' | 'regret'
  lesson?: string
  calibrated_at?: string
  confidence_deltas?: Record<string, number>
}

export interface NoospherePrincipleEvolution {
  principle_id: string
  title: string
  category: string
  current_confidence: number
  initial_confidence: number
  delta: number
  verified_count: number
  points: NoosphereConfidenceSnapshot[]
}

export interface NoosphereDecisionCalibrationStats {
  total_decisions: number
  calibrated_count: number
  pending_due_count: number
  accurate_count: number
  partial_count: number
  regret_count: number
  accuracy_rate: number
  has_real_calibration: boolean
  evolution: NoospherePrincipleEvolution[]
}

export interface NoosphereDecisionsResponse {
  ok: boolean
  realm_id: string
  items: NoosphereDecisionRecord[]
  due: NoosphereDecisionRecord[]
  stats: NoosphereDecisionCalibrationStats
}

export interface ConciergeMobileStateSnapshot {
  ok: boolean
  active_realm_id: string
  realms: NoosphereRealm[]
  state: ConciergeLiveState
  preflight_packs: NoospherePreFlightPack[]
  battle_briefs: NoosphereBattleBriefing[]
  due_decisions: NoosphereDecisionRecord[]
  top_loops: NoosphereOpenLoop[]
  loop_counts: {
    owed_to_me: number
    my_commitments: number
    stalled_loops: number
    total: number
  }
  decision_stats: NoosphereDecisionCalibrationStats
  generated_at: string
}

// ==================== V4 100× Noosphere Interfaces ====================

export interface NoosphereGraphRAGRequest {
  realm_id?: string
  query: string
  max_hops?: number
  limit?: number
}

export interface NoosphereGraphRAGEntityHit {
  entity: NoosphereEntity
  score: number
  hop: number
  reasons?: string[]
  via_names?: string[]
}

export interface NoosphereGraphRAGMemoryHit {
  memory: NoosphereMemory
  score: number
  reason?: string
}

export interface NoosphereGraphRAGResponse {
  ok: boolean
  realm_id: string
  query: string
  tokens: string[]
  entities: NoosphereGraphRAGEntityHit[]
  memories: NoosphereGraphRAGMemoryHit[]
  principles: NoospherePrinciple[]
  decisions: NoosphereDecisionRecord[]
  relations: NoosphereRelation[]
  summary: string
}

export interface NoosphereEntityTimelineItem {
  date: string
  kind: 'decision' | 'memory' | 'meeting' | 'loop'
  title: string
  detail?: string
  status?: string
}

export interface NoosphereEntityPulse {
  entity_id: string
  entity_name: string
  entity_kind: string
  reliability_score: number
  has_reliability_evidence: boolean
  temperature: 'hot' | 'warm' | 'cool' | 'silent'
  days_since_last_touch: number
  owed_to_me_count: number
  overdue_count: number
  i_owe_count: number
  recent_meetings_count: number
  related_decisions_count: number
  related_sessions_count: number
  risk_tag?: string
  relationship_hint: string
  timeline: NoosphereEntityTimelineItem[]
  computed_at: string
}

export interface NoosphereDominoRequest {
  entity_id: string
  scenario?: string
  realm_id?: string
  max_hops?: number
}

export interface NoosphereDominoWaveNode {
  entity_id: string
  entity_name: string
  entity_kind: string
  hop: number
  severity: 'critical' | 'high' | 'medium'
  risk_score: number
  path_labels: string[]
  impact_reason: string
  open_loops?: number
}

export interface NoosphereDominoResponse {
  ok: boolean
  source_entity_id: string
  source_entity_name: string
  scenario: string
  blast_radius_count: number
  impacted_entity_ids: string[]
  impacted_edge_ids: string[]
  waves: NoosphereDominoWaveNode[]
  triggered_redlines: string[]
  notify_people: string[]
  mitigation_playbook: string[]
  heads_up_script: string
  simulated_at: string
}

export interface NoosphereStandingOrder {
  id: string
  realm_id: string
  name: string
  description: string
  trigger_type: 'oa_sentinel' | 'gitlab_ci' | 'session_error' | 'loop_overdue' | 'schedule' | 'meeting_redline'
  match_keywords?: string[]
  overdue_min_days?: number
  schedule_cron?: string
  autonomy_level: 'L1' | 'L2' | 'L3'
  action_kind: 'preflight_and_push_im' | 'draft_nudge' | 'dispatch_agent' | 'weekly_saydo_digest' | 'push_im_alert'
  action_template?: string
  push_im: boolean
  im_channel?: string
  enabled: boolean
  built_in?: boolean
  run_count: number
  last_triggered_at?: string
  last_outcome?: string
  created_at: string
  updated_at: string
}

export interface NoosphereReflexRunLog {
  id: string
  order_id: string
  order_name: string
  realm_id: string
  trigger_type: string
  trigger_summary: string
  autonomy_level: string
  action_kind: string
  status: string
  matched_redlines?: string[]
  output_summary: string
  im_pushed?: boolean
  ran_at: string
}

export interface NoosphereAudienceToneProfile {
  role: 'leadership' | 'vendor' | 'team' | 'peer'
  label: string
  summary: string
  opening_hint: string
  closing_hint: string
  sample_count: number
}

export interface NoosphereVoiceSample {
  id: string
  realm_id: string
  target_entity_id?: string
  target_name?: string
  audience_role: 'familiar' | 'leadership' | 'vendor' | 'team' | 'peer' | string
  channel?: string
  sample_text: string
  note?: string
  created_at: string
}

export interface NoosphereStyleDNAProfile {
  realm_id: string
  owner_name: string
  core_style: string
  avg_sentence_chars: number
  signature_phrases: string[]
  forbidden_cliches: string[]
  sampled_utterances: number
  sampled_decisions: number
  voice_samples?: NoosphereVoiceSample[]
  audience_profiles: NoosphereAudienceToneProfile[]
  updated_at: string
}

export interface NoosphereGhostwriteRequest {
  realm_id?: string
  target_entity_id?: string
  target_name?: string
  audience_role?: 'auto' | 'familiar' | 'leadership' | 'vendor' | 'team' | 'peer'
  intent: string
  channel?: 'wechat' | 'dingtalk' | 'email' | 'meeting'
  push_im?: boolean
  allow_external_llm?: boolean
}

export interface NoosphereGhostwriteVariant {
  tone: 'crisp' | 'diplomatic' | 'firm'
  label: string
  content: string
}

export interface NoosphereGhostwriteResponse {
  ok: boolean
  target_name?: string
  inferred_role: string
  role_label: string
  context_signals: string[]
  triggered_redlines?: string[]
  matched_samples?: NoosphereVoiceSample[]
  variants: NoosphereGhostwriteVariant[]
  style_notes: string
  im_pushed?: boolean
  im_push_message?: string
  security_channel?: string
  generated_at: string
}

export interface NoosphereAttentionSlice {
  category: string
  label: string
  count: number
  percent: number
  accent: 'cobalt' | 'orange' | 'mustard' | 'teal'
}

export interface NoosphereSayDoGapItem {
  id: string
  severity: 'high' | 'medium' | 'low'
  principle_or_goal: string
  actual_behavior: string
  evidence_summary: string
  recommended_reflex: string
  suggested_order_name?: string
  suggested_trigger_type?: NoosphereStandingOrder['trigger_type']
}

export interface NoosphereSayDoGapReport {
  ok: boolean
  realm_id: string
  window_days: number
  alignment_score: number
  scanned_sessions: number
  scanned_meetings: number
  scanned_decisions: number
  scanned_loops: number
  attention_breakdown: NoosphereAttentionSlice[]
  gaps: NoosphereSayDoGapItem[]
  wins: string[]
  executive_summary: string
  generated_at: string
}

export interface NoosphereWarRoomTrack {
  id: string
  role: 'graphrag' | 'risk_domino' | 'agent_delegate' | 'executive_synthesis'
  title: string
  status: 'pending' | 'running' | 'completed' | 'failed'
  summary?: string
  session_key?: string
  agent_id?: string
  started_at?: string
  completed_at?: string
}

export interface NoosphereWarRoomMission {
  id: string
  realm_id: string
  objective: string
  status: 'running' | 'synthesized' | 'failed'
  tracks: NoosphereWarRoomTrack[]
  executive_brief?: string
  spoken_summary?: string
  opening_script?: string
  key_risks?: string[]
  recommended_moves?: string[]
  matched_entities?: string[]
  triggered_redlines?: string[]
  created_at: string
  updated_at: string
}

export interface NoosphereLaunchWarRoomRequest {
  realm_id?: string
  objective: string
  auto_dispatch?: boolean
  broadcast_avatar?: boolean
  push_im?: boolean
}

export interface NoosphereMeetingWhisper {
  id: string
  meeting_id?: string
  realm_id: string
  seconds: number
  speaker?: string
  kind: 'redline_alert' | 'commitment_detected' | 'speaker_dossier' | 'entity_context'
  severity: 'high' | 'medium' | 'info'
  headline: string
  detail: string
  matched_entities?: string[]
  triggered_redlines?: string[]
  detected_commitment?: string
  reliability_score?: number
  created_at: string
}

export interface NoosphereMeetingCoPilotResponse {
  ok: boolean
  whispers: NoosphereMeetingWhisper[]
}

export type NoosphereKnowledgeKind =
  | 'experience'
  | 'pattern'
  | 'guide'
  | 'project_rule'
  | 'reference'

export type NoosphereKnowledgeStatus = 'active' | 'stale' | 'superseded'

export interface NoosphereKnowledgeItem {
  id: string
  realm_id: string
  project_key?: string
  topic_key?: string
  kind: NoosphereKnowledgeKind | string
  title: string
  l0_summary: string
  l1_overview?: string
  body: string
  tags?: string[]
  status: NoosphereKnowledgeStatus | string
  supersedes_id?: string
  superseded_by_id?: string
  source_ref?: string
  verified_at: string
  created_at: string
  updated_at: string
}

export interface NoosphereKnowledgeUpsertRequest {
  id?: string
  realm_id?: string
  project_key?: string
  topic_key?: string
  kind?: NoosphereKnowledgeKind | string
  title: string
  l0_summary: string
  l1_overview?: string
  body: string
  tags?: string[]
  status?: NoosphereKnowledgeStatus | string
  supersedes_id?: string
  source_ref?: string
}

export interface NoosphereRecallRequest {
  query: string
  realm_id?: string
  project_key?: string
  workspace?: string
  layer?: 'all' | 'l1' | 'l2'
  detail?: 'l0' | 'l1' | 'full'
  include_stale?: boolean
  limit?: number
}

export interface NoosphereRecallHit {
  id: string
  item_type: 'entity' | 'memory' | 'principle' | 'knowledge' | string
  layer: 'l1' | 'l2' | string
  kind: string
  realm_id: string
  project_key?: string
  topic_key?: string
  title: string
  l0_summary: string
  l1_overview?: string
  body?: string
  tags?: string[]
  status: string
  verified_at?: string
  updated_at: string
  score: number
  match_reasons?: string[]
}

export interface NoosphereRecallResponse {
  ok: boolean
  query: string
  realm_id?: string
  project_key?: string
  mode: string
  embedding_model?: string
  hits: NoosphereRecallHit[]
  summary?: string
}

export interface NoosphereEmbeddingStatus {
  ok: boolean
  configured: boolean
  provider_name?: string
  model?: string
  dims?: number
  indexed_total: number
  expected_total: number
  by_type?: Record<string, number>
  reindexing: boolean
  last_error?: string
}

export interface NoosphereEmbeddingReindexResponse {
  ok: boolean
  indexed: number
  skipped: number
  failed: number
  model?: string
  dims?: number
  status?: NoosphereEmbeddingStatus
}

export interface ShareInboxFile {
  id: string
  name: string
  media_type: string
  size: number
  is_image: boolean
  from_archive?: boolean
  archive_name?: string
  source_path?: string
  url: string
}

export interface ShareInboxItem {
  id: string
  source_app: string
  title?: string
  description?: string
  text?: string
  url?: string
  html?: string
  extracted_text?: string
  files: ShareInboxFile[]
  available_formats?: string[]
  status: 'pending' | 'routed' | 'dismissed' | string
  routed_target?: string
  created_at: string
  updated_at: string
}

export interface ShareInboxNotice {
  id: string
  kind: string
  source_app?: string
  title: string
  message: string
  repaired: boolean
  killed_pids?: number[]
  created_at: string
}

export interface ShareTargetStatus {
  platform: string
  supported: boolean
  registered: boolean
  package_full_name?: string
  executable_path?: string
  manifest_path?: string
  endpoint_file?: string
  message?: string
}

export type ApiClient = typeof api
