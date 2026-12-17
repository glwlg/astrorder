import { useCallback, useEffect, useMemo, useRef, useState, type CSSProperties } from 'react'
import { ActionIcon, Badge, Button, Group, Loader, Stack, Text, Tooltip, UnstyledButton } from '@mantine/core'
import { useReducedMotion } from '@mantine/hooks'
import { notifications, useNotifications, type NotificationData } from '@mantine/notifications'
import { useQueryClient } from '@tanstack/react-query'
import {
  IconAlertTriangle,
  IconArrowRight,
  IconBolt,
  IconCheck,
  IconChecks,
  IconChevronDown,
  IconChevronUp,
  IconInfoCircle,
  IconLayoutGrid,
  IconMessageCircle,
  IconMessageQuestion,
  IconUsers,
  IconX,
} from '@tabler/icons-react'
import { AnimatePresence, motion } from 'motion/react'
import { useLocation, useNavigate } from 'react-router-dom'
import { useShallow } from 'zustand/react/shallow'
import { ApiError, api } from '../api/client'
import { groupHasActiveTask } from '../domain/groupActivity'
import {
  dismissIslandNotification,
  dismissIslandNotificationsForSession,
  pushIslandNotification,
  registerIslandNotificationHost,
  useIslandNotifications,
} from '../domain/islandNotifications'
import {
  announceIslandMessage,
  dismissMantineToast,
  extractPlainText,
  isRichIslandToast,
  pruneSupersededTransientToasts,
  resolveIslandToastDurationMs,
  resolveIslandToastTone,
} from '../domain/islandToast'
import { notificationPath } from '../domain/notifications'
import { newCommandId, scopeKey } from '../domain/semantics'
import type { Approval, Command, EventNotification, Session } from '../domain/types'
import { selectSessions, useAstrorderStore } from '../state/store'
import { useSessionUnread } from '../hooks/useSessionUnread'
import { AgentBrandIcon } from './AgentBrandIcon'
import {
  displaySessionTitle,
  isHiddenRailSession,
  isManagedNoosphereWorkspace,
  selectLiveActivityStatuses,
} from './sessionRailModel'
import { isUserInput } from './UserInputCard'
import { WORKSPACE_MONITOR_PLUGIN_ID } from '../features/plugins/builtinPlugins'
import { usePluginSettingsStore } from '../features/plugins/pluginSettingsStore'
import { SelfInbox } from '../features/noosphere/SelfInbox'
import { useIsOfficeProfile } from '../features/office/appProfile'
import './attentionIsland.css'

const NOTICE_DURATION_COMPLETED_MS = 6500
const NOTICE_DURATION_ALERT_MS = 8500
const NOTICE_RESUME_MIN_MS = 1200

const ISLAND_SPRING = {
  type: 'spring' as const,
  stiffness: 420,
  damping: 26,
  mass: 0.82,
}

interface AttentionIslandProps {
  activeSessionKey?: string
}

const REALM_SLUG_LABELS: Record<string, string> = {
  work: '工作',
  life: '生活',
  invest: '投资',
  study: '学习',
  health: '健康',
}

function unreadSessionSubtitle(session: Session): string {
  const ws = (session.worktree_root_workspace || session.workspace || '').trim()
  if (isManagedNoosphereWorkspace(ws)) {
    const normalized = ws.replaceAll('\\', '/')
    const match = normalized.match(/(?:^|\/)noosphere-realms\/([^/]+)/i)
    const slug = (match?.[1] || '').trim().toLowerCase()
    const realmLabel = slug ? (REALM_SLUG_LABELS[slug] || match?.[1]) : ''
    return realmLabel ? `识海 · ${realmLabel}` : '识海'
  }
  const project = (session.project_name || '').trim()
  if (project) return project
  if (ws) {
    const base = ws.replaceAll('\\', '/').replace(/\/+$/, '').split('/').filter(Boolean).pop()
    if (base) return base
  }
  return ''
}

function approvalSummary(approval: Approval): string {
  const raw = (approval.title || approval.detail || '').replace(/\s+/g, ' ').trim()
  if (!raw) return isUserInput(approval) ? '等待你的回答' : '请求执行授权'
  return raw.length > 56 ? `${raw.slice(0, 56)}…` : raw
}

function formatIslandNoticeCopy(
  notice: EventNotification,
  session?: Session,
): { title: string; detail: string } {
  const rawTitle = (notice.title || '').trim()
  const rawMessage = (notice.message || '').trim()
  if (notice.group_id) {
    return {
      title: notice.group_name?.trim() || rawTitle || '群聊通知',
      detail: rawMessage || rawTitle,
    }
  }
  const suffix = rawTitle ? ` · ${rawTitle}` : ''
  if (suffix && rawMessage.endsWith(suffix)) {
    const sessionPart = rawMessage.slice(0, -suffix.length).trim()
    return {
      title: (session ? displaySessionTitle(session) : sessionPart) || rawTitle,
      detail: rawTitle,
    }
  }
  if (session) {
    const sessionTitle = displaySessionTitle(session)
    if (rawMessage && rawMessage !== sessionTitle) {
      return { title: sessionTitle, detail: rawMessage }
    }
    return { title: sessionTitle, detail: rawTitle || '有新动态' }
  }
  return {
    title: rawTitle || '会话通知',
    detail: rawMessage && rawMessage !== rawTitle ? rawMessage : '',
  }
}

export function AttentionIsland({ activeSessionKey }: AttentionIslandProps) {
  const navigate = useNavigate()
  const location = useLocation()
  const queryClient = useQueryClient()
  const reducedMotion = useReducedMotion()
  const rootRef = useRef<HTMLDivElement>(null)

  const sessions = useAstrorderStore(useShallow(selectSessions))
  const agents = useAstrorderStore((state) => state.agents)
  const approvalsMap = useAstrorderStore((state) => state.approvals)
  const liveStatuses = useAstrorderStore(useShallow(selectLiveActivityStatuses))
  const botGroups = useAstrorderStore((state) => state.botGroups)

  const [expanded, setExpanded] = useState(false)
  const [busyApprovalIds, setBusyApprovalIds] = useState<Record<string, boolean>>({})
  const [dismissedSignature, setDismissedSignature] = useState<string | null>(null)
  const [hoveredOrFocused, setHoveredOrFocused] = useState(false)
  const [liveAnnouncement, setLiveAnnouncement] = useState('')
  const [popSeq, setPopSeq] = useState(0)

  const islandNotices = useIslandNotifications()
  const activeNotice = islandNotices[0] || null
  const { notifications: mantineNotifications } = useNotifications()

  // Prune superseded transient non-error toasts so rapid actions (e.g. mode toggles)
  // replace in-place with a crisp spring pop instead of replaying stale messages.
  useEffect(() => {
    pruneSupersededTransientToasts(mantineNotifications)
  }, [mantineNotifications])

  const activeToast: NotificationData | null =
    mantineNotifications.length > 0 ? mantineNotifications[mantineNotifications.length - 1] : null
  const activeToastKey = activeToast
    ? `${activeToast.id || 'toast'}:${String(activeToast.title || '')}:${typeof activeToast.message === 'string' ? activeToast.message : 'node'}:${activeToast.loading ? '1' : '0'}`
    : ''

  const noticeTimerRef = useRef<{ key: string; remainingMs: number; startedAt: number } | null>(null)
  const toastTimerRef = useRef<{ key: string; remainingMs: number; startedAt: number } | null>(null)
  const prevActiveSessionKeyRef = useRef<string | undefined>(activeSessionKey)
  const prevEventKeyRef = useRef<string>('')

  useEffect(() => registerIslandNotificationHost(), [])

  // Allow ESM workspace plugins (which bundle independently from domain/islandNotifications)
  // to push Dynamic Island notifications directly into the live host queue.
  useEffect(() => {
    const onIslandNotice = (event: Event) => {
      const detail = (event as CustomEvent<EventNotification & { __handled?: boolean }>).detail
      if (!detail || !detail.key || !detail.title) return
      detail.__handled = true
      pushIslandNotification(detail)
    }
    window.addEventListener('astrorder:island-notification', onIslandNotice)
    return () => window.removeEventListener('astrorder:island-notification', onIslandNotice)
  }, [])

  // Trigger subtle spring pop whenever the surfaced toast/event changes
  const surfacedEventKey = activeToast ? `toast:${activeToastKey}` : activeNotice ? `notice:${activeNotice.key}` : ''
  useEffect(() => {
    if (surfacedEventKey && surfacedEventKey !== prevEventKeyRef.current) {
      setPopSeq((n) => n + 1)
    }
    prevEventKeyRef.current = surfacedEventKey
  }, [surfacedEventKey])

  // Dismiss queued island notifications when the user switches into that session.
  useEffect(() => {
    const prev = prevActiveSessionKeyRef.current
    prevActiveSessionKeyRef.current = activeSessionKey
    if (!activeSessionKey || activeSessionKey === prev) return
    const sep = activeSessionKey.indexOf('::')
    if (sep > 0) {
      dismissIslandNotificationsForSession(
        activeSessionKey.slice(0, sep),
        activeSessionKey.slice(sep + 2),
      )
    }
  }, [activeSessionKey])

  const activeToastDurationMs = activeToast ? resolveIslandToastDurationMs(activeToast) : null
  const activeToastTone = activeToast ? resolveIslandToastTone(activeToast) : 'info'
  const activeToastRich = activeToast ? isRichIslandToast(activeToast) : false

  const activeNoticeDurationMs = activeNotice
    ? activeNotice.kind === 'task_completed'
      ? NOTICE_DURATION_COMPLETED_MS
      : NOTICE_DURATION_ALERT_MS
    : 0

  const countdownPaused = hoveredOrFocused || expanded

  // Screen reader announcement via ariaNotify() with live-region fallback
  useEffect(() => {
    if (activeToast) {
      const text = [extractPlainText(activeToast.title), extractPlainText(activeToast.message)]
        .filter(Boolean)
        .join('：')
      announceIslandMessage(text, activeToastTone === 'error' ? 'high' : 'normal', setLiveAnnouncement)
      return
    }
    if (activeNotice) {
      const text = [activeNotice.title, activeNotice.message].filter(Boolean).join('：')
      announceIslandMessage(
        `${text}。有可用操作`,
        activeNotice.kind === 'task_failed' ? 'high' : 'normal',
        setLiveAnnouncement,
      )
    }
  }, [activeNotice, activeToast, activeToastKey, activeToastTone])

  // Auto-dismiss timer for active Mantine toast
  useEffect(() => {
    if (!activeToast || activeToastDurationMs === null) {
      toastTimerRef.current = null
      return
    }
    let state = toastTimerRef.current
    if (!state || state.key !== activeToastKey) {
      state = { key: activeToastKey, remainingMs: activeToastDurationMs, startedAt: Date.now() }
      toastTimerRef.current = state
    }
    if (countdownPaused) return
    state.startedAt = Date.now()
    const delay = Math.max(NOTICE_RESUME_MIN_MS, state.remainingMs)
    const target = activeToast
    const timer = window.setTimeout(() => {
      if (toastTimerRef.current?.key === activeToastKey) {
        toastTimerRef.current = null
      }
      dismissMantineToast(target)
    }, delay)
    return () => {
      window.clearTimeout(timer)
      if (toastTimerRef.current?.key === activeToastKey) {
        const elapsed = Date.now() - toastTimerRef.current.startedAt
        toastTimerRef.current.remainingMs = Math.max(
          NOTICE_RESUME_MIN_MS,
          toastTimerRef.current.remainingMs - elapsed,
        )
      }
    }
  }, [activeToast, activeToastDurationMs, activeToastKey, countdownPaused])

  // Auto-dismiss timer for active session event notice (paused while a Mantine toast is foregrounded)
  useEffect(() => {
    if (!activeNotice || activeToast) {
      if (!activeNotice) noticeTimerRef.current = null
      return
    }
    const key = activeNotice.key
    const baseMs =
      activeNotice.kind === 'task_completed'
        ? NOTICE_DURATION_COMPLETED_MS
        : NOTICE_DURATION_ALERT_MS
    let state = noticeTimerRef.current
    if (!state || state.key !== key) {
      state = { key, remainingMs: baseMs, startedAt: Date.now() }
      noticeTimerRef.current = state
    }
    if (countdownPaused) {
      return
    }
    state.startedAt = Date.now()
    const delay = Math.max(NOTICE_RESUME_MIN_MS, state.remainingMs)
    const timer = window.setTimeout(() => {
      if (noticeTimerRef.current?.key === key) {
        noticeTimerRef.current = null
      }
      dismissIslandNotification(key)
    }, delay)
    return () => {
      window.clearTimeout(timer)
      if (noticeTimerRef.current?.key === key) {
        const elapsed = Date.now() - noticeTimerRef.current.startedAt
        noticeTimerRef.current.remainingMs = Math.max(
          NOTICE_RESUME_MIN_MS,
          noticeTimerRef.current.remainingMs - elapsed,
        )
      }
    }
  }, [activeNotice, activeToast, countdownPaused])

  const isChatSessionRoute = location.pathname.startsWith('/chat/') && !location.pathname.startsWith('/chat/group-')
  const isMonitorRoute = location.pathname.startsWith('/monitor')
  const isGroupsRoute = location.pathname.startsWith('/groups') || location.pathname.startsWith('/chat/group-')
  const isOfficeProfile = useIsOfficeProfile()
  const monitorPluginEnabled = usePluginSettingsStore((s) => s.isPluginEnabled(WORKSPACE_MONITOR_PLUGIN_ID))
  const canOpenMatrix = monitorPluginEnabled && !isOfficeProfile
  const { isUnread, markRead, markAllRead, latestNotices } = useSessionUnread(
    isChatSessionRoute ? activeSessionKey : undefined,
  )

  const sessionMap = useMemo(() => {
    const map = new Map<string, Session>()
    for (const session of sessions) {
      map.set(scopeKey(session.agent_id, session.id), session)
    }
    return map
  }, [sessions])

  // Pending approvals outside the currently open chat session (always surfaced on Welcome/Matrix/other routes)
  const pendingApprovals = useMemo(() => {
    return Object.values(approvalsMap).filter((approval) => {
      if (approval.state !== 'pending' || !approval.agent_id || !approval.session_id) return false
      const key = scopeKey(approval.agent_id, approval.session_id)
      if (isChatSessionRoute && activeSessionKey && key === activeSessionKey) return false
      return true
    })
  }, [activeSessionKey, approvalsMap, isChatSessionRoute])

  // Sessions in waiting_approval status that do not already have a pending approval item
  const waitingSessions = useMemo(() => {
    const coveredKeys = new Set(
      pendingApprovals.map((a) => scopeKey(a.agent_id || '', a.session_id || '')),
    )
    return sessions.filter((session) => {
      if (session.status !== 'waiting_approval') return false
      const key = scopeKey(session.agent_id, session.id)
      if (coveredKeys.has(key)) return false
      if (isChatSessionRoute && activeSessionKey && key === activeSessionKey) return false
      return true
    })
  }, [activeSessionKey, isChatSessionRoute, pendingApprovals, sessions])

  // Running sessions outside the currently open chat session (suppressed on Matrix where user already monitors live)
  const runningSessions = useMemo(() => {
    if (isMonitorRoute) return []
    return sessions.filter((session) => {
      if (session.archived) return false
      const key = scopeKey(session.agent_id, session.id)
      if (isChatSessionRoute && activeSessionKey && key === activeSessionKey) return false
      if (session.status === 'running') return true
      if (session.status === 'error' || session.status === 'waiting_approval') return false
      return liveStatuses[key] === 'running'
    })
  }, [activeSessionKey, isChatSessionRoute, isMonitorRoute, liveStatuses, sessions])

  const activeGroups = useMemo(() => {
    if (isGroupsRoute) return []
    return Object.values(botGroups).filter(groupHasActiveTask)
  }, [botGroups, isGroupsRoute])

  // Unread non-archived sessions (including Noosphere realm sessions) not already shown in attention/running lists
  const unreadSessions = useMemo(() => {
    const excludedKeys = new Set<string>()
    for (const approval of pendingApprovals) {
      if (approval.agent_id && approval.session_id) {
        excludedKeys.add(scopeKey(approval.agent_id, approval.session_id))
      }
    }
    for (const s of waitingSessions) {
      excludedKeys.add(scopeKey(s.agent_id, s.id))
    }
    for (const s of runningSessions) {
      excludedKeys.add(scopeKey(s.agent_id, s.id))
    }
    const list = sessions.filter((session) => {
      if (session.archived || isHiddenRailSession(session)) return false
      const key = scopeKey(session.agent_id, session.id)
      if (isChatSessionRoute && activeSessionKey && key === activeSessionKey) return false
      if (excludedKeys.has(key)) return false
      if (session.status === 'running' || session.status === 'waiting_approval') return false
      const liveStatus = liveStatuses[key]
      if (liveStatus === 'running' || liveStatus === 'waiting_approval') return false
      return isUnread(key)
    })
    list.sort((a, b) => {
      const noticeA = latestNotices[scopeKey(a.agent_id, a.id)]
      const noticeB = latestNotices[scopeKey(b.agent_id, b.id)]
      const cursorDiff = (noticeB?.cursor || 0) - (noticeA?.cursor || 0)
      if (cursorDiff !== 0) return cursorDiff
      const tsA = noticeA?.created_at || a.updated_at || ''
      const tsB = noticeB?.created_at || b.updated_at || ''
      return tsA < tsB ? 1 : tsA > tsB ? -1 : 0
    })
    return list
  }, [
    activeSessionKey,
    isChatSessionRoute,
    isUnread,
    latestNotices,
    liveStatuses,
    pendingApprovals,
    runningSessions,
    sessions,
    waitingSessions,
  ])

  const attentionCount = pendingApprovals.length + waitingSessions.length
  const activityCount = runningSessions.length + activeGroups.length
  const unreadCount = unreadSessions.length
  const hasAttention = attentionCount > 0
  const hasActivity = activityCount > 0
  const hasUnread = unreadCount > 0

  const passiveSignature = useMemo(() => {
    if (!hasActivity && !hasUnread) return ''
    return [
      ...runningSessions.map((s) => `run:${scopeKey(s.agent_id, s.id)}`).sort(),
      ...activeGroups.map((g) => `group:${g.id}`).sort(),
      ...unreadSessions
        .map((s) => {
          const k = scopeKey(s.agent_id, s.id)
          const n = latestNotices[k]
          return `unread:${k}:${n?.key || ''}:${n?.cursor || 0}`
        })
        .sort(),
    ].join('|')
  }, [activeGroups, hasActivity, hasUnread, latestNotices, runningSessions, unreadSessions])

  const hasToast = Boolean(activeToast)
  const hasNotice = Boolean(activeNotice)
  const isVisible =
    hasToast ||
    hasNotice ||
    hasAttention ||
    ((hasActivity || hasUnread) && dismissedSignature !== passiveSignature)

  // Close expanded tray on Escape or outside click
  useEffect(() => {
    if (!expanded) return
    const onKeyDown = (event: KeyboardEvent) => {
      if (event.key === 'Escape') setExpanded(false)
    }
    const onPointerDown = (event: PointerEvent) => {
      if (rootRef.current && !rootRef.current.contains(event.target as Node)) {
        setExpanded(false)
      }
    }
    document.addEventListener('keydown', onKeyDown)
    document.addEventListener('pointerdown', onPointerDown)
    return () => {
      document.removeEventListener('keydown', onKeyDown)
      document.removeEventListener('pointerdown', onPointerDown)
    }
  }, [expanded])

  const openSession = useCallback(
    (agentId: string, sessionId: string) => {
      setExpanded(false)
      navigate(`/chat/${encodeURIComponent(sessionId)}?agent_id=${encodeURIComponent(agentId)}`)
    },
    [navigate],
  )

  const openUnreadSession = useCallback(
    (session: Session) => {
      const key = scopeKey(session.agent_id, session.id)
      markRead(key)
      dismissIslandNotificationsForSession(session.agent_id, session.id)
      setExpanded(false)
      const notice = latestNotices[key]
      if (notice?.target_path) {
        navigate(notificationPath(notice, false))
        return
      }
      navigate(`/chat/${encodeURIComponent(session.id)}?agent_id=${encodeURIComponent(session.agent_id)}`)
    },
    [latestNotices, markRead, navigate],
  )

  const handleMarkAllUnreadRead = useCallback(() => {
    const keys = unreadSessions.map((s) => scopeKey(s.agent_id, s.id))
    markAllRead(keys)
    for (const s of unreadSessions) {
      dismissIslandNotificationsForSession(s.agent_id, s.id)
    }
    if (!hasAttention && !hasActivity) {
      setExpanded(false)
    }
  }, [hasActivity, hasAttention, markAllRead, unreadSessions])

  const handleDecision = useCallback(
    async (approval: Approval, action: 'approve' | 'cancel') => {
      if (!approval.agent_id || !approval.session_id) return
      const agent = agents[approval.agent_id]
      if (!agent?.capabilities.includes('approvals')) return
      if (busyApprovalIds[approval.id]) return

      setBusyApprovalIds((prev) => ({ ...prev, [approval.id]: true }))
      const id = newCommandId()
      const command: Command = {
        id,
        session_id: approval.session_id,
        agent_id: approval.agent_id,
        action,
        state: 'received',
        text: '',
        attachments: [],
        created_at: new Date().toISOString(),
        error: null,
        target_id: approval.target_id || approval.id,
      }
      const store = useAstrorderStore.getState()
      store.addOutbox(command, 'submitting')
      try {
        const result = await api.createCommand({
          id,
          agent_id: approval.agent_id,
          session_id: approval.session_id,
          action,
          text: '',
          attachment_ids: [],
          target_id: approval.target_id || approval.id,
        })
        store.mergeCommands([result])
        await queryClient.invalidateQueries({
          queryKey: ['astrorder', 'commands', approval.agent_id, approval.session_id],
        })
      } catch (error) {
        const msg = error instanceof Error ? error.message : '审批操作失败'
        store.markOutboxError(
          approval.agent_id,
          approval.session_id,
          id,
          msg,
          error instanceof ApiError && error.status < 500 ? 'failed' : 'unknown',
        )
        notifications.show({ color: 'red', message: msg })
      } finally {
        setBusyApprovalIds((prev) => {
          const next = { ...prev }
          delete next[approval.id]
          return next
        })
      }
    },
    [agents, busyApprovalIds, queryClient],
  )

  const openNoticeTarget = useCallback(
    (notice: EventNotification) => {
      dismissIslandNotification(notice.key)
      setExpanded(false)
      const noticeKey = !notice.group_id ? scopeKey(notice.agent_id, notice.session_id) : ''
      if (isChatSessionRoute && activeSessionKey && noticeKey && noticeKey === activeSessionKey) {
        return
      }
      navigate(notificationPath(notice, false))
    },
    [activeSessionKey, isChatSessionRoute, navigate],
  )

  if (!isVisible) {
    return (
      <>
        <SelfInbox placement="island" />
        <div className="attention-island-sr-live" aria-live="polite" aria-atomic="true">
          {liveAnnouncement}
        </div>
      </>
    )
  }

  const primaryApproval = pendingApprovals[0] || null
  const primaryWaitingSession = !primaryApproval ? waitingSessions[0] || null : null
  const primaryRunning = runningSessions[0] || null
  const primaryGroup = !primaryRunning ? activeGroups[0] || null : null
  const primaryUnread = !primaryApproval && !primaryWaitingSession && !primaryRunning && !primaryGroup
    ? unreadSessions[0] || null
    : null

  const primarySession = primaryApproval
    ? sessionMap.get(scopeKey(primaryApproval.agent_id || '', primaryApproval.session_id || ''))
    : primaryWaitingSession || primaryRunning || primaryUnread || null
  const primaryAgent = primaryApproval?.agent_id
    ? agents[primaryApproval.agent_id]
    : primarySession
      ? agents[primarySession.agent_id]
      : undefined
  const primaryCanDecide = Boolean(
    primaryApproval &&
      !isUserInput(primaryApproval) &&
      primaryAgent?.capabilities.includes('approvals'),
  )
  const primaryBusy = primaryApproval ? Boolean(busyApprovalIds[primaryApproval.id]) : false

  const noticeSession = activeNotice && !activeNotice.group_id
    ? sessionMap.get(scopeKey(activeNotice.agent_id, activeNotice.session_id))
    : undefined
  const noticeAgent = activeNotice?.agent_id ? agents[activeNotice.agent_id] : undefined
  const noticeCopy = activeNotice ? formatIslandNoticeCopy(activeNotice, noticeSession) : null
  const noticeAlreadyActive = Boolean(
    activeNotice &&
      !activeNotice.group_id &&
      isChatSessionRoute &&
      activeSessionKey &&
      scopeKey(activeNotice.agent_id, activeNotice.session_id) === activeSessionKey,
  )

  const toastToneClass =
    activeToastTone === 'error'
      ? 'notice-error'
      : activeToastTone === 'warning'
        ? 'notice-attention'
        : activeToastTone === 'success'
          ? 'notice-success'
          : 'notice-info'

  const noticeTone = activeNotice
    ? activeNotice.kind === 'task_failed'
      ? 'notice-error'
      : activeNotice.kind === 'approval_pending'
        ? 'notice-attention'
        : 'notice-success'
    : null

  const tone = hasToast
    ? toastToneClass
    : (noticeTone ?? (hasAttention ? 'attention' : hasActivity ? 'running' : 'unread'))
  const hasTrayContent = hasAttention || hasActivity || hasUnread

  // Determine physical size tier: compact pill (36px) -> compact toast (48px) -> tall rich capsule (62px+) -> unified expanded tray
  const sizeTierClass = expanded && hasTrayContent
    ? 'is-expanded-card'
    : hasToast
      ? activeToastRich
        ? 'is-tall'
        : 'is-compact-toast'
      : hasNotice || hasAttention
        ? 'is-tall'
        : 'is-compact-pill'

  const activeDurationStyle: CSSProperties | undefined = hasToast
    ? activeToastDurationMs !== null
      ? ({ '--island-notice-duration': `${activeToastDurationMs}ms` } as CSSProperties)
      : undefined
    : hasNotice
      ? ({ '--island-notice-duration': `${activeNoticeDurationMs}ms` } as CSSProperties)
      : undefined

  return (
    <>
      <SelfInbox placement="island" suppressed />
      <div
        className="attention-island-sr-live"
        aria-live={tone === 'notice-error' ? 'assertive' : 'polite'}
        aria-atomic="true"
      >
        {liveAnnouncement}
      </div>
      <div
        ref={rootRef}
        className={[
          'attention-island',
          `is-${tone}`,
          hasToast || hasNotice ? 'is-notice' : '',
          hasToast ? 'is-toast' : '',
          sizeTierClass,
          expanded ? 'is-expanded' : '',
          countdownPaused ? 'is-paused' : '',
        ]
          .filter(Boolean)
          .join(' ')}
        role="region"
        aria-label="星序灵动岛"
        onMouseEnter={() => setHoveredOrFocused(true)}
        onMouseLeave={() => setHoveredOrFocused(false)}
        onFocus={() => setHoveredOrFocused(true)}
        onBlur={(event) => {
          if (!rootRef.current?.contains(event.relatedTarget as Node | null)) {
            setHoveredOrFocused(false)
          }
        }}
      >
        <motion.div
          layout={!reducedMotion}
          initial={reducedMotion ? { opacity: 0 } : { opacity: 0, y: -12, scale: 0.82 }}
          animate={reducedMotion ? { opacity: 1 } : { opacity: 1, y: 0, scale: 1 }}
          transition={reducedMotion ? { duration: 0.14 } : ISLAND_SPRING}
          data-pop-seq={popSeq}
          className={[
            'attention-island-pill',
            'attention-island-shell',
            `is-${tone}`,
            sizeTierClass,
            popSeq > 0 ? (popSeq % 2 === 0 ? 'is-pop-even' : 'is-pop-odd') : '',
          ]
            .filter(Boolean)
            .join(' ')}
          style={activeDurationStyle}
        >
          <div className="attention-island-header-row">
            {activeToast ? (
              <motion.div
                key={`toast-body:${activeToastKey}:${popSeq}`}
                initial={reducedMotion ? { opacity: 0 } : { opacity: 0, scale: 0.92, y: -3 }}
                animate={reducedMotion ? { opacity: 1 } : { opacity: 1, scale: 1, y: 0 }}
                transition={reducedMotion ? { duration: 0.12 } : ISLAND_SPRING}
                className={`attention-island-toast-row${activeToastRich ? ' is-rich' : ''}`}
              >
                <span
                  className={`attention-island-toast-emblem is-${activeToastTone}${activeToastRich ? ' is-lg' : ''}`}
                  aria-hidden="true"
                >
                  {activeToastTone === 'loading' ? (
                    <Loader size={activeToastRich ? 14 : 12} color="currentColor" />
                  ) : activeToastTone === 'error' || activeToastTone === 'warning' ? (
                    <IconAlertTriangle size={activeToastRich ? 16 : 13} stroke={2.2} />
                  ) : activeToastTone === 'success' ? (
                    <IconCheck size={activeToastRich ? 16 : 13} stroke={2.5} />
                  ) : (
                    <IconInfoCircle size={activeToastRich ? 16 : 13} stroke={2.1} />
                  )}
                </span>

                <div className="attention-island-toast-body">
                  {activeToast.title && (
                    <div className="attention-island-toast-title">{activeToast.title}</div>
                  )}
                  <div className={`attention-island-toast-message${activeToast.title ? ' has-title' : ''}`}>
                    {activeToast.message}
                  </div>
                </div>

                {mantineNotifications.length > 1 && (
                  <span
                    className="attention-island-count"
                    aria-label={`还有 ${mantineNotifications.length - 1} 条通知`}
                  >
                    +{mantineNotifications.length - 1}
                  </span>
                )}

                <div className="attention-island-inline-actions">
                  {hasTrayContent && (
                    <Tooltip label={expanded ? '收起后台动态' : '查看后台动态'} withArrow>
                      <ActionIcon
                        size="xs"
                        variant="subtle"
                        color="gray"
                        radius="xl"
                        aria-expanded={expanded}
                        aria-label={expanded ? '收起后台动态' : '查看后台动态'}
                        onClick={() => setExpanded((v) => !v)}
                      >
                        {expanded ? <IconChevronUp size={12} /> : <IconChevronDown size={12} />}
                      </ActionIcon>
                    </Tooltip>
                  )}
                  {activeToast.withCloseButton !== false && (
                    <Tooltip label="关闭通知" withArrow>
                      <ActionIcon
                        size="xs"
                        variant="subtle"
                        color="gray"
                        radius="xl"
                        aria-label="关闭通知"
                        onClick={() => dismissMantineToast(activeToast)}
                      >
                        <IconX size={12} />
                      </ActionIcon>
                    </Tooltip>
                  )}
                </div>
              </motion.div>
            ) : activeNotice && noticeCopy ? (
              <motion.div
                key={`notice-body:${activeNotice.key}`}
                initial={reducedMotion ? { opacity: 0 } : { opacity: 0, scale: 0.92, y: -3 }}
                animate={reducedMotion ? { opacity: 1 } : { opacity: 1, scale: 1, y: 0 }}
                transition={reducedMotion ? { duration: 0.12 } : ISLAND_SPRING}
                className="attention-island-event-row"
              >
                <UnstyledButton
                  className="attention-island-trigger attention-island-notice-trigger"
                  onClick={() => openNoticeTarget(activeNotice)}
                  aria-label={`${noticeCopy.title} ${noticeCopy.detail}${noticeAlreadyActive ? '' : '，点击跳转'}`}
                >
                  <span className={`attention-island-notice-badge is-lg is-${noticeTone}`} aria-hidden="true">
                    {activeNotice.kind === 'task_failed' ? (
                      <IconAlertTriangle size={15} stroke={2.2} />
                    ) : activeNotice.kind === 'approval_pending' ? (
                      <IconMessageQuestion size={15} stroke={2.2} />
                    ) : (
                      <IconCheck size={15} stroke={2.5} />
                    )}
                  </span>

                  <span className="attention-island-copy is-stacked">
                    <span className="attention-island-title-line">
                      {noticeAgent && !activeNotice.group_id ? (
                        <span className="attention-island-brand" aria-hidden="true">
                          <AgentBrandIcon kind={noticeAgent.kind} size={13} />
                        </span>
                      ) : activeNotice.group_id ? (
                        <IconUsers size={13} className="attention-island-icon-run" aria-hidden="true" />
                      ) : null}
                      <strong className="attention-island-title">{noticeCopy.title}</strong>
                    </span>
                    {noticeCopy.detail && (
                      <span className="attention-island-detail is-subline">{noticeCopy.detail}</span>
                    )}
                  </span>

                  {islandNotices.length > 1 && (
                    <span className="attention-island-count" aria-label={`还有 ${islandNotices.length - 1} 条通知`}>
                      +{islandNotices.length - 1}
                    </span>
                  )}
                </UnstyledButton>

                <div className="attention-island-inline-actions">
                  {!noticeAlreadyActive && (
                    <Button
                      size="compact-xs"
                      color={
                        activeNotice.kind === 'task_failed'
                          ? 'red'
                          : activeNotice.kind === 'approval_pending'
                            ? 'yellow'
                            : 'teal'
                      }
                      variant="light"
                      radius="xl"
                      onClick={() => openNoticeTarget(activeNotice)}
                      rightSection={<IconArrowRight size={12} />}
                    >
                      前往
                    </Button>
                  )}
                  {hasTrayContent && (
                    <Tooltip label={expanded ? '收起后台动态' : '查看后台动态'} withArrow>
                      <ActionIcon
                        size="xs"
                        variant="subtle"
                        color="gray"
                        radius="xl"
                        aria-expanded={expanded}
                        aria-label={expanded ? '收起后台动态' : '查看后台动态'}
                        onClick={() => setExpanded((v) => !v)}
                      >
                        {expanded ? <IconChevronUp size={12} /> : <IconChevronDown size={12} />}
                      </ActionIcon>
                    </Tooltip>
                  )}
                  <Tooltip label="关闭通知" withArrow>
                    <ActionIcon
                      size="xs"
                      variant="subtle"
                      color="gray"
                      radius="xl"
                      aria-label="关闭通知"
                      onClick={() => dismissIslandNotification(activeNotice.key)}
                    >
                      <IconX size={12} />
                    </ActionIcon>
                  </Tooltip>
                </div>
              </motion.div>
            ) : (
              <div className="attention-island-status-row">
                <UnstyledButton
                  className="attention-island-trigger"
                  onClick={() => setExpanded((v) => !v)}
                  aria-expanded={expanded}
                  aria-label={
                    hasAttention
                      ? `展开待处理审批，共 ${attentionCount} 项`
                      : hasActivity && hasUnread
                        ? `展开运行中与未读会话，${activityCount} 项运行中，${unreadCount} 个未读`
                        : hasActivity
                          ? `展开运行中会话，共 ${activityCount} 项`
                          : `展开未读回复，共 ${unreadCount} 个会话`
                  }
                >
                  {hasAttention ? (
                    <span className="attention-island-notice-badge is-lg is-notice-attention" aria-hidden="true">
                      <IconAlertTriangle size={15} stroke={2.2} />
                    </span>
                  ) : (
                    <>
                      <span className={`attention-island-dot is-${tone}`} aria-hidden="true" />
                      {primaryAgent ? (
                        <span className="attention-island-brand" aria-hidden="true">
                          <AgentBrandIcon kind={primaryAgent.kind} size={14} />
                        </span>
                      ) : primaryGroup ? (
                        <IconUsers size={14} className="attention-island-icon-run" aria-hidden="true" />
                      ) : primaryUnread ? (
                        <IconMessageCircle size={14} className="attention-island-icon-unread" aria-hidden="true" />
                      ) : (
                        <IconBolt size={14} className="attention-island-icon-run" aria-hidden="true" />
                      )}
                    </>
                  )}

                  <span className={`attention-island-copy${hasAttention ? ' is-stacked' : ''}`}>
                    {primaryApproval ? (
                      <>
                        <span className="attention-island-title-line">
                          {primaryAgent && (
                            <span className="attention-island-brand" aria-hidden="true">
                              <AgentBrandIcon kind={primaryAgent.kind} size={13} />
                            </span>
                          )}
                          <strong className="attention-island-title">
                            {primarySession ? displaySessionTitle(primarySession) : '待审批'}
                          </strong>
                        </span>
                        <span className="attention-island-detail is-subline">{approvalSummary(primaryApproval)}</span>
                      </>
                    ) : primaryWaitingSession ? (
                      <>
                        <strong className="attention-island-title">{displaySessionTitle(primaryWaitingSession)}</strong>
                        <span className="attention-island-detail is-subline">等待确认</span>
                      </>
                    ) : primaryRunning ? (
                      <>
                        <strong className="attention-island-title">
                          {runningSessions.length > 1
                            ? `${runningSessions.length} 个会话运行中`
                            : displaySessionTitle(primaryRunning)}
                        </strong>
                        {hasUnread ? (
                          <>
                            <span className="attention-island-sep" aria-hidden="true">·</span>
                            <span className="attention-island-detail is-unread-summary">
                              {runningSessions.length === 1 ? `运行中 · ${unreadCount} 未读` : `${unreadCount} 未读`}
                            </span>
                          </>
                        ) : runningSessions.length === 1 ? (
                          <>
                            <span className="attention-island-sep" aria-hidden="true">·</span>
                            <span className="attention-island-detail">正在执行</span>
                          </>
                        ) : null}
                      </>
                    ) : primaryGroup ? (
                      <>
                        <strong className="attention-island-title">{primaryGroup.name || '群聊协作'}</strong>
                        <span className="attention-island-sep" aria-hidden="true">·</span>
                        <span className="attention-island-detail">
                          {hasUnread ? `接力进行中 · ${unreadCount} 未读` : '接力进行中'}
                        </span>
                      </>
                    ) : primaryUnread ? (
                      unreadCount > 1 ? (
                        <strong className="attention-island-title">{unreadCount} 个未读回复</strong>
                      ) : (
                        <>
                          <strong className="attention-island-title">{displaySessionTitle(primaryUnread)}</strong>
                          <span className="attention-island-sep" aria-hidden="true">·</span>
                          <span className="attention-island-detail">有新回复</span>
                        </>
                      )
                    ) : null}
                  </span>

                  {(attentionCount > 1 || (hasAttention && (hasActivity || hasUnread))) && (
                    <span className="attention-island-count">{attentionCount}</span>
                  )}

                  <span className="attention-island-chevron" aria-hidden="true">
                    {expanded ? <IconChevronUp size={13} /> : <IconChevronDown size={13} />}
                  </span>
                </UnstyledButton>

                <div className="attention-island-inline-actions">
                  {primaryApproval && primaryCanDecide && (
                    <>
                      <Button
                        size="compact-xs"
                        color="violet"
                        variant="filled"
                        radius="xl"
                        loading={primaryBusy}
                        onClick={() => void handleDecision(primaryApproval, 'approve')}
                        leftSection={<IconCheck size={12} />}
                      >
                        批准
                      </Button>
                      <Button
                        size="compact-xs"
                        color="gray"
                        variant="subtle"
                        radius="xl"
                        disabled={primaryBusy}
                        onClick={() => void handleDecision(primaryApproval, 'cancel')}
                      >
                        拒绝
                      </Button>
                    </>
                  )}
                  {primaryApproval && !primaryCanDecide && primaryApproval.agent_id && primaryApproval.session_id && (
                    <Button
                      size="compact-xs"
                      color="yellow"
                      variant="light"
                      radius="xl"
                      onClick={() => openSession(primaryApproval.agent_id!, primaryApproval.session_id!)}
                      rightSection={<IconArrowRight size={12} />}
                    >
                      {isUserInput(primaryApproval) ? '回答' : '查看'}
                    </Button>
                  )}
                  {!primaryApproval && primaryWaitingSession && (
                    <Button
                      size="compact-xs"
                      color="yellow"
                      variant="light"
                      radius="xl"
                      onClick={() => openSession(primaryWaitingSession.agent_id, primaryWaitingSession.id)}
                      rightSection={<IconArrowRight size={12} />}
                    >
                      查看
                    </Button>
                  )}
                  {!hasAttention && (
                    <Tooltip label="暂时收起状态提示" withArrow>
                      <ActionIcon
                        size="xs"
                        variant="subtle"
                        color="gray"
                        radius="xl"
                        aria-label="暂时收起状态提示"
                        onClick={() => {
                          setExpanded(false)
                          setDismissedSignature(passiveSignature)
                        }}
                      >
                        <IconX size={12} />
                      </ActionIcon>
                    </Tooltip>
                  )}
                </div>
              </div>
            )}
          </div>

          {/* Unified single-capsule expanded tray — morphs directly inside the island! */}
          <AnimatePresence initial={false}>
            {expanded && hasTrayContent && (
              <motion.div
                key="island-tray"
                initial={reducedMotion ? { opacity: 0 } : { opacity: 0, height: 0 }}
                animate={reducedMotion ? { opacity: 1 } : { opacity: 1, height: 'auto' }}
                exit={reducedMotion ? { opacity: 0 } : { opacity: 0, height: 0 }}
                transition={reducedMotion ? { duration: 0.12 } : { type: 'spring', stiffness: 380, damping: 30 }}
                style={{ overflow: 'hidden', width: '100%' }}
              >
                <div
                  className="attention-island-tray"
                  role="dialog"
                  aria-label="跨会话实时动态"
                >
                  <Stack gap="xs">
                    {pendingApprovals.length > 0 && (
                      <div className="attention-tray-section">
                        <Group justify="space-between" mb={6}>
                          <Text size="xs" fw={700} c="dimmed">待审批请求</Text>
                          <Badge size="xs" variant="light" color="yellow">{pendingApprovals.length}</Badge>
                        </Group>
                        <Stack gap={6}>
                          {pendingApprovals.map((approval) => {
                            const session = sessionMap.get(scopeKey(approval.agent_id || '', approval.session_id || ''))
                            const agent = approval.agent_id ? agents[approval.agent_id] : undefined
                            const question = isUserInput(approval)
                            const canDecide = !question && agent?.capabilities.includes('approvals') === true
                            const busy = Boolean(busyApprovalIds[approval.id])
                            return (
                              <div key={approval.id} className="attention-tray-item is-attention">
                                <Group justify="space-between" align="flex-start" wrap="nowrap" gap="xs">
                                  <Group gap={6} wrap="nowrap" style={{ minWidth: 0, flex: 1 }}>
                                    {question ? (
                                      <IconMessageQuestion size={15} className="attention-island-icon-warn" />
                                    ) : (
                                      <AgentBrandIcon kind={agent?.kind} size={14} />
                                    )}
                                    <Text size="xs" fw={650} truncate>
                                      {session ? displaySessionTitle(session) : '会话审批'}
                                    </Text>
                                  </Group>
                                  {approval.agent_id && approval.session_id && (
                                    <Button
                                      size="compact-xs"
                                      variant="subtle"
                                      color="violet"
                                      onClick={() => openSession(approval.agent_id!, approval.session_id!)}
                                    >
                                      跳转
                                    </Button>
                                  )}
                                </Group>
                                <Text size="xs" c="dimmed" lineClamp={2} mt={3}>
                                  {approval.title || approval.detail || '等待授权确认'}
                                </Text>
                                {approval.detail && approval.title && approval.detail !== approval.title && (
                                  <code className="attention-tray-code">{approval.detail}</code>
                                )}
                                <Group justify="flex-end" gap={6} mt={6}>
                                  {canDecide ? (
                                    <>
                                      <Button
                                        size="compact-xs"
                                        variant="subtle"
                                        color="gray"
                                        disabled={busy}
                                        onClick={() => void handleDecision(approval, 'cancel')}
                                      >
                                        拒绝
                                      </Button>
                                      <Button
                                        size="compact-xs"
                                        color="violet"
                                        loading={busy}
                                        leftSection={<IconCheck size={12} />}
                                        onClick={() => void handleDecision(approval, 'approve')}
                                      >
                                        批准执行
                                      </Button>
                                    </>
                                  ) : (
                                    approval.agent_id && approval.session_id && (
                                      <Button
                                        size="compact-xs"
                                        color="yellow"
                                        variant="light"
                                        onClick={() => openSession(approval.agent_id!, approval.session_id!)}
                                        rightSection={<IconArrowRight size={12} />}
                                      >
                                        {question ? '前往回答' : '查看详情'}
                                      </Button>
                                    )
                                  )}
                                </Group>
                              </div>
                            )
                          })}
                        </Stack>
                      </div>
                    )}

                    {waitingSessions.length > 0 && (
                      <div className="attention-tray-section">
                        <Text size="xs" fw={700} c="dimmed" mb={6}>等待确认会话</Text>
                        <Stack gap={4}>
                          {waitingSessions.map((session) => (
                            <UnstyledButton
                              key={scopeKey(session.agent_id, session.id)}
                              className="attention-tray-row"
                              onClick={() => openSession(session.agent_id, session.id)}
                            >
                              <Group gap={8} wrap="nowrap" style={{ minWidth: 0, flex: 1 }}>
                                <AgentBrandIcon kind={agents[session.agent_id]?.kind} size={14} />
                                <Text size="xs" fw={600} truncate>{displaySessionTitle(session)}</Text>
                              </Group>
                              <Badge size="xs" variant="light" color="yellow">待确认</Badge>
                            </UnstyledButton>
                          ))}
                        </Stack>
                      </div>
                    )}

                    {(runningSessions.length > 0 || activeGroups.length > 0) && (
                      <div className="attention-tray-section">
                        <Group justify="space-between" mb={6}>
                          <Text size="xs" fw={700} c="dimmed">后台运行中</Text>
                          {canOpenMatrix && (
                            <Button
                              size="compact-xs"
                              variant="subtle"
                              color="violet"
                              leftSection={<IconLayoutGrid size={12} />}
                              onClick={() => {
                                setExpanded(false)
                                navigate('/monitor')
                              }}
                            >
                              进入矩阵
                            </Button>
                          )}
                        </Group>
                        <Stack gap={4}>
                          {runningSessions.slice(0, 5).map((session) => (
                            <UnstyledButton
                              key={scopeKey(session.agent_id, session.id)}
                              className="attention-tray-row"
                              onClick={() => openSession(session.agent_id, session.id)}
                            >
                              <Group gap={8} wrap="nowrap" style={{ minWidth: 0, flex: 1 }}>
                                <AgentBrandIcon kind={agents[session.agent_id]?.kind} size={14} />
                                <Text size="xs" fw={550} truncate>{displaySessionTitle(session)}</Text>
                                {session.project_name && (
                                  <Text size="xs" c="dimmed" truncate style={{ maxWidth: 96 }}>
                                    {session.project_name}
                                  </Text>
                                )}
                              </Group>
                              <span className="attention-running-pill">运行中</span>
                            </UnstyledButton>
                          ))}
                          {activeGroups.map((group) => (
                            <UnstyledButton
                              key={group.id}
                              className="attention-tray-row"
                              onClick={() => {
                                setExpanded(false)
                                navigate(`/groups/${encodeURIComponent(group.id)}`)
                              }}
                            >
                              <Group gap={8} wrap="nowrap" style={{ minWidth: 0, flex: 1 }}>
                                <IconUsers size={14} color="var(--astr-indigo)" />
                                <Text size="xs" fw={550} truncate>{group.name || '群聊协作'}</Text>
                              </Group>
                              <span className="attention-running-pill">接力中</span>
                            </UnstyledButton>
                          ))}
                        </Stack>
                      </div>
                    )}

                    {unreadSessions.length > 0 && (
                      <div className="attention-tray-section" data-testid="attention-unread-section">
                        <Group justify="space-between" mb={6}>
                          <Group gap={6} wrap="nowrap">
                            <Text size="xs" fw={700} c="dimmed">未读回复</Text>
                            <Badge size="xs" variant="light" color="blue">{unreadSessions.length}</Badge>
                          </Group>
                          <Button
                            size="compact-xs"
                            variant="subtle"
                            color="gray"
                            leftSection={<IconChecks size={12} />}
                            onClick={handleMarkAllUnreadRead}
                          >
                            全部已读
                          </Button>
                        </Group>
                        <Stack gap={4}>
                          {unreadSessions.map((session) => {
                            const key = scopeKey(session.agent_id, session.id)
                            const subtitle = unreadSessionSubtitle(session)
                            const notice = latestNotices[key]
                            const isErrorNotice = notice?.kind === 'task_failed'
                            return (
                              <UnstyledButton
                                key={key}
                                className="attention-tray-row"
                                onClick={() => openUnreadSession(session)}
                              >
                                <Group gap={8} wrap="nowrap" style={{ minWidth: 0, flex: 1 }}>
                                  <AgentBrandIcon kind={agents[session.agent_id]?.kind} size={14} />
                                  <span className="attention-tray-row-copy">
                                    <Text size="xs" fw={600} truncate>{displaySessionTitle(session)}</Text>
                                    {subtitle && (
                                      <Text size="11px" c="dimmed" truncate>{subtitle}</Text>
                                    )}
                                  </span>
                                </Group>
                                <span className={`attention-unread-pill${isErrorNotice ? ' is-error' : ''}`}>
                                  <span className="attention-unread-pill-dot" aria-hidden="true" />
                                  {isErrorNotice ? '异常' : '未读'}
                                </span>
                              </UnstyledButton>
                            )
                          })}
                        </Stack>
                      </div>
                    )}
                  </Stack>
                </div>
              </motion.div>
            )}
          </AnimatePresence>

          {/* Countdown hairline along the bottom curve */}
          {hasToast && activeToastDurationMs !== null ? (
            <span
              key={`progress:toast:${activeToastKey}:${popSeq}`}
              className={`attention-island-progress is-${toastToneClass}`}
              aria-hidden="true"
            />
          ) : !hasToast && hasNotice && activeNotice ? (
            <span
              key={`progress:${activeNotice.key}`}
              className={`attention-island-progress is-${noticeTone}`}
              aria-hidden="true"
            />
          ) : null}
        </motion.div>
      </div>
    </>
  )
}
