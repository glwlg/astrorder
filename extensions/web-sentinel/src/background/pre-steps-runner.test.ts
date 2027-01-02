import { describe, expect, it, vi } from 'vitest'
import type { ScrapeActionStep } from '../shared/types'
import {
  isContentScriptDisconnectedError,
  isNavigationChannelError,
  isTabClosedError,
  runPreStepsWithReloadResilience,
  type NavigationObserver,
  type PreStepsRunnerDeps,
} from './pre-steps-runner'

function createFakeNavObserver(initial?: { started?: boolean; completed?: boolean; confirmResult?: boolean }) {
  let started = Boolean(initial?.started)
  let completed = Boolean(initial?.completed)
  let disposed = false
  let waitCalls = 0
  let confirmCalls = 0

  const observer: NavigationObserver = {
    didStartNavigating: () => started,
    didCompleteNavigation: () => completed,
    confirmNavigation:
      initial?.confirmResult !== undefined
        ? async () => {
            confirmCalls++
            const confirmed = Boolean(initial.confirmResult)
            if (confirmed) {
              started = true
            }
            return started || confirmed
          }
        : undefined,
    waitForComplete: async () => {
      waitCalls++
      started = true
      completed = true
      return { reloaded: true, timedOut: false }
    },
    dispose: () => {
      disposed = true
    },
  }
  return {
    observer,
    triggerNavigation: () => {
      started = true
    },
    getWaitCalls: () => waitCalls,
    getConfirmCalls: () => confirmCalls,
    isDisposed: () => disposed,
  }
}

describe('pre-steps-runner reload resilience', () => {
  it('classifies navigation channel teardown vs content-script disconnect vs tab closed errors accurately', () => {
    expect(
      isNavigationChannelError(
        new Error('A listener indicated an asynchronous response by returning true, but the message channel closed before a response was received'),
      ),
    ).toBe(true)
    expect(isNavigationChannelError(new Error('The frame was removed.'))).toBe(true)

    // Receiving end missing / could not establish connection MUST be classified as disconnect, NOT reload!
    expect(isNavigationChannelError(new Error('Could not establish connection. Receiving end does not exist.'))).toBe(
      false,
    )
    expect(
      isContentScriptDisconnectedError(new Error('Could not establish connection. Receiving end does not exist.')),
    ).toBe(true)

    expect(isNavigationChannelError(new Error('No tab with id: 123.'))).toBe(false)
    expect(isContentScriptDisconnectedError(new Error('No tab with id: 123.'))).toBe(false)
    expect(isTabClosedError(new Error('No tab with id: 123.'))).toBe(true)
  })

  it('recovers when step 1 triggers an immediate page reload closing the message channel, then hydrates and completes step 2', async () => {
    const steps: ScrapeActionStep[] = [
      { id: 's1', type: 'select', label: '切换账号', selector: '.account-switcher', paramKey: 'account', ms: 400 },
      { id: 's2', type: 'fill', label: '输入筛选码', selector: 'input.filter-code', paramKey: 'code', ms: 100 },
    ]
    const navs: ReturnType<typeof createFakeNavObserver>[] = []
    let ensureCalls = 0
    let step2Attempts = 0
    const sendSingleStep = vi.fn(async (step: ScrapeActionStep) => {
      if (step.id === 's1') {
        throw new Error(
          'A listener indicated an asynchronous response by returning true, but the message channel closed before a response was received',
        )
      }
      step2Attempts++
      // Simulate SPA taking 2 polls after reload to mount the filter input
      if (step2Attempts < 3) {
        return { ok: false, executedCount: 0, logs: [], error: '输入筛选码：未找到输入框 (input.filter-code)' }
      }
      return { ok: true, executedCount: 1, logs: ['✓ 输入筛选码：已填入「ITEM-100」'] }
    })

    const deps: PreStepsRunnerDeps = {
      ensureContentScript: async () => {
        ensureCalls++
      },
      sendSingleStep,
      waitForTabCompleteIfLoading: async () => {},
      tabExists: async () => true,
      watchNavigation: () => {
        const nav = createFakeNavObserver()
        navs.push(nav)
        return nav.observer
      },
      sleep: async () => {},
      pollIntervalMs: 20,
      postReloadHydrationMs: 2000,
      normalHydrationMs: 200,
    }

    const res = await runPreStepsWithReloadResilience(steps, { account: '示例账号B', code: 'ITEM-100' }, deps)
    expect(res.ok).toBe(true)
    expect(res.reloadedCount).toBe(1)
    expect(res.executedCount).toBe(2)
    expect(step2Attempts).toBe(3)
    expect(ensureCalls).toBeGreaterThanOrEqual(3)
    expect(navs.every((n) => n.isDisposed())).toBe(true)
  })

  it('catches delayed async reload triggered during post-step settle wait and continues to next step', async () => {
    const steps: ScrapeActionStep[] = [
      { id: 's1', type: 'click', label: '点击切换按钮', selector: '.switch-btn', ms: 600 },
      { id: 's2', type: 'click_text', label: '点击查询', matchText: '查询', ms: 200 },
    ]
    const navs: ReturnType<typeof createFakeNavObserver>[] = []
    let sleepCount = 0
    const sendSingleStep = vi.fn(async (step: ScrapeActionStep) => {
      if (step.id === 's1') {
        return { ok: true, executedCount: 1, logs: ['✓ 点击切换按钮：已点击元素'] }
      }
      return { ok: true, executedCount: 1, logs: ['✓ 点击查询：已点击「查询」'] }
    })

    const deps: PreStepsRunnerDeps = {
      ensureContentScript: async () => {},
      sendSingleStep,
      waitForTabCompleteIfLoading: async () => {},
      tabExists: async () => true,
      watchNavigation: () => {
        const nav = createFakeNavObserver()
        navs.push(nav)
        return nav.observer
      },
      sleep: async () => {
        sleepCount++
        // On the very first settle tick after step 1 returns ok, simulate delayed window.location.reload()
        if (sleepCount === 1 && navs[0]) {
          navs[0].triggerNavigation()
        }
      },
      pollIntervalMs: 20,
    }

    const res = await runPreStepsWithReloadResilience(steps, {}, deps)
    expect(res.ok).toBe(true)
    expect(res.reloadedCount).toBe(1)
    expect(res.executedCount).toBe(2)
    expect(navs[0].getWaitCalls()).toBe(1)
    expect(sendSingleStep).toHaveBeenCalledTimes(2)
  })

  it('aborts cleanly if the target tab was actually closed before or during a step', async () => {
    const steps: ScrapeActionStep[] = [{ id: 's1', type: 'click', label: '点击切换', selector: '.btn', ms: 300 }]
    // Case A: closed before step starts
    const resBefore = await runPreStepsWithReloadResilience(steps, {}, {
      ensureContentScript: async () => {},
      sendSingleStep: async () => ({ ok: true }),
      waitForTabCompleteIfLoading: async () => {},
      tabExists: async () => false,
      watchNavigation: () => createFakeNavObserver().observer,
      sleep: async () => {},
      pollIntervalMs: 20,
    })
    expect(resBefore.ok).toBe(false)
    expect(resBefore.error).toContain('标签页已关闭')

    // Case B: closed mid-step while channel tears down
    let alive = true
    const resDuring = await runPreStepsWithReloadResilience(steps, {}, {
      ensureContentScript: async () => {},
      sendSingleStep: async () => {
        alive = false
        throw new Error('The message channel closed before a response was received')
      },
      waitForTabCompleteIfLoading: async () => {},
      tabExists: async () => alive,
      watchNavigation: () => createFakeNavObserver().observer,
      sleep: async () => {},
      pollIntervalMs: 20,
    })
    expect(resDuring.ok).toBe(false)
    expect(resDuring.error).toContain('标签页已关闭')
  })

  it('handles pure wait steps in the service worker even if a reload occurs mid-wait', async () => {
    const steps: ScrapeActionStep[] = [
      { id: 'w1', type: 'wait', label: '等待刷新稳定', ms: 1000 },
      { id: 'c1', type: 'click', label: '确认按钮', selector: '.confirm', ms: 100 },
    ]
    const navs: ReturnType<typeof createFakeNavObserver>[] = []
    let sleepCount = 0
    const sendSingleStep = vi.fn(async () => ({ ok: true, executedCount: 1, logs: ['✓ 确认按钮：已点击元素'] }))
    const deps: PreStepsRunnerDeps = {
      ensureContentScript: async () => {},
      sendSingleStep,
      waitForTabCompleteIfLoading: async () => {},
      tabExists: async () => true,
      watchNavigation: () => {
        const nav = createFakeNavObserver()
        navs.push(nav)
        return nav.observer
      },
      sleep: async () => {
        sleepCount++
        if (sleepCount === 1 && navs[0]) {
          navs[0].triggerNavigation()
        }
      },
      pollIntervalMs: 20,
    }

    const res = await runPreStepsWithReloadResilience(steps, {}, deps)
    expect(res.ok).toBe(true)
    expect(res.reloadedCount).toBe(1)
    expect(res.executedCount).toBe(2)
    expect(sendSingleStep).toHaveBeenCalledTimes(1)
  })

  it('re-injects and retries instead of faking reload success when content script disconnects without navigation', async () => {
    const steps: ScrapeActionStep[] = [
      { id: 's1', type: 'select', label: '切换店铺', selector: '.shop-switcher', paramKey: 'shop', ms: 200 },
    ]
    let ensureCalls = 0
    let attempts = 0
    const sendSingleStep = vi.fn(async () => {
      attempts++
      if (attempts === 1) {
        throw new Error('Could not establish connection. Receiving end does not exist.')
      }
      return { ok: true, executedCount: 1, logs: ['✓ 切换店铺：已选择「二店」'] }
    })

    const nav = createFakeNavObserver({ confirmResult: false })
    const res = await runPreStepsWithReloadResilience(steps, { shop: '二店' }, {
      ensureContentScript: async () => {
        ensureCalls++
      },
      sendSingleStep,
      waitForTabCompleteIfLoading: async () => {},
      tabExists: async () => true,
      watchNavigation: () => nav.observer,
      sleep: async () => {},
      pollIntervalMs: 20,
    })

    expect(res.ok).toBe(true)
    expect(res.reloadedCount).toBe(0)
    expect(res.executedCount).toBe(1)
    expect(sendSingleStep).toHaveBeenCalledTimes(2)
    expect(ensureCalls).toBeGreaterThanOrEqual(2)
    expect(res.logs.join('\n')).not.toContain('已触发页面刷新/跳转')
    expect(res.logs.join('\n')).toContain('已选择「二店」')
  })

  it('fails honestly when content script stays disconnected or channel closes without any page navigation', async () => {
    const steps: ScrapeActionStep[] = [
      { id: 's1', type: 'click', label: '切换店铺', selector: '.shop-btn', ms: 200 },
    ]

    // Case A: persistent "Receiving end does not exist"
    const resDisconnected = await runPreStepsWithReloadResilience(steps, {}, {
      ensureContentScript: async () => {},
      sendSingleStep: async () => {
        throw new Error('Could not establish connection. Receiving end does not exist.')
      },
      waitForTabCompleteIfLoading: async () => {},
      tabExists: async () => true,
      watchNavigation: () => createFakeNavObserver({ confirmResult: false }).observer,
      sleep: async () => {},
      pollIntervalMs: 20,
    })
    expect(resDisconnected.ok).toBe(false)
    expect(resDisconnected.executedCount).toBe(0)
    expect(resDisconnected.reloadedCount).toBe(0)
    expect(resDisconnected.error).toContain('内容脚本失联')

    // Case B: channel closed mid-flight, but confirmNavigation confirms NO reload/URL change occurred
    const resCrashNoNav = await runPreStepsWithReloadResilience(steps, {}, {
      ensureContentScript: async () => {},
      sendSingleStep: async () => {
        throw new Error('The message channel closed before a response was received')
      },
      waitForTabCompleteIfLoading: async () => {},
      tabExists: async () => true,
      watchNavigation: () => createFakeNavObserver({ confirmResult: false }).observer,
      sleep: async () => {},
      pollIntervalMs: 20,
    })
    expect(resCrashNoNav.ok).toBe(false)
    expect(resCrashNoNav.executedCount).toBe(0)
    expect(resCrashNoNav.reloadedCount).toBe(0)
    expect(resCrashNoNav.error).toContain('未检测到页面刷新/跳转')
  })
})
