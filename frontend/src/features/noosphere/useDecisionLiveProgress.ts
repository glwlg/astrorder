import { useCallback, useEffect, useRef, useState } from 'react'
import type { NoospherePreFlightPack } from '../../api/client'

export const WEB_SENTINEL_COMMAND_PROGRESS_EVENT = 'astrorder:web-sentinel-command-progress'

export interface DecisionLiveProgress {
  step?: string
  message: string
}

export interface WebSentinelCommandProgressDetail {
  command_id?: string
  ticket_id?: string
  item_id?: string
  rule_id?: string
  step?: string
  message?: string
  timestamp?: string
}

export function useDecisionLiveProgress(packs: readonly NoospherePreFlightPack[]) {
  const [liveProgressByTicketId, setLiveProgressByTicketId] = useState<
    Record<string, DecisionLiveProgress>
  >({})
  const [liveProgressByItemId, setLiveProgressByItemId] = useState<
    Record<string, DecisionLiveProgress>
  >({})

  const packsRef = useRef(packs)
  packsRef.current = packs

  useEffect(() => {
    const onProgress = (event: Event) => {
      const detail = (event as CustomEvent<WebSentinelCommandProgressDetail | undefined>).detail
      if (!detail || typeof detail !== 'object') return
      const message = typeof detail.message === 'string' ? detail.message.trim() : ''
      if (!message) return
      const step = typeof detail.step === 'string' && detail.step.trim() ? detail.step.trim() : undefined
      const ticketId = typeof detail.ticket_id === 'string' ? detail.ticket_id.trim() : ''
      const itemId = typeof detail.item_id === 'string' ? detail.item_id.trim() : ''
      const ruleId = typeof detail.rule_id === 'string' ? detail.rule_id.trim() : ''
      if (!ticketId && !itemId) return

      const entry: DecisionLiveProgress = { step, message }

      if (ticketId) {
        const matched = packsRef.current.find((p) => p.id === ticketId)
        if (matched && matched.status !== 'pending') return
        setLiveProgressByTicketId((prev) => {
          const cur = prev[ticketId]
          if (cur && cur.step === entry.step && cur.message === entry.message) return prev
          return { ...prev, [ticketId]: entry }
        })
        return
      }

      // Fallback match by item_id (preferring matching rule_id/resource_id when present)
      const pendingCandidates = packsRef.current.filter(
        (p) => p.status === 'pending' && p.item_id === itemId,
      )
      const matched =
        (ruleId
          ? pendingCandidates.find((p) => p.resource_id === ruleId)
          : undefined) || pendingCandidates[0]

      if (matched) {
        setLiveProgressByTicketId((prev) => {
          const cur = prev[matched.id]
          if (cur && cur.step === entry.step && cur.message === entry.message) return prev
          return { ...prev, [matched.id]: entry }
        })
      }

      const settledMatch = !matched
        ? packsRef.current.find((p) => p.item_id === itemId && p.status !== 'pending')
        : undefined
      if (settledMatch) return

      setLiveProgressByItemId((prev) => {
        const cur = prev[itemId]
        if (cur && cur.step === entry.step && cur.message === entry.message) return prev
        return { ...prev, [itemId]: entry }
      })
    }

    window.addEventListener(WEB_SENTINEL_COMMAND_PROGRESS_EVENT, onProgress)
    return () => window.removeEventListener(WEB_SENTINEL_COMMAND_PROGRESS_EVENT, onProgress)
  }, [])

  // Auto-clear progress entries as soon as a ticket is no longer pending
  useEffect(() => {
    const nonPendingTicketIds = new Set<string>()
    const nonPendingItemIds = new Set<string>()
    for (const pack of packs) {
      if (pack.status !== 'pending') {
        nonPendingTicketIds.add(pack.id)
        if (pack.item_id) nonPendingItemIds.add(pack.item_id)
      }
    }
    if (nonPendingTicketIds.size === 0 && nonPendingItemIds.size === 0) return

    setLiveProgressByTicketId((prev) => {
      let changed = false
      const next = { ...prev }
      for (const id of nonPendingTicketIds) {
        if (id in next) {
          delete next[id]
          changed = true
        }
      }
      return changed ? next : prev
    })

    if (nonPendingItemIds.size > 0) {
      setLiveProgressByItemId((prev) => {
        let changed = false
        const next = { ...prev }
        for (const itemId of nonPendingItemIds) {
          if (itemId in next) {
            delete next[itemId]
            changed = true
          }
        }
        return changed ? next : prev
      })
    }
  }, [packs])

  const clearLiveProgress = useCallback(
    (pack: Pick<NoospherePreFlightPack, 'id' | 'item_id'>) => {
      setLiveProgressByTicketId((prev) => {
        if (!(pack.id in prev)) return prev
        const next = { ...prev }
        delete next[pack.id]
        return next
      })
      if (pack.item_id) {
        const itemId = pack.item_id
        setLiveProgressByItemId((prev) => {
          if (!(itemId in prev)) return prev
          const next = { ...prev }
          delete next[itemId]
          return next
        })
      }
    },
    [],
  )

  const getLiveProgress = useCallback(
    (pack: Pick<NoospherePreFlightPack, 'id' | 'item_id' | 'status'>): DecisionLiveProgress | null => {
      if (pack.status !== 'pending') return null
      if (liveProgressByTicketId[pack.id]) return liveProgressByTicketId[pack.id]
      if (pack.item_id && liveProgressByItemId[pack.item_id]) {
        return liveProgressByItemId[pack.item_id]
      }
      return null
    },
    [liveProgressByItemId, liveProgressByTicketId],
  )

  return {
    liveProgressByTicketId,
    getLiveProgress,
    clearLiveProgress,
  }
}
