import { afterEach, describe, expect, it, vi } from 'vitest'
import {
  isAutoReloadOnPwaUpdatePending,
  refreshAndReloadAfterAppUpdate,
  registerPwaUpdateTrigger,
  setAutoReloadOnPwaUpdatePending,
} from './pwaUpdate'

afterEach(() => {
  setAutoReloadOnPwaUpdatePending(false)
  vi.restoreAllMocks()
  vi.unstubAllGlobals()
})

describe('refreshAndReloadAfterAppUpdate', () => {
  it('forces SW update, activates waiting worker via registered updateSW, and reloads once', async () => {
    const update = vi.fn().mockResolvedValue(undefined)
    const updateSW = vi.fn().mockResolvedValue(undefined)
    const reload = vi.fn()
    let controllerListener: (() => void) | null = null

    vi.stubGlobal('navigator', {
      serviceWorker: {
        addEventListener: vi.fn((event: string, fn: () => void) => {
          if (event === 'controllerchange') controllerListener = fn
        }),
        removeEventListener: vi.fn(),
        getRegistration: vi.fn().mockResolvedValue({
          update,
          waiting: { postMessage: vi.fn() },
        }),
      },
    })

    registerPwaUpdateTrigger(async (flag) => {
      await updateSW(flag)
      controllerListener?.()
    })

    await refreshAndReloadAfterAppUpdate({ timeoutMs: 200, reload })

    expect(isAutoReloadOnPwaUpdatePending()).toBe(true)
    expect(update).toHaveBeenCalledTimes(1)
    expect(updateSW).toHaveBeenCalledWith(true)
    expect(reload).toHaveBeenCalledTimes(1)
  })

  it('reloads directly when no service worker API is available', async () => {
    const reload = vi.fn()
    vi.stubGlobal('navigator', {})

    await refreshAndReloadAfterAppUpdate({ timeoutMs: 100, reload })

    expect(reload).toHaveBeenCalledTimes(1)
  })
})
