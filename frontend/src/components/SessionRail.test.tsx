import { MantineProvider } from '@mantine/core'
import { act, fireEvent, render, screen, waitFor, within } from '@testing-library/react'
import { api } from '../api/client'
import { useAstrorderStore } from '../state/store'
import { useBackgroundTasks } from '../state/backgroundTasks'
import { scopeKey } from '../domain/semantics'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { SessionRail } from './SessionRail'
import type { Agent, Project, Session } from '../domain/types'

beforeEach(() => {
  useAstrorderStore.setState({ notifications: {} })
  const preferences = { appearance: {}, session_pins: {}, pinned_projects: [], project_order: [] }
  vi.spyOn(api, 'getPreferences').mockResolvedValue(preferences)
  vi.spyOn(api, 'importPreferences').mockImplementation(async values => ({ ...preferences, ...values, appearance: values.appearance as typeof preferences.appearance || {} }))
  vi.spyOn(api, 'updatePreferences').mockImplementation(async values => ({ ...preferences, ...values, appearance: values.appearance as typeof preferences.appearance || {} }))
})

const agents: Record<string, Agent> = {
  local: {
    id: 'local',
    kind: 'hermes',
    name: '本机 Hermes',
    status: 'ready',
    capabilities: [],
    limitation: null,
    source_id: 'source-local',
    profile_name: 'hermes',
  },
  codex: {
    id: 'codex',
    kind: 'codex',
    name: '本机 Codex',
    status: 'ready',
    capabilities: [],
    limitation: null,
    source_id: 'source-codex',
  },
  remote: {
    id: 'remote',
    kind: 'hermes',
    name: 'WSL 开发',
    status: 'ready',
    capabilities: [],
    limitation: null,
    source_id: 'source-remote',
    connection_id: 'ssh-wsl',
    profile_name: 'default',
  },
}

const sessions: Session[] = [
  {
    id: 'local-1',
    agent_id: 'local',
    title: '本机会话',
    workspace: '/repo',
    status: 'idle',
    updated_at: '2026-09-07T10:00:00Z',
    source_id: 'source-local',
    project_id: 'same-native-project-id',
    project_name: '同名项目',
    control_state: 'readonly',
  },
  {
    id: 'remote-1',
    agent_id: 'remote',
    title: '远程会话',
    workspace: '/repo',
    status: 'running',
    updated_at: '2026-09-07T11:00:00Z',
    source_id: 'source-remote',
    connection_id: 'ssh-wsl',
    project_id: 'same-native-project-id',
    project_name: '同名项目',
    control_state: 'readonly',
  },
]

const projects: Project[] = [
  {
    id: 'project-row-local',
    source_id: 'source-local',
    agent_id: 'local',
    project_id: 'same-native-project-id',
    project_name: '同名项目',
    workspace: '/repo',
    session_count: 1,
    updated_at: '2026-09-07T10:00:00Z',
  },
  {
    id: 'project-row-remote',
    source_id: 'source-remote',
    connection_id: 'ssh-wsl',
    agent_id: 'remote',
    project_id: 'same-native-project-id',
    project_name: '同名项目',
    workspace: '/repo',
    session_count: 1,
    updated_at: '2026-09-07T11:00:00Z',
  },
  {
    id: 'project-row-empty',
    source_id: 'source-remote',
    connection_id: 'ssh-wsl',
    agent_id: 'remote',
    project_id: 'empty-project-id',
    project_name: '空项目',
    workspace: '/empty',
    session_count: 0,
    updated_at: '2026-09-07T09:00:00Z',
  },
]

describe('SessionRail project-first grouping', () => {
  it('preserves the catalog and concurrent sessions throughout creation', async () => {
    useAstrorderStore.getState().resetRuntime()
    useAstrorderStore.getState().hydrateBootstrap({
      protocol_version: 1, cursor: 7, agents: Object.values(agents), projects, sessions,
    })
    const catalog = useAstrorderStore.getState().projects
    const created = { ...sessions[0], id: 'created', title: '新建测试' }
    const concurrent = { ...sessions[1], id: 'concurrent' }
    let resolve!: (value: Session) => void
    const request = vi.spyOn(api, 'createSession').mockImplementation(() => new Promise<Session>((done) => { resolve = done }))
    const snapshots: string[][] = []
    const unsubscribe = useAstrorderStore.subscribe((state) => snapshots.push(Object.keys(state.projects)))
    function ConnectedRail() {
      const state = useAstrorderStore()
      return <SessionRail sessions={Object.values(state.sessions)} agents={state.agents} projects={Object.values(state.projects)} onSelect={() => {}} />
    }
    const view = render(<MantineProvider><ConnectedRail /></MantineProvider>)
    try {
      const localBtn = screen.getAllByRole('button', { name: '新建会话' })[1]
      fireEvent.click(localBtn)
      fireEvent.change(await screen.findByLabelText('选择 Agent'), { target: { value: sessions[0].agent_id } })
      fireEvent.click(screen.getByRole('button', { name: '创建会话' }))
      await waitFor(() => expect(request).toHaveBeenCalledTimes(1))
      act(() => useAstrorderStore.setState((state) => ({ sessions: { ...state.sessions, [scopeKey(concurrent.agent_id, concurrent.id)]: concurrent } })))
      await act(async () => resolve(created))
      await waitFor(() => expect(useAstrorderStore.getState().sessions[scopeKey(created.agent_id, created.id)]).toEqual(created))
      expect(useAstrorderStore.getState().projects).toBe(catalog)
      expect(snapshots.every((keys) => keys.length === projects.length)).toBe(true)
      expect(view.container.querySelectorAll('.session-project-group')).toHaveLength(3)
      expect(useAstrorderStore.getState().sessions[scopeKey(concurrent.agent_id, concurrent.id)]).toEqual(concurrent)
    } finally {
      unsubscribe()
      request.mockRestore()
      view.unmount()
      useAstrorderStore.getState().resetRuntime()
    }
  })

  it('keeps same-name projects isolated by stable source without rendering a source parent', () => {
    render(
      <MantineProvider>
        <SessionRail sessions={sessions} agents={agents} projects={projects} onSelect={vi.fn()} />
      </MantineProvider>,
    )

    expect(screen.getAllByRole('button', { name: /同名项目.*个会话/ })).toHaveLength(2)
    const remoteProject = screen.getByRole('button', { name: /同名项目.*WSL 开发/ })
    expect(remoteProject).toBeInTheDocument()
    const source = remoteProject.querySelector('.session-project-source')
    const count = remoteProject.querySelector('.session-count')
    expect(source).toBeInTheDocument()
    expect(count).toBeInTheDocument()
    expect(source!.compareDocumentPosition(count!) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy()
    expect(screen.getByRole('button', { name: /空项目.*0 个会话/ })).toBeInTheDocument()
    expect(screen.queryByRole('region', { name: /本机 Hermes 会话/ })).not.toBeInTheDocument()
    expect(screen.queryByRole('region', { name: /WSL 开发 会话/ })).not.toBeInTheDocument()
    expect(screen.queryByText('Astrorder-owned')).not.toBeInTheDocument()
    expect(screen.queryByText('本机 Hermes')).not.toBeInTheDocument()
    expect(document.querySelector('.session-project-drag')).not.toBeInTheDocument()
    expect(remoteProject).toHaveAttribute('draggable', 'true')
  })

  it('opens the corresponding project and session action menus on right click without selecting', async () => {
    const onSelect = vi.fn()
    const view = render(
      <MantineProvider>
        <SessionRail sessions={sessions} agents={agents} projects={projects} onSelect={onSelect} />
      </MantineProvider>,
    )
    const project = within(view.container).getByRole('button', { name: /空项目.*0 个会话/ })
    fireEvent.contextMenu(project)
    expect(project.closest('.session-project-group')?.querySelector('button[aria-label="项目操作"]')).toHaveAttribute('aria-expanded', 'true')
    expect(onSelect).not.toHaveBeenCalled()

    fireEvent.contextMenu(within(view.container).getByText('本机会话').closest('.session-row')!)
    expect(await screen.findByRole('menuitem', { name: '重命名' })).toBeInTheDocument()
    expect(within(view.container).getAllByRole('button', { name: '更多操作' }).some(button => button.getAttribute('aria-expanded') === 'true')).toBe(true)
    expect(screen.queryByRole('menuitem', { name: '外观设置' })).not.toBeInTheDocument()
    expect(onSelect).not.toHaveBeenCalled()
    view.unmount()
  })

  it('renders relative time and status dots on the right side of session rows', () => {
    render(
      <MantineProvider>
        <SessionRail sessions={sessions} agents={agents} projects={projects} onSelect={vi.fn()} />
      </MantineProvider>,
    )

    const titles = screen.getAllByText('本机会话')
    expect(titles.length).toBeGreaterThan(0)
    expect(titles[0].closest('.session-row')).toHaveAttribute('draggable', 'true')
    // 确保有相对时间展示区
    const times = document.querySelectorAll('.session-row-time')
    expect(times.length).toBeGreaterThan(0)
    expect(titles[0].closest('.session-project-sessions')).toBeInTheDocument()
    const dots = document.querySelectorAll('.session-row .status-dot')
    expect(dots.length).toBeGreaterThan(0)
    const badge = document.querySelector('.session-row .agent-kind-badge')
    expect(badge?.textContent).toBe('')
    expect(badge?.querySelector('svg, img')).not.toBeNull()
  })

  it('renders the shared star border for sessions that are currently running', () => {
    const runningSessions: Session[] = [
      { ...sessions[0], id: 'run-1', status: 'running' },
      { ...sessions[1], id: 'idle-1', status: 'idle' },
    ]
    render(
      <MantineProvider>
        <SessionRail sessions={runningSessions} agents={agents} projects={projects} onSelect={vi.fn()} />
      </MantineProvider>,
    )
    const runningRows = document.querySelectorAll('.session-row.is-running')
    expect(runningRows.length).toBeGreaterThanOrEqual(1)
    const borders = document.querySelectorAll('.session-row-wrapper.is-running > .session-star-border')
    expect(borders.length).toBeGreaterThanOrEqual(1)
    expect(borders[0].querySelectorAll('.session-star-glint')).toHaveLength(2)
    expect(borders[0].querySelector('svg')).toBeNull()
  })

  it('allows deleting a project and cascades its sessions upon user confirmation', async () => {
    useAstrorderStore.getState().resetRuntime()
    useAstrorderStore.getState().hydrateBootstrap({
      protocol_version: 1,
      cursor: 10,
      agents: Object.values(agents),
      projects,
      sessions,
    })

    const deleteSpy = vi.spyOn(api, 'deleteProject').mockResolvedValue({
      ok: true,
      deleted_sessions: [{ agent_id: 'local', id: 'local-1' }],
    })
    const confirmSpy = vi.spyOn(window, 'confirm').mockReturnValue(false)

    function ConnectedRail() {
      const state = useAstrorderStore()
      return (
        <SessionRail
          sessions={Object.values(state.sessions)}
          agents={state.agents}
          projects={Object.values(state.projects)}
          onSelect={() => {}}
        />
      )
    }

    const view = render(
      <MantineProvider>
        <ConnectedRail />
      </MantineProvider>,
    )

    try {
      const actionButtons = view.container.querySelectorAll('.session-project-actions button[aria-label="项目操作"]')
      expect(actionButtons.length).toBeGreaterThan(0)
      fireEvent.click(actionButtons[0])

      const deleteItem = await screen.findByRole('menuitem', { name: '删除项目' })
      expect(deleteItem).toBeInTheDocument()
      fireEvent.click(deleteItem, { clientX: 640, clientY: 200 })

      const confirmation = await screen.findByRole('dialog', { name: '删除项目？' })
      expect(confirmSpy).not.toHaveBeenCalled()
      expect(confirmation).toHaveStyle({ left: '648px', top: '208px' })
      fireEvent.click(screen.getByRole('button', { name: '删除' }))
      await waitFor(() => expect(deleteSpy).toHaveBeenCalledTimes(1))

      // 验证 store 中该会话被清理
      await waitFor(() => {
        expect(useAstrorderStore.getState().sessions[scopeKey('local', 'local-1')]).toBeUndefined()
      })
    } finally {
      deleteSpy.mockRestore()
      confirmSpy.mockRestore()
      view.unmount()
      useAstrorderStore.getState().resetRuntime()
    }
  })

  it('pins project to top when pinned and reveals delete menu for unmarked project', async () => {
    useAstrorderStore.getState().resetRuntime()
    const unmarkedSession: Session = {
      id: 'unmarked-1',
      agent_id: 'local',
      source_id: 'local',
      title: '未标记会话',
      status: 'idle',
      updated_at: '2026-09-09T10:00:00Z',
      workspace: null,
    }
    useAstrorderStore.getState().hydrateBootstrap({
      protocol_version: 1,
      cursor: 11,
      agents: Object.values(agents),
      projects,
      sessions: [...sessions, unmarkedSession],
    })

    const deleteSpy = vi.spyOn(api, 'deleteProject').mockResolvedValue({
      ok: true,
      deleted_sessions: [{ agent_id: 'local', id: 'unmarked-1' }],
    })
    const confirmSpy = vi.spyOn(window, 'confirm').mockReturnValue(false)

    function ConnectedRail() {
      const state = useAstrorderStore()
      return (
        <SessionRail
          sessions={Object.values(state.sessions)}
          agents={state.agents}
          projects={Object.values(state.projects)}
          onSelect={() => {}}
        />
      )
    }

    const view = render(
      <MantineProvider>
        <ConnectedRail />
      </MantineProvider>,
    )

    try {
      // 1. Verify project pinning moves the project to top
      const pinButtons = view.container.querySelectorAll('.session-project-actions button[aria-label="置顶项目"]')
      expect(pinButtons.length).toBeGreaterThan(1)
      const lastPinButton = pinButtons[pinButtons.length - 1]
      fireEvent.click(lastPinButton)

      await waitFor(() => expect(view.container.querySelector('.session-project-group button[aria-label="置顶项目"]')).toHaveClass('is-active'))
      const groups = view.container.querySelectorAll('.session-project-group')

      // 2. Verify unmarked project shows "删除项目" menu
      const unmarkedGroup = Array.from(groups).find(g => g.textContent?.includes('未标记项目'))
      expect(unmarkedGroup).toBeDefined()
      const unmarkedMenuBtn = unmarkedGroup!.querySelector('button[aria-label="项目操作"]')!
      fireEvent.click(unmarkedMenuBtn)

      const deleteItem = await screen.findByRole('menuitem', { name: '删除项目' })
      expect(deleteItem).toBeInTheDocument()
      fireEvent.click(deleteItem, { clientX: 360, clientY: 240 })

      expect(await screen.findByRole('dialog', { name: '清空未标记会话？' })).toBeInTheDocument()
      expect(confirmSpy).not.toHaveBeenCalled()
      fireEvent.click(screen.getByRole('button', { name: '删除' }))
      await waitFor(() => expect(deleteSpy).toHaveBeenCalled())
    } finally {
      deleteSpy.mockRestore()
      confirmSpy.mockRestore()
      view.unmount()
      useAstrorderStore.getState().resetRuntime()
    }
  })
})

describe('SessionRail local handoff', () => {
	 it('offers remote handoff only within the same SSH environment', async () => {
	   const remoteCodex: Agent = { ...agents.codex, id: 'remote-codex', connection_id: 'ssh-wsl' }
	   const otherHost: Agent = { ...agents.codex, id: 'other-host', connection_id: 'ssh-other' }
	   const view = render(<MantineProvider><SessionRail sessions={[{ ...sessions[1], status: 'idle' }]} agents={{ ...agents, 'remote-codex': remoteCodex, 'other-host': otherHost }} onSelect={vi.fn()} /></MantineProvider>)
	   const row = view.container.querySelector('.session-row-wrapper')!
	   fireEvent.click(row.querySelector('button[aria-label="更多操作"]')!)
	   fireEvent.click(await screen.findByRole('menuitem', { name: '交接' }))
	   expect(await screen.findByRole('dialog', { name: '交接会话' })).toBeInTheDocument()
	   fireEvent.click(screen.getByLabelText('目标 Agent'))
	   const dropdown = await waitFor(() => {
	     const el = document.querySelector('.astr-branded-select-dropdown') as HTMLElement | null
	     if (!el) throw new Error('dropdown not open')
	     return el
	   })
	   const options = within(dropdown).getAllByRole('menuitem')
	   expect(options.map(option => option.textContent?.trim())).toEqual([
	     'Hermes · WSL 开发 · ssh-wsl（当前 · 新开会话）',
	     'Codex · 本机 Codex · ssh-wsl',
	   ])
	   view.unmount()
	 })

  it('chooses the target agent, model, and effort before handoff', async () => {
    const target: Session = {
      ...sessions[0],
      id: 'codex-target',
      agent_id: 'codex',
      handoff_from_agent_id: 'local',
      handoff_from_session_id: 'local-1',
    }
    const probe: Session = { ...sessions[0], id: 'codex-existing', agent_id: 'codex', title: 'Codex 会话', project_id: 'codex-project', project_name: 'Codex 项目' }
    const models = vi.spyOn(api, 'getSessionModels').mockResolvedValue({
      items: [{ provider: 'openai', model: 'gpt-6', label: 'GPT-6' }],
    })
    let finishHandoff!: (session: Session) => void
    const handoff = vi.spyOn(api, 'handoffSession').mockReturnValue(new Promise((resolve) => { finishHandoff = resolve }))
    const onSelect = vi.fn()
    const view = render(
      <MantineProvider>
        <SessionRail sessions={[sessions[0], probe]} agents={agents} onSelect={onSelect} />
      </MantineProvider>,
    )

    const row = view.container.querySelector('.session-row-title[title="本机会话"]')!.closest('.session-row-wrapper')!
    fireEvent.click(row.querySelector('button[aria-label="更多操作"]')!)
    fireEvent.click(await screen.findByRole('menuitem', { name: '交接' }))

    expect(await screen.findByRole('dialog', { name: '交接会话' })).toBeInTheDocument()
    fireEvent.click(screen.getByLabelText('目标 Agent'))
    fireEvent.click(await screen.findByRole('menuitem', { name: /Codex · 本机 Codex/ }))
    await waitFor(() => expect(models).toHaveBeenCalledWith('codex-existing', 'codex'))
    await waitFor(() => expect(screen.getByLabelText('模型')).not.toBeDisabled())
    fireEvent.click(screen.getByLabelText('模型'))
    fireEvent.click(await screen.findByRole('menuitem', { name: /GPT-6/ }))
    fireEvent.click(screen.getByLabelText('思考程度'))
    fireEvent.click(await screen.findByRole('menuitem', { name: '高' }))
    fireEvent.click(screen.getByRole('button', { name: '交接' }))

    await waitFor(() => expect(handoff).toHaveBeenCalledWith('local-1', 'local', 'codex', expect.any(String), {
      provider: 'openai', model: 'gpt-6', effort: 'high', archive_source: true, migrate_schedules: false,
    }))
    expect(screen.queryByRole('dialog', { name: '交接会话' })).not.toBeInTheDocument()
    expect(Object.values(useBackgroundTasks.getState().tasks)[0]).toMatchObject({ status: 'running', title: '交接会话' })
    await act(async () => finishHandoff(target))
    const task = Object.values(useBackgroundTasks.getState().tasks)[0]
    expect(task).toMatchObject({ status: 'completed' })
    expect(onSelect).not.toHaveBeenCalled()
    task.action?.()
    expect(onSelect).toHaveBeenCalledWith(target)
    expect(useAstrorderStore.getState().sessions[scopeKey('codex', 'codex-target')]).toEqual(target)

    models.mockRestore()
    handoff.mockRestore()
    view.unmount()
    useBackgroundTasks.getState().dismiss(task.id)
    useAstrorderStore.getState().resetRuntime()
  })

  it('transfers Codex session to Antigravity without effort selection or existing target session', async () => {
    const codexSource: Session = {
      id: 'codex-1',
      agent_id: 'remote-codex',
      title: 'Codex 工作',
      workspace: '/repo',
      connection_id: 'ssh-wsl',
      status: 'idle',
      updated_at: '2026-09-07T10:00:00Z',
      source_id: 'source-remote-codex',
    }
    const target: Session = {
      ...codexSource,
      id: 'agy-target',
      agent_id: 'remote-agy',
      handoff_from_agent_id: 'remote-codex',
      handoff_from_session_id: 'codex-1',
    }
    const models = vi.spyOn(api, 'getSessionModels').mockResolvedValue({
      items: [{ provider: 'antigravity', model: 'gemini-4-carbon-medium', label: 'Gemini 4 Carbon (Medium)' }],
    })
    const handoff = vi.spyOn(api, 'handoffSession').mockResolvedValue(target)
    const testAgents: Record<string, Agent> = {
      'remote-codex': { ...agents.codex, id: 'remote-codex', connection_id: 'ssh-wsl' },
      'remote-agy': {
        id: 'remote-agy',
        kind: 'antigravity-ssh',
        name: 'WSL AGY',
        status: 'ready',
        capabilities: [],
        limitation: null,
        source_id: 'source-remote-agy',
        connection_id: 'ssh-wsl',
      },
    }
    const view = render(
      <MantineProvider>
        <SessionRail sessions={[codexSource]} agents={testAgents} onSelect={vi.fn()} />
      </MantineProvider>,
    )

    const row = view.container.querySelector('.session-row-title[title="Codex 工作"]')!.closest('.session-row-wrapper')!
    fireEvent.click(row.querySelector('button[aria-label="更多操作"]')!)
    fireEvent.click(await screen.findByRole('menuitem', { name: '交接' }))

    expect(await screen.findByRole('dialog', { name: '交接会话' })).toBeInTheDocument()
    fireEvent.click(screen.getByLabelText('目标 Agent'))
    fireEvent.click(await screen.findByRole('menuitem', { name: /WSL AGY/ }))
    await waitFor(() => expect(models).toHaveBeenCalledWith('__probe__', 'remote-agy'))
    expect(screen.queryByLabelText('思考程度')).not.toBeInTheDocument()
    await waitFor(() => expect(screen.getByLabelText('模型')).not.toBeDisabled())
    fireEvent.click(screen.getByLabelText('模型'))
    fireEvent.click(await screen.findByRole('menuitem', { name: /Gemini 4 Carbon \(Medium\)/ }))
    fireEvent.click(screen.getByRole('button', { name: '交接' }))

    await waitFor(() => expect(handoff).toHaveBeenCalledWith('codex-1', 'remote-codex', 'remote-agy', expect.any(String), {
      provider: 'antigravity', model: 'gemini-4-carbon-medium', effort: '', archive_source: true, migrate_schedules: false,
    }))

    models.mockRestore()
    handoff.mockRestore()
    view.unmount()
    const tasks = Object.values(useBackgroundTasks.getState().tasks)
    for (const task of tasks) {
      useBackgroundTasks.getState().dismiss(task.id)
    }
    useAstrorderStore.getState().resetRuntime()
  })

  it('hides unsupported native fork actions on Antigravity ACP sessions and opens unified handoff dialog instead', async () => {
    vi.spyOn(api, 'listSessionSchedules').mockResolvedValue({ items: [] })
    vi.spyOn(api, 'getSessionModels').mockResolvedValue({
      items: [{ provider: 'antigravity', model: 'gemini-4-neon-xhigh', label: 'Gemini 4 Neon (XHigh)' }],
    })
    const onSelect = vi.fn()
    const agyAgents = { ...agents, [sessions[0].agent_id]: { ...agents[sessions[0].agent_id], kind: 'antigravity' as const } }
    const view = render(<MantineProvider><SessionRail sessions={[sessions[0]]} agents={agyAgents} onSelect={onSelect} /></MantineProvider>)
    fireEvent.click(view.container.querySelector('.session-row-wrapper button[aria-label="更多操作"]')!)
    const handoffItem = await screen.findByRole('menuitem', { name: '交接' })
    const menu = handoffItem.closest('[role="menu"]') as HTMLElement
    expect(within(menu).getByRole('menuitem', { name: '重命名', hidden: true })).toBeInTheDocument()
    expect(within(menu).queryByRole('menuitem', { name: '创建聊天分支', hidden: true })).not.toBeInTheDocument()
    expect(within(menu).queryByRole('menuitem', { name: '在新工作树中创建聊天分支', hidden: true })).not.toBeInTheDocument()
    fireEvent.click(handoffItem)
    expect(await screen.findByRole('dialog', { name: '交接会话' })).toBeInTheDocument()
    view.unmount()
  })

  it('hides unsupported native fork actions on Grok sessions', async () => {
    const grokAgents = { ...agents, [sessions[0].agent_id]: { ...agents[sessions[0].agent_id], kind: 'grok' as const } }
    const view = render(<MantineProvider><SessionRail sessions={[sessions[0]]} agents={grokAgents} onSelect={vi.fn()} /></MantineProvider>)
    fireEvent.click(view.container.querySelector('.session-row-wrapper button[aria-label="更多操作"]')!)
    const renameItem = await screen.findByRole('menuitem', { name: '重命名' })
    const menu = renameItem.closest('[role="menu"]') as HTMLElement
    expect(within(menu).queryByRole('menuitem', { name: /分叉/, hidden: true })).not.toBeInTheDocument()
    expect(within(menu).queryByRole('menuitem', { name: '基于摘要新建交接会话', hidden: true })).not.toBeInTheDocument()
    view.unmount()
  })

  it('displays fork submenu in session menu', async () => {
    const onSelect = vi.fn()
    const view = render(
      <MantineProvider>
        <SessionRail sessions={[sessions[0]]} agents={agents} onSelect={onSelect} />
      </MantineProvider>,
    )

    const row = view.container.querySelector('.session-row-wrapper')!
    const moreBtn = row.querySelector('button[aria-label="更多操作"]')!
    fireEvent.click(moreBtn)

    const forkItem = await screen.findByRole('menuitem', { name: /分叉/ })
    expect(forkItem).toBeInTheDocument()
    view.unmount()
  })

  it('remembers collapsed state in localStorage and respects it across renders', () => {
    const storageKey = 'astrorder:collapsed-projects'
    const map = new Map<string, string>()
    vi.stubGlobal('localStorage', {
      getItem: (key: string) => map.get(key) || null,
      setItem: (key: string, val: string) => map.set(key, val),
      removeItem: (key: string) => map.delete(key),
    })
    const view = render(
      <MantineProvider>
        <SessionRail sessions={sessions} agents={agents} projects={projects} onSelect={vi.fn()} />
      </MantineProvider>,
    )
    const titleBtn = screen.getAllByRole('button', { name: /空项目.*0 个会话/ })[0]
    expect(titleBtn).toHaveAttribute('aria-expanded', 'true')
    fireEvent.click(titleBtn)
    expect(titleBtn).toHaveAttribute('aria-expanded', 'false')
    const stored = JSON.parse(map.get(storageKey) || '{}')
    expect(Object.values(stored).some(v => v === true)).toBe(true)
    view.unmount()

    const reopened = render(
      <MantineProvider>
        <SessionRail sessions={sessions} agents={agents} projects={projects} onSelect={vi.fn()} />
      </MantineProvider>,
    )
    const reopenedBtn = screen.getAllByRole('button', { name: /空项目.*0 个会话/ })[0]
    expect(reopenedBtn).toHaveAttribute('aria-expanded', 'false')
    reopened.unmount()
    vi.unstubAllGlobals()
  })

  it('uses the project running state instead of the completed unread indicator', () => {
    const view = render(
      <MantineProvider>
        <SessionRail sessions={[{ ...sessions[0], status: 'running', updated_at: new Date().toISOString() }]} agents={agents} projects={projects} onSelect={vi.fn()} />
      </MantineProvider>,
    )
    const row = view.container.querySelector('.session-row')!
    expect(row).toHaveClass('is-running')
    expect(row.querySelector('.status-running')).toBeInTheDocument()
    expect(row.querySelector('.status-unread')).toBeNull()
    expect(row.closest('.session-row-wrapper')).toHaveStyle({ '--session-running-color': 'var(--astr-text)' })
  })

  it('does not mark metadata-only updates unread', () => {
    const view = render(<MantineProvider><SessionRail sessions={[{ ...sessions[0], status: 'error', updated_at: new Date().toISOString() }]} agents={agents} projects={projects} onSelect={vi.fn()} /></MantineProvider>)
    expect(view.container.querySelector('.session-row')).not.toHaveClass('is-unread')
    view.unmount()
  })

  it('marks a session read from its context menu without selecting it', async () => {
    useAstrorderStore.getState().addNotification({
      key: 'menu-notice', cursor: 1, kind: 'task_completed', title: '会话已完成', message: '回复',
      agent_id: sessions[0].agent_id, session_id: sessions[0].id, created_at: new Date().toISOString(),
    })
    const onSelect = vi.fn()
    const view = render(<MantineProvider><SessionRail sessions={[sessions[0]]} agents={agents} projects={projects} onSelect={onSelect} /></MantineProvider>)
    const row = view.container.querySelector('.session-row')!
    fireEvent.contextMenu(row)
    fireEvent.click(await screen.findByRole('menuitem', { name: '标为已读' }))
    expect(row).not.toHaveClass('is-unread')
    expect(onSelect).not.toHaveBeenCalled()
    view.unmount()
  })

  it.each(['idle', 'error'] as const)('displays ordinary unread dot for %s session and clears it on selection', (status) => {
    const map = new Map<string, string>()
    vi.stubGlobal('localStorage', {
      getItem: (key: string) => map.get(key) || null,
      setItem: (key: string, val: string) => map.set(key, val),
      removeItem: (key: string) => map.delete(key),
    })

    const recentSession: Session = {
      ...sessions[0],
      id: 'recent-unread',
      status,
      updated_at: new Date().toISOString(),
    }

    const onSelect = vi.fn()
    useAstrorderStore.getState().addNotification({
      key: 'notice-unread', cursor: 1, kind: 'task_completed', title: '会话已完成', message: '真实回复',
      agent_id: recentSession.agent_id, session_id: recentSession.id, created_at: new Date().toISOString(),
    })
    const view = render(
      <MantineProvider>
        <SessionRail sessions={[recentSession]} agents={agents} projects={projects} onSelect={onSelect} />
      </MantineProvider>,
    )

    const row = view.container.querySelector('.session-row')!
    expect(row).toHaveClass('is-unread')
    expect(row.querySelector('.status-unread')).toBeInTheDocument()

    fireEvent.click(row)
    expect(onSelect).toHaveBeenCalledWith(expect.objectContaining({ id: 'recent-unread' }))
    const readStored = JSON.parse(map.get('astrorder:sessions-read-notice') || '{}')
    expect(readStored[scopeKey('local', 'recent-unread')]).toBe('notice-unread')

    view.unmount()
    vi.unstubAllGlobals()
  })

  it('copies the project workspace path from the project action menu', async () => {
    const writeText = vi.fn().mockResolvedValue(undefined)
    Object.defineProperty(navigator, 'clipboard', {
      value: { writeText },
      configurable: true,
    })

    const view = render(
      <MantineProvider>
        <SessionRail sessions={sessions} agents={agents} projects={projects} onSelect={vi.fn()} />
      </MantineProvider>,
    )

    const project = within(view.container).getByRole('button', { name: /空项目.*0 个会话/ })
    fireEvent.contextMenu(project)

    const copyPathItem = await screen.findByRole('menuitem', { name: '复制项目路径' })
    fireEvent.click(copyPathItem)
    await waitFor(() => expect(writeText).toHaveBeenCalledWith('/empty'))

    view.unmount()
  })

  it('renames a project display name via modal without changing its workspace path', async () => {
    const emptyProject = projects[projects.length - 1]
    const renameSpy = vi.spyOn(api, 'renameProject').mockResolvedValue({
      ok: true,
      project: {
        ...emptyProject,
        project_name: '星序重命名项目',
      },
    })

    const view = render(
      <MantineProvider>
        <SessionRail sessions={sessions} agents={agents} projects={projects} onSelect={vi.fn()} />
      </MantineProvider>,
    )

    const project = within(view.container).getByRole('button', { name: /空项目.*0 个会话/ })
    fireEvent.contextMenu(project)

    const renameItem = await screen.findByRole('menuitem', { name: '重命名项目' })
    fireEvent.click(renameItem)

    const input = await screen.findByLabelText('项目名称')
    expect(input).toHaveValue('空项目')
    expect(screen.getByText('仅修改星序中的显示名称，不会修改磁盘实际路径')).toBeInTheDocument()

    fireEvent.change(input, { target: { value: '星序重命名项目' } })
    fireEvent.click(screen.getByRole('button', { name: '保存' }))

    await waitFor(() =>
      expect(renameSpy).toHaveBeenCalledWith(
        expect.objectContaining({
          project_key: 'project:source-remote\u0000empty-project-id',
          project_id: 'empty-project-id',
          source_id: 'source-remote',
          connection_id: 'ssh-wsl',
          workspace: '/empty',
          name: '星序重命名项目',
        }),
      ),
    )
    expect(useAstrorderStore.getState().projects[emptyProject.id]?.project_name).toBe('星序重命名项目')
    expect(useAstrorderStore.getState().projects[emptyProject.id]?.workspace).toBe('/empty')

    renameSpy.mockRestore()
    view.unmount()
    useAstrorderStore.getState().resetRuntime()
  })

  it('archives idle sessions, hides archive action while running, and supports unarchiving from archived footer', async () => {
    const idleSession: Session = { ...sessions[0], id: 'idle-arch', title: '可归档会话', status: 'idle' }
    const runningSession: Session = { ...sessions[0], id: 'run-arch', title: '运行中会话', status: 'running' }
    const archivedSession: Session = {
      ...sessions[0],
      id: 'done-arch',
      title: '历史归档会话',
      status: 'idle',
      archived: true,
      archived_at: '2026-12-09T10:00:00Z',
    }
    const archiveSpy = vi.spyOn(api, 'archiveSession').mockResolvedValue({
      ok: true,
      session: { ...idleSession, archived: true, archived_at: '2026-12-09T11:00:00Z' },
      worker_closed: true,
    })
    const unarchiveSpy = vi.spyOn(api, 'unarchiveSession').mockResolvedValue({
      ok: true,
      session: { ...archivedSession, archived: false, archived_at: null },
    })

    const view = render(
      <MantineProvider>
        <SessionRail sessions={[idleSession, runningSession, archivedSession]} agents={agents} projects={projects} onSelect={vi.fn()} />
      </MantineProvider>,
    )

    // Archived session is hidden from active project group and shown under collapsible 已归档 (1)
    expect(view.container.querySelector('.session-project-sessions .session-row-title[title="历史归档会话"]')).toBeNull()
    const archivedToggle = screen.getByRole('button', { name: '已归档 (1)' })
    expect(archivedToggle).toHaveAttribute('aria-expanded', 'false')

    // Idle session menu has 归档
    const idleRow = view.container.querySelector('.session-row-title[title="可归档会话"]')!.closest('.session-row-wrapper')!
    fireEvent.click(idleRow.querySelector('button[aria-label="更多操作"]')!)
    fireEvent.click(await screen.findByRole('menuitem', { name: '归档' }))
    await waitFor(() => expect(archiveSpy).toHaveBeenCalledWith('idle-arch', idleSession.agent_id))
    expect(useAstrorderStore.getState().sessions[scopeKey(idleSession.agent_id, 'idle-arch')]?.archived).toBe(true)

    // Running session menu omits 归档
    const runningRow = view.container.querySelector('.session-row-title[title="运行中会话"]')!.closest('.session-row-wrapper')!
    fireEvent.click(runningRow.querySelector('button[aria-label="更多操作"]')!)
    expect(await screen.findByRole('menuitem', { name: '重命名' })).toBeInTheDocument()
    expect(screen.queryByRole('menuitem', { name: '归档' })).not.toBeInTheDocument()

    // Expand 已归档 (1) and unarchive 历史归档会话
    fireEvent.click(archivedToggle)
    const archivedRow = view.container.querySelector('.session-archived-list .session-row-title[title="历史归档会话"]')!.closest('.session-row-wrapper')!
    fireEvent.click(archivedRow.querySelector('button[aria-label="更多操作"]')!)
    fireEvent.click(await screen.findByRole('menuitem', { name: '取消归档' }))
    await waitFor(() => expect(unarchiveSpy).toHaveBeenCalledWith('done-arch', archivedSession.agent_id))
    expect(useAstrorderStore.getState().sessions[scopeKey(archivedSession.agent_id, 'done-arch')]?.archived).toBe(false)

    archiveSpy.mockRestore()
    unarchiveSpy.mockRestore()
    view.unmount()
    useAstrorderStore.getState().resetRuntime()
  })

  it('batch-archives idle sessions in batch mode, skips busy ones, handles partial failure, and hides archive button in archived filter', async () => {
    const idleA: Session = { ...sessions[0], id: 'batch-idle-a', title: '批量空闲A', status: 'idle' }
    const idleB: Session = { ...sessions[0], id: 'batch-idle-b', title: '批量空闲B', status: 'idle' }
    const runningC: Session = { ...sessions[0], id: 'batch-run-c', title: '批量运行C', status: 'running' }
    const archivedD: Session = { ...sessions[0], id: 'batch-done-d', title: '已归档D', status: 'idle', archived: true, archived_at: '2026-12-09T10:00:00Z' }

    const archiveSpy = vi.spyOn(api, 'archiveSession').mockImplementation(async (id, agentId) => {
      if (id === 'batch-idle-b') throw new Error('请先等待会话结束或停止后再归档')
      return {
        ok: true,
        session: { ...idleA, id, agent_id: agentId, archived: true, archived_at: '2026-12-10T00:00:00Z' },
        worker_closed: true,
      }
    })

    const view = render(
      <MantineProvider>
        <SessionRail sessions={[idleA, idleB, runningC, archivedD]} agents={agents} projects={projects} onSelect={vi.fn()} />
      </MantineProvider>,
    )

    // Enter batch mode via top more menu
    fireEvent.click(screen.getByRole('button', { name: '会话列表操作' }))
    fireEvent.click(await screen.findByRole('menuitem', { name: '批量管理会话' }))

    // Select all 3 active sessions -> 2 archivable, 1 running skipped
    fireEvent.click(screen.getByRole('checkbox', { name: '全选 (0/3)' }))
    expect(screen.getByRole('button', { name: '删除 (3)' })).toBeEnabled()
    const batchArchiveBtn = screen.getByRole('button', { name: '归档 (2)' })
    expect(batchArchiveBtn).toBeEnabled()

    // Confirm batch archive -> idleA succeeds, idleB fails, runningC never sent
    fireEvent.click(batchArchiveBtn)
    const dialog = await screen.findByRole('dialog', { name: '批量归档会话？' })
    expect(within(dialog).getByText(/跳过 1 个运行中或等待审批的会话/)).toBeInTheDocument()
    fireEvent.click(within(dialog).getByRole('button', { name: '归档' }))

    await waitFor(() => expect(archiveSpy).toHaveBeenCalledTimes(2))
    expect(archiveSpy).toHaveBeenCalledWith('batch-idle-a', idleA.agent_id)
    expect(archiveSpy).toHaveBeenCalledWith('batch-idle-b', idleB.agent_id)
    expect(archiveSpy).not.toHaveBeenCalledWith('batch-run-c', runningC.agent_id)
    expect(useAstrorderStore.getState().sessions[scopeKey(idleA.agent_id, 'batch-idle-a')]?.archived).toBe(true)
    expect(useAstrorderStore.getState().sessions[scopeKey(idleB.agent_id, 'batch-idle-b')]?.archived).not.toBe(true)

    // Partial failure stays in batch mode with only remaining unarchived selections checked
    expect(screen.getByRole('button', { name: '归档 (1)' })).toBeInTheDocument()

    // Retry succeeding on idleB exits batch mode cleanly
    archiveSpy.mockResolvedValueOnce({
      ok: true,
      session: { ...idleB, archived: true, archived_at: '2026-12-10T00:01:00Z' },
      worker_closed: true,
    })
    fireEvent.click(screen.getByRole('button', { name: '归档 (1)' }))
    const retryDialog = await screen.findByRole('dialog', { name: '批量归档会话？' })
    fireEvent.click(within(retryDialog).getByRole('button', { name: '归档' }))
    await waitFor(() => expect(screen.queryByRole('dialog')).not.toBeInTheDocument())
    expect(screen.queryByRole('button', { name: /^归档 \(/ })).not.toBeInTheDocument()
    expect(useAstrorderStore.getState().sessions[scopeKey(idleB.agent_id, 'batch-idle-b')]?.archived).toBe(true)

    // In archived filter + batch mode, archive button is hidden while delete remains
    const moreBtn = screen.getByRole('button', { name: '会话列表操作' })
    fireEvent.click(moreBtn)
    await waitFor(() => expect(moreBtn).toHaveAttribute('aria-expanded', 'true'))
    fireEvent.click(await screen.findByRole('menuitem', { name: /查看已归档/, hidden: true }))
    fireEvent.click(moreBtn)
    await waitFor(() => expect(moreBtn).toHaveAttribute('aria-expanded', 'true'))
    fireEvent.click(await screen.findByRole('menuitem', { name: '批量管理会话', hidden: true }))
    expect(screen.queryByRole('button', { name: /^归档 \(/ })).not.toBeInTheDocument()
    expect(screen.getByRole('button', { name: '删除 (0)' })).toBeInTheDocument()

    archiveSpy.mockRestore()
    view.unmount()
    useAstrorderStore.getState().resetRuntime()
  })
})
