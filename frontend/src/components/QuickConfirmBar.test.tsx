import { cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react'
import { afterEach, describe, expect, it, vi } from 'vitest'
import { api } from '../api/client'
import type { Command, Session } from '../domain/types'
import { useAstrorderStore } from '../state/store'
import { QuickConfirmBar } from './QuickConfirmBar'

const session: Session = {
  id: 'sess-1',
  agent_id: 'antigravity-local',
  title: '告警中心',
  workspace: '/home/luwei/workspace/OpsCore',
  status: 'idle',
  updated_at: '2026-12-01T08:00:00Z',
}

afterEach(() => {
  cleanup()
  vi.restoreAllMocks()
  useAstrorderStore.setState({ drafts: {}, commands: {} })
})

describe('QuickConfirmBar', () => {
  it('renders a tailored one-click confirm button and sends an idempotent command', async () => {
    const receipt: Command = {
      id: 'quick-confirm:msg-1',
      agent_id: session.agent_id,
      session_id: session.id,
      action: 'send',
      state: 'accepted',
      text: '确认，请提交并推送。',
      attachments: [],
      created_at: '2026-12-01T08:01:00Z',
      error: null,
      target_id: 'msg-1',
    }
    const createCommand = vi.spyOn(api, 'createCommand').mockResolvedValue(receipt)
    vi.spyOn(api, 'getMessages').mockResolvedValue({ items: [], next_cursor: null })

    render(
      <QuickConfirmBar
        messageId="msg-1"
        messageText={
          '验证通过。\n\n> 如需我现在把本次「自动派单告警级别配置」一并提交并推送，直接确认即可。\n\nModern Web Guidance\n\n- forms: details'
        }
        session={session}
      />,
    )

    const confirmBtn = screen.getByRole('button', { name: '确认提交并推送' })
    expect(confirmBtn).toBeInTheDocument()
    fireEvent.click(confirmBtn)

    await waitFor(() =>
      expect(createCommand).toHaveBeenCalledWith(
        expect.objectContaining({
          id: 'quick-confirm:msg-1',
          agent_id: session.agent_id,
          session_id: session.id,
          action: 'send',
          text: '确认，请提交并推送。',
          target_id: 'msg-1',
        }),
      ),
    )
    expect(await screen.findByText(/已发送「确认，请提交并推送。」/)).toBeInTheDocument()
  })

  it('fills composer draft and emits focus event when clicking 修改后发', () => {
    const focusHandler = vi.fn()
    window.addEventListener('astrorder:focus-composer', focusHandler)

    render(
      <QuickConfirmBar
        messageId="msg-2"
        messageText="如果方案没问题，直接确认即可。"
        session={session}
      />,
    )

    fireEvent.click(screen.getByRole('button', { name: '填入输入框' }))
    expect(useAstrorderStore.getState().drafts['antigravity-local::sess-1']?.text).toBe('确认，请继续。')
    expect(focusHandler).toHaveBeenCalledOnce()

    window.removeEventListener('astrorder:focus-composer', focusHandler)
  })

  it('renders nothing for non-confirmation replies or read-only sessions', () => {
    const { container: c1 } = render(
      <QuickConfirmBar
        messageId="msg-3"
        messageText="已完成提交并推送至 origin/master。"
        session={session}
      />,
    )
    expect(c1.firstChild).toBeNull()

    const { container: c2 } = render(
      <QuickConfirmBar
        messageId="msg-4"
        messageText="如需提交并推送，直接确认即可。"
        session={session}
        readOnly
      />,
    )
    expect(c2.firstChild).toBeNull()
  })
})
