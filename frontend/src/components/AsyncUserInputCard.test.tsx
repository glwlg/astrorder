import { MantineProvider } from '@mantine/core'
import { cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react'
import { afterEach, expect, it, vi } from 'vitest'
import { api } from '../api/client'
import type { Command, Message } from '../domain/types'
import { Transcript } from '../features/chat/Transcript'
import { MobileTranscript } from '../features/mobile/MobileTranscript'
import { useAstrorderStore } from '../state/store'
import { AsyncUserInputCard, hasLaterNativeInput } from './AsyncUserInputCard'

const message: Message = { id: 'call-question', agent_id: 'codex', session_id: 'thread', role: 'assistant', kind: 'message', text: '', attachments: [], tool: null, command_id: null, created_at: '2026-10-16T05:53:24Z', delivery: 'async', questions: [{ title: '喜欢哪种题材？', options: ['星际探索', '时间旅行', '人工智能'] }] }
const command: Command = { id: 'async-answer:call-question', agent_id: 'codex', session_id: 'thread', action: 'send', target_id: message.id, text: '时间旅行', attachments: [], state: 'accepted', created_at: '', error: null }
afterEach(() => { cleanup(); useAstrorderStore.getState().resetRuntime(); vi.restoreAllMocks() })
it.each(['desktop', 'mobile'])('renders async choices in the real %s transcript and sends ordinary user input', async mode => {
 const send = vi.spyOn(api, 'createCommand').mockResolvedValue(command)
 const sync = vi.spyOn(api, 'respondUserInput')
 vi.spyOn(api, 'getMessages').mockResolvedValue({ items: [message, { ...message, id: 'answer', delivery: null, questions: null, role: 'user', text: '时间旅行' }], next_cursor: null })
 render(mode === 'desktop' ? <MantineProvider><Transcript messages={[message]} outbox={[]} /></MantineProvider> : <MobileTranscript messages={[message]} busy={false} hasOlder={false} loadingOlder={false} loadOlder={vi.fn()} onMessageAction={vi.fn()} onImage={vi.fn()} onSwipe={vi.fn()} />)
 fireEvent.click(screen.getByRole('radio', { name: '时间旅行' }))
 fireEvent.click(screen.getByRole('button', { name: '发送回答' }))
 await screen.findByText('回答已接收。')
 expect(send).toHaveBeenCalledExactlyOnceWith({ id: command.id, agent_id: 'codex', session_id: 'thread', action: 'send', text: '时间旅行', attachment_ids: [], target_id: message.id })
 expect(sync).not.toHaveBeenCalled()
})
it('restores closure from native subsequent input, including manual answers, without sending', () => {
 const send = vi.spyOn(api, 'createCommand')
 render(<MantineProvider><Transcript messages={[message, { ...message, role: 'user', id: 'manual-answer', text: '时间旅行', delivery: null, questions: null }]} outbox={[]} /></MantineProvider>)
 expect(screen.getByText('已有后续输入，此问题已结束。')).toBeInTheDocument()
 expect(screen.queryByRole('button', { name: '发送回答' })).not.toBeInTheDocument()
 expect(send).not.toHaveBeenCalled()
})
it('reads a lost receipt before retrying and never dispatches a second answer', async () => {
 const send = vi.spyOn(api, 'createCommand').mockRejectedValue(new Error('lost response'))
 const read = vi.spyOn(api, 'getCommands').mockResolvedValue({ items: [command] })
 render(<AsyncUserInputCard message={message} />)
 fireEvent.click(screen.getByRole('radio', { name: '时间旅行' }))
 fireEvent.click(screen.getByRole('button', { name: '发送回答' }))
 await screen.findByRole('alert')
 fireEvent.click(screen.getByRole('button', { name: '检查发送结果' }))
 await screen.findByText('回答已接收。')
 expect(read).toHaveBeenCalledWith('thread', 'codex')
 expect(send).toHaveBeenCalledTimes(1)
})
it('shows unconfirmed restored commands as read-only receipt checks after reload', async () => {
 const send = vi.spyOn(api, 'createCommand')
 vi.spyOn(api, 'getCommands').mockResolvedValue({ items: [{ ...command, state: 'unknown' }] })
 render(<AsyncUserInputCard message={message} commands={[{ ...command, state: 'unknown' }]} />)
 fireEvent.click(screen.getByRole('button', { name: '检查发送结果' }))
 await screen.findByRole('alert')
 expect(send).not.toHaveBeenCalled()
})
it('allows correcting a confirmed failure using a new operation', async () => {
 const send = vi.spyOn(api, 'createCommand').mockResolvedValueOnce({ ...command, state: 'failed', error: 'not dispatched' }).mockResolvedValueOnce({ ...command, id: 'retry' })
 vi.spyOn(api, 'getMessages').mockResolvedValue({ items: [], next_cursor: null })
 render(<AsyncUserInputCard message={message} />)
 fireEvent.click(screen.getByRole('radio', { name: '时间旅行' }))
 fireEvent.click(screen.getByRole('button', { name: '发送回答' }))
 await screen.findByRole('alert')
 fireEvent.click(screen.getByRole('radio', { name: '人工智能' }))
 fireEvent.click(screen.getByRole('button', { name: '发送回答' }))
 await waitFor(() => expect(send).toHaveBeenCalledTimes(2))
 expect(send.mock.calls[1][0].id).not.toBe(send.mock.calls[0][0].id)
 expect(send.mock.calls[1][0].text).toBe('人工智能')
})
it('does not redispatch when a lost receipt remains absent', async () => {
 const send = vi.spyOn(api, 'createCommand').mockRejectedValue(new Error('lost response'))
 vi.spyOn(api, 'getCommands').mockResolvedValue({ items: [] })
 render(<AsyncUserInputCard message={message} />)
 fireEvent.click(screen.getByRole('radio', { name: '时间旅行' }))
 fireEvent.click(screen.getByRole('button', { name: '发送回答' }))
 await screen.findByRole('alert')
 fireEvent.click(screen.getByRole('button', { name: '检查发送结果' }))
 await screen.findByText('回答回执暂不可读，请稍后检查。')
 expect(send).toHaveBeenCalledTimes(1)
})
it('disables answers in a read-only session', () => {
 render(<AsyncUserInputCard message={message} readOnly />)
 expect(screen.getByRole('radio', { name: '时间旅行' })).toBeDisabled()
 expect(screen.getByRole('button', { name: '发送回答' })).toBeDisabled()
})
it('requires native input from the same scope before closing a question', () => {
 const user: Message = { ...message, role: 'user', text: '时间旅行', id: 'native-answer' }
 expect(hasLaterNativeInput([message, { ...user, id: 'optimistic-answer' }], 0)).toBe(false)
 expect(hasLaterNativeInput([message, { ...user, session_id: 'other' }], 0)).toBe(false)
 expect(hasLaterNativeInput([message, user], 0)).toBe(true)
})
it('sends all free-form answers as ordinary user input', async () => {
 const send = vi.spyOn(api, 'createCommand').mockResolvedValue(command)
 vi.spyOn(api, 'getMessages').mockResolvedValue({ items: [], next_cursor: null })
 render(<AsyncUserInputCard message={{ ...message, questions: [{ title: '题材？' }, { title: '原因？' }] }} />)
 fireEvent.change(screen.getByRole('textbox', { name: '题材？ 自行填写' }), { target: { value: '时间旅行' } })
 fireEvent.change(screen.getByRole('textbox', { name: '原因？ 自行填写' }), { target: { value: '喜欢因果谜题' } })
 fireEvent.click(screen.getByRole('button', { name: '发送回答' }))
 await screen.findByText('回答已接收。')
 expect(send.mock.calls[0][0].text).toBe('题材？\n时间旅行\n\n原因？\n喜欢因果谜题')
})
it('keeps a selected choice out of the free-form field and sends a typed alternative', async () => {
 const send = vi.spyOn(api, 'createCommand').mockResolvedValue(command)
 vi.spyOn(api, 'getMessages').mockResolvedValue({ items: [], next_cursor: null })
 render(<AsyncUserInputCard message={message} />)
 fireEvent.click(screen.getByRole('radio', { name: '时间旅行' }))
 const input = screen.getByRole('textbox', { name: '喜欢哪种题材？ 自行填写' })
 expect(input).toHaveValue('')
 fireEvent.change(input, { target: { value: '历史悬疑' } })
 expect(screen.getByRole('radio', { name: '时间旅行' })).not.toBeChecked()
 fireEvent.click(screen.getByRole('button', { name: '发送回答' }))
 await screen.findByText('回答已接收。')
 expect(send.mock.calls[0][0].text).toBe('历史悬疑')
})
it('renders Antigravity multi-select questions and closes answered native questions', async () => {
 useAstrorderStore.setState({
  agents: { 'local-antigravity': { id: 'local-antigravity', kind: 'antigravity', name: 'Antigravity', status: 'ready', capabilities: [], limitation: null } },
 })
 const agyMessage: Message = {
  ...message,
  id: 'antigravity:s:10',
  agent_id: 'local-antigravity',
  questions: [{ title: '需要汇总哪些维度？', options: ['按天趋势', '按模型拆分', '按 Agent 对比'], multi_select: true }],
 }
 const send = vi.spyOn(api, 'createCommand').mockResolvedValue({ ...command, id: 'async-answer:antigravity:s:10', agent_id: 'local-antigravity' })
 vi.spyOn(api, 'getMessages').mockResolvedValue({ items: [], next_cursor: null })
 render(<AsyncUserInputCard message={agyMessage} />)
 expect(screen.getByText('Antigravity 向你提问')).toBeInTheDocument()
 fireEvent.click(screen.getByRole('checkbox', { name: '按天趋势' }))
 fireEvent.click(screen.getByRole('checkbox', { name: '按模型拆分' }))
 fireEvent.change(screen.getByRole('textbox', { name: '需要汇总哪些维度？ 自行填写' }), { target: { value: '含缓存命中' } })
 fireEvent.click(screen.getByRole('button', { name: '发送回答' }))
 await screen.findByText('回答已接收。')
 expect(send.mock.calls[0][0].text).toBe('按天趋势；按模型拆分；含缓存命中')

 cleanup()
 render(<AsyncUserInputCard message={{ ...agyMessage, answered: true }} />)
 expect(screen.getByText('此问题已回答。')).toBeInTheDocument()
 expect(screen.queryByRole('button', { name: '发送回答' })).not.toBeInTheDocument()
})
it('displays the user submitted answer on answered single-question and multi-question cards', () => {
 render(<AsyncUserInputCard message={{ ...message, answered: true }} commands={[command]} />)
 expect(screen.getByText('回答已接收。')).toBeInTheDocument()
 expect(screen.getByText('我的回答')).toBeInTheDocument()
 expect(screen.getByText('时间旅行')).toBeInTheDocument()

 cleanup()
 const multiMsg: Message = {
  ...message,
  id: 'call-multi',
  answered: true,
  questions: [{ title: '问题 1：目标范围？' }, { title: '问题 2：发布节奏？' }],
 }
 const multiCmd: Command = {
  ...command,
  id: 'async-answer:call-multi',
  target_id: 'call-multi',
  text: '问题 1：目标范围？\n全部打穿\n分两步验收\n\n问题 2：发布节奏？\n仅本地先发布',
 }
 render(<AsyncUserInputCard message={multiMsg} commands={[multiCmd]} />)
 expect(screen.getAllByText('我的回答')).toHaveLength(2)
 expect(screen.getByText(/全部打穿[\s\S]*分两步验收/)).toBeInTheDocument()
 expect(screen.getByText('仅本地先发布')).toBeInTheDocument()
})
