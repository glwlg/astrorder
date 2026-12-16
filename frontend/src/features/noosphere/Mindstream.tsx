import { IconArrowUpRight, IconChevronDown, IconClock, IconRefresh } from '@tabler/icons-react'
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { useState } from 'react'
import { api, type NoosphereSelfAction, type SelfFlow } from '../../api/client'
import { SelfChamberSection, type SelfChamberSectionKey } from './SelfChamber'
import { SelfInbox } from './SelfInbox'
import './noosphereSelf.css'

type Topic = SelfFlow['topics'][number]
type TwinTab = 'flow' | SelfChamberSectionKey

const date = (at: number) => new Date(at * 1000).toLocaleString()

const STREAM_META = [
  { key: 'recent', num: '02', name: '最近在想', sub: '持续观察与校准中', empty: '还没有待复看的想法。' },
  { key: 'research', num: '03', name: '正在探索', sub: '已授权课题研究', empty: '目前没有研究课题。' },
  { key: 'draft', num: '01', name: '想和你聊聊', sub: '已准备好简短草稿', empty: '没有未发草稿。' },
] as const

const TWIN_SUBTABS: Array<{ id: TwinTab; label: string }> = [
  { id: 'flow', label: '心流与惦记' },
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

export function Mindstream({ realm }: { realm: string }) {
  const client = useQueryClient()
  const [subTab, setSubTab] = useState<TwinTab>('flow')
  const [thread, setThread] = useState<Pick<Topic, 'id' | 'title'>>()
  const queryKey = ['astrorder', 'noosphere', 'inbox', 'flow', realm]
  const query = useQuery({ queryKey, queryFn: () => api.getSelfFlow(realm), retry: false, gcTime: 0, refetchOnReconnect: 'always', refetchInterval: 60_000 })
  const update = useMutation({
    mutationFn: (input: NoosphereSelfAction) => api.updateSelfFlow(realm, input), networkMode: 'always', retry: false, gcTime: 0,
    onSuccess: state => {
      client.setQueryData(queryKey, state)
      void client.invalidateQueries({ queryKey: ['astrorder', 'noosphere', 'self'] })
      void client.invalidateQueries({ queryKey: ['astrorder', 'noosphere', 'inbox', 'history'] })
    },
    onError: () => { void query.refetch() },
  })

  const state = query.data
  const busy = query.isFetching || update.isPending
  const sections: [Topic[], Topic[], Topic[]] = [[], [], []]
  for (const topic of state?.topics ?? []) sections[topic.draft ? 2 : topic.research ? 1 : 0].push(topic)

  const leadTopic = sections[2][0] ?? sections[0][0] ?? sections[1][0]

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
          return (
            <article className="ns-entry-row" key={t.id}>
              <span className="ns-entry-num">{String(idx + 1).padStart(2, '0')}</span>
              <div className="ns-entry-body">
                <div className="ns-card-head">
                  <div className="ns-pill-row">
                    <span className="ns-pill is-cobalt">{t.realm || '全局'}</span>
                    <span className={`ns-pill${t.research || t.draft ? ' is-orange' : ''}`}>{sourceLabel}</span>
                  </div>
                  {!!t.checked_at && <span className="ns-meta-time">{date(t.checked_at)}</span>}
                </div>

                <h4 className="ns-card-title">{t.title}</h4>

                {t.draft && (
                  <div className="ns-callout">
                    <span className="ns-callout-eyebrow">未发送草稿</span>
                    <span>未发送：{t.draft}</span>
                  </div>
                )}

                {(t.note || t.question) && (
                  <div className="ns-kv-grid">
                    {t.note && <div className="ns-kv-box">暂时判断：{t.note}</div>}
                    {t.question && <div className="ns-kv-box">待核实：{t.question}</div>}
                  </div>
                )}

                <details className="ns-disclosure">
                  <summary>
                    <span>为什么想到这个？</span>
                    <IconChevronDown size={14} className="ns-disclosure-chevron" aria-hidden="true" />
                  </summary>
                  <div className="ns-disclosure-body">
                    <div>{t.origin || (t.user ? '你交代的惦记' : t.follow ? '你关注的话题' : '暂无触发记录')}{!!t.checked_at && ` · ${date(t.checked_at)}`}</div>
                    {t.basis && <div>依据：{t.basis}</div>}
                    {t.previous && <div>原判断：{t.previous}</div>}
                  </div>
                </details>

                <div className="ns-card-foot">
                  <span className="ns-meta-time" style={{ display: 'inline-flex', alignItems: 'center', gap: 5 }}>
                    <IconClock size={12} aria-hidden="true" />
                    <span>{t.due ? `${t.snoozed ? '搁置到' : '最早复看'} ${date(t.due)}` : '未安排复看'}{t.aside_only && ' · 不单独提醒'}</span>
                  </span>
                  <div className="ns-actions">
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
        {/* Asymmetric 66/34 Editorial Spotlight Hero (1:1 editorial-twin-v2.png) */}
        <header className="ns-twin-hero">
          <div className="ns-twin-hero-left">
            <div className="ns-twin-eyebrow">
              <span>此刻思绪</span>
              <span>·</span>
              <span>{realm ? '当前领域' : '全景视角'}</span>
              {state && (
                <>
                  <span>·</span>
                  <span>{state.enabled ? '自主思考运行中' : '自主思考未运行'}</span>
                </>
              )}
            </div>
            <h2 className="ns-twin-headline">
              {leadTopic ? leadTopic.title : '安静思索中，等待值得留下的话题'}
            </h2>
            <p className="ns-twin-lead-quote">
              {leadTopic?.draft || leadTopic?.note || leadTopic?.basis || (realm
                ? '这里只显示当前领域的心流与惦记；全局想法与长期反思汇集在全景视角中。'
                : '全景汇集已授权的思绪、研究课题与惦记，所有对话仍严格回到各自的上下文。')}
            </p>
          </div>

          <div className="ns-twin-hero-right">
            <div className="ns-twin-sigil-row">
              <TwinGoldSigil active={Boolean(state?.enabled)} />
              <div className="ns-twin-sigil-meta">
                <span className="ns-twin-status-line">
                  <span className={`ns-dot${state?.enabled ? ' is-live' : ' is-muted'}`} aria-hidden="true" />
                  <span>{state?.enabled ? '数字分身在线' : '静默待命'}</span>
                </span>
                {state && (
                  <span className="ns-twin-telemetry">
                    活跃 {state.topics.length} · 待聊 {sections[2].length} · 探索 {sections[1].length}
                  </span>
                )}
              </div>
            </div>
            <div className="ns-actions">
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
                onClick={() => void query.refetch()}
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
                onClick={() => setSubTab(tab.id)}
              >
                {tab.label}
              </button>
            ))}
          </div>
          {subTab === 'flow' && state && (
            <span className="ns-meta-time">
              {state.enabled ? '继续思考会安排复看，不立即发消息' : '自主思考未运行，复看安排仅保存'}
            </span>
          )}
        </div>

        {/* Sub-Tab 1: 心流与惦记 */}
        {subTab === 'flow' && (
          query.isError ? (
            <div className="ns-alert" role="alert">心流读取失败，请刷新重试。</div>
          ) : !state ? (
            <div className="ns-sec-caption" role="status">正在读取…</div>
          ) : (
            <div style={{ display: 'flex', flexDirection: 'column', gap: 18 }}>
              {update.error && <div className="ns-alert" role="alert">{update.error.message}</div>}
              {update.isSuccess && (
                <div className="ns-status-banner" role="status">
                  {update.variables.action === 'release' ? '已放下话题。' : update.variables.action === 'snooze' ? '已搁置一天。' : '已安排复看。'}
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
        {subTab !== 'flow' && <SelfChamberSection section={subTab} />}
      </div>

      {thread && <SelfInbox thread={{ ...thread, close: () => setThread(undefined) }} />}
    </div>
  )
}
