import { existsSync } from 'node:fs'
import path from 'node:path'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { MantineProvider } from '@mantine/core'
import { fireEvent, render, screen, waitFor } from '@testing-library/react'
import { afterEach, describe, expect, it, vi } from 'vitest'
import type { Agent, Session, SessionSwarm, Task } from '../../domain/types'
import { AgentCollabStage, resolveActorOverlaps, type ActorRectSlot } from './AgentCollabStage'
import { ALL_LIVE2D_CHARACTER_IDS, LIVE2D_CHARACTER_SPECS } from './Live2DMascotRig'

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

describe('AgentCollabStage (Frameless Roaming Companions)', () => {
  afterEach(() => {
    localStorage.clear()
    vi.restoreAllMocks()
  })

  it('shows only actively working/approval subagents and peers while hiding idle/completed ones', async () => {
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
    const idlePeerAgy = makeSession({
      id: 'agy-peer-idle',
      agent_id: 'local-agy',
      title: 'AGY 摸鱼邻居',
      status: 'idle',
    })
    const workingPeerAgy = makeSession({
      id: 'agy-peer-busy',
      agent_id: 'local-agy',
      title: 'AGY 隔壁干活',
      status: 'running',
    })
    const runningTask: Task = {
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
    const completedTask: Task = {
      id: 'task-sub-done',
      kind: 'subagent',
      title: '已下班子代理',
      status: 'completed',
      agent_id: 'local-codex',
      session_id: 'codex-main',
      progress: { role: 'Finished Worker' },
      command: null,
      target_id: null,
      logs: [],
      created_at: '2026-12-01T17:05:00Z',
      updated_at: '2026-12-01T17:08:00Z',
    }

    const { container } = renderWithProviders(
      <AgentCollabStage
        session={current}
        agent={agents['local-codex']}
        agents={agents}
        allSessions={[current, hermesDeleg, idlePeerAgy, workingPeerAgy]}
        tasks={[runningTask, completedTask]}
        messages={[]}
        collapsed={false}
        onToggleCollapsed={vi.fn()}
        onOpenSession={onOpenSession}
        onOpenTask={onOpenTask}
        onOpenMultiReview={onOpenMultiReview}
      />,
    )

    // Frameless overlay — no boxed studio or idle tea-room lounge
    expect(container.querySelector('.agent-collab-stage.is-frameless')).not.toBeNull()
    expect(screen.queryByText('隔壁工位 · 茶水间')).not.toBeInTheDocument()

    // Inactive subagent & idle peer MUST NOT be rendered
    expect(screen.queryByRole('button', { name: /已下班子代理/ })).not.toBeInTheDocument()
    expect(screen.queryByRole('button', { name: /AGY 摸鱼邻居/ })).not.toBeInTheDocument()

    // Active boss + running Hermes + running subagent task + running peer = 4 roaming Live2D companions
    expect(container.querySelectorAll('button.acs-actor')).toHaveLength(4)
    expect(container.querySelectorAll('img.acs-bot-sprite')).toHaveLength(0)
    expect(screen.getByText('串门')).toBeInTheDocument()
    expect(screen.queryByText('隔壁')).not.toBeInTheDocument()
    const live2dKinds = Array.from(container.querySelectorAll<HTMLElement>('.l2d-rig')).map(
      (rig) => rig.getAttribute('data-live2d'),
    )
    expect(live2dKinds).toContain('kuro')
    expect(live2dKinds).toContain('sora')
    expect(live2dKinds).toContain('stella')

    // Poke Hermes -> happy Live2D reaction + anchored floating mini-card
    const hermesBtn = screen.getByRole('button', { name: /Hermes 侦察员/ })
    fireEvent.click(hermesBtn)
    expect(hermesBtn.querySelector('.l2d-rig')?.getAttribute('data-state')).toBe('happy')
    expect(screen.getByRole('region', { name: '小伙伴小名片' })).toBeInTheDocument()

    fireEvent.click(screen.getByRole('button', { name: '去它工位' }))
    await waitFor(() => {
      expect(onOpenSession).toHaveBeenCalledWith('local-hermes', 'hermes-deleg')
    })

    // Poke Codex subagent task -> opens task log button; Escape dismisses mini-card
    fireEvent.click(screen.getByRole('button', { name: /单测小帮手/ }))
    fireEvent.click(screen.getByRole('button', { name: '看日志' }))
    expect(onOpenTask).toHaveBeenCalledWith('task-sub-1')
    fireEvent.keyDown(window, { key: 'Escape' })
    expect(screen.queryByRole('region', { name: '小伙伴小名片' })).not.toBeInTheDocument()

    // Double-click triggers spin celebration
    fireEvent.doubleClick(hermesBtn)
    expect(hermesBtn.getAttribute('data-spinning')).toBe('true')

    // Drop treat spawns floating snack and switches EVERY visible Live2D companion to happy state
    fireEvent.click(screen.getByRole('button', { name: '投喂咖啡' }))
    expect(container.querySelector('.acs-dropped-treat')).not.toBeNull()
    const happyStates = Array.from(container.querySelectorAll<HTMLElement>('.l2d-rig')).map(
      (rig) => rig.getAttribute('data-state'),
    )
    expect(happyStates).toHaveLength(4)
    expect(happyStates.every((st) => st === 'happy')).toBe(true)

    fireEvent.click(screen.getByRole('button', { name: '摇人干活' }))
    expect(onOpenMultiReview).toHaveBeenCalledTimes(1)
  })

  it('hides idle/stopped/killed swarm workers, renders solo boss without empty cages, and supports pause + collapse', () => {
    const onToggleCollapsed = vi.fn()
    const solo = makeSession({ id: 'solo-1', agent_id: 'local-hermes', title: '摸鱼小哥' })
    const swarmWithInactive: SessionSwarm = {
      supported: true,
      available: true,
      active: true,
      kind: 'swarm',
      title: '星群',
      coordinator_session_id: 'solo-1',
      current_session_id: 'solo-1',
      is_coordinator: true,
      summary: { total: 4, working: 1, waiting: 1, stopped: 1, killed: 1 },
      members: [
        { name: 'coordinator', role: 'Coordinator', is_coordinator: true, state: 'waiting', conversation_id: 'solo-1' },
        { name: 'active-worker', role: 'UI Worker', is_coordinator: false, state: 'working', conversation_id: 'w-1' },
        { name: 'waiting-worker', role: 'Idle Helper', is_coordinator: false, state: 'waiting', conversation_id: 'w-2' },
        { name: 'stopped-worker', role: 'Stopped Helper', is_coordinator: false, state: 'stopped', conversation_id: 'w-3' },
        { name: 'killed-worker', role: 'Killed Helper', is_coordinator: false, state: 'killed', conversation_id: 'w-4' },
      ],
      board: [],
    }

    const { container, rerender } = renderWithProviders(
      <AgentCollabStage
        session={solo}
        agent={agents['local-hermes']}
        agents={agents}
        allSessions={[solo]}
        tasks={[]}
        messages={[]}
        swarm={swarmWithInactive}
        collapsed={false}
        onToggleCollapsed={onToggleCollapsed}
        onOpenSession={vi.fn()}
      />,
    )

    // Only coordinator + active-worker shown; waiting/stopped/killed workers hidden
    expect(container.querySelectorAll('button.acs-actor')).toHaveLength(2)
    expect(screen.getByRole('button', { name: /active-worker/ })).toBeInTheDocument()
    expect(screen.queryByRole('button', { name: /waiting-worker/ })).not.toBeInTheDocument()
    expect(screen.queryByRole('button', { name: /stopped-worker/ })).not.toBeInTheDocument()
    expect(screen.queryByRole('button', { name: /killed-worker/ })).not.toBeInTheDocument()

    // Pause roaming toggle changes accessible label without setting aria-pressed (WCAG 2.2.2)
    const pauseBtn = screen.getByRole('button', { name: '暂停散步' })
    expect(pauseBtn).not.toHaveAttribute('aria-pressed')
    fireEvent.click(pauseBtn)
    expect(container.querySelector('.agent-collab-stage')?.getAttribute('data-paused')).toBe('true')
    const resumeBtn = screen.getByRole('button', { name: '继续散步' })
    expect(resumeBtn).not.toHaveAttribute('aria-pressed')
    fireEvent.click(resumeBtn)
    expect(container.querySelector('.agent-collab-stage')?.getAttribute('data-paused')).toBe('false')

    // Solo mode without swarm renders only main buddy and zero empty plinth boxes
    rerender(
      <QueryClientProvider client={new QueryClient()}>
        <MantineProvider>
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
          />
        </MantineProvider>
      </QueryClientProvider>,
    )
    expect(container.querySelectorAll('button.acs-actor')).toHaveLength(1)
    expect(container.querySelector('.acs-empty-seats')).toBeNull()

    fireEvent.click(screen.getByRole('button', { name: '收起工位小剧场' }))
    expect(onToggleCollapsed).toHaveBeenCalledTimes(1)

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
            swarm={swarmWithInactive}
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

  it('assigns distinct role-aware figurines to active same-agent subagents and allows cycling look via 换造型', () => {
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
        status: 'running',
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
        status: 'running',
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
        status: 'waiting_approval',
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
        status: 'running',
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
    expect(kinds[0]).toBe('stella')
    expect(kinds).toContain('stella_classic')
    expect(kinds).toContain('kuro')
    expect(kinds).toContain('sora')
    expect(kinds).toContain('mochi')

    // Click boss -> click 换造型 -> model kind advances to next Live2D character and persists
    fireEvent.click(actorEls[0])
    const cycleBtn = screen.getByRole('button', { name: '换造型' })
    fireEvent.click(cycleBtn)
    expect(actorEls[0].getAttribute('data-model-kind')).toBe('kuro')
  })

  it('spawns bots and dropped treats strictly inside measured open whitespace rather than over chat text', () => {
    const makeRect = (left: number, top: number, width: number, height: number): DOMRect =>
      ({
        left,
        top,
        width,
        height,
        right: left + width,
        bottom: top + height,
        x: left,
        y: top,
        toJSON: () => ({}),
      }) as DOMRect

    vi.spyOn(HTMLElement.prototype, 'getBoundingClientRect').mockImplementation(function (this: HTMLElement) {
      if (this.classList.contains('agent-collab-stage')) return makeRect(0, 0, 1920, 1080)
      if (this.classList.contains('transcript-inner')) return makeRect(320, 0, 1280, 900)
      if (this.classList.contains('composer-card')) return makeRect(320, 920, 1280, 136)
      if (this.classList.contains('turn-minimap-rail')) return makeRect(1894, 240, 16, 420)
      return makeRect(0, 0, 0, 0)
    })

    const parseTranslateX = (el: HTMLElement): number => {
      const m = el.style.transform.match(/translate3d\((-?\d+(?:\.\d+)?)px,\s*(-?\d+(?:\.\d+)?)px/)
      expect(m, `expected translate3d transform on ${el.className}, got "${el.style.transform}"`).not.toBeNull()
      return Number(m![1])
    }

    const boss = makeSession({ id: 'ws-boss', agent_id: 'local-agy', title: '代码审查', status: 'running' })
    const workers: Task[] = [
      {
        id: 'ws-w1',
        kind: 'subagent',
        title: '日志追踪',
        status: 'running',
        agent_id: 'local-agy',
        session_id: 'ws-boss',
        progress: { role: 'research' },
        command: null,
        target_id: null,
        logs: [],
        created_at: '2026-12-02T01:00:00Z',
        updated_at: '2026-12-02T01:01:00Z',
      },
      {
        id: 'ws-w2',
        kind: 'subagent',
        title: '单测验证',
        status: 'running',
        agent_id: 'local-agy',
        session_id: 'ws-boss',
        progress: { role: 'engineer' },
        command: null,
        target_id: null,
        logs: [],
        created_at: '2026-12-02T01:00:00Z',
        updated_at: '2026-12-02T01:01:00Z',
      },
    ]

    const { container } = renderWithProviders(
      <div className="chat-layout has-collab-stage">
        <section className="chat-column">
          <div className="transcript-wrap">
            <div className="transcript">
              <div className="transcript-inner" />
            </div>
            <nav className="turn-minimap">
              <div className="turn-minimap-rail" />
            </nav>
          </div>
          <div className="composer-card" />
        </section>
        <AgentCollabStage
          session={boss}
          agent={agents['local-agy']}
          agents={agents}
          allSessions={[boss]}
          tasks={workers}
          messages={[]}
          collapsed={false}
          onToggleCollapsed={vi.fn()}
          onOpenSession={vi.fn()}
        />
      </div>,
    )

    const anchors = Array.from(container.querySelectorAll<HTMLElement>('.acs-roam-anchor'))
    expect(anchors).toHaveLength(3)

    // Boss (idx 0) and Worker 1 (idx 1) sit strictly in open right whitespace [1610, 1886 - boxW]
    const bossX = parseTranslateX(anchors[0])
    const worker1X = parseTranslateX(anchors[1])
    expect(bossX).toBeGreaterThanOrEqual(1610)
    expect(bossX + 156).toBeLessThanOrEqual(1886)
    expect(worker1X).toBeGreaterThanOrEqual(1610)
    expect(worker1X + 144).toBeLessThanOrEqual(1886)

    // Worker 2 (idx 2) gracefully balances into open left whitespace [14, 310 - 144]
    const worker2X = parseTranslateX(anchors[2])
    expect(worker2X).toBeGreaterThanOrEqual(14)
    expect(worker2X + 144).toBeLessThanOrEqual(310)

    // Dropping a treat also lands strictly inside open right whitespace (never over chat text!)
    fireEvent.click(screen.getByRole('button', { name: '投喂咖啡' }))
    const treatEl = container.querySelector<HTMLElement>('.acs-dropped-treat')
    expect(treatEl).not.toBeNull()
    const treatLeft = parseTranslateX(treatEl!)
    expect(treatLeft).toBeGreaterThanOrEqual(1610)
    expect(treatLeft + 44).toBeLessThanOrEqual(1886)
  })

  it('never stacks bots on top of each other even from identical coordinates or narrow corridors', () => {
    // 1. Identical coordinates in a narrow right corridor (cannot fit side-by-side -> separates cleanly along Y)
    const narrowBounds = { minX: 1610, maxX: 1650, minY: 28, maxY: 820 }
    const narrowSlots: ActorRectSlot[] = [
      { id: 'boss', x: 1620, y: 28, w: 156, h: 148, bounds: narrowBounds },
      { id: 'peer-1', x: 1620, y: 28, w: 144, h: 122, bounds: narrowBounds },
      { id: 'worker-1', x: 1620, y: 28, w: 144, h: 132, bounds: narrowBounds },
      { id: 'peer-2', x: 1620, y: 28, w: 144, h: 122, bounds: narrowBounds },
    ]
    resolveActorOverlaps(narrowSlots, { passes: 16, pad: 12 })

    for (const s of narrowSlots) {
      expect(s.x).toBeGreaterThanOrEqual(narrowBounds.minX)
      expect(s.x).toBeLessThanOrEqual(narrowBounds.maxX)
      expect(s.y).toBeGreaterThanOrEqual(narrowBounds.minY)
      expect(s.y).toBeLessThanOrEqual(narrowBounds.maxY)
    }
    for (let i = 0; i < narrowSlots.length; i += 1) {
      for (let j = i + 1; j < narrowSlots.length; j += 1) {
        const a = narrowSlots[i]
        const b = narrowSlots[j]
        const dx = Math.abs(a.x + a.w * 0.5 - (b.x + b.w * 0.5))
        const dy = Math.abs(a.y + a.h * 0.5 - (b.y + b.h * 0.5))
        const separated = dx >= (a.w + b.w) * 0.5 + 11 || dy >= (a.h + b.h) * 0.5 + 11
        expect(separated, `expected ${a.id} and ${b.id} not to overlap (dx=${dx}, dy=${dy})`).toBe(true)
      }
    }

    // 2. Locked (selected) bot stays stationary while overlapping neighbor yields cleanly
    const wideBounds = { minX: 1500, maxX: 1850, minY: 28, maxY: 820 }
    const lockedSlots: ActorRectSlot[] = [
      { id: 'selected', x: 1620, y: 300, w: 156, h: 148, bounds: wideBounds, locked: true },
      { id: 'neighbor', x: 1628, y: 312, w: 144, h: 122, bounds: wideBounds },
    ]
    resolveActorOverlaps(lockedSlots, { passes: 10, pad: 12 })
    expect(lockedSlots[0].x).toBe(1620)
    expect(lockedSlots[0].y).toBe(300)
    const dx2 = Math.abs(lockedSlots[0].x + 78 - (lockedSlots[1].x + 72))
    const dy2 = Math.abs(lockedSlots[0].y + 74 - (lockedSlots[1].y + 61))
    expect(dx2 >= 150 + 11 || dy2 >= 135 + 11).toBe(true)
  })

  it('opens a non-modal stealth corner arcade that auto-tucks on mouse leave and reveals on mouse enter', async () => {
    const boss = makeSession({
      id: 'arcade-boss',
      agent_id: 'local-codex',
      title: '摸鱼对手',
      status: 'running',
    })

    const { container } = renderWithProviders(
      <AgentCollabStage
        session={boss}
        agent={agents['local-codex']}
        agents={agents}
        allSessions={[boss]}
        tasks={[]}
        messages={[]}
        collapsed={false}
        onToggleCollapsed={vi.fn()}
        onOpenSession={vi.fn()}
      />,
    )

    // Click the roaming bot to open its floating mini-card, then click 来一盘
    fireEvent.click(screen.getByRole('button', { name: /摸鱼对手/ }))
    fireEvent.click(screen.getByRole('button', { name: /来一盘/ }))

    // Non-modal stealth corner dock opens expanded with 简单/困难 difficulty (not 摸鱼)
    const dock = container.querySelector<HTMLElement>('.bot-arcade-dock')
    expect(dock).not.toBeNull()
    expect(dock?.getAttribute('data-tucked')).toBe('false')
    expect(screen.getByRole('heading', { level: 2, name: '摸鱼对手' })).toBeInTheDocument()
    expect(screen.getByRole('button', { name: '简单' })).toBeInTheDocument()
    expect(screen.getByRole('button', { name: '困难' })).toBeInTheDocument()

    // Mouse leaves dock -> auto-tucks cleanly into right edge; mouse enters -> expands immediately
    fireEvent.mouseLeave(dock!)
    await waitFor(
      () => {
        expect(dock?.getAttribute('data-tucked')).toBe('true')
      },
      { timeout: 600 },
    )
    fireEvent.mouseEnter(dock!)
    expect(dock?.getAttribute('data-tucked')).toBe('false')

    // Play Gomoku center intersection & verify clicking a cell (which disables/blurs it) does NOT tuck the dock
    const centerCell = screen.getByRole('button', { name: /五子棋第 7 行第 7 列/ })
    fireEvent.pointerDown(centerCell)
    fireEvent.click(centerCell)
    fireEvent.blur(centerCell, { relatedTarget: null })
    expect(centerCell).toHaveAttribute('aria-label', '五子棋第 7 行第 7 列 黑子')
    await waitFor(
      () => {
        expect(screen.getAllByRole('button', { name: /白子/ }).length).toBe(1)
      },
      { timeout: 1500 },
    )
    expect(dock?.getAttribute('data-tucked')).toBe('false')

    // Pin toggle keeps the panel open without closing it or tucking on mouseLeave
    fireEvent.click(screen.getByRole('button', { name: '固定不自动藏边' }))
    expect(container.querySelector('.bot-arcade-dock')).not.toBeNull()
    fireEvent.mouseLeave(dock!)
    await new Promise((r) => setTimeout(r, 220))
    expect(dock?.getAttribute('data-tucked')).toBe('false')
    fireEvent.click(screen.getByRole('button', { name: '恢复移开自动藏边' }))
    fireEvent.mouseEnter(dock!)

    // Switch to Tic-Tac-Toe and play center cell
    fireEvent.click(screen.getByRole('tab', { name: '井字棋' }))
    const tttCenter = screen.getByRole('button', { name: /井字棋第 2 行第 2 列/ })
    fireEvent.click(tttCenter)
    expect(tttCenter).toHaveTextContent('✕')
    await waitFor(
      () => {
        expect(screen.getAllByRole('button', { name: /BotO/ }).length).toBe(1)
      },
      { timeout: 1500 },
    )

    // Switch to Connect Four and drop in column 4
    fireEvent.click(screen.getByRole('tab', { name: '四子棋' }))
    fireEvent.click(screen.getByRole('button', { name: /四子棋第 4 列第 1 行/ }))
    expect(screen.getByRole('button', { name: /四子棋第 4 列第 6 行 玩家橙子/ })).toBeInTheDocument()

    // Switch to Rock-Paper-Scissors and throw 石头
    fireEvent.click(screen.getByRole('tab', { name: '猜拳' }))
    fireEvent.click(screen.getByRole('button', { name: /石头/ }))
    expect(screen.getByLabelText('猜拳对决台')).toBeInTheDocument()

    // Close arcade cleanly
    fireEvent.click(screen.getByRole('button', { name: '关闭对弈面板' }))
    expect(container.querySelector('.bot-arcade-dock')).toBeNull()
  })

  it('ships all 5 Live2D character organ sets on disk, keeps default offline fallback, and retires legacy Blender directories', () => {
    const robotsRoot = path.resolve(__dirname, '../../../public/studio-robots')
    const states = ['working', 'idle', 'approval', 'happy']

    // Desktop offline fallback directory remains intact
    for (const state of states) {
      expect(existsSync(path.join(robotsRoot, 'default', `${state}.webp`)), `default/${state}.webp missing`).toBe(true)
    }

    // All 5 Live2D characters ship their 4 state previews + every organ WebP declared in LIVE2D_CHARACTER_SPECS
    for (const id of ALL_LIVE2D_CHARACTER_IDS) {
      for (const state of states) {
        expect(existsSync(path.join(robotsRoot, id, `${state}.webp`)), `${id}/${state}.webp missing`).toBe(true)
      }
      const spec = LIVE2D_CHARACTER_SPECS[id]
      for (const [layerKey, url] of Object.entries(spec.layers)) {
        if (!url) continue
        expect(url.startsWith(`/studio-robots/${id}/layer_`), `invalid layer URL ${url}`).toBe(true)
        const fileName = url.slice(`/studio-robots/${id}/`.length)
        expect(existsSync(path.join(robotsRoot, id, fileName)), `${id}/${fileName} (${layerKey}) missing`).toBe(true)
      }
    }

    // Legacy retired Blender 3D robot directories are removed
    for (const legacy of ['antigravity', 'codex', 'hermes', 'scout', 'studio', 'engineer', 'radar', 'scholar', 'catbot']) {
      expect(existsSync(path.join(robotsRoot, legacy)), `retired Blender dir ${legacy} should be removed`).toBe(false)
    }
  })

  it('switches across all 5 Live2D characters via one-click skin strip, renders specialized bones, and shows Live2D bust in arcade', () => {
    const boss = makeSession({
      id: 'stella-boss',
      agent_id: 'local-agy',
      title: '星序主控',
      status: 'running',
    })

    const { container } = renderWithProviders(
      <AgentCollabStage
        session={boss}
        agent={agents['local-agy']}
        agents={agents}
        allSessions={[boss]}
        tasks={[]}
        messages={[]}
        collapsed={false}
        onToggleCollapsed={vi.fn()}
        onOpenSession={vi.fn()}
      />,
    )

    // Antigravity boss defaults directly to Ikaros-inspired Stella ('stella') with wings & flowing back hair
    const actorBtn = screen.getByRole('button', { name: /星序主控/ })
    expect(actorBtn.getAttribute('data-model-kind')).toBe('stella')
    let rig = actorBtn.querySelector<HTMLElement>('.l2d-rig[data-live2d="stella"]')
    expect(rig).not.toBeNull()
    expect(rig?.querySelector('.l2d-legs')).not.toBeNull()
    expect(rig?.querySelector('.l2d-jacket')).not.toBeNull()
    expect(rig?.querySelector('.l2d-wing-l')).not.toBeNull()
    expect(rig?.querySelector('.l2d-wing-r')).not.toBeNull()
    expect(rig?.querySelector('.l2d-back-hair')).not.toBeNull()
    expect(rig?.querySelector('.l2d-arm-l')).not.toBeNull()
    expect(rig?.querySelector('.l2d-arm-r')).not.toBeNull()
    expect(rig?.querySelector('.l2d-iris-clip .l2d-iris-img')).not.toBeNull()
    expect(rig?.querySelector('.l2d-mouth-closed')).not.toBeNull()

    // Open mini-card and switch to preserved Classic Stella skin (暖白) -> antenna + twin-tails + skirt
    fireEvent.click(actorBtn)
    fireEvent.click(screen.getByRole('button', { name: '暖白' }))
    expect(actorBtn.getAttribute('data-model-kind')).toBe('stella_classic')
    rig = actorBtn.querySelector<HTMLElement>('.l2d-rig[data-live2d="stella_classic"]')
    expect(rig?.querySelector('.l2d-antenna')).not.toBeNull()
    expect(rig?.querySelector('.l2d-back-hair-l')).not.toBeNull()
    expect(rig?.querySelector('.l2d-back-hair-r')).not.toBeNull()
    expect(rig?.querySelector('.l2d-skirt')).not.toBeNull()

    // Switch to Kuro (小墨) -> cat ears + wagging tail + skirt
    fireEvent.click(screen.getByRole('button', { name: '小墨' }))
    expect(actorBtn.getAttribute('data-model-kind')).toBe('kuro')
    rig = actorBtn.querySelector<HTMLElement>('.l2d-rig[data-live2d="kuro"]')
    expect(rig?.querySelector('.l2d-ear-l')).not.toBeNull()
    expect(rig?.querySelector('.l2d-ear-r')).not.toBeNull()
    expect(rig?.querySelector('.l2d-tail')).not.toBeNull()
    expect(rig?.querySelector('.l2d-skirt')).not.toBeNull()

    // Switch to Mochi (柴宝) -> Shiba ears + wagging tail + sparkle celebration
    fireEvent.click(screen.getByRole('button', { name: '柴宝' }))
    expect(actorBtn.getAttribute('data-model-kind')).toBe('mochi')
    rig = actorBtn.querySelector<HTMLElement>('.l2d-rig[data-live2d="mochi"]')
    expect(rig?.querySelector('.l2d-ear-l')).not.toBeNull()
    expect(rig?.querySelector('.l2d-ear-r')).not.toBeNull()
    expect(rig?.querySelector('.l2d-tail')).not.toBeNull()
    expect(rig?.getAttribute('data-state')).toBe('happy')
    expect(rig?.getAttribute('data-face')).toBe('happy')
    expect(rig?.querySelector('.l2d-vfx-happy.is-visible')).not.toBeNull()

    // Pause roaming propagates cleanly to the Live2D rig (WCAG 2.2.2)
    fireEvent.click(screen.getByRole('button', { name: '暂停散步' }))
    expect(rig?.getAttribute('data-paused')).toBe('true')

    // Opening BotArcadeModal renders the active Live2D character as a live bust avatar
    fireEvent.click(screen.getByRole('button', { name: /来一盘/ }))
    const arcadeBust = container.querySelector('.bot-arcade-avatar.is-live2d .l2d-rig.is-bust[data-live2d="mochi"]')
    expect(arcadeBust).not.toBeNull()
  })

  it('keeps Live2D cursor eye/head tracking, wing flapping, and hover wave active even when OS reports prefers-reduced-motion: reduce', () => {
    const origMatchMedia = window.matchMedia
    window.matchMedia = vi.fn().mockImplementation((query: string) => ({
      matches: query.includes('prefers-reduced-motion: reduce'),
      media: query,
      onchange: null,
      addEventListener: vi.fn(),
      removeEventListener: vi.fn(),
      addListener: vi.fn(),
      removeListener: vi.fn(),
      dispatchEvent: vi.fn(),
    }))

    const rafCallbacks: FrameRequestCallback[] = []
    const origRaf = window.requestAnimationFrame
    const origCancelRaf = window.cancelAnimationFrame
    window.requestAnimationFrame = vi.fn((cb: FrameRequestCallback) => {
      rafCallbacks.push(cb)
      return rafCallbacks.length
    })
    window.cancelAnimationFrame = vi.fn()

    try {
      const boss = makeSession({
        id: 'stella-reduced',
        agent_id: 'local-agy',
        title: '星序追视测试',
        status: 'idle',
      })

      const { container } = renderWithProviders(
        <AgentCollabStage
          session={boss}
          agent={agents['local-agy']}
          agents={agents}
          allSessions={[boss]}
          tasks={[]}
          messages={[]}
          collapsed={false}
          onToggleCollapsed={vi.fn()}
          onOpenSession={vi.fn()}
        />,
      )

      const rig = container.querySelector<HTMLElement>('.l2d-rig[data-live2d="stella"]')
      expect(rig).not.toBeNull()
      vi.spyOn(rig!, 'getBoundingClientRect').mockReturnValue({
        left: 400,
        top: 200,
        width: 144,
        height: 144,
        right: 544,
        bottom: 344,
        x: 400,
        y: 200,
        toJSON: () => ({}),
      } as DOMRect)

      // Move pointer cleanly to the right & near Stella -> should drive iris, 2.5D head turn, wings, hair & hover wave
      fireEvent.mouseMove(window, { clientX: 560, clientY: 220 })
      const t0 = performance.now()
      for (let step = 1; step <= 18; step += 1) {
        const batch = rafCallbacks.splice(0, rafCallbacks.length)
        for (const cb of batch) cb(t0 + step * 24)
      }

      const iris = rig!.querySelector<HTMLElement>('.l2d-iris-img')
      const head = rig!.querySelector<HTMLElement>('.l2d-head-group')
      const armR = rig!.querySelector<HTMLElement>('.l2d-arm-r')
      const wingL = rig!.querySelector<HTMLElement>('.l2d-wing-l')
      const wingR = rig!.querySelector<HTMLElement>('.l2d-wing-r')
      const backHair = rig!.querySelector<HTMLElement>('.l2d-back-hair')

      expect(iris?.style.translate).not.toBe('')
      expect(iris?.style.translate).not.toBe('0% 0%')
      expect(head?.style.transform).toContain('rotateY(')
      expect(armR?.style.rotate).not.toBe('0deg')
      expect(wingL?.style.rotate).not.toBe('0deg')
      expect(wingR?.style.rotate).not.toBe('0deg')
      expect(backHair?.style.rotate).not.toBe('0deg')
    } finally {
      window.matchMedia = origMatchMedia
      window.requestAnimationFrame = origRaf
      window.cancelAnimationFrame = origCancelRaf
    }
  })

  it('auto-collapses the micro-dock menu by default, expands on hover, and re-collapses when pointer leaves', async () => {
    const current = makeSession({
      id: 'dock-hover-main',
      agent_id: 'local-codex',
      title: 'Codex 主控',
      status: 'running',
    })

    renderWithProviders(
      <AgentCollabStage
        session={current}
        agent={agents['local-codex']}
        agents={agents}
        allSessions={[current]}
        tasks={[]}
        messages={[]}
        collapsed={false}
        onToggleCollapsed={vi.fn()}
        onOpenSession={vi.fn()}
        onOpenMultiReview={vi.fn()}
      />,
    )

    const dock = screen.getByRole('toolbar', { name: '工位小剧场控制' })
    expect(dock).toHaveAttribute('data-expanded', 'false')

    // Hovering expands immediately
    fireEvent.mouseEnter(dock)
    expect(dock).toHaveAttribute('data-expanded', 'true')

    // Leaving schedules auto-collapse after a brief grace delay
    fireEvent.mouseLeave(dock)
    await waitFor(
      () => {
        expect(dock).toHaveAttribute('data-expanded', 'false')
      },
      { timeout: 1000 },
    )

    // Clicking the status capsule toggles expanded state for touch devices, and Escape collapses it
    const statusBtn = screen.getByRole('button', { name: /1 干活中/ })
    fireEvent.click(statusBtn)
    expect(dock).toHaveAttribute('data-expanded', 'true')
    fireEvent.keyDown(window, { key: 'Escape' })
    expect(dock).toHaveAttribute('data-expanded', 'false')
  })
})
