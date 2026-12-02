/**
 * Offscreen HTML parser for fast cookie-authenticated background fetch patrols
 * AND two-stage detail-page structured field extraction (zero browser tabs!).
 * Strictly uses Web DOMParser + chrome.runtime messaging.
 */
import { extractCleanPrice, normalizeWebUrl, pickBestImageUrl } from '../shared/scrape'
import type { FieldExtractor, ScrapeField } from '../shared/types'

interface ParseHtmlMessage {
  type: 'OFFSCREEN_PARSE_HTML'
  html: string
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

function extractScrapeFieldValue(doc: Document, baseUrl: string, f: ScrapeField): string {
  const sel = (f.selector || '').trim()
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
      return (el.innerHTML || '').trim().slice(0, 600)
    default:
      return cleanText(el).slice(0, 600)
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
      for (const node of nodes.slice(0, 100)) {
        if (msg.fields && msg.fields.length > 0) {
          const parts: string[] = []
          for (const f of msg.fields) {
            const target = f.selector.trim() ? node.querySelector(f.selector.trim()) : node
            const val = f.attr ? (target?.getAttribute(f.attr) || '').trim() : cleanText(target)
            if (val) {
              parts.push(`${f.name}: ${val}`)
              if (!fields[f.name]) fields[f.name] = val
            }
          }
          const line = parts.join(' | ') || cleanText(node)
          if (line) items.push(line.slice(0, 260))
        } else {
          const line = cleanText(node)
          if (line) items.push(line.slice(0, 260))
        }
      }
      sendResponse({
        ok: true,
        title,
        text: items.join('\n'),
        items,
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
