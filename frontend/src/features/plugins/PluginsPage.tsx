import { useCallback, useEffect, useMemo, useRef, useState } from 'react'
import {
  ActionIcon,
  Badge,
  Button,
  Card,
  Collapse,
  Group,
  Modal,
  NumberInput,
  Paper,
  Progress,
  Select,
  SimpleGrid,
  Stack,
  Switch,
  Text,
  TextInput,
  Title,
  Tooltip,
} from '@mantine/core'
import { notifications } from '@mantine/notifications'
import {
  IconAdjustments,
  IconArrowUpRight,
  IconBuildingStore,
  IconCheck,
  IconChevronDown,
  IconChevronRight,
  IconChevronUp,
  IconDeviceDesktop,
  IconInfoCircle,
  IconMicrophone,
  IconPackageImport,
  IconPalette,
  IconPuzzle,
  IconRefresh,
  IconRotateClockwise,
  IconSearch,
  IconSettings,
  IconShieldLock,
  IconTrash,
  IconX,
} from '@tabler/icons-react'
import { api, type BLERemoteVoiceStatus, type BrowserEngine, type LocalVoicePluginStatus, type ToolchainItemStatus } from '../../api/client'
import type { PluginView } from '../../api/extensions'
import { IconPackPreviewIcon, type SkeuoIconName } from '../../components/SkeuoIcon'
import { THEME_APPEARANCE_PLUGIN_ID } from '../../themeAccent'
import {
  appearanceRegistry,
  DEFAULT_PREVIEW_ICONS,
  useAppearanceRegistry,
  type IconPackContribution,
  type SkinContribution,
} from '../appearance/appearanceRegistry'
import { registerBuiltinAppearancePlugins } from '../appearance/builtinAppearancePlugins'
import { extensionRegistry, useExtensionRegistryVersion } from '../extensions/extensionRegistry'
import { esmPluginLoader, isEsmPluginHiddenInOfficeMode } from '../extensions/esmPluginLoader'
import { useExtensionStore, type EsmPluginRuntimeState } from '../extensions/extensionStore'
import { InstallPluginModal } from '../extensions/InstallPluginModal'
import { PermissionGrantModal } from '../extensions/PermissionGrantModal'
import { PluginConfigDrawer } from '../extensions/PluginConfigDrawer'
import { PluginMarketplaceView } from '../extensions/PluginMarketplaceView'
import {
  EXTERNAL_PLUGIN_PANEL_VIEWER_ID,
  PENDING_PLUGIN_CONFIG_SESSION_KEY,
  type OpenPluginConfigEventDetail,
} from '../extensions/types'
import { artifactViewerRegistry, useViewerRegistryVersion } from '../sidecar/registry'
import type { ArtifactViewer, PluginCategory, ViewerConfigOption } from '../sidecar/types'
import {
  BROWSER_VIEWER_PLUGIN_ID,
  BUILTIN_AGENT_PLUGINS,
  BUILTIN_SYSTEM_PLUGINS,
  VOICE_INPUT_PLUGIN_ID,
  VOICE_TTS_PLUGIN_ID,
  WORKSPACE_NOOSPHERE_AVATAR_PLUGIN_ID,
  WORKSPACE_NOOSPHERE_PLUGIN_ID,
  type SystemPluginDescriptor,
} from './builtinPlugins'
import { PLUGIN_CATEGORIES, resolveViewerCategory, type PluginCategoryMeta, type PluginTabId } from './pluginCategories'
import {
  DEFAULT_DISABLED_PLUGIN_IDS,
  usePluginSettingsStore,
} from './pluginSettingsStore'
import { AgentEnginePluginCard, ToolchainRuntimeCard } from '../toolchain/ToolchainSectionCard'
import { VoiceTTSPluginCard } from './VoiceTTSPluginCard'
import { useIsOfficeProfile } from '../office/appProfile'
import { useSettingsMode } from '../settings/settingsMode'
import { OptionalRouteQuery, type RouteQueryHandle } from '../../hooks/useRouteQuerySync'
import './PluginsPage.css'

const BASIC_PLUGIN_CATEGORIES = new Set<PluginCategory>([
  'office',
  'workspace',
  'appearance',
  'diagram',
  'media',
])
const BASIC_EXTRA_PLUGIN_IDS = new Set<string>([VOICE_INPUT_PLUGIN_ID, VOICE_TTS_PLUGIN_ID])
const ADVANCED_ONLY_WORKSPACE_IDS = new Set<string>([
  'workspace-agent-accounts',
  'workspace-analytics-gateway',
  'workspace-monitor',
  'agent-graph-viewer',
  'blackboard-viewer',
  'git-worktrees-viewer',
])

const BROWSER_ENGINE_LABELS: Record<BrowserEngine, string> = {
  browser_use: 'Browser Use',
  jev_ultrafast: '决策模型极速引擎',
}

const NOOSPHERE_BOUND_CACHE_STORAGE_KEY = 'astrorder:noosphere-home-bound'

function runNoosphereToggleCleanup(pluginId: string, nextEnabled: boolean) {
  if (
    pluginId === WORKSPACE_NOOSPHERE_PLUGIN_ID ||
    pluginId === WORKSPACE_NOOSPHERE_AVATAR_PLUGIN_ID
  ) {
    if (!nextEnabled) {
      try {
        window.localStorage.removeItem(NOOSPHERE_BOUND_CACHE_STORAGE_KEY)
      } catch {
        // ignore storage errors
      }
      try {
        const desktopBridge = (
          window as unknown as {
            astrorderDesktop?: { hideNoosphereAvatar?: () => Promise<void> }
          }
        ).astrorderDesktop
        void desktopBridge?.hideNoosphereAvatar?.().catch(() => {})
      } catch {
        // ignore desktop bridge errors
      }
    }
    try {
      window.dispatchEvent(
        new CustomEvent('astrorder:noosphere-avatar-plugin-changed', {
          detail: { enabled: nextEnabled },
        }),
      )
    } catch {
      // ignore event errors
    }
  }
}

function NumberOptionControl({
  pluginId,
  option,
  value,
  setPluginConfig,
}: {
  pluginId: string
  option: ViewerConfigOption
  value: unknown
  setPluginConfig: (pluginId: string, key: string, value: unknown) => void
}) {
  const min = option.min ?? 1
  const max = option.max ?? 9999
  const fallback = typeof option.defaultValue === 'number' ? option.defaultValue : min
  const resolved = (() => {
    const num = typeof value === 'number' ? value : Number(value)
    if (!Number.isFinite(num)) return fallback
    return Math.min(max, Math.max(min, Math.round(num)))
  })()
  const [draft, setDraft] = useState<string | number>(resolved)

  useEffect(() => {
    setDraft(resolved)
  }, [resolved])

  const commit = (raw: string | number) => {
    const parsed = typeof raw === 'number' ? raw : Number(String(raw).trim())
    if (!Number.isFinite(parsed)) {
      setDraft(resolved)
      return
    }
    const clamped = Math.min(max, Math.max(min, Math.round(parsed)))
    setDraft(clamped)
    if (clamped !== resolved) {
      setPluginConfig(pluginId, option.key, clamped)
    }
  }

  return (
    <NumberInput
      size="xs"
      label={option.label}
      description={option.description}
      aria-label={option.label}
      min={min}
      max={max}
      step={option.step ?? 1}
      allowDecimal={false}
      clampBehavior="blur"
      value={draft}
      onChange={(next) => {
        setDraft(next)
        if (typeof next === 'number' && Number.isFinite(next) && next >= min && next <= max) {
          const rounded = Math.round(next)
          if (rounded !== resolved) {
            setPluginConfig(pluginId, option.key, rounded)
          }
        }
      }}
      onBlur={() => commit(draft)}
    />
  )
}

function ConfigOptionControls({
  pluginId,
  options,
  pluginConfigMap,
  setPluginConfig,
}: {
  pluginId: string
  options: ViewerConfigOption[]
  pluginConfigMap?: Record<string, unknown>
  setPluginConfig: (pluginId: string, key: string, value: unknown) => void
}) {
  const readValue = (key: string, fallback: unknown) =>
    pluginConfigMap && pluginConfigMap[key] !== undefined ? pluginConfigMap[key] : fallback

  return (
    <>
      {options.map((opt) => {
        const currentVal = readValue(opt.key, opt.defaultValue)

        if (opt.type === 'boolean') {
          return (
            <Group key={opt.key} justify="space-between">
              <div>
                <Text size="xs" fw={500}>
                  {opt.label}
                </Text>
                {opt.description && (
                  <Text size="11px" c="dimmed">
                    {opt.description}
                  </Text>
                )}
              </div>
              <Switch
                size="xs"
                checked={Boolean(currentVal)}
                onChange={(e) => setPluginConfig(pluginId, opt.key, e.currentTarget.checked)}
              />
            </Group>
          )
        }

        if (opt.type === 'select' && opt.options) {
          return (
            <div key={opt.key}>
              <Text size="xs" fw={500} mb={2}>
                {opt.label}
              </Text>
              {opt.description && (
                <Text size="11px" c="dimmed" mb={4}>
                  {opt.description}
                </Text>
              )}
              <Select
                size="xs"
                allowDeselect={false}
                aria-label={opt.label}
                data={opt.options}
                value={String(currentVal)}
                onChange={(val) => {
                  if (val !== null) setPluginConfig(pluginId, opt.key, val)
                }}
              />
            </div>
          )
        }

        if (opt.type === 'number') {
          return (
            <NumberOptionControl
              key={opt.key}
              pluginId={pluginId}
              option={opt}
              value={currentVal}
              setPluginConfig={setPluginConfig}
            />
          )
        }

        return (
          <TextInput
            key={opt.key}
            size="xs"
            label={opt.label}
            description={opt.description}
            value={String(currentVal ?? '')}
            onChange={(e) => setPluginConfig(pluginId, opt.key, e.currentTarget.value)}
          />
        )
      })}
    </>
  )
}

function VoiceInputPluginCard() {
  const isOfficeProfile = useIsOfficeProfile()
  const isEnabled = usePluginSettingsStore((s) => s.isPluginEnabled(VOICE_INPUT_PLUGIN_ID))
  const togglePlugin = usePluginSettingsStore((s) => s.togglePlugin)
  const setPluginConfig = usePluginSettingsStore((s) => s.setPluginConfig)
  const provider = usePluginSettingsStore((s) =>
    s.getPluginConfig<string>(VOICE_INPUT_PLUGIN_ID, 'provider', 'local-r2t2'),
  )

  const [expanded, setExpanded] = useState(false)
  const [status, setStatus] = useState<LocalVoicePluginStatus | null>(null)
  const [loading, setLoading] = useState(true)
  const [bleStatus, setBleStatus] = useState<BLERemoteVoiceStatus | null>(null)
  const [bleBusy, setBleBusy] = useState(false)
  const pollTimerRef = useRef<number | null>(null)
  const blePollTimerRef = useRef<number | null>(null)
  const mountedRef = useRef(true)

  const stopBlePolling = useCallback(() => {
    if (blePollTimerRef.current !== null) {
      window.clearInterval(blePollTimerRef.current)
      blePollTimerRef.current = null
    }
  }, [])

  const syncBlePolling = useCallback((next: BLERemoteVoiceStatus | null, refreshFn: () => Promise<void>) => {
    const isHidden = typeof document !== 'undefined' && document.visibilityState === 'hidden'
    if (!next?.supported || !next.enabled || isHidden) {
      stopBlePolling()
      return
    }
    // Standalone Settings window disables useEventStream(), so poll while enabled
    // (faster when scanning/recording/transcribing, gentle when connected).
    const intervalMs = next.state === 'connected' ? 4000 : 1200
    stopBlePolling()
    blePollTimerRef.current = window.setInterval(() => {
      if (typeof document !== 'undefined' && document.visibilityState === 'hidden') {
        stopBlePolling()
        return
      }
      void refreshFn()
    }, intervalMs)
  }, [stopBlePolling])

  const refreshBle = useCallback(async () => {
    try {
      const next = await api.getBLERemoteVoice()
      if (!mountedRef.current) return
      setBleStatus(next)
      syncBlePolling(next, refreshBle)
    } catch {
      // Ignore on unsupported or transient error
    }
  }, [syncBlePolling])

  const stopPolling = useCallback(() => {
    if (pollTimerRef.current !== null) {
      window.clearInterval(pollTimerRef.current)
      pollTimerRef.current = null
    }
  }, [])

  const refresh = useCallback(async () => {
    try {
      const next = await api.getLocalVoicePlugin()
      if (!mountedRef.current) return
      setStatus(next)
      setLoading(false)
      const isTransitional =
        next.state === 'installing' || next.state === 'starting' || next.state === 'stopping'
      const isHidden = typeof document !== 'undefined' && document.visibilityState === 'hidden'
      if (!isTransitional || isHidden) {
        stopPolling()
      } else if (pollTimerRef.current === null) {
        pollTimerRef.current = window.setInterval(() => {
          if (typeof document !== 'undefined' && document.visibilityState === 'hidden') {
            stopPolling()
            return
          }
          void refresh()
        }, 1500)
      }
    } catch {
      if (mountedRef.current) setLoading(false)
      stopPolling()
    }
  }, [stopPolling])

  useEffect(() => {
    mountedRef.current = true
    void refresh()
    void refreshBle()
    const onVisibilityChange = () => {
      if (document.visibilityState === 'hidden') {
        stopPolling()
        stopBlePolling()
      } else {
        void refresh()
        void refreshBle()
      }
    }
    const onRemoteVoice = () => {
      void refreshBle()
    }
    document.addEventListener('visibilitychange', onVisibilityChange)
    window.addEventListener('astrorder:remote-voice', onRemoteVoice)
    return () => {
      mountedRef.current = false
      stopPolling()
      stopBlePolling()
      document.removeEventListener('visibilitychange', onVisibilityChange)
      window.removeEventListener('astrorder:remote-voice', onRemoteVoice)
    }
  }, [refresh, refreshBle, stopPolling, stopBlePolling])

  const updateBleRemote = async (patch: { enabled?: boolean; auto_submit?: boolean; profile?: string }) => {
    if (bleBusy) return
    setBleBusy(true)
    try {
      const next = await api.setBLERemoteVoice(patch)
      if (!mountedRef.current) return
      setBleStatus(next)
      syncBlePolling(next, refreshBle)
    } catch (err) {
      notifications.show({
        color: 'red',
        title: '蓝牙语音遥控器配置失败',
        message: err instanceof Error ? err.message : '操作失败',
      })
    } finally {
      if (mountedRef.current) setBleBusy(false)
    }
  }

  const toggleLocalRuntime = async () => {
    if (!status || loading) return
    setLoading(true)
    try {
      const next = await api.setLocalVoicePlugin(!status.enabled)
      if (!mountedRef.current) return
      setStatus(next)
      setLoading(false)
      if (next.state === 'installing' || next.state === 'starting' || next.state === 'stopping') {
        if (pollTimerRef.current === null && document.visibilityState !== 'hidden') {
          pollTimerRef.current = window.setInterval(() => {
            if (document.visibilityState === 'hidden') {
              stopPolling()
              return
            }
            void refresh()
          }, 1500)
        }
      } else {
        stopPolling()
      }
    } catch {
      if (mountedRef.current) setLoading(false)
    }
  }

  const isLocalR2T2 = provider !== 'cloud-whisper'
  const running = status?.state === 'running'
  const stateLabel = status?.state === 'installing' ? '正在下载模型'
    : status?.state === 'starting' ? '正在加载模型'
      : status?.state === 'stopping' ? '正在卸载模型'
        : status?.state === 'running' ? '流式听写已启用'
          : status?.state === 'error' ? '启动失败'
            : '已停用 · 使用停止后转写'
  const providerBadge = isLocalR2T2
    ? (isOfficeProfile ? '本机离线识别' : 'R2T2 本地流式')
    : '云端 Whisper'

  return (
    <Card withBorder className="plugins-tile">
      <div>
        <div className="plugins-tile-head">
          <div className="plugins-tile-title-row">
            <span
              className={`plugins-tile-icon${isEnabled ? '' : ' is-muted'}`}
              style={isEnabled && running && isLocalR2T2 ? { color: '#10b981' } : undefined}
              aria-hidden="true"
            >
              <IconMicrophone size={17} />
            </span>
            <Text fw={600} size="sm">语音输入与听写</Text>
            <Badge size="xs" variant="light" color="gray">当前实现: {providerBadge}</Badge>
          </div>
          <Switch
            aria-label="启用或禁用 语音输入与听写"
            size="sm"
            checked={isEnabled}
            onChange={(e) => togglePlugin(VOICE_INPUT_PLUGIN_ID, e.currentTarget.checked)}
          />
        </div>

        <div className="plugins-tile-desc">
          为对话与会议提供语音转文字能力，支持本机离线实时转写或云端语音接口。
        </div>

        {isEnabled && isLocalR2T2 && (
          <Group justify="space-between" align="center" gap="xs" mt={10} wrap="nowrap">
            <Text size="xs" c={status?.state === 'error' ? 'red' : 'dimmed'}>
              本机离线语音引擎：{status?.error || stateLabel}
            </Text>
            <Switch
              size="xs"
              aria-label={isOfficeProfile ? '启用本机离线实时语音听写' : '启用 R2T2 本地流式听写'}
              checked={Boolean(status?.enabled)}
              disabled={!status || loading}
              onChange={() => { void toggleLocalRuntime() }}
            />
          </Group>
        )}
        {isEnabled && isLocalR2T2 && status?.state === 'installing' && (
          <Progress value={(status.progress || 0) * 100} size="xs" mt={8} />
        )}
        {isEnabled && bleStatus?.supported && (
          <Group justify="space-between" align="center" gap="xs" mt={8} wrap="nowrap">
            <Text size="xs" c={bleStatus.error ? 'red' : bleStatus.state === 'connected' || bleStatus.state === 'recording' ? 'teal' : 'dimmed'}>
              蓝牙语音遥控器：
              {bleStatus.error
                ? bleStatus.error
                : bleStatus.state === 'recording'
                  ? `${bleStatus.device?.name || '遥控器'} 正在聆听…`
                  : bleStatus.state === 'transcribing'
                    ? `${bleStatus.device?.name || '遥控器'} 正在识别…`
                    : bleStatus.state === 'connected'
                      ? `已连接 · ${bleStatus.device?.name || '遥控器'}${bleStatus.protocol_version ? ` (ATVV v${bleStatus.protocol_version})` : ''}`
                      : bleStatus.state === 'scanning'
                        ? '正在搜索已配对遥控器…'
                        : bleStatus.discovered_count > 0
                          ? `已检测到 ${bleStatus.discovered_devices?.[0]?.name || '蓝牙遥控器'}（未启用）`
                          : '未启用（需先在 Windows 蓝牙配对）'}
            </Text>
            <Switch
              size="xs"
              aria-label="启用蓝牙语音遥控器输入"
              checked={Boolean(bleStatus.enabled)}
              disabled={bleBusy}
              onChange={(e) => { void updateBleRemote({ enabled: e.currentTarget.checked }) }}
            />
          </Group>
        )}
      </div>

      <div>
        <div className="plugins-tile-footer is-split">
          <Button
            variant="subtle"
            size="compact-xs"
            color="gray"
            leftSection={<IconAdjustments size={13} />}
            rightSection={expanded ? <IconChevronUp size={13} /> : <IconChevronDown size={13} />}
            onClick={() => setExpanded(!expanded)}
          >
            参数配置 ({bleStatus?.supported ? 3 : 1})
          </Button>
          <Text size="xs" c="dimmed">
            {isEnabled ? '生效中' : '已停用'}
          </Text>
        </div>

        <Collapse expanded={expanded}>
          <Stack gap="xs" mt="xs" p="xs" style={{ background: 'var(--st-rail, var(--astr-surface-muted))', borderRadius: 8 }}>
            <div>
              <Text size="xs" fw={500} mb={2}>工具实现</Text>
              <Text size="11px" c="dimmed" mb={4}>
                {isOfficeProfile
                  ? '选择语音转文字方式：本机离线识别可实时回填文字，云端识别不占用本机资源'
                  : '选择语音转文字引擎实现：本地 R2T2 流式模型实时回填，云端 Whisper 不占用本机显存'}
              </Text>
              <Select
                size="xs"
                allowDeselect={false}
                aria-label="语音听写实现"
                value={isLocalR2T2 ? 'local-r2t2' : 'cloud-whisper'}
                onChange={(val) => {
                  if (val !== null) setPluginConfig(VOICE_INPUT_PLUGIN_ID, 'provider', val)
                }}
                data={[
                  { value: 'local-r2t2', label: isOfficeProfile ? '本机离线语音识别' : 'R2T2 本地流式模型' },
                  { value: 'cloud-whisper', label: '云端 Whisper 转写' },
                ]}
              />
            </div>
            {!isLocalR2T2 && (
              <Text size="11px" c="dimmed">
                录音结束后将使用已配置的云端语音接口转写，不占用本机硬件资源。
              </Text>
            )}
            {bleStatus?.supported && (
              <>
                <div>
                  <Text size="xs" fw={500} mb={2}>蓝牙语音遥控器型号</Text>
                  <Text size="11px" c="dimmed" mb={4}>
                    选择要对接的蓝牙语音遥控器适配方案（默认自动识别全部已支持的遥控器）
                  </Text>
                  <Select
                    size="xs"
                    allowDeselect={false}
                    aria-label="蓝牙语音遥控器型号"
                    disabled={bleBusy}
                    value={bleStatus.profile || 'auto'}
                    onChange={(val) => {
                      if (val !== null) {
                        void updateBleRemote({ profile: val })
                      }
                    }}
                    data={
                      bleStatus.available_profiles && bleStatus.available_profiles.length > 0
                        ? bleStatus.available_profiles.map((opt) => ({ value: opt.id, label: opt.label }))
                        : [
                            { value: 'auto', label: '自动识别（全部兼容遥控器）' },
                            { value: 'xiaomi-atvv', label: '小米蓝牙语音遥控器（ATVV）' },
                            { value: 'generic-atvv', label: '通用 Android TV 语音遥控器（ATVV）' },
                          ]
                    }
                  />
                </div>
                <Group justify="space-between" align="center" gap="xs" mt={4}>
                  <div>
                    <Text size="xs" fw={500}>遥控器说完自动发送</Text>
                    <Text size="11px" c="dimmed">
                      按住蓝牙语音遥控器的语音键说话，松手识别完成后直接发送给当前对话（关闭则仅填入输入框）
                    </Text>
                  </div>
                  <Switch
                    size="xs"
                    aria-label="遥控器说完自动发送"
                    checked={Boolean(bleStatus.auto_submit)}
                    disabled={bleBusy}
                    onChange={(e) => { void updateBleRemote({ auto_submit: e.currentTarget.checked }) }}
                  />
                </Group>
              </>
            )}
          </Stack>
        </Collapse>
      </div>
    </Card>
  )
}

function SystemPluginCard({ descriptor }: { descriptor: SystemPluginDescriptor }) {
  const isEnabled = usePluginSettingsStore((s) => s.isPluginEnabled(descriptor.id))
  const togglePlugin = usePluginSettingsStore((s) => s.togglePlugin)
  const setPluginConfig = usePluginSettingsStore((s) => s.setPluginConfig)
  const pluginConfigMap = usePluginSettingsStore((s) => s.pluginConfigs[descriptor.id])

  const [expanded, setExpanded] = useState(false)
  const Icon = descriptor.icon

  const readOptionValue = (key: string, fallback: unknown) =>
    pluginConfigMap && pluginConfigMap[key] !== undefined ? pluginConfigMap[key] : fallback

  const defaultByKey = useMemo(() => {
    const map: Record<string, unknown> = {}
    for (const opt of descriptor.configOptions || []) map[opt.key] = opt.defaultValue
    return map
  }, [descriptor.configOptions])

  const visibleOptions = (descriptor.configOptions || []).filter((opt) => {
    if (!opt.visibleWhen) return true
    const current = readOptionValue(opt.visibleWhen.key, defaultByKey[opt.visibleWhen.key])
    return current === opt.visibleWhen.value
  })
  const hasOptions = visibleOptions.length > 0

  const activeProviderLabel = (() => {
    if (!descriptor.providerConfigKey) return descriptor.implementationName || ''
    const providerOpt = (descriptor.configOptions || []).find((opt) => opt.key === descriptor.providerConfigKey)
    if (!providerOpt) return descriptor.implementationName || ''
    const current = String(readOptionValue(providerOpt.key, providerOpt.defaultValue) ?? '')
    return providerOpt.options?.find((choice) => choice.value === current)?.label || current
  })()

  return (
    <Card withBorder className="plugins-tile">
      <div>
        <div className="plugins-tile-head">
          <div className="plugins-tile-title-row">
            <span className={`plugins-tile-icon${isEnabled ? '' : ' is-muted'}`} aria-hidden="true">
              <Icon size={17} />
            </span>
            <Text fw={600} size="sm">{descriptor.title}</Text>
            {descriptor.capabilitySlot && (
              <Badge size="xs" variant="light" color="gray">
                {activeProviderLabel ? `当前实现: ${activeProviderLabel}` : `${descriptor.capabilityLabel || descriptor.capabilitySlot}`}
              </Badge>
            )}
          </div>
          <Switch
            aria-label={`启用 ${descriptor.title}`}
            size="sm"
            checked={isEnabled}
            onChange={(e) => {
              const checked = e.currentTarget.checked
              togglePlugin(descriptor.id, checked)
              runNoosphereToggleCleanup(descriptor.id, checked)
            }}
          />
        </div>
        <div className="plugins-tile-desc">{descriptor.description}</div>
      </div>

      {(isEnabled && (descriptor.settingsAction || descriptor.routeAction)) || hasOptions ? (
        <>
          <div className={`plugins-tile-footer${hasOptions ? ' is-split' : ''}`}>
            {hasOptions && (
              <Button
                variant="subtle"
                size="compact-xs"
                color="gray"
                leftSection={<IconAdjustments size={13} />}
                rightSection={expanded ? <IconChevronUp size={13} /> : <IconChevronDown size={13} />}
                onClick={() => setExpanded(!expanded)}
              >
                参数配置 ({visibleOptions.length})
              </Button>
            )}
            <Group gap={12}>
              {isEnabled && descriptor.settingsAction && (
                <button
                  type="button"
                  className="st-text-link is-muted"
                  onClick={() => window.dispatchEvent(new CustomEvent('astrorder:open-settings', { detail: { tab: descriptor.settingsAction!.tab } }))}
                >
                  {descriptor.settingsAction.label}
                </button>
              )}
              {isEnabled && descriptor.routeAction && (
                <button
                  type="button"
                  className="st-text-link is-muted"
                  onClick={() => window.dispatchEvent(new CustomEvent('astrorder:navigate', { detail: { to: descriptor.routeAction!.to } }))}
                >
                  <span>{descriptor.routeAction.label}</span>
                  <IconArrowUpRight size={13} />
                </button>
              )}
            </Group>
          </div>
          {hasOptions && (
            <Collapse expanded={expanded}>
              <Stack gap="xs" mt="xs" p="xs" style={{ background: 'var(--st-rail, var(--astr-surface-muted))', borderRadius: 8 }}>
                <ConfigOptionControls
                  pluginId={descriptor.id}
                  options={visibleOptions}
                  pluginConfigMap={pluginConfigMap}
                  setPluginConfig={setPluginConfig}
                />
              </Stack>
            </Collapse>
          )}
        </>
      ) : null}
    </Card>
  )
}

function PluginCard({
  viewer,
  onOpenConfig,
}: {
  viewer: ArtifactViewer
  onOpenConfig: (pluginId: string) => void
}) {
  const registryVersion = useExtensionRegistryVersion()
  const isEnabled = usePluginSettingsStore((s) => s.isPluginEnabled(viewer.id))
  const togglePlugin = usePluginSettingsStore((s) => s.togglePlugin)
  const setPluginConfig = usePluginSettingsStore((s) => s.setPluginConfig)
  const pluginConfigMap = usePluginSettingsStore((s) => s.pluginConfigs[viewer.id])
  const extManifest = useExtensionStore((s) => s.items.find((item) => item.id === viewer.id))

  const [expanded, setExpanded] = useState(false)
  const [infoOpened, setInfoOpened] = useState(false)
  const isBrowserViewer = viewer.id === BROWSER_VIEWER_PLUGIN_ID
  const [browserEngine, setBrowserEngine] = useState<BrowserEngine>('browser_use')
  const [savingEngine, setSavingEngine] = useState(false)
  const Icon = viewer.icon

  const builtinReg = useMemo(() => {
    void registryVersion
    return extensionRegistry.getBuiltin(viewer.id)
  }, [registryVersion, viewer.id])
  const hasDrawerConfig = extensionRegistry.hasSettingsDrawer(viewer.id, extManifest)

  useEffect(() => {
    if (!isBrowserViewer) return
    let active = true
    void Promise.resolve(api.getBrowserEngine?.())
      .then((res) => {
        if (active && res?.engine) setBrowserEngine(res.engine)
      })
      .catch(() => {})
    return () => { active = false }
  }, [isBrowserViewer])

  const handleBrowserEngineChange = async (next: string | null) => {
    if (!next || next === browserEngine) return
    const nextEngine = next as BrowserEngine
    const prev = browserEngine
    setBrowserEngine(nextEngine)
    setSavingEngine(true)
    try {
      const updated = await api.updateBrowserEngine(nextEngine)
      setBrowserEngine(updated.engine)
      notifications.show({ color: 'teal', message: `浏览器引擎已切换为 ${BROWSER_ENGINE_LABELS[updated.engine] || updated.engine}` })
    } catch (error) {
      setBrowserEngine(prev)
      notifications.show({ color: 'red', message: error instanceof Error ? error.message : '切换浏览器引擎失败' })
    } finally {
      setSavingEngine(false)
    }
  }

  const readOptionValue = (key: string, fallback: unknown) =>
    pluginConfigMap && pluginConfigMap[key] !== undefined ? pluginConfigMap[key] : fallback

  const defaultByKey = useMemo(() => {
    const map: Record<string, unknown> = {}
    for (const opt of viewer.configOptions || []) map[opt.key] = opt.defaultValue
    return map
  }, [viewer.configOptions])

  const visibleOptions = (viewer.configOptions || []).filter((opt) => {
    if (!opt.visibleWhen) return true
    const current = readOptionValue(opt.visibleWhen.key, defaultByKey[opt.visibleWhen.key])
    return current === opt.visibleWhen.value
  })
  const optionCount = visibleOptions.length + (isBrowserViewer ? 1 : 0)
  const hasOptions = optionCount > 0

  const activeProviderLabel = (() => {
    if (isBrowserViewer) return BROWSER_ENGINE_LABELS[browserEngine] || browserEngine
    if (!viewer.providerConfigKey) return viewer.implementationName || ''
    const providerOpt = (viewer.configOptions || []).find((opt) => opt.key === viewer.providerConfigKey)
    if (!providerOpt) return viewer.implementationName || ''
    const current = String(readOptionValue(providerOpt.key, providerOpt.defaultValue) ?? '')
    return providerOpt.options?.find((choice) => choice.value === current)?.label || current
  })()

  return (
    <Card withBorder className="plugins-tile">
      <div>
        <div className="plugins-tile-head">
          <div className="plugins-tile-title-row">
            <span className={`plugins-tile-icon${isEnabled ? '' : ' is-muted'}`} aria-hidden="true">
              <Icon size={17} />
            </span>
            <Text fw={600} size="sm">
              {viewer.title}
            </Text>
            {viewer.capabilitySlot && (
              <Badge size="xs" variant="light" color="gray">
                {activeProviderLabel ? `当前实现: ${activeProviderLabel}` : `${viewer.capabilityLabel || viewer.capabilitySlot}`}
              </Badge>
            )}
          </div>

          <Group gap={6} wrap="nowrap" align="center">
            <Tooltip label="查看说明" withArrow>
              <ActionIcon
                size="sm"
                variant="subtle"
                color="gray"
                onClick={() => setInfoOpened(true)}
                aria-label={`查看 ${viewer.title} 说明`}
              >
                <IconInfoCircle size={15} />
              </ActionIcon>
            </Tooltip>

            <Switch
              checked={isEnabled}
              onChange={(e) => togglePlugin(viewer.id, e.currentTarget.checked)}
              size="sm"
              aria-label={`启用或禁用 ${viewer.title}`}
            />
          </Group>
        </div>

        <div className="plugins-tile-desc">
          {viewer.description || '为工作区提供专有媒体与格式的交互渲染与处理支持。'}
        </div>
      </div>

      {(hasOptions || hasDrawerConfig || (isEnabled && viewer.settingsAction)) && (
        <>
          <div className={`plugins-tile-footer${hasOptions ? ' is-split' : ''}`}>
            {hasOptions && (
              <Button
                variant="subtle"
                size="compact-xs"
                color="gray"
                leftSection={<IconAdjustments size={13} />}
                rightSection={expanded ? <IconChevronUp size={13} /> : <IconChevronDown size={13} />}
                onClick={() => setExpanded(!expanded)}
              >
                参数配置 ({optionCount})
              </Button>
            )}
            {hasDrawerConfig ? (
              <Button
                variant="light"
                size="compact-xs"
                color="indigo"
                leftSection={<IconSettings size={13} />}
                onClick={() => onOpenConfig(viewer.id)}
              >
                {builtinReg?.settingsButtonLabel || '配置'}
              </Button>
            ) : isEnabled && viewer.settingsAction ? (
              <button
                type="button"
                className="st-text-link is-muted"
                onClick={() => window.dispatchEvent(new CustomEvent('astrorder:open-settings', { detail: { tab: viewer.settingsAction!.tab } }))}
              >
                {viewer.settingsAction.label}
              </button>
            ) : null}
          </div>

          {hasOptions && (
            <Collapse expanded={expanded}>
              <Stack gap="xs" mt="xs" p="xs" style={{ background: 'var(--st-rail, var(--astr-surface-muted))', borderRadius: 8 }}>
                {isBrowserViewer && (
                  <div>
                    <Text size="xs" fw={500} mb={2}>工具实现</Text>
                    <Text size="11px" c="dimmed" mb={4}>
                      选择自动执行网页任务的底层引擎（与「模型与网关」同步生效）
                    </Text>
                    <Select
                      size="xs"
                      allowDeselect={false}
                      aria-label="浏览器自动化引擎"
                      disabled={savingEngine}
                      value={browserEngine}
                      onChange={(val) => { void handleBrowserEngineChange(val) }}
                      data={[
                        { value: 'browser_use', label: 'Browser Use' },
                        { value: 'jev_ultrafast', label: '决策模型极速引擎' },
                      ]}
                    />
                  </div>
                )}
                <ConfigOptionControls
                  pluginId={viewer.id}
                  options={visibleOptions}
                  pluginConfigMap={pluginConfigMap}
                  setPluginConfig={setPluginConfig}
                />
              </Stack>
            </Collapse>
          )}
        </>
      )}

      <Modal
        opened={infoOpened}
        onClose={() => setInfoOpened(false)}
        size="lg"
        radius="lg"
        centered
        title={
          <Group gap="xs">
            <div
              style={{
                width: 28,
                height: 28,
                borderRadius: 6,
                background: 'color-mix(in oklab, var(--astr-accent) 12%, transparent)',
                color: 'var(--astr-indigo, #5B5BD6)',
                display: 'flex',
                alignItems: 'center',
                justifyContent: 'center',
              }}
            >
              <Icon size={18} />
            </div>
            <Text fw={700} size="md">
              {viewer.title} · 能力说明
            </Text>
            {viewer.version && (
              <Badge size="xs" variant="light" color="indigo">
                v{viewer.version}
              </Badge>
            )}
          </Group>
        }
      >
        <Stack gap="md">
          <Text size="sm" c="dimmed" style={{ lineHeight: 1.6 }}>
            {viewer.documentation?.summary || viewer.description || '为工作区提供专有交互呈现与处理能力。'}
          </Text>

          {viewer.documentation?.sections?.map((sec, idx) => (
            <div
              key={idx}
              style={{
                padding: '10px 12px',
                borderRadius: 8,
                background: 'var(--astr-surface-muted, #F8FAFC)',
                border: '1px solid var(--astr-border, #E5E7EB)',
              }}
            >
              <Text size="xs" fw={700} c="var(--astr-text, #1E293B)" mb={4}>
                {sec.title}
              </Text>
              <Text size="11.5px" c="dimmed" style={{ whiteSpace: 'pre-wrap', lineHeight: 1.55 }}>
                {sec.content}
              </Text>
            </div>
          ))}

          {viewer.documentation?.supportedComponents && viewer.documentation.supportedComponents.length > 0 && (
            <div>
              <Group justify="space-between" mb={8}>
                <Text size="xs" fw={700} c="dimmed" style={{ letterSpacing: '0.4px', textTransform: 'uppercase' }}>
                  当前支持的可视化组件清单 (json-render 组件库)
                </Text>
                <Badge size="xs" variant="light" color="indigo">
                  共 {viewer.documentation.supportedComponents.length} 项组件
                </Badge>
              </Group>

              <div
                style={{
                  maxHeight: 280,
                  overflowY: 'auto',
                  display: 'flex',
                  flexDirection: 'column',
                  gap: 6,
                  paddingRight: 4,
                }}
              >
                {viewer.documentation.supportedComponents.map((comp) => (
                  <div
                    key={comp.name}
                    style={{
                      padding: '8px 10px',
                      borderRadius: 6,
                      background: 'var(--astr-surface-muted, #F8FAFC)',
                      border: '1px solid var(--astr-border, #E5E7EB)',
                      fontSize: 11.5,
                    }}
                  >
                    <div style={{ display: 'flex', alignItems: 'center', justifyContent: 'space-between', marginBottom: 2 }}>
                      <div style={{ display: 'flex', alignItems: 'center', gap: 6 }}>
                        <code style={{ fontFamily: 'monospace', fontWeight: 700, color: 'var(--astr-accent)' }}>
                          {comp.name}
                        </code>
                        <span style={{ fontWeight: 600, color: '#1E293B' }}>- {comp.label}</span>
                      </div>
                      {comp.triggerKeys && comp.triggerKeys.length > 0 && (
                        <div style={{ display: 'flex', gap: 4 }}>
                          {comp.triggerKeys.map((tk, tIdx) => (
                            <Badge key={tIdx} size="xs" variant="outline" color="gray" style={{ fontSize: 9.5 }}>
                              {tk}
                            </Badge>
                          ))}
                        </div>
                      )}
                    </div>
                    <Text size="11px" c="dimmed" style={{ lineHeight: 1.45 }}>
                      {comp.description}
                    </Text>
                  </div>
                ))}
              </div>
            </div>
          )}

          {viewer.extensions && viewer.extensions.length > 0 && (
            <div style={{ display: 'flex', alignItems: 'center', gap: 8, fontSize: 11 }}>
              <span style={{ color: '#64748B' }}>关联文件类型:</span>
              <Group gap={4}>
                {viewer.extensions.map((ext) => (
                  <Badge key={ext} size="xs" variant="light" color="gray">
                    {ext}
                  </Badge>
                ))}
              </Group>
            </div>
          )}

          <Group justify="flex-end" mt="xs">
            <Button size="xs" variant="default" onClick={() => setInfoOpened(false)}>
              关闭
            </Button>
          </Group>
        </Stack>
      </Modal>
    </Card>
  )
}

const VALID_PLUGIN_CATEGORIES = new Set<PluginCategory>([
  'agent',
  'development',
  'office',
  'workspace',
  'appearance',
  'diagram',
  'media',
  'runtime',
])

function resolveExtensionCategory(raw?: string): PluginCategory {
  if (raw && VALID_PLUGIN_CATEGORIES.has(raw as PluginCategory)) {
    return raw as PluginCategory
  }
  return 'workspace'
}

function getRuntimeStatusBadge(
  plugin: PluginView,
  esmState?: EsmPluginRuntimeState,
  isOfficeProfile = false,
): { label: string; color: string; tooltip?: string } {
  const isEsm = plugin.frontend?.mode === 'esm'
  if (!plugin.enabled) {
    return isEsm
      ? { label: '未加载（零占用）', color: 'gray', tooltip: '插件未启用，零网络请求与零内存占用' }
      : { label: '已停用', color: 'gray' }
  }
  if (isEsm) {
    if (isOfficeProfile && isEsmPluginHiddenInOfficeMode(plugin)) {
      return {
        label: '办公态休眠（零占用）',
        color: 'gray',
        tooltip: '当前处于办公模式，开发专属插件零加载不占用内存',
      }
    }
    if (esmState?.status === 'error') {
      return { label: '加载失败', color: 'red', tooltip: esmState.error || '加载失败' }
    }
    if (esmState?.status === 'loading') {
      return { label: '热加载中', color: 'blue', tooltip: '正在按需拉取并激活插件模块' }
    }
    if (esmState?.status === 'loaded') {
      return {
        label: '已热加载',
        color: 'teal',
        tooltip: esmState.digest ? `模块摘要 ${esmState.digest}` : '已同页热加载',
      }
    }
    if (plugin.permissions_granted === false || (plugin.pending_permissions?.length ?? 0) > 0) {
      return { label: '待授权', color: 'yellow', tooltip: '授予所需权限后自动热加载' }
    }
    return { label: '未加载（零占用）', color: 'gray', tooltip: '等待热加载或点击重载' }
  }
  switch (plugin.runtime_state) {
    case 'ready':
    case 'builtin':
      return { label: '运行中', color: 'teal' }
    case 'starting':
      return { label: '启动中', color: 'blue' }
    case 'error':
      return { label: '异常', color: 'red', tooltip: plugin.runtime_error }
    default:
      return { label: '已停用', color: 'gray' }
  }
}

function isOfficialExtensionHiddenInOfficeMode(plugin: PluginView): boolean {
  if (plugin.frontend?.mode === 'esm') {
    return isEsmPluginHiddenInOfficeMode(plugin)
  }
  const pages = plugin.contributes?.pages || []
  const viewers = plugin.contributes?.viewers || []
  const total = pages.length + viewers.length
  if (total === 0) return false
  return (
    pages.every((p) => Boolean(p.hide_in_office_mode)) &&
    viewers.every((v) => Boolean(v.hide_in_office_mode))
  )
}

function ExtensionPluginCard({
  plugin,
  esmState,
  onToggle,
  onOpenConfig,
  onViewPermissions,
  onRestart,
  onReloadEsm,
  onRequestUninstall,
}: {
  plugin: PluginView
  esmState?: EsmPluginRuntimeState
  onToggle: (plugin: PluginView, nextEnabled: boolean) => Promise<void>
  onOpenConfig: (pluginId: string) => void
  onViewPermissions: (plugin: PluginView) => void
  onRestart: (plugin: PluginView) => Promise<void>
  onReloadEsm: (plugin: PluginView) => Promise<void>
  onRequestUninstall: (plugin: PluginView) => void
}) {
  const isOfficeProfile = useIsOfficeProfile()
  const viewerRegistryVersion = useViewerRegistryVersion()
  const extRegistryVersion = useExtensionRegistryVersion()
  const pluginConfigMap = usePluginSettingsStore((s) => s.pluginConfigs[plugin.id])
  const setPluginConfig = usePluginSettingsStore((s) => s.setPluginConfig)
  const [busy, setBusy] = useState(false)
  const [restarting, setRestarting] = useState(false)
  const [reloadingEsm, setReloadingEsm] = useState(false)
  const [expanded, setExpanded] = useState(false)
  const [infoOpened, setInfoOpened] = useState(false)
  const isOfficial = plugin.source === 'official' || plugin.source === 'builtin'
  const isEsm = plugin.frontend?.mode === 'esm'
  const isUnsignedExternalEsm = !isOfficial && isEsm && !plugin.signature_verified
  const hiddenInOffice = isEsm && isOfficeProfile && isEsmPluginHiddenInOfficeMode(plugin)
  const runtimeBadge = getRuntimeStatusBadge(plugin, esmState, isOfficeProfile)

  const loadedViewer = useMemo(() => {
    void viewerRegistryVersion
    return (
      artifactViewerRegistry.getViewerById(plugin.id) ||
      artifactViewerRegistry.getAllViewers().find((v) => v.pluginId === plugin.id) ||
      null
    )
  }, [viewerRegistryVersion, plugin.id])

  const builtinReg = useMemo(() => {
    void extRegistryVersion
    return extensionRegistry.getBuiltin(plugin.id)
  }, [extRegistryVersion, plugin.id])

  const hasSettings = useMemo(() => {
    void extRegistryVersion
    return extensionRegistry.hasSettingsDrawer(plugin.id, plugin)
  }, [extRegistryVersion, plugin])

  const readOptionValue = (key: string, fallback: unknown) =>
    pluginConfigMap && pluginConfigMap[key] !== undefined ? pluginConfigMap[key] : fallback

  const defaultByKey = useMemo(() => {
    const map: Record<string, unknown> = {}
    for (const opt of loadedViewer?.configOptions || []) map[opt.key] = opt.defaultValue
    return map
  }, [loadedViewer?.configOptions])

  const visibleOptions = (loadedViewer?.configOptions || []).filter((opt) => {
    if (!opt.visibleWhen) return true
    const current = readOptionValue(opt.visibleWhen.key, defaultByKey[opt.visibleWhen.key])
    return current === opt.visibleWhen.value
  })
  const hasOptions = visibleOptions.length > 0

  const activeProviderLabel = (() => {
    if (!loadedViewer) return ''
    if (!loadedViewer.providerConfigKey) return loadedViewer.implementationName || ''
    const providerOpt = (loadedViewer.configOptions || []).find(
      (opt) => opt.key === loadedViewer.providerConfigKey,
    )
    if (!providerOpt) return loadedViewer.implementationName || ''
    const current = String(readOptionValue(providerOpt.key, providerOpt.defaultValue) ?? '')
    return providerOpt.options?.find((choice) => choice.value === current)?.label || current
  })()

  const ViewerIcon = loadedViewer?.icon
  const canRestart = plugin.backend_type === 'process' && plugin.enabled
  const canReloadEsm =
    isEsm &&
    plugin.enabled &&
    !hiddenInOffice &&
    (plugin.source === 'builtin'
      ? plugin.permissions_granted !== false
      : plugin.permissions_granted === true)
  const errorMessage = esmState?.status === 'error' ? esmState.error || plugin.runtime_error : plugin.runtime_error
  const showPermissionsBtn = !isOfficial || (plugin.permissions && plugin.permissions.length > 0)
  const showFooter =
    hasOptions || hasSettings || showPermissionsBtn || canRestart || canReloadEsm || !isOfficial

  return (
    <Card withBorder className="plugins-tile">
      <div>
        <div className="plugins-tile-head">
          <div className="plugins-tile-title-row">
            <span className={`plugins-tile-icon${plugin.enabled ? '' : ' is-muted'}`} aria-hidden="true">
              {ViewerIcon ? (
                <ViewerIcon size={17} />
              ) : plugin.icon === 'device-desktop' ? (
                <IconDeviceDesktop size={17} />
              ) : (
                <IconPuzzle size={17} />
              )}
            </span>
            <Text fw={600} size="sm">
              {plugin.name}
            </Text>
            <Badge size="xs" variant="light" color={isOfficial ? 'violet' : 'indigo'}>
              {isOfficial ? (isEsm ? '官方热加载' : '官方内置') : '第三方'}
            </Badge>
            {loadedViewer?.capabilitySlot && (
              <Badge size="xs" variant="light" color="gray">
                {activeProviderLabel
                  ? `当前实现: ${activeProviderLabel}`
                  : `${loadedViewer.capabilityLabel || loadedViewer.capabilitySlot}`}
              </Badge>
            )}
            {isUnsignedExternalEsm && (
              <Badge size="xs" variant="light" color="orange">
                未签名脚本
              </Badge>
            )}
            {plugin.version && (
              <Badge size="xs" variant="outline" color="gray">
                v{plugin.version}
              </Badge>
            )}
            <Tooltip
              label={errorMessage || runtimeBadge.tooltip || runtimeBadge.label}
              disabled={!errorMessage && !runtimeBadge.tooltip}
              withArrow
            >
              <Badge size="xs" variant="light" color={runtimeBadge.color}>
                {runtimeBadge.label}
              </Badge>
            </Tooltip>
          </div>

          <Group gap={6} wrap="nowrap" align="center">
            {loadedViewer?.documentation && (
              <Tooltip label="查看说明" withArrow>
                <ActionIcon
                  size="sm"
                  variant="subtle"
                  color="gray"
                  onClick={() => setInfoOpened(true)}
                  aria-label={`查看 ${plugin.name} 说明`}
                >
                  <IconInfoCircle size={15} />
                </ActionIcon>
              </Tooltip>
            )}
            <Switch
              checked={plugin.enabled}
              disabled={busy}
              size="sm"
              aria-label={`启用或禁用 ${plugin.name}`}
              onChange={(e) => {
                const nextChecked = e.currentTarget.checked
                setBusy(true)
                void onToggle(plugin, nextChecked).finally(() => setBusy(false))
              }}
            />
          </Group>
        </div>

        <div className="plugins-tile-desc">
          {plugin.description ||
            loadedViewer?.description ||
            (isOfficial
              ? '星序官方按需热加载插件，关闭时不下载、不解析且不占用页面内存。'
              : '通过 Astrorder 扩展平台安装的第三方插件。')}
        </div>

        {errorMessage && (
          <div className="plugins-tile-error" role="alert">
            {errorMessage}
          </div>
        )}
      </div>

      {showFooter && (
        <>
          <div className="plugins-tile-footer is-split">
            <div className="plugins-tile-actions">
              {hasOptions && (
                <Button
                  variant="subtle"
                  size="compact-xs"
                  color="gray"
                  leftSection={<IconAdjustments size={13} />}
                  rightSection={expanded ? <IconChevronUp size={13} /> : <IconChevronDown size={13} />}
                  onClick={() => setExpanded(!expanded)}
                >
                  参数配置 ({visibleOptions.length})
                </Button>
              )}
              {hasSettings && (
                <Button
                  size="compact-xs"
                  variant="light"
                  color="indigo"
                  leftSection={<IconSettings size={13} />}
                  onClick={() => onOpenConfig(plugin.id)}
                >
                  {builtinReg?.settingsButtonLabel || '配置'}
                </Button>
              )}
              {showPermissionsBtn && (
                <Button
                  size="compact-xs"
                  variant="subtle"
                  color="gray"
                  leftSection={<IconShieldLock size={13} />}
                  onClick={() => onViewPermissions(plugin)}
                >
                  权限{plugin.permissions && plugin.permissions.length > 0 ? ` (${plugin.permissions.length})` : ''}
                </Button>
              )}
              {canReloadEsm && (
                <Button
                  size="compact-xs"
                  variant="subtle"
                  color={esmState?.status === 'error' ? 'red' : 'gray'}
                  loading={reloadingEsm}
                  leftSection={<IconRefresh size={13} />}
                  onClick={() => {
                    setReloadingEsm(true)
                    void onReloadEsm(plugin).finally(() => setReloadingEsm(false))
                  }}
                >
                  重载
                </Button>
              )}
              {canRestart && (
                <Button
                  size="compact-xs"
                  variant="subtle"
                  color="gray"
                  loading={restarting}
                  leftSection={<IconRotateClockwise size={13} />}
                  onClick={() => {
                    setRestarting(true)
                    void onRestart(plugin).finally(() => setRestarting(false))
                  }}
                >
                  重启
                </Button>
              )}
            </div>

            {!isOfficial && (
              <Button
                size="compact-xs"
                variant="subtle"
                color="red"
                leftSection={<IconTrash size={13} />}
                onClick={() => onRequestUninstall(plugin)}
              >
                卸载
              </Button>
            )}
          </div>

          {hasOptions && (
            <Collapse expanded={expanded}>
              <Stack gap="xs" mt="xs" p="xs" style={{ background: 'var(--st-rail, var(--astr-surface-muted))', borderRadius: 8 }}>
                <ConfigOptionControls
                  pluginId={plugin.id}
                  options={visibleOptions}
                  pluginConfigMap={pluginConfigMap}
                  setPluginConfig={setPluginConfig}
                />
              </Stack>
            </Collapse>
          )}
        </>
      )}

      {loadedViewer?.documentation && (
        <Modal
          opened={infoOpened}
          onClose={() => setInfoOpened(false)}
          size="lg"
          radius="lg"
          centered
          title={
            <Group gap="xs">
              <Text fw={700} size="md">
                {plugin.name} · 能力说明
              </Text>
              {plugin.version && (
                <Badge size="xs" variant="light" color="indigo">
                  v{plugin.version}
                </Badge>
              )}
            </Group>
          }
        >
          <Stack gap="md">
            <Text size="sm" c="dimmed" style={{ lineHeight: 1.6 }}>
              {loadedViewer.documentation.summary || plugin.description}
            </Text>
            {loadedViewer.documentation.sections?.map((sec, idx) => (
              <div
                key={idx}
                style={{
                  padding: '10px 12px',
                  borderRadius: 8,
                  background: 'var(--astr-surface-muted, #F8FAFC)',
                  border: '1px solid var(--astr-border, #E5E7EB)',
                }}
              >
                <Text size="xs" fw={700} c="var(--astr-text, #1E293B)" mb={4}>
                  {sec.title}
                </Text>
                <Text size="11.5px" c="dimmed" style={{ whiteSpace: 'pre-wrap', lineHeight: 1.55 }}>
                  {sec.content}
                </Text>
              </div>
            ))}
            <Group justify="flex-end" mt="xs">
              <Button size="xs" variant="default" onClick={() => setInfoOpened(false)}>
                关闭
              </Button>
            </Group>
          </Stack>
        </Modal>
      )}
    </Card>
  )
}

function AppearanceSkinPluginCard({
  skin,
  active,
  onSelect,
}: {
  skin: SkinContribution
  active: boolean
  onSelect: () => void
}) {
  const swatch = skin.preview?.light
  const sourceLabel =
    skin.source === 'builtin' ? '内置皮肤' : skin.source === 'official' ? '官方皮肤' : '外部皮肤'

  return (
    <Card
      withBorder
      radius="md"
      p="md"
      className={`plugins-tile${active ? ' is-enabled' : ''}`}
      data-appearance-plugin-id={skin.pluginId}
    >
      <div className="plugins-tile-head">
        <div
          className="plugins-tile-icon"
          style={{
            background: swatch?.bg || 'var(--astr-bg)',
            borderColor: swatch?.border || 'var(--astr-border)',
            color: swatch?.accent || 'var(--astr-braun-orange)',
          }}
          aria-hidden="true"
        >
          <IconPalette size={18} />
        </div>
        <div className="plugins-tile-title-row">
          <Group gap={6} wrap="wrap">
            <Text fw={650} size="sm" lineClamp={1}>
              {skin.name}
            </Text>
            <Badge size="xs" variant="light" color="orange" radius="sm">
              皮肤插件
            </Badge>
            <Badge size="xs" variant="outline" color="gray" radius="sm">
              {sourceLabel}
            </Badge>
          </Group>
          <Text size="xs" c="dimmed" mt={4} lineClamp={2}>
            {skin.description || '可独立替换界面底色、材质与组件视觉风格'}
          </Text>
        </div>
      </div>

      {swatch && (
        <Group gap={6} mt={10} mb={6}>
          {[swatch.bg, swatch.sidebar, swatch.surface, swatch.accent, swatch.text].map((hex, i) => (
            <span
              key={`${skin.id}-sw-${i}`}
              style={{
                width: 16,
                height: 16,
                borderRadius: 999,
                backgroundColor: hex,
                border: '1px solid var(--astr-border)',
                display: 'inline-block',
              }}
              aria-hidden="true"
            />
          ))}
        </Group>
      )}

      <div className="plugins-tile-footer">
        <Text size="xs" c="dimmed">
          独立于图标包生效
        </Text>
        <Button
          size="xs"
          variant={active ? 'light' : 'default'}
          color={active ? 'teal' : 'gray'}
          leftSection={active ? <IconCheck size={13} /> : undefined}
          onClick={onSelect}
          disabled={active}
        >
          {active ? '当前使用' : '切换皮肤'}
        </Button>
      </div>
    </Card>
  )
}

function AppearanceIconPackPluginCard({
  pack,
  active,
  onSelect,
}: {
  pack: IconPackContribution
  active: boolean
  onSelect: () => void
}) {
  const sourceLabel =
    pack.source === 'builtin' ? '内置图标' : pack.source === 'official' ? '官方图标' : '外部图标'
  const previewIcons: SkeuoIconName[] =
    pack.previewIcons && pack.previewIcons.length > 0
      ? pack.previewIcons.slice(0, 6)
      : [...DEFAULT_PREVIEW_ICONS]

  return (
    <Card
      withBorder
      radius="md"
      p="md"
      className={`plugins-tile${active ? ' is-enabled' : ''}`}
      data-appearance-plugin-id={pack.pluginId}
    >
      <div className="plugins-tile-head">
        <div className="plugins-tile-icon" aria-hidden="true">
          <IconPackPreviewIcon pack={pack} name={previewIcons[0] || 'chat'} size={20} />
        </div>
        <div className="plugins-tile-title-row">
          <Group gap={6} wrap="wrap">
            <Text fw={650} size="sm" lineClamp={1}>
              {pack.name}
            </Text>
            <Badge size="xs" variant="light" color="indigo" radius="sm">
              图标包插件
            </Badge>
            <Badge size="xs" variant="outline" color="gray" radius="sm">
              {sourceLabel}
            </Badge>
          </Group>
          <Text size="xs" c="dimmed" mt={4} lineClamp={2}>
            {pack.description || '可独立替换全站导航、侧边栏与移动端功能图标'}
          </Text>
        </div>
      </div>

      <Group gap={8} mt={10} mb={6} aria-hidden="true">
        {previewIcons.map((iconName) => (
          <span
            key={iconName}
            style={{
              display: 'inline-flex',
              alignItems: 'center',
              justifyContent: 'center',
              width: 26,
              height: 26,
              borderRadius: 7,
              background: 'var(--astr-surface-muted)',
              color: 'var(--astr-text)',
            }}
          >
            <IconPackPreviewIcon pack={pack} name={iconName} size={18} />
          </span>
        ))}
      </Group>

      <div className="plugins-tile-footer">
        <Text size="xs" c="dimmed">
          独立于皮肤生效
        </Text>
        <Button
          size="xs"
          variant={active ? 'light' : 'default'}
          color={active ? 'teal' : 'gray'}
          leftSection={active ? <IconCheck size={13} /> : undefined}
          onClick={onSelect}
          disabled={active}
        >
          {active ? '当前使用' : '切换图标'}
        </Button>
      </div>
    </Card>
  )
}

interface CatalogEntry {
  id: string
  category: PluginCategory
  searchText: string
  isToggleable: boolean
  isExternal?: boolean
  isSignedExternal?: boolean
  hideInOfficeMode?: boolean
  isEnabled?: boolean
  fullWidth?: boolean
  render: () => React.ReactNode
}

function CategorySection({
  meta,
  entries,
  enabledPlugins,
}: {
  meta: PluginCategoryMeta
  entries: CatalogEntry[]
  enabledPlugins: Record<string, boolean>
}) {
  if (entries.length === 0) return null
  const toggleable = entries.filter((entry) => entry.isToggleable)
  const enabledCount = toggleable.filter((entry) => {
    if (entry.isEnabled !== undefined) return entry.isEnabled
    const flag = enabledPlugins[entry.id]
    return DEFAULT_DISABLED_PLUGIN_IDS.has(entry.id) ? flag === true : flag !== false
  }).length

  return (
    <section className="plugins-category-section" aria-label={meta.label}>
      <div className="plugins-category-header">
        <span className="plugins-category-title">{meta.label}</span>
        <span className="plugins-category-count">
          {toggleable.length > 0 ? `${enabledCount} / ${toggleable.length} 已启用` : `${entries.length} 项`}
        </span>
      </div>

      <SimpleGrid cols={{ base: 1, sm: 2 }} spacing={14}>
        {entries.map((entry) => (
          <div key={entry.id} style={entry.fullWidth ? { gridColumn: '1 / -1' } : undefined}>
            {entry.render()}
          </div>
        ))}
      </SimpleGrid>
    </section>
  )
}

function PluginsPageContent({ routeQuery }: { routeQuery: RouteQueryHandle }) {
  registerBuiltinAppearancePlugins()
  const viewerRegistryVersion = useViewerRegistryVersion()
  const appearance = useAppearanceRegistry()
  const hydrate = usePluginSettingsStore((s) => s.hydrate)
  const enabledPlugins = usePluginSettingsStore((s) => s.enabledPlugins)
  const isPluginEnabled = usePluginSettingsStore((s) => s.isPluginEnabled)
  const setPluginConfigPatch = usePluginSettingsStore((s) => s.setPluginConfigPatch)
  const extensionItems = useExtensionStore((s) => s.items)
  const esmStates = useExtensionStore((s) => s.esmStates)
  const extensionsLoading = useExtensionStore((s) => s.loading)
  const hydrateExtensions = useExtensionStore((s) => s.hydrate)
  const refreshExtensions = useExtensionStore((s) => s.refresh)
  const setExtensionEnabled = useExtensionStore((s) => s.setEnabled)
  const restartExtension = useExtensionStore((s) => s.restart)
  const uninstallExtension = useExtensionStore((s) => s.uninstall)
  const managedExtensions = useMemo(() => {
    void viewerRegistryVersion
    const staticBuiltinIds = new Set<string>([
      ...BUILTIN_AGENT_PLUGINS.map((p) => p.id),
      ...BUILTIN_SYSTEM_PLUGINS.map((p) => p.id),
      VOICE_INPUT_PLUGIN_ID,
      VOICE_TTS_PLUGIN_ID,
    ])
    const viewerOwnedIds = new Set<string>()
    for (const v of artifactViewerRegistry.getAllViewers()) {
      viewerOwnedIds.add(v.id)
      if (v.pluginId) viewerOwnedIds.add(v.pluginId)
    }
    return extensionItems.filter((item) => {
      if (item.source === 'official' || item.source === 'external') return true
      if (item.source === 'builtin') {
        if (item.frontend?.mode === 'esm') return true
        return !staticBuiltinIds.has(item.id) && !viewerOwnedIds.has(item.id)
      }
      return false
    })
  }, [extensionItems, viewerRegistryVersion])
  const managedExtensionIds = useMemo(
    () => new Set(managedExtensions.map((item) => item.id)),
    [managedExtensions],
  )
  const viewers = useMemo(() => {
    void viewerRegistryVersion
    return artifactViewerRegistry
      .getAllViewers()
      .filter(
        (viewer) =>
          viewer.id !== EXTERNAL_PLUGIN_PANEL_VIEWER_ID &&
          !(viewer as ArtifactViewer & { hiddenFromCatalog?: boolean }).hiddenFromCatalog &&
          !managedExtensionIds.has(viewer.id) &&
          !(viewer.pluginId && managedExtensionIds.has(viewer.pluginId)),
      )
  }, [viewerRegistryVersion, managedExtensionIds])
  const isOfficeProfile = useIsOfficeProfile()
  const { mode, setMode, officeLocked, managedByWorkbench } = useSettingsMode()
  const isOfficeLocked = isOfficeProfile || Boolean(officeLocked)
  const isBasicMode = isOfficeLocked || (managedByWorkbench && mode === 'basic')

  const pluginTabParamKey = routeQuery.pathname.startsWith('/settings') ? 'sub' : 'tab'
  const urlPluginTab = (routeQuery.searchParams.get(pluginTabParamKey) || 'all') as PluginTabId
  const [activeTab, setActiveTab] = useState<PluginTabId>(urlPluginTab)
  const [query, setQuery] = useState('')
  const [localToolchain, setLocalToolchain] = useState<Record<string, ToolchainItemStatus>>({})
  const [configPluginId, setConfigPluginId] = useState<string | null>(() => {
    try {
      const pending = sessionStorage.getItem(PENDING_PLUGIN_CONFIG_SESSION_KEY)
      if (pending) {
        sessionStorage.removeItem(PENDING_PLUGIN_CONFIG_SESSION_KEY)
        return pending
      }
    } catch {
      // ignore storage errors
    }
    return null
  })
  const [installModalOpened, setInstallModalOpened] = useState(false)
  const [permissionModal, setPermissionModal] = useState<{
    plugin: PluginView
    mode: 'grant' | 'view'
    pendingPermissions?: string[]
  } | null>(null)
  const [permissionGranting, setPermissionGranting] = useState(false)
  const [uninstallTarget, setUninstallTarget] = useState<PluginView | null>(null)
  const [uninstalling, setUninstalling] = useState(false)
  const tablistRef = useRef<HTMLDivElement | null>(null)
  const panelRefs = useRef<Record<string, HTMLDivElement | null>>({})

  const refreshLocalToolchain = useCallback(() => {
    if (typeof api.getToolchainStatus !== 'function') return
    void api.getToolchainStatus('local')
      .then((report) => {
        const mapped: Record<string, ToolchainItemStatus> = {}
        for (const item of report.items || []) {
          mapped[item.id] = item
        }
        setLocalToolchain(mapped)
      })
      .catch(() => {})
  }, [])

  useEffect(() => {
    void hydrate()
    void hydrateExtensions()
    refreshLocalToolchain()
  }, [hydrate, hydrateExtensions, refreshLocalToolchain])

  useEffect(() => {
    const onOpenConfig = (event: Event) => {
      const detail = (event as CustomEvent<OpenPluginConfigEventDetail>).detail
      if (detail?.pluginId) {
        try {
          sessionStorage.removeItem(PENDING_PLUGIN_CONFIG_SESSION_KEY)
        } catch {
          // ignore
        }
        setConfigPluginId(detail.pluginId)
      }
    }
    window.addEventListener('astrorder:open-plugin-config', onOpenConfig)
    return () => window.removeEventListener('astrorder:open-plugin-config', onOpenConfig)
  }, [])

  const handleToggleExternal = useCallback(async (plugin: PluginView, nextEnabled: boolean) => {
    try {
      const res = await setExtensionEnabled(plugin.id, nextEnabled)
      if (res.requires_permission_grant) {
        setPermissionModal({
          plugin: res.item || plugin,
          mode: 'grant',
          pendingPermissions:
            res.pending_permissions && res.pending_permissions.length > 0
              ? res.pending_permissions
              : plugin.pending_permissions && plugin.pending_permissions.length > 0
                ? plugin.pending_permissions
                : plugin.permissions || [],
        })
        return
      }
      runNoosphereToggleCleanup(plugin.id, nextEnabled)
      const needsNoosphereHint =
        nextEnabled &&
        plugin.id === WORKSPACE_NOOSPHERE_AVATAR_PLUGIN_ID &&
        !usePluginSettingsStore.getState().isPluginEnabled(WORKSPACE_NOOSPHERE_PLUGIN_ID)
      notifications.show({
        color: needsNoosphereHint ? 'yellow' : 'teal',
        message: needsNoosphereHint
          ? '已启用扩展「识海化身」；请同时保持「识海」插件开启以激活语音球与常驻管家'
          : nextEnabled
            ? `已启用扩展「${plugin.name}」`
            : `已停用扩展「${plugin.name}」`,
      })
    } catch (err) {
      notifications.show({
        color: 'red',
        message: err instanceof Error ? err.message : `更新扩展「${plugin.name}」状态失败`,
      })
    }
  }, [setExtensionEnabled])

  const handleConfirmPermissionGrant = async (grantedPermissions: string[]) => {
    if (!permissionModal || permissionGranting) return
    const target = permissionModal.plugin
    setPermissionGranting(true)
    try {
      const res = await setExtensionEnabled(target.id, true, grantedPermissions)
      if (res.requires_permission_grant) {
        setPermissionModal({
          plugin: res.item || target,
          mode: 'grant',
          pendingPermissions: res.pending_permissions || grantedPermissions,
        })
        return
      }
      setPermissionModal(null)
      notifications.show({
        color: 'teal',
        message: `已授权并启用扩展「${target.name}」`,
      })
    } catch (err) {
      notifications.show({
        color: 'red',
        message: err instanceof Error ? err.message : `启用扩展「${target.name}」失败`,
      })
    } finally {
      setPermissionGranting(false)
    }
  }

  const handleRestartExternal = useCallback(async (plugin: PluginView) => {
    try {
      await restartExtension(plugin.id)
      notifications.show({
        color: 'teal',
        message: `已重启扩展「${plugin.name}」`,
      })
    } catch (err) {
      notifications.show({
        color: 'red',
        message: err instanceof Error ? err.message : `重启扩展「${plugin.name}」失败`,
      })
    }
  }, [restartExtension])

  const handleReloadEsmExtension = useCallback(async (plugin: PluginView) => {
    const result = await esmPluginLoader.reloadPlugin(plugin)
    if (result.ok) {
      notifications.show({
        color: 'teal',
        message: `已热重载扩展「${plugin.name}」`,
      })
    } else {
      notifications.show({
        color: 'red',
        message: result.error || `热重载扩展「${plugin.name}」失败`,
      })
    }
  }, [])

  const handleConfirmUninstall = async () => {
    if (!uninstallTarget || uninstalling) return
    const target = uninstallTarget
    setUninstalling(true)
    try {
      await uninstallExtension(target.id)
      if (configPluginId === target.id) {
        setConfigPluginId(null)
      }
      setUninstallTarget(null)
      notifications.show({
        color: 'teal',
        message: `已卸载扩展「${target.name}」`,
      })
    } catch (err) {
      notifications.show({
        color: 'red',
        message: err instanceof Error ? err.message : `卸载扩展「${target.name}」失败`,
      })
    } finally {
      setUninstalling(false)
    }
  }

  const catalogEntries = useMemo<CatalogEntry[]>(() => {
    const entries: CatalogEntry[] = [
      ...BUILTIN_AGENT_PLUGINS.map((descriptor) => ({
        id: descriptor.id,
        category: 'agent' as PluginCategory,
        searchText: [
          descriptor.id,
          descriptor.kind,
          descriptor.title,
          descriptor.description,
          ...descriptor.searchKeywords,
        ].join(' ').toLowerCase(),
        isToggleable: true,
        render: () => (
          <AgentEnginePluginCard
            descriptor={descriptor}
            localStatus={localToolchain[descriptor.kind]}
            onRefreshToolchain={refreshLocalToolchain}
          />
        ),
      })),
      {
        id: 'toolchain-runtime-panel',
        category: 'runtime' as PluginCategory,
        searchText: '常用开发工具链 uv uvx node npm npx git ripgrep rg 安装 体检 工具 路径 runtime toolchain',
        isToggleable: false,
        fullWidth: true,
        render: () => (
          <ToolchainRuntimeCard
            onReportUpdated={(envId, report) => {
              if (envId !== 'local') return
              const mapped: Record<string, ToolchainItemStatus> = {}
              for (const item of report.items || []) mapped[item.id] = item
              setLocalToolchain(mapped)
            }}
          />
        ),
      },
      ...BUILTIN_SYSTEM_PLUGINS.filter((descriptor) => !managedExtensionIds.has(descriptor.id)).map((descriptor) => ({
        id: descriptor.id,
        category: descriptor.category,
        searchText: [
          descriptor.id,
          descriptor.title,
          descriptor.description,
          descriptor.capabilityLabel || '',
          descriptor.implementationName || '',
          ...(descriptor.configOptions || []).flatMap((opt) => (opt.options || []).map((choice) => choice.label)),
          ...descriptor.searchKeywords,
        ].join(' ').toLowerCase(),
        isToggleable: true,
        render: () => <SystemPluginCard descriptor={descriptor} />,
      })),
      {
        id: VOICE_INPUT_PLUGIN_ID,
        category: 'office',
        searchText: '语音输入与听写 r2t2 本地流式 whisper 云端 语音 模型 录音 voice',
        isToggleable: true,
        render: () => <VoiceInputPluginCard />,
      },
      {
        id: VOICE_TTS_PLUGIN_ID,
        category: 'office',
        searchText: '语音合成与播报 tts 文字转语音 kokoro qwen-tts 识海 朗读 离线 云端 音色 speech',
        isToggleable: true,
        render: () => <VoiceTTSPluginCard />,
      },
      ...viewers.map((viewer) => ({
        id: viewer.id,
        category: resolveViewerCategory(viewer),
        searchText: [
          viewer.id,
          viewer.title,
          viewer.description || '',
          viewer.capabilityLabel || '',
          viewer.implementationName || '',
          ...(viewer.id === BROWSER_VIEWER_PLUGIN_ID ? ['browser use', 'system one', '浏览器', '镜像'] : []),
          ...(viewer.configOptions || []).flatMap((opt) => (opt.options || []).map((choice) => choice.label)),
          ...(viewer.extensions || []),
        ].join(' ').toLowerCase(),
        isToggleable: true,
        render: () => <PluginCard viewer={viewer} onOpenConfig={(id) => setConfigPluginId(id)} />,
      })),
      ...appearance.skins.map((skin) => {
        const active = appearance.activeSkinId === skin.id
        return {
          id: `skin:${skin.id}`,
          category: 'appearance' as PluginCategory,
          searchText: `${skin.id} ${skin.pluginId} ${skin.name} ${skin.description || ''} 皮肤 主题 skin theme`.toLowerCase(),
          isToggleable: true,
          isEnabled: active,
          render: () => (
            <AppearanceSkinPluginCard
              skin={skin}
              active={active}
              onSelect={() => {
                const applied = appearanceRegistry.setActiveSkin(skin.id, { persistLocal: true })
                setPluginConfigPatch(THEME_APPEARANCE_PLUGIN_ID, { skinId: applied })
                notifications.show({ color: 'teal', message: `已切换界面皮肤：${skin.name}` })
              }}
            />
          ),
        }
      }),
      ...appearance.iconPacks.map((pack) => {
        const active = appearance.activeIconPackId === pack.id
        return {
          id: `icon-pack:${pack.id}`,
          category: 'appearance' as PluginCategory,
          searchText: `${pack.id} ${pack.pluginId} ${pack.name} ${pack.description || ''} 图标 图标包 icon pack`.toLowerCase(),
          isToggleable: true,
          isEnabled: active,
          render: () => (
            <AppearanceIconPackPluginCard
              pack={pack}
              active={active}
              onSelect={() => {
                const applied = appearanceRegistry.setActiveIconPack(pack.id, { persistLocal: true })
                setPluginConfigPatch(THEME_APPEARANCE_PLUGIN_ID, { iconPackId: applied })
                notifications.show({ color: 'teal', message: `已切换图标主题：${pack.name}` })
              }}
            />
          ),
        }
      }),
      ...managedExtensions.map((plugin) => {
        const isExternal = plugin.source === 'external'
        const isSignedExternal = isExternal && plugin.signature_verified === true
        const loadedViewer =
          artifactViewerRegistry.getViewerById(plugin.id) ||
          artifactViewerRegistry.getAllViewers().find((v) => v.pluginId === plugin.id)
        const viewerKeywords = (plugin.contributes?.viewers || []).flatMap((v) => [
          v.id,
          v.title,
          v.description || '',
          ...(v.extensions || []),
          ...(v.mime_types || []),
        ])
        const loadedViewerKeywords = loadedViewer
          ? [
              loadedViewer.title,
              loadedViewer.description || '',
              loadedViewer.capabilityLabel || '',
              loadedViewer.implementationName || '',
              ...(loadedViewer.configOptions || []).flatMap((opt) =>
                (opt.options || []).map((choice) => choice.label),
              ),
              ...(loadedViewer.extensions || []),
            ]
          : []
        const pageKeywords = (plugin.contributes?.pages || []).flatMap((p) => [p.id, p.title])
        const appearanceKeywords = [
          ...(plugin.contributes?.skins || []).flatMap((s) => [s.id, s.name, '皮肤', 'skin']),
          ...(plugin.contributes?.icon_packs || []).flatMap((p) => [p.id, p.name, '图标', 'icon']),
        ]
        return {
          id: plugin.id,
          category: resolveExtensionCategory(plugin.category),
          searchText: [
            plugin.id,
            plugin.name,
            plugin.description || '',
            plugin.author || '',
            plugin.category || '',
            ...viewerKeywords,
            ...loadedViewerKeywords,
            ...pageKeywords,
            ...appearanceKeywords,
            isExternal
              ? '第三方 外部扩展 external'
              : plugin.frontend?.mode === 'esm'
                ? '官方 热加载 official esm'
                : '官方 内置 official builtin',
          ].join(' ').toLowerCase(),
          isToggleable: true,
          isExternal,
          isSignedExternal,
          hideInOfficeMode: !isExternal && isOfficialExtensionHiddenInOfficeMode(plugin),
          isEnabled: plugin.enabled,
          render: () => (
            <ExtensionPluginCard
              plugin={plugin}
              esmState={esmStates[plugin.id]}
              onToggle={handleToggleExternal}
              onOpenConfig={(id) => setConfigPluginId(id)}
              onViewPermissions={(target) => setPermissionModal({ plugin: target, mode: 'view' })}
              onRestart={handleRestartExternal}
              onReloadEsm={handleReloadEsmExtension}
              onRequestUninstall={(target) => setUninstallTarget(target)}
            />
          ),
        }
      }),
    ]
    return entries
  }, [
    appearance.activeIconPackId,
    appearance.activeSkinId,
    appearance.iconPacks,
    appearance.skins,
    setPluginConfigPatch,
    viewers,
    viewerRegistryVersion,
    localToolchain,
    managedExtensions,
    managedExtensionIds,
    esmStates,
    refreshLocalToolchain,
    handleToggleExternal,
    handleRestartExternal,
    handleReloadEsmExtension,
  ])

  const normalizedQuery = query.trim().toLowerCase()
  const visibleCatalogEntries = useMemo(() => {
    if (isOfficeLocked) {
      return catalogEntries.filter((entry) => {
        if (entry.isExternal && !entry.isSignedExternal) return false
        if (entry.hideInOfficeMode) return false
        if (ADVANCED_ONLY_WORKSPACE_IDS.has(entry.id)) return false
        return BASIC_PLUGIN_CATEGORIES.has(entry.category) || BASIC_EXTRA_PLUGIN_IDS.has(entry.id)
      })
    }
    if (!isBasicMode || normalizedQuery) return catalogEntries
    return catalogEntries.filter((entry) => {
      if (entry.hideInOfficeMode) return false
      if (ADVANCED_ONLY_WORKSPACE_IDS.has(entry.id)) return false
      return BASIC_PLUGIN_CATEGORIES.has(entry.category) || BASIC_EXTRA_PLUGIN_IDS.has(entry.id)
    })
  }, [catalogEntries, isBasicMode, isOfficeLocked, normalizedQuery])

  const hiddenAdvancedCount = catalogEntries.length - visibleCatalogEntries.length

  const filteredEntries = useMemo(() => {
    if (!normalizedQuery) return visibleCatalogEntries
    return visibleCatalogEntries.filter((entry) => entry.searchText.includes(normalizedQuery))
  }, [visibleCatalogEntries, normalizedQuery])

  const entriesByCategory = useMemo(() => {
    const grouped: Record<PluginCategory, CatalogEntry[]> = {
      agent: [],
      development: [],
      office: [],
      workspace: [],
      appearance: [],
      diagram: [],
      media: [],
      runtime: [],
    }
    for (const entry of filteredEntries) {
      grouped[entry.category].push(entry)
    }
    return grouped
  }, [filteredEntries])

  const visibleCategories = useMemo(
    () =>
      isBasicMode && !normalizedQuery
        ? PLUGIN_CATEGORIES.filter((cat) => entriesByCategory[cat.id].length > 0)
        : PLUGIN_CATEGORIES,
    [entriesByCategory, isBasicMode, normalizedQuery],
  )

  const tabs = useMemo(
    () => [
      { id: 'all' as PluginTabId, label: isBasicMode && !normalizedQuery ? '常用功能' : '全部', count: filteredEntries.length },
      ...visibleCategories.map((cat) => ({
        id: cat.id as PluginTabId,
        label: cat.label,
        count: entriesByCategory[cat.id].length,
      })),
      { id: 'marketplace' as PluginTabId, label: '插件商店', count: null as number | null },
    ],
    [filteredEntries.length, entriesByCategory, visibleCategories, isBasicMode, normalizedQuery],
  )

  useEffect(() => {
    if (!routeQuery.enabled) return
    if (tabs.some((t) => t.id === urlPluginTab)) {
      setActiveTab(urlPluginTab)
    }
  }, [routeQuery.enabled, tabs, urlPluginTab])

  useEffect(() => {
    if (!tabs.some((t) => t.id === activeTab)) {
      setActiveTab('all')
    }
  }, [activeTab, tabs])

  const selectTab = (nextId: PluginTabId, scrollTab = true) => {
    setActiveTab(nextId)
    routeQuery.patchParams({
      [pluginTabParamKey]: nextId === 'all' ? null : nextId,
    })
    if (scrollTab && tablistRef.current) {
      const btn = tablistRef.current.querySelector<HTMLButtonElement>(`[data-tab-id="${nextId}"]`)
      btn?.scrollIntoView?.({ block: 'nearest', inline: 'nearest' })
    }
  }

  // Sync tab selection when native find-in-page reveals a hidden="until-found" panel.
  useEffect(() => {
    const cleanups: Array<() => void> = []
    for (const tab of tabs) {
      const panel = panelRefs.current[tab.id]
      if (!panel) continue
      const onBeforeMatch = () => selectTab(tab.id, true)
      panel.addEventListener('beforematch', onBeforeMatch)
      cleanups.push(() => panel.removeEventListener('beforematch', onBeforeMatch))
    }
    return () => { cleanups.forEach((fn) => fn()) }
  }, [tabs])

  const handleTabKeyDown = (event: React.KeyboardEvent<HTMLDivElement>) => {
    if ('focusGroup' in HTMLElement.prototype) return
    const list = tablistRef.current
    if (!list) return
    const buttons = Array.from(list.querySelectorAll<HTMLButtonElement>('[role="tab"]'))
    const idx = buttons.indexOf(document.activeElement as HTMLButtonElement)
    if (idx < 0 || buttons.length === 0) return

    let nextIdx = -1
    if (event.key === 'ArrowRight') nextIdx = (idx + 1) % buttons.length
    else if (event.key === 'ArrowLeft') nextIdx = (idx - 1 + buttons.length) % buttons.length
    else if (event.key === 'Home') nextIdx = 0
    else if (event.key === 'End') nextIdx = buttons.length - 1
    else return

    event.preventDefault()
    const target = buttons[nextIdx]
    const targetId = target?.dataset.tabId as PluginTabId | undefined
    target?.focus()
    if (targetId) selectTab(targetId, true)
  }

  const builtinToggleableIds = [
    ...BUILTIN_AGENT_PLUGINS.map((p) => p.id),
    ...BUILTIN_SYSTEM_PLUGINS.filter((p) => !managedExtensionIds.has(p.id)).map((p) => p.id),
    VOICE_INPUT_PLUGIN_ID,
    VOICE_TTS_PLUGIN_ID,
    ...viewers.map((v) => v.id),
  ]
  const totalToggleableCount = builtinToggleableIds.length + managedExtensions.length
  const enabledCount =
    builtinToggleableIds.filter((id) => isPluginEnabled(id)).length +
    managedExtensions.filter((plugin) => plugin.enabled).length

  const handleRefreshAll = () => {
    void hydrate(true)
    void refreshExtensions()
    refreshLocalToolchain()
  }

  return (
    <div className="route-page plugins-page">
      <div className="plugins-page-inner">
        <div className="plugins-page-top">
        <div>
          <Title order={2} style={{ fontSize: 22, fontWeight: 650, letterSpacing: '-0.025em', color: 'var(--st-ink, var(--astr-text))' }}>
            {isOfficeLocked ? '内置功能开关' : '插件管理'}
          </Title>
          <Text size="sm" c="dimmed" mt={4}>
            {isOfficeLocked
              ? '当前为办公模式，仅展示安全易懂的官方内置办公与协作功能开关'
              : isBasicMode
                ? '按需开关办公与协作功能，保持工作区简洁'
                : '按能力分类管理全部工作台扩展、开发工具与本地运行时'}
          </Text>
        </div>

        <div className="plugins-page-search">
          <TextInput
            size="xs"
            placeholder="搜索插件、实现或文件类型…"
            aria-label="搜索插件"
            value={query}
            onChange={(e) => setQuery(e.currentTarget.value)}
            leftSection={<IconSearch size={14} />}
            rightSection={
              query ? (
                <ActionIcon size="xs" variant="subtle" color="gray" aria-label="清空搜索" onClick={() => setQuery('')}>
                  <IconX size={12} />
                </ActionIcon>
              ) : null
            }
            style={{ width: 220 }}
          />
          {!isBasicMode && (
            <>
              <Button
                size="xs"
                variant="light"
                color="indigo"
                leftSection={<IconPackageImport size={14} />}
                onClick={() => setInstallModalOpened(true)}
              >
                安装外部插件
              </Button>
              <Tooltip label="刷新插件列表" withArrow>
                <ActionIcon
                  size="sm"
                  variant="subtle"
                  color="gray"
                  aria-label="刷新插件列表"
                  loading={extensionsLoading}
                  onClick={handleRefreshAll}
                >
                  <IconRefresh size={15} />
                </ActionIcon>
              </Tooltip>
              <Text size="xs" c="dimmed" style={{ whiteSpace: 'nowrap', fontVariantNumeric: 'tabular-nums' }}>
                已启用 {enabledCount} / {totalToggleableCount}
              </Text>
            </>
          )}
        </div>
      </div>

      <div className="plugins-tabs-shell">
        <div
          ref={tablistRef}
          className="plugins-tablist"
          role="tablist"
          aria-label="插件分类"
          onKeyDown={handleTabKeyDown}
          {...({ focusgroup: 'tablist nomemory' } as Record<string, string>)}
        >
          {tabs.map((tab) => {
            const selected = activeTab === tab.id
            return (
              <button
                key={tab.id}
                type="button"
                id={`plugins-tab-${tab.id}`}
                data-tab-id={tab.id}
                role="tab"
                className="plugins-tab"
                aria-selected={selected}
                tabIndex={selected ? 0 : -1}
                {...(selected ? ({ focusgroupstart: '' } as Record<string, string>) : {})}
                onClick={() => selectTab(tab.id, true)}
              >
                {tab.id === 'marketplace' && <IconBuildingStore size={14} style={{ marginRight: 4 }} />}
                <span>{tab.label}</span>
                {tab.count !== null && <span className="plugins-tab-count">{tab.count}</span>}
              </button>
            )
          })}
        </div>
      </div>

      <div className="plugins-panels">
        {isBasicMode && hiddenAdvancedCount > 0 && !normalizedQuery && (
          <div className="st-inline-notice">
            <span style={{ display: 'inline-flex', alignItems: 'center', gap: 6 }}>
              <IconInfoCircle size={14} aria-hidden="true" />
              <span>
                {isOfficeLocked
                  ? '办公模式下开放官方办公协作、皮肤图标与已签名商店扩展，已自动屏蔽未签名外部进程插件与开发工具'
                  : `已隐藏 ${hiddenAdvancedCount} 项开发引擎、数据库与命令行底层插件`}
              </span>
            </span>
            {!isOfficeLocked && (
              <button type="button" className="st-text-link" onClick={() => setMode('advanced')}>
                <span>在高级配置中查看全部</span>
                <IconChevronRight size={14} aria-hidden="true" />
              </button>
            )}
          </div>
        )}
        {tabs.map((tab) => {
          const isSelected = activeTab === tab.id
          if (tab.id === 'marketplace') {
            return (
              <div
                key={tab.id}
                ref={(el) => { panelRefs.current[tab.id] = el }}
                role="tabpanel"
                className="plugins-tabpanel"
                aria-labelledby={`plugins-tab-${tab.id}`}
                hidden={isSelected ? undefined : ('until-found' as unknown as boolean)}
              >
                {isSelected && (
                  <div className="plugins-panel-inner">
                    <PluginMarketplaceView
                      query={query}
                      onInstalled={(plugin, requestEnable) => {
                        if (requestEnable) {
                          void handleToggleExternal(plugin, true)
                        }
                      }}
                      onSelectInstalled={(pluginId) => {
                        setQuery(pluginId)
                        selectTab('all', true)
                      }}
                    />
                  </div>
                )}
              </div>
            )
          }
          const sectionsToRender =
            tab.id === 'all'
              ? PLUGIN_CATEGORIES.filter((cat) => entriesByCategory[cat.id].length > 0)
              : PLUGIN_CATEGORIES.filter((cat) => cat.id === tab.id && entriesByCategory[cat.id].length > 0)

          return (
            <div
              key={tab.id}
              ref={(el) => { panelRefs.current[tab.id] = el }}
              role="tabpanel"
              className="plugins-tabpanel"
              aria-labelledby={`plugins-tab-${tab.id}`}
              hidden={isSelected ? undefined : ('until-found' as unknown as boolean)}
            >
              {isSelected && (
                <div className="plugins-panel-inner">
                  {sectionsToRender.length > 0 ? (
                    sectionsToRender.map((cat) => (
                      <CategorySection
                        key={cat.id}
                        meta={cat}
                        entries={entriesByCategory[cat.id]}
                        enabledPlugins={enabledPlugins}
                      />
                    ))
                  ) : (
                    <Paper withBorder radius="md" p="xl" ta="center" style={{ background: 'var(--astr-surface)' }}>
                      <Text size="sm" c="dimmed">
                        当前分类下没有匹配“{query.trim()}”的插件
                      </Text>
                    </Paper>
                  )}
                </div>
              )}
            </div>
          )
        })}
      </div>

      <PluginConfigDrawer
        opened={Boolean(configPluginId)}
        pluginId={configPluginId}
        onClose={() => setConfigPluginId(null)}
      />

      {!isOfficeLocked && (
        <InstallPluginModal
          opened={installModalOpened}
          onClose={() => setInstallModalOpened(false)}
          onInstalled={(plugin, requestEnable) => {
            if (requestEnable) {
              void handleToggleExternal(plugin, true)
            }
          }}
        />
      )}

      <PermissionGrantModal
        opened={Boolean(permissionModal)}
        plugin={permissionModal?.plugin || null}
        mode={permissionModal?.mode || 'grant'}
        pendingPermissions={permissionModal?.pendingPermissions}
        loading={permissionGranting}
        onConfirm={(perms) => {
          void handleConfirmPermissionGrant(perms)
        }}
        onClose={() => setPermissionModal(null)}
      />

      <Modal
        opened={Boolean(uninstallTarget)}
        onClose={() => setUninstallTarget(null)}
        size="sm"
        radius="lg"
        centered
        title="确认卸载外部插件"
      >
        <Stack gap="md">
          <Text size="sm" c="dimmed" style={{ lineHeight: 1.6 }}>
            确定要卸载第三方扩展「{uninstallTarget?.name}」吗？卸载后会停止其后台进程，并移除该扩展的安装目录、权限记录及保存的凭据。
          </Text>
          <Group justify="flex-end" gap="xs">
            <Button size="xs" variant="default" onClick={() => setUninstallTarget(null)}>
              取消
            </Button>
            <Button
              size="xs"
              color="red"
              loading={uninstalling}
              onClick={() => {
                void handleConfirmUninstall()
              }}
            >
              确认卸载
            </Button>
          </Group>
        </Stack>
      </Modal>
      </div>
    </div>
  )
}

export function PluginsPage() {
  return (
    <OptionalRouteQuery routePrefix={['/plugins', '/settings']}>
      {(routeQuery) => <PluginsPageContent routeQuery={routeQuery} />}
    </OptionalRouteQuery>
  )
}
