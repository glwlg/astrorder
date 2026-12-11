import { useState } from 'react'
import { Tabs } from '@mantine/core'
import { DirectTokenUsageView } from './DirectTokenUsageView'
import { AgentUsageView } from './AgentUsageView'
import './analytics.css'

export function AnalyticsPage() {
  const [view, setView] = useState<string | null>('direct')
  return (
    <div className="route-page analytics-page">
      <div className="analytics-topbar">
        <div className="analytics-topbar-inner">
          <Tabs value={view} onChange={setView}>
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
