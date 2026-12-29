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
  bound_agent_id?: string
  bound_session_id?: string
  bound_session_title?: string
  bound_client_kind?: string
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
  chat_agent_id?: string
  chat_session_id?: string
  chat_session_title?: string
  chat_client_kind?: string
  status: string
  created_at: string
}

export interface ChatSessionRef {
  id?: string
  agent_id?: string
  title?: string
  workspace?: string
  connection_id?: string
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
  decision_model_configured?: boolean
  decision_model_name?: string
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
  decision?: string
  decision_reason?: string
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
  activeSessionByChat: Record<string, string>
  codeRuns: Record<string, CodeBlockRunState>
}

let pluginCtx: AstrorderPluginContext | null = null
let lastReportedChatKey = ''
let lastReportedChatTitle = ''
let lastReportedChatAt = 0

let state: BastionStoreState = {
  status: null,
  loading: false,
  error: null,
  activeSessionId: '',
  activeSessionByChat: {},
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
    lastReportedChatKey = ''
    lastReportedChatTitle = ''
    lastReportedChatAt = 0
    state = {
      status: null,
      loading: false,
      error: null,
      activeSessionId: '',
      activeSessionByChat: {},
      codeRuns: {},
    }
    emit()
  }
}

export function getBastionPluginContext(): AstrorderPluginContext | null {
  return pluginCtx
}

export function getBastionStoreSnapshot(): BastionStoreState {
  return state
}

export function chatScopeKey(chat?: ChatSessionRef | null): string {
  const sid = chat?.id?.trim() || ''
  if (!sid) return ''
  const aid = chat?.agent_id?.trim() || ''
  return `${aid}::${sid}`
}

export function sessionMatchesChat(
  sess: Pick<BastionSessionSummary, 'bound_agent_id' | 'bound_session_id'>,
  chat?: ChatSessionRef | null,
): boolean {
  const chatId = chat?.id?.trim() || ''
  const boundId = sess.bound_session_id?.trim() || ''
  if (!chatId || !boundId || boundId !== chatId) return false
  const chatAgent = chat?.agent_id?.trim() || ''
  const boundAgent = sess.bound_agent_id?.trim() || ''
  if (chatAgent && boundAgent && chatAgent !== boundAgent) return false
  return true
}

export function approvalMatchesChat(
  item: Pick<BastionApprovalItem, 'chat_agent_id' | 'chat_session_id' | 'session_id'>,
  chat?: ChatSessionRef | null,
  sessions?: BastionSessionSummary[],
): boolean {
  const chatId = chat?.id?.trim() || ''
  if (!chatId) return false
  const approvalChatId = item.chat_session_id?.trim() || ''
  if (approvalChatId) {
    if (approvalChatId !== chatId) return false
    const chatAgent = chat?.agent_id?.trim() || ''
    const approvalAgent = item.chat_agent_id?.trim() || ''
    if (chatAgent && approvalAgent && chatAgent !== approvalAgent) return false
    return true
  }
  const boundSess = (sessions || []).find((s) => s.id === item.session_id)
  if (boundSess?.bound_session_id) {
    return sessionMatchesChat(boundSess, chat)
  }
  return false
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

export function setActiveBastionSession(sessionId: string, chatScope?: string) {
  const scope = chatScope?.trim() || ''
  if (scope) {
    if (state.activeSessionByChat[scope] === sessionId && state.activeSessionId === sessionId) return
    state = {
      ...state,
      activeSessionId: sessionId,
      activeSessionByChat: {
        ...state.activeSessionByChat,
        [scope]: sessionId,
      },
    }
    emit()
    return
  }
  if (state.activeSessionId === sessionId) return
  state = { ...state, activeSessionId: sessionId }
  emit()
}

export function isNativeMyGoClientKind(kind?: string | null): boolean {
  const norm = (kind || '').trim().toLowerCase()
  return norm === 'mygo' || norm === 'native' || norm === 'desktop-mygo'
}

export function isWebViewActivelyFocused(): boolean {
  if (typeof document === 'undefined') return false
  if (document.visibilityState !== 'visible') return false
  if (typeof document.hasFocus === 'function' && !document.hasFocus()) return false
  return true
}

export async function reportActiveChatSession(chat?: ChatSessionRef | null): Promise<void> {
  if (!pluginCtx || !chat?.id) return
  if (!isWebViewActivelyFocused()) return
  const key = chatScopeKey(chat)
  const title = chat.title?.trim() || ''
  const now = Date.now()
  if (key === lastReportedChatKey && title === lastReportedChatTitle && now - lastReportedChatAt < 15_000) {
    return
  }
  lastReportedChatKey = key
  lastReportedChatTitle = title
  lastReportedChatAt = now
  try {
    await pluginCtx.api.fetchExt('/active-chat', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({
        agent_id: chat.agent_id || '',
        session_id: chat.id,
        session_title: title,
        client_kind: 'webview',
        focused: true,
      }),
    })
  } catch {
    // non-fatal; backend also tracks view-lease
  }
}

export async function bindBastionSession(
  bastionSessionId: string,
  chat?: ChatSessionRef | null,
): Promise<void> {
  if (!pluginCtx) return
  await pluginCtx.api.fetchExt(`/sessions/${encodeURIComponent(bastionSessionId)}/bind`, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({
      agent_id: chat?.agent_id || '',
      session_id: chat?.id || '',
      session_title: chat?.title || '',
      client_kind: 'webview',
    }),
  })
  const scope = chatScopeKey(chat)
  if (scope) {
    setActiveBastionSession(bastionSessionId, scope)
  }
  await refreshBastionStatus()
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
