import { afterEach, describe, expect, it, vi } from 'vitest'
import { DEFAULT_SETTINGS } from '../shared/storage'
import type { ExtensionSettings, RemoteCommand, WatchRuleCatalogEntry } from '../shared/types'
import {
  buildBridgeWsUrl,
  SentinelWsBridge,
  WS_CLOSE_UNAUTHORIZED,
  WS_PING_INTERVAL_MS,
  WS_PONG_TIMEOUT_MS,
  WS_READY_STATE_CLOSED,
  WS_READY_STATE_CONNECTING,
  WS_READY_STATE_OPEN,
  WS_WELCOME_TIMEOUT_MS,
  type WsBridgeSocket,
  type WsCloseEventLike,
  type WsMessageEventLike,
} from './ws-bridge'

class MockWebSocket implements WsBridgeSocket {
  public static instances: MockWebSocket[] = []

  public readonly url: string
  public readyState = WS_READY_STATE_CONNECTING
  public sent: Array<Record<string, unknown>> = []
  public closedWith: Array<{ code?: number; reason?: string }> = []

  public onopen: ((ev?: unknown) => void) | null = null
  public onmessage: ((ev: WsMessageEventLike) => void) | null = null
  public onerror: ((ev?: unknown) => void) | null = null
  public onclose: ((ev: WsCloseEventLike) => void) | null = null

  constructor(url: string) {
    this.url = url
    MockWebSocket.instances.push(this)
  }

  public send(data: string): void {
    if (this.readyState !== WS_READY_STATE_OPEN) {
      throw new Error('socket not open')
    }
    this.sent.push(JSON.parse(data) as Record<string, unknown>)
  }

  public close(code?: number, reason?: string): void {
    this.closedWith.push({ code, reason })
    if (this.readyState === WS_READY_STATE_CLOSED) return
    this.readyState = WS_READY_STATE_CLOSED
    this.onclose?.({ code: code ?? 1000, reason })
  }

  public simulateOpen(): void {
    this.readyState = WS_READY_STATE_OPEN
    this.onopen?.({})
  }

  public simulateMessage(frame: Record<string, unknown>): void {
    this.onmessage?.({ data: JSON.stringify(frame) })
  }

  public simulateClose(code = 1006, reason = ''): void {
    this.readyState = WS_READY_STATE_CLOSED
    this.onclose?.({ code, reason })
  }

  public simulateHandshakeError(): void {
    this.readyState = WS_READY_STATE_CLOSED
    this.onerror?.({})
    this.onclose?.({ code: 1006, reason: 'upgrade failed' })
  }
}

function makeSettings(overrides: Partial<ExtensionSettings> = {}): ExtensionSettings {
  return {
    ...DEFAULT_SETTINGS,
    serverUrl: 'http://127.0.0.1:30001',
    pairingToken: 'tok_secret_123',
    ...overrides,
  }
}

const sampleCatalog: WatchRuleCatalogEntry[] = [
  {
    id: 'rule_oa_1',
    name: 'OA 待办门户',
    enabled: true,
    url_pattern: 'https://oa.example.com/*',
    target_url: 'https://oa.example.com/todo',
    capture_mode: 'xhr',
    auth_redirect_patterns: '',
    subtypes: [],
    updated_at: '2026-12-09T00:00:00Z',
  },
]

describe('buildBridgeWsUrl', () => {
  it('converts http/https URLs to ws/wss without leaking query tokens', () => {
    expect(buildBridgeWsUrl('http://127.0.0.1:30001')).toBe(
      'ws://127.0.0.1:30001/api/v1/web-sentinel/bridge/ws',
    )
    expect(buildBridgeWsUrl('https://astrorder.example.com/')).toBe(
      'wss://astrorder.example.com/api/v1/web-sentinel/bridge/ws',
    )
    expect(buildBridgeWsUrl('https://astrorder.example.com/proxy/?token=leak#frag')).toBe(
      'wss://astrorder.example.com/proxy/api/v1/web-sentinel/bridge/ws',
    )
    expect(buildBridgeWsUrl('')).toBeNull()
    expect(buildBridgeWsUrl('ftp://example.com')).toBeNull()
  })
})

describe('SentinelWsBridge', () => {
  afterEach(() => {
    MockWebSocket.instances = []
    vi.useRealTimers()
    vi.restoreAllMocks()
  })

  it('authenticates with hello/welcome and immediately pushes rule catalog over WS', async () => {
    const settings = makeSettings({ serverUrl: 'https://hub.example.com' })
    const tabs = [{ id: 7, title: 'OA Portal', url: 'https://oa.example.com/list', active: true }]
    const syncCatalogFallback = vi.fn().mockResolvedValue({ ok: true })
    const postResultFallback = vi.fn().mockResolvedValue(undefined)

    const bridge = new SentinelWsBridge({
      getSettings: () => settings,
      getTabs: () => tabs,
      getCatalogRules: () => sampleCatalog,
      getVersion: () => '2.3.0',
      onCommand: vi.fn(),
      postResultFallback,
      syncCatalogFallback,
      WebSocketCtor: MockWebSocket,
    })

    await bridge.ensureConnected()
    // Idempotent second call while connecting should not spawn a duplicate socket
    await bridge.ensureConnected()

    expect(MockWebSocket.instances).toHaveLength(1)
    const sock = MockWebSocket.instances[0]
    expect(sock.url).toBe('wss://hub.example.com/api/v1/web-sentinel/bridge/ws')
    expect(sock.url).not.toContain('tok_secret_123')

    sock.simulateOpen()
    expect(sock.sent).toHaveLength(1)
    expect(sock.sent[0]).toEqual({
      type: 'hello',
      token: 'tok_secret_123',
      version: '2.3.0',
      tabs,
    })
    expect(bridge.isConnected()).toBe(false)

    sock.simulateMessage({ type: 'welcome', server_time: '2026-12-09T08:00:00Z' })
    expect(bridge.isConnected()).toBe(true)
    expect(sock.sent).toHaveLength(2)
    expect(sock.sent[1]).toEqual({
      type: 'catalog',
      rules: sampleCatalog,
    })
    expect(syncCatalogFallback).not.toHaveBeenCalled()

    bridge.dispose()
  })

  it('sends 20s ping keepalives with fresh tabs, clears watchdog on pong, and reconnects if pong times out', async () => {
    vi.useFakeTimers()
    let tabCounter = 1
    const bridge = new SentinelWsBridge({
      getSettings: () => makeSettings(),
      getTabs: () => [{ id: tabCounter++, title: 'Tab', url: 'https://oa.example.com', active: true }],
      getCatalogRules: () => [],
      getVersion: () => '2.3.0',
      onCommand: vi.fn(),
      postResultFallback: vi.fn().mockResolvedValue(undefined),
      syncCatalogFallback: vi.fn().mockResolvedValue({ ok: true }),
      WebSocketCtor: MockWebSocket,
    })

    await bridge.ensureConnected()
    const sock1 = MockWebSocket.instances[0]
    sock1.simulateOpen()
    sock1.simulateMessage({ type: 'welcome' })
    sock1.sent = []

    // Advance 20s -> first ping sent
    await vi.advanceTimersByTimeAsync(WS_PING_INTERVAL_MS)
    expect(sock1.sent).toEqual([
      {
        type: 'ping',
        tabs: [{ id: 2, title: 'Tab', url: 'https://oa.example.com', active: true }],
      },
    ])

    // Reply with pong before timeout -> connection stays healthy
    sock1.simulateMessage({ type: 'pong' })
    await vi.advanceTimersByTimeAsync(WS_PONG_TIMEOUT_MS + 1000)
    expect(bridge.isConnected()).toBe(true)
    expect(MockWebSocket.instances).toHaveLength(1)

    // Advance to next 20s ping and do NOT reply with pong -> watchdog closes socket and reconnects
    await vi.advanceTimersByTimeAsync(WS_PING_INTERVAL_MS - (WS_PONG_TIMEOUT_MS + 1000))
    expect(sock1.sent).toHaveLength(2)
    await vi.advanceTimersByTimeAsync(WS_PONG_TIMEOUT_MS)
    expect(bridge.isConnected()).toBe(false)
    expect(sock1.closedWith.some((c) => c.code === 4000)).toBe(true)

    // After 1s backoff, reconnect spawns socket #2
    await vi.advanceTimersByTimeAsync(1_000)
    expect(MockWebSocket.instances).toHaveLength(2)

    bridge.dispose()
  })

  it('dispatches instant commands with live progress/result frames and falls back to HTTP when disconnected', async () => {
    const received: RemoteCommand[] = []
    const postResultFallback = vi.fn().mockResolvedValue(undefined)
    const syncCatalogFallback = vi.fn().mockResolvedValue({ ok: true })
    let capturedSendResult: ((res: { ok: boolean; data?: unknown; error?: string }) => Promise<void>) | null = null

    const bridge = new SentinelWsBridge({
      getSettings: () => makeSettings(),
      getTabs: () => [],
      getCatalogRules: () => [],
      getVersion: () => '2.3.0',
      onCommand: async (cmd, reportProgress, sendResult) => {
        received.push(cmd)
        if (cmd.id === 'cmd_ws_1') {
          reportProgress('locating_portal', '正在门户页面定位条目…')
          reportProgress('executing_action', '正在执行「同意」…')
          await sendResult({ ok: true, data: { detail: '已同意' } })
        } else {
          capturedSendResult = sendResult
        }
      },
      postResultFallback,
      syncCatalogFallback,
      WebSocketCtor: MockWebSocket,
    })

    await bridge.ensureConnected()
    const sock = MockWebSocket.instances[0]
    sock.simulateOpen()
    sock.simulateMessage({ type: 'welcome' })
    sock.sent = []

    // Nested command shape
    sock.simulateMessage({
      type: 'command',
      command: {
        id: 'cmd_ws_1',
        action: 'execute_action',
        payload: { item_title: '测试申请单' },
        created_at: new Date().toISOString(),
        expires_at: new Date(Date.now() + 60_000).toISOString(),
      },
    })
    await Promise.resolve()

    expect(received).toHaveLength(1)
    expect(sock.sent).toEqual([
      {
        type: 'command_progress',
        command_id: 'cmd_ws_1',
        step: 'locating_portal',
        message: '正在门户页面定位条目…',
      },
      {
        type: 'command_progress',
        command_id: 'cmd_ws_1',
        step: 'executing_action',
        message: '正在执行「同意」…',
      },
      {
        type: 'command_result',
        command_id: 'cmd_ws_1',
        ok: true,
        data: { detail: '已同意' },
      },
    ])
    expect(postResultFallback).not.toHaveBeenCalled()

    // Flat command shape where socket drops mid-execution -> sendResult falls back to HTTP
    sock.simulateMessage({
      type: 'command',
      id: 'cmd_ws_2',
      action: 'list_tabs',
      created_at: new Date().toISOString(),
    })
    expect(received).toHaveLength(2)

    sock.simulateClose(1006, 'network drop')
    expect(bridge.sendProgress('cmd_ws_2', 'opening_detail', 'should no-op')).toBe(false)
    await capturedSendResult!({ ok: true, data: { tabs: [] } })
    expect(postResultFallback).toHaveBeenCalledWith(
      expect.objectContaining({ pairingToken: 'tok_secret_123' }),
      'cmd_ws_2',
      { ok: true, data: { tabs: [] } },
    )

    // Catalog sync while disconnected also falls back to HTTP
    await bridge.syncCatalog(sampleCatalog)
    expect(syncCatalogFallback).toHaveBeenCalledWith(
      expect.objectContaining({ pairingToken: 'tok_secret_123' }),
      sampleCatalog,
    )

    bridge.dispose()
  })

  it('drops expired commands without invoking onCommand', async () => {
    const nowMs = Date.parse('2026-12-09T08:10:00Z')
    const onCommand = vi.fn()
    const bridge = new SentinelWsBridge({
      getSettings: () => makeSettings(),
      getTabs: () => [],
      getCatalogRules: () => [],
      getVersion: () => '2.3.0',
      onCommand,
      postResultFallback: vi.fn().mockResolvedValue(undefined),
      syncCatalogFallback: vi.fn().mockResolvedValue({ ok: true }),
      WebSocketCtor: MockWebSocket,
      timers: { now: () => nowMs },
    })

    await bridge.ensureConnected()
    const sock = MockWebSocket.instances[0]
    sock.simulateOpen()
    sock.simulateMessage({ type: 'welcome' })

    sock.simulateMessage({
      type: 'command',
      command: {
        id: 'cmd_expired',
        action: 'execute_action',
        created_at: '2026-12-09T08:00:00Z',
        expires_at: '2026-12-09T08:09:59Z',
      },
    })
    expect(onCommand).not.toHaveBeenCalled()

    sock.simulateMessage({
      type: 'command',
      command: {
        id: 'cmd_valid',
        action: 'execute_action',
        created_at: '2026-12-09T08:09:30Z',
        expires_at: '2026-12-09T08:10:30Z',
      },
    })
    expect(onCommand).toHaveBeenCalledTimes(1)
    expect(onCommand.mock.calls[0][0].id).toBe('cmd_valid')

    bridge.dispose()
  })

  it('pauses auto-reconnect on close code 4401 until settings change', async () => {
    vi.useFakeTimers()
    let currentSettings = makeSettings({ pairingToken: 'bad_token' })
    const onHttpFallback = vi.fn()

    const bridge = new SentinelWsBridge({
      getSettings: () => currentSettings,
      getTabs: () => [],
      getCatalogRules: () => [],
      getVersion: () => '2.3.0',
      onCommand: vi.fn(),
      postResultFallback: vi.fn().mockResolvedValue(undefined),
      syncCatalogFallback: vi.fn().mockResolvedValue({ ok: true }),
      onHttpFallback,
      WebSocketCtor: MockWebSocket,
    })

    await bridge.ensureConnected()
    expect(MockWebSocket.instances).toHaveLength(1)
    const sock1 = MockWebSocket.instances[0]
    sock1.simulateOpen()
    sock1.simulateClose(WS_CLOSE_UNAUTHORIZED, 'invalid token')

    expect(bridge.isAuthPaused()).toBe(true)
    expect(onHttpFallback).not.toHaveBeenCalled()

    // Advancing timers and calling ensureConnected(force) must NOT reconnect with the same bad token
    await vi.advanceTimersByTimeAsync(60_000)
    await bridge.ensureConnected({ force: true })
    expect(MockWebSocket.instances).toHaveLength(1)

    // Updating pairingToken unpauses auth and reconnects immediately
    currentSettings = makeSettings({ pairingToken: 'fresh_valid_token' })
    await bridge.handleSettingsChanged()
    expect(bridge.isAuthPaused()).toBe(false)
    expect(MockWebSocket.instances).toHaveLength(2)

    MockWebSocket.instances[1].simulateOpen()
    expect(MockWebSocket.instances[1].sent[0]).toMatchObject({
      type: 'hello',
      token: 'fresh_valid_token',
    })

    bridge.dispose()
  })

  it('reconnects with 1s -> 2s -> 4s -> 8s -> 15s cap backoff, triggers HTTP fallback after 3 open failures, and resets backoff on welcome', async () => {
    vi.useFakeTimers()
    const onHttpFallback = vi.fn()

    const bridge = new SentinelWsBridge({
      getSettings: () => makeSettings(),
      getTabs: () => [],
      getCatalogRules: () => [],
      getVersion: () => '2.3.0',
      onCommand: vi.fn(),
      postResultFallback: vi.fn().mockResolvedValue(undefined),
      syncCatalogFallback: vi.fn().mockResolvedValue({ ok: true }),
      onHttpFallback,
      WebSocketCtor: MockWebSocket,
    })

    await bridge.ensureConnected()
    const expectedDelays = [1_000, 2_000, 4_000, 8_000, 15_000, 15_000]

    for (let i = 0; i < expectedDelays.length; i++) {
      const sock = MockWebSocket.instances[i]
      expect(sock).toBeDefined()
      sock.simulateHandshakeError()

      if (i < 2) {
        expect(onHttpFallback).not.toHaveBeenCalled()
      } else {
        expect(onHttpFallback).toHaveBeenCalled()
      }

      const delay = expectedDelays[i]
      // 1ms before backoff expires -> still no new socket
      await vi.advanceTimersByTimeAsync(delay - 1)
      expect(MockWebSocket.instances).toHaveLength(i + 1)

      // Exactly at backoff -> next socket created
      await vi.advanceTimersByTimeAsync(1)
      expect(MockWebSocket.instances).toHaveLength(i + 2)
    }

    // Now simulate successful connection + welcome -> resets backoff back to 1s and open failure counter to 0
    const healthySock = MockWebSocket.instances[MockWebSocket.instances.length - 1]
    healthySock.simulateOpen()
    healthySock.simulateMessage({ type: 'welcome' })
    expect(bridge.getConsecutiveOpenFailures()).toBe(0)

    // Close healthy connection -> should reconnect in 1s (not 15s)
    const countBeforeDrop = MockWebSocket.instances.length
    healthySock.simulateClose(1006, 'server restart')
    await vi.advanceTimersByTimeAsync(999)
    expect(MockWebSocket.instances).toHaveLength(countBeforeDrop)
    await vi.advanceTimersByTimeAsync(1)
    expect(MockWebSocket.instances).toHaveLength(countBeforeDrop + 1)

    bridge.dispose()
  })

  it('closes socket via welcome watchdog when server drops hello/welcome and triggers HTTP fallback after 3 timeouts', async () => {
    vi.useFakeTimers()
    const onHttpFallback = vi.fn()

    const bridge = new SentinelWsBridge({
      getSettings: () => makeSettings(),
      getTabs: () => [],
      getCatalogRules: () => [],
      getVersion: () => '2.3.0',
      onCommand: vi.fn(),
      postResultFallback: vi.fn().mockResolvedValue(undefined),
      syncCatalogFallback: vi.fn().mockResolvedValue({ ok: true }),
      onHttpFallback,
      WebSocketCtor: MockWebSocket,
    })

    await bridge.ensureConnected()
    const expectedBackoffs = [1_000, 2_000, 4_000]
    for (let i = 0; i < 3; i++) {
      const sock = MockWebSocket.instances[i]
      expect(sock).toBeDefined()
      sock.simulateOpen()
      expect(sock.sent[0]).toMatchObject({ type: 'hello' })

      // Just before 8s welcome watchdog -> still open waiting for welcome
      await vi.advanceTimersByTimeAsync(WS_WELCOME_TIMEOUT_MS - 1)
      expect(sock.readyState).toBe(WS_READY_STATE_OPEN)
      expect(bridge.isConnected()).toBe(false)

      // At 8s -> welcome watchdog closes socket with 4001 and schedules reconnect
      await vi.advanceTimersByTimeAsync(1)
      expect(sock.readyState).toBe(WS_READY_STATE_CLOSED)
      expect(sock.closedWith.some((c) => c.code === 4001 && c.reason === 'welcome timeout')).toBe(true)

      if (i < 2) {
        expect(onHttpFallback).not.toHaveBeenCalled()
      } else {
        expect(onHttpFallback).toHaveBeenCalledTimes(1)
      }

      await vi.advanceTimersByTimeAsync(expectedBackoffs[i])
      expect(MockWebSocket.instances).toHaveLength(i + 2)
    }

    // Welcome arriving before 8s cancels the watchdog and keeps connection alive
    const healthySock = MockWebSocket.instances[3]
    healthySock.simulateOpen()
    await vi.advanceTimersByTimeAsync(WS_WELCOME_TIMEOUT_MS / 2)
    healthySock.simulateMessage({ type: 'welcome' })
    expect(bridge.isConnected()).toBe(true)
    await vi.advanceTimersByTimeAsync(WS_WELCOME_TIMEOUT_MS)
    expect(bridge.isConnected()).toBe(true)
    expect(healthySock.closedWith).toHaveLength(0)

    bridge.dispose()
  })

  it('closes broken socket and schedules reconnect immediately when ping send throws', async () => {
    vi.useFakeTimers()

    const bridge = new SentinelWsBridge({
      getSettings: () => makeSettings(),
      getTabs: () => [],
      getCatalogRules: () => [],
      getVersion: () => '2.3.0',
      onCommand: vi.fn(),
      postResultFallback: vi.fn().mockResolvedValue(undefined),
      syncCatalogFallback: vi.fn().mockResolvedValue({ ok: true }),
      WebSocketCtor: MockWebSocket,
    })

    await bridge.ensureConnected()
    const sock1 = MockWebSocket.instances[0]
    sock1.simulateOpen()
    sock1.simulateMessage({ type: 'welcome' })
    expect(bridge.isConnected()).toBe(true)

    // Simulate half-open broken socket whose send() throws during periodic ping
    sock1.send = () => {
      throw new Error('broken pipe')
    }

    await vi.advanceTimersByTimeAsync(WS_PING_INTERVAL_MS)
    expect(bridge.isConnected()).toBe(false)
    expect(sock1.closedWith.some((c) => c.code === 4000 && c.reason === 'ping send failed')).toBe(true)

    // Reconnects after initial 1s backoff
    await vi.advanceTimersByTimeAsync(1_000)
    expect(MockWebSocket.instances).toHaveLength(2)

    bridge.dispose()
  })
})
