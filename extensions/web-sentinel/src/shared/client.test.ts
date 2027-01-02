import { afterEach, describe, expect, it, vi } from 'vitest'
import { DEFAULT_SETTINGS } from './storage'
import { pollRemoteCommands } from './client'

describe('pollRemoteCommands HTTP long-poll protocol compatibility', () => {
  afterEach(() => {
    vi.restoreAllMocks()
  })

  it('sends both ?wait= query parameter and body wait_sec for dual compatibility', async () => {
    const fetchMock = vi.fn(async () =>
      new Response(JSON.stringify({ ok: true, commands: [] }), {
        status: 200,
        headers: { 'Content-Type': 'application/json' },
      }),
    )
    vi.stubGlobal('fetch', fetchMock)

    const settings = {
      ...DEFAULT_SETTINGS,
      serverUrl: 'http://127.0.0.1:30001/',
      pairingToken: 'wsnt_test_token',
    }
    const tabs = [{ id: 10, title: 'OA', url: 'https://oa.example.com', active: true }]

    const res = await pollRemoteCommands(settings, tabs, 14)
    expect(res).toEqual({ ok: true, commands: [] })
    expect(fetchMock).toHaveBeenCalledTimes(1)

    const [url, init] = fetchMock.mock.calls[0] as unknown as [string, RequestInit]
    expect(url).toBe('http://127.0.0.1:30001/api/v1/web-sentinel/bridge/commands/poll?wait=14')
    expect(init.method).toBe('POST')
    expect(JSON.parse(String(init.body))).toEqual({ tabs, wait_sec: 14 })
  })

  it('clamps waitSec to [0, 30] and omits ?wait= when 0', async () => {
    const fetchMock = vi.fn(async () =>
      new Response(JSON.stringify({ ok: true, commands: [] }), {
        status: 200,
        headers: { 'Content-Type': 'application/json' },
      }),
    )
    vi.stubGlobal('fetch', fetchMock)

    const settings = {
      ...DEFAULT_SETTINGS,
      serverUrl: 'http://127.0.0.1:30001',
      pairingToken: 'wsnt_test_token',
    }

    await pollRemoteCommands(settings, [], 999)
    expect((fetchMock.mock.calls[0] as unknown as [string])[0]).toBe(
      'http://127.0.0.1:30001/api/v1/web-sentinel/bridge/commands/poll?wait=30',
    )
    expect(JSON.parse(String((fetchMock.mock.calls[0] as unknown as [string, RequestInit])[1].body))).toEqual({
      tabs: [],
      wait_sec: 30,
    })

    await pollRemoteCommands(settings, [], -5)
    expect((fetchMock.mock.calls[1] as unknown as [string])[0]).toBe(
      'http://127.0.0.1:30001/api/v1/web-sentinel/bridge/commands/poll',
    )
    expect(JSON.parse(String((fetchMock.mock.calls[1] as unknown as [string, RequestInit])[1].body))).toEqual({
      tabs: [],
      wait_sec: 0,
    })
  })
})
