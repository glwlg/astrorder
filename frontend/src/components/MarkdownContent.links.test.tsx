import { describe, expect, it, vi } from 'vitest'
import { cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react'
import { MantineProvider } from '@mantine/core'
import { afterEach } from 'vitest'
import { MarkdownContent } from './MarkdownContent'
import type { Session } from '../domain/types'
import { artifactViewerRegistry } from '../features/sidecar/registry'
import { useSidecarStore } from '../features/sidecar/sidecarStore'
import { api } from '../api/client'

const mockSession: Session = {
  id: 'session-links',
  agent_id: 'local-hermes',
  title: '测试会话',
  workspace: 'C:/workspace/test',
  status: 'idle',
  updated_at: '2026-09-10T12:00:00Z',
}

describe('MarkdownContent Links Handling', () => {
  afterEach(() => {
    cleanup()
    useSidecarStore.setState({ isOpen: false, activeTabId: '', tabs: [], activeSessionKey: null, sessionMemories: {} })
  })
  it('intercepts http artifact url and does not render raw refreshable link', () => {
    const excalidrawDisposable = artifactViewerRegistry.register({
      id: 'excalidraw-viewer',
      pluginId: 'excalidraw-viewer',
      source: 'esm',
      title: '手绘白板',
      icon: () => null,
      extensions: ['.excalidraw', '.excalidraw.json', '.excalidraw.svg'],
      component: () => null,
      capabilities: { canEdit: true },
    })
    try {
      const text = '访问 [order-flow.excalidraw](https://ao.example.com/abs/path/artifacts/order-flow.excalidraw)'
      render(
        <MantineProvider>
          <MarkdownContent value={text} session={mockSession} />
        </MantineProvider>,
      )

      const btn = screen.getByRole('button', { name: /order-flow\.excalidraw/ })
      expect(btn).toBeInTheDocument()
      expect(btn).toHaveClass('markdown-file-link')
    } finally {
      excalidrawDisposable.dispose()
    }
  })

  it('automatically detects plain text path like artifacts/order-flow.mmd', async () => {
    vi.spyOn(api, 'checkWorkspaceFiles').mockResolvedValue({ existing: ['artifacts/order-flow.mmd'] })
    const text = '文件在 artifacts/order-flow.mmd 中'
    render(
      <MantineProvider>
        <MarkdownContent value={text} session={mockSession} />
      </MantineProvider>,
    )

    const btn = await screen.findByRole('button', { name: /artifacts\/order-flow\.mmd/ })
    expect(btn).toBeInTheDocument()
    vi.restoreAllMocks()
  })

  it('links the longest existing relative path after prose, including spaces in filenames', async () => {
    vi.spyOn(api, 'checkWorkspaceFiles').mockResolvedValue({
      existing: ['output/周报_20260929.html', 'output/季度 周报.html'],
    })
    render(
      <MantineProvider>
        <MarkdownContent
          value="将 output/周报_20260929.html 处理好；再看 output/季度 周报.html"
          session={mockSession}
        />
      </MantineProvider>,
    )

    const first = await screen.findByRole('button', { name: /output\/周报_20260929\.html/ })
    expect(first.textContent).toContain('output/周报_20260929.html')
    expect(first.textContent).not.toContain('将')
    expect(screen.getByRole('button', { name: /output\/季度 周报\.html/ }).textContent)
      .toContain('output/季度 周报.html')
    expect(screen.getByText(/将/)).toBeInTheDocument()
    vi.restoreAllMocks()
  })

  it('locates executable links in the file tree instead of opening an editor', () => {
    render(
      <MantineProvider>
        <MarkdownContent value="[安装程序](dist/setup.exe)" session={mockSession} />
      </MantineProvider>,
    )

    fireEvent.click(screen.getByRole('button', { name: /安装程序/ }))
    const state = useSidecarStore.getState()
    expect(state.activeTabId).toBe(`filetree:${mockSession.id}`)
    expect(state.tabs[0].artifact?.metadata?.revealPath).toBe('C:/workspace/test/dist/setup.exe')
  })

  it('resolves backticked relative SQL path to adjacent explicit file:/// isolated-clone target on right-click copy', async () => {
    const writeTextSpy = vi.fn().mockResolvedValue(undefined)
    Object.defineProperty(navigator, 'clipboard', {
      value: { writeText: writeTextSpy },
      configurable: true,
    })
    const opsSession: Session = {
      id: 'sess-opscore',
      agent_id: 'ssh-antigravity',
      title: 'Go重构架构师',
      workspace: '/home/luwei/workspace/OpsCore',
      connection_id: 'ssh-wsl',
      status: 'idle',
      updated_at: '2026-11-30T09:00:00Z',
    }
    vi.spyOn(api, 'getWorkspaceRootFiles').mockResolvedValue({ root: opsSession.workspace!, items: [] })
    vi.spyOn(api, 'checkWorkspaceFiles').mockResolvedValue({ existing: [] })

    const md =
      '2. 在数据库管理工具打开并执行纯 SQL 文件：\n' +
      '   - `backend/migrations/job-scheduler/seed_migrated_cronjobs.sql`（[查看](file:///tmp/opscore-jobscheduler/backend/migrations/job-scheduler/seed_migrated_cronjobs.sql)）'

    render(
      <MantineProvider>
        <MarkdownContent value={md} session={opsSession} />
      </MantineProvider>,
    )

    const sqlFileBtn = screen.getByRole('button', {
      name: 'backend/migrations/job-scheduler/seed_migrated_cronjobs.sql',
    })
    fireEvent.contextMenu(sqlFileBtn)
    const copyPathItem = await screen.findByRole('menuitem', { name: '复制路径' })
    fireEvent.click(copyPathItem)

    await waitFor(() => {
      expect(writeTextSpy).toHaveBeenCalledWith(
        '/tmp/opscore-jobscheduler/backend/migrations/job-scheduler/seed_migrated_cronjobs.sql',
      )
    })
    vi.restoreAllMocks()
  })

  it('resolves standalone backticked relative path via backend resolved_paths worktree/clone fallback', async () => {
    const writeTextSpy = vi.fn().mockResolvedValue(undefined)
    Object.defineProperty(navigator, 'clipboard', {
      value: { writeText: writeTextSpy },
      configurable: true,
    })
    const opsSession: Session = {
      id: 'sess-opscore-2',
      agent_id: 'ssh-antigravity',
      title: 'Go重构架构师',
      workspace: '/home/luwei/workspace/OpsCore',
      connection_id: 'ssh-wsl',
      status: 'idle',
      updated_at: '2026-11-30T09:00:00Z',
    }
    vi.spyOn(api, 'getWorkspaceRootFiles').mockResolvedValue({ root: opsSession.workspace!, items: [] })
    vi.spyOn(api, 'checkWorkspaceFiles').mockResolvedValue({
      existing: ['backend/migrations/job-scheduler/enable_migrated_schedules_template.sql'],
      resolved_paths: {
        'backend/migrations/job-scheduler/enable_migrated_schedules_template.sql':
          '/tmp/opscore-jobscheduler/backend/migrations/job-scheduler/enable_migrated_schedules_template.sql',
      },
    })

    const md = '请执行 `backend/migrations/job-scheduler/enable_migrated_schedules_template.sql` 完成割接。'
    render(
      <MantineProvider>
        <MarkdownContent value={md} session={opsSession} />
      </MantineProvider>,
    )

    await waitFor(() => {
      expect(api.checkWorkspaceFiles).toHaveBeenCalled()
    })

    const sqlFileBtn = screen.getByRole('button', {
      name: 'backend/migrations/job-scheduler/enable_migrated_schedules_template.sql',
    })
    fireEvent.contextMenu(sqlFileBtn)
    const copyPathItem = await screen.findByRole('menuitem', { name: '复制路径' })
    fireEvent.click(copyPathItem)

    await waitFor(() => {
      expect(writeTextSpy).toHaveBeenCalledWith(
        '/tmp/opscore-jobscheduler/backend/migrations/job-scheduler/enable_migrated_schedules_template.sql',
      )
    })
    vi.restoreAllMocks()
  })
})
