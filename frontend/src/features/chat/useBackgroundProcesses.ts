import { useEffect, useState } from 'react'
import { api } from '../../api/client'
import type { Task } from '../../domain/types'

const ACTIVE_POLL_MS = 3_000
const BUSY_EMPTY_POLL_MS = 15_000
const IDLE_EMPTY_POLL_MS = 60_000
const MAX_ERROR_BACKOFF_MS = 60_000

export function useBackgroundProcesses(session: { id: string; agent_id: string; status?: string } | null, enabled: boolean) {
  const [snapshot, setSnapshot] = useState<{ key: string; items: Task[]; error: string | null }>({ key: '', items: [], error: null })
  const sessionId = session?.id
  const agentId = session?.agent_id
  const sessionBusy = session?.status === 'running' || session?.status === 'waiting_approval'
  const key = sessionId && agentId ? JSON.stringify([agentId, sessionId]) : ''
  useEffect(() => {
    if (!sessionId || !agentId || !enabled) return
    let disposed = false
    let timer: ReturnType<typeof setTimeout> | undefined
    let consecutiveErrors = 0
    const schedule = (delayMs: number) => {
      if (disposed) return
      clearTimeout(timer)
      if (typeof document !== 'undefined' && document.visibilityState === 'hidden') {
        timer = undefined
        return
      }
      timer = setTimeout(() => {
        timer = undefined
        void poll()
      }, delayMs)
    }
    const poll = async () => {
      if (disposed) return
      let nextDelay = sessionBusy ? BUSY_EMPTY_POLL_MS : IDLE_EMPTY_POLL_MS
      try {
        const result = await api.getBackgroundProcesses(sessionId, agentId)
        consecutiveErrors = 0
        if (!disposed) {
          setSnapshot({ key, items: result.items, error: null })
          if (result.items.length > 0) nextDelay = ACTIVE_POLL_MS
        }
      } catch (error) {
        consecutiveErrors += 1
        nextDelay = Math.min(MAX_ERROR_BACKOFF_MS, BUSY_EMPTY_POLL_MS * 2 ** Math.min(consecutiveErrors - 1, 2))
        if (!disposed) setSnapshot({ key, items: [], error: error instanceof Error ? error.message : String(error) })
      } finally {
        schedule(nextDelay)
      }
    }
    const onVisibilityChange = () => {
      if (!disposed && document.visibilityState === 'visible' && timer === undefined) {
        void poll()
      }
    }
    if (typeof document !== 'undefined') {
      document.addEventListener('visibilitychange', onVisibilityChange)
    }
    void poll()
    return () => {
      disposed = true
      clearTimeout(timer)
      if (typeof document !== 'undefined') {
        document.removeEventListener('visibilitychange', onVisibilityChange)
      }
    }
  }, [key, enabled, sessionId, agentId, sessionBusy])
  return enabled && snapshot.key === key ? snapshot : { items: [], error: null }
}
