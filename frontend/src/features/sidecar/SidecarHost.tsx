import { memo, Suspense, useCallback, useEffect, useMemo, useRef, useState, type ReactNode } from 'react'
import { api } from '../../api/client'
import { notifications } from '@mantine/notifications'
import { ActionIcon, Center, Group, Loader, Menu, Tooltip } from '@mantine/core'
import { IconArrowsExchange, IconCheck, IconFolderSearch, IconQuote } from '@tabler/icons-react'
import { SidecarHeader } from './SidecarHeader'
import { useSidecarTabLayout } from './sidecarTabLayout'
import { openSidecarTabInPopout } from './popoutWindow'
import { ChannelShareButton } from '../../components/ChannelShareMenu'
import { isShareableArtifact, payloadFromArtifact } from '../imShare/channelShare'
import { displaySessionTitle } from '../../components/sessionRailModel'
import { SidecarWelcomeMenu } from './SidecarWelcomeMenu'
import { SessionDetails } from '../chat/SessionDetails'
import { dispatchQuoteToComposer } from '../chat/composerEvents'
import { artifactViewerRegistry, useViewerRegistryVersion } from './registry'
import { useSidecarStore } from './sidecarStore'
import { openDatabaseWorkbench, useHasDatabaseTool } from './databaseTool'
import {
  AGENT_GRAPH_VIEWER_PLUGIN_ID,
  BLACKBOARD_VIEWER_PLUGIN_ID,
  BROWSER_VIEWER_PLUGIN_ID,
  FILETREE_VIEWER_PLUGIN_ID,
  MEMORY_VIEWER_PLUGIN_ID,
  SIDECHAT_VIEWER_PLUGIN_ID,
  WORKFLOW_GIT_WORKTREE_PLUGIN_ID,
  WORKSPACE_DIGEST_PLUGIN_ID,
  WORKSPACE_MEETINGS_PLUGIN_ID,
  XTERM_VIEWER_PLUGIN_ID,
} from '../plugins/builtinPlugins'
import { usePluginSettingsStore } from '../plugins/pluginSettingsStore'
import { useIsOfficeExperience } from '../office/appProfile'
import { extensionRegistry } from '../extensions/extensionRegistry'
import { useExtensionStore } from '../extensions/extensionStore'
import { PluginErrorBoundary } from '../extensions/PluginErrorBoundary'
import { useWelcomeMenuExtensions } from '../extensions/SlotRenderer'
import {
  EXTERNAL_PLUGIN_PANEL_VIEWER_ID,
  parsePluginPanelArtifact,
  type OpenPluginPanelEventDetail,
} from '../extensions/types'
import type { Agent, Approval, Command, Message, Session } from '../../domain/types'

const OFFICE_HIDDEN_VIEWER_IDS = new Set<string>([
  'xterm-viewer',
  'dbx-viewer',
  'agent-graph-viewer',
  'git-diff-viewer',
  'git-worktrees-viewer',
  'diff-viewer',
  'blackboard-viewer',
])

const OFFICE_HIDDEN_MEDIA_TYPES = new Set<string>([
  'application/x-terminal',
  'application/x-dbx',
  'application/x-agent-graph',
  'application/x-git-diff',
  'application/x-git-worktrees',
  'application/x-diff',
  'application/x-blackboard',
])

// Stateful interactive viewers keep live connections/PTY buffers while open.
// Other clean (non-dirty) viewers reclaim DOM after staying hidden past the grace window.
const KEEP_ALIVE_HIDDEN_VIEWER_IDS = new Set<string>([
  'xterm-viewer',
  'browser-viewer',
  'sidechat-viewer',
  'web-ai-viewer',
])
const HIDDEN_TAB_UNMOUNT_GRACE_MS = 45_000

export async function saveSidecarFileContent(
  path: string | undefined,
  content: string,
  sessionId: string,
  connectionId?: string,
): Promise<boolean> {
  if (!path) return false
  try {
    await api.writeFile({
      path,
      content,
      session_id: sessionId,
      connection_id: connectionId,
    })
    return true
  } catch (err: unknown) {
    notifications.show({
      color: 'red',
      message: err instanceof Error ? err.message : '保存网络异常',
    })
    return false
  }
}

export interface SidecarArtifactPaneProps {
  ownerSessionKey: string
  tab: import('./sidecarStore').SidecarTab
  session?: Session
  isActive: boolean
  isDirty: boolean
  isOfficeMode: boolean
  surface: 'desktop' | 'mobile'
  viewerRegistryVersion: number
  extraToolbarActions?: ReactNode
  onSelectViewer: (tabId: string, viewerId: string) => void
  onDirtyChange: (tabId: string, dirty: boolean) => void
  onSaveContent: (path: string | undefined, content: string, sessionId: string, connectionId?: string) => Promise<boolean>
  onCloseTab: (tabId: string) => void
}

export const SidecarArtifactPane = memo(function SidecarArtifactPane({
  ownerSessionKey,
  tab,
  session,
  isActive,
  isDirty,
  isOfficeMode,
  surface,
  viewerRegistryVersion,
  extraToolbarActions,
  onSelectViewer,
  onDirtyChange,
  onSaveContent,
  onCloseTab,
}: SidecarArtifactPaneProps) {
  const artifact = tab.artifact!
  const explicitViewer =
    tab.viewerId && typeof artifactViewerRegistry.getEnabledViewerById === 'function'
      ? artifactViewerRegistry.getEnabledViewerById(tab.viewerId)
      : null
  const viewer = explicitViewer || artifactViewerRegistry.findViewer(artifact)
  const resolvedViewerId = viewer?.id || tab.viewerId || ''
  const keepMountedWhenHidden = isDirty || KEEP_ALIVE_HIDDEN_VIEWER_IDS.has(resolvedViewerId)

  // Never eagerly mount clean tabs that have not yet been activated; after a tab becomes
  // hidden (tab switch or sidecar collapse), keep it warm briefly for instant switching
  // and then reclaim its DOM nodes if it remains hidden and clean.
  const [mounted, setMounted] = useState(() => Boolean(isActive || isDirty))

  useEffect(() => {
    if (isActive || isDirty) {
      setMounted(true)
      return
    }
    if (!mounted || keepMountedWhenHidden) return
    const timer = window.setTimeout(() => {
      setMounted(false)
    }, HIDDEN_TAB_UNMOUNT_GRACE_MS)
    return () => window.clearTimeout(timer)
  }, [isActive, isDirty, keepMountedWhenHidden, mounted])

  const handleDirty = useCallback(
    (dirty: boolean) => onDirtyChange(tab.id, dirty),
    [onDirtyChange, tab.id],
  )
  const handleSave = useCallback(
    (content: string) => onSaveContent(artifact.path, content, artifact.sessionId, artifact.connectionId),
    [artifact.connectionId, artifact.path, artifact.sessionId, onSaveContent],
  )
  const handleClose = useCallback(() => onCloseTab(tab.id), [onCloseTab, tab.id])

  const quoteArtifactToComposer = useCallback(() => {
    const selected = typeof window !== 'undefined' ? window.getSelection()?.toString().trim() || '' : ''
    const refLabel = artifact.path || artifact.name
    const quotedSelection = selected
      ? isOfficeMode
        ? selected.slice(0, 1200).split('\n').map((line) => `> ${line}`).join('\n')
        : `\`\`\`\n${selected.slice(0, 1200)}\n\`\`\``
      : ''
    const text = selected
      ? `参考 ${artifact.name || refLabel}：\n${quotedSelection}\n`
      : `参考 \`${refLabel}\` `
    dispatchQuoteToComposer({
      agentId: session?.agent_id || artifact.agentId,
      sessionId: session?.id || artifact.sessionId,
      text,
    })
  }, [artifact.agentId, artifact.name, artifact.path, artifact.sessionId, isOfficeMode, session?.agent_id, session?.id])

  const toolbarAction = useMemo(() => {
    if (!viewer) return null
    const isPluginPanelArtifact =
      tab.viewerId === EXTERNAL_PLUGIN_PANEL_VIEWER_ID ||
      artifact.id.startsWith('ext:') ||
      Boolean(artifact.mediaType?.startsWith('application/x-astrorder-ext.'))
    const matchingViewers =
      isPluginPanelArtifact || typeof artifactViewerRegistry.findAllViewers !== 'function'
        ? []
        : artifactViewerRegistry.findAllViewers(artifact)
    const preferredExt =
      matchingViewers.length > 1 &&
      typeof artifactViewerRegistry.extractPreferredExtension === 'function'
        ? artifactViewerRegistry.extractPreferredExtension(artifact.name || artifact.path || '')
        : ''
    const savedDefaultViewerId =
      preferredExt &&
      typeof artifactViewerRegistry.getDefaultViewerIdForExtension === 'function'
        ? artifactViewerRegistry.getDefaultViewerIdForExtension(preferredExt)
        : null
    return (
      <Group gap={4} wrap="nowrap">
        {matchingViewers.length > 1 && (
          <Menu position="bottom-end" withinPortal shadow="md">
            <Menu.Target>
              <Tooltip label="打开方式 / 切换查看器">
                <ActionIcon
                  variant="subtle"
                  size="sm"
                  color="gray"
                  aria-label="打开方式"
                >
                  <IconArrowsExchange size={15} />
                </ActionIcon>
              </Tooltip>
            </Menu.Target>
            <Menu.Dropdown>
              <Menu.Label>打开方式</Menu.Label>
              {matchingViewers.map((candidate) => {
                const CandidateIcon = candidate.icon
                const selected = candidate.id === viewer.id
                const isSavedDefault = candidate.id === savedDefaultViewerId
                return (
                  <Menu.Item
                    key={candidate.id}
                    leftSection={<CandidateIcon size={14} />}
                    rightSection={selected ? <IconCheck size={13} /> : undefined}
                    onClick={() => onSelectViewer(tab.id, candidate.id)}
                  >
                    {candidate.title}
                    {isSavedDefault ? '（默认）' : ''}
                  </Menu.Item>
                )
              })}
              {preferredExt &&
                typeof artifactViewerRegistry.setDefaultViewerForExtension === 'function' && (
                  <>
                    <Menu.Divider />
                    {savedDefaultViewerId !== viewer.id && (
                      <Menu.Item
                        onClick={() => {
                          artifactViewerRegistry.setDefaultViewerForExtension(preferredExt, viewer.id)
                          notifications.show({
                            color: 'teal',
                            message: `已将「${viewer.title}」设为 ${preferredExt} 的默认打开方式`,
                          })
                        }}
                      >
                        始终用「{viewer.title}」打开 {preferredExt}
                      </Menu.Item>
                    )}
                    {savedDefaultViewerId && (
                      <Menu.Item
                        color="gray"
                        onClick={() => {
                          artifactViewerRegistry.setDefaultViewerForExtension(preferredExt, null)
                          notifications.show({
                            color: 'blue',
                            message: `已恢复 ${preferredExt} 的自动查看器选择`,
                          })
                        }}
                      >
                        恢复 {preferredExt} 自动选择
                      </Menu.Item>
                    )}
                  </>
                )}
            </Menu.Dropdown>
          </Menu>
        )}
        <Tooltip label="引用到输入框追问（选中片段可带代码引用）">
          <ActionIcon
            variant="subtle"
            size="sm"
            color="violet"
            aria-label="引用到输入框"
            onClick={quoteArtifactToComposer}
          >
            <IconQuote size={15} />
          </ActionIcon>
        </Tooltip>
        {!isPluginPanelArtifact && artifact.path && artifact.mediaType !== 'application/x-directory' && (
          <Tooltip label="在文件树中定位">
            <ActionIcon
              variant="subtle"
              size="sm"
              color="gray"
              aria-label="在文件树中定位"
              onClick={() => useSidecarStore.getState().revealFileInTree(
                artifact.sessionId,
                artifact.agentId,
                artifact.path!,
                session?.workspace || undefined,
                session?.project_name || session?.title,
                artifact.connectionId,
              )}
            >
              <IconFolderSearch size={16} />
            </ActionIcon>
          </Tooltip>
        )}
        {extraToolbarActions}
      </Group>
    )
  }, [
    artifact,
    extraToolbarActions,
    onSelectViewer,
    quoteArtifactToComposer,
    session?.project_name,
    session?.title,
    session?.workspace,
    tab.id,
    tab.viewerId,
    viewer,
    viewerRegistryVersion,
  ])

  if (!mounted) return null

  return (
    <div
      aria-hidden={!isActive}
      style={{ display: isActive ? 'block' : 'none', height: '100%', minHeight: 0 }}
    >
      {viewer ? (() => {
        const ViewerComponent = viewer.component
        const errorPluginId = viewer.pluginId || viewer.id || tab.viewerId || 'unknown-viewer'
        return (
          <PluginErrorBoundary
            pluginId={errorPluginId}
            pluginName={viewer.title}
            resetKey={`${ownerSessionKey}:${tab.id}:${viewer.id}:${viewerRegistryVersion}`}
          >
            <Suspense fallback={<ViewerLoadingState />}>
              <ViewerComponent
                artifact={artifact}
                session={session}
                isActive={isActive}
                surface={surface}
                toolbarAction={toolbarAction}
                onDirtyChange={handleDirty}
                onSave={handleSave}
                onClose={handleClose}
              />
            </Suspense>
          </PluginErrorBoundary>
        )
      })() : <div style={{ padding: 16 }}>暂无支持的查看器</div>}
    </div>
  )
})

function ViewerLoadingState() {
  return (
    <Center style={{ height: '100%', minHeight: 160 }} role="status" aria-label="正在加载预览器">
      <Loader size="sm" color="violet" />
    </Center>
  )
}

function isDevOnlySidecarTab(tab: {
  id?: string
  type?: string
  viewerId?: string
  artifact?: { id: string; mediaType?: string; metadata?: Record<string, unknown>; readUrl?: string }
}): boolean {
  if (tab.type !== 'artifact') return false
  if (tab.viewerId && OFFICE_HIDDEN_VIEWER_IDS.has(tab.viewerId)) return true
  if (tab.artifact?.mediaType && OFFICE_HIDDEN_MEDIA_TYPES.has(tab.artifact.mediaType)) return true
  if (tab.artifact) {
    const parsed = parsePluginPanelArtifact({
      id: tab.artifact.id,
      mediaType: tab.artifact.mediaType || '',
      metadata: tab.artifact.metadata,
      readUrl: tab.artifact.readUrl || '',
      name: '',
      kind: 'workspace_file',
      sessionId: '',
      agentId: '',
      writable: false,
    })
    const builtinMatch = extensionRegistry.findBuiltinPanel(
      parsed.pluginId || tab.viewerId,
      parsed.panelId,
      tab.artifact.mediaType,
    )
    if (builtinMatch) {
      const reg = extensionRegistry.getBuiltin(builtinMatch.pluginId)
      if (reg?.welcomeMenuItems?.some((item) => item.hideInOfficeMode)) return true
    }
    const pluginId = parsed.pluginId || (tab.viewerId && tab.viewerId !== EXTERNAL_PLUGIN_PANEL_VIEWER_ID ? tab.viewerId : null)
    if (pluginId) {
      const extPlugin = useExtensionStore.getState().getById(pluginId)
      if (extPlugin?.source === 'external' && extPlugin.category !== 'office') return true
    }
  }
  return false
}

interface SidecarHostProps {
  session: Session
  agent?: Agent
  commands: Command[]
  messages: Message[]
  approvals: Approval[]
  onApproval: (approval: Approval, action: 'approve' | 'cancel') => void
  onCloseSidecar: () => void
  surface?: 'desktop' | 'mobile'
  isVisible?: boolean
  immersive?: boolean
}

export function SidecarHost({
  session,
  agent,
  commands,
  messages,
  approvals,
  onApproval,
  onCloseSidecar,
  surface = 'desktop',
  isVisible = true,
  immersive = false,
}: SidecarHostProps) {
  const viewerRegistryVersion = useViewerRegistryVersion()
  const enabledPlugins = usePluginSettingsStore((s) => s.enabledPlugins)
  void enabledPlugins

  const tabs = useSidecarStore((state) => state.tabs)
  const mountedTabs = useSidecarStore((state) => state.mountedTabs)
  const activeSessionKey = useSidecarStore((state) => state.activeSessionKey)
  const activeTabId = useSidecarStore((state) => state.activeTabId)
  const dirtyTabs = useSidecarStore((state) => state.dirtyTabs)
  const setActiveTabId = useSidecarStore((state) => state.setActiveTabId)
  const setTabViewer = useSidecarStore((state) => state.setTabViewer)
  const closeTab = useSidecarStore((state) => state.closeTab)
  const setTabDirty = useSidecarStore((state) => state.setTabDirty)
  const hasDatabaseTool = useHasDatabaseTool()
  const fileTreeEnabled = usePluginSettingsStore((s) => s.isPluginEnabled(FILETREE_VIEWER_PLUGIN_ID))
  const terminalEnabled = usePluginSettingsStore((s) => s.isPluginEnabled(XTERM_VIEWER_PLUGIN_ID))
  const browserEnabled = usePluginSettingsStore((s) => s.isPluginEnabled(BROWSER_VIEWER_PLUGIN_ID))
  const sideChatEnabled = usePluginSettingsStore((s) => s.isPluginEnabled(SIDECHAT_VIEWER_PLUGIN_ID))
  const agentGraphEnabled = usePluginSettingsStore((s) => s.isPluginEnabled(AGENT_GRAPH_VIEWER_PLUGIN_ID))
  const blackboardEnabled = usePluginSettingsStore((s) => s.isPluginEnabled(BLACKBOARD_VIEWER_PLUGIN_ID))
  const memoryEnabled = usePluginSettingsStore((s) => s.isPluginEnabled(MEMORY_VIEWER_PLUGIN_ID))
  const worktreeEnabled = usePluginSettingsStore((s) => s.isPluginEnabled(WORKFLOW_GIT_WORKTREE_PLUGIN_ID))
  const digestEnabled = usePluginSettingsStore((s) => s.isPluginEnabled(WORKSPACE_DIGEST_PLUGIN_ID))
  const meetingsEnabled = usePluginSettingsStore((s) => s.isPluginEnabled(WORKSPACE_MEETINGS_PLUGIN_ID))
  const isOfficeMode = useIsOfficeExperience(session)
  const welcomeExtensionItems = useWelcomeMenuExtensions(session, isOfficeMode)
  const {
    layout: tabLayout,
    toggleLayout: toggleTabLayout,
    collapsed: verticalTabsCollapsed,
    toggleCollapsed: toggleVerticalTabsCollapsed,
  } = useSidecarTabLayout('docked')

  const visibleTabs = isOfficeMode ? tabs.filter((t) => !isDevOnlySidecarTab(t)) : tabs
  const activeTab = visibleTabs.find((t) => t.id === activeTabId)
  const isVerticalTabs = surface === 'desktop' && !immersive && visibleTabs.length > 0 && tabLayout === 'left'
  const currentSessionKey = `${session.agent_id}:${session.id}`
  // Stabilize session identity across volatile status/updated_at updates so chat streaming
  // does not re-render heavy sidecar viewers on every WS event.
  const stableSessionRef = useRef<Session>(session)
  const stableSession = useMemo<Session>(() => {
    const prev = stableSessionRef.current
    if (
      prev.id === session.id &&
      prev.agent_id === session.agent_id &&
      prev.title === session.title &&
      prev.workspace === session.workspace &&
      prev.connection_id === session.connection_id &&
      prev.control_state === session.control_state &&
      prev.project_id === session.project_id &&
      prev.project_name === session.project_name &&
      prev.worktree_root_workspace === session.worktree_root_workspace &&
      prev.worktree_branch === session.worktree_branch
    ) {
      return prev
    }
    stableSessionRef.current = session
    return session
  }, [session])
  useEffect(() => {
    if (activeSessionKey === currentSessionKey && session.workspace) {
      useSidecarStore.getState().syncFileTreeWorkspace(
        session.id, session.workspace, session.project_name || session.title,
      )
    }
  }, [activeSessionKey, currentSessionKey, session.id, session.workspace, session.project_name, session.title])
  const tabsOwnerKey = activeSessionKey || currentSessionKey
  const retainedTabs = [
    ...visibleTabs.map((tab) => [tabsOwnerKey, tab] as const),
    ...Object.entries(mountedTabs).flatMap(([ownerSessionKey, ownerTabs]) =>
      ownerSessionKey === tabsOwnerKey
        ? []
        : ownerTabs
            .filter((tab) => dirtyTabs[tab.id] && (!isOfficeMode || !isDevOnlySidecarTab(tab)))
            .map((tab) => [ownerSessionKey, tab] as const),
    ),
  ]

  const handleOpenFileTree = () => {
    if (!session.workspace) {
      notifications.show({ color: 'yellow', message: '该会话没有可确认的工作区目录。' })
      return
    }
    useSidecarStore
      .getState()
      .openFileTree(
        session.id,
        session.agent_id,
        session.workspace || undefined,
        session.project_name || session.title,
        session.connection_id || undefined,
      )
  }

  const handleOpenTerminal = () => {
    useSidecarStore
      .getState()
      .openTerminal(
        session.id,
        session.agent_id,
        session.project_name || session.title,
        session.connection_id || undefined,
      )
  }

  const handleOpenBrowser = () => {
    useSidecarStore
      .getState()
      .openBrowser(session.id, session.agent_id, undefined, session.connection_id || undefined)
  }

  const handleOpenDatabase = () => {
    openDatabaseWorkbench(session.id, session.agent_id, session.connection_id || undefined)
  }

  const handleOpenSideChat = () => {
    useSidecarStore
      .getState()
      .openSideChat(session.id, session.agent_id, displaySessionTitle(session), session.connection_id || undefined)
  }

  const handleOpenWebAI = () => {
    useSidecarStore
      .getState()
      .openWebAI(session.id, session.agent_id, undefined, session.connection_id || undefined)
  }

  const handleOpenBlackboard = () => {
    useSidecarStore.getState().openBlackboard(session.id, session.agent_id, session.connection_id || undefined)
  }

  const handleOpenMemory = () => {
    useSidecarStore.getState().openMemory(session.id)
  }

  const handleOpenWorktrees = () => {
    if (!session.workspace) {
      notifications.show({ color: 'yellow', message: '该会话没有可确认的工作区目录。' })
      return
    }
    useSidecarStore.getState().openWorktrees(
      session.id,
      session.agent_id,
      session.worktree_root_workspace || session.workspace || undefined,
      session.connection_id || undefined,
    )
  }

  useEffect(() => {
    const onOpenPluginPanel = (event: Event) => {
      const detail = (event as CustomEvent<OpenPluginPanelEventDetail>).detail
      if (!detail?.pluginId || !detail?.panelId) return
      if (detail.session && (detail.session.id !== session.id || detail.session.agent_id !== session.agent_id)) {
        return
      }
      const targetSession = detail.session || session
      const builtinPanel = extensionRegistry.findBuiltinPanel(detail.pluginId, detail.panelId, detail.mediaType)
      const extPlugin = useExtensionStore.getState().getById(detail.pluginId)
      const extPanel = extPlugin?.contributes?.sidecar_panels?.find(
        (panel) => panel.id === detail.panelId || (detail.mediaType && panel.media_type === detail.mediaType),
      )
      useSidecarStore.getState().openPluginPanel(detail.pluginId, detail.panelId, {
        title: detail.title || builtinPanel?.panel.title || extPanel?.title || extPlugin?.name || detail.panelId,
        mediaType: detail.mediaType || builtinPanel?.panel.mediaType || extPanel?.media_type,
        viewerId: builtinPanel ? detail.pluginId : EXTERNAL_PLUGIN_PANEL_VIEWER_ID,
        sessionId: targetSession.id,
        agentId: targetSession.agent_id,
        workspacePath: targetSession.workspace || undefined,
        connectionId: targetSession.connection_id || undefined,
        params: detail.params,
      })
    }
    const onInsertComposer = (event: Event) => {
      if (!isVisible) return
      const detail = (event as CustomEvent<{ text?: string }>).detail
      if (!detail?.text) return
      dispatchQuoteToComposer({ agentId: session.agent_id, sessionId: session.id, text: detail.text })
    }
    window.addEventListener('astrorder:open-plugin-panel', onOpenPluginPanel)
    window.addEventListener('astrorder:insert-composer', onInsertComposer)
    return () => {
      window.removeEventListener('astrorder:open-plugin-panel', onOpenPluginPanel)
      window.removeEventListener('astrorder:insert-composer', onInsertComposer)
    }
  }, [isVisible, session])

  const handleOpenAgentGraph = () => {
    useSidecarStore
      .getState()
      .openAgentGraph(session.id, session.agent_id, displaySessionTitle(session), session.connection_id || undefined)
  }

  const handleSaveContent = useCallback(saveSidecarFileContent, [])

  const handlePopoutTab = useCallback(async (tabId: string) => {
    const targetTab = visibleTabs.find((tab) => tab.id === tabId)
    if (!targetTab) return
    const result = await openSidecarTabInPopout(targetTab, {
      session: stableSession,
    })
    if (result === 'fallback') {
      notifications.show({
        color: 'yellow',
        message: '未能弹出新窗口，请检查浏览器是否拦截了弹窗',
      })
      return
    }
    if (dirtyTabs[tabId]) {
      notifications.show({
        color: 'blue',
        message: '已在新窗口打开，当前标签页保留未保存修改',
      })
      return
    }
    const closingLastTab = visibleTabs.length <= 1
    closeTab(tabId)
    if (closingLastTab && surface === 'desktop') {
      onCloseSidecar()
    }
  }, [closeTab, dirtyTabs, onCloseSidecar, stableSession, surface, visibleTabs])

  return (
    <aside
      className={`${surface === 'mobile' ? 'mobile-sidecar' : 'desktop-sidecar'}${immersive ? ' is-immersive' : ''}${isVerticalTabs ? ' is-vertical-tabs' : ''}`}
      style={{
        display: 'flex',
        flexDirection: isVerticalTabs ? 'row' : 'column',
        height: '100%',
        minWidth: 0,
        background: 'var(--astr-surface)',
      }}
    >
      {!immersive && (
        <SidecarHeader
          tabs={visibleTabs}
          activeId={activeTab ? activeTab.id : ''}
          dirtyTabs={dirtyTabs}
          orientation={isVerticalTabs ? 'vertical' : 'horizontal'}
          collapsed={verticalTabsCollapsed}
          onToggleLayout={surface === 'desktop' ? toggleTabLayout : undefined}
          onToggleCollapsed={surface === 'desktop' ? toggleVerticalTabsCollapsed : undefined}
          onSelect={setActiveTabId}
          onCloseTab={closeTab}
          onPopoutTab={surface === 'desktop' ? (tabId) => { void handlePopoutTab(tabId) } : undefined}
          onNewPanel={() => setActiveTabId('')}
          onClose={surface === 'desktop' ? onCloseSidecar : undefined}
          extraAction={
            surface === 'desktop' && activeTab?.type === 'artifact' && activeTab.artifact && isShareableArtifact(activeTab.artifact) ? (
              <ChannelShareButton
                className="sidecar-header-action"
                iconSize={15}
                tooltip="发送当前文件到微信 / 钉钉 / Telegram"
                ariaLabel="发送当前文件到微信 / 钉钉 / Telegram"
                getPayload={() =>
                  activeTab.artifact ? payloadFromArtifact(activeTab.artifact, stableSession) : null
                }
              />
            ) : undefined
          }
        />
      )}

      <div style={{ flex: 1, minHeight: 0, minWidth: 0, overflow: 'auto', position: 'relative' }}>
        {/* 没有活动 Tab 时显示操作菜单；已打开的插件保持挂载，仅切换可见性。 */}
        {!activeTab && (
          <SidecarWelcomeMenu
            session={session}
            isOfficeMode={isOfficeMode}
            onOpenFileTree={fileTreeEnabled ? handleOpenFileTree : undefined}
            onOpenTerminal={!isOfficeMode && terminalEnabled ? handleOpenTerminal : undefined}
            onOpenBrowser={browserEnabled ? handleOpenBrowser : undefined}
            onOpenWebAI={handleOpenWebAI}
            onOpenDatabase={!isOfficeMode && hasDatabaseTool ? handleOpenDatabase : undefined}
            onOpenSideChat={sideChatEnabled ? handleOpenSideChat : undefined}
            onOpenAgentGraph={!isOfficeMode && agentGraphEnabled ? handleOpenAgentGraph : undefined}
            onOpenBlackboard={!isOfficeMode && blackboardEnabled ? handleOpenBlackboard : undefined}
            onOpenMemory={memoryEnabled ? handleOpenMemory : undefined}
            onOpenWorktrees={!isOfficeMode && worktreeEnabled && session.workspace ? handleOpenWorktrees : undefined}
            extraItems={welcomeExtensionItems}
            onOpenDigest={isOfficeMode && digestEnabled ? () => window.dispatchEvent(new CustomEvent('astrorder:navigate', { detail: { to: '/digest' } })) : undefined}
            onOpenMeetings={isOfficeMode && meetingsEnabled ? () => window.dispatchEvent(new CustomEvent('astrorder:navigate', { detail: { to: '/meetings' } })) : undefined}
          />
        )}
        {isVisible && activeTab?.type === 'details' && (
          <div className="sidecar-session-details">
            <SessionDetails
              session={session}
              agent={agent}
              commands={commands}
              messages={messages}
              approvals={approvals}
              onApproval={onApproval}
            />
          </div>
        )}
        {retainedTabs.filter(([, tab]) => tab.type === 'artifact' && tab.artifact).map(([ownerSessionKey, tab]) => {
          const isActive = isVisible && ownerSessionKey === currentSessionKey && tab.id === activeTabId
          return (
            <SidecarArtifactPane
              key={`${ownerSessionKey}:${tab.id}`}
              ownerSessionKey={ownerSessionKey}
              tab={tab}
              session={ownerSessionKey === currentSessionKey ? stableSession : undefined}
              isActive={isActive}
              isDirty={Boolean(dirtyTabs[tab.id])}
              isOfficeMode={isOfficeMode}
              surface={surface}
              viewerRegistryVersion={viewerRegistryVersion}
              onSelectViewer={setTabViewer}
              onDirtyChange={setTabDirty}
              onSaveContent={handleSaveContent}
              onCloseTab={closeTab}
            />
          )
        })}
      </div>
    </aside>
  )
}
