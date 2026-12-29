import { Component, Suspense, lazy, useCallback, useEffect, useRef, useState, type ReactNode } from 'react'
import { Button, Center, Group, Loader, Paper, SegmentedControl, Stack, Tabs, Text } from '@mantine/core'
import {
  IconArrowLeft,
  IconChevronRight,
  IconShieldLock,
} from '@tabler/icons-react'
import { useLocation, useNavigate, useSearchParams } from 'react-router-dom'
import { applyQueryParamPatch } from '../../hooks/useRouteQuerySync'
import {
  ActivityHeartbeatIcon,
  ApprovalStrictIcon,
  ChartLineUpIcon,
  CpuIcon,
  DesktopIcon,
  GlobeHemisphereWestIcon,
  InfoIcon,
  KeyboardIcon,
  LightningIcon,
  PlugConnectedIcon,
  PuzzlePieceIcon,
  SlidersHorizontalIcon,
} from '../../components/workbenchIcons'
import { SettingsDrawerScope } from '../../components/SettingsDrawer'
import '../../components/settings.css'
import { FirstLaunchProfileModal } from '../office/FirstLaunchProfileModal'
import { useIsOfficeProfile } from '../office/appProfile'
import { normalizeSettingsTab } from './settingsTabs'

export { normalizeSettingsTab }
import {
  COMMAND_COMPRESSION_PLUGIN_ID,
  SIDEBAR_INTEGRATIONS_PLUGIN_ID,
} from '../plugins/builtinPlugins'
import { usePluginSettingsStore } from '../plugins/pluginSettingsStore'
import { useIntegrationsStore } from '../integrations/integrationStore'
import { useExtensionStore } from '../extensions/extensionStore'
import {
  PENDING_PLUGIN_CONFIG_SESSION_KEY,
  type OpenPluginConfigEventDetail,
} from '../extensions/types'
import {
  SettingsModeContext,
  isAdvancedSettingsTab,
  readStoredSettingsMode,
  writeStoredSettingsMode,
  type SettingsMode,
} from './settingsMode'

const GeneralSettingsPage = lazy(() => import('./GeneralSettingsPage').then((m) => ({ default: m.GeneralSettingsPage })))
const AgentsPage = lazy(() => import('../agents/AgentsPage').then((m) => ({ default: m.AgentsPage })))
const ModelGatewaySettingsPage = lazy(() => import('../services/ModelGatewaySettingsPage').then((m) => ({ default: m.ModelGatewaySettingsPage })))
const CapabilitiesSettingsCard = lazy(() => import('../services/CapabilitiesSettingsCard').then((m) => ({ default: m.CapabilitiesSettingsCard })))
const RtkSettingsPage = lazy(() => import('../rtk/RtkSettingsPage').then((m) => ({ default: m.RtkSettingsPage })))
const NetworkSettingsPage = lazy(() => import('../network/NetworkSettingsPage').then((m) => ({ default: m.NetworkSettingsPage })))
const ShortcutSettingsPage = lazy(() => import('../shortcuts/ShortcutSettingsPage').then((m) => ({ default: m.ShortcutSettingsPage })))
const IntegrationsSettingsPage = lazy(() => import('../integrations/IntegrationsSettingsPage').then((m) => ({ default: m.IntegrationsSettingsPage })))
const SecretsSettingsPage = lazy(() => import('../secrets/SecretsSettingsPage').then((m) => ({ default: m.SecretsSettingsPage })))
const BrowserRedactionPage = lazy(() => import('../redaction/BrowserRedactionPage').then((m) => ({ default: m.BrowserRedactionPage })))
const PluginsPage = lazy(() => import('../plugins/PluginsPage').then((m) => ({ default: m.PluginsPage })))
const PerfTelemetryPanel = lazy(() => import('./PerfTelemetryPanel').then((m) => ({ default: m.PerfTelemetryPanel })))
const AboutSettingsPage = lazy(() => import('./AboutSettingsPage').then((m) => ({ default: m.AboutSettingsPage })))

function forwardPluginConfigOpen(pluginId?: string | null): void {
  const clean = pluginId?.trim()
  if (!clean) return
  try {
    sessionStorage.setItem(PENDING_PLUGIN_CONFIG_SESSION_KEY, clean)
  } catch {
    // ignore storage errors in restricted contexts
  }
  window.dispatchEvent(
    new CustomEvent<OpenPluginConfigEventDetail>('astrorder:open-plugin-config', {
      detail: { pluginId: clean },
    }),
  )
}

export function SettingsWorkbench({
  tab,
  pluginId,
  onTabChange,
  onBackToMain,
  mobile = false,
}: {
  tab: string
  pluginId?: string
  onTabChange: (tab: string) => void
  onBackToMain?: () => void
  mobile?: boolean
}) {
  const normalizedTab = normalizeSettingsTab(tab)
  const navListRef = useRef<HTMLDivElement>(null)
  const isOfficeProfile = useIsOfficeProfile()
  const integrationsPluginEnabled = usePluginSettingsStore((s) => s.isPluginEnabled(SIDEBAR_INTEGRATIONS_PLUGIN_ID))
  const commandCompressionEnabled = usePluginSettingsStore((s) => s.isPluginEnabled(COMMAND_COMPRESSION_PLUGIN_ID))

  const [mode, setModeState] = useState<SettingsMode>(() =>
    !isOfficeProfile && isAdvancedSettingsTab(normalizedTab) ? 'advanced' : readStoredSettingsMode(),
  )

  const effectiveMode: SettingsMode = isOfficeProfile ? 'basic' : mode
  const effectiveTab = isOfficeProfile && isAdvancedSettingsTab(normalizedTab) ? 'general' : normalizedTab

  const setMode = useCallback(
    (next: SettingsMode) => {
      if (isOfficeProfile) {
        setModeState('basic')
        writeStoredSettingsMode('basic')
        if (isAdvancedSettingsTab(normalizedTab)) {
          onTabChange('general')
        }
        return
      }
      setModeState(next)
      writeStoredSettingsMode(next)
      if (next === 'basic' && isAdvancedSettingsTab(normalizedTab)) {
        onTabChange('general')
      }
    },
    [isOfficeProfile, normalizedTab, onTabChange],
  )

  // Converge settings mode & active tab when global Office Profile is active.
  useEffect(() => {
    if (isOfficeProfile) {
      if (mode !== 'basic') {
        setModeState('basic')
        writeStoredSettingsMode('basic')
      }
      if (isAdvancedSettingsTab(normalizedTab)) {
        onTabChange('general')
      }
      return
    }
    // Deep-linking to any advanced tab in developer profile automatically opens Advanced mode.
    if (isAdvancedSettingsTab(normalizedTab) && mode !== 'advanced') {
      setModeState('advanced')
      writeStoredSettingsMode('advanced')
    }
  }, [isOfficeProfile, normalizedTab, mode, onTabChange])

  useEffect(() => {
    if (pluginId && effectiveTab === 'plugins') {
      forwardPluginConfigOpen(pluginId)
    }
  }, [pluginId, effectiveTab])

  useEffect(() => {
    const onOpenSettings = (event: Event) => {
      const detail = (event as CustomEvent<{ tab?: string; pluginId?: string }>).detail
      if (detail?.pluginId) {
        if (detail.tab) {
          onTabChange(normalizeSettingsTab(detail.tab))
        } else {
          onTabChange('plugins')
        }
        forwardPluginConfigOpen(detail.pluginId)
      } else if (detail?.tab) {
        onTabChange(normalizeSettingsTab(detail.tab))
      }
    }
    window.addEventListener('astrorder:open-settings', onOpenSettings)
    return () => window.removeEventListener('astrorder:open-settings', onOpenSettings)
  }, [onTabChange])

  useEffect(() => {
    if (!integrationsPluginEnabled && effectiveTab === 'integrations') {
      onTabChange('plugins')
    }
    if (!commandCompressionEnabled && effectiveTab === 'rtk') {
      onTabChange('plugins')
    }
  }, [commandCompressionEnabled, integrationsPluginEnabled, onTabChange, effectiveTab])

  useEffect(() => {
    const activeEl = navListRef.current?.querySelector<HTMLElement>('[data-active="true"]')
    activeEl?.scrollIntoView?.({ block: 'nearest', inline: 'nearest' })
  }, [effectiveTab])

  const showAdvanced = !isOfficeProfile && effectiveMode === 'advanced'
  const advancedTabCount = commandCompressionEnabled ? 4 : 3

  return (
    <SettingsModeContext.Provider value={{ mode: effectiveMode, setMode, officeLocked: isOfficeProfile, managedByWorkbench: true }}>
      <Suspense fallback={<Center style={{ flex: 1 }}><Loader size="sm" color="var(--st-muted)" /></Center>}>
        <Tabs
          value={effectiveTab}
          onChange={(value) => value && onTabChange(value)}
          orientation={mobile ? 'horizontal' : 'vertical'}
          keepMounted={false}
          className={`settings-tabs settings-workbench${mobile ? ' is-mobile' : ''}`}
          data-mobile={mobile ? 'true' : undefined}
        >
          <Tabs.List ref={navListRef} className="settings-nav-list">
            {onBackToMain && (
              <button type="button" className="settings-back-btn" onClick={onBackToMain}>
                <IconArrowLeft size={14} aria-hidden="true" />
                <span>返回主窗口</span>
              </button>
            )}

            {!isOfficeProfile && (
              <div className="settings-mode-switcher">
                <SegmentedControl
                  fullWidth
                  size="xs"
                  aria-label="设置模式"
                  value={effectiveMode}
                  onChange={(val) => setMode(val === 'advanced' ? 'advanced' : 'basic')}
                  data={[
                    { value: 'basic', label: '一般配置' },
                    { value: 'advanced', label: '高级配置' },
                  ]}
                />
              </div>
            )}

            <Tabs.Tab value="general" leftSection={<SlidersHorizontalIcon size={18} />}>
              常规与外观
            </Tabs.Tab>
            <Tabs.Tab value="models" leftSection={<CpuIcon size={18} />}>
              AI 供应商
            </Tabs.Tab>
            <Tabs.Tab value="secrets" leftSection={<ApprovalStrictIcon size={18} />}>
              密钥管理
            </Tabs.Tab>
            <Tabs.Tab value="redaction" leftSection={<IconShieldLock size={18} />}>
              隐私脱敏
            </Tabs.Tab>
            {integrationsPluginEnabled && (
              <Tabs.Tab value="integrations" leftSection={<PlugConnectedIcon size={18} />}>
                {isOfficeProfile ? '常用网站' : '常用集成'}
              </Tabs.Tab>
            )}
            <Tabs.Tab value="shortcuts" leftSection={<KeyboardIcon size={18} />}>
              快捷键
            </Tabs.Tab>
            <Tabs.Tab value="plugins" leftSection={<PuzzlePieceIcon size={18} />}>
              {isOfficeProfile ? '功能开关' : '功能与插件'}
            </Tabs.Tab>
            <Tabs.Tab value="diagnostics" leftSection={<ActivityHeartbeatIcon size={18} />}>
              诊断与性能
            </Tabs.Tab>
            <Tabs.Tab value="about" leftSection={<InfoIcon size={18} />}>
              关于与更新
            </Tabs.Tab>

            {!isOfficeProfile && (showAdvanced ? (
              <>
                <div className="settings-nav-group-divider" aria-hidden="true" />
                <div className="settings-nav-group-label">高级与开发配置</div>
                <Tabs.Tab value="connections" leftSection={<DesktopIcon size={18} />}>
                  环境与 Agent 连接
                </Tabs.Tab>
                <Tabs.Tab value="skills" leftSection={<LightningIcon size={18} />}>
                  能力中心
                </Tabs.Tab>
                {commandCompressionEnabled && (
                  <Tabs.Tab value="rtk" leftSection={<ChartLineUpIcon size={18} />}>
                    命令输出压缩
                  </Tabs.Tab>
                )}
                <Tabs.Tab value="network" leftSection={<GlobeHemisphereWestIcon size={18} />}>
                  网络与远程访问
                </Tabs.Tab>
              </>
            ) : (
              <button
                type="button"
                className="settings-expand-advanced-btn"
                onClick={() => setMode('advanced')}
              >
                <span>展开高级与开发配置 ({advancedTabCount})</span>
                <IconChevronRight size={14} aria-hidden="true" />
              </button>
            ))}
          </Tabs.List>

          <Tabs.Panel value="general" className="settings-tab-panel" keepMounted={false}>
            <GeneralSettingsPage />
          </Tabs.Panel>
          <Tabs.Panel value="models" className="settings-tab-panel">
            <ModelGatewaySettingsPage />
          </Tabs.Panel>
          <Tabs.Panel value="secrets" className="settings-tab-panel" keepMounted={false}>
            <SecretsSettingsPage />
          </Tabs.Panel>
          <Tabs.Panel value="redaction" className="settings-tab-panel" keepMounted={false}>
            <BrowserRedactionPage />
          </Tabs.Panel>
          {integrationsPluginEnabled && (
            <Tabs.Panel value="integrations" className="settings-tab-panel" keepMounted={false}>
              <IntegrationsSettingsPage />
            </Tabs.Panel>
          )}
          <Tabs.Panel value="shortcuts" className="settings-tab-panel" keepMounted={false}>
            <ShortcutSettingsPage />
          </Tabs.Panel>
          <Tabs.Panel value="plugins" className="settings-tab-panel">
            <PluginsPage />
          </Tabs.Panel>
          <Tabs.Panel value="diagnostics" className="settings-tab-panel" keepMounted={false}>
            <PerfTelemetryPanel />
          </Tabs.Panel>
          <Tabs.Panel value="about" className="settings-tab-panel" keepMounted={false}>
            <AboutSettingsPage />
          </Tabs.Panel>
          {!isOfficeProfile && (
            <>
              <Tabs.Panel value="connections" className="settings-tab-panel">
                <AgentsPage />
              </Tabs.Panel>
              <Tabs.Panel value="skills" className="settings-tab-panel" data-tab-panel-skills="true" style={{ overflow: 'hidden' }}>
                <CapabilitiesSettingsCard />
              </Tabs.Panel>
              {commandCompressionEnabled && (
                <Tabs.Panel value="rtk" className="settings-tab-panel" keepMounted={false}>
                  <RtkSettingsPage />
                </Tabs.Panel>
              )}
              <Tabs.Panel value="network" className="settings-tab-panel">
                <NetworkSettingsPage />
              </Tabs.Panel>
            </>
          )}
        </Tabs>
      </Suspense>
    </SettingsModeContext.Provider>
  )
}

class SettingsErrorBoundary extends Component<
  { children: ReactNode; resetKey: string },
  { error: Error | null }
> {
  state: { error: Error | null } = { error: null }

  static getDerivedStateFromError(error: Error) {
    return { error }
  }

  componentDidUpdate(prevProps: { resetKey: string }) {
    if (prevProps.resetKey !== this.props.resetKey && this.state.error) {
      this.setState({ error: null })
    }
  }

  render() {
    if (this.state.error) {
      return (
        <Center style={{ flex: 1, padding: 24 }}>
          <Paper
            withBorder
            radius="md"
            p="lg"
            maw={480}
            style={{
              background: 'var(--st-paper)',
              borderColor: 'var(--st-hairline)',
              boxShadow: 'var(--st-card-shadow, var(--astr-shadow-soft))',
            }}
          >
            <Stack gap="sm">
              <Text fw={700} size="sm">设置页面渲染异常</Text>
              <Text size="xs" c="dimmed" style={{ wordBreak: 'break-word' }}>
                {this.state.error.message || '未知错误'}
              </Text>
              <Group justify="flex-end">
                <Button size="xs" variant="default" onClick={() => this.setState({ error: null })}>
                  重试恢复
                </Button>
              </Group>
            </Stack>
          </Paper>
        </Center>
      )
    }
    return this.props.children
  }
}

export function StandaloneSettingsPage() {
  const location = useLocation()
  const navigate = useNavigate()
  const [, setSearchParams] = useSearchParams()
  const initialSearch = new URLSearchParams(location.search)
  const isEmbedPane = initialSearch.get('embed') === '1' || initialSearch.get('embed') === 'true'
  const initialTab = normalizeSettingsTab(initialSearch.get('tab'))
  const [tab, setTab] = useState<string>(initialTab)
  const [targetPluginId, setTargetPluginId] = useState<string | undefined>(
    () => (initialSearch.get('pluginId') || initialSearch.get('plugin') || '').trim() || undefined,
  )

  const handleTabChange = useCallback(
    (nextRaw: string) => {
      const normalized = normalizeSettingsTab(nextRaw)
      setTab(normalized)
      setSearchParams(
        (prev) => {
          const prevTab = normalizeSettingsTab(prev.get('tab'))
          const { next, changed } = applyQueryParamPatch(prev, {
            tab: normalized === 'general' ? null : normalized,
            ...(prevTab !== normalized ? { sub: null, pluginId: null, plugin: null } : {}),
          })
          return changed ? next : prev
        },
        { replace: true },
      )
    },
    [setSearchParams],
  )

  useEffect(() => {
    document.title = isEmbedPane && tab === 'redaction' ? '隐私脱敏' : '星序 · 设置'
    if (isEmbedPane && tab === 'redaction') {
      return
    }
    void usePluginSettingsStore.getState().hydrate()
    void useIntegrationsStore.getState().hydrate()
    void useExtensionStore.getState().hydrate()
  }, [isEmbedPane, tab])

  useEffect(() => {
    const search = new URLSearchParams(location.search)
    const queryTab = search.get('tab')
    if (queryTab) {
      setTab(normalizeSettingsTab(queryTab))
    }
    const queryPluginId = (search.get('pluginId') || search.get('plugin') || '').trim()
    if (queryPluginId) {
      setTargetPluginId(queryPluginId)
      forwardPluginConfigOpen(queryPluginId)
    }
  }, [location.search])

  useEffect(() => {
    const onSwitchTab = (event: Event) => {
      const detail = (event as CustomEvent<{ tab?: string; pluginId?: string }>).detail
      if (detail?.tab) {
        handleTabChange(detail.tab)
      } else if (detail?.pluginId) {
        handleTabChange('plugins')
      }
      if (detail?.pluginId) {
        const clean = detail.pluginId.trim()
        setTargetPluginId(clean || undefined)
        forwardPluginConfigOpen(clean)
      }
    }
    const onNavigateRoute = (event: Event) => {
      const detail = (event as CustomEvent<{ to?: string }>).detail
      const to = detail?.to
      if (!to) return
      const focusMain = (window as unknown as { astrorderDesktop?: { focusMain?: (path?: string) => Promise<void> } }).astrorderDesktop?.focusMain
      if (focusMain) {
        void focusMain(to)
      } else {
        navigate(to)
      }
    }
    window.addEventListener('astrorder:settings-tab', onSwitchTab)
    window.addEventListener('astrorder:open-settings', onSwitchTab)
    window.addEventListener('astrorder:navigate', onNavigateRoute)
    return () => {
      window.removeEventListener('astrorder:settings-tab', onSwitchTab)
      window.removeEventListener('astrorder:open-settings', onSwitchTab)
      window.removeEventListener('astrorder:navigate', onNavigateRoute)
    }
  }, [handleTabChange, navigate])

  const handleReturnToChat = () => {
    const focusMain = (window as unknown as { astrorderDesktop?: { focusMain?: (path?: string) => Promise<void> } }).astrorderDesktop?.focusMain
    if (focusMain) {
      void focusMain('')
      return
    }
    navigate('/chat')
  }

  if (isEmbedPane && tab === 'redaction') {
    return (
      <SettingsDrawerScope>
        {() => (
          <div
            className="settings-modal settings-standalone-window"
            data-embed-settings-pane="redaction"
            role="main"
            aria-label="隐私脱敏"
          >
            <div className="settings-standalone-body" style={{ display: 'flex', height: '100%' }}>
              <div className="settings-tab-panel" style={{ width: '100%', height: '100%' }}>
                <SettingsErrorBoundary resetKey="redaction-embed">
                  <Suspense fallback={<Center style={{ flex: 1, height: '100%' }}><Loader size="sm" color="var(--st-muted)" /></Center>}>
                    <BrowserRedactionPage />
                  </Suspense>
                </SettingsErrorBoundary>
              </div>
            </div>
          </div>
        )}
      </SettingsDrawerScope>
    )
  }

  return (
    <SettingsDrawerScope>
      {() => (
        <div className="settings-modal settings-standalone-window" role="main" aria-label="星序设置窗口">
          <div className="settings-standalone-body">
            <SettingsErrorBoundary resetKey={tab}>
              <SettingsWorkbench tab={tab} pluginId={targetPluginId} onTabChange={handleTabChange} onBackToMain={handleReturnToChat} />
            </SettingsErrorBoundary>
          </div>
          <FirstLaunchProfileModal ready hasExistingData />
        </div>
      )}
    </SettingsDrawerScope>
  )
}
