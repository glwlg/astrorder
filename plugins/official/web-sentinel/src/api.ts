import type { AstrorderPluginContext } from '@astrorder/sdk'
import type { EventRecord, OverviewResponse, PluginBotInfo, TokenResponse, TrackedItem } from './types'

export const WEB_SENTINEL_PLUGIN_ID = 'web-sentinel'

export interface WebSentinelApi {
  getOverview(): Promise<OverviewResponse>
  ensureToken(): Promise<TokenResponse>
  rotateToken(): Promise<TokenResponse>
  revealToken(): Promise<TokenResponse>
  revokeToken(): Promise<{ ok: boolean }>
  clearEvents(): Promise<{ ok: boolean }>
  sendTestEvent(payload: {
    rule_name?: string
    create_todo?: boolean
    push_im?: boolean
    im_channel?: string
  }): Promise<{ ok: boolean; event: EventRecord }>
  updateBotWorkspace(workspace: string): Promise<{ ok: boolean; bot: PluginBotInfo }>
  listSeries(): Promise<{ items: TrackedItem[] }>
  deleteSeries(key: string): Promise<{ ok: boolean }>
  clearSeries(): Promise<{ ok: boolean }>
  extensionZipUrl(): string
}

export function createWebSentinelApi(ctx: AstrorderPluginContext): WebSentinelApi {
  const req = <T,>(subpath: string, init?: RequestInit): Promise<T> =>
    ctx.api.fetchExt<T>(subpath, init)

  return {
    getOverview() {
      return req<OverviewResponse>('/overview')
    },
    ensureToken() {
      return req<TokenResponse>('/token/ensure', { method: 'POST' })
    },
    rotateToken() {
      return req<TokenResponse>('/token/rotate', { method: 'POST' })
    },
    revealToken() {
      return req<TokenResponse>('/token/reveal')
    },
    revokeToken() {
      return req<{ ok: boolean }>('/token', { method: 'DELETE' })
    },
    clearEvents() {
      return req<{ ok: boolean }>('/events', { method: 'DELETE' })
    },
    sendTestEvent(payload) {
      return req<{ ok: boolean; event: EventRecord }>('/events/test', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify(payload),
      })
    },
    updateBotWorkspace(workspace) {
      return req<{ ok: boolean; bot: PluginBotInfo }>('/bot', {
        method: 'PATCH',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ workspace }),
      })
    },
    listSeries() {
      return req<{ items: TrackedItem[] }>('/series')
    },
    deleteSeries(key) {
      return req<{ ok: boolean }>(`/series/${encodeURIComponent(key)}`, { method: 'DELETE' })
    },
    clearSeries() {
      return req<{ ok: boolean }>('/series', { method: 'DELETE' })
    },
    extensionZipUrl() {
      return `/api/v1/ext/${WEB_SENTINEL_PLUGIN_ID}/extension.zip`
    },
  }
}
