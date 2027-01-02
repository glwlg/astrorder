import type { ExtensionSettings, RemoteCommand, WatchRuleCatalogEntry } from '../shared/types'

export const WS_READY_STATE_CONNECTING = 0
export const WS_READY_STATE_OPEN = 1
export const WS_READY_STATE_CLOSING = 2
export const WS_READY_STATE_CLOSED = 3

export const WS_CLOSE_UNAUTHORIZED = 4401

export const WS_PING_INTERVAL_MS = 20_000
export const WS_PONG_TIMEOUT_MS = 10_000
export const WS_WELCOME_TIMEOUT_MS = 8_000
export const WS_BACKOFF_INITIAL_MS = 1_000
export const WS_BACKOFF_MAX_MS = 15_000
export const WS_OPEN_FAILURES_FOR_HTTP_FALLBACK = 3

export interface WsBridgeTabSummary {
  id: number
  title: string
  url: string
  active?: boolean
}

export interface WsBridgeResultPayload {
  ok: boolean
  data?: unknown
  error?: string
}

export type WsProgressReporter = (step: string, message: string) => void
export type WsResultSender = (result: WsBridgeResultPayload) => Promise<void>

export interface WsCloseEventLike {
  code?: number
  reason?: string
}

export interface WsMessageEventLike {
  data: unknown
}

export interface WsBridgeSocket {
  readonly readyState: number
  onopen: ((ev?: unknown) => void) | null
  onmessage: ((ev: WsMessageEventLike) => void) | null
  onerror: ((ev?: unknown) => void) | null
  onclose: ((ev: WsCloseEventLike) => void) | null
  send(data: string): void
  close(code?: number, reason?: string): void
}

export type WsBridgeSocketCtor = new (url: string) => WsBridgeSocket

export interface WsBridgeTimers {
  setTimeout: (fn: () => void, ms: number) => ReturnType<typeof setTimeout>
  clearTimeout: (id: ReturnType<typeof setTimeout>) => void
  setInterval: (fn: () => void, ms: number) => ReturnType<typeof setInterval>
  clearInterval: (id: ReturnType<typeof setInterval>) => void
  now: () => number
}

export interface SentinelWsBridgeOptions {
  getSettings: () => Promise<ExtensionSettings> | ExtensionSettings
  getTabs: () => Promise<WsBridgeTabSummary[]> | WsBridgeTabSummary[]
  getCatalogRules: () => Promise<WatchRuleCatalogEntry[]> | WatchRuleCatalogEntry[]
  getVersion: () => string
  onCommand: (
    cmd: RemoteCommand,
    reportProgress: WsProgressReporter,
    sendResult: WsResultSender,
  ) => void | Promise<void>
  postResultFallback: (
    settings: ExtensionSettings,
    commandId: string,
    result: WsBridgeResultPayload,
  ) => Promise<void>
  syncCatalogFallback: (
    settings: ExtensionSettings,
    rules: WatchRuleCatalogEntry[],
  ) => Promise<unknown>
  onConnected?: () => void
  onHttpFallback?: () => void
  WebSocketCtor?: WsBridgeSocketCtor
  timers?: Partial<WsBridgeTimers>
  pingIntervalMs?: number
  pongTimeoutMs?: number
  welcomeTimeoutMs?: number
  initialBackoffMs?: number
  maxBackoffMs?: number
  openFailuresForFallback?: number
}

const DEFAULT_TIMERS: WsBridgeTimers = {
  setTimeout: (fn, ms) => globalThis.setTimeout(fn, ms),
  clearTimeout: (id) => globalThis.clearTimeout(id),
  setInterval: (fn, ms) => globalThis.setInterval(fn, ms),
  clearInterval: (id) => globalThis.clearInterval(id),
  now: () => Date.now(),
}

/**
 * Converts an Astrorder HTTP(S) server URL into the Web Sentinel WS bridge URL.
 * Never embeds pairing tokens in the URL query string — authentication happens
 * exclusively via the initial JSON `hello` frame after the socket opens.
 */
export function buildBridgeWsUrl(serverUrl: string): string | null {
  const trimmed = (serverUrl || '').trim()
  if (!trimmed) return null
  try {
    const parsed = new URL(trimmed)
    const proto = parsed.protocol.toLowerCase()
    if (proto === 'http:') {
      parsed.protocol = 'ws:'
    } else if (proto === 'https:') {
      parsed.protocol = 'wss:'
    } else if (proto !== 'ws:' && proto !== 'wss:') {
      return null
    }
    const basePath = parsed.pathname.replace(/\/+$/, '')
    const suffix = '/api/v1/web-sentinel/bridge/ws'
    parsed.pathname = basePath.endsWith(suffix) ? basePath : `${basePath}${suffix}`
    parsed.search = ''
    parsed.hash = ''
    return parsed.toString()
  } catch {
    return null
  }
}

function isPromiseLike<T>(value: Promise<T> | T): value is Promise<T> {
  return Boolean(value && typeof (value as Promise<T>).then === 'function')
}

function normalizeIncomingCommand(frame: Record<string, unknown>): RemoteCommand | null {
  const candidate =
    frame.command && typeof frame.command === 'object'
      ? (frame.command as Record<string, unknown>)
      : frame
  const id = typeof candidate.id === 'string' ? candidate.id.trim() : ''
  const action = typeof candidate.action === 'string' ? candidate.action.trim() : ''
  if (!id || !action) return null
  const payload =
    candidate.payload && typeof candidate.payload === 'object'
      ? (candidate.payload as Record<string, unknown>)
      : undefined
  const created_at =
    typeof candidate.created_at === 'string' && candidate.created_at.trim()
      ? candidate.created_at.trim()
      : new Date().toISOString()
  const expires_at =
    typeof candidate.expires_at === 'string' && candidate.expires_at.trim()
      ? candidate.expires_at.trim()
      : undefined
  return {
    id,
    action: action as RemoteCommand['action'],
    payload,
    created_at,
    expires_at,
  }
}

function settingsFingerprint(settings: ExtensionSettings): string {
  return `${(settings.serverUrl || '').trim().replace(/\/+$/, '')}::${(settings.pairingToken || '').trim()}`
}

export class SentinelWsBridge {
  private readonly options: SentinelWsBridgeOptions
  private readonly timers: WsBridgeTimers
  private readonly pingIntervalMs: number
  private readonly pongTimeoutMs: number
  private readonly welcomeTimeoutMs: number
  private readonly initialBackoffMs: number
  private readonly maxBackoffMs: number
  private readonly openFailuresForFallback: number

  private ws: WsBridgeSocket | null = null
  private authenticated = false
  private disposed = false
  private connectInFlight: Promise<void> | null = null

  private activeSettingsKey = ''
  private authPausedKey: string | null = null

  private reconnectTimer: ReturnType<typeof setTimeout> | null = null
  private pingTimer: ReturnType<typeof setInterval> | null = null
  private pongWatchdogTimer: ReturnType<typeof setTimeout> | null = null
  private welcomeWatchdogTimer: ReturnType<typeof setTimeout> | null = null

  private reconnectAttempt = 0
  private consecutiveOpenFailures = 0

  constructor(options: SentinelWsBridgeOptions) {
    this.options = options
    this.timers = { ...DEFAULT_TIMERS, ...(options.timers || {}) }
    this.pingIntervalMs = options.pingIntervalMs ?? WS_PING_INTERVAL_MS
    this.pongTimeoutMs = options.pongTimeoutMs ?? WS_PONG_TIMEOUT_MS
    this.welcomeTimeoutMs = options.welcomeTimeoutMs ?? WS_WELCOME_TIMEOUT_MS
    this.initialBackoffMs = options.initialBackoffMs ?? WS_BACKOFF_INITIAL_MS
    this.maxBackoffMs = options.maxBackoffMs ?? WS_BACKOFF_MAX_MS
    this.openFailuresForFallback = options.openFailuresForFallback ?? WS_OPEN_FAILURES_FOR_HTTP_FALLBACK
  }

  public isConnected(): boolean {
    return Boolean(this.ws && this.ws.readyState === WS_READY_STATE_OPEN && this.authenticated)
  }

  public isAuthPaused(): boolean {
    return this.authPausedKey !== null
  }

  public getConsecutiveOpenFailures(): number {
    return this.consecutiveOpenFailures
  }

  public async ensureConnected(opts?: { force?: boolean }): Promise<void> {
    if (this.disposed) return

    if (
      this.ws &&
      (this.ws.readyState === WS_READY_STATE_CONNECTING ||
        this.ws.readyState === WS_READY_STATE_OPEN)
    ) {
      return
    }

    if (this.connectInFlight) {
      return this.connectInFlight
    }

    const task = this.connectInternal(Boolean(opts?.force))
    this.connectInFlight = task
    try {
      await task
    } finally {
      if (this.connectInFlight === task) {
        this.connectInFlight = null
      }
    }
  }

  public async handleSettingsChanged(): Promise<void> {
    if (this.disposed) return
    const settings = await this.readSettingsSafe()
    if (!settings) {
      this.teardownSocket(true)
      return
    }
    const nextKey = settingsFingerprint(settings)
    const configured = Boolean(settings.serverUrl?.trim() && settings.pairingToken?.trim())

    if (this.authPausedKey !== null && this.authPausedKey !== nextKey) {
      this.authPausedKey = null
    }

    if (!configured) {
      this.activeSettingsKey = ''
      this.reconnectAttempt = 0
      this.consecutiveOpenFailures = 0
      this.teardownSocket(true)
      return
    }

    const changed = nextKey !== this.activeSettingsKey
    if (changed) {
      this.reconnectAttempt = 0
      this.consecutiveOpenFailures = 0
      this.teardownSocket(true)
      await this.ensureConnected({ force: true })
    } else if (!this.isConnected() && this.authPausedKey === null) {
      await this.ensureConnected({ force: true })
    }
  }

  public sendProgress(commandId: string, step: string, message: string): boolean {
    if (!commandId || !this.isConnected()) return false
    return this.sendJsonFrame({
      type: 'command_progress',
      command_id: commandId,
      step,
      message,
    })
  }

  public async sendResult(
    commandId: string,
    result: WsBridgeResultPayload,
    settingsOverride?: ExtensionSettings,
  ): Promise<void> {
    if (commandId && this.isConnected()) {
      const sent = this.sendJsonFrame({
        type: 'command_result',
        command_id: commandId,
        ok: result.ok,
        ...(result.data !== undefined ? { data: result.data } : {}),
        ...(result.error !== undefined ? { error: result.error } : {}),
      })
      if (sent) return
    }

    const settings = settingsOverride || (await this.readSettingsSafe())
    if (!settings?.serverUrl?.trim() || !settings?.pairingToken?.trim()) return
    await this.options.postResultFallback(settings, commandId, result)
  }

  public async syncCatalog(
    rules?: WatchRuleCatalogEntry[],
    settingsOverride?: ExtensionSettings,
  ): Promise<boolean> {
    const catalogRules = rules ?? (await this.readCatalogRulesSafe())
    if (this.isConnected()) {
      const sent = this.sendJsonFrame({
        type: 'catalog',
        rules: catalogRules,
      })
      if (sent) return true
    }

    const settings = settingsOverride || (await this.readSettingsSafe())
    if (!settings?.serverUrl?.trim() || !settings?.pairingToken?.trim()) {
      return false
    }
    await this.options.syncCatalogFallback(settings, catalogRules)
    return true
  }

  public dispose(): void {
    this.disposed = true
    this.teardownSocket(true)
  }

  private async connectInternal(force: boolean): Promise<void> {
    const settings = await this.readSettingsSafe()
    if (this.disposed || !settings) return

    const token = (settings.pairingToken || '').trim()
    const wsUrl = buildBridgeWsUrl(settings.serverUrl)
    if (!wsUrl || !token) return

    const key = settingsFingerprint(settings)
    if (this.authPausedKey !== null) {
      if (this.authPausedKey === key) {
        return
      }
      this.authPausedKey = null
      this.reconnectAttempt = 0
      this.consecutiveOpenFailures = 0
    }

    if (
      this.ws &&
      (this.ws.readyState === WS_READY_STATE_CONNECTING ||
        this.ws.readyState === WS_READY_STATE_OPEN)
    ) {
      return
    }

    if (this.reconnectTimer !== null) {
      if (!force) return
      this.clearReconnectTimer()
    }

    const WebSocketCtor = this.resolveWebSocketCtor()
    if (!WebSocketCtor) {
      this.consecutiveOpenFailures += 1
      if (this.consecutiveOpenFailures >= this.openFailuresForFallback) {
        this.options.onHttpFallback?.()
      }
      this.scheduleReconnect()
      return
    }

    this.activeSettingsKey = key
    this.authenticated = false

    let socket: WsBridgeSocket
    try {
      socket = new WebSocketCtor(wsUrl)
    } catch {
      this.consecutiveOpenFailures += 1
      if (this.consecutiveOpenFailures >= this.openFailuresForFallback) {
        this.options.onHttpFallback?.()
      }
      this.scheduleReconnect()
      return
    }

    this.ws = socket
    let everAuthenticated = false
    let closeHandled = false

    const handleClose = (ev?: WsCloseEventLike) => {
      if (closeHandled) return
      closeHandled = true
      this.stopHeartbeatTimers()
      if (this.ws === socket) {
        this.ws = null
        this.authenticated = false
      }
      if (this.disposed) return

      const code = typeof ev?.code === 'number' ? ev.code : 1006
      if (code === WS_CLOSE_UNAUTHORIZED) {
        this.authPausedKey = key
        this.clearReconnectTimer()
        return
      }

      if (!everAuthenticated) {
        this.consecutiveOpenFailures += 1
        if (this.consecutiveOpenFailures >= this.openFailuresForFallback) {
          this.options.onHttpFallback?.()
        }
      }

      this.scheduleReconnect()
    }

    const forceCloseBrokenSocket = (code: number, reason: string) => {
      if (this.disposed || this.ws !== socket) return
      try {
        socket.close(code, reason)
      } catch {
        // ignore close errors
      }
      handleClose({ code, reason })
    }

    socket.onopen = () => {
      if (this.disposed || this.ws !== socket) return

      const sendHelloAndStartPing = (tabs: WsBridgeTabSummary[]) => {
        if (this.disposed || this.ws !== socket || socket.readyState !== WS_READY_STATE_OPEN) {
          return
        }
        const sent = this.sendJsonFrameOnSocket(socket, {
          type: 'hello',
          token,
          version: this.options.getVersion(),
          tabs,
        })
        if (!sent) {
          forceCloseBrokenSocket(4001, 'hello send failed')
          return
        }
        this.armWelcomeWatchdog(socket, () => forceCloseBrokenSocket(4001, 'welcome timeout'))
        this.startPingTimer(socket, (reason = 'pong timeout') => forceCloseBrokenSocket(4000, reason))
      }

      try {
        const tabsOrPromise = this.options.getTabs()
        if (isPromiseLike(tabsOrPromise)) {
          void (async () => {
            try {
              const tabs = await tabsOrPromise
              sendHelloAndStartPing(Array.isArray(tabs) ? tabs : [])
            } catch {
              sendHelloAndStartPing([])
            }
          })()
        } else {
          sendHelloAndStartPing(Array.isArray(tabsOrPromise) ? tabsOrPromise : [])
        }
      } catch {
        sendHelloAndStartPing([])
      }
    }

    socket.onmessage = (ev: WsMessageEventLike) => {
      if (this.disposed || this.ws !== socket) return
      if (typeof ev?.data !== 'string') return
      let parsed: unknown
      try {
        parsed = JSON.parse(ev.data)
      } catch {
        return
      }
      if (!parsed || typeof parsed !== 'object') return
      const frame = parsed as Record<string, unknown>
      const type = typeof frame.type === 'string' ? frame.type : ''

      if (type === 'welcome') {
        everAuthenticated = true
        this.authenticated = true
        this.reconnectAttempt = 0
        this.consecutiveOpenFailures = 0
        this.authPausedKey = null
        this.clearWelcomeWatchdog()
        this.clearPongWatchdog()
        this.sendCatalogOnWelcome(socket)
        try {
          this.options.onConnected?.()
        } catch {
          // ignore onConnected callback errors
        }
        return
      }

      if (type === 'pong') {
        this.clearPongWatchdog()
        return
      }

      if (type === 'command') {
        const cmd = normalizeIncomingCommand(frame)
        if (!cmd) return
        if (cmd.expires_at) {
          const expMs = Date.parse(cmd.expires_at)
          if (Number.isFinite(expMs) && this.timers.now() > expMs) {
            return
          }
        }
        const reportProgress: WsProgressReporter = (step, message) => {
          this.sendProgress(cmd.id, step, message)
        }
        const sendResult: WsResultSender = async (result) => {
          await this.sendResult(cmd.id, result)
        }
        try {
          void this.options.onCommand(cmd, reportProgress, sendResult)
        } catch {
          // Command handler errors are reported by the handler itself
        }
      }
    }

    socket.onerror = () => {
      if (this.ws !== socket) return
      this.stopHeartbeatTimers()
      if (!closeHandled && socket.readyState !== WS_READY_STATE_CLOSED) {
        try {
          socket.close()
        } catch {
          handleClose({ code: 1006 })
        }
      }
    }

    socket.onclose = (ev: WsCloseEventLike) => {
      handleClose(ev)
    }
  }

  private sendCatalogOnWelcome(socket: WsBridgeSocket): void {
    const sendRules = (rules: WatchRuleCatalogEntry[]) => {
      if (
        this.disposed ||
        this.ws !== socket ||
        !this.authenticated ||
        socket.readyState !== WS_READY_STATE_OPEN
      ) {
        return
      }
      this.sendJsonFrameOnSocket(socket, {
        type: 'catalog',
        rules,
      })
    }

    try {
      const rulesOrPromise = this.options.getCatalogRules()
      if (isPromiseLike(rulesOrPromise)) {
        void (async () => {
          try {
            const rules = await rulesOrPromise
            sendRules(Array.isArray(rules) ? rules : [])
          } catch {
            // ignore catalog sync errors on welcome
          }
        })()
      } else {
        sendRules(Array.isArray(rulesOrPromise) ? rulesOrPromise : [])
      }
    } catch {
      // ignore catalog sync errors on welcome
    }
  }

  private startPingTimer(socket: WsBridgeSocket, onBroken: (reason?: string) => void): void {
    if (this.pingTimer !== null) {
      this.timers.clearInterval(this.pingTimer)
      this.pingTimer = null
    }
    this.clearPongWatchdog()
    this.pingTimer = this.timers.setInterval(() => {
      if (this.disposed || this.ws !== socket || socket.readyState !== WS_READY_STATE_OPEN) {
        this.stopHeartbeatTimers()
        return
      }

      const sendPing = (tabs: WsBridgeTabSummary[]) => {
        if (this.disposed || this.ws !== socket || socket.readyState !== WS_READY_STATE_OPEN) {
          return
        }
        const sent = this.sendJsonFrameOnSocket(socket, {
          type: 'ping',
          tabs,
        })
        if (!sent) {
          onBroken('ping send failed')
          return
        }
        this.armPongWatchdog(socket, () => onBroken('pong timeout'))
      }

      try {
        const tabsOrPromise = this.options.getTabs()
        if (isPromiseLike(tabsOrPromise)) {
          void (async () => {
            try {
              const tabs = await tabsOrPromise
              sendPing(Array.isArray(tabs) ? tabs : [])
            } catch {
              sendPing([])
            }
          })()
        } else {
          sendPing(Array.isArray(tabsOrPromise) ? tabsOrPromise : [])
        }
      } catch {
        sendPing([])
      }
    }, this.pingIntervalMs)
  }

  private armWelcomeWatchdog(socket: WsBridgeSocket, onWelcomeTimeout: () => void): void {
    this.clearWelcomeWatchdog()
    this.welcomeWatchdogTimer = this.timers.setTimeout(() => {
      this.welcomeWatchdogTimer = null
      if (this.disposed || this.ws !== socket || this.authenticated) return
      onWelcomeTimeout()
    }, this.welcomeTimeoutMs)
  }

  private clearWelcomeWatchdog(): void {
    if (this.welcomeWatchdogTimer !== null) {
      this.timers.clearTimeout(this.welcomeWatchdogTimer)
      this.welcomeWatchdogTimer = null
    }
  }

  private armPongWatchdog(socket: WsBridgeSocket, onPongTimeout: () => void): void {
    this.clearPongWatchdog()
    this.pongWatchdogTimer = this.timers.setTimeout(() => {
      this.pongWatchdogTimer = null
      if (this.disposed || this.ws !== socket) return
      onPongTimeout()
    }, this.pongTimeoutMs)
  }

  private clearPongWatchdog(): void {
    if (this.pongWatchdogTimer !== null) {
      this.timers.clearTimeout(this.pongWatchdogTimer)
      this.pongWatchdogTimer = null
    }
  }

  private stopHeartbeatTimers(): void {
    if (this.pingTimer !== null) {
      this.timers.clearInterval(this.pingTimer)
      this.pingTimer = null
    }
    this.clearWelcomeWatchdog()
    this.clearPongWatchdog()
  }

  private clearReconnectTimer(): void {
    if (this.reconnectTimer !== null) {
      this.timers.clearTimeout(this.reconnectTimer)
      this.reconnectTimer = null
    }
  }

  private scheduleReconnect(): void {
    if (this.disposed || this.authPausedKey !== null) return
    if (this.reconnectTimer !== null) return
    const delayMs = Math.min(
      this.maxBackoffMs,
      this.initialBackoffMs * Math.pow(2, this.reconnectAttempt),
    )
    this.reconnectAttempt += 1
    this.reconnectTimer = this.timers.setTimeout(() => {
      this.reconnectTimer = null
      void this.ensureConnected()
    }, delayMs)
  }

  private teardownSocket(clearReconnect: boolean): void {
    this.stopHeartbeatTimers()
    if (clearReconnect) {
      this.clearReconnectTimer()
    }
    const existing = this.ws
    this.ws = null
    this.authenticated = false
    if (existing) {
      existing.onopen = null
      existing.onmessage = null
      existing.onerror = null
      existing.onclose = null
      try {
        existing.close(1000, 'client reset')
      } catch {
        // ignore close errors
      }
    }
  }

  private sendJsonFrame(payload: Record<string, unknown>): boolean {
    const socket = this.ws
    if (!socket || socket.readyState !== WS_READY_STATE_OPEN) return false
    const sent = this.sendJsonFrameOnSocket(socket, payload)
    if (!sent && this.ws === socket) {
      try {
        socket.close(4000, 'send failed')
      } catch {
        // ignore close errors
      }
    }
    return sent
  }

  private sendJsonFrameOnSocket(socket: WsBridgeSocket, payload: Record<string, unknown>): boolean {
    if (socket.readyState !== WS_READY_STATE_OPEN) return false
    try {
      socket.send(JSON.stringify(payload))
      return true
    } catch {
      return false
    }
  }

  private resolveWebSocketCtor(): WsBridgeSocketCtor | null {
    if (this.options.WebSocketCtor) return this.options.WebSocketCtor
    if (typeof globalThis.WebSocket === 'function') {
      return globalThis.WebSocket as unknown as WsBridgeSocketCtor
    }
    return null
  }

  private async readSettingsSafe(): Promise<ExtensionSettings | null> {
    try {
      return await this.options.getSettings()
    } catch {
      return null
    }
  }

  private async readCatalogRulesSafe(): Promise<WatchRuleCatalogEntry[]> {
    try {
      const rules = await this.options.getCatalogRules()
      return Array.isArray(rules) ? rules : []
    } catch {
      return []
    }
  }
}
