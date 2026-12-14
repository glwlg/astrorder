import { MantineProvider } from '@mantine/core'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { act, cleanup, fireEvent, render, screen, waitFor, within } from '@testing-library/react'
import { MemoryRouter, Route, Routes, useNavigate } from 'react-router-dom'
import { afterEach, expect, it, vi } from 'vitest'
import { api } from '../../api/client'
import { selectMessages, useAstrorderStore } from '../../state/store'
import { ChatPage } from './ChatPage'
import { useSidecarStore } from '../sidecar/sidecarStore'
import { usePluginSettingsStore } from '../plugins/pluginSettingsStore'
import { WORKSPACE_COLLAB_STAGE_PLUGIN_ID } from '../plugins/builtinPlugins'
import { setProjectOfficeMode } from '../office/officeWorkspaceMode'

function Switcher() {
  const navigate = useNavigate()
  return <>{[['codex', 'one'], ['codex', 'two'], ['hermes', 'one']].map(([agent, id]) => <button key={`${agent}/${id}`} onClick={() => navigate(`/chat/${id}?agent_id=${agent}`)}>{agent}/{id}</button>)}</>
}
afterEach(() => { cleanup(); vi.restoreAllMocks() })

it.each(['?agent_id=remote-agy', ''])('redirects a disconnected session link %s without fetching history', async (search) => {
  const store = useAstrorderStore.getState()
  store.resetRuntime()
  store.hydrateBootstrap({
    protocol_version: 1, cursor: 1, disabled_agent_connections: ['remote:antigravity'],
    agents: [{ id: 'remote-agy', name: 'Antigravity', kind: 'antigravity-ssh', connection_id: 'remote', status: 'disconnected', capabilities: [], limitation: null }],
    sessions: [{ id: 'archived', agent_id: 'remote-agy', title: '远程会话', workspace: null, status: 'idle', updated_at: '2026-10-14T00:00:00Z' }],
  })
  const sync = vi.spyOn(api, 'syncSession')
  const history = vi.spyOn(api, 'getMessages')
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } })
  render(
    <MantineProvider>
      <QueryClientProvider client={client}>
        <MemoryRouter initialEntries={[`/chat/archived${search}`]}>
          <Routes>
            <Route path="/chat/:sessionId" element={<ChatPage />} />
            <Route path="/chat" element={<h1>会话首页</h1>} />
          </Routes>
        </MemoryRouter>
      </QueryClientProvider>
    </MantineProvider>,
  )
  expect(await screen.findByRole('heading', { name: '会话首页' })).toBeInTheDocument()
  expect(sync).not.toHaveBeenCalled()
  expect(history).not.toHaveBeenCalled()
  client.clear()
})

it.each([
  ['parent', 'codex', 'subagent'],
  ['child', 'codex', 'subagent'],
  ['parent', 'hermes', 'hermes'],
  ['child', 'hermes', 'hermes'],
])('does not label a %s conversation as handed off after scheduling a %s %s session', async (selectedId, childAgentId, nativeKind) => {
  useAstrorderStore.getState().resetRuntime()
  const date = '2026-10-14T00:00:00Z'
  useAstrorderStore.getState().hydrateBootstrap({ protocol_version: 1, cursor: 0,
    agents: ['codex', 'hermes'].map(id => ({ id, name: id, kind: id, status: 'ready', capabilities: ['chat'], limitation: null })),
    sessions: [
      { id: 'parent', agent_id: 'codex', title: '主星调度', workspace: null, status: 'running', updated_at: date },
      { id: 'child', agent_id: childAgentId, title: '伴星执行', workspace: null, status: 'running', updated_at: date,
        native_kind: nativeKind, parent_agent_id: 'codex', parent_session_id: 'parent',
        handoff_from_agent_id: 'codex', handoff_from_session_id: 'parent', handoff_context: null },
    ],
  })
  vi.spyOn(api, 'getMessages').mockResolvedValue({ items: [], next_cursor: null })
  vi.spyOn(api, 'getCommands').mockResolvedValue({ items: [] })
  vi.spyOn(api, 'getTasks').mockResolvedValue({ items: [] })
  vi.spyOn(api, 'getSessionModel').mockResolvedValue({ model: 'model', provider: 'provider' })
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } })
  const selectedAgentId = selectedId === 'parent' ? 'codex' : childAgentId
  render(<MantineProvider><QueryClientProvider client={client}><MemoryRouter initialEntries={[`/chat/${selectedId}?agent_id=${selectedAgentId}`]}><Routes><Route path="/chat/:sessionId" element={<ChatPage />} /></Routes></MemoryRouter></QueryClientProvider></MantineProvider>)
  expect(await screen.findByRole('heading', { level: 2, name: selectedId === 'parent' ? '主星调度' : '伴星执行' })).toBeInTheDocument()
  expect(screen.queryByRole('button', { name: /已转交至|转交自|^来自 / })).not.toBeInTheDocument()
  client.clear()
})

it('uses the same placeholder display title as the session rail and updates after generated naming', async () => {
  useAstrorderStore.getState().resetRuntime()
  useSidecarStore.setState({ isOpen: false })
  const session = { id: 'title', agent_id: 'codex', title: 'New Session', workspace: '/workspace/ExampleProject', status: 'idle' as const, updated_at: '2026-10-14T00:00:00Z' }
  useAstrorderStore.getState().hydrateBootstrap({ protocol_version: 1, cursor: 0, agents: [], sessions: [session] })
  vi.spyOn(api, 'syncSession').mockResolvedValue(session)
  vi.spyOn(api, 'getMessages').mockResolvedValue({ items: [], next_cursor: null })
  vi.spyOn(api, 'getCommands').mockResolvedValue({ items: [] })
  vi.spyOn(api, 'getTasks').mockResolvedValue({ items: [] })
  vi.spyOn(api, 'listSessionSchedules').mockResolvedValue({ items: [] })
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } })
  render(<MantineProvider><QueryClientProvider client={client}><MemoryRouter initialEntries={['/chat/title?agent_id=codex']}><Routes><Route path="/chat/:sessionId" element={<ChatPage />} /></Routes></MemoryRouter></QueryClientProvider></MantineProvider>)
  expect(await screen.findByRole('heading', { level: 2, name: 'ExampleProject' })).toBeInTheDocument()
  const toggle = screen.getByRole('button', { name: '展开工作台侧边栏' })
  expect(toggle).toHaveAttribute('aria-expanded', 'false')
  fireEvent.click(toggle)
  expect(screen.getByRole('button', { name: '收起工作台侧边栏' })).toHaveAttribute('aria-expanded', 'true')
  expect(screen.getByText('推荐工作区')).toBeInTheDocument()
  expect(document.querySelector('#workspace-changes-panel')).toBeNull()
  expect(useSidecarStore.getState().tabs.some(tab => tab.type === 'details')).toBe(false)
  fireEvent.click(screen.getByRole('button', { name: '收起工作台侧边栏' }))
  expect(screen.getByRole('button', { name: '展开工作台侧边栏' })).toHaveAttribute('aria-expanded', 'false')
  const layoutColumns = (document.querySelector('.chat-layout') as HTMLElement).style.gridTemplateColumns
  const sidecarBefore = useSidecarStore.getState()
  fireEvent.click(screen.getByRole('button', { name: '打开定时与产物悬浮面板' }))
  expect(await screen.findByRole('complementary', { name: '定时与产物' })).toBeInTheDocument()
  expect(document.querySelector('#session-sidecar #workspace-changes-panel')).toBeNull()
  expect((document.querySelector('.chat-layout') as HTMLElement).style.gridTemplateColumns).toBe(layoutColumns)
  expect(useSidecarStore.getState().isOpen).toBe(false)
  expect(useSidecarStore.getState().tabs).toEqual(sidecarBefore.tabs)
  expect(useSidecarStore.getState().activeTabId).toBe(sidecarBefore.activeTabId)
  fireEvent.click(screen.getByRole('button', { name: '收起面板' }))
  expect(document.querySelector('#workspace-changes-panel')).toBeNull()
  await act(async () => {
    await client.ensureQueryData({ queryKey: ['astrorder', 'session-sync', 'codex', 'title'], queryFn: () => api.syncSession('title', 'codex') })
    await new Promise(resolve => setTimeout(resolve, 0))
  })
  act(() => useAstrorderStore.getState().applyEvent({ id: 'title-ready', cursor: 1, type: 'session.upsert', agent_id: 'codex', session_id: 'title', data: { ...session, title: '同步部署提示优化' } }))
  expect(await screen.findByRole('heading', { level: 2, name: '同步部署提示优化' })).toBeInTheDocument()
  client.clear()
})

it('keeps a genuine handoff link separate from scheduled children and opens the exact conversation', async () => {
  useAstrorderStore.getState().resetRuntime()
  const date = '2026-10-14T00:00:00Z'
  const source = { id: 'source', agent_id: 'codex', title: '交接来源', workspace: null, status: 'idle' as const, updated_at: date }
  const scheduled = { ...source, id: 'child', title: '协作伴星', handoff_from_agent_id: source.agent_id, handoff_from_session_id: source.id }
  const transferred = { ...scheduled, agent_id: 'hermes', id: 'transferred', title: '交接目标', handoff_context: '交接摘要' }
  useAstrorderStore.getState().hydrateBootstrap({ protocol_version: 1, cursor: 0,
    agents: ['codex', 'hermes'].map(id => ({ id, name: id, kind: id, status: 'ready', capabilities: ['chat'], limitation: null })),
    sessions: [source, scheduled, transferred],
  })
  vi.spyOn(api, 'getMessages').mockResolvedValue({ items: [], next_cursor: null })
  vi.spyOn(api, 'getCommands').mockResolvedValue({ items: [] })
  vi.spyOn(api, 'getTasks').mockResolvedValue({ items: [] })
  vi.spyOn(api, 'getSessionModel').mockResolvedValue({ model: 'model', provider: 'provider' })
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } })
  render(<MantineProvider><QueryClientProvider client={client}><MemoryRouter initialEntries={['/chat/source?agent_id=codex']}><Routes><Route path="/chat/:sessionId" element={<ChatPage />} /></Routes></MemoryRouter></QueryClientProvider></MantineProvider>)
  expect(await screen.findByRole('heading', { level: 2, name: '交接来源' })).toBeInTheDocument()
  expect(screen.queryByRole('button', { name: /已转交至|转交自/ })).not.toBeInTheDocument()
  fireEvent.click(screen.getByRole('button', { name: '打开会话详情' }))
  fireEvent.click(await screen.findByRole('button', { name: '已转交至 Hermes' }))
  expect(await screen.findByRole('heading', { level: 2, name: '交接目标' })).toBeInTheDocument()
  expect(screen.queryByRole('button', { name: /已转交至|转交自/ })).not.toBeInTheDocument()
  fireEvent.click(screen.getByRole('button', { name: '打开会话详情' }))
  fireEvent.click(await screen.findByRole('button', { name: '转交自 Codex' }))
  expect(await screen.findByRole('heading', { level: 2, name: '交接来源' })).toBeInTheDocument()
  client.clear()
})

it('stops a child from parent task details using the exact child command scope', async () => {
  useAstrorderStore.getState().resetRuntime()
  const date = '2026-10-13T00:00:00Z'
  useAstrorderStore.getState().hydrateBootstrap({ protocol_version: 1, cursor: 0,
    agents: [{ id: 'codex', name: 'Codex', kind: 'codex', status: 'ready', capabilities: ['chat', 'stop'], limitation: null }],
    sessions: ['parent', 'child'].map(id => ({ id, agent_id: 'codex', title: id, workspace: null, status: 'running', updated_at: date })),
  })
  vi.spyOn(api, 'getMessages').mockResolvedValue({ items: [], next_cursor: null })
  vi.spyOn(api, 'getCommands').mockResolvedValue({ items: [] })
  vi.spyOn(api, 'getTasks').mockResolvedValue({ items: [{ id: 'sub', session_id: 'parent', agent_id: 'codex', kind: 'subagent', title: 'verify child', status: 'running', target_id: 'child', command: null, progress: { child_session_id: 'child' }, logs: [], created_at: date, updated_at: date }] })
  vi.spyOn(api, 'getSessionModel').mockResolvedValue({ model: 'model', provider: 'provider' })
  const stop = vi.spyOn(api, 'createCommand').mockImplementation(async request => ({ ...request, state: 'accepted', attachments: [], created_at: date, error: null }))
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } })
  render(<MantineProvider><QueryClientProvider client={client}><MemoryRouter initialEntries={['/chat/parent?agent_id=codex']}><Routes><Route path="/chat/:sessionId" element={<ChatPage />} /></Routes></MemoryRouter></QueryClientProvider></MantineProvider>)
  fireEvent.click(await screen.findByRole('button', { name: /查看子代理/ }))
  fireEvent.click(await screen.findByText('verify child'))
  fireEvent.click(await screen.findByRole('button', { name: '停止任务' }))
  fireEvent.click(within(await screen.findByRole('dialog', { name: '停止任务？' })).getByRole('button', { name: '停止任务' }))
  await waitFor(() => expect(stop).toHaveBeenCalledWith(expect.objectContaining({ session_id: 'child', agent_id: 'codex', action: 'stop', target_id: 'child' })))
  client.clear()
})

it('replaces the transcript on in-app navigation, including the same native ID in another source', async () => {
  const errors = vi.spyOn(console, 'error').mockImplementation(() => {})
  useAstrorderStore.getState().resetRuntime()
  useAstrorderStore.getState().hydrateBootstrap({ protocol_version: 1, cursor: 0, agents: ['codex', 'hermes'].map(id => ({ id, name: id, kind: id as 'codex' | 'hermes', status: 'ready', capabilities: ['chat'], limitation: null })), sessions: [['codex', 'one'], ['codex', 'two'], ['hermes', 'one']].map(([agent_id, id]) => ({ id, agent_id, title: `${agent_id}/${id}`, workspace: null, status: 'idle', updated_at: '2026-01-01T00:00:00Z' })) })
  vi.spyOn(api, 'getMessages').mockImplementation(async (session_id, agent_id) => ({
    items: [
      { id: 'native-user', session_id, agent_id, role: 'user', kind: 'message', text: `ask:${agent_id}/${session_id}`, created_at: '2026-01-01T00:00:00Z', attachments: [], command_id: null, tool: null },
      { id: 'native-item', session_id, agent_id, role: 'assistant', kind: 'message', text: `body:${agent_id}/${session_id}`, created_at: '2026-01-01T00:00:01Z', attachments: [], command_id: null, tool: null },
    ],
    next_cursor: 'older',
  }))
  vi.spyOn(api, 'getCommands').mockResolvedValue({ items: [] })
  vi.spyOn(api, 'getTasks').mockResolvedValue({ items: [] })
  vi.spyOn(api, 'getSessionModel').mockResolvedValue({ model: 'model', provider: 'provider' })
  vi.spyOn(api, 'getConnections').mockResolvedValue({ local: { kind: 'hermes', state: 'offline', available: true, version: null, agent_id: null, session_id: null, detail: '' }, ssh: { items: [], state: 'unconfigured', settings: null, detail: '' } })
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } })
  const view = render(<MantineProvider><QueryClientProvider client={client}><MemoryRouter initialEntries={['/chat/one?agent_id=codex']}><Switcher /><Routes><Route path="/chat/:sessionId" element={<ChatPage />} /></Routes></MemoryRouter></QueryClientProvider></MantineProvider>)
  expect(await screen.findByText('body:codex/one')).toBeInTheDocument()
  expect(view.container.querySelector('.desktop-details')).toHaveStyle({ display: 'none' })
  fireEvent.click(screen.getByRole('button', { name: '打开会话详情' }))
  expect(await screen.findByRole('dialog', { name: '会话详情' })).toBeInTheDocument()
  fireEvent.click(screen.getByRole('button', { name: '固定侧栏' }))
  expect(view.container.querySelector('.desktop-details')).toHaveStyle({ display: 'block' })
  fireEvent.click(screen.getByRole('button', { name: '取消固定' }))
  expect(view.container.querySelector('.desktop-details')).toHaveStyle({ display: 'none' })
  for (const target of ['codex/two', 'hermes/one', 'codex/one', 'codex/two', 'codex/one']) {
    fireEvent.click(screen.getByRole('button', { name: target }))
    expect(view.container.querySelector('.chat-page-switching')).toBeInTheDocument()
    expect(view.container.querySelector('.transcript-message-entry')).not.toBeInTheDocument()
    await waitFor(() => expect(screen.getByRole('heading', { level: 2, name: target })).toBeInTheDocument())
    await waitFor(() => expect(view.container.querySelectorAll('.transcript')).toHaveLength(1))
    await waitFor(() => expect(screen.getByRole('log')).toHaveTextContent(`body:${target}`))
    expect(view.container.querySelectorAll('.history-button')).toHaveLength(1)
    for (const other of ['codex/one', 'codex/two', 'hermes/one'].filter(value => value !== target)) expect(screen.queryByText(`body:${other}`)).not.toBeInTheDocument()
  }
  expect(selectMessages(useAstrorderStore.getState(), 'codex', 'one')).toHaveLength(2)
  expect(selectMessages(useAstrorderStore.getState(), 'codex', 'two')).toHaveLength(2)
  expect(errors.mock.calls.some(args => args.join(' ').includes('same key'))).toBe(false)
  client.clear()
})

it('hides code checkpoints button in top-right header when workspace is in office space mode and never renders removed Codex review relay button', async () => {
  localStorage.clear()
  usePluginSettingsStore.getState().reset()
  vi.spyOn(usePluginSettingsStore.getState(), 'setPluginConfig').mockImplementation((pluginId, key, value) => {
    usePluginSettingsStore.setState((state) => ({
      pluginConfigs: {
        ...state.pluginConfigs,
        [pluginId]: { ...(state.pluginConfigs[pluginId] || {}), [key]: value },
      },
    }))
  })
  useAstrorderStore.getState().resetRuntime()
  const date = '2026-11-25T10:00:00Z'
  useAstrorderStore.getState().hydrateBootstrap({
    protocol_version: 1,
    cursor: 0,
    agents: [{ id: 'codex', name: 'Codex', kind: 'codex', status: 'ready', capabilities: ['chat'], limitation: null }],
    sessions: [{ id: 'office-s1', agent_id: 'codex', title: '季度汇报材料', workspace: 'D:/Work/Docs', status: 'idle', updated_at: date }],
  })
  vi.spyOn(api, 'getMessages').mockResolvedValue({ items: [], next_cursor: null })
  vi.spyOn(api, 'getCommands').mockResolvedValue({ items: [] })
  vi.spyOn(api, 'getTasks').mockResolvedValue({ items: [] })
  vi.spyOn(api, 'getSessionModel').mockResolvedValue({ model: 'model', provider: 'provider' })
  vi.spyOn(api, 'listCheckpoints').mockResolvedValue({ items: [] })
  vi.spyOn(api, 'getConnections').mockResolvedValue({
    local: { kind: 'hermes', state: 'offline', available: true, version: null, agent_id: null, session_id: null, detail: '' },
    ssh: { items: [], state: 'unconfigured', settings: null, detail: '' },
  })

  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } })
  render(
    <MantineProvider>
      <QueryClientProvider client={client}>
        <MemoryRouter initialEntries={['/chat/office-s1?agent_id=codex']}>
          <Routes>
            <Route path="/chat/:sessionId" element={<ChatPage />} />
          </Routes>
        </MemoryRouter>
      </QueryClientProvider>
    </MantineProvider>,
  )

  // In default dev mode, code checkpoints button is present and removed Codex review relay button is absent
  expect(screen.queryByRole('button', { name: '请求 Codex 审查' })).toBeNull()
  expect(screen.getByRole('button', { name: '打开代码检查点' })).toBeInTheDocument()

  // Switching workspace to Office Space mode immediately hides code checkpoints button
  act(() => {
    setProjectOfficeMode({ projectKey: 'project:local\u0000office-docs', workspace: 'D:/Work/Docs' }, true)
  })
  await waitFor(() => {
    expect(screen.queryByRole('button', { name: '打开代码检查点' })).toBeNull()
  })

  // Switching back to dev mode restores code checkpoints button
  act(() => {
    setProjectOfficeMode({ projectKey: 'project:local\u0000office-docs', workspace: 'D:/Work/Docs' }, false)
  })
  await waitFor(() => {
    expect(screen.getByRole('button', { name: '打开代码检查点' })).toBeInTheDocument()
  })

  localStorage.clear()
  usePluginSettingsStore.getState().reset()
  client.clear()
})

it('hides GoalManager, SessionRuntimeBar, and SessionSchedulesView (Cron) in office mode', async () => {
  localStorage.clear()
  usePluginSettingsStore.getState().reset()
  vi.spyOn(usePluginSettingsStore.getState(), 'setPluginConfig').mockImplementation((pluginId, key, value) => {
    usePluginSettingsStore.setState((state) => ({
      pluginConfigs: {
        ...state.pluginConfigs,
        [pluginId]: { ...(state.pluginConfigs[pluginId] || {}), [key]: value },
      },
    }))
  })
  setProjectOfficeMode({ projectKey: 'project:local\u0000office-seal', workspace: 'D:/Work/Seal' }, true)
  useAstrorderStore.getState().resetRuntime()
  const date = '2026-11-27T10:00:00Z'
  useAstrorderStore.getState().hydrateBootstrap({
    protocol_version: 1,
    cursor: 0,
    agents: [{ id: 'codex', name: 'Codex', kind: 'codex', status: 'ready', capabilities: ['chat'], limitation: null }],
    sessions: [{ id: 'office-s2', agent_id: 'codex', title: '合同审阅', workspace: 'D:/Work/Seal', status: 'idle', updated_at: date }],
  })
  useAstrorderStore.getState().mergeTasks([
    {
      id: 'hermes:goal:current',
      session_id: 'office-s2',
      agent_id: 'codex',
      kind: 'todo',
      title: '目标: 自动化发布',
      status: 'running',
      progress: { type: 'goal', source: 'hermes', native_status: 'active', turns_used: 1, max_turns: 10 },
      command: null,
      logs: [],
      target_id: null,
      created_at: date,
      updated_at: date,
    },
    {
      id: 'sub-1',
      session_id: 'office-s2',
      agent_id: 'codex',
      kind: 'subagent',
      title: '子代理执行任务',
      status: 'running',
      progress: null,
      command: null,
      logs: [],
      target_id: null,
      created_at: date,
      updated_at: date,
    },
  ])
  vi.spyOn(api, 'getMessages').mockResolvedValue({ items: [], next_cursor: null })
  vi.spyOn(api, 'getCommands').mockResolvedValue({ items: [] })
  vi.spyOn(api, 'getTasks').mockResolvedValue({ items: [] })
  vi.spyOn(api, 'getSessionModel').mockResolvedValue({ model: 'model', provider: 'provider' })
  const listSchedulesSpy = vi.spyOn(api, 'listSessionSchedules').mockResolvedValue({ items: [] })

  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } })
  render(
    <MantineProvider>
      <QueryClientProvider client={client}>
        <MemoryRouter initialEntries={['/chat/office-s2?agent_id=codex']}>
          <Routes>
            <Route path="/chat/:sessionId" element={<ChatPage />} />
          </Routes>
        </MemoryRouter>
      </QueryClientProvider>
    </MantineProvider>,
  )

  expect(await screen.findByRole('heading', { level: 2, name: '合同审阅' })).toBeInTheDocument()
  // GoalManager & SessionRuntimeBar are completely hidden in office mode
  expect(screen.queryByRole('region', { name: '运行摘要' })).toBeNull()
  expect(screen.queryByLabelText('运行摘要')).toBeNull()
  expect(screen.queryByText(/自动化发布/)).toBeNull()
  expect(screen.queryByText('子代理')).toBeNull()
  expect(listSchedulesSpy).toHaveBeenCalled()

  // Floating panel exposes 定时 (SessionSchedulesView) + 产物 in office mode while keeping Swarm hidden
  fireEvent.click(screen.getByRole('button', { name: '打开定时与产物悬浮面板' }))
  expect(await screen.findByRole('complementary', { name: '定时与产物' })).toBeInTheDocument()
  expect(screen.getByRole('radio', { name: /定时/ })).toBeInTheDocument()
  expect(screen.queryByRole('radio', { name: /Swarm/ })).toBeNull()

  localStorage.clear()
  usePluginSettingsStore.getState().reset()
  client.clear()
})

it('mounts or completely hides AgentCollabStage based on workspace-collab-stage plugin toggle', async () => {
  const originalMatchMedia = window.matchMedia
  window.matchMedia = vi.fn().mockImplementation((query: string) => ({
    matches: query.includes('1260px'),
    media: query,
    onchange: null,
    addListener: vi.fn(),
    removeListener: vi.fn(),
    addEventListener: vi.fn(),
    removeEventListener: vi.fn(),
    dispatchEvent: vi.fn(),
  }))
  try {
    useAstrorderStore.getState().resetRuntime()
    useAstrorderStore.getState().hydrateBootstrap({
      protocol_version: 1,
      cursor: 1,
      agents: [{ id: 'codex', name: 'Codex', kind: 'codex', status: 'ready', capabilities: ['chat'], limitation: null }],
      sessions: [{ id: 'stage-s1', agent_id: 'codex', title: '工位开关测试', workspace: null, status: 'idle', updated_at: '2026-10-14T00:00:00Z' }],
    })
    vi.spyOn(api, 'syncSession').mockResolvedValue({ cursor: 1 } as never)
    vi.spyOn(api, 'getMessages').mockResolvedValue({ items: [], next_cursor: null })
    vi.spyOn(api, 'getCommands').mockResolvedValue({ items: [] })
    vi.spyOn(api, 'getTasks').mockResolvedValue({ items: [] })
    vi.spyOn(api, 'getSessionModel').mockResolvedValue({ model: 'model', provider: 'provider' })
    vi.spyOn(api, 'listSessionSchedules').mockResolvedValue({ items: [] })

    usePluginSettingsStore.setState({
      enabledPlugins: { [WORKSPACE_COLLAB_STAGE_PLUGIN_ID]: false },
      hydrated: true,
    })

    const client = new QueryClient({ defaultOptions: { queries: { retry: false } } })
    const { container } = render(
      <MantineProvider>
        <QueryClientProvider client={client}>
          <MemoryRouter initialEntries={['/chat/stage-s1?agent_id=codex']}>
            <Routes>
              <Route path="/chat/:sessionId" element={<ChatPage />} />
            </Routes>
          </MemoryRouter>
        </QueryClientProvider>
      </MantineProvider>,
    )

    expect(await screen.findByRole('heading', { level: 2, name: '工位开关测试' })).toBeInTheDocument()
    expect(screen.queryByLabelText('工位小剧场')).toBeNull()
    expect(container.querySelector('.chat-layout.has-collab-stage')).toBeNull()

    // Re-enabling the plugin lazily mounts AgentCollabStage immediately
    act(() => {
      usePluginSettingsStore.setState({
        enabledPlugins: { [WORKSPACE_COLLAB_STAGE_PLUGIN_ID]: true },
        hydrated: true,
      })
    })
    expect(await screen.findByLabelText('工位小剧场')).toBeInTheDocument()
    expect(container.querySelector('.chat-layout.has-collab-stage')).not.toBeNull()

    usePluginSettingsStore.getState().reset()
    client.clear()
  } finally {
    window.matchMedia = originalMatchMedia
  }
})

it('shows archived session banner in ChatPage and unarchives on one-click action', async () => {
  useAstrorderStore.getState().resetRuntime()
  const archivedSession = {
    id: 'arch-s1',
    agent_id: 'codex',
    title: '归档历史会话',
    workspace: null,
    status: 'idle' as const,
    updated_at: '2026-12-09T10:00:00Z',
    archived: true,
    archived_at: '2026-12-09T10:05:00Z',
  }
  useAstrorderStore.getState().hydrateBootstrap({
    protocol_version: 1,
    cursor: 1,
    agents: [{ id: 'codex', name: 'Codex', kind: 'codex', status: 'ready', capabilities: ['chat'], limitation: null }],
    sessions: [archivedSession],
  })
  vi.spyOn(api, 'syncSession').mockResolvedValue({ cursor: 1 } as never)
  vi.spyOn(api, 'getMessages').mockResolvedValue({ items: [], next_cursor: null })
  vi.spyOn(api, 'getCommands').mockResolvedValue({ items: [] })
  vi.spyOn(api, 'getTasks').mockResolvedValue({ items: [] })
  vi.spyOn(api, 'getSessionModel').mockResolvedValue({ model: 'model', provider: 'provider' })
  vi.spyOn(api, 'listSessionSchedules').mockResolvedValue({ items: [] })
  const unarchiveSpy = vi.spyOn(api, 'unarchiveSession').mockResolvedValue({
    ok: true,
    session: { ...archivedSession, archived: false, archived_at: null },
  })

  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } })
  render(
    <MantineProvider>
      <QueryClientProvider client={client}>
        <MemoryRouter initialEntries={['/chat/arch-s1?agent_id=codex']}>
          <Routes>
            <Route path="/chat/:sessionId" element={<ChatPage />} />
          </Routes>
        </MemoryRouter>
      </QueryClientProvider>
    </MantineProvider>,
  )

  const banner = await screen.findByTestId('chat-archived-banner')
  expect(banner).toHaveTextContent('此会话已归档，后台内存已释放（Token 统计完整保留）')
  fireEvent.click(screen.getByRole('button', { name: '取消归档' }))
  await waitFor(() => expect(unarchiveSpy).toHaveBeenCalledWith('arch-s1', 'codex'))
  await waitFor(() => expect(screen.queryByTestId('chat-archived-banner')).toBeNull())
  client.clear()
})
