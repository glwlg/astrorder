export type CaptureMode = 'dom' | 'list' | 'xhr'

export type ConditionType =
  | 'any_change'
  | 'list_added'
  | 'number_increased'
  | 'number_gt'
  | 'number_lt'
  | 'contains'
  | 'not_contains'
  | 'regex'

export type PatrolMode = 'auto' | 'fetch' | 'background_tab'

export interface FieldExtractor {
  name: string
  selector: string
  attr?: string
}

export interface AgentActionConfig {
  enabled: boolean
  mode: 'existing' | 'new_session' | 'bot'
  sessionKey: string
  agentId: string
  workspace: string
  bot: string
  sessionTitle: string
  promptTemplate: string
  attachScreenshot: boolean
}

export interface TodoActionConfig {
  enabled: boolean
  titleTemplate: string
  priority: 'high' | 'medium' | 'low'
  dueToday: boolean
  owner: string
  projectKey: string
}

export interface DynamicIslandActionConfig {
  enabled: boolean
  kind: 'approval_pending' | 'task_completed' | 'task_failed'
  titleTemplate: string
  messageTemplate: string
}

export interface IMActionConfig {
  enabled: boolean
  channel: '' | 'wechat' | 'dingtalk' | 'telegram' | 'all'
  target: string
  messageTemplate: string
  sendScreenshot: boolean
}

export interface WebhookActionConfig {
  enabled: boolean
  url: string
  method: 'POST' | 'PUT'
  headersJson: string
  bodyTemplate: string
}

export interface RuleActions {
  astrorderAgent: AgentActionConfig
  astrorderTodo: TodoActionConfig
  astrorderDynamicIsland: DynamicIslandActionConfig
  astrorderIM: IMActionConfig
  browserNotification: {
    enabled: boolean
  }
  webhook: WebhookActionConfig
}

export interface RecordedXhrRequest {
  url: string
  method: string
  headers?: Record<string, string>
  body?: string
  capturedAt: number
}

export interface WatchRule {
  id: string
  name: string
  enabled: boolean
  urlPattern: string
  targetUrl: string
  captureMode: CaptureMode
  selector: string
  itemSelector: string
  iframeUrlFilter: string
  fields: FieldExtractor[]
  xhrUrlPattern: string
  xhrMethod: 'ANY' | 'GET' | 'POST'
  xhrJsonPath: string
  xhrItemField: string
  conditionType: ConditionType
  conditionValue: string
  debounceMs: number
  cooldownSec: number
  ignoreFirstSnapshot: boolean
  redactPatterns: string[]
  scheduleEnabled: boolean
  scheduleIntervalMin: number
  patrolMode: PatrolMode
  autoRefreshEnabled?: boolean
  autoRefreshIntervalMin?: number
  autoRefreshSkipActiveTab?: boolean
  respectQuietHours: boolean
  detectAuthExpiry: boolean
  authRedirectPatterns: string
  actions: RuleActions
  drilldownProfiles?: WatchDrilldownProfile[]
  createdAt: string
  updatedAt: string
}

export interface SentinelFormField {
  key: string
  label?: string
  kind?: 'select'
  selector?: string
  options: string[]
  current_value?: string
  required?: boolean
  placeholder?: string
}

export type SentinelActionStepType = 'fill' | 'click' | 'select' | 'wait'

export interface SentinelActionStep {
  type: SentinelActionStepType
  selector?: string
  field_key?: string
  value_from?: 'user_input' | 'static' | 'form_field'
  static_value?: string
  ms?: number
  optional?: boolean
}

export interface SentinelApiReplaySpec {
  url: string
  method: string
  headers?: Record<string, string>
  body_template?: string
}

export type SentinelActionKind = 'dom_steps' | 'api_replay'
export type SentinelActionStyle = 'primary' | 'danger' | 'default'

export interface SentinelActionTemplate {
  id: string
  label: string
  kind: SentinelActionKind
  style: SentinelActionStyle
  high_risk: boolean
  supports_input: boolean
  requires_input: boolean
  input_selector: string
  default_input: string
  input_placeholder: string
  steps: SentinelActionStep[]
  api_replay?: SentinelApiReplaySpec
}

export interface WatchDrilldownSubField {
  id?: string
  name: string
  selector: string
  extractType?: 'text' | 'href' | 'attr'
  attrName?: string
}

export interface WatchDrilldownField {
  id?: string
  name: string
  selector: string
  extractType: ScrapeExtractType
  attrName?: string
  subFields?: WatchDrilldownSubField[]
  joiner?: string
  maxItems?: number
}

export interface WatchDetailUrlResolveStep {
  url: string
  method?: 'GET' | 'POST'
  headers?: Record<string, string>
  body?: string
  extractPath: string
  saveAs?: string
  parseQueryParams?: boolean
}

export interface WatchDrilldownProfile {
  id: string
  name: string
  matchUrlPattern: string
  matchKeyword: string
  matchField: string
  matchFieldPattern: string
  detailMode: 'tab' | 'fetch' | 'click_row'
  linkField: string
  detailUrlTemplate?: string
  detailUrlResolveSteps?: WatchDetailUrlResolveStep[]
  clickTargetSelector: string
  autoExtractBody: boolean
  captureScreenshot?: boolean
  refreshPendingDetails?: boolean
  refreshIntervalMin?: number
  fields: WatchDrilldownField[]
  actions: SentinelActionTemplate[]
}

export interface WatchRuleCatalogSubField {
  name: string
  selector: string
  extract_type?: 'text' | 'href' | 'attr'
  attr_name?: string
}

export interface WatchRuleCatalogField {
  name: string
  selector: string
  extract_type: ScrapeExtractType
  attr_name: string
  sub_fields?: WatchRuleCatalogSubField[]
  joiner?: string
  max_items?: number
}

export interface WatchRuleCatalogSubtype {
  id: string
  name: string
  match_url_pattern: string
  match_keyword: string
  match_field: string
  match_field_pattern: string
  detail_mode: 'tab' | 'fetch' | 'click_row'
  link_field: string
  detail_url_template?: string
  click_target_selector: string
  auto_extract_body: boolean
  refresh_pending_details?: boolean
  refresh_interval_min?: number
  fields: WatchRuleCatalogField[]
  actions: SentinelActionTemplate[]
}

export interface WatchRuleCatalogEntry {
  id: string
  name: string
  enabled: boolean
  url_pattern: string
  target_url: string
  capture_mode: CaptureMode
  auth_redirect_patterns: string
  subtypes: WatchRuleCatalogSubtype[]
  updated_at: string
}

export interface CapturedItemRecord {
  text: string
  title: string
  detailUrl?: string
  fields: Record<string, string>
  rowIndex?: number
}

export interface RuleItemMeta {
  itemId: string
  title: string
  detailUrl?: string
  sourceFields?: Record<string, string>
  detailHash?: string
  detailFieldCount?: number
  detailFieldKeys?: string[]
  detailBodyLen?: number
  detailRefreshedAt?: number
  detailRetryAfter?: number
  detailDiagnostic?: string
}

export interface IngestItemPayload {
  item_id: string
  title: string
  summary: string
  detail_url: string
  subtype_id: string
  subtype_name: string
  detail_fields: Record<string, string>
  form_fields?: SentinelFormField[]
  detail_body: string
  detail_diagnostic?: string
  screenshot_base64?: string
  actions: SentinelActionTemplate[]
}

export interface ExecuteActionPayload {
  rule_id?: string
  subtype_id?: string
  item_id?: string
  item_title?: string
  detail_url?: string
  action: SentinelActionTemplate
  user_input?: string
  form_values?: Record<string, string>
  form_fields?: SentinelFormField[]
  auth_redirect_patterns?: string
}

export interface RefreshDetailPayload {
  rule_id?: string
  subtype_id?: string
  item_id?: string
  item_title?: string
  detail_url?: string
  auth_redirect_patterns?: string
}

export interface RuleState {
  lastText?: string
  lastItems?: string[]
  lastNonEmptyItems?: string[]
  lastItemMeta?: Record<string, RuleItemMeta>
  emptySinceAt?: number
  lastNumber?: number | null
  lastFingerprint?: string
  lastCheckedAt?: number
  lastTriggeredAt?: number
  lastAuthAlertAt?: number
  lastRefreshedAt?: number
  lastXhrRequest?: RecordedXhrRequest
  lastStatus?: 'idle' | 'ok' | 'changed' | 'auth_expired' | 'error' | 'skipped'
  lastError?: string
  triggerCount: number
}

export interface PatrolHealth {
  lastTickAt?: number
  lastCompletedAt?: number
  lastTriggerSource?: 'alarm' | 'watchdog' | 'manual' | 'startup'
  lastCheckedRules?: number
  lastSkippedQuietRules?: number
  lastErrorRules?: number
  lastErrorMessage?: string
  nextAlarmAt?: number
  inProgressSince?: number
}

export interface ExtensionSettings {
  serverUrl: string
  pairingToken: string
  quietHoursEnabled: boolean
  quietStart: string
  quietEnd: string
  workdaysOnly: boolean
  globalRedactPatterns: string[]
  defaultClipSessionKey: string
  defaultClipAgentId: string
  defaultClipBot: string
  defaultClipIMChannel: string
}

export type SyncedExtensionSettings = Omit<ExtensionSettings, 'serverUrl' | 'pairingToken'>

export interface AutoClickRule {
  id: string
  name: string
  enabled: boolean
  /** Wildcard URL pattern matching the target page (empty = all http/https pages) */
  urlPattern: string
  /** Optional CSS selector of the popup/trigger element whose visibility gates clicking */
  triggerSelector: string
  /** Optional text keyword or /regex/ that must appear inside the visible popup/trigger */
  triggerText: string
  /** CSS selector of the target button/element to click (optional when clickText is set) */
  clickSelector: string
  /** Optional button text to match & click inside the popup (e.g. "我知道了" / "确定" / "关闭") */
  clickText: string
  /** Restrict matching to visible popup/dialog/overlay containers to avoid clicking page buttons */
  onlyInOverlay: boolean
  /** Delay in ms after the popup appears before clicking (default 300ms) */
  delayMs: number
  /** Cooldown in seconds between repeated auto-clicks of the same rule (default 3s) */
  cooldownSec: number
  /** Show a subtle in-page toast notification when auto-clicked (default true) */
  showToast: boolean
  createdAt: string
  updatedAt: string
}

export interface AutoClickRuleState {
  lastClickedAt?: number
  lastPageUrl?: string
  lastMatchedText?: string
  clickCount: number
}

export interface SyncedConfigSnapshot {
  settings: SyncedExtensionSettings
  rules: WatchRule[]
  scrape_tasks: ScrapeTask[]
  auto_click_rules?: AutoClickRule[]
}

export interface RemoteSyncedConfig extends SyncedConfigSnapshot {
  revision: number
  updated_at: string
}

export interface ConfigSyncMeta {
  serverKey: string
  revision: number
  syncedAt?: string
  lastHash?: string
  lastError?: string
}

export interface EventDiffPayload {
  before?: string
  after?: string
  added_items?: string[]
  removed_items?: string[]
  numeric_before?: number
  numeric_after?: number
  numeric_delta?: number
  summary?: string
}

export interface EventLogEntry {
  id: string
  ruleId: string
  ruleName: string
  source: 'dom' | 'xhr' | 'scheduled' | 'clip' | 'auth_expired' | 'auto_click'
  pageUrl: string
  pageTitle: string
  summary: string
  diff?: EventDiffPayload
  fields?: Record<string, string>
  authExpired?: boolean
  timestamp: string
  results: Array<{ channel: string; ok: boolean; detail: string }>
}

export interface AstrorderTargets {
  default_workspace?: string
  agents: Array<{ id: string; name: string; kind?: string; workspace?: string }>
  sessions: Array<{ key: string; agent_id: string; session_id: string; title: string; workspace?: string; updated_at?: string }>
  bots: Array<{ id: string; slug?: string; name: string; description?: string; workspace?: string }>
  im_channels: Array<{ channel: string; label: string; ready: boolean; state: string; default_target?: string }>
}

export interface CaptureRect {
  x: number
  y: number
  width: number
  height: number
  dpr: number
  viewportWidth: number
  viewportHeight: number
}

export interface CapturedSnapshot {
  ruleId: string
  source: 'dom' | 'xhr' | 'scheduled'
  pageUrl: string
  pageTitle: string
  text: string
  items: string[]
  itemRecords?: CapturedItemRecord[]
  fields: Record<string, string>
  matchedCount: number
  captureRect?: CaptureRect
  xhrRequest?: RecordedXhrRequest
  authExpired?: boolean
  authReason?: string
}

export type PickPurpose =
  | 'rule'
  | 'scrape_row'
  | 'scrape_field'
  | 'scrape_next'
  | 'scrape_detail_field'
  | 'scrape_detail_click'
  | 'scrape_detail_close'
  | 'scrape_detail_table'
  | 'scrape_detail_step'
  | 'scrape_pre_target'
  | 'watch_detail_field'
  | 'watch_detail_list_row'
  | 'watch_detail_list_subfield'
  | 'watch_action_button'
  | 'watch_action_input'
  | 'watch_action_confirm'
  | 'auto_click_trigger'
  | 'auto_click_target'

export interface PickedElementResult {
  purpose?: PickPurpose
  selector: string
  itemSelector: string
  relativeSelector?: string
  suggestedName?: string
  suggestedExtractType?: ScrapeExtractType
  isInputElement?: boolean
  inputPlaceholder?: string
  detectedFields?: Array<{ name: string; selector: string; extractType: ScrapeExtractType }>
  isListMode: boolean
  matchedCount: number
  sampleText: string
  sampleItems: string[]
  isLikelyNumericCounter?: boolean
  pageUrl: string
  pageTitle: string
  frameUrl: string
  isIframe: boolean
}

export type ScrapeMode = 'list' | 'single'
export type ScrapeExtractType = 'text' | 'price' | 'href' | 'src' | 'attr' | 'html' | 'list' | 'table'
export type PaginationMode = 'none' | 'click_next' | 'scroll_load' | 'all_matching_tabs' | 'api_replay'
export type ScrapeDeliverFormat = 'markdown' | 'json' | 'csv'

export interface ScrapeInputParam {
  id: string
  key: string
  label: string
  defaultValue: string
  placeholder?: string
  options?: string[]
}

export type ScrapeActionStepType = 'fill' | 'select' | 'click' | 'click_text' | 'wait'

export interface ScrapeActionStep {
  id: string
  type: ScrapeActionStepType
  label?: string
  selector?: string
  matchText?: string
  paramKey?: string
  staticValue?: string
  ms?: number
  optional?: boolean
}

export interface DetailTableConfig {
  enabled: boolean
  tableSelector?: string
  expandRows: boolean
  tableColumnName?: string
  columnPrefix?: string
  maxRows?: number
  scrollToLoad?: boolean
}

export interface ScrapeField {
  id: string
  name: string
  selector: string
  extractType: ScrapeExtractType
  attrName?: string
  subFields?: WatchDrilldownSubField[]
  joiner?: string
  maxItems?: number
}

export interface RecordedApiCall {
  id: string
  url: string
  method: string
  requestHeaders?: Record<string, string>
  requestBody?: string
  status: number
  arrayPaths: Array<{ path: string; count: number; sampleKeys: string[] }>
  sampleRecord?: Record<string, unknown>
  recordedAt: number
}

export interface CapturedXhrFieldOption {
  key: string
  sample: string
  isPrimary?: boolean
}

export interface CapturedXhrArrayCandidate {
  path: string
  count: number
  fields: CapturedXhrFieldOption[]
  sampleItems: Array<Record<string, string>>
}

export interface CapturedXhrScalarCandidate {
  path: string
  value: string
  isNumeric: boolean
}

export interface CapturedXhrEntry {
  id: string
  url: string
  method: string
  status: number
  responseSize?: number
  requestHeaders?: Record<string, string>
  requestBody?: string
  arrayCandidates: CapturedXhrArrayCandidate[]
  scalarCandidates: CapturedXhrScalarCandidate[]
  searchText: string
  rawSnippet: string
  capturedAt: number
  fromIframe?: boolean
}

export interface PickedXhrSelection {
  ruleId?: string
  pageUrl: string
  pageTitle: string
  url: string
  urlPattern: string
  method: 'ANY' | 'GET' | 'POST'
  jsonPath: string
  itemField: string
  pathKind: 'array' | 'scalar' | 'custom'
  isNumericScalar?: boolean
  request: RecordedXhrRequest
  pickedAt: number
}

export interface ApiReplayConfig {
  enabled: boolean
  urlTemplate: string
  method: 'GET' | 'POST'
  headers?: Record<string, string>
  bodyTemplate?: string
  pageParamLocation: 'query' | 'body_json' | 'body_form' | 'path'
  pageParamName: string
  startPage: number
  pageStep: number
  arrayPath: string
  fieldMap: Array<{ name: string; jsonPath: string }>
}

export interface DetailEnrichConfig {
  enabled: boolean
  linkColumn: string
  mode: 'fetch' | 'tab' | 'click_row' | 'api_replay'
  clickTargetSelector?: string
  clickTargetText?: string
  rowMatchColumn?: string
  drawerSelector?: string
  closeModalSelector?: string
  drawerPreSteps?: ScrapeActionStep[]
  detailTable?: DetailTableConfig
  detailApiReplay?: ApiReplayConfig
  autoExtractBody?: boolean
  maxDetails: number
  delayMs: number
  fields: ScrapeField[]
}

export interface ScrapeTask {
  id: string
  name: string
  urlPattern: string
  targetUrl?: string
  mode: ScrapeMode
  itemSelector: string
  fields: ScrapeField[]
  inputParams?: ScrapeInputParam[]
  attachParamsToRows?: boolean
  preSteps?: ScrapeActionStep[]
  paginationMode: PaginationMode
  nextPageSelector: string
  scrollContainerSelector: string
  maxPages: number
  maxItems: number
  waitMs: number
  preScrollPage?: boolean
  humanDelayJitter?: boolean
  dedupeByRow: boolean
  deliverFormat: ScrapeDeliverFormat
  apiReplay?: ApiReplayConfig
  detailEnrich?: DetailEnrichConfig
  agentMode: 'existing' | 'new_session' | 'bot'
  sessionKey: string
  agentId: string
  workspace: string
  bot: string
  sessionTitle: string
  promptTemplate: string
  redactPatterns: string[]
  createdAt: string
  updatedAt: string
}

export interface ScrapeCheckpoint {
  taskId: string
  taskName: string
  tabId?: number
  pageUrl: string
  pageTitle: string
  currentPage: number
  maxPages: number
  columns: string[]
  rows: Array<Record<string, string>>
  seenFingerprints: string[]
  updatedAt: string
}

export interface PageSniffCandidate {
  kind: 'table' | 'ecommerce_grid' | 'list'
  label: string
  itemSelector: string
  matchedCount: number
  hasRealLinks?: boolean
  sampleText: string
  fields: Array<{ name: string; selector: string; extractType: ScrapeExtractType; sample?: string }>
}

export interface PageSniffResult {
  pageUrl: string
  pageTitle: string
  candidates: PageSniffCandidate[]
  nextPageCandidates: Array<{ label: string; selector: string }>
  recordedApis: RecordedApiCall[]
  domOutline: string
}

export interface AIPlanDetailEnrich {
  enabled: boolean
  mode: 'tab' | 'fetch' | 'click_row' | 'api_replay'
  link_column?: string
  click_target_selector?: string
  click_target_text?: string
  auto_extract_body?: boolean
  max_details?: number
  delay_ms?: number
  detail_table?: {
    enabled: boolean
    table_selector?: string
    expand_rows?: boolean
    column_prefix?: string
    max_rows?: number
  }
  fields?: Array<{ name: string; selector: string; extract_type: ScrapeExtractType }>
}

export interface AIPlanResponse {
  ok?: boolean
  used_llm: boolean
  intent?: 'scrape' | 'watch'
  mode: 'list' | 'single' | 'scrape' | 'monitor'
  name?: string
  task_name?: string
  item_selector: string
  selector?: string
  fields: Array<{ name: string; selector: string; extract_type: ScrapeExtractType }>
  pagination_mode: PaginationMode
  next_page_selector?: string
  max_pages?: number
  pre_scroll_page?: boolean
  detail_enrich?: AIPlanDetailEnrich
  condition_type?: ConditionType
  deliver_format?: ScrapeDeliverFormat
  prompt_template?: string
  explanation: string
}

export interface AIHealResponse {
  ok?: boolean
  used_llm: boolean
  new_selector?: string
  healed_selector?: string
  confidence: string
  explanation: string
}

export interface AICleanResponse {
  ok?: boolean
  used_llm: boolean
  added_columns: string[]
  columns?: string[]
  rows: Array<Record<string, string>>
  explanation?: string
  summary?: string
}

export interface SeriesIngestResponse {
  ok: boolean
  ingested: number
  alerts: Array<{
    title: string
    shop?: string
    current_value: number
    prev_value: number
    min_value: number
    delta_pct: number
    is_all_time_low: boolean
    reason: string
  }>
}

export interface RemoteCommand {
  id: string
  action: 'list_tabs' | 'list_scrape_tasks' | 'sniff_page' | 'run_scrape' | 'execute_action'
  payload?: Record<string, unknown>
  created_at: string
  expires_at?: string
}

export interface ScrapeProgress {
  taskId: string
  taskName: string
  status: 'idle' | 'running' | 'done' | 'stopped' | 'error'
  currentPage: number
  maxPages: number
  rowCount: number
  lastPageAdded: number
  message: string
  previewRows: Array<Record<string, string>>
  startedAt: number
  updatedAt: number
}

export interface ScrapeResult {
  id: string
  taskId: string
  taskName: string
  pageUrl: string
  pageTitle: string
  pagesScraped: number
  stoppedByUser?: boolean
  columns: string[]
  rows: Array<Record<string, string>>
  createdAt: string
}
