import { MantineProvider } from '@mantine/core'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react'
import { afterEach, expect, it, vi } from 'vitest'
import { api, type SelfMessage } from '../../api/client'
import { SelfInbox } from './SelfInbox'

afterEach(() => {
  cleanup()
  vi.restoreAllMocks()
})

const message: SelfMessage = {
  id: 'note-1', cursor: 31, role: 'assistant', title: '园艺', body: '是否继续育苗？',
  topic_id: 'garden', realm_id: 'plants', created_at: 1716998400, read_at: 0, origin: '惦记',
}

it('refreshes fresh badges on a short reconnect even with global reconnect disabled', async () => {
  vi.spyOn(api, 'getSelfUnread').mockResolvedValueOnce({ unread: 1 }).mockResolvedValue({ unread: 0 })
  const client = new QueryClient({ defaultOptions: { queries: { refetchOnReconnect: false } } })
  render(<QueryClientProvider client={client}><MantineProvider><SelfInbox /></MantineProvider></QueryClientProvider>)
  expect(await screen.findByRole('button', { name: '识海消息，1 条未读' })).toBeInTheDocument()
  fireEvent(window, new Event('offline'))
  fireEvent(window, new Event('online'))
  expect(await screen.findByRole('button', { name: '识海消息' })).toBeInTheDocument()
})

it('shares a count, reads only the opened thread, keeps the original quote and retry ID on conflict', async () => {
  const summary = vi.spyOn(api, 'getSelfUnread').mockResolvedValue({ unread: 2 })
  const page = vi.spyOn(api, 'getSelfMessages').mockResolvedValue({
    items: [message, { ...message, id: 'note-2', topic_id: 'other', cursor: 29, title: '另一个主题' }], more: false,
    revision: 7, realms: { plants: '生活记录' },
  })
  const read = vi.spyOn(api, 'readSelfMessage').mockResolvedValue({ ok: true })
  const send = vi.spyOn(api, 'replySelfMessage').mockRejectedValueOnce(new Error('原域已解绑')).mockResolvedValue({ ok: true })
  const client = new QueryClient()
  render(
    <QueryClientProvider client={client}>
      <MantineProvider><SelfInbox placement="mobile" /><SelfInbox placement="island" /></MantineProvider>
    </QueryClientProvider>,
  )
  const buttons = await screen.findAllByRole('button', { name: '识海消息，2 条未读' })
  expect(buttons).toHaveLength(2)
  expect(summary).toHaveBeenCalledTimes(1)
  expect(page).not.toHaveBeenCalled()
  fireEvent.click(buttons[0])
  const row = await screen.findByRole('button', { name: /生活记录 · 园艺/ })
  expect(read).not.toHaveBeenCalled()
  fireEvent.click(row)
  await waitFor(() => expect(read).toHaveBeenCalledTimes(1))
  expect(read.mock.calls[0][0]).toBe('note-1')
  const input = screen.getByRole('textbox', { name: /引用回复 · 园艺/ })
  fireEvent.change(input, { target: { value: '继续研究' } })
  fireEvent.click(screen.getByText('发送回复'))
  expect(await screen.findByText('原域已解绑')).toBeInTheDocument()
  expect(input).toHaveValue('继续研究')
  expect(send.mock.calls[0][0]).toEqual({ reply_to: 'note-1', text: '继续研究', id: expect.any(String) })
  fireEvent.click(screen.getByText('发送回复'))
  await waitFor(() => expect(send).toHaveBeenCalledTimes(2))
  expect(send.mock.calls[1][0]).toEqual(send.mock.calls[0][0])
})

it('groups a multi-turn topic into one continuous conversation and replies to the latest assistant message', async () => {
  vi.spyOn(api, 'getSelfUnread').mockResolvedValue({ unread: 1 })
  vi.spyOn(api, 'getSelfMessages').mockResolvedValue({
    items: [
      { id: 'self-3', cursor: 33, role: 'assistant', title: '自我认识', body: '明白了：**建设还没收尾**，先稳住。', topic_id: 'self-1', realm_id: '', created_at: 1716999000, read_at: 0, reply_to: 'user-2', origin: '自我认识' },
      { id: 'user-2', cursor: 32, role: 'user', title: '自我认识', body: '自研系统继续自己运维，主要想退外采。', topic_id: 'self-1', realm_id: '', created_at: 1716998900, read_at: 1, reply_to: 'self-1', origin: '自我认识' },
      { id: 'self-1', cursor: 31, role: 'assistant', title: '自我认识', body: '退出运维的交接前置条件是什么？', topic_id: 'self-1', realm_id: '', created_at: 1716998400, read_at: 1, origin: '自我认识' },
    ],
    more: false, revision: 12, realms: {},
  })
  const read = vi.spyOn(api, 'readSelfMessage').mockResolvedValue({ ok: true })
  const send = vi.spyOn(api, 'replySelfMessage').mockResolvedValue({ ok: true })
  render(<QueryClientProvider client={new QueryClient()}><MantineProvider><SelfInbox /></MantineProvider></QueryClientProvider>)

  fireEvent.click(await screen.findByRole('button', { name: '识海消息，1 条未读' }))
  const threadButtons = await screen.findAllByRole('button', { name: /全局 · 自我认识/ })
  expect(threadButtons).toHaveLength(1)
  expect(threadButtons[0]).toHaveTextContent('3 条')

  fireEvent.click(threadButtons[0])
  await waitFor(() => expect(read).toHaveBeenCalledWith('self-3'))

  const log = screen.getByRole('log', { name: '自我认识 对话记录' })
  const text = log.textContent ?? ''
  expect(text.indexOf('退出运维的交接前置条件是什么？')).toBeLessThan(text.indexOf('自研系统继续自己运维'))
  expect(text.indexOf('自研系统继续自己运维')).toBeLessThan(text.indexOf('建设还没收尾'))
  expect(text).not.toContain('**建设还没收尾**')

  const input = screen.getByRole('textbox', { name: /引用回复 · 自我认识/ })
  fireEvent.change(input, { target: { value: '下季度再协调人员' } })
  fireEvent.click(screen.getByText('发送回复'))
  await waitFor(() => expect(send).toHaveBeenCalledTimes(1))
  expect(send.mock.calls[0][0]).toEqual({ reply_to: 'self-3', text: '下季度再协调人员', id: expect.any(String) })
  // Thread stays open after sending so the conversation continues smoothly.
  expect(screen.getByRole('log', { name: '自我认识 对话记录' })).toBeInTheDocument()
})

it('anchors explicit corrections to the selected thread without posting a reply', async () => {
  vi.spyOn(api, 'getSelfUnread').mockResolvedValue({ unread: 0 })
  vi.spyOn(api, 'getSelfMessages').mockResolvedValue({
    items: [{ ...message, read_at: 1, follow: true }], more: false, revision: 9, realms: { plants: '生活记录' },
  })
  const update = vi.spyOn(api, 'updateNoosphereSelf').mockResolvedValue({
    generation: 1, revision: 10, paused: false, stale: false, realm_ids: [], sources: {}, facts: [],
  })
  const send = vi.spyOn(api, 'replySelfMessage')
  render(<QueryClientProvider client={new QueryClient()}><MantineProvider><SelfInbox /></MantineProvider></QueryClientProvider>)
  fireEvent.click(screen.getByRole('button', { name: '识海消息' }))
  fireEvent.click(await screen.findByRole('button', { name: /生活记录 · 园艺/ }))
  fireEvent.click(screen.getByText('调整关注或纠正判断'))
  expect(screen.getByText('取消长期关注')).toBeInTheDocument()
  expect(screen.getByText('不单独提醒')).toBeInTheDocument()
  expect(screen.getByRole('button', { name: '保存更正' })).toBeDisabled()
  fireEvent.change(screen.getByLabelText('纠正判断 · 园艺'), { target: { value: ' 只种薄荷 ' } })
  fireEvent.click(screen.getByText('保存更正'))
  expect(await screen.findByText('已更新这条惦记。')).toBeInTheDocument()
  expect(update.mock.calls[0][0]).toEqual({ action: 'feedback', feedback: 'correct', topic_id: 'garden', message_id: 'note-1', revision: 9, correction: '只种薄荷' })
  expect(send).not.toHaveBeenCalled()
})
