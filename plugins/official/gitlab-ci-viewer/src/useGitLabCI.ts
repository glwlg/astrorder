import { useCallback, useEffect, useRef, useState, useSyncExternalStore } from 'react'
import type { Session } from '@astrorder/sdk'
import type {
  GitLabApiClient,
  GitLabPipelinesResponse,
  GitLabPipelineWatch,
} from './api'

const ACTIVE_PIPELINE_STATUSES = new Set([
  'running',
  'pending',
  'created',
  'preparing',
  'waiting_for_resource',
  'scheduled',
])

const USER_IDLE_TIMEOUT_MS = 15 * 60_000
const POINTER_MOVE_THROTTLE_MS = 30_000
const PIPELINES_STALE_TIME_MS = 8_000
const PUSH_WATCH_WINDOW_MS = 90_000
const PUSH_DEBOUNCE_DELAY_MS = 2_500
const ACTIVE_POLL_PANEL_MS = 8_000
const ACTIVE_POLL_BACKGROUND_MS = 10_000
const IDLE_POLL_PANEL_MS = 30_000
const PUSH_COOLDOWN_MS = 4_000

export function isActiveGitLabStatus(status?: string | null): boolean {
  if (!status) return false
  return ACTIVE_PIPELINE_STATUSES.has(status.trim().toLowerCase())
}

export interface GitLabStatusMeta {
  label: string
  dotColor: string
  tone: 'success' | 'running' | 'pending' | 'failed' | 'manual' | 'muted'
  spinning: boolean
}

export function gitLabStatusMeta(status?: string | null): GitLabStatusMeta {
  switch ((status || '').trim().toLowerCase()) {
    case 'success':
      return { label: '通过', dotColor: '#2f9e44', tone: 'success', spinning: false }
    case 'running':
      return { label: '运行中', dotColor: '#228be6', tone: 'running', spinning: true }
    case 'pending':
    case 'created':
    case 'preparing':
    case 'waiting_for_resource':
    case 'scheduled':
      return { label: '排队中', dotColor: '#d97706', tone: 'pending', spinning: true }
    case 'failed':
      return { label: '失败', dotColor: '#e03131', tone: 'failed', spinning: false }
    case 'canceled':
    case 'canceling':
      return { label: '已取消', dotColor: '#868e96', tone: 'muted', spinning: false }
    case 'manual':
      return { label: '待手动', dotColor: '#5c7cfa', tone: 'manual', spinning: false }
    case 'skipped':
      return { label: '已跳过', dotColor: '#adb5bd', tone: 'muted', spinning: false }
    default:
      return { label: status || '未知', dotColor: '#868e96', tone: 'muted', spinning: false }
  }
}

export function formatPipelineDuration(seconds?: number): string {
  if (!seconds || seconds <= 0) return '--'
  const rounded = Math.round(seconds)
  if (rounded < 60) return `${rounded}s`
  const mins = Math.floor(rounded / 60)
  const rem = rounded % 60
  if (mins < 60) return rem > 0 ? `${mins}m ${rem}s` : `${mins}m`
  const hours = Math.floor(mins / 60)
  const remMins = mins % 60
  return remMins > 0 ? `${hours}h ${remMins}m` : `${hours}h`
}

export function formatRelativeTime(iso?: string): string {
  if (!iso) return ''
  const ts = Date.parse(iso)
  if (Number.isNaN(ts)) return ''
  const diffSec = Math.max(0, Math.floor((Date.now() - ts) / 1000))
  if (diffSec < 60) return '刚刚'
  const diffMin = Math.floor(diffSec / 60)
  if (diffMin < 60) return `${diffMin} 分钟前`
  const diffHour = Math.floor(diffMin / 60)
  if (diffHour < 24) return `${diffHour} 小时前`
  const diffDay = Math.floor(diffHour / 24)
  if (diffDay < 30) return `${diffDay} 天前`
  return new Date(ts).toLocaleDateString()
}

export function normalizeGitLabWorkspaceKey(workspace?: string | null): string {
  const trimmed = (workspace || '').trim().replace(/\\/g, '/')
  if (!trimmed) return ''
  const stripped = trimmed.length > 1 ? trimmed.replace(/\/+$/, '') : trimmed
  return /^[a-zA-Z]:\//.test(stripped) ? stripped.toLowerCase() : stripped
}

function normalizeConnectionKey(connectionId?: string | null): string {
  return (connectionId || '').trim()
}

export function buildGitLabProjectKey(
  workspace?: string | null,
  connectionId?: string | null,
): string {
  const normWs = normalizeGitLabWorkspaceKey(workspace)
  if (!normWs) return ''
  return `${normalizeConnectionKey(connectionId) || 'local'}::${normWs}`
}

export function hasActiveBranchPipeline(data: GitLabPipelinesResponse | null): boolean {
  if (!data) return false
  if (isActiveGitLabStatus(data.latest_pipeline?.status)) return true
  if (!Array.isArray(data.pipelines)) return false
  const hasBranch = Boolean(data.repo?.branch)
  return data.pipelines.some((p) => (!hasBranch || p.matches_branch) && isActiveGitLabStatus(p.status))
}

// Lightweight user-idle & document-visibility monitor (15-min timeout)
let idleByTimeout = false
let idleTimer: ReturnType<typeof setTimeout> | null = null
let lastPointerMoveAt = 0
let idleAttached = false
const idleListeners = new Set<() => void>()

function isDocumentHidden(): boolean {
  if (typeof document === 'undefined') return false
  return Boolean(document.hidden || document.visibilityState === 'hidden')
}

function getUserIdleSnapshot(): boolean {
  return idleByTimeout || isDocumentHidden()
}

let lastIdleEmitted = getUserIdleSnapshot()

function emitIdleIfChanged(): void {
  const next = getUserIdleSnapshot()
  if (next === lastIdleEmitted) return
  lastIdleEmitted = next
  for (const listener of [...idleListeners]) {
    listener()
  }
  onCoordinatorIdleChanged(next)
}

function clearIdleTimer(): void {
  if (idleTimer !== null) {
    clearTimeout(idleTimer)
    idleTimer = null
  }
}

function armIdleTimer(): void {
  clearIdleTimer()
  if (isDocumentHidden()) return
  idleTimer = setTimeout(() => {
    idleTimer = null
    idleByTimeout = true
    emitIdleIfChanged()
  }, USER_IDLE_TIMEOUT_MS)
}

function markUserActive(): void {
  const wasIdle = idleByTimeout
  idleByTimeout = false
  armIdleTimer()
  if (wasIdle || lastIdleEmitted !== getUserIdleSnapshot()) {
    emitIdleIfChanged()
  }
}

function onPointerMove(): void {
  const now = Date.now()
  if (!idleByTimeout && now >= lastPointerMoveAt && now - lastPointerMoveAt < POINTER_MOVE_THROTTLE_MS) {
    return
  }
  lastPointerMoveAt = now
  markUserActive()
}

function onVisibilityChange(): void {
  if (isDocumentHidden()) {
    clearIdleTimer()
    emitIdleIfChanged()
    return
  }
  idleByTimeout = false
  lastPointerMoveAt = Date.now()
  armIdleTimer()
  emitIdleIfChanged()
}

function attachIdleListeners(): void {
  if (idleAttached || typeof window === 'undefined' || typeof document === 'undefined') return
  idleAttached = true
  idleByTimeout = false
  lastPointerMoveAt = Date.now()
  lastIdleEmitted = getUserIdleSnapshot()
  armIdleTimer()
  window.addEventListener('pointerdown', markUserActive, { passive: true, capture: true })
  window.addEventListener('keydown', markUserActive, { passive: true, capture: true })
  window.addEventListener('wheel', markUserActive, { passive: true, capture: true })
  window.addEventListener('touchstart', markUserActive, { passive: true, capture: true })
  window.addEventListener('focus', markUserActive)
  window.addEventListener('pointermove', onPointerMove, { passive: true, capture: true })
  document.addEventListener('visibilitychange', onVisibilityChange)
}

function detachIdleListeners(): void {
  if (!idleAttached || typeof window === 'undefined' || typeof document === 'undefined') return
  idleAttached = false
  clearIdleTimer()
  window.removeEventListener('pointerdown', markUserActive, true)
  window.removeEventListener('keydown', markUserActive, true)
  window.removeEventListener('wheel', markUserActive, true)
  window.removeEventListener('touchstart', markUserActive, true)
  window.removeEventListener('focus', markUserActive)
  window.removeEventListener('pointermove', onPointerMove, true)
  document.removeEventListener('visibilitychange', onVisibilityChange)
  idleByTimeout = false
  lastPointerMoveAt = 0
  lastIdleEmitted = getUserIdleSnapshot()
}

function subscribeUserIdle(onStoreChange: () => void): () => void {
  idleListeners.add(onStoreChange)
  if (idleListeners.size === 1) {
    attachIdleListeners()
  }
  return () => {
    idleListeners.delete(onStoreChange)
    if (idleListeners.size === 0) {
      detachIdleListeners()
    }
  }
}

export function useUserIdle(): boolean {
  return useSyncExternalStore(subscribeUserIdle, getUserIdleSnapshot, () => false)
}

// ---------------------------------------------------------------------------
// Project-scoped GitLab CI Coordinator
// ---------------------------------------------------------------------------
// Keyed by (connection_id, normalized_workspace) so all sessions, StatusBar pills,
// and GitLabCIViewer panels in the same project share ONE cache and AT MOST ONE
// polling timer.
//
// Polling policy:
//   1. Panel OPEN (`activePanelCount > 0`): poll while open & user active (8s active / 30s idle),
//      pause immediately when user closes/leaves the panel.
//   2. Push-triggered (`notifyGitPushForProject`): start polling after `git push` (or manual
//      retry/play) until the new CI pipeline completes, then automatically pause.
//   3. Panel CLOSED & no active CI & no post-push watch: PAUSED (zero background requests).
//      Initial entry to a project performs at most one one-shot fetch (shared across all sessions).

export interface GitLabProjectSnapshot {
  data: GitLabPipelinesResponse | undefined
  isLoading: boolean
  error: Error | null
  isPolling: boolean
}

const EMPTY_SNAPSHOT: GitLabProjectSnapshot = Object.freeze({
  data: undefined,
  isLoading: false,
  error: null,
  isPolling: false,
})

interface ProjectEntry {
  key: string
  workspace: string
  connectionId: string
  sessionId: string
  limit: number
  api: GitLabApiClient | null
  data: GitLabPipelinesResponse | undefined
  isLoading: boolean
  error: Error | null
  lastFetchedAt: number
  lastBranch: string
  activePanelCount: number
  pushWatchUntil: number
  pushBaselinePipelineId: number | null
  seenActiveAfterPush: boolean
  lastPushTriggeredAt: number
  timer: ReturnType<typeof setTimeout> | null
  timerDueAt: number
  abortController: AbortController | null
  inFlight: Promise<void> | null
  subscribers: Set<() => void>
  snapshot: GitLabProjectSnapshot
}

const projectEntries = new Map<string, ProjectEntry>()
let defaultApiClient: GitLabApiClient | null = null

export function setGitLabDefaultApi(api: GitLabApiClient | null): void {
  defaultApiClient = api
}

function getOrCreateProjectEntry(
  workspace: string,
  connectionId?: string | null,
  sessionId?: string | null,
): ProjectEntry | null {
  const key = buildGitLabProjectKey(workspace, connectionId)
  if (!key) return null
  let entry = projectEntries.get(key)
  if (!entry) {
    entry = {
      key,
      workspace: workspace.trim(),
      connectionId: normalizeConnectionKey(connectionId),
      sessionId: (sessionId || '').trim(),
      limit: 15,
      api: defaultApiClient,
      data: undefined,
      isLoading: false,
      error: null,
      lastFetchedAt: 0,
      lastBranch: '',
      activePanelCount: 0,
      pushWatchUntil: 0,
      pushBaselinePipelineId: null,
      seenActiveAfterPush: false,
      lastPushTriggeredAt: 0,
      timer: null,
      timerDueAt: 0,
      abortController: null,
      inFlight: null,
      subscribers: new Set(),
      snapshot: EMPTY_SNAPSHOT,
    }
    projectEntries.set(key, entry)
  } else {
    if (workspace.trim()) entry.workspace = workspace.trim()
    if (sessionId && sessionId.trim()) entry.sessionId = sessionId.trim()
    if (!entry.api && defaultApiClient) entry.api = defaultApiClient
  }
  return entry
}

function computeNextProjectPollDelayMs(entry: ProjectEntry, now = Date.now()): number | null {
  if (entry.subscribers.size === 0 && entry.activePanelCount <= 0 && now >= entry.pushWatchUntil) {
    return null
  }
  if (getUserIdleSnapshot()) {
    return null
  }
  if (entry.data && (!entry.data.configured || !entry.data.matched)) {
    return null
  }
  const activeCI = hasActiveBranchPipeline(entry.data ?? null)
  const inPushWatch = entry.pushWatchUntil > now
  if (activeCI) {
    return entry.activePanelCount > 0 ? ACTIVE_POLL_PANEL_MS : ACTIVE_POLL_BACKGROUND_MS
  }
  if (inPushWatch) {
    return ACTIVE_POLL_PANEL_MS
  }
  if (entry.activePanelCount > 0) {
    return IDLE_POLL_PANEL_MS
  }
  return null
}

function emitProjectEntry(entry: ProjectEntry): void {
  const isPolling = computeNextProjectPollDelayMs(entry) !== null
  const prev = entry.snapshot
  if (
    prev.data === entry.data &&
    prev.isLoading === entry.isLoading &&
    prev.error === entry.error &&
    prev.isPolling === isPolling
  ) {
    return
  }
  entry.snapshot = {
    data: entry.data,
    isLoading: entry.isLoading,
    error: entry.error,
    isPolling,
  }
  for (const listener of [...entry.subscribers]) {
    try {
      listener()
    } catch {
      // Ignore individual subscriber failures
    }
  }
}

function clearEntryTimer(entry: ProjectEntry): void {
  if (entry.timer !== null) {
    clearTimeout(entry.timer)
    entry.timer = null
    entry.timerDueAt = 0
  }
}

function scheduleEntryPoll(entry: ProjectEntry, overrideDelayMs?: number): void {
  const delayMs =
    overrideDelayMs !== undefined ? overrideDelayMs : computeNextProjectPollDelayMs(entry)
  if (delayMs === null) {
    clearEntryTimer(entry)
    emitProjectEntry(entry)
    return
  }
  const dueAt = Date.now() + delayMs
  if (entry.timer !== null && entry.timerDueAt > 0 && entry.timerDueAt <= dueAt + 250) {
    return
  }
  clearEntryTimer(entry)
  entry.timerDueAt = dueAt
  entry.timer = setTimeout(() => {
    entry.timer = null
    entry.timerDueAt = 0
    if (getUserIdleSnapshot()) {
      emitProjectEntry(entry)
      return
    }
    void fetchProjectEntry(entry, { silent: true })
  }, delayMs)
  emitProjectEntry(entry)
}

async function fetchProjectEntry(
  entry: ProjectEntry,
  options?: { silent?: boolean; force?: boolean },
): Promise<void> {
  const api = entry.api || defaultApiClient
  if (!api || !entry.workspace) return
  if (entry.inFlight) {
    if (!options?.force) return entry.inFlight
    entry.abortController?.abort()
  }

  const controller = new AbortController()
  entry.abortController = controller
  if (!options?.silent || !entry.data) {
    entry.isLoading = true
    emitProjectEntry(entry)
  }

  const run = (async () => {
    try {
      const resp = await api.listPipelines(
        {
          workspace: entry.workspace,
          session_id: entry.sessionId || undefined,
          connection_id: entry.connectionId || undefined,
          limit: entry.limit,
        },
        controller.signal,
      )
      if (controller.signal.aborted) return
      entry.data = resp
      entry.error = null
      entry.lastFetchedAt = Date.now()

      // Auto-pause post-push watch once the triggered pipeline finishes (or no longer matched).
      if (entry.pushWatchUntil > 0) {
        const activeNow = hasActiveBranchPipeline(resp)
        const latestId = resp.latest_pipeline?.id ?? null
        if (!resp.configured || !resp.matched) {
          entry.pushWatchUntil = 0
          entry.seenActiveAfterPush = false
        } else if (activeNow) {
          entry.seenActiveAfterPush = true
        } else if (
          entry.seenActiveAfterPush ||
          (latestId !== null &&
            entry.pushBaselinePipelineId !== null &&
            latestId > entry.pushBaselinePipelineId) ||
          Date.now() >= entry.pushWatchUntil
        ) {
          entry.pushWatchUntil = 0
          entry.seenActiveAfterPush = false
        }
      }
    } catch (err) {
      if (controller.signal.aborted) return
      entry.error = err instanceof Error ? err : new Error(String(err))
      if (Date.now() >= entry.pushWatchUntil) {
        entry.pushWatchUntil = 0
        entry.seenActiveAfterPush = false
      }
    } finally {
      if (entry.abortController === controller) {
        entry.abortController = null
        entry.inFlight = null
      }
      entry.isLoading = false
      emitProjectEntry(entry)
      scheduleEntryPoll(entry)
    }
  })()

  entry.inFlight = run
  return run
}

function onCoordinatorIdleChanged(isIdle: boolean): void {
  const now = Date.now()
  for (const entry of projectEntries.values()) {
    if (isIdle) {
      clearEntryTimer(entry)
      emitProjectEntry(entry)
    } else {
      const shouldPoll =
        entry.activePanelCount > 0 ||
        hasActiveBranchPipeline(entry.data ?? null) ||
        entry.pushWatchUntil > now
      if (!shouldPoll) continue
      if (now - entry.lastFetchedAt >= PIPELINES_STALE_TIME_MS) {
        void fetchProjectEntry(entry, { silent: true })
      } else {
        scheduleEntryPoll(entry)
      }
    }
  }
  onWatchCoordinatorIdleChanged(isIdle)
}

/**
 * Arms project-level CI polling after a `git push` (or manual CI retry/play).
 * Polls until the newly triggered pipeline reaches a terminal status, then pauses automatically.
 */
export function notifyGitPushForProject(
  workspace?: string | null,
  connectionId?: string | null,
  options?: { sessionId?: string | null; delayMs?: number; force?: boolean },
): void {
  if (!workspace?.trim()) return
  const entry = getOrCreateProjectEntry(workspace, connectionId, options?.sessionId)
  if (!entry) return
  const now = Date.now()
  if (!options?.force && now - entry.lastPushTriggeredAt < PUSH_COOLDOWN_MS) {
    return
  }
  entry.lastPushTriggeredAt = now
  entry.pushWatchUntil = now + PUSH_WATCH_WINDOW_MS
  entry.pushBaselinePipelineId = entry.data?.latest_pipeline?.id ?? null
  entry.seenActiveAfterPush = false

  const delayMs = options?.delayMs ?? PUSH_DEBOUNCE_DELAY_MS
  clearEntryTimer(entry)
  if (delayMs <= 0) {
    void fetchProjectEntry(entry, { silent: true })
  } else {
    scheduleEntryPoll(entry, delayMs)
  }
}

export function publishGitLabPipelinesSnapshot(
  workspace: string | undefined,
  connectionId: string | undefined,
  data: GitLabPipelinesResponse,
): void {
  if (!workspace?.trim()) return
  const entry = getOrCreateProjectEntry(workspace, connectionId)
  if (!entry) return
  entry.data = data
  entry.error = null
  entry.lastFetchedAt = Date.now()
  emitProjectEntry(entry)
  scheduleEntryPoll(entry)
}

export function invalidateGitLabPipelines(): void {
  for (const entry of projectEntries.values()) {
    entry.lastFetchedAt = 0
    if (entry.subscribers.size > 0 || entry.activePanelCount > 0) {
      void fetchProjectEntry(entry, { silent: false, force: true })
    }
  }
}

export function resetGitLabCoordinatorForTest(): void {
  for (const entry of projectEntries.values()) {
    clearEntryTimer(entry)
    entry.abortController?.abort()
  }
  projectEntries.clear()
  for (const wEntry of watchEntries.values()) {
    clearWatchEntryTimer(wEntry)
    wEntry.abortController?.abort()
  }
  watchEntries.clear()
  defaultApiClient = null
}

// Regex matching real `git push` commands (including `git -C dir push`, `git push origin main`, etc.)
const GIT_PUSH_CMD_RE = /(?:^|[\s;&|`(])git(?:\s+(?:-[A-Za-z](?:\s+\S+)?|--[\w-]+(?:=\S+)?))*\s+push(?:\s|$|[;&|)`'"])/i

export function textContainsGitPush(raw?: string | null): boolean {
  if (!raw || raw.length < 8) return false
  if (!raw.toLowerCase().includes('push')) return false
  return GIT_PUSH_CMD_RE.test(raw)
}

export interface UseGitLabPipelinesResult {
  data: GitLabPipelinesResponse | undefined
  isLoading: boolean
  error: Error | null
  isPolling: boolean
  refetch: (silent?: boolean) => Promise<void>
}

export function useGitLabPipelines(
  api: GitLabApiClient,
  session: Pick<Session, 'id' | 'agent_id' | 'workspace' | 'connection_id'>,
  options?: {
    enabled?: boolean
    limit?: number
    branch?: string | null
    /** True when the user has the GitLab CI panel actively open & visible. */
    isPanelActive?: boolean
  },
): UseGitLabPipelinesResult {
  const idle = useUserIdle()
  const enabled = Boolean(session.workspace?.trim()) && (options?.enabled ?? true)
  const isPanelActive = Boolean(enabled && options?.isPanelActive)
  const limit = options?.limit ?? 15
  const observedBranch = (options?.branch || '').trim()
  const projectKey = enabled ? buildGitLabProjectKey(session.workspace, session.connection_id) : ''

  // Ensure entry exists and is bound to the latest API client / session fallback.
  const entry = projectKey
    ? getOrCreateProjectEntry(session.workspace || '', session.connection_id, session.id)
    : null
  if (entry) {
    entry.api = api
    if (limit > entry.limit) entry.limit = limit
  }

  const subscribe = useCallback(
    (onStoreChange: () => void) => {
      if (!entry) return () => {}
      entry.subscribers.add(onStoreChange)
      return () => {
        entry.subscribers.delete(onStoreChange)
        if (entry.subscribers.size === 0 && entry.activePanelCount <= 0 && Date.now() >= entry.pushWatchUntil) {
          clearEntryTimer(entry)
        }
      }
    },
    [entry],
  )

  const getSnapshot = useCallback(
    () => (entry ? entry.snapshot : EMPTY_SNAPSHOT),
    [entry],
  )

  const snapshot = useSyncExternalStore(subscribe, getSnapshot, () => EMPTY_SNAPSHOT)

  // Track active open panels at project level: poll while open, pause immediately on close.
  useEffect(() => {
    if (!entry || !isPanelActive) return
    entry.activePanelCount += 1
    const isStale = entry.lastFetchedAt === 0 || Date.now() - entry.lastFetchedAt >= PIPELINES_STALE_TIME_MS
    if (!idle && isStale) {
      void fetchProjectEntry(entry, { silent: Boolean(entry.data) })
    } else {
      scheduleEntryPoll(entry)
    }
    return () => {
      entry.activePanelCount = Math.max(0, entry.activePanelCount - 1)
      scheduleEntryPoll(entry)
    }
  }, [entry, idle, isPanelActive])

  // Initial one-shot check when entering a project that has never been fetched yet.
  useEffect(() => {
    if (!entry || !enabled || idle) return
    if (entry.lastFetchedAt === 0 && !entry.inFlight) {
      void fetchProjectEntry(entry, { silent: false })
    } else {
      scheduleEntryPoll(entry)
    }
  }, [enabled, entry, idle])

  // One-shot refresh when the project's Git branch changes.
  const branchRef = useRef(observedBranch)
  useEffect(() => {
    if (!entry || !enabled) {
      branchRef.current = observedBranch
      return
    }
    const prev = branchRef.current || entry.lastBranch
    branchRef.current = observedBranch
    if (observedBranch) {
      entry.lastBranch = observedBranch
    }
    if (prev && observedBranch && prev !== observedBranch && !idle) {
      void fetchProjectEntry(entry, { silent: true })
    }
  }, [enabled, entry, idle, observedBranch])

  const refetch = useCallback(
    async (silent = false) => {
      if (!entry) return
      await fetchProjectEntry(entry, { silent, force: true })
    },
    [entry],
  )

  return {
    data: snapshot.data,
    isLoading: snapshot.isLoading,
    error: snapshot.error,
    isPolling: snapshot.isPolling,
    refetch,
  }
}

// ---------------------------------------------------------------------------
// Session-scoped GitLab Pipeline Watch Coordinator
// ---------------------------------------------------------------------------
// Shares active & recent watch state between GitLabCIViewer and GitLabComposerStatusPill
// so toggling watch in either place updates both instantaneously without duplicate polling.

const WATCH_ACTIVE_REFRESH_MS = 15_000
const WATCH_STALE_MS = 6_000

export interface GitLabWatchSnapshot {
  active: GitLabPipelineWatch[]
  recent: GitLabPipelineWatch[]
  activeCount: number
  maxConcurrent: number
  isLoading: boolean
  error: Error | null
}

const EMPTY_WATCH_SNAPSHOT: GitLabWatchSnapshot = Object.freeze({
  active: [],
  recent: [],
  activeCount: 0,
  maxConcurrent: 16,
  isLoading: false,
  error: null,
})

interface WatchStoreEntry {
  key: string
  workspace: string
  connectionId: string
  sessionId: string
  agentId: string
  api: GitLabApiClient | null
  active: GitLabPipelineWatch[]
  recent: GitLabPipelineWatch[]
  activeCount: number
  maxConcurrent: number
  isLoading: boolean
  error: Error | null
  lastFetchedAt: number
  timer: ReturnType<typeof setTimeout> | null
  abortController: AbortController | null
  inFlight: Promise<void> | null
  subscribers: Set<() => void>
  snapshot: GitLabWatchSnapshot
}

const watchEntries = new Map<string, WatchStoreEntry>()

function buildWatchStoreKey(
  workspace?: string | null,
  connectionId?: string | null,
  sessionId?: string | null,
): string {
  const projectKey = buildGitLabProjectKey(workspace, connectionId)
  if (!projectKey) return ''
  return `${projectKey}::${(sessionId || '').trim()}`
}

function getOrCreateWatchEntry(
  workspace: string,
  connectionId?: string | null,
  sessionId?: string | null,
  agentId?: string | null,
): WatchStoreEntry | null {
  const key = buildWatchStoreKey(workspace, connectionId, sessionId)
  if (!key) return null
  let entry = watchEntries.get(key)
  if (!entry) {
    entry = {
      key,
      workspace: workspace.trim(),
      connectionId: normalizeConnectionKey(connectionId),
      sessionId: (sessionId || '').trim(),
      agentId: (agentId || '').trim(),
      api: defaultApiClient,
      active: [],
      recent: [],
      activeCount: 0,
      maxConcurrent: 16,
      isLoading: false,
      error: null,
      lastFetchedAt: 0,
      timer: null,
      abortController: null,
      inFlight: null,
      subscribers: new Set(),
      snapshot: EMPTY_WATCH_SNAPSHOT,
    }
    watchEntries.set(key, entry)
  } else {
    if (workspace.trim()) entry.workspace = workspace.trim()
    if (agentId && agentId.trim()) entry.agentId = agentId.trim()
    if (!entry.api && defaultApiClient) entry.api = defaultApiClient
  }
  return entry
}

function clearWatchEntryTimer(entry: WatchStoreEntry): void {
  if (entry.timer !== null) {
    clearTimeout(entry.timer)
    entry.timer = null
  }
}

function emitWatchEntry(entry: WatchStoreEntry): void {
  entry.snapshot = {
    active: entry.active,
    recent: entry.recent,
    activeCount: entry.activeCount,
    maxConcurrent: entry.maxConcurrent,
    isLoading: entry.isLoading,
    error: entry.error,
  }
  for (const listener of [...entry.subscribers]) {
    try {
      listener()
    } catch {
      // Ignore individual subscriber failures
    }
  }
}

function scheduleWatchEntryPoll(entry: WatchStoreEntry): void {
  clearWatchEntryTimer(entry)
  if (entry.subscribers.size === 0 || entry.active.length === 0 || getUserIdleSnapshot()) {
    return
  }
  entry.timer = setTimeout(() => {
    entry.timer = null
    if (getUserIdleSnapshot() || entry.subscribers.size === 0) return
    void fetchWatchEntry(entry, { silent: true })
  }, WATCH_ACTIVE_REFRESH_MS)
}

async function fetchWatchEntry(
  entry: WatchStoreEntry,
  options?: { silent?: boolean; force?: boolean },
): Promise<void> {
  const api = entry.api || defaultApiClient
  if (!api || typeof api.listWatches !== 'function' || !entry.workspace) return
  if (entry.inFlight) {
    if (!options?.force) return entry.inFlight
    entry.abortController?.abort()
  }

  const controller = new AbortController()
  entry.abortController = controller
  if (!options?.silent && entry.lastFetchedAt === 0) {
    entry.isLoading = true
    emitWatchEntry(entry)
  }

  const run = (async () => {
    try {
      const resp = await api.listWatches(
        {
          workspace: entry.workspace,
          connection_id: entry.connectionId || undefined,
          session_id: entry.sessionId || undefined,
        },
        controller.signal,
      )
      if (controller.signal.aborted) return
      entry.active = Array.isArray(resp.items) ? resp.items : []
      entry.recent = Array.isArray(resp.recent) ? resp.recent : []
      entry.activeCount = resp.active_count ?? entry.active.length
      entry.maxConcurrent = resp.max_concurrent ?? 16
      entry.error = null
      entry.lastFetchedAt = Date.now()
    } catch (err) {
      if (controller.signal.aborted) return
      entry.error = err instanceof Error ? err : new Error(String(err))
    } finally {
      if (entry.abortController === controller) {
        entry.abortController = null
        entry.inFlight = null
      }
      entry.isLoading = false
      emitWatchEntry(entry)
      scheduleWatchEntryPoll(entry)
    }
  })()

  entry.inFlight = run
  return run
}

function applyWatchUpsert(entry: WatchStoreEntry, watch: GitLabPipelineWatch): void {
  const nextActive = entry.active.filter((item) => item.id !== watch.id)
  const nextRecent = entry.recent.filter((item) => item.id !== watch.id)
  if (watch.state === 'watching') {
    nextActive.unshift(watch)
  } else {
    nextRecent.unshift(watch)
  }
  entry.active = nextActive
  entry.recent = nextRecent
  entry.error = null
  emitWatchEntry(entry)
  scheduleWatchEntryPoll(entry)
}

function onWatchCoordinatorIdleChanged(isIdle: boolean): void {
  const now = Date.now()
  for (const entry of watchEntries.values()) {
    if (isIdle) {
      clearWatchEntryTimer(entry)
    } else if (entry.subscribers.size > 0 && entry.active.length > 0) {
      if (now - entry.lastFetchedAt >= WATCH_STALE_MS) {
        void fetchWatchEntry(entry, { silent: true })
      } else {
        scheduleWatchEntryPoll(entry)
      }
    }
  }
}

export interface UseGitLabWatchesResult {
  activeWatches: GitLabPipelineWatch[]
  recentWatches: GitLabPipelineWatch[]
  activeCount: number
  maxConcurrent: number
  isLoading: boolean
  mutating: boolean
  findActiveWatchForPipeline: (pipelineId?: number | null) => GitLabPipelineWatch | null
  findRecentWatchForPipeline: (pipelineId?: number | null) => GitLabPipelineWatch | null
  startWatch: (
    pipelineId?: number,
    opts?: { notifyOnSuccess?: boolean; autoFetchFailedLogs?: boolean },
  ) => Promise<{ watch: GitLabPipelineWatch; reused: boolean }>
  cancelWatch: (watchId: string) => Promise<void>
  refetch: () => Promise<void>
}

export function useGitLabWatches(
  api: GitLabApiClient,
  session: Pick<Session, 'id' | 'agent_id' | 'workspace' | 'connection_id'>,
  options?: {
    enabled?: boolean
    /** Changing token (e.g. `${latestPipeline.id}:${latestPipeline.status}`) triggers a lightweight sync. */
    refreshToken?: string
  },
): UseGitLabWatchesResult {
  const idle = useUserIdle()
  const enabled = Boolean(session.workspace?.trim()) && (options?.enabled ?? true)
  const [mutating, setMutating] = useState(false)

  const entry = enabled
    ? getOrCreateWatchEntry(session.workspace || '', session.connection_id, session.id, session.agent_id)
    : null
  if (entry) {
    entry.api = api
  }

  const subscribe = useCallback(
    (onStoreChange: () => void) => {
      if (!entry) return () => {}
      entry.subscribers.add(onStoreChange)
      return () => {
        entry.subscribers.delete(onStoreChange)
        if (entry.subscribers.size === 0) {
          clearWatchEntryTimer(entry)
        }
      }
    },
    [entry],
  )

  const getSnapshot = useCallback(
    () => (entry ? entry.snapshot : EMPTY_WATCH_SNAPSHOT),
    [entry],
  )

  const snapshot = useSyncExternalStore(subscribe, getSnapshot, () => EMPTY_WATCH_SNAPSHOT)

  useEffect(() => {
    if (!entry || !enabled || idle) return
    if (entry.lastFetchedAt === 0 && !entry.inFlight) {
      void fetchWatchEntry(entry, { silent: false })
    } else if (entry.active.length > 0) {
      scheduleWatchEntryPoll(entry)
    }
  }, [enabled, entry, idle])

  const tokenRef = useRef(options?.refreshToken || '')
  useEffect(() => {
    const nextToken = options?.refreshToken || ''
    const prevToken = tokenRef.current
    tokenRef.current = nextToken
    if (!entry || !enabled || idle) return
    if (prevToken && nextToken && prevToken !== nextToken) {
      void fetchWatchEntry(entry, { silent: true })
    }
  }, [enabled, entry, idle, options?.refreshToken])

  const findActiveWatchForPipeline = useCallback(
    (pipelineId?: number | null): GitLabPipelineWatch | null => {
      if (!pipelineId || pipelineId <= 0) return null
      return snapshot.active.find((w) => w.pipeline_id === pipelineId && w.state === 'watching') || null
    },
    [snapshot.active],
  )

  const findRecentWatchForPipeline = useCallback(
    (pipelineId?: number | null): GitLabPipelineWatch | null => {
      if (!pipelineId || pipelineId <= 0) return null
      return snapshot.recent.find((w) => w.pipeline_id === pipelineId) || null
    },
    [snapshot.recent],
  )

  const startWatch = useCallback(
    async (
      pipelineId?: number,
      opts?: { notifyOnSuccess?: boolean; autoFetchFailedLogs?: boolean },
    ) => {
      if (!session.workspace?.trim()) {
        throw new Error('当前会话缺少工作区目录，无法开启监控')
      }
      setMutating(true)
      try {
        const res = await api.startWatch({
          workspace: session.workspace,
          connection_id: session.connection_id || undefined,
          pipeline_id: pipelineId && pipelineId > 0 ? pipelineId : undefined,
          agent_id: session.agent_id || undefined,
          session_id: session.id || undefined,
          notify_on_success: opts?.notifyOnSuccess ?? true,
          auto_fetch_failed_logs: opts?.autoFetchFailedLogs ?? true,
        })
        if (entry && res.watch) {
          applyWatchUpsert(entry, res.watch)
          void fetchWatchEntry(entry, { silent: true })
        }
        return res
      } finally {
        setMutating(false)
      }
    },
    [api, entry, session.agent_id, session.connection_id, session.id, session.workspace],
  )

  const cancelWatch = useCallback(
    async (watchId: string) => {
      setMutating(true)
      try {
        const res = await api.cancelWatch(watchId)
        if (entry && res.watch) {
          applyWatchUpsert(entry, res.watch)
          void fetchWatchEntry(entry, { silent: true })
        }
      } finally {
        setMutating(false)
      }
    },
    [api, entry],
  )

  const refetch = useCallback(async () => {
    if (!entry) return
    await fetchWatchEntry(entry, { silent: true, force: true })
  }, [entry])

  return {
    activeWatches: snapshot.active,
    recentWatches: snapshot.recent,
    activeCount: snapshot.activeCount,
    maxConcurrent: snapshot.maxConcurrent,
    isLoading: snapshot.isLoading,
    mutating,
    findActiveWatchForPipeline,
    findRecentWatchForPipeline,
    startWatch,
    cancelWatch,
    refetch,
  }
}
