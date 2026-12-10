/**
 * Offscreen HTML parser for fast cookie-authenticated background fetch patrols
 * AND two-stage detail-page structured field extraction (zero browser tabs!).
 * Strictly uses Web DOMParser + chrome.runtime messaging.
 */
import { formatCompositeListRows, normalizeMultilineDetailText } from '../shared/drilldown'
import { extractCleanPrice, normalizeWebUrl, pickBestImageUrl } from '../shared/scrape'
import type { CapturedItemRecord, FieldExtractor, ScrapeField } from '../shared/types'

interface ParseHtmlMessage {
  type: 'OFFSCREEN_PARSE_HTML'
  html: string
  baseUrl?: string
  captureMode: 'dom' | 'list'
  selector: string
  itemSelector: string
  fields: FieldExtractor[]
}

interface ParseScrapeFieldsMessage {
  type: 'OFFSCREEN_PARSE_SCRAPE_FIELDS'
  html: string
  baseUrl: string
  fields: ScrapeField[]
  autoExtractBody?: boolean
}

type OffscreenMessage = ParseHtmlMessage | ParseScrapeFieldsMessage

function cleanText(el: Element | null | undefined): string {
  if (!el) return ''
  return (el.textContent || '').replace(/\s+/g, ' ').trim()
}

const OFFSCREEN_BLOCK_TAGS = new Set([
  'ADDRESS',
  'ARTICLE',
  'ASIDE',
  'BLOCKQUOTE',
  'DD',
  'DIV',
  'DL',
  'DT',
  'FIELDSET',
  'FIGCAPTION',
  'FIGURE',
  'FOOTER',
  'FORM',
  'H1',
  'H2',
  'H3',
  'H4',
  'H5',
  'H6',
  'HEADER',
  'HR',
  'LI',
  'MAIN',
  'NAV',
  'OL',
  'P',
  'PRE',
  'SECTION',
  'TABLE',
  'TR',
  'UL',
])

function extractOffscreenBlockText(el: Element | null | undefined): string {
  if (!el) return ''
  const chunks: string[] = []
  const walk = (node: Node) => {
    if (node.nodeType === Node.TEXT_NODE) {
      chunks.push(node.textContent || '')
      return
    }
    if (node.nodeType !== Node.ELEMENT_NODE) return
    const elem = node as Element
    const tag = elem.tagName.toUpperCase()
    if (tag === 'SCRIPT' || tag === 'STYLE' || tag === 'NOSCRIPT' || tag === 'SVG') return
    if (tag === 'BR') {
      chunks.push('\n')
      return
    }
    const isBlock = OFFSCREEN_BLOCK_TAGS.has(tag)
    if (isBlock) chunks.push('\n')
    if (tag === 'TD' || tag === 'TH') chunks.push(' ')
    for (const child of Array.from(elem.childNodes)) {
      walk(child)
    }
    if (isBlock) chunks.push('\n')
  }
  walk(el)
  return normalizeMultilineDetailText(chunks.join(''), 2000)
}

function extractScrapeFieldValue(doc: Document, baseUrl: string, f: ScrapeField): string {
  const sel = (f.selector || '').trim()
  if (f.extractType === 'list') {
    if (!sel) return ''
    const limit = Math.max(1, Math.min(100, f.maxItems || 30))
    const rows = Array.from(doc.querySelectorAll(sel)).slice(0, limit)
    if (rows.length === 0) return ''
    const subFields = Array.isArray(f.subFields) ? f.subFields : []
    if (subFields.length === 0) {
      return formatCompositeListRows(
        rows.map((row) => [cleanText(row)]),
        ' ',
        limit,
      )
    }
    const matrix = rows.map((row) =>
      subFields.map((sf) => {
        const subSel = (sf.selector || '').trim()
        const target = subSel ? row.querySelector(subSel) : row
        if (!target) return ''
        if (sf.extractType === 'href') {
          const anchor = target.tagName === 'A' ? target : target.querySelector('a[href]')
          const raw = anchor?.getAttribute('href') || target.getAttribute('href') || ''
          return normalizeWebUrl(raw, baseUrl)
        }
        if (sf.extractType === 'attr') {
          return sf.attrName ? (target.getAttribute(sf.attrName) || '').trim() : cleanText(target)
        }
        return cleanText(target)
      }),
    )
    return formatCompositeListRows(matrix, f.joiner || ' · ', limit)
  }
  const el = sel ? doc.querySelector(sel) : doc.body
  if (!el) return ''
  switch (f.extractType) {
    case 'price':
      return extractCleanPrice(cleanText(el))
    case 'href': {
      const anchor = el.tagName === 'A' ? el : el.querySelector('a[href]')
      const raw = anchor?.getAttribute('href') || el.getAttribute('href') || ''
      return normalizeWebUrl(raw, baseUrl)
    }
    case 'src': {
      const img = el.tagName === 'IMG' ? el : el.querySelector('img')
      const target = img || el
      return pickBestImageUrl(
        [
          target.getAttribute('data-lazy-img'),
          target.getAttribute('data-src'),
          target.getAttribute('data-original'),
          target.getAttribute('data-ks-lazyload'),
          target.getAttribute('data-img'),
          target.getAttribute('src'),
        ],
        target.getAttribute('srcset') || target.getAttribute('data-srcset'),
        baseUrl,
      )
    }
    case 'attr':
      return f.attrName ? (el.getAttribute(f.attrName) || '').trim() : cleanText(el)
    case 'html':
      return (el.innerHTML || '').trim().slice(0, 1000)
    default:
      return extractOffscreenBlockText(el)
  }
}

function extractSmartBodyFromDoc(doc: Document): string {
  const clone = doc.body ? (doc.body.cloneNode(true) as HTMLElement) : null
  if (!clone) return ''
  for (const noise of Array.from(
    clone.querySelectorAll('script, style, noscript, svg, iframe, nav, header, footer, [aria-hidden="true"]'),
  )) {
    noise.remove()
  }
  const container =
    clone.querySelector('main, article, [role="main"], .detail, .content, #content, #detail, .product-intro, .p-parameter') ||
    clone

  const lines: string[] = []
  const seen = new Set<string>()
  const pushLine = (line: string) => {
    const clean = line.replace(/\s+/g, ' ').trim()
    if (!clean || clean.length < 2 || seen.has(clean)) return
    seen.add(clean)
    lines.push(clean)
  }

  // Extract structured key-value rows first (OA approval forms & e-commerce spec tables)
  for (const tr of Array.from(container.querySelectorAll('tr')).slice(0, 60)) {
    const cells = Array.from(tr.querySelectorAll('th, td'))
      .map((c) => cleanText(c))
      .filter(Boolean)
    if (cells.length >= 2 && cells.length <= 6) {
      pushLine(cells.join('：'))
    }
  }
  for (const dl of Array.from(container.querySelectorAll('dl')).slice(0, 30)) {
    const dts = Array.from(dl.querySelectorAll('dt'))
    const dds = Array.from(dl.querySelectorAll('dd'))
    for (let i = 0; i < Math.min(dts.length, dds.length); i++) {
      const k = cleanText(dts[i])
      const v = cleanText(dds[i])
      if (k && v) pushLine(`${k}：${v}`)
    }
  }

  // Append clean text blocks
  const rawText = (container.textContent || '')
    .split(/\r?\n/)
    .map((s) => s.replace(/\s+/g, ' ').trim())
    .filter((s) => s.length >= 3)
  for (const s of rawText) {
    if (lines.join('\n').length >= 2200) break
    pushLine(s)
  }

  return lines.join('\n').slice(0, 2400)
}

chrome.runtime.onMessage.addListener((msg: OffscreenMessage, _sender, sendResponse) => {
  if (!msg || typeof msg !== 'object') return false

  if (msg.type === 'OFFSCREEN_PARSE_SCRAPE_FIELDS') {
    try {
      const parser = new DOMParser()
      const doc = parser.parseFromString(msg.html || '', 'text/html')
      const values: Record<string, string> = {}
      for (const f of msg.fields || []) {
        const col = (f.name || '').trim() || f.selector || '详情字段'
        values[col] = extractScrapeFieldValue(doc, msg.baseUrl || '', f)
      }
      if (msg.autoExtractBody || !msg.fields || msg.fields.length === 0) {
        const smartBody = extractSmartBodyFromDoc(doc)
        if (smartBody) {
          values['详情正文'] = smartBody
        }
      }
      sendResponse({
        ok: true,
        title: (doc.title || '').trim(),
        values,
      })
    } catch (err) {
      sendResponse({ ok: false, error: err instanceof Error ? err.message : String(err) })
    }
    return false
  }

  if (msg.type !== 'OFFSCREEN_PARSE_HTML') return false

  try {
    const parser = new DOMParser()
    const doc = parser.parseFromString(msg.html || '', 'text/html')
    const title = (doc.title || '').trim()
    const sel =
      msg.captureMode === 'list'
        ? (msg.itemSelector || msg.selector || '').trim()
        : (msg.selector || '').trim()

    if (!sel) {
      sendResponse({ ok: true, title, text: '', items: [], fields: {}, matchedCount: 0 })
      return false
    }

    const nodes = Array.from(doc.querySelectorAll(sel))
    const fields: Record<string, string> = {}

    if (msg.captureMode === 'list') {
      const items: string[] = []
      const itemRecords: CapturedItemRecord[] = []
      const baseUrl = (msg.baseUrl || '').trim()
      const extractRowLink = (node: Element, rowFields: Record<string, string>): string => {
        for (const val of Object.values(rowFields)) {
          if (/^https?:\/\//i.test(val)) return val
        }
        const anchor =
          node.tagName === 'A' && node.getAttribute('href')
            ? node
            : Array.from(node.querySelectorAll('a[href]')).find((a) => {
                const raw = (a.getAttribute('href') || '').trim()
                return raw && !raw.startsWith('#') && !/^javascript:/i.test(raw)
              })
        const rawHref = anchor?.getAttribute('href') || ''
        if (!rawHref) return ''
        return baseUrl ? normalizeWebUrl(rawHref, baseUrl) : /^https?:\/\//i.test(rawHref) ? rawHref : ''
      }

      nodes.slice(0, 100).forEach((node, rowIdx) => {
        const rowFields: Record<string, string> = {}
        let line = ''
        let title = ''
        if (msg.fields && msg.fields.length > 0) {
          const parts: string[] = []
          for (const f of msg.fields) {
            const target = f.selector.trim() ? node.querySelector(f.selector.trim()) : node
            let val = f.attr ? (target?.getAttribute(f.attr) || '').trim() : cleanText(target)
            if (f.attr === 'href' && val && baseUrl) {
              val = normalizeWebUrl(val, baseUrl)
            }
            if (val) {
              rowFields[f.name] = val
              parts.push(`${f.name}: ${val}`)
              if (!fields[f.name]) fields[f.name] = val
              if (!title) title = val
            }
          }
          line = parts.join(' | ') || cleanText(node)
        } else {
          line = cleanText(node)
        }
        const clipped = line.slice(0, 260)
        if (clipped) {
          items.push(clipped)
          const detailUrl = extractRowLink(node, rowFields)
          itemRecords.push({
            text: clipped,
            title: (title || clipped).slice(0, 180),
            ...(detailUrl ? { detailUrl } : {}),
            fields: rowFields,
            rowIndex: rowIdx,
          })
        }
      })
      sendResponse({
        ok: true,
        title,
        text: items.join('\n'),
        items,
        itemRecords,
        fields,
        matchedCount: nodes.length,
      })
      return false
    }

    const first = nodes[0]
    if (first && msg.fields && msg.fields.length > 0) {
      for (const f of msg.fields) {
        const target = f.selector.trim() ? first.querySelector(f.selector.trim()) : first
        const val = f.attr ? (target?.getAttribute(f.attr) || '').trim() : cleanText(target)
        if (val) fields[f.name] = val
      }
    }
    const rawLines = first
      ? (first.textContent || '')
          .split(/\r?\n/)
          .map((s) => s.replace(/\s+/g, ' ').trim())
          .filter(Boolean)
      : []
    const text = rawLines.length > 1 ? rawLines.join('\n') : cleanText(first)
    sendResponse({
      ok: true,
      title,
      text,
      items: rawLines.length > 0 ? rawLines : text ? [text] : [],
      fields,
      matchedCount: nodes.length,
    })
  } catch (err) {
    sendResponse({ ok: false, error: err instanceof Error ? err.message : String(err) })
  }
  return false
})
