import { Modal } from '@mantine/core'
import { IconChevronDown, IconX } from '@tabler/icons-react'
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { useId, useMemo, useState } from 'react'
import { api, type NoosphereSelf, type SelfApprovalMode, type SelfChannelTags, type SelfDelegationRoute, type SelfDelegationTier, type SelfSense } from '../../api/client'
import { ResearchTopic, StudyShelf } from './StudyShelf'
import { TopicFeedback } from './TopicFeedback'
import './noosphereSelf.css'

const SELF_APPROVAL_OPTIONS: ReadonlyArray<{
  value: SelfApprovalMode
  label: string
  hint: string
}> = [
  {
    value: 'read_only',
    label: '只读洞察（仅读不改）',
    hint: '仅阅读授权资料与思考；Codex 强制启用 read-only 沙箱，不改动本地文件。',
  },
  {
    value: 'auto',
    label: '自主工作台（工作区读写 + 星序编排）',
    hint: '允许在专属工作台 noosphere-self/ 内读写原型并通过星序 aoa 洞察与协作；未经本人确认不改动外部生产代码仓。',
  },
  {
    value: 'full_access',
    label: '完全访问（自动读写、执行与编排）',
    hint: '自动放行工具读写、命令执行与星序协作（后台无需人工逐次确认），默认工作目录隔离在 noosphere-self/。',
  },
]

const TOKEN_BUDGET_OPTIONS: ReadonlyArray<{ value: number; label: string }> = [
  { value: 10_000_000, label: '1,000 万 / 天' },
  { value: 30_000_000, label: '3,000 万 / 天' },
  { value: 50_000_000, label: '5,000 万 / 天' },
  { value: 100_000_000, label: '1 亿 / 天（默认）' },
  { value: 200_000_000, label: '2 亿 / 天' },
  { value: 500_000_000, label: '5 亿 / 天' },
  { value: 1_000_000_000, label: '10 亿 / 天' },
]

function formatTokenCount(n?: number): string {
  if (!n || n <= 0) return '0'
  if (n >= 100_000_000) {
    const yi = n / 100_000_000
    return `${Number.isInteger(yi) ? yi : yi.toFixed(1)} 亿`
  }
  if (n >= 10_000) {
    const wan = n / 10_000
    return `${wan >= 100 ? Math.round(wan) : wan.toFixed(1).replace(/\.0$/, '')} 万`
  }
  return n.toLocaleString()
}

const DELEGATION_TIERS: ReadonlyArray<{ tier: SelfDelegationTier; label: string; defaultPurpose: string }> = [
  { tier: 'l1_private', label: 'L1 · 轻量 / 隐私内网', defaultPurpose: '涉密/公司内部资料、日常整理与轻量任务' },
  { tier: 'l2_standard', label: 'L2 · 常规开发 / 调研', defaultPurpose: '中等代码实现、多文件调研与原型脚本' },
  { tier: 'l3_complex', label: 'L3 · 复杂开发 / 攻坚', defaultPurpose: '复杂系统架构、疑难排障与重型开发' },
]

function matchModelPattern(patRaw: string, modelRaw: string): boolean {
  const pat = patRaw.trim().toLowerCase()
  const model = modelRaw.trim().toLowerCase()
  if (!pat || !model) return false
  if (!pat.includes('*') && !pat.includes('?')) return pat === model
  const re = new RegExp('^' + pat.replace(/[.+^${}()|[\]\\]/g, '\\$&').replace(/\*/g, '.*').replace(/\?/g, '.') + '$')
  return re.test(model)
}

function resolveChannelTrust(
  agentId: string,
  agentKind: string,
  model: string,
  tags?: SelfChannelTags,
): 'self_hosted' | 'masked_gateway' | 'external' {
  if (model && (tags?.self_hosted_models ?? []).some(p => matchModelPattern(p, model))) {
    return 'self_hosted'
  }
  const map = tags?.agent_masked ?? {}
  if (agentId && Object.hasOwn(map, agentId)) {
    return map[agentId] ? 'masked_gateway' : 'external'
  }
  const k = agentKind.toLowerCase()
  if (k === 'codex' || k === 'codex-ssh') return 'masked_gateway'
  return 'external'
}

function trustBadgeInfo(trust: 'self_hosted' | 'masked_gateway' | 'external'): { text: string; isGold: boolean } {
  if (trust === 'self_hosted') return { text: '自建模型 · 不出域', isGold: true }
  if (trust === 'masked_gateway') return { text: '脱敏网关', isGold: false }
  return { text: '外部通道（外派前脱敏）', isGold: false }
}

async function fetchSelfAgentModels(agentId: string, connectionId?: string) {
  const res = await api.getSessions(agentId)
  const conn = connectionId || 'local'
  const probe = res.items.find(s => (s.connection_id || 'local') === conn) || res.items[0]
  if (!probe?.id) return []
  const models = await api.getSessionModels(probe.id, agentId)
  return models.items || []
}

type SelfAgentOption = NonNullable<NoosphereSelf['available_agents']>[number]

function DelegationRouteRow({
  tierMeta,
  route,
  agents,
  channelTags,
  disabled,
  onChange,
}: {
  tierMeta: { tier: SelfDelegationTier; label: string; defaultPurpose: string }
  route?: SelfDelegationRoute
  agents: SelfAgentOption[]
  channelTags?: SelfChannelTags
  disabled: boolean
  onChange: (next: SelfDelegationRoute) => void
}) {
  const aid = route?.agent_id ?? ''
  const agentMeta = agents.find(a => a.id === aid)
  const isAgy = (agentMeta?.kind || '').toLowerCase() === 'antigravity'
  const modelsQuery = useQuery({
    queryKey: ['astrorder', 'noosphere', 'self-agent-models', aid, agentMeta?.connection_id || ''],
    queryFn: () => fetchSelfAgentModels(aid, agentMeta?.connection_id),
    enabled: Boolean(aid),
    staleTime: 60_000,
    retry: false,
  })
  const items = modelsQuery.data ?? []
  const currentModelKey = route?.model ? JSON.stringify([route.provider ?? '', route.model]) : ''
  const trust = aid ? resolveChannelTrust(aid, agentMeta?.kind ?? '', route?.model ?? '', channelTags) : null
  const badge = trust ? trustBadgeInfo(trust) : null

  return (
    <div className="ns-kv-box" style={{ display: 'flex', flexDirection: 'column', gap: 8 }}>
      <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center', gap: 8, flexWrap: 'wrap' }}>
        <strong style={{ fontSize: 13 }}>{tierMeta.label}</strong>
        {badge ? (
          <span className={`ns-pill${badge.isGold ? ' is-gold' : ''}`}>{badge.text}</span>
        ) : (
          <span className="ns-meta-time">未指定（按需自由选择）</span>
        )}
      </div>
      <div style={{ display: 'grid', gridTemplateColumns: 'repeat(auto-fit, minmax(150px, 1fr))', gap: 8 }}>
        <select
          className="ns-select"
          aria-label={`${tierMeta.label} Agent`}
          disabled={disabled}
          value={aid}
          onChange={e => onChange({
            tier: tierMeta.tier,
            label: tierMeta.label,
            agent_id: e.currentTarget.value,
            provider: '',
            model: '',
            effort: '',
            purpose: route?.purpose || tierMeta.defaultPurpose,
          })}
        >
          <option value="">不指定 Agent</option>
          {agents.map(a => {
            const masked = resolveChannelTrust(a.id, a.kind, '', channelTags) === 'masked_gateway'
            return (
              <option key={a.id} value={a.id}>
                {a.name} ({a.kind}{masked ? ' · 脱敏' : ''})
              </option>
            )
          })}
        </select>

        {aid && (
          <select
            className="ns-select"
            aria-label={`${tierMeta.label} 模型`}
            disabled={disabled}
            value={currentModelKey}
            onChange={e => {
              const val = e.currentTarget.value
              if (!val) {
                onChange({ ...route, tier: tierMeta.tier, label: tierMeta.label, agent_id: aid, provider: '', model: '', purpose: route?.purpose || tierMeta.defaultPurpose })
                return
              }
              const [prov, mdl] = JSON.parse(val) as [string, string]
              onChange({ ...route, tier: tierMeta.tier, label: tierMeta.label, agent_id: aid, provider: prov, model: mdl, effort: isAgy ? '' : (route?.effort ?? ''), purpose: route?.purpose || tierMeta.defaultPurpose })
            }}
          >
            <option value="">{modelsQuery.isLoading ? '读取模型中…' : '沿用 Agent 默认模型'}</option>
            {items.map(item => {
              const k = JSON.stringify([item.provider || '', item.model])
              return <option key={k} value={k}>{item.label || item.model}</option>
            })}
            {currentModelKey && !items.some(item => JSON.stringify([item.provider || '', item.model]) === currentModelKey) && (
              <option value={currentModelKey}>{route?.model}</option>
            )}
          </select>
        )}

        {aid && !isAgy && (
          <select
            className="ns-select"
            aria-label={`${tierMeta.label} 思考深度`}
            disabled={disabled}
            value={route?.effort ?? ''}
            onChange={e => onChange({
              ...route,
              tier: tierMeta.tier,
              label: tierMeta.label,
              agent_id: aid,
              effort: e.currentTarget.value,
              purpose: route?.purpose || tierMeta.defaultPurpose,
            })}
          >
            {AGENT_EFFORT_OPTIONS.map(opt => (
              <option key={opt.value} value={opt.value}>{opt.label}</option>
            ))}
          </select>
        )}
      </div>
      <span className="ns-hint" style={{ margin: 0 }}>{route?.purpose || tierMeta.defaultPurpose}</span>
    </div>
  )
}

const AGENT_EFFORT_OPTIONS: ReadonlyArray<{ value: string; label: string }> = [
  { value: '', label: '沿用默认' },
  { value: 'low', label: '低 (low)' },
  { value: 'medium', label: '中 (medium)' },
  { value: 'high', label: '高 (high)' },
  { value: 'xhigh', label: '超高 (xhigh)' },
  { value: 'max', label: '极限 (max)' },
]

const HTTP_EFFORT_OPTIONS: ReadonlyArray<{ value: string; label: string }> = [
  { value: '', label: '沿用供应商默认' },
  { value: 'none', label: '关闭思考 (none)' },
  { value: 'low', label: '低 (low)' },
  { value: 'medium', label: '中 (medium)' },
  { value: 'high', label: '高 (high)' },
]

const senseOptions: [SelfSense, string][] = [
  ['projects', '项目名称和近 14 天的会话状态统计'],
  ['todos', '已关联项目的待办标题、优先级、状态和日期'],
  ['meetings', '已结束的项目会议标题、决议和未完行动项数量'],
  ['calendar', '未来 14 天的日程日期和标题'],
  ['tools', '已挂载的 GitLab、网页哨兵和目录变化待处理状态'],
]

const selfKey = ['astrorder', 'noosphere', 'self'] as const

const ANCHORS = [
  ['ns-sec-self', '01 认识'],
  ['ns-sec-scope', '02 范围'],
  ['ns-sec-rhythm', '03 节律'],
  ['ns-sec-topics', '04 惦记'],
  ['ns-sec-review', '05 反思'],
  ['ns-sec-study', '06 书房'],
] as const

export type SelfChamberSectionKey = 'life' | 'self' | 'study' | 'boundaries'

export function SelfChamber({ triggerClassName = 'noo-realm-pill', label = '心室' }: { triggerClassName?: string; label?: string } = {}) {
  const [opened, setOpened] = useState(false)
  return (
    <>
      <button type="button" className={triggerClassName} aria-haspopup="dialog" onClick={() => setOpened(true)}>
        {label}
      </button>
      <Modal
        opened={opened}
        onClose={() => setOpened(false)}
        withCloseButton={false}
        padding={0}
        size="min(1160px, 94vw)"
        zIndex={3300}
        classNames={{ content: 'ns-modal-content', body: 'ns-modal-body' }}
      >
        {opened && <ChamberControls section="all" onClose={() => setOpened(false)} />}
      </Modal>
    </>
  )
}

export function SelfChamberSection({ section, initialBookId }: { section: SelfChamberSectionKey; initialBookId?: string }) {
  return <ChamberControls section={section} initialBookId={initialBookId} />
}

function ChamberControls({ section, initialBookId, onClose }: { section: 'all' | SelfChamberSectionKey; initialBookId?: string; onClose?: () => void }) {
  const client = useQueryClient()
  const engineId = useId()
  const modelId = useId()
  const effortId = useId()
  const permId = useId()
  const budgetId = useId()
  const limitId = useId()
  const realmId = useId()
  const topicId = useId()
  const hoursId = useId()
  const [selection, setSelection] = useState<string[]>()
  const [senses, setSenses] = useState<SelfSense[]>()
  const [limit, setLimit] = useState('6')
  const [topic, setTopic] = useState('')
  const [realm, setRealm] = useState('')
  const [hours, setHours] = useState('24')
  const [newSelfModel, setNewSelfModel] = useState('')
  const [travelDest, setTravelDest] = useState('')
  const [onlyBookmarkedPostcards, setOnlyBookmarkedPostcards] = useState(false)
  const [previewDream, setPreviewDream] = useState<{ url: string; title: string; day: string; subtitle?: string; whisper?: string } | null>(null)

  const query = useQuery({
    queryKey: selfKey, queryFn: api.getNoosphereSelf, gcTime: 0, retry: false, refetchOnReconnect: 'always',
    refetchInterval: q => {
      const activity = q.state.data?.activity
      if (activity?.running || activity?.sleep?.running || activity?.travel?.running) return 2_000
      return activity?.enabled ? 60_000 : false
    },
  })
  const update = useMutation({
    mutationFn: api.updateNoosphereSelf, networkMode: 'always',
    gcTime: 0,
    retry: false,
    onSuccess: (state, input) => {
      if (input.action === 'remember') setTopic('')
      if (input.action === 'refresh') setRealm('')
      if (input.action === 'propose_goal' || input.action === 'propose_insight') {
        void client.invalidateQueries({ queryKey: ['astrorder', 'noosphere'], predicate: q => q.queryKey.length === 3 && q.queryKey[2] !== 'self' })
      }
      void client.invalidateQueries({ queryKey: ['astrorder', 'noosphere', 'inbox'] })
      setSelection(undefined)
      setSenses(undefined)
      void client.cancelQueries({ queryKey: selfKey })
      client.setQueryData(selfKey, state)
    },
    onError: () => { void query.refetch() },
  })

  const isModal = section === 'all'
  const showBoundariesControls = section === 'boundaries' || isModal
  const activeAgentId = query.data?.activity?.agent_id ?? ''
  const activeAgentMeta = useMemo(
    () => (query.data?.available_agents ?? []).find(a => a.id === activeAgentId),
    [query.data?.available_agents, activeAgentId],
  )
  const agentModelsQuery = useQuery({
    queryKey: ['astrorder', 'noosphere', 'self-agent-models', activeAgentId, activeAgentMeta?.connection_id || ''],
    queryFn: () => fetchSelfAgentModels(activeAgentId, activeAgentMeta?.connection_id),
    enabled: Boolean(showBoundariesControls && query.data?.generation && activeAgentId),
    staleTime: 60_000,
    retry: false,
  })
  const providersQuery = useQuery({
    queryKey: ['astrorder', 'ai-providers'],
    queryFn: api.getAiProviders,
    enabled: Boolean(showBoundariesControls && query.data?.generation && !activeAgentId),
    staleTime: 60_000,
    retry: false,
  })
  const httpModelOptions = useMemo(() => {
    const providers = providersQuery.data?.providers ?? []
    const out: Array<{ key: string; providerId: string; model: string; label: string }> = []
    for (const p of providers) {
      if (!p.enabled || !p.sensitive_safe || p.protocol === 'agent') continue
      for (const m of p.models ?? []) {
        const clean = m.trim()
        if (!clean) continue
        out.push({ key: JSON.stringify([p.id, clean]), providerId: p.id, model: clean, label: `${p.name} · ${clean}` })
      }
    }
    return out
  }, [providersQuery.data])

  if (query.isError) {
    const errContent = (
      <div style={{ padding: isModal ? '24px 28px' : '16px 0' }}>
        <button type="button" className="ns-btn" onClick={() => void query.refetch()}>心室读取失败，重试</button>
      </div>
    )
    if (!isModal) return errContent
    return (
      <div className="ns-root ns-ws-shell">
        <header className="ns-ws-header">
          <div className="ns-ws-header-top">
            <h2 className="ns-ws-title">心室 · 边界与设置</h2>
            {onClose && <button type="button" className="ns-icon-close" aria-label="关闭心室" onClick={onClose}><IconX size={16} /></button>}
          </div>
        </header>
        {errContent}
      </div>
    )
  }

  const state = query.data
  if (!state) {
    const loadingContent = (
      <p className="ns-sec-caption" role="status" style={{ padding: isModal ? '24px 28px' : '16px 0' }}>正在读取心室…</p>
    )
    if (!isModal) return loadingContent
    return (
      <div className="ns-root ns-ws-shell">
        <header className="ns-ws-header">
          <div className="ns-ws-header-top">
            <h2 className="ns-ws-title">心室 · 边界与设置</h2>
            {onClose && <button type="button" className="ns-icon-close" aria-label="关闭心室" onClick={onClose}><IconX size={16} /></button>}
          </div>
        </header>
        {loadingContent}
      </div>
    )
  }

  const { generation, revision, sources, reflection, paused, preview, activity } = state
  const review = state.long_review
  const answer = review?.answer
  const allowed = (id: string) => Object.hasOwn(sources, id)
  const selected = (selection ?? state.realm_ids).filter(allowed)
  const busy = update.isPending || query.isFetching
  const selectedSenses = selected.length ? senses ?? activity?.senses ?? [] : []
  const scopeEdited = selection !== undefined && (selected.length !== state.realm_ids.length || selected.some(id => !state.realm_ids.includes(id)))
  const onlySenses = generation > 0 && senses !== undefined && !scopeEdited && !state.stale
  const dirty = scopeEdited || senses !== undefined || state.stale

  const isNativeEngine = Boolean(activity?.agent_id)
  const agentKindLower = (activity?.agent_kind || activeAgentMeta?.kind || '').toLowerCase()
  const isAgyEngine = agentKindLower === 'antigravity' || agentKindLower === 'antigravity-ssh'
  const nativeModelItems = agentModelsQuery.data ?? []
  const currentNativeModelKey = activity?.agent_model
    ? JSON.stringify([activity.agent_provider ?? '', activity.agent_model])
    : ''
  const currentApprovalMode: SelfApprovalMode =
    activity?.approval_mode === 'read_only' || activity?.approval_mode === 'auto' || activity?.approval_mode === 'full_access'
      ? activity.approval_mode
      : 'auto'
  const currentApprovalOption = SELF_APPROVAL_OPTIONS.find(o => o.value === currentApprovalMode) ?? SELF_APPROVAL_OPTIONS[1]
  const currentHttpModelKey = activity?.agent_provider && activity?.agent_model
    ? JSON.stringify([activity.agent_provider, activity.agent_model])
    : ''

  const statusText = generation
    ? `第 ${generation} 代 · ${paused ? '已暂停' : activity?.running ? '正在思考' : activity?.enabled ? '自主思考已开启' : '手动试运行'}`
    : '尚未启用'

  const toggleRealm = (id: string, checked: boolean) => {
    setSelection(checked ? [...selected, id] : selected.filter(x => x !== id))
  }
  const toggleSense = (value: SelfSense, checked: boolean) => {
    setSenses(checked ? [...selectedSenses, value] : selectedSenses.filter(x => x !== value))
  }
  const jumpTo = (id: string) => {
    document.getElementById(id)?.scrollIntoView?.({ behavior: 'smooth', block: 'start' })
  }

  const showReviewSection = Boolean(review || (activity?.enabled && !dirty && !paused && state.realm_ids.length > 0))

  /* ---------- Reusable Pure Editorial Section Blocks ---------- */

  const selfUnderstandingBlock = (
    <section id="ns-sec-self" className="ns-section" aria-label="自我认识与试想">
      <div className="ns-sec-head">
        <div className="ns-sec-title-wrap">
          <span className="ns-sec-num">01</span>
          <h3 className="ns-sec-title">自我认识与试想</h3>
        </div>
        <div className="ns-pill-row">
          {!isModal && <span className="ns-meta-time">{statusText}</span>}
          {state.model && <span className="ns-pill ns-mono">{state.model}</span>}
        </div>
      </div>

      {generation === 0 ? (
        <div className="ns-card" style={{ borderTop: 0, paddingTop: 4 }}>
          <p className="ns-sec-caption">心室尚未启用。点击下方按钮在本机整理个人画像与通用原则，不自动调用外部模型。</p>
          <div className="ns-actions">
            <button
              type="button"
              className="ns-btn ns-btn-primary"
              disabled={busy}
              onClick={() => update.mutate({ action: 'initialize', revision, realm_ids: selected, ...(selectedSenses.length && { senses: selectedSenses }) })}
            >
              创建本机心室
            </button>
          </div>
        </div>
      ) : dirty && !onlySenses ? (
        <div className="ns-warn-banner" role="status" style={{ display: 'flex', flexDirection: 'column', gap: 10 }}>
          <span>
            {state.stale
              ? '授权范围权限已变更（或尚未开启自主思考前资料有改动），请同步范围后再继续；开启自主思考后，日常新增记忆与会议会自动融入，无需反复点「重新认识」。'
              : '已调整共享域选择，请在「边界设置」保存后生效。'}
          </span>
          {state.stale && (
            <div className="ns-actions">
              <button
                type="button"
                className="ns-btn ns-btn-sm ns-btn-primary"
                disabled={busy}
                onClick={() => update.mutate({ action: 'refresh', revision, realm_ids: selected, ...(selectedSenses.length && { senses: selectedSenses }) })}
              >
                重新同步范围
              </button>
            </div>
          )}
        </div>
      ) : (
        <>
          {reflection && (
            <div style={{ display: 'flex', flexDirection: 'column', gap: 16, paddingBottom: 16, borderBottom: '1px solid var(--ns-hairline-soft)' }}>
              <div className="ns-meta-time">暂时的理解 · {reflection.model}</div>
              <div style={{ fontSize: 15, lineHeight: 1.85, color: 'var(--ns-ink)' }}>
                {reflection.understanding || '暂不作判断。'}
              </div>
              {reflection.question && (
                <div className="ns-callout">
                  <span className="ns-callout-eyebrow">待本人确认</span>
                  <span>想请你确认：{reflection.question}</span>
                </div>
              )}
            </div>
          )}

          {!paused && !reflection && state.facts.length > 0 && (preview ? (
            <div style={{ display: 'flex', flexDirection: 'column', gap: 10, paddingBottom: 14, borderBottom: '1px solid var(--ns-hairline-soft)' }}>
              <p className="ns-sec-caption">确认后将下方资料发送给 {state.model}（仅本次，输出长度由模型服务决定，结果只留心室）。</p>
              <div className="ns-actions">
                <button
                  type="button"
                  className="ns-btn ns-btn-primary"
                  disabled={busy}
                  onClick={() => update.mutate({ action: 'reflect', revision, preview })}
                >
                  {update.isPending && update.variables?.action === 'reflect' ? '试想中…' : '确认并试想一次'}
                </button>
              </div>
            </div>
          ) : (
            <p className="ns-sec-caption">仅本机整理。试想需将默认模型设为允许处理敏感资料的 HTTP 供应商。</p>
          ))}

          <div className="ns-sec-head" style={{ paddingTop: 4 }}>
            <span className="ns-label">已有依据</span>
            <span className="ns-meta-time">{state.facts.length} 条</span>
          </div>
          {state.facts.length === 0 ? (
            <p className="ns-empty-line">暂时没有可用资料，可先完善个人画像。</p>
          ) : (
            <div className="ns-fact-list">
              {state.facts.map(({ source, text, goal_ref, realm_id }, i) => (
                <div className="ns-fact-row" key={i}>
                  <span>{source}：{text}</span>
                  {goal_ref && realm_id && !activity?.topics.some(t => t.goal_ref === goal_ref) && (
                    <button
                      type="button"
                      className="ns-btn ns-btn-sm"
                      disabled={busy}
                      aria-label={`长期关注目标：${text}`}
                      onClick={() => update.mutate({ action: 'watch_goal', goal_ref, topic: text, realm_id, revision })}
                    >
                      长期关注目标
                    </button>
                  )}
                </div>
              ))}
            </div>
          )}
        </>
      )}
    </section>
  )

  const longReviewBlock = (
    <section id="ns-sec-review" className="ns-section" aria-label="长期反思">
      <div className="ns-sec-head">
        <div className="ns-sec-title-wrap">
          <span className="ns-sec-num">02</span>
          <h3 className="ns-sec-title">{review ? `长期反思 · ${sources[review.realm_id]}` : '长期反思'}</h3>
        </div>
        <span className="ns-meta-time">180 天校准对照</span>
      </div>

      {!review && (
        activity?.enabled && !dirty && !paused && state.realm_ids.length > 0 ? (
          <>
            <p className="ns-sec-caption">对照单个共享域近 180 天已校准的决定（最多 8 条），预览仅在本机进行。</p>
            <div className="ns-actions">
              {state.realm_ids.filter(allowed).map(id => (
                <button key={id} type="button" className="ns-btn ns-btn-sm" disabled={busy} onClick={() => update.mutate({ action: 'preview_review', realm_id: id, revision })}>
                  预览复盘依据 · {sources[id]}
                </button>
              ))}
            </div>
          </>
        ) : (
          <p className="ns-empty-line">开启自主思考并授权共享域后，可对照近 180 天已校准的决定做周期反思。</p>
        )
      )}

      {review && (
        <>
          <details open={!review.enabled} className="ns-disclosure">
            <summary>
              <span>已校准的决定 · {review.cases.length} 条</span>
              <IconChevronDown size={14} className="ns-disclosure-chevron" aria-hidden="true" />
            </summary>
            <div className="ns-disclosure-body">
              <div className="ns-timeline">
                {review.cases.map((item, index) => (
                  <div className="ns-timeline-item" key={index}>
                    [{index + 1}] {new Date(item.decided_at * 1000).toLocaleDateString()} · {item.title}：{item.verdict}
                    {' → '}{({ accurate: '准确', partial: '部分准确', regret: '后悔' })[item.outcome]}{item.lesson && ` · ${item.lesson}`}
                  </div>
                ))}
              </div>
            </div>
          </details>

          {!review.ready && <p className="ns-hint">等待至少两条相隔七天的决定，不会为此调用模型。</p>}

          {!review.enabled ? (
            <div style={{ display: 'flex', flexDirection: 'column', gap: 10 }}>
              <p className="ns-hint">允许 {state.model} 每七天最多一次在心绪中对照上述决定，不自动写入长期记忆。</p>
              <div className="ns-actions">
                <button
                  type="button"
                  className="ns-btn ns-btn-sm ns-btn-primary"
                  disabled={busy || dirty || paused || !state.model || !activity?.enabled}
                  onClick={() => update.mutate({ action: 'allow_review', realm_id: review.realm_id, preview: review.preview, revision })}
                >
                  允许长期反思
                </button>
              </div>
            </div>
          ) : (
            <p className="ns-meta-time">
              {!activity?.enabled || paused
                ? '自主思考已暂停或停用'
                : review.checked_at
                  ? `上次反思 ${new Date(review.checked_at * 1000).toLocaleString()} · ${review.seen === review.preview ? '等待新依据' : '依据有变化，已隐藏旧判断'}`
                  : '等待合适的心绪'}
            </p>
          )}

          {answer && (
            <div style={{ display: 'flex', flexDirection: 'column', gap: 12, paddingTop: 10, borderTop: '1px solid var(--ns-hairline-soft)' }}>
              <div className="ns-callout">
                <span className="ns-callout-eyebrow">反思认识</span>
                <span>暂时认识：{answer.insight}（依据 [{answer.earlier}]、[{answer.later}]）</span>
              </div>
              {answer.change && <div className="ns-kv-box">可能的变化与局限：{answer.change}</div>}
              {answer.question && <div className="ns-kv-box">想核实：{answer.question}</div>}
              {answer.goal && <div className="ns-callout is-teal">建议目标：{answer.goal}</div>}
              <p className="ns-hint">只将点选的认识或目标送至「{sources[review.realm_id]}」提案箱，审核后生效。</p>
              <div className="ns-actions">
                <button type="button" className="ns-btn ns-btn-sm ns-btn-primary" disabled={busy || paused || dirty || !activity?.enabled} onClick={() => update.mutate({ action: 'propose_insight', realm_id: review.realm_id, preview: review.preview, revision })}>
                  提交记忆提案
                </button>
                {answer.goal && (
                  <button type="button" className="ns-btn ns-btn-sm ns-btn-primary" disabled={busy || paused || dirty || !activity?.enabled} onClick={() => update.mutate({ action: 'propose_goal', realm_id: review.realm_id, preview: review.preview, revision })}>
                    提交目标提案
                  </button>
                )}
                <button type="button" className="ns-btn ns-btn-sm ns-btn-ghost" disabled={busy || paused || dirty || !activity?.enabled} onClick={() => update.mutate({ action: 'dismiss_review', realm_id: review.realm_id, preview: review.preview, revision })}>
                  放下这次判断
                </button>
              </div>
              {update.isSuccess && (update.variables.action === 'propose_insight' || update.variables.action === 'propose_goal') && (
                <div className="ns-status-banner" role="status">已提交，请在原域查看提案。相同内容不重复创建。</div>
              )}
            </div>
          )}

          <div className="ns-actions">
            <button type="button" className="ns-btn ns-btn-sm" disabled={busy} onClick={() => update.mutate({ action: 'stop_review', realm_id: review.realm_id, revision })}>
              {review.enabled ? '停止反思并清除本次判断' : '取消预览'}
            </button>
          </div>
        </>
      )}
    </section>
  )

  const scopeAndSensesBlock = (
    <section id="ns-sec-scope" className="ns-section" aria-label="共享域与感知边界">
      <div className="ns-sec-head">
        <div className="ns-sec-title-wrap">
          <span className="ns-sec-num">02</span>
          <h3 className="ns-sec-title">共享域与感知边界</h3>
        </div>
        <span className="ns-meta-time">{selected.length} / 5 共享域</span>
      </div>

      {Object.keys(sources).length === 0 ? (
        <p className="ns-hint" style={{ marginTop: 0 }}>
          暂无可带入的共享域：切换为原生 Agent 引擎或先创建共享域后即可勾选。
        </p>
      ) : (
        <div className="ns-field">
          <div style={{ display: 'flex', alignItems: 'center', gap: 8, flexWrap: 'wrap' }}>
            <span className="ns-label" style={{ margin: 0 }}>允许带入的域（可选，最多 5 个）</span>
            {isNativeEngine && (
              <span className="ns-pill is-gold">
                {resolveChannelTrust(activity?.agent_id ?? '', agentKindLower, activity?.agent_model ?? '', state.channel_tags) === 'self_hosted'
                  ? '自建主脑 · 全部域可选'
                  : '原生主脑 · 全部域可选'}
              </span>
            )}
          </div>
          <p className="ns-hint">仅读目标名称及近 14 天的决策、里程碑和承诺标题；密码与凭证规则仍强制拦截。</p>
          <div className="ns-pill-row" role="group" aria-label="允许带入的共享域（可选，最多 5 个）" style={{ marginTop: 4 }}>
            {Object.entries(sources).map(([id, label]) => {
              const checked = selected.includes(id)
              const disabled = busy || (selected.length >= 5 && !checked)
              return (
                <label key={id} className={`ns-pill-check${checked ? ' is-checked' : ''}${disabled ? ' is-disabled' : ''}`}>
                  <input
                    type="checkbox"
                    className="ns-sr-check"
                    checked={checked}
                    disabled={disabled}
                    onChange={e => toggleRealm(id, e.currentTarget.checked)}
                  />
                  <span>{label}</span>
                </label>
              )
            })}
          </div>
        </div>
      )}

      {generation > 0 && section === 'boundaries' && (scopeEdited || state.stale) && (
        <div className="ns-actions">
          <button
            type="button"
            className="ns-btn ns-btn-sm ns-btn-primary"
            disabled={busy || activity?.running}
            onClick={() => update.mutate({ action: 'refresh', revision, realm_ids: selected, senses: selectedSenses })}
          >
            {activity?.enabled ? '保存范围并更新认识（需重新开启自主思考）' : '保存共享域与感知范围'}
          </button>
        </div>
      )}

      {selected.length > 0 && (
        <div className="ns-field" style={{ marginTop: 6 }}>
          <span className="ns-label">额外感知（可选）</span>
          <p className="ns-hint">每域每种来源最多 3 项，不含聊天正文、转写与原始日志。</p>
          <div className="ns-senses-grid" role="group" aria-label="额外感知（可选）">
            {senseOptions.map(([value, label]) => {
              const checked = selectedSenses.includes(value)
              return (
                <label key={value} className={`ns-switch-card${checked ? ' is-checked' : ''}${busy ? ' is-disabled' : ''}`}>
                  <input
                    type="checkbox"
                    className="ns-sr-check"
                    checked={checked}
                    disabled={busy}
                    onChange={e => toggleSense(value, e.currentTarget.checked)}
                  />
                  <span className="ns-switch-label">{label}</span>
                  <span className="ns-switch-track" aria-hidden="true" />
                </label>
              )
            })}
          </div>
        </div>
      )}

      {onlySenses && (
        <div className="ns-actions">
          <button type="button" className="ns-btn ns-btn-sm ns-btn-primary" disabled={busy} onClick={() => update.mutate({ action: 'set_senses', revision, realm_ids: state.realm_ids, senses: selectedSenses })}>
            更新感知并预览
          </button>
        </div>
      )}

      {!!activity?.senses?.length && (
        <div className="ns-actions" style={{ justifyContent: 'space-between' }}>
          <span className="ns-hint">撤销感知将移除感知话题，保留已送达消息与书房成果。</span>
          <button type="button" className="ns-btn ns-btn-sm" disabled={busy} onClick={() => update.mutate({ action: 'set_senses', revision, senses: [] })}>
            撤销全部额外感知
          </button>
        </div>
      )}

      {generation > 0 && !dirty && !!activity?.senses?.length && (
        <details open className="ns-disclosure">
          <summary>
            <span>本机感知预览 · {state.signals?.length ?? 0} 项</span>
            <IconChevronDown size={14} className="ns-disclosure-chevron" aria-hidden="true" />
          </summary>
          <div className="ns-disclosure-body">
            {state.signals?.map(v => (
              <div key={v.ref}>{sources[v.realm_id]} · {v.source}：{v.text}</div>
            ))}
          </div>
        </details>
      )}
    </section>
  )

  const rhythmBlock = activity && (
    <section id="ns-sec-rhythm" className="ns-section" aria-label="心绪与主动边界">
      <div className="ns-sec-head">
        <div className="ns-sec-title-wrap">
          <span className="ns-sec-num">01</span>
          <h3 className="ns-sec-title">心绪与主动边界</h3>
        </div>
        <span className="ns-meta-time">08:00–23:00</span>
      </div>

      {generation > 0 && (
        <div style={{ display: 'flex', flexDirection: 'column', gap: 12, paddingBottom: 14, borderBottom: '1px solid var(--ns-hairline-soft)' }}>
          <div className="ns-engine-grid">
            <div className="ns-field">
              <label className="ns-label" htmlFor={engineId}>思考引擎</label>
              <select
                id={engineId}
                className="ns-select"
                value={activity.agent_id ?? ''}
                disabled={busy || activity.running}
                onChange={e => {
                  const nextAgent = e.currentTarget.value
                  update.mutate({
                    action: 'set_agent',
                    revision,
                    agent_id: nextAgent,
                    agent_provider: '',
                    agent_model: '',
                    agent_effort: '',
                    approval_mode: nextAgent ? currentApprovalMode : '',
                  })
                }}
              >
                <option value="">默认 HTTP 模型</option>
                {(state.available_agents ?? []).map(a => (
                  <option key={a.id} value={a.id}>
                    原生 Agent · {a.name}（{a.kind}{a.connection_id ? ` · ${a.connection_id}` : ''}）
                  </option>
                ))}
                {activity.agent_id && !(state.available_agents ?? []).some(a => a.id === activity.agent_id) && (
                  <option value={activity.agent_id}>
                    原生 Agent · {activity.agent_name || activity.agent_id}（已离线）
                  </option>
                )}
              </select>
            </div>

            {isNativeEngine ? (
              <div className="ns-field">
                <label className="ns-label" htmlFor={permId}>执行权限</label>
                <select
                  id={permId}
                  className="ns-select"
                  value={currentApprovalMode}
                  disabled={busy || activity.running}
                  onChange={e => update.mutate({
                    action: 'set_agent',
                    revision,
                    agent_id: activity.agent_id ?? '',
                    agent_provider: activity.agent_provider ?? '',
                    agent_model: activity.agent_model ?? '',
                    agent_effort: activity.agent_effort ?? '',
                    approval_mode: e.currentTarget.value as SelfApprovalMode,
                  })}
                >
                  {SELF_APPROVAL_OPTIONS.map(opt => (
                    <option key={opt.value} value={opt.value}>{opt.label}</option>
                  ))}
                </select>
              </div>
            ) : (
              <div className="ns-field">
                <label className="ns-label" htmlFor={modelId}>HTTP 模型</label>
                <select
                  id={modelId}
                  className="ns-select"
                  value={currentHttpModelKey}
                  disabled={busy || activity.running}
                  onChange={e => {
                    const val = e.currentTarget.value
                    if (!val) {
                      update.mutate({
                        action: 'set_agent',
                        revision,
                        agent_id: '',
                        agent_provider: '',
                        agent_model: '',
                        agent_effort: activity.agent_effort ?? '',
                      })
                      return
                    }
                    const found = httpModelOptions.find(item => item.key === val)
                    if (!found) return
                    update.mutate({
                      action: 'set_agent',
                      revision,
                      agent_id: '',
                      agent_provider: found.providerId,
                      agent_model: found.model,
                      agent_effort: activity.agent_effort ?? '',
                    })
                  }}
                >
                  <option value="">跟随系统默认模型</option>
                  {httpModelOptions.map(opt => (
                    <option key={opt.key} value={opt.key}>{opt.label}</option>
                  ))}
                  {currentHttpModelKey && !httpModelOptions.some(o => o.key === currentHttpModelKey) && (
                    <option value={currentHttpModelKey}>{activity.agent_model}</option>
                  )}
                </select>
              </div>
            )}

            {isNativeEngine && (
              <div className="ns-field">
                <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center', gap: 6 }}>
                  <label className="ns-label" htmlFor={modelId} style={{ margin: 0 }}>
                    Agent 模型{agentModelsQuery.isFetching ? '（读取中…）' : ''}
                  </label>
                  <button
                    type="button"
                    className="ns-btn ns-btn-sm ns-btn-ghost"
                    style={{ padding: '1px 6px', fontSize: 11 }}
                    disabled={agentModelsQuery.isFetching}
                    onClick={() => void agentModelsQuery.refetch()}
                  >
                    刷新模型
                  </button>
                </div>
                <select
                  id={modelId}
                  className="ns-select"
                  value={currentNativeModelKey}
                  disabled={busy || activity.running}
                  onChange={e => {
                    const val = e.currentTarget.value
                    if (!val) {
                      update.mutate({
                        action: 'set_agent',
                        revision,
                        agent_id: activity.agent_id ?? '',
                        agent_provider: '',
                        agent_model: '',
                        agent_effort: isAgyEngine ? '' : (activity.agent_effort ?? ''),
                        approval_mode: currentApprovalMode,
                      })
                      return
                    }
                    const [prov, mdl] = JSON.parse(val) as [string, string]
                    update.mutate({
                      action: 'set_agent',
                      revision,
                      agent_id: activity.agent_id ?? '',
                      agent_provider: prov,
                      agent_model: mdl,
                      agent_effort: isAgyEngine ? '' : (activity.agent_effort ?? ''),
                      approval_mode: currentApprovalMode,
                    })
                  }}
                >
                  <option value="">沿用 Agent 默认模型</option>
                  {nativeModelItems.map(item => {
                    const k = JSON.stringify([item.provider || '', item.model])
                    return <option key={k} value={k}>{item.label || item.model}</option>
                  })}
                  {currentNativeModelKey && !nativeModelItems.some(item => JSON.stringify([item.provider || '', item.model]) === currentNativeModelKey) && (
                    <option value={currentNativeModelKey}>{activity.agent_model}</option>
                  )}
                </select>
              </div>
            )}

            {(!isNativeEngine || !isAgyEngine) && (
              <div className="ns-field">
                <label className="ns-label" htmlFor={effortId}>思考深度</label>
                {isNativeEngine ? (
                  <select
                    id={effortId}
                    className="ns-select"
                    value={activity.agent_effort ?? ''}
                    disabled={busy || activity.running}
                    onChange={e => update.mutate({
                      action: 'set_agent',
                      revision,
                      agent_id: activity.agent_id ?? '',
                      agent_provider: activity.agent_provider ?? '',
                      agent_model: activity.agent_model ?? '',
                      agent_effort: e.currentTarget.value,
                      approval_mode: currentApprovalMode,
                    })}
                  >
                    {AGENT_EFFORT_OPTIONS.map(opt => (
                      <option key={opt.value} value={opt.value}>{opt.label}</option>
                    ))}
                  </select>
                ) : (
                  <select
                    id={effortId}
                    className="ns-select"
                    value={activity.agent_effort ?? ''}
                    disabled={busy || activity.running}
                    onChange={e => update.mutate({
                      action: 'set_agent',
                      revision,
                      agent_id: '',
                      agent_provider: activity.agent_provider ?? '',
                      agent_model: activity.agent_model ?? '',
                      agent_effort: e.currentTarget.value,
                    })}
                  >
                    {HTTP_EFFORT_OPTIONS.map(opt => (
                      <option key={opt.value} value={opt.value}>{opt.label}</option>
                    ))}
                  </select>
                )}
              </div>
            )}
          </div>

          <p className="ns-hint" style={{ display: 'flex', alignItems: 'center', gap: 8, flexWrap: 'wrap' }}>
            {isNativeEngine && (() => {
              const brainTrust = resolveChannelTrust(activity.agent_id ?? '', agentKindLower, activity.agent_model ?? '', state.channel_tags)
              const b = trustBadgeInfo(brainTrust)
              return <span className={`ns-pill${b.isGold ? ' is-gold' : ''}`}>主脑：{b.text}</span>
            })()}
            <span>
              {isNativeEngine
                ? `原生私有会话（${activity.native_session_active ? '已建立持久上下文' : '首次思考时建立'}）· ${currentApprovalOption.hint} 不进入日常会话列表。`
                : '默认使用仅可处理敏感资料的 HTTP 模型通道；也可随时切换为已接入的 Codex / Antigravity / Hermes 原生 Agent。'}
            </span>
          </p>

          {isNativeEngine && (state.available_agents?.length ?? 0) > 0 && (
            <div style={{ display: 'flex', flexDirection: 'column', gap: 10, paddingTop: 10, borderTop: '1px solid var(--ns-border, #e5e5e5)' }}>
              <div>
                <span className="ns-label" style={{ display: 'block' }}>外派 Agent 与模型梯度（按敏感度与难度智能路由）</span>
                <p className="ns-hint" style={{ margin: '2px 0 0' }}>
                  自动写入分身工作台 AGENTS.md 与实时态势；主脑处理隐私与统筹，复杂开发按梯度脱敏外派。
                </p>
              </div>
              {DELEGATION_TIERS.map(tierMeta => {
                const existing = (activity.delegation_routes ?? []).find(r => r.tier === tierMeta.tier)
                return (
                  <DelegationRouteRow
                    key={tierMeta.tier}
                    tierMeta={tierMeta}
                    route={existing}
                    agents={state.available_agents ?? []}
                    channelTags={state.channel_tags}
                    disabled={busy}
                    onChange={nextRow => {
                      const others = (activity.delegation_routes ?? []).filter(r => r.tier !== tierMeta.tier)
                      const nextList = nextRow.agent_id ? [...others, nextRow] : others
                      update.mutate({ action: 'set_routes', revision, delegation_routes: nextList })
                    }}
                  />
                )
              })}

              <details className="ns-disclosure">
                <summary>
                  <span>通道安全标记：Agent 脱敏网关 &amp; 自建模型（全局同步高敏护栏）</span>
                  <IconChevronDown size={14} className="ns-disclosure-chevron" aria-hidden="true" />
                </summary>
                <div className="ns-disclosure-body" style={{ display: 'flex', flexDirection: 'column', gap: 12 }}>
                  <div style={{ display: 'flex', flexDirection: 'column', gap: 6 }}>
                    <span className="ns-label">标记走脱敏网关的 Agent（默认 Codex 走脱敏网关，可按需增删）</span>
                    <div style={{ display: 'flex', flexWrap: 'wrap', gap: 8 }}>
                      {(state.available_agents ?? []).map(ag => {
                        const checked = resolveChannelTrust(ag.id, ag.kind, '', state.channel_tags) === 'masked_gateway'
                        return (
                          <label
                            key={ag.id}
                            className="ns-kv-box"
                            style={{ display: 'inline-flex', alignItems: 'center', gap: 6, padding: '4px 10px', cursor: 'pointer', margin: 0 }}
                          >
                            <input
                              type="checkbox"
                              checked={checked}
                              disabled={busy}
                              onChange={e => {
                                const nextMap = { ...(state.channel_tags?.agent_masked ?? {}), [ag.id]: e.currentTarget.checked }
                                update.mutate({
                                  action: 'set_channel_tags',
                                  revision,
                                  agent_masked: nextMap,
                                  self_hosted_models: state.channel_tags?.self_hosted_models ?? [],
                                })
                              }}
                            />
                            <span style={{ fontSize: 12 }}>{ag.name}</span>
                          </label>
                        )
                      })}
                    </div>
                  </div>

                  <div style={{ display: 'flex', flexDirection: 'column', gap: 6 }}>
                    <span className="ns-label">标记为公司自建模型（数据不出域，支持精确 ID 或通配符如 *guolian*）</span>
                    <div style={{ display: 'flex', flexWrap: 'wrap', gap: 6 }}>
                      {(state.channel_tags?.self_hosted_models ?? []).length === 0 ? (
                        <span className="ns-meta-time">暂未标记自建模型（例如添加 group/gl-max）</span>
                      ) : (
                        (state.channel_tags?.self_hosted_models ?? []).map(pat => (
                          <span key={pat} className="ns-pill is-gold" style={{ display: 'inline-flex', alignItems: 'center', gap: 4 }}>
                            {pat}
                            <button
                              type="button"
                              aria-label={`移除自建模型 ${pat}`}
                              disabled={busy}
                              style={{ background: 'none', border: 'none', cursor: 'pointer', padding: 0, lineHeight: 1, color: 'inherit' }}
                              onClick={() => update.mutate({
                                action: 'set_channel_tags',
                                revision,
                                agent_masked: state.channel_tags?.agent_masked ?? {},
                                self_hosted_models: (state.channel_tags?.self_hosted_models ?? []).filter(x => x !== pat),
                              })}
                            >
                              ×
                            </button>
                          </span>
                        ))
                      )}
                    </div>
                    <div style={{ display: 'flex', gap: 8, alignItems: 'center', flexWrap: 'wrap' }}>
                      <input
                        className="ns-input"
                        style={{ maxWidth: 260 }}
                        placeholder="输入模型 ID 或通配符，如 group/gl-max"
                        value={newSelfModel}
                        disabled={busy}
                        onChange={e => setNewSelfModel(e.currentTarget.value)}
                        onKeyDown={e => {
                          if (e.key === 'Enter' && newSelfModel.trim()) {
                            e.preventDefault()
                            const pat = newSelfModel.trim()
                            const cur = state.channel_tags?.self_hosted_models ?? []
                            if (!cur.includes(pat)) {
                              update.mutate({
                                action: 'set_channel_tags',
                                revision,
                                agent_masked: state.channel_tags?.agent_masked ?? {},
                                self_hosted_models: [...cur, pat],
                              })
                            }
                            setNewSelfModel('')
                          }
                        }}
                      />
                      <button
                        type="button"
                        className="ns-btn ns-btn-sm"
                        disabled={busy || !newSelfModel.trim()}
                        onClick={() => {
                          const pat = newSelfModel.trim()
                          if (!pat) return
                          const cur = state.channel_tags?.self_hosted_models ?? []
                          if (!cur.includes(pat)) {
                            update.mutate({
                              action: 'set_channel_tags',
                              revision,
                              agent_masked: state.channel_tags?.agent_masked ?? {},
                              self_hosted_models: [...cur, pat],
                            })
                          }
                          setNewSelfModel('')
                        }}
                      >
                        标记为自建模型
                      </button>
                      {activity.agent_model && !(state.channel_tags?.self_hosted_models ?? []).includes(activity.agent_model) && (
                        <button
                          type="button"
                          className="ns-btn ns-btn-sm ns-btn-ghost"
                          disabled={busy}
                          onClick={() => update.mutate({
                            action: 'set_channel_tags',
                            revision,
                            agent_masked: state.channel_tags?.agent_masked ?? {},
                            self_hosted_models: [...(state.channel_tags?.self_hosted_models ?? []), activity.agent_model!],
                          })}
                        >
                          一键标记当前模型 ({activity.agent_model})
                        </button>
                      )}
                    </div>
                  </div>
                </div>
              </details>
            </div>
          )}
        </div>
      )}

      {activity.daily_limit > 0 && (
        <>
          <div className="ns-metrics-3">
            <div className="ns-metric-cell">
              <span className="ns-metric-label">{isNativeEngine ? '今日 Token' : '每日轮次'}</span>
              <span className="ns-metric-val">
                {isNativeEngine
                  ? `${formatTokenCount(activity.tokens_used)} / ${formatTokenCount(activity.daily_token_budget ?? 100_000_000)}`
                  : `${activity.used} / ${activity.daily_limit}`}
              </span>
            </div>
            <div className="ns-metric-cell">
              <span className="ns-metric-label">{isNativeEngine ? '今日轮次' : '今日心绪'}</span>
              <span className="ns-metric-val">
                {isNativeEngine ? `${activity.used} / ${Math.max(activity.daily_limit, 60)}` : `${activity.moods} 次`}
              </span>
            </div>
            <div className="ns-metric-cell">
              <span className="ns-metric-label">静默时段</span>
              <span className="ns-metric-val">22:00–08:00</span>
            </div>
          </div>
          <p className="ns-meta-time" role="status">
            {isNativeEngine
              ? `今日已用 ${formatTokenCount(activity.tokens_used)} / ${formatTokenCount(activity.daily_token_budget ?? 100_000_000)} Token · ${activity.used} 轮`
              : `今日已用 ${activity.used}/${activity.daily_limit} 轮 · 心绪 ${activity.moods} 次`}
            {!!activity.last_run && ` · 上次${activity.trigger} ${new Date(activity.last_run * 1000).toLocaleString()}`}
            {activity.status && ` · ${activity.status}`}
          </p>
        </>
      )}

      {isNativeEngine && (
        <div className="ns-field" style={{ maxWidth: 320 }}>
          <label className="ns-label" htmlFor={budgetId}>每日 Token 预算上限（含派发子会话）</label>
          <select
            id={budgetId}
            className="ns-select"
            disabled={busy}
            value={String(activity.daily_token_budget ?? 100_000_000)}
            onChange={e => update.mutate({ action: 'set_budget', revision, daily_token_budget: Number(e.currentTarget.value) })}
          >
            {!TOKEN_BUDGET_OPTIONS.some(o => o.value === (activity.daily_token_budget ?? 100_000_000)) && (
              <option value={String(activity.daily_token_budget)}>{formatTokenCount(activity.daily_token_budget)} / 天</option>
            )}
            {TOKEN_BUDGET_OPTIONS.map(opt => (
              <option key={opt.value} value={String(opt.value)}>{opt.label}</option>
            ))}
          </select>
        </div>
      )}

      {activity.delegated_sessions && activity.delegated_sessions.length > 0 && (
        <div className="ns-fact-list">
          <span className="ns-label">分身近期派发的子会话（{activity.delegated_sessions.length}）</span>
          {activity.delegated_sessions.map(ds => (
            <div key={ds.key} className="ns-kv-box" style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center', gap: 10 }}>
              <span>
                <strong>{ds.title}</strong>
                <span className="ns-meta-time" style={{ marginLeft: 8 }}>{ds.status}{ds.tokens ? ` · ${formatTokenCount(ds.tokens)} Token` : ''}</span>
              </span>
              <span className="ns-meta-time">{ds.key}</span>
            </div>
          ))}
        </div>
      )}

      {activity.enabled ? (
        <div className="ns-actions">
          <button type="button" className="ns-btn ns-btn-sm" disabled={busy} onClick={() => update.mutate({ action: 'disable', revision })}>
            关闭自主思考
          </button>
        </div>
      ) : !paused && !dirty && (preview ? (
        <div style={{ display: 'flex', flexDirection: 'column', gap: 12 }}>
          <div className="ns-field">
            <label className="ns-label" htmlFor={limitId}>每日后台轮次上限</label>
            <select id={limitId} className="ns-select" value={limit} disabled={busy} onChange={e => setLimit(e.currentTarget.value)}>
              {(isNativeEngine ? ['10', '24', '60'] : Array.from({ length: 10 }, (_, i) => String(i + 1))).map(v => (
                <option key={v} value={v}>{v} 轮 / 天</option>
              ))}
            </select>
          </div>
          <p className="ns-hint">
            {isNativeEngine
              ? `将使用 ${state.model} 持续自主思考、统筹并执行你交办的任务；受每日 Token 预算（默认 1 亿）约束，交办的立即任务随时响应。`
              : `将使用 ${state.model} 在 08:00–23:00 按所选权限自主思考，每次模型请求占一轮，输出长度由模型服务决定。`}
          </p>
          <div className="ns-actions">
            <button
              type="button"
              className="ns-btn ns-btn-primary"
              disabled={busy}
              onClick={() => update.mutate({
                action: 'enable',
                revision,
                preview,
                daily_limit: Number(limit),
                ...(isNativeEngine ? { daily_token_budget: activity.daily_token_budget ?? 100_000_000 } : {}),
                unmetered: true,
              })}
            >
              开启自主思考
            </button>
          </div>
        </div>
      ) : (
        <p className="ns-sec-caption">请先选择可用的思考引擎与模型（HTTP 渠道需标记为可处理敏感资料）。</p>
      ))}

      {activity.enabled && (
        <div className="ns-fact-list">
          <label className={`ns-switch-card${activity.messaging ? ' is-checked' : ''}${busy || (paused && !activity.messaging) ? ' is-disabled' : ''}`}>
            <input
              type="checkbox"
              className="ns-sr-check"
              checked={!!activity.messaging}
              disabled={busy || (paused && !activity.messaging)}
              onChange={e => update.mutate({ action: e.currentTarget.checked ? 'allow_messages' : 'mute_messages', revision })}
            />
            <span className="ns-switch-copy">
              <span className="ns-switch-label">允许识海主动给我发站内消息</span>
              <span className="ns-switch-desc">仅本人可见，每天最多两条，22:00 至 08:00 静默。</span>
            </span>
            <span className="ns-switch-track" aria-hidden="true" />
          </label>
          {activity.messaging && (
            <div className="ns-actions" style={{ paddingTop: 6 }}>
              {activity.quiet_until ? (
                <button type="button" className="ns-btn ns-btn-sm" disabled={busy} onClick={() => update.mutate({ action: 'unquiet', revision })}>
                  结束免打扰
                </button>
              ) : (
                <button type="button" className="ns-btn ns-btn-sm" disabled={busy} onClick={() => update.mutate({ action: 'quiet', revision })}>
                  免打扰 24 小时，继续思考
                </button>
              )}
            </div>
          )}
        </div>
      )}

      {generation > 0 && activity.sleep && (
        <div className="ns-fact-list" style={{ marginTop: 14, paddingTop: 14, borderTop: '1px solid var(--ns-hairline-soft)' }}>
          <label className={`ns-switch-card${activity.sleep.enabled ? ' is-checked' : ''}${busy || paused ? ' is-disabled' : ''}`}>
            <input
              type="checkbox"
              className="ns-sr-check"
              checked={!!activity.sleep.enabled}
              disabled={busy || paused}
              onChange={e => update.mutate({ action: 'sleep_config', revision, sleep_enabled: e.currentTarget.checked })}
            />
            <span className="ns-switch-copy">
              <span className="ns-switch-label">
                夜间睡眠整合记忆（{String(activity.sleep.start_hour).padStart(2, '0')}:00–{String(activity.sleep.end_hour).padStart(2, '0')}:00）
              </span>
              <span className="ns-switch-desc">
                夜间仅做去重、新旧合并与过时流水精简，不新增记忆、不占白天轮次、不发打扰消息；所有合并均软归档，支持一键撤销。
              </span>
            </span>
            <span className="ns-switch-track" aria-hidden="true" />
          </label>

          <label className={`ns-switch-card${activity.sleep.dream_enabled ? ' is-checked' : ''}${busy || paused ? ' is-disabled' : ''}`} style={{ marginTop: 8 }}>
            <input
              type="checkbox"
              className="ns-sr-check"
              checked={!!activity.sleep.dream_enabled}
              disabled={busy || paused}
              onChange={e => update.mutate({ action: 'sleep_config', revision, dream_enabled: e.currentTarget.checked })}
            />
            <span className="ns-switch-copy">
              <span className="ns-switch-label">夜间 REM 做梦并绘制梦境画面</span>
              <span className="ns-switch-desc">
                夜间整理完记忆后编织隐喻短梦并生成脱敏画作，满 7 场自然淡忘；画卷在「梦境与游历」中查看。
              </span>
            </span>
            <span className="ns-switch-track" aria-hidden="true" />
          </label>

          {activity.travel && (
            <label className={`ns-switch-card${activity.travel.enabled ? ' is-checked' : ''}${busy || paused ? ' is-disabled' : ''}`} style={{ marginTop: 8 }}>
              <input
                type="checkbox"
                className="ns-sr-check"
                checked={!!activity.travel.enabled}
                disabled={busy || paused}
                onChange={e => update.mutate({ action: 'travel_config', revision, travel_enabled: e.currentTarget.checked })}
              />
              <span className="ns-switch-copy">
                <span className="ns-switch-label">空闲时偶尔自己出门旅游（胶片明信片）</span>
                <span className="ns-switch-desc">
                  每 2–3 天趁你空闲时自己溜去逛逛并凑当地热闹，寄回 35mm 胶片明信片；在「梦境与游历」翻看明信片册。
                </span>
              </span>
              <span className="ns-switch-track" aria-hidden="true" />
            </label>
          )}

          <div className="ns-actions" style={{ paddingTop: 6, justifyContent: 'space-between', flexWrap: 'wrap', gap: 8 }}>
            <span className="ns-meta-time">
              {activity.sleep.running
                ? activity.sleep.status || '正在睡眠整理与入梦...'
                : activity.sleep.status || '等待夜间窗口自动梳理'}
              {!!activity.sleep.last_at && !activity.sleep.running && ` · 上次 ${new Date(activity.sleep.last_at * 1000).toLocaleString()}`}
            </span>
            <div style={{ display: 'flex', gap: 8, flexWrap: 'wrap' }}>
              {activity.sleep.can_undo_id && !activity.sleep.running && (
                <button
                  type="button"
                  className="ns-btn ns-btn-sm ns-btn-ghost"
                  disabled={busy || paused}
                  onClick={() => update.mutate({ action: 'sleep_undo', revision, sleep_id: activity.sleep?.can_undo_id })}
                >
                  撤销上次整理
                </button>
              )}
              <button
                type="button"
                className="ns-btn ns-btn-sm"
                disabled={busy || paused || activity.running || activity.sleep.running}
                onClick={() => update.mutate({ action: 'sleep_now', revision })}
              >
                {activity.sleep.running ? '整理中...' : '立即小睡整理'}
              </button>
            </div>
          </div>

          {activity.sleep.history && activity.sleep.history.length > 0 && (
            <details className="ns-disclosure" style={{ marginTop: 6 }}>
              <summary>
                <span>最近睡眠整理记录 · {activity.sleep.history.length} 次</span>
                <IconChevronDown size={14} className="ns-disclosure-chevron" aria-hidden="true" />
              </summary>
              <div className="ns-disclosure-body" style={{ display: 'flex', flexDirection: 'column', gap: 10 }}>
                {activity.sleep.history.map(run => (
                  <div key={run.id} className="ns-kv-box" style={{ display: 'flex', flexDirection: 'column', gap: 4 }}>
                    <div style={{ display: 'flex', justifyContent: 'space-between', gap: 8 }}>
                      <strong>
                        {run.day} · {run.trigger === 'auto' ? '夜间睡眠' : '手动小睡'}
                        {run.undone ? '（已撤销）' : ''}
                      </strong>
                      <span className="ns-meta-time">{run.summary}</span>
                    </div>
                    {run.changes && run.changes.length > 0 && (
                      <div style={{ display: 'flex', flexDirection: 'column', gap: 3, marginTop: 2 }}>
                        {run.changes.map((c, idx) => (
                          <div key={`${run.id}-${idx}`} className="ns-meta-time" style={{ lineHeight: 1.5 }}>
                            · [{c.kind === 'merge_principles' ? '原则合并' : c.kind === 'merge_knowledge' ? '知识整合' : c.kind === 'merge_memories' ? '记忆合并' : '流水精简'}]
                            {c.keep_title ? ` 保留「${c.keep_title}」，收拢 ${c.absorbed_ids.length} 条` : ` 归档 ${c.absorbed_ids.length} 条`}
                            {c.reason ? ` — ${c.reason}` : ''}
                          </div>
                        ))}
                      </div>
                    )}
                  </div>
                ))}
              </div>
            </details>
          )}
        </div>
      )}
    </section>
  )

  const topicsBlock = activity && (
    <section id="ns-sec-topics" className="ns-section" aria-label="惦记与研究课题">
      <div className="ns-sec-head">
        <div className="ns-sec-title-wrap">
          <span className="ns-sec-num">03</span>
          <h3 className="ns-sec-title">惦记与研究课题</h3>
          <span className="ns-pill ns-tnum">{activity.topics.length}</span>
        </div>
      </div>

      <div className="ns-capture-box">
        <div className="ns-field">
          <label className="ns-label" htmlFor={topicId}>帮我惦记</label>
          <input
            id={topicId}
            className="ns-input"
            placeholder="下次想再看什么？"
            value={topic}
            maxLength={120}
            disabled={busy}
            onChange={e => setTopic(e.currentTarget.value)}
          />
          <p className="ns-hint">复看机会，非硬性闹钟。</p>
        </div>
        <div className="ns-capture-controls">
          {state.realm_ids.length > 0 && (
            <div className="ns-field">
              <label className="ns-label" htmlFor={realmId}>惦记的话题归属</label>
              <select id={realmId} className="ns-select" disabled={busy || dirty} value={realm} onChange={e => setRealm(e.currentTarget.value)}>
                <option value="">全局识海</option>
                {state.realm_ids.filter(allowed).map(id => <option key={id} value={id}>{sources[id]}</option>)}
              </select>
            </div>
          )}
          <div className="ns-field">
            <label className="ns-label" htmlFor={hoursId}>推进时机</label>
            <select id={hoursId} className="ns-select" value={hours} onChange={e => setHours(e.currentTarget.value)}>
              <option value="0">立即交办（马上开始）</option>
              <option value="1">1 小时后</option>
              <option value="24">明天</option>
              <option value="72">3 天后</option>
              <option value="168">一周后</option>
            </select>
          </div>
          <button
            type="button"
            className="ns-btn ns-btn-primary"
            disabled={busy || selection !== undefined || !topic.trim()}
            onClick={() => update.mutate({
              action: 'remember',
              revision,
              topic: topic.trim(),
              hours: Number(hours),
              ...(hours === '0' ? { immediate: true } : {}),
              ...(realm ? { realm_id: realm } : {}),
            })}
          >
            {hours === '0' ? '立即交办' : '记下'}
          </button>
        </div>
      </div>

      {activity.topics.length === 0 ? (
        <p className="ns-empty-line">暂无正在惦记的话题。</p>
      ) : (
        activity.topics.map(t => (
          <article className="ns-card" key={t.id}>
            <div className="ns-card-head">
              <h4 className="ns-card-title">{t.title}</h4>
              <span className="ns-meta-time">
                {t.realm_id ? sources[t.realm_id] || '未授权域' : '全局'} · {t.goal_ref ? '目标跟踪' : t.user ? '你交代的' : '自主想法'}
                {t.due ? ` · ${t.snoozed ? '搁置到' : '复看'} ${new Date(t.due * 1000).toLocaleString()}` : ''}
              </span>
            </div>

            {activity.study && !t.signal_ref && (
              <ResearchTopic
                topic={t}
                revision={revision}
                canEnableAgent={activity.enabled && !paused && activity.daily_limit >= 2}
                busy={busy || (paused && !t.research)}
                update={update.mutate}
              />
            )}

            {t.goal_ref && (
              <div className="ns-hint">
                当前目标：{state.facts.find(f => f.goal_ref === t.goal_ref)?.text ?? '不在本次授权摘要中，状态未知'}
              </div>
            )}
            {!!t.feedback_at && (
              <div className="ns-meta-time">
                本人调整于 {new Date(t.feedback_at * 1000).toLocaleString()}
                {t.follow && ' · 长期关注'}
                {t.aside_only && (t.realm_id ? ' · 不单独提醒' : ' · 只在聊到时提')}
              </div>
            )}
            {t.correction && <div className="ns-callout is-teal">本人更正：{t.correction}</div>}
            {(t.note || t.question) && (
              <div className="ns-kv-grid">
                {t.note && <div className="ns-kv-box">暂时判断：{t.note}</div>}
                {t.question && <div className="ns-kv-box">待核实：{t.question}</div>}
              </div>
            )}
            {t.basis && <div className="ns-hint">参考：{t.basis}</div>}
            {!!t.checked_at && (
              <div className="ns-meta-time">
                上次复看：{new Date(t.checked_at * 1000).toLocaleString()}
                {!!t.unchanged && (t.due ? ' · 暂无新依据，延后复看' : ' · 暂无新依据，已搁置')}
              </div>
            )}
            {t.previous && (
              <details className="ns-disclosure">
                <summary>
                  <span>已取代的判断</span>
                  <IconChevronDown size={14} className="ns-disclosure-chevron" aria-hidden="true" />
                </summary>
                <div className="ns-disclosure-body">{t.previous}</div>
              </details>
            )}
            <TopicFeedback key={t.correction} topic={{ ...t, has_correction: !!t.correction }} busy={busy} revision={revision} update={update.mutate} />
            {t.draft && (
              <div className="ns-callout">
                <span className="ns-callout-eyebrow">待交流草稿</span>
                <span>想和你聊聊（未发送）：{t.draft}</span>
              </div>
            )}
            <div className="ns-card-foot">
              <span />
              <div className="ns-actions">
                <button type="button" className="ns-btn ns-btn-sm" disabled={busy} onClick={() => update.mutate({ action: 'snooze', revision, topic_id: t.id, hours: 24 })}>
                  搁置一天
                </button>
                <button type="button" className="ns-btn ns-btn-sm ns-btn-ghost" disabled={busy} onClick={() => update.mutate({ action: 'release', revision, topic_id: t.id })}>
                  不再惦记
                </button>
              </div>
            </div>
          </article>
        ))
      )}
    </section>
  )

  const lifecycleBlock = (
    <section id="ns-sec-lifecycle" className="ns-section" aria-label="代次与运行状态">
      <div className="ns-sec-head">
        <div className="ns-sec-title-wrap">
          <span className="ns-sec-num">{section === 'boundaries' ? '03' : '04'}</span>
          <h3 className="ns-sec-title">代次与重置</h3>
        </div>
        <span className="ns-meta-time">{statusText}</span>
      </div>
      <p className="ns-hint">
        {activity && activity.topics.length > 0 && !dirty
          ? '重新认识会停用自主思考并清除自主话题；仅需换会话请用「保留认识并轮换」。'
          : '所有认识与书房成果均保存在本机。'}
      </p>
      <div className="ns-actions">
        {generation > 0 && (
          <button
            type="button"
            className="ns-btn ns-btn-sm"
            disabled={paused ? busy : update.isPending && update.variables.action !== 'reflect'}
            onClick={() => update.mutate({ action: paused ? 'resume' : 'pause', revision })}
          >
            {paused ? '恢复运行' : '暂停思考'}
          </button>
        )}
        {generation > 0 && (
          <button type="button" className="ns-btn ns-btn-sm" disabled={busy || dirty || activity?.running} onClick={() => update.mutate({ action: 'rotate', revision })}>
            保留认识并轮换
          </button>
        )}
        <button
          type="button"
          className={`ns-btn ns-btn-sm${generation ? '' : ' ns-btn-primary'}`}
          disabled={busy || onlySenses}
          onClick={() => update.mutate({ action: generation ? 'refresh' : 'initialize', revision, realm_ids: selected, ...(selectedSenses.length && { senses: selectedSenses }) })}
        >
          {generation ? '重新认识' : '创建本机心室'}
        </button>
      </div>
    </section>
  )

  /* ---------- Full-Page Sub-Tab Modes (inside 分身 Space) ---------- */
  if (section === 'life') {
    const allPostcards = activity?.travel?.postcards ?? []
    const visiblePostcards = onlyBookmarkedPostcards ? allPostcards.filter(c => c.bookmarked) : allPostcards
    const allDreams = activity?.sleep?.dreams ?? []
    return (
      <div className="ns-life-page">
        {update.isError && <div className="ns-alert" role="alert">{update.error.message}</div>}
        {!activity ? (
          <p className="ns-empty-line">请先在「自我认识」或「边界设置」中启用本机心室。</p>
        ) : (
          <>
            {/* 01 游历明信片册 */}
            <section className="ns-section" aria-label="游历明信片册">
              <div className="ns-sec-head" style={{ flexWrap: 'wrap', gap: 10 }}>
                <div className="ns-sec-title-wrap">
                  <span className="ns-sec-num">01</span>
                  <h3 className="ns-sec-title">游历明信片册</h3>
                  <span className="ns-pill ns-tnum">{allPostcards.length}</span>
                </div>
                <div style={{ display: 'flex', gap: 8, alignItems: 'center', flexWrap: 'wrap' }}>
                  {allPostcards.length > 0 && (
                    <button
                      type="button"
                      className={`ns-btn ns-btn-sm${onlyBookmarkedPostcards ? ' ns-btn-primary' : ' ns-btn-ghost'}`}
                      onClick={() => setOnlyBookmarkedPostcards(v => !v)}
                    >
                      {onlyBookmarkedPostcards ? '仅看收藏 ★' : '筛选收藏'}
                    </button>
                  )}
                  <input
                    type="text"
                    className="ns-input"
                    style={{ width: 184, height: 30, fontSize: 12 }}
                    placeholder="想去哪？留空随机凑热闹"
                    maxLength={32}
                    value={travelDest}
                    disabled={busy || paused || !!activity.travel?.running}
                    onChange={e => setTravelDest(e.currentTarget.value)}
                    onKeyDown={e => {
                      if (e.key === 'Enter' && !busy && !paused && !activity.running && !activity.sleep?.running && !activity.travel?.running) {
                        e.preventDefault()
                        update.mutate({ action: 'travel_now', revision, destination: travelDest.trim() || undefined })
                        setTravelDest('')
                      }
                    }}
                  />
                  <button
                    type="button"
                    className="ns-btn ns-btn-sm ns-btn-primary"
                    disabled={busy || paused || activity.running || !!activity.sleep?.running || !!activity.travel?.running}
                    onClick={() => {
                      update.mutate({ action: 'travel_now', revision, destination: travelDest.trim() || undefined })
                      setTravelDest('')
                    }}
                  >
                    {activity.travel?.running ? '在路上…' : '出门放风'}
                  </button>
                </div>
              </div>

              {activity.travel?.running && (
                <div className="ns-status-banner" role="status">
                  {activity.travel.status || '分身正在外头放风拍胶片，稍后寄回明信片…'}
                </div>
              )}

              {visiblePostcards.length === 0 ? (
                <p className="ns-empty-line">
                  {onlyBookmarkedPostcards ? '还没有收藏的明信片。' : '还没寄回过明信片——输入一座城市或留空点「出门放风」，让分身带着 35mm 胶卷出去逛逛。'}
                </p>
              ) : (
                <div className="ns-dream-gallery">
                  {visiblePostcards.map((card, idx) => (
                    <article key={card.id} className={`ns-dream-card${idx === 0 ? ' is-featured' : ''}`}>
                      {card.image_url && card.image_status === 'ready' && (
                        <button
                          type="button"
                          className="ns-dream-art-frame ns-postcard-frame"
                          title="点击查看完整胶片明信片"
                          onClick={() => setPreviewDream({
                            url: card.image_url!,
                            title: card.title,
                            day: card.day,
                            subtitle: `35mm 明信片 · ${card.destination}${card.weather ? ` · ${card.weather}` : ''}`,
                            whisper: card.souvenir ? `带回的小手信：${card.souvenir}` : card.note,
                          })}
                        >
                          <img src={card.image_url} alt={card.title} className="ns-dream-art-img" loading="lazy" />
                          {(card.weather || card.local_time) && (
                            <span className="ns-postcard-film-badge">
                              {card.local_time ? `${card.local_time} · ` : ''}{card.weather || card.destination}
                            </span>
                          )}
                        </button>
                      )}
                      <div className="ns-dream-body">
                        <div className="ns-dream-kicker">
                          <span>POSTCARD · {card.destination} · {card.day}</span>
                          {card.weather && <span className="ns-meta-time">{card.weather}</span>}
                        </div>
                        <h4 className="ns-dream-title">《{card.title}》{card.bookmarked ? ' ★' : ''}</h4>
                        {card.happening && (
                          <div className="ns-dream-seeds">
                            <span className="ns-dream-seed ns-postcard-happening">凑热闹：{card.happening}</span>
                          </div>
                        )}
                        <p className="ns-dream-scene">{card.note}</p>
                        {card.souvenir && <p className="ns-dream-whisper">小手信：{card.souvenir}</p>}
                        <div className="ns-dream-actions">
                          <button
                            type="button"
                            className="ns-btn ns-btn-sm ns-btn-ghost"
                            disabled={busy}
                            onClick={() => update.mutate({ action: 'travel_bookmark', revision, postcard_id: card.id })}
                          >
                            {card.bookmarked ? '已收藏 ★' : '收藏明信片'}
                          </button>
                          {card.kept_as_topic ? (
                            <span className="ns-meta-time">已记入心流惦记</span>
                          ) : (
                            <button
                              type="button"
                              className="ns-btn ns-btn-sm"
                              disabled={busy || paused}
                              onClick={() => update.mutate({ action: 'travel_keep', revision, postcard_id: card.id })}
                            >
                              想去逛逛（记入惦记）
                            </button>
                          )}
                          <button
                            type="button"
                            className="ns-btn ns-btn-sm ns-btn-ghost"
                            disabled={busy}
                            onClick={() => update.mutate({ action: 'travel_delete', revision, postcard_id: card.id })}
                          >
                            移除
                          </button>
                        </div>
                      </div>
                    </article>
                  ))}
                </div>
              )}
            </section>

            {/* 02 梦境手记画卷 */}
            <section className="ns-section" aria-label="梦境手记画卷" style={{ marginTop: 28, paddingTop: 24, borderTop: '1px solid var(--ns-hairline)' }}>
              <div className="ns-sec-head" style={{ flexWrap: 'wrap', gap: 10 }}>
                <div className="ns-sec-title-wrap">
                  <span className="ns-sec-num">02</span>
                  <h3 className="ns-sec-title">梦境手记画卷</h3>
                  <span className="ns-pill ns-tnum">{allDreams.length}</span>
                </div>
                <div style={{ display: 'flex', gap: 8, alignItems: 'center' }}>
                  <span className="ns-meta-time">仅私人回味，不入正式记忆，满 7 场自然淡忘</span>
                  <button
                    type="button"
                    className="ns-btn ns-btn-sm"
                    disabled={busy || paused || activity.running || !!activity.sleep?.running || !!activity.travel?.running}
                    onClick={() => update.mutate({ action: 'dream_now', revision })}
                  >
                    {activity.sleep?.running ? '入梦中…' : '立即做个梦'}
                  </button>
                </div>
              </div>

              {activity.sleep?.running && (
                <div className="ns-status-banner" role="status">
                  {activity.sleep.status || '正在编织梦境并绘制画卷…'}
                </div>
              )}

              {allDreams.length === 0 ? (
                <p className="ns-empty-line">还没有留存的梦境手记——夜间整理记忆后会自动入梦，也可以点右上角「立即做个梦」。</p>
              ) : (
                <div className="ns-dream-gallery">
                  {allDreams.map(drm => (
                    <article key={drm.id} className="ns-dream-card">
                      {drm.image_url && drm.image_status === 'ready' && (
                        <button
                          type="button"
                          className="ns-dream-art-frame"
                          title="点击查看大图"
                          onClick={() => setPreviewDream({ url: drm.image_url!, title: drm.title, day: drm.day, subtitle: `${drm.day} · 梦境画卷`, whisper: drm.whisper })}
                        >
                          <img src={drm.image_url} alt={drm.title} className="ns-dream-art-img" loading="lazy" />
                        </button>
                      )}
                      <div className="ns-dream-body">
                        <div className="ns-dream-kicker">
                          <span>梦境手记 · {drm.day}</span>
                          {drm.image_model && <span className="ns-meta-time">{drm.image_model}</span>}
                        </div>
                        <h4 className="ns-dream-title">《{drm.title}》</h4>
                        <p className="ns-dream-scene">{drm.scene}</p>
                        {drm.whisper && <p className="ns-dream-whisper">{drm.whisper}</p>}
                        {drm.seeds && drm.seeds.length > 0 && (
                          <div className="ns-dream-seeds">
                            {drm.seeds.map((sd, i) => (
                              <span key={`${drm.id}-sd-${i}`} className="ns-dream-seed">{sd}</span>
                            ))}
                          </div>
                        )}
                        <div className="ns-dream-actions">
                          {drm.kept_as_topic ? (
                            <span className="ns-meta-time">已醒来记入心流惦记</span>
                          ) : (
                            <button
                              type="button"
                              className="ns-btn ns-btn-sm"
                              disabled={busy || paused}
                              onClick={() => update.mutate({ action: 'dream_keep', revision, dream_id: drm.id })}
                            >
                              醒来记下（转入惦记）
                            </button>
                          )}
                          <button
                            type="button"
                            className="ns-btn ns-btn-sm ns-btn-ghost"
                            disabled={busy}
                            onClick={() => update.mutate({ action: 'dream_forget', revision, dream_id: drm.id })}
                          >
                            忘掉这场梦
                          </button>
                        </div>
                      </div>
                    </article>
                  ))}
                </div>
              )}
            </section>
          </>
        )}

        {previewDream && (
          <div
            className="ns-dream-lightbox"
            role="dialog"
            aria-modal="true"
            aria-label={previewDream.title}
            onClick={() => setPreviewDream(null)}
            onKeyDown={e => { if (e.key === 'Escape') setPreviewDream(null) }}
          >
            <div className="ns-dream-lightbox-card" onClick={e => e.stopPropagation()}>
              <div className="ns-dream-lightbox-head">
                <div>
                  <span className="ns-dream-kicker">{previewDream.subtitle || `${previewDream.day} · 梦境画卷`}</span>
                  <strong className="ns-dream-lightbox-title">《{previewDream.title}》</strong>
                </div>
                <button type="button" className="ns-btn ns-btn-sm ns-btn-ghost" onClick={() => setPreviewDream(null)}>
                  关闭
                </button>
              </div>
              <img src={previewDream.url} alt={previewDream.title} className="ns-dream-lightbox-img" />
              {previewDream.whisper && <p className="ns-dream-whisper">{previewDream.whisper}</p>}
            </div>
          </div>
        )}
      </div>
    )
  }

  if (section === 'self') {
    return (
      <div className="ns-boundaries-grid">
        <div className="ns-boundaries-col">
          {update.isError && <div className="ns-alert" role="alert">{update.error.message}</div>}
          {selfUnderstandingBlock}
        </div>
        <div className="ns-boundaries-col">
          {longReviewBlock}
        </div>
      </div>
    )
  }

  if (section === 'study') {
    return (
      <div style={{ display: 'flex', flexDirection: 'column', gap: 20 }}>
        {update.isError && <div className="ns-alert" role="alert">{update.error.message}</div>}
        {activity ? (
          <StudyShelf state={state} busy={busy} update={update.mutate} initialBookId={initialBookId} />
        ) : (
          <p className="ns-empty-line">请先在「自我认识」或「边界设置」中启用本机心室。</p>
        )}
      </div>
    )
  }

  if (section === 'boundaries') {
    return (
      <div style={{ display: 'flex', flexDirection: 'column', gap: 16 }}>
        {update.isError && <div className="ns-alert" role="alert">{update.error.message}</div>}
        <div className="ns-boundaries-grid">
          <div className="ns-boundaries-col">
            {rhythmBlock}
          </div>
          <div className="ns-boundaries-col">
            {scopeAndSensesBlock}
            {lifecycleBlock}
          </div>
        </div>
      </div>
    )
  }

  /* ---------- Modal Mode (SelfChamber standalone trigger / /chat inbox) ---------- */
  return (
    <div className="ns-root ns-ws-shell">
      <header className="ns-ws-header">
        <div className="ns-ws-header-top">
          <div className="ns-ws-title-group">
            <h2 className="ns-ws-title">心室 · 边界与设置</h2>
            <span className={`ns-pill${paused ? ' is-mustard' : activity?.enabled ? ' is-teal' : ''}`}>
              <span className={`ns-dot${paused ? ' is-muted' : activity?.enabled ? ' is-live' : ' is-orange'}`} aria-hidden="true" />
              {statusText}
            </span>
          </div>
          <div className="ns-actions">
            {generation > 0 && (
              <button
                type="button"
                className="ns-btn ns-btn-sm"
                disabled={paused ? busy : update.isPending && update.variables.action !== 'reflect'}
                onClick={() => update.mutate({ action: paused ? 'resume' : 'pause', revision })}
              >
                {paused ? '恢复' : '暂停'}
              </button>
            )}
            {onClose && (
              <button type="button" className="ns-icon-close" aria-label="关闭心室" onClick={onClose}>
                <IconX size={16} aria-hidden="true" />
              </button>
            )}
          </div>
        </div>
        <div className="ns-ws-subbar">
          <nav className="ns-anchor-bar" aria-label="心室分区跳转">
            {ANCHORS.map(([id, label]) => (
              <button key={id} type="button" className="ns-anchor-link" onClick={() => jumpTo(id)}>
                {label}
              </button>
            ))}
          </nav>
          <span className="ns-meta-time">本机单独保存 · 默认只留草稿</span>
        </div>
      </header>

      <div className="ns-ws-scroll">
        <div className="ns-chamber-grid">
          <div className="ns-chamber-col">
            {generation > 0 && selfUnderstandingBlock}
            {scopeAndSensesBlock}
            {showReviewSection && longReviewBlock}
          </div>
          <div className="ns-chamber-col">
            {rhythmBlock}
            {topicsBlock}
            {activity && <StudyShelf state={state} busy={busy} update={update.mutate} />}
          </div>
        </div>
      </div>

      {update.isError && (
        <div style={{ padding: '0 24px 10px' }}>
          <div className="ns-alert" role="alert">{update.error.message}</div>
        </div>
      )}

      <footer className="ns-ws-footer">
        <span className="ns-hint" style={{ flex: '1 1 260px' }}>
          {activity && activity.topics.length > 0 && !dirty
            ? '重新认识会停用自主思考、归档当前消息，并清除自主话题、关注设置、更正和派生笔记。只想换会话请选「保留认识并轮换」。'
            : '所有认识与书房成果均保存在本机。'}
        </span>
        <div className="ns-actions">
          {generation > 0 && (
            <button type="button" className="ns-btn ns-btn-sm" disabled={busy || dirty || activity?.running} onClick={() => update.mutate({ action: 'rotate', revision })}>
              保留认识并轮换
            </button>
          )}
          <button
            type="button"
            className={`ns-btn ns-btn-sm${generation ? '' : ' ns-btn-primary'}`}
            disabled={busy || onlySenses}
            onClick={() => update.mutate({ action: generation ? 'refresh' : 'initialize', revision, realm_ids: selected, ...(selectedSenses.length && { senses: selectedSenses }) })}
          >
            {generation ? '重新认识' : '创建本机心室'}
          </button>
        </div>
      </footer>
    </div>
  )
}
