import { useCallback, useEffect, useMemo, useRef, useState } from 'react'
import {
  ActionIcon,
  Badge,
  Box,
  Button,
  Checkbox,
  Divider,
  Group,
  Image,
  Modal,
  ScrollArea,
  SegmentedControl,
  Select,
  Stack,
  Text,
  Textarea,
  TextInput,
} from '@mantine/core'
import { notifications } from '@mantine/notifications'
import {
  IconBrain,
  IconChecklist,
  IconChevronLeft,
  IconChevronRight,
  IconFile,
  IconLink,
  IconMessageForward,
  IconMessagePlus,
  IconPhoto,
  IconSearch,
  IconSend,
  IconShare,
  IconSparkles,
} from '@tabler/icons-react'
import { useQueryClient } from '@tanstack/react-query'
import { useLocation, useNavigate } from 'react-router-dom'
import { api, type ConciergeLiveState, type NoosphereRealm, type ShareInboxFile, type ShareInboxItem, type ShareInboxNotice } from '../../api/client'
import { isEphemeralSession, scopeKey } from '../../domain/semantics'
import type { Attachment, DraftAttachment, Project, Session } from '../../domain/types'
import { useAstrorderStore } from '../../state/store'

type RouteDestination = 'session' | 'new_session' | 'noosphere' | 'todo'

function formatFileSize(bytes: number): string {
  if (!Number.isFinite(bytes) || bytes <= 0) return '0 B'
  if (bytes < 1024) return `${bytes} B`
  if (bytes < 1024 * 1024) return `${(bytes / 1024).toFixed(1)} KB`
  return `${(bytes / (1024 * 1024)).toFixed(1)} MB`
}

function buildInitialBody(item: ShareInboxItem): string {
  const parts: string[] = []
  const extracted = (item.extracted_text || '').trim()
  const text = (item.text || '').trim()
  const url = (item.url || '').trim()
  if (extracted) {
    parts.push(extracted)
  } else if (text) {
    parts.push(text)
  }
  if (url && !parts.some((p) => p.includes(url))) {
    parts.push(url)
  }
  return parts.join('\n\n').trim()
}

const PLACEHOLDER_TITLES = new Set([
  'win32 transfertarget sample',
  'transfertarget sample',
  'win32 sharetarget sample',
  'sharetarget sample',
  'share target sample',
])

function cleanShareTitle(raw?: string): string {
  const trimmed = (raw || '').trim()
  if (!trimmed) return ''
  if (PLACEHOLDER_TITLES.has(trimmed.toLowerCase())) return ''
  return trimmed
}

function isTimestampOrNoiseLine(line: string): boolean {
  const trimmed = line.trim()
  if (!trimmed) return true
  if (/^\d{4}[-/年]\d{1,2}[-/月]\d{1,2}[日]?(?:\s+\d{1,2}:\d{2}(?::\d{2})?)?$/.test(trimmed)) return true
  if (/^\d{1,2}:\d{2}(?::\d{2})?$/.test(trimmed)) return true
  // Skip lines without any CJK or alphanumeric word characters (e.g. separators, kaomoji)
  if (!/[\p{Script=Han}A-Za-z0-9]{2,}/u.test(trimmed)) return true
  return false
}

function suggestTitle(item: ShareInboxItem, body: string): string {
  const cleaned = cleanShareTitle(item.title)
  if (cleaned) {
    return cleaned.slice(0, 80)
  }
  const innerFiles = (item.files || []).filter((f) => f.from_archive || !f.name.toLowerCase().endsWith('.zip'))
  const meaningfulLine = body
    .split(/\r?\n/)
    .map((line) => line.trim())
    .find((line) => !isTimestampOrNoiseLine(line))
  if (innerFiles.length > 0 && meaningfulLine) {
    return `${innerFiles[0].name} · ${meaningfulLine}`.slice(0, 80)
  }
  if (innerFiles.length > 0) {
    return `${item.source_app || '外部共享'}：${innerFiles[0].name}`.slice(0, 80)
  }
  if (meaningfulLine) {
    return meaningfulLine.slice(0, 80)
  }
  if (item.files.length > 0) {
    return `${item.source_app || '外部共享'}：${item.files[0].name}`.slice(0, 80)
  }
  return `${item.source_app || '外部共享'}内容`
}

function defaultSelectedFileIds(files: ShareInboxFile[]): string[] {
  if (!files || files.length === 0) return []
  const hasExtracted = files.some((f) => f.from_archive)
  if (hasExtracted) {
    // Prefer extracted media/docs over the wrapper .zip when WeChat chat zip was unpacked.
    const inner = files.filter((f) => f.from_archive || !f.name.toLowerCase().endsWith('.zip'))
    if (inner.length > 0) return inner.map((f) => f.id)
  }
  return files.map((f) => f.id)
}

function composeSessionText(item: ShareInboxItem, body: string, instruction: string): string {
  const sourceLabel = item.source_app ? `来自 ${item.source_app} 的转发` : '外部转发内容'
  const blocks: string[] = []
  const trimmedInstruction = instruction.trim()
  const trimmedBody = body.trim()
  const cleanedTitle = cleanShareTitle(item.title)
  if (trimmedInstruction) {
    blocks.push(trimmedInstruction)
  }
  if (trimmedBody) {
    const header = cleanedTitle ? `[${sourceLabel} · ${cleanedTitle}]` : `[${sourceLabel}]`
    blocks.push(`${header}\n${trimmedBody}`)
  } else if (!trimmedInstruction) {
    blocks.push(`[${sourceLabel}] 请查看附带的文件。`)
  }
  return blocks.join('\n\n')
}

function parseSessionKey(key?: string): { agentId: string; sessionId: string } | null {
  if (!key) return null
  const sep = key.indexOf('::')
  if (sep <= 0 || sep >= key.length - 2) return null
  return { agentId: key.slice(0, sep), sessionId: key.slice(sep + 2) }
}

function randomCommandId(): string {
  if (typeof crypto !== 'undefined' && typeof crypto.randomUUID === 'function') {
    return crypto.randomUUID()
  }
  return `share-${Date.now()}-${Math.random().toString(16).slice(2, 10)}`
}

export function ShareInboxModal() {
  const navigate = useNavigate()
  const location = useLocation()
  const queryClient = useQueryClient()

  const sessionsMap = useAstrorderStore((s) => s.sessions)
  const agentsMap = useAstrorderStore((s) => s.agents)
  const projectsMap = useAstrorderStore((s) => s.projects)
  const liveActivityAt = useAstrorderStore((s) => s.liveActivityAt)

  const [queue, setQueue] = useState<ShareInboxItem[]>([])
  const [activeIndex, setActiveIndex] = useState(0)
  const [opened, setOpened] = useState(false)
  const [destination, setDestination] = useState<RouteDestination>('session')

  // Editable shared content & selected files
  const [editedBody, setEditedBody] = useState('')
  const [selectedFileIds, setSelectedFileIds] = useState<string[]>([])

  // Destination 1: Existing session
  const [sessionQuery, setSessionQuery] = useState('')
  const [selectedSessionKey, setSelectedSessionKey] = useState('')
  const [instruction, setInstruction] = useState('')

  // Destination 2: New session
  const [newAgentId, setNewAgentId] = useState('')
  const [newWorkspace, setNewWorkspace] = useState('')
  const [newSessionTitle, setNewSessionTitle] = useState('')

  // Destination 3: Noosphere (default: send to bound Noosphere realm session; optional: direct archive)
  const [realms, setRealms] = useState<NoosphereRealm[]>([])
  const [conciergeState, setConciergeState] = useState<ConciergeLiveState | null>(null)
  const [noosphereAction, setNoosphereAction] = useState<'session' | 'archive'>('session')
  const [noosphereRealmId, setNoosphereRealmId] = useState('')
  const [noosphereMode, setNoosphereMode] = useState<'memory' | 'knowledge'>('memory')
  const [noosphereTitle, setNoosphereTitle] = useState('')
  const [noosphereTags, setNoosphereTags] = useState('')
  const [noosphereInstruction, setNoosphereInstruction] = useState('')

  // Destination 4: Todo
  const [todoText, setTodoText] = useState('')
  const [todoPriority, setTodoPriority] = useState<'high' | 'medium' | 'low'>('medium')
  const [todoDueDate, setTodoDueDate] = useState('')
  const [todoNote, setTodoNote] = useState('')

  const [submitting, setSubmitting] = useState(false)
  const lastFetchRef = useRef(0)
  const activeItemIdRef = useRef<string | null>(null)
  const seenItemIdsRef = useRef<Set<string>>(new Set())
  const shownNoticeIdsRef = useRef<Set<string>>(new Set())

  const presentNotice = useCallback((notice?: ShareInboxNotice | null) => {
    if (!notice || !notice.id || shownNoticeIdsRef.current.has(notice.id)) return
    shownNoticeIdsRef.current.add(notice.id)
    notifications.show({
      id: `share-notice-${notice.id}`,
      color: notice.repaired ? 'teal' : 'orange',
      title: notice.title || '外部转发提示',
      message: notice.message,
      autoClose: 10_000,
    })
  }, [])

  const chatRoutePrefix = location.pathname.startsWith('/mobile') ? '/mobile/chat' : '/chat'
  const buildChatPath = (sessionId: string, agentId: string) =>
    `${chatRoutePrefix}/${encodeURIComponent(sessionId)}?agent_id=${encodeURIComponent(agentId)}`

  const activeItem = queue[activeIndex] ?? queue[0] ?? null

  const sortedSessions = useMemo<Session[]>(() => {
    const list = Object.values(sessionsMap).filter((s) => !s.archived && !isEphemeralSession(s))
    return list.sort((a, b) => {
      const ka = scopeKey(a.agent_id, a.id)
      const kb = scopeKey(b.agent_id, b.id)
      const ta = Math.max(Date.parse(a.updated_at || '') || 0, liveActivityAt[ka] || 0)
      const tb = Math.max(Date.parse(b.updated_at || '') || 0, liveActivityAt[kb] || 0)
      return tb - ta
    })
  }, [sessionsMap, liveActivityAt])

  const filteredSessions = useMemo(() => {
    const q = sessionQuery.trim().toLowerCase()
    if (!q) return sortedSessions.slice(0, 40)
    return sortedSessions
      .filter((s) => {
        const hay = `${s.title || ''} ${s.id} ${s.workspace || ''} ${s.agent_id} ${s.project_name || ''}`.toLowerCase()
        return hay.includes(q)
      })
      .slice(0, 40)
  }, [sortedSessions, sessionQuery])

  const availableAgents = useMemo(() => {
    return Object.values(agentsMap).sort((a, b) => {
      const aReady = a.status === 'ready' ? 0 : 1
      const bReady = b.status === 'ready' ? 0 : 1
      if (aReady !== bReady) return aReady - bReady
      return (a.name || a.id).localeCompare(b.name || b.id)
    })
  }, [agentsMap])

  const availableProjects = useMemo<Project[]>(() => {
    const seen = new Set<string>()
    const out: Project[] = []
    for (const p of Object.values(projectsMap)) {
      const ws = (p.workspace || '').trim()
      if (!ws || seen.has(ws)) continue
      seen.add(ws)
      out.push(p)
    }
    return out.sort((a, b) => (a.project_name || a.workspace || '').localeCompare(b.project_name || b.workspace || ''))
  }, [projectsMap])

  const loadPending = useCallback(async (force = false) => {
    const now = Date.now()
    if (!force && now - lastFetchRef.current < 2500) return
    lastFetchRef.current = now
    try {
      const res = await api.listShareInbox('pending')
      presentNotice(res.notice)
      const items = (Array.isArray(res.items) ? res.items : []).filter(
        (it) => it && it.id && !seenItemIdsRef.current.has(it.id),
      )
      if (items.length > 0) {
        for (const it of items) {
          seenItemIdsRef.current.add(it.id)
        }
        setQueue((prev) => {
          const existingIds = new Set(prev.map((p) => p.id))
          const fresh = items.filter((it) => !existingIds.has(it.id))
          if (fresh.length === 0) return prev
          return [...fresh, ...prev]
        })
        setActiveIndex(0)
        setOpened(true)
      }
    } catch {
      // Ignore transient offline errors; next WebSocket push or focus will retry.
    }
  }, [presentNotice])

  // Initial check + window focus sync (covers cold launch from Windows ShareTarget)
  useEffect(() => {
    void loadPending(true)
    const onFocus = () => {
      void loadPending(false)
    }
    window.addEventListener('focus', onFocus)
    return () => window.removeEventListener('focus', onFocus)
  }, [loadPending])

  // Realtime push from WebSocket eventHub (`share_inbox.received`)
  useEffect(() => {
    const onReceived = (ev: Event) => {
      const detail = (ev as CustomEvent<{ item?: ShareInboxItem; id?: string }>).detail
      const incoming = detail?.item
      if (incoming && incoming.id) {
        seenItemIdsRef.current.add(incoming.id)
        setQueue((prev) => {
          const rest = prev.filter((it) => it.id !== incoming.id)
          return [incoming, ...rest]
        })
        setActiveIndex(0)
        setOpened(true)
      } else {
        void loadPending(true)
      }
    }
    const onNotice = (ev: Event) => {
      const detail = (ev as CustomEvent<{ notice?: ShareInboxNotice } & Partial<ShareInboxNotice>>).detail
      const notice = detail?.notice || (detail?.id && detail?.message ? (detail as ShareInboxNotice) : null)
      presentNotice(notice)
    }
    window.addEventListener('astrorder:share-inbox-received', onReceived)
    window.addEventListener('astrorder:share-inbox-notice', onNotice)
    return () => {
      window.removeEventListener('astrorder:share-inbox-received', onReceived)
      window.removeEventListener('astrorder:share-inbox-notice', onNotice)
    }
  }, [loadPending, presentNotice])

  // Load Noosphere realms & bound realm sessions lazily when modal is open
  useEffect(() => {
    if (!opened) return
    let cancelled = false
    Promise.allSettled([api.getNoosphereOverview(), api.getConciergeState()]).then(([overviewRes, conciergeRes]) => {
      if (cancelled) return
      let nextRealms: NoosphereRealm[] = []
      let preferredRealm = ''
      if (overviewRes.status === 'fulfilled' && overviewRes.value) {
        nextRealms = (Array.isArray(overviewRes.value.realms) ? overviewRes.value.realms : []).filter((r) => !r.archived)
        setRealms(nextRealms)
        if (overviewRes.value.active_realm_id) {
          preferredRealm = overviewRes.value.active_realm_id
        }
      }
      if (conciergeRes.status === 'fulfilled' && conciergeRes.value) {
        setConciergeState(conciergeRes.value)
        if (!preferredRealm && conciergeRes.value.active_realm_id) {
          preferredRealm = conciergeRes.value.active_realm_id
        }
      }
      if (!noosphereRealmId) {
        const pick =
          (preferredRealm && nextRealms.some((r) => r.id === preferredRealm) ? preferredRealm : '') ||
          nextRealms[0]?.id ||
          ''
        if (pick) setNoosphereRealmId(pick)
      }
    })
    return () => {
      cancelled = true
    }
  }, [opened, noosphereRealmId])

  const resolvedNoosphereSession = useMemo(() => {
    const realmId = noosphereRealmId || conciergeState?.active_realm_id || realms[0]?.id || ''
    const realm = realms.find((r) => r.id === realmId)
    const boundKey =
      (realmId &&
        (conciergeState?.realm_session_keys?.[realmId] ||
          conciergeState?.settings?.realm_session_keys?.[realmId])) ||
      conciergeState?.steward_session_key ||
      ''
    const boundTitle =
      (realmId && conciergeState?.realm_session_titles?.[realmId]) ||
      conciergeState?.steward_session_title ||
      ''
    const parsed = parseSessionKey(boundKey)
    if (parsed) {
      const storeSession = sessionsMap[scopeKey(parsed.agentId, parsed.sessionId)]
      return {
        agentId: parsed.agentId,
        sessionId: parsed.sessionId,
        title: storeSession?.title || boundTitle || (realm ? `识海 · ${realm.name}` : parsed.sessionId),
        agentName: agentsMap[parsed.agentId]?.name || parsed.agentId,
        realmName: realm?.name || '',
        isFallbackSteward: Boolean(
          realmId &&
            !conciergeState?.realm_session_keys?.[realmId] &&
            !conciergeState?.settings?.realm_session_keys?.[realmId] &&
            conciergeState?.steward_session_key,
        ),
      }
    }
    // Fallback: match any active session whose workspace matches the realm's managed workspace
    if (realm?.managed_workspace) {
      const wsMatch = sortedSessions.find(
        (s) => s.workspace && s.workspace.toLowerCase() === realm.managed_workspace!.toLowerCase(),
      )
      if (wsMatch) {
        return {
          agentId: wsMatch.agent_id,
          sessionId: wsMatch.id,
          title: wsMatch.title || `识海 · ${realm.name}`,
          agentName: agentsMap[wsMatch.agent_id]?.name || wsMatch.agent_id,
          realmName: realm.name,
          isFallbackSteward: false,
        }
      }
    }
    return null
  }, [agentsMap, conciergeState, noosphereRealmId, realms, sessionsMap, sortedSessions])

  // Sync form fields whenever active share item changes
  useEffect(() => {
    if (!activeItem) {
      activeItemIdRef.current = null
      return
    }
    if (activeItemIdRef.current === activeItem.id) return
    activeItemIdRef.current = activeItem.id

    const initialBody = buildInitialBody(activeItem)
    const title = suggestTitle(activeItem, initialBody)
    setEditedBody(initialBody)
    setSelectedFileIds(defaultSelectedFileIds(activeItem.files || []))
    setInstruction('')
    setNoosphereInstruction('')
    setNewSessionTitle(title)
    setNoosphereTitle(title)
    setNoosphereTags(activeItem.source_app?.includes('微信') || activeItem.source_app?.toLowerCase().includes('weixin') ? '微信转发' : '外部共享')
    setTodoText(title)
    setTodoNote(initialBody)
    setTodoPriority('medium')
    setTodoDueDate('')

    // Preselect currently open chat session if viewing one, else most recent session
    const chatMatch = /^\/chat\/([^/?#]+)/.exec(location.pathname)
    const urlAgent = new URLSearchParams(location.search).get('agent_id')
    if (chatMatch && urlAgent) {
      const key = scopeKey(urlAgent, decodeURIComponent(chatMatch[1]))
      if (sessionsMap[key] && !sessionsMap[key].archived) {
        setSelectedSessionKey(key)
      } else if (sortedSessions[0]) {
        setSelectedSessionKey(scopeKey(sortedSessions[0].agent_id, sortedSessions[0].id))
      }
    } else if (sortedSessions[0]) {
      setSelectedSessionKey(scopeKey(sortedSessions[0].agent_id, sortedSessions[0].id))
    }

    if (availableAgents[0] && !newAgentId) {
      setNewAgentId(availableAgents[0].id)
    }
    if (availableProjects[0]?.workspace && !newWorkspace) {
      setNewWorkspace(availableProjects[0].workspace)
    }
  }, [activeItem, availableAgents, availableProjects, location.pathname, location.search, newAgentId, newWorkspace, sessionsMap, sortedSessions])

  const removeActiveFromQueue = useCallback((id: string) => {
    setQueue((prev) => {
      const next = prev.filter((it) => it.id !== id)
      if (next.length === 0) {
        setOpened(false)
      }
      setActiveIndex((idx) => Math.min(idx, Math.max(0, next.length - 1)))
      return next
    })
  }, [])

  const promoteSelectedFiles = async (item: ShareInboxItem): Promise<Attachment[]> => {
    if (!selectedFileIds.length) return []
    const res = await api.promoteShareInboxAttachments(item.id, selectedFileIds)
    return Array.isArray(res.attachments) ? res.attachments : []
  }

  const handleDismiss = async () => {
    if (!activeItem || submitting) return
    seenItemIdsRef.current.add(activeItem.id)
    setSubmitting(true)
    try {
      await api.dismissShareInboxItem(activeItem.id, { status: 'dismissed' })
      removeActiveFromQueue(activeItem.id)
    } catch (err) {
      notifications.show({
        color: 'red',
        title: '忽略失败',
        message: err instanceof Error ? err.message : String(err),
      })
    } finally {
      setSubmitting(false)
    }
  }

  const handleCloseModal = () => {
    const idsToDismiss = queue.map((it) => it.id)
    for (const id of idsToDismiss) {
      seenItemIdsRef.current.add(id)
    }
    setOpened(false)
    setQueue([])
    setActiveIndex(0)
    // Dismiss pending items on server so closing with X / Esc never re-pops on window focus or reload.
    for (const id of idsToDismiss) {
      void api.dismissShareInboxItem(id, { status: 'dismissed' }).catch(() => {})
    }
  }

  const sendToSessionWithOptimistic = async (
    agentId: string,
    sessionId: string,
    text: string,
    promoted: Attachment[],
  ) => {
    const cmdId = randomCommandId()
    const created = await api.createCommand({
      id: cmdId,
      agent_id: agentId,
      session_id: sessionId,
      action: 'send',
      text,
      attachment_ids: promoted.map((a) => a.id),
      target_id: null,
    })
    const nowIso = new Date().toISOString()
    useAstrorderStore.getState().commitOptimisticSend({
      command: {
        ...created,
        id: created?.id || cmdId,
        agent_id: agentId,
        session_id: sessionId,
        action: 'send',
        text,
        attachments: promoted,
        state: created?.state || 'received',
        created_at: created?.created_at || nowIso,
      },
      optimisticMessage: {
        id: `optimistic-${created?.id || cmdId}`,
        agent_id: agentId,
        session_id: sessionId,
        role: 'user',
        kind: 'message',
        text,
        attachments: promoted,
        tool: null,
        created_at: nowIso,
        command_id: created?.id || cmdId,
      },
      clearDraft: false,
      markRunning: true,
    })
  }

  const handleRouteToExistingSession = async (mode: 'fill' | 'send') => {
    if (!activeItem || submitting) return
    const target = selectedSessionKey ? sessionsMap[selectedSessionKey] : sortedSessions[0]
    if (!target) {
      notifications.show({ color: 'orange', message: '请先选择一个目标会话' })
      return
    }
    setSubmitting(true)
    try {
      const promoted = await promoteSelectedFiles(activeItem)
      const finalText = composeSessionText(activeItem, editedBody, instruction)
      if (mode === 'fill') {
        const store = useAstrorderStore.getState()
        const key = scopeKey(target.agent_id, target.id)
        const prevDraft = store.drafts[key] || { text: '', attachments: [], sessionRefs: [] }
        const mergedText = prevDraft.text.trim() ? `${prevDraft.text.trim()}\n\n${finalText}` : finalText
        const draftAdditions: DraftAttachment[] = promoted.map((att) => ({
          key: `share-${att.id}`,
          file: new File([], att.name, { type: att.media_type }),
          attachment: att,
        }))
        store.setDraft(target.agent_id, target.id, {
          ...prevDraft,
          text: mergedText,
          attachments: [...(prevDraft.attachments || []), ...draftAdditions],
        })
        await api.dismissShareInboxItem(activeItem.id, { status: 'routed', routed_target: 'session_draft' })
        removeActiveFromQueue(activeItem.id)
        navigate(buildChatPath(target.id, target.agent_id))
        notifications.show({
          color: 'teal',
          message: `已填入「${target.title || target.id}」输入框`,
        })
      } else {
        await sendToSessionWithOptimistic(target.agent_id, target.id, finalText, promoted)
        await api.dismissShareInboxItem(activeItem.id, { status: 'routed', routed_target: 'session' })
        removeActiveFromQueue(activeItem.id)
        navigate(buildChatPath(target.id, target.agent_id))
        notifications.show({
          color: 'teal',
          message: `已发送到会话「${target.title || target.id}」`,
        })
      }
    } catch (err) {
      notifications.show({
        color: 'red',
        title: '投递到会话失败',
        message: err instanceof Error ? err.message : String(err),
      })
    } finally {
      setSubmitting(false)
    }
  }

  const handleRouteToNewSession = async () => {
    if (!activeItem || submitting) return
    const agentId = newAgentId || availableAgents[0]?.id
    if (!agentId) {
      notifications.show({ color: 'orange', message: '暂无可用 Agent，请先在设置中配置 Agent' })
      return
    }
    setSubmitting(true)
    try {
      const workspace = newWorkspace.trim() || availableProjects[0]?.workspace || null
      const matchedProject = availableProjects.find((p) => p.workspace === workspace)
      const created = await api.createSession({
        agent_id: agentId,
        workspace,
        title: newSessionTitle.trim() || suggestTitle(activeItem, editedBody),
        project_id: matchedProject?.project_id ?? matchedProject?.id ?? null,
        project_name: matchedProject?.project_name ?? null,
      })
      useAstrorderStore.getState().upsertSession(created)

      const promoted = await promoteSelectedFiles(activeItem)
      const finalText = composeSessionText(activeItem, editedBody, instruction)
      await sendToSessionWithOptimistic(created.agent_id, created.id, finalText, promoted)
      await api.dismissShareInboxItem(activeItem.id, { status: 'routed', routed_target: 'new_session' })
      removeActiveFromQueue(activeItem.id)
      navigate(buildChatPath(created.id, created.agent_id))
      notifications.show({
        color: 'teal',
        message: `已新建会话「${created.title || created.id}」并发送`,
      })
    } catch (err) {
      notifications.show({
        color: 'red',
        title: '新建会话失败',
        message: err instanceof Error ? err.message : String(err),
      })
    } finally {
      setSubmitting(false)
    }
  }

  const handleRouteToNoosphereSession = async (mode: 'fill' | 'send') => {
    if (!activeItem || submitting) return
    if (!resolvedNoosphereSession) {
      notifications.show({
        color: 'orange',
        message: '该领域尚未绑定识海会话，可先在识海页面创建/绑定，或切换到「直接归档为记录」',
      })
      return
    }
    setSubmitting(true)
    try {
      const promoted = await promoteSelectedFiles(activeItem)
      const defaultPrompt =
        noosphereInstruction.trim() ||
        '请处理这份外部转发内容（如有附件请一并读取），按需总结要点、沉淀到识海或提取待办。'
      const finalText = composeSessionText(activeItem, editedBody, defaultPrompt)
      const { agentId, sessionId, title } = resolvedNoosphereSession

      if (mode === 'fill') {
        const store = useAstrorderStore.getState()
        const key = scopeKey(agentId, sessionId)
        const prevDraft = store.drafts[key] || { text: '', attachments: [], sessionRefs: [] }
        const mergedText = prevDraft.text.trim() ? `${prevDraft.text.trim()}\n\n${finalText}` : finalText
        const draftAdditions: DraftAttachment[] = promoted.map((att) => ({
          key: `share-${att.id}`,
          file: new File([], att.name, { type: att.media_type }),
          attachment: att,
        }))
        store.setDraft(agentId, sessionId, {
          ...prevDraft,
          text: mergedText,
          attachments: [...(prevDraft.attachments || []), ...draftAdditions],
        })
        await api.dismissShareInboxItem(activeItem.id, { status: 'routed', routed_target: 'noosphere_session_draft' })
        removeActiveFromQueue(activeItem.id)
        navigate(buildChatPath(sessionId, agentId))
        notifications.show({
          color: 'violet',
          message: `已填入识海会话「${title}」输入框`,
        })
      } else {
        await sendToSessionWithOptimistic(agentId, sessionId, finalText, promoted)
        await api.dismissShareInboxItem(activeItem.id, { status: 'routed', routed_target: 'noosphere_session' })
        removeActiveFromQueue(activeItem.id)
        navigate(buildChatPath(sessionId, agentId))
        notifications.show({
          color: 'violet',
          message: `已发送给识海会话「${title}」处理`,
        })
      }
    } catch (err) {
      notifications.show({
        color: 'red',
        title: '发送给识海会话失败',
        message: err instanceof Error ? err.message : String(err),
      })
    } finally {
      setSubmitting(false)
    }
  }

  const handleRouteToNoosphere = async () => {
    if (!activeItem || submitting) return
    setSubmitting(true)
    try {
      const promoted = await promoteSelectedFiles(activeItem)
      const tags = noosphereTags
        .split(/[,，、\s]+/)
        .map((t) => t.trim())
        .filter(Boolean)
      const title = noosphereTitle.trim() || suggestTitle(activeItem, editedBody)
      const attachmentNotes =
        promoted.length > 0
          ? `\n\n附带文件：\n${promoted.map((a) => `- ${a.name} (${a.url})`).join('\n')}`
          : ''
      const content = `${editedBody.trim() || title}${attachmentNotes}`

      if (noosphereMode === 'knowledge') {
        const l0 = content.replace(/\s+/g, ' ').slice(0, 180)
        await api.upsertNoosphereKnowledge({
          realm_id: noosphereRealmId || undefined,
          kind: 'reference',
          title,
          l0_summary: l0,
          body: content,
          tags,
          source_ref: activeItem.url || `share:${activeItem.source_app || 'system'}`,
        })
      } else {
        await api.captureNoosphereMemory({
          realm_id: noosphereRealmId || undefined,
          kind: 'note',
          title,
          content,
          tags,
        })
      }
      await api.dismissShareInboxItem(activeItem.id, { status: 'routed', routed_target: 'noosphere' })
      void queryClient.invalidateQueries({ queryKey: ['noosphere'] })
      removeActiveFromQueue(activeItem.id)
      notifications.show({
        color: 'violet',
        message: noosphereMode === 'knowledge' ? `已存入识海知识库「${title}」` : `已沉淀到识海记忆流「${title}」`,
      })
    } catch (err) {
      notifications.show({
        color: 'red',
        title: '存入识海失败',
        message: err instanceof Error ? err.message : String(err),
      })
    } finally {
      setSubmitting(false)
    }
  }

  const handleRouteToTodo = async () => {
    if (!activeItem || submitting) return
    const text = todoText.trim()
    if (!text) {
      notifications.show({ color: 'orange', message: '请填写待办标题' })
      return
    }
    setSubmitting(true)
    try {
      const noteParts: string[] = []
      if (activeItem.source_app) noteParts.push(`来源：${activeItem.source_app}`)
      if (todoNote.trim()) noteParts.push(todoNote.trim())
      await api.createTodo({
        text,
        priority: todoPriority,
        due_date: todoDueDate.trim() || undefined,
        note: noteParts.join('\n') || undefined,
      })
      await api.dismissShareInboxItem(activeItem.id, { status: 'routed', routed_target: 'todo' })
      void queryClient.invalidateQueries({ queryKey: ['office-todos'] })
      void queryClient.invalidateQueries({ queryKey: ['astrorder', 'todos'] })
      removeActiveFromQueue(activeItem.id)
      notifications.show({
        color: 'teal',
        message: `已创建待办「${text}」`,
      })
    } catch (err) {
      notifications.show({
        color: 'red',
        title: '创建待办失败',
        message: err instanceof Error ? err.message : String(err),
      })
    } finally {
      setSubmitting(false)
    }
  }

  if (!activeItem) return null

  const toggleFile = (fileId: string) => {
    setSelectedFileIds((prev) => (prev.includes(fileId) ? prev.filter((id) => id !== fileId) : [...prev, fileId]))
  }

  return (
    <Modal
      opened={opened}
      onClose={handleCloseModal}
      size="lg"
      centered
      radius="lg"
      styles={{ content: { maxHeight: '92dvh', maxWidth: 'calc(100vw - 20px)' } }}
      title={
        <Group gap="xs" wrap="wrap">
          <IconShare size={18} />
          <Text fw={700} size="sm">
            外部转发快捷投递
          </Text>
          <Badge size="sm" variant="light" color="teal">
            来自 {activeItem.source_app || '系统共享'}
          </Badge>
          {activeItem.extracted_text && (
            <Badge size="xs" variant="light" color="violet" leftSection={<IconSparkles size={11} />}>
              已自动解包聊天记录
            </Badge>
          )}
          {queue.length > 1 && (
            <Group gap={4} ml="xs">
              <ActionIcon
                size="xs"
                variant="subtle"
                disabled={activeIndex <= 0}
                onClick={() => setActiveIndex((i) => Math.max(0, i - 1))}
                aria-label="上一条转发"
              >
                <IconChevronLeft size={14} />
              </ActionIcon>
              <Text size="xs" c="dimmed">
                {activeIndex + 1} / {queue.length}
              </Text>
              <ActionIcon
                size="xs"
                variant="subtle"
                disabled={activeIndex >= queue.length - 1}
                onClick={() => setActiveIndex((i) => Math.min(queue.length - 1, i + 1))}
                aria-label="下一条转发"
              >
                <IconChevronRight size={14} />
              </ActionIcon>
            </Group>
          )}
        </Group>
      }
    >
      <Stack gap="sm">
        {/* Shared Content Preview */}
        <Box>
          {activeItem.url && (
            <Group gap={6} mb={6}>
              <IconLink size={14} />
              <Text size="xs" c="blue" truncate style={{ maxWidth: '100%' }}>
                {activeItem.url}
              </Text>
            </Group>
          )}
          <Textarea
            label="转发内容（发送前可微调）"
            minRows={3}
            maxRows={7}
            autosize
            value={editedBody}
            onChange={(e) => setEditedBody(e.currentTarget.value)}
            placeholder="仅包含文件/图片时可留空，或在下方补充说明"
          />
          {activeItem.files && activeItem.files.length > 0 && (
            <Box mt="xs">
              <Text size="xs" fw={600} c="dimmed" mb={6}>
                附带文件（已选 {selectedFileIds.length} / {activeItem.files.length}）
              </Text>
              <Group gap="xs" wrap="wrap">
                {activeItem.files.map((file) => {
                  const checked = selectedFileIds.includes(file.id)
                  return (
                    <Box
                      key={file.id}
                      p={6}
                      style={{
                        border: '1px solid var(--mantine-color-default-border)',
                        borderRadius: 8,
                        display: 'flex',
                        alignItems: 'center',
                        gap: 8,
                        maxWidth: 240,
                        cursor: 'pointer',
                        opacity: checked ? 1 : 0.55,
                      }}
                      onClick={() => toggleFile(file.id)}
                    >
                      <Checkbox
                        size="xs"
                        checked={checked}
                        onChange={() => {}}
                        aria-label={`选择文件 ${file.name}`}
                      />
                      {file.is_image ? (
                        <Image
                          src={file.url}
                          alt={file.name}
                          w={36}
                          h={36}
                          radius="sm"
                          fit="cover"
                        />
                      ) : (
                        <IconFile size={18} />
                      )}
                      <Box style={{ minWidth: 0 }}>
                        <Text size="xs" fw={500} truncate>
                          {file.name}
                        </Text>
                        <Group gap={4}>
                          <Text size="10px" c="dimmed">
                            {formatFileSize(file.size)}
                          </Text>
                          {file.is_image && <IconPhoto size={10} />}
                          {file.from_archive && (
                            <Badge size="xs" variant="dot" color="violet">
                              包内
                            </Badge>
                          )}
                        </Group>
                      </Box>
                    </Box>
                  )
                })}
              </Group>
            </Box>
          )}
        </Box>

        <Divider />

        {/* Destination Selector */}
        <SegmentedControl
          fullWidth
          value={destination}
          onChange={(v) => setDestination(v as RouteDestination)}
          data={[
            {
              value: 'session',
              label: (
                <Group gap={5} justify="center" wrap="nowrap">
                  <IconMessageForward size={14} />
                  <span>指定会话</span>
                </Group>
              ),
            },
            {
              value: 'new_session',
              label: (
                <Group gap={5} justify="center" wrap="nowrap">
                  <IconMessagePlus size={14} />
                  <span>新建会话</span>
                </Group>
              ),
            },
            {
              value: 'noosphere',
              label: (
                <Group gap={5} justify="center" wrap="nowrap">
                  <IconBrain size={14} />
                  <span>识海</span>
                </Group>
              ),
            },
            {
              value: 'todo',
              label: (
                <Group gap={5} justify="center" wrap="nowrap">
                  <IconChecklist size={14} />
                  <span>待办</span>
                </Group>
              ),
            },
          ]}
        />

        {/* Destination 1: Existing Session */}
        {destination === 'session' && (
          <Stack gap="xs">
            <TextInput
              leftSection={<IconSearch size={14} />}
              placeholder="搜索最近活跃会话（标题 / 项目 / Agent）..."
              value={sessionQuery}
              onChange={(e) => setSessionQuery(e.currentTarget.value)}
            />
            <ScrollArea.Autosize mah={180} type="auto">
              <Stack gap={4}>
                {filteredSessions.length === 0 ? (
                  <Text size="xs" c="dimmed" ta="center" py="md">
                    未找到匹配的活跃会话
                  </Text>
                ) : (
                  filteredSessions.map((s) => {
                    const key = scopeKey(s.agent_id, s.id)
                    const active = key === selectedSessionKey
                    const agentName = agentsMap[s.agent_id]?.name || s.agent_id
                    return (
                      <Box
                        key={key}
                        px="sm"
                        py={7}
                        onClick={() => setSelectedSessionKey(key)}
                        style={{
                          borderRadius: 8,
                          cursor: 'pointer',
                          border: active
                            ? '1px solid var(--mantine-color-violet-5)'
                            : '1px solid var(--mantine-color-default-border)',
                          background: active ? 'var(--mantine-color-violet-light)' : 'transparent',
                        }}
                      >
                        <Group justify="space-between" gap="xs" wrap="nowrap">
                          <Text size="xs" fw={600} truncate>
                            {s.title || s.id}
                          </Text>
                          <Group gap={4} wrap="nowrap" style={{ flexShrink: 0 }}>
                            {s.project_name && (
                              <Badge size="xs" variant="light" color="gray">
                                {s.project_name}
                              </Badge>
                            )}
                            <Badge size="xs" variant="outline" color="violet">
                              {agentName}
                            </Badge>
                          </Group>
                        </Group>
                      </Box>
                    )
                  })
                )}
              </Stack>
            </ScrollArea.Autosize>
            <TextInput
              label="补充指令（可选）"
              placeholder="例如：帮我提炼这段微信消息里的关键诉求，并草拟一版回复"
              value={instruction}
              onChange={(e) => setInstruction(e.currentTarget.value)}
            />
            <Group justify="space-between" mt="xs">
              <Button variant="subtle" color="gray" onClick={() => void handleDismiss()} disabled={submitting}>
                忽略
              </Button>
              <Group gap="xs">
                <Button
                  variant="light"
                  color="violet"
                  onClick={() => void handleRouteToExistingSession('fill')}
                  loading={submitting}
                >
                  填入输入框
                </Button>
                <Button
                  color="violet"
                  leftSection={<IconSend size={14} />}
                  onClick={() => void handleRouteToExistingSession('send')}
                  loading={submitting}
                >
                  立即发送
                </Button>
              </Group>
            </Group>
          </Stack>
        )}

        {/* Destination 2: New Session */}
        {destination === 'new_session' && (
          <Stack gap="xs">
            <Group grow>
              <Select
                label="目标 Agent"
                value={newAgentId}
                onChange={(v) => setNewAgentId(v || '')}
                data={availableAgents.map((a) => ({
                  value: a.id,
                  label: `${a.name || a.id} (${a.kind})`,
                }))}
              />
              <Select
                label="项目 / 工作目录"
                searchable
                clearable
                value={newWorkspace || null}
                onChange={(v) => setNewWorkspace(v || '')}
                placeholder="默认工作区"
                data={availableProjects.map((p) => ({
                  value: p.workspace || '',
                  label: p.project_name || p.workspace || p.id,
                }))}
              />
            </Group>
            <TextInput
              label="会话标题"
              value={newSessionTitle}
              onChange={(e) => setNewSessionTitle(e.currentTarget.value)}
              placeholder="自动按转发内容命名"
            />
            <TextInput
              label="首条指令（可选）"
              placeholder="例如：分析这条微信转发并给出处理建议"
              value={instruction}
              onChange={(e) => setInstruction(e.currentTarget.value)}
            />
            <Group justify="space-between" mt="xs">
              <Button variant="subtle" color="gray" onClick={() => void handleDismiss()} disabled={submitting}>
                忽略
              </Button>
              <Button
                color="violet"
                leftSection={<IconMessagePlus size={14} />}
                onClick={() => void handleRouteToNewSession()}
                loading={submitting}
              >
                新建会话并发送
              </Button>
            </Group>
          </Stack>
        )}

        {/* Destination 3: Noosphere */}
        {destination === 'noosphere' && (
          <Stack gap="xs">
            <Group justify="space-between" align="center" wrap="wrap" gap="xs">
              <SegmentedControl
                size="xs"
                value={noosphereAction}
                onChange={(v) => setNoosphereAction((v as 'session' | 'archive') || 'session')}
                data={[
                  { value: 'session', label: '发给识海会话处理' },
                  { value: 'archive', label: '直接归档为记录' },
                ]}
              />
              <Select
                size="xs"
                w={180}
                clearable={false}
                placeholder="选择识海领域"
                value={noosphereRealmId || null}
                onChange={(v) => setNoosphereRealmId(v || '')}
                data={realms.map((r) => ({ value: r.id, label: `领域：${r.name}` }))}
              />
            </Group>

            {noosphereAction === 'session' ? (
              <>
                <Box
                  px="sm"
                  py="xs"
                  style={{
                    borderRadius: 8,
                    border: '1px solid var(--mantine-color-violet-4)',
                    background: 'var(--mantine-color-violet-light)',
                  }}
                >
                  {resolvedNoosphereSession ? (
                    <Group justify="space-between" gap="xs" wrap="nowrap">
                      <Group gap={6} wrap="nowrap" style={{ minWidth: 0 }}>
                        <IconBrain size={15} />
                        <Text size="xs" fw={600} truncate>
                          {resolvedNoosphereSession.title}
                        </Text>
                        {resolvedNoosphereSession.isFallbackSteward && (
                          <Badge size="xs" variant="light" color="gray">
                            默认总控
                          </Badge>
                        )}
                      </Group>
                      <Badge size="xs" variant="outline" color="violet" style={{ flexShrink: 0 }}>
                        {resolvedNoosphereSession.agentName}
                      </Badge>
                    </Group>
                  ) : (
                    <Text size="xs" c="dimmed">
                      当前领域尚未绑定识海会话；可切到「指定会话」手动选择，或切到「直接归档为记录」。
                    </Text>
                  )}
                </Box>
                <TextInput
                  label="给识海会话的处理指令（留空则自动让识海归纳处理）"
                  placeholder="例如：帮我整理表格里的地址信息并沉淀到工作领域，顺便看看有没有需要跟进的待办"
                  value={noosphereInstruction}
                  onChange={(e) => setNoosphereInstruction(e.currentTarget.value)}
                />
                <Group justify="space-between" mt="xs">
                  <Button variant="subtle" color="gray" onClick={() => void handleDismiss()} disabled={submitting}>
                    忽略
                  </Button>
                  <Group gap="xs">
                    <Button
                      variant="light"
                      color="violet"
                      onClick={() => void handleRouteToNoosphereSession('fill')}
                      disabled={!resolvedNoosphereSession}
                      loading={submitting}
                    >
                      填入输入框
                    </Button>
                    <Button
                      color="violet"
                      leftSection={<IconSend size={14} />}
                      onClick={() => void handleRouteToNoosphereSession('send')}
                      disabled={!resolvedNoosphereSession}
                      loading={submitting}
                    >
                      发给识海会话
                    </Button>
                  </Group>
                </Group>
              </>
            ) : (
              <>
                <Select
                  label="存入层级"
                  value={noosphereMode}
                  onChange={(v) => setNoosphereMode((v as 'memory' | 'knowledge') || 'memory')}
                  data={[
                    { value: 'memory', label: 'L1 记忆流 / 纪事（日常片段、对话要点）' },
                    { value: 'knowledge', label: 'L2 知识库（长期参考、文章/资料）' },
                  ]}
                />
                <Group grow>
                  <TextInput
                    label="标题"
                    value={noosphereTitle}
                    onChange={(e) => setNoosphereTitle(e.currentTarget.value)}
                  />
                  <TextInput
                    label="标签（逗号分隔）"
                    value={noosphereTags}
                    onChange={(e) => setNoosphereTags(e.currentTarget.value)}
                    placeholder="微信转发, 项目线索"
                  />
                </Group>
                <Group justify="space-between" mt="xs">
                  <Button variant="subtle" color="gray" onClick={() => void handleDismiss()} disabled={submitting}>
                    忽略
                  </Button>
                  <Button
                    color="violet"
                    leftSection={<IconBrain size={14} />}
                    onClick={() => void handleRouteToNoosphere()}
                    loading={submitting}
                  >
                    存入识海
                  </Button>
                </Group>
              </>
            )}
          </Stack>
        )}

        {/* Destination 4: Todo */}
        {destination === 'todo' && (
          <Stack gap="xs">
            <TextInput
              label="待办事项"
              required
              value={todoText}
              onChange={(e) => setTodoText(e.currentTarget.value)}
              placeholder="要跟进的事项标题"
            />
            <Group grow>
              <Select
                label="优先级"
                value={todoPriority}
                onChange={(v) => setTodoPriority((v as 'high' | 'medium' | 'low') || 'medium')}
                data={[
                  { value: 'high', label: '高优先级' },
                  { value: 'medium', label: '中优先级' },
                  { value: 'low', label: '低优先级' },
                ]}
              />
              <TextInput
                label="截止日期（可选）"
                placeholder="例如：2026-12-20"
                value={todoDueDate}
                onChange={(e) => setTodoDueDate(e.currentTarget.value)}
              />
            </Group>
            <Textarea
              label="备注"
              minRows={2}
              maxRows={4}
              autosize
              value={todoNote}
              onChange={(e) => setTodoNote(e.currentTarget.value)}
            />
            <Group justify="space-between" mt="xs">
              <Button variant="subtle" color="gray" onClick={() => void handleDismiss()} disabled={submitting}>
                忽略
              </Button>
              <Button
                color="teal"
                leftSection={<IconChecklist size={14} />}
                onClick={() => void handleRouteToTodo()}
                loading={submitting}
              >
                加入待办
              </Button>
            </Group>
          </Stack>
        )}
      </Stack>
    </Modal>
  )
}
