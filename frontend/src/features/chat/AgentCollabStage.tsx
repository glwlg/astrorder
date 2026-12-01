import { useEffect, useMemo, useRef, useState } from 'react'
import {
  IconArrowUpRight,
  IconCoffee,
  IconLayoutSidebarRightCollapse,
  IconListDetails,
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
import './agentCollabStage.css'

export interface AgentCollabStageProps {
  session: Session
  agent?: Agent
  agents: Record<string, Agent>
  allSessions: readonly Session[]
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

type RobotModelKind = 'antigravity' | 'codex' | 'hermes' | 'default'
type RobotSpriteState = 'working' | 'idle' | 'approval' | 'happy'

const WORKING_QUIPS = ['狂敲键盘中…', '思路通了⚡', '认真干活ing', '马上搞定!', '查源码中…']
const RESEARCH_QUIPS = ['翻资料ing…', '找到线索了!', '火速调研中', '拆解细节中…']
const WAITING_QUIPS = ['喝口咖啡☕', '随时待命~', '小憩片刻', '摸会鱼🐟']
const DONE_QUIPS = ['搞定收工✨', '交卷啦~', '圆满完成!']
const APPROVAL_QUIPS = ['老板批一下🙋', '等您点头~']
const FAILED_QUIPS = ['CPU冒烟啦💨', '遇到点小状况']
const POKE_QUIPS = ['别戳啦在写了!', '给加鸡腿吗🍗', '收到收到!', '嘿嘿干嘛呀', '咖啡续命中☕']
const COFFEE_QUIPS = ['满血复活☕', '好喝!!✨', '动力+100%⚡', '谢谢老板❤️']

function hashIndex(seed: string, length: number): number {
  let h = 0
  for (let i = 0; i < seed.length; i++) {
    h = (h * 31 + seed.charCodeAt(i)) | 0
  }
  return Math.abs(h) % Math.max(1, length)
}

function shortBotName(name: string, max = 12): string {
  const clean = name.trim()
  if (clean.length <= max) return clean
  return `${clean.slice(0, max - 1).trimEnd()}…`
}

function asAgentKind(kind?: string): AgentKind | undefined {
  if (!kind || kind === 'agent') return undefined
  return kind as AgentKind
}

function resolveRobotModelKind(agentKind?: string): RobotModelKind {
  const k = (agentKind || '').toLowerCase()
  if (k === 'antigravity' || k === 'antigravity-ssh' || k.includes('agy')) return 'antigravity'
  if (k === 'codex') return 'codex'
  if (k === 'hermes') return 'hermes'
  return 'default'
}

function resolveRobotSpriteState(
  state: CollabState,
  isPoked: boolean,
  coffeeActive: boolean,
): RobotSpriteState {
  if (coffeeActive || isPoked || state === 'done') return 'happy'
  if (state === 'approval') return 'approval'
  if (state === 'working') return 'working'
  return 'idle'
}

function robotSpriteUrl(kind: RobotModelKind, spriteState: RobotSpriteState): string {
  return `/studio-robots/${kind}/${spriteState}.webp`
}

function pickBubble(
  unit: CollabUnit,
  pokeCount: number,
  coffeeWave: number,
  isPoked: boolean,
): { text: string; tone: 'working' | 'approval' | 'cheer' | 'idle' } {
  if (coffeeWave > 0) {
    return {
      text: COFFEE_QUIPS[hashIndex(`${unit.id}:${coffeeWave}`, COFFEE_QUIPS.length)],
      tone: 'cheer',
    }
  }
  if (isPoked) {
    return {
      text: POKE_QUIPS[hashIndex(`${unit.id}:${pokeCount}`, POKE_QUIPS.length)],
      tone: 'cheer',
    }
  }
  if (unit.state === 'approval') {
    return {
      text: APPROVAL_QUIPS[hashIndex(unit.id, APPROVAL_QUIPS.length)],
      tone: 'approval',
    }
  }
  if (unit.state === 'working') {
    const isResearch = /research|audit|review|调研|审查/i.test(`${unit.role} ${unit.name}`)
    const pool = isResearch ? RESEARCH_QUIPS : WORKING_QUIPS
    return {
      text: pool[hashIndex(unit.id, pool.length)],
      tone: 'working',
    }
  }
  if (unit.state === 'failed') {
    return {
      text: FAILED_QUIPS[hashIndex(unit.id, FAILED_QUIPS.length)],
      tone: 'idle',
    }
  }
  if (unit.state === 'done') {
    return {
      text: DONE_QUIPS[hashIndex(unit.id, DONE_QUIPS.length)],
      tone: 'idle',
    }
  }
  return {
    text: WAITING_QUIPS[hashIndex(unit.id, WAITING_QUIPS.length)],
    tone: 'idle',
  }
}

function FlightPaths({ units }: { units: readonly CollabUnit[] }) {
  if (units.length === 0) return null
  const twoCols = units.length > 1
  const leftLive = units.some((u, i) => (!twoCols || i % 2 === 0) && u.state === 'working')
  const rightLive = twoCols && units.some((u, i) => i % 2 === 1 && u.state === 'working')

  return (
    <svg className="acs-flight-svg" viewBox="0 0 200 26" preserveAspectRatio="none" aria-hidden="true">
      {twoCols ? (
        <>
          <path d="M 100 0 C 100 14, 52 9, 52 24" className={`acs-flight-path${leftLive ? ' is-live' : ''}`} />
          <path d="M 100 0 C 100 14, 148 9, 148 24" className={`acs-flight-path${rightLive ? ' is-live' : ''}`} />
        </>
      ) : (
        <line x1="100" y1="0" x2="100" y2="24" className={`acs-flight-path${leftLive ? ' is-live' : ''}`} />
      )}
    </svg>
  )
}

export function AgentCollabStage({
  session,
  agent,
  agents,
  allSessions,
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
  const [pokeCounts, setPokeCounts] = useState<Record<string, number>>({})
  const [coffeeWave, setCoffeeWave] = useState(0)
  const [openingId, setOpeningId] = useState<string | null>(null)
  const pokeTimerRef = useRef<number | null>(null)
  const coffeeTimerRef = useRef<number | null>(null)

  useEffect(() => {
    return () => {
      if (pokeTimerRef.current) window.clearTimeout(pokeTimerRef.current)
      if (coffeeTimerRef.current) window.clearTimeout(coffeeTimerRef.current)
    }
  }, [])

  const model = useMemo(
    () =>
      buildAgentCollabModel({
        session,
        agent,
        agents,
        allSessions,
        tasks,
        messages,
        swarm,
      }),
    [agent, agents, allSessions, messages, session, swarm, tasks],
  )

  const visibleWorkers = model.collaborators.slice(0, 4)
  const visiblePeers = model.projectPeers.slice(0, 3)

  const allUnits = useMemo<CollabUnit[]>(
    () => [model.coordinator, ...visibleWorkers, ...visiblePeers],
    [model.coordinator, visiblePeers, visibleWorkers],
  )

  // Warm browser image cache for happy reactions of visible characters so poke/coffee flips instantly.
  const visibleKindsKey = useMemo(() => {
    const kinds = new Set<RobotModelKind>()
    for (const unit of allUnits) kinds.add(resolveRobotModelKind(unit.agentKind))
    return [...kinds].sort().join(',')
  }, [allUnits])

  useEffect(() => {
    if (collapsed || typeof Image === 'undefined') return
    for (const kind of visibleKindsKey.split(',').filter(Boolean) as RobotModelKind[]) {
      const preload = new Image()
      preload.src = robotSpriteUrl(kind, 'happy')
    }
  }, [collapsed, visibleKindsKey])

  const selectedUnit = useMemo(
    () => (selectedId ? allUnits.find((u) => u.id === selectedId) || null : null),
    [allUnits, selectedId],
  )

  function handlePokeActor(unit: CollabUnit) {
    setSelectedId((prev) => (prev === unit.id ? null : unit.id))
    setPokedId(unit.id)
    setPokeCounts((prev) => ({ ...prev, [unit.id]: (prev[unit.id] || 0) + 1 }))
    if (pokeTimerRef.current) window.clearTimeout(pokeTimerRef.current)
    pokeTimerRef.current = window.setTimeout(() => {
      setPokedId((curr) => (curr === unit.id ? null : curr))
    }, 1800)
  }

  function handleFeedCoffee() {
    setCoffeeWave((prev) => prev + 1)
    if (coffeeTimerRef.current) window.clearTimeout(coffeeTimerRef.current)
    coffeeTimerRef.current = window.setTimeout(() => {
      setCoffeeWave(0)
    }, 2800)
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

  const totalLiveWorking =
    (model.coordinator.state === 'working' ? 1 : 0) +
    model.counts.working +
    model.counts.workingPeers
  const totalBotsInRoom = 1 + visibleWorkers.length + visiblePeers.length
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

  const renderActor = (unit: CollabUnit, variant: 'boss' | 'worker' | 'peer') => {
    const isPoked = pokedId === unit.id
    const isSelected = selectedId === unit.id
    const bubble = pickBubble(unit, pokeCounts[unit.id] || 0, coffeeWave, isPoked)
    const modelKind = resolveRobotModelKind(unit.agentKind)
    const spriteState = resolveRobotSpriteState(unit.state, isPoked, coffeeWave > 0)
    const spriteSrc = robotSpriteUrl(modelKind, spriteState)

    return (
      <button
        key={unit.id}
        type="button"
        className={`acs-actor is-${variant}${isSelected ? ' is-selected' : ''}`}
        data-state={unit.state}
        data-poked={isPoked}
        data-model-kind={modelKind}
        data-sprite-state={spriteState}
        onClick={() => handlePokeActor(unit)}
        aria-label={unit.name}
        title={`${unit.name}（点击戳一戳）`}
      >
        <span className="acs-bubble" data-tone={bubble.tone}>
          {bubble.text}
        </span>
        <div className="acs-bot-figure">
          <img
            className="acs-bot-sprite"
            src={spriteSrc}
            alt=""
            aria-hidden="true"
            width={256}
            height={256}
            decoding="async"
            draggable={false}
          />
          {unit.state === 'failed' && !isPoked && coffeeWave === 0 && (
            <span className="acs-failed-puff" aria-hidden="true">💨</span>
          )}
          {(isPoked || coffeeWave > 0) && (
            <span className="acs-status-sticker" aria-hidden="true">
              {coffeeWave > 0 ? '☕' : '✨'}
            </span>
          )}
        </div>
        <span className="acs-nameplate">
          <span className="acs-led" data-state={unit.state} aria-hidden="true" />
          <span className="acs-nameplate-text">{shortBotName(unit.name, variant === 'boss' ? 14 : 9)}</span>
          {variant === 'boss' && <span className="acs-boss-pip">主控</span>}
        </span>
      </button>
    )
  }

  return (
    <aside className="agent-collab-stage" aria-label="工位小剧场">
      {/* Minimal single-line top bar */}
      <header className="acs-top-bar">
        <div className="acs-top-brand">
          <span className="acs-led" data-state={ledState} aria-hidden="true" />
          <h2 className="acs-top-title">工位小剧场</h2>
          <span className={`acs-top-badge${totalLiveWorking > 0 ? ' is-live' : ''}`}>
            {totalLiveWorking > 0 ? `${totalLiveWorking} 干活中` : `${totalBotsInRoom} 位在线`}
          </span>
        </div>
        <div className="acs-top-actions">
          {swarmSupported && onRefreshSwarm && (
            <button
              type="button"
              className="acs-icon-btn"
              data-spinning={swarmFetching}
              onClick={onRefreshSwarm}
              aria-label="刷新工位状态"
              title="刷新工位状态"
            >
              <IconRefresh size={14} aria-hidden="true" />
            </button>
          )}
          <button
            type="button"
            className="acs-icon-btn"
            onClick={onToggleCollapsed}
            aria-label="收起工位小剧场"
            title="收起工位小剧场"
          >
            <IconLayoutSidebarRightCollapse size={15} aria-hidden="true" />
          </button>
        </div>
      </header>

      {/* Seamless Cycles Cyclorama Diorama Studio */}
      <div className="acs-studio-room">
        <div className="acs-studio-crest" aria-hidden="true">
          <span className="acs-crest-tag">ET66 · STUDIO</span>
          <span className="acs-crest-dots">
            <span />
            <span />
            <span />
          </span>
        </div>

        {/* Main 3D Figurine Floor */}
        <div className="acs-stage-floor">
          <div className="acs-boss-zone">
            {renderActor(model.coordinator, 'boss')}
          </div>

          {visibleWorkers.length > 0 ? (
            <>
              <FlightPaths units={visibleWorkers} />
              <div
                className="acs-workers-zone"
                data-cols={visibleWorkers.length === 1 ? '1' : '2'}
              >
                {visibleWorkers.map((unit) => renderActor(unit, 'worker'))}
              </div>
              {model.archivedCollaborators.length > 0 && onOpenSwarmPanel && (
                <button
                  type="button"
                  className="acs-past-note"
                  onClick={onOpenSwarmPanel}
                >
                  另有 {model.archivedCollaborators.length} 位小帮手已下班 →
                </button>
              )}
            </>
          ) : (
            <>
              <div className="acs-empty-seats" aria-hidden="true">
                <div className="acs-plinth">
                  <span className="acs-plinth-pad" />
                  <span>空工位</span>
                </div>
                <div className="acs-plinth">
                  <span className="acs-plinth-pad" />
                  <span>空工位</span>
                </div>
              </div>
              <p className="acs-solo-hint">喊子代理或 Swarm 干活时，小伙伴会来这里入座</p>
            </>
          )}

          {/* Tiny on-click popover card (ONLY shown when user taps a bot) */}
          {selectedUnit && (
            <div className="acs-mini-card" role="region" aria-label="小伙伴小名片">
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
              </div>
            </div>
          )}
        </div>

        {/* Neighboring Tea Corner for same-project bots across all Agents */}
        {visiblePeers.length > 0 && (
          <div className="acs-lounge" aria-label="隔壁工位">
            <div className="acs-lounge-label">
              <span>隔壁工位 · 茶水间</span>
              {model.counts.projectPeers > visiblePeers.length && (
                <span>+{model.counts.projectPeers - visiblePeers.length}</span>
              )}
            </div>
            <div className="acs-lounge-row">
              {visiblePeers.map((peer) => renderActor(peer, 'peer'))}
            </div>
          </div>
        )}
      </div>

      {/* Playful 2-button Toy Bar */}
      <div className="acs-toy-bar">
        <button
          type="button"
          className="acs-toy-btn"
          onClick={handleFeedCoffee}
        >
          <IconCoffee size={15} aria-hidden="true" />
          <span>投喂咖啡</span>
        </button>
        {onOpenMultiReview ? (
          <button
            type="button"
            className="acs-toy-btn"
            onClick={onOpenMultiReview}
          >
            <IconSparkles size={15} aria-hidden="true" />
            <span>摇人干活</span>
          </button>
        ) : onOpenSwarmPanel ? (
          <button
            type="button"
            className="acs-toy-btn"
            onClick={onOpenSwarmPanel}
          >
            <IconSparkles size={15} aria-hidden="true" />
            <span>看蜂群</span>
          </button>
        ) : null}
      </div>
    </aside>
  )
}
