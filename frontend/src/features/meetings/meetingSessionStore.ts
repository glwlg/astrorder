import { create } from 'zustand'
import { notifications } from '@mantine/notifications'
import {
  api,
  resolveWsAuthToken,
  type LocalVoicePluginStatus,
  type MeetingActionItem,
  type MeetingAttachment,
  type MeetingRecord,
  type MeetingSettings,
  type MeetingTopic,
  type MeetingTranscriptSegment,
  type NoosphereMeetingWhisper,
  type SpeakerProfile,
  type VoiceprintPluginStatus,
} from '../../api/client'
import { isDesktopEnvironment } from '../../desktop/adapter'
import { useAudioCompanionStore } from '../../domain/audioCompanions'
import { acquireMicrophoneStream, setIOSAudioKeepAlive, setIOSIdleTimerDisabled } from '../../domain/iosBridge'
import { registerActiveRecordingCheck } from '../../domain/recordingGuard'
import { buildLocalVoiceStreamUrl, downsampleToPcm16 } from '../chat/localVoiceStream'
import { formatDurationClock, type AudioDeviceOption, type LiveRecordState } from './useMeetingLiveRecorder'

export type MeetingCaptureMode = 'browser' | 'system' | 'dual'

const MOBILE_CLIENT_UA_RE = /Android|iPhone|iPad|iPod|Mobile|HarmonyOS|MicroMessenger/i

/**
 * Host WASAPI loopback / native mic capture runs on the backend Windows PC, NOT on the client device.
 * Only enable host native capture when the user is actually using Astrorder on that same local PC
 * (desktop Wails shell or loopback browser). Mobile PWAs and remote browsers MUST capture their own
 * device microphone via browser Web Audio (`mode=browser`) and stream PCM16 to the server.
 */
export function isLocalHostClientForAudio(): boolean {
  if (typeof window === 'undefined') return false
  if (isDesktopEnvironment()) return true
  const ua = typeof navigator !== 'undefined' ? navigator.userAgent || '' : ''
  if (MOBILE_CLIENT_UA_RE.test(ua)) return false
  // iPadOS Safari reports "Macintosh" in UA with maxTouchPoints > 1
  if (
    typeof navigator !== 'undefined' &&
    /Macintosh/i.test(ua) &&
    Number(navigator.maxTouchPoints || 0) > 1
  ) {
    return false
  }
  const hostname = (window.location?.hostname || '').toLowerCase()
  return (
    hostname === 'localhost' ||
    hostname === '127.0.0.1' ||
    hostname === '::1' ||
    hostname === '[::1]' ||
    hostname === 'wails.localhost'
  )
}

export function canUseHostSystemAudio(status: VoiceprintPluginStatus | null | undefined): boolean {
  return Boolean(status?.system_audio_supported) && isLocalHostClientForAudio()
}

const CAPTURE_MODE_STORAGE_KEY = 'astrorder:meeting-capture-mode'
const COMPANION_ID_STORAGE_KEY = 'astrorder:meeting-companion-id'

function readStoredCompanionId(): string {
  try {
    return localStorage.getItem(COMPANION_ID_STORAGE_KEY) || ''
  } catch {
    return ''
  }
}

function writeStoredCompanionId(id: string) {
  try {
    if (id) localStorage.setItem(COMPANION_ID_STORAGE_KEY, id)
    else localStorage.removeItem(COMPANION_ID_STORAGE_KEY)
  } catch {}
}

function readStoredCaptureMode(): MeetingCaptureMode | null {
  try {
    const raw = localStorage.getItem(CAPTURE_MODE_STORAGE_KEY)
    if (raw === 'browser' || raw === 'system' || raw === 'dual') return raw
  } catch {}
  return null
}

function writeStoredCaptureMode(mode: MeetingCaptureMode) {
  try {
    localStorage.setItem(CAPTURE_MODE_STORAGE_KEY, mode)
  } catch {}
}

function rmsToWaveformBars(rms: number): number[] {
  const level = Math.min(1, Math.max(0.14, rms * 6.5))
  const bars: number[] = []
  for (let i = 0; i < WAVE_BARS; i++) {
    const centerWeight = 1 - Math.abs(i - (WAVE_BARS - 1) / 2) / ((WAVE_BARS - 1) / 2)
    const jitter = 0.72 + ((i * 37 + Math.floor(rms * 1000)) % 28) / 100
    bars.push(Math.min(1, Math.max(0.14, level * (0.55 + 0.55 * centerWeight) * jitter)))
  }
  return bars
}

export const MEETING_SETTINGS_SYNC_KEY = 'astrorder:meeting-settings:sync'
export const AI_PROVIDERS_SYNC_KEY = 'astrorder:ai-providers:sync'

export function broadcastMeetingSettingsSync() {
  try {
    localStorage.setItem(MEETING_SETTINGS_SYNC_KEY, String(Date.now()))
  } catch {}
}

export function broadcastAiProvidersSync() {
  try {
    localStorage.setItem(AI_PROVIDERS_SYNC_KEY, String(Date.now()))
  } catch {}
}

export const DEFAULT_MEETING_SETTINGS: MeetingSettings = {
  model_source: 'global',
  provider_id: '',
  provider_name: '',
  base_url: 'https://api.deepseek.com/v1',
  api_key_set: false,
  model: 'deepseek-chat',
  auto_summarize: true,
  auto_summarize_interval_sec: 30,
  summary_style: 'concise',
  effective_model: 'deepseek-chat',
  effective_provider_name: '',
  effective_configured: false,
  global_model: 'deepseek-chat',
  global_provider_name: '',
  global_configured: false,
}

export interface DesktopMeetingCapsuleState {
  active: boolean
  paused: boolean
  stopping: boolean
  elapsed: string
  text: string
  bars: number[]
}

export type AutoSaveStatus = 'idle' | 'saving' | 'saved' | 'error'

interface DesktopMeetingBridge {
  showMeetingCapsule?: (state: DesktopMeetingCapsuleState) => Promise<void>
  updateMeetingCapsule?: (state: DesktopMeetingCapsuleState) => Promise<void>
  hideMeetingCapsule?: () => Promise<void>
}

const WAVE_BARS = 18
const ZERO_WAVE = Array.from({ length: WAVE_BARS }, () => 0.14)
const PERIODIC_AUTO_SAVE_MS = 15_000
const EDIT_AUTO_SAVE_DEBOUNCE_MS = 1_200
const DRAFT_BACKUP_STORAGE_KEY = 'astrorder:meeting-crash-draft'

export function todayDateString(): string {
  const d = new Date()
  const y = d.getFullYear()
  const m = String(d.getMonth() + 1).padStart(2, '0')
  const day = String(d.getDate()).padStart(2, '0')
  return `${y}-${m}-${day}`
}

function nowClockString(): string {
  const d = new Date()
  return `${String(d.getHours()).padStart(2, '0')}:${String(d.getMinutes()).padStart(2, '0')}:${String(d.getSeconds()).padStart(2, '0')}`
}

export function parseParticipants(raw: string): string[] {
  return raw
    .split(/[,，、;\n]+/)
    .map((s) => s.trim())
    .filter(Boolean)
}

export function segmentsToTranscript(
  segments: MeetingTranscriptSegment[],
  liveText: string,
  liveSec: number,
): string {
  const lines = segments.map((s) => {
    const prefix = s.kind === 'note' ? `[${s.timestamp}] [笔记]` : `[${s.timestamp}]`
    const mark = s.bookmarked ? ' [重点]' : ''
    const speakerPrefix = s.speaker?.trim() ? `${s.speaker.trim()}：` : ''
    return `${prefix}${mark} ${speakerPrefix}${s.text}`
  })
  if (liveText.trim()) {
    lines.push(`[${formatDurationClock(liveSec)}] ${liveText.trim()}`)
  }
  return lines.join('\n')
}

export function segmentsToPlainTranscript(
  segments: MeetingTranscriptSegment[],
  liveText: string,
): string {
  const parts = segments
    .filter((s) => s.kind !== 'note')
    .map((s) => {
      const txt = s.text.trim()
      if (!txt) return ''
      return s.speaker?.trim() ? `${s.speaker.trim()}：${txt}` : txt
    })
    .filter(Boolean)
  if (liveText.trim()) {
    parts.push(liveText.trim())
  }
  return parts.join('\n')
}

export function transcriptToSegments(raw: string): MeetingTranscriptSegment[] {
  return raw
    .replace(/\r\n/g, '\n')
    .split('\n')
    .map((line) => line.trim())
    .filter(Boolean)
    .map((line, idx) => {
      const m = line.match(/^\[?(\d{1,2}:\d{2})\]?\s*(.+)$/)
      const ts = m ? m[1] : formatDurationClock(idx * 15)
      let text = m ? m[2] : line
      let kind: 'speech' | 'note' = 'speech'
      let bookmarked = false
      if (text.startsWith('[笔记]')) {
        kind = 'note'
        text = text.slice('[笔记]'.length).trim()
      }
      if (text.startsWith('[重点]')) {
        bookmarked = true
        text = text.slice('[重点]'.length).trim()
      }
      return {
        id: `seg_imp_${idx}_${Date.now()}`,
        timestamp: ts,
        seconds: idx * 15,
        text,
        kind,
        bookmarked,
      }
    })
}

export function sampleCapsuleBars(waveform: number[]): number[] {
  const indices = [1, 4, 8, 12, 16]
  return indices.map((idx, i) => {
    const raw = waveform[idx] ?? 0.2
    const floor = i === 0 || i === 2 ? 0.24 : 0.18
    return Math.max(floor, Math.min(1, raw))
  })
}

export function buildCapsuleDisplayText(
  recordState: LiveRecordState,
  liveText: string,
): string {
  if (recordState === 'starting') return '正在连接实时转写...'
  if (recordState === 'stopping') return '正在整理会议纪要...'
  if (recordState === 'paused') return '录音已暂停'
  const cleaned = liveText.replace(/\s+/g, ' ').trim()
  if (!cleaned) return '实时转写中...'
  if (cleaned.length <= 26) return cleaned
  return `…${cleaned.slice(-25)}`
}

function getDesktopBridge(): DesktopMeetingBridge | undefined {
  if (typeof window === 'undefined') return undefined
  return (window as unknown as { astrorderDesktop?: DesktopMeetingBridge }).astrorderDesktop
}

function notifyMeetingsChanged() {
  if (typeof window !== 'undefined') {
    window.dispatchEvent(new CustomEvent('astrorder:meetings-changed'))
  }
}

function nextAnonymousSpeaker(segments: MeetingTranscriptSegment[]): { label: string; clusterId: string } {
  let maxNum = 0
  for (const s of segments) {
    const m = /^说话人\s*(\d+)$/.exec((s.speaker || '').trim())
    if (m) {
      const n = Number(m[1])
      if (n > maxNum) maxNum = n
    }
  }
  const next = maxNum + 1
  return { label: `说话人 ${next}`, clusterId: `spk_anon_${next}` }
}

function isAutoGeneratedTitle(title: string, meetingDate: string): boolean {
  const trimmed = title.trim()
  if (!trimmed) return true
  return (
    trimmed === `会议纪要 ${meetingDate}` ||
    trimmed === `会议纪要（${meetingDate}）` ||
    trimmed === `会议纪要 (${meetingDate})`
  )
}

// ============================================================================
// Module-level persistent audio / WebSocket / auto-save / summary runtime
// Lives outside React component lifecycles so route switches NEVER interrupt
// recording, periodic crash-safe auto-save, or final whole-meeting summary.
// ============================================================================

let socket: WebSocket | null = null
let audioCtx: AudioContext | null = null
let mediaStream: MediaStream | null = null
let processor: ScriptProcessorNode | null = null
let elapsedTimer: number | null = null
let waveTimer: number | null = null
let autoSummarizeTimer: number | null = null
let periodicSaveTimer: number | null = null
let editSaveDebounceTimer: number | null = null
let r2t2PollTimer: number | null = null
let voiceprintPollTimer: number | null = null
let serverVadActiveRuntime = false

let elapsedRuntime = 0
let segStartSecRuntime = 0
let segSpeechSecRuntime = 0
let silenceMsRuntime = 0
let liveTextRuntime = ''
let pendingBookmarkRuntime = false
let pendingCommitMeta: Array<{ seconds: number; bookmarked: boolean }> = []
let committingRuntime = false
let clusterRenameOverrides = new Map<string, { speaker: string; profileId?: string; cleared?: boolean }>()
let manualSegmentRenames = new Map<string, { speaker: string; profileId?: string; cleared?: boolean }>()
let titleManuallyEdited = false

let lastSummarizedChars = 0
let lastSummarizedSegCount = 0
let summarizingLock = false
let pendingFinalFullSummary = false
let saveInFlight: Promise<MeetingRecord | null> | null = null
let pendingSaveRequested = false
let dirtyVersion = 0
let savedVersion = 0
let lastSavedTranscriptChars = 0
let lastCapsulePushAt = 0
let capsuleActionListenerInstalled = false
let quickRecordInFlight = false
let lastQuickRecordAt = 0

function markDirty() {
  dirtyVersion += 1
}

export interface MeetingCrashDraft {
  activeId?: string
  title?: string
  meetingDate?: string
  participantsText?: string
  projectKey?: string
  workspace?: string
  durationSeconds?: number
  segments?: MeetingTranscriptSegment[]
  liveText?: string
  liveStartSec?: number
  summary?: string
  topics?: MeetingTopic[]
  decisions?: string[]
  risks?: string[]
  actionItems?: MeetingActionItem[]
  attachments?: MeetingAttachment[]
  minutesMarkdown?: string
  updatedAt?: number
}

export function readCrashDraftSnapshot(): MeetingCrashDraft | null {
  if (typeof localStorage === 'undefined') return null
  try {
    const raw = localStorage.getItem(DRAFT_BACKUP_STORAGE_KEY)
    if (!raw) return null
    const parsed = JSON.parse(raw) as MeetingCrashDraft
    const hasData =
      (Array.isArray(parsed.segments) && parsed.segments.length > 0) ||
      Boolean(parsed.liveText?.trim()) ||
      Boolean(parsed.summary?.trim()) ||
      Boolean(parsed.minutesMarkdown?.trim()) ||
      (Array.isArray(parsed.attachments) && parsed.attachments.length > 0)
    return hasData ? parsed : null
  } catch {
    return null
  }
}

function writeCrashDraftSnapshot() {
  if (typeof localStorage === 'undefined') return
  const st = useMeetingSessionStore.getState()
  const transcript = segmentsToTranscript(st.segments, st.liveText, st.liveStartSec).trim()
  if (!transcript && !st.summary.trim() && !st.minutesMarkdown.trim() && st.attachments.length === 0) return
  try {
    localStorage.setItem(
      DRAFT_BACKUP_STORAGE_KEY,
      JSON.stringify({
        activeId: st.activeId,
        title: st.title,
        meetingDate: st.meetingDate,
        participantsText: st.participantsText,
        projectKey: st.projectKey,
        workspace: st.workspace,
        durationSeconds: st.durationSeconds,
        segments: st.segments,
        liveText: st.liveText,
        liveStartSec: st.liveStartSec,
        summary: st.summary,
        topics: st.topics,
        decisions: st.decisions,
        risks: st.risks,
        actionItems: st.actionItems,
        attachments: st.attachments,
        minutesMarkdown: st.minutesMarkdown,
        updatedAt: Date.now(),
      }),
    )
  } catch {}
}

function clearCrashDraftSnapshot() {
  if (typeof localStorage === 'undefined') return
  try {
    localStorage.removeItem(DRAFT_BACKUP_STORAGE_KEY)
  } catch {}
}

function clearEditDebounceTimer() {
  if (editSaveDebounceTimer !== null) {
    window.clearTimeout(editSaveDebounceTimer)
    editSaveDebounceTimer = null
  }
}

function clearPeriodicSaveTimer() {
  if (periodicSaveTimer !== null) {
    window.clearInterval(periodicSaveTimer)
    periodicSaveTimer = null
  }
}

function clearMediaRuntime() {
  if (elapsedTimer !== null) {
    window.clearInterval(elapsedTimer)
    elapsedTimer = null
  }
  if (waveTimer !== null) {
    window.clearInterval(waveTimer)
    waveTimer = null
  }
  if (autoSummarizeTimer !== null) {
    window.clearInterval(autoSummarizeTimer)
    autoSummarizeTimer = null
  }
  clearPeriodicSaveTimer()
  if (processor) {
    processor.onaudioprocess = null
    try {
      processor.disconnect()
    } catch {}
    processor = null
  }
  if (mediaStream) {
    mediaStream.getTracks().forEach((t) => t.stop())
    mediaStream = null
  }
  if (audioCtx) {
    void audioCtx.close().catch(() => {})
    audioCtx = null
  }
}

function closeSocketRuntime() {
  const ws = socket
  socket = null
  if (ws) {
    ws.onmessage = null
    ws.onerror = null
    ws.onclose = null
    if (ws.readyState === WebSocket.OPEN || ws.readyState === WebSocket.CONNECTING) {
      try {
        ws.close(1000)
      } catch {}
    }
  }
}

function clearR2t2PollTimer() {
  if (r2t2PollTimer !== null) {
    window.clearInterval(r2t2PollTimer)
    r2t2PollTimer = null
  }
}

function syncR2t2Polling(status: LocalVoicePluginStatus | null) {
  clearR2t2PollTimer()
  if (
    typeof window === 'undefined' ||
    !status ||
    (status.state !== 'installing' && status.state !== 'starting' && status.state !== 'stopping')
  ) {
    return
  }
  r2t2PollTimer = window.setInterval(() => {
    void useMeetingSessionStore.getState().refreshR2t2Status()
  }, 1500)
}

function clearVoiceprintPollTimer() {
  if (voiceprintPollTimer !== null) {
    window.clearInterval(voiceprintPollTimer)
    voiceprintPollTimer = null
  }
}

function syncVoiceprintPolling(status: VoiceprintPluginStatus | null) {
  clearVoiceprintPollTimer()
  if (typeof window === 'undefined' || !status || status.state !== 'installing') {
    return
  }
  voiceprintPollTimer = window.setInterval(() => {
    void useMeetingSessionStore.getState().refreshVoiceprintStatus()
  }, 1500)
}

function buildCapsulePayload(state: MeetingSessionState): DesktopMeetingCapsuleState {
  return {
    active:
      state.recordState === 'starting' ||
      state.recordState === 'recording' ||
      state.recordState === 'paused' ||
      state.recordState === 'stopping',
    paused: state.recordState === 'paused',
    stopping: state.recordState === 'stopping',
    elapsed: formatDurationClock(state.elapsedSeconds),
    text: buildCapsuleDisplayText(state.recordState, state.liveText),
    bars: sampleCapsuleBars(state.waveform),
  }
}

function pushNativeCapsuleUpdate(force = false) {
  const state = useMeetingSessionStore.getState()
  if (!state.nativeCapsuleActive || state.nativeServerOwned) return
  const bridge = getDesktopBridge()
  if (!bridge?.updateMeetingCapsule) return
  const now = Date.now()
  if (!force && now - lastCapsulePushAt < 110) return
  lastCapsulePushAt = now
  void bridge.updateMeetingCapsule(buildCapsulePayload(state)).catch(() => {})
}

async function showNativeCapsuleIfAvailable(opts?: { force?: boolean }) {
  if (!opts?.force && useMeetingSessionStore.getState().capsuleHidden) {
    return false
  }
  const bridge = getDesktopBridge()
  if (!bridge?.showMeetingCapsule) {
    useMeetingSessionStore.setState({ nativeCapsuleActive: false })
    return false
  }
  const payload = buildCapsulePayload(useMeetingSessionStore.getState())
  try {
    await bridge.showMeetingCapsule(payload)
    lastCapsulePushAt = Date.now()
    useMeetingSessionStore.setState({
      nativeCapsuleActive: true,
      inAppCapsuleForced: false,
      capsuleHidden: false,
    })
    return true
  } catch {
    useMeetingSessionStore.setState({ nativeCapsuleActive: false })
    return false
  }
}

function hasDesktopNativeCapsule(): boolean {
  return Boolean(getDesktopBridge()?.showMeetingCapsule)
}

function hideNativeCapsule(opts?: { keepHidden?: boolean }) {
  const bridge = getDesktopBridge()
  if (bridge?.hideMeetingCapsule) {
    void bridge.hideMeetingCapsule().catch(() => {})
  }
  useMeetingSessionStore.setState((prev) => ({
    nativeCapsuleActive: false,
    nativeServerOwned: opts?.keepHidden ? prev.nativeServerOwned : false,
    inAppCapsuleForced: false,
    capsuleHidden: Boolean(opts?.keepHidden),
  }))
}

function scheduleDebouncedAutoSave() {
  if (typeof window === 'undefined') return
  markDirty()
  writeCrashDraftSnapshot()
  clearEditDebounceTimer()
  editSaveDebounceTimer = window.setTimeout(() => {
    editSaveDebounceTimer = null
    const st = useMeetingSessionStore.getState()
    const hasPersistable =
      Boolean(st.activeId) ||
      st.segments.length > 0 ||
      st.liveText.trim().length > 0 ||
      st.summary.trim().length > 0 ||
      st.minutesMarkdown.trim().length > 0 ||
      st.actionItems.length > 0
    if (hasPersistable) {
      void st.persistCurrentMeeting(undefined, true)
    }
  }, EDIT_AUTO_SAVE_DEBOUNCE_MS)
}

function startPeriodicAutoSaveTimer() {
  clearPeriodicSaveTimer()
  if (typeof window === 'undefined') return
  periodicSaveTimer = window.setInterval(() => {
    const st = useMeetingSessionStore.getState()
    if (st.recordState !== 'recording' && st.recordState !== 'paused') {
      clearPeriodicSaveTimer()
      return
    }
    const transcriptLen = segmentsToTranscript(st.segments, st.liveText, st.liveStartSec).trim().length
    if (transcriptLen === 0 && st.segments.length === 0) return
    writeCrashDraftSnapshot()
    if (dirtyVersion > savedVersion || transcriptLen !== lastSavedTranscriptChars) {
      void st.persistCurrentMeeting(undefined, true)
    }
  }, PERIODIC_AUTO_SAVE_MS)
}

function startAutoSummarizeTimer() {
  if (autoSummarizeTimer !== null) {
    window.clearInterval(autoSummarizeTimer)
    autoSummarizeTimer = null
  }
  const st = useMeetingSessionStore.getState()
  if (st.recordState !== 'recording' || !st.settings.auto_summarize) return
  const interval = st.settings.auto_summarize_interval_sec || 30
  useMeetingSessionStore.setState({ nextSyncCountdown: interval })
  autoSummarizeTimer = window.setInterval(() => {
    const cur = useMeetingSessionStore.getState()
    if (cur.recordState !== 'recording' || !cur.settings.auto_summarize) {
      if (autoSummarizeTimer !== null) {
        window.clearInterval(autoSummarizeTimer)
        autoSummarizeTimer = null
      }
      return
    }
    if (cur.nextSyncCountdown > 1) {
      useMeetingSessionStore.setState({ nextSyncCountdown: cur.nextSyncCountdown - 1 })
      return
    }
    const totalChars = segmentsToTranscript(cur.segments, cur.liveText, cur.liveStartSec).trim().length
    if (totalChars >= 24 && totalChars - lastSummarizedChars >= 16) {
      void cur.runSummarize({ incremental: true, autoSave: true, silentError: true })
    }
    useMeetingSessionStore.setState({ nextSyncCountdown: cur.settings.auto_summarize_interval_sec || 30 })
  }, 1000)
}

function sendCommitFrame(bookmarked = false) {
  if (!socket || socket.readyState !== WebSocket.OPEN) return
  if (!serverVadActiveRuntime && committingRuntime) return
  if (!serverVadActiveRuntime) {
    committingRuntime = true
  }
  const startSec = segStartSecRuntime
  const isBookmarked = bookmarked || pendingBookmarkRuntime
  pendingBookmarkRuntime = false
  pendingCommitMeta.push({ seconds: startSec, bookmarked: isBookmarked })
  segStartSecRuntime = elapsedRuntime
  segSpeechSecRuntime = 0
  silenceMsRuntime = 0
  liveTextRuntime = ''
  useMeetingSessionStore.setState({ liveText: '', liveStartSec: elapsedRuntime })
  pushNativeCapsuleUpdate(true)
  socket.send(JSON.stringify({ type: 'commit', bookmarked: isBookmarked }))
}

function finalizeCompletedRecording(finalTextRaw: string) {
  const finalText = finalTextRaw.trim()
  const total = elapsedRuntime
  const segStart = segStartSecRuntime
  const isBookmarked = pendingBookmarkRuntime
  clearMediaRuntime()
  closeSocketRuntime()
  liveTextRuntime = ''
  pendingBookmarkRuntime = false

  useMeetingSessionStore.setState((prev) => {
    const nextSegs = finalText
      ? [
          ...prev.segments,
          {
            id: `seg_${Date.now()}_${Math.random().toString(36).slice(2, 6)}`,
            timestamp: formatDurationClock(segStart),
            seconds: segStart,
            text: finalText,
            kind: 'speech' as const,
            bookmarked: isBookmarked,
          },
        ]
      : prev.segments
    return {
      recordState: 'idle',
      meetingCompleted: true,
      waveform: ZERO_WAVE,
      durationSeconds: total,
      liveText: '',
      liveStartSec: total,
      segments: nextSegs,
    }
  })
  markDirty()
  writeCrashDraftSnapshot()
  hideNativeCapsule()

  void (async () => {
    const store = useMeetingSessionStore.getState()
    const hasTranscript =
      segmentsToTranscript(store.segments, '', store.durationSeconds).trim().length > 0
    // 1. Immediately persist raw transcript & segments BEFORE running final LLM call
    // Mark completed=false when final summary is about to run so Noosphere waits for the full minutes.
    if (hasTranscript || store.segments.length > 0 || store.activeId) {
      await store.persistCurrentMeeting({ completed: !hasTranscript }, true)
    }
    // 2. Always perform a final full-meeting summary (never dropped if incremental summary is in flight)
    if (hasTranscript) {
      useMeetingSessionStore.setState({ finalizingSummary: true })
      pendingFinalFullSummary = true
      if (!summarizingLock) {
        await useMeetingSessionStore.getState().runSummarize({
          incremental: false,
          autoSave: true,
          isFinalFull: true,
        })
      }
    }
  })()
}

export function ensureMeetingCapsuleActionListener() {
  if (typeof window === 'undefined' || capsuleActionListenerInstalled) return
  capsuleActionListenerInstalled = true
  window.addEventListener('astrorder:meeting-capsule-action', (event: Event) => {
    const detail = (event as CustomEvent<{ action?: string }>).detail
    const store = useMeetingSessionStore.getState()
    if (detail?.action === 'stop') {
      store.stopRecording()
    } else if (detail?.action === 'toggle_pause') {
      if (store.recordState === 'recording') store.pauseRecording()
      else if (store.recordState === 'paused') store.resumeRecording()
    } else if (detail?.action === 'hide') {
      useMeetingSessionStore.setState({
        capsuleHidden: true,
        nativeCapsuleActive: false,
        inAppCapsuleForced: false,
      })
    } else if (detail?.action === 'start_recording') {
      void store.triggerQuickMeetingRecording()
    }
  })
}

export interface MeetingSessionState {
  // Persisted list & config
  savedMeetings: MeetingRecord[]
  settings: MeetingSettings
  hydrated: boolean

  // Active meeting document
  activeId: string
  title: string
  meetingDate: string
  participantsText: string
  projectKey: string
  workspace: string
  durationSeconds: number
  segments: MeetingTranscriptSegment[]
  rawTranscript: string
  liveText: string
  liveStartSec: number
  summary: string
  topics: MeetingTopic[]
  decisions: string[]
  risks: string[]
  actionItems: MeetingActionItem[]
  attachments: MeetingAttachment[]
  uploadingAttachments: boolean
  minutesMarkdown: string
  modelName: string
  meetingCompleted: boolean

  // Operational state
  summarizing: boolean
  finalizingSummary: boolean
  lastSyncedAt: string
  nextSyncCountdown: number
  saving: boolean
  autoSaveState: AutoSaveStatus
  lastSavedAt: string
  transcribingFile: boolean

  // Live recorder state
  recordState: LiveRecordState
  elapsedSeconds: number
  waveform: number[]
  devices: AudioDeviceOption[]
  selectedDeviceId: string
  selectedCompanionId: string
  activeCompanionName: string
  captureMode: MeetingCaptureMode
  r2t2Status: LocalVoicePluginStatus | null
  r2t2Loading: boolean
  voiceprintStatus: VoiceprintPluginStatus | null
  voiceprintLoading: boolean
  speakerProfiles: SpeakerProfile[]
  diarizationSessionId: string
  activeVadEngine: string

  // Floating capsule state
  nativeCapsuleActive: boolean
  nativeServerOwned: boolean
  inAppCapsuleForced: boolean
  capsuleHidden: boolean

  // V4 Engine 1: Live Noosphere Redline Co-Pilot whispers
  noosphereWhispers: NoosphereMeetingWhisper[]
  dismissWhisper: (id: string) => void
  clearWhispers: () => void

  // Actions
  loadInitial: () => Promise<void>
  hydrateNativeRecording: () => Promise<void>
  handleNativeRecordingEvent: (eventType: string, data: Record<string, unknown>) => void
  refreshSettings: () => Promise<void>
  refreshR2t2Status: () => Promise<LocalVoicePluginStatus | null>
  refreshVoiceprintStatus: () => Promise<VoiceprintPluginStatus | null>
  toggleVoiceprint: (enabled: boolean) => Promise<VoiceprintPluginStatus>
  refreshSpeakerProfiles: () => Promise<SpeakerProfile[]>
  enrollSpeakerFromAudio: (name: string, file: File) => Promise<SpeakerProfile>
  renameSpeakerProfile: (id: string, name: string) => Promise<SpeakerProfile>
  deleteSpeakerProfile: (id: string) => Promise<void>
  renameSpeakerInMeeting: (opts: {
    segmentId: string
    nextName: string
    applyToAll: boolean
    saveToVoiceprint: boolean
  }) => Promise<void>
  batchReplaceSpeakerInMeeting: (opts: {
    matchSpeaker: string
    matchClusterId?: string
    matchProfileId?: string
    nextName: string
  }) => void
  refreshDevices: () => Promise<void>
  setSelectedDeviceId: (deviceId: string) => void
  setSelectedCompanionId: (companionId: string) => void
  setCaptureMode: (mode: MeetingCaptureMode) => void
  toggleR2t2: (enabled: boolean) => Promise<LocalVoicePluginStatus>
  restartR2t2: () => Promise<LocalVoicePluginStatus>

  setTitle: (title: string) => void
  setMeetingDate: (meetingDate: string) => void
  setParticipantsText: (text: string) => void
  setWorkspaceLink: (projectKey: string, workspace: string) => void
  setMinutesMarkdown: (md: string) => void
  setSettings: (next: MeetingSettings) => void

  startRecording: (initialElapsedSeconds?: number) => Promise<void>
  startNewMeetingRecording: () => Promise<void>
  triggerQuickMeetingRecording: () => Promise<void>
  pauseRecording: () => void
  resumeRecording: () => void
  bookmarkNow: () => boolean
  stopRecording: () => void
  openFloatingCapsule: () => Promise<void>
  hideFloatingCapsule: () => void
  dismissInAppCapsule: () => void

  runSummarize: (opts?: {
    incremental?: boolean
    autoSave?: boolean
    silentError?: boolean
    isFinalFull?: boolean
    extraSegments?: MeetingTranscriptSegment[]
  }) => Promise<void>
  persistCurrentMeeting: (overrides?: Partial<MeetingRecord>, silent?: boolean) => Promise<MeetingRecord | null>
  resetMeeting: () => void
  openMeetingRecord: (rec: MeetingRecord) => boolean
  deleteMeeting: (id: string) => Promise<void>
  uploadAudio: (file: File) => Promise<void>
  insertQuickNote: (text: string) => void
  commitPastedTranscript: (raw: string) => Promise<void>
  toggleBookmarkSegment: (segId: string) => void
  updateSegment: (segId: string, patch: { text?: string; speaker?: string }) => void
  toggleActionDone: (item: MeetingActionItem) => Promise<void>
  toggleActionTrackInInbox: (item: MeetingActionItem) => Promise<void>
  updateActionItem: (
    item: MeetingActionItem,
    patch: { text?: string; owner?: string; due_date?: string; priority?: string },
  ) => Promise<void>
  addActionItem: (text: string, owner: string, dueDate: string) => void
  removeActionItem: (id: string) => void
  uploadMeetingAttachments: (files: File[]) => Promise<void>
  removeMeetingAttachment: (id: string) => void
  restoreCrashDraft: () => boolean
  dismissCrashDraft: () => void

  _resetForTests: () => void
}

function initialStateSnapshot() {
  return {
    savedMeetings: [] as MeetingRecord[],
    settings: DEFAULT_MEETING_SETTINGS,
    hydrated: false,
    activeId: '',
    title: '',
    meetingDate: todayDateString(),
    participantsText: '',
    projectKey: '',
    workspace: '',
    durationSeconds: 0,
    segments: [] as MeetingTranscriptSegment[],
    rawTranscript: '',
    liveText: '',
    liveStartSec: 0,
    summary: '',
    topics: [] as MeetingTopic[],
    decisions: [] as string[],
    risks: [] as string[],
    actionItems: [] as MeetingActionItem[],
    attachments: [] as MeetingAttachment[],
    uploadingAttachments: false,
    minutesMarkdown: '',
    modelName: '',
    meetingCompleted: false,
    summarizing: false,
    finalizingSummary: false,
    lastSyncedAt: '',
    nextSyncCountdown: 30,
    saving: false,
    autoSaveState: 'idle' as AutoSaveStatus,
    lastSavedAt: '',
    transcribingFile: false,
    recordState: 'idle' as LiveRecordState,
    elapsedSeconds: 0,
    waveform: ZERO_WAVE,
    devices: [] as AudioDeviceOption[],
    selectedDeviceId: 'default',
    selectedCompanionId: readStoredCompanionId(),
    activeCompanionName: '',
    captureMode: (readStoredCaptureMode() || 'browser') as MeetingCaptureMode,
    r2t2Status: null as LocalVoicePluginStatus | null,
    r2t2Loading: false,
    voiceprintStatus: null as VoiceprintPluginStatus | null,
    voiceprintLoading: false,
    speakerProfiles: [] as SpeakerProfile[],
    diarizationSessionId: '',
    activeVadEngine: '',
    nativeCapsuleActive: false,
    nativeServerOwned: false,
    inAppCapsuleForced: false,
    capsuleHidden: false,
    noosphereWhispers: [] as NoosphereMeetingWhisper[],
  }
}

export const useMeetingSessionStore = create<MeetingSessionState>((set, get) => ({
  ...initialStateSnapshot(),

  dismissWhisper: (id: string) =>
    set((prev) => ({
      noosphereWhispers: prev.noosphereWhispers.filter((w) => w.id !== id),
    })),

  clearWhispers: () => set({ noosphereWhispers: [] }),

  loadInitial: async () => {
    ensureMeetingCapsuleActionListener()
    try {
      const [mtgRes, cfgRes] = await Promise.all([
        api.listMeetings().catch(() => ({ items: [] })),
        api.getMeetingSettings().catch(() => DEFAULT_MEETING_SETTINGS),
      ])
      set((prev) => ({
        savedMeetings: mtgRes.items || [],
        settings: cfgRes,
        hydrated: true,
        nextSyncCountdown:
          prev.recordState === 'recording' ? prev.nextSyncCountdown : cfgRes.auto_summarize_interval_sec || 30,
      }))
    } catch {
      // handled per call
    }
    void get().refreshR2t2Status()
    void get().refreshVoiceprintStatus()
    void get().refreshSpeakerProfiles()
    void get().refreshDevices()
    void get().hydrateNativeRecording()
  },

  hydrateNativeRecording: async () => {
    if (typeof api.getNativeRecordingStatus !== 'function') return
    try {
      const snap = await api.getNativeRecordingStatus()
      if (!snap || (snap.state !== 'recording' && snap.state !== 'paused' && snap.state !== 'stopping')) {
        return
      }
      const mappedSegs: MeetingTranscriptSegment[] = (snap.segments || []).map((seg) => ({
        id: seg.id,
        timestamp: formatDurationClock(Math.max(0, Math.round(seg.start_sec || 0))),
        seconds: Math.max(0, Math.round(seg.start_sec || 0)),
        text: seg.text,
        speaker: seg.speaker || '',
        cluster_id: seg.cluster_id,
        profile_id: seg.profile_id,
        track: seg.track,
        bookmarked: Boolean(seg.bookmarked),
      }))
      elapsedRuntime = snap.elapsed_seconds || 0
      liveTextRuntime = snap.live_text || ''
      serverVadActiveRuntime = Boolean(snap.vad_engine || snap.session_id)
      set((prev) => ({
        activeId: snap.meeting_id || prev.activeId,
        recordState: snap.state,
        nativeServerOwned: true,
        nativeCapsuleActive: hasDesktopNativeCapsule() ? !prev.capsuleHidden : prev.nativeCapsuleActive,
        meetingCompleted: false,
        title: prev.title || snap.title || prev.title,
        diarizationSessionId: snap.session_id || prev.diarizationSessionId,
        activeVadEngine: snap.vad_engine || prev.activeVadEngine,
        activeCompanionName: snap.companion_name || prev.activeCompanionName,
        elapsedSeconds: snap.elapsed_seconds || 0,
        durationSeconds: Math.max(prev.durationSeconds, snap.elapsed_seconds || 0),
        liveText: snap.live_text || '',
        liveStartSec: snap.live_start_sec ?? prev.liveStartSec,
        segments: mappedSegs.length > 0 ? mappedSegs : prev.segments,
        waveform: snap.state === 'recording' ? rmsToWaveformBars(snap.rms || 0) : ZERO_WAVE,
      }))
      if (snap.state === 'recording') {
        startAutoSummarizeTimer()
        startPeriodicAutoSaveTimer()
      }
    } catch {
      // ignore if backend does not support native recording endpoint yet
    }
  },

  handleNativeRecordingEvent: (eventType: string, data: Record<string, unknown>) => {
    if (!data) return
    if (eventType === 'audio.native_recording.level') {
      const st = get()
      if (!st.nativeServerOwned && st.recordState === 'idle') return
      const rms = typeof data.rms === 'number' ? data.rms : 0
      const elapsed = typeof data.elapsed_seconds === 'number' ? data.elapsed_seconds : elapsedRuntime
      elapsedRuntime = elapsed
      set({
        elapsedSeconds: elapsed,
        durationSeconds: Math.max(get().durationSeconds, elapsed),
        waveform: get().recordState === 'recording' ? rmsToWaveformBars(rms) : ZERO_WAVE,
      })
      return
    }
    if (eventType === 'audio.native_recording.partial') {
      const txt = typeof data.text === 'string' ? data.text : ''
      const startSec = typeof data.start_sec === 'number' ? data.start_sec : elapsedRuntime
      liveTextRuntime = txt
      set({ liveText: txt, liveStartSec: startSec })
      return
    }
    if (eventType === 'audio.native_recording.segment') {
      const seg = data.segment as {
        id?: string
        start_sec?: number
        text?: string
        speaker?: string
        cluster_id?: string
        profile_id?: string
        track?: string
        bookmarked?: boolean
      } | undefined
      if (!seg?.text) return
      const sec = Math.max(0, Math.round(seg.start_sec || elapsedRuntime))
      const nextSeg: MeetingTranscriptSegment = {
        id: seg.id || `seg_${Date.now()}`,
        timestamp: formatDurationClock(sec),
        seconds: sec,
        text: seg.text,
        speaker: seg.speaker || '',
        cluster_id: seg.cluster_id,
        profile_id: seg.profile_id,
        track: seg.track,
        bookmarked: Boolean(seg.bookmarked),
      }
      liveTextRuntime = ''
      dirtyVersion++
      set((prev) => {
        if (prev.segments.some((s) => s.id === nextSeg.id)) {
          return { liveText: '' }
        }
        return {
          segments: [...prev.segments, nextSeg],
          liveText: '',
          nativeServerOwned: true,
        }
      })
      return
    }
    if (eventType === 'audio.native_recording.speakers') {
      const assigns = Array.isArray(data.assignments)
        ? (data.assignments as Array<{ segment_id?: string; cluster_id?: string; speaker?: string; profile_id?: string }>)
        : []
      if (assigns.length === 0) return
      const byId = new Map(assigns.map((a) => [a.segment_id || '', a]))
      set((prev) => ({
        segments: prev.segments.map((seg) => {
          const hit = byId.get(seg.id)
          if (!hit) return seg
          return {
            ...seg,
            speaker: hit.speaker || seg.speaker,
            cluster_id: hit.cluster_id || seg.cluster_id,
            profile_id: hit.profile_id || seg.profile_id,
          }
        }),
      }))
      return
    }
    if (eventType === 'audio.native_recording.state') {
      const nextState = String(data.state || 'idle') as LiveRecordState
      const completed = Boolean(data.completed)
      const notices = Array.isArray(data.notices) ? (data.notices as string[]) : []
      if (nextState === 'recording' || nextState === 'paused' || nextState === 'starting') {
        const elapsed = typeof data.elapsed_seconds === 'number' ? data.elapsed_seconds : elapsedRuntime
        elapsedRuntime = elapsed
        const incomingSessionId = typeof data.session_id === 'string' ? data.session_id : ''
        const incomingMeetingId = typeof data.meeting_id === 'string' ? data.meeting_id.trim() : ''
        set((prev) => {
          const isNewSession = Boolean(incomingSessionId && incomingSessionId !== prev.diarizationSessionId)
          const nextHidden = isNewSession ? false : prev.capsuleHidden
          return {
            activeId: incomingMeetingId || prev.activeId,
            recordState: nextState,
            nativeServerOwned: true,
            capsuleHidden: nextHidden,
            nativeCapsuleActive: hasDesktopNativeCapsule() ? !nextHidden : prev.nativeCapsuleActive,
            meetingCompleted: false,
            diarizationSessionId: incomingSessionId || prev.diarizationSessionId,
            activeVadEngine: typeof data.vad_engine === 'string' ? data.vad_engine : prev.activeVadEngine,
            activeCompanionName: typeof data.companion_name === 'string' ? data.companion_name : prev.activeCompanionName,
            elapsedSeconds: elapsed,
            durationSeconds: Math.max(prev.durationSeconds, elapsed),
            waveform: nextState === 'paused' ? ZERO_WAVE : prev.waveform,
          }
        })
        if (nextState === 'recording') {
          startAutoSummarizeTimer()
          startPeriodicAutoSaveTimer()
        }
        for (const n of notices) {
          if (n) notifications.show({ color: 'blue', message: n })
        }
      } else if (nextState === 'stopping') {
        set((prev) => ({
          recordState: 'stopping',
          waveform: ZERO_WAVE,
          nativeCapsuleActive: hasDesktopNativeCapsule() ? !prev.capsuleHidden : prev.nativeCapsuleActive,
        }))
      } else if (nextState === 'idle' && (completed || get().nativeServerOwned)) {
        const rawSegs = Array.isArray(data.segments)
          ? (data.segments as Array<{ id: string; start_sec?: number; text: string; speaker?: string; cluster_id?: string; profile_id?: string; track?: string; bookmarked?: boolean }>)
          : []
        if (rawSegs.length > 0 && get().segments.length < rawSegs.length) {
          set({
            segments: rawSegs.map((s) => ({
              id: s.id,
              timestamp: formatDurationClock(Math.max(0, Math.round(s.start_sec || 0))),
              seconds: Math.max(0, Math.round(s.start_sec || 0)),
              text: s.text,
              speaker: s.speaker || '',
              cluster_id: s.cluster_id,
              profile_id: s.profile_id,
              track: s.track,
              bookmarked: Boolean(s.bookmarked),
            })),
          })
        }
        set({ nativeServerOwned: false, nativeCapsuleActive: false, capsuleHidden: false })
        if (get().recordState !== 'idle') {
          finalizeCompletedRecording(liveTextRuntime)
        }
      }
    }
  },

  refreshSettings: async () => {
    try {
      const cfgRes = await api.getMeetingSettings()
      get().setSettings(cfgRes)
    } catch {
      // ignore transient refresh failure
    }
  },

  refreshR2t2Status: async () => {
    try {
      const status = await api.getLocalVoicePlugin()
      set({ r2t2Status: status })
      syncR2t2Polling(status)
      return status
    } catch {
      return null
    }
  },

  refreshVoiceprintStatus: async () => {
    if (typeof api.getVoiceprintPlugin !== 'function') return null
    try {
      const status = await api.getVoiceprintPlugin()
      set(() => {
        const hostCapable = canUseHostSystemAudio(status)
        const stored = readStoredCaptureMode()
        const nextMode: MeetingCaptureMode = hostCapable
          ? (stored ?? 'dual')
          : 'browser'
        return { voiceprintStatus: status, captureMode: nextMode }
      })
      syncVoiceprintPolling(status)
      return status
    } catch {
      return null
    }
  },

  toggleVoiceprint: async (enabled) => {
    set({ voiceprintLoading: true })
    try {
      const next = await api.setVoiceprintPlugin(enabled)
      set({ voiceprintStatus: next })
      syncVoiceprintPolling(next)
      if (next.state === 'ready') {
        void get().refreshSpeakerProfiles()
      }
      return next
    } finally {
      set({ voiceprintLoading: false })
    }
  },

  refreshSpeakerProfiles: async () => {
    if (typeof api.listSpeakerProfiles !== 'function') return []
    try {
      const res = await api.listSpeakerProfiles()
      const items = res.items || []
      set({ speakerProfiles: items })
      return items
    } catch {
      return []
    }
  },

  enrollSpeakerFromAudio: async (name, file) => {
    const profile = await api.enrollSpeakerProfileFromAudio(name.trim(), file, file.name)
    await get().refreshSpeakerProfiles()
    void get().refreshVoiceprintStatus()
    return profile
  },

  renameSpeakerProfile: async (id, name) => {
    const updated = await api.renameSpeakerProfile(id, name.trim())
    await get().refreshSpeakerProfiles()
    return updated
  },

  deleteSpeakerProfile: async (id) => {
    await api.deleteSpeakerProfile(id)
    set((prev) => ({
      speakerProfiles: prev.speakerProfiles.filter((p) => p.id !== id),
    }))
    void get().refreshVoiceprintStatus()
  },

  renameSpeakerInMeeting: async ({ segmentId, nextName, applyToAll, saveToVoiceprint }) => {
    const trimmed = nextName.trim()
    const cur = get()
    const target = cur.segments.find((s) => s.id === segmentId)
    if (!target) return

    const matchCluster = target.cluster_id || ''
    const matchOldSpeaker = (target.speaker || '').trim()

    let enrolledProfileId = target.profile_id || ''
    const enrollClusterId =
      applyToAll && matchCluster && matchCluster !== 'track:mic' ? matchCluster : undefined
    if (saveToVoiceprint && trimmed && cur.diarizationSessionId) {
      try {
        const saved = await api.enrollSpeakerProfileFromSession({
          name: trimmed,
          session_id: cur.diarizationSessionId,
          cluster_id: enrollClusterId,
          segment_id: target.id,
        })
        enrolledProfileId = saved.id
        void get().refreshSpeakerProfiles()
        void get().refreshVoiceprintStatus()
        notifications.show({
          color: 'teal',
          message: `已记住「${saved.name}」的声纹，本次及后续开会将自动识别`,
        })
      } catch (cause) {
        notifications.show({
          color: 'yellow',
          message: cause instanceof Error ? cause.message : '声纹入库失败，已仅更新当前发言人名称',
        })
      }
    }

    const isClearing = !trimmed
    const anonFallback = isClearing ? nextAnonymousSpeaker(cur.segments) : null
    const resolvedLabel = isClearing ? anonFallback!.label : trimmed
    const wsProfileId = isClearing ? (target.profile_id || undefined) : (enrolledProfileId || undefined)
    if (applyToAll && matchCluster) {
      clusterRenameOverrides.set(matchCluster, {
        speaker: resolvedLabel,
        profileId: isClearing ? undefined : enrolledProfileId || undefined,
        cleared: isClearing,
      })
    }
    if (isClearing && applyToAll && target.profile_id) {
      clusterRenameOverrides.set(`profile:${target.profile_id}`, {
        speaker: resolvedLabel,
        profileId: undefined,
        cleared: true,
      })
    }
    if (socket && socket.readyState === WebSocket.OPEN) {
      try {
        socket.send(
          JSON.stringify({
            type: 'rename_cluster',
            cluster_id: matchCluster || undefined,
            segment_id: target.id,
            speaker: trimmed,
            profile_id: wsProfileId,
            apply_to_all: applyToAll,
          }),
        )
      } catch {
        // ignore transient socket state
      }
    }

    set((prev) => {
      const nextSegs = prev.segments.map((seg) => {
        const isTarget = seg.id === segmentId
        const sameGroup =
          applyToAll &&
          ((target.profile_id && seg.profile_id === target.profile_id) ||
            (matchCluster && seg.cluster_id === matchCluster) ||
            (!matchCluster && matchOldSpeaker && (seg.speaker || '').trim() === matchOldSpeaker))
        if (!isTarget && !sameGroup) return seg
        if (isClearing) {
          manualSegmentRenames.set(seg.id, {
            speaker: resolvedLabel,
            profileId: undefined,
            cleared: true,
          })
          return {
            ...seg,
            speaker: resolvedLabel,
            cluster_id: anonFallback!.clusterId,
            profile_id: undefined,
          }
        }
        manualSegmentRenames.set(seg.id, {
          speaker: trimmed,
          profileId: enrolledProfileId || seg.profile_id || undefined,
        })
        const nextClusterId =
          !applyToAll && isTarget
            ? enrolledProfileId
              ? `profile:${enrolledProfileId}`
              : `manual:${seg.id}`
            : seg.cluster_id
        return {
          ...seg,
          speaker: trimmed,
          cluster_id: nextClusterId,
          profile_id: enrolledProfileId || seg.profile_id,
        }
      })

      // Keep participants line synced with real speaker names (skip generic labels; prune cleared orphan)
      let nextParticipants = prev.participantsText
      if (trimmed && !/^说话人\s*\d+$/.test(trimmed) && trimmed !== '我') {
        const list = parseParticipants(prev.participantsText)
        if (!list.includes(trimmed)) {
          nextParticipants = [...list, trimmed].join('、')
        }
      } else if (isClearing && matchOldSpeaker) {
        const stillExists = nextSegs.some((s) => (s.speaker || '').trim() === matchOldSpeaker)
        if (!stillExists) {
          const list = parseParticipants(prev.participantsText).filter((p) => p !== matchOldSpeaker)
          nextParticipants = list.join('、')
        }
      }
      return {
        segments: nextSegs,
        participantsText: nextParticipants,
        rawTranscript: segmentsToTranscript(nextSegs, prev.liveText, prev.liveStartSec),
      }
    })
    markDirty()
    writeCrashDraftSnapshot()
    scheduleDebouncedAutoSave()
  },

  batchReplaceSpeakerInMeeting: ({ matchSpeaker, matchClusterId, matchProfileId, nextName }) => {
    const trimmed = nextName.trim()
    const isClearing = !trimmed
    const cur = get()
    const anonFallback = isClearing ? nextAnonymousSpeaker(cur.segments) : null
    const resolvedLabel = isClearing ? anonFallback!.label : trimmed
    const matchOld = matchSpeaker.trim()
    const matchCluster = (matchClusterId || '').trim()
    const matchProfile = (matchProfileId || '').trim()

    if (matchCluster) {
      clusterRenameOverrides.set(matchCluster, {
        speaker: resolvedLabel,
        profileId: isClearing ? undefined : matchProfile || undefined,
        cleared: isClearing,
      })
    }
    if (matchProfile) {
      clusterRenameOverrides.set(`profile:${matchProfile}`, {
        speaker: resolvedLabel,
        profileId: isClearing ? undefined : matchProfile,
        cleared: isClearing,
      })
    }
    if (socket && socket.readyState === WebSocket.OPEN) {
      try {
        socket.send(
          JSON.stringify({
            type: 'rename_cluster',
            cluster_id: matchCluster || (matchProfile ? `profile:${matchProfile}` : undefined),
            speaker: trimmed,
            profile_id: matchProfile || undefined,
            apply_to_all: true,
          }),
        )
      } catch {
        // ignore transient socket state
      }
    }

    set((prev) => {
      const nextSegs = prev.segments.map((seg) => {
        const curSpk = (seg.speaker || '').trim()
        const hit =
          (matchProfile && seg.profile_id === matchProfile) ||
          (matchOld ? curSpk === matchOld : !curSpk) ||
          (matchCluster && seg.cluster_id === matchCluster)
        if (!hit) return seg
        if (isClearing) {
          manualSegmentRenames.set(seg.id, {
            speaker: resolvedLabel,
            profileId: undefined,
            cleared: true,
          })
          return {
            ...seg,
            speaker: resolvedLabel,
            cluster_id: anonFallback!.clusterId,
            profile_id: undefined,
          }
        }
        manualSegmentRenames.set(seg.id, {
          speaker: trimmed,
          profileId: seg.profile_id,
        })
        return {
          ...seg,
          speaker: trimmed,
          profile_id: trimmed === matchOld ? seg.profile_id : undefined,
        }
      })

      let nextParticipants = prev.participantsText
      const list = parseParticipants(prev.participantsText)
      let nextList = list
      if (matchOld && matchOld !== trimmed && !nextSegs.some((s) => (s.speaker || '').trim() === matchOld)) {
        nextList = nextList.filter((p) => p !== matchOld)
      }
      if (trimmed && !/^说话人\s*\d+$/.test(trimmed) && trimmed !== '我' && !nextList.includes(trimmed)) {
        nextList = [...nextList, trimmed]
      }
      nextParticipants = nextList.join('、')

      return {
        segments: nextSegs,
        participantsText: nextParticipants,
        rawTranscript: segmentsToTranscript(nextSegs, prev.liveText, prev.liveStartSec),
      }
    })
    markDirty()
    writeCrashDraftSnapshot()
    scheduleDebouncedAutoSave()
  },

  refreshDevices: async () => {
    if (typeof navigator === 'undefined' || !navigator.mediaDevices?.enumerateDevices) return
    try {
      const list = await navigator.mediaDevices.enumerateDevices()
      const inputs = list
        .filter((d) => d.kind === 'audioinput')
        .map((d, idx) => ({
          deviceId: d.deviceId || `mic-${idx}`,
          label: d.label || (idx === 0 ? '默认麦克风' : `麦克风 ${idx + 1}`),
        }))
      if (inputs.length > 0) {
        set({ devices: inputs })
      }
    } catch {
      // ignore permission-gated device list
    }
  },

  setSelectedDeviceId: (deviceId) => set({ selectedDeviceId: deviceId }),
  setSelectedCompanionId: (companionId) => {
    const clean = companionId.trim()
    writeStoredCompanionId(clean)
    set((prev) => {
      // When switching to a remote companion from browser-only mode, default to dual capture if supported.
      const nextMode: MeetingCaptureMode =
        clean && prev.captureMode === 'browser' && !readStoredCaptureMode()
          ? 'dual'
          : prev.captureMode
      return { selectedCompanionId: clean, captureMode: nextMode }
    })
  },
  setCaptureMode: (mode) => {
    writeStoredCaptureMode(mode)
    set({ captureMode: mode })
  },

  toggleR2t2: async (enabled) => {
    set({ r2t2Loading: true })
    try {
      const next = await api.setLocalVoicePlugin(enabled)
      set({ r2t2Status: next })
      syncR2t2Polling(next)
      return next
    } finally {
      set({ r2t2Loading: false })
    }
  },

  restartR2t2: async () => {
    set({ r2t2Loading: true })
    try {
      await api.setLocalVoicePlugin(false)
      const next = await api.setLocalVoicePlugin(true)
      set({ r2t2Status: next })
      syncR2t2Polling(next)
      return next
    } finally {
      set({ r2t2Loading: false })
    }
  },

  setTitle: (title) => {
    titleManuallyEdited = Boolean(title.trim())
    set({ title })
    scheduleDebouncedAutoSave()
  },
  setMeetingDate: (meetingDate) => {
    set({ meetingDate: meetingDate || todayDateString() })
    scheduleDebouncedAutoSave()
  },
  setParticipantsText: (participantsText) => {
    set({ participantsText })
    scheduleDebouncedAutoSave()
  },
  setWorkspaceLink: (projectKey, workspace) => {
    set({ projectKey, workspace })
    scheduleDebouncedAutoSave()
  },
  setMinutesMarkdown: (minutesMarkdown) => {
    set({ minutesMarkdown })
    scheduleDebouncedAutoSave()
  },
  setSettings: (next) => {
    set({ settings: next, nextSyncCountdown: next.auto_summarize_interval_sec || 30 })
    if (get().recordState === 'recording') {
      startAutoSummarizeTimer()
    }
  },

  startNewMeetingRecording: async () => {
    const cur = get()
    if (cur.recordState !== 'idle') return
    clearEditDebounceTimer()
    if (
      dirtyVersion > savedVersion &&
      (cur.segments.length > 0 || cur.summary.trim() || cur.minutesMarkdown.trim())
    ) {
      await cur.persistCurrentMeeting(undefined, true)
    }
    get().resetMeeting()
    await get().startRecording(0)
  },

  startRecording: async (initialElapsedSeconds = 0) => {
    ensureMeetingCapsuleActionListener()
    if (get().recordState !== 'idle') return
    // Finished meetings are immutable recordings — starting again always creates a brand-new meeting.
    if (get().meetingCompleted) {
      await get().startNewMeetingRecording()
      return
    }
    set({ recordState: 'starting', meetingCompleted: false, capsuleHidden: false })

    try {
      const captureMode = get().captureMode
      const selectedCompanionId = get().selectedCompanionId
      let activeCompanion = selectedCompanionId
        ? useAudioCompanionStore.getState().companions.find((c) => c.id === selectedCompanionId) || null
        : null
      if (selectedCompanionId && !activeCompanion) {
        const refreshed = await useAudioCompanionStore.getState().refresh()
        activeCompanion = refreshed.find((c) => c.id === selectedCompanionId) || null
        if (!activeCompanion) {
          throw new Error('选中的远程音频伴侣当前不在线，请先确认笔记本上的伴侣已运行，或切换回「本机设备」。')
        }
      }
      const useCompanionCapture = Boolean(activeCompanion)
      const useNativeCapture =
        !useCompanionCapture &&
        (captureMode === 'system' || captureMode === 'dual') &&
        canUseHostSystemAudio(get().voiceprintStatus)
      const skipBrowserMic = useCompanionCapture || useNativeCapture

      let nodeAnalyser: AnalyserNode | null = null
      let nodeProcessor: ScriptProcessorNode | null = null
      let ctx: AudioContext | null = null

      // Create & unlock AudioContext synchronously inside the user tap gesture (before any await)
      // so iOS Safari / Android Chrome PWAs never leave AudioContext suspended.
      if (!skipBrowserMic && typeof window !== 'undefined') {
        const AudioCtx =
          window.AudioContext ||
          (window as unknown as { webkitAudioContext?: typeof AudioContext }).webkitAudioContext
        if (AudioCtx) {
          ctx = new AudioCtx()
          audioCtx = ctx
          if (typeof ctx.resume === 'function' && ctx.state === 'suspended') {
            void ctx.resume().catch(() => {})
          }
        }
      }

      const status = await get().refreshR2t2Status()
      if (!status || status.state !== 'running') {
        throw new Error(
          status?.state === 'starting' || status?.state === 'installing'
            ? '本地语音转写引擎正在加载中，请稍候几秒再试'
            : '本地语音转写引擎未启动，请先在右上角配置面板中启用本地语音转写',
        )
      }

      if (!skipBrowserMic) {
        if (typeof navigator === 'undefined' || !navigator.mediaDevices?.getUserMedia) {
          throw new Error('当前环境不支持麦克风录音')
        }
        const selectedDeviceId = get().selectedDeviceId
        // Keep raw acoustic timbre in single-mic conference capture: browser AEC/AGC/NS
        // warps far-field vocal formants (hurting CAM++ speaker separation) and pumps
        // room noise floor between words (keeping Silero VAD stuck open).
        const audioConstraint: boolean | MediaTrackConstraints =
          selectedDeviceId && selectedDeviceId !== 'default'
            ? {
                deviceId: { ideal: selectedDeviceId },
                echoCancellation: false,
                autoGainControl: false,
                noiseSuppression: false,
              }
            : {
                echoCancellation: false,
                autoGainControl: false,
                noiseSuppression: false,
              }

        const media = await acquireMicrophoneStream(
          { audio: audioConstraint },
          { title: '星序 · 会议录音', subtitle: '录音转写中', paused: false },
        )
        mediaStream = media
        void get().refreshDevices()

        const AudioCtx =
          window.AudioContext ||
          (window as unknown as { webkitAudioContext?: typeof AudioContext }).webkitAudioContext
        if (!AudioCtx || typeof WebSocket === 'undefined') {
          throw new Error('当前运行环境不支持实时音频流')
        }
        if (!ctx) {
          ctx = new AudioCtx()
          audioCtx = ctx
        }
        if (typeof ctx.resume === 'function' && ctx.state === 'suspended') {
          await ctx.resume().catch(() => {})
        }
        const source = ctx.createMediaStreamSource(media)
        nodeAnalyser = ctx.createAnalyser()
        nodeAnalyser.fftSize = 64
        nodeAnalyser.smoothingTimeConstant = 0.72

        nodeProcessor = ctx.createScriptProcessor(4096, 1, 1)
        processor = nodeProcessor
        const mute = ctx.createGain()
        mute.gain.value = 0

        source.connect(nodeAnalyser)
        source.connect(nodeProcessor)
        nodeProcessor.connect(mute)
        mute.connect(ctx.destination)
      } else if (typeof WebSocket === 'undefined') {
        throw new Error('当前运行环境不支持实时音频流')
      }

      const wsMode = useCompanionCapture
        ? (captureMode === 'browser' ? 'mic' : captureMode)
        : (useNativeCapture ? captureMode : 'browser')

      // Prefer backend-owned native WASAPI / companion recording on desktop/local PC so
      // WebView2 reloads, frontend updates, or closing the main window to tray NEVER drop audio!
      if (skipBrowserMic && typeof api.startNativeRecording === 'function') {
        const nativeSnap = await api.startNativeRecording({
          mode: wsMode,
          companion_id: activeCompanion?.id || undefined,
          meeting_id: get().activeId || undefined,
          title: get().title || undefined,
          offset_sec: initialElapsedSeconds,
        })
        elapsedRuntime = nativeSnap.elapsed_seconds ?? initialElapsedSeconds
        liveTextRuntime = nativeSnap.live_text || ''
        serverVadActiveRuntime = Boolean(nativeSnap.vad_engine || nativeSnap.session_id)
        set({
          activeId: nativeSnap.meeting_id || get().activeId,
          recordState: nativeSnap.state === 'paused' ? 'paused' : 'recording',
          nativeServerOwned: true,
          meetingCompleted: false,
          diarizationSessionId: nativeSnap.session_id || get().diarizationSessionId,
          activeVadEngine: nativeSnap.vad_engine || '',
          activeCompanionName: nativeSnap.companion_name || activeCompanion?.name || '',
          elapsedSeconds: elapsedRuntime,
          durationSeconds: Math.max(get().durationSeconds, elapsedRuntime),
          liveText: liveTextRuntime,
          liveStartSec: initialElapsedSeconds,
        })
        for (const n of nativeSnap.notices || []) {
          if (n) notifications.show({ color: 'blue', message: n })
        }
        startAutoSummarizeTimer()
        startPeriodicAutoSaveTimer()
        void showNativeCapsuleIfAvailable()
        return
      }

      const wsToken = await resolveWsAuthToken().catch(() => null)
      const wsUrl = buildLocalVoiceStreamUrl(wsToken ?? undefined, {
        diarize: 1,
        mode: wsMode,
        offset_sec: initialElapsedSeconds,
        companion_id: activeCompanion?.id,
      })
      const ws = new WebSocket(wsUrl)
      ws.binaryType = 'arraybuffer'
      socket = ws
      set({ activeCompanionName: activeCompanion?.name || '' })

      elapsedRuntime = initialElapsedSeconds
      segStartSecRuntime = initialElapsedSeconds
      segSpeechSecRuntime = 0
      silenceMsRuntime = 0
      liveTextRuntime = ''
      pendingBookmarkRuntime = false
      pendingCommitMeta = []
      committingRuntime = false
      serverVadActiveRuntime = false
      clusterRenameOverrides = new Map()
      manualSegmentRenames = new Map()
      titleManuallyEdited = false

      set({
        elapsedSeconds: initialElapsedSeconds,
        durationSeconds: initialElapsedSeconds,
        liveText: '',
        liveStartSec: initialElapsedSeconds,
      })

      let ready = false

      if (nodeProcessor && ctx) {
        const capturedCtx = ctx
        nodeProcessor.onaudioprocess = (event) => {
          if (!ready || get().recordState !== 'recording' || ws.readyState !== WebSocket.OPEN) return
          const channel = event.inputBuffer.getChannelData(0)
          const pcm = downsampleToPcm16(channel, capturedCtx.sampleRate)
          if (pcm.byteLength > 0) {
            ws.send(pcm.buffer as ArrayBuffer)
          }

          // When server-side Silero/Adaptive VAD is active, backend owns utterance splitting.
          // Retain legacy client-side RMS fallback only if connected to a simple non-VAD server/mock.
          if (serverVadActiveRuntime) return

          let sumSq = 0
          for (let i = 0; i < channel.length; i += 4) {
            const v = channel[i]
            sumSq += v * v
          }
          const rms = Math.sqrt(sumSq / Math.max(1, channel.length / 4))
          const frameMs = (channel.length / capturedCtx.sampleRate) * 1000
          if (rms < 0.015) {
            silenceMsRuntime += frameMs
          } else {
            silenceMsRuntime = 0
          }
          segSpeechSecRuntime += frameMs / 1000

          if (
            !committingRuntime &&
            liveTextRuntime.trim().length > 0 &&
            ((silenceMsRuntime >= 1800 && segSpeechSecRuntime >= 6) || segSpeechSecRuntime >= 30)
          ) {
            sendCommitFrame(false)
          }
        }
      }

      await new Promise<void>((resolve, reject) => {
        ws.onerror = () => {
          if (!ready) {
            reject(new Error('无法连接本地语音转写服务'))
          } else if (get().recordState !== 'idle') {
            finalizeCompletedRecording(liveTextRuntime)
            notifications.show({ color: 'red', message: '本地语音转写连接中断，已自动保存当前内容' })
          }
        }
        ws.onclose = () => {
          if (!ready) {
            reject(new Error('本地语音转写连接已关闭'))
          } else {
            const st = get().recordState
            if (st === 'recording' || st === 'paused' || st === 'stopping') {
              finalizeCompletedRecording(liveTextRuntime)
            }
          }
        }
        ws.onmessage = (event) => {
          let msg: {
            type?: string
            text?: string
            message?: string
            session_id?: string
            vad_engine?: string
            segment_id?: string
            seconds?: number
            speaker?: string
            cluster_id?: string
            profile_id?: string
            track?: string
            bookmarked?: boolean
            rms?: number
            whispers?: NoosphereMeetingWhisper[]
            assignments?: Array<{
              segment_id: string
              cluster_id?: string
              speaker?: string
              profile_id?: string
            }>
          }
          try {
            msg = JSON.parse(String(event.data)) as typeof msg
          } catch {
            return
          }
          if (msg.type === 'ready') {
            ready = true
            serverVadActiveRuntime = Boolean(msg.vad_engine || msg.session_id)
            set({
              recordState: 'recording',
              meetingCompleted: false,
              diarizationSessionId: msg.session_id || get().diarizationSessionId,
              activeVadEngine: msg.vad_engine || '',
            })
            startAutoSummarizeTimer()
            startPeriodicAutoSaveTimer()
            void showNativeCapsuleIfAvailable()

            elapsedTimer = window.setInterval(() => {
              if (get().recordState === 'recording') {
                elapsedRuntime += 1
                set({ elapsedSeconds: elapsedRuntime, durationSeconds: elapsedRuntime })
                pushNativeCapsuleUpdate(true)
              }
            }, 1000)

            if (nodeAnalyser) {
              const analyserRef = nodeAnalyser
              const freqBins = new Uint8Array(analyserRef.frequencyBinCount)
              waveTimer = window.setInterval(() => {
                if (get().recordState !== 'recording') {
                  set({ waveform: ZERO_WAVE })
                  return
                }
                analyserRef.getByteFrequencyData(freqBins)
                const bars: number[] = []
                for (let i = 0; i < WAVE_BARS; i++) {
                  const idx = Math.min(freqBins.length - 1, Math.floor((i * freqBins.length) / WAVE_BARS))
                  const norm = Math.min(1, Math.max(0.14, freqBins[idx] / 210))
                  bars.push(norm)
                }
                set({ waveform: bars })
                pushNativeCapsuleUpdate(false)
              }, 65)
            }

            resolve()
          } else if (msg.type === 'notice' && msg.message) {
            notifications.show({ color: 'blue', message: msg.message })
          } else if (msg.type === 'level' && typeof msg.rms === 'number') {
            if (get().recordState === 'recording') {
              set({ waveform: rmsToWaveformBars(msg.rms) })
              pushNativeCapsuleUpdate(false)
            }
          } else if (msg.type === 'transcript' && typeof msg.text === 'string') {
            liveTextRuntime = msg.text
            set({
              liveText: msg.text,
              liveStartSec: typeof msg.seconds === 'number' ? msg.seconds : segStartSecRuntime,
            })
            pushNativeCapsuleUpdate(true)
          } else if (msg.type === 'segment' && typeof msg.text === 'string') {
            committingRuntime = false
            const meta = pendingCommitMeta.shift() || {
              seconds: typeof msg.seconds === 'number' ? msg.seconds : segStartSecRuntime,
              bookmarked: Boolean(msg.bookmarked),
            }
            const trimmed = msg.text.trim()
            if (trimmed) {
              const segSec = typeof msg.seconds === 'number' ? msg.seconds : meta.seconds
              const cid = msg.cluster_id || undefined
              let resolvedSpeaker = msg.speaker?.trim() || undefined
              let resolvedProfileId = msg.profile_id || undefined
              if (cid) {
                const override = clusterRenameOverrides.get(cid)
                if (override?.cleared) {
                  resolvedSpeaker = override.speaker || undefined
                  resolvedProfileId = undefined
                } else if (override && (!resolvedProfileId || resolvedProfileId === override.profileId)) {
                  resolvedSpeaker = override.speaker
                  resolvedProfileId = override.profileId || resolvedProfileId
                }
              }
              if (resolvedProfileId) {
                const profOverride = clusterRenameOverrides.get(`profile:${resolvedProfileId}`)
                if (profOverride?.cleared) {
                  resolvedSpeaker = profOverride.speaker || undefined
                  resolvedProfileId = undefined
                }
              }
              const seg: MeetingTranscriptSegment = {
                id: msg.segment_id || `seg_${Date.now()}_${Math.random().toString(36).slice(2, 6)}`,
                timestamp: formatDurationClock(segSec),
                seconds: segSec,
                speaker: resolvedSpeaker,
                cluster_id: cid,
                profile_id: resolvedProfileId,
                track: msg.track || undefined,
                text: trimmed,
                kind: 'speech',
                bookmarked: Boolean(msg.bookmarked || meta.bookmarked),
              }
              liveTextRuntime = ''
              segStartSecRuntime = elapsedRuntime
              set((prev) => ({
                segments: [...prev.segments, seg],
                liveText: '',
                diarizationSessionId: msg.session_id || prev.diarizationSessionId,
              }))
              markDirty()
              writeCrashDraftSnapshot()
              if (!get().activeId) {
                void get().persistCurrentMeeting(undefined, true)
              }
            }
          } else if (msg.type === 'whisper' && Array.isArray(msg.whispers) && msg.whispers.length > 0) {
            const incoming = msg.whispers
            set((prev) => {
              const existingIds = new Set(prev.noosphereWhispers.map((w) => w.id))
              const fresh = incoming.filter((w) => w.id && !existingIds.has(w.id))
              if (fresh.length === 0) return prev
              return {
                noosphereWhispers: [...fresh, ...prev.noosphereWhispers].slice(0, 20),
              }
            })
            const redline = incoming.find((w) => w.kind === 'redline_alert')
            if (redline) {
              notifications.show({
                color: 'orange',
                title: `识海提示 · ${redline.headline}`,
                message: redline.detail,
                autoClose: 6000,
              })
            }
          } else if (msg.type === 'speakers_refined' && Array.isArray(msg.assignments)) {
            const byId = new Map(msg.assignments.map((a) => [a.segment_id, a]))
            set((prev) => {
              const nextSegs = prev.segments.map((seg) => {
                const manual = manualSegmentRenames.get(seg.id)
                const hit = byId.get(seg.id)
                if (manual) {
                  if (manual.cleared) {
                    // Preserve anonymous 说话人 N (preferring backend AHC anonymous label if it didn't re-attach an excluded profile)
                    const refinedAnon = hit && !hit.profile_id && hit.speaker ? hit.speaker : manual.speaker
                    return {
                      ...seg,
                      speaker: refinedAnon,
                      profile_id: undefined,
                      cluster_id: hit && !hit.profile_id && hit.cluster_id ? hit.cluster_id : seg.cluster_id,
                    }
                  }
                  return {
                    ...seg,
                    speaker: manual.speaker,
                    profile_id: manual.profileId || hit?.profile_id || seg.profile_id,
                    cluster_id: manual.profileId ? `profile:${manual.profileId}` : hit?.cluster_id || seg.cluster_id,
                  }
                }
                if (!hit) return seg
                const nextCid = hit.cluster_id || seg.cluster_id
                const clusterOverride =
                  (nextCid ? clusterRenameOverrides.get(nextCid) : undefined) ||
                  (hit.profile_id ? clusterRenameOverrides.get(`profile:${hit.profile_id}`) : undefined)
                if (clusterOverride?.cleared) {
                  return {
                    ...seg,
                    speaker: clusterOverride.speaker,
                    cluster_id: seg.cluster_id,
                    profile_id: undefined,
                  }
                }
                if (clusterOverride && (!hit.profile_id || hit.profile_id === clusterOverride.profileId)) {
                  return {
                    ...seg,
                    speaker: clusterOverride.speaker,
                    cluster_id: nextCid,
                    profile_id: clusterOverride.profileId || hit.profile_id || seg.profile_id,
                  }
                }
                return {
                  ...seg,
                  speaker: hit.speaker || seg.speaker,
                  cluster_id: nextCid,
                  profile_id: hit.profile_id || seg.profile_id,
                }
              })
              return {
                segments: nextSegs,
                rawTranscript: segmentsToTranscript(nextSegs, prev.liveText, prev.liveStartSec),
                diarizationSessionId: msg.session_id || prev.diarizationSessionId,
              }
            })
            markDirty()
            writeCrashDraftSnapshot()
          } else if (msg.type === 'done') {
            finalizeCompletedRecording(msg.text || liveTextRuntime || '')
          } else if (msg.type === 'error') {
            const errMsg = msg.message || '本地语音转写失败'
            if (!ready) {
              clearMediaRuntime()
              closeSocketRuntime()
              set({ recordState: 'idle', waveform: ZERO_WAVE })
              hideNativeCapsule()
              reject(new Error(errMsg))
            } else {
              finalizeCompletedRecording(liveTextRuntime)
              notifications.show({ color: 'red', message: `${errMsg}（已自动保存已有转写）` })
            }
          }
        }
      })
    } catch (cause) {
      clearMediaRuntime()
      closeSocketRuntime()
      set({ recordState: 'idle', waveform: ZERO_WAVE })
      hideNativeCapsule()
      const errName = cause instanceof DOMException ? cause.name : ''
      const msg =
        errName === 'NotAllowedError'
          ? '麦克风权限被拒绝，请在系统/浏览器设置中允许麦克风访问'
          : errName === 'NotFoundError' || errName === 'DevicesNotFoundError'
            ? '未检测到可用的麦克风设备，请接入麦克风或切换为「仅系统声音」模式录制'
            : errName === 'NotReadableError'
              ? '麦克风正被其他程序占用或无法打开，请检查设备状态后重试'
              : cause instanceof Error
                ? cause.message
                : '无法启动实时录制'
      notifications.show({ color: 'red', message: msg })
    }
  },

  pauseRecording: () => {
    if (get().recordState !== 'recording') return
    if (get().nativeServerOwned && typeof api.controlNativeRecording === 'function') {
      void api.controlNativeRecording('pause').catch(() => {})
    } else if (liveTextRuntime.trim()) {
      sendCommitFrame(false)
    }
    if (autoSummarizeTimer !== null) {
      window.clearInterval(autoSummarizeTimer)
      autoSummarizeTimer = null
    }
    set({ recordState: 'paused', waveform: ZERO_WAVE })
    pushNativeCapsuleUpdate(true)
    void get().persistCurrentMeeting(undefined, true)
  },

  resumeRecording: () => {
    if (get().recordState !== 'paused') return
    if (get().nativeServerOwned && typeof api.controlNativeRecording === 'function') {
      void api.controlNativeRecording('resume').catch(() => {})
    }
    if (audioCtx && typeof audioCtx.resume === 'function' && audioCtx.state === 'suspended') {
      void audioCtx.resume().catch(() => {})
    }
    segStartSecRuntime = elapsedRuntime
    segSpeechSecRuntime = 0
    silenceMsRuntime = 0
    set({ recordState: 'recording' })
    startAutoSummarizeTimer()
    pushNativeCapsuleUpdate(true)
  },

  bookmarkNow: () => {
    const st = get().recordState
    if (st !== 'recording' && st !== 'paused') return false
    if (get().nativeServerOwned && typeof api.controlNativeRecording === 'function') {
      void api.controlNativeRecording('bookmark').catch(() => {})
      return true
    }
    if (liveTextRuntime.trim()) {
      sendCommitFrame(true)
      return true
    }
    pendingBookmarkRuntime = true
    return false
  },

  stopRecording: () => {
    const st = get().recordState
    if (st !== 'recording' && st !== 'paused') return
    const wasNativeServer = get().nativeServerOwned
    set({ recordState: 'stopping', waveform: ZERO_WAVE })
    pushNativeCapsuleUpdate(true)
    clearMediaRuntime()
    if (wasNativeServer && typeof api.controlNativeRecording === 'function') {
      void api.controlNativeRecording('stop')
        .then((finalSnap) => {
          get().handleNativeRecordingEvent('audio.native_recording.state', finalSnap as unknown as Record<string, unknown>)
        })
        .catch(() => {
          set({ nativeServerOwned: false })
          finalizeCompletedRecording(liveTextRuntime)
        })
      return
    }
    if (socket && socket.readyState === WebSocket.OPEN) {
      socket.send(JSON.stringify({ type: 'stop' }))
    } else {
      finalizeCompletedRecording(liveTextRuntime)
    }
  },

  openFloatingCapsule: async () => {
    const st = get().recordState
    if (st === 'idle') return
    set({ capsuleHidden: false })
    const shownNative = await showNativeCapsuleIfAvailable({ force: true })
    if (!shownNative) {
      set({ inAppCapsuleForced: true, capsuleHidden: false })
    }
  },

  hideFloatingCapsule: () => {
    hideNativeCapsule({ keepHidden: true })
  },

  dismissInAppCapsule: () => set({ inAppCapsuleForced: false }),

  triggerQuickMeetingRecording: async () => {
    ensureMeetingCapsuleActionListener()
    const now = Date.now()
    if (quickRecordInFlight || now - lastQuickRecordAt < 400) return
    quickRecordInFlight = true
    lastQuickRecordAt = now
    try {
      const cur = get()
      if (cur.recordState !== 'idle') {
        const wasHidden = cur.capsuleHidden
        await cur.openFloatingCapsule()
        notifications.show({
          color: 'teal',
          message: wasHidden ? '会议录音正在进行中，已重新显示悬浮胶囊' : '会议录音正在进行中',
        })
        return
      }

      const hydrateTasks: Array<Promise<unknown>> = []
      if (!cur.hydrated) {
        hydrateTasks.push(cur.loadInitial())
      }
      if (!cur.voiceprintStatus) {
        hydrateTasks.push(cur.refreshVoiceprintStatus())
      }
      if (hydrateTasks.length > 0) {
        await Promise.all(hydrateTasks)
      }

      const latest = get()
      if (latest.recordState !== 'idle') return

      const shouldStartFresh =
        latest.meetingCompleted ||
        Boolean(latest.activeId) ||
        latest.segments.length > 0 ||
        Boolean(latest.summary.trim()) ||
        Boolean(latest.minutesMarkdown.trim())

      if (shouldStartFresh) {
        await latest.startNewMeetingRecording()
      } else {
        await latest.startRecording(0)
      }

      const after = get()
      if (after.recordState === 'recording' || after.recordState === 'starting') {
        if (!after.nativeCapsuleActive) {
          set({ capsuleHidden: false })
        }
        notifications.show({
          color: 'teal',
          message: '已开始会议录音',
        })
      }
    } finally {
      quickRecordInFlight = false
    }
  },

  persistCurrentMeeting: async (overrides, silent = true) => {
    // Serialize concurrent saves so initial save assigns activeId before follow-up saves run (zero duplicates)
    if (saveInFlight) {
      if (!overrides) {
        pendingSaveRequested = true
        return saveInFlight
      }
      await saveInFlight.catch(() => null)
    }

    const runSave = async (): Promise<MeetingRecord | null> => {
      const cur = get()
      const versionAtStart = dirtyVersion
      const finalSegments = overrides?.segments ?? cur.segments
      const finalTitle = (overrides?.title ?? cur.title).trim() || `会议纪要 ${cur.meetingDate}`
      const computedTranscript = segmentsToTranscript(finalSegments, cur.liveText, cur.liveStartSec)
      const fullTranscript = overrides?.transcript ?? (computedTranscript || cur.rawTranscript)

      set({ saving: true, autoSaveState: 'saving' })
      try {
        const resolvedCompleted =
          overrides?.completed !== undefined
            ? overrides.completed
            : cur.meetingCompleted && !cur.finalizingSummary && cur.recordState === 'idle'
        const saved = await api.saveMeeting({
          id: (overrides?.id ?? cur.activeId) || undefined,
          title: finalTitle,
          meeting_date: cur.meetingDate,
          duration_seconds: overrides?.duration_seconds ?? cur.durationSeconds,
          participants: parseParticipants(cur.participantsText),
          project_key: (overrides?.project_key ?? cur.projectKey) || undefined,
          workspace: (overrides?.workspace ?? cur.workspace) || undefined,
          transcript: fullTranscript,
          segments: finalSegments,
          minutes_markdown: overrides?.minutes_markdown ?? cur.minutesMarkdown,
          summary: overrides?.summary ?? cur.summary,
          topics: overrides?.topics ?? cur.topics,
          decisions: overrides?.decisions ?? cur.decisions,
          risks: overrides?.risks ?? cur.risks,
          action_items: overrides?.action_items ?? cur.actionItems,
          attachments: overrides?.attachments ?? cur.attachments,
          model: overrides?.model ?? cur.modelName,
          completed: resolvedCompleted,
        })
        savedVersion = Math.max(savedVersion, versionAtStart)
        lastSavedTranscriptChars = fullTranscript.trim().length
        set((prev) => ({
          activeId: saved.id,
          title: prev.title.trim() ? prev.title : saved.title,
          rawTranscript: fullTranscript,
          actionItems: saved.action_items || prev.actionItems,
          attachments: saved.attachments ?? prev.attachments,
          savedMeetings: [saved, ...prev.savedMeetings.filter((m) => m.id !== saved.id)],
          autoSaveState: 'saved',
          lastSavedAt: nowClockString(),
        }))
        clearCrashDraftSnapshot()
        notifyMeetingsChanged()
        if (!silent) {
          notifications.show({ color: 'teal', message: '已保存会议纪要与行动项' })
        }
        return saved
      } catch (cause) {
        set({ autoSaveState: 'error' })
        if (!silent) {
          notifications.show({
            color: 'red',
            message: cause instanceof Error ? cause.message : '保存会议失败',
          })
        }
        return null
      } finally {
        set({ saving: false })
      }
    }

    const promise = runSave()
    saveInFlight = promise
    const result = await promise
    if (saveInFlight === promise) {
      saveInFlight = null
    }
    if (pendingSaveRequested) {
      pendingSaveRequested = false
      return get().persistCurrentMeeting(undefined, true)
    }
    return result
  },

  runSummarize: async (opts) => {
    if (summarizingLock) {
      if (opts?.isFinalFull) {
        pendingFinalFullSummary = true
      }
      return
    }
    const cur = get()
    const segs = opts?.extraSegments ?? cur.segments
    const fullTranscript = (
      segmentsToTranscript(segs, cur.liveText, cur.liveStartSec) || cur.rawTranscript
    ).trim()
    if (!fullTranscript) {
      if (opts?.isFinalFull) {
        pendingFinalFullSummary = false
        set({ finalizingSummary: false })
      }
      return
    }

    const isFinalFull = Boolean(opts?.isFinalFull)
    const isIncremental = Boolean(
      !isFinalFull && opts?.incremental && (cur.summary || cur.topics.length > 0),
    )
    const newSegs = segs.slice(lastSummarizedSegCount)
    const newChunk = segmentsToTranscript(newSegs, cur.liveText, cur.liveStartSec).trim()

    if (isFinalFull) {
      pendingFinalFullSummary = false
    }

    summarizingLock = true
    set({ summarizing: true, ...(isFinalFull ? { finalizingSummary: true } : {}) })
    try {
      const allowAutoTitle = !titleManuallyEdited || isAutoGeneratedTitle(cur.title, cur.meetingDate)
      const resp = await api.summarizeMeeting({
        title: allowAutoTitle ? undefined : cur.title.trim(),
        meeting_date: cur.meetingDate,
        participants: parseParticipants(cur.participantsText),
        transcript: fullTranscript,
        summary_style: cur.settings.summary_style,
        incremental: isIncremental,
        new_transcript: isIncremental ? newChunk : undefined,
        previous_summary: isIncremental ? cur.summary : undefined,
        previous_topics: isIncremental ? cur.topics : undefined,
        previous_decisions: isIncremental ? cur.decisions : undefined,
        previous_risks: isIncremental ? cur.risks : undefined,
        previous_action_items: cur.actionItems,
      })
      const latestAfter = get()
      if (resp.skipped_noop) {
        if (!resp.retry_needed) {
          lastSummarizedChars = fullTranscript.length
          lastSummarizedSegCount = segs.length
        }
        set({
          rawTranscript: fullTranscript,
          lastSyncedAt: formatDurationClock(latestAfter.durationSeconds),
        })
        return
      }
      lastSummarizedChars = fullTranscript.length
      lastSummarizedSegCount = segs.length
      const nextTitle =
        (!titleManuallyEdited || isAutoGeneratedTitle(latestAfter.title, latestAfter.meetingDate)) && resp.title
          ? resp.title
          : latestAfter.title
      const nextSummary = resp.summary?.trim() ? resp.summary : latestAfter.summary
      const nextTopics =
        isIncremental && (!resp.topics || resp.topics.length === 0) && latestAfter.topics.length > 0
          ? latestAfter.topics
          : resp.topics || []
      const nextDecisions =
        isIncremental && (!resp.decisions || resp.decisions.length === 0) && latestAfter.decisions.length > 0
          ? latestAfter.decisions
          : resp.decisions || []
      const nextRisks =
        isIncremental && (!resp.risks || resp.risks.length === 0) && latestAfter.risks.length > 0
          ? latestAfter.risks
          : resp.risks || []
      const nextActionItems =
        isIncremental && (!resp.action_items || resp.action_items.length === 0) && latestAfter.actionItems.length > 0
          ? latestAfter.actionItems
          : resp.action_items || []
      const nextMinutes = resp.minutes_markdown?.trim()
        ? resp.minutes_markdown
        : latestAfter.minutesMarkdown
      set({
        title: nextTitle,
        rawTranscript: fullTranscript,
        summary: nextSummary,
        topics: nextTopics,
        decisions: nextDecisions,
        risks: nextRisks,
        actionItems: nextActionItems,
        minutesMarkdown: nextMinutes,
        modelName: resp.model || latestAfter.modelName,
        lastSyncedAt: formatDurationClock(latestAfter.durationSeconds),
      })
      markDirty()

      if (opts?.autoSave || isFinalFull) {
        await get().persistCurrentMeeting(
          {
            title: nextTitle,
            segments: segs,
            transcript: fullTranscript,
            summary: nextSummary,
            topics: nextTopics,
            decisions: nextDecisions,
            risks: nextRisks,
            action_items: nextActionItems,
            minutes_markdown: nextMinutes,
            model: resp.model || latestAfter.modelName,
            completed: isFinalFull ? true : latestAfter.meetingCompleted && latestAfter.recordState === 'idle',
          },
          true,
        )
      }
      if (isFinalFull) {
        notifications.show({ color: 'teal', message: '录音已自动保存并完成整体总结' })
      }
    } catch (cause) {
      if (isFinalFull) {
        notifications.show({
          color: 'yellow',
          message: `录音原文已自动保存，整体总结失败：${cause instanceof Error ? cause.message : '请稍后重试'}`,
        })
      } else if (!opts?.silentError) {
        notifications.show({
          color: 'red',
          message: cause instanceof Error ? cause.message : '生成会议纪要失败',
        })
      }
    } finally {
      summarizingLock = false
      const needFollowUpFinal = pendingFinalFullSummary
      set({ summarizing: false, finalizingSummary: needFollowUpFinal })
      if (needFollowUpFinal) {
        void get().runSummarize({ incremental: false, autoSave: true, isFinalFull: true })
      }
    }
  },

  resetMeeting: () => {
    const st = get().recordState
    if (st === 'recording' || st === 'paused') {
      get().stopRecording()
    }
    clearEditDebounceTimer()
    pendingFinalFullSummary = false
    lastSummarizedChars = 0
    lastSummarizedSegCount = 0
    lastSavedTranscriptChars = 0
    dirtyVersion = 0
    savedVersion = 0
    clusterRenameOverrides = new Map()
    manualSegmentRenames = new Map()
    titleManuallyEdited = false
    set({
      activeId: '',
      title: '',
      meetingDate: todayDateString(),
      participantsText: '',
      projectKey: '',
      workspace: '',
      durationSeconds: 0,
      segments: [],
      rawTranscript: '',
      liveText: '',
      liveStartSec: 0,
      summary: '',
      topics: [],
      decisions: [],
      risks: [],
      actionItems: [],
      attachments: [],
      uploadingAttachments: false,
      minutesMarkdown: '',
      modelName: '',
      meetingCompleted: false,
      finalizingSummary: false,
      lastSyncedAt: '',
      autoSaveState: 'idle',
      lastSavedAt: '',
    })
  },

  openMeetingRecord: (rec) => {
    const st = get().recordState
    if (st === 'recording' || st === 'paused' || st === 'starting' || st === 'stopping') {
      notifications.show({ color: 'yellow', message: '请先结束当前录制再切换历史会议' })
      return false
    }
    clearEditDebounceTimer()
    const loadedSegs =
      rec.segments && rec.segments.length > 0
        ? rec.segments
        : rec.transcript
          ? transcriptToSegments(rec.transcript)
          : []
    const fullText = rec.transcript || segmentsToTranscript(loadedSegs, '', 0)
    lastSummarizedChars = fullText.length
    lastSummarizedSegCount = loadedSegs.length
    lastSavedTranscriptChars = fullText.trim().length
    dirtyVersion = 0
    savedVersion = 0
    clusterRenameOverrides = new Map()
    manualSegmentRenames = new Map()
    titleManuallyEdited = false
    set({
      activeId: rec.id,
      title: rec.title,
      meetingDate: rec.meeting_date || todayDateString(),
      participantsText: (rec.participants || []).join('、'),
      projectKey: rec.project_key || '',
      workspace: rec.workspace || '',
      durationSeconds: rec.duration_seconds || 0,
      segments: loadedSegs,
      rawTranscript: fullText,
      liveText: '',
      summary: rec.summary || '',
      topics: rec.topics || [],
      decisions: rec.decisions || [],
      risks: rec.risks || [],
      actionItems: rec.action_items || [],
      attachments: rec.attachments || [],
      uploadingAttachments: false,
      minutesMarkdown: rec.minutes_markdown || '',
      modelName: rec.model || '',
      meetingCompleted: true,
      finalizingSummary: false,
      lastSyncedAt: '',
      autoSaveState: 'saved',
      lastSavedAt: '',
    })
    return true
  },

  deleteMeeting: async (id) => {
    try {
      await api.deleteMeeting(id)
      set((prev) => ({ savedMeetings: prev.savedMeetings.filter((item) => item.id !== id) }))
      if (get().activeId === id) {
        get().resetMeeting()
      }
      notifyMeetingsChanged()
    } catch (cause) {
      notifications.show({ color: 'red', message: cause instanceof Error ? cause.message : '删除失败' })
    }
  },

  uploadAudio: async (file) => {
    if (get().meetingCompleted) {
      get().resetMeeting()
    }
    set({ transcribingFile: true })
    try {
      let importedSegs: MeetingTranscriptSegment[] = []
      let sessionId = ''
      let durationSec = 0

      if (typeof api.transcribeMeetingAudio === 'function') {
        try {
          const diarized = await api.transcribeMeetingAudio(file, file.name)
          if (Array.isArray(diarized.segments) && diarized.segments.length > 0) {
            importedSegs = diarized.segments
            sessionId = diarized.session_id || ''
            durationSec = diarized.duration_seconds || 0
          } else if (diarized.text?.trim()) {
            importedSegs = transcriptToSegments(diarized.text.trim())
            sessionId = diarized.session_id || ''
          }
        } catch {
          // Fall back cleanly to legacy single-shot audio transcription (e.g. cloud Whisper or mock)
        }
      }

      if (importedSegs.length === 0) {
        const res = await api.transcribeAudioFile(file, file.name)
        const text = (res.text || '').trim()
        if (!text) {
          notifications.show({ color: 'yellow', message: '未识别到有效语音内容' })
          return
        }
        importedSegs = transcriptToSegments(text)
      }

      const cur = get()
      const merged = [...cur.segments, ...importedSegs]
      const fullText = segmentsToTranscript(merged, '', 0)
      set({
        segments: merged,
        rawTranscript: fullText,
        durationSeconds: durationSec || cur.durationSeconds,
        diarizationSessionId: sessionId || cur.diarizationSessionId,
        meetingCompleted: true,
        title: cur.title.trim() ? cur.title : file.name.replace(/\.[^.]+$/, ''),
      })
      markDirty()
      await get().persistCurrentMeeting({ completed: false }, true)
      notifications.show({
        color: 'teal',
        message: `录音已切分 ${importedSegs.length} 段并完成转写，正在整体总结…`,
      })
      await get().runSummarize({ incremental: false, autoSave: true, isFinalFull: true, extraSegments: merged })
    } catch (cause) {
      notifications.show({ color: 'red', message: cause instanceof Error ? cause.message : '音频转写失败' })
    } finally {
      set({ transcribingFile: false })
    }
  },

  insertQuickNote: (text) => {
    const txt = text.trim()
    if (!txt) return
    const cur = get()
    const sec =
      cur.recordState === 'recording' || cur.recordState === 'paused'
        ? cur.elapsedSeconds
        : cur.durationSeconds
    const noteSeg: MeetingTranscriptSegment = {
      id: `note_${Date.now()}`,
      timestamp: formatDurationClock(sec),
      seconds: sec,
      text: txt,
      kind: 'note',
      bookmarked: true,
    }
    set((prev) => ({ segments: [...prev.segments, noteSeg] }))
    scheduleDebouncedAutoSave()
  },

  commitPastedTranscript: async (raw) => {
    const txt = raw.trim()
    if (!txt) return
    const imported = transcriptToSegments(txt)
    set({ segments: imported, rawTranscript: txt, meetingCompleted: true })
    markDirty()
    await get().persistCurrentMeeting({ completed: false }, true)
    await get().runSummarize({ incremental: false, autoSave: true, isFinalFull: true, extraSegments: imported })
  },

  toggleBookmarkSegment: (segId) => {
    set((prev) => ({
      segments: prev.segments.map((s) => (s.id === segId ? { ...s, bookmarked: !s.bookmarked } : s)),
    }))
    scheduleDebouncedAutoSave()
  },

  updateSegment: (segId, patch) => {
    set((prev) => {
      const nextSegs = prev.segments.map((s) =>
        s.id === segId
          ? {
              ...s,
              ...(patch.text !== undefined ? { text: patch.text } : {}),
              ...(patch.speaker !== undefined ? { speaker: patch.speaker.trim() || undefined } : {}),
            }
          : s,
      )
      return {
        segments: nextSegs,
        rawTranscript: segmentsToTranscript(nextSegs, prev.liveText, prev.liveStartSec),
      }
    })
    scheduleDebouncedAutoSave()
  },

  toggleActionDone: async (item) => {
    const nextStatus = item.status === 'done' ? 'open' : 'done'
    const activeId = get().activeId
    set((prev) => ({
      actionItems: prev.actionItems.map((a) => (a.id === item.id ? { ...a, status: nextStatus } : a)),
    }))
    if (activeId && item.id) {
      try {
        await api.patchMeetingActionItem({ meeting_id: activeId, item_id: item.id, status: nextStatus })
        set((prev) => ({
          savedMeetings: prev.savedMeetings.map((m) =>
            m.id === activeId
              ? {
                  ...m,
                  action_items: m.action_items.map((a) =>
                    a.id === item.id ? { ...a, status: nextStatus } : a,
                  ),
                }
              : m,
          ),
        }))
        notifyMeetingsChanged()
      } catch {
        scheduleDebouncedAutoSave()
      }
    } else {
      scheduleDebouncedAutoSave()
    }
  },

  toggleActionTrackInInbox: async (item) => {
    const currentlyTracked = item.track_in_inbox !== false && item.ownership !== 'others'
    const nextTrack = !currentlyTracked
    const nextOwnership: 'mine' | 'others' = nextTrack ? 'mine' : 'others'
    const activeId = get().activeId
    set((prev) => ({
      actionItems: prev.actionItems.map((a) =>
        a.id === item.id ? { ...a, track_in_inbox: nextTrack, ownership: nextOwnership } : a,
      ),
    }))
    if (activeId && item.id) {
      try {
        await api.patchMeetingActionItem({
          meeting_id: activeId,
          item_id: item.id,
          track_in_inbox: nextTrack,
          ownership: nextOwnership,
        })
        set((prev) => ({
          savedMeetings: prev.savedMeetings.map((m) =>
            m.id === activeId
              ? {
                  ...m,
                  action_items: m.action_items.map((a) =>
                    a.id === item.id ? { ...a, track_in_inbox: nextTrack, ownership: nextOwnership } : a,
                  ),
                }
              : m,
          ),
        }))
        notifyMeetingsChanged()
      } catch {
        scheduleDebouncedAutoSave()
      }
    } else {
      scheduleDebouncedAutoSave()
    }
  },

  updateActionItem: async (item, patch) => {
    const activeId = get().activeId
    const nextText = patch.text !== undefined ? patch.text.trim() || item.text : item.text
    const nextOwner = patch.owner !== undefined ? patch.owner.trim() : item.owner
    const nextDue = patch.due_date !== undefined ? patch.due_date.trim() : item.due_date
    const nextPriority = patch.priority !== undefined ? patch.priority : item.priority
    set((prev) => ({
      actionItems: prev.actionItems.map((a) =>
        a.id === item.id
          ? { ...a, text: nextText, owner: nextOwner, due_date: nextDue, priority: nextPriority }
          : a,
      ),
    }))
    if (activeId && item.id) {
      try {
        await api.patchMeetingActionItem({
          meeting_id: activeId,
          item_id: item.id,
          text: nextText,
          owner: nextOwner,
          due_date: nextDue,
          priority:
            nextPriority === 'high' || nextPriority === 'medium' || nextPriority === 'low'
              ? nextPriority
              : undefined,
        })
        set((prev) => ({
          savedMeetings: prev.savedMeetings.map((m) =>
            m.id === activeId
              ? {
                  ...m,
                  action_items: m.action_items.map((a) =>
                    a.id === item.id
                      ? { ...a, text: nextText, owner: nextOwner, due_date: nextDue, priority: nextPriority }
                      : a,
                  ),
                }
              : m,
          ),
        }))
        notifyMeetingsChanged()
      } catch {
        scheduleDebouncedAutoSave()
      }
    } else {
      scheduleDebouncedAutoSave()
    }
  },

  addActionItem: (text, owner, dueDate) => {
    const txt = text.trim()
    if (!txt) return
    const cur = get()
    set((prev) => ({
      actionItems: [
        ...prev.actionItems,
        {
          id: `act_${Date.now()}_${Math.random().toString(36).slice(2, 5)}`,
          meeting_id: cur.activeId,
          meeting_title: cur.title || `会议纪要 ${cur.meetingDate}`,
          text: txt,
          owner: owner.trim(),
          due_date: dueDate.trim(),
          priority: 'medium',
          status: 'open',
          ownership: 'mine',
          track_in_inbox: true,
        },
      ],
    }))
    scheduleDebouncedAutoSave()
  },

  removeActionItem: (id) => {
    set((prev) => ({ actionItems: prev.actionItems.filter((a) => a.id !== id) }))
    scheduleDebouncedAutoSave()
  },

  uploadMeetingAttachments: async (files) => {
    if (!files || files.length === 0) return
    set({ uploadingAttachments: true })
    const added: MeetingAttachment[] = []
    const failures: string[] = []
    try {
      for (const rawFile of files) {
        try {
          const uploadFile =
            rawFile.name && rawFile.name.trim()
              ? rawFile
              : new File([rawFile], `clipboard-${Date.now()}.png`, { type: rawFile.type || 'image/png' })
          const uploaded = await api.uploadAttachment(uploadFile)
          if (uploaded?.id && uploaded?.url) {
            added.push({
              id: uploaded.id,
              name: uploaded.name || uploadFile.name,
              media_type: uploaded.media_type || uploadFile.type || 'application/octet-stream',
              url: uploaded.url,
              size_bytes: uploadFile.size,
              created_at: new Date().toISOString(),
            })
          }
        } catch (err) {
          failures.push(`${rawFile.name || '文件'}: ${err instanceof Error ? err.message : '上传失败'}`)
        }
      }
      if (added.length > 0) {
        set((prev) => {
          const seen = new Set(prev.attachments.map((a) => a.id))
          const next = [...prev.attachments]
          for (const item of added) {
            if (!seen.has(item.id)) {
              seen.add(item.id)
              next.push(item)
            }
          }
          return { attachments: next }
        })
        writeCrashDraftSnapshot()
        if (get().activeId) {
          void get().persistCurrentMeeting(undefined, true)
        } else {
          scheduleDebouncedAutoSave()
        }
        notifications.show({
          color: 'teal',
          message: `已添加 ${added.length} 个会议附件`,
        })
      }
      if (failures.length > 0) {
        notifications.show({
          color: 'red',
          title: '部分附件上传失败',
          message: failures.slice(0, 2).join('；'),
        })
      }
    } finally {
      set({ uploadingAttachments: false })
    }
  },

  removeMeetingAttachment: (id) => {
    set((prev) => ({ attachments: prev.attachments.filter((a) => a.id !== id) }))
    writeCrashDraftSnapshot()
    if (get().activeId) {
      void get().persistCurrentMeeting(undefined, true)
    } else {
      scheduleDebouncedAutoSave()
    }
  },

  restoreCrashDraft: () => {
    if (get().recordState !== 'idle') return false
    const draft = readCrashDraftSnapshot()
    if (!draft) return false
    const segs = Array.isArray(draft.segments) ? draft.segments : []
    const liveTxt = draft.liveText || ''
    const liveSec = draft.liveStartSec || 0
    const fullText = segmentsToTranscript(segs, liveTxt, liveSec)
    titleManuallyEdited = false
    set({
      activeId: draft.activeId || '',
      title: draft.title || '',
      meetingDate: draft.meetingDate || todayDateString(),
      participantsText: draft.participantsText || '',
      projectKey: draft.projectKey || '',
      workspace: draft.workspace || '',
      durationSeconds: draft.durationSeconds || 0,
      segments: segs,
      rawTranscript: fullText,
      liveText: '',
      liveStartSec: liveSec,
      summary: draft.summary || '',
      topics: draft.topics || [],
      decisions: draft.decisions || [],
      risks: draft.risks || [],
      actionItems: draft.actionItems || [],
      attachments: draft.attachments || [],
      minutesMarkdown: draft.minutesMarkdown || '',
      meetingCompleted: true,
      autoSaveState: 'idle',
    })
    scheduleDebouncedAutoSave()
    return true
  },

  dismissCrashDraft: () => {
    clearCrashDraftSnapshot()
  },

  _resetForTests: () => {
    clearMediaRuntime()
    closeSocketRuntime()
    clearR2t2PollTimer()
    clearVoiceprintPollTimer()
    clearEditDebounceTimer()
    clearCrashDraftSnapshot()
    serverVadActiveRuntime = false
    elapsedRuntime = 0
    segStartSecRuntime = 0
    segSpeechSecRuntime = 0
    silenceMsRuntime = 0
    liveTextRuntime = ''
    pendingBookmarkRuntime = false
    pendingCommitMeta = []
    committingRuntime = false
    clusterRenameOverrides = new Map()
    manualSegmentRenames = new Map()
    lastSummarizedChars = 0
    lastSummarizedSegCount = 0
    summarizingLock = false
    pendingFinalFullSummary = false
    saveInFlight = null
    pendingSaveRequested = false
    dirtyVersion = 0
    savedVersion = 0
    lastSavedTranscriptChars = 0
    lastCapsulePushAt = 0
    quickRecordInFlight = false
    lastQuickRecordAt = 0
    set(initialStateSnapshot())
  },
}))

useMeetingSessionStore.subscribe((state, prev) => {
  const active = state.recordState === 'recording'
  const prevActive = prev.recordState === 'recording'
  const alive = state.recordState === 'recording' || state.recordState === 'paused'
  const prevAlive = prev.recordState === 'recording' || prev.recordState === 'paused'
  if (active !== prevActive) {
    setIOSIdleTimerDisabled(active)
  }
  if (alive !== prevAlive || active !== prevActive) {
    setIOSAudioKeepAlive(alive, {
      title: state.title ? `星序会议 · ${state.title}` : '星序 · 会议录音',
      subtitle: state.recordState === 'paused' ? '录音已暂停' : '正在实时录音转写',
      paused: state.recordState === 'paused',
    })
  }
})

registerActiveRecordingCheck('meeting-session', () => {
  const state = useMeetingSessionStore.getState()
  return (
    state.recordState === 'starting' ||
    state.recordState === 'recording' ||
    state.recordState === 'paused' ||
    state.recordState === 'stopping' ||
    state.finalizingSummary
  )
})

if (typeof window !== 'undefined') {
  window.addEventListener('astrorder:native-recording-event', (ev: Event) => {
    const detail = (ev as CustomEvent<{ type?: string; data?: Record<string, unknown> }>).detail
    if (detail?.type && detail?.data) {
      useMeetingSessionStore.getState().handleNativeRecordingEvent(detail.type, detail.data)
    }
  })

  window.addEventListener('astrorder:ios-media-command', (ev: Event) => {
    const store = useMeetingSessionStore.getState()
    if (store.recordState !== 'recording' && store.recordState !== 'paused') return
    const action = (ev as CustomEvent<{ action?: string }>).detail?.action
    if (action === 'pause') {
      if (store.recordState === 'recording') store.pauseRecording()
    } else if (action === 'play') {
      if (store.recordState === 'paused') store.resumeRecording()
    } else {
      if (store.recordState === 'recording') store.pauseRecording()
      else if (store.recordState === 'paused') store.resumeRecording()
    }
  })
}
