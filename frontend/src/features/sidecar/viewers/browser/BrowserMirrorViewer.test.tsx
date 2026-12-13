import { MantineProvider } from '@mantine/core'
import { fireEvent, render, screen, waitFor } from '@testing-library/react'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { ApiError, api, type BrowserSnapshot } from '../../../../api/client'
import { BrowserMirrorPanel } from './BrowserMirrorViewer'

vi.mock('../../../../api/client', async () => {
  const actual = await vi.importActual<typeof import('../../../../api/client')>('../../../../api/client')
  return {
    ...actual,
    api: {
      ...actual.api,
      getBrowserScreenshot: vi.fn(),
      navigateBrowser: vi.fn(),
      selectBrowserTab: vi.fn(),
      newBrowserTab: vi.fn(),
      closeBrowserTab: vi.fn(),
      listUnownedBrowserTabs: vi.fn(),
      adoptBrowserTab: vi.fn(),
      detachBrowserTab: vi.fn(),
      getBrowserDiagnostics: vi.fn(),
    },
  }
})

const adoptedSnapshot: BrowserSnapshot = {
  url: 'https://oa.corp.com/wui/index.html#/main/portal',
  title: '泛微OA - 首页',
  screenshot: 'eA==',
  mime_type: 'image/jpeg',
  revision: 101,
  captured_at: 1700000000,
  target_id: 'user-oa-1',
  active_target_id: 'user-oa-1',
  adopted: true,
  skipped_navigation: true,
  tabs: [
    {
      id: 'user-oa-1',
      title: '泛微OA - 首页',
      url: 'https://oa.corp.com/wui/index.html#/main/portal',
      active: true,
      adopted: true,
    },
  ],
  error_count: 0,
}

function renderPanel() {
  return render(
    <MantineProvider>
      <BrowserMirrorPanel agentId="agent-1" sessionId="session-1" active />
    </MantineProvider>,
  )
}

describe('BrowserMirrorPanel tab adoption and detach', () => {
  beforeEach(() => {
    vi.clearAllMocks()
    vi.mocked(api.getBrowserDiagnostics).mockResolvedValue({
      session_key: 'agent-1::session-1',
      logs: [],
    })
  })

  it('lists unowned tabs in the empty state and adopts on click without reloading', async () => {
    vi.mocked(api.getBrowserScreenshot).mockRejectedValue(new ApiError(404, 'no tab'))
    vi.mocked(api.listUnownedBrowserTabs).mockResolvedValue({
      tabs: [
        {
          id: 'user-oa-1',
          title: '泛微OA - 首页',
          url: 'https://oa.corp.com/wui/index.html#/main/portal',
          active: false,
        },
      ],
    })
    vi.mocked(api.adoptBrowserTab).mockResolvedValue(adoptedSnapshot)

    renderPanel()

    const adoptBtn = await screen.findByRole('button', { name: /泛微OA - 首页/ })
    fireEvent.click(adoptBtn)

    await waitFor(() => {
      expect(api.adoptBrowserTab).toHaveBeenCalledWith('agent-1', 'session-1', 'user-oa-1')
    })
    await waitFor(() => {
      expect(screen.getByAltText('真实浏览器画面')).toBeTruthy()
    })
    expect(screen.getByRole('status').textContent).toContain('已接管标签页')
  })

  it('detaches an owned tab without closing it and returns to empty state', async () => {
    vi.mocked(api.getBrowserScreenshot).mockResolvedValue(adoptedSnapshot)
    vi.mocked(api.listUnownedBrowserTabs).mockResolvedValue({ tabs: [] })
    vi.mocked(api.detachBrowserTab).mockResolvedValue({
      url: '',
      title: '',
      screenshot: '',
      mime_type: 'image/jpeg',
      revision: 102,
      captured_at: 1700000001,
      tabs: [],
    })

    renderPanel()

    const detachBtn = await screen.findByRole('button', { name: '释放接管标签页' })
    fireEvent.click(detachBtn)

    await waitFor(() => {
      expect(api.detachBrowserTab).toHaveBeenCalledWith('agent-1', 'session-1', 'user-oa-1')
    })
    expect(api.closeBrowserTab).not.toHaveBeenCalled()
    expect(screen.getByRole('status').textContent).toContain('已释放标签页接管')
  })
})
