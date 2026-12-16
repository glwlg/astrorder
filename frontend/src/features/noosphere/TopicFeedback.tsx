import { IconAdjustmentsHorizontal, IconChevronDown } from '@tabler/icons-react'
import { useId, useState } from 'react'
import type { NoosphereSelf, NoosphereSelfAction } from '../../api/client'
import './noosphereSelf.css'

type Topic = NonNullable<NoosphereSelf['activity']>['topics'][number]
type Feedback = Extract<NoosphereSelfAction, { action: 'feedback' }>

export function TopicFeedback({ topic, messageId, revision, busy, update }: {
  topic: Pick<Topic, 'id' | 'title' | 'realm_id' | 'follow' | 'aside_only'> & { has_correction?: boolean }
  messageId?: string
  revision: number
  busy: boolean
  update: (value: NoosphereSelfAction) => void
}) {
  const inputId = useId()
  const [text, setText] = useState('')
  const send = (feedback: Feedback['feedback']) => update({
    action: 'feedback', feedback, topic_id: topic.id, revision,
    ...(messageId && { message_id: messageId }),
    ...(feedback === 'correct' && { correction: text.trim() }),
  })
  return (
    <details className="ns-disclosure">
      <summary>
        <span className="ns-pill-row">
          <IconAdjustmentsHorizontal size={14} aria-hidden="true" />
          <span>调整关注或纠正判断</span>
        </span>
        <IconChevronDown size={15} className="ns-disclosure-chevron" aria-hidden="true" />
      </summary>
      <div className="ns-disclosure-body">
        <p className="ns-hint">只影响「{topic.title}」的心室复看，不修改身份、原则或工具权限。可在心室撤回。</p>
        <div className="ns-actions">
          <button
            type="button"
            className={`ns-btn ns-btn-sm${topic.follow ? ' ns-btn-active-pill' : ''}`}
            disabled={busy}
            onClick={() => send(topic.follow ? 'unfollow' : 'follow')}
          >
            {topic.follow ? '取消长期关注' : '长期关注'}
          </button>
          <button
            type="button"
            className={`ns-btn ns-btn-sm${topic.aside_only ? ' ns-btn-active-pill' : ''}`}
            disabled={busy}
            onClick={() => send(topic.aside_only ? 'normal' : 'less')}
          >
            {topic.aside_only ? '恢复正常交流' : topic.realm_id ? '不单独提醒' : '只在聊到时提'}
          </button>
        </div>
        <div className="ns-field">
          <label className="ns-label" htmlFor={inputId}>纠正判断 · {topic.title}</label>
          <textarea
            id={inputId}
            className="ns-textarea"
            rows={2}
            maxLength={300}
            disabled={busy}
            value={text}
            placeholder="写下你的更正，下次复看以此为准…"
            onChange={e => setText(e.currentTarget.value)}
          />
          <p className="ns-hint">保存后清除旧判断和未发草稿，下次复看以你的更正为准。不会发送聊天消息。</p>
        </div>
        <div className="ns-actions">
          <button type="button" className="ns-btn ns-btn-sm ns-btn-primary" disabled={busy || !text.trim()} onClick={() => send('correct')}>
            保存更正
          </button>
          {topic.has_correction && (
            <button type="button" className="ns-btn ns-btn-sm" disabled={busy} onClick={() => send('withdraw')}>
              撤回更正
            </button>
          )}
        </div>
      </div>
    </details>
  )
}
