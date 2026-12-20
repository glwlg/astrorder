import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { cleanup, fireEvent, render, screen, within } from '@testing-library/react'
import { afterEach, describe, expect, it, vi } from 'vitest'
import { BOTS_QUERY_KEY } from '../bots/useBots'
import { clearStoredAppProfileForTest, setAppProfile } from '../office/appProfile'
import { setProjectOfficeMode } from '../office/officeWorkspaceMode'
import { usePluginSettingsStore } from '../plugins/pluginSettingsStore'
import { MobileSessionDrawer } from './MobileSessionDrawer'
import type { ProjectGroup } from '../../components/sessionRailModel'
import { scopeKey } from '../../domain/semantics'
import type { Session } from '../../domain/types'

function session(partial: Partial<Session> & Pick<Session, 'id' | 'title'>): Session {
  return {
    agent_id: 'local',
    workspace: '/workspace/mobile',
    status: 'idle',
    updated_at: '2026-09-09T10:00:00Z',
    ...partial,
  }
}

const groups: ProjectGroup[] = [
  {
    key: 'project:local\0proj-1',
    label: '移动项目A',
    sessions: [
      session({ id: 'sess-m-1', title: '会话 1' }),
      session({ id: 'sess-m-2', title: '会话 2' }),
    ],
    sessionCount: 2,
    latestUpdatedAt: '2026-09-09T10:00:00Z',
  },
  {
    key: 'project:local\0proj-2',
    label: '移动项目B',
    sessions: [session({ id: 'sess-b-1', title: '另一项目会话' })],
    sessionCount: 1,
    latestUpdatedAt: '2026-09-09T09:00:00Z',
  },
  {
    key: 'unmarked:local',
    label: '未标记项目',
    sessions: [session({ id: 'sess-u-1', title: 'Astrorder 远程会话', workspace: '/workspace/ops' })],
    sessionCount: 1,
    latestUpdatedAt: '',
  },
]

function mount(overrides: Partial<Parameters<typeof MobileSessionDrawer>[0]> = {}) {
  return render(
    <MobileSessionDrawer
      groups={groups}
      pins={{}}
      pinnedProjects={[]}
      onPinProject={vi.fn()}
      selectedKey={scopeKey('local', 'sess-m-1')}
      appearance={{}}
      onSelect={vi.fn()}
      onPin={vi.fn()}
      onDeleteProject={vi.fn()}
      onDeleteSession={vi.fn()}
      onCreate={vi.fn()}
      {...overrides}
    />,
  )
}

describe('MobileSessionDrawer', () => {
  afterEach(() => {
    cleanup()
    clearStoredAppProfileForTest()
    usePluginSettingsStore.getState().reset()
    vi.restoreAllMocks()
  })

  it('expands only the project that contains the selected session', () => {
    mount()
    expect(screen.getByRole('button', { name: '会话 1' })).toBeInTheDocument()
    expect(screen.queryByRole('button', { name: '另一项目会话' })).not.toBeInTheDocument()
    expect(screen.queryByRole('button', { name: 'ops' })).not.toBeInTheDocument()
  })

  it('keeps pin and delete off the session row and exposes them from a long-press menu', () => {
    const onPin = vi.fn()
    const onDeleteSession = vi.fn()
    mount({ onPin, onDeleteSession })

    expect(screen.queryByRole('button', { name: '置顶 会话 1' })).not.toBeInTheDocument()
    expect(screen.queryByRole('button', { name: '删除会话 会话 1' })).not.toBeInTheDocument()

    fireEvent.contextMenu(screen.getByRole('button', { name: '会话 1' }), { clientX: 140, clientY: 220 })
    const menu = screen.getByRole('menu', { name: '会话操作' })
    fireEvent.click(within(menu).getByRole('menuitem', { name: '置顶' }))
    expect(onPin).toHaveBeenCalledWith(groups[0].sessions[0])

    fireEvent.contextMenu(screen.getByRole('button', { name: '会话 1' }), { clientX: 140, clientY: 220 })
    fireEvent.click(within(screen.getByRole('menu', { name: '会话操作' })).getByRole('menuitem', { name: '删除' }))
    expect(onDeleteSession).toHaveBeenCalledWith(groups[0].sessions[0], expect.objectContaining({ clientX: 140, clientY: 220 }))
  })

  it('marks session rows as hold targets so the browser callout is CSS-disabled', () => {
    mount()
    const row = screen.getByRole('button', { name: '会话 1' }).closest('.m-session-row')
    expect(row).toHaveClass('m-hold')
  })

  it('uses the same star border as the desktop for a running session', () => {
    const runningGroups = [{ ...groups[0], sessions: [{ ...groups[0].sessions[0], status: 'running' as const }] }]
    mount({ groups: runningGroups })
    const row = screen.getByRole('button', { name: '会话 1' }).closest('.m-session-row')
    expect(row).toHaveClass('is-running')
    expect(row?.querySelector('.session-star-border')).toHaveAttribute('aria-hidden', 'true')
    expect(row?.querySelectorAll('.session-star-glint')).toHaveLength(2)
    expect(row?.querySelector('svg[data-status="running"]')).toBeNull()
  })

  it('keeps idle and connection-error rows quiet while preserving approval indicators', () => {
    const statusGroups = [{ ...groups[0], sessions: [
      session({ id: 'idle', title: 'Idle fixture' }),
      session({ id: 'approval', title: 'Approval fixture', status: 'waiting_approval' }),
      session({ id: 'error', title: 'Error fixture', status: 'error' }),
    ] }]
    mount({ groups: statusGroups, selectedKey: scopeKey('local', 'idle') })
    for (const title of ['Idle fixture', 'Approval fixture', 'Error fixture']) {
      expect(screen.getByRole('button', { name: title }).closest('.m-session-row')?.querySelector('.session-star-border')).toBeNull()
    }
    expect(screen.getByRole('button', { name: 'Approval fixture' }).closest('.m-session-row')?.querySelector('svg[data-status="waiting_approval"] rect')).not.toBeNull()
    expect(screen.getByRole('button', { name: 'Error fixture' }).closest('.m-session-row')?.querySelector('.status-unread')).toBeNull()
    expect(screen.getByRole('button', { name: 'Error fixture' }).closest('.m-session-row')?.querySelector('svg[data-status="error"]')).toBeNull()
  })

  it('removes the star border when a session finishes without remounting the drawer', () => {
    const running = { ...groups[0], sessions: [{ ...groups[0].sessions[0], status: 'running' as const }] }
    const view = mount({ groups: [running] })
    const row = screen.getByRole('button', { name: '会话 1' }).closest('.m-session-row')
    expect(row?.querySelector('.session-star-border')).not.toBeNull()
    view.rerender(<MobileSessionDrawer groups={[{ ...running, sessions: [{ ...running.sessions[0], status: 'idle' }] }]} pins={{}} pinnedProjects={[]} selectedKey={scopeKey('local', 'sess-m-1')} appearance={{}} onSelect={vi.fn()} onPin={vi.fn()} onPinProject={vi.fn()} />)
    expect(row).not.toHaveClass('is-running')
    expect(row?.querySelector('.session-star-border')).toBeNull()
  })

  it('opens session actions from the visible menu without selecting or swallowing the next tap', () => {
    const onSelect = vi.fn()
    const onPin = vi.fn()
    mount({ onSelect, onPin })
    fireEvent.click(screen.getByRole('button', { name: '会话操作 会话 1' }))
    expect(onSelect).not.toHaveBeenCalled()
    fireEvent.click(screen.getByRole('menuitem', { name: '置顶' }))
    expect(onPin).toHaveBeenCalledWith(groups[0].sessions[0])
    fireEvent.click(screen.getByRole('button', { name: '会话 1' }))
    expect(onSelect).toHaveBeenCalledWith(groups[0].sessions[0])
  })

  it.each([false, true])('offers project pin toggling when pinned=%s', pinned => {
    const onPinProject = vi.fn()
    mount({ onPinProject, pinnedProjects: pinned ? [groups[0].key] : [] })
    fireEvent.click(screen.getByRole('button', { name: '项目操作 移动项目A' }))
    fireEvent.click(screen.getByRole('menuitem', { name: pinned ? '取消置顶项目' : '置顶项目' }))
    expect(onPinProject).toHaveBeenCalledWith(groups[0])
    expect(screen.queryByRole('menu')).not.toBeInTheDocument()
  })

  it('hides project create/delete as always-visible actions and offers them from the project menu', () => {
    const onCreate = vi.fn()
    const onDeleteProject = vi.fn()
    mount({ onCreate, onDeleteProject })

    expect(screen.queryByRole('button', { name: '新建会话' })).not.toBeInTheDocument()
    expect(screen.queryByRole('button', { name: '删除项目 移动项目A' })).not.toBeInTheDocument()

    fireEvent.click(screen.getByRole('button', { name: '项目操作 移动项目A' }))
    fireEvent.click(screen.getByRole('menuitem', { name: '新建会话' }))
    expect(onCreate).toHaveBeenCalledWith(groups[0])

    fireEvent.click(screen.getByRole('button', { name: '项目操作 移动项目A' }))
    fireEvent.click(screen.getByRole('menuitem', { name: '删除项目' }), { clientX: 120, clientY: 240 })
    expect(onDeleteProject).toHaveBeenCalledWith(groups[0], expect.objectContaining({ clientX: 120, clientY: 240 }))
  })

  it('does not offer delete project for unmarked groups', () => {
    mount()
    fireEvent.click(screen.getByRole('button', { name: '未标记项目' }))
    fireEvent.click(screen.getByRole('button', { name: '项目操作 未标记项目' }))
    expect(screen.queryByRole('menuitem', { name: '删除项目' })).not.toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'ops' })).toBeInTheDocument()
  })

  it('offers handoff action in session menu when target agents are available', () => {
    const onHandoffSession = vi.fn()
    const agents = {
      local: { id: 'local', kind: 'hermes' as const, name: 'Hermes', status: 'ready' as const, capabilities: ['chat'], limitation: null },
      codex: { id: 'codex', kind: 'codex' as const, name: 'Codex', status: 'ready' as const, capabilities: ['chat'], limitation: null },
    }
    mount({ agents, onHandoffSession })

    fireEvent.click(screen.getByRole('button', { name: '会话操作 会话 1' }))
    const handoffItem = screen.getByRole('menuitem', { name: '交接' })
    expect(handoffItem).toBeInTheDocument()
    fireEvent.click(handoffItem)
    expect(onHandoffSession).toHaveBeenCalledWith(groups[0].sessions[0])
  })

  it('offers rename and copy id in session menu', () => {
    const onRenameSession = vi.fn()
    const onCopySessionId = vi.fn()
    mount({ onRenameSession, onCopySessionId })

    fireEvent.click(screen.getByRole('button', { name: '会话操作 会话 1' }))
    const renameItem = screen.getByRole('menuitem', { name: '重命名' })
    const copyItem = screen.getByRole('menuitem', { name: '复制 ID' })
    expect(renameItem).toBeInTheDocument()
    expect(copyItem).toBeInTheDocument()

    fireEvent.click(renameItem)
    expect(onRenameSession).toHaveBeenCalledWith(groups[0].sessions[0])

    fireEvent.click(screen.getByRole('button', { name: '会话操作 会话 1' }))
    fireEvent.click(screen.getByRole('menuitem', { name: '复制 ID' }))
    expect(onCopySessionId).toHaveBeenCalledWith(groups[0].sessions[0])
  })

  it('offers project database association in project menu when enabled and hides it for unmarked groups', () => {
    const onManageProjectDatabase = vi.fn()
    mount({ onManageProjectDatabase })

    fireEvent.click(screen.getByRole('button', { name: '项目操作 移动项目A' }))
    const dbItem = screen.getByRole('menuitem', { name: '关联数据库' })
    expect(dbItem).toBeInTheDocument()
    fireEvent.click(dbItem)
    expect(onManageProjectDatabase).toHaveBeenCalledWith(groups[0])
    expect(screen.queryByRole('menu')).not.toBeInTheDocument()

    // Unmarked project group does not expose 关联数据库
    fireEvent.click(screen.getByRole('button', { name: '未标记项目' }))
    fireEvent.click(screen.getByRole('button', { name: '项目操作 未标记项目' }))
    expect(screen.queryByRole('menuitem', { name: '关联数据库' })).not.toBeInTheDocument()
  })

  it('omits project database association when callback is not provided (e.g. office mode)', () => {
    mount({ onManageProjectDatabase: undefined })
    fireEvent.click(screen.getByRole('button', { name: '项目操作 移动项目A' }))
    expect(screen.queryByRole('menuitem', { name: '关联数据库' })).not.toBeInTheDocument()
  })

  it('offers copy project path in project menu when project has a workspace', () => {
    const onCopyProjectPath = vi.fn()
    const groupsWithWorkspace: ProjectGroup[] = [
      { ...groups[0], workspace: '/home/luwei/workspace/vote' },
      { ...groups[1], workspace: '' },
    ]
    mount({ groups: groupsWithWorkspace, onCopyProjectPath })

    fireEvent.click(screen.getByRole('button', { name: '项目操作 移动项目A' }))
    const copyItem = screen.getByRole('menuitem', { name: '复制项目路径' })
    expect(copyItem).toBeInTheDocument()
    fireEvent.click(copyItem)
    expect(onCopyProjectPath).toHaveBeenCalledWith(groupsWithWorkspace[0])
    expect(screen.queryByRole('menu')).not.toBeInTheDocument()

    // Group without workspace does not render 复制项目路径
    fireEvent.click(screen.getByRole('button', { name: '项目操作 移动项目B' }))
    expect(screen.queryByRole('menuitem', { name: '复制项目路径' })).not.toBeInTheDocument()
  })

  it('offers rename project in mobile project menu for non-unmarked groups', () => {
    const onRenameProject = vi.fn()
    const groupsWithUnmarked: ProjectGroup[] = [
      groups[0],
      { ...groups[1], key: 'unmarked:local', label: '未标记项目' },
    ]
    mount({ groups: groupsWithUnmarked, onRenameProject })

    fireEvent.click(screen.getByRole('button', { name: '项目操作 移动项目A' }))
    const renameItem = screen.getByRole('menuitem', { name: '重命名项目' })
    expect(renameItem).toBeInTheDocument()
    fireEvent.click(renameItem)
    expect(onRenameProject).toHaveBeenCalledWith(groupsWithUnmarked[0])

    fireEvent.click(screen.getByRole('button', { name: '项目操作 未标记项目' }))
    expect(screen.queryByRole('menuitem', { name: '重命名项目' })).not.toBeInTheDocument()
  })

  it('renders Bot and 办公 badges on matching mobile projects and exposes menu actions', () => {
    const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } })
    qc.setQueryData(BOTS_QUERY_KEY, {
      items: [
        {
          id: 'bot-ops',
          slug: 'ops-bot',
          name: '运维助手',
          workspace: '/home/luwei/bots/ops',
          connection_id: '',
        },
      ],
    })
    const taggedGroups: ProjectGroup[] = [
      {
        ...groups[0],
        key: 'project:local\0proj-bot',
        label: '运维Bot',
        workspace: '/home/luwei/bots/ops',
      },
      {
        ...groups[1],
        key: 'project:local\0proj-office',
        label: '周报空间',
        workspace: '/home/luwei/office/weekly',
      },
    ]
    setProjectOfficeMode({ projectKey: taggedGroups[1].key, workspace: taggedGroups[1].workspace }, true)

    const onOpenBot = vi.fn()
    const onToggleProjectOfficeMode = vi.fn()
    const view = render(
      <QueryClientProvider client={qc}>
        <MobileSessionDrawer
          groups={taggedGroups}
          pins={{}}
          pinnedProjects={[]}
          onPinProject={vi.fn()}
          selectedKey={scopeKey('local', 'sess-m-1')}
          appearance={{}}
          onSelect={vi.fn()}
          onPin={vi.fn()}
          onOpenBot={onOpenBot}
          onToggleProjectOfficeMode={onToggleProjectOfficeMode}
        />
      </QueryClientProvider>,
    )

    const botToggle = screen.getByRole('button', { name: '运维Bot' })
    expect(within(botToggle).getByText('Bot')).toHaveClass('m-project-tag--bot')
    expect(within(botToggle).queryByText('办公')).not.toBeInTheDocument()

    const officeToggle = screen.getByRole('button', { name: '周报空间' })
    expect(within(officeToggle).getByText('办公')).toHaveClass('m-project-tag--office')
    expect(within(officeToggle).queryByText('Bot')).not.toBeInTheDocument()

    // Menu offers 打开 Bot 工作台 for bot project
    fireEvent.click(screen.getByRole('button', { name: '项目操作 运维Bot' }))
    fireEvent.click(screen.getByRole('menuitem', { name: '打开 Bot 工作台' }))
    expect(onOpenBot).toHaveBeenCalledWith('bot-ops')

    // Menu offers 切换回开发项目 for office project
    fireEvent.click(screen.getByRole('button', { name: '项目操作 周报空间' }))
    fireEvent.click(screen.getByRole('menuitem', { name: '切换回开发项目' }))
    expect(onToggleProjectOfficeMode).toHaveBeenCalledWith(taggedGroups[1], false)

    // In global office profile, per-project 办公 badge is hidden while Bot badge stays visible
    setAppProfile('office', { syncPluginStore: false })
    view.rerender(
      <QueryClientProvider client={qc}>
        <MobileSessionDrawer
          groups={taggedGroups}
          pins={{}}
          pinnedProjects={[]}
          onPinProject={vi.fn()}
          selectedKey={scopeKey('local', 'sess-m-1')}
          appearance={{}}
          onSelect={vi.fn()}
          onPin={vi.fn()}
          onOpenBot={onOpenBot}
          onToggleProjectOfficeMode={onToggleProjectOfficeMode}
        />
      </QueryClientProvider>,
    )
    expect(within(screen.getByRole('button', { name: '运维Bot' })).getByText('Bot')).toBeInTheDocument()
    expect(within(screen.getByRole('button', { name: '周报空间' })).queryByText('办公')).not.toBeInTheDocument()
    qc.clear()
  })
})
