import type { ScrapeCheckpoint, ScrapeResult } from './types'

const DB_NAME = 'astrorder_web_sentinel_db'
const DB_VERSION = 1
const STORE_RESULTS = 'scrape_results'
const STORE_CHECKPOINTS = 'scrape_checkpoints'

let dbPromise: Promise<IDBDatabase> | null = null

function openDB(): Promise<IDBDatabase> {
  if (typeof indexedDB === 'undefined') {
    return Promise.reject(new Error('IndexedDB unavailable'))
  }
  if (!dbPromise) {
    dbPromise = new Promise<IDBDatabase>((resolve, reject) => {
      const req = indexedDB.open(DB_NAME, DB_VERSION)
      req.onupgradeneeded = () => {
        const db = req.result
        if (!db.objectStoreNames.contains(STORE_RESULTS)) {
          db.createObjectStore(STORE_RESULTS)
        }
        if (!db.objectStoreNames.contains(STORE_CHECKPOINTS)) {
          db.createObjectStore(STORE_CHECKPOINTS)
        }
      }
      req.onsuccess = () => resolve(req.result)
      req.onerror = () => {
        dbPromise = null
        reject(req.error || new Error('IndexedDB open failed'))
      }
    })
  }
  return dbPromise
}

async function idbGet<T>(storeName: string, key: string): Promise<T | null> {
  const db = await openDB()
  return new Promise<T | null>((resolve, reject) => {
    const tx = db.transaction(storeName, 'readonly')
    const req = tx.objectStore(storeName).get(key)
    req.onsuccess = () => resolve((req.result as T) ?? null)
    req.onerror = () => reject(req.error)
  })
}

async function idbPut<T>(storeName: string, key: string, value: T): Promise<void> {
  const db = await openDB()
  return new Promise<void>((resolve, reject) => {
    const tx = db.transaction(storeName, 'readwrite')
    tx.objectStore(storeName).put(value, key)
    tx.oncomplete = () => resolve()
    tx.onerror = () => reject(tx.error)
  })
}

async function idbDelete(storeName: string, key: string): Promise<void> {
  const db = await openDB()
  return new Promise<void>((resolve, reject) => {
    const tx = db.transaction(storeName, 'readwrite')
    tx.objectStore(storeName).delete(key)
    tx.oncomplete = () => resolve()
    tx.onerror = () => reject(tx.error)
  })
}

export async function saveScrapeResultIDB(result: ScrapeResult | null): Promise<void> {
  try {
    if (!result) {
      await idbDelete(STORE_RESULTS, 'last')
    } else {
      await idbPut(STORE_RESULTS, 'last', result)
    }
  } catch {
    // Fallback handled by storage.ts
  }
}

export async function loadScrapeResultIDB(): Promise<ScrapeResult | null> {
  try {
    return await idbGet<ScrapeResult>(STORE_RESULTS, 'last')
  } catch {
    return null
  }
}

export async function saveCheckpointIDB(checkpoint: ScrapeCheckpoint | null): Promise<void> {
  try {
    if (!checkpoint) {
      await idbDelete(STORE_CHECKPOINTS, 'active')
    } else {
      await idbPut(STORE_CHECKPOINTS, 'active', checkpoint)
    }
  } catch {
    // Ignore IDB failure in non-browser tests
  }
}

export async function loadCheckpointIDB(): Promise<ScrapeCheckpoint | null> {
  try {
    return await idbGet<ScrapeCheckpoint>(STORE_CHECKPOINTS, 'active')
  } catch {
    return null
  }
}
