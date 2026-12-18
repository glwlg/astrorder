import { MantineProvider } from '@mantine/core'
import { notifications } from '@mantine/notifications'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { act, fireEvent, render, screen, waitFor } from '@testing-library/react'
import { MemoryRouter } from 'react-router-dom'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { api, type ShareInboxItem, type ShareInboxNotice } from '../../api/client'
import { useAstrorderStore } from '../../state/store'
import { ShareInboxModal } from './ShareInboxModal'

const sampleShare: ShareInboxItem = {
  id: 'abcdef1234567890',
  source_app: '微信',
  title: '运维群聊天记录',
  text: '',
  extracted_text: '张三：帮我看下今天的变更单',
  files: [
    {
      id: '1111222233334444',
      name: 'wechat_chat.zip',
      media_type: 'application/zip',
      size: 1200,
      is_image: false,
      url: '/api/v1/share-inbox/abcdef1234567890/file/1111222233334444',
    },
    {
      id: '5555666677778888',
      name: 'shot.png',
      media_type: 'image/png',
      size: 2048,
      is_image: true,
      from_archive: true,
      archive_name: 'wechat_chat.zip',
      url: '/api/v1/share-inbox/abcdef1234567890/file/5555666677778888',
    },
  ],
  status: 'pending',
  created_at: '2026-12-16T09:45:00Z',
  updated_at: '2026-12-16T09:45:00Z',
}

function renderModal() {
  const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } })
  return render(
    <QueryClientProvider client={qc}>
      <MantineProvider>
        <MemoryRouter initialEntries={['/chat']}>
          <ShareInboxModal />
        </MemoryRouter>
      </MantineProvider>
    </QueryClientProvider>,
  )
}

describe('ShareInboxModal', () => {
  beforeEach(() => {
    useAstrorderStore.setState({
      agents: {
        'local-antigravity': {
          id: 'local-antigravity',
          name: 'Antigravity',
          kind: 'antigravity',
          status: 'ready',
        } as any,
      },
      projects: {
        'proj-1': { id: 'proj-1', project_id: 'proj-1', project_name: 'astrorder', workspace: '/repo/astrorder' } as any,
      },
      sessions: {
        'local-antigravity::sess-1': {
          id: 'sess-1',
          agent_id: 'local-antigravity',
          title: '运维值班会话',
          project_name: 'astrorder',
          workspace: '/repo/astrorder',
          updated_at: '2026-12-16T09:40:00Z',
        } as any,
      },
      drafts: {},
      liveActivityAt: {},
    })
    vi.spyOn(api, 'listShareInbox').mockResolvedValue({ ok: true, items: [], pending_count: 0 })
    vi.spyOn(api, 'getNoosphereOverview').mockResolvedValue({
      active_realm_id: 'work',
      realms: [{ id: 'work', name: '工作' }],
    } as any)
    vi.spyOn(api, 'getConciergeState').mockResolvedValue({
      active_realm_id: 'work',
      realm_session_keys: { work: 'local-antigravity::sess-noo-work' },
      realm_session_titles: { work: '识海 · 工作' },
    } as any)
    vi.spyOn(api, 'promoteShareInboxAttachments').mockResolvedValue({
      ok: true,
      attachments: [{ id: 'att-shot', name: 'shot.png', media_type: 'image/png', url: '/api/v1/attachments/att-shot' }],
    })
    vi.spyOn(api, 'createCommand').mockResolvedValue({ id: 'cmd-1' } as any)
    vi.spyOn(api, 'createSession').mockResolvedValue({
      id: 'sess-new',
      agent_id: 'local-antigravity',
      title: '运维群聊天记录',
    } as any)
    vi.spyOn(api, 'captureNoosphereMemory').mockResolvedValue({ ok: true, memory: { id: 'mem-1' } } as any)
    vi.spyOn(api, 'createTodo').mockResolvedValue({ id: 'todo-1', text: '运维群聊天记录' } as any)
    vi.spyOn(api, 'dismissShareInboxItem').mockResolvedValue({ ok: true, item: { ...sampleShare, status: 'routed' } })
  })

  afterEach(() => {
    vi.restoreAllMocks()
  })

  it('opens on share_inbox.received event and sends to existing session with promoted inner image', async () => {
    renderModal()
    act(() => {
      window.dispatchEvent(new CustomEvent('astrorder:share-inbox-received', { detail: { item: sampleShare } }))
    })

    expect(await screen.findByText('外部转发快捷投递')).toBeTruthy()
    expect(screen.getByText('已自动解包聊天记录')).toBeTruthy()
    expect(screen.getByText('运维值班会话')).toBeTruthy()

    fireEvent.click(screen.getByRole('button', { name: /立即发送/ }))

    await waitFor(() => {
      expect(api.promoteShareInboxAttachments).toHaveBeenCalledWith('abcdef1234567890', ['5555666677778888'])
      expect(api.createCommand).toHaveBeenCalledWith(
        expect.objectContaining({
          agent_id: 'local-antigravity',
          session_id: 'sess-1',
          action: 'send',
          attachment_ids: ['att-shot'],
        }),
      )
      expect(api.dismissShareInboxItem).toHaveBeenCalledWith('abcdef1234567890', {
        status: 'routed',
        routed_target: 'session',
      })
    })
  })

  it('routes to todo and noosphere', async () => {
    renderModal()
    act(() => {
      window.dispatchEvent(new CustomEvent('astrorder:share-inbox-received', { detail: { item: sampleShare } }))
    })
    await screen.findByText('外部转发快捷投递')

    fireEvent.click(screen.getByText('待办'))
    fireEvent.click(screen.getByRole('button', { name: /加入待办/ }))

    await waitFor(() => {
      expect(api.createTodo).toHaveBeenCalledWith(
        expect.objectContaining({
          text: '运维群聊天记录',
          priority: 'medium',
        }),
      )
    })
  })

  it('strips WeChat Win32 TransferTarget sample placeholder title and routes to bound Noosphere realm session', async () => {
    const wechatRealItem: ShareInboxItem = {
      ...sampleShare,
      id: 'fedcba9876543210',
      title: 'Win32 TransferTarget sample',
      extracted_text: '2026年12月16日 09:08\n发个表格给我\n\n·o(`ω´)o',
    }
    renderModal()
    act(() => {
      window.dispatchEvent(new CustomEvent('astrorder:share-inbox-received', { detail: { item: wechatRealItem } }))
    })
    await screen.findByText('外部转发快捷投递')

    // Switch to Noosphere tab -> defaults to bound 识海会话
    fireEvent.click(screen.getByText('识海'))
    expect(await screen.findByText('识海 · 工作')).toBeTruthy()
    fireEvent.click(screen.getByRole('button', { name: /发给识海会话/ }))

    await waitFor(() => {
      expect(api.createCommand).toHaveBeenCalledWith(
        expect.objectContaining({
          agent_id: 'local-antigravity',
          session_id: 'sess-noo-work',
          action: 'send',
          attachment_ids: ['att-shot'],
        }),
      )
      const callArg = vi.mocked(api.createCommand).mock.calls.at(-1)?.[0]
      expect(callArg?.text).not.toContain('Win32 TransferTarget sample')
      expect(api.dismissShareInboxItem).toHaveBeenCalledWith('fedcba9876543210', {
        status: 'routed',
        routed_target: 'noosphere_session',
      })
    })
  })

  it('dismisses item on modal close (X) and does not re-open when window regains focus', async () => {
    vi.mocked(api.listShareInbox).mockResolvedValue({
      ok: true,
      items: [sampleShare],
      pending_count: 1,
    })
    renderModal()
    expect(await screen.findByText('外部转发快捷投递')).toBeTruthy()

    const closeBtn = document.querySelector('.mantine-Modal-close') as HTMLButtonElement | null
    expect(closeBtn).toBeTruthy()
    fireEvent.click(closeBtn!)

    await waitFor(() => {
      expect(api.dismissShareInboxItem).toHaveBeenCalledWith('abcdef1234567890', { status: 'dismissed' })
      expect(screen.queryByText('外部转发快捷投递')).toBeNull()
    })

    // Simulate switching away and coming back to window
    act(() => {
      window.dispatchEvent(new Event('focus'))
    })
    await new Promise((r) => setTimeout(r, 50))
    expect(screen.queryByText('外部转发快捷投递')).toBeNull()
  })

  it('shows WeChat shareSender self-heal toast once without opening modal on bogus stub', async () => {
    const showSpy = vi.spyOn(notifications, 'show')
    const notice: ShareInboxNotice = {
      id: 'notice-heal-1',
      kind: 'wechat_share_sender_reset',
      source_app: '微信',
      title: '已自动重置微信共享进程',
      message: '已重置卡死的 shareSender 进程，请回到微信再转发一次。',
      repaired: true,
      killed_pids: [46840],
      created_at: '2026-12-18T02:00:00Z',
    }
    vi.mocked(api.listShareInbox).mockResolvedValue({
      ok: true,
      items: [],
      pending_count: 0,
      notice,
    })

    renderModal()
    await waitFor(() => {
      expect(showSpy).toHaveBeenCalledTimes(1)
      expect(showSpy).toHaveBeenCalledWith(
        expect.objectContaining({
          id: 'share-notice-notice-heal-1',
          color: 'teal',
          title: '已自动重置微信共享进程',
          message: notice.message,
        }),
      )
    })
    expect(screen.queryByText('外部转发快捷投递')).toBeNull()

    // Duplicate WebSocket delivery of the same notice ID must be deduped.
    act(() => {
      window.dispatchEvent(new CustomEvent('astrorder:share-inbox-notice', { detail: { notice } }))
    })
    expect(showSpy).toHaveBeenCalledTimes(1)
  })
})
