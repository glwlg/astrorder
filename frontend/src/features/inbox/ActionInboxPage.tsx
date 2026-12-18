import { useNavigate } from 'react-router-dom'
import { useRouteQuerySync } from '../../hooks/useRouteQuerySync'
import { ActionInboxView, type InboxFilter } from './ActionInboxView'

const VALID_INBOX_FILTERS = new Set<InboxFilter>([
  'all',
  'today',
  'todo',
  'meeting',
  'schedule',
  'agent',
  'done',
])

function parseInboxFilter(raw: string | null): InboxFilter {
  return raw && VALID_INBOX_FILTERS.has(raw as InboxFilter) ? (raw as InboxFilter) : 'all'
}

export function ActionInboxPage() {
  const navigate = useNavigate()
  const { searchParams, patchParams } = useRouteQuerySync({
    routePrefix: ['/inbox', '/mobile/inbox'],
  })
  const activeFilter = parseInboxFilter(searchParams.get('tab'))
  return (
    <div className="route-page action-inbox-page">
      <ActionInboxView
        initialFilter={activeFilter}
        onFilterChange={(next) => {
          patchParams({ tab: next === 'all' ? null : next })
        }}
        onOpenSession={(agentId, sessionId) => {
          navigate(`/chat/${encodeURIComponent(sessionId)}?agent_id=${encodeURIComponent(agentId)}`)
        }}
      />
    </div>
  )
}
