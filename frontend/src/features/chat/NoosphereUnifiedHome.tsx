import { memo, useCallback, useEffect, useMemo, useRef, useState, type ChangeEvent, type ClipboardEvent, type FormEvent, type KeyboardEvent } from 'react'
import { Drawer, Menu, Modal, Tooltip } from '@mantine/core'
import { useDisclosure } from '@mantine/hooks'
import { notifications } from '@mantine/notifications'
import { useQuery, useQueryClient } from '@tanstack/react-query'
import {
  IconArrowUp,
  IconArrowUpRight,
  IconCalendarEvent,
  IconCheck,
  IconChevronDown,
  IconClock,
  IconDots,
  IconFileText,
  IconLayoutDashboard,
  IconPaperclip,
  IconPlus,
  IconSparkles,
  IconTrash,
  IconX,
} from '@tabler/icons-react'
import { useNavigate } from 'react-router-dom'
import { useShallow } from 'zustand/react/shallow'
import {
  ApiError,
  api,
  type ConciergeLiveState,
  type NoosphereCrossRealmScheduleHint,
  type NoosphereOverviewResponse,
  type NoospherePreFlightPack,
  type NoosphereRealm,
} from '../../api/client'
import { AgentBrandIcon, agentKindLabel } from '../../components/AgentBrandIcon'
import { connectionName } from '../../components/AgentSessionFilter'
import { ErrorBoundary } from '../../components/ErrorBoundary'
import { ImageLightbox } from '../../components/ImageLightbox'
import { MarkdownContent } from '../../components/MarkdownContent'
import { MessageBody } from '../../components/MessageBody'
import {
  SearchGlassIcon,
  SidebarSimpleIcon,
  SlidersHorizontalIcon,
  SquaresFourIcon,
} from '../../components/workbenchIcons'
import {
  buildProjectGroups,
  displaySessionTitle,
  isHiddenRailSession,
  isManagedNoosphereWorkspace,
  sessionActivityStatus,
} from '../../components/sessionRailModel'
import { hasMessageContent, isMessageActivity, normalizeMessagePresentation } from '../../domain/messagePresentation'
import { newCommandId, scopeKey } from '../../domain/semantics'
import type { Agent, Approval, Command, Message, OutboxEntry, Project, Session, Task } from '../../domain/types'
import { useSessionResources } from '../../hooks/useAstrorderData'
import { notifySessionSubmitted } from '../../hooks/useSessionOrder'
import { useSessionSchedules } from '../../hooks/useSessionSchedules'
import { isHermesAgent, supportsSessionSwarm, useSessionSwarm } from '../../hooks/useSessionSwarm'
import { useSessionUnread } from '../../hooks/useSessionUnread'
import {
  selectApprovals,
  selectCommands,
  selectMessages,
  selectOutbox,
  selectProjects,
  selectTasks,
  useAstrorderStore,
} from '../../state/store'
import { usePluginSettingsStore, WORKSPACE_NOOSPHERE_PLUGIN_ID } from '../plugins/pluginSettingsStore'
import { useIsOfficeExperience } from '../office/appProfile'
import { openSidecarTabInPopout, resolvePopoutWindowTitle } from '../sidecar/popoutWindow'
import { useViewerRegistryVersion } from '../sidecar/registry'
import { SidecarArtifactPane, SidecarHost, saveSidecarFileContent } from '../sidecar/SidecarHost'
import { useSidecarStore, type SidecarTab } from '../sidecar/sidecarStore'
import { SelfInboxWorkspace } from '../noosphere/SelfInbox'
import { SelfChatIntentCard, type SelfIntentBannerState } from '../noosphere/SelfInlineMessage'
import { matchSelfTopics, matchStudyBooks, parseNoosphereChatIntent } from '../noosphere/selfChatIntent'
import { RealmAgentsModal } from '../noosphere/RealmAgentsModal'
import { realmAccentColor } from '../noosphere/constellationLayout'
import { ChatComposer } from './ChatComposer'
import { submitBrowserCommand } from './commandActions'
import { clipboardFiles } from './composerMedia'
import { SessionComposerGate } from './SessionComposerGate'
import { SessionDetails } from './SessionDetails'
import {
  extractNoosphereSyncReceipt,
  NoosphereSyncReceiptStrip,
  type NoosphereSyncReceiptSummary,
} from './NoosphereSyncReceipt'
import { AttachmentList, Transcript } from './Transcript'
import { WorkspaceChangesPanel } from './WorkspaceChangesPanel'
import {
  NOOSPHERE_HOME_BOUND_CACHE_KEY,
  NOOSPHERE_HOME_MODE_KEY,
  NOOSPHERE_HOME_REALM_KEY,
} from './noosphereHomeKeys'
import './noosphereUnifiedHome.css'

const NO_COMMANDS: Command[] = []
const NO_OUTBOX: OutboxEntry[] = []
const NO_APPROVALS: Approval[] = []
const NO_TASKS: Task[] = []
const INITIAL_VISIBLE_SESSIONS = 3
const LOAD_MORE_SESSION_STEP = 3

export { NOOSPHERE_HOME_MODE_KEY, NOOSPHERE_HOME_BOUND_CACHE_KEY, NOOSPHERE_HOME_REALM_KEY }

export interface NoosphereUnifiedHomeProps {
  sessions: Session[]
  agents: Record<string, Agent>
  concierge: ConciergeLiveState
  mobile?: boolean
  onSwitchToClassic?: () => void
  onOpenVoice?: (realmId?: string) => void
  onOpenSession?: (session: Session) => void
  onNavigatePath?: (path: string) => void
}

function starterPromptsForRealm(realm: NoosphereRealm | null): string[] {
  const key = (realm?.slug || realm?.id || '').toLowerCase()
  if (key.includes('work')) {
    return [
      '梳理今天最优先的三件事',
      '整理当前项目的推进阻塞与下一步',
      '记录一条新的工作决策或共识',
    ]
  }
  if (key.includes('invest')) {
    return [
      '复盘近期持仓结构与风险敞口',
      '梳理下一阶段的观察标的与纪律',
      '记录一条投资原则或复盘结论',
    ]
  }
  if (key.includes('life')) {
    return [
      '规划本周生活与出行安排',
      '整理近期需要跟进的生活待办',
      '记录一条生活偏好或重要日期',
    ]
  }
  return [
    '帮我梳理今天最重要的三件事',
    '查看近期需要跟进的事项与日程',
    '记录一条新的想法、决定或偏好',
  ]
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

export interface LegacyBoundWorkHint {
  boundWorkspace?: string
  boundProjectId?: string | null
  boundProjectName?: string
}

export function matchSessionToRealm(
  session: Session,
  realms: NoosphereRealm[],
  realmSessionKeys: Record<string, string>,
  legacyWorkHint?: LegacyBoundWorkHint,
): NoosphereRealm | null {
  if (realms.length === 0) return null
  const key = scopeKey(session.agent_id, session.id)
  for (const rm of realms) {
    if ((realmSessionKeys[rm.id] || '').trim() === key) return rm
  }
  const sessWs = normalizeWorkspacePath(session.worktree_root_workspace || session.workspace)
  if (sessWs) {
    for (const rm of realms) {
      const mw = normalizeWorkspacePath(rm.managed_workspace)
      if (mw && (sessWs === mw || sessWs.startsWith(`${mw}/`))) return rm
    }
    if (isManagedNoosphereWorkspace(sessWs)) {
      const match = sessWs.match(/(?:^|\/)noosphere-realms\/([^/]+)/i)
      const slugSeg = (match?.[1] || '').toLowerCase()
      if (slugSeg) {
        for (const rm of realms) {
          const rmSlug = (rm.slug || '').trim().toLowerCase()
          const rmIdSlug = rm.id.replace(/^realm_/i, '').toLowerCase()
          if (slugSeg === rmSlug || slugSeg === rmIdSlug || slugSeg === rm.id.toLowerCase()) {
            return rm
          }
        }
      }
    }
    for (const rm of realms) {
      for (const mount of rm.workspace_mounts || []) {
        const mw = normalizeWorkspacePath(mount.workspace)
        if (mw && (sessWs === mw || sessWs.startsWith(`${mw}/`))) return rm
      }
    }
  }
  if (legacyWorkHint) {
    const normLegacyWs = normalizeWorkspacePath(legacyWorkHint.boundWorkspace)
    const legacyProjId = (legacyWorkHint.boundProjectId || '').trim()
    const legacyProjName = (legacyWorkHint.boundProjectName || '').trim().toLowerCase()
    const isLegacyMatch =
      Boolean(
        normLegacyWs &&
          !isManagedNoosphereWorkspace(normLegacyWs) &&
          sessWs &&
          (sessWs === normLegacyWs || sessWs.startsWith(`${normLegacyWs}/`)),
      ) ||
      Boolean(legacyProjId && session.project_id === legacyProjId) ||
      Boolean(
        !normLegacyWs &&
          !legacyProjId &&
          legacyProjName &&
          (session.project_name || '').trim().toLowerCase() === legacyProjName,
      )
    if (isLegacyMatch) {
      return (
        realms.find((r) => r.id === 'realm_work' || (r.slug || '').trim().toLowerCase() === 'work') ||
        realms[0] ||
        null
      )
    }
  }
  return null
}

export function resolveNoosphereProjectSessions(
  sessions: Session[],
  agents: Record<string, Agent>,
  projects: Project[],
  concierge: ConciergeLiveState,
  localTailKey: string | null = null,
  realms: NoosphereRealm[] = [],
): Session[] {
  const settings = concierge.settings || ({} as ConciergeLiveState['settings'])
  const stewardKey = (concierge.steward_session_key || settings.steward_session_key || '').trim()
  const realmSessionKeys = concierge.realm_session_keys || settings.realm_session_keys || {}
  const pinnedKeys = new Set<string>()
  if (stewardKey) pinnedKeys.add(stewardKey)
  if (localTailKey) pinnedKeys.add(localTailKey)
  for (const val of Object.values(realmSessionKeys)) {
    const k = (val || '').trim()
    if (k) pinnedKeys.add(k)
  }
  const boundProjectKey = (settings.bound_project_key || '').trim()
  const boundProjectId = extractBoundProjectId(boundProjectKey)
  const normBoundWs = normalizeWorkspacePath(settings.bound_workspace)
  const boundConn = (settings.bound_connection_id || '').trim()
  const boundName = (settings.bound_project_name || '').trim().toLowerCase()
  const managedWorkspaces = new Set<string>()
  for (const rm of realms) {
    const mw = normalizeWorkspacePath(rm.managed_workspace)
    if (mw) managedWorkspaces.add(mw)
  }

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

  // 2. Direct match fallback (covers managed per-Realm workspaces, newly created sessions, or pre-hydration catalog)
  for (const session of sessions) {
    const key = scopeKey(session.agent_id, session.id)
    const isPinnedSteward = pinnedKeys.has(key)
    if (!isPinnedSteward && isHiddenRailSession(session)) continue

    if (isPinnedSteward) {
      add(session)
      continue
    }

    const sessWs = normalizeWorkspacePath(session.worktree_root_workspace || session.workspace)
    const sessConn = normalizeConn(session.connection_id || agents[session.agent_id]?.connection_id)
    const connCompatible = !boundConn || sessConn === normalizeConn(boundConn)

    if (sessWs && connCompatible && (isManagedNoosphereWorkspace(sessWs) || managedWorkspaces.has(sessWs))) {
      add(session)
      continue
    }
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
  realm,
  onOpenSession,
  onDeleteSession,
  deleting,
}: {
  session: Session
  agent?: Agent
  realm?: NoosphereRealm | null
  onOpenSession?: (session: Session) => void
  onDeleteSession?: (session: Session) => void
  deleting?: boolean
}) {
  const [confirmDelete, setConfirmDelete] = useState(false)
  useEffect(() => {
    if (!confirmDelete) return
    const timer = window.setTimeout(() => setConfirmDelete(false), 4500)
    return () => window.clearTimeout(timer)
  }, [confirmDelete])

  const stamp = formatDividerTime(session.updated_at)
  const titleHint = `${realm ? `[${realm.name}] ` : ''}${displaySessionTitle(session)} · ${agentKindLabel(agent?.kind)}`
  return (
    <div
      className="nuh-session-divider"
      data-testid={`nuh-divider-${session.id}`}
      title={titleHint}
    >
      <span className="nuh-divider-chip">
        <AgentBrandIcon kind={agent?.kind} size={13} />
        {realm && <span className="nuh-divider-realm">{realm.name}</span>}
        {stamp ? <time dateTime={session.updated_at}>{stamp}</time> : <span>{agentKindLabel(agent?.kind)}</span>}
        {onOpenSession && !confirmDelete && (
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
        {onDeleteSession && !confirmDelete && (
          <button
            type="button"
            className="nuh-divider-delete-btn"
            aria-label={`删除会话：${displaySessionTitle(session)}`}
            title="删除该会话"
            disabled={deleting}
            onClick={() => setConfirmDelete(true)}
            data-testid={`nuh-divider-delete-${session.id}`}
          >
            <IconTrash size={12} />
          </button>
        )}
        {onDeleteSession && confirmDelete && (
          <span className="nuh-divider-confirm-group">
            <button
              type="button"
              className="nuh-divider-confirm-btn"
              disabled={deleting}
              onClick={() => {
                setConfirmDelete(false)
                onDeleteSession(session)
              }}
              data-testid={`nuh-divider-confirm-delete-${session.id}`}
            >
              {deleting ? '删除中…' : '确认删除'}
            </button>
            <button
              type="button"
              className="nuh-divider-cancel-btn"
              aria-label="取消删除"
              title="取消"
              onClick={() => setConfirmDelete(false)}
            >
              <IconX size={11} />
            </button>
          </span>
        )}
      </span>
    </div>
  )
})

const HistoricalSessionSegment = memo(function HistoricalSessionSegment({
  session,
  agent,
  realm,
  onOpenSession,
  onDeleteSession,
  deletingSessionKey,
  onImageClick,
  onGalleryClick,
}: {
  session: Session
  agent?: Agent
  realm?: NoosphereRealm | null
  onOpenSession?: (session: Session) => void
  onDeleteSession?: (session: Session) => void
  deletingSessionKey?: string | null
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

  const receiptByMsgId = useMemo(() => {
    const map = new Map<string, NoosphereSyncReceiptSummary>()
    let turnTools: Message[] = []
    for (let i = 0; i < blocks.length; i += 1) {
      const block = blocks[i]
      if (block.kind === 'activity') {
        turnTools.push(...block.items)
        continue
      }
      if (block.message.role === 'user') {
        turnTools = []
        continue
      }
      if (block.message.role === 'assistant' && turnTools.length > 0) {
        let hasLaterAssistantInTurn = false
        for (let j = i + 1; j < blocks.length; j += 1) {
          const later = blocks[j]
          if (later.kind === 'message') {
            if (later.message.role === 'user') break
            if (later.message.role === 'assistant') {
              hasLaterAssistantInTurn = true
              break
            }
          }
        }
        if (!hasLaterAssistantInTurn) {
          const receipt = extractNoosphereSyncReceipt(turnTools)
          if (receipt) map.set(block.message.id, receipt)
          turnTools = []
        }
      }
    }
    return map
  }, [blocks])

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
      <SessionHairlineDivider
        session={session}
        agent={agent}
        realm={realm}
        onOpenSession={onOpenSession}
        onDeleteSession={onDeleteSession}
        deleting={deletingSessionKey === scopeKey(session.agent_id, session.id)}
      />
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
          const receipt = !isUser ? receiptByMsgId.get(msg.id) : undefined
          return (
            <div key={`${session.id}:${msg.id}`} className="nuh-hist-msg-wrap">
              <article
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
              {receipt && <NoosphereSyncReceiptStrip receipt={receipt} />}
            </div>
          )
        })
      )}
    </section>
  )
})

type FreshModelChoice = {
  provider: string
  model: string
  effort: string
}

const FRESH_EFFORT_OPTIONS: ReadonlyArray<{ value: string; label: string }> = [
  { value: '', label: '默认深度' },
  { value: 'low', label: 'low' },
  { value: 'medium', label: 'medium' },
  { value: 'high', label: 'high' },
  { value: 'xhigh', label: 'xhigh' },
  { value: 'max', label: 'max' },
]

function NoosphereFreshComposer({
  agent,
  probeSessionId,
  submitting,
  autoFocusKey,
  realms,
  showRealmPicker,
  targetRealmId,
  onTargetRealmChange,
  onSubmit,
}: {
  agent?: Agent
  probeSessionId?: string
  submitting: boolean
  autoFocusKey: number
  realms?: NoosphereRealm[]
  showRealmPicker?: boolean
  targetRealmId?: string
  onTargetRealmChange?: (realmId: string) => void
  onSubmit: (text: string, files: File[], modelChoice?: FreshModelChoice) => Promise<void>
}) {
  const [text, setText] = useState('')
  const [files, setFiles] = useState<File[]>([])
  const [modelPref, setModelPref] = useState<{ agentId: string; modelKey: string; effort: string }>({
    agentId: '',
    modelKey: '',
    effort: '',
  })
  const textareaRef = useRef<HTMLTextAreaElement>(null)
  const fileInputRef = useRef<HTMLInputElement>(null)

  const agentId = agent?.id ?? ''
  const isAgy = (agent?.kind || '').toLowerCase().startsWith('antigravity')
  const selectedModelKey = modelPref.agentId === agentId ? modelPref.modelKey : ''
  const selectedEffort = modelPref.agentId === agentId ? modelPref.effort : ''

  const modelsQuery = useQuery({
    queryKey: ['astrorder', 'noosphere', 'fresh-agent-models', agentId, probeSessionId || ''],
    queryFn: async () => {
      if (!agentId) return []
      let sid = probeSessionId || ''
      if (!sid && typeof api.getSessions === 'function') {
        const res = await api.getSessions(agentId)
        const conn = agent?.connection_id || 'local'
        const probe = res.items.find((s) => (s.connection_id || 'local') === conn) || res.items[0]
        sid = probe?.id || ''
      }
      if (!sid || typeof api.getSessionModels !== 'function') return []
      const models = await api.getSessionModels(sid, agentId)
      return models.items || []
    },
    enabled: Boolean(agentId),
    staleTime: 60_000,
    retry: false,
  })
  const modelItems = modelsQuery.data ?? []

  useEffect(() => {
    if (autoFocusKey > 0) {
      textareaRef.current?.focus()
    }
  }, [autoFocusKey])

  useEffect(() => {
    const onQuote = (event: Event) => {
      const detail = (event as CustomEvent<{ text?: string; freshMode?: boolean }>).detail
      const snippet = detail?.text?.trim()
      if (!snippet) return
      setText((prev) => (prev.trim() ? `${prev.replace(/\s+$/, '')}\n${snippet}` : snippet))
      window.requestAnimationFrame(() => textareaRef.current?.focus())
    }
    window.addEventListener('astrorder:quote-to-composer', onQuote)
    return () => window.removeEventListener('astrorder:quote-to-composer', onQuote)
  }, [])

  useEffect(() => {
    const el = textareaRef.current
    if (!el) return
    el.style.height = 'auto'
    el.style.height = `${Math.min(200, Math.max(40, el.scrollHeight))}px`
  }, [text])

  const selectedPickerRealm =
    showRealmPicker && realms && realms.length > 0
      ? realms.find((r) => r.id === targetRealmId) || realms[0]
      : null

  const canSend = Boolean(agent && !submitting && (text.trim().length > 0 || files.length > 0))

  const triggerSend = useCallback(async () => {
    if (!canSend) return
    const nextText = text.trim()
    const nextFiles = files
    let choice: FreshModelChoice | undefined
    if (selectedModelKey || selectedEffort) {
      const [provider, model] = selectedModelKey ? (JSON.parse(selectedModelKey) as [string, string]) : ['', '']
      choice = { provider, model, effort: isAgy ? '' : selectedEffort }
    }
    setText('')
    setFiles([])
    try {
      await onSubmit(nextText, nextFiles, choice)
    } catch {
      setText(nextText)
      setFiles(nextFiles)
    }
  }, [canSend, files, isAgy, onSubmit, selectedEffort, selectedModelKey, text])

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
          {selectedPickerRealm && realms && realms.length > 0 && onTargetRealmChange && (
            <label className="nuh-fresh-realm-picker" data-testid="nuh-fresh-realm-picker">
              <span
                className="nuh-realm-dot"
                style={{ background: realmAccentColor(selectedPickerRealm.accent) }}
                aria-hidden="true"
              />
              <span className="nuh-fresh-realm-prefix">发往：</span>
              <select
                className="nuh-fresh-realm-select"
                aria-label="选择目标识海域"
                data-testid="nuh-fresh-realm-select"
                value={selectedPickerRealm.id}
                disabled={submitting}
                onChange={(e) => onTargetRealmChange(e.currentTarget.value)}
              >
                {realms.map((rm) => (
                  <option key={rm.id} value={rm.id}>
                    {rm.name}
                  </option>
                ))}
              </select>
            </label>
          )}
          {agent && (
            <span className="nuh-fresh-agent-tag">
              <AgentBrandIcon kind={agent.kind} size={13} />
              <span>{agentKindLabel(agent.kind)}</span>
            </span>
          )}
          {agent && modelItems.length > 0 && (
            <label className="nuh-fresh-realm-picker" data-testid="nuh-fresh-model-picker">
              <select
                className="nuh-fresh-realm-select"
                aria-label="选择会话模型"
                data-testid="nuh-fresh-model-select"
                value={selectedModelKey}
                disabled={submitting}
                onChange={(e) => setModelPref({ agentId, modelKey: e.currentTarget.value, effort: selectedEffort })}
              >
                <option value="">默认模型</option>
                {modelItems.map((item) => {
                  const key = JSON.stringify([item.provider || '', item.model])
                  return (
                    <option key={key} value={key}>
                      {item.label || item.model}
                    </option>
                  )
                })}
              </select>
            </label>
          )}
          {agent && !isAgy && modelItems.length > 0 && (
            <label className="nuh-fresh-realm-picker" data-testid="nuh-fresh-effort-picker">
              <select
                className="nuh-fresh-realm-select"
                aria-label="选择思考深度"
                data-testid="nuh-fresh-effort-select"
                value={selectedEffort}
                disabled={submitting}
                onChange={(e) => setModelPref({ agentId, modelKey: selectedModelKey, effort: e.currentTarget.value })}
              >
                {FRESH_EFFORT_OPTIONS.map((opt) => (
                  <option key={opt.value} value={opt.value}>
                    {opt.label}
                  </option>
                ))}
              </select>
            </label>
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
  const noospherePluginEnabled = usePluginSettingsStore((s) => s.isPluginEnabled(WORKSPACE_NOOSPHERE_PLUGIN_ID))
  const [intentBanner, setIntentBanner] = useState<SelfIntentBannerState | null>(null)
  const [intentBusy, setIntentBusy] = useState(false)
  const [inboxTabActive, setInboxTabActive] = useState(false)
  const [inboxAutoOpenUnread, setInboxAutoOpenUnread] = useState(false)
  const bypassIntentRef = useRef('')

  const selfUnreadQuery = useQuery({
    queryKey: ['astrorder', 'noosphere', 'inbox', 'unread'],
    queryFn: async () => {
      if (typeof api.getSelfUnread !== 'function') return { unread: 0 }
      try {
        return await api.getSelfUnread()
      } catch {
        return { unread: 0 }
      }
    },
    enabled: noospherePluginEnabled,
    staleTime: 15_000,
    refetchInterval: 120_000,
    refetchOnReconnect: 'always',
    retry: false,
  })
  const unreadSelfCount = selfUnreadQuery.data?.unread ?? 0

  const [visibleCount, setVisibleCount] = useState(INITIAL_VISIBLE_SESSIONS)
  const [selectedRealmId, setSelectedRealmId] = useState<string>(() => {
    try {
      const stored = window.localStorage.getItem(NOOSPHERE_HOME_REALM_KEY)
      if (stored !== null) return stored
    } catch {
      // ignore storage errors
    }
    return concierge.active_realm_id || ''
  })
  const [freshTargetRealmId, setFreshTargetRealmId] = useState<string>(() => concierge.active_realm_id || '')
  const [pendingNewSession, setPendingNewSession] = useState(false)
  const [selectedAgentId, setSelectedAgentId] = useState('')
  const [localTailKey, setLocalTailKey] = useState<string | null>(null)
  const [localRealmKeys, setLocalRealmKeys] = useState<Record<string, string>>({})
  const [creating, setCreating] = useState(false)
  const [agentsModalOpen, setAgentsModalOpen] = useState(false)
  const [focusTick, setFocusTick] = useState(0)
  const [triageDispatchTick, setTriageDispatchTick] = useState(0)
  const [gallery, setGallery] = useState<{ images: string[]; index: number } | null>(null)
  const [changesOpened, { toggle: toggleChanges, close: closeChanges }] = useDisclosure(false)
  const [detailsOpened, { open: openDetails, close: closeDetails }] = useDisclosure(false)
  const [detailsPinned, setDetailsPinned] = useState(false)
  const [isResizing, setIsResizing] = useState(false)
  const [fallbackModal, setFallbackModal] = useState<{
    tab: SidecarTab
    session?: Session
    dirty: boolean
  } | null>(null)

  const sidecarOpen = useSidecarStore((state) => state.isOpen)
  const setSidecarOpen = useSidecarStore((state) => state.setIsOpen)
  const switchSession = useSidecarStore((state) => state.switchSession)
  const sidecarWidth = useSidecarStore((state) => state.sidecarWidth)
  const setSidecarWidth = useSidecarStore((state) => state.setSidecarWidth)

  const viewerRegistryVersion = useViewerRegistryVersion()
  const layoutRef = useRef<HTMLDivElement>(null)
  const pendingDividerRef = useRef<HTMLDivElement>(null)
  const realmTabsRef = useRef<HTMLDivElement>(null)
  const pendingTriageRef = useRef<{ realmId: string; prompt: string } | null>(null)
  const ensuredNightlyScheduleKeysRef = useRef<Set<string>>(new Set())

  useEffect(() => {
    const onAvatarPluginChanged = (event: Event) => {
      const detail = (event as CustomEvent<{ enabled?: boolean }>).detail
      if (detail?.enabled === false) {
        try {
          window.localStorage.removeItem(NOOSPHERE_HOME_BOUND_CACHE_KEY)
        } catch {
          // ignore storage errors
        }
      }
      void queryClient.invalidateQueries({ queryKey: ['astrorder', 'concierge'] })
    }
    window.addEventListener('astrorder:noosphere-avatar-plugin-changed', onAvatarPluginChanged)
    return () => window.removeEventListener('astrorder:noosphere-avatar-plugin-changed', onAvatarPluginChanged)
  }, [queryClient])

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

  const overviewQuery = useQuery<NoosphereOverviewResponse | null>({
    queryKey: ['astrorder', 'noosphere', 'home-overview', selectedRealmId || 'all'],
    queryFn: async () => {
      if (typeof api.getNoosphereOverview !== 'function') return null
      try {
        return await api.getNoosphereOverview(selectedRealmId || undefined)
      } catch {
        return null
      }
    },
    placeholderData: (prev) => prev,
    staleTime: 60_000,
    refetchOnWindowFocus: false,
  })
  const overview = overviewQuery.data || null
  const availableRealms = useMemo(() => {
    const active = (overview?.realms || []).filter((r) => !r.archived)
    const invest = active.find((r) => r.id === 'realm_invest')
    const life = active.find((r) => r.id === 'realm_life')
    if (invest && life && invest.sort_order === 2 && life.sort_order === 3) {
      return [...active].sort((a, b) => {
        const oa = a.id === 'realm_life' ? 2 : a.id === 'realm_invest' ? 3 : a.sort_order
        const ob = b.id === 'realm_life' ? 2 : b.id === 'realm_invest' ? 3 : b.sort_order
        return oa - ob
      })
    }
    return active
  }, [overview?.realms])
  const scheduleRadarQuery = useQuery({
    queryKey: ['astrorder', 'noosphere', 'schedule-radar', selectedRealmId || 'all'],
    queryFn: async () => {
      if (typeof api.getNoosphereScheduleRadar !== 'function') return null
      try {
        return await api.getNoosphereScheduleRadar(selectedRealmId || undefined, 14)
      } catch {
        return null
      }
    },
    staleTime: 60_000,
    refetchOnWindowFocus: false,
  })
  const preflightQuery = useQuery({
    queryKey: ['astrorder', 'noosphere', 'preflight', selectedRealmId || 'all'],
    queryFn: async () => {
      if (typeof api.listNoospherePreFlights !== 'function') {
        return { ok: true, items: [] as NoospherePreFlightPack[], pending_count: 0 }
      }
      try {
        return await api.listNoospherePreFlights(selectedRealmId || undefined, 'all', 40)
      } catch {
        return { ok: true, items: [] as NoospherePreFlightPack[], pending_count: 0 }
      }
    },
    staleTime: 10_000,
    refetchOnWindowFocus: false,
  })
  useEffect(() => {
    if (selectedRealmId && availableRealms.length > 0 && !availableRealms.some((r) => r.id === selectedRealmId)) {
      setSelectedRealmId('')
    }
  }, [availableRealms, selectedRealmId])
  const selectedRealm = useMemo(
    () => (selectedRealmId ? availableRealms.find((r) => r.id === selectedRealmId) || null : null),
    [availableRealms, selectedRealmId],
  )
  const effectiveFreshTargetRealmId = useMemo(() => {
    if (selectedRealmId) return selectedRealmId
    if (availableRealms.length === 0) return ''
    if (freshTargetRealmId && availableRealms.some((r) => r.id === freshTargetRealmId)) {
      return freshTargetRealmId
    }
    if (concierge.active_realm_id && availableRealms.some((r) => r.id === concierge.active_realm_id)) {
      return concierge.active_realm_id
    }
    return availableRealms[0]?.id || ''
  }, [availableRealms, concierge.active_realm_id, freshTargetRealmId, selectedRealmId])
  const effectiveFreshTargetRealm = useMemo(
    () =>
      effectiveFreshTargetRealmId
        ? availableRealms.find((r) => r.id === effectiveFreshTargetRealmId) || null
        : null,
    [availableRealms, effectiveFreshTargetRealmId],
  )
  const crossRealmConflicts = useMemo<NoosphereCrossRealmScheduleHint[]>(() => {
    const raw =
      scheduleRadarQuery.data?.items && scheduleRadarQuery.data.items.length > 0
        ? scheduleRadarQuery.data.items
        : overview?.cross_realm_conflicts || []
    if (!selectedRealmId) return raw
    return raw.filter((item) => !item.realm_id || item.realm_id !== selectedRealmId)
  }, [overview?.cross_realm_conflicts, scheduleRadarQuery.data?.items, selectedRealmId])
  const realmSessionKeys = useMemo(
    () => ({
      ...(concierge.settings?.realm_session_keys || {}),
      ...(concierge.realm_session_keys || {}),
      ...localRealmKeys,
    }),
    [concierge.realm_session_keys, concierge.settings?.realm_session_keys, localRealmKeys],
  )

  const legacyBoundWorkHint = useMemo<LegacyBoundWorkHint>(
    () => ({
      boundWorkspace: concierge.settings?.bound_workspace || '',
      boundProjectId: extractBoundProjectId(concierge.settings?.bound_project_key),
      boundProjectName: concierge.settings?.bound_project_name || '',
    }),
    [
      concierge.settings?.bound_project_key,
      concierge.settings?.bound_project_name,
      concierge.settings?.bound_workspace,
    ],
  )

  const orderedSessions = useMemo(
    () => resolveNoosphereProjectSessions(sessions, agents, projects, concierge, localTailKey, availableRealms),
    [agents, availableRealms, concierge, localTailKey, projects, sessions],
  )

  const realmHasSessions = useMemo(() => {
    const set = new Set<string>()
    for (const [realmId, key] of Object.entries(realmSessionKeys)) {
      if ((key || '').trim()) set.add(realmId)
    }
    for (const s of orderedSessions) {
      const matched = matchSessionToRealm(s, availableRealms, realmSessionKeys, legacyBoundWorkHint)
      if (matched) set.add(matched.id)
    }
    return set
  }, [availableRealms, legacyBoundWorkHint, orderedSessions, realmSessionKeys])

  const realmScopedSessions = useMemo(() => {
    if (!selectedRealmId) return orderedSessions
    const direct = orderedSessions.filter(
      (s) => matchSessionToRealm(s, availableRealms, realmSessionKeys, legacyBoundWorkHint)?.id === selectedRealmId,
    )
    if (direct.length > 0) return direct
    // Legacy continuity when no per-realm managed sessions exist yet for work/active realm
    const hasOwnRealmSession = Boolean((realmSessionKeys[selectedRealmId] || '').trim())
    if (
      !hasOwnRealmSession &&
      orderedSessions.length > 0 &&
      (concierge.active_realm_id === selectedRealmId || (!concierge.active_realm_id && selectedRealmId === 'realm_work'))
    ) {
      return orderedSessions.filter(
        (s) => !matchSessionToRealm(s, availableRealms, realmSessionKeys, legacyBoundWorkHint),
      )
    }
    return []
  }, [availableRealms, concierge.active_realm_id, legacyBoundWorkHint, orderedSessions, realmSessionKeys, selectedRealmId])

  const hiddenSessionCount = Math.max(0, realmScopedSessions.length - visibleCount)
  const visibleSessions = useMemo(
    () => (hiddenSessionCount > 0 ? realmScopedSessions.slice(-visibleCount) : realmScopedSessions),
    [hiddenSessionCount, realmScopedSessions, visibleCount],
  )

  const activeTailSession = useMemo(() => {
    if (visibleSessions.length === 0) return null
    if (selectedRealmId) {
      const mappedKey = (realmSessionKeys[selectedRealmId] || '').trim()
      if (mappedKey) {
        const hit = visibleSessions.find((s) => scopeKey(s.agent_id, s.id) === mappedKey)
        if (hit) return hit
      }
    }
    return visibleSessions[visibleSessions.length - 1]
  }, [realmSessionKeys, selectedRealmId, visibleSessions])

  const activeTailKey = activeTailSession ? scopeKey(activeTailSession.agent_id, activeTailSession.id) : undefined
  const { isUnread: isSessionUnread } = useSessionUnread(activeTailKey)

  const unreadRealmIds = useMemo(() => {
    const set = new Set<string>()
    for (const s of orderedSessions) {
      if (s.archived) continue
      const key = scopeKey(s.agent_id, s.id)
      const st = sessionActivityStatus(s)
      if (st === 'running' || st === 'waiting_approval') continue
      if (!isSessionUnread(key)) continue
      const matched = matchSessionToRealm(s, availableRealms, realmSessionKeys, legacyBoundWorkHint)
      if (matched) set.add(matched.id)
    }
    return set
  }, [availableRealms, isSessionUnread, legacyBoundWorkHint, orderedSessions, realmSessionKeys])

  const historicalSessions = useMemo(() => {
    if (!activeTailSession || visibleSessions.length <= 1) return []
    const tailKey = scopeKey(activeTailSession.agent_id, activeTailSession.id)
    return visibleSessions.filter((s) => scopeKey(s.agent_id, s.id) !== tailKey)
  }, [activeTailSession, visibleSessions])
  const isOfficeMode = useIsOfficeExperience(fallbackModal?.session ?? activeTailSession)
  const hasInlineSidecar = !mobile && Boolean(activeTailSession)
  const showRightPanel = hasInlineSidecar && (detailsPinned || sidecarOpen)
  const toggleRightPanel = useCallback(() => {
    if (showRightPanel) {
      setDetailsPinned(false)
      setSidecarOpen(false)
    } else {
      setSidecarOpen(true)
    }
  }, [setSidecarOpen, showRightPanel])

  const sessionsRef = useRef(sessions)
  sessionsRef.current = sessions
  const activeTailSessionRef = useRef(activeTailSession)
  activeTailSessionRef.current = activeTailSession

  // Keep inline desktop SidecarHost tabs strictly isolated per active tail session.
  useEffect(() => {
    if (!hasInlineSidecar || !activeTailSession) return
    const sessionKey = `${activeTailSession.agent_id}:${activeTailSession.id}`
    switchSession(sessionKey)
    const sidecar = useSidecarStore.getState()
    for (const tab of sidecar.tabs) {
      if (tab.type === 'details') sidecar.closeTab(tab.id)
    }
  }, [activeTailSession?.agent_id, activeTailSession?.id, hasInlineSidecar, switchSession])

  // Drag-resize handler for inline desktop SidecarHost (mirrors ChatPage).
  useEffect(() => {
    if (!isResizing) return
    const handleMouseMove = (e: MouseEvent) => {
      if (!layoutRef.current) return
      const rect = layoutRef.current.getBoundingClientRect()
      const layoutWidth = rect.width
      if (layoutWidth <= 0) return
      const rightPx = rect.right - e.clientX
      const pct = (rightPx / layoutWidth) * 100
      setSidecarWidth(pct)
    }
    const handleMouseUp = () => {
      setIsResizing(false)
    }
    window.addEventListener('mousemove', handleMouseMove)
    window.addEventListener('mouseup', handleMouseUp)
    return () => {
      window.removeEventListener('mousemove', handleMouseMove)
      window.removeEventListener('mouseup', handleMouseUp)
    }
  }, [isResizing, setSidecarWidth])

  // Keep modal/popout fallback ONLY when inline SidecarHost is not mounted
  // (mobile view or empty realm with no active tail session).
  useEffect(() => {
    if (hasInlineSidecar) return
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
  }, [hasInlineSidecar, mobile])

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

  const sessionSchedules = useSessionSchedules(activeTailSession)
  const sessionSwarm = useSessionSwarm(activeTailSession, tailAgent, !isOfficeMode && changesOpened)
  const enabledScheduleCount = useMemo(
    () => (sessionSchedules.data ?? []).filter((item) => item.enabled).length,
    [sessionSchedules.data],
  )
  const showSwarmPanel = !isOfficeMode && supportsSessionSwarm(tailAgent)
  const swarmPanelTerm = isHermesAgent(tailAgent) ? '子代理' : 'Swarm'

  // Auto-ensure each concrete Realm's active flagship session has a default nightly consolidation schedule.
  useEffect(() => {
    if (!selectedRealmId || !activeTailSession || !sessionSchedules.isSuccess) return
    if (typeof api.ensureNoosphereRealmNightlySchedule !== 'function') return
    const guardKey = `${selectedRealmId}::${activeTailSession.agent_id}::${activeTailSession.id}`
    if (ensuredNightlyScheduleKeysRef.current.has(guardKey)) return
    ensuredNightlyScheduleKeysRef.current.add(guardKey)
    const hasNightly = (sessionSchedules.data ?? []).some((item) => (item.name || '').includes('夜间整理'))
    if (hasNightly) return
    void api
      .ensureNoosphereRealmNightlySchedule(selectedRealmId, {
        agent_id: activeTailSession.agent_id,
        session_id: activeTailSession.id,
      })
      .then((res) => {
        if (res?.created) {
          void queryClient.invalidateQueries({ queryKey: ['astrorder', 'session-schedules'] })
        }
      })
      .catch(() => {})
  }, [activeTailSession, queryClient, selectedRealmId, sessionSchedules.data, sessionSchedules.isSuccess])

  const conciergeBusyInScope = Boolean(
    concierge.steward_busy && (!selectedRealmId || concierge.active_realm_id === selectedRealmId),
  )
  const tailBusy = Boolean(
    (activeTailSession && sessionActivityStatus(activeTailSession) === 'running') || conciergeBusyInScope,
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

  const buildNoospherePath = useCallback(
    (tab?: 'pulse' | 'constellation' | 'codex' | 'council' | 'flow', explicitRealm?: string, extraParams?: Record<string, string>) => {
      const base = mobile ? '/mobile/noosphere' : '/noosphere'
      const params = new URLSearchParams()
      if (tab) params.set('tab', tab)
      const targetRealm = explicitRealm !== undefined ? explicitRealm : selectedRealmId
      if (targetRealm) params.set('realm', targetRealm)
      if (extraParams) {
        for (const [k, v] of Object.entries(extraParams)) {
          if (v) params.set(k, v)
        }
      }
      const qs = params.toString()
      return qs ? `${base}?${qs}` : base
    },
    [mobile, selectedRealmId],
  )

  const handleOpenVoiceSphere = useCallback(() => {
    if (onOpenVoice) {
      onOpenVoice(selectedRealmId || undefined)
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
    const params = new URLSearchParams()
    if (!mobile) {
      params.set('view', 'mobile')
      params.set('from', 'desktop')
    }
    if (selectedRealmId) params.set('realm', selectedRealmId)
    const qs = params.toString()
    navigateRoute(`/mobile/noosphere/voice${qs ? `?${qs}` : ''}`)
  }, [mobile, navigateRoute, onOpenVoice, selectedRealmId])

  const [deletingSessionKey, setDeletingSessionKey] = useState<string | null>(null)
  const handleDeleteNoosphereSession = useCallback(
    async (target: Session) => {
      const targetKey = scopeKey(target.agent_id, target.id)
      if (deletingSessionKey === targetKey) return
      setDeletingSessionKey(targetKey)
      try {
        const targetRealm = matchSessionToRealm(target, availableRealms, realmSessionKeys, legacyBoundWorkHint)
        // Find the newest surviving session in the same realm so bound schedules are never lost on delete.
        const sameRealmPeers = orderedSessions.filter((s) => {
          if (scopeKey(s.agent_id, s.id) === targetKey) return false
          if (!targetRealm) return true
          const r = matchSessionToRealm(s, availableRealms, realmSessionKeys, legacyBoundWorkHint)
          return r?.id === targetRealm.id
        })
        const fallbackSession = sameRealmPeers.length > 0 ? sameRealmPeers[sameRealmPeers.length - 1] : null
        let salvagedCount = 0
        if (fallbackSession && typeof api.migrateSessionSchedules === 'function') {
          try {
            const mig = await api.migrateSessionSchedules({
              from_agent_id: target.agent_id,
              from_session_id: target.id,
              to_agent_id: fallbackSession.agent_id,
              to_session_id: fallbackSession.id,
            })
            salvagedCount = mig?.migrated ?? 0
          } catch {
            // Non-blocking: still proceed with deleting the unwanted session
          }
        }

        await api.deleteSession(target.id, target.agent_id)
        useAstrorderStore.setState((state) => {
          const nextSessions = { ...state.sessions }
          delete nextSessions[targetKey]
          return { sessions: nextSessions }
        })
        if (localTailKey === targetKey) {
          setLocalTailKey(fallbackSession ? scopeKey(fallbackSession.agent_id, fallbackSession.id) : null)
        }
        // Keep concierge active session pointers in sync if the deleted session was sticky.
        if (typeof api.updateConciergeSettings === 'function') {
          const fallbackKey = fallbackSession ? scopeKey(fallbackSession.agent_id, fallbackSession.id) : ''
          const nextRealmMap: Record<string, string> = { ...(concierge.settings?.realm_session_keys || {}) }
          let needConciergeUpdate = false
          for (const [rid, skey] of Object.entries(nextRealmMap)) {
            if (skey === targetKey) {
              if (fallbackKey && targetRealm?.id === rid) {
                nextRealmMap[rid] = fallbackKey
              } else {
                delete nextRealmMap[rid]
              }
              needConciergeUpdate = true
            }
          }
          const stewardMatched = (concierge.steward_session_key || concierge.settings?.steward_session_key) === targetKey
          if (stewardMatched) needConciergeUpdate = true
          if (needConciergeUpdate) {
            void api
              .updateConciergeSettings({
                realm_session_keys: nextRealmMap,
                ...(stewardMatched ? { steward_session_key: fallbackKey } : {}),
              })
              .catch(() => {})
          }
        }
        void queryClient.invalidateQueries({ queryKey: ['astrorder', 'bootstrap'] })
        void queryClient.invalidateQueries({ queryKey: ['astrorder', 'concierge'] })
        void queryClient.invalidateQueries({ queryKey: ['astrorder', 'session-schedules'] })
        void queryClient.invalidateQueries({ queryKey: ['astrorder', 'schedules'] })
        notifications.show({
          color: 'teal',
          message:
            salvagedCount > 0
              ? `已删除会话，并将 ${salvagedCount} 个定时任务迁回上一会话`
              : '已删除该识海会话',
        })
      } catch (err) {
        notifications.show({ color: 'red', message: `删除会话失败：${errorText(err)}` })
      } finally {
        setDeletingSessionKey(null)
      }
    },
    [
      availableRealms,
      concierge.settings?.realm_session_keys,
      concierge.settings?.steward_session_key,
      concierge.steward_session_key,
      deletingSessionKey,
      legacyBoundWorkHint,
      localTailKey,
      orderedSessions,
      queryClient,
      realmSessionKeys,
    ],
  )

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

  const handleNoosphereChatIntent = useCallback(
    async (text: string, files: File[]): Promise<boolean> => {
      if (!noospherePluginEnabled || files.length > 0) return false
      const trimmed = text.trim()
      if (bypassIntentRef.current && bypassIntentRef.current === trimmed) {
        bypassIntentRef.current = ''
        return false
      }
      const intent = parseNoosphereChatIntent(trimmed)
      if (!intent) return false
      if (typeof api.getNoosphereSelf !== 'function' || typeof api.updateNoosphereSelf !== 'function') {
        return false
      }
      setIntentBusy(true)
      try {
        const self = await api.getNoosphereSelf()
        if (!self || self.generation <= 0) {
          setIntentBanner({
            kind: 'notice',
            tone: 'warn',
            title: '心室尚未启用',
            detail: '请先在识海页面打开「心室」完成初始化后再使用快捷惦记。',
            fallbackText: intent.raw,
          })
          return true
        }
        if (intent.kind === 'remember') {
          const realmId = selectedRealmId && self.realm_ids.includes(selectedRealmId) ? selectedRealmId : undefined
          await api.updateNoosphereSelf({
            action: 'remember',
            revision: self.revision,
            topic: intent.topic,
            hours: intent.hours,
            ...(realmId ? { realm_id: realmId } : {}),
          })
          void queryClient.invalidateQueries({ queryKey: ['astrorder', 'noosphere'] })
          const scopeName = realmId ? (self.sources[realmId] || '当前域') : '全局识海'
          const hoursLabel = intent.hours >= 168 ? '一周后' : intent.hours >= 72 ? '3 天后' : intent.hours >= 48 ? '后天' : intent.hours >= 24 ? '明天' : `${intent.hours} 小时后`
          setIntentBanner({
            kind: 'notice',
            tone: 'ok',
            title: `已记下惦记：${intent.topic}`,
            detail: `${scopeName} · 最早复看：${hoursLabel}（复看机会，不是定时提醒）`,
          })
          return true
        }
        if (intent.kind === 'snooze' || intent.kind === 'release') {
          const topics = self.activity?.topics ?? []
          const matches = matchSelfTopics(topics, intent.query, selectedRealmId)
          if (matches.length === 0) {
            setIntentBanner({
              kind: 'notice',
              tone: 'warn',
              title: `心室里未找到与「${intent.query}」匹配的惦记`,
              detail: '原话已保留，你可以一键发给当前对话。',
              fallbackText: intent.raw,
            })
            return true
          }
          if (matches.length > 1) {
            setIntentBanner({
              kind: 'pick_topic',
              action: intent.kind,
              hours: intent.kind === 'snooze' ? intent.hours : undefined,
              query: intent.query,
              revision: self.revision,
              candidates: matches,
              sources: self.sources,
            })
            return true
          }
          const target = matches[0]
          await api.updateNoosphereSelf(
            intent.kind === 'release'
              ? { action: 'release', revision: self.revision, topic_id: target.id }
              : { action: 'snooze', revision: self.revision, topic_id: target.id, hours: intent.hours },
          )
          void queryClient.invalidateQueries({ queryKey: ['astrorder', 'noosphere'] })
          setIntentBanner({
            kind: 'notice',
            tone: 'ok',
            title: intent.kind === 'release' ? `已放下话题：${target.title}` : `已搁置话题：${target.title}`,
            detail: intent.kind === 'release' ? '后续不再主动复看；30 天内可在心流「已经放下」里重拾。' : '已延后复看，稍后再想。',
          })
          return true
        }
        const books = self.books ?? []
        const matchedBooks = matchStudyBooks(books, intent.query)
        if (matchedBooks.length === 0) {
          setIntentBanner({
            kind: 'notice',
            tone: 'warn',
            title: intent.query ? `书房里未找到与「${intent.query}」相关的成果` : '书房里目前还没有可见成果',
            fallbackText: intent.raw,
          })
          return true
        }
        if (matchedBooks.length === 1) {
          setIntentBanner({ kind: 'book', book: matchedBooks[0] })
          return true
        }
        setIntentBanner({ kind: 'pick_book', query: intent.query, candidates: matchedBooks })
        return true
      } catch (err) {
        setIntentBanner({
          kind: 'notice',
          tone: 'warn',
          title: '心室操作未能完成',
          detail: err instanceof Error ? err.message : '请稍后重试',
          fallbackText: intent.raw,
        })
        return true
      } finally {
        setIntentBusy(false)
      }
    },
    [noospherePluginEnabled, queryClient, selectedRealmId],
  )

  const handlePickIntentTopic = useCallback(
    async (topic: NonNullable<import('../../api/client').NoosphereSelf['activity']>['topics'][number]) => {
      if (!intentBanner || intentBanner.kind !== 'pick_topic') return
      setIntentBusy(true)
      try {
        await api.updateNoosphereSelf(
          intentBanner.action === 'release'
            ? { action: 'release', revision: intentBanner.revision, topic_id: topic.id }
            : { action: 'snooze', revision: intentBanner.revision, topic_id: topic.id, hours: intentBanner.hours ?? 24 },
        )
        void queryClient.invalidateQueries({ queryKey: ['astrorder', 'noosphere'] })
        setIntentBanner({
          kind: 'notice',
          tone: 'ok',
          title: intentBanner.action === 'release' ? `已放下话题：${topic.title}` : `已搁置话题：${topic.title}`,
        })
      } catch (err) {
        setIntentBanner({
          kind: 'notice',
          tone: 'warn',
          title: '操作未完成，请重试',
          detail: err instanceof Error ? err.message : undefined,
        })
      } finally {
        setIntentBusy(false)
      }
    },
    [intentBanner, queryClient],
  )

  const handleFreshSend = useCallback(
    async (text: string, files: File[], modelChoice?: FreshModelChoice) => {
      if (await handleNoosphereChatIntent(text, files)) return
      if (!effectiveAgentId || creating) return
      setCreating(true)
      try {
        const settings = concierge.settings || ({} as ConciergeLiveState['settings'])
        const boundWorkspace = settings.bound_workspace || activeTailSession?.workspace || null
        const boundProjectId = extractBoundProjectId(settings.bound_project_key)
        const boundProjectName = settings.bound_project_name || activeTailSession?.project_name || '识海'

        const targetRealmId =
          selectedRealmId || effectiveFreshTargetRealmId || settings.active_realm_id || availableRealms[0]?.id || ''
        const targetRealm = targetRealmId ? availableRealms.find((r) => r.id === targetRealmId) || null : null
        let targetWorkspace = targetRealm?.managed_workspace?.trim() || ''
        if (targetRealm && typeof api.getNoosphereRealmWorkspace === 'function') {
          try {
            const wsRes = await api.getNoosphereRealmWorkspace(targetRealm.id, {
              connection_id: settings.bound_connection_id || effectiveAgent?.connection_id || undefined,
              hint_workspace: boundWorkspace || undefined,
            })
            if (wsRes?.workspace?.workspace) {
              targetWorkspace = wsRes.workspace.workspace.trim()
            }
          } catch {
            // Fall back to cached managed_workspace or boundWorkspace when endpoint is unavailable
          }
        }
        const usingManagedWorkspace = Boolean(targetWorkspace && isManagedNoosphereWorkspace(targetWorkspace))
        const finalWorkspace = usingManagedWorkspace ? targetWorkspace : boundWorkspace
        const finalProjectId = usingManagedWorkspace ? null : boundProjectId
        const finalProjectName = usingManagedWorkspace && targetRealm ? `识海 · ${targetRealm.name}` : boundProjectName

        // Capture previous session belonging to targetRealmId for automatic schedule migration
        let prevRealmSession: Session | null = null
        if (targetRealmId) {
          if (selectedRealmId === targetRealmId && activeTailSession) {
            prevRealmSession = activeTailSession
          } else if (
            activeTailSession &&
            matchSessionToRealm(activeTailSession, availableRealms, realmSessionKeys, legacyBoundWorkHint)?.id ===
              targetRealmId
          ) {
            prevRealmSession = activeTailSession
          } else {
            const mappedKey = (realmSessionKeys[targetRealmId] || '').trim()
            if (mappedKey) {
              prevRealmSession = orderedSessions.find((s) => scopeKey(s.agent_id, s.id) === mappedKey) || null
            }
            if (!prevRealmSession) {
              for (let i = orderedSessions.length - 1; i >= 0; i -= 1) {
                const candidate = orderedSessions[i]
                if (
                  matchSessionToRealm(candidate, availableRealms, realmSessionKeys, legacyBoundWorkHint)?.id ===
                  targetRealmId
                ) {
                  prevRealmSession = candidate
                  break
                }
              }
            }
          }
        } else if (activeTailSession) {
          prevRealmSession = activeTailSession
        }

        const created = await api.createSession({
          agent_id: effectiveAgentId,
          workspace: finalWorkspace,
          project_id: finalProjectId,
          project_name: finalProjectName,
          title: null,
          ...(modelChoice?.provider ? { provider: modelChoice.provider } : {}),
          ...(modelChoice?.model ? { model: modelChoice.model } : {}),
          ...(modelChoice?.effort ? { effort: modelChoice.effort } : {}),
          noosphere_realm_id: targetRealmId || 'auto',
          ...(prevRealmSession
            ? {
                migrate_schedules_from_agent_id: prevRealmSession.agent_id,
                migrate_schedules_from_session_id: prevRealmSession.id,
              }
            : {}),
        })

        void queryClient.invalidateQueries({ queryKey: ['astrorder', 'session-schedules'] })
        void queryClient.invalidateQueries({ queryKey: ['astrorder', 'schedules'] })
        if (created.migrated_schedules_count && created.migrated_schedules_count > 0) {
          notifications.show({
            color: 'teal',
            message: `已将 ${created.migrated_schedules_count} 个定时任务自动迁移至新对话`,
          })
        }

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
        const persistedRealmId =
          selectedRealmId ||
          (effectiveFreshTargetRealmId ? targetRealmId : usingManagedWorkspace ? targetRealmId : '')
        if (persistedRealmId) {
          setLocalRealmKeys((prev) => ({ ...prev, [persistedRealmId]: createdKey }))
        }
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
        // (and persist per-Realm session mapping when a specific Realm is selected)
        const titleHint = created.title?.trim() || text.trim().slice(0, 24) || finalProjectName
        void api
          .updateConciergeSettings({
            steward_session_key: createdKey,
            steward_session_title: titleHint,
            bound_agent_id: created.agent_id,
            ...(persistedRealmId
              ? { active_realm_id: persistedRealmId, realm_session_realm_id: persistedRealmId }
              : {}),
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
    [
      activeTailSession,
      availableRealms,
      concierge.settings,
      creating,
      effectiveAgent?.connection_id,
      effectiveAgentId,
      effectiveFreshTargetRealmId,
      handleNoosphereChatIntent,
      legacyBoundWorkHint,
      orderedSessions,
      queryClient,
      realmSessionKeys,
      selectedRealmId,
    ],
  )

  const handleLoadOlderTail = useCallback(() => resources.messages.fetchNextPage(), [resources.messages])
  const handleRetryTail = useCallback(() => {
    void resources.messages.refetch()
    void resources.commands.refetch()
  }, [resources.commands, resources.messages])

  const pendingDecisionCount = useMemo(() => {
    const items = preflightQuery.data?.items ?? []
    if (items.length > 0) {
      return items.filter((p) => p.status === 'pending' && p.execution_status !== 'failed').length
    }
    return preflightQuery.data?.pending_count ?? 0
  }, [preflightQuery.data?.items, preflightQuery.data?.pending_count])

  const showEmptyCanvas =
    historicalSessions.length === 0 &&
    !pendingNewSession &&
    (!activeTailSession ||
      (!resources.messages.isLoading && tailMessages.length === 0 && tailOutbox.length === 0))

  const handlePickStarterPrompt = useCallback(
    (prompt: string) => {
      window.dispatchEvent(
        new CustomEvent('astrorder:quote-to-composer', {
          detail: {
            agentId: activeTailSession?.agent_id,
            sessionId: activeTailSession?.id,
            text: prompt,
            freshMode: isFreshContextMode,
          },
        }),
      )
    },
    [activeTailSession?.agent_id, activeTailSession?.id, isFreshContextMode],
  )

  const memoryPulseCount = overview?.stats?.memory_count ?? overview?.memories?.length ?? 0
  const principlePulseCount = overview?.stats?.principle_count ?? overview?.principles?.length ?? 0

  const renderGlanceStrip = (
    <div className="nuh-glance-strip" data-testid="nuh-glance-strip" aria-label="识海速览">
      <button
        type="button"
        className="nuh-glance-pulse"
        onClick={() => navigateRoute(buildNoospherePath('codex'))}
        title="查看当前领域记忆与准则"
      >
        <span>{`${memoryPulseCount} 记忆 · ${principlePulseCount} 准则`}</span>
      </button>

      {pendingDecisionCount > 0 && (
        <button
          type="button"
          className="nuh-glance-pending"
          data-testid="nuh-glance-pending-decisions-pill"
          onClick={() => navigateRoute(buildNoospherePath('pulse'))}
          title="前往识海总览处理待判断事项"
        >
          <span className="nuh-glance-pending-dot" aria-hidden="true" />
          <span>待我判断 ({pendingDecisionCount})</span>
        </button>
      )}

      {crossRealmConflicts.length > 0 && (
        <Menu withinPortal hideDetached={false} position="bottom-start" offset={6} radius="md" shadow="md" width={280}>
          <Menu.Target>
            <button
              type="button"
              className="nuh-glance-conflict"
              data-testid="nuh-glance-conflict-pill"
              title={`${crossRealmConflicts[0].realm_name ? `[${crossRealmConflicts[0].realm_name}] ` : ''}${crossRealmConflicts[0].title}${crossRealmConflicts[0].date_label || crossRealmConflicts[0].scheduled_date ? ` · ${crossRealmConflicts[0].date_label || crossRealmConflicts[0].scheduled_date}` : ''}`}
            >
              <IconCalendarEvent size={12} aria-hidden="true" />
              <span>跨域日程提醒 ({crossRealmConflicts.length})</span>
            </button>
          </Menu.Target>
          <Menu.Dropdown>
            <Menu.Label>近 14 天跨域时间提醒</Menu.Label>
            {crossRealmConflicts.slice(0, 5).map((item, idx) => {
              const when = item.date_label || item.scheduled_date || ''
              const meta = [item.realm_name, when, item.time_range].filter(Boolean).join(' · ')
              return (
                <Menu.Item
                  key={`${item.source}-${item.realm_id || idx}-${item.title}`}
                  onClick={() => navigateRoute(buildNoospherePath('pulse', item.realm_id || ''))}
                >
                  <div className="nuh-conflict-item">
                    <div className="nuh-conflict-title">{item.title}</div>
                    {meta && <div className="nuh-conflict-meta">{meta}</div>}
                  </div>
                </Menu.Item>
              )
            })}
          </Menu.Dropdown>
        </Menu>
      )}

      <nav className="nuh-glance-links" aria-label="识海快捷视图">
        <button
          type="button"
          className="nuh-glance-link"
          onClick={() => navigateRoute(buildNoospherePath('pulse'))}
        >
          总览
        </button>
        <button
          type="button"
          className="nuh-glance-link"
          onClick={() => navigateRoute(buildNoospherePath('constellation'))}
        >
          脉络
        </button>
        <button
          type="button"
          className="nuh-glance-link"
          onClick={() => navigateRoute(buildNoospherePath('codex'))}
        >
          准则
        </button>
      </nav>
    </div>
  )

  const leadingContent = useMemo(() => {
    const showTailDivider =
      Boolean(activeTailSession) &&
      (historicalSessions.length > 0 || tailMessages.length > 0 || tailOutbox.length > 0)

    return (
      <>
        {mobile && renderGlanceStrip}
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
            realm={
              !selectedRealmId
                ? matchSessionToRealm(sess, availableRealms, realmSessionKeys, legacyBoundWorkHint)
                : null
            }
            onOpenSession={openSessionRoute}
            onDeleteSession={handleDeleteNoosphereSession}
            deletingSessionKey={deletingSessionKey}
            onImageClick={handleImageClick}
            onGalleryClick={handleGalleryClick}
          />
        ))}
        {showTailDivider && activeTailSession && (
          <SessionHairlineDivider
            session={activeTailSession}
            agent={tailAgent}
            realm={
              !selectedRealmId
                ? matchSessionToRealm(activeTailSession, availableRealms, realmSessionKeys, legacyBoundWorkHint)
                : null
            }
            onOpenSession={openSessionRoute}
            onDeleteSession={handleDeleteNoosphereSession}
            deleting={deletingSessionKey === scopeKey(activeTailSession.agent_id, activeTailSession.id)}
          />
        )}
        {showEmptyCanvas && (
          <div className="nuh-empty-state">
            <img src="/ui-icons/noosphere.webp" alt="" className="nuh-empty-icon" draggable={false} />
            <p className="nuh-empty-title">{selectedRealm ? `${selectedRealm.name} · 识海` : '识海'}</p>
            <div className="nuh-empty-starters" role="group" aria-label="建议话题">
              {starterPromptsForRealm(selectedRealm).map((prompt) => (
                <button
                  key={prompt}
                  type="button"
                  className="nuh-empty-starter-chip"
                  onClick={() => handlePickStarterPrompt(prompt)}
                >
                  {prompt}
                </button>
              ))}
            </div>
          </div>
        )}
      </>
    )
  }, [
    activeTailSession,
    agents,
    availableRealms,
    deletingSessionKey,
    handleDeleteNoosphereSession,
    handleGalleryClick,
    handleImageClick,
    handlePickStarterPrompt,
    hiddenSessionCount,
    historicalSessions,
    legacyBoundWorkHint,
    mobile,
    openSessionRoute,
    realmSessionKeys,
    renderGlanceStrip,
    selectedRealm,
    selectedRealmId,
    showEmptyCanvas,
    tailAgent,
    tailMessages.length,
    tailOutbox.length,
  ])

  const trailingContent = useMemo(() => {
    if (!activeTailSession || !isFreshContextMode) return null
    const pendingRealm = selectedRealm || effectiveFreshTargetRealm
    return (
      <div
        ref={pendingDividerRef}
        className="nuh-session-divider is-pending"
        data-testid="nuh-pending-divider"
      >
        <span className="nuh-divider-chip">
          <span className="nuh-pending-dot" aria-hidden="true" />
          <span>{pendingRealm ? `${pendingRealm.name} · 新对话` : '新对话'}</span>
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
  }, [activeTailSession, effectiveAgent, effectiveFreshTargetRealm, isFreshContextMode, selectedRealm])

  const headerTitle = '识海'

  // Lightweight pending proposal triage strip: aggregates across ALL realms when on 「全部」
  const pendingProposalsQuery = useQuery({
    queryKey: ['astrorder', 'noosphere', 'pending-proposals-home', selectedRealmId || 'all'],
    queryFn: () =>
      typeof api.listNoosphereProposals === 'function'
        ? api.listNoosphereProposals(selectedRealmId || undefined, 'pending')
        : Promise.resolve({ ok: true, items: [], total: 0 }),
    staleTime: 30_000,
    refetchInterval: 60_000,
  })
  const [proposalBarDismissed, setProposalBarDismissed] = useState(false)
  const [batchDismissingProposals, setBatchDismissingProposals] = useState(false)
  const [confirmDismissProposals, setConfirmDismissProposals] = useState(false)
  const pendingProposalItems = pendingProposalsQuery.data?.items ?? []
  const pendingProposalCount = pendingProposalItems.length
  const hasPendingProjectBinding = useMemo(
    () => pendingProposalItems.some((item) => item.kind === 'project_binding'),
    [pendingProposalItems],
  )

  // Resolve target realm for proposals when on 「全部」
  const dominantProposalRealmId = useMemo(() => {
    if (selectedRealmId) return selectedRealmId
    if (pendingProposalItems.length === 0) return ''
    const counts = new Map<string, number>()
    for (const item of pendingProposalItems) {
      const rid = (item.realm_id || '').trim()
      if (rid) counts.set(rid, (counts.get(rid) || 0) + 1)
    }
    let bestId = ''
    let bestCount = 0
    for (const [rid, cnt] of counts.entries()) {
      if (cnt > bestCount) {
        bestId = rid
        bestCount = cnt
      }
    }
    return bestId
  }, [pendingProposalItems, selectedRealmId])

  useEffect(() => {
    if (!confirmDismissProposals) return
    const timer = window.setTimeout(() => setConfirmDismissProposals(false), 4500)
    return () => window.clearTimeout(timer)
  }, [confirmDismissProposals])

  // Fallback scroll-edge fade indicators for browsers without CSS scroll-driven animations (e.g. older Safari)
  useEffect(() => {
    const scroller = realmTabsRef.current
    if (!scroller || typeof IntersectionObserver === 'undefined') return
    const supportsScrollTimeline =
      typeof CSS !== 'undefined' &&
      typeof CSS.supports === 'function' &&
      CSS.supports('animation-timeline', 'scroll()')
    if (supportsScrollTimeline) {
      scroller.classList.remove('more-start', 'more-end')
      return
    }
    const first = scroller.firstElementChild
    const last = scroller.lastElementChild
    if (!first || !last || first === last) {
      scroller.classList.remove('more-start', 'more-end')
      return
    }
    const observer = new IntersectionObserver(
      (entries) => {
        for (const { target, intersectionRatio } of entries) {
          scroller.classList.toggle(target === first ? 'more-start' : 'more-end', intersectionRatio < 1)
        }
      },
      { root: scroller, threshold: 1, rootMargin: '1px' },
    )
    observer.observe(first)
    observer.observe(last)
    return () => observer.disconnect()
  }, [availableRealms.length])

  const handleSelectRealm = useCallback((nextRealmId: string, tabEl?: HTMLButtonElement | null) => {
    setInboxTabActive(false)
    setInboxAutoOpenUnread(false)
    setSelectedRealmId(nextRealmId)
    setVisibleCount(INITIAL_VISIBLE_SESSIONS)
    setProposalBarDismissed(false)
    setConfirmDismissProposals(false)
    setPendingNewSession(false)
    setSelectedAgentId('')
    try {
      window.localStorage.setItem(NOOSPHERE_HOME_REALM_KEY, nextRealmId)
    } catch {
      // ignore storage errors
    }
    if (nextRealmId && typeof api.updateConciergeSettings === 'function') {
      void api.updateConciergeSettings({ active_realm_id: nextRealmId }).catch(() => {})
    }
    try {
      tabEl?.scrollIntoView?.({
        block: 'nearest',
        inline: 'nearest',
        container: 'nearest',
      } as ScrollIntoViewOptions)
    } catch {
      tabEl?.scrollIntoView?.({ block: 'nearest', inline: 'nearest' })
    }
  }, [])

  const handleOpenInboxTab = useCallback((autoOpenUnread = false, tabEl?: HTMLButtonElement | null) => {
    setInboxTabActive(true)
    setInboxAutoOpenUnread(autoOpenUnread)
    try {
      tabEl?.scrollIntoView?.({
        block: 'nearest',
        inline: 'nearest',
        container: 'nearest',
      } as ScrollIntoViewOptions)
    } catch {
      tabEl?.scrollIntoView?.({ block: 'nearest', inline: 'nearest' })
    }
  }, [])

  // Deliver queued triage prompt safely once realm switch settles (prevents cross-realm injection)
  useEffect(() => {
    const pending = pendingTriageRef.current
    if (!pending || selectedRealmId !== pending.realmId) return
    pendingTriageRef.current = null
    const frame = window.requestAnimationFrame(() => {
      window.dispatchEvent(
        new CustomEvent('astrorder:quote-to-composer', {
          detail: {
            agentId: activeTailSession?.agent_id,
            sessionId: activeTailSession?.id,
            text: pending.prompt,
            freshMode: isFreshContextMode,
          },
        }),
      )
    })
    return () => window.cancelAnimationFrame(frame)
  }, [activeTailSession?.agent_id, activeTailSession?.id, isFreshContextMode, selectedRealmId, triageDispatchTick])

  const handleAskAvatarTriageProposals = useCallback(() => {
    const targetRealmId = selectedRealmId || dominantProposalRealmId
    const targetRealmObj = targetRealmId ? availableRealms.find((r) => r.id === targetRealmId) || null : null
    const realmTitle = selectedRealm?.name || targetRealmObj?.name || '识海'
    const prompt = `请帮我梳理「${realmTitle}」当前待确认的 ${pendingProposalCount} 条识海记忆，剔除冗余后按清晰选项给我逐条确认建议。`

    // Cross-realm guard: on 「全部」, never inject a realm's triage prompt into a tail session from another realm
    if (!selectedRealmId && targetRealmId && activeTailSession) {
      const tailRealm = matchSessionToRealm(activeTailSession, availableRealms, realmSessionKeys, legacyBoundWorkHint)
      if (tailRealm?.id && tailRealm.id !== targetRealmId) {
        pendingTriageRef.current = { realmId: targetRealmId, prompt }
        handleSelectRealm(targetRealmId)
        setTriageDispatchTick((n) => n + 1)
        setProposalBarDismissed(true)
        return
      }
    }

    window.dispatchEvent(
      new CustomEvent('astrorder:quote-to-composer', {
        detail: {
          agentId: activeTailSession?.agent_id,
          sessionId: activeTailSession?.id,
          text: prompt,
          freshMode: isFreshContextMode,
        },
      }),
    )
    setProposalBarDismissed(true)
  }, [
    activeTailSession,
    availableRealms,
    dominantProposalRealmId,
    handleSelectRealm,
    isFreshContextMode,
    legacyBoundWorkHint,
    pendingProposalCount,
    realmSessionKeys,
    selectedRealm?.name,
    selectedRealmId,
  ])

  const handleDismissAllPendingProposals = useCallback(async () => {
    if (batchDismissingProposals || typeof api.batchResolveNoosphereProposals !== 'function') return
    if (!confirmDismissProposals) {
      setConfirmDismissProposals(true)
      return
    }
    setConfirmDismissProposals(false)
    setBatchDismissingProposals(true)
    try {
      const res = await api.batchResolveNoosphereProposals({
        ...(selectedRealmId ? { realm_id: selectedRealmId } : {}),
        all_pending: true,
        action: 'dismiss',
      })
      void queryClient.invalidateQueries({ queryKey: ['astrorder', 'noosphere'] })
      notifications.show({
        color: 'teal',
        message: `已略过 ${res.resolved} 条待确认记忆`,
      })
    } catch (err) {
      notifications.show({ color: 'red', message: errorText(err) })
    } finally {
      setBatchDismissingProposals(false)
    }
  }, [batchDismissingProposals, confirmDismissProposals, queryClient, selectedRealmId])

  const renderRealmTabs = (availableRealms.length > 0 || noospherePluginEnabled) && (
    <div
      ref={realmTabsRef}
      className="nuh-realm-tabs"
      role="tablist"
      aria-label="选择识海域对话"
      data-testid="nuh-realm-tabs"
    >
      <button
        type="button"
        role="tab"
        aria-selected={!inboxTabActive && selectedRealmId === ''}
        className={`nuh-realm-tab${!inboxTabActive && selectedRealmId === '' ? ' is-active' : ''}`}
        onClick={(e) => handleSelectRealm('', e.currentTarget)}
        data-testid="nuh-realm-tab-all"
      >
        全部
      </button>
      {noospherePluginEnabled && (
        <button
          type="button"
          role="tab"
          aria-selected={inboxTabActive}
          className={`nuh-realm-tab${inboxTabActive ? ' is-active' : ''}${!inboxTabActive && unreadSelfCount > 0 ? ' is-unread' : ''}`}
          onClick={(e) => handleOpenInboxTab(false, e.currentTarget)}
          data-testid="nuh-realm-tab-inbox"
        >
          <span>识海消息</span>
          {unreadSelfCount > 0 && <span className="nuh-tab-badge">{unreadSelfCount}</span>}
        </button>
      )}
      {availableRealms.map((realm) => {
        const isActive = !inboxTabActive && selectedRealmId === realm.id
        const hasSession = realmHasSessions.has(realm.id)
        const hasUnread = !isActive && unreadRealmIds.has(realm.id)
        return (
          <button
            key={realm.id}
            type="button"
            role="tab"
            aria-selected={isActive}
            className={`nuh-realm-tab${isActive ? ' is-active' : ''}${hasUnread ? ' is-unread' : ''}`}
            onClick={(e) => handleSelectRealm(realm.id, e.currentTarget)}
            data-testid={`nuh-realm-tab-${realm.id}`}
          >
            {hasSession && (
              <span
                className="nuh-realm-dot"
                style={{ background: realmAccentColor(realm.accent) }}
                aria-hidden="true"
              />
            )}
            <span>{realm.name}</span>
            {hasUnread && (
              <span
                className="status-dot status-unread nuh-realm-unread-dot"
                role="img"
                aria-label="有未读回复"
              />
            )}
          </button>
        )
      })}
    </div>
  )

  return (
    <div className={`chat-workbench nuh-workbench${mobile ? ' is-mobile' : ''}`} data-testid="noosphere-unified-home">
      <header className="nuh-header">
        {!mobile ? (
          <div className="nuh-header-left">
            <img src="/ui-icons/noosphere.webp" alt="" className="nuh-brand-icon" draggable={false} />
            <h1 className="nuh-brand-title">{headerTitle}</h1>
            {renderRealmTabs}
            {!inboxTabActive && tailBusy && <span className="nuh-busy-dot" aria-label="运行中" />}
          </div>
        ) : (
          renderRealmTabs && <div className="nuh-header-left">{renderRealmTabs}</div>
        )}
        <div className="nuh-header-actions">
          {!inboxTabActive && (
            <div className="nuh-header-actions-lead">
              <Menu withinPortal hideDetached={false} position="bottom-end" offset={6} radius="md" shadow="md" width={220}>
                <Menu.Target>
                  <button
                    type="button"
                    className={mobile ? 'nuh-icon-btn' : 'nuh-pill-btn'}
                    aria-label="切换引擎"
                    title={compactAgentLabel(effectiveAgent, readyAgents)}
                    disabled={readyAgents.length === 0}
                  >
                    <AgentBrandIcon kind={effectiveAgent?.kind} size={14} />
                    {!mobile && (
                      <>
                        <span className="nuh-agent-label">{compactAgentLabel(effectiveAgent, readyAgents)}</span>
                        <IconChevronDown size={12} aria-hidden="true" />
                      </>
                    )}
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
              {mobile && tailBusy && <span className="nuh-busy-dot" aria-label="运行中" />}
            </div>
          )}

          <div className="nuh-header-actions-tail">
            {!inboxTabActive && (
              <button
                type="button"
                className={mobile ? `nuh-icon-btn${pendingNewSession ? ' is-active' : ''}` : `nuh-pill-btn${pendingNewSession ? ' is-active' : ''}`}
                onClick={handleToggleNewSession}
                aria-label="新对话"
                aria-pressed={pendingNewSession}
                data-testid="nuh-new-session-btn"
              >
                <IconPlus size={14} />
                {!mobile && <span>新对话</span>}
              </button>
            )}

            {!inboxTabActive && !mobile && activeTailSession && (
              <div className="nuh-session-controls" role="group" aria-label="会话控制">
                <Tooltip label="搜索会话内容 (Ctrl+F)" position="bottom" openDelay={350}>
                  <button
                    type="button"
                    className="nuh-icon-btn"
                    aria-label="搜索会话内容"
                    data-testid="nuh-find-btn"
                    onClick={() => window.dispatchEvent(new CustomEvent('astrorder:open-transcript-find'))}
                  >
                    <SearchGlassIcon size={17} aria-hidden="true" />
                  </button>
                </Tooltip>

                <Tooltip label="会话详情" position="bottom" openDelay={350}>
                  <button
                    type="button"
                    className={`nuh-icon-btn chat-details-button${detailsOpened ? ' is-active' : ''}`}
                    aria-label="打开会话详情"
                    aria-expanded={detailsOpened}
                    data-testid="nuh-details-btn"
                    onClick={openDetails}
                  >
                    <SlidersHorizontalIcon size={18} aria-hidden="true" />
                  </button>
                </Tooltip>

                <Tooltip
                  label={
                    isOfficeMode
                      ? enabledScheduleCount > 0
                        ? `${enabledScheduleCount} 个定时任务运行中 · 产物`
                        : '定时任务 · 文档与产物'
                      : showSwarmPanel
                        ? sessionSwarm.data?.active
                          ? `${swarmPanelTerm}运行中 · 定时 · 产物`
                          : enabledScheduleCount > 0
                            ? `${swarmPanelTerm} · ${enabledScheduleCount} 个定时运行中 · 产物`
                            : `${swarmPanelTerm} · 定时 · 产物`
                        : enabledScheduleCount > 0
                          ? `${enabledScheduleCount} 个定时运行中 · 产物`
                          : '定时 · 产物'
                  }
                  position="bottom"
                  openDelay={350}
                >
                  <button
                    type="button"
                    className={`nuh-icon-btn chat-changes-toggle${!isOfficeMode && sessionSwarm.data?.active ? ' has-swarm-active' : enabledScheduleCount > 0 ? ' has-schedules-active' : ''}${changesOpened ? ' is-active' : ''}`}
                    aria-label={
                      changesOpened
                        ? showSwarmPanel
                          ? `收起 ${swarmPanelTerm}、定时与产物悬浮面板`
                          : '收起定时与产物悬浮面板'
                        : showSwarmPanel
                          ? `打开 ${swarmPanelTerm}、定时与产物悬浮面板`
                          : '打开定时与产物悬浮面板'
                    }
                    aria-expanded={changesOpened}
                    aria-controls="workspace-changes-panel"
                    data-testid="nuh-schedules-toggle"
                    onClick={toggleChanges}
                  >
                    <SquaresFourIcon size={18} weight={changesOpened ? 'duotone' : 'regular'} aria-hidden="true" />
                  </button>
                </Tooltip>

                <Tooltip label={showRightPanel ? '收起工作台侧边栏' : '展开工作台侧边栏'} position="bottom" openDelay={350}>
                  <button
                    type="button"
                    className={`nuh-icon-btn chat-sidecar-toggle${showRightPanel ? ' is-active' : ''}`}
                    aria-label={showRightPanel ? '收起工作台侧边栏' : '展开工作台侧边栏'}
                    aria-expanded={showRightPanel}
                    aria-controls="session-sidecar"
                    data-testid="nuh-sidecar-toggle"
                    onClick={toggleRightPanel}
                  >
                    <SidebarSimpleIcon size={18} mirrored weight={showRightPanel ? 'duotone' : 'regular'} aria-hidden="true" />
                  </button>
                </Tooltip>
              </div>
            )}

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

            <Menu withinPortal hideDetached={false} position="bottom-end" offset={6} radius="md" shadow="md" width={176}>
              <Menu.Target>
                <button type="button" className="nuh-icon-btn" aria-label="更多">
                  <IconDots size={16} />
                </button>
              </Menu.Target>
              <Menu.Dropdown>
                {mobile && activeTailSession && (
                  <Menu.Item
                    leftSection={<IconClock size={15} />}
                    rightSection={enabledScheduleCount > 0 ? <span className="nuh-menu-badge">{enabledScheduleCount}</span> : null}
                    onClick={toggleChanges}
                    data-testid="nuh-mobile-schedules-item"
                  >
                    定时任务
                  </Menu.Item>
                )}
                {availableRealms.length > 0 && (
                  <Menu.Item
                    leftSection={<IconFileText size={15} />}
                    onClick={() => setAgentsModalOpen(true)}
                    data-testid="nuh-open-agents-md-btn"
                  >
                    识海指引
                  </Menu.Item>
                )}
                <Menu.Item leftSection={<IconClock size={15} />} onClick={() => navigateRoute(buildNoospherePath('flow'))}>
                  查看心流
                </Menu.Item>
                <Menu.Item
                  leftSection={<IconSparkles size={15} />}
                  onClick={() => navigateRoute(buildNoospherePath())}
                >
                  进入识海
                </Menu.Item>
                {typeof window !== 'undefined' &&
                  Boolean(
                    (
                      window as unknown as {
                        astrorderDesktop?: { toggleQuickHUD?: (mode?: string) => Promise<void> }
                      }
                    ).astrorderDesktop?.toggleQuickHUD,
                  ) && (
                    <Menu.Item
                      leftSection={<IconSparkles size={15} />}
                      onClick={() => {
                        const desktop = (
                          window as unknown as {
                            astrorderDesktop?: { toggleQuickHUD?: (mode?: string) => Promise<void> }
                          }
                        ).astrorderDesktop
                        void desktop?.toggleQuickHUD?.('commands')
                      }}
                      data-testid="nuh-open-quick-hud-btn"
                    >
                      快捷指挥 HUD (Alt+Space)
                    </Menu.Item>
                  )}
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
        </div>
      </header>

      {!inboxTabActive && !mobile && renderGlanceStrip}

      {!inboxTabActive && unreadSelfCount > 0 && (
        <div className="nuh-self-banner" role="status" data-testid="nuh-self-unread-banner">
          <span className="nuh-self-banner-copy">
            <span className="nuh-self-banner-dot" aria-hidden="true" />
            <span>识海有 <strong>{unreadSelfCount}</strong> 条新来信</span>
          </span>
          <button
            type="button"
            className="nuh-self-banner-btn"
            onClick={() => handleOpenInboxTab(true)}
          >
            去查看 →
          </button>
        </div>
      )}

      {!inboxTabActive && pendingProposalCount > 0 && !proposalBarDismissed && (
        <div className="nuh-proposal-bar" role="status" data-testid="nuh-proposal-triage-bar">
          <span className="nuh-proposal-bar-dot" aria-hidden="true" />
          <span className="nuh-proposal-bar-text">
            识海有 <strong>{pendingProposalCount}</strong> 条{hasPendingProjectBinding ? '待确认记忆与项目归属' : '待确认记忆'}
          </span>
          <div className="nuh-proposal-bar-actions">
            <button
              type="button"
              className="nuh-proposal-bar-btn is-primary"
              onClick={handleAskAvatarTriageProposals}
            >
              请识海协助梳理
            </button>
            <button
              type="button"
              className={`nuh-proposal-bar-btn${confirmDismissProposals ? ' is-danger' : ''}`}
              disabled={batchDismissingProposals}
              onClick={() => void handleDismissAllPendingProposals()}
              data-testid="nuh-dismiss-all-proposals-btn"
            >
              {batchDismissingProposals
                ? '清理中…'
                : confirmDismissProposals
                  ? '确认全部略过'
                  : '全部略过'}
            </button>
            <button
              type="button"
              className="nuh-proposal-bar-btn"
              onClick={() => navigateRoute(buildNoospherePath('pulse', selectedRealmId || dominantProposalRealmId))}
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

      {inboxTabActive ? (
        <div className="nuh-inbox-pane" data-testid="nuh-self-inbox-pane">
          <SelfInboxWorkspace
            embedded
            autoOpenUnread={inboxAutoOpenUnread}
            unread={unreadSelfCount}
            onJumpToRealm={(rid) => handleSelectRealm(rid)}
            onOpenFlow={() => navigateRoute(buildNoospherePath('flow'))}
          />
        </div>
      ) : (
        <div
          ref={layoutRef}
          className={`chat-layout${showRightPanel ? ' has-details' : ''}`}
          style={{
            gridTemplateColumns: showRightPanel ? `minmax(0, 1fr) ${sidecarWidth}%` : undefined,
          }}
        >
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

          {intentBanner && (
            <SelfChatIntentCard
              state={intentBanner}
              busy={intentBusy}
              onPickTopic={(t) => void handlePickIntentTopic(t)}
              onPickBook={(book) => setIntentBanner({ kind: 'book', book })}
              onFallbackSend={(fallbackText) => {
                bypassIntentRef.current = fallbackText.trim()
                setIntentBanner(null)
                handlePickStarterPrompt(fallbackText)
              }}
              onClose={() => setIntentBanner(null)}
            />
          )}

          {isFreshContextMode ? (
            <NoosphereFreshComposer
              agent={effectiveAgent}
              probeSessionId={
                effectiveAgentId
                  ? (Object.values(sessions).find((s) => s.agent_id === effectiveAgentId && !s.archived) ||
                      Object.values(sessions).find((s) => s.agent_id === effectiveAgentId))?.id
                  : undefined
              }
              submitting={creating}
              autoFocusKey={focusTick}
              realms={availableRealms}
              showRealmPicker={selectedRealmId === ''}
              targetRealmId={effectiveFreshTargetRealmId}
              onTargetRealmChange={setFreshTargetRealmId}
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
                onInterceptSend={handleNoosphereChatIntent}
              />
            </SessionComposerGate>
          ) : null}
        </section>

        {hasInlineSidecar && activeTailSession && (
          <aside
            id="session-sidecar"
            className="desktop-details details-drawer sidecar-drawer"
            style={{ position: 'relative', width: '100%', padding: 0, display: showRightPanel ? 'block' : 'none' }}
          >
            <div
              className="sidecar-resizer"
              data-resizing={isResizing}
              onMouseDown={(e) => {
                e.preventDefault()
                setIsResizing(true)
              }}
              onDoubleClick={() => setSidecarWidth(50)}
              title="拖动调整对话与侧边栏宽度比例，双击复位为 50%"
            />
            {isResizing && (
              <div
                style={{
                  position: 'fixed',
                  top: 0,
                  left: 0,
                  right: 0,
                  bottom: 0,
                  zIndex: 9999,
                  cursor: 'col-resize',
                }}
              />
            )}
            <div style={{ display: sidecarOpen ? 'block' : 'none', height: '100%' }}>
              <ErrorBoundary fallbackTitle="侧边栏加载异常">
                <SidecarHost
                  session={activeTailSession}
                  agent={tailAgent}
                  commands={tailCommands}
                  messages={tailMessages}
                  approvals={tailApprovals}
                  onApproval={(approval, action) => void handleApproval(approval, action)}
                  onCloseSidecar={() => setSidecarOpen(false)}
                  isVisible={showRightPanel && sidecarOpen}
                />
              </ErrorBoundary>
            </div>
            {!sidecarOpen && detailsPinned && (
              <div className="pinned-session-details">
                <SessionDetails
                  session={activeTailSession}
                  agent={tailAgent}
                  commands={tailCommands}
                  messages={tailMessages}
                  approvals={tailApprovals}
                  onApproval={(approval, action) => void handleApproval(approval, action)}
                  mode="pinned"
                  onUnpin={() => setDetailsPinned(false)}
                  onClose={() => setDetailsPinned(false)}
                />
              </div>
            )}
          </aside>
        )}
      </div>
      )}

      {!inboxTabActive && changesOpened && activeTailSession && (
        <WorkspaceChangesPanel
          session={activeTailSession}
          agent={tailAgent}
          messages={tailMessages}
          swarm={sessionSwarm.data}
          swarmLoading={sessionSwarm.isPending}
          swarmFetching={sessionSwarm.isFetching}
          swarmError={sessionSwarm.error}
          onRefreshSwarm={() => void sessionSwarm.refetch()}
          schedules={sessionSchedules.data}
          schedulesLoading={sessionSchedules.isPending}
          schedulesError={sessionSchedules.error}
          onOpenSession={(aid, sid) => {
            closeChanges()
            const target = sessionsRef.current.find((item) => item.agent_id === aid && item.id === sid)
            if (target) {
              openSessionRoute(target)
            } else {
              navigateRoute(`/chat/${encodeURIComponent(sid)}?agent_id=${encodeURIComponent(aid)}`)
            }
          }}
          onClose={closeChanges}
        />
      )}

      {activeTailSession && (
        <Drawer.Root
          opened={detailsOpened}
          onClose={closeDetails}
          padding={0}
          className="session-inspector-drawer"
          position="right"
          size="min(92vw, 392px)"
        >
          <Drawer.Overlay />
          <Drawer.Content aria-label="会话详情">
            <Drawer.Body p={0}>
              <SessionDetails
                session={activeTailSession}
                agent={tailAgent}
                commands={tailCommands}
                messages={tailMessages}
                approvals={tailApprovals}
                onApproval={(approval, action) => void handleApproval(approval, action)}
                mode="drawer"
                onPin={!mobile ? () => { setDetailsPinned(true); closeDetails() } : undefined}
                onClose={closeDetails}
              />
            </Drawer.Body>
          </Drawer.Content>
        </Drawer.Root>
      )}

      {gallery && (
        <ImageLightbox
          images={gallery.images}
          index={gallery.index}
          onIndexChange={(nextIndex) => setGallery((prev) => (prev ? { ...prev, index: nextIndex } : null))}
          onClose={() => setGallery(null)}
        />
      )}

      {agentsModalOpen && availableRealms.length > 0 && (
        <RealmAgentsModal
          opened={agentsModalOpen}
          realms={availableRealms}
          initialRealmId={selectedRealmId || concierge.active_realm_id || availableRealms[0]?.id}
          connectionId={concierge.settings?.bound_connection_id || effectiveAgent?.connection_id || undefined}
          hintWorkspace={concierge.settings?.bound_workspace || undefined}
          onClose={() => setAgentsModalOpen(false)}
          onUpdated={() => {
            void queryClient.invalidateQueries({ queryKey: ['astrorder', 'noosphere'] })
          }}
        />
      )}

      <Modal
        opened={Boolean(fallbackModal) && !hasInlineSidecar}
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
