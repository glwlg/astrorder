import { cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react'
import { afterEach, describe, expect, it, vi } from 'vitest'
import { api } from '../api/client'
import type { Command, Session } from '../domain/types'
import { useAstrorderStore } from '../state/store'
import { QuickConfirmBar, resetQuickConfirmDecisionCache } from './QuickConfirmBar'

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
  resetQuickConfirmDecisionCache()
  useAstrorderStore.setState({ drafts: {}, commands: {} })
})

describe('QuickConfirmBar', () => {
  it('prioritizes the decision model with at most the last 200 chars and sends an idempotent command', async () => {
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
    const detectSpy = vi.spyOn(api, 'detectQuickConfirm').mockResolvedValue({
      configured: true,
      source: 'decision_model',
      needs_confirm: true,
      kind: 'commit_push',
      confidence: 0.96,
    })
    const createCommand = vi.spyOn(api, 'createCommand').mockResolvedValue(receipt)
    vi.spyOn(api, 'getMessages').mockResolvedValue({ items: [], next_cursor: null })

    const longBody = `${'背景分析细节。'.repeat(50)}\n\n你点头我就发上去。`
    render(<QuickConfirmBar messageId="msg-1" messageText={longBody} session={session} />)

    const confirmBtn = await screen.findByRole('button', { name: '确认提交并推送' })
    expect(confirmBtn).toBeInTheDocument()
    expect(detectSpy).toHaveBeenCalledTimes(1)
    expect(Array.from(detectSpy.mock.calls[0][0]).length).toBeLessThanOrEqual(200)
    expect(detectSpy.mock.calls[0][0]).toContain('你点头我就发上去。')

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

  it('trusts a negative verdict from the decision model instead of overriding with keywords', async () => {
    vi.spyOn(api, 'detectQuickConfirm').mockResolvedValue({
      configured: true,
      source: 'decision_model',
      needs_confirm: false,
      confidence: 0.91,
    })

    const { container } = render(
      <QuickConfirmBar
        messageId="msg-neg"
        messageText="确认现在提交并推送吗？"
        session={session}
      />,
    )

    await waitFor(() => expect(api.detectQuickConfirm).toHaveBeenCalledTimes(1))
    expect(container.firstChild).toBeNull()
  })

  it('falls back to keyword matching when the decision model is not configured and fills composer draft', async () => {
    vi.spyOn(api, 'detectQuickConfirm').mockResolvedValue({
      configured: false,
      source: 'unconfigured',
      needs_confirm: false,
    })
    const focusHandler = vi.fn()
    window.addEventListener('astrorder:focus-composer', focusHandler)

    render(
      <QuickConfirmBar
        messageId="msg-2"
        messageText="如果方案没问题，直接确认即可。"
        session={session}
      />,
    )

    const fillBtn = await screen.findByRole('button', { name: '填入输入框' })
    fireEvent.click(fillBtn)
    expect(useAstrorderStore.getState().drafts['antigravity-local::sess-1']?.text).toBe('确认，请继续。')
    expect(focusHandler).toHaveBeenCalledOnce()

    window.removeEventListener('astrorder:focus-composer', focusHandler)
  })

  it('renders nothing for non-confirmation replies or read-only sessions', async () => {
    vi.spyOn(api, 'detectQuickConfirm').mockResolvedValue({
      configured: false,
      source: 'unconfigured',
      needs_confirm: false,
    })

    const { container: c1 } = render(
      <QuickConfirmBar
        messageId="msg-3"
        messageText="已完成提交并推送至 origin/master。"
        session={session}
      />,
    )
    await waitFor(() => expect(api.detectQuickConfirm).toHaveBeenCalledTimes(1))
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

  it('strips trailing Modern Web Guidance plugin sections before sending the 200-char tail to the decision model', async () => {
    const detectSpy = vi.spyOn(api, 'detectQuickConfirm').mockResolvedValue({
      configured: true,
      source: 'decision_model',
      needs_confirm: true,
      kind: 'commit_push',
      confidence: 0.97,
    })

    const screenshotMessage = [
      '2. 清单同步：主站 Argo CD 自动同步，**Portal（云端）Argo CD 需按需人工 Sync**。',
      '',
      '请回复 **确认** 后，我将把这批改动提交并推送到 `origin/master`。',
      '',
      '---',
      '**Modern Web Guidance**',
      '- `forms`: Kept `autocorrect="off" autocapitalize="none" spellcheck="false"` strictly on the technical `node_id` field while leaving text defaults open (no Latin-only restriction) on the Chinese `display_name` inputs, wrapped the list filter in `<search>`, linked labels/help/errors via `for` / `aria-describedby` / `aria-invalid`, and validated on `blur` / `submit` while clearing errors on `input` to prevent premature mid-typing errors.',
    ].join('\n')

    render(
      <QuickConfirmBar messageId="msg-mwg" messageText={screenshotMessage} session={session} />,
    )

    expect(await screen.findByRole('button', { name: '确认提交并推送' })).toBeInTheDocument()
    expect(detectSpy).toHaveBeenCalledTimes(1)
    const sentTail = detectSpy.mock.calls[0][0]
    expect(sentTail).toContain('请回复 确认 后，我将把这批改动提交并推送到 origin/master。')
    expect(sentTail).not.toContain('Modern Web Guidance')
    expect(sentTail).not.toContain('aria-describedby')
  })
})
