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
  IconPlayerPlay,
  IconPlus,
  IconRefresh,
  IconRocket,
  IconSend,
  IconShieldLock,
  IconTrash,
  IconVolume,
  IconX,
} from '@tabler/icons-react'
import { useMemo, useState } from 'react'
import { SkeuoIcon } from '../../components/SkeuoIcon'
import type {
  NoosphereBattleBriefing,
  NoosphereDecisionCalibrationStats,
  NoosphereDreamRun,
  NoosphereLaunchWarRoomRequest,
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

interface PulseSpaceProps {
  overview: NoosphereOverviewResponse
  avatarPluginEnabled?: boolean
  loopsData?: NoosphereOpenLoopsResponse
  briefings: NoosphereBattleBriefing[]
  preflightPacks: NoospherePreFlightPack[]
  dreamRuns: NoosphereDreamRun[]
  decisionStats?: NoosphereDecisionCalibrationStats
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
  onCaptureThought: (content: string) => void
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
  loopsData,
  briefings,
  preflightPacks,
  dreamRuns,
  decisionStats,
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
  const [loopTab, setLoopTab] = useState<'owed_to_me' | 'my_commitments' | 'stalled_loops' | 'delegated_loops'>('owed_to_me')
  const [nudgeDrafts, setNudgeDrafts] = useState<Record<string, string>>({})
  const [meetingTopic, setMeetingTopic] = useState('')
  const [editingProposalId, setEditingProposalId] = useState<string | null>(null)
  const [editTitle, setEditTitle] = useState('')
  const [editSummary, setEditSummary] = useState('')
  // V4 local states
  const [warObjective, setWarObjective] = useState('')
  const [warDispatch, setWarDispatch] = useState(false)
  const [warPushIM, setWarPushIM] = useState(false)
  const [showNewOrder, setShowNewOrder] = useState(false)
  const [newOrderName, setNewOrderName] = useState('')
  const [newOrderTrigger, setNewOrderTrigger] = useState<NoosphereStandingOrder['trigger_type']>('oa_sentinel')
  const [newOrderAction, setNewOrderAction] = useState<NoosphereStandingOrder['action_kind']>('preflight_and_push_im')
  const [newOrderPushIM, setNewOrderPushIM] = useState(true)
  const latestWarMission = warRoomMissions[0] || null

  const hasRealCalibration = Boolean(decisionStats?.has_real_calibration)
  const gaugeScore = hasRealCalibration
    ? Math.round(decisionStats?.accuracy_rate ?? 0)
    : Math.round(overview.stats.sync_score || 0)

  const realmVitalityRows = useMemo(() => {
    const map = overview.stats.realm_vitality || {}
    return overview.realms.slice(0, 3).map((rm) => ({
      realm: rm,
      score: Math.round(map[rm.id] ?? 12),
      color: realmAccentColor(rm.accent),
    }))
  }, [overview.realms, overview.stats.realm_vitality])

  // Graduated Braun dial arcs per realm (matching iconic V2 astronomical instrument aesthetic)
  const dialArcs = useMemo(() => {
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
  }, [realmVitalityRows])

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

  const latestBrief = briefings[0] || null
  const latestDream = dreamRuns[0] || null
  const pendingPacks = preflightPacks.filter((p) => p.status === 'pending')

  const quickPrompts = useMemo(() => {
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
    if (list.length < 2) list.push('今天最该亲自盯紧哪一件事？')
    return list.slice(0, 2)
  }, [overview.entities, overview.live_todos])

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

  return (
    <div className="noo-scroll-panel noo-space-scroll">
      <div className="noo-space-inner noo-pulse-v3-grid">
        {/* ==================== FLAGSHIP TOP HERO BENTO: Dial + Today's Briefing ==================== */}
        <div className="noo-pulse-hero-bento">
          {/* 1. Decision Alignment Gauge */}
          <section className="noo-card noo-calib-gauge-card" aria-label="决策吻合度">
            <div className="noo-card-head-row">
              <h2 className="noo-card-title">
                {hasRealCalibration ? '决策吻合度' : '识海同步度'}
              </h2>
              <button
                type="button"
                className="noo-link-btn"
                onClick={onOpenDecisionDrawer}
              >
                {decisionStats?.pending_due_count
                  ? `${decisionStats.pending_due_count} 项待回访 →`
                  : '决策回访 →'}
              </button>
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
                {hasRealCalibration && (
                  <div className="noo-gauge-subtitle">
                    近 {decisionStats?.calibrated_count} 项决策回访 · {decisionStats?.accurate_count} 项吻合
                  </div>
                )}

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
                    发起推演
                  </button>
                </div>
              </div>
            </div>

            <div className="noo-gauge-stats-bar">
              <div className="noo-stat-cell">
                <span className="noo-stat-num">{overview.stats.entity_count}</span>
                <span className="noo-stat-label">实体</span>
              </div>
              <div className="noo-stat-cell">
                <span className="noo-stat-num">{overview.stats.principle_count}</span>
                <span className="noo-stat-label">原则</span>
              </div>
              <div className="noo-stat-cell">
                <span className="noo-stat-num">{overview.stats.memory_count}</span>
                <span className="noo-stat-label">记忆</span>
              </div>
            </div>
          </section>

          {/* 2. Pre-Meeting & Daily Briefing Spotlight */}
          <section className="noo-card noo-briefing-card" aria-label="会前简报">
            <div className="noo-card-head-row">
              <div style={{ display: 'flex', alignItems: 'center', gap: 8 }}>
                <SkeuoIcon name="digest" size={22} />
                <h2 className="noo-card-title">会前简报</h2>
              </div>
              <div style={{ display: 'flex', gap: 6 }}>
                <button
                  type="button"
                  className="noo-btn noo-btn-ghost noo-btn-xs"
                  disabled={briefingLoading}
                  onClick={() => onGenerateBriefing('morning', '', false)}
                >
                  晨报
                </button>
                <button
                  type="button"
                  className="noo-btn noo-btn-ghost noo-btn-xs"
                  disabled={briefingLoading}
                  onClick={() => onGenerateBriefing('evening', '', false)}
                >
                  晚报
                </button>
              </div>
            </div>

            <div className="noo-brief-input-row">
              <input
                type="text"
                className="noo-input noo-brief-input"
                placeholder="输入会议主题或人名…"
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
                onClick={() => onGenerateBriefing('pre_meeting', meetingTopic.trim() || '专项对齐会', false)}
              >
                {briefingLoading ? '生成中…' : '生成简报'}
              </button>
            </div>

            {latestBrief ? (
              <div className="noo-brief-content">
                <div className="noo-brief-title-row">
                  <div>
                    <div className="noo-brief-title" style={{ display: 'flex', alignItems: 'center', gap: 6, flexWrap: 'wrap' }}>
                      <span>{latestBrief.title}</span>
                      {latestBrief.source === 'session_published' && (
                        <span className="noo-badge is-teal">领域化身同步</span>
                      )}
                    </div>
                    {latestBrief.subtitle && (
                      <div className="noo-brief-sub">{latestBrief.subtitle}</div>
                    )}
                  </div>
                  {avatarPluginEnabled && (
                    <button
                      type="button"
                      className="noo-pill-btn is-orange-outline"
                      disabled={briefingLoading}
                      onClick={() =>
                        onGenerateBriefing(
                          latestBrief.kind,
                          latestBrief.topic || latestBrief.title,
                          true,
                        )
                      }
                      title="推送至桌面化身与移动端"
                    >
                      <IconVolume size={12} />
                      同步到化身
                    </button>
                  )}
                </div>

                <ul className="noo-brief-bullets">
                  {latestBrief.key_people.length > 0 && (
                    <li>
                      <span className="noo-bullet-dot is-cobalt" />
                      <span>
                        <strong>关键人物：</strong>
                        {latestBrief.key_people.map((p) => p.label).join(' / ')}
                      </span>
                    </li>
                  )}
                  {latestBrief.open_loops.slice(0, 1).map((lp, idx) => (
                    <li key={idx}>
                      <span className="noo-bullet-dot is-amber" />
                      <span>
                        <strong>待核对承诺：</strong>
                        {lp.label} — {lp.detail}
                      </span>
                    </li>
                  ))}
                  {latestBrief.redlines.slice(0, 1).map((rl, idx) => (
                    <li key={idx}>
                      <span className="noo-bullet-dot is-orange" />
                      <span>
                        <strong>守住红线：</strong>
                        {rl.label}
                      </span>
                    </li>
                  ))}
                </ul>

                {latestBrief.opening_script && (
                  <div className="noo-brief-script">
                    <span>开场口径：{latestBrief.opening_script}</span>
                    <button
                      type="button"
                      className="noo-icon-btn"
                      aria-label="复制开场口径"
                      onClick={() => onCopyText(latestBrief.opening_script || '', '开场口径')}
                    >
                      <IconCopy size={13} />
                    </button>
                  </div>
                )}
              </div>
            ) : (
              <div className="noo-calm-inline">
                输入会议主题或点击右上角「晨报 / 晚报」，汇总相关人物、待跟进承诺与底线原则。
              </div>
            )}
          </section>
        </div>

        {/* ==================== LEFT COLUMN: Commitments + Pending Reviews + Rules ==================== */}
        <div className="noo-pulse-col-left">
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
                  ? '暂无放手委派项。对资深同事主责事项可点「委派知情」免催办。'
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

          {/* 2. Automation Rules */}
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
                    <option value="oa_sentinel">OA 哨兵待审批</option>
                    <option value="gitlab_ci">GitLab CI 流水线失败</option>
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
                    <option value="preflight_and_push_im">红线预审并推送 IM</option>
                    <option value="dispatch_agent">拉起 Agent 排查</option>
                    <option value="draft_nudge">自动起草催办</option>
                    <option value="weekly_saydo_digest">生成精力复盘周报</option>
                    <option value="push_im_alert">即时推送 IM 提醒</option>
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
              {standingOrders.map((ord) => (
                <div key={ord.id} className={`noo-v4-order-item${ord.enabled ? '' : ' is-disabled'}`}>
                  <div className="noo-v4-order-main">
                    <div className="noo-v4-order-title-row">
                      <span className={`noo-badge ${ord.autonomy_level === 'L3' ? 'is-orange' : 'is-cobalt'}`}>
                        {ord.autonomy_level}
                      </span>
                      <span className="noo-v4-order-name">{ord.name}</span>
                      {ord.push_im && (
                        <span className="noo-mini-tag" title="触发时通过 IM 推送微信/钉钉">
                          <IconBrandTelegram size={11} /> IM 推送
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
                      <button
                        type="button"
                        className="noo-icon-btn"
                        aria-label={`删除规则 ${ord.name}`}
                        onClick={() => onDeleteStandingOrder(ord.id)}
                      >
                        <IconTrash size={13} />
                      </button>
                    )}
                  </div>
                </div>
              ))}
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
        </div>

        {/* ==================== RIGHT COLUMN: Pending Reviews + Nightly Consolidation + Quick Mirror + Topic Analysis + Focus Review ==================== */}
        <div className="noo-pulse-col-right">
          {/* 1. Pending Reviews & Anomalies */}
          <section className="noo-card noo-preflight-card" aria-label="待审事项">
            <div className="noo-card-head-row">
              <div style={{ display: 'flex', alignItems: 'center', gap: 8 }}>
                <SkeuoIcon name="approval-strict" size={22} />
                <h2 className="noo-card-title">
                  待审事项 ({pendingPacks.length})
                </h2>
              </div>
              <button
                type="button"
                className="noo-btn noo-btn-ghost noo-btn-xs"
                onClick={onOpenNewPreFlight}
                title="提交一条 OA 审批或异常进行预审"
              >
                <IconPlus size={13} />
                提交预审
              </button>
            </div>

            {pendingPacks.length === 0 ? (
              <div className="noo-preflight-calm">
                <SkeuoIcon name="approval-auto" size={24} style={{ flexShrink: 0 }} />
                <div>
                  <div style={{ fontWeight: 600, fontSize: 13.5 }}>暂无待审事项</div>
                  <div className="noo-muted-xs" style={{ marginTop: 2 }}>
                    OA 待审批、GitLab CI 失败或任务异常经自动比对后，将在此生成预审摘要。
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
                              : '待本尊确认'
                  const scopeLabel =
                    pack.scope_relevance === 'owned'
                      ? '本尊主责'
                      : pack.scope_relevance === 'related'
                        ? '关联协同'
                        : pack.scope_relevance === 'out_of_scope' && tone !== 'approve' && tone !== 'dismiss'
                          ? '非主责范围'
                          : ''
                  const evalMetaLabel =
                    pack.evaluation_mode === 'llm'
                      ? 'AI 语义预审'
                      : pack.evaluation_mode === 'local'
                        ? '本地回退'
                        : ''
                  const evalMetaTitle =
                    pack.evaluation_mode === 'llm'
                      ? `模型：${pack.evaluation_model || '默认安全模型'}${typeof pack.confidence === 'number' && pack.confidence > 0 ? ` · 置信度 ${Math.round(pack.confidence * 100)}%` : ''}`
                      : pack.security_blocked_external
                        ? '敏感域已拦截外部非脱敏模型，当前使用克制本地模式'
                        : '未配置安全可用模型，当前使用克制本地模式'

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
                          {evalMetaLabel && (
                            <span className="noo-pf-meta-chip is-muted" title={evalMetaTitle}>
                              {evalMetaLabel}
                            </span>
                          )}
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

          {/* 2. Nightly Consolidation & Pending Proposals */}
          <section className="noo-card noo-dream-card" aria-label="夜间整理与待确认提案">
            <div className="noo-card-head-row">
              <div>
                <div style={{ display: 'flex', alignItems: 'center', gap: 8 }}>
                  <SkeuoIcon name="theme-moon" size={22} />
                  <h2 className="noo-card-title">夜间整理</h2>
                </div>
                <div className="noo-muted-xs" style={{ marginTop: 3 }}>
                  {latestDream
                    ? `上次整理 ${latestDream.ran_at.slice(5, 16).replace('T', ' ')} · 扫描 ${latestDream.scanned_sessions} 会话 / ${latestDream.scanned_meetings} 会议 · 发现 ${latestDream.latent_relations_found} 条新关联`
                    : '每日 03:00 自动归并去重、补充图谱关联与校验原则冲突'}
                </div>
              </div>
              <div style={{ display: 'flex', alignItems: 'center', gap: 6, flexWrap: 'wrap' }}>
                {overview.proposals.length >= 2 && onBatchResolveProposals && (
                  <>
                    <button
                      type="button"
                      className="noo-btn noo-btn-ghost noo-btn-xs"
                      disabled={batchResolvingProposals}
                      onClick={() => onBatchResolveProposals('dismiss')}
                    >
                      全部驳回 ({overview.proposals.length})
                    </button>
                    <button
                      type="button"
                      className="noo-btn noo-btn-ghost noo-btn-xs"
                      disabled={batchResolvingProposals}
                      onClick={() => onBatchResolveProposals('accept')}
                    >
                      全部采纳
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
                暂无待确认提案。定期整理或同步记忆发现的新线索会显示于此。
              </div>
            ) : (
              <div className="noo-proposal-stream">
                {overview.proposals.slice(0, 6).map((p) => {
                  const isEditing = editingProposalId === p.id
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
                              保存并写入识海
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
                              <span className="noo-badge is-teal">{p.kind === 'relation' ? '新关联' : p.kind === 'principle' ? '原则强化' : '记忆沉淀'}</span>
                              <span className="noo-proposal-title">{p.title}</span>
                            </div>
                            <div className="noo-proposal-summary">{p.summary}</div>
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
                              写入识海
                            </button>
                            <button
                              type="button"
                              className="noo-icon-btn"
                              aria-label="编辑提案"
                              onClick={() => startEditProposal(p)}
                            >
                              <IconEdit size={13} />
                            </button>
                            <button
                              type="button"
                              className="noo-icon-btn"
                              aria-label="忽略提案"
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

          {/* 3. Quick Reasoning & Thought Capture */}
          <section className="noo-card noo-quick-mirror-card" aria-label="快速推演与速记">
            <div className="noo-card-head-row">
              <div style={{ display: 'flex', alignItems: 'center', gap: 8 }}>
                <SkeuoIcon name="sparkle" size={22} />
                <h3 className="noo-card-title">快速推演</h3>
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
              placeholder="输入待决策事项、会议片段或随想…（Ctrl+Enter 立即推演）"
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
              <div style={{ display: 'flex', gap: 8, flexWrap: 'wrap' }}>
                <button
                  type="button"
                  className="noo-btn noo-btn-primary noo-btn-sm"
                  disabled={mirrorLoading || !mirrorPrompt.trim()}
                  onClick={() => onRunMirror(mirrorPrompt.trim(), false)}
                >
                  <IconPlayerPlay size={14} />
                  {mirrorLoading ? '推演中…' : '按原则推演'}
                </button>
                <button
                  type="button"
                  className="noo-btn noo-btn-ghost noo-btn-sm"
                  disabled={captureLoading || !mirrorPrompt.trim()}
                  onClick={() => onCaptureThought(mirrorPrompt.trim())}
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

          {/* Parallel Topic Analysis */}
          <section className="noo-card noo-v4-card" aria-label="专题研判">
            <div className="noo-card-head-row">
              <div style={{ display: 'flex', alignItems: 'center', gap: 8 }}>
                <SkeuoIcon name="multi-review" size={22} />
                <h3 className="noo-card-title">专题研判</h3>
              </div>
              <span className="noo-muted-xs">多路并行核查与方案收敛</span>
            </div>

            <div className="noo-v4-warroom-input">
              <input
                type="text"
                className="noo-input"
                placeholder="输入复杂议题（如：评估某系统延期的影响与应对方案）…"
                value={warObjective}
                onChange={(e) => setWarObjective(e.target.value)}
                onKeyDown={(e) => {
                  if (e.key === 'Enter' && warObjective.trim() && onLaunchWarRoom) {
                    e.preventDefault()
                    onLaunchWarRoom({
                      objective: warObjective.trim(),
                      auto_dispatch: warDispatch,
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
                    auto_dispatch: warDispatch,
                    push_im: warPushIM,
                    broadcast_avatar: true,
                  })
                  setWarObjective('')
                }}
              >
                <IconRocket size={14} />
                {warRoomLoading ? '研判中…' : '发起研判'}
              </button>
            </div>

            <div className="noo-v4-toggle-row">
              <label className="noo-switch-label">
                <input
                  type="checkbox"
                  className="noo-switch-input"
                  checked={warDispatch}
                  onChange={(e) => setWarDispatch(e.target.checked)}
                  {...({ switch: '' } as Record<string, unknown>)}
                />
                同时调起后台 Agent 核查代码与日志
              </label>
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
                      <strong>建议口径：</strong>
                      {latestWarMission.opening_script}
                    </div>
                    <button
                      type="button"
                      className="noo-btn noo-btn-ghost noo-btn-xs"
                      onClick={() => onCopyText(latestWarMission.opening_script!, '建议口径')}
                    >
                      <IconCopy size={12} />
                      复制
                    </button>
                  </div>
                )}
              </div>
            )}
          </section>

          {/* Attention & Focus Review */}
          {sayDoGap && (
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

              {/* Stacked Attention Bar */}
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
          )}
        </div>
      </div>
    </div>
  )
}
