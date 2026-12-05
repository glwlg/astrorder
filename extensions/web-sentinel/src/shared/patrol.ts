import type { PatrolHealth, RuleState, WatchRule } from './types'

export const PATROL_PERIOD_MINUTES = 1
export const ALARM_STALE_GRACE_MS = 2 * 60 * 1000
export const PATROL_LOCK_STALE_MS = 90 * 1000
export const WATCHDOG_STALE_MS = 90 * 1000

/**
 * Detects missing, misconfigured, or sleep-wedged Chrome alarms whose scheduledTime
 * drifted into the past (common after Windows sleep/hibernation).
 */
export function isAlarmStale(
  alarm: { periodInMinutes?: number; scheduledTime?: number } | undefined,
  nowMs = Date.now(),
  expectedPeriodMin = PATROL_PERIOD_MINUTES,
): boolean {
  if (!alarm) return true
  if (alarm.periodInMinutes !== expectedPeriodMin) return true
  const scheduled = typeof alarm.scheduledTime === 'number' ? alarm.scheduledTime : 0
  if (scheduled <= 0) return true
  return scheduled < nowMs - ALARM_STALE_GRACE_MS
}

export function isRuleDueForPatrol(
  rule: WatchRule,
  state: RuleState | undefined,
  nowMs = Date.now(),
): boolean {
  if (!rule.enabled || !rule.scheduleEnabled) return false
  const intervalMs = Math.max(1, rule.scheduleIntervalMin || 5) * 60 * 1000
  const lastChecked = state?.lastCheckedAt || 0
  return nowMs - lastChecked >= intervalMs - 10_000
}

export function isPatrolLockActive(
  inProgressSince: number | undefined,
  nowMs = Date.now(),
  staleMs = PATROL_LOCK_STALE_MS,
): boolean {
  if (!inProgressSince || inProgressSince <= 0) return false
  const elapsed = nowMs - inProgressSince
  return elapsed >= 0 && elapsed < staleMs
}

export function shouldTriggerWatchdogPatrol(
  health: PatrolHealth | null | undefined,
  nowMs: number,
  hasActiveScheduledOrRefreshRules: boolean,
): boolean {
  if (!hasActiveScheduledOrRefreshRules) return false
  if (isPatrolLockActive(health?.inProgressSince, nowMs)) return false
  const lastTick = health?.lastTickAt || 0
  if (!lastTick) return true
  return nowMs - lastTick >= WATCHDOG_STALE_MS
}

export async function withTimeout<T>(
  promise: Promise<T>,
  timeoutMs: number,
  label: string,
): Promise<T> {
  let timer: ReturnType<typeof setTimeout> | undefined
  try {
    return await Promise.race([
      promise,
      new Promise<never>((_, reject) => {
        timer = setTimeout(() => {
          reject(new Error(`${label}超时（>${Math.round(timeoutMs / 1000)}s）`))
        }, timeoutMs)
      }),
    ])
  } finally {
    if (timer !== undefined) clearTimeout(timer)
  }
}

export async function fetchWithTimeout(
  url: string,
  init: RequestInit = {},
  timeoutMs = 12_000,
): Promise<Response> {
  const controller = new AbortController()
  const timer = setTimeout(() => controller.abort(), timeoutMs)
  try {
    return await fetch(url, {
      ...init,
      signal: controller.signal,
    })
  } catch (err) {
    if (controller.signal.aborted || (err instanceof DOMException && err.name === 'AbortError')) {
      throw new Error(`请求超时（>${Math.round(timeoutMs / 1000)}s）：目标地址不可达或响应过慢`)
    }
    throw err
  } finally {
    clearTimeout(timer)
  }
}
