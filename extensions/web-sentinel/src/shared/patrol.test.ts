import { afterEach, describe, expect, it, vi } from 'vitest'
import {
  ALARM_STALE_GRACE_MS,
  fetchWithTimeout,
  isAlarmStale,
  isPatrolLockActive,
  isRuleDueForPatrol,
  PATROL_LOCK_STALE_MS,
  PATROL_PERIOD_MINUTES,
  shouldTriggerWatchdogPatrol,
  WATCHDOG_STALE_MS,
  withTimeout,
} from './patrol'
import { createEmptyRule } from './presets'

describe('Web Sentinel Patrol Helpers', () => {
  afterEach(() => {
    vi.restoreAllMocks()
    vi.useRealTimers()
  })

  it('detects missing, wrong-period, and sleep-wedged past-due alarms', () => {
    const now = 1_700_000_000_000
    expect(isAlarmStale(undefined, now)).toBe(true)
    expect(isAlarmStale({ periodInMinutes: 5, scheduledTime: now + 30_000 }, now)).toBe(true)
    expect(isAlarmStale({ periodInMinutes: PATROL_PERIOD_MINUTES, scheduledTime: 0 }, now)).toBe(true)
    // Alarm scheduled >2 minutes in the past (after laptop sleep/hibernation) -> stale!
    expect(
      isAlarmStale(
        { periodInMinutes: PATROL_PERIOD_MINUTES, scheduledTime: now - ALARM_STALE_GRACE_MS - 1 },
        now,
      ),
    ).toBe(true)
    // Healthy upcoming or slightly overdue alarm -> fresh
    expect(
      isAlarmStale({ periodInMinutes: PATROL_PERIOD_MINUTES, scheduledTime: now + 30_000 }, now),
    ).toBe(false)
    expect(
      isAlarmStale({ periodInMinutes: PATROL_PERIOD_MINUTES, scheduledTime: now - 30_000 }, now),
    ).toBe(false)
  })

  it('evaluates whether a scheduled rule is due with a 10s jitter grace window', () => {
    const now = 1_700_000_600_000
    const rule = createEmptyRule({
      enabled: true,
      scheduleEnabled: true,
      scheduleIntervalMin: 5,
    })

    // Never checked before -> due immediately
    expect(isRuleDueForPatrol(rule, undefined, now)).toBe(true)
    // Checked 4m 55s ago -> within 10s grace window -> due
    expect(isRuleDueForPatrol(rule, { triggerCount: 0, lastCheckedAt: now - 295_000 }, now)).toBe(true)
    // Checked 2m ago -> not due
    expect(isRuleDueForPatrol(rule, { triggerCount: 0, lastCheckedAt: now - 120_000 }, now)).toBe(false)
    // Disabled or schedule off -> never due
    expect(isRuleDueForPatrol({ ...rule, enabled: false }, undefined, now)).toBe(false)
    expect(isRuleDueForPatrol({ ...rule, scheduleEnabled: false }, undefined, now)).toBe(false)
  })

  it('expires stuck patrol locks after 90s and wakes watchdog when heartbeat goes stale', () => {
    const now = 1_700_000_600_000
    expect(isPatrolLockActive(undefined, now)).toBe(false)
    expect(isPatrolLockActive(now - 20_000, now)).toBe(true)
    // Lock older than 90s means previous SW died mid-patrol -> auto-expire!
    expect(isPatrolLockActive(now - PATROL_LOCK_STALE_MS - 1000, now)).toBe(false)

    // No active rules -> watchdog stays idle
    expect(shouldTriggerWatchdogPatrol({}, now, false)).toBe(false)
    // Active lock -> watchdog waits
    expect(shouldTriggerWatchdogPatrol({ inProgressSince: now - 10_000, lastTickAt: now - 10_000 }, now, true)).toBe(
      false,
    )
    // Recent heartbeat -> watchdog skips
    expect(shouldTriggerWatchdogPatrol({ lastTickAt: now - 30_000 }, now, true)).toBe(false)
    // Stale heartbeat (>90s) or crashed lock (>90s) -> watchdog kicks in!
    expect(shouldTriggerWatchdogPatrol({ lastTickAt: now - WATCHDOG_STALE_MS - 1000 }, now, true)).toBe(true)
    expect(
      shouldTriggerWatchdogPatrol(
        {
          inProgressSince: now - PATROL_LOCK_STALE_MS - 5000,
          lastTickAt: now - PATROL_LOCK_STALE_MS - 5000,
        },
        now,
        true,
      ),
    ).toBe(true)
  })

  it('caps hanging rule promises cleanly with withTimeout', async () => {
    vi.useFakeTimers()
    const fast = withTimeout(Promise.resolve('ok'), 1000, '快速任务')
    await expect(fast).resolves.toBe('ok')

    const slow = withTimeout(
      new Promise<string>(() => {
        // never settles
      }),
      5000,
      '内网接口巡检',
    )
    const assertion = expect(slow).rejects.toThrow('内网接口巡检超时（>5s）')
    await vi.advanceTimersByTimeAsync(5001)
    await assertion
  })

  it('aborts hanging fetch requests via fetchWithTimeout', async () => {
    vi.useFakeTimers()
    vi.stubGlobal(
      'fetch',
      vi.fn((_url: string, init?: RequestInit) => {
        return new Promise<Response>((_resolve, reject) => {
          init?.signal?.addEventListener('abort', () => {
            reject(new DOMException('Aborted', 'AbortError'))
          })
        })
      }),
    )

    const req = fetchWithTimeout('http://10.10.10.32:8080/unreachable', {}, 3000)
    const assertion = expect(req).rejects.toThrow('请求超时（>3s）')
    await vi.advanceTimersByTimeAsync(3001)
    await assertion
  })
})
