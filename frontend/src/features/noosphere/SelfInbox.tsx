import { Group, Modal } from '@mantine/core'
import { IconArrowUpRight, IconMail, IconMessageCircle, IconPlus, IconX } from '@tabler/icons-react'
import { useInfiniteQuery, useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { useEffect, useId, useMemo, useRef, useState } from 'react'
import { api, type SelfMessage } from '../../api/client'
import { MarkdownContent } from '../../components/MarkdownContent'
import { newCommandId } from '../../domain/semantics'
import { usePluginSettingsStore, WORKSPACE_NOOSPHERE_PLUGIN_ID } from '../plugins/pluginSettingsStore'
import { SelfChamber } from './SelfChamber'
import { TopicFeedback } from './TopicFeedback'
import './noosphereSelf.css'

const inboxKey = ['astrorder', 'noosphere', 'inbox'] as const

type Props = { placement?: 'island' | 'chat' | 'mobile' | 'page'; suppressed?: boolean; thread?: { id: string; title: string; close: () => void } }

export type SelfInboxWorkspaceProps = {
  embedded?: boolean
  thread?: { id: string; title: string; close: () => void }
  autoOpenUnread?: boolean
  unread?: number
  onClose?: () => void
  onDraftChange?: (hasDraft: boolean) => void
  onJumpToRealm?: (realmId: string) => void
  onOpenFlow?: () => void
}

type InboxThread = {
  topicId: string
  title: string
  realmId: string
  origin: string
  latest: SelfMessage
  latestAssistant?: SelfMessage
  messages: SelfMessage[]
  unreadIds: string[]
}

function groupThreads(items: SelfMessage[]): InboxThread[] {
  const byTopic = new Map<string, SelfMessage[]>()
  for (const m of items) {
    const key = m.topic_id || m.id
    const bucket = byTopic.get(key)
    if (bucket) bucket.push(m)
    else byTopic.set(key, [m])
  }
  const threads: InboxThread[] = []
  for (const [topicId, group] of byTopic) {
    const chronological = [...group].sort((a, b) => (a.created_at - b.created_at) || (a.cursor - b.cursor))
    const latest = chronological[chronological.length - 1]
    const latestAssistant = [...chronological].reverse().find(m => m.role === 'assistant')
    const firstWithOrigin = chronological.find(m => m.origin)
    threads.push({
      topicId,
      title: latest.title || latestAssistant?.title || '未命名话题',
      realmId: latest.realm_id || latestAssistant?.realm_id || '',
      origin: firstWithOrigin?.origin || '',
      latest,
      latestAssistant,
      messages: chronological,
      unreadIds: chronological.filter(m => !m.read_at).map(m => m.id),
    })
  }
  threads.sort((a, b) => (b.latest.created_at - a.latest.created_at) || (b.latest.cursor - a.latest.cursor))
  return threads
}

export function SelfInboxWorkspace({
  embedded = false,
  thread,
  autoOpenUnread = false,
  unread = 0,
  onClose,
  onDraftChange,
  onJumpToRealm,
  onOpenFlow,
}: SelfInboxWorkspaceProps) {
  const client = useQueryClient()
  const replyId = useId()
  const readonlyId = useId()
  const quickRememberId = useId()
  const streamEndRef = useRef<HTMLDivElement | null>(null)
  const autoReadRef = useRef('')
  const [selectedTopic, setSelectedTopic] = useState('')
  const [clearedAutoOpen, setClearedAutoOpen] = useState(false)
  const [pinnedReplyId, setPinnedReplyId] = useState('')
  const [draft, setDraft] = useState({ id: '', text: '' })
  const [rememberText, setRememberText] = useState('')
  const [rememberStatus, setRememberStatus] = useState<{ tone: 'ok' | 'err'; text: string } | null>(null)

  useEffect(() => {
    onDraftChange?.(Boolean(draft.text))
  }, [draft.text, onDraftChange])

  const history = useInfiniteQuery({
    queryKey: [...inboxKey, 'history', thread?.id ?? ''],
    initialPageParam: 0,
    queryFn: ({ pageParam }) => api.getSelfMessages(pageParam, thread?.id),
    getNextPageParam: page => page.more ? page.items.at(-1)?.cursor : undefined,
    retry: false, gcTime: 0, refetchOnReconnect: 'always',
  })
  const refresh = () => { void client.invalidateQueries({ queryKey: inboxKey }) }
  const read = useMutation({
    mutationFn: (id: string) => api.readSelfMessage(id),
    onSuccess: refresh,
  })
  const markRead = read.mutate

  const send = useMutation({
    mutationFn: (payload: { id: string; reply_to: string; text: string }) => api.replySelfMessage(payload),
    networkMode: 'always', retry: false, gcTime: 0,
    onSuccess: () => { setDraft({ id: '', text: '' }); setPinnedReplyId('') },
    onSettled: refresh,
  })
  const feedback = useMutation({
    mutationFn: (payload: Parameters<typeof api.updateNoosphereSelf>[0]) => api.updateNoosphereSelf(payload),
    networkMode: 'always', retry: false, gcTime: 0,
    onSettled: () => { void client.invalidateQueries({ queryKey: ['astrorder', 'noosphere'] }) },
  })
  const remember = useMutation({
    mutationFn: async (topic: string) => {
      const self = await api.getNoosphereSelf()
      if (!self || self.generation <= 0) throw new Error('请先在「心室设置」完成初始化后再记惦记')
      return api.updateNoosphereSelf({ action: 'remember', revision: self.revision, topic, hours: 24 })
    },
    networkMode: 'always', retry: false, gcTime: 0,
    onSuccess: (_data, topic) => {
      setRememberText('')
      setRememberStatus({ tone: 'ok', text: `已记下「${topic}」，明天起择机复看` })
      void client.invalidateQueries({ queryKey: ['astrorder', 'noosphere'] })
    },
    onError: (err) => {
      setRememberStatus({ tone: 'err', text: err instanceof Error ? err.message : '记下惦记失败' })
    },
  })

  const first = history.data?.pages[0]
  const items = useMemo(() => history.data?.pages.flatMap(page => page.items) ?? [], [history.data])
  const threads = useMemo(() => groupThreads(items), [items])
  const autoTopicId = !clearedAutoOpen
    ? (autoOpenUnread
      ? (threads.find(t => t.unreadIds.length > 0)?.topicId ?? threads[0]?.topicId ?? '')
      : (embedded && threads[0]?.unreadIds.length === 0 ? threads[0].topicId : ''))
    : ''
  const effectiveTopicId = selectedTopic || autoTopicId
  const activeThread = threads.find(t => t.topicId === effectiveTopicId)
  const activeTopicKey = activeThread?.topicId ?? ''
  const activeMsgCount = activeThread?.messages.length ?? 0

  useEffect(() => {
    if (!autoOpenUnread || selectedTopic || !activeThread || autoReadRef.current === activeThread.topicId) return
    autoReadRef.current = activeThread.topicId
    for (const id of activeThread.unreadIds) markRead(id)
  }, [activeThread, autoOpenUnread, markRead, selectedTopic])

  const messageById = useMemo(() => new Map(items.map(m => [m.id, m])), [items])
  const replyTarget = useMemo(() => {
    if (!activeThread) return undefined
    if (pinnedReplyId) {
      const pinned = activeThread.messages.find(m => m.id === pinnedReplyId && m.role === 'assistant')
      if (pinned) return pinned
    }
    return activeThread.latestAssistant
  }, [activeThread, pinnedReplyId])

  useEffect(() => {
    if (activeTopicKey && streamEndRef.current && typeof streamEndRef.current.scrollIntoView === 'function') {
      streamEndRef.current.scrollIntoView({ block: 'end' })
    }
  }, [activeTopicKey, activeMsgCount])

  const activeScope = activeThread ? (activeThread.realmId ? (first?.realms[activeThread.realmId] ?? activeThread.realmId) : '全局') : ''
  const canClose = !thread || !draft.text

  const selectThread = (t: InboxThread) => {
    if (draft.text) return
    const next = effectiveTopicId === t.topicId ? '' : t.topicId
    setSelectedTopic(next)
    setClearedAutoOpen(!next)
    setPinnedReplyId('')
    send.reset()
    feedback.reset()
    if (next) {
      for (const id of t.unreadIds) markRead(id)
    }
  }

  const submitReply = () => {
    if (!replyTarget || send.isPending || !draft.text.trim()) return
    send.mutate({ id: draft.id || newCommandId(), text: draft.text, reply_to: replyTarget.id })
  }

  return (
    <div className={`ns-root ns-ws-shell ${embedded ? 'ns-inbox-embedded' : 'ns-inbox-shell'}`}>
      {!embedded && (
        <header className="ns-ws-header">
          <div className="ns-ws-header-top">
            <div className="ns-ws-title-group">
              <span className="ns-ws-icon-tile" aria-hidden="true"><IconMail size={18} /></span>
              <h2 className="ns-ws-title">{thread ? `接着聊 · ${thread.title}` : '识海消息'}</h2>
              {!thread && unread > 0 && <span className="ns-pill is-orange ns-tnum">{unread} 条未读</span>}
              <span className="ns-sec-caption">按话题连续对话 · 仅本人可见，回复沿原域上下文继续</span>
            </div>
            {canClose && onClose && (
              <button type="button" className="ns-icon-close" aria-label="关闭识海消息" onClick={onClose}>
                <IconX size={16} aria-hidden="true" />
              </button>
            )}
          </div>
        </header>
      )}

      {history.isError ? (
        <div className="ns-inbox-detail-pane">
          <div className="ns-chat-stream">
            <button type="button" className="ns-btn" style={{ alignSelf: 'flex-start' }} onClick={() => void history.refetch()}>
              消息读取失败，重试
            </button>
            {selectedTopic && draft.text && (
              <div className="ns-composer-card">
                <div className="ns-alert" role="alert">引用暂不可用，已保留输入。请先核实发送状态。</div>
                <div className="ns-field">
                  <label className="ns-label" htmlFor={readonlyId}>待核对的回复</label>
                  <textarea id={readonlyId} className="ns-textarea" readOnly value={draft.text} />
                </div>
                <div className="ns-actions">
                  <button type="button" className="ns-btn ns-btn-sm" onClick={() => { setDraft({ id: '', text: '' }); setPinnedReplyId('') }}>清空草稿</button>
                </div>
              </div>
            )}
          </div>
        </div>
      ) : !first ? (
        <div className="ns-inbox-detail-pane">
          <div className="ns-inbox-empty-detail" role="status">正在读取消息…</div>
        </div>
      ) : (
        <div className="ns-inbox-split">
          <aside className="ns-inbox-list-pane" aria-label="对话列表">
            {embedded && (
              <div className="ns-inbox-quick-remember">
                <form
                  className="ns-inbox-quick-box"
                  onSubmit={e => {
                    e.preventDefault()
                    const topic = rememberText.trim()
                    if (!topic || remember.isPending) return
                    setRememberStatus(null)
                    remember.mutate(topic)
                  }}
                >
                  <input
                    id={quickRememberId}
                    type="text"
                    aria-label="记一条惦记"
                    className="ns-inbox-quick-input"
                    maxLength={80}
                    disabled={remember.isPending}
                    value={rememberText}
                    placeholder="记一条惦记，回车交给心室…"
                    onChange={e => setRememberText(e.currentTarget.value)}
                  />
                  <button
                    type="submit"
                    className="ns-inbox-quick-btn"
                    disabled={remember.isPending || !rememberText.trim()}
                  >
                    <IconPlus size={13} aria-hidden="true" />
                    {remember.isPending ? '保存' : '惦记'}
                  </button>
                </form>
                {rememberStatus && (
                  <div className={rememberStatus.tone === 'err' ? 'ns-alert' : 'ns-status-banner'} role="status">
                    {rememberStatus.text}
                  </div>
                )}
              </div>
            )}

            <div className="ns-inbox-list-scroll">
              {!threads.length && (
                <p className="ns-empty-line">还没有消息。可在心室里允许识海主动联系你。</p>
              )}
              {threads.map(t => {
                const active = effectiveTopicId === t.topicId
                const hasUnread = t.unreadIds.length > 0
                const scope = t.realmId ? (first.realms[t.realmId] ?? t.realmId) : '全局'
                const latestAuthor = t.latest.role === 'user' ? '我' : t.latest.role === 'receipt' ? '投递' : '识海'
                return (
                  <button
                    key={t.topicId}
                    type="button"
                    className={`ns-inbox-item${active ? ' is-active' : ''}`}
                    aria-label={`${hasUnread ? '未读 ' : ''}${scope} · ${t.title}`}
                    aria-expanded={active}
                    disabled={send.isPending || !!draft.text}
                    onClick={() => selectThread(t)}
                  >
                    <div className="ns-inbox-item-head">
                      <span className="ns-pill-row">
                        {hasUnread && <span className="ns-dot is-orange" aria-hidden="true" />}
                        {hasUnread && <span className="ns-pill is-orange ns-tnum">{t.unreadIds.length} 未读</span>}
                        <span className={`ns-pill${t.realmId ? ' is-cobalt' : ''}`}>{scope}</span>
                        {t.messages.length > 1 && <span className="ns-pill ns-tnum">{t.messages.length} 条</span>}
                      </span>
                      <span className="ns-meta-time">{new Date(t.latest.created_at * 1000).toLocaleString()}</span>
                    </div>
                    <div className="ns-inbox-item-title">{t.title}</div>
                    {hasUnread && !active ? (
                      <div className="ns-meta-time">
                        {t.origin ? `缘起：${t.origin} · 点击展开对话` : '点击展开对话'}
                      </div>
                    ) : (
                      <div className="ns-inbox-item-preview">{latestAuthor}：{t.latest.body}</div>
                    )}
                  </button>
                )
              })}
              {history.hasNextPage && (
                <button
                  type="button"
                  className="ns-btn"
                  style={{ width: '100%' }}
                  disabled={history.isFetchingNextPage}
                  onClick={() => void history.fetchNextPage()}
                >
                  {history.isFetchingNextPage ? '加载中…' : '查看更早的对话'}
                </button>
              )}
            </div>

            {embedded && (
              <div className="ns-inbox-side-foot">
                {onOpenFlow && (
                  <button type="button" className="ns-gold-link" onClick={onOpenFlow}>
                    进入分身心流
                    <IconArrowUpRight size={13} aria-hidden="true" />
                  </button>
                )}
                <SelfChamber triggerClassName="ns-btn ns-btn-sm ns-btn-ghost" label="边界设置" />
              </div>
            )}
          </aside>

          <section className="ns-inbox-detail-pane" aria-label="对话内容">
            {!activeThread ? (
              selectedTopic && draft.text ? (
                <div className="ns-chat-stream">
                  <div className="ns-composer-card">
                    <div className="ns-alert" role="alert">引用暂不可用，已保留输入。请先核实发送状态。</div>
                    <div className="ns-field">
                      <label className="ns-label" htmlFor={readonlyId}>待核对的回复</label>
                      <textarea id={readonlyId} className="ns-textarea" readOnly value={draft.text} />
                    </div>
                    <div className="ns-actions">
                      <button type="button" className="ns-btn ns-btn-sm" onClick={() => { setDraft({ id: '', text: '' }); setSelectedTopic(''); setPinnedReplyId('') }}>清空草稿</button>
                    </div>
                  </div>
                </div>
              ) : (
                <div className="ns-inbox-empty-detail">
                  <IconMail size={26} stroke={1.5} aria-hidden="true" />
                  <span>{threads.length ? '选择左侧任意一个话题，查看完整往来并继续对话。' : '还没有消息。可在下方「心室设置」里允许识海主动联系你。'}</span>
                </div>
              )
            ) : (
              <>
                <div className="ns-inbox-detail-head">
                  <div className="ns-inbox-detail-head-inner">
                    <div className="ns-inbox-detail-title-row">
                      <h3 className="ns-inbox-detail-title">{activeThread.title}</h3>
                      <span className="ns-inbox-detail-meta">
                        <span className={`ns-pill${activeThread.realmId ? ' is-cobalt' : ''}`}>{activeScope}</span>
                        {activeThread.origin && <span>缘起：{activeThread.origin}</span>}
                        <span className="ns-tnum">{activeThread.messages.length} 条消息</span>
                      </span>
                    </div>
                    {!draft.text && (
                      <div className="ns-actions">
                        <button type="button" className="ns-btn ns-btn-sm" disabled={feedback.isPending} onClick={() => feedback.mutate({ action: 'snooze', topic_id: activeThread.topicId, hours: 24, revision: first.revision })}>
                          稍后再想
                        </button>
                        <button type="button" className="ns-btn ns-btn-sm ns-btn-ghost" disabled={feedback.isPending} onClick={() => feedback.mutate({ action: 'release', topic_id: activeThread.topicId, revision: first.revision })}>
                          放下话题
                        </button>
                      </div>
                    )}
                  </div>
                  {replyTarget && !draft.text && (
                    <div className="ns-inbox-head-feedback">
                      <TopicFeedback
                        key={feedback.isSuccess ? feedback.data.revision : replyTarget.id}
                        topic={{ ...replyTarget, id: activeThread.topicId }}
                        messageId={replyTarget.id}
                        revision={first.revision}
                        busy={feedback.isPending || send.isPending || history.isFetching}
                        update={feedback.mutate}
                      />
                    </div>
                  )}
                </div>

                <div className="ns-chat-stream" role="log" aria-label={`${activeThread.title} 对话记录`}>
                  <div className="ns-chat-inner">
                    {history.hasNextPage && (
                      <button
                        type="button"
                        className="ns-btn ns-btn-sm"
                        style={{ alignSelf: 'center' }}
                        disabled={history.isFetchingNextPage}
                        onClick={() => void history.fetchNextPage()}
                      >
                        {history.isFetchingNextPage ? '加载中…' : '加载更早的消息'}
                      </button>
                    )}
                    {activeThread.messages.map((m, idx) => {
                      const prev = idx > 0 ? activeThread.messages[idx - 1] : undefined
                      const quoted = m.reply_to && m.reply_to !== prev?.id ? messageById.get(m.reply_to) : undefined
                      const ts = new Date(m.created_at * 1000).toLocaleString()

                      if (m.role === 'receipt') {
                        const receiptScope = m.realm_id ? (first.realms[m.realm_id] ?? m.realm_id) : '全局'
                        return (
                          <div key={m.id} className="ns-inline-receipt">
                            <span className="ns-pill">投递状态</span>
                            <span>{m.body}</span>
                            {m.realm_id && onJumpToRealm && (
                              <button
                                type="button"
                                className="ns-chat-msg-action"
                                onClick={() => onJumpToRealm(m.realm_id)}
                              >
                                切到「{receiptScope}」查看
                                <IconArrowUpRight size={12} style={{ verticalAlign: '-2px', marginLeft: 2 }} aria-hidden="true" />
                              </button>
                            )}
                            <span className="ns-meta-time">{ts}</span>
                          </div>
                        )
                      }

                      const isUser = m.role === 'user'
                      const isTargeted = !isUser && replyTarget?.id === m.id && !!pinnedReplyId
                      return (
                        <div key={m.id} className={`ns-chat-turn ${isUser ? 'is-user' : 'is-assistant'}`}>
                          <div className="ns-chat-turn-meta">
                            <span className="ns-chat-turn-author">{isUser ? '我' : '识海'}</span>
                            {!m.read_at && <span className="ns-pill is-orange">未读</span>}
                            <span className="ns-meta-time">{ts}</span>
                          </div>
                          <article className={`ns-chat-msg ${isUser ? 'is-user' : 'is-assistant'}${isTargeted ? ' is-targeted' : ''}`}>
                            {quoted && (
                              <div className="ns-chat-quote">
                                引用：{quoted.body}
                              </div>
                            )}

                            <div className="ns-chat-msg-body">
                              {isUser ? m.body : (
                                <div className="ns-md">
                                  <MarkdownContent value={m.body} />
                                </div>
                              )}
                            </div>
                          </article>
                          <div className="ns-chat-turn-actions">
                            {isUser ? (
                              <button
                                type="button"
                                className="ns-chat-msg-action"
                                disabled={feedback.isPending}
                                onClick={() => feedback.mutate({ action: 'continue', topic_id: m.topic_id, message_id: m.id, revision: first.revision })}
                              >
                                交给心室继续探索
                              </button>
                            ) : activeThread.messages.length > 1 && m.id !== activeThread.latestAssistant?.id ? (
                              <button
                                type="button"
                                className="ns-chat-msg-action"
                                disabled={send.isPending || !!draft.text}
                                onClick={() => setPinnedReplyId(isTargeted ? '' : m.id)}
                              >
                                {isTargeted ? '取消指定' : '引用这条'}
                              </button>
                            ) : null}
                          </div>
                        </div>
                      )
                    })}
                    {feedback.isSuccess && <div className="ns-status-banner" role="status">已更新这条惦记。</div>}
                    {(send.error || read.error || feedback.error) && (
                      <div className="ns-alert" role="alert">{(send.error || read.error || feedback.error)?.message}</div>
                    )}
                    <div ref={streamEndRef} />
                  </div>
                </div>

                {replyTarget && (
                  <div className="ns-inbox-dock">
                    <div className="ns-composer-box">
                      <textarea
                        id={replyId}
                        aria-label={`引用回复 · ${activeThread.title}`}
                        className="ns-composer-input"
                        rows={2}
                        maxLength={2000}
                        disabled={send.isPending}
                        value={draft.text}
                        placeholder={`回复「${activeThread.title}」…`}
                        onChange={e => {
                          const text = e.currentTarget.value
                          setDraft(prev => ({ id: prev.id || newCommandId(), text }))
                        }}
                        onKeyDown={e => {
                          if ((e.ctrlKey || e.metaKey) && e.key === 'Enter') {
                            e.preventDefault()
                            submitReply()
                          }
                        }}
                      />
                      <div className="ns-composer-bar">
                        <span className="ns-composer-hint">
                          {activeThread.realmId
                            ? `发往「${activeScope}」当前对话 · Ctrl+Enter 发送`
                            : '仅沿当前话题继续 · Ctrl+Enter 发送'}
                          {pinnedReplyId && (
                            <button type="button" className="ns-chat-msg-action" style={{ marginLeft: 8 }} disabled={send.isPending} onClick={() => setPinnedReplyId('')}>
                              回复最新一条
                            </button>
                          )}
                        </span>
                        <div className="ns-actions">
                          {draft.text && (
                            <button
                              type="button"
                              className="ns-btn ns-btn-sm ns-btn-ghost"
                              disabled={send.isPending}
                              onClick={() => { setDraft({ id: '', text: '' }); send.reset() }}
                            >
                              清空
                            </button>
                          )}
                          <button
                            type="button"
                            className="ns-btn ns-btn-sm ns-composer-send"
                            disabled={send.isPending || !draft.text.trim()}
                            onClick={submitReply}
                          >
                            {send.isPending ? '发送中…' : '发送回复'}
                          </button>
                        </div>
                      </div>
                    </div>
                  </div>
                )}
              </>
            )}
          </section>
        </div>
      )}
    </div>
  )
}

export function SelfInbox({ placement = 'page', suppressed = false, thread }: Props) {
  const enabled = usePluginSettingsStore(s => s.isPluginEnabled(WORKSPACE_NOOSPHERE_PLUGIN_ID))
  const [opened, setOpened] = useState(!!thread)
  const [hasDraft, setHasDraft] = useState(false)

  const summary = useQuery({
    queryKey: [...inboxKey, 'unread'], queryFn: api.getSelfUnread, enabled: enabled && !thread,
    retry: false, staleTime: 15_000, refetchInterval: 120_000, refetchOnReconnect: 'always',
  })

  if (!enabled) return null

  const unread = summary.data?.unread ?? 0
  const label = unread ? `识海消息，${unread} 条未读` : '识海消息'
  const visible = !thread && !suppressed && (unread > 0 || placement === 'page' || placement === 'chat')
  const canClose = !thread || !hasDraft
  const closeModal = () => (thread ? thread.close() : setOpened(false))
  const icon = <IconMessageCircle size={16} aria-hidden="true" />

  return (
    <>
      {visible && (placement === 'island' ? (
        <div className="attention-island is-unread">
          <button type="button" className="attention-island-shell is-unread" aria-label={label} onClick={() => setOpened(true)}>
            <Group gap={6} wrap="nowrap">{icon} 识海消息 · {unread}</Group>
          </button>
        </div>
      ) : (
        <button
          type="button"
          className={placement === 'page' ? 'noo-realm-pill' : placement === 'mobile' ? 'm-inbox-trigger' : 'nuh-icon-btn'}
          aria-label={label}
          title={label}
          onClick={() => setOpened(true)}
        >
          {icon}
          {placement === 'page' && '识海消息'}
          {unread > 0 && <span className="ns-inbox-trigger-badge">{unread}</span>}
        </button>
      ))}

      <Modal
        opened={opened}
        onClose={closeModal}
        closeOnEscape={canClose}
        closeOnClickOutside={canClose}
        withCloseButton={false}
        padding={0}
        size="min(1040px, 94vw)"
        zIndex={3200}
        classNames={{ content: 'ns-modal-content', body: 'ns-modal-body' }}
      >
        {opened && (
          <SelfInboxWorkspace
            thread={thread}
            unread={unread}
            onClose={closeModal}
            onDraftChange={setHasDraft}
          />
        )}
      </Modal>
    </>
  )
}
