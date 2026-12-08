import { MantineProvider } from '@mantine/core'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { act, cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react'
import { MemoryRouter } from 'react-router-dom'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { api, type ConciergeLiveState } from '../../api/client'
import type { Agent, Message, Session } from '../../domain/types'
import { selectMessages, useAstrorderStore } from '../../state/store'
import {
  usePluginSettingsStore,
  WORKSPACE_NOOSPHERE_AVATAR_PLUGIN_ID,
} from '../plugins/pluginSettingsStore'
import { extractPopoutTokenFromPath, loadPopoutPayload } from '../sidecar/popoutWindow'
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

  it('intercepts document opens inside NoosphereUnifiedHome and pops out a standalone window without polluting another session sidecar', async () => {
    const openPopupWindow = vi.fn().mockResolvedValue(undefined)
    ;(window as unknown as { astrorderDesktop?: { openPopupWindow: typeof openPopupWindow } }).astrorderDesktop = {
      openPopupWindow,
    }
    useSidecarStore.setState({
      isOpen: false,
      activeTabId: '',
      tabs: [],
      activeSessionKey: 'agy-wsl:other-session',
      sessionMemories: {},
      popoutHandler: null,
    })

    try {
      const view = wrap(
        <NoosphereUnifiedHome
          sessions={[sessionOldAgy, sessionTailAgy]}
          agents={agents}
          concierge={boundConcierge}
        />,
      )

      expect(await screen.findByText('当前尾会话回复')).toBeInTheDocument()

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

      await waitFor(() => expect(openPopupWindow).toHaveBeenCalledTimes(1))
      const popupReq = openPopupWindow.mock.calls[0][0]
      expect(popupReq.key).toBe('shared-workbench')
      expect(popupReq.title).toBe('对标清单.md')
      expect(popupReq.path).toMatch(/^\/popout\?id=/)

      // Opening a second document reuses the exact same shared multi-tab window key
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
      await waitFor(() => expect(openPopupWindow).toHaveBeenCalledTimes(2))
      expect(openPopupWindow.mock.calls[1][0].key).toBe('shared-workbench')
      expect(openPopupWindow.mock.calls[1][0].title).toBe('README.md')

      const token = extractPopoutTokenFromPath(popupReq.path)
      const saved = loadPopoutPayload(token)
      expect(saved?.tab.title).toBe('对标清单.md')
      expect(saved?.session?.id).toBe(sessionTailAgy.id)

      expect(useSidecarStore.getState().tabs).toHaveLength(0)
      expect(useSidecarStore.getState().isOpen).toBe(false)

      view.unmount()
      expect(useSidecarStore.getState().popoutHandler).toBeNull()
    } finally {
      delete (window as unknown as { astrorderDesktop?: unknown }).astrorderDesktop
      useSidecarStore.getState().setPopoutHandler(null)
    }
  })
})
