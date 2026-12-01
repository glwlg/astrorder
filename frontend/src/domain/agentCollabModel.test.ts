import { describe, expect, it } from 'vitest'
import type { Agent, Message, Session, SessionSwarm, Task } from './types'
import { buildAgentCollabModel } from './agentCollabModel'

const agents: Record<string, Agent> = {
  'antigravity-local': { id: 'antigravity-local', kind: 'antigravity', name: 'Antigravity', status: 'ready', capabilities: ['chat'], limitation: null },
  'codex-local': { id: 'codex-local', kind: 'codex', name: 'Codex', status: 'ready', capabilities: ['chat'], limitation: null },
  'hermes-local': { id: 'hermes-local', kind: 'hermes', name: 'Hermes', status: 'ready', capabilities: ['chat'], limitation: null },
}

const mainSession: Session = {
  id: 'sess-main',
  agent_id: 'codex-local',
  title: '核心重构',
  workspace: '/home/luwei/workspace/astrorder',
  status: 'running',
  updated_at: '2026-12-01T09:00:00Z',
}

describe('buildAgentCollabModel', () => {
  it('unifies Codex/Hermes subagent tasks, message tool spawns, cross-agent delegations, and same-project peers without Antigravity Swarm', () => {
    const tasks: Task[] = [
      {
        id: 't-sub-1',
        session_id: 'sess-main',
        agent_id: 'codex-local',
        kind: 'subagent',
        title: '验证单测子代理',
        status: 'running',
        progress: { child_session_id: 'sess-child-1', role: 'Verifier' },
        command: null,
        logs: [{ id: 'log-1', level: 'info', created_at: '2026-12-01T09:01:00Z', text: 'Running go test ./...' }],
        target_id: 'sess-child-1',
        created_at: '2026-12-01T09:00:10Z',
        updated_at: '2026-12-01T09:01:00Z',
      },
    ]

    const messages: Message[] = [
      {
        id: 'm-tool-1',
        session_id: 'sess-main',
        agent_id: 'codex-local',
        role: 'tool',
        kind: 'tool',
        text: '',
        attachments: [],
        command_id: null,
        created_at: '2026-12-01T09:00:30Z',
        tool: {
          name: 'delegate_task',
          status: 'completed',
          arguments: { role: 'Schema Auditor', prompt: 'Check SQL migrations' },
        },
      },
    ]

    const allSessions: Session[] = [
      mainSession,
      {
        id: 'sess-child-1',
        agent_id: 'codex-local',
        title: '验证单测子代理',
        workspace: '/home/luwei/workspace/astrorder',
        status: 'running',
        updated_at: '2026-12-01T09:01:00Z',
        parent_agent_id: 'codex-local',
        parent_session_id: 'sess-main',
        native_kind: 'subagent',
      },
      {
        id: 'sess-hermes-worker',
        agent_id: 'hermes-local',
        title: '文档巡检 Bot',
        workspace: '/home/luwei/workspace/astrorder',
        status: 'waiting_approval',
        updated_at: '2026-12-01T09:00:50Z',
        delegation_parent_agent_id: 'codex-local',
        delegation_parent_session_id: 'sess-main',
      },
      {
        id: 'sess-peer-agy',
        agent_id: 'antigravity-local',
        title: 'UI 样式精修',
        workspace: '/home/luwei/workspace/astrorder',
        status: 'running',
        updated_at: '2026-12-01T09:00:45Z',
      },
    ]

    const model = buildAgentCollabModel({
      session: mainSession,
      agent: agents['codex-local'],
      agents,
      allSessions,
      tasks,
      messages,
      swarm: null,
    })

    expect(model.mode).toBe('delegation')
    expect(model.coordinator.agentKind).toBe('codex')
    // Task + child session deduplicated into one unit, plus Hermes delegation + message tool subagent
    expect(model.collaborators.map((u) => u.name)).toContain('验证单测子代理')
    expect(model.collaborators.map((u) => u.name)).toContain('文档巡检 Bot')
    expect(model.collaborators.map((u) => u.name)).toContain('Schema Auditor')
    expect(model.counts.working).toBe(1)
    expect(model.counts.approval).toBe(1)
    expect(model.projectPeers).toHaveLength(1)
    expect(model.projectPeers[0].name).toBe('UI 样式精修')
    expect(model.projectPeers[0].agentKind).toBe('antigravity')
  })

  it('partitions active Antigravity Swarm members from large historical killed rosters', () => {
    const agySession: Session = {
      ...mainSession,
      id: 'agy-root',
      agent_id: 'antigravity-local',
      title: '功能迭代',
    }
    const swarm: SessionSwarm = {
      supported: true,
      available: true,
      active: true,
      kind: 'swarm',
      title: 'Braun ET66 Polish',
      coordinator_session_id: 'agy-root',
      current_session_id: 'agy-root',
      is_coordinator: true,
      summary: { total: 10, working: 1, waiting: 1, stopped: 0, killed: 8 },
      members: [
        { name: 'coordinator', role: 'coordinator', is_coordinator: true, conversation_id: 'agy-root', state: 'working' },
        { name: 'verifier', role: 'worker', is_coordinator: false, conversation_id: 'w-ver', state: 'working', last_message: 'Running tests' },
        { name: 'monitor-2', role: 'worker', is_coordinator: false, conversation_id: 'w-mon', state: 'waiting' },
        ...Array.from({ length: 8 }, (_, i) => ({
          name: `old-worker-${i}`,
          role: 'worker',
          is_coordinator: false,
          conversation_id: `w-old-${i}`,
          state: 'killed' as const,
        })),
      ],
      board: [
        { id: '1', kind: 'message', author: 'verifier', targets: ['coordinator'], text: '[done] All 79 tests passed', created_at: '2026-12-01T09:02:00Z' },
      ],
    }

    const model = buildAgentCollabModel({
      session: agySession,
      agent: agents['antigravity-local'],
      agents,
      allSessions: [agySession],
      tasks: [],
      swarm,
    })

    expect(model.mode).toBe('swarm')
    expect(model.title).toBe('Braun ET66 Polish')
    expect(model.collaborators.map((u) => u.name)).toEqual(['verifier', 'monitor-2'])
    expect(model.archivedCollaborators).toHaveLength(8)
    expect(model.signals[0].isDone).toBe(true)
  })
})
