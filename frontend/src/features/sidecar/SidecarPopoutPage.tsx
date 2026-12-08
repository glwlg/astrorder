import { useCallback, useEffect, useMemo, useRef, useState } from 'react'
import { ActionIcon, Button, Group, Text, Tooltip } from '@mantine/core'
import { notifications } from '@mantine/notifications'
import { useQueryClient } from '@tanstack/react-query'
import { IconArrowUpRight, IconFileAlert } from '@tabler/icons-react'
import { useLocation, useNavigate } from 'react-router-dom'
import { useShallow } from 'zustand/react/shallow'
import { ApiError, api } from '../../api/client'
import { ChannelShareButton } from '../../components/ChannelShareMenu'
import { newCommandId, scopeKey } from '../../domain/semantics'
import type { Approval, Command, Session } from '../../domain/types'
import { useSessionResources } from '../../hooks/useAstrorderData'
import {
  selectApprovals,
  selectCommands,
  useAstrorderStore,
} from '../../state/store'
import { SessionDetails } from '../chat/SessionDetails'
import { SidecarBlackboardPanel } from '../chat/SidecarBlackboardPanel'
import { extensionRegistry } from '../extensions/extensionRegistry'
import { useExtensionStore } from '../extensions/extensionStore'
import {
  EXTERNAL_PLUGIN_PANEL_VIEWER_ID,
  type OpenPluginPanelEventDetail,
} from '../extensions/types'
import { isShareableArtifact, payloadFromArtifact } from '../imShare/channelShare'
import { useIsOfficeExperience } from '../office/appProfile'
import { usePluginSettingsStore } from '../plugins/pluginSettingsStore'
import { useViewerRegistryVersion } from './registry'
import { SidecarHeader } from './SidecarHeader'
import { SidecarArtifactPane, saveSidecarFileContent } from './SidecarHost'
import { useSidecarTabLayout } from './sidecarTabLayout'
import { useSidecarStore, type SidecarTab } from './sidecarStore'
import {
  POPOUT_LOAD_EVENT,
  POPOUT_TITLE_EVENT,
  SHARED_POPOUT_CHANNEL,
  extractPopoutTokenFromPath,
  loadPopoutPayload,
  openSidecarTabInPopout,
  resolvePopoutWindowTitle,
  type PopoutGroupContext,
  type PopoutPayload,
  type PopoutSessionSnapshot,
  type SharedPopoutChannelMessage,
} from './popoutWindow'
import './SidecarPopoutPage.css'

const NO_COMMANDS: Command[] = []
const NO_APPROVALS: Approval[] = []

function closeCurrentPopoutWindow(navigate: (to: string) => void): void {
  const desktop = (
    window as unknown as {
      astrorderDesktop?: { close?: () => Promise<void> | void }
    }
  ).astrorderDesktop
  if (desktop?.close) {
    void Promise.resolve(desktop.close()).catch(() => {})
    return
  }
  if (typeof window !== 'undefined' && typeof window.close === 'function') {
    window.close()
  }
  navigate('/chat')
}

function focusMainWindow(path: string, navigate: (to: string) => void): void {
  const desktop = (
    window as unknown as {
      astrorderDesktop?: { focusMain?: (target?: string) => Promise<void> | void }
    }
  ).astrorderDesktop
  if (desktop?.focusMain) {
    void Promise.resolve(desktop.focusMain(path)).catch(() => {})
    return
  }
  navigate(path || '/chat')
}

function buildFallbackSession(snapshot: PopoutSessionSnapshot | null, tab?: SidecarTab): Session | undefined {
  if (snapshot?.id && snapshot?.agent_id) {
    return {
      id: snapshot.id,
      agent_id: snapshot.agent_id,
      title: snapshot.title || snapshot.project_name || snapshot.id,
      workspace: snapshot.workspace ?? null,
      connection_id: snapshot.connection_id ?? undefined,
      project_id: snapshot.project_id ?? undefined,
      project_name: snapshot.project_name ?? undefined,
      worktree_root_workspace: snapshot.worktree_root_workspace ?? undefined,
      worktree_branch: snapshot.worktree_branch ?? undefined,
      status: snapshot.status || 'idle',
      control_state: snapshot.control_state,
      updated_at: snapshot.updated_at || new Date().toISOString(),
    }
  }
  const artifact = tab?.artifact
  if (artifact?.sessionId && artifact?.agentId) {
    return {
      id: artifact.sessionId,
      agent_id: artifact.agentId,
      title: artifact.name || artifact.sessionId,
      workspace: null,
      connection_id: artifact.connectionId,
      status: 'idle',
      updated_at: new Date().toISOString(),
    }
  }
  return undefined
}

export function SidecarPopoutPage() {
  const location = useLocation()
  const navigate = useNavigate()
  const queryClient = useQueryClient()
  const viewerRegistryVersion = useViewerRegistryVersion()
  const enabledPlugins = usePluginSettingsStore((s) => s.enabledPlugins)
  void enabledPlugins

  const sessionsMap = useAstrorderStore((s) => s.sessions)
  const agents = useAstrorderStore((s) => s.agents)

  const initialToken = useMemo(
    () => new URLSearchParams(location.search).get('id'),
    [location.search],
  )
  const isDetachedWindow = useMemo(
    () => new URLSearchParams(location.search).get('detached') === '1',
    [location.search],
  )
  const initialPayload = useMemo(() => loadPopoutPayload(initialToken), [initialToken])

  const [tabs, setTabs] = useState<SidecarTab[]>(() =>
    initialPayload ? [initialPayload.tab] : [],
  )
  const [activeTabId, setActiveTabId] = useState<string>(() =>
    initialPayload ? initialPayload.tab.id : '',
  )
  const [dirtyTabs, setDirtyTabs] = useState<Record<string, boolean>>({})
  const [sessionByTabId, setSessionByTabId] = useState<Record<string, PopoutSessionSnapshot>>(() =>
    initialPayload?.session ? { [initialPayload.tab.id]: initialPayload.session } : {},
  )
  const [groupContextByTabId, setGroupContextByTabId] = useState<Record<string, PopoutGroupContext>>(() =>
    initialPayload?.groupContext ? { [initialPayload.tab.id]: initialPayload.groupContext } : {},
  )
  const {
    layout: tabLayout,
    toggleLayout: toggleTabLayout,
    collapsed: verticalTabsCollapsed,
    toggleCollapsed: toggleVerticalTabsCollapsed,
  } = useSidecarTabLayout('popout')

  const applyLoadedPayload = useCallback((payload: PopoutPayload | null) => {
    if (!payload) return
    setTabs((prev) => {
      const idx = prev.findIndex((item) => item.id === payload.tab.id)
      if (idx >= 0) {
        return prev.map((item, i) => (i === idx ? payload.tab : item))
      }
      return [...prev, payload.tab]
    })
    setActiveTabId(payload.tab.id)
    if (payload.session) {
      setSessionByTabId((prev) => ({ ...prev, [payload.tab.id]: payload.session! }))
    }
    if (payload.groupContext) {
      setGroupContextByTabId((prev) => ({ ...prev, [payload.tab.id]: payload.groupContext! }))
    }
  }, [])

  const lastAppliedTokenRef = useRef<string | null>(initialToken)
  useEffect(() => {
    if (!initialToken || initialToken === lastAppliedTokenRef.current) return
    lastAppliedTokenRef.current = initialToken
    applyLoadedPayload(loadPopoutPayload(initialToken))
  }, [applyLoadedPayload, initialToken])

  useEffect(() => {
    const onPopoutLoad = (event: Event) => {
      const detail = (event as CustomEvent<{ path?: string; title?: string }>).detail
      if (!detail?.path) return
      const token = extractPopoutTokenFromPath(detail.path)
      if (!token) return
      lastAppliedTokenRef.current = token
      applyLoadedPayload(loadPopoutPayload(token))
    }
    window.addEventListener(POPOUT_LOAD_EVENT, onPopoutLoad)
    return () => window.removeEventListener(POPOUT_LOAD_EVENT, onPopoutLoad)
  }, [applyLoadedPayload])

  useEffect(() => {
    if (isDetachedWindow || typeof BroadcastChannel === 'undefined') return
    let channel: BroadcastChannel
    try {
      channel = new BroadcastChannel(SHARED_POPOUT_CHANNEL)
    } catch {
      return
    }
    const onMessage = (event: MessageEvent<SharedPopoutChannelMessage>) => {
      if (event.data?.type !== 'open' || !event.data.token) return
      const loaded = loadPopoutPayload(event.data.token)
      if (!loaded) return
      lastAppliedTokenRef.current = event.data.token
      applyLoadedPayload(loaded)
      const ack: SharedPopoutChannelMessage = { type: 'ack', token: event.data.token }
      channel.postMessage(ack)
      try {
        window.focus()
      } catch {
        // Ignore browser focus restrictions.
      }
    }
    channel.addEventListener('message', onMessage)
    return () => {
      channel.removeEventListener('message', onMessage)
      channel.close()
    }
  }, [applyLoadedPayload, isDetachedWindow])

  const openLocalTab = useCallback((incoming: SidecarTab) => {
    setTabs((prev) => {
      const idx = prev.findIndex((item) => item.id === incoming.id)
      if (idx >= 0) {
        return prev.map((item, i) => (i === idx ? incoming : item))
      }
      return [...prev, incoming]
    })
    setActiveTabId(incoming.id)
  }, [])

  // Intercept any nested file/panel open triggered inside this popped-out window
  // (e.g. clicking a file in a popped-out FileTree, GitDiff, or Markdown link)
  // so it stays scoped inside this window instead of leaking to the main window.
  useEffect(() => {
    const handler = (tab: SidecarTab) => {
      openLocalTab(tab)
    }
    useSidecarStore.getState().setPopoutHandler(handler)
    return () => {
      if (useSidecarStore.getState().popoutHandler === handler) {
        useSidecarStore.getState().setPopoutHandler(null)
      }
    }
  }, [openLocalTab])

  const activeTab = useMemo(
    () => tabs.find((tab) => tab.id === activeTabId) || tabs[0] || null,
    [activeTabId, tabs],
  )

  const resolveTabSession = useCallback(
    (tab?: SidecarTab | null): Session | undefined => {
      if (!tab) return undefined
      const snap = sessionByTabId[tab.id] || Object.values(sessionByTabId)[0] || null
      const targetAgentId = tab.artifact?.agentId || snap?.agent_id
      const targetSessionId = tab.artifact?.sessionId || snap?.id
      if (targetAgentId && targetSessionId) {
        const live = sessionsMap[scopeKey(targetAgentId, targetSessionId)]
        if (live) return live
      }
      if (snap?.agent_id && snap?.id) {
        const liveSnapshot = sessionsMap[scopeKey(snap.agent_id, snap.id)]
        if (liveSnapshot) return liveSnapshot
      }
      return buildFallbackSession(snap, tab)
    },
    [sessionByTabId, sessionsMap],
  )

  const resolvedSession = useMemo<Session | undefined>(
    () => resolveTabSession(activeTab),
    [activeTab, resolveTabSession],
  )

  const isOfficeMode = useIsOfficeExperience(resolvedSession ?? null)
  const resolvedAgent = resolvedSession ? agents[resolvedSession.agent_id] : undefined

  useEffect(() => {
    const onNavigate = (event: Event) => {
      const to = (event as CustomEvent<{ to?: string }>).detail?.to
      if (typeof to === 'string' && to.startsWith('/') && !to.startsWith('//')) {
        focusMainWindow(to, navigate)
      }
    }
    const onOpenPluginPanel = (event: Event) => {
      const detail = (event as CustomEvent<OpenPluginPanelEventDetail>).detail
      if (!detail?.pluginId || !detail?.panelId) return
      const targetSession = detail.session || resolvedSession
      const builtinPanel = extensionRegistry.findBuiltinPanel(detail.pluginId, detail.panelId, detail.mediaType)
      const extPlugin = useExtensionStore.getState().getById(detail.pluginId)
      const extPanel = extPlugin?.contributes?.sidecar_panels?.find(
        (panel) => panel.id === detail.panelId || (detail.mediaType && panel.media_type === detail.mediaType),
      )
      useSidecarStore.getState().openPluginPanel(detail.pluginId, detail.panelId, {
        title: detail.title || builtinPanel?.panel.title || extPanel?.title || extPlugin?.name || detail.panelId,
        mediaType: detail.mediaType || builtinPanel?.panel.mediaType || extPanel?.media_type,
        viewerId: builtinPanel ? detail.pluginId : EXTERNAL_PLUGIN_PANEL_VIEWER_ID,
        sessionId: targetSession?.id || 'global',
        agentId: targetSession?.agent_id || '',
        workspacePath: targetSession?.workspace || undefined,
        connectionId: targetSession?.connection_id || undefined,
        params: detail.params,
      })
    }
    window.addEventListener('astrorder:navigate', onNavigate)
    window.addEventListener('astrorder:open-plugin-panel', onOpenPluginPanel)
    return () => {
      window.removeEventListener('astrorder:navigate', onNavigate)
      window.removeEventListener('astrorder:open-plugin-panel', onOpenPluginPanel)
    }
  }, [navigate, resolvedSession])

  useEffect(() => {
    const title = activeTab ? resolvePopoutWindowTitle(activeTab) : '独立窗口'
    document.title = `${title} · 星序`
    window.dispatchEvent(new CustomEvent(POPOUT_TITLE_EVENT, { detail: { title } }))
  }, [activeTab])

  const isDetailsActive = activeTab?.type === 'details' && Boolean(resolvedSession)
  const detailsResources = useSessionResources(isDetailsActive ? (resolvedSession ?? null) : null, isDetailsActive)
  const detailsCommands = useAstrorderStore(
    useShallow((state) =>
      isDetailsActive && resolvedSession
        ? selectCommands(state, resolvedSession.agent_id, resolvedSession.id)
        : NO_COMMANDS,
    ),
  )
  const detailsApprovals = useAstrorderStore(
    useShallow((state) =>
      isDetailsActive && resolvedSession
        ? selectApprovals(state, resolvedSession.agent_id, resolvedSession.id)
        : NO_APPROVALS,
    ),
  )

  const handleApproval = useCallback(
    async (approval: Approval, action: 'approve' | 'cancel') => {
      if (!resolvedSession) return
      const id = newCommandId()
      try {
        const result = await api.createCommand({
          id,
          agent_id: resolvedSession.agent_id,
          session_id: resolvedSession.id,
          action,
          text: '',
          attachment_ids: [],
          target_id: approval.target_id || approval.id,
        })
        useAstrorderStore.getState().mergeCommands([result])
        await queryClient.invalidateQueries({
          queryKey: ['astrorder', 'commands', resolvedSession.agent_id, resolvedSession.id],
        })
      } catch (err) {
        const msg = err instanceof ApiError ? err.detail : err instanceof Error ? err.message : '操作失败'
        notifications.show({ color: 'red', message: msg })
      }
    },
    [queryClient, resolvedSession],
  )

  const handleCloseTab = useCallback(
    (tabId: string) => {
      setTabs((prev) => {
        const next = prev.filter((item) => item.id !== tabId)
        if (next.length === 0) {
          closeCurrentPopoutWindow(navigate)
          return []
        }
        if (activeTabId === tabId) {
          const closedIdx = prev.findIndex((item) => item.id === tabId)
          const fallback = prev[closedIdx - 1] || prev[closedIdx + 1]
          setActiveTabId(fallback ? fallback.id : next[0].id)
        }
        return next
      })
      setDirtyTabs((prev) => {
        if (!(tabId in prev)) return prev
        const next = { ...prev }
        delete next[tabId]
        return next
      })
    },
    [activeTabId, navigate],
  )

  const handleCloseOtherTabs = useCallback((keepId: string) => {
    setTabs((prev) => prev.filter((item) => item.id === keepId || !item.closable))
    setActiveTabId(keepId)
  }, [])

  const handleCloseTabsBefore = useCallback((targetId: string) => {
    setTabs((prev) => {
      const idx = prev.findIndex((item) => item.id === targetId)
      if (idx <= 0) return prev
      const next = prev.filter((item, i) => i >= idx || !item.closable)
      if (!next.some((item) => item.id === activeTabId)) {
        setActiveTabId(targetId)
      }
      return next
    })
  }, [activeTabId])

  const handleCloseTabsAfter = useCallback((targetId: string) => {
    setTabs((prev) => {
      const idx = prev.findIndex((item) => item.id === targetId)
      if (idx < 0 || idx >= prev.length - 1) return prev
      const next = prev.filter((item, i) => i <= idx || !item.closable)
      if (!next.some((item) => item.id === activeTabId)) {
        setActiveTabId(targetId)
      }
      return next
    })
  }, [activeTabId])

  const handleCloseAllTabs = useCallback(() => {
    setTabs((prev) => {
      const next = prev.filter((item) => !item.closable)
      if (next.length === 0) {
        closeCurrentPopoutWindow(navigate)
        return []
      }
      setActiveTabId(next[0].id)
      return next
    })
    setDirtyTabs({})
  }, [navigate])

  const handleSelectViewer = useCallback((tabId: string, viewerId: string) => {
    setTabs((prev) => prev.map((item) => (item.id === tabId ? { ...item, viewerId } : item)))
  }, [])

  const handleDirtyChange = useCallback((tabId: string, dirty: boolean) => {
    setDirtyTabs((prev) => (prev[tabId] === dirty ? prev : { ...prev, [tabId]: dirty }))
  }, [])

  const handlePopoutChildTab = useCallback(
    async (tabId: string) => {
      const target = tabs.find((item) => item.id === tabId)
      if (!target) return
      const tabSession = resolveTabSession(target) ?? sessionByTabId[tabId] ?? null
      const tabGroup = groupContextByTabId[tabId] ?? null
      const result = await openSidecarTabInPopout(target, {
        session: tabSession,
        groupContext: tabGroup,
        windowKey: `detach:${target.id}:${Date.now().toString(36)}`,
      })
      if (result === 'fallback') {
        notifications.show({
          color: 'yellow',
          message: '未能弹出新窗口，请检查浏览器是否拦截了弹窗',
        })
        return
      }
      if (!dirtyTabs[tabId] && tabs.length > 1) {
        handleCloseTab(tabId)
      }
    },
    [dirtyTabs, groupContextByTabId, handleCloseTab, resolveTabSession, sessionByTabId, tabs],
  )

  const handleSaveContent = useCallback(saveSidecarFileContent, [])

  const handleRevealSessionInMain = useCallback(() => {
    if (resolvedSession) {
      focusMainWindow(
        `/chat/${encodeURIComponent(resolvedSession.id)}?agent_id=${encodeURIComponent(resolvedSession.agent_id)}`,
        navigate,
      )
      return
    }
    focusMainWindow('/chat', navigate)
  }, [navigate, resolvedSession])

  const ownerKey = resolvedSession
    ? `popout:${resolvedSession.agent_id}:${resolvedSession.id}`
    : 'popout:standalone'

  if (!activeTab) {
    return (
      <div className="route-page sidecar-popout-window" role="main" aria-label="独立窗口">
        <div className="sidecar-popout-body">
          <div className="sidecar-popout-empty">
            <IconFileAlert size={36} stroke={1.5} />
            <Text size="sm" fw={500}>未找到要打开的文档或面板内容</Text>
            <Group gap="xs">
              <Button variant="light" size="xs" onClick={handleRevealSessionInMain}>
                返回主窗口
              </Button>
              <Button variant="subtle" color="gray" size="xs" onClick={() => closeCurrentPopoutWindow(navigate)}>
                关闭窗口
              </Button>
            </Group>
          </div>
        </div>
      </div>
    )
  }

  const activeGroupBlackboardNamespace =
    activeTab.type === 'artifact' && activeTab.id.startsWith('blackboard:group:')
      ? activeTab.id.replace(/^blackboard:/, '')
      : null

  const showHeaderTabs = tabs.length > 1
  const isVerticalTabs = showHeaderTabs && tabLayout === 'left'
  const showSingleChromeBar = !showHeaderTabs && (activeTab.type === 'details' || Boolean(activeGroupBlackboardNamespace))

  const shareAction =
    activeTab.type === 'artifact' && activeTab.artifact && isShareableArtifact(activeTab.artifact) ? (
      <ChannelShareButton
        className={showHeaderTabs ? 'sidecar-header-action' : undefined}
        iconSize={15}
        tooltip="发送当前文件到微信 / 钉钉 / Telegram"
        ariaLabel="发送当前文件到微信 / 钉钉 / Telegram"
        getPayload={() =>
          activeTab.artifact ? payloadFromArtifact(activeTab.artifact, resolvedSession) : null
        }
      />
    ) : undefined

  return (
    <div
      className={`route-page sidecar-popout-window${isVerticalTabs ? ' is-vertical-tabs' : ''}`}
      role="main"
      aria-label={resolvePopoutWindowTitle(activeTab)}
      data-testid="sidecar-popout-page"
    >
      {showHeaderTabs && (
        <SidecarHeader
          tabs={tabs}
          activeId={activeTab.id}
          dirtyTabs={dirtyTabs}
          orientation={isVerticalTabs ? 'vertical' : 'horizontal'}
          collapsed={verticalTabsCollapsed}
          onToggleLayout={toggleTabLayout}
          onToggleCollapsed={toggleVerticalTabsCollapsed}
          onSelect={setActiveTabId}
          onCloseTab={handleCloseTab}
          onCloseOtherTabs={handleCloseOtherTabs}
          onCloseTabsBefore={handleCloseTabsBefore}
          onCloseTabsAfter={handleCloseTabsAfter}
          onCloseAllTabs={handleCloseAllTabs}
          onPopoutTab={(tabId) => { void handlePopoutChildTab(tabId) }}
          extraAction={shareAction}
        />
      )}

      {showSingleChromeBar && (
        <div className="sidecar-popout-single-bar">
          <span className="sidecar-popout-single-title">{resolvePopoutWindowTitle(activeTab)}</span>
          {resolvedSession && (
            <Tooltip label="在主窗口定位所属会话">
              <ActionIcon
                variant="subtle"
                size="sm"
                color="gray"
                aria-label="在主窗口定位所属会话"
                onClick={handleRevealSessionInMain}
              >
                <IconArrowUpRight size={15} />
              </ActionIcon>
            </Tooltip>
          )}
        </div>
      )}

      <div className="sidecar-popout-body">
        {activeTab.type === 'details' && resolvedSession && (
          <div className="sidecar-session-details">
            <SessionDetails
              session={resolvedSession}
              agent={resolvedAgent}
              commands={detailsCommands}
              messages={detailsResources.visibleMessages}
              approvals={detailsApprovals}
              onApproval={(approval, action) => void handleApproval(approval, action)}
            />
          </div>
        )}

        {activeTab.type === 'details' && !resolvedSession && (
          <div className="sidecar-popout-empty">
            <Text size="sm">未能定位该会话的上下文信息</Text>
          </div>
        )}

        {tabs
          .filter((tab) => tab.type === 'artifact' && tab.artifact)
          .map((tab) => {
            const isTabActive = tab.id === activeTab.id
            const tabSession = resolveTabSession(tab)
            if (tab.id.startsWith('blackboard:group:')) {
              const ns = tab.id.replace(/^blackboard:/, '')
              const tabGroup = groupContextByTabId[tab.id]
              const bbTitle =
                (typeof tab.artifact?.metadata?.title === 'string' && tab.artifact.metadata.title) ||
                (tabGroup?.groupName ? `群聊黑板 · ${tabGroup.groupName}` : '群聊黑板')
              return (
                <div
                  key={tab.id}
                  className="sidecar-popout-pane"
                  style={{ display: isTabActive ? 'block' : 'none' }}
                >
                  <SidecarBlackboardPanel
                    namespace={ns}
                    title={bbTitle}
                    focusKey={typeof tab.artifact?.metadata?.focusKey === 'string' ? tab.artifact.metadata.focusKey : undefined}
                    focusRequest={Number(tab.artifact?.metadata?.focusRequest || 0)}
                  />
                </div>
              )
            }

            return (
              <SidecarArtifactPane
                key={tab.id}
                ownerSessionKey={ownerKey}
                tab={tab}
                session={tabSession}
                isActive={isTabActive}
                isDirty={Boolean(dirtyTabs[tab.id])}
                isOfficeMode={isOfficeMode}
                surface="desktop"
                viewerRegistryVersion={viewerRegistryVersion}
                extraToolbarActions={!showHeaderTabs && isTabActive ? shareAction : undefined}
                onSelectViewer={handleSelectViewer}
                onDirtyChange={handleDirtyChange}
                onSaveContent={handleSaveContent}
                onCloseTab={handleCloseTab}
              />
            )
          })}
      </div>
    </div>
  )
}
