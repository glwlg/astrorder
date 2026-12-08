import { notifications } from '@mantine/notifications'
import {
  IconCheck,
  IconLayoutGrid,
  IconMicrophone,
  IconMicrophoneOff,
  IconPlus,
  IconSend,
  IconShieldCheck,
  IconShieldOff,
  IconX,
} from '@tabler/icons-react'
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { useCallback, useEffect, useRef, useState } from 'react'
import {
  api,
  resolveWsAuthToken,
  type NoosphereOpenLoop,
  type NoospherePreFlightPack,
} from '../../../api/client'
import { buildLocalVoiceStreamUrl } from '../../chat/localVoiceStream'
import { ChunkedTTSPlayer } from '../../../utils/ttsPlayer'
import { HolographicCoreCanvas, type HoloCoreMood } from './HolographicCoreCanvas'
import './mobileNoosphere.css'

type MicState = 'idle' | 'starting' | 'live' | 'muted' | 'blocked' | 'unavailable'
type SheetTab = 'cards' | 'radar'

const EXIT_HOLD_DELAY_MS = 120
const EXIT_HOLD_DURATION_MS = 650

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

function sendIdleKeepalive() {
  try {
    void fetch('/api/v1/concierge/mobile/listening', {
      method: 'POST',
      headers: readBearerHeaders(),
      credentials: 'same-origin',
      body: JSON.stringify({ phase: 'idle' }),
      keepalive: true,
    }).catch(() => {})
  } catch {
    // ignore best-effort cleanup
  }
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

export interface MobileNoospherePageProps {
  onExit?: () => void
}

export function MobileNoospherePage({ onExit }: MobileNoospherePageProps = {}) {
  const queryClient = useQueryClient()
  const [realmId] = useState('realm_work')
  const [micState, setMicState] = useState<MicState>('idle')
  const [isSpeakingIn, setIsSpeakingIn] = useState(false)
  const [isSpeakingOut, setIsSpeakingOut] = useState(false)
  const [pulseSeq, setPulseSeq] = useState(0)
  const [sheetOpen, setSheetOpen] = useState(false)
  const [sheetTab, setSheetTab] = useState<SheetTab>('cards')
  const [textDraft, setTextDraft] = useState('')
  const [resolvingLoopId, setResolvingLoopId] = useState<string | null>(null)
  const [exitHoldProgress, setExitHoldProgress] = useState(0)
  const [gateEnabled, setGateEnabled] = useState<boolean>(true)
  const [rejectFlash, setRejectFlash] = useState(false)
  const [lastRejected, setLastRejected] = useState<{ score: number; reason: string; canEnroll: boolean } | null>(null)
  const lastRejectToastAtRef = useRef(0)
  const rejectFlashTimerRef = useRef<number | null>(null)
  const gateEnabledRef = useRef(true)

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
  const pushedListeningRef = useRef(false)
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

  const mobileStateQuery = useQuery({
    queryKey: ['astrorder', 'concierge', 'mobile-state', realmId],
    queryFn: () => api.getConciergeMobileState(realmId),
    staleTime: 6_000,
    refetchInterval: 20_000,
  })

  const settingsRef = useRef(mobileStateQuery.data?.state?.settings)
  settingsRef.current = mobileStateQuery.data?.state?.settings

  useEffect(() => {
    const cfg = mobileStateQuery.data?.state?.settings
    if (cfg && typeof cfg.voiceprint_gate_enabled === 'boolean') {
      gateEnabledRef.current = cfg.voiceprint_gate_enabled
      setGateEnabled(cfg.voiceprint_gate_enabled)
    }
  }, [mobileStateQuery.data?.state?.settings])

  const invalidateAll = useCallback(() => {
    void queryClient.invalidateQueries({ queryKey: ['astrorder', 'concierge'] })
    void queryClient.invalidateQueries({ queryKey: ['astrorder', 'noosphere'] })
  }, [queryClient])

  const syncServerMute = useCallback(() => {
    const ws = wsRef.current
    if (!ws || ws.readyState !== WebSocket.OPEN) return
    const shouldMute = mutedRef.current || speakingOutRef.current
    try {
      ws.send(JSON.stringify({ type: 'mute', muted: shouldMute }))
    } catch {
      // ignore send errors
    }
  }, [])

  const schedulePostTTSUnmute = useCallback(() => {
    if (unmuteTimerRef.current) window.clearTimeout(unmuteTimerRef.current)
    unmuteTimerRef.current = window.setTimeout(() => {
      syncServerMute()
    }, 360)
  }, [syncServerMute])

  const stopTTS = useCallback(() => {
    speakingOutRef.current = false
    setIsSpeakingOut(false)
    ttsPlayerRef.current?.stop()
    syncServerMute()
  }, [syncServerMute])

  const speakReply = useCallback(
    async (text: string) => {
      const clean = text.trim()
      if (!clean) return
      const cfg = settingsRef.current
      if (cfg?.voice_policy === 'muted') return

      stopTTS()
      speakingOutRef.current = true
      setIsSpeakingOut(true)
      syncServerMute()
      triggerPulse()

      await ttsPlayerRef.current?.speak(clean, {
        voice: cfg?.tts_voice || 'auto',
        rate: Number(cfg?.tts_rate || 1.05),
        fallbackToBrowser: true,
        onEnd: () => {
          if (!mountedRef.current) return
          speakingOutRef.current = false
          setIsSpeakingOut(false)
          schedulePostTTSUnmute()
        },
      })
    },
    [schedulePostTTSUnmute, stopTTS, syncServerMute, triggerPulse],
  )

  const sendUtteranceMutation = useMutation({
    mutationFn: (text: string) =>
      api.sendConciergeUtterance({ text, source: 'mobile_pwa', realm_id: realmId }),
    onSuccess: (res) => {
      setTextDraft('')
      invalidateAll()
      if (res.spoken_reply && res.should_speak !== false) {
        void speakReply(res.spoken_reply)
      }
    },
    onError: (err: Error) => {
      notifications.show({ title: '发送失败', message: err.message, color: 'red' })
    },
  })
  const sendUtteranceRef = useRef(sendUtteranceMutation.mutate)
  sendUtteranceRef.current = sendUtteranceMutation.mutate

  const newSessionMutation = useMutation({
    mutationFn: () => api.newConciergeSession({ source: 'mobile_pwa' }),
    onSuccess: (res) => {
      invalidateAll()
      triggerPulse()
      if (res.spoken_reply) void speakReply(res.spoken_reply)
    },
  })

  const actPreFlightMutation = useMutation({
    mutationFn: async (vars: {
      pack: NoospherePreFlightPack
      action: 'approve' | 'reject' | 'dispatch_fix' | 'dismiss'
    }) => {
      await api.actOnNoospherePreFlight(vars.pack.id, { action: vars.action })
      if (vars.action === 'dispatch_fix') {
        await api.sendConciergeUtterance({
          text: `请立即处理预审异常「${vars.pack.title}」：${vars.pack.recommendation}`,
          source: 'mobile_pwa',
          realm_id: realmId,
        })
      }
    },
    onSuccess: () => {
      invalidateAll()
      triggerPulse()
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
    if (audioCtxRef.current) {
      try {
        void audioCtxRef.current.close()
      } catch {
        // ignore
      }
      audioCtxRef.current = null
    }
    if (streamRef.current) {
      try {
        streamRef.current.getTracks().forEach((t) => t.stop())
      } catch {
        // ignore
      }
      streamRef.current = null
    }
  }, [])

  const stopLiveMic = useCallback(() => {
    setIsSpeakingIn(false)
    if (pushedListeningRef.current) {
      pushedListeningRef.current = false
      void api.setConciergeMobileListening({ phase: 'idle' }).catch(() => {})
    }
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
  }, [teardownAudioNodes])

  const startLiveMic = useCallback(async () => {
    if (!mountedRef.current || mutedRef.current) return
    if (wsRef.current && (wsRef.current.readyState === WebSocket.OPEN || wsRef.current.readyState === WebSocket.CONNECTING)) {
      if (audioCtxRef.current?.state === 'suspended') {
        void audioCtxRef.current.resume().catch(() => {})
      }
      return
    }
    if (!navigator.mediaDevices?.getUserMedia) {
      setMicState('unavailable')
      return
    }

    setMicState('starting')
    let serverErrored = false
    try {
      const stream = await navigator.mediaDevices.getUserMedia({
        audio: {
          echoCancellation: true,
          noiseSuppression: true,
          autoGainControl: true,
          channelCount: 1,
        },
      })
      if (!mountedRef.current || mutedRef.current) {
        stream.getTracks().forEach((t) => t.stop())
        return
      }
      streamRef.current = stream

      const AudioCtxCtor =
        window.AudioContext || (window as unknown as { webkitAudioContext: typeof AudioContext }).webkitAudioContext
      const audioCtx = new AudioCtxCtor()
      if (audioCtx.state === 'suspended') {
        await audioCtx.resume().catch(() => {})
      }
      audioCtxRef.current = audioCtx
      const src = audioCtx.createMediaStreamSource(stream)
      const proc = audioCtx.createScriptProcessor(4096, 1, 1)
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
      if (!mountedRef.current || mutedRef.current) {
        teardownAudioNodes()
        return
      }

      const cfg = settingsRef.current
      const wsUrl = buildLocalVoiceStreamUrl(wsToken, {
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
        if (!mountedRef.current) return
        if (audioCtxRef.current?.state === 'suspended') {
          void audioCtxRef.current.resume().catch(() => {})
        }
        syncServerMute()
      }

      ws.onmessage = (ev) => {
        try {
          const msg = JSON.parse(String(ev.data || ''))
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
              pushedListeningRef.current = true
              void api.setConciergeMobileListening({ phase: 'recording' }).catch(() => {})
            } else if (pushedListeningRef.current) {
              pushedListeningRef.current = false
              void api.setConciergeMobileListening({ phase: 'idle' }).catch(() => {})
            }
          } else if (msg.type === 'utterance') {
            setIsSpeakingIn(false)
            if (pushedListeningRef.current) {
              pushedListeningRef.current = false
              void api.setConciergeMobileListening({ phase: 'idle' }).catch(() => {})
            }
            const text = String(msg.text || '').trim()
            if (text) {
              triggerPulse()
              sendUtteranceRef.current(text)
            }
          } else if (msg.type === 'rejected') {
            setIsSpeakingIn(false)
            if (pushedListeningRef.current) {
              pushedListeningRef.current = false
              void api.setConciergeMobileListening({ phase: 'idle' }).catch(() => {})
            }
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
          teardownAudioNodes()
        }
        setIsSpeakingIn(false)
        if (pushedListeningRef.current) {
          pushedListeningRef.current = false
          void api.setConciergeMobileListening({ phase: 'idle' }).catch(() => {})
        }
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
        if (!mutedRef.current && !speakingOutRef.current) {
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
    } catch {
      stopLiveMic()
      if (mountedRef.current) {
        setMicState('blocked')
      }
    }
  }, [stopLiveMic, syncServerMute, teardownAudioNodes, triggerPulse])

  // Sync mobile browser status bar / Dynamic Island color to dark obsidian while full-screen
  useEffect(() => {
    const meta = document.querySelector('meta[name="theme-color"]') as HTMLMetaElement | null
    const prevColor = meta?.getAttribute('content') || ''
    if (meta) meta.setAttribute('content', '#020814')
    return () => {
      if (meta && prevColor) meta.setAttribute('content', prevColor)
    }
  }, [])

  // Auto-start hands-free voiceprint-gated mic on open; resume iOS AudioContext on first touch
  useEffect(() => {
    mountedRef.current = true
    void startLiveMic()

    const resumeAudioOnGesture = () => {
      if (audioCtxRef.current?.state === 'suspended') {
        void audioCtxRef.current.resume().catch(() => {})
      }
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
      if (pushedListeningRef.current) {
        pushedListeningRef.current = false
        sendIdleKeepalive()
      }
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
      if (holdRef.current.rafId !== null) window.cancelAnimationFrame(holdRef.current.rafId)
      onPageHide()
    }
  }, [startLiveMic, stopLiveMic, stopTTS])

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
    } else if (typeof window !== 'undefined' && window.history.length > 1) {
      window.history.back()
    }
  }, [cancelExitHold, stopLiveMic, stopTTS])

  const handleSphereTap = useCallback(() => {
    triggerPulse()
    if (audioCtxRef.current?.state === 'suspended') {
      void audioCtxRef.current.resume().catch(() => {})
    }
    if (speakingOutRef.current) {
      stopTTS()
    }
    if (micState !== 'live' && micState !== 'starting') {
      mutedRef.current = false
      void startLiveMic()
    }
  }, [micState, startLiveMic, stopTTS, triggerPulse])

  const handleSpherePointerDown = useCallback(
    (e: React.PointerEvent<HTMLButtonElement>) => {
      if (e.button !== 0 && e.pointerType === 'mouse') return
      cancelExitHold()
      if (audioCtxRef.current?.state === 'suspended') {
        void audioCtxRef.current.resume().catch(() => {})
      }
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
    [cancelExitHold, triggerExitFullscreen],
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
      setMicState('muted')
      return
    }
    mutedRef.current = false
    triggerPulse()
    void startLiveMic()
  }, [micState, startLiveMic, stopLiveMic, triggerPulse])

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
  const packs = data?.preflight_packs || []
  const briefs = data?.battle_briefs || []
  const topLoops = data?.top_loops || []
  const activeJobs = state?.active_jobs || []

  const sphereMood: HoloCoreMood = isSpeakingIn
    ? 'listening'
    : isSpeakingOut
      ? 'speaking'
      : sendUtteranceMutation.isPending || state?.steward_busy
        ? 'working'
        : packs.length > 0
          ? 'approval'
          : activeJobs.length > 0
            ? 'working'
            : 'idle'

  const micLive = micState === 'live' || micState === 'starting'

  return (
    <div
      className={`mnoo-holo-screen is-${sphereMood}`}
      data-mobile-noosphere="true"
      onContextMenu={(e) => e.preventDefault()}
    >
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
          {(packs.length > 0 || Boolean(lastRejected?.canEnroll)) && (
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
                          {pack.autonomy_level} · {pack.title}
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
                            disabled={actPreFlightMutation.isPending}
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
                            disabled={actPreFlightMutation.isPending}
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
                      if (textDraft.trim()) sendUtteranceMutation.mutate(textDraft.trim())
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
