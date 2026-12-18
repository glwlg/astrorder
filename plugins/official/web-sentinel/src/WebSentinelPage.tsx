import { useCallback, useEffect, useMemo, useRef, useState } from 'react'
import { useLocation, useSearchParams } from 'react-router-dom'
import type { AstrorderPluginContext } from '@astrorder/sdk'
import type { WebSentinelApi } from './api'
import {
  ActivityIcon,
  AlertIcon,
  ArrowRightIcon,
  BoltIcon,
  BotIcon,
  CheckIcon,
  CloseIcon,
  CopyIcon,
  CrosshairIcon,
  DownloadIcon,
  ExtensionIcon,
  ExternalLinkIcon,
  EyeIcon,
  FolderIcon,
  KeyIcon,
  RefreshIcon,
  SearchIcon,
  SentinelRadarIcon,
  TrendDownIcon,
} from './icons'
import type { ActionOutcome, EventRecord, OverviewResponse, TrackedItem } from './types'

interface Props {
  ctx: AstrorderPluginContext
  api: WebSentinelApi
  embedded?: boolean
}

type SentinelTab = 'setup' | 'events' | 'trends'
type EventFilter = 'all' | 'xhr' | 'dom' | 'scrape' | 'auth'

const SOURCE_META: Record<string, { label: string; tone: string }> = {
  dom: { label: 'DOM 变更', tone: 'blue' },
  xhr: { label: '接口 JSON', tone: 'orange' },
  scheduled: { label: '后台巡检', tone: 'green' },
  scrape: { label: '翻页采集', tone: 'violet' },
  bot_dispatch: { label: 'Bot 派单', tone: 'violet' },
  clip: { label: '快捷投喂', tone: 'slate' },
  auth_expired: { label: '登录态过期', tone: 'amber' },
  test: { label: '模拟测试', tone: 'amber' },
}

const ACTION_LABEL: Record<string, string> = {
  agent: 'Agent 任务',
  todo: '待我决策',
  dynamic_island: '灵动岛',
  im: 'IM 推送',
}

function formatTime(iso?: string): string {
  if (!iso) return '—'
  try {
    const d = new Date(iso)
    if (Number.isNaN(d.getTime())) return iso
    const pad = (n: number) => String(n).padStart(2, '0')
    return `${pad(d.getMonth() + 1)}-${pad(d.getDate())} ${pad(d.getHours())}:${pad(d.getMinutes())}:${pad(d.getSeconds())}`
  } catch {
    return iso
  }
}

function formatPrice(val: number, unit?: string): string {
  const num = Number.isFinite(val)
    ? Math.abs(val - Math.round(val)) < 0.005
      ? String(Math.round(val))
      : val.toFixed(2)
    : '0'
  const u = (unit || '¥').trim()
  if (u === '¥' || u === '$' || u === '€') return `${u}${num}`
  return u ? `${num} ${u}` : num
}

function Sparkline({
  points,
  dropped,
  wide = false,
}: {
  points: { value: number }[]
  dropped: boolean
  wide?: boolean
}) {
  if (!points || points.length === 0) return null
  const width = wide ? 320 : 180
  const height = 48
  const padX = 5
  const padY = 6
  const vals = points.map((p) => p.value)
  const min = Math.min(...vals)
  const max = Math.max(...vals)
  const span = max - min || 1
  const coords = vals.map((v, i) => {
    const x = vals.length === 1 ? width / 2 : padX + (i / (vals.length - 1)) * (width - padX * 2)
    const y = padY + (1 - (v - min) / span) * (height - padY * 2)
    return { x, y }
  })
  const linePath = coords.map((c, idx) => `${idx === 0 ? 'M' : 'L'}${c.x.toFixed(1)},${c.y.toFixed(1)}`).join(' ')
  const areaPath = `${linePath} L${coords[coords.length - 1].x.toFixed(1)},${(height - padY).toFixed(1)} L${coords[0].x.toFixed(1)},${(height - padY).toFixed(1)} Z`
  const stroke = dropped ? '#3f7d58' : '#dc6028'
  const fill = dropped ? 'rgba(63, 125, 88, 0.14)' : 'rgba(220, 96, 40, 0.12)'
  const last = coords[coords.length - 1]
  return (
    <svg
      className={wide ? 'ws-sparkline ws-sparkline--wide' : 'ws-sparkline'}
      viewBox={`0 0 ${width} ${height}`}
      preserveAspectRatio="none"
      aria-hidden="true"
    >
      <path d={areaPath} fill={fill} />
      <path d={linePath} fill="none" stroke={stroke} strokeWidth="1.9" strokeLinecap="round" strokeLinejoin="round" />
      <circle cx={last.x} cy={last.y} r="3" fill={stroke} />
    </svg>
  )
}

export function WebSentinelPage({ ctx, api, embedded }: Props) {
  const location = useLocation()
  const [searchParams, setSearchParams] = useSearchParams()
  const canSyncUrl =
    !embedded &&
    (location.pathname === '/web-sentinel' ||
      location.pathname.startsWith('/web-sentinel/') ||
      location.pathname === '/mobile/web-sentinel' ||
      location.pathname.startsWith('/mobile/web-sentinel/'))
  const patchSentinelParams = useCallback(
    (patch: Record<string, string | null | undefined>) => {
      if (!canSyncUrl) return
      setSearchParams(
        (prev) => {
          const next = new URLSearchParams(prev)
          let changed = false
          for (const [k, v] of Object.entries(patch)) {
            const clean = v == null ? '' : v.trim()
            const cur = next.get(k)
            if (!clean) {
              if (cur !== null) {
                next.delete(k)
                changed = true
              }
            } else if (cur !== clean) {
              next.set(k, clean)
              changed = true
            }
          }
          return changed ? next : prev
        },
        { replace: true },
      )
    },
    [canSyncUrl, setSearchParams],
  )
  const [overview, setOverview] = useState<OverviewResponse | null>(null)
  const [series, setSeries] = useState<TrackedItem[]>([])
  const [seriesQuery, setSeriesQuery] = useState('')
  const [eventFilter, setEventFilterState] = useState<EventFilter>(() => {
    const f = searchParams.get('filter')
    return f === 'xhr' || f === 'dom' || f === 'scrape' || f === 'auth' ? f : 'all'
  })
  const [loading, setLoading] = useState(true)
  const [busy, setBusy] = useState<string | null>(null)
  const [iconImgError, setIconImgError] = useState(false)
  const [tab, setTabState] = useState<SentinelTab>(() => {
    const params = new URLSearchParams(location.search || (typeof window !== 'undefined' ? window.location.search : ''))
    const t = params.get('tab')
    if (t === 'trends') return 'trends'
    return t === 'events' || params.has('event') ? 'events' : 'setup'
  })
  const setTab = useCallback(
    (next: SentinelTab) => {
      setTabState(next)
      patchSentinelParams({
        tab: next === 'setup' ? null : next,
        ...(next !== 'events' ? { filter: null, event: null } : {}),
      })
    },
    [patchSentinelParams],
  )
  const setEventFilter = useCallback(
    (next: EventFilter) => {
      setEventFilterState(next)
      patchSentinelParams({
        tab: 'events',
        filter: next === 'all' ? null : next,
      })
    },
    [patchSentinelParams],
  )
  const [focusedEventId, setFocusedEventId] = useState<string | null>(() => {
    const params = new URLSearchParams(location.search || (typeof window !== 'undefined' ? window.location.search : ''))
    return params.get('event')
  })
  const [revealedToken, setRevealedToken] = useState<string>('')
  const [testCreateTodo, setTestCreateTodo] = useState(true)
  const [testPushIM, setTestPushIM] = useState(false)
  const [lightboxUrl, setLightboxUrl] = useState<string | null>(null)
  const [botWorkspace, setBotWorkspace] = useState<string>('')
  const lightboxDialogRef = useRef<HTMLDialogElement>(null)

  useEffect(() => {
    const params = new URLSearchParams(location.search)
    const wantedTab = params.get('tab')
    const wantedEvent = params.get('event')
    const wantedFilter = params.get('filter')
    if (wantedTab === 'trends') {
      setTabState('trends')
    } else if (wantedTab === 'events' || wantedEvent) {
      setTabState('events')
      if (wantedEvent) setFocusedEventId(wantedEvent)
    } else if (wantedTab === 'setup') {
      setTabState('setup')
    }
    if (wantedFilter === 'xhr' || wantedFilter === 'dom' || wantedFilter === 'scrape' || wantedFilter === 'auth' || wantedFilter === 'all') {
      setEventFilterState(wantedFilter)
    }
  }, [location.search])

  // Synchronize native <dialog> lightbox with lightboxUrl via showModal()
  useEffect(() => {
    const dlg = lightboxDialogRef.current
    if (!dlg) return
    if (lightboxUrl) {
      if (!dlg.open) dlg.showModal()
    } else if (dlg.open) {
      dlg.close()
    }
  }, [lightboxUrl])

  const serverOrigin = useMemo(() => {
    const backendUrl = overview?.server_url?.trim()
    if (typeof window === 'undefined') return backendUrl || 'http://127.0.0.1:30001'
    const origin = window.location.origin || ''
    if (!origin || /wails\.localhost/i.test(origin) || !/^https?:\/\//i.test(origin)) {
      return backendUrl || 'http://127.0.0.1:30001'
    }
    return origin
  }, [overview?.server_url])

  const loadSeries = useCallback(async () => {
    try {
      const res = await api.listSeries()
      setSeries(res.items || [])
    } catch {
      // ignore silent refresh errors
    }
  }, [api])

  const load = useCallback(
    async (silent = false) => {
      if (!silent) setLoading(true)
      try {
        const ov = await api.getOverview()
        setOverview(ov)
        if (ov.bot?.workspace) {
          setBotWorkspace((prev) => prev || ov.bot!.workspace)
        }
        if ((ov.tracked_series_count ?? 0) > 0) {
          void loadSeries()
        } else {
          setSeries([])
        }
      } catch (err) {
        if (!silent) {
          ctx.ui.notify(`加载网页哨兵状态失败：${err instanceof Error ? err.message : String(err)}`, 'error')
        }
      } finally {
        if (!silent) setLoading(false)
      }
    },
    [api, ctx.ui, loadSeries],
  )

  useEffect(() => {
    void load()
    const onLiveEvent = () => {
      void load(true)
    }
    window.addEventListener('astrorder:web-sentinel-event', onLiveEvent)
    return () => window.removeEventListener('astrorder:web-sentinel-event', onLiveEvent)
  }, [load])

  useEffect(() => {
    if (tab === 'trends') {
      void loadSeries()
    }
  }, [tab, loadSeries])

  const copyText = async (value: string, label: string) => {
    try {
      await navigator.clipboard.writeText(value)
      ctx.ui.notify(`已复制 ${label}`, 'success')
    } catch {
      ctx.ui.notify(`复制失败，请手动选中复制 ${label}`, 'warning')
    }
  }

  const handleEnsureToken = async () => {
    setBusy('ensure')
    try {
      const res = await api.ensureToken()
      if (res.token) setRevealedToken(res.token)
      await load(true)
      ctx.ui.notify('配对 Token 已就绪，可直接复制填入浏览器插件', 'success')
    } catch (err) {
      ctx.ui.notify(`生成 Token 失败：${err instanceof Error ? err.message : String(err)}`, 'error')
    } finally {
      setBusy(null)
    }
  }

  const handleRevealToken = async () => {
    setBusy('reveal')
    try {
      const res = await api.revealToken()
      if (res.configured && res.token) {
        setRevealedToken(res.token)
      } else {
        await handleEnsureToken()
      }
    } catch (err) {
      ctx.ui.notify(`读取 Token 失败：${err instanceof Error ? err.message : String(err)}`, 'error')
    } finally {
      setBusy(null)
    }
  }

  const handleRotateToken = async () => {
    setBusy('rotate')
    try {
      const res = await api.rotateToken()
      if (res.token) setRevealedToken(res.token)
      await load(true)
      ctx.ui.notify('已轮换为新配对 Token（旧 Token 已立即失效）', 'success')
    } catch (err) {
      ctx.ui.notify(`轮换 Token 失败：${err instanceof Error ? err.message : String(err)}`, 'error')
    } finally {
      setBusy(null)
    }
  }

  const handleRevokeToken = async () => {
    setBusy('revoke')
    try {
      await api.revokeToken()
      setRevealedToken('')
      await load(true)
      ctx.ui.notify('已吊销配对 Token', 'info')
    } catch (err) {
      ctx.ui.notify(`吊销失败：${err instanceof Error ? err.message : String(err)}`, 'error')
    } finally {
      setBusy(null)
    }
  }

  const handleSaveBotWorkspace = async (nextPath?: string) => {
    const target = (nextPath ?? botWorkspace).trim()
    if (!target) {
      ctx.ui.notify('请输入有效的工作区目录路径', 'warning')
      return
    }
    setBusy('bot_ws')
    try {
      const res = await api.updateBotWorkspace(target)
      if (res.bot?.workspace) {
        setBotWorkspace(res.bot.workspace)
      }
      await load(true)
      ctx.ui.notify('已更新「网页哨兵专才」Bot 工作区路径并确保 AGENTS.md 就绪', 'success')
    } catch (err) {
      ctx.ui.notify(`保存工作区失败：${err instanceof Error ? err.message : String(err)}`, 'error')
    } finally {
      setBusy(null)
    }
  }

  const handleSendTest = async () => {
    setBusy('test')
    try {
      await api.sendTestEvent({
        rule_name: '网页变更测试提醒',
        create_todo: testCreateTodo,
        push_im: testPushIM,
      })
      await load(true)
      setTab('events')
      ctx.ui.notify('已发送模拟网页变更事件，请查看灵动岛与捕获记录', 'success')
    } catch (err) {
      ctx.ui.notify(`测试触发失败：${err instanceof Error ? err.message : String(err)}`, 'error')
    } finally {
      setBusy(null)
    }
  }

  const handleClearEvents = async () => {
    setBusy('clear')
    try {
      await api.clearEvents()
      await load(true)
      ctx.ui.notify('已清空历史捕获记录', 'info')
    } catch (err) {
      ctx.ui.notify(`清空失败：${err instanceof Error ? err.message : String(err)}`, 'error')
    } finally {
      setBusy(null)
    }
  }

  const handleDeleteSeries = async (key: string) => {
    setBusy(`del_series_${key}`)
    try {
      await api.deleteSeries(key)
      await loadSeries()
      await load(true)
    } catch (err) {
      ctx.ui.notify(`删除追踪项失败：${err instanceof Error ? err.message : String(err)}`, 'error')
    } finally {
      setBusy(null)
    }
  }

  const handleClearSeries = async () => {
    setBusy('clear_series')
    try {
      await api.clearSeries()
      setSeries([])
      await load(true)
      ctx.ui.notify('已清空所有价格与趋势追踪项', 'info')
    } catch (err) {
      ctx.ui.notify(`清空失败：${err instanceof Error ? err.message : String(err)}`, 'error')
    } finally {
      setBusy(null)
    }
  }

  const jumpToSession = (sessionKey?: string) => {
    if (!sessionKey) return
    const idx = sessionKey.indexOf('::')
    if (idx <= 0) return
    const aid = sessionKey.slice(0, idx)
    const sid = sessionKey.slice(idx + 2)
    ctx.ui.navigate(`/chat/${encodeURIComponent(sid)}?agent_id=${encodeURIComponent(aid)}`)
  }

  const stats = overview?.stats
  const events = overview?.recent_events || []
  const botInfo = overview?.bot
  const tabCount = overview?.extension_tabs?.length ?? 0

  const filteredEvents = useMemo(() => {
    if (eventFilter === 'all') return events
    if (eventFilter === 'xhr') return events.filter((e) => e.source === 'xhr')
    if (eventFilter === 'dom') return events.filter((e) => e.source === 'dom' || e.source === 'scheduled')
    if (eventFilter === 'scrape') return events.filter((e) => e.source === 'scrape' || e.source === 'clip' || e.source === 'bot_dispatch')
    if (eventFilter === 'auth') return events.filter((e) => e.auth_expired || e.source === 'auth_expired')
    return events
  }, [events, eventFilter])

  const filteredSeries = useMemo(() => {
    const q = seriesQuery.trim().toLowerCase()
    if (!q) return series
    return series.filter((it) => it.title.toLowerCase().includes(q) || (it.shop || '').toLowerCase().includes(q))
  }, [series, seriesQuery])

  const atlCount = useMemo(
    () => series.filter((it) => it.history.length >= 2 && it.current_value <= it.min_value).length,
    [series],
  )

  const renderEventCard = (ev: EventRecord, compact = false) => {
    const meta = SOURCE_META[ev.source] || { label: ev.source, tone: 'slate' }
    return (
      <article
        key={ev.id}
        className={`ws-event-item${compact ? ' ws-event-item--compact' : ''}${ev.auth_expired ? ' is-auth-alert' : ''}${focusedEventId === ev.id ? ' is-focused' : ''}`}
      >
        <div className="ws-event-top">
          <div className="ws-event-title-group">
            <span className={`ws-tag ws-tag--${meta.tone}`}>{meta.label}</span>
            <strong className="ws-event-rule">{ev.rule_name}</strong>
          </div>
          <span className="ws-event-time">{formatTime(ev.timestamp)}</span>
        </div>

        <p className="ws-event-summary">{ev.summary}</p>

        {(ev.diff?.added_items?.length || ev.diff?.removed_items?.length) ? (
          <div className="ws-diff-box">
            {ev.diff?.added_items?.slice(0, compact ? 3 : 20).map((item, idx) => (
              <div key={`add-${idx}`} className="ws-diff-line is-added">
                + {item}
              </div>
            ))}
            {ev.diff?.removed_items?.slice(0, compact ? 2 : 20).map((item, idx) => (
              <div key={`rem-${idx}`} className="ws-diff-line is-removed">
                - {item}
              </div>
            ))}
          </div>
        ) : null}

        {!compact && ev.fields && Object.keys(ev.fields).length > 0 && (
          <div className="ws-fields-grid">
            {Object.entries(ev.fields).map(([k, v]) => (
              <span key={k} className="ws-field-chip">
                <em>{k}</em>: {v}
              </span>
            ))}
          </div>
        )}

        {!compact && (ev.data_file_url || ev.screenshot_url) && (
          <div className="ws-shot-wrap">
            {ev.screenshot_url && (
              <button
                type="button"
                className="ws-shot-thumb"
                title="点击放大查看网页截图"
                onClick={() => setLightboxUrl(ev.screenshot_url!)}
              >
                <img src={ev.screenshot_url} alt="网页截图" loading="lazy" />
              </button>
            )}
            {ev.data_file_url && (
              <a
                href={ev.data_file_url}
                download={ev.data_file_name || 'scrape-data.json'}
                className="ws-btn ws-btn--sm"
              >
                <DownloadIcon size={13} />
                下载采集数据（{ev.data_file_name || 'data'}
                {ev.scrape_rows ? ` · ${ev.scrape_rows} 条` : ''}）
              </a>
            )}
          </div>
        )}

        {(ev.page_url || (ev.actions && ev.actions.length > 0)) && (
          <div className="ws-event-foot">
            <div>
              {ev.page_url && (
                <a href={ev.page_url} target="_blank" rel="noopener noreferrer" className="ws-page-link">
                  <ExternalLinkIcon size={11} />
                  <span>{ev.page_title || ev.page_url}</span>
                </a>
              )}
            </div>
            {ev.actions && ev.actions.length > 0 && (
              <div className="ws-outcomes">
                {ev.actions.map((act: ActionOutcome, idx: number) => (
                  <span
                    key={`${ev.id}-act-${idx}`}
                    className={`ws-outcome ws-outcome--${act.status}`}
                    title={act.error || act.detail}
                  >
                    {act.status === 'ok' ? (
                      <CheckIcon size={11} />
                    ) : act.status === 'error' ? (
                      <AlertIcon size={11} />
                    ) : null}
                    <strong>{ACTION_LABEL[act.kind] || act.kind}</strong>
                    {!compact && (
                      <span>{act.status === 'error' ? act.error || '失败' : act.detail || '完成'}</span>
                    )}
                    {act.session_key && (
                      <button
                        type="button"
                        className="ws-outcome-jump"
                        onClick={() => jumpToSession(act.session_key)}
                      >
                        进入会话 →
                      </button>
                    )}
                  </span>
                ))}
              </div>
            )}
          </div>
        )}
      </article>
    )
  }

  return (
    <div className={`ws-page${embedded ? ' ws-page--embedded' : ''}`}>
      <div className="ws-container">
        {/* 1. Precision Command Header */}
        <header className="ws-header">
          <div className="ws-header-left">
            <div className="ws-badge-tile">
              {!iconImgError ? (
                <img src="/ui-icons/web-sentinel.webp" alt="" onError={() => setIconImgError(true)} />
              ) : (
                <span className="ws-badge-tile-fallback">
                  <SentinelRadarIcon size={24} />
                </span>
              )}
              <span
                className={`ws-badge-led ${overview?.extension_online ? 'is-online' : overview?.token_configured ? 'is-ready' : ''}`}
              />
            </div>

            <div>
              <div className="ws-title-row">
                <h1 className="ws-title">网页哨兵</h1>
                <span className="ws-version-tag">WEB.SENTINEL · V2.1</span>
                <span className={`ws-status-chip ${overview?.token_configured ? 'is-online' : ''}`}>
                  <span className={`ws-diode ${overview?.token_configured ? 'ws-diode--green' : 'ws-diode--amber'}`} />
                  {overview?.token_configured ? '桥接就绪' : '待配对'}
                </span>
                <span
                  className={`ws-status-chip ${overview?.extension_online ? 'is-online' : ''}`}
                  title={
                    overview?.extension_last_seen
                      ? `最近心跳：${formatTime(overview.extension_last_seen)}`
                      : '打开浏览器扩展侧边栏即可建立双向遥控连接'
                  }
                >
                  <span className={`ws-diode ${overview?.extension_online ? 'ws-diode--green' : ''}`} />
                  {overview?.extension_online
                    ? `扩展在线${tabCount > 0 ? ` · ${tabCount} 标签页` : ''}`
                    : '扩展待连'}
                </span>
              </div>
              <p className="ws-subtitle">
                可视化监控网页元素与接口 JSON 变动 · AI 一句话多页采集与详情钻取 · 数值与价格趋势追踪
              </p>
            </div>
          </div>

          <div className="ws-header-actions">
            <div className="ws-tabs" role="tablist" aria-label="网页哨兵工作台视图">
              <button
                type="button"
                role="tab"
                id="ws-tab-setup"
                aria-selected={tab === 'setup'}
                aria-controls="ws-panel-setup"
                className="ws-tab-btn"
                onClick={() => setTab('setup')}
              >
                接入与配置
              </button>
              <button
                type="button"
                role="tab"
                id="ws-tab-events"
                aria-selected={tab === 'events'}
                aria-controls="ws-panel-events"
                className="ws-tab-btn"
                onClick={() => setTab('events')}
              >
                捕获动态
                {events.length > 0 && <span className="ws-tab-count">{events.length}</span>}
              </button>
              <button
                type="button"
                role="tab"
                id="ws-tab-trends"
                aria-selected={tab === 'trends'}
                aria-controls="ws-panel-trends"
                className="ws-tab-btn"
                onClick={() => setTab('trends')}
              >
                价格趋势
                {(overview?.tracked_series_count ?? series.length) > 0 && (
                  <span className="ws-tab-count ws-tab-count--green">
                    {overview?.tracked_series_count ?? series.length}
                  </span>
                )}
              </button>
            </div>

            <button
              type="button"
              className="ws-btn ws-btn--icon"
              onClick={() => void load()}
              disabled={loading}
              title="刷新工作台状态"
              aria-label="刷新工作台状态"
            >
              <RefreshIcon size={14} />
            </button>
          </div>
        </header>

        {/* 2. 4-Column Telemetry Strip */}
        <section className="ws-kpi-strip" aria-label="运行指标">
          <div className="ws-kpi-card">
            <div className="ws-kpi-head">
              <span className="ws-kpi-label">TODAY CAPTURES</span>
              <span className="ws-kpi-icon">
                <ActivityIcon size={14} />
              </span>
            </div>
            <div className="ws-kpi-main">
              <div className="ws-kpi-val-wrap">
                <strong className="ws-kpi-value">{stats?.today_events ?? 0}</strong>
                <span className="ws-kpi-unit">EVENTS</span>
              </div>
              {(stats?.todos_created ?? 0) > 0 && (
                <span className="ws-tag ws-tag--green">待办 +{stats?.todos_created}</span>
              )}
            </div>
            <div className="ws-kpi-sub">
              累计 <strong>{stats?.total_events ?? 0}</strong> 条 · 待我决策 <strong>{stats?.todos_created ?? 0}</strong> 条
            </div>
          </div>

          <div className="ws-kpi-card">
            <div className="ws-kpi-head">
              <span className="ws-kpi-label">BRIDGE & DELIVERY</span>
              <span className={`ws-diode ${overview?.extension_online ? 'ws-diode--green' : 'ws-diode--amber'}`} />
            </div>
            <div className="ws-kpi-main">
              <div className="ws-kpi-val-wrap">
                <strong className="ws-kpi-value">{overview?.extension_online ? '在线' : '待连'}</strong>
              </div>
              <span className="ws-tag">IM 推 {stats?.im_pushes ?? 0} 次</span>
            </div>
            <div className="ws-kpi-sub">
              {overview?.extension_online
                ? `已连接 ${tabCount} 个浏览器标签页`
                : '打开 Chrome/Edge 哨兵侧边栏自动握手'}
            </div>
          </div>

          <div className="ws-kpi-card ws-kpi-card--violet">
            <div className="ws-kpi-head">
              <span className="ws-kpi-label">AGENT WORKER</span>
              <span className="ws-tag ws-tag--violet">2 SKILLS</span>
            </div>
            <div className="ws-kpi-main">
              <div className="ws-kpi-val-wrap">
                <strong className="ws-kpi-value">{botInfo ? '已就绪' : '未启用'}</strong>
                <span className="ws-kpi-unit">AGENTS.md</span>
              </div>
            </div>
            <div className="ws-kpi-sub ws-mono">
              @{botInfo?.slug || 'web-sentinel'} · 已触发 <strong>{stats?.agent_runs ?? 0}</strong> 次
            </div>
          </div>

          <div className="ws-kpi-card">
            <div className="ws-kpi-head">
              <span className="ws-kpi-label">PRICE WATCHER</span>
              {atlCount > 0 ? (
                <span className="ws-tag ws-tag--green">{atlCount} 项破史低</span>
              ) : (
                <span className="ws-kpi-icon">
                  <TrendDownIcon size={14} />
                </span>
              )}
            </div>
            <div className="ws-kpi-main">
              <div className="ws-kpi-val-wrap">
                <strong className="ws-kpi-value">{overview?.tracked_series_count ?? series.length}</strong>
                <span className="ws-kpi-unit">ITEMS</span>
              </div>
            </div>
            <div className="ws-kpi-sub">
              {series.length > 0
                ? `${series[0].title.slice(0, 14)}${series[0].title.length > 14 ? '…' : ''} 等监控中`
                : '采集电商列表后可一键追踪史低'}
            </div>
          </div>
        </section>

        {/* 3. Tab Panels */}
        {tab === 'setup' && (
          <div id="ws-panel-setup" role="tabpanel" aria-labelledby="ws-tab-setup" className="ws-bento">
            {/* Left Column (7fr): Extension Pairing/Install + Recent Events Preview */}
            <div className="ws-col">
              <section className="ws-card">
                <div className="ws-card-head">
                  <div className="ws-card-title-row">
                    <span className="ws-card-icon">
                      <ExtensionIcon size={17} />
                    </span>
                    <h2 className="ws-card-title">浏览器扩展配对与安装</h2>
                  </div>
                  <span className="ws-tag">CRX · LOCAL BRIDGE</span>
                </div>

                {/* 3-Step Horizontal Stepper */}
                <div className="ws-stepper">
                  <div className="ws-step-tile">
                    <div className="ws-step-head">
                      <span className="ws-step-num">01. 载入扩展</span>
                      <span className="ws-step-icon">
                        <DownloadIcon size={13} />
                      </span>
                    </div>
                    <p className="ws-step-body">
                      打开 <code>chrome://extensions</code> 开启开发者模式，点击「加载已解压目录」。
                    </p>
                  </div>
                  <div className="ws-step-tile">
                    <div className="ws-step-head">
                      <span className="ws-step-num">02. 鉴权通信</span>
                      <span className="ws-step-icon">
                        <KeyIcon size={13} />
                      </span>
                    </div>
                    <p className="ws-step-body">
                      在扩展「设置」页填入下方本地地址与配对 Token，完成安全握手。
                    </p>
                  </div>
                  <div className="ws-step-tile">
                    <div className="ws-step-head">
                      <span className="ws-step-num">03. 圈选/抓包</span>
                      <span className="ws-step-icon">
                        <CrosshairIcon size={13} />
                      </span>
                    </div>
                    <p className="ws-step-body">
                      在目标业务页展开哨兵侧边栏，一键圈选列表、宽屏抓接口或 AI 配采集。
                    </p>
                  </div>
                </div>

                {/* Endpoint Well */}
                <div className="ws-field">
                  <div className="ws-field-head">
                    <label className="ws-label">LOCAL SERVICE ENDPOINT · 星序服务地址</label>
                    <span className="ws-label-meta is-green">LISTENING (LOOPBACK)</span>
                  </div>
                  <div className="ws-copy-row">
                    <div className="ws-code-well" title={serverOrigin}>
                      <span>{serverOrigin}</span>
                    </div>
                    <button
                      type="button"
                      className="ws-btn ws-btn--secondary"
                      onClick={() => void copyText(serverOrigin, '星序服务地址')}
                    >
                      <CopyIcon size={13} /> 复制
                    </button>
                  </div>
                </div>

                {/* Auth Token Well */}
                <div className="ws-field">
                  <div className="ws-field-head">
                    <label className="ws-label">AUTHENTICATION TOKEN · 配对密钥</label>
                    <span className="ws-label-meta">
                      {overview?.token_configured
                        ? `签发于 ${formatTime(overview.token_created_at)}`
                        : '仅限 chrome-extension:// 桥接通道'}
                    </span>
                  </div>
                  {overview?.token_configured ? (
                    <>
                      <div className="ws-copy-row">
                        <div className="ws-code-well" title="配对 Token">
                          <span>{revealedToken || overview.token_preview || 'wsnt_••••••••'}</span>
                        </div>
                        {revealedToken ? (
                          <button
                            type="button"
                            className="ws-btn ws-btn--primary"
                            onClick={() => void copyText(revealedToken, '配对 Token')}
                          >
                            <CopyIcon size={13} /> 复制
                          </button>
                        ) : (
                          <button
                            type="button"
                            className="ws-btn ws-btn--secondary"
                            disabled={busy === 'reveal'}
                            onClick={() => void handleRevealToken()}
                            title="显示明文 Token"
                          >
                            <EyeIcon size={13} /> 显示
                          </button>
                        )}
                        <button
                          type="button"
                          className="ws-btn ws-btn--secondary"
                          disabled={busy === 'rotate'}
                          onClick={() => void handleRotateToken()}
                          title="轮换新 Token（旧密钥立即失效）"
                        >
                          <RefreshIcon size={13} /> 轮换
                        </button>
                        <button
                          type="button"
                          className="ws-btn ws-btn--danger"
                          disabled={busy === 'revoke'}
                          onClick={() => void handleRevokeToken()}
                        >
                          吊销
                        </button>
                      </div>
                    </>
                  ) : (
                    <div className="ws-empty-well">
                      <p>尚未生成浏览器扩展配对密钥。点击下方按钮一键签发专用 Token。</p>
                      <button
                        type="button"
                        className="ws-btn ws-btn--primary"
                        disabled={busy === 'ensure'}
                        onClick={() => void handleEnsureToken()}
                      >
                        <KeyIcon size={13} /> 立即生成配对 Token
                      </button>
                    </div>
                  )}
                </div>

                {/* Unpacked Extension Path */}
                {overview?.extension_unpacked_path && (
                  <div className="ws-field">
                    <div className="ws-field-head">
                      <label className="ws-label">UNPACKED DIRECTORY · 本地已解压扩展目录</label>
                      <span className="ws-label-meta">直接加载免解压</span>
                    </div>
                    <div className="ws-copy-row">
                      <div className="ws-code-well" title={overview.extension_unpacked_path}>
                        <span>{overview.extension_unpacked_path}</span>
                      </div>
                      <button
                        type="button"
                        className="ws-btn ws-btn--secondary"
                        onClick={() => void copyText(overview.extension_unpacked_path!, '插件目录路径')}
                      >
                        <CopyIcon size={13} /> 复制路径
                      </button>
                    </div>
                  </div>
                )}

                <div className="ws-btn-group">
                  {overview?.extension_zip_ready ? (
                    <a
                      className="ws-btn ws-btn--primary"
                      href={api.extensionZipUrl()}
                      download="astrorder-web-sentinel-extension.zip"
                    >
                      <DownloadIcon size={14} /> 下载扩展包 (.zip)
                    </a>
                  ) : (
                    <span className="ws-hint">
                      请先执行 <code>node scripts/build-web-sentinel-ext.mjs</code> 构建扩展包。
                    </span>
                  )}
                  {overview?.extension_unpacked_path && (
                    <button
                      type="button"
                      className="ws-btn ws-btn--secondary"
                      onClick={() => void copyText(overview.extension_unpacked_path!, '插件目录路径')}
                    >
                      <FolderIcon size={14} /> 复制解压目录路径
                    </button>
                  )}
                </div>
              </section>

              {/* Recent Captured Events Quick Feed */}
              <section className="ws-card">
                <div className="ws-card-head">
                  <div className="ws-card-title-row">
                    <span className="ws-card-icon">
                      <ActivityIcon size={16} />
                    </span>
                    <h2 className="ws-card-title">实时捕获事件流</h2>
                  </div>
                  <button
                    type="button"
                    className="ws-link-btn ws-link-btn--orange"
                    onClick={() => setTab('events')}
                  >
                    查看全部 {events.length} 条 <ArrowRightIcon size={13} />
                  </button>
                </div>

                {events.length === 0 ? (
                  <div className="ws-empty-well">
                    <p>暂无捕获事件。可使用右侧「一键链路联调测试」，或在浏览器侧边栏圈选监控页面。</p>
                  </div>
                ) : (
                  <div className="ws-event-list">{events.slice(0, 2).map((ev) => renderEventCard(ev, true))}</div>
                )}
              </section>
            </div>

            {/* Right Column (5fr): Violet Specialist Bot + Self-Test + Mini Price Preview */}
            <div className="ws-col">
              {botInfo && (
                <section className="ws-card ws-card--violet">
                  <div className="ws-bot-head">
                    <div className="ws-bot-avatar">
                      <BotIcon size={20} />
                      <span className="ws-bot-avatar-led" />
                    </div>
                    <div style={{ minWidth: 0, flex: 1 }}>
                      <div className="ws-card-title-row">
                        <h2 className="ws-card-title">{botInfo.name}</h2>
                        <span className="ws-tag ws-tag--violet">2 SKILLS</span>
                        <span className="ws-tag">随插件启停</span>
                      </div>
                      <div className="ws-bot-slug">
                        @{botInfo.slug}
                        {botInfo.default_agent_id ? ` · ${botInfo.default_agent_id}` : ' · 本地自主执行'}
                      </div>
                    </div>
                  </div>

                  <p className="ws-card-desc" style={{ marginTop: 0 }}>
                    {botInfo.description ||
                      '内置专属 Agent Bot，可直接遥控已连接的浏览器标签页完成嗅探、翻页采集、数据清洗与价格比对。'}
                  </p>

                  <div className="ws-field">
                    <label className="ws-label">专才工作目录 (AGENTS.md &amp; Skills)</label>
                    <input
                      type="text"
                      className="ws-input"
                      value={botWorkspace}
                      onChange={(e) => setBotWorkspace(e.target.value)}
                      placeholder={botInfo.default_workspace || '输入本地目录路径'}
                    />
                    <div className="ws-inline-footer">
                      <button
                        type="button"
                        className="ws-link-btn"
                        onClick={() => ctx.ui.navigate('/bots')}
                      >
                        前往 Bot 工作室 <ArrowRightIcon size={13} />
                      </button>
                      <div className="ws-btn-group">
                        {botInfo.default_workspace && botInfo.workspace !== botInfo.default_workspace && (
                          <button
                            type="button"
                            className="ws-btn ws-btn--ghost ws-btn--sm"
                            disabled={busy === 'bot_ws'}
                            onClick={() => void handleSaveBotWorkspace(botInfo.default_workspace)}
                          >
                            恢复默认
                          </button>
                        )}
                        <button
                          type="button"
                          className="ws-btn ws-btn--secondary ws-btn--sm"
                          disabled={busy === 'bot_ws' || botWorkspace.trim() === botInfo.workspace}
                          onClick={() => void handleSaveBotWorkspace()}
                        >
                          {busy === 'bot_ws' ? '保存中…' : '保存路径'}
                        </button>
                      </div>
                    </div>
                  </div>
                </section>
              )}

              {/* One-Click Link Self-Test Card */}
              <section className="ws-card">
                <div className="ws-card-head">
                  <div className="ws-card-title-row">
                    <span className="ws-card-icon">
                      <BoltIcon size={16} />
                    </span>
                    <h2 className="ws-card-title">一键链路联调测试</h2>
                  </div>
                  <span className="ws-label-meta is-green">通道就绪</span>
                </div>
                <p className="ws-card-desc" style={{ marginTop: 0 }}>
                  无需打开浏览器插件，即可端到端验证「待我决策入箱」「灵动岛通知」和「微信 / 钉钉 / Telegram 转发」。
                </p>

                <div className="ws-check-list">
                  <label className="ws-check-row">
                    <span>同步写入「待我决策」个人待办（高优先级）</span>
                    <input
                      type="checkbox"
                      checked={testCreateTodo}
                      onChange={(e) => setTestCreateTodo(e.target.checked)}
                    />
                  </label>
                  <label className="ws-check-row">
                    <span>同步推送至默认 IM 告警通道（微信 / 钉钉 / TG）</span>
                    <input
                      type="checkbox"
                      checked={testPushIM}
                      onChange={(e) => setTestPushIM(e.target.checked)}
                    />
                  </label>
                </div>

                <button
                  type="button"
                  className="ws-btn ws-btn--primary ws-btn--full"
                  disabled={busy === 'test'}
                  onClick={() => void handleSendTest()}
                >
                  <BoltIcon size={14} />
                  {busy === 'test' ? '正在发送测试事件…' : '发送模拟变更测试包'}
                </button>
              </section>

              {/* Mini Price Watcher Card (when items exist) */}
              {series.length > 0 && (() => {
                const top = series[0]
                const isAtl = top.history.length >= 2 && top.current_value <= top.min_value
                const delta = top.delta_pct ?? 0
                const dropped = delta < -0.05 || isAtl
                return (
                  <section className="ws-card">
                    <div className="ws-card-head">
                      <div className="ws-card-title-row">
                        <span className="ws-card-icon" style={{ color: 'var(--ws-green)' }}>
                          <TrendDownIcon size={16} />
                        </span>
                        <h2 className="ws-card-title">商品价格史低追踪</h2>
                      </div>
                      {isAtl ? (
                        <span className="ws-tag ws-tag--green">破史低</span>
                      ) : Math.abs(delta) >= 0.05 ? (
                        <span className={`ws-tag ${delta < 0 ? 'ws-tag--green' : 'ws-tag--orange'}`}>
                          {delta > 0 ? `+${delta.toFixed(1)}%` : `${delta.toFixed(1)}%`}
                        </span>
                      ) : null}
                    </div>
                    <div className="ws-inline-footer">
                      <strong className="ws-trend-title" style={{ maxWidth: '62%' }}>
                        {top.title}
                      </strong>
                      <span className="ws-trend-current" style={{ fontSize: 19 }}>
                        {formatPrice(top.current_value, top.unit)}
                      </span>
                    </div>
                    <Sparkline points={top.history} dropped={dropped} wide />
                    <div className="ws-inline-footer">
                      <span className="ws-hint ws-mono">
                        史低 {formatPrice(top.min_value, top.unit)} · {top.history.length} 次采样
                      </span>
                      <button
                        type="button"
                        className="ws-link-btn ws-link-btn--orange"
                        onClick={() => setTab('trends')}
                      >
                        全部 {series.length} 项 <ArrowRightIcon size={12} />
                      </button>
                    </div>
                  </section>
                )
              })()}
            </div>
          </div>
        )}

        {tab === 'events' && (
          <section id="ws-panel-events" role="tabpanel" aria-labelledby="ws-tab-events" className="ws-card">
            <div className="ws-card-head">
              <div>
                <h2 className="ws-card-title">最近捕获与触发记录</h2>
                <p className="ws-card-desc">
                  展示浏览器哨兵上报的网页元素 Diff、接口 JSON 数据变动、登录态过期提醒与快捷投喂。新事件到达时自动实时刷新。
                </p>
              </div>
              <div className="ws-btn-group">
                <div className="ws-filter-bar" role="group" aria-label="事件来源筛选">
                  {(
                    [
                      ['all', `全部 ${events.length}`],
                      ['xhr', '接口 JSON'],
                      ['dom', 'DOM / 巡检'],
                      ['scrape', '采集 / 投喂'],
                      ['auth', '登录预警'],
                    ] as Array<[EventFilter, string]>
                  ).map(([k, lbl]) => (
                    <button
                      key={k}
                      type="button"
                      className={`ws-filter-btn${eventFilter === k ? ' is-active' : ''}`}
                      onClick={() => setEventFilter(k)}
                    >
                      {lbl}
                    </button>
                  ))}
                </div>
                {events.length > 0 && (
                  <button
                    type="button"
                    className="ws-btn ws-btn--danger ws-btn--sm"
                    disabled={busy === 'clear'}
                    onClick={() => void handleClearEvents()}
                  >
                    清空记录
                  </button>
                )}
              </div>
            </div>

            {filteredEvents.length === 0 ? (
              <div className="ws-empty-well">
                <p>
                  {events.length === 0
                    ? '暂无捕获记录。可在「接入与配置」发送模拟测试，或在浏览器扩展中圈选目标网页列表或接口。'
                    : '当前筛选条件下暂无捕获记录。'}
                </p>
              </div>
            ) : (
              <div className="ws-event-list">{filteredEvents.map((ev) => renderEventCard(ev, false))}</div>
            )}
          </section>
        )}

        {tab === 'trends' && (
          <section id="ws-panel-trends" role="tabpanel" aria-labelledby="ws-tab-trends" className="ws-card">
            <div className="ws-card-head">
              <div>
                <h2 className="ws-card-title">价格与关键指标历史趋势</h2>
                <p className="ws-card-desc">
                  在浏览器扩展采集商品或指标后点击「纳入价格趋势追踪」即可沉淀时序走势；创历史新低或单次降幅 ≥ 5% 自动推送灵动岛与 IM 告警。
                </p>
              </div>
              <div className="ws-btn-group">
                <div className="ws-search-wrap">
                  <span className="ws-search-icon">
                    <SearchIcon size={13} />
                  </span>
                  <input
                    type="text"
                    className="ws-input ws-input--search"
                    placeholder="搜索商品标题或店铺…"
                    value={seriesQuery}
                    onChange={(e) => setSeriesQuery(e.target.value)}
                  />
                </div>
                {series.length > 0 && (
                  <button
                    type="button"
                    className="ws-btn ws-btn--danger ws-btn--sm"
                    disabled={busy === 'clear_series'}
                    onClick={() => void handleClearSeries()}
                  >
                    清空全部
                  </button>
                )}
              </div>
            </div>

            {filteredSeries.length === 0 ? (
              <div className="ws-empty-well">
                <p>
                  {series.length === 0
                    ? '暂无追踪中的价格或指标。在 Chrome/Edge 扩展采集电商列表后，点击「纳入价格趋势追踪」即可开始记录。'
                    : '未找到匹配的商品或店铺。'}
                </p>
              </div>
            ) : (
              <div className="ws-trend-grid">
                {filteredSeries.map((it) => {
                  const isAllTimeLow = it.history.length >= 2 && it.current_value <= it.min_value
                  const delta = it.delta_pct ?? 0
                  const dropped = delta < -0.05 || isAllTimeLow
                  return (
                    <article key={it.key} className={`ws-trend-card${isAllTimeLow ? ' is-atl' : ''}`}>
                      <div className="ws-trend-top">
                        <div className="ws-trend-title-wrap">
                          {it.url ? (
                            <a href={it.url} target="_blank" rel="noopener noreferrer" className="ws-trend-title">
                              {it.title} <ExternalLinkIcon size={11} />
                            </a>
                          ) : (
                            <strong className="ws-trend-title">{it.title}</strong>
                          )}
                          <div className="ws-trend-badges">
                            {it.shop && <span className="ws-tag">{it.shop}</span>}
                            {isAllTimeLow && <span className="ws-tag ws-tag--green">破史低</span>}
                            {Math.abs(delta) >= 0.05 && (
                              <span className={`ws-tag ${delta < 0 ? 'ws-tag--green' : 'ws-tag--orange'}`}>
                                {delta > 0 ? `+${delta.toFixed(1)}%` : `${delta.toFixed(1)}%`}
                              </span>
                            )}
                          </div>
                        </div>
                        <button
                          type="button"
                          className="ws-btn ws-btn--danger ws-btn--sm"
                          disabled={busy === `del_series_${it.key}`}
                          onClick={() => void handleDeleteSeries(it.key)}
                        >
                          删除
                        </button>
                      </div>

                      <div className="ws-trend-body">
                        <div className="ws-trend-price-col">
                          <div className="ws-trend-current">{formatPrice(it.current_value, it.unit)}</div>
                          <div className="ws-trend-stats">
                            <span>史低 {formatPrice(it.min_value, it.unit)}</span>
                            <span>最高 {formatPrice(it.max_value, it.unit)}</span>
                          </div>
                          <div className="ws-hint ws-mono">
                            {it.history.length} 次采样 · {formatTime(it.last_seen)}
                          </div>
                        </div>
                        <Sparkline points={it.history} dropped={dropped} />
                      </div>
                    </article>
                  )
                })}
              </div>
            )}
          </section>
        )}

        {/* Precision Telemetry Footer */}
        <footer className="ws-footer-bar">
          <span>ASTRORDER WEB SENTINEL // BRAUN ET66 PRECISION WORKBENCH</span>
          <span>
            ENDPOINT: {serverOrigin} · BRIDGE: {overview?.extension_online ? 'CONNECTED' : 'STANDBY'}
          </span>
        </footer>
      </div>

      {/* Native <dialog> Screenshot Lightbox (closedby="any" + pointer-bounds fallback) */}
      <dialog
        ref={lightboxDialogRef}
        className="ws-lightbox-dialog"
        {...({ closedby: 'any' } as Record<string, string>)}
        onCancel={() => setLightboxUrl(null)}
        onClose={() => setLightboxUrl(null)}
        onClick={(e) => {
          if ('closedBy' in HTMLDialogElement.prototype) return
          const dlg = lightboxDialogRef.current
          if (!dlg || e.target !== dlg) return
          const r = dlg.getBoundingClientRect()
          if (e.clientX < r.left || e.clientX > r.right || e.clientY < r.top || e.clientY > r.bottom) {
            setLightboxUrl(null)
          }
        }}
      >
        <div className="ws-lightbox-head">
          <span>网页哨兵捕获画面预览</span>
          <button
            type="button"
            className="ws-btn ws-btn--icon ws-btn--sm"
            aria-label="关闭截图预览"
            onClick={() => setLightboxUrl(null)}
          >
            <CloseIcon size={14} />
          </button>
        </div>
        {lightboxUrl && (
          <div className="ws-lightbox-body">
            <img src={lightboxUrl} alt="网页哨兵截图预览" />
          </div>
        )}
      </dialog>
    </div>
  )
}
