import { useEffect, useMemo, useRef } from 'react'
import type {
  NoosphereDominoResponse,
  NoosphereEntity,
  NoosphereEntityGravityAlert,
  NoosphereRealm,
  NoosphereRelation,
} from '../../api/client'
import type { PositionedStar } from './constellationLayout'
import { entityKindLabel, realmAccentColor } from './constellationLayout'

export interface HoloNodePalette {
  /** Primary mineral/spectral color for light theme */
  lightCore: [number, number, number]
  lightRim: [number, number, number]
  /** Luminous pearl color for dark theme */
  darkCore: [number, number, number]
  darkRim: [number, number, number]
  hex: string
  glowHex: string
}

/**
 * Refined dual-theme pearl palette:
 * - Light mode: crisp mineral pigments with translucent glass sheen on warm porcelain.
 * - Dark mode: calm luminous pearls with restrained spectral halo on deep obsidian.
 */
export function holoNodePalette(entity: Pick<NoosphereEntity, 'kind' | 'is_self'>): HoloNodePalette {
  if (entity.is_self) {
    return {
      lightCore: [184, 134, 11],
      lightRim: [123, 88, 0],
      darkCore: [234, 179, 8],
      darkRim: [184, 134, 11],
      hex: '#b8860b',
      glowHex: '#eab308',
    }
  }
  switch (entity.kind) {
    case 'person':
      return {
        lightCore: [2, 132, 199],
        lightRim: [3, 105, 161],
        darkCore: [56, 189, 248],
        darkRim: [2, 132, 199],
        hex: '#0284c7',
        glowHex: '#38bdf8',
      }
    case 'org':
      return {
        lightCore: [79, 70, 229],
        lightRim: [67, 56, 202],
        darkCore: [129, 140, 248],
        darkRim: [79, 70, 229],
        hex: '#4f46e5',
        glowHex: '#818cf8',
      }
    case 'project':
      return {
        lightCore: [217, 119, 6],
        lightRim: [180, 83, 9],
        darkCore: [251, 191, 36],
        darkRim: [217, 119, 6],
        hex: '#d97706',
        glowHex: '#fbbf24',
      }
    case 'system':
      return {
        lightCore: [13, 148, 136],
        lightRim: [15, 118, 110],
        darkCore: [45, 212, 191],
        darkRim: [13, 148, 136],
        hex: '#0d9488',
        glowHex: '#2dd4bf',
      }
    case 'asset':
      return {
        lightCore: [161, 98, 7],
        lightRim: [133, 77, 14],
        darkCore: [234, 179, 8],
        darkRim: [161, 98, 7],
        hex: '#a16207',
        glowHex: '#eab308',
      }
    case 'goal':
      return {
        lightCore: [124, 58, 237],
        lightRim: [109, 40, 217],
        darkCore: [167, 139, 250],
        darkRim: [124, 58, 237],
        hex: '#7c3aed',
        glowHex: '#a78bfa',
      }
    case 'place':
      return {
        lightCore: [8, 145, 178],
        lightRim: [14, 116, 144],
        darkCore: [34, 211, 238],
        darkRim: [8, 145, 178],
        hex: '#0891b2',
        glowHex: '#22d3ee',
      }
    case 'habit':
      return {
        lightCore: [22, 163, 74],
        lightRim: [21, 128, 61],
        darkCore: [74, 222, 128],
        darkRim: [22, 163, 74],
        hex: '#16a34a',
        glowHex: '#4ade80',
      }
    case 'concept':
    default:
      return {
        lightCore: [100, 116, 139],
        lightRim: [71, 85, 105],
        darkCore: [148, 163, 184],
        darkRim: [100, 116, 139],
        hex: '#64748b',
        glowHex: '#94a3b8',
      }
  }
}

export interface Vec3 {
  x: number
  y: number
  z: number
}

export interface StratifiedLayerMeta {
  id: string
  label: string
  subtitle: string
  y: number
  radiusX: number
  radiusZ: number
  accentHex: string
  accentRGB: [number, number, number]
  nodeCount: number
}

export interface Star3DNode {
  star: PositionedStar
  pos3D: Vec3
  pos2D: { x: number; y: number }
  degree: number
  layerId: string
  layerIndex: number
}

export interface Stratified3DLayout {
  mode: 'semantic' | 'realm'
  layers: StratifiedLayerMeta[]
  nodes: Star3DNode[]
}

export interface ProjectedStar2D {
  id: string
  entity: NoosphereEntity
  colorKey: PositionedStar['colorKey']
  sx: number
  sy: number
  z: number
  depthNorm: number
  radius: number
  orbitRing: number
  layerId: string
  layerIndex: number
  isSelected: boolean
  isHovered: boolean
  isDimmed: boolean
  isRagHit: boolean
  dominoHop?: number
  alert?: NoosphereEntityGravityAlert | null
}

export interface Constellation3DStageProps {
  hostRef: React.RefObject<HTMLDivElement | null>
  stars: PositionedStar[]
  relations: NoosphereRelation[]
  realms: NoosphereRealm[]
  activeRealmId: string
  selectedEntityId: string | null
  hoveredEntityId: string | null
  spotlightNodeIds: Set<string>
  spotlightEdgeIds: Set<string>
  effectiveSubgraphHops: 0 | 1 | 2
  radarEnabled: boolean
  entityAlerts?: Record<string, NoosphereEntityGravityAlert>
  dominoResult?: NoosphereDominoResponse | null
  dominoEntitySet: Set<string>
  dominoEdgeSet: Set<string>
  dominoHopByEntity: Map<string, number>
  ragEntitySet: Set<string>
  mode3D: boolean
  zoom: number
  motionPaused: boolean
  resetNonce: number
  onZoomChange: (next: number) => void
  onHoverEntity: (id: string | null) => void
  onSelectEntity: (id: string | null) => void
}

function hashString(str: string): number {
  let h = 2166136261 >>> 0
  for (let i = 0; i < str.length; i++) {
    h ^= str.charCodeAt(i)
    h = Math.imul(h, 16777619)
  }
  return h >>> 0
}

function parseHexRGB(hex: string): [number, number, number] {
  const clean = hex.replace('#', '')
  if (clean.length !== 6) return [56, 132, 207]
  return [
    parseInt(clean.slice(0, 2), 16),
    parseInt(clean.slice(2, 4), 16),
    parseInt(clean.slice(4, 6), 16),
  ]
}

function rgba(rgb: [number, number, number], a: number): string {
  return `rgba(${rgb[0]}, ${rgb[1]}, ${rgb[2]}, ${a.toFixed(3)})`
}

function truncateLabel(text: string, maxUnits: number): string {
  let out = ''
  let u = 0
  for (const ch of text) {
    const step = /[\u0020-\u007e]/.test(ch) ? 0.56 : 1
    if (u + step > maxUnits) {
      return `${out}…`
    }
    out += ch
    u += step
  }
  return out
}

export type SemanticLayerId = 'core' | 'people' | 'work' | 'infra'

const SEMANTIC_LAYER_DEFS: Array<{
  id: SemanticLayerId
  label: string
  subtitle: string
  accentHex: string
}> = [
  { id: 'core', label: '核心 / 目标层', subtitle: '本人 · 目标 · 节律', accentHex: '#b8860b' },
  { id: 'people', label: '人物 / 组织层', subtitle: '人物 · 组织协作网', accentHex: '#0284c7' },
  { id: 'work', label: '项目 / 事项层', subtitle: '项目 · 概念 · 场所', accentHex: '#d97706' },
  { id: 'infra', label: '系统 / 资产层', subtitle: '系统 · 资产底座', accentHex: '#0d9488' },
]

export function semanticLayerIdForEntity(
  entity: Pick<NoosphereEntity, 'kind' | 'is_self'>,
): SemanticLayerId {
  if (entity.is_self || entity.kind === 'goal' || entity.kind === 'habit') {
    return 'core'
  }
  if (entity.kind === 'person' || entity.kind === 'org') {
    return 'people'
  }
  if (entity.kind === 'project' || entity.kind === 'concept' || entity.kind === 'place') {
    return 'work'
  }
  return 'infra'
}

function realmLayerAccentHex(realm: NoosphereRealm | undefined, index: number): string {
  const id = (realm?.id || '').toLowerCase()
  const slug = (realm?.slug || '').toLowerCase()
  if (id === 'realm_work' || slug === 'work' || slug === 'career') return '#2563eb'
  if (id === 'realm_life' || slug === 'life' || slug === 'family') return '#0d9488'
  if (id === 'realm_invest' || slug === 'invest' || slug === 'finance') return '#d97706'
  switch (realm?.accent) {
    case 'cobalt':
      return '#2563eb'
    case 'teal':
      return '#0d9488'
    case 'mustard':
    case 'orange':
      return '#d97706'
    case 'indigo':
      return '#7c3aed'
    case 'slate':
      return '#64748b'
    default: {
      const cycle = ['#2563eb', '#0d9488', '#d97706', '#7c3aed', '#db2777']
      return cycle[index % cycle.length] || realmAccentColor(realm?.accent)
    }
  }
}

function computeLayerYPositions(count: number): number[] {
  if (count <= 0) return []
  if (count === 1) return [0]
  if (count === 2) return [-116, 116]
  if (count === 3) return [-172, 0, 172]
  if (count === 4) return [-210, -70, 70, 210]
  const out: number[] = []
  const span = 460
  for (let i = 0; i < count; i++) {
    out.push(-span / 2 + (span * i) / (count - 1))
  }
  return out
}

function computeLayerEllipseRadii(nodeCount: number, isCrownLayer: boolean): { radiusX: number; radiusZ: number } {
  if (isCrownLayer && nodeCount <= 4) {
    return { radiusX: 185, radiusZ: 146 }
  }
  const radiusX = Math.round(Math.min(410, Math.max(205, 168 + Math.sqrt(Math.max(1, nodeCount)) * 35)))
  const radiusZ = Math.round(radiusX * 0.78)
  return { radiusX, radiusZ }
}

/**
 * Stratified 3D Architectural Topology Layout:
 * - Single-realm mode: places entities across 4 vertical semantic strata
 *   (Core/Goals -> People/Orgs -> Projects/Places -> Systems/Assets),
 *   automatically collapsing empty strata.
 * - Panoramic mode (all realms): places the owner anchor at the top crown
 *   and stacks each non-empty Realm on its own distinct horizontal stratum.
 * Within every stratum, planar XZ force relaxation prevents overlap while
 * subtle cross-layer vertical alignment keeps inter-layer arcs crisp and clean.
 */
export function computeStratified3DLayout(
  stars: PositionedStar[],
  relations: NoosphereRelation[],
  realms: NoosphereRealm[],
  activeRealmId: string,
): Stratified3DLayout {
  const degreeMap = new Map<string, number>()
  for (const r of relations) {
    degreeMap.set(r.from_id, (degreeMap.get(r.from_id) || 0) + 1)
    degreeMap.set(r.to_id, (degreeMap.get(r.to_id) || 0) + 1)
  }

  const isPanoramic = !activeRealmId && realms.length > 1
  type LayerBucket = {
    id: string
    label: string
    subtitle: string
    accentHex: string
    isCrown: boolean
    stars: PositionedStar[]
  }

  const buckets: LayerBucket[] = []

  if (isPanoramic) {
    const selfStars = stars.filter((s) => s.entity.is_self)
    const nonSelfStars = stars.filter((s) => !s.entity.is_self)
    if (selfStars.length > 0) {
      buckets.push({
        id: '__self_core__',
        label: '核心锚点',
        subtitle: '本人中心',
        accentHex: '#b8860b',
        isCrown: true,
        stars: selfStars,
      })
    }
    const byRealm = new Map<string, PositionedStar[]>()
    for (const s of nonSelfStars) {
      const rid = s.entity.realm_id || '__unassigned__'
      const arr = byRealm.get(rid) || []
      arr.push(s)
      byRealm.set(rid, arr)
    }
    const seenRealmIds = new Set<string>()
    realms.forEach((rm, idx) => {
      const list = byRealm.get(rm.id)
      if (!list || list.length === 0) return
      seenRealmIds.add(rm.id)
      const label = rm.name.endsWith('域') ? rm.name : `${rm.name}域`
      buckets.push({
        id: rm.id,
        label,
        subtitle: rm.subtitle || '',
        accentHex: realmLayerAccentHex(rm, idx),
        isCrown: false,
        stars: list,
      })
    })
    for (const [rid, list] of byRealm.entries()) {
      if (seenRealmIds.has(rid) || list.length === 0) continue
      buckets.push({
        id: rid,
        label: rid === '__unassigned__' ? '其他节点' : rid,
        subtitle: '',
        accentHex: '#64748b',
        isCrown: false,
        stars: list,
      })
    }
  } else {
    const bySemantic = new Map<SemanticLayerId, PositionedStar[]>()
    for (const def of SEMANTIC_LAYER_DEFS) {
      bySemantic.set(def.id, [])
    }
    for (const s of stars) {
      const lid = semanticLayerIdForEntity(s.entity)
      bySemantic.get(lid)!.push(s)
    }
    for (const def of SEMANTIC_LAYER_DEFS) {
      const list = bySemantic.get(def.id) || []
      if (list.length === 0) continue
      buckets.push({
        id: def.id,
        label: def.label,
        subtitle: def.subtitle,
        accentHex: def.accentHex,
        isCrown: def.id === 'core',
        stars: list,
      })
    }
  }

  const yPositions = computeLayerYPositions(buckets.length)
  const layers: StratifiedLayerMeta[] = buckets.map((b, idx) => {
    const { radiusX, radiusZ } = computeLayerEllipseRadii(b.stars.length, b.isCrown)
    return {
      id: b.id,
      label: b.label,
      subtitle: b.subtitle,
      y: yPositions[idx] ?? 0,
      radiusX,
      radiusZ,
      accentHex: b.accentHex,
      accentRGB: parseHexRGB(b.accentHex),
      nodeCount: b.stars.length,
    }
  })

  const layerById = new Map<string, StratifiedLayerMeta>()
  layers.forEach((l) => layerById.set(l.id, l))

  const goldenAngle = Math.PI * (3 - Math.sqrt(5))
  const nodes: Star3DNode[] = []

  buckets.forEach((bucket, layerIdx) => {
    const layer = layers[layerIdx]
    const sorted = [...bucket.stars].sort((a, b) => {
      if (a.entity.is_self !== b.entity.is_self) return a.entity.is_self ? -1 : 1
      // In people/org stratum, keep organizations slightly closer to inner hub rings
      if (bucket.id === 'people' && a.entity.kind !== b.entity.kind) {
        if (a.entity.kind === 'org') return -1
        if (b.entity.kind === 'org') return 1
      }
      const scoreA = (a.entity.importance || 3) * 3 + (degreeMap.get(a.entity.id) || 0) * 1.6
      const scoreB = (b.entity.importance || 3) * 3 + (degreeMap.get(b.entity.id) || 0) * 1.6
      if (scoreB !== scoreA) return scoreB - scoreA
      return a.entity.id.localeCompare(b.entity.id)
    })

    const count = sorted.length
    const hasSelfAtCenter = sorted.some((s) => s.entity.is_self)
    let nonSelfIdx = 0
    const nonSelfTotal = Math.max(1, count - (hasSelfAtCenter ? 1 : 0))

    for (const s of sorted) {
      const deg = degreeMap.get(s.entity.id) || 0
      let x = 0
      let z = 0

      if (s.entity.is_self) {
        x = 0
        z = 0
      } else if (nonSelfTotal === 1 && !hasSelfAtCenter) {
        x = 0
        z = 0
      } else if (nonSelfTotal <= 6) {
        const angle =
          (nonSelfIdx / nonSelfTotal) * Math.PI * 2 +
          layerIdx * 0.55 -
          Math.PI / 6
        const ringRatio = hasSelfAtCenter ? 0.62 : 0.54
        x = Math.cos(angle) * layer.radiusX * ringRatio
        z = Math.sin(angle) * layer.radiusZ * ringRatio
        nonSelfIdx++
      } else {
        // Sunflower spiral distribution inside the elliptical disc for spacious, even coverage
        const frac = (nonSelfIdx + 0.5) / nonSelfTotal
        const radial = (hasSelfAtCenter ? 0.24 : 0.14) + Math.sqrt(frac) * (hasSelfAtCenter ? 0.64 : 0.74)
        const jitter = ((hashString(s.entity.id) % 1000) / 1000 - 0.5) * 0.22
        const theta = nonSelfIdx * goldenAngle + layerIdx * 1.1 + jitter
        x = Math.cos(theta) * layer.radiusX * radial
        z = Math.sin(theta) * layer.radiusZ * radial
        nonSelfIdx++
      }

      nodes.push({
        star: s,
        pos3D: { x, y: layer.y, z },
        pos2D: { x: s.x - 640, y: s.y - 430 },
        degree: deg,
        layerId: layer.id,
        layerIndex: layerIdx,
      })
    }
  })

  // Planar XZ force relaxation strictly locked to each node's horizontal stratum (y invariant)
  const indexById = new Map<string, number>()
  nodes.forEach((n, i) => indexById.set(n.star.entity.id, i))

  for (let iter = 0; iter < 36; iter++) {
    const fx = new Float64Array(nodes.length)
    const fz = new Float64Array(nodes.length)

    // 1. Same-layer planar repulsion to prevent node & label crowding
    for (let i = 0; i < nodes.length; i++) {
      const ni = nodes[i]
      const layer = layerById.get(ni.layerId)
      if (!layer) continue
      const minSep = Math.max(46, Math.min(86, (layer.radiusX * 1.55) / Math.sqrt(layer.nodeCount + 2)))
      for (let j = i + 1; j < nodes.length; j++) {
        const nj = nodes[j]
        if (ni.layerId !== nj.layerId) continue
        const dx = ni.pos3D.x - nj.pos3D.x
        const dz = ni.pos3D.z - nj.pos3D.z
        const dist = Math.sqrt(dx * dx + dz * dz + 9)
        const pairSep = ni.star.entity.is_self || nj.star.entity.is_self ? Math.max(minSep, 94) : minSep
        if (dist < pairSep * 1.38) {
          const push = ((pairSep * 1.38 - dist) / pairSep) * 6.4
          const nx = dx / dist
          const nz = dz / dist
          fx[i] += nx * push
          fz[i] += nz * push
          fx[j] -= nx * push
          fz[j] -= nz * push
        }
      }
    }

    // 2. Relation attraction (stronger within same layer, gentle XZ alignment across layers)
    for (const rel of relations) {
      const a = indexById.get(rel.from_id)
      const b = indexById.get(rel.to_id)
      if (a === undefined || b === undefined || a === b) continue
      const na = nodes[a]
      const nb = nodes[b]
      const dx = nb.pos3D.x - na.pos3D.x
      const dz = nb.pos3D.z - na.pos3D.z
      const dist = Math.sqrt(dx * dx + dz * dz + 1)
      if (na.layerId === nb.layerId) {
        const ideal = 112
        const pull = (dist - ideal) * 0.022
        const nx = dx / dist
        const nz = dz / dist
        fx[a] += nx * pull
        fz[a] += nz * pull
        fx[b] -= nx * pull
        fz[b] -= nz * pull
      } else {
        // Soft vertical alignment across layers minimizes crossing tangles
        const pull = Math.min(2.6, dist * 0.0085)
        const nx = dx / dist
        const nz = dz / dist
        fx[a] += nx * pull
        fz[a] += nz * pull
        fx[b] -= nx * pull
        fz[b] -= nz * pull
      }
    }

    // 3. Apply planar displacements & softly contain inside each stratum's elliptical boundary
    for (let i = 0; i < nodes.length; i++) {
      const node = nodes[i]
      if (node.star.entity.is_self) continue
      const layer = layerById.get(node.layerId)
      if (!layer) continue
      const p = node.pos3D
      p.x += fx[i] * 0.42
      p.z += fz[i] * 0.42
      p.y = layer.y

      const maxX = layer.radiusX * 0.89
      const maxZ = layer.radiusZ * 0.89
      const ellip = Math.hypot(p.x / maxX, p.z / maxZ)
      if (ellip > 1) {
        p.x /= ellip
        p.z /= ellip
      }
    }
  }

  return {
    mode: isPanoramic ? 'realm' : 'semantic',
    layers,
    nodes,
  }
}

/**
 * Computes the deterministic 3D node list for the stratified constellation canvas.
 */
export function compute3DConstellationLayout(
  stars: PositionedStar[],
  relations: NoosphereRelation[],
  realms: NoosphereRealm[],
  activeRealmId: string,
): Star3DNode[] {
  return computeStratified3DLayout(stars, relations, realms, activeRealmId).nodes
}

interface AmbientMote {
  x: number
  y: number
  z: number
  size: number
  alpha: number
  phase: number
}

function generateAmbientMotes(): AmbientMote[] {
  let s = 918273645 >>> 0
  const rng = () => {
    s = (s * 1664525 + 1013904223) >>> 0
    return s / 4294967296
  }
  const out: AmbientMote[] = []
  for (let i = 0; i < 54; i++) {
    const theta = rng() * Math.PI * 2
    const phi = Math.acos(2 * rng() - 1)
    const r = 210 + rng() * 250
    out.push({
      x: r * Math.sin(phi) * Math.cos(theta),
      y: r * Math.cos(phi) * 0.78,
      z: r * Math.sin(phi) * Math.sin(theta),
      size: 0.75 + rng() * 1.15,
      alpha: 0.12 + rng() * 0.24,
      phase: rng() * Math.PI * 2,
    })
  }
  return out
}

const AMBIENT_MOTES = generateAmbientMotes()

function getThemeMode(): 'light' | 'dark' {
  if (typeof document === 'undefined') return 'light'
  return document.documentElement.getAttribute('data-mantine-color-scheme') === 'dark' ? 'dark' : 'light'
}

export function ConstellationCosmosCanvas(props: Constellation3DStageProps) {
  const canvasRef = useRef<HTMLCanvasElement | null>(null)
  const latestRef = useRef(props)
  latestRef.current = props

  const cameraRef = useRef({
    yaw: 0.24,
    pitch: -0.34,
    velYaw: 0,
    velPitch: 0,
    targetYaw: null as number | null,
    targetPitch: null as number | null,
    panX: 0,
    panY: 0,
    dragging: false,
    dragMode: 'orbit' as 'orbit' | 'pan',
    dragMoved: false,
    lastClientX: 0,
    lastClientY: 0,
    pointerHoverId: null as string | null,
  })

  const projectedRef = useRef<ProjectedStar2D[]>([])

  const stratified3D = useMemo(
    () => computeStratified3DLayout(props.stars, props.relations, props.realms, props.activeRealmId),
    [props.activeRealmId, props.realms, props.relations, props.stars],
  )
  const layoutRef = useRef(stratified3D)
  layoutRef.current = stratified3D

  useEffect(() => {
    if (props.resetNonce === 0) return
    const cam = cameraRef.current
    cam.targetYaw = 0.24
    cam.targetPitch = -0.34
    cam.velYaw = 0
    cam.velPitch = 0
    cam.panX = 0
    cam.panY = 0
    window.dispatchEvent(new Event('noo-cosmos-sync'))
  }, [props.resetNonce])

  useEffect(() => {
    if (!props.selectedEntityId || !props.mode3D) return
    const node = layoutRef.current.nodes.find((n) => n.star.entity.id === props.selectedEntityId)
    if (!node || node.star.entity.is_self) return
    const { x, z } = node.pos3D
    const horiz = Math.hypot(x, z)
    if (horiz < 1) return
    const desiredYaw = Math.atan2(x, z)
    // Preserve comfortable downward isometric pitch so horizontal strata stay clearly readable
    const desiredPitch = -0.32
    const cam = cameraRef.current
    let delta = desiredYaw - cam.yaw
    while (delta > Math.PI) delta -= Math.PI * 2
    while (delta < -Math.PI) delta += Math.PI * 2
    cam.targetYaw = cam.yaw + delta
    cam.targetPitch = desiredPitch
    cam.velYaw = 0
    cam.velPitch = 0
    window.dispatchEvent(new Event('noo-cosmos-sync'))
  }, [props.selectedEntityId, props.mode3D])

  useEffect(() => {
    const canvas = canvasRef.current
    const host = props.hostRef.current
    if (!canvas || !host) return

    let ctx: CanvasRenderingContext2D | null = null
    try {
      ctx = canvas.getContext('2d')
    } catch {
      return
    }
    if (!ctx) return

    let rafId = 0
    let skipped = false
    let pageHidden = typeof document !== 'undefined' ? document.hidden : false
    let theme = getThemeMode()
    let reducedMotion =
      typeof window !== 'undefined' && typeof window.matchMedia === 'function'
        ? window.matchMedia('(prefers-reduced-motion: reduce)').matches
        : false

    let cssW = Math.max(1, host.clientWidth || 1280)
    let cssH = Math.max(1, host.clientHeight || 720)
    let lastTimeMs = performance.now()

    const syncCanvasSize = () => {
      const dpr = Math.min(window.devicePixelRatio || 1, 2)
      cssW = Math.max(1, host.clientWidth || 1280)
      cssH = Math.max(1, host.clientHeight || 720)
      const targetW = Math.round(cssW * dpr)
      const targetH = Math.round(cssH * dpr)
      if (canvas.width !== targetW || canvas.height !== targetH) {
        canvas.width = targetW
        canvas.height = targetH
      }
      ctx!.setTransform(dpr, 0, 0, dpr, 0, 0)
    }

    const project3D = (
      x: number,
      y: number,
      z: number,
      yaw: number,
      pitch: number,
      cx: number,
      cy: number,
      scale: number,
      panX: number,
      panY: number,
    ) => {
      const cosY = Math.cos(yaw)
      const sinY = Math.sin(yaw)
      const x1 = x * cosY - z * sinY
      const z1 = x * sinY + z * cosY

      const cosX = Math.cos(pitch)
      const sinX = Math.sin(pitch)
      const y2 = y * cosX - z1 * sinX
      const z2 = y * sinX + z1 * cosX

      const fov = 980
      const persp = fov / Math.max(240, fov - z2)
      return {
        sx: cx + panX + x1 * persp * scale,
        sy: cy + panY + y2 * persp * scale,
        z: z2,
        persp,
      }
    }

    const drawStratifiedLayerPlate = (
      layer: StratifiedLayerMeta,
      yaw: number,
      pitch: number,
      cx: number,
      cy: number,
      scale: number,
      panX: number,
      panY: number,
      canvasW: number,
      isDark: boolean,
      isHighlighted: boolean,
    ) => {
      if (!ctx) return
      const steps = 96
      const rgb = layer.accentRGB

      ctx.save()

      // 1. Translucent horizontal elliptical plate surface
      ctx.beginPath()
      for (let i = 0; i <= steps; i++) {
        const a = (i / steps) * Math.PI * 2
        const px = Math.cos(a) * layer.radiusX
        const pz = Math.sin(a) * layer.radiusZ
        const pt = project3D(px, layer.y, pz, yaw, pitch, cx, cy, scale, panX, panY)
        if (i === 0) ctx.moveTo(pt.sx, pt.sy)
        else ctx.lineTo(pt.sx, pt.sy)
      }
      ctx.closePath()
      ctx.fillStyle = rgba(rgb, isDark ? (isHighlighted ? 0.1 : 0.048) : isHighlighted ? 0.065 : 0.028)
      ctx.fill()
      ctx.strokeStyle = rgba(rgb, isDark ? (isHighlighted ? 0.56 : 0.28) : isHighlighted ? 0.48 : 0.22)
      ctx.lineWidth = isHighlighted ? 1.45 : 0.95
      ctx.stroke()

      // 2. Inner concentric architectural dashed guide ring (56% radius)
      ctx.beginPath()
      ctx.setLineDash([4, 6])
      for (let i = 0; i <= 72; i++) {
        const a = (i / 72) * Math.PI * 2
        const px = Math.cos(a) * layer.radiusX * 0.56
        const pz = Math.sin(a) * layer.radiusZ * 0.56
        const pt = project3D(px, layer.y, pz, yaw, pitch, cx, cy, scale, panX, panY)
        if (i === 0) ctx.moveTo(pt.sx, pt.sy)
        else ctx.lineTo(pt.sx, pt.sy)
      }
      ctx.closePath()
      ctx.strokeStyle = isDark ? 'rgba(148, 163, 184, 0.14)' : 'rgba(100, 116, 139, 0.13)'
      ctx.lineWidth = 0.75
      ctx.stroke()
      ctx.setLineDash([])

      // 3. Subtle cardinal rim tick marks for crisp 3D orientation cue
      for (let k = 0; k < 4; k++) {
        const a = (k * Math.PI) / 2
        const ptIn = project3D(
          Math.cos(a) * layer.radiusX * 0.94,
          layer.y,
          Math.sin(a) * layer.radiusZ * 0.94,
          yaw,
          pitch,
          cx,
          cy,
          scale,
          panX,
          panY,
        )
        const ptOut = project3D(
          Math.cos(a) * layer.radiusX,
          layer.y,
          Math.sin(a) * layer.radiusZ,
          yaw,
          pitch,
          cx,
          cy,
          scale,
          panX,
          panY,
        )
        ctx.strokeStyle = rgba(rgb, isDark ? 0.36 : 0.28)
        ctx.lineWidth = 0.9
        ctx.beginPath()
        ctx.moveTo(ptIn.sx, ptIn.sy)
        ctx.lineTo(ptOut.sx, ptOut.sy)
        ctx.stroke()
      }

      // 4. Right-edge horizontal leader line + floating stratum label (always stays on the right rim while orbiting)
      const cosY = Math.cos(yaw)
      const sinY = Math.sin(yaw)
      const tRight = Math.atan2(-layer.radiusZ * sinY, layer.radiusX * cosY)
      const rimPt = project3D(
        Math.cos(tRight) * layer.radiusX,
        layer.y,
        Math.sin(tRight) * layer.radiusZ,
        yaw,
        pitch,
        cx,
        cy,
        scale,
        panX,
        panY,
      )

      const labelText = `${layer.label} (${layer.nodeCount})`
      ctx.font = `${isHighlighted ? 650 : 550} 11px system-ui, -apple-system, sans-serif`
      const textW = ctx.measureText(labelText).width
      const rightEdgeMargin = 16
      const desiredLeaderEnd = rimPt.sx + Math.max(26, 44 * scale)
      const maxTextEnd = canvasW - rightEdgeMargin
      const labelStartX = Math.min(desiredLeaderEnd + 6, maxTextEnd - textW)
      const leaderEndX = Math.max(rimPt.sx + 4, labelStartX - 6)

      // Rim anchor pip
      ctx.fillStyle = rgba(rgb, isDark ? 0.85 : 0.78)
      ctx.beginPath()
      ctx.arc(rimPt.sx, rimPt.sy, isHighlighted ? 3.0 : 2.3, 0, Math.PI * 2)
      ctx.fill()

      // Fine horizontal guide hairline
      if (leaderEndX > rimPt.sx + 4) {
        ctx.strokeStyle = rgba(rgb, isDark ? (isHighlighted ? 0.55 : 0.28) : isHighlighted ? 0.45 : 0.24)
        ctx.lineWidth = 0.85
        ctx.beginPath()
        ctx.moveTo(rimPt.sx + 4, rimPt.sy)
        ctx.lineTo(leaderEndX, rimPt.sy)
        ctx.stroke()
      }

      // Stratum title with crisp backdrop stroke
      ctx.textAlign = 'left'
      ctx.textBaseline = 'middle'
      ctx.lineWidth = 3.5
      ctx.lineJoin = 'round'
      ctx.strokeStyle = isDark ? 'rgba(15, 17, 21, 0.92)' : 'rgba(255, 255, 255, 0.95)'
      ctx.strokeText(labelText, labelStartX, rimPt.sy)
      ctx.fillStyle = isHighlighted
        ? rgba(rgb, 1)
        : isDark
          ? 'rgba(203, 213, 225, 0.78)'
          : 'rgba(71, 85, 105, 0.86)'
      ctx.fillText(labelText, labelStartX, rimPt.sy)

      ctx.restore()
    }

    const drawPearlNode = (item: ProjectedStar2D, isDark: boolean, t: number, animate: boolean, is3D: boolean) => {
      if (!ctx) return
      const pal = holoNodePalette(item.entity)
      const coreRGB = isDark ? pal.darkCore : pal.lightCore
      const baseAlpha = item.isDimmed ? (isDark ? 0.16 : 0.2) : 0.54 + 0.46 * item.depthNorm
      const rad = item.radius

      ctx.save()
      ctx.globalAlpha = baseAlpha

      // Soft contact shadow directly on the horizontal 3D stratum plate
      if (is3D && !item.isDimmed) {
        ctx.fillStyle = isDark ? 'rgba(0, 0, 0, 0.42)' : 'rgba(15, 23, 42, 0.11)'
        ctx.beginPath()
        ctx.ellipse(item.sx, item.sy + rad * 0.72, rad * 0.92, rad * 0.36, 0, 0, Math.PI * 2)
        ctx.fill()
      }

      if (item.entity.is_self) {
        // Concentric gold astronomical anchor for "我"
        ctx.strokeStyle = isDark ? 'rgba(234, 179, 8, 0.42)' : 'rgba(184, 134, 11, 0.4)'
        ctx.lineWidth = 1.1
        ctx.beginPath()
        ctx.arc(item.sx, item.sy, rad * 1.75, 0, Math.PI * 2)
        ctx.stroke()

        ctx.strokeStyle = isDark ? 'rgba(255, 255, 255, 0.22)' : 'rgba(184, 134, 11, 0.22)'
        ctx.lineWidth = 0.9
        ctx.beginPath()
        ctx.arc(item.sx, item.sy, rad * 1.25, 0, Math.PI * 2)
        ctx.stroke()

        ctx.fillStyle = isDark ? '#eab308' : '#b8860b'
        ctx.beginPath()
        ctx.arc(item.sx, item.sy, rad * 0.78, 0, Math.PI * 2)
        ctx.fill()

        ctx.strokeStyle = isDark ? '#0f1115' : '#ffffff'
        ctx.lineWidth = 1.6
        ctx.stroke()

        ctx.fillStyle = isDark ? '#fef9c3' : '#fffbeb'
        ctx.beginPath()
        ctx.arc(item.sx, item.sy, rad * 0.26, 0, Math.PI * 2)
        ctx.fill()
      } else {
        const emphasized = item.isSelected || item.isHovered || item.isRagHit
        // Translucent outer mineral halo for high-importance hubs
        if ((item.entity.importance || 3) >= 4 && !item.isDimmed) {
          ctx.fillStyle = rgba(coreRGB, isDark ? 0.16 : 0.11)
          ctx.beginPath()
          ctx.arc(item.sx, item.sy, rad * 1.38, 0, Math.PI * 2)
          ctx.fill()
        }

        ctx.fillStyle = item.isSelected
          ? isDark
            ? '#eab308'
            : '#b8860b'
          : rgba(coreRGB, item.isDimmed ? 0.35 : emphasized ? 1 : 0.92)
        ctx.beginPath()
        ctx.arc(item.sx, item.sy, rad * 0.88, 0, Math.PI * 2)
        ctx.fill()

        ctx.strokeStyle = isDark ? '#0f1115' : '#ffffff'
        ctx.lineWidth = 1.4
        ctx.stroke()

        // Subtle inner highlight pip for crisp glass-pin feel
        if (!item.isDimmed && rad >= 5.5) {
          ctx.fillStyle = 'rgba(255, 255, 255, 0.48)'
          ctx.beginPath()
          ctx.arc(item.sx - rad * 0.26, item.sy - rad * 0.26, Math.max(1.1, rad * 0.2), 0, Math.PI * 2)
          ctx.fill()
        }
      }

      // Selection / Hover / RAG precision concentric gold focus ring
      if (item.isSelected || item.isHovered || item.isRagHit) {
        ctx.strokeStyle = item.isSelected || item.isRagHit
          ? isDark
            ? '#d4a843'
            : '#b8860b'
          : isDark
            ? 'rgba(255, 255, 255, 0.55)'
            : 'rgba(0, 0, 0, 0.38)'
        ctx.lineWidth = item.isSelected || item.isRagHit ? 1.5 : 1.0
        ctx.beginPath()
        ctx.arc(item.sx, item.sy, rad + 5.5, 0, Math.PI * 2)
        ctx.stroke()
        if (item.isSelected) {
          ctx.strokeStyle = isDark ? 'rgba(212, 168, 67, 0.35)' : 'rgba(184, 134, 11, 0.32)'
          ctx.lineWidth = 0.9
          ctx.beginPath()
          ctx.arc(item.sx, item.sy, rad + 11, 0, Math.PI * 2)
          ctx.stroke()
        }
      }

      // Domino blast-radius ring
      if (item.dominoHop !== undefined) {
        const dColor = item.dominoHop === 0 ? '#dc2626' : item.dominoHop === 1 ? '#ea580c' : '#d97706'
        ctx.strokeStyle = dColor
        ctx.lineWidth = item.dominoHop === 0 ? 2 : 1.4
        if (item.dominoHop > 0) ctx.setLineDash([4, 3])
        ctx.beginPath()
        ctx.arc(item.sx, item.sy, rad + 7, 0, Math.PI * 2)
        ctx.stroke()
        ctx.setLineDash([])
      }

      // Commitment overdue / due_soon calm alert ring & pip
      if (latestRef.current.radarEnabled && item.alert && !item.isDimmed) {
        const isOverdue = item.alert.severity === 'overdue'
        const alertColor = isOverdue ? '223, 95, 38' : '202, 138, 4'
        ctx.strokeStyle = `rgba(${alertColor}, 0.68)`
        ctx.lineWidth = 1.25
        ctx.beginPath()
        ctx.arc(item.sx, item.sy, rad + 4.5, 0, Math.PI * 2)
        ctx.stroke()
        if (animate) {
          const phase = (t * 0.36) % 1
          ctx.strokeStyle = `rgba(${alertColor}, ${((1 - phase) * 0.36).toFixed(3)})`
          ctx.lineWidth = 1
          ctx.beginPath()
          ctx.arc(item.sx, item.sy, rad + 4.5 + phase * 14, 0, Math.PI * 2)
          ctx.stroke()
        }

        const pipR = 8
        const px = item.sx + rad * 0.85 + 3
        const py = item.sy - rad * 0.85 - 3
        ctx.fillStyle = isOverdue ? '#df5f26' : '#ca8a04'
        ctx.beginPath()
        ctx.arc(px, py, pipR, 0, Math.PI * 2)
        ctx.fill()
        ctx.strokeStyle = isDark ? '#0e131e' : '#f7f5ef'
        ctx.lineWidth = 1.4
        ctx.stroke()
        const pipTxt =
          item.alert.overdue_days && item.alert.overdue_days > 0
            ? `${Math.min(item.alert.overdue_days, 99)}天`
            : '!'
        ctx.fillStyle = '#ffffff'
        ctx.font = '700 7.5px system-ui, -apple-system, sans-serif'
        ctx.textAlign = 'center'
        ctx.textBaseline = 'middle'
        ctx.fillText(pipTxt, px, py + 0.5)
      }

      // Domino hop badge
      if (item.dominoHop !== undefined) {
        const tag = item.dominoHop === 0 ? '起点' : `${item.dominoHop}跳`
        const dColor = item.dominoHop === 0 ? '#dc2626' : item.dominoHop === 1 ? '#ea580c' : '#d97706'
        ctx.fillStyle = dColor
        const tw = 28
        const th = 15
        const bx = item.sx - rad - tw * 0.55
        const by = item.sy - rad - th * 0.75
        ctx.beginPath()
        ctx.roundRect?.(bx, by, tw, th, 7.5)
        ctx.fill()
        ctx.fillStyle = '#ffffff'
        ctx.font = '700 9px system-ui, -apple-system, sans-serif'
        ctx.textAlign = 'center'
        ctx.textBaseline = 'middle'
        ctx.fillText(tag, bx + tw / 2, by + th / 2 + 0.5)
      }

      ctx.restore()
    }

    const drawFrame = (nowMs: number) => {
      if (!ctx) return
      const dt = Math.min(0.05, Math.max(0.001, (nowMs - lastTimeMs) / 1000))
      lastTimeMs = nowMs

      const p = latestRef.current
      const cam = cameraRef.current
      const isDark = theme === 'dark'
      const animate = !reducedMotion && !p.motionPaused
      const t = nowMs * 0.001

      if (p.mode3D && !cam.dragging) {
        if (cam.targetYaw !== null && cam.targetPitch !== null) {
          const dyaw = cam.targetYaw - cam.yaw
          const dpitch = cam.targetPitch - cam.pitch
          cam.yaw += dyaw * Math.min(1, dt * 6.5)
          cam.pitch += dpitch * Math.min(1, dt * 6.5)
          if (Math.abs(dyaw) < 0.004 && Math.abs(dpitch) < 0.004) {
            cam.yaw = cam.targetYaw
            cam.pitch = cam.targetPitch
            cam.targetYaw = null
            cam.targetPitch = null
          }
        } else if (Math.abs(cam.velYaw) > 0.0004 || Math.abs(cam.velPitch) > 0.0004) {
          cam.yaw += cam.velYaw
          cam.pitch = Math.max(-1.12, Math.min(1.12, cam.pitch + cam.velPitch))
          cam.velYaw *= 0.91
          cam.velPitch *= 0.91
        } else if (animate && !p.hoveredEntityId && !p.selectedEntityId) {
          cam.yaw += dt * 0.028
        }
      }

      const w = cssW
      const h = cssH
      // Slightly shift center left in 3D mode so right-side stratum labels have clean breathing room
      const cx = p.mode3D ? w * 0.46 : w * 0.5
      const cy = h * 0.5
      const baseScale = Math.min(w * 0.92, h * 1.08) / 860
      const scale = baseScale * p.zoom
      const centerX = cx + cam.panX
      const centerY = cy + cam.panY

      // 1. Pure Gallery White / Obsidian Paper Backdrop
      ctx.fillStyle = isDark ? '#0f1115' : '#ffffff'
      ctx.fillRect(0, 0, w, h)

      // Subtle architectural vertical axis guide (connects strata centers cleanly)
      const curLayout = layoutRef.current
      const curLayers = curLayout.layers
      const curNodes = curLayout.nodes
      const focusId = p.selectedEntityId || p.hoveredEntityId

      if (p.mode3D) {
        for (const d of AMBIENT_MOTES) {
          const pt = project3D(d.x, d.y, d.z, cam.yaw * 0.85, cam.pitch * 0.85, cx, cy, scale, cam.panX, cam.panY)
          const depthA = Math.max(0.04, Math.min(1, (pt.z + 420) / 840))
          const shimmer = animate ? 0.7 + 0.3 * Math.sin(t * 0.9 + d.phase) : 0.85
          ctx.fillStyle = isDark
            ? `rgba(148, 196, 245, ${(d.alpha * depthA * shimmer * 0.45).toFixed(3)})`
            : `rgba(148, 163, 184, ${(d.alpha * depthA * shimmer * 0.45).toFixed(3)})`
          ctx.beginPath()
          ctx.arc(pt.sx, pt.sy, d.size * pt.persp, 0, Math.PI * 2)
          ctx.fill()
        }

        // Central vertical plumb spine threading through all strata centers
        if (curLayers.length > 1) {
          const topPt = project3D(0, curLayers[0].y, 0, cam.yaw, cam.pitch, cx, cy, scale, cam.panX, cam.panY)
          const botPt = project3D(
            0,
            curLayers[curLayers.length - 1].y,
            0,
            cam.yaw,
            cam.pitch,
            cx,
            cy,
            scale,
            cam.panX,
            cam.panY,
          )
          ctx.save()
          ctx.strokeStyle = isDark ? 'rgba(148, 163, 184, 0.14)' : 'rgba(100, 116, 139, 0.14)'
          ctx.lineWidth = 0.85
          ctx.setLineDash([3, 5])
          ctx.beginPath()
          ctx.moveTo(topPt.sx, topPt.sy)
          ctx.lineTo(botPt.sx, botPt.sy)
          ctx.stroke()
          ctx.restore()
        }

        // Determine which strata contain the focused node (or its spotlight neighbors)
        const highlightedLayerIds = new Set<string>()
        if (focusId) {
          for (const n of curNodes) {
            if (n.star.entity.id === focusId || p.spotlightNodeIds.has(n.star.entity.id)) {
              highlightedLayerIds.add(n.layerId)
            }
          }
        }

        // Draw horizontal 3D strata discs from back-to-front relative to camera pitch
        const orderedLayers = cam.pitch <= 0 ? [...curLayers].reverse() : curLayers
        for (const layer of orderedLayers) {
          drawStratifiedLayerPlate(
            layer,
            cam.yaw,
            cam.pitch,
            cx,
            cy,
            scale,
            cam.panX,
            cam.panY,
            w,
            isDark,
            highlightedLayerIds.has(layer.id),
          )
        }
      } else {
        // 2D Planar Mode: subtle coordinate crosshairs + concentric rings + panoramic washes
        ctx.save()
        ctx.strokeStyle = isDark ? 'rgba(255, 255, 255, 0.04)' : 'rgba(0, 0, 0, 0.04)'
        ctx.lineWidth = 1
        ctx.beginPath()
        ctx.moveTo(centerX, 24)
        ctx.lineTo(centerX, h - 24)
        ctx.moveTo(24, centerY)
        ctx.lineTo(w - 24, centerY)
        ctx.stroke()
        ctx.restore()

        if (!p.activeRealmId && p.realms.length > 1) {
          p.realms.forEach((rm, rIdx) => {
            const sectorAng = (rIdx / Math.max(1, p.realms.length)) * Math.PI * 2 - Math.PI / 4
            const rx = Math.cos(sectorAng) * 190
            const rz = Math.sin(sectorAng) * 190
            const centerPt = { sx: centerX + rx * scale, sy: centerY + rz * scale * 0.6, persp: 1 }
            const [rr, rg, rb] = parseHexRGB(realmLayerAccentHex(rm, rIdx))
            const nebR = Math.max(30, 210 * scale)
            const neb = ctx!.createRadialGradient(centerPt.sx, centerPt.sy, 0, centerPt.sx, centerPt.sy, nebR)
            neb.addColorStop(0, `rgba(${rr}, ${rg}, ${rb}, ${isDark ? 0.12 : 0.08})`)
            neb.addColorStop(0.58, `rgba(${rr}, ${rg}, ${rb}, ${isDark ? 0.035 : 0.025})`)
            neb.addColorStop(1, `rgba(${rr}, ${rg}, ${rb}, 0)`)
            ctx!.fillStyle = neb
            ctx!.beginPath()
            ctx!.arc(centerPt.sx, centerPt.sy, nebR, 0, Math.PI * 2)
            ctx!.fill()

            ctx!.save()
            ctx!.font = '600 11px system-ui, -apple-system, sans-serif'
            ctx!.textAlign = 'center'
            ctx!.textBaseline = 'middle'
            ctx!.fillStyle = `rgba(${rr}, ${rg}, ${rb}, ${isDark ? 0.62 : 0.58})`
            ctx!.fillText(`${rm.name}域`, centerPt.sx, centerPt.sy - Math.min(nebR * 0.52, 92))
            ctx!.restore()
          })
        }

        const rings = [155, 265, 370]
        ctx.save()
        for (let i = 0; i < rings.length; i++) {
          const r = rings[i] * scale
          ctx.strokeStyle = isDark
            ? i === 1
              ? 'rgba(251, 191, 36, 0.15)'
              : 'rgba(148, 194, 245, 0.12)'
            : i === 1
              ? 'rgba(196, 128, 48, 0.16)'
              : 'rgba(116, 108, 94, 0.15)'
          ctx.lineWidth = 0.85
          ctx.setLineDash(i === 1 ? [4, 7] : [])
          ctx.beginPath()
          ctx.ellipse(centerX, centerY, r * 1.12, r * 0.88, 0, 0, Math.PI * 2)
          ctx.stroke()
        }
        ctx.restore()
      }

      // 3. Project All Noosphere Nodes
      const projectedList: ProjectedStar2D[] = []
      const projById = new Map<string, ProjectedStar2D>()

      for (const n of curNodes) {
        const s = n.star
        const isSelected = p.selectedEntityId === s.entity.id
        const isHovered = p.hoveredEntityId === s.entity.id
        const isRagHit = p.ragEntitySet.has(s.entity.id)
        const dominoHop = p.dominoHopByEntity.get(s.entity.id)
        const isDimmed = p.dominoResult
          ? !p.dominoEntitySet.has(s.entity.id)
          : p.ragEntitySet.size > 0
            ? !isRagHit && !isSelected && !isHovered
            : Boolean(focusId && !p.spotlightNodeIds.has(s.entity.id))

        let sx: number
        let sy: number
        let z: number
        let persp: number

        if (p.mode3D) {
          const pr = project3D(
            n.pos3D.x,
            n.pos3D.y,
            n.pos3D.z,
            cam.yaw,
            cam.pitch,
            cx,
            cy,
            scale,
            cam.panX,
            cam.panY,
          )
          sx = pr.sx
          sy = pr.sy
          z = pr.z
          persp = pr.persp
        } else {
          sx = centerX + n.pos2D.x * scale * 0.94
          sy = centerY + n.pos2D.y * scale * 0.94
          z = s.entity.is_self ? 120 : 40
          persp = 1
        }

        const depthNorm = Math.max(0, Math.min(1, (z + 420) / 840))
        const imp = s.entity.importance || 3
        const baseR = s.entity.is_self
          ? 13.5
          : 4.8 + imp * 0.9 + Math.min(2.2, n.degree * 0.25)
        const radius = Math.max(4.8, baseR * persp * Math.min(1.24, Math.max(0.76, p.zoom * 0.9 + 0.1)))

        const item: ProjectedStar2D = {
          id: s.entity.id,
          entity: s.entity,
          colorKey: s.colorKey,
          sx,
          sy,
          z,
          depthNorm,
          radius,
          orbitRing: s.orbitRing,
          layerId: n.layerId,
          layerIndex: n.layerIndex,
          isSelected,
          isHovered,
          isDimmed,
          isRagHit,
          dominoHop,
          alert: p.entityAlerts?.[s.entity.id] || null,
        }
        projectedList.push(item)
        projById.set(item.id, item)
      }

      projectedList.sort((a, b) => a.z - b.z)
      projectedRef.current = projectedList

      // 4. Delicate Stratified Inter-Layer & Intra-Layer Arcs
      const layerAccentById = new Map<string, [number, number, number]>()
      for (const l of curLayers) {
        layerAccentById.set(l.id, l.accentRGB)
      }
      const activeLabelQueue: Array<{ x: number; y: number; text: string; color: string }> = []
      for (let i = 0; i < p.relations.length; i++) {
        const rel = p.relations[i]
        const a = projById.get(rel.from_id)
        const b = projById.get(rel.to_id)
        if (!a || !b) continue

        const isCrossLayer = p.mode3D && a.layerId !== b.layerId
        const isDomino = Boolean(p.dominoResult && p.dominoEdgeSet.has(rel.id))
        const isRag = p.ragEntitySet.size > 0 && (p.ragEntitySet.has(rel.from_id) || p.ragEntitySet.has(rel.to_id))
        const isActive =
          isDomino ||
          isRag ||
          p.effectiveSubgraphHops > 0 ||
          Boolean(focusId && p.spotlightEdgeIds.has(rel.id))

        const avgDepth = (a.depthNorm + b.depthNorm) * 0.5
        const opacity = p.dominoResult
          ? isDomino
            ? 0.9
            : 0.04
          : p.ragEntitySet.size > 0
            ? isRag
              ? 0.86
              : 0.05
            : focusId
              ? isActive
                ? 0.86
                : 0.05
              : isCrossLayer
                ? (isDark ? 0.18 : 0.16) + avgDepth * (isDark ? 0.18 : 0.14)
                : (isDark ? 0.13 : 0.12) + avgDepth * (isDark ? 0.14 : 0.12)

        if (opacity <= 0.03) continue

        const mx = (a.sx + b.sx) * 0.5
        const my = (a.sy + b.sy) * 0.5
        const dx = b.sx - a.sx
        const dy = b.sy - a.sy
        const dist = Math.hypot(dx, dy) || 1
        let ctrlX: number
        let ctrlY: number
        if (isCrossLayer) {
          // Graceful gentle curve for vertical inter-layer connections (cleaner than wild alternating bends)
          const bend = Math.min(26, dist * 0.08) * (a.sx <= b.sx ? 1 : -1)
          ctrlX = mx + bend * 0.45
          ctrlY = my - Math.abs(bend) * 0.25
        } else {
          const bend = Math.min(18, dist * 0.075) * (i % 2 === 0 ? 1 : -1)
          ctrlX = mx - (dy / dist) * bend
          ctrlY = my + (dx / dist) * bend
        }

        const srcAccent = layerAccentById.get(a.layerId) || [100, 116, 139]
        ctx.save()
        ctx.globalAlpha = opacity
        ctx.strokeStyle = isDomino
          ? '#ba1a1a'
          : isRag
            ? '#b8860b'
            : isActive
              ? isDark
                ? '#facc15'
                : '#b8860b'
              : isCrossLayer
                ? rgba(srcAccent, isDark ? 0.72 : 0.58)
                : isDark
                  ? 'rgba(148, 163, 184, 0.36)'
                  : 'rgba(100, 116, 139, 0.34)'
        ctx.lineWidth = isDomino ? 1.6 : isActive ? 1.35 : isCrossLayer ? 0.85 : 0.7
        if (isDomino) ctx.setLineDash([5, 3])
        ctx.beginPath()
        ctx.moveTo(a.sx, a.sy)
        ctx.quadraticCurveTo(ctrlX, ctrlY, b.sx, b.sy)
        ctx.stroke()

        // Subtle traveling signal bead ONLY on active/focused filaments
        if (animate && isActive) {
          const speed = isDomino ? 0.48 : 0.3
          const pt = (t * speed + ((i * 0.317) % 1)) % 1
          const inv = 1 - pt
          const px = inv * inv * a.sx + 2 * inv * pt * ctrlX + pt * pt * b.sx
          const py = inv * inv * a.sy + 2 * inv * pt * ctrlY + pt * pt * b.sy
          ctx.fillStyle = isDomino ? '#ba1a1a' : '#b8860b'
          ctx.beginPath()
          ctx.arc(px, py, 2.2, 0, Math.PI * 2)
          ctx.fill()
        }
        ctx.restore()

        const label = rel.label || rel.rel
        if (
          label &&
          (isDomino ||
            isRag ||
            (isActive && focusId) ||
            (p.effectiveSubgraphHops === 1 && p.relations.length <= 20))
        ) {
          const lx = 0.25 * a.sx + 0.5 * ctrlX + 0.25 * b.sx
          const ly = 0.25 * a.sy + 0.5 * ctrlY + 0.25 * b.sy
          activeLabelQueue.push({
            x: lx,
            y: ly,
            text: label.slice(0, 9),
            color: isDomino ? '#ba1a1a' : isDark ? '#f4f4f4' : '#111111',
          })
        }
      }

      // 5. Domino Shockwaves
      if (p.dominoResult && animate) {
        const epic = projById.get(p.dominoResult.source_entity_id)
        if (epic) {
          ctx.save()
          for (let wIdx = 0; wIdx < 3; wIdx++) {
            const phase = (t * 0.36 + wIdx / 3) % 1
            const ringR = epic.radius + phase * 185 * scale
            ctx.strokeStyle = `rgba(223, 95, 38, ${((1 - phase) * 0.42).toFixed(3)})`
            ctx.lineWidth = 1.6 * (1 - phase * 0.5)
            ctx.beginPath()
            ctx.arc(epic.sx, epic.sy, ringR, 0, Math.PI * 2)
            ctx.stroke()
          }
          ctx.restore()
        }
      }

      // 6. Draw Refined Translucent Pearl Nodes (Back-to-Front)
      for (const item of projectedList) {
        drawPearlNode(item, isDark, t, animate, p.mode3D)
      }

      // 7. Theme-Matched Relation Pills (Active Paths Only)
      if (activeLabelQueue.length > 0) {
        ctx.save()
        ctx.font = '600 10.5px system-ui, -apple-system, sans-serif'
        ctx.textAlign = 'center'
        ctx.textBaseline = 'middle'
        for (const el of activeLabelQueue.slice(0, 16)) {
          const tw = ctx.measureText(el.text).width + 14
          ctx.fillStyle = isDark ? 'rgba(15, 21, 34, 0.88)' : 'rgba(255, 254, 251, 0.92)'
          ctx.strokeStyle = isDark ? 'rgba(148, 194, 245, 0.24)' : 'rgba(120, 114, 102, 0.24)'
          ctx.lineWidth = 1
          ctx.beginPath()
          ctx.roundRect?.(el.x - tw / 2, el.y - 9.5, tw, 19, 9.5)
          ctx.fill()
          ctx.stroke()
          ctx.fillStyle = el.color
          ctx.fillText(el.text, el.x, el.y + 0.5)
        }
        ctx.restore()
      }

      // 8. Anti-Overlap Editorial Typography (Theme-Matched!)
      const labelCandidates = [...projectedList].sort((a, b) => {
        const priA =
          (a.entity.is_self ? 1000 : 0) +
          (a.isSelected ? 900 : 0) +
          (a.isHovered ? 850 : 0) +
          (a.isRagHit ? 750 : 0) +
          (a.dominoHop !== undefined ? 700 : 0) +
          (!a.isDimmed && focusId ? 500 : 0) +
          (a.entity.importance || 3) * 40 +
          a.depthNorm * 80
        const priB =
          (b.entity.is_self ? 1000 : 0) +
          (b.isSelected ? 900 : 0) +
          (b.isHovered ? 850 : 0) +
          (b.isRagHit ? 750 : 0) +
          (b.dominoHop !== undefined ? 700 : 0) +
          (!b.isDimmed && focusId ? 500 : 0) +
          (b.entity.importance || 3) * 40 +
          b.depthNorm * 80
        return priB - priA
      })

      const placedBoxes: Array<{ x1: number; y1: number; x2: number; y2: number }> = []
      ctx.save()
      ctx.textAlign = 'center'
      ctx.textBaseline = 'top'

      for (const item of labelCandidates) {
        if (item.isDimmed) continue
        const forceShow =
          item.entity.is_self ||
          item.isSelected ||
          item.isHovered ||
          item.isRagHit ||
          item.dominoHop !== undefined ||
          Boolean(focusId)

        const fontSize = item.entity.is_self
          ? 12.5
          : item.isSelected || item.isHovered
            ? 12
            : Math.round(10.5 + item.depthNorm * 1.2)
        ctx.font = `${item.entity.is_self || item.isSelected || item.isHovered ? 650 : 500} ${fontSize}px system-ui, -apple-system, sans-serif`
        const text = truncateLabel(item.entity.name, item.isSelected || item.isHovered ? 14 : 9.5)
        const textW = ctx.measureText(text).width
        const lx = item.sx
        const ly = item.sy + item.radius + (item.entity.is_self ? 9 : 6)

        const box = {
          x1: lx - textW / 2 - 6,
          y1: ly - 2,
          x2: lx + textW / 2 + 6,
          y2: ly + fontSize + 5,
        }

        if (!forceShow) {
          const collides = placedBoxes.some(
            (b) => !(box.x2 < b.x1 || box.x1 > b.x2 || box.y2 < b.y1 || box.y1 > b.y2),
          )
          if (collides) continue
        }
        placedBoxes.push(box)

        const labelAlpha = forceShow ? 1 : Math.max(0.45, 0.4 + item.depthNorm * 0.6)
        ctx.globalAlpha = labelAlpha

        ctx.lineWidth = 3.5
        ctx.lineJoin = 'round'
        ctx.strokeStyle = isDark ? 'rgba(15, 17, 21, 0.94)' : 'rgba(255, 255, 255, 0.96)'
        ctx.strokeText(text, lx, ly)

        ctx.fillStyle = item.isSelected
          ? isDark
            ? '#7dd3fc'
            : '#0369a1'
          : item.entity.is_self
            ? isDark
              ? '#fde68a'
              : '#b45309'
            : isDark
              ? '#e6f0ff'
              : '#1e2430'
        ctx.fillText(text, lx, ly)
      }
      ctx.restore()
    }

    const shouldAnimate = () => !skipped && !pageHidden && (!reducedMotion || cameraRef.current.dragging)

    const stopLoop = () => {
      if (rafId) {
        cancelAnimationFrame(rafId)
        rafId = 0
      }
    }

    const tick = (nowMs: number) => {
      rafId = 0
      drawFrame(nowMs)
      const cam = cameraRef.current
      const needsMotion =
        (!latestRef.current.motionPaused && !reducedMotion) ||
        cam.dragging ||
        cam.targetYaw !== null ||
        Math.abs(cam.velYaw) > 0.0004 ||
        Math.abs(cam.velPitch) > 0.0004
      if (!skipped && !pageHidden && needsMotion) {
        rafId = requestAnimationFrame(tick)
      }
    }

    const ensureLoop = () => {
      syncCanvasSize()
      stopLoop()
      if (shouldAnimate()) {
        lastTimeMs = performance.now()
        rafId = requestAnimationFrame(tick)
      } else {
        drawFrame(performance.now())
      }
    }

    const hitTestStar = (clientX: number, clientY: number): ProjectedStar2D | null => {
      const rect = canvas.getBoundingClientRect()
      const mx = clientX - rect.left
      const my = clientY - rect.top
      const list = projectedRef.current
      for (let i = list.length - 1; i >= 0; i--) {
        const s = list[i]
        const hitR = Math.max(15, s.radius + 9)
        const dx = mx - s.sx
        const dy = my - s.sy
        if (dx * dx + dy * dy <= hitR * hitR) {
          return s
        }
      }
      return null
    }

    const onPointerDown = (e: PointerEvent) => {
      const cam = cameraRef.current
      cam.dragging = true
      cam.dragMoved = false
      cam.dragMode = !latestRef.current.mode3D || e.shiftKey || e.button === 2 ? 'pan' : 'orbit'
      cam.lastClientX = e.clientX
      cam.lastClientY = e.clientY
      cam.targetYaw = null
      cam.targetPitch = null
      cam.velYaw = 0
      cam.velPitch = 0
      canvas.setPointerCapture?.(e.pointerId)
      canvas.style.cursor = 'grabbing'
      ensureLoop()
    }

    const onPointerMove = (e: PointerEvent) => {
      const cam = cameraRef.current
      if (cam.dragging) {
        const dx = e.clientX - cam.lastClientX
        const dy = e.clientY - cam.lastClientY
        if (Math.abs(dx) + Math.abs(dy) > 2) cam.dragMoved = true
        cam.lastClientX = e.clientX
        cam.lastClientY = e.clientY
        if (cam.dragMode === 'orbit') {
          const dYaw = dx * 0.0062
          const dPitch = dy * 0.0055
          cam.yaw += dYaw
          cam.pitch = Math.max(-1.12, Math.min(1.12, cam.pitch + dPitch))
          cam.velYaw = dYaw
          cam.velPitch = dPitch
        } else {
          cam.panX += dx
          cam.panY += dy
        }
        if (!rafId) ensureLoop()
        return
      }

      const hit = hitTestStar(e.clientX, e.clientY)
      const nextId = hit ? hit.id : null
      canvas.style.cursor = hit ? 'pointer' : 'grab'
      if (cam.pointerHoverId !== nextId) {
        cam.pointerHoverId = nextId
        latestRef.current.onHoverEntity(nextId)
      }
    }

    const onPointerUp = (e: PointerEvent) => {
      const cam = cameraRef.current
      const wasDragMoved = cam.dragMoved
      cam.dragging = false
      canvas.style.cursor = cam.pointerHoverId ? 'pointer' : 'grab'
      if (!wasDragMoved) {
        const hit = hitTestStar(e.clientX, e.clientY)
        latestRef.current.onSelectEntity(hit ? hit.id : null)
      }
    }

    const onWheel = (e: WheelEvent) => {
      e.preventDefault()
      const factor = e.deltaY < 0 ? 1.1 : 0.91
      const nextZoom = Math.max(0.5, Math.min(2.2, Number((latestRef.current.zoom * factor).toFixed(2))))
      latestRef.current.onZoomChange(nextZoom)
    }

    const onContentVisibilityChange = (ev: Event) => {
      skipped = Boolean((ev as Event & { skipped?: boolean }).skipped)
      ensureLoop()
    }
    host.addEventListener('contentvisibilityautostatechange', onContentVisibilityChange)

    let io: IntersectionObserver | null = null
    const supportsContentVisibility =
      typeof document !== 'undefined' && 'contentVisibility' in document.documentElement.style
    if (!supportsContentVisibility && typeof IntersectionObserver !== 'undefined') {
      io = new IntersectionObserver(
        (entries) => {
          skipped = !entries.some((entry) => entry.isIntersecting)
          ensureLoop()
        },
        { rootMargin: '160px' },
      )
      io.observe(host)
    }

    const onVisibilityChange = () => {
      pageHidden = document.hidden
      ensureLoop()
    }
    document.addEventListener('visibilitychange', onVisibilityChange)

    const onManualSync = () => {
      ensureLoop()
    }
    window.addEventListener('noo-cosmos-sync', onManualSync)

    let ro: ResizeObserver | null = null
    if (typeof ResizeObserver !== 'undefined') {
      ro = new ResizeObserver(() => ensureLoop())
      ro.observe(host)
    }

    const themeObserver = new MutationObserver(() => {
      const nextTheme = getThemeMode()
      if (nextTheme !== theme) {
        theme = nextTheme
        ensureLoop()
      }
    })
    themeObserver.observe(document.documentElement, { attributes: true, attributeFilter: ['data-mantine-color-scheme'] })

    let mq: MediaQueryList | null = null
    const onMotionPrefChange = (ev: MediaQueryListEvent) => {
      reducedMotion = ev.matches
      ensureLoop()
    }
    if (typeof window !== 'undefined' && typeof window.matchMedia === 'function') {
      mq = window.matchMedia('(prefers-reduced-motion: reduce)')
      mq.addEventListener?.('change', onMotionPrefChange)
    }

    canvas.addEventListener('pointerdown', onPointerDown)
    canvas.addEventListener('pointermove', onPointerMove)
    canvas.addEventListener('pointerup', onPointerUp)
    canvas.addEventListener('wheel', onWheel, { passive: false })

    ensureLoop()

    return () => {
      stopLoop()
      canvas.removeEventListener('pointerdown', onPointerDown)
      canvas.removeEventListener('pointermove', onPointerMove)
      canvas.removeEventListener('pointerup', onPointerUp)
      canvas.removeEventListener('wheel', onWheel)
      host.removeEventListener('contentvisibilityautostatechange', onContentVisibilityChange)
      io?.disconnect()
      document.removeEventListener('visibilitychange', onVisibilityChange)
      window.removeEventListener('noo-cosmos-sync', onManualSync)
      ro?.disconnect()
      themeObserver.disconnect()
      mq?.removeEventListener?.('change', onMotionPrefChange)
    }
  }, [props.hostRef, props.motionPaused])

  useEffect(() => {
    window.dispatchEvent(new Event('noo-cosmos-sync'))
  }, [
    props.stars,
    props.relations,
    props.realms,
    props.activeRealmId,
    props.selectedEntityId,
    props.hoveredEntityId,
    props.mode3D,
    props.zoom,
    props.radarEnabled,
    props.dominoResult,
    props.ragEntitySet,
    props.effectiveSubgraphHops,
  ])

  return (
    <>
      <canvas
        ref={canvasRef}
        className="noo-cosmos-canvas"
        role="img"
        aria-label="识海脉络全息画布"
      />
      <div className="noo-sr-star-list" aria-label="识海节点列表">
        {props.stars.map((s) => (
          <button
            key={s.entity.id}
            type="button"
            className="noo-star-a11y-btn"
            aria-label={`${s.entity.name}（${entityKindLabel(s.entity.kind)}）`}
            onFocus={() => props.onHoverEntity(s.entity.id)}
            onBlur={() => props.onHoverEntity(null)}
            onClick={() => props.onSelectEntity(s.entity.id)}
          >
            <span className="noo-star-label">{s.entity.name}</span>
          </button>
        ))}
      </div>
    </>
  )
}
