import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { MantineProvider } from '@mantine/core'
import { act, cleanup, render, screen, waitFor } from '@testing-library/react'
import { userEvent } from '@testing-library/user-event'
import { MemoryRouter } from 'react-router-dom'
import { afterEach, describe, expect, it, vi } from 'vitest'
import App from './App'
import { extensionRegistry } from '../features/extensions/extensionRegistry'
import { useExtensionStore } from '../features/extensions/extensionStore'
import { usePluginSettingsStore } from '../features/plugins/pluginSettingsStore'
import type { ExtensionPageComponentProps } from '../features/extensions/types'
import { useAstrorderStore } from '../state/store'

const emptyPreferences = { appearance: {}, session_pins: {}, pinned_projects: [], project_order: [] }

function renderApp(initialEntries = ['/']) {
  const queryClient = new QueryClient({ defaultOptions: { queries: { retry: false } } })
  return render(
    <MantineProvider>
      <QueryClientProvider client={queryClient}>
        <MemoryRouter initialEntries={initialEntries}>
          <App />
        </MemoryRouter>
      </QueryClientProvider>
    </MantineProvider>,
  )
}

afterEach(() => { cleanup(); vi.restoreAllMocks(); usePluginSettingsStore.getState().reset(); useExtensionStore.getState().reset(); useAstrorderStore.getState().resetRuntime() })

describe('isolated browser API fixture scope — not production Agent data', () => {
  it('opens a mobile group notification directly in the group conversation', async () => {
    const group = { id: 'group-review', name: '授权复核讨论', members: [], max_hops: 10, coordination: { status: 'complete' }, created_at: '', updated_at: '' }
    vi.spyOn(globalThis, 'fetch').mockImplementation(async (input) => {
      const url = String(input)
      const json = (value: unknown) => new Response(JSON.stringify(value), { status: 200, headers: { 'Content-Type': 'application/json' } })
      if (url.endsWith('/auth/session')) return json({ authenticated: true })
      if (url.endsWith('/bootstrap')) return json({ protocol_version: 1, agents: [], sessions: [], cursor: 0 })
      if (url.endsWith('/preferences')) return json(emptyPreferences)
      if (url.endsWith('/plugins/settings')) return json({ enabled: { 'workspace-groups': true }, configs: {} })
      if (url.endsWith('/bot-groups')) return json({ items: [group], count: 1 })
      if (url.endsWith('/bot-groups/group-review')) return json({ group })
      if (url.endsWith('/bot-groups/group-review/messages')) return json({ items: [{ id: 'group-reply', group_id: group.id, sender_type: 'user', sender_id: 'human', text: '群里的最终回复', mentions: [], hop_count: 0, created_at: '' }], count: 1 })
      return json({ items: [] })
    })
    vi.stubGlobal('WebSocket', class { close() {} })
    renderApp(['/mobile/groups/group-review?view=mobile'])
    expect(await screen.findByText('群里的最终回复', {}, { timeout: 3000 })).toBeInTheDocument()
    expect(screen.getByRole('button', { name: '对话' })).toBeInTheDocument()
    expect(screen.queryByText('还没有可用会话')).not.toBeInTheDocument()
  })
  it('shows the authentication screen for an unauthenticated browser', async () => {
    vi.spyOn(globalThis, 'fetch').mockResolvedValue(
      new Response(JSON.stringify({ authenticated: false }), { status: 200, headers: { 'Content-Type': 'application/json' } }),
    )

    renderApp()

    expect(await screen.findByRole('heading', { name: '登录星序工作台' })).toBeInTheDocument()
    await userEvent.click(screen.getByRole('radio', { name: '口令登录' }))
    expect(screen.getByLabelText('登录口令', { selector: 'input[type="password"]' })).toBeInTheDocument()
    expect(screen.getByRole('button', { name: '立即登录' })).toBeInTheDocument()
    expect(screen.queryByText(/模拟 Agent/)).not.toBeInTheDocument()
    expect(screen.queryByText('建立会话')).not.toBeInTheDocument()
    expect(screen.queryByText('尚无会话')).not.toBeInTheDocument()
  })

  it('renders an authenticated empty workspace without inventing an Agent', async () => {
    vi.spyOn(globalThis, 'fetch').mockImplementation(async (input) => {
      const url = String(input)
      if (url.endsWith('/auth/session')) {
        return new Response(JSON.stringify({ authenticated: true }), { status: 200, headers: { 'Content-Type': 'application/json' } })
      }
      if (url.endsWith('/bootstrap')) {
        return new Response(JSON.stringify({ protocol_version: 1, agents: [], sessions: [], cursor: 0 }), { status: 200, headers: { 'Content-Type': 'application/json' } })
      }
      if (url.endsWith('/preferences')) {
        return new Response(JSON.stringify(emptyPreferences), { status: 200, headers: { 'Content-Type': 'application/json' } })
      }
      return new Response(JSON.stringify({ items: [] }), { status: 200, headers: { 'Content-Type': 'application/json' } })
    })
    vi.stubGlobal('WebSocket', class {
      close() {}
    })

    renderApp()

    expect(await screen.findByRole('button', { name: '一键配置 AI 助手' }, { timeout: 3000 })).toBeInTheDocument()
    await waitFor(() => expect(screen.getByRole('link', { name: /账号/ })).toBeInTheDocument())
    expect(screen.queryByRole('link', { name: /矩阵/ })).not.toBeInTheDocument()
    expect(screen.queryByText('Hermes')).not.toBeInTheDocument()
  })

  it('keeps an authenticated transcript shared with monitor routing and scoped by agent', async () => {
    vi.spyOn(globalThis, 'fetch').mockImplementation(async (input) => {
      const url = String(input)
      const json = (value: unknown) => new Response(JSON.stringify(value), { status: 200, headers: { 'Content-Type': 'application/json' } })
      if (url.endsWith('/auth/session')) return json({ authenticated: true })
      if (url.endsWith('/plugins/settings')) return json({ enabled: { 'workspace-monitor': true }, configs: {} })
      if (url.endsWith('/bootstrap')) {
        return json({
          protocol_version: 1,
          cursor: 4,
          agents: [
            { id: 'agent-a', kind: 'hermes', name: 'Agent A', status: 'ready', capabilities: ['chat', 'events'], limitation: null },
            { id: 'agent-b', kind: 'codex', name: 'Agent B', status: 'ready', capabilities: ['chat', 'events'], limitation: null },
          ],
          sessions: [
            { id: 'shared', agent_id: 'agent-a', title: '会话 A', workspace: '/safe/a', status: 'idle', updated_at: '2026-01-01T00:00:00Z' },
            { id: 'shared', agent_id: 'agent-b', title: '会话 B', workspace: '/safe/b', status: 'running', updated_at: '2026-01-02T00:00:00Z' },
          ],
        })
      }
      if (url.endsWith('/preferences')) return json(emptyPreferences)
      if (url.includes('/messages?') && url.includes('agent_id=agent-b')) {
        return json({ next_cursor: null, items: [{ id: 'message-b', session_id: 'shared', agent_id: 'agent-b', role: 'assistant', kind: 'message', text: '来自 B', attachments: [], created_at: '2026-01-02T00:00:00Z', command_id: null, tool: null }] })
      }
      if (url.includes('/messages?')) {
        return json({ next_cursor: null, items: [{ id: 'message-a', session_id: 'shared', agent_id: 'agent-a', role: 'assistant', kind: 'message', text: '来自 A', attachments: [], created_at: '2026-01-01T00:00:00Z', command_id: null, tool: null }] })
      }
      return json({ items: [] })
    })
    vi.stubGlobal('WebSocket', class {
      close() {}
    })

    renderApp(['/chat/shared?agent_id=agent-b'])

    expect(await screen.findByText('来自 B')).toBeInTheDocument()
    expect(screen.queryByText('来自 A')).not.toBeInTheDocument()
    expect(screen.getByRole('heading', { name: '会话 B', level: 2 })).toBeInTheDocument()
    expect(screen.getByRole('heading', { name: '会话 B', level: 2 }).closest('.chat-heading')).toHaveTextContent('Codex')
    await userEvent.click(screen.getAllByRole('link', { name: /矩阵/ })[0])
    expect(await screen.findByRole('heading', { name: '矩阵' })).toBeInTheDocument()
    expect(screen.getByTestId('monitor-card-agent-b-shared')).toHaveTextContent('会话 B')
    expect(screen.getByRole('link', { name: '会话' })).toHaveAttribute('href', '/chat/shared?agent_id=agent-b')
    await userEvent.click(screen.getByRole('link', { name: '会话' }))
    expect(await screen.findByRole('heading', { name: '会话 B', level: 2 })).toBeInTheDocument()
    expect(await screen.findByText('来自 B')).toBeInTheDocument()
    expect(screen.queryByText('来自 A')).not.toBeInTheDocument()
  })

  it('redirects PC desktop viewport away from /mobile route to desktop workspace', async () => {
    vi.spyOn(globalThis, 'fetch').mockImplementation(async (input) => {
      const url = String(input)
      if (url.endsWith('/auth/session')) {
        return new Response(JSON.stringify({ authenticated: true }), { status: 200, headers: { 'Content-Type': 'application/json' } })
      }
      if (url.endsWith('/bootstrap')) {
        return new Response(JSON.stringify({ protocol_version: 1, agents: [], sessions: [], cursor: 0 }), { status: 200, headers: { 'Content-Type': 'application/json' } })
      }
      if (url.endsWith('/preferences')) {
        return new Response(JSON.stringify(emptyPreferences), { status: 200, headers: { 'Content-Type': 'application/json' } })
      }
      return new Response(JSON.stringify({ items: [] }), { status: 200, headers: { 'Content-Type': 'application/json' } })
    })
    vi.stubGlobal('WebSocket', class {
      close() {}
    })

    renderApp(['/mobile'])

    // On PC wide viewport (default jsdom is desktop), /mobile redirects to /chat
    expect(await screen.findByRole('button', { name: '一键配置 AI 助手' })).toBeInTheDocument()
    await waitFor(() => expect(screen.getAllByRole('link', { name: /账号/ })[0]).toBeInTheDocument())
    expect(screen.queryByRole('heading', { name: '移动工作台' })).not.toBeInTheDocument()
  })

  it('mounts dynamically registered ESM extension pages on /ext-page/:pluginId/:pageId with error isolation', async () => {
    vi.spyOn(globalThis, 'fetch').mockImplementation(async (input) => {
      const url = String(input)
      const json = (value: unknown) => new Response(JSON.stringify(value), { status: 200, headers: { 'Content-Type': 'application/json' } })
      if (url.endsWith('/auth/session')) return json({ authenticated: true })
      if (url.endsWith('/bootstrap')) return json({ protocol_version: 1, agents: [], sessions: [], cursor: 0 })
      if (url.endsWith('/preferences')) return json(emptyPreferences)
      return json({ items: [] })
    })
    vi.stubGlobal('WebSocket', class { close() {} })

    const okPage = extensionRegistry.registerPage({
      pluginId: 'demo-esm',
      id: 'overview',
      title: '扩展总览页',
      navLabel: '总览',
      component: ({ pluginId, pageId, surface }: ExtensionPageComponentProps) => (
        <div data-testid="dynamic-ext-page">{`ESM:${pluginId}/${pageId}/${surface}`}</div>
      ),
      source: 'esm',
    })
    const crashPage = extensionRegistry.registerPage({
      pluginId: 'demo-esm',
      id: 'broken',
      title: '故障扩展页',
      component: () => {
        throw new Error('dynamic page exploded')
      },
      source: 'esm',
    })

    try {
      renderApp(['/ext-page/demo-esm/overview'])
      expect(await screen.findByTestId('dynamic-ext-page', {}, { timeout: 3000 })).toHaveTextContent(
        'ESM:demo-esm/overview/desktop',
      )

      cleanup()
      vi.spyOn(console, 'error').mockImplementation(() => {})
      renderApp(['/ext-page/demo-esm/broken'])
      expect(await screen.findByText('故障扩展页 渲染异常', {}, { timeout: 3000 })).toBeInTheDocument()
      expect(screen.getByText('dynamic page exploded')).toBeInTheDocument()
    } finally {
      okPage.dispose()
      crashPage.dispose()
    }
  })

  it('waits for enabled ESM plugin activation on /ext-page/:pluginId/:pageId without flashing unavailable', async () => {
    vi.spyOn(globalThis, 'fetch').mockImplementation(async (input) => {
      const url = String(input)
      const json = (value: unknown) => new Response(JSON.stringify(value), { status: 200, headers: { 'Content-Type': 'application/json' } })
      if (url.endsWith('/auth/session')) return json({ authenticated: true })
      if (url.endsWith('/bootstrap')) return json({ protocol_version: 1, agents: [], sessions: [], cursor: 0 })
      if (url.endsWith('/preferences')) return json(emptyPreferences)
      if (url.endsWith('/extensions')) {
        return json({
          items: [
            {
              id: 'async-esm',
              name: '异步扩展',
              version: '1.0.0',
              category: 'workspace',
              source: 'official',
              enabled: true,
              permissions_granted: true,
              runtime_state: 'ready',
              backend_type: 'none',
              frontend: { mode: 'esm', entry: 'ui/entry.js' },
            },
          ],
        })
      }
      return json({ items: [] })
    })
    vi.stubGlobal('WebSocket', class { close() {} })

    useExtensionStore.setState({
      hydrated: true,
      items: [
        {
          id: 'async-esm',
          name: '异步扩展',
          version: '1.0.0',
          category: 'workspace',
          source: 'official',
          enabled: true,
          permissions_granted: true,
          runtime_state: 'ready',
          backend_type: 'none',
          frontend: { mode: 'esm', entry: 'ui/entry.js' },
        },
      ],
      esmStates: {
        'async-esm': { status: 'loading', updatedAt: Date.now() },
      },
    })

    const disposables: Array<{ dispose(): void }> = []
    try {
      renderApp(['/ext-page/async-esm/board'])
      await waitFor(() => expect(screen.queryByRole('status', { name: '正在加载工作台…' })).not.toBeInTheDocument())
      expect(screen.queryByText('扩展页面暂不可用')).not.toBeInTheDocument()

      act(() => {
        disposables.push(
          extensionRegistry.registerPage({
            pluginId: 'async-esm',
            id: 'board',
            title: '异步扩展看板',
            component: () => <div data-testid="async-esm-ready">Async ESM Ready</div>,
            source: 'esm',
          }),
        )
        useExtensionStore.getState().setEsmRuntimeState('async-esm', { status: 'loaded', updatedAt: Date.now() })
      })

      expect(await screen.findByTestId('async-esm-ready')).toHaveTextContent('Async ESM Ready')
    } finally {
      for (const d of disposables) d.dispose()
    }
  })

  it('hides DesktopTitleBar and Sidebar in ?embed=1&theme=dark mode while rendering the full plugin page', async () => {
    vi.spyOn(globalThis, 'fetch').mockImplementation(async (input) => {
      const url = String(input)
      const json = (value: unknown) => new Response(JSON.stringify(value), { status: 200, headers: { 'Content-Type': 'application/json' } })
      if (url.endsWith('/auth/session')) return json({ authenticated: true })
      if (url.endsWith('/bootstrap')) return json({ protocol_version: 1, agents: [], sessions: [], cursor: 0 })
      if (url.endsWith('/preferences')) return json(emptyPreferences)
      return json({ items: [] })
    })
    vi.stubGlobal('WebSocket', class { close() {} })

    const pageReg = extensionRegistry.registerPage({
      pluginId: 'im-bridge',
      id: 'imBridge',
      title: '消息通道',
      path: '/im-bridge',
      component: () => <div data-testid="embed-im-bridge-page">Full IM Bridge Plugin UI</div>,
      source: 'esm',
    })

    try {
      const { container } = renderApp(['/im-bridge?embed=1&theme=dark'])
      expect(await screen.findByTestId('embed-im-bridge-page', {}, { timeout: 3000 })).toHaveTextContent(
        'Full IM Bridge Plugin UI',
      )
      expect(container.querySelector('[data-embed-shell="true"]')).not.toBeNull()
      expect(container.querySelector('.desktop-navbar')).toBeNull()
      expect(container.querySelector('.desktop-titlebar')).toBeNull()
      expect(screen.queryByRole('link', { name: /矩阵/ })).not.toBeInTheDocument()
      expect(document.documentElement.classList.contains('is-embed-mode')).toBe(true)
      expect(document.documentElement.getAttribute('data-mantine-color-scheme')).toBe('dark')
    } finally {
      pageReg.dispose()
      document.documentElement.removeAttribute('data-mantine-color-scheme')
    }
  })

  it('mounts /noosphere/voice in shell-less ?embed=1&theme=light mode and supports query-token auth exchange', async () => {
    let authed = false
    vi.spyOn(globalThis, 'fetch').mockImplementation(async (input, init) => {
      const url = String(input)
      const method = (init?.method || 'GET').toUpperCase()
      const json = (value: unknown) => new Response(JSON.stringify(value), { status: 200, headers: { 'Content-Type': 'application/json' } })
      if (url.endsWith('/auth/session') && method === 'POST') {
        const parsed = JSON.parse(String(init?.body || '{}')) as { token?: string }
        if (parsed.token === 'embed-boot-token') {
          authed = true
          return json({ authenticated: true })
        }
        return new Response(JSON.stringify({ detail: 'Invalid authentication token' }), { status: 401 })
      }
      if (url.endsWith('/auth/session')) return json({ authenticated: authed })
      if (url.endsWith('/bootstrap')) return json({ protocol_version: 1, agents: [], sessions: [], cursor: 0 })
      if (url.endsWith('/preferences')) return json(emptyPreferences)
      if (url.includes('/concierge/mobile-state')) {
        return json({
          ok: true,
          active_realm_id: 'realm_work',
          realms: [],
          state: {
            avatar_state: 'idle',
            bound_mode: false,
            settings: { avatar_enabled: true },
            active_jobs: [],
            recent_jobs: [],
            pending_decisions: [],
            briefings: [],
            counts: { active_jobs: 0, pending_decisions: 0, unread_briefings: 0 },
            meeting_silent: false,
            updated_at: '2026-12-29T00:00:00Z',
          },
          preflight_packs: [],
          battle_briefs: [],
          due_decisions: [],
          top_loops: [],
          loop_counts: { owed_to_me: 0, my_commitments: 0, stalled_loops: 0, total: 0 },
          decision_stats: { total_decisions: 0, calibrated_count: 0, pending_due_count: 0, accurate_count: 0, partial_count: 0, regret_count: 0, accuracy_rate: 0, has_real_calibration: false, evolution: [] },
          generated_at: '2026-12-29T00:00:00Z',
        })
      }
      return json({ items: [] })
    })
    vi.stubGlobal('WebSocket', class { close() {} })

    const { container } = renderApp(['/noosphere/voice?embed=1&theme=light&token=embed-boot-token'])
    expect(await screen.findByRole('button', { name: /识海语音球/ }, { timeout: 4000 })).toBeInTheDocument()
    expect(container.querySelector('[data-embed-shell="true"]')).not.toBeNull()
    expect(container.querySelector('.desktop-navbar')).toBeNull()
    expect(document.documentElement.getAttribute('data-mantine-color-scheme')).toBe('light')
  })

  it('mounts /studio, /web-sentinel, and /colab-compute shell-less in ?embed=1 mode', async () => {
    vi.spyOn(globalThis, 'fetch').mockImplementation(async (input) => {
      const url = String(input)
      const json = (value: unknown) => new Response(JSON.stringify(value), { status: 200, headers: { 'Content-Type': 'application/json' } })
      if (url.endsWith('/auth/session')) return json({ authenticated: true })
      if (url.endsWith('/bootstrap')) return json({ protocol_version: 1, agents: [], sessions: [], cursor: 0 })
      if (url.endsWith('/preferences')) return json(emptyPreferences)
      return json({ items: [] })
    })
    vi.stubGlobal('WebSocket', class { close() {} })

    const regs = [
      extensionRegistry.registerPage({
        pluginId: 'web-sentinel',
        id: 'webSentinel',
        title: '网页哨兵',
        path: '/web-sentinel',
        component: () => <div data-testid="embed-sentinel-page">Web Sentinel UI</div>,
        source: 'esm',
      }),
      extensionRegistry.registerPage({
        pluginId: 'colab-compute',
        id: 'colabCompute',
        title: 'Colab 算力台',
        path: '/colab-compute',
        component: () => <div data-testid="embed-colab-page">Colab Compute UI</div>,
        source: 'esm',
      }),
    ]

    try {
      for (const tc of [
        { path: '/web-sentinel?embed=1&theme=light', testId: 'embed-sentinel-page', text: 'Web Sentinel UI' },
        { path: '/colab-compute?embed=1&theme=dark', testId: 'embed-colab-page', text: 'Colab Compute UI' },
      ]) {
        const { container } = renderApp([tc.path])
        expect(await screen.findByTestId(tc.testId, {}, { timeout: 3000 })).toHaveTextContent(tc.text)
        expect(container.querySelector('[data-embed-shell="true"]')).not.toBeNull()
        expect(container.querySelector('.desktop-navbar')).toBeNull()
        expect(container.querySelector('.desktop-titlebar')).toBeNull()
        cleanup()
      }
    } finally {
      for (const r of regs) r.dispose()
      document.documentElement.removeAttribute('data-mantine-color-scheme')
    }
  })

  it('mounts /settings?tab=redaction&embed=1 with only BrowserRedactionPage and zero left settings rail', async () => {
    vi.spyOn(globalThis, 'fetch').mockImplementation(async (input) => {
      const url = String(input)
      const json = (value: unknown) => new Response(JSON.stringify(value), { status: 200, headers: { 'Content-Type': 'application/json' } })
      if (url.endsWith('/auth/session')) return json({ authenticated: true })
      if (url.endsWith('/bootstrap')) return json({ protocol_version: 1, agents: [], sessions: [], cursor: 0 })
      if (url.endsWith('/preferences')) return json(emptyPreferences)
      if (url.includes('/api/v1/browser/redaction/config')) {
        return json({ config_version: 2, enabled: true, scope: 'model_only', render_mode: 'inline', show_banner: false, builtin_rules: {}, custom_terms: [], site_rules: [] })
      }
      if (url.includes('/api/v1/browser/redaction/stats')) {
        return json({ days: 7, summary: { total_redactions: 66, unique_values: 13, total_inspections: 43, hit_inspections: 23, screenshot_replacements: 49, snapshot_replacements: 4, sandbox_replacements: 13, protected_sources: 4 }, daily: [], agents: [], channels: [], domains: [], category_counts: { all: 66, custom: 54, secret: 0, pii: 12, selector: 0 }, events: [], values: [] })
      }
      return json({ items: [] })
    })
    vi.stubGlobal('WebSocket', class { close() {} })

    try {
      const { container } = renderApp(['/settings?tab=redaction&embed=1&theme=dark'])
      expect(await screen.findByText('没让模型看到的', {}, { timeout: 4000 })).toBeInTheDocument()
      expect(await screen.findByText('66')).toBeInTheDocument()
      expect(container.querySelector('[data-embed-settings-pane="redaction"]')).not.toBeNull()
      expect(container.querySelector('.settings-tabs')).toBeNull()
      expect(container.querySelector('.desktop-navbar')).toBeNull()
      expect(container.querySelector('.desktop-titlebar')).toBeNull()
      expect(document.documentElement.getAttribute('data-mantine-color-scheme')).toBe('dark')
    } finally {
      document.documentElement.removeAttribute('data-mantine-color-scheme')
    }
  })

  it('opens OnboardingWizard when clicking 一键配置 AI 助手 inside ?embed=1 shell', async () => {
    vi.spyOn(globalThis, 'fetch').mockImplementation(async (input) => {
      const url = String(input)
      const json = (value: unknown) => new Response(JSON.stringify(value), { status: 200, headers: { 'Content-Type': 'application/json' } })
      if (url.endsWith('/auth/session')) return json({ authenticated: true })
      if (url.endsWith('/bootstrap')) return json({ protocol_version: 1, agents: [], sessions: [], cursor: 0 })
      if (url.endsWith('/preferences')) return json(emptyPreferences)
      if (url.includes('/api/v1/toolchain/status')) return json({ environment_id: 'local', target_kind: 'local', target_name: '本机', os: 'windows', items: [] })
      return json({ items: [] })
    })
    vi.stubGlobal('WebSocket', class { close() {} })

    renderApp(['/?embed=1'])
    const btn = await screen.findByRole('button', { name: '一键配置 AI 助手' }, { timeout: 3000 })
    await userEvent.click(btn)
    expect(await screen.findByText(/欢迎使用星序/, {}, { timeout: 4000 })).toBeInTheDocument()
  })

  it('forwards astrorder:open-settings and cross-module astrorder:navigate to parent in ?embed=1 without nesting React Chat', async () => {
    vi.spyOn(globalThis, 'fetch').mockImplementation(async (input) => {
      const url = String(input)
      const json = (value: unknown) => new Response(JSON.stringify(value), { status: 200, headers: { 'Content-Type': 'application/json' } })
      if (url.endsWith('/auth/session')) return json({ authenticated: true })
      if (url.endsWith('/bootstrap')) return json({ protocol_version: 1, agents: [], sessions: [], cursor: 0 })
      if (url.endsWith('/preferences')) return json(emptyPreferences)
      return json({ items: [] })
    })
    vi.stubGlobal('WebSocket', class { close() {} })

    const postMessage = vi.fn()
    vi.spyOn(window, 'parent', 'get').mockReturnValue({ postMessage } as unknown as Window)

    const reg = extensionRegistry.registerPage({
      pluginId: 'web-sentinel',
      id: 'webSentinel',
      title: '网页哨兵',
      path: '/web-sentinel',
      component: () => <div data-testid="embed-bridge-sentinel">Embed Sentinel Host Test</div>,
      source: 'esm',
    })

    try {
      renderApp(['/web-sentinel?embed=1&theme=light'])
      expect(await screen.findByTestId('embed-bridge-sentinel', {}, { timeout: 3000 })).toBeInTheDocument()

      act(() => {
        window.dispatchEvent(new CustomEvent('astrorder:open-settings', { detail: { tab: 'plugins', pluginId: 'web-sentinel' } }))
        window.dispatchEvent(new CustomEvent('astrorder:navigate', { detail: { to: '/chat/sess-77?agent_id=codex' } }))
      })

      expect(postMessage).toHaveBeenCalledWith(
        { type: 'astrorder:open-settings', tab: 'plugins', pluginId: 'web-sentinel' },
        window.location.origin,
      )
      expect(postMessage).toHaveBeenCalledWith(
        { type: 'astrorder:navigate', path: '/chat/sess-77?agent_id=codex', to: '/chat/sess-77?agent_id=codex' },
        window.location.origin,
      )
      // Must remain on the embedded plugin view rather than nesting legacy React ChatPage inside the iframe.
      expect(screen.getByTestId('embed-bridge-sentinel')).toBeInTheDocument()
      expect(screen.queryByRole('button', { name: '一键配置 AI 助手' })).not.toBeInTheDocument()
    } finally {
      reg.dispose()
      document.documentElement.removeAttribute('data-mantine-color-scheme')
    }
  })
})
