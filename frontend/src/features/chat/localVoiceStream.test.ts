import { afterEach, expect, it, vi } from 'vitest'
import { buildLocalVoiceStreamUrl, downsampleToPcm16, startLocalVoiceStream } from './localVoiceStream'

afterEach(() => {
  vi.unstubAllGlobals()
  vi.restoreAllMocks()
})

it('builds an authenticated same-origin local voice websocket URL', () => {
  localStorage.setItem('astrorder:token', 'a token')
  const url = buildLocalVoiceStreamUrl()
  expect(url).toContain('/api/v1/audio/local-stream')
  expect(url).toContain('token=a%20token')
})

it('downsamples browser audio to signed 16 kHz PCM', () => {
  const source = new Float32Array([1, 1, 1, -1, -1, -1])
  const pcm = downsampleToPcm16(source, 48000)
  expect(Array.from(pcm)).toEqual([32767, -32768])
})

it('clamps samples outside the PCM range', () => {
  const pcm = downsampleToPcm16(new Float32Array([2, -2, 0]), 16000)
  expect(Array.from(pcm)).toEqual([32767, -32768, 0])
})

it('starts capturing immediately and flushes buffered audio + pending stop when server sends ready', async () => {
  type AudioProcHandler = (ev: { inputBuffer: { getChannelData: (c: number) => Float32Array } }) => void
  const resume = vi.fn().mockResolvedValue(undefined)
  class MockWebSocket {
    static OPEN = 1
    readyState = 1
    binaryType = ''
    sent: unknown[] = []
    onmessage: ((ev: { data: string }) => void) | null = null
    onerror: (() => void) | null = null
    onclose: (() => void) | null = null
    constructor(_url: string) { holders.latestWs = this }
    send(payload: unknown) { this.sent.push(payload) }
    close() { this.readyState = 3 }
  }
  const holders: { audioHandler: AudioProcHandler | null; latestWs: MockWebSocket | null } = {
    audioHandler: null,
    latestWs: null,
  }
  class MockAudioContext {
    state = 'suspended'
    sampleRate = 16000
    destination = {}
    resume = resume
    close = vi.fn().mockResolvedValue(undefined)
    createMediaStreamSource = () => ({ connect: vi.fn(), disconnect: vi.fn() })
    createScriptProcessor = () => {
      const node = {
        connect: vi.fn(),
        disconnect: vi.fn(),
        set onaudioprocess(fn: AudioProcHandler | null) { holders.audioHandler = fn },
        get onaudioprocess() { return holders.audioHandler },
      }
      return node
    }
    createGain = () => ({ gain: { value: 0 }, connect: vi.fn(), disconnect: vi.fn() })
  }

  vi.stubGlobal('AudioContext', MockAudioContext)
  vi.stubGlobal('WebSocket', MockWebSocket)

  const track = { stop: vi.fn() }
  const media = { getTracks: () => [track] } as unknown as MediaStream
  const onDone = vi.fn()
  const onError = vi.fn()

  // Must resolve immediately BEFORE server sends { type: 'ready' }
  const controller = await startLocalVoiceStream(
    media,
    { onTranscript: vi.fn(), onDone, onError },
    { preResolvedToken: 'tok-1' },
  )
  expect(resume).toHaveBeenCalledOnce()

  // Speak before 'ready' arrives, and release stop() before 'ready' arrives
  holders.audioHandler?.({ inputBuffer: { getChannelData: () => new Float32Array([0.5, -0.5]) } })
  controller.stop()
  expect(track.stop).toHaveBeenCalledOnce()
  expect(holders.latestWs?.sent).toHaveLength(0)

  // Server sends ready -> buffered PCM frame is flushed first, then stop JSON
  holders.latestWs?.onmessage?.({ data: JSON.stringify({ type: 'ready' }) })
  expect(holders.latestWs?.sent).toHaveLength(2)
  expect(holders.latestWs?.sent[0]).toBeInstanceOf(ArrayBuffer)
  expect(holders.latestWs?.sent[1]).toBe(JSON.stringify({ type: 'stop' }))
  expect(onError).not.toHaveBeenCalled()
})
