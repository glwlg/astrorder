import { notifications } from '@mantine/notifications'
import {
  IconArrowLeft,
  IconArrowUpRight,
  IconCheck,
  IconDeviceDesktop,
  IconLayoutGrid,
  IconMicrophone,
  IconMicrophoneOff,
  IconPlus,
  IconSend,
  IconShieldCheck,
  IconShieldOff,
  IconSparkles,
  IconX,
} from '@tabler/icons-react'
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { useCallback, useEffect, useRef, useState } from 'react'
import { useInRouterContext, useNavigate } from 'react-router-dom'
import {
  api,
  resolveWsAuthToken,
  type ConciergeLiveState,
  type ConciergeProgressCue,
  type NoosphereOpenLoop,
  type NoospherePreFlightPack,
} from '../../../api/client'
import { realmAccentColor } from '../../noosphere/constellationLayout'
import { buildLocalVoiceStreamUrl } from '../../chat/localVoiceStream'
import { ChunkedTTSPlayer, splitTTSSentences } from '../../../utils/ttsPlayer'
import { HolographicCoreCanvas, type HoloCoreMood } from './HolographicCoreCanvas'
import { acquireMicrophoneStream, setIOSAudioKeepAlive, setIOSIdleTimerDisabled } from '../../../domain/iosBridge'
import { acquireRecordingLock } from '../../../domain/recordingGuard'
import './mobileNoosphere.css'

const DUPLEX_TOOL_LABELS: Record<string, string> = {
  guide_screen: '正在标注电脑屏幕指引…',
  find_ui_element: '正在定位电脑界面元素…',
  desktop_act: '正在安全操控电脑…',
  list_todos: '正在查询个人与会议待办…',
  create_todo: '正在记录待办…',
  update_todo: '正在更新待办状态…',
  list_meetings: '正在检索会议纪要…',
  list_approvals: '正在查询待审批事项…',
  resolve_approval: '正在处理审批操作…',
  list_sessions: '正在查看星序会话与后台任务…',
  send_to_session: '正在向指定会话发送指令…',
  delegate_steward: '正在委派给识海总管…',
  set_avatar_mode: '正在切换化身形态…',
  query_noosphere: '正在检索识海记忆…',
}

function buildLiveDuplexWsUrl(token: string | null, screenVision: boolean): string {
  const proto = window.location.protocol === 'https:' ? 'wss:' : 'ws:'
  const params = new URLSearchParams()
  if (token) params.set('token', token)
  params.set('screen_vision', screenVision ? '1' : '0')
  params.set('client', 'mobile')
  return `${proto}//${window.location.host}/ws/v1/live/duplex?${params.toString()}`
}

type MicState = 'idle' | 'starting' | 'live' | 'muted' | 'blocked' | 'unavailable'
type SheetTab = 'cards' | 'radar'

const EXIT_HOLD_DELAY_MS = 120
const EXIT_HOLD_DURATION_MS = 650
const PROGRESS_CUE_MAX_AGE_MS = 12_000

type AstrorderAvatarHostWindow = Window & {
  __astrorderCloseAvatar?: () => void
  __astrorderOpenNoosphere?: (path?: string) => void
  astrorderDesktop?: {
    hideNoosphereAvatar?: () => void
  }
}

function isEmbedFullscreenAvatar(): boolean {
  if (typeof window === 'undefined') return false
  const params = new URLSearchParams(window.location.search)
  const embed = params.get('embed')?.trim().toLowerCase()
  const fs = params.get('fullscreen')?.trim().toLowerCase()
  return embed === '1' || embed === 'true' || fs === '1' || fs === 'true'
}

function readBearerHeaders(): Record<string, string> {
  const headers: Record<string, string> = { 'Content-Type': 'application/json' }
  try {
    const token = localStorage.getItem('astrorder:token')
    if (token) headers.Authorization = `Bearer ${token}`
  } catch {
    // ignore storage errors
  }
  return headers
}

function downsampleFloat32ToPCM16(input: Float32Array, inRate: number, outRate: number): ArrayBuffer {
  if (inRate === outRate) {
    const out = new Int16Array(input.length)
    for (let i = 0; i < input.length; i++) {
      const s = Math.max(-1, Math.min(1, input[i]))
      out[i] = s < 0 ? s * 0x8000 : s * 0x7fff
    }
    return out.buffer
  }
  const ratio = inRate / outRate
  const newLen = Math.max(1, Math.round(input.length / ratio))
  const out = new Int16Array(newLen)
  let offsetResult = 0
  let offsetBuffer = 0
  while (offsetResult < newLen) {
    const nextOffsetBuffer = Math.min(input.length, Math.round((offsetResult + 1) * ratio))
    let accum = 0
    let count = 0
    for (let i = offsetBuffer; i < nextOffsetBuffer; i++) {
      accum += input[i]
      count++
    }
    const s = Math.max(-1, Math.min(1, count > 0 ? accum / count : 0))
    out[offsetResult] = s < 0 ? s * 0x8000 : s * 0x7fff
    offsetResult++
    offsetBuffer = nextOffsetBuffer
  }
  return out.buffer
}

function computeFloat32RMS(buf: Float32Array): number {
  let sum = 0
  for (let i = 0; i < buf.length; i++) {
    sum += buf[i] * buf[i]
  }
  return Math.sqrt(sum / Math.max(1, buf.length))
}

function VoiceRouterNavigateBridge({ onBind }: { onBind: (fn: (to: string) => void) => void }) {
  const navigate = useNavigate()
  useEffect(() => {
    onBind((to: string) => navigate(to, { replace: true }))
  }, [navigate, onBind])
  return null
}

export interface MobileNoospherePageProps {
  onExit?: () => void
  onOpenNoosphere?: (path: string) => void
}

export function MobileNoospherePage({ onExit, onOpenNoosphere }: MobileNoospherePageProps = {}) {
  const queryClient = useQueryClient()
  const inRouter = useInRouterContext()
  const navRef = useRef<((to: string) => void) | null>(null)
  const bindNavigate = useCallback((fn: (to: string) => void) => {
    navRef.current = fn
  }, [])
  const [realmId, setRealmId] = useState<string>(() => {
    if (typeof window !== 'undefined') {
      const urlRealm = new URLSearchParams(window.location.search).get('realm')?.trim()
      if (urlRealm) return urlRealm
      try {
        const saved = window.localStorage.getItem('astrorder:noosphere-home-realm')?.trim()
        if (saved) return saved
      } catch {
        // ignore storage errors
      }
    }
    const cachedConcierge = queryClient.getQueryData<ConciergeLiveState>(['astrorder', 'concierge', 'state'])
    if (cachedConcierge?.active_realm_id?.trim()) {
      return cachedConcierge.active_realm_id.trim()
    }
    return 'realm_work'
  })
  const [realmLocked, setRealmLocked] = useState<boolean>(false)
  const [awaitingReply, setAwaitingReply] = useState(false)
  const [progressTick, setProgressTick] = useState(0)
  const [liveProgressText, setLiveProgressText] = useState('')
  const [micState, setMicState] = useState<MicState>('idle')
  const [isSpeakingIn, setIsSpeakingIn] = useState(false)
  const [isSynthesizingTTS, setIsSynthesizingTTS] = useState(false)
  const [isSpeakingOut, setIsSpeakingOut] = useState(false)
  const [pulseSeq, setPulseSeq] = useState(0)
  const [sheetOpen, setSheetOpen] = useState(false)
  const [sheetTab, setSheetTab] = useState<SheetTab>('cards')
  const [textDraft, setTextDraft] = useState('')
  const [resolvingLoopId, setResolvingLoopId] = useState<string | null>(null)
  const [exitHoldProgress, setExitHoldProgress] = useState(0)
  const [gateEnabled, setGateEnabled] = useState<boolean>(true)
  const [rejectFlash, setRejectFlash] = useState(false)
  const [optimisticDismissedIds, setOptimisticDismissedIds] = useState<Record<string, boolean>>({})
  const [lastRejected, setLastRejected] = useState<{ score: number; reason: string; canEnroll: boolean } | null>(null)
  const [duplexEnabled, setDuplexEnabled] = useState<boolean>(false)
  const [duplexConnected, setDuplexConnected] = useState<boolean>(false)
  const [duplexScreenVision, setDuplexScreenVision] = useState<boolean>(false)
  const [duplexSubtitle, setDuplexSubtitle] = useState<string>('')
  const lastRejectToastAtRef = useRef(0)
  const rejectFlashTimerRef = useRef<number | null>(null)
  const gateEnabledRef = useRef(true)
  const duplexEnabledRef = useRef(false)
  const duplexConnectedRef = useRef(false)
  const duplexScreenVisionRef = useRef(false)
  const duplexUserToggledRef = useRef(false)
  const duplexGenRef = useRef(0)
  const duplexOutTextRef = useRef('')
  const duplexSubtitleTimerRef = useRef<number | null>(null)
  const duplexPlayNextTimeRef = useRef(0)
  const duplexPlaySourcesRef = useRef<Set<AudioBufferSourceNode>>(new Set())
  const duplexProactiveSpeakingRef = useRef(false)
  const duplexProactiveQueueRef = useRef<Array<{ id: string; spokenText: string; subtitle: string }>>([])
  const duplexProactiveDrainingRef = useRef(false)
  const duplexProactiveSeenIdsRef = useRef<Set<string>>(new Set())

  const audioLevelRef = useRef(0)
  const wsRef = useRef<WebSocket | null>(null)
  const streamRef = useRef<MediaStream | null>(null)
  const audioCtxRef = useRef<AudioContext | null>(null)
  const procRef = useRef<ScriptProcessorNode | null>(null)
  const gainRef = useRef<GainNode | null>(null)
  const ttsPlayerRef = useRef<ChunkedTTSPlayer | null>(null)
  if (!ttsPlayerRef.current) ttsPlayerRef.current = new ChunkedTTSPlayer()
  const unmuteTimerRef = useRef<number | null>(null)
  const mutedRef = useRef(false)
  const speakingOutRef = useRef(false)
  const finalSpeakPendingRef = useRef(false)
  const finalSpeakSeqRef = useRef(0)
  const hasHydratedReplyRef = useRef(false)
  const lastSpokenReplyIdRef = useRef<string>('')
  const lastSpokenProgressIdRef = useRef<string>('')
  const awaitingReplyRef = useRef(false)
  awaitingReplyRef.current = awaitingReply
  const sendingUtteranceRef = useRef(false)
  const mountedRef = useRef(true)
  const holdRef = useRef<{
    active: boolean
    pointerId: number
    startX: number
    startY: number
    startedAt: number
    rafId: number | null
    exited: boolean
  }>({
    active: false,
    pointerId: -1,
    startX: 0,
    startY: 0,
    startedAt: 0,
    rafId: null,
    exited: false,
  })
  const onExitRef = useRef(onExit)
  onExitRef.current = onExit

  const triggerPulse = useCallback(() => {
    setPulseSeq((n) => n + 1)
  }, [])

  const isVoiceCaptureActive = micState === 'starting' || micState === 'live' || duplexConnected
  useEffect(() => {
    if (!isVoiceCaptureActive) return
    return acquireRecordingLock('mobile-noosphere-voice')
  }, [isVoiceCaptureActive])

  const mobileStateQuery = useQuery({
    queryKey: ['astrorder', 'concierge', 'mobile-state', realmId],
    queryFn: () => api.getConciergeMobileState(realmId),
    staleTime: 2_000,
    refetchInterval: (q) => {
      const busy = Boolean(q.state.data?.state?.steward_busy)
      return awaitingReply || busy ? 1_500 : 12_000
    },
  })

  const liveDuplexStatusQuery = useQuery({
    queryKey: ['astrorder', 'live', 'duplex', 'status'],
    queryFn: () =>
      typeof api.getLiveDuplexStatus === 'function'
        ? api.getLiveDuplexStatus()
        : Promise.resolve({
            ok: false,
            ready: false,
            key_source: '',
            provider_id: '',
            model: 'gemini-live-duplex-1',
            voice: 'Fola',
            thinking_level: 'medium',
            screen_vision: false,
            google_search: true,
            available_models: [] as string[],
            available_voices: [] as string[],
          }),
    staleTime: 30_000,
    retry: false,
  })

  const settingsRef = useRef(mobileStateQuery.data?.state?.settings)
  settingsRef.current = mobileStateQuery.data?.state?.settings
  const stewardBusyRef = useRef(false)
  stewardBusyRef.current = Boolean(mobileStateQuery.data?.state?.steward_busy)
  const meetingSilentRef = useRef(false)
  meetingSilentRef.current = Boolean(mobileStateQuery.data?.state?.meeting_silent)

  const syncServerMute = useCallback(() => {
    const ws = wsRef.current
    if (!ws || ws.readyState !== WebSocket.OPEN) return
    try {
      if (duplexEnabledRef.current) {
        const muteDuplex = mutedRef.current || duplexProactiveSpeakingRef.current
        ws.send(JSON.stringify({ type: 'set_muted', muted: muteDuplex }))
      } else {
        const shouldMute = mutedRef.current || speakingOutRef.current
        ws.send(JSON.stringify({ type: 'mute', muted: shouldMute }))
      }
    } catch {
      // ignore send errors
    }
  }, [])

  const showDuplexCaption = useCallback((text: string, holdMs = 4500) => {
    if (duplexSubtitleTimerRef.current) {
      window.clearTimeout(duplexSubtitleTimerRef.current)
      duplexSubtitleTimerRef.current = null
    }
    const clean = text.trim()
    if (!clean) {
      setDuplexSubtitle('')
      return
    }
    setDuplexSubtitle(clean.length > 120 ? clean.slice(-120) : clean)
    if (holdMs > 0) {
      duplexSubtitleTimerRef.current = window.setTimeout(() => {
        if (mountedRef.current) setDuplexSubtitle('')
      }, holdMs)
    }
  }, [])

  const ensureSharedAudioContext = useCallback((): AudioContext | null => {
    try {
      const AudioCtxCtor =
        window.AudioContext || (window as unknown as { webkitAudioContext: typeof AudioContext }).webkitAudioContext
      if (!AudioCtxCtor) return null
      if (!audioCtxRef.current || audioCtxRef.current.state === 'closed') {
        audioCtxRef.current = new AudioCtxCtor()
        duplexPlayNextTimeRef.current = audioCtxRef.current.currentTime
      }
      if (audioCtxRef.current.state === 'suspended') {
        void audioCtxRef.current.resume().catch(() => {})
      }
      return audioCtxRef.current
    } catch {
      return null
    }
  }, [])

  const flushDuplexPlayback = useCallback(() => {
    for (const src of duplexPlaySourcesRef.current) {
      try {
        src.stop()
      } catch {
        // ignore
      }
      try {
        src.disconnect()
      } catch {
        // ignore
      }
    }
    duplexPlaySourcesRef.current.clear()
    if (audioCtxRef.current && audioCtxRef.current.state !== 'closed') {
      duplexPlayNextTimeRef.current = audioCtxRef.current.currentTime
    } else {
      duplexPlayNextTimeRef.current = 0
    }
    if (!duplexProactiveSpeakingRef.current) {
      speakingOutRef.current = false
      setIsSpeakingOut(false)
    }
  }, [])

  const resumeDuplexPlaybackCtx = useCallback(() => {
    const ctx = audioCtxRef.current
    if (ctx && ctx.state === 'suspended') {
      void ctx.resume().catch(() => {})
    }
  }, [])

  const enqueueDuplexPCM24k = useCallback(
    (arrayBuffer: ArrayBuffer) => {
      if (!arrayBuffer || arrayBuffer.byteLength < 2) return
      try {
        // Reuse the single shared AudioContext for both mic capture and 24kHz Gemini playback.
        // Creating a second 24kHz AudioContext on iOS WKWebView disrupts MediaStream mic capture.
        const ctx = ensureSharedAudioContext()
        if (!ctx) return
        const int16 = new Int16Array(arrayBuffer)
        const audioBuf = ctx.createBuffer(1, int16.length, 24000)
        const ch = audioBuf.getChannelData(0)
        for (let i = 0; i < int16.length; i++) {
          ch[i] = int16[i] / 32768.0
        }
        const src = ctx.createBufferSource()
        src.buffer = audioBuf
        src.connect(ctx.destination)
        const startAt = Math.max(ctx.currentTime + 0.014, duplexPlayNextTimeRef.current)
        duplexPlayNextTimeRef.current = startAt + audioBuf.duration
        duplexPlaySourcesRef.current.add(src)
        speakingOutRef.current = true
        setIsSpeakingOut(true)
        src.onended = () => {
          duplexPlaySourcesRef.current.delete(src)
          if (duplexPlaySourcesRef.current.size === 0 && !duplexProactiveSpeakingRef.current) {
            speakingOutRef.current = false
            if (mountedRef.current) setIsSpeakingOut(false)
          }
        }
        src.start(startAt)
      } catch {
        // ignore playback scheduling errors
      }
    },
    [ensureSharedAudioContext],
  )

  const invalidateAll = useCallback(() => {
    void queryClient.invalidateQueries({ queryKey: ['astrorder', 'concierge'] })
    void queryClient.invalidateQueries({ queryKey: ['astrorder', 'noosphere'] })
  }, [queryClient])

  const schedulePostTTSUnmute = useCallback(() => {
    if (unmuteTimerRef.current) window.clearTimeout(unmuteTimerRef.current)
    unmuteTimerRef.current = window.setTimeout(() => {
      syncServerMute()
    }, 360)
  }, [syncServerMute])

  const stopTTS = useCallback(() => {
    if (unmuteTimerRef.current) {
      window.clearTimeout(unmuteTimerRef.current)
      unmuteTimerRef.current = null
    }
    finalSpeakSeqRef.current += 1
    finalSpeakPendingRef.current = false
    duplexProactiveSpeakingRef.current = false
    duplexProactiveQueueRef.current = []
    speakingOutRef.current = duplexPlaySourcesRef.current.size > 0
    setIsSynthesizingTTS(false)
    if (duplexPlaySourcesRef.current.size === 0) {
      setIsSpeakingOut(false)
    }
    ttsPlayerRef.current?.stop()
    syncServerMute()
  }, [syncServerMute])

  const speakProgress = useCallback(
    async (text: string) => {
      const clean = text.trim()
      if (!clean || splitTTSSentences(clean).length === 0) return
      const cfg = settingsRef.current
      if (cfg?.voice_policy === 'muted' || meetingSilentRef.current) return
      if (finalSpeakPendingRef.current) return

      if (unmuteTimerRef.current) {
        window.clearTimeout(unmuteTimerRef.current)
        unmuteTimerRef.current = null
      }
      speakingOutRef.current = true
      syncServerMute()

      await ttsPlayerRef.current?.speak(clean, {
        voice: cfg?.tts_voice || 'auto',
        rate: Number(cfg?.tts_rate || 1.05),
        fallbackToBrowser: true,
        audioContext: audioCtxRef.current,
        priority: 'progress',
        onStart: () => {
          if (!mountedRef.current || finalSpeakPendingRef.current) return
          speakingOutRef.current = true
          syncServerMute()
          setIsSpeakingOut(true)
          triggerPulse()
        },
        onEnd: () => {
          if (!mountedRef.current || finalSpeakPendingRef.current) return
          speakingOutRef.current = false
          setIsSpeakingOut(false)
          schedulePostTTSUnmute()
        },
      })
    },
    [schedulePostTTSUnmute, syncServerMute, triggerPulse],
  )

  const speakReply = useCallback(
    async (text: string) => {
      const clean = text.trim()
      if (!clean) return
      const cfg = settingsRef.current
      if (cfg?.voice_policy === 'muted') return

      if (unmuteTimerRef.current) {
        window.clearTimeout(unmuteTimerRef.current)
        unmuteTimerRef.current = null
      }
      const replySeq = ++finalSpeakSeqRef.current
      finalSpeakPendingRef.current = true
      // Keep mic muted continuously across any seamless progress -> final handoff;
      // do not call stopTTS() unconditionally so ChunkedTTSPlayer can finish a short
      // active progress cue smoothly while prefetching final chunk 0 in parallel.
      speakingOutRef.current = true
      setIsSynthesizingTTS(true)
      syncServerMute()

      await ttsPlayerRef.current?.speak(clean, {
        voice: cfg?.tts_voice || 'auto',
        rate: Number(cfg?.tts_rate || 1.05),
        fallbackToBrowser: true,
        audioContext: audioCtxRef.current,
        priority: 'final',
        onStart: () => {
          if (!mountedRef.current || replySeq !== finalSpeakSeqRef.current) return
          speakingOutRef.current = true
          syncServerMute()
          setIsSynthesizingTTS(false)
          setIsSpeakingOut(true)
          triggerPulse()
        },
        onError: () => {
          if (!mountedRef.current || replySeq !== finalSpeakSeqRef.current) return
          setIsSynthesizingTTS(false)
          notifications.show({
            color: 'cyan',
            autoClose: 6000,
            title: '识海回应（点按球体解锁语音）',
            message: clean,
          })
        },
        onEnd: () => {
          if (!mountedRef.current || replySeq !== finalSpeakSeqRef.current) return
          finalSpeakPendingRef.current = false
          speakingOutRef.current = false
          setIsSynthesizingTTS(false)
          setIsSpeakingOut(false)
          schedulePostTTSUnmute()
        },
      })
    },
    [schedulePostTTSUnmute, syncServerMute, triggerPulse],
  )

  const handleProgressCue = useCallback(
    (rawCue: ConciergeProgressCue | null | undefined) => {
      if (duplexConnectedRef.current) return
      if (!rawCue || typeof rawCue !== 'object') return
      const cueId = String(rawCue.id || '').trim()
      const cueText = String(rawCue.text || '').trim()
      if (!cueId || !cueText) return
      if (cueId === lastSpokenProgressIdRef.current) return

      if (rawCue.created_at) {
        const createdMs = Date.parse(rawCue.created_at)
        if (Number.isFinite(createdMs) && Date.now() - createdMs > PROGRESS_CUE_MAX_AGE_MS) {
          return
        }
      }

      if (!awaitingReplyRef.current && !stewardBusyRef.current && !sendingUtteranceRef.current) {
        return
      }

      lastSpokenProgressIdRef.current = cueId
      if (awaitingReplyRef.current) {
        setProgressTick((n) => n + 1)
      }
      setLiveProgressText(cueText)

      const cfg = settingsRef.current
      if (cfg?.voice_policy === 'muted' || meetingSilentRef.current) return

      const shouldSpeakOnMobile =
        rawCue.source === 'mobile_pwa'
          ? Boolean(rawCue.mobile_should_speak ?? rawCue.should_speak)
          : Boolean(rawCue.should_speak)
      if (!shouldSpeakOnMobile) return

      void speakProgress(cueText)
    },
    [speakProgress],
  )

  useEffect(() => {
    const onConciergeProgress = (ev: Event) => {
      const detail = (ev as CustomEvent<ConciergeProgressCue | undefined>).detail
      handleProgressCue(detail)
    }
    window.addEventListener('astrorder:concierge-progress', onConciergeProgress)
    return () => {
      window.removeEventListener('astrorder:concierge-progress', onConciergeProgress)
    }
  }, [handleProgressCue])

  const sendUtteranceMutation = useMutation({
    mutationFn: (payload: string | { text: string; autoRoute?: boolean; voiceMode?: boolean }) => {
      const text = typeof payload === 'string' ? payload : payload.text
      const autoRoute = typeof payload === 'string' ? false : Boolean(payload.autoRoute)
      const voiceMode = typeof payload === 'string' ? false : Boolean(payload.voiceMode)
      return api.sendConciergeUtterance({
        text,
        source: 'mobile_pwa',
        realm_id: autoRoute ? undefined : realmId,
        auto_route_realm: autoRoute || undefined,
        voice_mode: voiceMode || undefined,
      })
    },
    onMutate: () => {
      sendingUtteranceRef.current = true
    },
    onSuccess: (res) => {
      sendingUtteranceRef.current = false
      setTextDraft('')
      setLiveProgressText('')
      if (res.routed_realm_id && res.routed_realm_id !== realmId) {
        setRealmId(res.routed_realm_id)
      }
      if (res.routing_source === 'decision_model' && res.routed_realm_name) {
        notifications.show({
          color: 'teal',
          autoClose: 2200,
          message: `已切至「${res.routed_realm_name}」`,
        })
      }
      const interimReplyId = res.state?.last_reply?.id
      if (interimReplyId) {
        // Record interim ack ID so the async Steward reply watcher only speaks the real answer!
        hasHydratedReplyRef.current = true
        lastSpokenReplyIdRef.current = interimReplyId
      }
      invalidateAll()
      if (res.spoken_reply && res.should_speak !== false) {
        setAwaitingReply(false)
        void speakReply(res.spoken_reply)
      } else {
        // Bound Steward turn runs asynchronously; fast-poll + SSE will speak the real reply as soon as it lands.
        setAwaitingReply(true)
      }
    },
    onError: (err: Error) => {
      sendingUtteranceRef.current = false
      notifications.show({ title: '发送失败', message: err.message, color: 'red' })
    },
  })
  const sendVoiceUtteranceRef = useRef((text: string) =>
    sendUtteranceMutation.mutate({ text, autoRoute: !realmLocked, voiceMode: true }),
  )
  sendVoiceUtteranceRef.current = (text: string) =>
    sendUtteranceMutation.mutate({ text, autoRoute: !realmLocked, voiceMode: true })

  const newSessionMutation = useMutation({
    mutationFn: () => api.newConciergeSession({ source: 'mobile_pwa', realm_id: realmId }),
    onSuccess: (res) => {
      if (res.state?.last_reply?.id) {
        lastSpokenReplyIdRef.current = res.state.last_reply.id
      }
      setAwaitingReply(false)
      setLiveProgressText('')
      invalidateAll()
      triggerPulse()
      if (res.spoken_reply) void speakReply(res.spoken_reply)
    },
  })

  // Watch asynchronous Steward completion replies arriving via SSE / fast-poll and speak them on the phone!
  useEffect(() => {
    if (!mobileStateQuery.isSuccess) return
    const st = mobileStateQuery.data?.state
    const reply = st?.last_reply
    // On first hydration, baseline the existing reply ID without replaying old history.
    if (!hasHydratedReplyRef.current) {
      hasHydratedReplyRef.current = true
      lastSpokenReplyIdRef.current = reply?.id || ''
      if (st?.progress_cue) {
        handleProgressCue(st.progress_cue)
      }
      return
    }
    if (reply?.id && reply.id !== lastSpokenReplyIdRef.current) {
      lastSpokenReplyIdRef.current = reply.id
      setLiveProgressText('')

      if (duplexConnectedRef.current) {
        if (!st?.steward_busy) setAwaitingReply(false)
        return
      }
      const shouldSpeakOnMobile =
        reply.source === 'mobile_pwa'
          ? Boolean(reply.mobile_should_speak ?? reply.should_speak)
          : Boolean(reply.should_speak)
      if (shouldSpeakOnMobile && !st?.meeting_silent && reply.text?.trim()) {
        setAwaitingReply(false)
        void speakReply(reply.text)
      } else if (!st?.steward_busy) {
        setAwaitingReply(false)
      }
      return
    }
    if (st?.progress_cue) {
      handleProgressCue(st.progress_cue)
    } else if (!st?.steward_busy && !awaitingReplyRef.current) {
      setLiveProgressText('')
    }
  }, [mobileStateQuery.isSuccess, mobileStateQuery.data?.state, handleProgressCue, speakReply])

  // Safety guard so fast polling never runs indefinitely if a Steward turn times out silently.
  useEffect(() => {
    if (!awaitingReply) return
    const timer = window.setTimeout(() => {
      setAwaitingReply(false)
      setLiveProgressText('')
    }, 90_000)
    return () => window.clearTimeout(timer)
  }, [awaitingReply, progressTick])

  const actPreFlightMutation = useMutation({
    onMutate: (vars: {
      pack: NoospherePreFlightPack
      action: 'approve' | 'reject' | 'dispatch_fix' | 'dismiss'
    }) => {
      setOptimisticDismissedIds((prev) =>
        prev[vars.pack.id] ? prev : { ...prev, [vars.pack.id]: true },
      )
    },
    mutationFn: async (vars: {
      pack: NoospherePreFlightPack
      action: 'approve' | 'reject' | 'dispatch_fix' | 'dismiss'
    }) => {
      const res = await api.actOnNoospherePreFlight(vars.pack.id, { action: vars.action })
      if (res.execution_ok === false) {
        throw new Error(res.pack.execution_error || '外部工具返回执行失败，请在全部记录中重试')
      }
      if (vars.action === 'dispatch_fix') {
        await api.sendConciergeUtterance({
          text: `请立即处理预审异常「${vars.pack.title}」：${vars.pack.recommendation}`,
          source: 'mobile_pwa',
          realm_id: vars.pack.realm_id || realmId,
        })
      }
      return res
    },
    onSuccess: () => {
      invalidateAll()
      triggerPulse()
    },
    onError: (err: Error, vars) => {
      invalidateAll()
      notifications.show({
        title: '审批执行失败 · 请前往全部记录重试',
        message: `${vars.pack.title}：${err.message || '请稍后重试'}`,
        color: 'red',
        autoClose: 8500,
      })
    },
  })

  const handleLoopAction = async (lp: NoosphereOpenLoop, action: 'close' | 'draft_nudge') => {
    setResolvingLoopId(lp.id)
    try {
      const res = await api.resolveNoosphereLoop({
        loop_id: lp.id,
        action,
        realm_id: lp.realm_id,
      })
      invalidateAll()
      if (action === 'draft_nudge' && res.draft_nudge) {
        try {
          await navigator.clipboard?.writeText(res.draft_nudge)
        } catch {
          // ignore
        }
        notifications.show({ title: '已复制催办话术', message: res.draft_nudge, color: 'teal' })
      }
    } catch (err) {
      notifications.show({
        title: '承诺处理失败',
        message: err instanceof Error ? err.message : '请稍后重试',
        color: 'red',
      })
    } finally {
      setResolvingLoopId(null)
    }
  }

  const teardownAudioNodes = useCallback(() => {
    audioLevelRef.current = 0
    if (procRef.current) {
      try {
        procRef.current.onaudioprocess = null
        procRef.current.disconnect()
      } catch {
        // ignore
      }
      procRef.current = null
    }
    if (gainRef.current) {
      try {
        gainRef.current.disconnect()
      } catch {
        // ignore
      }
      gainRef.current = null
    }
    if (streamRef.current) {
      try {
        streamRef.current.getTracks().forEach((t) => {
          t.onmute = null
          t.stop()
        })
      } catch {
        // ignore
      }
      streamRef.current = null
    }
  }, [])

  const stopLiveMic = useCallback(() => {
    duplexGenRef.current += 1
    duplexConnectedRef.current = false
    setDuplexConnected(false)
    duplexProactiveQueueRef.current = []
    duplexProactiveSpeakingRef.current = false
    duplexOutTextRef.current = ''
    showDuplexCaption('', 0)
    flushDuplexPlayback()
    setIsSpeakingIn(false)
    teardownAudioNodes()
    if (wsRef.current) {
      const ws = wsRef.current
      wsRef.current = null
      try {
        if (ws.readyState === WebSocket.OPEN) ws.send(JSON.stringify({ type: 'stop' }))
      } catch {
        // ignore
      }
      try {
        ws.close()
      } catch {
        // ignore
      }
    }
  }, [flushDuplexPlayback, showDuplexCaption, teardownAudioNodes])

  const drainDuplexProactiveQueue = useCallback(
    async (expectedGen: number) => {
      if (duplexProactiveDrainingRef.current) return
      duplexProactiveDrainingRef.current = true
      try {
        while (duplexProactiveQueueRef.current.length > 0) {
          if (
            !mountedRef.current ||
            expectedGen !== duplexGenRef.current ||
            !duplexConnectedRef.current ||
            meetingSilentRef.current
          ) {
            duplexProactiveQueueRef.current = []
            break
          }
          const deadline = Date.now() + 6000
          while (
            Date.now() < deadline &&
            mountedRef.current &&
            expectedGen === duplexGenRef.current &&
            duplexConnectedRef.current &&
            (duplexPlaySourcesRef.current.size > 0 || finalSpeakPendingRef.current)
          ) {
            await new Promise((r) => window.setTimeout(r, 200))
          }
          if (
            !mountedRef.current ||
            expectedGen !== duplexGenRef.current ||
            !duplexConnectedRef.current ||
            meetingSilentRef.current
          ) {
            duplexProactiveQueueRef.current = []
            break
          }
          const item = duplexProactiveQueueRef.current.shift()
          if (!item?.spokenText) continue
          duplexProactiveSpeakingRef.current = true
          syncServerMute()
          showDuplexCaption(item.subtitle || item.spokenText, 6500)
          await speakReply(item.spokenText)
          duplexProactiveSpeakingRef.current = false
          schedulePostTTSUnmute()
        }
      } finally {
        duplexProactiveDrainingRef.current = false
        duplexProactiveSpeakingRef.current = false
        syncServerMute()
      }
    },
    [schedulePostTTSUnmute, showDuplexCaption, speakReply, syncServerMute],
  )

  const startLiveMic = useCallback(async () => {
    if (!mountedRef.current || mutedRef.current) return
    if (wsRef.current && (wsRef.current.readyState === WebSocket.OPEN || wsRef.current.readyState === WebSocket.CONNECTING)) {
      if (audioCtxRef.current?.state === 'suspended') {
        void audioCtxRef.current.resume().catch(() => {})
      }
      resumeDuplexPlaybackCtx()
      return
    }
    if (!navigator.mediaDevices?.getUserMedia) {
      setMicState('unavailable')
      return
    }

    const useDuplex = duplexEnabledRef.current
    const myGen = ++duplexGenRef.current
    // Create/resume the shared AudioContext synchronously BEFORE any await so iOS WKWebView
    // preserves the user-gesture unlock for both mic capture and 24kHz speaker playback.
    const preUnlockedCtx = ensureSharedAudioContext()
    setMicState('starting')
    let serverErrored = false
    try {
      const stream = await acquireMicrophoneStream({
        audio: {
          echoCancellation: true,
          noiseSuppression: true,
          autoGainControl: true,
          channelCount: 1,
        },
      })
      if (!mountedRef.current || mutedRef.current || myGen !== duplexGenRef.current) {
        stream.getTracks().forEach((t) => t.stop())
        return
      }
      streamRef.current = stream
      const primaryTrack = stream.getAudioTracks?.()[0]
      if (primaryTrack) {
        primaryTrack.onmute = () => {
          if (mountedRef.current && myGen === duplexGenRef.current && duplexConnectedRef.current) {
            showDuplexCaption('手机麦克风被系统静音，请轻点语音球恢复收音', 5000)
          }
        }
      }

      const audioCtx = preUnlockedCtx && preUnlockedCtx.state !== 'closed' ? preUnlockedCtx : ensureSharedAudioContext()
      if (!audioCtx) {
        throw new Error('当前环境不支持 Web Audio')
      }
      if (audioCtx.state === 'suspended') {
        await audioCtx.resume().catch(() => {})
      }
      const src = audioCtx.createMediaStreamSource(stream)
      const proc = audioCtx.createScriptProcessor(2048, 1, 1)
      const silentSink = audioCtx.createGain()
      silentSink.gain.value = 0
      procRef.current = proc
      gainRef.current = silentSink

      let wsToken = await resolveWsAuthToken()
      if (!wsToken) {
        try {
          const res = await fetch('/api/v1/auth/ws-ticket', {
            method: 'POST',
            headers: readBearerHeaders(),
            credentials: 'same-origin',
          })
          if (res.ok) {
            const payload = (await res.json()) as { ticket?: string }
            if (payload.ticket) wsToken = payload.ticket
          }
        } catch {
          // same-origin cookie may suffice
        }
      }
      if (!mountedRef.current || mutedRef.current || myGen !== duplexGenRef.current) {
        teardownAudioNodes()
        return
      }

      const cfg = settingsRef.current
      const wsUrl = useDuplex
        ? buildLiveDuplexWsUrl(wsToken, duplexScreenVisionRef.current)
        : buildLocalVoiceStreamUrl(wsToken, {
            mode: 'concierge',
            capture: 'browser',
            gate: cfg?.voiceprint_gate_enabled === false ? '0' : '1',
            owner_profile_id: cfg?.owner_voiceprint_id || undefined,
            owner_name: cfg?.owner_voiceprint_name || undefined,
          })

      const ws = new WebSocket(wsUrl)
      ws.binaryType = 'arraybuffer'
      wsRef.current = ws

      ws.onopen = () => {
        if (!mountedRef.current || myGen !== duplexGenRef.current) return
        if (audioCtxRef.current?.state === 'suspended') {
          void audioCtxRef.current.resume().catch(() => {})
        }
        syncServerMute()
      }

      ws.onmessage = (ev) => {
        if (myGen !== duplexGenRef.current) return
        if (useDuplex && ev.data instanceof ArrayBuffer) {
          enqueueDuplexPCM24k(ev.data)
          return
        }
        try {
          const msg = JSON.parse(String(ev.data || ''))
          if (useDuplex) {
            switch (msg.type) {
              case 'ready': {
                if (!mountedRef.current) return
                duplexConnectedRef.current = true
                setDuplexConnected(true)
                setMicState('live')
                const sv = Boolean(msg.screen_vision)
                duplexScreenVisionRef.current = sv
                setDuplexScreenVision(sv)
                triggerPulse()
                syncServerMute()
                if (audioCtxRef.current?.state === 'suspended') {
                  showDuplexCaption('请轻点一次语音球激活手机麦克风', 6000)
                }
                notifications.show({
                  color: 'teal',
                  autoClose: 2600,
                  title: 'Gemini Live 双全工已连电脑',
                  message: `音色 ${String(msg.voice || 'Fola')} · 可直接语音查星序或操控电脑`,
                })
                break
              }
              case 'barge_in':
                flushDuplexPlayback()
                duplexProactiveQueueRef.current = []
                duplexOutTextRef.current = ''
                triggerPulse()
                break
              case 'activity': {
                const active = Boolean(msg.active)
                setIsSpeakingIn(active)
                if (active) triggerPulse()
                break
              }
              case 'level': {
                const rms = Number(msg.rms || 0)
                if (rms > 0.006) {
                  audioLevelRef.current = Math.min(1, Math.pow(rms * 6.8, 0.76))
                }
                break
              }
              case 'transcript_in': {
                const text = String(msg.text || '').trim()
                if (text) {
                  showDuplexCaption(`你：${text}`, msg.final ? 3200 : 6000)
                  if (msg.final) setLiveProgressText(`你：${text}`)
                }
                break
              }
              case 'transcript_out': {
                const chunk = String(msg.text || '')
                if (chunk) {
                  duplexOutTextRef.current += chunk
                  showDuplexCaption(duplexOutTextRef.current, 6000)
                }
                break
              }
              case 'turn_complete': {
                const finalOut = duplexOutTextRef.current.trim()
                if (finalOut) {
                  showDuplexCaption(finalOut, 4000)
                  setLiveProgressText(finalOut)
                }
                duplexOutTextRef.current = ''
                break
              }
              case 'tool_start': {
                const toolName = String(msg.name || '')
                const label = DUPLEX_TOOL_LABELS[toolName] || `正在执行 ${toolName}…`
                showDuplexCaption(label, 5000)
                triggerPulse()
                break
              }
              case 'screen_vision': {
                const sv = Boolean(msg.enabled)
                duplexScreenVisionRef.current = sv
                setDuplexScreenVision(sv)
                notifications.show({
                  color: sv ? 'teal' : 'gray',
                  autoClose: 2200,
                  message: sv ? '已开启电脑实时看屏（自动涂黑隐私应用）' : '已关闭电脑实时看屏',
                })
                break
              }
              case 'proactive_update': {
                const updId = String(msg.id || '').trim()
                if (updId) {
                  if (duplexProactiveSeenIdsRef.current.has(updId)) break
                  duplexProactiveSeenIdsRef.current.add(updId)
                }
                const title = String(msg.title || '后台更新').trim()
                const spoken = String(msg.spoken_text || msg.summary || title).trim()
                const subtitle = `🔔 ${title}：${String(msg.summary || spoken).trim()}`
                triggerPulse()
                showDuplexCaption(subtitle, 6500)
                setLiveProgressText(spoken)
                notifications.show({
                  color: msg.kind === 'approval_needed' ? 'amber' : 'teal',
                  autoClose: 4500,
                  title,
                  message: String(msg.summary || spoken).slice(0, 80),
                })
                if (
                  !msg.injected_to_model &&
                  !meetingSilentRef.current &&
                  settingsRef.current?.voice_policy !== 'muted' &&
                  spoken
                ) {
                  duplexProactiveQueueRef.current.push({ id: updId, spokenText: spoken, subtitle })
                  if (duplexProactiveQueueRef.current.length > 6) {
                    duplexProactiveQueueRef.current.shift()
                  }
                  void drainDuplexProactiveQueue(myGen)
                }
                break
              }
              case 'reconnected':
                notifications.show({ color: 'teal', autoClose: 2000, message: 'Gemini Live 会话已无感续接' })
                break
              case 'error': {
                serverErrored = true
                const detail = String(msg.message || 'Gemini Live 双全工连接失败')
                notifications.show({ color: 'orange', autoClose: 5500, title: '双全工连接异常', message: detail })
                mutedRef.current = true
                stopLiveMic()
                if (mountedRef.current) setMicState('blocked')
                break
              }
            }
            return
          }

          if (msg.type === 'ready') {
            if (!mountedRef.current) return
            setMicState('live')
            if (typeof msg.voiceprint_gated === 'boolean') {
              gateEnabledRef.current = msg.voiceprint_gated
              setGateEnabled(msg.voiceprint_gated)
            }
            syncServerMute()
          } else if (msg.type === 'gate_updated') {
            if (typeof msg.gate_enabled === 'boolean') {
              gateEnabledRef.current = msg.gate_enabled
              setGateEnabled(msg.gate_enabled)
            }
          } else if (msg.type === 'enrolled') {
            setLastRejected(null)
            triggerPulse()
            notifications.show({
              color: 'teal',
              title: '当前设备声纹已融合',
              message: `已补充到「${String(msg.speaker_name || '本人')}」声纹库（共 ${Number(msg.sample_count || 1)} 条样本），现在可直接说话`,
            })
          } else if (msg.type === 'error') {
            serverErrored = true
            const detail = String(msg.message || '本地流式语音引擎未就绪')
            notifications.show({ color: 'orange', title: '语音收音暂不可用', message: detail })
            mutedRef.current = true
            stopLiveMic()
            if (mountedRef.current) setMicState('blocked')
          } else if (msg.type === 'speech_state') {
            const speaking = Boolean(msg.speaking)
            setIsSpeakingIn(speaking)
            if (speaking) {
              triggerPulse()
            }
          } else if (msg.type === 'utterance') {
            setIsSpeakingIn(false)
            const text = String(msg.text || '').trim()
            if (text) {
              triggerPulse()
              sendVoiceUtteranceRef.current(text)
            }
          } else if (msg.type === 'rejected') {
            setIsSpeakingIn(false)
            const score = Number(msg.score || 0)
            const reason = String(msg.reason || 'voiceprint_mismatch')
            const canEnroll = Boolean(msg.can_enroll)
            setLastRejected({ score, reason, canEnroll })
            setRejectFlash(true)
            if (rejectFlashTimerRef.current) window.clearTimeout(rejectFlashTimerRef.current)
            rejectFlashTimerRef.current = window.setTimeout(() => setRejectFlash(false), 1200)
            const nowMs = Date.now()
            if (nowMs - lastRejectToastAtRef.current > 6000) {
              lastRejectToastAtRef.current = nowMs
              const pct = Math.round(score * 100)
              notifications.show({
                color: 'orange',
                autoClose: 4500,
                title: reason === 'too_short_unverified' ? '语音偏短未过声纹' : `声纹相似度 ${pct}% 未达阈值`,
                message:
                  reason === 'too_short_unverified'
                    ? '请稍说完整一点，或点左下角盾牌切自由收音'
                    : '戴耳机/户外音色与家中不同：点左下角盾牌可切自由收音，或在右下角面板一键融合当前耳机声纹',
              })
            }
          }
        } catch {
          // ignore malformed messages
        }
      }

      ws.onclose = () => {
        if (wsRef.current === ws) {
          wsRef.current = null
          duplexConnectedRef.current = false
          setDuplexConnected(false)
          flushDuplexPlayback()
          teardownAudioNodes()
        }
        setIsSpeakingIn(false)
        if (mountedRef.current && !mutedRef.current && !serverErrored) {
          setMicState('idle')
        }
      }

      ws.onerror = () => {
        try {
          ws.close()
        } catch {
          // ignore
        }
      }

      proc.onaudioprocess = (ev) => {
        if (!wsRef.current || wsRef.current.readyState !== WebSocket.OPEN) return
        const ch0 = ev.inputBuffer.getChannelData(0)
        const allowSend = useDuplex
          ? !mutedRef.current && !duplexProactiveSpeakingRef.current
          : !mutedRef.current && !speakingOutRef.current
        if (allowSend) {
          const rms = computeFloat32RMS(ch0)
          if (rms > 0.008) {
            audioLevelRef.current = Math.min(1, Math.pow(rms * 6.5, 0.78))
          }
          const pcm = downsampleFloat32ToPCM16(ch0, audioCtx.sampleRate, 16000)
          try {
            wsRef.current.send(pcm)
          } catch {
            // ignore
          }
        }
      }

      src.connect(proc)
      proc.connect(silentSink)
      silentSink.connect(audioCtx.destination)
    } catch (err) {
      stopLiveMic()
      if (mountedRef.current) {
        setMicState('blocked')
        const msg = err instanceof Error ? err.message : ''
        if (/audiosession|audio\s*capture/i.test(msg)) {
          notifications.show({
            color: 'orange',
            autoClose: 4500,
            title: '麦克风初始化未完成',
            message: '请轻点一次语音球重新启动手机麦克风。',
          })
        }
      }
    }
  }, [
    drainDuplexProactiveQueue,
    enqueueDuplexPCM24k,
    ensureSharedAudioContext,
    flushDuplexPlayback,
    resumeDuplexPlaybackCtx,
    showDuplexCaption,
    stopLiveMic,
    syncServerMute,
    teardownAudioNodes,
    triggerPulse,
  ])

  // Sync voiceprint gate + Gemini Live Duplex settings from backend Concierge config
  useEffect(() => {
    const cfg = mobileStateQuery.data?.state?.settings
    if (!cfg) return
    if (typeof cfg.voiceprint_gate_enabled === 'boolean') {
      gateEnabledRef.current = cfg.voiceprint_gate_enabled
      setGateEnabled(cfg.voiceprint_gate_enabled)
    }
    if (typeof cfg.live_duplex_screen_vision === 'boolean') {
      duplexScreenVisionRef.current = cfg.live_duplex_screen_vision
      setDuplexScreenVision(cfg.live_duplex_screen_vision)
    }
    if (!duplexUserToggledRef.current && typeof cfg.live_duplex_enabled === 'boolean') {
      const nextDuplex = cfg.live_duplex_enabled
      if (nextDuplex !== duplexEnabledRef.current) {
        duplexEnabledRef.current = nextDuplex
        setDuplexEnabled(nextDuplex)
        if (!mutedRef.current) {
          stopLiveMic()
          void startLiveMic()
        }
      }
    }
  }, [mobileStateQuery.data?.state?.settings, startLiveMic, stopLiveMic])

  // Sync mobile browser status bar / Dynamic Island color to dark obsidian while full-screen
  useEffect(() => {
    const meta = document.querySelector('meta[name="theme-color"]') as HTMLMetaElement | null
    const prevColor = meta?.getAttribute('content') || ''
    if (meta) meta.setAttribute('content', '#020814')
    return () => {
      if (meta && prevColor) meta.setAttribute('content', prevColor)
    }
  }, [])

  // Keep iOS screen awake while voice session is active.
  // IMPORTANT: Do NOT re-call setIOSAudioKeepAlive({ title }) on reactive state changes
  // (like isSpeakingOut/duplexScreenVision) — re-running AVAudioSession.setCategory mid-capture
  // interrupts WKWebView's active microphone track and can drop iOS into `.playback`.
  useEffect(() => {
    const keepAwake = micState === 'live' || micState === 'starting' || isSpeakingOut || awaitingReply
    setIOSIdleTimerDisabled(keepAwake)
  }, [awaitingReply, isSpeakingOut, micState])

  useEffect(() => {
    return () => {
      setIOSIdleTimerDisabled(false)
      setIOSAudioKeepAlive(false)
    }
  }, [])

  // Auto-start hands-free voiceprint-gated mic on open; resume iOS AudioContext on first touch
  useEffect(() => {
    mountedRef.current = true
    void startLiveMic()

    const resumeAudioOnGesture = () => {
      const ctx = ensureSharedAudioContext()
      ttsPlayerRef.current?.unlock(ctx)
    }
    const onVisibility = () => {
      if (document.visibilityState === 'hidden') {
        stopLiveMic()
        stopTTS()
      } else if (!mutedRef.current) {
        void startLiveMic()
      }
    }
    const onPageHide = () => {
      stopLiveMic()
      stopTTS()
    }

    window.addEventListener('pointerdown', resumeAudioOnGesture, { passive: true })
    document.addEventListener('visibilitychange', onVisibility)
    window.addEventListener('pagehide', onPageHide)
    return () => {
      mountedRef.current = false
      window.removeEventListener('pointerdown', resumeAudioOnGesture)
      document.removeEventListener('visibilitychange', onVisibility)
      window.removeEventListener('pagehide', onPageHide)
      if (unmuteTimerRef.current) window.clearTimeout(unmuteTimerRef.current)
      if (rejectFlashTimerRef.current) window.clearTimeout(rejectFlashTimerRef.current)
      if (duplexSubtitleTimerRef.current) window.clearTimeout(duplexSubtitleTimerRef.current)
      if (audioCtxRef.current) {
        try {
          void audioCtxRef.current.close()
        } catch {
          // ignore
        }
        audioCtxRef.current = null
      }
      if (holdRef.current.rafId !== null) window.cancelAnimationFrame(holdRef.current.rafId)
      onPageHide()
    }
  }, [ensureSharedAudioContext, startLiveMic, stopLiveMic, stopTTS])

  const cancelExitHold = useCallback(() => {
    if (holdRef.current.rafId !== null) {
      window.cancelAnimationFrame(holdRef.current.rafId)
      holdRef.current.rafId = null
    }
    holdRef.current.active = false
    setExitHoldProgress(0)
  }, [])

  const triggerExitFullscreen = useCallback(() => {
    cancelExitHold()
    try {
      navigator.vibrate?.(20)
    } catch {
      // ignore haptic errors
    }
    mutedRef.current = true
    stopLiveMic()
    stopTTS()
    if (onExitRef.current) {
      onExitRef.current()
      return
    }
    if (typeof window !== 'undefined') {
      const w = window as AstrorderAvatarHostWindow
      if (typeof w.__astrorderCloseAvatar === 'function') {
        w.__astrorderCloseAvatar()
        return
      }
      if (typeof w.astrorderDesktop?.hideNoosphereAvatar === 'function') {
        w.astrorderDesktop.hideNoosphereAvatar()
        return
      }
      if (isEmbedFullscreenAvatar()) {
        try {
          if (window.parent && window.parent !== window) {
            window.parent.postMessage({ type: 'astrorder:close-avatar' }, '*')
            return
          }
        } catch {
          // ignore cross-origin postMessage errors
        }
        try {
          window.close()
        } catch {
          // ignore window.close errors
        }
        return
      }
      if (window.history.length > 1) {
        window.history.back()
      }
    }
  }, [cancelExitHold, stopLiveMic, stopTTS])

  useEffect(() => {
    const onKeyDown = (e: KeyboardEvent) => {
      if (e.key !== 'Escape' || e.defaultPrevented) return
      if (sheetOpen) {
        e.preventDefault()
        setSheetOpen(false)
        return
      }
      const tag = (e.target as HTMLElement | null)?.tagName?.toLowerCase()
      if (tag === 'input' || tag === 'textarea') return
      if (onExitRef.current || isEmbedFullscreenAvatar()) {
        e.preventDefault()
        triggerExitFullscreen()
      }
    }
    window.addEventListener('keydown', onKeyDown)
    return () => window.removeEventListener('keydown', onKeyDown)
  }, [sheetOpen, triggerExitFullscreen])

  const handleSphereTap = useCallback(() => {
    triggerPulse()
    const ctx = ensureSharedAudioContext()
    ttsPlayerRef.current?.unlock(ctx)
    if (speakingOutRef.current || duplexPlaySourcesRef.current.size > 0) {
      flushDuplexPlayback()
      stopTTS()
    }
    if (micState !== 'live' && micState !== 'starting') {
      mutedRef.current = false
      void startLiveMic()
    }
  }, [ensureSharedAudioContext, flushDuplexPlayback, micState, startLiveMic, stopTTS, triggerPulse])

  const handleSpherePointerDown = useCallback(
    (e: React.PointerEvent<HTMLButtonElement>) => {
      if (e.button !== 0 && e.pointerType === 'mouse') return
      cancelExitHold()
      const ctx = ensureSharedAudioContext()
      ttsPlayerRef.current?.unlock(ctx)
      const now = performance.now()
      holdRef.current = {
        active: true,
        pointerId: e.pointerId,
        startX: e.clientX,
        startY: e.clientY,
        startedAt: now,
        rafId: null,
        exited: false,
      }
      const tick = (ts: number) => {
        if (!holdRef.current.active) return
        const elapsed = ts - holdRef.current.startedAt
        if (elapsed >= EXIT_HOLD_DELAY_MS) {
          const prog = Math.min(1, (elapsed - EXIT_HOLD_DELAY_MS) / (EXIT_HOLD_DURATION_MS - EXIT_HOLD_DELAY_MS))
          setExitHoldProgress(prog)
          if (prog >= 1) {
            holdRef.current.exited = true
            triggerExitFullscreen()
            return
          }
        }
        holdRef.current.rafId = window.requestAnimationFrame(tick)
      }
      holdRef.current.rafId = window.requestAnimationFrame(tick)
    },
    [cancelExitHold, ensureSharedAudioContext, triggerExitFullscreen],
  )

  const handleSpherePointerMove = useCallback(
    (e: React.PointerEvent<HTMLButtonElement>) => {
      if (!holdRef.current.active || holdRef.current.pointerId !== e.pointerId) return
      const dx = e.clientX - holdRef.current.startX
      const dy = e.clientY - holdRef.current.startY
      if (Math.hypot(dx, dy) > 26) {
        cancelExitHold()
      }
    },
    [cancelExitHold],
  )

  const handleSpherePointerUp = useCallback(
    (e: React.PointerEvent<HTMLButtonElement>) => {
      if (!holdRef.current.active || holdRef.current.pointerId !== e.pointerId) return
      const elapsed = performance.now() - holdRef.current.startedAt
      const moved = Math.hypot(e.clientX - holdRef.current.startX, e.clientY - holdRef.current.startY)
      const alreadyExited = holdRef.current.exited
      cancelExitHold()
      if (!alreadyExited && elapsed < 360 && moved < 20) {
        handleSphereTap()
      }
    },
    [cancelExitHold, handleSphereTap],
  )

  const toggleMic = useCallback(() => {
    if (micState === 'live' || micState === 'starting') {
      mutedRef.current = true
      stopLiveMic()
      setIOSAudioKeepAlive(false)
      setMicState('muted')
      return
    }
    mutedRef.current = false
    ensureSharedAudioContext()
    triggerPulse()
    void startLiveMic()
  }, [ensureSharedAudioContext, micState, startLiveMic, stopLiveMic, triggerPulse])

  // Allow Lock Screen / Dynamic Island / AirPods play-pause gestures to control Noosphere voice
  useEffect(() => {
    const onMediaCommand = (ev: Event) => {
      const action = (ev as CustomEvent<{ action?: string }>).detail?.action
      if (action === 'pause') {
        if (micState === 'live' || micState === 'starting') toggleMic()
      } else if (action === 'play') {
        if (micState === 'muted' || micState === 'idle') toggleMic()
      } else {
        toggleMic()
      }
    }
    window.addEventListener('astrorder:ios-media-command', onMediaCommand)
    return () => window.removeEventListener('astrorder:ios-media-command', onMediaCommand)
  }, [micState, toggleMic])

  const toggleVoiceprintGate = useCallback(() => {
    const next = !gateEnabledRef.current
    gateEnabledRef.current = next
    setGateEnabled(next)
    setLastRejected(null)
    triggerPulse()
    const ws = wsRef.current
    if (ws && ws.readyState === WebSocket.OPEN) {
      try {
        ws.send(JSON.stringify({ type: 'set_gate', enabled: next }))
      } catch {
        // ignore send errors
      }
    }
    void api.updateConciergeSettings({ voiceprint_gate_enabled: next }).catch(() => {})
    notifications.show({
      color: next ? 'cyan' : 'teal',
      autoClose: 2200,
      message: next ? '已开启本人声纹过滤（仅识别你的声音）' : '已切换自由收音模式（戴耳机/户外直接识别）',
    })
  }, [triggerPulse])

  const toggleDuplexMode = useCallback(() => {
    const next = !duplexEnabledRef.current
    if (next && liveDuplexStatusQuery.data && liveDuplexStatusQuery.data.ok && !liveDuplexStatusQuery.data.ready) {
      notifications.show({
        color: 'amber',
        autoClose: 4500,
        title: '尚未配置 Google AI Studio API Key',
        message: '请先在「识海 → 语音与助手设置」中填写并保存 Gemini API Key 后再开启双全工。',
      })
      return
    }
    duplexUserToggledRef.current = true
    duplexEnabledRef.current = next
    setDuplexEnabled(next)
    if (next) {
      mutedRef.current = false
    }
    triggerPulse()
    const ctx = ensureSharedAudioContext()
    ttsPlayerRef.current?.unlock(ctx)
    if (typeof api.updateConciergeSettings === 'function') {
      void api.updateConciergeSettings({ live_duplex_enabled: next }).catch(() => {})
    }
    stopLiveMic()
    stopTTS()
    if (!mutedRef.current) {
      void startLiveMic()
    }
  }, [ensureSharedAudioContext, liveDuplexStatusQuery.data, startLiveMic, stopLiveMic, stopTTS, triggerPulse])

  const toggleDuplexScreenVision = useCallback(() => {
    const next = !duplexScreenVisionRef.current
    duplexScreenVisionRef.current = next
    setDuplexScreenVision(next)
    triggerPulse()
    const ws = wsRef.current
    if (duplexEnabledRef.current && ws && ws.readyState === WebSocket.OPEN) {
      try {
        ws.send(JSON.stringify({ type: 'set_screen_vision', enabled: next }))
      } catch {
        // ignore
      }
    }
    if (typeof api.updateConciergeSettings === 'function') {
      void api.updateConciergeSettings({ live_duplex_screen_vision: next }).catch(() => {})
    }
  }, [triggerPulse])

  const enrollLastVoiceprint = useCallback(() => {
    const ws = wsRef.current
    if (!ws || ws.readyState !== WebSocket.OPEN) return
    try {
      ws.send(JSON.stringify({ type: 'enroll_last' }))
    } catch {
      // ignore
    }
  }, [])

  const data = mobileStateQuery.data
  const state = data?.state
  const realms = (data?.realms || []).filter((r) => !r.archived)
  const packs = (data?.preflight_packs || []).filter(
    (p) =>
      p.status === 'pending' &&
      p.execution_status !== 'failed' &&
      !optimisticDismissedIds[p.id],
  )
  const briefs = data?.battle_briefs || []
  const dueDecisions = data?.due_decisions || []
  const topLoops = data?.top_loops || []
  const activeJobs = state?.active_jobs || []

  const openFullNoosphere = useCallback(
    (extraParams?: Record<string, string>) => {
      mutedRef.current = true
      stopLiveMic()
      stopTTS()
      const params = new URLSearchParams(extraParams || {})
      if (!params.has('realm') && realmId) params.set('realm', realmId)
      const qs = params.toString()
      const targetPath = `/mobile/noosphere${qs ? `?${qs}` : ''}`
      if (onOpenNoosphere) {
        onOpenNoosphere(targetPath)
        return
      }
      if (typeof window !== 'undefined') {
        const w = window as AstrorderAvatarHostWindow
        if (typeof w.__astrorderOpenNoosphere === 'function') {
          w.__astrorderOpenNoosphere(targetPath)
          return
        }
        if (isEmbedFullscreenAvatar() && window.parent && window.parent !== window) {
          try {
            window.parent.postMessage({ type: 'astrorder:open-noosphere', path: targetPath }, '*')
            return
          } catch {
            // ignore cross-origin postMessage errors
          }
        }
      }
      if (navRef.current) {
        navRef.current(targetPath)
      } else if (typeof window !== 'undefined') {
        window.dispatchEvent(new CustomEvent('astrorder:navigate', { detail: { to: targetPath } }))
      }
    },
    [onOpenNoosphere, realmId, stopLiveMic, stopTTS],
  )

  const handleSelectRealm = useCallback(
    (nextRealmId: string, lockRealm: boolean) => {
      setRealmId(nextRealmId)
      setRealmLocked(lockRealm)
      try {
        window.localStorage.setItem('astrorder:noosphere-home-realm', nextRealmId)
      } catch {
        // ignore storage errors
      }
      if (nextRealmId && typeof api.updateConciergeSettings === 'function') {
        void api.updateConciergeSettings({ active_realm_id: nextRealmId }).catch(() => {})
      }
      triggerPulse()
    },
    [triggerPulse],
  )

  const sphereMood: HoloCoreMood = isSpeakingIn
    ? 'listening'
    : isSpeakingOut
      ? 'speaking'
      : sendUtteranceMutation.isPending || awaitingReply || isSynthesizingTTS || state?.steward_busy
        ? 'working'
        : packs.length > 0
          ? 'approval'
          : activeJobs.length > 0
            ? 'working'
            : 'idle'

  const micLive = micState === 'live' || micState === 'starting'

  const renderRealmSwitcher = realms.length > 0 && (
    <div className="mnoo-realm-switcher" role="group" aria-label="选择识海域">
      <button
        type="button"
        className={`mnoo-realm-pill${!realmLocked ? ' is-active' : ''}`}
        aria-pressed={!realmLocked}
        onClick={() => setRealmLocked(false)}
      >
        自动
      </button>
      {realms.map((rm) => {
        const isCurrent = realmId === rm.id
        const isSelected = realmLocked && isCurrent
        return (
          <button
            key={rm.id}
            type="button"
            className={`mnoo-realm-pill${isSelected ? ' is-active' : isCurrent ? ' is-current' : ''}`}
            aria-pressed={isSelected}
            onClick={() => handleSelectRealm(rm.id, true)}
          >
            <span
              className="mnoo-realm-dot"
              style={{ background: realmAccentColor(rm.accent) }}
              aria-hidden="true"
            />
            <span>{rm.name}</span>
          </button>
        )
      })}
    </div>
  )

  const embedFullscreen = isEmbedFullscreenAvatar()

  return (
    <div
      className={`mnoo-holo-screen is-${sphereMood}`}
      data-mobile-noosphere="true"
      data-embed-fullscreen={embedFullscreen ? 'true' : undefined}
      onContextMenu={(e) => e.preventDefault()}
    >
      <div className="mnoo-sr-only sr-only" role="status" aria-live="polite" aria-atomic="true">
        {liveProgressText}
      </div>
      {/* Accessible Top Bar: Visible Exit / Self-Collapse, Compact Realm Switcher, Full Noosphere Link */}
      {inRouter && <VoiceRouterNavigateBridge onBind={bindNavigate} />}
      <div className="mnoo-top-bar" role="navigation" aria-label="识海语音导航">
        <button
          type="button"
          className="mnoo-top-btn"
          aria-label={embedFullscreen ? '收起化身' : '返回'}
          data-testid="mnoo-collapse-avatar-btn"
          onClick={triggerExitFullscreen}
        >
          {embedFullscreen ? <IconX size={16} aria-hidden="true" /> : <IconArrowLeft size={16} aria-hidden="true" />}
          <span>{embedFullscreen ? '收起化身' : '返回'}</span>
        </button>
        {renderRealmSwitcher}
        <button
          type="button"
          className="mnoo-top-btn"
          aria-label="打开完整识海"
          onClick={() => openFullNoosphere()}
        >
          <span>完整识海</span>
          <IconArrowUpRight size={14} aria-hidden="true" />
        </button>
      </div>
      {/* Pure Full-Screen 60fps 3D Holographic Sphere — Tap to Wake/Interrupt, Long-Press (650ms) to Exit */}
      <button
        type="button"
        className="mnoo-holo-stage-btn"
        aria-label="识海语音球，点按唤醒说话，长按退出全屏"
        onPointerDown={handleSpherePointerDown}
        onPointerMove={handleSpherePointerMove}
        onPointerUp={handleSpherePointerUp}
        onPointerCancel={cancelExitHold}
        onKeyDown={(e) => {
          if (e.key === 'Escape') {
            e.preventDefault()
            triggerExitFullscreen()
          }
        }}
      >
        <HolographicCoreCanvas
          fullBleed
          mood={sphereMood}
          satelliteCount={activeJobs.length}
          audioLevelRef={audioLevelRef}
          pulseSeq={pulseSeq}
          ariaLabel="识海语音球"
        />
      </button>

      {/* Pure Visual Circular Exit Ring while Long-Pressing the Holographic Core (Zero Text Clutter) */}
      {exitHoldProgress > 0 && (
        <div className="mnoo-exit-ring-wrap" aria-hidden="true">
          <svg className="mnoo-exit-ring-svg" viewBox="0 0 220 220">
            <circle cx="110" cy="110" r="98" className="mnoo-exit-ring-track" />
            <circle
              cx="110"
              cy="110"
              r="98"
              className="mnoo-exit-ring-arc"
              style={{
                strokeDasharray: `${2 * Math.PI * 98}`,
                strokeDashoffset: `${2 * Math.PI * 98 * (1 - exitHoldProgress)}`,
              }}
            />
          </svg>
        </div>
      )}

      {/* Live Duplex Subtitle & Quick PC-Control Toggles */}
      {duplexSubtitle && (
        <div className="mnoo-duplex-subtitle" aria-hidden="true">
          {duplexSubtitle}
        </div>
      )}
      <div className="mnoo-duplex-bar" role="group" aria-label="双全工语音与电脑看屏">
        <button
          type="button"
          className={`mnoo-duplex-pill${duplexEnabled ? ' is-duplex-on' : ''}${duplexConnected ? ' is-duplex-live' : ''}`}
          aria-pressed={duplexEnabled}
          onClick={toggleDuplexMode}
        >
          <IconSparkles size={14} aria-hidden="true" />
          <span>{duplexEnabled && !duplexConnected ? '双全工连接中' : '双全工'}</span>
          {duplexConnected && <span className="mnoo-duplex-dot" aria-hidden="true" />}
        </button>
        {duplexEnabled && (
          <button
            type="button"
            className={`mnoo-duplex-pill${duplexScreenVision ? ' is-vision-on' : ''}`}
            aria-pressed={duplexScreenVision}
            onClick={toggleDuplexScreenVision}
          >
            <IconDeviceDesktop size={14} aria-hidden="true" />
            <span>电脑看屏</span>
          </button>
        )}
      </div>

      {/* Minimal Icon-Only Floating Controls (Zero Text Clutter) */}
      <div className="mnoo-holo-dock" role="toolbar" aria-label="语音控制">
        <button
          type="button"
          className={`mnoo-orb-ctl${gateEnabled ? ' is-live' : ''}${rejectFlash ? ' is-warn' : ''}`}
          aria-label={gateEnabled ? '本人声纹过滤已开启，点按切换自由收音' : '自由收音模式，点按开启本人声纹过滤'}
          aria-pressed={gateEnabled}
          onClick={toggleVoiceprintGate}
        >
          {gateEnabled ? <IconShieldCheck size={20} /> : <IconShieldOff size={20} />}
        </button>

        <button
          type="button"
          className={`mnoo-orb-ctl is-mic${micLive ? ' is-live' : ''}${isSpeakingIn ? ' is-hot' : ''}`}
          aria-label={micLive ? '暂停麦克风收音' : '开启麦克风说话'}
          onClick={toggleMic}
        >
          {micLive ? <IconMicrophone size={22} /> : <IconMicrophoneOff size={22} />}
        </button>

        <button
          type="button"
          className={`mnoo-orb-ctl${sheetOpen ? ' is-active' : ''}`}
          aria-label="打开识海面板"
          onClick={() => setSheetOpen((v) => !v)}
        >
          <IconLayoutGrid size={20} />
          {(packs.length > 0 || dueDecisions.length > 0 || Boolean(lastRejected?.canEnroll)) && (
            <span className="mnoo-orb-badge" aria-hidden="true" />
          )}
        </button>
      </div>

      {/* Optional Slide-Up Utility Sheet (Hidden by Default for Pure Full-Screen Holographic Experience) */}
      {sheetOpen && (
        <div className="mnoo-sheet-backdrop" onClick={() => setSheetOpen(false)}>
          <section
            className="mnoo-sheet"
            role="dialog"
            aria-label="识海任务与预审面板"
            onClick={(e) => e.stopPropagation()}
          >
            <div className="mnoo-sheet-head">
              <div className="mnoo-sheet-tabs">
                <button
                  type="button"
                  className={`mnoo-sheet-tab${sheetTab === 'cards' ? ' is-active' : ''}`}
                  onClick={() => setSheetTab('cards')}
                >
                  预审与简报
                </button>
                <button
                  type="button"
                  className={`mnoo-sheet-tab${sheetTab === 'radar' ? ' is-active' : ''}`}
                  onClick={() => setSheetTab('radar')}
                >
                  承诺追踪 ({topLoops.length})
                </button>
              </div>
              <div style={{ display: 'flex', gap: 6 }}>
                <button
                  type="button"
                  className="mnoo-sheet-icon-btn"
                  aria-label="开启新会话"
                  disabled={newSessionMutation.isPending}
                  onClick={() => newSessionMutation.mutate()}
                >
                  <IconPlus size={16} />
                </button>
                <button
                  type="button"
                  className="mnoo-sheet-icon-btn"
                  aria-label="关闭面板"
                  onClick={() => setSheetOpen(false)}
                >
                  <IconX size={16} />
                </button>
              </div>
            </div>

            <div className="mnoo-sheet-body">
              {realms.length > 0 && (
                <div className="mnoo-sheet-realm-row">
                  {renderRealmSwitcher}
                </div>
              )}
              {lastRejected?.canEnroll && (
                <article className="mnoo-dark-card is-amber">
                  <div className="mnoo-dark-title">
                    检测到耳机/新环境音色差异（相似度 {Math.round(lastRejected.score * 100)}%）
                  </div>
                  <div className="mnoo-dark-sub">
                    可以把刚才那句声音直接融合进你的声纹库，之后戴这款耳机在户外也能快速识别你的声音。
                  </div>
                  <div className="mnoo-dark-actions">
                    <button
                      type="button"
                      className="mnoo-dark-btn is-primary"
                      onClick={enrollLastVoiceprint}
                    >
                      <IconCheck size={14} />
                      融入当前耳机声纹
                    </button>
                    <button
                      type="button"
                      className="mnoo-dark-btn"
                      onClick={toggleVoiceprintGate}
                    >
                      改用自由收音
                    </button>
                  </div>
                </article>
              )}
              {sheetTab === 'cards' ? (
                <>
                  {packs.map((pack) => {
                    const isHighRiskReject =
                      pack.recommended_action === 'reject' && (pack.triggered_redlines?.length || 0) > 0
                    const isDismiss = pack.recommended_action === 'dismiss'
                    const isDispatch = pack.recommended_action === 'dispatch_fix'
                    const primaryAction: 'approve' | 'reject' | 'dispatch_fix' | 'dismiss' = isHighRiskReject
                      ? 'reject'
                      : isDispatch
                        ? 'dispatch_fix'
                        : isDismiss
                          ? 'dismiss'
                          : 'approve'
                    const primaryLabel = isHighRiskReject
                      ? '退回'
                      : isDispatch
                        ? '派发修复'
                        : isDismiss
                          ? '忽略'
                          : pack.scope_relevance === 'out_of_scope'
                            ? '轻量放行'
                            : '确认放行'

                    return (
                      <article
                        key={pack.id}
                        className={`mnoo-dark-card ${isHighRiskReject ? 'is-amber' : ''}`}
                      >
                        <div className="mnoo-dark-title">
                          {pack.autonomy_level === 'L3' ? '需拍板' : '建议复核'} · {pack.title}
                        </div>
                        <div className="mnoo-dark-sub">
                          {pack.triggered_redlines?.[0]
                            ? `${pack.triggered_redlines[0]} · ${pack.recommendation}`
                            : pack.recommendation}
                        </div>
                        <div className="mnoo-dark-actions">
                          <button
                            type="button"
                            className={`mnoo-dark-btn ${isDismiss ? '' : 'is-primary'}`}
                            onClick={() =>
                              actPreFlightMutation.mutate({
                                pack,
                                action: primaryAction,
                              })
                            }
                          >
                            {!isHighRiskReject && !isDismiss && <IconCheck size={14} />}
                            {primaryLabel}
                          </button>
                          <button
                            type="button"
                            className="mnoo-dark-btn"
                            onClick={() =>
                              actPreFlightMutation.mutate({
                                pack,
                                action: isHighRiskReject ? 'approve' : 'dismiss',
                              })
                            }
                          >
                            {isHighRiskReject ? '仍放行' : '忽略'}
                          </button>
                        </div>
                      </article>
                    )
                  })}

                  {dueDecisions.slice(0, 3).map((dec) => (
                    <article key={dec.id} className="mnoo-dark-card is-amber">
                      <div className="mnoo-dark-title">待复盘决策 · {dec.title}</div>
                      <div className="mnoo-dark-sub">{dec.verdict}</div>
                      <div className="mnoo-dark-actions">
                        <button
                          type="button"
                          className="mnoo-dark-btn is-primary"
                          onClick={() =>
                            openFullNoosphere({
                              tab: 'council',
                              decision: dec.id,
                              realm: dec.realm_id || realmId,
                            })
                          }
                        >
                          <span>前往复盘</span>
                          <IconArrowUpRight size={14} aria-hidden="true" />
                        </button>
                      </div>
                    </article>
                  ))}

                  {briefs.slice(0, 1).map((b) => (
                    <article key={b.id} className="mnoo-dark-card">
                      <div className="mnoo-dark-title">{b.title}</div>
                      <div className="mnoo-dark-sub">{b.summary}</div>
                    </article>
                  ))}

                  {state?.last_reply && (
                    <article className="mnoo-dark-card">
                      <div className="mnoo-dark-sub" style={{ marginBottom: 4 }}>
                        最近回应
                      </div>
                      <div className="mnoo-dark-title" style={{ fontWeight: 500 }}>
                        {state.last_reply.text}
                      </div>
                    </article>
                  )}

                  <form
                    className="mnoo-dark-form"
                    onSubmit={(e) => {
                      e.preventDefault()
                      ttsPlayerRef.current?.unlock(ensureSharedAudioContext())
                      if (textDraft.trim()) {
                        sendUtteranceMutation.mutate({
                          text: textDraft.trim(),
                          autoRoute: !realmLocked,
                        })
                      }
                    }}
                  >
                    <input
                      className="mnoo-dark-input"
                      placeholder="静默文字指令…"
                      value={textDraft}
                      onChange={(e) => setTextDraft(e.target.value)}
                    />
                    <button
                      type="submit"
                      className="mnoo-dark-btn is-primary"
                      aria-label="发送指令"
                      disabled={!textDraft.trim() || sendUtteranceMutation.isPending}
                    >
                      <IconSend size={15} />
                    </button>
                  </form>
                </>
              ) : topLoops.length === 0 ? (
                <div className="mnoo-dark-sub" style={{ textAlign: 'center', padding: '20px 0' }}>
                  暂无未闭环承诺
                </div>
              ) : (
                topLoops.slice(0, 8).map((lp) => (
                  <article key={lp.id} className="mnoo-dark-card">
                    <div className="mnoo-dark-title">
                      {lp.counterparty ? `${lp.counterparty} · ` : ''}
                      {lp.title}
                    </div>
                    <div className="mnoo-dark-sub">{lp.status_label}</div>
                    <div className="mnoo-dark-actions">
                      <button
                        type="button"
                        className="mnoo-dark-btn"
                        disabled={resolvingLoopId === lp.id}
                        onClick={() => void handleLoopAction(lp, 'draft_nudge')}
                      >
                        起草催办
                      </button>
                      <button
                        type="button"
                        className="mnoo-dark-btn is-primary"
                        disabled={resolvingLoopId === lp.id}
                        onClick={() => void handleLoopAction(lp, 'close')}
                      >
                        标记闭环
                      </button>
                    </div>
                  </article>
                ))
              )}
            </div>
          </section>
        </div>
      )}
    </div>
  )
}
