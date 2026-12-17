import { UserInputCard, isUserInput } from '../../components/UserInputCard'
import { AsyncUserInputCard, isAsyncQuestion, hasLaterNativeInput } from '../../components/AsyncUserInputCard'
import { ArtifactReviewCard } from '../../components/ArtifactReviewCard'
import { QuickConfirmBar } from '../../components/QuickConfirmBar'
import { Fragment, memo, useCallback, useEffect, useMemo, useRef, useState, type TouchEvent as ReactTouchEvent } from 'react'
import { IconCheck, IconChecks, IconChevronDown, IconCornerUpLeft, IconLoader2, IconMovie, IconRefresh } from '@tabler/icons-react'
import { triggerIOSHaptic } from '../../domain/iosBridge'
import { ClockCounterClockwiseIcon } from '../../components/workbenchIcons'
import { isMobileVideoFilePath } from './mobileFilePath'
import type { SessionCheckpoint } from '../../api/client'
import { collectTurnArtifactReviews, type TurnArtifactReviews } from '../../domain/artifactReview'

type TurnArtifactReviewEntry = TurnArtifactReviews['byPackStart'] extends Map<number, (infer T)[]> ? T : never
import { mapCheckpointsToMessages } from '../../domain/turnCheckpoints'
import type { Approval, Command, Message, Session } from '../../domain/types'
import { attachmentHref } from '../../domain/attachmentHref'
import { hasMessageContent, isMessageActivity, normalizeMessagePresentation } from '../../domain/messagePresentation'
import { activityPacks } from '../../domain/activityPacks'
import { MobileMarkdown as MarkdownContent } from './MobileMarkdown'
import { useStickToBottom } from '../../hooks/useStickToBottom'
import { useOlderMessages } from '../../hooks/useOlderMessages'
import { LazyDetails } from '../../components/LazyDetails'
import { MessageBody } from '../../components/MessageBody'
import { sessionSwipeGesture, sessionDragPreview, startsAtSessionDrawerEdge, type SessionSwipeGesture } from './mobileGestures'
import { readSessionScrollState, saveSessionScrollState } from './mobileSessionCache'
import { describeTool, extractToolArgs, FileChangeDiffBlock, fileChangeDiffs, formatCommandRowDisplay, PackSummary, ShellOutputBlock, ToolLineIcon, unwrapCommand } from '../chat/toolPresentation'
import { ToolOutputBlock } from '../chat/ToolOutputBlock'
import { isCompactionMessage, CompactionDivider } from '../chat/CompactionDivider'
import { HandoffSummaryCard, shouldShowHandoffSummaryCard } from '../chat/HandoffSummaryCard'
import {
  extractNoosphereSyncReceipt,
  NoosphereSyncReceiptStrip,
  type NoosphereSyncReceiptSummary,
} from '../chat/NoosphereSyncReceipt'
import type { ImSharePayload } from '../imShare/channelShare'

export interface MessageActionAnchor {
  text: string
  x: number
  y: number
  element: HTMLElement
  selectText?: () => void
  share?: ImSharePayload
  shareLabel?: string
}

const SWIPE_BLOCKING_INTERACTIVE_SELECTOR =
  '.m-select-text, .m-mermaid-card, .m-table-wrap, .m-code-block, .astr-panzoom-viewport, .astr-diagram-modal'
const HOLD_BLOCKING_INTERACTIVE_SELECTOR =
  '.m-select-text, .m-mermaid-card, .astr-panzoom-viewport, .astr-diagram-modal, .quick-confirm-bar'

const PULL_REFRESH_THRESHOLD = 60
const PULL_REFRESH_MAX = 84
const QUOTE_SWIPE_THRESHOLD = 52
const QUOTE_SWIPE_MAX = 68

function getTouchTargetElement(target: EventTarget | null): Element | null {
  if (target instanceof Element) return target
  if (target instanceof Node) return target.parentElement
  return null
}

function isActivityRow(m: Message): boolean {
  return !isCompactionMessage(m) && isMessageActivity(m)
}

function resolveShareForTarget(
  message: Message,
  targetEl: Element | null,
  workspace?: string | null,
  connectionId?: string | null,
): { share?: ImSharePayload; shareLabel?: string } {
  const img = targetEl?.closest('img')
  if (img) {
    const src = img.getAttribute('src') || ''
    if (src) {
      const alt = (img.getAttribute('alt') || '').trim()
      return {
        share: {
          kind: 'image',
          sourceUrl: src,
          fileName: alt || undefined,
          workspace,
          connectionId,
          sessionId: message.session_id,
          agentId: message.agent_id,
        },
        shareLabel: '发图',
      }
    }
  }
  const fileLink = targetEl?.closest<HTMLAnchorElement>('a.m-file-pill, a.m-file-link')
  if (fileLink) {
    const href = fileLink.getAttribute('href') || ''
    if (href) {
      const name = (fileLink.textContent || '').trim()
      return {
        share: {
          kind: 'auto',
          sourceUrl: href,
          fileName: name || undefined,
          workspace,
          connectionId,
          sessionId: message.session_id,
          agentId: message.agent_id,
        },
        shareLabel: '发文件',
      }
    }
  }
  const videoBtn = targetEl?.closest<HTMLButtonElement>('button.m-file-pill.is-video')
  if (videoBtn) {
    const name = (videoBtn.textContent || '').trim()
    const matched = message.attachments.find((a) => a.name === name)
    const href = matched ? attachmentHref(matched) : null
    if (href) {
      return {
        share: {
          kind: 'file',
          sourceUrl: href,
          fileName: matched?.name || name || undefined,
          workspace,
          connectionId,
          sessionId: message.session_id,
          agentId: message.agent_id,
        },
        shareLabel: '发视频',
      }
    }
  }
  if (message.text.trim()) {
    return {
      share: { kind: 'text', text: message.text },
      shareLabel: '转发',
    }
  }
  return {}
}

interface MobileActivityPackRowProps {
  pack: Message[]
  isPackRunning: boolean
  packArtifacts?: TurnArtifactReviewEntry[]
  session?: Session | null
  commands: Command[]
  readOnly: boolean
  onImage: (url: string, gallery?: string[]) => void
  onFile?: (path: string) => void
}

const MobileActivityPackRow = memo(function MobileActivityPackRow({
  pack,
  isPackRunning,
  packArtifacts,
  session,
  commands,
  readOnly,
  onImage,
  onFile,
}: MobileActivityPackRowProps) {
  return (
    <Fragment>
      <LazyDetails className="m-think-pack" loading={isPackRunning} summary={<PackSummary pack={pack} isRunning={isPackRunning} />}>
        <div className="m-think-rail">
          {pack.map((item) => {
            const desc = describeTool(item)
            const itemArgs = extractToolArgs(item.tool)
            const rawCmd = String(itemArgs.command || itemArgs.cmd || itemArgs.CommandLine || itemArgs.Command || '')
            const rawCwd = String(itemArgs.cwd || itemArgs.Cwd || '')
            const rawExitCode = (item.tool as { exit_code?: unknown } | null | undefined)?.exit_code
            const exitCode = typeof rawExitCode === 'number' && Number.isFinite(rawExitCode) ? rawExitCode : null
            const isCmd = desc.iconKey === 'terminal' || Boolean(rawCmd)
            const hasFileDiff = fileChangeDiffs(item).length > 0
            const unwrapped = unwrapCommand(rawCmd)
            const cmdDisplay = isCmd ? formatCommandRowDisplay(desc, unwrapped) : null
            const itemStatus = desc.isFailed ? 'failed' : desc.isRunning ? 'running' : 'success'
            const foldTitle = cmdDisplay
              ? `${cmdDisplay.action} ${cmdDisplay.text}`
              : item.kind !== 'thinking' && desc.target
                ? `${desc.action} ${desc.target}`
                : (desc.target || desc.fullTitle)
            return (
              <LazyDetails
                className={`m-fold ${desc.isFailed ? 'is-failed' : ''}`}
                key={item.id}
                loading={desc.isRunning}
                summary={
                  <span className="m-fold-summary">
                    <span className="m-fold-icon"><ToolLineIcon icon={desc.iconKey} size={14} /></span>
                    <span className="m-fold-title">{foldTitle}</span>
                    {desc.isFailed && <span className="m-badge is-failed">失败</span>}
                    {desc.isRunning && <span className="m-badge is-running">执行中</span>}
                  </span>
                }
              >
                {item.kind === 'thinking' ? (
                  item.text && <div className="m-thinking-content"><MarkdownContent value={item.text} /></div>
                ) : isCmd ? (
                  <ShellOutputBlock
                    command={unwrapped || desc.fullTitle}
                    output={item.text}
                    status={itemStatus}
                    summary={desc.summary}
                    cwd={rawCwd || undefined}
                    exitCode={exitCode}
                  />
                ) : hasFileDiff ? (
                  <FileChangeDiffBlock message={item} session={session} />
                ) : (
                  <ToolOutputBlock
                    text={item.text}
                    payload={Object.keys(itemArgs).length > 0 ? itemArgs : null}
                    toolName={String(item.tool?.name || '')}
                    session={session}
                    onImageClick={onImage}
                  />
                )}
                {!!item.attachments?.length && (() => {
                  const toolImageUrls = item.attachments
                    .filter((a) => a.media_type.startsWith('image/'))
                    .map((a) => attachmentHref(a))
                    .filter((href): href is string => Boolean(href))
                  return (
                    <div className="m-thumbs">
                      {item.attachments.map((a) => {
                        const href = attachmentHref(a)
                        if (!href) return <span key={a.id} className="m-file-link">{a.name}（链接不可用）</span>
                        return a.media_type.startsWith('image/')
                          ? <button key={a.id} onClick={() => (toolImageUrls.length > 1 ? onImage(href, toolImageUrls) : onImage(href))}><img src={href} alt={a.name} /></button>
                          : <a key={a.id} className="m-file-link" href={href} target="_blank" rel="noreferrer">{a.name}</a>
                      })}
                    </div>
                  )
                })()}
              </LazyDetails>
            )
          })}
        </div>
      </LazyDetails>
      {packArtifacts?.map((entry) => (
        <div key={`m-artifact:${entry.artifact.messageId}:${entry.artifact.path || entry.artifact.sourceIndex}`} className="m-artifact-entry">
          <ArtifactReviewCard
            artifact={entry.artifact}
            session={session}
            commands={commands}
            continued={entry.continued}
            turnRunning={entry.turnRunning}
            turnEndAt={entry.turnEndAt}
            readOnly={readOnly}
            compact
            onOpenFile={onFile}
          />
        </div>
      ))}
    </Fragment>
  )
})

interface MobileMessageRowProps {
  message: Message
  session?: Session | null
  commands: Command[]
  rowsForAsyncQuestion?: Message[]
  rowIndex: number
  hasAssistantReplied: boolean
  isAgentAccepted: boolean
  isHighlighted: boolean
  checkpoint?: SessionCheckpoint
  noosphereReceipt?: NoosphereSyncReceiptSummary
  msgArtifacts?: TurnArtifactReviewEntry[]
  showQuickConfirm: boolean
  busy: boolean
  readOnly: boolean
  workspace?: string | null
  connectionId?: string | null
  onAction: (message: Message, element: HTMLElement, x: number, y: number, targetEl: Element | null) => void
  onStartHold: (message: Message, element: HTMLElement, x: number, y: number, targetEl: Element | null) => void
  onCancelHold: () => void
  onQuoteMessage?: (text: string) => void
  onBubbleQuoteEngaged?: () => void
  onImage: (url: string, gallery?: string[]) => void
  onVideo?: (url: string, name: string) => void
  onFile?: (path: string) => void
  onSqlOpen?: (sql: string) => void
  onOpenCheckpoint?: (cp: SessionCheckpoint) => void
}

const MobileMessageRow = memo(function MobileMessageRow({
  message: m,
  session,
  commands,
  rowsForAsyncQuestion,
  rowIndex,
  hasAssistantReplied,
  isAgentAccepted,
  isHighlighted,
  checkpoint,
  noosphereReceipt,
  msgArtifacts,
  showQuickConfirm,
  busy,
  readOnly,
  workspace,
  connectionId,
  onAction,
  onStartHold,
  onCancelHold,
  onQuoteMessage,
  onBubbleQuoteEngaged,
  onImage,
  onVideo,
  onFile,
  onSqlOpen,
  onOpenCheckpoint,
}: MobileMessageRowProps) {
  const articleRef = useRef<HTMLElement | null>(null)
  const quoteBadgeRef = useRef<HTMLSpanElement | null>(null)
  const quoteSwipeRef = useRef<{ startX: number; startY: number; engaged: boolean; crossed: boolean } | null>(null)
  const canSwipeQuote = Boolean(onQuoteMessage && m.text.trim())

  const resetQuoteSwipeVisual = () => {
    const el = articleRef.current
    if (el) {
      el.style.transition = 'transform 180ms cubic-bezier(0.22, 1, 0.36, 1)'
      el.style.transform = ''
    }
    const badge = quoteBadgeRef.current
    if (badge) {
      badge.style.opacity = '0'
      badge.style.transform = 'translateY(-50%) scale(0.75)'
    }
  }

  const handleTouchStart = (e: ReactTouchEvent<HTMLElement>) => {
    onCancelHold()
    const targetEl = getTouchTargetElement(e.target)
    if (e.touches.length !== 1) {
      quoteSwipeRef.current = null
      return
    }
    const point = e.touches[0]
    if (!targetEl?.closest(HOLD_BLOCKING_INTERACTIVE_SELECTOR)) {
      onStartHold(m, e.currentTarget, point.clientX, point.clientY, targetEl)
    }
    if (
      canSwipeQuote &&
      !startsAtSessionDrawerEdge(point.clientX) &&
      !targetEl?.closest(SWIPE_BLOCKING_INTERACTIVE_SELECTOR)
    ) {
      quoteSwipeRef.current = { startX: point.clientX, startY: point.clientY, engaged: false, crossed: false }
    } else {
      quoteSwipeRef.current = null
    }
  }

  const handleTouchMove = (e: ReactTouchEvent<HTMLElement>) => {
    const q = quoteSwipeRef.current
    if (!q || e.touches.length !== 1) return
    const dx = e.touches[0].clientX - q.startX
    const dy = e.touches[0].clientY - q.startY
    if (!q.engaged) {
      // Strictly horizontal rightward swipe — never collides with vertical scroll or diagonal session swipe
      if (dx > 14 && dx > Math.abs(dy) * 2.2 && Math.abs(dy) < 24) {
        q.engaged = true
        onCancelHold()
        onBubbleQuoteEngaged?.()
      } else if (Math.abs(dy) > 16 || dx < -10) {
        quoteSwipeRef.current = null
        return
      }
    }
    if (q.engaged) {
      e.stopPropagation()
      const damped = Math.min(QUOTE_SWIPE_MAX, Math.round(Math.max(0, dx) * 0.58))
      const el = articleRef.current
      if (el) {
        el.style.transition = 'none'
        el.style.transform = `translate3d(${damped}px, 0, 0)`
      }
      const badge = quoteBadgeRef.current
      if (badge) {
        const progress = Math.min(1, damped / QUOTE_SWIPE_THRESHOLD)
        badge.style.opacity = String(progress)
        badge.style.transform = `translateY(-50%) scale(${0.75 + progress * 0.3})`
        badge.dataset.ready = damped >= QUOTE_SWIPE_THRESHOLD ? 'true' : 'false'
      }
      if (damped >= QUOTE_SWIPE_THRESHOLD && !q.crossed) {
        q.crossed = true
        triggerIOSHaptic('selection')
      } else if (damped < QUOTE_SWIPE_THRESHOLD && q.crossed) {
        q.crossed = false
      }
    }
  }

  const handleTouchEnd = (e: ReactTouchEvent<HTMLElement>) => {
    const q = quoteSwipeRef.current
    quoteSwipeRef.current = null
    if (!q?.engaged) return
    e.stopPropagation()
    resetQuoteSwipeVisual()
    if (q.crossed && onQuoteMessage && m.text.trim()) {
      triggerIOSHaptic('light')
      onQuoteMessage(m.text)
    }
  }

  const handleTouchCancel = () => {
    if (quoteSwipeRef.current?.engaged) {
      resetQuoteSwipeVisual()
    }
    quoteSwipeRef.current = null
  }

  const asyncQ = isAsyncQuestion(m)
  const attachmentImageUrls = useMemo(
    () =>
      m.attachments
        .filter((a) => a.media_type.startsWith('image/'))
        .map((a) => attachmentHref(a))
        .filter((href): href is string => Boolean(href)),
    [m.attachments],
  )
  const handleMessageImage = useCallback(
    (url: string, gallery?: string[]) => {
      const combined: string[] = []
      const seen = new Set<string>()
      const add = (item: string) => {
        if (!item || seen.has(item)) return
        seen.add(item)
        combined.push(item)
      }
      if (gallery && gallery.length > 0) {
        for (const item of gallery) add(item)
      } else {
        add(url)
      }
      for (const item of attachmentImageUrls) add(item)
      if (!seen.has(url)) combined.unshift(url)
      onImage(url, combined.length > 1 ? combined : undefined)
    },
    [attachmentImageUrls, onImage],
  )
  const renderMd = useCallback(
    (value: string) => (
      <MarkdownContent
        value={value}
        onFileClick={onFile}
        onImageClick={handleMessageImage}
        onVideoClick={onVideo}
        onSqlOpen={onSqlOpen}
        workspace={workspace}
        sessionId={m.session_id}
        connectionId={connectionId}
      />
    ),
    [connectionId, handleMessageImage, m.session_id, onFile, onSqlOpen, onVideo, workspace],
  )
  const attachmentNames = useMemo(
    () => m.attachments.filter((attachment) => attachment.media_type.startsWith('image/')).map((attachment) => attachment.name),
    [m.attachments],
  )

  return (
    <Fragment>
      <article
        ref={articleRef}
        className={`m-msg m-hold ${m.role === 'user' ? 'm-user' : 'm-assistant'}${isHighlighted ? ' is-search-highlight' : ''}`}
        data-message-id={m.id}
        tabIndex={0}
        onContextMenu={(e) => {
          const targetEl = getTouchTargetElement(e.target)
          if (targetEl?.closest(HOLD_BLOCKING_INTERACTIVE_SELECTOR)) return
          e.preventDefault()
          e.stopPropagation()
          onCancelHold()
          const rect = e.currentTarget.getBoundingClientRect()
          onAction(m, e.currentTarget, e.clientX || rect.left + rect.width / 2, e.clientY || rect.top + 20, targetEl)
        }}
        onTouchStart={handleTouchStart}
        onTouchMove={handleTouchMove}
        onTouchEnd={handleTouchEnd}
        onTouchCancel={handleTouchCancel}
      >
        {canSwipeQuote && (
          <span ref={quoteBadgeRef} className="m-swipe-quote-badge" aria-hidden="true">
            <IconCornerUpLeft size={14} />
          </span>
        )}
        {asyncQ && rowsForAsyncQuestion && (
          <AsyncUserInputCard
            message={m}
            commands={commands}
            messages={rowsForAsyncQuestion}
            readOnly={readOnly}
            continued={hasLaterNativeInput(rowsForAsyncQuestion, rowIndex)}
          />
        )}
        {!asyncQ && m.text.trim() && (
          <div className="m-bubble">
            <MessageBody
              value={m.text}
              user={m.role === 'user'}
              onImageClick={handleMessageImage}
              onGalleryClick={handleMessageImage}
              attachmentNames={attachmentNames}
              renderMarkdown={renderMd}
              sessionId={m.session_id}
              connectionId={connectionId || undefined}
            />
          </div>
        )}
        {!!m.attachments.length && (
          <div className="m-thumbs">
            {m.attachments.map((a) => {
              const href = attachmentHref(a)
              if (!href) return <span key={a.id} className="m-file-link">{a.name}（链接不可用）</span>
              if (a.media_type.startsWith('image/')) {
                return <button key={a.id} onClick={() => handleMessageImage(href, attachmentImageUrls)}><img src={href} alt={a.name} /></button>
              }
              if (onVideo && (a.media_type.startsWith('video/') || isMobileVideoFilePath(a.name))) {
                return (
                  <button key={a.id} type="button" className="m-file-pill is-video" onClick={() => onVideo(href, a.name)}>
                    <IconMovie size={14} aria-hidden="true" />
                    <span>{a.name}</span>
                  </button>
                )
              }
              return <a key={a.id} className="m-file-link" href={href} target="_blank" rel="noreferrer">{a.name}</a>
            })}
          </div>
        )}
        {m.role === 'user' && (
          <small className="m-delivered" style={{ color: isAgentAccepted ? 'var(--m-primary)' : 'var(--m-muted)' }}>
            {isAgentAccepted ? (
              <span style={{ display: 'inline-flex', alignItems: 'center', gap: 2 }}><IconChecks size={13} /> {hasAssistantReplied ? '已响应' : '已接收'}</span>
            ) : (
              <span style={{ display: 'inline-flex', alignItems: 'center', gap: 2 }}><IconCheck size={13} /> 已发送</span>
            )}
          </small>
        )}
        {m.role === 'assistant' && checkpoint && onOpenCheckpoint && (
          <button
            type="button"
            className="cp-inline-pill cp-inline-pill-mobile"
            onClick={() => onOpenCheckpoint(checkpoint)}
          >
            <ClockCounterClockwiseIcon size={15} aria-hidden="true" />
            <span>
              #{checkpoint.turn_number}
              {checkpoint.files_changed > 0 ? ` · ${checkpoint.files_changed} 文件` : ''}
            </span>
            {checkpoint.insertions > 0 && <span className="cp-stat-add">+{checkpoint.insertions}</span>}
            {checkpoint.deletions > 0 && <span className="cp-stat-del">-{checkpoint.deletions}</span>}
          </button>
        )}
      </article>
      {m.role === 'assistant' && noosphereReceipt && (
        <NoosphereSyncReceiptStrip receipt={noosphereReceipt} />
      )}
      {msgArtifacts?.map((entry) => (
        <div key={`m-artifact:${entry.artifact.messageId}:${entry.artifact.path || entry.artifact.sourceIndex}`} className="m-artifact-entry">
          <ArtifactReviewCard
            artifact={entry.artifact}
            session={session}
            commands={commands}
            continued={entry.continued}
            turnRunning={entry.turnRunning}
            turnEndAt={entry.turnEndAt}
            readOnly={readOnly}
            compact
            onOpenFile={onFile}
          />
        </div>
      ))}
      {showQuickConfirm && (
        <div className="m-quick-confirm-entry">
          <QuickConfirmBar
            messageId={m.id}
            messageText={m.text}
            session={session}
            commands={commands}
            turnRunning={busy}
            readOnly={readOnly}
            compact
          />
        </div>
      )}
    </Fragment>
  )
})

const EMPTY_COMMANDS: Command[] = []
const EMPTY_APPROVALS: Approval[] = []

export const MobileTranscript = memo(function MobileTranscript({
  session,
  messages,
  activityBreaks,
  commands = EMPTY_COMMANDS,
  approvals = EMPTY_APPROVALS,
  onApproval,
  busy,
  loading = false,
  historyResolved = true,
  loadOlder,
  hasOlder,
  loadingOlder,
  onRefresh,
  onQuoteMessage,
  onMessageAction,
  onImage,
  onVideo,
  onFile,
  onSqlOpen,
  workspace,
  connectionId,
  readOnly = false,
  onSwipe,
  onSwipePreview,
  checkpoints,
  onOpenCheckpoint,
  highlightMessageId,
  highlightSeq = 0,
}: {
  session?: Session | null
  messages: Message[]
  commands?: Command[]
  approvals?: Approval[]
  onApproval?: (approval: Approval, action: 'approve' | 'cancel') => void
  busy: boolean
  loading?: boolean
  historyResolved?: boolean
  loadOlder: () => unknown
  hasOlder: boolean
  loadingOlder: boolean
  onRefresh?: () => Promise<unknown> | unknown
  onQuoteMessage?: (text: string) => void
  onMessageAction: (anchor: MessageActionAnchor) => void
  onImage: (url: string, gallery?: string[]) => void
  onVideo?: (url: string, name: string) => void
  onFile?: (path: string) => void
  onSqlOpen?: (sql: string) => void
  workspace?: string | null
  connectionId?: string | null
  onSwipe: (gesture: SessionSwipeGesture) => void
  readOnly?: boolean
  activityBreaks?: readonly string[]
  onSwipePreview?: (pose: import('./mobileGestures').SessionCardPose | null) => void
  checkpoints?: SessionCheckpoint[]
  onOpenCheckpoint?: (cp: SessionCheckpoint) => void
  highlightMessageId?: string | null
  highlightSeq?: number
}) {
  const contentVersion = useMemo(
    () => `${messages.map((m) => `${m.id}:${m.text.length}`).join('|')}|${approvals.map((a) => a.id).join('|')}`,
    [approvals, messages],
  )
  const { setContainerRef, following, onScroll, scrollToBottom, capturePrependAnchor, pauseFollow } =
    useStickToBottom<HTMLDivElement>({ contentVersion })
  const older = useOlderMessages({ hasMore: hasOlder, loading: loadingOlder, load: loadOlder, capture: capturePrependAnchor })
  const touch = useRef<{ x: number; y: number } | null>(null)
  const hold = useRef<ReturnType<typeof setTimeout> | null>(null)
  const pullRef = useRef<{ startX: number; startY: number; engaged: boolean; crossed: boolean } | null>(null)
  const pullDistanceRef = useRef(0)
  const ptrWrapRef = useRef<HTMLDivElement | null>(null)
  const ptrIconRef = useRef<HTMLSpanElement | null>(null)
  const ptrLabelRef = useRef<HTMLSpanElement | null>(null)
  const [pullRefreshing, setPullRefreshing] = useState(false)
  const [unreadCount, setUnreadCount] = useState(0)
  const prevLastRowIdRef = useRef<string | null>(null)
  const prevSessionKeyRef = useRef<string>('')
  const restoredScrollKeyRef = useRef<string>('')
  const sessionScopeKey = session ? `${session.agent_id}:${session.id}` : ''
  const followingRef = useRef(following)
  followingRef.current = following
  const [selectedText, setSelectedText] = useState<HTMLElement | null>(null)
  const [activeHighlightId, setActiveHighlightId] = useState<string | null>(null)
  const listNodeRef = useRef<HTMLDivElement | null>(null)
  const highlightScrolledRef = useRef<string | null>(null)
  const highlightLoadAttemptsRef = useRef<number>(0)

  const syncPullIndicatorDOM = useCallback((distance: number) => {
    const wrap = ptrWrapRef.current
    if (!wrap) return
    if (distance <= 0) {
      wrap.style.display = 'none'
      wrap.style.height = '0px'
      wrap.classList.remove('is-ready')
      return
    }
    const ready = distance >= PULL_REFRESH_THRESHOLD
    wrap.style.display = 'flex'
    wrap.style.height = `${Math.max(24, distance)}px`
    wrap.classList.toggle('is-ready', ready)
    if (ptrIconRef.current) {
      const deg = Math.min(180, Math.round((distance / PULL_REFRESH_THRESHOLD) * 180))
      ptrIconRef.current.style.transform = `rotate(${deg}deg)`
    }
    if (ptrLabelRef.current) {
      ptrLabelRef.current.textContent = ready ? '松手刷新' : '下拉刷新'
    }
  }, [])

  useEffect(() => () => { if (hold.current) clearTimeout(hold.current) }, [])
  useEffect(() => {
    if (!selectedText) return
    const bubble = selectedText.querySelector<HTMLElement>('.m-bubble')
    if (!bubble) return
    bubble.classList.add('m-select-text')
    const range = document.createRange()
    range.selectNodeContents(bubble)
    const selection = window.getSelection()
    selection?.removeAllRanges()
    selection?.addRange(range)
    const clearOutside = (event: Event) => { if (!selectedText.contains(event.target as Node)) setSelectedText(null) }
    document.addEventListener('pointerdown', clearOutside, true)
    return () => {
      document.removeEventListener('pointerdown', clearOutside, true)
      bubble.classList.remove('m-select-text')
      if (selection?.anchorNode && bubble.contains(selection.anchorNode)) selection.removeAllRanges()
    }
  }, [selectedText])

  const cancelHold = useCallback(() => {
    if (hold.current) clearTimeout(hold.current)
    hold.current = null
  }, [])

  const action = useCallback(
    (message: Message, element: HTMLElement, x: number, y: number, targetEl: Element | null = null) => {
      const { share, shareLabel } = resolveShareForTarget(message, targetEl, workspace, connectionId)
      onMessageAction({ text: message.text, x, y, element, selectText: () => setSelectedText(element), share, shareLabel })
    },
    [connectionId, onMessageAction, workspace],
  )

  const startHold = useCallback(
    (message: Message, element: HTMLElement, x: number, y: number, targetEl: Element | null) => {
      cancelHold()
      hold.current = setTimeout(() => {
        action(message, element, x, y, targetEl)
        navigator.vibrate?.(20)
      }, 500)
    },
    [action, cancelHold],
  )

  const handleBubbleQuoteEngaged = useCallback(() => {
    touch.current = null
    pullRef.current = null
    onSwipePreview?.(null)
  }, [onSwipePreview])

  const rows = useMemo(
    () => messages.map(normalizeMessagePresentation).filter((m) => isCompactionMessage(m) || hasMessageContent(m)),
    [messages],
  )

  // Single O(N) backward pass replacing three O(N^2) rows.slice(i + 1).some(...) scans
  const { lastActivityOrConvIndex, lastNonUserIndex, lastConversationalIndex } = useMemo(() => {
    let lastActOrConv = -1
    let lastNonUser = -1
    let lastConv = -1
    for (let i = rows.length - 1; i >= 0; i -= 1) {
      const item = rows[i]
      if (lastNonUser === -1 && item.role !== 'user') lastNonUser = i
      if (lastConv === -1 && !isCompactionMessage(item) && !isActivityRow(item) && (item.role === 'user' || item.role === 'assistant')) {
        lastConv = i
      }
      if (lastActOrConv === -1 && (isActivityRow(item) || item.role === 'user' || (item.role === 'assistant' && item.kind === 'message'))) {
        lastActOrConv = i
      }
      if (lastNonUser !== -1 && lastConv !== -1 && lastActOrConv !== -1) break
    }
    return {
      lastActivityOrConvIndex: lastActOrConv,
      lastNonUserIndex: lastNonUser,
      lastConversationalIndex: lastConv,
    }
  }, [rows])

  const commandById = useMemo(() => {
    const map = new Map<string, Command>()
    for (const c of commands) map.set(c.id, c)
    return map
  }, [commands])

  const latestCommandByTrimmedText = useMemo(() => {
    const map = new Map<string, Command>()
    for (const c of commands) {
      const key = c.text.trim()
      if (!key) continue
      const prev = map.get(key)
      if (!prev || Date.parse(c.created_at) > Date.parse(prev.created_at)) {
        map.set(key, c)
      }
    }
    return map
  }, [commands])

  // Restore saved mid-transcript scroll position when returning to a session
  useEffect(() => {
    if (!sessionScopeKey || restoredScrollKeyRef.current === sessionScopeKey) return
    if (highlightMessageId) {
      restoredScrollKeyRef.current = sessionScopeKey
      return
    }
    const container = listNodeRef.current
    if (!container || rows.length === 0) return
    restoredScrollKeyRef.current = sessionScopeKey
    const saved = readSessionScrollState(sessionScopeKey)
    if (saved && !saved.following && saved.scrollTop > 24) {
      pauseFollow()
      requestAnimationFrame(() => {
        if (listNodeRef.current) {
          listNodeRef.current.scrollTop = saved.scrollTop
        }
      })
    }
  }, [highlightMessageId, pauseFollow, rows.length, sessionScopeKey])

  // Persist scroll position on unmount/session change
  useEffect(() => {
    const scope = sessionScopeKey
    return () => {
      const el = listNodeRef.current
      if (scope && el) {
        saveSessionScrollState(scope, { scrollTop: el.scrollTop, following: followingRef.current })
      }
    }
  }, [sessionScopeKey])

  useEffect(() => {
    if (prevSessionKeyRef.current !== sessionScopeKey) {
      prevSessionKeyRef.current = sessionScopeKey
      prevLastRowIdRef.current = rows.length ? rows[rows.length - 1].id : null
      setUnreadCount(0)
      return
    }
    const lastId = rows.length ? rows[rows.length - 1].id : null
    if (following) {
      prevLastRowIdRef.current = lastId
      setUnreadCount(0)
      return
    }
    if (!lastId) {
      prevLastRowIdRef.current = null
      return
    }
    const prevLastId = prevLastRowIdRef.current
    if (prevLastId && prevLastId !== lastId) {
      const prevIdx = rows.findIndex((r) => r.id === prevLastId)
      if (prevIdx >= 0 && prevIdx < rows.length - 1) {
        setUnreadCount((count) => count + (rows.length - 1 - prevIdx))
      }
    }
    prevLastRowIdRef.current = lastId
  }, [following, rows, sessionScopeKey])

  const packs = useMemo(() => activityPacks(rows, activityBreaks), [activityBreaks, rows])
  const turnArtifacts = useMemo(
    () => collectTurnArtifactReviews(rows, packs, { busy }),
    [busy, packs, rows],
  )
  const checkpointByMsgId = useMemo(
    () => mapCheckpointsToMessages(rows, checkpoints ?? []),
    [rows, checkpoints],
  )
  const noosphereReceiptByMsgId = useMemo(() => {
    const map = new Map<string, NoosphereSyncReceiptSummary>()
    let turnTools: Message[] = []
    for (let i = 0; i < rows.length; i += 1) {
      const m = rows[i]
      if (isCompactionMessage(m)) continue
      if (isActivityRow(m)) {
        const pack = packs.get(i)
        if (pack) turnTools.push(...pack)
        continue
      }
      if (m.role === 'user') {
        turnTools = []
        continue
      }
      if (m.role === 'assistant' && turnTools.length > 0) {
        let hasLaterAssistantInTurn = false
        for (let j = i + 1; j < rows.length; j += 1) {
          const later = rows[j]
          if (isCompactionMessage(later) || isActivityRow(later)) continue
          if (later.role === 'user') break
          if (later.role === 'assistant') {
            hasLaterAssistantInTurn = true
            break
          }
        }
        if (!hasLaterAssistantInTurn) {
          const receipt = extractNoosphereSyncReceipt(turnTools)
          if (receipt) map.set(m.id, receipt)
          turnTools = []
        }
      }
    }
    return map
  }, [packs, rows])

  const highlightRequestKey = highlightMessageId ? `${highlightMessageId}#${highlightSeq}` : null
  useEffect(() => {
    highlightScrolledRef.current = null
    highlightLoadAttemptsRef.current = 0
  }, [highlightRequestKey, session?.id, session?.agent_id])

  useEffect(() => {
    if (!highlightMessageId || !highlightRequestKey || highlightScrolledRef.current === highlightRequestKey) return
    const exists = rows.some((m) => m.id === highlightMessageId)
    if (exists) {
      const container = listNodeRef.current
      if (!container) return
      const escaped = typeof CSS !== 'undefined' && CSS.escape ? CSS.escape(highlightMessageId) : highlightMessageId.replace(/"/g, '\\"')
      const el = container.querySelector<HTMLElement>(`[data-message-id="${escaped}"]`)
      if (!el) return
      highlightScrolledRef.current = highlightRequestKey
      pauseFollow()
      el.scrollIntoView({ behavior: window.matchMedia('(prefers-reduced-motion: reduce)').matches ? 'auto' : 'smooth', block: 'center' })
      setActiveHighlightId(highlightMessageId)
      const timer = window.setTimeout(() => {
        setActiveHighlightId((current) => (current === highlightMessageId ? null : current))
      }, 2600)
      return () => window.clearTimeout(timer)
    }
    if (hasOlder && !loadingOlder && highlightLoadAttemptsRef.current < 3) {
      highlightLoadAttemptsRef.current += 1
      void loadOlder()
    }
  }, [hasOlder, highlightMessageId, highlightRequestKey, loadOlder, loadingOlder, pauseFollow, rows])

  const handleContainerRef = useCallback(
    (node: HTMLDivElement | null) => {
      setContainerRef(node)
      listNodeRef.current = node
    },
    [setContainerRef],
  )

  return (
    <>
      <div
        className="m-transcript"
        role="log"
        ref={handleContainerRef}
        onScroll={(e) => {
          onScroll()
          older.onScroll(e)
          if (sessionScopeKey) {
            saveSessionScrollState(sessionScopeKey, {
              scrollTop: e.currentTarget.scrollTop,
              following: followingRef.current,
            })
          }
        }}
        onWheel={older.onWheel}
        onTouchStart={(e) => {
          older.onTouchStart(e)
          const targetEl = getTouchTargetElement(e.target)
          if (
            e.touches.length !== 1 ||
            targetEl?.closest(SWIPE_BLOCKING_INTERACTIVE_SELECTOR) ||
            startsAtSessionDrawerEdge(e.touches[0].clientX)
          ) {
            touch.current = null
            pullRef.current = null
            onSwipePreview?.(null)
            return
          }
          touch.current = { x: e.touches[0].clientX, y: e.touches[0].clientY }
          if (onRefresh && !hasOlder && !pullRefreshing && (listNodeRef.current?.scrollTop ?? 0) <= 2) {
            pullRef.current = {
              startX: e.touches[0].clientX,
              startY: e.touches[0].clientY,
              engaged: false,
              crossed: false,
            }
          } else {
            pullRef.current = null
          }
        }}
        onTouchEnd={(e) => {
          cancelHold()
          onSwipePreview?.(null)
          const activePull = pullRef.current
          pullRef.current = null
          if (activePull?.engaged) {
            const shouldRefresh = pullDistanceRef.current >= PULL_REFRESH_THRESHOLD && Boolean(onRefresh)
            pullDistanceRef.current = 0
            touch.current = null
            if (shouldRefresh && onRefresh) {
              syncPullIndicatorDOM(0)
              setPullRefreshing(true)
              void Promise.resolve(onRefresh())
                .then(() => triggerIOSHaptic('success'))
                .catch(() => triggerIOSHaptic('error'))
                .finally(() => {
                  setPullRefreshing(false)
                })
            } else {
              syncPullIndicatorDOM(0)
            }
            return
          }
          if (!touch.current) return
          const start = touch.current
          const end = e.changedTouches[0]
          touch.current = null
          const gesture = sessionSwipeGesture(start.x, start.y, end.clientX, end.clientY)
          if (gesture) onSwipe(gesture)
        }}
        onTouchMove={(e) => {
          cancelHold()
          older.onTouchMove(e)
          if (e.touches.length !== 1) {
            touch.current = null
            pullRef.current = null
            pullDistanceRef.current = 0
            if (!pullRefreshing) syncPullIndicatorDOM(0)
            onSwipePreview?.(null)
            return
          }
          const p = pullRef.current
          if (p && (listNodeRef.current?.scrollTop ?? 0) <= 2) {
            const dx = e.touches[0].clientX - p.startX
            const dy = e.touches[0].clientY - p.startY
            if (!p.engaged) {
              if (dy > 10 && dy > Math.abs(dx) * 1.4) {
                p.engaged = true
              } else if (Math.abs(dx) > 12 || dy < -6) {
                pullRef.current = null
              }
            }
            if (p.engaged) {
              const damped = Math.min(PULL_REFRESH_MAX, Math.round(Math.max(0, dy) * 0.48))
              pullDistanceRef.current = damped
              syncPullIndicatorDOM(damped)
              if (damped >= PULL_REFRESH_THRESHOLD && !p.crossed) {
                p.crossed = true
                triggerIOSHaptic('selection')
              } else if (damped < PULL_REFRESH_THRESHOLD && p.crossed) {
                p.crossed = false
              }
              onSwipePreview?.(null)
              return
            }
          }
          if (!touch.current || !onSwipePreview) return
          onSwipePreview(sessionDragPreview(e.touches[0].clientX - touch.current.x, e.touches[0].clientY - touch.current.y))
        }}
        onTouchCancel={() => {
          cancelHold()
          touch.current = null
          pullRef.current = null
          pullDistanceRef.current = 0
          if (!pullRefreshing) syncPullIndicatorDOM(0)
          onSwipePreview?.(null)
        }}
      >
        <div
          ref={ptrWrapRef}
          className={`m-ptr-indicator${pullRefreshing ? ' is-refreshing' : ''}`}
          style={{ display: pullRefreshing ? 'flex' : 'none', height: pullRefreshing ? 44 : 0 }}
          role="status"
          aria-live="polite"
        >
          {pullRefreshing ? (
            <>
              <IconLoader2 size={15} className="m-spin" aria-hidden="true" />
              <span>正在同步最新状态…</span>
            </>
          ) : (
            <>
              <span ref={ptrIconRef} style={{ display: 'inline-flex' }}>
                <IconRefresh size={15} aria-hidden="true" />
              </span>
              <span ref={ptrLabelRef}>下拉刷新</span>
            </>
          )}
        </div>
        {shouldShowHandoffSummaryCard({
          session,
          loading,
          historyResolved,
          hasMoreHistory: hasOlder,
          messages: rows,
        }) && session && (
          <HandoffSummaryCard
            key={`handoff:${session.agent_id}:${session.id}`}
            session={session}
            compact
            renderMarkdown={(summary) => (
              <MarkdownContent
                value={summary}
                onFileClick={onFile}
                onImageClick={onImage}
                workspace={workspace}
                sessionId={session.id}
                connectionId={connectionId}
              />
            )}
          />
        )}
        {hasOlder && (
          <button className="m-earlier" disabled={loadingOlder} onClick={() => void older.request()}>
            {loadingOlder ? '正在加载更早消息…' : '查看更早的消息 ↑'}
          </button>
        )}
        {rows.map((m, i) => {
          if (isCompactionMessage(m)) {
            return (
              <div key={`m-compaction-${m.id}`}>
                <CompactionDivider message={m} />
              </div>
            )
          }
          if (isActivityRow(m)) {
            const pack = packs.get(i)
            if (!pack) return null
            const isPackRunning = Boolean(busy && lastActivityOrConvIndex < i + pack.length)
            return (
              <MobileActivityPackRow
                key={m.id}
                pack={pack}
                isPackRunning={isPackRunning}
                packArtifacts={turnArtifacts.byPackStart.get(i)}
                session={session}
                commands={commands}
                readOnly={readOnly}
                onImage={onImage}
                onFile={onFile}
              />
            )
          }
          const hasAssistantReplied = m.role === 'user' && i < lastNonUserIndex
          const matchedCmd = m.role === 'user'
            ? (m.command_id ? commandById.get(m.command_id) : latestCommandByTrimmedText.get(m.text.trim()))
            : undefined
          const isAgentAccepted =
            hasAssistantReplied ||
            Boolean(matchedCmd && (matchedCmd.state === 'accepted' || matchedCmd.state === 'running' || matchedCmd.state === 'completed'))
          const msgArtifacts = turnArtifacts.byMessageIndex.get(i)
          const asyncQ = isAsyncQuestion(m)
          const showQuickConfirm = Boolean(
            m.role === 'assistant' &&
            i === lastConversationalIndex &&
            !asyncQ &&
            approvals.length === 0 &&
            !(msgArtifacts?.some((entry) => entry.artifact.requestFeedback && !entry.continued)) &&
            (!busy ||
              commands.some(
                (c) =>
                  c.agent_id === session?.agent_id &&
                  c.session_id === session?.id &&
                  (c.id === `quick-confirm:${m.id}` || c.target_id === m.id) &&
                  c.state !== 'failed' &&
                  c.state !== 'cancelled',
              )),
          )
          return (
            <MobileMessageRow
              key={m.id}
              message={m}
              session={session}
              commands={commands}
              rowsForAsyncQuestion={asyncQ ? rows : undefined}
              rowIndex={i}
              hasAssistantReplied={hasAssistantReplied}
              isAgentAccepted={isAgentAccepted}
              isHighlighted={activeHighlightId === m.id}
              checkpoint={m.role === 'assistant' ? checkpointByMsgId.get(m.id) : undefined}
              noosphereReceipt={m.role === 'assistant' ? noosphereReceiptByMsgId.get(m.id) : undefined}
              msgArtifacts={msgArtifacts}
              showQuickConfirm={showQuickConfirm}
              busy={busy}
              readOnly={readOnly}
              workspace={workspace}
              connectionId={connectionId}
              onAction={action}
              onStartHold={startHold}
              onCancelHold={cancelHold}
              onQuoteMessage={onQuoteMessage}
              onBubbleQuoteEngaged={handleBubbleQuoteEngaged}
              onImage={onImage}
              onVideo={onVideo}
              onFile={onFile}
              onSqlOpen={onSqlOpen}
              onOpenCheckpoint={onOpenCheckpoint}
            />
          )
        })}
        {busy && (!rows.length || rows[rows.length - 1].role === 'user') && (
          <div className="m-thinking-placeholder">··· 正在思考与响应中…</div>
        )}
        {approvals.length > 0 && (
          <section className="m-native-approvals" aria-label="对话待处理审批">
            {approvals.map((approval) =>
              isUserInput(approval) ? (
                <UserInputCard key={approval.id} approval={approval} />
              ) : (
                <div key={approval.id} className="approval-card" style={{ padding: '10px 12px', borderRadius: 10, margin: '8px 0' }}>
                  <h4 style={{ margin: '0 0 6px', fontSize: 13, fontWeight: 600 }}>{approval.title}</h4>
                  {approval.detail && (
                    <pre style={{ whiteSpace: 'pre-wrap', overflowWrap: 'anywhere', maxHeight: 160, overflow: 'auto', margin: '0 0 8px', fontSize: 12 }}>
                      {approval.detail}
                    </pre>
                  )}
                  {onApproval && (
                    <div style={{ display: 'flex', gap: 8 }}>
                      <button className="approval-button approval-approve" type="button" onClick={() => onApproval(approval, 'approve')}>允许本次</button>
                      <button className="approval-button approval-cancel" type="button" onClick={() => onApproval(approval, 'cancel')}>拒绝</button>
                    </div>
                  )}
                </div>
              ),
            )}
          </section>
        )}
      </div>
      {!following && (
        <button
          className={`m-return-bottom${unreadCount > 0 ? ' has-unread' : ''}`}
          aria-label={unreadCount > 0 ? `回到底部，${unreadCount} 条新消息` : '回到底部'}
          onClick={() => {
            triggerIOSHaptic('light')
            setUnreadCount(0)
            scrollToBottom()
          }}
        >
          {busy ? <span className="return-bottom-wave" aria-hidden="true"><i /><i /><i /></span> : <IconChevronDown size={unreadCount > 0 ? 16 : 19} />}
          {unreadCount > 0 && <span className="m-return-bottom-label">{unreadCount > 99 ? '99+' : unreadCount} 条新消息</span>}
        </button>
      )}
    </>
  )
})
