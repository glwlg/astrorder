import type { Agent, Command, Project, Session, SessionStatus, Task } from '../domain/types'
import { isEphemeralSession, scopeKey } from '../domain/semantics'
import { LIVE_ACTIVITY_MS, useAstrorderStore, type AstrorderStore } from '../state/store'

export type RailFilter = 'all' | 'running' | 'unread' | 'pinned' | 'recent' | 'archived'

export { LIVE_ACTIVITY_MS }

const EMPTY_SUBAGENT_STATUSES = new Map<string, 'running' | 'waiting_approval'>()
const subagentTaskStatusCache = new WeakMap<
  Record<string, Task>,
  Map<string, 'running' | 'waiting_approval'>
>()

/**
 * WeakMap-cached O(T) index of blocking subagent task states keyed by state.tasks.
 * Turns per-session activity checks from O(S * T) into O(1) lookups.
 */
export function getSubagentTaskStatuses(
  tasksMap: Record<string, Task> | undefined,
): Map<string, 'running' | 'waiting_approval'> {
  if (!tasksMap) return EMPTY_SUBAGENT_STATUSES
  const cached = subagentTaskStatusCache.get(tasksMap)
  if (cached) return cached
  const index = new Map<string, 'running' | 'waiting_approval'>()
  for (const task of Object.values(tasksMap)) {
    if (task.kind !== 'subagent' || task.progress?.blocking === false) continue
    const key = scopeKey(task.agent_id, task.session_id)
    if (task.status === 'waiting_approval') {
      index.set(key, 'waiting_approval')
    } else if (
      (task.status === 'running' || task.status === 'pending') &&
      index.get(key) !== 'waiting_approval'
    ) {
      index.set(key, 'running')
    }
  }
  subagentTaskStatusCache.set(tasksMap, index)
  return index
}

/**
 * Zustand selector returning only sessions with active subagent tasks or recent live activity.
 * Pair with `useShallow` so consumers skip re-renders when active session statuses are unchanged.
 */
export function selectLiveActivityStatuses(state: AstrorderStore): Record<string, SessionStatus> {
  const result: Record<string, SessionStatus> = {}
  const subagentStatuses = getSubagentTaskStatuses(state.tasks)
  for (const [key, status] of subagentStatuses) {
    result[key] = status
  }
  const now = Date.now()
  for (const [key, at] of Object.entries(state.liveActivityAt)) {
    if (!result[key] && now - at >= 0 && now - at < LIVE_ACTIVITY_MS) {
      result[key] = 'running'
    }
  }
  return result
}

export function sessionActivityStatus(
  session: Partial<Pick<Session, 'id' | 'agent_id' | 'status' | 'live'>>,
  _commandsMap?: Record<string, Command> | Command[],
): SessionStatus {
  if (session.status === 'error') return 'idle'
  if (session.status === 'running' || session.status === 'waiting_approval') {
    return session.status
  }
  if (session.agent_id && session.id) {
    try {
      const state = useAstrorderStore.getState()
      const key = scopeKey(session.agent_id, session.id)
      const subagentStatus = getSubagentTaskStatuses(state.tasks).get(key)
      if (subagentStatus) return subagentStatus

      const liveAt = state.liveActivityAt?.[key]
      if (typeof liveAt === 'number' && Date.now() - liveAt >= 0 && Date.now() - liveAt < LIVE_ACTIVITY_MS) {
        return 'running'
      }
    } catch {
      // fallback if store is not available
    }
  }
  return session.status || 'idle'
}

export function formatRelativeTime(isoString?: string): string {
  if (!isoString) return ''
  try {
    const d = new Date(isoString)
    const now = new Date()
    const diffMs = now.getTime() - d.getTime()
    if (diffMs < 0 || isNaN(diffMs)) {
      return isoString.slice(5, 10)
    }
    const diffSec = Math.floor(diffMs / 1000)
    if (diffSec < 60) return '刚刚'
    const diffMin = Math.floor(diffSec / 60)
    if (diffMin < 60) return `${diffMin}分钟前`
    const diffHours = Math.floor(diffMin / 60)
    if (diffHours < 24) return `${diffHours}小时前`
    const diffDays = Math.floor(diffHours / 24)
    if (diffDays === 1) return '昨天'
    if (diffDays < 7) return `${diffDays}天前`
    if (d.getFullYear() === now.getFullYear()) {
      const mm = String(d.getMonth() + 1).padStart(2, '0')
      const dd = String(d.getDate()).padStart(2, '0')
      return `${mm}-${dd}`
    }
    return `${d.getFullYear()}-${String(d.getMonth() + 1).padStart(2, '0')}-${String(d.getDate()).padStart(2, '0')}`
  } catch {
    return isoString.slice(0, 10)
  }
}

export interface ProjectGroup {
  key: string
  label: string
  remoteLabel?: string | null
  sessions: Session[]
  sessionCount: number
  latestUpdatedAt: string
  agentId?: string | null
  workspace?: string | null
}

type SessionDecorations = Session & {
  unread?: boolean
  pinned?: boolean
}

export function isManagedNoosphereWorkspace(workspace: string | null | undefined): boolean {
  if (!workspace) return false
  const normalized = workspace.trim().replaceAll('\\', '/')
  return /(^|\/)noosphere-realms(\/|$)/i.test(normalized)
}

function workspaceKey(value: string | null | undefined): string | null {
  if (!value) return null
  const windows = /^[a-zA-Z]:[\\/]/.test(value) || value.startsWith('\\\\') || value.startsWith('//')
  if (!windows) return value.replace(/\/+$/, '') || '/'
  let normalized = value.replaceAll('\\', '/')
  if (/^\/\/\?\/UNC\//i.test(normalized)) normalized = '//' + normalized.slice(8)
  else if (/^\/\/\?\/[a-zA-Z]:\//.test(normalized)) normalized = normalized.slice(4)
  return normalized.replace(/\/+$/, '').toLowerCase()
}

function sourceKey(
  sourceId: string | null | undefined,
  connectionId: string | null | undefined,
  agentId: string | null | undefined,
  agents: Record<string, Agent>,
): string {
  return sourceId || (agentId ? agents[agentId]?.source_id : undefined) || connectionId || (agentId ? agents[agentId]?.connection_id : undefined) || agentId || 'unknown-source'
}

function remoteLabel(
  sourceId: string | null | undefined,
  connectionId: string | null | undefined,
  agent: Agent | undefined,
): string | null {
  const isRemote = Boolean(connectionId || agent?.connection_id || sourceId?.startsWith('hermes-ssh-'))
  if (!isRemote) return null
  const name = agent?.name
    ?.trim()
    .replace(/^(?:Antigravity|Codex|Hermes|Grok|agy)\s*·\s*/i, '')
    .replace(/\s*·\s*(?:Codex|Hermes|Antigravity|Grok|agy)$/i, '')
  return name || connectionId || '远程'
}

function connectionScope(source: string, connectionId: string | null | undefined, agent: Agent | undefined): string {
  const connection = connectionId || agent?.connection_id
  if (connection) return `connection:${connection}`
  if (agent || source === 'local' || source === 'local-codex' || source === 'local-antigravity' || source === 'local-grok' || source.startsWith('local-hermes-') || source.startsWith('hermes-local-')) return 'connection:local'
  return `source:${source}`
}

const PLACEHOLDER_TITLES = new Set(['untitled', 'untitled session', 'astrorder 远程会话', '未命名', '未命名会话', 'new session', '新会话'])
const HEX_ID = /^[0-9a-f]{8,}$/i
const UUID = /^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/i
const HERMES_STAMP = /^\d{8}_\d{6}_[0-9a-f]+$/i

function isScheduledSession(session: Session): boolean {
  const title = session.title || ''
  return title.includes('每晚整理') || title.includes('OV 记忆') || title.startsWith('补发柳如烟')
}

function workspaceBasename(workspace: string | null | undefined): string {
  if (!workspace) return ''
  const normalized = workspace.replaceAll('\\', '/').replace(/\/+$/, '')
  return normalized.split('/').filter(Boolean).pop() || ''
}

export function isPlaceholderTitle(title: string | null | undefined): boolean {
  const value = (title || '').trim()
  if (!value) return true
  if (PLACEHOLDER_TITLES.has(value.toLowerCase())) return true
  return HEX_ID.test(value) || UUID.test(value) || HERMES_STAMP.test(value)
}

export function displaySessionTitle(session: Pick<Session, 'title' | 'workspace'> & Partial<Pick<Session, 'agent_id'>>): string {
  const title = (session.title || '').trim()
  if (!isPlaceholderTitle(title)) return title
  // A Hermes placeholder is not a project title; do not show the folder name as if it were the session name.
  if (session.agent_id?.includes('hermes')) return '未命名'
  return workspaceBasename(session.workspace) || '未命名'
}

export function resolveSessionDisplayTitle(
  sessions: Record<string, Session>,
  agentId: string | null | undefined,
  sessionId: string | null | undefined,
  fallback?: { title?: string | null; workspace?: string | null },
): string {
  const live = agentId && sessionId ? sessions[scopeKey(agentId, sessionId)] : undefined
  if (live) return displaySessionTitle(live)
  const raw = (fallback?.title || '').trim()
  if (raw && !isPlaceholderTitle(raw)) return raw
  if (fallback?.workspace) {
    return displaySessionTitle({
      title: raw,
      workspace: fallback.workspace,
      agent_id: agentId || undefined,
    })
  }
  return raw || sessionId || '未命名'
}

export function isPermanentlyHiddenRailSession(session: Session): boolean {
  if (session.native_kind === 'smoke') return true
  if (isEphemeralSession(session)) return true
  if (isScheduledSession(session)) return true
  const title = session.title || ''
  if (/native connector smoke/i.test(title) || title.includes('冒烟测试')) return true
  return false
}

export function isHiddenRailSession(session: Session): boolean {
  if (session.archived === true) return true
  return isPermanentlyHiddenRailSession(session)
}

export function isArchivedRailSession(session: Session): boolean {
  if (session.archived !== true) return false
  if (isPermanentlyHiddenRailSession(session)) return false
  if (isManagedNoosphereWorkspace(session.worktree_root_workspace || session.workspace)) return false
  return true
}

function sessionMatches(session: Session, query: string, filter: RailFilter): boolean {
  if (filter === 'archived') {
    if (session.archived !== true || isPermanentlyHiddenRailSession(session)) return false
  } else {
    if (isHiddenRailSession(session)) return false
  }
  const decorated = session as SessionDecorations
  const searchable = `${session.title} ${displaySessionTitle(session)} ${session.workspace || ''} ${session.project_name || ''}`.toLocaleLowerCase()
  if (query && !searchable.includes(query)) return false
  if (filter === 'archived') return true
  if (filter === 'running') return sessionActivityStatus(session) === 'running'
  if (filter === 'unread') return decorated.unread === true
  if (filter === 'pinned') return decorated.pinned === true
  if (filter === 'recent') { const age = Date.now() - Date.parse(session.updated_at); return Number.isFinite(age) && age >= 0 && age <= 86400000 }
  return true
}

export function buildProjectGroups(
  sessions: Session[],
  agents: Record<string, Agent>,
  projects: Project[] = [],
  query = '',
  filter: RailFilter = 'all',
  _pinnedProjects: string[] = [],
): ProjectGroup[] {
  const groups = new Map<string, ProjectGroup>()
  const workspaceToProject = new Map<string, string>()
  const nameToProject = new Map<string, string>()
  const projectAliases = new Map<string, string>()

  for (const catalogProject of projects) {
    if (isManagedNoosphereWorkspace(catalogProject.workspace)) continue
    const source = sourceKey(catalogProject.source_id, catalogProject.connection_id, catalogProject.agent_id, agents)
    const key = `project:${source}\u0000${catalogProject.project_id}`
    const catalogWs = workspaceKey(catalogProject.workspace)
    const workspaceScope = `${connectionScope(source, catalogProject.connection_id, agents[catalogProject.agent_id || ''])}\u0000${catalogWs}`
    const existingKey = catalogWs && catalogProject.project_id !== '__no_project__' ? workspaceToProject.get(workspaceScope) : undefined
    if (existingKey) {
      projectAliases.set(key, existingKey)
      const existing = groups.get(existingKey)!
      existing.sessionCount += Math.max(0, catalogProject.session_count)
      continue
    }
    groups.set(key, {
      key,
      label: catalogProject.project_name || catalogProject.workspace || '未标记项目',
      remoteLabel: remoteLabel(catalogProject.source_id, catalogProject.connection_id, agents[catalogProject.agent_id || '']),
      sessions: [],
      sessionCount: Math.max(0, catalogProject.session_count),
      latestUpdatedAt: catalogProject.updated_at || '',
      agentId: catalogProject.agent_id,
      workspace: catalogProject.workspace,
    })
    const ws = workspaceKey(catalogProject.workspace)
    if (ws && catalogProject.project_id !== '__no_project__') {
      workspaceToProject.set(`${connectionScope(source, catalogProject.connection_id, agents[catalogProject.agent_id || ''])}\u0000${ws}`, key)
    }
    const pname = (catalogProject.project_name || '').trim().toLowerCase()
    if (pname && catalogProject.project_id !== '__no_project__') {
      nameToProject.set(`${source}\u0000${pname}`, key)
    }
  }

  for (const session of sessions) {
    if (!sessionMatches(session, query, filter)) continue
    const effectiveProjectWorkspace = session.worktree_root_workspace || session.workspace
    if (isManagedNoosphereWorkspace(effectiveProjectWorkspace)) continue
    const source = sourceKey(session.source_id, session.connection_id, session.agent_id, agents)
    const pid = session.project_id
    const ws = workspaceKey(effectiveProjectWorkspace)
    const location = connectionScope(source, session.connection_id, agents[session.agent_id])
    const pname = (session.project_name || '').trim().toLowerCase()

    let key = `unmarked:${source}`
    const nativeKey = `project:${source}\u0000${pid}`
    if (pid && pid !== '__no_project__' && (groups.has(nativeKey) || projectAliases.has(nativeKey))) {
      key = projectAliases.get(nativeKey) || nativeKey
    } else if (ws) {
      // A real path takes precedence over a display name, which is not a unique identity.
      if (workspaceToProject.has(`${location}\u0000${ws}`)) {
        key = workspaceToProject.get(`${location}\u0000${ws}`)!
      } else {
        key = `workspace:${location}\u0000${ws}`
      }
    } else if (pname && nameToProject.has(`${source}\u0000${pname}`)) {
      key = nameToProject.get(`${source}\u0000${pname}`)!
    } else if (pid === '__no_project__' || pname === 'home') {
      const homeKey = `project:${source}\u0000__no_project__`
      if (groups.has(homeKey)) key = homeKey
    }

    const project = groups.get(key) || {
      key,
      label: session.project_name || effectiveProjectWorkspace || '未标记项目',
      remoteLabel: remoteLabel(session.source_id, session.connection_id, agents[session.agent_id]),
      sessions: [] as Session[],
      sessionCount: 0,
      latestUpdatedAt: session.updated_at,
      agentId: session.agent_id,
      workspace: effectiveProjectWorkspace,
    }
    if (!project.agentId) project.agentId = session.agent_id
    if (!project.workspace) project.workspace = effectiveProjectWorkspace
    if (project.label === effectiveProjectWorkspace && session.project_name) project.label = session.project_name
    if (!project.remoteLabel) project.remoteLabel = remoteLabel(session.source_id, session.connection_id, agents[session.agent_id])
    project.sessions.push(session)
    project.sessionCount = Math.max(project.sessionCount, project.sessions.length)
    if (session.updated_at > project.latestUpdatedAt) project.latestUpdatedAt = session.updated_at
    groups.set(key, project)
  }

  return [...groups.values()]
    .filter((project) => {
      if (filter !== 'all') return project.sessions.length > 0
      if (query) return project.sessions.length > 0 || project.label.toLowerCase().includes(query)
      return true
    })
    .map((project) => ({
      ...project,
      sessions: project.sessions,
      sessionCount: filter === 'all' ? project.sessionCount : project.sessions.length,
    }))
    .sort((a, b) => a.label.localeCompare(b.label, 'zh-CN', { sensitivity: 'base', numeric: true }) || a.key.localeCompare(b.key))
}
