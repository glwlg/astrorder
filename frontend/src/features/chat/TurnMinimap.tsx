import { useCallback, useEffect, useMemo, useState } from 'react'
import { useReducedMotion } from '@mantine/hooks'
import type { Message } from '../../domain/types'
import { isMessageActivity } from '../../domain/messagePresentation'
import { isCompactionMessage } from './CompactionDivider'
import './turnMinimap.css'

export interface MinimapNode {
  id: string
  index: number
  label: string
  preview: string
  time: string
}

interface TurnMinimapProps {
  visibleMessages: Message[]
  scroller: HTMLDivElement | null
}

function formatClock(iso?: string): string {
  if (!iso) return ''
  const ts = Date.parse(iso)
  if (!Number.isFinite(ts)) return ''
  return new Date(ts).toLocaleTimeString([], { hour: '2-digit', minute: '2-digit' })
}

function cleanSnippet(text: string): string {
  const flat = text
    .replace(/```[\s\S]*?```/g, '[代码片段]')
    .replace(/[#>*`]/g, '')
    .replace(/\s+/g, ' ')
    .trim()
  if (!flat) return '附件消息'
  return flat.length > 64 ? `${flat.slice(0, 64)}…` : flat
}

export function buildMinimapNodes(visibleMessages: Message[]): MinimapNode[] {
  const nodes: MinimapNode[] = []
  for (const message of visibleMessages) {
    if (message.role !== 'user' || isCompactionMessage(message) || isMessageActivity(message)) continue
    const index = nodes.length + 1
    nodes.push({
      id: message.id,
      index,
      label: `我的消息 · #${index}`,
      preview: cleanSnippet(message.text || ''),
      time: formatClock(message.created_at),
    })
  }
  return nodes
}

export function TurnMinimap({ visibleMessages, scroller }: TurnMinimapProps) {
  const reducedMotion = useReducedMotion()
  const [activeId, setActiveId] = useState<string | null>(null)
  const [hoveredId, setHoveredId] = useState<string | null>(null)

  const nodes = useMemo(() => buildMinimapNodes(visibleMessages), [visibleMessages])

  // Cap rendered density on massive threads while always preserving first and latest user messages.
  const renderedNodes = useMemo(() => {
    if (nodes.length <= 42) return nodes
    const stride = Math.ceil(nodes.length / 42)
    return nodes.filter((_, idx) => idx === 0 || idx === nodes.length - 1 || idx % stride === 0)
  }, [nodes])

  useEffect(() => {
    if (!scroller || renderedNodes.length < 2) return
    const nodeIds = new Set(renderedNodes.map((n) => n.id))
    let rafId = 0
    let throttleTimer = 0
    let lastSyncAt = 0
    const SYNC_MIN_INTERVAL_MS = 100
    const syncActive = () => {
      rafId = 0
      lastSyncAt = performance.now()
      const elements = Array.from(scroller.querySelectorAll<HTMLElement>('[data-turn-id]')).filter((el) =>
        nodeIds.has(el.dataset.turnId || ''),
      )
      const count = elements.length
      if (count === 0) return
      const box = scroller.getBoundingClientRect()
      const anchorY = box.top + box.height * 0.36
      // Highlight the last user message at or above the viewport anchor so reading a long
      // agent reply keeps its triggering user message active.
      let lo = 0
      let hi = count - 1
      while (lo < hi) {
        const mid = (lo + hi + 1) >> 1
        if (elements[mid].getBoundingClientRect().top <= anchorY) {
          lo = mid
        } else {
          hi = mid - 1
        }
      }
      const bestId = elements[lo]?.dataset.turnId || null
      if (bestId) setActiveId((prev) => (prev === bestId ? prev : bestId))
    }
    const scheduleSync = () => {
      if (rafId || throttleTimer) return
      const elapsed = performance.now() - lastSyncAt
      if (elapsed >= SYNC_MIN_INTERVAL_MS) {
        rafId = requestAnimationFrame(syncActive)
      } else {
        throttleTimer = window.setTimeout(() => {
          throttleTimer = 0
          rafId = requestAnimationFrame(syncActive)
        }, SYNC_MIN_INTERVAL_MS - elapsed)
      }
    }
    // Defer initial geometry read into rAF so TurnMinimap mount/updates never force layout during commit.
    rafId = requestAnimationFrame(syncActive)
    scroller.addEventListener('scroll', scheduleSync, { passive: true })
    return () => {
      scroller.removeEventListener('scroll', scheduleSync)
      if (rafId) cancelAnimationFrame(rafId)
      if (throttleTimer) window.clearTimeout(throttleTimer)
    }
  }, [renderedNodes, scroller])

  const jumpToNode = useCallback(
    (nodeId: string) => {
      if (!scroller) return
      const target = scroller.querySelector<HTMLElement>(`[data-turn-id="${CSS.escape(nodeId)}"]`)
      if (!target) return
      target.scrollIntoView({ behavior: reducedMotion ? 'auto' : 'smooth', block: 'center' })
      setActiveId(nodeId)
      target.classList.remove('turn-jump-highlight')
      // Force reflow so repeat clicks re-trigger highlight pulse
      void target.offsetWidth
      target.classList.add('turn-jump-highlight')
    },
    [reducedMotion, scroller],
  )

  if (renderedNodes.length < 2) return null

  const hoveredNode = hoveredId ? renderedNodes.find((n) => n.id === hoveredId) || null : null

  return (
    <nav className="turn-minimap" aria-label="我的消息导航">
      <div className="turn-minimap-rail">
        {renderedNodes.map((node) => {
          const isActive = activeId === node.id
          return (
            <button
              key={node.id}
              type="button"
              className={`turn-minimap-tick is-user${isActive ? ' is-active' : ''}`}
              aria-label={`${node.label}：${node.preview}`}
              aria-current={isActive ? 'location' : undefined}
              onMouseEnter={() => setHoveredId(node.id)}
              onMouseLeave={() => setHoveredId((prev) => (prev === node.id ? null : prev))}
              onFocus={() => setHoveredId(node.id)}
              onBlur={() => setHoveredId((prev) => (prev === node.id ? null : prev))}
              onClick={() => jumpToNode(node.id)}
            />
          )
        })}
      </div>

      {hoveredNode && (
        <div className="turn-minimap-preview is-user" role="tooltip">
          <div className="turn-minimap-preview-head">
            <span className="turn-minimap-dot is-user" aria-hidden="true" />
            <strong>{hoveredNode.label}</strong>
            {hoveredNode.time && <span className="turn-minimap-time">{hoveredNode.time}</span>}
          </div>
          <p className="turn-minimap-preview-body">{hoveredNode.preview}</p>
        </div>
      )}
    </nav>
  )
}
