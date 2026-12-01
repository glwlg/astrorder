import { act, cleanup, renderHook, waitFor } from '@testing-library/react'
import { afterEach, beforeEach, expect, it, vi } from 'vitest'
import type { EventNotification } from '../domain/types'
import { useExtensionStore } from '../features/extensions/extensionStore'
import { IM_BINDINGS_CHANGED_EVENT, IM_BRIDGE_PLUGIN_ID, resetImShareCache } from '../features/imShare/channelShare'
import { useAstrorderStore } from '../state/store'
import { useSessionUnread } from './useSessionUnread'

const session = { id: 's', agent_id: 'a', title: '旧会话', workspace: '/repo', status: 'idle' as const, updated_at: '2026-10-01T00:00:00Z' }
const notice = (key: string, cursor: number): EventNotification => ({
  key, cursor, kind: 'task_completed', agent_id: 'a', session_id: 's',
  title: '会话已完成', message: '真实回复', created_at: '2026-10-01T00:00:00Z',
})
beforeEach(() => {
  localStorage.clear()
  resetImShareCache()
  useExtensionStore.setState({ items: [] })
  useAstrorderStore.getState().resetRuntime()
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
