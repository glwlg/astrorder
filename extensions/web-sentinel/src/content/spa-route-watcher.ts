/**
 * Lightweight SPA route change watcher for Web Sentinel content scripts.
 *
 * Monitors `popstate`, `hashchange`, optional same-world `history.pushState` /
 * `history.replaceState` calls, plus external change notifications relayed from
 * MAIN-world `network-hook.ts` (over the private MessageChannel port) and from
 * the background service worker (`chrome.tabs.onUpdated` `changeInfo.url`).
 *
 * Deduplicates consecutive notifications for the same href so simultaneous
 * signals from pushState + tabs.onUpdated only trigger one rule reload.
 */
export interface SpaRouteWatcherOptions {
  /** Whether to hook `win.history.pushState` / `replaceState` directly. Defaults to true. */
  hookHistory?: boolean
  /** Custom href reader (defaults to `() => win.location.href`). */
  getHref?: () => string
}

export interface SpaRouteWatcher {
  /** Call when an external signal (MAIN-world hook or Service Worker `tabs.onUpdated`) reports a possible URL change. */
  notifyPossibleChange: (explicitHref?: string) => boolean
  /** Returns the last observed href. */
  getLastHref: () => string
  /** Detaches all listeners and restores any wrapped history methods. */
  destroy: () => void
}

export function createSpaRouteWatcher(
  win: Window,
  onRouteChange: (nextHref: string, prevHref: string) => void,
  opts?: SpaRouteWatcherOptions,
): SpaRouteWatcher {
  const readHref = (): string => {
    try {
      return opts?.getHref ? opts.getHref() : win.location?.href || ''
    } catch {
      return ''
    }
  }

  let destroyed = false
  let lastHref = readHref()

  const checkAndNotify = (explicitHref?: string): boolean => {
    if (destroyed) return false
    const currentHref = readHref()
    const nextHref = currentHref || (explicitHref || '').trim()
    if (!nextHref || nextHref === lastHref) {
      return false
    }
    const prevHref = lastHref
    lastHref = nextHref
    try {
      onRouteChange(nextHref, prevHref)
    } catch {
      // Never let callback errors break host navigation
    }
    return true
  }

  const handlePopOrHash = () => {
    checkAndNotify()
  }

  try {
    win.addEventListener('popstate', handlePopOrHash)
    win.addEventListener('hashchange', handlePopOrHash)
  } catch {
    // ignore restricted environments
  }

  let restoreHistory: (() => void) | null = null
  if (opts?.hookHistory !== false && win.history) {
    try {
      const historyObj = win.history
      const origPushState = historyObj.pushState
      const origReplaceState = historyObj.replaceState
      if (typeof origPushState === 'function' && typeof origReplaceState === 'function') {
        const wrappedPushState: History['pushState'] = function (this: History, ...args) {
          const ret = origPushState.apply(this, args)
          checkAndNotify()
          return ret
        }
        const wrappedReplaceState: History['replaceState'] = function (this: History, ...args) {
          const ret = origReplaceState.apply(this, args)
          checkAndNotify()
          return ret
        }
        historyObj.pushState = wrappedPushState
        historyObj.replaceState = wrappedReplaceState
        restoreHistory = () => {
          try {
            if (historyObj.pushState === wrappedPushState) {
              historyObj.pushState = origPushState
            }
            if (historyObj.replaceState === wrappedReplaceState) {
              historyObj.replaceState = origReplaceState
            }
          } catch {
            // ignore
          }
        }
      }
    } catch {
      // ignore read-only history objects
    }
  }

  return {
    notifyPossibleChange: (explicitHref?: string) => checkAndNotify(explicitHref),
    getLastHref: () => lastHref,
    destroy: () => {
      if (destroyed) return
      destroyed = true
      try {
        win.removeEventListener('popstate', handlePopOrHash)
        win.removeEventListener('hashchange', handlePopOrHash)
      } catch {
        // ignore
      }
      if (restoreHistory) {
        restoreHistory()
        restoreHistory = null
      }
    },
  }
}
