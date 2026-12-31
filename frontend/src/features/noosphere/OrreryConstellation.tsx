import {
  IconActivityHeartbeat,
  IconCopy,
  IconEdit,
  IconExternalLink,
  IconFlame,
  IconFocusCentered,
  IconFolder,
  IconLayersSubtract,
  IconLink,
  IconLock,
  IconMinus,
  IconPlayerPause,
  IconPlayerPlay,
  IconPlus,
  IconScale,
  IconSearch,
  IconSparkles,
  IconTargetArrow,
  IconTrash,
  IconX,
} from '@tabler/icons-react'
import { useEffect, useMemo, useRef, useState, type CSSProperties } from 'react'
import {
  ConstellationCosmosCanvas,
  holoNodePalette,
} from './ConstellationCosmosCanvas'
import type {
  NoosphereDecisionsResponse,
  NoosphereDominoResponse,
  NoosphereEntity,
  NoosphereEntityGravityAlert,
  NoosphereEntityPulse,
  NoosphereGraphRAGResponse,
  NoosphereIdentity,
  NoosphereLiveSessionLink,
  NoosphereMemory,
  NoosphereRealm,
  NoosphereRelation,
} from '../../api/client'
import { DecisionJournalDrawer } from './DecisionJournalDrawer'
import {
  computeOrreryLayout,
  computeSubgraphOrreryLayout,
  entityKindLabel,
  getSpotlightSet,
} from './constellationLayout'
import { getRealmBlueprint, resolveRealmKind } from './realmBlueprint'

function HoloOrbBadge({
  entity,
  size = 20,
}: {
  entity: Pick<NoosphereEntity, 'kind' | 'is_self'>
  size?: number
}) {
  const pal = holoNodePalette(entity)
  const cls = entity.is_self
    ? 'noo-holo-orb is-self'
    : entity.kind === 'org'
      ? 'noo-holo-orb is-org'
      : entity.kind === 'project'
        ? 'noo-holo-orb is-project'
        : 'noo-holo-orb'
  return (
    <span
      className={cls}
      aria-hidden="true"
      style={
        {
          width: size,
          height: size,
          '--holo-core': pal.hex,
          '--holo-glow': pal.glowHex,
        } as CSSProperties
      }
    />
  )
}

export const VIRTUAL_SELF_ENTITY_ID = '__noosphere_self_anchor__'
const VIRTUAL_ORBIT_REL_PREFIX = '__self_orbit__:'

interface OrreryConstellationProps {
  entities: NoosphereEntity[]
  relations: NoosphereRelation[]
  memories: NoosphereMemory[]
  realms: NoosphereRealm[]
  liveSessions: NoosphereLiveSessionLink[]
  ownerIdentity?: NoosphereIdentity
  activeRealmId: string
  selectedEntityId: string | null
  entityAlerts?: Record<string, NoosphereEntityGravityAlert>
  decisionsData?: NoosphereDecisionsResponse
  decisionDrawerOpen?: boolean
  focusedDecisionId?: string | null
  onToggleDecisionDrawer?: (open: boolean) => void
  onOpenIdentity?: () => void
  calibratingDecision?: boolean
  onCalibrateDecision?: (id: string, outcome: 'accurate' | 'partial' | 'regret', lesson: string) => void
  onOpenNewDecision?: () => void
  onSelectEntity: (id: string | null) => void
  onOpenNewEntity: () => void
  onEditEntity: (entity: NoosphereEntity) => void
  onDeleteEntity: (id: string) => void
  onAddRelation: (fromId: string, toId: string, rel: string, label: string, note: string) => void
  onDeleteRelation: (id: string) => void
  onOpenSession: (sessionKey: string) => void
  onMirrorAboutEntity: (entity: NoosphereEntity) => void
  // V4 Engines: Living Entity Pulse, Domino Risk Sandbox, Hybrid Graph-RAG
  selectedEntityPulse?: NoosphereEntityPulse | null
  dominoResult?: NoosphereDominoResponse | null
  dominoLoading?: boolean
  onSimulateDomino?: (entity: NoosphereEntity, scenario?: string) => void
  onClearDomino?: () => void
  graphRAGResult?: NoosphereGraphRAGResponse | null
  graphRAGLoading?: boolean
  onRunGraphRAG?: (query: string) => void
  onClearGraphRAG?: () => void
  onCopyText?: (text: string, label: string) => void
  onOpenPath?: (path: string) => void
}

const STATUS_META: Record<string, { label: string; cls: string }> = {
  active: { label: '活跃', cls: 'is-teal' },
  watch: { label: '关注', cls: 'is-mustard' },
  blocked: { label: '风险', cls: 'is-orange' },
  done: { label: '已闭环', cls: 'is-cobalt' },
  archived: { label: '归档', cls: '' },
}

const TIMELINE_KIND_LABEL: Record<string, string> = {
  decision: '决策',
  memory: '记忆',
  meeting: '会议',
  loop: '承诺',
}

export function OrreryConstellation({
  entities,
  relations,
  memories,
  realms,
  liveSessions,
  ownerIdentity,
  activeRealmId,
  selectedEntityId,
  entityAlerts,
  decisionsData,
  decisionDrawerOpen = false,
  focusedDecisionId = null,
  onToggleDecisionDrawer,
  onOpenIdentity,
  calibratingDecision = false,
  onCalibrateDecision,
  onOpenNewDecision,
  onSelectEntity,
  onOpenNewEntity,
  onEditEntity,
  onDeleteEntity,
  onAddRelation,
  onDeleteRelation,
  onOpenSession,
  onMirrorAboutEntity,
  selectedEntityPulse,
  dominoResult,
  dominoLoading = false,
  onSimulateDomino,
  onClearDomino,
  graphRAGResult,
  graphRAGLoading = false,
  onRunGraphRAG,
  onClearGraphRAG,
  onCopyText,
  onOpenPath,
}: OrreryConstellationProps) {
  const [dominoScenario, setDominoScenario] = useState('')
  const dominoEntitySet = useMemo(
    () => new Set(dominoResult?.impacted_entity_ids || []),
    [dominoResult],
  )
  const dominoEdgeSet = useMemo(
    () => new Set(dominoResult?.impacted_edge_ids || []),
    [dominoResult],
  )
  const dominoHopByEntity = useMemo(() => {
    const m = new Map<string, number>()
    if (dominoResult) {
      m.set(dominoResult.source_entity_id, 0)
      for (const w of dominoResult.waves) {
        m.set(w.entity_id, w.hop)
      }
    }
    return m
  }, [dominoResult])
  const [kindFilter, setKindFilter] = useState('all')
  const [search, setSearch] = useState('')
  const [hoveredEntityId, setHoveredEntityId] = useState<string | null>(null)
  const [subgraphHops, setSubgraphHops] = useState<0 | 1 | 2>(0)
  const [radarEnabled, setRadarEnabled] = useState(true)
  const [mode3D, setMode3D] = useState(true)
  const [motionPaused, setMotionPaused] = useState(false)
  const [zoom, setZoom] = useState(1)
  const [resetNonce, setResetNonce] = useState(0)
  const [showAddRel, setShowAddRel] = useState(false)
  const [relTargetId, setRelTargetId] = useState('')
  const [relLabel, setRelLabel] = useState('')
  const [relNote, setRelNote] = useState('')
  const [confirmDeleteEntityId, setConfirmDeleteEntityId] = useState<string | null>(null)
  const [confirmDeleteRelId, setConfirmDeleteRelId] = useState<string | null>(null)

  const shellRef = useRef<HTMLDivElement | null>(null)

  useEffect(() => {
    setKindFilter('all')
    setSearch('')
    setSubgraphHops(0)
    setShowAddRel(false)
    setConfirmDeleteEntityId(null)
    setConfirmDeleteRelId(null)
    setDominoScenario('')
  }, [activeRealmId])

  useEffect(() => {
    setConfirmDeleteEntityId(null)
    setConfirmDeleteRelId(null)
  }, [selectedEntityId])

  const ragEntitySet = useMemo(
    () => new Set((graphRAGResult?.entities || []).map((h) => h.entity.id)),
    [graphRAGResult],
  )

  const activeRealmObj = realms.find((r) => r.id === activeRealmId)
  const realmKind = useMemo(
    () => resolveRealmKind(activeRealmObj, activeRealmId),
    [activeRealmId, activeRealmObj],
  )
  const blueprint = useMemo(
    () => getRealmBlueprint(realmKind, activeRealmObj?.name),
    [activeRealmObj?.name, realmKind],
  )
  const isWorkOrPanoramic = realmKind === 'work' || realmKind === 'panoramic'

  // Unified Self Sun Anchor ("One Self, Multiple Realms"):
  // Every Realm orbits the same central owner star.
  // - In panoramic (全域) view, merge duplicate per-realm self-person anchors into a single central star
  //   and remap all connected relations onto it (avoiding 3 duplicate "Me" nodes across realms).
  // - When a single non-work Realm has entities but no realm-local `is_self` record, anchor the owner's
  //   virtual central star cleanly and connect unlinked stars via subtle orbital tethers.
  const { effectiveEntities, effectiveRelations } = useMemo(() => {
    const isSelfPerson = (e: NoosphereEntity) =>
      Boolean(e.is_self) && (!e.kind || e.kind.toLowerCase() === 'person')
    const selfPersons = entities.filter(isSelfPerson)
    if (selfPersons.length > 1) {
      const deg = new Map<string, number>()
      for (const r of relations) {
        deg.set(r.from_id, (deg.get(r.from_id) || 0) + 1)
        deg.set(r.to_id, (deg.get(r.to_id) || 0) + 1)
      }
      const primary = [...selfPersons].sort((a, b) => {
        const dd = (deg.get(b.id) || 0) - (deg.get(a.id) || 0)
        if (dd !== 0) return dd
        const aSum = a.summary?.trim() ? 1 : 0
        const bSum = b.summary?.trim() ? 1 : 0
        if (aSum !== bSum) return bSum - aSum
        const aWork = a.realm_id === 'realm_work' || a.realm_id.toLowerCase().includes('work') ? 1 : 0
        const bWork = b.realm_id === 'realm_work' || b.realm_id.toLowerCase().includes('work') ? 1 : 0
        if (aWork !== bWork) return bWork - aWork
        return (b.importance || 0) - (a.importance || 0) || a.id.localeCompare(b.id)
      })[0]
      const remap = new Map<string, string>()
      let mergedSummary = primary.summary || ''
      const mergedTags = new Set(primary.tags || [])
      const mergedAliases = new Set(primary.aliases || [])
      for (const dup of selfPersons) {
        if (dup.id === primary.id) continue
        remap.set(dup.id, primary.id)
        if (!mergedSummary.trim() && dup.summary?.trim()) mergedSummary = dup.summary
        for (const t of dup.tags || []) mergedTags.add(t)
        for (const al of dup.aliases || []) mergedAliases.add(al)
      }
      const unifiedPrimary: NoosphereEntity = {
        ...primary,
        summary: mergedSummary,
        tags: [...mergedTags],
        aliases: [...mergedAliases],
      }
      const mergedEntities = entities
        .filter((e) => !remap.has(e.id))
        .map((e) => (e.id === primary.id ? unifiedPrimary : e))
      const seenEdge = new Map<string, number>()
      const mergedRelations: NoosphereRelation[] = []
      for (const rel of relations) {
        const from_id = remap.get(rel.from_id) || rel.from_id
        const to_id = remap.get(rel.to_id) || rel.to_id
        if (from_id === to_id) continue
        const lbl = (rel.label || rel.rel || '').trim().toLowerCase()
        const k = `${from_id}\0${to_id}\0${lbl}`
        const nextRel = from_id === rel.from_id && to_id === rel.to_id ? rel : { ...rel, from_id, to_id }
        const existingIdx = seenEdge.get(k)
        if (existingIdx !== undefined) {
          if ((nextRel.weight || 0) > (mergedRelations[existingIdx].weight || 0)) {
            mergedRelations[existingIdx] = nextRel
          }
          continue
        }
        seenEdge.set(k, mergedRelations.length)
        mergedRelations.push(nextRel)
      }
      return { effectiveEntities: mergedEntities, effectiveRelations: mergedRelations }
    }

    const hasRealSelf = entities.some((e) => e.is_self)
    const ownerName = (ownerIdentity?.owner_name || '').trim()
    if (hasRealSelf || !ownerName || entities.length === 0) {
      return { effectiveEntities: entities, effectiveRelations: relations }
    }
    const virtualSelf: NoosphereEntity = {
      id: VIRTUAL_SELF_ENTITY_ID,
      realm_id: activeRealmId || entities[0]?.realm_id || 'realm_life',
      kind: 'person',
      name: ownerName,
      summary: activeRealmObj?.subtitle || '识海圆心 · 本人',
      status: 'active',
      importance: 5,
      is_self: true,
      created_at: ownerIdentity?.created_at || '',
      updated_at: ownerIdentity?.updated_at || '',
    }
    const synthesizedRels: NoosphereRelation[] = []
    for (const ent of entities) {
      const label =
        ent.kind === 'place'
          ? '关联地点'
          : ent.kind === 'person'
            ? '重要人际'
            : ent.kind === 'asset'
              ? '关注标的'
              : '本域关联'
      synthesizedRels.push({
        id: `${VIRTUAL_ORBIT_REL_PREFIX}${ent.id}`,
        realm_id: ent.realm_id,
        from_id: VIRTUAL_SELF_ENTITY_ID,
        to_id: ent.id,
        rel: 'focus',
        label,
        weight: 2,
        created_at: ent.created_at,
        updated_at: ent.updated_at,
      })
    }
    return {
      effectiveEntities: [virtualSelf, ...entities],
      effectiveRelations: [...relations, ...synthesizedRels],
    }
  }, [activeRealmId, activeRealmObj?.subtitle, entities, ownerIdentity?.created_at, ownerIdentity?.owner_name, ownerIdentity?.updated_at, relations])

  // Scope commitment gravity alerts strictly to entities currently visible in this Realm
  const scopedEntityAlerts = useMemo(() => {
    if (!entityAlerts) return undefined
    const idSet = new Set(effectiveEntities.map((e) => e.id))
    const next: Record<string, NoosphereEntityGravityAlert> = {}
    for (const [id, alert] of Object.entries(entityAlerts)) {
      if (idSet.has(id)) next[id] = alert
    }
    return next
  }, [effectiveEntities, entityAlerts])
  const scopedAlertCount = scopedEntityAlerts ? Object.keys(scopedEntityAlerts).length : 0

  const filteredEntities = useMemo(() => {
    const q = search.trim().toLowerCase()
    const activeFilterObj = blueprint.constellationFilters.find((f) => f.key === kindFilter)
    return effectiveEntities.filter((e) => {
      if (ragEntitySet.size > 0 && ragEntitySet.has(e.id)) return true
      if (e.is_self && kindFilter === 'all' && !q) return true
      if (kindFilter !== 'all') {
        if (activeFilterObj?.matchKinds) {
          if (!activeFilterObj.matchKinds.includes(e.kind)) return false
        } else if (e.kind !== kindFilter) {
          return false
        }
      }
      if (q) {
        const attrVals = e.attributes
          ? Object.entries(e.attributes)
              .map(([k, v]) => `${k} ${typeof v === 'string' ? v : JSON.stringify(v)}`)
              .join(' ')
          : ''
        const hay = `${e.name} ${e.summary || ''} ${(e.aliases || []).join(' ')} ${(e.tags || []).join(' ')} ${(e.linked_paths || []).join(' ')} ${attrVals}`.toLowerCase()
        if (!hay.includes(q)) return false
      }
      return true
    })
  }, [blueprint.constellationFilters, effectiveEntities, kindFilter, ragEntitySet, search])

  const effectiveSubgraphHops: 0 | 1 | 2 = selectedEntityId ? subgraphHops : 0

  const { layout, subgraphEdgeIds } = useMemo(() => {
    if ((effectiveSubgraphHops === 1 || effectiveSubgraphHops === 2) && selectedEntityId) {
      const sub = computeSubgraphOrreryLayout(
        selectedEntityId,
        filteredEntities,
        effectiveRelations,
        realms,
        effectiveSubgraphHops,
      )
      return { layout: sub.layout, subgraphEdgeIds: sub.visibleRelationIds }
    }
    return {
      layout: computeOrreryLayout(filteredEntities, realms, activeRealmId),
      subgraphEdgeIds: null as Set<string> | null,
    }
  }, [activeRealmId, effectiveRelations, effectiveSubgraphHops, filteredEntities, realms, selectedEntityId])

  const visibleStarIds = useMemo(
    () => new Set(layout.stars.map((s) => s.entity.id)),
    [layout.stars],
  )

  const visibleRelations = useMemo(
    () =>
      effectiveRelations.filter(
        (r) =>
          visibleStarIds.has(r.from_id) &&
          visibleStarIds.has(r.to_id) &&
          (!subgraphEdgeIds || subgraphEdgeIds.has(r.id)),
      ),
    [effectiveRelations, visibleStarIds, subgraphEdgeIds],
  )

  const focusEntityId = selectedEntityId || hoveredEntityId

  const spotlight = useMemo(
    () => getSpotlightSet(focusEntityId, visibleRelations, effectiveSubgraphHops === 2 ? 2 : 1),
    [effectiveSubgraphHops, focusEntityId, visibleRelations],
  )

  const selectedEntity = useMemo(
    () => effectiveEntities.find((e) => e.id === selectedEntityId) || null,
    [effectiveEntities, selectedEntityId],
  )
  const isSelectedVirtualSelf = selectedEntity?.id === VIRTUAL_SELF_ENTITY_ID

  const selectedLinkedPaths = useMemo(
    () => (selectedEntity?.linked_paths || []).map((p) => p.trim()).filter(Boolean),
    [selectedEntity],
  )

  const selectedAttributes = useMemo(() => {
    if (!selectedEntity?.attributes) return [] as Array<{ key: string; value: string }>
    const rows: Array<{ key: string; value: string }> = []
    for (const [k, raw] of Object.entries(selectedEntity.attributes)) {
      const key = k.trim()
      if (!key || raw === null || raw === undefined) continue
      let val = ''
      if (typeof raw === 'string') {
        val = raw.trim()
      } else if (typeof raw === 'number' || typeof raw === 'boolean') {
        val = String(raw)
      } else if (Array.isArray(raw)) {
        val = raw
          .map((item) => (typeof item === 'string' ? item.trim() : JSON.stringify(item)))
          .filter(Boolean)
          .join('、')
      } else {
        try {
          val = JSON.stringify(raw)
        } catch {
          val = String(raw)
        }
      }
      if (val) rows.push({ key, value: val })
    }
    return rows
  }, [selectedEntity])

  const selectedRealm = useMemo(
    () => (selectedEntity ? realms.find((r) => r.id === selectedEntity.realm_id) || null : null),
    [realms, selectedEntity],
  )

  const selectedRelations = useMemo(() => {
    if (!selectedEntity) return []
    const entityMap = new Map(effectiveEntities.map((e) => [e.id, e]))
    return effectiveRelations
      .filter((r) => r.from_id === selectedEntity.id || r.to_id === selectedEntity.id)
      .map((r) => {
        const outgoing = r.from_id === selectedEntity.id
        const other = entityMap.get(outgoing ? r.to_id : r.from_id)
        return { relation: r, other, outgoing }
      })
      .filter((item) => Boolean(item.other))
  }, [effectiveEntities, effectiveRelations, selectedEntity])

  const selectedMemories = useMemo(() => {
    if (!selectedEntity) return []
    const lowerName = selectedEntity.name.toLowerCase()
    return memories
      .filter(
        (m) =>
          m.status !== 'superseded' &&
          ((m.entity_ids || []).includes(selectedEntity.id) ||
            m.title.toLowerCase().includes(lowerName) ||
            m.content.toLowerCase().includes(lowerName)),
      )
      .slice(0, 8)
  }, [memories, selectedEntity])

  const selectedSessions = useMemo(() => {
    if (!selectedEntity) return []
    const keys = new Set(selectedEntity.linked_session_keys || [])
    const proj = (selectedEntity.linked_project || '').toLowerCase()
    const name = selectedEntity.name.toLowerCase()
    return liveSessions
      .filter(
        (s) =>
          keys.has(s.key) ||
          (proj && (s.project_name || '').toLowerCase() === proj) ||
          s.title.toLowerCase().includes(name),
      )
      .slice(0, 5)
  }, [liveSessions, selectedEntity])

  const resetView = () => {
    setZoom(1)
    setResetNonce((n) => n + 1)
  }

  const hoveredEntity = useMemo(
    () => (hoveredEntityId ? effectiveEntities.find((e) => e.id === hoveredEntityId) || null : null),
    [effectiveEntities, hoveredEntityId],
  )
  const hoveredAlert =
    radarEnabled && hoveredEntityId && scopedEntityAlerts?.[hoveredEntityId]
      ? scopedEntityAlerts[hoveredEntityId]
      : null
  const selectedAlert =
    selectedEntity && scopedEntityAlerts?.[selectedEntity.id] ? scopedEntityAlerts[selectedEntity.id] : null

  const relationDegreeById = useMemo(() => {
    const deg = new Map<string, number>()
    for (const r of visibleRelations) {
      deg.set(r.from_id, (deg.get(r.from_id) || 0) + 1)
      deg.set(r.to_id, (deg.get(r.to_id) || 0) + 1)
    }
    return deg
  }, [visibleRelations])

  const showDecisionDrawer = Boolean(
    !selectedEntity && decisionDrawerOpen && onCalibrateDecision && onOpenNewDecision,
  )
  const hasDrawerOpen = Boolean(selectedEntity || showDecisionDrawer)

  return (
    <div ref={shellRef} className={`noo-constellation-shell is-atlas${hasDrawerOpen ? ' has-drawer' : ''}`}>
      {/* Unified Theme-Matched 3D Stratified Topology Engine */}
      <ConstellationCosmosCanvas
        hostRef={shellRef}
        stars={layout.stars}
        relations={visibleRelations}
        realms={realms}
        activeRealmId={activeRealmId}
        selectedEntityId={selectedEntityId}
        hoveredEntityId={hoveredEntityId}
        spotlightNodeIds={spotlight.nodeIds}
        spotlightEdgeIds={spotlight.edgeIds}
        effectiveSubgraphHops={effectiveSubgraphHops}
        radarEnabled={radarEnabled}
        entityAlerts={scopedEntityAlerts}
        dominoResult={dominoResult}
        dominoEntitySet={dominoEntitySet}
        dominoEdgeSet={dominoEdgeSet}
        dominoHopByEntity={dominoHopByEntity}
        ragEntitySet={ragEntitySet}
        mode3D={mode3D}
        zoom={zoom}
        motionPaused={motionPaused}
        resetNonce={resetNonce}
        onZoomChange={setZoom}
        onHoverEntity={setHoveredEntityId}
        onSelectEntity={(id) => {
          onSelectEntity(id)
          if (!id) setSubgraphHops(0)
          else setShowAddRel(false)
        }}
      />

      {/* Top-Left Minimal Frosted Atlas HUD */}
      <div className="noo-constellation-hud">
        <span className="noo-constellation-hud-title">
          {effectiveSubgraphHops > 0 && selectedEntity
            ? `${selectedEntity.name} · ${effectiveSubgraphHops} 跳脉络子图`
            : activeRealmObj
              ? `${activeRealmObj.name} · 识海脉络`
              : '全景识海 · 多域脉络'}
        </span>
        <span className="noo-constellation-hud-sub">
          {layout.stars.length} 节点 · {visibleRelations.length} 关联 ·{' '}
          {effectiveSubgraphHops > 0
            ? '局部脉络视角，底栏可切回全域'
            : mode3D
              ? activeRealmObj
                ? '语义分层拓扑 · 拖拽旋转 · 滚轮缩放 · 点击节点聚焦'
                : '多域分层拓扑 · 拖拽旋转 · 滚轮缩放 · 点击节点聚焦'
              : '拖拽平移 · 滚轮缩放 · 点击节点查看详情'}
        </span>
        <div className="noo-hud-pills">
          {(isWorkOrPanoramic || scopedAlertCount > 0) && (
            <button
              type="button"
              className={`noo-hud-pill${radarEnabled ? ' is-orange' : ''}`}
              onClick={() => setRadarEnabled((v) => !v)}
            >
              <IconTargetArrow size={14} />
              承诺高亮 {radarEnabled ? '● 开启' : '○ 关闭'}
              {scopedAlertCount > 0 && (
                <span className="noo-hud-pill-count">{scopedAlertCount}</span>
              )}
            </button>
          )}
          <button
            type="button"
            className={`noo-hud-pill${mode3D ? ' is-cobalt' : ''}`}
            onClick={() => setMode3D((v) => !v)}
            title="切换 3D 分层拓扑与 2D 平面脉络"
          >
            <IconLayersSubtract size={14} />
            {mode3D ? '3D 分层' : '平面 2D'}
          </button>
          <button
            type="button"
            className="noo-hud-pill"
            onClick={() => setMotionPaused((v) => !v)}
            title={motionPaused ? '恢复全息缓慢自转与脉冲' : '暂停持续动效'}
          >
            {motionPaused ? <IconPlayerPlay size={13} /> : <IconPlayerPause size={13} />}
            {motionPaused ? '开启动效' : '暂停动效'}
          </button>
          {onToggleDecisionDrawer && (
            <button
              type="button"
              className={`noo-hud-pill${decisionDrawerOpen && !selectedEntity ? ' is-cobalt' : ''}`}
              onClick={() => {
                if (selectedEntity) onSelectEntity(null)
                onToggleDecisionDrawer(!(decisionDrawerOpen && !selectedEntity))
              }}
            >
              <IconScale size={14} />
              决策回访
              {(decisionsData?.due?.length || 0) > 0 && (
                <span className="noo-hud-pill-count">{decisionsData?.due?.length}</span>
              )}
            </button>
          )}
        </div>
        {hoveredEntity && hoveredAlert && (
          <div className={`noo-hud-radar-toast is-${hoveredAlert.severity}`} role="status">
            <span className="noo-hud-radar-dot" aria-hidden="true" />
            <strong>{hoveredEntity.name}</strong>
            <span>{hoveredAlert.badge_text}</span>
          </div>
        )}
      </div>

      {/* Floating Hover Node Telemetry Card (Non-Blocking Precision Readout) */}
      {hoveredEntity && !selectedEntity && !showDecisionDrawer && (
        <div className="noo-star-telemetry" aria-hidden="true">
          <div className="noo-star-telemetry-head">
            <HoloOrbBadge entity={hoveredEntity} size={16} />
            <strong>{hoveredEntity.name}</strong>
            <span className="noo-star-telemetry-kind">{entityKindLabel(hoveredEntity.kind)}</span>
            <span className="noo-star-telemetry-deg">
              {relationDegreeById.get(hoveredEntity.id) || 0} 关联
            </span>
          </div>
          {hoveredEntity.summary && (
            <div className="noo-star-telemetry-sum">{hoveredEntity.summary}</div>
          )}
        </div>
      )}

      {/* Empty Constellation State */}
      {entities.length === 0 && (
        <div
          style={{
            position: 'absolute',
            inset: 0,
            display: 'flex',
            flexDirection: 'column',
            alignItems: 'center',
            justifyContent: 'center',
            pointerEvents: 'none',
            gap: 14,
            zIndex: 5,
          }}
        >
          <HoloOrbBadge entity={{ kind: 'person', is_self: true }} size={44} />
          <div style={{ fontSize: 15, fontWeight: 650, color: 'var(--noo-ink)' }}>
            识海脉络暂无节点
          </div>
          <div style={{ fontSize: 13, color: 'var(--noo-ink-muted)', maxWidth: 420, textAlign: 'center' }}>
            手动添加第一个节点，或在识海对话中自然聊起人物、地点与关注事项，系统会自动为你沉淀。
          </div>
          <button
            type="button"
            className="noo-btn noo-btn-primary"
            style={{ pointerEvents: 'auto' }}
            onClick={onOpenNewEntity}
          >
            <IconPlus size={15} />
            新建节点
          </button>
        </div>
      )}

      {/* Empty Filtered State (when entities exist, but filters hide all) */}
      {entities.length > 0 && filteredEntities.length === 0 && (
        <div
          className="noo-constellation-empty-filter"
          role="status"
          data-testid="noo-constellation-empty-filter"
        >
          <div style={{ fontSize: 14.5, fontWeight: 650, color: 'var(--noo-ink)' }}>
            当前筛选暂无匹配节点
          </div>
          <div style={{ fontSize: 12.5, color: 'var(--noo-ink-muted)' }}>
            可切换类型标签或清空搜索关键词查看完整脉络。
          </div>
          <button
            type="button"
            className="noo-btn noo-btn-primary noo-btn-sm"
            onClick={() => {
              setKindFilter('all')
              setSearch('')
              onClearGraphRAG?.()
            }}
          >
            重置筛选
          </button>
        </div>
      )}

      {/* Floating Bottom-Left Glass Filter & Zoom Dock */}
      <div className="noo-constellation-dock" role="toolbar" aria-label="脉络筛选与缩放">
        {blueprint.constellationFilters.map((f) => (
          <button
            key={f.key}
            type="button"
            className={`noo-dock-chip${kindFilter === f.key ? ' is-active' : ''}`}
            onClick={() => setKindFilter(f.key)}
          >
            {f.dot && (
              <span
                className="noo-dock-dot"
                style={{ background: f.dot, color: f.dot }}
                aria-hidden="true"
              />
            )}
            {f.label}
          </button>
        ))}
        <span className="noo-dock-sep" />
        <input
          type="search"
          className="noo-dock-search"
          placeholder="搜索节点或关系…"
          value={search}
          onChange={(e) => setSearch(e.target.value)}
          onKeyDown={(e) => {
            if (e.key === 'Enter' && search.trim() && onRunGraphRAG) {
              e.preventDefault()
              onRunGraphRAG(search.trim())
            }
          }}
        />
        {onRunGraphRAG && (
          <button
            type="button"
            className={`noo-dock-chip${graphRAGResult ? ' is-active' : ''}`}
            disabled={graphRAGLoading || !search.trim()}
            onClick={() => search.trim() && onRunGraphRAG(search.trim())}
            title="多跳语义图谱检索"
          >
            <IconSearch size={13} />
            {graphRAGLoading ? '检索中…' : '图谱检索'}
          </button>
        )}
        <span className="noo-dock-sep" />
        {selectedEntity && (
          <>
            <button
              type="button"
              className={`noo-dock-chip${effectiveSubgraphHops === 0 ? ' is-active' : ''}`}
              onClick={() => {
                setSubgraphHops(0)
                setResetNonce((n) => n + 1)
              }}
              title="显示当前域全部节点"
            >
              全域
            </button>
            <button
              type="button"
              className={`noo-dock-chip${effectiveSubgraphHops === 1 ? ' is-active' : ''}`}
              onClick={() => {
                setSubgraphHops(1)
                setResetNonce((n) => n + 1)
              }}
              title="仅显示选中节点的 1 跳直连子图"
            >
              1跳子图
            </button>
            <button
              type="button"
              className={`noo-dock-chip${effectiveSubgraphHops === 2 ? ' is-active' : ''}`}
              onClick={() => {
                setSubgraphHops(2)
                setResetNonce((n) => n + 1)
              }}
              title="仅显示选中节点的 1~2 跳关联子图"
            >
              2跳子图
            </button>
            <span className="noo-dock-sep" />
          </>
        )}
        <button type="button" className="noo-dock-chip" aria-label="缩小" onClick={() => setZoom((z) => Math.max(0.45, Number((z - 0.15).toFixed(2))))}>
          <IconMinus size={14} />
        </button>
        <span style={{ fontSize: 11.5, color: 'var(--noo-ink-muted)', minWidth: 38, textAlign: 'center' }}>
          {Math.round(zoom * 100)}%
        </span>
        <button type="button" className="noo-dock-chip" aria-label="放大" onClick={() => setZoom((z) => Math.min(2.2, Number((z + 0.15).toFixed(2))))}>
          <IconPlus size={14} />
        </button>
        <button type="button" className="noo-dock-chip" aria-label="重置视图" title="重置视图" onClick={resetView}>
          <IconFocusCentered size={14} />
        </button>
        <span className="noo-dock-sep" />
        <button type="button" className="noo-dock-chip is-active" onClick={onOpenNewEntity}>
          <IconPlus size={14} />
          节点
        </button>
      </div>

      {/* Floating Impact Propagation Result Overlay */}
      {dominoResult && (
        <aside className="noo-v4-floating-card noo-v4-domino-card" aria-label="影响推演结果">
          <div className="noo-card-head-row" style={{ marginBottom: 8 }}>
            <div style={{ display: 'flex', alignItems: 'center', gap: 6 }}>
              <IconFlame size={15} style={{ color: 'var(--noo-orange)' }} />
              <strong style={{ fontSize: 13 }}>影响推演 · {dominoResult.source_entity_name}</strong>
            </div>
            <button
              type="button"
              className="noo-btn noo-btn-ghost noo-btn-xs"
              onClick={() => onClearDomino?.()}
            >
              <IconX size={13} />
              退出推演
            </button>
          </div>
          <div className="noo-v4-domino-meta">
            <span className="noo-badge is-orange">波及 {dominoResult.blast_radius_count} 个节点</span>
            {dominoResult.notify_people.length > 0 && (
              <span className="noo-badge is-cobalt">建议同步：{dominoResult.notify_people.slice(0, 3).join('、')}</span>
            )}
          </div>
          {dominoResult.triggered_redlines.length > 0 && (
            <div className="noo-v4-domino-redline">
              命中红线：{dominoResult.triggered_redlines.join(' / ')}
            </div>
          )}
          <div className="noo-v4-domino-waves">
            {dominoResult.waves.slice(0, 4).map((w) => (
              <button
                key={w.entity_id}
                type="button"
                className="noo-v4-wave-row"
                onClick={() => onSelectEntity(w.entity_id)}
              >
                <span className={`noo-badge ${w.hop === 1 ? 'is-orange' : 'is-cobalt'}`}>{w.hop}跳</span>
                <span className="noo-v4-wave-name">{w.entity_name}</span>
                <span className="noo-muted-xs">风险 {w.risk_score}%</span>
              </button>
            ))}
          </div>
          <div className="noo-nudge-box" style={{ marginTop: 8 }}>
            <div className="noo-nudge-text">{dominoResult.heads_up_script}</div>
            {onCopyText && (
              <button
                type="button"
                className="noo-btn noo-btn-ghost noo-btn-xs"
                onClick={() => onCopyText(dominoResult.heads_up_script, '沟通话术')}
              >
                <IconCopy size={12} />
                复制话术
              </button>
            )}
          </div>
        </aside>
      )}

      {/* Floating Graph Semantic Search Results */}
      {graphRAGResult && !dominoResult && (
        <aside className="noo-v4-floating-card noo-v4-rag-card" aria-label="图谱检索结果">
          <div className="noo-card-head-row" style={{ marginBottom: 6 }}>
            <strong style={{ fontSize: 13 }}>图谱检索 · {graphRAGResult.query}</strong>
            <button
              type="button"
              className="noo-icon-btn"
              aria-label="关闭图谱检索结果"
              onClick={() => onClearGraphRAG?.()}
            >
              <IconX size={13} />
            </button>
          </div>
          <div className="noo-muted-xs" style={{ marginBottom: 8 }}>{graphRAGResult.summary}</div>
          <div className="noo-v4-domino-waves">
            {graphRAGResult.entities.slice(0, 5).map((hit) => (
              <button
                key={hit.entity.id}
                type="button"
                className="noo-v4-wave-row"
                onClick={() => onSelectEntity(hit.entity.id)}
              >
                <span className={`noo-badge ${hit.hop === 0 ? 'is-cobalt' : 'is-teal'}`}>
                  {hit.hop === 0 ? '直接命中' : `${hit.hop}跳`}
                </span>
                <span className="noo-v4-wave-name">{hit.entity.name}</span>
                <span className="noo-muted-xs">{hit.reasons?.[0] || ''}</span>
              </button>
            ))}
          </div>
        </aside>
      )}

      {/* Right Decision Journal & Evolution Drawer (when no entity dossier is open) */}
      {showDecisionDrawer && onCalibrateDecision && onOpenNewDecision && (
        <DecisionJournalDrawer
          data={decisionsData}
          calibrating={calibratingDecision}
          realmKind={realmKind}
          focusedDecisionId={focusedDecisionId}
          onCalibrate={onCalibrateDecision}
          onOpenNewDecision={onOpenNewDecision}
          onClose={() => onToggleDecisionDrawer?.(false)}
        />
      )}

      {/* Right Detail Dossier Drawer */}
      {selectedEntity && (
        <aside className="noo-dossier-drawer" aria-label={`${selectedEntity.name} 详细档案`}>
          <div className="noo-dossier-head">
            <div className="noo-dossier-identity">
              <HoloOrbBadge entity={selectedEntity} size={30} />
              <div style={{ minWidth: 0 }}>
                <h3 className="noo-dossier-name">{selectedEntity.name}</h3>
                <div className="noo-dossier-sub">
                  <span className={`noo-badge ${(STATUS_META[selectedEntity.status || 'active'] || STATUS_META.active).cls}`}>
                    {entityKindLabel(selectedEntity.kind)} · {(STATUS_META[selectedEntity.status || 'active'] || STATUS_META.active).label}
                  </span>
                  {selectedRealm && (
                    <span className="noo-badge">
                      {selectedRealm.isolation === 'strict' && <IconLock size={11} />}
                      {selectedRealm.name}域
                    </span>
                  )}
                </div>
              </div>
            </div>
            <div style={{ display: 'flex', gap: 4 }}>
              {isSelectedVirtualSelf ? (
                onOpenIdentity && (
                  <button
                    type="button"
                    className="noo-btn noo-btn-ghost"
                    aria-label="编辑识海档案"
                    onClick={onOpenIdentity}
                  >
                    <IconEdit size={15} />
                  </button>
                )
              ) : (
                <>
                  <button
                    type="button"
                    className="noo-btn noo-btn-ghost"
                    aria-label="编辑节点"
                    onClick={() => onEditEntity(selectedEntity)}
                  >
                    <IconEdit size={15} />
                  </button>
                  <button
                    type="button"
                    className={`noo-btn noo-btn-ghost${confirmDeleteEntityId === selectedEntity.id ? ' is-danger' : ''}`}
                    aria-label="删除节点"
                    onClick={() => setConfirmDeleteEntityId((cur) => (cur === selectedEntity.id ? null : selectedEntity.id))}
                  >
                    <IconTrash size={15} />
                  </button>
                </>
              )}
              <button
                type="button"
                className="noo-btn noo-btn-ghost"
                aria-label="关闭档案抽屉"
                onClick={() => onSelectEntity(null)}
              >
                <IconX size={16} />
              </button>
            </div>
          </div>

          <div className="noo-dossier-body">
            {confirmDeleteEntityId === selectedEntity.id && (
              <div className="noo-inline-confirm-bar" role="alert">
                <span>确认删除「{selectedEntity.name}」及其关联连线？</span>
                <div style={{ display: 'flex', gap: 6, flexShrink: 0 }}>
                  <button
                    type="button"
                    className="noo-btn noo-btn-danger noo-btn-xs"
                    onClick={() => {
                      setConfirmDeleteEntityId(null)
                      onDeleteEntity(selectedEntity.id)
                    }}
                  >
                    确认删除
                  </button>
                  <button
                    type="button"
                    className="noo-btn noo-btn-ghost noo-btn-xs"
                    onClick={() => setConfirmDeleteEntityId(null)}
                  >
                    取消
                  </button>
                </div>
              </div>
            )}

            {/* Collaboration & Reliability Overview */}
            {selectedEntityPulse && selectedEntityPulse.entity_id === selectedEntity.id && (
              <div className="noo-v4-pulse-box">
                <div className="noo-dossier-sec-label" style={{ marginBottom: 6 }}>
                  <span style={{ display: 'inline-flex', alignItems: 'center', gap: 5 }}>
                    <IconActivityHeartbeat size={13} />
                    协作概览
                  </span>
                  {selectedEntityPulse.risk_tag && (
                    <span className={`noo-badge ${selectedEntityPulse.overdue_count > 0 ? 'is-orange' : 'is-teal'}`}>
                      {selectedEntityPulse.risk_tag}
                    </span>
                  )}
                </div>
                <div className="noo-v4-pulse-metrics">
                  <div>
                    <div className="noo-v4-metric-num">{selectedEntityPulse.reliability_score}%</div>
                    <div className="noo-muted-xs">履约率</div>
                  </div>
                  <div>
                    <div className="noo-v4-metric-num">
                      {selectedEntityPulse.temperature === 'hot'
                        ? '高频'
                        : selectedEntityPulse.temperature === 'warm'
                          ? '活跃'
                          : selectedEntityPulse.temperature === 'cool'
                            ? '渐冷'
                            : '沉默'}
                    </div>
                    <div className="noo-muted-xs">{selectedEntityPulse.days_since_last_touch}天前互动</div>
                  </div>
                  <div>
                    <div className="noo-v4-metric-num">
                      {selectedEntityPulse.owed_to_me_count}/{selectedEntityPulse.i_owe_count}
                    </div>
                    <div className="noo-muted-xs">对方待交/我方待办</div>
                  </div>
                </div>
                <div className="noo-v4-pulse-hint">{selectedEntityPulse.relationship_hint}</div>
                {selectedEntityPulse.timeline && selectedEntityPulse.timeline.length > 0 && (
                  <div className="noo-pulse-mini-timeline">
                    <div className="noo-v4-mini-head" style={{ marginTop: 8 }}>近期互动轨迹</div>
                    {selectedEntityPulse.timeline.slice(0, 4).map((item, idx) => (
                      <div key={`${item.date}-${idx}`} className="noo-pulse-tl-row">
                        <span className="noo-muted-xs">{item.date.slice(5, 10)}</span>
                        <span className="noo-mini-tag">{TIMELINE_KIND_LABEL[item.kind] || item.kind}</span>
                        <span className="noo-pulse-tl-title">{item.title}</span>
                      </div>
                    ))}
                  </div>
                )}
              </div>
            )}

            {/* Gravity Radar Commitment Alert Callout */}
            {selectedAlert && (
              <div className={`noo-dossier-radar-box is-${selectedAlert.severity}`}>
                <div className="noo-dossier-radar-head">
                  <IconTargetArrow size={15} />
                  <span>
                    {selectedAlert.severity === 'overdue'
                      ? '承诺逾期预警'
                      : selectedAlert.severity === 'due_soon'
                        ? '近期到期承诺'
                        : '重点跟进承诺'}
                  </span>
                </div>
                <div className="noo-dossier-radar-text">{selectedAlert.badge_text}</div>
              </div>
            )}

            {/* Summary */}
            <div>
              <div className="noo-dossier-sec-label">概述</div>
              <p className="noo-dossier-text">
                {selectedEntity.summary || '暂无详细概述，点击右上角编辑或在日常对话中持续完善。'}
              </p>
              {selectedEntity.aliases && selectedEntity.aliases.length > 0 && (
                <div style={{ fontSize: 12, color: 'var(--noo-ink-muted)', marginTop: 6 }}>
                  别名：{selectedEntity.aliases.join(' / ')}
                </div>
              )}
              {selectedEntity.tags && selectedEntity.tags.length > 0 && (
                <div style={{ display: 'flex', gap: 6, flexWrap: 'wrap', marginTop: 10 }}>
                  {selectedEntity.tags.map((t) => (
                    <span key={t} className="noo-prov-pill">
                      {t}
                    </span>
                  ))}
                </div>
              )}
            </div>

            {/* Linked Paths (Local Folders / Docs / Code Repos / URLs) */}
            {selectedLinkedPaths.length > 0 && (
              <div data-testid="noo-dossier-linked-paths">
                <div className="noo-dossier-sec-label">关联路径 ({selectedLinkedPaths.length})</div>
                <div className="noo-dossier-paths">
                  {selectedLinkedPaths.map((p) => {
                    const isUrl = /^https?:\/\//i.test(p)
                    return (
                      <div key={p} className="noo-dossier-path-row" title={p}>
                        <span className="noo-dossier-path-icon" aria-hidden="true">
                          {isUrl ? <IconLink size={13} /> : <IconFolder size={13} />}
                        </span>
                        <span className="noo-dossier-path-text">{p}</span>
                        <div className="noo-dossier-path-actions">
                          <button
                            type="button"
                            className="noo-dossier-path-btn"
                            aria-label={`复制路径 ${p}`}
                            title="复制路径"
                            onClick={() => {
                              if (onCopyText) {
                                onCopyText(p, '路径')
                              } else {
                                void navigator.clipboard?.writeText(p)
                              }
                            }}
                          >
                            <IconCopy size={13} />
                          </button>
                          {onOpenPath && (
                            <button
                              type="button"
                              className="noo-dossier-path-btn"
                              aria-label={`打开路径 ${p}`}
                              title={isUrl ? '在浏览器打开' : '打开目录/文件'}
                              onClick={() => onOpenPath(p)}
                            >
                              <IconExternalLink size={13} />
                            </button>
                          )}
                        </div>
                      </div>
                    )
                  })}
                </div>
              </div>
            )}

            {/* Structured Attributes */}
            {selectedAttributes.length > 0 && (
              <div data-testid="noo-dossier-attributes">
                <div className="noo-dossier-sec-label">属性 ({selectedAttributes.length})</div>
                <dl className="noo-dossier-attrs">
                  {selectedAttributes.map(({ key, value }) => {
                    const looksCopyable = /^https?:\/\/|^[A-Za-z]:\\|^\//.test(value)
                    return (
                      <div key={key} className="noo-dossier-attr-row">
                        <dt className="noo-dossier-attr-key">{key}</dt>
                        <dd className="noo-dossier-attr-val" title={value}>
                          <span>{value}</span>
                          {looksCopyable && onCopyText && (
                            <button
                              type="button"
                              className="noo-dossier-path-btn"
                              aria-label={`复制 ${key}`}
                              title="复制"
                              onClick={() => onCopyText(value, key)}
                            >
                              <IconCopy size={12} />
                            </button>
                          )}
                        </dd>
                      </div>
                    )
                  })}
                </dl>
              </div>
            )}

            {/* Relations */}
            <div>
              <div className="noo-dossier-sec-label">
                <span>关联主体 ({selectedRelations.length})</span>
                {!isSelectedVirtualSelf && (
                  <button
                    type="button"
                    className="noo-btn noo-btn-ghost"
                    onClick={() => setShowAddRel((v) => !v)}
                  >
                    <IconLink size={12} />
                    {showAddRel ? '收起' : '添加连线'}
                  </button>
                )}
              </div>
              {showAddRel && (
                <div
                  style={{
                    padding: 12,
                    borderRadius: 12,
                    border: '1px solid var(--noo-hairline)',
                    background: 'var(--noo-surface-subtle)',
                    marginBottom: 10,
                  }}
                >
                  <div className="noo-field">
                    <label>目标节点</label>
                    <select
                      className="noo-select"
                      value={relTargetId}
                      onChange={(e) => setRelTargetId(e.target.value)}
                    >
                      <option value="">请选择关联节点…</option>
                      {entities
                        .filter((e) => e.id !== selectedEntity.id)
                        .map((e) => (
                          <option key={e.id} value={e.id}>
                            {e.name}（{entityKindLabel(e.kind)}）
                          </option>
                        ))}
                    </select>
                  </div>
                  <div className="noo-field">
                    <label>关系标签</label>
                    <input
                      className="noo-input"
                      placeholder={blueprint.relationLabelPlaceholder}
                      value={relLabel}
                      onChange={(e) => setRelLabel(e.target.value)}
                    />
                    <div className="noo-quick-prompts" style={{ marginTop: 6 }}>
                      {blueprint.relationSuggestions.map((sug) => (
                        <button
                          key={sug}
                          type="button"
                          className="noo-chip-btn"
                          onClick={() => setRelLabel(sug)}
                        >
                          {sug}
                        </button>
                      ))}
                    </div>
                  </div>
                  <div className="noo-field">
                    <label>备注（可选）</label>
                    <input
                      className="noo-input"
                      placeholder={blueprint.relationNotePlaceholder}
                      value={relNote}
                      onChange={(e) => setRelNote(e.target.value)}
                    />
                  </div>
                  <button
                    type="button"
                    className="noo-btn noo-btn-sm noo-btn-primary"
                    disabled={!relTargetId || !relLabel.trim()}
                    onClick={() => {
                      onAddRelation(selectedEntity.id, relTargetId, relLabel.trim(), relLabel.trim(), relNote.trim())
                      setRelTargetId('')
                      setRelLabel('')
                      setRelNote('')
                      setShowAddRel(false)
                    }}
                  >
                    确认建立关系
                  </button>
                </div>
              )}

              {selectedRelations.length === 0 ? (
                <div style={{ fontSize: 12, color: 'var(--noo-ink-soft)' }}>暂无语义连线</div>
              ) : (
                <div className="noo-rel-chips">
                  {selectedRelations.map(({ relation, other }) => {
                    const pendingDel = confirmDeleteRelId === relation.id
                    return (
                      <div key={relation.id} className={`noo-rel-chip${pendingDel ? ' is-confirming' : ''}`}>
                        <button
                          type="button"
                          className="noo-rel-chip-main"
                          onClick={() => other && onSelectEntity(other.id)}
                        >
                          <span>{other?.name}</span>
                          <span className="noo-rel-chip-tag">· {relation.label || relation.rel}</span>
                        </button>
                        {!relation.id.startsWith(VIRTUAL_ORBIT_REL_PREFIX) && (
                          <button
                            type="button"
                            className={`noo-rel-chip-del${pendingDel ? ' is-danger' : ''}`}
                            aria-label={pendingDel ? `确认删除与 ${other?.name} 的关系` : '删除关系'}
                            title={pendingDel ? '再次点击确认删除' : '删除关系'}
                            onClick={() => {
                              if (pendingDel) {
                                setConfirmDeleteRelId(null)
                                onDeleteRelation(relation.id)
                              } else {
                                setConfirmDeleteRelId(relation.id)
                              }
                            }}
                          >
                            {pendingDel ? '删?' : <IconX size={11} />}
                          </button>
                        )}
                      </div>
                    )
                  })}
                </div>
              )}
            </div>

            {/* Dedicated Memory Timeline */}
            <div>
              <div className="noo-dossier-sec-label">记忆时间轴 ({selectedMemories.length})</div>
              {selectedMemories.length === 0 ? (
                <div style={{ fontSize: 12, color: 'var(--noo-ink-soft)' }}>暂无关联记忆</div>
              ) : (
                <div className="noo-mini-timeline">
                  {selectedMemories.map((m) => (
                    <div key={m.id} className="noo-mini-tl-item">
                      <span className="noo-mini-tl-dot" />
                      <div className="noo-mini-tl-title">
                        {m.occurred_at.slice(5, 10)} {m.title}
                      </div>
                      <div className="noo-mini-tl-desc">{m.content.slice(0, 96)}</div>
                    </div>
                  ))}
                </div>
              )}
            </div>

            {/* Linked Live Astrorder Sessions */}
            {selectedSessions.length > 0 && (
              <div>
                <div className="noo-dossier-sec-label">关联星序会话</div>
                <div style={{ display: 'flex', flexDirection: 'column', gap: 7 }}>
                  {selectedSessions.map((sess) => (
                    <button
                      key={sess.key}
                      type="button"
                      className="noo-proposal-item"
                      style={{
                        flexDirection: 'row',
                        alignItems: 'center',
                        justifyContent: 'space-between',
                        padding: '10px 12px',
                        cursor: 'pointer',
                        textAlign: 'left',
                      }}
                      onClick={() => onOpenSession(sess.key)}
                    >
                      <div style={{ minWidth: 0 }}>
                        <div style={{ fontSize: 12.5, fontWeight: 600, color: 'var(--noo-ink)' }}>
                          {sess.title}
                        </div>
                        <div style={{ fontSize: 11, color: 'var(--noo-ink-soft)' }}>
                          {sess.project_name || '星序会话'} · {sess.updated_at.slice(0, 10)}
                        </div>
                      </div>
                      <IconExternalLink size={14} color="var(--noo-ink-soft)" />
                    </button>
                  ))}
                </div>
              </div>
            )}
          </div>

          <div className="noo-dossier-foot" style={{ display: 'flex', flexDirection: 'column', gap: 8 }}>
            {onSimulateDomino && blueprint.showDomino && !selectedEntity.is_self && (
              <div style={{ display: 'flex', gap: 6 }}>
                <input
                  type="text"
                  className="noo-input"
                  style={{ flex: 1, fontSize: 12, padding: '6px 10px' }}
                  placeholder={blueprint.dominoPlaceholder}
                  value={dominoScenario}
                  onChange={(e) => setDominoScenario(e.target.value)}
                />
                <button
                  type="button"
                  className="noo-btn noo-btn-cobalt-outline noo-btn-sm"
                  disabled={dominoLoading}
                  onClick={() => onSimulateDomino(selectedEntity, dominoScenario.trim() || undefined)}
                >
                  <IconFlame size={14} />
                  {dominoLoading ? '推演中…' : '影响推演'}
                </button>
              </div>
            )}
            <button
              type="button"
              className="noo-btn noo-btn-primary"
              style={{ width: '100%' }}
              onClick={() => onMirrorAboutEntity(selectedEntity)}
            >
              <IconSparkles size={15} />
              围绕此节点推演
            </button>
          </div>
        </aside>
      )}
    </div>
  )
}
