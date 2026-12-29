import { act, renderHook } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { api } from '../api/client'
import {
  buildCompanionPairingCode,
  useAudioCompanionStore,
} from './audioCompanions'
import { useVoiceInput } from '../features/chat/useVoiceInput'
import { useMeetingSessionStore } from '../features/meetings/meetingSessionStore'

class FakeWebSocket {
  static OPEN = 1
  static instances: FakeWebSocket[] = []
  url: string
  binaryType = 'arraybuffer'
  readyState = FakeWebSocket.OPEN
  sent: string[] = []
  onmessage: ((ev: { data: string }) => void) | null = null
  onerror: (() => void) | null = null
  onclose: (() => void) | null = null

  constructor(url: string) {
    this.url = url
    FakeWebSocket.instances.push(this)
  }
  send(data: string) {
    this.sent.push(String(data))
  }
  close() {
    this.readyState = 3
  }
  emit(payload: Record<string, unknown>) {
    this.onmessage?.({ data: JSON.stringify(payload) })
  }
}

describe('Remote Audio Companion integration', () => {
  beforeEach(() => {
    FakeWebSocket.instances = []
    vi.stubGlobal('WebSocket', FakeWebSocket)
    localStorage.clear()
    useAudioCompanionStore.setState({
      companions: [
        {
          id: 'comp-laptop',
          name: '公司笔记本',
          hostname: 'LAPTOP-WORK',
          platform: 'windows',
          version: '0.1.29',
          system_audio_supported: true,
          mic_supported: true,
          connected_at: '2026-12-23T00:00:00Z',
          last_seen_at: '2026-12-23T00:00:00Z',
          capturing: false,
        },
      ],
      binaryAvailable: true,
      loaded: true,
      loading: false,
      preferredVoiceCompanionId: '',
    })
  })

  afterEach(() => {
    vi.unstubAllGlobals()
    vi.restoreAllMocks()
    useMeetingSessionStore.setState({
      recordState: 'idle',
      selectedCompanionId: '',
      activeCompanionName: '',
      meetingCompleted: false,
    })
  })

  it('builds one-click pairing code and updates store from websocket events', () => {
    const code = buildCompanionPairingCode('https://home.example.com/', 'tok-abc', '公司笔记本')
    expect(code).toContain('astrorder-companion://pair?')
    expect(code).toContain('url=https%3A%2F%2Fhome.example.com')
    expect(code).toContain('token=tok-abc')

    useAudioCompanionStore.getState().applyEvent({
      companions: [],
      binary_available: false,
    })
    expect(useAudioCompanionStore.getState().companions).toEqual([])
    expect(useAudioCompanionStore.getState().binaryAvailable).toBe(false)
  })

  it('automatically falls back to online Audio Companion mic when local PC has no microphone', async () => {
    vi.spyOn(api, 'getLocalVoicePlugin').mockResolvedValue({
      id: 'local-r2t2',
      name: 'R2T2',
      enabled: true,
      state: 'running',
      available: true,
      progress: null,
      error: null,
      model: 'r2t2',
      device: 'cpu',
      port: 30099,
    } as never)
    localStorage.setItem('astrorder:token', 'tok-test-1')

    // Simulate home desktop PC with no microphone (NotFoundError)
    Object.defineProperty(navigator, 'mediaDevices', {
      configurable: true,
      value: {
        getUserMedia: vi.fn().mockRejectedValue(new DOMException('no mic', 'NotFoundError')),
      },
    })

    const onText = vi.fn()
    const { result } = renderHook(() => useVoiceInput('chat-rdp', onText))

    const startPromise = act(async () => {
      const p = result.current.start()
      await new Promise((r) => setTimeout(r, 10))
      expect(FakeWebSocket.instances.length).toBe(1)
      expect(FakeWebSocket.instances[0].url).toContain('companion_id=comp-laptop')
      expect(FakeWebSocket.instances[0].url).toContain('mode=mic')
      FakeWebSocket.instances[0].emit({ type: 'ready', companion_id: 'comp-laptop', companion_name: '公司笔记本' })
      await p
    })
    await startPromise

    expect(result.current.status).toBe('recording')
    act(() => {
      FakeWebSocket.instances[0].emit({ type: 'transcript', text: '在家里台式机直接说话' })
    })
    expect(onText).toHaveBeenCalledWith('在家里台式机直接说话', { kind: 'stream', previous: '' })

    act(() => {
      result.current.stop()
    })
    expect(FakeWebSocket.instances[0].sent).toContain(JSON.stringify({ type: 'stop' }))
    act(() => {
      FakeWebSocket.instances[0].emit({ type: 'done', text: '在家里台式机直接说话' })
    })
    expect(result.current.status).toBe('idle')
  })

  it('starts meeting recording via remote companion without calling browser getUserMedia', async () => {
    const getUserMedia = vi.fn()
    Object.defineProperty(navigator, 'mediaDevices', {
      configurable: true,
      value: { getUserMedia },
    })
    vi.spyOn(api, 'getLocalVoicePlugin').mockResolvedValue({
      id: 'local-r2t2',
      name: 'R2T2',
      enabled: true,
      state: 'running',
      available: true,
      progress: null,
      error: null,
      model: 'r2t2',
      device: 'cpu',
      port: 30099,
    } as never)
    const startNative = vi.spyOn(api, 'startNativeRecording').mockResolvedValue({
      state: 'recording',
      session_id: 'dsess-remote',
      vad_engine: 'silero',
      companion_id: 'comp-laptop',
      companion_name: '公司笔记本',
      elapsed_seconds: 0,
      live_text: '',
      notices: [],
    } as never)
    const controlNative = vi.spyOn(api, 'controlNativeRecording').mockResolvedValue({
      state: 'idle',
    } as never)
    localStorage.setItem('astrorder:token', 'tok-test-2')

    useMeetingSessionStore.getState().setSelectedCompanionId('comp-laptop')
    useMeetingSessionStore.getState().setCaptureMode('dual')

    await useMeetingSessionStore.getState().startRecording(0)
    expect(getUserMedia).not.toHaveBeenCalled()
    expect(startNative).toHaveBeenCalledWith(
      expect.objectContaining({
        mode: 'dual',
        companion_id: 'comp-laptop',
        offset_sec: 0,
      }),
    )

    expect(useMeetingSessionStore.getState().recordState).toBe('recording')
    expect(useMeetingSessionStore.getState().nativeServerOwned).toBe(true)
    expect(useMeetingSessionStore.getState().activeCompanionName).toBe('公司笔记本')

    // Clean stop
    useMeetingSessionStore.getState().stopRecording()
    expect(controlNative).toHaveBeenCalledWith('stop')
  })
})
