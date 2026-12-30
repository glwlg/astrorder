// @vitest-environment jsdom
import { afterEach, describe, expect, it, vi } from 'vitest'
import { createEmptyAutoClickRule } from '../shared/presets'
import {
  createAutoClickWatcher,
  filterMatchingAutoClickRules,
  findAutoClickMatch,
  matchesAutoClickText,
} from './auto-click'

describe('Popup Auto-Click Watcher (auto-click.ts)', () => {
  afterEach(() => {
    document.body.innerHTML = ''
    vi.useRealTimers()
  })

  it('matches plain substring and /regex/i patterns safely', () => {
    expect(matchesAutoClickText('系统维护公告：今晚升级', '维护公告')).toBe(true)
    expect(matchesAutoClickText('Session will expire in 30s', '/expire|timeout/i')).toBe(true)
    expect(matchesAutoClickText('普通页面正文', '维护公告')).toBe(false)
    expect(matchesAutoClickText('任意内容', '')).toBe(true)
  })

  it('ignores hidden pre-mounted modals and only matches once visible', () => {
    document.body.innerHTML = `
      <div class="ant-modal-wrap" style="display: none;">
        <div class="ant-modal-content">
          <div class="ant-modal-title">系统通知</div>
          <button class="ant-btn-primary">我知道了</button>
        </div>
      </div>
    `
    const rule = createEmptyAutoClickRule({
      triggerText: '系统通知',
      clickText: '我知道了',
      onlyInOverlay: true,
    })
    expect(findAutoClickMatch(rule, document)).toBeNull()

    // Reveal modal
    const wrap = document.querySelector('.ant-modal-wrap') as HTMLElement
    wrap.style.display = 'block'
    const match = findAutoClickMatch(rule, document)
    expect(match).not.toBeNull()
    expect(match?.clickEl.tagName).toBe('BUTTON')
    expect(match?.matchedText).toBe('我知道了')
  })

  it('respects onlyInOverlay guard so main-page buttons with the same text are NEVER clicked', () => {
    document.body.innerHTML = `
      <main>
        <button id="main-submit" type="button">确定</button>
      </main>
    `
    const rule = createEmptyAutoClickRule({
      clickText: '确定',
      onlyInOverlay: true,
    })
    expect(findAutoClickMatch(rule, document)).toBeNull()

    // Once a real dialog appears with its own "确定" button, ONLY the dialog button matches
    const dialog = document.createElement('div')
    dialog.setAttribute('role', 'dialog')
    dialog.setAttribute('aria-modal', 'true')
    dialog.innerHTML = `<p>提示信息</p><button id="modal-ok" type="button">确定</button>`
    document.body.appendChild(dialog)

    const match = findAutoClickMatch(rule, document)
    expect(match).not.toBeNull()
    expect(match?.clickEl.id).toBe('modal-ok')
  })

  it('finds click target inside enclosing popup when triggerSelector targets a sub-element (e.g. popup title)', () => {
    document.body.innerHTML = `
      <div role="dialog" class="notice-dialog">
        <h3 class="notice-badge">安全提示</h3>
        <p>请确认继续操作</p>
        <button class="confirm-btn" type="button">继续</button>
      </div>
      <button class="other-btn" type="button">继续</button>
    `
    const rule = createEmptyAutoClickRule({
      triggerSelector: '.notice-badge',
      triggerText: '安全提示',
      clickText: '继续',
      onlyInOverlay: true,
    })
    const match = findAutoClickMatch(rule, document)
    expect(match).not.toBeNull()
    expect((match?.clickEl as HTMLElement).className).toBe('confirm-btn')
  })

  it('automatically clicks dynamically injected popup, enforces cooldown, and skips while picker is active', async () => {
    vi.useFakeTimers()
    let pickerActive = true
    const clickedEvents: string[] = []
    let domClicks = 0

    const watcher = createAutoClickWatcher(document, {
      isPickerActive: () => pickerActive,
      onClicked: (_rule, info) => clickedEvents.push(info.matchedText),
      pollIntervalMs: 1000,
    })

    const rule = createEmptyAutoClickRule({
      id: 'ac_test_1',
      name: '自动关公告',
      triggerSelector: '.custom-alert-popup',
      triggerText: '新版本提醒',
      clickSelector: '.custom-alert-close',
      onlyInOverlay: false,
      delayMs: 200,
      cooldownSec: 5,
    })
    watcher.updateRules([rule])

    // Dynamically mount a popup while Visual Picker is active -> MUST NOT click yet!
    const popup = document.createElement('div')
    popup.className = 'custom-alert-popup'
    popup.innerHTML = `<span>新版本提醒</span><button class="custom-alert-close" type="button">关闭</button>`
    popup.querySelector('.custom-alert-close')!.addEventListener('click', () => {
      domClicks++
    })
    document.body.appendChild(popup)

    await vi.advanceTimersByTimeAsync(1500)
    expect(domClicks).toBe(0)
    expect(clickedEvents).toHaveLength(0)

    // Exit Visual Picker -> next scan clicks once after delayMs (200ms)
    pickerActive = false
    watcher.scanNow()
    await vi.advanceTimersByTimeAsync(250)
    expect(domClicks).toBe(1)
    expect(clickedEvents).toEqual(['关闭'])

    // Within 5s cooldown -> must NOT click again even if popup remains mounted
    await vi.advanceTimersByTimeAsync(3000)
    expect(domClicks).toBe(1)

    // After cooldown expires -> clicks again if popup is still visible
    await vi.advanceTimersByTimeAsync(3000)
    expect(domClicks).toBe(2)

    watcher.destroy()
  })

  it('auto-clicks modal when visibility toggles via style/class attribute mutation', async () => {
    vi.useFakeTimers()
    let dismissed = false

    document.body.innerHTML = `
      <div id="idle-modal" role="alertdialog" style="display: none;">
        <div>长时间未操作，是否保持登录？</div>
        <button id="keep-alive" type="button">继续使用</button>
      </div>
    `
    document.getElementById('keep-alive')!.addEventListener('click', () => {
      dismissed = true
      ;(document.getElementById('idle-modal') as HTMLElement).style.display = 'none'
    })

    const watcher = createAutoClickWatcher(document, { pollIntervalMs: 5000 })
    watcher.updateRules([
      createEmptyAutoClickRule({
        triggerText: '保持登录',
        clickText: '继续使用',
        onlyInOverlay: true,
        delayMs: 100,
        cooldownSec: 2,
      }),
    ])

    await vi.advanceTimersByTimeAsync(300)
    expect(dismissed).toBe(false)

    // Toggle style attribute to make modal appear (no childList mutation!)
    ;(document.getElementById('idle-modal') as HTMLElement).style.display = 'block'
    await vi.advanceTimersByTimeAsync(350)
    expect(dismissed).toBe(true)

    watcher.destroy()
  })

  it('filters rules by URL pattern and enabled state', () => {
    const r1 = createEmptyAutoClickRule({
      enabled: true,
      urlPattern: 'https://portal.example.com/*',
      clickText: '关闭',
    })
    const r2 = createEmptyAutoClickRule({
      enabled: false,
      urlPattern: 'https://portal.example.com/*',
      clickText: '关闭',
    })
    const r3 = createEmptyAutoClickRule({
      enabled: true,
      urlPattern: '',
      clickText: '我知道了',
    })
    const matched = filterMatchingAutoClickRules([r1, r2, r3], 'https://portal.example.com/dashboard')
    expect(matched.map((r) => r.id)).toEqual([r1.id, r3.id])
  })
})
