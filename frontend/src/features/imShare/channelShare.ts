import { useCallback, useEffect, useState, useSyncExternalStore } from 'react'
import { notifications } from '@mantine/notifications'
import { authenticatedApiFetch } from '../../api/client'
import { useExtensionStore } from '../extensions/extensionStore'

export const IM_BRIDGE_PLUGIN_ID = 'im-bridge'
export const IM_BINDINGS_CHANGED_EVENT = 'astrorder:im-bindings-changed'
const BOUND_SESSIONS_STORAGE_KEY = 'astrorder:im-bound-sessions'

export interface ImShareTarget {
  channel: 'wechat' | 'dingtalk' | 'telegram'
  label: string
  short_label: string
  enabled: boolean
  configured: boolean
  ready: boolean
  state: string
  context_primed?: boolean
  default_target?: string
}

export interface ImSharePayload {
  kind?: 'auto' | 'image' | 'file' | 'text' | 'qr'
  sourceUrl?: string
  filePath?: string
  attachmentId?: string
  fileName?: string
  text?: string
  caption?: string
  workspace?: string | null
  connectionId?: string | null
  sessionId?: string | null
  agentId?: string | null
}

export interface ImShareResult {
  ok: boolean
  queued?: boolean
  kind?: string
  hint?: string
  deliveries?: Array<{
    channel: string
    target: string
    ok: boolean
    queued?: boolean
    needs_wechat_ping?: boolean
    message?: string
    error?: string
  }>
}

const CACHE_TTL_MS = 12_000
const EMPTY_BOUND_KEYS: ReadonlySet<string> = new Set()
let cachedTargets: ImShareTarget[] | null = null
let cachedAt = 0
let inFlightPromise: Promise<ImShareTarget[]> | null = null
let lastRefreshSignal = 0
let cachedBoundKeys: ReadonlySet<string> = readStoredBoundKeys()
const boundKeyListeners = new Set<() => void>()

function readStoredBoundKeys(): ReadonlySet<string> {
  if (typeof localStorage === 'undefined') return EMPTY_BOUND_KEYS
  try {
    const raw = localStorage.getItem(BOUND_SESSIONS_STORAGE_KEY)
    if (!raw) return EMPTY_BOUND_KEYS
    const parsed = JSON.parse(raw)
    if (!Array.isArray(parsed) || parsed.length === 0) return EMPTY_BOUND_KEYS
    const cleaned = parsed
      .filter((entry): entry is string => typeof entry === 'string')
      .map((entry) => entry.trim())
      .filter(Boolean)
    return cleaned.length > 0 ? new Set(cleaned) : EMPTY_BOUND_KEYS
  } catch {
    return EMPTY_BOUND_KEYS
  }
}

function setsEqual(a: ReadonlySet<string>, b: ReadonlySet<string>): boolean {
  if (a.size !== b.size) return false
  for (const v of a) {
    if (!b.has(v)) return false
  }
  return true
}

function updateCachedBoundKeys(keys: readonly string[], persist = true): void {
  const cleaned = keys.map((k) => k.trim()).filter(Boolean)
  const next: ReadonlySet<string> = cleaned.length > 0 ? new Set(cleaned) : EMPTY_BOUND_KEYS
  if (setsEqual(cachedBoundKeys, next)) return
  cachedBoundKeys = next
  if (persist && typeof localStorage !== 'undefined') {
    try {
      if (next.size === 0) {
        localStorage.removeItem(BOUND_SESSIONS_STORAGE_KEY)
      } else {
        localStorage.setItem(BOUND_SESSIONS_STORAGE_KEY, JSON.stringify([...next]))
      }
    } catch {}
  }
  for (const listener of boundKeyListeners) {
    listener()
  }
}

function subscribeBoundKeys(listener: () => void): () => void {
  boundKeyListeners.add(listener)
  return () => {
    boundKeyListeners.delete(listener)
  }
}

function getBoundKeysSnapshot(): ReadonlySet<string> {
  return cachedBoundKeys
}

export function resetImShareCache(): void {
  cachedTargets = null
  cachedAt = 0
  inFlightPromise = null
  lastRefreshSignal = 0
  cachedBoundKeys = readStoredBoundKeys()
  for (const listener of boundKeyListeners) {
    listener()
  }
}

export async function fetchImShareTargets(force = false): Promise<ImShareTarget[]> {
  const now = Date.now()
  if (!force && cachedTargets && now - cachedAt < CACHE_TTL_MS) {
    return cachedTargets
  }
  if (inFlightPromise) {
    return inFlightPromise
  }
  inFlightPromise = (async () => {
    try {
      const resp = await authenticatedApiFetch('/api/v1/ext/im-bridge/share-targets', {
        method: 'GET',
      })
      if (!resp.ok) {
        if (resp.status === 403 || resp.status === 404) {
          updateCachedBoundKeys([])
        }
        return cachedTargets || []
      }
      const data = (await resp.json()) as {
        targets?: ImShareTarget[]
        bound_session_keys?: unknown
      }
      const list = Array.isArray(data?.targets) ? data.targets : []
      if (Array.isArray(data?.bound_session_keys)) {
        const bound = data.bound_session_keys.filter(
          (entry): entry is string => typeof entry === 'string',
        )
        updateCachedBoundKeys(bound)
      }
      cachedTargets = list
      cachedAt = Date.now()
      return list
    } catch {
      return cachedTargets || []
    } finally {
      inFlightPromise = null
    }
  })()
  return inFlightPromise
}

async function blobUrlToDataUrl(blobUrl: string): Promise<string> {
  const resp = await fetch(blobUrl)
  const blob = await resp.blob()
  return await new Promise<string>((resolve, reject) => {
    const reader = new FileReader()
    reader.onload = () => resolve(typeof reader.result === 'string' ? reader.result : '')
    reader.onerror = () => reject(new Error('读取本地内容失败'))
    reader.readAsDataURL(blob)
  })
}

export function channelShortLabel(channel: string): string {
  if (channel === 'wechat') return '微信'
  if (channel === 'dingtalk') return '钉钉'
  if (channel === 'telegram') return 'Telegram'
  if (channel === 'all') return '全部已连通道'
  return channel
}

export function isShareableArtifact(artifact?: { readUrl?: string; name?: string; path?: string } | null): boolean {
  if (!artifact?.readUrl) return false
  return /^\/api\/v1\/(?:files\/raw|attachments\/)/i.test(artifact.readUrl.trim())
}

export function payloadFromArtifact(
  artifact: { readUrl: string; name?: string; path?: string; sessionId?: string; agentId?: string; connectionId?: string },
  session?: { workspace?: string | null; connection_id?: string | null; id?: string; agent_id?: string } | null,
): ImSharePayload {
  return {
    kind: 'auto',
    sourceUrl: artifact.readUrl,
    filePath: artifact.path || undefined,
    fileName: artifact.name || undefined,
    workspace: session?.workspace || undefined,
    connectionId: artifact.connectionId || session?.connection_id || undefined,
    sessionId: artifact.sessionId || session?.id || undefined,
    agentId: artifact.agentId || session?.agent_id || undefined,
  }
}

export function navigateToImBridgeSettings(): void {
  const isMobile = typeof window !== 'undefined' && window.location.pathname.startsWith('/mobile')
  const to = isMobile ? '/mobile/ext-page/im-bridge/imBridge' : '/im-bridge'
  window.dispatchEvent(new CustomEvent('astrorder:navigate', { detail: { to } }))
}

export async function shareToChannel(
  channel: string,
  payload: ImSharePayload,
  options?: { silent?: boolean },
): Promise<ImShareResult> {
  let sourceUrl = (payload.sourceUrl || '').trim()
  let dataBase64 = ''

  if (sourceUrl.startsWith('blob:')) {
    dataBase64 = await blobUrlToDataUrl(sourceUrl)
    sourceUrl = ''
  } else if (sourceUrl.startsWith('data:')) {
    dataBase64 = sourceUrl
    sourceUrl = ''
  }

  const body: Record<string, unknown> = {
    channel,
    kind: payload.kind || 'auto',
    queue_on_miss: true,
  }
  if (sourceUrl) body.source_url = sourceUrl
  if (dataBase64) body.data_base64 = dataBase64
  if (payload.filePath?.trim()) body.file_path = payload.filePath.trim()
  if (payload.attachmentId?.trim()) body.attachment_id = payload.attachmentId.trim()
  if (payload.fileName?.trim()) body.file_name = payload.fileName.trim()
  if (payload.text?.trim()) body.text = payload.text.trim()
  if (payload.caption?.trim()) body.caption = payload.caption.trim()
  if (payload.workspace?.trim()) body.workspace = payload.workspace.trim()
  if (payload.connectionId?.trim()) body.connection_id = payload.connectionId.trim()
  if (payload.sessionId?.trim()) body.session_id = payload.sessionId.trim()
  if (payload.agentId?.trim()) body.agent_id = payload.agentId.trim()

  const resp = await authenticatedApiFetch('/api/v1/ext/im-bridge/send', {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify(body),
  })
  const raw = (await resp.json().catch(() => ({}))) as ImShareResult & { detail?: string }
  if (!resp.ok) {
    const errMsg = raw.detail || `发送失败 (${resp.status})`
    if (!options?.silent) {
      notifications.show({ color: 'red', title: `发送到${channelShortLabel(channel)}失败`, message: errMsg })
    }
    throw new Error(errMsg)
  }

  if (!options?.silent) {
    if (raw.ok) {
      notifications.show({
        color: 'teal',
        title: `已发送到${channelShortLabel(channel)}`,
        message: payload.fileName ? `${payload.fileName} 已送达` : '消息已送达',
      })
    } else if (raw.queued) {
      notifications.show({
        color: 'yellow',
        title: '已加入微信待发队列',
        message: raw.hint || '在微信中给机器人发一条任意消息后将自动补发。',
      })
    } else {
      const firstErr = raw.deliveries?.find((d) => d.error)?.error || raw.hint || '发送未成功'
      notifications.show({
        color: 'red',
        title: `发送到${channelShortLabel(channel)}未成功`,
        message: firstErr,
      })
    }
  }
  return raw
}

export function useImShareTargets(active = true) {
  const pluginEnabled = useExtensionStore((state) => {
    const item = state.items.find((entry) => entry.id === IM_BRIDGE_PLUGIN_ID)
    return Boolean(item?.enabled)
  })
  const [targets, setTargets] = useState<ImShareTarget[]>(() => cachedTargets || [])
  const [loading, setLoading] = useState(false)

  const refresh = useCallback(async (force = false) => {
    if (!pluginEnabled) {
      setTargets([])
      return
    }
    setLoading(true)
    try {
      const list = await fetchImShareTargets(force)
      setTargets(list)
    } finally {
      setLoading(false)
    }
  }, [pluginEnabled])

  useEffect(() => {
    if (!pluginEnabled || !active) return
    let cancelled = false
    void fetchImShareTargets(false).then((list) => {
      if (!cancelled) setTargets(list)
    })
    return () => {
      cancelled = true
    }
  }, [pluginEnabled, active])

  const readyTargets = targets.filter((t) => t.ready)

  return {
    enabled: pluginEnabled,
    loading,
    targets,
    readyTargets,
    hasAnyReady: readyTargets.length > 0,
    refresh,
  }
}

export function useImBoundSessionKeys(refreshSignal?: number): ReadonlySet<string> {
  const pluginState = useExtensionStore((state) => {
    if (state.items.length === 0) return 'unknown' as const
    const item = state.items.find((entry) => entry.id === IM_BRIDGE_PLUGIN_ID)
    return item?.enabled ? ('enabled' as const) : ('disabled' as const)
  })
  const boundKeys = useSyncExternalStore(subscribeBoundKeys, getBoundKeysSnapshot, () => EMPTY_BOUND_KEYS)

  useEffect(() => {
    if (pluginState === 'disabled') {
      updateCachedBoundKeys([])
      return
    }
    if (pluginState !== 'enabled') return
    void fetchImShareTargets(false)
  }, [pluginState])

  useEffect(() => {
    if (pluginState !== 'enabled' || !refreshSignal || refreshSignal <= lastRefreshSignal) return
    lastRefreshSignal = refreshSignal
    void fetchImShareTargets(true)
  }, [pluginState, refreshSignal])

  useEffect(() => {
    if (typeof window === 'undefined') return
    const onStorage = (event: StorageEvent) => {
      if (event.key !== BOUND_SESSIONS_STORAGE_KEY) return
      updateCachedBoundKeys([...readStoredBoundKeys()], false)
    }
    const onBindingsChanged = () => {
      if (pluginState === 'enabled') {
        void fetchImShareTargets(true)
      }
    }
    const onVisibleRefresh = () => {
      if (pluginState === 'enabled' && document.visibilityState === 'visible') {
        void fetchImShareTargets(false)
      }
    }
    window.addEventListener('storage', onStorage)
    window.addEventListener(IM_BINDINGS_CHANGED_EVENT, onBindingsChanged)
    window.addEventListener('focus', onVisibleRefresh)
    document.addEventListener('visibilitychange', onVisibleRefresh)
    return () => {
      window.removeEventListener('storage', onStorage)
      window.removeEventListener(IM_BINDINGS_CHANGED_EVENT, onBindingsChanged)
      window.removeEventListener('focus', onVisibleRefresh)
      document.removeEventListener('visibilitychange', onVisibleRefresh)
    }
  }, [pluginState])

  return pluginState === 'disabled' ? EMPTY_BOUND_KEYS : boundKeys
}
