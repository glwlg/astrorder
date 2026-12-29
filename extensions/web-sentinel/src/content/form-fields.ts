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
