import { afterEach, describe, expect, it, vi } from 'vitest'
import type { AutoClickRule } from '../shared/types'
import { createAutoClickWatcher, filterMatchingAutoClickRules } from './auto-click'
import { createSpaRouteWatcher } from './spa-route-watcher'

describe('createSpaRouteWatcher & SPA rule reloading', () => {
  afterEach(() => {
    window.history.replaceState({}, '', '/')
    document.body.innerHTML = ''
    vi.useRealTimers()
  })

  it('detects pushState, replaceState, popstate, hashchange, and external notifications with deduplication', () => {
    const events: Array<{ next: string; prev: string }> = []
    const watcher = createSpaRouteWatcher(window, (next, prev) => {
      events.push({ next, prev })
    })

    // 1. history.pushState
    window.history.pushState({}, '', '/oa/approval/123')
    expect(events).toHaveLength(1)
    expect(events[0].next).toContain('/oa/approval/123')

    // Duplicate external notification for the exact same href must be ignored (deduplicated)
    expect(watcher.notifyPossibleChange(window.location.href)).toBe(false)
    expect(events).toHaveLength(1)

    // 2. history.replaceState
    window.history.replaceState({}, '', '/oa/approval/456')
    expect(events).toHaveLength(2)
    expect(events[1].prev).toContain('/oa/approval/123')
    expect(events[1].next).toContain('/oa/approval/456')

    // 3. hashchange
    window.location.hash = '#detail'
    window.dispatchEvent(new HashChangeEvent('hashchange'))
    expect(events).toHaveLength(3)
    expect(events[2].next).toContain('/oa/approval/456#detail')

    // 4. popstate
    window.history.replaceState({}, '', '/oa/home')
    expect(events).toHaveLength(4)
    // Simulate browser back/forward mutating href externally and firing popstate
    let fakeHref = 'https://oa.example.com/oa/home'
    const externalEvents: string[] = []
    const watcher2 = createSpaRouteWatcher(
      window,
      (next) => {
        externalEvents.push(next)
      },
      { hookHistory: false, getHref: () => fakeHref },
    )
    fakeHref = 'https://oa.example.com/oa/tasks'
    window.dispatchEvent(new PopStateEvent('popstate'))
    expect(externalEvents).toEqual(['https://oa.example.com/oa/tasks'])

    // External notifyPossibleChange (e.g. from MAIN-world bridge or Service Worker tabs.onUpdated)
    fakeHref = 'https://oa.example.com/oa/settings'
    expect(watcher2.notifyPossibleChange(fakeHref)).toBe(true)
    expect(watcher2.notifyPossibleChange(fakeHref)).toBe(false)
    expect(externalEvents).toEqual(['https://oa.example.com/oa/tasks', 'https://oa.example.com/oa/settings'])

    // Cleanup detaches all listeners and restores history methods
    watcher.destroy()
    watcher2.destroy()
    window.history.pushState({}, '', '/oa/after-destroy')
    expect(events).toHaveLength(4)
  })

  it('activates new-route auto-click rules and deactivates old-route rules on SPA navigation', () => {
    vi.useFakeTimers()
    const homeRule: AutoClickRule = {
      id: 'rule_home',
      name: '首页公告弹窗',
      enabled: true,
      urlPattern: '*/home*',
      triggerSelector: '',
      triggerText: '系统公告',
      clickSelector: '',
      clickText: '我知道了',
      onlyInOverlay: true,
      delayMs: 0,
      cooldownSec: 1,
      showToast: false,
      createdAt: '2026-12-30T00:00:00Z',
      updatedAt: '2026-12-30T00:00:00Z',
    }
    const approvalRule: AutoClickRule = {
      id: 'rule_approval',
      name: '审批确认弹窗',
      enabled: true,
      urlPattern: '*/approval*',
      triggerSelector: '',
      triggerText: '确认审批',
      clickSelector: '',
      clickText: '确定',
      onlyInOverlay: true,
      delayMs: 0,
      cooldownSec: 1,
      showToast: false,
      createdAt: '2026-12-30T00:00:00Z',
      updatedAt: '2026-12-30T00:00:00Z',
    }
    const allRules = [homeRule, approvalRule]

    let clickedHome = 0
    let clickedApproval = 0
    const autoClick = createAutoClickWatcher(document, {
      pollIntervalMs: 5000,
    })

    const reloadForCurrentRoute = () => {
      autoClick.updateRules(filterMatchingAutoClickRules(allRules, window.location.href, ''))
    }

    window.history.replaceState({}, '', '/home')
    reloadForCurrentRoute()

    const watcher = createSpaRouteWatcher(window, () => {
      reloadForCurrentRoute()
    })

    // Navigate via SPA pushState from /home -> /approval
    window.history.pushState({}, '', '/approval')

    // Mount both an old-route-looking modal and a new-route modal
    document.body.innerHTML = `
      <div role="dialog" class="home-modal">
        <p>系统公告</p>
        <button id="btn-home">我知道了</button>
      </div>
      <div role="dialog" class="approval-modal">
        <p>确认审批</p>
        <button id="btn-approval">确定</button>
      </div>
    `
    document.getElementById('btn-home')!.addEventListener('click', () => {
      clickedHome++
    })
    document.getElementById('btn-approval')!.addEventListener('click', () => {
      clickedApproval++
    })

    autoClick.scanNow()
    expect(clickedApproval).toBe(1)
    expect(clickedHome).toBe(0)

    watcher.destroy()
    autoClick.destroy()
  })
})
