import { MantineProvider } from '@mantine/core'
import { notifications } from '@mantine/notifications'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { act, cleanup, render, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { MemoryRouter, useLocation } from 'react-router-dom'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { api } from '../api/client'
import { clearIslandNotifications, hasIslandNotificationHost, pushIslandNotification } from '../domain/islandNotifications'
import { resetSessionUnreadSyncForTest } from '../hooks/useSessionUnread'
import { useAstrorderStore } from '../state/store'
import { usePluginSettingsStore } from '../features/plugins/pluginSettingsStore'
import { AttentionIsland } from './AttentionIsland'
import { DynamicIslandToastHost } from './DynamicIslandToastHost'

function LocationEcho() {
  const location = useLocation()
  return <output data-testid="island-loc">{`${location.pathname}${location.search}`}</output>
}

function renderIsland(initialEntry = '/chat/active-session?agent_id=codex', activeSessionKey = 'codex::active-session') {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } })
  return render(
    <MantineProvider>
      <QueryClientProvider client={client}>
        <MemoryRouter initialEntries={[initialEntry]}>
          <AttentionIsland activeSessionKey={activeSessionKey} />
          <LocationEcho />
        </MemoryRouter>
      </QueryClientProvider>
    </MantineProvider>,
  )
}

describe('AttentionIsland', () => {
  beforeEach(() => {
    localStorage.clear()
    resetSessionUnreadSyncForTest()
    vi.spyOn(api, 'markSessionsRead').mockResolvedValue({ markers: {}, updated: {} })
  })

  afterEach(() => {
    cleanup()
    clearIslandNotifications()
    notifications.clean()
    localStorage.clear()
    resetSessionUnreadSyncForTest()
    vi.restoreAllMocks()
    useAstrorderStore.getState().resetRuntime()
    usePluginSettingsStore.getState().reset()
  })

  it('renders nothing when there are no pending approvals or background activity', () => {
    useAstrorderStore.getState().hydrateBootstrap({
      protocol_version: 1,
      cursor: 0,
      agents: [{ id: 'codex', name: 'Codex', kind: 'codex', status: 'ready', capabilities: ['chat', 'approvals'], limitation: null }],
      sessions: [{ id: 'active-session', agent_id: 'codex', title: '当前会话', workspace: '/repo', status: 'idle', updated_at: '2026-11-21T08:00:00Z' }],
    })
    const { container } = renderIsland()
    expect(container.querySelector('.attention-island')).toBeNull()
  })

  it('surfaces a pending approval from another session and allows in-place approval', async () => {
    const createCommand = vi.spyOn(api, 'createCommand').mockImplementation(async (payload) => ({
      ...payload,
      state: 'accepted',
      attachments: [],
      created_at: '2026-11-21T08:05:00Z',
      error: null,
    }))
    useAstrorderStore.getState().hydrateBootstrap({
      protocol_version: 1,
      cursor: 1,
      agents: [{ id: 'codex', name: 'Codex', kind: 'codex', status: 'ready', capabilities: ['chat', 'approvals'], limitation: null }],
      sessions: [
        { id: 'active-session', agent_id: 'codex', title: '当前会话', workspace: '/repo', status: 'idle', updated_at: '2026-11-21T08:00:00Z' },
        { id: 'other-session', agent_id: 'codex', title: 'OpsCore 发布', workspace: '/opscore', status: 'waiting_approval', updated_at: '2026-11-21T08:05:00Z' },
      ],
      approvals: [
        {
          id: 'appr-1',
          agent_id: 'codex',
          session_id: 'other-session',
          title: '执行 rm -rf dist',
          detail: 'rm -rf dist',
          state: 'pending',
          target_id: 'call-1',
          data: {},
        },
      ],
    })

    renderIsland()
    expect(screen.getByText('OpsCore 发布')).toBeInTheDocument()
    expect(screen.getByText('执行 rm -rf dist')).toBeInTheDocument()

    await userEvent.click(screen.getByRole('button', { name: '批准' }))
    await waitFor(() =>
      expect(createCommand).toHaveBeenCalledWith(
        expect.objectContaining({
          agent_id: 'codex',
          session_id: 'other-session',
          action: 'approve',
          target_id: 'call-1',
        }),
      ),
    )
    // Stays on current session without forcing route switch or hijacking the island with a success toast
    expect(screen.getByTestId('island-loc')).toHaveTextContent('/chat/active-session?agent_id=codex')
    expect(screen.queryByText('已原地批准该请求')).not.toBeInTheDocument()
  })

  it('shows running background sessions pulse pill, opens tray, and lets users jump or dismiss', async () => {
    usePluginSettingsStore.setState({ enabledPlugins: { 'workspace-monitor': true } })
    useAstrorderStore.getState().hydrateBootstrap({
      protocol_version: 1,
      cursor: 2,
      agents: [{ id: 'codex', name: 'Codex', kind: 'codex', status: 'ready', capabilities: ['chat'], limitation: null }],
      sessions: [
        { id: 'active-session', agent_id: 'codex', title: '当前会话', workspace: '/repo', status: 'idle', updated_at: '2026-11-21T08:00:00Z' },
        { id: 'bg-1', agent_id: 'codex', title: '后台编译任务', workspace: '/repo', project_name: 'astrorder', status: 'running', updated_at: '2026-11-21T08:05:00Z' },
      ],
    })

    renderIsland()
    expect(screen.getByText('后台编译任务')).toBeInTheDocument()

    await userEvent.click(screen.getByRole('button', { name: /展开运行中会话/ }))
    expect(screen.getByRole('dialog', { name: '跨会话实时动态' })).toBeInTheDocument()
    expect(screen.getByRole('button', { name: '进入矩阵' })).toBeInTheDocument()

    await userEvent.click(screen.getByRole('button', { name: '暂时收起状态提示' }))
    expect(screen.queryByText('后台编译任务')).not.toBeInTheDocument()
  })

  it('displays session count wording when multiple background sessions are running', () => {
    useAstrorderStore.getState().hydrateBootstrap({
      protocol_version: 1,
      cursor: 4,
      agents: [{ id: 'codex', name: 'Codex', kind: 'codex', status: 'ready', capabilities: ['chat'], limitation: null }],
      sessions: [
        { id: 'active-session', agent_id: 'codex', title: '当前会话', workspace: '/repo', status: 'idle', updated_at: '2026-11-21T08:00:00Z' },
        { id: 'bg-1', agent_id: 'codex', title: '任务一', workspace: '/repo', status: 'running', updated_at: '2026-11-21T08:05:00Z' },
        { id: 'bg-2', agent_id: 'codex', title: '任务二', workspace: '/repo', status: 'running', updated_at: '2026-11-21T08:06:00Z' },
      ],
    })

    renderIsland()
    expect(screen.getByText('2 个会话运行中')).toBeInTheDocument()
  })

  it('suppresses running pulse on /monitor while still showing pending approvals', () => {
    useAstrorderStore.getState().hydrateBootstrap({
      protocol_version: 1,
      cursor: 3,
      agents: [{ id: 'codex', name: 'Codex', kind: 'codex', status: 'ready', capabilities: ['chat'], limitation: null }],
      sessions: [{ id: 'bg-1', agent_id: 'codex', title: '后台任务', workspace: '/repo', status: 'running', updated_at: '2026-11-21T08:05:00Z' }],
    })
    const { container } = renderIsland('/monitor', undefined)
    expect(container.querySelector('.attention-island')).toBeNull()
  })

  it('pops session notifications inside the Dynamic Island, morphs back to running pill on dismiss, and jumps on click', async () => {
    useAstrorderStore.getState().hydrateBootstrap({
      protocol_version: 1,
      cursor: 5,
      agents: [{ id: 'agy', name: 'Antigravity', kind: 'antigravity', status: 'ready', capabilities: ['chat'], limitation: null }],
      sessions: [
        { id: 'active-session', agent_id: 'agy', title: '当前会话', workspace: '/repo', status: 'idle', updated_at: '2026-11-24T08:00:00Z' },
        { id: 'alert-center', agent_id: 'agy', title: '告警中心', workspace: '/opscore', status: 'idle', updated_at: '2026-11-24T08:05:00Z' },
        { id: 'bg-1', agent_id: 'agy', title: '后台编译任务', workspace: '/repo', status: 'running', updated_at: '2026-11-24T08:06:00Z' },
      ],
    })

    renderIsland('/chat/active-session?agent_id=agy', 'agy::active-session')
    expect(hasIslandNotificationHost()).toBe(true)
    expect(screen.getByText('后台编译任务')).toBeInTheDocument()

    act(() => {
      pushIslandNotification({
        key: 'notice-alert-1',
        kind: 'task_completed',
        title: '会话已完成',
        message: '告警中心 · 会话已完成',
        agent_id: 'agy',
        session_id: 'alert-center',
        created_at: '2026-11-24T08:07:00Z',
      })
    })

    // Deduplicated copy: bold session title + status detail without repeating "会话已完成"
    expect(screen.getByText('告警中心')).toBeInTheDocument()
    expect(screen.getByText('会话已完成')).toBeInTheDocument()

    // Dismissing morphs smoothly back to the background running session pill
    await userEvent.click(screen.getByRole('button', { name: '关闭通知' }))
    expect(screen.queryByText('告警中心')).not.toBeInTheDocument()
    expect(screen.getByText('后台编译任务')).toBeInTheDocument()

    // Pushing again and clicking navigates directly to the notified session and clears the notice
    act(() => {
      pushIslandNotification({
        key: 'notice-alert-2',
        kind: 'task_completed',
        title: '会话已完成',
        message: '告警中心 · 会话已完成',
        agent_id: 'agy',
        session_id: 'alert-center',
        created_at: '2026-11-24T08:08:00Z',
      })
    })

    await userEvent.click(screen.getByRole('button', { name: '前往' }))
    expect(screen.getByTestId('island-loc')).toHaveTextContent('/chat/alert-center?agent_id=agy')
    expect(screen.queryByText('告警中心')).not.toBeInTheDocument()
  })

  it('pops Dynamic Island notification even when no background sessions are running and shows queue count', () => {
    useAstrorderStore.getState().hydrateBootstrap({
      protocol_version: 1,
      cursor: 6,
      agents: [{ id: 'agy', name: 'Antigravity', kind: 'antigravity', status: 'ready', capabilities: ['chat'], limitation: null }],
      sessions: [
        { id: 'active-session', agent_id: 'agy', title: '当前会话', workspace: '/repo', status: 'idle', updated_at: '2026-11-24T08:00:00Z' },
      ],
    })

    const { container } = renderIsland('/chat/active-session?agent_id=agy', 'agy::active-session')
    expect(container.querySelector('.attention-island')).toBeNull()

    act(() => {
      pushIslandNotification({
        key: 'n-1',
        kind: 'task_completed',
        title: '会话已完成',
        message: '监控Agent · 会话已完成',
        agent_id: 'agy',
        session_id: 's-1',
        created_at: '2026-11-24T08:10:00Z',
      })
      pushIslandNotification({
        key: 'n-2',
        kind: 'task_failed',
        title: '任务失败',
        message: '代码审查 · 执行失败',
        agent_id: 'agy',
        session_id: 's-2',
        created_at: '2026-11-24T08:11:00Z',
      })
    })

    expect(container.querySelector('.attention-island.is-notice.is-notice-error')).not.toBeNull()
    expect(screen.getByText('任务失败')).toBeInTheDocument()
    expect(screen.getByText('+1')).toBeInTheDocument()
  })

  it('captures global Mantine notifications inside the Dynamic Island, expands taller for rich notices, and deduplicates rapid transient toggles', async () => {
    useAstrorderStore.getState().hydrateBootstrap({
      protocol_version: 1,
      cursor: 7,
      agents: [{ id: 'codex', name: 'Codex', kind: 'codex', status: 'ready', capabilities: ['chat'], limitation: null }],
      sessions: [
        { id: 'active-session', agent_id: 'codex', title: '当前会话', workspace: '/repo', status: 'idle', updated_at: '2026-11-26T08:00:00Z' },
        { id: 'bg-1', agent_id: 'codex', title: 'Go重构架构师', workspace: '/repo', status: 'running', updated_at: '2026-11-26T08:05:00Z' },
      ],
    })

    const { container } = renderIsland()
    expect(container.querySelector('.attention-island-shell.is-compact-pill')).not.toBeNull()

    // Rapidly fire two transient mode-switch toasts -> latest replaces previous in-place with expanded compact-toast capsule
    act(() => {
      notifications.show({ color: 'teal', message: '已切换至办公模式' })
      notifications.show({ color: 'teal', message: '已切换至研发模式' })
    })

    await waitFor(() => {
      const region = screen.getByRole('region', { name: '星序灵动岛' })
      expect(within(region).getByText('已切换至研发模式')).toBeInTheDocument()
      expect(within(region).queryByText('已切换至办公模式')).not.toBeInTheDocument()
      expect(container.querySelector('.attention-island-shell.is-compact-toast')).not.toBeNull()
    })

    // Fire a rich error notification with title + detail -> morphs into tall rich capsule
    act(() => {
      notifications.show({ color: 'red', title: '保存失败', message: '网络连接中断，请检查大内核服务状态后重试' })
    })

    await waitFor(() => {
      const region = screen.getByRole('region', { name: '星序灵动岛' })
      expect(within(region).getByText('保存失败')).toBeInTheDocument()
      expect(container.querySelector('.attention-island-shell.is-tall.is-notice-error')).not.toBeNull()
    })

    // Dismissing restores the underlying running capsule smoothly
    await userEvent.click(screen.getByRole('button', { name: '关闭通知' }))
    await waitFor(() => {
      const region = screen.getByRole('region', { name: '星序灵动岛' })
      expect(within(region).queryByText('保存失败')).not.toBeInTheDocument()
      expect(within(region).getByText('Go重构架构师')).toBeInTheDocument()
    })
  })

  it('renders DynamicIslandToastHost on standalone routes without AttentionIsland and yields when AttentionIsland mounts', async () => {
    render(
      <MantineProvider>
        <DynamicIslandToastHost />
      </MantineProvider>,
    )

    act(() => {
      notifications.show({ color: 'teal', message: '已保存个人办公画像' })
    })

    const region = await screen.findByRole('region', { name: '通知' })
    expect(within(region).getByText('已保存个人办公画像')).toBeInTheDocument()
    expect(document.querySelector('.attention-island.is-standalone')).not.toBeNull()
  })

  it('prefers the renamed session list title over an older title baked into notice.message', () => {
    useAstrorderStore.getState().hydrateBootstrap({
      protocol_version: 1,
      cursor: 10,
      agents: [{ id: 'agy', name: 'Antigravity', kind: 'antigravity', status: 'ready', capabilities: ['chat'], limitation: null }],
      sessions: [
        { id: 'active-session', agent_id: 'agy', title: '当前会话', workspace: '/repo', status: 'idle', updated_at: '2026-11-24T08:00:00Z' },
        { id: 'renamed-session', agent_id: 'agy', title: '已重命名会话', workspace: '/repo', status: 'idle', updated_at: '2026-11-24T08:05:00Z' },
      ],
    })

    renderIsland('/chat/active-session?agent_id=agy', 'agy::active-session')

    act(() => {
      pushIslandNotification({
        key: 'notice-renamed',
        kind: 'task_completed',
        title: '会话已完成',
        message: 'UI/UX Review Of Astrorder · 会话已完成',
        agent_id: 'agy',
        session_id: 'renamed-session',
        created_at: '2026-11-24T08:09:00Z',
      })
    })

    expect(screen.getByText('已重命名会话')).toBeInTheDocument()
    expect(screen.queryByText('UI/UX Review Of Astrorder')).not.toBeInTheDocument()
  })

  it('shows unread-only Dynamic Island pill, lists unread sessions including Noosphere realms, navigates and marks read on click', async () => {
    useAstrorderStore.getState().hydrateBootstrap({
      protocol_version: 1,
      cursor: 20,
      agents: [{ id: 'codex', name: 'Codex', kind: 'codex', status: 'ready', capabilities: ['chat'], limitation: null }],
      sessions: [
        { id: 'active-session', agent_id: 'codex', title: '当前会话', workspace: '/repo', status: 'idle', updated_at: '2026-12-09T08:00:00Z' },
        { id: 'unread-code', agent_id: 'codex', title: '接口性能调优', workspace: '/repo/astrorder', project_name: 'astrorder', status: 'idle', updated_at: '2026-12-09T08:05:00Z' },
        { id: 'unread-realm', agent_id: 'codex', title: '工作域日常', workspace: '/home/luwei/.astrorder/noosphere-realms/work', status: 'idle', updated_at: '2026-12-09T08:06:00Z' },
        { id: 'archived-unread', agent_id: 'codex', title: '已归档旧会话', workspace: '/repo', status: 'idle', updated_at: '2026-12-09T08:07:00Z', archived: true },
      ],
      notifications: [
        {
          key: 'n-code',
          cursor: 18,
          kind: 'task_completed',
          title: '会话已完成',
          message: '接口性能调优 · 会话已完成',
          agent_id: 'codex',
          session_id: 'unread-code',
          created_at: '2026-12-09T08:05:00Z',
        },
        {
          key: 'n-realm',
          cursor: 19,
          kind: 'task_completed',
          title: '会话已完成',
          message: '工作域日常 · 会话已完成',
          agent_id: 'codex',
          session_id: 'unread-realm',
          created_at: '2026-12-09T08:06:00Z',
        },
        {
          key: 'n-archived',
          cursor: 20,
          kind: 'task_completed',
          title: '会话已完成',
          message: '已归档旧会话 · 会话已完成',
          agent_id: 'codex',
          session_id: 'archived-unread',
          created_at: '2026-12-09T08:07:00Z',
        },
      ],
      session_read_markers: {},
    })

    const { container } = renderIsland()
    expect(container.querySelector('.attention-island.is-unread')).not.toBeNull()
    expect(screen.getByText('2 个未读回复')).toBeInTheDocument()

    await userEvent.click(screen.getByRole('button', { name: /展开未读回复/ }))
    const unreadSection = screen.getByTestId('attention-unread-section')
    expect(within(unreadSection).getByText('工作域日常')).toBeInTheDocument()
    expect(within(unreadSection).getByText('识海 · 工作')).toBeInTheDocument()
    expect(within(unreadSection).getByText('接口性能调优')).toBeInTheDocument()
    expect(within(unreadSection).queryByText('已归档旧会话')).not.toBeInTheDocument()

    await userEvent.click(within(unreadSection).getByText('工作域日常'))
    expect(screen.getByTestId('island-loc')).toHaveTextContent('/chat/unread-realm?agent_id=codex')
    await waitFor(() => {
      expect(screen.queryByRole('dialog', { name: '跨会话实时动态' })).not.toBeInTheDocument()
    })
    // Only 1 unread left -> pill shows single unread title + 有新回复
    expect(screen.getByText('接口性能调优')).toBeInTheDocument()
    expect(screen.getByText('有新回复')).toBeInTheDocument()
  })

  it('combines running + unread in pill, supports mark-all-read, and resurfaces on new unread after dismiss', async () => {
    useAstrorderStore.getState().hydrateBootstrap({
      protocol_version: 1,
      cursor: 30,
      agents: [{ id: 'codex', name: 'Codex', kind: 'codex', status: 'ready', capabilities: ['chat'], limitation: null }],
      sessions: [
        { id: 'active-session', agent_id: 'codex', title: '当前会话', workspace: '/repo', status: 'idle', updated_at: '2026-12-09T08:00:00Z' },
        { id: 'bg-1', agent_id: 'codex', title: '后台构建', workspace: '/repo', status: 'running', updated_at: '2026-12-09T08:05:00Z' },
        { id: 'unread-1', agent_id: 'codex', title: '需求评审', workspace: '/repo', status: 'idle', updated_at: '2026-12-09T08:06:00Z' },
      ],
      notifications: [
        {
          key: 'n-u1',
          cursor: 30,
          kind: 'task_completed',
          title: '会话已完成',
          message: '需求评审 · 会话已完成',
          agent_id: 'codex',
          session_id: 'unread-1',
          created_at: '2026-12-09T08:06:00Z',
        },
      ],
      session_read_markers: {},
    })

    renderIsland()
    expect(screen.getByText('后台构建')).toBeInTheDocument()
    expect(screen.getByText('运行中 · 1 未读')).toBeInTheDocument()

    // Dismiss current batch -> island hides
    await userEvent.click(screen.getByRole('button', { name: '暂时收起状态提示' }))
    expect(screen.queryByText('后台构建')).not.toBeInTheDocument()

    // New unread reply arrives -> island automatically resurfaces
    act(() => {
      useAstrorderStore.getState().addNotification({
        key: 'n-u2',
        cursor: 31,
        kind: 'task_completed',
        title: '会话已完成',
        message: '需求评审 · 新回复',
        agent_id: 'codex',
        session_id: 'unread-1',
        created_at: '2026-12-09T08:08:00Z',
      })
    })
    expect(screen.getByText('运行中 · 1 未读')).toBeInTheDocument()

    // Expand and click 全部已读
    await userEvent.click(screen.getByRole('button', { name: /展开运行中与未读会话/ }))
    await userEvent.click(screen.getByRole('button', { name: '全部已读' }))
    expect(screen.queryByTestId('attention-unread-section')).not.toBeInTheDocument()
    expect(screen.getByText('正在执行')).toBeInTheDocument()
  })

  it('receives ESM plugin astrorder:island-notification failure alerts and navigates to All Records on click', async () => {
    renderIsland('/noosphere?tab=pulse')

    const detail = {
      cursor: 0,
      key: 'noosphere-preflight-fail:pfp-1:1',
      kind: 'task_failed' as const,
      title: '审批执行失败 · 前往全部记录重试',
      message: '系统变更审批：OA 接口超时',
      agent_id: 'noosphere',
      session_id: 'pfp-1',
      target_path: '/noosphere?tab=pulse&decisions=all&realm=realm_work',
      created_at: '2026-12-16T08:00:00Z',
      __handled: false,
    }

    act(() => {
      window.dispatchEvent(new CustomEvent('astrorder:island-notification', { detail }))
    })

    expect(detail.__handled).toBe(true)
    expect(screen.getByText('审批执行失败 · 前往全部记录重试')).toBeInTheDocument()
    expect(screen.getByText('系统变更审批：OA 接口超时')).toBeInTheDocument()

    await userEvent.click(
      screen.getByRole('button', { name: /审批执行失败 · 前往全部记录重试/ }),
    )
    expect(screen.getByTestId('island-loc')).toHaveTextContent(
      '/noosphere?tab=pulse&decisions=all&realm=realm_work',
    )
  })
})
