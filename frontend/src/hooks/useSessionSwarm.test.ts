import { describe, expect, it } from 'vitest'
import type { SessionSwarm } from '../domain/types'
import { preserveUnchangedSwarmData } from './useSessionSwarm'

function sampleSwarm(overrides: Partial<SessionSwarm> = {}): SessionSwarm {
  return {
    supported: true,
    available: true,
    active: true,
    kind: 'swarm',
    title: 'Demo Swarm',
    coordinator_session_id: 'coord-1',
    current_session_id: 'coord-1',
    is_coordinator: true,
    summary: { total: 2, working: 1, waiting: 1, stopped: 0, killed: 0 },
    members: [
      {
        name: 'coordinator',
        role: 'coordinator',
        is_coordinator: true,
        conversation_id: 'coord-1',
        state: 'waiting',
        title: 'Demo Swarm',
        updated_at: '2026-12-08T05:00:00Z',
      },
      {
        name: 'worker-1',
        role: 'worker',
        is_coordinator: false,
        conversation_id: 'worker-1',
        state: 'working',
        title: '@worker-1',
        last_message: 'running checks',
        updated_at: '2026-12-08T05:00:05Z',
      },
    ],
    board: [
      {
        id: 'b-1',
        kind: 'brief',
        author: 'coordinator',
        text: 'Audit latency',
      },
    ],
    updated_at: '2026-12-08T05:00:05Z',
    ...overrides,
  }
}

describe('preserveUnchangedSwarmData', () => {
  it('returns the exact previous reference when polled swarm payload is unchanged', () => {
    const prev = sampleSwarm()
    const next = sampleSwarm()
    expect(next).not.toBe(prev)
    expect(preserveUnchangedSwarmData(prev, next)).toBe(prev)
  })

  it('returns the new payload when member state, summary, or board changes', () => {
    const prev = sampleSwarm()
    const stateChanged = sampleSwarm({
      summary: { total: 2, working: 0, waiting: 2, stopped: 0, killed: 0 },
      members: [
        prev.members[0],
        { ...prev.members[1], state: 'waiting' },
      ],
    })
    expect(preserveUnchangedSwarmData(prev, stateChanged)).toBe(stateChanged)

    const boardChanged = sampleSwarm({
      board: [
        ...prev.board,
        { id: 'b-2', kind: 'message', author: 'worker-1', text: 'Done' },
      ],
    })
    expect(preserveUnchangedSwarmData(prev, boardChanged)).toBe(boardChanged)
  })
})
