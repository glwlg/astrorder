import { useEffect, useId, useState } from 'react'
import { Alert, Button, SegmentedControl, Select } from '@mantine/core'
import { IconRefresh } from '@tabler/icons-react'
import { useInRouterContext, useNavigate } from 'react-router-dom'
import { api, type DirectUsageSessionRow, type OcxUsageResponse, type UsageServerOption } from '../../api/client'
import { resolveSessionDisplayTitle } from '../../components/sessionRailModel'
import { useAstrorderStore } from '../../state/store'
import { formatTokens, getModelColor } from './usageFormat'
import './analytics.css'

type DirectRange = 'today' | '7d' | '30d' | 'all'
type DirectSurface = 'all' | 'antigravity' | 'codex' | 'grok' | 'hermes' | 'claude'

const rangeOptions: Array<{ label: string; value: DirectRange }> = [
  { label: '今日', value: 'today' },
  { label: '近 7 天', value: '7d' },
  { label: '近 30 天', value: '30d' },
  { label: '全部', value: 'all' },
]

const surfaceOptions: Array<{ label: string; value: DirectSurface }> = [
  { label: '全部', value: 'all' },
  { label: 'Antigravity', value: 'antigravity' },
  { label: 'Codex', value: 'codex' },
  { label: 'Grok', value: 'grok' },
  { label: 'Hermes', value: 'hermes' },
]

const zhInt = new Intl.NumberFormat('zh-CN')

function RingGauge({ ratio, color = 'var(--an-gold-bright)' }: { ratio: number; color?: string }) {
  const clamped = Math.max(0, Math.min(1, Number.isFinite(ratio) ? ratio : 0))
  const r = 15
  const c = 2 * Math.PI * r
  return (
    <svg className="analytics-ring" width="38" height="38" viewBox="0 0 38 38" aria-hidden="true">
      <circle cx="19" cy="19" r={r} fill="none" stroke="var(--an-track)" strokeWidth="3.5" />
      <circle
        cx="19"
        cy="19"
        r={r}
        fill="none"
        stroke={color}
        strokeWidth="3.5"
        strokeLinecap="round"
        strokeDasharray={`${c * clamped} ${c}`}
        transform="rotate(-90 19 19)"
      />
    </svg>
  )
}

function DailyTrendChart({
  days,
  totalTokens,
  inputTokens,
  cacheReadTokens,
  outputTokens,
}: {
  days: Array<{ date: string; requests: number; totalTokens: number }>
  totalTokens: number
  inputTokens: number
  cacheReadTokens: number
  outputTokens: number
}) {
  if (days.length === 1) {
    const day = days[0]
    const denom = Math.max(1, inputTokens + cacheReadTokens + outputTokens)
    const cachePct = (cacheReadTokens / denom) * 100
    const inputPct = (inputTokens / denom) * 100
    const outputPct = (outputTokens / denom) * 100
    return (
      <div className="analytics-trend-single">
        <div className="analytics-trend-single-row">
          <span className="analytics-date-pill">{day.date}</span>
          <div className="analytics-single-track" aria-hidden="true">
            {cachePct > 0 && <div className="analytics-comp-seg--cache" style={{ width: `${cachePct}%` }} />}
            {inputPct > 0 && <div className="analytics-comp-seg--input" style={{ width: `${inputPct}%` }} />}
            {outputPct > 0 && <div className="analytics-comp-seg--output" style={{ width: `${outputPct}%` }} />}
          </div>
          <span className="analytics-mono" style={{ fontSize: 13, fontWeight: 700 }}>
            {formatTokens(day.totalTokens)} · {zhInt.format(day.requests)} 步
          </span>
        </div>
        <div className="analytics-legend">
          <span className="analytics-legend-item">
            <span className="analytics-legend-swatch analytics-comp-seg--cache" />
            缓存读取 {formatTokens(cacheReadTokens)} ({totalTokens > 0 ? `${cachePct.toFixed(1)}%` : '0%'})
          </span>
          <span className="analytics-legend-item">
            <span className="analytics-legend-swatch analytics-comp-seg--input" />
            未缓存输入 {formatTokens(inputTokens)} ({totalTokens > 0 ? `${inputPct.toFixed(1)}%` : '0%'})
          </span>
          <span className="analytics-legend-item">
            <span className="analytics-legend-swatch analytics-comp-seg--output" />
            输出 {formatTokens(outputTokens)} ({totalTokens > 0 ? `${outputPct.toFixed(1)}%` : '0%'})
          </span>
        </div>
      </div>
    )
  }

  const maxTokens = Math.max(1, ...days.map((d) => Number(d.totalTokens || 0)))
  const W = 760
  const H = 184
  const padL = 62
  const padR = 12
  const padT = 16
  const padB = 28
  const plotW = W - padL - padR
  const plotH = H - padT - padB
  const step = plotW / days.length
  const barW = Math.max(8, Math.min(34, step * 0.56))
  const labelStride = Math.max(1, Math.ceil(days.length / 8))

  return (
    <div className="analytics-chart-wrap">
      <svg className="analytics-chart-svg" viewBox={`0 0 ${W} ${H}`} role="img" aria-label="每日消耗趋势柱状图">
        {[0, 0.5, 1].map((tick) => {
          const y = padT + plotH * (1 - tick)
          return (
            <g key={tick}>
              <line x1={padL} y1={y} x2={W - padR} y2={y} className="analytics-chart-grid" />
              <text x={padL - 8} y={y + 4} textAnchor="end" className="analytics-chart-axis-text">
                {tick === 0 ? '0' : formatTokens(Math.round(maxTokens * tick))}
              </text>
            </g>
          )
        })}
        {days.map((day, idx) => {
          const val = Number(day.totalTokens || 0)
          const h = Math.max(val > 0 ? 3 : 0, (val / maxTokens) * plotH)
          const x = padL + idx * step + (step - barW) / 2
          const y = padT + plotH - h
          const isPeak = val === maxTokens && val > 0
          const showLabel = idx === 0 || idx === days.length - 1 || idx % labelStride === 0
          return (
            <g key={day.date}>
              <rect
                x={x}
                y={y}
                width={barW}
                height={h}
                rx={3}
                className={`analytics-chart-bar${isPeak ? ' analytics-chart-bar--peak' : ''}`}
              >
                <title>{`${day.date} · ${formatTokens(val)} · ${zhInt.format(day.requests)} 步`}</title>
              </rect>
              {showLabel && (
                <text x={x + barW / 2} y={H - 8} textAnchor="middle" className="analytics-chart-axis-text">
                  {day.date.slice(5)}
                </text>
              )}
            </g>
          )
        })}
      </svg>
    </div>
  )
}

function SessionNavTrigger({ row, title }: { row: DirectUsageSessionRow; title: string }) {
  const navigate = useNavigate()
  return (
    <button
      type="button"
      className="analytics-session-link"
      onClick={() => navigate(`/chat/${encodeURIComponent(row.sessionId)}?agent_id=${encodeURIComponent(row.agentId)}`)}
      title={`${title}${row.workspace ? ` · ${row.workspace}` : ''}`}
    >
      <span className="analytics-session-title">{title}</span>
      {row.workspace && <span className="analytics-session-sub">{row.workspace}</span>}
    </button>
  )
}

export function DirectTokenUsageView() {
  const sessionsByKey = useAstrorderStore((state) => state.sessions)
  const [range, setRange] = useState<DirectRange>('7d')
  const [surface, setSurface] = useState<DirectSurface>('all')
  const [connectionId, setConnectionId] = useState<string>('all')
  const [knownServers, setKnownServers] = useState<UsageServerOption[]>([])
  const [revision, setRevision] = useState(0)
  const [data, setData] = useState<OcxUsageResponse | null>(null)
  const [loading, setLoading] = useState(true)
  const [error, setError] = useState('')
  const inRouter = useInRouterContext()
  const sessionsHeadingId = useId()

  useEffect(() => {
    let active = true
    api.getAnalyticsUsage({
      range,
      surface,
      source: 'sessions',
      ...(connectionId !== 'all' ? { connection_id: connectionId } : {}),
    })
      .then((result) => {
        if (!active) return
        setData(result)
        if (Array.isArray(result.servers)) {
          setKnownServers(result.servers)
        }
      })
      .catch((cause: unknown) => {
        if (active) setError(cause instanceof Error ? cause.message : '读取会话 Token 统计失败')
      })
      .finally(() => {
        if (active) setLoading(false)
      })
    return () => {
      active = false
    }
  }, [range, surface, connectionId, revision])

  const summary = data?.summary || {}
  const totalTokens = Number(summary.totalTokens || 0)
  const inputTokens = Number(summary.inputTokens || 0)
  const outputTokens = Number(summary.outputTokens || 0)
  const cacheReadTokens = Number(summary.cacheReadInputTokens || summary.cachedInputTokens || 0)
  const reasoningTokens = Number(summary.reasoningOutputTokens || 0)
  const requests = Number(summary.requests || 0)
  const cacheHitRatio = Number(summary.cacheHitRate || 0)
  const cacheHitRate = cacheHitRatio * 100
  const activeSessions = Number(summary.activeSessions || 0)
  const activeAgents = Number(summary.activeAgents || 0)
  const days = data?.days || []
  const models = data?.models || []
  const directAgents = data?.directAgents || []
  const directSessions = data?.directSessions || []
  const activeServers = summary.activeServers !== undefined
    ? Number(summary.activeServers || 0)
    : new Set(directAgents.map((a) => a.connectionId).filter(Boolean)).size
  const selectedServerName = knownServers.find((s) => s.id === connectionId)?.name
    || directAgents.find((a) => a.connectionId === connectionId)?.connectionName
    || connectionId
  const serverOptions = [
    { label: '全部服务器', value: 'all' },
    ...knownServers.map((s) => ({ label: s.name, value: s.id })),
  ]
  const maxSessionTokens = Math.max(1, ...directSessions.map((s) => Number(s.totalTokens || 0)))
  const compDenom = Math.max(1, inputTokens + cacheReadTokens + outputTokens)
  const avgPerStep = requests > 0 ? Math.round(totalTokens / requests) : 0

  const handleSelectServer = (next: string) => {
    if (!next || next === connectionId) return
    setLoading(true)
    setError('')
    setConnectionId(next)
  }

  return (
    <div className="analytics-scroll">
      <div className="analytics-content">
        <div className="analytics-header">
          <div>
            <h2 className="analytics-title">会话 Token 统计</h2>
            <p className="analytics-subtitle">
              汇总本机与各 SSH 服务器的 Agent 会话 Token 消耗（含原生步骤级统计），支持查看全部服务器总和或按单台服务器筛选。
            </p>
          </div>
          <Button
            size="xs"
            variant="default"
            className="analytics-refresh-btn"
            leftSection={<IconRefresh size={14} />}
            onClick={() => {
              setLoading(true)
              setError('')
              setRevision((v) => v + 1)
            }}
            loading={loading}
          >
            刷新
          </Button>
        </div>

        <div className="analytics-filters">
          <div className="analytics-filter-group">
            <span className="analytics-filter-label">时间</span>
            <SegmentedControl
              size="xs"
              value={range}
              onChange={(val) => {
                setLoading(true)
                setError('')
                setRange(val as DirectRange)
              }}
              data={rangeOptions}
              aria-label="统计时间范围"
            />
          </div>
          {knownServers.length > 0 && (
            <div className="analytics-filter-group">
              <span className="analytics-filter-label">服务器</span>
              {serverOptions.length <= 5 ? (
                <SegmentedControl
                  size="xs"
                  value={connectionId}
                  onChange={handleSelectServer}
                  data={serverOptions}
                  aria-label="服务器筛选"
                />
              ) : (
                <Select
                  size="xs"
                  w={180}
                  value={connectionId}
                  onChange={(val) => {
                    if (val) handleSelectServer(val)
                  }}
                  data={serverOptions}
                  allowDeselect={false}
                  searchable
                  aria-label="服务器筛选"
                  comboboxProps={{ withinPortal: true }}
                />
              )}
            </div>
          )}
          <div className="analytics-filter-group">
            <span className="analytics-filter-label">Agent</span>
            <SegmentedControl
              size="xs"
              value={surface}
              onChange={(val) => {
                setLoading(true)
                setError('')
                setSurface(val as DirectSurface)
              }}
              data={surfaceOptions}
              aria-label="Agent 类型"
            />
          </div>
        </div>

        {data?.daemonUpgradeRequired && (
          <Alert color="yellow" variant="light">
            当前运行的小内核尚未支持原生会话聚合查询，请在系统托盘点击“小内核 → 更新小内核”以加载完整的 Antigravity 步骤级历史统计。
          </Alert>
        )}

        {loading ? (
          <div role="status" className="analytics-loading">正在读取会话 Token 统计…</div>
        ) : error ? (
          <Alert color="red" variant="light">{error}</Alert>
        ) : data && (
          <>
            <div className="analytics-kpi-ledger">
              <div className="analytics-kpi-cell analytics-kpi-cell--hero">
                <div>
                  <div className="analytics-kpi-label">总消耗 Token</div>
                  <div className="analytics-kpi-value">{formatTokens(totalTokens)}</div>
                </div>
                <div style={{ display: 'flex', flexDirection: 'column', gap: 6 }}>
                  <div className="analytics-comp-bar" aria-hidden="true">
                    {cacheReadTokens > 0 && (
                      <div className="analytics-comp-seg--cache" style={{ width: `${(cacheReadTokens / compDenom) * 100}%` }} />
                    )}
                    {inputTokens > 0 && (
                      <div className="analytics-comp-seg--input" style={{ width: `${(inputTokens / compDenom) * 100}%` }} />
                    )}
                    {outputTokens > 0 && (
                      <div className="analytics-comp-seg--output" style={{ width: `${(outputTokens / compDenom) * 100}%` }} />
                    )}
                  </div>
                  <div className="analytics-kpi-sub">
                    未缓存输入 {formatTokens(inputTokens)} · 输出 {formatTokens(outputTokens)}
                  </div>
                </div>
              </div>

              <div className="analytics-kpi-cell">
                <div className="analytics-kpi-top">
                  <div>
                    <div className="analytics-kpi-label">缓存命中率</div>
                    <div className={`analytics-kpi-value${cacheHitRate >= 50 ? ' analytics-kpi-value--gold' : ''}`}>
                      {totalTokens > 0 ? `${cacheHitRate.toFixed(1)}%` : '—'}
                    </div>
                  </div>
                  <RingGauge ratio={totalTokens > 0 ? cacheHitRatio : 0} />
                </div>
                <div className="analytics-kpi-sub">缓存读取 {formatTokens(cacheReadTokens)}</div>
              </div>

              <div className="analytics-kpi-cell">
                <div>
                  <div className="analytics-kpi-label">推理步数 / 请求</div>
                  <div className="analytics-kpi-value">{zhInt.format(requests)}</div>
                </div>
                <div className="analytics-kpi-sub">
                  {reasoningTokens > 0
                    ? `含思考 ${formatTokens(reasoningTokens)}${avgPerStep > 0 ? ` · 均 ${formatTokens(avgPerStep)}/步` : ''}`
                    : avgPerStep > 0 ? `平均每步 ${formatTokens(avgPerStep)}` : '原生步骤精确计量'}
                </div>
              </div>

              <div className="analytics-kpi-cell">
                <div>
                  <div className="analytics-kpi-label">活跃会话</div>
                  <div className="analytics-kpi-value">{zhInt.format(activeSessions)}</div>
                </div>
                <div className="analytics-kpi-sub">
                  {connectionId === 'all'
                    ? (activeServers > 0
                        ? `${zhInt.format(activeServers)} 台服务器 · ${zhInt.format(activeAgents)} 个 Agent`
                        : `${zhInt.format(activeAgents)} 个 Agent 节点`)
                    : `${selectedServerName} · ${zhInt.format(activeAgents)} 个 Agent`}
                </div>
              </div>
            </div>

            {totalTokens === 0 && requests === 0 ? (
              <div className="analytics-empty">所选时间与筛选范围内暂无会话 Token 消耗</div>
            ) : (
              <>
                {days.length > 0 && (
                  <section className="analytics-panel">
                    <div className="analytics-panel-head">
                      <h3 className="analytics-panel-title">每日消耗趋势</h3>
                      <span className="analytics-panel-meta">共 {days.length} 天有活跃记录</span>
                    </div>
                    <DailyTrendChart
                      days={days}
                      totalTokens={totalTokens}
                      inputTokens={inputTokens}
                      cacheReadTokens={cacheReadTokens}
                      outputTokens={outputTokens}
                    />
                  </section>
                )}

                <div className="analytics-grid-2">
                  <section className="analytics-panel">
                    <div className="analytics-panel-head">
                      <h3 className="analytics-panel-title">模型消耗分布</h3>
                      <span className="analytics-panel-meta">{models.length} 个模型</span>
                    </div>
                    <div className="analytics-dist-list">
                      {models.map((m, idx) => {
                        const share = Math.max(0, Math.min(100, Number(m.shareRatio || 0) * 100))
                        const dotColor = getModelColor(m.model, m.provider)
                        return (
                          <div className="analytics-dist-item" key={`${m.provider}:${m.model}`}>
                            <div className="analytics-dist-row">
                              <div className="analytics-dist-left">
                                <span className="analytics-dot" style={{ background: dotColor }} aria-hidden="true" />
                                <span className="analytics-dist-name">{m.model}</span>
                                {m.provider && <span className="analytics-pill">{m.provider}</span>}
                              </div>
                              <div className="analytics-dist-val">
                                <strong>{formatTokens(m.totalTokens)}</strong>
                                <span className="analytics-dist-pct">{share.toFixed(1)}%</span>
                              </div>
                            </div>
                            <div className="analytics-bar-track" aria-hidden="true">
                              <div
                                className="analytics-bar-fill"
                                style={{ width: `${share}%`, background: idx === 0 ? 'var(--an-gold-bright)' : dotColor }}
                              />
                            </div>
                            <div className="analytics-dist-meta">
                              {zhInt.format(m.requests)} 步 · 输入 {formatTokens(m.inputTokens)} · 缓存 {formatTokens(m.cacheReadInputTokens)} · 输出 {formatTokens(m.outputTokens)}
                            </div>
                          </div>
                        )
                      })}
                    </div>
                  </section>

                  <section className="analytics-panel">
                    <div className="analytics-panel-head">
                      <h3 className="analytics-panel-title">服务器 / Agent 分布</h3>
                      <span className="analytics-panel-meta">{directAgents.length} 个节点</span>
                    </div>
                    <div className="analytics-dist-list">
                      {directAgents.map((ag, idx) => {
                        const share = Math.max(0, Math.min(100, Number(ag.shareRatio || 0) * 100))
                        const isFilteredServer = connectionId === ag.connectionId
                        return (
                          <div className="analytics-dist-item" key={ag.agentId}>
                            <div className="analytics-dist-row">
                              <div className="analytics-dist-left">
                                <span className="analytics-dist-name">{ag.name}</span>
                                {ag.connectionId ? (
                                  <button
                                    type="button"
                                    className="analytics-server-chip"
                                    aria-pressed={isFilteredServer}
                                    onClick={() => handleSelectServer(isFilteredServer ? 'all' : ag.connectionId)}
                                    title={isFilteredServer ? '点击恢复查看全部服务器总和' : `仅查看 ${ag.connectionName} 的会话统计`}
                                  >
                                    {ag.connectionName}
                                  </button>
                                ) : (
                                  <span className="analytics-pill">{ag.connectionName}</span>
                                )}
                              </div>
                              <div className="analytics-dist-val">
                                <strong>{formatTokens(ag.totalTokens)}</strong>
                                <span className="analytics-dist-pct">{share.toFixed(1)}%</span>
                              </div>
                            </div>
                            <div className="analytics-bar-track" aria-hidden="true">
                              <div
                                className="analytics-bar-fill"
                                style={{ width: `${share}%`, background: idx === 0 ? 'var(--an-ink)' : 'var(--an-gold-bright)' }}
                              />
                            </div>
                            <div className="analytics-dist-meta">
                              {zhInt.format(ag.sessions)} 个会话 · {zhInt.format(ag.requests)} 步 · 缓存命中 {(Number(ag.cacheHitRate || 0) * 100).toFixed(1)}%
                            </div>
                          </div>
                        )
                      })}
                    </div>
                  </section>
                </div>

                {directSessions.length > 0 && (
                  <section className="analytics-panel">
                    <div className="analytics-panel-head">
                      <h3 className="analytics-panel-title" id={sessionsHeadingId}>会话消耗排行</h3>
                      <span className="analytics-panel-meta">前 {directSessions.length} 个高消耗会话</span>
                    </div>
                    <div
                      tabIndex={0}
                      role="region"
                      aria-labelledby={sessionsHeadingId}
                      className="analytics-table-wrap"
                    >
                      <table className="analytics-table">
                        <thead>
                          <tr>
                            <th scope="col">会话</th>
                            <th scope="col">服务器 / Agent</th>
                            <th scope="col">模型</th>
                            <th scope="col" className="analytics-num">步数</th>
                            <th scope="col" className="analytics-num">输入 / 缓存 / 输出</th>
                            <th scope="col" className="analytics-num">总消耗</th>
                          </tr>
                        </thead>
                        <tbody>
                          {directSessions.map((row, idx) => {
                            const sessionTitle = resolveSessionDisplayTitle(sessionsByKey, row.agentId, row.sessionId, {
                              title: row.title,
                              workspace: row.workspace,
                            })
                            const barPct = Math.max(3, (Number(row.totalTokens || 0) / maxSessionTokens) * 100)
                            return (
                              <tr key={`${row.agentId}:${row.sessionId}`}>
                                <th scope="row">
                                  <div className="analytics-session-cell">
                                    <span className={`analytics-rank${idx < 3 ? ' analytics-rank--top' : ''}`}>
                                      {String(idx + 1).padStart(2, '0')}
                                    </span>
                                    {inRouter ? (
                                      <SessionNavTrigger row={row} title={sessionTitle} />
                                    ) : (
                                      <div style={{ minWidth: 0 }}>
                                        <span className="analytics-session-title">{sessionTitle}</span>
                                        {row.workspace && <span className="analytics-session-sub">{row.workspace}</span>}
                                      </div>
                                    )}
                                  </div>
                                </th>
                                <td>
                                  <div className="analytics-dist-left">
                                    <span style={{ fontSize: 12.5, fontWeight: 500, color: 'var(--an-ink)' }}>{row.agentName}</span>
                                    <span className="analytics-pill">{row.connectionName}</span>
                                  </div>
                                </td>
                                <td>
                                  <span className="analytics-pill analytics-mono">{row.model || '—'}</span>
                                </td>
                                <td className="analytics-num analytics-mono">{zhInt.format(row.requests)}</td>
                                <td className="analytics-num analytics-mono" style={{ fontSize: 12, color: 'var(--an-muted)' }}>
                                  {formatTokens(row.inputTokens)} / {formatTokens(row.cacheReadInputTokens)} / {formatTokens(row.outputTokens)}
                                </td>
                                <td className="analytics-num">
                                  <div className="analytics-total-cell">
                                    <strong>{formatTokens(row.totalTokens)}</strong>
                                    <div className="analytics-mini-bar" aria-hidden="true">
                                      <div className="analytics-mini-bar-fill" style={{ width: `${barPct}%` }} />
                                    </div>
                                  </div>
                                </td>
                              </tr>
                            )
                          })}
                        </tbody>
                      </table>
                    </div>
                  </section>
                )}
              </>
            )}
          </>
        )}
      </div>
    </div>
  )
}
