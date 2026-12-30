import { matchesUrlPattern } from '../shared/engine'
import type { AutoClickRule } from '../shared/types'
import { findVisibleOverlayContainers, SENTINEL_INTERNAL_HOST_IDS } from './drawer-table'

const POPUP_OVERLAY_EXTRA_SELECTORS = [
  '.ant-modal-content',
  '.ant-modal-confirm',
  '.ant-notification-notice',
  '.el-dialog',
  '.el-message-box',
  '.arco-modal',
  '.semi-modal-content',
  '.t-dialog',
  '.n-modal',
  '.ivu-modal-content',
  '.swal2-popup',
  '.modal.show .modal-content',
  'dialog[open]',
  '[role="dialog"]',
  '[role="alertdialog"]',
  '[aria-modal="true"]',
]

const CLICKABLE_CANDIDATE_SELECTOR = [
  'button',
  'a',
  '[role="button"]',
  'input[type="button"]',
  'input[type="submit"]',
  '[tabindex]:not([tabindex="-1"])',
  'span',
  'div',
  'i',
  'svg',
].join(', ')

const MAX_CLICKS_PER_RULE_PER_PAGE = 30
const MIN_COOLDOWN_MS = 500
const FALLBACK_POLL_INTERVAL_MS = 1500

export interface AutoClickMatch {
  triggerEl: Element | null
  clickEl: Element
  matchedText: string
}

export interface AutoClickExecutionInfo {
  ruleId: string
  ruleName: string
  pageUrl: string
  pageTitle: string
  matchedText: string
  selectorUsed: string
}

export interface AutoClickWatcherOptions {
  isPickerActive?: () => boolean
  onClicked?: (rule: AutoClickRule, info: AutoClickExecutionInfo) => void
  maxClicksPerPage?: number
  pollIntervalMs?: number
}

function cleanText(raw: string | null | undefined): string {
  return (raw || '').replace(/[\u200B-\u200D\uFEFF]/g, '').replace(/\s+/g, ' ').trim()
}

function isInsideSentinelHost(el: Element): boolean {
  let cur: Element | null = el
  while (cur) {
    if (cur.id && SENTINEL_INTERNAL_HOST_IDS.has(cur.id)) return true
    cur = cur.parentElement
  }
  return false
}

export function isElementVisibleForAutoClick(el: Element | null, minW = 4, minH = 4): boolean {
  if (!el || !el.isConnected || isInsideSentinelHost(el)) return false
  const htmlEl = el as HTMLElement
  if (htmlEl.hidden) return false
  if (el.getAttribute('aria-hidden') === 'true') return false
  const doc = el.ownerDocument || document
  const view = doc.defaultView || window
  try {
    const cs = view.getComputedStyle(el)
    if (cs.display === 'none' || cs.visibility === 'hidden' || Number(cs.opacity) === 0) {
      return false
    }
    if (cs.pointerEvents === 'none') {
      return false
    }
  } catch {
    // ignore computedStyle failures
  }
  const rect = el.getBoundingClientRect()
  if (rect.width >= minW && rect.height >= minH) {
    return true
  }
  // JSDOM / headless test environments often return 0x0 rects even for mounted visible elements.
  // Detect that case cleanly: when body itself has 0x0 rect, fall back to computed style + ancestor walk.
  const bodyRect = doc.body?.getBoundingClientRect()
  const isZeroLayoutEnv = !bodyRect || (bodyRect.width === 0 && bodyRect.height === 0)
  if (!isZeroLayoutEnv) {
    return false
  }
  let cur: Element | null = el.parentElement
  while (cur && cur !== doc.documentElement) {
    if ((cur as HTMLElement).hidden || cur.getAttribute('aria-hidden') === 'true') return false
    try {
      const pcs = view.getComputedStyle(cur)
      if (pcs.display === 'none' || pcs.visibility === 'hidden' || Number(pcs.opacity) === 0) {
        return false
      }
    } catch {
      // ignore
    }
    cur = cur.parentElement
  }
  return true
}

function isElementDisabled(el: Element): boolean {
  if ((el as HTMLButtonElement).disabled === true) return true
  if (el.getAttribute('aria-disabled') === 'true') return true
  if (el.hasAttribute('disabled')) return true
  return false
}

function queryDeep(selector: string, root: Document | ShadowRoot | Element): Element[] {
  const trimmed = (selector || '').trim()
  if (!trimmed) return []
  const out: Element[] = []
  const seen = new Set<Element>()
  const addAll = (list: ArrayLike<Element>) => {
    for (let i = 0; i < list.length; i++) {
      const el = list[i]
      if (!seen.has(el) && !isInsideSentinelHost(el)) {
        seen.add(el)
        out.push(el)
      }
    }
  }
  try {
    addAll(root.querySelectorAll(trimmed))
  } catch {
    return []
  }
  const walkShadow = (node: Document | ShadowRoot | Element) => {
    const all = node.querySelectorAll('*')
    for (let i = 0; i < all.length; i++) {
      const host = all[i]
      if (host.shadowRoot) {
        try {
          addAll(host.shadowRoot.querySelectorAll(trimmed))
        } catch {
          // ignore invalid selector inside shadow root
        }
        walkShadow(host.shadowRoot)
      }
    }
  }
  walkShadow(root)
  return out
}

export function matchesAutoClickText(haystack: string, pattern: string): boolean {
  const needle = (pattern || '').trim()
  if (!needle) return true
  const text = cleanText(haystack)
  if (!text) return false
  const regexMatch = needle.match(/^\/(.+)\/([gimsuy]*)$/)
  if (regexMatch) {
    try {
      const re = new RegExp(regexMatch[1], regexMatch[2].replace(/g/g, ''))
      return re.test(text)
    } catch {
      // fall back to case-insensitive substring
    }
  }
  return text.toLowerCase().includes(needle.toLowerCase())
}

function elementLabelText(el: Element): string {
  const txt = cleanText((el as HTMLElement).innerText ?? el.textContent)
  if (txt) return txt
  const aria = cleanText(el.getAttribute('aria-label'))
  if (aria) return aria
  const title = cleanText(el.getAttribute('title'))
  if (title) return title
  const val = cleanText((el as HTMLInputElement).value)
  return val
}

function resolveClickableAncestor(el: Element): Element {
  let cur: Element | null = el
  for (let depth = 0; depth < 4 && cur; depth++) {
    const tag = cur.tagName.toLowerCase()
    if (tag === 'button' || tag === 'a' || tag === 'input' || cur.getAttribute('role') === 'button') {
      return cur
    }
    cur = cur.parentElement
  }
  return el
}

function isSemanticClickable(el: Element): boolean {
  const tag = el.tagName.toLowerCase()
  if (tag === 'button' || tag === 'a' || tag === 'input' || el.getAttribute('role') === 'button') {
    return true
  }
  if (el.hasAttribute('tabindex') && el.getAttribute('tabindex') !== '-1') {
    return true
  }
  const view = el.ownerDocument?.defaultView || window
  try {
    if (view.getComputedStyle(el).cursor === 'pointer') return true
  } catch {
    // ignore
  }
  return false
}

export function findVisiblePopupOverlays(doc: Document = document): Element[] {
  const found: Element[] = []
  const seen = new Set<Element>()
  const add = (el: Element | null) => {
    if (!el || seen.has(el) || !isElementVisibleForAutoClick(el, 60, 32)) return
    seen.add(el)
    found.push(el)
  }

  for (const el of findVisibleOverlayContainers(doc)) {
    add(el)
  }
  for (const sel of POPUP_OVERLAY_EXTRA_SELECTORS) {
    try {
      for (const el of Array.from(doc.querySelectorAll(sel))) {
        add(el)
      }
    } catch {
      // ignore
    }
  }
  // Return top-most / latest mounted overlays first
  return found.reverse()
}

function findEnclosingOverlay(el: Element, overlays: Element[]): Element | null {
  for (const ov of overlays) {
    if (ov === el || ov.contains(el)) return ov
  }
  const view = el.ownerDocument?.defaultView || window
  let cur: Element | null = el.parentElement
  for (let depth = 0; depth < 8 && cur && cur !== el.ownerDocument?.body; depth++) {
    const role = (cur.getAttribute('role') || '').toLowerCase()
    if (
      role === 'dialog' ||
      role === 'alertdialog' ||
      cur.getAttribute('aria-modal') === 'true' ||
      cur.tagName.toLowerCase() === 'dialog'
    ) {
      return cur
    }
    try {
      const cs = view.getComputedStyle(cur)
      if ((cs.position === 'fixed' || cs.position === 'absolute') && Number.parseInt(cs.zIndex, 10) >= 10) {
        return cur
      }
    } catch {
      // ignore
    }
    cur = cur.parentElement
  }
  return null
}

function findClickTargetInScope(
  scope: Document | Element,
  clickSelector: string,
  clickText: string,
): { clickEl: Element; matchedText: string } | null {
  const sel = (clickSelector || '').trim()
  const txt = (clickText || '').trim()
  if (!sel && !txt) return null

  if (sel) {
    const candidates = queryDeep(sel, scope)
    // Prefer last/topmost visible enabled match
    for (let i = candidates.length - 1; i >= 0; i--) {
      const rawEl = candidates[i]
      if (!isElementVisibleForAutoClick(rawEl) || isElementDisabled(rawEl)) continue
      const clickable = resolveClickableAncestor(rawEl)
      if (isElementDisabled(clickable)) continue
      const label = elementLabelText(rawEl) || elementLabelText(clickable)
      if (txt && !matchesAutoClickText(label, txt)) continue
      return { clickEl: clickable, matchedText: label || sel }
    }
    return null
  }

  // Pure text-based match inside scope: rank exact semantic buttons > exact pointer leaves > substring semantic buttons
  const nodes = Array.from(scope.querySelectorAll(CLICKABLE_CANDIDATE_SELECTOR))
  const lowerNeedle = txt.toLowerCase()
  const isRegex = /^\/(.+)\/([gimsuy]*)$/.test(txt)

  let best: { el: Element; score: number; label: string } | null = null

  for (const node of nodes) {
    if (!isElementVisibleForAutoClick(node) || isElementDisabled(node)) continue
    const label = elementLabelText(node)
    if (!label || label.length > 80) continue
    if (!matchesAutoClickText(label, txt)) continue

    const clickable = resolveClickableAncestor(node)
    if (!isElementVisibleForAutoClick(clickable) || isElementDisabled(clickable)) continue

    const semantic = isSemanticClickable(node) || isSemanticClickable(clickable)
    const exact = !isRegex && label.toLowerCase() === lowerNeedle
    const leafLike = node.children.length === 0 || (node.children.length <= 2 && label.length <= 24)
    if (!semantic && !exact) continue
    if (!semantic && !leafLike) continue

    let score = 0
    if (semantic) score += 100
    if (exact) score += 50
    if (leafLike) score += 20
    score -= Math.min(40, label.length)

    if (!best || score >= best.score) {
      best = { el: clickable, score, label }
    }
  }

  return best ? { clickEl: best.el, matchedText: best.label } : null
}

/**
 * Evaluates one AutoClickRule against the current DOM and returns the visible target element to click,
 * or null if the trigger condition / overlay guard is not currently met.
 */
export function findAutoClickMatch(rule: AutoClickRule, doc: Document = document): AutoClickMatch | null {
  const triggerSel = (rule.triggerSelector || '').trim()
  const triggerText = (rule.triggerText || '').trim()
  const clickSel = (rule.clickSelector || '').trim()
  const clickText = (rule.clickText || '').trim()

  if (!clickSel && !clickText) return null

  const overlays = findVisiblePopupOverlays(doc)

  // Case 1: Explicit triggerSelector configured — trigger element MUST be visible (and match triggerText if set)
  if (triggerSel) {
    const triggers = queryDeep(triggerSel, doc).filter((el) => {
      if (!isElementVisibleForAutoClick(el)) return false
      if (triggerText && !matchesAutoClickText(elementLabelText(el), triggerText)) return false
      return true
    })
    if (triggers.length === 0) return null

    // Inspect newest/topmost visible trigger first
    for (let i = triggers.length - 1; i >= 0; i--) {
      const trig = triggers[i]
      // 1) Look inside the trigger element itself
      const inTrig = findClickTargetInScope(trig, clickSel, clickText)
      if (inTrig) {
        return { triggerEl: trig, clickEl: inTrig.clickEl, matchedText: inTrig.matchedText }
      }
      // 2) If trigger is a sub-element inside a popup (e.g. modal heading), search the enclosing popup container
      const enclosing = findEnclosingOverlay(trig, overlays)
      if (enclosing && enclosing !== trig) {
        const inEnclosing = findClickTargetInScope(enclosing, clickSel, clickText)
        if (inEnclosing) {
          return { triggerEl: trig, clickEl: inEnclosing.clickEl, matchedText: inEnclosing.matchedText }
        }
      }
      // 3) If clickSelector is explicit (or onlyInOverlay is disabled), allow document-wide click target lookup
      if (clickSel || !rule.onlyInOverlay) {
        const inDoc = findClickTargetInScope(doc, clickSel, clickText)
        if (inDoc) {
          return { triggerEl: trig, clickEl: inDoc.clickEl, matchedText: inDoc.matchedText }
        }
      }
    }
    return null
  }

  // Case 2: No triggerSelector — check overlays when onlyInOverlay=true, otherwise document
  if (rule.onlyInOverlay) {
    for (const ov of overlays) {
      if (triggerText && !matchesAutoClickText(elementLabelText(ov), triggerText)) continue
      const hit = findClickTargetInScope(ov, clickSel, clickText)
      if (hit) {
        return { triggerEl: ov, clickEl: hit.clickEl, matchedText: hit.matchedText }
      }
    }
    // If the user explicitly supplied a CSS clickSelector and it matches a visible element whose ancestor
    // is a fixed/floating element (even if not in OVERLAY_DIALOG_SELECTORS), allow matching it when triggerText also matches.
    if (clickSel) {
      const directCandidates = queryDeep(clickSel, doc)
      for (let i = directCandidates.length - 1; i >= 0; i--) {
        const el = directCandidates[i]
        if (!isElementVisibleForAutoClick(el) || isElementDisabled(el)) continue
        const enclosing = findEnclosingOverlay(el, overlays)
        if (!enclosing) continue
        if (triggerText && !matchesAutoClickText(elementLabelText(enclosing), triggerText)) continue
        const clickable = resolveClickableAncestor(el)
        if (isElementDisabled(clickable)) continue
        const label = elementLabelText(el) || elementLabelText(clickable)
        if (clickText && !matchesAutoClickText(label, clickText)) continue
        return { triggerEl: enclosing, clickEl: clickable, matchedText: label || clickSel }
      }
    }
    return null
  }

  if (triggerText && !matchesAutoClickText(elementLabelText(doc.body || doc.documentElement), triggerText)) {
    return null
  }
  const hit = findClickTargetInScope(doc, clickSel, clickText)
  if (!hit) return null
  return { triggerEl: null, clickEl: hit.clickEl, matchedText: hit.matchedText }
}

export function dispatchAutoClick(el: Element): boolean {
  if (!el || !el.isConnected || isElementDisabled(el)) return false
  const htmlEl = el as HTMLElement
  const view = el.ownerDocument?.defaultView || window
  try {
    htmlEl.focus?.({ preventScroll: true })
  } catch {
    // ignore focus failures
  }
  try {
    const rect = el.getBoundingClientRect()
    const clientX = rect.left + rect.width / 2
    const clientY = rect.top + rect.height / 2
    const common: MouseEventInit = {
      bubbles: true,
      cancelable: true,
      composed: true,
      view,
      button: 0,
      buttons: 1,
      clientX,
      clientY,
    }
    if (typeof PointerEvent !== 'undefined') {
      el.dispatchEvent(new PointerEvent('pointerdown', { ...common, pointerId: 1, pointerType: 'mouse', isPrimary: true }))
    }
    el.dispatchEvent(new MouseEvent('mousedown', common))
    if (typeof PointerEvent !== 'undefined') {
      el.dispatchEvent(new PointerEvent('pointerup', { ...common, buttons: 0, pointerId: 1, pointerType: 'mouse', isPrimary: true }))
    }
    el.dispatchEvent(new MouseEvent('mouseup', { ...common, buttons: 0 }))
    if (typeof htmlEl.click === 'function') {
      htmlEl.click()
    } else {
      el.dispatchEvent(new MouseEvent('click', { ...common, buttons: 0 }))
    }
    return true
  } catch {
    try {
      htmlEl.click?.()
      return true
    } catch {
      return false
    }
  }
}

export function filterMatchingAutoClickRules(
  allRules: AutoClickRule[],
  href: string,
  topHref = '',
): AutoClickRule[] {
  return allRules.filter((r) => {
    if (!r || !r.enabled) return false
    if (!(r.clickSelector || '').trim() && !(r.clickText || '').trim()) return false
    const pat = (r.urlPattern || '').trim()
    if (!pat) return true
    if (matchesUrlPattern(href, pat)) return true
    if (topHref && matchesUrlPattern(topHref, pat)) return true
    return false
  })
}

export interface AutoClickWatcherHandle {
  updateRules: (rules: AutoClickRule[]) => void
  scanNow: () => void
  testRuleOnce: (rule: AutoClickRule) => { ok: boolean; matchedText?: string; detail: string }
  destroy: () => void
}

export function createAutoClickWatcher(
  doc: Document = document,
  opts: AutoClickWatcherOptions = {},
): AutoClickWatcherHandle {
  let activeRules: AutoClickRule[] = []
  let observer: MutationObserver | null = null
  let scanTimer: ReturnType<typeof setTimeout> | null = null
  let pollTimer: ReturnType<typeof setInterval> | null = null
  const pendingTimers = new Map<string, ReturnType<typeof setTimeout>>()
  const lastClickedAt = new Map<string, number>()
  const clickCounts = new Map<string, number>()

  const maxClicks = Math.max(1, opts.maxClicksPerPage ?? MAX_CLICKS_PER_RULE_PER_PAGE)
  const pollMs = Math.max(400, opts.pollIntervalMs ?? FALLBACK_POLL_INTERVAL_MS)

  const clearPendingForRule = (ruleId: string) => {
    const t = pendingTimers.get(ruleId)
    if (t !== undefined) {
      clearTimeout(t)
      pendingTimers.delete(ruleId)
    }
  }

  const executeRuleMatch = (rule: AutoClickRule) => {
    pendingTimers.delete(rule.id)
    if (opts.isPickerActive?.()) return

    const now = Date.now()
    const cooldownMs = Math.max(MIN_COOLDOWN_MS, Math.round((rule.cooldownSec ?? 3) * 1000))
    const prevAt = lastClickedAt.get(rule.id) || 0
    if (now - prevAt < cooldownMs) return

    const count = clickCounts.get(rule.id) || 0
    if (count >= maxClicks) return

    const match = findAutoClickMatch(rule, doc)
    if (!match) return

    const ok = dispatchAutoClick(match.clickEl)
    if (!ok) return

    lastClickedAt.set(rule.id, Date.now())
    clickCounts.set(rule.id, count + 1)

    opts.onClicked?.(rule, {
      ruleId: rule.id,
      ruleName: rule.name || '弹框自动点击',
      pageUrl: doc.defaultView?.location?.href || '',
      pageTitle: doc.title || '',
      matchedText: match.matchedText,
      selectorUsed: (rule.clickSelector || '').trim() || `text:${rule.clickText}`,
    })
  }

  const evaluateAllRules = () => {
    if (activeRules.length === 0) return
    if (opts.isPickerActive?.()) return

    const now = Date.now()
    for (const rule of activeRules) {
      if (pendingTimers.has(rule.id)) continue
      const count = clickCounts.get(rule.id) || 0
      if (count >= maxClicks) continue
      const cooldownMs = Math.max(MIN_COOLDOWN_MS, Math.round((rule.cooldownSec ?? 3) * 1000))
      const prevAt = lastClickedAt.get(rule.id) || 0
      if (now - prevAt < cooldownMs) continue

      const match = findAutoClickMatch(rule, doc)
      if (!match) continue

      const delay = Math.max(0, Math.min(10_000, Number(rule.delayMs ?? 300)))
      if (delay === 0) {
        executeRuleMatch(rule)
      } else {
        const timer = setTimeout(() => executeRuleMatch(rule), delay)
        pendingTimers.set(rule.id, timer)
      }
    }
  }

  const scheduleScan = () => {
    if (scanTimer !== null || activeRules.length === 0) return
    scanTimer = setTimeout(() => {
      scanTimer = null
      evaluateAllRules()
    }, 150)
  }

  const stopWatching = () => {
    if (scanTimer !== null) {
      clearTimeout(scanTimer)
      scanTimer = null
    }
    if (pollTimer !== null) {
      clearInterval(pollTimer)
      pollTimer = null
    }
    if (observer) {
      observer.disconnect()
      observer = null
    }
    for (const t of pendingTimers.values()) {
      clearTimeout(t)
    }
    pendingTimers.clear()
  }

  const startWatching = () => {
    if (activeRules.length === 0) {
      stopWatching()
      return
    }
    if (!observer && doc.body) {
      observer = new MutationObserver(() => {
        scheduleScan()
      })
      observer.observe(doc.body, {
        childList: true,
        subtree: true,
        attributes: true,
        attributeFilter: ['style', 'class', 'hidden', 'aria-hidden', 'open'],
      })
    }
    if (pollTimer === null) {
      pollTimer = setInterval(() => {
        evaluateAllRules()
      }, pollMs)
    }
    scheduleScan()
  }

  return {
    updateRules(rules: AutoClickRule[]) {
      const nextIds = new Set(rules.map((r) => r.id))
      for (const id of Array.from(pendingTimers.keys())) {
        if (!nextIds.has(id)) clearPendingForRule(id)
      }
      activeRules = [...rules]
      startWatching()
    },
    scanNow() {
      evaluateAllRules()
    },
    testRuleOnce(rule: AutoClickRule) {
      const match = findAutoClickMatch(rule, doc)
      if (!match) {
        return {
          ok: false,
          detail: rule.onlyInOverlay
            ? '当前页面未找到可见的匹配弹框或目标按钮（若目标不在弹框内，可取消勾选「仅在弹框/遮罩层内匹配」）'
            : '当前页面未找到可见的匹配触发元素或目标按钮',
        }
      }
      const clicked = dispatchAutoClick(match.clickEl)
      if (!clicked) {
        return { ok: false, detail: '已命中元素但触发点击失败（元素可能处于禁用态）' }
      }
      return {
        ok: true,
        matchedText: match.matchedText,
        detail: `已成功点击「${match.matchedText.slice(0, 24)}」`,
      }
    },
    destroy() {
      activeRules = []
      stopWatching()
      lastClickedAt.clear()
      clickCounts.clear()
    },
  }
}
