import { describe, expect, it } from 'vitest'
import type { Session } from '../../domain/types'
import { resolveProjectDraftShelf } from './draftShelfScope'

const baseSession: Session = {
  id: 'sess-a',
  agent_id: 'antigravity-local',
  title: '功能迭代',
  workspace: '/home/luwei/workspace/glwlg/astrorder',
  status: 'idle',
  updated_at: '2026-12-01T08:00:00Z',
}

describe('resolveProjectDraftShelf', () => {
  it('maps sessions across different agents and git worktrees in the same project to the exact same shelf scope', () => {
    const agy = resolveProjectDraftShelf(baseSession)
    const codex = resolveProjectDraftShelf({
      ...baseSession,
      id: 'sess-b',
      agent_id: 'codex-local',
      workspace: '/home/luwei/workspace/glwlg/astrorder/',
    })
    const worktree = resolveProjectDraftShelf({
      ...baseSession,
      id: 'sess-wt',
      agent_id: 'antigravity-local',
      workspace: '/home/luwei/workspace/glwlg/astrorder-wt-feat',
      worktree_root_workspace: '/home/luwei/workspace/glwlg/astrorder',
    })

    expect(agy.isProjectScoped).toBe(true)
    expect(agy.scope).toBe('project-shelf:connection:local::ws:/home/luwei/workspace/glwlg/astrorder')
    expect(agy.label).toBe('astrorder')
    expect(codex.scope).toBe(agy.scope)
    expect(worktree.scope).toBe(agy.scope)
  })

  it('isolates remote SSH connections with identical workspace paths', () => {
    const local = resolveProjectDraftShelf(baseSession)
    const remote = resolveProjectDraftShelf({
      ...baseSession,
      connection_id: 'ssh-prod-1',
    })
    expect(remote.scope).not.toBe(local.scope)
    expect(remote.scope).toContain('connection:ssh-prod-1')
  })

  it('falls back to project_id, project_name, and finally session scope when workspace is absent', () => {
    const byPid = resolveProjectDraftShelf({
      ...baseSession,
      workspace: null,
      project_id: 'proj-ops',
      project_name: 'OpsCore',
    })
    expect(byPid.isProjectScoped).toBe(true)
    expect(byPid.scope).toBe('project-shelf:connection:local::pid:proj-ops')
    expect(byPid.label).toBe('OpsCore')

    const standalone = resolveProjectDraftShelf({
      ...baseSession,
      workspace: null,
      project_id: '__no_project__',
      project_name: null,
    })
    expect(standalone.isProjectScoped).toBe(false)
    expect(standalone.scope).toBe('antigravity-local::sess-a')
  })
})
