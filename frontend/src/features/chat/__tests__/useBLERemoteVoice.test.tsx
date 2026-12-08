import { useRef, useState } from 'react'
import { act, render, screen } from '@testing-library/react'
import { describe, expect, it, vi } from 'vitest'
import { applyVoiceTranscript, useBLERemoteVoice } from '../useVoiceInput'

function Harness({
  id,
  onAutoSubmit,
}: {
  id: string
  onAutoSubmit?: (text: string) => void
}) {
  const [text, setText] = useState('')
  const ref = useRef<HTMLTextAreaElement>(null)
  const remote = useBLERemoteVoice({
    textareaRef: ref,
    onText: (t, ev) => setText((cur) => applyVoiceTranscript(cur, t, ev)),
    onAutoSubmit,
  })
  return (
    <div>
      <textarea ref={ref} data-testid={`input-${id}`} value={text} onChange={(e) => setText(e.target.value)} />
      <span data-testid={`status-${id}`}>{remote.status}</span>
      {remote.error && <span data-testid={`err-${id}`}>{remote.error}</span>}
    </div>
  )
}

describe('useBLERemoteVoice', () => {
  it('routes streaming transcript and final text only to the focused composer', () => {
    render(
      <>
        <Harness id="a" />
        <Harness id="b" />
      </>,
    )
    const inputA = screen.getByTestId('input-a') as HTMLTextAreaElement
    const inputB = screen.getByTestId('input-b') as HTMLTextAreaElement
    inputA.focus()

    act(() => {
      window.dispatchEvent(
        new CustomEvent('astrorder:remote-voice', {
          detail: { state: 'recording', session_id: 's1', device: '小米蓝牙语音遥控器' },
        }),
      )
    })
    expect(screen.getByTestId('status-a').textContent).toBe('recording')
    expect(screen.getByTestId('status-b').textContent).toBe('idle')

    act(() => {
      window.dispatchEvent(
        new CustomEvent('astrorder:remote-voice', {
          detail: { state: 'transcript', session_id: 's1', text: '今天天气' },
        }),
      )
    })
    expect(inputA.value).toBe('今天天气')
    expect(inputB.value).toBe('')

    act(() => {
      window.dispatchEvent(
        new CustomEvent('astrorder:remote-voice', {
          detail: { state: 'done', session_id: 's1', text: '今天天气怎么样', auto_submit: false },
        }),
      )
    })
    expect(inputA.value).toBe('今天天气怎么样')
    expect(inputB.value).toBe('')
    expect(screen.getByTestId('status-a').textContent).toBe('idle')
  })

  it('auto-submits and clears interim text when auto_submit is enabled', () => {
    const onAutoSubmit = vi.fn()
    render(<Harness id="single" onAutoSubmit={onAutoSubmit} />)
    const input = screen.getByTestId('input-single') as HTMLTextAreaElement
    input.focus()

    act(() => {
      window.dispatchEvent(
        new CustomEvent('astrorder:remote-voice', {
          detail: { state: 'recording', session_id: 's2', device: '小米蓝牙语音遥控器' },
        }),
      )
      window.dispatchEvent(
        new CustomEvent('astrorder:remote-voice', {
          detail: { state: 'transcript', session_id: 's2', text: '帮我查' },
        }),
      )
      window.dispatchEvent(
        new CustomEvent('astrorder:remote-voice', {
          detail: { state: 'done', session_id: 's2', text: '帮我查一下部署状态', auto_submit: true },
        }),
      )
    })

    expect(onAutoSubmit).toHaveBeenCalledWith('帮我查一下部署状态')
    expect(input.value).toBe('')
  })

  it('ignores BLE remote events already claimed by Noosphere Concierge', () => {
    const onAutoSubmit = vi.fn()
    render(<Harness id="concierge" onAutoSubmit={onAutoSubmit} />)
    const input = screen.getByTestId('input-concierge') as HTMLTextAreaElement
    input.focus()

    act(() => {
      window.dispatchEvent(
        new CustomEvent('astrorder:remote-voice', {
          detail: {
            state: 'done',
            session_id: 's3',
            text: '帮我看看可信空间进展',
            route_mode: 'concierge',
            handled_by_concierge: true,
            auto_submit: true,
          },
        }),
      )
    })

    expect(onAutoSubmit).not.toHaveBeenCalled()
    expect(input.value).toBe('')
    expect(screen.getByTestId('status-concierge').textContent).toBe('idle')
  })
})
