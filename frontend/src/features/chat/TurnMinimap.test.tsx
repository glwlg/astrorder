import { MantineProvider } from '@mantine/core'
import { cleanup, fireEvent, render, screen } from '@testing-library/react'
import { afterEach, describe, expect, it, vi } from 'vitest'
import type { Message } from '../../domain/types'
import { TurnMinimap, buildMinimapNodes } from './TurnMinimap'

function msg(id: string, role: Message['role'], kind: Message['kind'], text: string): Message {
  return {
    id,
    session_id: 's1',
    agent_id: 'codex',
    role,
    kind,
    text,
    attachments: [],
    created_at: '2026-11-21T08:00:00Z',
    command_id: null,
    tool: null,
  }
}

describe('TurnMinimap', () => {
  afterEach(() => {
    cleanup()
    vi.restoreAllMocks()
  })

  it('includes only user messages and omits assistant replies, tool steps, and compaction notices', () => {
    const messages = [
      msg('m1', 'user', 'message', '分析系统架构'),
      msg('m2', 'tool', 'tool', 'read_file'),
      msg('m3', 'assistant', 'message', '这是修复：\n```ts\nconst x = 1\n```'),
      msg('m4', 'user', 'message', '继续优化性能'),
    ]
    const nodes = buildMinimapNodes(messages)
    expect(nodes.map((n) => ({ id: n.id, label: n.label, preview: n.preview }))).toEqual([
      { id: 'm1', label: '我的消息 · #1', preview: '分析系统架构' },
      { id: 'm4', label: '我的消息 · #2', preview: '继续优化性能' },
    ])
  })

  it('renders ticks for 2+ user messages, omits assistant ticks, previews on hover, and scrolls on click', () => {
    const messages = [
      msg('u1', 'user', 'message', '第一轮需求'),
      msg('a1', 'assistant', 'message', '第一轮回答'),
      msg('u2', 'user', 'message', '第二轮追问'),
      msg('a2', 'assistant', 'message', '第二轮回答'),
    ]
    const scroller = document.createElement('div')
    const target = document.createElement('div')
    target.dataset.turnId = 'u2'
    target.scrollIntoView = vi.fn()
    scroller.appendChild(target)

    render(
      <MantineProvider>
        <TurnMinimap visibleMessages={messages} scroller={scroller} />
      </MantineProvider>,
    )

    expect(screen.getAllByRole('button')).toHaveLength(2)
    expect(screen.queryByRole('button', { name: /第一轮回答/ })).not.toBeInTheDocument()

    const tick = screen.getByRole('button', { name: /第二轮追问/ })
    fireEvent.mouseEnter(tick)
    expect(screen.getByRole('tooltip')).toHaveTextContent('第二轮追问')

    fireEvent.click(tick)
    expect(target.scrollIntoView).toHaveBeenCalledOnce()
    expect(target).toHaveClass('turn-jump-highlight')
  })

  it('hides the rail when fewer than 2 user messages exist', () => {
    const messages = [
      msg('u1', 'user', 'message', '只有一条'),
      msg('a1', 'assistant', 'message', '回复一'),
      msg('a2', 'assistant', 'message', '回复二'),
    ]
    const { container } = render(
      <MantineProvider>
        <TurnMinimap visibleMessages={messages} scroller={document.createElement('div')} />
      </MantineProvider>,
    )
    expect(container.querySelector('.turn-minimap')).toBeNull()
  })
})
