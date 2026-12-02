import { notifications } from '@mantine/notifications'
import { afterEach, describe, expect, it, vi } from 'vitest'
import { dispatchQuoteToComposer, dispatchSendToComposer } from './composerEvents'

describe('composerEvents', () => {
  afterEach(() => {
    vi.restoreAllMocks()
  })

  it('stays silent when an active composer handles quote-to-composer', () => {
    const notifySpy = vi.spyOn(notifications, 'show')
    const listener = (event: Event) => {
      event.preventDefault()
    }
    window.addEventListener('astrorder:quote-to-composer', listener)
    try {
      const ok = dispatchQuoteToComposer({
        agentId: 'local-agy',
        sessionId: 'sess-1',
        text: 'hello composer',
      })
      expect(ok).toBe(true)
      expect(notifySpy).not.toHaveBeenCalled()
    } finally {
      window.removeEventListener('astrorder:quote-to-composer', listener)
    }
  })

  it('shows a red error notification when no composer handles quote-to-composer', () => {
    const notifySpy = vi.spyOn(notifications, 'show')
    const ok = dispatchQuoteToComposer({
      agentId: 'local-agy',
      sessionId: 'sess-readonly',
      text: 'hello composer',
    })
    expect(ok).toBe(false)
    expect(notifySpy).toHaveBeenCalledWith(
      expect.objectContaining({
        color: 'red',
        message: '当前会话输入框不可用，无法填入内容',
      }),
    )
  })

  it('stays silent when send-to-composer is handled and shows error toast when unhandled', () => {
    const notifySpy = vi.spyOn(notifications, 'show')
    const listener = (event: Event) => {
      event.preventDefault()
    }
    window.addEventListener('astrorder:send-to-composer', listener)
    try {
      expect(
        dispatchSendToComposer({ agentId: 'local-agy', sessionId: 'sess-1', text: 'send now' }),
      ).toBe(true)
      expect(notifySpy).not.toHaveBeenCalled()
    } finally {
      window.removeEventListener('astrorder:send-to-composer', listener)
    }

    expect(
      dispatchSendToComposer({ agentId: 'local-agy', sessionId: 'sess-readonly', text: 'send now' }),
    ).toBe(false)
    expect(notifySpy).toHaveBeenCalledWith(
      expect.objectContaining({
        color: 'red',
        message: '当前会话输入框不可用，无法发送内容',
      }),
    )
  })
})
