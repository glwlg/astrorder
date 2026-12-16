import { IconChevronDown, IconFlask, IconSearch, IconShieldCheck } from '@tabler/icons-react'
import { useMutation, useQuery } from '@tanstack/react-query'
import { useId, useState } from 'react'
import { api, authenticatedApiFetch, type NoosphereSelf, type NoosphereSelfAction } from '../../api/client'
import './noosphereSelf.css'

type Controls = { busy: boolean; update: (input: NoosphereSelfAction) => void }
type Topic = NonNullable<NoosphereSelf['activity']>['topics'][number]
type Book = NonNullable<NoosphereSelf['books']>[number]

const runStates = { running: '进行中', completed: '已结束', cancelled: '已中止', failed: '失败', discarded: '未保留结果', uncertain: '结果未知，未重试' }
const toolNames = { search: '公开检索', latest: '查阅成果', formula: '公式试算', extract: '文本提取', recall: '域内核实' }

export function ResearchTopic({ topic, revision, busy, update, canEnableAgent }: Controls & { topic: Topic; revision: number; canEnableAgent?: boolean }) {
  const termsId = useId()
  const pageId = useId()
  const [page, setPage] = useState('')
  const [terms, setTerms] = useState('')
  const [opened, setOpened] = useState(false)

  if (topic.research) {
    const agentDisabled = busy || (!topic.agent_session && !canEnableAgent)
    return (
      <div className="ns-study-box">
        <div className="ns-card-head">
          <span className="ns-pill is-orange">
            <IconSearch size={12} aria-hidden="true" />
            研究课题 · {topic.public_query ? `公开检索：${topic.public_query}` : topic.page || '仅使用已授权资料'}
          </span>
          <button
            type="button"
            className="ns-btn ns-btn-sm"
            disabled={busy}
            onClick={() => update({ action: 'stop_research', topic_id: topic.id, revision, agent_session: topic.agent_session })}
          >
            停止研究，保留惦记
          </button>
        </div>
        {!topic.page && !topic.public_query && (
          <label className={`ns-switch-card${topic.agent_session ? ' is-checked' : ''}${agentDisabled ? ' is-disabled' : ''}`}>
            <input
              type="checkbox"
              className="ns-sr-check"
              checked={!!topic.agent_session}
              disabled={agentDisabled}
              onChange={() => update(topic.agent_session
                ? { action: 'stop_agent', agent_session: topic.agent_session, topic_id: topic.id, revision }
                : { action: 'allow_agent', topic_id: topic.id, revision })}
            />
            <span className="ns-switch-copy">
              <span className="ns-switch-label">允许私人 Agent 复核 · {topic.title}</span>
              <span className="ns-switch-desc">本机受限运行。可查阅同课题成果或只读核实本域记忆与决定；实验开启时可试算或提取文本，每次最多两轮。</span>
            </span>
            <span className="ns-switch-track" aria-hidden="true" />
          </label>
        )}
      </div>
    )
  }

  if (!opened) {
    return (
      <div className="ns-actions">
        <button type="button" className="ns-btn ns-btn-sm" disabled={busy} onClick={() => setOpened(true)}>
          <IconFlask size={13} aria-hidden="true" />
          设为研究课题
        </button>
      </div>
    )
  }

  return (
    <div className="ns-study-box">
      {canEnableAgent && (
        <div className="ns-field">
          <label className="ns-label" htmlFor={termsId}>授权公开检索词（可选）</label>
          <input
            id={termsId}
            className="ns-input"
            maxLength={64}
            value={terms}
            disabled={!!page.trim()}
            placeholder="例如：HTTP Cache-Control"
            onChange={e => setTerms(e.currentTarget.value)}
          />
          <p className="ns-hint">只填 2–64 个公开字符，不含姓名或内部项目。原样发送至 MDN / 维基百科，每站最多读一页。</p>
        </div>
      )}
      <div className="ns-field">
        <label className="ns-label" htmlFor={pageId}>授权公开页面（可选）</label>
        <input
          id={pageId}
          className="ns-input"
          type="url"
          maxLength={1024}
          value={page}
          disabled={!!terms.trim()}
          placeholder="https://go.dev/doc/..."
          onChange={e => setPage(e.currentTarget.value)}
        />
        <p className="ns-hint">留空时不联网。仅支持白名单公开文档 HTTPS 正文页，不含查询参数。</p>
      </div>
      <div className="ns-actions">
        {terms.trim() ? (
          <button
            type="button"
            className="ns-btn ns-btn-sm ns-btn-primary"
            disabled={busy || !canEnableAgent || terms.trim().length < 2}
            onClick={() => { update({ action: 'search', topic_id: topic.id, revision, public_query: terms.trim() }); setOpened(false); setTerms('') }}
          >
            授权检索并对照来源
          </button>
        ) : (
          <button
            type="button"
            className="ns-btn ns-btn-sm ns-btn-primary"
            disabled={busy}
            onClick={() => { update({ action: 'research', topic_id: topic.id, revision, page: page.trim() }); setOpened(false) }}
          >
            {page.trim() ? '授权此页并开始研究' : '仅用已有资料研究'}
          </button>
        )}
        <button type="button" className="ns-btn ns-btn-sm ns-btn-ghost" onClick={() => { setOpened(false); setTerms(''); setPage('') }}>
          取消
        </button>
      </div>
    </div>
  )
}

export function StudyShelf({ state, busy, update }: Controls & { state: NoosphereSelf }) {
  const [opened, setOpened] = useState('')
  const { activity, revision, paused, books = [] } = state
  if (!activity) return null
  const studyDisabled = busy || (paused && !activity.study)
  const expDisabled = busy || (paused && !activity.experiments)
  const activeBook = books.find(b => b.id === opened)

  return (
    <section id="ns-sec-study" className="ns-section" aria-label="私人书房">
      <div className="ns-sec-head">
        <div className="ns-sec-title-wrap">
          <span className="ns-sec-num">STUDY</span>
          <h3 className="ns-sec-title">私人书房</h3>
          <span className="ns-pill ns-tnum">{books.length} / 32 份</span>
        </div>
        <span className="ns-meta-time">本机保存 · 关闭创作不删旧稿</span>
      </div>

      {activity.enabled && (
        <div className="ns-fact-list">
          <label className={`ns-switch-card${activity.study ? ' is-checked' : ''}${studyDisabled ? ' is-disabled' : ''}`}>
            <input
              type="checkbox"
              className="ns-sr-check"
              checked={!!activity.study}
              disabled={studyDisabled}
              onChange={e => update({ action: e.currentTarget.checked ? 'allow_study' : 'stop_study', revision })}
            />
            <span className="ns-switch-copy">
              <span className="ns-switch-label">允许自主研究和创作</span>
              <span className="ns-switch-desc">沿用每日轮次预算；联网需逐课题授权，不修改项目文件。</span>
            </span>
            <span className="ns-switch-track" aria-hidden="true" />
          </label>
          {activity.study && (
            <label className={`ns-switch-card${activity.experiments ? ' is-checked' : ''}${expDisabled ? ' is-disabled' : ''}`}>
              <input
                type="checkbox"
                className="ns-sr-check"
                checked={!!activity.experiments}
                disabled={expDisabled}
                onChange={e => update({ action: e.currentTarget.checked ? 'allow_experiments' : 'stop_experiments', revision })}
              />
              <span className="ns-switch-copy">
                <span className="ns-switch-label">允许受限原型实验</span>
                <span className="ns-switch-desc">仅内存试算 x、y 四则表达式或正则提取，不执行脚本或访问网络。</span>
              </span>
              <span className="ns-switch-track" aria-hidden="true" />
            </label>
          )}
        </div>
      )}

      {!!activity.agent_runs?.length && (
        <details className="ns-disclosure">
          <summary>
            <span>私人 Agent · 最近 {activity.agent_runs.length} 次复核记录</span>
            <IconChevronDown size={14} className="ns-disclosure-chevron" aria-hidden="true" />
          </summary>
          <div className="ns-disclosure-body">
            {activity.agent_runs.map(run => (
              <div key={run.id} className="ns-tnum">
                {new Date(run.started_at * 1000).toLocaleString()} · 第 {run.generation} 代 · {activity.topics.find(t => t.id === run.topic_id)?.title ?? '已移除课题'}
                {' · '}{runStates[run.state]} · 预留 {run.requests} 轮{run.tool && ` · ${toolNames[run.tool]}`}
              </div>
            ))}
          </div>
        </details>
      )}

      {books.length === 0 ? (
        <p className="ns-empty-line">书房暂无成果。开启自主研究后，识海整理的笔记与试算将陈列于此。</p>
      ) : (
        <div className="ns-study-split">
          <div className="ns-study-catalog" role="list" aria-label="书房目录">
            {books.map((book, idx) => {
              const isOpen = opened === book.id
              return (
                <div className="ns-book-card" key={book.id} role="listitem">
                  <button
                    type="button"
                    className={`ns-book-trigger${isOpen ? ' is-active' : ''}`}
                    aria-expanded={isOpen}
                    onClick={() => setOpened(isOpen ? '' : book.id)}
                  >
                    <div style={{ minWidth: 0, display: 'flex', flexDirection: 'column', gap: 4 }}>
                      <div style={{ display: 'flex', alignItems: 'baseline', gap: 8 }}>
                        <span className="ns-sec-num">{String(idx + 1).padStart(2, '0')}</span>
                        <span className="ns-book-title">{book.kept ? '已保留 · ' : ''}{book.title}</span>
                      </div>
                      <div className="ns-meta-time">{book.status} · {new Date(book.created_at * 1000).toLocaleDateString()}</div>
                    </div>
                  </button>
                </div>
              )
            })}
          </div>
          <div className="ns-study-reader">
            {activeBook ? (
              <StudyPreview key={activeBook.id} book={activeBook} state={state} busy={busy} update={update} />
            ) : (
              <p className="ns-sec-caption" style={{ marginTop: 12 }}>
                选择左侧目录中的任意一份书房成果，阅读完整笔记、核查来源摘录或运行受限试算。
              </p>
            )}
          </div>
        </div>
      )}
    </section>
  )
}

function StudyPreview({ book, state, busy, update }: Controls & { book: Book; state: NoosphereSelf }) {
  const inputId = useId()
  const [input, setInput] = useState('')
  const [confirm, setConfirm] = useState(false)
  const query = useQuery({ queryKey: ['astrorder', 'noosphere', 'study', book.id, book.sha256], queryFn: () => api.getStudyArtifact(book.id), retry: false, gcTime: 0 })
  const trial = useMutation({ mutationFn: (value: string) => api.tryStudyArtifact(book.id, value), retry: false, gcTime: 0 })
  const download = useMutation({ mutationFn: async () => {
    const response = await authenticatedApiFetch(`/api/v1/noosphere/self/artifacts/${encodeURIComponent(book.id)}`)
    if (!response.ok) throw new Error('无法导出，文件已变化或授权失效')
    const url = URL.createObjectURL(await response.blob())
    const link = document.createElement('a')
    link.download = `study-${book.id}.json`
    link.href = url
    link.click()
    URL.revokeObjectURL(url)
  } })

  if (query.isError) return <div className="ns-book-body"><div className="ns-alert" role="alert">文件已变化或授权失效，无法预览。</div></div>
  const doc = query.data
  if (!doc) return <div className="ns-book-body"><div className="ns-hint" role="status">正在校验成果…</div></div>

  const { activity, revision } = state
  const canTry = activity?.enabled && activity.study && activity.experiments && !state.paused && (doc.kind === 'formula' || doc.kind === 'extract')

  return (
    <div className="ns-book-body">
      <div style={{ display: 'flex', flexDirection: 'column', gap: 6 }}>
        <h4 className="ns-card-title" style={{ fontSize: 20 }}>{doc.title}</h4>
        <div className="ns-meta-time">
          模型：{doc.model} · {doc.public_query ? `公开检索：${doc.public_query}` : `依据：${doc.sources?.join('、') || '课题或合成样例'}`}
        </div>
      </div>

      <div style={{ fontSize: 14, lineHeight: 1.78, color: 'var(--ns-ink-body)' }}>{doc.method}</div>
      <div className="ns-callout">
        <span className="ns-callout-eyebrow">适用局限</span>
        <span>局限：{doc.limits}</span>
      </div>

      {doc.references?.map((ref, index) => (
        <details className="ns-disclosure" key={ref.url}>
          <summary>
            <span>[{index + 1}] {ref.title} · {new Date(ref.fetched_at * 1000).toLocaleString()}</span>
            <IconChevronDown size={14} className="ns-disclosure-chevron" aria-hidden="true" />
          </summary>
          <div className="ns-disclosure-body">
            <div>原文摘录：{ref.quote}</div>
            <div className="ns-mono" style={{ fontSize: 11 }}>{ref.url}</div>
            <div className="ns-mono" style={{ fontSize: 11 }}>摘录 SHA-256：{ref.excerpt_sha256}</div>
          </div>
        </details>
      ))}
      {doc.page && <div className="ns-kv-box" style={{ fontSize: 12.5 }}>公开资料：{doc.page}{'\n'}{doc.excerpt}</div>}
      {doc.program && <code className="ns-code-block">{doc.program}</code>}
      {doc.cases && doc.cases.length > 0 && (
        <div className="ns-fact-list">
          {doc.cases.map((c, i) => (
            <div className="ns-fact-row ns-mono" style={{ fontSize: 12 }} key={i}>
              输入 {c.input} · 预期 {JSON.stringify(c.want)} · 实际 {doc.results ? JSON.stringify(doc.results[i]) : '未运行'}
            </div>
          ))}
        </div>
      )}
      {canTry && (
        <div className="ns-capture-box">
          <div className="ns-capture-controls">
            <div className="ns-field">
              <label className="ns-label" htmlFor={inputId}>{doc.kind === 'formula' ? '试算输入（x,y）' : '待提取文本'}</label>
              <input
                id={inputId}
                className="ns-input"
                maxLength={1024}
                disabled={trial.isPending}
                value={input}
                onChange={e => { setInput(e.currentTarget.value); trial.reset() }}
              />
            </div>
            <button type="button" className="ns-btn ns-btn-primary" disabled={trial.isPending} onClick={() => trial.mutate(input)}>
              {trial.isPending ? '运行中…' : '本机试跑'}
            </button>
          </div>
          {trial.data && <div className="ns-status-banner" role="status">结果：{trial.data.result || '未匹配'}</div>}
          {trial.isError && <div className="ns-alert" role="alert">无法运行，请检查输入和实验授权。</div>}
        </div>
      )}
      <div className="ns-sha-chip">
        <IconShieldCheck size={13} aria-hidden="true" />
        <span>SHA-256：{book.sha256}</span>
      </div>
      <div className="ns-card-foot">
        <div className="ns-actions">
          <button type="button" className="ns-btn ns-btn-sm" disabled={busy} onClick={() => update({ action: 'keep_artifact', revision, artifact_id: book.id })}>
            {book.kept ? '取消保留' : '保留'}
          </button>
          <button type="button" className="ns-btn ns-btn-sm" disabled={download.isPending} onClick={() => download.mutate()}>
            {download.isPending ? '导出中…' : '导出 JSON'}
          </button>
        </div>
        <div className="ns-actions">
          {!book.kept && (
            <button
              type="button"
              className="ns-btn ns-btn-sm ns-btn-danger"
              disabled={busy}
              onClick={() => confirm ? update({ action: 'delete_artifact', revision, artifact_id: book.id }) : setConfirm(true)}
            >
              {confirm ? '确认删除本机文件' : '删除'}
            </button>
          )}
          {confirm && (
            <button type="button" className="ns-btn ns-btn-sm ns-btn-ghost" onClick={() => setConfirm(false)}>
              取消删除
            </button>
          )}
        </div>
      </div>
      {download.isError && <div className="ns-alert" role="alert">{download.error.message}</div>}
    </div>
  )
}
