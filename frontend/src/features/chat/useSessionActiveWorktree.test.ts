import { describe, expect, it } from 'vitest'
import type { GitWorktreeEntry, Message, Session } from '../../domain/types'
import {
  clearSessionResolvedPaths,
  clearSessionWorktreeOverride,
  computeWorkspaceOccupancy,
  detectActiveShadowWorktree,
  detectWorktreeFromResolvedPaths,
  extractCandidateShadowCheckoutPaths,
  getStoredWorktreeOverrides,
  reportSessionResolvedPaths,
  setSessionWorktreeOverride,
  subscribeWorktreeOverrides,
  suggestManagedWorktreeName,
} from './useSessionActiveWorktree'

function makeWorktree(path: string, branch: string, overrides: Partial<GitWorktreeEntry> = {}): GitWorktreeEntry {
  return {
    path,
    head: '3b115e3abcdef',
    branch,
    detached: false,
    bare: false,
    is_main: false,
    is_current: false,
    locked: false,
    prunable: false,
    status_loaded: false,
    dirty: false,
    changed_files: 0,
    ahead: 0,
    behind: 0,
    ...overrides,
  }
}

function makeMessage(id: string, text: string, tool: Record<string, unknown> | null = null): Message {
  return {
    id,
    session_id: 's1',
    agent_id: 'a1',
    role: 'assistant',
    kind: tool ? 'tool' : 'message',
    text,
    attachments: [],
    created_at: '2026-11-27T11:00:00Z',
    command_id: null,
    tool,
  }
}

describe('detectActiveShadowWorktree', () => {
  const mainWS = '/home/luwei/workspace/OpsCore'
  const wtMain = makeWorktree(mainWS, 'main', { is_main: true, is_current: true })
  const wtWave4 = makeWorktree('/tmp/opscore-wave4', 'feat/wave4')
  const wtWave5 = makeWorktree('/tmp/opscore-wave5', 'feat/wave5')
  const wtPrunable = makeWorktree('/tmp/opscore-gone', 'feat/gone', { prunable: true })

  it('detects linked worktree mentioned in assistant markdown text', () => {
    const messages = [
      makeMessage('m1', '回复我后我将立即在 `/tmp/opscore-wave4` 拉取最新 CI 回写提交，执行 Commit 2'),
    ]
    const found = detectActiveShadowWorktree(messages, [wtMain, wtWave4, wtPrunable], mainWS)
    expect(found?.path).toBe('/tmp/opscore-wave4')
    expect(found?.branch).toBe('feat/wave4')
  })

  it('detects linked worktree inside tool call payloads', () => {
    const messages = [
      makeMessage('m1', '', { command: 'cd /tmp/opscore-wave4 && go test ./...' }),
    ]
    const found = detectActiveShadowWorktree(messages, [wtMain, wtWave4], mainWS)
    expect(found?.path).toBe('/tmp/opscore-wave4')
  })

  it('respects path boundaries and does not confuse prefix siblings', () => {
    const messages = [
      makeMessage('m1', '我们在 /tmp/opscore-wave40 做了实验，但不在 wave4'),
    ]
    const found = detectActiveShadowWorktree(messages, [wtMain, wtWave4], mainWS)
    expect(found).toBeNull()
  })

  it('matches nested file paths inside the linked worktree', () => {
    const messages = [
      makeMessage('m1', '已写入 /tmp/opscore-wave4/backend/migrations/biz-system/003_audit.sql'),
    ]
    const found = detectActiveShadowWorktree(messages, [wtMain, wtWave4], mainWS)
    expect(found?.path).toBe('/tmp/opscore-wave4')
  })

  it('prefers the most recently mentioned registered linked worktree', () => {
    const messages = [
      makeMessage('m1', '早期在 /tmp/opscore-wave4 工作'),
      makeMessage('m2', '现在已经切到 /tmp/opscore-wave5 继续推进'),
    ]
    const found = detectActiveShadowWorktree(messages, [wtMain, wtWave4, wtWave5], mainWS)
    expect(found?.path).toBe('/tmp/opscore-wave5')
  })

  it('ignores prunable/removed worktrees and the main workspace itself', () => {
    const messages = [
      makeMessage('m1', '工作区在 /home/luwei/workspace/OpsCore 和已删除的 /tmp/opscore-gone'),
    ]
    const found = detectActiveShadowWorktree(messages, [wtMain, wtPrunable], mainWS)
    expect(found).toBeNull()
  })

  it('handles Windows backslash paths case-insensitively including JSON-escaped tool payloads', () => {
    const winMain = 'D:\\repo\\OpsCore'
    const winWt = makeWorktree('D:\\worktrees\\OpsCore-Wave4', 'feat/win-wave4')
    const messages = [
      makeMessage('m1', '已生成 d:\\worktrees\\opscore-wave4\\backend\\003.sql'),
    ]
    const found = detectActiveShadowWorktree(messages, [makeWorktree(winMain, 'main', { is_main: true }), winWt], winMain)
    expect(found?.path).toBe('D:\\worktrees\\OpsCore-Wave4')

    const toolMessages = [
      makeMessage('m2', '', { path: 'D:\\worktrees\\OpsCore-Wave4\\backend\\003.sql' }),
    ]
    const foundFromTool = detectActiveShadowWorktree(
      toolMessages,
      [makeWorktree(winMain, 'main', { is_main: true }), winWt],
      winMain,
    )
    expect(foundFromTool?.path).toBe('D:\\worktrees\\OpsCore-Wave4')
  })

  it('detects worktree/clone referenced only via file:/// markdown links (POSIX and Windows) without false positives', () => {
    const wtNodeDisplay = makeWorktree('/tmp/opscore-node-display-name', 'feat/node-display-name', { is_clone: true })
    const posixLinkMessages = [
      makeMessage(
        'm1',
        '线上库 SQL：[backend/migrations/agent-maintenance/011_node_display_name.sql](file:///tmp/opscore-node-display-name/backend/migrations/agent-maintenance/011_node_display_name.sql)',
      ),
    ]
    expect(detectActiveShadowWorktree(posixLinkMessages, [wtMain, wtNodeDisplay], mainWS)?.path).toBe(
      '/tmp/opscore-node-display-name',
    )

    // macOS /private/tmp <-> /tmp equivalence
    const macWt = makeWorktree('/private/tmp/opscore-node-display-name', 'feat/node-display-name', { is_clone: true })
    expect(detectActiveShadowWorktree(posixLinkMessages, [wtMain, macWt], mainWS)?.path).toBe(
      '/private/tmp/opscore-node-display-name',
    )

    // Windows file:///C:/... markdown link
    const winMain = 'C:\\repos\\OpsCore'
    const winClone = makeWorktree('C:\\Users\\luwei\\AppData\\Local\\Temp\\opscore-clone', 'feat/win-clone', { is_clone: true })
    const winLinkMessages = [
      makeMessage(
        'm2',
        '[011.sql](file:///C:/Users/luwei/AppData/Local/Temp/opscore-clone/backend/011.sql)',
      ),
    ]
    expect(
      detectActiveShadowWorktree(winLinkMessages, [makeWorktree(winMain, 'main', { is_main: true }), winClone], winMain)?.path,
    ).toBe('C:\\Users\\luwei\\AppData\\Local\\Temp\\opscore-clone')

    // Rejects nested prefix path and http URL
    const falsePositiveMessages = [
      makeMessage('m3', '见 /var/archive/tmp/opscore-node-display-name/a.sql 和 https://example.com/tmp/opscore-node-display-name/a.sql'),
    ]
    expect(detectActiveShadowWorktree(falsePositiveMessages, [wtMain, wtNodeDisplay], mainWS)).toBeNull()
  })

  it('scans beyond 25 messages and falls back to backend-verified resolved_paths when messages only cite relative paths', () => {
    const wtNodeDisplay = makeWorktree('/tmp/opscore-node-display-name', 'feat/node-display-name', { is_clone: true })
    const deepMessages: Message[] = [
      makeMessage('m0', '已在 /tmp/opscore-node-display-name 创建隔离目录'),
      ...Array.from({ length: 40 }, (_, i) => makeMessage(`m${i + 1}`, `执行测试步骤 ${i + 1}`)),
    ]
    expect(detectActiveShadowWorktree(deepMessages, [wtMain, wtNodeDisplay], mainWS)?.path).toBe(
      '/tmp/opscore-node-display-name',
    )

    // Relative-only messages + backend resolved_paths hint
    const relativeOnlyMessages = [
      makeMessage('r1', '执行 `backend/migrations/agent-maintenance/011_node_display_name.sql`'),
    ]
    const resolvedHints = ['/tmp/opscore-node-display-name/backend/migrations/agent-maintenance/011_node_display_name.sql']
    expect(detectWorktreeFromResolvedPaths(resolvedHints, [wtMain, wtNodeDisplay], mainWS)?.path).toBe(
      '/tmp/opscore-node-display-name',
    )
    expect(detectActiveShadowWorktree(relativeOnlyMessages, [wtMain, wtNodeDisplay], mainWS, resolvedHints)?.path).toBe(
      '/tmp/opscore-node-display-name',
    )

    // Resolved-path hint store reports idempotently and clears cleanly
    clearSessionResolvedPaths()
    reportSessionResolvedPaths('antigravity', 'sess-1', resolvedHints)
    expect(extractCandidateShadowCheckoutPaths(relativeOnlyMessages, mainWS, resolvedHints)).toEqual([
      '/tmp/opscore-node-display-name',
    ])
    clearSessionResolvedPaths('antigravity', 'sess-1')
  })
})

describe('extractCandidateShadowCheckoutPaths', () => {
  it('extracts isolated temp clone roots from file:/// markdown links and ignores temp files', () => {
    const messages = [
      makeMessage(
        'm1',
        '2. 在数据库管理工具打开并执行纯 SQL 文件：\n' +
          '   - `backend/migrations/job-scheduler/seed_migrated_cronjobs.sql`（[查看](file:///tmp/opscore-jobscheduler/backend/migrations/job-scheduler/seed_migrated_cronjobs.sql)）\n' +
          '日志位于 /tmp/debug.log 和 /tmp/.X11-unix',
      ),
    ]
    const candidates = extractCandidateShadowCheckoutPaths(messages, '/home/luwei/workspace/OpsCore')
    expect(candidates).toEqual(['/tmp/opscore-jobscheduler'])
  })

  it('extracts sibling -worktrees and nested .worktrees directories as well as Windows Temp clones', () => {
    const messages = [
      makeMessage('m1', '', { command: 'cd /home/luwei/workspace/OpsCore-worktrees/feat-sched && git status' }),
      makeMessage('m2', '已生成 file:///C:/Users/luwei/AppData/Local/Temp/opscore-clone/backend/a.sql'),
    ]
    const candidates = extractCandidateShadowCheckoutPaths(messages, '/home/luwei/workspace/OpsCore')
    expect(candidates).toContain('/home/luwei/workspace/OpsCore-worktrees/feat-sched')
    expect(candidates).toContain('C:/Users/luwei/AppData/Local/Temp/opscore-clone')
  })
})

function makeSession(id: string, overrides: Partial<Session> = {}): Session {
  return {
    id,
    agent_id: 'codex',
    title: `Session ${id}`,
    workspace: '/home/luwei/workspace/OpsCore',
    status: 'idle',
    updated_at: '2026-11-30T10:00:00Z',
    ...overrides,
  }
}

describe('computeWorkspaceOccupancy', () => {
  const nowMs = Date.parse('2026-11-30T10:20:00Z')

  it('detects conflict when >= 2 active running sessions share the same normalized main workspace', () => {
    const s1 = makeSession('s1', { status: 'running', workspace: '/home/luwei/workspace/OpsCore/' })
    const s2 = makeSession('s2', { status: 'running', workspace: '/home/luwei/workspace/OpsCore' })
    const s3 = makeSession('s3', {
      status: 'running',
      workspace: '/home/luwei/workspace/OpsCore/.worktrees/wt-3',
      worktree_root_workspace: '/home/luwei/workspace/OpsCore',
      worktree_branch: 'wt/s3',
    })

    const res = computeWorkspaceOccupancy(s1, [s1, s2, s3], { nowMs })
    expect(res.hasConflict).toBe(true)
    expect(res.sharedMainSessions.map((x) => x.session.id)).toEqual(['s1', 's2'])
    expect(res.occupyingSessions.find((x) => x.session.id === 's3')?.isIsolated).toBe(true)
  })

  it('detects conflict when another session was recently active and the workspace has uncommitted changes', () => {
    const s1 = makeSession('s1', { status: 'idle', updated_at: '2026-11-30T10:15:00Z' })
    const s2 = makeSession('s2', { status: 'idle', updated_at: '2026-11-30T10:05:00Z' })

    const clean = computeWorkspaceOccupancy(s1, [s1, s2], { nowMs, currentDirty: false })
    expect(clean.hasConflict).toBe(false)

    const dirty = computeWorkspaceOccupancy(s1, [s1, s2], { nowMs, currentDirty: true })
    expect(dirty.hasConflict).toBe(true)
    expect(dirty.sharedMainSessions).toHaveLength(2)
  })

  it('clears conflict when current session has an isolated worktree override or belongs to another connection', () => {
    const s1 = makeSession('s1', { status: 'running' })
    const s2 = makeSession('s2', { status: 'running' })
    const sRemote = makeSession('s3', { status: 'running', connection_id: 'ssh-prod' })

    const isolated = computeWorkspaceOccupancy(s1, [s1, s2], {
      nowMs,
      activeOverrides: { 'codex::s1': '/home/luwei/workspace/OpsCore/.worktrees/s1' },
    })
    expect(isolated.hasConflict).toBe(false)

    const diffConn = computeWorkspaceOccupancy(s1, [s1, sRemote], { nowMs })
    expect(diffConn.hasConflict).toBe(false)
  })

  it('suggests clean managed worktree names and notifies override subscribers', () => {
    expect(suggestManagedWorktreeName(makeSession('abc-123456', { title: 'Fix Auth Lock!' }))).toContain('fix-auth-lock')
    expect(suggestManagedWorktreeName(makeSession('abc-123456', { title: '中文会话' }))).toMatch(/^session-/)

    let events = 0
    const unsub = subscribeWorktreeOverrides(() => {
      events += 1
    })
    setSessionWorktreeOverride('codex::s99', '/repo/.worktrees/s99', { branch: 'wt/s99' })
    expect(getStoredWorktreeOverrides()['codex::s99']).toBe('/repo/.worktrees/s99')
    clearSessionWorktreeOverride('codex::s99')
    expect(getStoredWorktreeOverrides()['codex::s99']).toBeUndefined()
    expect(events).toBe(2)
    unsub()
  })
})
