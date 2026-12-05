// @vitest-environment jsdom
import { beforeAll, beforeEach, describe, expect, it, vi } from 'vitest'

const BYPASS_KEY = '__ASTRORDER_SENTINEL_BYPASS_BEFOREUNLOAD_UNTIL__'
const origAddEventListener = window.addEventListener
const origRemoveEventListener = window.removeEventListener

describe('network-hook scoped beforeunload bypass', () => {
  beforeAll(async () => {
    await import('./network-hook')
  })

  it('does NOT monkey-patch window.addEventListener or window.removeEventListener', () => {
    expect(window.addEventListener).toBe(origAddEventListener)
    expect(window.removeEventListener).toBe(origRemoveEventListener)
  })

  beforeEach(() => {
    delete (window as unknown as Record<string, unknown>)[BYPASS_KEY]
  })

  it('allows normal user beforeunload handlers when bypass window is inactive', () => {
    const fn = vi.fn((e: Event) => e.preventDefault())
    window.addEventListener('beforeunload', fn)
    try {
      const ev = new Event('beforeunload', { cancelable: true })
      window.dispatchEvent(ev)
      expect(fn).toHaveBeenCalledTimes(1)
      expect(ev.defaultPrevented).toBe(true)
    } finally {
      window.removeEventListener('beforeunload', fn)
    }
  })

  it('skips host beforeunload handlers during extension silent-reload window and restores afterward', () => {
    const fn = vi.fn((e: Event) => e.preventDefault())
    const objListener = { handleEvent: vi.fn((e: Event) => e.preventDefault()) }
    window.addEventListener('beforeunload', fn)
    window.addEventListener('beforeunload', objListener)
    try {
      ;(window as unknown as Record<string, unknown>)[BYPASS_KEY] = Date.now() + 10_000
      const evBypassed = new Event('beforeunload', { cancelable: true })
      window.dispatchEvent(evBypassed)
      expect(fn).not.toHaveBeenCalled()
      expect(objListener.handleEvent).not.toHaveBeenCalled()
      expect(evBypassed.defaultPrevented).toBe(false)

      // Once expired, normal host protection resumes
      ;(window as unknown as Record<string, unknown>)[BYPASS_KEY] = Date.now() - 1
      const evNormal = new Event('beforeunload', { cancelable: true })
      window.dispatchEvent(evNormal)
      expect(fn).toHaveBeenCalledTimes(1)
      expect(objListener.handleEvent).toHaveBeenCalledTimes(1)
      expect(evNormal.defaultPrevented).toBe(true)
    } finally {
      window.removeEventListener('beforeunload', fn)
      window.removeEventListener('beforeunload', objListener)
    }
  })

  it('preserves removeEventListener identity for wrapped beforeunload listeners', () => {
    const fn = vi.fn()
    window.addEventListener('beforeunload', fn)
    window.removeEventListener('beforeunload', fn)
    window.dispatchEvent(new Event('beforeunload', { cancelable: true }))
    expect(fn).not.toHaveBeenCalled()
  })
})
