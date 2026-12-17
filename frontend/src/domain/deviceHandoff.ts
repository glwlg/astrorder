import { useSyncExternalStore } from 'react'
import { isDesktopEnvironment } from '../desktop/adapter'
import { isIOSNativeShell } from './iosBridge'

export interface ActiveDeviceViewer {
  client_id: string
  device_label: string
  agent_id: string
  session_id: string
  session_title?: string
  is_local?: boolean
  updated_at?: string
}

const CLIENT_ID_STORAGE_KEY = 'astrorder:device-client-id'
let cachedClientId: string | null = null

export function getDeviceClientId(): string {
  if (cachedClientId) return cachedClientId
  try {
    const existing = sessionStorage.getItem(CLIENT_ID_STORAGE_KEY) || localStorage.getItem(CLIENT_ID_STORAGE_KEY)
    if (existing && existing.trim()) {
      cachedClientId = existing.trim()
      return cachedClientId
    }
  } catch {
    // ignore storage errors
  }
  const generated =
    typeof crypto !== 'undefined' && typeof crypto.randomUUID === 'function'
      ? `dev-${crypto.randomUUID().slice(0, 12)}`
      : `dev-${Date.now().toString(36)}-${Math.random().toString(36).slice(2, 8)}`
  cachedClientId = generated
  try {
    localStorage.setItem(CLIENT_ID_STORAGE_KEY, generated)
  } catch {
    // ignore
  }
  return generated
}

export function getDeviceLabel(): string {
  if (isIOSNativeShell()) return 'iPhone 星序'
  if (isDesktopEnvironment()) return '电脑星序桌面'
  if (typeof navigator !== 'undefined') {
    const ua = navigator.userAgent || ''
    if (/iPhone|iPad|iPod/i.test(ua)) return 'iPhone 浏览器'
    if (/Android/i.test(ua)) return '手机浏览器'
  }
  return '电脑浏览器'
}

let storeSnapshot: { viewers: ActiveDeviceViewer[]; version: number } = { viewers: [], version: 0 }
const dismissedKeys = new Set<string>()
const listeners = new Set<() => void>()

function emitChange() {
  listeners.forEach((fn) => fn())
}

export function setActiveDeviceViewers(viewers: ActiveDeviceViewer[]): void {
  const next = Array.isArray(viewers) ? viewers : []
  const prevSig = storeSnapshot.viewers
    .map((v) => `${v.client_id}|${v.agent_id}|${v.session_id}|${v.session_title || ''}`)
    .join(';')
  const nextSig = next
    .map((v) => `${v.client_id}|${v.agent_id}|${v.session_id}|${v.session_title || ''}`)
    .join(';')
  if (prevSig === nextSig) return
  storeSnapshot = { viewers: next, version: storeSnapshot.version + 1 }
  emitChange()
}

export function dismissDeviceHandoff(viewer: ActiveDeviceViewer): void {
  dismissedKeys.add(`${viewer.client_id}::${viewer.agent_id}::${viewer.session_id}`)
  storeSnapshot = { viewers: storeSnapshot.viewers, version: storeSnapshot.version + 1 }
  emitChange()
}

export function resetDeviceHandoffForTests(): void {
  dismissedKeys.clear()
  cachedClientId = null
  storeSnapshot = { viewers: [], version: storeSnapshot.version + 1 }
  emitChange()
}

function subscribe(listener: () => void): () => void {
  listeners.add(listener)
  return () => {
    listeners.delete(listener)
  }
}

function getSnapshot() {
  return storeSnapshot
}

/**
 * Returns the most recent OTHER device's active session when it differs from the
 * currently viewed session on this device (Apple Handoff-style cross-device jump).
 */
export function useDeviceHandoffCandidate(
  currentAgentId?: string | null,
  currentSessionId?: string | null,
): ActiveDeviceViewer | null {
  const { viewers } = useSyncExternalStore(subscribe, getSnapshot, getSnapshot)
  const selfId = getDeviceClientId()
  for (const viewer of viewers) {
    if (!viewer.client_id || viewer.client_id === selfId) continue
    if (!viewer.agent_id || !viewer.session_id) continue
    if (viewer.agent_id === currentAgentId && viewer.session_id === currentSessionId) continue
    const dismissKey = `${viewer.client_id}::${viewer.agent_id}::${viewer.session_id}`
    if (dismissedKeys.has(dismissKey)) continue
    return viewer
  }
  return null
}
