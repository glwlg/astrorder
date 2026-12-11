import { useEffect } from 'react'
import type { Agent, Message, Session, SessionSchedule, SessionSwarm } from '../../domain/types'
import { isHermesAgent, supportsSessionSwarm } from '../../hooks/useSessionSwarm'
import { useIsOfficeExperience } from '../office/appProfile'
import { WorkspaceChangesContent } from './WorkspaceChangesContent'

export function WorkspaceChangesPanel({
  session,
  agent,
  messages,
  swarm,
  swarmLoading,
  swarmFetching,
  swarmError,
  onRefreshSwarm,
  schedules,
  schedulesLoading,
  schedulesError,
  onOpenSession,
  onClose,
}: {
  session: Session
  agent?: Agent
  messages: Message[]
  swarm?: SessionSwarm
  swarmLoading?: boolean
  swarmFetching?: boolean
  swarmError?: unknown
  onRefreshSwarm?: () => void
  schedules?: SessionSchedule[]
  schedulesLoading?: boolean
  schedulesError?: unknown
  onOpenSession?: (agentId: string, sessionId: string) => void
  onClose: () => void
}) {
  const isOfficeMode = useIsOfficeExperience(session)
  const showSwarm = !isOfficeMode && supportsSessionSwarm(agent)
  const isHermes = isHermesAgent(agent)
  useEffect(() => {
    const closeOnEscape = (event: KeyboardEvent) => {
      if (event.key !== 'Escape' || event.defaultPrevented) return
      event.preventDefault()
      onClose()
      document.querySelector<HTMLButtonElement>('.chat-changes-toggle')?.focus()
    }
    document.addEventListener('keydown', closeOnEscape)
    return () => document.removeEventListener('keydown', closeOnEscape)
  }, [onClose])

  return (
    <aside
      id="workspace-changes-panel"
      className="workspace-changes-panel"
      aria-label={showSwarm ? (isHermes ? '子代理、定时与产物' : 'Swarm、定时与产物') : '定时与产物'}
    >
      <WorkspaceChangesContent
        key={`${session.agent_id}:${session.id}`}
        session={session}
        agent={agent}
        messages={messages}
        swarm={swarm}
        swarmLoading={swarmLoading}
        swarmFetching={swarmFetching}
        swarmError={swarmError}
        onRefreshSwarm={onRefreshSwarm}
        schedules={schedules}
        schedulesLoading={schedulesLoading}
        schedulesError={schedulesError}
        onOpenSession={onOpenSession}
        onClose={onClose}
      />
    </aside>
  )
}
