type UpdateSWFn = (reloadPage?: boolean) => Promise<void>

let registeredUpdateSW: UpdateSWFn | null = null
let autoReloadPending = false

export function registerPwaUpdateTrigger(updateSW: UpdateSWFn): void {
  registeredUpdateSW = updateSW
}

export function isAutoReloadOnPwaUpdatePending(): boolean {
  return autoReloadPending
}

export function setAutoReloadOnPwaUpdatePending(pending: boolean): void {
  autoReloadPending = pending
}

export interface RefreshPwaOptions {
  /** Maximum milliseconds to wait for a newly installed service worker before forcing reload. */
  timeoutMs?: number
  /** Custom reload callback (primarily for unit tests). */
  reload?: () => void
}

/**
 * Forces the PWA Service Worker (if any) to check for a newly deployed bundle,
 * activates any waiting worker, and reloads the page cleanly so the updated
 * frontend assets take effect immediately without manual user refresh.
 */
export async function refreshAndReloadAfterAppUpdate(options: RefreshPwaOptions = {}): Promise<void> {
  const timeoutMs = options.timeoutMs ?? 3500
  const doReload = options.reload ?? (() => window.location.reload())

  autoReloadPending = true
  let reloaded = false
  const reloadOnce = () => {
    if (reloaded) return
    reloaded = true
    doReload()
  }

  const sw = typeof navigator !== 'undefined' ? navigator.serviceWorker : undefined
  if (!sw) {
    reloadOnce()
    return
  }

  const onControllerChange = () => {
    reloadOnce()
  }
  sw.addEventListener?.('controllerchange', onControllerChange)

  try {
    const registration = await sw.getRegistration?.()
    if (registration) {
      await Promise.race([
        registration.update().catch(() => undefined),
        new Promise((resolve) => window.setTimeout(resolve, Math.min(timeoutMs, 2000))),
      ])

      const activateWaiting = async () => {
        if (registeredUpdateSW) {
          await registeredUpdateSW(true).catch(() => undefined)
        } else {
          registration.waiting?.postMessage?.({ type: 'SKIP_WAITING' })
        }
      }

      if (registration.waiting) {
        await activateWaiting()
      } else if (registration.installing) {
        const worker = registration.installing
        await new Promise<void>((resolve) => {
          const timer = window.setTimeout(resolve, timeoutMs)
          const onStateChange = () => {
            if (worker.state === 'installed') {
              void activateWaiting().finally(() => {
                window.clearTimeout(timer)
                resolve()
              })
            } else if (worker.state === 'activated' || worker.state === 'redundant') {
              window.clearTimeout(timer)
              resolve()
            }
          }
          worker.addEventListener?.('statechange', onStateChange)
        })
      }
    }
  } catch {
    // Fall through to direct reload below.
  } finally {
    sw.removeEventListener?.('controllerchange', onControllerChange)
  }

  reloadOnce()
}
