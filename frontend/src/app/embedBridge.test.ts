import { afterEach, describe, expect, it, vi } from 'vitest'
import {
  postEmbedEscapeToHost,
  postEmbedNavigateToHost,
  postEmbedOpenSettingsToHost,
  shouldDelegateEmbedNavigationToHost,
} from './embedBridge'

describe('embedBridge (?embed=1 host postMessage coordination)', () => {
  afterEach(() => {
    vi.restoreAllMocks()
    delete (window as Window & { __astrorderNavigate?: unknown }).__astrorderNavigate
    delete (window as Window & { __astrorderOpenSettings?: unknown }).__astrorderOpenSettings
  })

  it('delegates host-owned routes like /chat/:id and /meetings so iframe never nests React Chat', () => {
    expect(shouldDelegateEmbedNavigationToHost('/chat', '/im-bridge')).toBe(true)
    expect(shouldDelegateEmbedNavigationToHost('/chat/sess-42?agent_id=codex', '/studio')).toBe(true)
    expect(shouldDelegateEmbedNavigationToHost('/sessions/sess-42', '/web-sentinel')).toBe(true)
    expect(shouldDelegateEmbedNavigationToHost('/meetings', '/im-bridge')).toBe(true)
    expect(shouldDelegateEmbedNavigationToHost('/noosphere', '/noosphere/voice')).toBe(true)
    expect(shouldDelegateEmbedNavigationToHost('/settings?tab=plugins', '/im-bridge')).toBe(true)
    expect(shouldDelegateEmbedNavigationToHost('/ops/backups', '/colab-compute')).toBe(true)
    expect(shouldDelegateEmbedNavigationToHost('/bots', '/studio')).toBe(true)
    // Cross-plugin navigation delegates to host
    expect(shouldDelegateEmbedNavigationToHost('/studio', '/im-bridge')).toBe(true)
  })

  it('keeps intra-plugin subroutes inside the iframe', () => {
    expect(shouldDelegateEmbedNavigationToHost('/im-bridge/channels?id=1', '/im-bridge')).toBe(false)
    expect(shouldDelegateEmbedNavigationToHost('/ext-page/demo/detail', '/ext-page/demo/home')).toBe(false)
    expect(shouldDelegateEmbedNavigationToHost('/noosphere/voice', '/noosphere/voice')).toBe(false)
    expect(shouldDelegateEmbedNavigationToHost('https://evil.example', '/im-bridge')).toBe(false)
    expect(shouldDelegateEmbedNavigationToHost('//evil.example/chat', '/im-bridge')).toBe(false)
  })

  it('posts astrorder:navigate and astrorder:open-settings to parent with exact origin', () => {
    const postMessage = vi.fn()
    const fakeParent = { postMessage } as unknown as Window
    vi.spyOn(window, 'parent', 'get').mockReturnValue(fakeParent)

    expect(postEmbedNavigateToHost('/chat/sess-99?agent_id=hermes')).toBe(true)
    expect(postMessage).toHaveBeenCalledWith(
      { type: 'astrorder:navigate', path: '/chat/sess-99?agent_id=hermes', to: '/chat/sess-99?agent_id=hermes' },
      window.location.origin,
    )

    expect(postEmbedOpenSettingsToHost({ tab: 'plugins', pluginId: 'im-bridge' })).toBe(true)
    expect(postMessage).toHaveBeenCalledWith(
      { type: 'astrorder:open-settings', tab: 'plugins', pluginId: 'im-bridge' },
      window.location.origin,
    )

    expect(postEmbedEscapeToHost()).toBe(true)
    expect(postMessage).toHaveBeenCalledWith({ type: 'astrorder:escape' }, window.location.origin)
  })

  it('prefers desktop WebView preload hooks when present', () => {
    const navHook = vi.fn(() => true)
    const settingsHook = vi.fn(() => true)
    ;(window as Window & { __astrorderNavigate?: (p?: string) => boolean }).__astrorderNavigate = navHook
    ;(window as Window & { __astrorderOpenSettings?: (t?: string, p?: string) => boolean }).__astrorderOpenSettings = settingsHook

    expect(postEmbedNavigateToHost('/chat/abc')).toBe(true)
    expect(navHook).toHaveBeenCalledWith('/chat/abc')

    expect(postEmbedOpenSettingsToHost({ tab: 'models' })).toBe(true)
    expect(settingsHook).toHaveBeenCalledWith('models', '')
  })
})
