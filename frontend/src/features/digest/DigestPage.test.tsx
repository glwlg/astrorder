import { MantineProvider } from '@mantine/core'
import { cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react'
import { MemoryRouter } from 'react-router-dom'
import { afterEach, describe, expect, it, vi } from 'vitest'
import { api } from '../../api/client'
import { DigestPage } from './DigestPage'

describe('DigestPage', () => {
  afterEach(() => {
    cleanup()
    vi.restoreAllMocks()
  })

  it('collects work materials, generates report, and saves to history', async () => {
    vi.spyOn(api, 'listDigestTemplates').mockResolvedValue({
      items: [
        {
          id: 'weekly_exec',
          name: '周报 · 汇报版',
          description: '管理层周报模板',
          audience: '管理者',
          built_in: true,
          system_prompt: '生成周报',
        },
      ],
    })
    vi.spyOn(api, 'listDigestHistory').mockResolvedValue({ items: [] })
    vi.spyOn(api, 'collectDigest').mockResolvedValue({
      from: '2026-11-23T00:00:00Z',
      to: '2026-11-25T23:59:59Z',
      generated_at: '2026-11-25T14:00:00Z',
      llm_configured: true,
      llm_model: 'deepseek-chat',
      available_projects: [{ project_key: 'astrorder', project_name: 'Astrorder' }],
      projects: [
        {
          project_key: 'astrorder',
          project_name: 'Astrorder',
          workspace: '/workspace/astrorder',
          session_count: 1,
          commit_count: 1,
          task_count: 0,
          sql_audit_count: 0,
          files_changed: 8,
          insertions: 320,
          deletions: 10,
          items: [
            {
              item_id: 'item-1',
              kind: 'session',
              project_key: 'astrorder',
              project_name: 'Astrorder',
              title: '实现星序办公套件',
              summary: '完成 Word/Excel 导出和周报工作台。',
              timestamp: '2026-11-25T12:00:00Z',
              selected: true,
            },
          ],
        },
      ],
      stats: {
        project_count: 1,
        session_count: 1,
        commit_count: 1,
        task_count: 0,
        checkpoint_count: 1,
        sql_audit_count: 0,
        files_changed: 8,
        insertions: 320,
        deletions: 10,
      },
    })
    const genSpy = vi.spyOn(api, 'generateDigest').mockResolvedValue({
      ok: true,
      mode: 'llm',
      llm_configured: true,
      model: 'deepseek-chat',
      template_id: 'weekly_exec',
      template_name: '周报 · 汇报版',
      title: '第 48 周工作周报',
      markdown: '## 本周核心成果\n\n- 上线了星序办公套件与周报工作台。',
      assembled_prompt: 'prompt',
    })
    const saveSpy = vi.spyOn(api, 'saveDigestHistory').mockResolvedValue({
      id: 'hist-1',
      title: '第 48 周工作周报',
      template_id: 'weekly_exec',
      template_name: '周报 · 汇报版',
      from: '2026-11-23',
      to: '2026-11-25',
      markdown: '## 本周核心成果\n\n- 上线了星序办公套件与周报工作台。',
      item_count: 1,
      created_at: '2026-11-25T14:00:00Z',
      updated_at: '2026-11-25T14:00:00Z',
    })

    render(
      <MemoryRouter>
        <MantineProvider>
          <DigestPage />
        </MantineProvider>
      </MemoryRouter>,
    )

    await waitFor(() => {
      expect(screen.getByText('实现星序办公套件')).toBeTruthy()
    })

    fireEvent.click(screen.getByRole('button', { name: '一键生成报告' }))
    await waitFor(() => {
      expect(genSpy).toHaveBeenCalledTimes(1)
      expect(screen.getByText('本周核心成果')).toBeTruthy()
    })

    fireEvent.click(screen.getByRole('button', { name: '保存归档' }))
    await waitFor(() => {
      expect(saveSpy).toHaveBeenCalledTimes(1)
    })
  })

  it('wires WIP and CI-filter switches into collect payload and renders git_wip + WSL/SSH indicators', async () => {
    vi.spyOn(api, 'listDigestTemplates').mockResolvedValue({
      items: [
        {
          id: 'weekly_exec',
          name: '周报 · 汇报版',
          description: '管理层周报模板',
          audience: '管理者',
          built_in: true,
          system_prompt: '生成周报',
        },
        {
          id: 'dev_daily_dual',
          name: '开发日报（详细版 + 一句话总结）',
          description: '按功能模块归类提交与未提交改动，并附一句话总结版',
          audience: '研发日同步',
          built_in: true,
          system_prompt: '生成双格式开发日报',
        },
      ],
    })
    vi.spyOn(api, 'listDigestHistory').mockResolvedValue({ items: [] })

    const collectSpy = vi.spyOn(api, 'collectDigest').mockResolvedValue({
      from: '2026-11-30T00:00:00Z',
      to: '2026-11-30T23:59:59Z',
      generated_at: '2026-11-30T14:00:00Z',
      llm_configured: true,
      llm_model: 'deepseek-chat',
      available_projects: [
        { project_key: '/home/luwei/workspace/opscore', project_name: 'OpsCore' },
        { project_key: '/srv/gateway', project_name: 'Gateway' },
      ],
      projects: [
        {
          project_key: '/home/luwei/workspace/opscore',
          project_name: 'OpsCore',
          workspace: '/home/luwei/workspace/opscore',
          connection_id: 'wsl:Ubuntu-24.04',
          remote_kind: 'wsl',
          session_count: 0,
          commit_count: 1,
          wip_count: 1,
          task_count: 0,
          sql_audit_count: 0,
          files_changed: 4,
          insertions: 82,
          deletions: 12,
          items: [
            {
              item_id: 'wip-1',
              kind: 'git_wip',
              project_key: '/home/luwei/workspace/opscore',
              project_name: 'OpsCore',
              title: '未提交改动 · main（2 个文件）',
              summary: '已修改 1 个、未跟踪 1 个 · +24 / -3 行\n涉及文件：pkg/auth.go、docs/notes.md',
              timestamp: '2026-11-30T13:40:00Z',
              meta: { remote_kind: 'wsl', connection_id: 'wsl:Ubuntu-24.04', is_remote: true },
              selected: true,
            },
            {
              item_id: 'commit-1',
              kind: 'git_commit',
              project_key: '/home/luwei/workspace/opscore',
              project_name: 'OpsCore',
              title: 'feat(auth): support OIDC login',
              summary: '提交 a1b2c3d（作者：Alice） · 2 个文件 (+58 / -9)',
              timestamp: '2026-11-30T11:20:00Z',
              meta: { remote_kind: 'wsl', connection_id: 'wsl:Ubuntu-24.04', is_remote: true },
              selected: true,
            },
          ],
        },
        {
          project_key: '/srv/gateway',
          project_name: 'Gateway',
          workspace: '/srv/gateway',
          connection_id: 'ssh-prod-1',
          remote_kind: 'ssh',
          session_count: 0,
          commit_count: 1,
          task_count: 0,
          sql_audit_count: 0,
          files_changed: 1,
          insertions: 10,
          deletions: 2,
          items: [
            {
              item_id: 'commit-ssh-1',
              kind: 'git_commit',
              project_key: '/srv/gateway',
              project_name: 'Gateway',
              title: 'fix(proxy): guard nil upstream',
              summary: '提交 d4e5f6g（作者：Bob） · 1 个文件 (+10 / -2)',
              timestamp: '2026-11-30T10:15:00Z',
              meta: { remote_kind: 'ssh', connection_id: 'ssh-prod-1', is_remote: true },
              selected: true,
            },
          ],
        },
      ],
      stats: {
        project_count: 2,
        session_count: 0,
        commit_count: 2,
        wip_count: 1,
        filtered_ci_count: 4,
        task_count: 0,
        checkpoint_count: 0,
        sql_audit_count: 0,
        files_changed: 5,
        insertions: 92,
        deletions: 14,
      },
    } as never)

    render(
      <MemoryRouter>
        <MantineProvider>
          <DigestPage />
        </MantineProvider>
      </MemoryRouter>,
    )

    await waitFor(() => {
      expect(screen.getByText('未提交改动 · main（2 个文件）')).toBeTruthy()
    })

    // Initial collect passes both flags as true
    expect(collectSpy).toHaveBeenCalledWith(
      expect.objectContaining({
        include_uncommitted: true,
        skip_ci_commits: true,
      }),
    )

    // Renders amber WIP / 未提交 badge and WSL / SSH remote source badges
    const wipBadge = screen.getByText('WIP / 未提交')
    expect(wipBadge.closest('.digest-badge-wip')).toBeTruthy()
    expect(screen.getAllByText('WSL').length).toBeGreaterThanOrEqual(1)
    expect(screen.getAllByText('SSH').length).toBeGreaterThanOrEqual(1)
    expect(screen.getByText(/含 1 个未提交 WIP 工作区/)).toBeTruthy()
    expect(screen.getByText(/已过滤 4 条 CI 自动提交/)).toBeTruthy()

    // Toggle both switches off and trigger manual re-collect
    const wipSwitch = screen.getByRole('switch', { name: '包含未提交改动 (WIP)' })
    const ciSwitch = screen.getByRole('switch', { name: '过滤 CI 自动提交' })
    expect((wipSwitch as HTMLInputElement).checked).toBe(true)
    expect((ciSwitch as HTMLInputElement).checked).toBe(true)

    fireEvent.click(wipSwitch)
    fireEvent.click(ciSwitch)
    fireEvent.click(screen.getByRole('button', { name: /采集真实素材/ }))

    await waitFor(() => {
      expect(collectSpy).toHaveBeenLastCalledWith(
        expect.objectContaining({
          include_uncommitted: false,
          skip_ci_commits: false,
        }),
      )
    })
  })

  it('surfaces dev_daily_dual template via quick shortcut and today preset', async () => {
    vi.spyOn(api, 'listDigestTemplates').mockResolvedValue({
      items: [
        {
          id: 'weekly_exec',
          name: '周报 · 汇报版',
          description: '管理层周报模板',
          audience: '管理者',
          built_in: true,
          system_prompt: '生成周报',
        },
        {
          id: 'dev_daily_dual',
          name: '开发日报（详细版 + 一句话总结）',
          description: '按功能模块归类提交与未提交改动，并附一句话总结版',
          audience: '研发日同步',
          built_in: true,
          system_prompt: '生成双格式开发日报',
        },
      ],
    })
    vi.spyOn(api, 'listDigestHistory').mockResolvedValue({ items: [] })
    vi.spyOn(api, 'collectDigest').mockResolvedValue({
      from: '2026-11-30T00:00:00Z',
      to: '2026-11-30T23:59:59Z',
      generated_at: '2026-11-30T14:00:00Z',
      llm_configured: true,
      llm_model: 'deepseek-chat',
      available_projects: [{ project_key: 'opscore', project_name: 'OpsCore' }],
      projects: [
        {
          project_key: 'opscore',
          project_name: 'OpsCore',
          workspace: '/home/luwei/workspace/opscore',
          session_count: 0,
          commit_count: 1,
          task_count: 0,
          sql_audit_count: 0,
          files_changed: 2,
          insertions: 40,
          deletions: 5,
          items: [
            {
              item_id: 'c1',
              kind: 'git_commit',
              project_key: 'opscore',
              project_name: 'OpsCore',
              title: 'feat: dual daily digest',
              summary: '提交 1234567',
              timestamp: '2026-11-30T12:00:00Z',
              selected: true,
            },
          ],
        },
      ],
      stats: {
        project_count: 1,
        session_count: 0,
        commit_count: 1,
        task_count: 0,
        checkpoint_count: 0,
        sql_audit_count: 0,
        files_changed: 2,
        insertions: 40,
        deletions: 5,
      },
    })

    const genSpy = vi.spyOn(api, 'generateDigest').mockResolvedValue({
      ok: true,
      mode: 'llm',
      llm_configured: true,
      model: 'deepseek-chat',
      template_id: 'dev_daily_dual',
      template_name: '开发日报（详细版 + 一句话总结）',
      title: '开发日报（2026-11-30）',
      markdown: '## 详细进展\n\n### OpsCore\n- 完成双格式日报。\n\n【总结版】今日完成 OpsCore 双格式开发日报功能。',
      assembled_prompt: 'prompt',
    })

    render(
      <MemoryRouter>
        <MantineProvider>
          <DigestPage />
        </MantineProvider>
      </MemoryRouter>,
    )

    const dualShortcut = await screen.findByRole('button', { name: '开发日报（详细版 + 一句话总结）' })
    expect(dualShortcut.getAttribute('aria-pressed')).toBe('false')

    // Switching to 今日 preset auto-activates dev_daily_dual
    fireEvent.click(screen.getByLabelText('今日'))
    await waitFor(() => {
      expect(dualShortcut.getAttribute('aria-pressed')).toBe('true')
    })

    // Generate using the dual daily template
    fireEvent.click(screen.getByRole('button', { name: '一键生成报告' }))
    await waitFor(() => {
      expect(genSpy).toHaveBeenCalledWith(
        expect.objectContaining({
          template_id: 'dev_daily_dual',
        }),
      )
      expect(screen.getByText(/【总结版】/)).toBeTruthy()
    })
  })
})
