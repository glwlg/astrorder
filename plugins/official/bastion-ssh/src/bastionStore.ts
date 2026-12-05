import { useSyncExternalStore } from 'react'
import type { AstrorderPluginContext } from '@astrorder/sdk'

export interface BastionConfig {
  policy: 'manual' | 'readonly_auto'
  fallback_putty_path?: string
  default_timeout_sec?: number
}

export interface BastionSessionSummary {
  id: string
  title: string
  host: string
  port: number
  username: string
  client_type?: 'direct_ssh' | 'xshell' | 'securecrt'
  state: 'connected' | 'closed'
  connected_at: string
  last_active_at: string
  closed_at?: string
  close_reason?: string
  tail_preview?: string
  busy?: boolean
}

export interface BastionApprovalItem {
  id: string
  session_id: string
  session_title: string
  host: string
  command: string
  risk: 'readonly' | 'write' | 'dangerous'
  reason: string
  caller_agent?: string
  status: string
  created_at: string
}

export interface BastionLaunchDiagnostic {
  timestamp: string
  host: string
  port: number
  username: string
  title?: string
  sanitized_args?: string[]
  ok: boolean
  session_id?: string
  error?: string
}

export interface BastionStatusSnapshot {
  ok: boolean
  bridge_exe_path: string
  bridge_exe_installed?: boolean
  bridge_exe_supported?: boolean
  xshell_script_path?: string
  securecrt_script_path?: string
  bridge_token_file: string
  config: BastionConfig
  connected_count: number
  sessions: BastionSessionSummary[]
  pending_approvals: BastionApprovalItem[]
  diagnostics: BastionLaunchDiagnostic[]
}

export interface BastionExecResult {
  run_id: string
  session_id: string
  ok: boolean
  command: string
  risk: string
  output: string
  exit_code: number
  timed_out?: boolean
  raw?: boolean
  duration_ms: number
}

export interface CodeBlockRunState {
  running: boolean
  sessionId: string
  sessionTitle: string
  result?: BastionExecResult
  error?: string
}

export interface BastionStoreState {
  status: BastionStatusSnapshot | null
  loading: boolean
  error: string | null
  activeSessionId: string
  codeRuns: Record<string, CodeBlockRunState>
}

let pluginCtx: AstrorderPluginContext | null = null

let state: BastionStoreState = {
  status: null,
  loading: false,
  error: null,
  activeSessionId: '',
  codeRuns: {},
}

const listeners = new Set<() => void>()

function emit() {
  for (const fn of listeners) {
    try {
      fn()
    } catch {
      // isolate subscriber error
    }
  }
}

export function setBastionPluginContext(ctx: AstrorderPluginContext | null) {
  pluginCtx = ctx
  if (!ctx) {
    state = {
      status: null,
      loading: false,
      error: null,
      activeSessionId: '',
      codeRuns: {},
    }
    emit()
  }
}

export function getBastionPluginContext(): AstrorderPluginContext | null {
  return pluginCtx
}

export function useBastionStore(): BastionStoreState {
  return useSyncExternalStore(
    (cb) => {
      listeners.add(cb)
      return () => listeners.delete(cb)
    },
    () => state,
    () => state,
  )
}

export function setActiveBastionSession(sessionId: string) {
  if (state.activeSessionId === sessionId) return
  state = { ...state, activeSessionId: sessionId }
  emit()
}

export async function refreshBastionStatus(): Promise<BastionStatusSnapshot | null> {
  if (!pluginCtx) return null
  state = { ...state, loading: true, error: null }
  emit()
  try {
    const snap = await pluginCtx.api.fetchExt<BastionStatusSnapshot>('/status')
    const sessions = snap.sessions || []
    let nextActive = state.activeSessionId
    if (!nextActive || !sessions.some((s) => s.id === nextActive)) {
      const firstOnline = sessions.find((s) => s.state === 'connected') || sessions[0]
      nextActive = firstOnline?.id || ''
    }
    state = {
      ...state,
      status: snap,
      loading: false,
      error: null,
      activeSessionId: nextActive,
    }
    emit()
    return snap
  } catch (err) {
    state = {
      ...state,
      loading: false,
      error: err instanceof Error ? err.message : String(err),
    }
    emit()
    return null
  }
}

export async function updateBastionConfig(cfg: BastionConfig): Promise<void> {
  if (!pluginCtx) return
  const res = await pluginCtx.api.fetchExt<{ ok: boolean; config: BastionConfig }>('/config', {
    method: 'PUT',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify(cfg),
  })
  if (state.status && res.config) {
    state = {
      ...state,
      status: { ...state.status, config: res.config },
    }
    emit()
  }
}

export async function downloadBastionPuttyBridge(): Promise<BastionStatusSnapshot | null> {
  if (!pluginCtx) return null
  const snap = await pluginCtx.api.fetchExt<BastionStatusSnapshot>('/bridge/download', {
    method: 'POST',
  })
  if (snap) {
    state = {
      ...state,
      status: snap,
    }
    emit()
  }
  return snap
}

export async function disconnectBastionSession(sessionId: string): Promise<void> {
  if (!pluginCtx) return
  await pluginCtx.api.fetchExt(`/sessions/${encodeURIComponent(sessionId)}`, {
    method: 'DELETE',
  })
  await refreshBastionStatus()
}

export async function interruptBastionSession(sessionId: string): Promise<void> {
  if (!pluginCtx) return
  await pluginCtx.api.fetchExt(`/sessions/${encodeURIComponent(sessionId)}/interrupt`, {
    method: 'POST',
  })
}

export async function decideBastionApproval(approvalId: string, approve: boolean): Promise<void> {
  if (!pluginCtx) return
  await pluginCtx.api.fetchExt(`/approvals/${encodeURIComponent(approvalId)}/decide`, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ approve }),
  })
  await refreshBastionStatus()
}

export async function fetchBastionTail(sessionId: string, lines = 50): Promise<string> {
  if (!pluginCtx) return ''
  const res = await pluginCtx.api.fetchExt<{ ok: boolean; output: string }>(
    `/sessions/${encodeURIComponent(sessionId)}/tail?lines=${lines}`,
  )
  return res.output || ''
}

let nextWrapperSeq = 1
const wrapperIdMap = new WeakMap<Element, string>()

export function resolveCodeBlockInstanceKey(el: Element | null): string {
  const wrapper = el?.closest('.markdown-code-wrapper')
  if (!wrapper) return ''
  let id = wrapperIdMap.get(wrapper)
  if (!id) {
    id = `bblk_${nextWrapperSeq++}`
    wrapperIdMap.set(wrapper, id)
  }
  return id
}

export async function runBastionCodeBlock(
  key: string,
  sessionId: string,
  sessionTitle: string,
  command: string,
  opts?: { raw?: boolean; sendEnter?: boolean },
): Promise<void> {
  if (!pluginCtx) return
  state = {
    ...state,
    codeRuns: {
      ...state.codeRuns,
      [key]: { running: true, sessionId, sessionTitle },
    },
  }
  emit()

  try {
    const res = await pluginCtx.api.fetchExt<BastionExecResult>(
      `/sessions/${encodeURIComponent(sessionId)}/exec`,
      {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({
          command,
          raw: Boolean(opts?.raw),
          send_enter: opts?.sendEnter,
        }),
      },
    )
    state = {
      ...state,
      codeRuns: {
        ...state.codeRuns,
        [key]: { running: false, sessionId, sessionTitle, result: res },
      },
    }
    emit()
  } catch (err) {
    state = {
      ...state,
      codeRuns: {
        ...state.codeRuns,
        [key]: {
          running: false,
          sessionId,
          sessionTitle,
          error: err instanceof Error ? err.message : String(err),
        },
      },
    }
    emit()
  }
}

export function clearCodeBlockRun(key: string) {
  if (!state.codeRuns[key]) return
  const next = { ...state.codeRuns }
  delete next[key]
  state = { ...state, codeRuns: next }
  emit()
}

export function isDangerousShellCommand(cmd: string): boolean {
  const s = cmd.trim()
  if (!s) return false
  return /(^|[\s;|&])(rm|rmdir|shred|dd|mkfs(\.[a-z0-9]+)?|fdisk|parted|reboot|shutdown|poweroff|halt|kill|pkill|killall|chmod|chown|iptables|nft|firewall-cmd)\b|\b(systemctl\s+(stop|restart|reload|disable)|kubectl\s+(delete|drain|cordon|edit|patch|apply|replace|scale|rollout)|docker\s+(rm|rmi|stop|kill|prune|restart)|sed\s+[^\n]*-i)\b|>\s*\/dev\//i.test(
    s,
  )
}
