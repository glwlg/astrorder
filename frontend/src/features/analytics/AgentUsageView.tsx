import { useEffect, useState } from 'react'
import { Alert, Button, SegmentedControl } from '@mantine/core'
import { IconRefresh } from '@tabler/icons-react'
import { api, type AgentUsageRange, type AgentUsageReport } from '../../api/client'
import './analytics.css'

const ranges: Array<{ label: string; value: AgentUsageRange }> = [
  { label: '近 24 小时', value: '24h' },
  { label: '近 7 天', value: '7d' },
  { label: '近 30 天', value: '30d' },
  { label: '全部', value: 'all' },
]
const number = new Intl.NumberFormat('zh-CN')
const dateTime = new Intl.DateTimeFormat('zh-CN', { month: '2-digit', day: '2-digit', hour: '2-digit', minute: '2-digit', second: '2-digit', hour12: false })

function agentLabel(agent: { agent_id: string; name: string }): string {
  if (!agent.agent_id) return '未识别'
  return agent.name || agent.agent_id
}

function SuccessRing({ ratio }: { ratio: number }) {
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
        stroke={clamped >= 0.9 ? 'var(--an-gold-bright)' : 'var(--an-ink)'}
        strokeWidth="3.5"
        strokeLinecap="round"
        strokeDasharray={`${c * clamped} ${c}`}
        transform="rotate(-90 19 19)"
      />
    </svg>
  )
}

export function AgentUsageView() {
  const [range, setRange] = useState<AgentUsageRange>('7d')
  const [revision, setRevision] = useState(0)
  const [data, setData] = useState<AgentUsageReport | null>(null)
  const [loading, setLoading] = useState(true)
  const [error, setError] = useState('')

  useEffect(() => {
    let active = true
    setLoading(true)
    setError('')
    api.getAgentUsage(range).then(result => {
      if (active) setData(result)
    }).catch((cause: unknown) => {
      if (active) setError(cause instanceof Error ? cause.message : '读取使用统计失败')
    }).finally(() => { if (active) setLoading(false) })
    return () => { active = false }
  }, [range, revision])

  const calls = data?.summary.calls || 0
  const succeeded = data?.summary.succeeded || 0
  const failed = data?.summary.failed || 0
  const successRatio = calls > 0 ? succeeded / calls : 0
  const maxAgentCalls = Math.max(1, ...(data?.agents || []).map(a => a.calls))
  const maxCapCalls = Math.max(1, ...(data?.capabilities || []).map(c => c.calls))

  return (
    <div className="analytics-scroll">
      <div className="analytics-content">
        <div className="analytics-header">
          <div>
            <h2 className="analytics-title">星序 CLI 使用统计</h2>
            <p className="analytics-subtitle">
              统计 CLI 和其他非浏览器 Agent API 调用，启用后开始记录。未识别身份的调用单独列出。
            </p>
          </div>
          <Button
            size="xs"
            variant="default"
            className="analytics-refresh-btn"
            leftSection={<IconRefresh size={14} />}
            onClick={() => setRevision(value => value + 1)}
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
              onChange={value => setRange(value as AgentUsageRange)}
              data={ranges}
              aria-label="统计时间范围"
            />
          </div>
        </div>

        {loading ? (
          <div role="status" className="analytics-loading">正在读取使用统计…</div>
        ) : error ? (
          <Alert color="red" variant="light">{error}</Alert>
        ) : data && (
          <>
            <div className="analytics-kpi-ledger">
              <div className="analytics-kpi-cell analytics-kpi-cell--hero">
                <div>
                  <div className="analytics-kpi-label">调用次数</div>
                  <div className="analytics-kpi-value">{number.format(calls)}</div>
                </div>
                <div className="analytics-kpi-sub">成功 {number.format(succeeded)} 次</div>
              </div>

              <div className="analytics-kpi-cell">
                <div className="analytics-kpi-top">
                  <div>
                    <div className="analytics-kpi-label">请求成功率</div>
                    <div className={`analytics-kpi-value${calls > 0 && successRatio >= 0.9 ? ' analytics-kpi-value--gold' : ''}`}>
                      {calls ? `${(successRatio * 100).toFixed(1)}%` : '—'}
                    </div>
                  </div>
                  <SuccessRing ratio={successRatio} />
                </div>
                <div className="analytics-kpi-sub">{calls ? `${number.format(succeeded)} / ${number.format(calls)} 响应正常` : '暂无样本'}</div>
              </div>

              <div className="analytics-kpi-cell">
                <div>
                  <div className="analytics-kpi-label">活跃 Agent</div>
                  <div className="analytics-kpi-value">{number.format(data.summary.active_agents)}</div>
                </div>
                <div className="analytics-kpi-sub">覆盖 {number.format(data.capabilities.length)} 项能力</div>
              </div>

              <div className="analytics-kpi-cell">
                <div>
                  <div className="analytics-kpi-label">失败次数</div>
                  <div className={`analytics-kpi-value${failed > 0 ? ' analytics-kpi-value--err' : ''}`}>
                    {number.format(failed)}
                  </div>
                </div>
                <div className="analytics-kpi-sub">
                  {failed > 0 && calls > 0 ? `失败率 ${(failed * 100 / calls).toFixed(1)}%` : '运行稳定'}
                </div>
              </div>
            </div>

            {calls === 0 ? (
              <div className="analytics-empty">此时间范围内暂无调用记录</div>
            ) : (
              <>
                <div className="analytics-grid-2">
                  <section className="analytics-panel">
                    <div className="analytics-panel-head">
                      <h3 className="analytics-panel-title">Agent 调用</h3>
                      <span className="analytics-panel-meta">{data.agents.length} 个来源</span>
                    </div>
                    <div className="analytics-table-wrap" style={{ maxBlockSize: 360 }}>
                      <table className="analytics-table">
                        <thead>
                          <tr>
                            <th scope="col">Agent</th>
                            <th scope="col" className="analytics-num">调用</th>
                            <th scope="col" className="analytics-num">失败</th>
                          </tr>
                        </thead>
                        <tbody>
                          {data.agents.map(agent => {
                            const pct = Math.max(4, (agent.calls / maxAgentCalls) * 100)
                            return (
                              <tr key={agent.agent_id}>
                                <td>
                                  <div className="analytics-inline-vol">
                                    <div>
                                      <div style={{ fontSize: 13, fontWeight: 600, color: 'var(--an-ink)' }}>{agentLabel(agent)}</div>
                                      {agent.agent_id && agent.name && agent.name !== agent.agent_id && (
                                        <div className="analytics-session-sub">{agent.agent_id}</div>
                                      )}
                                    </div>
                                    <div className="analytics-bar-track" aria-hidden="true">
                                      <div className="analytics-bar-fill" style={{ width: `${pct}%`, background: 'var(--an-gold-bright)' }} />
                                    </div>
                                  </div>
                                </td>
                                <td className="analytics-num analytics-mono" style={{ fontWeight: 600 }}>{number.format(agent.calls)}</td>
                                <td className={`analytics-num analytics-mono${agent.failed > 0 ? ' analytics-err-num' : ''}`}>
                                  {number.format(agent.failed)}
                                </td>
                              </tr>
                            )
                          })}
                        </tbody>
                      </table>
                    </div>
                  </section>

                  <section className="analytics-panel">
                    <div className="analytics-panel-head">
                      <h3 className="analytics-panel-title">能力调用</h3>
                      <span className="analytics-panel-meta">{data.capabilities.length} 项能力</span>
                    </div>
                    <div className="analytics-table-wrap" style={{ maxBlockSize: 360 }}>
                      <table className="analytics-table">
                        <thead>
                          <tr>
                            <th scope="col">能力</th>
                            <th scope="col" className="analytics-num">调用</th>
                            <th scope="col" className="analytics-num">失败</th>
                          </tr>
                        </thead>
                        <tbody>
                          {data.capabilities.map(item => {
                            const pct = Math.max(4, (item.calls / maxCapCalls) * 100)
                            return (
                              <tr key={item.capability}>
                                <td>
                                  <div className="analytics-inline-vol">
                                    <div>
                                      <span className="analytics-cap-code">{item.capability === 'unknown' ? '未知能力' : item.capability}</span>
                                    </div>
                                    <div className="analytics-bar-track" aria-hidden="true">
                                      <div className="analytics-bar-fill" style={{ width: `${pct}%`, background: 'var(--an-ink)' }} />
                                    </div>
                                  </div>
                                </td>
                                <td className="analytics-num analytics-mono" style={{ fontWeight: 600 }}>{number.format(item.calls)}</td>
                                <td className={`analytics-num analytics-mono${item.failed > 0 ? ' analytics-err-num' : ''}`}>
                                  {number.format(item.failed)}
                                </td>
                              </tr>
                            )
                          })}
                        </tbody>
                      </table>
                    </div>
                  </section>
                </div>

                <section className="analytics-panel">
                  <div className="analytics-panel-head">
                    <h3 className="analytics-panel-title">最近调用</h3>
                    <span className="analytics-panel-meta">最近 30 条</span>
                  </div>
                  <div className="analytics-table-wrap">
                    <table className="analytics-table">
                      <thead>
                        <tr>
                          <th scope="col">时间</th>
                          <th scope="col">Agent</th>
                          <th scope="col">能力</th>
                          <th scope="col">结果</th>
                          <th scope="col" className="analytics-num">耗时</th>
                        </tr>
                      </thead>
                      <tbody>
                        {data.recent.map((item, index) => (
                          <tr key={`${item.occurred_at}-${index}`}>
                            <td className="analytics-mono" style={{ fontSize: 12, color: 'var(--an-muted)', whiteSpace: 'nowrap' }}>
                              {dateTime.format(new Date(item.occurred_at))}
                            </td>
                            <td style={{ fontWeight: 500, color: 'var(--an-ink)' }}>{agentLabel(item)}</td>
                            <td>
                              <span className="analytics-cap-code">{item.capability === 'unknown' ? '未知能力' : item.capability}</span>
                            </td>
                            <td>
                              <span className={`analytics-status-pill ${item.success ? 'analytics-status-pill--ok' : 'analytics-status-pill--err'}`}>
                                <span className="analytics-status-dot" aria-hidden="true" />
                                {item.success ? '成功' : '失败'}
                              </span>
                            </td>
                            <td className={`analytics-num analytics-mono${item.duration_ms >= 1000 ? ' analytics-slow-ms' : ''}`}>
                              {item.duration_ms < 1000 ? `${number.format(item.duration_ms)} ms` : `${(item.duration_ms / 1000).toFixed(1)} s`}
                            </td>
                          </tr>
                        ))}
                      </tbody>
                    </table>
                  </div>
                </section>
              </>
            )}
          </>
        )}
      </div>
    </div>
  )
}
