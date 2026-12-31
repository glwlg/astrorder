import { MantineProvider } from '@mantine/core'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { act, cleanup, render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { MemoryRouter, useLocation } from 'react-router-dom'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { api, type OcxUsageResponse } from '../api/client'
import type { BotGroup, Project } from '../domain/types'
import { useAstrorderStore } from '../state/store'
import { registerBuiltinWorkspacePages } from '../features/extensions/builtinWorkspacePages'
import { extensionRegistry } from '../features/extensions/extensionRegistry'
import {
  WORKSPACE_AGENT_ACCOUNTS_PLUGIN_ID,
  WORKSPACE_ANALYTICS_GATEWAY_PLUGIN_ID,
  WORKSPACE_GROUPS_PLUGIN_ID,
  WORKSPACE_MEETINGS_PLUGIN_ID,
} from '../features/plugins/builtinPlugins'
import { usePluginSettingsStore } from '../features/plugins/pluginSettingsStore'
import { useMeetingSessionStore } from '../features/meetings/meetingSessionStore'
import { normalizePrimaryNavOrder, Sidebar } from './Sidebar'

const zeroSessionProject: Project = {
  id: 'project-row-empty',
  source_id: 'source-remote',
  connection_id: 'ssh-wsl',
  project_id: 'empty-project-id',
  project_name: '无会话项目',
  workspace: '/empty',
  session_count: 0,
  updated_at: '2026-09-07T09:00:00Z',
}

describe('Sidebar project catalog wiring', () => {
  beforeEach(() => {
    localStorage.setItem('astrorder:sidebar-primary-nav-fold', 'expanded')
    usePluginSettingsStore.setState({
      enabledPlugins: {
        [WORKSPACE_GROUPS_PLUGIN_ID]: true,
        [WORKSPACE_ANALYTICS_GATEWAY_PLUGIN_ID]: true,
      },
    })
    const now = new Date()
    const today = `${now.getFullYear()}-${String(now.getMonth() + 1).padStart(2, '0')}-${String(now.getDate()).padStart(2, '0')}`
    vi.spyOn(api, 'getAnalyticsUsage').mockResolvedValue({
      summary: { requests: 999, totalTokens: 99_000_000 },
      days: [
        { date: '2020-01-01', requests: 999, totalTokens: 99_000_000, models: [{ provider: 'openai', model: 'older-model', requests: 999, totalTokens: 99_000_000 }] },
        { date: today, requests: 12, totalTokens: 250_000, models: [
          { provider: 'openai', model: 'gpt-5.6-sol', requests: 8, totalTokens: 200_000 },
          { provider: 'xai', model: 'grok-4.7', requests: 4, totalTokens: 50_000 },
        ] },
      ],
    } as unknown as OcxUsageResponse)
  })
  afterEach(() => { localStorage.removeItem('astrorder:sidebar-primary-nav-fold'); usePluginSettingsStore.getState().reset(); cleanup(); vi.restoreAllMocks(); useAstrorderStore.getState().resetRuntime() })

  function renderSidebar(projects: Project[] = []) {
    return render(
      <MantineProvider>
        <QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}>
          <MemoryRouter>
            <Sidebar sessions={[]} agents={{}} projects={projects} onSelectSession={vi.fn()} />
          </MemoryRouter>
        </QueryClientProvider>
      </MantineProvider>,
    )
  }

  it('forwards zero-session projects to the two-level session rail without a connection parent', () => {
    renderSidebar([zeroSessionProject])

    expect(screen.getByRole('button', { name: /无会话项目.*0 个会话/ })).toBeInTheDocument()
    expect(screen.getByText('ssh-wsl')).toBeInTheDocument()
    expect(screen.queryByText('连接 ssh-wsl')).not.toBeInTheDocument()
  })

  it('shows live group activity outside the group page and stops after completion', async () => {
    const group: BotGroup = { id: 'group-1', name: '群聊', members: [], max_hops: 10, coordination: { status: 'deciding' }, created_at: '', updated_at: '' }
    useAstrorderStore.setState({ botGroups: { [group.id]: group } })
    renderSidebar()
    expect(screen.getByRole('link', { name: '群聊，有任务进行中' })).toHaveAttribute('href', '/groups')
    await userEvent.click(screen.getByRole('button', { name: '暂停群聊任务动效' }))
    expect(screen.getByRole('button', { name: '播放群聊任务动效' }).parentElement).toHaveAttribute('data-paused', 'true')
    expect(screen.getByRole('link', { name: '会话' })).toHaveAttribute('data-active', 'true')
    act(() => useAstrorderStore.getState().applyEvent({ id: 'done', type: 'bot_group.upsert', cursor: 1, agent_id: null, session_id: null, data: { ...group, coordination: { status: 'complete' } } }))
    expect(screen.queryByRole('button', { name: '播放群聊任务动效' })).not.toBeInTheDocument()
    expect(screen.getByRole('link', { name: '群聊' })).toBeInTheDocument()
  })

  it('removes the activity indicator after entering the group page', async () => {
    const group: BotGroup = { id: 'group-1', name: '群聊', members: [], max_hops: 10, coordination: { status: 'running' }, created_at: '', updated_at: '' }
    vi.spyOn(api, 'listBotGroups').mockResolvedValue({ items: [group], count: 1 })
    useAstrorderStore.setState({ botGroups: { [group.id]: group } })
    renderSidebar()
    await userEvent.click(screen.getByRole('link', { name: '群聊，有任务进行中' }))
    expect(screen.queryByRole('button', { name: '暂停群聊任务动效' })).not.toBeInTheDocument()
    expect(screen.getByRole('link', { name: '群聊' })).toHaveAttribute('data-active', 'true')
  })

  it('preloads today’s model usage and shows it when the statistics tab is hovered', async () => {
    renderSidebar()
    await waitFor(() => expect(api.getAnalyticsUsage).toHaveBeenCalledOnce())
    expect(api.getAnalyticsUsage).toHaveBeenCalledWith({ range: 'today', surface: 'all' })

    await userEvent.hover(screen.getByRole('link', { name: '统计' }))
    expect(await screen.findByText('今日模型用量')).toBeInTheDocument()
    expect(screen.getByText('12 次请求')).toBeInTheDocument()
    expect(screen.getByText('25 万 Token')).toBeInTheDocument()
    expect(screen.getByText('gpt-5.6-sol')).toBeInTheDocument()
    expect(screen.getByText('grok-4.7')).toBeInTheDocument()
    expect(screen.queryByText('older-model')).not.toBeInTheDocument()
    expect(api.getAnalyticsUsage).toHaveBeenCalledOnce()
  })

  it('shows today summary models even when hourly series have no models', async () => {
    vi.mocked(api.getAnalyticsUsage).mockResolvedValue({ range: 'today', summary: { requests: 12, totalTokens: 303_000_000 }, models: [{ provider: 'openai', model: 'gpt-6.1-sol', totalTokens: 303_000_000 }], days: [] } as unknown as OcxUsageResponse)
    renderSidebar()
    await userEvent.hover(screen.getByRole('link', { name: '统计' }))
    expect(await screen.findByText('3.03 亿 Token')).toBeInTheDocument()
    expect(screen.getByText('gpt-6.1-sol')).toBeInTheDocument()
    expect(screen.queryByText('暂无模型用量')).not.toBeInTheDocument()
  })

  it('combines equal model names across providers and sorts by combined tokens', async () => {
    vi.mocked(api.getAnalyticsUsage).mockResolvedValue({
      range: 'today', summary: { requests: 12, totalTokens: 800_000 }, days: [],
      models: [
        { provider: 'first', model: 'gemini-3.8-flash', totalTokens: 200_000 },
        { provider: 'first', model: 'gemini-3.8-flash-tiered', totalTokens: 300_000 },
        { provider: 'second', model: 'gemini-3.8-flash', totalTokens: 250_000 },
        { provider: 'second', model: 'other-model', totalTokens: 50_000 },
      ],
    } as unknown as OcxUsageResponse)
    renderSidebar()
    await userEvent.hover(screen.getByRole('link', { name: '统计' }))
    expect(await screen.findByText('80 万 Token')).toBeInTheDocument()
    expect(screen.getAllByText('gemini-3.8-flash')).toHaveLength(1)
    const rows = [...document.querySelectorAll('.sidebar-usage-model')]
    expect(rows.map(row => row.textContent)).toEqual([
      'gemini-3.8-flash45 万', 'gemini-3.8-flash-tiered30 万', 'other-model5 万',
    ])
    expect(screen.getByText('12 次请求')).toBeInTheDocument()
    expect(api.getAnalyticsUsage).toHaveBeenCalledOnce()
  })

  it('keeps navigation usable if gateway usage is unavailable', async () => {
    vi.mocked(api.getAnalyticsUsage).mockRejectedValue(new Error('gateway offline'))
    renderSidebar()
    await userEvent.hover(screen.getByRole('link', { name: '统计' }))
    expect(await screen.findByText('今日用量暂不可用')).toBeInTheDocument()
    expect(screen.getByRole('link', { name: '会话' })).toBeInTheDocument()
  })

  it('returns to the welcome page when clicking 会话 inside an active chat session', async () => {
    function LocationProbe() {
      const location = useLocation()
      return <output data-testid="loc">{`${location.pathname}${location.search}|${Boolean((location.state as { welcome?: boolean } | null)?.welcome)}`}</output>
    }
    render(
      <MantineProvider>
        <QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}>
          <MemoryRouter initialEntries={['/chat/session-1?agent_id=codex']}>
            <Sidebar
              sessions={[]}
              agents={{}}
              activeSessionKey="codex::session-1"
              chatReturnPath="/chat/session-1?agent_id=codex"
              onSelectSession={vi.fn()}
            />
            <LocationProbe />
          </MemoryRouter>
        </QueryClientProvider>
      </MantineProvider>,
    )
    const chatTab = screen.getByRole('link', { name: '会话' })
    expect(chatTab).toHaveAttribute('href', '/chat')
    await userEvent.click(chatTab)
    expect(screen.getByTestId('loc')).toHaveTextContent('/chat|true')
  })

  it('still returns to the last chat session when clicking 会话 from another tab', () => {
    const { container } = render(
      <MantineProvider>
        <QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}>
          <MemoryRouter initialEntries={['/monitor']}>
            <Sidebar
              sessions={[]}
              agents={{}}
              chatReturnPath="/chat/session-1?agent_id=codex"
              onSelectSession={vi.fn()}
            />
          </MemoryRouter>
        </QueryClientProvider>
      </MantineProvider>,
    )
    expect(screen.getByRole('link', { name: '会话' })).toHaveAttribute('href', '/chat/session-1?agent_id=codex')
    expect(container.querySelector('.workspace-sidebar-panel')).toBeInTheDocument()
  })

  it('supports Arc-style collapse toggle and peek pin header on desktop routes with a rail panel', async () => {
    const onToggle = vi.fn()
    const { container, rerender } = render(
      <MantineProvider>
        <QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}>
          <MemoryRouter initialEntries={['/chat']}>
            <Sidebar
              sessions={[]}
              agents={{}}
              onSelectSession={vi.fn()}
              panelCollapsed={false}
              isPeeking={false}
              onTogglePanelCollapse={onToggle}
            />
          </MemoryRouter>
        </QueryClientProvider>
      </MantineProvider>,
    )
    const collapseBtn = screen.getByRole('button', { name: '收起侧边栏' })
    expect(collapseBtn).toHaveAttribute('aria-expanded', 'true')
    await userEvent.click(collapseBtn)
    expect(onToggle).toHaveBeenCalledOnce()

    rerender(
      <MantineProvider>
        <QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}>
          <MemoryRouter initialEntries={['/chat']}>
            <Sidebar
              sessions={[]}
              agents={{}}
              onSelectSession={vi.fn()}
              panelCollapsed={true}
              isPeeking={true}
              onTogglePanelCollapse={onToggle}
            />
          </MemoryRouter>
        </QueryClientProvider>
      </MantineProvider>,
    )
    expect(container.querySelector('.workspace-sidebar')).toHaveClass('is-panel-collapsed', 'is-panel-peeking')
    const pinBtn = screen.getByRole('button', { name: '固定侧栏' })
    expect(pinBtn).toBeInTheDocument()
    expect(pinBtn.textContent?.trim()).toBe('')
  })

  it('preserves hover cards, badges, and canonical nav order when official workspace pages load as ESM plugins', async () => {
    const previousPages = extensionRegistry.getAllPages()
    for (const page of previousPages) {
      extensionRegistry.unregisterPage(page.pluginId, page.id)
    }
    const disposables = [
      extensionRegistry.registerPage({
        pluginId: WORKSPACE_GROUPS_PLUGIN_ID,
        id: 'groups',
        title: '群聊协作',
        navLabel: '群聊',
        path: '/groups',
        order: 50,
        hideInOfficeMode: true,
        hasSecondaryPanel: true,
        showInSidebar: true,
        component: () => null,
        source: 'esm',
      }),
      extensionRegistry.registerPage({
        pluginId: WORKSPACE_ANALYTICS_GATEWAY_PLUGIN_ID,
        id: 'analytics',
        title: '用量统计',
        navLabel: '统计',
        path: '/analytics',
        order: 60,
        hideInOfficeMode: true,
        showInSidebar: true,
        component: () => null,
        source: 'esm',
      }),
      extensionRegistry.registerPage({
        pluginId: WORKSPACE_AGENT_ACCOUNTS_PLUGIN_ID,
        id: 'agentAccounts',
        title: 'Agent 账号管理',
        navLabel: '账号',
        path: '/agent-accounts',
        order: 80,
        hideInOfficeMode: true,
        showInSidebar: true,
        component: () => null,
        source: 'esm',
      }),
      extensionRegistry.registerPage({
        pluginId: WORKSPACE_MEETINGS_PLUGIN_ID,
        id: 'meetings',
        title: '会议纪要与录音',
        navLabel: '会议',
        path: '/meetings',
        order: 100,
        showInSidebar: true,
        component: () => null,
        source: 'esm',
      }),
    ]
    const group: BotGroup = { id: 'group-esm-1', name: '群聊', members: [], max_hops: 10, coordination: { status: 'running' }, created_at: '', updated_at: '' }
    useAstrorderStore.setState({ botGroups: { [group.id]: group } })
    useMeetingSessionStore.setState({ recordState: 'recording' })

    try {
      // Canonical order normalization also migrates legacy ext:workspace-* keys back to canonical IDs
      expect(
        normalizePrimaryNavOrder(
          ['chat', `ext:${WORKSPACE_ANALYTICS_GATEWAY_PLUGIN_ID}:analytics`, `ext:${WORKSPACE_AGENT_ACCOUNTS_PLUGIN_ID}:agentAccounts`],
          ['chat', 'bots', 'inbox', 'groups', 'analytics', 'agentAccounts', 'meetings'],
        ).slice(0, 3),
      ).toEqual(['chat', 'analytics', 'agentAccounts'])

      const { container } = renderSidebar()

      // 1. Analytics hover card works for ESM workspace-analytics-gateway
      await userEvent.hover(screen.getByRole('link', { name: '统计' }))
      expect(await screen.findByText('今日模型用量')).toBeInTheDocument()

      // 2. Agent accounts hover card works for ESM workspace-agent-accounts
      await userEvent.hover(screen.getByRole('link', { name: '账号' }))
      expect(await screen.findByText('选择会话后可查看对应平台的账号额度。')).toBeInTheDocument()

      // 3. Groups live task indicator & meetings recording dot work for ESM workspace plugins
      expect(screen.getByRole('link', { name: '群聊，有任务进行中' })).toBeInTheDocument()
      expect(container.querySelector('.sidebar-meeting-rec-dot')).toBeInTheDocument()
    } finally {
      useMeetingSessionStore.setState({ recordState: 'idle' })
      for (const d of disposables) d.dispose()
      registerBuiltinWorkspacePages()
    }
  })
})
