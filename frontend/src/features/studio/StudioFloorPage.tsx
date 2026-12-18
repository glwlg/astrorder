import {
  memo,
  useCallback,
  useEffect,
  useMemo,
  useRef,
  useState,
} from 'react'
import { useNavigate } from 'react-router-dom'
import { useRouteQuerySync } from '../../hooks/useRouteQuerySync'
import { useQueryClient } from '@tanstack/react-query'
import { notifications } from '@mantine/notifications'
import { useShallow } from 'zustand/react/shallow'
import {
  IconArrowUpRight,
  IconBellRinging,
  IconCheck,
  IconCoffee,
  IconFolders,
  IconGitBranch,
  IconPalette,
  IconPlayerPause,
  IconPlayerPlay,
  IconRefresh,
  IconSearch,
  IconSparkles,
  IconUsersGroup,
  IconX,
} from '@tabler/icons-react'
import { ApiError, api } from '../../api/client'
import { AgentBrandIcon } from '../../components/AgentBrandIcon'
import { newCommandId, scopeKey } from '../../domain/semantics'
import type { Approval, Command, SessionSwarm } from '../../domain/types'
import { selectSessions, useAstrorderStore } from '../../state/store'
import {
  ALL_LIVE2D_CHARACTER_IDS,
  LIVE2D_CHARACTER_SPECS,
  Live2DMascotRig,
  type Live2DCharacterId,
} from '../chat/Live2DMascotRig'
import {
  buildStudioFloorModel,
  MAX_LIVE2D_RIG_BUDGET,
  readStudioPaused,
  readStudioSkinOverrides,
  writeStudioPaused,
  writeStudioSkinOverrides,
  type StudioActor,
  type StudioFilterMode,
  type StudioProjectIsland,
} from './studioFloorModel'
import './studioFloor.css'

const TREATS: readonly { emoji: string; label: string }[] = [
  { emoji: '☕', label: '冰美式' },
  { emoji: '🧋', label: '珍珠奶茶' },
  { emoji: '🍗', label: '加鸡腿' },
  { emoji: '🍩', label: '甜甜圈' },
  { emoji: '🍰', label: '小蛋糕' },
]

const WORKING_QUIPS = ['狂敲键盘中…', '思路通了⚡', '认真干活ing', '马上搞定!', '查源码中…', '编译冲呀🚀']
const SUBAGENT_QUIPS = ['火速调研中…', '支线推进中⚡', '已收到派单!', '并行拆解中…']
const APPROVAL_QUIPS = ['老板批一下🙋', '等您点头~', '快来看我!']
const IDLE_DESK_QUIPS = ['待命就绪~', '随时开工✨', '等老板派活~', '工位整洁✓']
const LOUNGE_QUIPS = ['喝杯冰美式☕', '伸个懒腰~', '晒会儿太阳☀️', '脑洞充电中🔋', '摸鱼回血中🐟', '聊会八卦~']
const POKE_QUIPS = ['别戳啦在写了!', '给加鸡腿吗🍗', '摸头效率+50%✨', '收到老板🫡', '嘿嘿干嘛呀']
const TREAT_QUIPS = ['满血复活☕', '好好吃!!✨', '动力+100%⚡', '谢谢老板❤️']

const SWARM_POLL_INTERVAL_MS = 18_000
const MAX_SWARM_POLL_SESSIONS = 6
const INITIAL_LOUNGE_VISIBLE = 10
const LOUNGE_EXPAND_STEP = 14

const OFFICE_ASSET_BASE = '/studio-office'

type RugVariant = 'oval-sage' | 'pebble-warm' | 'round-slate'
type FloorPropVariant = 'monstera' | 'whiteboard'

const RUG_SPECS: readonly { id: RugVariant; src: string; shape: string; palette: string }[] = [
  { id: 'oval-sage', src: `${OFFICE_ASSET_BASE}/rug-oval-sage.webp`, shape: 'oval', palette: 'sage' },
  { id: 'pebble-warm', src: `${OFFICE_ASSET_BASE}/rug-pebble-warm.webp`, shape: 'pebble', palette: 'terracotta' },
  { id: 'round-slate', src: `${OFFICE_ASSET_BASE}/rug-round-slate.webp`, shape: 'round', palette: 'slate' },
]

function hashStr(s: string): number {
  let h = 0
  for (let i = 0; i < s.length; i++) {
    h = (h * 31 + s.charCodeAt(i)) | 0
  }
  return Math.abs(h)
}

function shortText(text: string, max: number): string {
  const t = text.trim()
  return t.length > max ? `${t.slice(0, max - 1)}…` : t
}

function formatAgo(ms: number, nowMs: number): string {
  if (!ms) return '刚刚'
  const diffSec = Math.max(0, Math.floor((nowMs - ms) / 1000))
  if (diffSec < 60) return '刚刚'
  const diffMin = Math.floor(diffSec / 60)
  if (diffMin < 60) return `${diffMin} 分钟前`
  const diffHour = Math.floor(diffMin / 60)
  if (diffHour < 24) return `${diffHour} 小时前`
  const diffDay = Math.floor(diffHour / 24)
  return `${diffDay} 天前`
}

function formatStudioAmbiance(nowMs: number): { timeText: string; vibeText: string; period: string } {
  const d = new Date(nowMs)
  const hh = String(d.getHours()).padStart(2, '0')
  const mm = String(d.getMinutes()).padStart(2, '0')
  const hour = d.getHours()
  if (hour >= 6 && hour < 12) {
    return { timeText: `${hh}:${mm}`, vibeText: '晨光早班', period: 'morning' }
  }
  if (hour >= 12 && hour < 18) {
    return { timeText: `${hh}:${mm}`, vibeText: '午后暖阳', period: 'afternoon' }
  }
  if (hour >= 18 && hour < 22) {
    return { timeText: `${hh}:${mm}`, vibeText: '黄昏冲刺', period: 'evening' }
  }
  return { timeText: `${hh}:${mm}`, vibeText: '深夜灯火', period: 'night' }
}

function stateBadgeLabel(state: StudioActor['state']): string {
  if (state === 'approval') return '待审批'
  if (state === 'working') return '干活中'
  if (state === 'error') return '有异常'
  if (state === 'done') return '已完成'
  return '空闲'
}

function pickActorBubble(
  actor: StudioActor,
  moodTick: number,
  isLounge: boolean,
  poked: boolean,
  treatActive: boolean,
): { text: string; tone: 'approval' | 'working' | 'happy' | 'idle' | 'error' } {
  const idx = hashStr(actor.id) + moodTick
  if (treatActive) {
    return { text: TREAT_QUIPS[idx % TREAT_QUIPS.length], tone: 'happy' }
  }
  if (poked) {
    return { text: POKE_QUIPS[idx % POKE_QUIPS.length], tone: 'happy' }
  }
  if (actor.state === 'approval') {
    return {
      text: actor.pendingApprovals[0]?.title
        ? shortText(actor.pendingApprovals[0].title, 18)
        : APPROVAL_QUIPS[idx % APPROVAL_QUIPS.length],
      tone: 'approval',
    }
  }
  if (actor.state === 'working') {
    if (actor.summary) {
      return { text: shortText(actor.summary, 18), tone: 'working' }
    }
    const pool = actor.kind === 'session' ? WORKING_QUIPS : SUBAGENT_QUIPS
    return { text: pool[idx % pool.length], tone: 'working' }
  }
  if (actor.state === 'error') {
    return { text: '遇到点小状况💨', tone: 'error' }
  }
  if (actor.state === 'done') {
    return { text: '搞定收工✨', tone: 'happy' }
  }
  const pool = isLounge ? LOUNGE_QUIPS : IDLE_DESK_QUIPS
  return { text: pool[idx % pool.length], tone: 'idle' }
}

function resolveZoneScene(
  island: StudioProjectIsland,
  index: number,
  totalIslands: number,
): {
  rug: (typeof RUG_SPECS)[number]
  prop: FloorPropVariant
  propSide: 'left' | 'right'
  span: 'half' | 'wide'
} {
  const actorWeight = island.desks.reduce((sum, desk) => sum + 1 + desk.children.length, 0)
  const rug = RUG_SPECS[index % RUG_SPECS.length]
  const prop: FloorPropVariant = index % 2 === 0 ? 'monstera' : 'whiteboard'
  const propSide: 'left' | 'right' = index % 2 === 0 ? 'right' : 'left'
  const span: 'half' | 'wide' = totalIslands === 1 || actorWeight >= 6 ? 'wide' : 'half'
  return { rug, prop, propSide, span }
}

/**
 * Pauses off-screen Live2D rigs using `contentvisibilityautostatechange` on
 * deferred project territories (`content-visibility: auto`), with an
 * `IntersectionObserver` fallback for older browsers.
 */
function useIslandRenderActive(deferred: boolean): {
  ref: (node: HTMLElement | null) => void
  active: boolean
} {
  const [node, setNode] = useState<HTMLElement | null>(null)
  const [active, setActive] = useState(true)

  useEffect(() => {
    if (!deferred || !node) {
      setActive(true)
      return
    }
    const supportsCV =
      typeof document !== 'undefined' &&
      typeof document.documentElement?.style === 'object' &&
      'contentVisibility' in document.documentElement.style

    if (supportsCV) {
      const onStateChange = (event: Event) => {
        const skipped = Boolean((event as Event & { skipped?: boolean }).skipped)
        setActive(!skipped)
      }
      node.addEventListener('contentvisibilityautostatechange', onStateChange)
      return () => {
        node.removeEventListener('contentvisibilityautostatechange', onStateChange)
      }
    }

    if (typeof IntersectionObserver !== 'undefined') {
      const observer = new IntersectionObserver(
        (entries) => {
          const entry = entries[0]
          if (entry) setActive(entry.isIntersecting)
        },
        { rootMargin: '220px' },
      )
      observer.observe(node)
      return () => observer.disconnect()
    }
  }, [deferred, node])

  return { ref: setNode, active }
}

interface DeskStationCardProps {
  actor: StudioActor
  variant: 'lead' | 'subagent' | 'lounge'
  selected: boolean
  poked: boolean
  treatActive: boolean
  treatEmoji: string
  paused: boolean
  useLiveRig: boolean
  impulseKey: number
  moodTick: number
  onSelect: (actor: StudioActor) => void
  onDoubleClick: (actor: StudioActor) => void
  onHoverChange: (actorId: string | null) => void
}

const DeskStationCard = memo(function DeskStationCard({
  actor,
  variant,
  selected,
  poked,
  treatActive,
  treatEmoji,
  paused,
  useLiveRig,
  impulseKey,
  moodTick,
  onSelect,
  onDoubleClick,
  onHoverChange,
}: DeskStationCardProps) {
  const isLounge = variant === 'lounge'
  const bubble = pickActorBubble(actor, moodTick, isLounge, poked, treatActive)
  const effectiveSpriteState = treatActive || poked ? 'happy' : actor.spriteState
  const staticFallbackSrc = `/studio-robots/${actor.characterId}/${effectiveSpriteState}.webp`

  return (
    <button
      type="button"
      className={`sf-desk is-${variant} state-${actor.state}${selected ? ' is-selected' : ''}${poked ? ' is-poked' : ''}${treatActive ? ' is-cheering' : ''}`}
      data-actor-id={actor.id}
      data-actor-kind={actor.kind}
      data-actor-state={actor.state}
      data-character-id={actor.characterId}
      aria-pressed={selected}
      aria-label={`${actor.name}（${stateBadgeLabel(actor.state)}）`}
      title={`${actor.name} · 单击查看工位详情与审批，双击直达会话`}
      onClick={() => onSelect(actor)}
      onDoubleClick={() => onDoubleClick(actor)}
      onMouseEnter={() => onHoverChange(actor.id)}
      onMouseLeave={() => onHoverChange(null)}
    >
      {/* Speech Bubble */}
      <span className={`sf-bubble tone-${bubble.tone}`}>
        {bubble.text}
      </span>

      {/* Urgent approval floating beacon */}
      {actor.pendingApprovals.length > 0 && (
        <span className="sf-approval-beacon" aria-label={`待审批 ${actor.pendingApprovals.length} 项`}>
          <IconBellRinging size={11} aria-hidden="true" />
          <span>{actor.pendingApprovals.length}</span>
        </span>
      )}

      {/* Treat celebration sticker */}
      {(treatActive || poked) && (
        <span className="sf-reaction-sticker" aria-hidden="true">
          {treatActive ? treatEmoji : '✨'}
        </span>
      )}

      {/* 2.5D Layered Diorama Unit: Floor Shadow -> Swivel Chair -> Live2D Mascot -> Real Illustrated Desk/Table */}
      <div className="sf-station-stage">
        <span className="sf-ground-shadow" aria-hidden="true" />

        {/* Real Painted Ergonomic Swivel Chair behind the seated mascot */}
        {!isLounge && (
          <img
            src={`${OFFICE_ASSET_BASE}/chair-swivel.webp`}
            alt=""
            className="sf-chair-sprite"
            decoding="async"
            draggable={false}
            aria-hidden="true"
          />
        )}

        {/* Live2D Mascot seated in the chair / hanging out at the cafe */}
        <div className="sf-mascot-slot">
          {useLiveRig ? (
            <Live2DMascotRig
              characterId={actor.characterId}
              spriteState={effectiveSpriteState}
              bubbleText={bubble.text}
              paused={paused}
              impulseKey={impulseKey}
              className="sf-mascot-rig"
            />
          ) : (
            <img
              src={staticFallbackSrc}
              alt=""
              className="sf-mascot-static"
              decoding="async"
              draggable={false}
            />
          )}
        </div>

        {/* Dynamic monitor glow bounce & desk-lamp warm light pool */}
        {!isLounge && (
          <span className={`sf-desk-ambient-glow state-${actor.state}`} aria-hidden="true" />
        )}

        {/* Real Painted 2.5D Oak Workstation Desk OR Round Cafe Bistro Table in foreground */}
        {isLounge ? (
          <img
            src={`${OFFICE_ASSET_BASE}/table-bistro.webp`}
            alt=""
            className="sf-bistro-sprite"
            decoding="async"
            draggable={false}
            aria-hidden="true"
          />
        ) : (
          <img
            src={`${OFFICE_ASSET_BASE}/desk-workstation.webp`}
            alt=""
            className="sf-desk-sprite"
            decoding="async"
            draggable={false}
            aria-hidden="true"
          />
        )}
      </div>

      {/* Minimalist floating wooden-accent nameplate */}
      <div className="sf-nameplate">
        <span className={`sf-led state-${actor.state}`} aria-hidden="true" />
        <AgentBrandIcon kind={actor.agentKind} size={13} />
        <span className="sf-nameplate-title">{shortText(actor.name, variant === 'subagent' ? 11 : 14)}</span>
        {actor.kind !== 'session' && (
          <span className="sf-role-chip is-sub">
            {actor.kind === 'delegation' ? '委派' : actor.kind === 'swarm' ? '蜂群' : '子代理'}
          </span>
        )}
      </div>
    </button>
  )
})

interface ProjectIslandCardProps {
  island: StudioProjectIsland
  islandIndex: number
  totalIslands: number
  selectedId: string | null
  hoveredId: string | null
  pokedId: string | null
  treatWave: number
  treatTargetId: string | null
  treatEmoji: string
  paused: boolean
  liveRigIds: ReadonlySet<string>
  pokeCounts: Record<string, number>
  moodTick: number
  onSelect: (actor: StudioActor) => void
  onDoubleClick: (actor: StudioActor) => void
  onHoverChange: (actorId: string | null) => void
}

const ProjectIslandCard = memo(function ProjectIslandCard({
  island,
  islandIndex,
  totalIslands,
  selectedId,
  hoveredId,
  pokedId,
  treatWave,
  treatTargetId,
  treatEmoji,
  paused,
  liveRigIds,
  pokeCounts,
  moodTick,
  onSelect,
  onDoubleClick,
  onHoverChange,
}: ProjectIslandCardProps) {
  const deferred = islandIndex >= 4
  const { ref, active } = useIslandRenderActive(deferred)
  const effectivePaused = paused || !active
  const scene = useMemo(
    () => resolveZoneScene(island, islandIndex, totalIslands),
    [island, islandIndex, totalIslands],
  )

  return (
    <section
      ref={ref}
      className={`sf-island span-${scene.span} rug-${scene.rug.id}${deferred ? ' is-deferred' : ''}${island.approvalCount > 0 ? ' has-approval' : ''}${islandIndex % 2 === 1 && scene.span === 'half' ? ' is-staggered' : ''}`}
      data-zone-shape={scene.rug.shape}
      data-zone-palette={scene.rug.palette}
      aria-label={`${island.projectLabel} 工位区`}
    >
      {/* Real Painted Hand-Woven Floor Rug laid directly onto the herringbone hardwood */}
      <img
        src={scene.rug.src}
        alt=""
        className="sf-rug-sprite"
        decoding="async"
        draggable={false}
        aria-hidden="true"
      />

      {/* Real Painted 2.5D Studio Floor Prop (Monstera planter or Rolling Whiteboard) */}
      <img
        src={`${OFFICE_ASSET_BASE}/prop-${scene.prop}.webp`}
        alt=""
        className={`sf-prop-sprite is-${scene.prop} side-${scene.propSide}`}
        decoding="async"
        draggable={false}
        aria-hidden="true"
      />

      {/* Minimalist Standing Wooden Floor Plaque (replaces card header) */}
      <header className="sf-island-head">
        <div className="sf-island-signpost">
          <span className="sf-sign-pin" aria-hidden="true" />
          <span className="sf-island-badge" aria-hidden="true">
            <IconFolders size={12} />
          </span>
          <h2 className="sf-island-title">{island.projectLabel}</h2>
          <span className="sf-island-count">{island.desks.length} 工位</span>
        </div>
        {(island.approvalCount > 0 || island.workingCount > 0 || island.subagentCount > 0) && (
          <div className="sf-island-pills">
            {island.approvalCount > 0 && (
              <span className="sf-mini-pill is-approval">待审批 {island.approvalCount}</span>
            )}
            {island.workingCount > 0 && (
              <span className="sf-mini-pill is-working">干活中 {island.workingCount}</span>
            )}
            {island.subagentCount > 0 && (
              <span className="sf-mini-pill is-subagent">子代理 {island.subagentCount}</span>
            )}
          </div>
        )}
      </header>

      {/* Open Desk Cluster directly on top of the woven floor rug */}
      <div className="sf-island-floor">
        {island.desks.map((actor) => {
          const hasSquad = actor.children.length > 0
          const isTreatForActor =
            treatWave > 0 && (!treatTargetId || treatTargetId === actor.id)
          const useLive =
            liveRigIds.has(actor.id) ||
            selectedId === actor.id ||
            hoveredId === actor.id

          if (!hasSquad) {
            return (
              <DeskStationCard
                key={actor.id}
                actor={actor}
                variant="lead"
                selected={selectedId === actor.id}
                poked={pokedId === actor.id}
                treatActive={isTreatForActor}
                treatEmoji={treatEmoji}
                paused={effectivePaused}
                useLiveRig={useLive}
                impulseKey={(pokeCounts[actor.id] || 0) + (isTreatForActor ? treatWave * 10 : 0)}
                moodTick={moodTick}
                onSelect={onSelect}
                onDoubleClick={onDoubleClick}
                onHoverChange={onHoverChange}
              />
            )
          }

          return (
            <div key={actor.id} className="sf-squad-bay" aria-label={`${actor.name} 协作工位组`}>
              <div className="sf-squad-lead">
                <DeskStationCard
                  actor={actor}
                  variant="lead"
                  selected={selectedId === actor.id}
                  poked={pokedId === actor.id}
                  treatActive={isTreatForActor}
                  treatEmoji={treatEmoji}
                  paused={effectivePaused}
                  useLiveRig={useLive}
                  impulseKey={(pokeCounts[actor.id] || 0) + (isTreatForActor ? treatWave * 10 : 0)}
                  moodTick={moodTick}
                  onSelect={onSelect}
                  onDoubleClick={onDoubleClick}
                  onHoverChange={onHoverChange}
                />
              </div>

              <div className="sf-squad-tether" aria-hidden="true">
                <svg className="sf-tether-cable" viewBox="0 0 36 64" width="32" height="54" fill="none">
                  <path
                    d="M4 32 C 14 14, 22 50, 32 32"
                    stroke="currentColor"
                    strokeWidth="2"
                    strokeDasharray="4 4"
                    strokeLinecap="round"
                  />
                </svg>
                <span className="sf-tether-node">
                  <IconUsersGroup size={11} />
                  <span>{actor.children.length}</span>
                </span>
              </div>

              <div className="sf-squad-children">
                {actor.children.map((child) => {
                  const childTreat =
                    treatWave > 0 && (!treatTargetId || treatTargetId === child.id)
                  const childUseLive =
                    liveRigIds.has(child.id) ||
                    selectedId === child.id ||
                    hoveredId === child.id
                  return (
                    <DeskStationCard
                      key={child.id}
                      actor={child}
                      variant="subagent"
                      selected={selectedId === child.id}
                      poked={pokedId === child.id}
                      treatActive={childTreat}
                      treatEmoji={treatEmoji}
                      paused={effectivePaused}
                      useLiveRig={childUseLive}
                      impulseKey={(pokeCounts[child.id] || 0) + (childTreat ? treatWave * 10 : 0)}
                      moodTick={moodTick}
                      onSelect={onSelect}
                      onDoubleClick={onDoubleClick}
                      onHoverChange={onHoverChange}
                    />
                  )
                })}
              </div>
            </div>
          )
        })}
      </div>
    </section>
  )
})

export function StudioFloorPage() {
  const navigate = useNavigate()
  const queryClient = useQueryClient()

  const sessions = useAstrorderStore(useShallow(selectSessions))
  const agents = useAstrorderStore((s) => s.agents)
  const tasksMap = useAstrorderStore((s) => s.tasks)
  const approvalsMap = useAstrorderStore((s) => s.approvals)

  const tasks = useMemo(() => Object.values(tasksMap), [tasksMap])
  const approvals = useMemo(() => Object.values(approvalsMap), [approvalsMap])

  const routeQuery = useRouteQuerySync({ routePrefix: ['/studio', '/mobile/studio'] })
  const urlFilter = routeQuery.searchParams.get('filter')
  const initialFilter: StudioFilterMode =
    urlFilter === 'working_only' || urlFilter === 'all_unarchived' ? urlFilter : 'active_priority'
  const [filter, setFilter] = useState<StudioFilterMode>(initialFilter)
  const [projectFilter, setProjectFilter] = useState<string>(() => routeQuery.searchParams.get('project') || '')
  const [searchQuery, setSearchQuery] = useState('')
  const [loungeEnabled, setLoungeEnabled] = useState(true)
  const [loungeVisibleLimit, setLoungeVisibleLimit] = useState(INITIAL_LOUNGE_VISIBLE)
  const [paused, setPaused] = useState<boolean>(readStudioPaused)
  const [skinOverrides, setSkinOverrides] = useState<Record<string, Live2DCharacterId>>(readStudioSkinOverrides)

  const [selectedId, setSelectedId] = useState<string | null>(() => routeQuery.searchParams.get('actor') || null)
  const selectFilter = useCallback(
    (next: StudioFilterMode) => {
      setFilter(next)
      routeQuery.patchParams({ filter: next === 'active_priority' ? null : next })
    },
    [routeQuery],
  )
  const selectProjectFilter = useCallback(
    (next: string) => {
      setProjectFilter(next)
      routeQuery.patchParams({ project: next || null })
    },
    [routeQuery],
  )
  const updateSelectedId = useCallback(
    (next: string | null) => {
      setSelectedId(next)
      routeQuery.patchParams({ actor: next })
    },
    [routeQuery],
  )
  const [hoveredId, setHoveredId] = useState<string | null>(null)
  const [pokedId, setPokedId] = useState<string | null>(null)
  const [pokeCounts, setPokeCounts] = useState<Record<string, number>>({})
  const [moodTick, setMoodTick] = useState(0)
  const [nowMs, setNowMs] = useState(() => Date.now())

  const [treatWave, setTreatWave] = useState(0)
  const [treatTargetId, setTreatTargetId] = useState<string | null>(null)
  const [treatIndex, setTreatIndex] = useState(0)
  const [openingId, setOpeningId] = useState<string | null>(null)
  const [busyApprovalIds, setBusyApprovalIds] = useState<Record<string, boolean>>({})

  const [swarmsByKey, setSwarmsByKey] = useState<Record<string, SessionSwarm>>({})
  const [refreshingSwarms, setRefreshingSwarms] = useState(false)

  const pokeTimerRef = useRef<number | null>(null)
  const treatTimerRef = useRef<number | null>(null)

  useEffect(() => {
    return () => {
      if (pokeTimerRef.current) window.clearTimeout(pokeTimerRef.current)
      if (treatTimerRef.current) window.clearTimeout(treatTimerRef.current)
    }
  }, [])

  // Gentle speech bubble rotation & wall-clock tick every 12s while visible
  useEffect(() => {
    const timer = window.setInterval(() => {
      if (typeof document !== 'undefined' && document.hidden) return
      setNowMs(Date.now())
      if (!paused) {
        setMoodTick((t) => t + 1)
      }
    }, 12_000)
    return () => window.clearInterval(timer)
  }, [paused])

  // Sync skin/pause changes from other tabs or AgentCollabStage
  useEffect(() => {
    const onStorage = (ev: StorageEvent) => {
      if (ev.key === 'astrorder:collab-stage-skins') {
        setSkinOverrides(readStudioSkinOverrides())
      } else if (ev.key === 'astrorder:collab-stage-paused') {
        setPaused(readStudioPaused())
      }
    }
    window.addEventListener('storage', onStorage)
    return () => window.removeEventListener('storage', onStorage)
  }, [])

  // Poll native Antigravity swarm/subagents for currently active Antigravity sessions
  const pollableSwarmSessions = useMemo(() => {
    return sessions
      .filter((s) => {
        if (s.archived || s.ephemeral) return false
        if (s.status !== 'running' && s.status !== 'waiting_approval') return false
        const kind = (agents[s.agent_id]?.kind || s.agent_id || '').toLowerCase()
        return kind.includes('antigravity') || kind.includes('agy')
      })
      .slice(0, MAX_SWARM_POLL_SESSIONS)
  }, [agents, sessions])

  const pollSwarms = useCallback(async () => {
    if (pollableSwarmSessions.length === 0 || typeof api.getSessionSwarm !== 'function') {
      return
    }
    setRefreshingSwarms(true)
    try {
      const results = await Promise.all(
        pollableSwarmSessions.map(async (s) => {
          const key = scopeKey(s.agent_id, s.id)
          try {
            const swarm = await api.getSessionSwarm(s.agent_id, s.id)
            return [key, swarm] as const
          } catch {
            return null
          }
        }),
      )
      setSwarmsByKey((prev) => {
        let changed = false
        const next = { ...prev }
        for (const item of results) {
          if (!item) continue
          const [key, swarm] = item
          if (swarm && swarm.active) {
            next[key] = swarm
            changed = true
          } else if (next[key]) {
            delete next[key]
            changed = true
          }
        }
        return changed ? next : prev
      })
    } finally {
      setRefreshingSwarms(false)
    }
  }, [pollableSwarmSessions])

  useEffect(() => {
    void pollSwarms()
    if (pollableSwarmSessions.length === 0) return
    const timer = window.setInterval(() => {
      if (typeof document !== 'undefined' && document.hidden) return
      void pollSwarms()
    }, SWARM_POLL_INTERVAL_MS)
    return () => window.clearInterval(timer)
  }, [pollSwarms, pollableSwarmSessions.length])

  const model = useMemo(
    () =>
      buildStudioFloorModel({
        sessions,
        agents,
        tasks,
        approvals,
        swarmsBySessionKey: swarmsByKey,
        skinOverrides,
        filter,
        projectFilter: projectFilter || null,
        searchQuery,
        loungeEnabled,
        nowMs,
      }),
    [agents, approvals, filter, loungeEnabled, nowMs, projectFilter, searchQuery, sessions, skinOverrides, swarmsByKey, tasks],
  )

  // Budget the top 24 priority actors for full 60fps articulated Live2DMascotRig
  const liveRigIds = useMemo(() => {
    const ids = new Set<string>()
    const ranked: StudioActor[] = []
    for (const island of model.islands) {
      for (const desk of island.desks) {
        ranked.push(desk)
        for (const child of desk.children) ranked.push(child)
      }
    }
    for (const actor of model.loungeActors.slice(0, loungeVisibleLimit)) {
      ranked.push(actor)
    }
    for (const a of ranked) {
      if (ids.size >= MAX_LIVE2D_RIG_BUDGET) break
      if (a.state === 'approval' || a.state === 'working') ids.add(a.id)
    }
    for (const a of ranked) {
      if (ids.size >= MAX_LIVE2D_RIG_BUDGET) break
      ids.add(a.id)
    }
    return ids
  }, [loungeVisibleLimit, model.islands, model.loungeActors])

  const selectedActor = selectedId ? model.allActorsById[selectedId] || null : null

  useEffect(() => {
    // Wait until sessions have populated before dropping a deep-linked actor selection
    if (selectedId && sessions.length > 0 && !model.allActorsById[selectedId]) {
      setSelectedId(null)
    }
  }, [model.allActorsById, selectedId, sessions.length])

  useEffect(() => {
    if (!selectedId) return
    const onKeyDown = (event: KeyboardEvent) => {
      if (event.key === 'Escape') updateSelectedId(null)
    }
    window.addEventListener('keydown', onKeyDown)
    return () => window.removeEventListener('keydown', onKeyDown)
  }, [selectedId, updateSelectedId])

  const handleTogglePaused = useCallback(() => {
    setPaused((prev) => {
      const next = !prev
      writeStudioPaused(next)
      return next
    })
  }, [])

  const handleSelectActor = useCallback((actor: StudioActor) => {
    updateSelectedId(actor.id)
    setPokedId(actor.id)
    setPokeCounts((prev) => ({ ...prev, [actor.id]: (prev[actor.id] || 0) + 1 }))
    if (pokeTimerRef.current) window.clearTimeout(pokeTimerRef.current)
    pokeTimerRef.current = window.setTimeout(() => {
      setPokedId(null)
    }, 1800)
  }, [updateSelectedId])

  const handleOpenActorSession = useCallback(
    async (actor: StudioActor) => {
      const sid = actor.sessionId || actor.conversationId
      const aid = actor.agentId
      if (sid && aid) {
        const storeHasSession = Boolean(useAstrorderStore.getState().sessions[scopeKey(aid, sid)])
        if (!actor.inCatalog && !storeHasSession) {
          setOpeningId(actor.id)
          try {
            if (typeof api.refreshSessionActivity === 'function') {
              await api.refreshSessionActivity(aid)
            }
            if (typeof api.getBootstrap === 'function') {
              const boot = await api.getBootstrap()
              useAstrorderStore.getState().hydrateBootstrap(boot)
            }
          } catch {
            // Proceed directly; chat route handles hidden/ephemeral hydration.
          } finally {
            setOpeningId(null)
          }
        }
        navigate(`/chat/${encodeURIComponent(sid)}?agent_id=${encodeURIComponent(aid)}`)
        return
      }
      if (actor.parentKey) {
        const [parentAid, parentSid] = actor.parentKey.split('::')
        if (parentAid && parentSid) {
          navigate(`/chat/${encodeURIComponent(parentSid)}?agent_id=${encodeURIComponent(parentAid)}`)
        }
      }
    },
    [navigate],
  )

  const handleSelectSkin = useCallback((actor: StudioActor, skinId: Live2DCharacterId) => {
    setSkinOverrides((prev) => {
      const next = { ...prev, [actor.skinKey]: skinId, [actor.id]: skinId }
      writeStudioSkinOverrides(next)
      return next
    })
    setPokeCounts((prev) => ({ ...prev, [actor.id]: (prev[actor.id] || 0) + 1 }))
  }, [])

  const handleTriggerTreat = useCallback((targetId: string | null, forcedIdx?: number) => {
    const nextIdx = forcedIdx !== undefined ? forcedIdx : (treatIndex + 1) % TREATS.length
    setTreatIndex(nextIdx)
    setTreatTargetId(targetId)
    setTreatWave((w) => w + 1)
    if (treatTimerRef.current) window.clearTimeout(treatTimerRef.current)
    treatTimerRef.current = window.setTimeout(() => {
      setTreatWave(0)
      setTreatTargetId(null)
    }, 3200)
  }, [treatIndex])

  const handleApprovalDecision = useCallback(
    async (approval: Approval, action: 'approve' | 'cancel') => {
      if (!approval.agent_id || !approval.session_id) return
      if (busyApprovalIds[approval.id]) return
      setBusyApprovalIds((prev) => ({ ...prev, [approval.id]: true }))
      const id = newCommandId()
      const command: Command = {
        id,
        session_id: approval.session_id,
        agent_id: approval.agent_id,
        action,
        state: 'received',
        text: '',
        attachments: [],
        created_at: new Date().toISOString(),
        error: null,
        target_id: approval.target_id || approval.id,
      }
      const store = useAstrorderStore.getState()
      store.addOutbox(command, 'submitting')
      try {
        const result = await api.createCommand({
          id,
          agent_id: approval.agent_id,
          session_id: approval.session_id,
          action,
          text: '',
          attachment_ids: [],
          target_id: approval.target_id || approval.id,
        })
        store.mergeCommands([result])
        await queryClient.invalidateQueries({
          queryKey: ['astrorder', 'commands', approval.agent_id, approval.session_id],
        })
      } catch (error) {
        const msg = error instanceof Error ? error.message : '审批操作失败'
        store.markOutboxError(
          approval.agent_id,
          approval.session_id,
          id,
          msg,
          error instanceof ApiError && error.status < 500 ? 'failed' : 'unknown',
        )
        notifications.show({ color: 'red', message: msg })
      } finally {
        setBusyApprovalIds((prev) => {
          const next = { ...prev }
          delete next[approval.id]
          return next
        })
      }
    },
    [busyApprovalIds, queryClient],
  )

  const currentTreat = TREATS[treatIndex % TREATS.length]
  const visibleLoungeActors = model.loungeActors.slice(0, loungeVisibleLimit)
  const hiddenLoungeCount = Math.max(0, model.loungeActors.length - visibleLoungeActors.length)
  const ambiance = useMemo(() => formatStudioAmbiance(nowMs), [nowMs])

  return (
    <div
      className="route-page studio-floor-page"
      data-paused={paused ? 'true' : 'false'}
      data-period={ambiance.period}
    >
      <div className="sf-office-stage">
        {/* 2K Illustrated 2.5D Creative Office Diorama Backdrop (Daylight <-> Nighttime) */}
        <div className="sf-office-wall" aria-hidden="true">
          <div className="sf-room-backdrop" />
        </div>

        {/* Sleek Translucent Floating HUD Ribbon (keeps panoramic windows, bookshelf, & espresso bar visible!) */}
        <header className="sf-header">
          <div className="sf-header-left">
            <div className="sf-title-row">
              <h1 className="sf-page-title">工位大厅</h1>
              <span className="sf-wall-clock" aria-label={`当前办公室时间 ${ambiance.timeText} ${ambiance.vibeText}`}>
                <span className="sf-clock-dot" aria-hidden="true" />
                <span className="sf-clock-time">{ambiance.timeText}</span>
                <span className="sf-clock-vibe">{ambiance.vibeText}</span>
              </span>
            </div>
            <div className="sf-metrics" aria-label="工位实时状态统计">
              <span className="sf-metric is-working">
                <span className="sf-led state-working" aria-hidden="true" />
                <span>干活中 {model.counts.working}</span>
              </span>
              {model.counts.approval > 0 && (
                <span className="sf-metric is-approval">
                  <span className="sf-led state-approval" aria-hidden="true" />
                  <span>待审批 {model.counts.approval}</span>
                </span>
              )}
              <span className="sf-metric is-subagent">
                <IconUsersGroup size={13} aria-hidden="true" />
                <span>子代理 {model.counts.subagents}</span>
              </span>
              <span className="sf-metric is-lounge">
                <IconCoffee size={13} aria-hidden="true" />
                <span>茶水间 {model.counts.lounge}</span>
              </span>
            </div>
          </div>

          <div className="sf-header-controls">
            <div className="sf-filter-tabs" role="tablist" aria-label="会话范围筛选">
              {([
                { id: 'active_priority', label: '活跃优先' },
                { id: 'working_only', label: '仅运行中' },
                { id: 'all_unarchived', label: `全部未归档 (${model.counts.totalUnarchived})` },
              ] as const).map((tab) => (
                <button
                  key={tab.id}
                  type="button"
                  role="tab"
                  aria-selected={filter === tab.id}
                  className={`sf-filter-tab${filter === tab.id ? ' is-active' : ''}`}
                  onClick={() => selectFilter(tab.id)}
                >
                  {tab.label}
                </button>
              ))}
            </div>

            <div className="sf-header-filters">
              <label className="sf-sr-only" htmlFor="sf-project-select">
                按项目筛选
              </label>
              <select
                id="sf-project-select"
                className="sf-select"
                value={projectFilter}
                onChange={(e) => selectProjectFilter(e.target.value)}
              >
                <option value="">全部项目 ({model.projects.length})</option>
                {model.projects.map((p) => (
                  <option key={p.key} value={p.key}>
                    {p.label} ({p.count})
                  </option>
                ))}
              </select>

              <div className="sf-search-wrap">
                <IconSearch size={13} className="sf-search-icon" aria-hidden="true" />
                <input
                  type="search"
                  className="sf-search-input"
                  aria-label="搜索会话或子代理"
                  placeholder="搜索会话 / 子代理…"
                  value={searchQuery}
                  onChange={(e) => setSearchQuery(e.target.value)}
                />
              </div>
            </div>

            <div className="sf-header-actions">
              <button
                type="button"
                className="sf-action-btn is-treat"
                onClick={() => handleTriggerTreat(null)}
                title="向全场小伙伴投喂咖啡或零食"
              >
                <IconCoffee size={14} aria-hidden="true" />
                <span>全场投喂</span>
              </button>
              <button
                type="button"
                className={`sf-action-btn${loungeEnabled ? ' is-active' : ''}`}
                aria-pressed={loungeEnabled}
                onClick={() => setLoungeEnabled((v) => !v)}
                title={loungeEnabled ? '点击让茶水间的小伙伴全部回到各自项目工位' : '点击让空闲小伙伴去右侧茶水间休息'}
              >
                <IconSparkles size={14} aria-hidden="true" />
                <span>{loungeEnabled ? '茶水间已开' : '全员回工位'}</span>
              </button>
              <button
                type="button"
                className="sf-action-btn is-icon"
                onClick={handleTogglePaused}
                aria-label={paused ? '恢复人偶动画' : '暂停人偶动画'}
                title={paused ? '恢复 Live2D 人偶动画' : '暂停 Live2D 人偶动画'}
              >
                {paused ? <IconPlayerPlay size={14} aria-hidden="true" /> : <IconPlayerPause size={14} aria-hidden="true" />}
              </button>
              <button
                type="button"
                className="sf-action-btn is-icon"
                onClick={() => void pollSwarms()}
                disabled={refreshingSwarms}
                aria-label="刷新子代理状态"
                title="刷新活跃会话的原生子代理与蜂群成员"
              >
                <IconRefresh size={14} className={refreshingSwarms ? 'sf-spin' : undefined} aria-hidden="true" />
              </button>
            </div>
          </div>
        </header>

        {/* Interactive 2.5D Office Floor Layer positioned directly over the painted hardwood + terrazzo room */}
        <main className={`sf-floor-layout${loungeEnabled && filter !== 'working_only' ? ' has-lounge' : ''}`}>
          {/* Open Herringbone Hardwood Studio Floor (left & center 74%) */}
          <div className="sf-work-zone" aria-label="项目工位区">
            {model.islands.length === 0 ? (
              <div className="sf-empty-floor">
                <div className="sf-empty-emoji" aria-hidden="true">🪑</div>
                <p className="sf-empty-title">
                  {filter === 'working_only'
                    ? '当前没有正在运行或待审批的工位'
                    : '没有匹配的会话工位'}
                </p>
                <p className="sf-empty-sub">
                  {filter === 'working_only'
                    ? '小伙伴们都在右侧茶水吧台摸鱼呢，切换到「活跃优先」或「全部未归档」看看他们吧。'
                    : '调整上方筛选条件或去发起一个新会话，小伙伴会立刻入座开工。'}
                </p>
                {filter !== 'active_priority' && (
                  <button
                    type="button"
                    className="sf-action-btn is-treat"
                    onClick={() => {
                      selectFilter('active_priority')
                      selectProjectFilter('')
                      setSearchQuery('')
                    }}
                  >
                    切回活跃优先
                  </button>
                )}
              </div>
            ) : (
              model.islands.map((island, idx) => (
                <ProjectIslandCard
                  key={island.projectKey}
                  island={island}
                  islandIndex={idx}
                  totalIslands={model.islands.length}
                  selectedId={selectedId}
                  hoveredId={hoveredId}
                  pokedId={pokedId}
                  treatWave={treatWave}
                  treatTargetId={treatTargetId}
                  treatEmoji={currentTreat.emoji}
                  paused={paused}
                  liveRigIds={liveRigIds}
                  pokeCounts={pokeCounts}
                  moodTick={moodTick}
                  onSelect={handleSelectActor}
                  onDoubleClick={(actor) => void handleOpenActorSession(actor)}
                  onHoverChange={setHoveredId}
                />
              ))
            )}
          </div>

          {/* Right Wing: Open Cafe Terrace directly on the painted terrazzo floor below the espresso bar & cat */}
          {loungeEnabled && filter !== 'working_only' && (
            <aside className="sf-lounge-zone" aria-label="茶水休憩区">
              <div className="sf-lounge-plaque">
                <span className="sf-lounge-sign">☕ 茶水吧台</span>
                <span className="sf-island-count">{model.loungeActors.length} 位休息中</span>
              </div>

              {visibleLoungeActors.length === 0 ? (
                <div className="sf-lounge-empty">
                  <span>全员都在工位认真搬砖，吧台暂时空着~</span>
                </div>
              ) : (
                <>
                  <div className="sf-lounge-grid">
                    {visibleLoungeActors.map((actor) => {
                      const isTreat =
                        treatWave > 0 && (!treatTargetId || treatTargetId === actor.id)
                      const useLive =
                        liveRigIds.has(actor.id) ||
                        selectedId === actor.id ||
                        hoveredId === actor.id
                      return (
                        <DeskStationCard
                          key={actor.id}
                          actor={actor}
                          variant="lounge"
                          selected={selectedId === actor.id}
                          poked={pokedId === actor.id}
                          treatActive={isTreat}
                          treatEmoji={currentTreat.emoji}
                          paused={paused}
                          useLiveRig={useLive}
                          impulseKey={(pokeCounts[actor.id] || 0) + (isTreat ? treatWave * 10 : 0)}
                          moodTick={moodTick}
                          onSelect={handleSelectActor}
                          onDoubleClick={(a) => void handleOpenActorSession(a)}
                          onHoverChange={setHoveredId}
                        />
                      )
                    })}
                  </div>
                  {hiddenLoungeCount > 0 && (
                    <button
                      type="button"
                      className="sf-lounge-more-btn"
                      onClick={() => setLoungeVisibleLimit((n) => n + LOUNGE_EXPAND_STEP)}
                    >
                      展开其余 {hiddenLoungeCount} 位摸鱼小伙伴
                    </button>
                  )}
                </>
              )}
            </aside>
          )}
        </main>
      </div>

      {/* Floating Workstation Detail Inspector Card (Single Click) */}
      {selectedActor && (
        <aside
          className="sf-detail-card"
          role="dialog"
          aria-label="工位详情卡"
        >
          <div className="sf-detail-head">
            <div className="sf-detail-avatar">
              <Live2DMascotRig
                characterId={selectedActor.characterId}
                spriteState={selectedActor.spriteState}
                paused={paused}
                framing="bust"
                impulseKey={pokeCounts[selectedActor.id] || 0}
              />
            </div>
            <div className="sf-detail-title-col">
              <div className="sf-detail-title-line">
                <AgentBrandIcon kind={selectedActor.agentKind} size={15} />
                <h3 className="sf-detail-name">{selectedActor.name}</h3>
              </div>
              <div className="sf-detail-meta">
                <span className={`sf-status-tag state-${selectedActor.state}`}>
                  {stateBadgeLabel(selectedActor.state)}
                </span>
                <span>{selectedActor.agentLabel}</span>
                <span>·</span>
                <span>{selectedActor.projectLabel}</span>
                {selectedActor.model && (
                  <>
                    <span>·</span>
                    <span>{selectedActor.model}</span>
                  </>
                )}
              </div>
              <div className="sf-detail-submeta">
                <span>{selectedActor.roleLabel}</span>
                {selectedActor.workspaceTag && (
                  <span className="sf-branch-pill">
                    <IconGitBranch size={11} aria-hidden="true" />
                    <span>{selectedActor.workspaceTag}</span>
                  </span>
                )}
                <span>· {formatAgo(selectedActor.updatedAtMs, nowMs)}</span>
              </div>
            </div>
            <button
              type="button"
              className="sf-detail-close"
              onClick={() => updateSelectedId(null)}
              aria-label="关闭工位详情卡"
            >
              <IconX size={15} aria-hidden="true" />
            </button>
          </div>

          {selectedActor.summary &&
            !(selectedActor.pendingApprovals.length > 0 && selectedActor.summary === selectedActor.pendingApprovals[0]?.title) && (
              <p className="sf-detail-summary">{selectedActor.summary}</p>
            )}

          {selectedActor.parentKey && selectedActor.parentName && (
            <div className="sf-detail-parent">
              <span>所属主控：</span>
              <button
                type="button"
                className="sf-link-btn"
                onClick={() => {
                  const parentId = `session:${selectedActor.parentKey}`
                  if (model.allActorsById[parentId]) {
                    updateSelectedId(parentId)
                  } else {
                    const [aid, sid] = selectedActor.parentKey!.split('::')
                    if (aid && sid) {
                      navigate(`/chat/${encodeURIComponent(sid)}?agent_id=${encodeURIComponent(aid)}`)
                    }
                  }
                }}
              >
                {selectedActor.parentName}
              </button>
            </div>
          )}

          {selectedActor.pendingApprovals.length > 0 && (
            <div className="sf-detail-section is-approval">
              <div className="sf-detail-section-head">
                <IconBellRinging size={13} aria-hidden="true" />
                <span>待审批请求 ({selectedActor.pendingApprovals.length})</span>
              </div>
              <ul className="sf-approval-list">
                {selectedActor.pendingApprovals.map((ap) => {
                  const busy = Boolean(busyApprovalIds[ap.id])
                  return (
                    <li key={ap.id} className="sf-approval-item">
                      <div className="sf-approval-copy">
                        <div className="sf-approval-title">{ap.title || '需要操作确认'}</div>
                        {ap.detail && <div className="sf-approval-detail">{shortText(ap.detail, 110)}</div>}
                      </div>
                      <div className="sf-approval-btns">
                        <button
                          type="button"
                          className="sf-btn-approve"
                          disabled={busy}
                          onClick={() => void handleApprovalDecision(ap, 'approve')}
                        >
                          <IconCheck size={13} aria-hidden="true" />
                          <span>批准</span>
                        </button>
                        <button
                          type="button"
                          className="sf-btn-reject"
                          disabled={busy}
                          onClick={() => void handleApprovalDecision(ap, 'cancel')}
                        >
                          <span>拒绝</span>
                        </button>
                      </div>
                    </li>
                  )
                })}
              </ul>
            </div>
          )}

          {selectedActor.children.length > 0 && (
            <div className="sf-detail-section">
              <div className="sf-detail-section-head">
                <IconUsersGroup size={13} aria-hidden="true" />
                <span>协同子代理 ({selectedActor.children.length})</span>
              </div>
              <ul className="sf-subagent-list">
                {selectedActor.children.map((child) => (
                  <li key={child.id}>
                    <button
                      type="button"
                      className="sf-subagent-item"
                      onClick={() => handleSelectActor(child)}
                    >
                      <span className={`sf-led state-${child.state}`} aria-hidden="true" />
                      <span className="sf-subagent-name">{child.name}</span>
                      <span className="sf-subagent-role">{child.roleLabel}</span>
                      <span className={`sf-status-tag state-${child.state}`}>
                        {stateBadgeLabel(child.state)}
                      </span>
                    </button>
                  </li>
                ))}
              </ul>
            </div>
          )}

          <div className="sf-detail-fun-row">
            <div className="sf-skin-picker" role="group" aria-label="切换人偶形象">
              <span className="sf-fun-label">
                <IconPalette size={12} aria-hidden="true" />
                <span>换装</span>
              </span>
              {ALL_LIVE2D_CHARACTER_IDS.map((skinId) => {
                const spec = LIVE2D_CHARACTER_SPECS[skinId]
                const active = selectedActor.characterId === skinId
                return (
                  <button
                    key={skinId}
                    type="button"
                    className={`sf-skin-chip${active ? ' is-active' : ''}`}
                    aria-pressed={active}
                    title={spec.label}
                    onClick={() => handleSelectSkin(selectedActor, skinId)}
                  >
                    {spec.shortLabel}
                  </button>
                )
              })}
            </div>

            <div className="sf-treat-strip" role="group" aria-label="投喂点心">
              <span className="sf-fun-label">投喂</span>
              {TREATS.slice(0, 4).map((t, idx) => (
                <button
                  key={t.label}
                  type="button"
                  className="sf-treat-chip"
                  title={`给 ${selectedActor.name} 投喂${t.label}`}
                  onClick={() => handleTriggerTreat(selectedActor.id, idx)}
                >
                  {t.emoji}
                </button>
              ))}
            </div>
          </div>

          <div className="sf-detail-footer">
            <button
              type="button"
              className="sf-enter-btn"
              disabled={openingId === selectedActor.id}
              onClick={() => void handleOpenActorSession(selectedActor)}
            >
              <IconArrowUpRight size={15} aria-hidden="true" />
              <span>{openingId === selectedActor.id ? '正在进入…' : '进入会话'}</span>
            </button>
          </div>
        </aside>
      )}
    </div>
  )
}
