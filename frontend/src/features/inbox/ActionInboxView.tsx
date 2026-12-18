import { useCallback, useEffect, useMemo, useState } from 'react'
import { Badge, Button, Group, Modal, Stack, Switch, Text, TextInput, Textarea } from '@mantine/core'
import { notifications } from '@mantine/notifications'
import { useQueryClient } from '@tanstack/react-query'
import {
  IconAlertTriangle,
  IconArrowBackUp,
  IconArrowRight,
  IconBell,
  IconBolt,
  IconCalendarEvent,
  IconCheck,
  IconChecks,
  IconClock,
  IconCopy,
  IconFileText,
  IconInbox,
  IconLink,
  IconMessageForward,
  IconMessageQuestion,
  IconMicrophone,
  IconPencil,
  IconPlus,
  IconRepeat,
  IconSearch,
  IconSend,
  IconShieldCheck,
  IconTrash,
  IconX,
} from '@tabler/icons-react'
import {
  ApiError,
  api,
  type MeetingActionItem,
  type OfficeTodoItem,
  type TodoFeedbackDecision,
} from '../../api/client'
import { AgentBrandIcon } from '../../components/AgentBrandIcon'
import { ArtifactReviewCard } from '../../components/ArtifactReviewCard'
import { AsyncUserInputCard } from '../../components/AsyncUserInputCard'
import { CronBuilder } from '../../components/CronBuilder'
import { DEFAULT_CRON_TIMEZONE, describeCronZh, parseCron } from '../../components/cronParser'
import { UserInputCard } from '../../components/UserInputCard'
import { formatRelativeTime, sessionActivityStatus } from '../../components/sessionRailModel'
import type { ActionInboxItem, ActionInboxKind } from '../../domain/actionInbox'
import { newCommandId, scopeKey } from '../../domain/semantics'
import type { Command, SessionSchedule, SessionScheduleInput } from '../../domain/types'
import { selectSessions, useAstrorderStore } from '../../state/store'
import { useShallow } from 'zustand/react/shallow'
import { useIsOfficeProfile } from '../office/appProfile'
import { artifactViewerRegistry } from '../sidecar/registry'
import { resolveArtifactFromPath } from '../sidecar/resolver'
import { useSidecarStore } from '../sidecar/sidecarStore'
import { formatWeekdayMask } from '../../hooks/useSessionSchedules'
import { isDueTodayOrOverdue, isOverdue, useActionInbox } from './useActionInbox'
import {
  buildReminderSchedulePayload,
  createEmptyReminderDraft,
  formatReminderHumanSummary,
  isPatrolAlertSchedule,
  isPatrolOkSchedule,
  REMINDER_WEEKDAY_ITEMS,
  sortSchedulesForInbox,
  validateReminderDraft,
  type PatrolSessionSchedule,
  type ReminderDraft,
  type ReminderTriggerMode,
} from './scheduleReminderHelper'
import './actionInbox.css'

export type InboxFilter = 'all' | 'today' | 'todo' | 'meeting' | 'schedule' | 'agent' | 'done'

function kindBadge(kind: ActionInboxKind): { label: string; color: string } {
  switch (kind) {
    case 'approval':
      return { label: '待审批', color: 'yellow' }
    case 'question':
      return { label: '待回答', color: 'violet' }
    case 'error':
      return { label: '异常', color: 'red' }
    case 'ready':
      return { label: '待验收', color: 'teal' }
  }
}

function priorityLabel(p?: string): string {
  if (p === 'high') return '高'
  if (p === 'low') return '低'
  return '中'
}

const WEEKDAY_LABEL_MAP: Record<string, string> = {
  mon: '周一',
  tue: '周二',
  wed: '周三',
  thu: '周四',
  fri: '周五',
  sat: '周六',
  sun: '周日',
}

function formatTodoRecurrenceLabel(rec?: string): string {
  const clean = (rec || '').trim().toLowerCase()
  if (!clean) return ''
  if (clean === 'daily') return '每天'
  if (clean === 'weekdays') return '工作日'
  if (clean === 'weekly') return '每周'
  if (clean === 'monthly') return '每月'
  if (clean.startsWith('weekly:')) {
    const parts = clean
      .slice('weekly:'.length)
      .split(',')
      .map((p) => WEEKDAY_LABEL_MAP[p.trim()] || p.trim())
      .filter(Boolean)
    return parts.length > 0 ? `每${parts.join('、')}` : clean
  }
  if (clean.startsWith('monthly:')) {
    return `每月${clean.slice('monthly:'.length)}日`
  }
  return rec || ''
}

function formatTodoReminderLabel(reminderAt?: string, sentAt?: string): string {
  if (!reminderAt) return ''
  const d = new Date(reminderAt)
  if (Number.isNaN(d.getTime())) return reminderAt
  const mm = String(d.getMonth() + 1).padStart(2, '0')
  const dd = String(d.getDate()).padStart(2, '0')
  const hh = String(d.getHours()).padStart(2, '0')
  const min = String(d.getMinutes()).padStart(2, '0')
  return `${mm}-${dd} ${hh}:${min}${sentAt ? ' · 已提醒' : ''}`
}

function toDatetimeLocalValue(rfc3339?: string): string {
  if (!rfc3339) return ''
  const d = new Date(rfc3339)
  if (Number.isNaN(d.getTime())) return ''
  const pad = (n: number) => String(n).padStart(2, '0')
  return `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())}T${pad(d.getHours())}:${pad(d.getMinutes())}`
}

function fromDatetimeLocalValue(localVal: string): string {
  const trimmed = localVal.trim()
  if (!trimmed) return ''
  const d = new Date(trimmed)
  if (Number.isNaN(d.getTime())) return ''
  return d.toISOString()
}

function parseTodoSessionKey(raw?: string): { agentId: string; sessionId: string } | null {
  const clean = (raw || '').trim()
  const idx = clean.indexOf('::')
  if (idx <= 0 || idx + 2 >= clean.length) return null
  return { agentId: clean.slice(0, idx), sessionId: clean.slice(idx + 2) }
}

function todoSourceBasename(rawPath: string): string {
  const norm = rawPath.trim().replaceAll('\\', '/').replace(/\/+$/, '')
  const idx = norm.lastIndexOf('/')
  return idx >= 0 ? norm.slice(idx + 1) || rawPath : norm
}

function formatScheduleCadence(s: SessionSchedule): string {
  if (s.schedule_kind === 'interval' && s.interval_minutes) return `每 ${s.interval_minutes} 分钟`
  if (s.schedule_kind === 'daily' && s.daily_time) return `每天 ${s.daily_time}`
  if (s.schedule_kind === 'weekly' && s.daily_time) {
    return `${formatWeekdayMask(s.weekday_mask)} ${s.daily_time}`
  }
  if (s.schedule_kind === 'once' && s.run_at) return `单次 ${s.run_at.slice(0, 16).replace('T', ' ')}`
  if (s.cron_expr) {
    const parsed = parseCron(s.cron_expr)
    return parsed.ok ? describeCronZh(parsed.parsed) : s.cron_expr
  }
  return '定时任务'
}

export interface ActionInboxViewProps {
  compact?: boolean
  initialFilter?: InboxFilter
  onFilterChange?: (filter: InboxFilter) => void
  onOpenSession: (agentId: string, sessionId: string) => void
}

export function ActionInboxView({
  compact = false,
  initialFilter = 'all',
  onFilterChange,
  onOpenSession,
}: ActionInboxViewProps) {
  const queryClient = useQueryClient()
  const isOfficeProfile = useIsOfficeProfile()
  const {
    items,
    meetingActions,
    doneMeetingActions,
    openTodos,
    doneTodos,
    schedules,
    markRead,
  } = useActionInbox()
  const sessions = useAstrorderStore(useShallow(selectSessions))
  const projects = useAstrorderStore((state) => state.projects)
  const commandsMap = useAstrorderStore((state) => state.commands)

  const [filter, setFilter] = useState<InboxFilter>(initialFilter)
  useEffect(() => {
    setFilter(initialFilter)
  }, [initialFilter])
  const selectFilter = (next: InboxFilter) => {
    setFilter(next)
    onFilterChange?.(next)
  }
  const [searchQuery, setSearchQuery] = useState('')
  const [priorityFilter, setPriorityFilter] = useState<'all' | 'high' | 'medium' | 'low'>('all')
  const [busyIds, setBusyIds] = useState<Record<string, boolean>>({})
  const [replyDrafts, setReplyDrafts] = useState<Record<string, string>>({})

  // Quick-add personal todo bar
  const [newTitle, setNewTitle] = useState('')
  const [newPriority, setNewPriority] = useState<'high' | 'medium' | 'low'>('medium')
  const [newDueDate, setNewDueDate] = useState('')
  const [newWorkspace, setNewWorkspace] = useState('')
  const [addingTodo, setAddingTodo] = useState(false)

  // Inline edit state for personal todo & meeting action item
  const [editingTodoId, setEditingTodoId] = useState<string | null>(null)
  const [editTodoTitle, setEditTodoTitle] = useState('')
  const [editTodoNote, setEditTodoNote] = useState('')
  const [editTodoPriority, setEditTodoPriority] = useState<'high' | 'medium' | 'low'>('medium')
  const [editTodoDue, setEditTodoDue] = useState('')
  const [editTodoReminder, setEditTodoReminder] = useState('')
  const [editTodoRecurrence, setEditTodoRecurrence] = useState('')

  // One-click decision calibration state (shared across personal todos & meeting action items)
  const [calibratingTodoId, setCalibratingTodoId] = useState<string | null>(null)
  const [calibratingMtgId, setCalibratingMtgId] = useState<string | null>(null)
  const [calibrationNote, setCalibrationNote] = useState('')

  const [editingMtgId, setEditingMtgId] = useState<string | null>(null)
  const [editMtgText, setEditMtgText] = useState('')
  const [editMtgNote, setEditMtgNote] = useState('')
  const [editMtgOwner, setEditMtgOwner] = useState('')
  const [editMtgDue, setEditMtgDue] = useState('')
  const [editMtgPriority, setEditMtgPriority] = useState<'high' | 'medium' | 'low'>('medium')
  const [editMtgReminder, setEditMtgReminder] = useState('')
  const [editMtgRecurrence, setEditMtgRecurrence] = useState('')

  // Dispatch-to-AI-chat session picker modal
  const [dispatchTask, setDispatchTask] = useState<{ title: string; prompt: string } | null>(null)
  const [dispatchSearch, setDispatchSearch] = useState('')

  // Create scheduled reminder modal
  const [reminderModalOpen, setReminderModalOpen] = useState(false)
  const [reminderDraft, setReminderDraft] = useState<ReminderDraft>(() => createEmptyReminderDraft())
  const [reminderSaving, setReminderSaving] = useState(false)
  const [reminderError, setReminderError] = useState<string | null>(null)

  const runningCount = useMemo(
    () => sessions.filter((s) => sessionActivityStatus(s) === 'running').length,
    [sessions],
  )

  const todayCount = useMemo(() => {
    const dueTodos = openTodos.filter((t) => isDueTodayOrOverdue(t.due_date) || t.priority === 'high').length
    const dueMeetings = meetingActions.filter((a) => isDueTodayOrOverdue(a.due_date) || a.priority === 'high').length
    return dueTodos + dueMeetings
  }, [meetingActions, openTodos])

  const patrolAlertSchedules = useMemo<PatrolSessionSchedule[]>(
    () => schedules.filter((s) => isPatrolAlertSchedule(s)).map((s) => s as PatrolSessionSchedule),
    [schedules],
  )

  const tabs = useMemo<Array<{ id: InboxFilter; label: string; count: number }>>(() => {
    const list: Array<{ id: InboxFilter; label: string; count: number }> = [
      {
        id: 'all',
        label: '全部',
        count: openTodos.length + meetingActions.length + items.length + patrolAlertSchedules.length,
      },
      { id: 'today', label: '今天 / 逾期', count: todayCount },
      { id: 'todo', label: '个人待办', count: openTodos.length },
      { id: 'meeting', label: '会议行动项', count: meetingActions.length },
      { id: 'schedule', label: '定时提醒', count: schedules.filter((s) => s.enabled).length },
    ]
    if (!isOfficeProfile || items.length > 0) {
      list.push({ id: 'agent', label: isOfficeProfile ? 'AI 待确认' : 'Agent 待决策', count: items.length })
    }
    list.push({ id: 'done', label: '已完成', count: doneTodos.length + doneMeetingActions.length })
    return list
  }, [
    doneMeetingActions.length,
    doneTodos.length,
    isOfficeProfile,
    items.length,
    meetingActions.length,
    openTodos.length,
    patrolAlertSchedules.length,
    schedules,
    todayCount,
  ])

  const normalizedQuery = searchQuery.trim().toLowerCase()

  const matchesSearchAndPriority = useCallback(
    (text: string, extra: string, priority?: string) => {
      if (priorityFilter !== 'all' && (priority || 'medium') !== priorityFilter) return false
      if (!normalizedQuery) return true
      return text.toLowerCase().includes(normalizedQuery) || extra.toLowerCase().includes(normalizedQuery)
    },
    [normalizedQuery, priorityFilter],
  )

  const projectNameByKey = useMemo(() => {
    const map = new Map<string, string>()
    for (const p of Object.values(projects)) {
      const label = p.project_name || p.workspace || p.project_id
      if (p.project_id) map.set(p.project_id, label)
      if (p.workspace) map.set(p.workspace, label)
    }
    return map
  }, [projects])

  const visibleOpenTodos = useMemo(() => {
    if (filter !== 'all' && filter !== 'todo' && filter !== 'today') return []
    return openTodos.filter((t) => {
      if (filter === 'today' && !isDueTodayOrOverdue(t.due_date) && t.priority !== 'high') return false
      const projLabel = t.project_key ? projectNameByKey.get(t.project_key) || t.project_key : ''
      return matchesSearchAndPriority(t.text, `${t.note || ''} ${projLabel}`, t.priority)
    })
  }, [filter, matchesSearchAndPriority, openTodos, projectNameByKey])

  const visibleMeetingActions = useMemo(() => {
    if (filter !== 'all' && filter !== 'meeting' && filter !== 'today') return []
    return meetingActions.filter((a) => {
      if (filter === 'today' && !isDueTodayOrOverdue(a.due_date) && a.priority !== 'high') return false
      const projLabel = a.project_key ? projectNameByKey.get(a.project_key) || a.project_key : ''
      return matchesSearchAndPriority(
        a.text,
        `${a.note || ''} ${a.meeting_title || ''} ${a.owner || ''} ${projLabel}`,
        a.priority,
      )
    })
  }, [filter, matchesSearchAndPriority, meetingActions, projectNameByKey])

  const visibleAgentItems = useMemo(() => {
    if (filter !== 'all' && filter !== 'agent') return []
    if (!normalizedQuery) return items
    return items.filter(
      (it) =>
        it.title.toLowerCase().includes(normalizedQuery) ||
        it.summary.toLowerCase().includes(normalizedQuery) ||
        (it.session?.project_name || '').toLowerCase().includes(normalizedQuery),
    )
  }, [filter, items, normalizedQuery])

  const visiblePinnedPatrolAlerts = useMemo<PatrolSessionSchedule[]>(() => {
    if (filter !== 'all') return []
    if (!normalizedQuery) return patrolAlertSchedules
    return patrolAlertSchedules.filter(
      (s) =>
        (s.name || '').toLowerCase().includes(normalizedQuery) ||
        (s.last_patrol_summary || '').toLowerCase().includes(normalizedQuery) ||
        (s.prompt || '').toLowerCase().includes(normalizedQuery),
    )
  }, [filter, normalizedQuery, patrolAlertSchedules])

  const visibleSchedules = useMemo<PatrolSessionSchedule[]>(() => {
    if (filter !== 'schedule') return []
    const sorted = sortSchedulesForInbox(schedules)
    if (!normalizedQuery) return sorted
    return sorted.filter(
      (s) =>
        (s.name || '').toLowerCase().includes(normalizedQuery) ||
        (s.prompt || '').toLowerCase().includes(normalizedQuery) ||
        (s.last_patrol_summary || '').toLowerCase().includes(normalizedQuery),
    )
  }, [filter, normalizedQuery, schedules])

  const visibleDoneTodos = useMemo(() => {
    if (filter !== 'done') return []
    return doneTodos.filter((t) => {
      const projLabel = t.project_key ? projectNameByKey.get(t.project_key) || t.project_key : ''
      return matchesSearchAndPriority(t.text, `${t.note || ''} ${projLabel}`, t.priority)
    })
  }, [doneTodos, filter, matchesSearchAndPriority, projectNameByKey])

  const visibleDoneMeetings = useMemo(() => {
    if (filter !== 'done') return []
    return doneMeetingActions.filter((a) => {
      const projLabel = a.project_key ? projectNameByKey.get(a.project_key) || a.project_key : ''
      return matchesSearchAndPriority(
        a.text,
        `${a.note || ''} ${a.meeting_title || ''} ${a.owner || ''} ${projLabel}`,
        a.priority,
      )
    })
  }, [doneMeetingActions, filter, matchesSearchAndPriority, projectNameByKey])

  const workspaceOptions = useMemo(() => {
    const list: Array<{ key: string; workspace: string; name: string }> = []
    const seen = new Set<string>()
    for (const p of Object.values(projects)) {
      if (!p.workspace) continue
      const k = p.project_id || p.workspace
      if (seen.has(k)) continue
      seen.add(k)
      list.push({ key: k, workspace: p.workspace, name: p.project_name || p.workspace })
    }
    return list
  }, [projects])

  const reminderSessionOptions = useMemo(
    () => [...sessions].sort((a, b) => (b.updated_at || '').localeCompare(a.updated_at || '')),
    [sessions],
  )

  const recentSessions = useMemo(() => {
    const q = dispatchSearch.trim().toLowerCase()
    if (!q) return reminderSessionOptions.slice(0, 20)
    return reminderSessionOptions
      .filter(
        (s) =>
          (s.title || '').toLowerCase().includes(q) ||
          (s.project_name || '').toLowerCase().includes(q) ||
          (s.workspace || '').toLowerCase().includes(q),
      )
      .slice(0, 20)
  }, [dispatchSearch, reminderSessionOptions])

  const handleAddTodo = async (e: React.FormEvent) => {
    e.preventDefault()
    const trimmed = newTitle.trim()
    if (!trimmed || addingTodo) return
    setAddingTodo(true)
    try {
      const matchedProj = workspaceOptions.find((w) => w.key === newWorkspace || w.workspace === newWorkspace)
      await api.createTodo({
        text: trimmed,
        priority: newPriority,
        due_date: newDueDate || undefined,
        project_key: matchedProj?.key || undefined,
      })
      setNewTitle('')
      setNewDueDate('')
      await queryClient.invalidateQueries({ queryKey: ['astrorder', 'office-todos'] })
      notifications.show({ color: 'teal', message: '已添加个人待办' })
    } catch (cause) {
      notifications.show({
        color: 'red',
        message: cause instanceof Error ? cause.message : '添加待办失败',
      })
    } finally {
      setAddingTodo(false)
    }
  }

  const sessionByKey = useMemo(() => {
    const map = new Map<string, (typeof sessions)[number]>()
    for (const s of sessions) {
      map.set(scopeKey(s.agent_id, s.id), s)
    }
    return map
  }, [sessions])

  const handleJumpTodoSession = useCallback(
    (todo: Pick<OfficeTodoItem, 'linked_session_key'>) => {
      const parsed = parseTodoSessionKey(todo.linked_session_key)
      if (!parsed) return
      onOpenSession(parsed.agentId, parsed.sessionId)
    },
    [onOpenSession],
  )

  const handleOpenTodoSource = useCallback(
    (todo: Pick<OfficeTodoItem, 'linked_session_key' | 'source_path' | 'project_key'>) => {
      const sourcePath = (todo.source_path || '').trim()
      if (!sourcePath) return
      const linked = parseTodoSessionKey(todo.linked_session_key)
      let targetSession = linked ? sessionByKey.get(scopeKey(linked.agentId, linked.sessionId)) : undefined
      if (!targetSession && todo.project_key) {
        targetSession = reminderSessionOptions.find(
          (s) => s.project_id === todo.project_key || s.project_name === todo.project_key,
        )
      }
      if (!targetSession) {
        targetSession = reminderSessionOptions[0]
      }
      const fileName = todoSourceBasename(sourcePath)
      if (targetSession) {
        onOpenSession(targetSession.agent_id, targetSession.id)
        const target = targetSession
        window.setTimeout(() => {
          const artifact = resolveArtifactFromPath(sourcePath, target, { name: fileName })
          const viewer = artifactViewerRegistry.findViewer(artifact)
          useSidecarStore.getState().openArtifact(
            { ...artifact, metadata: { ...artifact.metadata, preferRich: true } },
            viewer?.id || 'monaco-viewer',
          )
        }, 160)
      } else {
        const artifact = resolveArtifactFromPath(sourcePath, { id: 'inbox', agent_id: 'local' } as never, {
          name: fileName,
        })
        const viewer = artifactViewerRegistry.findViewer(artifact)
        useSidecarStore.getState().openArtifact(
          { ...artifact, metadata: { ...artifact.metadata, preferRich: true } },
          viewer?.id || 'monaco-viewer',
        )
      }
    },
    [onOpenSession, reminderSessionOptions, sessionByKey],
  )

  const handleOpenMeetingMinutes = useCallback((meetingId?: string) => {
    window.dispatchEvent(
      new CustomEvent('astrorder:navigate', {
        detail: {
          to: meetingId ? `/meetings?id=${encodeURIComponent(meetingId)}` : '/meetings',
        },
      }),
    )
  }, [])

  const handleToggleTodo = async (todo: OfficeTodoItem) => {
    const key = `todo:${todo.id}`
    if (busyIds[key]) return
    setBusyIds((prev) => ({ ...prev, [key]: true }))
    const nextStatus = todo.status === 'done' ? 'open' : 'done'
    try {
      const updated = await api.patchTodo(todo.id, { status: nextStatus })
      await queryClient.invalidateQueries({ queryKey: ['astrorder', 'office-todos'] })
      if (nextStatus === 'done' && updated?.next_item) {
        notifications.show({
          color: 'teal',
          message: `已完成，已自动生成下期循环待办${updated.next_item.due_date ? `（${updated.next_item.due_date}）` : ''}`,
        })
      }
    } catch (cause) {
      notifications.show({ color: 'red', message: cause instanceof Error ? cause.message : '更新待办失败' })
    } finally {
      setBusyIds((prev) => {
        const next = { ...prev }
        delete next[key]
        return next
      })
    }
  }

  const handleSaveEditTodo = async (todo: OfficeTodoItem) => {
    const trimmed = editTodoTitle.trim()
    if (!trimmed) return
    try {
      await api.patchTodo(todo.id, {
        text: trimmed,
        note: editTodoNote.trim(),
        priority: editTodoPriority,
        due_date: editTodoDue.trim(),
        reminder_at: fromDatetimeLocalValue(editTodoReminder),
        recurrence: editTodoRecurrence.trim(),
      })
      setEditingTodoId(null)
      await queryClient.invalidateQueries({ queryKey: ['astrorder', 'office-todos'] })
      notifications.show({ color: 'teal', message: '已更新待办' })
    } catch (cause) {
      notifications.show({ color: 'red', message: cause instanceof Error ? cause.message : '更新待办失败' })
    }
  }

  const handleDeleteTodo = async (todo: OfficeTodoItem) => {
    const key = `todo-del:${todo.id}`
    if (busyIds[key]) return
    setBusyIds((prev) => ({ ...prev, [key]: true }))
    try {
      await api.deleteTodo(todo.id)
      await queryClient.invalidateQueries({ queryKey: ['astrorder', 'office-todos'] })
      notifications.show({ color: 'teal', message: '已删除待办' })
    } catch (cause) {
      notifications.show({ color: 'red', message: cause instanceof Error ? cause.message : '删除待办失败' })
    } finally {
      setBusyIds((prev) => {
        const next = { ...prev }
        delete next[key]
        return next
      })
    }
  }

  const formatTodoDecisionLabel = (decision?: string): string => {
    switch (decision) {
      case 'accepted':
        return '已采纳执行'
      case 'fix_in_execution':
        return '已降级落地调'
      case 'out_of_scope':
        return '非我职责'
      default:
        return ''
    }
  }

  const handleSubmitTodoFeedback = async (todo: OfficeTodoItem, decision: TodoFeedbackDecision) => {
    const key = `todo-fb:${todo.id}`
    if (busyIds[key]) return
    setBusyIds((prev) => ({ ...prev, [key]: true }))
    try {
      const reason = calibrationNote.trim()
      const res = await api.submitTodoFeedback(todo.id, {
        decision,
        reason: reason || undefined,
      })
      setCalibratingTodoId(null)
      setCalibrationNote('')
      await queryClient.invalidateQueries({ queryKey: ['astrorder', 'office-todos'] })
      const label = res?.feedback?.decision_label || formatTodoDecisionLabel(decision)
      const syncHint = res?.notified_session ? '（已静默同步给指挥中枢）' : ''
      notifications.show({ color: 'teal', message: `已记录校准：${label}${syncHint}` })
    } catch (cause) {
      notifications.show({
        color: 'red',
        message: cause instanceof Error ? cause.message : '提交决策校准失败',
      })
    } finally {
      setBusyIds((prev) => {
        const next = { ...prev }
        delete next[key]
        return next
      })
    }
  }

  const handleToggleMeetingAction = useCallback(
    async (action: MeetingActionItem, nextStatus: 'open' | 'done') => {
      const busyKey = `mtg:${action.id}`
      if (busyIds[busyKey]) return
      setBusyIds((prev) => ({ ...prev, [busyKey]: true }))
      try {
        const updated = await api.patchMeetingActionItem({
          meeting_id: action.meeting_id,
          item_id: action.id,
          status: nextStatus,
        })
        await queryClient.invalidateQueries({ queryKey: ['astrorder', 'meeting-action-items'] })
        if (nextStatus === 'done' && updated?.next_item) {
          notifications.show({
            color: 'teal',
            message: `已完成，已自动生成下期循环待办${updated.next_item.due_date ? `（${updated.next_item.due_date}）` : ''}`,
          })
        }
      } catch (cause) {
        notifications.show({
          color: 'red',
          message: cause instanceof Error ? cause.message : '更新行动项失败',
        })
      } finally {
        setBusyIds((prev) => {
          const next = { ...prev }
          delete next[busyKey]
          return next
        })
      }
    },
    [busyIds, queryClient],
  )

  const handleSaveEditMeetingAction = async (act: MeetingActionItem) => {
    const trimmed = editMtgText.trim()
    if (!trimmed) return
    try {
      await api.patchMeetingActionItem({
        meeting_id: act.meeting_id,
        item_id: act.id,
        text: trimmed,
        note: editMtgNote.trim(),
        owner: editMtgOwner.trim(),
        due_date: editMtgDue.trim(),
        priority: editMtgPriority,
        reminder_at: fromDatetimeLocalValue(editMtgReminder),
        recurrence: editMtgRecurrence.trim(),
      })
      setEditingMtgId(null)
      await queryClient.invalidateQueries({ queryKey: ['astrorder', 'meeting-action-items'] })
      notifications.show({ color: 'teal', message: '已更新会议行动项' })
    } catch (cause) {
      notifications.show({ color: 'red', message: cause instanceof Error ? cause.message : '更新失败' })
    }
  }

  const handleDeleteMeetingAction = async (act: MeetingActionItem) => {
    const key = `mtg-del:${act.id}`
    if (busyIds[key]) return
    setBusyIds((prev) => ({ ...prev, [key]: true }))
    try {
      await api.deleteMeetingActionItem(act.meeting_id, act.id)
      await queryClient.invalidateQueries({ queryKey: ['astrorder', 'meeting-action-items'] })
      notifications.show({ color: 'teal', message: '已删除会议行动项' })
    } catch (cause) {
      notifications.show({ color: 'red', message: cause instanceof Error ? cause.message : '删除行动项失败' })
    } finally {
      setBusyIds((prev) => {
        const next = { ...prev }
        delete next[key]
        return next
      })
    }
  }

  const handleSubmitMeetingActionFeedback = async (
    act: MeetingActionItem,
    decision: TodoFeedbackDecision,
  ) => {
    const key = `mtg-fb:${act.id}`
    if (busyIds[key]) return
    setBusyIds((prev) => ({ ...prev, [key]: true }))
    try {
      const reason = calibrationNote.trim()
      const res = await api.submitMeetingActionFeedback({
        meeting_id: act.meeting_id,
        item_id: act.id,
        decision,
        reason: reason || undefined,
      })
      setCalibratingMtgId(null)
      setCalibrationNote('')
      await queryClient.invalidateQueries({ queryKey: ['astrorder', 'meeting-action-items'] })
      const label = res?.feedback?.decision_label || formatTodoDecisionLabel(decision)
      const syncHint = res?.notified_session ? '（已静默同步给指挥中枢）' : ''
      notifications.show({ color: 'teal', message: `已记录校准：${label}${syncHint}` })
    } catch (cause) {
      notifications.show({
        color: 'red',
        message: cause instanceof Error ? cause.message : '提交决策校准失败',
      })
    } finally {
      setBusyIds((prev) => {
        const next = { ...prev }
        delete next[key]
        return next
      })
    }
  }

  const handleToggleSchedule = async (sched: SessionSchedule, enabled: boolean) => {
    try {
      await api.updateSessionSchedule(sched.id, { enabled })
      await Promise.all([
        queryClient.invalidateQueries({ queryKey: ['astrorder', 'schedules-all'] }),
        queryClient.invalidateQueries({ queryKey: ['astrorder', 'session-schedules'] }),
      ])
    } catch (cause) {
      notifications.show({ color: 'red', message: cause instanceof Error ? cause.message : '更新定时任务失败' })
    }
  }

  const handleDeleteSchedule = async (sched: SessionSchedule) => {
    const key = `sched-del:${sched.id}`
    if (busyIds[key]) return
    setBusyIds((prev) => ({ ...prev, [key]: true }))
    try {
      await api.deleteSessionSchedule(sched.id)
      await Promise.all([
        queryClient.invalidateQueries({ queryKey: ['astrorder', 'schedules-all'] }),
        queryClient.invalidateQueries({ queryKey: ['astrorder', 'session-schedules'] }),
      ])
      notifications.show({ color: 'teal', message: '已删除定时提醒' })
    } catch (cause) {
      notifications.show({ color: 'red', message: cause instanceof Error ? cause.message : '删除定时提醒失败' })
    } finally {
      setBusyIds((prev) => {
        const next = { ...prev }
        delete next[key]
        return next
      })
    }
  }

  const openReminderModal = () => {
    const defaultSession = reminderSessionOptions[0]
    const defaultKey = defaultSession ? scopeKey(defaultSession.agent_id, defaultSession.id) : ''
    setReminderDraft(createEmptyReminderDraft(defaultKey))
    setReminderError(null)
    setReminderModalOpen(true)
  }

  const handleCreateReminder = async (e: React.FormEvent) => {
    e.preventDefault()
    if (reminderSaving) return
    const validationError = validateReminderDraft(reminderDraft)
    if (validationError) {
      setReminderError(validationError)
      return
    }
    const target = reminderSessionOptions.find(
      (s) => scopeKey(s.agent_id, s.id) === reminderDraft.sessionKey,
    )
    if (!target) {
      setReminderError('所选目标对话不存在，请重新选择')
      return
    }
    setReminderError(null)
    setReminderSaving(true)
    try {
      const payload = buildReminderSchedulePayload(reminderDraft, target.agent_id)
      await api.createSessionSchedule(target.id, payload as SessionScheduleInput)
      await Promise.all([
        queryClient.invalidateQueries({ queryKey: ['astrorder', 'schedules-all'] }),
        queryClient.invalidateQueries({ queryKey: ['astrorder', 'session-schedules'] }),
      ])
      setReminderModalOpen(false)
      notifications.show({ color: 'teal', message: '已创建定时提醒' })
    } catch (cause) {
      const msg = cause instanceof Error ? cause.message : '创建定时提醒失败'
      setReminderError(msg)
      notifications.show({ color: 'red', message: msg })
    } finally {
      setReminderSaving(false)
    }
  }

  const handleDecision = useCallback(
    async (item: ActionInboxItem, action: 'approve' | 'cancel') => {
      const approval = item.approval
      if (!approval || busyIds[item.id]) return
      setBusyIds((prev) => ({ ...prev, [item.id]: true }))
      const id = newCommandId()
      const command: Command = {
        id,
        session_id: item.sessionId,
        agent_id: item.agentId,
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
          agent_id: item.agentId,
          session_id: item.sessionId,
          action,
          text: '',
          attachment_ids: [],
          target_id: approval.target_id || approval.id,
        })
        store.mergeCommands([result])
        await queryClient.invalidateQueries({ queryKey: ['astrorder', 'commands', item.agentId, item.sessionId] })
        notifications.show({
          color: action === 'approve' ? 'teal' : 'gray',
          message: action === 'approve' ? '已批准该请求' : '已拒绝该请求',
        })
      } catch (cause) {
        const msg = cause instanceof Error ? cause.message : '审批操作失败'
        store.markOutboxError(
          item.agentId,
          item.sessionId,
          id,
          msg,
          cause instanceof ApiError && cause.status < 500 ? 'failed' : 'unknown',
        )
        notifications.show({ color: 'red', message: msg })
      } finally {
        setBusyIds((prev) => {
          const next = { ...prev }
          delete next[item.id]
          return next
        })
      }
    },
    [busyIds, queryClient],
  )

  const handleQuickReply = useCallback(
    async (item: ActionInboxItem) => {
      const text = (replyDrafts[item.id] || '').trim()
      if (!text || busyIds[item.id]) return
      setBusyIds((prev) => ({ ...prev, [item.id]: true }))
      const id = newCommandId()
      try {
        const result = await api.createCommand({
          id,
          agent_id: item.agentId,
          session_id: item.sessionId,
          action: 'send',
          text,
          attachment_ids: [],
          target_id: null,
        })
        useAstrorderStore.getState().mergeCommands([result])
        markRead(item.sessionKey)
        setReplyDrafts((prev) => {
          const next = { ...prev }
          delete next[item.id]
          return next
        })
        await queryClient.invalidateQueries({ queryKey: ['astrorder', 'commands', item.agentId, item.sessionId] })
        notifications.show({ color: 'teal', message: `已发送至「${item.title}」` })
      } catch (cause) {
        notifications.show({
          color: 'red',
          message: cause instanceof Error ? cause.message : '发送失败',
        })
      } finally {
        setBusyIds((prev) => {
          const next = { ...prev }
          delete next[item.id]
          return next
        })
      }
    },
    [busyIds, markRead, queryClient, replyDrafts],
  )

  const markAllDismissableRead = () => {
    for (const item of items) {
      if (item.kind === 'ready' || item.kind === 'error') markRead(item.sessionKey)
    }
  }
  const dismissableCount = items.filter((i) => i.kind === 'ready' || i.kind === 'error').length

  const isEmptyView =
    visiblePinnedPatrolAlerts.length === 0 &&
    visibleOpenTodos.length === 0 &&
    visibleMeetingActions.length === 0 &&
    visibleAgentItems.length === 0 &&
    visibleSchedules.length === 0 &&
    visibleDoneTodos.length === 0 &&
    visibleDoneMeetings.length === 0

  const dispatchToSession = (agentId: string, sessionId: string) => {
    if (!dispatchTask) return
    const prompt = dispatchTask.prompt
    setDispatchTask(null)
    onOpenSession(agentId, sessionId)
    window.setTimeout(() => {
      window.dispatchEvent(
        new CustomEvent('astrorder:quote-to-composer', {
          detail: { agentId, sessionId, text: prompt },
        }),
      )
    }, 180)
    notifications.show({ color: 'teal', message: '已发送到所选对话' })
  }

  return (
    <div className={`action-inbox${compact ? ' is-compact' : ''}`} aria-label={isOfficeProfile ? '统一待办中心' : '待我决策收件箱'}>
      {!compact && (
        <header className="action-inbox-header">
          <div className="action-inbox-heading">
            <div className="action-inbox-title-row">
              <IconInbox size={20} className="action-inbox-title-icon" aria-hidden="true" />
              <h1>{isOfficeProfile ? '待办中心' : '待办与决策中心'}</h1>
              {openTodos.length + meetingActions.length + items.length + patrolAlertSchedules.length > 0 && (
                <span className="action-inbox-total-pill">
                  {openTodos.length + meetingActions.length + items.length + patrolAlertSchedules.length}
                </span>
              )}
            </div>
            <Text size="xs" c="dimmed">
              {isOfficeProfile
                ? '统一管理个人办公待办、会议行动项与定时提醒，随时交由 AI 助手协助推进。'
                : '聚合个人待办、会议行动项、定时提醒与跨会话待审批、提问及待验收结果。'}
            </Text>
          </div>
          <Group gap="xs">
            {runningCount > 0 && (
              <span className="action-inbox-running-pill">
                <IconBolt size={13} aria-hidden="true" />
                <span>{runningCount} 个后台运行中</span>
              </span>
            )}
            {dismissableCount > 0 && (
              <Button size="xs" variant="subtle" color="gray" leftSection={<IconChecks size={14} />} onClick={markAllDismissableRead}>
                全部标为已读
              </Button>
            )}
          </Group>
        </header>
      )}

      {/* Quick-add personal todo bar */}
      {!compact && (
        <form className="action-inbox-add-bar" onSubmit={(e) => void handleAddTodo(e)}>
          <IconPlus size={15} className="action-inbox-add-icon" aria-hidden="true" />
          <input
            type="text"
            className="action-inbox-add-input"
            aria-label="新增个人待办"
            placeholder="输入待办事项，按 Enter 快速添加…"
            value={newTitle}
            onChange={(e) => setNewTitle(e.currentTarget.value)}
          />
          <select
            className="action-inbox-add-select"
            aria-label="待办优先级"
            value={newPriority}
            onChange={(e) => setNewPriority(e.currentTarget.value as 'high' | 'medium' | 'low')}
          >
            <option value="high">高优先级</option>
            <option value="medium">中优先级</option>
            <option value="low">低优先级</option>
          </select>
          <input
            type="date"
            className="action-inbox-add-date"
            aria-label="待办截止日期"
            value={newDueDate}
            onChange={(e) => setNewDueDate(e.currentTarget.value)}
          />
          {workspaceOptions.length > 0 && (
            <select
              className="action-inbox-add-select"
              aria-label="关联工作空间"
              value={newWorkspace}
              onChange={(e) => setNewWorkspace(e.currentTarget.value)}
            >
              <option value="">工作空间</option>
              {workspaceOptions.map((w) => (
                <option key={w.key} value={w.key}>
                  {w.name}
                </option>
              ))}
            </select>
          )}
          <button
            type="submit"
            className="action-inbox-add-submit"
            disabled={!newTitle.trim() || addingTodo}
          >
            添加
          </button>
        </form>
      )}

      <div className="action-inbox-toolbar">
        <div className="action-inbox-filters" role="tablist" aria-label="筛选待办类型">
          {tabs.map((tab) => {
            const active = filter === tab.id
            return (
              <button
                key={tab.id}
                type="button"
                role="tab"
                aria-selected={active}
                className={`action-inbox-filter-pill${active ? ' is-active' : ''}`}
                onClick={() => selectFilter(tab.id)}
              >
                <span>{tab.label}</span>
                {tab.count > 0 && <span className="action-inbox-filter-count">{tab.count}</span>}
              </button>
            )
          })}
        </div>

        <div className="action-inbox-toolbar-right">
          {!compact && (
            <>
              <div className="action-inbox-search">
                <IconSearch size={13} />
                <input
                  type="text"
                  aria-label="搜索待办"
                  placeholder="搜索…"
                  value={searchQuery}
                  onChange={(e) => setSearchQuery(e.currentTarget.value)}
                />
                {searchQuery && (
                  <button type="button" className="action-inbox-icon-ghost" aria-label="清空搜索" onClick={() => setSearchQuery('')}>
                    <IconX size={12} />
                  </button>
                )}
              </div>
              <select
                className="action-inbox-add-select"
                aria-label="按优先级筛选"
                value={priorityFilter}
                onChange={(e) => setPriorityFilter(e.currentTarget.value as 'all' | 'high' | 'medium' | 'low')}
              >
                <option value="all">全部优先级</option>
                <option value="high">高</option>
                <option value="medium">中</option>
                <option value="low">低</option>
              </select>
            </>
          )}
          {compact && dismissableCount > 0 && (
            <button type="button" className="action-inbox-clear-btn" onClick={markAllDismissableRead}>
              <IconChecks size={14} aria-hidden="true" />
              <span>已读全部</span>
            </button>
          )}
        </div>
      </div>

      {filter === 'schedule' && (
        <div className="action-inbox-schedule-bar">
          <div className="action-inbox-schedule-bar-copy">
            <strong>定时提醒与巡检</strong>
            <span>支持快捷周期、可视化 Cron 与巡检模式（正常静默归档，异常置顶强提醒）。</span>
          </div>
          <Button
            size="xs"
            color="dark"
            leftSection={<IconPlus size={14} />}
            onClick={openReminderModal}
          >
            新建提醒
          </Button>
        </div>
      )}

      {isEmptyView ? (
        <div className="action-inbox-empty">
          <div className="action-inbox-empty-icon" aria-hidden="true">
            <IconCheck size={22} />
          </div>
          <strong>{filter === 'all' ? '全部处理完毕' : '当前分类暂无条目'}</strong>
          <p>
            {filter === 'done'
              ? '还没有已完成的待办记录。'
              : filter === 'schedule'
                ? '暂无定时提醒，点击下方按钮即可快速创建。'
                : runningCount > 0
                  ? `目前没有待你处理的事项，另有 ${runningCount} 个任务正在后台执行。`
                  : '没有待办事项、未完成会议行动项或待确认请求。'}
          </p>
          {filter === 'schedule' && (
            <Button
              size="xs"
              color="dark"
              mt="xs"
              leftSection={<IconPlus size={14} />}
              onClick={openReminderModal}
            >
              新建第一条提醒
            </Button>
          )}
        </div>
      ) : (
        <div className="action-inbox-list">
          {/* Pinned Patrol Anomaly Alerts (shown at top of 'all' tab) */}
          {visiblePinnedPatrolAlerts.map((sched) => (
            <article
              key={`patrol-alert-${sched.id}`}
              className="action-inbox-card is-error is-patrol-alert"
              data-patrol-status="alert"
              style={{
                borderColor: 'rgba(225, 29, 72, 0.42)',
                borderLeft: '3px solid #e11d48',
                background: 'rgba(225, 29, 72, 0.05)',
              }}
            >
              <div className="action-inbox-card-head">
                <div className="action-inbox-card-meta">
                  <span className="action-inbox-brand" style={{ color: '#e11d48' }} aria-hidden="true">
                    <IconAlertTriangle size={15} />
                  </span>
                  <strong className="action-inbox-card-title">{sched.name || '定时巡检'}</strong>
                  <Badge size="xs" variant="filled" color="red">
                    巡检异常
                  </Badge>
                  <Badge size="xs" variant="light" color="red">
                    {formatScheduleCadence(sched)}
                  </Badge>
                  {sched.session_title && (
                    <span className="action-inbox-project-tag">{sched.session_title}</span>
                  )}
                </div>
                <div className="action-inbox-card-right">
                  {sched.last_run_at && (
                    <span className="action-inbox-time">{formatRelativeTime(sched.last_run_at)}</span>
                  )}
                  <button
                    type="button"
                    className="action-inbox-open-btn"
                    onClick={() => onOpenSession(sched.agent_id, sched.session_id)}
                  >
                    <span>进入排查</span>
                    <IconArrowRight size={13} aria-hidden="true" />
                  </button>
                </div>
              </div>
              <p
                className="action-inbox-summary"
                style={{
                  padding: '6px 9px',
                  borderRadius: 7,
                  background: 'rgba(225, 29, 72, 0.08)',
                  color: 'var(--ibx-danger, #c92a2a)',
                  fontWeight: 520,
                }}
              >
                {sched.last_patrol_summary || sched.last_error || sched.prompt}
              </p>
            </article>
          ))}

          {/* Open Personal Todos */}
          {visibleOpenTodos.map((todo) => {
            const busy = Boolean(busyIds[`todo:${todo.id}`])
            const overdue = isOverdue(todo.due_date)
            const isEditing = editingTodoId === todo.id
            return (
              <article key={`todo-${todo.id}`} className="action-inbox-card is-todo">
                {isEditing ? (
                  <form
                    className="action-inbox-todo-editor"
                    onSubmit={(e) => {
                      e.preventDefault()
                      void handleSaveEditTodo(todo)
                    }}
                  >
                    <div className="action-inbox-editor-field">
                      <label className="action-inbox-editor-label" htmlFor={`todo-edit-title-${todo.id}`}>
                        标题
                      </label>
                      <textarea
                        id={`todo-edit-title-${todo.id}`}
                        className="action-inbox-editor-title"
                        aria-label="编辑待办标题"
                        placeholder="输入待办标题…"
                        rows={2}
                        value={editTodoTitle}
                        onChange={(e) => setEditTodoTitle(e.currentTarget.value)}
                        onKeyDown={(e) => {
                          if (e.key === 'Enter' && !e.shiftKey) {
                            e.preventDefault()
                            if (e.nativeEvent.isComposing || e.keyCode === 229) {
                              return
                            }
                            void handleSaveEditTodo(todo)
                          } else if (e.key === 'Escape') {
                            setEditingTodoId(null)
                          }
                        }}
                        autoFocus
                      />
                    </div>
                    <div className="action-inbox-editor-field">
                      <label className="action-inbox-editor-label" htmlFor={`todo-edit-note-${todo.id}`}>
                        详情 / 备注
                      </label>
                      <textarea
                        id={`todo-edit-note-${todo.id}`}
                        className="action-inbox-editor-note"
                        aria-label="编辑待办详情"
                        placeholder="补充背景、关键结论、核对要点或备注（可选，Ctrl/Cmd + Enter 保存）…"
                        rows={3}
                        value={editTodoNote}
                        onChange={(e) => setEditTodoNote(e.currentTarget.value)}
                        onKeyDown={(e) => {
                          if (e.key === 'Enter' && (e.ctrlKey || e.metaKey)) {
                            e.preventDefault()
                            void handleSaveEditTodo(todo)
                          } else if (e.key === 'Escape') {
                            setEditingTodoId(null)
                          }
                        }}
                      />
                    </div>
                    <div className="action-inbox-editor-footer">
                      <div className="action-inbox-editor-controls">
                        <select
                          className="action-inbox-add-select"
                          aria-label="编辑待办优先级"
                          value={editTodoPriority}
                          onChange={(e) => setEditTodoPriority(e.currentTarget.value as 'high' | 'medium' | 'low')}
                        >
                          <option value="high">高优先级</option>
                          <option value="medium">中优先级</option>
                          <option value="low">低优先级</option>
                        </select>
                        <input
                          type="date"
                          className="action-inbox-add-date"
                          aria-label="编辑待办截止日期"
                          title="截止日期"
                          value={editTodoDue}
                          onChange={(e) => setEditTodoDue(e.currentTarget.value)}
                        />
                        <input
                          type="datetime-local"
                          className="action-inbox-add-date"
                          aria-label="编辑待办提醒时间"
                          title="到期提醒时间"
                          value={editTodoReminder}
                          onChange={(e) => setEditTodoReminder(e.currentTarget.value)}
                        />
                        <select
                          className="action-inbox-add-select"
                          aria-label="编辑待办重复周期"
                          value={editTodoRecurrence}
                          onChange={(e) => setEditTodoRecurrence(e.currentTarget.value)}
                        >
                          <option value="">不重复</option>
                          <option value="daily">每天</option>
                          <option value="weekdays">工作日</option>
                          <option value="weekly:mon">每周一</option>
                          <option value="weekly:tue">每周二</option>
                          <option value="weekly:wed">每周三</option>
                          <option value="weekly:thu">每周四</option>
                          <option value="weekly:fri">每周五</option>
                          <option value="monthly">每月</option>
                        </select>
                      </div>
                      <div className="action-inbox-editor-actions">
                        <Button size="compact-xs" color="dark" type="submit" disabled={!editTodoTitle.trim()}>
                          保存
                        </Button>
                        <Button size="compact-xs" variant="subtle" color="gray" type="button" onClick={() => setEditingTodoId(null)}>
                          取消
                        </Button>
                      </div>
                    </div>
                  </form>
                ) : (
                  <div className="action-inbox-todo-row">
                    <button
                      type="button"
                      className="action-inbox-check-btn"
                      aria-label={`完成待办 ${todo.text}`}
                      disabled={busy}
                      onClick={() => void handleToggleTodo(todo)}
                    />
                    <div className="action-inbox-todo-main">
                      <div className="action-inbox-todo-title">{todo.text}</div>
                      {todo.note && (
                        <div className="action-inbox-todo-note" title={todo.note}>
                          {todo.note}
                        </div>
                      )}
                      <div className="action-inbox-todo-meta">
                        <span className={`action-inbox-prio-tag is-${todo.priority || 'medium'}`}>
                          {priorityLabel(todo.priority)}
                        </span>
                        {todo.due_date && (
                          <span className={`action-inbox-due-tag${overdue ? ' is-overdue' : ''}`}>
                            <IconCalendarEvent size={11} />
                            <span>{overdue ? `已逾期 ${todo.due_date}` : todo.due_date}</span>
                          </span>
                        )}
                        {todo.recurrence && (
                          <span className="action-inbox-recurrence-tag" title={`重复规则：${todo.recurrence}`}>
                            <IconRepeat size={11} />
                            <span>{formatTodoRecurrenceLabel(todo.recurrence)}</span>
                          </span>
                        )}
                        {todo.reminder_at && (
                          <span
                            className={`action-inbox-reminder-tag${todo.reminder_sent_at ? ' is-sent' : ''}`}
                            title={`提醒时间：${todo.reminder_at}`}
                          >
                            <IconBell size={11} />
                            <span>{formatTodoReminderLabel(todo.reminder_at, todo.reminder_sent_at)}</span>
                          </span>
                        )}
                        {todo.project_key && (
                          <span className="action-inbox-project-tag">
                            {projectNameByKey.get(todo.project_key) || todo.project_key}
                          </span>
                        )}
                        {todo.last_decision && formatTodoDecisionLabel(todo.last_decision) && (
                          <span
                            className={`action-inbox-decision-tag is-${todo.last_decision}`}
                            title={todo.last_decision_note || formatTodoDecisionLabel(todo.last_decision)}
                          >
                            {formatTodoDecisionLabel(todo.last_decision)}
                          </span>
                        )}
                        {todo.linked_session_key && parseTodoSessionKey(todo.linked_session_key) && (
                          <button
                            type="button"
                            className="action-inbox-link-chip"
                            title={`跳转到关联会话：${todo.linked_session_key}`}
                            onClick={() => handleJumpTodoSession(todo)}
                          >
                            <IconLink size={11} />
                            <span>
                              {sessionByKey.get(todo.linked_session_key)?.title || '跳转关联会话'}
                            </span>
                          </button>
                        )}
                        {todo.source_path && (
                          <button
                            type="button"
                            className="action-inbox-link-chip"
                            title={`预览关联文档：${todo.source_path}`}
                            onClick={() => handleOpenTodoSource(todo)}
                          >
                            <IconFileText size={11} />
                            <span>{todoSourceBasename(todo.source_path)}</span>
                          </button>
                        )}
                      </div>
                    </div>
                    <div className="action-inbox-todo-ops">
                      <button
                        type="button"
                        className={`action-inbox-icon-ghost${calibratingTodoId === todo.id ? ' is-active' : ''}`}
                        title="决策校准反馈（采纳执行 / 降级落地调 / 非我职责）"
                        aria-label={`决策校准 ${todo.text}`}
                        onClick={() => {
                          if (calibratingTodoId === todo.id) {
                            setCalibratingTodoId(null)
                            setCalibrationNote('')
                          } else {
                            setCalibratingMtgId(null)
                            setCalibratingTodoId(todo.id)
                            setCalibrationNote('')
                          }
                        }}
                      >
                        <IconShieldCheck size={14} />
                      </button>
                      <button
                        type="button"
                        className="action-inbox-icon-ghost"
                        title="编辑"
                        aria-label={`编辑待办 ${todo.text}`}
                        onClick={() => {
                          setEditingMtgId(null)
                          setEditingTodoId(todo.id)
                          setEditTodoTitle(todo.text)
                          setEditTodoNote(todo.note || '')
                          setEditTodoPriority(
                            todo.priority === 'high' || todo.priority === 'low' ? todo.priority : 'medium',
                          )
                          setEditTodoDue(todo.due_date || '')
                          setEditTodoReminder(toDatetimeLocalValue(todo.reminder_at))
                          setEditTodoRecurrence(todo.recurrence || '')
                        }}
                      >
                        <IconPencil size={14} />
                      </button>
                      <button
                        type="button"
                        className="action-inbox-icon-ghost"
                        title="交由 AI 助手协助处理"
                        aria-label={`交由 AI 处理 ${todo.text}`}
                        onClick={() => {
                          setDispatchSearch('')
                          setDispatchTask({
                            title: todo.text,
                            prompt: `请协助我推进待办事项：${todo.text}${todo.due_date ? `（截止日期：${todo.due_date}）` : ''}`,
                          })
                        }}
                      >
                        <IconMessageForward size={14} />
                      </button>
                      <button
                        type="button"
                        className="action-inbox-icon-ghost is-danger"
                        title="删除"
                        aria-label={`删除待办 ${todo.text}`}
                        onClick={() => void handleDeleteTodo(todo)}
                      >
                        <IconTrash size={14} />
                      </button>
                    </div>
                  </div>
                )}
                {!isEditing && calibratingTodoId === todo.id && (
                  <div className="action-inbox-calibration-tray" role="region" aria-label="决策校准反馈">
                    <input
                      type="text"
                      className="action-inbox-calibration-input"
                      placeholder="可选一句批注（如：该项属于落地调优 / 不在我职责范围）…"
                      aria-label="校准批注"
                      value={calibrationNote}
                      onChange={(e) => setCalibrationNote(e.currentTarget.value)}
                    />
                    <div className="action-inbox-calibration-actions">
                      <button
                        type="button"
                        className="action-inbox-calibration-btn is-accepted"
                        disabled={Boolean(busyIds[`todo-fb:${todo.id}`])}
                        onClick={() => void handleSubmitTodoFeedback(todo, 'accepted')}
                      >
                        采纳执行
                      </button>
                      <button
                        type="button"
                        className="action-inbox-calibration-btn is-downgrade"
                        disabled={Boolean(busyIds[`todo-fb:${todo.id}`])}
                        onClick={() => void handleSubmitTodoFeedback(todo, 'fix_in_execution')}
                      >
                        降级落地调
                      </button>
                      <button
                        type="button"
                        className="action-inbox-calibration-btn is-out-of-scope"
                        disabled={Boolean(busyIds[`todo-fb:${todo.id}`])}
                        onClick={() => void handleSubmitTodoFeedback(todo, 'out_of_scope')}
                      >
                        非我职责
                      </button>
                    </div>
                  </div>
                )}
              </article>
            )
          })}

          {/* Open Meeting Action Items (aligned with Personal Todos) */}
          {visibleMeetingActions.map((act) => {
            const busy = Boolean(busyIds[`mtg:${act.id}`])
            const overdue = isOverdue(act.due_date)
            const isEditing = editingMtgId === act.id
            return (
              <article key={`mtg-${act.id}`} className="action-inbox-card is-todo is-meeting">
                {isEditing ? (
                  <form
                    className="action-inbox-todo-editor"
                    onSubmit={(e) => {
                      e.preventDefault()
                      void handleSaveEditMeetingAction(act)
                    }}
                  >
                    <div className="action-inbox-editor-field">
                      <label className="action-inbox-editor-label" htmlFor={`mtg-edit-title-${act.id}`}>
                        标题
                      </label>
                      <textarea
                        id={`mtg-edit-title-${act.id}`}
                        className="action-inbox-editor-title"
                        aria-label="编辑会议行动项标题"
                        placeholder="输入行动项标题…"
                        rows={2}
                        value={editMtgText}
                        onChange={(e) => setEditMtgText(e.currentTarget.value)}
                        onKeyDown={(e) => {
                          if (e.key === 'Enter' && !e.shiftKey) {
                            e.preventDefault()
                            if (e.nativeEvent.isComposing || e.keyCode === 229) {
                              return
                            }
                            void handleSaveEditMeetingAction(act)
                          } else if (e.key === 'Escape') {
                            setEditingMtgId(null)
                          }
                        }}
                        autoFocus
                      />
                    </div>
                    <div className="action-inbox-editor-field">
                      <label className="action-inbox-editor-label" htmlFor={`mtg-edit-note-${act.id}`}>
                        详情 / 备注
                      </label>
                      <textarea
                        id={`mtg-edit-note-${act.id}`}
                        className="action-inbox-editor-note"
                        aria-label="编辑会议行动项详情"
                        placeholder="补充背景、关键结论、核对要点或备注（可选，Ctrl/Cmd + Enter 保存）…"
                        rows={3}
                        value={editMtgNote}
                        onChange={(e) => setEditMtgNote(e.currentTarget.value)}
                        onKeyDown={(e) => {
                          if (e.key === 'Enter' && (e.ctrlKey || e.metaKey)) {
                            e.preventDefault()
                            void handleSaveEditMeetingAction(act)
                          } else if (e.key === 'Escape') {
                            setEditingMtgId(null)
                          }
                        }}
                      />
                    </div>
                    <div className="action-inbox-editor-footer">
                      <div className="action-inbox-editor-controls">
                        <input
                          type="text"
                          className="action-inbox-add-select"
                          style={{ width: 96 }}
                          aria-label="编辑会议行动项负责人"
                          placeholder="负责人"
                          value={editMtgOwner}
                          onChange={(e) => setEditMtgOwner(e.currentTarget.value)}
                        />
                        <select
                          className="action-inbox-add-select"
                          aria-label="编辑会议行动项优先级"
                          value={editMtgPriority}
                          onChange={(e) =>
                            setEditMtgPriority(e.currentTarget.value as 'high' | 'medium' | 'low')
                          }
                        >
                          <option value="high">高优先级</option>
                          <option value="medium">中优先级</option>
                          <option value="low">低优先级</option>
                        </select>
                        <input
                          type="date"
                          className="action-inbox-add-date"
                          aria-label="编辑会议行动项截止日期"
                          title="截止日期"
                          value={editMtgDue}
                          onChange={(e) => setEditMtgDue(e.currentTarget.value)}
                        />
                        <input
                          type="datetime-local"
                          className="action-inbox-add-date"
                          aria-label="编辑会议行动项提醒时间"
                          title="到期提醒时间"
                          value={editMtgReminder}
                          onChange={(e) => setEditMtgReminder(e.currentTarget.value)}
                        />
                        <select
                          className="action-inbox-add-select"
                          aria-label="编辑会议行动项重复周期"
                          value={editMtgRecurrence}
                          onChange={(e) => setEditMtgRecurrence(e.currentTarget.value)}
                        >
                          <option value="">不重复</option>
                          <option value="daily">每天</option>
                          <option value="weekdays">工作日</option>
                          <option value="weekly:mon">每周一</option>
                          <option value="weekly:tue">每周二</option>
                          <option value="weekly:wed">每周三</option>
                          <option value="weekly:thu">每周四</option>
                          <option value="weekly:fri">每周五</option>
                          <option value="monthly">每月</option>
                        </select>
                      </div>
                      <div className="action-inbox-editor-actions">
                        <Button size="compact-xs" color="dark" type="submit" disabled={!editMtgText.trim()}>
                          保存
                        </Button>
                        <Button
                          size="compact-xs"
                          variant="subtle"
                          color="gray"
                          type="button"
                          onClick={() => setEditingMtgId(null)}
                        >
                          取消
                        </Button>
                      </div>
                    </div>
                  </form>
                ) : (
                  <div className="action-inbox-todo-row">
                    <button
                      type="button"
                      className="action-inbox-check-btn"
                      aria-label={`完成会议行动项 ${act.text}`}
                      disabled={busy}
                      onClick={() => void handleToggleMeetingAction(act, 'done')}
                    />
                    <div className="action-inbox-todo-main">
                      <div className="action-inbox-todo-title">{act.text}</div>
                      {act.note && (
                        <div className="action-inbox-todo-note" title={act.note}>
                          {act.note}
                        </div>
                      )}
                      <div className="action-inbox-todo-meta">
                        <span className={`action-inbox-prio-tag is-${act.priority || 'medium'}`}>
                          {priorityLabel(act.priority)}
                        </span>
                        {act.due_date && (
                          <span className={`action-inbox-due-tag${overdue ? ' is-overdue' : ''}`}>
                            <IconCalendarEvent size={11} />
                            <span>{overdue ? `已逾期 ${act.due_date}` : act.due_date}</span>
                          </span>
                        )}
                        {act.owner && (
                          <span className="action-inbox-project-tag" title="负责人">
                            {act.owner}
                          </span>
                        )}
                        {act.recurrence && (
                          <span className="action-inbox-recurrence-tag" title={`重复规则：${act.recurrence}`}>
                            <IconRepeat size={11} />
                            <span>{formatTodoRecurrenceLabel(act.recurrence)}</span>
                          </span>
                        )}
                        {act.reminder_at && (
                          <span
                            className={`action-inbox-reminder-tag${act.reminder_sent_at ? ' is-sent' : ''}`}
                            title={`提醒时间：${act.reminder_at}`}
                          >
                            <IconBell size={11} />
                            <span>{formatTodoReminderLabel(act.reminder_at, act.reminder_sent_at)}</span>
                          </span>
                        )}
                        {act.project_key && (
                          <span className="action-inbox-project-tag">
                            {projectNameByKey.get(act.project_key) || act.project_key}
                          </span>
                        )}
                        {act.last_decision && formatTodoDecisionLabel(act.last_decision) && (
                          <span
                            className={`action-inbox-decision-tag is-${act.last_decision}`}
                            title={act.last_decision_note || formatTodoDecisionLabel(act.last_decision)}
                          >
                            {formatTodoDecisionLabel(act.last_decision)}
                          </span>
                        )}
                        <button
                          type="button"
                          className="action-inbox-meeting-chip"
                          title={`查看会议纪要：${act.meeting_title || '会议纪要'}`}
                          onClick={() => handleOpenMeetingMinutes(act.meeting_id)}
                        >
                          <IconMicrophone size={11} />
                          <span>{act.meeting_title || '会议纪要'}</span>
                        </button>
                        {act.linked_session_key && parseTodoSessionKey(act.linked_session_key) && (
                          <button
                            type="button"
                            className="action-inbox-link-chip"
                            title={`跳转到关联会话：${act.linked_session_key}`}
                            onClick={() => handleJumpTodoSession(act)}
                          >
                            <IconLink size={11} />
                            <span>
                              {sessionByKey.get(act.linked_session_key)?.title || '跳转关联会话'}
                            </span>
                          </button>
                        )}
                        {act.source_path && (
                          <button
                            type="button"
                            className="action-inbox-link-chip"
                            title={`预览关联文档：${act.source_path}`}
                            onClick={() => handleOpenTodoSource(act)}
                          >
                            <IconFileText size={11} />
                            <span>{todoSourceBasename(act.source_path)}</span>
                          </button>
                        )}
                      </div>
                    </div>
                    <div className="action-inbox-todo-ops">
                      <button
                        type="button"
                        className={`action-inbox-icon-ghost${calibratingMtgId === act.id ? ' is-active' : ''}`}
                        title="决策校准反馈（采纳执行 / 降级落地调 / 非我职责）"
                        aria-label={`决策校准 ${act.text}`}
                        onClick={() => {
                          if (calibratingMtgId === act.id) {
                            setCalibratingMtgId(null)
                            setCalibrationNote('')
                          } else {
                            setCalibratingTodoId(null)
                            setCalibratingMtgId(act.id)
                            setCalibrationNote('')
                          }
                        }}
                      >
                        <IconShieldCheck size={14} />
                      </button>
                      <button
                        type="button"
                        className="action-inbox-icon-ghost"
                        title="编辑"
                        aria-label={`编辑会议行动项 ${act.text}`}
                        onClick={() => {
                          setEditingTodoId(null)
                          setEditingMtgId(act.id)
                          setEditMtgText(act.text)
                          setEditMtgNote(act.note || '')
                          setEditMtgOwner(act.owner || '')
                          setEditMtgDue(act.due_date || '')
                          setEditMtgPriority(
                            act.priority === 'high' || act.priority === 'low' ? act.priority : 'medium',
                          )
                          setEditMtgReminder(toDatetimeLocalValue(act.reminder_at))
                          setEditMtgRecurrence(act.recurrence || '')
                        }}
                      >
                        <IconPencil size={14} />
                      </button>
                      <button
                        type="button"
                        className="action-inbox-icon-ghost"
                        title="交由 AI 助手协助处理"
                        aria-label={`交由 AI 处理 ${act.text}`}
                        onClick={() => {
                          setDispatchSearch('')
                          setDispatchTask({
                            title: act.text,
                            prompt: `请协助跟进会议《${act.meeting_title || '会议纪要'}》的行动项：${act.text}${act.note ? `\n补充详情：${act.note}` : ''}${act.owner ? `（负责人：${act.owner}）` : ''}${act.due_date ? `（截止：${act.due_date}）` : ''}`,
                          })
                        }}
                      >
                        <IconMessageForward size={14} />
                      </button>
                      <button
                        type="button"
                        className="action-inbox-icon-ghost is-danger"
                        title="删除"
                        aria-label={`删除会议行动项 ${act.text}`}
                        disabled={Boolean(busyIds[`mtg-del:${act.id}`])}
                        onClick={() => void handleDeleteMeetingAction(act)}
                      >
                        <IconTrash size={14} />
                      </button>
                    </div>
                  </div>
                )}
                {!isEditing && calibratingMtgId === act.id && (
                  <div className="action-inbox-calibration-tray" role="region" aria-label="决策校准反馈">
                    <input
                      type="text"
                      className="action-inbox-calibration-input"
                      placeholder="可选一句批注（如：该项属于落地调优 / 不在我职责范围）…"
                      aria-label="校准批注"
                      value={calibrationNote}
                      onChange={(e) => setCalibrationNote(e.currentTarget.value)}
                    />
                    <div className="action-inbox-calibration-actions">
                      <button
                        type="button"
                        className="action-inbox-calibration-btn is-accepted"
                        disabled={Boolean(busyIds[`mtg-fb:${act.id}`])}
                        onClick={() => void handleSubmitMeetingActionFeedback(act, 'accepted')}
                      >
                        采纳执行
                      </button>
                      <button
                        type="button"
                        className="action-inbox-calibration-btn is-downgrade"
                        disabled={Boolean(busyIds[`mtg-fb:${act.id}`])}
                        onClick={() => void handleSubmitMeetingActionFeedback(act, 'fix_in_execution')}
                      >
                        降级落地调
                      </button>
                      <button
                        type="button"
                        className="action-inbox-calibration-btn is-out-of-scope"
                        disabled={Boolean(busyIds[`mtg-fb:${act.id}`])}
                        onClick={() => void handleSubmitMeetingActionFeedback(act, 'out_of_scope')}
                      >
                        非我职责
                      </button>
                    </div>
                  </div>
                )}
              </article>
            )
          })}

          {/* Scheduled Reminders */}
          {visibleSchedules.map((sched) => {
            const isAlert = isPatrolAlertSchedule(sched)
            const isOk = isPatrolOkSchedule(sched)
            if (isOk) {
              return (
                <article
                  key={`sched-${sched.id}`}
                  className="action-inbox-card is-schedule is-patrol-ok"
                  data-patrol-status="ok"
                  style={{
                    padding: '8px 12px',
                    gap: 4,
                    borderLeft: '3px solid #14a67a',
                    background: 'rgba(20, 166, 122, 0.04)',
                  }}
                >
                  <div className="action-inbox-card-head">
                    <div className="action-inbox-card-meta">
                      <span className="action-inbox-brand" style={{ color: '#0f7a5a' }} aria-hidden="true">
                        <IconShieldCheck size={14} />
                      </span>
                      <strong className="action-inbox-card-title">{sched.name || '定时巡检'}</strong>
                      <Badge size="xs" variant="light" color="teal">
                        巡检正常
                      </Badge>
                      <Badge size="xs" variant="light" color={sched.enabled ? 'gray' : 'gray'}>
                        {formatScheduleCadence(sched)}
                      </Badge>
                      {sched.next_run_at && (
                        <span className="action-inbox-time">
                          下次：{sched.next_run_at.slice(0, 16).replace('T', ' ')}
                        </span>
                      )}
                    </div>
                    <div className="action-inbox-card-right">
                      <Switch
                        size="xs"
                        checked={sched.enabled}
                        aria-label={`开关定时提醒 ${sched.name}`}
                        onChange={(e) => void handleToggleSchedule(sched, e.currentTarget.checked)}
                      />
                      <button
                        type="button"
                        className="action-inbox-open-btn"
                        onClick={() => onOpenSession(sched.agent_id, sched.session_id)}
                      >
                        <span>进入对话</span>
                        <IconArrowRight size={13} aria-hidden="true" />
                      </button>
                      <button
                        type="button"
                        className="action-inbox-icon-ghost is-danger"
                        title="删除定时提醒"
                        aria-label={`删除定时提醒 ${sched.name || '定时提醒'}`}
                        disabled={Boolean(busyIds[`sched-del:${sched.id}`])}
                        onClick={() => void handleDeleteSchedule(sched)}
                      >
                        <IconTrash size={14} />
                      </button>
                    </div>
                  </div>
                  <p
                    className="action-inbox-summary"
                    style={{ fontSize: 12, color: 'var(--ibx-muted, #52525b)' }}
                  >
                    {sched.last_patrol_summary || '巡检正常，已静默归档'}
                  </p>
                </article>
              )
            }
            return (
              <article
                key={`sched-${sched.id}`}
                className={`action-inbox-card is-schedule${isAlert ? ' is-error is-patrol-alert' : ''}`}
                data-patrol-status={isAlert ? 'alert' : sched.patrol_mode ? 'pending' : undefined}
                style={
                  isAlert
                    ? {
                        borderColor: 'rgba(225, 29, 72, 0.45)',
                        borderLeft: '3px solid #e11d48',
                        background: 'rgba(225, 29, 72, 0.05)',
                      }
                    : undefined
                }
              >
                <div className="action-inbox-card-head">
                  <div className="action-inbox-card-meta">
                    <span
                      className="action-inbox-brand"
                      style={isAlert ? { color: '#e11d48' } : undefined}
                      aria-hidden="true"
                    >
                      {isAlert ? <IconAlertTriangle size={15} /> : <IconClock size={14} />}
                    </span>
                    <strong className="action-inbox-card-title">{sched.name || '定时提醒'}</strong>
                    {isAlert && (
                      <Badge size="xs" variant="filled" color="red">
                        巡检异常
                      </Badge>
                    )}
                    {sched.patrol_mode && !isAlert && (
                      <Badge size="xs" variant="light" color="gray">
                        巡检模式
                      </Badge>
                    )}
                    <Badge size="xs" variant="light" color={isAlert ? 'red' : sched.enabled ? 'teal' : 'gray'}>
                      {formatScheduleCadence(sched)}
                    </Badge>
                    {sched.next_run_at && (
                      <span className="action-inbox-time">
                        下次：{sched.next_run_at.slice(0, 16).replace('T', ' ')}
                      </span>
                    )}
                  </div>
                  <div className="action-inbox-card-right">
                    <Switch
                      size="xs"
                      checked={sched.enabled}
                      aria-label={`开关定时提醒 ${sched.name}`}
                      onChange={(e) => void handleToggleSchedule(sched, e.currentTarget.checked)}
                    />
                    <button
                      type="button"
                      className="action-inbox-open-btn"
                      onClick={() => onOpenSession(sched.agent_id, sched.session_id)}
                    >
                      <span>{isAlert ? '进入排查' : '进入对话'}</span>
                      <IconArrowRight size={13} aria-hidden="true" />
                    </button>
                    <button
                      type="button"
                      className="action-inbox-icon-ghost is-danger"
                      title="删除定时提醒"
                      aria-label={`删除定时提醒 ${sched.name || '定时提醒'}`}
                      disabled={Boolean(busyIds[`sched-del:${sched.id}`])}
                      onClick={() => void handleDeleteSchedule(sched)}
                    >
                      <IconTrash size={14} />
                    </button>
                  </div>
                </div>
                {isAlert && (sched.last_patrol_summary || sched.last_error) && (
                  <p
                    className="action-inbox-summary"
                    style={{
                      padding: '6px 9px',
                      borderRadius: 7,
                      background: 'rgba(225, 29, 72, 0.08)',
                      color: 'var(--ibx-danger, #c92a2a)',
                      fontWeight: 520,
                    }}
                  >
                    {sched.last_patrol_summary || sched.last_error}
                  </p>
                )}
                {sched.prompt && <p className="action-inbox-summary">{sched.prompt}</p>}
              </article>
            )
          })}

          {/* Completed Items (Personal Todos + Meeting Actions) */}
          {visibleDoneTodos.map((todo) => (
            <article key={`done-todo-${todo.id}`} className="action-inbox-card is-done-item">
              <div className="action-inbox-todo-row">
                <button
                  type="button"
                  className="action-inbox-check-btn is-checked"
                  aria-label={`恢复待办 ${todo.text}`}
                  onClick={() => void handleToggleTodo(todo)}
                >
                  <IconCheck size={11} stroke={2.8} />
                </button>
                <div className="action-inbox-todo-main">
                  <div className="action-inbox-todo-title is-done">{todo.text}</div>
                  <div className="action-inbox-todo-meta">
                    <span className="action-inbox-project-tag">个人待办</span>
                    {todo.recurrence && (
                      <span className="action-inbox-recurrence-tag">
                        <IconRepeat size={11} />
                        <span>{formatTodoRecurrenceLabel(todo.recurrence)}</span>
                      </span>
                    )}
                    {todo.project_key && (
                      <span className="action-inbox-project-tag">
                        {projectNameByKey.get(todo.project_key) || todo.project_key}
                      </span>
                    )}
                    {todo.linked_session_key && parseTodoSessionKey(todo.linked_session_key) && (
                      <button
                        type="button"
                        className="action-inbox-link-chip"
                        onClick={() => handleJumpTodoSession(todo)}
                      >
                        <IconLink size={11} />
                        <span>{sessionByKey.get(todo.linked_session_key)?.title || '跳转关联会话'}</span>
                      </button>
                    )}
                    {todo.source_path && (
                      <button
                        type="button"
                        className="action-inbox-link-chip"
                        title={todo.source_path}
                        onClick={() => handleOpenTodoSource(todo)}
                      >
                        <IconFileText size={11} />
                        <span>{todoSourceBasename(todo.source_path)}</span>
                      </button>
                    )}
                  </div>
                </div>
                <div className="action-inbox-todo-ops">
                  <Button
                    size="compact-xs"
                    variant="subtle"
                    color="gray"
                    leftSection={<IconArrowBackUp size={12} />}
                    onClick={() => void handleToggleTodo(todo)}
                  >
                    恢复未完成
                  </Button>
                  <button
                    type="button"
                    className="action-inbox-icon-ghost is-danger"
                    aria-label={`删除已完成待办 ${todo.text}`}
                    onClick={() => void handleDeleteTodo(todo)}
                  >
                    <IconTrash size={14} />
                  </button>
                </div>
              </div>
            </article>
          ))}

          {visibleDoneMeetings.map((act) => (
            <article key={`done-mtg-${act.id}`} className="action-inbox-card is-done-item is-meeting">
              <div className="action-inbox-todo-row">
                <button
                  type="button"
                  className="action-inbox-check-btn is-checked"
                  aria-label={`恢复会议行动项 ${act.text}`}
                  onClick={() => void handleToggleMeetingAction(act, 'open')}
                >
                  <IconCheck size={11} stroke={2.8} />
                </button>
                <div className="action-inbox-todo-main">
                  <div className="action-inbox-todo-title is-done">{act.text}</div>
                  {act.note && (
                    <div className="action-inbox-todo-note" title={act.note}>
                      {act.note}
                    </div>
                  )}
                  <div className="action-inbox-todo-meta">
                    <button
                      type="button"
                      className="action-inbox-meeting-chip"
                      title={`查看会议纪要：${act.meeting_title || '会议纪要'}`}
                      onClick={() => handleOpenMeetingMinutes(act.meeting_id)}
                    >
                      <IconMicrophone size={11} />
                      <span>{act.meeting_title || '会议纪要'}</span>
                    </button>
                    {act.owner && <span className="action-inbox-project-tag">{act.owner}</span>}
                    {act.recurrence && (
                      <span className="action-inbox-recurrence-tag">
                        <IconRepeat size={11} />
                        <span>{formatTodoRecurrenceLabel(act.recurrence)}</span>
                      </span>
                    )}
                    {act.project_key && (
                      <span className="action-inbox-project-tag">
                        {projectNameByKey.get(act.project_key) || act.project_key}
                      </span>
                    )}
                    {act.last_decision && formatTodoDecisionLabel(act.last_decision) && (
                      <span className={`action-inbox-decision-tag is-${act.last_decision}`}>
                        {formatTodoDecisionLabel(act.last_decision)}
                      </span>
                    )}
                    {act.linked_session_key && parseTodoSessionKey(act.linked_session_key) && (
                      <button
                        type="button"
                        className="action-inbox-link-chip"
                        onClick={() => handleJumpTodoSession(act)}
                      >
                        <IconLink size={11} />
                        <span>{sessionByKey.get(act.linked_session_key)?.title || '跳转关联会话'}</span>
                      </button>
                    )}
                    {act.source_path && (
                      <button
                        type="button"
                        className="action-inbox-link-chip"
                        title={act.source_path}
                        onClick={() => handleOpenTodoSource(act)}
                      >
                        <IconFileText size={11} />
                        <span>{todoSourceBasename(act.source_path)}</span>
                      </button>
                    )}
                  </div>
                </div>
                <div className="action-inbox-todo-ops">
                  <Button
                    size="compact-xs"
                    variant="subtle"
                    color="gray"
                    leftSection={<IconArrowBackUp size={12} />}
                    onClick={() => void handleToggleMeetingAction(act, 'open')}
                  >
                    恢复未完成
                  </Button>
                  <button
                    type="button"
                    className="action-inbox-icon-ghost is-danger"
                    aria-label={`删除已完成会议行动项 ${act.text}`}
                    disabled={Boolean(busyIds[`mtg-del:${act.id}`])}
                    onClick={() => void handleDeleteMeetingAction(act)}
                  >
                    <IconTrash size={14} />
                  </button>
                </div>
              </div>
            </article>
          ))}

          {/* Agent Decision Items (Approvals / Questions / Errors / Ready) */}
          {visibleAgentItems.map((item) => {
            const badge = kindBadge(item.kind)
            const busy = Boolean(busyIds[item.id])
            const draft = replyDrafts[item.id] || ''
            const sessionCommands = Object.values(commandsMap).filter(
              (c) => scopeKey(c.agent_id, c.session_id) === item.sessionKey,
            )
            return (
              <article key={item.id} className={`action-inbox-card is-${item.kind}`}>
                <div className="action-inbox-card-head">
                  <div className="action-inbox-card-meta">
                    <span className="action-inbox-brand" aria-hidden="true">
                      {item.agent && !isOfficeProfile ? (
                        <AgentBrandIcon kind={item.agent.kind} size={15} />
                      ) : item.kind === 'question' ? (
                        <IconMessageQuestion size={15} />
                      ) : item.kind === 'error' ? (
                        <IconAlertTriangle size={15} />
                      ) : (
                        <IconShieldCheck size={15} />
                      )}
                    </span>
                    <strong className="action-inbox-card-title" title={item.title}>{item.title}</strong>
                    {item.session?.project_name && (
                      <span className="action-inbox-project-tag">{item.session.project_name}</span>
                    )}
                    <Badge size="xs" variant="light" color={badge.color}>
                      {item.artifactReview ? '方案待确认' : badge.label}
                    </Badge>
                  </div>
                  <div className="action-inbox-card-right">
                    {item.timestamp && (
                      <span className="action-inbox-time">{formatRelativeTime(item.timestamp)}</span>
                    )}
                    <button
                      type="button"
                      className="action-inbox-open-btn"
                      onClick={() => {
                        if (item.kind === 'ready' || item.kind === 'error') markRead(item.sessionKey)
                        onOpenSession(item.agentId, item.sessionId)
                      }}
                    >
                      <span>进入</span>
                      <IconArrowRight size={13} aria-hidden="true" />
                    </button>
                  </div>
                </div>

                {item.kind === 'question' && item.approval ? (
                  <div className="action-inbox-embedded-card">
                    <UserInputCard approval={item.approval} />
                  </div>
                ) : item.kind === 'question' && item.questionMessage ? (
                  <div className="action-inbox-embedded-card">
                    <AsyncUserInputCard message={item.questionMessage} commands={sessionCommands} />
                  </div>
                ) : item.kind === 'question' && item.artifactReview ? (
                  <div className="action-inbox-embedded-card">
                    <ArtifactReviewCard
                      artifact={item.artifactReview}
                      session={item.session}
                      commands={sessionCommands}
                      turnEndAt={item.artifactTurnEndAt}
                      readOnly={item.session?.control_state === 'readonly'}
                      compact
                    />
                  </div>
                ) : (
                  <>
                    <p className="action-inbox-summary">{item.summary}</p>
                    {item.detail && <pre className="action-inbox-code">{item.detail}</pre>}
                  </>
                )}

                {item.kind === 'approval' && item.canApproveInline && (
                  <div className="action-inbox-actions">
                    <Button
                      size="xs"
                      variant="subtle"
                      color="gray"
                      disabled={busy}
                      onClick={() => void handleDecision(item, 'cancel')}
                    >
                      拒绝
                    </Button>
                    <Button
                      size="xs"
                      color="dark"
                      loading={busy}
                      leftSection={<IconCheck size={14} />}
                      onClick={() => void handleDecision(item, 'approve')}
                    >
                      批准执行
                    </Button>
                  </div>
                )}

                {(item.kind === 'ready' || item.kind === 'error') && (
                  <div className="action-inbox-reply-row">
                    {item.canQuickReply && (
                      <form
                        className="action-inbox-quick-form"
                        onSubmit={(e) => {
                          e.preventDefault()
                          void handleQuickReply(item)
                        }}
                      >
                        <input
                          type="text"
                          aria-label={`快捷回复 ${item.title}`}
                          placeholder={item.kind === 'error' ? '输入重试或处理指令…' : '输入下一步指令…'}
                          value={draft}
                          disabled={busy}
                          onChange={(e) => setReplyDrafts((prev) => ({ ...prev, [item.id]: e.target.value }))}
                        />
                        <button
                          type="submit"
                          className="action-inbox-send-btn"
                          aria-label="发送快捷指令"
                          disabled={busy || !draft.trim()}
                        >
                          <IconSend size={15} aria-hidden="true" />
                        </button>
                      </form>
                    )}
                    <button
                      type="button"
                      className="action-inbox-read-btn"
                      onClick={() => markRead(item.sessionKey)}
                    >
                      标为已读
                    </button>
                  </div>
                )}
              </article>
            )
          })}
        </div>
      )}

      {/* Session Picker Modal for Dispatching Tasks to AI Assistant */}
      <Modal
        opened={dispatchTask !== null}
        onClose={() => setDispatchTask(null)}
        title="交由 AI 助手协助处理"
        size="sm"
        withinPortal
      >
        <Stack gap="sm">
          {dispatchTask && (
            <Text size="xs" c="dimmed">
              待办：{dispatchTask.title}
            </Text>
          )}
          <TextInput
            size="xs"
            leftSection={<IconSearch size={13} />}
            placeholder="搜索对话标题或工作空间…"
            value={dispatchSearch}
            onChange={(e) => setDispatchSearch(e.currentTarget.value)}
          />
          <div className="action-inbox-session-list">
            {recentSessions.length === 0 ? (
              <Text size="xs" c="dimmed" ta="center" py="md">
                暂无可选对话，可先复制内容后新建对话粘贴。
              </Text>
            ) : (
              recentSessions.map((s) => (
                <button
                  key={`${s.agent_id}:${s.id}`}
                  type="button"
                  className="action-inbox-session-row"
                  onClick={() => dispatchToSession(s.agent_id, s.id)}
                >
                  <span className="action-inbox-session-title">{s.title || '未命名对话'}</span>
                  {s.project_name && <span className="action-inbox-session-sub">{s.project_name}</span>}
                </button>
              ))
            )}
          </div>
          <Group justify="space-between">
            <Button
              size="xs"
              variant="subtle"
              color="gray"
              leftSection={<IconCopy size={13} />}
              onClick={() => {
                if (!dispatchTask) return
                void navigator.clipboard.writeText(dispatchTask.prompt)
                setDispatchTask(null)
                notifications.show({ color: 'teal', message: '已复制到剪贴板' })
              }}
            >
              仅复制到剪贴板
            </Button>
            <Button size="xs" variant="subtle" color="gray" onClick={() => setDispatchTask(null)}>
              取消
            </Button>
          </Group>
        </Stack>
      </Modal>

      {/* Friendly Create Scheduled Reminder Modal */}
      <Modal
        opened={reminderModalOpen}
        onClose={() => {
          if (!reminderSaving) setReminderModalOpen(false)
        }}
        title="新建定时提醒"
        size="md"
        withinPortal
      >
        <form onSubmit={(e) => void handleCreateReminder(e)}>
          <Stack gap="sm">
            <TextInput
              size="xs"
              label="提醒名称（可选）"
              placeholder="例如：每日晨报提醒（留空自动取提醒内容首行）"
              value={reminderDraft.name}
              onChange={(e) => {
                const value = e.currentTarget.value
                setReminderDraft((prev) => ({ ...prev, name: value }))
              }}
              disabled={reminderSaving}
            />

            <Textarea
              size="xs"
              label="提醒内容"
              placeholder="例如：提醒我整理今日待办清单并同步项目进度"
              minRows={3}
              required
              value={reminderDraft.prompt}
              onChange={(e) => {
                const value = e.currentTarget.value
                setReminderDraft((prev) => ({ ...prev, prompt: value }))
                setReminderError(null)
              }}
              disabled={reminderSaving}
            />

            <div className="action-inbox-reminder-field">
              <span className="action-inbox-reminder-label">触发方式</span>
              <div className="action-inbox-reminder-pills" role="radiogroup" aria-label="触发方式">
                {(
                  [
                    ['once', '一次性'],
                    ['daily', '每天'],
                    ['weekdays', '每工作日'],
                    ['weekly', '每周几'],
                    ['cron', '可视化 Cron'],
                  ] as const satisfies ReadonlyArray<readonly [ReminderTriggerMode, string]>
                ).map(([modeValue, label]) => (
                  <button
                    key={modeValue}
                    type="button"
                    role="radio"
                    aria-checked={reminderDraft.mode === modeValue}
                    className={`action-inbox-reminder-pill${reminderDraft.mode === modeValue ? ' is-active' : ''}`}
                    disabled={reminderSaving}
                    onClick={() => {
                      setReminderDraft((prev) => ({ ...prev, mode: modeValue }))
                      setReminderError(null)
                    }}
                  >
                    {label}
                  </button>
                ))}
              </div>
            </div>

            {reminderDraft.mode === 'cron' ? (
              <CronBuilder
                value={reminderDraft.cronExpr || '40 9 * * 1-5'}
                onChange={(nextExpr) => {
                  setReminderDraft((prev) => ({ ...prev, cronExpr: nextExpr }))
                  setReminderError(null)
                }}
                timezone={reminderDraft.timezone || DEFAULT_CRON_TIMEZONE}
                onTimezoneChange={(nextTimezone) => {
                  setReminderDraft((prev) => ({ ...prev, timezone: nextTimezone }))
                  setReminderError(null)
                }}
                showTimezoneSelect
                disabled={reminderSaving}
              />
            ) : reminderDraft.mode === 'once' ? (
              <label className="action-inbox-reminder-field">
                <span className="action-inbox-reminder-label">提醒日期与时间</span>
                <input
                  type="datetime-local"
                  aria-label="提醒日期与时间"
                  className="action-inbox-reminder-native-input"
                  value={reminderDraft.onceLocal}
                  disabled={reminderSaving}
                  onChange={(e) => {
                    const value = e.currentTarget.value
                    setReminderDraft((prev) => ({ ...prev, onceLocal: value }))
                    setReminderError(null)
                  }}
                />
              </label>
            ) : (
              <>
                {reminderDraft.mode === 'weekly' && (
                  <div className="action-inbox-reminder-field">
                    <span className="action-inbox-reminder-label">重复星期</span>
                    <div className="action-inbox-weekday-row" role="group" aria-label="选择星期">
                      {REMINDER_WEEKDAY_ITEMS.map((day) => {
                        const active = Boolean(reminderDraft.weekdayMask & day.bit)
                        return (
                          <button
                            key={day.bit}
                            type="button"
                            aria-pressed={active}
                            aria-label={`周${day.label}`}
                            className={`action-inbox-weekday-btn${active ? ' is-active' : ''}`}
                            disabled={reminderSaving}
                            onClick={() => {
                              setReminderDraft((prev) => {
                                const nextMask = active
                                  ? prev.weekdayMask & ~day.bit
                                  : prev.weekdayMask | day.bit
                                return { ...prev, weekdayMask: nextMask || day.bit }
                              })
                              setReminderError(null)
                            }}
                          >
                            {day.label}
                          </button>
                        )
                      })}
                    </div>
                  </div>
                )}

                <label className="action-inbox-reminder-field">
                  <span className="action-inbox-reminder-label">提醒时间</span>
                  <input
                    type="time"
                    aria-label="提醒时间"
                    className="action-inbox-reminder-native-input"
                    value={reminderDraft.time}
                    disabled={reminderSaving}
                    onChange={(e) => {
                      const value = e.currentTarget.value
                      setReminderDraft((prev) => ({ ...prev, time: value }))
                      setReminderError(null)
                    }}
                  />
                </label>
              </>
            )}

            <div
              className="action-inbox-reminder-field"
              style={{
                padding: '8px 10px',
                borderRadius: 8,
                border: '1px solid var(--mantine-color-default-border)',
                background: reminderDraft.patrolMode ? 'rgba(20, 166, 122, 0.06)' : 'transparent',
              }}
            >
              <Group justify="space-between" wrap="nowrap" gap="xs">
                <div>
                  <div className="action-inbox-reminder-label">巡检模式（正常静默、异常强提醒）</div>
                  <Text size="xs" c="dimmed">
                    全绿巡检结果自动静默归档；命中异常关键词或报错时置顶强提醒。
                  </Text>
                </div>
                <Switch
                  size="xs"
                  color="teal"
                  aria-label="巡检模式（正常静默、异常强提醒）"
                  checked={Boolean(reminderDraft.patrolMode)}
                  disabled={reminderSaving}
                  onChange={(e) => {
                    const checked = e.currentTarget.checked
                    setReminderDraft((prev) => ({ ...prev, patrolMode: checked }))
                  }}
                />
              </Group>
              {reminderDraft.patrolMode && (
                <TextInput
                  size="xs"
                  mt={4}
                  label="异常告警关键词（可选）"
                  placeholder="默认：失败,报错,异常,超时,缺口,中断,告警,failed,error,timeout,exception,critical"
                  value={reminderDraft.alertKeywords || ''}
                  disabled={reminderSaving}
                  onChange={(e) => {
                    const value = e.currentTarget.value
                    setReminderDraft((prev) => ({ ...prev, alertKeywords: value }))
                  }}
                />
              )}
            </div>

            <label className="action-inbox-reminder-field">
              <span className="action-inbox-reminder-label">关联目标对话</span>
              {reminderSessionOptions.length === 0 ? (
                <Text size="xs" c="dimmed">
                  当前暂无可用对话，请先创建一个对话后再设置定时提醒。
                </Text>
              ) : (
                <select
                  aria-label="关联目标对话"
                  className="action-inbox-reminder-native-input"
                  value={reminderDraft.sessionKey}
                  disabled={reminderSaving}
                  onChange={(e) => {
                    const value = e.currentTarget.value
                    setReminderDraft((prev) => ({ ...prev, sessionKey: value }))
                    setReminderError(null)
                  }}
                >
                  {reminderSessionOptions.map((s) => {
                    const sKey = scopeKey(s.agent_id, s.id)
                    return (
                      <option key={sKey} value={sKey}>
                        {s.title || '未命名对话'}
                        {s.project_name ? ` · ${s.project_name}` : ''}
                      </option>
                    )
                  })}
                </select>
              )}
            </label>

            <div className="action-inbox-reminder-summary" role="status">
              {formatReminderHumanSummary(reminderDraft)}
            </div>

            {reminderError && (
              <div className="action-inbox-reminder-error" role="alert">
                {reminderError}
              </div>
            )}

            <Group justify="flex-end" gap="xs" mt="xs">
              <Button
                size="xs"
                variant="subtle"
                color="gray"
                disabled={reminderSaving}
                onClick={() => setReminderModalOpen(false)}
              >
                取消
              </Button>
              <Button
                type="submit"
                size="xs"
                color="dark"
                loading={reminderSaving}
                disabled={reminderSessionOptions.length === 0}
              >
                创建提醒
              </Button>
            </Group>
          </Stack>
        </form>
      </Modal>
    </div>
  )
}
