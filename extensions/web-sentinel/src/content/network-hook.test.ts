// @vitest-environment jsdom
import { beforeAll, beforeEach, describe, expect, it, vi } from 'vitest'

const BYPASS_KEY = '__ASTRORDER_SENTINEL_BYPASS_BEFOREUNLOAD_UNTIL__'
const origAddEventListener = window.addEventListener
const origRemoveEventListener = window.removeEventListener
const mockOrigFetch = vi.fn()

describe('network-hook scoped beforeunload bypass & activity tracking', () => {
  beforeAll(async () => {
    window.fetch = mockOrigFetch as unknown as typeof window.fetch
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

  it('posts __astrorderSentinelNetActivity start/end events for XMLHttpRequest without breaking host XHR', async () => {
    const activityEvents: Array<Record<string, unknown>> = []
    const onMsg = (ev: MessageEvent) => {
      if (ev.data && typeof ev.data === 'object' && ev.data.__astrorderSentinelNetActivity === 1) {
        activityEvents.push(ev.data as Record<string, unknown>)
      }
    }
    window.addEventListener('message', onMsg)
    try {
      const xhr = new XMLHttpRequest()
      xhr.open('POST', 'http://10.10.10.32:48080/api/workflow/submit')
      // Stub send behavior by dispatching loadend after calling wrapped send with mocked origSend failure/abort
      xhr.addEventListener('error', () => {})
      try {
        xhr.send('requestid=123')
      } catch {
        // jsdom may reject cross-origin/unreachable send synchronously
      }
      xhr.abort()
      await new Promise((r) => setTimeout(r, 30))

      const starts = activityEvents.filter((e) => e.phase === 'start' && e.method === 'POST')
      const ends = activityEvents.filter((e) => e.phase === 'end' && e.method === 'POST')
      expect(starts.length).toBeGreaterThanOrEqual(1)
      expect(ends.length).toBeGreaterThanOrEqual(1)
      expect(String(starts[0].url)).toContain('/api/workflow/submit')
    } finally {
      window.removeEventListener('message', onMsg)
    }
  })

  it('posts __astrorderSentinelNetActivity start/end + snippet for fetch() mutations and preserves __astrorderSentinelNet', async () => {
    const activityEvents: Array<Record<string, unknown>> = []
    const netEvents: Array<Record<string, unknown>> = []
    const onMsg = (ev: MessageEvent) => {
      if (!ev.data || typeof ev.data !== 'object') return
      if (ev.data.__astrorderSentinelNetActivity === 1) activityEvents.push(ev.data as Record<string, unknown>)
      if (ev.data.__astrorderSentinelNet === 1) netEvents.push(ev.data as Record<string, unknown>)
    }
    window.addEventListener('message', onMsg)
    try {
      const body = '{"api_status":true,"msg":"ok"}'
      mockOrigFetch.mockResolvedValueOnce({
        url: 'http://10.10.10.32:48080/api/workflow/reqform/requestOperation',
        status: 200,
        ok: true,
        headers: new Headers({ 'content-type': 'application/json' }),
        clone: () => ({ text: async () => body }),
      })

      const resp = await window.fetch('http://10.10.10.32:48080/api/workflow/reqform/requestOperation', {
        method: 'POST',
        body: 'requestid=42',
      })
      expect(resp.status).toBe(200)
      await new Promise((r) => setTimeout(r, 30))

      const starts = activityEvents.filter((e) => e.phase === 'start' && e.method === 'POST')
      const ends = activityEvents.filter((e) => e.phase === 'end' && e.method === 'POST')
      expect(starts.length).toBe(1)
      expect(ends.length).toBe(1)
      expect(ends[0].ok).toBe(true)
      expect(ends[0].status).toBe(200)
      expect(ends[0].snippet).toBe(body)
      expect(netEvents.length).toBe(1)
      expect(netEvents[0].bodyText).toBe(body)

      // Network failure still emits paired end event so inFlightCount never leaks
      mockOrigFetch.mockRejectedValueOnce(new Error('Failed to fetch'))
      await expect(
        window.fetch('http://10.10.10.32:48080/api/workflow/fail', { method: 'POST' }),
      ).rejects.toThrow('Failed to fetch')
      await new Promise((r) => setTimeout(r, 20))

      const failEnds = activityEvents.filter(
        (e) => e.phase === 'end' && String(e.url).includes('/api/workflow/fail'),
      )
      expect(failEnds.length).toBe(1)
      expect(failEnds[0].ok).toBe(false)
      expect(failEnds[0].status).toBe(0)
    } finally {
      window.removeEventListener('message', onMsg)
    }
  })
})
