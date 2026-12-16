import {
  memo,
  useCallback,
  useDeferredValue,
  useEffect,
  useLayoutEffect,
  useMemo,
  useRef,
  useState,
  type PointerEvent as ReactPointerEvent,
} from 'react'
import { useShallow } from 'zustand/react/shallow'
import {
  IconArrowUpRight,
  IconChevronLeft,
  IconCoffee,
  IconDeviceDesktop,
  IconDeviceGamepad2,
  IconEyeOff,
  IconListDetails,
  IconPalette,
  IconPlayerPause,
  IconPlayerPlay,
  IconRefresh,
  IconSparkles,
  IconX,
} from '@tabler/icons-react'
import { api } from '../../api/client'
import { AgentBrandIcon } from '../../components/AgentBrandIcon'
import { RobotIcon } from '../../components/workbenchIcons'
import {
  buildAgentCollabModel,
  type CollabState,
  type CollabUnit,
} from '../../domain/agentCollabModel'
import { scopeKey } from '../../domain/semantics'
import type { Agent, AgentKind, Message, Session, SessionSwarm, Task } from '../../domain/types'
import { useAstrorderStore } from '../../state/store'
import { BotArcadeModal } from './BotArcadeModal'
import {
  ALL_LIVE2D_CHARACTER_IDS,
  LIVE2D_CHARACTER_SPECS,
  Live2DMascotRig,
  getLive2DCharacterLayerUrls,
  type Live2DCharacterId,
} from './Live2DMascotRig'
import './agentCollabStage.css'

export interface AgentCollabStageProps {
  session: Session
  agent?: Agent
  agents: Record<string, Agent>
  allSessions?: readonly Session[]
  tasks: readonly Task[]
  messages: readonly Message[]
  swarm?: SessionSwarm | null
  swarmSupported?: boolean
  swarmFetching?: boolean
  collapsed: boolean
  onToggleCollapsed: () => void
  onRefreshSwarm?: () => void
  onOpenSession: (agentId: string, sessionId: string) => void
  onOpenTask?: (taskId: string) => void
  onOpenAgentGraph?: () => void
  onOpenBlackboard?: () => void
  onOpenSwarmPanel?: () => void
  onOpenMultiReview?: () => void
}

export type RobotModelKind = Live2DCharacterId
type RobotSpriteState = 'working' | 'idle' | 'approval' | 'happy'
type ActorVariant = 'boss' | 'worker' | 'peer'
type BubbleTone = 'working' | 'approval' | 'cheer' | 'idle' | 'chat'

interface DroppedTreat {
  id: number
  emoji: string
  label: string
  x: number
  y: number
}

interface RoamBody {
  x: number
  y: number
  targetX: number
  targetY: number
  facing: 1 | -1
  moving: boolean
  waitSec: number
  speed: number
  homeReturnSec: number
  dragging: boolean
  zoneSide: 'right' | 'left'
  pinnedSide?: 'right' | 'left'
}

interface StageGeometry {
  w: number
  h: number
  contentLeft: number
  contentRight: number
  rightLimit: number
  composerTop: number
  measured: boolean
}

interface RoamZone {
  side: 'right' | 'left'
  minX: number
  maxX: number
  minY: number
  maxY: number
  clear: boolean
}

interface ActiveBanter {
  speakerId: string
  listenerId: string
  speakerLine: string
  listenerLine: string
}

const ALL_ROBOT_MODELS: readonly RobotModelKind[] = ALL_LIVE2D_CHARACTER_IDS

const VARIANT_POOL: readonly RobotModelKind[] = ALL_LIVE2D_CHARACTER_IDS

const ROBOT_MODEL_LABELS: Record<RobotModelKind, string> = {
  stella: LIVE2D_CHARACTER_SPECS.stella.label,
  kuro: LIVE2D_CHARACTER_SPECS.kuro.label,
  sora: LIVE2D_CHARACTER_SPECS.sora.label,
  mochi: LIVE2D_CHARACTER_SPECS.mochi.label,
  stella_classic: LIVE2D_CHARACTER_SPECS.stella_classic.label,
}

const SKIN_OVERRIDE_STORAGE_KEY = 'astrorder:collab-stage-skins'
const ROAM_PAUSED_STORAGE_KEY = 'astrorder:collab-stage-paused'

const TREATS: readonly { emoji: string; label: string }[] = [
  { emoji: '☕', label: '冰美式' },
  { emoji: '🍩', label: '甜甜圈' },
  { emoji: '🍗', label: '加鸡腿' },
  { emoji: '🧋', label: '珍珠奶茶' },
  { emoji: '🍰', label: '小蛋糕' },
]

const WORKING_QUIPS = ['狂敲键盘中…', '思路通了⚡', '认真干活ing', '马上搞定!', '查源码中…', '编译冲呀🚀']
const RESEARCH_QUIPS = ['翻资料ing…', '找到线索了!', '火速调研中', '拆解细节中…']
const IDLE_ROAM_QUIPS = [
  '伸个懒腰~',
  '遛个弯儿🐾',
  '等老板派活~',
  '巡逻中👀',
  '晒会儿太阳☀️',
  '喝口水润喉💧',
  '脑洞充电中🔋',
  '今日摸鱼合法🐟',
]
const APPROVAL_QUIPS = ['老板批一下🙋', '等您点头~', '快来看我!']
const FAILED_QUIPS = ['CPU冒烟啦💨', '遇到点小状况']
const POKE_QUIPS = ['别戳啦在写了!', '给加鸡腿吗🍗', '摸头效率+50%✨', '嘿嘿干嘛呀', '收到老板🫡', '痒痒的哈哈']
const DRAG_QUIPS = ['哎呀起飞啦✈️', '老板轻点拎~', '高空巡检中🔭', '我要降落哪呀?']
const LAND_QUIPS = ['安全着陆!✨', '稳稳站住~', '新位置不错!']
const SPIN_QUIPS = ['原地转圈圈🎉', '芜湖起飞!!✨', '快乐加倍🎵']
const TREAT_CHASE_QUIPS = ['有加餐!!', '冲鸭抢零食💨', '我的我的!', '好香呀✨']
const TREAT_EAT_QUIPS = ['满血复活☕', '好好吃!!✨', '动力+100%⚡', '谢谢老板❤️']

const PAIR_BANTERS: readonly [string, string][] = [
  ['这 bug 好顽固…', '别慌我带工具了🔧'],
  ['进度咋样啦?', '稳稳拿捏⚡'],
  ['喝杯冰美式吗?', '双倍浓缩!!☕'],
  ['单测全绿了吗?', '马上跑完✨'],
  ['老板在看我们👀', '假装很忙的样子💻'],
  ['今天下班吃啥?', '加个鸡腿🍗'],
]

function isRobotModelKind(val: unknown): val is RobotModelKind {
  return typeof val === 'string' && (ALL_ROBOT_MODELS as readonly string[]).includes(val)
}

function readStoredSkins(): Record<string, RobotModelKind> {
  if (typeof localStorage === 'undefined') return {}
  try {
    const raw = localStorage.getItem(SKIN_OVERRIDE_STORAGE_KEY)
    if (!raw) return {}
    const parsed = JSON.parse(raw)
    if (!parsed || typeof parsed !== 'object') return {}
    const out: Record<string, RobotModelKind> = {}
    for (const [k, v] of Object.entries(parsed)) {
      if (isRobotModelKind(v)) out[k] = v
    }
    return out
  } catch {
    return {}
  }
}

function writeStoredSkins(skins: Record<string, RobotModelKind>): void {
  if (typeof localStorage === 'undefined') return
  try {
    localStorage.setItem(SKIN_OVERRIDE_STORAGE_KEY, JSON.stringify(skins))
  } catch {}
}

function readStoredPaused(): boolean {
  if (typeof localStorage === 'undefined') return false
  try {
    return localStorage.getItem(ROAM_PAUSED_STORAGE_KEY) === '1'
  } catch {
    return false
  }
}

function writeStoredPaused(paused: boolean): void {
  if (typeof localStorage === 'undefined') return
  try {
    localStorage.setItem(ROAM_PAUSED_STORAGE_KEY, paused ? '1' : '0')
  } catch {}
}

function isActivelyWorkingState(state: CollabState): boolean {
  return state === 'working' || state === 'approval'
}

function preferredRoleRobotKind(unit: CollabUnit): RobotModelKind | null {
  const hint = `${unit.role} ${unit.name}`
  if (/image|design|ui|art|css|stitch|video|blender|3d|生图|设计|美工|视频|剧场|画/i.test(hint)) {
    return 'stella_classic'
  }
  if (/research|explore|search|scout|investigat|调研|检索|分析|侦察/i.test(hint)) {
    return 'sora'
  }
  if (/review|audit|doc|plan|write|digest|meeting|审查|文档|复盘|写作|会议/i.test(hint)) {
    return 'mochi'
  }
  if (/build|test|code|fix|debug|dev|backend|frontend|runner|monitor|watch|guard|ci|ops|deploy|alert|编译|测试|开发|工程|单测|巡检|监控|部署|值守/i.test(hint)) {
    return 'kuro'
  }
  return null
}

function hashIndex(seed: string, length: number): number {
  let h = 0
  for (let i = 0; i < seed.length; i++) {
    h = (h * 31 + seed.charCodeAt(i)) | 0
  }
  return Math.abs(h) % Math.max(1, length)
}

function resolveRobotModelKind(agentKind?: string): RobotModelKind {
  const k = (agentKind || '').toLowerCase()
  if (k === 'antigravity' || k === 'antigravity-ssh' || k.includes('agy')) return 'stella'
  if (k === 'codex') return 'kuro'
  if (k === 'hermes') return 'sora'
  return 'mochi'
}

function assignRoomRobotModels(
  units: readonly CollabUnit[],
  overrides: Record<string, RobotModelKind>,
): Record<string, RobotModelKind> {
  const assigned: Record<string, RobotModelKind> = {}
  const used = new Set<RobotModelKind>()

  for (const unit of units) {
    const picked = overrides[unit.id]
    if (picked && isRobotModelKind(picked)) {
      assigned[unit.id] = picked
      used.add(picked)
    }
  }

  const boss = units[0]
  if (boss && !assigned[boss.id]) {
    const base = resolveRobotModelKind(boss.agentKind)
    assigned[boss.id] = base
    used.add(base)
  }

  for (const unit of units) {
    if (assigned[unit.id]) continue
    const base = resolveRobotModelKind(unit.agentKind)
    if (unit.agentKind && !used.has(base)) {
      assigned[unit.id] = base
      used.add(base)
      continue
    }
    const rolePick = preferredRoleRobotKind(unit)
    if (rolePick && !used.has(rolePick)) {
      assigned[unit.id] = rolePick
      used.add(rolePick)
      continue
    }
    const start = hashIndex(unit.id, VARIANT_POOL.length)
    let chosen: RobotModelKind = VARIANT_POOL[start]
    for (let offset = 0; offset < VARIANT_POOL.length; offset += 1) {
      const candidate = VARIANT_POOL[(start + offset) % VARIANT_POOL.length]
      if (!used.has(candidate)) {
        chosen = candidate
        break
      }
    }
    assigned[unit.id] = chosen
    used.add(chosen)
  }

  return assigned
}

function shortBotName(name: string, max = 10): string {
  const clean = name.trim()
  if (clean.length <= max) return clean
  return `${clean.slice(0, max - 1).trimEnd()}…`
}

function asAgentKind(kind?: string): AgentKind | undefined {
  if (!kind || kind === 'agent') return undefined
  return kind as AgentKind
}

function resolveRobotSpriteState(
  state: CollabState,
  excited: boolean,
): RobotSpriteState {
  if (excited || state === 'done') return 'happy'
  if (state === 'approval') return 'approval'
  if (state === 'working') return 'working'
  return 'idle'
}

function actorBoxSize(variant: ActorVariant): { w: number; h: number } {
  if (variant === 'boss') return { w: 156, h: 148 }
  if (variant === 'peer') return { w: 144, h: 122 }
  return { w: 144, h: 132 }
}

const FALLBACK_STAGE_GEOMETRY: StageGeometry = {
  w: 1440,
  h: 760,
  contentLeft: 80,
  contentRight: 1360,
  rightLimit: 1428,
  composerTop: 600,
  measured: false,
}

function sameStageGeometry(a: StageGeometry, b: StageGeometry): boolean {
  return (
    a.measured === b.measured &&
    Math.round(a.w) === Math.round(b.w) &&
    Math.round(a.h) === Math.round(b.h) &&
    Math.round(a.contentLeft) === Math.round(b.contentLeft) &&
    Math.round(a.contentRight) === Math.round(b.contentRight) &&
    Math.round(a.rightLimit) === Math.round(b.rightLimit) &&
    Math.round(a.composerTop) === Math.round(b.composerTop)
  )
}

function measureStageGeometry(stageEl: HTMLElement): StageGeometry | null {
  const stageRect = stageEl.getBoundingClientRect()
  if (stageRect.width <= 0 || stageRect.height <= 0) return null

  const w = stageRect.width
  const h = stageRect.height
  const host = stageEl.parentElement || stageEl

  let contentLeft = Math.max(12, (w - Math.min(w - 64, 1280)) / 2)
  let contentRight = Math.min(w - 12, contentLeft + Math.min(w - 64, 1280))
  let composerTop = Math.max(120, h - 168)

  const transcriptInner = host.querySelector<HTMLElement>('.transcript-inner')
  const composerCard = host.querySelector<HTMLElement>('.composer-card')
  const minimapRail = host.querySelector<HTMLElement>('.turn-minimap-rail')

  const measuredRects: DOMRect[] = []
  if (transcriptInner) {
    const r = transcriptInner.getBoundingClientRect()
    if (r.width > 40) measuredRects.push(r)
  }
  if (composerCard) {
    const r = composerCard.getBoundingClientRect()
    if (r.width > 40) {
      measuredRects.push(r)
      composerTop = Math.max(100, r.top - stageRect.top)
    }
  }
  if (measuredRects.length > 0) {
    contentLeft = Math.max(0, Math.min(...measuredRects.map((r) => r.left - stageRect.left)))
    contentRight = Math.min(w, Math.max(...measuredRects.map((r) => r.right - stageRect.left)))
  }

  let rightLimit = w - 12
  if (minimapRail) {
    const mr = minimapRail.getBoundingClientRect()
    if (mr.width > 0) {
      const beforeMinimap = mr.left - stageRect.left - 8
      if (beforeMinimap > contentRight + 80) {
        rightLimit = beforeMinimap
      }
    }
  }

  return {
    w,
    h,
    contentLeft,
    contentRight,
    rightLimit,
    composerTop,
    measured: true,
  }
}

function computeWhitespaceZones(
  geom: StageGeometry,
  boxW: number,
  boxH: number,
): { right: RoamZone; left: RoamZone | null } {
  const minY = 28
  const maxY = Math.max(minY + 18, geom.h - boxH - 72)

  // Real right whitespace between chat content and minimap/right window edge
  const rightGapMinX = geom.contentRight + 10
  const rightGapMaxX = geom.rightLimit - boxW
  const rightClear = rightGapMaxX >= rightGapMinX

  const rightZone: RoamZone = rightClear
    ? {
        side: 'right',
        minX: rightGapMinX,
        maxX: rightGapMaxX,
        minY,
        maxY,
        clear: true,
      }
    : {
        // Narrow fallback: hug the outermost right edge & stay above composer
        side: 'right',
        minX: Math.max(10, geom.rightLimit - boxW - 10),
        maxX: Math.max(10, geom.rightLimit - boxW),
        minY,
        maxY: Math.max(minY + 12, Math.min(maxY, geom.composerTop - boxH - 12)),
        clear: false,
      }

  // Real left whitespace between left edge and chat content (used as overflow when spacious)
  const leftGapMinX = 14
  const leftGapMaxX = geom.contentLeft - boxW - 10
  const leftZone: RoamZone | null =
    leftGapMaxX >= leftGapMinX
      ? {
          side: 'left',
          minX: leftGapMinX,
          maxX: leftGapMaxX,
          minY,
          maxY,
          clear: true,
        }
      : null

  return { right: rightZone, left: leftZone }
}

function chooseZoneForActor(
  geom: StageGeometry,
  boxW: number,
  boxH: number,
  index: number,
  preferredSide?: 'right' | 'left',
): RoamZone {
  const { right, left } = computeWhitespaceZones(geom, boxW, boxH)
  if (preferredSide === 'left' && left) return left
  if (preferredSide === 'right' && right.clear) return right
  if (right.clear) {
    // Balance 3rd+ bots into spacious left whitespace so neither side feels crowded
    if (left && index >= 2 && index % 2 === 0) return left
    return right
  }
  if (left) return left
  return right
}

function isInsideZone(x: number, y: number, zone: RoamZone, pad = 10): boolean {
  return (
    x >= zone.minX - pad &&
    x <= zone.maxX + pad &&
    y >= zone.minY - pad &&
    y <= zone.maxY + pad
  )
}

export interface ActorRectSlot {
  id: string
  x: number
  y: number
  w: number
  h: number
  bounds: { minX: number; maxX: number; minY: number; maxY: number }
  locked?: boolean
}

interface OccupiedBox {
  x: number
  y: number
  w: number
  h: number
}

const ACTOR_SEP_PAD = 12

function boxesOverlap(
  ax: number,
  ay: number,
  aw: number,
  ah: number,
  bx: number,
  by: number,
  bw: number,
  bh: number,
  pad = ACTOR_SEP_PAD,
): boolean {
  const dx = Math.abs(ax + aw * 0.5 - (bx + bw * 0.5))
  const dy = Math.abs(ay + ah * 0.5 - (by + bh * 0.5))
  return dx < (aw + bw) * 0.5 + pad && dy < (ah + bh) * 0.5 + pad
}

/**
 * Multi-pass AABB separation that keeps every robot's full visual bounding box
 * (speech bubble + 3D figurine + nameplate) clear of neighbors while remaining
 * strictly inside each robot's allowed whitespace bounds.
 */
export function resolveActorOverlaps(
  slots: ActorRectSlot[],
  opts: { passes?: number; pad?: number; maxStep?: number } = {},
): void {
  const passes = opts.passes ?? 10
  const pad = opts.pad ?? ACTOR_SEP_PAD
  const maxStep = opts.maxStep ?? Number.POSITIVE_INFINITY

  for (let pass = 0; pass < passes; pass += 1) {
    let movedAny = false
    for (let i = 0; i < slots.length; i += 1) {
      for (let j = i + 1; j < slots.length; j += 1) {
        const a = slots[i]
        const b = slots[j]
        if (a.locked && b.locked) continue

        const dx = a.x + a.w * 0.5 - (b.x + b.w * 0.5)
        const dy = a.y + a.h * 0.5 - (b.y + b.h * 0.5)
        const reqX = (a.w + b.w) * 0.5 + pad
        const reqY = (a.h + b.h) * 0.5 + pad
        const penX = reqX - Math.abs(dx)
        const penY = reqY - Math.abs(dy)
        if (penX <= 0 || penY <= 0) continue

        movedAny = true
        // In narrow vertical whitespace corridors where two bots cannot stand side-by-side,
        // always separate along Y so neither bot gets pinned against a corridor edge.
        const combinedSpanX =
          Math.max(a.bounds.maxX, b.bounds.maxX) - Math.min(a.bounds.minX, b.bounds.minX)
        const canFitSideBySide = combinedSpanX >= reqX * 0.92
        const pushVertically = !canFitSideBySide || penY <= penX

        const weightA = a.locked ? 0 : b.locked ? 1 : 0.5
        const weightB = b.locked ? 0 : a.locked ? 1 : 0.5

        if (pushVertically) {
          const dir = dy === 0 ? (i < j ? -1 : 1) : Math.sign(dy)
          const totalPush = Math.min(penY + 1, maxStep)
          const nextAY = a.y + dir * totalPush * weightA
          const nextBY = b.y - dir * totalPush * weightB
          const clampedAY = Math.min(Math.max(a.bounds.minY, nextAY), a.bounds.maxY)
          const clampedBY = Math.min(Math.max(b.bounds.minY, nextBY), b.bounds.maxY)
          const remA = nextAY - clampedAY
          const remB = nextBY - clampedBY
          a.y = Math.min(Math.max(a.bounds.minY, clampedAY - (a.locked ? 0 : remB)), a.bounds.maxY)
          b.y = Math.min(Math.max(b.bounds.minY, clampedBY - (b.locked ? 0 : remA)), b.bounds.maxY)
        } else {
          const dir = dx === 0 ? (i < j ? -1 : 1) : Math.sign(dx)
          const totalPush = Math.min(penX + 1, maxStep)
          const nextAX = a.x + dir * totalPush * weightA
          const nextBX = b.x - dir * totalPush * weightB
          const clampedAX = Math.min(Math.max(a.bounds.minX, nextAX), a.bounds.maxX)
          const clampedBX = Math.min(Math.max(b.bounds.minX, nextBX), b.bounds.maxX)
          const remA = nextAX - clampedAX
          const remB = nextBX - clampedBX
          a.x = Math.min(Math.max(a.bounds.minX, clampedAX - (a.locked ? 0 : remB)), a.bounds.maxX)
          b.x = Math.min(Math.max(b.bounds.minX, clampedBX - (b.locked ? 0 : remA)), b.bounds.maxX)
        }
      }
    }
    if (!movedAny) break
  }
}

function pickClearWaypoint(
  bounds: { minX: number; maxX: number; minY: number; maxY: number },
  boxW: number,
  boxH: number,
  currentX: number,
  currentY: number,
  obstacles: OccupiedBox[],
): { x: number; y: number } {
  const spanX = Math.max(0, bounds.maxX - bounds.minX)
  const spanY = Math.max(0, bounds.maxY - bounds.minY)
  const pad = ACTOR_SEP_PAD + 8

  let bestPoint: { x: number; y: number } | null = null
  let bestScore = -Number.POSITIVE_INFINITY

  const evaluate = (x: number, y: number) => {
    let minClearance = Number.POSITIVE_INFINITY
    let overlapsAny = false
    for (const obs of obstacles) {
      const dx = Math.abs(x + boxW * 0.5 - (obs.x + obs.w * 0.5))
      const dy = Math.abs(y + boxH * 0.5 - (obs.y + obs.h * 0.5))
      const gapX = dx - ((boxW + obs.w) * 0.5 + pad)
      const gapY = dy - ((boxH + obs.h) * 0.5 + pad)
      const sep = Math.max(gapX, gapY)
      if (gapX < 0 && gapY < 0) {
        overlapsAny = true
      }
      if (sep < minClearance) {
        minClearance = sep
      }
    }
    const moveDist = Math.hypot(x - currentX, y - currentY)
    const distBonus = moveDist >= 56 ? 24 : moveDist * 0.35
    const score =
      (overlapsAny ? -10_000 : 0) +
      Math.min(Number.isFinite(minClearance) ? minClearance : 160, 160) +
      distBonus
    if (score > bestScore) {
      bestScore = score
      bestPoint = { x, y }
    }
  }

  // Random samples preserve playful organic strolling
  for (let attempt = 0; attempt < 24; attempt += 1) {
    evaluate(bounds.minX + Math.random() * spanX, bounds.minY + Math.random() * spanY)
  }
  // Structured grid guarantees finding clear slots in narrow corridors
  const rows = 6
  const cols = spanX > 60 ? 3 : 1
  for (let r = 0; r < rows; r += 1) {
    const fy = r / (rows - 1)
    for (let c = 0; c < cols; c += 1) {
      const fx = cols === 1 ? 0.5 : c / (cols - 1)
      evaluate(bounds.minX + spanX * fx, bounds.minY + spanY * fy)
    }
  }

  return bestPoint ?? { x: bounds.minX + spanX * 0.5, y: bounds.minY + spanY * 0.5 }
}

function collectOtherObstacles(
  entries: Array<{ unit: CollabUnit; variant: ActorVariant }>,
  bodies: Map<string, RoamBody>,
  selfId: string,
  includeTargets = true,
): OccupiedBox[] {
  const obstacles: OccupiedBox[] = []
  for (const entry of entries) {
    if (entry.unit.id === selfId) continue
    const other = bodies.get(entry.unit.id)
    if (!other) continue
    const { w, h } = actorBoxSize(entry.variant)
    obstacles.push({ x: other.x, y: other.y, w, h })
    if (includeTargets && Math.hypot(other.targetX - other.x, other.targetY - other.y) > 12) {
      obstacles.push({ x: other.targetX, y: other.targetY, w, h })
    }
  }
  return obstacles
}

const EMPTY_COLLAB_SESSIONS: readonly Session[] = []

function normalizeCollabWorkspace(raw?: string | null): string {
  return (raw || '').trim().replace(/\\/g, '/').replace(/\/+$/, '').toLowerCase()
}

export const AgentCollabStage = memo(function AgentCollabStage({
  session,
  agent,
  agents,
  allSessions: externalAllSessions,
  tasks,
  messages,
  swarm,
  swarmSupported = false,
  swarmFetching = false,
  collapsed,
  onToggleCollapsed,
  onRefreshSwarm,
  onOpenSession,
  onOpenTask,
  onOpenSwarmPanel,
  onOpenMultiReview,
}: AgentCollabStageProps) {
  const [selectedId, setSelectedId] = useState<string | null>(null)
  const [pokedId, setPokedId] = useState<string | null>(null)
  const [spinningId, setSpinningId] = useState<string | null>(null)
  const [draggingId, setDraggingId] = useState<string | null>(null)
  const [landedId, setLandedId] = useState<string | null>(null)
  const [pokeCounts, setPokeCounts] = useState<Record<string, number>>({})
  const [moodTick, setMoodTick] = useState(0)
  const [treat, setTreat] = useState<DroppedTreat | null>(null)
  const [coffeeWave, setCoffeeWave] = useState(0)
  const [banter, setBanter] = useState<ActiveBanter | null>(null)
  const [openingId, setOpeningId] = useState<string | null>(null)
  const [arcadeTarget, setArcadeTarget] = useState<{
    id: string
    name: string
    agentLabel: string
    modelKind: RobotModelKind
  } | null>(null)
  const [roamPaused, setRoamPaused] = useState<boolean>(readStoredPaused)
  const [skinOverrides, setSkinOverrides] = useState<Record<string, RobotModelKind>>(readStoredSkins)
  const [stageGeom, setStageGeom] = useState<StageGeometry>(FALLBACK_STAGE_GEOMETRY)

  const stageRef = useRef<HTMLDivElement | null>(null)
  const actorElMapRef = useRef<Map<string, HTMLDivElement>>(new Map())
  const bodiesRef = useRef<Map<string, RoamBody>>(new Map())
  const dragSessionRef = useRef<{
    id: string
    pointerId: number
    startClientX: number
    startClientY: number
    originX: number
    originY: number
    moved: boolean
    boxW: number
    boxH: number
  } | null>(null)
  const suppressNextClickRef = useRef<string | null>(null)

  const pokeTimerRef = useRef<number | null>(null)
  const spinTimerRef = useRef<number | null>(null)
  const landTimerRef = useRef<number | null>(null)
  const coffeeTimerRef = useRef<number | null>(null)
  const treatTimerRef = useRef<number | null>(null)
  const banterTimerRef = useRef<number | null>(null)
  const treatSeqRef = useRef(0)

  const [dockExpanded, setDockExpanded] = useState(false)
  const dockCollapseTimerRef = useRef<number | null>(null)
  const dockRef = useRef<HTMLDivElement | null>(null)

  const handleDockMouseEnter = useCallback(() => {
    if (dockCollapseTimerRef.current) {
      window.clearTimeout(dockCollapseTimerRef.current)
      dockCollapseTimerRef.current = null
    }
    setDockExpanded(true)
  }, [])

  const handleDockMouseLeave = useCallback(() => {
    if (dockCollapseTimerRef.current) {
      window.clearTimeout(dockCollapseTimerRef.current)
    }
    dockCollapseTimerRef.current = window.setTimeout(() => {
      dockCollapseTimerRef.current = null
      setDockExpanded(false)
    }, 260)
  }, [])

  const handleDockStatusToggle = useCallback(() => {
    if (dockCollapseTimerRef.current) {
      window.clearTimeout(dockCollapseTimerRef.current)
      dockCollapseTimerRef.current = null
    }
    setDockExpanded((prev) => !prev)
  }, [])

  useEffect(() => {
    if (!dockExpanded) return
    const handlePointerDownOutside = (event: PointerEvent) => {
      const target = event.target as Node | null
      if (dockRef.current && target && !dockRef.current.contains(target)) {
        setDockExpanded(false)
      }
    }
    const handleKeyDown = (event: KeyboardEvent) => {
      if (event.key === 'Escape') {
        setDockExpanded(false)
      }
    }
    window.addEventListener('pointerdown', handlePointerDownOutside)
    window.addEventListener('keydown', handleKeyDown)
    return () => {
      window.removeEventListener('pointerdown', handlePointerDownOutside)
      window.removeEventListener('keydown', handleKeyDown)
    }
  }, [dockExpanded])

  useEffect(() => {
    return () => {
      if (pokeTimerRef.current) window.clearTimeout(pokeTimerRef.current)
      if (spinTimerRef.current) window.clearTimeout(spinTimerRef.current)
      if (landTimerRef.current) window.clearTimeout(landTimerRef.current)
      if (coffeeTimerRef.current) window.clearTimeout(coffeeTimerRef.current)
      if (treatTimerRef.current) window.clearTimeout(treatTimerRef.current)
      if (banterTimerRef.current) window.clearTimeout(banterTimerRef.current)
      if (dockCollapseTimerRef.current) window.clearTimeout(dockCollapseTimerRef.current)
    }
  }, [])

  // Subscribe only to sessions that can participate in this session's collab topology
  // (self, parent/children, delegation/handoff peers, or active/same-workspace sessions),
  // avoiding O(N) re-computation across 1000+ unrelated sessions on every store update.
  const currentWorkspaceNorm = normalizeCollabWorkspace(session.workspace)
  const relevantStoreSessions = useAstrorderStore(
    useShallow((state): readonly Session[] => {
      if (externalAllSessions !== undefined) return EMPTY_COLLAB_SESSIONS
      const out: Session[] = []
      const selfId = session.id
      const parentId = session.parent_session_id
      const handoffFromId = session.handoff_from_session_id
      for (const s of Object.values(state.sessions)) {
        if (
          s.id === selfId ||
          s.parent_session_id === selfId ||
          (parentId && (s.id === parentId || s.parent_session_id === parentId)) ||
          (handoffFromId && s.id === handoffFromId) ||
          s.handoff_from_session_id === selfId ||
          s.status === 'running' ||
          s.status === 'waiting_approval' ||
          (currentWorkspaceNorm !== '' && normalizeCollabWorkspace(s.workspace) === currentWorkspaceNorm)
        ) {
          out.push(s)
        }
      }
      return out
    }),
  )
  const effectiveSessions = externalAllSessions ?? relevantStoreSessions
  const deferredMessages = useDeferredValue(messages)

  const model = useMemo(
    () =>
      buildAgentCollabModel({
        session,
        agent,
        agents,
        allSessions: effectiveSessions,
        tasks,
        messages: deferredMessages,
        swarm,
      }),
    [agent, agents, deferredMessages, effectiveSessions, session, swarm, tasks],
  )

  // Only show subagents & peers that are ACTIVELY working or awaiting approval!
  const activeWorkers = useMemo(
    () => model.collaborators.filter((u) => isActivelyWorkingState(u.state)).slice(0, 6),
    [model.collaborators],
  )
  const activePeers = useMemo(
    () => model.projectPeers.filter((u) => isActivelyWorkingState(u.state)).slice(0, 3),
    [model.projectPeers],
  )

  const stageRoster = useMemo<Array<{ unit: CollabUnit; variant: ActorVariant }>>(
    () => [
      { unit: model.coordinator, variant: 'boss' },
      ...activeWorkers.map((unit) => ({ unit, variant: 'worker' as const })),
      ...activePeers.map((unit) => ({ unit, variant: 'peer' as const })),
    ],
    [activePeers, activeWorkers, model.coordinator],
  )

  const allUnits = useMemo<CollabUnit[]>(
    () => stageRoster.map((entry) => entry.unit),
    [stageRoster],
  )

  const roomModels = useMemo(
    () => assignRoomRobotModels(allUnits, skinOverrides),
    [allUnits, skinOverrides],
  )

  // Clear selection if a worker finishes and leaves the stage
  useEffect(() => {
    if (selectedId && !allUnits.some((u) => u.id === selectedId)) {
      setSelectedId(null)
    }
  }, [allUnits, selectedId])

  // Close mini-card on Escape key or clicking outside the card and robots
  useEffect(() => {
    if (!selectedId) return
    const onKeyDown = (event: KeyboardEvent) => {
      if (event.key === 'Escape') {
        setSelectedId(null)
      }
    }
    const onPointerDown = (event: PointerEvent) => {
      const target = event.target as HTMLElement | null
      if (!target) return
      if (target.closest('.acs-mini-card') || target.closest('.acs-actor')) return
      setSelectedId(null)
    }
    window.addEventListener('keydown', onKeyDown)
    document.addEventListener('pointerdown', onPointerDown)
    return () => {
      window.removeEventListener('keydown', onKeyDown)
      document.removeEventListener('pointerdown', onPointerDown)
    }
  }, [selectedId])

  const hasMinimap = messages.length >= 2
  const stageGeomMeasuredRef = useRef(false)
  stageGeomMeasuredRef.current = stageGeom.measured

  // Measure real DOM whitespace (stage, transcript column, composer, minimap).
  // Measure once synchronously on very first mount so initial spawn lands strictly
  // inside real measured whitespace; debounce all subsequent ResizeObserver/resize
  // and session-switch measurements by 150ms + rAF (and skip when hidden) to
  // eliminate repeated forced layouts during typing/streaming.
  useLayoutEffect(() => {
    const el = stageRef.current
    if (!el || collapsed) return

    let pendingRaf = 0
    let debounceTimer: number | null = null
    const updateMeasurement = () => {
      pendingRaf = 0
      if (typeof document !== 'undefined' && document.hidden) return
      const next = measureStageGeometry(el)
      if (!next) return
      stageGeomMeasuredRef.current = true
      setStageGeom((prev) => (sameStageGeometry(prev, next) ? prev : next))
    }
    const scheduleImmediateRaf = () => {
      if (pendingRaf) return
      pendingRaf = window.requestAnimationFrame(updateMeasurement)
    }
    const scheduleDebounced = () => {
      if (typeof document !== 'undefined' && document.hidden) return
      if (debounceTimer !== null) return
      debounceTimer = window.setTimeout(() => {
        debounceTimer = null
        scheduleImmediateRaf()
      }, 150)
    }

    if (!stageGeomMeasuredRef.current) {
      updateMeasurement()
    } else {
      scheduleDebounced()
    }
    window.addEventListener('resize', scheduleDebounced, { passive: true })

    if (typeof ResizeObserver === 'undefined') {
      return () => {
        if (pendingRaf) window.cancelAnimationFrame(pendingRaf)
        if (debounceTimer !== null) window.clearTimeout(debounceTimer)
        window.removeEventListener('resize', scheduleDebounced)
      }
    }

    const ro = new ResizeObserver(scheduleDebounced)
    ro.observe(el)
    const host = el.parentElement
    if (host) {
      const composerCard = host.querySelector<HTMLElement>('.composer-card')
      const minimapRail = host.querySelector<HTMLElement>('.turn-minimap-rail')
      if (composerCard) ro.observe(composerCard)
      if (minimapRail) ro.observe(minimapRail)
    }

    return () => {
      if (pendingRaf) window.cancelAnimationFrame(pendingRaf)
      if (debounceTimer !== null) window.clearTimeout(debounceTimer)
      window.removeEventListener('resize', scheduleDebounced)
      ro.disconnect()
    }
  }, [collapsed, hasMinimap, session.id])

  // Preload happy sprite variants so poke/treat/drag reactions switch instantaneously
  const visibleKindsKey = useMemo(() => {
    const kinds = new Set<RobotModelKind>()
    for (const unit of allUnits) {
      kinds.add(roomModels[unit.id] || resolveRobotModelKind(unit.agentKind))
    }
    return [...kinds].sort().join(',')
  }, [allUnits, roomModels])

  useEffect(() => {
    if (collapsed || typeof Image === 'undefined') return
    for (const kind of visibleKindsKey.split(',').filter(Boolean) as RobotModelKind[]) {
      for (const src of getLive2DCharacterLayerUrls(kind)) {
        const preload = new Image()
        preload.src = src
      }
    }
  }, [collapsed, visibleKindsKey])

  // Initialize & relocate physics bodies into real open whitespace before paint
  useLayoutEffect(() => {
    const bodies = bodiesRef.current
    const activeIds = new Set(stageRoster.map((entry) => entry.unit.id))

    for (const key of Array.from(bodies.keys())) {
      if (!activeIds.has(key)) bodies.delete(key)
    }

    const layoutSlots: ActorRectSlot[] = []

    stageRoster.forEach(({ unit, variant }, idx) => {
      const { w: boxW, h: boxH } = actorBoxSize(variant)
      const existing = bodies.get(unit.id)
      const zone = chooseZoneForActor(stageGeom, boxW, boxH, idx, existing?.pinnedSide)

      if (!existing) {
        // Spawn strictly inside open whitespace margins, avoiding already-placed bots
        const obstacles = collectOtherObstacles(stageRoster, bodies, unit.id, false)
        const total = Math.max(1, stageRoster.length)
        const fracY = total === 1 ? 0.34 : 0.12 + (idx / Math.max(1, total - 1)) * 0.72
        const staggerX = total === 1 ? 0.5 : idx % 2 === 0 ? 0.68 : 0.22
        let initX = zone.minX + (zone.maxX - zone.minX) * staggerX
        let initY = zone.minY + (zone.maxY - zone.minY) * fracY
        if (obstacles.some((o) => boxesOverlap(initX, initY, boxW, boxH, o.x, o.y, o.w, o.h))) {
          const clearSpot = pickClearWaypoint(zone, boxW, boxH, initX, initY, obstacles)
          initX = clearSpot.x
          initY = clearSpot.y
        }
        const nextWp = pickClearWaypoint(zone, boxW, boxH, initX, initY, obstacles)
        bodies.set(unit.id, {
          x: initX,
          y: initY,
          targetX: nextWp.x,
          targetY: nextWp.y,
          facing: zone.side === 'right' ? -1 : 1,
          moving: false,
          waitSec: 0.9 + (idx % 3) * 0.65,
          speed: unit.state === 'working' ? 40 : 24,
          homeReturnSec: 0,
          dragging: false,
          zoneSide: zone.side,
        })
      } else {
        existing.speed = unit.state === 'working' ? 40 : 24
        existing.zoneSide = zone.side
        if (!existing.dragging) {
          // If first real layout measurement or resize left a non-dragged bot over chat text, relocate into open whitespace!
          if (stageGeom.measured && existing.homeReturnSec === 0 && !isInsideZone(existing.x, existing.y, zone, 12)) {
            const relY = Math.min(1, Math.max(0, (existing.y - zone.minY) / Math.max(1, zone.maxY - zone.minY)))
            const staggerX = stageRoster.length === 1 ? 0.5 : idx % 2 === 0 ? 0.68 : 0.22
            existing.x = zone.minX + (zone.maxX - zone.minX) * staggerX
            existing.y = zone.minY + (zone.maxY - zone.minY) * relY
            const obstacles = collectOtherObstacles(stageRoster, bodies, unit.id, false)
            const nextWp = pickClearWaypoint(zone, boxW, boxH, existing.x, existing.y, obstacles)
            existing.targetX = nextWp.x
            existing.targetY = nextWp.y
            existing.facing = zone.side === 'right' ? -1 : 1
          } else {
            existing.x = Math.min(Math.max(8, existing.x), Math.max(8, stageGeom.w - boxW - 8))
            existing.y = Math.min(Math.max(16, existing.y), Math.max(16, stageGeom.h - boxH - 16))
          }
        }
      }

      const body = bodies.get(unit.id)
      if (body) {
        const stayInsideWhitespace = body.homeReturnSec === 0 && isInsideZone(body.x, body.y, zone, 22)
        layoutSlots.push({
          id: unit.id,
          x: body.x,
          y: body.y,
          w: boxW,
          h: boxH,
          bounds: stayInsideWhitespace
            ? zone
            : {
                minX: 8,
                maxX: Math.max(8, stageGeom.w - boxW - 8),
                minY: 16,
                maxY: Math.max(16, stageGeom.h - boxH - 64),
              },
          locked: body.dragging,
        })
      }
    })

    // Hard multi-pass AABB separation guarantees zero stacked bots right from frame 0
    resolveActorOverlaps(layoutSlots, { passes: 12, pad: ACTOR_SEP_PAD })

    for (const slot of layoutSlots) {
      const body = bodies.get(slot.id)
      const el = actorElMapRef.current.get(slot.id)
      if (body) {
        body.x = slot.x
        body.y = slot.y
      }
      if (el && body) {
        el.dataset.facing = body.facing === -1 ? 'left' : 'right'
        el.style.transform = `translate3d(${Math.round(body.x)}px, ${Math.round(body.y)}px, 0)`
      }
    }
  }, [stageGeom, stageRoster])

  // Periodic playful mood rotation & occasional 2-bot comedic office banter
  useEffect(() => {
    if (collapsed || roamPaused) return
    const timer = window.setInterval(() => {
      if (typeof document !== 'undefined' && document.hidden) return
      setMoodTick((prev) => prev + 1)

      if (allUnits.length >= 2 && !treat && Math.random() < 0.42) {
        const idxA = Math.floor(Math.random() * allUnits.length)
        let idxB = Math.floor(Math.random() * (allUnits.length - 1))
        if (idxB >= idxA) idxB += 1
        const a = allUnits[idxA]
        const b = allUnits[idxB]
        const [speakerLine, listenerLine] = PAIR_BANTERS[Math.floor(Math.random() * PAIR_BANTERS.length)]
        setBanter({
          speakerId: a.id,
          listenerId: b.id,
          speakerLine,
          listenerLine,
        })
        // Gently face each other when bantering
        const bodyA = bodiesRef.current.get(a.id)
        const bodyB = bodiesRef.current.get(b.id)
        if (bodyA && bodyB && !bodyA.dragging && !bodyB.dragging) {
          bodyA.waitSec = Math.max(bodyA.waitSec, 3.6)
          bodyB.waitSec = Math.max(bodyB.waitSec, 3.6)
          bodyA.facing = bodyB.x >= bodyA.x ? 1 : -1
          bodyB.facing = bodyA.x >= bodyB.x ? 1 : -1
        }
        if (banterTimerRef.current) window.clearTimeout(banterTimerRef.current)
        banterTimerRef.current = window.setTimeout(() => {
          setBanter(null)
        }, 4200)
      }
    }, 6800)

    return () => window.clearInterval(timer)
  }, [allUnits, collapsed, roamPaused, treat])

  // Smooth compositor-only 60fps autonomous roaming engine (zero React re-renders per frame!)
  useEffect(() => {
    if (collapsed || roamPaused) return
    if (
      typeof window !== 'undefined' &&
      typeof window.matchMedia === 'function' &&
      window.matchMedia('(prefers-reduced-motion: reduce)').matches
    ) {
      return
    }

    let rafId = 0
    let lastTs = performance.now()
    let treatArrivedCount = 0

    const step = (now: number) => {
      const dt = Math.min(0.05, Math.max(0.001, (now - lastTs) / 1000))
      lastTs = now

      if (typeof document === 'undefined' || !document.hidden) {
        const bodies = bodiesRef.current
        const entries = stageRoster
        const liveSlots: ActorRectSlot[] = []

        for (let i = 0; i < entries.length; i += 1) {
          const { unit, variant } = entries[i]
          const body = bodies.get(unit.id)
          const el = actorElMapRef.current.get(unit.id)
          if (!body || !el) continue

          const { w: boxW, h: boxH } = actorBoxSize(variant)
          const zone = chooseZoneForActor(stageGeom, boxW, boxH, i, body.pinnedSide)
          body.zoneSide = zone.side
          const stayInsideWhitespace =
            body.homeReturnSec === 0 && isInsideZone(body.x, body.y, zone, 22)
          const bounds = stayInsideWhitespace
            ? zone
            : {
                minX: 8,
                maxX: Math.max(8, stageGeom.w - boxW - 8),
                minY: 16,
                maxY: Math.max(16, stageGeom.h - boxH - 64),
              }

          if (body.dragging) {
            body.moving = false
            liveSlots.push({
              id: unit.id,
              x: body.x,
              y: body.y,
              w: boxW,
              h: boxH,
              bounds,
              locked: true,
            })
            continue
          }

          // Freeze selected bot politely so the mini-card stays rock-steady
          if (selectedId === unit.id) {
            body.moving = false
            liveSlots.push({
              id: unit.id,
              x: body.x,
              y: body.y,
              w: boxW,
              h: boxH,
              bounds,
              locked: true,
            })
            continue
          }

          // If a delicious treat is dropped, rush over and form a neat ring around it
          if (treat) {
            const offsetAngle = (i / Math.max(1, entries.length)) * Math.PI * 2
            const ringR = entries.length > 1 ? Math.max(86, boxW * 0.64) : 4
            const rawGoalX = treat.x - boxW * 0.5 + Math.cos(offsetAngle) * ringR
            const rawGoalY = treat.y - boxH * 0.54 + Math.sin(offsetAngle) * ringR * 0.85
            const goalX =
              zone.clear && isInsideZone(treat.x - boxW * 0.5, treat.y - boxH * 0.5, zone, 48)
                ? Math.min(Math.max(zone.minX, rawGoalX), zone.maxX)
                : Math.min(Math.max(8, rawGoalX), Math.max(8, stageGeom.w - boxW - 8))
            const goalY = Math.min(Math.max(zone.minY, rawGoalY), zone.maxY)
            const dx = goalX - body.x
            const dy = goalY - body.y
            const dist = Math.hypot(dx, dy)
            if (dist > 14) {
              const chaseSpeed = 108
              const stepDist = Math.min(dist, chaseSpeed * dt)
              body.x += (dx / dist) * stepDist
              body.y += (dy / dist) * stepDist
              body.moving = true
              if (Math.abs(dx) > 2) body.facing = dx < 0 ? -1 : 1
            } else {
              body.moving = false
              treatArrivedCount += 1
            }
          } else {
            // If user dropped the bot over the chat text, let it chill briefly then stroll back to whitespace
            if (body.homeReturnSec > 0) {
              body.homeReturnSec = Math.max(0, body.homeReturnSec - dt)
              if (body.homeReturnSec === 0) {
                const obstacles = collectOtherObstacles(entries, bodies, unit.id)
                const wp = pickClearWaypoint(zone, boxW, boxH, body.x, body.y, obstacles)
                body.targetX = wp.x
                body.targetY = wp.y
                body.waitSec = 0
              }
            }

            if (body.waitSec > 0) {
              body.waitSec = Math.max(0, body.waitSec - dt)
              body.moving = false
              if (body.waitSec === 0) {
                const obstacles = collectOtherObstacles(entries, bodies, unit.id)
                const wp = pickClearWaypoint(zone, boxW, boxH, body.x, body.y, obstacles)
                body.targetX = wp.x
                body.targetY = wp.y
              }
            } else {
              // If another bot now occupies our planned destination, immediately pick a clear one
              const currentObstacles = collectOtherObstacles(entries, bodies, unit.id, false)
              if (
                currentObstacles.some((obs) =>
                  boxesOverlap(body.targetX, body.targetY, boxW, boxH, obs.x, obs.y, obs.w, obs.h, ACTOR_SEP_PAD),
                )
              ) {
                const wp = pickClearWaypoint(
                  zone,
                  boxW,
                  boxH,
                  body.x,
                  body.y,
                  collectOtherObstacles(entries, bodies, unit.id, true),
                )
                body.targetX = wp.x
                body.targetY = wp.y
              }

              // Box-aware personal-space steering so strolling bots gracefully detour around buddies
              let repX = 0
              let repY = 0
              const steerPad = ACTOR_SEP_PAD + 20
              for (const obs of currentObstacles) {
                const cx = body.x + boxW * 0.5 - (obs.x + obs.w * 0.5)
                const cy = body.y + boxH * 0.5 - (obs.y + obs.h * 0.5)
                const reqX = (boxW + obs.w) * 0.5 + steerPad
                const reqY = (boxH + obs.h) * 0.5 + steerPad
                const penX = reqX - Math.abs(cx)
                const penY = reqY - Math.abs(cy)
                if (penX > 0 && penY > 0) {
                  const strength = Math.min(1, Math.min(penX / reqX, penY / reqY) * 2.4)
                  const push = 46 * strength
                  if (penY <= penX) {
                    repY += (cy === 0 ? (i % 2 === 0 ? -1 : 1) : Math.sign(cy)) * push
                  } else {
                    repX += (cx === 0 ? (i % 2 === 0 ? -1 : 1) : Math.sign(cx)) * push
                  }
                }
              }

              const dx = body.targetX - body.x
              const dy = body.targetY - body.y
              const dist = Math.hypot(dx, dy)

              if (dist < 10) {
                body.moving = false
                body.waitSec =
                  unit.state === 'working'
                    ? 1.5 + Math.random() * 2.2
                    : 2.8 + Math.random() * 3.8
              } else {
                const vx = (dx / dist) * body.speed + repX
                const vy = (dy / dist) * body.speed + repY

                body.x = Math.min(Math.max(bounds.minX, body.x + vx * dt), bounds.maxX)
                body.y = Math.min(Math.max(bounds.minY, body.y + vy * dt), bounds.maxY)
                body.moving = true
                if (Math.abs(vx) > 3) {
                  body.facing = vx < 0 ? -1 : 1
                }
              }
            }
          }

          liveSlots.push({
            id: unit.id,
            x: body.x,
            y: body.y,
            w: boxW,
            h: boxH,
            bounds,
            locked: false,
          })
        }

        // Smooth velocity-limited AABB relaxation runs EVERY frame (even for resting bots & treat gathers)
        resolveActorOverlaps(liveSlots, {
          passes: 4,
          pad: ACTOR_SEP_PAD,
          maxStep: Math.max(10, 220 * dt),
        })

        for (const slot of liveSlots) {
          const body = bodies.get(slot.id)
          const el = actorElMapRef.current.get(slot.id)
          if (!body || !el) continue
          const shifted = Math.hypot(slot.x - body.x, slot.y - body.y)
          body.x = slot.x
          body.y = slot.y
          if (!body.dragging && selectedId !== slot.id && shifted > 0.4) {
            body.moving = true
          }
          const nextMoving = body.moving ? 'true' : 'false'
          const nextFacing = body.facing === -1 ? 'left' : 'right'
          const nextTransform = `translate3d(${Math.round(body.x)}px, ${Math.round(body.y)}px, 0)`
          if (el.dataset.moving !== nextMoving) el.dataset.moving = nextMoving
          if (el.dataset.facing !== nextFacing) el.dataset.facing = nextFacing
          if (el.style.transform !== nextTransform) el.style.transform = nextTransform
        }

        // Trigger joyful celebration once bots converge on the treat
        if (treat && treatArrivedCount >= entries.length && coffeeWave === 0) {
          setCoffeeWave((prev) => prev + 1)
        }
      }

      rafId = window.requestAnimationFrame(step)
    }

    rafId = window.requestAnimationFrame(step)
    return () => window.cancelAnimationFrame(rafId)
  }, [collapsed, coffeeWave, roamPaused, selectedId, stageGeom, stageRoster, treat])

  const selectedEntry = useMemo(
    () => (selectedId ? stageRoster.find((entry) => entry.unit.id === selectedId) || null : null),
    [selectedId, stageRoster],
  )
  const selectedUnit = selectedEntry?.unit || null

  const handleTogglePaused = useCallback(() => {
    setRoamPaused((prev) => {
      const next = !prev
      writeStoredPaused(next)
      return next
    })
  }, [])

  const handlePokeActor = useCallback((unit: CollabUnit) => {
    if (suppressNextClickRef.current === unit.id) {
      suppressNextClickRef.current = null
      return
    }
    setSelectedId((prev) => (prev === unit.id ? null : unit.id))
    setPokedId(unit.id)
    setPokeCounts((prev) => ({ ...prev, [unit.id]: (prev[unit.id] || 0) + 1 }))
    if (pokeTimerRef.current) window.clearTimeout(pokeTimerRef.current)
    pokeTimerRef.current = window.setTimeout(() => {
      setPokedId((curr) => (curr === unit.id ? null : curr))
    }, 1900)
  }, [])

  const handleDoubleClickActor = useCallback((unit: CollabUnit) => {
    setSpinningId(unit.id)
    setPokedId(unit.id)
    setPokeCounts((prev) => ({ ...prev, [unit.id]: (prev[unit.id] || 0) + 1 }))
    if (spinTimerRef.current) window.clearTimeout(spinTimerRef.current)
    spinTimerRef.current = window.setTimeout(() => {
      setSpinningId((curr) => (curr === unit.id ? null : curr))
    }, 950)
    if (pokeTimerRef.current) window.clearTimeout(pokeTimerRef.current)
    pokeTimerRef.current = window.setTimeout(() => {
      setPokedId((curr) => (curr === unit.id ? null : curr))
    }, 1800)
  }, [])

  const handleActorPointerDown = useCallback(
    (unit: CollabUnit, variant: ActorVariant, event: ReactPointerEvent<HTMLButtonElement>) => {
      if (event.button !== 0) return
      const body = bodiesRef.current.get(unit.id)
      if (!body) return
      const { w: boxW, h: boxH } = actorBoxSize(variant)
      dragSessionRef.current = {
        id: unit.id,
        pointerId: event.pointerId,
        startClientX: event.clientX,
        startClientY: event.clientY,
        originX: body.x,
        originY: body.y,
        moved: false,
        boxW,
        boxH,
      }
      try {
        event.currentTarget.setPointerCapture(event.pointerId)
      } catch {
        // Ignore in synthetic jsdom pointer events.
      }
    },
    [],
  )

  const handleActorPointerMove = useCallback(
    (unit: CollabUnit, event: ReactPointerEvent<HTMLButtonElement>) => {
      const drag = dragSessionRef.current
      if (!drag || drag.id !== unit.id || drag.pointerId !== event.pointerId) return
      const dx = event.clientX - drag.startClientX
      const dy = event.clientY - drag.startClientY
      if (!drag.moved && Math.hypot(dx, dy) < 6) return

      const body = bodiesRef.current.get(unit.id)
      const el = actorElMapRef.current.get(unit.id)
      if (!body || !el) return

      if (!drag.moved) {
        drag.moved = true
        body.dragging = true
        setDraggingId(unit.id)
        setSelectedId((prev) => (prev === unit.id ? null : prev))
      }

      const nextX = Math.min(Math.max(8, drag.originX + dx), Math.max(8, stageGeom.w - drag.boxW - 8))
      const nextY = Math.min(Math.max(12, drag.originY + dy), Math.max(12, stageGeom.h - drag.boxH - 12))
      if (Math.abs(nextX - body.x) > 1.5) {
        body.facing = nextX < body.x ? -1 : 1
        el.dataset.facing = body.facing === -1 ? 'left' : 'right'
      }
      body.x = nextX
      body.y = nextY
      el.dataset.moving = 'false'
      el.style.transform = `translate3d(${Math.round(nextX)}px, ${Math.round(nextY)}px, 0)`
    },
    [stageGeom.h, stageGeom.w],
  )

  const finishActorDrag = useCallback(
    (unit: CollabUnit, event: ReactPointerEvent<HTMLButtonElement>) => {
      const drag = dragSessionRef.current
      if (!drag || drag.id !== unit.id || drag.pointerId !== event.pointerId) return
      dragSessionRef.current = null
      try {
        if (event.currentTarget.hasPointerCapture(event.pointerId)) {
          event.currentTarget.releasePointerCapture(event.pointerId)
        }
      } catch {
        // Ignore in synthetic environments.
      }
      if (!drag.moved) return

      const body = bodiesRef.current.get(unit.id)
      if (body) {
        body.dragging = false
        body.waitSec = 2.2
        const { right, left } = computeWhitespaceZones(stageGeom, drag.boxW, drag.boxH)
        const inRight = right.clear && isInsideZone(body.x, body.y, right, 16)
        const inLeft = Boolean(left && isInsideZone(body.x, body.y, left, 16))
        if (inLeft) {
          body.zoneSide = 'left'
          body.pinnedSide = 'left'
          body.homeReturnSec = 0
        } else if (inRight) {
          body.zoneSide = 'right'
          body.pinnedSide = 'right'
          body.homeReturnSec = 0
        } else {
          // Dropped over chat text -> chill briefly then stroll back to nearest open whitespace
          const returnSide =
            left && body.x + drag.boxW * 0.5 < stageGeom.w * 0.5 ? 'left' : 'right'
          body.zoneSide = returnSide
          body.pinnedSide = returnSide
          body.homeReturnSec = 5.5
        }
        body.targetX = body.x
        body.targetY = body.y
      }
      suppressNextClickRef.current = unit.id
      setDraggingId(null)
      setLandedId(unit.id)
      if (landTimerRef.current) window.clearTimeout(landTimerRef.current)
      landTimerRef.current = window.setTimeout(() => {
        setLandedId((curr) => (curr === unit.id ? null : curr))
      }, 1600)
    },
    [stageGeom],
  )

  function handleSelectSkin(unit: CollabUnit, next: RobotModelKind) {
    setSkinOverrides((prev) => {
      const updated = { ...prev, [unit.id]: next }
      writeStoredSkins(updated)
      return updated
    })
    setPokedId(unit.id)
    if (pokeTimerRef.current) window.clearTimeout(pokeTimerRef.current)
    pokeTimerRef.current = window.setTimeout(() => {
      setPokedId((curr) => (curr === unit.id ? null : curr))
    }, 1200)
  }

  function handleCycleSkin(unit: CollabUnit) {
    const current = roomModels[unit.id] || resolveRobotModelKind(unit.agentKind)
    const idx = ALL_ROBOT_MODELS.indexOf(current)
    const next = ALL_ROBOT_MODELS[(idx + 1) % ALL_ROBOT_MODELS.length]
    handleSelectSkin(unit, next)
  }

  function handleDropTreat() {
    treatSeqRef.current += 1
    const seq = treatSeqRef.current
    const choice = TREATS[(seq - 1) % TREATS.length]
    const { right, left } = computeWhitespaceZones(stageGeom, 56, 56)
    const zone = right.clear ? right : (left || right)
    const topLeftX = zone.minX + Math.random() * Math.max(1, zone.maxX - zone.minX)
    const topLeftY = zone.minY + 24 + Math.random() * Math.max(1, zone.maxY - zone.minY - 48)
    const tx = topLeftX + 28
    const ty = topLeftY + 28

    setTreat({ id: seq, emoji: choice.emoji, label: choice.label, x: tx, y: ty })
    setCoffeeWave(seq)
    setBanter(null)

    if (treatTimerRef.current) window.clearTimeout(treatTimerRef.current)
    treatTimerRef.current = window.setTimeout(() => {
      setTreat((curr) => (curr?.id === seq ? null : curr))
    }, 3400)

    if (coffeeTimerRef.current) window.clearTimeout(coffeeTimerRef.current)
    coffeeTimerRef.current = window.setTimeout(() => {
      setCoffeeWave(0)
    }, 3600)
  }

  async function handleEnterUnitSession(unit: CollabUnit) {
    const sid = unit.sessionId || unit.conversationId
    const aid = unit.agentId || session.agent_id
    if (!sid || !aid || openingId) return
    setOpeningId(unit.id)
    try {
      const storeHasSession = Boolean(useAstrorderStore.getState().sessions[scopeKey(aid, sid)])
      if (!unit.inCatalog && !storeHasSession) {
        try {
          await api.refreshSessionActivity(aid)
          const boot = await api.getBootstrap()
          useAstrorderStore.getState().hydrateBootstrap(boot)
        } catch {
          // Proceed directly; route handles hidden/ephemeral hydration.
        }
      }
      onOpenSession(aid, sid)
    } finally {
      setOpeningId(null)
    }
  }

  const pickActorBubble = (unit: CollabUnit): { text: string; tone: BubbleTone } => {
    const isDragging = draggingId === unit.id
    const isLanded = landedId === unit.id
    const isSpinning = spinningId === unit.id
    const isPoked = pokedId === unit.id

    if (isDragging) {
      return {
        text: DRAG_QUIPS[hashIndex(`${unit.id}:${moodTick}`, DRAG_QUIPS.length)],
        tone: 'cheer',
      }
    }
    if (isSpinning) {
      return {
        text: SPIN_QUIPS[hashIndex(`${unit.id}:${pokeCounts[unit.id] || 0}`, SPIN_QUIPS.length)],
        tone: 'cheer',
      }
    }
    if (isLanded) {
      return {
        text: LAND_QUIPS[hashIndex(`${unit.id}:${moodTick}`, LAND_QUIPS.length)],
        tone: 'cheer',
      }
    }
    if (treat) {
      const pool = coffeeWave > 0 ? TREAT_EAT_QUIPS : TREAT_CHASE_QUIPS
      return {
        text: pool[hashIndex(`${unit.id}:${treat.id}`, pool.length)],
        tone: 'cheer',
      }
    }
    if (coffeeWave > 0) {
      return {
        text: TREAT_EAT_QUIPS[hashIndex(`${unit.id}:${coffeeWave}`, TREAT_EAT_QUIPS.length)],
        tone: 'cheer',
      }
    }
    if (isPoked) {
      return {
        text: POKE_QUIPS[hashIndex(`${unit.id}:${pokeCounts[unit.id] || 0}`, POKE_QUIPS.length)],
        tone: 'cheer',
      }
    }
    if (banter?.speakerId === unit.id) {
      return { text: banter.speakerLine, tone: 'chat' }
    }
    if (banter?.listenerId === unit.id) {
      return { text: banter.listenerLine, tone: 'chat' }
    }
    if (unit.state === 'approval') {
      return {
        text: APPROVAL_QUIPS[hashIndex(`${unit.id}:${moodTick}`, APPROVAL_QUIPS.length)],
        tone: 'approval',
      }
    }
    if (unit.state === 'working') {
      const isResearch = /research|audit|review|调研|审查/i.test(`${unit.role} ${unit.name}`)
      const pool = isResearch ? RESEARCH_QUIPS : WORKING_QUIPS
      return {
        text: pool[hashIndex(`${unit.id}:${moodTick}`, pool.length)],
        tone: 'working',
      }
    }
    if (unit.state === 'failed') {
      return {
        text: FAILED_QUIPS[hashIndex(unit.id, FAILED_QUIPS.length)],
        tone: 'idle',
      }
    }
    return {
      text: IDLE_ROAM_QUIPS[hashIndex(`${unit.id}:${moodTick}`, IDLE_ROAM_QUIPS.length)],
      tone: 'idle',
    }
  }

  const totalLiveWorking =
    (model.coordinator.state === 'working' ? 1 : 0) +
    activeWorkers.length +
    activePeers.length
  const totalBotsInRoom = stageRoster.length
  const ledState: CollabState =
    totalLiveWorking > 0 ? 'working' : model.counts.approval > 0 ? 'approval' : 'waiting'

  if (collapsed) {
    return (
      <button
        type="button"
        className="agent-collab-reopen-tab"
        onClick={onToggleCollapsed}
        aria-label="展开工位小剧场"
        title="展开工位小剧场"
      >
        <span className="acs-led" data-state={ledState} aria-hidden="true" />
        <RobotIcon size={16} aria-hidden="true" />
        <span>工位</span>
        <span className={`acs-reopen-count${totalLiveWorking > 0 ? ' is-live' : ''}`}>
          {totalBotsInRoom}
        </span>
      </button>
    )
  }

  // Compute safe anchored coordinates for the floating mini-card next to the selected bot
  const miniCardPos = (() => {
    if (!selectedEntry) return null
    const body = bodiesRef.current.get(selectedEntry.unit.id)
    const { w: boxW, h: boxH } = actorBoxSize(selectedEntry.variant)
    const cardW = 248
    const cardH = 158
    const bx = body ? body.x : stageGeom.rightLimit - boxW
    const by = body ? body.y : 120
    const preferRight = body?.zoneSide === 'left' && bx + boxW + 12 + cardW <= stageGeom.w - 14
    const preferLeft = !preferRight && bx - cardW - 12 >= 14
    const x = preferLeft
      ? bx - cardW - 12
      : Math.min(Math.max(14, bx + boxW + 12), Math.max(14, stageGeom.w - cardW - 14))
    const y = Math.min(
      Math.max(16, by + boxH * 0.12),
      Math.max(16, stageGeom.h - cardH - 72),
    )
    return { x: Math.round(x), y: Math.round(y), side: preferLeft ? 'left' : 'right' }
  })()

  return (
    <div
      ref={stageRef}
      className="agent-collab-stage is-frameless"
      role="region"
      aria-label="工位小剧场"
      data-paused={roamPaused ? 'true' : 'false'}
    >
      {/* Dropped floating snack/coffee treat that attracts roaming robots */}
      {treat && (
        <div
          key={treat.id}
          className="acs-dropped-treat"
          style={{ transform: `translate3d(${Math.round(treat.x - 22)}px, ${Math.round(treat.y - 22)}px, 0)` }}
          aria-hidden="true"
        >
          <span className="acs-treat-body">
            <span className="acs-treat-emoji">{treat.emoji}</span>
            <span className="acs-treat-tag">{treat.label}</span>
          </span>
        </div>
      )}

      {/* Frameless freely-roaming Live2D companions */}
      {stageRoster.map(({ unit, variant }, idx) => {
        const isPoked = pokedId === unit.id
        const isSpinning = spinningId === unit.id
        const isDragging = draggingId === unit.id
        const isLanded = landedId === unit.id
        const isSelected = selectedId === unit.id
        const excited = isPoked || isSpinning || isDragging || isLanded || coffeeWave > 0 || Boolean(treat)
        const bubble = pickActorBubble(unit)
        const modelKind = roomModels[unit.id] || resolveRobotModelKind(unit.agentKind)
        const spriteState = resolveRobotSpriteState(unit.state, excited)

        const { w: boxW, h: boxH } = actorBoxSize(variant)
        const body = bodiesRef.current.get(unit.id)
        const zone = chooseZoneForActor(stageGeom, boxW, boxH, idx, body?.pinnedSide)
        const fallbackX =
          zone.minX + (zone.maxX - zone.minX) * (stageRoster.length === 1 ? 0.5 : idx % 2 === 0 ? 0.62 : 0.28)
        const fallbackY =
          zone.minY +
          (zone.maxY - zone.minY) *
            (stageRoster.length === 1 ? 0.34 : 0.14 + (idx / Math.max(1, stageRoster.length - 1)) * 0.68)
        const initialX = Math.round(body ? body.x : fallbackX)
        const initialY = Math.round(body ? body.y : fallbackY)

        return (
          <div
            key={unit.id}
            ref={(node) => {
              if (node) actorElMapRef.current.set(unit.id, node)
              else actorElMapRef.current.delete(unit.id)
            }}
            className={`acs-roam-anchor is-${variant}${isDragging ? ' is-dragging' : ''}`}
            data-moving="false"
            data-facing={body?.facing === -1 ? 'left' : 'right'}
            style={{ transform: `translate3d(${initialX}px, ${initialY}px, 0)` }}
          >
            <button
              type="button"
              className={`acs-actor is-${variant}${isSelected ? ' is-selected' : ''}`}
              data-state={unit.state}
              data-poked={isPoked}
              data-spinning={isSpinning}
              data-dragging={isDragging}
              data-landed={isLanded}
              data-model-kind={modelKind}
              data-sprite-state={spriteState}
              onClick={() => handlePokeActor(unit)}
              onDoubleClick={() => handleDoubleClickActor(unit)}
              onPointerDown={(event) => handleActorPointerDown(unit, variant, event)}
              onPointerMove={(event) => handleActorPointerMove(unit, event)}
              onPointerUp={(event) => finishActorDrag(unit, event)}
              onPointerCancel={(event) => finishActorDrag(unit, event)}
              aria-label={unit.name}
              title={`${unit.name}（单击戳一戳 · 双击转圈 · 拖拽可拎起来玩）`}
            >
              <span className="acs-bubble" data-tone={bubble.tone}>
                {bubble.text}
              </span>
              <div className="acs-bot-figure">
                <span className="acs-floor-shadow" aria-hidden="true" />
                <div className="acs-bot-gait">
                  <Live2DMascotRig
                    characterId={modelKind}
                    spriteState={spriteState}
                    bubbleText={bubble.text}
                    paused={roamPaused}
                    impulseKey={
                      (pokeCounts[unit.id] || 0) +
                      (isSpinning ? 100 : 0) +
                      (isLanded ? 200 : 0) +
                      coffeeWave * 10
                    }
                  />
                </div>
                {unit.state === 'working' && !excited && (
                  <span className="acs-work-spark" aria-hidden="true">⚡</span>
                )}
                {unit.state === 'failed' && !excited && (
                  <span className="acs-failed-puff" aria-hidden="true">💨</span>
                )}
                {(isPoked || isSpinning || coffeeWave > 0) && (
                  <span className="acs-status-sticker" aria-hidden="true">
                    {isSpinning ? '🎉' : coffeeWave > 0 ? (treat?.emoji || '☕') : '✨'}
                  </span>
                )}
              </div>
              <span className="acs-nameplate">
                <span className="acs-led" data-state={unit.state} aria-hidden="true" />
                <span className="acs-nameplate-text">{shortBotName(unit.name, variant === 'boss' ? 12 : 10)}</span>
                {variant === 'boss' && <span className="acs-boss-pip">主控</span>}
                {variant === 'peer' && <span className="acs-peer-pip">串门</span>}
              </span>
            </button>
          </div>
        )
      })}

      {/* Compact floating mini-card anchored right next to clicked robot */}
      {selectedUnit && miniCardPos && (
        <div
          className="acs-mini-card is-floating"
          role="region"
          aria-label="小伙伴小名片"
          data-side={miniCardPos.side}
          style={{ transform: `translate3d(${miniCardPos.x}px, ${miniCardPos.y}px, 0)` }}
        >
          <div className="acs-mini-card-head">
            <div className="acs-mini-card-title">
              <AgentBrandIcon kind={asAgentKind(selectedUnit.agentKind)} size={14} />
              <span className="acs-mini-card-name">{selectedUnit.name}</span>
              <span className="acs-mini-card-sub">{selectedUnit.agentLabel}</span>
            </div>
            <button
              type="button"
              className="acs-icon-btn"
              onClick={() => setSelectedId(null)}
              aria-label="收起小名片"
            >
              <IconX size={13} aria-hidden="true" />
            </button>
          </div>
          {selectedUnit.summary && (
            <p className="acs-mini-card-line">{selectedUnit.summary}</p>
          )}
          <div className="acs-mini-card-actions">
            {!selectedUnit.isCurrent && (selectedUnit.sessionId || selectedUnit.conversationId) && (
              <button
                type="button"
                className="acs-pill-btn is-primary"
                disabled={openingId === selectedUnit.id}
                onClick={() => void handleEnterUnitSession(selectedUnit)}
              >
                <IconArrowUpRight size={13} aria-hidden="true" />
                <span>{openingId === selectedUnit.id ? '前往中…' : '去它工位'}</span>
              </button>
            )}
            {selectedUnit.taskId && onOpenTask && (
              <button
                type="button"
                className="acs-pill-btn"
                onClick={() => onOpenTask(selectedUnit.taskId!)}
              >
                <IconListDetails size={13} aria-hidden="true" />
                <span>看日志</span>
              </button>
            )}
            <button
              type="button"
              className="acs-pill-btn is-primary"
              onClick={() => {
                setArcadeTarget({
                  id: selectedUnit.id,
                  name: selectedUnit.name,
                  agentLabel: selectedUnit.agentLabel,
                  modelKind: roomModels[selectedUnit.id] || resolveRobotModelKind(selectedUnit.agentKind),
                })
                setSelectedId(null)
              }}
              title="和这个小机器人来一盘五子棋 / 井字棋 / 四子棋 / 猜拳摸摸鱼"
            >
              <IconDeviceGamepad2 size={13} aria-hidden="true" />
              <span>来一盘</span>
            </button>
            <button
              type="button"
              className="acs-pill-btn"
              onClick={() => handleCycleSkin(selectedUnit)}
              title={`当前形象：${ROBOT_MODEL_LABELS[roomModels[selectedUnit.id] || resolveRobotModelKind(selectedUnit.agentKind)]}（点击切换下一款）`}
            >
              <IconPalette size={13} aria-hidden="true" />
              <span>换造型</span>
            </button>
          </div>
          <div className="acs-skin-strip" role="group" aria-label="选择 Live2D 形象">
            {ALL_ROBOT_MODELS.map((skinId) => {
              const currentSkin =
                roomModels[selectedUnit.id] || resolveRobotModelKind(selectedUnit.agentKind)
              const spec = LIVE2D_CHARACTER_SPECS[skinId]
              const active = currentSkin === skinId
              return (
                <button
                  key={skinId}
                  type="button"
                  className={`acs-skin-chip${active ? ' is-active' : ''}`}
                  aria-pressed={active}
                  title={spec.label}
                  onClick={() => handleSelectSkin(selectedUnit, skinId)}
                >
                  {spec.shortLabel}
                </button>
              )
            })}
          </div>
        </div>
      )}

      {/* Featherweight auto-collapsing floating micro-dock in bottom-right corner */}
      <div
        ref={dockRef}
        className="acs-micro-dock"
        role="toolbar"
        aria-label="工位小剧场控制"
        data-expanded={dockExpanded ? 'true' : 'false'}
        onMouseEnter={handleDockMouseEnter}
        onMouseLeave={handleDockMouseLeave}
      >
        <div className="acs-dock-actions">
          <div className="acs-dock-actions-inner">
            <button
              type="button"
              className="acs-dock-btn"
              onClick={handleDropTreat}
              aria-label="投喂咖啡"
              title="投喂点心/咖啡，召唤小机器人跑过来抢食"
            >
              <IconCoffee size={14} aria-hidden="true" />
              <span>投喂</span>
            </button>
            <button
              type="button"
              className="acs-dock-btn"
              onClick={() =>
                window.dispatchEvent(new CustomEvent('astrorder:navigate', { detail: { to: '/studio' } }))
              }
              aria-label="打开全景工位大厅"
              title="进入全景 2.5D 工位大厅，查看全部会话与子代理"
            >
              <IconDeviceDesktop size={14} aria-hidden="true" />
              <span>全景工位</span>
            </button>
            {onOpenMultiReview ? (
              <button
                type="button"
                className="acs-dock-btn"
                onClick={onOpenMultiReview}
                aria-label="摇人干活"
                title="摇人干活 / 多模型评审"
              >
                <IconSparkles size={14} aria-hidden="true" />
                <span>摇人</span>
              </button>
            ) : onOpenSwarmPanel ? (
              <button
                type="button"
                className="acs-dock-btn"
                onClick={onOpenSwarmPanel}
                aria-label="看蜂群"
                title="查看 Swarm 蜂群面板"
              >
                <IconSparkles size={14} aria-hidden="true" />
                <span>蜂群</span>
              </button>
            ) : null}
            {swarmSupported && onRefreshSwarm && (
              <button
                type="button"
                className="acs-icon-btn"
                data-spinning={swarmFetching}
                onClick={onRefreshSwarm}
                aria-label="刷新工位状态"
                title="刷新工位状态"
              >
                <IconRefresh size={13} aria-hidden="true" />
              </button>
            )}
            <button
              type="button"
              className="acs-icon-btn"
              onClick={handleTogglePaused}
              aria-label={roamPaused ? '继续散步' : '暂停散步'}
              title={roamPaused ? '继续让小机器人自由走动' : '暂停小机器人走动'}
            >
              {roamPaused ? (
                <IconPlayerPlay size={13} aria-hidden="true" />
              ) : (
                <IconPlayerPause size={13} aria-hidden="true" />
              )}
            </button>
            <button
              type="button"
              className="acs-icon-btn"
              onClick={onToggleCollapsed}
              aria-label="收起工位小剧场"
              title="收起工位小剧场"
            >
              <IconEyeOff size={13} aria-hidden="true" />
            </button>
            <span className="acs-dock-sep" aria-hidden="true" />
          </div>
        </div>
        <button
          type="button"
          className="acs-dock-status"
          aria-expanded={dockExpanded}
          onClick={handleDockStatusToggle}
          title="移入鼠标展开工位小剧场菜单"
        >
          <IconChevronLeft className="acs-dock-chevron" size={12} aria-hidden="true" />
          <span className="acs-led" data-state={ledState} aria-hidden="true" />
          <span className={`acs-dock-label${totalLiveWorking > 0 ? ' is-live' : ''}`}>
            {totalLiveWorking > 0 ? `${totalLiveWorking} 干活中` : '小憩中'}
          </span>
        </button>
      </div>

      {/* Tabletop Braun ET66 mini-game modal against the clicked robot */}
      {arcadeTarget && (
        <BotArcadeModal
          botName={arcadeTarget.name}
          botAgentLabel={arcadeTarget.agentLabel}
          botState={allUnits.find((u) => u.id === arcadeTarget.id)?.state ?? 'done'}
          modelKind={roomModels[arcadeTarget.id] || arcadeTarget.modelKind}
          onClose={() => {
            const finishedId = arcadeTarget.id
            setArcadeTarget(null)
            setPokedId(finishedId)
            if (pokeTimerRef.current) window.clearTimeout(pokeTimerRef.current)
            pokeTimerRef.current = window.setTimeout(() => {
              setPokedId((curr) => (curr === finishedId ? null : curr))
            }, 1400)
          }}
        />
      )}
    </div>
  )
})
