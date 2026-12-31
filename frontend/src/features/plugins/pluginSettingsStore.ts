import { create } from 'zustand'
import { notifications } from '@mantine/notifications'
import { api, type PluginSettingsResponse } from '../../api/client'
import { syncAccentFromPluginConfigs } from '../../themeAccent'
import { appearanceRegistry } from '../appearance/appearanceRegistry'
import { agentPluginIdForKind } from './agentEngineRegistry'

export const SIDEBAR_INTEGRATIONS_PLUGIN_ID = 'sidebar-integrations'
export const WORKSPACE_NOOSPHERE_PLUGIN_ID = 'workspace-noosphere'
export const WORKSPACE_NOOSPHERE_AVATAR_PLUGIN_ID = 'workspace-noosphere-avatar'

// Built-in / official plugins that default to OFF on fresh installs until explicitly enabled by the user.
// Keep aligned with plugins/official/*/plugin.json, app-server-go/internal/store/plugin_settings.go,
// and astrorder-mygo/internal/state/m2_nav.go.
export const DEFAULT_DISABLED_PLUGIN_IDS = new Set<string>([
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
])

export function isPluginEnabledInMap(
  pluginId: string,
  enabledPlugins: Record<string, boolean>,
): boolean {
  const val = enabledPlugins[pluginId]
  if (DEFAULT_DISABLED_PLUGIN_IDS.has(pluginId)) {
    return val === true
  }
  return val !== false
}

const LEGACY_STORAGE_KEY_ENABLED = 'astrorder:plugins:enabled'
const LEGACY_STORAGE_KEY_CONFIG = 'astrorder:plugins:config'
export const PLUGIN_SETTINGS_SYNC_KEY = 'astrorder:plugin-settings:sync'

function notifyPluginSettingsSync() {
  if (typeof localStorage === 'undefined') return
  try {
    localStorage.setItem(PLUGIN_SETTINGS_SYNC_KEY, String(Date.now()))
  } catch {}
}

export interface PluginSettingsState {
  // pluginId -> boolean (是否启用，缺省视为 true)
  enabledPlugins: Record<string, boolean>
  // pluginId -> { optionKey: value }
  pluginConfigs: Record<string, Record<string, unknown>>
  hydrated: boolean
  hydrateFailed: boolean
  loading: boolean
  hydrate: (force?: boolean) => Promise<void>
  togglePlugin: (pluginId: string, enabled?: boolean) => void
  setPluginConfig: (pluginId: string, key: string, value: unknown) => void
  setPluginConfigPatch: (pluginId: string, patch: Record<string, unknown>) => void
  syncExtensionConfigLocal: (pluginId: string, values: Record<string, unknown>, broadcast?: boolean) => void
  isPluginEnabled: (pluginId: string) => boolean
  isAgentEnabled: (kind?: string | null) => boolean
  getPluginConfig: <T = unknown>(pluginId: string, key: string, fallback?: T) => T
  reset: () => void
}

function readLegacyLocalStorage(): { enabled: Record<string, boolean>; configs: Record<string, Record<string, unknown>>; hasAny: boolean } {
  let enabled: Record<string, boolean> = {}
  let configs: Record<string, Record<string, unknown>> = {}
  if (typeof localStorage === 'undefined') {
    return { enabled, configs, hasAny: false }
  }
  try {
    const rawEnabled = localStorage.getItem(LEGACY_STORAGE_KEY_ENABLED)
    if (rawEnabled) {
      const parsed = JSON.parse(rawEnabled)
      if (parsed && typeof parsed === 'object') enabled = parsed
    }
  } catch {}
  try {
    const rawConfigs = localStorage.getItem(LEGACY_STORAGE_KEY_CONFIG)
    if (rawConfigs) {
      const parsed = JSON.parse(rawConfigs)
      if (parsed && typeof parsed === 'object') configs = parsed
    }
  } catch {}
  const hasAny = Object.keys(enabled).length > 0 || Object.keys(configs).length > 0
  return { enabled, configs, hasAny }
}

function clearLegacyLocalStorage() {
  if (typeof localStorage === 'undefined') return
  try {
    localStorage.removeItem(LEGACY_STORAGE_KEY_ENABLED)
    localStorage.removeItem(LEGACY_STORAGE_KEY_CONFIG)
  } catch {}
}

let writeQueue: Promise<void> = Promise.resolve()
let hydrateInFlight: Promise<void> | null = null

function applyResponse(data: PluginSettingsResponse): Pick<PluginSettingsState, 'enabledPlugins' | 'pluginConfigs'> {
  const configs = data?.configs && typeof data.configs === 'object' ? { ...data.configs } : {}
  syncAccentFromPluginConfigs(configs)
  appearanceRegistry.syncFromPluginConfigs(configs)
  return {
    enabledPlugins: data?.enabled && typeof data.enabled === 'object' ? { ...data.enabled } : {},
    pluginConfigs: configs,
  }
}

export const usePluginSettingsStore = create<PluginSettingsState>((set, get) => ({
  enabledPlugins: {},
  pluginConfigs: {},
  hydrated: false,
  hydrateFailed: false,
  loading: false,

  hydrate: async (force = false) => {
    if (!force && get().hydrated) return
    if (hydrateInFlight) return hydrateInFlight
    set({ loading: true, hydrateFailed: false })
    hydrateInFlight = (async () => {
      try {
        const legacy = readLegacyLocalStorage()
        let response: PluginSettingsResponse
        if (legacy.hasAny) {
          response = await api.updatePluginSettings({
            enabled: legacy.enabled,
            configs: legacy.configs,
            import_only: true,
          })
          clearLegacyLocalStorage()
        } else {
          response = await api.getPluginSettings()
        }
        set({ ...applyResponse(response), hydrated: true, hydrateFailed: false, loading: false })
      } catch {
        set({ loading: false, hydrateFailed: true })
      } finally {
        hydrateInFlight = null
      }
    })()
    return hydrateInFlight
  },

  togglePlugin: (pluginId: string, enabled?: boolean) => {
    const prevEnabled = get().enabledPlugins
    const nextVal = enabled !== undefined ? enabled : !get().isPluginEnabled(pluginId)
    const nextEnabled = { ...prevEnabled, [pluginId]: nextVal }
    set({ enabledPlugins: nextEnabled })
    writeQueue = writeQueue.then(async () => {
      try {
        const response = await api.updatePluginSettings({ enabled: { [pluginId]: nextVal } })
        set({ ...applyResponse(response), hydrated: true })
        notifyPluginSettingsSync()
      } catch (error) {
        set({ enabledPlugins: prevEnabled })
        notifications.show({
          color: 'red',
          message: `保存插件开关失败：${error instanceof Error ? error.message : '请重试'}`,
        })
      }
    })
  },

  setPluginConfig: (pluginId: string, key: string, value: unknown) => {
    get().setPluginConfigPatch(pluginId, { [key]: value })
  },

  setPluginConfigPatch: (pluginId: string, patch: Record<string, unknown>) => {
    const prevConfigs = get().pluginConfigs
    const pluginConf = prevConfigs[pluginId] || {}
    const nextConfigs = { ...prevConfigs, [pluginId]: { ...pluginConf, ...patch } }
    set({ pluginConfigs: nextConfigs })
    writeQueue = writeQueue.then(async () => {
      try {
        const response = await api.updatePluginSettings({ configs: { [pluginId]: patch } })
        set({ ...applyResponse(response), hydrated: true })
        notifyPluginSettingsSync()
      } catch (error) {
        set({ pluginConfigs: prevConfigs })
        notifications.show({
          color: 'red',
          message: `保存插件配置失败：${error instanceof Error ? error.message : '请重试'}`,
        })
      }
    })
  },

  syncExtensionConfigLocal: (pluginId: string, values: Record<string, unknown>, broadcast = false) => {
    if (!pluginId || !values || typeof values !== 'object') return
    set((state) => ({
      pluginConfigs: {
        ...state.pluginConfigs,
        [pluginId]: {
          ...(state.pluginConfigs[pluginId] || {}),
          ...values,
        },
      },
    }))
    if (broadcast) {
      notifyPluginSettingsSync()
    }
  },

  isPluginEnabled: (pluginId: string) => isPluginEnabledInMap(pluginId, get().enabledPlugins),

  isAgentEnabled: (kind?: string | null) => {
    const pluginId = agentPluginIdForKind(kind)
    if (!pluginId) return true
    return get().enabledPlugins[pluginId] !== false
  },

  getPluginConfig: <T = unknown>(pluginId: string, key: string, fallback?: T): T => {
    const pluginConf = get().pluginConfigs[pluginId]
    if (pluginConf && pluginConf[key] !== undefined) {
      return pluginConf[key] as T
    }
    return fallback as T
  },

  reset: () => {
    hydrateInFlight = null
    writeQueue = Promise.resolve()
    set({ enabledPlugins: {}, pluginConfigs: {}, hydrated: false, hydrateFailed: false, loading: false })
  },
}))
