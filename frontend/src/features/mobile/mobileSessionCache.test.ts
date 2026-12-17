import { afterEach, describe, expect, it } from 'vitest'
import type { Message } from '../../domain/types'
import {
  clearSessionScrollStatesForTests,
  readSessionScrollState,
  readSessionSnapshot,
  saveSessionScrollState,
  saveSessionSnapshotNow,
} from './mobileSessionCache'

function makeMsg(id: string, text: string): Message {
  return {
    id,
    agent_id: 'agent-1',
    session_id: 'sess-1',
    role: 'assistant',
    kind: 'message',
    text,
    attachments: [],
    command_id: null,
    tool: null,
    created_at: '2026-12-17T08:00:00Z',
  }
}

afterEach(() => {
  localStorage.clear()
  clearSessionScrollStatesForTests()
})

describe('mobileSessionCache', () => {
  it('persists session snapshots excluding optimistic echoes and enforces 10-session LRU cap', () => {
    saveSessionSnapshotNow('agent-1', 'sess-0', [
      makeMsg('optimistic-1', 'not persisted'),
      makeMsg('m-1', 'real message 1'),
    ])
    const loaded = readSessionSnapshot('agent-1', 'sess-0')
    expect(loaded).toHaveLength(1)
    expect(loaded?.[0].id).toBe('m-1')

    // Push 11 more sessions; oldest ('sess-0') must be evicted
    for (let i = 1; i <= 11; i += 1) {
      saveSessionSnapshotNow('agent-1', `sess-${i}`, [makeMsg(`m-${i}`, `hello ${i}`)])
    }
    expect(readSessionSnapshot('agent-1', 'sess-0')).toBeNull()
    expect(readSessionSnapshot('agent-1', 'sess-1')).toBeNull()
    expect(readSessionSnapshot('agent-1', 'sess-11')?.[0].text).toBe('hello 11')
  })

  it('stores and retrieves per-session mid-transcript scroll positions', () => {
    expect(readSessionScrollState('agent-1::sess-1')).toBeNull()
    saveSessionScrollState('agent-1::sess-1', { scrollTop: 420.7, following: false })
    expect(readSessionScrollState('agent-1::sess-1')).toEqual({ scrollTop: 421, following: false })
  })
})
