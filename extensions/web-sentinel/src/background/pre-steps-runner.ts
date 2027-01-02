import type { ScrapeActionStep } from '../shared/types'

export interface SingleStepResponse {
  ok?: boolean
  executedCount?: number
  logs?: string[]
  error?: string
}

export interface NavigationObserver {
  /** True once the tab starts loading/reloading or changes URL after observer creation. */
  didStartNavigating: () => boolean
  /** True once the tab has finished loading after a navigation started. */
  didCompleteNavigation: () => boolean
  /**
   * Actively probes (via `chrome.tabs.get` and `tabs.onUpdated`) for up to `probeMs`
   * to confirm whether a real page navigation/reload started, distinguishing genuine
   * reloads from content-script disconnects or crashes on the same idle page.
   */
  confirmNavigation?: (probeMs?: number) => Promise<boolean>
  /**
   * Waits until an in-flight (or imminent, when `expectSoon` is true) tab reload/navigation
   * finishes (`status === 'complete'`), or resolves cleanly after the timeout.
   */
  waitForComplete: (timeoutMs: number, expectSoon?: boolean) => Promise<{ reloaded: boolean; timedOut: boolean }>
  dispose: () => void
}

export interface PreStepsRunnerDeps {
  ensureContentScript: () => Promise<void>
  sendSingleStep: (
    step: ScrapeActionStep,
    params: Record<string, string>,
    opts: { skipPostWait: boolean },
  ) => Promise<SingleStepResponse | undefined>
  waitForNetworkQuietOnTab?: (maxMs: number) => Promise<void>
  waitForTabCompleteIfLoading: (timeoutMs: number) => Promise<void>
  tabExists: () => Promise<boolean>
  watchNavigation: () => NavigationObserver
  isCancelled?: () => Promise<boolean>
  onProgress?: (info: { stepIndex: number; totalSteps: number; message: string }) => Promise<void> | void
  sleep?: (ms: number) => Promise<void>
  /** Override retry polling interval (ms) for deterministic unit tests. */
  pollIntervalMs?: number
  /** Override post-reload DOM hydration retry budget (ms). */
  postReloadHydrationMs?: number
  /** Override normal DOM element retry budget (ms). */
  normalHydrationMs?: number
}

export interface PreStepsRunnerResult {
  ok: boolean
  executedCount: number
  logs: string[]
  reloadedCount: number
  error?: string
}

const TAB_CLOSED_ERROR_RE = /no tab with id|tab was closed|tabs cannot be edited right now/i

const CONTENT_SCRIPT_DISCONNECTED_ERROR_RE =
  /receiving end does not exist|could not establish connection/i

const NAV_CHANNEL_ERROR_RE =
  /message channel closed before a response was received|message port closed before a response was received|the frame was removed|frame .* was removed|back\/forward cache|bfcache|disconnected port/i

const TRANSIENT_NOT_FOUND_RE = /未找到|未在页面找到|未选到|not found/i

export function isTabClosedError(err: unknown): boolean {
  const msg = err instanceof Error ? err.message : String(err || '')
  return TAB_CLOSED_ERROR_RE.test(msg)
}

export function isContentScriptDisconnectedError(err: unknown): boolean {
  const msg = err instanceof Error ? err.message : String(err || '')
  if (TAB_CLOSED_ERROR_RE.test(msg)) return false
  return CONTENT_SCRIPT_DISCONNECTED_ERROR_RE.test(msg)
}

export function isNavigationChannelError(err: unknown): boolean {
  const msg = err instanceof Error ? err.message : String(err || '')
  if (TAB_CLOSED_ERROR_RE.test(msg)) return false
  if (CONTENT_SCRIPT_DISCONNECTED_ERROR_RE.test(msg)) return false
  return NAV_CHANNEL_ERROR_RE.test(msg)
}

export function computePostStepSettleMs(step: ScrapeActionStep): number {
  switch (step.type) {
    case 'wait':
      return Math.max(100, Math.min(30_000, step.ms || 800))
    case 'fill':
      return Math.max(80, Math.min(30_000, step.ms ?? 250))
    case 'select':
      return Math.max(200, Math.min(30_000, step.ms ?? 700))
    case 'click':
    case 'click_text':
    default:
      return Math.max(150, Math.min(30_000, step.ms ?? 600))
  }
}

async function ensureContentScriptWithRetry(
  deps: PreStepsRunnerDeps,
  sleep: (ms: number) => Promise<void>,
  maxAttempts = 12,
  intervalMs = 300,
): Promise<void> {
  let lastErr: unknown
  for (let i = 0; i < maxAttempts; i++) {
    if (await deps.isCancelled?.()) {
      throw new Error('已取消采集')
    }
    if (!(await deps.tabExists())) {
      throw new Error('目标标签页已关闭')
    }
    try {
      await deps.waitForTabCompleteIfLoading(18_000)
      await deps.ensureContentScript()
      return
    } catch (err) {
      lastErr = err
      if (isTabClosedError(err)) {
        throw new Error('目标标签页已关闭')
      }
      await sleep(intervalMs)
    }
  }
  throw lastErr instanceof Error ? lastErr : new Error(String(lastErr || '页面脚本重新连接失败'))
}

async function waitWithReloadWatch(
  totalMs: number,
  nav: NavigationObserver,
  deps: PreStepsRunnerDeps,
  sleep: (ms: number) => Promise<void>,
  tickMs: number,
): Promise<{ cancelled: boolean; triggeredReload: boolean }> {
  const deadline = Date.now() + Math.max(0, totalMs)
  while (Date.now() < deadline) {
    if (await deps.isCancelled?.()) {
      return { cancelled: true, triggeredReload: false }
    }
    if (nav.didStartNavigating()) {
      return { cancelled: false, triggeredReload: true }
    }
    const remaining = deadline - Date.now()
    if (remaining <= 0) break
    await sleep(Math.min(tickMs, remaining))
  }
  return { cancelled: false, triggeredReload: nav.didStartNavigating() }
}

/**
 * Executes scrape pre-steps one-by-one from the service worker so that any step
 * triggering a full page reload or navigation (e.g., switching account/shop/region)
 * seamlessly waits for the reloaded page to finish loading, re-injects the content
 * script, honors the configured post-step wait time, and continues with the next step.
 */
export async function runPreStepsWithReloadResilience(
  steps: ScrapeActionStep[],
  params: Record<string, string>,
  deps: PreStepsRunnerDeps,
): Promise<PreStepsRunnerResult> {
  const sleep = deps.sleep || ((ms: number) => new Promise<void>((r) => setTimeout(r, ms)))
  const pollMs = Math.max(20, deps.pollIntervalMs ?? 300)
  const postReloadHydrationMs = Math.max(0, deps.postReloadHydrationMs ?? 6000)
  const normalHydrationMs = Math.max(0, deps.normalHydrationMs ?? 1500)

  const logs: string[] = []
  let executedCount = 0
  let reloadedCount = 0
  let justReloaded = false

  const totalSteps = (steps || []).length

  for (let idx = 0; idx < totalSteps; idx++) {
    const step = steps[idx]
    if (!step) continue
    if (await deps.isCancelled?.()) {
      return { ok: false, executedCount, logs, reloadedCount, error: '已取消采集' }
    }

    const stepTitle = (step.label || `步骤 ${idx + 1}`).trim()
    await deps.onProgress?.({
      stepIndex: idx,
      totalSteps,
      message: `正在执行前置步骤 ${idx + 1}/${totalSteps}（${stepTitle}）…`,
    })

    // Pure wait step runs in the service worker so page reloads never abort it.
    if (step.type === 'wait') {
      const waitMs = computePostStepSettleMs(step)
      const nav = deps.watchNavigation()
      try {
        const res = await waitWithReloadWatch(waitMs, nav, deps, sleep, Math.min(250, pollMs))
        if (res.cancelled) {
          return { ok: false, executedCount, logs, reloadedCount, error: '已取消采集' }
        }
        if (res.triggeredReload) {
          reloadedCount++
          justReloaded = true
          await deps.onProgress?.({
            stepIndex: idx,
            totalSteps,
            message: `${stepTitle}期间检测到页面刷新，正在等待加载完成…`,
          })
          await nav.waitForComplete(Math.max(18_000, waitMs + 10_000), false)
          await ensureContentScriptWithRetry(deps, sleep, 12, pollMs)
          await sleep(Math.min(waitMs, 1500))
        } else {
          await deps.waitForTabCompleteIfLoading(18_000)
        }
        logs.push(`✓ ${stepTitle}：等待 ${waitMs}ms`)
        executedCount++
      } catch (err) {
        return {
          ok: false,
          executedCount,
          logs,
          reloadedCount,
          error: err instanceof Error ? err.message : String(err),
        }
      } finally {
        nav.dispose()
      }
      continue
    }

    const settleMs = computePostStepSettleMs(step)
    const nav = deps.watchNavigation()
    try {
      await ensureContentScriptWithRetry(deps, sleep, 12, pollMs)

      const hydrationBudget = justReloaded ? postReloadHydrationMs : normalHydrationMs
      const hydrationDeadline = Date.now() + hydrationBudget

      let stepCompleted = false
      let stepTriggeredReload = false
      let stepError = ''
      let disconnectRetries = 0
      const maxDisconnectRetries = 3

      while (!stepCompleted) {
        if (await deps.isCancelled?.()) {
          return { ok: false, executedCount, logs, reloadedCount, error: '已取消采集' }
        }
        let resp: SingleStepResponse | undefined
        try {
          resp = await deps.sendSingleStep(step, params, { skipPostWait: true })
        } catch (err) {
          if (isTabClosedError(err) || !(await deps.tabExists())) {
            return { ok: false, executedCount, logs, reloadedCount, error: '目标标签页已关闭' }
          }
          // Content script was never reached ("receiving end does not exist" / "could not establish connection").
          // NEVER misclassify this as a successful page reload — wait if a real navigation is underway,
          // otherwise re-inject the content script and retry the step.
          if (isContentScriptDisconnectedError(err)) {
            const navInProgress =
              nav.didStartNavigating() || (nav.confirmNavigation ? await nav.confirmNavigation(350) : false)
            if (disconnectRetries < maxDisconnectRetries) {
              disconnectRetries++
              if (navInProgress) {
                reloadedCount++
                justReloaded = true
                await nav.waitForComplete(Math.max(18_000, settleMs + 10_000), false)
              }
              await ensureContentScriptWithRetry(deps, sleep, 8, pollMs)
              continue
            }
            return {
              ok: false,
              executedCount,
              logs,
              reloadedCount,
              error: `${stepTitle}：内容脚本失联，重试注入后仍无法执行（${err instanceof Error ? err.message : String(err)}）`,
            }
          }
          if (isNavigationChannelError(err) || nav.didStartNavigating()) {
            // Confirm that a genuine page reload/navigation actually occurred (rather than a content-script crash
            // or detached subframe on an idle page).
            const confirmedReload =
              nav.didStartNavigating() || (nav.confirmNavigation ? await nav.confirmNavigation(450) : true)
            if (confirmedReload) {
              stepTriggeredReload = true
              stepCompleted = true
              executedCount++
              logs.push(`✓ ${stepTitle}：已触发页面刷新/跳转`)
              break
            }
            if (disconnectRetries < maxDisconnectRetries) {
              disconnectRetries++
              await ensureContentScriptWithRetry(deps, sleep, 8, pollMs)
              continue
            }
            return {
              ok: false,
              executedCount,
              logs,
              reloadedCount,
              error: `${stepTitle}：内容脚本通道中断且未检测到页面刷新/跳转（${err instanceof Error ? err.message : String(err)}）`,
            }
          }
          return {
            ok: false,
            executedCount,
            logs,
            reloadedCount,
            error: `${stepTitle}：${err instanceof Error ? err.message : String(err)}`,
          }
        }

        if (resp?.ok) {
          executedCount += resp.executedCount || 1
          if (Array.isArray(resp.logs) && resp.logs.length > 0) {
            logs.push(...resp.logs)
          } else {
            logs.push(`✓ ${stepTitle}：已完成`)
          }
          stepCompleted = true
          if (nav.didStartNavigating()) {
            stepTriggeredReload = true
          }
          break
        }

        const errMsg = resp?.error || `${stepTitle} 执行失败`
        // If a reload started right as the page responded with an error, wait for reload and retry.
        if (nav.didStartNavigating()) {
          reloadedCount++
          justReloaded = true
          await nav.waitForComplete(Math.max(18_000, settleMs + 10_000), false)
          await ensureContentScriptWithRetry(deps, sleep, 12, pollMs)
          continue
        }

        // Right after a page reload (or initial SPA boot), target controls may mount asynchronously.
        if (TRANSIENT_NOT_FOUND_RE.test(errMsg) && Date.now() < hydrationDeadline) {
          await sleep(pollMs)
          continue
        }

        stepError = errMsg
        break
      }

      if (!stepCompleted) {
        return {
          ok: false,
          executedCount,
          logs,
          reloadedCount,
          error: stepError || `${stepTitle} 执行失败`,
        }
      }

      // Handle post-step reload wait OR post-step settle wait (watching for async reloads triggered after click/select).
      if (stepTriggeredReload) {
        reloadedCount++
        justReloaded = true
        await deps.onProgress?.({
          stepIndex: idx,
          totalSteps,
          message: `前置步骤 ${idx + 1}/${totalSteps}（${stepTitle}）触发了页面刷新，正在等待重新加载…`,
        })
        await nav.waitForComplete(Math.max(18_000, settleMs + 10_000), true)
        await ensureContentScriptWithRetry(deps, sleep, 14, pollMs)

        // After the reloaded page finishes loading, honor the configured settle wait
        // (watching for chained redirects / second reloads as well).
        const afterReloadNav = deps.watchNavigation()
        try {
          const postWait = await waitWithReloadWatch(settleMs, afterReloadNav, deps, sleep, Math.min(250, pollMs))
          if (postWait.cancelled) {
            return { ok: false, executedCount, logs, reloadedCount, error: '已取消采集' }
          }
          if (postWait.triggeredReload) {
            reloadedCount++
            await afterReloadNav.waitForComplete(Math.max(18_000, settleMs + 10_000), false)
            await ensureContentScriptWithRetry(deps, sleep, 14, pollMs)
            await sleep(Math.min(settleMs, 1500))
          }
        } finally {
          afterReloadNav.dispose()
        }

        if (deps.waitForNetworkQuietOnTab) {
          await deps.waitForNetworkQuietOnTab(Math.min(3500, settleMs + 1500)).catch(async (err) => {
            if (isNavigationChannelError(err)) {
              await deps.waitForTabCompleteIfLoading(18_000)
              await ensureContentScriptWithRetry(deps, sleep, 12, pollMs)
            }
          })
        }
      } else {
        // No reload observed yet; wait settleMs in the service worker while still watching for delayed reloads
        // (e.g., an async switch-account API call that triggers location.reload() 300ms after click).
        const waitOutcome = await waitWithReloadWatch(settleMs, nav, deps, sleep, Math.min(200, pollMs))
        if (waitOutcome.cancelled) {
          return { ok: false, executedCount, logs, reloadedCount, error: '已取消采集' }
        }
        if (waitOutcome.triggeredReload) {
          reloadedCount++
          justReloaded = true
          logs.push(`↻ ${stepTitle}：检测到页面刷新，等待重新加载`)
          await deps.onProgress?.({
            stepIndex: idx,
            totalSteps,
            message: `前置步骤 ${idx + 1}/${totalSteps}（${stepTitle}）触发了页面刷新，正在等待重新加载…`,
          })
          await nav.waitForComplete(Math.max(18_000, settleMs + 10_000), false)
          await ensureContentScriptWithRetry(deps, sleep, 14, pollMs)
          await sleep(Math.min(settleMs, 2000))
          if (deps.waitForNetworkQuietOnTab) {
            await deps.waitForNetworkQuietOnTab(Math.min(3500, settleMs + 1500)).catch(() => {})
          }
        } else {
          justReloaded = false
          if (deps.waitForNetworkQuietOnTab && step.type !== 'fill') {
            try {
              await deps.waitForNetworkQuietOnTab(Math.min(3500, settleMs + 1800))
            } catch (err) {
              if (isNavigationChannelError(err) || nav.didStartNavigating()) {
                reloadedCount++
                justReloaded = true
                await nav.waitForComplete(Math.max(18_000, settleMs + 10_000), true)
                await ensureContentScriptWithRetry(deps, sleep, 14, pollMs)
                await sleep(Math.min(settleMs, 1500))
              }
            }
          }
        }
      }
    } catch (err) {
      return {
        ok: false,
        executedCount,
        logs,
        reloadedCount,
        error: err instanceof Error ? err.message : String(err),
      }
    } finally {
      nav.dispose()
    }
  }

  return { ok: true, executedCount, logs, reloadedCount }
}
