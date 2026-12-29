import { afterEach, describe, expect, it, vi } from 'vitest'
import {
  acquireRecordingLock,
  clearActiveRecordingLocksForTests,
  hasActiveRecording,
} from '../domain/recordingGuard'
import { useMeetingSessionStore } from '../features/meetings/meetingSessionStore'
import {
  createPwaUpdateHandlers,
  isAutoReloadOnPwaUpdatePending,
  refreshAndReloadAfterAppUpdate,
  registerPwaUpdateTrigger,
  setAutoReloadOnPwaUpdatePending,
} from './pwaUpdate'

afterEach(() => {
  setAutoReloadOnPwaUpdatePending(false)
  clearActiveRecordingLocksForTests()
  useMeetingSessionStore.getState()._resetForTests()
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

    const res = await refreshAndReloadAfterAppUpdate({ timeoutMs: 200, reload })

    expect(res).toEqual({ reloaded: true })
    expect(isAutoReloadOnPwaUpdatePending()).toBe(true)
    expect(update).toHaveBeenCalledTimes(1)
    expect(updateSW).toHaveBeenCalledWith(true)
    expect(reload).toHaveBeenCalledTimes(1)
  })

  it('reloads directly when no service worker API is available', async () => {
    const reload = vi.fn()
    vi.stubGlobal('navigator', {})

    const res = await refreshAndReloadAfterAppUpdate({ timeoutMs: 100, reload })

    expect(res).toEqual({ reloaded: true })
    expect(reload).toHaveBeenCalledTimes(1)
  })

  it('skips automatic reload when a meeting recording is active', async () => {
    const update = vi.fn().mockResolvedValue(undefined)
    const reload = vi.fn()
    vi.stubGlobal('navigator', {
      serviceWorker: {
        addEventListener: vi.fn(),
        removeEventListener: vi.fn(),
        getRegistration: vi.fn().mockResolvedValue({ update }),
      },
    })

    useMeetingSessionStore.setState({ recordState: 'recording' })
    expect(hasActiveRecording()).toBe(true)

    const res = await refreshAndReloadAfterAppUpdate({ timeoutMs: 100, reload })

    expect(res).toEqual({ reloaded: false, deferredReason: 'recording' })
    expect(isAutoReloadOnPwaUpdatePending()).toBe(false)
    expect(update).not.toHaveBeenCalled()
    expect(reload).not.toHaveBeenCalled()
  })

  it('aborts reload if a recording starts while waiting for SW update', async () => {
    let recording = false
    const reload = vi.fn()
    const updateSW = vi.fn().mockResolvedValue(undefined)
    const update = vi.fn(async () => {
      recording = true
    })

    vi.stubGlobal('navigator', {
      serviceWorker: {
        addEventListener: vi.fn(),
        removeEventListener: vi.fn(),
        getRegistration: vi.fn().mockResolvedValue({
          update,
          waiting: { postMessage: vi.fn() },
        }),
      },
    })
    registerPwaUpdateTrigger(updateSW)

    const res = await refreshAndReloadAfterAppUpdate({
      timeoutMs: 100,
      reload,
      isRecordingActive: () => recording,
    })

    expect(res).toEqual({ reloaded: false, deferredReason: 'recording' })
    expect(update).toHaveBeenCalledTimes(1)
    expect(updateSW).not.toHaveBeenCalled()
    expect(reload).not.toHaveBeenCalled()
    expect(isAutoReloadOnPwaUpdatePending()).toBe(false)
  })

  it('still reloads when force=true even if a recording is active (explicit user refresh)', async () => {
    const reload = vi.fn()
    vi.stubGlobal('navigator', {})
    useMeetingSessionStore.setState({ recordState: 'recording' })

    const res = await refreshAndReloadAfterAppUpdate({ timeoutMs: 100, reload, force: true })

    expect(res).toEqual({ reloaded: true })
    expect(reload).toHaveBeenCalledTimes(1)
  })
})

describe('createPwaUpdateHandlers', () => {
  it('blocks onNeedReload, controllerchange, onNeedRefresh, and checkForUpdate while recording is active', () => {
    const reload = vi.fn()
    const triggerUpdateSW = vi.fn()
    const notifyUpdate = vi.fn()
    const regUpdate = vi.fn().mockResolvedValue(undefined)

    const handlers = createPwaUpdateHandlers({
      reload,
      triggerUpdateSW,
      notifyUpdate,
    })

    // 1. Meeting recording active (including paused / starting / stopping / finalizingSummary)
    for (const patch of [
      { recordState: 'starting' as const, finalizingSummary: false },
      { recordState: 'recording' as const, finalizingSummary: false },
      { recordState: 'paused' as const, finalizingSummary: false },
      { recordState: 'stopping' as const, finalizingSummary: false },
      { recordState: 'idle' as const, finalizingSummary: true },
    ]) {
      useMeetingSessionStore.setState(patch)
      setAutoReloadOnPwaUpdatePending(true)

      handlers.checkForUpdate({ update: regUpdate })
      handlers.handleNeedReload()
      handlers.handleControllerChange()
      handlers.handleNeedRefresh()

      expect(regUpdate).not.toHaveBeenCalled()
      expect(reload).not.toHaveBeenCalled()
      expect(triggerUpdateSW).not.toHaveBeenCalled()
      expect(isAutoReloadOnPwaUpdatePending()).toBe(false)
      expect(notifyUpdate).toHaveBeenLastCalledWith(expect.any(Function), true)
    }

    // 2. Scoped lock (voice input / BLE remote voice / mobile live duplex)
    useMeetingSessionStore.setState({ recordState: 'idle', finalizingSummary: false })
    const release = acquireRecordingLock('voice-input:chat')
    expect(hasActiveRecording()).toBe(true)

    handlers.handleNeedReload()
    handlers.checkForUpdate({ update: regUpdate })
    expect(reload).not.toHaveBeenCalled()
    expect(regUpdate).not.toHaveBeenCalled()

    // 3. After lock released, auto-reload and update check work normally again
    release()
    expect(hasActiveRecording()).toBe(false)

    handlers.checkForUpdate({ update: regUpdate })
    expect(regUpdate).toHaveBeenCalledTimes(1)

    handlers.handleNeedReload()
    expect(reload).toHaveBeenCalledTimes(1)
  })

  it('auto-reloads on controllerchange and onNeedRefresh when autoReloadPending is true and no recording is active', () => {
    const reload = vi.fn()
    const triggerUpdateSW = vi.fn()
    const notifyUpdate = vi.fn()

    const handlers = createPwaUpdateHandlers({
      reload,
      triggerUpdateSW,
      notifyUpdate,
    })

    setAutoReloadOnPwaUpdatePending(true)
    handlers.handleControllerChange()
    handlers.handleNeedRefresh()

    expect(reload).toHaveBeenCalledTimes(1)
    expect(triggerUpdateSW).toHaveBeenCalledTimes(1)
    expect(notifyUpdate).not.toHaveBeenCalled()
  })
})
