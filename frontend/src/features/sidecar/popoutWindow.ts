import { notifications } from '@mantine/notifications'
import type { Session } from '../../domain/types'
import type { SidecarTab } from './sidecarStore'

const POPOUT_STORAGE_PREFIX = 'astrorder:popout:v1:'
const POPOUT_TTL_MS = 24 * 60 * 60 * 1000
const MAX_STORED_POPOUTS = 40

export const SHARED_POPOUT_WINDOW_KEY = 'shared-workbench'
export const SHARED_POPOUT_BROWSER_TARGET = 'astrorder-popout-shared'
export const SHARED_POPOUT_CHANNEL = 'astrorder:popout-shared'
export const POPOUT_TITLE_EVENT = 'astrorder:popout-title'
export const POPOUT_LOAD_EVENT = 'astrorder:popout-load'

export interface SharedPopoutChannelMessage {
  type: 'open' | 'ack'
  token: string
  path?: string
  title?: string
}

export interface PopoutSessionSnapshot {
  id: string
  agent_id: string
  title?: string
  workspace?: string | null
  connection_id?: string | null
  project_id?: string | null
  project_name?: string | null
  worktree_root_workspace?: string | null
  worktree_branch?: string | null
  status?: Session['status']
  control_state?: Session['control_state']
  updated_at?: string
}

export interface PopoutGroupContext {
  groupId: string
  groupName: string
}

export interface PopoutPayload {
  id: string
  tab: SidecarTab
  session?: PopoutSessionSnapshot | null
  groupContext?: PopoutGroupContext | null
  createdAt: number
}

export interface OpenPopoutOptions {
  session?: Session | PopoutSessionSnapshot | null
  /**
   * Logical desktop window slot. Defaults to SHARED_POPOUT_WINDOW_KEY so multiple
   * documents/panels reuse one multi-tab popout window instead of spawning one
   * OS window per file. Pass a unique key to deliberately detach a separate window.
   */
  windowKey?: string
  groupContext?: PopoutGroupContext | null
  width?: number
  height?: number
}

export type OpenPopoutResult = 'desktop' | 'browser' | 'fallback'

interface DesktopPopupBridge {
  openPopupWindow?: (opts: {
    key?: string
    path: string
    title?: string
    width?: number
    height?: number
  }) => Promise<void>
}

function getStorage(): Storage | null {
  try {
    if (typeof window !== 'undefined' && window.localStorage) {
      return window.localStorage
    }
  } catch {
    // Storage may be unavailable in privacy-restricted frames.
  }
  return null
}

function makePopoutToken(): string {
  if (typeof crypto !== 'undefined' && typeof crypto.randomUUID === 'function') {
    return crypto.randomUUID().replace(/-/g, '').slice(0, 16)
  }
  return `${Date.now().toString(36)}${Math.random().toString(36).slice(2, 10)}`
}

export function snapshotPopoutSession(
  session?: Session | PopoutSessionSnapshot | null,
): PopoutSessionSnapshot | null {
  if (!session?.id || !session?.agent_id) return null
  return {
    id: session.id,
    agent_id: session.agent_id,
    title: session.title,
    workspace: session.workspace ?? null,
    connection_id: session.connection_id ?? null,
    project_id: session.project_id ?? null,
    project_name: session.project_name ?? null,
    worktree_root_workspace: session.worktree_root_workspace ?? null,
    worktree_branch: session.worktree_branch ?? null,
    status: session.status,
    control_state: session.control_state,
    updated_at: session.updated_at,
  }
}

export function resolvePopoutWindowTitle(tab: SidecarTab): string {
  const raw = (tab.title || tab.artifact?.name || '').trim()
  return raw || '独立窗口'
}

function pruneStoredPopouts(storage: Storage, now: number): void {
  try {
    const entries: Array<{ key: string; createdAt: number }> = []
    for (let i = 0; i < storage.length; i += 1) {
      const key = storage.key(i)
      if (!key || !key.startsWith(POPOUT_STORAGE_PREFIX)) continue
      const raw = storage.getItem(key)
      if (!raw) {
        entries.push({ key, createdAt: 0 })
        continue
      }
      try {
        const parsed = JSON.parse(raw) as Partial<PopoutPayload>
        const createdAt = typeof parsed.createdAt === 'number' ? parsed.createdAt : 0
        if (!createdAt || now - createdAt > POPOUT_TTL_MS) {
          storage.removeItem(key)
        } else {
          entries.push({ key, createdAt })
        }
      } catch {
        storage.removeItem(key)
      }
    }
    if (entries.length > MAX_STORED_POPOUTS) {
      entries.sort((a, b) => a.createdAt - b.createdAt)
      const removeCount = entries.length - MAX_STORED_POPOUTS
      for (let i = 0; i < removeCount; i += 1) {
        storage.removeItem(entries[i].key)
      }
    }
  } catch {
    // Ignore cleanup errors.
  }
}

export function savePopoutPayload(
  tab: SidecarTab,
  opts: OpenPopoutOptions = {},
): PopoutPayload {
  const now = Date.now()
  const payload: PopoutPayload = {
    id: makePopoutToken(),
    tab,
    session: snapshotPopoutSession(opts.session),
    groupContext: opts.groupContext ?? null,
    createdAt: now,
  }
  const storage = getStorage()
  if (storage) {
    pruneStoredPopouts(storage, now)
    try {
      storage.setItem(`${POPOUT_STORAGE_PREFIX}${payload.id}`, JSON.stringify(payload))
    } catch {
      // Best effort if storage quota is tight.
    }
  }
  return payload
}

export function loadPopoutPayload(token?: string | null): PopoutPayload | null {
  const clean = (token || '').trim()
  if (!clean) return null
  const storage = getStorage()
  if (!storage) return null
  try {
    const raw = storage.getItem(`${POPOUT_STORAGE_PREFIX}${clean}`)
    if (!raw) return null
    const parsed = JSON.parse(raw) as Partial<PopoutPayload>
    if (!parsed || typeof parsed !== 'object' || !parsed.tab || typeof parsed.tab !== 'object') {
      return null
    }
    return {
      id: typeof parsed.id === 'string' ? parsed.id : clean,
      tab: parsed.tab as SidecarTab,
      session: parsed.session ?? null,
      groupContext: parsed.groupContext ?? null,
      createdAt: typeof parsed.createdAt === 'number' ? parsed.createdAt : Date.now(),
    }
  } catch {
    return null
  }
}

export function buildPopoutPath(token: string, title: string, shared = true): string {
  const params = new URLSearchParams()
  params.set('id', token)
  if (title.trim()) {
    params.set('title', title.trim())
  }
  if (!shared) {
    params.set('detached', '1')
  }
  return `/popout?${params.toString()}`
}

export function extractPopoutTokenFromPath(rawPath: string): string | null {
  try {
    const parsed = new URL(rawPath, typeof window !== 'undefined' ? window.location.origin : 'http://localhost')
    return parsed.searchParams.get('id')
  } catch {
    return null
  }
}

function tryDeliverToSharedBrowserPopout(
  token: string,
  path: string,
  title: string,
): Promise<boolean> {
  if (typeof BroadcastChannel === 'undefined') return Promise.resolve(false)
  return new Promise<boolean>((resolve) => {
    let settled = false
    let channel: BroadcastChannel | null = null
    const finish = (acked: boolean) => {
      if (settled) return
      settled = true
      window.clearTimeout(timer)
      if (channel) {
        channel.removeEventListener('message', onMessage)
        channel.close()
      }
      resolve(acked)
    }
    const onMessage = (event: MessageEvent<SharedPopoutChannelMessage>) => {
      if (event.data?.type === 'ack' && event.data.token === token) {
        finish(true)
      }
    }
    const timer = window.setTimeout(() => finish(false), 80)
    try {
      channel = new BroadcastChannel(SHARED_POPOUT_CHANNEL)
      channel.addEventListener('message', onMessage)
      const msg: SharedPopoutChannelMessage = { type: 'open', token, path, title }
      channel.postMessage(msg)
    } catch {
      finish(false)
    }
  })
}

export async function openSidecarTabInPopout(
  tab: SidecarTab,
  opts: OpenPopoutOptions = {},
): Promise<OpenPopoutResult> {
  const title = resolvePopoutWindowTitle(tab)
  const windowKey = opts.windowKey ?? SHARED_POPOUT_WINDOW_KEY
  const isShared = windowKey === SHARED_POPOUT_WINDOW_KEY
  const payload = savePopoutPayload(tab, opts)
  const path = buildPopoutPath(payload.id, title, isShared)
  const width = opts.width ?? 1180
  const height = opts.height ?? 820

  const desktop =
    typeof window !== 'undefined'
      ? (window as unknown as { astrorderDesktop?: DesktopPopupBridge }).astrorderDesktop
      : undefined

  if (desktop?.openPopupWindow) {
    try {
      await desktop.openPopupWindow({
        key: windowKey,
        path,
        title,
        width,
        height,
      })
      return 'desktop'
    } catch (error) {
      const message = error instanceof Error ? error.message : '无法打开独立窗口'
      notifications.show({ color: 'yellow', message })
      return 'fallback'
    }
  }

  if (typeof window !== 'undefined') {
    if (isShared) {
      const delivered = await tryDeliverToSharedBrowserPopout(payload.id, path, title)
      if (delivered) {
        return 'browser'
      }
    }
    if (typeof window.open === 'function') {
      const features = `width=${width},height=${height},menubar=no,toolbar=no,location=no,status=no,resizable=yes,scrollbars=yes`
      const target = isShared ? SHARED_POPOUT_BROWSER_TARGET : '_blank'
      const opened = window.open(path, target, features)
      if (opened) {
        try {
          opened.focus()
        } catch {
          // Ignore cross-context focus errors.
        }
        return 'browser'
      }
    }
  }

  return 'fallback'
}
