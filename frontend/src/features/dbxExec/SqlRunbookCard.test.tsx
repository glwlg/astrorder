import { MantineProvider } from '@mantine/core'
import { notifications } from '@mantine/notifications'
import { cleanup, fireEvent, render, screen, waitFor, within } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { api, type DbxExecuteResult } from '../../api/client'
import { MarkdownContent } from '../../components/MarkdownContent'
import type { Session } from '../../domain/types'
import { useAstrorderStore } from '../../state/store'
import { usePluginSettingsStore } from '../plugins/pluginSettingsStore'
import * as databaseTool from '../sidecar/databaseTool'
import { DBX_PLUGIN_ID, databaseToolRegistry } from '../sidecar/databaseTool'
import { useProjectDbStore } from './projectDbStore'
import {
  extractSqlRunbookSteps,
  formatRunbookSummaryMarkdown,
} from './runbookExtractor'
import {
  resolveSqlFileScopeKey,
  SQL_FILE_STATUS_STORAGE_KEY,
  useSqlFileStatusStore,
} from './sqlFileStatusStore'

const sampleSession: Session = {
  id: 'sess-opscore-runbook',
  agent_id: 'local-agy',
  title: 'OpsCore Release Session',
  status: 'idle',
  workspace: '/home/luwei/workspace/OpsCore',
  project_id: 'opscore',
  project_name: 'OpsCore',
  source_id: 'local',
  updated_at: '2026-11-30T10:00:00Z',
}

function makeOkResult(overrides: Partial<DbxExecuteResult> = {}): DbxExecuteResult {
  return {
    ok: true,
    connection_id: 'conn-local',
    connection_name: 'pg-local',
    database: 'opscore_dev',
    is_prod: false,
    classification: {
      risk_level: 'read_only',
      statement_count: 1,
      primary_verb: 'SELECT',
      read_only_allowed: true,
    },
    results: [
      {
        index: 0,
        columns: [{ name: 'ok', data_type: 'int4' }],
        rows: [[1]],
        row_count: 1,
        elapsed_ms: 5,
      },
    ],
    total_elapsed_ms: 5,
    ...overrides,
  }
}

describe('SqlRunbookCard & Multi-SQL Sequential Pipeline', () => {
  beforeEach(() => {
    window.sessionStorage.clear()
    window.localStorage.clear()
    useSqlFileStatusStore.getState().resetAll()
    databaseToolRegistry.register({
      id: DBX_PLUGIN_ID,
      implementationName: 'DBX',
      mediaType: 'application/x-astrorder-dbx',
      openWorkbench: vi.fn(),
      openSqlFile: vi.fn(async () => {}),
      openSqlSnippet: vi.fn(),
    })
    usePluginSettingsStore.setState({
      enabledPlugins: { [DBX_PLUGIN_ID]: true },
      pluginConfigs: { [DBX_PLUGIN_ID]: { provider: 'dbx' } },
      hydrated: true,
    })
    useAstrorderStore.setState({
      projects: {
        'project:local\u0000opscore': {
          id: 'project:local\u0000opscore',
          source_id: 'local',
          project_id: 'opscore',
          project_name: 'OpsCore',
          workspace: '/home/luwei/workspace/OpsCore',
          session_count: 1,
          updated_at: '2026-11-30T10:00:00Z',
        },
      },
      agents: {},
    })
    useProjectDbStore.setState({
      hydrated: true,
      connections: [],
      loadingBindings: false,
      loadingConnections: false,
      connectionsError: '',
      sessionTargetOverride: {},
      bindings: [
        {
          project_key: 'project:local\u0000opscore',
          workspace_key: 'connection:local\u0000/home/luwei/workspace/OpsCore',
          project_label: 'OpsCore',
          targets: [
            {
              id: 'conn-local::opscore_dev::',
              connection_id: 'conn-local',
              connection_name: 'pg-local',
              db_type: 'postgresql',
              database: 'opscore_dev',
              is_prod: false,
              is_default: true,
            },
            {
              id: 'conn-prod::ops_metadata::',
              connection_id: 'conn-prod',
              connection_name: 'ops@10.20.64.38',
              db_type: 'postgresql',
              database: 'ops_metadata',
              is_prod: true,
              is_default: false,
            },
          ],
        },
      ],
    })
    vi.spyOn(api, 'getWorkspaceRootFiles').mockResolvedValue({
      root: '/home/luwei/workspace/OpsCore',
      items: [],
    })
    vi.spyOn(api, 'checkWorkspaceFiles').mockResolvedValue({ existing: [] })
  })

  afterEach(() => {
    cleanup()
    window.sessionStorage.clear()
    window.localStorage.clear()
    useSqlFileStatusStore.getState().resetAll()
    databaseToolRegistry.unregister(DBX_PLUGIN_ID)
    vi.restoreAllMocks()
  })

  it('does not render SqlRunbookCard when a message has fewer than 2 deduplicated SQL steps', () => {
    const md =
      '- `backend/migrations/010_only_one.sql`（[查看](file:///tmp/wt/backend/migrations/010_only_one.sql)）'

    render(
      <MantineProvider>
        <MarkdownContent value={md} session={sampleSession} messageId="msg-single" />
      </MantineProvider>,
    )

    expect(screen.queryByRole('region', { name: /交付执行清单/ })).not.toBeInTheDocument()
  })

  it('executes non-PROD read-only pipeline sequentially and immediately halts subsequent steps on error', async () => {
    const callOrder: string[] = []
    const execSpy = vi.spyOn(api, 'executeDbxSql').mockImplementation(async (req) => {
      callOrder.push(req.sql)
      if (req.sql.includes('step_1')) {
        return makeOkResult({ total_elapsed_ms: 4 })
      }
      if (req.sql.includes('step_2')) {
        return {
          ...makeOkResult({
            ok: false,
            error: 'relation "missing_table" does not exist',
            results: [{ index: 0, row_count: 0, elapsed_ms: 3, error: 'relation "missing_table" does not exist' }],
            total_elapsed_ms: 3,
          }),
        }
      }
      return makeOkResult({ total_elapsed_ms: 6 })
    })

    const md = [
      '依次执行 3 条核验 SQL：',
      '```sql',
      'SELECT 1 AS step_1;',
      '```',
      '```sql',
      'SELECT * FROM missing_table AS step_2;',
      '```',
      '```sql',
      'SELECT 3 AS step_3;',
      '```',
    ].join('\n')

    render(
      <MantineProvider>
        <MarkdownContent value={md} session={sampleSession} messageId="msg-stop-on-error" />
      </MantineProvider>,
    )

    const card = await screen.findByRole('region', { name: '交付执行清单 · 3 步 SQL' })
    expect(within(card).getByText('已完成 0/3')).toBeInTheDocument()

    fireEvent.click(within(card).getByRole('button', { name: '按序串行执行' }))

    await waitFor(() => {
      expect(within(card).getByText('已完成 1/3')).toBeInTheDocument()
      expect(within(card).getByText('前置步骤失败，已中止后续 1 步')).toBeInTheDocument()
    })

    expect(execSpy).toHaveBeenCalledTimes(2)
    expect(callOrder).toEqual([
      'SELECT 1 AS step_1;',
      'SELECT * FROM missing_table AS step_2;',
    ])

    const items = within(card).getAllByRole('listitem')
    expect(items[0]).toHaveAttribute('data-step-status', 'succeeded')
    expect(items[1]).toHaveAttribute('data-step-status', 'failed')
    expect(items[2]).toHaveAttribute('data-step-status', 'halted')
    expect(within(items[2]).getByText('未执行')).toBeInTheDocument()
  })

  it('gates multi-step PROD / write-DDL pipeline behind ONE batch confirmation modal listing every write/DDL step', async () => {
    useProjectDbStore
      .getState()
      .setSessionTargetOverride('local-agy::sess-opscore-runbook', 'conn-prod::ops_metadata::')

    vi.spyOn(databaseTool, 'readSqlText').mockImplementation(async (path) => {
      if (path.endsWith('010_migrate.sql')) {
        return 'ALTER TABLE jobs ADD COLUMN IF NOT EXISTS retry_limit int DEFAULT 3;'
      }
      if (path.endsWith('record-applied.sql')) {
        return "INSERT INTO schema_migrations(version) VALUES ('010');"
      }
      throw new Error(`unexpected path: ${path}`)
    })

    const executedSeq: string[] = []
    const execSpy = vi.spyOn(api, 'executeDbxSql').mockImplementation(async (req) => {
      executedSeq.push(req.source_name || req.sql)
      if (req.source_name === '010_migrate.sql') {
        return makeOkResult({
          connection_id: 'conn-prod',
          connection_name: 'ops@10.20.64.38',
          database: 'ops_metadata',
          is_prod: true,
          classification: {
            risk_level: 'destructive',
            statement_count: 1,
            primary_verb: 'ALTER',
            read_only_allowed: false,
          },
          results: [{ index: 0, row_count: 0, affected_rows: 0, elapsed_ms: 15 }],
          total_elapsed_ms: 15,
        })
      }
      if (req.source_name === 'record-applied.sql') {
        return makeOkResult({
          connection_id: 'conn-prod',
          connection_name: 'ops@10.20.64.38',
          database: 'ops_metadata',
          is_prod: true,
          classification: {
            risk_level: 'write',
            statement_count: 1,
            primary_verb: 'INSERT',
            read_only_allowed: false,
          },
          results: [{ index: 0, row_count: 0, affected_rows: 1, elapsed_ms: 7 }],
          total_elapsed_ms: 7,
        })
      }
      return makeOkResult({
        connection_id: 'conn-prod',
        connection_name: 'ops@10.20.64.38',
        database: 'ops_metadata',
        is_prod: true,
        results: [
          {
            index: 0,
            columns: [{ name: 'version' }],
            rows: [['010']],
            row_count: 1,
            elapsed_ms: 4,
          },
        ],
        total_elapsed_ms: 4,
      })
    })

    const md = [
      '请按顺序执行发布脚本：',
      '1. `backend/migrations/010_migrate.sql`（[查看](file:///tmp/wt/backend/migrations/010_migrate.sql)）',
      '2. `backend/migrations/record-applied.sql`（[查看](file:///tmp/wt/backend/migrations/record-applied.sql)）',
      '3. 验证迁移结果：',
      '```sql',
      'SELECT version FROM schema_migrations ORDER BY version DESC LIMIT 1;',
      '```',
    ].join('\n')

    render(
      <MantineProvider>
        <MarkdownContent value={md} session={sampleSession} messageId="msg-prod-batch" />
      </MantineProvider>,
    )

    const card = await screen.findByRole('region', { name: '交付执行清单 · 3 步 SQL' })
    expect(within(card).getByText('PROD')).toBeInTheDocument()

    // Trigger pipeline run: must NOT execute before batch confirmation
    fireEvent.click(within(card).getByRole('button', { name: '按序串行执行' }))

    const prodBanner = await screen.findByText(/生产环境保护：当前目标标记为 PROD/)
    expect(prodBanner).toBeInTheDocument()
    expect(screen.getByText(/本次流水线包含 2 个写入\/DDL 步骤：1\. 010_migrate\.sql、2\. record-applied\.sql/)).toBeInTheDocument()
    expect(execSpy).not.toHaveBeenCalled()

    // Cancel first -> nothing executes
    fireEvent.click(screen.getByRole('button', { name: '取消' }))
    await waitFor(() => {
      expect(screen.queryByText(/生产环境保护：当前目标标记为 PROD/)).not.toBeInTheDocument()
    })
    expect(execSpy).not.toHaveBeenCalled()

    // Re-open and confirm batch PROD execution
    fireEvent.click(within(card).getByRole('button', { name: '按序串行执行' }))
    const confirmBtn = await screen.findByRole('button', { name: '确认在 PROD 按序执行 (3 步)' })
    fireEvent.click(confirmBtn)

    await waitFor(() => {
      expect(within(card).getByText('已完成 3/3')).toBeInTheDocument()
    })

    expect(execSpy).toHaveBeenCalledTimes(3)
    expect(executedSeq).toEqual([
      '010_migrate.sql',
      'record-applied.sql',
      'SELECT version FROM schema_migrations ORDER BY version DESC LIMIT 1;',
    ])
    for (const call of execSpy.mock.calls) {
      expect(call[0]).toMatchObject({
        connection_id: 'conn-prod',
        database: 'ops_metadata',
        confirmed: true,
      })
    }
  })

  it('syncs inline single-step [执行] runs into Runbook Card, persists across remount, and dispatches summary events', async () => {
    vi.spyOn(databaseTool, 'readSqlText').mockImplementation(async (path) => {
      if (path.endsWith('001_check.sql')) return 'SELECT 1 AS first_ok;'
      if (path.endsWith('002_verify.sql')) return 'SELECT 2 AS second_ok;'
      throw new Error(`unexpected path: ${path}`)
    })
    const execSpy = vi.spyOn(api, 'executeDbxSql').mockImplementation(async (req) => {
      if (req.source_name === '001_check.sql') {
        return makeOkResult({ total_elapsed_ms: 8 })
      }
      return makeOkResult({ total_elapsed_ms: 11 })
    })

    const md = [
      '1. `backend/migrations/001_check.sql`（[查看](file:///tmp/wt/backend/migrations/001_check.sql)）',
      '2. `backend/migrations/002_verify.sql`（[查看](file:///tmp/wt/backend/migrations/002_verify.sql)）',
    ].join('\n')

    const { unmount } = render(
      <MantineProvider>
        <MarkdownContent value={md} session={sampleSession} messageId="msg-persist-1" />
      </MantineProvider>,
    )

    // Click inline [▷执行] button in Markdown body (NOT inside Runbook Card)
    fireEvent.click(screen.getByRole('button', { name: '原地执行 SQL 文件 backend/migrations/001_check.sql' }))

    const card = await screen.findByRole('region', { name: '交付执行清单 · 2 步 SQL' })
    await waitFor(() => {
      expect(within(card).getByText('已完成 1/2')).toBeInTheDocument()
    })

    const step1Checkbox = within(card).getByRole('checkbox', {
      name: '标记步骤 1 001_check.sql 为已完成',
    })
    expect(step1Checkbox).toBeChecked()

    // Confirm persisted in localStorage by canonical file path + target DB
    const stored = window.localStorage.getItem(SQL_FILE_STATUS_STORAGE_KEY)
    expect(stored).toContain('rel:backend/migrations/001_check.sql')
    expect(stored).toContain('succeeded')

    // Simulate switching sessions/tabs and returning (unmount & remount)
    unmount()
    execSpy.mockClear()

    render(
      <MantineProvider>
        <MarkdownContent value={md} session={sampleSession} messageId="msg-persist-1" />
      </MantineProvider>,
    )

    const remountedCard = await screen.findByRole('region', { name: '交付执行清单 · 2 步 SQL' })
    expect(within(remountedCard).getByText('已完成 1/2')).toBeInTheDocument()
    expect(
      within(remountedCard).getByRole('checkbox', { name: '标记步骤 1 001_check.sql 为已完成' }),
    ).toBeChecked()

    // Pipeline run after remount should ONLY run unchecked step 2!
    fireEvent.click(within(remountedCard).getByRole('button', { name: '按序串行执行' }))
    await waitFor(() => {
      expect(within(remountedCard).getByText('已完成 2/2')).toBeInTheDocument()
    })
    expect(execSpy).toHaveBeenCalledTimes(1)
    expect(execSpy).toHaveBeenCalledWith(
      expect.objectContaining({ source_name: '002_verify.sql' }),
      expect.any(AbortSignal),
    )

    // Verify summary reply event dispatch (both send-to-composer and quote-to-composer)
    const notifySpy = vi.spyOn(notifications, 'show')
    const sentEvents: Array<CustomEvent<{ agentId: string; sessionId: string; text: string }>> = []
    const quotedEvents: Array<CustomEvent<{ agentId: string; sessionId: string; text: string }>> = []
    const onSend = (e: Event) => {
      e.preventDefault()
      sentEvents.push(e as CustomEvent<{ agentId: string; sessionId: string; text: string }>)
    }
    const onQuote = (e: Event) => {
      e.preventDefault()
      quotedEvents.push(e as CustomEvent<{ agentId: string; sessionId: string; text: string }>)
    }
    window.addEventListener('astrorder:send-to-composer', onSend)
    window.addEventListener('astrorder:quote-to-composer', onQuote)

    try {
      fireEvent.click(within(remountedCard).getByRole('button', { name: '填入输入框' }))
      expect(quotedEvents).toHaveLength(1)
      expect(quotedEvents[0].detail.agentId).toBe(sampleSession.agent_id)
      expect(quotedEvents[0].detail.sessionId).toBe(sampleSession.id)
      expect(quotedEvents[0].detail.text).toContain('已完成以下 2 项 SQL 执行（目标库：`pg-local · opscore_dev`）：')
      expect(quotedEvents[0].detail.text).toContain('1. ✓ `001_check.sql`')
      expect(quotedEvents[0].detail.text).toContain('2. ✓ `002_verify.sql`')
      expect(notifySpy).not.toHaveBeenCalled()

      fireEvent.click(within(remountedCard).getByRole('button', { name: '汇总已执行结果回告会话' }))
      expect(sentEvents).toHaveLength(1)
      expect(sentEvents[0].detail.agentId).toBe(sampleSession.agent_id)
      expect(sentEvents[0].detail.sessionId).toBe(sampleSession.id)
      expect(sentEvents[0].detail.text).toContain('已完成以下 2 项 SQL 执行')
      expect(sentEvents[0].detail.text).toContain('1. ✓ `001_check.sql`')
      expect(sentEvents[0].detail.text).toContain('2. ✓ `002_verify.sql`')
      expect(notifySpy).not.toHaveBeenCalled()
    } finally {
      window.removeEventListener('astrorder:send-to-composer', onSend)
      window.removeEventListener('astrorder:quote-to-composer', onQuote)
    }

    // When no composer is mounted/available to accept the fill, surface a failure toast.
    fireEvent.click(within(remountedCard).getByRole('button', { name: '填入输入框' }))
    expect(notifySpy).toHaveBeenCalledWith(expect.objectContaining({ color: 'red' }))
  })

  it('formats partial failure summary markdown clearly including failed and halted steps', () => {
    const steps = extractSqlRunbookSteps(
      '1. [010_a.sql](migrations/010_a.sql)\n2. [011_b.sql](migrations/011_b.sql)\n3. [verify.sql](migrations/verify.sql)',
      { workspace: '/ws' },
    )
    const md = formatRunbookSummaryMarkdown({
      items: [
        {
          step: steps[0],
          status: 'succeeded',
          persisted: {
            status: 'succeeded',
            summaryText: '影响 2 行 · 14 ms',
            targetLabel: 'ops@10.20.64.38 · ops_metadata',
            targetIsProd: true,
          },
        },
        {
          step: steps[1],
          status: 'failed',
          persisted: {
            status: 'failed',
            error: 'duplicate key value violates unique constraint',
          },
        },
        {
          step: steps[2],
          status: 'halted',
          persisted: { status: 'halted', summaryText: '未执行' },
        },
      ],
    })

    expect(md).toContain('ops@10.20.64.38 · ops_metadata [PROD]')
    expect(md).toContain('已通过 1/3，失败 1')
    expect(md).toContain('1. ✓ `010_a.sql` — 影响 2 行 · 14 ms')
    expect(md).toContain('2. ✗ `011_b.sql` — 失败：duplicate key value violates unique constraint')
    expect(md).toContain('3. ⏸ `verify.sql` — 未执行（前置步骤失败已中止）')
  })

  it('supports skipping a step, expanding result details, collapsing card, and resolving shadow worktree paths', async () => {
    vi.spyOn(api, 'checkWorkspaceFiles').mockResolvedValue({
      existing: ['backend/migrations/a_check.sql', 'backend/migrations/b_skip.sql', 'backend/migrations/c_verify.sql'],
      resolved_paths: {
        'backend/migrations/a_check.sql': '/tmp/shadow-wt/backend/migrations/a_check.sql',
        'backend/migrations/b_skip.sql': '/tmp/shadow-wt/backend/migrations/b_skip.sql',
        'backend/migrations/c_verify.sql': '/tmp/shadow-wt/backend/migrations/c_verify.sql',
      },
    })
    const readSpy = vi.spyOn(databaseTool, 'readSqlText').mockImplementation(async (path) => {
      if (path.endsWith('a_check.sql')) return 'SELECT 1 AS a_col;'
      if (path.endsWith('c_verify.sql')) return 'SELECT 3 AS c_col;'
      throw new Error(`should not read skipped file: ${path}`)
    })
    const execSpy = vi.spyOn(api, 'executeDbxSql').mockImplementation(async (req) => {
      if (req.source_name === 'a_check.sql') {
        return makeOkResult({
          results: [{ index: 0, columns: [{ name: 'a_col' }], rows: [[101]], row_count: 1, elapsed_ms: 4 }],
          total_elapsed_ms: 4,
        })
      }
      return makeOkResult({
        results: [{ index: 0, columns: [{ name: 'c_col' }], rows: [[303]], row_count: 1, elapsed_ms: 6 }],
        total_elapsed_ms: 6,
      })
    })

    const md = [
      '1. `backend/migrations/a_check.sql`',
      '2. `backend/migrations/b_skip.sql`',
      '3. `backend/migrations/c_verify.sql`',
    ].join('\n')

    render(
      <MantineProvider>
        <MarkdownContent value={md} session={sampleSession} messageId="msg-skip-worktree" />
      </MantineProvider>,
    )

    await waitFor(() => {
      expect(api.checkWorkspaceFiles).toHaveBeenCalled()
    })

    const card = await screen.findByRole('region', { name: '交付执行清单 · 3 步 SQL' })

    // Skip step 2 before running pipeline
    fireEvent.click(within(card).getByRole('button', { name: '跳过步骤 2：b_skip.sql' }))
    const items = within(card).getAllByRole('listitem')
    expect(items[1]).toHaveAttribute('data-step-status', 'skipped')

    // Run pipeline -> executes step 1 and step 3 from shadow worktree paths, skips step 2
    fireEvent.click(within(card).getByRole('button', { name: '按序串行执行' }))
    await waitFor(() => {
      expect(within(card).getByText('已完成 2/3')).toBeInTheDocument()
    })
    expect(readSpy).toHaveBeenCalledWith(
      '/tmp/shadow-wt/backend/migrations/a_check.sql',
      sampleSession.id,
      sampleSession.connection_id,
    )
    expect(readSpy).toHaveBeenCalledWith(
      '/tmp/shadow-wt/backend/migrations/c_verify.sql',
      sampleSession.id,
      sampleSession.connection_id,
    )
    expect(execSpy).toHaveBeenCalledTimes(2)

    // Expand step 1 details to inspect returned result table
    fireEvent.click(within(card).getByRole('button', { name: '展开步骤 1 详情' }))
    expect(await within(card).findByText('101')).toBeInTheDocument()

    // Collapse the runbook card
    fireEvent.click(within(card).getByRole('button', { name: '收起交付执行清单' }))
    expect(within(card).queryByRole('list', { name: 'SQL 执行步骤清单' })).not.toBeInTheDocument()
  })

  it('keeps distinct status and execution for same-basename SQL links in different directories', async () => {
    vi.spyOn(databaseTool, 'readSqlText').mockImplementation(async (path) => {
      if (path.includes('svc-a')) return 'SELECT 1 AS svc_a;'
      if (path.includes('svc-b')) return 'SELECT 2 AS svc_b;'
      throw new Error(`unexpected path: ${path}`)
    })
    const execSpy = vi.spyOn(api, 'executeDbxSql').mockResolvedValue(makeOkResult({ total_elapsed_ms: 5 }))

    const md = [
      '1. [01_init.sql](sql/svc-a/01_init.sql)',
      '2. [01_init.sql](sql/svc-b/01_init.sql)',
    ].join('\n')

    render(
      <MantineProvider>
        <MarkdownContent value={md} session={sampleSession} messageId="msg-same-basename" />
      </MantineProvider>,
    )

    const card = await screen.findByRole('region', { name: '交付执行清单 · 2 步 SQL' })
    expect(within(card).getByText('sql/svc-a')).toBeInTheDocument()
    expect(within(card).getByText('sql/svc-b')).toBeInTheDocument()

    // Execute only step 1
    fireEvent.click(within(card).getByRole('button', { name: '执行步骤 1：01_init.sql' }))
    await waitFor(() => {
      expect(within(card).getByText('已完成 1/2')).toBeInTheDocument()
    })

    const items = within(card).getAllByRole('listitem')
    expect(items[0]).toHaveAttribute('data-step-status', 'succeeded')
    expect(items[1]).toHaveAttribute('data-step-status', 'pending')

    // Pipeline run must still execute step 2 (svc-b) and not skip it
    execSpy.mockClear()
    fireEvent.click(within(card).getByRole('button', { name: '按序串行执行' }))
    await waitFor(() => {
      expect(within(card).getByText('已完成 2/2')).toBeInTheDocument()
    })
    expect(execSpy).toHaveBeenCalledTimes(1)
    expect(execSpy).toHaveBeenCalledWith(
      expect.objectContaining({ sql: 'SELECT 2 AS svc_b;' }),
      expect.any(AbortSignal),
    )
  })

  it('disables header target DB selector while preparing and executing pipeline', async () => {
    let resolveRead!: (sql: string) => void
    const readDeferred = new Promise<string>((resolve) => {
      resolveRead = resolve
    })
    let resolveExec!: (res: DbxExecuteResult) => void
    const execDeferred = new Promise<DbxExecuteResult>((resolve) => {
      resolveExec = resolve
    })

    vi.spyOn(databaseTool, 'readSqlText').mockImplementation((path) => {
      if (path.endsWith('a_check.sql')) return readDeferred
      return Promise.resolve('SELECT 2 AS b;')
    })
    vi.spyOn(api, 'executeDbxSql').mockImplementation((req) => {
      if (req.sql.includes('AS a')) return execDeferred
      return Promise.resolve(makeOkResult({ total_elapsed_ms: 4 }))
    })

    const md = [
      '1. [a_check.sql](sql/a_check.sql)',
      '2. [b_check.sql](sql/b_check.sql)',
    ].join('\n')

    render(
      <MantineProvider>
        <MarkdownContent value={md} session={sampleSession} messageId="msg-target-lock" />
      </MantineProvider>,
    )

    const card = await screen.findByRole('region', { name: '交付执行清单 · 2 步 SQL' })
    const targetBtn = within(card).getByRole('button', { name: /清单目标数据库/ })
    expect(targetBtn).not.toBeDisabled()

    // Start pipeline -> enters preparingPipeline while readSqlText is pending
    fireEvent.click(within(card).getByRole('button', { name: '按序串行执行' }))
    await waitFor(() => {
      expect(targetBtn).toBeDisabled()
    })

    // Finish file preflight -> enters pipelineRunning while executeDbxSql is pending
    resolveRead('SELECT 1 AS a;')
    await waitFor(() => {
      expect(within(card).getByRole('button', { name: '停止流水线' })).toBeInTheDocument()
    })
    expect(targetBtn).toBeDisabled()

    // Complete pipeline -> target selector re-enables
    resolveExec(makeOkResult({ total_elapsed_ms: 5 }))
    await waitFor(() => {
      expect(within(card).getByText('已完成 2/2')).toBeInTheDocument()
    })
    expect(targetBtn).not.toBeDisabled()
  })

  it('shares executed SQL file status across later messages, worktree/main path variants, and inline [已执行] buttons', async () => {
    useProjectDbStore
      .getState()
      .setSessionTargetOverride('local-agy::sess-opscore-runbook', 'conn-prod::ops_metadata::')

    vi.spyOn(databaseTool, 'readSqlText').mockImplementation(async (path) => {
      if (path.endsWith('010_relay_hardening.sql')) {
        return 'ALTER TABLE agent_maintenance_tasks ADD COLUMN IF NOT EXISTS download_url text;'
      }
      if (path.endsWith('record-applied.sql')) {
        return "INSERT INTO agent_maintenance_schema_migrations(version) VALUES ('010');"
      }
      throw new Error(`unexpected path: ${path}`)
    })
    vi.spyOn(api, 'executeDbxSql').mockResolvedValue(
      makeOkResult({
        connection_id: 'conn-prod',
        connection_name: 'ops@10.20.64.38',
        database: 'ops_metadata',
        is_prod: true,
        classification: {
          risk_level: 'destructive',
          statement_count: 1,
          primary_verb: 'ALTER',
          read_only_allowed: false,
        },
        results: [{ index: 0, row_count: 0, affected_rows: 0, elapsed_ms: 226 }],
        total_elapsed_ms: 226,
      }),
    )

    // Message 1 (Day 1): references files in an isolated /tmp clone
    const msg1 = [
      '1. `backend/migrations/agent-maintenance/010_relay_hardening.sql`（[查看](file:///tmp/opscore-relay-hardening/backend/migrations/agent-maintenance/010_relay_hardening.sql)）',
      '2. `backend/migrations/agent-maintenance/record-applied.sql`（[查看](file:///tmp/opscore-relay-hardening/backend/migrations/agent-maintenance/record-applied.sql)）',
    ].join('\n')

    const { unmount } = render(
      <MantineProvider>
        <MarkdownContent value={msg1} session={sampleSession} messageId="msg-day-1" />
      </MantineProvider>,
    )

    const card1 = await screen.findByRole('region', { name: '交付执行清单 · 2 步 SQL' })
    fireEvent.click(within(card1).getByRole('button', { name: '按序串行执行' }))
    fireEvent.click(await screen.findByRole('button', { name: '确认在 PROD 按序执行 (2 步)' }))

    await waitFor(() => {
      expect(within(card1).getByText('已完成 2/2')).toBeInTheDocument()
    })
    // Inline buttons in Message 1 also flip immediately to 已执行
    const inlineBtn1 = screen.getByRole('button', {
      name: '原地执行 SQL 文件 backend/migrations/agent-maintenance/010_relay_hardening.sql',
    })
    expect(inlineBtn1).toHaveClass('is-ok')
    expect(inlineBtn1).toHaveTextContent('已执行')

    // Simulate closing/reopening the next day (sessionStorage cleared, localStorage retained)
    unmount()
    window.sessionStorage.clear()

    // Message 2 (Day 2): outputs the same SQL files resolved in main workspace
    const msg2 = [
      '1. `backend/migrations/agent-maintenance/010_relay_hardening.sql`',
      '2. `backend/migrations/agent-maintenance/record-applied.sql`',
    ].join('\n')

    render(
      <MantineProvider>
        <MarkdownContent value={msg2} session={sampleSession} messageId="msg-day-2" />
      </MantineProvider>,
    )

    const card2 = await screen.findByRole('region', { name: '交付执行清单 · 2 步 SQL' })
    expect(within(card2).getByText('已完成 2/2')).toBeInTheDocument()
    expect(within(card2).getByRole('button', { name: '全部已完成' })).toBeDisabled()
    const items2 = within(card2).getAllByRole('listitem')
    expect(items2[0]).toHaveAttribute('data-step-status', 'succeeded')
    expect(items2[1]).toHaveAttribute('data-step-status', 'succeeded')

    const inlineBtn2 = screen.getByRole('button', {
      name: '原地执行 SQL 文件 backend/migrations/agent-maintenance/010_relay_hardening.sql',
    })
    expect(inlineBtn2).toHaveClass('is-ok')
    expect(inlineBtn2).toHaveTextContent('已执行')
  })

  it('isolates SQL file execution status per target DB and syncs live across mounted cards and reset/uncheck', async () => {
    vi.spyOn(databaseTool, 'readSqlText').mockResolvedValue('SELECT 1 AS ok;')
    vi.spyOn(api, 'executeDbxSql').mockResolvedValue(makeOkResult({ total_elapsed_ms: 9 }))

    const md = [
      '1. [001_check.sql](backend/migrations/001_check.sql)',
      '2. [002_verify.sql](backend/migrations/002_verify.sql)',
    ].join('\n')

    render(
      <MantineProvider>
        <div data-testid="msg-a">
          <MarkdownContent value={md} session={sampleSession} messageId="msg-live-a" />
        </div>
        <div data-testid="msg-b">
          <MarkdownContent value={md} session={sampleSession} messageId="msg-live-b" />
        </div>
      </MantineProvider>,
    )

    const msgA = screen.getByTestId('msg-a')
    const msgB = screen.getByTestId('msg-b')
    const cardA = await within(msgA).findByRole('region', { name: '交付执行清单 · 2 步 SQL' })
    const cardB = await within(msgB).findByRole('region', { name: '交付执行清单 · 2 步 SQL' })

    // Run pipeline in Message A on DEV -> Message B updates live immediately
    fireEvent.click(within(cardA).getByRole('button', { name: '按序串行执行' }))
    await waitFor(() => {
      expect(within(cardA).getByText('已完成 2/2')).toBeInTheDocument()
      expect(within(cardB).getByText('已完成 2/2')).toBeInTheDocument()
    })
    expect(
      within(msgB).getByRole('button', { name: '原地执行 SQL 文件 001_check.sql' }),
    ).toHaveTextContent('已执行')

    // Switch active target DB to PROD -> must NOT falsely mark PROD as executed!
    useProjectDbStore
      .getState()
      .setSessionTargetOverride('local-agy::sess-opscore-runbook', 'conn-prod::ops_metadata::')

    await waitFor(() => {
      expect(within(cardA).getByText('已完成 0/2')).toBeInTheDocument()
      expect(within(cardB).getByText('已完成 0/2')).toBeInTheDocument()
    })
    const prodInlineBtn = within(msgB).getByRole('button', { name: '原地执行 SQL 文件 001_check.sql' })
    expect(prodInlineBtn).not.toHaveClass('is-ok')
    expect(prodInlineBtn).toHaveTextContent('执行')

    // Switch back to DEV -> executed status returns immediately
    useProjectDbStore
      .getState()
      .setSessionTargetOverride('local-agy::sess-opscore-runbook', 'conn-local::opscore_dev::')

    await waitFor(() => {
      expect(within(cardA).getByText('已完成 2/2')).toBeInTheDocument()
      expect(within(cardB).getByText('已完成 2/2')).toBeInTheDocument()
    })

    // Unchecking step 1 in Message B clears it in Message A and inline buttons too
    fireEvent.click(
      within(cardB).getByRole('checkbox', { name: '标记步骤 1 001_check.sql 为已完成' }),
    )
    await waitFor(() => {
      expect(within(cardA).getByText('已完成 1/2')).toBeInTheDocument()
      expect(within(cardB).getByText('已完成 1/2')).toBeInTheDocument()
    })
    expect(
      within(msgA).getByRole('button', { name: '原地执行 SQL 文件 001_check.sql' }),
    ).toHaveTextContent('执行')

    // Resetting progress in Message B clears remaining file status in Message A too
    fireEvent.click(within(cardB).getByRole('button', { name: '重置进度' }))
    await waitFor(() => {
      expect(within(cardA).getByText('已完成 0/2')).toBeInTheDocument()
      expect(within(cardB).getByText('已完成 0/2')).toBeInTheDocument()
    })
  })

  it('keeps halted state local to the aborted runbook card without polluting other messages', async () => {
    vi.spyOn(databaseTool, 'readSqlText').mockImplementation(async (path) => {
      if (path.endsWith('001_fail.sql')) return 'SELECT * FROM bad_table;'
      return 'SELECT 2 AS ok;'
    })
    vi.spyOn(api, 'executeDbxSql').mockResolvedValue(
      makeOkResult({
        ok: false,
        error: 'relation "bad_table" does not exist',
        results: [{ index: 0, row_count: 0, elapsed_ms: 4, error: 'relation "bad_table" does not exist' }],
        total_elapsed_ms: 4,
      }),
    )

    const md = [
      '1. [001_fail.sql](backend/migrations/001_fail.sql)',
      '2. [002_after.sql](backend/migrations/002_after.sql)',
    ].join('\n')

    render(
      <MantineProvider>
        <div data-testid="msg-aborted">
          <MarkdownContent value={md} session={sampleSession} messageId="msg-aborted" />
        </div>
        <div data-testid="msg-later">
          <MarkdownContent value={md} session={sampleSession} messageId="msg-later" />
        </div>
      </MantineProvider>,
    )

    const cardAborted = await within(screen.getByTestId('msg-aborted')).findByRole('region', {
      name: '交付执行清单 · 2 步 SQL',
    })
    const cardLater = await within(screen.getByTestId('msg-later')).findByRole('region', {
      name: '交付执行清单 · 2 步 SQL',
    })

    fireEvent.click(within(cardAborted).getByRole('button', { name: '按序串行执行' }))

    await waitFor(() => {
      const abortedItems = within(cardAborted).getAllByRole('listitem')
      expect(abortedItems[0]).toHaveAttribute('data-step-status', 'failed')
      expect(abortedItems[1]).toHaveAttribute('data-step-status', 'halted')
    })

    const laterItems = within(cardLater).getAllByRole('listitem')
    expect(laterItems[0]).toHaveAttribute('data-step-status', 'failed')
    expect(laterItems[1]).toHaveAttribute('data-step-status', 'pending')
  })

  it('carries single-file inline execution status into a later multi-step Runbook Card and skips re-running it', async () => {
    vi.spyOn(databaseTool, 'readSqlText').mockImplementation(async (path) => {
      if (path.endsWith('001_only.sql')) return 'SELECT 1 AS first;'
      if (path.endsWith('002_second.sql')) return 'SELECT 2 AS second;'
      throw new Error(`unexpected path: ${path}`)
    })
    const execSpy = vi.spyOn(api, 'executeDbxSql').mockResolvedValue(makeOkResult({ total_elapsed_ms: 6 }))

    const singleMd = '先执行 [001_only.sql](backend/migrations/001_only.sql)'
    const multiMd = [
      '1. [001_only.sql](backend/migrations/001_only.sql)',
      '2. [002_second.sql](backend/migrations/002_second.sql)',
    ].join('\n')

    const { rerender } = render(
      <MantineProvider>
        <MarkdownContent value={singleMd} session={sampleSession} messageId="msg-only-one" />
      </MantineProvider>,
    )

    fireEvent.click(screen.getByRole('button', { name: '原地执行 SQL 文件 001_only.sql' }))
    await waitFor(() => {
      expect(screen.getByRole('button', { name: '原地执行 SQL 文件 001_only.sql' })).toHaveTextContent(
        '已执行',
      )
    })

    execSpy.mockClear()
    rerender(
      <MantineProvider>
        <MarkdownContent value={multiMd} session={sampleSession} messageId="msg-both-later" />
      </MantineProvider>,
    )

    const card = await screen.findByRole('region', { name: '交付执行清单 · 2 步 SQL' })
    expect(within(card).getByText('已完成 1/2')).toBeInTheDocument()
    const items = within(card).getAllByRole('listitem')
    expect(items[0]).toHaveAttribute('data-step-status', 'succeeded')
    expect(items[1]).toHaveAttribute('data-step-status', 'pending')

    fireEvent.click(within(card).getByRole('button', { name: '按序串行执行' }))
    await waitFor(() => {
      expect(within(card).getByText('已完成 2/2')).toBeInTheDocument()
    })
    expect(execSpy).toHaveBeenCalledTimes(1)
    expect(execSpy).toHaveBeenCalledWith(
      expect.objectContaining({ source_name: '002_second.sql' }),
      expect.any(AbortSignal),
    )
  })

  it('invalidates prior succeeded status when a reused SQL file path (e.g. record-applied.sql) has a newer mtime and re-runs it in pipeline', async () => {
    const t1 = 1_796_360_000_000
    const t2 = 1_796_362_500_000
    const rel002 = 'backend/migrations/automation-rules/002_schedule_and_job_action.sql'
    const relRecord = 'backend/migrations/automation-rules/record-applied.sql'
    const abs002 = `${sampleSession.workspace}/${rel002}`
    const absRecord = `${sampleSession.workspace}/${relRecord}`

    // Simulate earlier execution of record-applied.sql at mtime=t1 (v1).
    const scopeKey = resolveSqlFileScopeKey(null, sampleSession)
    useSqlFileStatusStore.getState().setFileStatus(
      scopeKey,
      'conn-local::opscore_dev::',
      `rel:${relRecord}`,
      {
        status: 'succeeded',
        summaryText: '影响 0 行 · 136 ms',
        targetLabel: '本地开发库',
        targetIsProd: false,
        fileMtimeMs: t1,
        completedAt: t1 + 2000,
        sourcePath: absRecord,
      },
    )

    // Disk now has record-applied.sql updated at t2 (v2) along with new 002 migration.
    vi.spyOn(api, 'checkWorkspaceFiles').mockImplementation(async (_ws, paths) => {
      const mtimes: Record<string, number> = {}
      for (const p of paths) {
        if (p.endsWith('002_schedule_and_job_action.sql')) mtimes[p] = t2
        if (p.endsWith('record-applied.sql')) mtimes[p] = t2
      }
      return {
        existing: paths,
        mtimes,
      }
    })
    vi.spyOn(databaseTool, 'readSqlText').mockImplementation(async (path) => {
      if (path.endsWith('002_schedule_and_job_action.sql')) return 'SELECT 2 AS mig_002;'
      if (path.endsWith('record-applied.sql')) return 'SELECT 2 AS rec_002;'
      throw new Error(`unexpected path: ${path}`)
    })
    const execSpy = vi.spyOn(api, 'executeDbxSql').mockResolvedValue(makeOkResult({ total_elapsed_ms: 15 }))

    const md = [
      `1. [002_schedule_and_job_action.sql](${rel002})`,
      `2. [record-applied.sql](${relRecord})`,
    ].join('\n')

    render(
      <MantineProvider>
        <MarkdownContent value={md} session={sampleSession} messageId="msg-automation-002" />
      </MantineProvider>,
    )

    const card = await screen.findByRole('region', { name: '交付执行清单 · 2 步 SQL' })

    // Once fresh mtimes arrive, record-applied.sql (t2 !== t1) must flip back to pending + stale ("已更新"),
    // NOT stay falsely marked "已通过".
    await waitFor(() => {
      const items = within(card).getAllByRole('listitem')
      expect(items[0]).toHaveAttribute('data-step-status', 'pending')
      expect(items[1]).toHaveAttribute('data-step-status', 'pending')
      expect(items[1]).toHaveAttribute('data-step-stale', 'true')
      expect(within(items[1]).getByText('已更新')).toBeInTheDocument()
      expect(within(card).getByText('已完成 0/2')).toBeInTheDocument()
    })

    // Inline SQL link button next to record-applied.sql must also show "执行" rather than "已执行".
    expect(screen.getByRole('button', { name: '原地执行 SQL 文件 record-applied.sql' })).toHaveTextContent('执行')

    // Sequential pipeline must execute BOTH 002 and the updated record-applied.sql!
    fireEvent.click(within(card).getByRole('button', { name: '按序串行执行' }))
    await waitFor(() => {
      expect(within(card).getByText('已完成 2/2')).toBeInTheDocument()
    })
    expect(execSpy).toHaveBeenCalledTimes(2)
    expect(execSpy).toHaveBeenNthCalledWith(
      1,
      expect.objectContaining({ source_name: '002_schedule_and_job_action.sql' }),
      expect.any(AbortSignal),
    )
    expect(execSpy).toHaveBeenNthCalledWith(
      2,
      expect.objectContaining({ source_name: 'record-applied.sql' }),
      expect.any(AbortSignal),
    )

    // Persisted record for record-applied.sql now records fileMtimeMs=t2 and clears stale badge.
    const saved =
      useSqlFileStatusStore.getState().entries[
        `${scopeKey}\u0000conn-local::opscore_dev::\u0000rel:${relRecord}`
      ]
    expect(saved?.status).toBe('succeeded')
    expect(saved?.fileMtimeMs).toBe(t2)
    expect(abs002).toContain('002_schedule_and_job_action.sql')
  })

  it('invalidates legacy pre-upgrade persisted record (missing fileMtimeMs) when disk mtime is newer than completedAt', async () => {
    const tOld = 1_796_360_000_000
    const tNew = 1_796_362_500_000
    const rel002 = 'backend/migrations/automation-rules/002_legacy_check.sql'
    const relRecord = 'backend/migrations/automation-rules/record-applied.sql'

    const scopeKey = resolveSqlFileScopeKey(null, sampleSession)
    useSqlFileStatusStore.getState().setFileStatus(
      scopeKey,
      'conn-local::opscore_dev::',
      `rel:${relRecord}`,
      {
        status: 'succeeded',
        summaryText: '影响 0 行 · 136 ms',
        completedAt: tOld,
        updatedAt: tOld,
      },
    )

    vi.spyOn(api, 'checkWorkspaceFiles').mockImplementation(async (_ws, paths) => {
      const mtimes: Record<string, number> = {}
      for (const p of paths) {
        if (p.endsWith('002_legacy_check.sql')) mtimes[p] = tNew
        if (p.endsWith('record-applied.sql')) mtimes[p] = tNew
      }
      return { existing: paths, mtimes }
    })

    const md = [
      `1. [002_legacy_check.sql](${rel002})`,
      `2. [record-applied.sql](${relRecord})`,
    ].join('\n')

    render(
      <MantineProvider>
        <MarkdownContent value={md} session={sampleSession} messageId="msg-legacy-stale" />
      </MantineProvider>,
    )

    const card = await screen.findByRole('region', { name: '交付执行清单 · 2 步 SQL' })
    await waitFor(() => {
      const items = within(card).getAllByRole('listitem')
      expect(items[1]).toHaveAttribute('data-step-status', 'pending')
      expect(items[1]).toHaveAttribute('data-step-stale', 'true')
      expect(within(card).getByText('已完成 0/2')).toBeInTheDocument()
    })
  })
})
