import { act, cleanup, renderHook, waitFor } from '@testing-library/react'
import { afterEach, beforeEach, expect, it, vi } from 'vitest'
import { api } from '../api/client'
import type { EventNotification } from '../domain/types'
import { useExtensionStore } from '../features/extensions/extensionStore'
import { IM_BINDINGS_CHANGED_EVENT, IM_BRIDGE_PLUGIN_ID, resetImShareCache } from '../features/imShare/channelShare'
import { useAstrorderStore } from '../state/store'
import { resetSessionUnreadSyncForTest, useSessionUnread } from './useSessionUnread'

const session = { id: 's', agent_id: 'a', title: '旧会话', workspace: '/repo', status: 'idle' as const, updated_at: '2026-10-01T00:00:00Z' }
const notice = (key: string, cursor: number): EventNotification => ({
  key, cursor, kind: 'task_completed', agent_id: 'a', session_id: 's',
  title: '会话已完成', message: '真实回复', created_at: '2026-10-01T00:00:00Z',
})
beforeEach(() => {
  localStorage.clear()
  resetImShareCache()
  resetSessionUnreadSyncForTest()
  useExtensionStore.setState({ items: [] })
  useAstrorderStore.getState().resetRuntime()
  vi.spyOn(api, 'markSessionsRead').mockResolvedValue({ markers: {}, updated: {} })
  vi.spyOn(document, 'hasFocus').mockReturnValue(true)
  vi.spyOn(document, 'visibilityState', 'get').mockReturnValue('visible')
})
afterEach(() => { cleanup(); vi.restoreAllMocks() })

it('never derives unread from recent metadata, status changes, or native activity timestamps', () => {
  const { result } = renderHook(() => useSessionUnread())
  act(() => {
    useAstrorderStore.getState().hydrateBootstrap({ protocol_version: 1, agents: [], sessions: [session], cursor: 1 })
    useAstrorderStore.getState().applyEvent({ id: 'metadata', type: 'session.upsert', agent_id: 'a', session_id: 's', cursor: 2, data: { ...session, status: 'error', updated_at: '2099-01-01T00:00:00Z' } })
  })
  expect(result.current.isUnread('a::s')).toBe(false)
})
it('keeps group reminders out of the member single-chat unread state', () => {
  const { result } = renderHook(() => useSessionUnread())
  act(() => useAstrorderStore.getState().addNotification({ ...notice('group-notice', 1), group_id: 'group-1' }))
  expect(result.current.isUnread('a::s')).toBe(false)
  act(() => useAstrorderStore.getState().addNotification(notice('single-chat', 2)))
  expect(result.current.isUnread('a::s')).toBe(true)
})
it('acknowledges a real result without opening a session and preserves it across refresh and replay', () => {
  act(() => useAstrorderStore.getState().hydrateBootstrap({ protocol_version: 1, agents: [], sessions: [session], notifications: [notice('n1', 1)], cursor: 1 }))
  const first = renderHook(() => useSessionUnread())
  expect(first.result.current.isUnread('a::s')).toBe(true)
  act(() => first.result.current.markRead('a::s'))
  expect(first.result.current.isUnread('a::s')).toBe(false)
  first.unmount()
  useAstrorderStore.getState().resetRuntime()
  useAstrorderStore.getState().hydrateBootstrap({ protocol_version: 1, agents: [], sessions: [session], notifications: [notice('n1', 1)], cursor: 1 })
  const next = renderHook(() => useSessionUnread())
  expect(next.result.current.isUnread('a::s')).toBe(false)
  act(() => {
    useAstrorderStore.getState().addNotification(notice('n2', 2))
    useAstrorderStore.getState().hydrateBootstrap({ protocol_version: 1, agents: [], sessions: [session], notifications: [notice('n1', 1)], cursor: 1 })
  })
  expect(next.result.current.isUnread('a::s')).toBe(true)
})
it('keeps reading new results while visible, but does not acknowledge a background tab', () => {
  const { result, rerender } = renderHook(({ active }) => useSessionUnread(active), { initialProps: { active: 'a::s' } })
  act(() => useAstrorderStore.getState().addNotification(notice('n1', 1)))
  expect(result.current.isUnread('a::s')).toBe(false)
  rerender({ active: '' })
  expect(result.current.isUnread('a::s')).toBe(false)
  rerender({ active: 'a::s' })
  vi.mocked(document.hasFocus).mockReturnValue(false)
  act(() => useAstrorderStore.getState().addNotification(notice('n2', 2)))
  expect(result.current.isUnread('a::s')).toBe(true)
  vi.mocked(document.hasFocus).mockReturnValue(true)
  act(() => window.dispatchEvent(new Event('focus')))
  expect(result.current.isUnread('a::s')).toBe(false)
})
it('shares acknowledgement with another mounted view without crossing session identities', () => {
  useAstrorderStore.getState().addNotification(notice('n1', 1))
  useAstrorderStore.getState().addNotification({ ...notice('other-agent', 2), agent_id: 'b' })
  const first = renderHook(() => useSessionUnread())
  const second = renderHook(() => useSessionUnread())
  act(() => first.result.current.markRead('a::s'))
  expect(second.result.current.isUnread('a::s')).toBe(false)
  expect(second.result.current.isUnread('b::s')).toBe(true)
})

it('automatically marks IM-channel-bound sessions as read and keeps prior notices read after unbinding', async () => {
  let boundKeys = ['a::s']
  const fetchSpy = vi.spyOn(globalThis, 'fetch').mockImplementation(async (input) => {
    const url = typeof input === 'string' ? input : input instanceof Request ? input.url : String(input)
    if (url.includes('/api/v1/ext/im-bridge/share-targets')) {
      return new Response(
        JSON.stringify({ targets: [], bound_session_keys: boundKeys }),
        { status: 200, headers: { 'Content-Type': 'application/json' } },
      )
    }
    return new Response('{}', { status: 404 })
  })

  useExtensionStore.setState({
    items: [{ id: IM_BRIDGE_PLUGIN_ID, name: '消息通道', version: '1.0.0', source: 'builtin', enabled: true } as never],
  })
  useAstrorderStore.getState().addNotification(notice('n1', 1))
  useAstrorderStore.getState().addNotification({ ...notice('other-1', 2), agent_id: 'b' })

  const { result } = renderHook(() => useSessionUnread())

  await waitFor(() => {
    expect(result.current.isUnread('a::s')).toBe(false)
  })
  expect(result.current.isUnread('b::s')).toBe(true)
  expect(fetchSpy).toHaveBeenCalled()

  // Unbind a::s -> historical notice n1 stays read, while a subsequent notice n2 becomes unread.
  boundKeys = []
  act(() => {
    window.dispatchEvent(new Event(IM_BINDINGS_CHANGED_EVENT))
  })
  await waitFor(() => {
    expect(localStorage.getItem('astrorder:im-bound-sessions')).toBeNull()
  })
  expect(result.current.isUnread('a::s')).toBe(false)

  act(() => {
    useAstrorderStore.getState().addNotification(notice('n2', 3))
  })
  expect(result.current.isUnread('a::s')).toBe(true)
})

it('syncs markRead to server and reflects cross-device bootstrap and websocket read markers', async () => {
  const markSpy = vi.mocked(api.markSessionsRead).mockImplementation(async (markers) => ({
    markers,
    updated: markers,
  }))

  // Device A reads n1 on desktop -> sends POST /sessions/read-markers.
  act(() => {
    useAstrorderStore.getState().hydrateBootstrap({
      protocol_version: 1,
      agents: [],
      sessions: [session],
      notifications: [notice('n1', 10)],
      session_read_markers: {},
      cursor: 10,
    })
  })
  const desktop = renderHook(() => useSessionUnread())
  expect(desktop.result.current.isUnread('a::s')).toBe(true)
  act(() => desktop.result.current.markRead('a::s'))
  expect(desktop.result.current.isUnread('a::s')).toBe(false)
  await waitFor(() => {
    expect(markSpy).toHaveBeenCalledWith({ 'a::s': { notice_key: 'n1', cursor: 10 } })
  })
  desktop.unmount()

  // Device B (fresh mobile PWA with empty localStorage) loads bootstrap containing server read markers.
  localStorage.clear()
  resetSessionUnreadSyncForTest()
  useAstrorderStore.getState().resetRuntime()
  act(() => {
    useAstrorderStore.getState().hydrateBootstrap({
      protocol_version: 1,
      agents: [],
      sessions: [session],
      notifications: [notice('n1', 10)],
      session_read_markers: { 'a::s': { notice_key: 'n1', cursor: 10 } },
      cursor: 10,
    })
  })
  const mobile = renderHook(() => useSessionUnread())
  expect(mobile.result.current.isUnread('a::s')).toBe(false)

  // New reply n2 arrives -> unread on mobile until desktop reads it and server pushes session.read_markers.
  act(() => {
    useAstrorderStore.getState().addNotification(notice('n2', 20))
  })
  expect(mobile.result.current.isUnread('a::s')).toBe(true)

  act(() => {
    useAstrorderStore.getState().applyEvent({
      id: 'ev-read-20',
      cursor: 21,
      type: 'session.read_markers',
      agent_id: null,
      session_id: null,
      data: { markers: { 'a::s': { notice_key: 'n2', cursor: 20 } } },
    })
  })
  expect(mobile.result.current.isUnread('a::s')).toBe(false)
})

it('migrates legacy localStorage read markers to server once bootstrap hydrates and retries after offline failure', async () => {
  localStorage.setItem('astrorder:sessions-read-notice', JSON.stringify({ 'a::s': 'n1' }))
  let shouldFail = true
  const markSpy = vi.mocked(api.markSessionsRead).mockImplementation(async (markers) => {
    if (shouldFail) throw new Error('offline')
    return { markers, updated: markers }
  })

  const { result } = renderHook(() => useSessionUnread())
  act(() => {
    useAstrorderStore.getState().hydrateBootstrap({
      protocol_version: 1,
      agents: [],
      sessions: [session],
      notifications: [notice('n1', 15)],
      session_read_markers: {},
      cursor: 15,
    })
  })
  expect(result.current.isUnread('a::s')).toBe(false)
  await waitFor(() => {
    expect(markSpy).toHaveBeenCalledWith({ 'a::s': { notice_key: 'n1', cursor: 15 } })
  })

  // Next reconnect bootstrap retries unconfirmed local marker automatically.
  shouldFail = false
  markSpy.mockClear()
  act(() => {
    useAstrorderStore.getState().hydrateBootstrap({
      protocol_version: 1,
      agents: [],
      sessions: [session],
      notifications: [notice('n1', 15)],
      session_read_markers: {},
      cursor: 16,
    })
  })
  await waitFor(() => {
    expect(markSpy).toHaveBeenCalledWith({ 'a::s': { notice_key: 'n1', cursor: 15 } })
  })
})

it('preserves unread state for Noosphere realm sessions, suppresses unread for archived sessions, and supports markAllRead', async () => {
  const markSpy = vi.mocked(api.markSessionsRead).mockImplementation(async (markers) => ({
    markers,
    updated: markers,
  }))
  act(() => {
    useAstrorderStore.getState().hydrateBootstrap({
      protocol_version: 1,
      agents: [],
      sessions: [
        session,
        {
          id: 'realm-s',
          agent_id: 'a',
          title: '工作域日常',
          workspace: '/home/fixture/.astrorder/noosphere-realms/work',
          status: 'idle',
          updated_at: '2026-12-09T09:00:00Z',
        },
        {
          id: 'archived-s',
          agent_id: 'a',
          title: '已归档会话',
          workspace: '/repo',
          status: 'idle',
          updated_at: '2026-12-09T08:00:00Z',
          archived: true,
          archived_at: '2026-12-09T09:30:00Z',
        },
      ],
      notifications: [
        notice('n-normal', 10),
        { ...notice('n-realm', 11), session_id: 'realm-s' },
        { ...notice('n-archived', 12), session_id: 'archived-s' },
      ],
      session_read_markers: {},
      cursor: 12,
    })
  })

  const { result } = renderHook(() => useSessionUnread())
  expect(result.current.isUnread('a::s')).toBe(true)
  expect(result.current.isUnread('a::realm-s')).toBe(true)
  expect(result.current.isUnread('a::archived-s')).toBe(false)

  act(() => {
    result.current.markAllRead(['a::s', 'a::realm-s'])
  })
  expect(result.current.isUnread('a::s')).toBe(false)
  expect(result.current.isUnread('a::realm-s')).toBe(false)
  await waitFor(() => {
    expect(markSpy).toHaveBeenCalledWith({
      'a::s': { notice_key: 'n-normal', cursor: 10 },
      'a::realm-s': { notice_key: 'n-realm', cursor: 11 },
    })
  })
})
