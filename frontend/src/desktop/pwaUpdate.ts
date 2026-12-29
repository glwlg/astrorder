import { hasActiveRecording } from '../domain/recordingGuard'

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
  /** Force reload even when an active recording is in progress (e.g. explicit manual refresh click). */
  force?: boolean
  /** Custom active-recording check (primarily for unit tests). */
  isRecordingActive?: () => boolean
}

export interface RefreshPwaResult {
  reloaded: boolean
  deferredReason?: 'recording'
}

export interface PwaUpdateHandlerDeps {
  reload: () => void
  triggerUpdateSW: () => void
  notifyUpdate: (reloadAction: () => void, deferredByRecording: boolean) => void
  isRecordingActive?: () => boolean
}

export interface PwaUpdateHandlers {
  handleControllerChange: () => void
  handleNeedReload: () => void
  handleNeedRefresh: () => void
  checkForUpdate: (registration: Pick<ServiceWorkerRegistration, 'update'> | undefined) => void
}

/**
 * Builds recording-aware Service Worker update handlers for the web/PWA shell.
 * When an audio recording is in progress, automatic page reloads and background
 * SW update checks are suppressed so active recordings are never interrupted.
 */
export function createPwaUpdateHandlers(deps: PwaUpdateHandlerDeps): PwaUpdateHandlers {
  const checkRecording = deps.isRecordingActive ?? hasActiveRecording

  const handleControllerChange = () => {
    if (checkRecording()) {
      autoReloadPending = false
      deps.notifyUpdate(deps.reload, true)
      return
    }
    if (autoReloadPending) {
      deps.reload()
      return
    }
    deps.notifyUpdate(deps.reload, false)
  }

  const handleNeedReload = () => {
    if (checkRecording()) {
      autoReloadPending = false
      deps.notifyUpdate(deps.reload, true)
      return
    }
    deps.reload()
  }

  const handleNeedRefresh = () => {
    if (checkRecording()) {
      autoReloadPending = false
      deps.notifyUpdate(deps.triggerUpdateSW, true)
      return
    }
    if (autoReloadPending) {
      deps.triggerUpdateSW()
      return
    }
    deps.notifyUpdate(deps.triggerUpdateSW, false)
  }

  const checkForUpdate = (registration: Pick<ServiceWorkerRegistration, 'update'> | undefined) => {
    if (checkRecording()) return
    void registration?.update()
  }

  return {
    handleControllerChange,
    handleNeedReload,
    handleNeedRefresh,
    checkForUpdate,
  }
}

/**
 * Forces the PWA Service Worker (if any) to check for a newly deployed bundle,
 * activates any waiting worker, and reloads the page cleanly so the updated
 * frontend assets take effect immediately without manual user refresh.
 *
 * Unless `force: true` is set, automatic reload is skipped when any recording is
 * in progress so active audio capture is never interrupted.
 */
export async function refreshAndReloadAfterAppUpdate(
  options: RefreshPwaOptions = {},
): Promise<RefreshPwaResult> {
  const timeoutMs = options.timeoutMs ?? 3500
  const doReload = options.reload ?? (() => window.location.reload())
  const force = Boolean(options.force)
  const checkRecording = options.isRecordingActive ?? hasActiveRecording

  if (!force && checkRecording()) {
    autoReloadPending = false
    return { reloaded: false, deferredReason: 'recording' }
  }

  autoReloadPending = true
  let reloaded = false
  let deferredByRecording = false
  const reloadOnce = () => {
    if (reloaded) return
    if (!force && checkRecording()) {
      deferredByRecording = true
      autoReloadPending = false
      return
    }
    reloaded = true
    doReload()
  }

  const sw = typeof navigator !== 'undefined' ? navigator.serviceWorker : undefined
  if (!sw) {
    reloadOnce()
    return deferredByRecording && !reloaded
      ? { reloaded: false, deferredReason: 'recording' }
      : { reloaded }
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

      if (!force && checkRecording()) {
        deferredByRecording = true
        autoReloadPending = false
        return { reloaded: false, deferredReason: 'recording' }
      }

      const activateWaiting = async () => {
        if (!force && checkRecording()) {
          deferredByRecording = true
          autoReloadPending = false
          return
        }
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
  return deferredByRecording && !reloaded
    ? { reloaded: false, deferredReason: 'recording' }
    : { reloaded }
}
