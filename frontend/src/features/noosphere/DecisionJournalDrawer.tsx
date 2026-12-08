import {
  IconCheck,
  IconClock,
  IconPlus,
  IconScale,
  IconX,
} from '@tabler/icons-react'
import { useState } from 'react'
import type {
  NoosphereDecisionRecord,
  NoosphereDecisionsResponse,
} from '../../api/client'

interface DecisionJournalDrawerProps {
  data?: NoosphereDecisionsResponse
  calibrating?: boolean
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
  onCalibrate,
  onOpenNewDecision,
  onClose,
}: DecisionJournalDrawerProps) {
  const dueList = data?.due || []
  const allItems = data?.items || []
  const stats = data?.stats
  const evolution = stats?.evolution || []

  // Allow calibrating either a due decision or any pending decision
  const pendingFirst: NoosphereDecisionRecord | undefined =
    dueList[0] || allItems.find((d) => d.outcome === 'pending')

  const [selectedOutcome, setSelectedOutcome] = useState<'accurate' | 'partial' | 'regret'>('accurate')
  const [lesson, setLesson] = useState('')

  const chartSeries = evolution.slice(0, 2)

  return (
    <aside className="noo-decision-drawer" aria-label="决策回访">
      <div className="noo-decision-drawer-head">
        <div style={{ minWidth: 0, flex: 1 }}>
          <h3 className="noo-decision-drawer-title">决策回访</h3>
          <div className="noo-decision-drawer-sub">
            {stats?.has_real_calibration
              ? `已回访 ${stats.calibrated_count} 项 · 吻合度 ${Math.round(stats.accuracy_rate)}%`
              : `共记录 ${stats?.total_decisions || 0} 项决策 · 回访后自动更新原则权重`}
          </div>
        </div>
        <div style={{ display: 'flex', gap: 6, flex: 'none' }}>
          <button
            type="button"
            className="noo-icon-btn"
            title="新增决策记录"
            aria-label="记录新决策"
            onClick={onOpenNewDecision}
          >
            <IconPlus size={15} />
          </button>
          {onClose && (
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

      <div className="noo-decision-drawer-body">
        {/* Top Highlight Card: Due or Next Pending Decision Calibration */}
        {pendingFirst ? (
          <section className="noo-decision-calib-card" aria-label="待回访校准">
            <div className="noo-decision-calib-kicker">
              <IconClock size={13} />
              <span>
                {dueList.length > 0
                  ? `待回访 (${dueList.length})`
                  : '提前回访'}
              </span>
            </div>
            <div className="noo-decision-calib-title">{pendingFirst.title}</div>
            <div className="noo-decision-calib-meta">
              记录于 {pendingFirst.decided_at.slice(0, 10)} · 回访日{' '}
              {pendingFirst.review_due_at.slice(0, 10)}
              {pendingFirst.linked_principle_titles && pendingFirst.linked_principle_titles.length > 0
                ? ` · 关联原则：${pendingFirst.linked_principle_titles[0]}`
                : ''}
            </div>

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
              placeholder="一句验收结果或教训（如：顺利通过抽检，零返工）…"
              value={lesson}
              onChange={(e) => setLesson(e.target.value)}
            />

            <button
              type="button"
              className="noo-btn noo-btn-primary noo-calib-submit"
              disabled={calibrating}
              onClick={() => {
                onCalibrate(pendingFirst.id, selectedOutcome, lesson)
                setLesson('')
              }}
            >
              <IconCheck size={14} />
              {calibrating ? '保存中…' : '保存回访结果'}
            </button>
          </section>
        ) : (
          <section className="noo-decision-empty-box">
            <IconScale size={18} />
            <span>暂无待回访决策。可在「推演」页记录，或点右上角 + 号新增。</span>
          </section>
        )}

        {/* Middle Card: Principle Confidence Trend */}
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

        {/* Bottom Section: Decision History */}
        <section className="noo-chronicle-mini" aria-label="决策记录">
          <div className="noo-evolution-title">决策记录</div>
          {allItems.length === 0 ? (
            <div className="noo-muted-sm">暂无决策记录。</div>
          ) : (
            <div className="noo-decision-list">
              {allItems.slice(0, 8).map((d) => {
                const badge = OUTCOME_LABEL[d.outcome] || OUTCOME_LABEL.pending
                return (
                  <div key={d.id} className="noo-decision-row">
                    <div className="noo-decision-date">{d.decided_at.slice(5, 10)}</div>
                    <div className="noo-decision-info">
                      <div className="noo-decision-row-title">{d.title}</div>
                      {d.linked_principle_titles && d.linked_principle_titles[0] && (
                        <div className="noo-decision-row-sub">原则：{d.linked_principle_titles[0]}</div>
                      )}
                    </div>
                    <span className={`noo-badge ${badge.cls}`}>{badge.label}</span>
                  </div>
                )
              })}
            </div>
          )}
        </section>
      </div>
    </aside>
  )
}
