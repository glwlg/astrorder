import { existsSync } from 'node:fs'
import path from 'node:path'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { MantineProvider } from '@mantine/core'
import { fireEvent, render, screen, waitFor } from '@testing-library/react'
import { afterEach, describe, expect, it, vi } from 'vitest'
import type { Agent, Session, SessionSwarm, Task } from '../../domain/types'
import { AgentCollabStage } from './AgentCollabStage'

function renderWithProviders(ui: React.ReactElement) {
  const queryClient = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  })
  return render(
    <QueryClientProvider client={queryClient}>
      <MantineProvider>{ui}</MantineProvider>
    </QueryClientProvider>,
  )
}

const agents: Record<string, Agent> = {
  'local-codex': {
    id: 'local-codex',
    kind: 'codex',
    name: 'Codex',
    status: 'ready',
    capabilities: ['chat', 'stop'],
    limitation: null,
  },
  'local-hermes': {
    id: 'local-hermes',
    kind: 'hermes',
    name: 'Hermes',
    status: 'ready',
    capabilities: ['chat', 'stop'],
    limitation: null,
  },
  'local-agy': {
    id: 'local-agy',
    kind: 'antigravity',
    name: 'Antigravity',
    status: 'ready',
    capabilities: ['chat', 'stop'],
    limitation: null,
  },
}

function makeSession(overrides: Partial<Session>): Session {
  return {
    id: 'sess-1',
    agent_id: 'local-codex',
    title: '主控会话',
    status: 'idle',
    workspace: '/home/luwei/workspace/glwlg/astrorder',
    project_name: 'astrorder',
    updated_at: '2026-12-01T17:00:00Z',
    ...overrides,
  }
}

describe('AgentCollabStage', () => {
  afterEach(() => {
    localStorage.clear()
    vi.restoreAllMocks()
  })

  it('renders Blender Animated WebP sprites for Codex, Hermes, and Antigravity and flips to happy on poke/coffee', async () => {
    const onOpenSession = vi.fn()
    const onOpenTask = vi.fn()
    const onOpenMultiReview = vi.fn()

    const current = makeSession({
      id: 'codex-main',
      agent_id: 'local-codex',
      title: 'Codex 主控',
      status: 'running',
    })
    const hermesDeleg = makeSession({
      id: 'hermes-deleg',
      agent_id: 'local-hermes',
      title: 'Hermes 侦察员',
      status: 'running',
      delegation_parent_agent_id: 'local-codex',
      delegation_parent_session_id: 'codex-main',
    })
    const peerAgy = makeSession({
      id: 'agy-peer',
      agent_id: 'local-agy',
      title: 'AGY 隔壁小哥',
      status: 'idle',
    })
    const subagentTask: Task = {
      id: 'task-sub-1',
      kind: 'subagent',
      title: '单测小帮手',
      status: 'running',
      agent_id: 'local-codex',
      session_id: 'codex-main',
      progress: { role: 'Test Runner' },
      command: null,
      target_id: null,
      logs: [{ id: 'log-1', level: 'info', text: '正在跑回归测试', created_at: '2026-12-01T17:11:00Z' }],
      created_at: '2026-12-01T17:09:00Z',
      updated_at: '2026-12-01T17:11:00Z',
    }

    const { container } = renderWithProviders(
      <AgentCollabStage
        session={current}
        agent={agents['local-codex']}
        agents={agents}
        allSessions={[current, hermesDeleg, peerAgy]}
        tasks={[subagentTask]}
        messages={[]}
        collapsed={false}
        onToggleCollapsed={vi.fn()}
        onOpenSession={onOpenSession}
        onOpenTask={onOpenTask}
        onOpenMultiReview={onOpenMultiReview}
      />,
    )

    expect(screen.getByText('工位小剧场')).toBeInTheDocument()
    expect(screen.getByText('隔壁工位 · 茶水间')).toBeInTheDocument()

    const spriteSrcs = Array.from(container.querySelectorAll<HTMLImageElement>('img.acs-bot-sprite')).map(
      (img) => img.getAttribute('src'),
    )
    expect(spriteSrcs).toContain('/studio-robots/codex/working.webp')
    expect(spriteSrcs).toContain('/studio-robots/hermes/working.webp')
    expect(spriteSrcs).toContain('/studio-robots/antigravity/idle.webp')

    // Poke the Hermes figurine -> switches its WebP loop to happy.webp and opens minimalist card
    const hermesBtn = screen.getByRole('button', { name: /Hermes 侦察员/ })
    fireEvent.click(hermesBtn)
    expect(hermesBtn.querySelector('img.acs-bot-sprite')?.getAttribute('src')).toBe('/studio-robots/hermes/happy.webp')
    expect(screen.getByRole('region', { name: '小伙伴小名片' })).toBeInTheDocument()

    fireEvent.click(screen.getByRole('button', { name: '去它工位' }))
    await waitFor(() => {
      expect(onOpenSession).toHaveBeenCalledWith('local-hermes', 'hermes-deleg')
    })

    // Poke the Codex subagent task figurine -> opens task log button
    fireEvent.click(screen.getByRole('button', { name: /单测小帮手/ }))
    fireEvent.click(screen.getByRole('button', { name: '看日志' }))
    expect(onOpenTask).toHaveBeenCalledWith('task-sub-1')

    // Feed coffee flips EVERY visible figurine to its happy.webp celebration loop
    fireEvent.click(screen.getByRole('button', { name: '投喂咖啡' }))
    const happySrcs = Array.from(container.querySelectorAll<HTMLImageElement>('img.acs-bot-sprite')).map(
      (img) => img.getAttribute('src'),
    )
    expect(happySrcs.every((src) => src?.endsWith('/happy.webp'))).toBe(true)

    fireEvent.click(screen.getByRole('button', { name: '摇人干活' }))
    expect(onOpenMultiReview).toHaveBeenCalledTimes(1)
  })

  it('shows empty plinth pads when solo and toggles collapsed reopen tab', () => {
    const onToggleCollapsed = vi.fn()
    const solo = makeSession({ id: 'solo-1', agent_id: 'local-hermes', title: '摸鱼小哥' })

    const { rerender } = renderWithProviders(
      <AgentCollabStage
        session={solo}
        agent={agents['local-hermes']}
        agents={agents}
        allSessions={[solo]}
        tasks={[]}
        messages={[]}
        collapsed={false}
        onToggleCollapsed={onToggleCollapsed}
        onOpenSession={vi.fn()}
      />,
    )

    expect(screen.getByText(/小伙伴会来这里入座/)).toBeInTheDocument()
    fireEvent.click(screen.getByRole('button', { name: '收起工位小剧场' }))
    expect(onToggleCollapsed).toHaveBeenCalledTimes(1)

    const swarm: SessionSwarm = {
      supported: true,
      available: true,
      active: true,
      kind: 'swarm',
      title: '星群',
      coordinator_session_id: 'solo-1',
      current_session_id: 'solo-1',
      is_coordinator: true,
      summary: { total: 2, working: 2, waiting: 0, stopped: 0, killed: 0 },
      members: [
        { name: 'coordinator', role: 'Coordinator', is_coordinator: true, state: 'working', conversation_id: 'solo-1' },
        { name: 'ui-worker', role: 'UI Worker', is_coordinator: false, state: 'working', conversation_id: 'w-1' },
      ],
      board: [],
    }
    rerender(
      <QueryClientProvider client={new QueryClient()}>
        <MantineProvider>
          <AgentCollabStage
            session={solo}
            agent={agents['local-agy']}
            agents={agents}
            allSessions={[solo]}
            tasks={[]}
            messages={[]}
            swarm={swarm}
            collapsed={true}
            onToggleCollapsed={onToggleCollapsed}
            onOpenSession={vi.fn()}
          />
        </MantineProvider>
      </QueryClientProvider>,
    )

    const reopenBtn = screen.getByRole('button', { name: '展开工位小剧场' })
    expect(reopenBtn).toHaveTextContent('工位')
    expect(reopenBtn).toHaveTextContent('2')
  })

  it('assigns distinct role-aware figurines to same-agent subagents and allows cycling look via 换造型', () => {
    const boss = makeSession({
      id: 'agy-main',
      agent_id: 'local-agy',
      title: '功能迭代',
      status: 'running',
    })
    const subTasks: Task[] = [
      {
        id: 't-img',
        kind: 'subagent',
        title: 'image-generator',
        status: 'waiting' as never,
        agent_id: 'local-agy',
        session_id: 'agy-main',
        progress: { role: 'image-generator' },
        command: null,
        target_id: null,
        logs: [],
        created_at: '2026-12-01T17:10:00Z',
        updated_at: '2026-12-01T17:10:00Z',
      },
      {
        id: 't-mon',
        kind: 'subagent',
        title: 'monitor-2',
        status: 'waiting' as never,
        agent_id: 'local-agy',
        session_id: 'agy-main',
        progress: { role: 'monitor' },
        command: null,
        target_id: null,
        logs: [],
        created_at: '2026-12-01T17:11:00Z',
        updated_at: '2026-12-01T17:11:00Z',
      },
      {
        id: 't-res',
        kind: 'subagent',
        title: '调研小帮手',
        status: 'waiting' as never,
        agent_id: 'local-agy',
        session_id: 'agy-main',
        progress: { role: 'research' },
        command: null,
        target_id: null,
        logs: [],
        created_at: '2026-12-01T17:12:00Z',
        updated_at: '2026-12-01T17:12:00Z',
      },
      {
        id: 't-self',
        kind: 'subagent',
        title: 'self',
        status: 'waiting' as never,
        agent_id: 'local-agy',
        session_id: 'agy-main',
        progress: { role: 'self' },
        command: null,
        target_id: null,
        logs: [],
        created_at: '2026-12-01T17:13:00Z',
        updated_at: '2026-12-01T17:13:00Z',
      },
    ]

    const { container } = renderWithProviders(
      <AgentCollabStage
        session={boss}
        agent={agents['local-agy']}
        agents={agents}
        allSessions={[boss]}
        tasks={subTasks}
        messages={[]}
        collapsed={false}
        onToggleCollapsed={vi.fn()}
        onOpenSession={vi.fn()}
      />,
    )

    const actorEls = Array.from(container.querySelectorAll<HTMLButtonElement>('button.acs-actor'))
    expect(actorEls).toHaveLength(5)
    const kinds = actorEls.map((el) => el.getAttribute('data-model-kind'))
    expect(new Set(kinds).size).toBe(5)
    expect(kinds[0]).toBe('antigravity')
    expect(kinds).toContain('studio')
    expect(kinds).toContain('radar')
    expect(kinds).toContain('scout')

    // Click boss -> click 换造型 -> model kind advances and persists
    fireEvent.click(actorEls[0])
    const cycleBtn = screen.getByRole('button', { name: '换造型' })
    fireEvent.click(cycleBtn)
    expect(actorEls[0].getAttribute('data-model-kind')).toBe('codex')
  })

  it('ships all 10 studio robot character WebP sets across all 4 animation states', () => {
    const robotsRoot = path.resolve(__dirname, '../../../public/studio-robots')
    const models = ['antigravity', 'codex', 'hermes', 'default', 'scout', 'studio', 'engineer', 'radar', 'scholar', 'catbot']
    const states = ['working', 'idle', 'approval', 'happy']
    for (const model of models) {
      for (const state of states) {
        expect(existsSync(path.join(robotsRoot, model, `${state}.webp`)), `${model}/${state}.webp missing`).toBe(true)
      }
    }
  })
})
