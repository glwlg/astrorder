import { afterEach, describe, expect, it, vi } from 'vitest'
import type { ArtifactRef } from '../../domain/artifact'
import { useSidecarStore } from './sidecarStore'

const terminalArtifact: ArtifactRef = {
  id: 'terminal:session-close',
  name: 'Terminal',
  kind: 'workspace_file',
  mediaType: 'application/x-terminal',
  readUrl: '',
  writable: false,
  sessionId: 'session-close',
  agentId: 'agent-close',
}

describe('sidecar tab lifecycle', () => {
  afterEach(() => {
    useSidecarStore.setState({
      isOpen: false,
      activeTabId: '',
      tabs: [],
      dirtyTabs: {},
      activeSessionKey: null,
      sessionMemories: {},
      mountedTabs: {},
      tabCloseHandlers: {},
    })
  })

  it('runs a terminal close handler only when its tab is explicitly closed', () => {
    const closeRuntime = vi.fn()
    useSidecarStore.getState().switchSession('agent-close:session-close')
    useSidecarStore.getState().openArtifact(terminalArtifact, 'xterm-viewer')
    const unregister = useSidecarStore.getState().registerTabCloseHandler(
      terminalArtifact.agentId,
      terminalArtifact.id,
      closeRuntime,
    )

    useSidecarStore.getState().switchSession('agent-other:session-other')
    expect(closeRuntime).not.toHaveBeenCalled()

    useSidecarStore.getState().switchSession('agent-close:session-close')
    useSidecarStore.getState().closeTab(terminalArtifact.id)
    expect(closeRuntime).toHaveBeenCalledOnce()

    unregister()
  })

  it('reuses the browser tab and navigates it to the latest tool URL', () => {
    const store = useSidecarStore.getState()
    store.switchSession('agent-browser:session-browser')
    store.openBrowser('session-browser', 'agent-browser', 'https://example.test/start')
    useSidecarStore.getState().openBrowser('session-browser', 'agent-browser', 'https://example.test/results')

    const state = useSidecarStore.getState()
    expect(state.tabs).toHaveLength(1)
    expect(state.tabs[0].artifact?.readUrl).toBe('https://example.test/results')
    expect(state.tabs[0].viewerId).toBe('html-viewer')
    expect(state.isOpen).toBe(true)
  })

  it('stages plugin panel into owning session memory without disturbing an unrelated active session', () => {
    const store = useSidecarStore.getState()
    store.switchSession('codex:chat-unrelated')
    expect(useSidecarStore.getState().isOpen).toBe(false)
    expect(useSidecarStore.getState().tabs).toHaveLength(0)

    store.openPluginPanel('bastion-ssh', 'bastion-terminal-panel', {
      title: 'SSH 桥接',
      mediaType: 'application/x-bastion-ssh',
      viewerId: 'bastion-ssh',
      sessionId: 'chat-k8s',
      agentId: 'antigravity',
    })

    // Currently viewed unrelated session remains completely untouched.
    expect(useSidecarStore.getState().isOpen).toBe(false)
    expect(useSidecarStore.getState().tabs).toHaveLength(0)

    // Switching back to the owning session reveals the staged SSH 桥接 tab.
    store.switchSession('antigravity:chat-k8s')
    const afterSwitch = useSidecarStore.getState()
    expect(afterSwitch.isOpen).toBe(true)
    expect(afterSwitch.tabs).toHaveLength(1)
    expect(afterSwitch.tabs[0].id).toBe('ext:bastion-ssh:bastion-terminal-panel:chat-k8s')
    expect(afterSwitch.tabs[0].artifact?.sessionId).toBe('chat-k8s')
  })
})
