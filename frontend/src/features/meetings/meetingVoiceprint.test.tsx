import { MantineProvider } from '@mantine/core'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { act, cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react'
import { MemoryRouter } from 'react-router-dom'
import { afterEach, describe, expect, it, vi } from 'vitest'
import { api } from '../../api/client'
import { useMeetingSessionStore } from './meetingSessionStore'
import { MeetingsPage } from './MeetingsPage'

class FakeDiarizedWS {
  static OPEN = 1
  static CONNECTING = 0
  static CLOSED = 3
  static instances: FakeDiarizedWS[] = []

  url: string
  binaryType = 'arraybuffer'
  readyState = FakeDiarizedWS.OPEN
  sent: Array<string | ArrayBuffer> = []
  onmessage: ((ev: { data: string }) => void) | null = null
  onerror: (() => void) | null = null
  onclose: (() => void) | null = null

  constructor(url: string) {
    this.url = url
    FakeDiarizedWS.instances.push(this)
    queueMicrotask(() => {
      this.onmessage?.({
        data: JSON.stringify({
          type: 'ready',
          session_id: 'dsess_live_1',
          capture_mode: 'system',
          vad_engine: 'silero',
          voiceprint_ready: true,
        }),
      })
    })
  }

  send(data: string | ArrayBuffer) {
    this.sent.push(data)
  }

  close() {
    this.readyState = FakeDiarizedWS.CLOSED
  }

  emit(payload: Record<string, unknown>) {
    this.onmessage?.({ data: JSON.stringify(payload) })
  }
}

function renderMeetings() {
  const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } })
  return render(
    <QueryClientProvider client={qc}>
      <MantineProvider>
        <MemoryRouter>
          <MeetingsPage />
        </MemoryRouter>
      </MantineProvider>
    </QueryClientProvider>,
  )
}

describe('Meetings voiceprint diarization, dual-track capture, batch rename & profiles', () => {
  afterEach(() => {
    useMeetingSessionStore.getState()._resetForTests()
    FakeDiarizedWS.instances = []
    localStorage.clear()
    cleanup()
    vi.restoreAllMocks()
    vi.unstubAllGlobals()
  })

  it('records in native system/dual mode without browser microphone, refines speakers, and supports batch rename + voiceprint enrollment', async () => {
    vi.stubGlobal('WebSocket', FakeDiarizedWS)
    const getUserMediaSpy = vi.fn()
    Object.defineProperty(navigator, 'mediaDevices', {
      configurable: true,
      value: {
        getUserMedia: getUserMediaSpy,
        enumerateDevices: vi.fn().mockResolvedValue([]),
      },
    })

    vi.spyOn(api, 'listMeetings').mockResolvedValue({ items: [] })
    vi.spyOn(api, 'getMeetingSettings').mockResolvedValue({
      model_source: 'global',
      base_url: 'https://api.deepseek.com/v1',
      api_key_set: true,
      model: 'deepseek-chat',
      auto_summarize: false,
      auto_summarize_interval_sec: 30,
      summary_style: 'concise',
      effective_model: 'deepseek-chat',
      effective_configured: true,
      global_model: 'deepseek-chat',
      global_configured: true,
    })
    vi.spyOn(api, 'getLocalVoicePlugin').mockResolvedValue({
      id: 'r2t2-local-voice',
      name: 'R2T2',
      enabled: true,
      state: 'running',
      available: true,
      progress: null,
      error: null,
      pid: 123,
      device: 'Vulkan0',
      model: 'Confucius4-R2T2-Q8_0.gguf',
    })
    vi.spyOn(api, 'getVoiceprintPlugin').mockResolvedValue({
      id: 'sherpa-voiceprint',
      name: '本地声纹与神经 VAD',
      enabled: true,
      state: 'ready',
      available: true,
      progress: null,
      error: null,
      vad_model: 'silero_vad.onnx',
      model: '3dspeaker_speech_campplus_sv_zh-cn_16k-common.onnx',
      profile_count: 1,
      system_audio_supported: true,
    })
    vi.spyOn(api, 'listSpeakerProfiles').mockResolvedValue({
      items: [
        {
          id: 'vp_existing',
          name: '张总',
          sample_count: 3,
          dim: 192,
          created_at: '2026-12-07T00:00:00Z',
          updated_at: '2026-12-07T00:00:00Z',
        },
      ],
    })
    vi.spyOn(api, 'saveMeeting').mockImplementation(async (rec) => ({
      ...rec,
      id: rec.id || 'mtg_vp_1',
      meeting_date: rec.meeting_date || '2026-12-07',
      minutes_markdown: rec.minutes_markdown || '',
      action_items: rec.action_items || [],
    }))
    vi.spyOn(api, 'summarizeMeeting').mockResolvedValue({
      ok: true,
      mode: 'llm',
      llm_configured: true,
      title: '双轨会议',
      summary: '摘要',
      topics: [],
      decisions: [],
      risks: [],
      action_items: [],
      minutes_markdown: '# 双轨会议',
      assembled_prompt: '',
    })
    const enrollSpy = vi.spyOn(api, 'enrollSpeakerProfileFromSession').mockResolvedValue({
      id: 'vp_li',
      name: '李经理',
      sample_count: 2,
      dim: 192,
      created_at: '2026-12-07T00:00:00Z',
      updated_at: '2026-12-07T00:00:00Z',
    })

    renderMeetings()

    // Wait for system_audio_supported -> captureMode selector appears & defaults to dual
    const modeSelect = await screen.findByLabelText('选择采音模式')
    expect((modeSelect as HTMLSelectElement).value).toBe('dual')

    // Start recording -> MUST NOT call browser getUserMedia!
    fireEvent.click(screen.getByLabelText('开始实时录制'))
    await waitFor(() => expect(FakeDiarizedWS.instances.length).toBe(1))
    expect(getUserMediaSpy).not.toHaveBeenCalled()
    expect(FakeDiarizedWS.instances[0].url).toContain('diarize=1')
    expect(FakeDiarizedWS.instances[0].url).toContain('mode=dual')

    const ws = FakeDiarizedWS.instances[0]
    await act(async () => {
      ws.emit({ type: 'level', rms: 0.25 })
      ws.emit({
        type: 'segment',
        segment_id: 'seg_1',
        seconds: 2,
        speaker: '说话人 1',
        cluster_id: 'spk_1',
        track: 'system',
        session_id: 'dsess_live_1',
        text: '我们先看本周上线排期',
      })
      ws.emit({
        type: 'segment',
        segment_id: 'seg_2',
        seconds: 8,
        speaker: '说话人 2',
        cluster_id: 'spk_2',
        track: 'system',
        session_id: 'dsess_live_1',
        text: '测试环境已经准备好了',
      })
      ws.emit({
        type: 'segment',
        segment_id: 'seg_3',
        seconds: 15,
        speaker: '说话人 1',
        cluster_id: 'spk_1',
        track: 'system',
        session_id: 'dsess_live_1',
        text: '那今晚八点准时发版',
      })
    })

    // Global refinement arrives before done
    await act(async () => {
      ws.emit({
        type: 'speakers_refined',
        session_id: 'dsess_live_1',
        assignments: [
          { segment_id: 'seg_1', cluster_id: 'spk_1', speaker: '说话人 1' },
          { segment_id: 'seg_2', cluster_id: 'profile:vp_existing', speaker: '张总', profile_id: 'vp_existing' },
          { segment_id: 'seg_3', cluster_id: 'spk_1', speaker: '说话人 1' },
        ],
      })
    })

    expect(await screen.findByText('张总')).toBeTruthy()
    const spk1Buttons = screen.getAllByText('说话人 1')
    expect(spk1Buttons.length).toBe(2)

    // Click first "说话人 1" badge -> batch rename to "李经理" + check "记住声纹"
    fireEvent.click(spk1Buttons[0])
    const input = screen.getByLabelText('编辑发言人')
    fireEvent.change(input, { target: { value: '李经理' } })
    fireEvent.click(screen.getByLabelText('记住声纹'))
    fireEvent.click(screen.getByRole('button', { name: '确定' }))

    await waitFor(() => {
      expect(enrollSpy).toHaveBeenCalledWith({
        name: '李经理',
        session_id: 'dsess_live_1',
        cluster_id: 'spk_1',
        segment_id: 'seg_1',
      })
    })

    // Both segments in spk_1 were batch-renamed to "李经理"
    await waitFor(() => {
      expect(screen.getAllByText('李经理').length).toBe(2)
    })

    // Live rename_cluster control message was pushed to the active WS
    const renameFrames = ws.sent
      .filter((x): x is string => typeof x === 'string')
      .map((x) => JSON.parse(x) as Record<string, unknown>)
      .filter((m) => m.type === 'rename_cluster')
    expect(renameFrames.length).toBe(1)
    expect(renameFrames[0]).toMatchObject({
      type: 'rename_cluster',
      cluster_id: 'spk_1',
      segment_id: 'seg_1',
      speaker: '李经理',
      profile_id: 'vp_li',
      apply_to_all: true,
    })

    // Subsequent incoming segment with cluster_id=spk_1 immediately remaps to "李经理"
    await act(async () => {
      ws.emit({
        type: 'segment',
        segment_id: 'seg_4',
        seconds: 24,
        speaker: '说话人 1',
        cluster_id: 'spk_1',
        track: 'system',
        session_id: 'dsess_live_1',
        text: '下一句继续确认发布清单',
      })
    })
    await waitFor(() => {
      expect(screen.getAllByText('李经理').length).toBe(3)
    })

    // Post-meeting speakers_refined must NOT clobber manually renamed "李经理" back to "说话人 1"
    await act(async () => {
      ws.emit({
        type: 'speakers_refined',
        session_id: 'dsess_live_1',
        assignments: [
          { segment_id: 'seg_1', cluster_id: 'spk_1', speaker: '说话人 1' },
          { segment_id: 'seg_3', cluster_id: 'spk_1', speaker: '说话人 1' },
          { segment_id: 'seg_4', cluster_id: 'spk_1', speaker: '说话人 1' },
        ],
      })
    })
    await waitFor(() => {
      expect(screen.getAllByText('李经理').length).toBe(3)
    })

    // Single-segment rename (applyToAll=false) with saveToVoiceprint MUST NOT pass cluster_id
    // (preventing mixed cluster centroid pollution in the voiceprint DB).
    enrollSpy.mockClear()
    await act(async () => {
      await useMeetingSessionStore.getState().renameSpeakerInMeeting({
        segmentId: 'seg_4',
        nextName: '王总监',
        applyToAll: false,
        saveToVoiceprint: true,
      })
    })
    expect(enrollSpy).toHaveBeenCalledWith({
      name: '王总监',
      session_id: 'dsess_live_1',
      cluster_id: undefined,
      segment_id: 'seg_4',
    })
    const latestSeg4 = useMeetingSessionStore.getState().segments.find((s) => s.id === 'seg_4')
    expect(latestSeg4?.speaker).toBe('王总监')
    expect(latestSeg4?.cluster_id).toBe('profile:vp_li')
  })

  it('forces browser microphone capture and unlocks AudioContext on mobile PWA even when host reports system_audio_supported', async () => {
    vi.stubGlobal('WebSocket', FakeDiarizedWS)
    const origUA = Object.getOwnPropertyDescriptor(navigator, 'userAgent')
    Object.defineProperty(navigator, 'userAgent', {
      configurable: true,
      value: 'Mozilla/5.0 (iPhone; CPU iPhone OS 18_0 like Mac OS X) AppleWebKit/605.1.15 (KHTML, like Gecko) Mobile/15E148',
    })
    localStorage.setItem('astrorder:meeting-capture-mode', 'dual')

    const resumeSpy = vi.fn().mockResolvedValue(undefined)
    const mockStream = { getTracks: () => [{ stop: vi.fn() }] } as unknown as MediaStream
    const getUserMediaSpy = vi.fn().mockResolvedValue(mockStream)
    Object.defineProperty(navigator, 'mediaDevices', {
      configurable: true,
      value: { getUserMedia: getUserMediaSpy, enumerateDevices: vi.fn().mockResolvedValue([]) },
    })
    const origAudioCtx = (window as unknown as { AudioContext?: unknown }).AudioContext
    class FakeSuspendedAudioContext {
      state = 'suspended'
      sampleRate = 48000
      destination = {}
      resume = resumeSpy
      close = vi.fn().mockResolvedValue(undefined)
      createMediaStreamSource = () => ({ connect: vi.fn(), disconnect: vi.fn() })
      createAnalyser = () => ({ fftSize: 64, smoothingTimeConstant: 0.72, frequencyBinCount: 32, getByteFrequencyData: vi.fn() })
      createScriptProcessor = () => ({ connect: vi.fn(), disconnect: vi.fn(), onaudioprocess: null })
      createGain = () => ({ gain: { value: 0 }, connect: vi.fn(), disconnect: vi.fn() })
    }
    ;(window as unknown as { AudioContext: unknown }).AudioContext = FakeSuspendedAudioContext

    vi.spyOn(api, 'getMeetingSettings').mockResolvedValue({
      model_source: 'global',
      base_url: 'https://api.deepseek.com/v1',
      api_key_set: true,
      model: 'deepseek-chat',
      auto_summarize: false,
      auto_summarize_interval_sec: 30,
      summary_style: 'concise',
      effective_model: 'deepseek-chat',
      effective_configured: true,
      global_model: 'deepseek-chat',
      global_configured: true,
    })
    vi.spyOn(api, 'listMeetings').mockResolvedValue({ items: [] })
    vi.spyOn(api, 'getLocalVoicePlugin').mockResolvedValue({
      id: 'local-r2t2',
      name: 'R2T2',
      enabled: true,
      state: 'running',
      available: true,
      progress: null,
      error: null,
      pid: 1234,
      device: 'cpu',
      model: 'r2t2',
    })
    vi.spyOn(api, 'getVoiceprintPlugin').mockResolvedValue({
      id: 'voiceprint-diarizer',
      name: '声纹分离',
      enabled: true,
      state: 'ready',
      available: true,
      progress: null,
      error: null,
      vad_model: 'silero_vad.onnx',
      model: '3dspeaker_campplus',
      profile_count: 0,
      system_audio_supported: true,
    })
    vi.spyOn(api, 'listSpeakerProfiles').mockResolvedValue({ items: [] })

    try {
      renderMeetings()
      await waitFor(() => expect(api.getVoiceprintPlugin).toHaveBeenCalled())
      // Host-PC capture mode selector MUST NOT appear on mobile PWA
      expect(screen.queryByLabelText('选择采音模式')).toBeNull()

      fireEvent.click(screen.getByLabelText('开始实时录制'))
      await waitFor(() => expect(FakeDiarizedWS.instances.length).toBe(1))
      expect(getUserMediaSpy).toHaveBeenCalledTimes(1)
      expect(getUserMediaSpy).toHaveBeenCalledWith({
        audio: {
          echoCancellation: false,
          autoGainControl: false,
          noiseSuppression: false,
        },
      })
      expect(resumeSpy).toHaveBeenCalled()
      expect(FakeDiarizedWS.instances[0].url).toContain('mode=browser')
      expect(FakeDiarizedWS.instances[0].url).toContain('diarize=1')
    } finally {
      if (origUA) Object.defineProperty(navigator, 'userAgent', origUA)
      ;(window as unknown as { AudioContext?: unknown }).AudioContext = origAudioCtx
      localStorage.removeItem('astrorder:meeting-capture-mode')
    }
  })

  it('speaker combobox lists current meeting speakers immediately, hides overlapping row actions, and supports meeting attachments', async () => {
    vi.spyOn(api, 'listMeetings').mockResolvedValue({ items: [] })
    vi.spyOn(api, 'getMeetingSettings').mockResolvedValue({
      model_source: 'global',
      base_url: '',
      api_key_set: false,
      model: 'gpt-5',
      auto_summarize: false,
      auto_summarize_interval_sec: 30,
      summary_style: 'concise',
      effective_model: 'gpt-5',
      effective_configured: true,
      global_configured: true,
      owner_name: '郭路伟',
    })
    vi.spyOn(api, 'getLocalVoicePlugin').mockResolvedValue({
      id: 'local-voice-r2t2',
      name: '本地语音',
      enabled: false,
      state: 'disabled',
      available: false,
      progress: null,
      error: null,
      pid: 0,
      device: 'cpu',
      model: 'r2t2',
    })
    vi.spyOn(api, 'getVoiceprintPlugin').mockResolvedValue({
      id: 'voiceprint-diarizer',
      name: '声纹分离',
      enabled: false,
      state: 'disabled',
      available: false,
      progress: null,
      error: null,
      vad_model: 'silero_vad.onnx',
      model: '3dspeaker_campplus',
      profile_count: 0,
      system_audio_supported: true,
    })
    vi.spyOn(api, 'listSpeakerProfiles').mockResolvedValue({ items: [] })
    const uploadSpy = vi
      .spyOn(api, 'uploadAttachment')
      .mockResolvedValueOnce({
        id: 'att_shot_1',
        name: '架构图.png',
        media_type: 'image/png',
        url: '/api/v1/attachments/att_shot_1',
      })
      .mockResolvedValueOnce({
        id: 'att_doc_1',
        name: '方案.pdf',
        media_type: 'application/pdf',
        url: '/api/v1/attachments/att_doc_1',
      })
    const saveSpy = vi.spyOn(api, 'saveMeeting').mockImplementation(async (rec) => ({
      id: rec.id || 'mtg_att_1',
      title: rec.title || '会议',
      meeting_date: rec.meeting_date || '2026-12-11',
      minutes_markdown: rec.minutes_markdown || '',
      action_items: rec.action_items || [],
      attachments: rec.attachments || [],
    }))

    useMeetingSessionStore.setState({
      activeId: 'mtg_att_1',
      title: '专线保障会',
      segments: [
        { id: 'seg_a', timestamp: '22:35', seconds: 1355, speaker: '陈涛', cluster_id: 'spk_ct', text: '数据中台这块我们' },
        { id: 'seg_b', timestamp: '22:37', seconds: 1357, speaker: '说话人 35', cluster_id: 'spk_35', text: '做特别保障的' },
      ],
    })

    renderMeetings()
    await waitFor(() => expect(screen.getByText('说话人 35')).toBeTruthy())

    // Clicking "说话人 35" opens combobox with existing meeting speaker "陈涛" and Noosphere owner_name "郭路伟", without prefab "我"
    fireEvent.click(screen.getByText('说话人 35'))
    const listbox = screen.getByRole('listbox', { name: '候选发言人' })
    expect(listbox.textContent).toContain('陈涛')
    expect(listbox.textContent).toContain('郭路伟')
    expect(listbox.textContent).not.toContain('我')
    // Hover actions on the actively edited segment row must be hidden so they never cover "取消"
    const editedRow = document.getElementById('mtg-seg-seg_b')
    expect(editedRow?.querySelector('.mtg-seg-actions')).toBeNull()
    expect(screen.getByRole('button', { name: '取消' })).toBeTruthy()

    // One-click selection in dropdown immediately renames "说话人 35" -> "陈涛"
    const optionBtn = screen.getByRole('option', { name: /陈涛/ })
    fireEvent.mouseDown(optionBtn)
    await waitFor(() => {
      expect(screen.getAllByText('陈涛').length).toBe(2)
    })

    // Upload an image and a PDF document via store action -> renders preview card + doc chip and saves
    const imgFile = new File(['png'], '架构图.png', { type: 'image/png' })
    const pdfFile = new File(['pdf'], '方案.pdf', { type: 'application/pdf' })
    await act(async () => {
      await useMeetingSessionStore.getState().uploadMeetingAttachments([imgFile, pdfFile])
    })

    expect(uploadSpy).toHaveBeenCalledTimes(2)
    expect(await screen.findByLabelText('预览图片 架构图.png')).toBeTruthy()
    expect(screen.getByText('方案.pdf')).toBeTruthy()
    await waitFor(() => {
      expect(saveSpy).toHaveBeenCalledWith(
        expect.objectContaining({
          attachments: expect.arrayContaining([
            expect.objectContaining({ id: 'att_shot_1', name: '架构图.png' }),
            expect.objectContaining({ id: 'att_doc_1', name: '方案.pdf' }),
          ]),
        }),
      )
    })

    // Removing attachment updates UI cleanly
    fireEvent.click(screen.getByLabelText('删除附件 方案.pdf'))
    await waitFor(() => {
      expect(screen.queryByText('方案.pdf')).toBeNull()
    })
  })
})
