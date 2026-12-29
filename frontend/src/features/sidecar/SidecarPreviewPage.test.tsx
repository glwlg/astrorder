import { describe, expect, it, vi } from 'vitest'
import { render, screen, waitFor } from '@testing-library/react'
import { MantineProvider } from '@mantine/core'
import { MemoryRouter, Route, Routes } from 'react-router-dom'
import { api } from '../../api/client'
import { SidecarPreviewPage } from './SidecarPreviewPage'

describe('SidecarPreviewPage', () => {
  it('renders real HtmlViewer iframe for /sidecar-preview?path=...html&kind=html&embed=1', async () => {
    const { container } = render(
      <MantineProvider>
        <MemoryRouter initialEntries={['/sidecar-preview?path=%2Fws%2Freport.html&kind=html&session_id=s1&connection_id=wsl&embed=1']}>
          <Routes>
            <Route path="/sidecar-preview" element={<SidecarPreviewPage />} />
          </Routes>
        </MemoryRouter>
      </MantineProvider>,
    )

    expect(await screen.findByTestId('sidecar-preview-page')).toBeInTheDocument()
    await waitFor(() => {
      const iframe = container.querySelector('iframe')
      expect(iframe).not.toBeNull()
      const src = iframe?.getAttribute('src') || ''
      expect(src).toContain('/api/v1/files/raw?')
      expect(src).toContain('path=%2Fws%2Freport.html')
      expect(src).toContain('connection_id=wsl')
    })
  })

  it('renders real SheetViewer and loads previewSheet for /sidecar-preview?path=...xlsx&kind=xlsx&embed=1', async () => {
    const spy = vi.spyOn(api, 'previewSheet').mockResolvedValue({
      path: '/ws/budget.xlsx',
      name: 'budget.xlsx',
      format: 'xlsx',
      sheets: [
        {
          name: 'Q4',
          columns: ['项目', '金额'],
          rows: [['服务器', 12000]],
          total_rows: 1,
          truncated: false,
        },
      ],
    } as any)
    try {
      render(
        <MantineProvider>
          <MemoryRouter initialEntries={['/sidecar-preview?path=%2Fws%2Fbudget.xlsx&kind=xlsx&session_id=s2&connection_id=wsl&embed=1']}>
            <Routes>
              <Route path="/sidecar-preview" element={<SidecarPreviewPage />} />
            </Routes>
          </MemoryRouter>
        </MantineProvider>,
      )

      expect(await screen.findByText('budget.xlsx')).toBeInTheDocument()
      expect(await screen.findByText('服务器')).toBeInTheDocument()
      expect(spy).toHaveBeenCalledWith(
        expect.objectContaining({
          path: '/ws/budget.xlsx',
          sessionId: 's2',
          connectionId: 'wsl',
        }),
      )
    } finally {
      spy.mockRestore()
    }
  })

  it('renders clean empty state when path query param is missing', () => {
    render(
      <MantineProvider>
        <MemoryRouter initialEntries={['/sidecar-preview?embed=1']}>
          <Routes>
            <Route path="/sidecar-preview" element={<SidecarPreviewPage />} />
          </Routes>
        </MemoryRouter>
      </MantineProvider>,
    )
    expect(screen.getByTestId('sidecar-preview-empty')).toBeInTheDocument()
  })
})
