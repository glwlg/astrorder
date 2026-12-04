export interface AccountStatus {
  connected: boolean
  email?: string
  masked_email?: string
  subscription_tier?: string
  connected_at?: string
  last_verified_at?: string
  last_error?: string
  drive_verified_at?: string
  drive_verified_email?: string
  drive_cache_path?: string
}

export interface PreauthDrivePayload {
  drive_cache_dir?: string
  endpoint?: string
  force_new_cpu?: boolean
}

export type DrivePreauthState =
  | 'idle'
  | 'allocating'
  | 'mounting'
  | 'waiting_consent'
  | 'releasing'
  | 'completed'
  | 'failed'
  | 'canceled'

export interface DrivePreauthStatus {
  id?: string
  state: DrivePreauthState
  stage_label?: string
  endpoint?: string
  accelerator?: string
  reused_runtime?: boolean
  auto_released?: boolean
  drive_auth_url?: string
  drive_cache_path?: string
  total_size_gb?: number
  error?: string
  started_at?: string
  completed_at?: string
  updated_at?: string
}

export interface QuotaInfo {
  current_balance: number
  consumption_rate_hourly: number
  assignments_count: number
  subscription_tier?: string
  eligible_gpus?: string[]
  ineligible_gpus?: string[]
  estimated_hours_left?: number
  fetched_at?: string
  source?: string
  error?: string
}

export interface GPUTelemetry {
  gpu_name?: string
  vram_used_mb?: number
  vram_total_mb?: number
  vram_percent?: number
  gpu_util_pct?: number
  captured_at?: string
}

export interface DriveModelEntry {
  name: string
  path: string
  size_gb: number
}

export interface BotOption {
  id: string
  slug: string
  name: string
  description?: string
  icon?: string
  workspace?: string
  connection_id?: string
  default_agent_id?: string
  default_model?: string
  tags?: string[]
}

export interface RuntimeInstance {
  endpoint: string
  name?: string
  accelerator: string
  variant: string
  machine_shape: string
  proxy_url?: string
  token_expires_at?: string
  colab_web_url?: string
  kernel_id?: string
  bound_job_id?: string
  bound_job_title?: string
  bound_bot_name?: string
  bound_session_id?: string
  bound_agent_id?: string
  approx_cu_per_hour?: number
  rate_measured?: boolean
  idle_release_minutes: number
  auto_guard_enabled: boolean
  relay_protected?: boolean
  relay_count?: number
  drive_mounted?: boolean
  drive_mount_path?: string
  drive_cache_path?: string
  drive_cache_size_gb?: number
  drive_cached_models?: DriveModelEntry[]
  drive_auth_url?: string
  drive_error?: string
  created_at?: string
  last_keepalive_at?: string
  last_kernel_heartbeat_at?: string
  last_keepalive_error?: string
  keepalive_count?: number
  last_active_at?: string
  telemetry?: GPUTelemetry
}

export type JobState =
  | 'queued'
  | 'acquiring'
  | 'running'
  | 'syncing'
  | 'completed'
  | 'failed'
  | 'canceled'
  | 'circuit_broken'

export interface LogLine {
  timestamp: string
  level: string
  text: string
}

export interface SyncedArtifact {
  remote_path: string
  workspace_path: string
  size_bytes: number
  media_type?: string
  synced_at: string
}

export interface ComputeJob {
  id: string
  title: string
  mode: 'agent_managed' | 'script' | 'interactive'
  template: 'minimax_h3' | 'small_model' | 'custom'
  state: JobState
  gpu_priority: string[]
  active_priority_index: number
  high_mem: boolean
  mount_drive: boolean
  drive_cache_dir?: string
  drive_mounted?: boolean
  drive_auth_url?: string
  prompt?: string
  script?: string
  artifact_paths?: string[]
  output_dir?: string
  synced_artifacts?: SyncedArtifact[]
  workspace?: string
  connection_id?: string
  target_bot_id?: string
  target_bot_name?: string
  dispatched_bot_job_id?: string
  dispatched_session_id?: string
  dispatched_agent_id?: string
  agent_id?: string
  session_id?: string
  session_key?: string
  endpoint?: string
  reused_endpoint?: string
  assigned_gpu?: string
  attempt_count: number
  backoff_sec?: number
  next_retry_at?: string
  max_wait_minutes: number
  off_peak_only: boolean
  auto_stop_on_complete: boolean
  relay_protected?: boolean
  idle_release_minutes: number
  notify_session: boolean
  progress_pct: number
  stage_label?: string
  estimated_cu?: number
  last_error?: string
  error_category?: string
  logs?: LogLine[]
  created_at: string
  started_at?: string
  completed_at?: string
  updated_at: string
}

export interface AcceleratorSpec {
  id: string
  label: string
  variant: string
  vram_label: string
  approx_cu_per_hour: number
  rate_measured?: boolean
  recommended_for: string
  high_mem_only: boolean
  scarcity: 'extreme' | 'high' | 'medium' | 'low'
  scarcity_label: string
  eligible?: boolean
}

export interface ColabSettings {
  default_gpu_priority: string[]
  default_high_mem: boolean
  drive_cache_dir: string
  base_backoff_sec: number
  max_backoff_sec: number
  max_wait_minutes: number
  idle_release_minutes: number
  off_peak_only: boolean
  off_peak_start_hour: number
  off_peak_end_hour: number
  auto_stop_on_complete: boolean
  notify_session_on_event: boolean
  proxy_url?: string
}

export interface AuthFlowSession {
  id?: string
  mode?: 'loopback' | 'remote'
  auth_url?: string
  redirect_uri?: string
  status: 'idle' | 'pending' | 'completed' | 'failed' | 'expired'
  error?: string
  report?: ProbeReport
  created_at?: string
  expires_at?: string
}

export interface ProbeReport {
  ok: boolean
  email?: string
  masked_email?: string
  quota?: QuotaInfo
  active_runtimes: RuntimeInstance[]
  public_api_ok: boolean
  pa_user_info_ok: boolean
  tunnel_api_ok: boolean
  warnings?: string[]
  checked_at: string
  message: string
}

export interface OverviewResponse {
  account: AccountStatus
  quota?: QuotaInfo
  runtimes: RuntimeInstance[]
  jobs: ComputeJob[]
  catalog: AcceleratorSpec[]
  settings: ColabSettings
  drive_preauth?: DrivePreauthStatus
  auth_url: string
  server_time: string
  active_queued: number
  active_running: number
}

export interface CreateJobPayload {
  title?: string
  mode?: 'agent_managed' | 'script' | 'interactive'
  template?: 'minimax_h3' | 'small_model' | 'custom'
  gpu_priority?: string[]
  high_mem?: boolean
  mount_drive?: boolean
  drive_cache_dir?: string
  prompt?: string
  script?: string
  artifact_paths?: string[]
  output_dir?: string
  workspace?: string
  connection_id?: string
  target_bot_id?: string
  agent_id?: string
  session_id?: string
  max_wait_minutes?: number
  off_peak_only?: boolean
  auto_stop_on_complete?: boolean
  relay_protected?: boolean
  idle_release_minutes?: number
  notify_session?: boolean
}

export interface UpdateJobPayload {
  title?: string
  gpu_priority?: string[]
  high_mem?: boolean
  mount_drive?: boolean
  max_wait_minutes?: number
  off_peak_only?: boolean
  auto_stop_on_complete?: boolean
  relay_protected?: boolean
  idle_release_minutes?: number
  prompt?: string
  probe_now?: boolean
}

export interface HandoffRuntimePayload {
  target_bot_id?: string
  agent_id?: string
  session_id?: string
  session_key?: string
  title?: string
  prompt?: string
  output_dir?: string
  workspace?: string
  connection_id?: string
  reset_kernel?: boolean
  keep_gpu_alive?: boolean
}

export interface HandoffRuntimeResponse {
  ok: boolean
  runtime: RuntimeInstance
  job: ComputeJob
  previous_job_id?: string
  kernel_reset: boolean
  kernel_reset_error?: string
}

export interface ExecResponse {
  endpoint: string
  kernel_id: string
  ok: boolean
  stdout?: string
  stderr?: string
  error_text?: string
  duration_ms: number
}
