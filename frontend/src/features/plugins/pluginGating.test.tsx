import { existsSync, readFileSync, readdirSync } from 'node:fs'
import { resolve } from 'node:path'
import { afterEach, describe, expect, it, vi } from 'vitest'
import { cleanup, fireEvent, render, screen } from '@testing-library/react'
import { MantineProvider } from '@mantine/core'
import { MemoryRouter } from 'react-router-dom'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { Sidebar } from '../../components/Sidebar'
import { SessionToolsMenu } from '../chat/SessionToolsMenu'
import { SidecarHost } from '../sidecar/SidecarHost'
import { ModelGatewaySettingsPage } from '../services/ModelGatewaySettingsPage'
import {
  BLACKBOARD_VIEWER_PLUGIN_ID,
  BROWSER_VIEWER_PLUGIN_ID,
  COMMAND_COMPRESSION_PLUGIN_ID,
  MEMORY_VIEWER_PLUGIN_ID,
  WORKSPACE_AGENT_ACCOUNTS_PLUGIN_ID,
  WORKSPACE_ANALYTICS_GATEWAY_PLUGIN_ID,
  WORKSPACE_BACKUPS_PLUGIN_ID,
  WORKSPACE_GROUPS_PLUGIN_ID,
  WORKSPACE_MONITOR_PLUGIN_ID,
  WORKSPACE_NOOSPHERE_AVATAR_PLUGIN_ID,
  WORKSPACE_NOOSPHERE_PLUGIN_ID,
  XTERM_VIEWER_PLUGIN_ID,
} from './builtinPlugins'
import { DEFAULT_DISABLED_PLUGIN_IDS, usePluginSettingsStore } from './pluginSettingsStore'
import { artifactViewerRegistry } from '../sidecar/registry'
import { useSidecarStore } from '../sidecar/sidecarStore'
import { createEsmPluginLoader } from '../extensions/esmPluginLoader'
import type { AstrorderPluginContext } from '../extensions/pluginSdk'
import { useExtensionStore } from '../extensions/extensionStore'
import { api } from '../../api/client'
import type { PluginView } from '../../api/extensions'
import type { ArtifactRef } from '../../domain/artifact'
import type { Session } from '../../domain/types'

const sampleSession: Session = {
  id: 'sess-1',
  agent_id: 'codex-1',
  title: 'Test Session',
  workspace: '/workspace/demo',
  status: 'idle',
  updated_at: '2026-11-24T00:00:00Z',
}

afterEach(() => {
  cleanup()
  vi.restoreAllMocks()
  document.querySelectorAll('link[data-astrorder-ext-css]').forEach((el) => el.remove())
  usePluginSettingsStore.getState().reset()
  useExtensionStore.getState().reset()
  artifactViewerRegistry.unregister('three-viewer')
  useSidecarStore.setState({ tabs: [], mountedTabs: {}, activeTabId: '', activeSessionKey: '' })
})

describe('Plugin gating across Sidecar, SessionToolsMenu, and ModelGatewaySettingsPage', () => {
  it('hides disabled Sidecar plugins from SidecarWelcomeMenu', () => {
    usePluginSettingsStore.setState({
      enabledPlugins: {
        [BLACKBOARD_VIEWER_PLUGIN_ID]: true,
        [BROWSER_VIEWER_PLUGIN_ID]: false,
        [XTERM_VIEWER_PLUGIN_ID]: false,
        [MEMORY_VIEWER_PLUGIN_ID]: false,
      },
      hydrated: true,
    })

    render(
      <MantineProvider>
        <SidecarHost
          session={sampleSession}
          commands={[]}
          messages={[]}
          approvals={[]}
          onApproval={vi.fn()}
          onCloseSidecar={vi.fn()}
        />
      </MantineProvider>,
    )

    expect(screen.getByText('文件')).toBeInTheDocument()
    expect(screen.getByText('黑板')).toBeInTheDocument()
    expect(screen.queryByText('浏览器')).toBeNull()
    expect(screen.queryByText('终端')).toBeNull()
    expect(screen.queryByText('知识记忆')).toBeNull()
  })

  it('hides SessionToolsMenu when both memory and blackboard plugins are disabled', () => {
    usePluginSettingsStore.setState({
      enabledPlugins: {
        [MEMORY_VIEWER_PLUGIN_ID]: false,
        [BLACKBOARD_VIEWER_PLUGIN_ID]: false,
      },
      hydrated: true,
    })

    render(
      <MantineProvider>
        <SessionToolsMenu session={sampleSession} />
      </MantineProvider>,
    )

    expect(screen.queryByRole('button', { name: '更多会话工具' })).toBeNull()
  })

  it('gates BrowserEngine and UsageGateway cards in ModelGatewaySettingsPage by plugin state', async () => {
    vi.spyOn(api, 'getAiProviders').mockResolvedValue({
      providers: [],
      default_provider_id: '',
      default_model: '',
      default_reasoning: 'low',
      effective_configured: false,
    })
    vi.spyOn(api, 'getSystemOneConfig').mockResolvedValue({
      mode: 'official',
      model: '',
      configured: false,
      masked_key: '',
      gateway_configured: false,
      gateway_type: 'opencodex',
      gateway_url: '',
    })

    usePluginSettingsStore.setState({
      enabledPlugins: {
        [WORKSPACE_ANALYTICS_GATEWAY_PLUGIN_ID]: false,
        [BROWSER_VIEWER_PLUGIN_ID]: false,
      },
      hydrated: true,
    })

    const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } })
    render(
      <QueryClientProvider client={qc}>
        <MemoryRouter>
          <MantineProvider>
            <ModelGatewaySettingsPage />
          </MantineProvider>
        </MemoryRouter>
      </QueryClientProvider>,
    )

    expect(screen.getByRole('heading', { name: 'AI 供应商' })).toBeInTheDocument()
    expect(screen.getByText('默认通用模型')).toBeInTheDocument()
    expect(screen.getByText('语义检索向量模型（Embedding）')).toBeInTheDocument()
    expect(screen.getByText('决策模型服务')).toBeInTheDocument()
    expect(screen.queryByText('LLM 网关与模型同步')).toBeNull()
    expect(screen.queryByText('OpenViking 记忆与知识库网关')).toBeNull()
    expect(screen.queryByText('浏览器自动任务')).toBeNull()
  })

  it('saves and tests Embedding model config in AiProvidersSettingsSection', async () => {
    const baseCfg = {
      providers: [
        {
          id: 'prov_magpie',
          name: 'Magpie 网关',
          protocol: 'openai' as const,
          vendor: 'magpie',
          base_url: 'https://magpie.internal/v1',
          api_key_set: true,
          masked_key: 'sk-****1234',
          models: ['gpt-4.1', 'group/eb'],
          enabled: true,
          sensitive_safe: true,
        },
      ],
      default_provider_id: 'prov_magpie',
      default_model: 'gpt-4.1',
      default_reasoning: 'low',
      effective_configured: true,
      effective_model: 'gpt-4.1',
      effective_provider_name: 'Magpie 网关',
      embedding_provider_id: 'prov_magpie',
      embedding_model: 'group/eb',
      effective_embedding_configured: true,
      effective_embedding_model: 'group/eb',
      effective_embedding_provider_name: 'Magpie 网关',
    }
    vi.spyOn(api, 'getAiProviders').mockResolvedValue(baseCfg)
    vi.spyOn(api, 'getSystemOneConfig').mockResolvedValue({
      mode: 'official',
      model: '',
      configured: false,
      masked_key: '',
      gateway_configured: false,
      gateway_type: 'opencodex',
      gateway_url: '',
    })
    const saveEmbedSpy = vi.spyOn(api, 'setEmbeddingAiProvider').mockResolvedValue(baseCfg)
    const testEmbedSpy = vi.spyOn(api, 'testEmbeddingAiProvider').mockResolvedValue({
      ok: true,
      provider_id: 'prov_magpie',
      provider_name: 'Magpie 网关',
      model: 'group/eb',
      dims: 1024,
      latency_ms: 48,
    })

    usePluginSettingsStore.setState({
      enabledPlugins: {
        [WORKSPACE_ANALYTICS_GATEWAY_PLUGIN_ID]: false,
        [BROWSER_VIEWER_PLUGIN_ID]: false,
      },
      hydrated: true,
    })

    const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } })
    render(
      <QueryClientProvider client={qc}>
        <MemoryRouter>
          <MantineProvider>
            <ModelGatewaySettingsPage />
          </MantineProvider>
        </MemoryRouter>
      </QueryClientProvider>,
    )

    expect(await screen.findByText('Magpie 网关 · group/eb')).toBeInTheDocument()
    fireEvent.click(screen.getByRole('button', { name: '测试向量' }))
    expect(await screen.findByText(/连通正常 · group\/eb · 1024 维 · 48ms/)).toBeInTheDocument()
    expect(testEmbedSpy).toHaveBeenCalledWith({ provider_id: 'prov_magpie', model: 'group/eb' })

    fireEvent.click(screen.getByRole('button', { name: '保存向量设置' }))
    await vi.waitFor(() => {
      expect(saveEmbedSpy).toHaveBeenCalledWith({ provider_id: 'prov_magpie', model: 'group/eb' })
    })
  })

  it('hides disabled workspace nav modules, command-compression settings tab, and stops todayUsage polling in Sidebar', async () => {
    const usageSpy = vi.spyOn(api, 'getAnalyticsUsage')
    usePluginSettingsStore.setState({
      enabledPlugins: {
        [WORKSPACE_GROUPS_PLUGIN_ID]: false,
        [WORKSPACE_MONITOR_PLUGIN_ID]: false,
        [WORKSPACE_ANALYTICS_GATEWAY_PLUGIN_ID]: false,
        [WORKSPACE_BACKUPS_PLUGIN_ID]: false,
        [WORKSPACE_AGENT_ACCOUNTS_PLUGIN_ID]: false,
        [WORKSPACE_NOOSPHERE_PLUGIN_ID]: false,
        [COMMAND_COMPRESSION_PLUGIN_ID]: false,
      },
      hydrated: true,
    })

    const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } })
    render(
      <QueryClientProvider client={qc}>
        <MemoryRouter>
          <MantineProvider>
            <Sidebar sessions={[]} agents={{}} projects={[]} onSelectSession={vi.fn()} />
          </MantineProvider>
        </MemoryRouter>
      </QueryClientProvider>,
    )

    expect(screen.getByRole('link', { name: '会话' })).toBeInTheDocument()
    expect(screen.getByRole('link', { name: '待办' })).toBeInTheDocument()
    expect(screen.queryByRole('link', { name: '识海' })).toBeNull()
    expect(screen.queryByRole('link', { name: '群聊' })).toBeNull()
    expect(screen.queryByRole('link', { name: '矩阵' })).toBeNull()
    expect(screen.queryByRole('link', { name: '统计' })).toBeNull()
    expect(screen.queryByRole('link', { name: '备份' })).toBeNull()
    expect(screen.queryByRole('link', { name: '账号' })).toBeNull()
    expect(usageSpy).not.toHaveBeenCalled()

    // Opening Settings modal hides the "命令输出压缩" (RTK) tab when disabled
    fireEvent.click(screen.getByRole('button', { name: '打开设置' }))
    expect(await screen.findByRole('tab', { name: '功能与插件' }, { timeout: 3000 })).toBeInTheDocument()
    expect(screen.queryByRole('tab', { name: '命令输出压缩' })).toBeNull()
    expect(screen.queryByRole('tab', { name: 'RTK' })).toBeNull()
  })

  it('gates official ESM Sidecar viewers dynamically via hot load and unload', async () => {
    const modelArtifact: ArtifactRef = {
      id: 'file:demo.glb',
      name: 'demo.glb',
      kind: 'workspace_file',
      mediaType: 'model/gltf-binary',
      readUrl: '/api/v1/files/raw?path=demo.glb',
      writable: false,
      sessionId: sampleSession.id,
      agentId: sampleSession.agent_id,
    }
    const threePlugin: PluginView = {
      id: 'three-viewer',
      name: '3D 模型/CAD 预览',
      version: '1.0.0',
      category: 'media',
      source: 'official',
      enabled: false,
      permissions: [],
      granted_permissions: [],
      pending_permissions: [],
      permissions_granted: true,
      runtime_state: 'stopped',
      backend_type: 'none',
      default_enabled: false,
      content_digest: 'gate-v1',
      frontend: { mode: 'esm', entry: 'ui/entry.js', styles: ['ui/entry.css'], sdk_version: '^1.0' },
    }
    const importer = vi.fn(async () => ({
      activate(ctx: AstrorderPluginContext) {
        ctx.registerViewer({
          id: 'three-viewer',
          title: '3D 模型/CAD 预览',
          extensions: ['.glb', '.stl'],
          component: () => null,
        })
      },
    }))

    const loader = createEsmPluginLoader({ importer })

    // Disabled -> zero load & extension not supported
    await loader.syncLoadedPlugins([threePlugin])
    expect(importer).not.toHaveBeenCalled()
    expect(artifactViewerRegistry.isSupportedExtension('demo.glb')).toBe(false)
    expect(artifactViewerRegistry.findViewer(modelArtifact)).toBeNull()

    // Enabled -> hot loads and becomes discoverable immediately
    await loader.syncLoadedPlugins([{ ...threePlugin, enabled: true }])
    expect(importer).toHaveBeenCalledTimes(1)
    expect(artifactViewerRegistry.isSupportedExtension('demo.glb')).toBe(true)
    expect(artifactViewerRegistry.findViewer(modelArtifact)?.id).toBe('three-viewer')

    // Disabled again -> immediately unregistered from Sidecar registry
    await loader.syncLoadedPlugins([{ ...threePlugin, enabled: false }])
    expect(artifactViewerRegistry.isSupportedExtension('demo.glb')).toBe(false)
    expect(artifactViewerRegistry.findViewer(modelArtifact)).toBeNull()
  })

  it('enforces curated fresh-install plugin defaults (core ON, opt-in modules OFF)', () => {
    const store = usePluginSettingsStore.getState()
    for (const coreOn of [
      'agent-antigravity',
      'agent-codex',
      'agent-hermes',
      'agent-grok',
      'workspace-meetings',
      'workspace-agent-accounts',
      'im-bridge',
      'web-sentinel',
      'command-compression',
      'code-checkpoints',
      'sidebar-integrations',
      'drawio-viewer',
      'filetree-viewer',
      'monaco-viewer',
      'pdf-viewer',
      'docx-viewer',
      'sheet-viewer',
      'pptx-viewer',
      'html-viewer',
      'image-viewer',
      'video-viewer',
      'audio-viewer',
    ]) {
      expect(store.isPluginEnabled(coreOn), `${coreOn} should default ON`).toBe(true)
    }
    for (const optInOff of [
      WORKSPACE_NOOSPHERE_PLUGIN_ID,
      WORKSPACE_NOOSPHERE_AVATAR_PLUGIN_ID,
      'workspace-digest',
      'workspace-groups',
      'workspace-collab-stage',
      'workspace-monitor',
      'workspace-analytics-gateway',
      'workspace-backups',
      'workspace-learning-radar',
      'wechat-mp-secret',
      'excalidraw-viewer',
      'three-viewer',
      'bastion-ssh',
      'colab-compute',
      'dbx-viewer',
      'gitlab-ci-viewer',
      'desktop-control',
      'workflow-git-worktree',
      'voice-input',
      'voice-tts',
      'mermaid-viewer',
      'diff-viewer',
      'git-diff-viewer',
      'git-worktrees-viewer',
      'xterm-viewer',
      'blackboard-viewer',
      'memory-viewer',
      'agent-graph-viewer',
      'browser-mirror-viewer',
      'web-ai-viewer',
      'sidecar-chat-viewer',
    ]) {
      expect(store.isPluginEnabled(optInOff), `${optInOff} should default OFF`).toBe(false)
    }

    vi.spyOn(api, 'updatePluginSettings').mockResolvedValue({
      enabled: { [WORKSPACE_NOOSPHERE_AVATAR_PLUGIN_ID]: true },
      configs: {},
    })
    store.togglePlugin(WORKSPACE_NOOSPHERE_AVATAR_PLUGIN_ID)
    expect(usePluginSettingsStore.getState().isPluginEnabled(WORKSPACE_NOOSPHERE_AVATAR_PLUGIN_ID)).toBe(true)
  })

  it('keeps curated-v2 DEFAULT_DISABLED_PLUGIN_IDS (31 items) 100% aligned across React, Go backend, MyGo, and official manifests', () => {
    const repoRoot = resolve(process.cwd(), '..')

    const parseGoDefaultDisabled = (relPath: string): Set<string> => {
      const src = readFileSync(resolve(repoRoot, relPath), 'utf8')
      const match = src.match(/DefaultDisabledPluginIDs\s*=\s*map\[string\]bool\{([\s\S]*?)\}/)
      expect(match, `DefaultDisabledPluginIDs map missing in ${relPath}`).toBeTruthy()
      const ids = new Set<string>()
      for (const m of match![1].matchAll(/"([^"]+)"\s*:\s*true/g)) {
        ids.add(m[1])
      }
      return ids
    }

    const goSet = parseGoDefaultDisabled('app-server-go/internal/store/plugin_settings.go')
    const mygoSet = parseGoDefaultDisabled('astrorder-mygo/internal/state/m2_nav.go')

    // Explicitly verify the 2 Noosphere opt-in IDs and exact 31-item cardinality across all 3 ends
    expect(DEFAULT_DISABLED_PLUGIN_IDS.has(WORKSPACE_NOOSPHERE_PLUGIN_ID)).toBe(true)
    expect(DEFAULT_DISABLED_PLUGIN_IDS.has(WORKSPACE_NOOSPHERE_AVATAR_PLUGIN_ID)).toBe(true)
    expect(DEFAULT_DISABLED_PLUGIN_IDS.size).toBe(31)
    expect(Array.from(DEFAULT_DISABLED_PLUGIN_IDS).sort()).toEqual(Array.from(goSet).sort())
    expect(Array.from(mygoSet).sort()).toEqual(Array.from(goSet).sort())

    // Every official manifest with default_enabled: false must be in DEFAULT_DISABLED_PLUGIN_IDS,
    // and none with default_enabled: true may appear in it.
    const officialDir = resolve(repoRoot, 'plugins/official')
    let checkedOfficial = 0
    for (const dir of readdirSync(officialDir)) {
      const manifestPath = resolve(officialDir, dir, 'plugin.json')
      if (!existsSync(manifestPath)) continue
      checkedOfficial++
      const manifest = JSON.parse(readFileSync(manifestPath, 'utf8')) as {
        id: string
        default_enabled?: boolean
      }
      if (manifest.default_enabled === false) {
        expect(
          DEFAULT_DISABLED_PLUGIN_IDS.has(manifest.id),
          `official manifest ${manifest.id} has default_enabled=false but is missing from DEFAULT_DISABLED_PLUGIN_IDS`,
        ).toBe(true)
      } else {
        expect(
          DEFAULT_DISABLED_PLUGIN_IDS.has(manifest.id),
          `official manifest ${manifest.id} has default_enabled!=false but appears in DEFAULT_DISABLED_PLUGIN_IDS`,
        ).toBe(false)
      }
    }
    expect(checkedOfficial).toBeGreaterThanOrEqual(21)
  })
})
