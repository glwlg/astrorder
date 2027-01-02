/**
 * Bidirectional host bridge for ?embed=1 pages rendered inside the MyGo WASM
 * DOM <iframe> or desktop WebView2 host.
 *
 * Ensures actions such as "打开设置" (astrorder:open-settings) and cross-module
 * navigation (astrorder:navigate -> /chat/:id, /meetings, /noosphere, etc.) are
 * handed off cleanly to the outer MyGo host shell instead of silently failing or
 * nesting a legacy React ChatPage inside an iframe.
 */

interface AstrorderHostWindow extends Window {
  __astrorderCloseAvatar?: () => boolean | void
  __astrorderOpenNoosphere?: (path?: string) => boolean | void
  __astrorderNavigate?: (path?: string) => boolean | void
  __astrorderOpenSettings?: (tab?: string, pluginId?: string) => boolean | void
}

const HOST_OWNED_EXACT_PATHS = new Set([
  '/',
  '/chat',
  '/sessions',
  '/noosphere',
  '/inbox',
  '/todos',
  '/meetings',
  '/settings',
  '/bots',
  '/groups',
  '/collab',
  '/monitor',
  '/accounts',
  '/agent-accounts',
  '/analytics',
  '/ops',
  '/digest',
  '/backups',
  '/learning',
  '/plugins',
  '/cockpit',
  '/swarm',
])

const HOST_OWNED_PREFIXES = [
  '/chat/',
  '/sessions/',
  '/meetings/',
  '/settings/',
  '/bots/',
  '/groups/',
  '/collab/',
  '/agent-accounts/',
  '/ops/',
  '/digest/',
  '/backups/',
  '/learning/',
  '/plugins/',
]

const TOP_LEVEL_EMBED_PLUGIN_PREFIXES = [
  '/im-bridge',
  '/studio',
  '/web-sentinel',
  '/colab-compute',
  '/integrations',
  '/viewer',
]

function normalizePathname(raw: string): string {
  const trimmed = String(raw || '').trim()
  if (!trimmed.startsWith('/') || trimmed.startsWith('//')) return ''
  try {
    const parsed = new URL(trimmed, 'http://astrorder.local')
    const p = parsed.pathname.replace(/\/+$/, '')
    return p || '/'
  } catch {
    return trimmed.split(/[?#]/)[0]?.replace(/\/+$/, '') || '/'
  }
}

export function resolveParentTargetOrigin(): string {
  if (typeof window === 'undefined') return '*'
  try {
    const origin = window.location?.origin
    if (origin && origin !== 'null') {
      return origin
    }
  } catch {
    // ignore restricted location environments
  }
  return '*'
}

/**
 * Returns true when an astrorder:navigate target inside an ?embed=1 iframe
 * should be delegated to the outer MyGo host shell rather than handled inside
 * the iframe's React Router (preventing nested React Chat/Meetings/Settings).
 */
export function shouldDelegateEmbedNavigationToHost(targetPath: string, currentPathname: string): boolean {
  const normTarget = normalizePathname(targetPath)
  if (!normTarget) return false

  // Keep /noosphere/voice & /noosphere-avatar internal if already there,
  // but delegate /noosphere (main workspace) and all other /noosphere/* tabs to host.
  if (normTarget === '/noosphere/voice' || normTarget === '/noosphere-avatar') {
    return false
  }
  if (normTarget === '/noosphere' || normTarget.startsWith('/noosphere/')) {
    return true
  }

  if (HOST_OWNED_EXACT_PATHS.has(normTarget)) {
    return true
  }
  if (HOST_OWNED_PREFIXES.some((prefix) => normTarget.startsWith(prefix))) {
    return true
  }

  // If navigating across distinct top-level embedded plugin views (e.g. /im-bridge -> /studio),
  // hand off to host so the outer NavRail & browser URL stay synchronized.
  const normCurrent = normalizePathname(currentPathname)
  const targetPluginRoot = TOP_LEVEL_EMBED_PLUGIN_PREFIXES.find(
    (prefix) => normTarget === prefix || normTarget.startsWith(`${prefix}/`),
  )
  if (targetPluginRoot) {
    const samePlugin = normCurrent === targetPluginRoot || normCurrent.startsWith(`${targetPluginRoot}/`)
    if (!samePlugin) {
      return true
    }
  }

  return false
}

export function postEmbedNavigateToHost(targetPath: string): boolean {
  if (typeof window === 'undefined') return false
  const clean = String(targetPath || '').trim()
  if (!clean.startsWith('/') || clean.startsWith('//')) return false

  const w = window as AstrorderHostWindow
  if (typeof w.__astrorderNavigate === 'function') {
    try {
      const res = w.__astrorderNavigate(clean)
      if (res !== false) return true
    } catch {
      // fall through to postMessage
    }
  }

  if (window.parent && window.parent !== window) {
    try {
      window.parent.postMessage(
        { type: 'astrorder:navigate', path: clean, to: clean },
        resolveParentTargetOrigin(),
      )
      return true
    } catch {
      return false
    }
  }
  return false
}

export function postEmbedOpenSettingsToHost(detail?: { tab?: string; pluginId?: string }): boolean {
  if (typeof window === 'undefined') return false
  const tab = String(detail?.tab || '').trim()
  const pluginId = String(detail?.pluginId || '').trim()

  const w = window as AstrorderHostWindow
  if (typeof w.__astrorderOpenSettings === 'function') {
    try {
      const res = w.__astrorderOpenSettings(tab, pluginId)
      if (res !== false) return true
    } catch {
      // fall through to postMessage
    }
  }

  if (window.parent && window.parent !== window) {
    try {
      window.parent.postMessage(
        { type: 'astrorder:open-settings', tab, pluginId },
        resolveParentTargetOrigin(),
      )
      return true
    } catch {
      return false
    }
  }
  return false
}

export function postEmbedEscapeToHost(): boolean {
  if (typeof window === 'undefined') return false
  if (window.parent && window.parent !== window) {
    try {
      window.parent.postMessage(
        { type: 'astrorder:escape' },
        resolveParentTargetOrigin(),
      )
      return true
    } catch {
      return false
    }
  }
  return false
}
