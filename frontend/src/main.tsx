import { StrictMode } from 'react'
import { createRoot } from 'react-dom/client'
import '@mantine/core/styles.css'
import '@mantine/notifications/styles.css'
import { MantineProvider } from '@mantine/core'
import { notifications } from '@mantine/notifications'
import { DynamicIslandToastHost } from './components/DynamicIslandToastHost'
import { QueryClient, QueryClientProvider, notifyManager } from '@tanstack/react-query'
import { BrowserRouter } from 'react-router-dom'
import App from './app/App.tsx'
import { bootstrapBuiltinExtensions } from './features/extensions/bootstrapBuiltins'
import { startEsmPluginLoader } from './features/extensions/esmPluginLoader'
import { extensionRegistry } from './features/extensions/extensionRegistry'
import { useExtensionStore } from './features/extensions/extensionStore'
import { installPluginRuntimeBridge } from './features/extensions/runtimeBridge'
import {
  EXTERNAL_PLUGIN_PANEL_VIEWER_ID,
  PENDING_PLUGIN_CONFIG_SESSION_KEY,
  type OpenPluginConfigEventDetail,
  type OpenPluginPanelEventDetail,
} from './features/extensions/types'
import { installGlobalNativeHoldBlocker } from './features/mobile/mobileGestures'
import { useSidecarStore } from './features/sidecar/sidecarStore'
import './index.css'
import './workspaceVisuals.css'
import './brightWorkbench.css'
import './features/appearance/builtinSkins.css'
import './themeAccent.css'
import {
  appearanceRegistry,
  ICON_PACK_STORAGE_KEY,
  SKIN_PACK_STORAGE_KEY,
} from './features/appearance/appearanceRegistry'
import {
  OLED_DARK_STORAGE_KEY,
  applyOledDarkMode,
  applyThemePalette,
  readStoredOledDarkMode,
  readStoredThemePalette,
} from './themeAccent'
import { theme } from './theme'
import { startClientPerf } from './perf/clientPerf'
import { registerSW } from 'virtual:pwa-register'
import { createPwaUpdateHandlers, registerPwaUpdateTrigger } from './desktop/pwaUpdate'
import { isIOSNativeShell } from './domain/iosBridge'

installPluginRuntimeBridge()
applyThemePalette(readStoredThemePalette(), { persistLocal: false })
applyOledDarkMode(readStoredOledDarkMode(), { persistLocal: false })
installGlobalNativeHoldBlocker()
bootstrapBuiltinExtensions()
startEsmPluginLoader()

if (typeof window !== 'undefined') {
  window.addEventListener('storage', (event) => {
    if (
      event.key === 'astrorder:theme-palette' ||
      event.key === 'astrorder:theme-seed'
    ) {
      applyThemePalette(readStoredThemePalette(), { persistLocal: false })
    }
    if (event.key === OLED_DARK_STORAGE_KEY) {
      applyOledDarkMode(readStoredOledDarkMode(), { persistLocal: false })
    }
    if (event.key === SKIN_PACK_STORAGE_KEY || event.key === ICON_PACK_STORAGE_KEY) {
      appearanceRegistry.syncFromStorage()
    }
  })

  window.addEventListener('astrorder:open-settings', (event) => {
    const detail = (event as CustomEvent<{ tab?: string; pluginId?: string }>).detail
    const pluginId = detail?.pluginId?.trim()
    if (!pluginId) return
    try {
      sessionStorage.setItem(PENDING_PLUGIN_CONFIG_SESSION_KEY, pluginId)
    } catch {
      // ignore storage errors in private contexts
    }
    window.dispatchEvent(
      new CustomEvent<OpenPluginConfigEventDetail>('astrorder:open-plugin-config', {
        detail: { pluginId },
      }),
    )
  })

  window.addEventListener('astrorder:open-plugin-panel', (event) => {
    const detail = (event as CustomEvent<OpenPluginPanelEventDetail>).detail
    if (!detail?.pluginId || !detail?.panelId || !detail.session) return
    const builtinPanel = extensionRegistry.findBuiltinPanel(detail.pluginId, detail.panelId, detail.mediaType)
    const extPlugin = useExtensionStore.getState().getById(detail.pluginId)
    const extPanel = extPlugin?.contributes?.sidecar_panels?.find(
      (panel) => panel.id === detail.panelId || (detail.mediaType && panel.media_type === detail.mediaType),
    )
    useSidecarStore.getState().openPluginPanel(detail.pluginId, detail.panelId, {
      title: detail.title || builtinPanel?.panel.title || extPanel?.title || extPlugin?.name || detail.panelId,
      mediaType: detail.mediaType || builtinPanel?.panel.mediaType || extPanel?.media_type,
      viewerId: builtinPanel ? detail.pluginId : EXTERNAL_PLUGIN_PANEL_VIEWER_ID,
      sessionId: detail.session.id,
      agentId: detail.session.agent_id,
      workspacePath: detail.session.workspace || undefined,
      connectionId: detail.session.connection_id || undefined,
      params: detail.params,
    })
  })
}

if (typeof window !== 'undefined' && 'astrorderDesktop' in window) {
  document.documentElement.classList.add('is-desktop-app')
}

const isDesktopShell =
  typeof window !== 'undefined' &&
  ('astrorderDesktop' in window ||
    window.location.protocol === 'wails:' ||
    window.location.hostname === 'wails.localhost')

const isNativeIOSShell = isIOSNativeShell()
const isEmbeddedWebView = (() => {
  if (typeof window === 'undefined') return false
  try {
    const params = new URLSearchParams(window.location.search)
    const embed = (params.get('embed') || '').trim().toLowerCase()
    if (embed === '1' || embed === 'true') return true
    if (window.self !== window.top) return true
  } catch {
    return true
  }
  return false
})()

const isNonPwaStandaloneRoute = (() => {
  if (typeof window === 'undefined') return false
  const p = window.location.pathname || ''
  return (
    p === '/auth/qr' ||
    p.startsWith('/auth/qr/') ||
    p === '/qr-login' ||
    p.startsWith('/qr-login/') ||
    p === '/ext-page' ||
    p.startsWith('/ext-page/') ||
    p === '/sidecar-preview' ||
    p.startsWith('/sidecar-preview/') ||
    p === '/noosphere/voice' ||
    p.startsWith('/noosphere/voice/')
  )
})()

const cleanupLegacyServiceWorkers = () => {
  if (typeof navigator !== 'undefined' && 'serviceWorker' in navigator) {
    void navigator.serviceWorker
      .getRegistrations()
      .then((regs) => Promise.all(regs.map((r) => r.unregister())))
      .catch(() => {})
  }
  if (typeof caches !== 'undefined') {
    void caches
      .keys()
      .then((keys) =>
        Promise.all(
          keys
            .filter((k) => k.includes('workbox') || k.includes('astrorder'))
            .map((k) => caches.delete(k)),
        ),
      )
      .catch(() => {})
  }
}

if (import.meta.env.PROD && (isNativeIOSShell || isEmbeddedWebView || isNonPwaStandaloneRoute)) {
  // Native iOS shell, embedded desktop/iframe views, and standalone QR/plugin routes
  // must never keep a Workbox PWA SW (otherwise navigateFallback('/index.html') can
  // hijack ?embed=1 routes into recursive nesting or clash with the primary Web cleanup worker).
  cleanupLegacyServiceWorkers()
}

if (import.meta.env.PROD && !isDesktopShell && !isNativeIOSShell && !isEmbeddedWebView && !isNonPwaStandaloneRoute) {
  const probeAndRegisterSW = async () => {
    // In primary Web WASM mode the server disables /sw-astrorder.js (returning
    // X-Astrorder-SW-Disabled: 1 and a self-unregistering cleanup worker). Skip
    // registerSW() in that mode so /mobile and standalone React pages never
    // trigger a self-unregister reload loop or disrupt open desktop WASM tabs.
    try {
      const resp = await fetch('/sw-astrorder.js', {
        cache: 'no-store',
        credentials: 'same-origin',
      })
      if (!resp.ok || resp.headers.get('X-Astrorder-SW-Disabled') === '1') {
        cleanupLegacyServiceWorkers()
        return
      }
      const scriptText = await resp.text()
      if (scriptText.includes('self.registration.unregister()')) {
        cleanupLegacyServiceWorkers()
        return
      }
    } catch {
      return
    }

    const hadController = typeof navigator !== 'undefined' && Boolean(navigator.serviceWorker?.controller)
    let updateNotified = false
    let updateDeferredNoticeShown = false
    let reloading = false
    const reloadOnce = () => {
      if (reloading) return
      reloading = true
      window.location.reload()
    }
    const showUpdateNotification = (reloadAction: () => void, deferredByRecording = false) => {
      if (updateNotified && (!deferredByRecording || updateDeferredNoticeShown)) return
      const payload = {
        id: 'astrorder-pwa-update',
        color: deferredByRecording ? 'orange' : 'violet',
        autoClose: false as const,
        title: deferredByRecording ? '发现新版本（已暂停自动刷新）' : '发现新版本',
        message: (
          <div style={{ display: 'flex', alignItems: 'center', justifyContent: 'space-between', gap: 10, marginTop: 4 }}>
            <span>
              {deferredByRecording
                ? '检测到当前有进行中的录音，已跳过自动刷新，录音结束后可手动刷新生效'
                : '新版本已就绪，刷新即可生效'}
            </span>
            <button
              type="button"
              onClick={reloadAction}
              style={{
                flex: 'none',
                border: 0,
                borderRadius: 8,
                padding: '5px 11px',
                fontSize: 12,
                fontWeight: 600,
                cursor: 'pointer',
                background: 'var(--astr-accent, #7540bd)',
                color: 'var(--astr-accent-contrast, #ffffff)',
              }}
            >
              立即刷新
            </button>
          </div>
        ),
      }
      if (updateNotified) {
        notifications.update(payload)
      } else {
        notifications.show(payload)
      }
      updateNotified = true
      if (deferredByRecording) {
        updateDeferredNoticeShown = true
      }
    }

    let updateSW: (reloadPage?: boolean) => Promise<void> = async () => {}
    const pwaHandlers = createPwaUpdateHandlers({
      reload: reloadOnce,
      triggerUpdateSW: () => {
        void updateSW(true)
      },
      notifyUpdate: showUpdateNotification,
    })

    if (hadController && navigator.serviceWorker) {
      navigator.serviceWorker.addEventListener('controllerchange', () => {
        // Ignore transitions to null caused by unregistering a stale SW.
        if (!navigator.serviceWorker?.controller) return
        pwaHandlers.handleControllerChange()
      })
    }
    updateSW = registerSW({
      immediate: true,
      onNeedReload: pwaHandlers.handleNeedReload,
      onNeedRefresh: pwaHandlers.handleNeedRefresh,
      onRegisteredSW(_url, registration) {
        const checkUpdate = () => pwaHandlers.checkForUpdate(registration)
        document.addEventListener('visibilitychange', () => {
          if (document.visibilityState === 'visible') checkUpdate()
        })
        window.addEventListener('focus', checkUpdate)
        window.addEventListener('online', checkUpdate)
      },
    })
    registerPwaUpdateTrigger(updateSW)
  }

  void probeAndRegisterSW()
}


// Coalesce bursty TanStack Query observer notifications (e.g. 15+ queries resolving
// within a few ms on session switch) into a single animation frame when visible,
// preventing back-to-back synchronous React renders inside setTimeout(0) LoAF bursts.
notifyManager.setScheduler((cb) => {
  if (typeof window !== 'undefined' && typeof window.requestAnimationFrame === 'function' && document.visibilityState === 'visible') {
    window.requestAnimationFrame(() => cb())
    return
  }
  setTimeout(cb, 0)
})

const queryClient = new QueryClient({
  defaultOptions: {
    queries: {
      gcTime: 1000 * 60 * 60 * 24,
      refetchOnWindowFocus: false,
      refetchOnReconnect: false,
    },
  },
})

startClientPerf({
  getQueryStats: () => {
    const all = queryClient.getQueryCache().getAll()
    let active = 0
    let fetching = 0
    for (const q of all) {
      if (q.getObserversCount() > 0) active++
      if (q.state.fetchStatus === 'fetching') fetching++
    }
    return { total: all.length, active, fetching }
  },
})


const rootEl = document.getElementById('root')!
const staticSplash = document.getElementById('app-splash-root')
if (staticSplash) {
  staticSplash.remove()
}

createRoot(rootEl).render(
  <StrictMode>
    <MantineProvider theme={theme} defaultColorScheme="light">
      <QueryClientProvider client={queryClient}>
        <BrowserRouter>
          <DynamicIslandToastHost />
          <App />
        </BrowserRouter>
      </QueryClientProvider>
    </MantineProvider>
  </StrictMode>,
)
