import { create } from 'zustand'
import { createJSONStorage, persist } from 'zustand/middleware'
import type { ArtifactRef } from '../../domain/artifact'

function normalizeComparePath(raw: string): string {
  const trimmed = raw.trim().replace(/\\/g, '/')
  if (!trimmed) return ''
  if (trimmed === '/') return '/'
  if (/^[a-zA-Z]:\/?$/.test(trimmed)) return `${trimmed[0].toLowerCase()}:/`
  const stripped = trimmed.replace(/\/+$/, '')
  return /^[a-zA-Z]:\//.test(stripped) ? `${stripped[0].toLowerCase()}${stripped.slice(1)}` : stripped
}

function isPathWithinRoot(filePath: string, rootPath?: string): boolean {
  if (!rootPath) return false
  const normFile = normalizeComparePath(filePath)
  const normRoot = normalizeComparePath(rootPath)
  if (!normFile || !normRoot) return false
  if (normFile === normRoot) return true
  if (normRoot === '/' || /^[a-z]:\/$/.test(normRoot)) return normFile.startsWith(normRoot)
  return normFile.startsWith(`${normRoot}/`)
}

function parentDirectoryOf(filePath: string): string {
  const trimmed = filePath.trim().replace(/[\\/]+$/, '')
  if (!trimmed) return ''
  const slashIdx = Math.max(trimmed.lastIndexOf('/'), trimmed.lastIndexOf('\\'))
  if (slashIdx < 0) return ''
  if (slashIdx === 0 && trimmed.startsWith('/')) return '/'
  if (/^[a-zA-Z]:$/.test(trimmed.slice(0, slashIdx))) return `${trimmed.slice(0, slashIdx)}${trimmed[slashIdx]}`
  return trimmed.slice(0, slashIdx)
}

export type SidecarTabType = 'details' | 'artifact'

export interface SidecarTab {
  id: string
  type: SidecarTabType
  title: string
  artifact?: ArtifactRef
  viewerId?: string
  closable: boolean
}

export interface SessionSidecarMemory {
  tabs: SidecarTab[]
  activeTabId: string
  isOpen: boolean
}

export interface OpenPluginPanelOptions {
  title?: string
  mediaType?: string
  viewerId?: string
  sessionId: string
  agentId: string
  workspacePath?: string
  connectionId?: string
  params?: Record<string, unknown>
}

export interface SidecarState {
  isOpen: boolean
  activeTabId: string
  tabs: SidecarTab[]
  dirtyTabs: Record<string, boolean>
  sidecarWidth: number
  activeSessionKey: string | null
  sessionMemories: Record<string, SessionSidecarMemory>
  mountedTabs: Record<string, SidecarTab[]>
  tabCloseHandlers: Record<string, () => void>
  popoutHandler: ((tab: SidecarTab) => void) | null
  setPopoutHandler: (handler: ((tab: SidecarTab) => void) | null) => void
  openArtifact: (artifact: ArtifactRef, viewerId: string) => void
  openDetails: () => void
  closeTab: (tabId: string) => void
  closeOtherTabs: (keepTabId: string) => void
  closeTabsToRight: (referenceTabId: string) => void
  closeTabsToLeft: (referenceTabId: string) => void
  closeAllTabs: () => void
  setActiveTabId: (tabId: string) => void
  setTabViewer: (tabId: string, viewerId: string) => void
  setIsOpen: (open: boolean) => void
  setTabDirty: (tabId: string, dirty: boolean) => void
  setSidecarWidth: (width: number) => void
  openTerminal: (sessionId: string, agentId: string, workspaceName?: string, connectionId?: string) => void
  openFileTree: (sessionId: string, agentId: string, workspacePath?: string, workspaceName?: string, connectionId?: string) => void
  syncFileTreeWorkspace: (sessionId: string, workspacePath: string, workspaceName?: string) => void
  revealFileInTree: (sessionId: string, agentId: string, filePath: string, workspacePath?: string, workspaceName?: string, connectionId?: string) => void
  openSideChat: (sessionId: string, agentId: string, workspaceName?: string, connectionId?: string) => void
  openWebAI: (sessionId: string, agentId: string, providerId?: string, connectionId?: string) => void
  openAgentGraph: (sessionId: string, agentId: string, workspaceName?: string, connectionId?: string) => void
  openGitDiff: (sessionId: string, agentId: string, workspacePath?: string, connectionId?: string, baseBranch?: string) => void
  openWorktrees: (sessionId: string, agentId: string, workspacePath?: string, connectionId?: string) => void
  openPluginPanel: (pluginId: string, panelId: string, opts: OpenPluginPanelOptions) => void
  openBrowser: (sessionId: string, agentId: string, initialUrl?: string, connectionId?: string) => void
  openDatabaseWorkbench: (mediaType: string, viewerId: string, sessionId?: string, agentId?: string, connectionId?: string) => void
  openBlackboard: (sessionId?: string, agentId?: string, connectionId?: string) => void
  openGroupBlackboard: (groupId: string, groupName: string, focusKey?: string) => void
  openMemory: (sessionId?: string) => void
  switchSession: (sessionKey: string) => void
  resetSessionSidecar: () => void
  registerTabCloseHandler: (agentId: string, tabId: string, handler: () => void) => () => void
}

function tabLifecycleKey(agentId: string, tabId: string) {
  return JSON.stringify([agentId, tabId])
}

export function groupSidecarKey(groupId: string): string {
  return `group:${groupId}`
}

function normalizeSidecarSessionKey(key: string | null | undefined): string {
  if (!key) return ''
  if (key.startsWith('group:')) return key
  const doubleIdx = key.indexOf('::')
  if (doubleIdx > 0) {
    return `${key.slice(0, doubleIdx)}:${key.slice(doubleIdx + 2)}`
  }
  return key
}

const unavailableStorage = {
  getItem: (_key: string) => null,
  setItem: (_key: string, _value: string) => undefined,
  removeItem: (_key: string) => undefined,
}

function sidecarStorage() {
  if (typeof window !== 'undefined' && window.location?.pathname === '/popout') {
    return unavailableStorage
  }
  try {
    const storage = globalThis.localStorage
    if (
      typeof storage?.getItem === 'function'
      && typeof storage?.setItem === 'function'
      && typeof storage?.removeItem === 'function'
    ) return storage
  } catch {
    // Persistent storage can be unavailable in privacy-restricted contexts.
  }
  return unavailableStorage
}

export const useSidecarStore = create<SidecarState>()(persist((set, get) => ({
  isOpen: false,
  activeTabId: '',
  tabs: [],
  dirtyTabs: {},
  sidecarWidth: 50, // 默认 50% 宽度（对半平分）
  activeSessionKey: null,
  sessionMemories: {},
  mountedTabs: {},
  tabCloseHandlers: {},
  popoutHandler: null,

  setPopoutHandler: (handler) => {
    set({ popoutHandler: handler })
  },

  switchSession: (sessionKey: string) => {
    const { activeSessionKey, tabs, activeTabId, isOpen, sessionMemories, mountedTabs } = get()
    if (activeSessionKey === sessionKey) return

    // 1. 保存前一个会话的侧边栏状态（标签页、活动Tab、展开状态）
    const nextMemories = { ...sessionMemories }
    const nextMountedTabs = { ...mountedTabs }
    if (activeSessionKey) {
      nextMemories[activeSessionKey] = {
        tabs,
        activeTabId,
        isOpen,
      }
      nextMountedTabs[activeSessionKey] = tabs
    }

    // 2. 恢复目标会话的记忆状态，若无记忆则默认 tabs 为空、activeTabId 为空（展示 Codex 菜单）
    const targetMemory = nextMemories[sessionKey]
    if (targetMemory) {
      set({
        activeSessionKey: sessionKey,
        sessionMemories: nextMemories,
        mountedTabs: { ...nextMountedTabs, [sessionKey]: targetMemory.tabs || [] },
        tabs: targetMemory.tabs || [],
        activeTabId: targetMemory.activeTabId || '',
        isOpen: targetMemory.isOpen,
      })
    } else {
      set({
        activeSessionKey: sessionKey,
        sessionMemories: nextMemories,
        mountedTabs: { ...nextMountedTabs, [sessionKey]: [] },
        tabs: [],
        activeTabId: '',
        isOpen: false,
      })
    }
  },

  resetSessionSidecar: () => {
    set({
      activeTabId: '',
      tabs: [],
      dirtyTabs: {},
    })
  },

  openFileTree: (sessionId: string, agentId: string, workspacePath?: string, workspaceName?: string, connectionId?: string) => {
    const tabId = `filetree:${sessionId}`
    const popoutHandler = get().popoutHandler
    if (popoutHandler) {
      const title = workspaceName ? `文件 (${workspaceName})` : '工作区文件'
      popoutHandler({
        id: tabId,
        type: 'artifact',
        title,
        artifact: {
          id: tabId,
          name: title,
          kind: 'workspace_file',
          mediaType: 'application/x-directory',
          readUrl: '',
          writable: false,
          path: workspacePath || '.',
          sessionId,
          agentId,
          connectionId,
        },
        viewerId: 'filetree-viewer',
        closable: true,
      })
      return
    }
    const { tabs, activeSessionKey, sessionMemories } = get()
    const existingIndex = tabs.findIndex((t) => t.id === tabId)
    if (existingIndex >= 0) {
      const existing = tabs[existingIndex]
      const nextTabs = workspacePath && existing.artifact?.path !== workspacePath
        ? tabs.map((tab, index) => index === existingIndex ? {
            ...tab,
            title: workspaceName ? `文件 (${workspaceName})` : '工作区文件',
            artifact: {
              ...tab.artifact!,
              name: workspaceName ? `文件 (${workspaceName})` : '工作区文件',
              path: workspacePath,
              connectionId,
            },
          } : tab)
        : tabs
      set({
        tabs: nextTabs,
        isOpen: true,
        activeTabId: tabId,
      })
    } else {
      const fileTreeArtifact: ArtifactRef = {
        id: tabId,
        name: workspaceName ? `文件 (${workspaceName})` : '工作区文件',
        kind: 'workspace_file',
        mediaType: 'application/x-directory',
        readUrl: '',
        writable: false,
        path: workspacePath || '.',
        sessionId,
        agentId,
        connectionId,
      }
      const newTab: SidecarTab = {
        id: tabId,
        type: 'artifact',
        title: workspaceName ? `文件 (${workspaceName})` : '工作区文件',
        artifact: fileTreeArtifact,
        viewerId: 'filetree-viewer',
        closable: true,
      }
      set({
        isOpen: true,
        activeTabId: tabId,
        tabs: [...tabs, newTab],
      })
    }
    if (activeSessionKey) {
      const curr = get()
      set({
        sessionMemories: {
          ...sessionMemories,
          [activeSessionKey]: { tabs: curr.tabs, activeTabId: curr.activeTabId, isOpen: true },
        },
      })
    }
  },

  syncFileTreeWorkspace: (sessionId, workspacePath, workspaceName) => {
    if (!workspacePath) return
    const { tabs, activeSessionKey, sessionMemories } = get()
    const tabId = `filetree:${sessionId}`
    if (!tabs.some((tab) => tab.id === tabId && tab.artifact?.path !== workspacePath)) return
    const title = workspaceName ? `文件 (${workspaceName})` : '工作区文件'
    const nextTabs = tabs.map((tab) => tab.id === tabId && tab.artifact
      ? { ...tab, title, artifact: { ...tab.artifact, name: title, path: workspacePath } }
      : tab)
    set({
      tabs: nextTabs,
      sessionMemories: activeSessionKey && sessionMemories[activeSessionKey]
        ? {
            ...sessionMemories,
            [activeSessionKey]: { ...sessionMemories[activeSessionKey], tabs: nextTabs },
          }
        : sessionMemories,
    })
  },

  revealFileInTree: (sessionId, agentId, filePath, workspacePath, workspaceName, connectionId) => {
    const dirRoot = parentDirectoryOf(filePath)
    const popoutHandler = get().popoutHandler
    if (popoutHandler) {
      const outsideRoot = Boolean(workspacePath && dirRoot && !isPathWithinRoot(filePath, workspacePath))
      const rootPath = outsideRoot ? dirRoot : (workspacePath || dirRoot || '.')
      const dirLabel = rootPath.replace(/[/\\]+$/, '').split(/[/\\]/).filter(Boolean).pop() || rootPath
      const tabId = outsideRoot ? `filetree:${sessionId}:${dirRoot}` : `filetree:${sessionId}`
      const title = outsideRoot
        ? `目录 (${dirLabel})`
        : workspaceName
          ? `文件 (${workspaceName})`
          : '工作区文件'
      popoutHandler({
        id: tabId,
        type: 'artifact',
        title,
        artifact: {
          id: tabId,
          name: title,
          kind: 'workspace_file',
          mediaType: 'application/x-directory',
          readUrl: '',
          writable: false,
          path: rootPath,
          sessionId,
          agentId,
          connectionId,
          metadata: { revealPath: filePath, revealAt: Date.now() },
        },
        viewerId: 'filetree-viewer',
        closable: true,
      })
      return
    }
    if (workspacePath && dirRoot && !isPathWithinRoot(filePath, workspacePath)) {
      const current = get()
      const tabId = `filetree:${sessionId}:${dirRoot}`
      const dirLabel = dirRoot.replace(/[/\\]+$/, '').split(/[/\\]/).filter(Boolean).pop() || dirRoot
      const title = `目录 (${dirLabel})`
      const nextMetadata = { revealPath: filePath, revealAt: Date.now() }
      const existingIndex = current.tabs.findIndex((tab) => tab.id === tabId)
      const nextTabs = existingIndex >= 0
        ? current.tabs.map((tab, index) => index === existingIndex && tab.artifact ? {
            ...tab,
            title,
            artifact: {
              ...tab.artifact,
              name: title,
              path: dirRoot,
              connectionId,
              metadata: { ...tab.artifact.metadata, ...nextMetadata },
            },
          } : tab)
        : [
            ...current.tabs,
            {
              id: tabId,
              type: 'artifact' as const,
              title,
              artifact: {
                id: tabId,
                name: title,
                kind: 'workspace_file' as const,
                mediaType: 'application/x-directory',
                readUrl: '',
                writable: false,
                path: dirRoot,
                sessionId,
                agentId,
                connectionId,
                metadata: nextMetadata,
              },
              viewerId: 'filetree-viewer',
              closable: true,
            },
          ]
      set({
        tabs: nextTabs,
        isOpen: true,
        activeTabId: tabId,
        sessionMemories: current.activeSessionKey ? {
          ...current.sessionMemories,
          [current.activeSessionKey]: { tabs: nextTabs, activeTabId: tabId, isOpen: true },
        } : current.sessionMemories,
      })
      return
    }

    get().openFileTree(sessionId, agentId, workspacePath, workspaceName, connectionId)
    const tabId = `filetree:${sessionId}`
    const current = get()
    const tabs = current.tabs.map((tab) => tab.id === tabId && tab.artifact ? {
      ...tab,
      artifact: {
        ...tab.artifact,
        metadata: { ...tab.artifact.metadata, revealPath: filePath, revealAt: Date.now() },
      },
    } : tab)
    set({
      tabs,
      sessionMemories: current.activeSessionKey ? {
        ...current.sessionMemories,
        [current.activeSessionKey]: { tabs, activeTabId: tabId, isOpen: true },
      } : current.sessionMemories,
    })
  },

  openAgentGraph: (sessionId: string, agentId: string, _workspaceName?: string, connectionId?: string) => {
    const tabId = `agentgraph:${sessionId}`
    const popoutHandler = get().popoutHandler
    if (popoutHandler) {
      popoutHandler({
        id: tabId,
        type: 'artifact',
        title: '决策与轨迹',
        artifact: {
          id: tabId,
          name: '决策与轨迹',
          kind: 'workspace_file',
          mediaType: 'application/x-agent-graph',
          readUrl: '',
          writable: false,
          sessionId,
          agentId,
          connectionId,
        },
        viewerId: 'agent-graph-viewer',
        closable: true,
      })
      return
    }
    const { tabs, activeSessionKey, sessionMemories } = get()
    const existingIndex = tabs.findIndex((t) => t.id === tabId)
    if (existingIndex >= 0) {
      set({
        isOpen: true,
        activeTabId: tabId,
      })
    } else {
      const graphArtifact: ArtifactRef = {
        id: tabId,
        name: '决策与轨迹',
        kind: 'workspace_file',
        mediaType: 'application/x-agent-graph',
        readUrl: '',
        writable: false,
        sessionId,
        agentId,
        connectionId,
      }
      const newTab: SidecarTab = {
        id: tabId,
        type: 'artifact',
        title: '决策与轨迹',
        artifact: graphArtifact,
        viewerId: 'agent-graph-viewer',
        closable: true,
      }
      set({
        isOpen: true,
        activeTabId: tabId,
        tabs: [...tabs, newTab],
      })
    }
    if (activeSessionKey) {
      const curr = get()
      set({
        sessionMemories: {
          ...sessionMemories,
          [activeSessionKey]: { tabs: curr.tabs, activeTabId: curr.activeTabId, isOpen: true },
        },
      })
    }
  },

  openGitDiff: (sessionId: string, agentId: string, workspacePath?: string, connectionId?: string, baseBranch?: string) => {
    const tabId = `gitdifftree:${sessionId}:${baseBranch || 'working-tree'}`
    const popoutHandler = get().popoutHandler
    if (popoutHandler) {
      const title = baseBranch ? `审查 (${baseBranch})` : '审查'
      popoutHandler({
        id: tabId,
        type: 'artifact',
        title,
        artifact: {
          id: tabId,
          name: title,
          kind: 'workspace_file',
          mediaType: 'application/x-git-diff-tree',
          readUrl: baseBranch ? `?base_branch=${encodeURIComponent(baseBranch)}` : '',
          writable: false,
          path: workspacePath,
          sessionId,
          agentId,
          connectionId,
        },
        viewerId: 'git-diff-viewer',
        closable: true,
      })
      return
    }
    const { tabs, activeSessionKey, sessionMemories } = get()
    const existingIndex = tabs.findIndex((t) => t.id === tabId)
    if (existingIndex >= 0) {
      const updated = tabs.map((tab, idx) => idx === existingIndex && tab.artifact ? {
        ...tab,
        artifact: {
          ...tab.artifact,
          path: workspacePath || tab.artifact.path,
          connectionId: connectionId ?? tab.artifact.connectionId,
        },
      } : tab)
      set({
        isOpen: true,
        activeTabId: tabId,
        tabs: updated,
      })
    } else {
      const title = baseBranch ? `审查 (${baseBranch})` : '审查'
      const gitArtifact: ArtifactRef = {
        id: tabId,
        name: title,
        kind: 'workspace_file',
        mediaType: 'application/x-git-diff-tree',
        readUrl: baseBranch ? `?base_branch=${encodeURIComponent(baseBranch)}` : '',
        writable: false,
        path: workspacePath,
        sessionId,
        agentId,
        connectionId,
      }
      const newTab: SidecarTab = {
        id: tabId,
        type: 'artifact',
        title,
        artifact: gitArtifact,
        viewerId: 'git-diff-viewer',
        closable: true,
      }
      set({
        isOpen: true,
        activeTabId: tabId,
        tabs: [...tabs, newTab],
      })
    }
    if (activeSessionKey) {
      const curr = get()
      set({
        sessionMemories: {
          ...sessionMemories,
          [activeSessionKey]: { tabs: curr.tabs, activeTabId: curr.activeTabId, isOpen: true },
        },
      })
    }
  },

  openWorktrees: (sessionId: string, agentId: string, workspacePath?: string, connectionId?: string) => {
    const tabId = `gitworktrees:${sessionId || workspacePath || 'repo'}`
    const popoutHandler = get().popoutHandler
    if (popoutHandler) {
      popoutHandler({
        id: tabId,
        type: 'artifact',
        title: 'Worktree 工作区',
        artifact: {
          id: tabId,
          name: 'Worktree 工作区',
          kind: 'workspace_file',
          mediaType: 'application/x-git-worktrees',
          readUrl: '',
          writable: false,
          path: workspacePath,
          sessionId,
          agentId,
          connectionId,
        },
        viewerId: 'git-worktrees-viewer',
        closable: true,
      })
      return
    }
    const { tabs, activeSessionKey, sessionMemories } = get()
    const existingIndex = tabs.findIndex((t) => t.id === tabId)
    if (existingIndex >= 0) {
      const updated = tabs.map((tab, idx) => idx === existingIndex && tab.artifact ? {
        ...tab,
        artifact: {
          ...tab.artifact,
          path: workspacePath || tab.artifact.path,
          connectionId: connectionId ?? tab.artifact.connectionId,
        },
      } : tab)
      set({
        isOpen: true,
        activeTabId: tabId,
        tabs: updated,
      })
    } else {
      const wtArtifact: ArtifactRef = {
        id: tabId,
        name: 'Worktree 工作区',
        kind: 'workspace_file',
        mediaType: 'application/x-git-worktrees',
        readUrl: '',
        writable: false,
        path: workspacePath,
        sessionId,
        agentId,
        connectionId,
      }
      const newTab: SidecarTab = {
        id: tabId,
        type: 'artifact',
        title: 'Worktree 工作区',
        artifact: wtArtifact,
        viewerId: 'git-worktrees-viewer',
        closable: true,
      }
      set({
        isOpen: true,
        activeTabId: tabId,
        tabs: [...tabs, newTab],
      })
    }
    if (activeSessionKey) {
      const curr = get()
      set({
        sessionMemories: {
          ...sessionMemories,
          [activeSessionKey]: { tabs: curr.tabs, activeTabId: curr.activeTabId, isOpen: true },
        },
      })
    }
  },

  openPluginPanel: (pluginId: string, panelId: string, opts: OpenPluginPanelOptions) => {
    const tabId = `ext:${pluginId}:${panelId}:${opts.sessionId || opts.workspacePath || 'panel'}`
    const query = new URLSearchParams()
    if (opts.params) {
      for (const [key, value] of Object.entries(opts.params)) {
        if (typeof value === 'string' || typeof value === 'number' || typeof value === 'boolean') {
          if (value !== '') {
            query.set(key, String(value))
          }
        }
      }
    }
    const readUrl = query.toString() ? `?${query.toString()}` : ''
    const title = opts.title || panelId
    const mediaType = opts.mediaType || `application/x-astrorder-ext.${pluginId}.${panelId}`
    const viewerId = opts.viewerId || 'external-plugin-panel'
    const popoutHandler = get().popoutHandler
    if (popoutHandler) {
      popoutHandler({
        id: tabId,
        type: 'artifact',
        title,
        artifact: {
          id: tabId,
          name: title,
          kind: 'workspace_file',
          mediaType,
          readUrl,
          writable: false,
          path: opts.workspacePath,
          sessionId: opts.sessionId,
          agentId: opts.agentId,
          connectionId: opts.connectionId,
          metadata: {
            pluginId,
            panelId,
            params: opts.params || {},
          },
        },
        viewerId,
        closable: true,
      })
      return
    }
    const { tabs, activeSessionKey, sessionMemories } = get()
    const upsertTab = (sourceTabs: SidecarTab[]): SidecarTab[] => {
      const idx = sourceTabs.findIndex((t) => t.id === tabId)
      if (idx >= 0) {
        return sourceTabs.map((tab, i) => i === idx && tab.artifact ? {
          ...tab,
          title: opts.title || tab.title,
          viewerId: opts.viewerId || tab.viewerId || viewerId,
          artifact: {
            ...tab.artifact,
            name: opts.title || tab.artifact.name,
            mediaType: opts.mediaType || tab.artifact.mediaType,
            path: opts.workspacePath || tab.artifact.path,
            sessionId: opts.sessionId || tab.artifact.sessionId,
            agentId: opts.agentId || tab.artifact.agentId,
            connectionId: opts.connectionId ?? tab.artifact.connectionId,
            readUrl: readUrl || tab.artifact.readUrl,
            metadata: {
              ...tab.artifact.metadata,
              pluginId,
              panelId,
              params: opts.params ? { ...(tab.artifact.metadata?.params as Record<string, unknown> | undefined), ...opts.params } : tab.artifact.metadata?.params,
            },
          },
        } : tab)
      }
      const panelArtifact: ArtifactRef = {
        id: tabId,
        name: title,
        kind: 'workspace_file',
        mediaType,
        readUrl,
        writable: false,
        path: opts.workspacePath,
        sessionId: opts.sessionId,
        agentId: opts.agentId,
        connectionId: opts.connectionId,
        metadata: {
          pluginId,
          panelId,
          params: opts.params || {},
        },
      }
      const newTab: SidecarTab = {
        id: tabId,
        type: 'artifact',
        title,
        artifact: panelArtifact,
        viewerId,
        closable: true,
      }
      return [...sourceTabs, newTab]
    }

    // Never leak a session-scoped plugin panel into a different currently viewed session.
    // Instead, stage it cleanly into the owning session's memory so it awaits when switched back.
    const targetSessionKey = opts.agentId && opts.sessionId ? `${opts.agentId}:${opts.sessionId}` : ''
    if (
      targetSessionKey &&
      activeSessionKey &&
      normalizeSidecarSessionKey(activeSessionKey) !== targetSessionKey
    ) {
      const targetMem = sessionMemories[targetSessionKey]
      const nextTargetTabs = upsertTab(targetMem?.tabs || [])
      set({
        sessionMemories: {
          ...sessionMemories,
          [targetSessionKey]: {
            tabs: nextTargetTabs,
            activeTabId: tabId,
            isOpen: true,
          },
        },
      })
      return
    }

    const nextTabs = upsertTab(tabs)
    set({
      isOpen: true,
      activeTabId: tabId,
      tabs: nextTabs,
    })
    if (activeSessionKey) {
      const curr = get()
      set({
        sessionMemories: {
          ...sessionMemories,
          [activeSessionKey]: { tabs: curr.tabs, activeTabId: curr.activeTabId, isOpen: true },
        },
      })
    }
  },

  openTerminal: (sessionId: string, agentId: string, workspaceName?: string, connectionId?: string) => {
    const tabId = `terminal:${sessionId}`
    const popoutHandler = get().popoutHandler
    if (popoutHandler) {
      const title = workspaceName ? `终端 (${workspaceName})` : '终端'
      popoutHandler({
        id: tabId,
        type: 'artifact',
        title,
        artifact: {
          id: tabId,
          name: title,
          kind: 'workspace_file',
          mediaType: 'application/x-terminal',
          readUrl: '',
          writable: false,
          sessionId,
          agentId,
          connectionId,
        },
        viewerId: 'xterm-viewer',
        closable: true,
      })
      return
    }
    const { tabs, activeSessionKey, sessionMemories } = get()
    const existingIndex = tabs.findIndex((t) => t.id === tabId)
    if (existingIndex >= 0) {
      set({
        isOpen: true,
        activeTabId: tabId,
      })
    } else {
      const terminalArtifact: ArtifactRef = {
        id: tabId,
        name: workspaceName ? `终端 (${workspaceName})` : '终端',
        kind: 'workspace_file',
        mediaType: 'application/x-terminal',
        readUrl: '',
        writable: false,
        sessionId,
        agentId,
        connectionId,
      }
      const newTab: SidecarTab = {
        id: tabId,
        type: 'artifact',
        title: workspaceName ? `终端 (${workspaceName})` : '终端',
        artifact: terminalArtifact,
        viewerId: 'xterm-viewer',
        closable: true,
      }
      set({
        isOpen: true,
        activeTabId: tabId,
        tabs: [...tabs, newTab],
      })
    }
    if (activeSessionKey) {
      const curr = get()
      set({
        sessionMemories: {
          ...sessionMemories,
          [activeSessionKey]: { tabs: curr.tabs, activeTabId: curr.activeTabId, isOpen: true },
        },
      })
    }
  },

  openDatabaseWorkbench: (
    mediaType: string,
    viewerId: string,
    sessionId?: string,
    agentId?: string,
    connectionId?: string,
  ) => {
    const tabId = 'database:workbench'
    const resolvedSessionId = sessionId || 'global'
    const resolvedAgentId = agentId || ''
    const popoutHandler = get().popoutHandler
    if (popoutHandler) {
      popoutHandler({
        id: tabId,
        type: 'artifact',
        title: '数据库',
        artifact: {
          id: tabId,
          name: '数据库',
          kind: 'workspace_file',
          mediaType,
          readUrl: '',
          writable: false,
          sessionId: resolvedSessionId,
          agentId: resolvedAgentId,
          connectionId,
        },
        viewerId,
        closable: true,
      })
      return
    }
    const { tabs, activeSessionKey, sessionMemories } = get()
    const existingIndex = tabs.findIndex((t) => t.id === tabId)
    if (existingIndex >= 0) {
      const nextTabs = tabs.map((tab, index) => index === existingIndex && tab.artifact
        ? {
            ...tab,
            viewerId,
            artifact: {
              ...tab.artifact,
              mediaType,
              sessionId: resolvedSessionId,
              agentId: resolvedAgentId,
              connectionId,
            },
          }
        : tab)
      set({
        isOpen: true,
        activeTabId: tabId,
        tabs: nextTabs,
      })
    } else {
      const dbArtifact: ArtifactRef = {
        id: tabId,
        name: '数据库',
        kind: 'workspace_file',
        mediaType,
        readUrl: '',
        writable: false,
        sessionId: resolvedSessionId,
        agentId: resolvedAgentId,
        connectionId,
      }
      const newTab: SidecarTab = {
        id: tabId,
        type: 'artifact',
        title: '数据库',
        artifact: dbArtifact,
        viewerId,
        closable: true,
      }
      set({
        isOpen: true,
        activeTabId: tabId,
        tabs: [...tabs, newTab],
      })
    }
    if (activeSessionKey) {
      const curr = get()
      set({
        sessionMemories: {
          ...sessionMemories,
          [activeSessionKey]: { tabs: curr.tabs, activeTabId: curr.activeTabId, isOpen: true },
        },
      })
    }
  },

  openBlackboard: (sessionId?: string, agentId?: string, connectionId?: string) => {
    const tabId = sessionId ? `blackboard:${sessionId}` : 'blackboard:global'
    const popoutHandler = get().popoutHandler
    if (popoutHandler) {
      popoutHandler({
        id: tabId,
        type: 'artifact',
        title: '黑板',
        artifact: {
          id: tabId,
          name: '黑板',
          kind: 'workspace_file',
          mediaType: 'application/x-blackboard',
          readUrl: '',
          writable: true,
          sessionId: sessionId || 'global',
          agentId: agentId || '',
          connectionId,
        },
        viewerId: 'blackboard-viewer',
        closable: true,
      })
      return
    }
    const { tabs, activeSessionKey, sessionMemories } = get()
    const existingIndex = tabs.findIndex((t) => t.id === tabId)
    if (existingIndex >= 0) {
      set({
        isOpen: true,
        activeTabId: tabId,
      })
    } else {
      const bbArtifact: ArtifactRef = {
        id: tabId,
        name: '黑板',
        kind: 'workspace_file',
        mediaType: 'application/x-blackboard',
        readUrl: '',
        writable: true,
        sessionId: sessionId || 'global',
        agentId: agentId || '',
        connectionId,
      }
      const newTab: SidecarTab = {
        id: tabId,
        type: 'artifact',
        title: '黑板',
        artifact: bbArtifact,
        viewerId: 'blackboard-viewer',
        closable: true,
      }
      set({
        isOpen: true,
        activeTabId: tabId,
        tabs: [...tabs, newTab],
      })
    }
    if (activeSessionKey) {
      const curr = get()
      set({
        sessionMemories: {
          ...sessionMemories,
          [activeSessionKey]: { tabs: curr.tabs, activeTabId: curr.activeTabId, isOpen: true },
        },
      })
    }
  },

  openGroupBlackboard: (groupId, groupName, focusKey) => {
    const ownerKey = groupSidecarKey(groupId)
    get().switchSession(ownerKey)
    const { tabs, sessionMemories, mountedTabs } = get()
    const id = `blackboard:${ownerKey}`
    const previous = tabs.find(tab => tab.id === id)?.artifact
    const artifact: ArtifactRef = {
      id, name: '群聊黑板', kind: 'workspace_file', mediaType: 'application/x-blackboard',
      sessionId: groupId, agentId: '', readUrl: '', writable: true,
      metadata: {
        namespace: ownerKey,
        title: `群聊黑板 · ${groupName}`,
        focusKey,
        focusRequest: Number(previous?.metadata?.focusRequest || 0) + 1,
      },
    }
    const tab: SidecarTab = { id, type: 'artifact', title: '群聊黑板', artifact, viewerId: 'blackboard-viewer', closable: true }
    const nextTabs = previous ? tabs.map(current => current.id === id ? tab : current) : [...tabs, tab]
    set({
      tabs: nextTabs, activeTabId: id, isOpen: true,
      mountedTabs: { ...mountedTabs, [ownerKey]: nextTabs },
      sessionMemories: { ...sessionMemories, [ownerKey]: { tabs: nextTabs, activeTabId: id, isOpen: true } },
    })
  },

  openMemory: (sessionId?: string) => {
    const tabId = 'memory:noosphere'
    const popoutHandler = get().popoutHandler
    if (popoutHandler) {
      popoutHandler({
        id: tabId,
        type: 'artifact',
        title: '识海知识与记忆',
        artifact: {
          id: tabId,
          name: '识海知识与记忆',
          kind: 'workspace_file',
          mediaType: 'application/x-noosphere-memory',
          readUrl: '',
          writable: false,
          sessionId: sessionId || 'global',
          agentId: '',
        },
        viewerId: 'memory-viewer',
        closable: true,
      })
      return
    }
    const { tabs, activeSessionKey, sessionMemories } = get()
    const existingIndex = tabs.findIndex((t) => t.id === tabId)
    if (existingIndex >= 0) {
      set({
        isOpen: true,
        activeTabId: tabId,
      })
    } else {
      const memArtifact: ArtifactRef = {
        id: tabId,
        name: '识海知识与记忆',
        kind: 'workspace_file',
        mediaType: 'application/x-noosphere-memory',
        readUrl: '',
        writable: false,
        sessionId: sessionId || 'global',
        agentId: '',
      }
      const newTab: SidecarTab = {
        id: tabId,
        type: 'artifact',
        title: '识海知识与记忆',
        artifact: memArtifact,
        viewerId: 'memory-viewer',
        closable: true,
      }
      set({
        isOpen: true,
        activeTabId: tabId,
        tabs: [...tabs, newTab],
      })
    }
    if (activeSessionKey) {
      const curr = get()
      set({
        sessionMemories: {
          ...sessionMemories,
          [activeSessionKey]: { tabs: curr.tabs, activeTabId: curr.activeTabId, isOpen: true },
        },
      })
    }
  },

  openSideChat: (sessionId: string, agentId: string, _workspaceName?: string, connectionId?: string) => {
    const tabId = `sidechat:${sessionId}`
    const popoutHandler = get().popoutHandler
    if (popoutHandler) {
      popoutHandler({
        id: tabId,
        type: 'artifact',
        title: '侧边聊天',
        artifact: {
          id: tabId,
          name: '侧边聊天',
          kind: 'workspace_file',
          mediaType: 'application/x-astrorder-side-chat',
          readUrl: '',
          writable: false,
          sessionId,
          agentId,
          connectionId,
        },
        viewerId: 'sidecar-chat-viewer',
        closable: true,
      })
      return
    }
    const { tabs, activeSessionKey, sessionMemories } = get()
    const existingIndex = tabs.findIndex((t) => t.id === tabId)
    if (existingIndex >= 0) {
      set({
        isOpen: true,
        activeTabId: tabId,
      })
    } else {
      const chatArtifact: ArtifactRef = {
        id: tabId,
        name: '侧边聊天',
        kind: 'workspace_file',
        mediaType: 'application/x-astrorder-side-chat',
        readUrl: '',
        writable: false,
        sessionId,
        agentId,
        connectionId,
      }
      const newTab: SidecarTab = {
        id: tabId,
        type: 'artifact',
        title: '侧边聊天',
        artifact: chatArtifact,
        viewerId: 'sidecar-chat-viewer',
        closable: true,
      }
      set({
        isOpen: true,
        activeTabId: tabId,
        tabs: [...tabs, newTab],
      })
    }
    if (activeSessionKey) {
      const curr = get()
      set({
        sessionMemories: {
          ...sessionMemories,
          [activeSessionKey]: { tabs: curr.tabs, activeTabId: curr.activeTabId, isOpen: true },
        },
      })
    }
  },

  openWebAI: (sessionId: string, agentId: string, providerId?: string, connectionId?: string) => {
    const tabId = `webai:${sessionId}`
    const popoutHandler = get().popoutHandler
    if (popoutHandler) {
      popoutHandler({
        id: tabId,
        type: 'artifact',
        title: 'AI 网页台',
        artifact: {
          id: tabId,
          name: 'AI 网页台',
          kind: 'workspace_file',
          mediaType: 'application/x-astrorder-web-ai',
          readUrl: '',
          writable: false,
          sessionId,
          agentId,
          connectionId,
          metadata: providerId ? { providerId } : undefined,
        },
        viewerId: 'web-ai-viewer',
        closable: true,
      })
      return
    }
    const { tabs, activeSessionKey, sessionMemories } = get()
    const existingIndex = tabs.findIndex((t) => t.id === tabId)
    if (existingIndex >= 0) {
      const nextTabs = providerId
        ? tabs.map((tab, index) =>
            index === existingIndex && tab.artifact
              ? {
                  ...tab,
                  artifact: {
                    ...tab.artifact,
                    metadata: { ...tab.artifact.metadata, providerId },
                  },
                }
              : tab,
          )
        : tabs
      set({
        isOpen: true,
        activeTabId: tabId,
        tabs: nextTabs,
      })
    } else {
      const webAiArtifact: ArtifactRef = {
        id: tabId,
        name: 'AI 网页台',
        kind: 'workspace_file',
        mediaType: 'application/x-astrorder-web-ai',
        readUrl: '',
        writable: false,
        sessionId,
        agentId,
        connectionId,
        metadata: providerId ? { providerId } : undefined,
      }
      const newTab: SidecarTab = {
        id: tabId,
        type: 'artifact',
        title: 'AI 网页台',
        artifact: webAiArtifact,
        viewerId: 'web-ai-viewer',
        closable: true,
      }
      set({
        isOpen: true,
        activeTabId: tabId,
        tabs: [...tabs, newTab],
      })
    }
    if (activeSessionKey) {
      const curr = get()
      set({
        sessionMemories: {
          ...sessionMemories,
          [activeSessionKey]: { tabs: curr.tabs, activeTabId: curr.activeTabId, isOpen: true },
        },
      })
    }
  },

  openBrowser: (sessionId: string, agentId: string, initialUrl?: string, connectionId?: string) => {
    const tabId = `browser:${sessionId}`
    const url = initialUrl || 'https://www.bing.com'
    const popoutHandler = get().popoutHandler
    if (popoutHandler) {
      popoutHandler({
        id: tabId,
        type: 'artifact',
        title: '浏览器',
        artifact: {
          id: tabId,
          name: '浏览器',
          kind: 'remote_url',
          mediaType: 'text/html',
          readUrl: url,
          writable: false,
          sessionId,
          agentId,
          connectionId,
        },
        viewerId: 'html-viewer',
        closable: true,
      })
      return
    }
    const { tabs, activeSessionKey, sessionMemories } = get()
    const existingIndex = tabs.findIndex((t) => t.id === tabId)
    if (existingIndex >= 0) {
      const nextTabs = tabs.map((tab, index) => index === existingIndex && tab.artifact
        ? { ...tab, artifact: { ...tab.artifact, readUrl: url, agentId, connectionId } }
        : tab)
      set({
        isOpen: true,
        activeTabId: tabId,
        tabs: nextTabs,
      })
    } else {
      const browserArtifact: ArtifactRef = {
        id: tabId,
        name: '浏览器',
        kind: 'remote_url',
        mediaType: 'text/html',
        readUrl: url,
        writable: false,
        sessionId,
        agentId,
        connectionId,
      }
      const newTab: SidecarTab = {
        id: tabId,
        type: 'artifact',
        title: '浏览器',
        artifact: browserArtifact,
        viewerId: 'html-viewer',
        closable: true,
      }
      set({
        isOpen: true,
        activeTabId: tabId,
        tabs: [...tabs, newTab],
      })
    }
    if (activeSessionKey) {
      const curr = get()
      set({
        sessionMemories: {
          ...sessionMemories,
          [activeSessionKey]: { tabs: curr.tabs, activeTabId: curr.activeTabId, isOpen: true },
        },
      })
    }
  },

  openArtifact: (artifact: ArtifactRef, viewerId: string) => {
    const popoutHandler = get().popoutHandler
    if (popoutHandler) {
      popoutHandler({
        id: artifact.id,
        type: 'artifact',
        title: artifact.name,
        artifact,
        viewerId,
        closable: true,
      })
      return
    }
    const { tabs, activeSessionKey, sessionMemories, mountedTabs } = get()
    const existingIndex = tabs.findIndex((t) => t.id === artifact.id)
    if (existingIndex >= 0) {
      const existing = tabs[existingIndex]
      const nextTabs =
        viewerId && existing.viewerId !== viewerId
          ? tabs.map((tab, idx) => (idx === existingIndex ? { ...tab, viewerId } : tab))
          : tabs
      set({
        isOpen: true,
        activeTabId: artifact.id,
        tabs: nextTabs,
        mountedTabs: activeSessionKey ? { ...mountedTabs, [activeSessionKey]: nextTabs } : mountedTabs,
      })
    } else {
      const newTab: SidecarTab = {
        id: artifact.id,
        type: 'artifact',
        title: artifact.name,
        artifact,
        viewerId,
        closable: true,
      }
      const nextTabs = [...tabs, newTab]
      set({
        isOpen: true,
        activeTabId: artifact.id,
        tabs: nextTabs,
        mountedTabs: activeSessionKey ? { ...mountedTabs, [activeSessionKey]: nextTabs } : mountedTabs,
      })
    }
    if (activeSessionKey) {
      const curr = get()
      set({
        sessionMemories: {
          ...sessionMemories,
          [activeSessionKey]: { tabs: curr.tabs, activeTabId: curr.activeTabId, isOpen: true },
        },
      })
    }
  },

  openDetails: () => {
    const popoutHandler = get().popoutHandler
    if (popoutHandler) {
      popoutHandler({
        id: 'details',
        type: 'details',
        title: '会话详情',
        closable: true,
      })
      return
    }
    const { tabs, activeSessionKey, sessionMemories } = get()
    const detailsTab = tabs.find((t) => t.id === 'details')
    if (!detailsTab) {
      set({
        isOpen: true,
        activeTabId: 'details',
        tabs: [
          ...tabs,
          {
            id: 'details',
            type: 'details',
            title: '会话详情',
            closable: true,
          },
        ],
      })
    } else {
      set({ isOpen: true, activeTabId: 'details' })
    }
    if (activeSessionKey) {
      const curr = get()
      set({
        sessionMemories: {
          ...sessionMemories,
          [activeSessionKey]: { tabs: curr.tabs, activeTabId: curr.activeTabId, isOpen: true },
        },
      })
    }
  },

  closeTab: (tabId: string) => {
    const {
      tabs,
      activeTabId,
      dirtyTabs,
      activeSessionKey,
      sessionMemories,
      mountedTabs,
      tabCloseHandlers,
    } = get()
    const closingTab = tabs.find((tab) => tab.id === tabId)
    const lifecycleKey = closingTab?.artifact?.agentId
      ? tabLifecycleKey(closingTab.artifact.agentId, tabId)
      : null
    if (lifecycleKey) {
      try {
        tabCloseHandlers[lifecycleKey]?.()
      } catch {
        // A plugin cleanup failure must not trap an otherwise closable tab.
      }
    }
    const nextTabs = tabs.filter((t) => t.id !== tabId)
    const nextDirty = { ...dirtyTabs }
    const nextCloseHandlers = { ...tabCloseHandlers }
    delete nextDirty[tabId]
    if (lifecycleKey) delete nextCloseHandlers[lifecycleKey]

    let nextActiveId = activeTabId
    if (activeTabId === tabId) {
      const closedIndex = tabs.findIndex((t) => t.id === tabId)
      const fallbackTab = tabs[closedIndex - 1] || tabs[closedIndex + 1]
      nextActiveId = fallbackTab ? fallbackTab.id : ''
    }

    set({
      tabs: nextTabs,
      activeTabId: nextActiveId,
      dirtyTabs: nextDirty,
      mountedTabs: activeSessionKey
        ? { ...mountedTabs, [activeSessionKey]: nextTabs }
        : mountedTabs,
      tabCloseHandlers: nextCloseHandlers,
    })

    if (activeSessionKey) {
      const curr = get()
      set({
        sessionMemories: {
          ...sessionMemories,
          [activeSessionKey]: { tabs: curr.tabs, activeTabId: curr.activeTabId, isOpen: curr.isOpen },
        },
      })
    }
  },

  closeOtherTabs: (keepTabId: string) => {
    const { tabs } = get()
    tabs.filter((t) => t.id !== keepTabId && t.closable).forEach((t) => get().closeTab(t.id))
  },

  closeTabsToRight: (referenceTabId: string) => {
    const { tabs } = get()
    const refIndex = tabs.findIndex((t) => t.id === referenceTabId)
    if (refIndex >= 0) {
      tabs.slice(refIndex + 1).filter((t) => t.closable).forEach((t) => get().closeTab(t.id))
    }
  },

  closeTabsToLeft: (referenceTabId: string) => {
    const { tabs } = get()
    const refIndex = tabs.findIndex((t) => t.id === referenceTabId)
    if (refIndex > 0) {
      tabs.slice(0, refIndex).filter((t) => t.closable).forEach((t) => get().closeTab(t.id))
    }
  },

  closeAllTabs: () => {
    const { tabs } = get()
    tabs.filter((t) => t.closable).forEach((t) => get().closeTab(t.id))
  },

  setActiveTabId: (tabId: string) => {
    const { activeSessionKey, sessionMemories, tabs, isOpen } = get()
    set({ activeTabId: tabId })
    if (activeSessionKey) {
      set({
        sessionMemories: {
          ...sessionMemories,
          [activeSessionKey]: { tabs, activeTabId: tabId, isOpen },
        },
      })
    }
  },

  setTabViewer: (tabId: string, viewerId: string) => {
    const { activeSessionKey, sessionMemories, tabs, activeTabId, isOpen, mountedTabs } = get()
    const nextTabs = tabs.map((tab) => (tab.id === tabId ? { ...tab, viewerId } : tab))
    set({
      tabs: nextTabs,
      mountedTabs: activeSessionKey ? { ...mountedTabs, [activeSessionKey]: nextTabs } : mountedTabs,
      sessionMemories: activeSessionKey
        ? {
            ...sessionMemories,
            [activeSessionKey]: { tabs: nextTabs, activeTabId, isOpen },
          }
        : sessionMemories,
    })
  },

  setIsOpen: (open: boolean) => {
    const { activeSessionKey, sessionMemories, tabs, activeTabId } = get()
    set({ isOpen: open })
    if (activeSessionKey) {
      set({
        sessionMemories: {
          ...sessionMemories,
          [activeSessionKey]: { tabs, activeTabId, isOpen: open },
        },
      })
    }
  },

  setTabDirty: (tabId: string, dirty: boolean) => {
    set((state) => ({
      dirtyTabs: {
        ...state.dirtyTabs,
        [tabId]: dirty,
      },
    }))
  },

  registerTabCloseHandler: (agentId: string, tabId: string, handler: () => void) => {
    const key = tabLifecycleKey(agentId, tabId)
    set((state) => ({ tabCloseHandlers: { ...state.tabCloseHandlers, [key]: handler } }))
    return () => {
      const current = get().tabCloseHandlers
      if (current[key] !== handler) return
      const next = { ...current }
      delete next[key]
      set({ tabCloseHandlers: next })
    }
  },

  setSidecarWidth: (width: number) => {
    const clamped = Math.max(20, Math.min(80, width))
    if (get().sidecarWidth === clamped) return
    set({ sidecarWidth: clamped })
  },
}), {
  name: 'astrorder:sidecar:v1',
  storage: createJSONStorage(sidecarStorage),
  partialize: (state) => ({
    sessionMemories: state.sessionMemories,
    sidecarWidth: state.sidecarWidth,
  }),
}))
