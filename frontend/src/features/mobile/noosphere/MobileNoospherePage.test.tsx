import { MantineProvider } from '@mantine/core'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react'
import { afterEach, describe, expect, it, vi } from 'vitest'
import { api, type ConciergeProgressCue } from '../../../api/client'
import { ChunkedTTSPlayer } from '../../../utils/ttsPlayer'
import { MobileNoospherePage } from './MobileNoospherePage'
import { acquireMicrophoneStream } from '../../../domain/iosBridge'

afterEach(() => {
  cleanup()
  vi.restoreAllMocks()
})

describe('MobileNoospherePage (Full-Screen Holographic Sphere PWA)', () => {
  it('renders pure full-screen holographic sphere, icon-only controls, and optional utility sheet', async () => {
    vi.spyOn(api, 'getConciergeMobileState').mockResolvedValue({
      ok: true,
      active_realm_id: 'realm_work',
      realms: [],
      state: {
        avatar_state: 'idle',
        bound_mode: true,
        steward_session_key: 'ssh::pm-1',
        settings: {
          skin: 'orb',
          voice_policy: 'remote_voice_only',
          tts_voice: 'male',
          tts_rate: 1.08,
          l1_auto_execute: true,
          l2_auto_draft: true,
          l3_always_confirm: true,
          route_remote_to_concierge: true,
          avatar_enabled: true,
          voiceprint_gate_enabled: true,
          bound_project_name: '识海',
        },
        active_jobs: [],
        recent_jobs: [],
        pending_decisions: [],
        briefings: [],
        counts: { active_jobs: 0, pending_decisions: 0, unread_briefings: 0 },
        meeting_silent: false,
        updated_at: '2026-12-07T14:00:00Z',
      },
      preflight_packs: [
        {
          id: 'pfp_1',
          realm_id: 'realm_work',
          source: 'oa_sentinel',
          autonomy_level: 'L3',
          status: 'pending',
          title: 'OA 外部接口放行',
          summary: '申请通过外部接口同步数据',
          triggered_redlines: ['核心数据严禁外发'],
          recommendation: '建议退回走内网专线',
          recommended_action: 'reject',
          created_at: '2026-12-07T13:55:00Z',
        },
      ],
      battle_briefs: [],
      due_decisions: [],
      top_loops: [
        {
          id: 'todo:1',
          realm_id: 'realm_work',
          category: 'owed_to_me',
          title: '双专线排期确认',
          counterparty: '王歆越',
          overdue_days: 3,
          status_label: '逾期 3 天',
          severity: 'high',
          source: 'personal_todo',
        },
      ],
      loop_counts: { owed_to_me: 1, my_commitments: 0, stalled_loops: 0, total: 1 },
      decision_stats: {
        total_decisions: 0,
        calibrated_count: 0,
        pending_due_count: 0,
        accurate_count: 0,
        partial_count: 0,
        regret_count: 0,
        accuracy_rate: 0,
        has_real_calibration: false,
        evolution: [],
      },
      generated_at: '2026-12-07T14:00:00Z',
    })

    const actSpy = vi.spyOn(api, 'actOnNoospherePreFlight').mockResolvedValue({
      ok: true,
      pack: {
        id: 'pfp_1',
        realm_id: 'realm_work',
        source: 'oa_sentinel',
        autonomy_level: 'L3',
        status: 'rejected',
        title: 'OA 外部接口放行',
        summary: '申请通过外部接口同步数据',
        recommendation: '建议退回走内网专线',
        recommended_action: 'reject',
        created_at: '2026-12-07T13:55:00Z',
      },
    })

    const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } })
    render(
      <QueryClientProvider client={qc}>
        <MantineProvider>
          <MobileNoospherePage />
        </MantineProvider>
      </QueryClientProvider>,
    )

    // Default screen is pure full-screen holographic sphere (zero text clutter)
    expect(screen.getByRole('button', { name: /识海语音球/ })).toBeInTheDocument()
    expect(screen.queryByText(/OA 外部接口放行/)).toBeNull()

    // Open optional slide-up utility sheet -> approve/reject L3 pack & view radar
    fireEvent.click(screen.getByRole('button', { name: '打开识海面板' }))
    expect(await screen.findByText(/需拍板 · OA 外部接口放行/)).toBeInTheDocument()
    fireEvent.click(screen.getByRole('button', { name: '退回' }))
    await waitFor(() => {
      expect(actSpy).toHaveBeenCalledWith('pfp_1', expect.objectContaining({ action: 'reject' }))
    })

    fireEvent.click(screen.getByRole('button', { name: /承诺追踪/ }))
    expect(await screen.findByText(/王歆越 · 双专线排期确认/)).toBeInTheDocument()
  })

  it('connects to /api/v1/audio/local-stream?mode=concierge, dispatches voice utterances, and exits on long-press', async () => {
    vi.spyOn(api, 'getConciergeMobileState').mockResolvedValue({
      ok: true,
      active_realm_id: 'realm_work',
      realms: [],
      state: {
        avatar_state: 'idle',
        bound_mode: true,
        settings: {
          skin: 'orb',
          voice_policy: 'muted',
          tts_voice: 'male',
          tts_rate: 1.08,
          l1_auto_execute: true,
          l2_auto_draft: true,
          l3_always_confirm: true,
          route_remote_to_concierge: true,
          avatar_enabled: true,
          voiceprint_gate_enabled: true,
        },
        active_jobs: [],
        recent_jobs: [],
        pending_decisions: [],
        briefings: [],
        counts: { active_jobs: 0, pending_decisions: 0, unread_briefings: 0 },
        meeting_silent: false,
        updated_at: '2026-12-08T00:00:00Z',
      },
      preflight_packs: [],
      battle_briefs: [],
      due_decisions: [],
      top_loops: [],
      loop_counts: { owed_to_me: 0, my_commitments: 0, stalled_loops: 0, total: 0 },
      decision_stats: {
        total_decisions: 0,
        calibrated_count: 0,
        pending_due_count: 0,
        accurate_count: 0,
        partial_count: 0,
        regret_count: 0,
        accuracy_rate: 0,
        has_real_calibration: false,
        evolution: [],
      },
      generated_at: '2026-12-08T00:00:00Z',
    })

    const sendSpy = vi.spyOn(api, 'sendConciergeUtterance').mockResolvedValue({
      ok: true,
      spoken_reply: '收到',
      should_speak: false,
      state: {
        avatar_state: 'idle',
        bound_mode: true,
        settings: {
          skin: 'orb',
          voice_policy: 'muted',
          tts_voice: 'male',
          tts_rate: 1.08,
          l1_auto_execute: true,
          l2_auto_draft: true,
          l3_always_confirm: true,
          route_remote_to_concierge: true,
          avatar_enabled: true,
        },
        active_jobs: [],
        recent_jobs: [],
        pending_decisions: [],
        briefings: [],
        counts: { active_jobs: 0, pending_decisions: 0, unread_briefings: 0 },
        meeting_silent: false,
        updated_at: '2026-12-08T00:00:00Z',
      },
    })

    // Mock getUserMedia, AudioContext, and WebSocket
    const origMediaDevices = navigator.mediaDevices
    const origAudioCtx = window.AudioContext
    const origWS = window.WebSocket
    const createdSockets: Array<{ url: string; readyState: number; onopen?: () => void; onmessage?: (ev: { data: string }) => void; onclose?: () => void; send: ReturnType<typeof vi.fn>; close: ReturnType<typeof vi.fn> }> = []

    Object.defineProperty(navigator, 'mediaDevices', {
      configurable: true,
      value: {
        getUserMedia: vi.fn().mockResolvedValue({
          getTracks: () => [{ stop: vi.fn() }],
        }),
      },
    })
    class MockAudioContext {
      sampleRate = 16000
      state = 'running'
      destination = {}
      resume = vi.fn().mockResolvedValue(undefined)
      close = vi.fn().mockResolvedValue(undefined)
      createMediaStreamSource = () => ({ connect: vi.fn() })
      createScriptProcessor = () => ({ connect: vi.fn(), disconnect: vi.fn(), onaudioprocess: null })
      createGain = () => ({ gain: { value: 1 }, connect: vi.fn(), disconnect: vi.fn() })
    }
    class MockWebSocket {
      static OPEN = 1
      static CONNECTING = 0
      url: string
      binaryType = ''
      readyState = 1
      onopen?: () => void
      onmessage?: (ev: { data: string }) => void
      onclose?: () => void
      onerror?: () => void
      send = vi.fn()
      close = vi.fn()
      constructor(url: string) {
        this.url = url
        createdSockets.push(this)
        queueMicrotask(() => {
          this.onopen?.()
          this.onmessage?.({ data: JSON.stringify({ type: 'ready', sample_rate: 16000, mic_available: true }) })
        })
      }
    }
    ;(window as unknown as { AudioContext: unknown }).AudioContext = MockAudioContext
    ;(window as unknown as { WebSocket: unknown }).WebSocket = MockWebSocket
    const origFetch = globalThis.fetch
    vi.stubGlobal('fetch', vi.fn().mockResolvedValue({ ok: true, json: async () => ({ ticket: 'tk_test' }) }))

    const onExit = vi.fn()
    try {
      const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } })
      render(
        <QueryClientProvider client={qc}>
          <MantineProvider>
            <MobileNoospherePage onExit={onExit} />
          </MantineProvider>
        </QueryClientProvider>,
      )

      await waitFor(() => {
        expect(createdSockets.length).toBe(1)
      })
      expect(createdSockets[0].url).toContain('/api/v1/audio/local-stream?')
      expect(createdSockets[0].url).toContain('mode=concierge')
      expect(createdSockets[0].url).toContain('capture=browser')

      // Mic stays live after ready frame (never flips back to muted)
      await waitFor(() => {
        expect(screen.getByRole('button', { name: '暂停麦克风收音' })).toBeInTheDocument()
      })

      // Server utterance dispatches command to concierge with automatic Decision Model realm routing
      createdSockets[0].onmessage?.({
        data: JSON.stringify({ type: 'utterance', text: '帮我看看今天的待办', owner_verified: true }),
      })
      await waitFor(() => {
        expect(sendSpy).toHaveBeenCalledWith(
          expect.objectContaining({
            text: '帮我看看今天的待办',
            source: 'mobile_pwa',
            auto_route_realm: true,
            voice_mode: true,
          }),
        )
      })

      // Toggle voiceprint shield sends live set_gate without dropping WS
      vi.spyOn(api, 'updateConciergeSettings').mockResolvedValue({
        ok: true,
        settings: {} as never,
        state: {} as never,
      })
      fireEvent.click(screen.getByRole('button', { name: /本人声纹过滤已开启/ }))
      expect(createdSockets[0].send).toHaveBeenCalledWith(
        JSON.stringify({ type: 'set_gate', enabled: false }),
      )

      // Long-press on the voice sphere triggers onExit
      const sphereBtn = screen.getByRole('button', { name: /识海语音球/ })
      const nowSpy = vi.spyOn(performance, 'now')
      let fakeTime = 1000
      nowSpy.mockImplementation(() => fakeTime)
      const rafCallbacks: FrameRequestCallback[] = []
      vi.spyOn(window, 'requestAnimationFrame').mockImplementation((cb) => {
        rafCallbacks.push(cb)
        return rafCallbacks.length
      })
      fireEvent.pointerDown(sphereBtn, { button: 0, pointerId: 1, clientX: 200, clientY: 300, pointerType: 'touch' })
      fakeTime = 1700
      const cb = rafCallbacks.shift()
      cb?.(1700)
      await waitFor(() => {
        expect(onExit).toHaveBeenCalledTimes(1)
      })
    } finally {
      Object.defineProperty(navigator, 'mediaDevices', { configurable: true, value: origMediaDevices })
      ;(window as unknown as { AudioContext: unknown }).AudioContext = origAudioCtx
      ;(window as unknown as { WebSocket: unknown }).WebSocket = origWS
      vi.stubGlobal('fetch', origFetch)
    }
  })

  it('speaks async Steward replies arriving via state refresh without summoning Desktop Avatar', async () => {
    const mobileListeningSpy = vi.spyOn(api, 'setConciergeMobileListening')
    const ttsSpy = vi.spyOn(api, 'synthesizeTTS').mockResolvedValue({
      blob: new Blob([new Uint8Array([1, 2, 3])], { type: 'audio/mpeg' }),
      contentType: 'audio/mpeg',
      engine: 'backend',
      elapsedMs: 12,
    })

    const baseState = {
      ok: true,
      active_realm_id: 'realm_life',
      realms: [],
      preflight_packs: [],
      battle_briefs: [],
      due_decisions: [],
      top_loops: [],
      loop_counts: { owed_to_me: 0, my_commitments: 0, stalled_loops: 0, total: 0 },
      decision_stats: {
        total_decisions: 0,
        calibrated_count: 0,
        pending_due_count: 0,
        accurate_count: 0,
        partial_count: 0,
        regret_count: 0,
        accuracy_rate: 0,
        has_real_calibration: false,
        evolution: [],
      },
      generated_at: '2026-12-08T10:15:00Z',
    }
    const baseConcierge = {
      avatar_state: 'idle',
      bound_mode: true,
      steward_busy: false,
      settings: {
        skin: 'orb',
        voice_policy: 'remote_voice_only',
        tts_voice: 'male',
        tts_rate: 1.05,
        l1_auto_execute: true,
        l2_auto_draft: true,
        l3_always_confirm: true,
        route_remote_to_concierge: true,
        avatar_enabled: true,
        voiceprint_gate_enabled: true,
      },
      active_jobs: [],
      recent_jobs: [],
      pending_decisions: [],
      briefings: [],
      counts: { active_jobs: 0, pending_decisions: 0, unread_briefings: 0 },
      meeting_silent: false,
      updated_at: '2026-12-08T10:15:00Z',
    }

    let stateCall = 0
    vi.spyOn(api, 'getConciergeMobileState').mockImplementation(async () => {
      stateCall += 1
      if (stateCall === 1) {
        return {
          ...baseState,
          state: {
            ...baseConcierge,
            last_reply: {
              id: 'rep_old',
              text: '旧的历史回复不应重复播报',
              should_speak: false,
              mobile_should_speak: true,
              source: 'mobile_pwa',
              actions_count: 1,
              created_at: '2026-12-08T09:00:00Z',
            },
          },
        }
      }
      return {
        ...baseState,
        state: {
          ...baseConcierge,
          last_reply: {
            id: 'rep_async_new',
            text: '直接拍板推荐：番茄肥牛配热米饭。',
            should_speak: false,
            mobile_should_speak: true,
            source: 'mobile_pwa',
            actions_count: 1,
            created_at: '2026-12-08T10:16:00Z',
          },
        },
      }
    })

    // Mock Audio.play so ChunkedTTSPlayer completes cleanly in jsdom
    const origAudio = window.Audio
    class MockAudio {
      onended: (() => void) | null = null
      onerror: (() => void) | null = null
      setAttribute() {}
      pause() {}
      play() {
        queueMicrotask(() => this.onended?.())
        return Promise.resolve()
      }
    }
    ;(window as unknown as { Audio: unknown }).Audio = MockAudio

    try {
      const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } })
      render(
        <QueryClientProvider client={qc}>
          <MantineProvider>
            <MobileNoospherePage />
          </MantineProvider>
        </QueryClientProvider>,
      )

      // Initial hydration must complete and NOT replay old reply
      await waitFor(() => {
        const cached = qc.getQueryData<{ state?: { last_reply?: { id?: string } } }>([
          'astrorder',
          'concierge',
          'mobile-state',
          'realm_work',
        ])
        expect(cached?.state?.last_reply?.id).toBe('rep_old')
      })
      expect(ttsSpy).not.toHaveBeenCalled()

      // Simulate SSE invalidation delivering the completed async Steward reply
      await qc.invalidateQueries({ queryKey: ['astrorder', 'concierge'] })

      await waitFor(() => {
        expect(ttsSpy).toHaveBeenCalledWith(
          expect.objectContaining({ text: '直接拍板推荐：番茄肥牛配热米饭。' }),
          expect.anything(),
        )
      })
      // Mobile voice must never summon Desktop Avatar via /mobile/listening
      expect(mobileListeningSpy).not.toHaveBeenCalled()
    } finally {
      ;(window as unknown as { Audio: unknown }).Audio = origAudio
    }
  })

  it('speaks concierge progress cues with priority=progress, deduplicates IDs, updates sr-only status, and hands off smoothly to final reply', async () => {
    const speakSpy = vi.spyOn(ChunkedTTSPlayer.prototype, 'speak').mockImplementation(async (_text, opts) => {
      opts?.onStart?.({ engine: 'local', elapsedMs: 10, totalChunks: 1 })
      return undefined
    })
    const stopSpy = vi.spyOn(ChunkedTTSPlayer.prototype, 'stop').mockImplementation(() => {})

    const makeMobileResp = (overrides?: Partial<Awaited<ReturnType<typeof api.getConciergeMobileState>>['state']>) => ({
      ok: true,
      active_realm_id: 'realm_work',
      realms: [],
      preflight_packs: [],
      battle_briefs: [],
      due_decisions: [],
      top_loops: [],
      loop_counts: { owed_to_me: 0, my_commitments: 0, stalled_loops: 0, total: 0 },
      decision_stats: {
        total_decisions: 0,
        calibrated_count: 0,
        pending_due_count: 0,
        accurate_count: 0,
        partial_count: 0,
        regret_count: 0,
        accuracy_rate: 0,
        has_real_calibration: false,
        evolution: [],
      },
      generated_at: new Date().toISOString(),
      state: {
        avatar_state: 'working',
        bound_mode: true,
        steward_busy: true,
        last_reply: {
          id: 'rep_prev',
          text: '历史回复',
          should_speak: false,
          mobile_should_speak: true,
          source: 'mobile_pwa',
          actions_count: 0,
          created_at: '2026-12-08T09:00:00Z',
        },
        settings: {
          skin: 'orb',
          voice_policy: 'remote_voice_only',
          tts_voice: 'male',
          tts_rate: 1.05,
          l1_auto_execute: true,
          l2_auto_draft: true,
          l3_always_confirm: true,
          route_remote_to_concierge: true,
          avatar_enabled: true,
          voiceprint_gate_enabled: true,
        },
        active_jobs: [],
        recent_jobs: [],
        pending_decisions: [],
        briefings: [],
        counts: { active_jobs: 0, pending_decisions: 0, unread_briefings: 0 },
        meeting_silent: false,
        updated_at: new Date().toISOString(),
        ...overrides,
      },
    })

    let stateCall = 0
    vi.spyOn(api, 'getConciergeMobileState').mockImplementation(async () => {
      stateCall += 1
      if (stateCall === 1) return makeMobileResp({ steward_busy: true })
      return makeMobileResp({
        avatar_state: 'idle',
        steward_busy: false,
        progress_cue: null,
        last_reply: {
          id: 'rep_final_1',
          text: '今天上午十点有架构评审会。',
          should_speak: false,
          mobile_should_speak: true,
          source: 'mobile_pwa',
          actions_count: 1,
          created_at: new Date().toISOString(),
        },
      })
    })

    const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } })
    render(
      <QueryClientProvider client={qc}>
        <MantineProvider>
          <MobileNoospherePage />
        </MantineProvider>
      </QueryClientProvider>,
    )

    await waitFor(() => {
      const cached = qc.getQueryData<{ state?: { steward_busy?: boolean } }>([
        'astrorder',
        'concierge',
        'mobile-state',
        'realm_work',
      ])
      expect(cached?.state?.steward_busy).toBe(true)
    })

    const nowIso = new Date().toISOString()
    const cue: ConciergeProgressCue = {
      id: 'prog_1',
      turn_id: 'turn_1',
      seq: 1,
      stage: 'tool_search',
      text: '正在帮你查今天的日历和待办。',
      should_speak: false,
      mobile_should_speak: true,
      source: 'mobile_pwa',
      created_at: nowIso,
    }

    // First progress event speaks with priority: 'progress' and updates sr-only aria-live region
    window.dispatchEvent(new CustomEvent('astrorder:concierge-progress', { detail: cue }))
    await waitFor(() => {
      expect(speakSpy).toHaveBeenCalledWith(
        '正在帮你查今天的日历和待办。',
        expect.objectContaining({ priority: 'progress' }),
      )
    })
    const liveStatus = screen.getByRole('status')
    expect(liveStatus).toHaveClass('sr-only')
    expect(liveStatus).toHaveAttribute('aria-live', 'polite')
    expect(liveStatus).toHaveTextContent('正在帮你查今天的日历和待办。')

    // Duplicate progress cue ID must be ignored
    window.dispatchEvent(new CustomEvent('astrorder:concierge-progress', { detail: cue }))
    expect(speakSpy).toHaveBeenCalledTimes(1)

    // Stale progress cue (>12s old) must be ignored
    const staleCue: ConciergeProgressCue = {
      ...cue,
      id: 'prog_stale',
      text: '过期的播报不应触发。',
      created_at: new Date(Date.now() - 20_000).toISOString(),
    }
    window.dispatchEvent(new CustomEvent('astrorder:concierge-progress', { detail: staleCue }))
    expect(speakSpy).toHaveBeenCalledTimes(1)

    // Final reply arrives -> hands off with priority: 'final' WITHOUT calling stop() beforehand
    stopSpy.mockClear()
    await qc.invalidateQueries({ queryKey: ['astrorder', 'concierge'] })

    await waitFor(() => {
      expect(speakSpy).toHaveBeenCalledWith(
        '今天上午十点有架构评审会。',
        expect.objectContaining({ priority: 'final' }),
      )
    })
    expect(stopSpy).not.toHaveBeenCalled()
    expect(screen.getByRole('status')).toHaveTextContent('')
  })

  it('suppresses progress TTS when muted, meeting_silent, or idle, and supports state.progress_cue fallback', async () => {
    const speakSpy = vi.spyOn(ChunkedTTSPlayer.prototype, 'speak').mockResolvedValue(undefined)

    const buildResp = (opts: {
      voice_policy?: string
      meeting_silent?: boolean
      steward_busy?: boolean
      progress_cue?: ConciergeProgressCue | null
    }) => ({
      ok: true,
      active_realm_id: 'realm_work',
      realms: [],
      preflight_packs: [],
      battle_briefs: [],
      due_decisions: [],
      top_loops: [],
      loop_counts: { owed_to_me: 0, my_commitments: 0, stalled_loops: 0, total: 0 },
      decision_stats: {
        total_decisions: 0,
        calibrated_count: 0,
        pending_due_count: 0,
        accurate_count: 0,
        partial_count: 0,
        regret_count: 0,
        accuracy_rate: 0,
        has_real_calibration: false,
        evolution: [],
      },
      generated_at: new Date().toISOString(),
      state: {
        avatar_state: opts.steward_busy ? 'working' : 'idle',
        bound_mode: true,
        steward_busy: Boolean(opts.steward_busy),
        progress_cue: opts.progress_cue ?? null,
        settings: {
          skin: 'orb',
          voice_policy: opts.voice_policy ?? 'remote_voice_only',
          tts_voice: 'male',
          tts_rate: 1.05,
          l1_auto_execute: true,
          l2_auto_draft: true,
          l3_always_confirm: true,
          route_remote_to_concierge: true,
          avatar_enabled: true,
          voiceprint_gate_enabled: true,
        },
        active_jobs: [],
        recent_jobs: [],
        pending_decisions: [],
        briefings: [],
        counts: { active_jobs: 0, pending_decisions: 0, unread_briefings: 0 },
        meeting_silent: Boolean(opts.meeting_silent),
        updated_at: new Date().toISOString(),
      },
    })

    // 1. Muted or meeting_silent must NOT speak progress cues
    const stateSpy = vi.spyOn(api, 'getConciergeMobileState').mockResolvedValue(
      buildResp({ voice_policy: 'muted', steward_busy: true }),
    )
    const qc1 = new QueryClient({ defaultOptions: { queries: { retry: false } } })
    render(
      <QueryClientProvider client={qc1}>
        <MantineProvider>
          <MobileNoospherePage />
        </MantineProvider>
      </QueryClientProvider>,
    )
    await waitFor(() => {
      const cached = qc1.getQueryData<{ state?: { steward_busy?: boolean } }>([
        'astrorder',
        'concierge',
        'mobile-state',
        'realm_work',
      ])
      expect(cached?.state?.steward_busy).toBe(true)
    })

    window.dispatchEvent(
      new CustomEvent('astrorder:concierge-progress', {
        detail: {
          id: 'prog_muted',
          seq: 1,
          stage: 'working',
          text: '静音时不播报。',
          should_speak: true,
          mobile_should_speak: true,
          source: 'mobile_pwa',
          created_at: new Date().toISOString(),
        },
      }),
    )
    expect(speakSpy).not.toHaveBeenCalled()

    // Switch to meeting_silent = true (unmuted) -> still suppressed
    stateSpy.mockResolvedValue(buildResp({ voice_policy: 'remote_voice_only', meeting_silent: true, steward_busy: true }))
    await qc1.invalidateQueries({ queryKey: ['astrorder', 'concierge'] })
    await waitFor(() => {
      const cached = qc1.getQueryData<{ state?: { meeting_silent?: boolean } }>([
        'astrorder',
        'concierge',
        'mobile-state',
        'realm_work',
      ])
      expect(cached?.state?.meeting_silent).toBe(true)
    })
    window.dispatchEvent(
      new CustomEvent('astrorder:concierge-progress', {
        detail: {
          id: 'prog_meeting',
          seq: 2,
          stage: 'working',
          text: '会议静音时不播报。',
          should_speak: true,
          mobile_should_speak: true,
          source: 'mobile_pwa',
          created_at: new Date().toISOString(),
        },
      }),
    )
    expect(speakSpy).not.toHaveBeenCalled()

    // 2. Fallback via state.progress_cue speaks when busy and unmuted, then deduplicates against WS
    const fallbackCue: ConciergeProgressCue = {
      id: 'prog_fallback',
      seq: 3,
      stage: 'working',
      text: '正在汇总分析结果。',
      should_speak: false,
      mobile_should_speak: true,
      source: 'mobile_pwa',
      created_at: new Date().toISOString(),
    }
    stateSpy.mockResolvedValue(
      buildResp({
        voice_policy: 'remote_voice_only',
        meeting_silent: false,
        steward_busy: true,
        progress_cue: fallbackCue,
      }),
    )
    await qc1.invalidateQueries({ queryKey: ['astrorder', 'concierge'] })
    await waitFor(() => {
      expect(speakSpy).toHaveBeenCalledWith(
        '正在汇总分析结果。',
        expect.objectContaining({ priority: 'progress' }),
      )
    })
    window.dispatchEvent(new CustomEvent('astrorder:concierge-progress', { detail: fallbackCue }))
    expect(speakSpy).toHaveBeenCalledTimes(1)
  })

  it('switches to Gemini Live Duplex mode over /ws/v1/live/duplex, toggles PC screen vision, and handles desktop tools & proactive updates', async () => {
    vi.spyOn(api, 'getLiveDuplexStatus').mockResolvedValue({
      ok: true,
      ready: true,
      key_source: 'concierge_key',
      provider_id: '',
      model: 'gemini-live-duplex-1',
      voice: 'Fola',
      thinking_level: 'medium',
      screen_vision: false,
      google_search: true,
      available_models: ['gemini-live-duplex-1'],
      available_voices: ['Fola'],
    })
    const updateSettingsSpy = vi.spyOn(api, 'updateConciergeSettings').mockResolvedValue({} as never)

    const sockets: Array<{
      url: string
      sent: string[]
      readyState: number
      onopen: (() => void) | null
      onmessage: ((ev: { data: unknown }) => void) | null
      onclose: (() => void) | null
      onerror: (() => void) | null
      send: (d: unknown) => void
      close: () => void
    }> = []

    class FakeWS {
      static OPEN = 1
      static CONNECTING = 0
      url: string
      binaryType = 'arraybuffer'
      readyState = 1
      sent: string[] = []
      onopen: (() => void) | null = null
      onmessage: ((ev: { data: unknown }) => void) | null = null
      onclose: (() => void) | null = null
      onerror: (() => void) | null = null
      constructor(url: string) {
        this.url = url
        sockets.push(this)
        setTimeout(() => this.onopen?.(), 0)
      }
      send(data: unknown) {
        if (typeof data === 'string') this.sent.push(data)
      }
      close() {
        this.readyState = 3
        this.onclose?.()
      }
    }

    vi.stubGlobal('WebSocket', FakeWS)
    let audioCtxCount = 0
    vi.stubGlobal(
      'AudioContext',
      class {
        sampleRate = 48000
        state = 'running'
        currentTime = 0
        destination = {}
        constructor() {
          audioCtxCount += 1
        }
        resume = vi.fn().mockResolvedValue(undefined)
        close = vi.fn().mockResolvedValue(undefined)
        createMediaStreamSource = () => ({ connect: vi.fn() })
        createScriptProcessor = () => ({ connect: vi.fn(), disconnect: vi.fn(), onaudioprocess: null })
        createGain = () => ({ gain: { value: 0 }, connect: vi.fn(), disconnect: vi.fn() })
        createBuffer = () => ({ duration: 0.1, getChannelData: () => new Float32Array(16) })
        createBufferSource = () => ({ buffer: null, connect: vi.fn(), disconnect: vi.fn(), start: vi.fn(), stop: vi.fn(), onended: null })
      },
    )
    vi.stubGlobal(
      'navigator',
      Object.create(navigator, {
        mediaDevices: {
          value: {
            getUserMedia: vi.fn().mockResolvedValue({
              getTracks: () => [{ stop: vi.fn() }],
            }),
          },
        },
      }),
    )

    const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } })
    render(
      <QueryClientProvider client={qc}>
        <MantineProvider>
          <MobileNoospherePage />
        </MantineProvider>
      </QueryClientProvider>,
    )

    const duplexBtn = await screen.findByRole('button', { name: '双全工' })
    expect(duplexBtn).toHaveAttribute('aria-pressed', 'false')
    fireEvent.click(duplexBtn)

    await waitFor(() => {
      expect(sockets.some((s) => s.url.includes('/ws/v1/live/duplex'))).toBe(true)
    })
    expect(updateSettingsSpy).toHaveBeenCalledWith({ live_duplex_enabled: true })

    const duplexSocket = sockets.find((s) => s.url.includes('/ws/v1/live/duplex'))!
    duplexSocket.onmessage?.({
      data: JSON.stringify({ type: 'ready', voice: 'Fola', screen_vision: false }),
    })

    const visionBtn = await screen.findByRole('button', { name: '电脑看屏' })
    expect(visionBtn).toHaveAttribute('aria-pressed', 'false')
    fireEvent.click(visionBtn)
    expect(duplexSocket.sent).toContain(JSON.stringify({ type: 'set_screen_vision', enabled: true }))

    duplexSocket.onmessage?.({
      data: new Int16Array([1000, -1000, 500, -500]).buffer,
    })
    // Must reuse the single shared AudioContext for both capture and 24kHz playback on iOS.
    expect(audioCtxCount).toBe(1)

    duplexSocket.onmessage?.({
      data: JSON.stringify({ type: 'tool_start', call_id: 'c1', name: 'desktop_act' }),
    })
    expect(await screen.findByText('正在安全操控电脑…')).toBeInTheDocument()

    duplexSocket.onmessage?.({
      data: JSON.stringify({
        type: 'proactive_update',
        id: 'upd_1',
        kind: 'job_completed',
        title: '后台回归任务',
        summary: '全部测试通过',
        spoken_text: '后台回归任务已完成，全部测试通过。',
        injected_to_model: true,
      }),
    })
    expect(await screen.findByText(/后台回归任务：全部测试通过/)).toBeInTheDocument()
  })

  it('pre-activates iOS AVAudioSession and retries once on AudioSession category capture error', async () => {
    const setAudioKeepAlive = vi.fn()
    ;(window as unknown as { astrorderIOS?: unknown }).astrorderIOS = {
      version: '1.0',
      isNativeShell: true,
      setAudioKeepAlive,
    }
    const fakeStream = { getTracks: () => [{ stop: vi.fn() }] } as unknown as MediaStream
    const getUserMedia = vi
      .fn()
      .mockRejectedValueOnce(new Error('AudioSession category is not compatible with audio capture.'))
      .mockResolvedValueOnce(fakeStream)

    vi.stubGlobal(
      'navigator',
      Object.create(navigator, {
        mediaDevices: {
          value: { getUserMedia },
        },
      }),
    )

    try {
      const stream = await acquireMicrophoneStream({ audio: true }, { title: '星序 · 双全工语音' })
      expect(stream).toBe(fakeStream)
      // Must clear stale Now Playing silentPlayer first (false), activate plain .playAndRecord
      // without title (true), and on AudioSession capture error release host session (false) to retry.
      expect(setAudioKeepAlive.mock.calls).toEqual([[false], [true], [false]])
      expect(getUserMedia).toHaveBeenCalledTimes(2)
    } finally {
      delete (window as unknown as { astrorderIOS?: unknown }).astrorderIOS
    }
  })

  it('renders self-collapse 收起化身 button in ?embed=1&fullscreen=1 mode and signals host bridge / Escape', async () => {
    const prevHref = window.location.href
    window.history.replaceState({}, '', '/noosphere/voice?embed=1&fullscreen=1&theme=dark')
    const closeSpy = vi.fn()
    ;(window as unknown as { __astrorderCloseAvatar?: () => void }).__astrorderCloseAvatar = closeSpy

    vi.spyOn(api, 'getConciergeMobileState').mockResolvedValue({
      ok: true,
      active_realm_id: 'realm_work',
      realms: [],
      preflight_packs: [],
      battle_briefs: [],
      due_decisions: [],
      top_loops: [],
      loop_counts: { owed_to_me: 0, my_commitments: 0, stalled_loops: 0, total: 0 },
      decision_stats: {
        total_decisions: 0,
        calibrated_count: 0,
        pending_due_count: 0,
        accurate_count: 0,
        partial_count: 0,
        regret_count: 0,
        accuracy_rate: 0,
        has_real_calibration: false,
        evolution: [],
      },
      generated_at: new Date().toISOString(),
      state: {
        avatar_state: 'idle',
        bound_mode: true,
        steward_busy: false,
        last_reply: undefined,
        settings: {
          skin: 'orb',
          voice_policy: 'muted',
          tts_voice: 'male',
          tts_rate: 1.0,
          l1_auto_execute: true,
          l2_auto_draft: true,
          l3_always_confirm: true,
          route_remote_to_concierge: true,
          avatar_enabled: true,
          voiceprint_gate_enabled: false,
        },
        active_jobs: [],
        recent_jobs: [],
        pending_decisions: [],
        briefings: [],
        counts: { active_jobs: 0, pending_decisions: 0, unread_briefings: 0 },
        meeting_silent: false,
        updated_at: new Date().toISOString(),
      },
    })

    const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } })
    try {
      render(
        <QueryClientProvider client={qc}>
          <MantineProvider>
            <MobileNoospherePage />
          </MantineProvider>
        </QueryClientProvider>,
      )

      const collapseBtn = await screen.findByTestId('mnoo-collapse-avatar-btn')
      expect(collapseBtn).toHaveTextContent('收起化身')
      expect(collapseBtn).toHaveAttribute('aria-label', '收起化身')

      fireEvent.click(collapseBtn)
      expect(closeSpy).toHaveBeenCalledTimes(1)

      fireEvent.keyDown(window, { key: 'Escape' })
      expect(closeSpy).toHaveBeenCalledTimes(2)
    } finally {
      delete (window as unknown as { __astrorderCloseAvatar?: () => void }).__astrorderCloseAvatar
      window.history.replaceState({}, '', prevHref)
    }
  })
})
