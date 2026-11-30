import { MantineProvider } from '@mantine/core'
import { act, render } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import type { Session } from '../../packages/astrorder-plugin-sdk/index.d.ts'
import { DbxViewer } from '../../plugins/official/dbx-viewer/src/DbxViewer'
import {
  buildGitLabProjectKey,
  notifyGitPushForProject,
  resetGitLabCoordinatorForTest,
  setGitLabDefaultApi,
  textContainsGitPush,
  useGitLabPipelines,
} from '../../plugins/official/gitlab-ci-viewer/src/useGitLabCI'
import type {
  GitLabApiClient,
  GitLabPipelinesResponse,
} from '../../plugins/official/gitlab-ci-viewer/src/api'

function makeSession(id: string, workspace = '/home/luwei/workspace/demo', connectionId = 'ssh-1'): Session {
  return {
    id,
    agent_id: 'agent-1',
    title: id,
    workspace,
    connection_id: connectionId,
    status: 'idle',
    updated_at: '2026-11-30T12:00:00Z',
  }
}

function makeResponse(status: string, id = 101): GitLabPipelinesResponse {
  return {
    configured: true,
    matched: true,
    repo: {
      remote_url: 'git@gitlab.example.com:team/demo.git',
      host: 'gitlab.example.com',
      project_path: 'team/demo',
      branch: 'master',
      head_sha: 'abcdef123456',
    },
    latest_pipeline: {
      id,
      status,
      ref: 'master',
      sha: 'abcdef123456',
      short_sha: 'abcdef12',
      web_url: `https://gitlab.example.com/team/demo/-/pipelines/${id}`,
      matches_branch: true,
      matches_head: true,
    },
    pipelines: [
      {
        id,
        status,
        ref: 'master',
        sha: 'abcdef123456',
        short_sha: 'abcdef12',
        web_url: `https://gitlab.example.com/team/demo/-/pipelines/${id}`,
        matches_branch: true,
        matches_head: true,
      },
    ],
  }
}

function Harness({
  api,
  session,
  isPanelActive = false,
}: {
  api: GitLabApiClient
  session: Session
  isPanelActive?: boolean
}) {
  const { data } = useGitLabPipelines(api, session, { isPanelActive })
  return <div data-testid={`status-${session.id}`}>{data?.latest_pipeline?.status ?? 'none'}</div>
}

describe('GitLab CI project-level event-driven polling', () => {
  beforeEach(() => {
    vi.useFakeTimers()
    resetGitLabCoordinatorForTest()
  })

  afterEach(() => {
    resetGitLabCoordinatorForTest()
    vi.useRealTimers()
  })

  it('normalizes project keys by connection + workspace and detects real git push commands', () => {
    expect(buildGitLabProjectKey('/repo/app/', 'ssh-1')).toBe(
      buildGitLabProjectKey('/repo/app', 'ssh-1'),
    )
    expect(buildGitLabProjectKey('C:\\Work\\App\\', null)).toBe(
      buildGitLabProjectKey('c:/work/app', ''),
    )
    expect(textContainsGitPush('git push origin master')).toBe(true)
    expect(textContainsGitPush('git -C /repo push --force-with-lease')).toBe(true)
    expect(textContainsGitPush('git add . && git commit -m "ok" && git push')).toBe(true)
    expect(textContainsGitPush('git status')).toBe(false)
    expect(textContainsGitPush('git pull origin master')).toBe(false)
    expect(textContainsGitPush('echo "please push later"')).toBe(false)
  })

  it('shares a single project-level fetch across sessions and pauses once CI is terminal', async () => {
    const listPipelines = vi.fn().mockResolvedValue(makeResponse('success', 200))
    const api = { listPipelines } as unknown as GitLabApiClient
    setGitLabDefaultApi(api)

    const sessionA = makeSession('sess-a')
    const sessionB = makeSession('sess-b')

    const { rerender } = render(
      <>
        <Harness api={api} session={sessionA} />
        <Harness api={api} session={sessionB} />
      </>,
    )

    await act(async () => {
      await Promise.resolve()
    })
    expect(listPipelines).toHaveBeenCalledTimes(1)

    // Switching to another session in the same project reuses cached state without refetching
    rerender(<Harness api={api} session={makeSession('sess-c')} />)
    await act(async () => {
      await Promise.resolve()
    })
    expect(listPipelines).toHaveBeenCalledTimes(1)

    // With panel closed and CI terminal, advancing 5 minutes triggers ZERO background polls
    await act(async () => {
      await vi.advanceTimersByTimeAsync(5 * 60_000)
    })
    expect(listPipelines).toHaveBeenCalledTimes(1)
  })

  it('starts polling after git push and automatically pauses once the pipeline finishes', async () => {
    const responses = [
      makeResponse('success', 300), // initial load (terminal -> paused)
      makeResponse('running', 301), // first post-push poll -> active
      makeResponse('success', 301), // next poll -> completed -> pause!
    ]
    let idx = 0
    const listPipelines = vi.fn().mockImplementation(async () => {
      const resp = responses[Math.min(idx, responses.length - 1)]
      idx += 1
      return resp
    })
    const api = { listPipelines } as unknown as GitLabApiClient
    setGitLabDefaultApi(api)

    const session = makeSession('sess-push')
    const view = render(<Harness api={api} session={session} isPanelActive={false} />)
    await act(async () => {
      await Promise.resolve()
    })
    expect(listPipelines).toHaveBeenCalledTimes(1)
    expect(view.getByTestId('status-sess-push').textContent).toBe('success')

    // Trigger git push -> debounced poll fires (~2.5s) and sees running pipeline #301
    act(() => {
      notifyGitPushForProject(session.workspace, session.connection_id, { sessionId: session.id })
    })
    await act(async () => {
      await vi.advanceTimersByTimeAsync(3_000)
    })
    expect(listPipelines).toHaveBeenCalledTimes(2)
    expect(view.getByTestId('status-sess-push').textContent).toBe('running')

    // While running, background poll fires after 10s and sees pipeline #301 succeeded
    await act(async () => {
      await vi.advanceTimersByTimeAsync(11_000)
    })
    expect(listPipelines).toHaveBeenCalledTimes(3)
    expect(view.getByTestId('status-sess-push').textContent).toBe('success')

    // Now that CI finished (and push watch is cleared on completion), advancing 5 minutes triggers 0 more polls!
    await act(async () => {
      await vi.advanceTimersByTimeAsync(5 * 60_000)
    })
    expect(listPipelines).toHaveBeenCalledTimes(3)
  })

  it('polls while GitLab CI panel is open and pauses immediately when closed', async () => {
    const listPipelines = vi.fn().mockResolvedValue(makeResponse('success', 400))
    const api = { listPipelines } as unknown as GitLabApiClient
    setGitLabDefaultApi(api)

    const session = makeSession('sess-panel')
    const view = render(<Harness api={api} session={session} isPanelActive={false} />)
    await act(async () => {
      await Promise.resolve()
    })
    expect(listPipelines).toHaveBeenCalledTimes(1)

    // Open GitLab CI panel -> starts periodic refresh while visible (30s idle panel poll)
    view.rerender(<Harness api={api} session={session} isPanelActive={true} />)
    await act(async () => {
      await vi.advanceTimersByTimeAsync(31_000)
    })
    const callsWhileOpen = listPipelines.mock.calls.length
    expect(callsWhileOpen).toBeGreaterThanOrEqual(2)

    // Close GitLab CI panel -> immediately stops polling
    view.rerender(<Harness api={api} session={session} isPanelActive={false} />)
    await act(async () => {
      await vi.advanceTimersByTimeAsync(5 * 60_000)
    })
    expect(listPipelines).toHaveBeenCalledTimes(callsWhileOpen)
  })
})

describe('DbxViewer hidden iframe polling pause', () => {
  beforeEach(() => {
    vi.useFakeTimers()
  })

  afterEach(() => {
    vi.useRealTimers()
  })

  it('does not fetch dbx-status or mount iframe while inactive, and unmounts hidden iframe after grace period', async () => {
    const fetchMock = vi.fn().mockResolvedValue({
      ok: true,
      json: async () => ({
        configured: true,
        reachable: true,
        upstream: 'http://127.0.0.1:19000',
        proxy_url: '/api/v1/plugins/dbx',
        context_path_mismatch: false,
      }),
    })
    const ctx = {
      api: {
        fetch: fetchMock,
        notify: vi.fn(),
        openExternal: vi.fn(),
        usePluginConfig: <T,>(_key: string, fallback: T) => fallback,
      },
    } as unknown as Parameters<typeof DbxViewer>[0]['ctx']
    const artifact = {
      id: 'dbx:main',
      name: 'DBX',
      kind: 'plugin_panel' as const,
      readUrl: '',
      mediaType: 'application/x-dbx-panel',
      writable: false,
      sessionId: 'sess-dbx',
      agentId: 'agent-1',
    }
    const session = makeSession('sess-dbx')

    // 1. Mounted while hidden (isActive=false) -> zero dbx-status fetches and zero iframe!
    const view = render(
      <MantineProvider env="test">
        <DbxViewer ctx={ctx} artifact={artifact} session={session} isActive={false} />
      </MantineProvider>,
    )
    await act(async () => {
      await vi.advanceTimersByTimeAsync(60_000)
    })
    expect(fetchMock).not.toHaveBeenCalled()
    expect(view.container.querySelector('iframe')).toBeNull()

    // 2. User opens DBX tab (isActive=true) -> checks status and mounts iframe
    view.rerender(
      <MantineProvider env="test">
        <DbxViewer ctx={ctx} artifact={artifact} session={session} isActive={true} />
      </MantineProvider>,
    )
    await act(async () => {
      await Promise.resolve()
      await Promise.resolve()
    })
    expect(fetchMock).toHaveBeenCalledWith('/api/v1/plugins/dbx-status')
    expect(view.container.querySelector('iframe')).not.toBeNull()

    // 3. User switches away / closes sidecar (isActive=false) -> unmounts iframe after 20s grace
    view.rerender(
      <MantineProvider env="test">
        <DbxViewer ctx={ctx} artifact={artifact} session={session} isActive={false} />
      </MantineProvider>,
    )
    expect(view.container.querySelector('iframe')).not.toBeNull()
    await act(async () => {
      await vi.advanceTimersByTimeAsync(21_000)
    })
    expect(view.container.querySelector('iframe')).toBeNull()
  })
})
