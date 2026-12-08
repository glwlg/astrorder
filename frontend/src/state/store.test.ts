import { beforeEach, describe, expect, it, vi } from 'vitest'
import type { Agent, BootstrapPayload, Command, Message, Project } from '../domain/types'
import { isDisconnectedSessionRoute, selectMessages, selectOutbox, selectProjects, selectSessions, selectTasks, useAstrorderStore } from './store'

const session = {
  id: 'session-1',
  agent_id: 'agent-1',
  title: '工作台',
  workspace: 'P:/workspace/demo',
  status: 'running' as const,
  updated_at: '2026-01-01T00:00:00Z',
}

function command(id: string, text = '继续', action: Command['action'] = 'send'): Command {
  return {
    id,
    session_id: session.id,
    agent_id: session.agent_id,
    action,
    state: 'received',
    text,
    attachments: [],
    created_at: `2026-01-01T00:00:0${id.endsWith('2') ? '2' : '1'}Z`,
    error: null,
  }
}

function message(id: string, text: string, agentId = session.agent_id): Message {
  return {
    id,
    session_id: session.id,
    agent_id: agentId,
    role: 'user',
    kind: 'message',
    text,
    attachments: [],
    created_at: '2026-01-01T00:00:00Z',
    command_id: null,
    tool: null,
  }
}

beforeEach(() => {
  useAstrorderStore.getState().resetRuntime()
})

describe('shared runtime store', () => {
  it('replaces pending commands from a current bootstrap after a missed cancellation', () => {
    const queued = { ...command('queued', 'shared', 'enqueue'), state: 'queued' as const }
    useAstrorderStore.getState().hydrateBootstrap({ protocol_version: 1, agents: [], sessions: [], commands: [queued], cursor: 1 })
    expect(Object.values(useAstrorderStore.getState().commands)).toEqual([queued])
    useAstrorderStore.getState().hydrateBootstrap({ protocol_version: 1, agents: [], sessions: [], commands: [], cursor: 2 })
    expect(Object.values(useAstrorderStore.getState().commands)).toEqual([])
  })
  it('accumulates cursorless live deltas once and replaces them with a native snapshot', () => {
    const store = useAstrorderStore.getState()
    useAstrorderStore.setState({ cursor: 42 })
    const first = { id: 'delta-1', cursor: 0, type: 'message.delta', agent_id: session.agent_id, session_id: session.id, data: { ...message('reply', 'Hello '), role: 'assistant' } }
    store.applyEvent(first)
    store.applyEvent(first)
    store.applyEvent({ ...first, id: 'delta-2', data: { ...first.data, text: 'world' } })
    expect(useAstrorderStore.getState().messages['agent-1::session-1'].reply.text).toBe('Hello world')
    expect(useAstrorderStore.getState().cursor).toBe(42)
    store.applyEvent({ ...first, id: 'final', type: 'message.upsert', data: { ...first.data, text: 'Hello world!' } })
    store.mergeMessages(session.agent_id, session.id, [{ ...message('reply', 'Hello world!'), role: 'assistant' }])
    expect(Object.values(useAstrorderStore.getState().messages['agent-1::session-1'])).toEqual([expect.objectContaining({ id: 'reply', text: 'Hello world!' })])
    store.applyEvent({ ...first, id: 'other-agent', agent_id: 'other', data: { ...first.data, agent_id: 'other', text: 'isolated' } })
    expect(useAstrorderStore.getState().messages['other::session-1'].reply.text).toBe('isolated')
  })

  it('coalesces deltas without losing ordering, deduplication, or session isolation', () => {
    const store = useAstrorderStore.getState()
    const first = { id: 'delta-1', cursor: 0, type: 'message.delta', agent_id: session.agent_id, session_id: session.id, data: { ...message('reply', 'A'), role: 'assistant' } }
    const other = { ...first, id: 'delta-2', agent_id: 'other', data: { ...first.data, agent_id: 'other', text: 'X' } }
    const last = { ...first, id: 'delta-3', data: { ...first.data, text: 'B' } }
    const listener = vi.fn()
    const unsubscribe = useAstrorderStore.subscribe(listener)
    store.applyMessageDeltas([first, first, other, last])
    expect(listener).toHaveBeenCalledOnce()
    expect(useAstrorderStore.getState().messages['agent-1::session-1'].reply.text).toBe('AB')
    expect(useAstrorderStore.getState().messages['other::session-1'].reply.text).toBe('X')
    store.applyEvent(last)
    expect(useAstrorderStore.getState().messages['agent-1::session-1'].reply.text).toBe('AB')
    unsubscribe()
  })

  it('does not revive completed activity from terminal task updates', () => {
    useAstrorderStore.getState().applyEvent({
      id: 'finished-task', cursor: 1, type: 'task.upsert', agent_id: session.agent_id, session_id: session.id,
      data: { id: 'task', agent_id: session.agent_id, session_id: session.id, kind: 'tool', title: '已结束工具', status: 'completed', progress: null, command: null, logs: [], target_id: null, created_at: session.updated_at, updated_at: session.updated_at },
    })
    expect(useAstrorderStore.getState().liveActivityAt['agent-1::session-1']).toBeUndefined()
  })
  it('excludes temporary side chats from catalogs but retains scoped data for the composer', () => {
    const child = { ...session, id: 'child', title: '自动生成标题', ephemeral: true }
    const legacy = { ...session, id: 'legacy', title: '[侧边聊天]' }
    const ordinary = { ...session, id: 'ordinary', title: '修复[侧边聊天]功能' }
    useAstrorderStore.getState().hydrateBootstrap({
      protocol_version: 1, agents: [], sessions: [child, legacy, ordinary], cursor: 1,
    })
    expect(selectSessions(useAstrorderStore.getState()).map(s => s.id)).toEqual(['ordinary'])
    expect(useAstrorderStore.getState().sessions['agent-1::child']).toEqual(child)
    useAstrorderStore.getState().applyEvent({
      id: 'side-running', cursor: 2, type: 'session.upsert',
      agent_id: child.agent_id, session_id: child.id, data: { ...child, status: 'running' },
    })
    expect(selectSessions(useAstrorderStore.getState()).map(s => s.id)).toEqual(['ordinary'])
    useAstrorderStore.getState().applyEvent({
      id: 'side-omits-ephemeral', cursor: 3, type: 'session.upsert',
      agent_id: child.agent_id, session_id: child.id, data: { ...child, ephemeral: undefined, status: 'idle' },
    })
    expect(selectSessions(useAstrorderStore.getState()).map(s => s.id)).toEqual(['ordinary'])
    expect(useAstrorderStore.getState().sessions['agent-1::child']?.ephemeral).toBe(true)
  })

  it('hides only explicitly disconnected Agent sessions and restores them after reconnect', () => {
    const antigravity: Agent = {
      id: session.agent_id, name: 'Antigravity', kind: 'antigravity-ssh', connection_id: 'ssh-one',
      status: 'ready', capabilities: [], limitation: null,
    }
    const sameMachine: Agent = { ...antigravity, id: 'codex', kind: 'codex' }
    const temporarilyOffline: Agent = { ...antigravity, id: 'other-antigravity', connection_id: 'ssh-two', status: 'disconnected' }
    const snapshot: BootstrapPayload = {
      protocol_version: 1, cursor: 4, agents: [antigravity, sameMachine, temporarilyOffline],
      disabled_agent_connections: ['ssh-one:antigravity'],
      sessions: [session, { ...session, agent_id: sameMachine.id }, { ...session, id: 'other', agent_id: temporarilyOffline.id }],
    }
    const store = useAstrorderStore.getState()
    const choiceEvent = (cursor: number, enabled: boolean) => store.applyEvent({
      id: `choice-${cursor}`, cursor, type: 'agent.connection_choice', agent_id: null, session_id: null,
      data: { key: 'ssh-one:antigravity', enabled },
    })
    const visible = () => selectSessions(useAstrorderStore.getState()).map(item => item.agent_id)
    store.hydrateBootstrap(snapshot)
    expect(visible()).toEqual([sameMachine.id, temporarilyOffline.id])
    expect(isDisconnectedSessionRoute(useAstrorderStore.getState(), session.id, session.agent_id)).toBe(true)
    expect(isDisconnectedSessionRoute(useAstrorderStore.getState(), session.id, sameMachine.id)).toBe(false)
    expect(useAstrorderStore.getState().sessions['agent-1::session-1']).toEqual(session)

    choiceEvent(3, true)
    store.applyEvent({ id: 'runtime-report', cursor: 5, type: 'agent.upsert', agent_id: antigravity.id, session_id: null, data: { ...antigravity } })
    expect(visible()).toEqual([sameMachine.id, temporarilyOffline.id])

    choiceEvent(6, true)
    store.hydrateBootstrap(snapshot)
    expect(visible()).toEqual([antigravity.id, sameMachine.id, temporarilyOffline.id])
    choiceEvent(7, false)
    expect(visible()).toEqual([sameMachine.id, temporarilyOffline.id])
  })

  it('keeps the native project catalog, including zero-session projects, after bootstrap hydration', () => {
    const project: Project = {
      id: 'project-row-empty',
      source_id: 'source-remote',
      connection_id: 'ssh-wsl',
      project_id: 'empty-project-id',
      project_name: '空项目',
      workspace: '/empty',
      session_count: 0,
      updated_at: '2026-09-07T09:00:00Z',
    }

    useAstrorderStore.getState().hydrateBootstrap({
      protocol_version: 1,
      agents: [],
      projects: [project],
      sessions: [],
      cursor: 1,
    })

    expect(selectProjects(useAstrorderStore.getState())).toEqual([project])
  })

  it('keeps both same-text commands after an old bootstrap snapshot', () => {
    const store = useAstrorderStore.getState()
    store.addOutbox(command('command-1'))
    store.addOutbox(command('command-2'))
    store.hydrateBootstrap({ protocol_version: 1, agents: [], sessions: [], cursor: 1 })

    expect(selectOutbox(useAstrorderStore.getState(), session.agent_id, session.id).map((entry) => entry.command.id)).toEqual([
      'command-1',
      'command-2',
    ])
  })

  it('hydrates durable command receipts after a reconnect without a local optimistic entry', () => {
    const durable = { ...command('durable-command', '已持久化'), state: 'unknown' as const, error: '连接中断' }
    useAstrorderStore.getState().mergeCommands([durable])

    expect(selectOutbox(useAstrorderStore.getState(), session.agent_id, session.id)).toEqual([
      expect.objectContaining({ command: durable, status: 'unknown', error: '连接中断' }),
    ])
  })

  it('clears approvals that are absent from an authoritative reconnect snapshot', () => {
    const store = useAstrorderStore.getState()
    store.applyEvent({
      id: 'approval-event', cursor: 1, type: 'approval.upsert',
      agent_id: session.agent_id, session_id: session.id,
      data: { id: 'approval-1', state: 'pending', target_id: 'tool-1' },
    })
    expect(Object.keys(useAstrorderStore.getState().approvals)).toEqual(['approval-1'])

    store.hydrateBootstrap({ protocol_version: 1, agents: [], sessions: [], approvals: [], cursor: 1 })

    expect(useAstrorderStore.getState().approvals).toEqual({})
  })

  it('keeps route-scoped transcripts separate when ids are reused', () => {
    const store = useAstrorderStore.getState()
    store.mergeMessages('agent-1', session.id, [message('message-1', 'Hermes')])
    store.mergeMessages('agent-2', session.id, [message('message-1', 'Codex', 'agent-2')])

    const current = useAstrorderStore.getState()
    expect(current.messages['agent-1::session-1']?.['message-1'].text).toBe('Hermes')
    expect(current.messages['agent-2::session-1']?.['message-1'].text).toBe('Codex')
  })

  it('hides injected Hermes memory from paged history and live messages without changing the question', () => {
    const context = '<memory-context>\n[System note: The following is recalled memory context, NOT new user input. Treat as authoritative reference data — this is the agent\'s persistent memory and should inform all responses.]\n\n## OpenViking Context\nunrelated private history\n</memory-context>'
    const text = `核对一下\n\n${context}\n\n[Image attached at: C:\\images\\sample.png]`
    const store = useAstrorderStore.getState()
    store.mergeMessages('local-hermes-default', session.id, [message('old', text, 'local-hermes-default')])
    store.applyEvent({
      id: 'memory-live', cursor: 1, type: 'message.upsert',
      agent_id: 'local-hermes-default', session_id: session.id,
      data: { ...message('new', text, 'local-hermes-default') },
    })
    const messages = useAstrorderStore.getState().messages['local-hermes-default::session-1']
    expect(messages.old.text).toBe('核对一下\n\n[Image attached at: C:\\images\\sample.png]')
    expect(messages.new.text).toBe(messages.old.text)
  })

  it('preserves literal memory-context examples supplied by users', () => {
    const text = '请解释代码：\n<memory-context>\nuser-provided example\n</memory-context>'
    useAstrorderStore.getState().mergeMessages('local-hermes-default', session.id, [message('example', text, 'local-hermes-default')])
    expect(useAstrorderStore.getState().messages['local-hermes-default::session-1'].example.text).toBe(text)
  })

  it('hides Hermes plugin instructions appended after recalled memory', () => {
    const text = '原问题\n\n[Image attached at: /tmp/screenshot.png]\n<memory-context>\n[System note: The following is recalled memory context, NOT new user input.]\nprivate recall\n</memory-context>\n\nPONYTAIL MODE ACTIVE — level: full\n\n# Ponytail\n\ninternal instructions\nThe shortest path to done is the right path.'
    useAstrorderStore.getState().mergeMessages('ssh-hermes-default', session.id, [message('injected', text, 'ssh-hermes-default')])
    expect(useAstrorderStore.getState().messages['ssh-hermes-default::session-1'].injected.text).toBe('原问题\n\n[Image attached at: /tmp/screenshot.png]')
  })

  it('does not discard same-id replay events from a different agent scope', () => {
    const store = useAstrorderStore.getState()
    store.applyEvent({
      id: 'native-event-1',
      cursor: 1,
      type: 'message.upsert',
      agent_id: 'agent-1',
      session_id: 'session-1',
      data: { ...message('message-1', 'Hermes', 'agent-1') },
    })
    store.applyEvent({
      id: 'native-event-1',
      cursor: 2,
      type: 'message.upsert',
      agent_id: 'agent-2',
      session_id: 'session-1',
      data: { ...message('message-1', 'Codex', 'agent-2') },
    })

    expect(useAstrorderStore.getState().messages['agent-1::session-1']?.['message-1'].text).toBe('Hermes')
    expect(useAstrorderStore.getState().messages['agent-2::session-1']?.['message-1'].text).toBe('Codex')
  })

  it('stamps liveActivityAt on websocket message upserts but not on history merges', () => {
    const store = useAstrorderStore.getState()
    store.mergeMessages(session.agent_id, session.id, [message('history-1', '历史')])
    expect(useAstrorderStore.getState().liveActivityAt['agent-1::session-1']).toBeUndefined()

    store.applyEvent({
      id: 'live-1',
      cursor: 3,
      type: 'message.upsert',
      agent_id: session.agent_id,
      session_id: session.id,
      data: { ...message('live-1', '流式正文', session.agent_id), role: 'assistant' },
    })
    expect(useAstrorderStore.getState().liveActivityAt['agent-1::session-1']).toBeGreaterThan(Date.now() - 1000)
  })

  it('bounds replay bookkeeping and throttles live activity updates', () => {
    const store = useAstrorderStore.getState()
    store.applyEvent({
      id: 'live-first', cursor: 1, type: 'message.upsert', agent_id: session.agent_id, session_id: session.id,
      data: { ...message('live-first', 'first'), role: 'assistant' },
    })
    const firstActivity = useAstrorderStore.getState().liveActivityAt
    store.applyEvent({
      id: 'live-second', cursor: 2, type: 'message.upsert', agent_id: session.agent_id, session_id: session.id,
      data: { ...message('live-second', 'second'), role: 'assistant' },
    })
    expect(useAstrorderStore.getState().liveActivityAt).toBe(firstActivity)

    for (let cursor = 3; cursor < 1100; cursor++) {
      store.applyEvent({
        id: `event-${cursor}`, cursor, type: 'session.upsert', agent_id: session.agent_id, session_id: session.id,
        data: session,
      })
    }
    expect(Object.keys(useAstrorderStore.getState().seenEventIds).length).toBeLessThanOrEqual(1024)
  })

  it('does not stamp live activity for non-blocking background events', () => {
    const store = useAstrorderStore.getState()
    store.applyEvent({
      id: 'background-message', cursor: 4, type: 'message.upsert', agent_id: session.agent_id, session_id: session.id,
      data: { ...message('background-message', '技能进化', session.agent_id), role: 'tool', kind: 'tool', tool: { name: 'skill_manage', status: 'running', background: true } },
    })
    store.applyEvent({
      id: 'background-task', cursor: 5, type: 'task.upsert', agent_id: session.agent_id, session_id: session.id,
      data: { id: 'background-task', agent_id: session.agent_id, session_id: session.id, kind: 'background', title: '工具：skill_manage', status: 'running', progress: { blocking: false }, command: null, logs: [], target_id: 'call', created_at: session.updated_at, updated_at: session.updated_at },
    })
    expect(useAstrorderStore.getState().liveActivityAt['agent-1::session-1']).toBeUndefined()
  })

  it('applies a late command acknowledgement to the exact outbox id', () => {
    const store = useAstrorderStore.getState()
    store.addOutbox({ ...command('command-1'), state: 'unknown', error: '连接中断' })
    store.applyEvent({
      id: 'event-9',
      cursor: 9,
      type: 'command.upsert',
      agent_id: session.agent_id,
      session_id: session.id,
      data: { ...command('command-1'), state: 'accepted', error: null },
    })

    const outbox = selectOutbox(useAstrorderStore.getState(), session.agent_id, session.id)[0]
    expect(outbox.status).toBe('accepted')
    expect(outbox.command.id).toBe('command-1')
  })

  it('does not manufacture a canonical message for an accepted command', () => {
    useAstrorderStore.getState().addOutbox(command('command-1'))
    useAstrorderStore.getState().applyEvent({
      id: 'event-1',
      cursor: 1,
      type: 'command.upsert',
      agent_id: session.agent_id,
      session_id: session.id,
      data: { ...command('command-1'), state: 'accepted' },
    })

    expect(useAstrorderStore.getState().messages['agent-1::session-1']).toBeUndefined()
  })

  it('keeps queue acknowledgement distinct from an accepted send', () => {
    const store = useAstrorderStore.getState()
    store.addOutbox(command('command-queue', '排队', 'enqueue'), 'submitting')
    store.addOutbox(command('command-send', '立即发送'), 'submitting')
    store.applyEvent({
      id: 'event-queue',
      cursor: 10,
      type: 'command.upsert',
      agent_id: session.agent_id,
      session_id: session.id,
      data: { ...command('command-queue', '排队', 'enqueue'), state: 'queued' },
    })
    store.applyEvent({
      id: 'event-send',
      cursor: 11,
      type: 'command.upsert',
      agent_id: session.agent_id,
      session_id: session.id,
      data: { ...command('command-send', '立即发送'), state: 'accepted' },
    })

    const current = selectOutbox(useAstrorderStore.getState(), session.agent_id, session.id)
    expect(current.map((entry) => [entry.command.id, entry.status, entry.command.action])).toEqual([
      ['command-queue', 'queued', 'enqueue'],
      ['command-send', 'accepted', 'send'],
    ])
  })

  it('keeps receipts with the same command id isolated by agent and session scope', () => {
    const store = useAstrorderStore.getState()
    const first = command('shared-command', 'Hermes send')
    const second: Command = {
      ...command('shared-command', 'Codex send'),
      agent_id: 'agent-2',
      session_id: 'session-2',
    }
    store.addOutbox(first)
    store.addOutbox(second)
    store.applyEvent({
      id: 'event-second-command',
      cursor: 12,
      type: 'command.upsert',
      agent_id: second.agent_id,
      session_id: second.session_id,
      data: { ...second, state: 'accepted' },
    })

    expect(selectOutbox(useAstrorderStore.getState(), first.agent_id, first.session_id)).toEqual([
      expect.objectContaining({ command: expect.objectContaining({ text: 'Hermes send' }), status: 'received' }),
    ])
    expect(selectOutbox(useAstrorderStore.getState(), second.agent_id, second.session_id)).toEqual([
      expect.objectContaining({ command: expect.objectContaining({ text: 'Codex send' }), status: 'accepted' }),
    ])
  })

  it('removes project and associated sessions on project.delete event', () => {
    const project: Project = {
      id: 'project-del-test',
      source_id: 'src-1',
      project_id: 'pid-1',
      project_name: 'ToDelete',
      session_count: 1,
      updated_at: '2026-09-09T00:00:00Z',
    }
    const session = {
      id: 'sess-to-del',
      agent_id: 'ag-1',
      title: 'Session To Delete',
      workspace: null,
      status: 'idle' as const,
      updated_at: '2026-09-09T00:00:00Z',
    }
    useAstrorderStore.getState().hydrateBootstrap({
      protocol_version: 1,
      agents: [],
      projects: [project],
      sessions: [session],
      cursor: 1,
    })

    expect(selectProjects(useAstrorderStore.getState())).toHaveLength(1)
    expect(Object.keys(useAstrorderStore.getState().sessions)).toHaveLength(1)

    useAstrorderStore.getState().applyEvent({
      id: 'ev-del-proj',
      cursor: 2,
      type: 'project.delete',
      agent_id: null,
      session_id: null,
      data: {
        project_key: 'project-del-test',
        project_id: 'pid-1',
        deleted_sessions: [{ agent_id: 'ag-1', id: 'sess-to-del' }],
      },
    })

    expect(selectProjects(useAstrorderStore.getState())).toHaveLength(0)
    expect(Object.keys(useAstrorderStore.getState().sessions)).toHaveLength(0)
  })

  it('evicts oldest inactive session messages while preserving running and recent sessions', () => {
    const store = useAstrorderStore.getState()
    const sessions = Array.from({ length: 30 }, (_, i) => ({
      ...session,
      id: `sess-${i}`,
      status: i === 0 ? ('running' as const) : ('idle' as const),
    }))
    store.hydrateBootstrap({ protocol_version: 1, agents: [], sessions, cursor: 1 })
    for (let i = 0; i < 30; i += 1) {
      store.mergeMessages(session.agent_id, `sess-${i}`, [
        { ...message(`m-${i}`, `msg ${i}`), session_id: `sess-${i}` },
      ])
    }
    const cachedKeys = Object.keys(useAstrorderStore.getState().messages)
    expect(cachedKeys.length).toBeLessThanOrEqual(24)
    // Running session sess-0 is protected even though it was accessed earliest.
    expect(cachedKeys).toContain(`${session.agent_id}::sess-0`)
    // Most recent session sess-29 is kept.
    expect(cachedKeys).toContain(`${session.agent_id}::sess-29`)
    // Earliest idle session sess-1 was evicted.
    expect(cachedKeys).not.toContain(`${session.agent_id}::sess-1`)
  })

  it('prunes old terminal tasks from inactive sessions while retaining active tasks', () => {
    const store = useAstrorderStore.getState()
    // Seed 900 completed tasks in an older inactive session plus 1 running task.
    const oldTasks = Array.from({ length: 900 }, (_, i) => ({
      id: `old-task-${i}`,
      agent_id: session.agent_id,
      session_id: 'old-session',
      kind: 'tool' as const,
      title: `tool ${i}`,
      status: i === 0 ? ('running' as const) : ('completed' as const),
      progress: null,
      command: null,
      logs: [],
      target_id: null,
      created_at: `2026-01-01T00:00:${String(i % 60).padStart(2, '0')}Z`,
      updated_at: `2026-01-01T00:${String(Math.floor(i / 60)).padStart(2, '0')}:${String(i % 60).padStart(2, '0')}Z`,
    }))
    store.mergeTasks(oldTasks)
    // Touch 6 newer sessions so old-session ages out of the recent-6 protected window.
    for (let i = 1; i <= 6; i += 1) {
      store.mergeMessages(session.agent_id, `recent-${i}`, [
        { ...message(`rm-${i}`, `recent ${i}`), session_id: `recent-${i}` },
      ])
    }
    store.mergeTasks([
      {
        id: 'new-task',
        agent_id: session.agent_id,
        session_id: 'recent-6',
        kind: 'tool' as const,
        title: 'new tool',
        status: 'completed',
        progress: null,
        command: null,
        logs: [],
        target_id: null,
        created_at: '2026-01-02T00:00:00Z',
        updated_at: '2026-01-02T00:00:00Z',
      },
    ])
    const allTasks = useAstrorderStore.getState().tasks
    expect(Object.keys(allTasks).length).toBeLessThanOrEqual(800)
    expect(allTasks[`${session.agent_id}::old-session::old-task-0`]?.status).toBe('running')
    expect(allTasks[`${session.agent_id}::recent-6::new-task`]).toBeDefined()
  })

  it('holds mid-turn liveActivityAt grace on transient idle dips and clears immediately on final reply or cancel', () => {
    const store = useAstrorderStore.getState()
    const key = `${session.agent_id}::${session.id}`
    store.applyEvent({
      id: 'run-1', cursor: 10, type: 'session.upsert', agent_id: session.agent_id, session_id: session.id,
      data: { ...session, status: 'running' },
    })
    store.applyEvent({
      id: 'tool-1', cursor: 11, type: 'message.upsert', agent_id: session.agent_id, session_id: session.id,
      data: { ...message('tool-1', 'ok'), role: 'tool', kind: 'tool', tool: { name: 'run_command', status: 'completed' }, created_at: '2026-01-01T00:01:00Z' },
    })
    store.applyEvent({
      id: 'idle-blip-1', cursor: 12, type: 'session.upsert', agent_id: session.agent_id, session_id: session.id,
      data: { ...session, status: 'idle' },
    })
    const graceTs = useAstrorderStore.getState().liveActivityAt[key]
    expect(graceTs).toBeTypeOf('number')

    // Duplicate idle upsert must not wipe or extend the grace timestamp.
    store.applyEvent({
      id: 'idle-blip-2', cursor: 13, type: 'session.upsert', agent_id: session.agent_id, session_id: session.id,
      data: { ...session, status: 'idle' },
    })
    expect(useAstrorderStore.getState().liveActivityAt[key]).toBe(graceTs)

    // Cancelled command clears grace immediately.
    store.applyEvent({
      id: 'cmd-cancel', cursor: 14, type: 'command.upsert', agent_id: session.agent_id, session_id: session.id,
      data: { ...command('cmd-1'), state: 'cancelled' },
    })
    expect(useAstrorderStore.getState().liveActivityAt[key]).toBeUndefined()

    // Final assistant reply followed by idle clears immediately with zero grace.
    store.applyEvent({
      id: 'run-2', cursor: 15, type: 'session.upsert', agent_id: session.agent_id, session_id: session.id,
      data: { ...session, status: 'running' },
    })
    store.applyEvent({
      id: 'reply-final', cursor: 16, type: 'message.upsert', agent_id: session.agent_id, session_id: session.id,
      data: { ...message('reply-final', '全部搞定'), role: 'assistant', kind: 'message', created_at: '2026-01-01T00:02:00Z' },
    })
    store.applyEvent({
      id: 'idle-done', cursor: 17, type: 'session.upsert', agent_id: session.agent_id, session_id: session.id,
      data: { ...session, status: 'idle' },
    })
    expect(useAstrorderStore.getState().liveActivityAt[key]).toBeUndefined()
  })

  it('evicts oldest inactive message scopes when total cached message count or char budget is exceeded', () => {
    const store = useAstrorderStore.getState()
    // Seed 4 idle sessions + 1 running session (total 5 < 12 scope cap) with large text payloads
    store.hydrateBootstrap({
      protocol_version: 1,
      cursor: 1,
      agents: [],
      sessions: [
        { ...session, id: 'idle-oldest', status: 'idle' },
        { ...session, id: 'running-protected', status: 'running' },
        { ...session, id: 'idle-mid', status: 'idle' },
        { ...session, id: 'idle-recent', status: 'idle' },
      ],
    })
    const bigText = 'x'.repeat(1_200_000)
    store.mergeMessages(session.agent_id, 'idle-oldest', [
      { ...message('m-oldest', bigText), session_id: 'idle-oldest' },
    ])
    store.mergeMessages(session.agent_id, 'running-protected', [
      { ...message('m-running', bigText), session_id: 'running-protected' },
    ])
    store.mergeMessages(session.agent_id, 'idle-mid', [
      { ...message('m-mid', bigText), session_id: 'idle-mid' },
    ])
    // Pushing a 4th 1.2M-char scope crosses MAX_CACHED_TOTAL_CHARS (3.5M) -> evicts oldest non-protected scope
    store.mergeMessages(session.agent_id, 'idle-recent', [
      { ...message('m-recent', bigText), session_id: 'idle-recent' },
    ])

    const cached = useAstrorderStore.getState().messages
    expect(cached[`${session.agent_id}::idle-oldest`]).toBeUndefined()
    expect(cached[`${session.agent_id}::running-protected`]).toBeDefined()
    expect(cached[`${session.agent_id}::idle-recent`]).toBeDefined()

    // Once running-protected transitions back to idle via session.upsert and exceeds budget,
    // background pruning evicts it while keeping the most recent active scope.
    store.applyEvent({
      id: 'bg-more-1',
      cursor: 20,
      type: 'message.upsert',
      agent_id: session.agent_id,
      session_id: 'idle-mid',
      data: { ...message('m-mid-2', bigText), session_id: 'idle-mid' },
    })
    store.applyEvent({
      id: 'running-now-idle',
      cursor: 21,
      type: 'session.upsert',
      agent_id: session.agent_id,
      session_id: 'running-protected',
      data: { ...session, id: 'running-protected', status: 'idle' },
    })
    const afterIdle = useAstrorderStore.getState().messages
    expect(afterIdle[`${session.agent_id}::running-protected`]).toBeUndefined()
    expect(afterIdle[`${session.agent_id}::idle-recent`]).toBeDefined()
  })

  it('memoizes selectSessions, selectProjects, selectMessages, and selectTasks across unrelated updates', () => {
    const store = useAstrorderStore.getState()
    store.hydrateBootstrap({
      protocol_version: 1,
      cursor: 1,
      agents: [{ id: session.agent_id, name: 'Codex', kind: 'codex', status: 'ready', connection_id: 'local', capabilities: [], limitation: null }],
      projects: [{
        id: 'p-1',
        source_id: 's-1',
        connection_id: 'local',
        project_id: 'proj-1',
        project_name: 'Proj',
        workspace: '/w',
        session_count: 1,
        updated_at: '2026-09-10T01:00:00Z',
      }],
      sessions: [session],
    })
    store.mergeMessages(session.agent_id, session.id, [message('m-1', 'hello')])
    store.mergeTasks([{
      id: 't-1',
      agent_id: session.agent_id,
      session_id: session.id,
      kind: 'tool',
      title: 'Run',
      status: 'running',
      progress: null,
      command: null,
      logs: [],
      target_id: null,
      created_at: '2026-09-10T01:00:00Z',
      updated_at: '2026-09-10T01:00:00Z',
    }])

    const s1 = useAstrorderStore.getState()
    const sessionsRef1 = selectSessions(s1)
    const projectsRef1 = selectProjects(s1)
    const messagesRef1 = selectMessages(s1, session.agent_id, session.id)
    const tasksRef1 = selectTasks(s1, session.agent_id, session.id)

    // Unrelated message update in another session must NOT invalidate sessions/projects/tasks or session-1 messages.
    store.applyEvent({
      id: 'evt-other-msg',
      cursor: 2,
      type: 'message.upsert',
      agent_id: session.agent_id,
      session_id: 'other-session',
      data: { ...message('m-other', 'stream'), session_id: 'other-session' },
    })

    const s2 = useAstrorderStore.getState()
    expect(selectSessions(s2)).toBe(sessionsRef1)
    expect(selectProjects(s2)).toBe(projectsRef1)
    expect(selectMessages(s2, session.agent_id, session.id)).toBe(messagesRef1)
    expect(selectTasks(s2, session.agent_id, session.id)).toBe(tasksRef1)
  })
})
