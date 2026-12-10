import { useRef, useState } from 'react'
import { IconCheck, IconMessageQuestion } from '@tabler/icons-react'
import { api } from '../api/client'
import type { Command, CommandPayload, Message } from '../domain/types'
import { useAstrorderStore } from '../state/store'
import { agentKindLabel } from './AgentBrandIcon'

export function isAsyncQuestion(message: Message): boolean {
 return message.role === 'assistant' && message.delivery === 'async' && Boolean(message.questions?.length)
}

export function sameAsyncQuestion(a: Message, b: Message): boolean {
 if (a.agent_id !== b.agent_id || a.session_id !== b.session_id) return false
 if (a.id === b.id) return true
 if (a.delivery !== 'async' || b.delivery !== 'async') return false
 const qa = a.questions || []
 const qb = b.questions || []
 if (qa.length > 0 && qa.length === qb.length) {
  if (qa.every((q, idx) => q.title.trim() === qb[idx].title.trim())) return true
 }
 const ta = (a.text || '').trim()
 const tb = (b.text || '').trim()
 return Boolean(ta && ta === tb)
}

function commandMatchesAsyncQuestion(
 command: Command,
 message: Message,
 sessionMessages: readonly Message[] = [],
): boolean {
 if (
  command.agent_id !== message.agent_id ||
  command.session_id !== message.session_id ||
  command.action !== 'send' ||
  !['accepted', 'running', 'completed'].includes(command.state)
 ) {
  return false
 }
 if (command.target_id === message.id || command.id === `async-answer:${message.id}`) {
  return true
 }
 if (
  command.target_id &&
  sessionMessages.some(
   (other) => other.id === command.target_id && sameAsyncQuestion(message, other),
  )
 ) {
  return true
 }
 const questions = message.questions || []
 if (
  command.id.startsWith('async-answer:') &&
  questions.length > 1 &&
  questions.every((q) => q.title.trim() && command.text.includes(q.title.trim()))
 ) {
  return true
 }
 return false
}

export function isAsyncQuestionAnswered(
 message: Message,
 sessionMessages: readonly Message[] = [],
 sessionCommands: readonly Command[] = [],
): boolean {
 if (message.answered) return true
 if (
  sessionMessages.some(
   (other) =>
    other.id !== message.id &&
    Boolean(other.answered) &&
    sameAsyncQuestion(message, other),
  )
 ) {
  return true
 }
 return sessionCommands.some((cmd) => commandMatchesAsyncQuestion(cmd, message, sessionMessages))
}

export function hasLaterNativeInput(messages: Message[], index: number): boolean {
 const question = messages[index]
 if (!question) return false
 if (question.answered) return true
 return messages.slice(index + 1).some(m => m.agent_id === question.agent_id && m.session_id === question.session_id && m.role === 'user' && !m.id.startsWith('optimistic-') && Boolean(m.text.trim() || m.attachments.length))
}

export function parseAsyncAnswers(
 questions: readonly { title: string; options?: string[] | null; multi_select?: boolean }[],
 rawText: string | null | undefined,
): { perQuestion: (string | null)[]; fallback: string | null } {
 const trimmed = (rawText || '').trim()
 if (!trimmed) return { perQuestion: questions.map(() => null), fallback: null }
 if (questions.length <= 1) {
  const title = questions[0]?.title.trim()
  if (title && trimmed.startsWith(`${title}\n`)) {
   const body = trimmed.slice(title.length + 1).trim()
   if (body) return { perQuestion: [body], fallback: null }
  }
  return { perQuestion: [trimmed], fallback: null }
 }
 const positions: { idx: number; start: number; bodyStart: number }[] = []
 let cursor = 0
 for (let i = 0; i < questions.length; i++) {
  const title = questions[i].title.trim()
  if (!title) continue
  const token = `${title}\n`
  const found = trimmed.indexOf(token, cursor)
  if (found < 0) return { perQuestion: questions.map(() => null), fallback: trimmed }
  positions.push({ idx: i, start: found, bodyStart: found + token.length })
  cursor = found + token.length
 }
 if (positions.length !== questions.length) {
  return { perQuestion: questions.map(() => null), fallback: trimmed }
 }
 const perQuestion: (string | null)[] = questions.map(() => null)
 for (let i = 0; i < positions.length; i++) {
  const end = i + 1 < positions.length ? positions[i + 1].start : trimmed.length
  const ans = trimmed.slice(positions[i].bodyStart, end).trim()
  perQuestion[positions[i].idx] = ans || null
 }
 return { perQuestion, fallback: null }
}

/** Async questions accept ordinary user input; they have no pending RPC ID. */
export function AsyncUserInputCard({ message, commands = [], messages = [], continued = false, readOnly = false }: { message: Message; commands?: Command[]; messages?: readonly Message[]; continued?: boolean; readOnly?: boolean }) {
 const questions = message.questions || []
 const agentKind = useAstrorderStore(state => state.agents[message.agent_id]?.kind)
 const senderLabel = agentKind ? agentKindLabel(agentKind) : 'Codex'
 const [values, setValues] = useState<Record<number, string>>({})
 const [multiValues, setMultiValues] = useState<Record<number, string[]>>({})
 const [customValues, setCustomValues] = useState<Record<number, string>>({})
 const [busy, setBusy] = useState(false)
 const [error, setError] = useState('')
 const [receipt, setReceipt] = useState<Command | null>(null)
 const submission = useRef<CommandPayload | null>(null)
 const saved = receipt || commands.find(c =>
  c.agent_id === message.agent_id &&
  c.session_id === message.session_id &&
  c.action === 'send' &&
  (c.target_id === message.id || c.id === `async-answer:${message.id}` || commandMatchesAsyncQuestion(c, message, messages)) &&
  c.state !== 'failed' &&
  c.state !== 'cancelled',
 )
 const sent = Boolean(saved && ['accepted', 'running', 'completed'].includes(saved.state))
 const isClosed = continued || Boolean(message.answered)
 const parsedAnswers = parseAsyncAnswers(questions, sent ? (saved?.text || submission.current?.text) : null)
 const uncertain = Boolean(submission.current || saved && !['failed', 'cancelled'].includes(saved.state))
 const answerAt = (index: number): string => {
  const q = questions[index]
  if (q?.multi_select) {
   const picked = (multiValues[index] || []).map(v => v.trim()).filter(Boolean)
   const custom = customValues[index]?.trim()
   if (custom) picked.push(custom)
   return picked.join('；')
  }
  return values[index]?.trim() || ''
 }
 const valid = questions.length > 0 && questions.every((_, i) => Boolean(answerAt(i)))
 const submit = async () => {
  if (busy || sent || isClosed || readOnly) return
  setBusy(true); setError('')
  try {
   if (uncertain) {
    const result = await api.getCommands(message.session_id, message.agent_id)
    useAstrorderStore.getState().mergeCommands(result.items)
    const found = result.items.find(c => c.id === (submission.current?.id || saved?.id))
    if (found) {
     setReceipt(found)
     if (['failed', 'cancelled'].includes(found.state)) { submission.current = null; throw new Error(found.error || '回答未发送，可修改后重新发送。') }
     if (['accepted', 'running', 'completed'].includes(found.state)) return
     throw new Error('回答发送结果尚未确认，请稍后检查。')
    }
    // An absent receipt does not prove that native dispatch never happened.
    throw new Error('回答回执暂不可读，请稍后检查。')
   }
   if (!submission.current) {
    const priorFailure = receipt || commands.find(c => c.target_id === message.id && c.agent_id === message.agent_id && c.session_id === message.session_id)
    submission.current = { id: priorFailure ? crypto.randomUUID() : `async-answer:${message.id}`, agent_id: message.agent_id, session_id: message.session_id, action: 'send', text: questions.length === 1 ? answerAt(0) : questions.map((q, i) => `${q.title}\n${answerAt(i)}`).join('\n\n'), attachment_ids: [], target_id: message.id }
   }
   const command = await api.createCommand(submission.current)
   setReceipt(command)
   useAstrorderStore.getState().mergeCommands([command])
   if (['failed', 'cancelled'].includes(command.state)) { submission.current = null; throw new Error(command.error || '回答未发送，可修改后重新发送。') }
   if (!['accepted', 'running', 'completed'].includes(command.state)) throw new Error('回答发送结果尚未确认，请稍后检查。')
   // Read native history without resending; its user item closes the card after reload.
   const history = await api.getMessages(message.session_id, message.agent_id).catch(() => null)
   if (history) useAstrorderStore.getState().mergeMessages(message.agent_id, message.session_id, history.items)
  } catch (cause) { setError(cause instanceof Error ? cause.message : '回答发送失败') }
  finally { setBusy(false) }
 }
 return <section className="user-input-card" aria-label="会话内异步询问">
  <div className="user-input-heading"><IconMessageQuestion size={16} aria-hidden /><span>{senderLabel} 向你提问</span></div>
  {isClosed || sent ? <>
   <p className="user-input-status" role="status">{sent ? '回答已接收。' : message.answered ? '此问题已回答。' : '已有后续输入，此问题已结束。'}</p>
   <div className="user-input-qa-list">
    {questions.map((q, i) => <div className="user-input-qa-item" key={i}>
     <p className="user-input-summary">{q.title}</p>
     {parsedAnswers.perQuestion[i] && <div className="user-input-answer" aria-label="我的回答">
      <span className="user-input-answer-badge"><IconCheck size={12} aria-hidden /><span>我的回答</span></span>
      <p className="user-input-answer-text">{parsedAnswers.perQuestion[i]}</p>
     </div>}
    </div>)}
    {parsedAnswers.fallback && <div className="user-input-answer" aria-label="我的回答">
     <span className="user-input-answer-badge"><IconCheck size={12} aria-hidden /><span>我的回答</span></span>
     <p className="user-input-answer-text">{parsedAnswers.fallback}</p>
    </div>}
   </div>
  </> : <form onSubmit={e => { e.preventDefault(); void submit() }}>
   {questions.map((q, i) => <fieldset className="user-input-field" key={i} disabled={busy || uncertain || readOnly}>
    <legend>{q.title}</legend>
    <div className="user-input-options">{q.options?.map(option => <label className="user-input-option" key={option}>{q.multi_select
     ? <input type="checkbox" name={`${message.id}:${i}`} checked={(multiValues[i] || []).includes(option)} onChange={e => setMultiValues(cur => { const prev = cur[i] || []; return { ...cur, [i]: e.target.checked ? [...prev, option] : prev.filter(item => item !== option) } })} />
     : <input type="radio" name={`${message.id}:${i}`} checked={values[i] === option} onChange={() => { setValues(v => ({ ...v, [i]: option })); setCustomValues(v => ({ ...v, [i]: '' })) }} />}<span>{option}</span></label>)}</div>
    <label className="user-input-custom"><span>自行填写</span><input aria-label={`${q.title} 自行填写`} name={`${message.id}:${i}:custom`} placeholder={q.options?.length ? (q.multi_select ? '可补充其他说明…' : '也可以输入其他回答…') : '输入你的回答…'} value={customValues[i] || ''} onChange={e => { const val = e.target.value; setCustomValues(v => ({ ...v, [i]: val })); if (!q.multi_select) setValues(v => ({ ...v, [i]: val })) }} /></label>
   </fieldset>)}
   {error && <p className="user-input-error" role="alert">{error}</p>}
   <div className="user-input-actions"><button className="user-input-submit" type="submit" disabled={readOnly || busy || !valid && !uncertain}>{busy ? '发送中…' : uncertain ? '检查发送结果' : '发送回答'}</button></div>
  </form>}
 </section>
}
