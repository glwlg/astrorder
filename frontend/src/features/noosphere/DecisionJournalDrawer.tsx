import {
  IconCheck,
  IconClock,
  IconPlus,
  IconScale,
  IconX,
} from '@tabler/icons-react'
import { useEffect, useMemo, useState } from 'react'
import type {
  NoosphereDecisionRecord,
  NoosphereDecisionsResponse,
} from '../../api/client'
import { getRealmBlueprint, type RealmKind } from './realmBlueprint'

interface DecisionJournalDrawerProps {
  data?: NoosphereDecisionsResponse
  calibrating?: boolean
  realmKind?: RealmKind
  variant?: 'drawer' | 'panel'
  focusedDecisionId?: string | null
  onCalibrate: (id: string, outcome: 'accurate' | 'partial' | 'regret', lesson: string) => void
  onOpenNewDecision: () => void
  onClose?: () => void
}

const OUTCOME_LABEL: Record<string, { label: string; cls: string }> = {
  accurate: { label: '已验证准确', cls: 'is-teal' },
  partial: { label: '部分偏差', cls: 'is-mustard' },
  regret: { label: '复盘反悔', cls: 'is-orange' },
  pending: { label: '待回访', cls: '' },
}

export function DecisionJournalDrawer({
  data,
  calibrating = false,
  realmKind = 'work',
  variant = 'drawer',
  focusedDecisionId = null,
  onCalibrate,
  onOpenNewDecision,
  onClose,
}: DecisionJournalDrawerProps) {
  const dueList = data?.due || []
  const allItems = data?.items || []
  const stats = data?.stats
  const evolution = stats?.evolution || []
  const blueprint = useMemo(() => getRealmBlueprint(realmKind), [realmKind])

  const pendingList = useMemo(() => {
    const seen = new Set<string>()
    const merged: NoosphereDecisionRecord[] = []
    for (const d of dueList) {
      if (!seen.has(d.id)) {
        seen.add(d.id)
        merged.push(d)
      }
    }
    for (const d of allItems) {
      if (d.outcome === 'pending' && !seen.has(d.id)) {
        seen.add(d.id)
        merged.push(d)
      }
    }
    return merged
  }, [allItems, dueList])

  const [selectedDecisionId, setSelectedDecisionId] = useState<string | null>(
    focusedDecisionId || pendingList[0]?.id || null,
  )
  const [selectedOutcome, setSelectedOutcome] = useState<'accurate' | 'partial' | 'regret'>('accurate')
  const [lesson, setLesson] = useState('')

  useEffect(() => {
    if (focusedDecisionId && allItems.some((d) => d.id === focusedDecisionId)) {
      setSelectedDecisionId(focusedDecisionId)
      return
    }
    if (selectedDecisionId && allItems.some((d) => d.id === selectedDecisionId)) {
      return
    }
    setSelectedDecisionId(pendingList[0]?.id || null)
  }, [allItems, focusedDecisionId, pendingList, selectedDecisionId])

  const activeDecision: NoosphereDecisionRecord | undefined = useMemo(() => {
    if (selectedDecisionId) {
      const hit = allItems.find((d) => d.id === selectedDecisionId) || dueList.find((d) => d.id === selectedDecisionId)
      if (hit) return hit
    }
    return pendingList[0]
  }, [allItems, dueList, pendingList, selectedDecisionId])

  const activeIsDue = Boolean(activeDecision && dueList.some((d) => d.id === activeDecision.id))
  const chartSeries = evolution.slice(0, 2)
  const visibleHistory = variant === 'panel' ? allItems : allItems.slice(0, 12)

  const content = (
    <>
      <div className="noo-decision-drawer-head">
        <div style={{ minWidth: 0, flex: 1 }}>
          <h3 className="noo-decision-drawer-title">决策回访</h3>
          <div className="noo-decision-drawer-sub">
            {stats?.has_real_calibration
              ? `已回访 ${stats.calibrated_count} 项 · 吻合度 ${Math.round(stats.accuracy_rate)}%`
              : `共记录 ${stats?.total_decisions || allItems.length} 项决策 · 回访后自动更新原则权重`}
          </div>
        </div>
        <div style={{ display: 'flex', gap: 6, flex: 'none' }}>
          <button
            type="button"
            className={variant === 'panel' ? 'noo-btn noo-btn-primary noo-btn-sm' : 'noo-icon-btn'}
            title="新增决策记录"
            aria-label="记录新决策"
            onClick={onOpenNewDecision}
          >
            <IconPlus size={15} />
            {variant === 'panel' && <span>记录新决策</span>}
          </button>
          {onClose && variant === 'drawer' && (
            <button
              type="button"
              className="noo-icon-btn"
              title="收起决策抽屉"
              aria-label="收起决策抽屉"
              onClick={onClose}
            >
              <IconX size={15} />
            </button>
          )}
        </div>
      </div>

      <div className={variant === 'panel' ? 'noo-decision-panel-grid' : 'noo-decision-drawer-body'}>
        <div className="noo-decision-col-main">
          {/* Top Highlight Card: Selected Pending Decision Calibration OR Historical Detail Inspection */}
          {activeDecision && activeDecision.outcome === 'pending' ? (
            <section className="noo-decision-calib-card" aria-label="待回访校准">
              <div className="noo-decision-calib-kicker">
                <IconClock size={13} />
                <span>
                  {activeIsDue
                    ? `到期回访 (${dueList.length})`
                    : `提前回访 (${pendingList.length} 项待回访)`}
                </span>
              </div>
              <div className="noo-decision-calib-title">{activeDecision.title}</div>
              <div className="noo-decision-calib-meta">
                记录于 {activeDecision.decided_at.slice(0, 10)} · 回访日{' '}
                {activeDecision.review_due_at.slice(0, 10)}
                {activeDecision.linked_principle_titles && activeDecision.linked_principle_titles.length > 0
                  ? ` · 关联原则：${activeDecision.linked_principle_titles.join('、')}`
                  : ''}
              </div>
              {activeDecision.verdict && (
                <div className="noo-decision-detail-verdict">{activeDecision.verdict}</div>
              )}

              <div className="noo-calib-pills" role="radiogroup" aria-label="结果评估">
                {(
                  [
                    { id: 'accurate', label: '✓ 判断准确', cls: 'is-teal' },
                    { id: 'partial', label: '部分偏差', cls: 'is-mustard' },
                    { id: 'regret', label: '事后反悔', cls: 'is-orange' },
                  ] as const
                ).map((opt) => (
                  <button
                    key={opt.id}
                    type="button"
                    role="radio"
                    aria-checked={selectedOutcome === opt.id}
                    className={`noo-calib-pill ${opt.cls}${selectedOutcome === opt.id ? ' is-selected' : ''}`}
                    onClick={() => setSelectedOutcome(opt.id)}
                  >
                    {opt.label}
                  </button>
                ))}
              </div>

              <input
                type="text"
                className="noo-input noo-calib-lesson"
                aria-label="复盘结果或心得"
                placeholder={blueprint.decisionLessonPlaceholder}
                value={lesson}
                onChange={(e) => setLesson(e.target.value)}
              />

              <button
                type="button"
                className="noo-btn noo-btn-primary noo-calib-submit"
                disabled={calibrating}
                onClick={() => {
                  onCalibrate(activeDecision.id, selectedOutcome, lesson)
                  setLesson('')
                }}
              >
                <IconCheck size={14} />
                {calibrating ? '保存中…' : '保存回访结果'}
              </button>
            </section>
          ) : activeDecision ? (
            <section className="noo-decision-calib-card is-inspected" aria-label="历史决策详情">
              <div className="noo-card-head-row" style={{ marginBottom: 4 }}>
                <span className={`noo-badge ${(OUTCOME_LABEL[activeDecision.outcome] || OUTCOME_LABEL.pending).cls}`}>
                  {(OUTCOME_LABEL[activeDecision.outcome] || OUTCOME_LABEL.pending).label}
                </span>
                {pendingList.length > 0 && (
                  <button
                    type="button"
                    className="noo-link-btn"
                    onClick={() => setSelectedDecisionId(pendingList[0].id)}
                  >
                    回到待回访 ({pendingList.length})
                  </button>
                )}
              </div>
              <div className="noo-decision-calib-title">{activeDecision.title}</div>
              <div className="noo-decision-calib-meta">
                决策于 {activeDecision.decided_at.slice(0, 10)}
                {activeDecision.calibrated_at ? ` · 回访于 ${activeDecision.calibrated_at.slice(0, 10)}` : ''}
              </div>
              {activeDecision.verdict && (
                <div className="noo-decision-detail-verdict">
                  <strong>当时结论：</strong>
                  {activeDecision.verdict}
                </div>
              )}
              {activeDecision.lesson && (
                <div className="noo-decision-detail-lesson">
                  <strong>回访复盘：</strong>
                  {activeDecision.lesson}
                </div>
              )}
              {activeDecision.ready_script && (
                <div className="noo-decision-detail-meta">
                  <strong>记录方案：</strong>
                  {activeDecision.ready_script}
                </div>
              )}
              {((activeDecision.linked_principle_titles && activeDecision.linked_principle_titles.length > 0) ||
                (activeDecision.linked_entity_names && activeDecision.linked_entity_names.length > 0)) && (
                <div style={{ display: 'flex', flexWrap: 'wrap', gap: 5, marginTop: 4 }}>
                  {activeDecision.linked_principle_titles?.map((pt) => (
                    <span key={pt} className="noo-mini-tag">原则：{pt}</span>
                  ))}
                  {activeDecision.linked_entity_names?.map((en) => (
                    <span key={en} className="noo-mini-tag">关联：{en}</span>
                  ))}
                </div>
              )}
            </section>
          ) : (
            <section className="noo-decision-empty-box">
              <IconScale size={18} />
              <span>暂无待回访决策。可在「多视角推演」存档，或点击上方新增记录。</span>
            </section>
          )}

          {/* Principle Confidence Trend */}
          <section className="noo-evolution-card" aria-label="原则权重变化">
            <div className="noo-evolution-title">原则权重变化</div>
            {chartSeries.length > 0 ? (
              <>
                <svg viewBox="0 0 320 120" className="noo-evolution-svg" role="img" aria-label="原则权重变化趋势图">
                  {[1.0, 0.9, 0.8, 0.7].map((val, idx) => {
                    const y = 16 + idx * 28
                    return (
                      <g key={val}>
                        <line x1="36" y1={y} x2="226" y2={y} className="noo-chart-grid" />
                        <text x="30" y={y + 3.5} textAnchor="end" className="noo-chart-axis">
                          {val.toFixed(2)}
                        </text>
                      </g>
                    )
                  })}
                  {chartSeries.map((ser, sIdx) => {
                    const color = sIdx === 0 ? 'var(--noo-orange)' : 'var(--noo-cobalt)'
                    const pts = ser.points.length >= 2
                      ? ser.points
                      : [
                          { timestamp: '', confidence: ser.initial_confidence },
                          { timestamp: '', confidence: ser.current_confidence },
                        ]
                    const coords = pts.map((pt, i) => {
                      const x = 44 + (i / Math.max(1, pts.length - 1)) * 176
                      const clamped = Math.min(1.0, Math.max(0.7, pt.confidence))
                      const y = 16 + ((1.0 - clamped) / 0.3) * 84
                      return { x, y, conf: pt.confidence }
                    })
                    const d = coords.map((c, i) => `${i === 0 ? 'M' : 'L'} ${c.x.toFixed(1)} ${c.y.toFixed(1)}`).join(' ')
                    const first = coords[0]
                    const last = coords[coords.length - 1]
                    const deltaStr = ser.delta > 0 ? ` (+${ser.delta.toFixed(2)})` : ser.delta < 0 ? ` (${ser.delta.toFixed(2)})` : ''
                    const labelOffsetY = sIdx === 0 ? -6 : 13
                    const endOffsetY = sIdx === 0 ? 3 : 15
                    return (
                      <g key={ser.principle_id}>
                        <path d={d} fill="none" stroke={color} strokeWidth="2.2" strokeLinecap="round" strokeLinejoin="round" />
                        {coords.map((c, i) => (
                          <circle key={i} cx={c.x} cy={c.y} r="3.4" fill={color} />
                        ))}
                        <text x={first.x} y={first.y + labelOffsetY} className="noo-chart-val" fill={color}>
                          {first.conf.toFixed(2)}
                        </text>
                        <text x={last.x + 6} y={last.y + endOffsetY} className="noo-chart-val" fill={color}>
                          {last.conf.toFixed(2)}
                          {deltaStr}
                        </text>
                      </g>
                    )
                  })}
                </svg>
                <div className="noo-evolution-legend">
                  {chartSeries.map((ser, sIdx) => (
                    <span key={ser.principle_id} className="noo-legend-item">
                      <span
                        className="noo-legend-dot"
                        style={{ background: sIdx === 0 ? 'var(--noo-orange)' : 'var(--noo-cobalt)' }}
                      />
                      {ser.title.slice(0, 14)}
                    </span>
                  ))}
                </div>
              </>
            ) : (
              <div className="noo-muted-sm">完成首次回访后，将展示核心原则的权重变化曲线。</div>
            )}
          </section>
        </div>

        {/* Clickable Decision History */}
        <section className="noo-chronicle-mini" aria-label="决策记录">
          <div className="noo-evolution-title">
            决策记录 ({allItems.length})
          </div>
          {visibleHistory.length === 0 ? (
            <div className="noo-muted-sm">暂无决策记录。点击「记录新决策」记下第一条待验证判断。</div>
          ) : (
            <div className="noo-decision-list">
              {visibleHistory.map((d) => {
                const badge = OUTCOME_LABEL[d.outcome] || OUTCOME_LABEL.pending
                const isSelected = activeDecision?.id === d.id
                const isDeepFocused = focusedDecisionId === d.id
                return (
                  <button
                    key={d.id}
                    type="button"
                    className={`noo-decision-row is-clickable${isSelected ? ' is-selected' : ''}${isDeepFocused ? ' is-deeplink-focus' : ''}`}
                    aria-pressed={isSelected}
                    onClick={() => {
                      setSelectedDecisionId(d.id)
                      setLesson(d.lesson || '')
                    }}
                  >
                    <div className="noo-decision-date">{d.decided_at.slice(5, 10)}</div>
                    <div className="noo-decision-info">
                      <div className="noo-decision-row-title">{d.title}</div>
                      {d.linked_principle_titles && d.linked_principle_titles[0] && (
                        <div className="noo-decision-row-sub">原则：{d.linked_principle_titles[0]}</div>
                      )}
                      {d.outcome !== 'pending' && d.lesson && (
                        <div className="noo-decision-row-sub">复盘：{d.lesson}</div>
                      )}
                    </div>
                    <span className={`noo-badge ${badge.cls}`}>{badge.label}</span>
                  </button>
                )
              })}
            </div>
          )}
        </section>
      </div>
    </>
  )

  if (variant === 'panel') {
    return (
      <section className="noo-card noo-decision-panel" aria-label="决策回访工作区">
        {content}
      </section>
    )
  }

  return (
    <aside className="noo-decision-drawer" aria-label="决策回访">
      {content}
    </aside>
  )
}
