import { useState } from 'react'
import { IconArrowUpRight, IconChevronDown, IconChevronRight } from '@tabler/icons-react'
import { useNavigate } from 'react-router-dom'
import { usePluginSettingsStore, WORKSPACE_NOOSPHERE_PLUGIN_ID } from '../plugins/pluginSettingsStore'
import type { Message } from '../../domain/types'

export interface NoosphereSyncEntityRef {
  id: string
  label: string
}

export interface NoosphereSyncReceiptSummary {
  entitiesCount: number
  relationsCount: number
  memoriesCount: number
  principlesCount: number
  proposalsResolved: number
  samplesAdded: number
  briefingsPublished: number
  identityUpdated: boolean
  entityRefs: NoosphereSyncEntityRef[]
  notes: string[]
}

function parseJsonCandidate(raw: string): Record<string, unknown> | null {
  const trimmed = raw.trim()
  if (!trimmed) return null
  const start = trimmed.indexOf('{')
  const end = trimmed.lastIndexOf('}')
  if (start < 0 || end <= start) return null
  try {
    const parsed = JSON.parse(trimmed.slice(start, end + 1))
    if (parsed && typeof parsed === 'object' && !Array.isArray(parsed)) {
      return parsed as Record<string, unknown>
    }
  } catch {
    return null
  }
  return null
}

function asPositiveInt(v: unknown): number {
  if (typeof v === 'number' && Number.isFinite(v) && v > 0) return Math.floor(v)
  return 0
}

/**
 * Extracts a compact Noosphere mutation summary from the tool messages executed during an assistant turn.
 * Returns null if the turn did not mutate Noosphere state.
 */
export function extractNoosphereSyncReceipt(turnToolMessages: Message[]): NoosphereSyncReceiptSummary | null {
  if (!turnToolMessages || turnToolMessages.length === 0) return null

  const summary: NoosphereSyncReceiptSummary = {
    entitiesCount: 0,
    relationsCount: 0,
    memoriesCount: 0,
    principlesCount: 0,
    proposalsResolved: 0,
    samplesAdded: 0,
    briefingsPublished: 0,
    identityUpdated: false,
    entityRefs: [],
    notes: [],
  }
  const seenEntityIds = new Set<string>()
  const pushEntity = (id: string, label: string) => {
    const cleanId = id.trim()
    if (!cleanId || seenEntityIds.has(cleanId)) return
    seenEntityIds.add(cleanId)
    summary.entityRefs.push({ id: cleanId, label: label.trim() || cleanId })
  }

  for (const msg of turnToolMessages) {
    if (msg.role !== 'tool' && msg.kind !== 'tool') continue
    const rawOutput =
      typeof msg.tool?.output === 'string' && msg.tool.output.trim()
        ? msg.tool.output
        : typeof msg.text === 'string'
          ? msg.text
          : ''
    if (!rawOutput || !rawOutput.includes('"ok"')) continue
    const obj = parseJsonCandidate(rawOutput)
    if (!obj || obj.ok !== true) continue

    // 1. mind.batch / mind.relations.upsert
    const entN = asPositiveInt(obj.entities_upserted)
    const relN = asPositiveInt(obj.relations_upserted)
    const memN = asPositiveInt(obj.memories_upserted)
    const priN = asPositiveInt(obj.principles_upserted)
    if (entN || relN || memN || priN || obj.identity_updated === true) {
      summary.entitiesCount += entN
      summary.relationsCount += relN
      summary.memoriesCount += memN
      summary.principlesCount += priN
      if (obj.identity_updated === true) summary.identityUpdated = true
      if (obj.ref_map && typeof obj.ref_map === 'object' && !Array.isArray(obj.ref_map)) {
        for (const [ref, id] of Object.entries(obj.ref_map as Record<string, unknown>)) {
          if (typeof id === 'string' && id.startsWith('ent_')) {
            pushEntity(id, ref)
          }
        }
      }
      continue
    }

    // 2. mind.entities.upsert
    if (obj.entity && typeof obj.entity === 'object' && !Array.isArray(obj.entity)) {
      const ent = obj.entity as Record<string, unknown>
      if (typeof ent.id === 'string' && ent.id.startsWith('ent_')) {
        summary.entitiesCount += 1
        pushEntity(ent.id, typeof ent.name === 'string' ? ent.name : ent.id)
        continue
      }
    }

    // 3. mind.memories.add / capture
    if (obj.memory && typeof obj.memory === 'object' && !Array.isArray(obj.memory)) {
      const mem = obj.memory as Record<string, unknown>
      if (typeof mem.id === 'string' && mem.id.startsWith('mem_')) {
        summary.memoriesCount += 1
        if (typeof mem.title === 'string' && mem.title.trim()) {
          summary.notes.push(`记忆：${mem.title.trim()}`)
        }
        continue
      }
    }

    // 4. mind.principles.upsert
    if (obj.principle && typeof obj.principle === 'object' && !Array.isArray(obj.principle)) {
      const pri = obj.principle as Record<string, unknown>
      if (typeof pri.id === 'string' && pri.id.startsWith('pri_')) {
        summary.principlesCount += 1
        if (typeof pri.title === 'string' && pri.title.trim()) {
          summary.notes.push(`原则：${pri.title.trim()}`)
        }
        continue
      }
    }

    // 5. mind.proposals.resolve / batch_resolve
    if (obj.proposal && typeof obj.proposal === 'object' && !Array.isArray(obj.proposal)) {
      const prop = obj.proposal as Record<string, unknown>
      if (typeof prop.id === 'string' && prop.id.startsWith('prop_')) {
        summary.proposalsResolved += 1
        continue
      }
    }
    if (asPositiveInt(obj.resolved) > 0 && Array.isArray(obj.proposals)) {
      summary.proposalsResolved += asPositiveInt(obj.resolved)
      continue
    }

    // 6. mind.style.samples.add
    if (obj.sample && typeof obj.sample === 'object' && !Array.isArray(obj.sample)) {
      const smp = obj.sample as Record<string, unknown>
      if (typeof smp.id === 'string' && smp.id.startsWith('vs_')) {
        summary.samplesAdded += 1
        const who = typeof smp.target_name === 'string' && smp.target_name.trim() ? smp.target_name.trim() : '风格范本'
        summary.notes.push(`原话范本：${who}`)
        continue
      }
    }

    // 7. mind.briefing.publish
    if (obj.briefing && typeof obj.briefing === 'object' && !Array.isArray(obj.briefing)) {
      const br = obj.briefing as Record<string, unknown>
      if (typeof br.id === 'string' && br.id.startsWith('brief_')) {
        summary.briefingsPublished += 1
        if (typeof br.title === 'string' && br.title.trim()) {
          summary.notes.push(`简报：${br.title.trim()}`)
        }
        continue
      }
    }
  }

  const total =
    summary.entitiesCount +
    summary.relationsCount +
    summary.memoriesCount +
    summary.principlesCount +
    summary.proposalsResolved +
    summary.samplesAdded +
    summary.briefingsPublished +
    (summary.identityUpdated ? 1 : 0)

  return total > 0 ? summary : null
}

export function NoosphereSyncReceiptStrip({ receipt }: { receipt: NoosphereSyncReceiptSummary }) {
  const navigate = useNavigate()
  const noosphereEnabled = usePluginSettingsStore((s) => s.isPluginEnabled(WORKSPACE_NOOSPHERE_PLUGIN_ID))
  const [expanded, setExpanded] = useState(false)
  if (!noosphereEnabled) return null

  const badges: string[] = []
  if (receipt.entitiesCount > 0) badges.push(`${receipt.entitiesCount} 实体`)
  if (receipt.relationsCount > 0) badges.push(`${receipt.relationsCount} 关系`)
  if (receipt.memoriesCount > 0) badges.push(`${receipt.memoriesCount} 记忆`)
  if (receipt.principlesCount > 0) badges.push(`${receipt.principlesCount} 原则`)
  if (receipt.samplesAdded > 0) badges.push(`${receipt.samplesAdded} 范本`)
  if (receipt.proposalsResolved > 0) badges.push(`处理 ${receipt.proposalsResolved} 提案`)
  if (receipt.briefingsPublished > 0) badges.push(`发布 ${receipt.briefingsPublished} 简报`)
  if (receipt.identityUpdated) badges.push('更新身份')

  const hasDetails = receipt.entityRefs.length > 0 || receipt.notes.length > 0

  return (
    <div className="noo-chat-receipt" data-testid="noosphere-sync-receipt">
      <div className="noo-chat-receipt-bar">
        <img
          src="/ui-icons/noosphere.webp"
          alt=""
          className="noo-chat-receipt-icon"
          width={15}
          height={15}
          decoding="async"
        />
        <span className="noo-chat-receipt-label">已同步识海</span>
        <span className="noo-chat-receipt-badges">{badges.join(' · ')}</span>
        <div className="noo-chat-receipt-actions">
          {hasDetails && (
            <button
              type="button"
              className="noo-chat-receipt-btn"
              onClick={() => setExpanded((v) => !v)}
              aria-expanded={expanded}
            >
              {expanded ? <IconChevronDown size={12} /> : <IconChevronRight size={12} />}
              <span>{expanded ? '收起' : '明细'}</span>
            </button>
          )}
          <button
            type="button"
            className="noo-chat-receipt-btn is-link"
            onClick={() => navigate('/noosphere?tab=constellation')}
          >
            <span>脉络</span>
            <IconArrowUpRight size={12} />
          </button>
        </div>
      </div>
      {expanded && hasDetails && (
        <div className="noo-chat-receipt-details">
          {receipt.entityRefs.length > 0 && (
            <div className="noo-chat-receipt-pills">
              {receipt.entityRefs.slice(0, 14).map((ref) => (
                <button
                  key={ref.id}
                  type="button"
                  className="noo-chat-receipt-pill"
                  onClick={() => navigate(`/noosphere?tab=constellation&entity=${encodeURIComponent(ref.id)}`)}
                  title={`在识海脉络中定位 ${ref.label}`}
                >
                  {ref.label}
                </button>
              ))}
            </div>
          )}
          {receipt.notes.length > 0 && (
            <div className="noo-chat-receipt-notes">
              {receipt.notes.slice(0, 4).map((n, i) => (
                <span key={i} className="noo-chat-receipt-note">{n}</span>
              ))}
            </div>
          )}
        </div>
      )}
    </div>
  )
}
