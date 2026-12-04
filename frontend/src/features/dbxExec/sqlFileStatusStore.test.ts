import { afterEach, beforeEach, describe, expect, it } from 'vitest'
import {
  buildSqlFileMtimeKey,
  buildSqlFileStatusEntryKey,
  collectSqlWorkspaceRoots,
  evaluateSqlFileStatus,
  MAX_PERSISTED_SQL_FILE_ENTRIES,
  resolveCanonicalSqlFileKey,
  resolveSqlFileScopeKey,
  SQL_FILE_STATUS_STORAGE_KEY,
  useSqlFileStatusStore,
} from './sqlFileStatusStore'

describe('sqlFileStatusStore', () => {
  beforeEach(() => {
    window.localStorage.clear()
    useSqlFileStatusStore.getState().resetAll()
  })

  afterEach(() => {
    window.localStorage.clear()
    useSqlFileStatusStore.getState().resetAll()
  })

  it('canonicalizes workspace paths, /tmp isolated clones, worktrees, and Windows paths to the same repo-relative key', () => {
    const workspaceRoots = ['/home/luwei/workspace/OpsCore']
    const rel = 'backend/migrations/agent-maintenance/010_relay_hardening.sql'

    // Main workspace absolute path
    expect(
      resolveCanonicalSqlFileKey({
        sourcePath: `/home/luwei/workspace/OpsCore/${rel}`,
        displayPath: rel,
        workspaceRoots,
      }),
    ).toBe(`rel:${rel}`)

    // Isolated /tmp clone path with displayPath
    expect(
      resolveCanonicalSqlFileKey({
        sourcePath: `/tmp/opscore-relay-hardening/${rel}`,
        displayPath: rel,
        workspaceRoots,
      }),
    ).toBe(`rel:${rel}`)

    // Bare /tmp clone path without displayPath (e.g. context menu)
    expect(
      resolveCanonicalSqlFileKey({
        sourcePath: `/tmp/opscore-relay-hardening/${rel}`,
        workspaceRoots,
      }),
    ).toBe(`rel:${rel}`)

    // Managed .worktrees subdirectory inside repo
    expect(
      resolveCanonicalSqlFileKey({
        sourcePath: `/home/luwei/workspace/OpsCore/.worktrees/relay-fix/${rel}`,
        workspaceRoots,
      }),
    ).toBe(`rel:${rel}`)

    // Registered shadow checkout root
    expect(
      resolveCanonicalSqlFileKey({
        sourcePath: `/var/custom-shadow/wt-1/${rel}`,
        workspaceRoots: collectSqlWorkspaceRoots(
          { workspace: '/home/luwei/workspace/OpsCore' },
          ['/var/custom-shadow/wt-1'],
        ),
      }),
    ).toBe(`rel:${rel}`)

    // Reverse lookup via resolvedPaths map
    expect(
      resolveCanonicalSqlFileKey({
        sourcePath: `/custom/clone/${rel}`,
        workspaceRoots,
        resolvedPaths: { [rel]: `/custom/clone/${rel}` },
      }),
    ).toBe(`rel:${rel}`)

    // Windows path separators & drive casing
    expect(
      resolveCanonicalSqlFileKey({
        sourcePath: 'D:\\workspace\\OpsCore\\backend\\migrations\\010_Init.sql:12',
        workspaceRoots: ['d:/workspace/opscore'],
      }),
    ).toBe('rel:backend/migrations/010_init.sql')
  })

  it('does not collide same-basename files in different subdirectories or distinct external repos', () => {
    const workspaceRoots = ['/home/luwei/workspace/OpsCore']

    const k1 = resolveCanonicalSqlFileKey({
      sourcePath: '/home/luwei/workspace/OpsCore/backend/migrations/agent-maintenance/record-applied.sql',
      workspaceRoots,
    })
    const k2 = resolveCanonicalSqlFileKey({
      sourcePath: '/home/luwei/workspace/OpsCore/backend/migrations/job-scheduler/record-applied.sql',
      workspaceRoots,
    })
    expect(k1).toBe('rel:backend/migrations/agent-maintenance/record-applied.sql')
    expect(k2).toBe('rel:backend/migrations/job-scheduler/record-applied.sql')
    expect(k1).not.toBe(k2)

    const ext1 = resolveCanonicalSqlFileKey({
      sourcePath: '/repo/alt/svc-a/01_init.sql',
      displayPath: 'svc-a/01_init.sql',
      workspaceRoots,
    })
    const ext2 = resolveCanonicalSqlFileKey({
      sourcePath: '/repo/other/svc-a/01_init.sql',
      displayPath: 'svc-a/01_init.sql',
      workspaceRoots,
    })
    expect(ext1).toBe('abs:/repo/alt/svc-a/01_init.sql')
    expect(ext2).toBe('abs:/repo/other/svc-a/01_init.sql')
    expect(ext1).not.toBe(ext2)
  })

  it('persists status to localStorage, isolates by scope and target DB, and handles corrupt storage', () => {
    const scopeA = resolveSqlFileScopeKey(null, {
      id: 's1',
      workspace: '/home/luwei/workspace/OpsCore',
    })
    const scopeB = resolveSqlFileScopeKey(null, {
      id: 's2',
      workspace: '/home/luwei/workspace/OtherRepo',
    })
    const fileKey = 'rel:backend/migrations/010_relay_hardening.sql'

    useSqlFileStatusStore.getState().setFileStatus(scopeA, 'conn-prod::ops_metadata::', fileKey, {
      status: 'succeeded',
      summaryText: '影响 0 行 · 226 ms',
      targetLabel: '线上数据库',
      targetIsProd: true,
    })

    // Persisted in localStorage
    const raw = window.localStorage.getItem(SQL_FILE_STATUS_STORAGE_KEY)
    expect(raw).toContain('010_relay_hardening.sql')
    expect(raw).toContain('succeeded')

    // Isolated across target DBs and projects
    const entries = useSqlFileStatusStore.getState().entries
    expect(entries[buildSqlFileStatusEntryKey(scopeA, 'conn-prod::ops_metadata::', fileKey)]?.status).toBe(
      'succeeded',
    )
    expect(entries[buildSqlFileStatusEntryKey(scopeA, 'conn-local::opscore_dev::', fileKey)]).toBeUndefined()
    expect(entries[buildSqlFileStatusEntryKey(scopeB, 'conn-prod::ops_metadata::', fileKey)]).toBeUndefined()

    // Reload from localStorage restores state
    useSqlFileStatusStore.setState({ entries: {} })
    useSqlFileStatusStore.getState().reloadFromStorage()
    expect(
      useSqlFileStatusStore.getState().entries[
        buildSqlFileStatusEntryKey(scopeA, 'conn-prod::ops_metadata::', fileKey)
      ]?.status,
    ).toBe('succeeded')

    // Corrupt storage falls back cleanly
    window.localStorage.setItem(SQL_FILE_STATUS_STORAGE_KEY, '{not-valid-json')
    useSqlFileStatusStore.getState().reloadFromStorage()
    expect(useSqlFileStatusStore.getState().entries).toEqual({})
  })

  it('prunes oldest persisted entries beyond MAX_PERSISTED_SQL_FILE_ENTRIES', () => {
    const scope = 'connection:local\u0000/repo'
    const store = useSqlFileStatusStore.getState()
    for (let i = 0; i < MAX_PERSISTED_SQL_FILE_ENTRIES + 5; i += 1) {
      store.setFileStatus(scope, 'target-1', `rel:sql/${i}.sql`, {
        status: 'succeeded',
        updatedAt: 1000 + i,
      })
    }
    const entries = useSqlFileStatusStore.getState().entries
    expect(Object.keys(entries)).toHaveLength(MAX_PERSISTED_SQL_FILE_ENTRIES)
    expect(entries[buildSqlFileStatusEntryKey(scope, 'target-1', 'rel:sql/0.sql')]).toBeUndefined()
    expect(
      entries[buildSqlFileStatusEntryKey(scope, 'target-1', `rel:sql/${MAX_PERSISTED_SQL_FILE_ENTRIES + 4}.sql`)]
        ?.status,
    ).toBe('succeeded')
  })

  it('matches persisted SQL file status by path + fileMtimeMs and invalidates modified or legacy stale files', () => {
    const scope = 'connection:local\u0000/home/luwei/workspace/OpsCore'
    const targetId = 'conn-prod::ops_metadata::'
    const fileKey = 'rel:backend/migrations/automation-rules/record-applied.sql'
    const t1 = 1_796_360_000_000
    const t2 = 1_796_362_500_000

    useSqlFileStatusStore.getState().setFileStatus(scope, targetId, fileKey, {
      status: 'succeeded',
      summaryText: '影响 0 行 · 136 ms',
      fileMtimeMs: t1,
      completedAt: t1 + 5000,
    })

    // Persists fileMtimeMs across localStorage reload & updates observedMtimes
    expect(useSqlFileStatusStore.getState().observedMtimes[buildSqlFileMtimeKey(scope, fileKey)]).toBe(t1)
    useSqlFileStatusStore.setState({ entries: {} })
    useSqlFileStatusStore.getState().reloadFromStorage()
    const reloaded = useSqlFileStatusStore.getState().entries[buildSqlFileStatusEntryKey(scope, targetId, fileKey)]
    expect(reloaded?.fileMtimeMs).toBe(t1)

    // Same path + same mtime => valid
    expect(evaluateSqlFileStatus(reloaded, t1)).toEqual({
      effectiveRecord: reloaded,
      isStale: false,
    })

    // Same path + newer mtime => stale (needs re-execution)
    expect(evaluateSqlFileStatus(reloaded, t2)).toEqual({
      effectiveRecord: undefined,
      isStale: true,
      previousRecord: reloaded,
    })

    // Same path + older mtime (e.g. git branch switch/revert) => also stale
    expect(evaluateSqlFileStatus(reloaded, t1 - 60_000)).toEqual({
      effectiveRecord: undefined,
      isStale: true,
      previousRecord: reloaded,
    })

    // Unknown disk mtime => preserves persisted state
    expect(evaluateSqlFileStatus(reloaded, undefined)).toEqual({
      effectiveRecord: reloaded,
      isStale: false,
    })

    // Legacy record (no fileMtimeMs): invalidated if file was modified after completedAt, preserved otherwise
    const legacyRecord = {
      ...reloaded!,
      fileMtimeMs: undefined,
      completedAt: t1 + 5000,
      updatedAt: t1 + 5000,
    }
    expect(evaluateSqlFileStatus(legacyRecord, t2)).toEqual({
      effectiveRecord: undefined,
      isStale: true,
      previousRecord: legacyRecord,
    })
    expect(evaluateSqlFileStatus(legacyRecord, t1)).toEqual({
      effectiveRecord: legacyRecord,
      isStale: false,
    })
  })
})
