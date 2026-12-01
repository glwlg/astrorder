import { isEphemeralSession, scopeKey } from './semantics'
import { buildSwarmTopology } from './swarmTopology'
import type {
  Agent,
  Message,
  Session,
  SessionSwarm,
  SessionSwarmMember,
  SessionSwarmMemberState,
  Task,
} from './types'
import { displaySessionTitle } from '../components/sessionRailModel'
import { resolveProjectDraftShelf } from '../features/chat/draftShelfScope'

export type CollabSource = 'coordinator' | 'swarm' | 'subagent' | 'delegation' | 'handoff' | 'peer'
export type CollabState = 'working' | 'approval' | 'waiting' | 'done' | 'stopped' | 'killed' | 'failed'

export interface CollabUnit {
  id: string
  name: string
  role: string
  source: CollabSource
  agentKind: string
  agentLabel: string
  state: CollabState
  isCoordinator: boolean
  isCurrent: boolean
  parentId: string | null
  nestingDepth: number
  model?: string
  workspaceTag?: string
  summary?: string
  updatedAt?: string
  conversationId?: string
  sessionId?: string
  agentId?: string
  connectionId?: string | null
  taskId?: string
  inCatalog?: boolean
  isHistorical?: boolean
}

export interface CollabSignal {
  id: string
  kind: 'board' | 'brief' | 'subagent' | 'delegation' | 'handoff'
  author: string
  targets: string[]
  text: string
  timestamp?: string
  isDone?: boolean
  isAlert?: boolean
}

export interface AgentCollabModel {
  title: string
  mode: 'swarm' | 'subagents' | 'delegation' | 'peers' | 'solo'
  modeLabel: string
  coordinator: CollabUnit
  collaborators: CollabUnit[]
  archivedCollaborators: CollabUnit[]
  projectPeers: CollabUnit[]
  signals: CollabSignal[]
  counts: {
    working: number
    approval: number
    waiting: number
    totalCollaborators: number
    activeCollaborators: number
    archivedCollaborators: number
    projectPeers: number
    workingPeers: number
  }
}

export interface BuildAgentCollabInput {
  session: Session
  agent?: Agent | null
  agents: Record<string, Agent>
  allSessions: readonly Session[]
  tasks: readonly Task[]
  messages?: readonly Message[]
  swarm?: SessionSwarm | null
}

const STATE_RANK: Record<CollabState, number> = {
  working: 0,
  approval: 1,
  waiting: 2,
  done: 3,
  stopped: 4,
  failed: 5,
  killed: 6,
}

const SUBAGENT_TOOL_NAME_RE = /^(?:invoke_subagent|spawn_agent|delegate_task|run_workflow|subagent|task|agent)$/i

function shortModel(model?: string | null): string | undefined {
  if (!model) return undefined
  const trimmed = model.trim()
  if (!trimmed) return undefined
  const parts = trimmed.split('/')
  return parts[parts.length - 1] || trimmed
}

function mapSessionStatus(status?: Session['status']): CollabState {
  if (status === 'running') return 'working'
  if (status === 'waiting_approval') return 'approval'
  if (status === 'error') return 'failed'
  return 'waiting'
}

function mapSwarmState(state?: SessionSwarmMemberState): CollabState {
  if (state === 'working') return 'working'
  if (state === 'waiting') return 'waiting'
  if (state === 'killed') return 'killed'
  return 'stopped'
}

function mapTaskStatus(status?: Task['status']): CollabState {
  if (status === 'running' || status === 'pending') return 'working'
  if (status === 'waiting_approval') return 'approval'
  if (status === 'completed') return 'done'
  if (status === 'failed' || status === 'cancelled') return 'failed'
  return 'waiting'
}

function isLiveState(state: CollabState): boolean {
  return state === 'working' || state === 'approval' || state === 'waiting'
}

function cleanSnippet(raw?: string | null, max = 96): string | undefined {
  if (!raw) return undefined
  const flat = raw
    .replace(/```[\s\S]*?```/g, ' ')
    .replace(/\s+/g, ' ')
    .trim()
  if (!flat) return undefined
  return flat.length > max ? `${flat.slice(0, max - 1).trimEnd()}…` : flat
}

function workspaceTagOf(session?: Pick<Session, 'worktree_branch' | 'worktree_managed'> | null, mode?: string): string | undefined {
  if (session?.worktree_branch) return session.worktree_branch
  if (mode === 'share') return '独立副本'
  if (mode === 'branch') return '独立克隆'
  if (mode === 'inherit') return '共享工作区'
  return undefined
}

function extractRecord(value: unknown): Record<string, unknown> {
  return value && typeof value === 'object' && !Array.isArray(value)
    ? (value as Record<string, unknown>)
    : {}
}

function firstString(...values: unknown[]): string | undefined {
  for (const val of values) {
    if (typeof val === 'string' && val.trim()) return val.trim()
  }
  return undefined
}

function formatAgentLabel(kind?: string): string {
  if (kind === 'hermes') return 'Hermes'
  if (kind === 'codex') return 'Codex'
  if (kind === 'antigravity') return 'Antigravity'
  if (kind === 'grok') return 'Grok Build'
  if (!kind || kind === 'agent') return 'Agent'
  return kind
    .split(/[._-]+/)
    .filter(Boolean)
    .map((part) => part.charAt(0).toUpperCase() + part.slice(1))
    .join(' ')
}

function resolveAgentKind(agentId: string | undefined, agents: Record<string, Agent>, fallback?: string): string {
  if (agentId && agents[agentId]?.kind) return agents[agentId].kind
  if (fallback) return fallback
  if (agentId?.includes('codex')) return 'codex'
  if (agentId?.includes('hermes')) return 'hermes'
  if (agentId?.includes('grok')) return 'grok'
  if (agentId?.includes('antigravity') || agentId?.includes('agy')) return 'antigravity'
  return 'agent'
}

export function buildAgentCollabModel({
  session,
  agent,
  agents,
  allSessions,
  tasks,
  messages = [],
  swarm,
}: BuildAgentCollabInput): AgentCollabModel {
  const currentKey = scopeKey(session.agent_id, session.id)
  const currentKind = agent?.kind || resolveAgentKind(session.agent_id, agents)
  const currentLabel = formatAgentLabel(currentKind)
  const sessionById = new Map<string, Session>()
  const sessionByKey = new Map<string, Session>()
  for (const item of allSessions) {
    sessionById.set(item.id, item)
    sessionByKey.set(scopeKey(item.agent_id, item.id), item)
  }

  const unitByConvOrKey = new Map<string, CollabUnit>()
  const seenSessionKeys = new Set<string>([currentKey])
  const rawCollaborators: CollabUnit[] = []
  const signals: CollabSignal[] = []

  // 1. Coordinator node (default to current session; may be upgraded by Swarm or Delegation root)
  let coordinator: CollabUnit = {
    id: `coord:${currentKey}`,
    name: displaySessionTitle(session),
    role: '主控会话',
    source: 'coordinator',
    agentKind: currentKind,
    agentLabel: currentLabel,
    state: mapSessionStatus(session.status),
    isCoordinator: true,
    isCurrent: true,
    parentId: null,
    nestingDepth: 0,
    workspaceTag: workspaceTagOf(session),
    updatedAt: session.updated_at,
    conversationId: session.source_session_id || session.id,
    sessionId: session.id,
    agentId: session.agent_id,
    connectionId: session.connection_id,
    inCatalog: true,
  }

  // 2. Native Swarm & Antigravity Subagents
  const hasSwarm = Boolean(swarm?.active && Array.isArray(swarm.members) && swarm.members.length > 0)
  const swarmMemberKeyById = new Map<string, string>()

  if (hasSwarm && swarm) {
    const coordMember = swarm.members.find((m) => m.is_coordinator)
    if (coordMember) {
      const matched = coordMember.conversation_id ? sessionById.get(coordMember.conversation_id) : undefined
      const isCurrent =
        coordMember.conversation_id === session.id ||
        coordMember.conversation_id === session.source_session_id ||
        swarm.is_coordinator
      const coordKind = resolveAgentKind(coordMember.agent_id || matched?.agent_id, agents, currentKind)
      coordinator = {
        id: `swarm:${coordMember.conversation_id || coordMember.name}`,
        name: coordMember.title || coordMember.name || displaySessionTitle(session),
        role: coordMember.role || 'Coordinator',
        source: 'coordinator',
        agentKind: coordKind,
        agentLabel: formatAgentLabel(coordKind),
        state:
          isCurrent && (session.status === 'running' || session.status === 'waiting_approval')
            ? mapSessionStatus(session.status)
            : mapSwarmState(coordMember.state),
        isCoordinator: true,
        isCurrent,
        parentId: null,
        nestingDepth: 0,
        model: shortModel(coordMember.model),
        workspaceTag: workspaceTagOf(matched || session, coordMember.workspace_mode),
        summary: cleanSnippet(coordMember.last_message || coordMember.brief),
        updatedAt: coordMember.updated_at || matched?.updated_at || session.updated_at,
        conversationId: coordMember.conversation_id || session.id,
        sessionId: matched?.id || coordMember.conversation_id || session.id,
        agentId: coordMember.agent_id || matched?.agent_id || session.agent_id,
        connectionId: matched?.connection_id ?? session.connection_id,
        inCatalog: coordMember.in_catalog ?? Boolean(matched),
      }
      if (coordMember.conversation_id) {
        swarmMemberKeyById.set(coordMember.conversation_id, coordinator.id)
        unitByConvOrKey.set(coordMember.conversation_id, coordinator)
      }
      if (matched) seenSessionKeys.add(scopeKey(matched.agent_id, matched.id))
    }

    const pushSwarmMember = (member: SessionSwarmMember, index: number) => {
      if (member.is_coordinator) return
      const matched = member.conversation_id ? sessionById.get(member.conversation_id) : undefined
      const isCurrent = Boolean(
        member.conversation_id &&
          (member.conversation_id === session.id || member.conversation_id === session.source_session_id),
      )
      const memberAgentId = member.agent_id || matched?.agent_id || session.agent_id
      const memberKind = resolveAgentKind(memberAgentId, agents, currentKind)
      const unitId = `swarm:${member.conversation_id || `${member.name}:${index}`}`
      const parentUnitId = member.parent_conversation_id
        ? swarmMemberKeyById.get(member.parent_conversation_id) || coordinator.id
        : coordinator.id
      const state =
        isCurrent && (session.status === 'running' || session.status === 'waiting_approval')
          ? mapSessionStatus(session.status)
          : mapSwarmState(member.state)

      const unit: CollabUnit = {
        id: unitId,
        name: member.name || member.title || `Worker ${index + 1}`,
        role: member.role || (swarm.kind === 'subagents' ? '子代理' : 'Swarm Worker'),
        source: swarm.kind === 'subagents' ? 'subagent' : 'swarm',
        agentKind: memberKind,
        agentLabel: formatAgentLabel(memberKind),
        state,
        isCoordinator: false,
        isCurrent,
        parentId: parentUnitId,
        nestingDepth: Math.max(1, member.nesting_depth ?? 1),
        model: shortModel(member.model),
        workspaceTag: workspaceTagOf(matched, member.workspace_mode),
        summary: cleanSnippet(member.last_message || member.brief || member.title),
        updatedAt: member.updated_at || matched?.updated_at,
        conversationId: member.conversation_id || undefined,
        sessionId: matched?.id || (member.in_catalog ? member.conversation_id : undefined),
        agentId: memberAgentId,
        connectionId: matched?.connection_id ?? session.connection_id,
        inCatalog: member.in_catalog ?? Boolean(matched),
        isHistorical: state === 'killed',
      }
      rawCollaborators.push(unit)
      if (member.conversation_id) {
        swarmMemberKeyById.set(member.conversation_id, unitId)
        unitByConvOrKey.set(member.conversation_id, unit)
      }
      if (matched) seenSessionKeys.add(scopeKey(matched.agent_id, matched.id))
    }

    swarm.members.forEach(pushSwarmMember)

    // Board messages -> live signals (newest first, up to 14)
    const boardItems = [...(swarm.board || [])].reverse().slice(0, 14)
    for (const item of boardItems) {
      const text = cleanSnippet(item.text, 140)
      if (!text) continue
      signals.push({
        id: `board:${item.id}`,
        kind: item.kind === 'brief' ? 'brief' : 'board',
        author: item.author || 'coordinator',
        targets: item.targets || [],
        text,
        timestamp: item.created_at,
        isDone: /\[done\]/i.test(item.text),
        isAlert: /\[stall\]|\[quota\]|error|failed|阻塞/i.test(item.text),
      })
    }
  }

  // 3. Universal Subagent Tasks (Codex spawn_agent, Hermes delegate_task, Antigravity, etc.)
  const subagentTasks = tasks.filter((t) => t.kind === 'subagent')
  for (const task of subagentTasks) {
    const progress = extractRecord(task.progress)
    const childSessionId = firstString(progress.child_session_id, task.target_id)
    const childAgentId = firstString(progress.child_agent_id, progress.agent_id, task.agent_id)
    const matched = childSessionId ? sessionById.get(childSessionId) : undefined
    const existing = childSessionId ? unitByConvOrKey.get(childSessionId) : undefined
    const taskState = mapTaskStatus(task.status)
    const latestLog = task.logs.length > 0 ? task.logs[task.logs.length - 1]?.text : undefined

    if (existing) {
      // Enrich existing swarm/subagent unit with live task status & taskId
      existing.taskId = task.id
      if (STATE_RANK[taskState] < STATE_RANK[existing.state]) existing.state = taskState
      if (!existing.summary && latestLog) existing.summary = cleanSnippet(latestLog)
      continue
    }

    const unitAgentId = matched?.agent_id || childAgentId || session.agent_id
    const unitKind = resolveAgentKind(unitAgentId, agents, currentKind)
    const roleLabel = firstString(progress.role, progress.subagent_type, progress.agent_type) || '子代理'
    const unit: CollabUnit = {
      id: `task:${task.id}`,
      name: task.title || roleLabel,
      role: roleLabel,
      source: 'subagent',
      agentKind: unitKind,
      agentLabel: formatAgentLabel(unitKind),
      state: taskState,
      isCoordinator: false,
      isCurrent: false,
      parentId: coordinator.id,
      nestingDepth: 1,
      model: shortModel(firstString(progress.model)),
      workspaceTag: workspaceTagOf(matched),
      summary: cleanSnippet(latestLog || firstString(progress.summary, progress.prompt, task.command)),
      updatedAt: task.updated_at || task.created_at,
      conversationId: childSessionId,
      sessionId: matched?.id || childSessionId,
      agentId: unitAgentId,
      connectionId: matched?.connection_id ?? session.connection_id,
      taskId: task.id,
      inCatalog: Boolean(matched),
      isHistorical: taskState === 'done' || taskState === 'failed',
    }
    rawCollaborators.push(unit)
    if (childSessionId) unitByConvOrKey.set(childSessionId, unit)
    if (matched) seenSessionKeys.add(scopeKey(matched.agent_id, matched.id))

    if (latestLog || task.title) {
      signals.push({
        id: `task-sig:${task.id}`,
        kind: 'subagent',
        author: unit.name,
        targets: [coordinator.name],
        text: cleanSnippet(latestLog || `${unit.role} · ${task.status}`, 120) || unit.name,
        timestamp: task.updated_at || task.created_at,
        isDone: taskState === 'done',
        isAlert: taskState === 'failed' || taskState === 'approval',
      })
    }
  }

  // 4. Native Child Sessions (Codex / Hermes / Forked child sessions via parent_session_id)
  for (const child of allSessions) {
    const childKey = scopeKey(child.agent_id, child.id)
    if (seenSessionKeys.has(childKey)) continue
    if (child.parent_session_id !== session.id) continue
    if (child.parent_agent_id && child.parent_agent_id !== session.agent_id) continue
    if (unitByConvOrKey.has(child.id)) continue

    const childKind = resolveAgentKind(child.agent_id, agents)
    const unit: CollabUnit = {
      id: `child:${childKey}`,
      name: displaySessionTitle(child),
      role: child.native_kind === 'subagent' ? '原生子代理' : '子会话',
      source: 'subagent',
      agentKind: childKind,
      agentLabel: formatAgentLabel(childKind),
      state: mapSessionStatus(child.status),
      isCoordinator: false,
      isCurrent: false,
      parentId: coordinator.id,
      nestingDepth: 1,
      workspaceTag: workspaceTagOf(child),
      updatedAt: child.updated_at,
      conversationId: child.source_session_id || child.id,
      sessionId: child.id,
      agentId: child.agent_id,
      connectionId: child.connection_id,
      inCatalog: true,
    }
    rawCollaborators.push(unit)
    unitByConvOrKey.set(child.id, unit)
    seenSessionKeys.add(childKey)
  }

  // 5. Cross-Agent Delegation Topology (Antigravity <-> Codex <-> Hermes <-> Bots!)
  const topology = buildSwarmTopology([...allSessions])
  const constellation = topology.getConstellation(currentKey)
  if (constellation.nodes.length > 1) {
    if (constellation.rootKey && constellation.rootKey !== currentKey && constellation.rootSession && !hasSwarm) {
      const rootSess = constellation.rootSession
      const rootKind = resolveAgentKind(rootSess.agent_id, agents)
      coordinator = {
        id: `deleg:${constellation.rootKey}`,
        name: displaySessionTitle(rootSess),
        role: '跨会话主星',
        source: 'coordinator',
        agentKind: rootKind,
        agentLabel: formatAgentLabel(rootKind),
        state: mapSessionStatus(rootSess.status),
        isCoordinator: true,
        isCurrent: false,
        parentId: null,
        nestingDepth: 0,
        workspaceTag: workspaceTagOf(rootSess),
        updatedAt: rootSess.updated_at,
        sessionId: rootSess.id,
        agentId: rootSess.agent_id,
        connectionId: rootSess.connection_id,
        inCatalog: true,
      }
      seenSessionKeys.add(constellation.rootKey)
    }

    for (const node of constellation.nodes) {
      if (node.key === constellation.rootKey && coordinator.id === `deleg:${constellation.rootKey}`) continue
      if (node.key === currentKey && coordinator.isCurrent) continue
      if (seenSessionKeys.has(node.key) || unitByConvOrKey.has(node.session.id)) continue

      const nodeKind = resolveAgentKind(node.session.agent_id, agents)
      const unit: CollabUnit = {
        id: `deleg:${node.key}`,
        name: displaySessionTitle(node.session),
        role: node.key === currentKey ? '当前委派席位' : '跨代理委派',
        source: 'delegation',
        agentKind: nodeKind,
        agentLabel: formatAgentLabel(nodeKind),
        state: mapSessionStatus(node.session.status),
        isCoordinator: false,
        isCurrent: node.key === currentKey,
        parentId: node.parentKey === constellation.rootKey ? coordinator.id : `deleg:${node.parentKey}`,
        nestingDepth: Math.max(1, node.level),
        workspaceTag: workspaceTagOf(node.session),
        updatedAt: node.session.updated_at,
        sessionId: node.session.id,
        agentId: node.session.agent_id,
        connectionId: node.session.connection_id,
        inCatalog: true,
      }
      rawCollaborators.push(unit)
      unitByConvOrKey.set(node.session.id, unit)
      seenSessionKeys.add(node.key)
    }
  }

  // 5b. Handoff Peer (upstream handoff_from or downstream handoff child)
  if (session.handoff_from_agent_id && session.handoff_from_session_id) {
    const fromKey = scopeKey(session.handoff_from_agent_id, session.handoff_from_session_id)
    const fromSession = sessionByKey.get(fromKey)
    if (fromSession && !seenSessionKeys.has(fromKey) && !unitByConvOrKey.has(fromSession.id)) {
      const fromKind = resolveAgentKind(fromSession.agent_id, agents)
      rawCollaborators.push({
        id: `handoff:${fromKey}`,
        name: displaySessionTitle(fromSession),
        role: '交接来源',
        source: 'handoff',
        agentKind: fromKind,
        agentLabel: formatAgentLabel(fromKind),
        state: mapSessionStatus(fromSession.status),
        isCoordinator: false,
        isCurrent: false,
        parentId: coordinator.id,
        nestingDepth: 1,
        workspaceTag: workspaceTagOf(fromSession),
        updatedAt: fromSession.updated_at,
        sessionId: fromSession.id,
        agentId: fromSession.agent_id,
        connectionId: fromSession.connection_id,
        inCatalog: true,
      })
      seenSessionKeys.add(fromKey)
    }
  }

  // 6. Message-level Subagent Tool Calls (catches Codex spawn_agent / Hermes delegate_task / Claude Agent calls)
  const recentMessages = messages.slice(-120)
  for (const msg of recentMessages) {
    const tool = extractRecord(msg.tool)
    const toolName = firstString(tool.name)
    if (!toolName || !SUBAGENT_TOOL_NAME_RE.test(toolName)) continue
    const args = extractRecord(tool.arguments)
    const output = extractRecord(tool.output)
    const convId = firstString(output.conversationId, output.conversation_id, output.session_id, args.conversationId)
    if (convId && unitByConvOrKey.has(convId)) continue

    const role = firstString(args.Role, args.role, args.agent_type, args.TypeName, args.type, args.subagent_type) || toolName
    const promptSummary = cleanSnippet(firstString(args.Prompt, args.prompt, args.task, args.description, msg.text))
    const statusRaw = firstString(tool.status)
    const state: CollabState =
      statusRaw === 'running' || statusRaw === 'pending'
        ? 'working'
        : statusRaw === 'failed' || statusRaw === 'error'
          ? 'failed'
          : 'done'

    const unitId = `tool-sub:${convId || msg.id}`
    if (rawCollaborators.some((u) => u.id === unitId || (u.name === role && u.summary === promptSummary))) {
      continue
    }

    const matched = convId ? sessionById.get(convId) : undefined
    const unit: CollabUnit = {
      id: unitId,
      name: firstString(args.Role, args.name, args.title) || role,
      role: firstString(args.TypeName, args.agent_type, args.subagent_type) || '工具子代理',
      source: 'subagent',
      agentKind: matched ? resolveAgentKind(matched.agent_id, agents, currentKind) : currentKind,
      agentLabel: matched ? formatAgentLabel(resolveAgentKind(matched.agent_id, agents, currentKind)) : currentLabel,
      state,
      isCoordinator: false,
      isCurrent: false,
      parentId: coordinator.id,
      nestingDepth: 1,
      model: shortModel(firstString(args.Model, args.model)),
      summary: promptSummary,
      updatedAt: msg.created_at,
      conversationId: convId,
      sessionId: matched?.id,
      agentId: matched?.agent_id || session.agent_id,
      connectionId: matched?.connection_id ?? session.connection_id,
      inCatalog: Boolean(matched),
      isHistorical: state === 'done' || state === 'failed',
    }
    rawCollaborators.push(unit)
    if (convId) unitByConvOrKey.set(convId, unit)
  }

  // Sort collaborators: active/working first, then waiting/approval, then done/stopped, then killed; newest first within rank.
  rawCollaborators.sort((a, b) => {
    const rankDiff = STATE_RANK[a.state] - STATE_RANK[b.state]
    if (rankDiff !== 0) return rankDiff
    return (b.updatedAt || '').localeCompare(a.updatedAt || '')
  })

  // Partition into primary visible collaborators vs archived historical workers so the stage stays crisp & legible.
  const liveUnits = rawCollaborators.filter((u) => isLiveState(u.state))
  const nonLiveUnits = rawCollaborators.filter((u) => !isLiveState(u.state))
  const nonKilledRecent = nonLiveUnits.filter((u) => u.state !== 'killed')
  const killedUnits = nonLiveUnits.filter((u) => u.state === 'killed')

  const collaborators: CollabUnit[] = []
  const archivedCollaborators: CollabUnit[] = []

  if (liveUnits.length > 0) {
    collaborators.push(...liveUnits.slice(0, 8))
    if (liveUnits.length > 8) archivedCollaborators.push(...liveUnits.slice(8))
    // Keep up to 2 recent non-killed completed units visible for context; tuck the rest into archive.
    const recentAllowance = Math.max(0, 6 - collaborators.length)
    collaborators.push(...nonKilledRecent.slice(0, recentAllowance))
    archivedCollaborators.push(...nonKilledRecent.slice(recentAllowance), ...killedUnits)
  } else {
    // No currently live workers: surface up to 5 most recent units (non-killed first, then most recent killed wave)
    const fallbackPool = [...nonKilledRecent, ...killedUnits]
    collaborators.push(...fallbackPool.slice(0, 5))
    archivedCollaborators.push(...fallbackPool.slice(5))
  }

  // 7. Same-Project Parallel Collaborators (ALL agents sharing the same project workspace!)
  const currentProject = resolveProjectDraftShelf(session, agent)
  const projectPeers: CollabUnit[] = []
  if (currentProject.isProjectScoped) {
    for (const peer of allSessions) {
      if (isEphemeralSession(peer)) continue
      const peerKey = scopeKey(peer.agent_id, peer.id)
      if (seenSessionKeys.has(peerKey)) continue
      const peerProject = resolveProjectDraftShelf(peer, agents[peer.agent_id])
      if (!peerProject.isProjectScoped || peerProject.scope !== currentProject.scope) continue

      const peerKind = resolveAgentKind(peer.agent_id, agents)
      projectPeers.push({
        id: `peer:${peerKey}`,
        name: displaySessionTitle(peer),
        role: peer.worktree_branch ? `Worktree · ${peer.worktree_branch}` : '同项目会话',
        source: 'peer',
        agentKind: peerKind,
        agentLabel: formatAgentLabel(peerKind),
        state: mapSessionStatus(peer.status),
        isCoordinator: false,
        isCurrent: false,
        parentId: null,
        nestingDepth: 0,
        workspaceTag: workspaceTagOf(peer),
        updatedAt: peer.updated_at,
        sessionId: peer.id,
        agentId: peer.agent_id,
        connectionId: peer.connection_id,
        inCatalog: true,
      })
    }

    projectPeers.sort((a, b) => {
      const aActive = a.state === 'working' || a.state === 'approval' ? 0 : 1
      const bActive = b.state === 'working' || b.state === 'approval' ? 0 : 1
      if (aActive !== bActive) return aActive - bActive
      return (b.updatedAt || '').localeCompare(a.updatedAt || '')
    })
  }

  // Deduplicate & sort signals newest first
  signals.sort((a, b) => (b.timestamp || '').localeCompare(a.timestamp || ''))

  // Determine overall collaboration mode & title
  const hasAnySwarm = rawCollaborators.some((u) => u.source === 'swarm')
  const hasAnyDelegation = rawCollaborators.some((u) => u.source === 'delegation' || u.source === 'handoff')
  const hasAnySubagent = rawCollaborators.some((u) => u.source === 'subagent')

  const mode: AgentCollabModel['mode'] = hasAnySwarm
    ? 'swarm'
    : hasAnyDelegation
      ? 'delegation'
      : hasAnySubagent
        ? 'subagents'
        : projectPeers.length > 0
          ? 'peers'
          : 'solo'

  const modeLabel =
    mode === 'swarm'
      ? 'SWARM 蜂群'
      : mode === 'delegation'
        ? '跨代理协同'
        : mode === 'subagents'
          ? '子代理编排'
          : mode === 'peers'
            ? '同项目并行'
            : '单机就绪'

  const title =
    (hasSwarm && swarm?.title?.trim()) ||
    (currentProject.isProjectScoped && currentProject.label
      ? `${currentProject.label} · 协作舱`
      : '多 Agent 协作舱')

  const allCollabs = [...collaborators, ...archivedCollaborators]
  const workingCount = allCollabs.filter((u) => u.state === 'working').length
  const approvalCount = allCollabs.filter((u) => u.state === 'approval').length
  const waitingCount = allCollabs.filter((u) => u.state === 'waiting').length
  const workingPeers = projectPeers.filter((u) => u.state === 'working' || u.state === 'approval').length

  return {
    title,
    mode,
    modeLabel,
    coordinator,
    collaborators,
    archivedCollaborators,
    projectPeers: projectPeers.slice(0, 8),
    signals: signals.slice(0, 8),
    counts: {
      working: workingCount,
      approval: approvalCount,
      waiting: waitingCount,
      totalCollaborators: allCollabs.length,
      activeCollaborators: workingCount + approvalCount + waitingCount,
      archivedCollaborators: archivedCollaborators.length,
      projectPeers: projectPeers.length,
      workingPeers,
    },
  }
}
