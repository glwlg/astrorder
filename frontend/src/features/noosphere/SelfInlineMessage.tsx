import { IconBook2, IconChevronDown, IconMail, IconSend, IconShieldCheck, IconSparkles, IconX } from '@tabler/icons-react'
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { useId, useState } from 'react'
import { api, type NoosphereSelf, type SelfMessage } from '../../api/client'
import { MarkdownContent } from '../../components/MarkdownContent'
import { newCommandId } from '../../domain/semantics'
import { TopicFeedback } from './TopicFeedback'
import './noosphereSelf.css'

const inboxKey = ['astrorder', 'noosphere', 'inbox'] as const

type Topic = NonNullable<NoosphereSelf['activity']>['topics'][number]
type Book = NonNullable<NoosphereSelf['books']>[number]

export function SelfInlineMessageCard({
  message,
  quotedBody,
  scopeLabel,
  revision,
}: {
  message: SelfMessage
  quotedBody?: string
  scopeLabel: string
  revision: number
}) {
  const client = useQueryClient()
  const replyId = useId()
  const [expanded, setExpanded] = useState(Boolean(message.read_at))
  const [replying, setReplying] = useState(false)
  const [draft, setDraft] = useState({ id: '', text: '' })

  const refresh = () => {
    void client.invalidateQueries({ queryKey: inboxKey })
    void client.invalidateQueries({ queryKey: ['astrorder', 'noosphere', 'self'] })
  }

  const read = useMutation({ mutationFn: (id: string) => api.readSelfMessage(id), onSuccess: refresh })
  const send = useMutation({
    mutationFn: (payload: { id: string; reply_to: string; text: string }) => api.replySelfMessage(payload),
    networkMode: 'always',
    retry: false,
    gcTime: 0,
    onSuccess: () => {
      setDraft({ id: '', text: '' })
      setReplying(false)
    },
    onSettled: refresh,
  })
  const feedback = useMutation({
    mutationFn: (payload: Parameters<typeof api.updateNoosphereSelf>[0]) => api.updateNoosphereSelf(payload),
    networkMode: 'always',
    retry: false,
    gcTime: 0,
    onSettled: () => void client.invalidateQueries({ queryKey: ['astrorder', 'noosphere'] }),
  })

  const openAndRead = () => {
    setExpanded(true)
    if (!message.read_at && !read.isPending) {
      read.mutate(message.id)
    }
  }

  const timestamp = new Date(message.created_at * 1000).toLocaleString()

  if (message.role === 'receipt') {
    return (
      <div className="ns-root ns-inline-wrap" data-testid={`nuh-self-msg-${message.id}`}>
        <div className="ns-inline-receipt">
          <span className="ns-pill">投递状态</span>
          <span className={`ns-pill${message.realm_id ? ' is-cobalt' : ''}`}>{scopeLabel}</span>
          <span>{message.title}：{message.body}</span>
          <span className="ns-meta-time">{timestamp}</span>
        </div>
      </div>
    )
  }

  if (message.role === 'user') {
    return (
      <div className="ns-root ns-inline-wrap is-user" data-testid={`nuh-self-msg-${message.id}`}>
        <article className="ns-inline-card is-user">
          <div className="ns-card-head">
            <div className="ns-pill-row">
              <span className="ns-pill">我的引用回复</span>
              <span className={`ns-pill${message.realm_id ? ' is-cobalt' : ''}`}>{scopeLabel}</span>
              <span className="ns-card-title" style={{ fontSize: 13 }}>{message.title}</span>
            </div>
            <span className="ns-meta-time">{timestamp}</span>
          </div>
          {quotedBody && <div className="ns-callout">引用：{quotedBody}</div>}
          <div className="ns-inline-body">{message.body}</div>
          <div className="ns-actions">
            <button
              type="button"
              className="ns-btn ns-btn-sm"
              disabled={feedback.isPending}
              onClick={() => feedback.mutate({ action: 'continue', topic_id: message.topic_id, message_id: message.id, revision })}
            >
              将这条回复交给心室继续探索
            </button>
            {feedback.isSuccess && <span className="ns-status-banner" role="status">已记下，等待下一次复看。</span>}
          </div>
          {feedback.error && <div className="ns-alert" role="alert">{feedback.error.message}</div>}
        </article>
      </div>
    )
  }

  // Unread assistant message stays collapsed until user explicitly opens it (preserves lazy-read privacy).
  if (!expanded && !message.read_at) {
    return (
      <div className="ns-root ns-inline-wrap" data-testid={`nuh-self-msg-${message.id}`}>
        <article className="ns-inline-card is-unread">
          <div className="ns-card-head">
            <div className="ns-pill-row">
              <span className="ns-dot is-orange" aria-hidden="true" />
              <span className="ns-pill is-orange">识海来信 · 未读</span>
              <span className={`ns-pill${message.realm_id ? ' is-cobalt' : ''}`}>{scopeLabel}</span>
              {message.origin && <span className="ns-pill">{message.origin}</span>}
            </div>
            <span className="ns-meta-time">{timestamp}</span>
          </div>
          <div className="ns-card-head">
            <h4 className="ns-card-title">{message.title}</h4>
            <button type="button" className="ns-btn ns-btn-sm ns-btn-primary" onClick={openAndRead}>
              <IconMail size={13} aria-hidden="true" />
              展开阅读
            </button>
          </div>
        </article>
      </div>
    )
  }

  return (
    <div className="ns-root ns-inline-wrap" data-testid={`nuh-self-msg-${message.id}`}>
      <article className="ns-inline-card">
        <div className="ns-card-head">
          <div className="ns-pill-row">
            <span className="ns-pill is-orange">
              <IconSparkles size={11} aria-hidden="true" />
              识海主动来信
            </span>
            <span className={`ns-pill${message.realm_id ? ' is-cobalt' : ''}`}>{scopeLabel}</span>
            {message.origin && <span className="ns-pill">缘起：{message.origin}</span>}
          </div>
          <span className="ns-meta-time">{timestamp}</span>
        </div>

        <h4 className="ns-card-title">{message.title}</h4>
        {quotedBody && (
          <div className="ns-callout">
            <span className="ns-callout-eyebrow">引用上下文</span>
            <span>引用：{quotedBody}</span>
          </div>
        )}
        <div className="ns-inline-body ns-md"><MarkdownContent value={message.body} /></div>

        <div className="ns-card-foot">
          <div className="ns-actions">
            {!replying && (
              <button
                type="button"
                className="ns-btn ns-btn-sm ns-btn-primary"
                onClick={() => { setReplying(true); send.reset() }}
              >
                <IconSend size={12} aria-hidden="true" />
                引用回复
              </button>
            )}
            {!draft.text && (
              <>
                <button
                  type="button"
                  className="ns-btn ns-btn-sm"
                  disabled={feedback.isPending}
                  onClick={() => feedback.mutate({ action: 'snooze', topic_id: message.topic_id, hours: 24, revision })}
                >
                  稍后再想
                </button>
                <button
                  type="button"
                  className="ns-btn ns-btn-sm ns-btn-ghost"
                  disabled={feedback.isPending}
                  onClick={() => feedback.mutate({ action: 'release', topic_id: message.topic_id, revision })}
                >
                  放下话题
                </button>
              </>
            )}
          </div>
        </div>

        {replying && (
          <div className="ns-composer-card">
            <div className="ns-field">
              <label className="ns-label" htmlFor={replyId}>引用回复 · {message.title}</label>
              <p className="ns-hint">
                {message.realm_id ? `将原消息和回复发到「${scopeLabel}」当前绑定的对话。` : '只使用该话题的可见对话，由已授权模型接着聊。'}
              </p>
              <textarea
                id={replyId}
                className="ns-textarea"
                rows={2}
                maxLength={2000}
                disabled={send.isPending}
                value={draft.text}
                placeholder="直接接着这条消息聊…"
                onChange={(e) => setDraft({ id: newCommandId(), text: e.currentTarget.value })}
              />
            </div>
            <div className="ns-actions" style={{ justifyContent: 'flex-end' }}>
              <button
                type="button"
                className="ns-btn ns-btn-sm"
                disabled={send.isPending}
                onClick={() => { setDraft({ id: '', text: '' }); setReplying(false); send.reset() }}
              >
                取消引用
              </button>
              <button
                type="button"
                className="ns-btn ns-btn-sm ns-btn-primary"
                disabled={send.isPending || !draft.text.trim()}
                onClick={() => send.mutate({ ...draft, reply_to: message.id })}
              >
                {send.isPending ? '发送中…' : '发送回复'}
              </button>
            </div>
          </div>
        )}

        {!draft.text && (
          <TopicFeedback
            key={feedback.isSuccess ? feedback.data.revision : message.id}
            topic={{ ...message, id: message.topic_id }}
            messageId={message.id}
            revision={revision}
            busy={feedback.isPending || send.isPending}
            update={feedback.mutate}
          />
        )}

        {feedback.isSuccess && <div className="ns-status-banner" role="status">已更新这条惦记。</div>}
        {(send.error || read.error || feedback.error) && (
          <div className="ns-alert" role="alert">{(send.error || read.error || feedback.error)?.message}</div>
        )}
      </article>
    </div>
  )
}

export type SelfIntentBannerState =
  | { kind: 'notice'; tone: 'ok' | 'warn'; title: string; detail?: string; fallbackText?: string }
  | { kind: 'pick_topic'; action: 'snooze' | 'release'; hours?: number; query: string; revision: number; candidates: Topic[]; sources: Record<string, string> }
  | { kind: 'book'; book: Book }
  | { kind: 'pick_book'; query: string; candidates: Book[] }

export function SelfChatIntentCard({
  state,
  busy,
  onPickTopic,
  onPickBook,
  onFallbackSend,
  onClose,
}: {
  state: SelfIntentBannerState
  busy: boolean
  onPickTopic: (topic: Topic) => void
  onPickBook: (book: Book) => void
  onFallbackSend?: (text: string) => void
  onClose: () => void
}) {
  return (
    <div className="ns-root ns-intent-dock" role="status" data-testid="nuh-self-intent-card">
      <div className="ns-card-head">
        <div className="ns-pill-row">
          <span className="ns-pill is-orange">
            <IconSparkles size={11} aria-hidden="true" />
            心室快捷操作
          </span>
          {state.kind === 'notice' && <strong style={{ fontSize: 13 }}>{state.title}</strong>}
          {state.kind === 'pick_topic' && (
            <strong style={{ fontSize: 13 }}>
              找到 {state.candidates.length} 条与「{state.query}」相关的惦记，请选择要{state.action === 'release' ? '放下' : '搁置'}的一项
            </strong>
          )}
          {state.kind === 'pick_book' && (
            <strong style={{ fontSize: 13 }}>书房有 {state.candidates.length} 份可见成果，请选择查看</strong>
          )}
          {state.kind === 'book' && (
            <strong style={{ fontSize: 13 }}>书房成果 · {state.book.title}</strong>
          )}
        </div>
        <button type="button" className="ns-icon-close" style={{ width: 26, height: 26 }} aria-label="关闭提示" onClick={onClose}>
          <IconX size={13} aria-hidden="true" />
        </button>
      </div>

      {state.kind === 'notice' && (
        <>
          {state.detail && <p className="ns-hint">{state.detail}</p>}
          {state.fallbackText && onFallbackSend && (
            <div className="ns-actions">
              <button type="button" className="ns-btn ns-btn-sm" onClick={() => onFallbackSend(state.fallbackText!)}>
                改为发给当前对话
              </button>
            </div>
          )}
        </>
      )}

      {state.kind === 'pick_topic' && (
        <div className="ns-actions">
          {state.candidates.map((t) => (
            <button key={t.id} type="button" className="ns-btn ns-btn-sm" disabled={busy} onClick={() => onPickTopic(t)}>
              {t.realm_id ? `${state.sources[t.realm_id] || '分域'} · ` : '全局 · '}{t.title}
            </button>
          ))}
        </div>
      )}

      {state.kind === 'pick_book' && (
        <div className="ns-actions">
          {state.candidates.map((b) => (
            <button key={b.id} type="button" className="ns-btn ns-btn-sm" onClick={() => onPickBook(b)}>
              <IconBook2 size={13} aria-hidden="true" />
              {b.title}
            </button>
          ))}
        </div>
      )}

      {state.kind === 'book' && <InlineBookDetail book={state.book} />}
    </div>
  )
}

function InlineBookDetail({ book }: { book: Book }) {
  const [showDetail, setShowDetail] = useState(false)
  const query = useQuery({
    queryKey: ['astrorder', 'noosphere', 'study', book.id, book.sha256],
    queryFn: () => api.getStudyArtifact(book.id),
    enabled: showDetail,
    retry: false,
    gcTime: 0,
  })
  return (
    <div style={{ display: 'flex', flexDirection: 'column', gap: 8 }}>
      <div className="ns-pill-row">
        <span className="ns-pill is-teal">{book.status}</span>
        {book.kept && <span className="ns-pill">已保留</span>}
        <span className="ns-meta-time">{new Date(book.created_at * 1000).toLocaleString()}</span>
        <button type="button" className="ns-btn ns-btn-sm" onClick={() => setShowDetail((v) => !v)}>
          <span>{showDetail ? '收起详情' : '查看详情'}</span>
          <IconChevronDown size={13} style={showDetail ? { transform: 'rotate(180deg)' } : undefined} aria-hidden="true" />
        </button>
      </div>
      {showDetail && (
        query.isError ? (
          <div className="ns-alert" role="alert">成果已变化或授权失效，无法预览。</div>
        ) : !query.data ? (
          <p className="ns-hint" role="status">正在校验成果…</p>
        ) : (
          <div style={{ display: 'flex', flexDirection: 'column', gap: 6 }}>
            <div style={{ fontSize: 12.5, lineHeight: 1.6 }}>{query.data.method}</div>
            {query.data.program && <code className="ns-code-block">{query.data.program}</code>}
            <div className="ns-hint">局限：{query.data.limits}</div>
            <div className="ns-sha-chip">
              <IconShieldCheck size={12} aria-hidden="true" />
              <span>SHA-256：{book.sha256}</span>
            </div>
          </div>
        )
      )}
    </div>
  )
}
