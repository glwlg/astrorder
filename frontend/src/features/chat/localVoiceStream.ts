import { getBackendWsHost, getWsProtocol } from '../../desktop/adapter'
import { resolveWsAuthToken } from '../../api/client'

export interface LocalVoiceStreamController {
  stop: () => void
  cancel: () => void
}

export interface LocalVoiceStreamCallbacks {
  onTranscript: (text: string) => void
  onDone: (text: string) => void
  onError: (message: string) => void
}

export interface LocalVoiceStreamOptions {
  preResolvedToken?: string | null
  readyTimeoutMs?: number
}

const MAX_PRE_READY_FRAMES = 120
const DEFAULT_READY_TIMEOUT_MS = 8000

export function buildLocalVoiceStreamUrl(
  tokenOverride?: string | null,
  extraParams?: Record<string, string | number | boolean | undefined>,
): string {
  const protocol = getWsProtocol()
  let token: string | null = tokenOverride ?? null
  if (tokenOverride === undefined) {
    try { token = localStorage.getItem('astrorder:token') } catch {}
  }
  const parts: string[] = []
  if (token) parts.push(`token=${encodeURIComponent(token)}`)
  if (extraParams) {
    for (const [k, v] of Object.entries(extraParams)) {
      if (v === undefined || v === '') continue
      parts.push(`${encodeURIComponent(k)}=${encodeURIComponent(String(v))}`)
    }
  }
  const qs = parts.length ? `?${parts.join('&')}` : ''
  return `${protocol}//${getBackendWsHost()}/api/v1/audio/local-stream${qs}`
}

export function downsampleToPcm16(input: Float32Array, inputRate: number): Int16Array {
  if (inputRate <= 16000) {
    const output = new Int16Array(input.length)
    for (let index = 0; index < input.length; index++) {
      const sample = Math.max(-1, Math.min(1, input[index]))
      output[index] = sample < 0 ? sample * 32768 : sample * 32767
    }
    return output
  }
  const ratio = inputRate / 16000
  const length = Math.floor(input.length / ratio)
  const output = new Int16Array(length)
  for (let target = 0; target < length; target++) {
    const start = Math.floor(target * ratio)
    const end = Math.min(input.length, Math.floor((target + 1) * ratio))
    let sum = 0
    for (let source = start; source < end; source++) sum += input[source]
    const sample = Math.max(-1, Math.min(1, sum / Math.max(1, end - start)))
    output[target] = sample < 0 ? sample * 32768 : sample * 32767
  }
  return output
}

export async function startLocalVoiceStream(
  media: MediaStream,
  callbacks: LocalVoiceStreamCallbacks,
  options?: LocalVoiceStreamOptions,
): Promise<LocalVoiceStreamController> {
  const AudioContextClass = window.AudioContext || (window as typeof window & { webkitAudioContext?: typeof AudioContext }).webkitAudioContext
  if (!AudioContextClass || typeof WebSocket === 'undefined') throw new Error('当前浏览器不支持本地流式听写。')

  const context = new AudioContextClass()
  if (context.state === 'suspended') {
    void context.resume().catch(() => {})
  }
  const source = context.createMediaStreamSource(media)
  const processor = context.createScriptProcessor(4096, 1, 1)
  const mute = context.createGain()
  mute.gain.value = 0

  let ready = false
  let closed = false
  let audioDisposed = false
  let stopPending = false
  let socket: WebSocket | null = null
  let readyTimer: ReturnType<typeof setTimeout> | null = null
  const pendingFrames: ArrayBuffer[] = []

  const clearReadyTimer = () => {
    if (readyTimer !== null) {
      clearTimeout(readyTimer)
      readyTimer = null
    }
  }

  const disposeAudio = () => {
    if (audioDisposed) return
    audioDisposed = true
    processor.onaudioprocess = null
    try { processor.disconnect() } catch {}
    try { source.disconnect() } catch {}
    try { mute.disconnect() } catch {}
    media.getTracks().forEach(track => track.stop())
    try { void context.close() } catch {}
  }

  const finish = () => {
    if (closed) return
    closed = true
    clearReadyTimer()
    pendingFrames.length = 0
    disposeAudio()
    try { socket?.close(1000) } catch {}
  }

  const fail = (message: string) => {
    if (closed) return
    finish()
    callbacks.onError(message)
  }

  // Start capturing immediately into a bounded ring buffer so the user can speak right away
  // without losing the first 1-2 seconds while WebSocket / STT sidecar finishes handshaking.
  processor.onaudioprocess = event => {
    if (closed || audioDisposed) return
    const pcm = downsampleToPcm16(event.inputBuffer.getChannelData(0), context.sampleRate)
    if (!pcm.byteLength) return
    const copy = pcm.buffer.slice(pcm.byteOffset, pcm.byteOffset + pcm.byteLength) as ArrayBuffer
    if (ready && socket && socket.readyState === WebSocket.OPEN) {
      try { socket.send(copy) } catch {}
      return
    }
    if (pendingFrames.length >= MAX_PRE_READY_FRAMES) {
      pendingFrames.shift()
    }
    pendingFrames.push(copy)
  }
  source.connect(processor)
  processor.connect(mute)
  mute.connect(context.destination)

  const connectSocket = (wsToken: string | null) => {
    if (closed) return
    const ws = new WebSocket(buildLocalVoiceStreamUrl(wsToken))
    ws.binaryType = 'arraybuffer'
    socket = ws

    const timeoutMs = options?.readyTimeoutMs ?? DEFAULT_READY_TIMEOUT_MS
    readyTimer = setTimeout(() => {
      if (!ready && !closed) {
        fail('本地流式听写连接超时，请重试。')
      }
    }, timeoutMs)

    ws.onerror = () => fail('无法连接本地流式听写服务。')
    ws.onclose = () => {
      if (!closed) fail('本地流式听写连接已断开。')
    }
    ws.onmessage = event => {
      let message: { type?: string; text?: string; message?: string }
      try { message = JSON.parse(String(event.data)) as typeof message } catch { return }
      if (message.type === 'ready') {
        ready = true
        clearReadyTimer()
        if (ws.readyState === WebSocket.OPEN) {
          for (const frame of pendingFrames) {
            try { ws.send(frame) } catch {}
          }
          pendingFrames.length = 0
          if (stopPending) {
            stopPending = false
            try { ws.send(JSON.stringify({ type: 'stop' })) } catch {}
          }
        }
      } else if (message.type === 'transcript' && typeof message.text === 'string') {
        callbacks.onTranscript(message.text)
      } else if (message.type === 'done') {
        finish()
        callbacks.onDone(message.text || '')
      } else if (message.type === 'error') {
        fail(message.message || '本地流式听写失败。')
      }
    }
  }

  if (options && 'preResolvedToken' in options) {
    connectSocket(options.preResolvedToken ?? null)
  } else {
    void resolveWsAuthToken()
      .then(token => connectSocket(token))
      .catch(() => connectSocket(null))
  }

  return {
    stop: () => {
      if (closed) return
      disposeAudio()
      if (ready && socket && socket.readyState === WebSocket.OPEN) {
        try { socket.send(JSON.stringify({ type: 'stop' })) } catch {}
      } else {
        stopPending = true
      }
    },
    cancel: () => {
      if (closed) return
      const activeWs = socket
      finish()
      if (activeWs && activeWs.readyState === WebSocket.OPEN) {
        try { activeWs.send(JSON.stringify({ type: 'cancel' })) } catch {}
        try { activeWs.close(1000) } catch {}
      }
    },
  }
}

/**
 * Streams real-time voice dictation directly from a connected remote Audio Companion's
 * native microphone (no local browser getUserMedia required).
 */
export async function startCompanionVoiceStream(
  companionId: string,
  callbacks: LocalVoiceStreamCallbacks,
  options?: LocalVoiceStreamOptions,
): Promise<LocalVoiceStreamController> {
  if (typeof WebSocket === 'undefined') {
    throw new Error('当前浏览器不支持实时音频流。')
  }
  const cleanId = companionId.trim()
  if (!cleanId) {
    throw new Error('未指定远程音频伴侣设备。')
  }

  let ready = false
  let closed = false
  let stopPending = false
  let socket: WebSocket | null = null
  let readyTimer: ReturnType<typeof setTimeout> | null = null

  const clearReadyTimer = () => {
    if (readyTimer !== null) {
      clearTimeout(readyTimer)
      readyTimer = null
    }
  }

  const finish = () => {
    if (closed) return
    closed = true
    clearReadyTimer()
    try { socket?.close(1000) } catch {}
  }

  const fail = (message: string) => {
    if (closed) return
    finish()
    callbacks.onError(message)
  }

  const wsToken =
    options && 'preResolvedToken' in options
      ? (options.preResolvedToken ?? null)
      : await resolveWsAuthToken().catch(() => null)

  await new Promise<void>((resolve, reject) => {
    const ws = new WebSocket(
      buildLocalVoiceStreamUrl(wsToken, {
        companion_id: cleanId,
        mode: 'mic',
      }),
    )
    ws.binaryType = 'arraybuffer'
    socket = ws

    const timeoutMs = options?.readyTimeoutMs ?? DEFAULT_READY_TIMEOUT_MS
    readyTimer = setTimeout(() => {
      if (!ready && !closed) {
        const msg = '连接远程音频伴侣麦克风超时，请确认伴侣在线。'
        finish()
        reject(new Error(msg))
      }
    }, timeoutMs)

    ws.onerror = () => {
      const msg = '无法连接远程音频伴侣听写服务。'
      if (!ready) {
        finish()
        reject(new Error(msg))
      } else {
        fail(msg)
      }
    }
    ws.onclose = () => {
      if (!ready && !closed) {
        finish()
        reject(new Error('远程音频伴侣听写连接已关闭。'))
      } else if (!closed) {
        fail('远程音频伴侣听写连接已断开。')
      }
    }
    ws.onmessage = event => {
      let message: { type?: string; text?: string; message?: string }
      try { message = JSON.parse(String(event.data)) as typeof message } catch { return }
      if (message.type === 'ready') {
        ready = true
        clearReadyTimer()
        if (stopPending && ws.readyState === WebSocket.OPEN) {
          stopPending = false
          try { ws.send(JSON.stringify({ type: 'stop' })) } catch {}
        }
        resolve()
      } else if (message.type === 'transcript' && typeof message.text === 'string') {
        callbacks.onTranscript(message.text)
      } else if (message.type === 'done') {
        finish()
        callbacks.onDone(message.text || '')
      } else if (message.type === 'error') {
        const msg = message.message || '远程音频伴侣听写失败。'
        if (!ready) {
          finish()
          reject(new Error(msg))
        } else {
          fail(msg)
        }
      }
    }
  })

  return {
    stop: () => {
      if (closed) return
      if (ready && socket && socket.readyState === WebSocket.OPEN) {
        try { socket.send(JSON.stringify({ type: 'stop' })) } catch {}
      } else {
        stopPending = true
      }
    },
    cancel: () => {
      if (closed) return
      const activeWs = socket
      finish()
      if (activeWs && activeWs.readyState === WebSocket.OPEN) {
        try { activeWs.send(JSON.stringify({ type: 'cancel' })) } catch {}
        try { activeWs.close(1000) } catch {}
      }
    },
  }
}
