import { useRef, useState } from 'react'
import { IconCheck, IconCornerDownLeft, IconLoader2, IconPencil } from '@tabler/icons-react'
import { api } from '../api/client'
import { detectQuickConfirm } from '../domain/quickConfirm'
import { scopeKey } from '../domain/semantics'
import type { Command, CommandPayload, Session } from '../domain/types'
import { useAstrorderStore } from '../state/store'

export interface QuickConfirmBarProps {
  messageId: string
  messageText: string
  session?: Session | null
  commands?: readonly Command[]
  turnRunning?: boolean
  readOnly?: boolean
  compact?: boolean
  onFillComposer?: (text: string) => void
}

export function QuickConfirmBar({
  messageId,
  messageText,
  session,
  commands = [],
  turnRunning = false,
  readOnly = false,
  compact = false,
  onFillComposer,
}: QuickConfirmBarProps) {
  const suggestion = detectQuickConfirm(messageText)
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')
  const [receipt, setReceipt] = useState<Command | null>(null)
  const [pendingSubmission, setPendingSubmission] = useState<CommandPayload | null>(null)
  const submission = useRef<CommandPayload | null>(null)

  if (!suggestion || !session || readOnly) return null

  const commandId = `quick-confirm:${messageId}`
  const saved =
    receipt ||
    commands.find(
      (c) =>
        c.agent_id === session.agent_id &&
        c.session_id === session.id &&
        c.action === 'send' &&
        (c.id === commandId || c.target_id === messageId) &&
        c.state !== 'failed' &&
        c.state !== 'cancelled',
    )

  const sent = Boolean(saved && ['accepted', 'running', 'completed'].includes(saved.state))
  const uncertain = Boolean(
    pendingSubmission || (saved && !['failed', 'cancelled'].includes(saved.state) && !sent),
  )

  const handleConfirm = async () => {
    if (busy || sent || turnRunning || readOnly) return
    setBusy(true)
    setError('')
    try {
      if (uncertain) {
        const result = await api.getCommands(session.id, session.agent_id)
        useAstrorderStore.getState().mergeCommands(result.items)
        const found = result.items.find((c) => c.id === (submission.current?.id || saved?.id))
        if (found) {
          setReceipt(found)
          if (['failed', 'cancelled'].includes(found.state)) {
            submission.current = null
            setPendingSubmission(null)
            throw new Error(found.error || '确认消息未发送成功，请重试。')
          }
          if (['accepted', 'running', 'completed'].includes(found.state)) {
            setPendingSubmission(null)
            return
          }
          throw new Error('确认发送结果尚未确认，请稍后重试。')
        }
        throw new Error('确认回执暂不可读，请稍后重试。')
      }

      if (!submission.current) {
        const priorFailure =
          receipt ||
          commands.find(
            (c) =>
              c.agent_id === session.agent_id &&
              c.session_id === session.id &&
              (c.id === commandId || c.target_id === messageId) &&
              ['failed', 'cancelled'].includes(c.state),
          )
        const nextPayload: CommandPayload = {
          id: priorFailure ? crypto.randomUUID() : commandId,
          agent_id: session.agent_id,
          session_id: session.id,
          action: 'send',
          text: suggestion.replyText,
          attachment_ids: [],
          target_id: messageId,
        }
        submission.current = nextPayload
        setPendingSubmission(nextPayload)
      }

      const command = await api.createCommand(submission.current)
      setReceipt(command)
      useAstrorderStore.getState().mergeCommands([command])
      if (['failed', 'cancelled'].includes(command.state)) {
        submission.current = null
        setPendingSubmission(null)
        throw new Error(command.error || '确认消息未发送成功，请重试。')
      }
      if (!['accepted', 'running', 'completed'].includes(command.state)) {
        throw new Error('确认发送结果尚未确认，请稍后检查。')
      }
      setPendingSubmission(null)

      window.dispatchEvent(
        new CustomEvent('astrorder:session-submitted', {
          detail: scopeKey(session.agent_id, session.id),
        }),
      )

      const history = await api.getMessages(session.id, session.agent_id).catch(() => null)
      if (history) {
        useAstrorderStore.getState().mergeMessages(session.agent_id, session.id, history.items)
      }
    } catch (cause) {
      setError(cause instanceof Error ? cause.message : '发送确认失败，请重试。')
    } finally {
      setBusy(false)
    }
  }

  const handleFill = () => {
    if (onFillComposer) {
      onFillComposer(suggestion.replyText)
      return
    }
    useAstrorderStore.getState().setDraftText(session.agent_id, session.id, suggestion.replyText)
    window.dispatchEvent(
      new CustomEvent('astrorder:focus-composer', {
        detail: scopeKey(session.agent_id, session.id),
      }),
    )
  }

  const primaryLabel = busy
    ? '发送中…'
    : uncertain
      ? '检查发送结果'
      : turnRunning
        ? '本轮执行中…'
        : suggestion.buttonLabel

  return (
    <div
      className={[
        'quick-confirm-bar',
        `is-tone-${suggestion.tone}`,
        sent ? 'is-settled' : 'is-pending',
        compact ? 'is-compact' : '',
      ]
        .filter(Boolean)
        .join(' ')}
      role="region"
      aria-label="快捷确认操作"
      data-testid={`quick-confirm-${messageId}`}
    >
      <div className="quick-confirm-copy">
        <span className="quick-confirm-badge">{sent ? '已确认' : '待确认'}</span>
        <span className="quick-confirm-excerpt" title={suggestion.excerpt}>
          {suggestion.excerpt}
        </span>
      </div>
      <div className="quick-confirm-actions">
        {sent ? (
          <span className="quick-confirm-settled-note">
            <IconCheck size={14} aria-hidden="true" />
            <span>已发送「{suggestion.replyText}」</span>
          </span>
        ) : (
          <>
            <button
              type="button"
              className="quick-confirm-fill-btn"
              onClick={handleFill}
              disabled={busy}
              title={`将「${suggestion.replyText}」填入输入框以便补充说明`}
              aria-label="填入输入框"
            >
              <IconPencil size={13} aria-hidden="true" />
              {!compact && <span>修改后发</span>}
            </button>
            <button
              type="button"
              className={`quick-confirm-primary-btn is-tone-${suggestion.tone}`}
              onClick={() => void handleConfirm()}
              disabled={busy || turnRunning}
              title={`直接发送：${suggestion.replyText}`}
            >
              {busy ? (
                <IconLoader2 size={14} className="rotating-icon" aria-hidden="true" />
              ) : (
                <IconCornerDownLeft size={14} aria-hidden="true" />
              )}
              <span>{primaryLabel}</span>
            </button>
          </>
        )}
      </div>
      {error && (
        <div className="quick-confirm-error" role="alert">
          {error}
        </div>
      )}
    </div>
  )
}
