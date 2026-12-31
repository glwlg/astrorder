import type { DetailTableConfig, ScrapeActionStep } from '../shared/types'
import { resolveStepTemplate } from '../shared/scrape'

export const SENTINEL_INTERNAL_HOST_IDS = new Set([
  'astrorder-web-sentinel-picker-host',
  'astrorder-web-sentinel-toast-host',
  'astrorder-web-sentinel-preview-host',
  'astrorder-web-sentinel-inspect-host',
])

export const OVERLAY_DIALOG_SELECTORS = [
  '.ant-drawer-open .ant-drawer-content',
  '.ant-drawer-content-wrapper:not([style*="display: none"]) .ant-drawer-content',
  '.ant-modal-wrap:not([style*="display: none"]) .ant-modal-content',
  '.el-drawer__wrapper:not([style*="display: none"]) .el-drawer',
  '.el-overlay:not([style*="display: none"]) .el-drawer',
  '.el-overlay:not([style*="display: none"]) .el-dialog',
  '.el-dialog__wrapper:not([style*="display: none"]) .el-dialog',
  '.arco-drawer',
  '.semi-sidesheet-inner',
  '.semi-sidesheet',
  '.t-drawer__content-wrapper',
  '.n-drawer',
  '.ivu-drawer-content',
  '.mantine-Drawer-content',
  '[role="dialog"]',
  '[aria-modal="true"]',
  '.modal.show .modal-content',
]

const CUSTOM_OVERLAY_CLASS_RE = /(?:drawer|sidesheet|side-sheet|modal|dialog|popup-panel|slide-panel|detail-panel)/i
const BACKDROP_CLASS_RE = /(?:^|[\s_-])(?:mask|backdrop|dimmer|scrim)(?:$|[\s_-])/i
const HEADER_SUBNODE_RE = /(?:^|[\s_-])(?:close|header|footer|title|icon|btn|button|badge)(?:$|[\s_-])/i

export interface ExtractedSubTable {
  columns: string[]
  rows: Array<Record<string, string>>
  tableEl?: Element | null
  scrollContainer?: Element | null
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

export function isOverlayElementVisible(el: Element | null, minW = 120, minH = 80): boolean {
  if (!el || !el.isConnected || isInsideSentinelHost(el)) return false
  const doc = el.ownerDocument || document
  const view = doc.defaultView || window
  try {
    const cs = view.getComputedStyle(el)
    if (cs.display === 'none' || cs.visibility === 'hidden' || Number(cs.opacity) === 0) return false
  } catch {
    // ignore computedStyle failures
  }
  const r = el.getBoundingClientRect()
  if (r.width < minW || r.height < minH) return false
  return true
}

function unwrapPortalToContentPanel(el: Element): Element {
  // Many React portals wrap an empty backdrop div + the actual slide-over drawer div.
  // Pick the visible child that contains the substantive content (text/tables/headings).
  let cur = el
  for (let depth = 0; depth < 3; depth++) {
    const children = Array.from(cur.children).filter((ch) => isOverlayElementVisible(ch, 200, 140))
    const contentChildren = children.filter((ch) => {
      const cls = typeof (ch as HTMLElement).className === 'string' ? (ch as HTMLElement).className : ''
      if (BACKDROP_CLASS_RE.test(cls) && cleanText(ch.textContent).length < 10) return false
      return cleanText(ch.textContent).length >= 10 || ch.querySelector('table, [role="table"], [role="grid"]') !== null
    })
    if (contentChildren.length === 1) {
      cur = contentChildren[0]
      continue
    }
    break
  }
  return cur
}

function parseZIndex(el: Element): number {
  try {
    const view = el.ownerDocument?.defaultView || window
    const raw = view.getComputedStyle(el).zIndex
    const n = Number.parseInt(raw, 10)
    return Number.isFinite(n) ? n : 0
  } catch {
    return 0
  }
}

/**
 * Finds all currently visible modals, slide-over drawers, and custom React portals
 * (including obfuscated CSS-in-JS slide-over panels).
 */
export function findVisibleOverlayContainers(
  extraDoc?: Document | null,
  explicitSelector?: string,
): Element[] {
  const found: Element[] = []
  const seen = new Set<Element>()
  const docs: Document[] = [document]
  if (extraDoc && extraDoc !== document) docs.push(extraDoc)

  const add = (el: Element | null) => {
    if (!el || seen.has(el) || !isOverlayElementVisible(el)) return
    seen.add(el)
    found.push(el)
  }

  // Pass 0: Explicit user-configured drawer selector
  const customSel = (explicitSelector || '').trim()
  if (customSel) {
    for (const doc of docs) {
      try {
        for (const el of Array.from(doc.querySelectorAll(customSel))) {
          add(el)
        }
      } catch {
        // ignore invalid selector
      }
    }
    if (found.length > 0) return found
  }

  // Pass 1: Known UI-framework & ARIA dialog/drawer selectors
  for (const doc of docs) {
    for (const sel of OVERLAY_DIALOG_SELECTORS) {
      for (const el of Array.from(doc.querySelectorAll(sel))) {
        add(el)
      }
    }
  }

  // Pass 2: Generic React Portal & fixed slide-over drawers (handles obfuscated CSS-in-JS drawers)
  for (const doc of docs) {
    const body = doc.body
    if (!body) continue
    const view = doc.defaultView || window
    const candidates: Element[] = []
    for (const child of Array.from(body.children)) {
      if (isInsideSentinelHost(child)) continue
      candidates.push(child)
      // Also inspect depth-2 children inside a portal host container (<div id="portal-root">...</div>)
      if (child.children.length > 0 && child.children.length <= 12) {
        for (const grand of Array.from(child.children)) {
          candidates.push(grand)
        }
      }
    }
    for (const el of candidates) {
      if (isInsideSentinelHost(el)) continue
      let pos = ''
      let zIdx = 0
      try {
        const cs = view.getComputedStyle(el)
        if (cs.display === 'none' || cs.visibility === 'hidden' || Number(cs.opacity) === 0) continue
        pos = cs.position
        const parsedZ = Number.parseInt(cs.zIndex, 10)
        zIdx = Number.isFinite(parsedZ) ? parsedZ : 0
      } catch {
        continue
      }
      const cls = typeof (el as HTMLElement).className === 'string' ? (el as HTMLElement).className : ''
      const isFixedLargeOverlay = (pos === 'fixed' || (pos === 'absolute' && zIdx >= 50)) && isOverlayElementVisible(el, 320, 220)
      const isSemanticOverlay =
        CUSTOM_OVERLAY_CLASS_RE.test(cls) &&
        !BACKDROP_CLASS_RE.test(cls) &&
        !HEADER_SUBNODE_RE.test(cls) &&
        isOverlayElementVisible(el, 320, 220) &&
        (pos === 'fixed' || pos === 'absolute' || zIdx >= 10)

      if (!isFixedLargeOverlay && !isSemanticOverlay) continue
      const panel = unwrapPortalToContentPanel(el)
      if (seen.has(panel)) continue
      const panelText = cleanText(panel.textContent)
      const hasTable = panel.querySelector('table, [role="table"], [role="grid"]') !== null
      if (!hasTable && panelText.length < 16) continue
      // Skip if this element is an ancestor of an already-added tighter dialog/drawer
      if (found.some((existing) => panel.contains(existing) && panel !== existing)) continue
      // Replace any broader ancestor already in `found` with this tighter panel
      for (let i = found.length - 1; i >= 0; i--) {
        if (found[i].contains(panel) && found[i] !== panel) {
          seen.delete(found[i])
          found.splice(i, 1)
        }
      }
      add(panel)
    }
  }

  // Sort by z-index ascending so the topmost drawer is last
  found.sort((a, b) => parseZIndex(a) - parseZIndex(b))
  return found
}

/**
 * Finds the best element inside a list row to click when opening a detail drawer/page.
 * Supports explicit text matching (e.g. "查看详情"), `text:` selector prefix, or CSS selector.
 */
export function findRowDetailClickTarget(
  rowEl: Element,
  clickTargetSelector?: string,
  clickTargetText?: string,
): Element {
  let targetText = cleanText(clickTargetText)
  let targetSel = (clickTargetSelector || '').trim()
  if (!targetText && /^text:/i.test(targetSel)) {
    targetText = cleanText(targetSel.slice(5))
    targetSel = ''
  }

  if (targetText) {
    const lowerTarget = targetText.toLowerCase()
    const nodes = Array.from(rowEl.querySelectorAll('a, button, [role="button"], [role="link"], span, div, li'))
    let exactHit: Element | null = null
    let containsHit: Element | null = null
    let containsLen = Number.POSITIVE_INFINITY
    for (const node of nodes) {
      const txt = cleanText(node.textContent)
      if (!txt || txt.length > 60) continue
      const lower = txt.toLowerCase()
      if (lower === lowerTarget) {
        // Prefer deepest clickable leaf
        if (!exactHit || exactHit.contains(node)) {
          exactHit = node
        }
      } else if (lower.includes(lowerTarget) && txt.length < containsLen) {
        containsHit = node
        containsLen = txt.length
      }
    }
    const matched = exactHit || containsHit
    if (matched) {
      const clickable = matched.closest('a, button, [role="button"], [role="link"]')
      if (clickable && rowEl.contains(clickable)) return clickable
      return matched
    }
  }

  if (targetSel) {
    try {
      const bySel = rowEl.querySelector(targetSel)
      if (bySel) return bySel
    } catch {
      // ignore invalid selector
    }
  }

  return (
    rowEl.querySelector('a, button, [role="button"], [class*="title"], [class*="name"], td:first-child') ||
    rowEl
  )
}

/**
 * Locates the close button inside an opened drawer/modal (supporting AntD, ElementUI,
 * Arco, Semi, custom close icons, and top-right `×` / SVG icon heuristics).
 */
export function findCloseButtonInOverlay(
  dialog: Element | null,
  closeSelector?: string,
  queryDoc: (sel: string) => Element[] = (s) => Array.from(document.querySelectorAll(s)),
): Element | null {
  if (closeSelector?.trim()) {
    const sel = closeSelector.trim()
    try {
      const inside = dialog ? dialog.querySelector(sel) : null
      if (inside) return inside
    } catch {
      // ignore
    }
    try {
      const globalHit = queryDoc(sel)[0]
      if (globalHit) return globalHit
    } catch {
      // ignore
    }
  }

  const closeProbes = [
    '.ant-drawer-close',
    '.ant-modal-close',
    '.el-drawer__close-btn',
    '.el-dialog__headerbtn',
    '.arco-drawer-close-btn',
    '.semi-sidesheet-close',
    '.t-drawer__close-btn',
    'button[aria-label="Close"]',
    'button[aria-label="关闭"]',
    '[role="button"][aria-label*="close" i]',
    '[role="button"][aria-label*="关闭"]',
    '[title="关闭"]',
    '[title="Close"]',
    '[data-testid*="close" i]',
    '[class*="drawer" i][class*="close" i]',
    '[class*="modal" i][class*="close" i]',
    '[class*="close-btn" i]',
    '[class*="closeBtn" i]',
    '[class*="close-icon" i]',
    '.close-btn',
    '.modal-close',
  ]
  const doc = dialog?.ownerDocument || document
  for (const sel of closeProbes) {
    try {
      const btn = (dialog ? dialog.querySelector(sel) : null) || doc.querySelector(sel)
      if (btn && !isInsideSentinelHost(btn)) return btn
    } catch {
      // ignore
    }
  }

  // Top-right corner `×` / close SVG heuristic inside the drawer header
  if (dialog) {
    const dRect = dialog.getBoundingClientRect()
    if (dRect.width >= 200 && dRect.height >= 120) {
      const candidates = Array.from(dialog.querySelectorAll('button, [role="button"], a, span, i, div, svg'))
      let best: { el: Element; score: number } | null = null
      for (const el of candidates) {
        if (isInsideSentinelHost(el)) continue
        const r = el.getBoundingClientRect()
        if (r.width < 8 || r.height < 8 || r.width > 64 || r.height > 64) continue
        // Must sit in the top-right header region of the drawer
        const inTop = r.top >= dRect.top - 8 && r.top <= dRect.top + 88
        const inRight = r.right <= dRect.right + 8 && r.right >= dRect.right - 96
        if (!inTop || !inRight) continue

        const txt = cleanText(el.textContent)
        const aria = cleanText(el.getAttribute('aria-label') || el.getAttribute('title'))
        const cls = typeof (el as HTMLElement).className === 'string' ? (el as HTMLElement).className : ''
        const hasSvg = el.tagName.toLowerCase() === 'svg' || el.querySelector('svg') !== null
        const isCloseText = /^[×✕✖✗xX关闭]$/.test(txt)
        const isCloseHint = /close|关闭|dismiss/i.test(`${aria} ${cls}`)
        if (!isCloseText && !isCloseHint && !hasSvg) continue

        let score = 0
        if (isCloseText) score += 100
        if (isCloseHint) score += 90
        if (el.tagName.toLowerCase() === 'button' || el.getAttribute('role') === 'button') score += 30
        if (hasSvg) score += 20
        // Prefer rightmost & topmost
        score += Math.max(0, 40 - Math.round(dRect.right - r.right))
        score += Math.max(0, 30 - Math.round(r.top - dRect.top))
        if (!best || score > best.score) {
          best = { el, score }
        }
      }
      if (best) {
        const clickable = best.el.closest('button, [role="button"], a')
        return clickable && dialog.contains(clickable) ? clickable : best.el
      }
    }
  }

  return null
}

export async function waitUntilOverlayClosed(dialog: Element | null, maxWaitMs = 1400): Promise<boolean> {
  if (!dialog) return true
  const deadline = Date.now() + Math.max(200, maxWaitMs)
  while (Date.now() < deadline) {
    if (!dialog.isConnected || !isOverlayElementVisible(dialog, 80, 60)) {
      return true
    }
    await new Promise((r) => setTimeout(r, 90))
  }
  return !dialog.isConnected || !isOverlayElementVisible(dialog, 80, 60)
}

// ============================================================================
// Structured Sub-Table Extraction (Standard, Split-Header AntD/Element, ARIA Grid)
// ============================================================================

const NOISE_HEADER_RE = /^(?:↑|↓|▲|▼|▴|▾|↕|⇅|\?|\s)+$/

function extractCellCleanText(cell: Element): string {
  // Clone-free clean text extraction skipping hidden/tooltip/sort-sr-only nodes when possible
  const clone = cell.cloneNode(true) as Element
  for (const noise of Array.from(
    clone.querySelectorAll('script, style, noscript, svg, [aria-hidden="true"], .ant-table-column-sorter, .caret-wrapper'),
  )) {
    noise.remove()
  }
  const text = cleanText(clone.textContent)
  if (text && !NOISE_HEADER_RE.test(text)) return text
  return cleanText(cell.textContent)
}

function isCheckboxOnlyCell(cell: Element): boolean {
  const hasCheckbox = cell.querySelector('input[type="checkbox"], [role="checkbox"], .ant-checkbox') !== null
  if (!hasCheckbox) return false
  return extractCellCleanText(cell).length === 0
}

function isEmptyOrMeasureRow(tr: Element): boolean {
  if (tr.getAttribute('aria-hidden') === 'true') return true
  const cls = typeof (tr as HTMLElement).className === 'string' ? (tr as HTMLElement).className : ''
  if (/measure-row|placeholder|empty-row|table-empty|expanded-row/i.test(cls)) return true
  const cells = Array.from(tr.children).filter((c) => c.tagName === 'TD' || c.tagName === 'TH')
  if (cells.length === 0) return true
  if (cells.length === 1) {
    const colspan = Number.parseInt(cells[0].getAttribute('colspan') || '1', 10)
    const txt = extractCellCleanText(cells[0])
    if (colspan >= 3 && (!txt || /^(?:暂无数据|无数据|没有数据|no data|empty)$/i.test(txt))) {
      return true
    }
  }
  return !cells.some((c) => extractCellCleanText(c).length > 0)
}

function extractHeadersFromHeaderRows(headerRows: Element[]): { headers: string[]; skipIndices: Set<number> } {
  const skipIndices = new Set<number>()
  if (headerRows.length === 0) return { headers: [], skipIndices }

  // Build 2D header grid handling colspan/rowspan for multi-tier grouped headers
  const grid: Array<Array<{ text: string; checkboxOnly: boolean } | null>> = []
  for (let r = 0; r < headerRows.length; r++) {
    if (!grid[r]) grid[r] = []
    const cells = Array.from(headerRows[r].children).filter((c) => c.tagName === 'TH' || c.tagName === 'TD')
    let colIdx = 0
    for (const cell of cells) {
      while (grid[r][colIdx]) colIdx++
      const colspan = Math.max(1, Number.parseInt(cell.getAttribute('colspan') || '1', 10) || 1)
      const rowspan = Math.max(1, Number.parseInt(cell.getAttribute('rowspan') || '1', 10) || 1)
      const checkboxOnly = isCheckboxOnlyCell(cell)
      const text = checkboxOnly ? '' : extractCellCleanText(cell)
      for (let dr = 0; dr < rowspan; dr++) {
        if (!grid[r + dr]) grid[r + dr] = []
        for (let dc = 0; dc < colspan; dc++) {
          grid[r + dr][colIdx + dc] = { text, checkboxOnly }
        }
      }
      colIdx += colspan
    }
  }

  const colCount = grid.reduce((max, row) => Math.max(max, row.length), 0)
  const rawHeaders: string[] = []
  for (let c = 0; c < colCount; c++) {
    let chosen = ''
    let allCheckbox = true
    for (let r = grid.length - 1; r >= 0; r--) {
      const slot = grid[r]?.[c]
      if (!slot) continue
      if (!slot.checkboxOnly) allCheckbox = false
      if (!chosen && slot.text) {
        chosen = slot.text
      }
    }
    if (allCheckbox && !chosen) {
      skipIndices.add(c)
      rawHeaders.push('')
    } else {
      rawHeaders.push(chosen || `列${c + 1}`)
    }
  }

  // Disambiguate duplicate header names
  const counts = new Map<string, number>()
  const headers = rawHeaders.map((h, idx) => {
    if (skipIndices.has(idx)) return ''
    const base = h || `列${idx + 1}`
    const prev = counts.get(base) || 0
    counts.set(base, prev + 1)
    return prev === 0 ? base : `${base}_${prev + 1}`
  })

  return { headers, skipIndices }
}

function findSplitHeaderTableForBody(bodyTable: HTMLTableElement, scopeRoot: Element): HTMLTableElement | null {
  let ancestor: Element | null = bodyTable.parentElement
  for (let depth = 0; depth < 5 && ancestor && scopeRoot.contains(ancestor); depth++) {
    const tables = Array.from(ancestor.querySelectorAll('table')).filter((t) => t !== bodyTable)
    for (const candidate of tables) {
      // Skip fixed-clone shadow tables when possible
      if (candidate.closest('.ant-table-fixed-left, .ant-table-fixed-right, .el-table__fixed, .el-table__fixed-right')) {
        continue
      }
      const headerRows = Array.from(candidate.querySelectorAll('thead tr')).filter(
        (tr) => tr.querySelectorAll('th, td').length >= 2,
      )
      if (headerRows.length > 0 && candidate.querySelectorAll('tbody tr').length === 0) {
        return candidate
      }
      // Some split headers omit <thead> and put <th> in a header-only table
      if (candidate.querySelectorAll('th').length >= 2 && candidate.querySelectorAll('td').length === 0) {
        return candidate
      }
    }
    ancestor = ancestor.parentElement
  }
  return null
}

function extractFromHtmlTable(
  bodyTable: HTMLTableElement,
  scopeRoot: Element,
  maxRows: number,
): ExtractedSubTable | null {
  // Find header rows on this table first, else look for a split header table
  let headerRows = Array.from(bodyTable.querySelectorAll(':scope > thead > tr'))
  if (headerRows.length === 0) {
    const splitHeader = findSplitHeaderTableForBody(bodyTable, scopeRoot)
    if (splitHeader) {
      headerRows = Array.from(splitHeader.querySelectorAll(':scope > thead > tr'))
      if (headerRows.length === 0) {
        headerRows = Array.from(splitHeader.querySelectorAll('tr')).filter(
          (tr) => tr.querySelectorAll('th').length >= 2,
        )
      }
    }
  }

  let bodyRows = Array.from(bodyTable.querySelectorAll(':scope > tbody > tr'))
  if (bodyRows.length === 0) {
    const allTr = Array.from(bodyTable.querySelectorAll(':scope > tr'))
    if (headerRows.length === 0 && allTr.length >= 2 && allTr[0].querySelectorAll('th').length >= 2) {
      headerRows = [allTr[0]]
      bodyRows = allTr.slice(1)
    } else {
      bodyRows = allTr
    }
  }

  const validBodyRows = bodyRows.filter((tr) => !isEmptyOrMeasureRow(tr))
  if (validBodyRows.length === 0) return null

  // If still no headers, check if first body row is actually header-like (all <th>)
  if (headerRows.length === 0 && validBodyRows[0].querySelectorAll('th').length >= 2) {
    headerRows = [validBodyRows.shift()!]
  }
  if (validBodyRows.length === 0) return null

  const { headers, skipIndices } = extractHeadersFromHeaderRows(headerRows)

  const rows: Array<Record<string, string>> = []
  const columnsOrder: string[] = []
  const seenCols = new Set<string>()
  const registerCol = (col: string) => {
    if (col && !seenCols.has(col)) {
      seenCols.add(col)
      columnsOrder.push(col)
    }
  }
  for (let i = 0; i < headers.length; i++) {
    if (!skipIndices.has(i) && headers[i]) registerCol(headers[i])
  }

  for (const tr of validBodyRows.slice(0, maxRows)) {
    const cells = Array.from(tr.children).filter((c) => c.tagName === 'TD' || c.tagName === 'TH')
    const rec: Record<string, string> = {}
    let colPos = 0
    for (const cell of cells) {
      const colspan = Math.max(1, Number.parseInt(cell.getAttribute('colspan') || '1', 10) || 1)
      if (!skipIndices.has(colPos) && !isCheckboxOnlyCell(cell)) {
        const colName = headers[colPos] || `列${colPos + 1}`
        registerCol(colName)
        rec[colName] = extractCellCleanText(cell)
      }
      colPos += colspan
    }
    if (Object.values(rec).some((v) => v.length > 0)) {
      rows.push(rec)
    }
  }

  if (rows.length === 0) return null

  // Locate closest vertically scrollable container for virtualized/long drawer tables
  let scrollContainer: Element | null = null
  let cur: Element | null = bodyTable.parentElement
  while (cur && scopeRoot.contains(cur)) {
    try {
      const cs = (cur.ownerDocument?.defaultView || window).getComputedStyle(cur)
      if (/(?:auto|scroll)/.test(cs.overflowY || cs.overflow)) {
        scrollContainer = cur
        break
      }
    } catch {
      // ignore
    }
    if (cur.scrollHeight > cur.clientHeight + 24) {
      scrollContainer = cur
      break
    }
    cur = cur.parentElement
  }

  return { columns: columnsOrder, rows, tableEl: bodyTable, scrollContainer }
}

function extractFromAriaGrid(gridEl: Element, maxRows: number): ExtractedSubTable | null {
  const headerCells = Array.from(gridEl.querySelectorAll('[role="columnheader"]'))
  const rawHeaders = headerCells.map((c, idx) => extractCellCleanText(c) || `列${idx + 1}`)
  const allRows = Array.from(gridEl.querySelectorAll('[role="row"]'))
  const dataRows = allRows.filter((row) => row.querySelectorAll('[role="cell"], [role="gridcell"]').length > 0)
  if (dataRows.length === 0) return null

  const columnsOrder: string[] = []
  const seenCols = new Set<string>()
  const registerCol = (col: string) => {
    if (col && !seenCols.has(col)) {
      seenCols.add(col)
      columnsOrder.push(col)
    }
  }
  for (const h of rawHeaders) registerCol(h)

  const rows: Array<Record<string, string>> = []
  for (const row of dataRows.slice(0, maxRows)) {
    const cells = Array.from(row.querySelectorAll('[role="cell"], [role="gridcell"]'))
    const rec: Record<string, string> = {}
    cells.forEach((cell, idx) => {
      const colName = rawHeaders[idx] || `列${idx + 1}`
      registerCol(colName)
      rec[colName] = extractCellCleanText(cell)
    })
    if (Object.values(rec).some((v) => v.length > 0)) {
      rows.push(rec)
    }
  }
  if (rows.length === 0) return null
  return { columns: columnsOrder, rows, tableEl: gridEl, scrollContainer: gridEl }
}

/**
 * Automatically locates and extracts the primary structured data table inside a drawer or detail page.
 * Handles standard HTML `<table>`, split-header AntD/ElementUI/custom tables, and ARIA `[role="grid"]`.
 */
export function extractStructuredTableFromScope(
  scopeEl?: Element | null,
  tableSelector?: string,
  maxRows = 200,
): ExtractedSubTable {
  const root = scopeEl || document.body
  if (!root) return { columns: [], rows: [] }
  const limit = Math.max(1, Math.min(2000, maxRows || 200))

  const explicitSel = (tableSelector || '').trim()
  let searchRoots: Element[] = [root]
  if (explicitSel) {
    try {
      const picked = Array.from(root.querySelectorAll(explicitSel))
      if (picked.length > 0) {
        searchRoots = picked
      } else {
        const globalPicked = Array.from((root.ownerDocument || document).querySelectorAll(explicitSel))
        if (globalPicked.length > 0) searchRoots = globalPicked
      }
    } catch {
      // ignore invalid selector
    }
  }

  const candidates: Array<{ result: ExtractedSubTable; score: number }> = []
  const seenTables = new Set<Element>()

  for (const sr of searchRoots) {
    // 1. HTML <table> candidates
    const htmlTables: HTMLTableElement[] = []
    if (sr.tagName.toLowerCase() === 'table') {
      htmlTables.push(sr as HTMLTableElement)
    } else {
      for (const t of Array.from(sr.querySelectorAll('table'))) {
        htmlTables.push(t as HTMLTableElement)
      }
    }
    const nonFixedTables = htmlTables.filter(
      (t) => !t.closest('.ant-table-fixed-left, .ant-table-fixed-right, .el-table__fixed, .el-table__fixed-right'),
    )
    const activeHtmlTables = nonFixedTables.length > 0 ? nonFixedTables : htmlTables

    for (const tbl of activeHtmlTables) {
      if (seenTables.has(tbl)) continue
      seenTables.add(tbl)
      const extracted = extractFromHtmlTable(tbl, root, limit)
      if (!extracted) continue
      const score = extracted.rows.length * Math.max(2, extracted.columns.length) + extracted.columns.length * 8
      candidates.push({ result: extracted, score })
    }

    // 2. ARIA table / grid candidates
    const grids: Element[] = []
    const role = (sr.getAttribute('role') || '').toLowerCase()
    if (role === 'table' || role === 'grid') {
      grids.push(sr)
    } else {
      for (const g of Array.from(sr.querySelectorAll('[role="table"], [role="grid"]'))) {
        grids.push(g)
      }
    }
    for (const grid of grids) {
      if (seenTables.has(grid)) continue
      seenTables.add(grid)
      const extracted = extractFromAriaGrid(grid, limit)
      if (!extracted) continue
      const score = extracted.rows.length * Math.max(2, extracted.columns.length) + extracted.columns.length * 6
      candidates.push({ result: extracted, score })
    }
  }

  if (candidates.length === 0) {
    return { columns: [], rows: [] }
  }
  candidates.sort((a, b) => b.score - a.score)
  return candidates[0].result
}

function tableRowKey(row: Record<string, string>, columns: string[]): string {
  return columns.map((c) => `${c}=${row[c] || ''}`).join('\x1f')
}

/**
 * Extracts a drawer/detail sub-table, optionally scrolling virtualized table containers
 * to collect rows beyond the initial viewport.
 */
export async function extractStructuredTableWithScroll(
  scopeEl?: Element | null,
  config?: Partial<DetailTableConfig>,
): Promise<ExtractedSubTable> {
  const maxRows = Math.max(1, Math.min(2000, config?.maxRows || 200))
  const first = extractStructuredTableFromScope(scopeEl, config?.tableSelector, maxRows)
  if (!config?.scrollToLoad || !first.scrollContainer || first.rows.length === 0) {
    return first
  }

  const sc = first.scrollContainer as HTMLElement
  const canScrollY = sc.scrollHeight > sc.clientHeight + 24
  if (!canScrollY) return first

  const columns = [...first.columns]
  const seenColSet = new Set(columns)
  const mergedRows: Array<Record<string, string>> = [...first.rows]
  const seenRowKeys = new Set(first.rows.map((r) => tableRowKey(r, columns)))

  const origTop = sc.scrollTop
  const stepPx = Math.max(160, Math.floor((sc.clientHeight || 360) * 0.78))
  let idleSteps = 0

  try {
    for (let step = 0; step < 18 && mergedRows.length < maxRows; step++) {
      const prevTop = sc.scrollTop
      const nextTop = Math.min(sc.scrollHeight, prevTop + stepPx)
      if (nextTop <= prevTop + 2) break
      sc.scrollTop = nextTop
      sc.dispatchEvent(new Event('scroll', { bubbles: true }))
      await new Promise((r) => setTimeout(r, 180))

      const snap = extractStructuredTableFromScope(scopeEl, config?.tableSelector, maxRows)
      for (const c of snap.columns) {
        if (!seenColSet.has(c)) {
          seenColSet.add(c)
          columns.push(c)
        }
      }
      let added = 0
      for (const row of snap.rows) {
        if (mergedRows.length >= maxRows) break
        const key = tableRowKey(row, columns)
        if (seenRowKeys.has(key)) continue
        seenRowKeys.add(key)
        mergedRows.push(row)
        added++
      }
      if (added === 0) {
        idleSteps++
        if (idleSteps >= 2) break
      } else {
        idleSteps = 0
      }
    }
  } finally {
    try {
      sc.scrollTop = origTop
    } catch {
      // ignore
    }
  }

  return {
    columns,
    rows: mergedRows,
    tableEl: first.tableEl,
    scrollContainer: first.scrollContainer,
  }
}

export function formatSubTableAsCompactText(table: ExtractedSubTable, maxRows = 30): string {
  if (table.rows.length === 0 || table.columns.length === 0) return ''
  const lines = [
    table.columns.join(' | '),
    ...table.rows.slice(0, maxRows).map((r) => table.columns.map((c) => r[c] || '').join(' | ')),
  ]
  if (table.rows.length > maxRows) {
    lines.push(`…（共 ${table.rows.length} 行）`)
  }
  return lines.join('\n')
}

// ============================================================================
// Pre-Scrape & Drawer Action Step Runner (fill / select / click / click_text / wait)
// ============================================================================

export interface ScrapeStepRunnerDeps {
  querySelector: (selector: string, scopeEl?: Element | null) => Element[]
  findByText: (text: string, scopeEl?: Element | null) => Element | null
  setInputValue: (el: Element, value: string) => boolean
  selectDropdownOption: (el: Element, value: string, labelHint?: string) => Promise<{ ok: boolean; detail?: string }>
  waitForNetworkQuiet?: (maxMs: number) => Promise<void>
  /** When true, the caller (service worker) handles post-step wait/network-quiet so page reloads never break the message channel. */
  skipPostWait?: boolean
}

export interface ScrapeStepsExecutionResult {
  ok: boolean
  executedCount: number
  logs: string[]
  error?: string
}

function resolveStepValue(step: ScrapeActionStep, params: Record<string, string>): string {
  const pKey = (step.paramKey || '').trim()
  if (pKey && Object.prototype.hasOwnProperty.call(params, pKey)) {
    return params[pKey] ?? ''
  }
  const raw = step.type === 'click_text' ? step.matchText || step.staticValue || '' : step.staticValue || step.matchText || ''
  return resolveStepTemplate(raw, params)
}

function findEditableInputInside(el: Element): Element {
  const tag = el.tagName.toLowerCase()
  if (tag === 'input' || tag === 'textarea' || (el as HTMLElement).isContentEditable) return el
  return el.querySelector('input:not([type="hidden"]):not([type="checkbox"]):not([type="radio"]), textarea, [contenteditable="true"]') || el
}

export async function runScrapeActionSteps(
  steps: ScrapeActionStep[],
  params: Record<string, string>,
  deps: ScrapeStepRunnerDeps,
  scopeEl?: Element | null,
): Promise<ScrapeStepsExecutionResult> {
  const logs: string[] = []
  let executedCount = 0

  for (let idx = 0; idx < (steps || []).length; idx++) {
    const step = steps[idx]
    if (!step) continue
    const stepTitle = (step.label || `步骤 ${idx + 1}`).trim()

    if (step.type === 'wait') {
      const waitMs = Math.max(100, Math.min(15_000, step.ms || 800))
      await new Promise((r) => setTimeout(r, waitMs))
      logs.push(`✓ ${stepTitle}：等待 ${waitMs}ms`)
      executedCount++
      continue
    }

    if (step.type === 'click_text') {
      const text = cleanText(resolveStepValue(step, params))
      if (!text) {
        if (step.optional) {
          logs.push(`↷ ${stepTitle}：目标文字为空，已跳过`)
          continue
        }
        return { ok: false, executedCount, logs, error: `${stepTitle} 缺少要点击的文字内容（请检查入参值）` }
      }
      const searchScope = step.selector?.trim()
        ? deps.querySelector(step.selector.trim(), scopeEl)[0] || scopeEl
        : scopeEl
      const target = deps.findByText(text, searchScope)
      if (!target) {
        if (step.optional) {
          logs.push(`↷ ${stepTitle}：未找到文字「${text}」，已跳过`)
          continue
        }
        return { ok: false, executedCount, logs, error: `${stepTitle}：未在页面找到可点击文字「${text}」` }
      }
      try {
        target.scrollIntoView({ behavior: 'instant', block: 'center' })
      } catch {
        // ignore
      }
      const clickable = target.closest('a, button, [role="button"], [role="tab"], [role="radio"], [role="option"], label') || target
      ;(clickable as HTMLElement).click()
      executedCount++
      logs.push(`✓ ${stepTitle}：已点击「${text}」`)
      if (!deps.skipPostWait) {
        const settleMs = Math.max(150, Math.min(30_000, step.ms ?? 600))
        await new Promise((r) => setTimeout(r, settleMs))
        if (deps.waitForNetworkQuiet) {
          await deps.waitForNetworkQuiet(Math.min(3500, settleMs + 1800))
        }
      }
      continue
    }

    if (step.type === 'click') {
      const sel = (step.selector || '').trim()
      if (!sel) {
        if (step.optional) continue
        return { ok: false, executedCount, logs, error: `${stepTitle} 缺少目标 CSS 选择器` }
      }
      const target = deps.querySelector(sel, scopeEl)[0]
      if (!target) {
        if (step.optional) {
          logs.push(`↷ ${stepTitle}：未找到元素 (${sel})，已跳过`)
          continue
        }
        return { ok: false, executedCount, logs, error: `${stepTitle}：未找到页面元素 (${sel})` }
      }
      try {
        target.scrollIntoView({ behavior: 'instant', block: 'center' })
      } catch {
        // ignore
      }
      ;(target as HTMLElement).click()
      executedCount++
      logs.push(`✓ ${stepTitle}：已点击元素`)
      if (!deps.skipPostWait) {
        const settleMs = Math.max(150, Math.min(30_000, step.ms ?? 600))
        await new Promise((r) => setTimeout(r, settleMs))
        if (deps.waitForNetworkQuiet) {
          await deps.waitForNetworkQuiet(Math.min(3500, settleMs + 1800))
        }
      }
      continue
    }

    if (step.type === 'fill') {
      const val = resolveStepValue(step, params)
      if (!val && step.optional) {
        logs.push(`↷ ${stepTitle}：入参为空，已跳过填写`)
        continue
      }
      const sel = (step.selector || '').trim()
      if (!sel) {
        if (step.optional) continue
        return { ok: false, executedCount, logs, error: `${stepTitle} 缺少输入框 CSS 选择器` }
      }
      const rawTarget = deps.querySelector(sel, scopeEl)[0]
      if (!rawTarget) {
        if (step.optional) {
          logs.push(`↷ ${stepTitle}：未找到输入框 (${sel})，已跳过`)
          continue
        }
        return { ok: false, executedCount, logs, error: `${stepTitle}：未找到输入框 (${sel})` }
      }
      const inputEl = findEditableInputInside(rawTarget)
      try {
        inputEl.scrollIntoView({ behavior: 'instant', block: 'center' })
      } catch {
        // ignore
      }
      const ok = deps.setInputValue(inputEl, val)
      if (!ok && !step.optional) {
        return { ok: false, executedCount, logs, error: `${stepTitle}：无法向元素写入内容 (${sel})` }
      }
      executedCount++
      logs.push(`✓ ${stepTitle}：已填入「${val.slice(0, 40)}」`)
      if (!deps.skipPostWait) {
        const settleMs = Math.max(80, Math.min(30_000, step.ms ?? 250))
        await new Promise((r) => setTimeout(r, settleMs))
      }
      continue
    }

    if (step.type === 'select') {
      const val = cleanText(resolveStepValue(step, params))
      if (!val) {
        if (step.optional) {
          logs.push(`↷ ${stepTitle}：下拉入参为空，已跳过`)
          continue
        }
        return { ok: false, executedCount, logs, error: `${stepTitle} 缺少要选择的选项文字（请检查入参值）` }
      }
      const sel = (step.selector || '').trim()
      const target = sel ? deps.querySelector(sel, scopeEl)[0] : null
      if (!target && !step.label?.trim() && !step.matchText?.trim()) {
        if (step.optional) {
          logs.push(`↷ ${stepTitle}：未找到下拉框 (${sel})，已跳过`)
          continue
        }
        return { ok: false, executedCount, logs, error: `${stepTitle}：未找到下拉框 (${sel || '未配置选择器'})` }
      }
      const selected = await deps.selectDropdownOption(
        target || (scopeEl || document.body),
        val,
        sel ? undefined : step.matchText || step.label,
      )
      if (!selected.ok) {
        if (step.optional) {
          logs.push(`↷ ${stepTitle}：${selected.detail || `未选到「${val}」`}，已跳过`)
          continue
        }
        return {
          ok: false,
          executedCount,
          logs,
          error: `${stepTitle}：${selected.detail || `选择下拉项「${val}」失败`}`,
        }
      }
      executedCount++
      logs.push(`✓ ${stepTitle}：${selected.detail || `已选择「${val}」`}`)
      if (!deps.skipPostWait) {
        const settleMs = Math.max(200, Math.min(30_000, step.ms ?? 700))
        await new Promise((r) => setTimeout(r, settleMs))
        if (deps.waitForNetworkQuiet) {
          await deps.waitForNetworkQuiet(Math.min(3500, settleMs + 1800))
        }
      }
      continue
    }
  }

  return { ok: true, executedCount, logs }
}
