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
      lightCore: [245, 158, 11],
      lightRim: [194, 88, 20],
      darkCore: [253, 224, 128],
      darkRim: [245, 158, 11],
      hex: '#d97706',
      glowHex: '#fbbf24',
    }
  }
  switch (entity.kind) {
    case 'person':
      return {
        lightCore: [14, 132, 199],
        lightRim: [3, 105, 161],
        darkCore: [125, 211, 252],
        darkRim: [56, 189, 248],
        hex: '#0284c7',
        glowHex: '#38bdf8',
      }
    case 'project':
      return {
        lightCore: [217, 119, 6],
        lightRim: [180, 83, 9],
        darkCore: [253, 212, 118],
        darkRim: [245, 158, 11],
        hex: '#d97706',
        glowHex: '#fbbf24',
      }
    case 'system':
      return {
        lightCore: [79, 70, 229],
        lightRim: [55, 48, 163],
        darkCore: [165, 180, 252],
        darkRim: [99, 102, 241],
        hex: '#4f46e5',
        glowHex: '#818cf8',
      }
    case 'org':
      return {
        lightCore: [13, 148, 136],
        lightRim: [15, 118, 110],
        darkCore: [94, 234, 212],
        darkRim: [45, 212, 191],
        hex: '#0d9488',
        glowHex: '#2dd4bf',
      }
    case 'goal':
    case 'habit':
    case 'asset':
    case 'concept':
    case 'place':
    default:
      return {
        lightCore: [124, 58, 237],
        lightRim: [91, 33, 182],
        darkCore: [196, 181, 253],
        darkRim: [167, 139, 250],
        hex: '#7c3aed',
        glowHex: '#a78bfa',
      }
  }
}

export interface Vec3 {
  x: number
  y: number
  z: number
}

export interface Star3DNode {
  star: PositionedStar
  pos3D: Vec3
  pos2D: { x: number; y: number }
  degree: number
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

/**
 * Deterministic 3D Fibonacci-Sphere + semantic force relaxation layout.
 * Spacious concentric shells around the central self core so 50+ entities
 * remain airy, readable, and balanced without crowding.
 */
export function compute3DConstellationLayout(
  stars: PositionedStar[],
  relations: NoosphereRelation[],
  realms: NoosphereRealm[],
  activeRealmId: string,
): Star3DNode[] {
  const degreeMap = new Map<string, number>()
  for (const r of relations) {
    degreeMap.set(r.from_id, (degreeMap.get(r.from_id) || 0) + 1)
    degreeMap.set(r.to_id, (degreeMap.get(r.to_id) || 0) + 1)
  }

  const realmIndexMap = new Map<string, number>()
  realms.forEach((rm, idx) => realmIndexMap.set(rm.id, idx))
  const isPanoramic = !activeRealmId && realms.length > 1

  const nonSelf = stars.filter((s) => !s.entity.is_self)
  const goldenAngle = Math.PI * (3 - Math.sqrt(5))

  const rankedNonSelf = [...nonSelf].sort((a, b) => {
    const scoreA = (a.entity.importance || 3) * 3 + (degreeMap.get(a.entity.id) || 0) * 1.4
    const scoreB = (b.entity.importance || 3) * 3 + (degreeMap.get(b.entity.id) || 0) * 1.4
    if (scoreB !== scoreA) return scoreB - scoreA
    return a.entity.id.localeCompare(b.entity.id)
  })
  const rankIndex = new Map<string, number>()
  rankedNonSelf.forEach((s, i) => rankIndex.set(s.entity.id, i))

  const nodes: Star3DNode[] = stars.map((s) => {
    const deg = degreeMap.get(s.entity.id) || 0
    if (s.entity.is_self) {
      return {
        star: s,
        pos3D: { x: 0, y: 0, z: 0 },
        pos2D: { x: s.x - 640, y: s.y - 430 },
        degree: deg,
      }
    }

    const idx = rankIndex.get(s.entity.id) ?? 0
    const n = Math.max(1, rankedNonSelf.length)
    const tierRatio = idx / n
    const baseRadius =
      tierRatio < 0.24
        ? 152 + (tierRatio / 0.24) * 44
        : tierRatio < 0.62
          ? 222 + ((tierRatio - 0.24) / 0.38) * 66
          : 306 + ((tierRatio - 0.62) / 0.38) * 58

    const yRaw = 1 - ((idx + 0.5) / n) * 2
    const yBias = yRaw * 0.74
    const rHoriz = Math.sqrt(Math.max(0.08, 1 - yBias * yBias))
    const seedJitter = ((hashString(s.entity.id) % 1000) / 1000 - 0.5) * 0.22
    const theta = idx * goldenAngle + seedJitter

    let x = Math.cos(theta) * rHoriz * baseRadius
    let y = yBias * baseRadius
    let z = Math.sin(theta) * rHoriz * baseRadius

    if (isPanoramic) {
      const rIdx = realmIndexMap.get(s.entity.realm_id) ?? 0
      const sectorAng = (rIdx / Math.max(1, realms.length)) * Math.PI * 2 - Math.PI / 4
      x = x * 0.58 + Math.cos(sectorAng) * 190
      z = z * 0.58 + Math.sin(sectorAng) * 190
      y = y * 0.66
    }

    return {
      star: s,
      pos3D: { x, y, z },
      pos2D: { x: s.x - 640, y: s.y - 430 },
      degree: deg,
    }
  })

  const indexById = new Map<string, number>()
  nodes.forEach((n, i) => indexById.set(n.star.entity.id, i))
  const targetRadii = nodes.map((n) => Math.hypot(n.pos3D.x, n.pos3D.y, n.pos3D.z))

  for (let iter = 0; iter < 38; iter++) {
    const fx = new Float64Array(nodes.length)
    const fy = new Float64Array(nodes.length)
    const fz = new Float64Array(nodes.length)

    for (let i = 0; i < nodes.length; i++) {
      for (let j = i + 1; j < nodes.length; j++) {
        const dx = nodes[i].pos3D.x - nodes[j].pos3D.x
        const dy = nodes[i].pos3D.y - nodes[j].pos3D.y
        const dz = nodes[i].pos3D.z - nodes[j].pos3D.z
        const distSq = dx * dx + dy * dy + dz * dz + 16
        const dist = Math.sqrt(distSq)
        const minSep = nodes[i].star.entity.is_self || nodes[j].star.entity.is_self ? 132 : 88
        if (dist < minSep * 1.48) {
          const push = ((minSep * 1.48 - dist) / minSep) * 7.4
          const nx = dx / dist
          const ny = dy / dist
          const nz = dz / dist
          fx[i] += nx * push
          fy[i] += ny * push
          fz[i] += nz * push
          fx[j] -= nx * push
          fy[j] -= ny * push
          fz[j] -= nz * push
        }
      }
    }

    for (const rel of relations) {
      const a = indexById.get(rel.from_id)
      const b = indexById.get(rel.to_id)
      if (a === undefined || b === undefined || a === b) continue
      const dx = nodes[b].pos3D.x - nodes[a].pos3D.x
      const dy = nodes[b].pos3D.y - nodes[a].pos3D.y
      const dz = nodes[b].pos3D.z - nodes[a].pos3D.z
      const dist = Math.sqrt(dx * dx + dy * dy + dz * dz + 1)
      const ideal = 152
      const pull = (dist - ideal) * 0.02
      const nx = dx / dist
      const ny = dy / dist
      const nz = dz / dist
      fx[a] += nx * pull
      fy[a] += ny * pull
      fz[a] += nz * pull
      fx[b] -= nx * pull
      fy[b] -= ny * pull
      fz[b] -= nz * pull
    }

    for (let i = 0; i < nodes.length; i++) {
      if (nodes[i].star.entity.is_self) continue
      const p = nodes[i].pos3D
      p.x += fx[i] * 0.42
      p.y += fy[i] * 0.42
      p.z += fz[i] * 0.42

      if (!isPanoramic) {
        const curR = Math.hypot(p.x, p.y, p.z) || 1
        const tgtR = targetRadii[i] || 230
        const nextR = curR + (tgtR - curR) * 0.14
        const k = nextR / curR
        p.x *= k
        p.y *= k
        p.z *= k
      }
    }
  }

  return nodes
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
    yaw: 0.28,
    pitch: 0.2,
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

  const nodes3D = useMemo(
    () => compute3DConstellationLayout(props.stars, props.relations, props.realms, props.activeRealmId),
    [props.activeRealmId, props.realms, props.relations, props.stars],
  )
  const nodesRef = useRef(nodes3D)
  nodesRef.current = nodes3D

  useEffect(() => {
    if (props.resetNonce === 0) return
    const cam = cameraRef.current
    cam.targetYaw = 0.28
    cam.targetPitch = 0.2
    cam.velYaw = 0
    cam.velPitch = 0
    cam.panX = 0
    cam.panY = 0
    window.dispatchEvent(new Event('noo-cosmos-sync'))
  }, [props.resetNonce])

  useEffect(() => {
    if (!props.selectedEntityId || !props.mode3D) return
    const node = nodesRef.current.find((n) => n.star.entity.id === props.selectedEntityId)
    if (!node || node.star.entity.is_self) return
    const { x, y, z } = node.pos3D
    const horiz = Math.hypot(x, z)
    if (horiz < 1) return
    const desiredYaw = Math.atan2(x, z)
    const desiredPitch = Math.max(-0.85, Math.min(0.85, Math.atan2(y, horiz) * 0.72))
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

    const drawCalmOrbitRing = (
      radius: number,
      tiltX: number,
      tiltZ: number,
      yaw: number,
      pitch: number,
      cx: number,
      cy: number,
      scale: number,
      panX: number,
      panY: number,
      strokeColor: string,
      lineWidth: number,
      dashed: boolean,
      tickEvery: number,
    ) => {
      if (!ctx) return
      const steps = 96
      const cosTX = Math.cos(tiltX)
      const sinTX = Math.sin(tiltX)
      const cosTZ = Math.cos(tiltZ)
      const sinTZ = Math.sin(tiltZ)

      ctx.save()
      ctx.strokeStyle = strokeColor
      ctx.lineWidth = lineWidth
      if (dashed) ctx.setLineDash([4, 8])
      ctx.beginPath()

      for (let i = 0; i <= steps; i++) {
        const a = (i / steps) * Math.PI * 2
        const rx = Math.cos(a) * radius
        const rz = Math.sin(a) * radius
        const y1 = -rz * sinTX
        const z1 = rz * cosTX
        const x2 = rx * cosTZ - y1 * sinTZ
        const y2 = rx * sinTZ + y1 * cosTZ
        const pt = project3D(x2, y2, z1, yaw, pitch, cx, cy, scale, panX, panY)
        if (i === 0) ctx.moveTo(pt.sx, pt.sy)
        else ctx.lineTo(pt.sx, pt.sy)
      }
      ctx.stroke()

      if (tickEvery > 0) {
        ctx.setLineDash([])
        for (let deg = 0; deg < 360; deg += tickEvery) {
          const a = (deg * Math.PI) / 180
          const major = deg % 90 === 0
          const rIn = radius - (major ? 9 : 4.5)
          const rx1 = Math.cos(a) * rIn
          const rz1 = Math.sin(a) * rIn
          const y1a = -rz1 * sinTX
          const z1a = rz1 * cosTX
          const pt1 = project3D(rx1 * cosTZ - y1a * sinTZ, rx1 * sinTZ + y1a * cosTZ, z1a, yaw, pitch, cx, cy, scale, panX, panY)

          const rx2 = Math.cos(a) * radius
          const rz2 = Math.sin(a) * radius
          const y1b = -rz2 * sinTX
          const z1b = rz2 * cosTX
          const pt2 = project3D(rx2 * cosTZ - y1b * sinTZ, rx2 * sinTZ + y1b * cosTZ, z1b, yaw, pitch, cx, cy, scale, panX, panY)

          ctx.lineWidth = major ? 1.1 : 0.7
          ctx.beginPath()
          ctx.moveTo(pt1.sx, pt1.sy)
          ctx.lineTo(pt2.sx, pt2.sy)
          ctx.stroke()
        }
      }
      ctx.restore()
    }

    const drawPearlNode = (item: ProjectedStar2D, isDark: boolean, t: number, animate: boolean) => {
      if (!ctx) return
      const pal = holoNodePalette(item.entity)
      const coreRGB = isDark ? pal.darkCore : pal.lightCore
      const rimRGB = isDark ? pal.darkRim : pal.lightRim
      const baseAlpha = item.isDimmed ? (isDark ? 0.16 : 0.2) : 0.42 + 0.58 * item.depthNorm
      const rad = item.radius

      ctx.save()
      ctx.globalAlpha = baseAlpha

      if (item.entity.is_self) {
        // Serene warm-gold glass heart — calm focal anchor, never glaring
        const pulse = animate ? 1 + Math.sin(t * 2.0) * 0.035 : 1
        const auraR = rad * 2.9 * pulse
        const aura = ctx.createRadialGradient(item.sx, item.sy, rad * 0.2, item.sx, item.sy, auraR)
        if (isDark) {
          aura.addColorStop(0, 'rgba(253, 224, 128, 0.42)')
          aura.addColorStop(0.42, 'rgba(245, 158, 11, 0.16)')
          aura.addColorStop(0.75, 'rgba(56, 189, 248, 0.07)')
          aura.addColorStop(1, 'rgba(0, 0, 0, 0)')
        } else {
          aura.addColorStop(0, 'rgba(245, 158, 11, 0.26)')
          aura.addColorStop(0.48, 'rgba(217, 119, 6, 0.09)')
          aura.addColorStop(0.8, 'rgba(14, 132, 199, 0.04)')
          aura.addColorStop(1, 'rgba(247, 245, 239, 0)')
        }
        ctx.fillStyle = aura
        ctx.beginPath()
        ctx.arc(item.sx, item.sy, auraR, 0, Math.PI * 2)
        ctx.fill()

        // Single refined concentric gold hairline halo around self core
        ctx.strokeStyle = isDark ? 'rgba(251, 191, 36, 0.36)' : 'rgba(194, 108, 28, 0.32)'
        ctx.lineWidth = 1
        ctx.beginPath()
        ctx.arc(item.sx, item.sy, rad * 1.62, 0, Math.PI * 2)
        ctx.stroke()

        // Translucent warm-amber pearl sphere with clean glass specular
        const sphereGrad = ctx.createRadialGradient(
          item.sx - rad * 0.32,
          item.sy - rad * 0.34,
          rad * 0.08,
          item.sx,
          item.sy,
          rad * 1.04,
        )
        if (isDark) {
          sphereGrad.addColorStop(0, '#fffbeb')
          sphereGrad.addColorStop(0.36, '#fde68a')
          sphereGrad.addColorStop(0.78, '#f59e0b')
          sphereGrad.addColorStop(1, '#b45309')
        } else {
          sphereGrad.addColorStop(0, '#fffef7')
          sphereGrad.addColorStop(0.28, '#fcd34d')
          sphereGrad.addColorStop(0.74, '#ea8c22')
          sphereGrad.addColorStop(1, '#c25914')
        }
        ctx.fillStyle = sphereGrad
        ctx.beginPath()
        ctx.arc(item.sx, item.sy, rad, 0, Math.PI * 2)
        ctx.fill()

        ctx.strokeStyle = isDark ? 'rgba(255, 251, 235, 0.55)' : 'rgba(255, 255, 255, 0.72)'
        ctx.lineWidth = 0.9
        ctx.stroke()
      } else {
        // Restrained, jewel-like translucent pearl — zero flashy lens-flare or Saturn clutter
        const emphasized = item.isSelected || item.isHovered || item.isRagHit
        const auraR = rad * (emphasized ? 2.6 : 1.85)
        const auraAlpha = isDark ? (emphasized ? 0.32 : 0.14) : emphasized ? 0.2 : 0.08
        const aura = ctx.createRadialGradient(item.sx, item.sy, rad * 0.2, item.sx, item.sy, auraR)
        aura.addColorStop(0, rgba(coreRGB, auraAlpha))
        aura.addColorStop(1, rgba(coreRGB, 0))
        ctx.fillStyle = aura
        ctx.beginPath()
        ctx.arc(item.sx, item.sy, auraR, 0, Math.PI * 2)
        ctx.fill()

        // Smooth translucent glass pearl body
        const orbGrad = ctx.createRadialGradient(
          item.sx - rad * 0.3,
          item.sy - rad * 0.32,
          rad * 0.06,
          item.sx,
          item.sy,
          rad * 1.05,
        )
        if (isDark) {
          orbGrad.addColorStop(0, 'rgba(255, 255, 255, 0.94)')
          orbGrad.addColorStop(0.32, rgba(coreRGB, 0.92))
          orbGrad.addColorStop(0.78, rgba(rimRGB, 0.78))
          orbGrad.addColorStop(1, rgba(rimRGB, 0.25))
        } else {
          orbGrad.addColorStop(0, 'rgba(255, 255, 255, 0.96)')
          orbGrad.addColorStop(0.28, rgba(coreRGB, 0.86))
          orbGrad.addColorStop(0.78, rgba(rimRGB, 0.92))
          orbGrad.addColorStop(1, rgba(rimRGB, 0.72))
        }
        ctx.fillStyle = orbGrad
        ctx.beginPath()
        ctx.arc(item.sx, item.sy, rad, 0, Math.PI * 2)
        ctx.fill()

        // Crisp subtle glass edge for light-mode definition
        ctx.strokeStyle = isDark ? 'rgba(255, 255, 255, 0.28)' : 'rgba(255, 255, 255, 0.72)'
        ctx.lineWidth = 0.75
        ctx.stroke()

        // Whisper-quiet secondary ring ONLY for high-importance pivotal nodes (imp >= 4)
        if ((item.entity.importance || 3) >= 4 && !item.isDimmed) {
          ctx.strokeStyle = rgba(coreRGB, isDark ? 0.28 : 0.24)
          ctx.lineWidth = 0.8
          ctx.beginPath()
          ctx.arc(item.sx, item.sy, rad + 3.2, 0, Math.PI * 2)
          ctx.stroke()
        }
      }

      // Selection / Hover / RAG subtle precision focus ring
      if (item.isSelected || item.isHovered || item.isRagHit) {
        ctx.strokeStyle = item.isRagHit
          ? '#d97706'
          : item.isSelected
            ? isDark
              ? '#7dd3fc'
              : '#0284c7'
            : isDark
              ? 'rgba(224, 242, 254, 0.65)'
              : 'rgba(30, 41, 59, 0.4)'
        ctx.lineWidth = item.isSelected || item.isRagHit ? 1.65 : 1.15
        ctx.beginPath()
        ctx.arc(item.sx, item.sy, rad + 5, 0, Math.PI * 2)
        ctx.stroke()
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
          cam.yaw += dt * 0.055
        }
      }

      const w = cssW
      const h = cssH
      const cx = w * 0.5
      const cy = h * 0.49
      const baseScale = Math.min(w, h) / 820
      const scale = baseScale * p.zoom
      const centerX = cx + cam.panX
      const centerY = cy + cam.panY

      // 1. Seamless Theme-Matched Canvas Backdrop (Matches --noo-canvas #f3f1ec / #121419 with ZERO seam)
      if (isDark) {
        const bg = ctx.createRadialGradient(centerX, centerY, 20, centerX, centerY, Math.max(w, h) * 0.74)
        bg.addColorStop(0, '#181c24')
        bg.addColorStop(0.55, '#121419')
        bg.addColorStop(1, '#0e1015')
        ctx.fillStyle = bg
      } else {
        const bg = ctx.createRadialGradient(centerX, centerY * 0.95, 24, centerX, centerY, Math.max(w, h) * 0.76)
        bg.addColorStop(0, '#faf9f5')
        bg.addColorStop(0.55, '#f3f1ec')
        bg.addColorStop(1, '#ece9e1')
        ctx.fillStyle = bg
      }
      ctx.fillRect(0, 0, w, h)

      // Whisper-soft ambient center mist (echoes Avatar warm heart without glare)
      const haloR = Math.max(120, 350 * scale)
      const halo = ctx.createRadialGradient(centerX, centerY, 0, centerX, centerY, haloR)
      if (isDark) {
        halo.addColorStop(0, 'rgba(251, 191, 36, 0.09)')
        halo.addColorStop(0.42, 'rgba(56, 189, 248, 0.06)')
        halo.addColorStop(1, 'rgba(0, 0, 0, 0)')
      } else {
        halo.addColorStop(0, 'rgba(217, 119, 6, 0.065)')
        halo.addColorStop(0.45, 'rgba(14, 132, 199, 0.04)')
        halo.addColorStop(1, 'rgba(246, 244, 238, 0)')
      }
      ctx.fillStyle = halo
      ctx.fillRect(0, 0, w, h)

      // Soft panoramic domain washes & subtle realm nebula titles (in multi-realm Panoramic mode)
      if (!p.activeRealmId && p.realms.length > 1) {
        p.realms.forEach((rm, rIdx) => {
          const sectorAng = (rIdx / Math.max(1, p.realms.length)) * Math.PI * 2 - Math.PI / 4
          const rx = Math.cos(sectorAng) * 190
          const rz = Math.sin(sectorAng) * 190
          const centerPt = p.mode3D
            ? project3D(rx, 0, rz, cam.yaw, cam.pitch, cx, cy, scale, cam.panX, cam.panY)
            : { sx: centerX + rx * scale, sy: centerY + rz * scale * 0.6, z: 0, persp: 1 }
          const [rr, rg, rb] = parseHexRGB(realmAccentColor(rm.accent))
          const nebR = Math.max(30, 210 * scale * centerPt.persp)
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

      // 2. Calm Architectural Orbital Framing (Restrained — 2 Fine Rings + Subtle Depth Motes)
      if (p.mode3D) {
        for (const d of AMBIENT_MOTES) {
          const pt = project3D(d.x, d.y, d.z, cam.yaw * 0.85, cam.pitch * 0.85, cx, cy, scale, cam.panX, cam.panY)
          const depthA = Math.max(0.05, Math.min(1, (pt.z + 420) / 840))
          const shimmer = animate ? 0.7 + 0.3 * Math.sin(t * 0.9 + d.phase) : 0.85
          ctx.fillStyle = isDark
            ? `rgba(148, 196, 245, ${(d.alpha * depthA * shimmer * 0.7).toFixed(3)})`
            : `rgba(120, 114, 102, ${(d.alpha * depthA * shimmer * 0.55).toFixed(3)})`
          ctx.beginPath()
          ctx.arc(pt.sx, pt.sy, d.size * pt.persp, 0, Math.PI * 2)
          ctx.fill()
        }

        const ringPrimary = isDark ? 'rgba(148, 194, 245, 0.14)' : 'rgba(116, 108, 94, 0.16)'
        const ringWarm = isDark ? 'rgba(251, 191, 36, 0.16)' : 'rgba(196, 128, 48, 0.18)'
        const ringSubtle = isDark ? 'rgba(148, 194, 245, 0.08)' : 'rgba(116, 108, 94, 0.09)'

        drawCalmOrbitRing(385, 0, 0, cam.yaw, cam.pitch, cx, cy, scale, cam.panX, cam.panY, ringPrimary, 0.9, false, 30)
        drawCalmOrbitRing(295, 0.38, 0.16, cam.yaw, cam.pitch, cx, cy, scale, cam.panX, cam.panY, ringWarm, 0.85, true, 0)
        drawCalmOrbitRing(195, -0.32, -0.2, cam.yaw, cam.pitch, cx, cy, scale, cam.panX, cam.panY, ringSubtle, 0.8, false, 0)
      } else {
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
      const focusId = p.selectedEntityId || p.hoveredEntityId
      const curNodes = nodesRef.current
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

        const depthNorm = Math.max(0, Math.min(1, (z + 390) / 780))
        const imp = s.entity.importance || 3
        // Refined pearl proportions — airy, crisp, never bloated
        const baseR = s.entity.is_self
          ? 14.5
          : 4.8 + imp * 0.95 + Math.min(2.2, n.degree * 0.28)
        const radius = Math.max(4.8, baseR * persp * Math.min(1.26, Math.max(0.76, p.zoom * 0.9 + 0.1)))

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

      // 4. Delicate Curved Neural Filaments & Subtle Active Signal Beads
      const activeLabelQueue: Array<{ x: number; y: number; text: string; color: string }> = []
      for (let i = 0; i < p.relations.length; i++) {
        const rel = p.relations[i]
        const a = projById.get(rel.from_id)
        const b = projById.get(rel.to_id)
        if (!a || !b) continue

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
                ? 0.82
                : 0.055
              : (isDark ? 0.14 : 0.13) + avgDepth * (isDark ? 0.18 : 0.15)

        if (opacity <= 0.03) continue

        const mx = (a.sx + b.sx) * 0.5
        const my = (a.sy + b.sy) * 0.5
        const dx = b.sx - a.sx
        const dy = b.sy - a.sy
        const dist = Math.hypot(dx, dy) || 1
        const bend = Math.min(22, dist * 0.09) * (i % 2 === 0 ? 1 : -1)
        const ctrlX = mx - (dy / dist) * bend
        const ctrlY = my + (dx / dist) * bend

        ctx.save()
        ctx.globalAlpha = opacity
        ctx.strokeStyle = isDomino
          ? '#df5f26'
          : isRag
            ? '#d97706'
            : isActive
              ? isDark
                ? '#7dd3fc'
                : '#0284c7'
              : isDark
                ? 'rgba(148, 194, 245, 0.65)'
                : 'rgba(100, 112, 128, 0.68)'
        ctx.lineWidth = isDomino ? 1.8 : isActive ? 1.35 : 0.78
        if (isDomino) ctx.setLineDash([5, 3])
        ctx.beginPath()
        ctx.moveTo(a.sx, a.sy)
        ctx.quadraticCurveTo(ctrlX, ctrlY, b.sx, b.sy)
        ctx.stroke()

        // Subtle traveling signal bead ONLY on active/focused filaments (keeps idle view calm!)
        if (animate && isActive) {
          const speed = isDomino ? 0.48 : 0.3
          const pt = (t * speed + ((i * 0.317) % 1)) % 1
          const inv = 1 - pt
          const px = inv * inv * a.sx + 2 * inv * pt * ctrlX + pt * pt * b.sx
          const py = inv * inv * a.sy + 2 * inv * pt * ctrlY + pt * pt * b.sy
          ctx.fillStyle = isDomino ? '#fb923c' : isRag ? '#fbbf24' : isDark ? '#bae6fd' : '#0284c7'
          ctx.beginPath()
          ctx.arc(px, py, 2.0, 0, Math.PI * 2)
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
            color: isDomino ? '#df5f26' : isDark ? '#d8ebff' : '#253244',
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
        drawPearlNode(item, isDark, t, animate)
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

        const labelAlpha = forceShow ? 1 : Math.max(0.32, 0.28 + item.depthNorm * 0.72)
        ctx.globalAlpha = labelAlpha

        ctx.lineWidth = 3.5
        ctx.lineJoin = 'round'
        ctx.strokeStyle = isDark ? 'rgba(18, 20, 25, 0.92)' : 'rgba(243, 241, 236, 0.96)'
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
