import { MantineProvider } from '@mantine/core'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { cleanup, fireEvent, render, screen, waitFor, within } from '@testing-library/react'
import { MemoryRouter, Route, Routes } from 'react-router-dom'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { api } from '../../api/client'
import { useAstrorderStore } from '../../state/store'
import { StudioFloorPage } from './StudioFloorPage'
import { STUDIO_SKIN_STORAGE_KEY } from './studioFloorModel'

function renderStudioPage() {
  const queryClient = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  })
  return render(
    <QueryClientProvider client={queryClient}>
      <MantineProvider>
        <MemoryRouter initialEntries={['/studio']}>
          <Routes>
            <Route path="/studio" element={<StudioFloorPage />} />
            <Route path="/chat/:sessionId" element={<div data-testid="chat-route">Chat Destination</div>} />
          </Routes>
        </MemoryRouter>
      </MantineProvider>
    </QueryClientProvider>,
  )
}

describe('StudioFloorPage (2.5D Real Workstation Hall)', () => {
  beforeEach(() => {
    vi.restoreAllMocks()
    localStorage.clear()
    vi.spyOn(api, 'getSessionSwarm').mockResolvedValue({
      active: false,
      supported: false,
      available: false,
      kind: 'none',
      title: '',
      coordinator_session_id: '',
      current_session_id: '',
      is_coordinator: false,
      summary: {
        total: 0,
        working: 0,
        waiting: 0,
        stopped: 0,
        killed: 0,
      },
      members: [],
      board: [],
    })
  })

  afterEach(() => {
    cleanup()
    useAstrorderStore.setState({
      agents: {},
      sessions: {},
      tasks: {},
      approvals: {},
    })
  })

  it('renders route-page shell, groups active sessions with subagents in project desk islands, and seats idle sessions in coffee lounge', async () => {
    const now = Date.now()
    const recentIso = new Date(now - 2 * 60 * 1000).toISOString()
    const idleOldIso = new Date(now - 3 * 60 * 60 * 1000).toISOString()

    useAstrorderStore.setState({
      agents: {
        'agy-ssh': {
          id: 'agy-ssh',
          kind: 'antigravity',
          name: 'Antigravity',
          status: 'ready',
          capabilities: ['chat', 'approvals'],
          limitation: null,
        },
        'codex-local': {
          id: 'codex-local',
          kind: 'codex',
          name: 'Codex',
          status: 'ready',
          capabilities: ['chat', 'approvals'],
          limitation: null,
        },
      },
      sessions: {
        'agy-ssh::main-ops': {
          id: 'main-ops',
          agent_id: 'agy-ssh',
          title: '统一监控',
          project_name: 'OpsCore',
          workspace: '/home/luwei/workspace/OpsCore',
          status: 'waiting_approval',
          updated_at: recentIso,
        },
        'codex-local::deleg-worker': {
          id: 'deleg-worker',
          agent_id: 'codex-local',
          title: '告警中心委派',
          project_name: 'OpsCore',
          workspace: '/home/luwei/workspace/OpsCore',
          status: 'running',
          delegation_parent_agent_id: 'agy-ssh',
          delegation_parent_session_id: 'main-ops',
          updated_at: recentIso,
        },
        'codex-local::idle-coffee': {
          id: 'idle-coffee',
          agent_id: 'codex-local',
          title: '老项目日常维护',
          project_name: 'LegacyApp',
          workspace: '/home/luwei/workspace/LegacyApp',
          status: 'idle',
          updated_at: idleOldIso,
        },
        'codex-local::archived-sess': {
          id: 'archived-sess',
          agent_id: 'codex-local',
          title: '已归档历史',
          project_name: 'LegacyApp',
          workspace: '/home/luwei/workspace/LegacyApp',
          status: 'idle',
          archived: true,
          updated_at: idleOldIso,
        },
      },
      tasks: {
        'agy-ssh::main-ops::sub-task-1': {
          id: 'sub-task-1',
          agent_id: 'agy-ssh',
          session_id: 'main-ops',
          kind: 'subagent',
          title: '源码检索小分队',
          status: 'running',
          progress: { role: 'Codebase Researcher' },
          command: null,
          logs: [{ id: 'l1', text: '正在检索告警规则表', level: 'info', created_at: recentIso }],
          target_id: null,
          created_at: recentIso,
          updated_at: recentIso,
        },
      },
      approvals: {
        'ap-1': {
          id: 'ap-1',
          agent_id: 'agy-ssh',
          session_id: 'main-ops',
          title: '执行重启告警网关命令',
          detail: 'systemctl restart alert-gateway',
          state: 'pending',
          target_id: 'ap-1',
          data: {},
        },
      },
    })

    const approveSpy = vi.spyOn(api, 'createCommand').mockResolvedValue({
      id: 'cmd-ap-1',
      agent_id: 'agy-ssh',
      session_id: 'main-ops',
      action: 'approve',
      state: 'accepted',
      text: '',
      attachments: [],
      created_at: recentIso,
      error: null,
      target_id: 'ap-1',
    })

    const { container } = renderStudioPage()

    // AGENTS.md mandatory shell check: .route-page + outer scroll container + real illustrated 2.5D studio assets
    const routeRoot = container.querySelector('.route-page.studio-floor-page')
    expect(routeRoot).not.toBeNull()
    expect(container.querySelector('.sf-room-backdrop')).not.toBeNull()
    expect(container.querySelector('.sf-wall-clock')).not.toBeNull()
    expect(container.querySelector('.sf-rug-sprite')).not.toBeNull()
    expect(container.querySelector('.sf-desk-sprite')).not.toBeNull()
    expect(container.querySelector('.sf-chair-sprite')).not.toBeNull()
    expect(container.querySelector('.sf-bistro-sprite')).not.toBeNull()

    // Main project zone renders with organic non-rectangular shape & palette + lead + subagents
    const opsIsland = screen.getByRole('region', { name: 'OpsCore 工位区' })
    expect(opsIsland.getAttribute('data-zone-shape')).toMatch(/^(oval|round|pill|arch|pebble)$/)
    expect(opsIsland.getAttribute('data-zone-palette')).toMatch(/^(sage|terracotta|slate|ochre|lavender)$/)
    expect(within(opsIsland).getByText('统一监控')).toBeInTheDocument()
    expect(within(opsIsland).getByText('告警中心委派')).toBeInTheDocument()
    expect(within(opsIsland).getByText('源码检索小分队')).toBeInTheDocument()

    // Idle session > 30m sits in Tea & Coffee Lounge; archived session is excluded
    const lounge = screen.getByRole('complementary', { name: '茶水休憩区' })
    expect(within(lounge).getByText('老项目日常维护')).toBeInTheDocument()
    expect(screen.queryByText('已归档历史')).toBeNull()

    // Single click opens workstation detail card with inline approvals, subagents, and skin picker
    const leadDeskBtn = within(opsIsland).getByRole('button', { name: /统一监控/ })
    fireEvent.click(leadDeskBtn)

    const detailCard = await screen.findByRole('dialog', { name: '工位详情卡' })
    expect(within(detailCard).getByText('执行重启告警网关命令')).toBeInTheDocument()
    expect(within(detailCard).getByText('协同子代理 (2)')).toBeInTheDocument()

    // Inline approval triggers api.createCommand with action='approve'
    fireEvent.click(within(detailCard).getByRole('button', { name: '批准' }))
    await waitFor(() => {
      expect(approveSpy).toHaveBeenCalledWith(
        expect.objectContaining({
          agent_id: 'agy-ssh',
          session_id: 'main-ops',
          action: 'approve',
          target_id: 'ap-1',
        }),
      )
    })

    // Switching skin persists to shared astrorder:collab-stage-skins storage
    fireEvent.click(within(detailCard).getByRole('button', { name: '柴宝' }))
    const savedSkins = JSON.parse(localStorage.getItem(STUDIO_SKIN_STORAGE_KEY) || '{}')
    expect(savedSkins['agy-ssh::main-ops']).toBe('mochi')

    // Double click navigates directly into the chat session
    fireEvent.doubleClick(leadDeskBtn)
    expect(await screen.findByTestId('chat-route')).toBeInTheDocument()
  })

  it('supports filtering by working_only and toggling lounge return-to-desks', () => {
    const now = Date.now()
    const oldIso = new Date(now - 2 * 60 * 60 * 1000).toISOString()

    useAstrorderStore.setState({
      agents: {
        'codex-local': {
          id: 'codex-local',
          kind: 'codex',
          name: 'Codex',
          status: 'ready',
          capabilities: ['chat'],
          limitation: null,
        },
      },
      sessions: {
        'codex-local::run-1': {
          id: 'run-1',
          agent_id: 'codex-local',
          title: '正在编译后端',
          project_name: 'Core',
          workspace: '/ws/Core',
          status: 'running',
          updated_at: new Date(now - 60_000).toISOString(),
        },
        'codex-local::idle-1': {
          id: 'idle-1',
          agent_id: 'codex-local',
          title: '待命文档会话',
          project_name: 'Docs',
          workspace: '/ws/Docs',
          status: 'idle',
          updated_at: oldIso,
        },
      },
      tasks: {},
      approvals: {},
    })

    renderStudioPage()
    // Lounge initially holds idle session
    expect(within(screen.getByRole('complementary', { name: '茶水休憩区' })).getByText('待命文档会话')).toBeInTheDocument()

    // Switch to working_only -> hides idle session & lounge
    fireEvent.click(screen.getByRole('tab', { name: '仅运行中' }))
    expect(screen.queryByRole('complementary', { name: '茶水休憩区' })).toBeNull()
    expect(screen.queryByText('待命文档会话')).toBeNull()
    expect(screen.getByText('正在编译后端')).toBeInTheDocument()

    // Switch back and recall everyone from lounge back to their project desks
    fireEvent.click(screen.getByRole('tab', { name: '活跃优先' }))
    fireEvent.click(screen.getByRole('button', { name: '茶水间已开' }))
    expect(screen.queryByRole('complementary', { name: '茶水休憩区' })).toBeNull()
    expect(within(screen.getByRole('region', { name: 'Docs 工位区' })).getByText('待命文档会话')).toBeInTheDocument()
  })
})
