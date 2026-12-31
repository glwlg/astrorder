import { lazy, Suspense, type KeyboardEvent as ReactKeyboardEvent, type PointerEvent as ReactPointerEvent, type ReactNode, type TouchEvent, useCallback, useEffect, useLayoutEffect, useMemo, useRef, useState, useSyncExternalStore } from 'react'
import { Button, Group, Menu, Modal, Text, TextInput, useComputedColorScheme, useMantineColorScheme } from '@mantine/core'
import { MobileTaskNotices } from './MobileTaskNotices'
import { notifications } from '@mantine/notifications'
import { useQuery, useQueryClient } from '@tanstack/react-query'
import {
  BriefcaseOfficeIcon,
  ChalkboardSimpleIcon,
  ChannelBridgeIcon,
  ChartLineUpIcon,
  ChatCircleDotsIcon,
  ClockCounterClockwiseIcon,
  ClockScheduleIcon,
  CompassIcon,
  CopyDocsIcon,
  CpuIcon,
  DesktopIcon,
  EditPencilIcon,
  GearSixIcon,
  GitBranchIcon,
  GlobeHemisphereWestIcon,
  HandoffTransferIcon,
  HardDrivesIcon,
  HomeWorkspaceIcon,
  IdentificationCardIcon,
  InfoIcon,
  MicrophoneIcon,
  MoonIcon,
  NoosphereIcon,
  NotebookIcon,
  PlayActionIcon,
  PlugConnectedIcon,
  PuzzlePieceIcon,
  RefreshSyncIcon,
  RobotIcon,
  SlidersHorizontalIcon,
  SparkleIcon,
  SquaresFourIcon,
  StopActionIcon,
  SunIcon,
  TargetGoalIcon,
  TasksListIcon,
  TerminalWindowIcon,
  TrashBinIcon,
  TrayIcon,
  UsersThreeIcon,
  WebSentinelIcon,
} from '../../components/workbenchIcons'
import { IconArchive, IconArchiveOff, IconCheck, IconChevronDown, IconDotsVertical, IconListTree, IconLoader2, IconMaximize, IconPlayerStop, IconPlus, IconSend, IconX } from '@tabler/icons-react'
import { Route, Routes, useLocation, useNavigate } from 'react-router-dom'
import { useShallow } from 'zustand/react/shallow'
import { useReducedMotion } from '@mantine/hooks'
import { AnimatePresence, motion } from 'motion/react'
import { api } from '../../api/client'
import { hasActiveDatabaseTool, isSqlFilePath, openSqlFileInDatabaseTool, openSqlSnippetInDatabaseTool, useHasDatabaseTool } from '../sidecar/databaseTool'
import { buildWorkspaceScopeKey } from '../dbxExec/projectDbStore'
import { sessionHandoffTargets } from '../../domain/handoff'
import type { Agent, AgentCommand, AgentMention, Approval, BotGroup, Command, Message, Session, Task } from '../../domain/types'
import { findSessionHandoff, newCommandId, scopeKey } from '../../domain/semantics'
import { NotificationPermissionMenuItems } from '../../components/NotificationPermissionControl'
import { getIOSClipboardImageState, isIOSNativeShell, openIOSNativeSettings, readClipboardImageFileViaIOS, scanQRViaIOS, triggerIOSHaptic } from '../../domain/iosBridge'
import { NotificationOptInPrompt } from '../../components/NotificationOptInPrompt'
import { DeviceHandoffBanner } from '../../components/DeviceHandoffBanner'
import { useSessionUnread } from '../../hooks/useSessionUnread'
import { isDisconnectedSessionRoute, LIVE_ACTIVITY_MS, selectApprovals, selectCommands, selectMessages, selectProjects, selectSessions, selectTasks, useAstrorderStore } from '../../state/store'
import { prefetchSessionMessages, useSessionResources } from '../../hooks/useAstrorderData'
import { useSessionModel } from '../../hooks/useSessionModel'
import { useSessionSwarm } from '../../hooks/useSessionSwarm'
import { useUserIdle } from '../../hooks/useUserIdle'
import { formatNextRunChip, useSessionSchedules } from '../../hooks/useSessionSchedules'
import { useSessionCheckpoints } from '../../hooks/useSessionCheckpoints'
import type { MessageSearchHit, SessionCheckpoint } from '../../api/client'
import { useSessionOrder, notifySessionSubmitted } from '../../hooks/useSessionOrder'
import { buildProjectGroups, displaySessionTitle, isArchivedRailSession } from '../../components/sessionRailModel'
import type { ProjectGroup } from '../../components/sessionRailModel'
import { AddProjectModal } from '../../components/AddProjectModal'
const ProjectDatabaseModal = lazy(() =>
  import('../dbxExec/ProjectDatabaseModal').then((m) => ({ default: m.ProjectDatabaseModal })),
)
const CreateBotGroupDialog = lazy(() =>
  import('../../components/CreateBotGroupDialog').then((m) => ({ default: m.CreateBotGroupDialog })),
)
import { BrandMark } from '../../components/BrandMark'
import { ConfirmPopover } from '../../components/ConfirmPopover'
import { confirmationCoordinatesFromEvent, type ConfirmationCoordinates } from '../../components/confirmationPosition'
import { AgentSessionFilter, matchesAgent } from '../../components/AgentSessionFilter'
import { adjacentOpenSession, isSessionOpen } from '../../components/sessionVisibility'
import { clipboardFiles, REASONING_EFFORTS } from '../chat/composerMedia'
import {
  effortLabelOf,
  findModelGroup,
  groupModelChoices,
  normalizeEffortValue,
  parseAntigravityModelId,
  resolveGroupVariant,
  type ModelChoice,
  type ModelChoiceGroup,
} from '../chat/antigravityModels'
import { usePersistentDraft } from '../chat/draftStorage'
import { ShadowWorktreesContext, useSessionActiveWorktree } from '../chat/useSessionActiveWorktree'
import { removeUnsentMessage, restoreUnsentDraft, sendErrorMessage } from '../chat/sendFailure'
import { DraftShelfControl } from '../chat/DraftShelfControl'
import { resolveProjectDraftShelf } from '../chat/draftShelfScope'
import { queueBlockReason } from '../chat/queueBlockReason'
import { reconcileProjectOrder } from '../../components/projectOrder'
import { useWorkspacePreferences } from '../../hooks/useWorkspacePreferences'
import { MobileSessionDrawer } from './MobileSessionDrawer'
import { MobileGroupDrawer } from './MobileGroupDrawer'
import { MobileSessionDeck, type SessionCardCut } from './MobileSessionDeck'
import { applyVoiceTranscript, useVoiceInput } from '../chat/useVoiceInput'
import { MobileVoiceHold } from './MobileVoiceHold'
import { MobileTranscript, type MessageActionAnchor } from './MobileTranscript'
import { resolveArtifactFromPath } from '../sidecar/resolver'
import { artifactViewerRegistry } from '../sidecar/registry'
import { useSidecarStore } from '../sidecar/sidecarStore'
import { setAppProfile, useIsOfficeExperience, useIsOfficeProfile } from '../office/appProfile'
import { FirstLaunchProfileModal, openOnboardingWizard } from '../office/FirstLaunchProfileModal'
import { MobileMessageMenu } from './MobileMessageMenu'

import { EnvironmentConnections } from '../agents/EnvironmentConnections'
import { UsageGatewaySettingsCard } from '../services/UsageGatewaySettingsCard'
import { isUserInput } from '../../components/UserInputCard'
import { MobileApprovals } from './MobileApprovals'
import { SessionRuntimeFacts } from '../../components/SessionRuntimeFacts'
import { MobileAttachmentPreview } from './MobileAttachmentPreview'
import { sharedServerOutbox } from './serverOutbox'
import { MobileOutbox as LocalOutbox, type OutboxEntry } from './mobileOutbox'
import { NativeObservationPanel } from '../../components/NativeObservationPanel'
import { ApprovalModeControl } from '../chat/ApprovalModeControl'
import { mobileOutboxStorage, directOutboxStorage } from './mobileOutboxStorage'
import { closesSessionDrawerFromSwipe, hapticFeedback, opensSessionDrawerFromEdge, queueSwipeZone, startsAtSessionDrawerEdge, suppressNativeHold, type SessionCardPose, type SessionSwipeGesture } from './mobileGestures'
import { HandoffDialog } from '../../components/HandoffDialog'
import { ForkWorktreeDialog } from '../../components/ForkWorktreeDialog'
import { BackgroundTasks } from '../../components/BackgroundTasks'
import { agentKindLabel } from '../../components/AgentBrandIcon'
import {
  BLACKBOARD_VIEWER_PLUGIN_ID,
  BROWSER_VIEWER_PLUGIN_ID,
  SIDEBAR_INTEGRATIONS_PLUGIN_ID,
  VOICE_INPUT_PLUGIN_ID,
  WORKFLOW_GIT_WORKTREE_PLUGIN_ID,
  WORKSPACE_AGENT_ACCOUNTS_PLUGIN_ID,
  WORKSPACE_ANALYTICS_GATEWAY_PLUGIN_ID,
  WORKSPACE_BACKUPS_PLUGIN_ID,
  WORKSPACE_DIGEST_PLUGIN_ID,
  WORKSPACE_GROUPS_PLUGIN_ID,
  WORKSPACE_LEARNING_RADAR_PLUGIN_ID,
  WORKSPACE_MEETINGS_PLUGIN_ID,
  WORKSPACE_NOOSPHERE_AVATAR_PLUGIN_ID,
  WORKSPACE_NOOSPHERE_PLUGIN_ID,
} from '../plugins/builtinPlugins'
import {
  isPluginEnabledInMap,
  usePluginSettingsStore,
} from '../plugins/pluginSettingsStore'
import { SelfInbox } from '../noosphere/SelfInbox'
import { registerBuiltinWorkspacePages } from '../extensions/builtinWorkspacePages'
import { extensionRegistry, useExtensionRegistryVersion } from '../extensions/extensionRegistry'
import { useExtensionStore } from '../extensions/extensionStore'
import { PluginErrorBoundary } from '../extensions/PluginErrorBoundary'
import { resolveExtensionPageMobilePath } from '../extensions/types'
import { useIntegrationsStore } from '../integrations/integrationStore'
import { IntegrationIcon } from '../integrations/integrationIcons'
import { applyOledDarkMode, useAccentColor, useOledDarkMode } from '../../themeAccent'
import { AgentCommandMenu, AgentMentionMenu, filterAgentCommands, filterAgentMentions, formatAgentMention, useAgentCommands, useAgentMentions, useFileMentions } from '../chat/AgentCommandMenu'
import { useBots } from '../bots/useBots'
import { setProjectOfficeMode } from '../office/officeWorkspaceMode'
import { ClickSpark } from '../../components/animations/ClickSpark'
import { expandSystemMentions } from '../chat/systemMentions'
import { interpretGatewayError } from '../chat/ChatComposer'
import { SessionComposerGate } from '../chat/SessionComposerGate'
import { SessionConnectionNotice } from '../chat/SessionConnectionNotice'
import { InlineNotice } from '../../components/InlineNotice'
import { GoalManager } from '../chat/GoalManager'
import { SessionSchedulesView } from '../chat/SessionSchedulesView'
import { useBackgroundProcesses } from '../chat/useBackgroundProcesses'
import { SessionRuntimeBar } from '../chat/SessionRuntimeBar'
import { SessionSwarmView } from '../chat/SessionSwarmView'
import { SessionCheckpointsPanel } from '../chat/SessionCheckpointsPanel'
import { TaskDetails } from '../chat/TaskDetails'
import { isGoalTask, selectSessionGoal } from '../chat/goalStatus'
import { MobileBlackboardPanel } from './MobileBlackboardPanel'
import { MobileWorkbench } from './MobileWorkbench'
import { MobileImageLightbox } from './MobileImageLightbox'
import { MobileVideoLightbox, type MobileVideoItem } from './MobileVideoLightbox'
import { ActionInboxView } from '../inbox/ActionInboxView'
import { useActionInbox } from '../inbox/useActionInbox'
import { KernelManagementPanel } from './KernelManagementPanel'
import { MobileAccountsPanel } from './MobileAccountsPanel'

const MOBILE_RESOURCE_OPTIONS = { skipIdleSync: true, enableOfflineSnapshot: true } as const
const EMPTY_CHECKPOINTS: SessionCheckpoint[] = []
import { MobileLearningFeed } from './learning/MobileLearningFeed'
import { useMobileVisualViewport } from './useMobileVisualViewport'
import { AgyQuotaRefreshProvider, sessionAccountTarget } from '../agentAccounts/AgyQuotaRefreshProvider'
import './mobile.css'
import './mobileParity.css'
import './mobileConnections.css'
import './mobileAccounts.css'

registerBuiltinWorkspacePages()

const LazyBrowserMirrorPanel = lazy(() =>
  import('../sidecar/viewers/browser/BrowserMirrorViewer').then((mod) => ({ default: mod.BrowserMirrorPanel })),
)
const MobileOfficeHomeDashboard = lazy(() =>
  import('../office/OfficeHomeDashboard').then((mod) => ({ default: mod.OfficeHomeDashboard })),
)
const MobileBotsPage = lazy(() =>
  import('../bots/BotsPage').then((mod) => ({ default: mod.BotsPage })),
)
const MobilePluginsPage = lazy(() =>
  import('../plugins/PluginsPage').then((mod) => ({ default: mod.PluginsPage })),
)
const MobileSettingsWorkbench = lazy(() =>
  import('../settings/SettingsWorkbench').then((mod) => ({ default: mod.SettingsWorkbench })),
)
const MobileIntegrationPage = lazy(() =>
  import('../integrations/IntegrationPage').then((mod) => ({ default: mod.IntegrationPage })),
)
const MobileNoospherePage = lazy(() =>
  import('./noosphere/MobileNoospherePage').then((mod) => ({ default: mod.MobileNoospherePage })),
)
const MobileNoosphereUnifiedHome = lazy(() =>
  import('../chat/NoosphereUnifiedHome').then((mod) => ({ default: mod.NoosphereUnifiedHome })),
)
const MobileNewSessionDialog = lazy(() =>
  import('../../components/NewSessionDialog').then((mod) => ({ default: mod.NewSessionDialog })),
)

function safeDecodeURIComponent(value: string): string {
  try {
    return decodeURIComponent(value)
  } catch {
    return value
  }
}

const messageError = sendErrorMessage
const queueLabels = { queued: '排队待发', submitting: '发送中', received: '等待原生确认', accepted: '已接受，等待本轮结束', running: '执行中', unknown: '结果未确认，未自动重发', failed: '未发送成功，内容已保留', cancelled: '已取消', completed: '已完成' }

export function cleanServerName(agent?: Agent): string {
  if (!agent) return '本机'
  if (!agent.connection_id) return '本机'
  const name = agent.name
    .trim()
    .replace(/^(?:Antigravity|Codex|Hermes|Claude|Grok|agy)\s*·\s*/i, '')
    .replace(/\s*[·\s]\s*(?:Codex|Hermes|Antigravity|agy|Claude|Grok|OpenCode[xr]|Gemini).*$/i, '')
    .trim()
  return name || agent.connection_id || '远程'
}

export function displayShortModel(label: string): string {
  if (!label || label === '读取模型…' || label === '模型暂不可读') return label
  const [modelPart, ...rest] = label.split(' · ')
  const suffix = rest.length ? ' · ' + rest.join(' · ') : ''
  const parts = modelPart.split('/')
  const realName = parts[parts.length - 1] || modelPart
  return realName + suffix
}

function shortProjectLabel(raw: string | null | undefined, workspace?: string | null): string {
  const trimmed = (raw || '').trim()
  if (!trimmed) return ''
  const looksLikePath =
    Boolean(workspace && trimmed === workspace.trim()) ||
    /^(?:[a-zA-Z]:[\\/]|\/|~\/|\\\\)/.test(trimmed)
  if (looksLikePath) {
    const normalized = trimmed.replaceAll('\\', '/').replace(/\/+$/, '')
    return normalized.split('/').filter(Boolean).pop() || trimmed
  }
  return trimmed
}

export function displayMobileProjectName(selected: Session | null, projectGroup: ProjectGroup | null): string | null {
  if (!selected) return null
  if (projectGroup && !projectGroup.key.startsWith('unmarked:')) {
    const groupLabel = shortProjectLabel(projectGroup.label, projectGroup.workspace || selected.workspace)
    if (groupLabel) return groupLabel
  }
  const sessionLabel = shortProjectLabel(selected.project_name, selected.workspace)
  if (sessionLabel) return sessionLabel
  const workspaceLabel = shortProjectLabel(selected.workspace, selected.workspace)
  if (workspaceLabel) return workspaceLabel
  return '未标记项目'
}

type MobileConfirmation =
  | { kind: 'delete-session'; session: Session; coords: ConfirmationCoordinates }
  | { kind: 'delete-project'; project: ProjectGroup; coords: ConfirmationCoordinates }
  | { kind: 'delete-group'; group: BotGroup; coords: ConfirmationCoordinates }
  | { kind: 'stop-all'; session: Session; coords: ConfirmationCoordinates }

export function MobileWorkspace() {
  const reducedMotion = useReducedMotion(undefined, { getInitialValueInEffect: false })
  const navigate = useNavigate()
  const location = useLocation()
  const queryClient = useQueryClient()
  const { colorScheme, setColorScheme } = useMantineColorScheme()
  const computedColorScheme = useComputedColorScheme('light')
  const oledDark = useOledDarkMode()
  useEffect(() => {
    const fallback = computedColorScheme === 'dark' ? (oledDark ? '#000000' : '#1a1e28') : '#ffffff'
    const headerEl = document.querySelector<HTMLElement>('.mobile-workspace .m-header')
    const resolvedBg = headerEl ? window.getComputedStyle(headerEl).backgroundColor.trim() : ''
    const isSolidRgbOrHex = /^(?:#[0-9a-fA-F]{3,8}|rgb\(\s*\d+\s*,\s*\d+\s*,\s*\d+\s*\))$/.test(resolvedBg)
    const themeColor = computedColorScheme === 'dark' && oledDark ? '#000000' : (isSolidRgbOrHex ? resolvedBg : fallback)
    const metas = Array.from(document.querySelectorAll<HTMLMetaElement>('meta[name="theme-color"]'))
    if (metas.length === 0) {
      const meta = document.createElement('meta')
      meta.name = 'theme-color'
      meta.content = themeColor
      document.head.appendChild(meta)
    } else {
      for (const meta of metas) {
        meta.content = themeColor
      }
    }
    document.documentElement.style.colorScheme = computedColorScheme
  }, [computedColorScheme, oledDark])
  const rawSessions = useAstrorderStore(useShallow(selectSessions))
  const sessions = useSessionOrder(rawSessions)
  const projects = useAstrorderStore(useShallow(selectProjects))
  const agents = useAstrorderStore(state => state.agents)
  const connection = useAstrorderStore(state => state.connection)
  const openState = useQuery({ queryKey: ['astrorder', 'open-sessions'], queryFn: api.getOpenSessions, staleTime: 10000, retry: false })
  const noospherePluginEnabled = usePluginSettingsStore((s) => s.isPluginEnabled(WORKSPACE_NOOSPHERE_PLUGIN_ID))
  const noosphereAvatarPluginEnabled = usePluginSettingsStore(
    (s) =>
      s.isPluginEnabled(WORKSPACE_NOOSPHERE_PLUGIN_ID) &&
      s.isPluginEnabled(WORKSPACE_NOOSPHERE_AVATAR_PLUGIN_ID),
  )
  const conciergeQuery = useQuery({
    queryKey: ['astrorder', 'concierge', 'state'],
    queryFn: async () => {
      try {
        return await api.getConciergeState()
      } catch {
        return null
      }
    },
    enabled: noosphereAvatarPluginEnabled,
    staleTime: 15_000,
    refetchOnWindowFocus: true,
    retry: false,
  })
  const prevConnForConciergeRef = useRef(connection)
  useEffect(() => {
    const prev = prevConnForConciergeRef.current
    prevConnForConciergeRef.current = connection
    if (noosphereAvatarPluginEnabled && prev !== 'connected' && connection === 'connected' && !conciergeQuery.data) {
      void conciergeQuery.refetch()
    }
  }, [connection, noosphereAvatarPluginEnabled])
  const noosphereBound = noosphereAvatarPluginEnabled && Boolean(conciergeQuery.data?.bound_mode)
  const navigableSessions = useMemo(() => {
    const openKeys = new Set(openState.data?.items.map(s => scopeKey(s.agent_id, s.id)))
    const liveKeys = new Set((openState.data?.live || []).map(s => scopeKey(s.agent_id, s.id)))
    return sessions.map(s => {
      const key = scopeKey(s.agent_id, s.id)
      const known = openState.data?.known_agent_ids.includes(s.agent_id)
      return {
        ...s,
        is_open: known ? openKeys.has(key) : s.is_open,
        live: liveKeys.has(key) || s.live,
      }
    })
  }, [sessions, openState.data])
  const route = new URLSearchParams(location.search)
  const preserveMobileView = route.get('view') === 'mobile'
  const mobileUrl = useCallback((path: string) => {
    const [rawPathname, rawQuery = ''] = path.split('?')
    const targetPath = rawPathname.startsWith('/mobile') || rawPathname.startsWith('/auth')
      ? rawPathname
      : rawPathname === '/'
        ? '/mobile'
        : `/mobile${rawPathname.startsWith('/') ? rawPathname : `/${rawPathname}`}`
    if (!preserveMobileView || rawPathname.startsWith('/auth')) {
      return rawQuery ? `${targetPath}?${rawQuery}` : targetPath
    }
    const params = new URLSearchParams(rawQuery)
    if (!params.has('view')) params.set('view', 'mobile')
    const qs = params.toString()
    return qs ? `${targetPath}?${qs}` : targetPath
  }, [preserveMobileView])

  const normalizedPath = location.pathname === '/mobile' || location.pathname === '/mobile/'
    ? '/'
    : location.pathname.startsWith('/mobile/')
      ? location.pathname.slice('/mobile'.length)
      : location.pathname

  const groupMatch = normalizedPath.match(/^\/groups(?:\/([^/]+))?$/)
  const integrationMatch = normalizedPath.match(/^\/integrations\/([^/]+)$/)
  const extPageMatch = normalizedPath.match(/^\/ext-page\/([^/]+)\/([^/]+)$/)
  const isGroupRoute = Boolean(groupMatch)
  const isLearningRoute = normalizedPath === '/learning' || normalizedPath.startsWith('/learning/')
  const isMeetingsRoute = normalizedPath === '/meetings' || normalizedPath.startsWith('/meetings/')
  const isDigestRoute = normalizedPath === '/digest' || normalizedPath.startsWith('/digest/')
  const isInboxRoute = normalizedPath === '/inbox' || normalizedPath.startsWith('/inbox/')
  const isNoosphereChatRoute = normalizedPath === '/noosphere/chat'
  const isNoosphereVoiceRoute =
    normalizedPath === '/noosphere/voice' || normalizedPath.startsWith('/noosphere/voice/')
  const isNoosphereRoute =
    normalizedPath === '/noosphere' ||
    (normalizedPath.startsWith('/noosphere/') && !isNoosphereChatRoute && !isNoosphereVoiceRoute)
  const isBotsRoute = normalizedPath === '/bots' || normalizedPath.startsWith('/bots/')
  const isAnalyticsRoute = normalizedPath === '/analytics' || normalizedPath.startsWith('/analytics/')
  const isBackupsRoute = normalizedPath === '/backups' || normalizedPath.startsWith('/backups/')
  const isPluginsRoute = normalizedPath === '/plugins' || normalizedPath.startsWith('/plugins/')
  const isSettingsRoute = normalizedPath === '/settings' || normalizedPath.startsWith('/settings/')
  const isIntegrationRoute = Boolean(integrationMatch)
  const isExtPageRoute = Boolean(extPageMatch)
  const isHomeRoute = normalizedPath === '/home'
  const isNonChatRoute =
    isGroupRoute ||
    isLearningRoute ||
    isMeetingsRoute ||
    isDigestRoute ||
    isInboxRoute ||
    isNoosphereRoute ||
    isNoosphereVoiceRoute ||
    isNoosphereChatRoute ||
    isBotsRoute ||
    isAnalyticsRoute ||
    isBackupsRoute ||
    isPluginsRoute ||
    isSettingsRoute ||
    isIntegrationRoute ||
    isExtPageRoute ||
    isHomeRoute
  const routeGroupId = groupMatch?.[1] ? safeDecodeURIComponent(groupMatch[1]) : ''
  const routeIntegrationId = integrationMatch?.[1] ? safeDecodeURIComponent(integrationMatch[1]) : ''
  const routeExtPluginId = extPageMatch?.[1] ? safeDecodeURIComponent(extPageMatch[1]) : ''
  const routeExtPageId = extPageMatch?.[2] ? safeDecodeURIComponent(extPageMatch[2]) : ''
  const routeId = !isNonChatRoute ? normalizedPath.match(/^\/chat\/([^/]+)$/)?.[1] : undefined
  const sessionId = routeId ? safeDecodeURIComponent(routeId) : ''
  const agentId = route.get('agent_id')
  const settingsTab = route.get('tab') || 'general'
  const settingsPluginId = (route.get('pluginId') || route.get('plugin') || '').trim() || undefined
  const disconnectedRoute = useAstrorderStore(state =>
    !isNonChatRoute && Boolean(sessionId) && isDisconnectedSessionRoute(state, sessionId, agentId),
  )
  const rawSessionsMap = useAstrorderStore(state => state.sessions)
  const selected = !isNonChatRoute
    ? (navigableSessions.find(s => s.id === sessionId && s.agent_id === agentId)
      || (sessionId && agentId && !disconnectedRoute ? rawSessionsMap[scopeKey(agentId, sessionId)] || null : null))
    : null
  const isOfficeProfile = useIsOfficeProfile()
  const isOfficeMode = useIsOfficeExperience(selected)
  useEffect(() => { void usePluginSettingsStore.getState().hydrate() }, [])
  const extensionRegistryVersion = useExtensionRegistryVersion()
  const enabledPlugins = usePluginSettingsStore((s) => s.enabledPlugins)
  const voicePluginEnabled = usePluginSettingsStore((s) => s.isPluginEnabled(VOICE_INPUT_PLUGIN_ID))
  const worktreePluginEnabled = usePluginSettingsStore((s) => s.isPluginEnabled(WORKFLOW_GIT_WORKTREE_PLUGIN_ID))
  const agentAccountsPluginEnabled = usePluginSettingsStore((s) => s.isPluginEnabled(WORKSPACE_AGENT_ACCOUNTS_PLUGIN_ID))
  const analyticsGatewayPluginEnabled = usePluginSettingsStore((s) => s.isPluginEnabled(WORKSPACE_ANALYTICS_GATEWAY_PLUGIN_ID))
  const integrationsPluginEnabled = usePluginSettingsStore((s) => s.isPluginEnabled(SIDEBAR_INTEGRATIONS_PLUGIN_ID))
  const blackboardPluginEnabled = usePluginSettingsStore((s) => s.isPluginEnabled(BLACKBOARD_VIEWER_PLUGIN_ID))
  const browserPluginEnabled = usePluginSettingsStore((s) => s.isPluginEnabled(BROWSER_VIEWER_PLUGIN_ID))
  const hasDatabaseTool = useHasDatabaseTool()
  const activeExtensionPages = useMemo(() => {
    void extensionRegistryVersion
    return extensionRegistry.getActivePages({
      isOfficeMode: isOfficeProfile,
      enabledPlugins,
    })
  }, [enabledPlugins, extensionRegistryVersion, isOfficeProfile])
  const noospherePage = activeExtensionPages.find((page) => page.id === 'noosphere')
  const groupsPage = activeExtensionPages.find((page) => page.id === 'groups')
  const learningPage = activeExtensionPages.find((page) => page.id === 'learning')
  const analyticsPage = activeExtensionPages.find((page) => page.id === 'analytics')
  const backupsPage = activeExtensionPages.find((page) => page.id === 'backups')
  const meetingsPage = activeExtensionPages.find((page) => page.id === 'meetings')
  const digestPage = activeExtensionPages.find((page) => page.id === 'digest')
  const extensionsHydrated = useExtensionStore((s) => s.hydrated)
  const extensionsError = useExtensionStore((s) => s.error)
  const extensionItems = useExtensionStore((s) => s.items)
  const extensionEsmStates = useExtensionStore((s) => s.esmStates)
  const routeExtPluginItem = routeExtPluginId
    ? extensionItems.find((item) => item.id === routeExtPluginId)
    : undefined
  const routeExtEsmState = routeExtPluginId ? extensionEsmStates[routeExtPluginId] : undefined
  const matchedExtPage = useMemo(() => {
    void extensionRegistryVersion
    if (!isExtPageRoute || !routeExtPluginId || !routeExtPageId) return undefined
    return extensionRegistry.getPageById(routeExtPluginId, routeExtPageId)
  }, [extensionRegistryVersion, isExtPageRoute, routeExtPageId, routeExtPluginId])
  const effectiveExtPage =
    matchedExtPage &&
    isPluginEnabledInMap(matchedExtPage.pluginId, enabledPlugins) &&
    !(isOfficeMode && matchedExtPage.hideInOfficeMode)
      ? matchedExtPage
      : undefined
  const routeExtManifestPage = routeExtPluginItem?.contributes?.pages?.find(
    (entry) => entry.id === routeExtPageId,
  )
  const routeExtBlockedByOfficeManifest =
    isOfficeMode && Boolean(routeExtManifestPage?.hide_in_office_mode)
  const isRouteExtEligibleEsm = Boolean(
    routeExtPluginItem &&
    routeExtPluginItem.frontend?.mode === 'esm' &&
    routeExtPluginItem.enabled &&
    routeExtPluginItem.permissions_granted !== false &&
    !(routeExtPluginItem.pending_permissions && routeExtPluginItem.pending_permissions.length > 0) &&
    isPluginEnabledInMap(routeExtPluginItem.id, enabledPlugins) &&
    !routeExtBlockedByOfficeManifest,
  )
  const isRouteExtSettled =
    routeExtEsmState?.status === 'loaded' || routeExtEsmState?.status === 'error'
  const isExtPagePending = Boolean(
    isExtPageRoute &&
    !matchedExtPage &&
    ((!extensionsHydrated && !extensionsError) || (isRouteExtEligibleEsm && !isRouteExtSettled)),
  )
  const standardWorkspaceRouteMeta = isGroupRoute
    ? { pluginId: WORKSPACE_GROUPS_PLUGIN_ID, page: groupsPage, hideInOfficeMode: true, label: '群聊', mode: 'groups' as const }
    : isNoosphereRoute
      ? { pluginId: WORKSPACE_NOOSPHERE_PLUGIN_ID, page: noospherePage, hideInOfficeMode: false, label: '识海', mode: 'noosphere' as const }
      : isLearningRoute
      ? { pluginId: WORKSPACE_LEARNING_RADAR_PLUGIN_ID, page: learningPage, hideInOfficeMode: true, label: '成长雷达', mode: 'learning' as const }
      : isAnalyticsRoute
        ? { pluginId: WORKSPACE_ANALYTICS_GATEWAY_PLUGIN_ID, page: analyticsPage, hideInOfficeMode: true, label: '用量统计', mode: 'analytics' as const }
        : isBackupsRoute
          ? { pluginId: WORKSPACE_BACKUPS_PLUGIN_ID, page: backupsPage, hideInOfficeMode: true, label: '备份同步', mode: 'backups' as const }
          : isMeetingsRoute
            ? { pluginId: WORKSPACE_MEETINGS_PLUGIN_ID, page: meetingsPage, hideInOfficeMode: false, label: '会议', mode: 'meetings' as const }
            : isDigestRoute
              ? { pluginId: WORKSPACE_DIGEST_PLUGIN_ID, page: digestPage, hideInOfficeMode: false, label: '复盘', mode: 'digest' as const }
              : null
  const workspaceRoutePluginItem = standardWorkspaceRouteMeta
    ? extensionItems.find((item) => item.id === standardWorkspaceRouteMeta.pluginId)
    : undefined
  const workspaceRouteEsmState = standardWorkspaceRouteMeta
    ? extensionEsmStates[standardWorkspaceRouteMeta.pluginId]
    : undefined
  const isWorkspaceRouteEligibleEsm = Boolean(
    workspaceRoutePluginItem &&
    workspaceRoutePluginItem.frontend?.mode === 'esm' &&
    workspaceRoutePluginItem.enabled &&
    workspaceRoutePluginItem.permissions_granted !== false &&
    !(workspaceRoutePluginItem.pending_permissions && workspaceRoutePluginItem.pending_permissions.length > 0) &&
    isPluginEnabledInMap(workspaceRoutePluginItem.id, enabledPlugins),
  )
  const isWorkspaceRouteSettled =
    workspaceRouteEsmState?.status === 'loaded' || workspaceRouteEsmState?.status === 'error'
  const pluginSettingsHydrated = usePluginSettingsStore((s) => s.hydrated)
  const pluginSettingsFailed = usePluginSettingsStore((s) => s.hydrateFailed)
  const isWorkspacePagePending = Boolean(
    standardWorkspaceRouteMeta &&
    !standardWorkspaceRouteMeta.page &&
    !(isOfficeMode && standardWorkspaceRouteMeta.hideInOfficeMode) &&
    (
      (!pluginSettingsHydrated && !pluginSettingsFailed) ||
      (isPluginEnabledInMap(standardWorkspaceRouteMeta.pluginId, enabledPlugins) &&
        ((!extensionsHydrated && !extensionsError) ||
          (isWorkspaceRouteEligibleEsm && !isWorkspaceRouteSettled)))
    ),
  )
  const STANDARD_MOBILE_PAGE_IDS = useMemo(
    () => new Set(['noosphere', 'groups', 'learning', 'analytics', 'backups', 'meetings', 'digest', 'monitor', 'agentAccounts']),
    [],
  )
  const dynamicMobilePages = useMemo(
    () =>
      activeExtensionPages.filter(
        (page) =>
          page.source !== 'builtin' &&
          !STANDARD_MOBILE_PAGE_IDS.has(page.id) &&
          page.showInMobileApps !== false,
      ),
    [STANDARD_MOBILE_PAGE_IDS, activeExtensionPages],
  )
  const meetingsPluginEnabled = Boolean(meetingsPage)
  const digestPluginEnabled = Boolean(digestPage)
  const showLearningEntry = Boolean(learningPage)
  const showGroupsEntry = Boolean(groupsPage)
  const showBotsEntry = true
  const showAnalyticsEntry = Boolean(analyticsPage)
  const showBackupsEntry = Boolean(backupsPage)
  const showIntegrationsEntry = integrationsPluginEnabled
  const effectiveGroupRoute = isGroupRoute && showGroupsEntry
  const effectiveLearningRoute = isLearningRoute && showLearningEntry
  const effectiveBotsRoute = isBotsRoute && showBotsEntry
  const effectiveAnalyticsRoute = isAnalyticsRoute && showAnalyticsEntry
  const effectiveBackupsRoute = isBackupsRoute && showBackupsEntry
  const effectiveMeetingsRoute = isMeetingsRoute && meetingsPluginEnabled
  const effectiveDigestRoute = isDigestRoute && digestPluginEnabled
  const effectiveInboxRoute = isInboxRoute
  const effectiveNoosphereVoiceRoute = isNoosphereVoiceRoute && noosphereAvatarPluginEnabled
  const effectiveNoospherePageRoute = isNoosphereRoute && noospherePluginEnabled && Boolean(noospherePage)
  const effectiveNoosphereRoute = effectiveNoosphereVoiceRoute || effectiveNoospherePageRoute
  const effectiveNoosphereChatRoute = isNoosphereChatRoute && noosphereBound
  const effectivePluginsRoute = isPluginsRoute
  const effectiveSettingsRoute = isSettingsRoute
  const effectiveIntegrationRoute = isIntegrationRoute && showIntegrationsEntry
  const effectiveExtPageRoute = isExtPageRoute && Boolean(effectiveExtPage)
  const effectiveHomeRoute = isHomeRoute && isOfficeProfile
  const isNoosphereUnifiedView = Boolean(
    noosphereBound &&
    conciergeQuery.data &&
    (effectiveNoosphereChatRoute || (!isNonChatRoute && !selected && !isOfficeProfile)),
  )
  const isOfficeHomeView = isOfficeProfile && (effectiveHomeRoute || (!isNonChatRoute && !selected))
  const isModuleRoute =
    effectiveInboxRoute ||
    effectiveNoosphereRoute ||
    effectiveNoosphereChatRoute ||
    effectiveMeetingsRoute ||
    effectiveDigestRoute ||
    effectiveBotsRoute ||
    effectiveAnalyticsRoute ||
    effectiveBackupsRoute ||
    effectivePluginsRoute ||
    effectiveSettingsRoute ||
    effectiveIntegrationRoute ||
    effectiveExtPageRoute ||
    isExtPagePending ||
    isWorkspacePagePending
  const isBlockedRoute =
    (isGroupRoute && !effectiveGroupRoute && !isWorkspacePagePending) ||
    (isLearningRoute && !effectiveLearningRoute && !isWorkspacePagePending) ||
    (isBotsRoute && !effectiveBotsRoute) ||
    (isAnalyticsRoute && !effectiveAnalyticsRoute && !isWorkspacePagePending) ||
    (isBackupsRoute && !effectiveBackupsRoute && !isWorkspacePagePending) ||
    (isMeetingsRoute && !effectiveMeetingsRoute && !isWorkspacePagePending) ||
    (isDigestRoute && !effectiveDigestRoute && !isWorkspacePagePending) ||
    (isIntegrationRoute && !effectiveIntegrationRoute) ||
    (isExtPageRoute && !effectiveExtPageRoute && !isExtPagePending) ||
    (isHomeRoute && !effectiveHomeRoute) ||
    (isNoosphereRoute && !effectiveNoospherePageRoute && !isWorkspacePagePending) ||
    (isNoosphereVoiceRoute && !effectiveNoosphereVoiceRoute) ||
    (isNoosphereChatRoute && !(noosphereAvatarPluginEnabled && conciergeQuery.isPending) && !noosphereBound)
  const activeOfficePage: 'home' | 'chat' | 'noosphere' | 'inbox' | 'meetings' | 'digest' | null =
    isOfficeHomeView
      ? 'home'
      : effectiveNoosphereRoute
        ? 'noosphere'
        : effectiveInboxRoute
          ? 'inbox'
          : effectiveMeetingsRoute
            ? 'meetings'
            : effectiveDigestRoute
              ? 'digest'
              : (!isNonChatRoute && selected)
                ? 'chat'
                : null
  const { isUnread, markRead } = useSessionUnread(selected ? scopeKey(selected.agent_id, selected.id) : undefined)
  const { totalCount: inboxTotalCount, urgentCount: inboxUrgentCount } = useActionInbox(selected ? scopeKey(selected.agent_id, selected.id) : undefined)
  const [sheet, setSheet] = useState<'sessions' | 'apps' | 'inbox' | 'outline' | 'checkpoints' | 'status' | 'goal' | 'tasks' | 'task' | 'swarm' | 'schedules' | 'models' | 'connections' | 'accounts' | 'gateway' | 'blackboard' | 'browser' | 'kernels' | null>(() =>
    location.pathname.startsWith('/agent-accounts') || location.pathname.startsWith('/mobile/agent-accounts') ? 'accounts' : null,
  )
  const integrationItems = useIntegrationsStore((s) => s.items)
  useEffect(() => {
    if (showIntegrationsEntry && (effectiveIntegrationRoute || sheet === 'apps')) {
      void useIntegrationsStore.getState().hydrate()
    }
  }, [effectiveIntegrationRoute, sheet, showIntegrationsEntry])
  const activeIntegration = routeIntegrationId ? integrationItems.find((entry) => entry.id === routeIntegrationId) : undefined
  const activeIntegrationTitle = useMemo(() => {
    if (!activeIntegration) return '外链集成'
    const clean = activeIntegration.name.trim()
    if (clean) return clean
    try {
      return new URL(activeIntegration.url).hostname || activeIntegration.url
    } catch {
      return activeIntegration.url
    }
  }, [activeIntegration])
  const [databaseTarget, setDatabaseTarget] = useState<ProjectGroup | null>(null)
  const lastChatRef = useRef<{ agentId: string; sessionId: string } | null>(null)
  useEffect(() => {
    if (selected) {
      lastChatRef.current = { agentId: selected.agent_id, sessionId: selected.id }
    }
  }, [selected])
  useEffect(() => {
    const onOpenSettings = (event: Event) => {
      const detail = (event as CustomEvent<{ tab?: string; pluginId?: string }>).detail
      const params = new URLSearchParams()
      if (detail?.tab) params.set('tab', detail.tab)
      if (detail?.pluginId) params.set('pluginId', detail.pluginId)
      const qs = params.toString()
      setSheet(null)
      navigate(mobileUrl(qs ? `/mobile/settings?${qs}` : '/mobile/settings'))
    }
    window.addEventListener('astrorder:open-settings', onOpenSettings)
    return () => window.removeEventListener('astrorder:open-settings', onOpenSettings)
  }, [mobileUrl, navigate])
  const [drawerTab, setDrawerTab] = useState<'sessions' | 'groups'>(() => (effectiveGroupRoute ? 'groups' : 'sessions'))
  const [groupSearch, setGroupSearch] = useState('')
  const [createGroupOpened, setCreateGroupOpened] = useState(false)
  const storeGroups = useAstrorderStore(state => state.botGroups)
  const botGroupsQuery = useQuery({
    queryKey: ['astrorder', 'bot-groups'],
    queryFn: async () => {
      try {
        return await api.listBotGroups()
      } catch {
        return { items: [] as BotGroup[], count: 0 }
      }
    },
    enabled: !isOfficeMode && (effectiveGroupRoute || (sheet === 'sessions' && showGroupsEntry)),
    staleTime: 10000,
    retry: false,
  })
  const botGroupList = useMemo(() => {
    const map = new Map<string, BotGroup>()
    for (const group of Object.values(storeGroups)) map.set(group.id, group)
    for (const group of botGroupsQuery.data?.items || []) map.set(group.id, group)
    return Array.from(map.values())
  }, [storeGroups, botGroupsQuery.data?.items])
  const selectedGroup = routeGroupId ? botGroupList.find(g => g.id === routeGroupId) || null : null
  const upsertGroupInCache = useCallback((group: BotGroup) => {
    useAstrorderStore.setState((state) => ({
      botGroups: { ...state.botGroups, [group.id]: group },
    }))
    queryClient.setQueryData<{ items: BotGroup[]; count: number }>(['astrorder', 'bot-groups'], (prev) => {
      const items = prev?.items || []
      const exists = items.some((item) => item.id === group.id)
      const next = exists ? items.map((item) => (item.id === group.id ? group : item)) : [group, ...items]
      return { items: next, count: next.length }
    })
  }, [queryClient])
  const openDrawer = useCallback((tab?: 'sessions' | 'groups') => {
    const requestedTab = tab ?? (effectiveGroupRoute ? 'groups' : 'sessions')
    const nextTab = showGroupsEntry ? requestedTab : 'sessions'
    setDrawerTab(nextTab)
    setSheet('sessions')
    if (nextTab === 'groups') void botGroupsQuery.refetch()
    else void openState.refetch()
  }, [effectiveGroupRoute, showGroupsEntry, botGroupsQuery, openState])
  const selectGroup = (group: BotGroup) => {
    if (!showGroupsEntry) return
    navigate(mobileUrl(`/mobile/groups/${encodeURIComponent(group.id)}`), { replace: true })
    setSheet(null)
  }
  useEffect(() => {
    if (sheet !== 'sessions') {
      setDrawerTab(effectiveGroupRoute ? 'groups' : 'sessions')
    }
  }, [effectiveGroupRoute, sheet])
  useEffect(() => {
    if (!isOfficeMode) return
    if (drawerTab === 'groups') setDrawerTab('sessions')
    setDatabaseTarget(null)
    if (sheet && ['kernels', 'gateway', 'swarm', 'checkpoints', 'blackboard', 'goal', 'tasks', 'schedules', 'accounts', 'connections'].includes(sheet)) {
      setSheet(null)
    }
  }, [isOfficeMode, drawerTab, sheet])
  const [workbenchMounted, setWorkbenchMounted] = useState(false)
  const [workbenchOpened, setWorkbenchOpened] = useState(false)
  const closeWorkbench = useCallback(() => setWorkbenchOpened(false), [])
  const openWorkbench = () => { setSheet(null); setWorkbenchMounted(true); setWorkbenchOpened(true) }
  const [sessionTransition, setSessionTransition] = useState<SessionCardCut>('next-down')
  const [sessionDrag, setSessionDrag] = useState<SessionCardPose | null>(null)
  const edgeTouch = useRef<{ x: number; y: number } | null>(null)
  const drawerTouch = useRef<{ x: number; y: number; currentX: number; currentY: number } | null>(null)
  const drawerSheet = useRef<HTMLElement | null>(null)
  const drawerSettleTimer = useRef<number | null>(null)
  const [drawerOffset, setDrawerOffset] = useState<number | null>(null)
  const [drawerSettling, setDrawerSettling] = useState(false)
  const select = (session: Session, transition?: SessionCardCut) => {
    markRead(scopeKey(session.agent_id, session.id))
    const currentIndex = navigableSessions.findIndex(item => item.id === selected?.id && item.agent_id === selected?.agent_id)
    const nextIndex = navigableSessions.findIndex(item => item.id === session.id && item.agent_id === session.agent_id)
    const inferred: SessionCardCut = nextIndex >= 0 && currentIndex >= 0 && nextIndex < currentIndex ? 'previous-up' : 'next-down'
    setSessionDrag(null)
    setSessionTransition(transition || inferred)
    navigate(mobileUrl(`/mobile/chat/${encodeURIComponent(session.id)}?agent_id=${encodeURIComponent(session.agent_id)}`), { replace: true })
    setSheet(null)
  }
  const openSessionById = (aid: string, sid: string) => {
    const target = useAstrorderStore.getState().sessions[scopeKey(aid, sid)]
      || sessions.find(s => s.agent_id === aid && s.id === sid)
    if (target) {
      select(target)
    } else {
      navigate(mobileUrl(`/mobile/chat/${encodeURIComponent(sid)}?agent_id=${encodeURIComponent(aid)}`), { replace: true })
      setSheet(null)
    }
  }
  const returnToChat = useCallback(() => {
    setSheet(null)
    const remembered = lastChatRef.current
      ? sessions.find((s) => s.agent_id === lastChatRef.current?.agentId && s.id === lastChatRef.current?.sessionId)
      : undefined
    const next = remembered || sessions[0]
    if (next) {
      navigate(mobileUrl(`/mobile/chat/${encodeURIComponent(next.id)}?agent_id=${encodeURIComponent(next.agent_id)}`), { replace: true })
    } else if (noosphereBound) {
      navigate(mobileUrl('/mobile/noosphere/chat'), { replace: true })
    } else if (isOfficeMode) {
      navigate(mobileUrl('/mobile/home'), { replace: true })
    } else {
      navigate(mobileUrl('/mobile'), { replace: true })
    }
  }, [isOfficeMode, mobileUrl, navigate, noosphereBound, sessions])
  const exitNoosphereVoice = useCallback(() => {
    setSheet(null)
    if (route.get('from') === 'desktop') {
      navigate('/chat', { replace: true })
      return
    }
    if (noosphereBound) {
      navigate(mobileUrl('/mobile/noosphere/chat'), { replace: true })
      return
    }
    returnToChat()
  }, [mobileUrl, navigate, noosphereBound, returnToChat, route])
  const openChatFromOfficeNav = () => {
    triggerIOSHaptic('selection')
    setSheet(null)
    if (!isNonChatRoute && selected) return
    returnToChat()
  }
  useEffect(() => {
    if (isBlockedRoute) {
      const next = sessions[0]
      if (next) {
        navigate(mobileUrl(`/mobile/chat/${encodeURIComponent(next.id)}?agent_id=${encodeURIComponent(next.agent_id)}`), { replace: true })
      } else {
        navigate(mobileUrl(isOfficeMode ? '/mobile/home' : '/mobile'), { replace: true })
      }
      return
    }
    if (isNonChatRoute) return
    if (routeId && !disconnectedRoute) return
    if (isOfficeMode) {
      if (disconnectedRoute) navigate(mobileUrl('/mobile/home'), { replace: true })
      return
    }
    if (noosphereAvatarPluginEnabled && conciergeQuery.isPending) return
    if (noosphereBound) {
      if (disconnectedRoute) navigate(mobileUrl('/mobile'), { replace: true })
      return
    }
    const next = sessions[0]
    if (next) navigate(mobileUrl(`/mobile/chat/${encodeURIComponent(next.id)}?agent_id=${encodeURIComponent(next.agent_id)}`), { replace: true })
    else if (disconnectedRoute) navigate(mobileUrl('/mobile'), { replace: true })
  }, [isBlockedRoute, isOfficeMode, isNonChatRoute, routeId, disconnectedRoute, sessions, navigate, mobileUrl, noosphereAvatarPluginEnabled, conciergeQuery.isPending, noosphereBound])
  const resources = useSessionResources(selected, true, true, MOBILE_RESOURCE_OPTIONS)
  const sessionModel = useSessionModel(selected)
  const userIdle = useUserIdle()
  const sessionUsage = useQuery({ queryKey: ['astrorder', 'session_usage', selected?.id, selected?.agent_id], queryFn: () => api.getSessionUsage(selected!.id, selected!.agent_id), enabled: Boolean(selected) && !isOfficeMode, retry: false, staleTime: 10_000, refetchIntervalInBackground: false, refetchInterval: !userIdle && selected?.status === 'running' ? 8_000 : false })
  const readOnly = selected?.control_state === 'readonly' || sessionModel.data?.read_only === true
  const selectedAgent = selected ? agents[selected.agent_id] : undefined
  const isAntigravity = selectedAgent?.kind === 'antigravity' || selectedAgent?.kind === 'antigravity-ssh'
  const sessionSwarm = useSessionSwarm(selected, selectedAgent, !isOfficeMode && sheet === 'swarm')
  const sessionSchedules = useSessionSchedules(selected)
  const sessionCheckpoints = useSessionCheckpoints(selected, Boolean(selected?.workspace) && !isOfficeMode)
  const enabledSchedules = useMemo(
    () => (sessionSchedules.data || []).filter((item) => item.enabled),
    [sessionSchedules.data],
  )
  const nextScheduleChip = useMemo(() => {
    const withNext = enabledSchedules
      .filter((item) => Boolean(item.next_run_at))
      .sort((a, b) => (a.next_run_at || '').localeCompare(b.next_run_at || ''))
    if (withNext.length === 0) return ''
    return formatNextRunChip(withNext[0].next_run_at)
  }, [enabledSchedules])
  const accountTarget = sessionAccountTarget(selected ?? undefined, selectedAgent)
  const modelReadOnly = readOnly || sessionModel.data?.model_read_only === true
  const reasoningReadOnly = modelReadOnly || sessionModel.data?.reasoning_read_only === true
  const messages = resources.visibleMessages
  const activeWorktreeState = useSessionActiveWorktree({
    session: selected,
    messages,
    enabled: !isOfficeMode && !isNonChatRoute,
  })
  const viewSession = activeWorktreeState.effectiveSession ?? selected
  const tasks = useAstrorderStore(useShallow(state => selected ? selectTasks(state, selected.agent_id, selected.id) : []))
  const commands = useAstrorderStore(useShallow(state => selected ? selectCommands(state, selected.agent_id, selected.id) : []))
  const goal = selectSessionGoal(tasks)
  const goalSupported = ['codex', 'hermes'].includes(agents[selected?.agent_id || '']?.kind)
  const background = useBackgroundProcesses(selected, goalSupported)
  const runtimeTasks = [...tasks.filter(task => task.kind !== 'background'), ...background.items]
  const visibleTasks = runtimeTasks.filter(task => !isGoalTask(task) && task.kind !== 'tool')
  const activeTasks = visibleTasks.filter(task => ['pending', 'running', 'waiting_approval'].includes(task.status))
  const activeSubagents = tasks.filter(task => task.kind === 'subagent' && (task.status === 'running' || task.status === 'waiting_approval' || task.status === 'pending') && task.progress?.blocking !== false)
  const approvals = useAstrorderStore(useShallow(state => selected ? selectApprovals(state, selected.agent_id, selected.id) : []))
  const selectedLiveAt = useAstrorderStore((state) => (selected ? state.liveActivityAt[scopeKey(selected.agent_id, selected.id)] : undefined))
  const liveActive = typeof selectedLiveAt === 'number' && Date.now() - selectedLiveAt >= 0 && Date.now() - selectedLiveAt < LIVE_ACTIVITY_MS
  const nativeBusy = selected?.status === 'running' || selected?.status === 'waiting_approval' || activeSubagents.length > 0
  const [messageAction, setMessageAction] = useState<(MessageActionAnchor & { sessionKey: string }) | null>(null)
  const closeMessageMenu = useCallback(() => setMessageAction(null), [])
  const [taskSelection, setTaskSelection] = useState<Pick<Task, 'id' | 'agent_id' | 'session_id'> | null>(null)
  const task = tasks.find(item => item.id === taskSelection?.id && item.agent_id === taskSelection.agent_id && item.session_id === taskSelection.session_id) ?? null

  const [imageGallery, setImageGallery] = useState<{ images: string[]; index: number } | null>(null)
  const [videoPreview, setVideoPreview] = useState<MobileVideoItem | null>(null)
  const openImagePreview = useCallback((url: string, gallery?: string[]) => {
    if (gallery && gallery.length > 1) {
      const idx = gallery.indexOf(url)
      setImageGallery({ images: gallery, index: idx >= 0 ? idx : 0 })
      return
    }
    setImageGallery({ images: [url], index: 0 })
  }, [])
  const openVideoPreview = useCallback((url: string, name: string) => {
    setVideoPreview({ url, name })
  }, [])
  const openSqlSnippet = (sql: string) => {
    if (!selected) return
    useSidecarStore.getState().switchSession(`${selected.agent_id}:${selected.id}`)
    openSqlSnippetInDatabaseTool({ sql, session: selected })
    openWorkbench()
  }
  const openFile = (path: string) => {
    if (!viewSession) return
    if (hasActiveDatabaseTool() && isSqlFilePath(path)) {
      useSidecarStore.getState().switchSession(`${viewSession.agent_id}:${viewSession.id}`)
      void openSqlFileInDatabaseTool({ path, session: viewSession })
      openWorkbench()
      return
    }
    const artifact = resolveArtifactFromPath(path, viewSession)
    const viewer = artifactViewerRegistry.findViewer(artifact)
    if (!viewer) { notify('该文件暂不支持在工作区中打开', 'yellow'); return }
    useSidecarStore.getState().switchSession(`${viewSession.agent_id}:${viewSession.id}`)
    useSidecarStore.getState().openArtifact(artifact, viewer.id)
    openWorkbench()
  }
  const key = selected ? scopeKey(selected.agent_id, selected.id) : ''
  useEffect(closeMessageMenu, [key, closeMessageMenu])
  useEffect(() => { setSessionError(null); setSubmittedCommandId(null) }, [selected?.id, selected?.agent_id])
  const { draft, setDraft } = usePersistentDraft(selected?.agent_id || '', selected?.id || '')
  const text = draft.text
  const activeAccent = useAccentColor()
  const voice = useVoiceInput(key, (transcript, event) => {
    if (event.kind === 'final' && event.submit) {
      void send(transcript)
    } else {
      setDraft(current => ({ ...current, text: applyVoiceTranscript(current.text, transcript, event) }))
    }
  })
  const setText = (value: string) => setDraft(current => ({ ...current, text: value }))
  const files = draft.attachments.map(item => item.file)
  const updateFiles = (value: File[]) => setDraft(current => ({ ...current, attachments: value.map(file => current.attachments.find(item => item.file === file) || { key: newCommandId(), file }) }))
  const [quotes, setQuotes] = useState<Record<string, string>>({})
  const [iosClipboardImage, setIosClipboardImage] = useState(() => getIOSClipboardImageState())
  const [dismissedClipboardCount, setDismissedClipboardCount] = useState<number | null>(null)
  const [pastingClipboardImage, setPastingClipboardImage] = useState(false)
  useEffect(() => {
    if (!isIOSNativeShell()) return
    const syncClip = (ev?: Event) => {
      const detail = (ev as CustomEvent<{ hasImage?: boolean; changeCount?: number }> | undefined)?.detail
      if (detail && typeof detail.hasImage === 'boolean') {
        setIosClipboardImage({ hasImage: detail.hasImage, changeCount: typeof detail.changeCount === 'number' ? detail.changeCount : 0 })
      } else {
        setIosClipboardImage(getIOSClipboardImageState())
      }
    }
    syncClip()
    window.addEventListener('astrorder:ios-clipboard-change', syncClip)
    return () => window.removeEventListener('astrorder:ios-clipboard-change', syncClip)
  }, [])
  const handlePasteIOSClipboardImage = async () => {
    if (pastingClipboardImage) return
    setPastingClipboardImage(true)
    try {
      const file = await readClipboardImageFileViaIOS()
      setDismissedClipboardCount(iosClipboardImage.changeCount)
      if (!file) {
        notify('剪贴板中未读取到图片', 'yellow')
        return
      }
      updateFiles([...files, file])
      notify('已粘贴剪贴板图片')
    } finally {
      setPastingClipboardImage(false)
    }
  }
  const quote = quotes[key] || ''
  const setQuote = (value: string) => setQuotes(prev => ({ ...prev, [key]: value }))
  const [outbox] = useState(() => sharedServerOutbox(mobileOutboxStorage))
  const [directOutbox] = useState(() => new LocalOutbox(directOutboxStorage, {
    upload: api.uploadAttachment,
    send: async payload => { const result = await api.createCommand(payload); useAstrorderStore.getState().mergeCommands([result]); return result },
  }))
  const directQueue = useSyncExternalStore(directOutbox.subscribe, directOutbox.snapshot)
  const serverQueue = useSyncExternalStore(outbox.subscribe, outbox.snapshot)
  const queue = [...serverQueue, ...directQueue.filter(row => !serverQueue.some(other => other.payload.id === row.payload.id && other.payload.agent_id === row.payload.agent_id && other.payload.session_id === row.payload.session_id))]
  const [outboxReady, setOutboxReady] = useState(false)
  useEffect(() => { let mounted = true; void Promise.all([outbox.load(), directOutbox.load()]).then(() => { if (mounted) setOutboxReady(true) }).catch(error => notifications.show({ message: messageError(error), color: 'red' })); return () => { mounted = false } }, [outbox, directOutbox])
  const pending = queue.filter(row => row.payload.agent_id === selected?.agent_id && row.payload.session_id === selected?.id && !['accepted', 'running', 'completed'].includes(row.state))
  const queuePause = selected && !nativeBusy && pending.some(row => row.state === 'queued') ? queueBlockReason(commands, selected.agent_id, selected.id) : null
  const busy = nativeBusy || pending.some(row => ['submitting', 'accepted', 'running'].includes(row.state))
  const canSubmit = !readOnly && !sessionModel.isPending && connection === 'connected' && agents[selected?.agent_id || '']?.status === 'ready' && resources.commands.isSuccess
  const canDispatch = canSubmit && !nativeBusy
  useEffect(() => { if (outboxReady) void Promise.all([outbox.reconcile(commands, sessions), directOutbox.reconcile(commands, sessions)]).catch(error => notifications.show({ message: messageError(error), color: 'red' })) }, [outbox, directOutbox, outboxReady, commands, sessions])
  useEffect(() => {
    if (outboxReady && canDispatch && !sending.current && selected && queue.some(row => row.state === 'queued' && row.payload.agent_id === selected.agent_id && row.payload.session_id === selected.id)) {
      void outbox.flush(selected.agent_id, selected.id).then(async result => {
        const failed = outbox.snapshot().find(row => row.payload.agent_id === selected.agent_id && row.payload.session_id === selected.id && (row.state === 'failed' || row.state === 'unknown') && row.error)
        if (failed?.error) notify(failed.error, 'red')
        if (result) {
          await Promise.all([
            queryClient.invalidateQueries({ queryKey: ['astrorder', 'commands', selected.agent_id, selected.id] }),
            queryClient.invalidateQueries({ queryKey: ['astrorder', 'messages', selected.agent_id, selected.id] }),
          ])
        }
      }).catch(error => notifications.show({ message: messageError(error), color: 'red' }))
    }
  }, [outbox, outboxReady, canDispatch, selected, queue, queryClient])
  const sending = useRef(false)
  const autoRetryingRef = useRef(false)
  const [submitting, setSubmitting] = useState(false)
  useEffect(() => {
    if (!outboxReady) return
    const retryUnsentOnReconnect = async () => {
      if (autoRetryingRef.current || sending.current) return
      try { if (typeof navigator !== 'undefined' && navigator.onLine === false) return } catch { /* ignore stubbed navigator */ }
      const candidates: Array<{ owner: typeof outbox | typeof directOutbox; entry: OutboxEntry }> = []
      for (const owner of [outbox, directOutbox]) {
        for (const row of owner.snapshot()) {
          if (row.state === 'failed' && row.unsent === true) {
            candidates.push({ owner, entry: row })
          }
        }
      }
      if (candidates.length === 0) return
      autoRetryingRef.current = true
      let retriedCount = 0
      try {
        for (const { owner, entry } of candidates) {
          const nextId = await owner.retry(entry.payload.agent_id, entry.payload.session_id, entry.payload.id)
          if (!nextId) continue
          retriedCount += 1
          await owner.flush(entry.payload.agent_id, entry.payload.session_id, nextId)
          await Promise.all([
            queryClient.invalidateQueries({ queryKey: ['astrorder', 'commands', entry.payload.agent_id, entry.payload.session_id] }),
            queryClient.invalidateQueries({ queryKey: ['astrorder', 'messages', entry.payload.agent_id, entry.payload.session_id] }),
          ])
        }
        if (retriedCount > 0) {
          triggerIOSHaptic('light')
          notifications.show({ message: `网络已恢复，自动续发 ${retriedCount} 条消息`, color: 'teal', autoClose: 2600 })
        }
      } catch {
        // leave failed entry in queue for manual retry
      } finally {
        autoRetryingRef.current = false
      }
    }
    if (connection === 'connected') {
      void retryUnsentOnReconnect()
    }
    const onOnline = () => { void retryUnsentOnReconnect() }
    const onIOSNet = (event: Event) => {
      const detail = (event as CustomEvent<{ online?: boolean }>).detail
      if (detail?.online) void retryUnsentOnReconnect()
    }
    window.addEventListener('online', onOnline)
    window.addEventListener('astrorder:ios-network-change', onIOSNet)
    return () => {
      window.removeEventListener('online', onOnline)
      window.removeEventListener('astrorder:ios-network-change', onIOSNet)
    }
  }, [connection, directOutbox, outbox, outboxReady, queryClient])
  const queueHold = useRef<{ pointerId: number; entry: OutboxEntry; startY: number; armed: boolean } | null>(null)
  const [queueLift, setQueueLift] = useState<{ id: string; text: string; x: number; y: number; zone: 'send' | 'edit' | null } | null>(null)
  const fileInput = useRef<HTMLInputElement>(null)
  const textarea = useRef<HTMLTextAreaElement>(null)
  const composer = useRef<HTMLElement>(null)
  const workspaceRef = useRef<HTMLDivElement>(null)
  useMobileVisualViewport(workspaceRef)
  useLayoutEffect(() => {
    const panel = composer.current
    const transcript = panel?.closest('.mobile-workspace')?.querySelector<HTMLElement>('.m-transcript')
    if (!panel || !transcript) return
    const reserveSpace = () => {
      const clearance = `${panel.getBoundingClientRect().height + 24}px`
      transcript.style.setProperty('padding-bottom', clearance)
      transcript.style.setProperty('scroll-padding-bottom', clearance)
    }
    reserveSpace()
    const observer = new ResizeObserver(reserveSpace)
    observer.observe(panel)
    return () => {
      observer.disconnect()
      transcript.style.removeProperty('padding-bottom')
      transcript.style.removeProperty('scroll-padding-bottom')
    }
  }, [key, isNonChatRoute, isOfficeHomeView])
  useLayoutEffect(() => {
    const input = textarea.current
    if (!input) return
    input.style.height = '38px'
    input.style.height = `${Math.min(140, Math.max(38, input.scrollHeight))}px`
  }, [text, key])
  useEffect(() => {
    const onFocusComposer = (event: Event) => {
      const targetKey = (event as CustomEvent<string>).detail
      if (!targetKey || targetKey === key) {
        requestAnimationFrame(() => textarea.current?.focus({ preventScroll: true }))
      }
    }
    window.addEventListener('astrorder:focus-composer', onFocusComposer)
    return () => window.removeEventListener('astrorder:focus-composer', onFocusComposer)
  }, [key])
  const [sessionError, setSessionError] = useState<string | null>(null)
  const [submittedCommandId, setSubmittedCommandId] = useState<string | null>(null)
  const submittedCommand = submittedCommandId ? commands.find(c => c.id === submittedCommandId) : undefined
  const submittedCommandError = submittedCommand && (submittedCommand.state === 'failed' || submittedCommand.state === 'unknown') ? (submittedCommand.error || '原生命令执行失败。') : null
  const visibleError = sessionError || submittedCommandError
  const parsedGatewayError = visibleError ? interpretGatewayError(visibleError) : null
  const [filter, setFilter] = useState('all')
  const [filtersOpen, setFiltersOpen] = useState(false)
  const [agentFilter, setAgentFilter] = useState(() => {
    try { return localStorage.getItem('astrorder:mobile-agent-filter') || 'all' } catch { return 'all' }
  })
  const updateAgentFilter = (value: string) => {
    setAgentFilter(value)
    try { localStorage.setItem('astrorder:mobile-agent-filter', value) } catch {}
  }
  const [createOpened, setCreateOpened] = useState(false)
  const [addProjectOpened, setAddProjectOpened] = useState(false)
  const [createProject, setCreateProject] = useState<ProjectGroup | null>(null)
  const [renameProjectTarget, setRenameProjectTarget] = useState<ProjectGroup | null>(null)
  const [renameProjectName, setRenameProjectName] = useState('')
  const [renameProjectLoading, setRenameProjectLoading] = useState(false)
  const [confirmation, setConfirmation] = useState<MobileConfirmation | null>(null)
  const [confirmationLoading, setConfirmationLoading] = useState(false)
  const [search, setSearch] = useState('')
  const [searchHits, setSearchHits] = useState<MessageSearchHit[]>([])
  const [searchLoading, setSearchLoading] = useState(false)
  const [focusedCheckpointId, setFocusedCheckpointId] = useState<string | null>(null)
  const [outlineJump, setOutlineJump] = useState<{ id: string; seq: number } | null>(null)
  const [expandedEditorOpened, setExpandedEditorOpened] = useState(false)
  useEffect(() => {
    setOutlineJump(null)
    setExpandedEditorOpened(false)
  }, [key])
  const userTurns = useMemo(
    () =>
      messages
        .filter((m) => m.role === 'user' && m.text.trim().length > 0)
        .map((m, idx) => ({
          index: idx + 1,
          id: m.id,
          preview: m.text.trim().replace(/\s+/g, ' ').slice(0, 120),
          createdAt: m.created_at,
        })),
    [messages],
  )
  const handlePrefetchSession = useCallback(
    (target: Session) => {
      prefetchSessionMessages(queryClient, target)
    },
    [queryClient],
  )
  useEffect(() => {
    const trimmed = search.trim()
    if (sheet !== 'sessions' || drawerTab !== 'sessions' || trimmed.length < 2) {
      setSearchHits([])
      setSearchLoading(false)
      return
    }
    let cancelled = false
    setSearchLoading(true)
    const timer = window.setTimeout(() => {
      void api.searchMessages(trimmed, 12)
        .then((res) => { if (!cancelled) setSearchHits(res.items || []) })
        .catch(() => { if (!cancelled) setSearchHits([]) })
        .finally(() => { if (!cancelled) setSearchLoading(false) })
    }, 250)
    return () => { cancelled = true; window.clearTimeout(timer) }
  }, [drawerTab, search, sheet])
  const [handoffTarget, setHandoffTarget] = useState<Session | null>(null)
  const [forkWorktreeTarget, setForkWorktreeTarget] = useState<Session | null>(null)

  const handleForkChatBranch = async (session: Session) => {
    try {
      const created = await api.forkSession(session.id, {
        agent_id: session.agent_id,
        worktree: false,
      })
      useAstrorderStore.setState((state) => ({
        sessions: { ...state.sessions, [scopeKey(created.agent_id, created.id)]: created },
      }))
      notify('已创建聊天分支', 'teal')
      select(created)
      setSheet(null)
    } catch (err) {
      notify(err instanceof Error ? err.message : '创建聊天分支失败', 'red')
    }
  }
  const [renameSession, setRenameSession] = useState<Session | null>(null)
  const [renameTitle, setRenameTitle] = useState('')
  const [renameLoading, setRenameLoading] = useState(false)
  const [commandIndex, setCommandIndex] = useState(0)
  const [dismissedMenuText, setDismissedMenuText] = useState<string | null>(null)

  const commandMenuOpen = /^\/[^\s]*$/.test(text) && dismissedMenuText !== text
  const resourcesReady = !agents[selected?.agent_id || ''] || agents[selected?.agent_id || '']?.status === 'ready'
  const commandQuery = useAgentCommands(selected, resourcesReady && !!selected)
  const agentCommands = commandMenuOpen && selected
    ? filterAgentCommands(commandQuery.data?.items || [], text)
    : []
  const mentionMatch = text.match(/(?:^|[^A-Za-z0-9._%+-])(@[^\s@]*)$/)
  const mentionMenuOpen = Boolean(mentionMatch) && dismissedMenuText !== text
  const mentionText = mentionMatch?.[1]?.slice(1) || ''
  const mentionQuery = useAgentMentions(selected, resourcesReady && !!selected)
  const fileMentionQuery = useFileMentions(selected, mentionText, mentionMenuOpen && resourcesReady && !!selected)
  const botsMentionQuery = useBots(mentionMenuOpen && !!selected && !isOfficeMode)
  const botMentions = useMemo<AgentMention[]>(
    () =>
      isOfficeMode
        ? []
        : (botsMentionQuery.data?.items || []).map((bot) => ({
            name: `Bot:${bot.slug}`,
            description: `${bot.name}${bot.description ? ` · ${bot.description}` : ''}`,
            kind: 'bot' as const,
            path: `bot:${bot.slug}`,
            botSlug: bot.slug,
          })),
    [botsMentionQuery.data?.items, isOfficeMode],
  )
  const agentMentions = useMemo(
    () =>
      mentionMenuOpen && selected
        ? filterAgentMentions(
            [...botMentions, ...(mentionQuery.data?.items || []), ...(fileMentionQuery.data || [])],
            text,
            { officeMode: isOfficeMode },
          )
        : [],
    [mentionMenuOpen, selected, botMentions, mentionQuery.data?.items, fileMentionQuery.data, text, isOfficeMode],
  )

  const selectAgentCommand = (item: AgentCommand) => {
    const next = `/${item.name}${item.input_hint ? ' ' : ''}`
    setText(next)
    setDismissedMenuText(next)
    setCommandIndex(0)
    textarea.current?.focus()
  }

  const selectAgentMention = (item: AgentMention) => {
    setText(text.replace(/@[^\s@]*$/, formatAgentMention(item)))
    setCommandIndex(0)
    textarea.current?.focus()
  }

  const handleKeyDown = (event: ReactKeyboardEvent<HTMLTextAreaElement>) => {
    const choices = mentionMenuOpen ? agentMentions : agentCommands
    if (choices.length && ['ArrowDown', 'ArrowUp'].includes(event.key)) {
      event.preventDefault()
      setCommandIndex(index => (index + (event.key === 'ArrowDown' ? 1 : -1) + choices.length) % choices.length)
      return
    }
    if (choices.length && (event.key === 'Tab' || (event.key === 'Enter' && !event.shiftKey))) {
      event.preventDefault()
      if (event.nativeEvent.isComposing || event.keyCode === 229) return
      if (mentionMenuOpen) selectAgentMention(agentMentions[Math.min(commandIndex, agentMentions.length - 1)])
      else selectAgentCommand(agentCommands[Math.min(commandIndex, agentCommands.length - 1)])
      return
    }
    if (event.key === 'Escape' && (commandMenuOpen || mentionMenuOpen)) {
      event.preventDefault()
      setDismissedMenuText(text)
      return
    }
    if (event.key === 'Enter' && (event.metaKey || event.ctrlKey)) {
      event.preventDefault()
      if (event.nativeEvent.isComposing || event.keyCode === 229) return
      if (!submitting) void send()
    }
  }

  const handoffTargets = (session: Session) => sessionHandoffTargets(session, agents || {})

  const openRename = (s: Session) => {
    setRenameSession(s)
    setRenameTitle(s.title || '')
  }

  const handleRename = async () => {
    if (!renameSession || !renameTitle.trim()) return
    setRenameLoading(true)
    try {
      const updated = await api.updateSession(renameSession.id, {
        agent_id: renameSession.agent_id,
        title: renameTitle.trim(),
      })
      useAstrorderStore.setState((state) => ({
        sessions: { ...state.sessions, [scopeKey(updated.agent_id, updated.id)]: updated },
      }))
      setRenameSession(null)
      notify('会话已重命名', 'teal')
    } catch (e) {
      notify(e instanceof Error ? e.message : '重命名失败', 'red')
    } finally {
      setRenameLoading(false)
    }
  }

  const copySessionId = (s: Session) => {
    void navigator.clipboard?.writeText(s.id)
    notify('已复制会话 ID', 'teal')
  }

  const handleArchiveSession = async (s: Session) => {
    try {
      const res = await api.archiveSession(s.id, s.agent_id)
      const nextSession: Session = res?.session
        ? { ...s, ...res.session, archived: true }
        : { ...s, archived: true, archived_at: new Date().toISOString() }
      useAstrorderStore.getState().upsertSession(nextSession)
      notify('已归档并释放内存，Token 统计保留', 'teal')
    } catch (e) {
      notify(e instanceof Error ? e.message : '归档会话失败', 'red')
    }
  }

  const handleUnarchiveSession = async (s: Session) => {
    try {
      const res = await api.unarchiveSession(s.id, s.agent_id)
      const nextSession: Session = res?.session
        ? { ...s, ...res.session, archived: false, archived_at: null }
        : { ...s, archived: false, archived_at: null }
      useAstrorderStore.getState().upsertSession(nextSession)
      notify('已取消归档', 'teal')
    } catch (e) {
      notify(e instanceof Error ? e.message : '取消归档失败', 'red')
    }
  }

  const { preferences, updatePreferences, removeProjectPreferences } = useWorkspacePreferences()
  const { session_pins: pins, appearance, project_order: order, pinned_projects: pinnedProjects } = preferences
  const allGroups = useMemo(() => buildProjectGroups(sessions, agents, projects), [sessions, agents, projects])
  const stableOrder = useMemo(() => reconcileProjectOrder(order, allGroups.map(p => p.key)), [order, allGroups])
  const visible = navigableSessions.filter(s => {
    if (s.archived) return false
    if (!matchesAgent(s, agents, agentFilter)) return false
    if (filter === 'pinned' && !pins[scopeKey(s.agent_id, s.id)]) return false
    if (filter === 'open' && !isSessionOpen(s)) return false
    if (filter === 'recent' && Date.now() - Date.parse(s.updated_at) > 86400000) return false
    if (filter === 'unread') return isUnread(scopeKey(s.agent_id, s.id))
    return true
  })
  const archivedMobileSessions = useMemo(() => {
    const q = search.trim().toLowerCase()
    return navigableSessions.filter((s) => {
      if (!isArchivedRailSession(s)) return false
      if (!matchesAgent(s, agents, agentFilter)) return false
      if (!q) return true
      const searchable = `${s.title} ${displaySessionTitle(s)} ${s.workspace || ''} ${s.project_name || ''}`.toLowerCase()
      return searchable.includes(q)
    })
  }, [agentFilter, agents, navigableSessions, search])
  const grouped = buildProjectGroups(visible, agents, projects, search.trim().toLowerCase()).filter(project => (filter === 'all' && agentFilter === 'all') || project.sessions.length > 0)
  const groups = useMemo(() => {
    const pinnedSet = new Set(pinnedProjects)
    const ordered = stableOrder.flatMap(id => grouped.filter(p => p.key === id))
    const pinned = pinnedProjects.flatMap(id => grouped.filter(p => p.key === id))
    const unpinned = ordered.filter(p => !pinnedSet.has(p.key))
    return [...pinned, ...unpinned]
  }, [stableOrder, grouped, pinnedProjects])
  const notify = (message: string, color = 'blue') => notifications.show({ message, color, autoClose: color === 'red' ? 5000 : 2200, withCloseButton: color === 'red' })
  const [modelSearch, setModelSearch] = useState('')
  const [modelChoices, setModelChoices] = useState<ModelChoice[]>([])
  const [modelLoading, setModelLoading] = useState(false)

  const [modelSelection, setModelSelection] = useState<ModelChoiceGroup | null>(null)
  const [draftModelEffort, setDraftModelEffort] = useState<string | null>(null)
  const groupedModelChoices = useMemo(
    () => groupModelChoices(modelChoices, { treatAllAsAntigravity: isAntigravity }),
    [isAntigravity, modelChoices],
  )
  const parsedCurrentModel = useMemo(
    () => (isAntigravity ? parseAntigravityModelId(sessionModel.data?.model) : { baseModel: sessionModel.data?.model || '', effort: null }),
    [isAntigravity, sessionModel.data?.model],
  )
  const activeMobileModelGroup = useMemo(
    () => findModelGroup(groupedModelChoices, sessionModel.data?.provider, sessionModel.data?.model),
    [groupedModelChoices, sessionModel.data?.provider, sessionModel.data?.model],
  )
  const previewMobileModelGroup = modelSelection ?? activeMobileModelGroup
  const mobileEffortOptions = useMemo(() => {
    if (!isAntigravity) return REASONING_EFFORTS
    if (previewMobileModelGroup?.isGrouped && previewMobileModelGroup.efforts.length > 1) {
      return previewMobileModelGroup.efforts.map((item) => ({ value: item.effort, label: item.label }))
    }
    return []
  }, [isAntigravity, previewMobileModelGroup])
  const activeMobileEffort = normalizeEffortValue(draftModelEffort)
    ?? normalizeEffortValue(sessionModel.effort)
    ?? parsedCurrentModel.effort
  const mobileModelChipText = useMemo(() => {
    if (isAntigravity && sessionModel.data?.model && parsedCurrentModel.effort) {
      const effLabel = effortLabelOf(parsedCurrentModel.effort) || parsedCurrentModel.effort
      return `${parsedCurrentModel.baseModel} · ${effLabel}${sessionModel.data.deferred ? ' · 下轮生效' : ''}`
    }
    return displayShortModel(sessionModel.label)
  }, [isAntigravity, parsedCurrentModel.baseModel, parsedCurrentModel.effort, sessionModel.data?.deferred, sessionModel.data?.model, sessionModel.label])
  const openModels = async () => {
    if (!selected) return
    setSheet('models'); setModelLoading(true); setModelChoices([]); setModelSearch(''); setModelSelection(null); setDraftModelEffort(null)
    try { setModelChoices((await api.getSessionModels(selected.id, selected.agent_id)).items) }
    catch (error) { notify(messageError(error), 'red') }
    finally { setModelLoading(false) }
  }
  const chooseModel = async (provider: string, model: string, closeSheet = true) => {
    if (!selected || modelReadOnly || modelLoading) return
    setModelLoading(true)
    try {
      await sessionModel.change(provider, model)
      setDraftModelEffort(null)
      if (closeSheet) setSheet(null)
    }
    catch (error) { notify(messageError(error), 'red') }
    finally { setModelLoading(false) }
  }
  const selectMobileModelGroup = (group: ModelChoiceGroup) => {
    setModelSelection(group)
    if (isAntigravity && group.isGrouped) {
      const resolved = resolveGroupVariant(group, activeMobileEffort)
      setDraftModelEffort(parseAntigravityModelId(resolved.model).effort)
    } else {
      setDraftModelEffort(null)
    }
  }
  const selectMobileEffort = async (effortValue: string) => {
    if (!isAntigravity) {
      await sessionModel.changeEffort(effortValue).catch(error => notify(messageError(error), 'red'))
      return
    }
    if (modelSelection && modelSelection.key !== activeMobileModelGroup?.key) {
      setDraftModelEffort(effortValue)
      return
    }
    const targetGroup = activeMobileModelGroup
    const variant = targetGroup?.isGrouped
      ? targetGroup.efforts.find((item) => item.effort === effortValue)?.choice
      : undefined
    if (variant) {
      await chooseModel(variant.provider, variant.model, false)
    } else {
      await sessionModel.changeEffort(effortValue).catch(error => notify(messageError(error), 'red'))
    }
  }
  const refresh = async () => {
    void navigator.serviceWorker?.getRegistration?.().then(reg => reg?.update()).catch(() => {})
    await queryClient.invalidateQueries({ queryKey: ['astrorder'] })
    notify('进度已对齐最新状态')
  }
  const handoffPeer = useMemo(() => {
    const peer = findSessionHandoff(selected, sessions)
    return peer ? { ...peer, label: `${peer.direction === 'from' ? '转交自' : '已转交至'} ${agentKindLabel(agents[peer.session.agent_id]?.kind)}` } : null
  }, [agents, selected, sessions])
  const handleApproval = async (approval: Approval, action: 'approve' | 'cancel') => {
    if (!selected || !approval.target_id) return
    try {
      const result = await api.createCommand({
        id: newCommandId(),
        agent_id: selected.agent_id,
        session_id: selected.id,
        action,
        target_id: approval.target_id,
        text: '',
        attachment_ids: [],
      })
      useAstrorderStore.getState().mergeCommands([result])
      if (result.state === 'failed' || result.state === 'unknown') throw new Error(result.error || '原生授权尚未确认')
      triggerIOSHaptic('success')
    } catch (error) {
      triggerIOSHaptic('error')
      notify(error instanceof Error ? error.message : '授权请求失败', 'red')
    }
  }
  useEffect(() => {
    const resume = () => {
      if (document.visibilityState === 'visible') {
        void queryClient.invalidateQueries({ queryKey: ['astrorder'] })
        if (selected) {
          void api.getMessages(selected.id, selected.agent_id).then(res => {
            useAstrorderStore.getState().mergeMessages(selected.agent_id, selected.id, res.items)
          }).catch(() => {})
          void api.getCommands(selected.id, selected.agent_id).then(res => {
            useAstrorderStore.getState().mergeCommands(res.items)
          }).catch(() => {})
        }
      }
    }
    window.addEventListener('online', resume); document.addEventListener('visibilitychange', resume)
    return () => { window.removeEventListener('online', resume); document.removeEventListener('visibilitychange', resume) }
  }, [queryClient, selected])
  const send = async (quickText?: string) => {
    if (!selected || readOnly || sending.current) return
    hapticFeedback(12)
    let body = expandSystemMentions(quickText ?? (quote ? quote.split('\n').map(line => `> ${line}`).join('\n') + '\n\n' + text : text), `${selected.agent_id}::${selected.id}`)
    const chosenAttachments = quickText ? [] : draft.attachments.flatMap(item => item.attachment ? [item.attachment] : [])
    const chosenFiles = quickText ? [] : draft.attachments.filter(item => !item.attachment).map(item => item.file)
    if (!body.trim() && !chosenFiles.length && !chosenAttachments.length) return
    if (extensionRegistry.getActiveMessageInterceptors().length > 0) {
      const intercepted = await extensionRegistry.runMessageInterceptors({
        session: selected,
        text: body,
        attachments: chosenFiles,
        metadata: { surface: 'mobile', quickText: Boolean(quickText) },
      })
      if (intercepted.cancelled) {
        notify(intercepted.reason || '发送已被扩展插件拦截', 'yellow')
        return
      }
      body = intercepted.text
    }
    const commandId = newCommandId()
    setSubmittedCommandId(commandId)
    setSessionError(null)
    const direct = canDispatch && pending.length === 0
    sending.current = true
    setSubmitting(true)
    if (!quickText) {
      setDraft({ text: '', attachments: [], sessionRefs: [] })
      setQuote('')
      if (textarea.current) textarea.current.style.height = '38px'
    }
    const store = useAstrorderStore.getState()
    const command: Command = { id: commandId, agent_id: selected.agent_id, session_id: selected.id, action: 'send', state: 'received', text: body, attachments: chosenAttachments, created_at: new Date().toISOString(), error: null, target_id: null }
    const optimisticMessage: Message = { id: `optimistic-${commandId}`, agent_id: selected.agent_id, session_id: selected.id, role: 'user', kind: 'message', text: body, attachments: chosenAttachments, created_at: command.created_at, command_id: commandId, tool: null }
    if (direct) {
      store.addOutbox(command, 'submitting')
      store.mergeMessages(selected.agent_id, selected.id, [optimisticMessage])
    }
    let persisted = false
    try {
      if (!outboxReady) await outbox.load()
      const target = direct ? directOutbox : outbox
      if (direct) await directOutbox.load()
      await target.enqueue({ id: commandId, agent_id: selected.agent_id, session_id: selected.id, action: 'send', text: body, attachment_ids: chosenAttachments.map(item => item.id), target_id: null }, chosenFiles, chosenAttachments)
      persisted = true
      if (direct) {
        const result = await directOutbox.flush(selected.agent_id, selected.id, commandId)
        const entry = directOutbox.snapshot().find(row => row.payload.id === commandId && row.payload.agent_id === selected.agent_id && row.payload.session_id === selected.id)
        const attachments = result?.attachments || entry?.attachments || chosenAttachments
        store.updateOutboxAttachments(selected.agent_id, selected.id, commandId, attachments)
        // Preserve a canonical message if history arrived while the write was pending.
        const currentMessage = selectMessages(useAstrorderStore.getState(), selected.agent_id, selected.id).find(message => message.role === 'user' && message.command_id === commandId)
        if (currentMessage) store.mergeMessages(selected.agent_id, selected.id, [{ ...currentMessage, attachments }])
        if (entry?.state === 'failed' || entry?.state === 'unknown') {
          if (entry.unsent && !quickText) {
            const detail = await restoreUnsentDraft(selected.agent_id, selected.id, { ...draft, text: quote ? `${quote.split('\n').map(line => `> ${line}`).join('\n')}\n\n${draft.text}` : draft.text })
            await directOutbox.remove(selected.agent_id, selected.id, commandId)
            removeUnsentMessage(selected.agent_id, selected.id, commandId)
            setSessionError(`${entry.error || '消息未发送。'} ${detail}`)
            return
          }
          store.markOutboxError(selected.agent_id, selected.id, commandId, entry.error || '原生命令执行未确认', entry.state)
          setSessionError(entry.error || '原生命令执行未确认')
          notify(entry.error || '原生命令执行未确认', 'red')
          return
        }
        await queryClient.invalidateQueries({ queryKey: ['astrorder', 'commands', selected.agent_id, selected.id] })
        await queryClient.invalidateQueries({ queryKey: ['astrorder', 'messages', selected.agent_id, selected.id] })
      } else {
        notify('已保存到待发队列')
      }
      notifySessionSubmitted(selected)
    } catch (error) {
      if (direct && persisted) store.markOutboxError(selected.agent_id, selected.id, commandId, messageError(error), 'unknown')
      if (direct && !persisted) {
        store.removeOutbox(selected.agent_id, selected.id, commandId)
        useAstrorderStore.setState(current => ({
          messages: { ...current.messages, [key]: Object.fromEntries(Object.entries(current.messages[key] || {}).filter(([id]) => id !== optimisticMessage.id)) },
        }))
      }
      if (!persisted && !quickText) {
        // A rejected local write never dispatched; restore to the original scope.
        setDraft(current => ({
          ...current,
          text: draft.text && current.text ? `${draft.text}\n${current.text}` : draft.text || current.text,
          attachments: [...draft.attachments, ...current.attachments],
          sessionRefs: [...(draft.sessionRefs || []), ...(current.sessionRefs || [])],
        }))
        if (quote) setQuotes(current => ({ ...current, [key]: current[key] ? `${quote}\n${current[key]}` : quote }))
      }
      notify(messageError(error), 'red')
    } finally { sending.current = false; setSubmitting(false) }
  }
  const sendPress = useRef(false)
  const pressSend = (event?: { preventDefault(): void; button?: number }) => {
    if (typeof event?.button === 'number' && event.button !== 0) return
    if (submitting || !selected) return
    if (event) {
      event.preventDefault()
      sendPress.current = true
    } else if (sendPress.current) {
      sendPress.current = false
      return
    }
    if (busy && !text && !files.length) void stop()
    else void send()
  }
  const editQueued = async (entry: OutboxEntry) => {
    if (readOnly || !selected || entry.payload.agent_id !== selected.agent_id || entry.payload.session_id !== selected.id || !['queued', 'failed', 'cancelled'].includes(entry.state)) return
    try {
      await (directOutbox.snapshot().some(row => row === entry) ? directOutbox : outbox).remove(entry.payload.agent_id, entry.payload.session_id, entry.payload.id)
      setDraft(current => ({ ...current,
        text: entry.payload.text ? (current.text ? `${entry.payload.text}\n${current.text}` : entry.payload.text) : current.text,
        attachments: [
          ...entry.attachments.map(attachment => ({ key: newCommandId(), file: new File([], attachment.name, { type: attachment.media_type }), attachment })),
          ...entry.files.map(file => ({ key: newCommandId(), file })),
          ...current.attachments,
        ],
      }))
      textarea.current?.focus({ preventScroll: true })
    } catch (error) {
      notify(messageError(error), 'red')
    }
  }
  const agyGuidanceBlocked = isAntigravity && selected?.status === 'waiting_approval'
  const sendQueued = async (entry: OutboxEntry) => {
    if (!canSubmit || agyGuidanceBlocked || sending.current || !selected || entry.payload.agent_id !== selected.agent_id || entry.payload.session_id !== selected.id) return
    sending.current = true
    setSubmitting(true)
    try {
      const owner = directOutbox.snapshot().some(row => row === entry) ? directOutbox : outbox
      const commandId = entry.state === 'failed' ? await owner.retry(entry.payload.agent_id, entry.payload.session_id, entry.payload.id) : entry.payload.id
      if (!commandId) return
      await owner.flush(entry.payload.agent_id, entry.payload.session_id, commandId)
      const failed = owner.snapshot().find(row => row.payload.id === commandId && row.payload.agent_id === entry.payload.agent_id && row.payload.session_id === entry.payload.session_id && ['failed', 'unknown'].includes(row.state))
      if (failed?.error) notify(failed.error, 'red')
      await queryClient.invalidateQueries({ queryKey: ['astrorder', 'commands', entry.payload.agent_id, entry.payload.session_id] })
      await queryClient.invalidateQueries({ queryKey: ['astrorder', 'messages', entry.payload.agent_id, entry.payload.session_id] })
    } catch (error) {
      notify(messageError(error), 'red')
    } finally {
      sending.current = false
      setSubmitting(false)
    }
  }
  const finishQueueDrag = (y: number) => {
    const hold = queueHold.current
    queueHold.current = null
    setQueueLift(null)
    if (!hold?.armed) return
    const rawZone = queueSwipeZone(hold.startY, y)
    const zone = rawZone === 'send' && agyGuidanceBlocked ? null : rawZone
    if (zone === 'send' && ['queued', 'failed'].includes(hold.entry.state)) {
      void sendQueued(hold.entry)
    } else if (zone === 'edit') {
      void editQueued(hold.entry)
    }
  }
  const onQueuePointerDown = (entry: OutboxEntry, event: ReactPointerEvent<HTMLElement>) => {
    if (event.button !== 0 || !['queued', 'failed', 'cancelled'].includes(entry.state)) return
    const list = event.currentTarget.closest('.m-queue-list')
    if (event.pointerType === 'touch' && list && list.scrollHeight > list.clientHeight) return
    event.preventDefault()
    event.stopPropagation()
    const pointerId = event.pointerId
    const startY = event.clientY
    queueHold.current = { pointerId, entry, startY, armed: false }
    event.currentTarget.setPointerCapture?.(pointerId)
  }
  const onQueuePointerMove = (event: ReactPointerEvent<HTMLElement>) => {
    const hold = queueHold.current
    if (!hold || hold.pointerId !== event.pointerId) return
    const rawZone = queueSwipeZone(hold.startY, event.clientY)
    const zone = rawZone === 'send' && agyGuidanceBlocked ? null : rawZone
    if (!hold.armed) {
      if (Math.abs(event.clientY - hold.startY) < 8) return
      hold.armed = true
      hapticFeedback(12)
      setQueueLift({ id: hold.entry.payload.id, text: hold.entry.payload.text || '附件消息', x: event.clientX, y: event.clientY, zone })
      return
    }
    event.preventDefault()
    setQueueLift(prev => prev ? { ...prev, x: event.clientX, y: event.clientY, zone } : prev)
  }
  const onQueuePointerUp = (event: ReactPointerEvent<HTMLElement>) => {
    const hold = queueHold.current
    if (!hold || hold.pointerId !== event.pointerId) return
    event.currentTarget.releasePointerCapture?.(event.pointerId)
    finishQueueDrag(event.clientY)
  }
  const onQueuePointerCancel = (event: ReactPointerEvent<HTMLElement>) => {
    if (queueHold.current?.pointerId !== event.pointerId) return
    queueHold.current = null
    setQueueLift(null)
    event.currentTarget.releasePointerCapture?.(event.pointerId)
  }
  const executeStop = async (session: Session) => {
    const targetId = session.id
    try {
      const result = await api.createCommand({ id: newCommandId(), agent_id: session.agent_id, session_id: session.id, action: 'stop', text: '', attachment_ids: [], target_id: targetId })
      useAstrorderStore.getState().mergeCommands([result])
      if (result.state === 'failed' || result.state === 'unknown') throw new Error(result.error || '停止操作未确认')
    } catch (error) {
      notify(messageError(error), 'red')
    }
  }
  const stop = async () => {
    if (!selected || readOnly || !agents[selected.agent_id]?.capabilities.includes('stop')) return
    hapticFeedback(12)
    await executeStop(selected)
  }
  const resolveTaskTarget = (item: Task) => {
    if (item.kind === 'subagent') {
      const childId = typeof item.progress?.child_session_id === 'string' ? item.progress.child_session_id : item.target_id
      return sessions.find(session => session.agent_id === item.agent_id && session.id === childId && session.id !== item.session_id) ?? null
    }
    return sessions.find(session => session.agent_id === item.agent_id && session.id === item.session_id) ?? null
  }
  const handleStopTask = async (item: Task) => {
    const current = selectTasks(useAstrorderStore.getState(), item.agent_id, item.session_id).find(candidate => candidate.id === item.id)
    if (!current || !['pending', 'running', 'waiting_approval'].includes(current.status) || !current.target_id) return
    const target = resolveTaskTarget(current)
    if (!target || target.control_state === 'readonly' || (target.agent_id === selected?.agent_id && target.id === selected?.id && readOnly) || !agents[target.agent_id]?.capabilities.includes('stop')) return
    await executeStop(target)
  }
  const openTask = (item: Task) => {
    setTaskSelection({ id: item.id, agent_id: item.agent_id, session_id: item.session_id })
    setSheet('task')
  }
  const openRenameProject = (project: ProjectGroup) => {
    setRenameProjectTarget(project)
    setRenameProjectName(project.label || '')
  }

  const handleRenameProject = async () => {
    if (!renameProjectTarget || !renameProjectName.trim() || renameProjectLoading) return
    const trimmed = renameProjectName.trim()
    setRenameProjectLoading(true)
    try {
      const target = renameProjectTarget
      let projectId: string | undefined
      let sourceId: string | undefined
      if (target.key.startsWith('project:')) {
        const parts = target.key.replace('project:', '').split('\u0000', 2)
        sourceId = parts[0]
        projectId = parts[1]
      }
      const sampleSession = target.sessions[0]
      const ownerAgent = target.agentId ? agents[target.agentId] : undefined
      const connectionId = sampleSession?.connection_id || ownerAgent?.connection_id || undefined
      const res = await api.renameProject({
        project_key: target.key,
        project_id: projectId,
        source_id: sourceId || sampleSession?.source_id || ownerAgent?.source_id || undefined,
        connection_id: connectionId,
        agent_id: target.agentId || sampleSession?.agent_id || undefined,
        workspace: target.workspace || undefined,
        name: trimmed,
      })

      const updatedProjects = res.projects && res.projects.length > 0 ? res.projects : (res.project ? [res.project] : [])
      useAstrorderStore.setState((state) => {
        const nextProjects = { ...state.projects }
        for (const p of updatedProjects) {
          if (p?.id) nextProjects[p.id] = p
        }
        const nextSessions = { ...state.sessions }
        for (const s of target.sessions) {
          const sKey = scopeKey(s.agent_id, s.id)
          if (nextSessions[sKey]) {
            nextSessions[sKey] = { ...nextSessions[sKey], project_name: trimmed }
          }
        }
        return { projects: nextProjects, sessions: nextSessions }
      })

      const newKey = res.project?.id
      if (newKey && newKey !== target.key) {
        const hasOldPin = pinnedProjects.includes(target.key)
        const hasOldOrder = order.includes(target.key)
        const oldAppearance = appearance[target.key]
        if (hasOldPin || hasOldOrder || oldAppearance) {
          void updatePreferences((value) => ({
            ...(hasOldPin ? { pinned_projects: value.pinned_projects.map((k) => (k === target.key ? newKey : k)) } : {}),
            ...(hasOldOrder ? { project_order: value.project_order.map((k) => (k === target.key ? newKey : k)) } : {}),
            ...(oldAppearance ? { appearance: { [target.key]: null, [newKey]: oldAppearance } } : {}),
          }))
        }
      }

      setRenameProjectTarget(null)
      notify(`项目已重命名为“${trimmed}”`, 'teal')
    } catch (e) {
      notify(e instanceof Error ? e.message : '重命名项目失败', 'red')
    } finally {
      setRenameProjectLoading(false)
    }
  }

  const requestDeleteProject = (project: ProjectGroup, event?: { clientX: number; clientY: number }) => {
    setConfirmation({ kind: 'delete-project', project, coords: confirmationCoordinatesFromEvent(event) })
  }
  const deleteProject = async (project: ProjectGroup) => {
    try {
      let projectId: string | undefined
      let sourceId: string | undefined
      if (project.key.startsWith('project:')) {
        const parts = project.key.replace('project:', '').split('\u0000', 2)
        sourceId = parts[0]
        projectId = parts[1]
      }

      const sessionKeys = project.sessions.map((s) => ({ agent_id: s.agent_id, id: s.id }))
      const res = await api.deleteProject({
        project_key: project.key,
        project_id: projectId,
        source_id: sourceId,
        workspace: project.workspace,
        session_keys: sessionKeys,
        delete_sessions: true,
      })

      useAstrorderStore.setState((state) => {
        const nextSessions = { ...state.sessions }
        const nextProjects = { ...state.projects }

        const deletedSet = new Set(
          (res.deleted_sessions || sessionKeys).map((s) => scopeKey(s.agent_id, s.id)),
        )
        for (const sKey of deletedSet) {
          delete nextSessions[sKey]
        }

        for (const [pKey, p] of Object.entries(nextProjects)) {
          if (
            pKey === project.key ||
            p.id === project.key ||
            (projectId && p.project_id === projectId) ||
            (project.workspace && p.workspace === project.workspace)
          ) {
            delete nextProjects[pKey]
          }
        }

        return { sessions: nextSessions, projects: nextProjects }
      })

      await removeProjectPreferences(project.key)

      if (selected && project.sessions.some((s) => s.id === selected.id && s.agent_id === selected.agent_id)) {
        const remainingSessions = sessions.filter(
          (s) => !project.sessions.some((ps) => ps.id === s.id && ps.agent_id === s.agent_id),
        )
        if (remainingSessions.length > 0) {
          select(remainingSessions[0])
        } else {
          setSheet('sessions')
        }
      }
      notify(`项目“${project.label}”已删除`)
    } catch (err) {
      console.error('删除项目失败', err)
      notify('删除项目失败，请重试', 'red')
    }
  }
  const requestStopAll = (event?: { clientX: number; clientY: number }) => {
    if (!selected || readOnly) return
    setConfirmation({ kind: 'stop-all', session: selected, coords: confirmationCoordinatesFromEvent(event) })
  }
  const switchSession = (gesture: SessionSwipeGesture) => {
    const next = adjacentOpenSession(navigableSessions, selected, gesture.direction)
    if (!next) return
    select(next, gesture.cut)
  }
  const drawerWidth = () => drawerSheet.current?.getBoundingClientRect().width || Math.min(window.innerWidth * 0.88, 380)
  const clearDrawerSettleTimer = () => { if (drawerSettleTimer.current !== null) { window.clearTimeout(drawerSettleTimer.current); drawerSettleTimer.current = null } }
  useEffect(() => () => clearDrawerSettleTimer(), [])
  useEffect(() => {
    clearDrawerSettleTimer()
    drawerTouch.current = null
    setDrawerOffset(null)
    setDrawerSettling(false)
  }, [sheet])
  const handleDrawerTouchStart = (event: TouchEvent<Element>) => {
    if (sheet === 'sessions' && (event.target as Element | null)?.closest('.m-session-sheet') && event.touches[0]) {
      drawerTouch.current = { x: event.touches[0].clientX, y: event.touches[0].clientY, currentX: event.touches[0].clientX, currentY: event.touches[0].clientY }
    }
  }
  const handleDrawerTouchMove = (event: TouchEvent<Element>) => {
    if (sheet === 'sessions' && event.touches[0] && drawerTouch.current) {
      drawerTouch.current = { ...drawerTouch.current, currentX: event.touches[0].clientX, currentY: event.touches[0].clientY }
      const dx = event.touches[0].clientX - drawerTouch.current.x
      const dy = event.touches[0].clientY - drawerTouch.current.y
      if (dx >= -80 || Math.abs(dx) < Math.abs(dy) * 1.6) {
        if (drawerOffset !== null && drawerOffset !== 0) { setDrawerSettling(true); setDrawerOffset(0) }
        return
      }
      clearDrawerSettleTimer()
      setDrawerSettling(false)
      setDrawerOffset(Math.max(-drawerWidth(), Math.min(0, dx)))
    }
  }
  const handleDrawerTouchEnd = () => {
    if (sheet !== 'sessions' || !drawerTouch.current) return
    const start = drawerTouch.current
    drawerTouch.current = null
    const endX = start.currentX
    const endY = start.currentY
    const shouldClose = closesSessionDrawerFromSwipe(start.x, start.y, endX, endY)
    // Leave taps and list scrolling untouched so the browser can dispatch click.
    if (!shouldClose && (drawerOffset === null || drawerOffset === 0)) return
    const targetOffset = shouldClose ? -drawerWidth() : 0
    setDrawerSettling(true)
    setDrawerOffset(targetOffset)
    clearDrawerSettleTimer()
    drawerSettleTimer.current = window.setTimeout(() => {
      drawerSettleTimer.current = null
      if (shouldClose) setSheet(null)
      setDrawerOffset(0)
      setDrawerSettling(false)
    }, 220)
  }
  const handleDrawerTouchCancel = () => {
    if (sheet !== 'sessions' || !drawerTouch.current) return
    drawerTouch.current = null
    if (drawerOffset === null || drawerOffset === 0) return
    setDrawerSettling(true)
    setDrawerOffset(0)
    clearDrawerSettleTimer()
    drawerSettleTimer.current = window.setTimeout(() => { drawerSettleTimer.current = null; setDrawerOffset(0); setDrawerSettling(false) }, 220)
  }
  const handleWorkspaceTouchStart = (event: TouchEvent<HTMLDivElement>) => {
    const point = event.touches[0]
    if (!point || sheet || workbenchOpened || imageGallery || videoPreview || effectiveLearningRoute || effectiveNoosphereRoute) { edgeTouch.current = null; return }
    if (!startsAtSessionDrawerEdge(point.clientX)) { edgeTouch.current = null; return }
    edgeTouch.current = { x: point.clientX, y: point.clientY }
  }
  const handleWorkspaceTouchMove = (event: TouchEvent<HTMLDivElement>) => {
    if (!edgeTouch.current || !event.touches[0] || imageGallery || videoPreview) return
    if (Math.abs(event.touches[0].clientX - edgeTouch.current.x) < 8) return
    if (event.cancelable) event.preventDefault()
  }
  const handleWorkspaceTouchEnd = (event: TouchEvent<HTMLDivElement>) => {
    const start = edgeTouch.current
    edgeTouch.current = null
    if (!start || sheet || imageGallery || videoPreview) return
    const point = event.changedTouches[0]
    if (!point || !opensSessionDrawerFromEdge(start.x, start.y, point.clientX, point.clientY)) return
    hapticFeedback(15)
    openDrawer()
  }
  const copy = async (value: string) => { try { await navigator.clipboard.writeText(value); notify('已复制') } catch { notify('浏览器未允许复制，请使用选择文字') } }
  const requestDeleteSession = (session: Session, event?: { clientX: number; clientY: number }) => {
    setConfirmation({ kind: 'delete-session', session, coords: confirmationCoordinatesFromEvent(event) })
  }
  const requestDeleteGroup = (group: BotGroup, event?: { clientX: number; clientY: number }) => {
    setConfirmation({ kind: 'delete-group', group, coords: confirmationCoordinatesFromEvent(event) })
  }
  const deleteGroup = async (group: BotGroup) => {
    try {
      await api.deleteBotGroup(group.id)
      useAstrorderStore.setState((state) => {
        const nextGroups = { ...state.botGroups }
        delete nextGroups[group.id]
        return { botGroups: nextGroups }
      })
      queryClient.setQueryData<{ items: BotGroup[]; count: number }>(['astrorder', 'bot-groups'], (prev) => {
        const next = (prev?.items || []).filter((item) => item.id !== group.id)
        return { items: next, count: next.length }
      })
      if (effectiveGroupRoute && routeGroupId === group.id) {
        const remaining = botGroupList.filter((item) => item.id !== group.id)
        if (remaining.length > 0) navigate(mobileUrl(`/mobile/groups/${encodeURIComponent(remaining[0].id)}`), { replace: true })
        else navigate(mobileUrl('/mobile/groups'), { replace: true })
      }
      notify(`已解散群聊“${group.name}”`)
    } catch (err) {
      notify(err instanceof Error ? err.message : '解散群聊失败', 'red')
    }
  }
  const deleteSession = async (session: Session) => {
    try {
      await api.deleteSession(session.id, session.agent_id)
      useAstrorderStore.setState((state) => {
        const nextSessions = { ...state.sessions }
        delete nextSessions[scopeKey(session.agent_id, session.id)]
        return { sessions: nextSessions }
      })
      notify('会话已删除')
    } catch (err) {
      notify(err instanceof Error ? err.message : '删除会话失败', 'red')
    }
  }
  const confirmMobileAction = async () => {
    if (!confirmation || confirmationLoading) return
    setConfirmationLoading(true)
    try {
      if (confirmation.kind === 'delete-session') await deleteSession(confirmation.session)
      else if (confirmation.kind === 'delete-project') await deleteProject(confirmation.project)
      else if (confirmation.kind === 'delete-group') await deleteGroup(confirmation.group)
      else await executeStop(confirmation.session)
    } finally {
      setConfirmationLoading(false)
      setConfirmation(null)
    }
  }

  const selectedProject = useMemo(
    () => selected ? allGroups.find(g => g.sessions.some(s => s.id === selected.id && s.agent_id === selected.agent_id)) || null : null,
    [allGroups, selected],
  )
  const headerProjectName = useMemo(
    () => displayMobileProjectName(selected, selectedProject),
    [selected, selectedProject],
  )

  const resolveCurrentProject = () => {
    return selectedProject
      || allGroups.find(g => g.workspace?.toLowerCase().includes('astrorder'))
      || allGroups[0]
      || null
  }

  const handleToggleAppProfile = () => {
    const nextProfile = isOfficeProfile ? 'developer' : 'office'
    setAppProfile(nextProfile)
    setSheet(null)
    notify(nextProfile === 'office' ? '已切换至办公模式' : '已切换至研发模式', 'teal')
  }

  const keyRef = useRef(key)
  keyRef.current = key
  const transcriptHandlersRef = useRef({
    handleApproval,
    loadOlder: () => resources.messages.fetchNextPage(),
    refresh,
    openFile,
    openSqlSnippet,
    switchSession,
  })
  transcriptHandlersRef.current = {
    handleApproval,
    loadOlder: () => resources.messages.fetchNextPage(),
    refresh,
    openFile,
    openSqlSnippet,
    switchSession,
  }
  const stableOnApproval = useCallback(
    (approval: Approval, action: 'approve' | 'cancel') => {
      void transcriptHandlersRef.current.handleApproval(approval, action)
    },
    [],
  )
  const stableLoadOlder = useCallback(() => transcriptHandlersRef.current.loadOlder(), [])
  const stableOnRefresh = useCallback(() => transcriptHandlersRef.current.refresh(), [])
  const stableOnFile = useCallback((path: string) => transcriptHandlersRef.current.openFile(path), [])
  const stableOnSqlOpen = useCallback((sql: string) => transcriptHandlersRef.current.openSqlSnippet(sql), [])
  const stableOnSwipe = useCallback((gesture: SessionSwipeGesture) => transcriptHandlersRef.current.switchSession(gesture), [])
  const stableOnMessageAction = useCallback((anchor: MessageActionAnchor) => {
    setMessageAction({ ...anchor, sessionKey: keyRef.current })
  }, [])
  const stableOnQuoteMessage = useCallback((value: string) => {
    const scope = keyRef.current
    if (!scope || !value.trim()) return
    setQuotes((prev) => ({ ...prev, [scope]: value }))
    requestAnimationFrame(() => textarea.current?.focus({ preventScroll: true }))
  }, [])
  const stableOnOpenCheckpoint = useCallback((cp: SessionCheckpoint) => {
    setFocusedCheckpointId(cp.id)
    setSheet('checkpoints')
  }, [])
  const transcriptCheckpoints = useMemo(
    () => (!isOfficeMode ? sessionCheckpoints.items : EMPTY_CHECKPOINTS),
    [isOfficeMode, sessionCheckpoints.items],
  )
  const routeHighlightMessageId = useMemo(
    () => new URLSearchParams(location.search).get('message_id'),
    [location.search],
  )
  const activeHighlightMessageId = outlineJump?.id ?? routeHighlightMessageId
  const activeHighlightSeq = outlineJump?.seq ?? 0

  const openModuleRoute = (path: string) => {
    triggerIOSHaptic('selection')
    setSheet(null)
    navigate(mobileUrl(path), { replace: true })
  }

  const pageHeaderMeta = effectiveGroupRoute
    ? { title: selectedGroup ? selectedGroup.name : '群聊', ariaLabel: selectedGroup ? `当前群聊 ${selectedGroup.name}，打开群聊列表` : '群聊列表', drawerTab: 'groups' as const }
    : isOfficeHomeView
      ? { title: '办公首页', ariaLabel: '办公首页，打开会话列表', drawerTab: 'sessions' as const }
      : isNoosphereUnifiedView
        ? { title: '识海', ariaLabel: '识海对话，打开会话列表', drawerTab: 'sessions' as const }
      : effectiveNoosphereVoiceRoute
        ? { title: '识海语音', ariaLabel: '识海语音，打开会话列表', drawerTab: 'sessions' as const }
        : effectiveNoospherePageRoute
          ? { title: '识海', ariaLabel: '识海，打开会话列表', drawerTab: 'sessions' as const }
        : effectiveInboxRoute
          ? { title: '待办', ariaLabel: '待办中心，打开会话列表', drawerTab: 'sessions' as const }
        : effectiveMeetingsRoute
          ? { title: '会议', ariaLabel: '会议记录，打开会话列表', drawerTab: 'sessions' as const }
          : effectiveDigestRoute
            ? { title: '复盘', ariaLabel: '工作复盘，打开会话列表', drawerTab: 'sessions' as const }
            : effectiveBotsRoute
              ? { title: 'Bot 工作室', ariaLabel: 'Bot 工作室，打开会话列表', drawerTab: 'sessions' as const }
              : effectiveAnalyticsRoute
                ? { title: '用量统计', ariaLabel: '用量统计，打开会话列表', drawerTab: 'sessions' as const }
                : effectiveBackupsRoute
                  ? { title: '备份同步', ariaLabel: '备份同步，打开会话列表', drawerTab: 'sessions' as const }
                  : effectivePluginsRoute
                    ? { title: '功能与插件', ariaLabel: '功能与插件，打开会话列表', drawerTab: 'sessions' as const }
                    : effectiveSettingsRoute
                      ? { title: '设置', ariaLabel: '设置，打开会话列表', drawerTab: 'sessions' as const }
                      : effectiveIntegrationRoute
                        ? { title: activeIntegrationTitle, ariaLabel: `${activeIntegrationTitle}，打开会话列表`, drawerTab: 'sessions' as const }
                        : effectiveExtPage
                          ? {
                              title: effectiveExtPage.mobileHeaderTitle || effectiveExtPage.mobileLabel || effectiveExtPage.title,
                              ariaLabel: effectiveExtPage.mobileHeaderAriaLabel || `${effectiveExtPage.mobileLabel || effectiveExtPage.title}，打开会话列表`,
                              drawerTab: 'sessions' as const,
                            }
                          : isExtPagePending
                            ? {
                                title: routeExtPluginItem?.name || '正在加载扩展…',
                                ariaLabel: `${routeExtPluginItem?.name || '扩展页面'}，打开会话列表`,
                                drawerTab: 'sessions' as const,
                              }
                            : isWorkspacePagePending && standardWorkspaceRouteMeta
                              ? {
                                  title: standardWorkspaceRouteMeta.label,
                                  ariaLabel: `${standardWorkspaceRouteMeta.label}，打开会话列表`,
                                  drawerTab: standardWorkspaceRouteMeta.mode === 'groups' ? ('groups' as const) : ('sessions' as const),
                                }
                              : null

  const mobileModeAttr = effectiveGroupRoute
    ? 'groups'
    : isOfficeHomeView
      ? 'home'
      : effectiveInboxRoute
        ? 'inbox'
        : effectiveMeetingsRoute
          ? 'meetings'
          : effectiveDigestRoute
            ? 'digest'
            : effectiveBotsRoute
              ? 'bots'
              : effectiveAnalyticsRoute
                ? 'analytics'
                : effectiveBackupsRoute
                  ? 'backups'
                  : effectivePluginsRoute
                    ? 'plugins'
                    : effectiveSettingsRoute
                      ? 'settings'
                      : effectiveIntegrationRoute
                        ? 'integration'
                        : effectiveExtPageRoute || isExtPagePending
                          ? 'ext-page'
                          : isWorkspacePagePending && standardWorkspaceRouteMeta
                            ? standardWorkspaceRouteMeta.mode
                            : 'sessions'

  const appNavItems: Array<{
    id: string
    label: string
    icon: ReactNode
    active: boolean
    badge?: number
    urgent?: boolean
    onSelect: () => void
  }> = [
    ...(isOfficeProfile
      ? [{ id: 'home', label: '办公首页', icon: <HomeWorkspaceIcon size={22} />, active: isOfficeHomeView, onSelect: () => openModuleRoute('/mobile/home') }]
      : []),
    { id: 'chat', label: '对话', icon: <ChatCircleDotsIcon size={22} />, active: !isNonChatRoute && !isOfficeHomeView && !isNoosphereUnifiedView, onSelect: returnToChat },
    ...(noosphereBound
      ? [{ id: 'noosphere-chat', label: '识海对话', icon: <NoosphereIcon size={22} />, active: isNoosphereUnifiedView, onSelect: () => openModuleRoute('/mobile/noosphere/chat') }]
      : []),
    ...(noospherePluginEnabled && Boolean(noospherePage)
      ? [{ id: 'noosphere', label: '识海', icon: <NoosphereIcon size={22} />, active: effectiveNoospherePageRoute, onSelect: () => openModuleRoute('/mobile/noosphere') }]
      : []),
    ...(noosphereAvatarPluginEnabled
      ? [{ id: 'noosphere-voice', label: '识海语音', icon: <MicrophoneIcon size={22} />, active: effectiveNoosphereVoiceRoute, onSelect: () => openModuleRoute('/mobile/noosphere/voice') }]
      : []),
    { id: 'inbox', label: '待办', icon: <TrayIcon size={22} />, active: effectiveInboxRoute, badge: inboxTotalCount, urgent: inboxUrgentCount > 0, onSelect: () => openModuleRoute('/mobile/inbox') },
    ...(meetingsPluginEnabled
      ? [{ id: 'meetings', label: '会议', icon: <MicrophoneIcon size={22} />, active: effectiveMeetingsRoute, onSelect: () => openModuleRoute('/mobile/meetings') }]
      : []),
    ...(digestPluginEnabled
      ? [{ id: 'digest', label: '复盘', icon: <NotebookIcon size={22} />, active: effectiveDigestRoute, onSelect: () => openModuleRoute('/mobile/digest') }]
      : []),
    ...(showGroupsEntry
      ? [{ id: 'groups', label: '群聊', icon: <UsersThreeIcon size={22} />, active: effectiveGroupRoute, onSelect: () => openModuleRoute('/mobile/groups') }]
      : []),
    ...(showBotsEntry
      ? [{ id: 'bots', label: 'Bot 工作室', icon: <RobotIcon size={22} />, active: effectiveBotsRoute, onSelect: () => openModuleRoute('/mobile/bots') }]
      : []),
    ...(showLearningEntry
      ? [{ id: 'learning', label: '成长雷达', icon: <CompassIcon size={22} />, active: effectiveLearningRoute, onSelect: () => { setSheet(null); navigate(mobileUrl('/mobile/learning')) } }]
      : []),
    ...(showAnalyticsEntry
      ? [{ id: 'analytics', label: '用量统计', icon: <ChartLineUpIcon size={22} />, active: effectiveAnalyticsRoute, onSelect: () => openModuleRoute('/mobile/analytics') }]
      : []),
    ...(showBackupsEntry
      ? [{ id: 'backups', label: '备份同步', icon: <HardDrivesIcon size={22} />, active: effectiveBackupsRoute, onSelect: () => openModuleRoute('/mobile/backups') }]
      : []),
    ...dynamicMobilePages.map((page) => {
      const PageIcon =
        page.pluginId === 'colab-compute'
          ? CpuIcon
          : page.pluginId === 'im-bridge'
            ? ChannelBridgeIcon
            : page.pluginId === 'web-sentinel'
              ? WebSentinelIcon
              : (page.mobileIcon || page.icon)
      return {
        id: `ext-page:${page.pluginId}:${page.id}`,
        label: page.mobileLabel || page.title,
        icon: PageIcon ? <PageIcon size={22} /> : <PuzzlePieceIcon size={22} />,
        active:
          effectiveExtPageRoute &&
          effectiveExtPage?.pluginId === page.pluginId &&
          effectiveExtPage?.id === page.id,
        onSelect: () => openModuleRoute(resolveExtensionPageMobilePath(page)),
      }
    }),
    { id: 'plugins', label: '功能与插件', icon: <PuzzlePieceIcon size={22} />, active: effectivePluginsRoute, onSelect: () => openModuleRoute('/mobile/plugins') },
    { id: 'settings', label: '设置', icon: <GearSixIcon size={22} />, active: effectiveSettingsRoute, onSelect: () => openModuleRoute('/mobile/settings') },
  ]

  return <AgyQuotaRefreshProvider sessionEnvironment={accountTarget?.environment ?? ''} sessionPlatform={accountTarget?.platform ?? 'antigravity'}><div ref={workspaceRef} className={`mobile-workspace${effectiveGroupRoute ? ' m-groups-workspace' : ''}`} data-mobile-shell="independent" data-mobile-mode={mobileModeAttr} data-office-mode={isOfficeMode ? 'true' : undefined} data-sheet={sheet || undefined} data-queue-drop={queueLift?.zone || undefined} onContextMenuCapture={(event) => suppressNativeHold(event.nativeEvent)} onTouchStartCapture={handleWorkspaceTouchStart} onTouchMoveCapture={handleWorkspaceTouchMove} onTouchEndCapture={handleWorkspaceTouchEnd} onTouchCancelCapture={() => { edgeTouch.current = null }}>
    {addProjectOpened && <AddProjectModal opened={addProjectOpened} onClose={() => setAddProjectOpened(false)} agents={agents} />}
    {createOpened && <Suspense fallback={null}><MobileNewSessionDialog agents={agents} project={createProject} initialAgentId={agentFilter !== 'all' ? agentFilter : undefined} onClose={() => setCreateOpened(false)} onCreated={session => { setSearch(''); select(session) }} /></Suspense>}
    {showGroupsEntry && createGroupOpened && (
      <Suspense fallback={null}>
        <CreateBotGroupDialog agents={agents} opened={createGroupOpened} onClose={() => setCreateGroupOpened(false)} onCreated={created => { upsertGroupInCache(created); setCreateGroupOpened(false); setGroupSearch(''); selectGroup(created) }} />
      </Suspense>
    )}
    {!effectiveLearningRoute && !effectiveNoosphereVoiceRoute && <header className="m-header"><div className="m-brand"><button className="m-session-nav" aria-label={effectiveGroupRoute ? '打开群聊列表' : '打开会话列表'} onClick={() => openDrawer()}>{effectiveGroupRoute ? <UsersThreeIcon size={22} /> : <ChatCircleDotsIcon size={22} />}</button>{pageHeaderMeta ? <button type="button" className="m-brand-home-btn is-project" onClick={() => openDrawer(pageHeaderMeta.drawerTab)} aria-label={pageHeaderMeta.ariaLabel} title={pageHeaderMeta.title}><strong>{pageHeaderMeta.title}</strong></button> : <button type="button" className={`m-brand-home-btn${headerProjectName ? ' is-project' : ''}`} onClick={() => openDrawer('sessions')} aria-label={headerProjectName ? `当前项目 ${headerProjectName}，打开会话列表` : '星序导航'} title={headerProjectName || undefined}>{headerProjectName ? <strong>{headerProjectName}</strong> : <><BrandMark className="m-brand-mark" size={24} alt="" /><strong>星序</strong></>}</button>}<span className={`m-dot ${connection === 'connected' ? 'online' : ''}`} aria-label={connection === 'connected' ? '已连接' : '连接中'} /></div><div className="m-header-actions">
      {isModuleRoute && (
        <button type="button" className="m-return-chat-btn" aria-label="返回对话" onClick={returnToChat}>
          <ChatCircleDotsIcon size={18} aria-hidden="true" />
          <span>对话</span>
        </button>
      )}
      {noospherePluginEnabled && !isNoosphereUnifiedView && !effectiveNoospherePageRoute && <SelfInbox placement="mobile" />}
      {!isModuleRoute && !isNoosphereUnifiedView && noosphereAvatarPluginEnabled && (
        <button type="button" className="m-apps-trigger" aria-label="识海语音" title="打开识海语音" onClick={() => openModuleRoute('/mobile/noosphere/voice')}>
          <NoosphereIcon size={21} />
        </button>
      )}
      <button type="button" className="m-apps-trigger" aria-label="工作台导航" onClick={() => setSheet('apps')}>
        <SquaresFourIcon size={21} />
      </button>
      {!isModuleRoute && (
        <button className="m-inbox-trigger" aria-label={inboxTotalCount > 0 ? `待办收件箱，${inboxTotalCount} 项待处理` : '待办收件箱'} onClick={() => { if (isOfficeMode) { openModuleRoute('/mobile/inbox') } else { setSheet('inbox') } }}>
          <TrayIcon size={21} />
          {inboxTotalCount > 0 && <span className={`m-inbox-badge${inboxUrgentCount > 0 ? ' is-urgent' : ''}`} aria-hidden="true">{inboxTotalCount > 99 ? '99+' : inboxTotalCount}</span>}
        </button>
      )}
      {!isModuleRoute && showGroupsEntry && (effectiveGroupRoute
        ? <button aria-label="对话" onClick={() => openDrawer('sessions')}><ChatCircleDotsIcon size={21} /></button>
        : <button aria-label="群聊" onClick={() => openDrawer('groups')}><UsersThreeIcon size={21} /></button>)}
      {!isNoosphereUnifiedView && (effectiveGroupRoute
        ? <button aria-label="新建群聊" onClick={() => setCreateGroupOpened(true)}><IconPlus size={21} /></button>
        : <button aria-label="新建会话" onClick={() => { setCreateProject(resolveCurrentProject()); setCreateOpened(true) }}><IconPlus size={21} /></button>)}
      <Menu position="bottom-end" width={220} withinPortal hideDetached={false}>
        <Menu.Target><button aria-label="应用设置"><IconDotsVertical size={21} /></button></Menu.Target>
        <Menu.Dropdown>
          <Menu.Label>星序</Menu.Label>
          <Menu.Item leftSection={<SquaresFourIcon size={18} />} onClick={() => setSheet('apps')}>工作台导航</Menu.Item>
          <Menu.Item leftSection={isOfficeProfile ? <TerminalWindowIcon size={18} /> : <BriefcaseOfficeIcon size={18} />} onClick={handleToggleAppProfile}>{isOfficeProfile ? '切换至研发模式' : '切换至办公模式'}</Menu.Item>
          <Menu.Item leftSection={<SparkleIcon size={18} />} onClick={() => openOnboardingWizard()}>AI 快速配置向导</Menu.Item>
          <Menu.Item leftSection={<GearSixIcon size={18} />} onClick={() => openModuleRoute('/mobile/settings')}>应用设置</Menu.Item>
          {isIOSNativeShell() && (
            <Menu.Item leftSection={<GearSixIcon size={18} />} onClick={openIOSNativeSettings}>iOS 原生设置</Menu.Item>
          )}
          <Menu.Item leftSection={<PuzzlePieceIcon size={18} />} onClick={() => openModuleRoute('/mobile/plugins')}>功能与插件</Menu.Item>
          <Menu.Divider />
          <Menu.Item leftSection={<DesktopIcon size={18} />} onClick={() => { if (isIOSNativeShell()) { scanQRViaIOS() } else { navigate('/auth/qr/scan') } }}>扫码登录电脑</Menu.Item>
          {!isOfficeProfile && <Menu.Item leftSection={<CpuIcon size={18} />} onClick={() => setSheet('kernels')}>内核管理</Menu.Item>}
          {!isOfficeProfile && agentAccountsPluginEnabled && <Menu.Item leftSection={<IdentificationCardIcon size={18} />} onClick={() => setSheet('accounts')}>账号切换</Menu.Item>}
          {!isOfficeProfile && <Menu.Item leftSection={<PlugConnectedIcon size={18} />} onClick={() => setSheet('connections')}>连接管理</Menu.Item>}
          {!isOfficeProfile && analyticsGatewayPluginEnabled && <Menu.Item leftSection={<SlidersHorizontalIcon size={18} />} onClick={() => setSheet('gateway')}>模型网关</Menu.Item>}
          <Menu.Item leftSection={colorScheme === 'auto' ? <DesktopIcon size={18} /> : colorScheme === 'light' ? <SunIcon size={18} /> : <MoonIcon size={18} />} onClick={() => setColorScheme(colorScheme === 'auto' ? 'light' : colorScheme === 'light' ? 'dark' : 'auto')}>切换主题</Menu.Item>
          <Menu.Item leftSection={<MoonIcon size={18} />} onClick={() => { const next = !oledDark; applyOledDarkMode(next); if (next && computedColorScheme !== 'dark') setColorScheme('dark'); triggerIOSHaptic('selection'); notify(next ? '已开启 OLED 纯黑深色' : '已关闭 OLED 纯黑深色') }}>{oledDark ? '关闭 OLED 纯黑' : '开启 OLED 纯黑'}</Menu.Item>
          <Menu.Item leftSection={<RefreshSyncIcon size={18} />} onClick={() => void refresh()}>刷新</Menu.Item>
          <Menu.Divider />
          <Menu.Label>通知</Menu.Label>
          <NotificationPermissionMenuItems />
        </Menu.Dropdown>
      </Menu>
    </div></header>}
    {!effectiveLearningRoute && !effectiveNoosphereVoiceRoute && (
      <DeviceHandoffBanner
        surface="mobile"
        currentAgentId={selected?.agent_id}
        currentSessionId={selected?.id}
        onJump={(viewer) => openSessionById(viewer.agent_id, viewer.session_id)}
      />
    )}
    {isOfficeProfile && !effectiveLearningRoute && !effectiveNoosphereVoiceRoute && (
      <nav className="m-office-nav" aria-label="办公导航">
        <button
          type="button"
          className={`m-office-nav-btn${activeOfficePage === 'home' ? ' is-active' : ''}`}
          aria-current={activeOfficePage === 'home' ? 'page' : undefined}
          onClick={() => openModuleRoute('/mobile/home')}
        >
          <HomeWorkspaceIcon size={19} aria-hidden="true" />
          <span>首页</span>
        </button>
        <button
          type="button"
          className={`m-office-nav-btn${activeOfficePage === 'chat' ? ' is-active' : ''}`}
          aria-current={activeOfficePage === 'chat' ? 'page' : undefined}
          onClick={openChatFromOfficeNav}
        >
          <ChatCircleDotsIcon size={19} aria-hidden="true" />
          <span>对话</span>
        </button>
        {noospherePluginEnabled && (noosphereAvatarPluginEnabled || Boolean(noospherePage)) && (
          <button
            type="button"
            className={`m-office-nav-btn${activeOfficePage === 'noosphere' ? ' is-active' : ''}`}
            aria-current={activeOfficePage === 'noosphere' ? 'page' : undefined}
            onClick={() => openModuleRoute('/mobile/noosphere')}
          >
            <NoosphereIcon size={19} aria-hidden="true" />
            <span>识海</span>
          </button>
        )}
        <button
          type="button"
          className={`m-office-nav-btn${activeOfficePage === 'inbox' ? ' is-active' : ''}`}
          aria-current={activeOfficePage === 'inbox' ? 'page' : undefined}
          onClick={() => openModuleRoute('/mobile/inbox')}
        >
          <TrayIcon size={19} aria-hidden="true" />
          <span>待办</span>
          {inboxTotalCount > 0 && (
            <small className={`m-office-nav-badge${inboxUrgentCount > 0 ? ' is-urgent' : ''}`} aria-hidden="true">
              {inboxTotalCount > 99 ? '99+' : inboxTotalCount}
            </small>
          )}
        </button>
        {meetingsPluginEnabled && (
          <button
            type="button"
            className={`m-office-nav-btn${activeOfficePage === 'meetings' ? ' is-active' : ''}`}
            aria-current={activeOfficePage === 'meetings' ? 'page' : undefined}
            onClick={() => openModuleRoute('/mobile/meetings')}
          >
            <MicrophoneIcon size={19} aria-hidden="true" />
            <span>会议</span>
          </button>
        )}
        {digestPluginEnabled && (
          <button
            type="button"
            className={`m-office-nav-btn${activeOfficePage === 'digest' ? ' is-active' : ''}`}
            aria-current={activeOfficePage === 'digest' ? 'page' : undefined}
            onClick={() => openModuleRoute('/mobile/digest')}
          >
            <NotebookIcon size={19} aria-hidden="true" />
            <span>复盘</span>
          </button>
        )}
      </nav>
    )}
    <Suspense fallback={<main className="m-main m-module-page-main"><div className="m-office-page-loading">正在加载页面…</div></main>}>
    {effectiveGroupRoute && groupsPage ? (
      <main className="m-main m-groups-main">
        <PluginErrorBoundary pluginId={groupsPage.pluginId} pluginName={groupsPage.title}>
          <groupsPage.component
            pluginId={groupsPage.pluginId}
            pageId={groupsPage.id}
            groupId={routeGroupId || undefined}
            routePrefix="/mobile"
            surface="mobile"
            onGroupUpdated={upsertGroupInCache}
          />
        </PluginErrorBoundary>
      </main>
    ) : effectiveNoosphereVoiceRoute ? (
      <main className="m-main m-module-page-main" style={{ padding: 0, overflow: 'hidden' }}>
        <MobileNoospherePage
          onExit={exitNoosphereVoice}
          onOpenNoosphere={(targetPath) => {
            if (route.get('from') === 'desktop') {
              navigate(targetPath.replace(/^\/mobile/, ''), { replace: true })
              return
            }
            openModuleRoute(targetPath)
          }}
        />
      </main>
    ) : effectiveNoospherePageRoute && noospherePage ? (
      <main className="m-main m-module-page-main m-noosphere-page-main" style={{ padding: 0, overflow: 'hidden' }}>
        <PluginErrorBoundary pluginId={noospherePage.pluginId} pluginName={noospherePage.title}>
          <noospherePage.component pluginId={noospherePage.pluginId} pageId={noospherePage.id} surface="mobile" />
        </PluginErrorBoundary>
      </main>
    ) : isNoosphereUnifiedView && conciergeQuery.data ? (
      <main className="m-main m-module-page-main" style={{ padding: 0, overflow: 'hidden' }}>
        <MobileNoosphereUnifiedHome
          mobile
          sessions={sessions}
          agents={agents}
          concierge={conciergeQuery.data}
          onOpenVoice={(targetRealm) =>
            openModuleRoute(
              targetRealm ? `/mobile/noosphere/voice?realm=${encodeURIComponent(targetRealm)}` : '/mobile/noosphere/voice',
            )
          }
          onOpenSession={(session) => select(session)}
          onNavigatePath={(path) => openModuleRoute(path)}
        />
      </main>
    ) : effectiveInboxRoute ? (
      <main className="m-main m-office-page-main">
        <div className="m-office-page-scroll">
          <ActionInboxView onOpenSession={openSessionById} />
        </div>
      </main>
    ) : (effectiveMeetingsRoute || effectiveDigestRoute || effectiveBotsRoute || effectiveAnalyticsRoute || effectiveBackupsRoute || effectivePluginsRoute || effectiveSettingsRoute || effectiveIntegrationRoute || effectiveExtPageRoute || isExtPagePending || isWorkspacePagePending || isOfficeHomeView) ? (
      <main className={`m-main ${effectiveMeetingsRoute || effectiveDigestRoute || isOfficeHomeView || effectiveExtPage?.mobileLayout === 'office' ? 'm-office-page-main' : 'm-module-page-main'}${effectiveSettingsRoute ? ' m-settings-page-main' : ''}${effectiveIntegrationRoute ? ' m-integration-page-main' : ''}`}>
          {effectiveMeetingsRoute && meetingsPage ? (
            <div className="m-office-page-scroll">
              <PluginErrorBoundary pluginId={meetingsPage.pluginId} pluginName={meetingsPage.title}>
                <meetingsPage.component pluginId={meetingsPage.pluginId} pageId={meetingsPage.id} surface="mobile" />
              </PluginErrorBoundary>
            </div>
          ) : effectiveDigestRoute && digestPage ? (
            <div className="m-office-page-scroll">
              <PluginErrorBoundary pluginId={digestPage.pluginId} pluginName={digestPage.title}>
                <digestPage.component pluginId={digestPage.pluginId} pageId={digestPage.id} surface="mobile" />
              </PluginErrorBoundary>
            </div>
          ) : effectiveBotsRoute ? (
            <MobileBotsPage />
          ) : effectiveAnalyticsRoute && analyticsPage ? (
            <PluginErrorBoundary pluginId={analyticsPage.pluginId} pluginName={analyticsPage.title}>
              <analyticsPage.component pluginId={analyticsPage.pluginId} pageId={analyticsPage.id} surface="mobile" />
            </PluginErrorBoundary>
          ) : effectiveBackupsRoute && backupsPage ? (
            <PluginErrorBoundary pluginId={backupsPage.pluginId} pluginName={backupsPage.title}>
              <backupsPage.component pluginId={backupsPage.pluginId} pageId={backupsPage.id} surface="mobile" />
            </PluginErrorBoundary>
          ) : effectiveExtPageRoute && effectiveExtPage ? (() => {
            const ExtPageComponent = effectiveExtPage.mobileComponent || effectiveExtPage.component
            const content = (
              <PluginErrorBoundary
                pluginId={effectiveExtPage.pluginId}
                pluginName={effectiveExtPage.title}
                resetKey={`${effectiveExtPage.pluginId}:${effectiveExtPage.id}:${extensionRegistryVersion}`}
              >
                <ExtPageComponent
                  pluginId={effectiveExtPage.pluginId}
                  pageId={effectiveExtPage.id}
                  surface="mobile"
                />
              </PluginErrorBoundary>
            )
            return effectiveExtPage.mobileLayout === 'office'
              ? <div className="m-office-page-scroll">{content}</div>
              : content
          })() : isExtPagePending ? (
            <div className="m-office-page-loading" role="status" aria-label="正在加载扩展页面">正在加载扩展页面…</div>
          ) : isWorkspacePagePending ? (
            <div className="m-office-page-loading" role="status" aria-label="正在加载工作区页面">正在加载工作区页面…</div>
          ) : effectivePluginsRoute ? (
            <div className="m-office-page-scroll">
              <MobilePluginsPage />
            </div>
          ) : effectiveSettingsRoute ? (
            <div className="settings-modal m-settings-shell">
              <MobileSettingsWorkbench
                mobile
                tab={settingsTab}
                pluginId={settingsPluginId}
                onTabChange={(nextTab) => {
                  navigate(mobileUrl(`/mobile/settings?tab=${encodeURIComponent(nextTab)}`), { replace: true })
                }}
              />
            </div>
          ) : effectiveIntegrationRoute ? (
            <Routes>
              <Route path="/integrations/:integrationId" element={<MobileIntegrationPage />} />
              <Route path="/mobile/integrations/:integrationId" element={<MobileIntegrationPage />} />
            </Routes>
          ) : (
            <MobileOfficeHomeDashboard
              sessions={sessions}
              agents={agents}
              mobile
              onNewSession={() => {
                setCreateProject(resolveCurrentProject())
                setCreateOpened(true)
              }}
              onOpenSession={(session) => select(session)}
              onNavigatePath={(path) => {
                setSheet(null)
                navigate(mobileUrl(path))
              }}
            />
          )}
      </main>
    ) : (
      <>
    <main className="m-main">{selected ? <MobileSessionDeck sessionKey={key} cut={sessionTransition} drag={sessionDrag}>
      <div className="m-card-head">
        <div className="m-card-head-main">
          {userTurns.length > 0 ? (
            <button
              type="button"
              className="m-card-title-btn"
              aria-label={`打开会话提问目录（共 ${userTurns.length} 轮）`}
              onClick={() => {
                triggerIOSHaptic('selection')
                setSheet('outline')
              }}
            >
              <h1>{displaySessionTitle(selected)}</h1>
              {userTurns.length >= 2 && (
                <span className="m-turn-count-pill" aria-hidden="true">
                  {userTurns.length} 轮
                  <IconChevronDown size={11} />
                </span>
              )}
            </button>
          ) : (
            <h1>{displaySessionTitle(selected)}</h1>
          )}
          <div className="m-card-meta">
            <button className="m-model-chip" aria-label="选择会话模型" title={sessionModel.label} onClick={() => void openModels()}>
              <CpuIcon size={15} /><span>{mobileModelChipText}</span>
            </button>
            {!isOfficeMode && (
              <button className="m-usage-chip" aria-label="上下文用量" title={`${sessionUsage.data?.source === 'native_last_request' ? '原生记录的上次请求输入用量' : '当前上下文用量'}${sessionUsage.data?.speed && sessionUsage.data.speed > 0 ? ` · ${Number(sessionUsage.data.speed.toFixed(1))} tok/s` : ''}`} onClick={() => setSheet('status')}>{sessionUsage.data ? sessionUsage.data.context_available === false ? '上下文未取得' : sessionUsage.data.context_window > 0 ? `${(sessionUsage.data.last_input_tokens / 1000).toFixed(1)}k / ${(sessionUsage.data.context_window / 1000).toFixed(0)}k` : `${(sessionUsage.data.last_input_tokens / 1000).toFixed(1)}k` : sessionUsage.isError ? '用量暂不可读' : '读取用量…'}</button>
            )}
            {enabledSchedules.length > 0 && (
              <button
                className="m-sched-chip"
                aria-label="定时任务"
                title={`已启用 ${enabledSchedules.length} 个定时任务`}
                onClick={() => setSheet('schedules')}
              >
                <ClockScheduleIcon size={15} />
                <span>{nextScheduleChip || `${enabledSchedules.length} 定时`}</span>
              </button>
            )}
          </div>
        </div>
        <Menu position="bottom-end" width={230} withinPortal hideDetached={false}>
          <Menu.Target><button aria-label="会话操作"><IconDotsVertical size={20} /></button></Menu.Target>
          <Menu.Dropdown>
            <Menu.Item disabled={readOnly} leftSection={<PlayActionIcon size={18} />} onClick={() => void send('继续')}>继续</Menu.Item>
            {userTurns.length > 0 && <Menu.Item leftSection={<IconListTree size={18} />} onClick={() => setSheet('outline')}>提问目录 ({userTurns.length} 轮)</Menu.Item>}
            {!readOnly && <Menu.Item leftSection={<IconMaximize size={18} />} onClick={() => setExpandedEditorOpened(true)}>展开长消息编辑</Menu.Item>}
            {!isOfficeMode && <Menu.Item leftSection={<InfoIcon size={18} />} onClick={() => setSheet('status')}>运行状态</Menu.Item>}
            {!isOfficeMode && (isAntigravity || selectedAgent?.kind === 'hermes') && <Menu.Item leftSection={<UsersThreeIcon size={18} />} onClick={() => setSheet('swarm')}>{selectedAgent?.kind === 'hermes' ? '子代理' : 'Swarm 团队'}</Menu.Item>}
            <Menu.Item leftSection={<ClockScheduleIcon size={18} />} onClick={() => setSheet('schedules')}>定时任务{enabledSchedules.length > 0 ? ` (${enabledSchedules.length})` : ''}</Menu.Item>
            {!isOfficeMode && <Menu.Item leftSection={<TasksListIcon size={18} />} onClick={() => setSheet('tasks')}>任务与子代理</Menu.Item>}
            {!isOfficeMode && goal && <Menu.Item leftSection={<TargetGoalIcon size={18} />} onClick={() => setSheet('goal')}>目标管理</Menu.Item>}
            <Menu.Item leftSection={<DesktopIcon size={18} />} onClick={openWorkbench}>工作区</Menu.Item>
            {!isOfficeMode && selected.workspace && <Menu.Item leftSection={<ClockCounterClockwiseIcon size={18} />} onClick={() => { setFocusedCheckpointId(null); setSheet('checkpoints') }}>代码检查点{sessionCheckpoints.items.length > 0 ? ` (${sessionCheckpoints.items.length})` : ''}</Menu.Item>}
            {!isOfficeMode && agentAccountsPluginEnabled && accountTarget && <Menu.Item leftSection={<IdentificationCardIcon size={18} />} onClick={() => setSheet('accounts')}>账号切换</Menu.Item>}
            {!isOfficeMode && blackboardPluginEnabled && <Menu.Item leftSection={<ChalkboardSimpleIcon size={18} />} onClick={() => setSheet('blackboard')}>黑板</Menu.Item>}
            {browserPluginEnabled && <Menu.Item leftSection={<GlobeHemisphereWestIcon size={18} />} onClick={() => setSheet('browser')}>浏览器镜像</Menu.Item>}
            <Menu.Item leftSection={<EditPencilIcon size={18} />} onClick={() => openRename(selected)}>重命名</Menu.Item>
            {!isOfficeMode && <Menu.Item leftSection={<CopyDocsIcon size={18} />} onClick={() => copySessionId(selected)}>复制 ID</Menu.Item>}
            <Menu.Item disabled={readOnly} leftSection={<NotebookIcon size={18} />} onClick={() => void send('帮我总结当前会话的最新进展与遗留事项')}>总结进展</Menu.Item>
            {!isOfficeMode && handoffPeer && (
              <Menu.Item
                leftSection={<HandoffTransferIcon size={18} />}
                onClick={() => select(handoffPeer.session)}
              >
                {handoffPeer.label}
              </Menu.Item>
            )}
            {!isOfficeMode && selected && handoffTargets(selected).length > 0 && (
              <Menu.Item
                leftSection={<HandoffTransferIcon size={18} />}
                disabled={selected.status !== 'idle'}
                onClick={() => setHandoffTarget(selected)}
              >
                交接
              </Menu.Item>
            )}
            <Menu.Label>内容区斜滑切换开放会话</Menu.Label>
            <Menu.Divider />
            <Menu.Item color="red" disabled={readOnly || !agents[selected.agent_id]?.capabilities.includes('stop')} leftSection={<StopActionIcon size={18} />} onClick={(event) => requestStopAll(event)}>终止全部任务</Menu.Item>
          </Menu.Dropdown>
        </Menu>
      </div>
      {selected.archived && (
        <div className="chat-archived-banner" role="status" data-testid="mobile-archived-banner">
          <Group justify="space-between" align="center" gap="xs" wrap="nowrap">
            <Group gap={6} wrap="nowrap" style={{ minWidth: 0 }}>
              <IconArchive size={14} style={{ flexShrink: 0, opacity: 0.8 }} aria-hidden="true" />
              <Text size="xs" c="dimmed" truncate>
                此会话已归档，后台内存已释放（Token 统计完整保留）
              </Text>
            </Group>
            <Button
              size="compact-xs"
              variant="light"
              color="gray"
              leftSection={<IconArchiveOff size={12} />}
              onClick={() => void handleUnarchiveSession(selected)}
            >
              取消归档
            </Button>
          </Group>
        </div>
      )}
      {!isOfficeMode && goal && <button className={`m-goal-summary is-${goal.tone}`} aria-label="目标管理" title={goalSupported ? '管理原生目标' : '查看原生目标'} onClick={() => setSheet('goal')}><TargetGoalIcon size={16} /><span>{`${goal.label} · ${goal.title}`}</span></button>}
      {!isOfficeMode && !!visibleTasks.length && <button className="m-task-summary" aria-label="任务与子代理" onClick={() => setSheet('tasks')}>任务与子代理 · {activeTasks.length} 项活动 / {visibleTasks.length} 项记录</button>}
      {!isOfficeMode && activeWorktreeState.activeWorktree && (
        <button
          type="button"
          className="m-worktree-summary is-active"
          aria-label="切回主工作区视图"
          onClick={activeWorktreeState.resetToMain}
        >
          <GitBranchIcon size={16} aria-hidden="true" />
          <span>{activeWorktreeState.activeWorktree.is_clone ? '隔离副本' : 'Worktree'}视图：{activeWorktreeState.activeWorktree.path.split(/[\\/]/).filter(Boolean).pop() || activeWorktreeState.activeWorktree.path}{activeWorktreeState.activeWorktree.branch ? ` (${activeWorktreeState.activeWorktree.branch})` : ''} · 切回主工作区</span>
        </button>
      )}
      {!isOfficeMode && !activeWorktreeState.activeWorktree && activeWorktreeState.detectedWorktree && !activeWorktreeState.bannerDismissed && (
        <button
          type="button"
          className="m-worktree-summary"
          aria-label="切换至 Worktree 视图"
          onClick={() => activeWorktreeState.switchToWorktree(activeWorktreeState.detectedWorktree!.path)}
        >
          <GitBranchIcon size={16} aria-hidden="true" />
          <span>Agent 在{activeWorktreeState.detectedWorktree.is_clone ? '隔离副本 ' : ' Worktree '}{activeWorktreeState.detectedWorktree.path.split(/[\\/]/).filter(Boolean).pop() || activeWorktreeState.detectedWorktree.path} 中工作 · 点此切换视图</span>
        </button>
      )}
      <ShadowWorktreesContext.Provider value={activeWorktreeState.linkedWorktreePaths}>
      <MobileTranscript session={viewSession ?? selected} activityBreaks={resources.activityBreaks} readOnly={readOnly} messages={messages} commands={commands} approvals={approvals} onApproval={stableOnApproval} busy={busy || liveActive} loading={resources.messages.isLoading || resources.messages.isPending || (resources.messages.isFetching && messages.length === 0)} historyResolved={resources.messages.isSuccess || messages.length > 0} loadOlder={stableLoadOlder} hasOlder={!!resources.messages.hasNextPage} loadingOlder={resources.messages.isFetchingNextPage} onRefresh={stableOnRefresh} onQuoteMessage={readOnly ? undefined : stableOnQuoteMessage} onMessageAction={stableOnMessageAction} onImage={openImagePreview} onVideo={openVideoPreview} onFile={stableOnFile} onSqlOpen={stableOnSqlOpen} workspace={(viewSession ?? selected)?.workspace} connectionId={(viewSession ?? selected)?.connection_id} onSwipe={stableOnSwipe} onSwipePreview={setSessionDrag} checkpoints={transcriptCheckpoints} onOpenCheckpoint={!isOfficeMode ? stableOnOpenCheckpoint : undefined} highlightMessageId={activeHighlightMessageId} highlightSeq={activeHighlightSeq} />
      </ShadowWorktreesContext.Provider>
    </MobileSessionDeck> : <div className="m-empty">从左上角选择会话，或新建会话</div>}</main>
    <section ref={composer} className="m-composer-float">
      {selected && <SessionConnectionNotice key={`connection:${key}`} session={selected} error={(resources.messages.error || resources.commands.error || resources.tasks.error) ? messageError(resources.messages.error || resources.commands.error || resources.tasks.error) : undefined} onRetry={() => Promise.all([resources.messages.refetch(), resources.commands.refetch(), resources.tasks.refetch()])} />}
      {visibleError && (
        <InlineNotice alert title={parsedGatewayError?.isKnownGatewayIssue ? parsedGatewayError.title : '请求未完成'} onClose={() => { setSessionError(null); setSubmittedCommandId(null) }}>
          <div>{parsedGatewayError?.description || visibleError}</div>
          {parsedGatewayError?.type === "quota" && (parsedGatewayError.recommendedModel || (!isOfficeMode && accountTarget)) && selected && (
            <div className="m-gateway-alert-actions">
              {parsedGatewayError.recommendedModel && (
                <>
                  <span>推荐切换：</span>
                  <button
                    type="button"
                    className="m-gateway-rec-btn"
                    disabled={modelReadOnly || modelLoading}
                    onClick={() => {
                      if (modelReadOnly || modelLoading) return
                      const rec = parsedGatewayError.recommendedModel!
                      const provider = isAntigravity ? 'antigravity' : rec.provider
                      void sessionModel.change(provider, rec.model)
                        .then(() => {
                          setSessionError(null)
                          setSubmittedCommandId(null)
                          notify("已切换至 " + rec.label, "teal")
                        })
                        .catch(e => setSessionError(messageError(e)))
                    }}
                  >
                    切换至 {parsedGatewayError.recommendedModel.label}
                  </button>
                </>
              )}
              {!isOfficeMode && accountTarget && (
                <button
                  type="button"
                  className="m-gateway-rec-btn"
                  onClick={() => setSheet('accounts')}
                >
                  切换账号
                </button>
              )}
            </div>
          )}
        </InlineNotice>
      )}

      {selected && <SessionComposerGate key={`gate:${key}`} session={selected} onFork={() => void handleForkChatBranch(selected)}>
      {!!pending.length && <div className="m-queue-list" role="region" aria-label="待发队列">
      {queuePause && <small role="status">{queuePause}</small>}
      <AnimatePresence initial={false}>
        {pending.map(entry => (
          <motion.article className={queueLift?.id === entry.payload.id ? 'm-queue-item is-lifted' : 'm-queue-item'} key={entry.payload.id} data-command-id={entry.payload.id} aria-label="排队消息" layout={!reducedMotion} initial={reducedMotion ? false : { opacity: 0, y: 8 }} animate={{ opacity: 1, y: 0 }} exit={{ opacity: 0, x: reducedMotion ? 0 : 24 }} transition={{ duration: reducedMotion ? 0 : 0.2 }} onPointerDown={event => onQueuePointerDown(entry, event)} onPointerMove={onQueuePointerMove} onPointerUp={onQueuePointerUp} onPointerCancel={onQueuePointerCancel} onTouchStart={event => event.stopPropagation()}>
            <p>{entry.payload.text || '附件消息'}</p>
            <small>{queueLabels[entry.state]}{entry.attachments.length + entry.files.length > 0 ? ` · ${entry.attachments.length + entry.files.length} 个附件` : ''}</small>
            {entry.error && entry.error !== queuePause && <small role="alert">{entry.error}</small>}
            <div className="m-queue-actions" onPointerDown={event => event.stopPropagation()}>
              {['queued', 'failed'].includes(entry.state) && <button type="button" disabled={!canSubmit || submitting || agyGuidanceBlocked} aria-label={entry.state === 'failed' ? '重新发送' : nativeBusy ? '立即引导' : '发送待发消息'} onClick={() => void sendQueued(entry)}>{entry.state === 'failed' ? '重新发送' : nativeBusy ? '立即引导' : '发送'}</button>}
              {['queued', 'failed', 'cancelled'].includes(entry.state) && <button type="button" aria-label="编辑待发消息" onClick={() => void editQueued(entry)}><EditPencilIcon size={17} /></button>}
              {entry.state === 'unknown' && <button type="button" aria-label="核对发送结果" onClick={() => void refresh()}>核对结果</button>}
              {['queued', 'failed', 'unknown'].includes(entry.state) && <button type="button" aria-label="删除" title={entry.state === 'unknown' ? '移除记录不会撤回已发送的消息' : undefined} onClick={() => void (directOutbox.snapshot().some(row => row === entry) ? directOutbox : outbox).remove(entry.payload.agent_id, entry.payload.session_id, entry.payload.id).catch(error => notify(messageError(error), 'red'))}><TrashBinIcon size={17} /></button>}
            </div>
          </motion.article>
        ))}
      </AnimatePresence>
      </div>}
      {!isOfficeMode && <MobileTaskNotices key={`task-notices:${key}`} scope={key} tasks={activeTasks} onOpen={item => item.kind === 'background' ? setSheet('tasks') : openTask(item)} />}
      {!!approvals.length && <button className="m-queue-banner" onClick={() => setSheet('status')}>{approvals.some(isUserInput) ? '等待回答' : '等待授权'} · {approvals.length} 项</button>}
      {quote && <div className="m-quote"><span>{quote}</span><button aria-label="取消引用" onClick={() => setQuote('')}><IconX size={16} /></button></div>}
      {isIOSNativeShell() && iosClipboardImage.hasImage && dismissedClipboardCount !== iosClipboardImage.changeCount && agents[selected?.agent_id || '']?.kind !== 'grok' && !(agents[selected?.agent_id || ''] && !agents[selected?.agent_id || '']?.capabilities?.includes('attachments')) && (
        <div className="m-clipboard-paste-bar" role="region" aria-label="剪贴板图片快捷粘贴">
          <button type="button" className="m-clipboard-paste-action" disabled={pastingClipboardImage} onClick={() => void handlePasteIOSClipboardImage()}>
            <CopyDocsIcon size={16} aria-hidden="true" />
            <span>{pastingClipboardImage ? '正在读取剪贴板图片…' : '粘贴剪贴板中的图片'}</span>
          </button>
          <button type="button" className="m-clipboard-paste-dismiss" aria-label="忽略剪贴板图片" onClick={() => setDismissedClipboardCount(iosClipboardImage.changeCount)}>
            <IconX size={15} />
          </button>
        </div>
      )}
      {!!files.length && <div className="m-attachments">{files.map((file, i) => <MobileAttachmentPreview key={`${file.name}-${i}`} file={file} onOpen={url => openImagePreview(url)} onRemove={() => updateFiles(files.filter((_, n) => n !== i))} />)}</div>}
      <div style={{ position: 'relative' }}>
      <AgentCommandMenu agent={agents[selected?.agent_id || '']} items={agentCommands} activeIndex={commandIndex} onSelect={selectAgentCommand} />
      <AgentMentionMenu agent={agents[selected?.agent_id || '']} items={agentMentions} activeIndex={commandIndex} onSelect={selectAgentMention} />
      {voice.error && <div className="mobile-voice-status" role="alert">{voice.error}</div>}
      {voice.status === 'transcribing' && <div className="mobile-voice-status" role="status">正在转写…</div>}
      {(text.length >= 24 || text.includes('\n')) && (
        <div className="m-composer-utility-row">
          <button
            type="button"
            className="m-expand-editor-chip"
            aria-label="展开全屏编辑长消息"
            onClick={() => {
              triggerIOSHaptic('selection')
              setExpandedEditorOpened(true)
            }}
          >
            <IconMaximize size={13} aria-hidden="true" />
            <span>展开编辑 · {text.length} 字</span>
          </button>
        </div>
      )}
      <div className="m-composer">
        <input hidden ref={fileInput} type="file" multiple onChange={e => { updateFiles([...files, ...Array.from(e.target.files || [])]); e.target.value = '' }} />
          <button aria-label="添加附件" disabled={Boolean(agents[selected?.agent_id || ''] && !agents[selected?.agent_id || '']?.capabilities?.includes('attachments'))} onClick={() => fileInput.current?.click()}><IconPlus size={20} /></button>
          <div className="m-composer-draft">
            {(() => {
              const shelfTarget = resolveProjectDraftShelf(selected, selectedAgent)
              const shelfScope = shelfTarget.scope || key
              return (
                <DraftShelfControl
                  key={`shelf:${shelfScope}`}
                  scope={shelfScope}
                  draftStorageKey={key}
                  legacyScope={shelfTarget.isProjectScoped ? key : undefined}
                  projectLabel={shelfTarget.isProjectScoped ? shelfTarget.label : undefined}
                  sourceSessionTitle={shelfTarget.isProjectScoped && selected ? displaySessionTitle(selected) : undefined}
                  draft={draft}
                  disabled={submitting || voice.status !== 'idle'}
                  onError={setSessionError}
                  onReplace={(expected, replacement) => {
                    const current = useAstrorderStore.getState().drafts[key]
                    if (current ? current !== expected : Boolean(expected.text || expected.attachments.length || expected.sessionRefs?.length)) return false
                    setDraft(replacement)
                    textarea.current?.focus({ preventScroll: true })
                    return true
                  }}
                />
              )
            })()}
          </div>
          <MobileVoiceHold scope={key} voice={voice} disabled={!voicePluginEnabled || text.length > 0}><textarea ref={textarea} aria-label="消息内容" enterKeyHint="enter" placeholder={voicePluginEnabled ? '发消息，按住说话…' : '发消息…'} rows={1} value={text} onPaste={event => { const pasted = clipboardFiles(event); if (agents[selected?.agent_id || '']?.kind === 'grok' && pasted.some(f => f.type.startsWith('image/'))) { event.preventDefault(); notify('当前智能体不支持图片附件', 'red'); return } if (pasted.length) { event.preventDefault(); updateFiles([...files, ...pasted]) } }} onKeyDown={handleKeyDown} onChange={e => { setCommandIndex(0); setDismissedMenuText(null); setText(e.target.value) }} /></MobileVoiceHold>
          {voicePluginEnabled && <button aria-label={voice.status === 'recording' || voice.status === 'requesting' ? '停止录音' : voice.status === 'transcribing' ? '正在转写' : '语音消息'} disabled={voice.status === 'transcribing'} onClick={voice.toggle}>{voice.status === 'recording' || voice.status === 'requesting' ? <StopActionIcon size={20} /> : <MicrophoneIcon size={21} />}</button>}
          <ClickSpark className="m-send-spark" sparkColor={busy && !text && !files.length ? '#ef4444' : activeAccent} sparkSize={10} sparkRadius={28} sparkCount={8}>
            <button type="button" className="m-send" data-stop={busy && !text && !files.length} aria-label={busy && !text && !files.length ? '停止' : '发送'} disabled={submitting || !selected} onPointerDown={pressSend} onClick={() => pressSend()}>{submitting ? <IconLoader2 className="m-spin" size={18} /> : busy && !text && !files.length ? <IconPlayerStop size={17} /> : <IconSend size={18} />}</button>
          </ClickSpark>
        </div>
      </div>
      </SessionComposerGate>}
    </section>
      </>
    )}
    </Suspense>
    {!isNonChatRoute && !isOfficeHomeView && messageAction?.sessionKey === key && <MobileMessageMenu anchor={messageAction} onClose={closeMessageMenu} onCopy={() => void copy(messageAction.text)} onQuote={() => { setQuote(messageAction.text); textarea.current?.focus({ preventScroll: true }) }} />}
    {sheet && <div className={`m-backdrop ${sheet === 'sessions' ? 'm-session-backdrop' : ''}`} onClick={() => setSheet(null)} onTouchStartCapture={handleDrawerTouchStart} onTouchMoveCapture={handleDrawerTouchMove} onTouchEndCapture={handleDrawerTouchEnd} onTouchCancelCapture={handleDrawerTouchCancel}><section ref={node => { drawerSheet.current = node }} style={sheet === 'sessions' && drawerOffset !== null ? { transform: `translate3d(${drawerOffset}px, 0, 0)`, transition: drawerSettling ? 'transform .22s cubic-bezier(.2,.8,.2,1)' : 'none', animation: 'none' } : undefined} className={`m-sheet ${sheet === 'connections' ? 'm-connections-sheet' : sheet === 'accounts' ? 'm-accounts-sheet' : sheet === 'sessions' ? 'm-session-sheet' : sheet === 'apps' ? 'm-apps-sheet' : sheet === 'blackboard' || sheet === 'browser' ? 'm-blackboard-dialog' : ''}`} role="dialog" aria-label={sheet === 'sessions' ? (showGroupsEntry && drawerTab === 'groups' ? '群聊列表' : '会话列表') : sheet === 'apps' ? '工作台导航' : sheet === 'inbox' ? '待办收件箱' : sheet === 'outline' ? '会话提问目录' : sheet === 'checkpoints' ? '代码检查点' : sheet === 'accounts' ? '账号切换' : sheet === 'swarm' ? 'Swarm 团队' : sheet === 'schedules' ? '定时任务' : sheet === 'blackboard' ? '会话黑板' : sheet === 'browser' ? '浏览器镜像' : sheet === 'kernels' ? '内核管理' : '详情'} onClick={e => e.stopPropagation()} onTouchStart={handleDrawerTouchStart} onTouchMove={handleDrawerTouchMove} onTouchEnd={handleDrawerTouchEnd} onTouchCancel={handleDrawerTouchCancel}><div className="m-handle" /><header><h2>{sheet === 'sessions' ? (showGroupsEntry && drawerTab === 'groups' ? '群聊' : '会话') : ({ apps: '工作台导航', inbox: isOfficeMode ? '待办中心' : '待我决策', outline: '提问目录', checkpoints: '代码检查点', status: '运行状态', goal: '目标管理', tasks: '任务与子代理', task: '任务详情', swarm: 'Swarm 团队', schedules: '定时任务', models: '选择模型', connections: '连接管理', accounts: '账号切换', gateway: '模型网关', blackboard: '黑板', browser: '浏览器镜像', kernels: '内核管理' })[sheet]}</h2><div className="m-sheet-header-actions">{sheet === 'sessions' && (!showGroupsEntry || drawerTab === 'sessions') && <><button aria-label="筛选" aria-pressed={filtersOpen} onClick={() => setFiltersOpen(open => !open)}><SlidersHorizontalIcon size={19} /></button><button aria-label="新建项目" onClick={() => setAddProjectOpened(true)}><IconPlus size={20} /></button></>}{sheet === 'sessions' && showGroupsEntry && drawerTab === 'groups' && <button aria-label="新建群聊" onClick={() => setCreateGroupOpened(true)}><IconPlus size={20} /></button>}{!isOfficeMode && sheet === 'swarm' && <button aria-label="刷新 Swarm" onClick={() => void sessionSwarm.refetch()}><RefreshSyncIcon size={19} /></button>}<button aria-label="关闭面板" onClick={() => setSheet(null)}><IconX size={20} /></button></div></header>
      {sheet === 'apps' && (
        <div className="m-sheet-body m-apps-body">
          <div className="m-apps-grid" role="navigation" aria-label="工作台模块列表">
            {appNavItems.map((item) => (
              <button
                key={item.id}
                type="button"
                className={`m-apps-card${item.active ? ' is-active' : ''}`}
                aria-current={item.active ? 'page' : undefined}
                onClick={item.onSelect}
              >
                <span className="m-apps-card-icon" aria-hidden="true">{item.icon}</span>
                <span className="m-apps-card-label">{item.label}</span>
                {typeof item.badge === 'number' && item.badge > 0 && (
                  <span className={`m-apps-card-badge${item.urgent ? ' is-urgent' : ''}`} aria-hidden="true">
                    {item.badge > 99 ? '99+' : item.badge}
                  </span>
                )}
              </button>
            ))}
          </div>
          {showIntegrationsEntry && (
            <section className="m-apps-integrations" aria-label={isOfficeMode ? '常用网站' : '侧边栏集成'}>
              <div className="m-apps-section-head">
                <h3>{isOfficeMode ? '常用网站' : '侧边栏集成'}</h3>
                <button type="button" className="m-apps-manage-btn" onClick={() => openModuleRoute('/mobile/settings?tab=integrations')}>
                  管理集成
                </button>
              </div>
              {integrationItems.length > 0 ? (
                <div className="m-apps-integration-list">
                  {integrationItems.map((item) => {
                    const label = item.name.trim() || (() => {
                      try { return new URL(item.url).hostname || item.url } catch { return item.url }
                    })()
                    const isCurrent = effectiveIntegrationRoute && routeIntegrationId === item.id
                    return (
                      <button
                        key={item.id}
                        type="button"
                        className={`m-apps-integration-item${isCurrent ? ' is-active' : ''}`}
                        aria-current={isCurrent ? 'page' : undefined}
                        onClick={() => openModuleRoute(`/mobile/integrations/${encodeURIComponent(item.id)}`)}
                      >
                        <IntegrationIcon name={item.name} url={item.url} iconType={item.icon_type} iconValue={item.icon_value} size={18} />
                        <span className="m-apps-integration-name">{label}</span>
                      </button>
                    )
                  })}
                </div>
              ) : (
                <p className="m-apps-empty-hint">暂无自定义外链集成，点击右上角「管理集成」即可添加。</p>
              )}
            </section>
          )}
        </div>
      )}
      {!isOfficeMode && sheet === 'connections' && <div className="m-sheet-body m-connections-body"><EnvironmentConnections embedded /></div>}
      {!isOfficeProfile && sheet === 'accounts' && <div className="m-sheet-body m-accounts-body"><MobileAccountsPanel preferredPlatform={accountTarget?.platform ?? 'antigravity'} preferredEnvironment={accountTarget?.environment ?? ''} /></div>}
      {!isOfficeProfile && sheet === 'kernels' && <div className="m-sheet-body"><KernelManagementPanel /></div>}
      {!isOfficeProfile && sheet === 'gateway' && <div className="m-sheet-body m-gateway-body"><UsageGatewaySettingsCard /></div>}
      {sheet === 'sessions' && showGroupsEntry && <div className="m-drawer-nav" role="tablist" aria-label="移动端模式切换" data-active-tab={drawerTab}>
        <span className="m-drawer-nav-thumb" aria-hidden="true" />
        <button type="button" role="tab" aria-selected={drawerTab === 'sessions'} aria-current={drawerTab === 'sessions' ? 'page' : undefined} onClick={() => { setDrawerTab('sessions'); void openState.refetch() }}><ChatCircleDotsIcon size={18} /><span>对话</span></button>
        <button type="button" role="tab" aria-selected={drawerTab === 'groups'} aria-current={drawerTab === 'groups' ? 'page' : undefined} onClick={() => { setDrawerTab('groups'); void botGroupsQuery.refetch() }}><UsersThreeIcon size={18} /><span>群聊</span>{botGroupList.length > 0 && <small className="m-drawer-nav-count">{botGroupList.length}</small>}</button>
      </div>}
      {sheet === 'sessions' && (!showGroupsEntry || drawerTab === 'sessions') && filtersOpen && <><div className="m-drawer-filter-row"><AgentSessionFilter agents={agents} sessions={sessions} value={agentFilter} onChange={updateAgentFilter} /></div><nav className="m-filters">{[['all','全部'],['unread','未读'],['open','开放中'],['pinned','置顶'],['recent','24小时']].map(([id,label]) => <button className={filter === id ? 'active' : ''} key={id} onClick={() => setFilter(id)}>{label}</button>)}</nav></>}
      {sheet === 'sessions' && (!showGroupsEntry || drawerTab === 'sessions') && <><div className="m-search-wrap"><input className="m-search" aria-label="搜索会话" placeholder="搜索会话或历史消息" value={search} onChange={e => setSearch(e.target.value)} />{search && <button aria-label="清空搜索" onClick={() => setSearch('')} style={{ position: 'absolute', right: 8, padding: 6, display: 'inline-flex', alignItems: 'center', color: 'var(--m-muted)' }}><IconX size={16} /></button>}</div><MobileSessionDrawer groups={groups} archivedSessions={archivedMobileSessions} pins={pins} pinnedProjects={pinnedProjects} onPinProject={project => { void updatePreferences(value => ({ pinned_projects: value.pinned_projects.includes(project.key) ? value.pinned_projects.filter(key => key !== project.key) : [project.key, ...value.pinned_projects] })) }} selectedKey={key} appearance={appearance} onSelect={select} onPrefetchSession={handlePrefetchSession} onCreate={project => { setCreateProject(project); setCreateOpened(true) }} onRenameProject={openRenameProject} onDeleteProject={requestDeleteProject} onDeleteSession={requestDeleteSession} onArchiveSession={(s) => void handleArchiveSession(s)} onUnarchiveSession={(s) => void handleUnarchiveSession(s)} onManageProjectDatabase={!isOfficeMode && hasDatabaseTool ? (project) => { setSheet(null); setDatabaseTarget(project) } : undefined} onCopyProjectPath={(project) => { const target = project.workspace?.trim(); if (target) void copy(target) }} onOpenBot={showBotsEntry ? (botId) => { setSheet(null); navigate(mobileUrl(`/mobile/bots?bot=${encodeURIComponent(botId)}`)) } : undefined} onToggleProjectOfficeMode={(project, nextOffice) => { setProjectOfficeMode({ projectKey: project.key, workspace: project.workspace }, nextOffice); notify(nextOffice ? `已将「${project.label}」切换为办公空间` : `已将「${project.label}」切换回开发项目`, 'teal') }} onPin={s => { const sessionKey = scopeKey(s.agent_id, s.id); void updatePreferences(value => ({ session_pins: { [sessionKey]: !value.session_pins[sessionKey] } })) }} agents={agents} onHandoffSession={!isOfficeMode ? setHandoffTarget : undefined} onRenameSession={openRename} onCopySessionId={!isOfficeMode ? copySessionId : undefined} onForkSession={!isOfficeMode ? handleForkChatBranch : undefined} onForkWorktreeSession={!isOfficeMode && worktreePluginEnabled ? setForkWorktreeTarget : undefined} isSearching={Boolean(search.trim())} searchHits={searchHits} searchLoading={searchLoading} onSelectSearchHit={(hit) => { navigate(mobileUrl(`/mobile/chat/${encodeURIComponent(hit.session_id)}?agent_id=${encodeURIComponent(hit.agent_id)}&message_id=${encodeURIComponent(hit.id)}`), { replace: true }); setSheet(null) }} /></>}
      {sheet === 'sessions' && showGroupsEntry && drawerTab === 'groups' && <><div className="m-search-wrap"><input className="m-search" aria-label="搜索群聊" placeholder="搜索群聊" value={groupSearch} onChange={e => setGroupSearch(e.target.value)} />{groupSearch && <button aria-label="清空搜索" onClick={() => setGroupSearch('')} style={{ position: 'absolute', right: 8, padding: 6, display: 'inline-flex', alignItems: 'center', color: 'var(--m-muted)' }}><IconX size={16} /></button>}</div><MobileGroupDrawer groups={botGroupList} selectedGroupId={effectiveGroupRoute ? routeGroupId : ''} agents={agents} loading={botGroupsQuery.isLoading} search={groupSearch} onSelect={selectGroup} onCreate={() => setCreateGroupOpened(true)} onDeleteGroup={requestDeleteGroup} /></>}
      {sheet === 'inbox' && (
        <div className="m-sheet-body">
          <ActionInboxView
            compact
            onOpenSession={openSessionById}
          />
        </div>
      )}
      {sheet === 'outline' && selected && (
        <div className="m-sheet-body m-outline-sheet">
          {userTurns.length === 0 ? (
            <p className="m-outline-empty">当前会话还没有提问记录。</p>
          ) : (
            <div className="m-outline-list" role="list" aria-label="本会话提问列表">
              {userTurns.map((turn) => (
                <button
                  key={turn.id}
                  type="button"
                  role="listitem"
                  className="m-outline-item"
                  onClick={() => {
                    triggerIOSHaptic('light')
                    setSheet(null)
                    setOutlineJump({ id: turn.id, seq: Date.now() })
                  }}
                >
                  <span className="m-outline-num">#{turn.index}</span>
                  <span className="m-outline-text">{turn.preview}</span>
                </button>
              ))}
            </div>
          )}
        </div>
      )}
      {!isOfficeMode && sheet === 'checkpoints' && selected && <div className="m-sheet-body m-checkpoints-sheet"><SessionCheckpointsPanel compact session={selected} initialCheckpointId={focusedCheckpointId} /></div>}
      {sheet === 'status' && selected && <div className="m-sheet-body"><MobileApprovals session={selected} approvals={approvals} />{!isOfficeMode && <SessionRuntimeFacts session={selected} agent={agents[selected.agent_id]} />}{!isOfficeMode && agents[selected.agent_id]?.kind==='codex' && <NativeObservationPanel agentId={selected.agent_id} sessionId={selected.id} />}</div>}
      {!isOfficeMode && sheet === 'goal' && selected && <div className="m-sheet-body m-goal-panel"><GoalManager key={key} session={selected} agent={agents[selected.agent_id]} tasks={tasks} disabled={readOnly} /></div>}
      {!isOfficeMode && sheet === 'blackboard' && selected && <div className="m-sheet-body m-blackboard-sheet"><MobileBlackboardPanel namespace={`session:${selected.agent_id}::${selected.id}`} /></div>}
      {sheet === 'browser' && selected && (
        <div className="m-sheet-body m-blackboard-sheet">
          <Suspense fallback={<div className="m-office-page-loading">正在加载浏览器镜像…</div>}>
            <LazyBrowserMirrorPanel agentId={selected.agent_id} sessionId={selected.id} />
          </Suspense>
        </div>
      )}
      {!isOfficeMode && sheet === 'tasks' && <div className="m-sheet-body m-runtime-panel"><SessionRuntimeBar key={key} commands={commands} tasks={runtimeTasks} backgroundError={background.error} onTaskOpen={openTask} />{!visibleTasks.length && <p>当前会话暂无任务记录。</p>}</div>}
      {!isOfficeMode && sheet === 'swarm' && selected && (
        <div className="m-sheet-body m-swarm-sheet">
          <SessionSwarmView
            compact
            session={selected}
            agent={selectedAgent}
            swarm={sessionSwarm.data}
            loading={sessionSwarm.isPending}
            fetching={sessionSwarm.isFetching}
            error={sessionSwarm.error}
            onRefresh={() => void sessionSwarm.refetch()}
            onOpenSession={openSessionById}
          />
        </div>
      )}
      {sheet === 'schedules' && selected && (
        <div className="m-sheet-body m-swarm-sheet">
          <SessionSchedulesView
            compact
            session={selected}
            agent={selectedAgent}
            schedules={sessionSchedules.data || []}
            loading={sessionSchedules.isPending}
            error={sessionSchedules.error}
            onOpenSession={openSessionById}
          />
        </div>
      )}
      {sheet === 'task' && task && <div className="m-sheet-body m-task-panel"><TaskDetails key={`${key}:${task.id}`} task={task} canStop={Boolean(task.target_id && resolveTaskTarget(task) && resolveTaskTarget(task)?.control_state !== 'readonly' && !readOnly && agents[task.agent_id]?.capabilities.includes('stop') && ['pending', 'running', 'waiting_approval'].includes(task.status))} onStop={item => void handleStopTask(item)} onOpenSession={(sid, aid) => { const child = sessions.find(session => session.id === sid && session.agent_id === aid); if (child) select(child); else notify('子会话尚未同步，请刷新后重试', 'red') }} onJumpToLatest={() => { const viewport = document.querySelector('.m-task-panel .task-log-scroll [data-radix-scroll-area-viewport]'); if (viewport) viewport.scrollTop = viewport.scrollHeight }} onClose={() => setSheet('tasks')} /></div>}
      {sheet === 'models' && <div className="m-sheet-body m-model-panel">{selected && <ApprovalModeControl key={key} session={selected} variant="panel" disabled={readOnly} agentKind={agents[selected.agent_id]?.kind} />}{sessionModel.data?.detail && <p>{sessionModel.data.detail}</p>}{mobileEffortOptions.length > 0 && <div className="m-effort-row">{mobileEffortOptions.map(item => <button key={item.value} aria-pressed={activeMobileEffort === item.value} aria-label={`思考强度 ${item.label}`} disabled={(isAntigravity ? modelReadOnly : reasoningReadOnly) || modelLoading} onClick={() => void selectMobileEffort(item.value)}>{item.label}</button>)}</div>}<input className="m-search" aria-label="搜索模型" placeholder="搜索模型或提供商" value={modelSearch} onChange={e => setModelSearch(e.target.value)} />{modelLoading && <p>正在处理原生模型请求…</p>}<div className="m-model-list">{groupedModelChoices.filter(choice => { const q = modelSearch.trim().toLowerCase(); return !q || choice.label.toLowerCase().includes(q) || choice.baseModel.toLowerCase().includes(q) }).map(choice => { const selectedChoice = modelSelection ? modelSelection.key === choice.key : activeMobileModelGroup?.key === choice.key; return <button className="m-model-choice" aria-pressed={selectedChoice} key={choice.key} disabled={modelReadOnly || modelLoading} onClick={() => selectMobileModelGroup(choice)}><CpuIcon size={18} /><span>{choice.label}</span>{selectedChoice && <IconCheck size={17} />}</button> })}</div>{!modelLoading && !groupedModelChoices.length && <p>原生运行时未返回可用模型。</p>}{modelSelection && (() => { const resolved = resolveGroupVariant(modelSelection, activeMobileEffort); const resolvedEff = isAntigravity && modelSelection.isGrouped ? effortLabelOf(parseAntigravityModelId(resolved.model).effort) : null; return <div className="m-model-confirm"><small>{resolvedEff ? `${modelSelection.label} · ${resolvedEff}` : modelSelection.label}</small><button aria-label="确认切换模型" disabled={modelReadOnly || modelLoading} onClick={() => void chooseModel(resolved.provider, resolved.model)}>{modelLoading ? '切换中…' : '确认切换模型'}</button></div> })()}</div>}
    </section></div>}
    {workbenchMounted && selected && <MobileWorkbench session={viewSession ?? selected} agent={agents[selected.agent_id]} commands={commands} messages={messages} approvals={approvals} onApproval={(approval, action) => void handleApproval(approval, action)} opened={workbenchOpened} onClose={closeWorkbench} />}
    <MobileImageLightbox
      images={imageGallery?.images ?? null}
      index={imageGallery?.index ?? 0}
      onIndexChange={next => setImageGallery(current => current ? { ...current, index: next } : null)}
      onClose={() => setImageGallery(null)}
    />
    <MobileVideoLightbox
      video={videoPreview}
      onClose={() => setVideoPreview(null)}
    />

    <ConfirmPopover
      opened={confirmation !== null}
      coords={confirmation?.coords}
      title={confirmation?.kind === 'stop-all' ? '终止全部任务？' : confirmation?.kind === 'delete-project' ? '删除项目？' : confirmation?.kind === 'delete-group' ? '解散群聊？' : '删除会话？'}
      message={confirmation?.kind === 'stop-all'
        ? '终止当前会话的全部运行任务？'
        : confirmation?.kind === 'delete-project'
            ? ((confirmation.project.sessionCount || confirmation.project.sessions.length) > 0
                ? `确定删除项目“${confirmation.project.label}”吗？\n此操作将同时删除该项目及其包含的 ${confirmation.project.sessionCount || confirmation.project.sessions.length} 个会话。`
                : `确定删除项目“${confirmation.project.label}”吗？`)
            : confirmation?.kind === 'delete-group'
                ? `确定解散群聊“${confirmation.group.name}”吗？`
                : confirmation ? `确定删除会话“${displaySessionTitle(confirmation.session)}”吗？` : ''}
      confirmLabel={confirmation?.kind === 'stop-all' ? '终止全部' : confirmation?.kind === 'delete-group' ? '解散' : '删除'}
      loading={confirmationLoading}
      onConfirm={confirmMobileAction}
      onCancel={() => {
        if (!confirmationLoading) setConfirmation(null)
      }}
    />
    {forkWorktreeTarget && (
      <ForkWorktreeDialog
        session={forkWorktreeTarget}
        onClose={() => setForkWorktreeTarget(null)}
        onCreated={(newSession) => {
          select(newSession)
          setSheet(null)
        }}
      />
    )}
    {handoffTarget && (
      <HandoffDialog
        source={handoffTarget}
        targets={handoffTargets(handoffTarget)}
        sessions={sessions}
        onClose={() => setHandoffTarget(null)}
        onTransferred={(created, target) => {
          useAstrorderStore.setState((state) => ({
            sessions: { ...state.sessions, [scopeKey(created.agent_id, created.id)]: created },
          }))
          notifications.show({ color: 'teal', message: `已交接给 ${agentKindLabel(target.kind)}` })
        }}
        onOpenTransferred={(session) => select(session)}
      />
    )}
    <Modal
      opened={renameProjectTarget !== null}
      onClose={() => { if (!renameProjectLoading) setRenameProjectTarget(null) }}
      title="重命名项目"
      centered
      size="sm"
    >
      <form
        onSubmit={(e) => {
          e.preventDefault()
          void handleRenameProject()
        }}
      >
        <TextInput
          label="项目名称"
          description="仅修改星序中的显示名称，不会修改磁盘实际路径"
          data-autofocus
          value={renameProjectName}
          onChange={(e) => setRenameProjectName(e.currentTarget.value)}
          placeholder="输入新的项目名称"
          disabled={renameProjectLoading}
          mb="xs"
        />
        {renameProjectTarget?.workspace && (
          <Text size="xs" c="dimmed" mb="md" style={{ wordBreak: 'break-all' }}>
            实际路径：{renameProjectTarget.workspace}
          </Text>
        )}
        <Group justify="flex-end" gap="xs">
          <Button variant="default" disabled={renameProjectLoading} onClick={() => setRenameProjectTarget(null)}>取消</Button>
          <Button type="submit" loading={renameProjectLoading} disabled={!renameProjectName.trim()}>保存</Button>
        </Group>
      </form>
    </Modal>
    <Modal
      opened={renameSession !== null}
      onClose={() => setRenameSession(null)}
      title="重命名会话"
      centered
      size="sm"
    >
      <form
        onSubmit={(e) => {
          e.preventDefault()
          void handleRename()
        }}
      >
        <TextInput
          label="会话名称"
          data-autofocus
          value={renameTitle}
          onChange={(e) => setRenameTitle(e.currentTarget.value)}
          placeholder="输入新的会话名称"
          mb="md"
        />
        <Group justify="flex-end" gap="xs">
          <Button variant="default" onClick={() => setRenameSession(null)}>取消</Button>
          <Button type="submit" loading={renameLoading} disabled={!renameTitle.trim()}>保存</Button>
        </Group>
      </form>
    </Modal>
    {!isOfficeMode && hasDatabaseTool && databaseTarget && (
      <Suspense fallback={null}>
        <ProjectDatabaseModal
          opened={databaseTarget !== null}
          onClose={() => setDatabaseTarget(null)}
          projectKey={databaseTarget.key}
          workspaceKey={(() => {
            const sample = databaseTarget.sessions[0]
            const ownerAgent = databaseTarget.agentId ? agents[databaseTarget.agentId] : undefined
            return buildWorkspaceScopeKey(
              databaseTarget.workspace,
              sample?.connection_id || ownerAgent?.connection_id,
              sample?.source_id || ownerAgent?.source_id,
              ownerAgent,
            )
          })()}
          projectLabel={databaseTarget.label}
        />
      </Suspense>
    )}
    {effectiveLearningRoute && (
      <MobileLearningFeed
        onClose={() => {
          const next = sessions[0]
          if (next) navigate(mobileUrl(`/mobile/chat/${encodeURIComponent(next.id)}?agent_id=${encodeURIComponent(next.agent_id)}`))
          else navigate(mobileUrl('/mobile'))
        }}
        onOpenSession={openSessionById}
      />
    )}
    {queueLift && <div className="m-queue-ghost" data-zone={queueLift.zone || undefined} style={{ left: queueLift.x, top: queueLift.y }}>{queueLift.text}</div>}
    <BackgroundTasks />
    <FirstLaunchProfileModal
      ready={connection === 'connected' || Object.keys(agents).length > 0}
      hasExistingData={projects.length > 0 || sessions.length > 0}
    />
    <Modal
      opened={expandedEditorOpened}
      onClose={() => setExpandedEditorOpened(false)}
      fullScreen
      title="编辑长消息"
      classNames={{ body: 'm-expanded-editor-body', content: 'm-expanded-editor-content' }}
    >
      <div className="m-expanded-editor-shell">
        {quote && (
          <div className="m-quote">
            <span>{quote}</span>
            <button type="button" aria-label="取消引用" onClick={() => setQuote('')}><IconX size={16} /></button>
          </div>
        )}
        <textarea
          className="m-expanded-editor-textarea"
          aria-label="长消息全屏输入框"
          autoFocus
          placeholder="在这里从容编写长需求、粘贴代码或分段说明…"
          value={text}
          onChange={(e) => setText(e.target.value)}
        />
        <div className="m-expanded-editor-footer">
          <span className="m-expanded-editor-count">{text.length} 字 · {text ? text.split('\n').length : 0} 行</span>
          <div className="m-expanded-editor-actions">
            {text.length > 0 && (
              <Button variant="subtle" color="gray" size="xs" onClick={() => setText('')}>
                清空
              </Button>
            )}
            <Button variant="default" size="xs" onClick={() => setExpandedEditorOpened(false)}>
              收起
            </Button>
            <Button
              size="xs"
              disabled={submitting || !selected || readOnly || (!text.trim() && !files.length)}
              onClick={() => {
                setExpandedEditorOpened(false)
                void send()
              }}
            >
              发送
            </Button>
          </div>
        </div>
      </div>
    </Modal>
    <NotificationOptInPrompt
      ready={connection === 'connected' || Object.keys(agents).length > 0}
    />
  </div></AgyQuotaRefreshProvider>
}
