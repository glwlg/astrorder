import { useCallback, useEffect, useMemo, useState } from 'react'
import { useLocation } from 'react-router-dom'
import type { AstrorderPluginContext } from '@astrorder/sdk'
import type { WebSentinelApi } from './api'
import { CopyIcon, DownloadIcon, ExternalLinkIcon, RefreshIcon, SentinelRadarIcon } from './icons'
import type { ActionOutcome, EventRecord, OverviewResponse, TrackedItem } from './types'

interface Props {
  ctx: AstrorderPluginContext
  api: WebSentinelApi
  embedded?: boolean
}

type SentinelTab = 'setup' | 'events' | 'trends'

const SOURCE_META: Record<string, { label: string; tone: string }> = {
  dom: { label: 'DOM 变更', tone: 'blue' },
  xhr: { label: '接口 JSON', tone: 'violet' },
  scheduled: { label: '后台巡检', tone: 'teal' },
  scrape: { label: '翻页采集', tone: 'blue' },
  clip: { label: '快捷投喂', tone: 'slate' },
  auth_expired: { label: '登录态过期', tone: 'orange' },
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
  const num = Number.isFinite(val) ? (Math.abs(val - Math.round(val)) < 0.005 ? String(Math.round(val)) : val.toFixed(2)) : '0'
  const u = (unit || '¥').trim()
  if (u === '¥' || u === '$' || u === '€') return `${u}${num}`
  return u ? `${num} ${u}` : num
}

function Sparkline({ points, dropped }: { points: { value: number }[]; dropped: boolean }) {
  if (!points || points.length === 0) return null
  const width = 220
  const height = 52
  const padX = 6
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
  const stroke = dropped ? '#2f8f6b' : '#3b6fd8'
  const last = coords[coords.length - 1]
  return (
    <svg className="ws-sparkline" viewBox={`0 0 ${width} ${height}`} preserveAspectRatio="none" aria-hidden="true">
      <path d={areaPath} fill={dropped ? 'rgba(47, 143, 107, 0.14)' : 'rgba(59, 111, 216, 0.12)'} />
      <path d={linePath} fill="none" stroke={stroke} strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" />
      <circle cx={last.x} cy={last.y} r="3.5" fill={stroke} />
    </svg>
  )
}

export function WebSentinelPage({ ctx, api, embedded }: Props) {
  const location = useLocation()
  const [overview, setOverview] = useState<OverviewResponse | null>(null)
  const [series, setSeries] = useState<TrackedItem[]>([])
  const [seriesQuery, setSeriesQuery] = useState('')
  const [loading, setLoading] = useState(true)
  const [busy, setBusy] = useState<string | null>(null)
  const [tab, setTab] = useState<SentinelTab>(() => {
    const params = new URLSearchParams(location.search || (typeof window !== 'undefined' ? window.location.search : ''))
    const t = params.get('tab')
    if (t === 'trends') return 'trends'
    return t === 'events' || params.has('event') ? 'events' : 'setup'
  })
  const [focusedEventId, setFocusedEventId] = useState<string | null>(() => {
    const params = new URLSearchParams(location.search || (typeof window !== 'undefined' ? window.location.search : ''))
    return params.get('event')
  })
  const [revealedToken, setRevealedToken] = useState<string>('')
  const [testCreateTodo, setTestCreateTodo] = useState(true)
  const [testPushIM, setTestPushIM] = useState(false)
  const [lightboxUrl, setLightboxUrl] = useState<string | null>(null)
  const [botWorkspace, setBotWorkspace] = useState<string>('')

  useEffect(() => {
    const params = new URLSearchParams(location.search)
    const wantedTab = params.get('tab')
    const wantedEvent = params.get('event')
    if (wantedTab === 'trends') {
      setTab('trends')
    } else if (wantedTab === 'events' || wantedEvent) {
      setTab('events')
      if (wantedEvent) setFocusedEventId(wantedEvent)
    } else if (wantedTab === 'setup') {
      setTab('setup')
    }
  }, [location.search])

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

  const load = useCallback(async (silent = false) => {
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
  }, [api, ctx.ui, loadSeries])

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
        rule_name: 'OA 待审批测试提醒',
        create_todo: testCreateTodo,
        push_im: testPushIM,
      })
      await load(true)
      setTab('events')
      ctx.ui.notify('已发送模拟 OA 审批事件，请查看灵动岛与捕获记录', 'success')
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
  const filteredSeries = useMemo(() => {
    const q = seriesQuery.trim().toLowerCase()
    if (!q) return series
    return series.filter((it) =>
      it.title.toLowerCase().includes(q) || (it.shop || '').toLowerCase().includes(q),
    )
  }, [series, seriesQuery])

  return (
    <div className={`ws-page${embedded ? ' ws-page--embedded' : ''}`}>
      <div className="ws-container">
        {/* Header Bar */}
        <header className="ws-header">
          <div className="ws-header-left">
            <div className="ws-badge-icon">
              <img
                src="/ui-icons/web-sentinel.webp"
                alt=""
                width={32}
                height={32}
                onError={(e) => { (e.currentTarget as HTMLImageElement).style.display = 'none' }}
              />
            </div>
            <div>
              <div className="ws-title-row">
                <h1 className="ws-title">网页哨兵</h1>
                <span className={`ws-status-pill ${overview?.token_configured ? 'is-ready' : 'is-idle'}`}>
                  <span className="ws-dot" />
                  {overview?.token_configured ? '桥接就绪' : '待配对'}
                </span>
                <span
                  className={`ws-status-pill ${overview?.extension_online ? 'is-online' : 'is-idle'}`}
                  title={overview?.extension_last_seen ? `最近心跳：${formatTime(overview.extension_last_seen)}` : '打开浏览器插件即可建立双向遥控连接'}
                >
                  <span className="ws-dot" />
                  {overview?.extension_online
                    ? `扩展在线${tabCount > 0 ? ` · ${tabCount} 标签页` : ''}`
                    : '扩展待连'}
                </span>
              </div>
              <p className="ws-subtitle">
                AI 一句话配置 · API 协议百倍直采 · 断点续采与详情钻取 · 价格趋势史低预警 · 内置网页哨兵专才 Bot
              </p>
            </div>
          </div>

          <div className="ws-header-actions">
            <div className="ws-tabs" role="tablist">
              <button
                type="button"
                role="tab"
                aria-selected={tab === 'setup'}
                className={`ws-tab-btn${tab === 'setup' ? ' is-active' : ''}`}
                onClick={() => setTab('setup')}
              >
                配对与安装
              </button>
              <button
                type="button"
                role="tab"
                aria-selected={tab === 'events'}
                className={`ws-tab-btn${tab === 'events' ? ' is-active' : ''}`}
                onClick={() => setTab('events')}
              >
                捕获记录
                {events.length > 0 && <span className="ws-tab-count">{events.length}</span>}
              </button>
              <button
                type="button"
                role="tab"
                aria-selected={tab === 'trends'}
                className={`ws-tab-btn${tab === 'trends' ? ' is-active' : ''}`}
                onClick={() => setTab('trends')}
              >
                价格与趋势
                {(overview?.tracked_series_count ?? series.length) > 0 && (
                  <span className="ws-tab-count ws-tab-count--green">
                    {overview?.tracked_series_count ?? series.length}
                  </span>
                )}
              </button>
            </div>
            <button
              type="button"
              className="ws-btn ws-btn--ghost"
              onClick={() => void load()}
              disabled={loading}
            >
              <RefreshIcon size={14} />
              刷新
            </button>
          </div>
        </header>

        {/* Recessed Telemetry KPI Strip */}
        <section className="ws-kpi-strip" aria-label="运行指标">
          <div className="ws-kpi-cell">
            <span className="ws-kpi-label">今日捕获</span>
            <strong className="ws-kpi-value">{stats?.today_events ?? 0}</strong>
          </div>
          <div className="ws-kpi-cell">
            <span className="ws-kpi-label">Agent 触发</span>
            <strong className="ws-kpi-value ws-kpi-value--blue">{stats?.agent_runs ?? 0}</strong>
          </div>
          <div className="ws-kpi-cell">
            <span className="ws-kpi-label">写入待我决策</span>
            <strong className="ws-kpi-value ws-kpi-value--green">{stats?.todos_created ?? 0}</strong>
          </div>
          <div className="ws-kpi-cell">
            <span className="ws-kpi-label">IM 推送</span>
            <strong className="ws-kpi-value ws-kpi-value--teal">{stats?.im_pushes ?? 0}</strong>
          </div>
          <div className="ws-kpi-cell">
            <span className="ws-kpi-label">趋势追踪项</span>
            <strong className="ws-kpi-value ws-kpi-value--orange">
              {overview?.tracked_series_count ?? series.length}
            </strong>
          </div>
        </section>

        {tab === 'setup' ? (
          <div className="ws-grid">
            {/* Pairing Card */}
            <section className="ws-card">
              <div className="ws-card-head">
                <div>
                  <h2 className="ws-card-title">1. 插件连接与配对密钥</h2>
                  <p className="ws-card-desc">
                    仅允许浏览器扩展（<code>chrome-extension://</code>）携带配对 Token 访问专用桥接通道，不影响星序主站安全边界。
                  </p>
                </div>
              </div>

              <div className="ws-field">
                <label className="ws-label">星序服务地址（填入插件「连接与设置」）</label>
                <div className="ws-copy-row">
                  <code className="ws-code-well">{serverOrigin}</code>
                  <button
                    type="button"
                    className="ws-btn ws-btn--secondary"
                    onClick={() => void copyText(serverOrigin, '星序服务地址')}
                  >
                    <CopyIcon /> 复制地址
                  </button>
                </div>
              </div>

              <div className="ws-field">
                <label className="ws-label">配对 Token（Pairing Token）</label>
                {overview?.token_configured ? (
                  <>
                    <div className="ws-copy-row">
                      <code className="ws-code-well ws-code-well--token">
                        {revealedToken || overview.token_preview || 'wsnt_••••••••'}
                      </code>
                      {revealedToken ? (
                        <button
                          type="button"
                          className="ws-btn ws-btn--primary"
                          onClick={() => void copyText(revealedToken, '配对 Token')}
                        >
                          <CopyIcon /> 复制 Token
                        </button>
                      ) : (
                        <button
                          type="button"
                          className="ws-btn ws-btn--primary"
                          disabled={busy === 'reveal'}
                          onClick={() => void handleRevealToken()}
                        >
                          显示并复制
                        </button>
                      )}
                    </div>
                    <div className="ws-inline-actions">
                      <span className="ws-hint">
                        签发时间：{formatTime(overview.token_created_at)}
                      </span>
                      <div className="ws-btn-group">
                        <button
                          type="button"
                          className="ws-btn ws-btn--ghost"
                          disabled={busy === 'rotate'}
                          onClick={() => void handleRotateToken()}
                        >
                          轮换新 Token
                        </button>
                        <button
                          type="button"
                          className="ws-btn ws-btn--danger-ghost"
                          disabled={busy === 'revoke'}
                          onClick={() => void handleRevokeToken()}
                        >
                          吊销
                        </button>
                      </div>
                    </div>
                  </>
                ) : (
                  <div className="ws-empty-well">
                    <p>尚未生成浏览器插件配对密钥。点击下方按钮一键签发专用 Token。</p>
                    <button
                      type="button"
                      className="ws-btn ws-btn--primary"
                      disabled={busy === 'ensure'}
                      onClick={() => void handleEnsureToken()}
                    >
                      立即生成配对 Token
                    </button>
                  </div>
                )}
              </div>
            </section>

            {/* Install Chrome/Edge Extension Card */}
            <section className="ws-card">
              <div className="ws-card-head">
                <div>
                  <h2 className="ws-card-title">2. 安装 Chrome / Edge 浏览器插件</h2>
                  <p className="ws-card-desc">
                    支持 AI 一句话配采集、API 协议直采、二级详情页钻取、IndexedDB 断点续采与 OA 待审批 Diff 监控。
                  </p>
                </div>
              </div>

              <ol className="ws-steps">
                <li>
                  打开浏览器地址栏访问 <code>chrome://extensions</code>（Edge 访问 <code>edge://extensions</code>），打开右上角<strong>「开发者模式」</strong>。
                </li>
                <li>
                  点击<strong>「加载已解压的扩展程序」</strong>，直接选择下方插件构建目录（或先下载 ZIP 解压后加载）。
                </li>
                <li>
                  点击工具栏的<strong>「星序网页哨兵」</strong>图标展开侧边栏，在「设置」填入上方地址和 Token，即可让 AI 帮您自动嗅探与抓取！
                </li>
              </ol>

              {overview?.extension_unpacked_path && (
                <div className="ws-field">
                  <label className="ws-label">本地插件目录（已解压可直接加载）</label>
                  <div className="ws-copy-row">
                    <code className="ws-code-well">{overview.extension_unpacked_path}</code>
                    <button
                      type="button"
                      className="ws-btn ws-btn--secondary"
                      onClick={() => void copyText(overview.extension_unpacked_path!, '插件目录路径')}
                    >
                      <CopyIcon /> 复制路径
                    </button>
                  </div>
                </div>
              )}

              <div className="ws-install-footer">
                {overview?.extension_zip_ready ? (
                  <a
                    className="ws-btn ws-btn--primary"
                    href={api.extensionZipUrl()}
                    download="astrorder-web-sentinel-extension.zip"
                  >
                    <DownloadIcon /> 下载插件压缩包 (.zip)
                  </a>
                ) : (
                  <span className="ws-hint">请先执行 <code>node scripts/build-web-sentinel-ext.mjs</code> 构建插件包。</span>
                )}
              </div>
            </section>

            {/* Builtin Plugin-Injected Specialist Bot Card */}
            {botInfo && (
              <section className="ws-card ws-card--full ws-bot-card">
                <div className="ws-card-head">
                  <div>
                    <div className="ws-title-row">
                      <h2 className="ws-card-title">3. 内置专属 Bot：{botInfo.name}</h2>
                      <span className="ws-pill ws-pill--blue">slug: {botInfo.slug}</span>
                      <span className="ws-pill ws-pill--teal">随网页哨兵插件启停</span>
                    </div>
                    <p className="ws-card-desc">
                      {botInfo.description || '随插件自动注入的专属 Agent Bot，可直接遥控已连接的浏览器标签页完成嗅探、翻页采集、数据清洗与价格比对。'}
                    </p>
                  </div>
                  <button
                    type="button"
                    className="ws-btn ws-btn--secondary"
                    onClick={() => ctx.ui.navigate('/bots')}
                  >
                    前往 Bot 工作室 →
                  </button>
                </div>

                <div className="ws-field">
                  <label className="ws-label">
                    Bot 工作区项目路径（默认使用系统临时目录，修改后插件关闭再开启仍会保留）
                  </label>
                  <div className="ws-copy-row">
                    <input
                      type="text"
                      className="ws-input"
                      value={botWorkspace}
                      onChange={(e) => setBotWorkspace(e.target.value)}
                      placeholder={botInfo.default_workspace || '输入本地目录路径'}
                    />
                    <button
                      type="button"
                      className="ws-btn ws-btn--primary"
                      disabled={busy === 'bot_ws' || botWorkspace.trim() === botInfo.workspace}
                      onClick={() => void handleSaveBotWorkspace()}
                    >
                      {busy === 'bot_ws' ? '保存中…' : '保存路径'}
                    </button>
                    {botInfo.default_workspace && botInfo.workspace !== botInfo.default_workspace && (
                      <button
                        type="button"
                        className="ws-btn ws-btn--ghost"
                        disabled={busy === 'bot_ws'}
                        onClick={() => void handleSaveBotWorkspace(botInfo.default_workspace)}
                      >
                        恢复临时目录
                      </button>
                    )}
                  </div>
                  <span className="ws-hint">
                    当前生效路径：<code>{botInfo.workspace}</code>
                    {botInfo.default_agent_id ? ` · 默认执行 Agent：${botInfo.default_agent_id}` : ''}
                  </span>
                </div>
              </section>
            )}

            {/* Quick Pipeline Self-Test Card */}
            <section className="ws-card ws-card--full">
              <div className="ws-card-head">
                <div>
                  <h2 className="ws-card-title">{botInfo ? '4' : '3'}. 端到端通道自检（模拟 OA 新审批）</h2>
                  <p className="ws-card-desc">
                    不打开浏览器插件即可验证星序后端的「待我决策入箱」「灵动岛通知」和「微信/钉钉/Telegram 转发」是否畅通。
                  </p>
                </div>
                <button
                  type="button"
                  className="ws-btn ws-btn--accent"
                  disabled={busy === 'test'}
                  onClick={() => void handleSendTest()}
                >
                  <SentinelRadarIcon size={15} />
                  {busy === 'test' ? '触发中…' : '发送模拟 OA 审批事件'}
                </button>
              </div>
              <div className="ws-test-toggles">
                <label className="ws-check">
                  <input
                    type="checkbox"
                    checked={testCreateTodo}
                    onChange={(e) => setTestCreateTodo(e.target.checked)}
                  />
                  <span>同步写入「待我决策」个人待办（高优先级 · 今日到期）</span>
                </label>
                <label className="ws-check">
                  <input
                    type="checkbox"
                    checked={testPushIM}
                    onChange={(e) => setTestPushIM(e.target.checked)}
                  />
                  <span>同步转发至默认 IM 通道（微信 / 钉钉 / Telegram）</span>
                </label>
              </div>
            </section>
          </div>
        ) : tab === 'events' ? (
          /* Live Captured Events Timeline */
          <section className="ws-card">
            <div className="ws-card-head">
              <div>
                <h2 className="ws-card-title">最近捕获与触发记录</h2>
                <p className="ws-card-desc">
                  展示浏览器哨兵上报的网页元素 Diff、接口数据变动、登录态过期提醒与快捷投喂。新事件到达时自动实时刷新。
                </p>
              </div>
              {events.length > 0 && (
                <button
                  type="button"
                  className="ws-btn ws-btn--danger-ghost"
                  disabled={busy === 'clear'}
                  onClick={() => void handleClearEvents()}
                >
                  清空记录
                </button>
              )}
            </div>

            {events.length === 0 ? (
              <div className="ws-empty-well">
                <p>暂无捕获记录。可在「配对与安装」发送模拟测试，或在浏览器插件中圈选公司 OA 待审批列表。</p>
              </div>
            ) : (
              <div className="ws-event-list">
                {events.map((ev: EventRecord) => {
                  const meta = SOURCE_META[ev.source] || { label: ev.source, tone: 'slate' }
                  return (
                    <article
                      key={ev.id}
                      className={`ws-event-item${ev.auth_expired ? ' is-auth-alert' : ''}${focusedEventId === ev.id ? ' is-focused' : ''}`}
                    >
                      <div className="ws-event-top">
                        <div className="ws-event-title-group">
                          <span className={`ws-pill ws-pill--${meta.tone}`}>{meta.label}</span>
                          <strong className="ws-event-rule">{ev.rule_name}</strong>
                          <span className="ws-event-time">{formatTime(ev.timestamp)}</span>
                        </div>
                        {ev.page_url && (
                          <a
                            href={ev.page_url}
                            target="_blank"
                            rel="noopener noreferrer"
                            className="ws-page-link"
                          >
                            {ev.page_title || ev.page_url}
                            <ExternalLinkIcon />
                          </a>
                        )}
                      </div>

                      <p className="ws-event-summary">{ev.summary}</p>

                      {(ev.diff?.added_items?.length || ev.diff?.removed_items?.length) ? (
                        <div className="ws-diff-box">
                          {ev.diff?.added_items?.map((item, idx) => (
                            <div key={`add-${idx}`} className="ws-diff-line is-added">+ {item}</div>
                          ))}
                          {ev.diff?.removed_items?.map((item, idx) => (
                            <div key={`rem-${idx}`} className="ws-diff-line is-removed">- {item}</div>
                          ))}
                        </div>
                      ) : null}

                      {ev.fields && Object.keys(ev.fields).length > 0 && (
                        <div className="ws-fields-grid">
                          {Object.entries(ev.fields).map(([k, v]) => (
                            <span key={k} className="ws-field-chip">
                              <em>{k}</em>: {v}
                            </span>
                          ))}
                        </div>
                      )}

                      {ev.data_file_url && (
                        <div className="ws-shot-wrap">
                          <a
                            href={ev.data_file_url}
                            download={ev.data_file_name || 'scrape-data.json'}
                            className="ws-btn ws-btn--secondary"
                          >
                            <DownloadIcon />
                            下载完整采集数据（{ev.data_file_name || 'data'}{ev.scrape_rows ? ` · ${ev.scrape_rows} 条` : ''}）
                          </a>
                        </div>
                      )}

                      {ev.screenshot_url && (
                        <div className="ws-shot-wrap">
                          <button
                            type="button"
                            className="ws-shot-thumb"
                            onClick={() => setLightboxUrl(ev.screenshot_url!)}
                          >
                            <img src={ev.screenshot_url} alt="网页截图" loading="lazy" />
                          </button>
                        </div>
                      )}

                      {ev.actions && ev.actions.length > 0 && (
                        <div className="ws-outcomes">
                          {ev.actions.map((act: ActionOutcome, idx: number) => (
                            <span
                              key={`${ev.id}-act-${idx}`}
                              className={`ws-outcome ws-outcome--${act.status}`}
                              title={act.error || act.detail}
                            >
                              <strong>{ACTION_LABEL[act.kind] || act.kind}</strong>
                              <span>{act.status === 'error' ? (act.error || '失败') : (act.detail || '完成')}</span>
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
                    </article>
                  )
                })}
              </div>
            )}
          </section>
        ) : (
          /* Price & Metric Time-Series Trend Panel */
          <section className="ws-card">
            <div className="ws-card-head">
              <div>
                <h2 className="ws-card-title">价格与关键指标历史趋势</h2>
                <p className="ws-card-desc">
                  在浏览器插件采集商品或指标后点击「纳入价格趋势追踪」，即可自动沉淀时序走势；创历史新低或单次降幅 ≥ 5% 自动推送灵动岛与 IM 告警。
                </p>
              </div>
              <div className="ws-btn-group">
                <input
                  type="text"
                  className="ws-input ws-input--compact"
                  placeholder="搜索商品标题或店铺…"
                  value={seriesQuery}
                  onChange={(e) => setSeriesQuery(e.target.value)}
                />
                {series.length > 0 && (
                  <button
                    type="button"
                    className="ws-btn ws-btn--danger-ghost"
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
                    ? '暂无追踪中的价格或指标。在 Chrome 插件采集电商列表后，点击「📈 纳入价格趋势追踪」即可开始记录。'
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
                              {it.title} <ExternalLinkIcon />
                            </a>
                          ) : (
                            <strong className="ws-trend-title">{it.title}</strong>
                          )}
                          <div className="ws-trend-badges">
                            {it.shop && <span className="ws-pill ws-pill--slate">{it.shop}</span>}
                            {isAllTimeLow && <span className="ws-pill ws-pill--green">史低</span>}
                            {Math.abs(delta) >= 0.05 && (
                              <span className={`ws-pill ${delta < 0 ? 'ws-pill--green' : 'ws-pill--orange'}`}>
                                {delta > 0 ? `+${delta.toFixed(1)}%` : `${delta.toFixed(1)}%`}
                              </span>
                            )}
                          </div>
                        </div>
                        <button
                          type="button"
                          className="ws-btn ws-btn--danger-ghost ws-btn--xs"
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
                          <div className="ws-hint">
                            {it.history.length} 次采样 · 更新 {formatTime(it.last_seen)}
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
      </div>

      {lightboxUrl && (
        <div
          className="ws-lightbox"
          role="dialog"
          aria-modal="true"
          onClick={() => setLightboxUrl(null)}
        >
          <img src={lightboxUrl} alt="网页哨兵截图预览" />
        </div>
      )}
    </div>
  )
}
