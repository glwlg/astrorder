import { useCallback, useEffect, useMemo, useState } from 'react'
import { useShallow } from 'zustand/react/shallow'
import { api } from '../api/client'
import { scopeKey } from '../domain/semantics'
import type { EventNotification, SessionReadMarker } from '../domain/types'
import { useImBoundSessionKeys } from '../features/imShare/channelShare'
import { useAstrorderStore, type AstrorderStore } from '../state/store'

function selectArchivedSessionKeys(state: AstrorderStore): string[] {
  const keys: string[] = []
  for (const [key, session] of Object.entries(state.sessions)) {
    if (session?.archived === true) keys.push(key)
  }
  return keys
}

const READ_KEY = 'astrorder:sessions-read-notice'
const READ_EVENT = 'astrorder:session-read'

let pendingSyncMarkers: Record<string, SessionReadMarker> = {}
let syncScheduled = false
const pushedMarkers = new Map<string, SessionReadMarker>()

export function resetSessionUnreadSyncForTest(): void {
  pendingSyncMarkers = {}
  syncScheduled = false
  pushedMarkers.clear()
}

function readLocalMarkers(): Record<string, string> {
  try {
    const parsed = JSON.parse(localStorage.getItem(READ_KEY) || '{}')
    return parsed && typeof parsed === 'object' ? parsed : {}
  } catch {
    return {}
  }
}

function writeLocalMarkers(next: Record<string, string>): void {
  try {
    localStorage.setItem(READ_KEY, JSON.stringify(next))
  } catch {
    // Ignore storage quota or private mode failures.
  }
}

function isMarkerAlreadyCovered(
  existing: SessionReadMarker | undefined,
  incoming: SessionReadMarker,
): boolean {
  if (!existing) return false
  const existingCursor = existing.cursor || 0
  const incomingCursor = incoming.cursor || 0
  if (existingCursor > 0 && incomingCursor > 0 && existingCursor > incomingCursor) return true
  if (existingCursor > 0 && incomingCursor === 0) return true
  return existingCursor === incomingCursor && existing.notice_key === incoming.notice_key
}

function isNoticeRead(
  notice: EventNotification,
  localKey: string | undefined,
  serverMarker: SessionReadMarker | undefined,
): boolean {
  if (localKey && localKey === notice.key) return true
  if (!serverMarker) return false
  if (serverMarker.notice_key === notice.key) return true
  const markerCursor = serverMarker.cursor || 0
  const noticeCursor = notice.cursor || 0
  return markerCursor > 0 && noticeCursor > 0 && markerCursor >= noticeCursor
}

function flushPendingReadMarkers(): void {
  syncScheduled = false
  const entries = Object.entries(pendingSyncMarkers)
  if (entries.length === 0) return
  pendingSyncMarkers = {}

  if (typeof api.markSessionsRead !== 'function') return

  // Chunk large legacy migrations safely within the backend's per-request cap.
  const chunkSize = 400
  for (let i = 0; i < entries.length; i += chunkSize) {
    const slice = entries.slice(i, i + chunkSize)
    const batch = Object.fromEntries(slice)
    void Promise.resolve()
      .then(() => api.markSessionsRead(batch))
      .then((res) => {
        if (res?.markers) {
          useAstrorderStore.getState().mergeSessionReadMarkers(res.markers)
        }
      })
      .catch(() => {
        // Offline or unit test without mocked endpoint: allow later retry.
        for (const [key, marker] of slice) {
          const cur = pushedMarkers.get(key)
          if (cur && cur.notice_key === marker.notice_key && (cur.cursor || 0) === (marker.cursor || 0)) {
            pushedMarkers.delete(key)
          }
        }
      })
  }
}

function enqueueReadMarkersSync(markers: Record<string, SessionReadMarker>): void {
  let added = false
  for (const [key, marker] of Object.entries(markers)) {
    if (!key || !marker.notice_key) continue
    if (isMarkerAlreadyCovered(pushedMarkers.get(key), marker)) continue
    if (isMarkerAlreadyCovered(pendingSyncMarkers[key], marker)) continue
    pushedMarkers.set(key, marker)
    pendingSyncMarkers[key] = marker
    added = true
  }
  if (!added || syncScheduled) return
  syncScheduled = true
  queueMicrotask(flushPendingReadMarkers)
}

export function useSessionUnread(activeKey?: string) {
  const notices = useAstrorderStore(state => state.notifications)
  const serverReadMarkers = useAstrorderStore(state => state.sessionReadMarkers)
  const hasServerReadMarkers = useAstrorderStore(state => state.hasServerReadMarkers)
  const archivedKeyList = useAstrorderStore(useShallow(selectArchivedSessionKeys))
  const archivedKeys = useMemo(() => new Set(archivedKeyList), [archivedKeyList])
  const [read, setRead] = useState(readLocalMarkers)

  const { latest, latestCursor } = useMemo(() => {
    const result: Record<string, EventNotification> = {}
    let maxCursor = 0
    for (const notice of Object.values(notices)) {
      if (notice.silent_in_app || notice.group_id) continue
      const cursor = notice.cursor || 0
      if (cursor > maxCursor) maxCursor = cursor
      const key = scopeKey(notice.agent_id, notice.session_id)
      if (!result[key] || cursor > (result[key].cursor || 0)) result[key] = notice
    }
    return { latest: result, latestCursor: maxCursor }
  }, [notices])

  const boundSessionKeys = useImBoundSessionKeys(latestCursor)

  const commitReadMarkers = useCallback((markers: Record<string, SessionReadMarker>) => {
    const keys = Object.keys(markers)
    if (keys.length === 0) return

    const currentLocal = readLocalMarkers()
    let nextLocal: Record<string, string> | null = null
    for (const [key, marker] of Object.entries(markers)) {
      if (currentLocal[key] !== marker.notice_key) {
        if (!nextLocal) nextLocal = { ...currentLocal }
        nextLocal[key] = marker.notice_key
      }
    }
    if (nextLocal) {
      writeLocalMarkers(nextLocal)
      setRead(nextLocal)
      window.dispatchEvent(new Event(READ_EVENT))
    }

    enqueueReadMarkersSync(markers)
  }, [])

  const markRead = useCallback((key: string) => {
    const notice = latest[key]
    if (!notice) return
    const marker: SessionReadMarker = notice.cursor && notice.cursor > 0
      ? { notice_key: notice.key, cursor: notice.cursor }
      : { notice_key: notice.key }
    const currentLocal = readLocalMarkers()
    const currentServer = useAstrorderStore.getState().sessionReadMarkers[key]
    const alreadyLocal = currentLocal[key] === notice.key
    const alreadyServer = isNoticeRead(notice, undefined, currentServer)
    if (alreadyLocal && alreadyServer) return
    commitReadMarkers({ [key]: marker })
  }, [latest, commitReadMarkers])

  useEffect(() => {
    const refresh = () => setRead(readLocalMarkers())
    window.addEventListener('storage', refresh)
    window.addEventListener(READ_EVENT, refresh)
    return () => {
      window.removeEventListener('storage', refresh)
      window.removeEventListener(READ_EVENT, refresh)
    }
  }, [])

  // Mirror server-synced markers (from Bootstrap or WebSocket from another device)
  // into localStorage so offline reloads stay consistent with cross-device state.
  useEffect(() => {
    const entries = Object.entries(serverReadMarkers)
    if (entries.length === 0) return
    const currentLocal = readLocalMarkers()
    let nextLocal: Record<string, string> | null = null
    for (const [key, marker] of entries) {
      if (!marker?.notice_key) continue
      const notice = latest[key]
      const targetKey = notice && isNoticeRead(notice, undefined, marker)
        ? notice.key
        : marker.notice_key
      if (currentLocal[key] === targetKey) continue
      // Don't overwrite a newer local marker that already matches the latest notice.
      if (notice && currentLocal[key] === notice.key && !isNoticeRead(notice, undefined, marker)) {
        continue
      }
      if (!nextLocal) nextLocal = { ...currentLocal }
      nextLocal[key] = targetKey
    }
    if (!nextLocal) return
    writeLocalMarkers(nextLocal)
    setRead(nextLocal)
  }, [serverReadMarkers, latest])

  // One-time migration & offline catch-up: once server read markers have hydrated,
  // upload any localStorage read markers covering current notifications that the
  // server doesn't know about yet (e.g., sessions already clicked on desktop before upgrade
  // or acknowledged while temporarily offline).
  useEffect(() => {
    if (!hasServerReadMarkers) return
    const currentLocal = readLocalMarkers()
    const toSync: Record<string, SessionReadMarker> = {}
    for (const [key, notice] of Object.entries(latest)) {
      if (currentLocal[key] !== notice.key) continue
      if (isNoticeRead(notice, undefined, serverReadMarkers[key])) continue
      toSync[key] = notice.cursor && notice.cursor > 0
        ? { notice_key: notice.key, cursor: notice.cursor }
        : { notice_key: notice.key }
    }
    if (Object.keys(toSync).length > 0) {
      enqueueReadMarkersSync(toSync)
    }
  }, [hasServerReadMarkers, latest, serverReadMarkers])

  useEffect(() => {
    if (boundSessionKeys.size === 0) return
    const currentLocal = readLocalMarkers()
    const toMark: Record<string, SessionReadMarker> = {}
    for (const key of boundSessionKeys) {
      const notice = latest[key]
      if (!notice) continue
      const alreadyLocal = currentLocal[key] === notice.key
      const alreadyServer = isNoticeRead(notice, undefined, serverReadMarkers[key])
      if (alreadyLocal && alreadyServer) continue
      toMark[key] = notice.cursor && notice.cursor > 0
        ? { notice_key: notice.key, cursor: notice.cursor }
        : { notice_key: notice.key }
    }
    if (Object.keys(toMark).length === 0) return
    commitReadMarkers(toMark)
  }, [boundSessionKeys, latest, serverReadMarkers, commitReadMarkers])

  useEffect(() => {
    const acknowledge = () => {
      if (activeKey && document.visibilityState === 'visible' && document.hasFocus()) markRead(activeKey)
    }
    acknowledge()
    window.addEventListener('focus', acknowledge)
    document.addEventListener('visibilitychange', acknowledge)
    return () => {
      window.removeEventListener('focus', acknowledge)
      document.removeEventListener('visibilitychange', acknowledge)
    }
  }, [activeKey, markRead])

  const markAllRead = useCallback((keys: readonly string[]) => {
    if (keys.length === 0) return
    const currentLocal = readLocalMarkers()
    const currentServerMap = useAstrorderStore.getState().sessionReadMarkers
    const toMark: Record<string, SessionReadMarker> = {}
    for (const key of keys) {
      const notice = latest[key]
      if (!notice) continue
      const alreadyLocal = currentLocal[key] === notice.key
      const alreadyServer = isNoticeRead(notice, undefined, currentServerMap[key])
      if (alreadyLocal && alreadyServer) continue
      toMark[key] = notice.cursor && notice.cursor > 0
        ? { notice_key: notice.key, cursor: notice.cursor }
        : { notice_key: notice.key }
    }
    if (Object.keys(toMark).length > 0) {
      commitReadMarkers(toMark)
    }
  }, [latest, commitReadMarkers])

  const isUnread = useCallback(
    (key: string) => {
      if (archivedKeys.has(key)) return false
      const notice = latest[key]
      if (!notice || boundSessionKeys.has(key)) return false
      return !isNoticeRead(notice, read[key], serverReadMarkers[key])
    },
    [archivedKeys, latest, read, serverReadMarkers, boundSessionKeys],
  )

  return { isUnread, markRead, markAllRead, latestNotices: latest }
}
