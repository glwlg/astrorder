import { useEffect, useRef, useState } from 'react'
import { api, resolveWsAuthToken, type LocalVoicePluginStatus } from '../../api/client'
import { resolveOnlineCompanion, useAudioCompanionStore } from '../../domain/audioCompanions'
import { acquireMicrophoneStream, isIOSNativeShell, setIOSAudioKeepAlive } from '../../domain/iosBridge'
import { acquireRecordingLock } from '../../domain/recordingGuard'
import { VOICE_INPUT_PLUGIN_ID } from '../plugins/builtinPlugins'
import { usePluginSettingsStore } from '../plugins/pluginSettingsStore'
import {
  startCompanionVoiceStream,
  startLocalVoiceStream,
  type LocalVoiceStreamController,
} from './localVoiceStream'

const LOCAL_VOICE_STATUS_CACHE_TTL_MS = 20_000
let cachedLocalVoiceStatus: { value: LocalVoicePluginStatus | null; expiresAt: number } | null = null
let micAuthorizedBefore = false

async function fetchLocalVoiceStatusFast(): Promise<LocalVoicePluginStatus | null> {
  const isTest = import.meta.env.MODE === 'test'
  const now = Date.now()
  if (!isTest && cachedLocalVoiceStatus && now < cachedLocalVoiceStatus.expiresAt) {
    return cachedLocalVoiceStatus.value
  }
  const value = await api.getLocalVoicePlugin().catch(() => null)
  if (!isTest && value?.state === 'running') {
    cachedLocalVoiceStatus = { value, expiresAt: now + LOCAL_VOICE_STATUS_CACHE_TTL_MS }
  }
  return value
}

export function hasAuthorizedMicrophoneBefore(): boolean {
  return micAuthorizedBefore
}

export type VoiceTranscriptEvent =
  | { kind: 'final'; submit?: boolean }
  | { kind: 'stream'; previous: string }

export function applyVoiceTranscript(current: string, transcript: string, event: VoiceTranscriptEvent): string {
  if (event.kind === 'final') return current + (current ? '\n' : '') + transcript
  let base = event.previous && current.endsWith(event.previous)
    ? current.slice(0, -event.previous.length)
    : current
  if (event.previous && !transcript && base.endsWith('\n')) base = base.slice(0, -1)
  return base + (!event.previous && base ? '\n' : '') + transcript
}

export function useVoiceInput(scope: string, onText: (text: string, event: VoiceTranscriptEvent) => void) {
  const [status, setStatus] = useState<'idle' | 'requesting' | 'recording' | 'transcribing'>('idle')
  const [error, setError] = useState<string | null>(null)
  const [transcript, setTranscript] = useState('')
  const previewOnly = useRef(false)
  const submitOnComplete = useRef(false)
  const current = useRef({ scope, onText })
  current.current = { scope, onText }
  const generation = useRef(0)
  const recorder = useRef<MediaRecorder | null>(null)
  const stream = useRef<MediaStream | null>(null)
  const localStream = useRef<LocalVoiceStreamController | null>(null)
  const localTranscript = useRef('')
  const request = useRef<AbortController | null>(null)
  const active = useRef(false)
  const ownsIOSAudioSession = useRef(false)

  const releaseIOSAudioIfOwned = () => {
    if (!ownsIOSAudioSession.current) return
    ownsIOSAudioSession.current = false
    setIOSAudioKeepAlive(false)
  }

  const dispose = (rollbackStream = false) => {
    generation.current++
    active.current = false
    releaseIOSAudioIfOwned()
    request.current?.abort()
    request.current = null
    if (rollbackStream && localTranscript.current && !previewOnly.current) {
      current.current.onText('', { kind: 'stream', previous: localTranscript.current })
    }
    localTranscript.current = ''
    localStream.current?.cancel()
    localStream.current = null
    const rec = recorder.current
    recorder.current = null
    if (rec) {
      rec.onstop = null
      rec.ondataavailable = null
      if (rec.state === 'recording') rec.stop()
    }
    stream.current?.getTracks().forEach(track => track.stop())
    stream.current = null
  }
  const cancel = () => { dispose(true); setTranscript(''); setStatus('idle') }
  useEffect(() => {
    if (status === 'idle') return
    return acquireRecordingLock(`voice-input:${scope}`)
  }, [scope, status])

  useEffect(() => {
    setStatus('idle')
    setError(null)
    setTranscript('')
    const hidden = () => { if (document.visibilityState === 'hidden') cancel() }
    const pagehide = () => cancel()
    document.addEventListener('visibilitychange', hidden)
    window.addEventListener('pagehide', pagehide)
    return () => {
      document.removeEventListener('visibilitychange', hidden)
      window.removeEventListener('pagehide', pagehide)
      dispose()
    }
  }, [scope])

  const start = async (options?: { previewOnly?: boolean }) => {
    if (active.current) return
    previewOnly.current = Boolean(options?.previewOnly)
    submitOnComplete.current = false
    setTranscript('')
    active.current = true
    const token = ++generation.current
    const valid = () => token === generation.current && scope === current.current.scope
    setError(null)
    setStatus('requesting')
    try {
      const voiceProvider = usePluginSettingsStore
        .getState()
        .getPluginConfig<string>(VOICE_INPUT_PLUGIN_ID, 'provider', 'local-r2t2')
      const localStatusPromise =
        voiceProvider === 'cloud-whisper'
          ? Promise.resolve(null)
          : fetchLocalVoiceStatusFast()
      const wsTokenPromise =
        voiceProvider === 'cloud-whisper'
          ? Promise.resolve<string | null>(null)
          : resolveWsAuthToken().catch(() => null)

      const makeStreamCallbacks = () => ({
        onTranscript: (text: string) => {
          if (!valid() || text === localTranscript.current) return
          const previous = localTranscript.current
          localTranscript.current = text
          setTranscript(text)
          if (!previewOnly.current) current.current.onText(text, { kind: 'stream', previous })
        },
        onDone: (text: string) => {
          if (!valid()) return
          if (previewOnly.current) {
            const finalText = text || localTranscript.current
            if (finalText) current.current.onText(finalText, submitOnComplete.current ? { kind: 'final', submit: true } : { kind: 'final' })
          } else if (text && text !== localTranscript.current) {
            const previous = localTranscript.current
            current.current.onText(text, { kind: 'stream', previous })
          }
          if (!text && !localTranscript.current) setError('未识别到语音，请重试。')
          localTranscript.current = ''
          localStream.current = null
          stream.current = null
          active.current = false
          releaseIOSAudioIfOwned()
          generation.current++
          setStatus('idle')
        },
        onError: (message: string) => {
          if (!valid()) return
          cachedLocalVoiceStatus = null
          localStream.current = null
          stream.current = null
          active.current = false
          releaseIOSAudioIfOwned()
          setError(message)
          setStatus('idle')
        },
      })

      const tryStartCompanion = async (preferredId?: string): Promise<boolean> => {
        if (voiceProvider === 'cloud-whisper' || isIOSNativeShell()) return false
        const compStore = useAudioCompanionStore.getState()
        let list = compStore.companions
        if (!compStore.loaded && !import.meta.env.VITEST) {
          list = await compStore.refresh()
        }
        const target = preferredId
          ? list.find((c) => c.id === preferredId) || null
          : resolveOnlineCompanion(list, compStore.preferredVoiceCompanionId)
        if (!target) return false
        const [localStatus, wsToken] = await Promise.all([localStatusPromise, wsTokenPromise])
        if (!valid()) return true
        if (localStatus?.state !== 'running') {
          throw new Error('远程音频伴侣需要开启本地语音转写引擎，请先在会议或设置中启动。')
        }
        const controller = await startCompanionVoiceStream(target.id, makeStreamCallbacks(), {
          preResolvedToken: wsToken,
        })
        if (!valid()) {
          controller.cancel()
          return true
        }
        localStream.current = controller
        setStatus('recording')
        return true
      }

      // If user explicitly pinned an online Audio Companion for voice input, connect directly.
      const pinnedCompanionId = useAudioCompanionStore.getState().preferredVoiceCompanionId
      if (pinnedCompanionId && (await tryStartCompanion(pinnedCompanionId))) {
        return
      }

      if (!navigator.mediaDevices?.getUserMedia) {
        if (await tryStartCompanion()) return
        throw new Error('当前浏览器无法录音，请使用 HTTPS 并允许麦克风权限。')
      }

      if (isIOSNativeShell() && !previewOnly.current) {
        ownsIOSAudioSession.current = true
      }
      let media: MediaStream
      try {
        media = await acquireMicrophoneStream({ audio: true })
      } catch (micErr) {
        const micErrName = micErr instanceof DOMException ? micErr.name : ''
        if (
          (micErrName === 'NotFoundError' || micErrName === 'DevicesNotFoundError') &&
          (await tryStartCompanion())
        ) {
          return
        }
        throw micErr
      }
      micAuthorizedBefore = true
      if (!valid()) { media.getTracks().forEach(track => track.stop()); return }
      stream.current = media

      const [localStatus, wsToken] = await Promise.all([localStatusPromise, wsTokenPromise])
      if (!valid()) { media.getTracks().forEach(track => track.stop()); return }
      if (localStatus?.state === 'running') {
        const controller = await startLocalVoiceStream(media, makeStreamCallbacks(), { preResolvedToken: wsToken })
        if (!valid()) { controller.cancel(); return }
        localStream.current = controller
        setStatus('recording')
        return
      }
      if (typeof MediaRecorder === 'undefined') throw new Error('当前浏览器无法录音，请使用 HTTPS 并允许麦克风权限。')
      const rec = new MediaRecorder(media)
      recorder.current = rec
      const chunks: Blob[] = []
      rec.ondataavailable = event => { if (event.data.size) chunks.push(event.data) }
      rec.onstop = async () => {
        media.getTracks().forEach(track => track.stop())
        stream.current = null
        recorder.current = null
        releaseIOSAudioIfOwned()
        if (!valid()) return
        setStatus('transcribing')
        const controller = new AbortController()
        request.current = controller
        try {
          const mime = rec.mimeType || 'audio/webm'
          const ext = mime.includes('mp4') ? 'm4a' : mime.includes('ogg') ? 'ogg' : 'webm'
          const file = new File(chunks, `recording.${ext}`, { type: mime })
          const result = await api.transcribeAudio(file, controller.signal)
          if (!valid()) return
          if (result.text.trim()) current.current.onText(result.text.trim(), submitOnComplete.current ? { kind: 'final', submit: true } : { kind: 'final' })
          else setError('未识别到语音，请重试。')
        } catch (err) {
          if (valid()) setError(err instanceof Error ? err.message : '转写失败，请重试。')
        } finally {
          if (valid()) { active.current = false; setStatus('idle') }
        }
      }
      rec.start()
      setStatus('recording')
    } catch (err) {
      if (!valid()) return
      dispose()
      setStatus('idle')
      const errName = err instanceof DOMException ? err.name : ''
      const errMessage =
        errName === 'NotAllowedError'
          ? '麦克风权限被拒绝，请在浏览器或系统设置中允许录音。'
          : errName === 'NotFoundError' || errName === 'DevicesNotFoundError'
            ? '未检测到可用的麦克风设备，请检查麦克风连接或 Windows 声音输入设置。'
            : errName === 'NotReadableError'
              ? '麦克风正被其他应用占用或无法打开，请检查设备状态后重试。'
              : err instanceof Error && /audiosession|audio\s*capture/i.test(err.message)
                ? 'iOS 音频会话尚未切到录音模式，请稍等一秒重试，或重新进入星序 App。'
                : err instanceof Error
                  ? err.message
                  : '无法录音，请重试。'
      setError(errMessage)
    }
  }
  const stop = (options?: { submit?: boolean }) => {
    submitOnComplete.current = Boolean(options?.submit)
    if (localStream.current) {
      setStatus('transcribing')
      localStream.current.stop()
    } else if (recorder.current?.state === 'recording') recorder.current.stop()
    else if (status === 'requesting') cancel()
  }
  return { status, error, transcript, start, stop, cancel, toggle: () => { if (active.current) stop(); else void start() } }
}

export interface RemoteVoiceEventDetail {
  state?: 'disabled' | 'connected' | 'recording' | 'transcript' | 'transcribing' | 'done' | 'error'
  session_id?: string
  device?: string
  mac?: string
  text?: string
  auto_submit?: boolean
  route_mode?: 'concierge' | 'auto' | 'focused_input' | string
  handled_by_concierge?: boolean
  error?: string
  audio_ms?: number
}

interface RemoteVoiceTarget {
  id: number
  isVisible: () => boolean
  isFocused: () => boolean
}

let nextRemoteVoiceTargetId = 1
let lastFocusedRemoteVoiceTargetId: number | null = null
const remoteVoiceTargets = new Map<number, RemoteVoiceTarget>()

function isPrimaryRemoteVoiceTarget(id: number): boolean {
  const self = remoteVoiceTargets.get(id)
  if (!self) return false
  if (typeof document !== 'undefined' && document.visibilityState === 'hidden') return false
  // 1. Prefer whichever composer currently owns focus.
  for (const t of remoteVoiceTargets.values()) {
    if (t.isFocused()) return t.id === id
  }
  // 2. Next prefer the most recently focused visible composer.
  if (lastFocusedRemoteVoiceTargetId !== null) {
    const preferred = remoteVoiceTargets.get(lastFocusedRemoteVoiceTargetId)
    if (preferred && preferred.isVisible()) return preferred.id === id
  }
  // 3. Otherwise fall back to the last mounted visible composer.
  let chosen: number | null = null
  for (const t of remoteVoiceTargets.values()) {
    if (t.isVisible()) chosen = t.id
  }
  if (chosen !== null) return chosen === id
  // 4. Fallback when layout rects are zero (e.g. jsdom unit tests): last registered target.
  let lastId: number | null = null
  for (const t of remoteVoiceTargets.values()) lastId = t.id
  return lastId === id
}

export function useBLERemoteVoice(options: {
  textareaRef: { current: HTMLTextAreaElement | null }
  onText: (text: string, event: VoiceTranscriptEvent) => void
  onAutoSubmit?: (text: string) => void
}) {
  const [status, setStatus] = useState<'idle' | 'recording' | 'transcribing'>('idle')
  const [device, setDevice] = useState<string>('蓝牙语音遥控器')
  const [error, setError] = useState<string | null>(null)
  const optsRef = useRef(options)
  optsRef.current = options
  const prevTextRef = useRef('')
  const activeSessionRef = useRef<string | null>(null)
  const errorTimerRef = useRef<number | null>(null)

  useEffect(() => {
    if (status === 'idle') return
    return acquireRecordingLock('ble-remote-voice')
  }, [status])

  useEffect(() => {
    const id = nextRemoteVoiceTargetId++
    const target: RemoteVoiceTarget = {
      id,
      isFocused: () => {
        const el = optsRef.current.textareaRef.current
        return Boolean(el && typeof document !== 'undefined' && document.activeElement === el)
      },
      isVisible: () => {
        const el = optsRef.current.textareaRef.current
        if (!el) return false
        const rect = el.getBoundingClientRect()
        return rect.width > 0 && rect.height > 0
      },
    }
    remoteVoiceTargets.set(id, target)

    const onFocusIn = () => {
      const el = optsRef.current.textareaRef.current
      if (el && typeof document !== 'undefined' && document.activeElement === el) {
        lastFocusedRemoteVoiceTargetId = id
      }
    }
    window.addEventListener('focusin', onFocusIn)

    const clearErrorLater = () => {
      if (errorTimerRef.current !== null) window.clearTimeout(errorTimerRef.current)
      errorTimerRef.current = window.setTimeout(() => {
        setError(null)
        errorTimerRef.current = null
      }, 6000)
    }

    const onRemoteVoice = (event: Event) => {
      const detail = (event as CustomEvent<RemoteVoiceEventDetail>).detail
      if (!detail || !detail.state) return
      if (detail.handled_by_concierge === true || detail.route_mode === 'concierge') return

      const sid = detail.session_id || null
      const ownsActiveSession = activeSessionRef.current !== null && sid !== null && activeSessionRef.current === sid
      if (!ownsActiveSession && !isPrimaryRemoteVoiceTarget(id)) {
        return
      }

      if (detail.device) setDevice(detail.device)

      switch (detail.state) {
        case 'recording': {
          activeSessionRef.current = sid || '__active__'
          prevTextRef.current = ''
          setError(null)
          setStatus('recording')
          break
        }
        case 'transcript': {
          const nextText = (detail.text || '').trim()
          if (!nextText) break
          if (!activeSessionRef.current) activeSessionRef.current = sid || '__active__'
          optsRef.current.onText(nextText, { kind: 'stream', previous: prevTextRef.current })
          prevTextRef.current = nextText
          setStatus('recording')
          break
        }
        case 'transcribing': {
          setStatus('transcribing')
          break
        }
        case 'done': {
          const finalText = (detail.text || '').trim()
          const prev = prevTextRef.current
          prevTextRef.current = ''
          activeSessionRef.current = null
          setStatus('idle')
          if (finalText) {
            if (detail.auto_submit && optsRef.current.onAutoSubmit) {
              if (prev) {
                optsRef.current.onText('', { kind: 'stream', previous: prev })
              }
              optsRef.current.onAutoSubmit(finalText)
            } else {
              optsRef.current.onText(finalText, { kind: 'stream', previous: prev })
              requestAnimationFrame(() => optsRef.current.textareaRef.current?.focus())
            }
          }
          break
        }
        case 'error': {
          prevTextRef.current = ''
          activeSessionRef.current = null
          setStatus('idle')
          if (detail.error) {
            setError(detail.error)
            clearErrorLater()
          }
          break
        }
        case 'disabled': {
          prevTextRef.current = ''
          activeSessionRef.current = null
          setStatus('idle')
          break
        }
      }
    }

    window.addEventListener('astrorder:remote-voice', onRemoteVoice)
    return () => {
      remoteVoiceTargets.delete(id)
      if (lastFocusedRemoteVoiceTargetId === id) lastFocusedRemoteVoiceTargetId = null
      window.removeEventListener('focusin', onFocusIn)
      window.removeEventListener('astrorder:remote-voice', onRemoteVoice)
      if (errorTimerRef.current !== null) window.clearTimeout(errorTimerRef.current)
    }
  }, [])

  const stop = () => {
    void api.triggerBLERemoteVoice('stop').catch(() => {})
  }

  return { status, device, error, stop }
}
