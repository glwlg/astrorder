import type { SentinelFormField } from '../shared/types'

const EXTENSION_HOSTS_SELECTOR =
  '#astrorder-web-sentinel-picker-host, #astrorder-web-sentinel-toast-host, #astrorder-web-sentinel-preview-host, #astrorder-web-sentinel-inspect-host'

const EXCLUDED_CONTAINER_SELECTOR = [
  'nav',
  'header',
  'footer',
  '[role="navigation"]',
  '[role="toolbar"]',
  '[role="menubar"]',
  '[role="menu"]',
  '.ant-pagination',
  '.el-pagination',
  '[class*="pagination"]',
  '[class*="pager"]',
  '[class*="top-nav"]',
  '[class*="header-bar"]',
  '[class*="toolbar"]',
  '[class*="menubar"]',
  '.wea-top',
  '.wf-req-top',
  '.wf-req-top-button',
  '.cke',
  '.cke_top',
  '.cke_bottom',
  '.edui-editor',
  '.edui-toolbar',
  '.ql-toolbar',
  '.tox',
  '.w-e-toolbar',
  '.wea-rich-text',
  '.wea-ckeditor',
  '.wea-browser',
  '.wea-browser-single',
  '.wea-browser-mutil',
  '.wea-associative-search',
  '.wea-hrm-input',
  '[class*="wea-browser"]',
  '.ant-dropdown',
  '.ant-tabs-nav',
].join(', ')

const DROPDOWN_CANDIDATE_SELECTOR = [
  'select',
  '.wea-select',
  '.ant-select',
  '.el-select',
  '.arco-select',
  '.n-select',
  '[role="combobox"]',
].join(', ')

export const DROPDOWN_OPTION_SELECTOR = [
  '.ant-select-dropdown-menu-item',
  '.ant-select-dropdown [role="option"]',
  '.ant-select-dropdown [role="menuitem"]',
  '.ant-select-item-option',
  '.ant-select-dropdown li',
  '.wea-select-dropdown li',
  '.wea-select-dropdown [class*="item"]',
  '.el-select-dropdown__item',
  '.arco-select-option',
  '[role="listbox"] [role="option"]',
  '[role="option"]',
  '[class*="select-dropdown"] li',
].join(', ')

export const DROPDOWN_TRIGGER_SELECTOR =
  '.ant-select-selection, .ant-select-selector, [role="combobox"], .el-select__wrapper, .el-input__inner, .arco-select-view'

const DISABLED_CLASS_RE =
  /(^|\s)(disabled|is-disabled|ant-select-disabled|el-select--disabled|wea-select-disabled|readonly|is-readonly)(\s|$)/i

const NON_DISCRETE_SELECT_CLASS_RE =
  /(^|\s)(ant-select-auto-complete|ant-select-combobox|ant-select-multiple|el-select--multiple|wea-browser|wea-browser-single|wea-browser-mutil)(\s|$)/i

const PLACEHOLDER_RE = /^(?:请选择|选择|请先选择|select|please select|--+|-|无|空|\u00a0*)$/i
const PAGINATION_OPTION_RE = /^\d+\s*(?:条\s*\/\s*页|行\s*\/\s*页|\/\s*page|per\s*page)$/i
const PAGINATION_LABEL_RE = /^(?:每页|条\/页|分页|页数|page\s*size|rows?\s*per\s*page|语言|language|主题|theme)$/i

function escapeCssToken(value: string): string {
  if (typeof CSS !== 'undefined' && typeof CSS.escape === 'function') {
    return CSS.escape(value)
  }
  return value.replace(/[^a-zA-Z0-9_-]/g, '\\$&')
}

function cleanText(raw: string | null | undefined): string {
  return (raw || '').replace(/[\u00a0\s]+/g, ' ').trim()
}

/**
 * Yields one macrotask without using setTimeout so Chrome/Edge background-tab
 * 1,000ms DOM timer clamping never stalls dropdown probing or cleanup.
 */
function yieldUnthrottledTick(): Promise<void> {
  if (typeof MessageChannel !== 'undefined') {
    return new Promise((resolve) => {
      try {
        const ch = new MessageChannel()
        ch.port1.onmessage = () => {
          ch.port1.onmessage = null
          resolve()
        }
        ch.port2.postMessage(0)
      } catch {
        Promise.resolve().then(resolve)
      }
    })
  }
  return Promise.resolve()
}

export function isPlaceholderDropdownText(raw: string | null | undefined): boolean {
  const txt = cleanText(raw)
  return !txt || PLACEHOLDER_RE.test(txt)
}

function sanitizeLabelText(raw: string | null | undefined): string {
  let s = cleanText(raw)
  if (!s) return ''
  // Remove trailing required markers, colons, help icon "?" marks, and "(必填)" suffixes
  s = s
    .replace(/(?:\s*[\(（]\s*(?:必填|必选|required)\s*[\)）]\s*)+$/gi, '')
    .replace(/[\s*＊:：?？]+$/g, '')
    .replace(/^[\s*＊]+/g, '')
    .trim()
  return s
}

function isElementVisibleInternal(el: Element, ignoreOpacity: boolean): boolean {
  if (el.closest(EXTENSION_HOSTS_SELECTOR)) return false
  if (el.closest('.ant-select-dropdown-hidden, [hidden], [aria-hidden="true"]')) return false
  try {
    const view = el.ownerDocument?.defaultView || window
    let cur: Element | null = el
    let depth = 0
    while (cur && cur !== el.ownerDocument?.documentElement && depth < 7) {
      const cs = view.getComputedStyle(cur)
      if (cs.display === 'none' || cs.visibility === 'hidden') {
        return false
      }
      if (!ignoreOpacity && cs.opacity !== '' && Number(cs.opacity) === 0) {
        return false
      }
      cur = cur.parentElement
      depth++
    }
  } catch {
    // ignore computed style errors
  }
  // In jsdom tests getBoundingClientRect / offset* return zeros; only check box geometry in real browsers
  const isJsdom = typeof navigator !== 'undefined' && /jsdom/i.test(navigator.userAgent || '')
  if (!isJsdom) {
    if (ignoreOpacity) {
      // Popup options may be paused at CSS transform: scaleY(0) in background tabs;
      // offsetWidth/offsetHeight & getClientRects() ignore CSS transforms while still rejecting display:none.
      const hEl = el as HTMLElement
      if (hEl.offsetWidth <= 0 && hEl.offsetHeight <= 0 && el.getClientRects().length === 0) {
        return false
      }
    } else {
      const rect = el.getBoundingClientRect()
      if (rect.width <= 1 || rect.height <= 1) {
        return false
      }
    }
  }
  return true
}

function isElementVisible(el: Element): boolean {
  return isElementVisibleInternal(el, false)
}

/**
 * Dropdown popup option visibility check.
 * Intentionally ignores `opacity: 0` because Chrome/Edge background tabs pause
 * CSS enter animations (like Ant Design's `slide-up-enter`) at frame 0 (`opacity: 0`)
 * even while `display: block` and real layout dimensions are present.
 */
export function isDropdownOptionVisible(el: Element): boolean {
  return isElementVisibleInternal(el, true)
}

export function isDropdownDisabled(el: Element): boolean {
  if ((el as HTMLSelectElement).disabled) return true
  if (el.getAttribute('aria-disabled') === 'true' || el.getAttribute('readonly') !== null) return true
  if (DISABLED_CLASS_RE.test(String(el.className || ''))) return true
  if (el.closest('.ant-select-disabled, .el-select--disabled, .wea-select-disabled, [aria-disabled="true"]')) {
    return true
  }
  const innerInput = el.querySelector('select, input:not([type="hidden"])') as HTMLInputElement | null
  if (innerInput?.disabled) return true
  try {
    const view = el.ownerDocument?.defaultView || window
    const cs = view.getComputedStyle(el)
    if (cs.pointerEvents === 'none') return true
  } catch {
    // ignore
  }
  return false
}

function isNonDiscreteSearchOrBrowserControl(el: Element): boolean {
  if (el instanceof HTMLSelectElement) return false
  const tag = el.tagName.toLowerCase()
  // Bare <input role="combobox"> / <textarea role="combobox"> are search/autocomplete boxes, not discrete selects
  if (tag === 'input' || tag === 'textarea') return true
  if (NON_DISCRETE_SELECT_CLASS_RE.test(String(el.className || ''))) return true
  if (
    el.querySelector(
      '.wea-browser, [class*="wea-browser"], .icon-coms-Browse-box, .ant-select-auto-complete, .ant-select-combobox, .ant-select-multiple',
    )
  ) {
    return true
  }
  return false
}

export function readDropdownCurrentValue(el: Element): string {
  if (el instanceof HTMLSelectElement) {
    const opt = el.selectedOptions?.[0]
    const txt = cleanText(opt?.textContent)
    return el.value.trim() && !isPlaceholderDropdownText(txt) ? txt : ''
  }
  const selectedNode = el.querySelector(
    '.ant-select-selection-selected-value, .ant-select-selection-item, .el-select__selected-item:not(.is-transparent), .arco-select-view-value, .n-base-selection-input__content',
  )
  if (selectedNode) {
    const txt = cleanText(selectedNode.textContent)
    return !isPlaceholderDropdownText(txt) ? txt : ''
  }
  const renderedNode = el.querySelector('.ant-select-selection__rendered')
  if (renderedNode && !renderedNode.querySelector('.ant-select-selection__placeholder')) {
    const txt = cleanText(renderedNode.textContent)
    if (!isPlaceholderDropdownText(txt)) return txt
  }
  const innerSelect = el.querySelector('select') as HTMLSelectElement | null
  if (innerSelect && innerSelect.value.trim()) {
    const opt = innerSelect.selectedOptions?.[0]
    const txt = cleanText(opt?.textContent)
    if (!isPlaceholderDropdownText(txt)) return txt
  }
  const innerInput = el.querySelector('input:not([type="hidden"])') as HTMLInputElement | null
  if (innerInput?.value?.trim() && !isPlaceholderDropdownText(innerInput.value)) {
    return cleanText(innerInput.value)
  }
  return ''
}

function isUsableLabel(raw: string): boolean {
  if (!raw || raw.length > 28) return false
  if (isPlaceholderDropdownText(raw)) return false
  if (PAGINATION_LABEL_RE.test(raw)) return false
  if (/^\d+$/.test(raw)) return false
  return true
}

function extractNodeLabelText(node: Element | null | undefined): string {
  if (!node) return ''
  // Avoid grabbing entire form sections that contain nested inputs/selects
  if (node.querySelector('select, textarea, input:not([type="hidden"]), .ant-select, .el-select, [role="combobox"]')) {
    return ''
  }
  const clone = node.cloneNode(true) as Element
  for (const noise of Array.from(
    clone.querySelectorAll(
      'svg, script, style, [hidden], [style*="display: none" i], [style*="display:none" i], .ant-tooltip, .ant-popover, [role="tooltip"], [class*="tooltip"], [class*="popover"], [class*="tip-content"], [class*="help-text"]',
    ),
  )) {
    noise.remove()
  }
  const cleanedClone = sanitizeLabelText(clone.textContent)
  const rawInner =
    typeof (node as HTMLElement).innerText === 'string'
      ? sanitizeLabelText((node as HTMLElement).innerText)
      : ''
  if (rawInner && cleanedClone) {
    return rawInner.length <= cleanedClone.length ? rawInner : cleanedClone
  }
  return rawInner || cleanedClone
}

function getTableCellVisualSpan(tr: Element, targetCell: Element): { start: number; end: number } | null {
  let col = 0
  for (const child of Array.from(tr.children)) {
    if (child.tagName !== 'TD' && child.tagName !== 'TH') continue
    const span = Math.max(1, Number((child as HTMLTableCellElement).colSpan) || 1)
    if (child === targetCell) {
      return { start: col, end: col + span }
    }
    col += span
  }
  return null
}

function findOverlappingCellInRow(tr: Element, span: { start: number; end: number }): Element | null {
  let col = 0
  let fallbackSingle: Element | null = null
  let nonEmptyCount = 0
  for (const child of Array.from(tr.children)) {
    if (child.tagName !== 'TD' && child.tagName !== 'TH') continue
    const cSpan = Math.max(1, Number((child as HTMLTableCellElement).colSpan) || 1)
    const cStart = col
    const cEnd = col + cSpan
    col = cEnd
    const txt = extractNodeLabelText(child)
    if (txt) {
      nonEmptyCount++
      fallbackSingle = child
    }
    if (cStart < span.end && cEnd > span.start && txt) {
      return child
    }
  }
  return nonEmptyCount === 1 ? fallbackSingle : null
}

export function inferDropdownLabel(el: Element): string {
  const doc = el.ownerDocument || document

  // 1. Explicit <label for="id"> or wrapping <label>
  const idCandidates = [
    el.getAttribute('id'),
    el.querySelector('select, input')?.getAttribute('id'),
  ].filter((v): v is string => Boolean(v && v.trim()))
  for (const id of idCandidates) {
    try {
      const lbl = doc.querySelector(`label[for="${escapeCssToken(id)}"]`)
      const txt = extractNodeLabelText(lbl)
      if (isUsableLabel(txt)) return txt
    } catch {
      // ignore invalid CSS id
    }
  }
  const wrapLabel = el.closest('label')
  if (wrapLabel) {
    const clone = wrapLabel.cloneNode(true) as Element
    for (const ctrl of Array.from(clone.querySelectorAll('select, input, textarea, .ant-select, .el-select, [role="combobox"]'))) {
      ctrl.remove()
    }
    const txt = sanitizeLabelText(clone.textContent)
    if (isUsableLabel(txt)) return txt
  }

  // 2. ARIA / data-label attributes
  const labelledBy = (el.getAttribute('aria-labelledby') || '').trim()
  if (labelledBy) {
    const parts = labelledBy
      .split(/\s+/)
      .map((refId) => extractNodeLabelText(doc.getElementById(refId)))
      .filter(Boolean)
    const combined = sanitizeLabelText(parts.join(' '))
    if (isUsableLabel(combined)) return combined
  }
  for (const attr of ['aria-label', 'data-label', 'data-field-name', 'data-fieldname', 'data-title', 'title']) {
    const raw = sanitizeLabelText(el.getAttribute(attr))
    if (isUsableLabel(raw)) return raw
  }

  // 3. AntD / Element / Weaver form-item container label
  const formItem = el.closest(
    '.ant-form-item, .el-form-item, .wea-form-item, .wf-req-form-field, [class*="form-item"], [class*="field-item"], [class*="field-wrap"]',
  )
  if (formItem) {
    const labelNode = formItem.querySelector(
      '.ant-form-item-label, .el-form-item__label, .wea-form-item-label, label, [class*="field-label"], [class*="form-label"], [class*="item-label"]',
    )
    const txt = extractNodeLabelText(labelNode)
    if (isUsableLabel(txt)) return txt
  }

  // 4. Stacked vertical label sibling directly above the dropdown wrapper (common in Weaver E9 forms)
  let cur: Element | null = el
  for (let depth = 0; depth < 4 && cur; depth++) {
    let prev = cur.previousElementSibling
    let hops = 0
    while (prev && hops < 2) {
      const txt = extractNodeLabelText(prev)
      if (isUsableLabel(txt)) return txt
      prev = prev.previousElementSibling
      hops++
    }
    const parent: Element | null = cur.parentElement
    if (!parent || parent === doc.body || parent.tagName.toLowerCase() === 'td' || parent.tagName.toLowerCase() === 'tr') {
      break
    }
    cur = parent
  }

  // 5. OA Table cell layouts: label inside same cell, preceding <td>/<th>, or colSpan-aligned row above
  const td = el.closest('td')
  if (td && td.parentElement) {
    // 5a. Check sibling text inside the same <td> above the select (stacked label inside one cell)
    let innerCur: Element | null = el
    while (innerCur && innerCur.parentElement && innerCur.parentElement !== td) {
      innerCur = innerCur.parentElement
    }
    if (innerCur && innerCur.previousElementSibling) {
      const txt = extractNodeLabelText(innerCur.previousElementSibling)
      if (isUsableLabel(txt)) return txt
    }
    // 5b. Preceding <td>/<th> in same <tr> (classic 2-col / 4-col OA form table)
    const prevCell = td.previousElementSibling
    if (prevCell && (prevCell.tagName === 'TD' || prevCell.tagName === 'TH')) {
      const txt = extractNodeLabelText(prevCell)
      if (isUsableLabel(txt)) return txt
    }
    // 5c. Cell directly above in previous <tr> accounting for colSpan & Weaver Excel empty spacer rows
    const tr = td.parentElement
    const span = getTableCellVisualSpan(tr, td)
    if (span) {
      let prevRow = tr.previousElementSibling
      let rowHops = 0
      while (prevRow && rowHops < 3) {
        if (prevRow.tagName === 'TR') {
          const rowText = cleanText(prevRow.textContent)
          if (rowText) {
            const aboveCell = findOverlappingCellInRow(prevRow, span)
            const txt = extractNodeLabelText(aboveCell)
            if (isUsableLabel(txt)) return txt
            break
          }
        }
        prevRow = prevRow.previousElementSibling
        rowHops++
      }
    }
  }

  return ''
}

export function isDropdownRequired(el: Element): boolean {
  if (el.hasAttribute('required') || el.getAttribute('aria-required') === 'true') return true
  if (el.matches('.ant-form-item-required, .is-required, .wea-required, [viewtype="2"]')) return true
  const innerCtrl = el.querySelector('select, input')
  if (innerCtrl && (innerCtrl.hasAttribute('required') || innerCtrl.getAttribute('aria-required') === 'true')) {
    return true
  }

  // Check immediate next sibling (Weaver E9 often places a red "*" or required icon right after .wea-select / .ant-select)
  const nextSib = el.nextElementSibling
  if (nextSib) {
    if (
      nextSib.matches('.wea-required, .wea-required-icon, [class*="required"], img[src*="BacoError" i]') ||
      (nextSib.children.length === 0 && cleanText(nextSib.textContent) === '*' && isElementVisible(nextSib))
    ) {
      return true
    }
  }

  // Check nearest field container (intentionally excluding .wea-select itself so sibling "*" markers are inspected)
  const container =
    el.closest('.ant-form-item, .el-form-item, .wea-form-item, [class*="form-item"], [class*="field-wrap"], [class*="field-item"], td') ||
    el.parentElement
  if (!container) return false

  if (
    container.matches('.ant-form-item-required, .is-required, .wea-required, [viewtype="2"]') ||
    container.querySelector(
      '.ant-form-item-required, .is-required, .wea-required, .wea-required-icon, [class*="required"], [viewtype="2"], img[src*="BacoError" i]',
    )
  ) {
    return true
  }

  // Check literal "*" marker placed inside the field wrapper (like Weaver E9 red "*" right next to the dropdown)
  for (const node of Array.from(container.querySelectorAll('span, i, em, font, sup, div'))) {
    if (node.children.length > 0) continue
    if (cleanText(node.textContent) === '*') {
      if (isElementVisible(node)) return true
    }
  }
  return false
}

function isStableFormId(id: string): boolean {
  if (!id || id.length > 64) return false
  if (/^field\d+$/i.test(id)) return true // Weaver E-cology semantic field IDs (e.g. field12345)
  if (/^[:_]/.test(id)) return false
  if (/^(el|ant|rc|mui|radix|headlessui|vue|ng|react|ember)[-_]\d+/i.test(id)) return false
  if (/[0-9a-f]{8,}/i.test(id)) return false
  if (/\d{6,}/.test(id)) return false
  return true
}

export function buildStableFormSelector(el: Element): string {
  const doc = el.ownerDocument || document
  const unique = (sel: string): string | null => {
    try {
      return doc.querySelectorAll(sel).length === 1 ? sel : null
    } catch {
      return null
    }
  }

  for (const attr of ['data-testid', 'data-fieldmark', 'fieldid', 'data-field']) {
    const val = el.getAttribute(attr)?.trim()
    if (val) {
      const hit = unique(`[${attr}="${val.replace(/"/g, '\\"')}"]`)
      if (hit) return hit
    }
  }

  const tag = el.tagName.toLowerCase()
  const name = el.getAttribute('name')?.trim()
  if (name) {
    const hit = unique(`${tag}[name="${name.replace(/"/g, '\\"')}"]`)
    if (hit) return hit
  }

  if (el.id && isStableFormId(el.id)) {
    const hit = unique(`#${escapeCssToken(el.id)}`)
    if (hit) return hit
  }

  // Also check if a direct child <select>/<input> has a stable id/name and our wrapper uniquely owns it
  const innerNamed = el.querySelector('select[name], select[id], input[name]')
  if (innerNamed && innerNamed !== el) {
    const innerName = innerNamed.getAttribute('name')?.trim()
    if (innerName) {
      const hit = unique(`${innerNamed.tagName.toLowerCase()}[name="${innerName.replace(/"/g, '\\"')}"]`)
      if (hit && innerNamed instanceof HTMLSelectElement && isElementVisible(innerNamed)) return hit
    }
  }

  const segments: string[] = []
  let current: Element | null = el
  let depth = 0
  while (current && current !== doc.body && current !== doc.documentElement && depth < 7) {
    const curTag = current.tagName.toLowerCase()
    if (current.id && isStableFormId(current.id)) {
      segments.unshift(`#${escapeCssToken(current.id)}`)
      const hit = unique(segments.join(' > '))
      if (hit) return hit
      break
    }
    const fm = current.getAttribute('data-fieldmark')?.trim() || current.getAttribute('fieldid')?.trim()
    if (fm) {
      const attrName = current.hasAttribute('data-fieldmark') ? 'data-fieldmark' : 'fieldid'
      segments.unshift(`[${attrName}="${fm.replace(/"/g, '\\"')}"]`)
      const hit = unique(segments.join(' > '))
      if (hit) return hit
      break
    }
    let seg = curTag
    const cls = Array.from(current.classList || [])
      .filter((c) => /^[a-zA-Z_-][a-zA-Z0-9_-]{0,36}$/.test(c) && !/^(is-|has-|active|hover|focus|open|show)/.test(c))
      .slice(0, 2)
    if (cls.length > 0) seg += cls.map((c) => `.${escapeCssToken(c)}`).join('')
    if (current.parentElement) {
      const sibs = Array.from(current.parentElement.children).filter((c) => c.tagName === current!.tagName)
      if (sibs.length > 1) {
        seg += `:nth-of-type(${sibs.indexOf(current) + 1})`
      }
    }
    segments.unshift(seg)
    const cand = segments.join(' > ')
    if (unique(cand)) return cand
    current = current.parentElement
    depth++
  }
  return segments.join(' > ') || tag
}

function cleanOptionsList(rawTexts: string[]): string[] {
  const out: string[] = []
  const seen = new Set<string>()
  for (const raw of rawTexts) {
    const txt = cleanText(raw)
    if (!txt || isPlaceholderDropdownText(txt)) continue
    if (seen.has(txt)) continue
    seen.add(txt)
    out.push(txt)
    if (out.length >= 40) break
  }
  return out
}

function isPaginationOptionSet(options: string[]): boolean {
  if (options.length === 0) return false
  const paginationHits = options.filter((o) => PAGINATION_OPTION_RE.test(o)).length
  return paginationHits >= Math.ceil(options.length * 0.5)
}

function collectAriaControlledOptionElements(el: Element, trigger: Element, searchDocs: Document[]): HTMLElement[] {
  const ids = new Set<string>()
  const nodesToCheck = [
    el,
    trigger,
    ...Array.from(el.querySelectorAll('[aria-controls], [aria-owns]')),
  ]
  for (const node of nodesToCheck) {
    for (const attr of ['aria-controls', 'aria-owns']) {
      const raw = (node.getAttribute(attr) || '').trim()
      if (!raw) continue
      for (const token of raw.split(/\s+/)) {
        if (token) ids.add(token)
      }
    }
  }
  if (ids.size === 0) return []
  const out: HTMLElement[] = []
  const seen = new Set<HTMLElement>()
  for (const doc of searchDocs) {
    for (const id of ids) {
      const listEl = doc.getElementById(id)
      if (!listEl) continue
      if (listEl.closest('.ant-select-dropdown-hidden, [hidden]')) continue
      const candidates = listEl.querySelectorAll(
        `${DROPDOWN_OPTION_SELECTOR}, li, [role="option"], [role="menuitem"]`,
      )
      for (const node of Array.from(candidates)) {
        if (!(node instanceof HTMLElement) || seen.has(node)) continue
        seen.add(node)
        out.push(node)
      }
    }
  }
  return out
}

export function extractStaticDropdownOptions(el: Element): string[] {
  if (el instanceof HTMLSelectElement) {
    return cleanOptionsList(Array.from(el.options).map((o) => o.textContent || o.label || ''))
  }

  // Check for a hidden backing <select> inside the wrapper or immediate parent container (common in Weaver / AntD wrappers)
  const backingSelect =
    (el.querySelector('select') as HTMLSelectElement | null) ||
    (el.parentElement?.querySelector(':scope > select') as HTMLSelectElement | null)
  if (backingSelect) {
    const opts = cleanOptionsList(Array.from(backingSelect.options).map((o) => o.textContent || o.label || ''))
    if (opts.length > 0) return opts
  }

  // Check aria-controls / aria-owns listbox already present in DOM (including hidden static menus)
  const doc = el.ownerDocument || document
  const ctrl = el.matches('[aria-controls], [aria-owns]')
    ? el
    : el.querySelector('[aria-controls], [aria-owns]')
  const listId = (ctrl?.getAttribute('aria-controls') || ctrl?.getAttribute('aria-owns') || '').trim()
  if (listId) {
    const listEl = doc.getElementById(listId)
    if (listEl) {
      const optEls = Array.from(listEl.querySelectorAll(`${DROPDOWN_OPTION_SELECTOR}, li`))
      const opts = cleanOptionsList(optEls.map((o) => o.textContent || ''))
      if (opts.length > 0) return opts
    }
  }

  return []
}

function collectVisiblePopupOptions(docs: Document[]): HTMLElement[] {
  const list: HTMLElement[] = []
  const seen = new Set<HTMLElement>()
  for (const doc of docs) {
    for (const node of Array.from(doc.querySelectorAll(DROPDOWN_OPTION_SELECTOR))) {
      if (!(node instanceof HTMLElement) || seen.has(node)) continue
      if (isDropdownOptionVisible(node)) {
        seen.add(node)
        list.push(node)
      }
    }
  }
  return list
}

function expandSearchDocsWithTop(searchDocs: Document[]): Document[] {
  const out = [...searchDocs]
  try {
    const topDoc = window.top?.document
    if (topDoc && !out.includes(topDoc)) out.push(topDoc)
  } catch {
    // cross-origin top frame
  }
  return out
}

/**
 * Opens a custom SPA dropdown (AntD v3–v5, Weaver E9, ElementUI, Arco, ARIA) and
 * returns the live popup option elements as fast as possible via MutationObserver
 * + unthrottled MessageChannel ticks (immune to Chrome background-tab 1000ms timer
 * clamping and frozen `opacity: 0` enter animations).
 */
export async function openDropdownAndCollectOptions(
  el: Element,
  baseSearchDocs: Document[],
  timeoutMs = 240,
): Promise<{ options: HTMLElement[]; trigger: HTMLElement; beforeOpts: Set<HTMLElement> }> {
  const searchDocs = expandSearchDocsWithTop(baseSearchDocs)
  const beforeOpts = new Set<HTMLElement>(collectVisiblePopupOptions(searchDocs))
  const trigger =
    (el.querySelector(DROPDOWN_TRIGGER_SELECTOR) as HTMLElement | null) || (el as HTMLElement)

  const readFreshOptions = (): HTMLElement[] => {
    // 1. Direct aria-controls / aria-owns listbox (exact binding on AntD v3/v5 & ARIA comboboxes)
    const ariaOpts = collectAriaControlledOptionElements(el, trigger, searchDocs)
    const freshAria = ariaOpts.filter((o) => !beforeOpts.has(o))
    if (freshAria.length > 0) return freshAria
    // 2. Newly visible popup options across documents (ignoring opacity: 0 animation frames)
    const visible = collectVisiblePopupOptions(searchDocs)
    const freshVisible = visible.filter((o) => !beforeOpts.has(o))
    if (freshVisible.length > 0) return freshVisible
    // 3. Re-shown aria-controlled listbox (previously cached portal)
    if (ariaOpts.length > 0) return ariaOpts
    return []
  }

  // Trigger open: dispatch mousedown first, yield 1 unthrottled tick (~1ms).
  // If AntD v4/v5 already opened on mousedown, DO NOT fire a second click() that could toggle it shut!
  // Otherwise (AntD v3 / ElementUI / Arco), dispatch click().
  try {
    trigger.dispatchEvent(new MouseEvent('mousedown', { bubbles: true, cancelable: true }))
  } catch {
    return { options: [], trigger, beforeOpts }
  }
  await yieldUnthrottledTick()

  let found = readFreshOptions()
  if (found.length > 0) {
    return { options: found, trigger, beforeOpts }
  }

  const expandedOnMouseDown =
    trigger.getAttribute('aria-expanded') === 'true' ||
    el.getAttribute('aria-expanded') === 'true' ||
    el.classList.contains('ant-select-open')
  if (!expandedOnMouseDown) {
    try {
      trigger.click()
    } catch {
      return { options: [], trigger, beforeOpts }
    }
    await yieldUnthrottledTick()
    found = readFreshOptions()
    if (found.length > 0) {
      return { options: found, trigger, beforeOpts }
    }
  }

  // Wait reactively via MutationObserver (fires in 0-15ms even in throttled background tabs)
  // with a single bounded safety timeout.
  const waited = await new Promise<HTMLElement[]>((resolve) => {
    let settled = false
    const observers: MutationObserver[] = []
    let timer: ReturnType<typeof setTimeout> | null = null

    const finish = (opts: HTMLElement[]) => {
      if (settled) return
      settled = true
      if (timer !== null) clearTimeout(timer)
      for (const obs of observers) {
        try {
          obs.disconnect()
        } catch {
          // ignore
        }
      }
      resolve(opts)
    }

    const checkNow = () => {
      const hits = readFreshOptions()
      if (hits.length > 0) finish(hits)
    }

    for (const doc of searchDocs) {
      const target = doc.body || doc.documentElement
      if (!target) continue
      try {
        const obs = new MutationObserver(() => checkNow())
        obs.observe(target, {
          childList: true,
          subtree: true,
          attributes: true,
          attributeFilter: ['class', 'style', 'aria-expanded', 'aria-controls', 'hidden'],
        })
        observers.push(obs)
      } catch {
        // ignore observer errors on restricted docs
      }
    }

    checkNow()
    if (!settled) {
      timer = setTimeout(() => finish(readFreshOptions()), Math.max(80, timeoutMs))
    }
  })

  return { options: waited, trigger, beforeOpts }
}

async function closeProbedDropdown(
  el: Element,
  trigger: HTMLElement,
  searchDocs: Document[],
  beforeOpts: Set<HTMLElement>,
): Promise<void> {
  try {
    const doc = el.ownerDocument || document
    const active = doc.activeElement as HTMLElement | null
    const esc = new KeyboardEvent('keydown', { key: 'Escape', code: 'Escape', bubbles: true, cancelable: true })
    ;(active || trigger).dispatchEvent(esc)
    doc.dispatchEvent(esc)
    await yieldUnthrottledTick()

    const expandedDocs = expandSearchDocsWithTop(searchDocs)
    const remaining = collectVisiblePopupOptions(expandedDocs).filter((o) => !beforeOpts.has(o))
    if (remaining.length > 0 || el.classList.contains('ant-select-open')) {
      doc.body?.dispatchEvent(new MouseEvent('mousedown', { bubbles: true, cancelable: true }))
      doc.body?.click()
      try {
        trigger.blur()
      } catch {
        // ignore
      }
      await yieldUnthrottledTick()
    }
  } catch {
    // ignore cleanup issues
  }
}

async function probeCustomDropdownOptions(
  el: Element,
  searchDocs: Document[],
  probeTimeoutMs: number,
): Promise<string[]> {
  const { options, trigger, beforeOpts } = await openDropdownAndCollectOptions(el, searchDocs, probeTimeoutMs)
  const harvested = cleanOptionsList(options.map((o) => o.textContent || ''))
  await closeProbedDropdown(el, trigger, searchDocs, beforeOpts)
  return harvested
}

function collectDocumentsWithFrames(rootDoc: Document = document, depth = 0, out: Document[] = []): Document[] {
  if (!out.includes(rootDoc)) out.push(rootDoc)
  if (depth >= 3) return out
  for (const frame of Array.from(rootDoc.querySelectorAll('iframe'))) {
    try {
      const subDoc = frame.contentDocument
      if (subDoc) collectDocumentsWithFrames(subDoc, depth + 1, out)
    } catch {
      // cross-origin iframe handled separately by service worker frame loop
    }
  }
  return out
}

function isNestedInsideAlreadySelected(el: Element, accepted: Element[]): boolean {
  for (const other of accepted) {
    if (other !== el && other.contains(el)) return true
  }
  return false
}

export function findEditableDropdownElements(rootDoc: Document = document, scopeEl?: Element | null): Element[] {
  const docs = scopeEl ? [scopeEl.ownerDocument || rootDoc] : collectDocumentsWithFrames(rootDoc)
  const rawCandidates: Element[] = []
  for (const doc of docs) {
    const root: Document | Element = scopeEl && doc === (scopeEl.ownerDocument || rootDoc) ? scopeEl : doc
    for (const node of Array.from(root.querySelectorAll(DROPDOWN_CANDIDATE_SELECTOR))) {
      if (node.closest(EXTENSION_HOSTS_SELECTOR)) continue
      if (node.closest(EXCLUDED_CONTAINER_SELECTOR)) continue
      if (isNonDiscreteSearchOrBrowserControl(node)) continue
      if (!isElementVisible(node)) continue
      if (isDropdownDisabled(node)) continue
      rawCandidates.push(node)
    }
  }

  // Deduplicate nested wrappers (e.g. .wea-select > .ant-select > [role="combobox"]):
  // prefer the outermost semantic dropdown wrapper (.wea-select / .ant-select / .el-select / select)
  const accepted: Element[] = []
  for (const el of rawCandidates) {
    if (isNestedInsideAlreadySelected(el, accepted)) continue
    for (let i = accepted.length - 1; i >= 0; i--) {
      if (el.contains(accepted[i])) {
        accepted.splice(i, 1)
      }
    }
    accepted.push(el)
  }
  return accepted
}

export function findDropdownElementByLabel(label: string, rootDoc: Document = document): Element | null {
  const target = sanitizeLabelText(label).toLowerCase()
  if (!target) return null
  const candidates = findEditableDropdownElements(rootDoc)
  for (const el of candidates) {
    if (inferDropdownLabel(el).toLowerCase() === target) {
      return el
    }
  }
  // Fuzzy fallback if label has subtle prefix/suffix differences
  for (const el of candidates) {
    const inferred = inferDropdownLabel(el).toLowerCase()
    if (inferred && (inferred.includes(target) || target.includes(inferred))) {
      return el
    }
  }
  return null
}

export async function discoverInteractiveFormFields(
  rootDoc: Document = document,
  opts?: {
    scopeEl?: Element | null
    allowProbeOpen?: boolean
    maxFields?: number
    maxProbes?: number
    maxBudgetMs?: number
  },
): Promise<SentinelFormField[]> {
  const maxFields = Math.max(1, Math.min(20, opts?.maxFields ?? 12))
  const maxProbes = Math.max(1, Math.min(12, opts?.maxProbes ?? 6))
  const maxBudgetMs = Math.max(300, Math.min(6000, opts?.maxBudgetMs ?? 2400))
  const allowProbeOpen = opts?.allowProbeOpen !== false
  const startedAt = Date.now()
  const docs = opts?.scopeEl
    ? [opts.scopeEl.ownerDocument || rootDoc]
    : collectDocumentsWithFrames(rootDoc)

  const candidates = findEditableDropdownElements(rootDoc, opts?.scopeEl)
  const prepared = candidates
    .map((el) => {
      const label = inferDropdownLabel(el)
      if (!label) return null
      const staticOptions = extractStaticDropdownOptions(el)
      const required = isDropdownRequired(el)
      return { el, label, staticOptions, required }
    })
    .filter((item): item is NonNullable<typeof item> => Boolean(item))

  // Priority order:
  // 1) Zero-cost static options first (<select> / backing select / pre-mounted listbox)
  // 2) Required custom dropdowns next (e.g. Weaver E9 "影响范围 *")
  // 3) Optional custom dropdowns last
  prepared.sort((a, b) => {
    const scoreA = (a.staticOptions.length > 0 ? 4 : 0) + (a.required ? 2 : 0)
    const scoreB = (b.staticOptions.length > 0 ? 4 : 0) + (b.required ? 2 : 0)
    return scoreB - scoreA
  })

  const results: SentinelFormField[] = []
  const seenKeys = new Set<string>()
  let probeCount = 0
  let failedProbeCount = 0

  for (const item of prepared) {
    if (results.length >= maxFields) break
    const lowerKey = item.label.toLowerCase()
    if (seenKeys.has(lowerKey)) continue

    let options = item.staticOptions
    if (options.length === 0 && allowProbeOpen && !(item.el instanceof HTMLSelectElement)) {
      const elapsed = Date.now() - startedAt
      if (elapsed >= maxBudgetMs || probeCount >= maxProbes || failedProbeCount >= 2) {
        continue
      }
      const remainingMs = maxBudgetMs - elapsed
      const probeTimeoutMs = Math.min(240, Math.max(100, remainingMs))
      const elDoc = item.el.ownerDocument || rootDoc
      const searchDocs = [elDoc, ...docs.filter((d) => d !== elDoc)]
      probeCount++
      options = await probeCustomDropdownOptions(item.el, searchDocs, probeTimeoutMs)
      if (options.length === 0) {
        failedProbeCount++
      }
    }

    // Require at least 2 real choices and skip pagination/huge search menus
    if (options.length < 2 || options.length > 36) continue
    if (isPaginationOptionSet(options)) continue

    const currentValue = readDropdownCurrentValue(item.el)
    const selector = buildStableFormSelector(item.el)

    seenKeys.add(lowerKey)
    results.push({
      key: item.label,
      label: item.label,
      kind: 'select',
      selector,
      options,
      ...(currentValue ? { current_value: currentValue } : {}),
      ...(item.required ? { required: true } : {}),
    })
  }

  return results
}

// ============================================================================
// Universal Complex Dropdown / Custom Popover Option Selector
// (Native <select>, AntD/Element/Arco/Radix, AND custom SPA card popovers
//  like custom account/workspace switchers — single-toggle safe, DOM-diff scoped, hover/search/scroll aware)
// ============================================================================

export interface SelectCustomDropdownOptions {
  searchDocs?: Document[]
  timeoutMs?: number
  setInputValue?: (el: Element, value: string) => boolean
}

const CUSTOM_OPTION_CANDIDATE_SELECTOR = [
  'a',
  'button',
  'li',
  '[role="option"]',
  '[role="menuitem"]',
  '[role="menuitemradio"]',
  '[role="radio"]',
  '[role="tab"]',
  '[role="button"]',
  '[class*="item"]',
  '[class*="option"]',
  '[class*="card"]',
  '[class*="mall"]',
  '[class*="shop"]',
  '[class*="store"]',
  '[class*="row"]',
  'span',
  'div',
  'p',
  'label',
].join(', ')

const FLOATING_POPUP_SELECTOR = [
  '[role="menu"]',
  '[role="listbox"]',
  '[role="dialog"]',
  '[class*="popover"]',
  '[class*="dropdown"]',
  '[class*="popup"]',
  '[class*="menu"]',
  '[class*="overlay"]',
  '[class*="portal"]',
  '[class*="tooltip"]',
  '[class*="modal"]',
].join(', ')

const STATUS_BADGE_SUFFIX_RE =
  /(?:\s*(?:当前登录|当前使用|当前店铺|当前选中|当前|已登录|已选中|已选|默认|current|active|selected))+$/i

const TRIGGER_SEMANTIC_CLASS_RE = /(?:account|mall|shop|store|select|dropdown|picker|trigger|switch)/i

const ICON_ONLY_TAGS = new Set(['img', 'svg', 'path', 'use', 'i', 'circle', 'rect', 'g', 'polygon'])

function stripDropdownStatusBadges(raw: string): string {
  return cleanText(raw).replace(STATUS_BADGE_SUFFIX_RE, '').trim()
}

function resolveTriggerContainer(el: Element): Element {
  if (el instanceof HTMLSelectElement) return el
  if (el.matches(DROPDOWN_TRIGGER_SELECTOR) || el.querySelector(DROPDOWN_TRIGGER_SELECTOR)) {
    return el
  }
  const tag = el.tagName.toLowerCase()
  const ownText = cleanText(el.textContent)
  if (!ICON_ONLY_TAGS.has(tag) && ownText.length > 0) {
    return el
  }
  let cur: Element | null = el.parentElement
  let best: Element = el
  for (let depth = 0; cur && depth < 3; depth++, cur = cur.parentElement) {
    const pTag = cur.tagName.toLowerCase()
    if (pTag === 'body' || pTag === 'html' || pTag === 'header' || pTag === 'nav' || pTag === 'main') {
      break
    }
    const text = cleanText(cur.textContent)
    if (text.length > 80) break
    let isPointer = false
    try {
      const view = cur.ownerDocument?.defaultView || window
      isPointer = view.getComputedStyle(cur).cursor === 'pointer'
    } catch {
      // ignore
    }
    const role = (cur.getAttribute('role') || '').toLowerCase()
    const cls = String(cur.className || '')
    const interactive =
      pTag === 'button' ||
      pTag === 'a' ||
      role === 'button' ||
      role === 'combobox' ||
      cur.hasAttribute('aria-haspopup') ||
      cur.hasAttribute('tabindex') ||
      isPointer ||
      TRIGGER_SEMANTIC_CLASS_RE.test(cls)
    if (text.length > 0 && interactive) {
      best = cur
      break
    }
    if (text.length > 0 && best === el) {
      best = cur
    }
  }
  return best
}

function collectRootsWithShadow(docs: Document[]): Array<Document | ShadowRoot> {
  const roots: Array<Document | ShadowRoot> = []
  const seen = new Set<Document | ShadowRoot>()
  const walk = (root: Document | ShadowRoot) => {
    if (seen.has(root)) return
    seen.add(root)
    roots.push(root)
    try {
      for (const node of Array.from(root.querySelectorAll('*'))) {
        if (node.matches(EXTENSION_HOSTS_SELECTOR)) continue
        if (node.shadowRoot) walk(node.shadowRoot)
      }
    } catch {
      // ignore shadow traversal issues
    }
  }
  for (const doc of docs) {
    walk(doc)
  }
  return roots
}

function isFloatingLayerElement(el: Element): boolean {
  if (el.closest(EXTENSION_HOSTS_SELECTOR)) return false
  const tag = el.tagName.toLowerCase()
  if (tag === 'body' || tag === 'html') return false
  try {
    const view = el.ownerDocument?.defaultView || window
    const cs = view.getComputedStyle(el)
    if (cs.position === 'fixed' || cs.position === 'absolute') return true
    const z = Number.parseInt(cs.zIndex || '', 10)
    if (Number.isFinite(z) && z >= 10) return true
  } catch {
    // ignore
  }
  try {
    if (el.matches(FLOATING_POPUP_SELECTOR)) return true
  } catch {
    // ignore
  }
  return false
}

function collectVisibleFloatingContainers(roots: Array<Document | ShadowRoot>): Set<Element> {
  const out = new Set<Element>()
  for (const root of roots) {
    let nodes: NodeListOf<Element>
    try {
      nodes = root.querySelectorAll(FLOATING_POPUP_SELECTOR)
    } catch {
      continue
    }
    for (const node of Array.from(nodes)) {
      if (node.closest(EXTENSION_HOSTS_SELECTOR)) continue
      if (isDropdownOptionVisible(node)) {
        out.add(node)
      }
    }
  }
  return out
}

function collectVisibleInputs(roots: Array<Document | ShadowRoot>): HTMLInputElement[] {
  const out: HTMLInputElement[] = []
  const seen = new Set<HTMLInputElement>()
  for (const root of roots) {
    let nodes: NodeListOf<Element>
    try {
      nodes = root.querySelectorAll('input')
    } catch {
      continue
    }
    for (const node of Array.from(nodes)) {
      if (!(node instanceof HTMLInputElement) || seen.has(node)) continue
      if (node.closest(EXTENSION_HOSTS_SELECTOR)) continue
      const t = (node.type || 'text').toLowerCase()
      if (t !== 'text' && t !== 'search' && t !== '') continue
      if (node.disabled || node.readOnly) continue
      if (!isDropdownOptionVisible(node)) continue
      seen.add(node)
      out.push(node)
    }
  }
  return out
}

function isOptionTextMatch(el: Element, targetLower: string): { tier: number; textLen: number } | null {
  const rawText = cleanText(el.textContent)
  const titleAttr = cleanText(
    el.getAttribute('title') || el.getAttribute('data-title') || el.getAttribute('aria-label'),
  )
  if (!rawText && !titleAttr) return null
  const maxLen = Math.max(targetLower.length * 6, 180)
  if (rawText.length > maxLen && !titleAttr) return null

  const textLower = rawText.toLowerCase()
  const titleLower = titleAttr.toLowerCase()
  if ((rawText && textLower === targetLower) || (titleAttr && titleLower === targetLower)) {
    return { tier: 1, textLen: rawText.length || titleAttr.length }
  }
  const strippedLower = stripDropdownStatusBadges(rawText).toLowerCase()
  if (strippedLower && strippedLower === targetLower) {
    return { tier: 2, textLen: rawText.length }
  }
  if ((rawText && textLower.includes(targetLower)) || (titleAttr && titleLower.includes(targetLower))) {
    return { tier: 3, textLen: rawText.length || titleAttr.length }
  }
  return null
}

function collectShadowRootsUnderElement(
  el: Element,
  roots: Array<Document | ShadowRoot>,
  seen: Set<Document | ShadowRoot>,
) {
  const walkRoot = (root: ShadowRoot) => {
    if (seen.has(root)) return
    seen.add(root)
    roots.push(root)
    try {
      for (const child of Array.from(root.querySelectorAll('*'))) {
        if (child.matches(EXTENSION_HOSTS_SELECTOR)) continue
        if (child.shadowRoot) walkRoot(child.shadowRoot)
      }
    } catch {
      // ignore shadow traversal issues
    }
  }
  if (el.matches(EXTENSION_HOSTS_SELECTOR)) return
  if (el.shadowRoot) walkRoot(el.shadowRoot)
  try {
    for (const child of Array.from(el.querySelectorAll('*'))) {
      if (child.matches(EXTENSION_HOSTS_SELECTOR)) continue
      if (child.shadowRoot) walkRoot(child.shadowRoot)
    }
  } catch {
    // ignore shadow traversal issues
  }
}

function collectVisibleTextMatches(roots: Array<Document | ShadowRoot>, targetLower: string): Set<Element> {
  const out = new Set<Element>()
  for (const root of roots) {
    let nodes: NodeListOf<Element>
    try {
      nodes = root.querySelectorAll(CUSTOM_OPTION_CANDIDATE_SELECTOR)
    } catch {
      continue
    }
    for (const node of Array.from(nodes)) {
      if (!isOptionTextMatch(node, targetLower)) continue
      if (node.closest(EXTENSION_HOSTS_SELECTOR)) continue
      if (!isDropdownOptionVisible(node)) continue
      out.add(node)
    }
  }
  return out
}

function hasClickableBehavior(el: Element, ownTextLen: number): boolean {
  let cur: Element | null = el
  for (let depth = 0; cur && depth < 4; depth++, cur = cur.parentElement) {
    const tag = cur.tagName.toLowerCase()
    if (tag === 'body' || tag === 'html') break
    if (depth > 0) {
      const len = cleanText(cur.textContent).length
      if (len > Math.max(ownTextLen + 40, ownTextLen * 3, 140)) break
    }
    if (tag === 'a' || tag === 'button' || tag === 'li') return true
    const role = (cur.getAttribute('role') || '').toLowerCase()
    if (
      role === 'option' ||
      role === 'menuitem' ||
      role === 'menuitemradio' ||
      role === 'radio' ||
      role === 'tab' ||
      role === 'button'
    ) {
      return true
    }
    if (cur.hasAttribute('onclick') || cur.hasAttribute('tabindex')) return true
    try {
      const view = cur.ownerDocument?.defaultView || window
      if (view.getComputedStyle(cur).cursor === 'pointer') return true
    } catch {
      // ignore
    }
  }
  return false
}

function isInsideAny(el: Element, containers: Set<Element>): boolean {
  for (const c of containers) {
    if (c === el || c.contains(el)) return true
  }
  return false
}

function isInsideFloatingAncestry(el: Element): boolean {
  let cur: Element | null = el
  for (let depth = 0; cur && depth < 10; depth++, cur = cur.parentElement) {
    if (isFloatingLayerElement(cur)) return true
  }
  return false
}

function getElementDepth(el: Element): number {
  let d = 0
  let cur: Element | null = el
  while (cur && d < 64) {
    d++
    cur = cur.parentElement
  }
  return d
}

function dispatchRealisticOptionClick(rawTarget: Element): void {
  let target: Element = rawTarget
  let cur: Element | null = rawTarget
  for (let depth = 0; cur && depth < 5; depth++, cur = cur.parentElement) {
    try {
      const view = cur.ownerDocument?.defaultView || window
      if (view.getComputedStyle(cur).pointerEvents !== 'none') {
        target = cur
        break
      }
    } catch {
      target = cur
      break
    }
  }
  try {
    target.scrollIntoView({ behavior: 'instant', block: 'nearest' })
  } catch {
    // ignore
  }
  const view = target.ownerDocument?.defaultView || window
  const PointerCtor = (view as unknown as { PointerEvent?: typeof PointerEvent }).PointerEvent
  const firePointer = (type: string) => {
    if (typeof PointerCtor === 'function') {
      try {
        target.dispatchEvent(new PointerCtor(type, { bubbles: true, cancelable: true, button: 0 }))
      } catch {
        // ignore
      }
    }
  }
  firePointer('pointerdown')
  try {
    target.dispatchEvent(new MouseEvent('mousedown', { bubbles: true, cancelable: true, button: 0 }))
  } catch {
    // ignore
  }
  firePointer('pointerup')
  try {
    target.dispatchEvent(new MouseEvent('mouseup', { bubbles: true, cancelable: true, button: 0 }))
  } catch {
    // ignore
  }
  try {
    ;(target as HTMLElement).click()
  } catch {
    target.dispatchEvent(new MouseEvent('click', { bubbles: true, cancelable: true, button: 0 }))
  }
}

function collectScrollableContainers(containers: Set<Element>): HTMLElement[] {
  const out: HTMLElement[] = []
  const seen = new Set<HTMLElement>()
  const consider = (el: Element) => {
    if (!(el instanceof HTMLElement) || seen.has(el)) return
    if (el.closest(EXTENSION_HOSTS_SELECTOR)) return
    if (el.scrollHeight > el.clientHeight + 8) {
      seen.add(el)
      out.push(el)
    }
  }
  for (const root of containers) {
    consider(root)
    try {
      for (const child of Array.from(root.querySelectorAll('div, ul, section, [class*="list"], [class*="scroll"]'))) {
        consider(child)
      }
    } catch {
      // ignore
    }
  }
  return out
}

/**
 * Selects an option from either a native <select>, a standard UI-library dropdown
 * (AntD / Element / Arco / Weaver / Radix / ARIA), or a complex custom SPA popover
 * without ARIA listbox roles (e.g. top-header account/workspace switcher cards).
 *
 * Key guarantees:
 * 1. Never double-clicks a toggle trigger once a popup has already opened.
 * 2. Snapshots visible matches & floating overlays BEFORE opening, so background
 *    page text (like scraped table rows) never shadows newly-mounted popover items.
 * 3. Supports click-triggered, mousedown-triggered, and hover-triggered popovers,
 *    plus searchable popovers (auto-typing into newly-visible search input) and
 *    scrollable/virtualized option lists.
 */
export async function selectCustomDropdownOption(
  triggerEl: Element,
  rawTargetVal: string,
  opts?: SelectCustomDropdownOptions,
): Promise<{ ok: boolean; detail?: string }> {
  const targetVal = cleanText(rawTargetVal)
  if (!targetVal) {
    return { ok: false, detail: '下拉选项值为空' }
  }
  const targetLower = targetVal.toLowerCase()

  const triggerWrap = resolveTriggerContainer(triggerEl)
  const currentVal = cleanText(
    readDropdownCurrentValue(triggerEl) ||
      (triggerWrap !== triggerEl ? readDropdownCurrentValue(triggerWrap) : '') ||
      cleanText(triggerEl.textContent) ||
      (triggerWrap !== triggerEl ? cleanText(triggerWrap.textContent) : ''),
  )
  if (
    currentVal &&
    (currentVal.toLowerCase() === targetLower ||
      stripDropdownStatusBadges(currentVal).toLowerCase() === targetLower)
  ) {
    return { ok: true, detail: `当前已是「${targetVal}」，无需切换` }
  }

  try {
    triggerEl.scrollIntoView({ behavior: 'instant', block: 'center' })
  } catch {
    // ignore
  }

  if (triggerEl instanceof HTMLSelectElement) {
    const options = Array.from(triggerEl.options)
    const matchedOpt =
      options.find((o) => cleanText(o.textContent).toLowerCase() === targetLower || o.value === targetVal) ||
      options.find((o) => cleanText(o.textContent).toLowerCase().includes(targetLower))
    if (!matchedOpt) {
      return { ok: false, detail: `原生下拉框中未找到选项「${targetVal}」` }
    }
    triggerEl.value = matchedOpt.value
    triggerEl.dispatchEvent(new Event('input', { bubbles: true }))
    triggerEl.dispatchEvent(new Event('change', { bubbles: true }))
    return { ok: true, detail: `已选择「${cleanText(matchedOpt.textContent) || matchedOpt.value}」` }
  }

  const baseDocs = opts?.searchDocs?.length ? opts.searchDocs : [triggerEl.ownerDocument || document]
  const searchDocs = expandSearchDocsWithTop(baseDocs)
  const timeoutMs = Math.max(250, opts?.timeoutMs ?? 1400)

  const initialRoots = collectRootsWithShadow(searchDocs)
  const knownRoots: Array<Document | ShadowRoot> = [...initialRoots]
  const knownRootSet = new Set<Document | ShadowRoot>(initialRoots)
  const pendingShadowScan = new Set<Element>()

  const getCachedRootsWithShadow = (): Array<Document | ShadowRoot> => {
    if (pendingShadowScan.size > 0) {
      for (const el of Array.from(pendingShadowScan)) {
        pendingShadowScan.delete(el)
        if (el.isConnected) {
          collectShadowRootsUnderElement(el, knownRoots, knownRootSet)
        }
      }
    }
    return knownRoots
  }

  const beforeAriaOpts = new Set<HTMLElement>(collectVisiblePopupOptions(searchDocs))
  const beforeOverlays = collectVisibleFloatingContainers(initialRoots)
  const beforeTextMatches = collectVisibleTextMatches(initialRoots, targetLower)
  const beforeInputs = new Set<HTMLInputElement>(collectVisibleInputs(initialRoots))

  const primaryTrigger =
    (triggerEl.querySelector(DROPDOWN_TRIGGER_SELECTOR) as HTMLElement | null) || (triggerEl as HTMLElement)
  const addedPopupRoots = new Set<Element>()
  const shownAttrRoots = new Set<Element>()

  const getFreshOverlays = (roots: Array<Document | ShadowRoot>): Set<Element> => {
    const fresh = new Set<Element>()
    for (const ov of collectVisibleFloatingContainers(roots)) {
      if (!beforeOverlays.has(ov) && ov !== triggerEl && ov !== triggerWrap && !ov.contains(triggerWrap)) {
        fresh.add(ov)
      }
    }
    for (const added of addedPopupRoots) {
      if (
        added.isConnected &&
        added !== triggerEl &&
        added !== triggerWrap &&
        !added.contains(triggerWrap) &&
        !added.closest(EXTENSION_HOSTS_SELECTOR) &&
        isDropdownOptionVisible(added) &&
        (isFloatingLayerElement(added) ||
          (!triggerWrap.contains(added) && cleanText(added.textContent).length > 0))
      ) {
        fresh.add(added)
      }
    }
    for (const changed of shownAttrRoots) {
      if (
        changed.isConnected &&
        changed !== triggerEl &&
        changed !== triggerWrap &&
        !changed.contains(triggerWrap) &&
        !beforeOverlays.has(changed) &&
        !changed.closest(EXTENSION_HOSTS_SELECTOR) &&
        isFloatingLayerElement(changed) &&
        isDropdownOptionVisible(changed)
      ) {
        fresh.add(changed)
      }
    }
    return fresh
  }

  const hasFreshPopupAppeared = (): boolean => {
    const ariaNow = collectVisiblePopupOptions(searchDocs)
    if (ariaNow.some((o) => !beforeAriaOpts.has(o))) return true
    const roots = getCachedRootsWithShadow()
    if (getFreshOverlays(roots).size > 0) return true
    return false
  }

  const findBestOptionMatch = (freshOnly: boolean, scopeRestrict?: Set<Element>): Element | null => {
    // 1. Standard ARIA / UI-lib options first (AntD / Element / Arco / Weaver / Radix)
    const ariaControlled = collectAriaControlledOptionElements(triggerEl, primaryTrigger, searchDocs)
    const ariaVisible = collectVisiblePopupOptions(searchDocs)
    const freshAria = [
      ...ariaControlled.filter((o) => !beforeAriaOpts.has(o)),
      ...ariaVisible.filter((o) => !beforeAriaOpts.has(o)),
    ]
    const ariaPool = freshAria.length > 0 ? freshAria : ariaControlled
    if (ariaPool.length > 0) {
      const seenAria = new Set<Element>()
      const dedupAria: HTMLElement[] = []
      for (const o of ariaPool) {
        if (!seenAria.has(o)) {
          seenAria.add(o)
          dedupAria.push(o)
        }
      }
      const reversed = [...dedupAria].reverse()
      const exactAria = reversed.find((o) => cleanText(o.textContent).toLowerCase() === targetLower)
      if (exactAria) return exactAria
      const badgeExactAria = reversed.find(
        (o) => stripDropdownStatusBadges(o.textContent || '').toLowerCase() === targetLower,
      )
      if (badgeExactAria) return badgeExactAria
      const containsAria = reversed.find((o) => cleanText(o.textContent).toLowerCase().includes(targetLower))
      if (containsAria) return containsAria
    }

    // 2. Complex custom SPA popovers (no ARIA listbox roles; e.g. top-header card switchers)
    const roots = getCachedRootsWithShadow()
    const freshOverlays = getFreshOverlays(roots)

    type Candidate = {
      el: Element
      tier: number
      inFresh: boolean
      inFloating: boolean
      interactive: boolean
      textLen: number
      depth: number
      order: number
    }

    const collectCandidatesFromScopes = (
      scopes: Iterable<Document | ShadowRoot | Element>,
      forceInFresh: boolean,
      restrict?: Set<Element>,
    ): Candidate[] => {
      const candidates: Candidate[] = []
      const seen = new Set<Element>()
      let order = 0

      const inspectNode = (node: Element) => {
        if (seen.has(node)) return
        seen.add(node)
        if (node === triggerEl || node === triggerWrap) return
        if (freshOnly && beforeTextMatches.has(node)) return
        // Cheap text filter BEFORE expensive getComputedStyle visibility checks.
        const m = isOptionTextMatch(node, targetLower)
        if (!m) return
        if (node.closest(EXTENSION_HOSTS_SELECTOR)) return
        if (restrict && !isInsideAny(node, restrict)) return
        if (!isDropdownOptionVisible(node)) return

        const inFresh = forceInFresh || (freshOverlays.size > 0 && isInsideAny(node, freshOverlays))
        const inFloating = inFresh || isInsideFloatingAncestry(node)
        candidates.push({
          el: node,
          tier: m.tier,
          inFresh,
          inFloating,
          interactive: hasClickableBehavior(node, m.textLen),
          textLen: m.textLen,
          depth: getElementDepth(node),
          order: order++,
        })
      }

      for (const scope of scopes) {
        if (scope instanceof Element) {
          try {
            if (scope.matches(CUSTOM_OPTION_CANDIDATE_SELECTOR)) {
              inspectNode(scope)
            }
          } catch {
            // ignore
          }
        }
        let nodes: NodeListOf<Element>
        try {
          nodes = scope.querySelectorAll(CUSTOM_OPTION_CANDIDATE_SELECTOR)
        } catch {
          continue
        }
        for (const node of Array.from(nodes)) {
          inspectNode(node)
        }
      }
      return candidates
    }

    const pickBest = (candidates: Candidate[]): Element | null => {
      if (candidates.length === 0) return null
      candidates.sort((a, b) => {
        if (a.inFresh !== b.inFresh) return a.inFresh ? -1 : 1
        if (a.inFloating !== b.inFloating) return a.inFloating ? -1 : 1
        if (a.tier !== b.tier) return a.tier - b.tier
        if (a.interactive !== b.interactive) return a.interactive ? -1 : 1
        if (a.textLen !== b.textLen) return a.textLen - b.textLen
        if (a.depth !== b.depth) return b.depth - a.depth
        return b.order - a.order
      })
      return candidates[0].el
    }

    // Fast path: when explicit scopeRestrict is provided, scan ONLY those containers.
    if (scopeRestrict && scopeRestrict.size > 0) {
      return pickBest(collectCandidatesFromScopes(scopeRestrict, false))
    }

    // Fast path: candidates inside freshOverlays strictly outrank non-fresh candidates,
    // so scan the tiny newly-mounted popover containers first to avoid whole-document scans.
    if (freshOverlays.size > 0) {
      const freshHit = pickBest(collectCandidatesFromScopes(freshOverlays, true))
      if (freshHit) return freshHit
    }

    return pickBest(collectCandidatesFromScopes(roots, false))
  }

  // Attach MutationObserver across searchDocs so we detect newly-mounted popover subtrees in <20ms
  const observers: MutationObserver[] = []
  let onDomChange: (() => void) | null = null
  for (const doc of searchDocs) {
    const target = doc.body || doc.documentElement
    if (!target) continue
    try {
      const obs = new MutationObserver((records) => {
        for (const rec of records) {
          if (rec.type === 'childList') {
            for (const added of Array.from(rec.addedNodes)) {
              if (added instanceof Element && !added.closest(EXTENSION_HOSTS_SELECTOR)) {
                addedPopupRoots.add(added)
                pendingShadowScan.add(added)
              }
            }
          } else if (rec.type === 'attributes' && rec.target instanceof Element) {
            if (!rec.target.closest(EXTENSION_HOSTS_SELECTOR)) {
              shownAttrRoots.add(rec.target)
            }
          }
        }
        onDomChange?.()
      })
      obs.observe(target, {
        childList: true,
        subtree: true,
        attributes: true,
        attributeFilter: ['class', 'style', 'aria-expanded', 'aria-controls', 'hidden', 'data-state'],
      })
      observers.push(obs)
    } catch {
      // ignore restricted docs
    }
  }

  const cleanupObservers = () => {
    onDomChange = null
    for (const obs of observers) {
      try {
        obs.disconnect()
      } catch {
        // ignore
      }
    }
  }

  const isDocHidden = (): boolean => {
    try {
      return Boolean((triggerEl.ownerDocument || document).hidden)
    } catch {
      return false
    }
  }

  const waitForMatch = (maxMs: number, settleAfterPopupMs = 260): Promise<Element | null> =>
    new Promise((resolve) => {
      let settled = false
      let hardTimer: ReturnType<typeof setTimeout> | null = null
      let popupSettleTimer: ReturnType<typeof setTimeout> | null = null
      let throttleTimer: ReturnType<typeof setTimeout> | null = null
      let tickScheduled = false
      let lastCheckAt = 0
      const THROTTLE_MS = 48

      const finish = (hit: Element | null) => {
        if (settled) return
        settled = true
        onDomChange = null
        if (hardTimer !== null) clearTimeout(hardTimer)
        if (popupSettleTimer !== null) clearTimeout(popupSettleTimer)
        if (throttleTimer !== null) clearTimeout(throttleTimer)
        resolve(hit)
      }

      const runCheck = () => {
        if (settled) return
        lastCheckAt = Date.now()
        const hit = findBestOptionMatch(true)
        if (hit) {
          finish(hit)
          return
        }
        if (settleAfterPopupMs > 0 && popupSettleTimer === null && hasFreshPopupAppeared()) {
          popupSettleTimer = setTimeout(() => {
            finish(findBestOptionMatch(true))
          }, settleAfterPopupMs)
        }
      }

      const scheduleCoalescedCheck = () => {
        if (settled || tickScheduled || throttleTimer !== null) return
        const elapsed = Date.now() - lastCheckAt
        // In hidden/background tabs, coalesce via MessageChannel (unthrottled) so Chrome's
        // 1,000ms setTimeout clamping never stalls dropdown detection; in foreground tabs,
        // coalesce bursts to at most once every ~48ms to avoid main-thread stalls on huge DOMs.
        if (elapsed >= THROTTLE_MS || isDocHidden()) {
          tickScheduled = true
          void yieldUnthrottledTick().then(() => {
            tickScheduled = false
            runCheck()
          })
          return
        }
        throttleTimer = setTimeout(() => {
          throttleTimer = null
          runCheck()
        }, Math.max(12, THROTTLE_MS - elapsed))
      }

      onDomChange = scheduleCoalescedCheck
      runCheck()
      if (!settled) {
        hardTimer = setTimeout(() => finish(findBestOptionMatch(true)), Math.max(60, maxMs))
      }
    })

  try {
    // Phase 1: Single-toggle open (mousedown -> check -> single click ONLY if not already opened)
    try {
      primaryTrigger.dispatchEvent(new MouseEvent('mousedown', { bubbles: true, cancelable: true, button: 0 }))
    } catch {
      // ignore
    }
    await yieldUnthrottledTick()

    let chosen: Element | null = findBestOptionMatch(true)
    if (!chosen) {
      const openedOnMouseDown =
        primaryTrigger.getAttribute('aria-expanded') === 'true' ||
        triggerEl.getAttribute('aria-expanded') === 'true' ||
        triggerEl.classList.contains('ant-select-open') ||
        hasFreshPopupAppeared()
      if (!openedOnMouseDown) {
        try {
          primaryTrigger.dispatchEvent(new MouseEvent('mouseup', { bubbles: true, cancelable: true, button: 0 }))
          primaryTrigger.click()
        } catch {
          // ignore
        }
      }
      chosen = await waitForMatch(timeoutMs, 280)
    }

    // Phase 2: ONLY if NOTHING opened at all (never toggle-close an already-open popover!),
    // try clicking resolved interactive wrapper once, or hover-opening menus.
    if (!chosen && !hasFreshPopupAppeared()) {
      if (triggerWrap !== primaryTrigger) {
        try {
          triggerWrap.dispatchEvent(new MouseEvent('mousedown', { bubbles: true, cancelable: true, button: 0 }))
          ;(triggerWrap as HTMLElement).click()
        } catch {
          // ignore
        }
        chosen = await waitForMatch(Math.min(600, timeoutMs), 220)
      }
    }
    if (!chosen && !hasFreshPopupAppeared()) {
      const hoverTargets = triggerWrap !== primaryTrigger ? [primaryTrigger, triggerWrap] : [primaryTrigger]
      for (const ht of hoverTargets) {
        try {
          ht.dispatchEvent(new MouseEvent('mouseenter', { bubbles: false, cancelable: true }))
          ht.dispatchEvent(new MouseEvent('mouseover', { bubbles: true, cancelable: true }))
        } catch {
          // ignore
        }
      }
      chosen = await waitForMatch(Math.min(600, timeoutMs), 220)
    }

    // Phase 3: Popup IS open, but option wasn't visible yet -> try built-in search input or scrollable list
    if (!chosen && hasFreshPopupAppeared()) {
      const roots = getCachedRootsWithShadow()
      const freshContainers = getFreshOverlays(roots)

      // 3a. Search input inside newly-opened popover (or searchable combobox inside triggerEl)
      if (opts?.setInputValue) {
        const freshInput =
          collectVisibleInputs(roots).find((inp) => !beforeInputs.has(inp)) ||
          (triggerEl.querySelector('input:not([type="hidden"])') as HTMLInputElement | null)
        if (freshInput && !freshInput.disabled && !freshInput.readOnly && isDropdownOptionVisible(freshInput)) {
          try {
            freshInput.focus()
            if (opts.setInputValue(freshInput, targetVal)) {
              chosen = await waitForMatch(750, 260)
            }
          } catch {
            // ignore
          }
        }
      }

      // 3b. Scrollable / virtualized list inside newly-opened popover
      if (!chosen && freshContainers.size > 0) {
        const scrollers = collectScrollableContainers(freshContainers)
        for (const sc of scrollers) {
          if (chosen) break
          const stepPx = Math.max(120, Math.floor(sc.clientHeight * 0.75))
          for (let step = 0; step < 6 && !chosen; step++) {
            const nextTop = Math.min(sc.scrollHeight, sc.scrollTop + stepPx)
            if (nextTop === sc.scrollTop) break
            sc.scrollTop = nextTop
            sc.dispatchEvent(new Event('scroll', { bubbles: false }))
            await yieldUnthrottledTick()
            chosen = findBestOptionMatch(true)
            if (!chosen) {
              if (isDocHidden()) {
                // Avoid Chrome's 1,000ms background-tab setTimeout clamp; yield extra unthrottled ticks instead.
                for (let t = 0; t < 2 && !chosen; t++) {
                  await yieldUnthrottledTick()
                  chosen = findBestOptionMatch(true)
                }
              } else {
                chosen = await waitForMatch(120, 0)
              }
            }
          }
        }
      }

      // 3c. Final check strictly inside fresh popup containers (handles edge cases where
      //     a cached/re-shown option node existed before opening but inside the fresh overlay)
      if (!chosen && freshContainers.size > 0) {
        chosen = findBestOptionMatch(false, freshContainers)
      }
    }

    if (!chosen) {
      return { ok: false, detail: `展开下拉框后未找到选项「${targetVal}」` }
    }

    dispatchRealisticOptionClick(chosen)
    return { ok: true, detail: `已选择「${targetVal}」` }
  } finally {
    cleanupObservers()
  }
}
