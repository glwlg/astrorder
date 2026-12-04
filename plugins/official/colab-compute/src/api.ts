import type { AstrorderPluginContext } from '@astrorder/sdk'
import type {
  AuthFlowSession,
  BotOption,
  ColabSettings,
  ComputeJob,
  CreateJobPayload,
  DrivePreauthStatus,
  ExecResponse,
  HandoffRuntimePayload,
  HandoffRuntimeResponse,
  OverviewResponse,
  PreauthDrivePayload,
  ProbeReport,
  RuntimeInstance,
  SyncedArtifact,
  UpdateJobPayload,
} from './types'

export const COLAB_PLUGIN_ID = 'colab-compute'
export const COLAB_PANEL_ID = 'colab-panel'
export const COLAB_MEDIA_TYPE = 'application/x-colab-compute'

export interface ColabApiClient {
  getOverview(refresh?: boolean): Promise<OverviewResponse>
  refresh(): Promise<OverviewResponse>
  listBots(): Promise<BotOption[]>
  startAuthFlow(mode?: 'loopback' | 'remote'): Promise<AuthFlowSession>
  getAuthFlowSession(): Promise<AuthFlowSession>
  exchangeAuthCode(code: string): Promise<ProbeReport>
  testConnection(): Promise<ProbeReport>
  disconnectAccount(): Promise<{ ok: boolean }>
  getSettings(): Promise<ColabSettings>
  updateSettings(settings: ColabSettings): Promise<ColabSettings>
  createJob(payload: CreateJobPayload): Promise<ComputeJob>
  getJob(jobId: string): Promise<ComputeJob>
  updateJob(jobId: string, payload: UpdateJobPayload): Promise<ComputeJob>
  cancelJob(jobId: string, releaseRuntime?: boolean): Promise<ComputeJob>
  fallbackJob(jobId: string): Promise<ComputeJob>
  unassignRuntime(endpoint: string): Promise<{ ok: boolean; endpoint: string }>
  setRuntimeGuard(endpoint: string, idleReleaseMinutes: number): Promise<RuntimeInstance>
  setRuntimeRelayProtect(endpoint: string, protectedFlag: boolean): Promise<RuntimeInstance>
  handoffRuntime(endpoint: string, payload: HandoffRuntimePayload): Promise<HandoffRuntimeResponse>
  unassignAll(): Promise<{ ok: boolean; released: number; errors?: string[] }>
  probeRuntime(endpoint: string): Promise<{ ok: boolean }>
  mountDrive(endpoint: string, driveCacheDir?: string): Promise<{ mounted: boolean; cache_path: string; total_size_gb: number }>
  confirmDriveAuth(endpoint: string): Promise<{ ok: boolean; endpoint: string }>
  preauthDrive(payload?: PreauthDrivePayload): Promise<DrivePreauthStatus>
  getDrivePreauth(): Promise<DrivePreauthStatus>
  cancelDrivePreauth(): Promise<DrivePreauthStatus>
  execOnRuntime(endpoint: string, code: string, timeoutSec?: number): Promise<ExecResponse>
  syncArtifact(
    endpoint: string,
    payload: {
      remote_path: string
      workspace: string
      connection_id?: string
      session_id?: string
      output_dir?: string
    },
  ): Promise<SyncedArtifact>
}

export function createColabApi(ctx: AstrorderPluginContext): ColabApiClient {
  const req = <T,>(subpath: string, init?: RequestInit): Promise<T> =>
    ctx.api.fetchExt<T>(subpath, init)

  return {
    getOverview(refresh = false) {
      return req<OverviewResponse>(refresh ? '/overview?refresh=1' : '/overview')
    },
    refresh() {
      return req<OverviewResponse>('/refresh', { method: 'POST' })
    },
    async listBots() {
      const res = await req<{ items?: BotOption[] }>('/bots')
      return Array.isArray(res?.items) ? res.items : []
    },
    startAuthFlow(mode: 'loopback' | 'remote' = 'loopback') {
      return req<AuthFlowSession>('/auth/start', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ mode }),
      })
    },
    getAuthFlowSession() {
      return req<AuthFlowSession>('/auth/session')
    },
    exchangeAuthCode(code: string) {
      return req<ProbeReport>('/auth/exchange', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ code }),
      })
    },
    testConnection() {
      return req<ProbeReport>('/auth/test', { method: 'POST' })
    },
    disconnectAccount() {
      return req<{ ok: boolean }>('/auth/disconnect', { method: 'POST' })
    },
    getSettings() {
      return req<ColabSettings>('/settings')
    },
    updateSettings(settings: ColabSettings) {
      return req<ColabSettings>('/settings', {
        method: 'PUT',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify(settings),
      })
    },
    createJob(payload: CreateJobPayload) {
      return req<ComputeJob>('/jobs', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify(payload),
      })
    },
    getJob(jobId: string) {
      return req<ComputeJob>(`/jobs/${encodeURIComponent(jobId)}`)
    },
    updateJob(jobId: string, payload: UpdateJobPayload) {
      return req<ComputeJob>(`/jobs/${encodeURIComponent(jobId)}`, {
        method: 'PATCH',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify(payload),
      })
    },
    cancelJob(jobId: string, releaseRuntime = true) {
      return req<ComputeJob>(`/jobs/${encodeURIComponent(jobId)}/cancel`, {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ release_runtime: releaseRuntime }),
      })
    },
    fallbackJob(jobId: string) {
      return req<ComputeJob>(`/jobs/${encodeURIComponent(jobId)}/fallback`, {
        method: 'POST',
      })
    },
    unassignRuntime(endpoint: string) {
      return req<{ ok: boolean; endpoint: string }>(
        `/runtimes/${encodeURIComponent(endpoint)}/unassign`,
        { method: 'POST' },
      )
    },
    setRuntimeGuard(endpoint: string, idleReleaseMinutes: number) {
      return req<RuntimeInstance>(
        `/runtimes/${encodeURIComponent(endpoint)}/guard`,
        {
          method: 'POST',
          headers: { 'Content-Type': 'application/json' },
          body: JSON.stringify({ idle_release_minutes: idleReleaseMinutes }),
        },
      )
    },
    setRuntimeRelayProtect(endpoint: string, protectedFlag: boolean) {
      return req<RuntimeInstance>(
        `/runtimes/${encodeURIComponent(endpoint)}/relay-protect`,
        {
          method: 'POST',
          headers: { 'Content-Type': 'application/json' },
          body: JSON.stringify({ protected: protectedFlag }),
        },
      )
    },
    handoffRuntime(endpoint: string, payload: HandoffRuntimePayload) {
      return req<HandoffRuntimeResponse>(
        `/runtimes/${encodeURIComponent(endpoint)}/handoff`,
        {
          method: 'POST',
          headers: { 'Content-Type': 'application/json' },
          body: JSON.stringify(payload),
        },
      )
    },
    unassignAll() {
      return req<{ ok: boolean; released: number; errors?: string[] }>(
        '/runtimes/unassign-all',
        { method: 'POST' },
      )
    },
    probeRuntime(endpoint: string) {
      return req<{ ok: boolean }>(`/runtimes/${encodeURIComponent(endpoint)}/probe`, {
        method: 'POST',
      })
    },
    mountDrive(endpoint: string, driveCacheDir?: string) {
      return req<{ mounted: boolean; cache_path: string; total_size_gb: number }>(
        `/runtimes/${encodeURIComponent(endpoint)}/mount-drive`,
        {
          method: 'POST',
          headers: { 'Content-Type': 'application/json' },
          body: JSON.stringify({ drive_cache_dir: driveCacheDir || '' }),
        },
      )
    },
    confirmDriveAuth(endpoint: string) {
      return req<{ ok: boolean; endpoint: string }>(
        `/runtimes/${encodeURIComponent(endpoint)}/drive-auth-continue`,
        { method: 'POST' },
      )
    },
    preauthDrive(payload?: PreauthDrivePayload) {
      return req<DrivePreauthStatus>('/drive/preauth', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify(payload || {}),
      })
    },
    getDrivePreauth() {
      return req<DrivePreauthStatus>('/drive/preauth')
    },
    cancelDrivePreauth() {
      return req<DrivePreauthStatus>('/drive/preauth/cancel', { method: 'POST' })
    },
    execOnRuntime(endpoint: string, code: string, timeoutSec = 300) {
      return req<ExecResponse>(`/runtimes/${encodeURIComponent(endpoint)}/exec`, {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ code, timeout_sec: timeoutSec }),
      })
    },
    syncArtifact(endpoint, payload) {
      return req<SyncedArtifact>(`/runtimes/${encodeURIComponent(endpoint)}/sync`, {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify(payload),
      })
    },
  }
}
