import { useQuery } from '@tanstack/react-query'
import { api } from '../api/client'
import type { Agent, Session, SessionSwarm } from '../domain/types'
import { useUserIdle } from './useUserIdle'

export function isAntigravityAgent(agent?: Pick<Agent, 'kind'> | null): boolean {
  return agent?.kind === 'antigravity' || agent?.kind === 'antigravity-ssh'
}

export function isHermesAgent(agent?: Pick<Agent, 'kind'> | null): boolean {
  return agent?.kind === 'hermes'
}

export function supportsSessionSwarm(agent?: Pick<Agent, 'kind'> | null): boolean {
  return isAntigravityAgent(agent) || isHermesAgent(agent)
}

// Fast referential preservation for polled swarm snapshots so unchanged 20-30KB
// payloads keep the previous object reference and avoid re-rendering ChatPage.
export function preserveUnchangedSwarmData(
  oldData: unknown,
  newData: unknown,
): unknown {
  if (!oldData || !newData || typeof oldData !== 'object' || typeof newData !== 'object') {
    return newData
  }
  const prev = oldData as SessionSwarm
  const next = newData as SessionSwarm
  if (
    prev.supported !== next.supported ||
    prev.available !== next.available ||
    prev.active !== next.active ||
    prev.kind !== next.kind ||
    prev.title !== next.title ||
    prev.updated_at !== next.updated_at ||
    prev.coordinator_session_id !== next.coordinator_session_id ||
    prev.current_session_id !== next.current_session_id ||
    prev.is_coordinator !== next.is_coordinator ||
    prev.needs_daemon_upgrade !== next.needs_daemon_upgrade ||
    prev.member_conversation_id !== next.member_conversation_id
  ) {
    return newData
  }
  const ps = prev.summary
  const ns = next.summary
  if (
    Boolean(ps) !== Boolean(ns) ||
    (ps && ns && (
      ps.total !== ns.total ||
      ps.working !== ns.working ||
      ps.waiting !== ns.waiting ||
      ps.stopped !== ns.stopped ||
      ps.killed !== ns.killed
    ))
  ) {
    return newData
  }
  const pm = prev.members || []
  const nm = next.members || []
  if (pm.length !== nm.length) return newData
  for (let i = 0; i < pm.length; i += 1) {
    const a = pm[i]
    const b = nm[i]
    if (
      a.name !== b.name ||
      a.role !== b.role ||
      a.state !== b.state ||
      a.conversation_id !== b.conversation_id ||
      a.title !== b.title ||
      a.updated_at !== b.updated_at ||
      a.last_message !== b.last_message ||
      a.in_catalog !== b.in_catalog
    ) {
      return newData
    }
  }
  const pb = prev.board || []
  const nb = next.board || []
  if (pb.length !== nb.length) return newData
  if (pb.length > 0) {
    const lastA = pb[pb.length - 1]
    const lastB = nb[nb.length - 1]
    if (lastA.id !== lastB.id || lastA.text !== lastB.text) {
      return newData
    }
  }
  const pmm = prev.member_messages || []
  const nmm = next.member_messages || []
  if (pmm.length !== nmm.length) return newData
  if (pmm.length > 0) {
    const la = pmm[pmm.length - 1]
    const lb = nmm[nmm.length - 1]
    if (la.id !== lb.id || la.text !== lb.text || la.tool_status !== lb.tool_status) {
      return newData
    }
  }
  return oldData
}

export function useSessionSwarm(
  session: Session | null | undefined,
  agent: Pick<Agent, 'kind'> | null | undefined,
  panelOpen = false,
) {
  const supported = Boolean(session && supportsSessionSwarm(agent))
  const idle = useUserIdle()
  return useQuery({
    queryKey: ['astrorder', 'session-swarm', session?.agent_id, session?.id],
    queryFn: () => api.getSessionSwarm(session!.id, session!.agent_id),
    enabled: supported,
    staleTime: 15_000,
    retry: false,
    refetchOnWindowFocus: false,
    refetchIntervalInBackground: false,
    structuralSharing: preserveUnchangedSwarmData,
    refetchInterval: idle ? false : (query) => {
      if (!supported) return false
      if (typeof document !== 'undefined' && document.visibilityState === 'hidden') return false
      const data = query.state.data
      const hasWorkingMembers = Boolean(data?.summary && data.summary.working > 0)
      const isSessionRunning = session?.status === 'running' || session?.status === 'waiting_approval'
      // Only poll while the swarm panel is open or workers/session are actively running.
      // Completed historical subagent sessions (active=true, working=0, idle) pause completely.
      if (panelOpen) {
        return hasWorkingMembers || isSessionRunning ? 8_000 : 60_000
      }
      if (hasWorkingMembers) return 15_000
      if (isSessionRunning) return 30_000
      return false
    },
  })
}

export function useSessionSwarmMemberPreview(
  session: Session | null | undefined,
  agent: Pick<Agent, 'kind'> | null | undefined,
  memberConversationId: string | null | undefined,
  enabled = true,
) {
  const active = Boolean(enabled && session && supportsSessionSwarm(agent) && memberConversationId)
  const idle = useUserIdle()
  return useQuery({
    queryKey: ['astrorder', 'session-swarm-member', session?.agent_id, session?.id, memberConversationId],
    queryFn: () =>
      api.getSessionSwarm(session!.id, session!.agent_id, {
        memberConversationId: memberConversationId!,
        memberLimit: 24,
      }),
    enabled: active,
    staleTime: 4_000,
    retry: false,
    refetchOnWindowFocus: false,
    refetchIntervalInBackground: false,
    structuralSharing: preserveUnchangedSwarmData,
    refetchInterval: active && !idle ? () => (typeof document !== 'undefined' && document.visibilityState === 'hidden' ? false : 6_000) : false,
  })
}
