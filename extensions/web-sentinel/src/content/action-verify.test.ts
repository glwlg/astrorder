// @vitest-environment jsdom
import { afterEach, describe, expect, it } from 'vitest'
import {
  createNetActivityTracker,
  NET_ACTIVITY_STALE_MS,
  pickPreferredElement,
  verifyPostActionOutcome,
} from './action-verify'

function makeSimulatedClock(startMs = 1_700_000_000_000) {
  let current = startMs
  const scheduled: Array<{ at: number; fn: () => void }> = []
  return {
    now: () => current,
    at: (offsetMs: number, fn: () => void) => {
      scheduled.push({ at: startMs + offsetMs, fn })
      scheduled.sort((a, b) => a.at - b.at)
    },
    sleep: async (ms: number) => {
      const target = current + ms
      while (scheduled.length > 0 && scheduled[0].at <= target) {
        const next = scheduled.shift()!
        current = Math.max(current, next.at)
        next.fn()
      }
      current = target
    },
  }
}

function markVisible(el: HTMLElement, width = 88, height = 32) {
  Object.defineProperty(el, 'offsetWidth', { configurable: true, value: width })
  Object.defineProperty(el, 'offsetHeight', { configurable: true, value: height })
}

function markHiddenBox(el: HTMLElement) {
  Object.defineProperty(el, 'offsetWidth', { configurable: true, value: 0 })
  Object.defineProperty(el, 'offsetHeight', { configurable: true, value: 0 })
  el.getClientRects = () => ([] as unknown as DOMRectList)
}

describe('action-verify: visible-element preference & network tracker', () => {
  afterEach(() => {
    document.body.innerHTML = ''
  })

  it('prefers the first VISIBLE matching button over a hidden duplicate copy in DOM (Weaver E9 dual toolbar)', () => {
    document.body.innerHTML = `
      <div class="wea-toolbar-hidden" style="display: none;">
        <button class="ant-btn ant-btn-primary" id="btn-hidden">同 意</button>
      </div>
      <div class="wea-toolbar-visible">
        <button class="ant-btn ant-btn-primary" id="btn-visible">同 意</button>
      </div>
    `
    const hiddenBtn = document.getElementById('btn-hidden') as HTMLButtonElement
    const visibleBtn = document.getElementById('btn-visible') as HTMLButtonElement
    markHiddenBox(hiddenBtn)
    markVisible(visibleBtn)

    const matches = Array.from(document.querySelectorAll('button.ant-btn-primary'))
    expect(matches.length).toBe(2)
    const picked = pickPreferredElement(matches, { preferEnabled: true })
    expect(picked).toBe(visibleBtn)
  })

  it('prefers visible enabled over visible disabled, but never chooses hidden over visible disabled', () => {
    document.body.innerHTML = `
      <button id="hidden-enabled" style="display: none;">同 意</button>
      <button id="visible-disabled" disabled>同 意</button>
      <button id="visible-enabled">同 意</button>
    `
    const hiddenEnabled = document.getElementById('hidden-enabled') as HTMLButtonElement
    const visibleDisabled = document.getElementById('visible-disabled') as HTMLButtonElement
    const visibleEnabled = document.getElementById('visible-enabled') as HTMLButtonElement
    markHiddenBox(hiddenEnabled)
    markVisible(visibleDisabled)
    markVisible(visibleEnabled)

    // Between hidden enabled and visible disabled -> picks visible disabled (so executor reports element_disabled instead of clicking hidden DOM!)
    expect(pickPreferredElement([hiddenEnabled, visibleDisabled], { preferEnabled: true })).toBe(visibleDisabled)
    // When a visible enabled copy also exists -> picks visible enabled
    expect(pickPreferredElement([hiddenEnabled, visibleDisabled, visibleEnabled], { preferEnabled: true })).toBe(
      visibleEnabled,
    )
  })

  it('tracks in-flight requests with >= 0 clamping, >15s stale auto-expiry, and 20-entry mutation ring buffer', () => {
    const tracker = createNetActivityTracker()
    const t0 = 1_700_000_000_000

    // Extra end never drops below 0
    tracker.record({ __astrorderSentinelNetActivity: 1, phase: 'end', method: 'GET', url: '/a', status: 200 }, t0)
    expect(tracker.getInFlightCount(t0)).toBe(0)

    // Start two requests; one finishes, one hangs past 15s stale TTL
    tracker.record({ __astrorderSentinelNetActivity: 1, phase: 'start', method: 'POST', url: '/submit', reqId: 'r1' }, t0)
    tracker.record({ __astrorderSentinelNetActivity: 1, phase: 'start', method: 'GET', url: '/hang', reqId: 'r2' }, t0)
    expect(tracker.getInFlightCount(t0 + 100)).toBe(2)

    tracker.record(
      {
        __astrorderSentinelNetActivity: 1,
        phase: 'end',
        method: 'POST',
        url: '/submit',
        status: 200,
        ok: true,
        snippet: '{"api_status":true}',
        reqId: 'r1',
      },
      t0 + 200,
    )
    expect(tracker.getInFlightCount(t0 + 250)).toBe(1)
    expect(tracker.getInFlightCount(t0 + NET_ACTIVITY_STALE_MS + 10)).toBe(0)

    // Ring buffer caps recentMutations at 20
    for (let i = 0; i < 25; i++) {
      tracker.record(
        {
          __astrorderSentinelNetActivity: 1,
          phase: 'end',
          method: 'POST',
          url: `/m/${i}`,
          status: 200,
          ok: true,
          reqId: `m${i}`,
        },
        t0 + 1000 + i,
      )
    }
    const muts = tracker.getRecentMutations()
    expect(muts.length).toBe(20)
    expect(muts[0].url).toBe('/m/5')
    expect(muts[19].url).toBe('/m/24')
  })
})

describe('action-verify: verifyPostActionOutcome', () => {
  afterEach(() => {
    document.body.innerHTML = ''
  })

  it('waits for slow in-flight POST mutation (>1.5s) and settles 600ms before reporting genuine success', async () => {
    const clock = makeSimulatedClock()
    const tracker = createNetActivityTracker()
    const btn = document.createElement('button')
    btn.textContent = '同 意'
    document.body.appendChild(btn)
    markVisible(btn)

    const actionStartedAt = clock.now()
    // Weaver E9 fires async POST 200ms after click, takes 1,800ms to finish
    clock.at(200, () => {
      tracker.record(
        { __astrorderSentinelNetActivity: 1, phase: 'start', method: 'POST', url: '/api/workflow/reqform/requestOperation', reqId: 'wf1' },
        clock.now(),
      )
    })
    clock.at(2000, () => {
      tracker.record(
        {
          __astrorderSentinelNetActivity: 1,
          phase: 'end',
          method: 'POST',
          url: '/api/workflow/reqform/requestOperation',
          status: 200,
          ok: true,
          snippet: '{"api_status":true,"type":"SUCCESS"}',
          reqId: 'wf1',
        },
        clock.now(),
      )
    })

    const res = await verifyPostActionOutcome({
      label: '同意',
      actionStartedAt,
      beforeUrl: 'http://10.10.10.32:48080/spa/workflow/static4form/index.html',
      beforeDialogs: new Set(),
      lastClickedEl: btn,
      hadClickStep: true,
      executedCount: 1,
      tracker,
      getCurrentUrl: () => 'http://10.10.10.32:48080/spa/workflow/static4form/index.html',
      now: clock.now,
      sleep: clock.sleep,
    })

    expect(res.ok).toBe(true)
    expect(res.detail).toContain('已完成「同意」')
    expect(res.detail).toContain('HTTP 200')
    // Must have waited for POST completion (2000ms) + 600ms settle (>= 2600ms)
    expect(clock.now() - actionStartedAt).toBeGreaterThanOrEqual(2600)
  })

  it('catches late blocking validation error toast rendered during the 600ms settle window', async () => {
    const clock = makeSimulatedClock()
    const tracker = createNetActivityTracker()
    const btn = document.createElement('button')
    document.body.appendChild(btn)

    const actionStartedAt = clock.now()
    clock.at(100, () => {
      tracker.record(
        {
          __astrorderSentinelNetActivity: 1,
          phase: 'end',
          method: 'POST',
          url: '/api/workflow/submit',
          status: 200,
          ok: true,
          snippet: '{"code":0}',
          reqId: 'wf2',
        },
        clock.now(),
      )
    })
    // Late error toast appears 1100ms after start (inside the 600ms settle window after initial 800ms)
    clock.at(1100, () => {
      const errToast = document.createElement('div')
      errToast.className = 'ant-message-error'
      errToast.textContent = '签字意见不能为空，请填写后再提交'
      document.body.appendChild(errToast)
    })

    const res = await verifyPostActionOutcome({
      label: '同意',
      actionStartedAt,
      beforeUrl: 'http://oa.local/form',
      beforeDialogs: new Set(),
      lastClickedEl: btn,
      hadClickStep: true,
      executedCount: 1,
      tracker,
      getCurrentUrl: () => 'http://oa.local/form',
      now: clock.now,
      sleep: clock.sleep,
    })

    expect(res.ok).toBe(false)
    expect(res.error_code).toBe('action_validation_failed')
    expect(res.error).toContain('签字意见不能为空')
  })

  it('detects unexpected AntD confirmation modal with spaced Chinese buttons (确 定 / 取 消)', async () => {
    const clock = makeSimulatedClock()
    const tracker = createNetActivityTracker()
    const btn = document.createElement('button')
    document.body.appendChild(btn)

    const actionStartedAt = clock.now()
    clock.at(300, () => {
      const modal = document.createElement('div')
      modal.className = 'ant-modal-confirm'
      modal.setAttribute('role', 'dialog')
      modal.innerHTML = `
        <div class="ant-modal-confirm-body">是否确认提交当前审批单？</div>
        <div class="ant-modal-confirm-btns">
          <button class="ant-btn">取 消</button>
          <button class="ant-btn ant-btn-primary">确 定</button>
        </div>
      `
      document.body.appendChild(modal)
    })

    const res = await verifyPostActionOutcome({
      label: '同意',
      actionStartedAt,
      beforeUrl: 'http://oa.local/form',
      beforeDialogs: new Set(),
      lastClickedEl: btn,
      hadClickStep: true,
      executedCount: 1,
      tracker,
      getCurrentUrl: () => 'http://oa.local/form',
      now: clock.now,
      sleep: clock.sleep,
    })

    expect(res.ok).toBe(false)
    expect(res.error_code).toBe('confirm_dialog_required')
    expect(res.error).toContain('二次确认弹窗')
    expect(res.error).toContain('是否确认提交当前审批单')
  })

  it('fails with action_submit_failed when mutation returns HTTP 200 with JSON api_status:false', async () => {
    const clock = makeSimulatedClock()
    const tracker = createNetActivityTracker()
    const btn = document.createElement('button')
    document.body.appendChild(btn)

    const actionStartedAt = clock.now()
    clock.at(300, () => {
      tracker.record(
        {
          __astrorderSentinelNetActivity: 1,
          phase: 'end',
          method: 'POST',
          url: '/api/workflow/reqform/requestOperation',
          status: 200,
          ok: true,
          snippet: '{"api_status":false,"msg":"节点已流转"}',
          reqId: 'wf3',
        },
        clock.now(),
      )
    })

    const res = await verifyPostActionOutcome({
      label: '同意',
      actionStartedAt,
      beforeUrl: 'http://oa.local/form',
      beforeDialogs: new Set(),
      lastClickedEl: btn,
      hadClickStep: true,
      executedCount: 1,
      tracker,
      getCurrentUrl: () => 'http://oa.local/form',
      now: clock.now,
      sleep: clock.sleep,
    })

    expect(res.ok).toBe(false)
    expect(res.error_code).toBe('action_submit_failed')
    expect(res.status).toBe(200)
    expect(res.error).toContain('提交接口返回异常（HTTP 200）')
  })

  it('fails with action_no_effect when click triggers zero network requests, no modal, no URL change, and button stays enabled', async () => {
    const clock = makeSimulatedClock()
    const tracker = createNetActivityTracker()
    const btn = document.createElement('button')
    btn.textContent = '同 意'
    document.body.appendChild(btn)
    markVisible(btn)

    const actionStartedAt = clock.now()
    const res = await verifyPostActionOutcome({
      label: '同意',
      actionStartedAt,
      beforeUrl: 'http://oa.local/form',
      beforeDialogs: new Set(),
      lastClickedEl: btn,
      hadClickStep: true,
      executedCount: 1,
      tracker,
      getCurrentUrl: () => 'http://oa.local/form',
      now: clock.now,
      sleep: clock.sleep,
    })

    expect(res.ok).toBe(false)
    expect(res.error_code).toBe('action_no_effect')
    expect(clock.now() - actionStartedAt).toBeGreaterThanOrEqual(4200)
  })

  it('succeeds when URL navigates away OR visible success toast appears OR clicked button is removed after >= 1.6s', async () => {
    // 1. URL changed
    {
      const clock = makeSimulatedClock()
      const tracker = createNetActivityTracker()
      const btn = document.createElement('button')
      document.body.appendChild(btn)
      let currentUrl = 'http://oa.local/form/123'
      clock.at(500, () => {
        currentUrl = 'http://oa.local/done'
      })
      const res = await verifyPostActionOutcome({
        label: '同意',
        actionStartedAt: clock.now(),
        beforeUrl: 'http://oa.local/form/123',
        beforeDialogs: new Set(),
        lastClickedEl: btn,
        hadClickStep: true,
        executedCount: 1,
        tracker,
        getCurrentUrl: () => currentUrl,
        now: clock.now,
        sleep: clock.sleep,
      })
      expect(res.ok).toBe(true)
      expect(res.page_url).toBe('http://oa.local/done')
    }

    // 2. Visible success toast
    {
      document.body.innerHTML = ''
      const clock = makeSimulatedClock()
      const tracker = createNetActivityTracker()
      const btn = document.createElement('button')
      document.body.appendChild(btn)
      clock.at(600, () => {
        const toast = document.createElement('div')
        toast.className = 'ant-message-success'
        toast.textContent = '审批成功'
        document.body.appendChild(toast)
      })
      const res = await verifyPostActionOutcome({
        label: '同意',
        actionStartedAt: clock.now(),
        beforeUrl: 'http://oa.local/form/123',
        beforeDialogs: new Set(),
        lastClickedEl: btn,
        hadClickStep: true,
        executedCount: 1,
        tracker,
        getCurrentUrl: () => 'http://oa.local/form/123',
        now: clock.now,
        sleep: clock.sleep,
      })
      expect(res.ok).toBe(true)
      expect(res.detail).toContain('审批成功')
    }

    // 3. Button disconnected after click (settles >= 1600ms)
    {
      document.body.innerHTML = ''
      const clock = makeSimulatedClock()
      const tracker = createNetActivityTracker()
      const btn = document.createElement('button')
      document.body.appendChild(btn)
      const start = clock.now()
      clock.at(300, () => {
        btn.remove()
      })
      const res = await verifyPostActionOutcome({
        label: '同意',
        actionStartedAt: start,
        beforeUrl: 'http://oa.local/form/123',
        beforeDialogs: new Set(),
        lastClickedEl: btn,
        hadClickStep: true,
        executedCount: 1,
        tracker,
        getCurrentUrl: () => 'http://oa.local/form/123',
        now: clock.now,
        sleep: clock.sleep,
      })
      expect(res.ok).toBe(true)
      expect(clock.now() - start).toBeGreaterThanOrEqual(1600)
    }
  })

  it('never claims success when an active loading spinner hangs past 8s timeout', async () => {
    const clock = makeSimulatedClock()
    const tracker = createNetActivityTracker()
    const btn = document.createElement('button')
    btn.className = 'ant-btn ant-btn-loading'
    document.body.appendChild(btn)

    const start = clock.now()
    const res = await verifyPostActionOutcome({
      label: '同意',
      actionStartedAt: start,
      beforeUrl: 'http://oa.local/form/123',
      beforeDialogs: new Set(),
      lastClickedEl: btn,
      hadClickStep: true,
      executedCount: 1,
      tracker,
      getCurrentUrl: () => 'http://oa.local/form/123',
      now: clock.now,
      sleep: clock.sleep,
    })

    expect(res.ok).toBe(false)
    expect(res.error_code).toBe('action_timeout')
    expect(clock.now() - start).toBeGreaterThanOrEqual(8000)
  })
})
