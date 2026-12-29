import { IconArrowUpRight, IconChevronDown, IconClock, IconRefresh } from '@tabler/icons-react'
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { useId, useState } from 'react'
import { api, type NoosphereSelfAction, type SelfFlow } from '../../api/client'
import { SelfChamberSection, type SelfChamberSectionKey } from './SelfChamber'
import { SelfInbox } from './SelfInbox'
import { ResearchTopic } from './StudyShelf'
import { TopicFeedback } from './TopicFeedback'
import './noosphereSelf.css'

type Topic = SelfFlow['topics'][number]
type TwinTab = 'flow' | SelfChamberSectionKey

const date = (at: number) => new Date(at * 1000).toLocaleString()
const formatDuration = (start?: number, end?: number) => {
  if (!start || !end || end < start) return ''
  const sec = Math.max(1, end - start)
  if (sec < 60) return `${sec} 秒`
  const min = Math.floor(sec / 60)
  const rem = sec % 60
  return rem ? `${min} 分 ${rem} 秒` : `${min} 分`
}
const runStateLabel = (state: string) => {
  switch (state) {
    case 'running': return '思考中'
    case 'completed': return '已完成'
    case 'failed': return '执行失败'
    case 'discarded': return '已跳过'
    case 'cancelled': return '已中止'
    case 'uncertain': return '结果未知'
    default: return state
  }
}
const formatTokenCount = (n?: number) => {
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

const STREAM_META = [
  { key: 'recent', num: '02', name: '最近在想', sub: '持续观察与校准中', empty: '还没有待复看的想法。' },
  { key: 'research', num: '03', name: '正在探索', sub: '已授权课题研究 · 成品归档于私人书房', empty: '目前没有研究课题。' },
  { key: 'draft', num: '01', name: '想和你聊聊', sub: '已准备好简短草稿', empty: '没有未发草稿。' },
] as const

const TWIN_SUBTABS: Array<{ id: TwinTab; label: string }> = [
  { id: 'flow', label: '心流与惦记' },
  { id: 'life', label: '梦境与游历' },
  { id: 'self', label: '自我认识' },
  { id: 'study', label: '私人书房' },
  { id: 'boundaries', label: '边界设置' },
]

function TwinGoldSigil({ active }: { active: boolean }) {
  return (
    <svg width="52" height="52" viewBox="0 0 52 52" fill="none" aria-hidden="true" style={{ flex: 'none' }}>
      <circle cx="26" cy="26" r="24" stroke="var(--ns-hairline)" strokeWidth="1" />
      <circle
        cx="26"
        cy="26"
        r="17"
        stroke={active ? 'var(--ns-gold)' : 'var(--ns-hairline)'}
        strokeWidth="1.2"
        strokeDasharray={active ? undefined : '3 3'}
      />
      <circle cx="26" cy="26" r="9.5" stroke="var(--ns-ink)" strokeWidth="1" strokeOpacity="0.22" />
      <circle cx="26" cy="26" r="3.2" fill={active ? 'var(--ns-gold)' : 'var(--ns-ink-soft)'} />
    </svg>
  )
}

export function Mindstream({ realm, onClearRealm }: { realm: string; onClearRealm?: () => void }) {
  const client = useQueryClient()
  const topicInputId = useId()
  const realmSelectId = useId()
  const hoursSelectId = useId()
  const [subTab, setSubTab] = useState<TwinTab>('flow')
  const [previewDream, setPreviewDream] = useState<{ url: string; title: string; day: string; subtitle?: string; whisper?: string } | null>(null)
  const [focusBookId, setFocusBookId] = useState<string | undefined>(undefined)
  const [thread, setThread] = useState<Pick<Topic, 'id' | 'title'>>()
  const [newTopic, setNewTopic] = useState('')
  const [newRealm, setNewRealm] = useState('')
  const [newHours, setNewHours] = useState('24')

  const queryKey = ['astrorder', 'noosphere', 'inbox', 'flow', realm]
  const query = useQuery({
    queryKey,
    queryFn: () => api.getSelfFlow(realm),
    retry: false,
    gcTime: 0,
    refetchOnReconnect: 'always',
    refetchInterval: q => (q.state.data?.running || q.state.data?.travel_running || q.state.data?.topics?.some(t => t.urgent) ? 3_000 : 60_000),
  })
  const selfQuery = useQuery({
    queryKey: ['astrorder', 'noosphere', 'self'],
    queryFn: api.getNoosphereSelf,
    enabled: subTab === 'flow',
    retry: false,
    gcTime: 0,
    refetchOnReconnect: 'always',
    refetchInterval: q => (q.state.data?.activity?.running || query.data?.running ? 2_500 : false),
  })
  const update = useMutation({
    mutationFn: (input: NoosphereSelfAction) => api.updateSelfFlow(realm, input),
    networkMode: 'always',
    retry: false,
    gcTime: 0,
    onSuccess: nextState => {
      client.setQueryData(queryKey, nextState)
      void client.invalidateQueries({ queryKey: ['astrorder', 'noosphere', 'self'] })
      void client.invalidateQueries({ queryKey: ['astrorder', 'noosphere', 'inbox', 'history'] })
      void client.invalidateQueries({ queryKey: ['astrorder', 'noosphere', 'overview'] })
      void client.invalidateQueries({ queryKey: ['astrorder', 'noosphere', 'sidebar-pulse'] })
    },
    onError: () => { void query.refetch() },
  })
  const selfUpdate = useMutation({
    mutationFn: api.updateNoosphereSelf,
    networkMode: 'always',
    retry: false,
    gcTime: 0,
    onSuccess: (nextSelf, input) => {
      if (input.action === 'remember') setNewTopic('')
      client.setQueryData(['astrorder', 'noosphere', 'self'], nextSelf)
      void client.invalidateQueries({ queryKey: ['astrorder', 'noosphere', 'inbox', 'flow'] })
    },
    onError: () => {
      void selfQuery.refetch()
      void query.refetch()
    },
  })

  const state = query.data
  const selfData = selfQuery.data
  const selfActivity = selfData?.activity
  const selfBooks = selfData?.books ?? []
  const selfSources = selfData?.sources ?? {}
  const allRuns = state?.runs ?? selfActivity?.agent_runs ?? []
  const isRunningNow = Boolean(state?.running || selfActivity?.running)
  const lastRunAt = state?.last_run || selfActivity?.last_run || 0
  const lastRunStatus = state?.status || selfActivity?.status || ''
  const lastRunTrigger = state?.trigger || selfActivity?.trigger || ''
  const busy = query.isFetching || update.isPending || selfUpdate.isPending
  const sections: [Topic[], Topic[], Topic[]] = [[], [], []]
  for (const topic of state?.topics ?? []) sections[topic.draft ? 2 : topic.research ? 1 : 0].push(topic)

  const leadTopic = sections[2][0] ?? sections[0][0] ?? sections[1][0]

  const openBookInStudy = (bookId: string) => {
    setFocusBookId(bookId)
    setSubTab('study')
  }

  const renderSection = (index: 0 | 1 | 2) => {
    const meta = STREAM_META[index]
    const items = [...sections[index]].sort((a, b) => (b.checked_at || 0) - (a.checked_at || 0))
    return (
      <section className="ns-section" key={meta.key} aria-label={meta.name}>
        <div className="ns-sec-head">
          <div className="ns-sec-title-wrap">
            <h3 className="ns-sec-title ns-tnum">{meta.name} · {items.length}</h3>
          </div>
          <span className="ns-meta-time">{meta.sub}</span>
        </div>

        {!items.length && <p className="ns-empty-line">{meta.empty}</p>}

        {items.map((t, idx) => {
          const target = { revision: state!.revision, topic_id: t.id }
          const sourceLabel = t.research ? '研究课题' : t.user ? '你交代的' : t.follow ? '长期关注' : '自主想法'
          const selfTopic = selfActivity?.topics?.find(x => x.id === t.id)
          const linkedBook = selfBooks.find(b => (b.topic_id && b.topic_id === t.id) || b.title === t.title)
          const topicRuns = allRuns.filter(r => r.topic_id === t.id)
          const latestRun = topicRuns[0]
          const topicRunning = Boolean(latestRun?.state === 'running' || (isRunningNow && t.urgent))
          const latestDur = latestRun ? formatDuration(latestRun.started_at, latestRun.finished_at) : ''
          const hideLongStudyNote = Boolean(t.research && linkedBook)
          return (
            <article className="ns-entry-row" key={t.id}>
              <span className="ns-entry-num">{String(idx + 1).padStart(2, '0')}</span>
              <div className="ns-entry-body">
                <div className="ns-card-head">
                  <div className="ns-pill-row">
                    <span className="ns-pill is-cobalt">{t.realm || '全局'}</span>
                    <span className={`ns-pill${t.research || t.draft ? ' is-orange' : ''}`}>{sourceLabel}</span>
                    {topicRunning ? (
                      <span className="ns-pill is-gold">思考中…</span>
                    ) : latestRun ? (
                      <span className={`ns-pill${latestRun.state === 'failed' || latestRun.state === 'uncertain' ? ' is-orange' : ''}`}>
                        {runStateLabel(latestRun.state)}{latestDur ? ` · ${latestDur}` : ''}
                      </span>
                    ) : null}
                    {linkedBook ? (
                      <button
                        type="button"
                        className="ns-gold-link"
                        style={{ fontSize: 12 }}
                        onClick={() => openBookInStudy(linkedBook.id)}
                      >
                        书房成果：{linkedBook.status}
                        <IconArrowUpRight size={12} aria-hidden="true" />
                      </button>
                    ) : latestRun?.state === 'completed' && !latestRun.book_id ? (
                      <span className="ns-meta-time">本轮未写入书房</span>
                    ) : null}
                  </div>
                  {!!t.checked_at && <span className="ns-meta-time">{date(t.checked_at)}</span>}
                </div>

                <h4 className="ns-card-title">
                  {t.urgent && <span className="ns-pill is-gold" style={{ marginRight: 6 }}>交办中</span>}
                  {t.title}
                </h4>

                {t.deliverables && t.deliverables.length > 0 && (
                  <div className="ns-actions" style={{ marginTop: 4 }}>
                    {t.deliverables.map((d, i) => (
                      <span key={`${d.kind}-${d.target}-${i}`} className="ns-pill is-gold" title={d.target}>
                        {d.kind === 'session' ? '会话' : d.kind === 'project' ? '项目' : d.kind === 'bot' ? 'Bot' : d.kind === 'proposal' ? '提案' : '文件'} · {d.label}
                      </span>
                    ))}
                  </div>
                )}

                {t.draft && (
                  <div className="ns-callout">
                    <span className="ns-callout-eyebrow">未发送草稿</span>
                    <span>未发送：{t.draft}</span>
                  </div>
                )}

                {hideLongStudyNote ? (
                  t.question && (
                    <div className="ns-kv-box">待核实：{t.question}</div>
                  )
                ) : (
                  (t.note || t.question) && (
                    <div className="ns-kv-grid">
                      {t.note && <div className="ns-kv-box">暂时判断：{t.note}</div>}
                      {t.question && <div className="ns-kv-box">待核实：{t.question}</div>}
                    </div>
                  )
                )}

                {selfData && selfActivity?.study && selfTopic && !selfTopic.signal_ref && (
                  <ResearchTopic
                    topic={selfTopic}
                    revision={selfData.revision}
                    canEnableAgent={selfActivity.enabled && !selfData.paused && selfActivity.daily_limit >= 2}
                    busy={busy || (selfData.paused && !selfTopic.research)}
                    update={selfUpdate.mutate}
                  />
                )}

                {selfData && selfTopic && (
                  <TopicFeedback
                    key={selfTopic.correction}
                    topic={{ ...selfTopic, has_correction: !!selfTopic.correction }}
                    busy={busy}
                    revision={selfData.revision}
                    update={selfUpdate.mutate}
                  />
                )}

                <details className="ns-disclosure">
                  <summary>
                    <span>{topicRuns.length > 0 ? `执行记录与来源（${topicRuns.length} 次）` : '为什么想到这个？'}</span>
                    <IconChevronDown size={14} className="ns-disclosure-chevron" aria-hidden="true" />
                  </summary>
                  <div className="ns-disclosure-body">
                    <div>{t.origin || (t.user ? '你交代的惦记' : t.follow ? '你关注的话题' : '暂无触发记录')}{!!t.checked_at && ` · ${date(t.checked_at)}`}</div>
                    {t.basis && <div>依据：{t.basis}</div>}
                    {t.previous && <div>原判断：{t.previous}</div>}
                    {topicRuns.length > 0 && (
                      <div style={{ display: 'flex', flexDirection: 'column', gap: 6, marginTop: 6, paddingTop: 6, borderTop: '1px solid var(--ns-hairline)' }}>
                        {topicRuns.slice(0, 5).map(run => {
                          const dur = formatDuration(run.started_at, run.finished_at)
                          return (
                            <div key={run.id} style={{ display: 'flex', flexWrap: 'wrap', alignItems: 'center', gap: 6, fontSize: 12 }}>
                              <span className="ns-meta-time">{date(run.started_at)}</span>
                              {run.trigger && <span className="ns-pill">{run.trigger}</span>}
                              <span className={`ns-pill${run.state === 'running' ? ' is-gold' : run.state === 'failed' ? ' is-orange' : ''}`}>
                                {runStateLabel(run.state)}{dur ? ` · ${dur}` : ''}
                              </span>
                              {run.book_id && (
                                <button type="button" className="ns-gold-link" style={{ fontSize: 12 }} onClick={() => openBookInStudy(run.book_id!)}>
                                  看书房成果
                                  <IconArrowUpRight size={11} aria-hidden="true" />
                                </button>
                              )}
                              {run.summary && <span style={{ color: 'var(--ns-ink-mid)' }}>{run.summary}</span>}
                            </div>
                          )
                        })}
                      </div>
                    )}
                  </div>
                </details>

                <div className="ns-card-foot">
                  <span className="ns-meta-time" style={{ display: 'inline-flex', alignItems: 'center', gap: 5 }}>
                    <IconClock size={12} aria-hidden="true" />
                    <span>{t.due ? `${t.snoozed ? '搁置到' : '最早复看'} ${date(t.due)}` : '未安排复看'}{t.aside_only && ' · 不单独提醒'}</span>
                  </span>
                  <div className="ns-actions">
                    {linkedBook && (
                      <button type="button" className="ns-btn ns-btn-sm" onClick={() => openBookInStudy(linkedBook.id)}>
                        去书房看成果
                      </button>
                    )}
                    {t.contacted && (
                      <button type="button" className="ns-btn ns-btn-sm ns-btn-primary" onClick={() => setThread({ id: t.id, title: t.title })}>
                        接着聊
                      </button>
                    )}
                    <button type="button" className="ns-btn ns-btn-sm" disabled={busy} onClick={() => update.mutate({ ...target, action: 'revisit' })}>
                      继续思考
                    </button>
                    <button type="button" className="ns-btn ns-btn-sm ns-btn-ghost" disabled={busy} onClick={() => update.mutate({ ...target, action: 'snooze', hours: 24 })}>
                      搁置一天
                    </button>
                    <button type="button" className="ns-btn ns-btn-sm ns-btn-ghost" disabled={busy} onClick={() => update.mutate({ ...target, action: 'release' })}>
                      放下
                    </button>
                  </div>
                </div>
              </div>
            </article>
          )
        })}
      </section>
    )
  }

  return (
    <div className="noo-space-scroll ns-root" tabIndex={0} role="region" aria-label="心流内容">
      <div className="ns-twin-shell">
        {/* Asymmetric 66/34 Editorial Spotlight Hero */}
        <header className="ns-twin-hero">
          <div className="ns-twin-hero-left">
            <div className="ns-twin-eyebrow">
              <span>数字分身</span>
              <span>·</span>
              <span>{realm ? '单域筛选' : '统一视角'}</span>
              {state && (
                <>
                  <span>·</span>
                  <span>{state.enabled ? '自主思考运行中' : '自主思考未运行'}</span>
                </>
              )}
              {realm && onClearRealm && (
                <>
                  <span>·</span>
                  <button type="button" className="ns-gold-link" style={{ fontSize: 11 }} onClick={onClearRealm}>
                    查看全部思绪
                  </button>
                </>
              )}
            </div>
            <h2 className="ns-twin-headline">
              {leadTopic ? leadTopic.title : '安静思索中，等待值得留下的话题'}
            </h2>
            <p className="ns-twin-lead-quote">
              {leadTopic?.draft || leadTopic?.note || leadTopic?.basis || (
                '一个完整的数字分身，跨领域持续观察、研究与惦记；所有对话仍严格回到各自的上下文。'
              )}
            </p>
          </div>

          <div className="ns-twin-hero-right">
            <div className="ns-twin-sigil-row">
              <TwinGoldSigil active={Boolean(state?.enabled)} />
              <div className="ns-twin-sigil-meta">
                <span className="ns-twin-status-line">
                  <span className={`ns-dot${state?.enabled ? ' is-live' : ' is-muted'}`} aria-hidden="true" />
                  <span>{selfActivity?.running ? '数字分身思考中…' : state?.enabled ? '数字分身在线' : '静默待命'}</span>
                </span>
                {state && (
                  <span className="ns-twin-telemetry">
                    活跃 {state.topics.length} · 待聊 {sections[2].length} · 探索 {sections[1].length}
                    {selfActivity?.agent_id ? ` · 今日 Token ${formatTokenCount(selfActivity.tokens_used)} / ${formatTokenCount(selfActivity.daily_token_budget ?? 100_000_000)}` : ''}
                  </span>
                )}
              </div>
            </div>
            <div className="ns-actions">
              <SelfInbox />
              <button
                type="button"
                className="ns-gold-link"
                onClick={() => setSubTab('boundaries')}
              >
                调整边界与节律
                <IconArrowUpRight size={13} aria-hidden="true" />
              </button>
              <button
                type="button"
                className="ns-btn ns-btn-sm ns-btn-ghost"
                disabled={query.isFetching}
                onClick={() => {
                  void query.refetch()
                  void selfQuery.refetch()
                }}
              >
                <IconRefresh size={13} aria-hidden="true" />
                {query.isFetching ? '刷新中…' : '刷新心流'}
              </button>
            </div>
          </div>
        </header>

        {/* 4 Underline Sub-Tabs: 心流与惦记 | 自我认识 | 私人书房 | 边界设置 */}
        <div className="ns-subtabs-bar">
          <div className="ns-subtabs-list" role="tablist" aria-label="分身空间视图">
            {TWIN_SUBTABS.map(tab => (
              <button
                key={tab.id}
                type="button"
                role="tab"
                className="ns-subtab-btn"
                aria-selected={subTab === tab.id}
                onClick={() => {
                  if (tab.id !== 'study') setFocusBookId(undefined)
                  setSubTab(tab.id)
                }}
              >
                {tab.label}
              </button>
            ))}
          </div>
          {subTab === 'flow' && state && (
            <span className="ns-meta-time" data-testid="ns-flow-run-status">
              {isRunningNow
                ? `正在思考（${lastRunTrigger || '推进中'}）…`
                : lastRunAt && lastRunStatus
                  ? `最近执行 ${date(lastRunAt)} · ${lastRunStatus}`
                  : state.enabled
                    ? (selfActivity?.agent_id ? '点击「继续思考」会立即唤醒分身深入推进并输出书房成果' : '继续思考会安排复看，不立即发消息')
                    : '自主思考未运行，复看安排仅保存'}
            </span>
          )}
        </div>

        {/* Sub-Tab 1: 心流与惦记 (Single Unified Topic Workspace) */}
        {subTab === 'flow' && (
          query.isError ? (
            <div className="ns-alert" role="alert">心流读取失败，请刷新重试。</div>
          ) : !state ? (
            <div className="ns-sec-caption" role="status">正在读取…</div>
          ) : (
            <div style={{ display: 'flex', flexDirection: 'column', gap: 18 }}>
              {(update.error || selfUpdate.error) && (
                <div className="ns-alert" role="alert">{(update.error || selfUpdate.error)?.message}</div>
              )}
              {update.isSuccess && (
                <div className="ns-status-banner" role="status">
                  {update.variables.action === 'release'
                    ? '已放下话题。'
                    : update.variables.action === 'snooze'
                      ? '已搁置一天。'
                      : update.variables.action === 'dream_keep'
                        ? '已把梦境灵感记入心流惦记。'
                        : update.variables.action === 'dream_dismiss'
                          ? '已阅收起，仍保存在「梦境与游历」画卷中。'
                          : update.variables.action === 'dream_forget'
                            ? '已淡忘这场梦。'
                            : update.variables.action === 'travel_keep'
                              ? '已把明信片里的地方记入心流惦记。'
                              : update.variables.action === 'travel_bookmark'
                                ? '已更新明信片收藏状态。'
                                : update.variables.action === 'travel_dismiss'
                                  ? '已阅收起，仍保存在「梦境与游历」明信片册中。'
                                  : update.variables.action === 'travel_delete'
                                    ? '已移除这张明信片。'
                                    : '已安排复看。'}
                </div>
              )}

              {state.travel_running && (
                <div className="ns-status-banner" role="status">
                  分身正在外头放风{state.travel_dest ? `（${state.travel_dest}）` : ''}，稍后寄回一张 35mm 胶片明信片…
                </div>
              )}

              {state.latest_postcard && (
                <article className="ns-dream-card ns-dream-card-flow" aria-label="旅途明信片">
                  {state.latest_postcard.image_url && state.latest_postcard.image_status === 'ready' && (
                    <button
                      type="button"
                      className="ns-dream-art-frame ns-postcard-frame"
                      title="点击查看完整胶片明信片"
                      onClick={() => setPreviewDream({
                        url: state.latest_postcard!.image_url!,
                        title: state.latest_postcard!.title,
                        day: state.latest_postcard!.day,
                        subtitle: `35mm 明信片 · ${state.latest_postcard!.destination}${state.latest_postcard!.weather ? ` · ${state.latest_postcard!.weather}` : ''}`,
                        whisper: state.latest_postcard!.souvenir ? `带回的小手信：${state.latest_postcard!.souvenir}` : state.latest_postcard!.note,
                      })}
                    >
                      <img src={state.latest_postcard.image_url} alt={state.latest_postcard.title} className="ns-dream-art-img" loading="lazy" />
                      {(state.latest_postcard.weather || state.latest_postcard.local_time) && (
                        <span className="ns-postcard-film-badge">
                          {state.latest_postcard.local_time ? `${state.latest_postcard.local_time} · ` : ''}{state.latest_postcard.weather || state.latest_postcard.destination}
                        </span>
                      )}
                    </button>
                  )}
                  <div className="ns-dream-body">
                    <div className="ns-dream-kicker">
                      <span>POSTCARD · {state.latest_postcard.destination} · {state.latest_postcard.day}</span>
                      {state.latest_postcard.weather && <span className="ns-meta-time">{state.latest_postcard.weather}</span>}
                    </div>
                    <h4 className="ns-dream-title">《{state.latest_postcard.title}》</h4>
                    {state.latest_postcard.happening && (
                      <div className="ns-dream-seeds">
                        <span className="ns-dream-seed ns-postcard-happening">凑热闹：{state.latest_postcard.happening}</span>
                      </div>
                    )}
                    <p className="ns-dream-scene">{state.latest_postcard.note}</p>
                    {state.latest_postcard.souvenir && <p className="ns-dream-whisper">小手信：{state.latest_postcard.souvenir}</p>}
                    <div className="ns-dream-actions">
                      <button
                        type="button"
                        className="ns-btn ns-btn-sm ns-btn-ghost"
                        disabled={busy}
                        onClick={() => update.mutate({ action: 'travel_bookmark', revision: state.revision, postcard_id: state.latest_postcard!.id })}
                      >
                        {state.latest_postcard.bookmarked ? '已收藏' : '收藏明信片'}
                      </button>
                      {state.latest_postcard.kept_as_topic ? (
                        <span className="ns-meta-time">已记入心流惦记</span>
                      ) : (
                        <button
                          type="button"
                          className="ns-btn ns-btn-sm"
                          disabled={busy || !!selfData?.paused}
                          onClick={() => update.mutate({ action: 'travel_keep', revision: state.revision, postcard_id: state.latest_postcard!.id })}
                        >
                          想去逛逛（记入惦记）
                        </button>
                      )}
                      <button
                        type="button"
                        className="ns-btn ns-btn-sm ns-btn-ghost"
                        disabled={busy}
                        onClick={() => update.mutate({ action: 'travel_dismiss', revision: state.revision, postcard_id: state.latest_postcard!.id })}
                      >
                        已阅收起
                      </button>
                    </div>
                  </div>
                </article>
              )}

              {state.latest_dream && (
                <article className="ns-dream-card ns-dream-card-flow" aria-label="昨夜一梦">
                  {state.latest_dream.image_url && state.latest_dream.image_status === 'ready' && (
                    <button
                      type="button"
                      className="ns-dream-art-frame"
                      title="点击查看完整梦境画面"
                      onClick={() => setPreviewDream({
                        url: state.latest_dream!.image_url!,
                        title: state.latest_dream!.title,
                        day: state.latest_dream!.day,
                        whisper: state.latest_dream!.whisper,
                      })}
                    >
                      <img src={state.latest_dream.image_url} alt={state.latest_dream.title} className="ns-dream-art-img" loading="lazy" />
                    </button>
                  )}
                  <div className="ns-dream-body">
                    <div className="ns-dream-kicker">
                      <span>昨夜一梦 · {state.latest_dream.day}</span>
                      <span className="ns-meta-time">仅私人回味，不入正式记忆</span>
                    </div>
                    <h4 className="ns-dream-title">《{state.latest_dream.title}》</h4>
                    <p className="ns-dream-scene">{state.latest_dream.scene}</p>
                    {state.latest_dream.whisper && <p className="ns-dream-whisper">{state.latest_dream.whisper}</p>}
                    <div className="ns-dream-actions">
                      {state.latest_dream.kept_as_topic ? (
                        <span className="ns-meta-time">已醒来记入心流惦记</span>
                      ) : (
                        <button
                          type="button"
                          className="ns-btn ns-btn-sm"
                          disabled={busy || !!selfData?.paused}
                          onClick={() => update.mutate({ action: 'dream_keep', revision: state.revision, dream_id: state.latest_dream!.id })}
                        >
                          醒来记下（转入惦记）
                        </button>
                      )}
                      <button
                        type="button"
                        className="ns-btn ns-btn-sm ns-btn-ghost"
                        disabled={busy}
                        onClick={() => update.mutate({ action: 'dream_dismiss', revision: state.revision, dream_id: state.latest_dream!.id })}
                      >
                        已阅收起
                      </button>
                    </div>
                  </div>
                </article>
              )}

              {selfData && selfData.generation > 0 && (
                <div className="ns-capture-box">
                  <div className="ns-field">
                    <label className="ns-label" htmlFor={topicInputId}>帮我惦记</label>
                    <input
                      id={topicInputId}
                      className="ns-input"
                      placeholder="下次想再看什么？"
                      value={newTopic}
                      maxLength={120}
                      disabled={busy}
                      onChange={e => setNewTopic(e.currentTarget.value)}
                    />
                    <p className="ns-hint">复看机会，非硬性闹钟；可随时在下方升格为研究课题。</p>
                  </div>
                  <div className="ns-capture-controls">
                    {selfData.realm_ids.length > 0 && (
                      <div className="ns-field">
                        <label className="ns-label" htmlFor={realmSelectId}>话题归属</label>
                        <select id={realmSelectId} className="ns-select" disabled={busy || selfData.stale} value={newRealm} onChange={e => setNewRealm(e.currentTarget.value)}>
                          <option value="">全局识海</option>
                          {selfData.realm_ids.filter(id => Object.hasOwn(selfSources, id)).map(id => (
                            <option key={id} value={id}>{selfSources[id]}</option>
                          ))}
                        </select>
                      </div>
                    )}
                    <div className="ns-field">
                      <label className="ns-label" htmlFor={hoursSelectId}>推进时机</label>
                      <select id={hoursSelectId} className="ns-select" value={newHours} onChange={e => setNewHours(e.currentTarget.value)}>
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
                      disabled={busy || !newTopic.trim()}
                      onClick={() => selfUpdate.mutate({
                        action: 'remember',
                        revision: selfData.revision,
                        topic: newTopic.trim(),
                        hours: Number(newHours),
                        ...(newHours === '0' ? { immediate: true } : {}),
                        ...(newRealm ? { realm_id: newRealm } : {}),
                      })}
                    >
                      {newHours === '0' ? '立即交办' : '记下'}
                    </button>
                    {(state.topics.length > 0 || state.released.length > 0) && (
                      <button
                        type="button"
                        className="ns-btn ns-btn-sm ns-btn-ghost"
                        disabled={busy || selfActivity?.running}
                        title="清空所有活跃与归档想法，并重置分身对话上下文（保留你已收藏的书房成果）"
                        onClick={() => {
                          if (window.confirm('确定清空分身全部旧想法并重置对话上下文吗？（已收藏的书房成果和预算设置会保留）')) {
                            selfUpdate.mutate({ action: 'clear_topics', revision: selfData.revision })
                          }
                        }}
                      >
                        清空想法重置
                      </button>
                    )}
                  </div>
                </div>
              )}

              <div className="ns-flow-grid">
                <div className="ns-flow-col-main">
                  {renderSection(2)}
                  {renderSection(0)}
                  {renderSection(1)}
                </div>

                <aside className="ns-flow-col-side" aria-label="已经放下">
                  <section className="ns-section" style={{ borderTop: 0, paddingTop: 4 }}>
                    <div className="ns-sec-head">
                      <div className="ns-sec-title-wrap">
                        <span className="ns-sec-num">04</span>
                        <h3 className="ns-sec-title ns-tnum">已经放下 · {state.released.length}</h3>
                      </div>
                    </div>
                    <p className="ns-sec-caption">近 30 天的普通话题。重拾将新建惦记，不恢复旧笔记或研究授权。</p>
                    {!state.released.length ? (
                      <p className="ns-empty-line">近期没有放下的话题。</p>
                    ) : (
                      <div className="ns-archive-list">
                        {state.released.map(t => (
                          <article key={t.id} className="ns-archive-row">
                            <div className="ns-archive-info">
                              <div className="ns-archive-title">{t.title}</div>
                              <div className="ns-meta-time">{t.realm || '全局'} · {t.faded ? '自然淡出' : '主动放下'} · {date(t.at)}</div>
                            </div>
                            <button
                              type="button"
                              className="ns-btn ns-btn-sm"
                              disabled={busy}
                              onClick={() => update.mutate({ action: 'reopen', topic_id: t.id, revision: state.revision })}
                            >
                              重新惦记
                            </button>
                          </article>
                        ))}
                      </div>
                    )}
                  </section>
                </aside>
              </div>
            </div>
          )
        )}

        {/* Sub-Tabs 2-4: 自我认识 | 私人书房 | 边界设置 (Full-Page Embedded) */}
        {subTab !== 'flow' && <SelfChamberSection section={subTab} initialBookId={subTab === 'study' ? focusBookId : undefined} />}
      </div>

      {thread && <SelfInbox thread={{ ...thread, close: () => setThread(undefined) }} />}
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
                <span className="ns-dream-kicker">{previewDream.subtitle || `${previewDream.day} · 昨夜一梦`}</span>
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
