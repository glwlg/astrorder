import { describe, expect, it } from 'vitest'
import {
  extractSqlRunbookSteps,
  hashSqlSnippet,
  inferSqlFileRiskHint,
  summarizeSqlSnippet,
} from './runbookExtractor'

describe('runbookExtractor', () => {
  it('extracts ordered .sql file references and fenced SQL blocks preserving appearance order', () => {
    const md = [
      '请按以下顺序完成发布：',
      '1. 执行表结构迁移：[010_add_jobs.sql](backend/migrations/010_add_jobs.sql)',
      '2. 记录迁移版本：`backend/migrations/record-applied.sql`',
      '3. 执行验收查询：',
      '```sql',
      '-- 检查最新迁移记录',
      'SELECT version, applied_at FROM schema_migrations ORDER BY applied_at DESC LIMIT 5;',
      '```',
    ].join('\n')

    const steps = extractSqlRunbookSteps(md, { workspace: '/home/luwei/workspace/OpsCore' })
    expect(steps).toHaveLength(3)

    expect(steps[0]).toMatchObject({
      order: 1,
      kind: 'file',
      label: '010_add_jobs.sql',
      sourcePath: '/home/luwei/workspace/OpsCore/backend/migrations/010_add_jobs.sql',
      runKey: 'file:/home/luwei/workspace/OpsCore/backend/migrations/010_add_jobs.sql',
      riskHint: 'destructive',
      riskEstimated: true,
    })

    expect(steps[1]).toMatchObject({
      order: 2,
      kind: 'file',
      label: 'record-applied.sql',
      sourcePath: '/home/luwei/workspace/OpsCore/backend/migrations/record-applied.sql',
      runKey: 'file:/home/luwei/workspace/OpsCore/backend/migrations/record-applied.sql',
      riskHint: 'write',
      riskEstimated: true,
    })

    const expectedSql =
      '-- 检查最新迁移记录\nSELECT version, applied_at FROM schema_migrations ORDER BY applied_at DESC LIMIT 5;'
    expect(steps[2]).toMatchObject({
      order: 3,
      kind: 'snippet',
      runKey: `snippet:${hashSqlSnippet(expectedSql)}`,
      label: 'SELECT version, applied_at FROM schema_migrations ORDER BY applied_at…',
      subtitle: '检查最新迁移记录',
      sql: expectedSql,
      riskHint: 'read_only',
      riskEstimated: false,
    })
  })

  it('deduplicates paired backtick relative paths with adjacent [查看](file:///...) isolated-clone links and repeated references', () => {
    const md = [
      '1. `backend/migrations/job-scheduler/005_seed_cronjobs.sql`（[查看](file:///tmp/opscore-wt/backend/migrations/job-scheduler/005_seed_cronjobs.sql)）',
      '2. `backend/migrations/job-scheduler/record-applied.sql`（[查看](file:///tmp/opscore-wt/backend/migrations/job-scheduler/record-applied.sql)）',
      '注意：`backend/migrations/job-scheduler/005_seed_cronjobs.sql` 已包含事务保护。',
    ].join('\n')

    const steps = extractSqlRunbookSteps(md, { workspace: '/home/luwei/workspace/OpsCore' })
    expect(steps).toHaveLength(2)
    expect(steps[0].label).toBe('005_seed_cronjobs.sql')
    expect(steps[0].sourcePath).toBe('/tmp/opscore-wt/backend/migrations/job-scheduler/005_seed_cronjobs.sql')
    expect(steps[1].label).toBe('record-applied.sql')
    expect(steps[1].sourcePath).toBe('/tmp/opscore-wt/backend/migrations/job-scheduler/record-applied.sql')
  })

  it('resolves standalone relative SQL paths via resolvedPaths worktree fallback and deduplicates location suffixes', () => {
    const md = [
      '- [010_migrate.sql](backend/migrations/010_migrate.sql#L1-L20)',
      '- [查看第 5 行](backend/migrations/010_migrate.sql:5)',
      '- `backend/migrations/verify_schema.sql`',
    ].join('\n')

    const steps = extractSqlRunbookSteps(md, {
      workspace: '/home/luwei/workspace/OpsCore',
      resolvedPaths: {
        'backend/migrations/010_migrate.sql': '/tmp/wt/backend/migrations/010_migrate.sql',
        'backend/migrations/verify_schema.sql': '/tmp/wt/backend/migrations/verify_schema.sql',
      },
    })

    expect(steps).toHaveLength(2)
    expect(steps[0].sourcePath).toBe('/tmp/wt/backend/migrations/010_migrate.sql')
    expect(steps[1].sourcePath).toBe('/tmp/wt/backend/migrations/verify_schema.sql')
    expect(steps[1].riskHint).toBe('read_only')
  })

  it('deduplicates identical SQL snippets, strips CommonMark list indentation, and ignores non-SQL fences and shell commands', () => {
    const md = [
      '不要直接运行 `psql -f backend/migrations/001_bad.sql` 或 `bash scripts/run.sh 001.sql`。',
      '参考文档：https://github.com/org/repo/blob/main/migrations/001_doc.sql',
      '```bash',
      'psql -f backend/migrations/002_shell.sql',
      '```',
      '1. 先检查当前状态：',
      '   ```postgresql',
      '   SELECT count(*)',
      '   FROM jobs;',
      '   ```',
      '2. 重复粘贴同一句（应去重）：',
      '~~~sql',
      'SELECT count(*)',
      'FROM jobs;',
      '~~~',
      '3. 再执行变更：',
      '```sql',
      "UPDATE jobs SET enabled = true WHERE id = 'job-1';",
      '```',
    ].join('\n')

    const steps = extractSqlRunbookSteps(md)
    expect(steps).toHaveLength(2)
    expect(steps[0].sql).toBe('SELECT count(*)\nFROM jobs;')
    expect(steps[0].runKey).toBe(`snippet:${hashSqlSnippet('SELECT count(*)\nFROM jobs;')}`)
    expect(steps[0].riskHint).toBe('read_only')
    expect(steps[1].sql).toBe("UPDATE jobs SET enabled = true WHERE id = 'job-1';")
    expect(steps[1].riskHint).toBe('write')
  })

  it('infers sensible file risk hints and summarizes SQL snippets cleanly', () => {
    expect(inferSqlFileRiskHint('verify_migrations.sql')).toBe('read_only')
    expect(inferSqlFileRiskHint('check_status.sql')).toBe('read_only')
    expect(inferSqlFileRiskHint('007_add_column.sql')).toBe('destructive')
    expect(inferSqlFileRiskHint('record-applied.sql')).toBe('write')

    const sum = summarizeSqlSnippet('-- step 1\nSELECT 1 AS ok;', 'abc123')
    expect(sum.label).toBe('SELECT 1 AS ok;')
    expect(sum.subtitle).toBe('step 1')
  })

  it('preserves directory subtitles and unique persistKeys when links share a bare filename across different directories', () => {
    const md = [
      '1. [01_init.sql](sql/svc-a/01_init.sql)',
      '2. [01_init.sql](sql/svc-b/01_init.sql)',
      '3. [svc-a/01_init.sql](file:///repo/alt/svc-a/01_init.sql)',
    ].join('\n')

    const steps = extractSqlRunbookSteps(md, { workspace: '/home/luwei/workspace/OpsCore' })
    expect(steps).toHaveLength(3)

    expect(steps[0].label).toBe('01_init.sql')
    expect(steps[0].subtitle).toBe('sql/svc-a')
    expect(steps[0].displayPath).toBe('sql/svc-a/01_init.sql')

    expect(steps[1].label).toBe('01_init.sql')
    expect(steps[1].subtitle).toBe('sql/svc-b')
    expect(steps[1].displayPath).toBe('sql/svc-b/01_init.sql')

    expect(steps[2].label).toBe('01_init.sql')
    expect(steps[2].sourcePath).toBe('/repo/alt/svc-a/01_init.sql')

    const uniquePersistKeys = new Set(steps.map((s) => s.persistKey))
    expect(uniquePersistKeys.size).toBe(3)
    expect(steps[0].persistKey).toBe('step:file:sql/svc-a/01_init.sql')
    expect(steps[1].persistKey).toBe('step:file:sql/svc-b/01_init.sql')
  })
})
