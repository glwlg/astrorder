import {
  IconArrowRight,
  IconBolt,
  IconBookmark,
  IconBrandTelegram,
  IconCheck,
  IconCopy,
  IconEdit,
  IconGavel,
  IconMapPin,
  IconMoonStars,
  IconPin,
  IconPinnedOff,
  IconPlayerPlay,
  IconPlus,
  IconRefresh,
  IconRocket,
  IconScale,
  IconSend,
  IconShieldLock,
  IconTrash,
  IconVolume,
  IconX,
} from '@tabler/icons-react'
import { useEffect, useMemo, useState } from 'react'
import { SkeuoIcon } from '../../components/SkeuoIcon'
import type {
  NoosphereBattleBriefing,
  NoosphereCaptureRequest,
  NoosphereCrossRealmScheduleHint,
  NoosphereDecisionCalibrationStats,
  NoosphereDecisionsResponse,
  NoosphereDreamRun,
  NoosphereLaunchWarRoomRequest,
  NoosphereMemory,
  NoosphereMirrorResponse,
  NoosphereOpenLoop,
  NoosphereOpenLoopsResponse,
  NoosphereOverviewResponse,
  NoospherePreFlightPack,
  NoosphereProposal,
  NoosphereReflexRunLog,
  NoosphereSayDoGapReport,
  NoosphereStandingOrder,
  NoosphereWarRoomMission,
} from '../../api/client'
import { MarkdownContent } from '../../components/MarkdownContent'
import { provenanceLabel, realmAccentColor } from './constellationLayout'
import {
  autonomyLevelLabel,
  getFirstWritableRealmId,
  getRealmBlueprint,
  resolveRealmKind,
  resolveRealmKindFromOverview,
  type RealmKind,
} from './realmBlueprint'

interface PulseSpaceProps {
  overview: NoosphereOverviewResponse
  avatarPluginEnabled?: boolean
  dreamTimeLabel?: string
  scheduleRadarItems?: NoosphereCrossRealmScheduleHint[]
  loopsData?: NoosphereOpenLoopsResponse
  briefings: NoosphereBattleBriefing[]
  preflightPacks: NoospherePreFlightPack[]
  dreamRuns: NoosphereDreamRun[]
  decisionStats?: NoosphereDecisionCalibrationStats
  decisionsData?: NoosphereDecisionsResponse
  // Loading flags
  mirrorPrompt: string
  onMirrorPromptChange: (val: string) => void
  mirrorResult: NoosphereMirrorResponse | null
  mirrorLoading: boolean
  captureLoading: boolean
  assimilateLoading: boolean
  dreamLoading: boolean
  briefingLoading: boolean
  loopResolvingId: string | null
  preflightActingId: string | null
  // Callbacks
  onRunMirror: (prompt: string, saveAsMemory?: boolean, allowExternalLLM?: boolean) => void
  onCaptureThought: (
    content: string,
    kind?: string,
    opts?: { realmId?: string; scheduled_date?: string; time_range?: string; time_blocking?: boolean },
  ) => void
  onUpdateMemory?: (payload: NoosphereCaptureRequest & { id: string }) => void
  onSelectRealm?: (realmId: string) => void
  onResolveProposal: (id: string, action: 'accept' | 'dismiss', overrides?: Record<string, unknown>) => void
  onBatchResolveProposals?: (action: 'accept' | 'dismiss') => void
  batchResolvingProposals?: boolean
  onAssimilate: () => void
  onRunDream: () => void
  onResolveLoop: (
    loop: NoosphereOpenLoop,
    action: 'close' | 'draft_nudge' | 'delegate' | 'restore',
  ) => Promise<string | undefined>
  onGenerateBriefing: (kind: 'pre_meeting' | 'morning' | 'evening', topic?: string, broadcast?: boolean) => void
  onActPreFlight: (pack: NoospherePreFlightPack, action: 'approve' | 'reject' | 'dispatch_fix' | 'escalate_council' | 'dismiss') => void
  onReevaluatePreFlight?: (pack: NoospherePreFlightPack) => void
  onOpenNewPreFlight: () => void
  onOpenCouncil: (prefillPrompt?: string) => void
  onOpenDecisionDrawer: () => void
  onOpenSession: (sessionKey: string) => void
  onJumpToConstellation: (entityId?: string) => void
  onStartSessionWithCapsule: (capsulePrompt: string) => void
  onCopyText: (text: string, label: string) => void
  // V4 Engines (War Room, Standing Orders, Say-Do Gap)
  warRoomMissions?: NoosphereWarRoomMission[]
  warRoomLoading?: boolean
  onLaunchWarRoom?: (req: NoosphereLaunchWarRoomRequest) => void
  standingOrders?: NoosphereStandingOrder[]
  reflexLogs?: NoosphereReflexRunLog[]
  reflexRunningId?: string | null
  onToggleStandingOrder?: (order: NoosphereStandingOrder, enabled: boolean) => void
  onRunStandingOrder?: (orderId: string) => void
  onCreateStandingOrder?: (order: Partial<NoosphereStandingOrder>) => void
  onDeleteStandingOrder?: (orderId: string) => void
  sayDoGap?: NoosphereSayDoGapReport
  sayDoLoading?: boolean
  onRefreshSayDoGap?: () => void
}

export type PulseRealmMode = RealmKind

export function resolvePulseRealmMode(overview: NoosphereOverviewResponse): PulseRealmMode {
  return resolveRealmKindFromOverview(overview)
}

function describeArc(cx: number, cy: number, r: number, startAngle: number, endAngle: number): string {
  const rad = (deg: number) => ((deg - 90) * Math.PI) / 180
  const x1 = cx + r * Math.cos(rad(startAngle))
  const y1 = cy + r * Math.sin(rad(startAngle))
  const x2 = cx + r * Math.cos(rad(endAngle))
  const y2 = cy + r * Math.sin(rad(endAngle))
  const large = endAngle - startAngle > 180 ? 1 : 0
  return `M ${x1.toFixed(2)} ${y1.toFixed(2)} A ${r} ${r} 0 ${large} 1 ${x2.toFixed(2)} ${y2.toFixed(2)}`
}

export function PulseSpace({
  overview,
  avatarPluginEnabled = false,
  dreamTimeLabel = '03:00',
  scheduleRadarItems,
  loopsData,
  briefings,
  preflightPacks,
  dreamRuns,
  decisionStats,
  decisionsData,
  mirrorPrompt,
  onMirrorPromptChange,
  mirrorResult,
  mirrorLoading,
  captureLoading,
  dreamLoading,
  briefingLoading,
  loopResolvingId,
  preflightActingId,
  onRunMirror,
  onCaptureThought,
  onUpdateMemory,
  onSelectRealm,
  onResolveProposal,
  onBatchResolveProposals,
  batchResolvingProposals = false,
  onRunDream,
  onResolveLoop,
  onGenerateBriefing,
  onActPreFlight,
  onReevaluatePreFlight,
  onOpenNewPreFlight,
  onOpenCouncil,
  onOpenDecisionDrawer,
  onJumpToConstellation,
  onStartSessionWithCapsule,
  onCopyText,
  onOpenSession,
  warRoomMissions = [],
  warRoomLoading = false,
  onLaunchWarRoom,
  standingOrders = [],
  reflexLogs = [],
  reflexRunningId = null,
  onToggleStandingOrder,
  onRunStandingOrder,
  onCreateStandingOrder,
  onDeleteStandingOrder,
  sayDoGap,
  sayDoLoading = false,
  onRefreshSayDoGap,
}: PulseSpaceProps) {
  const realmMode = useMemo(() => resolvePulseRealmMode(overview), [overview])
  const activeRealm = useMemo(
    () => (overview.active_realm_id ? overview.realms.find((r) => r.id === overview.active_realm_id) || null : null),
    [overview.active_realm_id, overview.realms],
  )
  const blueprint = useMemo(
    () => getRealmBlueprint(realmMode, activeRealm?.name),
    [activeRealm?.name, realmMode],
  )
  const activeRealms = useMemo(() => overview.realms.filter((r) => !r.archived), [overview.realms])
  const defaultWriteRealmId = useMemo(
    () => getFirstWritableRealmId(overview.realms, overview.active_realm_id),
    [overview.active_realm_id, overview.realms],
  )

  const [loopTab, setLoopTab] = useState<'owed_to_me' | 'my_commitments' | 'stalled_loops' | 'delegated_loops'>('owed_to_me')
  const [nudgeDrafts, setNudgeDrafts] = useState<Record<string, string>>({})
  const [meetingTopic, setMeetingTopic] = useState('')
  const [selectedBriefIndex, setSelectedBriefIndex] = useState(0)

  // Life / Custom quick note + schedule picker + expand + inline edit
  const [lifeQuickNote, setLifeQuickNote] = useState('')
  const [lifeScheduledDate, setLifeScheduledDate] = useState('')
  const [lifeTimeBlocking, setLifeTimeBlocking] = useState(false)
  const [expandLifeMemories, setExpandLifeMemories] = useState(false)
  const [editingLifeMemId, setEditingLifeMemId] = useState<string | null>(null)
  const [editingLifeMemTitle, setEditingLifeMemTitle] = useState('')
  const [editingLifeMemContent, setEditingLifeMemContent] = useState('')

  // Panoramic mirror quick capture realm selector
  const [panoramicCaptureRealmId, setPanoramicCaptureRealmId] = useState(defaultWriteRealmId)

  // Proposals edit & batch dismiss 2-click confirmation
  const [editingProposalId, setEditingProposalId] = useState<string | null>(null)
  const [editTitle, setEditTitle] = useState('')
  const [editSummary, setEditSummary] = useState('')
  const [confirmBatchDismiss, setConfirmBatchDismiss] = useState(false)

  // V4 local states
  const [warObjective, setWarObjective] = useState('')
  const [warDispatch, setWarDispatch] = useState(false)
  const [warPushIM, setWarPushIM] = useState(false)
  const [showNewOrder, setShowNewOrder] = useState(false)
  const [newOrderName, setNewOrderName] = useState('')
  const [newOrderTrigger, setNewOrderTrigger] = useState<NoosphereStandingOrder['trigger_type']>('oa_sentinel')
  const [newOrderAction, setNewOrderAction] = useState<NoosphereStandingOrder['action_kind']>('preflight_and_push_im')
  const [newOrderPushIM, setNewOrderPushIM] = useState(true)
  const [confirmDeleteOrderId, setConfirmDeleteOrderId] = useState<string | null>(null)

  useEffect(() => {
    setSelectedBriefIndex(0)
    setConfirmBatchDismiss(false)
    setConfirmDeleteOrderId(null)
    setExpandLifeMemories(false)
    setEditingLifeMemId(null)
    setPanoramicCaptureRealmId(defaultWriteRealmId)
  }, [defaultWriteRealmId, overview.active_realm_id])

  const latestWarMission = warRoomMissions[0] || null
  const isSinglePersonalRealm = realmMode === 'life' || realmMode === 'invest' || realmMode === 'custom'

  const hasRealCalibration = Boolean(decisionStats?.has_real_calibration)
  const gaugeScore = hasRealCalibration
    ? Math.round(decisionStats?.accuracy_rate ?? 0)
    : Math.round(overview.stats.sync_score || 0)

  const realmVitalityRows = useMemo(() => {
    const map = overview.stats.realm_vitality || {}
    const sourceRealms = isSinglePersonalRealm && activeRealm ? [activeRealm] : overview.realms.slice(0, 3)
    return sourceRealms.map((rm) => ({
      realm: rm,
      score: Math.round(map[rm.id] ?? 12),
      color: realmAccentColor(rm.accent),
    }))
  }, [activeRealm, isSinglePersonalRealm, overview.realms, overview.stats.realm_vitality])

  // Graduated Braun dial arcs per realm
  const dialArcs = useMemo(() => {
    if (isSinglePersonalRealm && realmVitalityRows.length === 1) {
      const row = realmVitalityRows[0]
      const span = Math.max(24, Math.min(330, (row.score / 100) * 330))
      return [{ id: row.realm.id, color: row.color, path: describeArc(90, 90, 68, 12, 12 + span) }]
    }
    const baseAngles = [12, 134, 246]
    return realmVitalityRows.map((row, idx) => {
      const start = baseAngles[idx] ?? idx * 110
      const span = Math.max(14, Math.min(96, (row.score / 100) * 96))
      return {
        id: row.realm.id,
        color: row.color,
        path: describeArc(90, 90, 68, start, start + span),
      }
    })
  }, [isSinglePersonalRealm, realmVitalityRows])

  const owedList = loopsData?.owed_to_me || []
  const mineList = loopsData?.my_commitments || []
  const stalledList = loopsData?.stalled_loops || []
  const delegatedList = loopsData?.delegated_loops || []
  const activeLoopRows =
    loopTab === 'owed_to_me'
      ? owedList
      : loopTab === 'my_commitments'
        ? mineList
        : loopTab === 'delegated_loops'
          ? delegatedList
          : stalledList

  const safeBriefIndex = selectedBriefIndex < briefings.length ? selectedBriefIndex : 0
  const activeBrief = briefings[safeBriefIndex] || null
  const latestDream = dreamRuns[0] || null
  const pendingPacks = preflightPacks.filter((p) => p.status === 'pending')
  const hasLocalFallbackPack = pendingPacks.some((p) => p.evaluation_mode === 'local')
  const openModelSettings = () => {
    window.dispatchEvent(new CustomEvent('astrorder:open-settings', { detail: { tab: 'models' } }))
  }

  const quickPrompts = useMemo(() => {
    if (realmMode !== 'work') {
      return blueprint.pulseQuickPrompts
    }
    const list: string[] = []
    if (overview.live_todos[0]) {
      const raw = overview.live_todos[0].text.replace(/^\[[^\]]+\]\s*/, '').trim()
      const clean = raw.length > 14 ? `${raw.slice(0, 14)}…` : raw
      list.push(`按我的原则，怎么推进「${clean}」？`)
    }
    const proj = overview.entities.find((e) => !e.is_self && e.kind === 'project')
    if (proj) {
      const pName = proj.name.length > 12 ? `${proj.name.slice(0, 12)}…` : proj.name
      list.push(`${pName} 当前最该守住哪条底线？`)
    }
    for (const fallback of blueprint.pulseQuickPrompts) {
      if (list.length >= 2) break
      if (!list.includes(fallback)) list.push(fallback)
    }
    return list.slice(0, 2)
  }, [blueprint.pulseQuickPrompts, overview.entities, overview.live_todos, realmMode])

  // Privacy-safe cross-realm schedule radar items (merged from live schedule-radar API + overview fallback)
  const mergedRadarItems = useMemo(() => {
    const raw = [
      ...(scheduleRadarItems || []),
      ...(overview.cross_realm_conflicts || []),
    ]
    const seen = new Set<string>()
    const out: NoosphereCrossRealmScheduleHint[] = []
    for (const item of raw) {
      const dateStr = item.scheduled_date || item.date_label || ''
      const key = `${item.realm_id || ''}|${dateStr}|${item.time_range || ''}|${item.title}`
      if (seen.has(key)) continue
      seen.add(key)
      out.push(item)
    }
    return out
  }, [overview.cross_realm_conflicts, scheduleRadarItems])

  const allPersonalMemories = useMemo(
    () =>
      overview.memories
        .filter((m) => m.status !== 'superseded')
        .sort((a, b) => Number(Boolean(b.pinned)) - Number(Boolean(a.pinned))),
    [overview.memories],
  )
  const visiblePersonalMemories = expandLifeMemories
    ? allPersonalMemories
    : allPersonalMemories.slice(0, 5)

  const investWatchAssets = useMemo(
    () =>
      overview.entities
        .filter((e) => !e.is_self && (e.kind === 'asset' || e.kind === 'goal' || e.kind === 'concept'))
        .sort((a, b) => (b.importance || 0) - (a.importance || 0))
        .slice(0, 5),
    [overview.entities],
  )
  const pendingDecisions = useMemo(
    () => (decisionsData?.due?.length ? decisionsData.due : (decisionsData?.items || []).filter((d) => d.outcome === 'pending')),
    [decisionsData],
  )

  const gaugeTitle =
    realmMode === 'life'
      ? `${activeRealm?.name || '生活'}档案`
      : realmMode === 'invest'
        ? `${activeRealm?.name || '个人投资'}档案`
        : realmMode === 'custom'
          ? `${activeRealm?.name || '专属领域'}档案`
          : hasRealCalibration
            ? '决策吻合度'
            : realmMode === 'panoramic'
              ? '全域识海同步度'
              : '识海同步度'
  const gaugeSubtitle = hasRealCalibration
    ? `近 ${decisionStats?.calibrated_count} 项决策回访 · ${decisionStats?.accurate_count} 项吻合`
    : isSinglePersonalRealm
      ? activeRealm?.subtitle
        ? `${activeRealm.subtitle} · 档案完整度`
        : '本域档案完整度'
      : '识海档案同步完整度'
  const statLabels =
    realmMode === 'life'
      ? { entity: '人物与地点', principle: '生活原则', memory: '生活记忆' }
      : realmMode === 'invest'
        ? { entity: '标的与节点', principle: '交易纪律', memory: '复盘记忆' }
        : realmMode === 'custom'
          ? { entity: '领域节点', principle: '领域原则', memory: '领域记忆' }
          : { entity: '节点', principle: '原则', memory: '记忆' }

  const startEditProposal = (p: NoosphereProposal) => {
    setEditingProposalId(p.id)
    setEditTitle(p.title)
    setEditSummary(p.summary)
  }

  const submitEditProposal = (id: string) => {
    onResolveProposal(id, 'accept', { title: editTitle.trim(), summary: editSummary.trim() })
    setEditingProposalId(null)
  }

  const handleDraftNudge = async (lp: NoosphereOpenLoop) => {
    const text = await onResolveLoop(lp, 'draft_nudge')
    if (text) {
      setNudgeDrafts((prev) => ({ ...prev, [lp.id]: text }))
    }
  }

  const startEditLifeMemory = (m: NoosphereMemory) => {
    setEditingLifeMemId(m.id)
    setEditingLifeMemTitle(m.title)
    setEditingLifeMemContent(m.content)
  }

  const saveEditLifeMemory = (m: NoosphereMemory) => {
    if (!onUpdateMemory || (!editingLifeMemTitle.trim() && !editingLifeMemContent.trim())) return
    onUpdateMemory({
      id: m.id,
      realm_id: m.realm_id,
      kind: m.kind,
      title: editingLifeMemTitle.trim() || editingLifeMemContent.trim().slice(0, 32),
      content: editingLifeMemContent.trim() || editingLifeMemTitle.trim(),
      impact: m.impact,
      occurred_at: m.occurred_at,
      scheduled_date: m.scheduled_date,
      time_range: m.time_range,
      time_blocking: m.time_blocking,
      tags: m.tags,
      entity_ids: m.entity_ids,
      pinned: m.pinned,
    })
    setEditingLifeMemId(null)
  }

  const togglePinLifeMemory = (m: NoosphereMemory) => {
    if (!onUpdateMemory) return
    onUpdateMemory({
      id: m.id,
      realm_id: m.realm_id,
      kind: m.kind,
      title: m.title,
      content: m.content,
      impact: m.impact,
      occurred_at: m.occurred_at,
      scheduled_date: m.scheduled_date,
      time_range: m.time_range,
      time_blocking: m.time_blocking,
      tags: m.tags,
      entity_ids: m.entity_ids,
      pinned: !m.pinned,
    })
  }

  const submitPersonalQuickNote = () => {
    const text = lifeQuickNote.trim()
    if (!text || captureLoading) return
    onCaptureThought(text, 'event', {
      scheduled_date: lifeScheduledDate || undefined,
      time_blocking: lifeTimeBlocking || undefined,
    })
    setLifeQuickNote('')
    setLifeScheduledDate('')
    setLifeTimeBlocking(false)
  }

  const gaugeCard = (
    <section className="noo-card noo-calib-gauge-card" aria-label={gaugeTitle} data-testid={`pulse-gauge-${realmMode}`}>
      <div className="noo-card-head-row">
        <h2 className="noo-card-title">{gaugeTitle}</h2>
        {realmMode === 'life' || realmMode === 'custom' ? (
          <button
            type="button"
            className="noo-link-btn"
            onClick={() => onJumpToConstellation()}
          >
            查看脉络 →
          </button>
        ) : (
          <button
            type="button"
            className="noo-link-btn"
            onClick={onOpenDecisionDrawer}
          >
            {decisionStats?.pending_due_count
              ? `${decisionStats.pending_due_count} 项待回访 →`
              : '决策回访 →'}
          </button>
        )}
      </div>

      <div className="noo-gauge-layout">
        <div className="noo-gauge-ring-wrap">
          <svg viewBox="0 0 180 180" width="158" height="158" className="noo-dial-svg" role="img" aria-label={`${gaugeScore}%`}>
            <circle cx="90" cy="90" r="68" fill="none" stroke="var(--noo-ring-stroke)" strokeWidth="1.2" />
            <circle cx="90" cy="90" r="56" fill="none" stroke="var(--noo-hairline-soft)" strokeWidth="0.9" strokeDasharray="3 5" />
            {Array.from({ length: 36 }).map((_, idx) => {
              const deg = idx * 10
              const major = deg % 90 === 0
              const rad = ((deg - 90) * Math.PI) / 180
              const r1 = major ? 61 : 64
              const r2 = 68
              return (
                <line
                  key={deg}
                  x1={90 + r1 * Math.cos(rad)}
                  y1={90 + r1 * Math.sin(rad)}
                  x2={90 + r2 * Math.cos(rad)}
                  y2={90 + r2 * Math.sin(rad)}
                  stroke="var(--noo-tick-stroke)"
                  strokeWidth={major ? 1.4 : 0.85}
                />
              )
            })}
            {dialArcs.map((arc) => (
              <path
                key={arc.id}
                d={arc.path}
                fill="none"
                stroke={arc.color}
                strokeWidth="3.2"
                strokeLinecap="round"
              />
            ))}
            <text x="90" y="13" textAnchor="middle" fontSize="9" fill="var(--noo-ink-soft)">0°</text>
            <text x="171" y="93" textAnchor="middle" fontSize="9" fill="var(--noo-ink-soft)">90°</text>
            <text x="90" y="175" textAnchor="middle" fontSize="9" fill="var(--noo-ink-soft)">180°</text>
            <text x="11" y="93" textAnchor="middle" fontSize="9" fill="var(--noo-ink-soft)">270°</text>
          </svg>
          <div className="noo-gauge-orb-center" aria-hidden="true">
            <img src="/ui-icons/noosphere.webp" alt="" width={70} height={70} />
          </div>
        </div>

        <div className="noo-gauge-meta">
          <div className="noo-gauge-big-pct">{gaugeScore}%</div>
          <div className="noo-gauge-subtitle">{gaugeSubtitle}</div>

          <div className="noo-gauge-breakdown">
            {realmVitalityRows.map((row) => (
              <div key={row.realm.id} className="noo-gauge-realm-row">
                <span className="noo-gauge-realm-name">
                  <span className="noo-realm-dot" style={{ background: row.color }} />
                  {row.realm.name}
                </span>
                <span className="noo-gauge-bar-track" aria-hidden="true">
                  <span
                    className="noo-gauge-bar-fill"
                    style={{
                      width: `${Math.max(4, Math.min(100, row.score))}%`,
                      background: row.color,
                    }}
                  />
                </span>
                <span className="noo-gauge-realm-val">{row.score}%</span>
              </div>
            ))}
          </div>

          <div style={{ display: 'flex', gap: 8, marginTop: 12, flexWrap: 'wrap' }}>
            <button
              type="button"
              className="noo-btn noo-btn-ghost noo-btn-sm"
              onClick={() => onOpenCouncil()}
            >
              <IconGavel size={14} />
              {realmMode === 'life'
                ? '生活推演'
                : realmMode === 'invest'
                  ? '策略推演'
                  : realmMode === 'custom'
                    ? `${activeRealm?.name || '本域'}推演`
                    : '发起推演'}
            </button>
          </div>
        </div>
      </div>

      <div className="noo-gauge-stats-bar">
        <div className="noo-stat-cell">
          <span className="noo-stat-num">{overview.stats.entity_count}</span>
          <span className="noo-stat-label">{statLabels.entity}</span>
        </div>
        <div className="noo-stat-cell">
          <span className="noo-stat-num">{overview.stats.principle_count}</span>
          <span className="noo-stat-label">{statLabels.principle}</span>
        </div>
        <div className="noo-stat-cell">
          <span className="noo-stat-num">{overview.stats.memory_count}</span>
          <span className="noo-stat-label">{statLabels.memory}</span>
        </div>
      </div>
    </section>
  )

  const bLabels = blueprint.briefingLabels
  const briefingCard = (
    <section
      className="noo-card noo-briefing-card"
      aria-label={bLabels.title}
      data-testid="pulse-briefing-card"
    >
      <div className="noo-card-head-row">
        <div style={{ display: 'flex', alignItems: 'center', gap: 8 }}>
          <SkeuoIcon name="digest" size={22} />
          <h2 className="noo-card-title">{bLabels.title}</h2>
        </div>
        <div style={{ display: 'flex', gap: 6 }}>
          <button
            type="button"
            className="noo-btn noo-btn-ghost noo-btn-xs"
            disabled={briefingLoading}
            onClick={() => onGenerateBriefing('morning', '', false)}
          >
            {bLabels.morningBtn}
          </button>
          <button
            type="button"
            className="noo-btn noo-btn-ghost noo-btn-xs"
            disabled={briefingLoading}
            onClick={() => onGenerateBriefing('evening', '', false)}
          >
            {bLabels.eveningBtn}
          </button>
        </div>
      </div>

      <div className="noo-brief-input-row">
        <input
          type="text"
          className="noo-input noo-brief-input"
          placeholder={bLabels.inputPlaceholder}
          value={meetingTopic}
          onChange={(e) => setMeetingTopic(e.target.value)}
          onKeyDown={(e) => {
            if (e.key === 'Enter' && meetingTopic.trim()) {
              e.preventDefault()
              onGenerateBriefing('pre_meeting', meetingTopic.trim(), false)
            }
          }}
        />
        <button
          type="button"
          className="noo-btn noo-btn-cobalt-outline noo-btn-sm"
          disabled={briefingLoading}
          onClick={() =>
            onGenerateBriefing(
              'pre_meeting',
              meetingTopic.trim() || bLabels.defaultTopic,
              false,
            )
          }
        >
          {briefingLoading ? '生成中…' : bLabels.generateBtn}
        </button>
      </div>

      {briefings.length > 1 && (
        <div className="noo-brief-switcher" role="tablist" aria-label="切换历史简报">
          {briefings.slice(0, 6).map((br, idx) => (
            <button
              key={br.id}
              type="button"
              role="tab"
              aria-selected={safeBriefIndex === idx}
              className={`noo-chip-btn${safeBriefIndex === idx ? ' is-selected' : ''}`}
              onClick={() => setSelectedBriefIndex(idx)}
            >
              {br.title.length > 14 ? `${br.title.slice(0, 14)}…` : br.title}
            </button>
          ))}
        </div>
      )}

      {activeBrief ? (
        <div className="noo-brief-content">
          <div className="noo-brief-title-row">
            <div>
              <div className="noo-brief-title" style={{ display: 'flex', alignItems: 'center', gap: 6, flexWrap: 'wrap' }}>
                <span>{activeBrief.title}</span>
                {activeBrief.source === 'session_published' && (
                  <span className="noo-badge is-teal">识海助手同步</span>
                )}
              </div>
              {activeBrief.subtitle && (
                <div className="noo-brief-sub">{activeBrief.subtitle}</div>
              )}
            </div>
            {avatarPluginEnabled && (
              <button
                type="button"
                className="noo-pill-btn is-orange-outline"
                disabled={briefingLoading}
                onClick={() =>
                  onGenerateBriefing(
                    activeBrief.kind,
                    activeBrief.topic || activeBrief.title,
                    true,
                  )
                }
                title="推送至桌面语音与移动端"
              >
                <IconVolume size={12} />
                推送到语音助手
              </button>
            )}
          </div>

          <ul className="noo-brief-bullets">
            {activeBrief.key_people.length > 0 && (
              <li>
                <span className="noo-bullet-dot is-cobalt" />
                <span>
                  <strong>{bLabels.keyPeopleLabel}</strong>
                  {activeBrief.key_people.map((p) => p.label).join(' / ')}
                </span>
              </li>
            )}
            {activeBrief.open_loops.slice(0, 1).map((lp, idx) => (
              <li key={idx}>
                <span className="noo-bullet-dot is-amber" />
                <span>
                  <strong>{bLabels.openLoopsLabel}</strong>
                  {lp.label} — {lp.detail}
                </span>
              </li>
            ))}
            {activeBrief.redlines.slice(0, 1).map((rl, idx) => (
              <li key={idx}>
                <span className="noo-bullet-dot is-orange" />
                <span>
                  <strong>{bLabels.redlinesLabel}</strong>
                  {rl.label}
                </span>
              </li>
            ))}
          </ul>

          {activeBrief.opening_script && (
            <div className="noo-brief-script">
              <span>{bLabels.scriptLabel}{activeBrief.opening_script}</span>
              <button
                type="button"
                className="noo-icon-btn"
                aria-label={`复制${bLabels.scriptCopyLabel}`}
                onClick={() => onCopyText(activeBrief.opening_script || '', bLabels.scriptCopyLabel)}
              >
                <IconCopy size={13} />
              </button>
            </div>
          )}
        </div>
      ) : (
        <div className="noo-calm-inline">{bLabels.emptyHint}</div>
      )}
    </section>
  )

  const personalCardTitle =
    realmMode === 'life' ? '生活记录与安排' : `${activeRealm?.name || '本域'}记录与安排`
  const personalPlaceholder =
    realmMode === 'life'
      ? '记一条生活安排、心愿或偏好（如：周末带家人去公园、周三晚慢跑）…'
      : `记一条「${activeRealm?.name || '本域'}」的安排、进展或随想…`

  const lifeScheduleCard = (
    <section
      className="noo-card noo-life-schedule-card"
      aria-label={personalCardTitle}
      data-testid={realmMode === 'life' ? 'pulse-life-schedule-card' : 'pulse-custom-schedule-card'}
    >
      <div className="noo-card-head-row">
        <div style={{ display: 'flex', alignItems: 'center', gap: 8 }}>
          <SkeuoIcon name="clock" size={22} />
          <h2 className="noo-card-title">{personalCardTitle}</h2>
        </div>
        <span className="noo-muted-xs">共 {allPersonalMemories.length} 条</span>
      </div>

      <div className="noo-brief-input-row">
        <input
          type="text"
          className="noo-input noo-brief-input"
          placeholder={personalPlaceholder}
          value={lifeQuickNote}
          onChange={(e) => setLifeQuickNote(e.target.value)}
          onKeyDown={(e) => {
            if (e.key === 'Enter' && lifeQuickNote.trim() && !captureLoading) {
              e.preventDefault()
              submitPersonalQuickNote()
            }
          }}
        />
        <button
          type="button"
          className="noo-btn noo-btn-cobalt-outline noo-btn-sm"
          disabled={captureLoading || !lifeQuickNote.trim()}
          onClick={submitPersonalQuickNote}
        >
          {captureLoading ? '保存中…' : '记入本域'}
        </button>
      </div>

      <div className="noo-life-schedule-opts">
        <label className="noo-life-date-label">
          <span>日程日期（可选）</span>
          <input
            type="date"
            className="noo-input noo-life-date-input"
            aria-label="安排日期"
            value={lifeScheduledDate}
            onChange={(e) => setLifeScheduledDate(e.target.value)}
          />
        </label>
        <label className="noo-switch-label">
          <input
            type="checkbox"
            className="noo-switch-input"
            checked={lifeTimeBlocking}
            onChange={(e) => setLifeTimeBlocking(e.target.checked)}
            {...({ switch: '' } as Record<string, unknown>)}
          />
          占用时段（参与跨域防冲突）
        </label>
      </div>

      {visiblePersonalMemories.length > 0 ? (
        <div className="noo-life-mem-list">
          {visiblePersonalMemories.map((m) => {
            const isEditing = editingLifeMemId === m.id
            return (
              <div key={m.id} className="noo-life-mem-row">
                {isEditing ? (
                  <div style={{ flex: 1, display: 'flex', flexDirection: 'column', gap: 6 }}>
                    <input
                      className="noo-input"
                      aria-label="编辑记录标题"
                      value={editingLifeMemTitle}
                      onChange={(e) => setEditingLifeMemTitle(e.target.value)}
                    />
                    <input
                      className="noo-input"
                      aria-label="编辑记录内容"
                      value={editingLifeMemContent}
                      onChange={(e) => setEditingLifeMemContent(e.target.value)}
                    />
                    <div style={{ display: 'flex', justifyContent: 'flex-end', gap: 6 }}>
                      <button
                        type="button"
                        className="noo-btn noo-btn-ghost noo-btn-xs"
                        onClick={() => setEditingLifeMemId(null)}
                      >
                        取消
                      </button>
                      <button
                        type="button"
                        className="noo-btn noo-btn-primary noo-btn-xs"
                        onClick={() => saveEditLifeMemory(m)}
                      >
                        保存
                      </button>
                    </div>
                  </div>
                ) : (
                  <>
                    <span className="noo-life-mem-dot" style={{ background: realmAccentColor(activeRealm?.accent || 'teal') }} />
                    {m.pinned && <span className="noo-badge is-orange">置顶</span>}
                    <span className="noo-life-mem-title">{m.title}</span>
                    {(m.scheduled_date || m.occurred_at) && (
                      <span className="noo-muted-xs">
                        {(m.scheduled_date || m.occurred_at).slice(5, 10)}
                        {m.time_range ? ` ${m.time_range}` : ''}
                      </span>
                    )}
                    {onUpdateMemory && (
                      <div style={{ display: 'inline-flex', gap: 2, flexShrink: 0 }}>
                        <button
                          type="button"
                          className={`noo-icon-btn${m.pinned ? ' is-pinned' : ''}`}
                          aria-label={m.pinned ? `取消置顶 ${m.title}` : `置顶 ${m.title}`}
                          onClick={() => togglePinLifeMemory(m)}
                        >
                          {m.pinned ? <IconPinnedOff size={12} /> : <IconPin size={12} />}
                        </button>
                        <button
                          type="button"
                          className="noo-icon-btn"
                          aria-label={`编辑 ${m.title}`}
                          onClick={() => startEditLifeMemory(m)}
                        >
                          <IconEdit size={12} />
                        </button>
                      </div>
                    )}
                  </>
                )}
              </div>
            )
          })}
          {allPersonalMemories.length > 5 && (
            <button
              type="button"
              className="noo-link-btn"
              style={{ alignSelf: 'flex-start', marginTop: 4 }}
              onClick={() => setExpandLifeMemories((v) => !v)}
            >
              {expandLifeMemories ? '收起记录' : `展开全部 (${allPersonalMemories.length})`}
            </button>
          )}
        </div>
      ) : (
        <div className="noo-calm-inline">
          还没有{activeRealm?.name || '本域'}记录。随手写下一条安排、偏好或计划，或在识海对话中自然聊起即可沉淀于此。
        </div>
      )}
    </section>
  )

  const scheduleRadarCard = (
    <section className="noo-card noo-life-schedule-card" aria-label="跨域日程防冲突" data-testid="pulse-schedule-radar-card">
      <div className="noo-card-head-row">
        <div style={{ display: 'flex', alignItems: 'center', gap: 8 }}>
          <SkeuoIcon name="clock" size={22} />
          <h2 className="noo-card-title">跨域日程防冲突</h2>
        </div>
        <span className="noo-muted-xs">仅同步时间与标题</span>
      </div>
      {mergedRadarItems.length > 0 ? (
        <div className="noo-cross-radar-list">
          {mergedRadarItems.slice(0, 6).map((item, idx) => {
            const dateDisplay = item.scheduled_date || item.date_label || ''
            return (
              <div key={`${item.source}-${item.realm_id || 'all'}-${idx}`} className="noo-cross-radar-row">
                <span className="noo-realm-dot" style={{ background: realmAccentColor(item.accent || 'cobalt') }} />
                <span className="noo-cross-radar-realm">{item.realm_name || '全域'}</span>
                <span className="noo-cross-radar-title">{item.title}</span>
                {(dateDisplay || item.time_range) && (
                  <span className="noo-cross-radar-date">
                    {dateDisplay.length >= 10 ? dateDisplay.slice(5, 10) : dateDisplay}
                    {item.time_range ? ` ${item.time_range}` : ''}
                  </span>
                )}
              </div>
            )
          })}
        </div>
      ) : (
        <div className="noo-calm-inline">
          未来 14 天内各领域暂无时间冲突安排。
        </div>
      )}
    </section>
  )

  const panoramicRadarCard = (
    <section className="noo-card noo-life-schedule-card" aria-label="全域日程与防冲突雷达" data-testid="pulse-panoramic-radar-card">
      <div className="noo-card-head-row">
        <div style={{ display: 'flex', alignItems: 'center', gap: 8 }}>
          <SkeuoIcon name="clock" size={22} />
          <h2 className="noo-card-title">全域日程与防冲突雷达</h2>
        </div>
        <span className="noo-muted-xs">跨海只读联动</span>
      </div>

      {mergedRadarItems.length > 0 ? (
        <div className="noo-cross-radar-list">
          {mergedRadarItems.slice(0, 6).map((item, idx) => {
            const dateDisplay = item.scheduled_date || item.date_label || ''
            return (
              <div key={`${item.source}-${item.realm_id || 'todo'}-${idx}`} className="noo-cross-radar-row">
                <span className="noo-realm-dot" style={{ background: realmAccentColor(item.accent || 'cobalt') }} />
                <span className="noo-cross-radar-realm">{item.realm_name || '全域'}</span>
                <span className="noo-cross-radar-title">{item.title}</span>
                {(dateDisplay || item.time_range) && (
                  <span className="noo-cross-radar-date">
                    {dateDisplay.length >= 10 ? dateDisplay.slice(5, 10) : dateDisplay}
                    {item.time_range ? ` ${item.time_range}` : ''}
                  </span>
                )}
              </div>
            )
          })}
        </div>
      ) : (
        <div className="noo-calm-inline">
          各域近期暂无冲突日程。切换具体领域即可进入专属空间。
        </div>
      )}

      {onSelectRealm && overview.realms.length > 0 && (
        <div className="noo-panoramic-shortcuts">
          {overview.realms.map((rm) => {
            const rmKind = resolveRealmKind(rm, rm.id)
            const hint = getRealmBlueprint(rmKind, rm.name).panoramicHint
            return (
              <button
                key={rm.id}
                type="button"
                className="noo-panoramic-shortcut-btn"
                onClick={() => onSelectRealm(rm.id)}
              >
                <span className="noo-realm-dot" style={{ background: realmAccentColor(rm.accent) }} />
                <strong>{rm.name}</strong>
                <span className="noo-muted-xs">{hint}</span>
                <IconArrowRight size={13} />
              </button>
            )
          })}
        </div>
      )}
    </section>
  )

  const investFocusCard = (
    <section className="noo-card noo-v4-card" aria-label="关注标的与决策回访" data-testid="pulse-invest-focus-card">
      <div className="noo-card-head-row">
        <div style={{ display: 'flex', alignItems: 'center', gap: 8 }}>
          <SkeuoIcon name="target" size={22} />
          <h3 className="noo-card-title">关注标的与决策回访</h3>
        </div>
        <button type="button" className="noo-link-btn" onClick={onOpenDecisionDrawer}>
          <IconScale size={13} />
          {pendingDecisions.length > 0 ? `${pendingDecisions.length} 项待回访` : '查看全部'}
        </button>
      </div>

      {investWatchAssets.length > 0 ? (
        <div className="noo-quick-prompts" style={{ marginBottom: 10 }}>
          {investWatchAssets.map((ent) => (
            <button
              key={ent.id}
              type="button"
              className="noo-chip-btn"
              onClick={() => onJumpToConstellation(ent.id)}
            >
              {ent.name}
            </button>
          ))}
        </div>
      ) : (
        <div className="noo-muted-xs" style={{ marginBottom: 10 }}>
          暂无重点关注标的，可在「脉络」页添加关注的标的或投资主题。
        </div>
      )}

      {pendingDecisions.length > 0 ? (
        <div className="noo-life-mem-list" style={{ marginTop: 0 }}>
          {pendingDecisions.slice(0, 3).map((d) => (
            <button
              key={d.id}
              type="button"
              className="noo-v4-wave-row"
              onClick={onOpenDecisionDrawer}
            >
              <span className="noo-badge is-mustard">待回访</span>
              <span className="noo-v4-wave-name">{d.title}</span>
              <span className="noo-muted-xs">{d.review_due_at.slice(5, 10)}</span>
            </button>
          ))}
        </div>
      ) : (
        <div className="noo-calm-inline">
          当前暂无到期交易决策待回访。在「推演」页完成策略推演后可一键设回访。
        </div>
      )}
    </section>
  )

  const workLeftCards = (
    <>
      {/* 1. Commitment Tracking */}
      <section className="noo-card noo-radar-card" aria-label="承诺追踪">
        <div className="noo-card-head-row">
          <div style={{ display: 'flex', alignItems: 'center', gap: 8 }}>
            <SkeuoIcon name="target" size={22} />
            <h2 className="noo-card-title">承诺追踪</h2>
          </div>
          <span className="noo-muted-xs">共 {loopsData?.counts?.total ?? 0} 项</span>
        </div>

        <div className="noo-subtabs" role="tablist" aria-label="承诺分类">
          <button
            type="button"
            role="tab"
            aria-selected={loopTab === 'owed_to_me'}
            className={`noo-subtab${loopTab === 'owed_to_me' ? ' is-active' : ''}`}
            onClick={() => setLoopTab('owed_to_me')}
          >
            待对方交付 <span>{owedList.length}</span>
          </button>
          <button
            type="button"
            role="tab"
            aria-selected={loopTab === 'my_commitments'}
            className={`noo-subtab${loopTab === 'my_commitments' ? ' is-active' : ''}`}
            onClick={() => setLoopTab('my_commitments')}
          >
            待我跟进 <span>{mineList.length}</span>
          </button>
          <button
            type="button"
            role="tab"
            aria-selected={loopTab === 'stalled_loops'}
            className={`noo-subtab${loopTab === 'stalled_loops' ? ' is-active' : ''}`}
            onClick={() => setLoopTab('stalled_loops')}
          >
            停滞预警 <span>{stalledList.length}</span>
          </button>
          <button
            type="button"
            role="tab"
            aria-selected={loopTab === 'delegated_loops'}
            className={`noo-subtab${loopTab === 'delegated_loops' ? ' is-active' : ''}`}
            onClick={() => setLoopTab('delegated_loops')}
          >
            委派知情 <span>{delegatedList.length}</span>
          </button>
        </div>

        {activeLoopRows.length === 0 ? (
          <div className="noo-calm-inline">
            <SkeuoIcon name="approval-auto" size={18} />
            {loopTab === 'delegated_loops'
              ? '暂无放手委派项。对伙伴主责事项可点「委派知情」免催办。'
              : '当前分类无逾期或停滞项。'}
          </div>
        ) : (
          <div className="noo-loop-list">
            {activeLoopRows.slice(0, 6).map((lp) => {
              const busy = loopResolvingId === lp.id
              const draft = nudgeDrafts[lp.id]
              return (
                <div key={lp.id} className="noo-loop-item">
                  <div className="noo-loop-main">
                    <div className="noo-loop-title-row">
                      <span className={`noo-loop-status is-${lp.severity}`}>
                        [{lp.status_label}]
                      </span>
                      <span className="noo-loop-title">
                        {lp.counterparty ? `${lp.counterparty} · ` : ''}
                        {lp.title}
                      </span>
                    </div>
                    {lp.meeting_title && (
                      <div className="noo-loop-meta">来源会议：{lp.meeting_title}</div>
                    )}
                  </div>

                  <div className="noo-loop-actions">
                    {lp.category === 'owed_to_me' && (
                      <>
                        <button
                          type="button"
                          className="noo-pill-btn is-orange"
                          disabled={busy}
                          onClick={() => void handleDraftNudge(lp)}
                        >
                          起草催办
                        </button>
                        <button
                          type="button"
                          className="noo-pill-btn is-outline"
                          disabled={busy}
                          title="转为放手委派 / 仅关键节点知情，不再催办"
                          onClick={() => void onResolveLoop(lp, 'delegate')}
                        >
                          委派知情
                        </button>
                      </>
                    )}
                    {lp.category === 'delegated_loops' && (
                      <button
                        type="button"
                        className="noo-pill-btn is-outline"
                        disabled={busy}
                        onClick={() => void onResolveLoop(lp, 'restore')}
                      >
                        恢复跟进
                      </button>
                    )}
                    {lp.category === 'my_commitments' && (
                      <button
                        type="button"
                        className="noo-pill-btn is-outline"
                        disabled={busy}
                        title="转为放手委派 / 仅关键节点知情"
                        onClick={() => void onResolveLoop(lp, 'delegate')}
                      >
                        委派知情
                      </button>
                    )}
                    {lp.category === 'stalled_loops' && lp.entity_id ? (
                      <button
                        type="button"
                        className="noo-pill-btn is-outline"
                        onClick={() => onJumpToConstellation(lp.entity_id)}
                      >
                        <IconMapPin size={12} />
                        定位脉络
                      </button>
                    ) : (
                      <button
                        type="button"
                        className="noo-pill-btn is-cobalt"
                        disabled={busy}
                        onClick={() => void onResolveLoop(lp, 'close')}
                      >
                        标记闭环
                      </button>
                    )}
                  </div>

                  {draft && (
                    <div className="noo-nudge-box">
                      <div className="noo-nudge-text">{draft}</div>
                      <button
                        type="button"
                        className="noo-btn noo-btn-ghost noo-btn-xs"
                        onClick={() => onCopyText(draft, '催办话术')}
                      >
                        <IconCopy size={12} />
                        复制
                      </button>
                    </div>
                  )}
                </div>
              )
            })}
          </div>
        )}
      </section>

      {/* 2. Cross-realm schedule conflict radar */}
      {scheduleRadarCard}

      {/* 3. Automation Rules */}
      <section className="noo-card noo-v4-card" aria-label="自动规则">
        <div className="noo-card-head-row">
          <div style={{ display: 'flex', alignItems: 'center', gap: 8 }}>
            <SkeuoIcon name="lightning" size={22} />
            <h3 className="noo-card-title">自动规则 ({standingOrders.filter((o) => o.enabled).length}/{standingOrders.length})</h3>
          </div>
          <button
            type="button"
            className="noo-btn noo-btn-ghost noo-btn-xs"
            onClick={() => setShowNewOrder((v) => !v)}
          >
            <IconPlus size={13} />
            {showNewOrder ? '收起' : '新建规则'}
          </button>
        </div>

        {showNewOrder && onCreateStandingOrder && (
          <div className="noo-v4-new-order-form">
            <input
              type="text"
              className="noo-input"
              placeholder="规则名称（如：高危外网变更微信告警）"
              value={newOrderName}
              onChange={(e) => setNewOrderName(e.target.value)}
            />
            <div className="noo-v4-order-grid">
              <select
                className="noo-select"
                aria-label="触发条件"
                value={newOrderTrigger}
                onChange={(e) => setNewOrderTrigger(e.target.value as NoosphereStandingOrder['trigger_type'])}
              >
                <option value="oa_sentinel">待审批事项触发</option>
                <option value="gitlab_ci">构建异常触发</option>
                <option value="session_error">后台会话执行异常</option>
                <option value="loop_overdue">对外承诺逾期</option>
                <option value="meeting_redline">会议命中底线</option>
                <option value="schedule">定时巡检</option>
              </select>
              <select
                className="noo-select"
                aria-label="自动动作"
                value={newOrderAction}
                onChange={(e) => setNewOrderAction(e.target.value as NoosphereStandingOrder['action_kind'])}
              >
                <option value="preflight_and_push_im">红线预审并消息推送</option>
                <option value="dispatch_agent">拉起助手排查</option>
                <option value="draft_nudge">自动起草催办</option>
                <option value="weekly_saydo_digest">生成精力复盘周报</option>
                <option value="push_im_alert">即时消息推送提醒</option>
              </select>
            </div>
            <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center', gap: 8 }}>
              <label className="noo-switch-label">
                <input
                  type="checkbox"
                  className="noo-switch-input"
                  checked={newOrderPushIM}
                  onChange={(e) => setNewOrderPushIM(e.target.checked)}
                  {...({ switch: '' } as Record<string, unknown>)}
                />
                触发后推送微信 / 钉钉
              </label>
              <button
                type="button"
                className="noo-btn noo-btn-primary noo-btn-xs"
                disabled={!newOrderName.trim()}
                onClick={() => {
                  onCreateStandingOrder({
                    name: newOrderName.trim(),
                    trigger_type: newOrderTrigger,
                    action_kind: newOrderAction,
                    autonomy_level: newOrderTrigger === 'oa_sentinel' ? 'L3' : 'L2',
                    push_im: newOrderPushIM,
                    enabled: true,
                  })
                  setNewOrderName('')
                  setShowNewOrder(false)
                }}
              >
                保存启用
              </button>
            </div>
          </div>
        )}

        <div className="noo-v4-orders-list">
          {standingOrders.map((ord) => {
            const confirmingDel = confirmDeleteOrderId === ord.id
            return (
              <div key={ord.id} className={`noo-v4-order-item${ord.enabled ? '' : ' is-disabled'}`}>
                <div className="noo-v4-order-main">
                  <div className="noo-v4-order-title-row">
                    <span className={`noo-badge ${ord.autonomy_level === 'L3' ? 'is-orange' : 'is-cobalt'}`}>
                      {autonomyLevelLabel(ord.autonomy_level)}
                    </span>
                    <span className="noo-v4-order-name">{ord.name}</span>
                    {ord.push_im && (
                      <span className="noo-mini-tag" title="触发时推送微信/钉钉消息">
                        <IconBrandTelegram size={11} /> 消息推送
                      </span>
                    )}
                  </div>
                  <div className="noo-v4-order-desc">{ord.last_outcome || ord.description}</div>
                </div>
                <div className="noo-v4-order-ctrls">
                  <button
                    type="button"
                    className="noo-pill-btn is-outline"
                    disabled={reflexRunningId === ord.id || !onRunStandingOrder}
                    onClick={() => onRunStandingOrder?.(ord.id)}
                  >
                    {reflexRunningId === ord.id ? '执行中…' : '立即运行'}
                  </button>
                  <input
                    type="checkbox"
                    aria-label={`启用自动规则 ${ord.name}`}
                    className="noo-switch-input"
                    checked={ord.enabled}
                    onChange={(e) => onToggleStandingOrder?.(ord, e.target.checked)}
                    {...({ switch: '' } as Record<string, unknown>)}
                  />
                  {!ord.built_in && onDeleteStandingOrder && (
                    confirmingDel ? (
                      <>
                        <button
                          type="button"
                          className="noo-btn noo-btn-danger noo-btn-xs"
                          onClick={() => {
                            setConfirmDeleteOrderId(null)
                            onDeleteStandingOrder(ord.id)
                          }}
                        >
                          确认删
                        </button>
                        <button
                          type="button"
                          className="noo-btn noo-btn-ghost noo-btn-xs"
                          onClick={() => setConfirmDeleteOrderId(null)}
                        >
                          取消
                        </button>
                      </>
                    ) : (
                      <button
                        type="button"
                        className="noo-icon-btn"
                        aria-label={`删除规则 ${ord.name}`}
                        onClick={() => setConfirmDeleteOrderId(ord.id)}
                      >
                        <IconTrash size={13} />
                      </button>
                    )
                  )}
                </div>
              </div>
            )
          })}
        </div>

        {reflexLogs.length > 0 && (
          <div className="noo-v4-reflex-logs">
            <div className="noo-v4-mini-head">最近执行记录</div>
            {reflexLogs.slice(0, 3).map((lg) => (
              <div key={lg.id} className="noo-v4-log-row">
                <span className="noo-v4-log-name">{lg.order_name}</span>
                <span className="noo-v4-log-out">{lg.output_summary}</span>
              </div>
            ))}
          </div>
        )}
      </section>
    </>
  )

  const workPreflightCard = (
    <section className="noo-card noo-preflight-card" aria-label="待审事项">
      <div className="noo-card-head-row">
        <div style={{ display: 'flex', alignItems: 'center', gap: 8 }}>
          <SkeuoIcon name="approval-strict" size={22} />
          <h2 className="noo-card-title">
            待审事项 ({pendingPacks.length})
          </h2>
        </div>
        <div style={{ display: 'flex', alignItems: 'center', gap: 6 }}>
          {hasLocalFallbackPack && (
            <button
              type="button"
              className="noo-btn noo-btn-ghost noo-btn-xs"
              onClick={openModelSettings}
              title="前往「设置 → AI 供应商」配置可用于识海语义预审的模型"
            >
              配置模型
            </button>
          )}
          <button
            type="button"
            className="noo-btn noo-btn-ghost noo-btn-xs"
            onClick={onOpenNewPreFlight}
            title="提交一条待审批事项或构建异常进行预审"
          >
            <IconPlus size={13} />
            提交预审
          </button>
        </div>
      </div>

      {pendingPacks.length === 0 ? (
        <div className="noo-preflight-calm">
          <SkeuoIcon name="approval-auto" size={24} style={{ flexShrink: 0 }} />
          <div>
            <div style={{ fontWeight: 600, fontSize: 13.5 }}>暂无待审事项</div>
            <div className="noo-muted-xs" style={{ marginTop: 2 }}>
              审批预审、构建异常排查或任务异常经自动比对后，将在此生成预审摘要。
            </div>
          </div>
        </div>
      ) : (
        <div className="noo-preflight-list">
          {pendingPacks.map((pack) => {
            const busy = preflightActingId === pack.id
            const redlines = pack.triggered_redlines || []
            const matchedPrinciples = pack.matched_principles || []
            const isHighRiskReject = pack.recommended_action === 'reject' && redlines.length > 0
            const tone: 'danger' | 'approve' | 'dispatch' | 'dismiss' | 'review' = isHighRiskReject
              ? 'danger'
              : pack.recommended_action === 'approve'
                ? 'approve'
                : pack.recommended_action === 'dispatch_fix'
                  ? 'dispatch'
                  : pack.recommended_action === 'dismiss'
                    ? 'dismiss'
                    : 'review'
            const statusLabel =
              tone === 'danger'
                ? '红线风险 · 建议退回'
                : tone === 'approve'
                  ? pack.scope_relevance === 'out_of_scope'
                    ? '非主责 · 建议放行'
                    : '合规 · 建议放行'
                  : tone === 'dispatch'
                    ? '异常诊断 · 可派发'
                    : tone === 'dismiss'
                      ? pack.scope_relevance === 'out_of_scope'
                        ? '非主责 · 可忽略'
                        : '低优先 · 可忽略'
                      : pack.evaluation_mode === 'local'
                        ? '本地待确认'
                        : '待我确认'
            const scopeLabel =
              pack.scope_relevance === 'owned'
                ? '本人主责'
                : pack.scope_relevance === 'related'
                  ? '关联协同'
                  : pack.scope_relevance === 'out_of_scope' && tone !== 'approve' && tone !== 'dismiss'
                    ? '非主责范围'
                    : ''
            const evalMetaLabel =
              pack.evaluation_mode === 'decision_model'
                ? '决策模型预审'
                : pack.evaluation_mode === 'llm'
                  ? 'AI 语义预审'
                  : pack.evaluation_mode === 'local'
                    ? '本地回退'
                    : ''
            const evalMetaTitle =
              pack.evaluation_mode === 'decision_model' || pack.evaluation_mode === 'llm'
                ? `${pack.evaluation_mode === 'decision_model' ? '决策模型' : '模型'}：${pack.evaluation_model || '默认安全模型'}${typeof pack.confidence === 'number' && pack.confidence > 0 ? ` · 置信度 ${Math.round(pack.confidence * 100)}%` : ''}`
                : pack.evaluation_note ||
                  (pack.security_blocked_external
                    ? '敏感域已拦截未勾选脱敏通道的外部模型；请前往「设置 → AI 供应商」为脱敏网关、内网模型勾选「敏感域可用」'
                    : '尚未配置可用模型；请点击前往「设置 → AI 供应商」配置模型并勾选「敏感域可用（脱敏通道）」')

            return (
              <article
                key={pack.id}
                className={`noo-preflight-item is-${tone}`}
              >
                <div className="noo-preflight-body">
                  <div className="noo-preflight-meta-row">
                    <span className={`noo-level-pill is-${tone}`}>
                      {statusLabel}
                    </span>
                    {scopeLabel && (
                      <span className="noo-pf-meta-chip">{scopeLabel}</span>
                    )}
                    {evalMetaLabel &&
                      (pack.evaluation_mode === 'local' ? (
                        <button
                          type="button"
                          className="noo-pf-config-btn"
                          title={evalMetaTitle}
                          onClick={openModelSettings}
                        >
                          本地回退 · 去「设置 → AI 供应商」配置
                        </button>
                      ) : (
                        <span className="noo-pf-meta-chip is-muted" title={evalMetaTitle}>
                          {evalMetaLabel}
                        </span>
                      ))}
                    {onReevaluatePreFlight && (
                      <button
                        type="button"
                        className="noo-pf-reeval-btn"
                        disabled={busy}
                        title="使用当前识海准则与模型重新预审"
                        aria-label={`重新预审 ${pack.title}`}
                        onClick={() => onReevaluatePreFlight(pack)}
                      >
                        <IconRefresh size={12} />
                        重审
                      </button>
                    )}
                  </div>
                  <div className="noo-preflight-title">{pack.title}</div>
                  <div className="noo-preflight-summary">{pack.summary}</div>
                  <div className="noo-preflight-tags">
                    {redlines.slice(0, 2).map((rl) => (
                      <span key={rl} className="noo-pf-tag is-redline">
                        触发红线：{rl}
                      </span>
                    ))}
                    {matchedPrinciples.slice(0, 2).map((mp) => (
                      <span key={mp} className="noo-pf-tag is-principle">
                        参考准则：{mp}
                      </span>
                    ))}
                    <span className={`noo-pf-tag is-rec is-rec-${tone}`}>
                      识海建议：{pack.recommendation}
                    </span>
                  </div>
                  {pack.precedent_summary && (
                    <div className="noo-preflight-precedent">{pack.precedent_summary}</div>
                  )}
                </div>

                <div className="noo-preflight-actions">
                  {tone === 'danger' ? (
                    <>
                      <button
                        type="button"
                        className="noo-btn noo-btn-primary noo-btn-sm"
                        disabled={busy}
                        onClick={() => onActPreFlight(pack, 'reject')}
                      >
                        一键退回并附理由
                      </button>
                      <button
                        type="button"
                        className="noo-btn noo-btn-ghost noo-btn-sm"
                        disabled={busy}
                        onClick={() => onActPreFlight(pack, 'escalate_council')}
                      >
                        转入推演
                      </button>
                      <button
                        type="button"
                        className="noo-link-btn"
                        disabled={busy}
                        onClick={() => onActPreFlight(pack, 'approve')}
                      >
                        仍批准放行
                      </button>
                    </>
                  ) : tone === 'dispatch' ? (
                    <>
                      <button
                        type="button"
                        className="noo-btn noo-btn-cobalt noo-btn-sm"
                        disabled={busy}
                        onClick={() => onActPreFlight(pack, 'dispatch_fix')}
                      >
                        <IconSend size={13} />
                        派发修复
                      </button>
                      <button
                        type="button"
                        className="noo-btn noo-btn-ghost noo-btn-sm"
                        disabled={busy}
                        onClick={() => onActPreFlight(pack, 'dismiss')}
                      >
                        忽略
                      </button>
                    </>
                  ) : tone === 'approve' ? (
                    <>
                      <button
                        type="button"
                        className="noo-btn noo-btn-teal noo-btn-sm"
                        disabled={busy}
                        onClick={() => onActPreFlight(pack, 'approve')}
                      >
                        <IconCheck size={13} />
                        {pack.scope_relevance === 'out_of_scope' ? '轻量放行' : '确认放行'}
                      </button>
                      <button
                        type="button"
                        className="noo-btn noo-btn-ghost noo-btn-sm"
                        disabled={busy}
                        onClick={() => onActPreFlight(pack, 'escalate_council')}
                      >
                        转入推演
                      </button>
                      <button
                        type="button"
                        className="noo-link-btn"
                        disabled={busy}
                        onClick={() => onActPreFlight(pack, 'dismiss')}
                      >
                        忽略
                      </button>
                    </>
                  ) : tone === 'dismiss' ? (
                    <>
                      <button
                        type="button"
                        className="noo-btn noo-btn-ghost noo-btn-sm"
                        disabled={busy}
                        onClick={() => onActPreFlight(pack, 'dismiss')}
                      >
                        忽略移出
                      </button>
                      <button
                        type="button"
                        className="noo-link-btn"
                        disabled={busy}
                        onClick={() => onActPreFlight(pack, 'approve')}
                      >
                        确认放行
                      </button>
                      <button
                        type="button"
                        className="noo-link-btn"
                        disabled={busy}
                        onClick={() => onActPreFlight(pack, 'escalate_council')}
                      >
                        转入推演
                      </button>
                    </>
                  ) : (
                    <>
                      <button
                        type="button"
                        className="noo-btn noo-btn-cobalt-outline noo-btn-sm"
                        disabled={busy}
                        onClick={() => onActPreFlight(pack, 'escalate_council')}
                      >
                        转入推演
                      </button>
                      <button
                        type="button"
                        className="noo-btn noo-btn-ghost noo-btn-sm"
                        disabled={busy}
                        onClick={() => onActPreFlight(pack, 'approve')}
                      >
                        确认放行
                      </button>
                      <div className="noo-preflight-sub-links">
                        <button
                          type="button"
                          className="noo-link-btn"
                          disabled={busy}
                          onClick={() => onActPreFlight(pack, 'dismiss')}
                        >
                          忽略
                        </button>
                        <button
                          type="button"
                          className="noo-link-btn"
                          disabled={busy}
                          onClick={() => onActPreFlight(pack, 'reject')}
                        >
                          退回
                        </button>
                      </div>
                    </>
                  )}
                </div>
              </article>
            )
          })}
        </div>
      )}
    </section>
  )

  const nightlyCard = (
    <section className="noo-card noo-dream-card" aria-label="夜间整理与待确认记忆">
      <div className="noo-card-head-row">
        <div>
          <div style={{ display: 'flex', alignItems: 'center', gap: 8 }}>
            <SkeuoIcon name="theme-moon" size={22} />
            <h2 className="noo-card-title">
              {realmMode === 'life'
                ? '夜间整理（仅生活域）'
                : realmMode === 'invest'
                  ? '夜间整理（仅投资域）'
                  : realmMode === 'custom'
                    ? `夜间整理（仅${activeRealm?.name || '本域'}）`
                    : '夜间整理'}
            </h2>
          </div>
          <div className="noo-muted-xs" style={{ marginTop: 3 }}>
            {latestDream
              ? realmMode === 'work' || realmMode === 'panoramic'
                ? `上次整理 ${latestDream.ran_at.slice(5, 16).replace('T', ' ')} · 扫描 ${latestDream.scanned_sessions} 会话 / ${latestDream.scanned_meetings} 会议 · 发现 ${latestDream.latent_relations_found} 条新关联`
                : `上次整理 ${latestDream.ran_at.slice(5, 16).replace('T', ' ')} · 扫描 ${latestDream.scanned_sessions} 对话 · 发现 ${latestDream.latent_relations_found} 条新线索`
              : realmMode === 'life'
                ? `每日 ${dreamTimeLabel} 仅整理本域对话沉淀的偏好、纪念日与生活线索`
                : realmMode === 'invest'
                  ? `每日 ${dreamTimeLabel} 仅整理投资域复盘记录、标的脉络与纪律校准线索`
                  : realmMode === 'custom'
                    ? `每日 ${dreamTimeLabel} 自动整理「${activeRealm?.name || '本域'}」对话沉淀的新线索与关联`
                    : `每日 ${dreamTimeLabel} 自动归并去重、补充图谱关联与校验原则冲突`}
          </div>
        </div>
        <div style={{ display: 'flex', alignItems: 'center', gap: 6, flexWrap: 'wrap' }}>
          {overview.proposals.length >= 2 && onBatchResolveProposals && (
            <>
              {confirmBatchDismiss ? (
                <>
                  <button
                    type="button"
                    className="noo-btn noo-btn-danger noo-btn-xs"
                    disabled={batchResolvingProposals}
                    onClick={() => {
                      setConfirmBatchDismiss(false)
                      onBatchResolveProposals('dismiss')
                    }}
                  >
                    确认全部略过 ({overview.proposals.length})
                  </button>
                  <button
                    type="button"
                    className="noo-btn noo-btn-ghost noo-btn-xs"
                    onClick={() => setConfirmBatchDismiss(false)}
                  >
                    取消
                  </button>
                </>
              ) : (
                <button
                  type="button"
                  className="noo-btn noo-btn-ghost noo-btn-xs"
                  disabled={batchResolvingProposals}
                  onClick={() => setConfirmBatchDismiss(true)}
                >
                  全部略过 ({overview.proposals.length})
                </button>
              )}
              <button
                type="button"
                className="noo-btn noo-btn-ghost noo-btn-xs"
                disabled={batchResolvingProposals}
                onClick={() => {
                  setConfirmBatchDismiss(false)
                  onBatchResolveProposals('accept')
                }}
              >
                全部收入
              </button>
            </>
          )}
          <button
            type="button"
            className="noo-btn noo-btn-ghost noo-btn-sm"
            disabled={dreamLoading}
            onClick={onRunDream}
          >
            <IconMoonStars size={14} />
            {dreamLoading ? '整理中…' : '立即整理'}
          </button>
        </div>
      </div>

      {overview.proposals.length === 0 ? (
        <div className="noo-calm-inline">
          暂无待确认记忆。定期整理或同步记忆发现的新线索会显示于此。
        </div>
      ) : (
        <div className="noo-proposal-stream">
          {overview.proposals.slice(0, 6).map((p) => {
            const isEditing = editingProposalId === p.id
            const isProjectBinding = p.kind === 'project_binding'
            const payload = (p.payload || {}) as Record<string, unknown>
            const bindingProjectName =
              typeof payload.project_name === 'string' ? payload.project_name.trim() : ''
            const bindingTag =
              typeof payload.tag === 'string'
                ? payload.tag.trim()
                : typeof payload.realm_tag === 'string'
                  ? payload.realm_tag.trim()
                  : ''
            return (
              <div key={p.id} className="noo-proposal-row-v3">
                {isEditing ? (
                  <div style={{ flex: 1, display: 'flex', flexDirection: 'column', gap: 6 }}>
                    <input
                      className="noo-input"
                      value={editTitle}
                      onChange={(e) => setEditTitle(e.target.value)}
                    />
                    <textarea
                      className="noo-textarea"
                      rows={2}
                      value={editSummary}
                      onChange={(e) => setEditSummary(e.target.value)}
                    />
                    <div style={{ display: 'flex', gap: 6 }}>
                      <button
                        type="button"
                        className="noo-btn noo-btn-primary noo-btn-xs"
                        onClick={() => submitEditProposal(p.id)}
                      >
                        {isProjectBinding ? '保存并确认打标签' : '保存并收入识海'}
                      </button>
                      <button
                        type="button"
                        className="noo-btn noo-btn-ghost noo-btn-xs"
                        onClick={() => setEditingProposalId(null)}
                      >
                        取消
                      </button>
                    </div>
                  </div>
                ) : (
                  <>
                    <div className="noo-proposal-main">
                      <div className="noo-proposal-title-line">
                        {isProjectBinding ? (
                          <span className="noo-badge is-cobalt">项目归属</span>
                        ) : (
                          <span className="noo-badge is-teal">
                            {p.kind === 'relation' ? '新关联' : p.kind === 'principle' ? '原则强化' : '记忆沉淀'}
                          </span>
                        )}
                        <span className="noo-proposal-title">
                          {p.title.replace(/^\[\s*\]\s*/, '').replace(/\*\*|__/g, '')}
                        </span>
                      </div>
                      <div className="noo-proposal-summary">
                        {p.summary
                          .replace(/\[([^\]]+)\]\(file:\/\/\/[^)]+\)/g, '$1')
                          .replace(/\[([^\]]+)\]\(https?:\/\/[^)]+\)/g, '$1')
                          .replace(/file:\/\/\/\S+/g, '')
                          .replace(/\*\*|__|`/g, '')
                          .replace(/\s{2,}/g, ' ')
                          .trim()}
                      </div>
                      {isProjectBinding && (bindingProjectName || bindingTag) && (
                        <div className="noo-proposal-binding-meta" data-testid={`proposal-binding-meta-${p.id}`}>
                          {bindingProjectName && (
                            <span className="noo-mini-tag is-cobalt">项目：{bindingProjectName}</span>
                          )}
                          {bindingTag && (
                            <span className="noo-mini-tag is-teal">确认后打标签：{bindingTag}</span>
                          )}
                        </div>
                      )}
                      <div className="noo-muted-xs">
                        来源：{provenanceLabel(p.provenance?.source_type)} · 置信度{' '}
                        {Math.round((p.confidence || 0.8) * 100)}%
                      </div>
                    </div>
                    <div className="noo-proposal-btns">
                      <button
                        type="button"
                        className="noo-pill-btn is-outline"
                        onClick={() => onResolveProposal(p.id, 'accept', undefined)}
                      >
                        <IconCheck size={12} />
                        {isProjectBinding ? '确认并打标签' : '收入识海'}
                      </button>
                      <button
                        type="button"
                        className="noo-icon-btn"
                        aria-label="编辑记忆"
                        onClick={() => startEditProposal(p)}
                      >
                        <IconEdit size={13} />
                      </button>
                      <button
                        type="button"
                        className="noo-icon-btn"
                        aria-label="略过记忆"
                        onClick={() => onResolveProposal(p.id, 'dismiss')}
                      >
                        <IconX size={13} />
                      </button>
                    </div>
                  </>
                )}
              </div>
            )
          })}
        </div>
      )}
    </section>
  )

  const quickMirrorTitle =
    realmMode === 'life'
      ? '生活随记与推演'
      : realmMode === 'invest'
        ? '策略与纪律推演'
        : realmMode === 'custom'
          ? `${activeRealm?.name || '本域'}随记与推演`
          : realmMode === 'panoramic'
            ? '跨海快速推演'
            : '快速推演'
  const quickMirrorPlaceholder =
    realmMode === 'life'
      ? '写下一句生活想法、偏好，或抛一个纠结的问题（如：周末去哪玩、买不买某件大件）…（Ctrl+Enter 立即推演）'
      : realmMode === 'invest'
        ? '输入准备执行的买卖计划、仓位调整或复盘思考，校验是否触碰交易红线…（Ctrl+Enter 立即推演）'
        : realmMode === 'custom'
          ? `输入「${activeRealm?.name || '本域'}」的灵感、待决策问题或阶段复盘…（Ctrl+Enter 立即推演）`
          : realmMode === 'panoramic'
            ? '输入跨领域问题或随想（如：本周工作与生活节奏怎么平衡）…（Ctrl+Enter 立即推演）'
            : '输入待决策事项、会议片段或随想…（Ctrl+Enter 立即推演）'

  const quickMirrorCard = (
    <section className="noo-card noo-quick-mirror-card" aria-label={quickMirrorTitle} data-testid={`pulse-mirror-${realmMode}`}>
      <div className="noo-card-head-row">
        <div style={{ display: 'flex', alignItems: 'center', gap: 8 }}>
          <SkeuoIcon name="sparkle" size={22} />
          <h3 className="noo-card-title">{quickMirrorTitle}</h3>
        </div>
        <button
          type="button"
          className="noo-link-btn"
          onClick={() => onOpenCouncil(mirrorPrompt)}
        >
          进入多视角推演 →
        </button>
      </div>
      <textarea
        className="noo-textarea"
        rows={2}
        placeholder={quickMirrorPlaceholder}
        value={mirrorPrompt}
        onChange={(e) => onMirrorPromptChange(e.target.value)}
        onKeyDown={(e) => {
          if ((e.ctrlKey || e.metaKey) && e.key === 'Enter' && mirrorPrompt.trim()) {
            e.preventDefault()
            onRunMirror(mirrorPrompt.trim(), false)
          }
        }}
      />
      <div className="noo-quick-mirror-foot">
        <div style={{ display: 'flex', gap: 8, flexWrap: 'wrap', alignItems: 'center' }}>
          <button
            type="button"
            className="noo-btn noo-btn-primary noo-btn-sm"
            disabled={mirrorLoading || !mirrorPrompt.trim()}
            onClick={() => onRunMirror(mirrorPrompt.trim(), false)}
          >
            <IconPlayerPlay size={14} />
            {mirrorLoading ? '推演中…' : '按原则推演'}
          </button>
          {realmMode === 'panoramic' && activeRealms.length > 0 && (
            <select
              className="noo-select"
              style={{ width: 'auto', height: 30, fontSize: 12, padding: '0 8px' }}
              aria-label="记入识海归属领域"
              value={panoramicCaptureRealmId}
              onChange={(e) => setPanoramicCaptureRealmId(e.target.value)}
            >
              {activeRealms.map((rm) => (
                <option key={rm.id} value={rm.id}>
                  归属：{rm.name}
                </option>
              ))}
            </select>
          )}
          <button
            type="button"
            className="noo-btn noo-btn-ghost noo-btn-sm"
            disabled={captureLoading || !mirrorPrompt.trim()}
            onClick={() =>
              onCaptureThought(
                mirrorPrompt.trim(),
                'note',
                realmMode === 'panoramic' ? { realmId: panoramicCaptureRealmId } : undefined,
              )
            }
          >
            <IconBookmark size={14} />
            记入识海
          </button>
        </div>
        <div className="noo-quick-prompts">
          {quickPrompts.map((q) => (
            <button
              key={q}
              type="button"
              className="noo-chip-btn"
              onClick={() => onMirrorPromptChange(q)}
            >
              {q}
            </button>
          ))}
        </div>
      </div>

      {mirrorResult && (
        <div className="noo-mirror-inline-res">
          {mirrorResult.security_blocked_external && mirrorResult.security_warning && (
            <div className="noo-guard-banner" style={{ marginBottom: 10 }}>
              <IconShieldLock size={15} />
              <span style={{ flex: 1 }}>{mirrorResult.security_warning}</span>
              <button
                type="button"
                className="noo-btn noo-btn-ghost noo-btn-xs"
                disabled={mirrorLoading}
                onClick={() => onRunMirror(mirrorPrompt.trim(), false, true)}
              >
                仍用外部模型推演
              </button>
            </div>
          )}
          <MarkdownContent value={mirrorResult.answer} />
          <div style={{ display: 'flex', gap: 8, marginTop: 10 }}>
            <button
              type="button"
              className="noo-btn noo-btn-ghost noo-btn-xs"
              onClick={() => onStartSessionWithCapsule(mirrorResult.capsule_prompt)}
            >
              带入新对话
              <IconArrowRight size={13} />
            </button>
          </div>
        </div>
      )}
    </section>
  )

  const topicAnalysisCard = (
    <section className="noo-card noo-v4-card" aria-label={realmMode === 'invest' ? '投资专题研判' : '专题研判'}>
      <div className="noo-card-head-row">
        <div style={{ display: 'flex', alignItems: 'center', gap: 8 }}>
          <SkeuoIcon name="multi-review" size={22} />
          <h3 className="noo-card-title">{realmMode === 'invest' ? '投资专题研判' : '专题研判'}</h3>
        </div>
        <span className="noo-muted-xs">多路并行核查与方案收敛</span>
      </div>

      <div className="noo-v4-warroom-input">
        <input
          type="text"
          className="noo-input"
          placeholder={
            realmMode === 'invest'
              ? '输入复杂投资议题（如：评估某板块轮动或组合回撤应对方案）…'
              : '输入复杂议题（如：评估某系统延期的影响与应对方案）…'
          }
          value={warObjective}
          onChange={(e) => setWarObjective(e.target.value)}
          onKeyDown={(e) => {
            if (e.key === 'Enter' && warObjective.trim() && onLaunchWarRoom) {
              e.preventDefault()
              onLaunchWarRoom({
                objective: warObjective.trim(),
                auto_dispatch: realmMode === 'work' ? warDispatch : false,
                push_im: warPushIM,
                broadcast_avatar: avatarPluginEnabled,
              })
              setWarObjective('')
            }
          }}
        />
        <button
          type="button"
          className="noo-btn noo-btn-primary noo-btn-sm"
          disabled={warRoomLoading || !warObjective.trim() || !onLaunchWarRoom}
          onClick={() => {
            if (!warObjective.trim() || !onLaunchWarRoom) return
            onLaunchWarRoom({
              objective: warObjective.trim(),
              auto_dispatch: realmMode === 'work' ? warDispatch : false,
              push_im: warPushIM,
              broadcast_avatar: avatarPluginEnabled,
            })
            setWarObjective('')
          }}
        >
          <IconRocket size={14} />
          {warRoomLoading ? '研判中…' : '发起研判'}
        </button>
      </div>

      <div className="noo-v4-toggle-row">
        {realmMode === 'work' && (
          <label className="noo-switch-label">
            <input
              type="checkbox"
              className="noo-switch-input"
              checked={warDispatch}
              onChange={(e) => setWarDispatch(e.target.checked)}
              {...({ switch: '' } as Record<string, unknown>)}
            />
            同时调起后台助手核查代码与日志
          </label>
        )}
        <label className="noo-switch-label">
          <input
            type="checkbox"
            className="noo-switch-input"
            checked={warPushIM}
            onChange={(e) => setWarPushIM(e.target.checked)}
            {...({ switch: '' } as Record<string, unknown>)}
          />
          结果简报推送微信/钉钉
        </label>
      </div>

      {latestWarMission && (
        <div className="noo-v4-warroom-result">
          <div className="noo-v4-warroom-head">
            <strong>{latestWarMission.objective}</strong>
            <span className="noo-badge is-teal">{latestWarMission.tracks.length} 路已完成</span>
          </div>
          <div className="noo-v4-tracks">
            {latestWarMission.tracks.map((trk) => (
              <div key={trk.id} className={`noo-v4-track is-${trk.status}`}>
                <div className="noo-v4-track-top">
                  <span>{trk.title}</span>
                  {trk.session_key && (
                    <button
                      type="button"
                      className="noo-link-btn"
                      onClick={() => onOpenSession(trk.session_key!)}
                    >
                      看会话 →
                    </button>
                  )}
                </div>
                {trk.summary && <div className="noo-v4-track-desc">{trk.summary}</div>}
              </div>
            ))}
          </div>
          {latestWarMission.key_risks && latestWarMission.key_risks.length > 0 && (
            <div className="noo-v4-bullets">
              <div className="noo-v4-mini-head">核心风险与建议</div>
              {latestWarMission.key_risks.slice(0, 2).map((r, idx) => (
                <div key={idx} className="noo-v4-bullet-line is-risk">• {r}</div>
              ))}
              {latestWarMission.recommended_moves?.slice(0, 2).map((mv, idx) => (
                <div key={idx} className="noo-v4-bullet-line">→ {mv}</div>
              ))}
            </div>
          )}
          {latestWarMission.opening_script && (
            <div className="noo-nudge-box" style={{ marginTop: 8 }}>
              <div className="noo-nudge-text">
                <strong>{blueprint.councilConclusionLabel}：</strong>
                {latestWarMission.opening_script}
              </div>
              <button
                type="button"
                className="noo-btn noo-btn-ghost noo-btn-xs"
                onClick={() => onCopyText(latestWarMission.opening_script!, blueprint.councilConclusionLabel)}
              >
                <IconCopy size={12} />
                复制
              </button>
            </div>
          )}
        </div>
      )}
    </section>
  )

  const workSayDoCard = sayDoGap ? (
    <section className="noo-card noo-v4-card" aria-label="精力复盘">
      <div className="noo-card-head-row">
        <div style={{ display: 'flex', alignItems: 'center', gap: 8 }}>
          <SkeuoIcon name="heartbeat" size={22} />
          <h3 className="noo-card-title">精力复盘（近 {sayDoGap.window_days} 天）</h3>
        </div>
        <div style={{ display: 'flex', alignItems: 'center', gap: 8 }}>
          <span className={`noo-badge ${sayDoGap.alignment_score >= 80 ? 'is-teal' : 'is-orange'}`}>
            聚焦度 {sayDoGap.alignment_score}/100
          </span>
          {onRefreshSayDoGap && (
            <button
              type="button"
              className="noo-icon-btn"
              aria-label="刷新精力复盘"
              disabled={sayDoLoading}
              onClick={onRefreshSayDoGap}
            >
              <IconRefresh size={14} />
            </button>
          )}
        </div>
      </div>

      <div className="noo-v4-saydo-summary">{sayDoGap.executive_summary}</div>

      <div className="noo-v4-attn-bar" role="img" aria-label="精力分布">
        {sayDoGap.attention_breakdown
          .filter((sl) => sl.percent > 0)
          .map((sl) => (
            <div
              key={sl.category}
              className={`noo-v4-attn-seg is-${sl.accent}`}
              style={{ width: `${Math.max(4, sl.percent)}%` }}
              title={`${sl.label}：${sl.count} 次（${sl.percent}%）`}
            />
          ))}
      </div>
      <div className="noo-v4-attn-legend">
        {sayDoGap.attention_breakdown.map((sl) => (
          <span key={sl.category} className="noo-v4-attn-chip">
            <span className={`noo-bullet-dot is-${sl.accent === 'mustard' ? 'amber' : sl.accent}`} />
            {sl.label} {sl.percent}%
          </span>
        ))}
      </div>

      {sayDoGap.gaps.length > 0 && (
        <div className="noo-v4-gaps-list">
          {sayDoGap.gaps.slice(0, 3).map((gap) => (
            <div key={gap.id} className="noo-v4-gap-item">
              <div className="noo-v4-gap-head">
                <span className={`noo-loop-status is-${gap.severity}`}>
                  [{gap.severity === 'high' ? '重点偏差' : gap.severity === 'medium' ? '中等偏差' : '提示'}]
                </span>
                <strong>{gap.principle_or_goal}</strong>
              </div>
              <div className="noo-v4-gap-body">{gap.actual_behavior} · {gap.recommended_reflex}</div>
              {onCreateStandingOrder && gap.suggested_order_name && (
                <button
                  type="button"
                  className="noo-pill-btn is-outline"
                  style={{ marginTop: 6 }}
                  onClick={() =>
                    onCreateStandingOrder({
                      name: gap.suggested_order_name!,
                      description: gap.recommended_reflex,
                      trigger_type: gap.suggested_trigger_type || 'schedule',
                      action_kind: gap.suggested_trigger_type === 'loop_overdue' ? 'draft_nudge' : 'push_im_alert',
                      autonomy_level: 'L2',
                      push_im: true,
                      enabled: true,
                    })
                  }
                >
                  <IconBolt size={12} />
                  转为自动规则
                </button>
              )}
            </div>
          ))}
        </div>
      )}
    </section>
  ) : null

  return (
    <div className="noo-scroll-panel noo-space-scroll">
      <div className="noo-space-inner noo-pulse-v3-grid" data-realm-mode={realmMode}>
        <div className="noo-pulse-hero-bento">
          {gaugeCard}
          {realmMode === 'life' || realmMode === 'custom'
            ? lifeScheduleCard
            : realmMode === 'panoramic'
              ? panoramicRadarCard
              : briefingCard}
        </div>

        {realmMode === 'work' && (
          <>
            <div className="noo-pulse-col-left">{workLeftCards}</div>
            <div className="noo-pulse-col-right">
              {workPreflightCard}
              {nightlyCard}
              {quickMirrorCard}
              {topicAnalysisCard}
              {workSayDoCard}
            </div>
          </>
        )}

        {(realmMode === 'life' || realmMode === 'custom') && (
          <>
            <div className="noo-pulse-col-left">
              {quickMirrorCard}
              {scheduleRadarCard}
            </div>
            <div className="noo-pulse-col-right">{nightlyCard}</div>
          </>
        )}

        {realmMode === 'invest' && (
          <>
            <div className="noo-pulse-col-left">
              {quickMirrorCard}
              {topicAnalysisCard}
            </div>
            <div className="noo-pulse-col-right">
              {investFocusCard}
              {scheduleRadarCard}
              {nightlyCard}
            </div>
          </>
        )}

        {realmMode === 'panoramic' && (
          <>
            <div className="noo-pulse-col-left">{quickMirrorCard}</div>
            <div className="noo-pulse-col-right">{nightlyCard}</div>
          </>
        )}
      </div>
    </div>
  )
}
