import type {
  NoosphereEntity,
  NoosphereRealm,
  NoosphereRelation,
} from '../../api/client'

export interface PositionedStar {
  entity: NoosphereEntity
  x: number
  y: number
  radius: number
  orbitRing: number
  colorKey: 'orange' | 'cobalt' | 'teal' | 'mustard' | 'slate' | 'indigo'
}

export interface RealmNebula {
  realm: NoosphereRealm
  cx: number
  cy: number
  rx: number
  ry: number
  colorKey: 'cobalt' | 'mustard' | 'teal' | 'orange' | 'indigo' | 'slate'
}

export interface OrreryLayout {
  centerX: number
  centerY: number
  stars: PositionedStar[]
  nebulas: RealmNebula[]
  rings: number[]
}

export const ENTITY_KIND_META: Record<
  string,
  { label: string; colorKey: PositionedStar['colorKey'] }
> = {
  person: { label: '人物', colorKey: 'teal' },
  org: { label: '组织', colorKey: 'slate' },
  project: { label: '项目', colorKey: 'cobalt' },
  system: { label: '系统', colorKey: 'indigo' },
  asset: { label: '资产', colorKey: 'mustard' },
  goal: { label: '目标', colorKey: 'mustard' },
  place: { label: '场所', colorKey: 'slate' },
  habit: { label: '节律', colorKey: 'teal' },
  concept: { label: '概念', colorKey: 'slate' },
}

export const REALM_ACCENT_HEX: Record<string, string> = {
  cobalt: '#4070cf',
  orange: '#df5f26',
  teal: '#578576',
  mustard: '#c09038',
  indigo: '#586f91',
  slate: '#76726a',
}

export const STAR_PALETTE: Record<
  PositionedStar['colorKey'],
  { light: string; mid: string; dark: string; dot: string; cssGrad: string }
> = {
  orange: {
    light: '#f39866',
    mid: '#df5f26',
    dark: '#b34214',
    dot: '#df5f26',
    cssGrad: 'radial-gradient(circle at 34% 28%, #f39866, #df5f26 60%, #b34214)',
  },
  teal: {
    light: '#94baab',
    mid: '#578576',
    dark: '#395d51',
    dot: '#578576',
    cssGrad: 'radial-gradient(circle at 34% 28%, #94baab, #578576 60%, #395d51)',
  },
  cobalt: {
    light: '#82a7eb',
    mid: '#4070cf',
    dark: '#284c96',
    dot: '#4070cf',
    cssGrad: 'radial-gradient(circle at 34% 28%, #82a7eb, #4070cf 60%, #284c96)',
  },
  indigo: {
    light: '#96a9c4',
    mid: '#586f91',
    dark: '#3b4e6b',
    dot: '#586f91',
    cssGrad: 'radial-gradient(circle at 34% 28%, #96a9c4, #586f91 60%, #3b4e6b)',
  },
  slate: {
    light: '#b0aba2',
    mid: '#76726a',
    dark: '#514e48',
    dot: '#76726a',
    cssGrad: 'radial-gradient(circle at 34% 28%, #b0aba2, #76726a 60%, #514e48)',
  },
  mustard: {
    light: '#e6c47e',
    mid: '#c09038',
    dark: '#8d641d',
    dot: '#c09038',
    cssGrad: 'radial-gradient(circle at 34% 28%, #e6c47e, #c09038 60%, #8d641d)',
  },
}

export function realmAccentColor(accent?: string): string {
  return REALM_ACCENT_HEX[accent || 'cobalt'] || REALM_ACCENT_HEX.cobalt
}

export function entityKindLabel(kind: string): string {
  return ENTITY_KIND_META[kind]?.label || kind || '节点'
}

export function entityColorKey(
  entity: NoosphereEntity,
  realmAccent?: string,
): PositionedStar['colorKey'] {
  if (entity.is_self) return 'orange'
  if (realmAccent === 'mustard' && (entity.kind === 'project' || entity.kind === 'asset')) {
    return 'mustard'
  }
  return ENTITY_KIND_META[entity.kind]?.colorKey || 'slate'
}

export function principleCategoryMeta(cat: string): { label: string; color: string } {
  switch (cat) {
    case 'redline':
      return { label: '硬底线', color: 'var(--noo-orange)' }
    case 'heuristic':
      return { label: '权衡准则', color: 'var(--noo-mustard)' }
    case 'boundary':
      return { label: '职责边界', color: 'var(--noo-teal)' }
    case 'voice':
      return { label: '表达风格', color: 'var(--noo-cobalt)' }
    case 'value':
      return { label: '价值观', color: 'var(--noo-indigo)' }
    default:
      return { label: '原则', color: 'var(--noo-slate)' }
  }
}

export function memoryKindLabel(kind: string): string {
  switch (kind) {
    case 'decision':
      return '决策'
    case 'event':
      return '事件'
    case 'insight':
      return '洞察'
    case 'commitment':
      return '承诺'
    case 'preference':
      return '偏好校准'
    case 'milestone':
      return '里程碑'
    default:
      return '随手记'
  }
}

export function provenanceLabel(sourceType?: string, fallback?: string): string {
  switch (sourceType) {
    case 'meeting':
      return '会议纪要'
    case 'todo_feedback':
      return '待办校准'
    case 'session':
      return '会话提炼'
    case 'mirror':
      return '快速推演'
    case 'nightly_agent':
      return '识海深度梳理'
    case 'nightly_dreamer':
      return '图谱关联发现'
    case 'agent':
      return '识海会话梳理'
    case 'manual':
      return '手动记录'
    default:
      return fallback || '识海记录'
  }
}

/**
 * Computes a calm, non-overlapping astronomical Orrery layout.
 * - In panoramic mode (activeRealmId === ''): arranges non-self entities inside soft
 *   Realm Nebula Clouds orbiting the central Owner Anchor Star.
 * - In single-realm mode: arranges entities across concentric gravity rings by importance.
 */
export function computeOrreryLayout(
  entities: NoosphereEntity[],
  realms: NoosphereRealm[],
  activeRealmId: string,
): OrreryLayout {
  const centerX = 640
  const centerY = 430
  const rings = [148, 256, 362]
  const stars: PositionedStar[] = []
  const nebulas: RealmNebula[] = []

  if (entities.length === 0) {
    return { centerX, centerY, stars, nebulas, rings }
  }

  const realmById = new Map(realms.map((r) => [r.id, r]))
  const selfEntity = entities.find((e) => e.is_self)
  const others = entities.filter((e) => e.id !== selfEntity?.id)

  if (selfEntity) {
    stars.push({
      entity: selfEntity,
      x: centerX,
      y: centerY,
      radius: 44,
      orbitRing: 0,
      colorKey: 'orange',
    })
  }

  // Panoramic Galaxy Mode: cluster entities into translucent Realm Nebulas
  if (!activeRealmId && realms.length > 1) {
    const grouped = new Map<string, NoosphereEntity[]>()
    for (const e of others) {
      const arr = grouped.get(e.realm_id) || []
      arr.push(e)
      grouped.set(e.realm_id, arr)
    }

    const activeRealms = realms.filter((rm) => (grouped.get(rm.id)?.length || 0) > 0)
    const sectorCount = Math.max(activeRealms.length, 1)
    const baseAngles =
      sectorCount === 1
        ? [-Math.PI / 2]
        : sectorCount === 2
          ? [-Math.PI * 0.78, -Math.PI * 0.22]
          : [-Math.PI * 0.78, -Math.PI * 0.2, Math.PI * 0.5]

    activeRealms.forEach((rm, idx) => {
      const list = grouped.get(rm.id) || []
      const angle =
        idx < baseAngles.length
          ? baseAngles[idx]
          : -Math.PI / 2 + (idx / sectorCount) * Math.PI * 2
      const dist = sectorCount === 1 ? 220 : 272
      const cx = centerX + Math.cos(angle) * dist
      const cy = centerY + Math.sin(angle) * (dist * 0.84)
      const clusterRadius = Math.min(168, Math.max(96, 68 + list.length * 8))

      const accentKey = (
        ['cobalt', 'mustard', 'teal', 'orange', 'indigo', 'slate'].includes(rm.accent)
          ? rm.accent
          : 'cobalt'
      ) as RealmNebula['colorKey']

      nebulas.push({
        realm: rm,
        cx,
        cy,
        rx: clusterRadius * 1.18,
        ry: clusterRadius * 0.86,
        colorKey: accentKey,
      })

      const sorted = [...list].sort((a, b) => b.importance - a.importance)
      sorted.forEach((ent, i) => {
        if (sorted.length === 1) {
          stars.push({
            entity: ent,
            x: cx,
            y: cy,
            radius: 22 + ent.importance * 2,
            orbitRing: 1,
            colorKey: entityColorKey(ent, rm.accent),
          })
          return
        }
        const subRing = i < 5 ? 0 : 1
        const ringItems = subRing === 0 ? Math.min(sorted.length, 5) : sorted.length - 5
        const ringIdx = subRing === 0 ? i : i - 5
        const rOrbit = subRing === 0 ? clusterRadius * 0.52 : clusterRadius * 0.92
        const a = -Math.PI * 0.65 + (ringIdx / Math.max(ringItems, 1)) * Math.PI * 2 + subRing * 0.45
        stars.push({
          entity: ent,
          x: cx + Math.cos(a) * rOrbit * 1.08,
          y: cy + Math.sin(a) * rOrbit * 0.82,
          radius: subRing === 0 ? 17 + ent.importance * 2 : 12 + Math.min(ent.importance, 3),
          orbitRing: subRing + 1,
          colorKey: entityColorKey(ent, rm.accent),
        })
      })
    })

    return { centerX, centerY, stars, nebulas, rings }
  }

  // Single-Realm Concentric Gravity Orrery Layout (spacious 3-tier hierarchy for 1..60+ stars)
  const sorted = [...others].sort((a, b) => {
    if (b.importance !== a.importance) return b.importance - a.importance
    if (a.kind !== b.kind) return a.kind.localeCompare(b.kind)
    return a.name.localeCompare(b.name, 'zh-CN')
  })

  const innerRing: NoosphereEntity[] = []
  const midRing: NoosphereEntity[] = []
  const outerRing: NoosphereEntity[] = []

  sorted.forEach((ent, i) => {
    if (ent.importance >= 4 && innerRing.length < 7) {
      innerRing.push(ent)
    } else if (midRing.length < 11 && (ent.importance >= 3 || i < 15)) {
      midRing.push(ent)
    } else {
      outerRing.push(ent)
    }
  })

  const placeRing = (items: NoosphereEntity[], radiusPx: number, ringIdx: number, startAngle: number) => {
    const n = items.length
    if (n === 0) return
    const stagger = ringIdx === 3 && n > 12
    items.forEach((ent, i) => {
      const a = startAngle + (i / n) * Math.PI * 2
      const rm = realmById.get(ent.realm_id)
      const effectiveRadius = stagger ? radiusPx + (i % 2 === 0 ? -10 : 22) : radiusPx
      const r =
        ringIdx === 1
          ? 27 + Math.max(0, ent.importance - 4) * 4
          : ringIdx === 2
            ? 17 + Math.max(0, ent.importance - 3) * 2
            : 12
      stars.push({
        entity: ent,
        x: centerX + Math.cos(a) * effectiveRadius * 1.18,
        y: centerY + Math.sin(a) * effectiveRadius * 0.88,
        radius: r,
        orbitRing: ringIdx,
        colorKey: entityColorKey(ent, rm?.accent),
      })
    })
  }

  placeRing(innerRing, rings[0], 1, -Math.PI * 0.22)
  placeRing(midRing, rings[1], 2, -Math.PI * 0.58)
  placeRing(outerRing, rings[2], 3, -Math.PI * 0.14)

  return { centerX, centerY, stars, nebulas, rings }
}

export function getSpotlightSet(
  selectedId: string | null,
  relations: NoosphereRelation[],
  maxHops: 1 | 2 = 1,
): { nodeIds: Set<string>; hop1Ids: Set<string>; hop2Ids: Set<string>; edgeIds: Set<string> } {
  const nodeIds = new Set<string>()
  const hop1Ids = new Set<string>()
  const hop2Ids = new Set<string>()
  const edgeIds = new Set<string>()
  if (!selectedId) return { nodeIds, hop1Ids, hop2Ids, edgeIds }
  nodeIds.add(selectedId)
  for (const rel of relations) {
    if (rel.from_id === selectedId || rel.to_id === selectedId) {
      edgeIds.add(rel.id)
      const other: string = rel.from_id === selectedId ? rel.to_id : rel.from_id
      nodeIds.add(other)
      if (other !== selectedId) hop1Ids.add(other)
    }
  }
  if (maxHops >= 2 && hop1Ids.size > 0) {
    for (const rel of relations) {
      const fromIn1 = hop1Ids.has(rel.from_id)
      const toIn1 = hop1Ids.has(rel.to_id)
      if (!fromIn1 && !toIn1) continue
      edgeIds.add(rel.id)
      if (!nodeIds.has(rel.from_id)) {
        nodeIds.add(rel.from_id)
        hop2Ids.add(rel.from_id)
      }
      if (!nodeIds.has(rel.to_id)) {
        nodeIds.add(rel.to_id)
        hop2Ids.add(rel.to_id)
      }
    }
  }
  return { nodeIds, hop1Ids, hop2Ids, edgeIds }
}

/**
 * Computes a clean focal Orrery layout centered on one selected entity + its 1-hop
 * (and optional 2-hop) neighbor subgraph, dramatically reducing visual clutter on 40+ star realms.
 */
export function computeSubgraphOrreryLayout(
  centerId: string,
  entities: NoosphereEntity[],
  relations: NoosphereRelation[],
  realms: NoosphereRealm[],
  maxHops: 1 | 2,
): { layout: OrreryLayout; visibleRelationIds: Set<string> } {
  const centerX = 640
  const centerY = 430
  const rings = maxHops === 1 ? [195] : [165, 315]
  const realmById = new Map(realms.map((r) => [r.id, r]))
  const entityById = new Map(entities.map((e) => [e.id, e]))
  const center = entityById.get(centerId)
  if (!center) {
    return {
      layout: computeOrreryLayout(entities, realms, ''),
      visibleRelationIds: new Set(relations.map((r) => r.id)),
    }
  }

  const sub = getSpotlightSet(centerId, relations, maxHops)
  const stars: PositionedStar[] = [
    {
      entity: center,
      x: centerX,
      y: centerY,
      radius: 40,
      orbitRing: 0,
      colorKey: entityColorKey(center, realmById.get(center.realm_id)?.accent),
    },
  ]

  const placeIds = (ids: string[], radiusPx: number, ringIdx: number, nodeRadius: number, startAngle: number) => {
    const list = ids
      .map((id) => entityById.get(id))
      .filter((e): e is NoosphereEntity => Boolean(e))
      .sort((a, b) => b.importance - a.importance || a.name.localeCompare(b.name, 'zh-CN'))
    const n = list.length
    if (n === 0) return
    const stagger = ringIdx === 2 && n > 10
    list.forEach((ent, i) => {
      const a = startAngle + (i / n) * Math.PI * 2
      const eff = stagger ? radiusPx + (i % 2 === 0 ? -12 : 22) : radiusPx
      const rm = realmById.get(ent.realm_id)
      stars.push({
        entity: ent,
        x: centerX + Math.cos(a) * eff * 1.18,
        y: centerY + Math.sin(a) * eff * 0.88,
        radius: nodeRadius,
        orbitRing: ringIdx,
        colorKey: entityColorKey(ent, rm?.accent),
      })
    })
  }

  placeIds([...sub.hop1Ids], rings[0], 1, maxHops === 1 ? 26 : 23, -Math.PI * 0.35)
  if (maxHops === 2 && sub.hop2Ids.size > 0) {
    placeIds([...sub.hop2Ids], rings[1], 2, 15, -Math.PI * 0.15)
  }

  return {
    layout: { centerX, centerY, stars, nebulas: [], rings },
    visibleRelationIds: sub.edgeIds,
  }
}

export function curvedArcPath(
  x1: number,
  y1: number,
  x2: number,
  y2: number,
  r1: number,
  r2: number,
): { d: string; midX: number; midY: number } {
  const dx = x2 - x1
  const dy = y2 - y1
  const dist = Math.hypot(dx, dy) || 1
  const ux = dx / dist
  const uy = dy / dist
  const sx = x1 + ux * (r1 + 4)
  const sy = y1 + uy * (r1 + 4)
  const ex = x2 - ux * (r2 + 6)
  const ey = y2 - uy * (r2 + 6)
  const curve = Math.min(34, dist * 0.14)
  const cx = (sx + ex) / 2 - uy * curve
  const cy = (sy + ey) / 2 + ux * curve
  // Midpoint on quadratic Bezier at t=0.5
  const midX = 0.25 * sx + 0.5 * cx + 0.25 * ex
  const midY = 0.25 * sy + 0.5 * cy + 0.25 * ey
  return {
    d: `M ${sx.toFixed(1)} ${sy.toFixed(1)} Q ${cx.toFixed(1)} ${cy.toFixed(1)} ${ex.toFixed(1)} ${ey.toFixed(1)}`,
    midX,
    midY,
  }
}
