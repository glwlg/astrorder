import { imageMediaType } from '../sidecar/viewers/image/formats'
import { videoMediaType } from '../sidecar/viewers/video/formats'

const LOCAL_FILE_RE = /^(?:file:\/\/\/?|[a-zA-Z]:[/\\]|\/(?!\/|api\/)|\.{1,2}[/\\]|[^:#?\s]+\.[a-zA-Z0-9]{1,8}(?:[?#]|$))/

function safeDecodeURIComponent(value: string): string {
  try {
    return decodeURIComponent(value.replace(/%(?![0-9a-fA-F]{2})/g, '%25'))
  } catch {
    return value
  }
}

export function isMobileLocalFilePath(url: string): boolean {
  return LOCAL_FILE_RE.test(url) && !/^https?:\/\//i.test(url)
}

export function isMobileImageFilePath(path: string): boolean {
  const clean = path.trim().split(/[?#]/)[0]
  if (!clean || /\.(?:drawio|excalidraw)\.svg$/i.test(clean)) return false
  return Boolean(imageMediaType(clean))
}

export function isMobileVideoFilePath(path: string): boolean {
  const clean = path.trim().split(/[?#]/)[0]
  if (!clean) return false
  return Boolean(videoMediaType(clean))
}

export function resolveMobileFilePath(raw: string, workspace?: string | null): string {
  const unquoted = raw.trim().replace(/^<|>$/g, '')
  let decoded = ''
  if (/^file:\/\//i.test(unquoted)) {
    try {
      const fileUrl = new URL(unquoted)
      let pathname = fileUrl.hostname && fileUrl.hostname.toLowerCase() !== 'localhost'
        ? `//${fileUrl.hostname}${fileUrl.pathname}`
        : fileUrl.pathname
      pathname = safeDecodeURIComponent(pathname)
      if (/^\/[a-zA-Z]:[/\\]/.test(pathname)) pathname = pathname.slice(1)
      decoded = pathname
    } catch {
      const stripped = safeDecodeURIComponent(unquoted.replace(/^file:\/\/(?:localhost)?/i, ''))
      decoded = /^\/[a-zA-Z]:[/\\]/.test(stripped) ? stripped.slice(1) : stripped
    }
  } else {
    decoded = safeDecodeURIComponent(unquoted).replace(/#L\d+(?:-L?\d+)?$/i, '')
  }

  if (/^[a-zA-Z]:[/\\]/.test(decoded) || decoded.startsWith('/') || decoded.startsWith('\\\\')) return decoded
  if (!workspace) return decoded
  const sep = workspace.includes('\\') ? '\\' : '/'
  return `${workspace.replace(/[/\\]+$/, '')}${sep}${decoded}`
}

export function mobileFileUrl(path: string, workspace?: string | null, sessionId?: string, connectionId?: string | null): string {
  const query = new URLSearchParams({ path: resolveMobileFilePath(path, workspace) })
  if (sessionId) query.set('session_id', sessionId)
  if (connectionId) query.set('connection_id', connectionId)
  try {
    const token = localStorage.getItem('astrorder:token')
    if (token) query.set('token', token)
  } catch {}
  return `/api/v1/files/raw?${query.toString()}`
}

const MARKDOWN_LINK_RE = /(!?)\[([^\]\r\n]*)\]\((<[^>\r\n]+>|(?:[^()\s\r\n]|\([^()\s\r\n]*\))+)(?:\s+"[^"]*")?\)/g
const INLINE_CODE_SPLIT_RE = /(`+[^`\r\n]*`+)/g

interface MobileScannedLink {
  isImg: boolean
  label: string
  rawTarget: string
}

function scanMobileMarkdownLinks(markdown: string, includeCarouselFence: boolean): MobileScannedLink[] {
  const results: MobileScannedLink[] = []
  const lines = markdown.split('\n')
  const fence: { char: '`' | '~' | null; len: number; isCarousel: boolean } = {
    char: null,
    len: 0,
    isCarousel: false,
  }
  for (const line of lines) {
    const trimmed = line.trim()
    if (!fence.char) {
      const openMatch = trimmed.match(/^(`{3,}|~{3,})(.*)$/)
      if (openMatch) {
        fence.char = openMatch[1][0] as '`' | '~'
        fence.len = openMatch[1].length
        fence.isCarousel = /^\s*carousel(?:\s|$)/i.test(openMatch[2] || '')
        continue
      }
    } else {
      const closeRe = new RegExp(`^${fence.char}{${fence.len},}\\s*$`)
      if (closeRe.test(trimmed)) {
        fence.char = null
        fence.len = 0
        fence.isCarousel = false
        continue
      }
      if (!includeCarouselFence || !fence.isCarousel) continue
    }
    const segments = line.split(INLINE_CODE_SPLIT_RE)
    for (let i = 0; i < segments.length; i += 2) {
      const segment = segments[i]
      if (!segment || !segment.includes('](')) continue
      for (const match of segment.matchAll(MARKDOWN_LINK_RE)) {
        const rawTarget = (match[3] || '').trim()
        if (!rawTarget) continue
        results.push({
          isImg: match[1] === '!',
          label: match[2] || '',
          rawTarget,
        })
      }
    }
  }
  return results
}

function normalizeComparableMobilePath(raw: string): string {
  const slash = raw.trim().replace(/\\/g, '/').replace(/\/+$/, '')
  return /^[a-zA-Z]:\//.test(slash) ? slash.toLowerCase() : slash
}

function formatMobileLinkedImageLabel(rawLabel: string, resolvedPath: string): string {
  const filename = resolvedPath.split(/[?#]/)[0].split(/[\\/]/).filter(Boolean).pop() || 'image.png'
  const stripped = rawLabel.replace(/^[`*_~\s]+|[`*_~\s]+$/g, '').trim()
  if (!stripped) return filename
  if (/^[a-zA-Z]:[/\\]|^\/|^\\\\/.test(stripped)) return filename
  return stripped
}

export interface MobileLinkedImagePreview {
  src: string
  label: string
  resolvedPath: string
}

export function extractMobileLinkedImagePreviews(
  markdown: string,
  workspace?: string | null,
  sessionId?: string,
  connectionId?: string | null,
): MobileLinkedImagePreview[] {
  const scanned = scanMobileMarkdownLinks(markdown, false)
  if (scanned.length === 0) return []

  const embeddedKeys = new Set<string>()
  for (const item of scanned) {
    if (!item.isImg) continue
    if (isMobileLocalFilePath(item.rawTarget)) {
      const resolved = resolveMobileFilePath(item.rawTarget, workspace)
      const url = mobileFileUrl(item.rawTarget, workspace, sessionId, connectionId)
      embeddedKeys.add(url)
      embeddedKeys.add(normalizeComparableMobilePath(resolved))
    } else if (/^(?:https?:\/\/|\/api\/v1\/)/i.test(item.rawTarget)) {
      embeddedKeys.add(item.rawTarget)
    }
  }

  const previews: MobileLinkedImagePreview[] = []
  const seenKeys = new Set<string>()
  for (const item of scanned) {
    if (item.isImg || previews.length >= 24) continue
    if (!isMobileLocalFilePath(item.rawTarget)) continue
    const resolved = resolveMobileFilePath(item.rawTarget, workspace)
    if (!isMobileImageFilePath(resolved)) continue
    const src = mobileFileUrl(item.rawTarget, workspace, sessionId, connectionId)
    const normPath = normalizeComparableMobilePath(resolved)
    if (embeddedKeys.has(src) || embeddedKeys.has(normPath) || seenKeys.has(src) || seenKeys.has(normPath)) {
      continue
    }
    seenKeys.add(src)
    seenKeys.add(normPath)
    previews.push({
      src,
      label: formatMobileLinkedImageLabel(item.label, resolved),
      resolvedPath: resolved,
    })
  }
  return previews
}

export function extractMobileMarkdownImageUrls(
  markdown: string,
  workspace?: string | null,
  sessionId?: string,
  connectionId?: string | null,
): string[] {
  const urls: string[] = []
  const seen = new Set<string>()
  const push = (url: string, dedupKey?: string) => {
    if (!url || seen.has(url) || (dedupKey && seen.has(dedupKey))) return
    seen.add(url)
    if (dedupKey) seen.add(dedupKey)
    urls.push(url)
  }
  for (const item of scanMobileMarkdownLinks(markdown, true)) {
    const rawTarget = item.rawTarget
    if (isMobileLocalFilePath(rawTarget)) {
      const resolved = resolveMobileFilePath(rawTarget, workspace)
      if (item.isImg || isMobileImageFilePath(resolved)) {
        push(
          mobileFileUrl(rawTarget, workspace, sessionId, connectionId),
          normalizeComparableMobilePath(resolved),
        )
      }
    } else if (item.isImg && /^(?:https?:\/\/|\/api\/v1\/)/i.test(rawTarget)) {
      push(rawTarget)
    }
  }
  return urls
}
