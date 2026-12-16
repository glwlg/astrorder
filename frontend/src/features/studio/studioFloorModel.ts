import { displaySessionTitle, isHiddenRailSession } from '../../components/sessionRailModel'
import { scopeKey } from '../../domain/semantics'
import { buildSwarmTopology } from '../../domain/swarmTopology'
import type {
  Agent,
  Approval,
  Session,
  SessionSwarm,
  SessionSwarmMember,
  Task,
} from '../../domain/types'
import {
  ALL_LIVE2D_CHARACTER_IDS,
  type Live2DCharacterId,
  type Live2DMascotState,
} from '../chat/Live2DMascotRig'

export type StudioFilterMode = 'active_priority' | 'working_only' | 'all_unarchived'
export type StudioActorState = 'working' | 'approval' | 'idle' | 'error' | 'done'
export type StudioActorKind = 'session' | 'subagent' | 'delegation' | 'swarm'

export interface StudioActor {
  id: string
  skinKey: string
  kind: StudioActorKind
  state: StudioActorState
  spriteState: Live2DMascotState
  name: string
  roleLabel: string
  agentId: string
  agentKind: string
  agentLabel: string
  sessionId?: string
  conversationId?: string
  parentKey?: string | null
  parentName?: string
  projectKey: string
  projectLabel: string
  workspaceTag?: string
  model?: string
  summary?: string
  updatedAt?: string
  updatedAtMs: number
  taskId?: string
  inCatalog: boolean
  characterId: Live2DCharacterId
  pendingApprovals: Approval[]
  children: StudioActor[]
}

export interface StudioProjectIsland {
  projectKey: string
  projectLabel: string
  workspace?: string
  desks: StudioActor[]
  workingCount: number
  approvalCount: number
  subagentCount: number
  latestUpdatedMs: number
}

export interface StudioProjectOption {
  key: string
  label: string
  count: number
  workingCount: number
  approvalCount: number
}

export interface StudioFloorModel {
  islands: StudioProjectIsland[]
  loungeActors: StudioActor[]
  allActorsById: Record<string, StudioActor>
  projects: StudioProjectOption[]
  counts: {
    working: number
    approval: number
    subagents: number
    lounge: number
    visibleTotal: number
    totalUnarchived: number
  }
}

export interface BuildStudioFloorInput {
  sessions: readonly Session[]
  agents: Record<string, Agent>
  tasks: readonly Task[]
  approvals: readonly Approval[]
  swarmsBySessionKey?: Record<string, SessionSwarm | undefined>
  skinOverrides?: Record<string, Live2DCharacterId>
  filter?: StudioFilterMode
  projectFilter?: string | null
  searchQuery?: string
  loungeEnabled?: boolean
  nowMs?: number
}

export const STUDIO_SKIN_STORAGE_KEY = 'astrorder:collab-stage-skins'
export const STUDIO_PAUSED_STORAGE_KEY = 'astrorder:collab-stage-paused'
export const MAX_LIVE2D_RIG_BUDGET = 24

const ACTIVE_PRIORITY_WINDOW_MS = 24 * 60 * 60 * 1000
const RECENT_DESK_WINDOW_MS = 30 * 60 * 1000
const RECENT_EPHEMERAL_SUBAGENT_MS = 12 * 60 * 60 * 1000
const RECENT_FINISHED_SUBAGENT_TASK_MS = 30 * 60 * 1000

const STATE_PRIORITY: Record<StudioActorState, number> = {
  approval: 0,
  working: 1,
  error: 2,
  idle: 3,
  done: 4,
}

function isStudioEphemeral(session: Pick<Session, 'ephemeral' | 'title'>): boolean {
  return Boolean(session.ephemeral) || session.title === '[侧边聊天]'
}

export function isLive2DCharacterId(val: unknown): val is Live2DCharacterId {
  return typeof val === 'string' && (ALL_LIVE2D_CHARACTER_IDS as readonly string[]).includes(val)
}

export function readStudioSkinOverrides(): Record<string, Live2DCharacterId> {
  if (typeof localStorage === 'undefined') return {}
  try {
    const raw = localStorage.getItem(STUDIO_SKIN_STORAGE_KEY)
    if (!raw) return {}
    const parsed = JSON.parse(raw)
    if (!parsed || typeof parsed !== 'object') return {}
    const out: Record<string, Live2DCharacterId> = {}
    for (const [k, v] of Object.entries(parsed)) {
      if (isLive2DCharacterId(v)) out[k] = v
    }
    return out
  } catch {
    return {}
  }
}

export function writeStudioSkinOverrides(skins: Record<string, Live2DCharacterId>): void {
  if (typeof localStorage === 'undefined') return
  try {
    localStorage.setItem(STUDIO_SKIN_STORAGE_KEY, JSON.stringify(skins))
  } catch {
    // ignore storage quota errors
  }
}

export function readStudioPaused(): boolean {
  if (typeof localStorage === 'undefined') return false
  try {
    return localStorage.getItem(STUDIO_PAUSED_STORAGE_KEY) === '1'
  } catch {
    return false
  }
}

export function writeStudioPaused(paused: boolean): void {
  if (typeof localStorage === 'undefined') return
  try {
    localStorage.setItem(STUDIO_PAUSED_STORAGE_KEY, paused ? '1' : '0')
  } catch {
    // ignore storage quota errors
  }
}

export function parseTimestampMs(raw?: string | null): number {
  if (!raw) return 0
  const trimmed = raw.trim()
  if (!trimmed) return 0
  // Handle both ISO-8601 and SQLite space-separated UTC timestamps
  const normalized = /^\d{4}-\d{2}-\d{2} \d{2}:\d{2}:\d{2}/.test(trimmed)
    ? `${trimmed.replace(' ', 'T')}Z`
    : trimmed
  const ms = Date.parse(normalized)
  return Number.isFinite(ms) ? ms : 0
}

function normalizeWorkspacePath(raw?: string | null): string {
  const s = (raw || '').trim().replaceAll('\\', '/').replace(/\/+$/, '')
  if (!s) return ''
  if (s.length >= 2 && s[1] === ':') return s.toLowerCase()
  return s
}

function basenameOfPath(raw?: string | null): string {
  const norm = (raw || '').trim().replaceAll('\\', '/').replace(/\/+$/, '')
  if (!norm) return ''
  const idx = norm.lastIndexOf('/')
  return idx >= 0 ? norm.slice(idx + 1) : norm
}

function resolveProjectInfo(session: Session): { key: string; label: string; workspace?: string } {
  const rootWs = session.worktree_root_workspace || session.workspace || ''
  const normWs = normalizeWorkspacePath(rootWs)
  const explicitName = (session.project_name || '').trim()
  const baseName = basenameOfPath(rootWs)
  if (explicitName) {
    return {
      key: normWs || `proj:${explicitName.toLowerCase()}`,
      label: explicitName,
      workspace: rootWs || undefined,
    }
  }
  if (normWs) {
    return {
      key: normWs,
      label: baseName || normWs,
      workspace: rootWs || undefined,
    }
  }
  return {
    key: 'general',
    label: '自由工位',
  }
}

function resolveAgentKind(agentId: string | undefined, agents: Record<string, Agent>, fallback?: string): string {
  if (agentId && agents[agentId]?.kind) return agents[agentId].kind
  if (fallback) return fallback
  const id = (agentId || '').toLowerCase()
  if (id.includes('codex')) return 'codex'
  if (id.includes('hermes')) return 'hermes'
  if (id.includes('grok')) return 'grok'
  if (id.includes('antigravity') || id.includes('agy')) return 'antigravity'
  return 'agent'
}

export function formatStudioAgentLabel(kind?: string): string {
  const k = (kind || '').toLowerCase()
  if (k === 'antigravity' || k === 'antigravity-ssh') return 'Antigravity'
  if (k === 'codex') return 'Codex'
  if (k === 'hermes') return 'Hermes'
  if (k === 'grok') return 'Grok Build'
  if (!k || k === 'agent') return 'Agent'
  return k.charAt(0).toUpperCase() + k.slice(1)
}

function shortModel(model?: string | null): string | undefined {
  if (!model) return undefined
  const trimmed = model.trim()
  if (!trimmed) return undefined
  const parts = trimmed.split('/')
  return parts[parts.length - 1] || trimmed
}

function cleanSnippet(raw?: string | null, max = 92): string | undefined {
  if (!raw) return undefined
  const flat = raw.replace(/```[\s\S]*?```/g, ' ').replace(/\s+/g, ' ').trim()
  if (!flat) return undefined
  return flat.length > max ? `${flat.slice(0, max - 1).trimEnd()}…` : flat
}

function hashIndex(seed: string, length: number): number {
  let h = 0
  for (let i = 0; i < seed.length; i++) {
    h = (h * 31 + seed.charCodeAt(i)) | 0
  }
  return Math.abs(h) % Math.max(1, length)
}

function preferredRoleSkin(name: string, roleLabel: string): Live2DCharacterId | null {
  const hint = `${roleLabel} ${name}`
  if (/image|design|ui|art|css|stitch|video|blender|3d|生图|设计|美工|视频|剧场|画/i.test(hint)) {
    return 'stella_classic'
  }
  if (/research|explore|search|scout|investigat|调研|检索|分析|侦察/i.test(hint)) {
    return 'sora'
  }
  if (/review|audit|doc|plan|write|digest|meeting|审查|文档|复盘|写作|会议/i.test(hint)) {
    return 'mochi'
  }
  if (/build|test|code|fix|debug|dev|backend|frontend|runner|monitor|watch|guard|ci|ops|deploy|alert|编译|测试|开发|工程|单测|巡检|监控|部署|值守/i.test(hint)) {
    return 'kuro'
  }
  return null
}

export function resolveStudioCharacterId(
  id: string,
  skinKey: string,
  agentKind: string,
  name: string,
  roleLabel: string,
  overrides: Record<string, Live2DCharacterId>,
  usedInGroup?: Set<Live2DCharacterId>,
): Live2DCharacterId {
  const explicit =
    overrides[skinKey] ||
    overrides[id] ||
    overrides[`coord:${skinKey}`]
  if (explicit) {
    usedInGroup?.add(explicit)
    return explicit
  }
  const roleHint = preferredRoleSkin(name, roleLabel)
  if (roleHint && (!usedInGroup || !usedInGroup.has(roleHint))) {
    usedInGroup?.add(roleHint)
    return roleHint
  }
  const k = agentKind.toLowerCase()
  const base: Live2DCharacterId =
    k === 'antigravity' || k === 'antigravity-ssh' || k.includes('agy')
      ? 'stella'
      : k === 'codex'
        ? 'kuro'
        : k === 'hermes'
          ? 'sora'
          : 'mochi'
  if (!usedInGroup || !usedInGroup.has(base)) {
    usedInGroup?.add(base)
    return base
  }
  const pool = ALL_LIVE2D_CHARACTER_IDS.filter((c) => !usedInGroup.has(c))
  const picked = pool.length > 0
    ? pool[hashIndex(skinKey || id, pool.length)]
    : ALL_LIVE2D_CHARACTER_IDS[hashIndex(skinKey || id, ALL_LIVE2D_CHARACTER_IDS.length)]
  usedInGroup.add(picked)
  return picked
}

function mapSessionState(status: Session['status'], hasPendingApprovals: boolean): StudioActorState {
  if (hasPendingApprovals || status === 'waiting_approval') return 'approval'
  if (status === 'running') return 'working'
  if (status === 'error') return 'error'
  return 'idle'
}

function mapTaskState(status: Task['status']): StudioActorState {
  if (status === 'waiting_approval') return 'approval'
  if (status === 'running' || status === 'pending') return 'working'
  if (status === 'failed' || status === 'cancelled') return 'error'
  if (status === 'completed') return 'done'
  return 'idle'
}

function mapSwarmMemberState(state: SessionSwarmMember['state']): StudioActorState {
  if (state === 'working') return 'working'
  if (state === 'waiting') return 'idle'
  return 'done'
}

export function stateToSpriteState(state: StudioActorState): Live2DMascotState {
  if (state === 'approval') return 'approval'
  if (state === 'working') return 'working'
  if (state === 'done') return 'happy'
  return 'idle'
}

function firstString(...values: unknown[]): string | undefined {
  for (const v of values) {
    if (typeof v === 'string' && v.trim()) return v.trim()
  }
  return undefined
}

function asRecord(val: unknown): Record<string, unknown> {
  return val && typeof val === 'object' && !Array.isArray(val)
    ? (val as Record<string, unknown>)
    : {}
}

function matchesSearch(actor: StudioActor, q: string): boolean {
  if (!q) return true
  const hay = [
    actor.name,
    actor.roleLabel,
    actor.projectLabel,
    actor.agentLabel,
    actor.workspaceTag || '',
    actor.summary || '',
  ]
    .join(' ')
    .toLowerCase()
  if (hay.includes(q)) return true
  return actor.children.some((child) => matchesSearch(child, q))
}

export function buildStudioFloorModel({
  sessions,
  agents,
  tasks,
  approvals,
  swarmsBySessionKey = {},
  skinOverrides = {},
  filter = 'active_priority',
  projectFilter = null,
  searchQuery = '',
  loungeEnabled = true,
  nowMs = Date.now(),
}: BuildStudioFloorInput): StudioFloorModel {
  const unarchivedSessions = sessions.filter((s) => !s.archived)
  const primarySessions = unarchivedSessions.filter((s) => !isHiddenRailSession(s))

  const sessionByKey = new Map<string, Session>()
  const sessionById = new Map<string, Session>()
  for (const s of unarchivedSessions) {
    sessionByKey.set(scopeKey(s.agent_id, s.id), s)
    if (!sessionById.has(s.id)) sessionById.set(s.id, s)
  }

  // Group pending approvals by agent::session
  const pendingApprovalsByKey = new Map<string, Approval[]>()
  for (const ap of approvals) {
    if (ap.state !== 'pending' || !ap.agent_id || !ap.session_id) continue
    const key = scopeKey(ap.agent_id, ap.session_id)
    const list = pendingApprovalsByKey.get(key) || []
    list.push(ap)
    pendingApprovalsByKey.set(key, list)
  }

  // Build explicit delegation topology across primary sessions
  const topology = buildSwarmTopology(primarySessions)
  const delegatedChildKeys = new Set<string>()
  const nativeChildKeys = new Set<string>()
  for (const [childKey] of topology.parentMap.entries()) {
    delegatedChildKeys.add(childKey)
  }

  // Identify native child sessions (including active ephemeral subagents)
  const childrenByParentKey = new Map<string, Session[]>()
  for (const s of unarchivedSessions) {
    const key = scopeKey(s.agent_id, s.id)
    const parentSid = s.parent_session_id
    if (!parentSid) continue
    const parentAid = s.parent_agent_id || s.agent_id
    let parentKey = scopeKey(parentAid, parentSid)
    if (!sessionByKey.has(parentKey)) {
      const parentById = sessionById.get(parentSid)
      if (!parentById) continue
      parentKey = scopeKey(parentById.agent_id, parentById.id)
    }
    if (parentKey === key) continue
    const updatedMs = parseTimestampMs(s.updated_at)
    const isEphemeral = isStudioEphemeral(s)
    const isActive = s.status === 'running' || s.status === 'waiting_approval' || pendingApprovalsByKey.has(key)
    // Skip stale historical ephemeral subagents so the desk stays crisp
    if (isEphemeral && !isActive && nowMs - updatedMs > RECENT_EPHEMERAL_SUBAGENT_MS) {
      continue
    }
    if (isEphemeral && isActive && nowMs - updatedMs > ACTIVE_PRIORITY_WINDOW_MS) {
      continue
    }
    const list = childrenByParentKey.get(parentKey) || []
    list.push(s)
    childrenByParentKey.set(parentKey, list)
    if (!isEphemeral) {
      nativeChildKeys.add(key)
    }
  }

  // Index subagent tasks by parent session key
  const subagentTasksByParentKey = new Map<string, Task[]>()
  for (const task of tasks) {
    if (task.kind !== 'subagent') continue
    const state = mapTaskState(task.status)
    const updatedMs = parseTimestampMs(task.updated_at || task.created_at)
    const isActive = state === 'working' || state === 'approval'
    if (!isActive && nowMs - updatedMs > RECENT_FINISHED_SUBAGENT_TASK_MS) {
      continue
    }
    const pKey = scopeKey(task.agent_id, task.session_id)
    const list = subagentTasksByParentKey.get(pKey) || []
    list.push(task)
    subagentTasksByParentKey.set(pKey, list)
  }

  // Build top-level StudioActor records (non-delegated, non-child primary sessions)
  const topLevelActors: StudioActor[] = []
  const allActorsById: Record<string, StudioActor> = {}

  const makePrimaryActor = (
    s: Session,
    kind: StudioActorKind,
    roleLabel: string,
    parentKey: string | null,
    parentName: string | undefined,
    usedSkins: Set<Live2DCharacterId>,
  ): StudioActor => {
    const key = scopeKey(s.agent_id, s.id)
    const project = resolveProjectInfo(s)
    const agentKind = resolveAgentKind(s.agent_id, agents)
    const pending = pendingApprovalsByKey.get(key) || []
    const state = mapSessionState(s.status, pending.length > 0)
    const name = displaySessionTitle(s)
    const actorId = kind === 'session' ? `session:${key}` : `${kind}:${key}`
    const updatedAtMs = parseTimestampMs(s.updated_at)
    const firstApproval = pending[0]
    const summary = firstApproval
      ? cleanSnippet(firstApproval.title || firstApproval.detail)
      : undefined
    const characterId = resolveStudioCharacterId(
      actorId,
      key,
      agentKind,
      name,
      roleLabel,
      skinOverrides,
      usedSkins,
    )
    const actor: StudioActor = {
      id: actorId,
      skinKey: key,
      kind,
      state,
      spriteState: stateToSpriteState(state),
      name,
      roleLabel,
      agentId: s.agent_id,
      agentKind,
      agentLabel: formatStudioAgentLabel(agentKind),
      sessionId: s.id,
      conversationId: s.source_session_id || s.id,
      parentKey,
      parentName,
      projectKey: project.key,
      projectLabel: project.label,
      workspaceTag: s.worktree_branch || undefined,
      model: shortModel(s.selected_model),
      summary,
      updatedAt: s.updated_at,
      updatedAtMs,
      inCatalog: !isStudioEphemeral(s),
      characterId,
      pendingApprovals: pending,
      children: [],
    }
    return actor
  }

  const buildChildrenForSession = (
    parentSession: Session,
    parentActor: StudioActor,
    usedSkins: Set<Live2DCharacterId>,
    visitedKeys: Set<string>,
  ): StudioActor[] => {
    const parentKey = scopeKey(parentSession.agent_id, parentSession.id)
    const children: StudioActor[] = []
    const seenChildIds = new Set<string>()

    // 1. Delegated child sessions from swarmTopology
    const delegatedKeys = topology.childrenMap.get(parentKey) || []
    for (const cKey of delegatedKeys) {
      if (visitedKeys.has(cKey)) continue
      const childSession = sessionByKey.get(cKey)
      if (!childSession) continue
      visitedKeys.add(cKey)
      seenChildIds.add(childSession.id)
      const childActor = makePrimaryActor(
        childSession,
        'delegation',
        '跨代理委派',
        parentKey,
        parentActor.name,
        usedSkins,
      )
      // Flatten grandchildren into the same squad for clear desk visibility
      const grandChildren = buildChildrenForSession(childSession, childActor, usedSkins, visitedKeys)
      children.push(childActor, ...grandChildren)
    }

    // 2. Native child sessions (Codex/Hermes/Antigravity parent_session_id)
    const nativeKids = childrenByParentKey.get(parentKey) || []
    for (const childSession of nativeKids) {
      const cKey = scopeKey(childSession.agent_id, childSession.id)
      if (visitedKeys.has(cKey) || seenChildIds.has(childSession.id)) continue
      visitedKeys.add(cKey)
      seenChildIds.add(childSession.id)
      const role = childSession.native_kind === 'subagent' ? '子代理' : '子会话'
      const childActor = makePrimaryActor(
        childSession,
        'subagent',
        role,
        parentKey,
        parentActor.name,
        usedSkins,
      )
      children.push(childActor)
    }

    // 3. Live Antigravity Swarm & Subagent members (from polled swarm endpoint)
    const swarm = swarmsBySessionKey[parentKey]
    if (swarm?.active && Array.isArray(swarm.members)) {
      for (let i = 0; i < swarm.members.length; i++) {
        const member = swarm.members[i]
        if (member.is_coordinator || member.state === 'killed') continue
        const convId = member.conversation_id || ''
        if (convId && seenChildIds.has(convId)) continue
        const matched = convId ? sessionById.get(convId) : undefined
        const matchedKey = matched ? scopeKey(matched.agent_id, matched.id) : ''
        if (matchedKey && visitedKeys.has(matchedKey)) continue
        if (convId) seenChildIds.add(convId)
        if (matchedKey) visitedKeys.add(matchedKey)

        const memberAgentId = member.agent_id || matched?.agent_id || parentSession.agent_id
        const memberKind = resolveAgentKind(memberAgentId, agents, parentActor.agentKind)
        const pending = matchedKey ? pendingApprovalsByKey.get(matchedKey) || [] : []
        const rawState = pending.length > 0 ? 'approval' : mapSwarmMemberState(member.state)
        const name = member.name || member.title || `Worker ${i + 1}`
        const roleLabel = member.role || (swarm.kind === 'subagents' ? '子代理' : 'Swarm Worker')
        const actorId = `swarm:${convId || `${parentKey}:${member.name}:${i}`}`
        const skinKey = matchedKey || actorId
        const characterId = resolveStudioCharacterId(
          actorId,
          skinKey,
          memberKind,
          name,
          roleLabel,
          skinOverrides,
          usedSkins,
        )
        children.push({
          id: actorId,
          skinKey,
          kind: swarm.kind === 'subagents' ? 'subagent' : 'swarm',
          state: rawState,
          spriteState: stateToSpriteState(rawState),
          name,
          roleLabel,
          agentId: memberAgentId,
          agentKind: memberKind,
          agentLabel: formatStudioAgentLabel(memberKind),
          sessionId: matched?.id || (member.in_catalog ? convId : undefined),
          conversationId: convId || undefined,
          parentKey,
          parentName: parentActor.name,
          projectKey: parentActor.projectKey,
          projectLabel: parentActor.projectLabel,
          workspaceTag: member.workspace_mode === 'share'
            ? '独立副本'
            : member.workspace_mode === 'branch'
              ? '独立克隆'
              : matched?.worktree_branch || undefined,
          model: shortModel(member.model || matched?.selected_model),
          summary: cleanSnippet(member.last_message || member.brief || member.title),
          updatedAt: member.updated_at || matched?.updated_at || parentSession.updated_at,
          updatedAtMs: parseTimestampMs(member.updated_at || matched?.updated_at || parentSession.updated_at),
          inCatalog: Boolean(matched || member.in_catalog),
          characterId,
          pendingApprovals: pending,
          children: [],
        })
      }
    }

    // 4. Universal subagent tasks (Codex spawn_agent / Hermes delegate_task / Antigravity)
    const subTasks = subagentTasksByParentKey.get(parentKey) || []
    for (const task of subTasks) {
      const progress = asRecord(task.progress)
      const childSessionId = firstString(progress.child_session_id, task.target_id)
      if (childSessionId && seenChildIds.has(childSessionId)) continue
      if (childSessionId) seenChildIds.add(childSessionId)

      const matched = childSessionId ? sessionById.get(childSessionId) : undefined
      const childAgentId = matched?.agent_id || firstString(progress.child_agent_id, progress.agent_id) || task.agent_id
      const childKind = resolveAgentKind(childAgentId, agents, parentActor.agentKind)
      const roleLabel = firstString(progress.role, progress.subagent_type, progress.agent_type) || '子代理'
      const name = task.title || roleLabel
      const state = mapTaskState(task.status)
      const latestLog = task.logs.length > 0 ? task.logs[task.logs.length - 1]?.text : undefined
      const actorId = `task:${task.id}`
      const skinKey = matched ? scopeKey(matched.agent_id, matched.id) : actorId
      const characterId = resolveStudioCharacterId(
        actorId,
        skinKey,
        childKind,
        name,
        roleLabel,
        skinOverrides,
        usedSkins,
      )
      children.push({
        id: actorId,
        skinKey,
        kind: 'subagent',
        state,
        spriteState: stateToSpriteState(state),
        name,
        roleLabel,
        agentId: childAgentId,
        agentKind: childKind,
        agentLabel: formatStudioAgentLabel(childKind),
        sessionId: matched?.id || childSessionId,
        conversationId: childSessionId,
        parentKey,
        parentName: parentActor.name,
        projectKey: parentActor.projectKey,
        projectLabel: parentActor.projectLabel,
        model: shortModel(firstString(progress.model)),
        summary: cleanSnippet(latestLog || firstString(progress.summary, progress.prompt, task.command)),
        updatedAt: task.updated_at || task.created_at,
        updatedAtMs: parseTimestampMs(task.updated_at || task.created_at),
        taskId: task.id,
        inCatalog: Boolean(matched),
        characterId,
        pendingApprovals: [],
        children: [],
      })
    }

    children.sort((a, b) => {
      const pDiff = STATE_PRIORITY[a.state] - STATE_PRIORITY[b.state]
      if (pDiff !== 0) return pDiff
      return b.updatedAtMs - a.updatedAtMs
    })
    return children
  }

  // Group skin deduplication per project so colleagues on the same desk island look varied
  const usedSkinsByProject = new Map<string, Set<Live2DCharacterId>>()
  const visitedKeys = new Set<string>()

  // Sort primary sessions by state priority then recency before assigning skins
  const sortedPrimary = [...primarySessions].sort((a, b) => {
    const aKey = scopeKey(a.agent_id, a.id)
    const bKey = scopeKey(b.agent_id, b.id)
    const aState = mapSessionState(a.status, pendingApprovalsByKey.has(aKey))
    const bState = mapSessionState(b.status, pendingApprovalsByKey.has(bKey))
    const pDiff = STATE_PRIORITY[aState] - STATE_PRIORITY[bState]
    if (pDiff !== 0) return pDiff
    return parseTimestampMs(b.updated_at) - parseTimestampMs(a.updated_at)
  })

  for (const s of sortedPrimary) {
    const key = scopeKey(s.agent_id, s.id)
    if (delegatedChildKeys.has(key) || nativeChildKeys.has(key) || visitedKeys.has(key)) {
      continue
    }
    visitedKeys.add(key)
    const proj = resolveProjectInfo(s)
    let usedSkins = usedSkinsByProject.get(proj.key)
    if (!usedSkins) {
      usedSkins = new Set<Live2DCharacterId>()
      usedSkinsByProject.set(proj.key, usedSkins)
    }
    const actor = makePrimaryActor(s, 'session', '主控', null, undefined, usedSkins)
    actor.children = buildChildrenForSession(s, actor, usedSkins, visitedKeys)
    if (actor.children.length > 0) {
      actor.roleLabel = `主控 · ${actor.children.length} 子代理`
    }
    topLevelActors.push(actor)
  }

  // Register all actors in lookup map
  for (const actor of topLevelActors) {
    allActorsById[actor.id] = actor
    for (const child of actor.children) {
      allActorsById[child.id] = child
    }
  }

  // Compute project dropdown options across ALL unarchived top-level actors
  const projectMap = new Map<string, StudioProjectOption>()
  for (const actor of topLevelActors) {
    const existing = projectMap.get(actor.projectKey) || {
      key: actor.projectKey,
      label: actor.projectLabel,
      count: 0,
      workingCount: 0,
      approvalCount: 0,
    }
    existing.count += 1
    if (actor.state === 'working' || actor.children.some((c) => c.state === 'working')) {
      existing.workingCount += 1
    }
    if (actor.state === 'approval' || actor.children.some((c) => c.state === 'approval')) {
      existing.approvalCount += 1
    }
    projectMap.set(actor.projectKey, existing)
  }
  const projects = Array.from(projectMap.values()).sort((a, b) => {
    if (b.approvalCount !== a.approvalCount) return b.approvalCount - a.approvalCount
    if (b.workingCount !== a.workingCount) return b.workingCount - a.workingCount
    return b.count - a.count
  })

  // Apply filter mode
  const isActorOrChildHot = (actor: StudioActor) =>
    actor.state === 'working' ||
    actor.state === 'approval' ||
    actor.children.some((c) => c.state === 'working' || c.state === 'approval')

  let filtered: StudioActor[]
  if (filter === 'working_only') {
    filtered = topLevelActors.filter(isActorOrChildHot)
  } else if (filter === 'active_priority') {
    const hotOrRecent = topLevelActors.filter(
      (actor) =>
        isActorOrChildHot(actor) ||
        actor.children.length > 0 ||
        nowMs - actor.updatedAtMs <= ACTIVE_PRIORITY_WINDOW_MS,
    )
    // Guarantee the studio floor feels populated even during quiet mornings
    if (hotOrRecent.length < 8 && topLevelActors.length > hotOrRecent.length) {
      const seen = new Set(hotOrRecent.map((a) => a.id))
      const extras = topLevelActors.filter((a) => !seen.has(a.id)).slice(0, 12 - hotOrRecent.length)
      filtered = [...hotOrRecent, ...extras]
    } else {
      filtered = hotOrRecent
    }
  } else {
    filtered = topLevelActors
  }

  // Apply project filter & search query
  if (projectFilter) {
    filtered = filtered.filter((a) => a.projectKey === projectFilter)
  }
  const normalizedQuery = searchQuery.trim().toLowerCase()
  if (normalizedQuery) {
    filtered = filtered.filter((a) => matchesSearch(a, normalizedQuery))
  }

  // Partition into Workstation Desk Islands vs Coffee Lounge
  const hasAnyDeskActivity = filtered.some(
    (a) => isActorOrChildHot(a) || a.children.length > 0 || nowMs - a.updatedAtMs <= RECENT_DESK_WINDOW_MS,
  )

  const deskActors: StudioActor[] = []
  const loungeActors: StudioActor[] = []

  if (!loungeEnabled || filter === 'working_only') {
    deskActors.push(...filtered)
  } else if (!hasAnyDeskActivity) {
    // Quiet studio: seat up to 8 most recent sessions at their desks, rest relax in lounge
    deskActors.push(...filtered.slice(0, 8))
    loungeActors.push(...filtered.slice(8))
  } else {
    for (const actor of filtered) {
      const staysAtDesk =
        isActorOrChildHot(actor) ||
        actor.state === 'error' ||
        actor.children.length > 0 ||
        nowMs - actor.updatedAtMs <= RECENT_DESK_WINDOW_MS
      if (staysAtDesk) {
        deskActors.push(actor)
      } else {
        loungeActors.push(actor)
      }
    }
  }

  // Group deskActors into Project Desk Islands
  const islandByProject = new Map<string, StudioProjectIsland>()
  for (const actor of deskActors) {
    let island = islandByProject.get(actor.projectKey)
    if (!island) {
      island = {
        projectKey: actor.projectKey,
        projectLabel: actor.projectLabel,
        desks: [],
        workingCount: 0,
        approvalCount: 0,
        subagentCount: 0,
        latestUpdatedMs: 0,
      }
      islandByProject.set(actor.projectKey, island)
    }
    island.desks.push(actor)
    if (actor.state === 'working') island.workingCount += 1
    if (actor.state === 'approval') island.approvalCount += 1
    island.subagentCount += actor.children.length
    for (const c of actor.children) {
      if (c.state === 'working') island.workingCount += 1
      if (c.state === 'approval') island.approvalCount += 1
    }
    if (actor.updatedAtMs > island.latestUpdatedMs) {
      island.latestUpdatedMs = actor.updatedAtMs
    }
  }

  const islands = Array.from(islandByProject.values()).sort((a, b) => {
    if (b.approvalCount !== a.approvalCount) return b.approvalCount - a.approvalCount
    if (b.workingCount !== a.workingCount) return b.workingCount - a.workingCount
    if (b.subagentCount !== a.subagentCount) return b.subagentCount - a.subagentCount
    return b.latestUpdatedMs - a.latestUpdatedMs
  })

  // Floor summary counts across filtered visible actors
  let working = 0
  let approval = 0
  let subagents = 0
  for (const actor of filtered) {
    if (actor.state === 'working') working += 1
    if (actor.state === 'approval') approval += 1
    subagents += actor.children.length
    for (const c of actor.children) {
      if (c.state === 'working') working += 1
      if (c.state === 'approval') approval += 1
    }
  }

  return {
    islands,
    loungeActors,
    allActorsById,
    projects,
    counts: {
      working,
      approval,
      subagents,
      lounge: loungeActors.length,
      visibleTotal: filtered.length + subagents,
      totalUnarchived: topLevelActors.length,
    },
  }
}
