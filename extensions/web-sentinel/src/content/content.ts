import { extractArrayCandidates, inspectJsonForMonitor } from '../shared/api_replay'
import {
  AUTH_EXPIRED_ERROR,
  checkActionAuthExpired,
  extractXhrItemRecords,
  formatCompositeListRows,
  normalizeMultilineDetailText,
  renderApiReplaySpec,
  resolveExecutableSteps,
  sanitizeFormFields,
  sanitizeFormValues,
  validatePreFlightSelectors,
} from '../shared/drilldown'
import {
  extractJsonPath,
  matchesUrlPattern,
  normalizeXhrValue,
} from '../shared/engine'
import {
  detectAntiBotChallenge,
  extractCleanPrice,
  normalizeWebUrl,
  pickBestImageUrl,
} from '../shared/scrape'
import { getAutoClickRules, getRules } from '../shared/storage'
import type {
  AutoClickRule,
  CapturedItemRecord,
  CaptureRect,
  CapturedSnapshot,
  CapturedXhrEntry,
  DetailTableConfig,
  PageSniffCandidate,
  PageSniffResult,
  PickedElementResult,
  PickPurpose,
  RecordedApiCall,
  RecordedXhrRequest,
  ScrapeActionStep,
  ScrapeExtractType,
  ScrapeField,
  ScrapeTask,
  SentinelActionTemplate,
  SentinelFormField,
  WatchRule,
} from '../shared/types'
import {
  extractStructuredTableFromScope,
  extractStructuredTableWithScroll,
  findCloseButtonInOverlay,
  findRowDetailClickTarget,
  findVisibleOverlayContainers,
  formatSubTableAsCompactText,
  runScrapeActionSteps,
  waitUntilOverlayClosed,
} from './drawer-table'
import {
  discoverInteractiveFormFields,
  findDropdownElementByLabel,
  openDropdownAndCollectOptions,
  readDropdownCurrentValue,
  selectCustomDropdownOption,
} from './form-fields'
import {
  collectActionDocs,
  createNetActivityTracker,
  findActionDialogs,
  isElementVisibleForAction,
  pickPreferredElement,
  verifyPostActionOutcome,
  type NetActivityMessage,
} from './action-verify'
import {
  createAutoClickWatcher,
  filterMatchingAutoClickRules,
} from './auto-click'
import { createSpaRouteWatcher } from './spa-route-watcher'

const PICKER_HOST_ID = 'astrorder-web-sentinel-picker-host'
const TOAST_HOST_ID = 'astrorder-web-sentinel-toast-host'

// ============================================================================
// Selector Generator & Extraction Helpers (Shadow DOM + same-origin iframe safe)
// ============================================================================

function isUnstableId(id: string): boolean {
  if (!id || id.length > 64) return true
  if (/^[:_]/.test(id)) return true
  if (/^(el|ant|rc|mui|radix|headlessui|vue|ng|react|ember)[-_]\d+/i.test(id)) return true
  if (/[0-9a-f]{8,}/i.test(id)) return true
  if (/\d{5,}/.test(id)) return true
  return false
}

function stableClasses(el: Element): string[] {
  return Array.from(el.classList || [])
    .filter((cls) => {
      if (!cls || cls.length > 48) return false
      if (/^(is-|has-|active|hover|focus|selected|open|show|ng-|v-)/i.test(cls)) return false
      if (/^[a-z]{1,3}-[0-9a-f]{5,}$/i.test(cls)) return false
      if (/^[0-9a-f]{6,}$/i.test(cls)) return false
      if (/[0-9a-f]{8,}/i.test(cls)) return false
      if (/^css-[a-z0-9]+$/i.test(cls)) return false
      if (/^sc-[a-zA-Z0-9]+$/.test(cls)) return false
      if (/^ant-table-row-level-\d+$/i.test(cls)) return false
      if (/^__/.test(cls)) return false
      return /^[a-zA-Z_-][a-zA-Z0-9_-]*$/.test(cls)
    })
    .slice(0, 2)
}

function escapeCss(value: string): string {
  if (typeof CSS !== 'undefined' && typeof CSS.escape === 'function') {
    return CSS.escape(value)
  }
  return value.replace(/[^a-zA-Z0-9_-]/g, '\\$&')
}

function buildSelector(el: Element, listMode: boolean): string {
  if (!listMode) {
    const testId = el.getAttribute('data-testid') || el.getAttribute('data-qa') || el.getAttribute('data-cy')
    if (testId) {
      const sel = `[data-testid="${testId.replace(/"/g, '\\"')}"]`
      if (document.querySelectorAll(sel).length === 1) return sel
    }
    if (el.id && !isUnstableId(el.id)) {
      const sel = `#${escapeCss(el.id)}`
      if (document.querySelectorAll(sel).length === 1) return sel
    }
  }

  const segments: string[] = []
  let current: Element | null = el
  let depth = 0

  while (current && current !== document.body && current !== document.documentElement && depth < 6) {
    const tag = current.tagName.toLowerCase()
    if (current.id && !isUnstableId(current.id) && !(listMode && current === el)) {
      segments.unshift(`#${escapeCss(current.id)}`)
      break
    }

    const classes = stableClasses(current)
    let seg = tag
    if (classes.length > 0) {
      seg += classes.map((c) => `.${escapeCss(c)}`).join('')
    }

    // In list mode, keep the leaf item selector general so all sibling rows match!
    const generalizeLeaf = listMode && current === el
    if (!generalizeLeaf && current.parentElement) {
      const sameTagSiblings = Array.from(current.parentElement.children).filter(
        (child) => child.tagName === current!.tagName,
      )
      if (sameTagSiblings.length > 1) {
        const idx = sameTagSiblings.indexOf(current) + 1
        seg += `:nth-of-type(${idx})`
      }
    }

    segments.unshift(seg)
    const candidate = segments.join(' > ')
    if (!listMode && document.querySelectorAll(candidate).length === 1) {
      return candidate
    }
    if (listMode && current !== el && document.querySelectorAll(candidate).length >= 2) {
      return candidate
    }
    current = current.parentElement
    depth++
  }

  return segments.join(' > ') || el.tagName.toLowerCase()
}

function queryDeep(selector: string, root: Document | ShadowRoot | Element = document): Element[] {
  const trimmed = (selector || '').trim()
  if (!trimmed) return []
  try {
    const direct = Array.from(root.querySelectorAll(trimmed))
    if (direct.length > 0) return direct
  } catch {
    return []
  }
  // Fallback: pierce open Shadow DOM roots
  const results: Element[] = []
  const walk = (node: Document | ShadowRoot | Element) => {
    const all = node.querySelectorAll('*')
    for (const el of all) {
      if (el.shadowRoot) {
        try {
          results.push(...Array.from(el.shadowRoot.querySelectorAll(trimmed)))
        } catch {
          // Ignore invalid selector in shadow root
        }
        walk(el.shadowRoot)
      }
    }
  }
  walk(root)
  return results
}

function cleanElementText(el: Element | null | undefined): string {
  if (!el) return ''
  const raw = (el as HTMLElement).innerText ?? el.textContent ?? ''
  return raw.replace(/\s+/g, ' ').trim()
}

function extractBlockPreservingText(el: Element | null | undefined): string {
  if (!el) return ''
  const htmlEl = el as HTMLElement
  const raw = typeof htmlEl.innerText === 'string' && htmlEl.innerText.trim()
    ? htmlEl.innerText
    : el.textContent || ''
  return normalizeMultilineDetailText(raw, 2000)
}

function extractElementLines(el: Element | null | undefined): string[] {
  if (!el) return []
  const raw = (el as HTMLElement).innerText ?? el.textContent ?? ''
  const lines = raw
    .split(/\r?\n/)
    .map((line) => line.replace(/\s+/g, ' ').trim())
    .filter(Boolean)
  if (lines.length > 1) return lines.slice(0, 120)
  const single = raw.replace(/\s+/g, ' ').trim()
  return single ? [single] : []
}

function findRepeatingRowTarget(el: Element): Element | null {
  const children = Array.from(el.children).filter((child) => {
    const rect = child.getBoundingClientRect()
    return rect.width > 0 && rect.height > 0 && cleanElementText(child).length > 0
  })
  if (children.length >= 2) {
    const byTag = new Map<string, Element[]>()
    for (const child of children) {
      const key = `${child.tagName}:${stableClasses(child).join('.')}`
      const list = byTag.get(key) || []
      list.push(child)
      byTag.set(key, list)
    }
    for (const group of byTag.values()) {
      if (group.length >= 2) return group[0]
    }
  }
  return null
}

/**
 * Given any hovered element inside a table cell or list item, automatically
 * snaps UP to the true repeating ROW element (e.g. `tr.ant-table-row`, `tbody > tr`,
 * `[role="row"]`, `li`, or the first vertically-stacked repeating row container),
 * deliberately skipping horizontal cells/columns so users never get stuck on a single cell.
 */
function snapToRepeatingRow(el: Element): Element {
  // 1. Native / UI-library table rows (Ant Design, ElementUI, Arco, standard HTML tables)
  const tr = el.closest('tr')
  if (tr && !tr.closest('thead') && !tr.classList.contains('ant-table-measure-row')) {
    const hasDataCell = Boolean(tr.querySelector('td'))
    if (hasDataCell) return tr
  }
  const ariaRow = el.closest('[role="row"]')
  if (ariaRow && !ariaRow.closest('[role="rowgroup"]:first-child thead') && !ariaRow.querySelector('[role="columnheader"]')) {
    return ariaRow
  }

  // 2. Walk up to find the nearest vertically-stacked repeating sibling row (skips horizontal flex/grid cells!)
  const vpH = window.innerHeight || 900
  let cur: Element | null = el
  let bestFallback: Element | null = null

  for (let depth = 0; cur && cur !== document.body && cur !== document.documentElement && depth < 8; depth++) {
    const parent: HTMLElement | null = cur.parentElement
    if (!parent || parent === document.documentElement) break

    const curRect = cur.getBoundingClientRect()
    if (curRect.width > 0 && curRect.height > 0 && curRect.height < vpH * 0.65) {
      const curCls = stableClasses(cur).join('.')
      const siblings = Array.from(parent.children).filter((sib) => {
        if (sib.tagName !== cur!.tagName) return false
        if (sib.classList.contains('ant-table-measure-row')) return false
        const r = sib.getBoundingClientRect()
        if (r.width <= 0 || r.height <= 0) return false
        if (curCls) {
          const sibCls = stableClasses(sib).join('.')
          if (sibCls && sibCls !== curCls) return false
        }
        return true
      })

      if (siblings.length >= 2) {
        // Check whether siblings are stacked VERTICALLY (rows) vs HORIZONTALLY (columns/cells on same line)
        const distinctTops = new Set(siblings.slice(0, 12).map((s) => Math.round(s.getBoundingClientRect().top / 8)))
        const sameLineSiblings = siblings.filter(
          (s) => Math.abs(s.getBoundingClientRect().top - curRect.top) < Math.max(12, curRect.height * 0.5),
        )
        const looksLikeProductCard =
          curRect.width >= 130 &&
          curRect.height >= 120 &&
          Boolean(cur.querySelector('img')) &&
          cleanElementText(cur).length >= 6
        const isHorizontalCell = sameLineSiblings.length >= 2 && distinctTops.size <= 1 && !looksLikeProductCard

        if (!isHorizontalCell && (distinctTops.size >= 2 || looksLikeProductCard)) {
          // Prefer a product card or full row spanning multiple children
          if (looksLikeProductCard || cur.tagName.toLowerCase() === 'li' || curRect.width >= 200 || cur.children.length >= 2) {
            return cur
          }
          if (!bestFallback) bestFallback = cur
        }
      }
    }
    cur = parent
  }

  return bestFallback || el
}

function findTableHeadersForRow(rowEl: Element): Element[] {
  const ownTable = rowEl.closest('table')
  if (ownTable) {
    const direct = Array.from(ownTable.querySelectorAll('thead tr:last-child th, thead th, tr:first-child th'))
    if (direct.length > 0) return direct
  }
  // Support Ant Design / ElementUI / Arco split-table sticky headers (.ant-table-header + .ant-table-body)
  const wrapper = rowEl.closest('.ant-table, .ant-table-container, .el-table, .arco-table, .n-data-table')
  if (wrapper) {
    const split = Array.from(
      wrapper.querySelectorAll('.ant-table-thead tr:last-child th, .el-table__header thead tr:last-child th, thead tr:last-child th'),
    )
    if (split.length > 0) return split
  }
  return []
}

/**
 * When a user picks a <tr> row inside a <table>, automatically discover all visible
 * columns and their <th> header names so Step 2 fields populate in one click!
 */
function detectTableRowFields(rowEl: Element): Array<{ name: string; selector: string; extractType: ScrapeExtractType }> {
  if (rowEl.tagName.toLowerCase() !== 'tr') return []
  const tds = Array.from(rowEl.querySelectorAll(':scope > td'))
  if (tds.length < 2) return []

  const ths = findTableHeadersForRow(rowEl)

  const fields: Array<{ name: string; selector: string; extractType: ScrapeExtractType }> = []
  const usedNames = new Set<string>()

  tds.forEach((td, idx) => {
    const rect = td.getBoundingClientRect()
    if (rect.width <= 0 || rect.height <= 0) return
    // Skip pure checkbox / selection columns
    if (td.querySelector('input[type="checkbox"], input[type="radio"]') && !cleanElementText(td)) return
    const sample = cleanElementText(td)
    const rawHeader = cleanElementText(ths[idx])
    if (!sample && !rawHeader) return

    let name = rawHeader && rawHeader.length <= 24 ? rawHeader : `列${idx + 1}`
    if (usedNames.has(name)) name = `${name}_${idx + 1}`
    usedNames.add(name)

    fields.push({
      name,
      selector: `td:nth-of-type(${idx + 1})`,
      extractType: 'text',
    })
  })

  return fields
}

/**
 * When a user picks a repeating e-commerce product card (Taobao, JD, 1688, Amazon, Shopify, etc.),
 * automatically discover standard product fields (title, price, sales, shop, link, main image).
 */
function detectProductCardFields(
  cardEl: Element,
): Array<{ name: string; selector: string; extractType: ScrapeExtractType }> {
  const cardText = cleanElementText(cardEl)
  const imgs = Array.from(cardEl.querySelectorAll('img')).filter((img) => {
    const r = img.getBoundingClientRect()
    return r.width >= 60 && r.height >= 60
  })
  const hasPriceSignal = /[¥￥$€]\s*\d/.test(cardText)
  if (imgs.length === 0 && !hasPriceSignal) return []

  const fields: Array<{ name: string; selector: string; extractType: ScrapeExtractType }> = []
  const descendants = Array.from(cardEl.querySelectorAll('*'))

  // 1. Product Title (longest meaningful text block without being the entire card or pure price)
  let bestTitleEl: Element | null = null
  let bestTitleScore = 0
  for (const el of descendants) {
    const tag = el.tagName.toLowerCase()
    if (['script', 'style', 'svg', 'path', 'img', 'button', 'input'].includes(tag)) continue
    const txt = cleanElementText(el)
    if (txt.length < 8 || txt.length > 160) continue
    if (txt === cardText && descendants.length > 5) continue
    if (/^[¥￥$€\d.,\s起+-]+$/.test(txt)) continue
    if (/^\d[\d.,万+]*\s*(人付款|人收货|条评价|已售|reviews|sold)/i.test(txt)) continue
    // Prefer leaf-ish title containers or <a>/<h2>/<h3>/[class*=title]
    const cls = String(el.className || '').toLowerCase()
    let score = Math.min(txt.length, 60)
    if (/title|name|desc|subject|heading/i.test(cls)) score += 45
    if (tag === 'h2' || tag === 'h3' || tag === 'h4') score += 30
    if (tag === 'a') score += 15
    if (el.children.length <= 2) score += 15
    if (score > bestTitleScore) {
      bestTitleScore = score
      bestTitleEl = el
    }
  }
  if (bestTitleEl) {
    fields.push({
      name: '商品标题',
      selector: buildRelativeSelector(cardEl, bestTitleEl),
      extractType: 'text',
    })
  }

  // 2. Price (prefers compact node containing ¥/$ + digits or class*=price)
  let bestPriceEl: Element | null = null
  let bestPriceScore = 0
  for (const el of descendants) {
    const tag = el.tagName.toLowerCase()
    if (['script', 'style', 'svg', 'img'].includes(tag)) continue
    const txt = cleanElementText(el)
    if (!txt || txt.length > 32) continue
    const cls = String(el.className || '').toLowerCase()
    const hasCurrency = /[¥￥$€]\s*\d/.test(txt)
    const hasPriceClass = /price|money|amount|yuan|rmb/i.test(cls) && /\d/.test(txt)
    if (!hasCurrency && !hasPriceClass) continue
    // Skip strikethrough original prices when a main price exists
    if (/del|old|origin|line-through|market/i.test(cls) || tag === 'del' || tag === 's') continue
    let score = 20
    if (hasCurrency) score += 35
    if (hasPriceClass) score += 30
    if (txt.length <= 16) score += 20
    if (el.children.length <= 3) score += 10
    if (score > bestPriceScore) {
      bestPriceScore = score
      bestPriceEl = el
    }
  }
  if (bestPriceEl) {
    fields.push({
      name: '价格',
      selector: buildRelativeSelector(cardEl, bestPriceEl),
      extractType: 'price',
    })
  }

  // 3. Sales / Reviews
  const salesEl = descendants.find((el) => {
    const txt = cleanElementText(el)
    if (!txt || txt.length > 36 || el.children.length > 2) return false
    return /(人付款|人收货|已售|月销|条评价|条评论|万\+评价|sold|reviews|ratings)/i.test(txt)
  })
  if (salesEl) {
    fields.push({
      name: '销量/评价',
      selector: buildRelativeSelector(cardEl, salesEl),
      extractType: 'text',
    })
  }

  // 4. Shop / Seller Name
  const shopEl = descendants.find((el) => {
    if (el === bestTitleEl || el === bestPriceEl || el === salesEl) return false
    const txt = cleanElementText(el)
    if (!txt || txt.length < 2 || txt.length > 36 || el.children.length > 2) return false
    const cls = String(el.className || '').toLowerCase()
    return (
      /shop|store|seller|merchant|brand|vendor/i.test(cls) ||
      /(旗舰店|专营店|专卖店|自营|官方店|商行|超市)$/.test(txt)
    )
  })
  if (shopEl) {
    fields.push({
      name: '店铺',
      selector: buildRelativeSelector(cardEl, shopEl),
      extractType: 'text',
    })
  }

  // 5. Product Link (href)
  const mainLink =
    (bestTitleEl?.tagName.toLowerCase() === 'a' ? bestTitleEl : bestTitleEl?.closest('a')) ||
    Array.from(cardEl.querySelectorAll('a[href]')).find((a) => {
      const href = a.getAttribute('href') || ''
      return href && !href.startsWith('#') && !/^javascript:/i.test(href)
    }) ||
    null
  if (mainLink) {
    fields.push({
      name: '商品链接',
      selector: buildRelativeSelector(cardEl, mainLink),
      extractType: 'href',
    })
  }

  // 6. Main Product Image (largest visible img inside card)
  if (imgs.length > 0) {
    imgs.sort((a, b) => {
      const ra = a.getBoundingClientRect()
      const rb = b.getBoundingClientRect()
      return rb.width * rb.height - ra.width * ra.height
    })
    fields.push({
      name: '主图',
      selector: buildRelativeSelector(cardEl, imgs[0]),
      extractType: 'src',
    })
  }

  return fields
}

function looksLikeNumericCounter(text: string): boolean {
  const trimmed = (text || '').trim()
  if (!trimmed || trimmed.length > 24) return false
  if (trimmed.includes('\n')) return false
  return /\d/.test(trimmed)
}

/**
 * Computes the union viewport bounding box of matched element(s) in top-level
 * CSS viewport coordinates (crossing same-origin iframe boundaries if needed)
 * with comfortable visual padding so screenshots capture ONLY the monitored region.
 */
function computeCaptureRect(nodes: Element[]): CaptureRect | undefined {
  if (!nodes || nodes.length === 0) return undefined

  // Walk up same-origin iframes to translate local viewport coordinates -> top viewport coordinates
  let offsetX = 0
  let offsetY = 0
  let topWin: Window = window
  try {
    let cur: Window = window
    while (cur !== cur.top) {
      const frameEl = cur.frameElement
      if (!frameEl) break
      const fr = frameEl.getBoundingClientRect()
      offsetX += fr.left
      offsetY += fr.top
      cur = cur.parent
    }
    topWin = cur
  } catch {
    // Cross-origin frame boundary: keep local coordinates
  }

  const vpW = topWin.innerWidth || window.innerWidth || 0
  const vpH = topWin.innerHeight || window.innerHeight || 0
  if (vpW <= 0 || vpH <= 0) return undefined

  let minX = Number.POSITIVE_INFINITY
  let minY = Number.POSITIVE_INFINITY
  let maxX = Number.NEGATIVE_INFINITY
  let maxY = Number.NEGATIVE_INFINITY

  for (const el of nodes.slice(0, 60)) {
    const r = el.getBoundingClientRect()
    if (r.width <= 0 || r.height <= 0) continue
    const left = r.left + offsetX
    const top = r.top + offsetY
    const right = r.right + offsetX
    const bottom = r.bottom + offsetY
    // Skip elements completely outside the visible viewport
    if (right <= 0 || bottom <= 0 || left >= vpW || top >= vpH) continue
    if (left < minX) minX = left
    if (top < minY) minY = top
    if (right > maxX) maxX = right
    if (bottom > maxY) maxY = bottom
  }

  if (!Number.isFinite(minX) || !Number.isFinite(minY)) return undefined

  // Add subtle padding around the captured widget/rows (slightly more if it's a tiny badge)
  const rawW = maxX - minX
  const rawH = maxY - minY
  const padX = rawW < 120 ? 28 : 14
  const padY = rawH < 48 ? 20 : 12

  const x = Math.max(0, Math.floor(minX - padX))
  const y = Math.max(0, Math.floor(minY - padY))
  const rightClamped = Math.min(vpW, Math.ceil(maxX + padX))
  const bottomClamped = Math.min(vpH, Math.ceil(maxY + padY))
  const width = rightClamped - x
  const height = bottomClamped - y

  if (width < 16 || height < 16) return undefined

  return {
    x,
    y,
    width,
    height,
    dpr: topWin.devicePixelRatio || window.devicePixelRatio || 1,
    viewportWidth: vpW,
    viewportHeight: vpH,
  }
}

function extractForRule(rule: WatchRule, source: 'dom' | 'scheduled'): CapturedSnapshot | null {
  if (rule.iframeUrlFilter && !matchesUrlPattern(window.location.href, rule.iframeUrlFilter)) {
    return null
  }
  const primarySel =
    rule.captureMode === 'list'
      ? (rule.itemSelector || rule.selector || '').trim()
      : (rule.selector || '').trim()
  if (!primarySel) return null

  const nodes = queryDeep(primarySel)
  if (nodes.length === 0) {
    return {
      ruleId: rule.id,
      source,
      pageUrl: window.location.href,
      pageTitle: document.title || window.location.href,
      text: '',
      items: [],
      fields: {},
      matchedCount: 0,
    }
  }

  const fields: Record<string, string> = {}
  if (rule.captureMode === 'list') {
    const items: string[] = []
    const itemRecords: CapturedItemRecord[] = []
    const autoHeaders =
      (!rule.fields || rule.fields.length === 0) && nodes.length > 0
        ? findTableHeadersForRow(nodes[0]).map((th, idx) => cleanElementText(th) || `列${idx + 1}`)
        : []

    const extractRowHref = (node: Element, rowFields: Record<string, string>): string => {
      for (const val of Object.values(rowFields)) {
        if (/^https?:\/\//i.test(val)) return val
      }
      const anchor =
        node.tagName.toLowerCase() === 'a' && node.getAttribute('href')
          ? node
          : Array.from(node.querySelectorAll('a[href]')).find((a) => {
              const raw = (a.getAttribute('href') || '').trim()
              return raw && !raw.startsWith('#') && !/^javascript:/i.test(raw)
            })
      const rawHref = anchor?.getAttribute('href') || ''
      if (!rawHref) return ''
      const resolved = normalizeWebUrl(rawHref, window.location.href)
      return /^https?:\/\//i.test(resolved) ? resolved : ''
    }

    nodes.slice(0, 100).forEach((node, rowIdx) => {
      const rowFields: Record<string, string> = {}
      let rowStr = ''
      let rowTitle = ''
      if (rule.fields && rule.fields.length > 0) {
        const parts: string[] = []
        for (const f of rule.fields) {
          const target = f.selector.trim() ? node.querySelector(f.selector.trim()) : node
          let val = f.attr
            ? (target?.getAttribute(f.attr) || '').trim()
            : cleanElementText(target)
          if (f.attr === 'href' && val) {
            val = normalizeWebUrl(val, window.location.href)
          }
          if (val) {
            rowFields[f.name] = val
            parts.push(`${f.name}: ${val}`)
            if (!fields[f.name]) fields[f.name] = val
            if (!rowTitle && f.attr !== 'href') rowTitle = val
          }
        }
        rowStr = parts.join(' | ') || cleanElementText(node)
      } else {
        rowStr = cleanElementText(node)
        const cells = Array.from(node.querySelectorAll(':scope > td'))
        if (cells.length >= 2) {
          cells.forEach((cell, cIdx) => {
            const cText = cleanElementText(cell)
            if (cText) {
              rowFields[autoHeaders[cIdx] || `列${cIdx + 1}`] = cText
            }
          })
        }
        const firstAnchor = node.querySelector('a[href]')
        const anchorText = cleanElementText(firstAnchor)
        if (anchorText && anchorText.length >= 3) {
          rowTitle = anchorText
        }
      }
      const clipped = rowStr.slice(0, 260)
      if (clipped) {
        items.push(clipped)
        const detailUrl = extractRowHref(node, rowFields)
        itemRecords.push({
          text: clipped,
          title: (rowTitle || clipped).slice(0, 180),
          ...(detailUrl ? { detailUrl } : {}),
          fields: rowFields,
          rowIndex: rowIdx,
        })
      }
    })
    return {
      ruleId: rule.id,
      source,
      pageUrl: window.location.href,
      pageTitle: document.title || window.location.href,
      text: items.join('\n'),
      items,
      itemRecords,
      fields,
      matchedCount: nodes.length,
      captureRect: computeCaptureRect(nodes),
    }
  }

  // Single DOM element mode (preserves row line boundaries if a multi-row container was selected)
  const first = nodes[0]
  if (rule.fields && rule.fields.length > 0) {
    for (const f of rule.fields) {
      const target = f.selector.trim() ? first.querySelector(f.selector.trim()) : first
      const val = f.attr ? (target?.getAttribute(f.attr) || '').trim() : cleanElementText(target)
      if (val) fields[f.name] = val
    }
  }
  const lines = extractElementLines(first)
  const text = lines.length > 1 ? lines.join('\n') : cleanElementText(first)
  return {
    ruleId: rule.id,
    source,
    pageUrl: window.location.href,
    pageTitle: document.title || window.location.href,
    text,
    items: lines.length > 0 ? lines : text ? [text] : [],
    fields,
    matchedCount: nodes.length,
    captureRect: computeCaptureRect([first]),
  }
}

// ============================================================================
// Shadow DOM Visual Element Picker (Braun ET66 HUD)
// ============================================================================

let pickerCleanup: (() => void) | null = null

function buildRelativeSelector(ancestor: Element, target: Element): string {
  if (ancestor === target) return ''
  const segs: string[] = []
  let cur: Element | null = target
  let depth = 0
  while (cur && cur !== ancestor && depth < 6) {
    const tag = cur.tagName.toLowerCase()
    const classes = stableClasses(cur)
    let seg = tag
    if (classes.length > 0) {
      seg += classes.map((c) => `.${escapeCss(c)}`).join('')
    }
    if (cur.parentElement) {
      const sameTagSibs = Array.from(cur.parentElement.children).filter(
        (c) => c.tagName === cur!.tagName,
      )
      if (sameTagSibs.length > 1) {
        const idx = sameTagSibs.indexOf(cur) + 1
        seg += `:nth-of-type(${idx})`
      }
    }
    segs.unshift(seg)
    const candidate = segs.join(' > ')
    try {
      if (ancestor.querySelectorAll(candidate).length === 1) {
        return candidate
      }
    } catch {
      // keep walking
    }
    cur = cur.parentElement
    depth++
  }
  return segs.join(' > ')
}

function findRowAncestor(el: Element, rowSel: string): Element | null {
  if (!rowSel) return null
  const rows = new Set(queryDeep(rowSel))
  let cur: Element | null = el
  while (cur) {
    if (rows.has(cur)) return cur
    cur = cur.parentElement
  }
  return null
}

function findClickableElement(el: Element): Element {
  const clickable = el.closest('button, a, [role="button"], li, input[type="button"], input[type="submit"]')
  return clickable || el
}

function isInputLikeElement(el: Element | null): boolean {
  if (!el) return false
  const tag = el.tagName.toLowerCase()
  if (tag === 'textarea' || tag === 'select') return true
  if (tag === 'input') {
    const t = (el.getAttribute('type') || 'text').toLowerCase()
    return !['button', 'submit', 'reset', 'image', 'hidden', 'checkbox', 'radio', 'file'].includes(t)
  }
  return Boolean((el as HTMLElement).isContentEditable)
}

function findInputElement(el: Element): Element {
  if (isInputLikeElement(el)) return el
  const closest = el.closest('textarea, input, select, [contenteditable="true"]')
  if (closest && isInputLikeElement(closest)) return closest
  const inner = el.querySelector(
    'textarea, input:not([type="hidden"]):not([type="button"]):not([type="submit"]):not([type="checkbox"]):not([type="radio"]), select, [contenteditable="true"]',
  )
  if (inner && isInputLikeElement(inner)) return inner
  return el
}

function guessActionLabel(el: Element, purpose: PickPurpose): string {
  if (purpose === 'watch_action_input') {
    const id = el.getAttribute('id')
    if (id) {
      try {
        const lbl = document.querySelector(`label[for="${escapeCss(id)}"]`)
        const txt = cleanElementText(lbl)
        if (txt && txt.length <= 24) return txt
      } catch {
        // ignore invalid id selector
      }
    }
    const parentLabel = cleanElementText(el.closest('label'))
    if (parentLabel && parentLabel.length <= 24) return parentLabel
    return (
      el.getAttribute('aria-label') ||
      el.getAttribute('placeholder') ||
      el.getAttribute('name') ||
      '处理意见'
    )
      .trim()
      .slice(0, 24)
  }
  const text = cleanElementText(el)
  if (text && text.length <= 24) return text
  const val = (el as HTMLInputElement).value
  if (typeof val === 'string' && val.trim() && val.trim().length <= 24) return val.trim()
  const attr = (el.getAttribute('aria-label') || el.getAttribute('title') || '').trim()
  if (attr && attr.length <= 24) return attr
  return purpose === 'watch_action_confirm' ? '确认' : '执行操作'
}

function guessFieldMeta(el: Element, fallbackIdx = 1): { name: string; extractType: ScrapeExtractType } {
  let extractType: ScrapeExtractType = 'text'
  if (el.tagName.toLowerCase() === 'img') extractType = 'src'

  // 1. If inside a <td>, check matching <th> header text (supports AntD / ElementUI split sticky headers!)
  const td = el.closest('td')
  if (td && td.parentElement) {
    const colIdx = Array.from(td.parentElement.children).indexOf(td)
    if (colIdx >= 0) {
      const ths = findTableHeadersForRow(td.parentElement)
      const headerText = cleanElementText(ths[colIdx])
      if (headerText && headerText.length <= 24) {
        return { name: headerText, extractType }
      }
    }
  }

  // 2. Semantic aria-label / title / data-label
  const label = (
    el.getAttribute('aria-label') ||
    el.getAttribute('data-label') ||
    el.getAttribute('data-field') ||
    el.getAttribute('title') ||
    ''
  ).trim()
  if (label && label.length <= 20) {
    return { name: label, extractType }
  }

  // 3. Heuristic from sample value
  const sample = cleanElementText(el)
  if (/[¥￥$€]\s*\d/.test(sample) || /price|money/i.test(String(el.className || ''))) {
    return { name: '价格', extractType: 'price' }
  }
  if (/(人付款|已售|月销|条评价|sold|reviews)/i.test(sample)) return { name: '销量/评价', extractType: 'text' }
  if (/(旗舰店|专营店|专卖店|自营)$/.test(sample) || /shop|store|seller/i.test(String(el.className || ''))) {
    return { name: '店铺', extractType: 'text' }
  }
  if (/^\d{4}[-/]\d{1,2}[-/]\d{1,2}/.test(sample)) return { name: '时间', extractType }
  if (/^[¥￥$€]?\s*\d[\d,.]*$/.test(sample)) return { name: '金额/数量', extractType: 'price' }
  if (el.tagName.toLowerCase() === 'a' || el.closest('a')) return { name: '标题', extractType: 'text' }
  return { name: `字段${fallbackIdx}`, extractType }
}

function isElementDisabled(el: Element | null): boolean {
  if (!el) return true
  const htmlEl = el as HTMLElement
  if ('disabled' in htmlEl && (htmlEl as HTMLButtonElement).disabled) return true
  if (el.getAttribute('aria-disabled') === 'true') return true
  const disabledClassRe = /(^|\s)(disabled|is-disabled|ant-pagination-disabled|el-pager-disabled|btn-disabled)(\s|$)/i
  if (disabledClassRe.test(el.className || '')) return true
  const parent = el.parentElement
  if (parent) {
    if (parent.getAttribute('aria-disabled') === 'true') return true
    if (disabledClassRe.test(parent.className || '')) return true
  }
  try {
    const cs = window.getComputedStyle(el)
    if (cs.display === 'none' || cs.visibility === 'hidden' || cs.pointerEvents === 'none') {
      return true
    }
  } catch {
    // ignore style lookup issues
  }
  return false
}

function extractFieldValue(node: Element, field: ScrapeField): string {
  const sel = (field.selector || '').trim()
  const target = sel ? node.querySelector(sel) : node
  if (!target) return ''
  switch (field.extractType) {
    case 'price':
      return extractCleanPrice(cleanElementText(target))
    case 'href': {
      const a = target.tagName.toLowerCase() === 'a' ? target : target.querySelector('a') || target.closest('a')
      const raw = a?.getAttribute('href') || target.getAttribute('data-href') || ''
      return normalizeWebUrl(raw, window.location.href)
    }
    case 'src': {
      const img = (target.tagName.toLowerCase() === 'img' ? target : target.querySelector('img')) as HTMLImageElement | null
      const el = img || target
      return pickBestImageUrl(
        [
          el.getAttribute('data-lazy-img'),
          el.getAttribute('data-src'),
          el.getAttribute('data-original'),
          el.getAttribute('data-ks-lazyload'),
          el.getAttribute('data-img'),
          el.getAttribute('data-echo'),
          img?.currentSrc,
          el.getAttribute('src'),
        ],
        el.getAttribute('srcset') || el.getAttribute('data-srcset'),
        window.location.href,
      )
    }
    case 'attr': {
      const attr = (field.attrName || '').trim()
      return attr ? (target.getAttribute(attr) || '').trim() : cleanElementText(target)
    }
    case 'html':
      return (target.innerHTML || '').trim().slice(0, 1000)
    default:
      return cleanElementText(target)
  }
}

async function preScrollForLazyLoad(): Promise<void> {
  const scroller = document.scrollingElement || document.documentElement || document.body
  if (!scroller) return
  const totalHeight = scroller.scrollHeight
  const vpH = window.innerHeight || 800
  if (totalHeight <= vpH * 1.15) return
  const steps = Math.min(6, Math.max(3, Math.ceil(totalHeight / (vpH * 0.9))))
  for (let i = 1; i <= steps; i++) {
    const y = Math.min(totalHeight, Math.round((totalHeight * i) / steps))
    scroller.scrollTo({ top: y, behavior: 'smooth' })
    await new Promise((r) => setTimeout(r, 380))
  }
  await new Promise((r) => setTimeout(r, 420))
}

function extractScrapePage(task: ScrapeTask): {
  pageUrl: string
  pageTitle: string
  rows: Array<Record<string, string>>
  pageFingerprint: string
  nextPageFound: boolean
  nextPageDisabled: boolean
  challengeDetected?: string
} {
  const challenge = detectAntiBotChallenge(
    window.location.href,
    document.title || '',
    (document.body?.innerText || '').slice(0, 2000),
  )
  if (challenge) {
    return {
      pageUrl: window.location.href,
      pageTitle: document.title || window.location.href,
      rows: [],
      pageFingerprint: '',
      nextPageFound: false,
      nextPageDisabled: true,
      challengeDetected: challenge,
    }
  }

  const rows: Array<Record<string, string>> = []

  if (task.mode === 'single') {
    const record: Record<string, string> = {}
    for (const f of task.fields || []) {
      const name = f.name.trim()
      if (!name) continue
      const targets = f.selector.trim() ? queryDeep(f.selector.trim()) : []
      if (targets.length > 0) {
        record[name] = extractFieldValue(targets[0], { ...f, selector: '' })
      }
    }
    if (Object.values(record).some((v) => v.trim() !== '')) {
      rows.push(record)
    }
  } else {
    const itemSel = (task.itemSelector || '').trim()
    const rowNodes = itemSel ? queryDeep(itemSel) : []

    // If user didn't pick specific sub-fields yet, auto-extract table columns or row text!
    let autoTableHeaders: string[] = []
    if ((!task.fields || task.fields.length === 0) && rowNodes.length > 0) {
      autoTableHeaders = findTableHeadersForRow(rowNodes[0]).map(
        (th, idx) => cleanElementText(th) || `列${idx + 1}`,
      )
    }

    for (const node of rowNodes.slice(0, 300)) {
      const record: Record<string, string> = {}
      if (task.fields && task.fields.length > 0) {
        for (const f of task.fields) {
          const name = f.name.trim()
          if (!name) continue
          record[name] = extractFieldValue(node, f)
        }
      } else {
        const cells = Array.from(node.querySelectorAll(':scope > td'))
        if (cells.length >= 2) {
          cells.forEach((cell, idx) => {
            const colName = autoTableHeaders[idx] || `列${idx + 1}`
            record[colName] = cleanElementText(cell)
          })
        } else {
          const text = cleanElementText(node)
          if (text) record['内容'] = text.slice(0, 400)
        }
      }
      if (Object.values(record).some((v) => v.trim() !== '')) {
        rows.push(record)
      }
    }
  }

  const nextSel = (task.nextPageSelector || '').trim()
  const nextEl = nextSel ? queryDeep(nextSel)[0] || null : null
  const pageFingerprint = rows
    .slice(0, 20)
    .map((r) => JSON.stringify(r))
    .join('|')

  return {
    pageUrl: window.location.href,
    pageTitle: document.title || window.location.href,
    rows,
    pageFingerprint,
    nextPageFound: Boolean(nextEl),
    nextPageDisabled: nextEl ? isElementDisabled(nextEl) : true,
  }
}

function findScrollContainer(task: ScrapeTask): Element {
  if (task.scrollContainerSelector?.trim()) {
    const explicit = queryDeep(task.scrollContainerSelector.trim())[0]
    if (explicit) return explicit
  }
  if (task.itemSelector?.trim()) {
    const firstRow = queryDeep(task.itemSelector.trim())[0]
    let cur = firstRow?.parentElement || null
    while (cur && cur !== document.body && cur !== document.documentElement) {
      try {
        const cs = window.getComputedStyle(cur)
        const scrollable =
          (cs.overflowY === 'auto' || cs.overflowY === 'scroll') &&
          cur.scrollHeight > cur.clientHeight + 20
        if (scrollable) return cur
      } catch {
        // ignore
      }
      cur = cur.parentElement
    }
  }
  return document.scrollingElement || document.documentElement || document.body
}

async function advanceScrapePage(
  task: ScrapeTask,
  prevFingerprint: string,
): Promise<{ advanced: boolean; reason: string }> {
  const waitMs = Math.max(600, Math.min(15000, task.waitMs || 1500))

  if (task.paginationMode === 'scroll_load') {
    const scroller = findScrollContainer(task)
    const beforeHeight = scroller.scrollHeight
    const beforeTop = scroller.scrollTop
    scroller.scrollTo({ top: scroller.scrollHeight, behavior: 'smooth' })
    await new Promise((r) => setTimeout(r, waitMs))
    const changed =
      scroller.scrollHeight > beforeHeight + 10 ||
      scroller.scrollTop > beforeTop + 10 ||
      extractScrapePage(task).pageFingerprint !== prevFingerprint
    return { advanced: changed, reason: changed ? '滚动加载成功' : '已滚动到底部，无更多内容' }
  }

  if (task.paginationMode === 'click_next') {
    const nextSel = (task.nextPageSelector || '').trim()
    if (!nextSel) return { advanced: false, reason: '未配置下一页按钮选择器' }
    const nextEl = queryDeep(nextSel)[0] || null
    if (!nextEl) return { advanced: false, reason: '未找到下一页按钮' }
    if (isElementDisabled(nextEl)) return { advanced: false, reason: '下一页按钮已禁用（已到末页）' }

    try {
      nextEl.scrollIntoView({ behavior: 'instant', block: 'center' })
    } catch {
      // ignore
    }
    ;(nextEl as HTMLElement).click()

    // Wait for SPA DOM fingerprint to change OR timeout (if full reload occurs, channel closes and SW resumes)
    const deadline = Date.now() + waitMs + 3000
    let changed = false
    await new Promise<void>((resolve) => {
      let settled = false
      const finish = () => {
        if (settled) return
        settled = true
        obs?.disconnect()
        clearInterval(poll)
        clearTimeout(timer)
        resolve()
      }
      const checkChanged = () => {
        const curFp = extractScrapePage(task).pageFingerprint
        if (curFp && curFp !== prevFingerprint) {
          changed = true
          // Brief extra settle so remaining table rows finish rendering
          setTimeout(finish, 450)
        }
      }
      const obs = document.body
        ? new MutationObserver(() => checkChanged())
        : null
      obs?.observe(document.body, { childList: true, subtree: true, characterData: true })
      const poll = window.setInterval(checkChanged, 250)
      const timer = window.setTimeout(() => {
        checkChanged()
        finish()
      }, Math.max(800, deadline - Date.now()))
    })

    return {
      advanced: changed,
      reason: changed ? '翻页成功' : '点击下一页后内容未发生变化',
    }
  }

  return { advanced: false, reason: '当前任务未启用翻页' }
}

function deepElementFromPoint(x: number, y: number): Element | null {
  let el = document.elementFromPoint(x, y)
  while (el && el.shadowRoot) {
    if (el.id === PICKER_HOST_ID || el.id === TOAST_HOST_ID) return null
    const inner = el.shadowRoot.elementFromPoint(x, y)
    if (!inner || inner === el) break
    el = inner
  }
  if (el && (el.id === PICKER_HOST_ID || el.id === TOAST_HOST_ID)) return null
  return el
}

let pickerKeyHandler: ((key: string) => void) | null = null

function startVisualPicker(options: {
  listMode?: boolean
  purpose?: PickPurpose
  rowSelector?: string
} = {}) {
  stopVisualPicker()
  clearInspectHighlight()

  const purpose: PickPurpose = options.purpose || 'rule'
  const rowSelector = (options.rowSelector || '').trim()
  let listMode =
    purpose === 'scrape_row' || purpose === 'watch_detail_list_row'
      ? true
      : purpose === 'scrape_next' ||
          purpose === 'scrape_detail_field' ||
          purpose === 'scrape_detail_click' ||
          purpose === 'watch_detail_field' ||
          purpose === 'watch_detail_list_subfield' ||
          purpose === 'watch_action_button' ||
          purpose === 'watch_action_input' ||
          purpose === 'watch_action_confirm'
        ? false
        : Boolean(options.listMode)
  let currentEl: Element | null = null
  let locked = false
  let lastClickEl: Element | null = null
  let lastClickAt = 0
  let rafId = 0

  const host = document.createElement('div')
  host.id = PICKER_HOST_ID
  host.style.cssText = 'position:fixed;inset:0;z-index:2147483647;pointer-events:none;'
  const shadow = host.attachShadow({ mode: 'open' })

  const style = document.createElement('style')
  style.textContent = `
    .box {
      position: fixed;
      border: 2px solid #E86228;
      background: rgba(232, 98, 40, 0.14);
      border-radius: 6px;
      pointer-events: none;
      transition: all 60ms ease-out;
      box-sizing: border-box;
      box-shadow: 0 0 0 2px rgba(255,255,255,0.65);
    }
    .box.locked {
      border: 2.5px solid #2F8F6B;
      background: rgba(47, 143, 107, 0.16);
      box-shadow: 0 0 0 3px rgba(47, 143, 107, 0.28);
    }
    .sibling-box {
      position: fixed;
      border: 1.5px dashed #3B6FD8;
      background: rgba(59, 111, 216, 0.08);
      border-radius: 5px;
      pointer-events: none;
      box-sizing: border-box;
    }
    .hud {
      position: fixed;
      top: 12px;
      left: 50%;
      transform: translateX(-50%);
      background: #1B1E24;
      color: #F4F2EC;
      border: 1px solid rgba(255,255,255,0.16);
      border-radius: 12px;
      padding: 9px 14px;
      font: 12.5px/1.45 -apple-system, BlinkMacSystemFont, "Segoe UI", sans-serif;
      box-shadow: 0 12px 32px rgba(0,0,0,0.34);
      max-width: min(680px, 92vw);
      pointer-events: auto;
      display: flex;
      flex-direction: column;
      gap: 5px;
    }
    .hud-row {
      display: flex;
      align-items: center;
      gap: 8px;
      flex-wrap: wrap;
    }
    .dock {
      position: fixed;
      background: #1B1E24;
      color: #F4F2EC;
      border: 1.5px solid #2F8F6B;
      border-radius: 10px;
      padding: 6px 8px;
      font: 12px/1.3 -apple-system, BlinkMacSystemFont, "Segoe UI", sans-serif;
      box-shadow: 0 10px 28px rgba(0,0,0,0.38);
      pointer-events: auto;
      display: none;
      align-items: center;
      gap: 6px;
      flex-wrap: wrap;
      max-width: min(520px, 92vw);
    }
    .tag {
      background: #E86228;
      color: #fff;
      font-weight: 700;
      font-size: 11px;
      padding: 2px 7px;
      border-radius: 999px;
    }
    .tag.list {
      background: #3B6FD8;
    }
    .tag.locked {
      background: #2F8F6B;
    }
    .sel {
      font-family: ui-monospace, SFMono-Regular, Menlo, Consolas, monospace;
      font-size: 11.5px;
      color: #9EE6C7;
      word-break: break-all;
    }
    .preview {
      font-size: 12px;
      color: #D2D6DC;
      max-width: 600px;
      overflow: hidden;
      text-overflow: ellipsis;
      white-space: nowrap;
    }
    .keys {
      font-size: 11px;
      color: #98A0AB;
      display: flex;
      gap: 10px;
      flex-wrap: wrap;
    }
    .btn {
      appearance: none;
      border: 1px solid rgba(255,255,255,0.22);
      background: rgba(255,255,255,0.10);
      color: #fff;
      font-size: 11.5px;
      font-weight: 600;
      padding: 4px 9px;
      border-radius: 6px;
      cursor: pointer;
      white-space: nowrap;
    }
    .btn:hover { background: rgba(255,255,255,0.22); }
    .btn.confirm {
      background: #2F8F6B;
      border-color: #2F8F6B;
    }
    .btn.confirm:hover {
      background: #267859;
    }
    .btn.ghost {
      background: transparent;
      color: #C7CCD4;
    }
  `
  shadow.appendChild(style)

  const siblingsWrap = document.createElement('div')
  const box = document.createElement('div')
  box.className = 'box'
  box.style.display = 'none'

  // Compact Top Status HUD
  const hud = document.createElement('div')
  hud.className = 'hud'
  const hudTop = document.createElement('div')
  hudTop.className = 'hud-row'
  const modeTag = document.createElement('span')
  modeTag.className = 'tag'
  const lockBadge = document.createElement('span')
  lockBadge.className = 'tag locked'
  lockBadge.textContent = '🔒 已锁定'
  lockBadge.style.display = 'none'
  const matchCountEl = document.createElement('span')
  const hudCancelBtn = document.createElement('button')
  hudCancelBtn.type = 'button'
  hudCancelBtn.className = 'btn ghost'
  hudCancelBtn.style.marginLeft = 'auto'
  hudCancelBtn.textContent = 'Esc 取消'

  const selEl = document.createElement('div')
  selEl.className = 'sel'
  selEl.textContent =
    purpose === 'scrape_row'
      ? '移动鼠标到任意表格/列表行，单击锁定微调，双击直接确认'
      : '移动鼠标到目标元素，单击锁定后可点紧贴元素的按钮微调，双击直接确认'

  const previewEl = document.createElement('div')
  previewEl.className = 'preview'

  const keysEl = document.createElement('div')
  keysEl.className = 'keys'
  keysEl.textContent = '单击锁定目标（鼠标移动不再跑偏）· 双击直接确认 · 空格锁定 · ↑/↓ 扩缩层级 · L 切换模式 · Esc 取消'

  hudTop.append(modeTag, lockBadge, matchCountEl, hudCancelBtn)
  hud.append(hudTop, selEl, previewEl, keysEl)

  // Floating Inline Action Dock anchored right beside the locked element!
  const dock = document.createElement('div')
  dock.className = 'dock'

  const dockConfirmBtn = document.createElement('button')
  dockConfirmBtn.type = 'button'
  dockConfirmBtn.className = 'btn confirm'
  dockConfirmBtn.textContent = '✓ 确认选中 (Enter)'

  const dockParentBtn = document.createElement('button')
  dockParentBtn.type = 'button'
  dockParentBtn.className = 'btn'
  dockParentBtn.textContent = '↑ 扩大一级'

  const dockChildBtn = document.createElement('button')
  dockChildBtn.type = 'button'
  dockChildBtn.className = 'btn'
  dockChildBtn.textContent = '↓ 缩小一级'

  const dockToggleListBtn = document.createElement('button')
  dockToggleListBtn.type = 'button'
  dockToggleListBtn.className = 'btn'

  const dockRepickBtn = document.createElement('button')
  dockRepickBtn.type = 'button'
  dockRepickBtn.className = 'btn ghost'
  dockRepickBtn.textContent = '↻ 重选'

  const dockCancelBtn = document.createElement('button')
  dockCancelBtn.type = 'button'
  dockCancelBtn.className = 'btn ghost'
  dockCancelBtn.textContent = '取消'

  dock.append(
    dockConfirmBtn,
    dockParentBtn,
    dockChildBtn,
    dockToggleListBtn,
    dockRepickBtn,
    dockCancelBtn,
  )

  shadow.append(siblingsWrap, box, dock, hud)
  document.documentElement.appendChild(host)

  function positionDock(rect: DOMRect) {
    if (!locked || !currentEl) {
      dock.style.display = 'none'
      return
    }
    dock.style.display = 'flex'
    const dockRect = dock.getBoundingClientRect()
    const dockW = dockRect.width || 420
    const dockH = dockRect.height || 38
    const vpW = window.innerWidth
    const vpH = window.innerHeight

    // Prefer right above the locked element; fallback below if near top HUD; fallback inside top edge
    let top = rect.top - dockH - 8
    const hudBottom = hud.getBoundingClientRect().bottom + 6
    if (top < hudBottom) {
      const below = rect.bottom + 8
      if (below + dockH <= vpH - 8) {
        top = below
      } else {
        top = Math.max(hudBottom, Math.min(vpH - dockH - 8, rect.top + 8))
      }
    }
    const left = Math.max(10, Math.min(vpW - dockW - 10, rect.left))
    dock.style.top = `${Math.round(top)}px`
    dock.style.left = `${Math.round(left)}px`
  }

  function renderHighlight() {
    if (purpose === 'scrape_row') {
      modeTag.textContent = '星序采集 · 列表行'
      modeTag.className = 'tag list'
      dockToggleListBtn.style.display = 'none'
    } else if (purpose === 'scrape_field') {
      modeTag.textContent = rowSelector ? '星序采集 · 行内字段' : '星序采集 · 页面元素'
      modeTag.className = 'tag list'
      dockToggleListBtn.style.display = 'none'
    } else if (purpose === 'scrape_next') {
      modeTag.textContent = '星序采集 · 翻页按钮'
      modeTag.className = 'tag'
      dockToggleListBtn.style.display = 'none'
    } else if (purpose === 'scrape_detail_field') {
      modeTag.textContent = '星序下钻 · 详情页字段'
      modeTag.className = 'tag list'
      dockToggleListBtn.style.display = 'none'
    } else if (purpose === 'scrape_detail_click') {
      modeTag.textContent = '星序下钻 · 行内点击位置'
      modeTag.className = 'tag'
      dockToggleListBtn.style.display = 'none'
    } else if (purpose === 'scrape_detail_close') {
      modeTag.textContent = '星序下钻 · 抽屉关闭按钮'
      modeTag.className = 'tag'
      dockToggleListBtn.style.display = 'none'
    } else if (purpose === 'scrape_detail_table') {
      modeTag.textContent = '星序下钻 · 抽屉数据表格'
      modeTag.className = 'tag list'
      dockToggleListBtn.style.display = 'none'
    } else if (purpose === 'scrape_detail_step') {
      modeTag.textContent = '星序下钻 · 抽屉内操作元素'
      modeTag.className = 'tag'
      dockToggleListBtn.style.display = 'none'
    } else if (purpose === 'scrape_pre_target') {
      modeTag.textContent = '星序采集 · 筛选/前置操作元素'
      modeTag.className = 'tag'
      dockToggleListBtn.style.display = 'none'
    } else if (purpose === 'watch_detail_field') {
      modeTag.textContent = '哨兵分型 · 详情提取字段'
      modeTag.className = 'tag list'
      dockToggleListBtn.style.display = 'none'
    } else if (purpose === 'watch_detail_list_row') {
      modeTag.textContent = '哨兵分型 · 列表行容器'
      modeTag.className = 'tag list'
      dockToggleListBtn.style.display = 'none'
    } else if (purpose === 'watch_detail_list_subfield') {
      modeTag.textContent = rowSelector ? '哨兵分型 · 行内子项' : '哨兵分型 · 列表子项'
      modeTag.className = 'tag list'
      dockToggleListBtn.style.display = 'none'
    } else if (purpose === 'watch_action_button') {
      modeTag.textContent = '哨兵动作 · 页面操作按钮'
      modeTag.className = 'tag'
      dockToggleListBtn.style.display = 'none'
    } else if (purpose === 'watch_action_input') {
      modeTag.textContent = '哨兵动作 · 意见输入框'
      modeTag.className = 'tag list'
      dockToggleListBtn.style.display = 'none'
    } else if (purpose === 'watch_action_confirm') {
      modeTag.textContent = '哨兵动作 · 二次确认按钮'
      modeTag.className = 'tag'
      dockToggleListBtn.style.display = 'none'
    } else if (purpose === 'auto_click_trigger') {
      modeTag.textContent = '弹框自动点击 · 触发元素'
      modeTag.className = 'tag list'
      dockToggleListBtn.style.display = 'none'
    } else if (purpose === 'auto_click_target') {
      modeTag.textContent = '弹框自动点击 · 目标按钮'
      modeTag.className = 'tag'
      dockToggleListBtn.style.display = 'none'
    } else {
      modeTag.textContent = listMode ? '星序哨兵 · 列表多行模式' : '星序哨兵 · 单元素模式'
      modeTag.className = listMode ? 'tag list' : 'tag'
      dockToggleListBtn.style.display = ''
      dockToggleListBtn.textContent = listMode ? '切单元素 (L)' : '切列表模式 (L)'
    }
    lockBadge.style.display = locked ? '' : 'none'
    box.className = locked ? 'box locked' : 'box'
    keysEl.textContent = locked
      ? '已锁定目标！可放心点下方浮条微调层级/模式，按 Enter 或点「✓ 确认选中」完成，点击其他区域可改选'
      : '移动鼠标预览 · 单击锁定并弹出贴边微调条 · 双击直接确认 · 空格锁定 · ↑/↓ 扩缩 · L 切模式 · Esc 取消'

    siblingsWrap.textContent = ''

    if (!currentEl) {
      box.style.display = 'none'
      dock.style.display = 'none'
      matchCountEl.textContent = ''
      return
    }

    const displayEl =
      purpose === 'scrape_next' ||
      purpose === 'scrape_detail_close' ||
      purpose === 'watch_action_button' ||
      purpose === 'watch_action_confirm' ||
      purpose === 'auto_click_target'
        ? findClickableElement(currentEl)
        : purpose === 'scrape_detail_table'
          ? currentEl.closest('table, [role="table"], [role="grid"], .ant-table-wrapper, .el-table') || currentEl
          : purpose === 'watch_action_input'
            ? findInputElement(currentEl)
            : currentEl
    const rect = displayEl.getBoundingClientRect()
    box.style.display = 'block'
    box.style.left = `${rect.left}px`
    box.style.top = `${rect.top}px`
    box.style.width = `${rect.width}px`
    box.style.height = `${rect.height}px`
    positionDock(rect)

    // Field column picker inside an existing row selector: highlight the whole column!
    if ((purpose === 'scrape_field' || purpose === 'watch_detail_list_subfield') && rowSelector) {
      const rowAncestor = findRowAncestor(displayEl, rowSelector)
      if (rowAncestor) {
        const relSel = buildRelativeSelector(rowAncestor, displayEl)
        const rows = queryDeep(rowSelector)
        const colNodes = rows
          .map((r) => (relSel ? r.querySelector(relSel) : r))
          .filter((n): n is Element => Boolean(n))
        selEl.textContent = relSel || '(整行元素)'
        matchCountEl.textContent = `同名列匹配 ${colNodes.length} / ${rows.length} 行`
        previewEl.textContent =
          colNodes
            .slice(0, 3)
            .map((n) => cleanElementText(n).slice(0, 36))
            .filter(Boolean)
            .join(' | ') || '(无文本内容)'

        for (const node of colNodes.slice(0, 20)) {
          if (node === displayEl) continue
          const r = node.getBoundingClientRect()
          if (r.width <= 0 || r.height <= 0) continue
          const sb = document.createElement('div')
          sb.className = 'sibling-box'
          sb.style.left = `${r.left}px`
          sb.style.top = `${r.top}px`
          sb.style.width = `${r.width}px`
          sb.style.height = `${r.height}px`
          siblingsWrap.appendChild(sb)
        }
        return
      }
    }

    const effectiveListTarget =
      listMode && queryDeep(buildSelector(displayEl, true)).length <= 1
        ? findRepeatingRowTarget(displayEl) || displayEl
        : displayEl
    const sel = listMode ? buildSelector(effectiveListTarget, true) : buildSelector(displayEl, false)
    const matched = queryDeep(sel)
    selEl.textContent = sel
    matchCountEl.textContent =
      purpose === 'scrape_next'
        ? isElementDisabled(displayEl)
          ? '注意：该按钮当前处于禁用状态'
          : '已锁定翻页按钮'
        : purpose === 'watch_action_button' || purpose === 'watch_action_confirm'
          ? isElementDisabled(displayEl)
            ? '注意：该按钮当前处于禁用状态'
            : `已锁定按钮（匹配 ${matched.length} 项）`
          : purpose === 'watch_action_input'
            ? isInputLikeElement(displayEl)
              ? '已识别为原生输入框/文本域'
              : '提示：未识别为 input/textarea，可用 ↑/↓ 微调'
            : listMode && effectiveListTarget !== displayEl
              ? `自动识别到 ${matched.length} 条列表行`
              : `当前匹配 ${matched.length} 项`
    previewEl.textContent =
      cleanElementText(displayEl).slice(0, 120) ||
      displayEl.getAttribute('placeholder') ||
      displayEl.getAttribute('aria-label') ||
      '(无文本内容)'

    if (listMode && matched.length > 1) {
      for (const node of matched.slice(0, 20)) {
        if (node === displayEl && effectiveListTarget === displayEl) continue
        const r = node.getBoundingClientRect()
        if (r.width <= 0 || r.height <= 0) continue
        const sb = document.createElement('div')
        sb.className = 'sibling-box'
        sb.style.left = `${r.left}px`
        sb.style.top = `${r.top}px`
        sb.style.width = `${r.width}px`
        sb.style.height = `${r.height}px`
        siblingsWrap.appendChild(sb)
      }
    }
  }

  const expandParent = () => {
    if (currentEl?.parentElement && currentEl.parentElement !== document.documentElement) {
      currentEl = currentEl.parentElement
      locked = true
      renderHighlight()
    }
  }

  const shrinkChild = () => {
    if (currentEl?.firstElementChild) {
      currentEl = currentEl.firstElementChild
      locked = true
      renderHighlight()
    }
  }

  const toggleMode = () => {
    if (purpose !== 'rule') return
    listMode = !listMode
    renderHighlight()
  }

  const confirmCurrentSelection = () => {
    if (!currentEl) return

    const pickedEl =
      purpose === 'scrape_next' ||
      purpose === 'scrape_detail_close' ||
      purpose === 'watch_action_button' ||
      purpose === 'watch_action_confirm' ||
      purpose === 'auto_click_target'
        ? findClickableElement(currentEl)
        : purpose === 'scrape_detail_table'
          ? currentEl.closest('table, [role="table"], [role="grid"], .ant-table-wrapper, .el-table') || currentEl
          : purpose === 'watch_action_input'
            ? findInputElement(currentEl)
            : currentEl
    const selector = buildSelector(pickedEl, false)
    let itemSelector = buildSelector(pickedEl, true)
    if (listMode && queryDeep(itemSelector).length <= 1) {
      const childRow = findRepeatingRowTarget(pickedEl)
      if (childRow) {
        itemSelector = buildSelector(childRow, true)
      }
    }

    let relativeSelector: string | undefined
    let matched: Element[] = []
    if (
      (purpose === 'scrape_field' ||
        purpose === 'scrape_detail_click' ||
        purpose === 'watch_detail_list_subfield') &&
      rowSelector
    ) {
      const rowAncestor = findRowAncestor(pickedEl, rowSelector)
      if (rowAncestor) {
        relativeSelector = buildRelativeSelector(rowAncestor, pickedEl)
        const rows = queryDeep(rowSelector)
        matched = rows
          .map((r) => (relativeSelector ? r.querySelector(relativeSelector) : r))
          .filter((n): n is Element => Boolean(n))
      } else {
        relativeSelector = selector
        matched = queryDeep(selector)
      }
    } else {
      const activeSel = listMode ? itemSelector : selector
      matched = queryDeep(activeSel)
    }

    const sampleText = cleanElementText(pickedEl).slice(0, 240)
    const sampleItems = matched
      .slice(0, 5)
      .map((n) => cleanElementText(n).slice(0, 140))
      .filter(Boolean)
    const guessed = guessFieldMeta(pickedEl)
    const isInputEl = isInputLikeElement(pickedEl)
    const inputPlaceholder = (pickedEl.getAttribute('placeholder') || '').trim() || undefined
    const suggestedName =
      purpose === 'watch_action_button' || purpose === 'watch_action_input' || purpose === 'watch_action_confirm'
        ? guessActionLabel(pickedEl, purpose)
        : guessed.name
    let detectedFields: Array<{ name: string; selector: string; extractType: ScrapeExtractType }> | undefined
    if (purpose === 'scrape_row') {
      const tableCols = detectTableRowFields(pickedEl)
      detectedFields = tableCols.length > 0 ? tableCols : detectProductCardFields(pickedEl)
    }

    const result: PickedElementResult = {
      purpose,
      selector,
      itemSelector,
      relativeSelector,
      suggestedName,
      suggestedExtractType: guessed.extractType,
      isInputElement: isInputEl,
      inputPlaceholder,
      detectedFields: detectedFields && detectedFields.length > 0 ? detectedFields : undefined,
      isListMode: listMode && matched.length >= 2,
      matchedCount: matched.length,
      sampleText,
      sampleItems,
      isLikelyNumericCounter: !listMode && looksLikeNumericCounter(sampleText),
      pageUrl: window.location.href,
      pageTitle: document.title || window.location.href,
      frameUrl: window.location.href,
      isIframe: window.self !== window.top,
    }
    stopVisualPicker()
    const toastMsg =
      purpose === 'scrape_row'
        ? detectedFields && detectedFields.length > 0
          ? `已锁定整行（${matched.length} 行），自动识别 ${detectedFields.length} 列字段`
          : `已锁定列表行（匹配 ${matched.length} 行）`
        : purpose === 'scrape_field'
          ? `已添加采集字段「${suggestedName}」（匹配 ${matched.length} 项）`
          : purpose === 'scrape_detail_field'
            ? `已添加详情页下钻字段「${suggestedName}」`
            : purpose === 'scrape_detail_click'
              ? '已锁定行内详情点击位置'
              : purpose === 'scrape_detail_close'
                ? '已锁定抽屉/弹窗关闭按钮'
                : purpose === 'scrape_detail_table'
                  ? '已锁定抽屉内明细表格容器'
                  : purpose === 'scrape_detail_step'
                    ? `已锁定抽屉内操作元素「${suggestedName}」`
                    : purpose === 'scrape_pre_target'
                      ? `已锁定前置筛选元素「${suggestedName}」`
                      : purpose === 'scrape_next'
                ? '已锁定「下一页」翻页按钮'
                : purpose === 'watch_detail_field'
                  ? `已选取分型详情字段「${suggestedName}」`
                  : purpose === 'watch_detail_list_row'
                    ? `已锁定列表行容器（命中 ${matched.length} 行），可继续点选行内子项`
                    : purpose === 'watch_detail_list_subfield'
                      ? `已添加行内子项「${suggestedName}」（命中 ${matched.length} 项）`
                      : purpose === 'watch_action_button'
                    ? `已选取页面操作按钮「${suggestedName}」`
                    : purpose === 'watch_action_input'
                      ? isInputEl
                        ? `已选取输入框「${suggestedName}」`
                        : '已选取输入区域（非原生 input/textarea，请核对）'
                      : purpose === 'watch_action_confirm'
                        ? `已选取二次确认按钮「${suggestedName}」`
                        : purpose === 'auto_click_trigger'
                          ? `已锁定弹框触发元素「${suggestedName}」`
                          : purpose === 'auto_click_target'
                            ? `已锁定弹框自动点击按钮「${suggestedName}」`
                            : `已圈选元素（匹配 ${matched.length} 项），请在侧边栏保存规则`
    showToast(toastMsg)
    void chrome.runtime.sendMessage({ type: 'SENTINEL_PICK_RESULT', payload: result }).catch(() => {})
  }

  const handlePickerActionKey = (key: string) => {
    if (key === 'Escape') {
      stopVisualPicker()
    } else if (key === 'Enter' && currentEl) {
      confirmCurrentSelection()
    } else if (key === 'ArrowUp') {
      expandParent()
    } else if (key === 'ArrowDown') {
      shrinkChild()
    } else if (key.toLowerCase() === 'l' && purpose === 'rule') {
      toggleMode()
    } else if (key === ' ' && currentEl) {
      locked = !locked
      renderHighlight()
    } else if ((key === 'Backspace' || key.toLowerCase() === 'r') && locked) {
      locked = false
      renderHighlight()
    }
  }

  pickerKeyHandler = handlePickerActionKey

  dockToggleListBtn.addEventListener('click', (e) => {
    e.preventDefault()
    e.stopPropagation()
    toggleMode()
  })

  dockParentBtn.addEventListener('click', (e) => {
    e.preventDefault()
    e.stopPropagation()
    expandParent()
  })

  dockChildBtn.addEventListener('click', (e) => {
    e.preventDefault()
    e.stopPropagation()
    shrinkChild()
  })

  dockConfirmBtn.addEventListener('click', (e) => {
    e.preventDefault()
    e.stopPropagation()
    confirmCurrentSelection()
  })

  dockRepickBtn.addEventListener('click', (e) => {
    e.preventDefault()
    e.stopPropagation()
    locked = false
    renderHighlight()
  })

  const onCancelClick = (e: MouseEvent) => {
    e.preventDefault()
    e.stopPropagation()
    stopVisualPicker()
  }
  dockCancelBtn.addEventListener('click', onCancelClick)
  hudCancelBtn.addEventListener('click', onCancelClick)

  const onMouseMove = (e: MouseEvent) => {
    if (locked) return
    const path = e.composedPath()
    if (path.includes(hud) || path.includes(dock)) return

    const rawTarget = deepElementFromPoint(e.clientX, e.clientY)
    if (!rawTarget) return
    const target =
      purpose === 'scrape_row' ||
      purpose === 'watch_detail_list_row' ||
      (purpose === 'rule' && listMode)
        ? snapToRepeatingRow(rawTarget)
        : rawTarget
    if (target === currentEl) return
    currentEl = target
    if (!rafId) {
      rafId = requestAnimationFrame(() => {
        rafId = 0
        renderHighlight()
      })
    }
  }

  const onClick = (e: MouseEvent) => {
    const path = e.composedPath()
    if (path.includes(hud) || path.includes(dock)) return
    e.preventDefault()
    e.stopPropagation()
    e.stopImmediatePropagation()

    const rawTarget = deepElementFromPoint(e.clientX, e.clientY)
    const clickedTarget = rawTarget
      ? purpose === 'scrape_row' ||
        purpose === 'watch_detail_list_row' ||
        (purpose === 'rule' && listMode)
        ? snapToRepeatingRow(rawTarget)
        : rawTarget
      : currentEl

    const now = Date.now()
    // Double-click OR clicking the already-locked target confirms immediately!
    if (locked && clickedTarget && (clickedTarget === currentEl || currentEl?.contains(clickedTarget))) {
      confirmCurrentSelection()
      return
    }
    if (clickedTarget && clickedTarget === lastClickEl && now - lastClickAt < 420) {
      currentEl = clickedTarget
      confirmCurrentSelection()
      return
    }

    lastClickEl = clickedTarget
    lastClickAt = now
    if (clickedTarget) {
      currentEl = clickedTarget
      locked = true
      renderHighlight()
    }
  }

  const onKeyDown = (e: KeyboardEvent) => {
    if (
      e.key === 'Escape' ||
      e.key === 'Enter' ||
      e.key === 'ArrowUp' ||
      e.key === 'ArrowDown' ||
      e.key === ' ' ||
      (e.key.toLowerCase() === 'l' && purpose === 'rule')
    ) {
      e.preventDefault()
      e.stopPropagation()
      handlePickerActionKey(e.key)
    }
  }

  const onViewportChange = () => {
    if (!currentEl) return
    if (!rafId) {
      rafId = requestAnimationFrame(() => {
        rafId = 0
        renderHighlight()
      })
    }
  }

  renderHighlight()
  document.addEventListener('mousemove', onMouseMove, true)
  document.addEventListener('click', onClick, true)
  document.addEventListener('keydown', onKeyDown, true)
  window.addEventListener('scroll', onViewportChange, true)
  window.addEventListener('resize', onViewportChange)

  pickerCleanup = () => {
    if (rafId) cancelAnimationFrame(rafId)
    pickerKeyHandler = null
    document.removeEventListener('mousemove', onMouseMove, true)
    document.removeEventListener('click', onClick, true)
    document.removeEventListener('keydown', onKeyDown, true)
    window.removeEventListener('scroll', onViewportChange, true)
    window.removeEventListener('resize', onViewportChange)
    host.remove()
    pickerCleanup = null
    void chrome.runtime.sendMessage({ type: 'SENTINEL_PICKER_CLOSED' }).catch(() => {})
  }
}

function stopVisualPicker() {
  if (pickerCleanup) pickerCleanup()
}

// ============================================================================
// Shadow DOM Non-Intrusive Toast Notification (for Context Menu / Picker Feedback)
// ============================================================================

let toastTimer: number | null = null

function showToast(message: string, isError = false) {
  const existing = document.getElementById(TOAST_HOST_ID)
  if (existing) existing.remove()
  if (toastTimer) window.clearTimeout(toastTimer)

  const host = document.createElement('div')
  host.id = TOAST_HOST_ID
  host.style.cssText = 'position:fixed;right:18px;bottom:18px;z-index:2147483647;pointer-events:none;'
  const shadow = host.attachShadow({ mode: 'open' })
  const pill = document.createElement('div')
  pill.textContent = message
  pill.style.cssText = `
    background:${isError ? '#C93B2B' : '#1B1E24'};
    color:#F4F2EC;
    border:1px solid ${isError ? 'rgba(255,255,255,0.22)' : 'rgba(232,98,40,0.55)'};
    border-radius:10px;
    padding:10px 14px;
    font:13px/1.4 -apple-system,BlinkMacSystemFont,"Segoe UI",sans-serif;
    box-shadow:0 10px 28px rgba(0,0,0,0.3);
    max-width:340px;
  `
  shadow.appendChild(pill)
  document.documentElement.appendChild(host)

  toastTimer = window.setTimeout(() => {
    host.remove()
    toastTimer = null
  }, 3600)
}

// ============================================================================
// Live DOM MutationObserver & XHR Side-Channel Bridge
// ============================================================================

let activeRules: WatchRule[] = []
let observer: MutationObserver | null = null
let mutationTimer = 0
const debounceTimers = new Map<string, number>()

async function reloadMatchingRules() {
  try {
    const all = await getRules()
    const href = window.location.href
    let topHref = ''
    if (window.self !== window.top) {
      try {
        topHref = window.top?.location?.href || ''
      } catch {
        // Cross-origin parent frame; ignore
      }
    }
    activeRules = all.filter(
      (r) =>
        r.enabled &&
        (matchesUrlPattern(href, r.urlPattern) || (topHref ? matchesUrlPattern(topHref, r.urlPattern) : false)),
    )
    const activeIds = new Set(activeRules.map((r) => r.id))
    for (const [ruleId, timerId] of Array.from(debounceTimers.entries())) {
      if (!activeIds.has(ruleId)) {
        window.clearTimeout(timerId)
        debounceTimers.delete(ruleId)
      }
    }
    reconcileObserver()
    // Initial check on load for DOM/List rules
    for (const rule of activeRules) {
      if (rule.captureMode === 'dom' || rule.captureMode === 'list') {
        scheduleRuleCheck(rule, 800)
      }
    }
  } catch {
    activeRules = []
  }
}

function scheduleRuleCheck(rule: WatchRule, delayOverrideMs?: number) {
  const existing = debounceTimers.get(rule.id)
  if (existing) window.clearTimeout(existing)
  const delay = delayOverrideMs ?? Math.max(300, rule.debounceMs || 1500)
  const id = window.setTimeout(() => {
    debounceTimers.delete(rule.id)
    const snap = extractForRule(rule, 'dom')
    if (!snap || snap.matchedCount === 0) return
    void chrome.runtime
      .sendMessage({ type: 'SENTINEL_SNAPSHOT', payload: snap })
      .catch(() => {})
  }, delay)
  debounceTimers.set(rule.id, id)
}

function reconcileObserver() {
  const needsDom = activeRules.some((r) => r.captureMode === 'dom' || r.captureMode === 'list')
  if (!needsDom) {
    if (mutationTimer) {
      window.clearTimeout(mutationTimer)
      mutationTimer = 0
    }
    if (observer) {
      observer.disconnect()
      observer = null
    }
    return
  }
  if (observer || !document.body) return
  // Use setTimeout instead of requestAnimationFrame: Chromium suspends rAF completely
  // in background/hidden tabs, which froze DOM change notifications until the user clicked the tab!
  observer = new MutationObserver(() => {
    if (mutationTimer) return
    mutationTimer = window.setTimeout(() => {
      mutationTimer = 0
      for (const rule of activeRules) {
        if (rule.captureMode === 'dom' || rule.captureMode === 'list') {
          scheduleRuleCheck(rule)
        }
      }
    }, 120)
  })
  observer.observe(document.body, {
    childList: true,
    subtree: true,
    characterData: true,
  })
}

// ============================================================================
// Web Sentinel 2.0: Page Sniffer, Live Preview Highlighter, API Recorder & Replayer
// ============================================================================

const PREVIEW_HOST_ID = 'astrorder-web-sentinel-preview-host'
const recordedApiCalls: RecordedApiCall[] = []
const MAX_RECORDED_APIS = 25
const pendingReplayResolvers = new Map<
  string,
  { resolve: (res: { ok: boolean; status: number; text: string; error?: string }) => void; timer: number }
>()

const MAX_RECENT_XHR = 100
const MAX_STORED_BODY_CHARS = 384 * 1024
const recentRuleXhrRequests = new Map<string, RecordedXhrRequest>()
const recentAllXhrRequests: RecordedXhrRequest[] = []
const capturedXhrEntries: CapturedXhrEntry[] = []
const capturedXhrBodies = new Map<string, string>()

function upsertCapturedXhrEntry(entry: CapturedXhrEntry, fullBodyText?: string) {
  capturedXhrEntries.unshift(entry)
  if (fullBodyText) {
    capturedXhrBodies.set(entry.id, fullBodyText.slice(0, MAX_STORED_BODY_CHARS))
  }
  while (capturedXhrEntries.length > MAX_RECENT_XHR) {
    const evicted = capturedXhrEntries.pop()
    if (evicted) capturedXhrBodies.delete(evicted.id)
  }
}

function recordCapturedXhrEntry(msg: {
  url: string
  method?: string
  requestHeaders?: Record<string, string>
  requestBody?: string
  status?: number
  bodyText?: string
}) {
  if (!msg.bodyText || (msg.status && (msg.status < 200 || msg.status >= 400))) return
  try {
    const parsed: unknown = JSON.parse(msg.bodyText)
    if (parsed === null || typeof parsed !== 'object') return
    const { arrayCandidates, scalarCandidates } = inspectJsonForMonitor(parsed, 8)
    const method = (msg.method || 'GET').toUpperCase()
    const fieldKeys = arrayCandidates.flatMap((c) => [c.path, ...c.fields.map((f) => f.key)])
    const scalarKeys = scalarCandidates.map((s) => `${s.path} ${s.value}`)
    const searchText = [
      method,
      msg.url,
      msg.requestBody ? msg.requestBody.slice(0, 800) : '',
      ...fieldKeys,
      ...scalarKeys,
      msg.bodyText.slice(0, 8000),
    ]
      .join(' ')
      .toLowerCase()

    const rawSnippet = msg.bodyText.slice(0, 600)

    const entry: CapturedXhrEntry = {
      id: `xhr_${Date.now().toString(36)}_${Math.random().toString(36).slice(2, 7)}`,
      url: msg.url,
      method,
      status: msg.status || 200,
      responseSize: msg.bodyText.length,
      requestHeaders: msg.requestHeaders || {},
      requestBody: msg.requestBody || '',
      arrayCandidates,
      scalarCandidates,
      searchText,
      rawSnippet,
      capturedAt: Date.now(),
      fromIframe: window.self !== window.top,
    }
    upsertCapturedXhrEntry(entry, msg.bodyText)
    if (window.self !== window.top) {
      // Route iframe XHR entries via privileged extension IPC instead of window.top.postMessage(..., '*')
      // so parent-frame page scripts cannot eavesdrop on iframe API responses.
      try {
        void chrome.runtime
          .sendMessage({
            type: 'SENTINEL_IFRAME_XHR',
            entry,
            bodyText: msg.bodyText.slice(0, 256 * 1024),
          })
          .catch(() => {})
      } catch {
        // ignore extension messaging errors
      }
    }
  } catch {
    // ignore non-JSON
  }
}

function recordRawXhrRequest(msg: {
  url: string
  method?: string
  requestHeaders?: Record<string, string>
  requestBody?: string
}) {
  const method = (msg.method || 'GET').toUpperCase()
  const entry: RecordedXhrRequest = {
    url: msg.url,
    method,
    headers: msg.requestHeaders || {},
    body: msg.requestBody || '',
    capturedAt: Date.now(),
  }
  const idx = recentAllXhrRequests.findIndex((r) => r.method === method && r.url === msg.url)
  if (idx >= 0) recentAllXhrRequests.splice(idx, 1)
  recentAllXhrRequests.unshift(entry)
  if (recentAllXhrRequests.length > MAX_RECENT_XHR) {
    recentAllXhrRequests.length = MAX_RECENT_XHR
  }
  return entry
}

function findMatchingRecordedXhr(ruleId: string, xhrUrlPattern: string, xhrMethod?: string): RecordedXhrRequest | null {
  const byRule = ruleId ? recentRuleXhrRequests.get(ruleId) : undefined
  if (byRule && matchesUrlPattern(byRule.url, xhrUrlPattern)) {
    if (!xhrMethod || xhrMethod === 'ANY' || byRule.method === xhrMethod.toUpperCase()) {
      return byRule
    }
  }
  for (const item of recentAllXhrRequests) {
    if (!matchesUrlPattern(item.url, xhrUrlPattern)) continue
    if (xhrMethod && xhrMethod !== 'ANY' && item.method !== xhrMethod.toUpperCase()) continue
    return item
  }
  return null
}

function recordApiTraffic(msg: {
  url: string
  method?: string
  requestHeaders?: Record<string, string>
  requestBody?: string
  status?: number
  bodyText?: string
}) {
  if (!msg.bodyText || msg.status === 401 || msg.status === 403) return
  if (msg.bodyText.length < 20) return
  try {
    const parsed: unknown = JSON.parse(msg.bodyText)
    const candidates = extractArrayCandidates(parsed)
    if (candidates.length === 0) return
    const keyPart = /graphql/i.test(msg.url) ? msg.url.slice(0, 220) : msg.url.split('?')[0]
    const key = `${(msg.method || 'GET').toUpperCase()} ${keyPart}`
    const existingIdx = recordedApiCalls.findIndex(
      (c) => `${c.method} ${/graphql/i.test(c.url) ? c.url.slice(0, 220) : c.url.split('?')[0]}` === key,
    )
    const entry: RecordedApiCall = {
      id: `api_${Date.now().toString(36)}_${Math.random().toString(36).slice(2, 6)}`,
      url: msg.url,
      method: (msg.method || 'GET').toUpperCase(),
      requestHeaders: msg.requestHeaders || {},
      requestBody: msg.requestBody || '',
      status: msg.status || 200,
      arrayPaths: candidates.map((c) => ({
        path: c.path,
        count: c.count,
        sampleKeys: c.sampleKeys,
      })),
      sampleRecord: candidates[0]?.sampleRecord,
      recordedAt: Date.now(),
    }
    if (existingIdx >= 0) {
      recordedApiCalls.splice(existingIdx, 1)
    }
    recordedApiCalls.unshift(entry)
    if (recordedApiCalls.length > MAX_RECORDED_APIS) {
      recordedApiCalls.length = MAX_RECORDED_APIS
    }
  } catch {
    // ignore non-JSON
  }
}

function replayApiFetchViaMainWorld(req: {
  url: string
  method: string
  headers?: Record<string, string>
  body?: string
}): Promise<{ ok: boolean; status: number; text: string; error?: string }> {
  return new Promise((resolve) => {
    const port = ensureNetworkHookBridge()
    if (!port) {
      resolve({ ok: false, status: 0, text: '', error: '安全通信通道未建立（当前页面源受限）' })
      return
    }
    const reqId = `rep_${Date.now().toString(36)}_${Math.random().toString(36).slice(2, 8)}`
    const timer = window.setTimeout(() => {
      pendingReplayResolvers.delete(reqId)
      resolve({ ok: false, status: 0, text: '', error: '页面主世界 API 回放超时 (15s)' })
    }, 15000)
    pendingReplayResolvers.set(reqId, { resolve, timer })
    port.postMessage({
      __astrorderSentinelReplayReq: 1,
      reqId,
      url: req.url,
      method: req.method,
      headers: req.headers || {},
      body: req.body,
    })
  })
}

function buildCompactDomOutline(): string {
  const lines: string[] = []
  const seen = new Set<string>()
  const push = (line: string) => {
    if (lines.length >= 90 || seen.has(line)) return
    seen.add(line)
    lines.push(line)
  }
  const interesting = document.querySelectorAll(
    'table, [role="table"], [role="grid"], ul, ol, section, main, article, [class*="list"], [class*="grid"], [class*="card"], [class*="item"], [class*="goods"], [class*="product"], [class*="pagination"], [class*="pager"], nav',
  )
  for (const el of Array.from(interesting).slice(0, 140)) {
    const r = el.getBoundingClientRect()
    if (r.width < 30 || r.height < 16) continue
    const tag = el.tagName.toLowerCase()
    const id = el.id && !isUnstableId(el.id) ? `#${el.id}` : ''
    const cls = stableClasses(el)
      .slice(0, 2)
      .map((c) => `.${c}`)
      .join('')
    const text = cleanElementText(el).slice(0, 80)
    if (!text && !id && !cls) continue
    push(`${tag}${id}${cls} (children:${el.children.length}) "${text}"`)
  }
  return lines.join('\n').slice(0, 3600)
}

function sniffNextPageCandidates(): Array<{ label: string; selector: string }> {
  const results: Array<{ label: string; selector: string }> = []
  const seen = new Set<string>()
  const add = (el: Element, labelHint?: string) => {
    if (results.length >= 6) return
    const clickable = findClickableElement(el)
    const r = clickable.getBoundingClientRect()
    if (r.width <= 0 || r.height <= 0) return
    const sel = buildSelector(clickable, false)
    if (!sel || seen.has(sel)) return
    seen.add(sel)
    const lbl = (labelHint || cleanElementText(clickable) || clickable.getAttribute('title') || clickable.getAttribute('aria-label') || '下一页').slice(0, 30)
    results.push({ label: lbl, selector: sel })
  }

  // Known pagination class selectors
  const knownSelectors = [
    '.ant-pagination-next',
    '.el-pagination .btn-next',
    'a.pn-next',
    'button.next',
    'a[rel="next"]',
    '[aria-label*="Next" i]',
    '[aria-label*="下一页"]',
    '[title*="下一页"]',
  ]
  for (const sel of knownSelectors) {
    try {
      const found = document.querySelectorAll(sel)
      for (const el of Array.from(found).slice(0, 2)) add(el)
    } catch {
      // ignore
    }
  }

  // Text match fallback
  const clickables = document.querySelectorAll('a, button, li, span[role="button"], div[role="button"]')
  for (const el of Array.from(clickables)) {
    if (results.length >= 6) break
    const txt = cleanElementText(el)
    if (!txt || txt.length > 16) continue
    if (/^(下一页|下页|next|next\s*page|›|»|>\s*)$/i.test(txt)) {
      add(el, txt)
    }
  }
  return results
}

function detectGenericListRowFields(
  rowEl: Element,
): Array<{ name: string; selector: string; extractType: ScrapeExtractType }> {
  const fields: Array<{ name: string; selector: string; extractType: ScrapeExtractType }> = []
  const seenSel = new Set<string>()
  const seenText = new Set<string>()

  const add = (name: string, el: Element, extractType: ScrapeExtractType) => {
    const rel = buildRelativeSelector(rowEl, el)
    const key = `${extractType}:${rel}`
    if (!rel || seenSel.has(key)) return
    seenSel.add(key)
    fields.push({ name, selector: rel, extractType })
  }

  // Collect visible leaf-like text blocks inside the row (e.g. OA title, author, date, source)
  const candidates = Array.from(rowEl.querySelectorAll('a, span, div, p, td, li, strong, em')).filter((el) => {
    const r = el.getBoundingClientRect()
    if (r.width < 12 || r.height < 10) return false
    const txt = cleanElementText(el)
    if (!txt || txt.length > 160) return false
    // Prefer leaf elements or elements whose text isn't just duplicating a single child
    const childTexts = Array.from(el.children)
      .map((c) => cleanElementText(c))
      .filter(Boolean)
    if (childTexts.length === 1 && childTexts[0] === txt) return false
    if (childTexts.length >= 2) return false
    return true
  })

  let textIdx = 0
  for (const el of candidates) {
    if (fields.length >= 6) break
    const txt = cleanElementText(el)
    if (!txt || seenText.has(txt)) continue
    seenText.add(txt)
    let name = ''
    if (/\d{4}[-/年]\d{1,2}[-/月]\d{1,2}/.test(txt)) {
      name = '时间'
    } else if (textIdx === 0 && txt.length >= 5) {
      name = '标题'
    } else if (/^[\u4e00-\u9fa5]{2,4}$/.test(txt)) {
      name = fields.some((f) => f.name === '发起人') ? `字段${textIdx + 1}` : '发起人'
    } else if (/系统|平台|OA|中心|部门/.test(txt)) {
      name = fields.some((f) => f.name === '来源系统') ? `字段${textIdx + 1}` : '来源系统'
    } else {
      name = `字段${textIdx + 1}`
    }
    if (fields.some((f) => f.name === name)) {
      name = `${name}${textIdx + 1}`
    }
    textIdx++
    add(name, el, 'text')
  }

  // Only include a link column if there is a REAL http/https <a href> inside the row!
  const realLink = Array.from(rowEl.querySelectorAll('a[href]')).find((a) => {
    const href = normalizeWebUrl(a.getAttribute('href') || '', window.location.href)
    return /^https?:\/\//i.test(href)
  })
  if (realLink) {
    add('详情链接', realLink, 'href')
  }
  return fields
}

function rowHasRealHttpLink(row: Element): boolean {
  const anchors = Array.from(row.querySelectorAll('a[href]'))
  if (row.tagName.toLowerCase() === 'a' && row.getAttribute('href')) {
    anchors.unshift(row)
  }
  return anchors.some((a) => {
    const raw = (a.getAttribute('href') || '').trim()
    if (!raw || raw.startsWith('#') || /^javascript:/i.test(raw)) return false
    const resolved = normalizeWebUrl(raw, window.location.href)
    return /^https?:\/\//i.test(resolved)
  })
}

function sniffCurrentPage(): PageSniffResult {
  const candidates: PageSniffCandidate[] = []
  const seenSelectors = new Set<string>()

  const addCandidate = (
    kind: PageSniffCandidate['kind'],
    label: string,
    rowEl: Element,
    fields: Array<{ name: string; selector: string; extractType: ScrapeExtractType }>,
  ) => {
    const itemSelector = buildSelector(rowEl, true)
    if (!itemSelector || seenSelectors.has(itemSelector)) return
    const matched = queryDeep(itemSelector)
    if (matched.length < 2) return
    seenSelectors.add(itemSelector)
    const hasRealLinks = matched.slice(0, 5).some(rowHasRealHttpLink)
    const enrichedFields = fields
      .map((f) => ({
        ...f,
        sample: extractFieldValue(matched[0], {
          id: 'tmp',
          name: f.name,
          selector: f.selector,
          extractType: f.extractType,
        }).slice(0, 60),
      }))
      .filter((f) => !(f.extractType === 'href' && !f.sample))
    candidates.push({
      kind,
      label,
      itemSelector,
      matchedCount: matched.length,
      hasRealLinks,
      sampleText: cleanElementText(matched[0]).slice(0, 120),
      fields: enrichedFields,
    })
  }

  // 1. Scan tables (standard HTML tables, Ant Design, Element UI, ARIA grid)
  const tableRowProbes = [
    'tbody tr',
    '.ant-table-tbody > tr.ant-table-row',
    '.el-table__body tbody > tr',
    '[role="rowgroup"] [role="row"]',
  ]
  for (const probe of tableRowProbes) {
    const rows = Array.from(document.querySelectorAll(probe)).filter((el) => {
      const r = el.getBoundingClientRect()
      return r.width > 120 && r.height > 14 && cleanElementText(el).length > 3
    })
    if (rows.length >= 2) {
      const sampleRow = rows[0]
      const fields = detectTableRowFields(sampleRow)
      addCandidate(
        'table',
        `表格数据（${rows.length} 行 · ${fields.length || 1} 列）`,
        sampleRow,
        fields.length > 0 ? fields : [{ name: '内容', selector: '', extractType: 'text' }],
      )
    }
  }

  // 2. Scan repeating product cards & list items across page containers
  const containers = document.querySelectorAll('ul, ol, div, section, main')
  let scanned = 0
  for (const parent of Array.from(containers)) {
    if (scanned > 280 || candidates.length >= 8) break
    const children = Array.from(parent.children)
    if (children.length < 3 || children.length > 300) continue
    scanned++
    // Group children by tagName + first stable class
    const groups = new Map<string, Element[]>()
    for (const ch of children) {
      const r = ch.getBoundingClientRect()
      if (r.width < 80 || r.height < 28) continue
      const cls = stableClasses(ch)[0] || ''
      const sig = `${ch.tagName}:${cls}`
      const arr = groups.get(sig) || []
      arr.push(ch)
      groups.set(sig, arr)
    }
    for (const [, grp] of groups.entries()) {
      if (grp.length < 3) continue
      const sample = grp[0]
      const txt = cleanElementText(sample)
      if (txt.length < 10) continue
      const cardFields = detectProductCardFields(sample)
      const hasPrice = /¥|￥|\$|价格|元|折/.test(txt) || cardFields.some((f) => f.extractType === 'price')
      const kind: PageSniffCandidate['kind'] = hasPrice ? 'ecommerce_grid' : 'list'
      const genericFields = cardFields.length <= 1 ? detectGenericListRowFields(sample) : []
      const fields =
        cardFields.length > 1
          ? cardFields
          : genericFields.length > 0
            ? genericFields
            : cardFields.length > 0
              ? cardFields
              : [{ name: '标题', selector: '', extractType: 'text' as ScrapeExtractType }]
      addCandidate(
        kind,
        hasPrice
          ? `商品卡片流（${grp.length} 项 · ${fields.length} 字段）`
          : `重复列表项（${grp.length} 项 · ${fields.length} 字段）`,
        sample,
        fields,
      )
    }
  }

  // Sort candidates: richest multi-field tables & ecommerce grids first
  candidates.sort((a, b) => {
    const score = (c: PageSniffCandidate) =>
      c.fields.length * 18 + Math.min(c.matchedCount, 40) * 2 + (c.kind === 'ecommerce_grid' ? 25 : c.kind === 'table' ? 20 : 0)
    return score(b) - score(a)
  })

  return {
    pageUrl: window.location.href,
    pageTitle: document.title || window.location.href,
    candidates: candidates.slice(0, 6),
    nextPageCandidates: sniffNextPageCandidates(),
    recordedApis: recordedApiCalls.slice(0, 10),
    domOutline: buildCompactDomOutline(),
  }
}

const INSPECT_HOST_ID = 'astrorder-web-sentinel-inspect-host'
let inspectCleanup: (() => void) | null = null
let inspectAutoClearTimer: number | null = null

function clearInspectHighlight() {
  if (inspectAutoClearTimer) {
    window.clearTimeout(inspectAutoClearTimer)
    inspectAutoClearTimer = null
  }
  if (inspectCleanup) {
    inspectCleanup()
    inspectCleanup = null
  }
  const existing = document.getElementById(INSPECT_HOST_ID)
  if (existing) existing.remove()
}

function isElementVisiblyLaidOut(el: Element): boolean {
  const r = el.getBoundingClientRect()
  if (r.width <= 0.5 || r.height <= 0.5) return false
  try {
    const cs = window.getComputedStyle(el)
    if (cs.display === 'none' || cs.visibility === 'hidden' || cs.opacity === '0') return false
  } catch {
    // ignore
  }
  return true
}

function inspectSelectorOnPage(opts: {
  clear?: boolean
  mode?: 'rows' | 'column' | 'single'
  rowSelector?: string
  selector?: string
  label?: string
  extractType?: ScrapeExtractType
  scrollIntoView?: boolean
}): { ok: boolean; matchedCount: number; rowCount: number; samples: string[]; error?: string } {
  clearInspectHighlight()
  if (opts.clear) {
    return { ok: true, matchedCount: 0, rowCount: 0, samples: [] }
  }

  // Clear any lingering initial AI green preview so it never obscures live orange inspection
  const oldPreview = document.getElementById(PREVIEW_HOST_ID)
  if (oldPreview) oldPreview.remove()
  if (previewTimer) {
    window.clearTimeout(previewTimer)
    previewTimer = null
  }

  const mode = opts.mode || 'single'
  const rowSel = (opts.rowSelector || '').trim()
  const sel = (opts.selector || '').trim()
  const label = (opts.label || '').trim()

  let rawParentRows: Element[] = []
  let rawTargets: Element[] = []

  try {
    if (mode === 'rows') {
      if (sel) {
        rawTargets = queryDeep(sel)
        rawParentRows = rawTargets
      }
    } else if (mode === 'column' && rowSel) {
      rawParentRows = queryDeep(rowSel)
      const visRows = rawParentRows.filter(isElementVisiblyLaidOut)
      const activeRows = visRows.length > 0 ? visRows : rawParentRows
      rawParentRows = activeRows
      for (const r of activeRows) {
        const hit = sel ? r.querySelector(sel) : r
        if (hit) rawTargets.push(hit)
      }
    } else if (sel) {
      rawTargets = queryDeep(sel)
    }
  } catch (err) {
    return {
      ok: false,
      matchedCount: 0,
      rowCount: rawParentRows.length,
      samples: [],
      error: err instanceof Error ? err.message : 'CSS 选择器语法无效',
    }
  }

  const visParentRows = rawParentRows.filter(isElementVisiblyLaidOut)
  const parentRows = visParentRows.length > 0 ? visParentRows : rawParentRows
  const visTargets = rawTargets.filter(isElementVisiblyLaidOut)
  const targets = visTargets.length > 0 ? visTargets : rawTargets

  const samples = targets
    .slice(0, 3)
    .map((el) =>
      extractFieldValue(el, {
        id: 'insp',
        name: label || '预览',
        selector: '',
        extractType: opts.extractType || 'text',
      }).slice(0, 56),
    )
    .filter(Boolean)

  if (targets.length === 0 && parentRows.length === 0) {
    return { ok: true, matchedCount: 0, rowCount: 0, samples: [] }
  }

  // Smoothly reveal the first matched element when focused/clicked and outside viewport
  const firstVis = targets[0] || parentRows[0]
  if (firstVis && opts.scrollIntoView !== false) {
    const r = firstVis.getBoundingClientRect()
    if (r.bottom < 0 || r.top > window.innerHeight) {
      try {
        firstVis.scrollIntoView({ behavior: 'smooth', block: 'center' })
      } catch {
        // ignore
      }
    }
  }

  const host = document.createElement('div')
  host.id = INSPECT_HOST_ID
  host.style.cssText = 'position:fixed;inset:0;z-index:2147483647;pointer-events:none;'
  const shadow = host.attachShadow({ mode: 'open' })
  document.documentElement.appendChild(host)

  const renderBoxes = () => {
    shadow.textContent = ''
    // In column mode, softly outline parent rows so user sees row context
    if (mode === 'column' && parentRows.length > 0) {
      for (const rEl of parentRows.slice(0, 30)) {
        const r = rEl.getBoundingClientRect()
        if (r.width <= 0.5 || r.height <= 0.5) continue
        const rb = document.createElement('div')
        rb.style.cssText = `
          position:fixed;left:${r.left}px;top:${r.top}px;width:${r.width}px;height:${r.height}px;
          border:1px dashed rgba(59,111,216,0.45);background:rgba(59,111,216,0.04);border-radius:5px;box-sizing:border-box;
        `
        shadow.appendChild(rb)
      }
    }

    const color = mode === 'rows' ? '#2F8F6B' : '#E86228'
    const bg = mode === 'rows' ? 'rgba(47,143,107,0.16)' : 'rgba(232,98,40,0.22)'
    const halo = mode === 'rows' ? 'rgba(47,143,107,0.32)' : 'rgba(232,98,40,0.38)'

    let renderedCount = 0
    for (const el of targets.slice(0, 30)) {
      const r = el.getBoundingClientRect()
      if (r.width <= 0.5 || r.height <= 0.5) continue
      const box = document.createElement('div')
      box.style.cssText = `
        position:fixed;left:${r.left}px;top:${r.top}px;width:${r.width}px;height:${r.height}px;
        border:2px solid ${color};background:${bg};border-radius:6px;box-sizing:border-box;
        box-shadow:0 0 0 2px ${halo};
      `
      if (renderedCount === 0) {
        const tag = document.createElement('div')
        tag.textContent = `${label || (mode === 'rows' ? '列表行' : '匹配元素')} · 命中 ${targets.length}${mode === 'column' ? `/${parentRows.length}` : ''} 项`
        const placeBelow = r.top < 26
        tag.style.cssText = `
          position:absolute;${placeBelow ? 'top:calc(100% + 4px);' : 'top:-22px;'}left:0;background:${color};color:#fff;
          font:600 11px/18px -apple-system,BlinkMacSystemFont,"Segoe UI",sans-serif;
          padding:1px 8px;border-radius:6px;white-space:nowrap;
          box-shadow:0 2px 8px rgba(0,0,0,0.25);
        `
        box.appendChild(tag)
      }
      shadow.appendChild(box)
      renderedCount++
    }
  }

  let raf = 0
  const onMove = () => {
    if (raf) return
    raf = requestAnimationFrame(() => {
      raf = 0
      renderBoxes()
    })
  }
  renderBoxes()
  window.addEventListener('scroll', onMove, true)
  window.addEventListener('resize', onMove)
  inspectCleanup = () => {
    if (raf) cancelAnimationFrame(raf)
    window.removeEventListener('scroll', onMove, true)
    window.removeEventListener('resize', onMove)
    host.remove()
  }
  inspectAutoClearTimer = window.setTimeout(() => clearInspectHighlight(), 25000)

  return {
    ok: true,
    matchedCount: targets.length,
    rowCount: parentRows.length,
    samples,
  }
}

let previewTimer: number | null = null
function previewHighlightSelectors(itemSelector: string, nextSelector?: string, message?: string) {
  const old = document.getElementById(PREVIEW_HOST_ID)
  if (old) old.remove()
  if (previewTimer) window.clearTimeout(previewTimer)

  const host = document.createElement('div')
  host.id = PREVIEW_HOST_ID
  host.style.cssText = 'position:fixed;inset:0;z-index:2147483646;pointer-events:none;'
  const shadow = host.attachShadow({ mode: 'open' })

  const items = itemSelector.trim() ? queryDeep(itemSelector.trim()).slice(0, 18) : []
  for (const el of items) {
    const r = el.getBoundingClientRect()
    if (r.width <= 0 || r.height <= 0) continue
    const box = document.createElement('div')
    box.style.cssText = `
      position:fixed;left:${r.left}px;top:${r.top}px;width:${r.width}px;height:${r.height}px;
      border:2px solid #2F8F6B;background:rgba(47,143,107,0.12);border-radius:6px;box-sizing:border-box;
    `
    shadow.appendChild(box)
  }

  if (nextSelector?.trim()) {
    const nextEl = queryDeep(nextSelector.trim())[0]
    if (nextEl) {
      const r = nextEl.getBoundingClientRect()
      if (r.width > 0 && r.height > 0) {
        const box = document.createElement('div')
        box.style.cssText = `
          position:fixed;left:${r.left}px;top:${r.top}px;width:${r.width}px;height:${r.height}px;
          border:2.5px solid #E86228;background:rgba(232,98,40,0.18);border-radius:6px;box-sizing:border-box;
        `
        shadow.appendChild(box)
      }
    }
  }

  document.documentElement.appendChild(host)
  if (message) {
    showToast(message)
  } else if (items.length > 0) {
    showToast(`AI 已自动高亮预览 ${items.length} 条目标项${nextSelector ? '与翻页按钮' : ''}`)
  }

  previewTimer = window.setTimeout(() => {
    host.remove()
    previewTimer = null
  }, 4500)
}

const netActivityTracker = createNetActivityTracker()

let netHookBridgePort: MessagePort | null = null
let netCaptureSessionActive = false

function shouldEnableNetBodyCapture(): boolean {
  return netCaptureSessionActive || activeRules.some((r) => r.captureMode === 'xhr')
}

function getOwnSafeOrigin(): string | null {
  try {
    const origin = window.location?.origin
    if (!origin || origin === 'null') return null
    return origin
  } catch {
    return null
  }
}

function syncNetworkHookCaptureState() {
  const port = ensureNetworkHookBridge()
  if (!port) return
  try {
    port.postMessage({
      __astrorderSentinelBridgeConfig: 1,
      captureBodies: shouldEnableNetBodyCapture(),
    })
  } catch {
    // ignore closed port
  }
}

function ensureNetworkHookBridge(): MessagePort | null {
  if (netHookBridgePort) return netHookBridgePort
  const targetOrigin = getOwnSafeOrigin()
  if (!targetOrigin || typeof MessageChannel === 'undefined') return null
  try {
    const channel = new MessageChannel()
    channel.port1.onmessage = (ev: MessageEvent) => {
      handlePrivateBridgeData(ev.data)
    }
    channel.port1.start()
    netHookBridgePort = channel.port1
    window.postMessage(
      {
        __astrorderSentinelBridgeInit: 1,
        captureBodies: shouldEnableNetBodyCapture(),
      },
      targetOrigin,
      [channel.port2],
    )
    return netHookBridgePort
  } catch {
    return null
  }
}

function handlePrivateBridgeData(raw: unknown) {
  const data = raw as Record<string, unknown> | null
  if (!data || typeof data !== 'object') return

  if (data.__astrorderSentinelNetActivity === 1) {
    netActivityTracker.record(data as NetActivityMessage)
    return
  }

  if (data.__astrorderSentinelRouteChange === 1) {
    spaRouteWatcher.notifyPossibleChange()
    return
  }

  if (data.__astrorderSentinelReplayRes === 1 && typeof data.reqId === 'string') {
    const pending = pendingReplayResolvers.get(data.reqId)
    if (pending) {
      window.clearTimeout(pending.timer)
      pendingReplayResolvers.delete(data.reqId)
      pending.resolve({
        ok: Boolean(data.ok),
        status: Number(data.status || 0),
        text: String(data.text || ''),
        error: typeof data.error === 'string' ? data.error : undefined,
      })
    }
    return
  }

  const msg = data as {
    __astrorderSentinelNet?: number
    url?: string
    method?: string
    requestHeaders?: Record<string, string>
    requestBody?: string
    status?: number
    bodyText?: string
  }
  if (msg.__astrorderSentinelNet !== 1 || !msg.url) return

  // Record sanitized JSON API calls, interactive XHR picker entries & raw XHR replay blueprints
  const recordedXhr = recordRawXhrRequest({
    url: msg.url,
    method: msg.method,
    requestHeaders: msg.requestHeaders,
    requestBody: msg.requestBody,
  })
  recordCapturedXhrEntry({
    url: msg.url,
    method: msg.method,
    requestHeaders: msg.requestHeaders,
    requestBody: msg.requestBody,
    status: msg.status,
    bodyText: msg.bodyText,
  })
  recordApiTraffic({
    url: msg.url,
    method: msg.method,
    requestHeaders: msg.requestHeaders,
    requestBody: msg.requestBody,
    status: msg.status,
    bodyText: msg.bodyText,
  })

  const xhrRules = activeRules.filter((r) => r.captureMode === 'xhr')
  if (xhrRules.length === 0) return

  for (const rule of xhrRules) {
    if (!matchesUrlPattern(msg.url, rule.xhrUrlPattern)) continue
    if (rule.xhrMethod && rule.xhrMethod !== 'ANY' && rule.xhrMethod !== msg.method) continue

    recentRuleXhrRequests.set(rule.id, recordedXhr)

    if (msg.status === 401 || msg.status === 403) {
      const authSnap: CapturedSnapshot = {
        ruleId: rule.id,
        source: 'xhr',
        pageUrl: window.location.href,
        pageTitle: document.title || window.location.href,
        text: `接口返回 HTTP ${msg.status}`,
        items: [],
        fields: { api_url: msg.url, status: String(msg.status) },
        matchedCount: 0,
        xhrRequest: recordedXhr,
        authExpired: true,
        authReason: `监听接口 ${msg.url} 返回 HTTP ${msg.status}，登录态可能已失效`,
      }
      void chrome.runtime.sendMessage({ type: 'SENTINEL_SNAPSHOT', payload: authSnap }).catch(() => {})
      continue
    }

    if (!msg.bodyText) continue
    try {
      const parsed: unknown = JSON.parse(msg.bodyText)
      const extracted = extractJsonPath(parsed, rule.xhrJsonPath)
      const normalized = normalizeXhrValue(extracted, rule.xhrItemField)
      const itemRecords = extractXhrItemRecords(extracted, rule.xhrItemField, window.location.href)
      const snap: CapturedSnapshot = {
        ruleId: rule.id,
        source: 'xhr',
        pageUrl: window.location.href,
        pageTitle: document.title || window.location.href,
        text: normalized.text,
        items: normalized.items,
        ...(itemRecords.length > 0 ? { itemRecords } : {}),
        fields: { api_url: msg.url },
        matchedCount: normalized.items.length || (normalized.text ? 1 : 0),
        xhrRequest: recordedXhr,
      }
      void chrome.runtime.sendMessage({ type: 'SENTINEL_SNAPSHOT', payload: snap }).catch(() => {})
    } catch {
      // Ignore non-JSON payloads
    }
  }
}

// Listen only for pre-bridge same-window/same-origin activity ticks; all sensitive bodies & replays
// traverse the private MessageChannel port established in ensureNetworkHookBridge().
const handleWindowMessage = (event: MessageEvent) => {
  if (event.source !== window) return
  const expectedOrigin = getOwnSafeOrigin()
  if (!expectedOrigin || event.origin !== expectedOrigin) return
  const data = event.data as Record<string, unknown> | null
  if (!data || typeof data !== 'object') return

  if (data.__astrorderSentinelNetActivity === 1) {
    netActivityTracker.record(data as NetActivityMessage)
    return
  }

  if (data.__astrorderSentinelRouteChange === 1) {
    spaRouteWatcher.notifyPossibleChange()
  }
}
window.addEventListener('message', handleWindowMessage)

// ============================================================================
// Two-Stage Detail Drill-Down: Smart Body Extractor + OA Modal/Row Click Engine
// ============================================================================

function findVisibleDialogs(extraDoc?: Document | null, explicitSelector?: string): Element[] {
  return findVisibleOverlayContainers(extraDoc, explicitSelector)
}

function extractSmartDetailFromDocument(doc: Document, scopeEl?: Element | null): string {
  const root =
    scopeEl ||
    doc.querySelector(
      'main, article, [role="main"], .ant-drawer-body, .ant-modal-body, .el-drawer__body, .el-dialog__body, .detail, .p-parameter, .product-intro, #detail',
    ) ||
    doc.body
  if (!root) return ''

  const lines: string[] = []
  const seen = new Set<string>()
  const push = (text: string) => {
    const clean = text.replace(/\s+/g, ' ').trim()
    if (!clean || clean.length < 2 || seen.has(clean)) return
    seen.add(clean)
    lines.push(clean)
  }

  for (const item of Array.from(
    root.querySelectorAll('.ant-descriptions-item, .el-descriptions__cell, .form-item, .ant-form-item, .el-form-item'),
  ).slice(0, 60)) {
    const lbl = item.querySelector(
      '.ant-descriptions-item-label, .el-descriptions__label, .ant-form-item-label, .el-form-item__label, label',
    )
    const val = item.querySelector(
      '.ant-descriptions-item-content, .el-descriptions__content, .ant-form-item-control, .el-form-item__content',
    )
    const k = cleanElementText(lbl)
    const v = cleanElementText(val)
    if (k && v && k !== v) push(`${k.replace(/[:：]+$/, '')}：${v}`)
  }

  for (const tr of Array.from(root.querySelectorAll('tr')).slice(0, 80)) {
    const cells = Array.from(tr.querySelectorAll('th, td'))
      .map((c) => cleanElementText(c))
      .filter(Boolean)
    if (cells.length >= 2 && cells.length <= 6) {
      push(cells.join('：'))
    }
  }

  for (const dl of Array.from(root.querySelectorAll('dl')).slice(0, 30)) {
    const dts = Array.from(dl.querySelectorAll('dt'))
    const dds = Array.from(dl.querySelectorAll('dd'))
    for (let i = 0; i < Math.min(dts.length, dds.length); i++) {
      const k = cleanElementText(dts[i])
      const v = cleanElementText(dds[i])
      if (k && v) push(`${k.replace(/[:：]+$/, '')}：${v}`)
    }
  }

  const clone = root.cloneNode(true) as HTMLElement
  for (const noise of Array.from(
    clone.querySelectorAll(
      'script, style, noscript, svg, nav, header, footer, [aria-hidden="true"], #astrorder-web-sentinel-picker-host, #astrorder-web-sentinel-toast-host',
    ),
  )) {
    noise.remove()
  }
  const rawLines = (clone.innerText || clone.textContent || '')
    .split(/\r?\n/)
    .map((s) => s.replace(/\s+/g, ' ').trim())
    .filter((s) => s.length >= 3)
  for (const line of rawLines) {
    if (lines.join('\n').length >= 2300) break
    push(line)
  }

  return lines.join('\n').slice(0, 2400)
}

function extractSmartDetailFromScope(scopeEl?: Element | null): string {
  const topText = extractSmartDetailFromDocument(scopeEl?.ownerDocument || document, scopeEl)
  if (scopeEl || topText.length >= 120) return topText

  // Same-origin iframe fallback (very common in OA detail forms where form body lives in an iframe)
  const parts: string[] = topText ? [topText] : []
  const walkFrames = (doc: Document, depth: number) => {
    if (depth > 2) return
    for (const frame of Array.from(doc.querySelectorAll('iframe'))) {
      try {
        const subDoc = frame.contentDocument
        if (!subDoc) continue
        const subText = extractSmartDetailFromDocument(subDoc, null)
        if (subText && subText.length >= 20) {
          parts.push(subText)
        }
        walkFrames(subDoc, depth + 1)
      } catch {
        // Cross-origin iframe; handled by service worker allFrames scan
      }
    }
  }
  walkFrames(document, 1)
  return parts.join('\n').slice(0, 2400)
}

function extractListCompositeField(field: ScrapeField, scopeEl?: Element | null): string {
  const rowSel = (field.selector || '').trim()
  if (!rowSel) return ''
  const scopedRows = scopeEl ? queryDeep(rowSel, scopeEl) : []
  const rawRows = scopedRows.length > 0 ? scopedRows : queryDeepWithFrames(rowSel)
  const limit = Math.max(1, Math.min(100, field.maxItems || 30))
  const rows = rawRows.slice(0, limit)
  if (rows.length === 0) return ''

  const subFields = Array.isArray(field.subFields) ? field.subFields : []
  if (subFields.length === 0) {
    return formatCompositeListRows(
      rows.map((row) => [cleanElementText(row)]),
      ' ',
      limit,
    )
  }

  const matrix = rows.map((row) =>
    subFields.map((sf) => {
      const subSel = (sf.selector || '').trim()
      const subTarget = subSel ? queryDeep(subSel, row)[0] || row.querySelector(subSel) : row
      if (!subTarget) return ''
      if (sf.extractType === 'href') {
        const a =
          subTarget.tagName.toLowerCase() === 'a'
            ? subTarget
            : subTarget.querySelector('a') || subTarget.closest('a')
        const raw = a?.getAttribute('href') || subTarget.getAttribute('data-href') || ''
        return normalizeWebUrl(raw, subTarget.ownerDocument?.URL || window.location.href)
      }
      if (sf.extractType === 'attr') {
        const attr = (sf.attrName || '').trim()
        return attr ? (subTarget.getAttribute(attr) || '').trim() : cleanElementText(subTarget)
      }
      return cleanElementText(subTarget)
    }),
  )
  return formatCompositeListRows(matrix, field.joiner || ' · ', limit)
}

function extractDetailFieldsNow(
  fields: ScrapeField[],
  autoExtractBody: boolean,
  scopeEl?: Element | null,
): Record<string, string> {
  const values: Record<string, string> = {}
  const searchRoot = scopeEl || document
  for (const f of fields || []) {
    const name = (f.name || '').trim() || f.selector || '详情字段'
    if (f.extractType === 'list') {
      values[name] = extractListCompositeField(f, scopeEl)
      continue
    }
    if (f.extractType === 'table') {
      const subTable = extractStructuredTableFromScope(scopeEl || document.body, f.selector, f.maxItems || 100)
      values[name] = formatSubTableAsCompactText(subTable, f.maxItems || 100)
      continue
    }
    let target: Element | null = null
    if (f.selector?.trim()) {
      const sel = f.selector.trim()
      target =
        (scopeEl ? queryDeep(sel, scopeEl)[0] : null) ||
        queryDeepWithFrames(sel)[0] ||
        null
    } else {
      target = scopeEl || document.body
    }
    if (target) {
      if (!f.extractType || f.extractType === 'text') {
        values[name] = extractBlockPreservingText(target)
      } else {
        values[name] = extractFieldValue(target, { ...f, selector: '' })
      }
    }
  }
  if (autoExtractBody || !fields || fields.length === 0) {
    const body = extractSmartDetailFromScope(scopeEl || (searchRoot instanceof Element ? searchRoot : null))
    if (body) values['详情正文'] = body
  }
  return values
}

function countPopulatedConfiguredFields(
  values: Record<string, string>,
  fields: ScrapeField[],
): { populated: number; total: number; charLen: number } {
  const configured = (fields || []).filter((f) => Boolean(f.selector?.trim()))
  let populated = 0
  let charLen = 0
  for (const f of configured) {
    const name = (f.name || '').trim() || f.selector || '详情字段'
    const val = (values[name] || '').trim()
    if (val) {
      populated++
      charLen += val.length
    }
  }
  return { populated, total: configured.length, charLen }
}

async function waitForDetailFieldsReady(
  fields: ScrapeField[],
  autoExtractBody: boolean,
  scopeEl?: Element | null,
  waitForFieldsMs = 0,
): Promise<Record<string, string>> {
  let values = extractDetailFieldsNow(fields, autoExtractBody, scopeEl)
  const maxWait = Math.max(0, Math.min(15_000, waitForFieldsMs || 0))
  if (maxWait <= 0) {
    return values
  }

  const hasListField = (fields || []).some((f) => f.extractType === 'list' && Boolean(f.selector?.trim()))
  const isAllReady = (st: { populated: number; total: number }, bLen: number) =>
    st.total === 0 ? !autoExtractBody || bLen >= 40 : st.populated >= st.total && (!autoExtractBody || bLen >= 40)

  let stats = countPopulatedConfiguredFields(values, fields)
  let bodyLen = (values['详情正文'] || '').trim().length
  if (isAllReady(stats, bodyLen)) {
    if (hasListField) {
      await new Promise((r) => setTimeout(r, 200))
      values = extractDetailFieldsNow(fields, autoExtractBody, scopeEl)
    }
    return values
  }

  // Event-driven MutationObserver wait (immune to Chrome background-tab 1000ms timer clamping!)
  // with a short stability debounce once fields populate.
  return await new Promise<Record<string, string>>((resolve) => {
    const startedAt = Date.now()
    let lastGrowthAt = startedAt
    let bestPopulated = stats.populated
    let bestCharLen = stats.charLen
    let bestBodyLen = bodyLen
    let settled = false
    let pendingCheck = false
    let settleTimer: ReturnType<typeof setTimeout> | null = null
    let partialTimer: ReturnType<typeof setTimeout> | null = null
    let pollTimer: ReturnType<typeof setInterval> | null = null
    let maxTimer: ReturnType<typeof setTimeout> | null = null
    const observers: MutationObserver[] = []

    const finish = (finalValues?: Record<string, string>) => {
      if (settled) return
      settled = true
      if (settleTimer !== null) clearTimeout(settleTimer)
      if (partialTimer !== null) clearTimeout(partialTimer)
      if (pollTimer !== null) clearInterval(pollTimer)
      if (maxTimer !== null) clearTimeout(maxTimer)
      for (const obs of observers) {
        try {
          obs.disconnect()
        } catch {
          // ignore
        }
      }
      resolve(finalValues || extractDetailFieldsNow(fields, autoExtractBody, scopeEl))
    }

    const schedulePartialFinish = () => {
      if (settled) return
      if (partialTimer !== null) clearTimeout(partialTimer)
      // Once at least one configured field is populated and the document finished loading,
      // accept a partial set (e.g. an optional blank field on this ticket) after 1.4s of DOM quiet.
      const quietWaitMs = 1400
      const delay = Math.max(0, quietWaitMs - (Date.now() - lastGrowthAt))
      partialTimer = setTimeout(() => {
        if (settled) return
        const latest = extractDetailFieldsNow(fields, autoExtractBody, scopeEl)
        const latestStats = countPopulatedConfiguredFields(latest, fields)
        if (latestStats.populated > 0 && document.readyState === 'complete' && Date.now() - lastGrowthAt >= quietWaitMs - 50) {
          finish(latest)
        }
      }, delay)
    }

    const evaluate = () => {
      if (settled) return
      values = extractDetailFieldsNow(fields, autoExtractBody, scopeEl)
      stats = countPopulatedConfiguredFields(values, fields)
      bodyLen = (values['详情正文'] || '').trim().length

      const grew =
        stats.populated > bestPopulated ||
        stats.charLen > bestCharLen ||
        (stats.total === 0 && bodyLen > bestBodyLen)
      if (grew) {
        bestPopulated = Math.max(bestPopulated, stats.populated)
        bestCharLen = Math.max(bestCharLen, stats.charLen)
        bestBodyLen = Math.max(bestBodyLen, bodyLen)
        lastGrowthAt = Date.now()
      }

      if (isAllReady(stats, bodyLen)) {
        if (!hasListField) {
          finish(values)
          return
        }
        if (settleTimer === null) {
          settleTimer = setTimeout(() => finish(), 200)
        }
        return
      }

      if (stats.populated > 0 && document.readyState === 'complete') {
        schedulePartialFinish()
      }
    }

    const scheduleEvaluate = () => {
      if (settled || pendingCheck) return
      pendingCheck = true
      Promise.resolve().then(() => {
        pendingCheck = false
        evaluate()
      })
    }

    const observeTarget = (target: Node | null | undefined) => {
      if (!target) return
      try {
        const obs = new MutationObserver(() => scheduleEvaluate())
        obs.observe(target, { childList: true, subtree: true, characterData: true })
        observers.push(obs)
      } catch {
        // ignore observer errors
      }
    }

    observeTarget(scopeEl || document.body || document.documentElement)
    // Also observe same-origin iframe bodies if already present
    if (!scopeEl) {
      for (const frame of Array.from(document.querySelectorAll('iframe')).slice(0, 4)) {
        try {
          observeTarget(frame.contentDocument?.body)
        } catch {
          // cross-origin iframe
        }
      }
    }

    // Light fallback interval in case fields render inside a newly loaded same-origin iframe
    pollTimer = setInterval(() => evaluate(), 400)
    maxTimer = setTimeout(() => finish(), maxWait)
    evaluate()
  })
}

const MATCH_TEXT_CANDIDATE_SELECTOR =
  'a, [role="link"], [role="button"], button, [class*="title"], [class*="subject"], [class*="name"], span, div, li, tr, td, p'

function normalizeMatchText(raw: string | null | undefined): string {
  return (raw || '').replace(/\s+/g, ' ').trim()
}

function collectSearchRootsWithFrames(
  rootDoc: Document = document,
  depth = 0,
  out: Array<Document | ShadowRoot> = [],
): Array<Document | ShadowRoot> {
  out.push(rootDoc)
  const walkShadows = (root: Document | ShadowRoot) => {
    try {
      const all = root.querySelectorAll('*')
      for (const el of all) {
        if (
          el.id === PICKER_HOST_ID ||
          el.id === TOAST_HOST_ID ||
          el.id === PREVIEW_HOST_ID ||
          el.id === INSPECT_HOST_ID
        ) {
          continue
        }
        if (el.shadowRoot) {
          out.push(el.shadowRoot)
          walkShadows(el.shadowRoot)
        }
      }
    } catch {
      // ignore shadow traversal errors
    }
  }
  walkShadows(rootDoc)
  if (depth < 3) {
    for (const frame of Array.from(rootDoc.querySelectorAll('iframe'))) {
      try {
        const subDoc = frame.contentDocument
        if (subDoc) collectSearchRootsWithFrames(subDoc, depth + 1, out)
      } catch {
        // Cross-origin iframe; handled by service worker allFrames click
      }
    }
  }
  return out
}

function isElementVisibleInOwnDoc(el: Element, allowZeroRect = false): boolean {
  if (
    el.closest(
      `#${PICKER_HOST_ID}, #${TOAST_HOST_ID}, #${PREVIEW_HOST_ID}, #${INSPECT_HOST_ID}`,
    )
  ) {
    return false
  }
  try {
    const view = el.ownerDocument?.defaultView || window
    const cs = view.getComputedStyle(el)
    if (cs.display === 'none' || cs.visibility === 'hidden' || Number(cs.opacity) === 0) return false
  } catch {
    // ignore style lookup errors
  }
  if (!allowZeroRect) {
    const r = el.getBoundingClientRect()
    if (r.width <= 0.5 || r.height <= 0.5) return false
  }
  return true
}

function getDomDepth(el: Element): number {
  let d = 0
  let cur: Element | null = el
  while (cur && d < 64) {
    d++
    cur = cur.parentElement
  }
  return d
}

function isInteractiveCandidate(el: Element): boolean {
  const tag = el.tagName.toLowerCase()
  if (tag === 'a' || tag === 'button') return true
  const role = (el.getAttribute('role') || '').toLowerCase()
  if (role === 'link' || role === 'button') return true
  if (el.hasAttribute('onclick')) return true
  try {
    const view = el.ownerDocument?.defaultView || window
    if (view.getComputedStyle(el).cursor === 'pointer') return true
  } catch {
    // ignore
  }
  return false
}

function findElementBySingleNeedle(
  needle: string,
  roots: Array<Document | ShadowRoot>,
  allowZeroRect = false,
): Element | null {
  const needleNorm = normalizeMatchText(needle)
  if (!needleNorm) return null
  const needleLower = needleNorm.toLowerCase()

  type MatchCandidate = {
    el: Element
    tier: number
    textLen: number
    interactive: boolean
    depth: number
  }
  const candidates: MatchCandidate[] = []
  const seen = new Set<Element>()

  for (const root of roots) {
    let nodes: NodeListOf<Element>
    try {
      nodes = root.querySelectorAll(MATCH_TEXT_CANDIDATE_SELECTOR)
    } catch {
      continue
    }
    for (const el of nodes) {
      if (seen.has(el)) continue
      seen.add(el)
      if (!isElementVisibleInOwnDoc(el, allowZeroRect)) continue

      const titleAttr = normalizeMatchText(
        el.getAttribute('title') || el.getAttribute('data-title') || el.getAttribute('aria-label'),
      )
      const rawText = normalizeMatchText(el.textContent)
      if (!titleAttr && !rawText) continue
      if (rawText.length > 4000 && !titleAttr) continue

      const titleLower = titleAttr.toLowerCase()
      const textLower = rawText.toLowerCase()

      let tier = 0
      if (
        (titleAttr && (titleAttr === needleNorm || titleLower === needleLower)) ||
        (rawText && (rawText === needleNorm || textLower === needleLower))
      ) {
        tier = 1
      } else {
        const strippedText = rawText.replace(/(?:\.\.\.|…)+$/, '').trim()
        const hasEllipsis = strippedText.length !== rawText.length
        const strippedLower = strippedText.toLowerCase()
        const titleContains = Boolean(titleAttr && titleLower.includes(needleLower))
        const textContains = Boolean(rawText && textLower.includes(needleLower))
        // Only treat truncated display text ending with "..." / "…" as a prefix match,
        // and never override a contradicting full title attribute.
        const ellipsisPrefixMatch =
          hasEllipsis &&
          strippedText.length >= 12 &&
          (needleNorm.startsWith(strippedText) || needleLower.startsWith(strippedLower)) &&
          (!titleLower || titleLower.includes(needleLower) || needleLower.startsWith(titleLower))
        if (titleContains || textContains) {
          tier = 2
        } else if (ellipsisPrefixMatch) {
          tier = 3
        }
      }

      if (tier > 0) {
        candidates.push({
          el,
          tier,
          textLen: rawText.length || titleAttr.length,
          interactive: isInteractiveCandidate(el),
          depth: getDomDepth(el),
        })
      }
    }
  }

  if (candidates.length === 0) return null
  candidates.sort((a, b) => {
    if (a.tier !== b.tier) return a.tier - b.tier
    if (a.textLen !== b.textLen) {
      // Ellipsis prefix matches (tier 3) prefer the longest shared prefix; exact/contains prefer the tightest element.
      return a.tier === 3 ? b.textLen - a.textLen : a.textLen - b.textLen
    }
    if (a.interactive !== b.interactive) return a.interactive ? -1 : 1
    return b.depth - a.depth
  })
  return candidates[0].el
}

function findElementByMatchText(rawMatchText: string): Element | null {
  const full = normalizeMatchText(rawMatchText)
  if (!full) return null
  const roots = collectSearchRootsWithFrames(document)
  const direct = findElementBySingleNeedle(full, roots, false)
  if (direct) return direct

  // Composite XHR item text fallback (e.g. "费用报销单 · 张三" -> try primary title segment "费用报销单")
  if (full.includes(' · ')) {
    const primarySegment = normalizeMatchText(full.split(' · ')[0])
    if (primarySegment.length >= 4 && primarySegment !== full) {
      const segHit = findElementBySingleNeedle(primarySegment, roots, false)
      if (segHit) return segHit
    }
  }

  // Background-throttled tabs can render DOM nodes before layout assigns non-zero rects
  const zeroRectHit = findElementBySingleNeedle(full, roots, true)
  if (zeroRectHit) return zeroRectHit
  if (full.includes(' · ')) {
    const primarySegment = normalizeMatchText(full.split(' · ')[0])
    if (primarySegment.length >= 4 && primarySegment !== full) {
      return findElementBySingleNeedle(primarySegment, roots, true)
    }
  }
  return null
}

async function closeDetailOverlay(dialog: Element | null, closeSelector?: string): Promise<void> {
  const tryClick = (el: Element | null) => {
    if (!el) return false
    try {
      ;(el as HTMLElement).click()
      return true
    } catch {
      try {
        el.dispatchEvent(new MouseEvent('click', { bubbles: true, cancelable: true }))
        return true
      } catch {
        return false
      }
    }
  }
  const btn = findCloseButtonInOverlay(dialog, closeSelector, (sel) => queryDeepWithFrames(sel))
  if (tryClick(btn)) {
    const closed = await waitUntilOverlayClosed(dialog, 1200)
    if (closed) {
      await new Promise((r) => setTimeout(r, 150))
      return
    }
  }
  const doc = dialog?.ownerDocument || document
  try {
    dialog?.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape', code: 'Escape', bubbles: true }))
  } catch {
    // ignore
  }
  doc.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape', code: 'Escape', bubbles: true }))
  await waitUntilOverlayClosed(dialog, 1000)
  await new Promise((r) => setTimeout(r, 160))
}

async function selectDropdownOptionForScrape(
  triggerOrScope: Element,
  targetVal: string,
  labelHint?: string,
): Promise<{ ok: boolean; detail?: string }> {
  let el: Element | null = triggerOrScope
  if (labelHint && (triggerOrScope === document.body || !triggerOrScope)) {
    el = findDropdownElementByLabel(labelHint, document)
  }
  if (!el) {
    return { ok: false, detail: `未找到下拉框${labelHint ? `「${labelHint}」` : ''}` }
  }

  const searchDocs = [el.ownerDocument, ...collectActionDocs(document)].filter(
    (d, i, arr): d is Document => Boolean(d) && arr.indexOf(d) === i,
  )
  return await selectCustomDropdownOption(el, targetVal, {
    searchDocs,
    timeoutMs: 1400,
    setInputValue: (inp, val) => setNativeInputValue(inp, val),
  })
}

async function waitForScrapeNetQuiet(maxWaitMs = 2500): Promise<void> {
  const deadline = Date.now() + Math.max(200, Math.min(8000, maxWaitMs))
  while (Date.now() < deadline) {
    if (netActivityTracker.getInFlightCount() === 0) {
      await new Promise((r) => setTimeout(r, 180))
      if (netActivityTracker.getInFlightCount() === 0) return
    }
    await new Promise((r) => setTimeout(r, 140))
  }
}

async function executeScrapeStepsInPage(
  steps: ScrapeActionStep[],
  params: Record<string, string>,
  scopeEl?: Element | null,
  skipPostWait = false,
) {
  return await runScrapeActionSteps(
    steps,
    params,
    {
      querySelector: (sel, scope) => (scope ? queryDeep(sel, scope) : queryDeepWithFrames(sel)),
      findByText: (text, scope) => {
        if (scope && scope !== document.body && scope !== document.documentElement) {
          const nodes = Array.from(scope.querySelectorAll(MATCH_TEXT_CANDIDATE_SELECTOR))
          const needle = normalizeMatchText(text).toLowerCase()
          let exact: Element | null = null
          let contains: Element | null = null
          let bestLen = Number.POSITIVE_INFINITY
          for (const el of nodes) {
            if (!isElementVisibleInOwnDoc(el, false)) continue
            const raw = normalizeMatchText(el.textContent)
            if (!raw || raw.length > 200) continue
            const low = raw.toLowerCase()
            if (low === needle) {
              if (!exact || exact.contains(el)) exact = el
            } else if (low.includes(needle) && raw.length < bestLen) {
              contains = el
              bestLen = raw.length
            }
          }
          if (exact || contains) return exact || contains
        }
        return findElementByMatchText(text)
      },
      setInputValue: (el, val) => setNativeInputValue(el, val),
      selectDropdownOption: (el, val, labelHint) => selectDropdownOptionForScrape(el, val, labelHint),
      waitForNetworkQuiet: (maxMs) => waitForScrapeNetQuiet(maxMs),
      skipPostWait,
    },
    scopeEl,
  )
}

async function waitForDetailTableReady(
  scopeEl: Element | null,
  config: DetailTableConfig,
  maxWaitMs = 4500,
): Promise<{ columns: string[]; rows: Array<Record<string, string>> }> {
  const deadline = Date.now() + Math.max(800, Math.min(15_000, maxWaitMs))
  let best = extractStructuredTableFromScope(scopeEl, config.tableSelector, config.maxRows || 200)
  let stableCount = 0
  let lastCount = best.rows.length
  while (Date.now() < deadline) {
    if (best.rows.length > 0 && netActivityTracker.getInFlightCount() === 0) {
      if (best.rows.length === lastCount) {
        stableCount++
        if (stableCount >= 2) break
      } else {
        stableCount = 0
        lastCount = best.rows.length
      }
    }
    await new Promise((r) => setTimeout(r, 220))
    const cur = extractStructuredTableFromScope(scopeEl, config.tableSelector, config.maxRows || 200)
    if (cur.rows.length >= best.rows.length) {
      best = cur
    }
  }
  const full = await extractStructuredTableWithScroll(scopeEl, config)
  return { columns: full.columns, rows: full.rows }
}

async function clickRowForDetail(params: {
  itemSelector: string
  rowIndex: number
  matchText?: string
  clickTargetSelector?: string
  clickTargetText?: string
  drawerSelector?: string
  closeModalSelector?: string
  drawerPreSteps?: ScrapeActionStep[]
  detailTable?: DetailTableConfig
  runtimeParams?: Record<string, string>
  fields: ScrapeField[]
  autoExtractBody: boolean
  stayOpen?: boolean
  waitMs: number
  waitForSelectorMs?: number
}): Promise<{
  ok: boolean
  outcome: 'modal' | 'navigated' | 'none'
  newUrl?: string
  values?: Record<string, string>
  tableColumns?: string[]
  tableRows?: Array<Record<string, string>>
  formFields?: SentinelFormField[]
  error?: string
}> {
  const itemSel = (params.itemSelector || '').trim()
  const matchText = normalizeMatchText(params.matchText)

  const locateTarget = (): { el: Element; viaMatchText: boolean } | null => {
    if (itemSel) {
      const rows = queryDeepWithFrames(itemSel)
      const indexedRow =
        params.rowIndex >= 0 && params.rowIndex < rows.length ? rows[params.rowIndex] : undefined
      if (indexedRow) {
        if (!matchText) return { el: indexedRow, viaMatchText: false }
        const rowLower = normalizeMatchText(
          `${indexedRow.getAttribute('title') || ''} ${indexedRow.textContent || ''}`,
        ).toLowerCase()
        const probe = normalizeMatchText(matchText.split(' · ')[0]).toLowerCase()
        if (probe && rowLower.includes(probe.slice(0, Math.min(probe.length, 16)))) {
          return { el: indexedRow, viaMatchText: false }
        }
      }
      if (matchText && rows.length > 0) {
        const probe = normalizeMatchText(matchText.split(' · ')[0]).toLowerCase()
        const matchedRow = rows.find((r) =>
          normalizeMatchText(`${r.getAttribute('title') || ''} ${r.textContent || ''}`)
            .toLowerCase()
            .includes(probe),
        )
        if (matchedRow) return { el: matchedRow, viaMatchText: false }
      }
    }
    if (matchText) {
      const matched = findElementByMatchText(matchText)
      if (matched) return { el: matched, viaMatchText: true }
    }
    return null
  }

  let located = locateTarget()
  const maxLocateWait = Math.max(0, Math.min(10_000, params.waitForSelectorMs || 0))
  if (!located && maxLocateWait > 0) {
    const locateDeadline = Date.now() + maxLocateWait
    while (Date.now() < locateDeadline && !located) {
      await new Promise((r) => setTimeout(r, 250))
      located = locateTarget()
    }
  }

  if (!located) {
    const pagePath = `${window.location.pathname}${window.location.hash}`.slice(0, 64)
    const bodyLen = (document.body?.innerText || '').trim().length
    return {
      ok: false,
      outcome: 'none',
      error: matchText
        ? `未在当前页面找到标题匹配「${matchText.slice(0, 40)}」的列表项 (path=${pagePath}, txt=${bodyLen})`
        : `未找到第 ${params.rowIndex + 1} 行 (path=${pagePath}, txt=${bodyLen})`,
    }
  }

  const matchedDoc = located.el.ownerDocument || document
  const beforeUrl = window.location.href
  const beforeFrameUrl = (() => {
    try {
      return matchedDoc.defaultView?.location?.href || beforeUrl
    } catch {
      return beforeUrl
    }
  })()
  const beforeDialogs = new Set(findVisibleDialogs(matchedDoc, params.drawerSelector))

  let clickEl: Element = located.el
  const clickTargetSel = (params.clickTargetSelector || '').trim()
  const clickTargetTxt = (params.clickTargetText || '').trim()
  if (located.viaMatchText) {
    const rowContainer = located.el.closest('tr, li, [role="row"], [role="listitem"], [class*="item"], [class*="row"]')
    if (clickTargetTxt || clickTargetSel) {
      clickEl = findRowDetailClickTarget(rowContainer || located.el, clickTargetSel, clickTargetTxt)
    } else {
      const clickableAncestor = located.el.closest('a, button, [role="button"], [role="link"], [onclick]')
      if (
        clickableAncestor &&
        clickableAncestor !== matchedDoc.body &&
        clickableAncestor !== matchedDoc.documentElement
      ) {
        clickEl = clickableAncestor
      }
    }
  } else {
    clickEl = findRowDetailClickTarget(located.el, clickTargetSel, clickTargetTxt)
  }

  try {
    clickEl.scrollIntoView({ behavior: 'instant', block: 'center' })
  } catch {
    // ignore
  }
  ;(clickEl as HTMLElement).click()

  const deadline = Date.now() + Math.max(1200, Math.min(9000, params.waitMs || 2400))
  while (Date.now() < deadline) {
    await new Promise((r) => setTimeout(r, 220))
    if (window.location.href !== beforeUrl) {
      return { ok: true, outcome: 'navigated', newUrl: window.location.href }
    }
    try {
      const curFrameUrl = matchedDoc.defaultView?.location?.href || beforeFrameUrl
      if (curFrameUrl !== beforeFrameUrl) {
        return { ok: true, outcome: 'navigated', newUrl: curFrameUrl }
      }
    } catch {
      // ignore
    }
    const nowDialogs = findVisibleDialogs(matchedDoc, params.drawerSelector)
    const newDialog = nowDialogs.find((d) => !beforeDialogs.has(d))
    if (newDialog) {
      if (params.drawerPreSteps && params.drawerPreSteps.length > 0) {
        await executeScrapeStepsInPage(params.drawerPreSteps, params.runtimeParams || {}, newDialog).catch(() => {})
      }
      const modalWait = Math.min(6000, Math.max(1200, params.waitMs || 2600))
      let tableColumns: string[] | undefined
      let tableRows: Array<Record<string, string>> | undefined
      if (params.detailTable?.enabled) {
        const tbl = await waitForDetailTableReady(newDialog, params.detailTable, Math.max(4500, modalWait))
        tableColumns = tbl.columns
        tableRows = tbl.rows
      }
      const shouldExtractScalar =
        params.autoExtractBody || (params.fields && params.fields.length > 0)
      const values = shouldExtractScalar
        ? await waitForDetailFieldsReady(
            params.fields,
            params.autoExtractBody,
            newDialog,
            params.detailTable?.enabled ? 1200 : modalWait,
          )
        : {}
      const formFields = params.detailTable?.enabled
        ? ([] as SentinelFormField[])
        : await discoverInteractiveFormFields(matchedDoc, {
            scopeEl: newDialog,
            allowProbeOpen: true,
          }).catch(() => [] as SentinelFormField[])
      if (!params.stayOpen) {
        await closeDetailOverlay(newDialog, params.closeModalSelector)
      }
      return { ok: true, outcome: 'modal', values, tableColumns, tableRows, formFields }
    }
  }

  if (window.location.href !== beforeUrl) {
    return { ok: true, outcome: 'navigated', newUrl: window.location.href }
  }
  return { ok: true, outcome: 'none' }
}

// ============================================================================
// Safe Remote Action Executor (Auth Check + Pre-Flight Verification + Execution)
// ============================================================================

function queryDeepWithFrames(selector: string, rootDoc: Document = document, depth = 0): Element[] {
  const direct = queryDeep(selector, rootDoc)
  if ((direct.length > 0 && direct.some((el) => isElementVisibleForAction(el))) || depth >= 3) {
    return direct
  }
  const combined: Element[] = [...direct]
  const iframes = Array.from(rootDoc.querySelectorAll('iframe'))
  for (const frame of iframes) {
    try {
      const subDoc = frame.contentDocument
      if (!subDoc) continue
      const found = queryDeepWithFrames(selector, subDoc, depth + 1)
      if (found.length > 0) {
        combined.push(...found)
        if (found.some((el) => isElementVisibleForAction(el))) {
          return combined
        }
      }
    } catch {
      // Cross-origin iframe; ignore safely
    }
  }
  return combined
}

function setNativeInputValue(el: Element, value: string): boolean {
  const view = el.ownerDocument?.defaultView || window
  const htmlEl = el as HTMLElement
  try {
    htmlEl.focus()
  } catch {
    // ignore focus issues
  }

  const tag = el.tagName.toLowerCase()
  if (tag === 'textarea') {
    const desc = Object.getOwnPropertyDescriptor(view.HTMLTextAreaElement.prototype, 'value')
    if (desc?.set) desc.set.call(el, value)
    else (el as HTMLTextAreaElement).value = value
  } else if (tag === 'input') {
    const desc = Object.getOwnPropertyDescriptor(view.HTMLInputElement.prototype, 'value')
    if (desc?.set) desc.set.call(el, value)
    else (el as HTMLInputElement).value = value
  } else if (tag === 'select') {
    const desc = Object.getOwnPropertyDescriptor(view.HTMLSelectElement.prototype, 'value')
    if (desc?.set) desc.set.call(el, value)
    else (el as HTMLSelectElement).value = value
  } else if (htmlEl.isContentEditable) {
    htmlEl.textContent = value
  } else {
    return false
  }

  try {
    const inputEv = new view.InputEvent('input', {
      bubbles: true,
      cancelable: true,
      data: value,
      inputType: 'insertText',
    })
    el.dispatchEvent(inputEv)
  } catch {
    el.dispatchEvent(new Event('input', { bubbles: true, cancelable: true }))
  }
  el.dispatchEvent(new Event('change', { bubbles: true, cancelable: true }))
  return true
}

function buildPageAuthCue(): string {
  const hasVisiblePassword = Array.from(document.querySelectorAll('input[type="password"]')).some((inp) => {
    const r = inp.getBoundingClientRect()
    return r.width > 16 && r.height > 10
  })
  const textSample = (document.body?.innerText || '').slice(0, 2000)
  return hasVisiblePassword ? `<input type="password"> ${textSample}` : textSample
}

async function waitForSelectorOptional(
  selector: string,
  timeoutMs = 1500,
  preferEnabled = false,
): Promise<Element | null> {
  const deadline = Date.now() + timeoutMs
  while (Date.now() < deadline) {
    const hit = pickPreferredElement(queryDeepWithFrames(selector), { preferEnabled })
    if (hit) return hit
    await new Promise((r) => setTimeout(r, 150))
  }
  return pickPreferredElement(queryDeepWithFrames(selector), { preferEnabled })
}

async function executeActionOnPage(params: {
  requestedUrl: string
  authRedirectPatterns?: string
  action: SentinelActionTemplate
  userInput: string
  formValues?: Record<string, string>
  formFields?: SentinelFormField[]
  itemId?: string
  itemTitle?: string
  detailUrl?: string
  waitForSelectorsMs?: number
}): Promise<{
  ok: boolean
  detail?: string
  page_url: string
  error_code?: string
  missing_selector?: string
  status?: number
  response_snippet?: string
  error?: string
}> {
  const currentUrl = window.location.href

  // 1. Verify login state FIRST before touching or clicking anything!
  const authReason = checkActionAuthExpired(
    params.requestedUrl,
    currentUrl,
    document.title || '',
    buildPageAuthCue(),
    params.authRedirectPatterns,
  )
  if (authReason) {
    return {
      ok: false,
      error_code: 'auth_expired',
      page_url: currentUrl,
      error: AUTH_EXPIRED_ERROR,
    }
  }

  const { action, userInput } = params

  // 2. Same-origin credentialed API replay inside target page MAIN world
  if (action.kind === 'api_replay') {
    if (!action.api_replay?.url?.trim()) {
      return {
        ok: false,
        error_code: 'invalid_action',
        page_url: currentUrl,
        error: '接口回放动作缺少目标 URL',
      }
    }
    const vars: Record<string, string> = {
      user_input: userInput,
      item_id: params.itemId || '',
      item_title: params.itemTitle || '',
      detail_url: params.detailUrl || currentUrl,
    }
    const req = renderApiReplaySpec(action.api_replay, vars)
    const rep = await replayApiFetchViaMainWorld(req)
    if (rep.status === 401 || rep.status === 403) {
      return {
        ok: false,
        error_code: 'auth_expired',
        status: rep.status,
        page_url: window.location.href,
        error: AUTH_EXPIRED_ERROR,
      }
    }
    if (!rep.ok) {
      return {
        ok: false,
        error_code: 'api_replay_failed',
        status: rep.status,
        response_snippet: (rep.text || '').slice(0, 400),
        page_url: window.location.href,
        error: rep.error || `接口回放执行失败（HTTP ${rep.status}）`,
      }
    }
    return {
      ok: true,
      detail: `已执行接口回放「${action.label || req.method}」（HTTP ${rep.status}）`,
      page_url: window.location.href,
    }
  }

  // 3. DOM Steps: Pre-flight verify EVERY non-optional step selector BEFORE clicking anything!
  // Poll up to waitForSelectorsMs (default 4500ms) every 250ms so async SPA forms finish rendering.
  const steps = resolveExecutableSteps(action, userInput, params.formValues, params.formFields)
  const maxWaitMs = Math.max(0, Math.min(10_000, params.waitForSelectorsMs ?? 4500))
  const hasLabelDropdown = (label: string) => Boolean(findDropdownElementByLabel(label, document))
  let preflight = validatePreFlightSelectors(
    steps,
    (sel) => queryDeepWithFrames(sel).length > 0,
    hasLabelDropdown,
  )
  if (!preflight.ok && maxWaitMs > 0) {
    const deadline = Date.now() + maxWaitMs
    while (Date.now() < deadline) {
      await new Promise((r) => setTimeout(r, 250))
      const authRetry = checkActionAuthExpired(
        params.requestedUrl,
        window.location.href,
        document.title || '',
        buildPageAuthCue(),
        params.authRedirectPatterns,
      )
      if (authRetry) {
        return {
          ok: false,
          error_code: 'auth_expired',
          page_url: window.location.href,
          error: AUTH_EXPIRED_ERROR,
        }
      }
      preflight = validatePreFlightSelectors(
        steps,
        (sel) => queryDeepWithFrames(sel).length > 0,
        hasLabelDropdown,
      )
      if (preflight.ok) break
    }
  }

  if (!preflight.ok) {
    return {
      ok: false,
      error_code: preflight.error_code,
      missing_selector: preflight.missing_selector,
      page_url: window.location.href,
      error: preflight.error,
    }
  }

  // 4. Execute steps in strict sequence and verify real post-action outcome
  const actionStartedAt = Date.now()
  const beforeUrl = window.location.href
  const beforeDialogs = new Set(findActionDialogs(collectActionDocs(document)))
  let lastClickedEl: Element | null = null
  let hadClickStep = false
  let executedCount = 0
  for (const step of steps) {
    if (step.type === 'wait') {
      const ms = Math.max(0, Math.min(15_000, Number(step.ms) || 300))
      await new Promise((r) => setTimeout(r, ms))
      executedCount++
      continue
    }

    const sel = (step.selector || '').trim()
    const fieldKey = (step.field_key || '').trim()
    if (!sel && !(step.type === 'select' && fieldKey)) continue

    if (step.type === 'fill') {
      const el =
        pickPreferredElement(queryDeepWithFrames(sel)) ||
        (step.optional ? await waitForSelectorOptional(sel, 800) : null)
      if (!el) {
        if (step.optional) continue
        return {
          ok: false,
          error_code: 'selector_not_found',
          missing_selector: sel,
          page_url: window.location.href,
          error: '未找到页面操作按钮（选择器已变化）',
        }
      }
      const val =
        step.value_from === 'static'
          ? (step.static_value ?? '')
          : userInput !== ''
            ? userInput
            : action.default_input || step.static_value || ''
      try {
        el.scrollIntoView({ behavior: 'instant', block: 'center' })
      } catch {
        // ignore
      }
      setNativeInputValue(el, val)
      executedCount++
      await new Promise((r) => setTimeout(r, 120))
      continue
    }

    if (step.type === 'select') {
      let el: Element | null = sel
        ? pickPreferredElement(queryDeepWithFrames(sel), { preferEnabled: true }) ||
          (step.optional ? await waitForSelectorOptional(sel, 800, true) : null)
        : null
      if (!el && fieldKey) {
        el = findDropdownElementByLabel(fieldKey, document)
      }
      if (!el) {
        if (step.optional) continue
        return {
          ok: false,
          error_code: 'selector_not_found',
          missing_selector: sel || fieldKey,
          page_url: window.location.href,
          error: fieldKey ? `未找到目标下拉框「${fieldKey}」` : '未找到目标下拉框（选择器已变化）',
        }
      }
      const isDisabledDropdown =
        isElementDisabled(el) ||
        Boolean(el.closest('.ant-select-disabled, .el-select--disabled, .wea-select-disabled, [aria-disabled="true"]'))
      if (isDisabledDropdown) {
        if (step.optional) continue
        return {
          ok: false,
          error_code: 'element_disabled',
          missing_selector: sel || fieldKey,
          page_url: window.location.href,
          error: fieldKey ? `目标下拉框「${fieldKey}」当前处于禁用/只读状态` : '目标下拉框当前处于禁用/只读状态',
        }
      }
      const isExplicitFormValue = step.value_from === 'form_field'
      const targetVal = (
        step.value_from === 'user_input'
          ? userInput.trim() || action.default_input || step.static_value || ''
          : step.static_value ?? ''
      ).trim()
      if (!targetVal) {
        if (step.optional) continue
        return {
          ok: false,
          error_code: 'invalid_action',
          page_url: window.location.href,
          error: '下拉选择步骤未配置目标选项文本',
        }
      }

      const currentVal = readDropdownCurrentValue(el)
      if (currentVal && (currentVal === targetVal || (step.optional && !isExplicitFormValue))) {
        // Already matches target value, or optional static dropdown already filled by an earlier reviewer -> leave untouched
        continue
      }

      try {
        el.scrollIntoView({ behavior: 'instant', block: 'center' })
      } catch {
        // ignore
      }

      if (el instanceof HTMLSelectElement) {
        const matchedOpt =
          Array.from(el.options).find((o) => (o.textContent || '').trim() === targetVal || o.value === targetVal) ||
          Array.from(el.options).find((o) => (o.textContent || '').trim().includes(targetVal))
        if (!matchedOpt) {
          if (step.optional) continue
          return {
            ok: false,
            error_code: 'option_not_found',
            missing_selector: sel || fieldKey,
            page_url: window.location.href,
            error: `下拉框中未找到选项「${targetVal}」`,
          }
        }
        el.value = matchedOpt.value
        el.dispatchEvent(new Event('input', { bubbles: true }))
        el.dispatchEvent(new Event('change', { bubbles: true }))
        executedCount++
        await new Promise((r) => setTimeout(r, 120))
        continue
      }

      // Custom SPA dropdown (Ant Design v3-v5 / Weaver E9 / Element UI / Arco / ARIA combobox)
      // Uses MutationObserver + unthrottled ticks + opacity-tolerant visibility so background tabs work reliably.
      const searchDocs = [el.ownerDocument, ...collectActionDocs(document)].filter(
        (d, i, arr): d is Document => Boolean(d) && arr.indexOf(d) === i,
      )
      const { options: openOpts } = await openDropdownAndCollectOptions(el, searchDocs, 1400)
      const exact = [...openOpts].reverse().find((o) => (o.textContent || '').trim() === targetVal)
      const chosenOpt =
        exact || [...openOpts].reverse().find((o) => (o.textContent || '').trim().includes(targetVal)) || null

      if (!chosenOpt) {
        if (step.optional) continue
        return {
          ok: false,
          error_code: 'option_not_found',
          missing_selector: sel || fieldKey,
          page_url: window.location.href,
          error: `展开下拉框后未找到选项「${targetVal}」`,
        }
      }
      try {
        chosenOpt.scrollIntoView({ behavior: 'instant', block: 'nearest' })
      } catch {
        // ignore
      }
      chosenOpt.dispatchEvent(new MouseEvent('mousedown', { bubbles: true, cancelable: true }))
      chosenOpt.click()
      executedCount++
      await new Promise((r) => setTimeout(r, 150))
      continue
    }

    if (step.type === 'click') {
      const el =
        pickPreferredElement(queryDeepWithFrames(sel), { preferEnabled: true }) ||
        (step.optional ? await waitForSelectorOptional(sel, 1500, true) : null)
      if (!el) {
        if (step.optional) continue
        return {
          ok: false,
          error_code: 'selector_not_found',
          missing_selector: sel,
          page_url: window.location.href,
          error: '未找到页面操作按钮（选择器已变化）',
        }
      }
      if (isElementDisabled(el)) {
        if (step.optional) continue
        return {
          ok: false,
          error_code: 'element_disabled',
          missing_selector: sel,
          page_url: window.location.href,
          error: '目标操作按钮当前处于禁用状态',
        }
      }
      try {
        el.scrollIntoView({ behavior: 'instant', block: 'center' })
      } catch {
        // ignore
      }
      ;(el as HTMLElement).click()
      lastClickedEl = el
      hadClickStep = true
      executedCount++
      await new Promise((r) => setTimeout(r, 140))
    }
  }

  // 5. Wait & verify real post-action outcome (network mutations, toasts, confirm modals, URL change, button state)
  return await verifyPostActionOutcome({
    label: action.label || '页面操作',
    actionStartedAt,
    beforeUrl,
    beforeDialogs,
    lastClickedEl,
    hadClickStep,
    executedCount,
    tracker: netActivityTracker,
  })
}

// Cleanly tear down any older injected instance before binding listeners (prevents duplicate listeners on re-inject)
const SENTINEL_CONTENT_VERSION = 17

const autoClickWatcher = createAutoClickWatcher(document, {
  isPickerActive: () => Boolean(document.getElementById(PICKER_HOST_ID)),
  onClicked: (rule, info) => {
    if (rule.showToast !== false) {
      showToast(`哨兵已自动点击弹框「${info.ruleName}」→ ${info.matchedText.slice(0, 18)}`)
    }
    void chrome.runtime.sendMessage({ type: 'SENTINEL_AUTO_CLICKED', payload: info }).catch(() => {})
  },
})

const spaRouteWatcher = createSpaRouteWatcher(
  window,
  () => {
    void reloadMatchingRules().then(() => syncNetworkHookCaptureState())
    void reloadAutoClickRules()
  },
  { hookHistory: true },
)

async function reloadAutoClickRules() {
  try {
    const all = await getAutoClickRules()
    const href = window.location.href
    let topHref = ''
    if (window.self !== window.top) {
      try {
        topHref = window.top?.location?.href || ''
      } catch {
        // Cross-origin parent frame; ignore
      }
    }
    autoClickWatcher.updateRules(filterMatchingAutoClickRules(all, href, topHref))
  } catch {
    autoClickWatcher.updateRules([])
  }
}
const sentinelWin = window as unknown as { __ASTRORDER_SENTINEL_TEARDOWN__?: () => void }
if (typeof sentinelWin.__ASTRORDER_SENTINEL_TEARDOWN__ === 'function') {
  try {
    sentinelWin.__ASTRORDER_SENTINEL_TEARDOWN__()
  } catch {
    // ignore
  }
}

// Listen for commands from Service Worker & Side Panel
const handleRuntimeMessage: Parameters<typeof chrome.runtime.onMessage.addListener>[0] = (
  message,
  _sender,
  sendResponse,
) => {
  if (!message || typeof message !== 'object') return false

  if (message.type === 'SENTINEL_PING') {
    if (window.self !== window.top) return false
    sendResponse({ ok: true, version: SENTINEL_CONTENT_VERSION, isTop: true })
    return false
  }

  if (message.type === 'SENTINEL_START_PICKER') {
    startVisualPicker({
      listMode: Boolean(message.listMode),
      purpose: (message.purpose as PickPurpose) || 'rule',
      rowSelector: typeof message.rowSelector === 'string' ? message.rowSelector : '',
    })
    sendResponse({ ok: true })
    return false
  }

  if (message.type === 'SENTINEL_SCRAPE_PRESCROLL') {
    void (async () => {
      try {
        await preScrollForLazyLoad()
        sendResponse({ ok: true })
      } catch {
        sendResponse({ ok: false })
      }
    })()
    return true
  }

  if (message.type === 'SENTINEL_SCRAPE_EXTRACT_PAGE') {
    const task = message.task as ScrapeTask | undefined
    if (!task) {
      sendResponse({ ok: false, error: 'missing task' })
      return false
    }
    const extracted = extractScrapePage(task)
    if (extracted.rows.length > 0 || window.self === window.top) {
      sendResponse({ ok: true, ...extracted })
    } else {
      sendResponse({ ok: false })
    }
    return false
  }

  if (message.type === 'SENTINEL_SCRAPE_ADVANCE') {
    const task = message.task as ScrapeTask | undefined
    if (!task) {
      sendResponse({ ok: false, advanced: false, reason: 'missing task' })
      return false
    }
    void (async () => {
      try {
        const res = await advanceScrapePage(task, String(message.prevFingerprint || ''))
        sendResponse({ ok: true, ...res })
      } catch (err) {
        sendResponse({
          ok: false,
          advanced: false,
          reason: err instanceof Error ? err.message : String(err),
        })
      }
    })()
    return true
  }

  if (message.type === 'SENTINEL_STOP_PICKER') {
    stopVisualPicker()
    sendResponse({ ok: true })
    return false
  }

  if (message.type === 'SENTINEL_PICKER_KEY') {
    if (pickerKeyHandler && typeof message.key === 'string') {
      pickerKeyHandler(message.key)
    }
    sendResponse({ ok: true })
    return false
  }

  if (message.type === 'SENTINEL_TOAST') {
    if (window.self === window.top) {
      showToast(String(message.message || ''), Boolean(message.isError))
    }
    sendResponse({ ok: true })
    return false
  }

  if (message.type === 'SENTINEL_EXTRACT_RULE') {
    const rule = message.rule as WatchRule | undefined
    if (!rule) {
      if (window.self === window.top) sendResponse({ ok: false })
      return false
    }
    const snap = extractForRule(rule, 'scheduled')
    if (window.self !== window.top) {
      // Only answer from an iframe when it actually matched elements; otherwise stay silent
      // so another matching iframe or the top frame can respond!
      if (snap && snap.matchedCount > 0) {
        sendResponse({ ok: true, snapshot: snap })
      }
      return false
    }
    if (snap && snap.matchedCount > 0) {
      sendResponse({ ok: true, snapshot: snap })
      return false
    }
    // Top frame matched 0 elements: give same-origin iframes 80ms to answer first
    window.setTimeout(() => {
      try {
        sendResponse({ ok: true, snapshot: snap })
      } catch {
        // ignore if an iframe already responded
      }
    }, 80)
    return true
  }

  if (message.type === 'SENTINEL_SNIFF_PAGE') {
    netCaptureSessionActive = true
    syncNetworkHookCaptureState()
    try {
      const sniff = sniffCurrentPage()
      if (window.self !== window.top) {
        if (sniff.candidates.length > 0) {
          sendResponse({ ok: true, sniff })
        }
        return false
      }
      if (sniff.candidates.length > 0) {
        sendResponse({ ok: true, sniff })
        return false
      }
      // Top frame found 0 candidates: allow any same-origin iframe table 65ms to answer first
      window.setTimeout(() => {
        try {
          sendResponse({ ok: true, sniff })
        } catch {
          // ignore if an iframe already answered
        }
      }, 65)
      return true
    } catch (err) {
      if (window.self === window.top) {
        sendResponse({ ok: false, error: err instanceof Error ? err.message : String(err) })
      }
      return false
    }
  }

  if (message.type === 'SENTINEL_GET_RECORDED_APIS') {
    netCaptureSessionActive = true
    syncNetworkHookCaptureState()
    if (window.self !== window.top) return false
    sendResponse({ ok: true, apis: recordedApiCalls.slice(0, 15) })
    return false
  }

  if (message.type === 'SENTINEL_GET_CAPTURED_XHRS') {
    netCaptureSessionActive = true
    syncNetworkHookCaptureState()
    if (window.self !== window.top) return false
    sendResponse({
      ok: true,
      entries: capturedXhrEntries.slice(0, 100),
      pageUrl: window.location.href,
      pageTitle: document.title || window.location.href,
    })
    return false
  }

  if (message.type === 'SENTINEL_GET_XHR_DETAIL') {
    if (window.self !== window.top) return false
    const id = String(message.id || '')
    const entry = capturedXhrEntries.find((e) => e.id === id) || null
    const bodyText = id ? capturedXhrBodies.get(id) || '' : ''
    sendResponse({ ok: Boolean(entry), entry, bodyText })
    return false
  }

  if (message.type === 'SENTINEL_CLEAR_CAPTURED_XHRS') {
    if (window.self !== window.top) return false
    capturedXhrEntries.length = 0
    capturedXhrBodies.clear()
    sendResponse({ ok: true })
    return false
  }

  if (message.type === 'SENTINEL_GET_MATCHING_XHR') {
    const found = findMatchingRecordedXhr(
      String(message.ruleId || ''),
      String(message.xhrUrlPattern || ''),
      typeof message.xhrMethod === 'string' ? message.xhrMethod : 'ANY',
    )
    if (window.self !== window.top) {
      if (found) sendResponse({ ok: true, request: found })
      return false
    }
    if (found) {
      sendResponse({ ok: true, request: found })
      return false
    }
    window.setTimeout(() => {
      try {
        sendResponse({ ok: true, request: null })
      } catch {
        // ignore if an iframe answered
      }
    }, 65)
    return true
  }

  if (message.type === 'SENTINEL_INSPECT_SELECTOR') {
    if (message.clear) {
      clearInspectHighlight()
      if (window.self === window.top) {
        sendResponse({ ok: true, matchedCount: 0, rowCount: 0, samples: [] })
      }
      return false
    }
    const res = inspectSelectorOnPage({
      clear: false,
      mode: message.mode as 'rows' | 'column' | 'single' | undefined,
      rowSelector: typeof message.rowSelector === 'string' ? message.rowSelector : '',
      selector: typeof message.selector === 'string' ? message.selector : '',
      label: typeof message.label === 'string' ? message.label : '',
      extractType: message.extractType as ScrapeExtractType | undefined,
      scrollIntoView: message.scrollIntoView !== false,
    })
    if (window.self !== window.top) {
      if (res.matchedCount > 0) {
        sendResponse(res)
      }
      return false
    }
    if (res.matchedCount > 0 || !res.ok) {
      sendResponse(res)
      return false
    }
    // Top frame had 0 hits: wait 65ms so a matching same-origin iframe can respond with its hits
    window.setTimeout(() => {
      try {
        sendResponse(res)
      } catch {
        // ignore if an iframe already responded
      }
    }, 65)
    return true
  }

  if (message.type === 'SENTINEL_PREVIEW_HIGHLIGHT') {
    if (window.self !== window.top) return false
    previewHighlightSelectors(
      String(message.itemSelector || ''),
      typeof message.nextSelector === 'string' ? message.nextSelector : '',
      typeof message.message === 'string' ? message.message : undefined,
    )
    sendResponse({ ok: true })
    return false
  }

  if (message.type === 'SENTINEL_API_REPLAY_FETCH') {
    if (window.self !== window.top) return false
    void (async () => {
      const upperMethod = String(message.method || 'GET').toUpperCase()
      const res = await replayApiFetchViaMainWorld({
        url: String(message.url || ''),
        method: ['GET', 'POST', 'PUT', 'PATCH', 'DELETE'].includes(upperMethod) ? upperMethod : 'GET',
        headers: (message.headers as Record<string, string>) || {},
        body: typeof message.body === 'string' ? message.body : undefined,
      })
      sendResponse(res)
    })()
    return true
  }

  if (message.type === 'SENTINEL_RUN_SCRAPE_STEPS') {
    if (window.self !== window.top) return false
    void (async () => {
      try {
        const steps = Array.isArray(message.steps) ? (message.steps as ScrapeActionStep[]) : []
        const params =
          message.params && typeof message.params === 'object'
            ? (message.params as Record<string, string>)
            : {}
        const res = await executeScrapeStepsInPage(steps, params, null, Boolean(message.skipPostWait))
        sendResponse(res)
      } catch (err) {
        sendResponse({
          ok: false,
          executedCount: 0,
          logs: [],
          error: err instanceof Error ? err.message : String(err),
        })
      }
    })()
    return true
  }

  if (message.type === 'SENTINEL_WAIT_NET_QUIET') {
    if (window.self !== window.top) return false
    void (async () => {
      try {
        await waitForScrapeNetQuiet(Number(message.maxMs) || 2500)
        sendResponse({ ok: true })
      } catch {
        sendResponse({ ok: false })
      }
    })()
    return true
  }

  if (message.type === 'SENTINEL_EXTRACT_DETAIL_FIELDS') {
    if (window.self !== window.top && !message.allowSubframe) return false
    void (async () => {
      try {
        const fields = Array.isArray(message.fields) ? (message.fields as ScrapeField[]) : []
        const autoExtractBody = Boolean(message.autoExtractBody)
        const waitForFieldsMs = Number(message.waitForFieldsMs || 0)
        const detailTable = message.detailTable as DetailTableConfig | undefined
        const drawerPreSteps = Array.isArray(message.drawerPreSteps)
          ? (message.drawerPreSteps as ScrapeActionStep[])
          : undefined
        const runtimeParams =
          message.runtimeParams && typeof message.runtimeParams === 'object'
            ? (message.runtimeParams as Record<string, string>)
            : {}
        const visibleDialogs = findVisibleDialogs(null, typeof message.drawerSelector === 'string' ? message.drawerSelector : undefined)
        const scopeEl = visibleDialogs.length > 0 ? visibleDialogs[visibleDialogs.length - 1] : null
        if (drawerPreSteps && drawerPreSteps.length > 0) {
          await executeScrapeStepsInPage(drawerPreSteps, runtimeParams, scopeEl).catch(() => {})
        }
        let tableColumns: string[] | undefined
        let tableRows: Array<Record<string, string>> | undefined
        if (detailTable?.enabled) {
          const tbl = await waitForDetailTableReady(scopeEl, detailTable, Math.max(4000, waitForFieldsMs))
          tableColumns = tbl.columns
          tableRows = tbl.rows
        }
        const values =
          autoExtractBody || fields.length > 0
            ? await waitForDetailFieldsReady(fields, autoExtractBody, scopeEl, waitForFieldsMs)
            : {}
        let formFields: SentinelFormField[] = []
        if (message.extractFormFields !== false && !detailTable?.enabled) {
          const formBudgetMs = Math.max(400, Math.min(4000, Number(message.formFieldsBudgetMs || 2400)))
          formFields = await discoverInteractiveFormFields(document, {
            scopeEl,
            allowProbeOpen: true,
            maxBudgetMs: formBudgetMs,
          }).catch(() => [] as SentinelFormField[])
          if (scopeEl && formFields.length === 0) {
            formFields = await discoverInteractiveFormFields(document, {
              allowProbeOpen: true,
              maxBudgetMs: Math.min(1500, formBudgetMs),
            }).catch(() => [] as SentinelFormField[])
          }
        }
        sendResponse({
          ok: true,
          values,
          tableColumns,
          tableRows,
          formFields,
          title: document.title || '',
          url: window.location.href,
        })
      } catch (err) {
        sendResponse({
          ok: false,
          values: {},
          formFields: [],
          title: document.title || '',
          url: window.location.href,
          error: err instanceof Error ? err.message : String(err),
        })
      }
    })()
    return true
  }

  if (message.type === 'SENTINEL_CLICK_ROW_FOR_DETAIL') {
    if (window.self !== window.top && !message.allowSubframe) return false
    void (async () => {
      try {
        const res = await clickRowForDetail({
          itemSelector: String(message.itemSelector || ''),
          rowIndex: Number(message.rowIndex || 0),
          matchText: typeof message.matchText === 'string' ? message.matchText : '',
          clickTargetSelector: typeof message.clickTargetSelector === 'string' ? message.clickTargetSelector : '',
          clickTargetText: typeof message.clickTargetText === 'string' ? message.clickTargetText : '',
          drawerSelector: typeof message.drawerSelector === 'string' ? message.drawerSelector : '',
          closeModalSelector: typeof message.closeModalSelector === 'string' ? message.closeModalSelector : '',
          drawerPreSteps: Array.isArray(message.drawerPreSteps) ? (message.drawerPreSteps as ScrapeActionStep[]) : undefined,
          detailTable: message.detailTable as DetailTableConfig | undefined,
          runtimeParams:
            message.runtimeParams && typeof message.runtimeParams === 'object'
              ? (message.runtimeParams as Record<string, string>)
              : undefined,
          fields: Array.isArray(message.fields) ? (message.fields as ScrapeField[]) : [],
          autoExtractBody: Boolean(message.autoExtractBody),
          stayOpen: Boolean(message.stayOpen),
          waitMs: Number(message.waitMs || 2000),
          waitForSelectorMs: Number(message.waitForSelectorMs || 0),
        })
        sendResponse(res)
      } catch (err) {
        sendResponse({
          ok: false,
          outcome: 'none',
          error: err instanceof Error ? err.message : String(err),
        })
      }
    })()
    return true
  }

  if (message.type === 'SENTINEL_EXECUTE_ACTION') {
    if (window.self !== window.top && !message.allowSubframe) return false
    void (async () => {
      try {
        const action = message.action as SentinelActionTemplate | undefined
        if (!action) {
          sendResponse({
            ok: false,
            error_code: 'invalid_action',
            page_url: window.location.href,
            error: '缺少动作配置',
          })
          return
        }
        const res = await executeActionOnPage({
          requestedUrl: typeof message.requestedUrl === 'string' ? message.requestedUrl : '',
          authRedirectPatterns:
            typeof message.authRedirectPatterns === 'string' ? message.authRedirectPatterns : undefined,
          action,
          userInput: typeof message.userInput === 'string' ? message.userInput : '',
          formValues: sanitizeFormValues(message.formValues),
          formFields: sanitizeFormFields(message.formFields),
          itemId: typeof message.itemId === 'string' ? message.itemId : undefined,
          itemTitle: typeof message.itemTitle === 'string' ? message.itemTitle : undefined,
          detailUrl: typeof message.detailUrl === 'string' ? message.detailUrl : undefined,
          waitForSelectorsMs:
            typeof message.waitForSelectorsMs === 'number' ? message.waitForSelectorsMs : undefined,
        })
        sendResponse(res)
      } catch (err) {
        sendResponse({
          ok: false,
          error_code: 'execution_error',
          page_url: window.location.href,
          error: err instanceof Error ? err.message : String(err),
        })
      }
    })()
    return true
  }

  if (message.type === 'SENTINEL_TEST_AUTO_CLICK') {
    const rule = message.rule as AutoClickRule | undefined
    if (!rule) {
      sendResponse({ ok: false, detail: '缺少规则参数' })
      return false
    }
    const res = autoClickWatcher.testRuleOnce(rule)
    if (window.self !== window.top) {
      if (res.ok) sendResponse(res)
      return false
    }
    if (res.ok) {
      sendResponse(res)
      return false
    }
    // Wait briefly in case a same-origin iframe holds the popup and answers first
    window.setTimeout(() => {
      try {
        sendResponse(res)
      } catch {
        // ignore if iframe already responded
      }
    }, 65)
    return true
  }

  if (message.type === 'SENTINEL_GET_PAGE_CLIP') {
    if (window.self !== window.top) return false
    const selection = (window.getSelection()?.toString() || '').trim()
    const bodyText = (document.body?.innerText || '').replace(/\n{3,}/g, '\n\n').trim().slice(0, 6000)
    sendResponse({
      ok: true,
      url: window.location.href,
      title: document.title || window.location.href,
      selection,
      bodyText,
    })
    return false
  }

  if (message.type === 'SENTINEL_URL_CHANGED') {
    const nextUrl = typeof message.url === 'string' ? message.url : undefined
    spaRouteWatcher.notifyPossibleChange(nextUrl)
    sendResponse({ ok: true })
    return false
  }

  if (message.type === 'SENTINEL_IFRAME_XHR_RELAY' && window.self === window.top) {
    const iframeEntry = message.entry as CapturedXhrEntry | undefined
    const iframeBody = typeof message.bodyText === 'string' ? message.bodyText : ''
    if (iframeEntry && iframeEntry.url && iframeEntry.method) {
      upsertCapturedXhrEntry(iframeEntry, iframeBody)
      recordRawXhrRequest({
        url: iframeEntry.url,
        method: iframeEntry.method,
        requestHeaders: iframeEntry.requestHeaders,
        requestBody: iframeEntry.requestBody,
      })
    }
    sendResponse({ ok: true })
    return false
  }

  return false
}

const handleStorageChanged: Parameters<typeof chrome.storage.onChanged.addListener>[0] = (changes, areaName) => {
  if (areaName !== 'local') return
  if (changes.ws_rules_v1) {
    void reloadMatchingRules().then(() => syncNetworkHookCaptureState())
  }
  if (changes.ws_auto_click_rules_v1) {
    void reloadAutoClickRules()
  }
}

chrome.runtime.onMessage.addListener(handleRuntimeMessage)
chrome.storage.onChanged.addListener(handleStorageChanged)
sentinelWin.__ASTRORDER_SENTINEL_TEARDOWN__ = () => {
  try {
    window.removeEventListener('message', handleWindowMessage)
    chrome.runtime.onMessage.removeListener(handleRuntimeMessage)
    chrome.storage.onChanged.removeListener(handleStorageChanged)
    if (netHookBridgePort) {
      netHookBridgePort.close()
      netHookBridgePort = null
    }
  } catch {
    // ignore
  }
  netActivityTracker.reset()
  spaRouteWatcher.destroy()
  autoClickWatcher.destroy()
  if (mutationTimer) {
    window.clearTimeout(mutationTimer)
    mutationTimer = 0
  }
  for (const id of debounceTimers.values()) {
    window.clearTimeout(id)
  }
  debounceTimers.clear()
  if (observer) {
    observer.disconnect()
    observer = null
  }
  clearInspectHighlight()
  stopVisualPicker()
}

ensureNetworkHookBridge()
void reloadMatchingRules().then(() => syncNetworkHookCaptureState())
void reloadAutoClickRules()
