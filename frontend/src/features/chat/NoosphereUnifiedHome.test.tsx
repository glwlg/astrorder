import { MantineProvider } from '@mantine/core'
import { notifications } from '@mantine/notifications'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { act, cleanup, fireEvent, render, screen, waitFor, within } from '@testing-library/react'
import { MemoryRouter } from 'react-router-dom'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { api, type ConciergeLiveState, type NoospherePreFlightPack } from '../../api/client'
import type { Agent, Message, Session, SessionSchedule } from '../../domain/types'
import { selectMessages, useAstrorderStore } from '../../state/store'
import {
  usePluginSettingsStore,
  WORKSPACE_NOOSPHERE_AVATAR_PLUGIN_ID,
} from '../plugins/pluginSettingsStore'
import { useSidecarStore } from '../sidecar/sidecarStore'
import {
  NOOSPHERE_HOME_BOUND_CACHE_KEY,
  NOOSPHERE_HOME_MODE_KEY,
  NoosphereUnifiedHome,
  resolveNoosphereProjectSessions,
} from './NoosphereUnifiedHome'
import { WelcomeView } from './WelcomeView'

vi.mock('../../hooks/useAstrorderData', () => ({
  useSessionResources: (session: Session | null) => ({
    visibleMessages: session
      ? selectMessages(useAstrorderStore.getState(), session.agent_id, session.id)
      : [],
    activityBreaks: [],
    messages: {
      isLoading: false,
      isPending: false,
      isSuccess: true,
      hasNextPage: false,
      isFetchingNextPage: false,
      fetchNextPage: vi.fn(),
      refetch: vi.fn(),
      error: null,
    },
    commands: { isLoading: false, isSuccess: true, refetch: vi.fn(), error: null },
    tasks: { isLoading: false, isSuccess: true, refetch: vi.fn(), error: null },
  }),
}))

vi.mock('./ChatComposer', () => ({
  ChatComposer: ({ session }: { session: Session }) => (
    <div data-testid="mock-chat-composer" data-session-id={session.id}>
      Composer:{session.id}
    </div>
  ),
}))

const agents: Record<string, Agent> = {
  'agy-wsl': {
    id: 'agy-wsl',
    kind: 'antigravity',
    name: 'Antigravity · WSL',
    status: 'ready',
    connection_id: 'wsl',
    capabilities: ['chat', 'stop', 'attachments', 'approvals'],
    limitation: null,
  },
  'codex-wsl': {
    id: 'codex-wsl',
    kind: 'codex',
    name: 'Codex · WSL',
    status: 'ready',
    connection_id: 'wsl',
    capabilities: ['chat', 'stop', 'attachments', 'approvals'],
    limitation: null,
  },
}

const noosphereWorkspace = '/home/luwei/workspace/noosphere'

const sessionOldAgy: Session = {
  id: 's-old-agy',
  agent_id: 'agy-wsl',
  title: '识海早间梳理',
  workspace: noosphereWorkspace,
  project_name: '识海',
  connection_id: 'wsl',
  status: 'idle',
  updated_at: '2026-12-07T08:30:00Z',
}

const sessionOldCodex: Session = {
  id: 's-old-codex',
  agent_id: 'codex-wsl',
  title: '识海化身 · 项目管理',
  workspace: noosphereWorkspace,
  project_name: '识海',
  connection_id: 'wsl',
  status: 'idle',
  updated_at: '2026-12-07T14:20:00Z',
}

const sessionTailAgy: Session = {
  id: 's-tail-agy',
  agent_id: 'agy-wsl',
  title: '识海化身 · 识海',
  workspace: noosphereWorkspace,
  project_name: '识海',
  connection_id: 'wsl',
  status: 'idle',
  updated_at: '2026-12-08T01:15:00Z',
}

const sessionOtherProject: Session = {
  id: 's-other',
  agent_id: 'agy-wsl',
  title: '其他无关项目',
  workspace: '/home/luwei/workspace/unrelated',
  project_name: 'astrorder',
  connection_id: 'wsl',
  status: 'idle',
  updated_at: '2026-12-08T02:00:00Z',
}

const boundConcierge: ConciergeLiveState = {
  avatar_state: 'idle',
  settings: {
    skin: 'orb',
    voice_policy: 'remote_voice_only',
    tts_voice: 'female',
    tts_rate: 1,
    l1_auto_execute: true,
    l2_auto_draft: true,
    l3_always_confirm: true,
    route_remote_to_concierge: true,
    avatar_enabled: true,
    bound_project_key: 'project:wsl\u0000proj-noosphere',
    bound_project_name: '识海',
    bound_workspace: noosphereWorkspace,
    bound_connection_id: 'wsl',
    bound_agent_id: 'agy-wsl',
    steward_session_key: 'agy-wsl::s-tail-agy',
    steward_session_title: '识海化身 · 识海',
  },
  active_jobs: [],
  recent_jobs: [],
  pending_decisions: [],
  briefings: [],
  counts: { active_jobs: 0, pending_decisions: 0, unread_briefings: 0 },
  meeting_silent: false,
  bound_mode: true,
  steward_busy: false,
  steward_session_key: 'agy-wsl::s-tail-agy',
  steward_session_title: '识海化身 · 识海',
  updated_at: '2026-12-08T01:20:00Z',
}

function makeMsg(session: Session, id: string, role: 'user' | 'assistant', text: string, createdAt: string): Message {
  return {
    id,
    session_id: session.id,
    agent_id: session.agent_id,
    role,
    kind: 'message',
    text,
    attachments: [],
    created_at: createdAt,
    command_id: null,
    tool: null,
  }
}

function wrap(ui: React.ReactNode) {
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  })
  return render(
    <MantineProvider>
      <QueryClientProvider client={client}>
        <MemoryRouter>
          <div className="route-page chat-page">{ui}</div>
        </MemoryRouter>
      </QueryClientProvider>
    </MantineProvider>,
  )
}

beforeEach(() => {
  vi.stubGlobal('ResizeObserver', class { observe() {} unobserve() {} disconnect() {} })
  Element.prototype.scrollIntoView = vi.fn()
  const storageMap = new Map<string, string>()
  vi.stubGlobal('localStorage', {
    getItem: (key: string) => storageMap.get(key) ?? null,
    setItem: (key: string, value: string) => { storageMap.set(key, value) },
    removeItem: (key: string) => { storageMap.delete(key) },
  })
  useAstrorderStore.getState().resetRuntime()
  useSidecarStore.setState({
    isOpen: false,
    activeTabId: '',
    tabs: [],
    activeSessionKey: null,
    sessionMemories: {},
    popoutHandler: null,
  })
  useAstrorderStore.getState().hydrateBootstrap({
    protocol_version: 1,
    cursor: 0,
    agents: Object.values(agents),
    sessions: [sessionOldAgy, sessionOldCodex, sessionTailAgy, sessionOtherProject],
  })
  useAstrorderStore.getState().mergeMessages('agy-wsl', 's-tail-agy', [
    makeMsg(sessionTailAgy, 'm-tail-u', 'user', '当前尾会话提问', '2026-12-08T01:05:00Z'),
    makeMsg(sessionTailAgy, 'm-tail-a', 'assistant', '当前尾会话回复', '2026-12-08T01:06:00Z'),
  ])

  vi.spyOn(api, 'getMessages').mockImplementation(async (sessionId) => {
    if (sessionId === 's-old-agy') {
      return {
        items: [
          makeMsg(sessionOldAgy, 'm-agy-u', 'user', '早间 Antigravity 问题', '2026-12-07T08:05:00Z'),
          makeMsg(sessionOldAgy, 'm-agy-a', 'assistant', '早间 Antigravity 结论', '2026-12-07T08:06:00Z'),
        ],
        next_cursor: null,
      }
    }
    if (sessionId === 's-old-codex') {
      return {
        items: [
          makeMsg(sessionOldCodex, 'm-codex-u', 'user', '午间 Codex 问题', '2026-12-07T14:05:00Z'),
          makeMsg(sessionOldCodex, 'm-codex-a', 'assistant', '午间 Codex 方案', '2026-12-07T14:06:00Z'),
        ],
        next_cursor: null,
      }
    }
    return { items: [], next_cursor: null }
  })
  vi.spyOn(api, 'getSessionUsage').mockResolvedValue({
    last_input_tokens: 1200,
    context_window: 200000,
    total_tokens: 1800,
    context_available: true,
    source: 'native_last_request',
  } as never)
  vi.spyOn(api, 'getConciergeState').mockResolvedValue(boundConcierge)
  vi.spyOn(api, 'updateConciergeSettings').mockResolvedValue({
    ok: true,
    settings: boundConcierge.settings,
    state: boundConcierge,
  })
  vi.spyOn(api, 'listSessionSchedules').mockResolvedValue({ items: [] })
  vi.spyOn(api, 'getSessionSwarm').mockResolvedValue({
    supported: false,
    available: false,
    active: false,
    members: [],
  } as never)
  vi.spyOn(api, 'ensureNoosphereRealmNightlySchedule').mockResolvedValue({
    ok: true,
    created: false,
    schedule: {} as SessionSchedule,
  })
})

afterEach(() => {
  cleanup()
  vi.restoreAllMocks()
  vi.unstubAllGlobals()
})

describe('NoosphereUnifiedHome', () => {
  it('resolves only sessions belonging to the bound Noosphere project in chronological order', () => {
    const resolved = resolveNoosphereProjectSessions(
      [sessionTailAgy, sessionOtherProject, sessionOldCodex, sessionOldAgy],
      agents,
      [],
      boundConcierge,
    )
    expect(resolved.map((s) => s.id)).toEqual(['s-old-agy', 's-old-codex', 's-tail-agy'])
  })

  it('aggregates cross-agent Noosphere sessions visually in one stream with quiet dividers and no disclaimer clutter', async () => {
    const { container } = wrap(
      <NoosphereUnifiedHome
        sessions={[sessionOldAgy, sessionOldCodex, sessionTailAgy, sessionOtherProject]}
        agents={agents}
        concierge={boundConcierge}
      />,
    )

    expect(container.querySelector('.route-page')).not.toBeNull()
    expect(container.querySelector('.transcript')).not.toBeNull()

    expect(await screen.findByText('早间 Antigravity 结论')).toBeInTheDocument()
    expect(await screen.findByText('午间 Codex 方案')).toBeInTheDocument()
    expect(screen.getByText('当前尾会话回复')).toBeInTheDocument()
    expect(screen.queryByText('其他无关项目')).not.toBeInTheDocument()

    expect(screen.getByTestId('nuh-divider-s-old-agy')).toBeInTheDocument()
    expect(screen.getByTestId('nuh-divider-s-old-codex')).toBeInTheDocument()
    expect(screen.getByTestId('nuh-divider-s-tail-agy')).toBeInTheDocument()
    expect(screen.getByTestId('mock-chat-composer')).toHaveAttribute('data-session-id', 's-tail-agy')

    // Zero verbose GPT-style disclaimers or explanatory banners
    expect(container.textContent).not.toMatch(/上下文独立|已聚合|免责声明|心智胶囊|已重置/)
  })

  it('drops an inline hairline divider on + 新对话 and creates + syncs a fresh session without leaving the view', async () => {
    const createdSession: Session = {
      id: 's-new-4',
      agent_id: 'agy-wsl',
      title: '新主题',
      workspace: noosphereWorkspace,
      project_name: '识海',
      connection_id: 'wsl',
      status: 'running',
      updated_at: '2026-12-08T02:10:00Z',
    }
    const createSessionSpy = vi.spyOn(api, 'createSession').mockResolvedValue(createdSession)
    const createCommandSpy = vi.spyOn(api, 'createCommand').mockImplementation(async (payload) => ({
      ...payload,
      state: 'accepted',
      attachments: [],
      created_at: '2026-12-08T02:10:01Z',
      error: null,
    }))

    wrap(
      <NoosphereUnifiedHome
        sessions={[sessionOldAgy, sessionOldCodex, sessionTailAgy]}
        agents={agents}
        concierge={boundConcierge}
      />,
    )

    expect(await screen.findByText('早间 Antigravity 结论')).toBeInTheDocument()

    fireEvent.click(screen.getByTestId('nuh-new-session-btn'))
    expect(screen.getByTestId('nuh-pending-divider')).toBeInTheDocument()
    // Prior messages stay visible in the same stream
    expect(screen.getByText('当前尾会话回复')).toBeInTheDocument()

    const textarea = screen.getByLabelText('输入消息')
    fireEvent.change(textarea, { target: { value: '帮我整理今天三条主线' } })
    fireEvent.keyDown(textarea, { key: 'Enter' })

    await waitFor(() => expect(createSessionSpy).toHaveBeenCalledTimes(1))
    expect(createSessionSpy).toHaveBeenCalledWith(
      expect.objectContaining({
        agent_id: 'agy-wsl',
        workspace: noosphereWorkspace,
        project_id: 'proj-noosphere',
        project_name: '识海',
      }),
    )
    await waitFor(() => expect(createCommandSpy).toHaveBeenCalledTimes(1))
    expect(createCommandSpy).toHaveBeenCalledWith(
      expect.objectContaining({
        session_id: 's-new-4',
        agent_id: 'agy-wsl',
        text: '帮我整理今天三条主线',
      }),
    )
    await waitFor(() =>
      expect(api.updateConciergeSettings).toHaveBeenCalledWith(
        expect.objectContaining({
          steward_session_key: 'agy-wsl::s-new-4',
          bound_agent_id: 'agy-wsl',
        }),
      ),
    )
  })

  it('replaces classic WelcomeView only when workspace-noosphere-avatar is enabled and bound_mode is active', async () => {
    localStorage.removeItem(NOOSPHERE_HOME_MODE_KEY)
    localStorage.removeItem(NOOSPHERE_HOME_BOUND_CACHE_KEY)
    usePluginSettingsStore.getState().reset()

    const { rerender } = wrap(
      <WelcomeView
        sessions={[sessionOldAgy, sessionOldCodex, sessionTailAgy]}
        agents={agents}
      />,
    )

    // Default OFF: stays on classic WelcomeView and never mounts NoosphereUnifiedHome
    expect(screen.queryByTestId('noosphere-unified-home')).not.toBeInTheDocument()

    // Opt-in enabling workspace-noosphere-avatar activates NoosphereUnifiedHome
    act(() => {
      usePluginSettingsStore.setState({
        enabledPlugins: { [WORKSPACE_NOOSPHERE_AVATAR_PLUGIN_ID]: true },
      })
    })
    rerender(
      <MantineProvider>
        <QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}>
          <MemoryRouter>
            <WelcomeView
              sessions={[sessionOldAgy, sessionOldCodex, sessionTailAgy]}
              agents={agents}
            />
          </MemoryRouter>
        </QueryClientProvider>
      </MantineProvider>,
    )

    expect(await screen.findByTestId('noosphere-unified-home')).toBeInTheDocument()
    expect(screen.queryByText('星序 · 协作指挥台')).not.toBeInTheDocument()
    usePluginSettingsStore.getState().reset()
  })

  it('mounts inline desktop SidecarHost isolated per session and keeps modal fallback on mobile', async () => {
    useSidecarStore.setState({
      isOpen: false,
      activeTabId: '',
      tabs: [],
      activeSessionKey: 'agy-wsl:other-session',
      sessionMemories: {
        'agy-wsl:other-session': { tabs: [], activeTabId: '', isOpen: false },
      },
      popoutHandler: null,
    })

    const desktopView = wrap(
      <NoosphereUnifiedHome
        sessions={[sessionOldAgy, sessionTailAgy]}
        agents={agents}
        concierge={boundConcierge}
      />,
    )

    expect(await screen.findByText('当前尾会话回复')).toBeInTheDocument()
    // Desktop mounts inline #session-sidecar and isolates activeSessionKey to s-tail-agy
    expect(desktopView.container.querySelector('#session-sidecar')).not.toBeNull()
    expect(useSidecarStore.getState().activeSessionKey).toBe('agy-wsl:s-tail-agy')
    expect(useSidecarStore.getState().popoutHandler).toBeNull()

    act(() => {
      useSidecarStore.getState().openArtifact(
        {
          id: 'file:/home/luwei/docs/对标清单.md',
          name: '对标清单.md',
          kind: 'workspace_file',
          mediaType: 'text/markdown',
          readUrl: '/api/v1/files/raw?path=%2Fhome%2Fluwei%2Fdocs%2F%E5%AF%B9%E6%A0%87%E6%B8%85%E5%8D%95.md',
          path: '/home/luwei/docs/对标清单.md',
          writable: true,
          sessionId: sessionTailAgy.id,
          agentId: sessionTailAgy.agent_id,
        },
        'monaco-viewer',
      )
    })

    expect(useSidecarStore.getState().isOpen).toBe(true)
    expect(useSidecarStore.getState().tabs).toHaveLength(1)
    expect(useSidecarStore.getState().sessionMemories['agy-wsl:other-session']?.tabs).toHaveLength(0)
    expect(desktopView.container.querySelector('.chat-layout.has-details')).not.toBeNull()
    expect(desktopView.container.querySelector('#session-sidecar')).toHaveStyle({ display: 'block' })

    desktopView.unmount()

    // Mobile view does NOT mount inline #session-sidecar and intercepts artifact opens into the modal fallback
    useSidecarStore.setState({
      isOpen: false,
      activeTabId: '',
      tabs: [],
      activeSessionKey: 'agy-wsl:other-session',
      sessionMemories: {},
      popoutHandler: null,
    })
    const mobileView = wrap(
      <NoosphereUnifiedHome
        sessions={[sessionOldAgy, sessionTailAgy]}
        agents={agents}
        concierge={boundConcierge}
        mobile
      />,
    )
    expect(await screen.findByText('当前尾会话回复')).toBeInTheDocument()
    expect(mobileView.container.querySelector('#session-sidecar')).toBeNull()
    expect(useSidecarStore.getState().popoutHandler).not.toBeNull()

    act(() => {
      useSidecarStore.getState().openArtifact(
        {
          id: 'file:/home/luwei/docs/README.md',
          name: 'README.md',
          kind: 'workspace_file',
          mediaType: 'text/markdown',
          readUrl: '/api/v1/files/raw?path=%2Fhome%2Fluwei%2Fdocs%2FREADME.md',
          path: '/home/luwei/docs/README.md',
          writable: true,
          sessionId: sessionTailAgy.id,
          agentId: sessionTailAgy.agent_id,
        },
        'monaco-viewer',
      )
    })

    expect(await screen.findByText('README.md')).toBeInTheDocument()
    expect(useSidecarStore.getState().tabs).toHaveLength(0)
    expect(useSidecarStore.getState().isOpen).toBe(false)

    mobileView.unmount()
    expect(useSidecarStore.getState().popoutHandler).toBeNull()
  })

  it('supports per-realm desktop conversation switching and binds new realm sessions independently', async () => {
    vi.spyOn(api, 'getNoosphereOverview').mockResolvedValue({
      realms: [
        { id: 'realm_work', slug: 'work', name: '工作', accent: '#3b82f6' },
        { id: 'realm_invest', slug: 'invest', name: '个人投资', accent: '#10b981' },
        { id: 'realm_life', slug: 'life', name: '生活', accent: '#f59e0b' },
      ],
    } as never)

    const createdInvestSession: Session = {
      id: 's-invest-new',
      agent_id: 'agy-wsl',
      title: 'ETF 仓位复盘',
      workspace: noosphereWorkspace,
      project_name: '识海',
      connection_id: 'wsl',
      status: 'running',
      updated_at: '2026-12-08T03:00:00Z',
    }
    vi.spyOn(api, 'createSession').mockResolvedValue(createdInvestSession)
    vi.spyOn(api, 'createCommand').mockImplementation(async (payload) => ({
      ...payload,
      state: 'accepted',
      attachments: [],
      created_at: '2026-12-08T03:00:01Z',
      error: null,
    }))

    const conciergeWithWorkSession: ConciergeLiveState = {
      ...boundConcierge,
      active_realm_id: 'realm_work',
      realm_session_keys: { realm_work: 'agy-wsl::s-tail-agy' },
      realm_session_titles: { realm_work: '工作域常驻对话' },
      settings: {
        ...boundConcierge.settings,
        active_realm_id: 'realm_work',
        realm_session_keys: { realm_work: 'agy-wsl::s-tail-agy' },
        realm_session_titles: { realm_work: '工作域常驻对话' },
      },
    }

    wrap(
      <NoosphereUnifiedHome
        sessions={[sessionOldAgy, sessionTailAgy]}
        agents={agents}
        concierge={conciergeWithWorkSession}
      />,
    )

    const workTab = await screen.findByTestId('nuh-realm-tab-realm_work')
    const investTab = screen.getByTestId('nuh-realm-tab-realm_invest')

    // Picking 工作 switches directly to its mapped session s-tail-agy
    fireEvent.click(workTab)
    expect(screen.getByTestId('mock-chat-composer')).toHaveAttribute('data-session-id', 's-tail-agy')

    // Picking 个人投资 (no session yet) opens clean fresh composer without wiping 工作
    fireEvent.click(investTab)
    expect(screen.queryByTestId('mock-chat-composer')).toBeNull()
    const textarea = screen.getByLabelText('输入消息')
    fireEvent.change(textarea, { target: { value: '盘点本周 ETF 持仓' } })
    fireEvent.keyDown(textarea, { key: 'Enter' })

    await waitFor(() =>
      expect(api.updateConciergeSettings).toHaveBeenCalledWith(
        expect.objectContaining({
          steward_session_key: 'agy-wsl::s-invest-new',
          active_realm_id: 'realm_invest',
          realm_session_realm_id: 'realm_invest',
        }),
      ),
    )
  })

  it('aggregates managed per-realm workspaces in Noosphere home and routes new realm sessions into the realm managed folder', async () => {
    const workManagedWs = '/home/fixture/.astrorder/noosphere-realms/work'
    const lifeManagedWs = '/home/fixture/.astrorder/noosphere-realms/life'
    const realms = [
      { id: 'realm_work', slug: 'work', name: '工作', accent: 'cobalt', managed_workspace: workManagedWs },
      { id: 'realm_life', slug: 'life', name: '生活', accent: 'teal', managed_workspace: lifeManagedWs },
    ]
    const workManagedSession: Session = {
      id: 's-managed-work',
      agent_id: 'agy-wsl',
      title: '周报梳理',
      workspace: workManagedWs,
      project_name: '识海 · 工作',
      connection_id: 'wsl',
      status: 'idle',
      updated_at: '2026-12-08T04:00:00Z',
    }
    const lifeManagedSession: Session = {
      id: 's-managed-life',
      agent_id: 'agy-wsl',
      title: '周末计划',
      workspace: lifeManagedWs,
      project_name: '识海 · 生活',
      connection_id: 'wsl',
      status: 'idle',
      updated_at: '2026-12-08T04:10:00Z',
    }

    const resolved = resolveNoosphereProjectSessions(
      [workManagedSession, lifeManagedSession, sessionOtherProject],
      agents,
      [],
      boundConcierge,
      null,
      realms as never,
    )
    expect(resolved.map((s) => s.id)).toEqual(['s-managed-work', 's-managed-life'])

    vi.spyOn(api, 'getNoosphereOverview').mockResolvedValue({ realms } as never)
    vi.spyOn(api, 'getNoosphereRealmWorkspace').mockResolvedValue({
      ok: true,
      workspace: {
        realm_id: 'realm_life',
        realm_name: '生活',
        slug: 'life',
        workspace: lifeManagedWs,
        agents_md_path: `${lifeManagedWs}/AGENTS.md`,
        agents_md: '# 生活域',
        exists: true,
        agents_md_exists: true,
        managed: true,
      },
    })
    const createSessionSpy = vi.spyOn(api, 'createSession').mockResolvedValue({
      id: 's-life-fresh',
      agent_id: 'agy-wsl',
      title: '周日去哪玩',
      workspace: lifeManagedWs,
      project_name: '识海 · 生活',
      connection_id: 'wsl',
      status: 'running',
      updated_at: '2026-12-08T05:00:00Z',
    })
    vi.spyOn(api, 'createCommand').mockImplementation(async (payload) => ({
      ...payload,
      state: 'accepted',
      attachments: [],
      created_at: '2026-12-08T05:00:01Z',
      error: null,
    }))

    wrap(
      <NoosphereUnifiedHome
        sessions={[workManagedSession]}
        agents={agents}
        concierge={boundConcierge}
      />,
    )

    const lifeTab = await screen.findByTestId('nuh-realm-tab-realm_life')
    fireEvent.click(lifeTab)
    const textarea = screen.getByLabelText('输入消息')
    fireEvent.change(textarea, { target: { value: '周日去哪玩？' } })
    fireEvent.keyDown(textarea, { key: 'Enter' })

    await waitFor(() => expect(createSessionSpy).toHaveBeenCalledTimes(1))
    expect(createSessionSpy).toHaveBeenCalledWith(
      expect.objectContaining({
        agent_id: 'agy-wsl',
        workspace: lifeManagedWs,
        project_id: null,
        project_name: '识海 · 生活',
        noosphere_realm_id: 'realm_life',
      }),
    )
  })

  it('keeps pre-migration bound_workspace chats visible under 工作 even when only 生活 has a realm_session_key', async () => {
    const legacyPmWs = '/home/fixture/workspace/glgc/pm'
    const realms = [
      {
        id: 'realm_work',
        slug: 'work',
        name: '工作',
        accent: 'cobalt',
        managed_workspace: '/home/fixture/.astrorder/noosphere-realms/work',
      },
      {
        id: 'realm_invest',
        slug: 'invest',
        name: '个人投资',
        accent: 'mustard',
        managed_workspace: '/home/fixture/.astrorder/noosphere-realms/invest',
      },
      {
        id: 'realm_life',
        slug: 'life',
        name: '生活',
        accent: 'teal',
        managed_workspace: '/home/fixture/.astrorder/noosphere-realms/life',
      },
    ]

    const legacyWorkSession: Session = {
      id: 's-work-legacy',
      agent_id: 'agy-wsl',
      title: '识海',
      workspace: legacyPmWs,
      project_name: '识海',
      connection_id: 'wsl',
      status: 'idle',
      updated_at: '2026-12-08T09:18:00Z',
    }
    const legacyLifeSession: Session = {
      id: 's-life-legacy',
      agent_id: 'agy-wsl',
      title: '无锡天气',
      workspace: legacyPmWs,
      project_name: '项目管理',
      connection_id: 'wsl',
      status: 'idle',
      updated_at: '2026-12-08T12:18:00Z',
    }

    useAstrorderStore.getState().mergeMessages('agy-wsl', 's-work-legacy', [
      makeMsg(legacyWorkSession, 'm-wl-a', 'assistant', '之前工作域的聊天记录', '2026-12-08T09:18:00Z'),
    ])
    useAstrorderStore.getState().mergeMessages('agy-wsl', 's-life-legacy', [
      makeMsg(legacyLifeSession, 'm-ll-a', 'assistant', '之前生活域的无锡天气', '2026-12-08T12:18:00Z'),
    ])
    vi.spyOn(api, 'getNoosphereOverview').mockResolvedValue({ realms } as never)

    const liveLikeConcierge: ConciergeLiveState = {
      ...boundConcierge,
      active_realm_id: 'realm_life',
      realm_session_keys: { realm_life: 'agy-wsl::s-life-legacy' },
      steward_session_key: 'agy-wsl::s-life-legacy',
      settings: {
        ...boundConcierge.settings,
        bound_workspace: legacyPmWs,
        active_realm_id: 'realm_life',
        realm_session_keys: { realm_life: 'agy-wsl::s-life-legacy' },
        steward_session_key: 'agy-wsl::s-life-legacy',
      },
    }

    wrap(
      <NoosphereUnifiedHome
        sessions={[legacyWorkSession, legacyLifeSession]}
        agents={agents}
        concierge={liveLikeConcierge}
        mobile
      />,
    )

    // All 4 tabs rendered inside the mobile full-width realm tablist
    const workTab = await screen.findByTestId('nuh-realm-tab-realm_work')
    const investTab = screen.getByTestId('nuh-realm-tab-realm_invest')
    const lifeTab = screen.getByTestId('nuh-realm-tab-realm_life')
    expect(screen.getByTestId('nuh-realm-tab-all')).toBeInTheDocument()

    // Switching to 工作 reveals pre-migration work chats and excludes the life-mapped session
    fireEvent.click(workTab)
    expect(screen.getByText('之前工作域的聊天记录')).toBeInTheDocument()
    expect(screen.queryByText('之前生活域的无锡天气')).not.toBeInTheDocument()
    expect(screen.getByTestId('mock-chat-composer')).toHaveAttribute('data-session-id', 's-work-legacy')

    // Switching to 生活 shows the life session and excludes work chats
    fireEvent.click(lifeTab)
    expect(screen.getByText('之前生活域的无锡天气')).toBeInTheDocument()
    expect(screen.queryByText('之前工作域的聊天记录')).not.toBeInTheDocument()
    expect(screen.getByTestId('mock-chat-composer')).toHaveAttribute('data-session-id', 's-life-legacy')

    // Switching to 个人投资 stays clean without pulling in work chats
    fireEvent.click(investTab)
    expect(screen.queryByTestId('mock-chat-composer')).toBeNull()
  })

  it('renders compact glance strip with cross-realm schedule reminder and preserves realm on navigation', async () => {
    const realms = [
      { id: 'realm_work', slug: 'work', name: '工作', accent: 'cobalt' },
      { id: 'realm_life', slug: 'life', name: '生活', accent: 'teal' },
    ]
    vi.spyOn(api, 'getNoosphereOverview').mockResolvedValue({
      ok: true,
      realms,
      stats: { memory_count: 14, principle_count: 6 },
      cross_realm_conflicts: [],
    } as never)
    vi.spyOn(api, 'getNoosphereScheduleRadar').mockResolvedValue({
      ok: true,
      days: 14,
      generated_at: '2026-12-08T08:00:00Z',
      items: [
        {
          source: 'realm_memory',
          realm_id: 'realm_work',
          realm_name: '工作',
          title: '季度架构评审',
          date_label: '12-10',
        },
      ],
    } as never)

    const navigated: string[] = []
    const conciergeWithProjectRepo: ConciergeLiveState = {
      ...boundConcierge,
      steward_busy: true,
      active_realm_id: 'realm_work',
      settings: {
        ...boundConcierge.settings,
        bound_project_name: 'secret-work-repo',
        active_realm_id: 'realm_work',
      },
    }

    wrap(
      <NoosphereUnifiedHome
        sessions={[sessionTailAgy]}
        agents={agents}
        concierge={conciergeWithProjectRepo}
        onNavigatePath={(path) => navigated.push(path)}
      />,
    )

    // Header title is always clean '识海', never leaking bound_project_name
    expect(screen.getByRole('heading', { level: 1 })).toHaveTextContent('识海')

    // Switch to 生活 -> Work steward_busy does NOT leak onto Life
    const lifeTab = await screen.findByTestId('nuh-realm-tab-realm_life')
    fireEvent.click(lifeTab)
    expect(screen.queryByLabelText('运行中')).toBeNull()

    // Glance strip shows memory pulse, cross-realm conflict pill, and deep links preserving ?realm=realm_life
    const glanceStrip = await screen.findByTestId('nuh-glance-strip')
    expect(glanceStrip).toHaveTextContent('14 记忆 · 6 准则')
    expect(await screen.findByTestId('nuh-glance-conflict-pill')).toHaveTextContent('跨域日程提醒 (1)')

    fireEvent.click(screen.getByRole('button', { name: '脉络' }))
    expect(navigated[navigated.length - 1]).toBe('/noosphere?tab=constellation&realm=realm_life')

    fireEvent.click(screen.getByRole('button', { name: '准则' }))
    expect(navigated[navigated.length - 1]).toBe('/noosphere?tab=codex&realm=realm_life')

    fireEvent.click(screen.getByRole('button', { name: '更多' }))
    fireEvent.click(await screen.findByText('查看心流'))
    expect(navigated.at(-1)).toBe('/noosphere?tab=flow&realm=realm_life')

    // More menu "进入识海" also preserves active realm
    fireEvent.click(screen.getByRole('button', { name: '更多' }))
    const enterBtn = await screen.findByText('进入识海')
    fireEvent.click(enterBtn)
    expect(navigated[navigated.length - 1]).toBe('/noosphere?realm=realm_life')
  })

  it('shows explicit target realm picker on 全部 when starting + 新对话 and routes to chosen realm', async () => {
    const lifeWs = '/home/fixture/.astrorder/noosphere-realms/life'
    const realms = [
      { id: 'realm_work', slug: 'work', name: '工作', accent: 'cobalt' },
      { id: 'realm_life', slug: 'life', name: '生活', accent: 'teal', managed_workspace: lifeWs },
    ]
    vi.spyOn(api, 'getNoosphereOverview').mockResolvedValue({ ok: true, realms } as never)
    vi.spyOn(api, 'getNoosphereRealmWorkspace').mockResolvedValue({
      ok: true,
      workspace: {
        realm_id: 'realm_life',
        realm_name: '生活',
        slug: 'life',
        workspace: lifeWs,
        agents_md_path: `${lifeWs}/AGENTS.md`,
        exists: true,
        agents_md_exists: true,
        managed: true,
      },
    })
    const createSessionSpy = vi.spyOn(api, 'createSession').mockResolvedValue({
      id: 's-all-life',
      agent_id: 'agy-wsl',
      title: '周末采购清单',
      workspace: lifeWs,
      project_name: '识海 · 生活',
      connection_id: 'wsl',
      status: 'running',
      updated_at: '2026-12-08T06:00:00Z',
    })
    vi.spyOn(api, 'createCommand').mockImplementation(async (payload) => ({
      ...payload,
      state: 'accepted',
      attachments: [],
      created_at: '2026-12-08T06:00:01Z',
      error: null,
    }))

    wrap(
      <NoosphereUnifiedHome
        sessions={[sessionTailAgy]}
        agents={agents}
        concierge={boundConcierge}
      />,
    )

    await screen.findByTestId('nuh-realm-tab-realm_life')
    fireEvent.click(screen.getByTestId('nuh-new-session-btn'))

    const realmSelect = screen.getByTestId('nuh-fresh-realm-select') as HTMLSelectElement
    fireEvent.change(realmSelect, { target: { value: 'realm_life' } })
    expect(realmSelect.value).toBe('realm_life')

    const textarea = screen.getByLabelText('输入消息')
    fireEvent.change(textarea, { target: { value: '列一个周末采购清单' } })
    fireEvent.keyDown(textarea, { key: 'Enter' })

    await waitFor(() => expect(createSessionSpy).toHaveBeenCalledTimes(1))
    expect(createSessionSpy).toHaveBeenCalledWith(
      expect.objectContaining({
        workspace: lifeWs,
        noosphere_realm_id: 'realm_life',
      }),
    )
  })

  it('uses clean natural Chinese triage prompt without raw CLI and requires 2-click confirmation before 全部略过', async () => {
    const realms = [
      { id: 'realm_work', slug: 'work', name: '工作', accent: 'cobalt' },
      { id: 'realm_life', slug: 'life', name: '生活', accent: 'teal' },
    ]
    vi.spyOn(api, 'getNoosphereOverview').mockResolvedValue({ ok: true, realms } as never)
    const listPropSpy = vi.spyOn(api, 'listNoosphereProposals').mockResolvedValue({
      ok: true,
      total: 2,
      items: [
        { id: 'prop_1', realm_id: 'realm_life', kind: 'memory', status: 'pending', title: '偏好1', summary: '', confidence: 0.9, created_at: '2026-12-08T01:00:00Z' },
        { id: 'prop_2', realm_id: 'realm_life', kind: 'memory', status: 'pending', title: '偏好2', summary: '', confidence: 0.85, created_at: '2026-12-08T01:01:00Z' },
      ],
    })
    const batchResolveSpy = vi.spyOn(api, 'batchResolveNoosphereProposals').mockResolvedValue({
      ok: true,
      action: 'dismiss',
      resolved: 2,
      skipped: 0,
    })

    const quotedEvents: Array<{ text?: string }> = []
    const onQuote = (e: Event) => quotedEvents.push((e as CustomEvent<{ text?: string }>).detail)
    window.addEventListener('astrorder:quote-to-composer', onQuote)

    try {
      wrap(
        <NoosphereUnifiedHome
          sessions={[sessionTailAgy]}
          agents={agents}
          concierge={boundConcierge}
        />,
      )

      const bar = await screen.findByTestId('nuh-proposal-triage-bar')
      expect(bar).toHaveTextContent('2')
      // On 「全部」, listNoosphereProposals is called with undefined (all realms), never hardcoded to realm_work
      expect(listPropSpy).toHaveBeenCalledWith(undefined, 'pending')

      // 2-click confirmation for 全部略过
      const dismissBtn = screen.getByTestId('nuh-dismiss-all-proposals-btn')
      expect(dismissBtn).toHaveTextContent('全部略过')
      fireEvent.click(dismissBtn)
      expect(batchResolveSpy).not.toHaveBeenCalled()
      expect(dismissBtn).toHaveTextContent('确认全部略过')

      // Click triage button -> dispatches clean natural Chinese prompt (zero raw CLI)
      fireEvent.click(screen.getByRole('button', { name: '请识海协助梳理' }))
      await waitFor(() => expect(quotedEvents.length).toBeGreaterThan(0))
      const promptText = quotedEvents[quotedEvents.length - 1]?.text || ''
      expect(promptText).toContain('请帮我梳理「生活」当前待确认的 2 条识海记忆')
      expect(promptText).not.toMatch(/astrorder-agent|--realm|proposals list/)

      // Re-mount or switch realm to test 2nd click execution of 确认全部略过
      fireEvent.click(screen.getByTestId('nuh-realm-tab-realm_life'))
      const dismissBtn2 = await screen.findByTestId('nuh-dismiss-all-proposals-btn')
      fireEvent.click(dismissBtn2)
      expect(dismissBtn2).toHaveTextContent('确认全部略过')
      fireEvent.click(dismissBtn2)
      await waitFor(() => expect(batchResolveSpy).toHaveBeenCalledTimes(1))
      expect(batchResolveSpy).toHaveBeenCalledWith(
        expect.objectContaining({
          realm_id: 'realm_life',
          all_pending: true,
          action: 'dismiss',
        }),
      )
    } finally {
      window.removeEventListener('astrorder:quote-to-composer', onQuote)
    }
  })

  it('renders schedule popover toggle & sidecar toggle with active schedules and opens WorkspaceChangesPanel', async () => {
    const mockSchedule: SessionSchedule = {
      id: 'sched-nightly-1',
      agent_id: 'agy-wsl',
      session_id: 's-tail-agy',
      name: '工作域夜间整理',
      prompt: '整理今日记忆与项目归属',
      enabled: true,
      schedule_kind: 'daily',
      cron_expr: '',
      interval_minutes: 0,
      daily_time: '03:00',
      weekday_mask: 0,
      timezone: 'Asia/Shanghai',
      when_busy: 'queue',
      misfire_policy: 'run_once',
      misfire_grace_sec: 3600,
      last_status: 'ok',
      last_error: '',
      last_command_id: '',
      consecutive_failures: 0,
      pause_reason: '',
      created_at: '2026-12-08T00:00:00Z',
      updated_at: '2026-12-08T00:00:00Z',
    }
    vi.spyOn(api, 'listSessionSchedules').mockResolvedValue({ items: [mockSchedule] })

    const { container } = wrap(
      <NoosphereUnifiedHome
        sessions={[sessionTailAgy]}
        agents={agents}
        concierge={boundConcierge}
      />,
    )

    const schedBtn = await screen.findByTestId('nuh-schedules-toggle')
    const sidecarBtn = screen.getByTestId('nuh-sidecar-toggle')
    expect(screen.getByTestId('nuh-find-btn')).toBeInTheDocument()
    expect(screen.getByTestId('nuh-details-btn')).toBeInTheDocument()

    // Active green schedule indicator dot class appears once schedules resolve
    await waitFor(() => expect(schedBtn.className).toContain('has-schedules-active'))

    // Click schedule toggle -> opens WorkspaceChangesPanel showing schedules
    fireEvent.click(schedBtn)
    const panel = await waitFor(() => {
      const el = container.querySelector('#workspace-changes-panel')
      expect(el).not.toBeNull()
      return el as HTMLElement
    })
    expect(panel.textContent).toContain('工作域夜间整理')

    // Click sidecar toggle -> opens inline #session-sidecar panel
    expect(container.querySelector('#session-sidecar')).toHaveStyle({ display: 'none' })
    fireEvent.click(sidecarBtn)
    expect(container.querySelector('#session-sidecar')).toHaveStyle({ display: 'block' })
    expect(container.querySelector('.chat-layout.has-details')).not.toBeNull()
  })

  it('passes migrate_schedules_from_* when starting + 新对话 in a realm and shows migration toast', async () => {
    const workManagedWs = '/home/fixture/.astrorder/noosphere-realms/work'
    const realms = [
      { id: 'realm_work', slug: 'work', name: '工作', accent: 'cobalt', managed_workspace: workManagedWs },
    ]
    const workSession: Session = {
      id: 's-work-prev',
      agent_id: 'agy-wsl',
      title: '工作旧会话',
      workspace: workManagedWs,
      project_name: '识海 · 工作',
      connection_id: 'wsl',
      status: 'idle',
      updated_at: '2026-12-08T04:00:00Z',
    }
    vi.spyOn(api, 'getNoosphereOverview').mockResolvedValue({ ok: true, realms } as never)
    vi.spyOn(api, 'getNoosphereRealmWorkspace').mockResolvedValue({
      ok: true,
      workspace: {
        realm_id: 'realm_work',
        realm_name: '工作',
        slug: 'work',
        workspace: workManagedWs,
        agents_md_path: `${workManagedWs}/AGENTS.md`,
        exists: true,
        agents_md_exists: true,
        managed: true,
      },
    })
    const createSessionSpy = vi.spyOn(api, 'createSession').mockResolvedValue({
      id: 's-work-next',
      agent_id: 'agy-wsl',
      title: '新主题',
      workspace: workManagedWs,
      project_name: '识海 · 工作',
      connection_id: 'wsl',
      status: 'running',
      updated_at: '2026-12-08T05:00:00Z',
      migrated_schedules_count: 2,
    })
    vi.spyOn(api, 'createCommand').mockImplementation(async (payload) => ({
      ...payload,
      state: 'accepted',
      attachments: [],
      created_at: '2026-12-08T05:00:01Z',
      error: null,
    }))
    const toastSpy = vi.spyOn(notifications, 'show')

    const realmConcierge: ConciergeLiveState = {
      ...boundConcierge,
      active_realm_id: 'realm_work',
      realm_session_keys: { realm_work: 'agy-wsl::s-work-prev' },
      settings: {
        ...boundConcierge.settings,
        active_realm_id: 'realm_work',
        realm_session_keys: { realm_work: 'agy-wsl::s-work-prev' },
      },
    }

    wrap(
      <NoosphereUnifiedHome
        sessions={[workSession]}
        agents={agents}
        concierge={realmConcierge}
      />,
    )

    await screen.findByTestId('nuh-realm-tab-realm_work')
    fireEvent.click(screen.getByTestId('nuh-new-session-btn'))
    const textarea = screen.getByLabelText('输入消息')
    fireEvent.change(textarea, { target: { value: '继续推进工作域重点任务' } })
    fireEvent.keyDown(textarea, { key: 'Enter' })

    await waitFor(() => expect(createSessionSpy).toHaveBeenCalledTimes(1))
    expect(createSessionSpy).toHaveBeenCalledWith(
      expect.objectContaining({
        noosphere_realm_id: 'realm_work',
        migrate_schedules_from_agent_id: 'agy-wsl',
        migrate_schedules_from_session_id: 's-work-prev',
      }),
    )
    await waitFor(() =>
      expect(toastSpy).toHaveBeenCalledWith(
        expect.objectContaining({
          color: 'teal',
          message: '已将 2 个定时任务自动迁移至新对话',
        }),
      ),
    )
  })

  it('auto-ensures default realm nightly consolidation schedule when missing and mentions project binding in proposal bar', async () => {
    const realms = [
      { id: 'realm_work', slug: 'work', name: '工作', accent: 'cobalt' },
    ]
    vi.spyOn(api, 'getNoosphereOverview').mockResolvedValue({ ok: true, realms } as never)
    vi.spyOn(api, 'listSessionSchedules').mockResolvedValue({ items: [] })
    const ensureSpy = vi.spyOn(api, 'ensureNoosphereRealmNightlySchedule').mockResolvedValue({
      ok: true,
      created: true,
      schedule: { id: 'sched-created', name: '工作域 · 夜间整理' } as SessionSchedule,
    })
    vi.spyOn(api, 'listNoosphereProposals').mockResolvedValue({
      ok: true,
      total: 1,
      items: [
        {
          id: 'prop-bind-1',
          realm_id: 'realm_work',
          kind: 'project_binding',
          status: 'pending',
          title: '将 astrorder 归属至工作域',
          summary: '检测到工作域高频会话',
          confidence: 0.9,
          payload: { project_name: 'astrorder', tag: '工作主线' },
          created_at: '2026-12-08T01:00:00Z',
        },
      ],
    })

    const realmConcierge: ConciergeLiveState = {
      ...boundConcierge,
      active_realm_id: 'realm_work',
      realm_session_keys: { realm_work: 'agy-wsl::s-tail-agy' },
      settings: {
        ...boundConcierge.settings,
        active_realm_id: 'realm_work',
        realm_session_keys: { realm_work: 'agy-wsl::s-tail-agy' },
      },
    }

    wrap(
      <NoosphereUnifiedHome
        sessions={[sessionTailAgy]}
        agents={agents}
        concierge={realmConcierge}
      />,
    )

    await waitFor(() =>
      expect(ensureSpy).toHaveBeenCalledWith('realm_work', {
        agent_id: 'agy-wsl',
        session_id: 's-tail-agy',
      }),
    )
    expect(ensureSpy).toHaveBeenCalledTimes(1)

    const bar = await screen.findByTestId('nuh-proposal-triage-bar')
    expect(bar).toHaveTextContent('待确认记忆与项目归属')
  })

  it('skips auto-ensuring nightly schedule when one already exists and exposes 定时任务 in mobile more menu', async () => {
    const realms = [
      { id: 'realm_work', slug: 'work', name: '工作', accent: 'cobalt' },
    ]
    const existingNightly: SessionSchedule = {
      id: 'sched-existing-nightly',
      agent_id: 'agy-wsl',
      session_id: 's-tail-agy',
      name: '工作域 · 夜间整理',
      prompt: 'nightly',
      enabled: true,
      schedule_kind: 'daily',
      cron_expr: '',
      interval_minutes: 0,
      daily_time: '03:00',
      weekday_mask: 0,
      timezone: 'Asia/Shanghai',
      when_busy: 'queue',
      misfire_policy: 'run_once',
      misfire_grace_sec: 3600,
      last_status: 'ok',
      last_error: '',
      last_command_id: '',
      consecutive_failures: 0,
      pause_reason: '',
      created_at: '2026-12-08T00:00:00Z',
      updated_at: '2026-12-08T00:00:00Z',
    }
    vi.spyOn(api, 'getNoosphereOverview').mockResolvedValue({ ok: true, realms } as never)
    vi.spyOn(api, 'listSessionSchedules').mockResolvedValue({ items: [existingNightly] })
    const ensureSpy = vi.spyOn(api, 'ensureNoosphereRealmNightlySchedule')

    const realmConcierge: ConciergeLiveState = {
      ...boundConcierge,
      active_realm_id: 'realm_work',
      realm_session_keys: { realm_work: 'agy-wsl::s-tail-agy' },
      settings: {
        ...boundConcierge.settings,
        active_realm_id: 'realm_work',
        realm_session_keys: { realm_work: 'agy-wsl::s-tail-agy' },
      },
    }

    const { container } = wrap(
      <NoosphereUnifiedHome
        sessions={[sessionTailAgy]}
        agents={agents}
        concierge={realmConcierge}
        mobile
      />,
    )

    await screen.findByTestId('nuh-realm-tab-realm_work')
    fireEvent.click(screen.getByRole('button', { name: '更多' }))
    const mobileSchedItem = await screen.findByTestId('nuh-mobile-schedules-item')
    expect(mobileSchedItem).toHaveTextContent('定时任务')
    fireEvent.click(mobileSchedItem)

    await waitFor(() => expect(container.querySelector('#workspace-changes-panel')).not.toBeNull())
    expect(container.querySelector('#workspace-changes-panel')?.textContent).toContain('工作域 · 夜间整理')
    expect(ensureSpy).not.toHaveBeenCalled()
  })

  it('keeps chat stream free of inline DecisionCards, routes 待我判断 pill to pulse, and orders 生活 before 个人投资', async () => {
    const realms = [
      { id: 'realm_work', slug: 'work', name: '工作', accent: 'cobalt', sort_order: 1 },
      { id: 'realm_invest', slug: 'invest', name: '个人投资', accent: 'mustard', sort_order: 2 },
      { id: 'realm_life', slug: 'life', name: '生活', accent: 'teal', sort_order: 3 },
    ]
    const pendingPack: NoospherePreFlightPack = {
      id: 'pf_chat_1',
      realm_id: 'realm_work',
      source: 'web_sentinel',
      connector_id: 'web_sentinel',
      connector_name: '网页哨兵',
      resource_id: 'rule_oa',
      resource_name: '门户待办',
      autonomy_level: 'L3',
      status: 'pending',
      title: '测试环境例行发布单 #42',
      summary: '应用例行补丁升级，无公网暴露变更',
      recommendation: '建议直接同意',
      recommended_action: 'approve',
      created_at: '2026-12-08T01:10:00Z',
    }
    vi.spyOn(api, 'getNoosphereOverview').mockResolvedValue({ ok: true, realms } as never)
    vi.spyOn(api, 'listNoospherePreFlights').mockResolvedValue({
      ok: true,
      items: [pendingPack],
      pending_count: 1,
    })

    const onNavigatePath = vi.fn()
    const realmConcierge: ConciergeLiveState = {
      ...boundConcierge,
      active_realm_id: 'realm_work',
      realm_session_keys: { realm_work: 'agy-wsl::s-tail-agy' },
      settings: {
        ...boundConcierge.settings,
        active_realm_id: 'realm_work',
        realm_session_keys: { realm_work: 'agy-wsl::s-tail-agy' },
      },
    }

    wrap(
      <NoosphereUnifiedHome
        sessions={[sessionTailAgy]}
        agents={agents}
        concierge={realmConcierge}
        onNavigatePath={onNavigatePath}
      />,
    )

    const pendingPill = await screen.findByTestId('nuh-glance-pending-decisions-pill')
    expect(pendingPill).toHaveTextContent('待我判断 (1)')
    expect(screen.queryByTestId('decision-card-pf_chat_1')).not.toBeInTheDocument()

    const tabs = within(screen.getByTestId('nuh-realm-tabs')).getAllByRole('tab')
    expect(tabs.map((el) => el.textContent?.trim())).toEqual(['全部', '识海消息', '工作', '生活', '个人投资'])

    fireEvent.click(pendingPill)
    expect(onNavigatePath).toHaveBeenCalledWith('/noosphere?tab=pulse&realm=realm_work')
  })

  it('hosts proactive SelfMessages in dedicated 识海消息 tab with unread banner, quick remember, and realm receipt jump', async () => {
    const realms = [
      { id: 'realm_work', slug: 'work', name: '工作', accent: 'cobalt', sort_order: 1 },
      { id: 'realm_life', slug: 'life', name: '生活', accent: 'teal', sort_order: 2 },
    ]
    vi.spyOn(api, 'getNoosphereOverview').mockResolvedValue({ ok: true, realms } as never)
    const readSpy = vi.spyOn(api, 'readSelfMessage').mockResolvedValue({ ok: true })
    const replySpy = vi.spyOn(api, 'replySelfMessage').mockResolvedValue({ ok: true })
    vi.spyOn(api, 'getSelfUnread').mockResolvedValue({ unread: 1 })
    const messagesSpy = vi.spyOn(api, 'getSelfMessages').mockResolvedValue({
      revision: 11,
      more: false,
      realms: { realm_work: '工作', realm_life: '生活' },
      items: [
        {
          id: 'sm-receipt-2',
          cursor: 102,
          role: 'receipt',
          title: '供应商主备线核对',
          body: '已将回复交到「工作」当前对话。',
          topic_id: 'topic-quote',
          realm_id: 'realm_work',
          origin: '惦记',
          created_at: Math.floor(Date.parse('2026-12-08T01:19:00Z') / 1000),
          read_at: 1716998500,
        },
        {
          id: 'sm-work-1',
          cursor: 101,
          role: 'assistant',
          title: '供应商主备线核对',
          body: '新报价里只看到主线，要不要把两版差异列出来？',
          topic_id: 'topic-quote',
          realm_id: 'realm_work',
          origin: '惦记',
          created_at: Math.floor(Date.parse('2026-12-08T01:18:00Z') / 1000),
          read_at: 0,
        },
      ],
    })
    vi.spyOn(api, 'getNoosphereSelf').mockResolvedValue({
      generation: 2, revision: 11, paused: false, stale: false, realm_ids: ['realm_work'], sources: { realm_work: '工作' }, facts: [],
    })
    const updateSelfSpy = vi.spyOn(api, 'updateNoosphereSelf').mockResolvedValue({
      generation: 2, revision: 12, paused: false, stale: false, realm_ids: ['realm_work'], sources: { realm_work: '工作' }, facts: [],
    })

    wrap(
      <NoosphereUnifiedHome
        concierge={boundConcierge}
        sessions={[sessionTailAgy]}
        agents={agents}
      />,
    )

    // Chat stream stays clean: only a 1-line unread banner and tab badge, zero message bodies fetched or read
    const banner = await screen.findByTestId('nuh-self-unread-banner')
    expect(banner).toHaveTextContent('识海有 1 条新来信')
    expect(screen.getByTestId('nuh-realm-tab-inbox')).toHaveTextContent('识海消息1')
    expect(screen.queryByTestId('nuh-self-msg-sm-work-1')).not.toBeInTheDocument()
    expect(messagesSpy).not.toHaveBeenCalled()
    expect(readSpy).not.toHaveBeenCalled()

    // Clicking banner 「去查看」 opens embedded 识海消息 workspace directly on the unread thread
    fireEvent.click(within(banner).getByRole('button', { name: /去查看/ }))
    const pane = await screen.findByTestId('nuh-self-inbox-pane')
    expect(await within(pane).findByText('新报价里只看到主线，要不要把两版差异列出来？')).toBeInTheDocument()
    await waitFor(() => expect(readSpy).toHaveBeenCalledWith('sm-work-1'))

    // Quick remember input inside embedded inbox saves directly to chamber
    const quickInput = within(pane).getByLabelText('记一条惦记')
    fireEvent.change(quickInput, { target: { value: '下周复盘报警阈值' } })
    fireEvent.click(within(pane).getByRole('button', { name: '惦记' }))
    await waitFor(() =>
      expect(updateSelfSpy).toHaveBeenCalledWith({
        action: 'remember',
        revision: 11,
        topic: '下周复盘报警阈值',
        hours: 24,
      }),
    )

    // Reply continues directly in the thread
    const box = within(pane).getByRole('textbox', { name: /引用回复 · 供应商主备线核对/ })
    fireEvent.change(box, { target: { value: '备线另报，先看主线' } })
    fireEvent.click(within(pane).getByRole('button', { name: '发送回复' }))
    await waitFor(() =>
      expect(replySpy).toHaveBeenCalledWith({
        id: expect.any(String),
        reply_to: 'sm-work-1',
        text: '备线另报，先看主线',
      }),
    )

    // Clicking receipt jump switches back to 「工作」 realm tab cleanly
    fireEvent.click(within(pane).getByRole('button', { name: /切到「工作」查看/ }))
    await waitFor(() => {
      expect(screen.queryByTestId('nuh-self-inbox-pane')).not.toBeInTheDocument()
      expect(screen.getByTestId('nuh-realm-tab-realm_work')).toHaveAttribute('aria-selected', 'true')
    })
  })

  it('handles natural-language remember intent directly in chat without creating a session, while passing deterministic reminders through', async () => {
    const createSpy = vi.spyOn(api, 'createSession').mockResolvedValue(sessionTailAgy)
    vi.spyOn(api, 'getNoosphereSelf').mockResolvedValue({
      generation: 2,
      revision: 12,
      paused: false,
      stale: false,
      realm_ids: ['realm_work'],
      sources: { realm_work: '工作' },
      facts: [],
      activity: { enabled: true, topics: [], daily_limit: 6, used: 1, moods: 0 },
    })
    const updateSelfSpy = vi.spyOn(api, 'updateNoosphereSelf').mockResolvedValue({
      generation: 2,
      revision: 13,
      paused: false,
      stale: false,
      realm_ids: ['realm_work'],
      sources: { realm_work: '工作' },
      facts: [],
    })

    wrap(
      <NoosphereUnifiedHome
        concierge={{ ...boundConcierge, steward_session_key: '', active_realm_id: 'realm_work' }}
        sessions={[]}
        agents={agents}
      />,
    )

    const textarea = await screen.findByRole('textbox')
    fireEvent.change(textarea, { target: { value: '帮我惦记着下周核对供应商报价' } })
    fireEvent.submit(textarea.closest('form')!)

    await waitFor(() =>
      expect(updateSelfSpy).toHaveBeenCalledWith({
        action: 'remember',
        revision: 12,
        topic: '核对供应商报价',
        hours: 168,
        realm_id: 'realm_work',
      }),
    )
    expect(createSpy).not.toHaveBeenCalled()
    expect(await screen.findByText(/已记下惦记：核对供应商报价/)).toBeInTheDocument()
  })

  it('lets users pick model and effort in fresh Noosphere composer and passes them to createSession', async () => {
    const codexAgent = Object.values(agents).find((a) => a.kind === 'codex')!
    vi.spyOn(api, 'getSessions').mockResolvedValue({ items: [{ ...sessionTailAgy, id: 'probe-1', agent_id: codexAgent.id }] })
    vi.spyOn(api, 'getSessionModels').mockResolvedValue({
      items: [
        { provider: 'magpie', model: 'group/gl-max', label: 'magpie · group/gl-max' },
        { provider: 'magpie', model: 'group/pro', label: 'magpie · group/pro' },
      ],
    })
    const createSpy = vi.spyOn(api, 'createSession').mockResolvedValue({ ...sessionTailAgy, id: 'fresh-new-1', agent_id: codexAgent.id })
    vi.spyOn(api, 'createCommand').mockImplementation(async (payload) => ({
      ...payload,
      state: 'accepted',
      attachments: [],
      created_at: '2026-12-08T02:10:01Z',
      error: null,
    }))

    wrap(
      <NoosphereUnifiedHome
        concierge={{
          ...boundConcierge,
          steward_session_key: '',
          active_realm_id: 'realm_work',
          settings: { ...boundConcierge.settings, bound_agent_id: codexAgent.id },
        }}
        sessions={[]}
        agents={agents}
      />,
    )

    const modelSelect = await screen.findByTestId('nuh-fresh-model-select')
    fireEvent.change(modelSelect, { target: { value: JSON.stringify(['magpie', 'group/gl-max']) } })
    const effortSelect = await screen.findByTestId('nuh-fresh-effort-select')
    fireEvent.change(effortSelect, { target: { value: 'max' } })

    const textarea = await screen.findByRole('textbox')
    fireEvent.change(textarea, { target: { value: '梳理可信空间三层证书结论' } })
    fireEvent.submit(textarea.closest('form')!)

    await waitFor(() =>
      expect(createSpy).toHaveBeenCalledWith(
        expect.objectContaining({
          agent_id: codexAgent.id,
          provider: 'magpie',
          model: 'group/gl-max',
          effort: 'max',
        }),
      ),
    )
  })
})
