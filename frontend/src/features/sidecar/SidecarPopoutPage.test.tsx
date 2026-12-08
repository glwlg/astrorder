import { MantineProvider } from '@mantine/core'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { act, cleanup, fireEvent, render, screen } from '@testing-library/react'
import { MemoryRouter } from 'react-router-dom'
import { afterEach, describe, expect, it, vi } from 'vitest'
import type { ArtifactRef } from '../../domain/artifact'
import type { Session } from '../../domain/types'
import type { ViewerContext } from './types'
import { buildPopoutPath, POPOUT_LOAD_EVENT, savePopoutPayload } from './popoutWindow'
import { useSidecarStore } from './sidecarStore'

vi.mock('./registry', () => ({
  artifactViewerRegistry: {
    findViewer: (_art: ArtifactRef) => ({
      id: 'mock-popout-viewer',
      title: '模拟查看器',
      component: function MockPopoutViewer({ artifact, toolbarAction }: ViewerContext) {
        return (
          <div data-testid={`popout-viewer-${artifact.id}`}>
            <span>{artifact.name}</span>
            {toolbarAction}
          </div>
        )
      },
    }),
  },
  useViewerRegistryVersion: () => 0,
}))

import { SidecarPopoutPage } from './SidecarPopoutPage'

const demoSession: Session = {
  id: 'sess-pop-1',
  agent_id: 'agy-wsl',
  title: '识海',
  workspace: '/home/luwei/workspace/noosphere',
  status: 'idle',
  updated_at: '2026-12-08T02:30:00Z',
}

function renderPopout(initialEntry: string) {
  const queryClient = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  })
  return render(
    <QueryClientProvider client={queryClient}>
      <MantineProvider>
        <MemoryRouter initialEntries={[initialEntry]}>
          <SidecarPopoutPage />
        </MemoryRouter>
      </MantineProvider>
    </QueryClientProvider>,
  )
}

afterEach(() => {
  cleanup()
  vi.restoreAllMocks()
  localStorage.clear()
  useSidecarStore.getState().setPopoutHandler(null)
})

describe('SidecarPopoutPage', () => {
  it('renders a standalone .route-page viewer with scroll container and handles nested tab opens locally', () => {
    const primaryArtifact: ArtifactRef = {
      id: 'file:/docs/checklist.md',
      name: '实施关注点与验收备忘录对标清单.md',
      kind: 'workspace_file',
      mediaType: 'text/markdown',
      readUrl: '/api/v1/files/raw?path=%2Fdocs%2Fchecklist.md',
      path: '/docs/checklist.md',
      writable: true,
      sessionId: demoSession.id,
      agentId: demoSession.agent_id,
    }
    const payload = savePopoutPayload(
      {
        id: primaryArtifact.id,
        type: 'artifact',
        title: primaryArtifact.name,
        artifact: primaryArtifact,
        viewerId: 'mock-popout-viewer',
        closable: true,
      },
      { session: demoSession },
    )

    const { container } = renderPopout(buildPopoutPath(payload.id, primaryArtifact.name))

    // AGENTS.md route-page & scroll container assertions
    expect(container.querySelector('.route-page')).not.toBeNull()
    expect(container.querySelector('.sidecar-popout-body')).not.toBeNull()
    expect(screen.getByTestId(`popout-viewer-${primaryArtifact.id}`)).toBeInTheDocument()
    // Single-tab popout omits redundant tab strip
    expect(container.querySelector('.sidecar-header-bar')).toBeNull()

    // Opening a second artifact from inside the popup (e.g. clicking a Markdown link)
    // opens cleanly as a tab inside this popup window without leaking to main store
    const nestedArtifact: ArtifactRef = {
      ...primaryArtifact,
      id: 'file:/docs/README.md',
      name: 'README.md',
      path: '/docs/README.md',
    }
    act(() => {
      useSidecarStore.getState().openArtifact(nestedArtifact, 'mock-popout-viewer')
    })

    expect(container.querySelector('.sidecar-header-bar')).not.toBeNull()
    expect(screen.getByTestId(`popout-viewer-${nestedArtifact.id}`)).toBeInTheDocument()
    expect(useSidecarStore.getState().tabs).toHaveLength(0)

    // Reusing an existing desktop window dispatches POPOUT_LOAD_EVENT
    const refreshedPayload = savePopoutPayload(
      {
        id: 'file:/docs/third.md',
        type: 'artifact',
        title: 'third.md',
        artifact: {
          ...primaryArtifact,
          id: 'file:/docs/third.md',
          name: 'third.md',
          path: '/docs/third.md',
        },
        viewerId: 'mock-popout-viewer',
        closable: true,
      },
      { session: demoSession },
    )
    act(() => {
      window.dispatchEvent(
        new CustomEvent(POPOUT_LOAD_EVENT, {
          detail: { path: buildPopoutPath(refreshedPayload.id, 'third.md'), title: 'third.md' },
        }),
      )
    })
    expect(screen.getByTestId('popout-viewer-file:/docs/third.md')).toBeInTheDocument()
  })

  it('renders browser-style horizontal top tabs by default and switches to collapsible left vertical tabs', () => {
    const firstArt: ArtifactRef = {
      id: 'file:/docs/a.md',
      name: '实施关注点与验收备忘录对标清单.md',
      kind: 'workspace_file',
      mediaType: 'text/markdown',
      readUrl: '/api/v1/files/raw?path=%2Fdocs%2Fa.md',
      path: '/docs/a.md',
      writable: true,
      sessionId: demoSession.id,
      agentId: demoSession.agent_id,
    }
    const secondArt: ArtifactRef = {
      ...firstArt,
      id: 'file:/docs/b.md',
      name: '项目档案与台账.md',
      path: '/docs/b.md',
    }
    const payload = savePopoutPayload(
      {
        id: firstArt.id,
        type: 'artifact',
        title: firstArt.name,
        artifact: firstArt,
        viewerId: 'mock-popout-viewer',
        closable: true,
      },
      { session: demoSession },
    )

    const { container } = renderPopout(buildPopoutPath(payload.id, firstArt.name))
    act(() => {
      useSidecarStore.getState().openArtifact(secondArt, 'mock-popout-viewer')
    })

    // Default: horizontal browser-style tablist at the top
    const tablist = screen.getByRole('tablist', { name: '已打开的标签页' })
    expect(tablist).toHaveAttribute('aria-orientation', 'horizontal')
    expect(container.querySelector('.sidecar-popout-window')).not.toHaveClass('is-vertical-tabs')
    const secondTab = screen.getByRole('tab', { name: secondArt.name })
    const firstTab = screen.getByRole('tab', { name: firstArt.name })
    expect(secondTab).toHaveAttribute('aria-selected', 'true')
    expect(firstTab).toHaveAttribute('aria-selected', 'false')

    // Keyboard ArrowLeft navigates from second tab back to first tab
    fireEvent.keyDown(secondTab, { key: 'ArrowLeft' })
    expect(firstTab).toHaveAttribute('aria-selected', 'true')

    // Switch to left vertical tabs
    fireEvent.click(screen.getByRole('button', { name: '切换到左侧竖向标签栏' }))
    expect(screen.getByRole('tablist', { name: '已打开的标签页' })).toHaveAttribute('aria-orientation', 'vertical')
    expect(container.querySelector('.sidecar-popout-window')).toHaveClass('is-vertical-tabs')
    expect(localStorage.getItem('astrorder:sidecar-tab-layout:popout')).toBe('left')

    // Keyboard ArrowDown navigates in vertical mode
    fireEvent.keyDown(screen.getByRole('tab', { name: firstArt.name }), { key: 'ArrowDown' })
    expect(screen.getByRole('tab', { name: secondArt.name })).toHaveAttribute('aria-selected', 'true')

    // Collapse & expand vertical tab sidebar
    fireEvent.click(screen.getByRole('button', { name: '收起竖向标签栏' }))
    expect(container.querySelector('.sidecar-header-bar.is-vertical')).toHaveClass('is-collapsed')
    fireEvent.click(screen.getByRole('button', { name: '展开竖向标签栏' }))
    expect(container.querySelector('.sidecar-header-bar.is-vertical')).not.toHaveClass('is-collapsed')

    // Switch back to top horizontal browser tabs
    fireEvent.click(screen.getByRole('button', { name: '切换到顶部标签栏' }))
    expect(screen.getByRole('tablist', { name: '已打开的标签页' })).toHaveAttribute('aria-orientation', 'horizontal')
    expect(container.querySelector('.sidecar-popout-window')).not.toHaveClass('is-vertical-tabs')

    // Closing one tab returns to single-tab chrome without header strip
    fireEvent.click(screen.getByRole('button', { name: `关闭 ${secondArt.name}` }))
    expect(container.querySelector('.sidecar-header-bar')).toBeNull()
    expect(screen.getByTestId(`popout-viewer-${firstArt.id}`)).toBeInTheDocument()
  })
})
