export interface EventDiff {
  before?: string
  after?: string
  added_items?: string[]
  removed_items?: string[]
  numeric_before?: number
  numeric_after?: number
  numeric_delta?: number
  summary?: string
}

export interface ActionOutcome {
  kind: 'agent' | 'todo' | 'dynamic_island' | 'im' | string
  status: 'ok' | 'skipped' | 'error'
  detail?: string
  session_key?: string
  todo_id?: string
  attachment_id?: string
  error?: string
}

export interface EventRecord {
  id: string
  rule_id?: string
  rule_name: string
  source: 'dom' | 'xhr' | 'scheduled' | 'scrape' | 'clip' | 'auth_expired' | 'test' | string
  page_url?: string
  page_title?: string
  summary: string
  diff?: EventDiff
  fields?: Record<string, string>
  auth_expired?: boolean
  attachment_id?: string
  screenshot_url?: string
  data_file_id?: string
  data_file_name?: string
  data_file_url?: string
  scrape_rows?: number
  scrape_pages?: number
  actions?: ActionOutcome[]
  timestamp: string
}

export interface SentinelStats {
  total_events: number
  today_events: number
  auth_alerts: number
  agent_runs: number
  todos_created: number
  im_pushes: number
}

export interface BrowserTabSummary {
  id: number
  title: string
  url: string
  active?: boolean
}

export interface PluginBotInfo {
  id: string
  slug: string
  name: string
  description?: string
  workspace: string
  default_workspace?: string
  default_agent_id?: string
}

export interface SeriesPoint {
  timestamp: string
  value: number
  note?: string
}

export interface TrackedItem {
  key: string
  title: string
  url?: string
  shop?: string
  metric_name?: string
  unit?: string
  current_value: number
  min_value: number
  max_value: number
  prev_value?: number
  delta_pct?: number
  first_seen: string
  last_seen: string
  history: SeriesPoint[]
}

export interface OverviewResponse {
  plugin_enabled: boolean
  token_configured: boolean
  token_preview?: string
  token_created_at?: string
  server_url?: string
  bridge_base_path: string
  extension_unpacked_path?: string
  extension_zip_ready: boolean
  extension_online?: boolean
  extension_last_seen?: string
  extension_tabs?: BrowserTabSummary[]
  tracked_series_count?: number
  bot?: PluginBotInfo
  stats: SentinelStats
  recent_events: EventRecord[]
}

export interface TokenResponse {
  configured?: boolean
  token?: string
  preview?: string
  created_at?: string
}
