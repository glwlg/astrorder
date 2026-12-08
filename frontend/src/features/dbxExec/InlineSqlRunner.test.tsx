import { readFileSync } from 'node:fs'
import path from 'node:path'
import { MantineProvider } from '@mantine/core'
import { notifications } from '@mantine/notifications'
import { cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { api } from '../../api/client'
import type { Session } from '../../domain/types'
import { MarkdownContent } from '../../components/MarkdownContent'
import { useAstrorderStore } from '../../state/store'
import { usePluginSettingsStore } from '../plugins/pluginSettingsStore'
import * as databaseTool from '../sidecar/databaseTool'
import { DBX_PLUGIN_ID, databaseToolRegistry } from '../sidecar/databaseTool'
import { useProjectDbStore } from './projectDbStore'
import { SqlBatchConfirmModal } from './SqlExecuteConfirmModal'
import { useSqlFileStatusStore } from './sqlFileStatusStore'

const sampleSession: Session = {
  id: 'sess-opscore-1',
  agent_id: 'local-agy',
  title: 'OpsCore Session',
  status: 'idle',
  workspace: '/home/luwei/workspace/OpsCore',
  project_id: 'opscore',
  project_name: 'OpsCore',
  source_id: 'local',
  updated_at: '2026-11-25T05:00:00Z',
}

describe('Inline SQL execution in MarkdownContent', () => {
  beforeEach(() => {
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
          updated_at: '2026-11-25T05:00:00Z',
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
  })

  afterEach(() => {
    cleanup()
    window.localStorage.clear()
    useSqlFileStatusStore.getState().resetAll()
    databaseToolRegistry.unregister(DBX_PLUGIN_ID)
    vi.restoreAllMocks()
  })

  it('executes non-PROD read-only SQL block immediately and sends result back to chat', async () => {
    const execSpy = vi.spyOn(api, 'executeDbxSql').mockResolvedValue({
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
          columns: [
            { name: 'version', data_type: 'text' },
            { name: 'checksum', data_type: 'text' },
          ],
          rows: [['007', 'sha256:40432e']],
          row_count: 1,
          elapsed_ms: 9,
        },
      ],
      total_elapsed_ms: 9,
    })

    const notifySpy = vi.spyOn(notifications, 'show')
    const sentEvents: Array<CustomEvent<{ text: string }>> = []
    const quotedEvents: Array<CustomEvent<{ text: string }>> = []
    const onSend = (e: Event) => {
      e.preventDefault()
      sentEvents.push(e as CustomEvent<{ text: string }>)
    }
    const onQuote = (e: Event) => {
      e.preventDefault()
      quotedEvents.push(e as CustomEvent<{ text: string }>)
    }
    window.addEventListener('astrorder:send-to-composer', onSend)
    window.addEventListener('astrorder:quote-to-composer', onQuote)

    try {
      const md = '```sql\nSELECT version, checksum FROM agent_maintenance_schema_migrations;\n```'
      render(
        <MantineProvider>
          <MarkdownContent value={md} session={sampleSession} />
        </MantineProvider>,
      )

      fireEvent.click(screen.getByRole('button', { name: '原地执行此 SQL' }))

      await waitFor(() => {
        expect(execSpy).toHaveBeenCalledTimes(1)
      })
      expect(execSpy).toHaveBeenCalledWith(
        expect.objectContaining({
          connection_id: 'conn-local',
          database: 'opscore_dev',
          confirmed: false,
        }),
        expect.any(AbortSignal),
      )

      expect(await screen.findByText('sha256:40432e')).toBeInTheDocument()

      fireEvent.click(screen.getByRole('button', { name: '填入输入框' }))
      expect(quotedEvents).toHaveLength(1)
      expect(quotedEvents[0].detail.text).toContain('| 007 | sha256:40432e |')
      expect(notifySpy).not.toHaveBeenCalled()

      fireEvent.click(screen.getByRole('button', { name: '发送给当前会话' }))
      expect(sentEvents).toHaveLength(1)
      expect(sentEvents[0].detail.text).toContain('SQL 执行成功')
      expect(notifySpy).not.toHaveBeenCalled()
    } finally {
      window.removeEventListener('astrorder:send-to-composer', onSend)
      window.removeEventListener('astrorder:quote-to-composer', onQuote)
    }
  })

  it('executes PROD pure read-only SQL directly without modal, but requires PROD confirmation for transactions or writes', async () => {
    useProjectDbStore.getState().setSessionTargetOverride('local-agy::sess-opscore-1', 'conn-prod::ops_metadata::')
    const execSpy = vi.spyOn(api, 'executeDbxSql').mockResolvedValue({
      ok: true,
      connection_id: 'conn-prod',
      connection_name: 'ops@10.20.64.38',
      database: 'ops_metadata',
      is_prod: true,
      classification: {
        risk_level: 'read_only',
        statement_count: 1,
        primary_verb: 'SELECT',
        read_only_allowed: true,
      },
      results: [{ index: 0, columns: [{ name: 'ok' }], rows: [[1]], row_count: 1, elapsed_ms: 5 }],
      total_elapsed_ms: 5,
    })

    const { rerender } = render(
      <MantineProvider>
        <MarkdownContent value={'```sql\nSELECT 1 AS ok;\n```'} session={sampleSession} />
      </MantineProvider>,
    )

    fireEvent.click(screen.getByRole('button', { name: '原地执行此 SQL' }))
    await waitFor(() => {
      expect(execSpy).toHaveBeenCalledWith(
        expect.objectContaining({
          connection_id: 'conn-prod',
          database: 'ops_metadata',
          confirmed: false,
        }),
        expect.any(AbortSignal),
      )
    })
    expect(screen.queryByText(/生产环境保护/)).not.toBeInTheDocument()

    execSpy.mockClear()
    rerender(
      <MantineProvider>
        <MarkdownContent value={'```sql\nBEGIN;\nUPDATE t SET a = 1 WHERE id = 1;\nCOMMIT;\n```'} session={sampleSession} />
      </MantineProvider>,
    )

    fireEvent.click(screen.getByRole('button', { name: '原地执行此 SQL' }))
    expect(execSpy).not.toHaveBeenCalled()
    expect(await screen.findByText(/生产环境保护/)).toBeInTheDocument()

    fireEvent.click(screen.getByRole('button', { name: '确认在 PROD 执行' }))
    await waitFor(() => {
      expect(execSpy).toHaveBeenCalledWith(
        expect.objectContaining({
          connection_id: 'conn-prod',
          database: 'ops_metadata',
          confirmed: true,
        }),
        expect.any(AbortSignal),
      )
    })
  })

  it('executes .sql file references inline via confirmation modal for DDL migration scripts', async () => {
    vi.spyOn(api, 'getWorkspaceRootFiles').mockResolvedValue({
      root: '/home/luwei/workspace/OpsCore',
      items: [],
    })
    vi.spyOn(api, 'checkWorkspaceFiles').mockResolvedValue({
      existing: ['backend/migrations/007_audit_updated_by.sql'],
    })
    vi.spyOn(databaseTool, 'readSqlText').mockResolvedValue(
      'ALTER TABLE agent_maintenance_nodes ADD COLUMN IF NOT EXISTS updated_by text;',
    )
    const execSpy = vi.spyOn(api, 'executeDbxSql').mockResolvedValue({
      ok: true,
      connection_id: 'conn-local',
      connection_name: 'pg-local',
      database: 'opscore_dev',
      is_prod: false,
      classification: {
        risk_level: 'destructive',
        statement_count: 1,
        primary_verb: 'ALTER',
        read_only_allowed: false,
      },
      results: [{ index: 0, row_count: 0, affected_rows: 0, elapsed_ms: 18 }],
      total_elapsed_ms: 18,
    })

    const md = '1. [007_audit_updated_by.sql](backend/migrations/007_audit_updated_by.sql)'
    render(
      <MantineProvider>
        <MarkdownContent value={md} session={sampleSession} />
      </MantineProvider>,
    )

    const runBtn = screen.getByRole('button', { name: '原地执行 SQL 文件 007_audit_updated_by.sql' })
    fireEvent.click(runBtn)

    expect(await screen.findByText(/高危 DDL/)).toBeInTheDocument()
    const preview = screen.getByRole('region', { name: 'SQL 内容预览' })
    expect(preview).toHaveTextContent(/ALTER TABLE agent_maintenance_nodes/)
    expect(preview.querySelectorAll('.tok-keyword').length).toBeGreaterThanOrEqual(4)
    expect(preview.querySelector('.tok-type')?.textContent).toBe('text')
    expect(preview.querySelectorAll('.sql-confirm-line-no')).toHaveLength(1)
    expect(execSpy).not.toHaveBeenCalled()

    fireEvent.click(screen.getByRole('button', { name: '确认执行' }))

    await waitFor(() => {
      expect(execSpy).toHaveBeenCalledWith(
        expect.objectContaining({
          source_kind: 'file',
          source_name: '007_audit_updated_by.sql',
          confirmed: true,
        }),
        expect.any(AbortSignal),
      )
    })
    expect(await screen.findByText('执行成功，影响 0 行。')).toBeInTheDocument()
  })

  it('offers inline SQL execution from the .sql file right-click context menu', async () => {
    vi.spyOn(api, 'getWorkspaceRootFiles').mockResolvedValue({
      root: '/home/luwei/workspace/OpsCore',
      items: [],
    })
    vi.spyOn(api, 'checkWorkspaceFiles').mockResolvedValue({
      existing: ['backend/migrations/check.sql'],
    })
    vi.spyOn(databaseTool, 'readSqlText').mockResolvedValue('SELECT 1 AS ready;')
    const execSpy = vi.spyOn(api, 'executeDbxSql').mockResolvedValue({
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
      results: [{ index: 0, columns: [{ name: 'ready' }], rows: [[1]], row_count: 1, elapsed_ms: 4 }],
      total_elapsed_ms: 4,
    })

    const md = '[check.sql](backend/migrations/check.sql)'
    render(
      <MantineProvider>
        <MarkdownContent value={md} session={sampleSession} />
      </MantineProvider>,
    )

    fireEvent.contextMenu(screen.getByRole('button', { name: 'check.sql' }))
    const execItem = await screen.findByRole('menuitem', { name: '原地执行 SQL' })
    fireEvent.click(execItem)

    await waitFor(() => {
      expect(execSpy).toHaveBeenCalledWith(
        expect.objectContaining({
          source_kind: 'file',
          source_name: 'check.sql',
          confirmed: false,
        }),
        expect.any(AbortSignal),
      )
    })
  })

  it('deduplicates inline SQL run button when backticked relative path is paired with [查看](file:///...) and runs the real isolated-clone path', async () => {
    vi.spyOn(api, 'getWorkspaceRootFiles').mockResolvedValue({
      root: '/home/luwei/workspace/OpsCore',
      items: [],
    })
    vi.spyOn(api, 'checkWorkspaceFiles').mockResolvedValue({ existing: [] })
    const readSpy = vi.spyOn(databaseTool, 'readSqlText').mockResolvedValue('SELECT 1 AS ok;')
    const execSpy = vi.spyOn(api, 'executeDbxSql').mockResolvedValue({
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
      results: [{ index: 0, columns: [{ name: 'ok' }], rows: [[1]], row_count: 1, elapsed_ms: 2 }],
      total_elapsed_ms: 2,
    })

    const md =
      '- `backend/migrations/job-scheduler/seed_migrated_cronjobs.sql`（[查看](file:///tmp/opscore-jobscheduler/backend/migrations/job-scheduler/seed_migrated_cronjobs.sql)）'
    render(
      <MantineProvider>
        <MarkdownContent value={md} session={sampleSession} />
      </MantineProvider>,
    )

    const runButtons = screen.getAllByRole('button', { name: /^原地执行 SQL 文件/ })
    expect(runButtons).toHaveLength(1)
    fireEvent.click(runButtons[0])

    await waitFor(() => {
      expect(readSpy).toHaveBeenCalledWith(
        '/tmp/opscore-jobscheduler/backend/migrations/job-scheduler/seed_migrated_cronjobs.sql',
        sampleSession.id,
        sampleSession.connection_id,
      )
      expect(execSpy).toHaveBeenCalledWith(
        expect.objectContaining({
          source_kind: 'file',
          source_name: 'seed_migrated_cronjobs.sql',
        }),
        expect.any(AbortSignal),
      )
    })
  })

  it('keeps large batch SQL confirmation lists uncrushed and supports expanding individual or all SQL previews', () => {
    const prodTarget = {
      id: 't-prod',
      connection_id: 'conn-prod',
      connection_name: '线上数据库',
      database: 'opscore',
      is_prod: true,
      is_default: true,
    }
    const steps = Array.from({ length: 14 }, (_, idx) => ({
      order: idx + 1,
      runKey: `step-${idx + 1}`,
      label: `${String(idx + 1).padStart(3, '0')}_indexes.sql`,
      sourceKind: 'file' as const,
      sourcePath: `backend/migrations/${String(idx + 1).padStart(3, '0')}_indexes.sql`,
      sql: `-- Wave 1 migration ${idx + 1}\nCREATE INDEX CONCURRENTLY idx_${idx + 1} ON tbl_${idx + 1} (id);\nANALYZE tbl_${idx + 1};`,
      classification: {
        risk_level: 'destructive' as const,
        statement_count: 2,
        primary_verb: 'CREATE',
        read_only_allowed: false,
        warnings: ['包含 DDL 或权限变更语句（CREATE）'],
      },
    }))

    render(
      <MantineProvider>
        <SqlBatchConfirmModal
          request={{ target: prodTarget, steps }}
          targets={[prodTarget]}
          onChangeTarget={vi.fn()}
          onCancel={vi.fn()}
          onConfirm={vi.fn()}
        />
      </MantineProvider>,
    )

    // Summary stays compact instead of repeating all 14 filenames at the top of the modal.
    expect(screen.getByText(/本次流水线包含 14 个写入\/DDL 步骤（含 #1 001_indexes\.sql/)).toBeInTheDocument()
    expect(screen.queryAllByTestId('sql-batch-step-preview')).toHaveLength(0)

    const toggleAllBtn = screen.getByRole('button', { name: '全部展开' })
    expect(toggleAllBtn).toHaveAttribute('aria-expanded', 'false')

    // Expanding step #1 shows both its warning and full SQL preview.
    const step1Btn = screen.getByRole('button', { name: /#1.*001_indexes\.sql/ })
    fireEvent.click(step1Btn)
    expect(step1Btn).toHaveAttribute('aria-expanded', 'true')
    const previews = screen.getAllByTestId('sql-batch-step-preview')
    expect(previews).toHaveLength(1)
    expect(previews[0]).toHaveTextContent(/CREATE INDEX CONCURRENTLY idx_1/)
    expect(screen.getByText('包含 DDL 或权限变更语句（CREATE）')).toBeInTheDocument()
    // Mixed state keeps "全部展开" with aria-expanded="false".
    expect(screen.getByRole('button', { name: '全部展开' })).toHaveAttribute('aria-expanded', 'false')

    // Clicking "全部展开" opens all 14 steps and flips to "全部收起" (aria-expanded="true").
    fireEvent.click(screen.getByRole('button', { name: '全部展开' }))
    expect(screen.getAllByTestId('sql-batch-step-preview')).toHaveLength(14)
    const collapseAllBtn = screen.getByRole('button', { name: '全部收起' })
    expect(collapseAllBtn).toHaveAttribute('aria-expanded', 'true')

    fireEvent.click(collapseAllBtn)
    expect(screen.queryAllByTestId('sql-batch-step-preview')).toHaveLength(0)

    // Regression guard: step cards inside the flex scroll container must never shrink below intrinsic height.
    const inlineSqlCss = readFileSync(path.resolve(process.cwd(), 'src/features/dbxExec/inlineSql.css'), 'utf8')
    expect(inlineSqlCss).toMatch(/\.sql-batch-step-item\s*\{[^}]*flex:\s*0\s+0\s+auto;/s)
  })
})
