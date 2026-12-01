import { useEffect, useRef, useState } from 'react'
import { scopeKey } from '../../domain/semantics'
import type { DraftState } from '../../domain/types'
import { useAstrorderStore } from '../../state/store'
import { ApiError, authenticatedApiFetch, request } from '../../api/client'

const DATABASE = 'astrorder:drafts'
const STORE = 'drafts'
const TEXT_PREFIX = 'astrorder:draft:'
const EMPTY_DRAFT: DraftState = { text: '', attachments: [], sessionRefs: [] }
const writes = new Map<string, Promise<void>>()

function hasIndexedDb(): boolean {
  return typeof indexedDB !== 'undefined'
}

let dbPromise: Promise<IDBDatabase> | null = null

function open(): Promise<IDBDatabase> {
  if (dbPromise) return dbPromise
  const pending = new Promise<IDBDatabase>((resolve, reject) => {
    const request = indexedDB.open(DATABASE, 1)
    request.onupgradeneeded = () => request.result.createObjectStore(STORE)
    request.onsuccess = () => {
      const db = request.result
      db.onversionchange = () => {
        db.close()
        if (dbPromise === pending) dbPromise = null
      }
      db.onclose = () => {
        if (dbPromise === pending) dbPromise = null
      }
      resolve(db)
    }
    request.onerror = () => {
      if (dbPromise === pending) dbPromise = null
      reject(request.error)
    }
  })
  dbPromise = pending
  return pending
}

async function transact<T>(mode: IDBTransactionMode, run: (store: IDBObjectStore) => IDBRequest<T>): Promise<T> {
  const db = await open()
  return await new Promise<T>((resolve, reject) => {
    let transaction: IDBTransaction
    try {
      transaction = db.transaction(STORE, mode)
    } catch (error) {
      dbPromise = null
      reject(error)
      return
    }
    const request = run(transaction.objectStore(STORE))
    let result: T
    request.onsuccess = () => { result = request.result }
    request.onerror = () => reject(request.error)
    transaction.oncomplete = () => resolve(result)
    transaction.onerror = () => reject(transaction.error)
    transaction.onabort = () => reject(transaction.error)
  })
}

function queueWrite(key: string, write: () => Promise<unknown>): Promise<void> {
  const next = (writes.get(key) || Promise.resolve()).catch(() => undefined).then(write).then(() => undefined)
  writes.set(key, next)
  return next.finally(() => { if (writes.get(key) === next) writes.delete(key) })
}

export const draftStorage = {
  async load(key: string) {
    await writes.get(key)?.catch(() => undefined)
    const stored = hasIndexedDb() ? await transact<DraftState | undefined>('readonly', store => store.get(key)) : undefined
    let text: string | null = null
    try { text = localStorage.getItem(TEXT_PREFIX + key) } catch { /* IndexedDB remains authoritative. */ }
    if (!text) return stored
    try {
      const plain = JSON.parse(text) as Pick<DraftState, 'text' | 'sessionRefs'>
      return { ...(stored || EMPTY_DRAFT), ...plain }
    } catch {
      return stored
    }
  },
  save(key: string, draft: DraftState) {
    try { localStorage.setItem(TEXT_PREFIX + key, JSON.stringify({ text: draft.text, sessionRefs: draft.sessionRefs || [] })) } catch { /* IndexedDB still stores the complete draft. */ }
    return hasIndexedDb() ? queueWrite(key, () => transact<IDBValidKey>('readwrite', store => store.put(draft, key))) : Promise.resolve()
  },
  remove(key: string) {
    try { localStorage.removeItem(TEXT_PREFIX + key) } catch { /* IndexedDB removal still proceeds. */ }
    return hasIndexedDb() ? queueWrite(key, () => transact<undefined>('readwrite', store => store.delete(key))) : Promise.resolve()
  },
}

export interface StashedDraft {
  id: string
  savedAt: string
  draft: DraftState
  sourceSessionTitle?: string
}

// Kept separately from the active draft, so sending or clearing the composer
// never removes explicitly stashed text and File bytes.
const legacyDraftShelfStorage = {
  async load(key: string): Promise<StashedDraft[]> {
    if (!hasIndexedDb()) return []
    const storageKey = `shelf:${key}`
    await writes.get(storageKey)?.catch(() => undefined)
    return await transact<StashedDraft[] | undefined>('readonly', store => store.get(storageKey)) || []
  },
  save(key: string, entries: StashedDraft[]): Promise<void> {
    if (!hasIndexedDb()) return Promise.reject(new Error('无法暂存草稿：本地存储不可用，输入内容已保留。'))
    const storageKey = `shelf:${key}`
    return queueWrite(storageKey, async () => {
      // Materialize disk-backed Files before storing; WebView File handles may
      // otherwise stop being readable after a reload or source-file change.
      const snapshots = await Promise.all(entries.map(async entry => ({
        ...entry,
        draft: {
          ...entry.draft,
          attachments: await Promise.all(entry.draft.attachments.map(async item => ({
            ...item,
            file: item.attachment ? item.file : new File([await item.file.arrayBuffer()], item.file.name, { type: item.file.type, lastModified: item.file.lastModified }),
          }))),
        },
      })))
      await transact<IDBValidKey>('readwrite', store => store.put(snapshots, storageKey))
    })
  },
}

type StoredFile = { name: string; type: string; lastModified: number; data: string }
type StoredEntry = Omit<StashedDraft, 'draft'> & { draft: Omit<DraftState, 'attachments'> & { attachments: Array<Omit<DraftState['attachments'][number], 'file'> & { file: StoredFile }> } }
type ShelfResponse = { revision: number; entries: StoredEntry[] }
type ShelfMetaResponse = { revision: number; count?: number; entries?: StoredEntry[] }
const MAX_CACHED_SHELVES = 8
const revisions = new Map<string, number>()
const shelfCache = new Map<string, { revision: number; entries: StashedDraft[] }>()
const legacyMigratedScopes = new Set<string>()
const remoteLegacyMigratedScopes = new Set<string>()
const shelfPath = (key: string) => `/draft-shelf?scope=${encodeURIComponent(key)}`
const shelfMetaPath = (key: string) => `/draft-shelf?scope=${encodeURIComponent(key)}&meta=1`

function notifyShelfChanged(key: string, entries: StashedDraft[]): void {
  if (typeof window === 'undefined') return
  window.dispatchEvent(new CustomEvent('astrorder:draft-shelf-changed', { detail: { scope: key, entries } }))
}

function putShelfCache(key: string, revision: number, entries: StashedDraft[]): void {
  shelfCache.delete(key)
  shelfCache.set(key, { revision, entries })
  if (shelfCache.size > MAX_CACHED_SHELVES) {
    const oldest = shelfCache.keys().next().value
    if (oldest !== undefined) shelfCache.delete(oldest)
  }
}

async function encodeEntries(entries: StashedDraft[]): Promise<StoredEntry[]> {
  return Promise.all(entries.map(async row => ({ ...row, draft: { ...row.draft, attachments: await Promise.all(row.draft.attachments.map(async item => {
    let bytes: Uint8Array
    if (item.attachment) {
      const response = await authenticatedApiFetch(item.attachment.url)
      if (!response.ok) throw new Error('无法保存草稿附件，输入内容已保留。')
      bytes = new Uint8Array(await response.arrayBuffer())
    } else bytes = new Uint8Array(await item.file.arrayBuffer())
    let binary = ''
    for (let offset = 0; offset < bytes.length; offset += 32768) binary += String.fromCharCode(...bytes.subarray(offset, offset + 32768))
    return { ...item, file: { name: item.file.name, type: item.file.type, lastModified: item.file.lastModified, data: btoa(binary) } }
  })) } })))
}

function decodeEntries(entries: StoredEntry[]): StashedDraft[] {
  return entries.map(row => ({ ...row, draft: { ...row.draft, attachments: row.draft.attachments.map(item => {
    const bytes = Uint8Array.from(atob(item.file.data), char => char.charCodeAt(0))
    return { ...item, file: new File([bytes], item.file.name, { type: item.file.type, lastModified: item.file.lastModified }) }
  }) } }))
}

export const draftShelfStorage = {
  async load(key: string, legacyKeys?: readonly string[]): Promise<StashedDraft[]> {
    await writes.get(`remote-shelf:${key}`)?.catch(() => undefined)
    const pendingRemoteLegacyKeys = (legacyKeys || []).filter(
      (legacyKey) => Boolean(legacyKey) && legacyKey !== key && !remoteLegacyMigratedScopes.has(legacyKey),
    )
    const legacy = legacyMigratedScopes.has(key) ? [] : await legacyDraftShelfStorage.load(key)

    // Collect any legacy session-level stashed entries (remote SQLite + local IndexedDB)
    // and seamlessly migrate them into the project-level shelf once.
    const remoteLegacySources: Array<{ scope: string; revision: number; entries: StoredEntry[]; hadLocal: boolean }> = []
    for (const legacyKey of pendingRemoteLegacyKeys) {
      try {
        const localLegacy = legacyMigratedScopes.has(legacyKey) ? [] : await legacyDraftShelfStorage.load(legacyKey)
        const legacyMeta = await request<ShelfMetaResponse>(shelfMetaPath(legacyKey))
        let remoteEntries: StoredEntry[] = []
        let remoteRevision = legacyMeta.revision
        if (Array.isArray(legacyMeta.entries)) {
          remoteEntries = legacyMeta.entries
        } else if (legacyMeta.count && legacyMeta.count > 0) {
          const full = await request<ShelfResponse>(shelfPath(legacyKey))
          remoteEntries = full.entries
          remoteRevision = full.revision
        }
        const localEncoded = localLegacy.length > 0 ? await encodeEntries(localLegacy) : []
        const combined = [...remoteEntries]
        for (const item of localEncoded) {
          if (!combined.some((saved) => saved.id === item.id)) combined.push(item)
        }
        if (combined.length > 0) {
          remoteLegacySources.push({
            scope: legacyKey,
            revision: remoteRevision,
            entries: combined,
            hadLocal: localLegacy.length > 0,
          })
        } else {
          remoteLegacyMigratedScopes.add(legacyKey)
          legacyMigratedScopes.add(legacyKey)
        }
      } catch {
        // Non-fatal: leave unmigrated so a later load can retry without losing entries.
      }
    }

    let result: ShelfResponse | null = null
    if (legacy.length === 0 && remoteLegacySources.length === 0) {
      legacyMigratedScopes.add(key)
      const meta = await request<ShelfMetaResponse>(shelfMetaPath(key))
      if (Array.isArray(meta.entries)) {
        result = { revision: meta.revision, entries: meta.entries }
      } else {
        if (meta.count === 0) {
          revisions.set(key, meta.revision)
          putShelfCache(key, meta.revision, [])
          return []
        }
        const cached = shelfCache.get(key)
        if (cached && cached.revision === meta.revision) {
          revisions.set(key, meta.revision)
          return cached.entries
        }
      }
    }
    if (!result) {
      result = await request<ShelfResponse>(shelfPath(key))
    }

    const legacyFromLocal = legacy.filter(row => !result!.entries.some(saved => saved.id === row.id))
    const legacyFromRemote = remoteLegacySources
      .flatMap(source => source.entries)
      .filter(row => !result!.entries.some(saved => saved.id === row.id))
    const mergedImports: StoredEntry[] = [
      ...(legacyFromLocal.length ? await encodeEntries(legacyFromLocal) : []),
      ...legacyFromRemote,
    ].filter((row, idx, arr) => arr.findIndex((item) => item.id === row.id) === idx)

    if (mergedImports.length) {
      try {
        result = await request<ShelfResponse>(shelfPath(key), { method: 'PUT', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify({ revision: result.revision, entries: [...mergedImports, ...result.entries] }) })
      } catch (error) {
        // A second tab may have imported first; retain local bytes and let a
        // later load retry if any entries are still missing.
        if (!(error instanceof ApiError) || error.status !== 409) throw error
        result = await request<ShelfResponse>(shelfPath(key))
        if (mergedImports.some(row => !result!.entries.some(saved => saved.id === row.id))) throw error
      }
    }
    if (legacy.length) {
      await legacyDraftShelfStorage.save(key, [])
      legacyMigratedScopes.add(key)
    }
    for (const source of remoteLegacySources) {
      try {
        if (source.entries.length > 0) {
          await request<ShelfResponse>(shelfPath(source.scope), {
            method: 'PUT',
            headers: { 'Content-Type': 'application/json' },
            body: JSON.stringify({ revision: source.revision, entries: [] }),
          })
        }
        if (source.hadLocal) {
          await legacyDraftShelfStorage.save(source.scope, [])
        }
        remoteLegacyMigratedScopes.add(source.scope)
        legacyMigratedScopes.add(source.scope)
      } catch {
        // Already safely copied into project shelf; duplicate IDs are deduplicated if retried.
      }
    }
    revisions.set(key, result.revision)
    const decoded = decodeEntries(result.entries)
    putShelfCache(key, result.revision, decoded)
    return decoded
  },
  save(key: string, entries: StashedDraft[]): Promise<void> {
    const revision = revisions.get(key)
    if (revision === undefined) return Promise.reject(new Error('草稿箱尚未载入，输入内容已保留。'))
    return queueWrite(`remote-shelf:${key}`, async () => {
      const result = await request<ShelfResponse>(shelfPath(key), { method: 'PUT', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify({ revision, entries: await encodeEntries(entries) }) })
      revisions.set(key, result.revision)
      putShelfCache(key, result.revision, entries)
      notifyShelfChanged(key, entries)
    })
  },
}

function hasContent(draft: DraftState | undefined): boolean {
  return Boolean(draft && (draft.text || draft.attachments.length || draft.sessionRefs?.length))
}

export function usePersistentDraft(agentId: string, sessionId: string) {
  const key = agentId && sessionId ? scopeKey(agentId, sessionId) : ''
  const draft = useAstrorderStore(state => state.drafts[key] || EMPTY_DRAFT)
  const [hydratedKey, setHydratedKey] = useState('')
  const latest = useRef(draft)
  latest.current = draft

  useEffect(() => {
    if (!key) return
    let mounted = true
    setHydratedKey('')
    void draftStorage.load(key).then(saved => {
      if (!mounted) return
      const current = useAstrorderStore.getState().drafts[key]
      if (saved && !hasContent(current)) useAstrorderStore.getState().setDraft(agentId, sessionId, saved)
      setHydratedKey(key)
    }).catch(error => {
      console.error('Unable to restore draft', error)
      if (mounted) setHydratedKey(key)
    })
    return () => { mounted = false }
  }, [agentId, key, sessionId])

  useEffect(() => {
    if (!key || hydratedKey !== key) return
    if (!hasContent(draft)) {
      void draftStorage.remove(key).catch(error => console.error('Unable to save draft', error))
      return
    }
    // Debounce IndexedDB/localStorage writes while typing to avoid blocking every keystroke.
    const timer = window.setTimeout(() => {
      void draftStorage.save(key, draft).catch(error => console.error('Unable to save draft', error))
    }, 300)
    return () => window.clearTimeout(timer)
  }, [draft, hydratedKey, key])

  useEffect(() => {
    if (!key) return
    const save = () => { void (hasContent(latest.current) ? draftStorage.save(key, latest.current) : draftStorage.remove(key)).catch(error => console.error('Unable to save draft', error)) }
    window.addEventListener('beforeunload', save)
    window.addEventListener('pagehide', save)
    return () => {
      save()
      window.removeEventListener('beforeunload', save)
      window.removeEventListener('pagehide', save)
    }
  }, [key])

  return {
    draft,
    setDraft: (next: DraftState | ((current: DraftState) => DraftState)) => {
      const current = useAstrorderStore.getState().drafts[key] || EMPTY_DRAFT
      useAstrorderStore.getState().setDraft(agentId, sessionId, typeof next === 'function' ? next(current) : next)
    },
  }
}
