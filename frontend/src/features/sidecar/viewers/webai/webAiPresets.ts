import type { Message } from '../../../../domain/types'

export type WebAIProviderIcon = 'chatgpt' | 'gemini' | 'grok' | 'notebooklm' | 'custom'

export interface WebAIProvider {
  id: string
  name: string
  url: string
  hint: string
  icon: WebAIProviderIcon
  builtin?: boolean
}

export const BUILTIN_WEB_AI_PROVIDERS: readonly WebAIProvider[] = [
  {
    id: 'chatgpt',
    name: 'ChatGPT',
    url: 'https://chatgpt.com',
    hint: '深度推理 · 联网 · 生图',
    icon: 'chatgpt',
    builtin: true,
  },
  {
    id: 'gemini',
    name: 'Gemini',
    url: 'https://gemini.google.com/app',
    hint: 'Deep Research · 生图',
    icon: 'gemini',
    builtin: true,
  },
  {
    id: 'grok',
    name: 'Grok',
    url: 'https://grok.com',
    hint: '实时搜索 · 图像创作',
    icon: 'grok',
    builtin: true,
  },
  {
    id: 'notebooklm',
    name: 'NotebookLM',
    url: 'https://notebooklm.google.com',
    hint: '多文档研读 · 笔记整理',
    icon: 'notebooklm',
    builtin: true,
  },
]

const CUSTOM_SITES_KEY = 'astrorder:web_ai_custom_sites'
const ACTIVE_PROVIDER_KEY = 'astrorder:web_ai_active_provider'
const ZOOM_MAP_KEY = 'astrorder:web_ai_zoom_map'

export const WEB_AI_ZOOM_MIN = 0.65
export const WEB_AI_ZOOM_MAX = 1.5
export const WEB_AI_ZOOM_STEP = 0.05

export function clampWebAIZoom(factor: number): number {
  if (!Number.isFinite(factor)) return 1
  const snapped = Math.round(factor * 20) / 20
  return Math.max(WEB_AI_ZOOM_MIN, Math.min(WEB_AI_ZOOM_MAX, snapped))
}

export function defaultZoomForWebAIProvider(providerId: string): number {
  return providerId === 'notebooklm' ? 0.9 : 1
}

export function loadWebAIZoomMap(): Record<string, number> {
  try {
    const raw = window.localStorage.getItem(ZOOM_MAP_KEY)
    if (!raw) return {}
    const parsed: unknown = JSON.parse(raw)
    if (!parsed || typeof parsed !== 'object') return {}
    const out: Record<string, number> = {}
    for (const [k, v] of Object.entries(parsed as Record<string, unknown>)) {
      if (typeof v === 'number' && Number.isFinite(v)) {
        out[k] = clampWebAIZoom(v)
      }
    }
    return out
  } catch {
    return {}
  }
}

export function saveWebAIZoom(providerId: string, factor: number): void {
  try {
    const next = { ...loadWebAIZoomMap(), [providerId]: clampWebAIZoom(factor) }
    window.localStorage.setItem(ZOOM_MAP_KEY, JSON.stringify(next))
  } catch {
    // Ignore storage failures.
  }
}

export interface PendingWebAIAsk {
  text: string
  providerIds?: string[]
  autoSubmit?: boolean
  createdAt: number
}

let pendingAskRequest: PendingWebAIAsk | null = null

export function queuePendingWebAIAsk(req: Omit<PendingWebAIAsk, 'createdAt'>): void {
  pendingAskRequest = { ...req, createdAt: Date.now() }
}

export function consumePendingWebAIAsk(): PendingWebAIAsk | null {
  const curr = pendingAskRequest
  pendingAskRequest = null
  if (!curr || Date.now() - curr.createdAt > 12_000) return null
  return curr
}

export function normalizeCustomWebAIUrl(raw: string): string | null {
  const trimmed = raw.trim()
  if (!trimmed) return null
  const candidate = /^https?:\/\//i.test(trimmed) ? trimmed : `https://${trimmed}`
  try {
    const parsed = new URL(candidate)
    if ((parsed.protocol !== 'https:' && parsed.protocol !== 'http:') || !parsed.hostname || parsed.username || parsed.password) {
      return null
    }
    return parsed.toString()
  } catch {
    return null
  }
}

export function slugifyCustomSlot(name: string, existingIds: ReadonlySet<string>): string {
  const ascii = name
    .toLowerCase()
    .replace(/[^a-z0-9]+/g, '-')
    .replace(/^-+|-+$/g, '')
    .slice(0, 24)
  const base = ascii ? `custom-${ascii}` : 'custom-site'
  if (!existingIds.has(base)) return base
  for (let i = 2; i < 100; i++) {
    const next = `${base}-${i}`
    if (!existingIds.has(next)) return next
  }
  return `custom-${Date.now().toString(36)}`
}

export function loadCustomWebAISites(): WebAIProvider[] {
  try {
    const raw = window.localStorage.getItem(CUSTOM_SITES_KEY)
    if (!raw) return []
    const parsed: unknown = JSON.parse(raw)
    if (!Array.isArray(parsed)) return []
    const out: WebAIProvider[] = []
    for (const item of parsed) {
      if (!item || typeof item !== 'object') continue
      const rec = item as Record<string, unknown>
      const id = typeof rec.id === 'string' && /^[a-zA-Z0-9_-]{1,48}$/.test(rec.id) ? rec.id : ''
      const name = typeof rec.name === 'string' ? rec.name.trim() : ''
      const url = typeof rec.url === 'string' ? normalizeCustomWebAIUrl(rec.url) : null
      if (!id || !name || !url) continue
      out.push({
        id,
        name: name.slice(0, 24),
        url,
        hint: '自定义网页 AI',
        icon: 'custom',
        builtin: false,
      })
    }
    return out.slice(0, 12)
  } catch {
    return []
  }
}

export function saveCustomWebAISites(sites: readonly WebAIProvider[]): void {
  try {
    const payload = sites
      .filter((s) => !s.builtin)
      .map((s) => ({ id: s.id, name: s.name, url: s.url }))
    window.localStorage.setItem(CUSTOM_SITES_KEY, JSON.stringify(payload))
  } catch {
    // Ignore storage failures in restricted contexts.
  }
}

export function loadActiveWebAIProvider(providers: readonly WebAIProvider[], fallbackId?: string): string {
  if (fallbackId && providers.some((p) => p.id === fallbackId)) return fallbackId
  try {
    const stored = window.localStorage.getItem(ACTIVE_PROVIDER_KEY)
    if (stored && providers.some((p) => p.id === stored)) return stored
  } catch {
    // Ignore storage failures.
  }
  return providers[0]?.id || 'chatgpt'
}

export function saveActiveWebAIProvider(id: string): void {
  try {
    window.localStorage.setItem(ACTIVE_PROVIDER_KEY, id)
  } catch {
    // Ignore storage failures.
  }
}

export function formatWebAIShareText(providerName: string, rawText: string, maxChars = 10000): string {
  const cleaned = rawText.replace(/\r\n/g, '\n').trim()
  if (!cleaned) return ''
  const body = cleaned.length > maxChars ? `${cleaned.slice(0, maxChars).trimEnd()}\n…（已截断）` : cleaned
  return `【来自 ${providerName} 网页参考】\n${body}\n`
}

export function formatSessionContextForWebAI(
  sessionTitle: string,
  messages: readonly Message[],
  maxChars = 2400,
): string {
  const visible = messages.filter(
    (m) => (m.role === 'user' || m.role === 'assistant') && m.kind !== 'tool' && m.kind !== 'thinking' && m.text.trim(),
  )
  const lastUser = [...visible].reverse().find((m) => m.role === 'user')
  const lastAssistant = [...visible].reverse().find((m) => m.role === 'assistant')
  const parts: string[] = []
  if (sessionTitle.trim()) parts.push(`主题：${sessionTitle.trim()}`)
  if (lastUser) parts.push(`当前问题：\n${lastUser.text.trim().slice(0, 900)}`)
  if (lastAssistant) parts.push(`当前进展摘要：\n${lastAssistant.text.trim().slice(0, 1200)}`)
  const combined = parts.join('\n\n').trim()
  return combined.length > maxChars ? `${combined.slice(0, maxChars).trimEnd()}…` : combined
}

export function dataUrlToImageFile(dataUrl: string, fileName = 'web-ai-image.png'): File | null {
  const match = /^data:(image\/[a-zA-Z0-9.+-]+);base64,([A-Za-z0-9+/=\s]+)$/.exec(dataUrl.trim())
  if (!match) return null
  const mimeType = match[1]
  const base64Body = match[2].replace(/\s+/g, '')
  try {
    const binary = atob(base64Body)
    const bytes = new Uint8Array(binary.length)
    for (let i = 0; i < binary.length; i++) {
      bytes[i] = binary.charCodeAt(i)
    }
    return new File([bytes], fileName, { type: mimeType })
  } catch {
    return null
  }
}
