import type { Message } from '../../domain/types'
import { scopeKey } from '../../domain/semantics'

const INDEX_STORAGE_KEY = 'astrorder:mobile-msg-snapshots:index:v1'
const ITEM_STORAGE_PREFIX = 'astrorder:mobile-msg-snapshot:v1:'
const MAX_CACHED_SESSIONS = 10
const MAX_CACHED_MESSAGES = 30
const MAX_MESSAGE_TEXT_CHARS = 8000
const MAX_SCROLL_MEMORY = 40

interface SnapshotRecord {
  updatedAt: number
  items: Message[]
}

export interface SessionScrollState {
  scrollTop: number
  following: boolean
}

const scrollStateMap = new Map<string, SessionScrollState>()
const saveTimers = new Map<string, number>()

export function saveSessionScrollState(key: string, state: SessionScrollState): void {
  if (!key) return
  if (scrollStateMap.has(key)) {
    scrollStateMap.delete(key)
  }
  scrollStateMap.set(key, {
    scrollTop: Math.max(0, Math.round(state.scrollTop)),
    following: Boolean(state.following),
  })
  while (scrollStateMap.size > MAX_SCROLL_MEMORY) {
    const oldest = scrollStateMap.keys().next().value
    if (oldest !== undefined) scrollStateMap.delete(oldest)
    else break
  }
}

export function readSessionScrollState(key: string): SessionScrollState | null {
  if (!key) return null
  return scrollStateMap.get(key) ?? null
}

export function clearSessionScrollStatesForTests(): void {
  scrollStateMap.clear()
}

function readIndex(): string[] {
  if (typeof localStorage === 'undefined') return []
  try {
    const raw = localStorage.getItem(INDEX_STORAGE_KEY)
    if (!raw) return []
    const parsed = JSON.parse(raw)
    return Array.isArray(parsed) ? parsed.filter((v): v is string => typeof v === 'string') : []
  } catch {
    return []
  }
}

function writeIndex(keys: string[]): void {
  if (typeof localStorage === 'undefined') return
  try {
    localStorage.setItem(INDEX_STORAGE_KEY, JSON.stringify(keys))
  } catch {
    // ignore quota errors
  }
}

function trimMessageForSnapshot(message: Message): Message {
  const text =
    message.text.length > MAX_MESSAGE_TEXT_CHARS
      ? `${message.text.slice(0, MAX_MESSAGE_TEXT_CHARS)}\n…`
      : message.text
  return {
    ...message,
    text,
    tool: message.tool ? { name: message.tool.name, status: message.tool.status } : null,
  }
}

export function saveSessionSnapshotNow(agentId: string, sessionId: string, messages: readonly Message[]): void {
  if (typeof localStorage === 'undefined' || !agentId || !sessionId) return
  const key = scopeKey(agentId, sessionId)
  const persisted = messages.filter((m) => !m.id.startsWith('optimistic-'))
  if (persisted.length === 0) return

  const tail = persisted.slice(-MAX_CACHED_MESSAGES).map(trimMessageForSnapshot)
  const record: SnapshotRecord = { updatedAt: Date.now(), items: tail }

  try {
    const existing = readIndex().filter((k) => k !== key)
    const nextIndex = [key, ...existing]
    while (nextIndex.length > MAX_CACHED_SESSIONS) {
      const evicted = nextIndex.pop()
      if (evicted) {
        try {
          localStorage.removeItem(`${ITEM_STORAGE_PREFIX}${evicted}`)
        } catch {
          // ignore
        }
      }
    }
    localStorage.setItem(`${ITEM_STORAGE_PREFIX}${key}`, JSON.stringify(record))
    writeIndex(nextIndex)
  } catch {
    // On storage quota pressure, prune oldest snapshots and fail quietly.
    try {
      const existing = readIndex()
      while (existing.length > 2) {
        const evicted = existing.pop()
        if (evicted) localStorage.removeItem(`${ITEM_STORAGE_PREFIX}${evicted}`)
      }
      writeIndex(existing)
    } catch {
      // ignore
    }
  }
}

export function scheduleSaveSessionSnapshot(agentId: string, sessionId: string, messages: readonly Message[]): void {
  if (typeof window === 'undefined' || !agentId || !sessionId || messages.length === 0) return
  const key = scopeKey(agentId, sessionId)
  const prev = saveTimers.get(key)
  if (prev !== undefined) window.clearTimeout(prev)
  const snapshotRef = messages
  const timer = window.setTimeout(() => {
    saveTimers.delete(key)
    saveSessionSnapshotNow(agentId, sessionId, snapshotRef)
  }, 600)
  saveTimers.set(key, timer)
}

export function readSessionSnapshot(agentId: string, sessionId: string): Message[] | null {
  if (typeof localStorage === 'undefined' || !agentId || !sessionId) return null
  const key = scopeKey(agentId, sessionId)
  try {
    const raw = localStorage.getItem(`${ITEM_STORAGE_PREFIX}${key}`)
    if (!raw) return null
    const parsed = JSON.parse(raw) as Partial<SnapshotRecord>
    if (!parsed || !Array.isArray(parsed.items) || parsed.items.length === 0) return null
    return parsed.items as Message[]
  } catch {
    return null
  }
}
