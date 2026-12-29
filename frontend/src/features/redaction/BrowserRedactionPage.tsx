import { useCallback, useEffect, useMemo, useState } from 'react'
import {
  IconAdjustments,
  IconChartBar,
  IconCheck,
  IconEye,
  IconFlask,
  IconPlus,
  IconRefresh,
  IconSearch,
  IconShieldCheck,
  IconShieldOff,
  IconTrash,
  IconWorld,
} from '@tabler/icons-react'
import {
  api,
  type BrowserRedactionConfig,
  type BrowserRedactionCustomTerm,
  type BrowserRedactionEvent,
  type BrowserRedactionSiteRule,
  type BrowserRedactionStatsResponse,
  type BrowserRedactionTestResponse,
  type FileSandboxStatus,
} from '../../api/client'
import './browserRedactionPage.css'

type PageView = 'stats' | 'rules'
type ListViewMode = 'requests' | 'values'
type CategoryFilter = 'all' | 'custom' | 'secret' | 'pii' | 'selector'

const DEFAULT_CONFIG: BrowserRedactionConfig = {
  config_version: 2,
  enabled: true,
  scope: 'model_only',
  render_mode: 'inline',
  show_banner: false,
  builtin_rules: {
    password_inputs: true,
    secrets_and_tokens: true,
    vault_secrets: true,
    phone: true,
    id_card: true,
    bank_card: true,
    email: true,
    private_ip: false,
  },
  custom_terms: [],
  site_rules: [],
}

const TERM_CATEGORY_LABELS: Record<BrowserRedactionCustomTerm['category'], string> = {
  company: '公司数据',
  project: '项目信息',
  person: '人员姓名',
  domain: '内部域名',
  custom: '你的词',
}

const CHANNEL_LABELS: Record<string, string> = {
  'browser.screenshot': '浏览器截图',
  'browser.snapshot': '页面快照',
  'browser.visual_check': '视觉质检',
  'browser.visual_guard': '视觉守卫',
  'browser.run': '自主浏览',
  'browser.page_content': '页面正文',
  'file.sandbox': '文档沙箱',
}

function formatCompactCount(n: number): string {
  if (n >= 10000) {
    return `${(n / 10000).toFixed(1)} 万`
  }
  return n.toLocaleString('zh-CN')
}

function formatClock(ms: number): string {
  if (!ms) return '--:--'
  const d = new Date(ms)
  return `${String(d.getHours()).padStart(2, '0')}:${String(d.getMinutes()).padStart(2, '0')}`
}

function formatDayGroup(ms: number): string {
  const d = new Date(ms)
  const now = new Date()
  const today = new Date(now.getFullYear(), now.getMonth(), now.getDate()).getTime()
  const target = new Date(d.getFullYear(), d.getMonth(), d.getDate()).getTime()
  if (target === today) return '今天'
  if (target === today - 86_400_000) return '昨天'
  return `${d.getFullYear()}-${String(d.getMonth() + 1).padStart(2, '0')}-${String(d.getDate()).padStart(2, '0')}`
}

function categoryGroupTone(group: string): 'custom' | 'secret' | 'pii' | 'selector' {
  if (group === 'secret' || group === 'pii' || group === 'selector') return group
  return 'custom'
}

function categoryLabelTone(label: string): 'custom' | 'secret' | 'pii' | 'selector' {
  if (label.includes('密') || label.includes('机密') || label.includes('凭据') || label.includes('密钥')) {
    return 'secret'
  }
  if (label.includes('手机') || label.includes('身份') || label.includes('银行') || label.includes('邮箱') || label.includes('IP')) {
    return 'pii'
  }
  if (label.includes('元素') || label.includes('整页')) {
    return 'selector'
  }
  return 'custom'
}

export function BrowserRedactionPage() {
  const [view, setView] = useState<PageView>('stats')
  const [days, setDays] = useState<7 | 30>(7)
  const [listMode, setListMode] = useState<ListViewMode>('requests')
  const [category, setCategory] = useState<CategoryFilter>('all')
  const [selectedAgent, setSelectedAgent] = useState('')
  const [selectedDomain, setSelectedDomain] = useState('')
  const [search, setSearch] = useState('')

  const [config, setConfig] = useState<BrowserRedactionConfig>(DEFAULT_CONFIG)
  const [stats, setStats] = useState<BrowserRedactionStatsResponse | null>(null)
  const [loading, setLoading] = useState(true)
  const [saving, setSaving] = useState(false)
  const [error, setError] = useState('')
  const [savedNotice, setSavedNotice] = useState('')

  // Sandbox tester state
  const [testInput, setTestInput] = useState(
    '客户：星海科技有限公司，内部项目 Project-Nebula，联系人 13812345678，邮箱 dev@corp.cn，密钥 sk-proj-demo1234567890abcdef1234',
  )
  const [testing, setTesting] = useState(false)
  const [testResult, setTestResult] = useState<BrowserRedactionTestResponse | null>(null)

  // Add custom terms state
  const [newTermText, setNewTermText] = useState('')
  const [newTermCategory, setNewTermCategory] = useState<BrowserRedactionCustomTerm['category']>('company')
  const [newTermIsRegex, setNewTermIsRegex] = useState(false)
  const [newTermLabel, setNewTermLabel] = useState('')

  // Add site rule state
  const [newSiteHost, setNewSiteHost] = useState('')
  const [newSiteSelectors, setNewSiteSelectors] = useState('')
  const [newSiteFullPage, setNewSiteFullPage] = useState(false)
  const [newSiteDisabled, setNewSiteDisabled] = useState(false)
  const [confirmClear, setConfirmClear] = useState(false)

  // File redaction sandbox (Rust FUSE) state
  const [sandboxStatus, setSandboxStatus] = useState<FileSandboxStatus | null>(null)
  const [sandboxBusy, setSandboxBusy] = useState(false)
  const [newSandboxSource, setNewSandboxSource] = useState('')
  const [newSandboxNote, setNewSandboxNote] = useState('')

  const loadSandboxStatus = useCallback(async () => {
    if (typeof api.getBrowserRedactionSandboxStatus !== 'function') return
    try {
      const st = await api.getBrowserRedactionSandboxStatus()
      if (st) setSandboxStatus(st)
    } catch {
      // Optional local FUSE capability
    }
  }, [])

  const loadConfig = useCallback(async () => {
    try {
      const cfg = await api.getBrowserRedactionConfig()
      if (cfg) setConfig(cfg)
    } catch (err) {
      setError(err instanceof Error ? err.message : '加载脱敏配置失败')
    }
  }, [])

  const loadStats = useCallback(async () => {
    try {
      const res = await api.getBrowserRedactionStats({
        days,
        agent_id: selectedAgent || undefined,
        category,
        domain: selectedDomain || undefined,
        search: search.trim() || undefined,
        limit: 120,
      })
      setStats(res)
      setError('')
    } catch (err) {
      setError(err instanceof Error ? err.message : '加载脱敏统计失败')
    } finally {
      setLoading(false)
    }
  }, [days, selectedAgent, category, selectedDomain, search])

  useEffect(() => {
    void loadConfig()
    void loadSandboxStatus()
  }, [loadConfig, loadSandboxStatus])

  useEffect(() => {
    void loadStats()
  }, [loadStats])

  // Real-time SSE live refresh whenever a browser screenshot/snapshot is inspected
  useEffect(() => {
    let timer: number | null = null
    const onLiveUpdate = () => {
      if (timer) window.clearTimeout(timer)
      timer = window.setTimeout(() => {
        void loadStats()
        void loadConfig()
      }, 180)
    }
    window.addEventListener('astrorder:browser-redaction-updated', onLiveUpdate)
    return () => {
      if (timer) window.clearTimeout(timer)
      window.removeEventListener('astrorder:browser-redaction-updated', onLiveUpdate)
    }
  }, [loadStats, loadConfig])

  const persistConfig = useCallback(async (next: BrowserRedactionConfig, message = '脱敏配置已保存并立即生效') => {
    setSaving(true)
    setError('')
    setSavedNotice('')
    try {
      const saved = await api.saveBrowserRedactionConfig(next)
      setConfig(saved)
      setSavedNotice(message)
      window.setTimeout(() => setSavedNotice(''), 2600)
      void loadStats()
    } catch (err) {
      setError(err instanceof Error ? err.message : '保存脱敏配置失败')
    } finally {
      setSaving(false)
    }
  }, [loadStats])

  const handleToggleEnabled = () => {
    const next = { ...config, enabled: !config.enabled }
    void persistConfig(next, next.enabled ? '已开启浏览器自动脱敏' : '已暂停浏览器自动脱敏')
  }

  const handleAddCustomTerms = () => {
    const lines = newTermText
      .split(/[\r\n]+/)
      .map((l) => l.trim())
      .filter(Boolean)
    if (lines.length === 0) return

    const existingSet = new Set(config.custom_terms.map((t) => `${t.category}:${t.pattern.toLowerCase()}`))
    const added: BrowserRedactionCustomTerm[] = []
    for (const line of lines) {
      const key = `${newTermCategory}:${line.toLowerCase()}`
      if (existingSet.has(key)) continue
      existingSet.add(key)
      added.push({
        id: `term_${Date.now()}_${Math.random().toString(36).slice(2, 7)}`,
        pattern: line,
        category: newTermCategory,
        label: newTermLabel.trim() || TERM_CATEGORY_LABELS[newTermCategory],
        is_regex: newTermIsRegex,
        case_sensitive: false,
        enabled: true,
      })
    }
    if (added.length === 0) {
      setSavedNotice('词条已存在于词库中')
      return
    }
    setNewTermText('')
    setNewTermLabel('')
    void persistConfig(
      { ...config, custom_terms: [...added, ...config.custom_terms] },
      `已添加 ${added.length} 条敏感词到「你的词」`,
    )
  }

  const handleToggleTerm = (id: string) => {
    const nextTerms = config.custom_terms.map((t) => (t.id === id ? { ...t, enabled: !t.enabled } : t))
    void persistConfig({ ...config, custom_terms: nextTerms }, '词条状态已更新')
  }

  const handleDeleteTerm = (id: string) => {
    const nextTerms = config.custom_terms.filter((t) => t.id !== id)
    void persistConfig({ ...config, custom_terms: nextTerms }, '已移除词条')
  }

  const handleAddSiteRule = () => {
    const host = newSiteHost.trim().toLowerCase()
    if (!host) return
    const selectors = newSiteSelectors
      .split(/[,，\n]+/)
      .map((s) => s.trim())
      .filter(Boolean)
    const rule: BrowserRedactionSiteRule = {
      id: `site_${Date.now()}_${Math.random().toString(36).slice(2, 7)}`,
      host_pattern: host,
      selectors,
      full_page_mask: newSiteFullPage,
      disabled: newSiteDisabled,
      enabled: true,
    }
    setNewSiteHost('')
    setNewSiteSelectors('')
    setNewSiteFullPage(false)
    setNewSiteDisabled(false)
    void persistConfig({ ...config, site_rules: [rule, ...config.site_rules] }, `已添加站点规则 ${host}`)
  }

  const handleToggleSiteRule = (id: string) => {
    const nextSites = config.site_rules.map((s) => (s.id === id ? { ...s, enabled: !s.enabled } : s))
    void persistConfig({ ...config, site_rules: nextSites }, '站点规则状态已更新')
  }

  const handleDeleteSiteRule = (id: string) => {
    const nextSites = config.site_rules.filter((s) => s.id !== id)
    void persistConfig({ ...config, site_rules: nextSites }, '已删除站点规则')
  }

  const handleRunTest = async () => {
    if (!testInput.trim()) return
    setTesting(true)
    setError('')
    try {
      const res = await api.testBrowserRedaction({ text: testInput, config })
      setTestResult(res)
    } catch (err) {
      setError(err instanceof Error ? err.message : '脱敏试测失败')
    } finally {
      setTesting(false)
    }
  }

  const handleClearEvents = async () => {
    try {
      await api.clearBrowserRedactionEvents()
      setConfirmClear(false)
      setSavedNotice('已清空历史脱敏统计记录')
      void loadStats()
    } catch (err) {
      setError(err instanceof Error ? err.message : '清空统计记录失败')
    }
  }

  // Group chronological events by day label ("今天" / "昨天" / "YYYY-MM-DD")
  const groupedEvents = useMemo(() => {
    const groups: Array<{ day: string; items: BrowserRedactionEvent[] }> = []
    const byDay = new Map<string, BrowserRedactionEvent[]>()
    for (const ev of stats?.events ?? []) {
      const day = formatDayGroup(ev.created_at_ms)
      let bucket = byDay.get(day)
      if (!bucket) {
        bucket = []
        byDay.set(day, bucket)
        groups.push({ day, items: bucket })
      }
      bucket.push(ev)
    }
    return groups
  }, [stats?.events])

  const dailySeries = stats?.daily_series ?? []
  const maxDaily = Math.max(1, ...dailySeries.map((d) => d.redacted))
  const flowSources = (stats?.flow_sources ?? []).slice(0, 4)
  const flowTargets = (stats?.flow_targets ?? []).slice(0, 4)
  const catCounts = stats?.category_counts ?? { all: 0, custom: 0, secret: 0, pii: 0, selector: 0 }

  return (
    <div className="brd-root">
      {/* Top view navigation */}
      <header className="brd-topbar">
        <div className="brd-topbar-left">
          <div className="brd-view-tabs" role="tablist" aria-label="隐私脱敏视图">
            <button
              type="button"
              role="tab"
              aria-selected={view === 'stats'}
              className={`brd-view-tab${view === 'stats' ? ' is-active' : ''}`}
              onClick={() => setView('stats')}
            >
              <IconChartBar size={15} aria-hidden="true" />
              <span>脱敏统计</span>
            </button>
            <button
              type="button"
              role="tab"
              aria-selected={view === 'rules'}
              className={`brd-view-tab${view === 'rules' ? ' is-active' : ''}`}
              onClick={() => setView('rules')}
            >
              <IconAdjustments size={15} aria-hidden="true" />
              <span>规则与词库</span>
              {config.custom_terms.length > 0 && (
                <span className="brd-tab-badge">{config.custom_terms.length}</span>
              )}
            </button>
          </div>
          <span className={`brd-status-pill${config.enabled ? ' is-on' : ' is-off'}`}>
            {config.enabled ? <IconShieldCheck size={13} aria-hidden="true" /> : <IconShieldOff size={13} aria-hidden="true" />}
            <span>
              {config.enabled
                ? config.scope === 'all'
                  ? '全局脱敏中（含镜像）'
                  : '对模型自动脱敏中（镜像保原图）'
                : '自动脱敏已暂停'}
            </span>
          </span>
        </div>

        <div className="brd-topbar-right">
          {savedNotice && (
            <span className="brd-toast-ok" role="status">
              <IconCheck size={13} aria-hidden="true" />
              {savedNotice}
            </span>
          )}
          <button
            type="button"
            className="brd-ghost-btn"
            onClick={() => {
              void loadStats()
              void loadConfig()
            }}
            aria-label="刷新脱敏数据"
          >
            <IconRefresh size={14} aria-hidden="true" />
            <span>刷新</span>
          </button>
        </div>
      </header>

      {error && (
        <div className="brd-error-banner" role="alert">
          {error}
        </div>
      )}

      {view === 'stats' ? (
        <div className="brd-stack">
          {/* Magpie-inspired Hero Overview Card */}
          <section className="brd-hero" aria-label="脱敏统计概览">
            <div className="brd-hero-head">
              <div>
                <h2 className="brd-hero-title">没让模型看到的</h2>
                <p className="brd-hero-sub">
                  每张发给模型的浏览器截图与页面快照都在本机完成文字标签替换，原图保留在本机镜像预览
                </p>
              </div>
              <div className="brd-hero-actions">
                <button
                  type="button"
                  className="brd-link-btn"
                  onClick={handleToggleEnabled}
                  disabled={saving}
                >
                  {config.enabled ? '暂停脱敏' : '立即开启'}
                </button>
                <button
                  type="button"
                  className="brd-link-btn"
                  onClick={() => setView('rules')}
                >
                  管理公司词库
                </button>
                <div className="brd-day-switch" role="group" aria-label="统计周期">
                  <button
                    type="button"
                    className={`brd-day-btn${days === 7 ? ' is-active' : ''}`}
                    aria-pressed={days === 7}
                    onClick={() => setDays(7)}
                  >
                    7 天
                  </button>
                  <button
                    type="button"
                    className={`brd-day-btn${days === 30 ? ' is-active' : ''}`}
                    aria-pressed={days === 30}
                    onClick={() => setDays(30)}
                  >
                    30 天
                  </button>
                </div>
              </div>
            </div>

            <div className="brd-hero-grid">
              {/* Left: Big Counter + Sub-metrics + Daily Bar Chart */}
              <div className="brd-hero-metrics">
                <div className="brd-big-num">
                  {loading && !stats ? '—' : (stats?.total_redacted ?? 0).toLocaleString('zh-CN')}
                </div>
                <div className="brd-big-unit">处已脱敏</div>
                <div className="brd-sub-metrics">
                  <span><strong>{stats?.unique_values ?? 0}</strong> 不同的值</span>
                  <span><strong>{stats?.total_checked ?? 0}</strong> 次检查</span>
                  <span><strong>{stats?.hit_requests ?? 0}</strong> 次命中</span>
                </div>
                <div className="brd-sub-metrics is-secondary">
                  <span>截图替换 <strong>{stats?.screenshot_hits ?? 0}</strong></span>
                  <span>快照替换 <strong>{stats?.text_hits ?? 0}</strong></span>
                  <span>文档沙箱 <strong>{stats?.file_hits ?? 0}</strong></span>
                  <span>保护来源 <strong>{stats?.protected_domains ?? 0}</strong></span>
                </div>

                {/* Daily mini bar chart */}
                <div className="brd-mini-bars" aria-label={`最近 ${days} 天脱敏趋势`}>
                  <div className="brd-bars-track">
                    {dailySeries.slice(-14).map((pt, idx, arr) => {
                      const pct = pt.redacted > 0 ? Math.max(14, Math.round((pt.redacted / maxDaily) * 100)) : 6
                      const isToday = idx === arr.length - 1
                      return (
                        <div
                          key={pt.date}
                          className={`brd-bar-col${isToday ? ' is-today' : ''}${pt.redacted === 0 ? ' is-zero' : ''}`}
                          title={`${pt.label}：脱敏 ${pt.redacted} 处（检查 ${pt.checked} 次）`}
                        >
                          <div className="brd-bar-fill" style={{ height: `${pct}%` }} />
                        </div>
                      )
                    })}
                  </div>
                  <div className="brd-bars-axis">
                    <span>{dailySeries.length > 0 ? dailySeries[Math.max(0, dailySeries.length - 14)].label : ''}</span>
                    <span className="is-today">今天</span>
                  </div>
                </div>
              </div>

              {/* Center: Curved Ribbon Flow Visualization through Local Astrorder Shield */}
              <div className="brd-flow-stage" aria-label="本机脱敏流向示意图">
                <div className="brd-flow-col brd-flow-left">
                  {(flowSources.length > 0
                    ? flowSources
                    : [
                        { id: 'Antigravity', label: 'Antigravity', hits: 0, checked: 0, hit_requests: 0 },
                        { id: 'Codex', label: 'Codex', hits: 0, checked: 0, hit_requests: 0 },
                        { id: 'Hermes Agent', label: 'Hermes Agent', hits: 0, checked: 0, hit_requests: 0 },
                      ]
                  ).map((src) => (
                    <button
                      key={src.id}
                      type="button"
                      className={`brd-flow-node${selectedAgent === src.label ? ' is-selected' : ''}`}
                      onClick={() => setSelectedAgent((cur) => (cur === src.label ? '' : src.label))}
                      title={`按 ${src.label} 筛选`}
                    >
                      <span className="brd-node-dot is-src" aria-hidden="true" />
                      <span className="brd-node-body">
                        <span className="brd-node-name">{src.label}</span>
                        <span className="brd-node-count">{formatCompactCount(src.hits)}</span>
                      </span>
                    </button>
                  ))}
                </div>

                <div className="brd-flow-canvas" aria-hidden="true">
                  <svg viewBox="0 0 320 148" className="brd-flow-svg" preserveAspectRatio="none">
                    <defs>
                      <linearGradient id="brdRibbonGrad" x1="0%" y1="0%" x2="100%" y2="0%">
                        <stop offset="0%" stopColor="var(--brd-indigo)" stopOpacity="0.18" />
                        <stop offset="50%" stopColor="var(--brd-indigo)" stopOpacity="0.52" />
                        <stop offset="100%" stopColor="var(--brd-teal)" stopOpacity="0.28" />
                      </linearGradient>
                    </defs>
                    {/* Soft layered convergence strands mirroring Magpie's visual shield */}
                    {[18, 36, 54, 74, 94, 112, 130].map((y, idx) => (
                      <path
                        key={`l-${idx}`}
                        d={`M 0 ${y} C 76 ${y}, 102 74, 160 74`}
                        fill="none"
                        stroke="url(#brdRibbonGrad)"
                        strokeWidth={idx === 3 ? '2.2' : '1.25'}
                        className="brd-flow-strand"
                      />
                    ))}
                    {[20, 42, 64, 84, 106, 128].map((y, idx) => (
                      <path
                        key={`r-${idx}`}
                        d={`M 160 74 C 218 74, 244 ${y}, 320 ${y}`}
                        fill="none"
                        stroke="url(#brdRibbonGrad)"
                        strokeWidth={idx === 2 ? '2.2' : '1.25'}
                        className="brd-flow-strand"
                      />
                    ))}
                    <line x1="160" y1="8" x2="160" y2="140" stroke="var(--brd-indigo)" strokeOpacity="0.24" strokeDasharray="3 4" />
                    {/* Subtle animated dots on main strands */}
                    <circle cx="52" cy="40" r="2.2" className="brd-flow-particle p1" />
                    <circle cx="96" cy="96" r="2" className="brd-flow-particle p2" />
                    <circle cx="222" cy="60" r="2.2" className="brd-flow-particle p3" />
                  </svg>
                  <div className={`brd-shield-hub${config.enabled ? ' is-active' : ''}`}>
                    {config.enabled ? <IconShieldCheck size={20} /> : <IconShieldOff size={20} />}
                  </div>
                  <div className="brd-shield-caption">星序在这台电脑上脱敏</div>
                </div>

                <div className="brd-flow-col brd-flow-right">
                  {(flowTargets.length > 0
                    ? flowTargets
                    : [
                        { id: 'browser.screenshot', label: '浏览器截图', hits: 0, checked: 0, hit_requests: 0 },
                        { id: 'browser.snapshot', label: '页面快照', hits: 0, checked: 0, hit_requests: 0 },
                        { id: 'browser.visual_check', label: '视觉质检', hits: 0, checked: 0, hit_requests: 0 },
                      ]
                  ).map((tgt) => (
                    <div key={tgt.id} className="brd-flow-node is-right">
                      <span className="brd-node-dot is-tgt" aria-hidden="true" />
                      <span className="brd-node-body">
                        <span className="brd-node-name">{tgt.label}</span>
                        <span className="brd-node-count is-indigo">{formatCompactCount(tgt.hits)}</span>
                      </span>
                    </div>
                  ))}
                </div>
              </div>
            </div>

            {/* Bottom agent & domain summary cards strip */}
            {((stats?.agent_cards?.length ?? 0) > 0 || (stats?.domain_cards?.length ?? 0) > 0) && (
              <div className="brd-cards-strip">
                {(stats?.agent_cards ?? []).slice(0, 4).map((card) => (
                  <button
                    key={`a-${card.id}`}
                    type="button"
                    className={`brd-source-card${selectedAgent === card.label ? ' is-selected' : ''}`}
                    onClick={() => setSelectedAgent((cur) => (cur === card.label ? '' : card.label))}
                  >
                    <span className="brd-source-icon" aria-hidden="true">
                      <IconShieldCheck size={14} />
                    </span>
                    <span className="brd-source-meta">
                      <span className="brd-source-name">{card.label}</span>
                      <span className="brd-source-stat">
                        检查了 {card.checked} 次 · {card.hit_requests > 0 ? `${card.hit_requests} 次有脱敏` : '没有要脱敏的'}
                      </span>
                    </span>
                  </button>
                ))}
                {(stats?.domain_cards ?? []).slice(0, 4).map((card) => (
                  <button
                    key={`d-${card.id}`}
                    type="button"
                    className={`brd-source-card${selectedDomain === card.label ? ' is-selected' : ''}`}
                    onClick={() => setSelectedDomain((cur) => (cur === card.label ? '' : card.label))}
                  >
                    <span className="brd-source-icon is-domain" aria-hidden="true">
                      <IconWorld size={14} />
                    </span>
                    <span className="brd-source-meta">
                      <span className="brd-source-name">{card.label}</span>
                      <span className="brd-source-stat">
                        检查了 {card.checked} 次 · {card.hit_requests > 0 ? `${card.hit_requests} 次有脱敏` : '未命中敏感词'}
                      </span>
                    </span>
                  </button>
                ))}
              </div>
            )}
          </section>

          {/* Magpie-inspired Collapsible Explanation + Live Replacement Sandbox */}
          <details className="brd-demo-card">
            <summary className="brd-demo-summary">
              <span className="brd-demo-icon" aria-hidden="true">
                <IconFlask size={16} />
              </span>
              <span className="brd-demo-copy">
                <span className="brd-demo-title">文字替换原理与实时试测</span>
                <span className="brd-demo-desc">
                  发给模型前将敏感词原地替换为 [REDACTED:CORP#1] 等明确标签，让 Agent 清晰知道已脱敏且不误判页面异常
                </span>
              </span>
              <span className="brd-demo-hint">点击试测</span>
            </summary>
            <div className="brd-demo-body">
              <div className="brd-test-row">
                <textarea
                  className="brd-textarea"
                  rows={2}
                  value={testInput}
                  onChange={(e) => setTestInput(e.target.value)}
                  placeholder="粘贴包含公司名、项目代号、手机号、密钥的文本来试测脱敏替换效果…"
                  aria-label="脱敏试测样本文本"
                />
                <button
                  type="button"
                  className="brd-primary-btn"
                  disabled={testing || !testInput.trim()}
                  onClick={() => void handleRunTest()}
                >
                  <IconEye size={14} aria-hidden="true" />
                  <span>{testing ? '试测中…' : '预览替换效果'}</span>
                </button>
              </div>
              {testResult && (
                <div className="brd-test-result">
                  <div className="brd-test-col">
                    <div className="brd-field-label">发给 Agent 的脱敏文本与告知说明</div>
                    <pre className="brd-code-box">{testResult.redacted_text}</pre>
                    {testResult.summary?.notice && (
                      <div className="brd-agent-notice">{testResult.summary.notice}</div>
                    )}
                  </div>
                  {testResult.preview_image && (
                    <div className="brd-test-col">
                      <div className="brd-field-label">截图内文字标签替换实景效果（本机 Go 像素渲染）</div>
                      <img
                        src={testResult.preview_image}
                        alt="浏览器截图文字标签脱敏效果预览"
                        className="brd-preview-img"
                      />
                    </div>
                  )}
                </div>
              )}
            </div>
          </details>

          {/* Logs & Value Aggregation Panel */}
          <section className="brd-logs-section" aria-label="脱敏明细记录">
            <div className="brd-filter-bar">
              <div className="brd-filter-left">
                <div className="brd-seg-group" role="group" aria-label="明细视图模式">
                  <button
                    type="button"
                    className={`brd-seg-btn${listMode === 'requests' ? ' is-active' : ''}`}
                    aria-pressed={listMode === 'requests'}
                    onClick={() => setListMode('requests')}
                  >
                    按请求
                  </button>
                  <button
                    type="button"
                    className={`brd-seg-btn${listMode === 'values' ? ' is-active' : ''}`}
                    aria-pressed={listMode === 'values'}
                    onClick={() => setListMode('values')}
                  >
                    按值
                  </button>
                </div>
                <span className="brd-live-indicator">
                  <span className="brd-live-dot" aria-hidden="true" />
                  实时
                </span>
              </div>

              <div className="brd-filter-right">
                <select
                  className="brd-select"
                  aria-label="按智能体筛选"
                  value={selectedAgent}
                  onChange={(e) => setSelectedAgent(e.target.value)}
                >
                  <option value="">所有智能体</option>
                  {(stats?.agents ?? []).map((a) => (
                    <option key={a} value={a}>{a}</option>
                  ))}
                </select>
                <select
                  className="brd-select"
                  aria-label="按站点域名筛选"
                  value={selectedDomain}
                  onChange={(e) => setSelectedDomain(e.target.value)}
                >
                  <option value="">所有站点</option>
                  {(stats?.domains ?? []).map((d) => (
                    <option key={d} value={d}>{d}</option>
                  ))}
                </select>
                <label className="brd-search-wrap">
                  <IconSearch size={14} aria-hidden="true" />
                  <input
                    type="search"
                    className="brd-search-input"
                    value={search}
                    onChange={(e) => setSearch(e.target.value)}
                    placeholder="查找脱敏占位符或域名"
                    aria-label="查找脱敏占位符或域名"
                  />
                </label>
                {(stats?.total_checked ?? 0) > 0 && (
                  confirmClear ? (
                    <span className="brd-confirm-inline">
                      <button type="button" className="brd-danger-btn" onClick={() => void handleClearEvents()}>
                        确认清空
                      </button>
                      <button type="button" className="brd-ghost-btn" onClick={() => setConfirmClear(false)}>
                        取消
                      </button>
                    </span>
                  ) : (
                    <button
                      type="button"
                      className="brd-ghost-btn"
                      onClick={() => setConfirmClear(true)}
                      title="清空历史脱敏统计记录"
                    >
                      <IconTrash size={13} aria-hidden="true" />
                    </button>
                  )
                )}
              </div>
            </div>

            {/* Category filter pills */}
            <div className="brd-cat-pills" role="group" aria-label="按敏感类别筛选">
              {([
                ['all', '全部', catCounts.all ?? 0],
                ['custom', '你的词', catCounts.custom ?? 0],
                ['secret', '机密', catCounts.secret ?? 0],
                ['pii', '规则', catCounts.pii ?? 0],
                ['selector', '页面元素', catCounts.selector ?? 0],
              ] as const).map(([key, label, count]) => (
                <button
                  key={key}
                  type="button"
                  className={`brd-cat-pill is-${key}${category === key ? ' is-active' : ''}`}
                  aria-pressed={category === key}
                  onClick={() => setCategory(key)}
                >
                  {key !== 'all' && <span className={`brd-cat-dot is-${key}`} aria-hidden="true" />}
                  <span>{label}</span>
                  <span className="brd-cat-num">{formatCompactCount(count)}</span>
                </button>
              ))}
            </div>

            {/* View A: Chronological Request List */}
            {listMode === 'requests' ? (
              groupedEvents.length === 0 ? (
                <div className="brd-empty-state">
                  <IconShieldCheck size={28} aria-hidden="true" />
                  <p>当前周期内还没有浏览器脱敏记录</p>
                  <span>
                    当 Agent 调用浏览器截图、页面快照或视觉质检时，星序会自动在此实时记录每一次检查与脱敏统计。你可以先在上方「规则与词库」录入公司名、项目代号等「你的词」。
                  </span>
                </div>
              ) : (
                <div className="brd-day-groups">
                  {groupedEvents.map((grp) => (
                    <div key={grp.day} className="brd-day-group">
                      <div className="brd-day-label">{grp.day}</div>
                      <div className="brd-log-list">
                        {grp.items.map((ev) => {
                          const catEntries = Object.entries(ev.categories || {})
                          return (
                            <details key={ev.id} className="brd-log-item">
                              <summary className="brd-log-summary">
                                <span className="brd-log-time">{formatClock(ev.created_at_ms)}</span>
                                <span className="brd-log-route">
                                  <strong>{ev.agent_name || 'Astrorder'}</strong>
                                  <span className="brd-arrow" aria-hidden="true">→</span>
                                  <span>{CHANNEL_LABELS[ev.channel] || ev.channel}</span>
                                </span>
                                <span className="brd-log-domain" title={ev.url}>
                                  {ev.domain || ev.title || '本地页面'}
                                </span>
                                <span className="brd-log-tags">
                                  {catEntries.length === 0 ? (
                                    <span className="brd-tag is-clean">无敏感内容</span>
                                  ) : (
                                    catEntries.slice(0, 4).map(([label, cnt]) => (
                                      <span key={label} className={`brd-tag is-${categoryLabelTone(label)}`}>
                                        <span className="brd-tag-dot" aria-hidden="true" />
                                        {label} ×{cnt}
                                      </span>
                                    ))
                                  )}
                                </span>
                                <span className={`brd-log-total${ev.hit_count > 0 ? ' is-hit' : ''}`}>
                                  {ev.hit_count}
                                </span>
                              </summary>
                              <div className="brd-log-detail">
                                <div className="brd-detail-meta">
                                  <span>页面：{ev.title || '无标题'}</span>
                                  <span className="brd-detail-url">{ev.url || '—'}</span>
                                </div>
                                {ev.items.length > 0 ? (
                                  <div className="brd-item-chips">
                                    {ev.items.map((it) => (
                                      <div key={`${it.placeholder}-${it.value_hash}`} className={`brd-item-chip is-${categoryGroupTone(it.category_group)}`}>
                                        <code>{it.placeholder}</code>
                                        <span className="brd-chip-preview">{it.value_preview}</span>
                                        <span className="brd-chip-rule">{it.rule_name} ×{it.count}</span>
                                      </div>
                                    ))}
                                  </div>
                                ) : (
                                  <p className="brd-detail-empty">本次检查未命中任何敏感规则，截图/快照安全放行。</p>
                                )}
                              </div>
                            </details>
                          )
                        })}
                      </div>
                    </div>
                  ))}
                </div>
              )
            ) : (
              /* View B: Aggregated by Value */
              (stats?.value_groups?.length ?? 0) === 0 ? (
                <div className="brd-empty-state">
                  <IconShieldCheck size={28} aria-hidden="true" />
                  <p>暂无按值聚合的脱敏记录</p>
                  <span>命中敏感词后，将在此按脱敏占位符汇总累计拦截次数与来源站点（不落盘敏感原文）。</span>
                </div>
              ) : (
                <div className="brd-val-list">
                  {(stats?.value_groups ?? []).map((vg) => (
                    <div key={`${vg.category}-${vg.value_hash}`} className="brd-val-row">
                      <code className={`brd-val-ph is-${categoryGroupTone(vg.category_group)}`}>{vg.placeholder}</code>
                      <span className="brd-val-preview">{vg.value_preview}</span>
                      <span className={`brd-tag is-${categoryGroupTone(vg.category_group)}`}>
                        <span className="brd-tag-dot" aria-hidden="true" />
                        {vg.category_label}
                      </span>
                      <span className="brd-val-rule">{vg.rule_name}</span>
                      <span className="brd-val-domains">
                        {vg.domains?.slice(0, 2).join(', ') || '—'}
                      </span>
                      <span className="brd-val-hits">
                        <strong>{vg.total_hits}</strong> 次（{vg.request_count} 请求）
                      </span>
                    </div>
                  ))}
                </div>
              )
            )}
          </section>
        </div>
      ) : (
        /* Rules & Custom Company Wordbook Configuration View */
        <div className="brd-stack">
          {/* Policy Card */}
          <section className="brd-card" aria-label="核心脱敏策略">
            <div className="brd-card-head">
              <div>
                <h3 className="brd-card-title">核心脱敏策略</h3>
                <p className="brd-card-desc">控制脱敏作用范围与截图替换样式，保存后对下一次浏览器截图和快照立即生效。</p>
              </div>
              <label className="brd-switch-label">
                <input
                  type="checkbox"
                  checked={config.enabled}
                  onChange={handleToggleEnabled}
                  disabled={saving}
                />
                <span>{config.enabled ? '已开启自动脱敏' : '已关闭'}</span>
              </label>
            </div>

            <div className="brd-policy-grid">
              <div className="brd-policy-group">
                <div className="brd-field-label">生效范围</div>
                <div className="brd-radio-cards">
                  <button
                    type="button"
                    className={`brd-radio-card${config.scope === 'model_only' ? ' is-active' : ''}`}
                    aria-pressed={config.scope === 'model_only'}
                    onClick={() => void persistConfig({ ...config, scope: 'model_only' })}
                  >
                    <strong>仅对模型/Agent 脱敏（推荐）</strong>
                    <span>发给 AI 的截图、视觉质检、页面快照全部自动脱敏；你在星序镜像面板看到的仍是清晰原图。</span>
                  </button>
                  <button
                    type="button"
                    className={`brd-radio-card${config.scope === 'all' ? ' is-active' : ''}`}
                    aria-pressed={config.scope === 'all'}
                    onClick={() => void persistConfig({ ...config, scope: 'all' })}
                  >
                    <strong>全局脱敏（含镜像预览）</strong>
                    <span>连星序浏览器镜像预览也同步显示脱敏后的画面，适合投屏、录屏或共享屏幕防窥。</span>
                  </button>
                </div>
              </div>

              <div className="brd-policy-group">
                <div className="brd-field-label">截图替换样式</div>
                <div className="brd-radio-cards">
                  <button
                    type="button"
                    className={`brd-radio-card${config.render_mode === 'inline' ? ' is-active' : ''}`}
                    aria-pressed={config.render_mode === 'inline'}
                    onClick={() => void persistConfig({ ...config, render_mode: 'inline' })}
                  >
                    <strong>原地原字数替换（推荐）</strong>
                    <span>直接沿用页面原字体与排版原地替换（如 郭路伟→脱敏词、4字→脱敏脱敏、手机号→13000001111、英文对应英文词），不加边框色块也不遮挡布局。</span>
                  </button>
                  <button
                    type="button"
                    className={`brd-radio-card${config.render_mode === 'label' ? ' is-active' : ''}`}
                    aria-pressed={config.render_mode === 'label'}
                    onClick={() => void persistConfig({ ...config, render_mode: 'label' })}
                  >
                    <strong>清晰文字标签胶囊</strong>
                    <span>原地绘制 [REDACTED:CORP#1] 等标签胶囊，明确标注脱敏实体编号。</span>
                  </button>
                  <button
                    type="button"
                    className={`brd-radio-card${config.render_mode === 'mask' ? ' is-active' : ''}`}
                    aria-pressed={config.render_mode === 'mask'}
                    onClick={() => void persistConfig({ ...config, render_mode: 'mask' })}
                  >
                    <strong>纯色块遮罩</strong>
                    <span>使用深色不透明色块遮挡敏感区域，仍在返回 JSON 中告知 Agent 脱敏明细。</span>
                  </button>
                </div>
              </div>
            </div>

            <label className="brd-checkbox-row">
              <input
                type="checkbox"
                checked={config.show_banner}
                onChange={(e) => void persistConfig({ ...config, show_banner: e.target.checked })}
              />
              <span>截图顶部外扩提示条（默认关闭；开启后在图片顶部外扩窄边声明已脱敏，不遮挡页面内容；关闭时仍通过 JSON 告知 Agent）</span>
            </label>
          </section>

          {/* Custom Company Wordbook ("你的词") */}
          <section className="brd-card" aria-label="公司数据与你的词词库">
            <div className="brd-card-head">
              <div>
                <h3 className="brd-card-title">公司数据与自定义词库（「你的词」）</h3>
                <p className="brd-card-desc">
                  录入公司全称/简称、客户名、内部项目代号、人名、内网系统名或自定义正则，支持每行一个批量粘贴导入。
                </p>
              </div>
            </div>

            <div className="brd-add-term-box">
              <textarea
                className="brd-textarea"
                rows={3}
                value={newTermText}
                onChange={(e) => setNewTermText(e.target.value)}
                placeholder={'每行输入一个敏感词，例如：\n某某科技股份有限公司\n内部代号-Phoenix\n张三'}
                aria-label="批量输入公司敏感词"
              />
              <div className="brd-add-controls">
                <select
                  className="brd-select"
                  value={newTermCategory}
                  onChange={(e) => setNewTermCategory(e.target.value as BrowserRedactionCustomTerm['category'])}
                  aria-label="敏感词分类"
                >
                  <option value="company">公司数据 ([REDACTED:CORP#N])</option>
                  <option value="project">项目信息 ([REDACTED:PROJ#N])</option>
                  <option value="person">人员姓名 ([REDACTED:PERSON#N])</option>
                  <option value="domain">内部域名 ([REDACTED:DOMAIN#N])</option>
                  <option value="custom">自定义词 ([REDACTED:WORD#N])</option>
                </select>
                <input
                  type="text"
                  className="brd-input"
                  value={newTermLabel}
                  onChange={(e) => setNewTermLabel(e.target.value)}
                  placeholder="规则备注名（可选）"
                  aria-label="规则备注名"
                />
                <label className="brd-checkbox-inline">
                  <input
                    type="checkbox"
                    checked={newTermIsRegex}
                    onChange={(e) => setNewTermIsRegex(e.target.checked)}
                  />
                  <span>正则</span>
                </label>
                <button
                  type="button"
                  className="brd-primary-btn"
                  disabled={saving || !newTermText.trim()}
                  onClick={handleAddCustomTerms}
                >
                  <IconPlus size={14} aria-hidden="true" />
                  <span>添加到词库</span>
                </button>
              </div>
            </div>

            {config.custom_terms.length === 0 ? (
              <p className="brd-muted-note">尚未添加自定义公司词条。添加后，网页截图与 DOM 快照中的对应文字都会被自动替换为带编号的占位符。</p>
            ) : (
              <div className="brd-term-list">
                {config.custom_terms.map((term) => (
                  <div key={term.id} className={`brd-term-row${term.enabled ? '' : ' is-disabled'}`}>
                    <input
                      type="checkbox"
                      checked={term.enabled}
                      onChange={() => handleToggleTerm(term.id)}
                      aria-label={`启用词条 ${term.pattern}`}
                    />
                    <span className="brd-term-pattern">{term.pattern}</span>
                    <span className="brd-tag is-custom">
                      {TERM_CATEGORY_LABELS[term.category] || '你的词'}
                      {term.is_regex ? ' · 正则' : ''}
                    </span>
                    <button
                      type="button"
                      className="brd-icon-danger"
                      onClick={() => handleDeleteTerm(term.id)}
                      aria-label={`删除词条 ${term.pattern}`}
                    >
                      <IconTrash size={14} aria-hidden="true" />
                    </button>
                  </div>
                ))}
              </div>
            )}
          </section>

          {/* Built-in Secrets & PII Rules */}
          <section className="brd-card" aria-label="内置机密与个人隐私规则">
            <div className="brd-card-head">
              <div>
                <h3 className="brd-card-title">内置机密与个人隐私规则</h3>
                <p className="brd-card-desc">默认启用零/极低误报规则（身份证与银行卡均带校验算法，不会误伤普通订单号）。</p>
              </div>
            </div>
            <div className="brd-builtin-grid">
              {([
                ['password_inputs', '密码输入框与验证码', '自动遮盖 password / 银行卡 / 一次性验证码输入框', 'secret'],
                ['secrets_and_tokens', 'API Key / Token / 私钥 / JWT', '识别 sk-、ghp_、AKIA、Bearer、JWT 与数据库密码串', 'secret'],
                ['vault_secrets', '联动星序密钥库 (Secret Vault)', '本机内存比对已托管密文，绝不落盘或打印原文', 'secret'],
                ['phone', '中国大陆手机号', '精准边界匹配 11 位手机号，替换为 [REDACTED:PHONE#N]', 'pii'],
                ['id_card', '身份证号（含校验位）', '18 位居民身份证含权重模 11 校验，避免误伤长数字', 'pii'],
                ['bank_card', '银行卡号（含 Luhn 校验）', '16–19 位卡号通过 Luhn 校验后替换', 'pii'],
                ['email', '电子邮箱地址', '替换为 [REDACTED:EMAIL#N]', 'pii'],
                ['private_ip', '内网 IP 地址（可选）', '保护 10.x / 172.16-31.x / 192.168.x 生产内网地址', 'pii'],
              ] as const).map(([key, title, desc, tone]) => (
                <label key={key} className={`brd-rule-toggle is-${tone}`}>
                  <input
                    type="checkbox"
                    checked={config.builtin_rules[key]}
                    onChange={(e) =>
                      void persistConfig({
                        ...config,
                        builtin_rules: { ...config.builtin_rules, [key]: e.target.checked },
                      })
                    }
                  />
                  <span>
                    <strong>{title}</strong>
                    <small>{desc}</small>
                  </span>
                </label>
              ))}
            </div>
          </section>

          {/* Per-Site CSS Selector & Full-Page Protection Rules */}
          <section className="brd-card" aria-label="按站点选择器与整页保护">
            <div className="brd-card-head">
              <div>
                <h3 className="brd-card-title">站点 CSS 选择器与整页保护</h3>
                <p className="brd-card-desc">为公司 OA / ERP / 财务系统指定需要强制脱敏的页面元素，或配置整页保护与白名单放行。</p>
              </div>
            </div>

            <div className="brd-site-add">
              <input
                type="text"
                className="brd-input"
                value={newSiteHost}
                onChange={(e) => setNewSiteHost(e.target.value)}
                placeholder="域名匹配，如 oa.company.com 或 *.internal"
                aria-label="站点域名匹配"
              />
              <input
                type="text"
                className="brd-input"
                value={newSiteSelectors}
                onChange={(e) => setNewSiteSelectors(e.target.value)}
                placeholder="CSS 选择器（逗号分隔），如 .salary-col, [data-field=mobile]"
                aria-label="CSS 选择器列表"
                disabled={newSiteFullPage || newSiteDisabled}
              />
              <div className="brd-site-flags">
                <label className="brd-checkbox-inline">
                  <input
                    type="checkbox"
                    checked={newSiteFullPage}
                    onChange={(e) => {
                      setNewSiteFullPage(e.target.checked)
                      if (e.target.checked) setNewSiteDisabled(false)
                    }}
                  />
                  <span>整页保护</span>
                </label>
                <label className="brd-checkbox-inline">
                  <input
                    type="checkbox"
                    checked={newSiteDisabled}
                    onChange={(e) => {
                      setNewSiteDisabled(e.target.checked)
                      if (e.target.checked) setNewSiteFullPage(false)
                    }}
                  />
                  <span>白名单不脱敏</span>
                </label>
                <button
                  type="button"
                  className="brd-primary-btn"
                  disabled={saving || !newSiteHost.trim()}
                  onClick={handleAddSiteRule}
                >
                  <IconPlus size={14} aria-hidden="true" />
                  <span>添加站点规则</span>
                </button>
              </div>
            </div>

            {config.site_rules.length > 0 && (
              <div className="brd-term-list">
                {config.site_rules.map((sr) => (
                  <div key={sr.id} className={`brd-term-row${sr.enabled ? '' : ' is-disabled'}`}>
                    <input
                      type="checkbox"
                      checked={sr.enabled}
                      onChange={() => handleToggleSiteRule(sr.id)}
                      aria-label={`启用站点规则 ${sr.host_pattern}`}
                    />
                    <span className="brd-term-pattern">{sr.host_pattern}</span>
                    <span className="brd-tag is-selector">
                      {sr.disabled
                        ? '白名单放行'
                        : sr.full_page_mask
                          ? '整页保护'
                          : `${sr.selectors.length} 个选择器`}
                    </span>
                    {sr.selectors.length > 0 && !sr.full_page_mask && !sr.disabled && (
                      <span className="brd-site-sel-preview">{sr.selectors.join(', ')}</span>
                    )}
                    <button
                      type="button"
                      className="brd-icon-danger"
                      onClick={() => handleDeleteSiteRule(sr.id)}
                      aria-label={`删除站点规则 ${sr.host_pattern}`}
                    >
                      <IconTrash size={14} aria-hidden="true" />
                    </button>
                  </div>
                ))}
              </div>
            )}
          </section>

          {/* Rust FUSE Document Redaction Sandbox (txt / md / csv / log / Office OpenXML) */}
          <section className="brd-card" aria-label="文档读取脱敏沙箱">
            <div className="brd-card-head">
              <div>
                <h3 className="brd-card-title">文档读取脱敏沙箱（txt / md / Office）</h3>
                <p className="brd-card-desc">
                  基于 Rust FUSE 虚拟视图拦截文档读取（.txt / .md / .csv / .log / .docx / .xlsx / .pptx），代码文件与 .git 原速直通；共享上方公司词库并自动热更新。
                </p>
              </div>
              <button
                type="button"
                className="brd-link-btn"
                disabled={sandboxBusy}
                onClick={() => void loadSandboxStatus()}
              >
                检测环境
              </button>
            </div>

            <div className="brd-site-flags" style={{ marginBottom: 10 }}>
              <span className={`brd-tag ${sandboxStatus?.binary_found ? 'is-selector' : 'is-secret'}`}>
                {sandboxStatus?.binary_found ? 'Rust 引擎就绪' : '未找到 astrorder-redactfs'}
              </span>
              <span className={`brd-tag ${sandboxStatus?.fuse_available ? 'is-selector' : 'is-secret'}`}>
                {sandboxStatus?.fuse_available ? 'FUSE 可用' : 'FUSE 未就绪'}
              </span>
              <span className={`brd-tag ${sandboxStatus?.bwrap_available ? 'is-custom' : 'is-pii'}`}>
                {sandboxStatus?.bwrap_available ? 'bwrap 透明路径覆盖可用' : 'bwrap 未安装'}
              </span>
            </div>

            <label className="brd-checkbox-row" style={{ marginBottom: 10 }}>
              <input
                type="checkbox"
                checked={config.file_sandbox?.redact_filenames ?? true}
                disabled={saving || sandboxBusy}
                onChange={(e) => {
                  const nextSandbox = {
                    enabled: config.file_sandbox?.enabled ?? true,
                    extensions: config.file_sandbox?.extensions ?? ['txt', 'md', 'markdown', 'csv', 'tsv', 'log', 'docx', 'xlsx', 'pptx'],
                    max_file_mb: config.file_sandbox?.max_file_mb ?? 30,
                    readonly_redacted: config.file_sandbox?.readonly_redacted ?? true,
                    redact_filenames: e.target.checked,
                    mounts: config.file_sandbox?.mounts ?? [],
                  }
                  void persistConfig({ ...config, file_sandbox: nextSandbox })
                }}
              />
              <span>
                <strong>同步脱敏目录名与文件名</strong>（如 <code>公司名/合同-张三.docx</code> → <code>脱敏词/合同-脱敏.docx</code>，仅在沙箱虚拟视图替换，宿主机原名零改动）
              </span>
            </label>

            <div className="brd-site-add">
              <input
                type="text"
                className="brd-input"
                value={newSandboxSource}
                onChange={(e) => setNewSandboxSource(e.target.value)}
                placeholder="需要脱敏保护的文档目录，如 /home/luwei/docs 或 D:\公司资料"
                aria-label="文档沙箱源目录"
              />
              <input
                type="text"
                className="brd-input"
                value={newSandboxNote}
                onChange={(e) => setNewSandboxNote(e.target.value)}
                placeholder="备注说明（可选）"
                aria-label="文档沙箱备注"
              />
              <div className="brd-site-flags">
                <button
                  type="button"
                  className="brd-primary-btn"
                  disabled={sandboxBusy || !sandboxStatus?.supported || !newSandboxSource.trim()}
                  onClick={async () => {
                    if (!newSandboxSource.trim()) return
                    setSandboxBusy(true)
                    setError('')
                    try {
                      const res = await api.mountBrowserRedactionSandbox({
                        source_path: newSandboxSource.trim(),
                        note: newSandboxNote.trim(),
                      })
                      setSandboxStatus(res.status)
                      setConfig(res.config)
                      setNewSandboxSource('')
                      setNewSandboxNote('')
                      setSavedNotice('已开启文档脱敏沙箱挂载')
                      window.setTimeout(() => setSavedNotice(''), 2600)
                    } catch (err) {
                      setError(err instanceof Error ? err.message : '开启文档脱敏挂载失败')
                    } finally {
                      setSandboxBusy(false)
                    }
                  }}
                >
                  <IconPlus size={14} aria-hidden="true" />
                  <span>{sandboxBusy ? '挂载中…' : '开启脱敏挂载'}</span>
                </button>
              </div>
            </div>

            {(sandboxStatus?.mounts?.length ?? 0) > 0 && (
              <div className="brd-term-list">
                {sandboxStatus!.mounts.map((mnt) => (
                  <div key={mnt.id} className="brd-term-row">
                    <span className={`brd-tag ${mnt.mounted ? 'is-selector' : 'is-pii'}`}>
                      {mnt.mounted ? '已挂载保护中' : '未挂载'}
                    </span>
                    <span className="brd-term-pattern">{mnt.source_path}</span>
                    <span className="brd-site-sel-preview" title={mnt.mount_path}>
                      脱敏视图：{mnt.mount_path}
                    </span>
                    <button
                      type="button"
                      className="brd-link-btn"
                      onClick={() => {
                        void navigator.clipboard?.writeText(mnt.mount_path)
                        setSavedNotice('已复制脱敏目录路径')
                        window.setTimeout(() => setSavedNotice(''), 2000)
                      }}
                    >
                      复制路径
                    </button>
                    <button
                      type="button"
                      className="brd-link-btn"
                      disabled={sandboxBusy}
                      onClick={async () => {
                        setSandboxBusy(true)
                        setError('')
                        try {
                          const res = mnt.mounted
                            ? await api.unmountBrowserRedactionSandbox({ id: mnt.id, remove: false })
                            : await api.mountBrowserRedactionSandbox({
                                id: mnt.id,
                                source_path: mnt.source_path,
                                mount_path: mnt.mount_path,
                                note: mnt.note,
                              })
                          setSandboxStatus(res.status)
                          setConfig(res.config)
                        } catch (err) {
                          setError(err instanceof Error ? err.message : '操作文档沙箱失败')
                        } finally {
                          setSandboxBusy(false)
                        }
                      }}
                    >
                      {mnt.mounted ? '卸载' : '挂载'}
                    </button>
                    <button
                      type="button"
                      className="brd-icon-danger"
                      disabled={sandboxBusy}
                      aria-label={`移除文档沙箱 ${mnt.source_path}`}
                      onClick={async () => {
                        setSandboxBusy(true)
                        setError('')
                        try {
                          const res = await api.unmountBrowserRedactionSandbox({ id: mnt.id, remove: true })
                          setSandboxStatus(res.status)
                          setConfig(res.config)
                        } catch (err) {
                          setError(err instanceof Error ? err.message : '移除文档沙箱失败')
                        } finally {
                          setSandboxBusy(false)
                        }
                      }}
                    >
                      <IconTrash size={14} aria-hidden="true" />
                    </button>
                  </div>
                ))}
              </div>
            )}
          </section>
        </div>
      )}
    </div>
  )
}
