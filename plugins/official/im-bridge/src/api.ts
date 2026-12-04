import type { AstrorderPluginContext } from '@astrorder/sdk'
import type {
  BotOption,
  BridgeSettings,
  ChatBinding,
  OverviewResponse,
  QRLoginSession,
  SendPayload,
  SendResponse,
  SessionOption,
} from './types'

export const IM_BRIDGE_PLUGIN_ID = 'im-bridge'
export const IM_BRIDGE_PANEL_ID = 'im-bridge-panel'
export const IM_BRIDGE_MEDIA_TYPE = 'application/x-im-bridge'

export interface ImBridgeApi {
  getOverview(): Promise<OverviewResponse>
  listBots(): Promise<BotOption[]>
  listSessions(): Promise<SessionOption[]>
  startWeChatQR(baseURL?: string): Promise<QRLoginSession>
  getWeChatQRStatus(): Promise<QRLoginSession>
  updateWeChat(payload: {
    enabled?: boolean
    base_url?: string
    cdn_base_url?: string
    bot_token?: string
    bot_id?: string
    default_user_id?: string
    allowed_users?: string[]
    auto_flush_queued?: boolean
    mute_notifications?: boolean
  }): Promise<OverviewResponse>
  disconnectWeChat(): Promise<OverviewResponse>
  reconnectChannel(channel: 'wechat' | 'dingtalk' | 'telegram'): Promise<OverviewResponse>
  updateDingTalk(payload: {
    enabled?: boolean
    api_base_url?: string
    oapi_base_url?: string
    client_id?: string
    client_secret?: string
    robot_code?: string
    default_target?: string
    allowed_senders?: string[]
    mute_notifications?: boolean
  }): Promise<OverviewResponse>
  testDingTalk(): Promise<{ ok: boolean; endpoint?: string; message?: string }>
  updateTelegram(payload: {
    enabled?: boolean
    api_base_url?: string
    proxy_url?: string
    bot_token?: string
    default_chat_id?: string
    allowed_chat_ids?: string[]
    mute_notifications?: boolean
  }): Promise<OverviewResponse>
  testTelegram(): Promise<{ ok: boolean; username?: string; name?: string; message?: string }>
  updateSettings(settings: BridgeSettings): Promise<BridgeSettings>
  upsertBinding(payload: {
    channel: string
    target_id: string
    bot_id?: string
    session_key?: string
  }): Promise<ChatBinding>
  resetBindingSession(key: string): Promise<ChatBinding>
  deleteBinding(key: string): Promise<{ ok: boolean }>
  send(payload: SendPayload): Promise<SendResponse>
  clearLogs(): Promise<{ ok: boolean }>
}

export function createImBridgeApi(ctx: AstrorderPluginContext): ImBridgeApi {
  const req = <T,>(subpath: string, init?: RequestInit): Promise<T> =>
    ctx.api.fetchExt<T>(subpath, init)

  return {
    getOverview() {
      return req<OverviewResponse>('/overview')
    },
    async listBots() {
      const res = await req<{ items?: BotOption[] }>('/bots')
      return Array.isArray(res?.items) ? res.items : []
    },
    async listSessions() {
      const res = await req<{ items?: SessionOption[] }>('/sessions')
      return Array.isArray(res?.items) ? res.items : []
    },
    startWeChatQR(baseURL?: string) {
      return req<QRLoginSession>('/channels/wechat/qr-start', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ base_url: baseURL || '' }),
      })
    },
    getWeChatQRStatus() {
      return req<QRLoginSession>('/channels/wechat/qr-status')
    },
    updateWeChat(payload) {
      return req<OverviewResponse>('/channels/wechat', {
        method: 'PUT',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify(payload),
      })
    },
    disconnectWeChat() {
      return req<OverviewResponse>('/channels/wechat/disconnect', { method: 'POST' })
    },
    reconnectChannel(channel) {
      return req<OverviewResponse>(`/channels/${channel}/reconnect`, { method: 'POST' })
    },
    updateDingTalk(payload) {
      return req<OverviewResponse>('/channels/dingtalk', {
        method: 'PUT',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify(payload),
      })
    },
    testDingTalk() {
      return req<{ ok: boolean; endpoint?: string; message?: string }>('/channels/dingtalk/test', {
        method: 'POST',
      })
    },
    updateTelegram(payload) {
      return req<OverviewResponse>('/channels/telegram', {
        method: 'PUT',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify(payload),
      })
    },
    testTelegram() {
      return req<{ ok: boolean; username?: string; name?: string; message?: string }>(
        '/channels/telegram/test',
        { method: 'POST' },
      )
    },
    updateSettings(settings) {
      return req<BridgeSettings>('/settings', {
        method: 'PUT',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify(settings),
      })
    },
    upsertBinding(payload) {
      return req<ChatBinding>('/bindings', {
        method: 'PUT',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify(payload),
      })
    },
    resetBindingSession(key) {
      return req<ChatBinding>('/bindings/reset', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ key }),
      })
    },
    deleteBinding(key) {
      return req<{ ok: boolean }>(`/bindings/${encodeURIComponent(key)}`, { method: 'DELETE' })
    },
    send(payload) {
      return req<SendResponse>('/send', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify(payload),
      })
    },
    clearLogs() {
      return req<{ ok: boolean }>('/logs', { method: 'DELETE' })
    },
  }
}
