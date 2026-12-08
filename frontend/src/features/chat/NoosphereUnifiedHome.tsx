import { memo, useCallback, useEffect, useMemo, useRef, useState, type ChangeEvent, type ClipboardEvent, type FormEvent, type KeyboardEvent } from 'react'
import { Menu, Modal, Tooltip } from '@mantine/core'
import { notifications } from '@mantine/notifications'
import { useQuery, useQueryClient } from '@tanstack/react-query'
import {
  IconArrowUp,
  IconArrowUpRight,
  IconCheck,
  IconChevronDown,
  IconDots,
  IconLayoutDashboard,
  IconPaperclip,
  IconPlus,
  IconSparkles,
  IconX,
} from '@tabler/icons-react'
import { useNavigate } from 'react-router-dom'
import { useShallow } from 'zustand/react/shallow'
import { ApiError, api, type ConciergeLiveState } from '../../api/client'
import { AgentBrandIcon, agentKindLabel } from '../../components/AgentBrandIcon'
import { connectionName } from '../../components/AgentSessionFilter'
import { ImageLightbox } from '../../components/ImageLightbox'
import { MarkdownContent } from '../../components/MarkdownContent'
import { MessageBody } from '../../components/MessageBody'
import {
  buildProjectGroups,
  displaySessionTitle,
  isHiddenRailSession,
  sessionActivityStatus,
} from '../../components/sessionRailModel'
import { hasMessageContent, isMessageActivity, normalizeMessagePresentation } from '../../domain/messagePresentation'
import { newCommandId, scopeKey } from '../../domain/semantics'
import type { Agent, Approval, Command, Message, OutboxEntry, Project, Session, Task } from '../../domain/types'
import { useSessionResources } from '../../hooks/useAstrorderData'
import { notifySessionSubmitted } from '../../hooks/useSessionOrder'
import {
  selectApprovals,
  selectCommands,
  selectMessages,
  selectOutbox,
  selectProjects,
  selectTasks,
  useAstrorderStore,
} from '../../state/store'
import { usePluginSettingsStore } from '../plugins/pluginSettingsStore'
import { useIsOfficeExperience } from '../office/appProfile'
import { openSidecarTabInPopout, resolvePopoutWindowTitle } from '../sidecar/popoutWindow'
import { useViewerRegistryVersion } from '../sidecar/registry'
import { SidecarArtifactPane, saveSidecarFileContent } from '../sidecar/SidecarHost'
import { useSidecarStore, type SidecarTab } from '../sidecar/sidecarStore'
import { ChatComposer } from './ChatComposer'
import { submitBrowserCommand } from './commandActions'
import { clipboardFiles } from './composerMedia'
import { SessionComposerGate } from './SessionComposerGate'
import { AttachmentList, Transcript } from './Transcript'
import './noosphereUnifiedHome.css'

const NO_COMMANDS: Command[] = []
const NO_OUTBOX: OutboxEntry[] = []
const NO_APPROVALS: Approval[] = []
const NO_TASKS: Task[] = []
const INITIAL_VISIBLE_SESSIONS = 3
const LOAD_MORE_SESSION_STEP = 3

export const NOOSPHERE_HOME_MODE_KEY = 'astrorder:noosphere-home-mode'
export const NOOSPHERE_HOME_BOUND_CACHE_KEY = 'astrorder:noosphere-home-bound'

export interface NoosphereUnifiedHomeProps {
  sessions: Session[]
  agents: Record<string, Agent>
  concierge: ConciergeLiveState
  mobile?: boolean
  onSwitchToClassic?: () => void
  onOpenVoice?: () => void
  onOpenSession?: (session: Session) => void
  onNavigatePath?: (path: string) => void
}

function errorText(error: unknown): string {
  if (error instanceof ApiError) return error.detail
  if (error instanceof Error) return error.message
  return '操作失败，请重试'
}

export function normalizeWorkspacePath(raw?: string | null): string {
  if (!raw) return ''
  let normalized = raw.trim().replace(/\\/g, '/')
  if (normalized.length > 1) normalized = normalized.replace(/\/+$/, '')
  if (/^[A-Z]:\//.test(normalized)) {
    normalized = normalized[0].toLowerCase() + normalized.slice(1)
  }
  return normalized
}

export function extractBoundProjectId(boundProjectKey?: string | null): string | null {
  if (!boundProjectKey) return null
  const sep = boundProjectKey.indexOf('\u0000')
  if (sep < 0) return null
  const pid = boundProjectKey.slice(sep + 1).trim()
  if (!pid || pid === '__no_project__') return null
  return pid
}

function normalizeConn(conn?: string | null): string {
  const value = (conn || '').trim()
  return value === '' || value === 'local' ? 'local' : value
}

function sessionTimeMs(session: Session): number {
  const updated = Date.parse(session.updated_at || '')
  if (Number.isFinite(updated) && updated > 0) return updated
  return 0
}

export function formatDividerTime(iso?: string | null): string {
  if (!iso) return ''
  const ts = Date.parse(iso)
  if (!Number.isFinite(ts) || ts <= 0) return ''
  const date = new Date(ts)
  const now = new Date()
  const hh = String(date.getHours()).padStart(2, '0')
  const mm = String(date.getMinutes()).padStart(2, '0')
  const sameDay =
    date.getFullYear() === now.getFullYear() &&
    date.getMonth() === now.getMonth() &&
    date.getDate() === now.getDate()
  if (sameDay) return `${hh}:${mm}`
  const month = String(date.getMonth() + 1).padStart(2, '0')
  const day = String(date.getDate()).padStart(2, '0')
  if (date.getFullYear() === now.getFullYear()) return `${month}-${day} ${hh}:${mm}`
  return `${date.getFullYear()}-${month}-${day} ${hh}:${mm}`
}

export function resolveNoosphereProjectSessions(
  sessions: Session[],
  agents: Record<string, Agent>,
  projects: Project[],
  concierge: ConciergeLiveState,
  localTailKey: string | null = null,
): Session[] {
  const settings = concierge.settings || ({} as ConciergeLiveState['settings'])
  const stewardKey = (concierge.steward_session_key || settings.steward_session_key || '').trim()
  const boundProjectKey = (settings.bound_project_key || '').trim()
  const boundProjectId = extractBoundProjectId(boundProjectKey)
  const normBoundWs = normalizeWorkspacePath(settings.bound_workspace)
  const boundConn = (settings.bound_connection_id || '').trim()
  const boundName = (settings.bound_project_name || '').trim().toLowerCase()

  const matched = new Map<string, Session>()
  const add = (session: Session) => {
    const key = scopeKey(session.agent_id, session.id)
    if (!matched.has(key)) matched.set(key, session)
  }

  // 1. Reuse the exact project grouping semantics from the left session rail
  const groups = buildProjectGroups(sessions, agents, projects)
  for (const group of groups) {
    const groupWs = normalizeWorkspacePath(group.workspace)
    const groupName = (group.label || '').trim().toLowerCase()
    const keyMatch = Boolean(boundProjectKey && group.key === boundProjectKey)
    const wsMatch = Boolean(normBoundWs && groupWs && groupWs === normBoundWs)
    const nameMatch = Boolean(!normBoundWs && boundName && groupName === boundName)
    if (keyMatch || wsMatch || nameMatch) {
      for (const s of group.sessions) add(s)
    }
  }

  // 2. Direct match fallback (covers newly created sessions or pre-hydration catalog)
  for (const session of sessions) {
    const key = scopeKey(session.agent_id, session.id)
    const isPinnedSteward = Boolean((stewardKey && key === stewardKey) || (localTailKey && key === localTailKey))
    if (!isPinnedSteward && isHiddenRailSession(session)) continue

    if (isPinnedSteward) {
      add(session)
      continue
    }

    const sessWs = normalizeWorkspacePath(session.worktree_root_workspace || session.workspace)
    const sessConn = normalizeConn(session.connection_id || agents[session.agent_id]?.connection_id)
    const connCompatible = !boundConn || sessConn === normalizeConn(boundConn)

    if (normBoundWs && sessWs && sessWs === normBoundWs && connCompatible) {
      add(session)
      continue
    }
    if (boundProjectId && session.project_id === boundProjectId && connCompatible) {
      add(session)
      continue
    }
    if (!normBoundWs && !boundProjectId && boundName && (session.project_name || '').trim().toLowerCase() === boundName) {
      add(session)
    }
  }

  // Sort chronologically oldest -> newest so the most recent active session sits at the bottom
  return [...matched.values()].sort((a, b) => {
    const ka = scopeKey(a.agent_id, a.id)
    const kb = scopeKey(b.agent_id, b.id)
    const ta = sessionTimeMs(a)
    const tb = sessionTimeMs(b)
    // Keep a session just created in this view pinned at the tail unless another session is strictly newer
    if (localTailKey && ka === localTailKey && kb !== localTailKey && tb <= ta) return 1
    if (localTailKey && kb === localTailKey && ka !== localTailKey && ta <= tb) return -1
    if (ta !== tb) return ta - tb
    if (stewardKey && ka === stewardKey && kb !== stewardKey) return 1
    if (stewardKey && kb === stewardKey && ka !== stewardKey) return -1
    return a.id.localeCompare(b.id)
  })
}

function compactAgentLabel(agent: Agent | undefined, allReady: Agent[]): string {
  if (!agent) return '选择引擎'
  const kind = agentKindLabel(agent.kind)
  const sameKindCount = allReady.filter((a) => a.kind === agent.kind).length
  if (sameKindCount <= 1) return kind
  const env = connectionName(agent)
  return env ? `${kind} · ${env}` : kind
}

function VoiceOrbIcon({ size = 16 }: { size?: number }) {
  return (
    <svg width={size} height={size} viewBox="0 0 20 20" fill="none" aria-hidden="true">
      <circle cx="10" cy="10" r="8" stroke="currentColor" strokeWidth="1.4" strokeOpacity="0.45" />
      <circle cx="10" cy="10" r="5" stroke="currentColor" strokeWidth="1.5" strokeOpacity="0.82" />
      <circle cx="10" cy="10" r="2.2" fill="currentColor" />
    </svg>
  )
}

type HistoryBlock =
  | { kind: 'message'; message: Message }
  | { kind: 'activity'; id: string; items: Message[] }

function groupHistoricalMessages(raw: Message[]): HistoryBlock[] {
  const blocks: HistoryBlock[] = []
  let activityBuf: Message[] = []

  const flushActivity = () => {
    if (activityBuf.length === 0) return
    blocks.push({
      kind: 'activity',
      id: `act:${activityBuf[0].id}`,
      items: activityBuf,
    })
    activityBuf = []
  }

  for (const item of raw) {
    const msg = normalizeMessagePresentation(item)
    if (!hasMessageContent(msg)) continue
    if (isMessageActivity(msg)) {
      activityBuf.push(msg)
      continue
    }
    flushActivity()
    blocks.push({ kind: 'message', message: msg })
  }
  flushActivity()
  return blocks
}

const SessionHairlineDivider = memo(function SessionHairlineDivider({
  session,
  agent,
  onOpenSession,
}: {
  session: Session
  agent?: Agent
  onOpenSession?: (session: Session) => void
}) {
  const stamp = formatDividerTime(session.updated_at)
  const titleHint = `${displaySessionTitle(session)} · ${agentKindLabel(agent?.kind)}`
  return (
    <div
      className="nuh-session-divider"
      data-testid={`nuh-divider-${session.id}`}
      title={titleHint}
    >
      <span className="nuh-divider-chip">
        <AgentBrandIcon kind={agent?.kind} size={13} />
        {stamp ? <time dateTime={session.updated_at}>{stamp}</time> : <span>{agentKindLabel(agent?.kind)}</span>}
        {onOpenSession && (
          <button
            type="button"
            className="nuh-divider-open-btn"
            aria-label={`单独打开：${displaySessionTitle(session)}`}
            title="单独打开"
            onClick={() => onOpenSession(session)}
          >
            <IconArrowUpRight size={13} />
          </button>
        )}
      </span>
    </div>
  )
})

const HistoricalSessionSegment = memo(function HistoricalSessionSegment({
  session,
  agent,
  onOpenSession,
  onImageClick,
  onGalleryClick,
}: {
  session: Session
  agent?: Agent
  onOpenSession?: (session: Session) => void
  onImageClick: (url: string) => void
  onGalleryClick: (url: string, allImages: string[]) => void
}) {
  const storeMessages = useAstrorderStore(
    useShallow((state) => selectMessages(state, session.agent_id, session.id)),
  )

  const query = useQuery({
    queryKey: ['astrorder', 'noosphere-history', session.agent_id, session.id],
    queryFn: () => api.getMessages(session.id, session.agent_id, undefined, 60),
    staleTime: 60_000,
    refetchOnWindowFocus: false,
    retry: false,
  })

  const mergedMessages = useMemo(() => {
    const fetched = query.data?.items ?? []
    if (fetched.length === 0) return storeMessages
    if (storeMessages.length === 0) return fetched
    const map = new Map<string, Message>()
    for (const m of fetched) map.set(m.id, m)
    for (const m of storeMessages) map.set(m.id, m)
    return [...map.values()].sort((a, b) => (a.created_at || '').localeCompare(b.created_at || ''))
  }, [query.data?.items, storeMessages])

  const blocks = useMemo(() => groupHistoricalMessages(mergedMessages), [mergedMessages])

  const renderMarkdown = useCallback(
    (value: string) => (
      <MarkdownContent value={value} onImageClick={onImageClick} session={session} />
    ),
    [onImageClick, session],
  )

  if (!query.isLoading && blocks.length === 0) {
    return null
  }

  return (
    <section
      className="nuh-hist-segment"
      aria-label={displaySessionTitle(session)}
      data-session-id={session.id}
    >
      <SessionHairlineDivider session={session} agent={agent} onOpenSession={onOpenSession} />
      {query.isLoading && blocks.length === 0 ? (
        <div className="nuh-hist-loading" aria-hidden="true" />
      ) : (
        blocks.map((block) => {
          if (block.kind === 'activity') {
            return (
              <details key={block.id} className="nuh-hist-activity">
                <summary>{block.items.length} 步执行</summary>
                <div className="nuh-hist-activity-list">
                  {block.items.map((item) => {
                    const toolLabel = typeof item.tool?.name === 'string' && item.tool.name.trim()
                      ? item.tool.name.trim()
                      : item.text.trim().slice(0, 120) || '执行步骤'
                    return (
                      <div key={item.id} className="nuh-hist-activity-item">
                        {toolLabel}
                      </div>
                    )
                  })}
                </div>
              </details>
            )
          }
          const msg = block.message
          const isUser = msg.role === 'user'
          const attachmentNames = msg.attachments.map((a) => a.name)
          return (
            <article
              key={`${session.id}:${msg.id}`}
              className={`message-row ${isUser ? 'message-user' : 'message-assistant'}`}
            >
              <div className={`message-bubble ${isUser ? 'message-bubble-user' : 'message-bubble-inline'}`}>
                {msg.text.trim() && (
                  <MessageBody
                    value={msg.text}
                    user={isUser}
                    onImageClick={onImageClick}
                    onGalleryClick={onGalleryClick}
                    attachmentNames={attachmentNames}
                    renderMarkdown={renderMarkdown}
                    sessionId={session.id}
                    connectionId={session.connection_id || undefined}
                  />
                )}
                <AttachmentList
                  attachments={msg.attachments}
                  onImageClick={onImageClick}
                  onGalleryClick={onGalleryClick}
                  session={session}
                />
              </div>
            </article>
          )
        })
      )}
    </section>
  )
})

function NoosphereFreshComposer({
  agent,
  submitting,
  autoFocusKey,
  onSubmit,
}: {
  agent?: Agent
  submitting: boolean
  autoFocusKey: number
  onSubmit: (text: string, files: File[]) => Promise<void>
}) {
  const [text, setText] = useState('')
  const [files, setFiles] = useState<File[]>([])
  const textareaRef = useRef<HTMLTextAreaElement>(null)
  const fileInputRef = useRef<HTMLInputElement>(null)

  useEffect(() => {
    if (autoFocusKey > 0) {
      textareaRef.current?.focus()
    }
  }, [autoFocusKey])

  useEffect(() => {
    const el = textareaRef.current
    if (!el) return
    el.style.height = 'auto'
    el.style.height = `${Math.min(200, Math.max(40, el.scrollHeight))}px`
  }, [text])

  const canSend = Boolean(agent && !submitting && (text.trim().length > 0 || files.length > 0))

  const triggerSend = useCallback(async () => {
    if (!canSend) return
    const nextText = text.trim()
    const nextFiles = files
    setText('')
    setFiles([])
    try {
      await onSubmit(nextText, nextFiles)
    } catch {
      setText(nextText)
      setFiles(nextFiles)
    }
  }, [canSend, files, onSubmit, text])

  const handleFormSubmit = (event: FormEvent<HTMLFormElement>) => {
    event.preventDefault()
    void triggerSend()
  }

  const handleKeyDown = (event: KeyboardEvent<HTMLTextAreaElement>) => {
    if (event.key === 'Enter' && !event.shiftKey) {
      event.preventDefault()
      if (event.nativeEvent.isComposing || event.keyCode === 229) return
      void triggerSend()
    }
  }

  const handlePaste = (event: ClipboardEvent<HTMLTextAreaElement>) => {
    const pasted = clipboardFiles(event)
    if (pasted.length > 0) {
      event.preventDefault()
      setFiles((prev) => [...prev, ...pasted])
    }
  }

  const handleFileChange = (event: ChangeEvent<HTMLInputElement>) => {
    const picked = event.target.files ? [...event.target.files] : []
    if (picked.length > 0) setFiles((prev) => [...prev, ...picked])
    event.target.value = ''
  }

  return (
    <form className="nuh-fresh-composer" onSubmit={handleFormSubmit} aria-label="向识海发送消息">
      {files.length > 0 && (
        <div className="nuh-fresh-attachments">
          {files.map((file, idx) => (
            <span key={`${file.name}-${idx}`} className="nuh-fresh-attachment-chip">
              <span>{file.name}</span>
              <button
                type="button"
                className="nuh-fresh-attachment-remove"
                aria-label={`移除 ${file.name}`}
                onClick={() => setFiles((prev) => prev.filter((_, i) => i !== idx))}
              >
                <IconX size={12} />
              </button>
            </span>
          ))}
        </div>
      )}
      <textarea
        ref={textareaRef}
        className="nuh-fresh-textarea"
        placeholder="和识海说点什么…"
        rows={1}
        value={text}
        onChange={(e) => setText(e.currentTarget.value)}
        onKeyDown={handleKeyDown}
        onPaste={handlePaste}
        disabled={submitting || !agent}
        aria-label="输入消息"
      />
      <input
        ref={fileInputRef}
        type="file"
        multiple
        hidden
        onChange={handleFileChange}
      />
      <div className="nuh-fresh-footer">
        <div className="nuh-fresh-left">
          <button
            type="button"
            className="nuh-icon-btn"
            aria-label="添加附件"
            title="附件"
            disabled={submitting || !agent}
            onClick={() => fileInputRef.current?.click()}
          >
            <IconPaperclip size={16} />
          </button>
          {agent && (
            <span className="nuh-fresh-agent-tag">
              <AgentBrandIcon kind={agent.kind} size={13} />
              <span>{agentKindLabel(agent.kind)}</span>
            </span>
          )}
        </div>
        <button
          type="submit"
          className="nuh-fresh-send"
          aria-label="发送"
          disabled={!canSend}
        >
          <IconArrowUp size={16} stroke={2.2} />
        </button>
      </div>
    </form>
  )
}

export function NoosphereUnifiedHome({
  sessions,
  agents,
  concierge,
  mobile = false,
  onSwitchToClassic,
  onOpenVoice,
  onOpenSession,
  onNavigatePath,
}: NoosphereUnifiedHomeProps) {
  const navigate = useNavigate()
  const queryClient = useQueryClient()
  const projects = useAstrorderStore(useShallow(selectProjects))
  const isAgentEnabled = usePluginSettingsStore((s) => s.isAgentEnabled)

  const [visibleCount, setVisibleCount] = useState(INITIAL_VISIBLE_SESSIONS)
  const [pendingNewSession, setPendingNewSession] = useState(false)
  const [selectedAgentId, setSelectedAgentId] = useState('')
  const [localTailKey, setLocalTailKey] = useState<string | null>(null)
  const [creating, setCreating] = useState(false)
  const [focusTick, setFocusTick] = useState(0)
  const [gallery, setGallery] = useState<{ images: string[]; index: number } | null>(null)
  const [fallbackModal, setFallbackModal] = useState<{
    tab: SidecarTab
    session?: Session
    dirty: boolean
  } | null>(null)

  const viewerRegistryVersion = useViewerRegistryVersion()
  const pendingDividerRef = useRef<HTMLDivElement>(null)

  const openSessionRoute = useCallback(
    (session: Session) => {
      if (onOpenSession) {
        onOpenSession(session)
        return
      }
      navigate(`/chat/${encodeURIComponent(session.id)}?agent_id=${encodeURIComponent(session.agent_id)}`)
    },
    [navigate, onOpenSession],
  )

  const navigateRoute = useCallback(
    (path: string) => {
      if (onNavigatePath) {
        onNavigatePath(path)
        return
      }
      navigate(path)
    },
    [navigate, onNavigatePath],
  )

  const openGallery = useCallback((images: string[], index: number) => {
    const desktop = (
      window as unknown as {
        astrorderDesktop?: { openPreview?: (payload: { images: string[]; index: number }) => Promise<void> }
      }
    ).astrorderDesktop
    if (desktop?.openPreview) {
      const abs = images.map((src) => {
        try {
          return new URL(src, window.location.origin).href
        } catch {
          return src
        }
      })
      void desktop.openPreview({ images: abs, index }).catch(() => {
        setGallery({ images, index })
      })
      return
    }
    setGallery({ images, index })
  }, [])

  const handleImageClick = useCallback((url: string) => openGallery([url], 0), [openGallery])
  const handleGalleryClick = useCallback(
    (url: string, allImages: string[]) => {
      const idx = allImages.indexOf(url)
      openGallery(allImages, idx >= 0 ? idx : 0)
    },
    [openGallery],
  )

  const orderedSessions = useMemo(
    () => resolveNoosphereProjectSessions(sessions, agents, projects, concierge, localTailKey),
    [agents, concierge, localTailKey, projects, sessions],
  )

  const hiddenSessionCount = Math.max(0, orderedSessions.length - visibleCount)
  const visibleSessions = useMemo(
    () => (hiddenSessionCount > 0 ? orderedSessions.slice(-visibleCount) : orderedSessions),
    [hiddenSessionCount, orderedSessions, visibleCount],
  )

  const activeTailSession = visibleSessions.length > 0 ? visibleSessions[visibleSessions.length - 1] : null
  const historicalSessions = useMemo(
    () => (visibleSessions.length > 1 ? visibleSessions.slice(0, -1) : []),
    [visibleSessions],
  )
  const isOfficeMode = useIsOfficeExperience(fallbackModal?.session ?? activeTailSession)

  const sessionsRef = useRef(sessions)
  sessionsRef.current = sessions
  const activeTailSessionRef = useRef(activeTailSession)
  activeTailSessionRef.current = activeTailSession

  // NoosphereUnifiedHome does not mount an inline SidecarHost: intercept all
  // artifact/file opens triggered from messages here and pop them out into an
  // independent window instead of silently opening inside another session's sidecar.
  useEffect(() => {
    const handler = (tab: SidecarTab) => {
      const targetSession =
        (tab.artifact?.sessionId &&
          sessionsRef.current.find(
            (item) =>
              item.id === tab.artifact?.sessionId &&
              (!tab.artifact?.agentId || item.agent_id === tab.artifact.agentId),
          )) ||
        activeTailSessionRef.current ||
        undefined

      if (mobile) {
        setFallbackModal({ tab, session: targetSession, dirty: false })
        return
      }

      void openSidecarTabInPopout(tab, {
        session: targetSession,
      }).then((result) => {
        if (result === 'fallback') {
          setFallbackModal({ tab, session: targetSession, dirty: false })
        }
      })
    }

    useSidecarStore.getState().setPopoutHandler(handler)
    return () => {
      if (useSidecarStore.getState().popoutHandler === handler) {
        useSidecarStore.getState().setPopoutHandler(null)
      }
    }
  }, [mobile])

  const handleFallbackSelectViewer = useCallback((_tabId: string, viewerId: string) => {
    setFallbackModal((prev) => (prev ? { ...prev, tab: { ...prev.tab, viewerId } } : null))
  }, [])

  const handleFallbackDirtyChange = useCallback((_tabId: string, dirty: boolean) => {
    setFallbackModal((prev) => (prev ? { ...prev, dirty } : null))
  }, [])

  const handleFallbackSaveContent = useCallback(saveSidecarFileContent, [])
  const handleFallbackClose = useCallback(() => setFallbackModal(null), [])

  const readyAgents = useMemo(() => {
    const all = Object.values(agents).filter((a) => a.status === 'ready' && isAgentEnabled(a.kind))
    const boundConn = (concierge.settings?.bound_connection_id || '').trim()
    if (!boundConn) return all
    const sameConn = all.filter((a) => normalizeConn(a.connection_id) === normalizeConn(boundConn))
    return sameConn.length > 0 ? sameConn : all
  }, [agents, concierge.settings?.bound_connection_id, isAgentEnabled])

  const effectiveAgentId = useMemo(() => {
    if (selectedAgentId && agents[selectedAgentId]) return selectedAgentId
    if (activeTailSession && agents[activeTailSession.agent_id]) return activeTailSession.agent_id
    const boundId = concierge.settings?.bound_agent_id
    if (boundId && agents[boundId]) return boundId
    return readyAgents[0]?.id || ''
  }, [activeTailSession, agents, concierge.settings?.bound_agent_id, readyAgents, selectedAgentId])

  const effectiveAgent = effectiveAgentId ? agents[effectiveAgentId] : undefined
  const tailAgent = activeTailSession ? agents[activeTailSession.agent_id] : undefined

  const isAgentSwitched = Boolean(
    activeTailSession && effectiveAgentId && effectiveAgentId !== activeTailSession.agent_id,
  )
  const isFreshContextMode = pendingNewSession || !activeTailSession || isAgentSwitched

  // Live resources for the active tail session
  const resources = useSessionResources(activeTailSession, true)
  const tailMessages = resources.visibleMessages
  const tailCommands = useAstrorderStore(
    useShallow((state) =>
      activeTailSession ? selectCommands(state, activeTailSession.agent_id, activeTailSession.id) : NO_COMMANDS,
    ),
  )
  const tailOutbox = useAstrorderStore(
    useShallow((state) =>
      activeTailSession ? selectOutbox(state, activeTailSession.agent_id, activeTailSession.id) : NO_OUTBOX,
    ),
  )
  const tailApprovals = useAstrorderStore(
    useShallow((state) =>
      activeTailSession ? selectApprovals(state, activeTailSession.agent_id, activeTailSession.id) : NO_APPROVALS,
    ),
  )
  const tailTasks = useAstrorderStore(
    useShallow((state) =>
      activeTailSession ? selectTasks(state, activeTailSession.agent_id, activeTailSession.id) : NO_TASKS,
    ),
  )

  const tailUsage = useQuery({
    queryKey: ['astrorder', 'session_usage', activeTailSession?.id, activeTailSession?.agent_id],
    queryFn: () =>
      activeTailSession ? api.getSessionUsage(activeTailSession.id, activeTailSession.agent_id) : Promise.reject(),
    enabled: Boolean(activeTailSession && !mobile),
    retry: false,
    staleTime: 0,
    refetchOnWindowFocus: false,
  })

  const tailBusy = Boolean(
    (activeTailSession && sessionActivityStatus(activeTailSession) === 'running') || concierge.steward_busy,
  )

  useEffect(() => {
    if (!isFreshContextMode || !activeTailSession) return
    const frame = window.requestAnimationFrame(() => {
      pendingDividerRef.current?.scrollIntoView({ behavior: 'smooth', block: 'end' })
    })
    return () => window.cancelAnimationFrame(frame)
  }, [activeTailSession, effectiveAgentId, isFreshContextMode])

  const handleToggleNewSession = useCallback(() => {
    setPendingNewSession((prev) => {
      const next = !prev
      if (next) {
        setFocusTick((n) => n + 1)
      } else if (activeTailSession) {
        setSelectedAgentId(activeTailSession.agent_id)
      }
      return next
    })
  }, [activeTailSession])

  const handleSelectAgent = useCallback(
    (nextId: string) => {
      setSelectedAgentId(nextId)
      if (activeTailSession && nextId !== activeTailSession.agent_id) {
        setPendingNewSession(true)
        setFocusTick((n) => n + 1)
      } else if (activeTailSession && nextId === activeTailSession.agent_id) {
        setPendingNewSession(false)
      }
    },
    [activeTailSession],
  )

  const handleOpenVoiceSphere = useCallback(() => {
    if (onOpenVoice) {
      onOpenVoice()
      return
    }
    const desktop = (
      window as unknown as {
        astrorderDesktop?: {
          showNoosphereAvatar?: () => Promise<void>
          toggleNoosphereAvatar?: () => Promise<boolean>
        }
      }
    ).astrorderDesktop
    if (desktop?.showNoosphereAvatar) {
      void desktop.showNoosphereAvatar()
      return
    }
    if (desktop?.toggleNoosphereAvatar) {
      void desktop.toggleNoosphereAvatar()
      return
    }
    navigateRoute(mobile ? '/mobile/noosphere' : '/noosphere')
  }, [mobile, navigateRoute, onOpenVoice])

  const handleApproval = useCallback(
    async (approval: Approval, action: 'approve' | 'cancel') => {
      if (!activeTailSession || !tailAgent?.capabilities.includes('approvals')) return
      const id = newCommandId()
      const command: Command = {
        id,
        session_id: activeTailSession.id,
        agent_id: activeTailSession.agent_id,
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
          agent_id: activeTailSession.agent_id,
          session_id: activeTailSession.id,
          action,
          text: '',
          attachment_ids: [],
          target_id: approval.target_id || approval.id,
        })
        store.mergeCommands([result])
        await queryClient.invalidateQueries({
          queryKey: ['astrorder', 'commands', activeTailSession.agent_id, activeTailSession.id],
        })
      } catch (error) {
        store.markOutboxError(
          activeTailSession.agent_id,
          activeTailSession.id,
          id,
          errorText(error),
          error instanceof ApiError && error.status < 500 ? 'failed' : 'unknown',
        )
      }
    },
    [activeTailSession, queryClient, tailAgent],
  )

  const handleFreshSend = useCallback(
    async (text: string, files: File[]) => {
      if (!effectiveAgentId || creating) return
      setCreating(true)
      try {
        const settings = concierge.settings || ({} as ConciergeLiveState['settings'])
        const boundWorkspace = settings.bound_workspace || activeTailSession?.workspace || null
        const boundProjectId = extractBoundProjectId(settings.bound_project_key)
        const boundProjectName = settings.bound_project_name || activeTailSession?.project_name || '识海'

        const created = await api.createSession({
          agent_id: effectiveAgentId,
          workspace: boundWorkspace,
          project_id: boundProjectId,
          project_name: boundProjectName,
          title: null,
        })

        const createdKey = scopeKey(created.agent_id, created.id)
        const store = useAstrorderStore.getState()
        useAstrorderStore.setState((state) => ({
          sessions: {
            ...state.sessions,
            [createdKey]: created,
          },
        }))

        const commandId = newCommandId()
        const nowIso = new Date().toISOString()
        const localCmd: Command = {
          id: commandId,
          session_id: created.id,
          agent_id: created.agent_id,
          action: 'send',
          state: 'received',
          text,
          attachments: [],
          created_at: nowIso,
          error: null,
          target_id: null,
        }
        const optimisticMessage: Message = {
          id: `optimistic-${commandId}`,
          session_id: created.id,
          agent_id: created.agent_id,
          role: 'user',
          kind: 'message',
          text,
          attachments: [],
          created_at: nowIso,
          command_id: commandId,
          tool: null,
        }
        store.commitOptimisticSend({
          command: localCmd,
          optimisticMessage,
          clearDraft: false,
          markRunning: false,
        })

        // Immediately promote the new session as the active tail beneath the divider
        setVisibleCount((n) => n + 1)
        setLocalTailKey(createdKey)
        setPendingNewSession(false)
        setSelectedAgentId(created.agent_id)

        const submitted = await submitBrowserCommand({
          commandId,
          session: created,
          text,
          files,
          action: 'send',
          targetId: null,
          uploadAttachment: api.uploadAttachment,
          createCommand: api.createCommand,
        })
        store.updateOutboxAttachments(created.agent_id, created.id, commandId, submitted.attachments)
        store.mergeCommands([submitted.command])
        notifySessionSubmitted(created)
        void queryClient.invalidateQueries({ queryKey: ['astrorder', 'commands', created.agent_id, created.id] })

        // Keep desktop text home, voice avatar, and mobile PWA pointing at the latest Noosphere session
        const titleHint = created.title?.trim() || text.trim().slice(0, 24) || boundProjectName
        void api
          .updateConciergeSettings({
            steward_session_key: createdKey,
            steward_session_title: titleHint,
            bound_agent_id: created.agent_id,
          })
          .then(() => queryClient.invalidateQueries({ queryKey: ['astrorder', 'concierge', 'state'] }))
          .catch(() => {})
      } catch (error) {
        notifications.show({ color: 'red', message: errorText(error) })
        throw error
      } finally {
        setCreating(false)
      }
    },
    [activeTailSession?.project_name, activeTailSession?.workspace, concierge.settings, creating, effectiveAgentId, queryClient],
  )

  const handleLoadOlderTail = useCallback(() => resources.messages.fetchNextPage(), [resources.messages])
  const handleRetryTail = useCallback(() => {
    void resources.messages.refetch()
    void resources.commands.refetch()
  }, [resources.commands, resources.messages])

  const showEmptyCanvas =
    historicalSessions.length === 0 &&
    !pendingNewSession &&
    (!activeTailSession ||
      (!resources.messages.isLoading && tailMessages.length === 0 && tailOutbox.length === 0))

  const leadingContent = useMemo(() => {
    const showTailDivider =
      Boolean(activeTailSession) &&
      (historicalSessions.length > 0 || tailMessages.length > 0 || tailOutbox.length > 0)

    return (
      <>
        {hiddenSessionCount > 0 && (
          <div className="nuh-older-row">
            <button
              type="button"
              className="nuh-older-btn"
              onClick={() => setVisibleCount((n) => n + LOAD_MORE_SESSION_STEP)}
            >
              更早对话 ({hiddenSessionCount})
            </button>
          </div>
        )}
        {historicalSessions.map((sess) => (
          <HistoricalSessionSegment
            key={scopeKey(sess.agent_id, sess.id)}
            session={sess}
            agent={agents[sess.agent_id]}
            onOpenSession={openSessionRoute}
            onImageClick={handleImageClick}
            onGalleryClick={handleGalleryClick}
          />
        ))}
        {showTailDivider && activeTailSession && (
          <SessionHairlineDivider
            session={activeTailSession}
            agent={tailAgent}
            onOpenSession={openSessionRoute}
          />
        )}
        {showEmptyCanvas && (
          <div className="nuh-empty-state">
            <img src="/ui-icons/noosphere.webp" alt="" className="nuh-empty-icon" draggable={false} />
            <p className="nuh-empty-title">识海</p>
          </div>
        )}
      </>
    )
  }, [
    activeTailSession,
    agents,
    handleGalleryClick,
    handleImageClick,
    hiddenSessionCount,
    historicalSessions,
    openSessionRoute,
    showEmptyCanvas,
    tailAgent,
    tailMessages.length,
    tailOutbox.length,
  ])

  const trailingContent = useMemo(() => {
    if (!activeTailSession || !isFreshContextMode) return null
    return (
      <div
        ref={pendingDividerRef}
        className="nuh-session-divider is-pending"
        data-testid="nuh-pending-divider"
      >
        <span className="nuh-divider-chip">
          <span className="nuh-pending-dot" aria-hidden="true" />
          <span>新对话</span>
          {effectiveAgent && <AgentBrandIcon kind={effectiveAgent.kind} size={13} />}
          <button
            type="button"
            className="nuh-divider-cancel-btn"
            aria-label="取消新对话"
            title="取消"
            onClick={() => {
              setPendingNewSession(false)
              setSelectedAgentId(activeTailSession.agent_id)
            }}
          >
            <IconX size={12} />
          </button>
        </span>
      </div>
    )
  }, [activeTailSession, effectiveAgent, isFreshContextMode])

  const headerTitle = concierge.settings?.bound_project_name?.trim() || '识海'

  // Lightweight pending proposal triage strip (Item 7: surface pending proposals gently right in chat home)
  const pendingProposalsQuery = useQuery({
    queryKey: ['astrorder', 'noosphere', 'pending-proposals-home'],
    queryFn: () =>
      typeof api.listNoosphereProposals === 'function'
        ? api.listNoosphereProposals('realm_work', 'pending')
        : Promise.resolve({ ok: true, items: [], total: 0 }),
    staleTime: 30_000,
    refetchInterval: 60_000,
  })
  const [proposalBarDismissed, setProposalBarDismissed] = useState(false)
  const [batchDismissingProposals, setBatchDismissingProposals] = useState(false)
  const pendingProposalCount = pendingProposalsQuery.data?.items?.length ?? 0

  const handleAskAvatarTriageProposals = useCallback(() => {
    if (!activeTailSession) return
    const prompt = `识海工作域当前有 ${pendingProposalCount} 条待确认提案，请调用 astrorder-agent mind proposals list --realm realm_work --status pending 逐条质检分诊，剔除噪音，按 A/B/C 选项给我一键处理建议。`
    window.dispatchEvent(
      new CustomEvent('astrorder:quote-to-composer', {
        detail: {
          agentId: activeTailSession.agent_id,
          sessionId: activeTailSession.id,
          text: prompt,
        },
      }),
    )
    setProposalBarDismissed(true)
  }, [activeTailSession, pendingProposalCount])

  const handleDismissAllPendingProposals = useCallback(async () => {
    if (batchDismissingProposals || typeof api.batchResolveNoosphereProposals !== 'function') return
    setBatchDismissingProposals(true)
    try {
      const res = await api.batchResolveNoosphereProposals({
        realm_id: 'realm_work',
        all_pending: true,
        action: 'dismiss',
      })
      void queryClient.invalidateQueries({ queryKey: ['astrorder', 'noosphere'] })
      notifications.show({
        color: 'teal',
        message: `已批量忽略 ${res.resolved} 条待确认提案`,
      })
    } catch (err) {
      notifications.show({ color: 'red', message: errorText(err) })
    } finally {
      setBatchDismissingProposals(false)
    }
  }, [batchDismissingProposals, queryClient])

  return (
    <div className={`chat-workbench nuh-workbench${mobile ? ' is-mobile' : ''}`} data-testid="noosphere-unified-home">
      <header className="nuh-header">
        {!mobile ? (
          <div className="nuh-header-left">
            <img src="/ui-icons/noosphere.webp" alt="" className="nuh-brand-icon" draggable={false} />
            <h1 className="nuh-brand-title">{headerTitle}</h1>
            {tailBusy && <span className="nuh-busy-dot" aria-label="运行中" />}
          </div>
        ) : (
          <div className="nuh-header-left">
            {tailBusy && <span className="nuh-busy-dot" aria-label="运行中" />}
          </div>
        )}
        <div className="nuh-header-actions">
          <Menu withinPortal hideDetached={false} position="bottom-end" offset={6} radius="md" shadow="md" width={220}>
            <Menu.Target>
              <button
                type="button"
                className="nuh-pill-btn"
                aria-label="切换引擎"
                disabled={readyAgents.length === 0}
              >
                <AgentBrandIcon kind={effectiveAgent?.kind} size={14} />
                <span className="nuh-agent-label">{compactAgentLabel(effectiveAgent, readyAgents)}</span>
                <IconChevronDown size={12} aria-hidden="true" />
              </button>
            </Menu.Target>
            <Menu.Dropdown>
              {readyAgents.map((item) => {
                const selected = item.id === effectiveAgentId
                return (
                  <Menu.Item
                    key={item.id}
                    leftSection={<AgentBrandIcon kind={item.kind} size={14} />}
                    rightSection={selected ? <IconCheck size={14} /> : null}
                    onClick={() => handleSelectAgent(item.id)}
                  >
                    {compactAgentLabel(item, readyAgents)}
                  </Menu.Item>
                )
              })}
            </Menu.Dropdown>
          </Menu>

          <button
            type="button"
            className={`nuh-pill-btn${pendingNewSession ? ' is-active' : ''}`}
            onClick={handleToggleNewSession}
            aria-pressed={pendingNewSession}
            data-testid="nuh-new-session-btn"
          >
            <IconPlus size={14} />
            <span>新对话</span>
          </button>

          <Tooltip label="全息语音" position="bottom" openDelay={350}>
            <button
              type="button"
              className="nuh-icon-btn is-voice"
              aria-label="全息语音"
              onClick={handleOpenVoiceSphere}
              data-testid="nuh-voice-btn"
            >
              <VoiceOrbIcon size={16} />
            </button>
          </Tooltip>

          <Menu withinPortal hideDetached={false} position="bottom-end" offset={6} radius="md" shadow="md" width={164}>
            <Menu.Target>
              <button type="button" className="nuh-icon-btn" aria-label="更多">
                <IconDots size={16} />
              </button>
            </Menu.Target>
            <Menu.Dropdown>
              <Menu.Item
                leftSection={<IconSparkles size={15} />}
                onClick={() => navigateRoute(mobile ? '/mobile/noosphere' : '/noosphere')}
              >
                识海工作台
              </Menu.Item>
              {onSwitchToClassic && (
                <Menu.Item
                  leftSection={<IconLayoutDashboard size={15} />}
                  onClick={onSwitchToClassic}
                >
                  经典主页
                </Menu.Item>
              )}
            </Menu.Dropdown>
          </Menu>
        </div>
      </header>

      {pendingProposalCount > 0 && !proposalBarDismissed && (
        <div className="nuh-proposal-bar" role="status" data-testid="nuh-proposal-triage-bar">
          <span className="nuh-proposal-bar-dot" aria-hidden="true" />
          <span className="nuh-proposal-bar-text">
            识海有 <strong>{pendingProposalCount}</strong> 条待分诊提案
          </span>
          <div className="nuh-proposal-bar-actions">
            {activeTailSession && (
              <button
                type="button"
                className="nuh-proposal-bar-btn is-primary"
                onClick={handleAskAvatarTriageProposals}
              >
                让分身出 A/B/C 分诊
              </button>
            )}
            <button
              type="button"
              className="nuh-proposal-bar-btn"
              disabled={batchDismissingProposals}
              onClick={() => void handleDismissAllPendingProposals()}
            >
              {batchDismissingProposals ? '清理中…' : '全部忽略'}
            </button>
            <button
              type="button"
              className="nuh-proposal-bar-btn"
              onClick={() => navigateRoute(mobile ? '/mobile/noosphere' : '/noosphere')}
            >
              查看
            </button>
            <button
              type="button"
              className="nuh-proposal-bar-close"
              aria-label="暂时收起提示"
              onClick={() => setProposalBarDismissed(true)}
            >
              <IconX size={12} />
            </button>
          </div>
        </div>
      )}

      <div className="chat-layout">
        <section className="chat-column">
          {activeTailSession ? (
            <Transcript
              key={`nuh-transcript:${scopeKey(activeTailSession.agent_id, activeTailSession.id)}`}
              session={activeTailSession}
              messages={tailMessages}
              activityBreaks={resources.activityBreaks}
              outbox={tailOutbox}
              approvals={tailApprovals}
              canApprove={tailAgent?.capabilities.includes('approvals') === true}
              onApproval={(approval, action) => void handleApproval(approval, action)}
              loading={resources.messages.isLoading || resources.messages.isPending}
              historyResolved={resources.messages.isSuccess || tailMessages.length > 0}
              hasMoreHistory={Boolean(resources.messages.hasNextPage)}
              loadingOlder={resources.messages.isFetchingNextPage}
              onLoadOlder={handleLoadOlderTail}
              onImageClick={handleImageClick}
              onGalleryClick={handleGalleryClick}
              onRetry={handleRetryTail}
              commands={tailCommands}
              enableFind={!mobile}
              leadingContent={leadingContent}
              trailingContent={trailingContent}
              hideEmptyState
            />
          ) : (
            <div className="transcript-wrap">
              <div className="transcript" role="log">
                <div className="transcript-inner">
                  {leadingContent}
                </div>
              </div>
            </div>
          )}

          {isFreshContextMode ? (
            <NoosphereFreshComposer
              agent={effectiveAgent}
              submitting={creating}
              autoFocusKey={focusTick}
              onSubmit={handleFreshSend}
            />
          ) : activeTailSession ? (
            <SessionComposerGate
              key={`nuh-gate:${scopeKey(activeTailSession.agent_id, activeTailSession.id)}`}
              session={activeTailSession}
            >
              <ChatComposer
                key={`nuh-composer:${scopeKey(activeTailSession.agent_id, activeTailSession.id)}`}
                session={activeTailSession}
                agent={tailAgent}
                tasks={tailTasks}
                usage={tailUsage.data}
                onPreviewImage={openGallery}
              />
            </SessionComposerGate>
          ) : null}
        </section>
      </div>

      {gallery && (
        <ImageLightbox
          images={gallery.images}
          index={gallery.index}
          onIndexChange={(nextIndex) => setGallery((prev) => (prev ? { ...prev, index: nextIndex } : null))}
          onClose={() => setGallery(null)}
        />
      )}

      <Modal
        opened={Boolean(fallbackModal)}
        onClose={handleFallbackClose}
        title={fallbackModal ? resolvePopoutWindowTitle(fallbackModal.tab) : ''}
        size="min(1120px, 94vw)"
        fullScreen={mobile}
        centered
        padding={0}
        styles={{
          body: {
            height: mobile ? 'calc(100dvh - 54px)' : 'min(80dvh, 780px)',
            display: 'flex',
            flexDirection: 'column',
            minHeight: 0,
            overflow: 'hidden',
          },
        }}
      >
        {fallbackModal?.tab.type === 'artifact' && fallbackModal.tab.artifact && (
          <div style={{ flex: 1, minHeight: 0, height: '100%' }}>
            <SidecarArtifactPane
              ownerSessionKey={`nuh-modal:${fallbackModal.session?.agent_id || 'noosphere'}:${fallbackModal.session?.id || 'home'}`}
              tab={fallbackModal.tab}
              session={fallbackModal.session}
              isActive
              isDirty={fallbackModal.dirty}
              isOfficeMode={isOfficeMode}
              surface={mobile ? 'mobile' : 'desktop'}
              viewerRegistryVersion={viewerRegistryVersion}
              onSelectViewer={handleFallbackSelectViewer}
              onDirtyChange={handleFallbackDirtyChange}
              onSaveContent={handleFallbackSaveContent}
              onCloseTab={handleFallbackClose}
            />
          </div>
        )}
      </Modal>
    </div>
  )
}
