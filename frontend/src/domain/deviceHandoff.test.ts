import { act, renderHook } from '@testing-library/react'
import { afterEach, describe, expect, it } from 'vitest'
import {
  dismissDeviceHandoff,
  getDeviceClientId,
  getDeviceLabel,
  resetDeviceHandoffForTests,
  setActiveDeviceViewers,
  useDeviceHandoffCandidate,
} from './deviceHandoff'

afterEach(() => {
  resetDeviceHandoffForTests()
  localStorage.clear()
  sessionStorage.clear()
})

describe('deviceHandoff', () => {
  it('generates and persists a stable device client ID and resolves device label', () => {
    const first = getDeviceClientId()
    const second = getDeviceClientId()
    expect(first).toBeTruthy()
    expect(second).toBe(first)
    expect(getDeviceLabel()).toBe('电脑浏览器')
  })

  it('picks the latest other-device session, ignores self/current session, and honors dismissal', () => {
    const selfId = getDeviceClientId()
    const { result, rerender } = renderHook(
      ({ aid, sid }: { aid?: string; sid?: string }) => useDeviceHandoffCandidate(aid, sid),
      { initialProps: { aid: 'agent-1', sid: 'sess-current' } },
    )

    expect(result.current).toBeNull()

    act(() => {
      setActiveDeviceViewers([
        {
          client_id: selfId,
          device_label: '电脑浏览器',
          agent_id: 'agent-1',
          session_id: 'sess-other',
          session_title: '自己设备',
        },
        {
          client_id: 'iphone-1',
          device_label: 'iPhone 星序',
          agent_id: 'agent-1',
          session_id: 'sess-current',
          session_title: '同会话不重复提示',
        },
        {
          client_id: 'iphone-2',
          device_label: 'iPhone 星序',
          agent_id: 'agent-2',
          session_id: 'sess-handoff',
          session_title: '正在看的任务',
        },
      ])
    })

    expect(result.current?.client_id).toBe('iphone-2')
    expect(result.current?.session_id).toBe('sess-handoff')

    // Jumping onto that session hides the banner automatically
    rerender({ aid: 'agent-2', sid: 'sess-handoff' })
    expect(result.current?.session_id).toBe('sess-current')

    // Dismissing a candidate suppresses it cleanly
    const toDismiss = result.current!
    act(() => {
      dismissDeviceHandoff(toDismiss)
    })
    expect(result.current).toBeNull()
  })
})
