import {
  ChannelBridgeIcon,
  ChatCircleDotsIcon,
  CpuIcon,
  GearSixIcon,
  PuzzlePieceIcon,
  RobotIcon,
  SidebarCollapseIcon,
  SidebarExpandIcon,
  TrayIcon,
  WebSentinelIcon,
} from './workbenchIcons'
import { IconChevronDown, IconChevronUp, IconPin, IconPlus } from '@tabler/icons-react'
import { ActionIcon, Center, HoverCard, Loader, Modal, NavLink, Stack, Text, Tooltip } from '@mantine/core'
import { notifications } from '@mantine/notifications'
import { useQuery } from '@tanstack/react-query'
import { lazy, Suspense, useCallback, useEffect, useId, useMemo, useState } from 'react'
import { NavLink as RouterNavLink, useLocation, useNavigate } from 'react-router-dom'
import { api, type IntegrationItem, type OcxUsageResponse } from '../api/client'
import type { Agent, Project, Session } from '../domain/types'
import './arcSidebar.css'
import '../features/integrations/integrations.css'
import { SettingsDrawerScope } from './SettingsDrawer'
import { normalizeSettingsTab } from '../features/settings/settingsTabs'
import { OPEN_ONBOARDING_WIZARD_EVENT } from '../features/office/onboardingEvents'
import { useShortcutHandlers } from '../features/shortcuts/shortcuts'
import { formatTokens, getModelColor } from '../features/analytics/usageFormat'
import { SessionRail } from './SessionRail'
import { BotGroupRail } from './BotGroupRail'
import { useAstrorderStore } from '../state/store'
import { groupHasActiveTask } from '../domain/groupActivity'
import { GroupTaskIndicator } from './GroupTaskIndicator'
import { WorkspaceThemeToggle } from './WorkspaceThemeToggle'
import { connectionName } from './AgentSessionFilter'
import { scopeKey } from '../domain/semantics'
import { SessionAccountsHoverCard } from '../features/agentAccounts/SessionAccountsHoverCard'
import { accountPlatformMeta } from '../features/agentAccounts/agyAccountsApi'
import { sessionAccountTarget } from '../features/agentAccounts/AgyQuotaRefreshProvider'
import {
  SIDEBAR_INTEGRATIONS_PLUGIN_ID,
  WORKSPACE_AGENT_ACCOUNTS_PLUGIN_ID,
  WORKSPACE_ANALYTICS_GATEWAY_PLUGIN_ID,
  WORKSPACE_BACKUPS_PLUGIN_ID,
  WORKSPACE_COLLAB_STAGE_PLUGIN_ID,
  WORKSPACE_DIGEST_PLUGIN_ID,
  WORKSPACE_GROUPS_PLUGIN_ID,
  WORKSPACE_LEARNING_RADAR_PLUGIN_ID,
  WORKSPACE_MEETINGS_PLUGIN_ID,
  WORKSPACE_MONITOR_PLUGIN_ID,
  WORKSPACE_NOOSPHERE_AVATAR_PLUGIN_ID,
  WORKSPACE_NOOSPHERE_PLUGIN_ID,
} from '../features/plugins/builtinPlugins'
import { NOOSPHERE_HOME_BOUND_CACHE_KEY } from '../features/chat/noosphereHomeKeys'
import { usePluginSettingsStore } from '../features/plugins/pluginSettingsStore'
import { registerBuiltinWorkspacePages } from '../features/extensions/builtinWorkspacePages'
import { extensionRegistry, useExtensionRegistryVersion } from '../features/extensions/extensionRegistry'
import {
  resolveExtensionPagePath,
  type ExtensionPageIcon,
  type ExtensionPageRegistration,
} from '../features/extensions/types'
import { useIntegrationsStore } from '../features/integrations/integrationStore'
import { IntegrationIcon } from '../features/integrations/integrationIcons'

const SettingsWorkbench = lazy(() =>
  import('../features/settings/SettingsWorkbench').then((m) => ({ default: m.SettingsWorkbench })),
)
const IntegrationFormModal = lazy(() =>
  import('../features/integrations/IntegrationFormModal').then((m) => ({ default: m.IntegrationFormModal })),
)
import { useActionInbox } from '../features/inbox/useActionInbox'
import { useMeetingSessionStore } from '../features/meetings/meetingSessionStore'
import { useUserIdle } from '../hooks/useUserIdle'
import {
  DEV_ONLY_PRIMARY_NAV_IDS,
  setAppProfile,
  useAppProfile,
} from '../features/office/appProfile'
import { IconBriefcase, IconCode } from '@tabler/icons-react'

registerBuiltinWorkspacePages()

const SIDEBAR_PRIMARY_NAV_CONFIG_KEY = 'sidebar-primary-nav'
const SIDEBAR_PRIMARY_NAV_STORAGE_KEY = 'astrorder:sidebar-primary-nav-order'
const SIDEBAR_PRIMARY_NAV_FOLD_STORAGE_KEY = 'astrorder:sidebar-primary-nav-fold'
const PRIMARY_NAV_DRAG_MIME = 'application/x-astrorder-primary-nav'
const COMPACT_VIEWPORT_HEIGHT_PX = 880
const COLLAPSED_PRIMARY_NAV_LIMIT = 4

function readStoredNavFold(): 'collapsed' | 'expanded' | null {
  if (typeof localStorage === 'undefined') return null
  try {
    const val = localStorage.getItem(SIDEBAR_PRIMARY_NAV_FOLD_STORAGE_KEY)
    return val === 'collapsed' || val === 'expanded' ? val : null
  } catch {
    return null
  }
}

function writeStoredNavFold(val: 'collapsed' | 'expanded') {
  if (typeof localStorage === 'undefined') return
  try {
    localStorage.setItem(SIDEBAR_PRIMARY_NAV_FOLD_STORAGE_KEY, val)
  } catch {}
}

function isShortViewportHeight(): boolean {
  if (typeof window === 'undefined') return false
  return window.innerHeight > 0 && window.innerHeight <= COMPACT_VIEWPORT_HEIGHT_PX
}

interface SidebarNavItem {
  id: string
  to: string
  label: string
  icon: ExtensionPageIcon
  pluginId?: string
  hideInOfficeMode?: boolean
  hasSecondaryPanel?: boolean
  source?: 'core' | 'builtin' | 'esm'
  useDuotoneIcon?: boolean
}

const CORE_NAV_ITEMS: SidebarNavItem[] = [
  { id: 'chat', to: '/chat', label: '会话', icon: ChatCircleDotsIcon, hasSecondaryPanel: true, source: 'core', useDuotoneIcon: true },
  { id: 'bots', to: '/bots', label: 'Bot', icon: RobotIcon, hasSecondaryPanel: false, source: 'core', useDuotoneIcon: true },
  { id: 'inbox', to: '/inbox', label: '待办', icon: TrayIcon, hasSecondaryPanel: false, source: 'core', useDuotoneIcon: true },
]

// Official workspace pages ship as hot-loaded ESM plugins in production (`source: 'esm'`),
// while keeping canonical nav IDs so hover cards (analytics usage, account quota), badges,
// drag-to-monitor, duotone workbench icons, and saved nav order work identically to core tabs.
const STANDARD_WORKSPACE_PAGE_BY_PLUGIN = new Map<string, string>([
  [WORKSPACE_NOOSPHERE_PLUGIN_ID, 'noosphere'],
  [WORKSPACE_MONITOR_PLUGIN_ID, 'monitor'],
  [WORKSPACE_COLLAB_STAGE_PLUGIN_ID, 'studio'],
  [WORKSPACE_GROUPS_PLUGIN_ID, 'groups'],
  [WORKSPACE_ANALYTICS_GATEWAY_PLUGIN_ID, 'analytics'],
  [WORKSPACE_BACKUPS_PLUGIN_ID, 'backups'],
  [WORKSPACE_AGENT_ACCOUNTS_PLUGIN_ID, 'agentAccounts'],
  [WORKSPACE_DIGEST_PLUGIN_ID, 'digest'],
  [WORKSPACE_MEETINGS_PLUGIN_ID, 'meetings'],
  [WORKSPACE_LEARNING_RADAR_PLUGIN_ID, 'learning'],
])

const STANDARD_WORKSPACE_LEGACY_EXT_ID_MAP = new Map<string, string>(
  Array.from(STANDARD_WORKSPACE_PAGE_BY_PLUGIN.entries()).map(([pluginId, pageId]) => [
    `ext:${pluginId}:${pageId}`,
    pageId,
  ]),
)

function isStandardWorkspacePage(page: ExtensionPageRegistration): boolean {
  return page.source === 'builtin' || STANDARD_WORKSPACE_PAGE_BY_PLUGIN.get(page.pluginId) === page.id
}

function extensionPageNavId(page: ExtensionPageRegistration): string {
  return isStandardWorkspacePage(page) ? page.id : `ext:${page.pluginId}:${page.id}`
}

function buildSidebarNavItems(pages: ExtensionPageRegistration[]): SidebarNavItem[] {
  const items: SidebarNavItem[] = [...CORE_NAV_ITEMS]
  for (const page of pages) {
    if (page.showInSidebar === false) continue
    const standardWorkspace = isStandardWorkspacePage(page)
    const navIcon =
      page.pluginId === 'colab-compute'
        ? CpuIcon
        : page.pluginId === 'im-bridge'
          ? ChannelBridgeIcon
          : page.pluginId === 'web-sentinel'
            ? WebSentinelIcon
            : (page.icon || PuzzlePieceIcon)
    items.push({
      id: extensionPageNavId(page),
      to: resolveExtensionPagePath(page),
      label: page.navLabel || page.title,
      icon: navIcon,
      pluginId: page.pluginId,
      hideInOfficeMode: page.hideInOfficeMode,
      hasSecondaryPanel: page.hasSecondaryPanel,
      source: page.source || 'esm',
      useDuotoneIcon: standardWorkspace || page.pluginId === 'colab-compute' || page.pluginId === 'im-bridge' || page.pluginId === 'web-sentinel',
    })
  }
  return items
}

function readStoredPrimaryNavOrder(): string[] {
  if (typeof localStorage === 'undefined') return []
  try {
    const raw = localStorage.getItem(SIDEBAR_PRIMARY_NAV_STORAGE_KEY)
    if (!raw) return []
    const parsed = JSON.parse(raw)
    return Array.isArray(parsed) ? parsed.filter((x): x is string => typeof x === 'string') : []
  } catch {
    return []
  }
}

function writeStoredPrimaryNavOrder(order: string[]) {
  if (typeof localStorage === 'undefined') return
  try {
    localStorage.setItem(SIDEBAR_PRIMARY_NAV_STORAGE_KEY, JSON.stringify(order))
  } catch {}
}

export function normalizePrimaryNavOrder(savedOrder: string[] | undefined, availableIds?: string[]): string[] {
  const defaultIds =
    availableIds && availableIds.length > 0
      ? availableIds
      : buildSidebarNavItems(extensionRegistry.getAllPages()).map((item) => item.id)
  if (!Array.isArray(savedOrder) || savedOrder.length === 0) return defaultIds
  const valid = new Set(defaultIds)
  const seen = new Set<string>()
  const result: string[] = []
  for (const rawId of savedOrder) {
    const id = STANDARD_WORKSPACE_LEGACY_EXT_ID_MAP.get(rawId) ?? rawId
    if (valid.has(id) && !seen.has(id)) {
      seen.add(id)
      result.push(id)
    }
  }
  for (const id of defaultIds) {
    if (!seen.has(id)) {
      result.push(id)
    }
  }
  return result
}

function TodayUsagePreview({ data, pending, error, updatedAt }: {
  data?: OcxUsageResponse
  pending: boolean
  error: boolean
  updatedAt: number
}) {
  const now = new Date()
  const today = `${now.getFullYear()}-${String(now.getMonth() + 1).padStart(2, '0')}-${String(now.getDate()).padStart(2, '0')}`
  const day = data?.range === 'today' ? { requests: Number(data.summary.requests || 0), totalTokens: Number(data.summary.totalTokens || 0), models: data.models } : data?.days.find(row => row.date === today)
  const byModel = new Map<string, { model: string; totalTokens: number; providers: Set<string> }>()
  for (const row of day?.models || []) {
    if (!Number.isFinite(row.totalTokens)) continue
    const model = row.model || 'unknown'
    const entry = byModel.get(model) || { model, totalTokens: 0, providers: new Set<string>() }
    entry.totalTokens += row.totalTokens
    if (row.provider) entry.providers.add(row.provider)
    byModel.set(model, entry)
  }
  const models = [...byModel.values()].sort((a, b) => b.totalTokens - a.totalTokens)
  return (
    <div className="sidebar-usage-preview">
      <div className="sidebar-usage-heading">
        <strong>今日模型用量</strong>
        {updatedAt > 0 && <span>更新于 {new Date(updatedAt).toLocaleTimeString('zh-CN', { hour: '2-digit', minute: '2-digit' })}</span>}
      </div>
      {day ? (
        <>
          <div className="sidebar-usage-summary">
            <span>{day.requests.toLocaleString('zh-CN')} 次请求</span>
            <strong>{formatTokens(day.totalTokens)} Token</strong>
          </div>
          <div className="sidebar-usage-models">
            {models.length ? models.map(row => (
              <div className="sidebar-usage-model" key={row.model}>
                <span className="sidebar-usage-model-name" title={`${row.model} · ${[...row.providers].join('、')}`}>
                  <i style={{ background: getModelColor(row.model) }} />
                  <span>{row.model}</span>
                </span>
                <strong>{formatTokens(row.totalTokens)}</strong>
              </div>
            )) : <span className="sidebar-usage-state">暂无模型用量</span>}
          </div>
          {error && <span className="sidebar-usage-state">更新失败，显示上次数据</span>}
        </>
      ) : <span className="sidebar-usage-state">{pending ? '正在读取今日用量…' : error ? '今日用量暂不可用' : '今天暂无用量'}</span>}
    </div>
  )
}

function addSessionToMonitor(sessionKey: string, title?: string) {
  try {
    const raw = localStorage.getItem('astrorder:monitor-sessions')
    const current: string[] = raw ? JSON.parse(raw) : []
    const excludedValues: string[] = JSON.parse(localStorage.getItem('astrorder:monitor-excluded-sessions') || '[]')
    const wasExcluded = excludedValues.includes(sessionKey)
    if (!current.includes(sessionKey) || wasExcluded) {
      const next = current.includes(sessionKey) ? current : [...current, sessionKey]
      localStorage.setItem('astrorder:monitor-sessions', JSON.stringify(next))
      for (const storageKey of ['astrorder:monitor-auto-sessions', 'astrorder:monitor-excluded-sessions']) {
        const values: string[] = JSON.parse(localStorage.getItem(storageKey) || '[]')
        localStorage.setItem(storageKey, JSON.stringify(values.filter(key => key !== sessionKey)))
      }
      window.dispatchEvent(new CustomEvent('astrorder:monitor-sessions-changed', { detail: next }))
      notifications.show({
        color: 'teal',
        message: `已将“${title || '会话'}”加入矩阵`,
      })
    } else {
      notifications.show({
        color: 'blue',
        message: `“${title || '会话'}”已在矩阵中`,
      })
    }
  } catch {}
}

export function Sidebar({
  sessions,
  agents,
  projects = [],
  activeSessionKey,
  chatReturnPath = '/chat',
  onSelectSession,
  onNavigate,
  panelCollapsed = false,
  isPeeking = false,
  onTogglePanelCollapse,
  onPeekEnter,
  onPeekLeave,
  onDismissPeek,
}: {
  sessions: Session[]
  agents: Record<string, Agent>
  projects?: Project[]
  activeSessionKey?: string
  chatReturnPath?: string
  onSelectSession: (session: Session) => void
  onNavigate?: () => void
  panelCollapsed?: boolean
  isPeeking?: boolean
  onTogglePanelCollapse?: () => void
  onPeekEnter?: () => void
  onPeekLeave?: () => void
  onDismissPeek?: () => void
}) {
  const location = useLocation()
  const navigate = useNavigate()
  const skyId = useId()
  const [settingsOpened, setSettingsOpened] = useState(false)
  const [settingsTab, setSettingsTab] = useState<string>('general')
  const [addIntegrationOpened, setAddIntegrationOpened] = useState(false)
  const [draggingIntegrationId, setDraggingIntegrationId] = useState<string | null>(null)
  const [dragOverIntegration, setDragOverIntegration] = useState<{ id: string; pos: 'before' | 'after' } | null>(null)
  const [draggingNavId, setDraggingNavId] = useState<string | null>(null)
  const [dragOverNav, setDragOverNav] = useState<{ id: string; pos: 'before' | 'after' } | null>(null)
  const [localNavOrder, setLocalNavOrder] = useState<string[]>(() => readStoredPrimaryNavOrder())
  const [manualNavFold, setManualNavFold] = useState<'collapsed' | 'expanded' | null>(() => readStoredNavFold())
  const [shortViewport, setShortViewport] = useState<boolean>(() => isShortViewportHeight())

  useEffect(() => {
    if (typeof window === 'undefined') return
    const onResize = () => setShortViewport(isShortViewportHeight())
    window.addEventListener('resize', onResize)
    return () => window.removeEventListener('resize', onResize)
  }, [])
  const registryVersion = useExtensionRegistryVersion()
  const enabledPlugins = usePluginSettingsStore((s) => s.enabledPlugins)
  const configuredNavOrder = usePluginSettingsStore((s) => s.pluginConfigs[SIDEBAR_PRIMARY_NAV_CONFIG_KEY]?.order)
  const setPluginConfig = usePluginSettingsStore((s) => s.setPluginConfig)
  const integrationsPluginEnabled = usePluginSettingsStore((s) => s.isPluginEnabled(SIDEBAR_INTEGRATIONS_PLUGIN_ID))
  const noosphereEnabled = usePluginSettingsStore((s) => s.isPluginEnabled(WORKSPACE_NOOSPHERE_PLUGIN_ID))
  const noosphereAvatarEnabled = usePluginSettingsStore(
    (s) =>
      s.isPluginEnabled(WORKSPACE_NOOSPHERE_PLUGIN_ID) &&
      s.isPluginEnabled(WORKSPACE_NOOSPHERE_AVATAR_PLUGIN_ID),
  )
  const [noosphereAvatarTick, setNoosphereAvatarTick] = useState(0)
  useEffect(() => {
    const onChanged = () => setNoosphereAvatarTick((n) => n + 1)
    window.addEventListener('astrorder:noosphere-avatar-plugin-changed', onChanged)
    return () => window.removeEventListener('astrorder:noosphere-avatar-plugin-changed', onChanged)
  }, [])
  const appProfile = useAppProfile()
  const isOfficeProfile = appProfile === 'office'

  const allRegisteredPages = useMemo(() => {
    void registryVersion
    return extensionRegistry.getAllPages()
  }, [registryVersion])

  const activeExtensionPages = useMemo(() => {
    void registryVersion
    return extensionRegistry.getActivePages({
      profile: appProfile,
      enabledPlugins,
    })
  }, [appProfile, enabledPlugins, registryVersion])

  const analyticsGatewayEnabled = activeExtensionPages.some((page) => page.id === 'analytics')
  const activeExtensionNavIds = useMemo(
    () => new Set(activeExtensionPages.filter((page) => page.showInSidebar !== false).map(extensionPageNavId)),
    [activeExtensionPages],
  )
  const allNavItems = useMemo(() => buildSidebarNavItems(allRegisteredPages), [allRegisteredPages])

  const orderedNavIds = normalizePrimaryNavOrder(
    Array.isArray(configuredNavOrder) && configuredNavOrder.length > 0
      ? (configuredNavOrder.filter((x): x is string => typeof x === 'string'))
      : localNavOrder,
    allNavItems.map((item) => item.id),
  )
  const navById = new Map(allNavItems.map((item) => [item.id, item]))
  const visibleNavItems = orderedNavIds
    .map((id) => navById.get(id))
    .filter((item): item is SidebarNavItem => Boolean(item))
    .filter((item) => {
      if (item.source === 'core') {
        if (isOfficeProfile && (item.hideInOfficeMode || DEV_ONLY_PRIMARY_NAV_IDS.has(item.id))) return false
        return true
      }
      return activeExtensionNavIds.has(item.id)
    })

  const handlePrimaryNavDrop = (sourceId: string, targetId: string, pos: 'before' | 'after') => {
    setDraggingNavId(null)
    setDragOverNav(null)
    if (!sourceId || !targetId || sourceId === targetId) return
    const nextIds = [...orderedNavIds]
    const fromIdx = nextIds.indexOf(sourceId)
    if (fromIdx < 0) return
    nextIds.splice(fromIdx, 1)
    const targetIdx = nextIds.indexOf(targetId)
    if (targetIdx < 0) return
    nextIds.splice(pos === 'after' ? targetIdx + 1 : targetIdx, 0, sourceId)
    setLocalNavOrder(nextIds)
    writeStoredPrimaryNavOrder(nextIds)
    setPluginConfig(SIDEBAR_PRIMARY_NAV_CONFIG_KEY, 'order', nextIds)
  }
  const integrationItems = useIntegrationsStore((s) => s.items)
  const reorderIntegrations = useIntegrationsStore((s) => s.reorder)
  const visibleIntegrations = integrationItems.filter((item) => item.visible)

  const handleIntegrationDrop = async (sourceId: string, targetId: string, pos: 'before' | 'after') => {
    setDraggingIntegrationId(null)
    setDragOverIntegration(null)
    if (!sourceId || !targetId || sourceId === targetId) return
    const nextIds = integrationItems.map((entry) => entry.id)
    const fromIdx = nextIds.indexOf(sourceId)
    if (fromIdx < 0) return
    nextIds.splice(fromIdx, 1)
    const targetIdx = nextIds.indexOf(targetId)
    if (targetIdx < 0) return
    nextIds.splice(pos === 'after' ? targetIdx + 1 : targetIdx, 0, sourceId)
    try {
      await reorderIntegrations(nextIds)
    } catch (cause) {
      notifications.show({ color: 'red', message: cause instanceof Error ? cause.message : '保存集成排序失败' })
    }
  }

  const openSettings = useCallback((tab?: string) => {
    const desktopOpenSettings = (
      window as unknown as {
        astrorderDesktop?: { openSettings?: (tab?: string) => Promise<void> }
      }
    ).astrorderDesktop?.openSettings
    if (desktopOpenSettings) {
      void desktopOpenSettings(tab || '')
      return
    }
    if (tab) {
      setSettingsTab(normalizeSettingsTab(tab))
    }
    setSettingsOpened(true)
  }, [])

  useShortcutHandlers(onNavigate ? {} : { settings: () => openSettings() }, true)
  useEffect(() => {
    if (onNavigate) return
    const onOpenSettings = (event: Event) => {
      const detail = (event as CustomEvent<{ tab?: string }>).detail
      openSettings(detail?.tab)
    }
    const onCloseSettings = () => setSettingsOpened(false)
    const onNavigateRoute = (event: Event) => {
      const detail = (event as CustomEvent<{ to?: string }>).detail
      if (detail?.to) {
        setSettingsOpened(false)
        navigate(detail.to)
      }
    }
    window.addEventListener('astrorder:open-settings', onOpenSettings)
    window.addEventListener('astrorder:close-settings', onCloseSettings)
    window.addEventListener(OPEN_ONBOARDING_WIZARD_EVENT, onCloseSettings)
    window.addEventListener('astrorder:navigate', onNavigateRoute)
    return () => {
      window.removeEventListener('astrorder:open-settings', onOpenSettings)
      window.removeEventListener('astrorder:close-settings', onCloseSettings)
      window.removeEventListener(OPEN_ONBOARDING_WIZARD_EVENT, onCloseSettings)
      window.removeEventListener('astrorder:navigate', onNavigateRoute)
    }
  }, [navigate, onNavigate, openSettings])
  const [isMonitorDragOver, setIsMonitorDragOver] = useState(false)
  const userIdle = useUserIdle()
  const todayUsage = useQuery({
    queryKey: ['astrorder', 'analytics', 'today-models'],
    queryFn: () => api.getAnalyticsUsage({ range: 'today', surface: 'all' }),
    enabled: !onNavigate && analyticsGatewayEnabled && !isOfficeProfile,
    staleTime: 180_000,
    refetchInterval: userIdle ? false : 180_000,
    refetchIntervalInBackground: false,
    refetchOnWindowFocus: false,
    retry: false,
  })
  const noospherePulse = useQuery({
    queryKey: ['astrorder', 'noosphere', 'sidebar-pulse'],
    queryFn: async () => {
      if (typeof api.getNoosphereOverview !== 'function') return null
      try {
        const ov = await api.getNoosphereOverview()
        const pendingProposals =
          ov?.stats?.pending_proposals ??
          (ov?.proposals || []).filter((p) => p.status === 'pending').length
        const pendingPreflight = ov?.stats?.pending_preflight_count ?? 0
        const dueDecisions = ov?.stats?.due_decision_count ?? 0
        const selfUnread = ov?.stats?.unread_self_messages ?? 0
        const selfDrafts = ov?.stats?.self_draft_count ?? 0
        return { pendingProposals, pendingPreflight, dueDecisions, selfUnread, selfDrafts }
      } catch {
        return null
      }
    },
    enabled: !onNavigate && noosphereEnabled,
    staleTime: 60_000,
    refetchInterval: userIdle ? false : 120_000,
    refetchIntervalInBackground: false,
    refetchOnWindowFocus: false,
    retry: false,
  })
  const noosphereSelfCount = (noospherePulse.data?.selfUnread || 0) + (noospherePulse.data?.selfDrafts || 0)
  const noosphereAlertCount =
    (noospherePulse.data?.pendingProposals || 0) +
    (noospherePulse.data?.pendingPreflight || 0) +
    (noospherePulse.data?.dueDecisions || 0) +
    noosphereSelfCount
  const noosphereUrgent =
    (noospherePulse.data?.pendingPreflight || 0) > 0 || (noospherePulse.data?.selfUnread || 0) > 0
  const noosphereTooltipLabel = useMemo(() => {
    const parts: string[] = []
    if ((noospherePulse.data?.pendingPreflight || 0) > 0) parts.push(`待我判断 ${noospherePulse.data?.pendingPreflight}`)
    if ((noospherePulse.data?.pendingProposals || 0) > 0) parts.push(`待收入记忆 ${noospherePulse.data?.pendingProposals}`)
    if ((noospherePulse.data?.dueDecisions || 0) > 0) parts.push(`到期决策 ${noospherePulse.data?.dueDecisions}`)
    if (noosphereSelfCount > 0) parts.push(`分身待看 ${noosphereSelfCount}`)
    return parts.length > 0 ? `识海（${parts.join(' · ')}）` : `识海（${noosphereAlertCount} 项待确认或提醒）`
  }, [noosphereAlertCount, noospherePulse.data, noosphereSelfCount])

  const conciergeStateQuery = useQuery({
    queryKey: ['astrorder', 'concierge', 'state'],
    queryFn: async () => {
      if (typeof api.getConciergeState !== 'function') return null
      try {
        return await api.getConciergeState()
      } catch {
        return null
      }
    },
    enabled: !onNavigate && noosphereAvatarEnabled,
    staleTime: 60_000,
    refetchOnWindowFocus: false,
    retry: false,
  })
  const isNoosphereHomeBound = useMemo(() => {
    void noosphereAvatarTick
    if (!noosphereAvatarEnabled) return false
    if (conciergeStateQuery.data) return Boolean(conciergeStateQuery.data.bound_mode)
    try {
      return window.localStorage.getItem(NOOSPHERE_HOME_BOUND_CACHE_KEY) === '1'
    } catch {
      return false
    }
  }, [conciergeStateQuery.data, noosphereAvatarEnabled, noosphereAvatarTick])

  const isBots = location.pathname.startsWith('/bots')
  const isInbox = location.pathname.startsWith('/inbox')
  const isGroups = location.pathname.startsWith('/groups') || location.pathname.startsWith('/chat/group-')
  const isMonitorRoute = location.pathname.startsWith('/monitor')
  const matchesPathPrefix = (target: string) =>
    location.pathname === target || location.pathname.startsWith(`${target}/`)
  const activeExtensionPage = allRegisteredPages.find((page) => {
    if (page.id === 'groups' && location.pathname.startsWith('/chat/group-')) return true
    const pagePath = resolveExtensionPagePath(page)
    return matchesPathPrefix(pagePath)
  })
  const isChat =
    (location.pathname === '/' ||
      location.pathname === '/chat' ||
      (location.pathname.startsWith('/chat/') && !isGroups)) &&
    !activeExtensionPage
  const isInChatSession = isChat && (
    (location.pathname.startsWith('/chat/') && !location.pathname.startsWith('/chat/group-')) ||
    Boolean(activeSessionKey)
  )
  const { totalCount: inboxTotalCount, urgentCount: inboxUrgentCount } = useActionInbox(activeSessionKey)
  const meetingRecording = useMeetingSessionStore(
    (s) => s.recordState === 'recording' || s.recordState === 'paused' || s.recordState === 'starting',
  )
  const groupsBusy = useAstrorderStore(state => Object.values(state.botGroups).some(groupHasActiveTask))
  const connection = useAstrorderStore(state => state.connection)
  const activeSession = sessions.find(session => scopeKey(session.agent_id, session.id) === activeSessionKey)
  const activeAgent = activeSession ? agents[activeSession.agent_id] : undefined
  const accountTarget = sessionAccountTarget(activeSession, activeAgent)
  const connectionLabel = connection === 'connected' ? '已连接' : connection === 'connecting' ? '连接中' : connection === 'error' ? '连接异常' : '离线'

  const hasSecondaryPanel = isChat || Boolean(activeExtensionPage?.hasSecondaryPanel)
  const isCollapsedDesktop = Boolean(!onNavigate && hasSecondaryPanel && panelCollapsed)
  const isPeekingDesktop = Boolean(isCollapsedDesktop && isPeeking)

  const openExternalIntegration = async (item: IntegrationItem, event?: React.MouseEvent) => {
    const desktop = (window as unknown as { astrorderDesktop?: { openExternal?: (address: string) => Promise<void> } }).astrorderDesktop
    if (desktop?.openExternal) {
      event?.preventDefault()
      try {
        await desktop.openExternal(item.url)
      } catch (cause) {
        notifications.show({ color: 'red', message: cause instanceof Error ? cause.message : '打开外链失败' })
      }
      return
    }
    if (!event) {
      window.open(item.url, '_blank', 'noopener,noreferrer')
    }
  }

  const isNavItemActive = (item: SidebarNavItem) => {
    if (item.id === 'chat') return isChat
    if (item.id === 'bots') return isBots
    if (item.id === 'inbox') return isInbox
    if (item.id === 'groups') return isGroups
    return matchesPathPrefix(item.to)
  }

  const canFoldPrimaryNav = visibleNavItems.length > COLLAPSED_PRIMARY_NAV_LIMIT
  const isPrimaryNavFolded = canFoldPrimaryNav && (manualNavFold !== null ? manualNavFold === 'collapsed' : shortViewport)
  const displayedNavItems = isPrimaryNavFolded
    ? visibleNavItems.filter((item, index) => index < COLLAPSED_PRIMARY_NAV_LIMIT || isNavItemActive(item))
    : visibleNavItems
  const hiddenPrimaryNavCount = Math.max(0, visibleNavItems.length - displayedNavItems.length)

  const togglePrimaryNavFold = () => {
    const next: 'collapsed' | 'expanded' = isPrimaryNavFolded ? 'expanded' : 'collapsed'
    setManualNavFold(next)
    writeStoredNavFold(next)
  }

  return (
    <>
      <div
        className={`workspace-sidebar${isCollapsedDesktop ? ' is-panel-collapsed' : ''}${isPeekingDesktop ? ' is-panel-peeking' : ''}`}
      >
        <div id={skyId} className="workspace-sidebar-sky" aria-hidden="true" />
        <nav className="workspace-navigation" aria-label="主导航">
          <div className="workspace-navigation-scroll">
          <div className="sidebar-primary-nav">
            {displayedNavItems.map((navItem) => {
              const { to, label, icon: Icon, id, useDuotoneIcon } = navItem
              const isThisMonitor = id === 'monitor'
              const isActive = isNavItemActive(navItem)
              const canHoverPeekTab =
                isCollapsedDesktop &&
                ((id === 'chat' && (isChat || isMonitorRoute)) ||
                  (id === 'groups' && isGroups))
              const isNavDragging = draggingNavId === id
              const navDropPos = dragOverNav?.id === id ? dragOverNav.pos : undefined
              const iconEl =
                useDuotoneIcon
                  ? <Icon size={25} weight={isActive ? 'duotone' : 'regular'} aria-hidden="true" />
                  : <Icon size={22} aria-hidden="true" />
              const link = (
                <NavLink
                    component={RouterNavLink}
                    to={id === 'agentAccounts' && accountTarget ? `${accountPlatformMeta(accountTarget.platform).routePath}?${new URLSearchParams({ environment: accountTarget.environment })}` :
                      id === 'chat' ? (isInChatSession ? '/chat' : chatReturnPath) : to}
                    state={id === 'chat' && isInChatSession ? { welcome: true } : undefined}
                    label={label}
                    leftSection={iconEl}
                    onClick={onNavigate}
                    onMouseEnter={canHoverPeekTab ? onPeekEnter : undefined}
                    data-peek-trigger={canHoverPeekTab ? 'true' : undefined}
                    data-active={isActive ? 'true' : undefined}
                    data-dragging={isNavDragging ? 'true' : undefined}
                    data-drop-pos={navDropPos}
                    draggable
                    aria-current={isActive ? 'page' : undefined}
                    aria-label={id === 'groups' && groupsBusy && !isGroups ? '群聊，有任务进行中' : label}
                    className={`sidebar-nav-link ${isActive ? 'active' : ''} ${isThisMonitor && isMonitorDragOver ? 'is-drag-over' : ''}`}
                    onDragStart={(e) => {
                      setDraggingNavId(id)
                      e.dataTransfer.effectAllowed = 'move'
                      e.dataTransfer.setData(PRIMARY_NAV_DRAG_MIME, id)
                    }}
                    onDragOver={(e) => {
                      const isPrimaryNavDrag = Boolean(draggingNavId) || e.dataTransfer.types.includes(PRIMARY_NAV_DRAG_MIME)
                      if (isPrimaryNavDrag) {
                        if (draggingNavId === id) return
                        e.preventDefault()
                        e.dataTransfer.dropEffect = 'move'
                        const rect = e.currentTarget.getBoundingClientRect()
                        const pos: 'before' | 'after' = e.clientY > rect.top + rect.height / 2 ? 'after' : 'before'
                        setDragOverNav((prev) => (prev?.id === id && prev.pos === pos ? prev : { id, pos }))
                        return
                      }
                      if (isThisMonitor && !e.dataTransfer.types.includes('application/x-astrorder-integration')) {
                        e.preventDefault()
                        e.dataTransfer.dropEffect = 'copy'
                        setIsMonitorDragOver(true)
                      }
                    }}
                    onDragLeave={(e) => {
                      if (!e.currentTarget.contains(e.relatedTarget as Node | null)) {
                        setDragOverNav((prev) => (prev?.id === id ? null : prev))
                      }
                      if (isThisMonitor) {
                        setIsMonitorDragOver(false)
                      }
                    }}
                    onDrop={(e) => {
                      const sourceNavId = e.dataTransfer.getData(PRIMARY_NAV_DRAG_MIME) || draggingNavId
                      if (sourceNavId) {
                        e.preventDefault()
                        const rect = e.currentTarget.getBoundingClientRect()
                        const pos: 'before' | 'after' = e.clientY > rect.top + rect.height / 2 ? 'after' : 'before'
                        handlePrimaryNavDrop(sourceNavId, id, pos)
                        return
                      }
                      if (isThisMonitor) {
                        e.preventDefault()
                        setIsMonitorDragOver(false)
                        let key = ''
                        let title = '会话'
                        const raw = e.dataTransfer.getData('application/x-astrorder-session')
                        if (raw) {
                          try {
                            const item = JSON.parse(raw)
                            key = item.key || `${item.agent_id}::${item.id}`
                            title = item.title || '会话'
                          } catch {}
                        }
                        if (!key) {
                          key = e.dataTransfer.getData('text/plain')
                        }
                        if (key) {
                          addSessionToMonitor(key, title)
                        }
                      }
                    }}
                    onDragEnd={() => {
                      setDraggingNavId(null)
                      setDragOverNav(null)
                    }}
                />
              )
              return id === 'inbox' && inboxTotalCount > 0 ? (
                <div key={to} className="sidebar-inbox-nav-wrap">
                  <Tooltip label={`待办收件箱（${inboxTotalCount} 项待处理）`} position="right" withArrow openDelay={200}>{link}</Tooltip>
                  <span className={`sidebar-inbox-badge${inboxUrgentCount > 0 ? ' is-urgent' : ''}`} aria-hidden="true">
                    {inboxTotalCount > 99 ? '99+' : inboxTotalCount}
                  </span>
                </div>
              ) : id === 'noosphere' && noosphereAlertCount > 0 ? (
                <div key={to} className="sidebar-inbox-nav-wrap">
                  <Tooltip label={noosphereTooltipLabel} position="right" withArrow openDelay={200}>{link}</Tooltip>
                  <span className={`sidebar-inbox-badge${noosphereUrgent ? ' is-urgent' : ''}`} aria-hidden="true">
                    {noosphereAlertCount > 99 ? '99+' : noosphereAlertCount}
                  </span>
                </div>
              ) : id === 'meetings' && meetingRecording ? (
                <div key={to} className="sidebar-inbox-nav-wrap">
                  <Tooltip label="会议（实时录制中）" position="right" withArrow openDelay={200}>{link}</Tooltip>
                  <span className="sidebar-meeting-rec-dot" aria-hidden="true" />
                </div>
              ) : id === 'groups' && groupsBusy && !isGroups ? (
                <div key={to} className="group-task-nav-tab">
                  <Tooltip label="群聊有任务进行中" position="right" withArrow openDelay={200}>{link}</Tooltip>
                  <GroupTaskIndicator />
                </div>
              ) : id === 'analytics' ? (
                <HoverCard key={to} width={280} position="right-start" withArrow openDelay={150} closeDelay={180} transitionProps={{ duration: 0 }}>
                  <HoverCard.Target>{link}</HoverCard.Target>
                  <HoverCard.Dropdown>
                    <TodayUsagePreview data={todayUsage.data} pending={todayUsage.isPending} error={todayUsage.isError} updatedAt={todayUsage.dataUpdatedAt} />
                  </HoverCard.Dropdown>
                </HoverCard>
              ) : id === 'agentAccounts' ? (
                <SessionAccountsHoverCard key={to} link={link} session={activeSession} agent={activeAgent} />
              ) : (
                <Tooltip key={to} label={id === 'chat' && isInChatSession ? (isNoosphereHomeBound ? '回到识海对话' : '回到欢迎页') : label} position="right" withArrow openDelay={200}>{link}</Tooltip>
              )
            })}
            {canFoldPrimaryNav && (
              <Tooltip
                label={isPrimaryNavFolded ? `展开其余 ${hiddenPrimaryNavCount} 项导航` : '收起部分导航项'}
                position="right"
                withArrow
                openDelay={150}
              >
                <button
                  type="button"
                  className="sidebar-nav-fold-btn"
                  aria-expanded={!isPrimaryNavFolded}
                  aria-label={isPrimaryNavFolded ? `展开更多导航（${hiddenPrimaryNavCount}项）` : '收起导航按钮'}
                  onClick={togglePrimaryNavFold}
                >
                  {isPrimaryNavFolded ? (
                    <IconChevronDown size={15} stroke={2} aria-hidden="true" />
                  ) : (
                    <IconChevronUp size={15} stroke={2} aria-hidden="true" />
                  )}
                  <span>{isPrimaryNavFolded ? `更多` : '收起'}</span>
                </button>
              </Tooltip>
            )}
          </div>
          {integrationsPluginEnabled && (
            <>
              <div className="sidebar-integrations-divider" aria-hidden="true" />
              <div className="sidebar-integrations-nav" aria-label={isOfficeProfile ? '常用网站' : '外链集成'}>
                {visibleIntegrations.map((item) => {
                  const targetPath = `/integrations/${encodeURIComponent(item.id)}`
                  const isItemActive = location.pathname === targetPath
                  const trimmedName = item.name.trim()
                  const fallbackLabel = (() => {
                    try { return new URL(item.url).hostname || item.url } catch { return item.url }
                  })()
                  const tooltipLabel = trimmedName || fallbackLabel
                  const iconOnly = !trimmedName
                  const isDragging = draggingIntegrationId === item.id
                  const dropPos = dragOverIntegration?.id === item.id ? dragOverIntegration.pos : undefined
                  const iconNode = (
                    <IntegrationIcon
                      name={trimmedName}
                      url={item.url}
                      iconType={item.icon_type}
                      iconValue={item.icon_value}
                      size={iconOnly ? 24 : 21}
                    />
                  )
                  const dragProps = {
                    draggable: true,
                    'data-dragging': isDragging ? 'true' : undefined,
                    'data-drop-pos': dropPos,
                    onDragStart: (e: React.DragEvent) => {
                      setDraggingIntegrationId(item.id)
                      e.dataTransfer.effectAllowed = 'move'
                      e.dataTransfer.setData('application/x-astrorder-integration', item.id)
                    },
                    onDragOver: (e: React.DragEvent) => {
                      const activeSource = draggingIntegrationId || (e.dataTransfer.types.includes('application/x-astrorder-integration') ? '__pending__' : null)
                      if (!activeSource || activeSource === item.id) return
                      e.preventDefault()
                      e.dataTransfer.dropEffect = 'move'
                      const rect = e.currentTarget.getBoundingClientRect()
                      const pos: 'before' | 'after' = e.clientY > rect.top + rect.height / 2 ? 'after' : 'before'
                      setDragOverIntegration((prev) => (prev?.id === item.id && prev.pos === pos ? prev : { id: item.id, pos }))
                    },
                    onDragLeave: (e: React.DragEvent) => {
                      if (!e.currentTarget.contains(e.relatedTarget as Node | null)) {
                        setDragOverIntegration((prev) => (prev?.id === item.id ? null : prev))
                      }
                    },
                    onDrop: (e: React.DragEvent) => {
                      const sourceId = e.dataTransfer.getData('application/x-astrorder-integration') || draggingIntegrationId
                      if (!sourceId) return
                      e.preventDefault()
                      const rect = e.currentTarget.getBoundingClientRect()
                      const pos: 'before' | 'after' = e.clientY > rect.top + rect.height / 2 ? 'after' : 'before'
                      void handleIntegrationDrop(sourceId, item.id, pos)
                    },
                    onDragEnd: () => {
                      setDraggingIntegrationId(null)
                      setDragOverIntegration(null)
                    },
                  }
                  const navNode = item.open_mode === 'external' ? (
                    <NavLink
                      component="a"
                      href={item.url}
                      target="_blank"
                      rel="noopener noreferrer"
                      label={trimmedName || undefined}
                      leftSection={iconNode}
                      onClick={(event) => {
                        void openExternalIntegration(item, event)
                        onNavigate?.()
                      }}
                      aria-label={tooltipLabel}
                      className={`sidebar-nav-link sidebar-integration-link${iconOnly ? ' is-icon-only' : ''}`}
                      {...dragProps}
                    />
                  ) : (
                    <NavLink
                      component={RouterNavLink}
                      to={targetPath}
                      label={trimmedName || undefined}
                      leftSection={iconNode}
                      onClick={onNavigate}
                      data-active={isItemActive ? 'true' : undefined}
                      aria-current={isItemActive ? 'page' : undefined}
                      aria-label={tooltipLabel}
                      className={`sidebar-nav-link sidebar-integration-link${isItemActive ? ' active' : ''}${iconOnly ? ' is-icon-only' : ''}`}
                      {...dragProps}
                    />
                  )
                  return (
                    <Tooltip key={item.id} label={tooltipLabel} position="right" withArrow openDelay={200} disabled={Boolean(draggingIntegrationId)}>
                      {navNode}
                    </Tooltip>
                  )
                })}
                <Tooltip label={isOfficeProfile ? '添加常用网站' : '添加集成外链'} position="right" withArrow openDelay={150}>
                  <button
                    type="button"
                    className="sidebar-integration-add-btn"
                    aria-label={isOfficeProfile ? '添加常用网站' : '添加集成'}
                    onClick={() => setAddIntegrationOpened(true)}
                  >
                    <IconPlus size={18} stroke={2} aria-hidden="true" />
                  </button>
                </Tooltip>
              </div>
            </>
          )}
          </div>
          <div className="workspace-navigation-tools">
            {!onNavigate && hasSecondaryPanel && onTogglePanelCollapse && (
              <div className="workspace-tool-item sidebar-collapse-tool">
                <Tooltip
                  label={panelCollapsed ? '展开并固定侧栏 (Ctrl+B)' : '收起侧栏 (Ctrl+B)'}
                  position="right"
                >
                  <ActionIcon
                    variant="subtle"
                    aria-label={panelCollapsed ? '展开侧边栏' : '收起侧边栏'}
                    aria-expanded={!panelCollapsed}
                    data-collapsed={panelCollapsed ? 'true' : undefined}
                    onClick={onTogglePanelCollapse}
                  >
                    {panelCollapsed ? (
                      <SidebarExpandIcon size={22} aria-hidden="true" />
                    ) : (
                      <SidebarCollapseIcon size={22} aria-hidden="true" />
                    )}
                  </ActionIcon>
                </Tooltip>
                <span aria-hidden="true">{panelCollapsed ? '展开' : '收起'}</span>
              </div>
            )}
            <div className="workspace-tool-item"><WorkspaceThemeToggle /><span aria-hidden="true">主题</span></div>
            <div className="workspace-tool-item">
            <Tooltip label="设置" position="right">
              <ActionIcon variant="subtle" aria-label="打开设置" onClick={() => openSettings()}>
                <GearSixIcon size={24} aria-hidden="true" />
              </ActionIcon>
            </Tooltip>
            <span aria-hidden="true">设置</span>
            </div>
          </div>
        </nav>
        {hasSecondaryPanel && (
          <div
            className="workspace-sidebar-panel"
            aria-hidden={isCollapsedDesktop && !isPeekingDesktop ? true : undefined}
            inert={isCollapsedDesktop && !isPeekingDesktop ? true : undefined}
            onMouseEnter={isCollapsedDesktop ? onPeekEnter : undefined}
            onMouseLeave={isCollapsedDesktop ? onPeekLeave : undefined}
          >
            {isPeekingDesktop && onTogglePanelCollapse && (
              <div className="sidebar-peek-header">
                <Text size="xs" fw={650} c="dimmed">
                  {isGroups ? '群聊协作' : isOfficeProfile ? '工作空间' : '项目会话'}
                </Text>
                <Tooltip label="固定侧栏 (Ctrl+B)" position="right" withArrow>
                  <button
                    type="button"
                    className="sidebar-peek-pin-btn"
                    aria-label="固定侧栏"
                    onClick={onTogglePanelCollapse}
                  >
                    <IconPin size={14} aria-hidden="true" />
                  </button>
                </Tooltip>
              </div>
            )}
            <Stack className="sidebar-content" gap="md">
        {isGroups ? (
          <BotGroupRail
            agents={agents}
            onNavigate={() => {
              onNavigate?.()
              onDismissPeek?.()
            }}
          />
        ) : (
          <>
            <div className="rail-heading">
              <Text size="xs" fw={700} c="dimmed">{isOfficeProfile ? '工作空间' : '项目会话'}</Text>
              <div className="rail-heading-actions">
                <Text size="xs" c="dimmed">{sessions.length}</Text>
              </div>
            </div>
            <SessionRail
              sessions={sessions}
              agents={agents}
              projects={projects}
              activeSessionKey={activeSessionKey}
              onSelect={(session) => {
                onSelectSession(session)
                onNavigate?.()
                onDismissPeek?.()
              }}
            />
          </>
        )}
      </Stack>
            <footer className="workspace-connection" data-status={connection} style={{ justifyContent: 'space-between' }}>
              <span style={{ display: 'inline-flex', alignItems: 'center', gap: 6, minWidth: 0, overflow: 'hidden', textOverflow: 'ellipsis', whiteSpace: 'nowrap' }}>
                <span className="workspace-connection-dot" aria-hidden="true" />
                <span>{isOfficeProfile ? (connection === 'connected' ? '服务就绪' : connectionLabel) : `${activeAgent ? `${connectionName(activeAgent)} · ` : ''}${connectionLabel}`}</span>
              </span>
              <Tooltip label={isOfficeProfile ? '当前为办公模式，点击切换为研发模式' : '当前为研发模式，点击切换为办公模式'} position="top" withArrow>
                <button
                  type="button"
                  onClick={() => {
                    const next = isOfficeProfile ? 'developer' : 'office'
                    setAppProfile(next)
                  }}
                  style={{
                    display: 'inline-flex',
                    alignItems: 'center',
                    gap: 4,
                    padding: '2px 7px',
                    borderRadius: 999,
                    border: '1px solid var(--astr-border)',
                    background: 'transparent',
                    color: 'var(--astr-muted)',
                    fontSize: 11,
                    fontWeight: 550,
                    cursor: 'pointer',
                    flexShrink: 0,
                  }}
                >
                  {isOfficeProfile ? <IconBriefcase size={11} /> : <IconCode size={11} />}
                  <span>{isOfficeProfile ? '办公' : '研发'}</span>
                </button>
              </Tooltip>
            </footer>
          </div>
        )}
      </div>
      <SettingsDrawerScope>{hasOpenDrawer => <Modal
        className="settings-modal"
        opened={settingsOpened}
        closeOnEscape={!hasOpenDrawer}
        onClose={() => setSettingsOpened(false)}
        title="设置"
        centered
        size="80%"
        styles={{
          content: { width: '80vw', maxWidth: '1600px', height: '80vh', maxHeight: '1000px', display: 'flex', flexDirection: 'column', overflow: 'hidden' },
          body: { flex: 1, overflow: 'hidden', display: 'flex', flexDirection: 'column', padding: 0 },
        }}
      >
        {settingsOpened && (
          <Suspense fallback={<Center style={{ height: '100%', minHeight: 240 }}><Loader size="sm" color="violet" /></Center>}>
            <SettingsWorkbench tab={settingsTab} onTabChange={setSettingsTab} />
          </Suspense>
        )}
      </Modal>}</SettingsDrawerScope>
      {addIntegrationOpened && (
        <Suspense fallback={null}>
          <IntegrationFormModal
            opened={addIntegrationOpened}
            onClose={() => setAddIntegrationOpened(false)}
            onSaved={(saved) => {
              if (saved.visible && saved.open_mode === 'embed') {
                navigate(`/integrations/${encodeURIComponent(saved.id)}`)
                onNavigate?.()
              }
            }}
          />
        </Suspense>
      )}
    </>
  )
}
