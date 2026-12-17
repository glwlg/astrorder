import { MantineProvider } from '@mantine/core'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react'
import { afterEach, expect, it, vi } from 'vitest'
import { api, type NoosphereSelf } from '../../api/client'
import { SelfChamber } from './SelfChamber'

afterEach(() => {
  cleanup()
  vi.restoreAllMocks()
})

it('keeps pause available while the manual trial is pending', async () => {
  const panel = { generation: 1, revision: 5, paused: false, stale: false, realm_ids: [], sources: {},
    facts: [{ source: '目标', text: '育苗' }], model: '测试模型', preview: 'snapshot' }
  vi.spyOn(api, 'getNoosphereSelf').mockResolvedValue(panel)
  let finish!: (state: NoosphereSelf) => void
  const pending = new Promise<NoosphereSelf>(resolve => { finish = resolve })
  const paused = { ...panel, revision: 7, paused: true }
  const update = vi.spyOn(api, 'updateNoosphereSelf').mockReturnValueOnce(pending).mockResolvedValueOnce(paused)
  render(<QueryClientProvider client={new QueryClient()}><MantineProvider><SelfChamber /></MantineProvider></QueryClientProvider>)
  fireEvent.click(screen.getByText('心室'))
  fireEvent.click(await screen.findByText('确认并试想一次'))
  await waitFor(() => expect(update).toHaveBeenCalledTimes(1))
  fireEvent.click(screen.getByText('暂停'))
  expect(await screen.findByText(/第 1 代 · 已暂停/)).toBeInTheDocument()
  expect(update.mock.calls[1][0]).toEqual({ action: 'pause', revision: 5 })
  finish(paused)
})

it('opens privately, separates local setup from model consent, and hides stale conclusions', async () => {
  const initial: NoosphereSelf = {
    generation: 0, revision: 0, paused: false, stale: false, realm_ids: [], sources: { garden: '园艺' }, facts: [],
  }
  const active = {
    ...initial, generation: 1, revision: 1, realm_ids: ['garden'], model: '测试模型', preview: 'snapshot',
    facts: [{ source: '园艺', text: '开始育苗' }],
  }
  const load = vi.spyOn(api, 'getNoosphereSelf').mockResolvedValue(initial)
  const update = vi.spyOn(api, 'updateNoosphereSelf')
    .mockResolvedValueOnce(active)
    .mockResolvedValueOnce({ ...active, revision: 3, reflection: { model: '测试模型', understanding: '尚待核实', question: '' } })
    .mockResolvedValueOnce({ ...active, revision: 4, paused: true, stale: true })
  render(
    <QueryClientProvider client={new QueryClient()}>
      <MantineProvider><SelfChamber /></MantineProvider>
    </QueryClientProvider>,
  )
  expect(load).not.toHaveBeenCalled()
  fireEvent.click(screen.getByRole('button', { name: '心室' }))
  const source = await screen.findByRole('checkbox', { name: '园艺' })
  expect(source).not.toBeChecked()
  fireEvent.click(source)
  fireEvent.click(screen.getByText('创建本机心室'))
  expect(await screen.findByText('园艺：开始育苗')).toBeInTheDocument()
  expect(update).toHaveBeenCalledTimes(1)
  expect(update.mock.calls[0][0]).toEqual({ action: 'initialize', revision: 0, realm_ids: ['garden'] })
  fireEvent.click(screen.getByText('确认并试想一次'))
  expect(await screen.findByText('尚待核实')).toBeInTheDocument()
  expect(update.mock.calls[1][0]).toEqual({ action: 'reflect', revision: 1, preview: 'snapshot' })
  fireEvent.click(screen.getByRole('button', { name: '暂停' }))
  await waitFor(() => expect(screen.getByText(/第 1 代 · 已暂停/)).toBeInTheDocument())
  expect(screen.queryByText('尚待核实')).not.toBeInTheDocument()
  expect(screen.queryByText('确认并试想一次')).not.toBeInTheDocument()
})


it('binds a long-term goal to the selected realm and distinguishes evidence from old judgments', async () => {
  const state: NoosphereSelf = {
    generation: 1, revision: 6, paused: false, stale: false, sources: { plants: '园艺' }, realm_ids: ['plants'],
    facts: [{ source: '园艺 · 目标', text: '育苗', goal_ref: 'g1', realm_id: 'plants' }],
    activity: { enabled: false, daily_limit: 0, used: 0, moods: 0, topics: [] },
  }
  vi.spyOn(api, 'getNoosphereSelf').mockResolvedValue(state)
  const update = vi.spyOn(api, 'updateNoosphereSelf').mockResolvedValue({
    ...state, revision: 7, activity: { ...state.activity!, topics: [{
      id: 't1', title: '育苗', user: false, goal_ref: 'g1', realm_id: 'plants', follow: true,
      previous: '尚未播种', note: '已经播种', basis: '园艺：播种记录', question: '何时移栽？',
    }] },
  })
  render(<QueryClientProvider client={new QueryClient()}><MantineProvider><SelfChamber /></MantineProvider></QueryClientProvider>)
  fireEvent.click(screen.getByRole('button', { name: '心室' }))
  fireEvent.click(await screen.findByRole('button', { name: '长期关注目标：育苗' }))
  expect(await screen.findByText('暂时判断：已经播种')).toBeInTheDocument()
  expect(screen.getByText('参考：园艺：播种记录')).toBeInTheDocument()
  expect(screen.getByText('待核实：何时移栽？')).toBeInTheDocument()
  expect(screen.getByText('已取代的判断')).toBeInTheDocument()
  expect(update.mock.calls[0][0]).toEqual({ action: 'watch_goal', goal_ref: 'g1', realm_id: 'plants', topic: '育苗', revision: 6 })
})

it('previews opted-in signals locally before any model consent and can revoke the scope', async () => {
  const initial: NoosphereSelf = {
    generation: 0, revision: 0, paused: false, stale: false, sources: { garden: '园艺' }, realm_ids: [], facts: [],
  }
  vi.spyOn(api, 'getNoosphereSelf').mockResolvedValue(initial)
  const update = vi.spyOn(api, 'updateNoosphereSelf').mockResolvedValueOnce({
    ...initial, generation: 1, revision: 1, realm_ids: ['garden'], preview: 'p', model: '本机',
    activity: { enabled: false, daily_limit: 0, used: 0, moods: 0, topics: [], senses: ['todos'] },
    signals: [{ ref: 'one', realm_id: 'garden', source: '个人待办', text: '种子采购' }],
  }).mockResolvedValueOnce({ ...initial, generation: 1, revision: 2, realm_ids: ['garden'],
    activity: { enabled: false, daily_limit: 0, used: 0, moods: 0, topics: [], senses: ['todos', 'calendar'] },
  }).mockResolvedValueOnce({ ...initial, generation: 1, revision: 3, realm_ids: ['garden'] })
  render(<QueryClientProvider client={new QueryClient()}><MantineProvider><SelfChamber /></MantineProvider></QueryClientProvider>)
  fireEvent.click(screen.getByRole('button', { name: '心室' }))
  fireEvent.click(await screen.findByRole('checkbox', { name: '园艺' }))
  const todos = screen.getByRole('checkbox', { name: /已关联项目的待办/ })
  expect(todos).not.toBeChecked()
  fireEvent.click(todos)
  expect(update).not.toHaveBeenCalled()
  fireEvent.click(screen.getByText('创建本机心室'))
  expect(await screen.findByText('园艺 · 个人待办：种子采购')).toBeInTheDocument()
  expect(update.mock.calls[0][0]).toEqual({ action: 'initialize', revision: 0, realm_ids: ['garden'], senses: ['todos'] })
  expect(screen.getByRole('button', { name: '开启自主思考' })).toBeEnabled()
  fireEvent.click(screen.getByRole('checkbox', { name: /未来 14 天的日程/ }))
  expect(screen.getByRole('button', { name: '重新认识' })).toBeDisabled()
  fireEvent.click(screen.getByText('更新感知并预览'))
  await waitFor(() => expect(screen.queryByText('更新感知并预览')).not.toBeInTheDocument())
  expect(update.mock.calls[1][0]).toEqual({ action: 'set_senses', realm_ids: ['garden'], senses: ['todos', 'calendar'], revision: 1 })
  fireEvent.click(screen.getByText('撤销全部额外感知'))
  await waitFor(() => expect(screen.queryByText('撤销全部额外感知')).not.toBeInTheDocument())
  expect(update.mock.calls[2][0]).toEqual({ action: 'set_senses', revision: 2, senses: [] })
})

it('previews one realm locally before allowing reflection and only releases the selected suggestion', async () => {
  const state: NoosphereSelf = {
    revision: 2, generation: 1, model: '本机', realm_ids: ['plants'], sources: { plants: '园艺' }, facts: [], paused: false, stale: false,
    activity: { enabled: true, topics: [], used: 0, daily_limit: 2, moods: 0 },
  }
  const review: NonNullable<NoosphereSelf['long_review']> = {
    realm_id: 'plants', enabled: false, ready: true, preview: 'cases', cases: [
      { decided_at: 1700000000, title: '播种', verdict: '全部播种', outcome: 'regret', lesson: '风险太集中' },
      { decided_at: 1710000000, title: '育苗', verdict: '先试一盆', outcome: 'accurate' },
    ],
  }
  const after = { ...state, revision: 4, long_review: { ...review, enabled: true, answer: { insight: '先做验证', earlier: 1, later: 2, goal: '建立试验田' } } }
  vi.spyOn(api, 'getNoosphereSelf').mockResolvedValueOnce(state).mockResolvedValue({ ...after, revision: 5 })
  const update = vi.spyOn(api, 'updateNoosphereSelf').mockResolvedValueOnce({ ...state, revision: 3, long_review: review })
    .mockResolvedValueOnce(after).mockResolvedValueOnce({ ...after, revision: 5 }).mockResolvedValueOnce({ ...state, revision: 6 })
  render(<QueryClientProvider client={new QueryClient()}><MantineProvider><SelfChamber /></MantineProvider></QueryClientProvider>)
  fireEvent.click(screen.getByText('心室'))
  fireEvent.click(await screen.findByText('预览复盘依据 · 园艺'))
  expect(await screen.findByText(/全部播种.*风险太集中/)).toBeInTheDocument()
  expect(update).toHaveBeenCalledTimes(1)
  expect(update.mock.calls[0][0]).toEqual({ action: 'preview_review', realm_id: 'plants', revision: 2 })
  fireEvent.click(screen.getByText('允许长期反思'))
  expect(await screen.findByText(/暂时认识：先做验证/)).toBeInTheDocument()
  expect(update.mock.calls[1][0]).toEqual({ action: 'allow_review', realm_id: 'plants', preview: 'cases', revision: 3 })
  fireEvent.click(screen.getByText('提交目标提案'))
  expect(await screen.findByText(/相同内容不重复创建/)).toBeInTheDocument()
  expect(update.mock.calls[2][0]).toEqual({ action: 'propose_goal', realm_id: 'plants', preview: 'cases', revision: 4 })
  const stop = screen.getByText('停止反思并清除本次判断')
  await waitFor(() => expect(stop).toBeEnabled())
  fireEvent.click(stop)
  await waitFor(() => expect(screen.queryByText(/暂时认识：先做验证/)).not.toBeInTheDocument())
  expect(update.mock.calls[3][0]).toEqual({ action: 'stop_review', realm_id: 'plants', revision: 5 })
})

it('enables autonomous thinking directly without billing checkbox and keeps drafts inside the chamber', async () => {
  const activity = { enabled: false, daily_limit: 0, used: 0, moods: 0, topics: [] }
  const state: NoosphereSelf = {
    generation: 1, revision: 3, paused: false, stale: false, realm_ids: [], sources: {}, facts: [],
    activity, model: '本地模型', preview: 'p1',
  }
  vi.spyOn(api, 'getNoosphereSelf').mockResolvedValue(state)
  vi.spyOn(api, 'getAiProviders').mockResolvedValue({
    providers: [],
    default_provider_id: '',
    default_model: '',
    default_reasoning: 'low',
    effective_configured: false,
  })
  const active = { ...activity, enabled: true, daily_limit: 4 }
  const update = vi.spyOn(api, 'updateNoosphereSelf')
    .mockResolvedValueOnce({ ...state, revision: 4, activity: active })
    .mockResolvedValueOnce({ ...state, revision: 5, activity: { ...active, topics: [{ id: 't1', title: '报价', user: true, draft: '先核对一下', feedback_at: 0, checked_at: 0 }] } })
    .mockResolvedValueOnce({ ...state, revision: 6, activity: active })
  render(
    <QueryClientProvider client={new QueryClient()}>
      <MantineProvider><SelfChamber /></MantineProvider>
    </QueryClientProvider>,
  )
  fireEvent.click(screen.getByRole('button', { name: '心室' }))
  const enable = await screen.findByRole('button', { name: '开启自主思考' })
  expect(enable).toBeEnabled()
  expect(screen.getByText(/输出长度由模型服务决定/)).toBeInTheDocument()
  fireEvent.change(screen.getByLabelText('每日后台轮次上限'), { target: { value: '4' } })
  fireEvent.click(enable)
  expect(await screen.findByRole('button', { name: '关闭自主思考' })).toBeEnabled()
  expect(update.mock.calls[0][0]).toEqual({ action: 'enable', revision: 3, preview: 'p1', daily_limit: 4, unmetered: true })
  fireEvent.change(screen.getByLabelText('帮我惦记'), { target: { value: '报价' } })
  fireEvent.click(screen.getByText('记下'))
  expect(await screen.findByText(/未发送.*先核对一下/)).toBeInTheDocument()
  expect(screen.queryByText('0')).not.toBeInTheDocument()
  expect(update.mock.calls[1][0]).toEqual({ action: 'remember', revision: 4, hours: 24, topic: '报价' })
  fireEvent.click(screen.getByText('不再惦记'))
  await waitFor(() => expect(screen.queryByText('报价')).not.toBeInTheDocument())
  expect(update.mock.calls[2][0]).toEqual({ action: 'release', revision: 5, topic_id: 't1' })
})

it('allows switching chamber thinking engine, native model, effort, and approval permissions', async () => {
  vi.spyOn(api, 'getNoosphereSelf').mockResolvedValue({
    generation: 1, revision: 4, paused: false, stale: false, realm_ids: [], sources: {}, facts: [],
    model: '原生 Agent · Codex 本地', preview: 'p4',
    available_agents: [{ id: 'local-codex', name: 'Codex 本地', kind: 'codex', status: 'ready' }],
    activity: {
      enabled: false, daily_limit: 6, used: 0, moods: 0, topics: [],
      agent_id: 'local-codex', agent_kind: 'codex', agent_name: 'Codex 本地', approval_mode: 'auto',
    },
  })
  vi.spyOn(api, 'getSessions').mockResolvedValue({
    items: [{ id: 'probe-1', agent_id: 'local-codex', title: 'p', workspace: '/tmp', status: 'idle' } as never],
  })
  vi.spyOn(api, 'getSessionModels').mockResolvedValue({
    items: [{ provider: 'openai', model: 'gpt-5.6-sol', label: 'GPT-5.6 Sol' }],
  })
  const update = vi.spyOn(api, 'updateNoosphereSelf').mockResolvedValue({
    generation: 1, revision: 5, paused: false, stale: false, realm_ids: [], sources: {}, facts: [],
    model: '原生 Agent · Codex 本地 · gpt-5.6-sol', preview: 'p5',
    available_agents: [{ id: 'local-codex', name: 'Codex 本地', kind: 'codex', status: 'ready' }],
    activity: {
      enabled: false, daily_limit: 6, used: 0, moods: 0, topics: [],
      agent_id: 'local-codex', agent_kind: 'codex', agent_name: 'Codex 本地',
      agent_provider: 'openai', agent_model: 'gpt-5.6-sol', approval_mode: 'full_access',
    },
  })
  render(<QueryClientProvider client={new QueryClient()}><MantineProvider><SelfChamber /></MantineProvider></QueryClientProvider>)
  fireEvent.click(screen.getByRole('button', { name: '心室' }))
  const permSelect = await screen.findByLabelText('执行权限')
  fireEvent.change(permSelect, { target: { value: 'full_access' } })
  await waitFor(() => expect(update).toHaveBeenCalledTimes(1))
  expect(update.mock.calls[0][0]).toEqual({
    action: 'set_agent',
    revision: 4,
    agent_id: 'local-codex',
    agent_provider: '',
    agent_model: '',
    agent_effort: '',
    approval_mode: 'full_access',
  })
  const modelSelect = await screen.findByLabelText(/Agent 模型/)
  await waitFor(() => expect(screen.getByRole('option', { name: 'GPT-5.6 Sol' })).toBeInTheDocument())
  fireEvent.change(modelSelect, { target: { value: JSON.stringify(['openai', 'gpt-5.6-sol']) } })
  await waitFor(() => expect(update).toHaveBeenCalledTimes(2))
  expect(update.mock.calls[1][0]).toMatchObject({
    action: 'set_agent',
    agent_id: 'local-codex',
    agent_provider: 'openai',
    agent_model: 'gpt-5.6-sol',
    approval_mode: 'full_access',
  })
})
