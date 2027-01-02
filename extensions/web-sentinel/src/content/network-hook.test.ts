// @vitest-environment jsdom
import { beforeAll, beforeEach, describe, expect, it, vi } from 'vitest'

const BYPASS_KEY = '__ASTRORDER_SENTINEL_BYPASS_BEFOREUNLOAD_UNTIL__'
const origAddEventListener = window.addEventListener
const origRemoveEventListener = window.removeEventListener
const mockOrigFetch = vi.fn()

describe('network-hook scoped beforeunload bypass, activity tracking & MAIN-world isolation', () => {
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

  it('never calls window.postMessage with wildcard "*" and never broadcasts full JSON bodies to MAIN world', async () => {
    const postMessageSpy = vi.spyOn(window, 'postMessage')
    const mainWorldNetEvents: Array<Record<string, unknown>> = []
    const mainWorldActivityEvents: Array<Record<string, unknown>> = []
    const onMsg = (ev: MessageEvent) => {
      if (!ev.data || typeof ev.data !== 'object') return
      if (ev.data.__astrorderSentinelNet === 1) mainWorldNetEvents.push(ev.data as Record<string, unknown>)
      if (ev.data.__astrorderSentinelNetActivity === 1) mainWorldActivityEvents.push(ev.data as Record<string, unknown>)
    }
    window.addEventListener('message', onMsg)
    try {
      const body = '{"api_status":true,"access_token":"secret-tok-999","msg":"ok"}'
      mockOrigFetch.mockResolvedValueOnce({
        url: 'http://10.10.10.32:48080/api/workflow/reqform/requestOperation?token=url-secret-123',
        status: 200,
        ok: true,
        headers: new Headers({ 'content-type': 'application/json' }),
        clone: () => ({ text: async () => body }),
      })

      const resp = await window.fetch('http://10.10.10.32:48080/api/workflow/reqform/requestOperation?token=url-secret-123', {
        method: 'POST',
        headers: {
          Authorization: 'Bearer super-secret-jwt-token',
          'X-API-Key': 'api-key-12345',
          'X-CSRF-Token': 'csrf-999',
          'Content-Type': 'application/json',
        },
        body: '{"requestid":42,"password":"my-password-123"}',
      })
      expect(resp.status).toBe(200)
      await new Promise((r) => setTimeout(r, 30))

      // Every window.postMessage call MUST use exact window.location.origin, NEVER '*'
      for (const call of postMessageSpy.mock.calls) {
        expect(call[1]).not.toBe('*')
        expect(call[1]).toBe(window.location.origin)
      }

      // Full JSON bodies MUST NOT leak onto window.postMessage before private bridge connection
      expect(mainWorldNetEvents.length).toBe(0)

      // Activity events still track start/end for mutations, with sensitive URL/snippet fields redacted
      const starts = mainWorldActivityEvents.filter((e) => e.phase === 'start' && e.method === 'POST')
      const ends = mainWorldActivityEvents.filter((e) => e.phase === 'end' && e.method === 'POST')
      expect(starts.length).toBeGreaterThanOrEqual(1)
      expect(ends.length).toBeGreaterThanOrEqual(1)
      expect(String(ends[0].url)).not.toContain('url-secret-123')
      expect(String(ends[0].snippet)).not.toContain('secret-tok-999')
    } finally {
      window.removeEventListener('message', onMsg)
      postMessageSpy.mockRestore()
    }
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

  it('delivers sanitized network events & replays privately over MessageChannel, stripping auth headers and staying invisible to window listeners', async () => {
    const channel = new MessageChannel()
    const portNetEvents: Array<Record<string, unknown>> = []
    const portActivityEvents: Array<Record<string, unknown>> = []
    const portReplayRes: Array<Record<string, unknown>> = []
    const leakedToWindow: Array<Record<string, unknown>> = []

    channel.port1.onmessage = (ev: MessageEvent) => {
      const d = ev.data as Record<string, unknown>
      if (!d || typeof d !== 'object') return
      if (d.__astrorderSentinelNet === 1) portNetEvents.push(d)
      if (d.__astrorderSentinelNetActivity === 1) portActivityEvents.push(d)
      if (d.__astrorderSentinelReplayRes === 1) portReplayRes.push(d)
    }
    channel.port1.start()

    const onWindowMsg = (ev: MessageEvent) => {
      const d = ev.data as Record<string, unknown> | null
      if (!d || typeof d !== 'object') return
      if (d.__astrorderSentinelNet === 1 || d.__astrorderSentinelNetActivity === 1 || d.__astrorderSentinelReplayRes === 1) {
        leakedToWindow.push(d)
      }
    }
    window.addEventListener('message', onWindowMsg)

    try {
      // Connect private MessageChannel port with captureBodies=true
      // (jsdom's window.postMessage drops the transfer array, so dispatch a MessageEvent with ports directly)
      window.dispatchEvent(
        new MessageEvent('message', {
          data: { __astrorderSentinelBridgeInit: 1, captureBodies: true },
          origin: window.location.origin,
          source: window,
          ports: [channel.port2],
        }),
      )
      await new Promise((r) => setTimeout(r, 20))
      portNetEvents.length = 0
      portActivityEvents.length = 0
      leakedToWindow.length = 0

      const body = '{"api_status":true,"msg":"ok","access_token":"resp-secret-777"}'
      mockOrigFetch.mockResolvedValueOnce({
        url: 'http://10.10.10.32:48080/api/workflow/reqform/requestOperation?api_key=query-secret-888',
        status: 200,
        ok: true,
        headers: new Headers({ 'content-type': 'application/json' }),
        clone: () => ({ text: async () => body }),
      })

      const resp = await window.fetch('http://10.10.10.32:48080/api/workflow/reqform/requestOperation?api_key=query-secret-888', {
        method: 'POST',
        headers: {
          Authorization: 'Bearer secret-bearer-123456',
          'Proxy-Authorization': 'Basic dXNlcjpwYXNz',
          'X-Auth-Token': 'x-auth-secret',
          'X-API-Key': 'x-api-key-secret',
          'X-CSRF-Token': 'x-csrf-secret',
          'X-Custom-JWT': 'eyJhbGciOiJIUzI1NiIsInR5cCI6IkpXVCJ9.eyJzdWIiOiIxMjM0NTY3ODkwIn0.dozjgNryP4J3jVmNHl0w5N_XgL0n3I9PlFUP0THsR8U',
          Accept: 'application/json',
          'Content-Type': 'application/json',
        },
        body: '{"requestid":42,"password":"super-secret-password"}',
      })
      expect(resp.status).toBe(200)
      await new Promise((r) => setTimeout(r, 30))

      // ZERO events leaked to MAIN world window.addEventListener('message')
      expect(leakedToWindow.length).toBe(0)

      // Private MessagePort received sanitized net & activity events
      expect(portNetEvents.length).toBe(1)
      const headers = portNetEvents[0].requestHeaders as Record<string, string>
      expect(headers).toEqual({
        Accept: 'application/json',
        'Content-Type': 'application/json',
      })
      expect(String(portNetEvents[0].url)).not.toContain('query-secret-888')
      expect(String(portNetEvents[0].requestBody)).not.toContain('super-secret-password')
      expect(String(portNetEvents[0].bodyText)).not.toContain('resp-secret-777')
      expect(String(portNetEvents[0].bodyText)).toContain('"api_status":true')

      const starts = portActivityEvents.filter((e) => e.phase === 'start' && e.method === 'POST')
      const ends = portActivityEvents.filter((e) => e.phase === 'end' && e.method === 'POST')
      expect(starts.length).toBe(1)
      expect(ends.length).toBe(1)
      expect(ends[0].ok).toBe(true)
      expect(ends[0].status).toBe(200)

      // Network failure still emits paired end event over private port so inFlightCount never leaks
      mockOrigFetch.mockRejectedValueOnce(new Error('Failed to fetch'))
      await expect(
        window.fetch('http://10.10.10.32:48080/api/workflow/fail', { method: 'POST' }),
      ).rejects.toThrow('Failed to fetch')
      await new Promise((r) => setTimeout(r, 20))
      const failEnds = portActivityEvents.filter(
        (e) => e.phase === 'end' && String(e.url).includes('/api/workflow/fail'),
      )
      expect(failEnds.length).toBe(1)
      expect(failEnds[0].ok).toBe(false)
      expect(failEnds[0].status).toBe(0)

      // Disable captureBodies -> subsequent fetch JSON responses are NOT captured even on port
      portNetEvents.length = 0
      channel.port1.postMessage({ __astrorderSentinelBridgeConfig: 1, captureBodies: false })
      await new Promise((r) => setTimeout(r, 10))
      mockOrigFetch.mockResolvedValueOnce({
        url: 'http://10.10.10.32:48080/api/silent',
        status: 200,
        ok: true,
        headers: new Headers({ 'content-type': 'application/json' }),
        clone: () => ({ text: async () => '{"secret":"quiet"}' }),
      })
      await window.fetch('http://10.10.10.32:48080/api/silent')
      await new Promise((r) => setTimeout(r, 20))
      expect(portNetEvents.length).toBe(0)
      expect(leakedToWindow.length).toBe(0)

      // Private API replay executes over MessagePort, strips auth headers, and sanitizes response text
      mockOrigFetch.mockResolvedValueOnce({
        ok: true,
        status: 200,
        text: async () => '{"items":[1,2],"access_token":"replay-secret-tok"}',
      })
      channel.port1.postMessage({
        __astrorderSentinelReplayReq: 1,
        reqId: 'rep_test_1',
        url: 'http://10.10.10.32:48080/api/replay',
        method: 'POST',
        headers: {
          Authorization: 'Bearer should-be-stripped',
          'X-API-Key': 'strip-me',
          'Content-Type': 'application/json',
        },
        body: '{"page":2}',
      })
      await new Promise((r) => setTimeout(r, 30))
      expect(portReplayRes.length).toBe(1)
      expect(portReplayRes[0].reqId).toBe('rep_test_1')
      expect(portReplayRes[0].ok).toBe(true)
      expect(String(portReplayRes[0].text)).not.toContain('replay-secret-tok')
      expect(String(portReplayRes[0].text)).toContain('"items":[1,2]')
      expect(leakedToWindow.length).toBe(0)
    } finally {
      window.removeEventListener('message', onWindowMsg)
      channel.port1.close()
    }
  })
})
