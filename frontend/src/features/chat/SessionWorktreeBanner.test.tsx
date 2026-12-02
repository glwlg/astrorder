import { MantineProvider } from '@mantine/core'
import { notifications } from '@mantine/notifications'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { cleanup, fireEvent, render, screen, waitFor, within } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { api } from '../../api/client'
import type { GitWorktreeEntry, Session } from '../../domain/types'
import { SessionWorktreeBanner, type SessionWorktreeBannerProps } from './SessionWorktreeBanner'

const baseSession: Session = {
  id: 's-banner-1',
  agent_id: 'codex',
  title: 'OpsCore Worktree Session',
  workspace: '/home/luwei/workspace/OpsCore',
  status: 'idle',
  updated_at: '2026-11-30T10:00:00Z',
}

function makeWorktree(overrides: Partial<GitWorktreeEntry> = {}): GitWorktreeEntry {
  return {
    path: '/home/luwei/workspace/OpsCore/.worktrees/feat-sync',
    head: 'abc1234def5678',
    branch: 'wt/feat-sync',
    detached: false,
    bare: false,
    is_main: false,
    is_current: true,
    is_clone: false,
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

function renderBanner(overrides: Partial<SessionWorktreeBannerProps> = {}) {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } })
  const props: SessionWorktreeBannerProps = {
    session: baseSession,
    activeWorktree: null,
    detectedWorktree: null,
    bannerDismissed: false,
    onSwitchToWorktree: vi.fn(),
    onResetToMain: vi.fn(),
    onDismissBanner: vi.fn(),
    onRefreshWorktrees: vi.fn(),
    ...overrides,
  }
  const view = render(
    <MantineProvider env="test">
      <QueryClientProvider client={client}>
        <SessionWorktreeBanner {...props} />
      </QueryClientProvider>
    </MantineProvider>,
  )
  return { ...view, props }
}

beforeEach(() => {
  vi.stubGlobal('ResizeObserver', class {
    observe() {}
    unobserve() {}
    disconnect() {}
  })
})

afterEach(() => {
  cleanup()
  vi.restoreAllMocks()
  vi.unstubAllGlobals()
})

describe('SessionWorktreeBanner', () => {
  it('shows active Worktree / 隔离副本 badge, branch, path copy, and triggers dry-run + confirmed main sync', async () => {
    const notifySpy = vi.spyOn(notifications, 'show')
    const writeText = vi.fn().mockResolvedValue(undefined)
    Object.defineProperty(navigator, 'clipboard', {
      value: { writeText },
      configurable: true,
    })

    const fetcher = vi.fn(async (url: unknown, init?: RequestInit) => {
      const raw = String(url)
      if (raw.includes('/api/v1/git/worktrees/sync-status')) {
        return new Response(
          JSON.stringify({
            main_workspace: '/home/luwei/workspace/OpsCore',
            branch: 'master',
            remote: 'origin',
            remote_ref: 'origin/master',
            has_remote: true,
            behind_count: 2,
            ahead_count: 0,
            dirty_count: 0,
            dirty_files: [],
            current_sha: '1111111aaaaaaa',
            remote_sha: '2222222bbbbbbb',
            can_fast_forward: true,
            requires_stash: false,
            up_to_date: false,
            diverged: false,
            detached_head: false,
            incoming_files: ['backend/main.go'],
            conflict_files: [],
          }),
          { status: 200, headers: { 'Content-Type': 'application/json' } },
        )
      }
      if (raw.includes('/api/v1/git/worktrees/sync-main')) {
        const body = JSON.parse(String(init?.body || '{}')) as { dry_run?: boolean }
        if (body.dry_run) {
          return new Response(
            JSON.stringify({
              status: 'dry_run',
              synced: false,
              dry_run: true,
              main_workspace: '/home/luwei/workspace/OpsCore',
              branch: 'master',
              remote: 'origin',
              remote_ref: 'origin/master',
              before_sha: '1111111aaaaaaa',
              after_sha: '2222222bbbbbbb',
              remote_sha: '2222222bbbbbbb',
              commit_count: 2,
              behind_count: 2,
              ahead_count: 0,
              dirty_count: 0,
              dirty_files: [],
              incoming_files: ['backend/main.go', 'README.md'],
              conflict_files: [],
              can_fast_forward: true,
              requires_stash: false,
              stashed: false,
              stash_restored: false,
              message: '主工作区干净，可安全 fast-forward 2 个提交至 origin/master。',
            }),
            { status: 200, headers: { 'Content-Type': 'application/json' } },
          )
        }
        return new Response(
          JSON.stringify({
            status: 'synced',
            synced: true,
            dry_run: false,
            main_workspace: '/home/luwei/workspace/OpsCore',
            branch: 'master',
            remote: 'origin',
            remote_ref: 'origin/master',
            before_sha: '1111111aaaaaaa',
            after_sha: '2222222bbbbbbb',
            remote_sha: '2222222bbbbbbb',
            commit_count: 2,
            behind_count: 2,
            ahead_count: 0,
            dirty_count: 0,
            dirty_files: [],
            incoming_files: ['backend/main.go', 'README.md'],
            conflict_files: [],
            can_fast_forward: true,
            requires_stash: false,
            stashed: false,
            stash_restored: false,
            message: '主工作区（master）已安全快进 2 个提交至 origin/master。',
          }),
          { status: 200, headers: { 'Content-Type': 'application/json' } },
        )
      }
      return new Response('{}', { status: 404 })
    })
    vi.stubGlobal('fetch', fetcher)

    const wt = makeWorktree({ is_clone: true, path: '/tmp/opscore-clone', branch: 'feat/clone' })
    const { props } = renderBanner({ activeWorktree: wt })

    expect(screen.getByText('隔离副本')).toBeInTheDocument()
    expect(screen.getByText('/tmp/opscore-clone')).toBeInTheDocument()
    expect(screen.getByText('(feat/clone)')).toBeInTheDocument()
    expect(await screen.findByText('主工作区落后 2 提交')).toBeInTheDocument()

    // Copy path works
    fireEvent.click(screen.getByRole('button', { name: '复制路径' }))
    await waitFor(() => expect(writeText).toHaveBeenCalledWith('/tmp/opscore-clone'))

    // Open sync preview modal -> runs dry_run first
    fireEvent.click(screen.getByRole('button', { name: /同步主工作区/ }))
    const dialog = await screen.findByRole('dialog', { name: '同步主工作区' })
    expect(await within(dialog).findByText(/预检通过，可安全快进/)).toBeInTheDocument()
    expect(within(dialog).getByText('backend/main.go')).toBeInTheDocument()

    const confirmBtn = within(dialog).getByRole('button', { name: '确认同步' })
    expect(confirmBtn).toBeEnabled()
    fireEvent.click(confirmBtn)

    await waitFor(() =>
      expect(fetcher).toHaveBeenCalledWith(
        '/api/v1/git/worktrees/sync-main',
        expect.objectContaining({
          method: 'POST',
          body: expect.stringContaining('"dry_run":false'),
        }),
      ),
    )
    expect(props.onRefreshWorktrees).toHaveBeenCalled()
    expect(notifySpy).toHaveBeenCalledWith(
      expect.objectContaining({
        color: 'teal',
        title: '主工作区同步完成',
        message: expect.stringContaining('已快进 2 个提交'),
      }),
    )
  })

  it('shows behind-origin banner on main workspace and disables confirm when dry-run reports conflicting dirty files', async () => {
    vi.stubGlobal(
      'fetch',
      vi.fn(async (url: unknown) => {
        const raw = String(url)
        if (raw.includes('/api/v1/git/worktrees/sync-status')) {
          return new Response(
            JSON.stringify({
              main_workspace: '/home/luwei/workspace/OpsCore',
              branch: 'master',
              remote: 'origin',
              remote_ref: 'origin/master',
              has_remote: true,
              behind_count: 3,
              ahead_count: 0,
              dirty_count: 1,
              dirty_files: ['app.go'],
              current_sha: 'aaaaaaa1111111',
              remote_sha: 'bbbbbbb2222222',
              can_fast_forward: false,
              requires_stash: false,
              up_to_date: false,
              diverged: false,
              detached_head: false,
              incoming_files: ['app.go'],
              conflict_files: ['app.go'],
            }),
            { status: 200, headers: { 'Content-Type': 'application/json' } },
          )
        }
        return new Response(
          JSON.stringify({
            status: 'conflicted',
            synced: false,
            dry_run: true,
            main_workspace: '/home/luwei/workspace/OpsCore',
            branch: 'master',
            remote: 'origin',
            remote_ref: 'origin/master',
            before_sha: 'aaaaaaa1111111',
            after_sha: 'aaaaaaa1111111',
            remote_sha: 'bbbbbbb2222222',
            commit_count: 0,
            behind_count: 3,
            ahead_count: 0,
            dirty_count: 1,
            dirty_files: ['app.go'],
            incoming_files: ['app.go'],
            conflict_files: ['app.go'],
            can_fast_forward: false,
            requires_stash: false,
            stashed: false,
            stash_restored: false,
            message: '主工作区有 1 个未提交文件与远程更新（HEAD..origin/master）冲突（app.go）',
          }),
          { status: 200, headers: { 'Content-Type': 'application/json' } },
        )
      }),
    )

    const createCmdSpy = vi.spyOn(api, 'createCommand').mockResolvedValue({
      id: 'cmd-ai-sync',
      agent_id: 'local-codex',
      session_id: 'sess-1',
      action: 'send',
      state: 'accepted',
      text: '',
      attachments: [],
      created_at: '2026-12-02T07:00:00Z',
      error: null,
      target_id: null,
    })

    renderBanner()
    expect(await screen.findByText('主工作区落后')).toBeInTheDocument()
    expect(screen.getByText('存在 1 个冲突文件')).toBeInTheDocument()
    fireEvent.click(screen.getByRole('button', { name: /让 AI 更新解冲突/ }))

    const dialog = await screen.findByRole('dialog', { name: '同步主工作区' })
    expect(await within(dialog).findByText('检测到 1 个未提交文件与远端重叠')).toBeInTheDocument()
    expect(within(dialog).getAllByText('app.go').length).toBeGreaterThan(0)
    expect(within(dialog).queryByRole('button', { name: '确认同步' })).not.toBeInTheDocument()

    // One-click delegate to AI sends structured conflict-resolution prompt
    const aiBtn = within(dialog).getByRole('button', { name: '让 AI 更新并解冲突' })
    expect(aiBtn).toBeEnabled()
    fireEvent.click(aiBtn)
    await waitFor(() =>
      expect(createCmdSpy).toHaveBeenCalledWith(
        expect.objectContaining({
          action: 'send',
          text: expect.stringContaining('app.go'),
        }),
      ),
    )
    expect(createCmdSpy.mock.calls[0][0].text).toContain('严禁直接 git reset --hard')
  })

  it('shows queue label when session is busy and fills composer via quote-to-composer event', async () => {
    vi.stubGlobal(
      'fetch',
      vi.fn(async (url: unknown) => {
        const raw = String(url)
        if (raw.includes('/api/v1/git/worktrees/sync-status')) {
          return new Response(
            JSON.stringify({
              main_workspace: '/home/luwei/workspace/OpsCore',
              branch: 'master',
              remote: 'origin',
              remote_ref: 'origin/master',
              has_remote: true,
              behind_count: 2,
              ahead_count: 0,
              dirty_count: 2,
              dirty_files: ['a.go', 'b.go'],
              current_sha: 'aaaaaaa1111111',
              remote_sha: 'bbbbbbb2222222',
              can_fast_forward: false,
              requires_stash: false,
              up_to_date: false,
              diverged: false,
              detached_head: false,
              incoming_files: ['a.go'],
              conflict_files: ['a.go'],
            }),
            { status: 200, headers: { 'Content-Type': 'application/json' } },
          )
        }
        return new Response(
          JSON.stringify({
            status: 'conflicted',
            synced: false,
            dry_run: true,
            main_workspace: '/home/luwei/workspace/OpsCore',
            branch: 'master',
            remote: 'origin',
            remote_ref: 'origin/master',
            before_sha: 'aaaaaaa1111111',
            after_sha: 'aaaaaaa1111111',
            remote_sha: 'bbbbbbb2222222',
            commit_count: 0,
            behind_count: 2,
            ahead_count: 0,
            dirty_count: 2,
            dirty_files: ['a.go', 'b.go'],
            incoming_files: ['a.go'],
            conflict_files: ['a.go'],
            can_fast_forward: false,
            requires_stash: false,
            stashed: false,
            stash_restored: false,
            message: 'conflict',
          }),
          { status: 200, headers: { 'Content-Type': 'application/json' } },
        )
      }),
    )

    const quoted: Array<{ agentId?: string; sessionId?: string; text?: string }> = []
    const onQuote = (e: Event) => {
      quoted.push((e as CustomEvent<{ agentId?: string; sessionId?: string; text?: string }>).detail)
    }
    window.addEventListener('astrorder:quote-to-composer', onQuote)
    try {
      renderBanner({ session: { ...baseSession, status: 'running' } })
      fireEvent.click(await screen.findByRole('button', { name: /让 AI 更新解冲突/ }))
      const dialog = await screen.findByRole('dialog', { name: '同步主工作区' })
      expect(await within(dialog).findByRole('button', { name: '排队让 AI 解冲突' })).toBeEnabled()

      fireEvent.click(within(dialog).getByRole('button', { name: '填入输入框' }))
      await waitFor(() => expect(quoted).toHaveLength(1))
      expect(quoted[0]).toEqual(
        expect.objectContaining({
          agentId: baseSession.agent_id,
          sessionId: baseSession.id,
          text: expect.stringContaining('a.go'),
        }),
      )
    } finally {
      window.removeEventListener('astrorder:quote-to-composer', onQuote)
    }
  })

  it('supports preserve_dirty toggle for non-overlapping dirty files during sync', async () => {
    const notifySpy = vi.spyOn(notifications, 'show')
    const fetcher = vi.fn(async (url: unknown, init?: RequestInit) => {
      const raw = String(url)
      if (raw.includes('/api/v1/git/worktrees/sync-status')) {
        return new Response(
          JSON.stringify({
            main_workspace: '/home/luwei/workspace/OpsCore',
            branch: 'master',
            remote: 'origin',
            remote_ref: 'origin/master',
            has_remote: true,
            behind_count: 1,
            ahead_count: 0,
            dirty_count: 1,
            dirty_files: ['local-draft.md'],
            current_sha: '1111111',
            remote_sha: '2222222',
            can_fast_forward: true,
            requires_stash: true,
            up_to_date: false,
            diverged: false,
            detached_head: false,
            incoming_files: ['server.go'],
            conflict_files: [],
          }),
          { status: 200, headers: { 'Content-Type': 'application/json' } },
        )
      }
      const body = JSON.parse(String(init?.body || '{}')) as { dry_run?: boolean; preserve_dirty?: boolean }
      if (body.dry_run) {
        return new Response(
          JSON.stringify({
            status: 'dry_run',
            synced: false,
            dry_run: true,
            main_workspace: '/home/luwei/workspace/OpsCore',
            branch: 'master',
            remote: 'origin',
            remote_ref: 'origin/master',
            before_sha: '1111111',
            after_sha: '2222222',
            remote_sha: '2222222',
            commit_count: 1,
            behind_count: 1,
            ahead_count: 0,
            dirty_count: 1,
            dirty_files: ['local-draft.md'],
            incoming_files: ['server.go'],
            conflict_files: [],
            can_fast_forward: true,
            requires_stash: true,
            stashed: false,
            stash_restored: false,
            message: '主工作区有 1 个未提交改动，无文件重叠。',
          }),
          { status: 200, headers: { 'Content-Type': 'application/json' } },
        )
      }
      return new Response(
        JSON.stringify({
          status: 'synced',
          synced: true,
          dry_run: false,
          main_workspace: '/home/luwei/workspace/OpsCore',
          branch: 'master',
          remote: 'origin',
          remote_ref: 'origin/master',
          before_sha: '1111111',
          after_sha: '2222222',
          remote_sha: '2222222',
          commit_count: 1,
          behind_count: 1,
          ahead_count: 0,
          dirty_count: 1,
          dirty_files: ['local-draft.md'],
          incoming_files: ['server.go'],
          conflict_files: [],
          can_fast_forward: true,
          requires_stash: true,
          stashed: true,
          stash_restored: true,
          message: 'ok',
        }),
        { status: 200, headers: { 'Content-Type': 'application/json' } },
      )
    })
    vi.stubGlobal('fetch', fetcher)

    renderBanner({ activeWorktree: makeWorktree() })
    fireEvent.click(screen.getByRole('button', { name: /同步主工作区/ }))
    const dialog = await screen.findByRole('dialog', { name: '同步主工作区' })
    const preserveSwitch = await within(dialog).findByRole('switch', { name: /保留未提交改动/ })
    expect(preserveSwitch).toBeChecked()

    // Turning off preserve_dirty disables confirm button so local changes cannot be touched
    fireEvent.click(preserveSwitch)
    expect(within(dialog).getByRole('button', { name: '确认同步' })).toBeDisabled()

    // Turning back on re-enables confirm and submits preserve_dirty: true
    fireEvent.click(preserveSwitch)
    fireEvent.click(within(dialog).getByRole('button', { name: '确认同步' }))
    await waitFor(() =>
      expect(fetcher).toHaveBeenCalledWith(
        '/api/v1/git/worktrees/sync-main',
        expect.objectContaining({
          method: 'POST',
          body: expect.stringContaining('"preserve_dirty":true'),
        }),
      ),
    )
    expect(notifySpy).toHaveBeenCalledWith(
      expect.objectContaining({
        color: 'teal',
        message: expect.stringContaining('并已恢复本地未提交改动'),
      }),
    )
  })

  it('switches to detected shadow worktree or dismisses detection prompt', async () => {
    vi.stubGlobal(
      'fetch',
      vi.fn(async () =>
        new Response(
          JSON.stringify({
            main_workspace: '/home/luwei/workspace/OpsCore',
            branch: 'master',
            remote: 'origin',
            remote_ref: 'origin/master',
            has_remote: true,
            behind_count: 0,
            ahead_count: 0,
            dirty_count: 0,
            dirty_files: [],
            current_sha: '1111111',
            remote_sha: '1111111',
            can_fast_forward: false,
            requires_stash: false,
            up_to_date: true,
            diverged: false,
            detached_head: false,
            incoming_files: [],
            conflict_files: [],
          }),
          { status: 200, headers: { 'Content-Type': 'application/json' } },
        ),
      ),
    )

    const detected = makeWorktree({ path: '/home/luwei/workspace/OpsCore/.worktrees/wt-detect', branch: 'wt/detect' })
    const { props } = renderBanner({ detectedWorktree: detected })

    expect(screen.getByText('Worktree')).toBeInTheDocument()
    expect(screen.getByText('/home/luwei/workspace/OpsCore/.worktrees/wt-detect')).toBeInTheDocument()
    fireEvent.click(screen.getByRole('button', { name: /切换至此 Worktree 视图/ }))
    expect(props.onSwitchToWorktree).toHaveBeenCalledWith('/home/luwei/workspace/OpsCore/.worktrees/wt-detect')

    fireEvent.click(screen.getByRole('button', { name: '暂时忽略 Worktree 切换提示' }))
    expect(props.onDismissBanner).toHaveBeenCalled()
  })

  it('prioritizes workspace/worktree identification over main-behind banner while detecting, when detected, when dismissed, and for native is_worktree sessions', async () => {
    vi.stubGlobal(
      'fetch',
      vi.fn(async () =>
        new Response(
          JSON.stringify({
            main_workspace: '/home/luwei/workspace/OpsCore',
            branch: 'master',
            remote: 'origin',
            remote_ref: 'origin/master',
            has_remote: true,
            behind_count: 6,
            ahead_count: 0,
            dirty_count: 399,
            dirty_files: ['a.go'],
            current_sha: '1111111',
            remote_sha: '2222222',
            can_fast_forward: false,
            requires_stash: false,
            up_to_date: false,
            diverged: false,
            detached_head: false,
            incoming_files: ['a.go'],
            conflict_files: ['a.go'],
          }),
          { status: 200, headers: { 'Content-Type': 'application/json' } },
        ),
      ),
    )

    // 1. While worktree detection is still settling, do not prematurely render 主工作区落后
    const first = renderBanner({ worktreeDetecting: true })
    await new Promise((resolve) => setTimeout(resolve, 25))
    expect(screen.queryByText('主工作区落后')).not.toBeInTheDocument()
    first.unmount()

    // 2. When a shadow clone/worktree is detected, show the worktree banner even if main is behind with conflicts
    const detectedClone = makeWorktree({
      path: '/tmp/opscore-node-display-name',
      branch: 'feat/node-display-name',
      is_clone: true,
    })
    const second = renderBanner({ detectedWorktree: detectedClone })
    expect(screen.getByText('隔离副本')).toBeInTheDocument()
    expect(screen.getByText('/tmp/opscore-node-display-name')).toBeInTheDocument()
    expect(await screen.findByText('主工作区落后 6 提交')).toBeInTheDocument()
    expect(screen.queryByText('存在 1 个冲突文件')).not.toBeInTheDocument()
    second.unmount()

    // 3. Even if the detected worktree prompt was dismissed, do not regress into the main-behind banner
    const third = renderBanner({ detectedWorktree: detectedClone, bannerDismissed: true })
    await new Promise((resolve) => setTimeout(resolve, 25))
    expect(screen.queryByText('主工作区落后')).not.toBeInTheDocument()
    third.unmount()

    // 4. When session.workspace itself is a linked worktree discovered via git worktree metadata (currentWorktree)
    const currentWt = makeWorktree({
      path: '/tmp/opscore-node-display-name',
      branch: 'feat/node-display-name',
      is_clone: false,
    })
    renderBanner({
      session: { ...baseSession, workspace: '/tmp/opscore-node-display-name' },
      currentWorktree: currentWt,
      resolvedMainWorkspace: '/home/luwei/workspace/OpsCore',
    })
    expect(screen.getByText('Worktree')).toBeInTheDocument()
    expect(screen.getByText('/tmp/opscore-node-display-name')).toBeInTheDocument()
    expect(await screen.findByText('主工作区落后 6 提交')).toBeInTheDocument()
    expect(screen.queryByText('主工作区落后')).not.toBeInTheDocument()
  })
})
