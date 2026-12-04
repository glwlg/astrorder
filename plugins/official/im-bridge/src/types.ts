export type ChannelId = 'wechat' | 'dingtalk' | 'telegram'

export interface WeChatConfig {
  enabled: boolean
  base_url?: string
  cdn_base_url?: string
  bot_id?: string
  default_user_id?: string
  allowed_users?: string[]
  auto_flush_queued: boolean
  mute_notifications?: boolean
}

export interface DingTalkConfig {
  enabled: boolean
  api_base_url?: string
  oapi_base_url?: string
  client_id?: string
  robot_code?: string
  default_target?: string
  allowed_senders?: string[]
  mute_notifications?: boolean
}

export interface TelegramConfig {
  enabled: boolean
  api_base_url?: string
  proxy_url?: string
  bot_username?: string
  default_chat_id?: string
  allowed_chat_ids?: string[]
  mute_notifications?: boolean
}

export interface NotificationPolicy {
  enabled?: boolean
  forward_approvals: boolean
  forward_completions: boolean
  forward_failures: boolean
}

export interface BridgeSettings {
  default_push_channel?: string
  default_bot_id?: string
  default_session_key?: string
  auto_forward_images: boolean
  notifications: NotificationPolicy
}

export interface BridgeConfig {
  wechat: WeChatConfig
  dingtalk: DingTalkConfig
  telegram: TelegramConfig
  settings: BridgeSettings
}

export interface ChannelRuntimeStatus {
  channel: ChannelId
  label: string
  enabled: boolean
  configured: boolean
  mute_notifications?: boolean
  state: 'disabled' | 'unconfigured' | 'connecting' | 'connected' | 'error' | 'auth_expired'
  status_detail?: string
  account_label?: string
  default_target?: string
  context_primed?: boolean
  pending_pushes?: number
  last_activity_at?: string
  last_error?: string
  secret_set: boolean
  masked_secret?: string
}

export interface QRLoginSession {
  id: string
  status: 'idle' | 'wait' | 'scaned' | 'confirmed' | 'expired' | 'error'
  qrcode?: string
  qr_content?: string
  qr_image_url?: string
  bot_id?: string
  user_id?: string
  base_url?: string
  message?: string
  error?: string
  started_at?: string
  updated_at?: string
}

export interface KnownTarget {
  channel: ChannelId
  target_id: string
  display_name?: string
  chat_type?: 'direct' | 'group'
  has_context?: boolean
  last_message_at?: string
}

export interface BotOption {
  id: string
  slug: string
  name: string
  description?: string
  workspace?: string
  connection_id?: string
  default_agent_id?: string
}

export interface ChatBinding {
  key: string
  channel: ChannelId
  target_id: string
  display_name?: string
  bot_id?: string
  bot_slug?: string
  bot_name?: string
  bot_workspace?: string
  session_key?: string
  session_title?: string
  updated_at: string
}

export interface MessageLogEntry {
  id: string
  direction: 'inbound' | 'outbound'
  channel: ChannelId
  target_id: string
  kind: string
  summary: string
  session_key?: string
  status: 'ok' | 'queued' | 'error'
  error?: string
  timestamp: string
}

export interface OverviewResponse {
  plugin_enabled: boolean
  config: BridgeConfig
  channels: ChannelRuntimeStatus[]
  qr_login?: QRLoginSession | null
  targets: KnownTarget[]
  bindings: ChatBinding[]
  recent_logs: MessageLogEntry[]
}

export interface SessionOption {
  key: string
  agent_id: string
  session_id: string
  title: string
  workspace?: string
  status?: string
  updated_at?: string
}

export interface SendPayload {
  channel?: string
  target?: string
  kind: 'auto' | 'text' | 'image' | 'qr' | 'file'
  text?: string
  caption?: string
  content?: string
  file_path?: string
  file_name?: string
  image_url?: string
  data_base64?: string
  qr_size?: number
  queue_on_miss?: boolean
  workspace?: string
  connection_id?: string
  session_id?: string
  agent_id?: string
}

export interface ChannelDeliveryResult {
  channel: string
  target: string
  kind: string
  ok: boolean
  queued?: boolean
  needs_wechat_ping?: boolean
  message?: string
  error?: string
  generated_qr_bytes?: number
}

export interface SendResponse {
  ok: boolean
  queued?: boolean
  kind: string
  deliveries: ChannelDeliveryResult[]
  hint?: string
}
