import { MantineProvider } from '@mantine/core'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react'
import { useEffect } from 'react'
import { MemoryRouter, Route, Routes, useLocation } from 'react-router-dom'
import { afterEach, describe, expect, it, vi } from 'vitest'
import { api } from '../api/client'
import { learningApi } from '../api/learning'
import { AnalyticsPage } from '../features/analytics/AnalyticsPage'
import { BackupsPage } from '../features/backups/BackupsPage'
import { ActionInboxPage } from '../features/inbox/ActionInboxPage'
import { LearningRadarPage } from '../features/learning/LearningRadarPage'
import { PluginsPage } from '../features/plugins/PluginsPage'
import { StandaloneSettingsPage } from '../features/settings/SettingsWorkbench'
import { applyQueryParamPatch, OptionalRouteQuery } from './useRouteQuerySync'

function LocationCapture({ onChange }: { onChange: (fullPath: string) => void }) {
  const loc = useLocation()
  useEffect(() => {
    onChange(`${loc.pathname}${loc.search}${loc.hash}`)
  }, [loc.hash, loc.pathname, loc.search, onChange])
  return null
}

afterEach(() => {
  cleanup()
  vi.restoreAllMocks()
})

describe('useRouteQuerySync', () => {
  it('applyQueryParamPatch adds, updates, removes, and detects no-op patches', () => {
    const base = new URLSearchParams('tab=council&realm=realm_life')
    const same = applyQueryParamPatch(base, { tab: 'council', realm: 'realm_life' })
    expect(same.changed).toBe(false)

    const updated = applyQueryParamPatch(base, { tab: 'codex', realm: null, codex: 'knowledge' })
    expect(updated.changed).toBe(true)
    expect(updated.next.get('tab')).toBe('codex')
    expect(updated.next.get('realm')).toBeNull()
    expect(updated.next.get('codex')).toBe('knowledge')
  })

  it('OptionalRouteQuery works outside a Router and isolates updates by routePrefix', () => {
    render(
      <OptionalRouteQuery routePrefix="/plugins">
        {(q) => <div data-testid="no-router">{String(q.enabled)}</div>}
      </OptionalRouteQuery>,
    )
    expect(screen.getByTestId('no-router')).toHaveTextContent('false')
    cleanup()

    let captured = '/chat/session-1?agent_id=a1'
    render(
      <MemoryRouter initialEntries={[captured]}>
        <LocationCapture onChange={(p) => { captured = p }} />
        <OptionalRouteQuery routePrefix="/plugins">
          {(q) => (
            <button
              type="button"
              onClick={() => q.patchParams({ tab: 'marketplace' })}
              data-testid="patch-btn"
            >
              {String(q.enabled)}
            </button>
          )}
        </OptionalRouteQuery>
      </MemoryRouter>,
    )
    expect(screen.getByTestId('patch-btn')).toHaveTextContent('false')
    fireEvent.click(screen.getByTestId('patch-btn'))
    expect(captured).toBe('/chat/session-1?agent_id=a1')
  })

  it('persists AnalyticsPage sub-tab across simulated Ctrl+R reload', async () => {
    vi.spyOn(api, 'getAnalyticsUsage').mockResolvedValue({
      range: '7d',
      summary: { totalTokens: 0, requests: 0 },
      models: [],
      days: [],
    } as never)
    vi.spyOn(api, 'getAgentUsage').mockResolvedValue({
      range: '7d',
      summary: { total_calls: 0, succeeded_calls: 0, failed_calls: 0, active_agents: 0 },
      agents: [],
      capabilities: [],
      days: [],
    } as never)

    let currentUrl = '/analytics'
    const renderAt = (url: string) =>
      render(
        <MantineProvider>
          <MemoryRouter initialEntries={[url]}>
            <LocationCapture onChange={(p) => { currentUrl = p }} />
            <Routes>
              <Route path="/analytics" element={<AnalyticsPage />} />
            </Routes>
          </MemoryRouter>
        </MantineProvider>,
      )

    const view = renderAt(currentUrl)
    fireEvent.click(screen.getByRole('tab', { name: 'CLI 使用' }))
    await waitFor(() => expect(currentUrl).toBe('/analytics?tab=agent'))

    // Simulate Ctrl+R hard reload at the current URL
    view.unmount()
    renderAt(currentUrl)
    expect(screen.getByRole('tab', { name: 'CLI 使用' })).toHaveAttribute('aria-selected', 'true')
  })

  it('persists ActionInboxPage filter tab across simulated Ctrl+R reload', async () => {
    vi.spyOn(api, 'listTodos').mockResolvedValue({ items: [] } as never)
    vi.spyOn(api, 'listMeetings').mockResolvedValue({ items: [] } as never)
    vi.spyOn(api, 'listSessionSchedules').mockResolvedValue({ items: [] } as never)

    let currentUrl = '/inbox'
    const renderAt = (url: string) => {
      const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } })
      return render(
        <MantineProvider>
          <QueryClientProvider client={qc}>
            <MemoryRouter initialEntries={[url]}>
              <LocationCapture onChange={(p) => { currentUrl = p }} />
              <Routes>
                <Route path="/inbox" element={<ActionInboxPage />} />
              </Routes>
            </MemoryRouter>
          </QueryClientProvider>
        </MantineProvider>,
      )
    }

    const view = renderAt(currentUrl)
    fireEvent.click(screen.getByRole('tab', { name: /已完成/ }))
    await waitFor(() => expect(currentUrl).toBe('/inbox?tab=done'))

    view.unmount()
    renderAt(currentUrl)
    expect(screen.getByRole('tab', { name: /已完成/ })).toHaveAttribute('aria-selected', 'true')
  })

  it('persists LearningRadarPage sub-tab across simulated Ctrl+R reload', async () => {
    vi.spyOn(api, 'listBots').mockResolvedValue({ items: [] } as never)
    vi.spyOn(learningApi, 'getOverview').mockResolvedValue({
      config: { enabled: false, lookback_days: 7, weekday: 1, hour: 9, minute: 0 },
      stats: { open_count: 0, due_review_count: 0, mastered_count: 0, recent_runs: 0 },
      topics: [],
      review_queue: [],
      mastered: [],
      runs: [],
    } as never)

    let currentUrl = '/learning'
    const renderAt = (url: string) => {
      const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } })
      return render(
        <MantineProvider>
          <QueryClientProvider client={qc}>
            <MemoryRouter initialEntries={[url]}>
              <LocationCapture onChange={(p) => { currentUrl = p }} />
              <Routes>
                <Route path="/learning" element={<LearningRadarPage />} />
              </Routes>
            </MemoryRouter>
          </QueryClientProvider>
        </MantineProvider>,
      )
    }

    const view = renderAt(currentUrl)
    fireEvent.click(await screen.findByRole('button', { name: /复习队列/ }))
    await waitFor(() => expect(currentUrl).toBe('/learning?tab=review'))

    view.unmount()
    renderAt(currentUrl)
    const reviewBtn = await screen.findByRole('button', { name: /复习队列/ })
    expect(reviewBtn).toHaveClass('is-active')
  })

  it('persists BackupsPage selected job across simulated Ctrl+R reload', async () => {
    const jobs = [
      {
        id: 'job-a',
        name: '任务 A',
        connection_id: 'local',
        target_name: '本机',
        target_kind: 'local',
        source_path: '/src/a',
        destination_dir: '/dst/a',
        version_count: 1,
        enabled: true,
        is_running: false,
      },
      {
        id: 'job-b',
        name: '任务 B',
        connection_id: 'local',
        target_name: '本机',
        target_kind: 'local',
        source_path: '/src/b',
        destination_dir: '/dst/b',
        version_count: 2,
        enabled: true,
        is_running: false,
      },
    ]
    vi.spyOn(api, 'listBackupTargets').mockResolvedValue({ items: [] } as never)
    vi.spyOn(api, 'listBackupJobs').mockResolvedValue({ items: jobs } as never)
    vi.spyOn(api, 'listBackupVersions').mockResolvedValue({ items: [] } as never)

    let currentUrl = '/backups'
    const renderAt = (url: string) => {
      const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } })
      return render(
        <MantineProvider>
          <QueryClientProvider client={qc}>
            <MemoryRouter initialEntries={[url]}>
              <LocationCapture onChange={(p) => { currentUrl = p }} />
              <Routes>
                <Route path="/backups" element={<BackupsPage />} />
              </Routes>
            </MemoryRouter>
          </QueryClientProvider>
        </MantineProvider>,
      )
    }

    const view = renderAt(currentUrl)
    const jobBCards = await screen.findAllByText('任务 B')
    fireEvent.click(jobBCards[0])
    await waitFor(() => expect(currentUrl).toBe('/backups?job=job-b'))

    view.unmount()
    renderAt(currentUrl)
    const reloadedCards = await screen.findAllByText('任务 B')
    const listCard = reloadedCards.map((el) => el.closest('.backup-job-card')).find(Boolean)
    expect(listCard).toHaveClass('is-selected')
  })

  it('persists PluginsPage category tab on /plugins and uses ?sub= inside /settings?tab=plugins', async () => {
    vi.spyOn(api, 'getPluginSettings').mockResolvedValue({ enabled: {}, configs: {} } as never)
    vi.spyOn(api, 'getToolchainStatus').mockResolvedValue({ items: [] } as never)

    let currentUrl = '/plugins'
    const renderAt = (url: string) => {
      const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } })
      return render(
        <MantineProvider>
          <QueryClientProvider client={qc}>
            <MemoryRouter initialEntries={[url]}>
              <LocationCapture onChange={(p) => { currentUrl = p }} />
              <Routes>
                <Route path="/plugins" element={<PluginsPage />} />
                <Route path="/settings" element={<StandaloneSettingsPage />} />
              </Routes>
            </MemoryRouter>
          </QueryClientProvider>
        </MantineProvider>,
      )
    }

    const view = renderAt(currentUrl)
    fireEvent.click(screen.getByRole('tab', { name: /插件商店/ }))
    await waitFor(() => expect(currentUrl).toBe('/plugins?tab=marketplace'))

    view.unmount()
    renderAt(currentUrl)
    expect(screen.getByRole('tab', { name: /插件商店/ })).toHaveAttribute('aria-selected', 'true')
  })

  it('persists StandaloneSettingsPage tab and PluginsPage ?sub= tab without param collision', async () => {
    vi.spyOn(api, 'getPluginSettings').mockResolvedValue({ enabled: {}, configs: {} } as never)
    vi.spyOn(api, 'getToolchainStatus').mockResolvedValue({ items: [] } as never)

    let currentUrl = '/settings'
    const renderAt = (url: string) => {
      const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } })
      return render(
        <MantineProvider>
          <QueryClientProvider client={qc}>
            <MemoryRouter initialEntries={[url]}>
              <LocationCapture onChange={(p) => { currentUrl = p }} />
              <Routes>
                <Route path="/settings" element={<StandaloneSettingsPage />} />
              </Routes>
            </MemoryRouter>
          </QueryClientProvider>
        </MantineProvider>,
      )
    }

    const view = renderAt(currentUrl)
    fireEvent.click(await screen.findByRole('tab', { name: '功能与插件' }))
    await waitFor(() => expect(currentUrl).toBe('/settings?tab=plugins'))

    const marketTab = await screen.findByRole('tab', { name: /插件商店/ })
    fireEvent.click(marketTab)
    await waitFor(() => expect(currentUrl).toBe('/settings?tab=plugins&sub=marketplace'))

    view.unmount()
    renderAt(currentUrl)
    expect(await screen.findByRole('tab', { name: '功能与插件' })).toHaveAttribute('aria-selected', 'true')
    expect(await screen.findByRole('tab', { name: /插件商店/ })).toHaveAttribute('aria-selected', 'true')
  })
})
