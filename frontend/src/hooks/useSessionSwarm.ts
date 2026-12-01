import { useQuery } from '@tanstack/react-query'
import { api } from '../api/client'
import type { Agent, Session } from '../domain/types'
import { useUserIdle } from './useUserIdle'

export function isAntigravityAgent(agent?: Pick<Agent, 'kind'> | null): boolean {
  return agent?.kind === 'antigravity' || agent?.kind === 'antigravity-ssh'
}

export function useSessionSwarm(
  session: Session | null | undefined,
  agent: Pick<Agent, 'kind'> | null | undefined,
  panelOpen = false,
) {
  const supported = Boolean(session && isAntigravityAgent(agent))
  const idle = useUserIdle()
  return useQuery({
    queryKey: ['astrorder', 'session-swarm', session?.agent_id, session?.id],
    queryFn: () => api.getSessionSwarm(session!.id, session!.agent_id),
    enabled: supported,
    staleTime: 10_000,
    retry: false,
    refetchOnWindowFocus: false,
    refetchIntervalInBackground: false,
    structuralSharing: false,
    refetchInterval: idle ? false : (query) => {
      if (!supported) return false
      if (typeof document !== 'undefined' && document.visibilityState === 'hidden') return false
      const data = query.state.data
      const hasWorkingMembers = Boolean(data?.summary && data.summary.working > 0)
      const isSessionRunning = session?.status === 'running' || session?.status === 'waiting_approval'
      // Only poll aggressively while the swarm panel is open or workers/session are actively running.
      // Completed historical subagent sessions (active=true, working=0, idle) pause completely.
      if (panelOpen) {
        return hasWorkingMembers || isSessionRunning ? 5_000 : 30_000
      }
      if (hasWorkingMembers) return 10_000
      if (isSessionRunning) return 45_000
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
  const active = Boolean(enabled && session && isAntigravityAgent(agent) && memberConversationId)
  const idle = useUserIdle()
  return useQuery({
    queryKey: ['astrorder', 'session-swarm-member', session?.agent_id, session?.id, memberConversationId],
    queryFn: () =>
      api.getSessionSwarm(session!.id, session!.agent_id, {
        memberConversationId: memberConversationId!,
        memberLimit: 24,
      }),
    enabled: active,
    staleTime: 2000,
    retry: false,
    refetchOnWindowFocus: false,
    refetchIntervalInBackground: false,
    structuralSharing: false,
    refetchInterval: active && !idle ? () => (typeof document !== 'undefined' && document.visibilityState === 'hidden' ? false : 4000) : false,
  })
}
