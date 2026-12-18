import { useEffect, useState } from 'react'
import { Tabs } from '@mantine/core'
import { OptionalRouteQuery, type RouteQueryHandle } from '../../hooks/useRouteQuerySync'
import { DirectTokenUsageView } from './DirectTokenUsageView'
import { AgentUsageView } from './AgentUsageView'
import './analytics.css'

function AnalyticsPageContent({ routeQuery }: { routeQuery: RouteQueryHandle }) {
  const urlTab = routeQuery.searchParams.get('tab') === 'agent' ? 'agent' : 'direct'
  const [view, setView] = useState<string | null>(urlTab)

  useEffect(() => {
    if (!routeQuery.enabled) return
    setView(urlTab)
  }, [routeQuery.enabled, urlTab])

  const handleViewChange = (next: string | null) => {
    const resolved = next === 'agent' ? 'agent' : 'direct'
    setView(resolved)
    routeQuery.patchParams({ tab: resolved === 'direct' ? null : resolved })
  }

  return (
    <div className="route-page analytics-page">
      <div className="analytics-topbar">
        <div className="analytics-topbar-inner">
          <Tabs value={view} onChange={handleViewChange}>
            <Tabs.List>
              <Tabs.Tab value="direct">会话 Token</Tabs.Tab>
              <Tabs.Tab value="agent">CLI 使用</Tabs.Tab>
            </Tabs.List>
          </Tabs>
        </div>
      </div>
      {view === 'agent' ? <AgentUsageView /> : <DirectTokenUsageView />}
    </div>
  )
}

export function AnalyticsPage() {
  return (
    <OptionalRouteQuery routePrefix={['/analytics', '/mobile/analytics']}>
      {(routeQuery) => <AnalyticsPageContent routeQuery={routeQuery} />}
    </OptionalRouteQuery>
  )
}
