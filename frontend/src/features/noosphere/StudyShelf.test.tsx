import { MantineProvider } from '@mantine/core'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { cleanup, fireEvent, render, screen } from '@testing-library/react'
import { afterEach, expect, it, vi } from 'vitest'
import { api, type NoosphereSelf } from '../../api/client'
import { ResearchTopic, StudyShelf } from './StudyShelf'

afterEach(() => {
  cleanup()
  vi.restoreAllMocks()
})

it('only authorizes the chosen topic, shows escaped text and replays by ID rather than code', async () => {
  const topic = { id: 'topic1', user: true, title: '比较报价' }
  const state: NoosphereSelf = {
    generation: 1, revision: 8, paused: false, stale: false, realm_ids: [], sources: {}, facts: [],
    activity: {
      enabled: true, study: true, experiments: true, topics: [topic], daily_limit: 2, used: 2, moods: 0,
      agent_runs: [{ id: 'r', topic_id: 'topic1', generation: 1, started_at: 1716998400, state: 'completed', tool: 'formula', requests: 2 }],
    },
    books: [{ id: 'book1', title: '变化率', sha256: 'h1', created_at: 1716998400, status: '样例通过', kept: false }],
  }
  const update = vi.fn()
  const get = vi.spyOn(api, 'getStudyArtifact').mockResolvedValue({
    title: '变化率', method: '<script>untrusted()</script>', kind: 'formula', model: '测试模型',
    limits: '原价不能为零', program: '(x-y)/y*100', sources: ['报价'], evidence: 'hash',
    cases: [{ input: '125,100', want: '25' }], results: ['25'],
  })
  const run = vi.spyOn(api, 'tryStudyArtifact').mockResolvedValue({ result: '60' })
  const { container } = render(
    <QueryClientProvider client={new QueryClient()}>
      <MantineProvider>
        <ResearchTopic topic={topic} revision={8} busy={false} update={update} />
        <StudyShelf state={state} busy={false} update={update} />
      </MantineProvider>
    </QueryClientProvider>,
  )
  expect(get).not.toHaveBeenCalled()
  expect(screen.getByText(/比较报价 · 已结束 · 预留 2 轮 · 公式试算/)).toBeInTheDocument()
  fireEvent.click(screen.getByText('设为研究课题'))
  fireEvent.change(screen.getByLabelText(/授权公开页面/), { target: { value: 'https://go.dev/doc/' } })
  expect(update).not.toHaveBeenCalled()
  fireEvent.click(screen.getByText('授权此页并开始研究'))
  expect(update).toHaveBeenCalledWith({ action: 'research', topic_id: 'topic1', revision: 8, page: 'https://go.dev/doc/' })
  fireEvent.click(screen.getByText('变化率'))
  expect(await screen.findByText('<script>untrusted()</script>')).toBeInTheDocument()
  expect(container.querySelector('script')).toBeNull()
  expect(run).not.toHaveBeenCalled()
  fireEvent.change(screen.getByLabelText(/试算输入/), { target: { value: '160,100' } })
  fireEvent.click(screen.getByText('本机试跑'))
  expect(await screen.findByText('结果：60')).toBeInTheDocument()
  expect(run).toHaveBeenCalledWith('book1', '160,100')
  fireEvent.click(screen.getByText('删除'))
  expect(update).toHaveBeenCalledTimes(1)
  fireEvent.click(screen.getByText('确认删除本机文件'))
  expect(update).toHaveBeenCalledWith({ action: 'delete_artifact', artifact_id: 'book1', revision: 8 })
})

it('requires explicit public terms and stops the exact search session', () => {
  const topic = { id: 'http', user: true, title: '内部服务问题' }
  const update = vi.fn()
  const controls = { busy: false, revision: 4, update, canEnableAgent: true }
  const { rerender } = render(<MantineProvider><ResearchTopic {...controls} topic={topic} /></MantineProvider>)
  fireEvent.click(screen.getByText('设为研究课题'))
  const terms = screen.getByLabelText(/授权公开检索词/)
  expect(terms).toHaveValue('')
  fireEvent.change(terms, { target: { value: ' HTTP ' } })
  expect(screen.getByLabelText(/授权公开页面/)).toBeDisabled()
  expect(update).not.toHaveBeenCalled()
  fireEvent.click(screen.getByText('授权检索并对照来源'))
  expect(update).toHaveBeenCalledWith({ action: 'search', public_query: 'HTTP', revision: 4, topic_id: 'http' })
  rerender(<MantineProvider><ResearchTopic {...controls} revision={5} topic={{ ...topic, research: true, agent_session: 'grant', public_query: 'HTTP' }} /></MantineProvider>)
  expect(screen.queryByRole('checkbox')).not.toBeInTheDocument()
  fireEvent.click(screen.getByText('停止研究，保留惦记'))
  expect(update).toHaveBeenLastCalledWith({ action: 'stop_research', agent_session: 'grant', revision: 5, topic_id: 'http' })
})

it('enables private review by default for offline research topics without an extra toggle', () => {
  const topic = { id: 'price', user: true, title: '价差', research: true }
  const update = vi.fn()
  const controls = { busy: false, update, revision: 8, canEnableAgent: true }
  const { rerender } = render(<MantineProvider><ResearchTopic {...controls} topic={topic} /></MantineProvider>)
  expect(screen.queryByRole('checkbox')).not.toBeInTheDocument()
  expect(screen.getByText(/默认允许自主复核/)).toBeInTheDocument()
  fireEvent.click(screen.getByText('停止研究，保留惦记'))
  expect(update).toHaveBeenCalledWith({ action: 'stop_research', topic_id: 'price', revision: 8, agent_session: undefined })
  rerender(<MantineProvider><ResearchTopic {...controls} topic={{ ...topic, page: 'https://go.dev/doc/' }} /></MantineProvider>)
  expect(screen.queryByRole('checkbox')).not.toBeInTheDocument()
})

it('hides toy regex/formula experiment toggle when using a native Agent and renders output', async () => {
  const state: NoosphereSelf = {
    generation: 1, revision: 9, paused: false, stale: false, realm_ids: [], sources: {}, facts: [],
    activity: {
      enabled: true, study: true, experiments: false, topics: [], daily_limit: 4, used: 1, moods: 0,
      agent_id: 'agy-wsl', agent_kind: 'antigravity', agent_name: 'Antigravity · WSL', approval_mode: 'auto',
    },
    books: [{ id: 'exp1', title: '文案自检原型', sha256: 'h2', created_at: 1716998400, status: 'Agent 实测验证', kept: false }],
  }
  vi.spyOn(api, 'getStudyArtifact').mockResolvedValue({
    title: '文案自检原型', kind: 'experiment', method: '构造 Python 校验脚本并运行真实样例',
    limits: '仅校验静态文本', model: '原生 Agent · Antigravity · WSL', sources: ['通用原则'], evidence: 'h2',
    program: 'python3 check.py', output: '6/6 cases passed',
  })
  render(
    <QueryClientProvider client={new QueryClient()}>
      <MantineProvider>
        <StudyShelf state={state} busy={false} update={vi.fn()} initialBookId="exp1" />
      </MantineProvider>
    </QueryClientProvider>,
  )
  expect(screen.queryByText('允许受限原型实验')).not.toBeInTheDocument()
  expect(screen.getByText(/遵循边界设置中的 Agent 平台权限（Antigravity · WSL · 工作区读写）/)).toBeInTheDocument()
  expect(await screen.findByText('实测输出')).toBeInTheDocument()
  expect(screen.getByText('6/6 cases passed')).toBeInTheDocument()
})
