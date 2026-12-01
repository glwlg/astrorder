import { act, cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react'
import { MemoryRouter } from 'react-router-dom'
import { afterEach, describe, expect, it, vi } from 'vitest'
import { DesktopTitleBar } from './DesktopTitleBar'

afterEach(() => {
  cleanup()
  vi.restoreAllMocks()
  delete (window as unknown as { astrorderDesktop?: unknown }).astrorderDesktop
  document.documentElement.classList.remove('has-custom-titlebar')
})

describe('DesktopTitleBar', () => {
  it('renders nothing in browser mode when astrorderDesktop window controls are absent', () => {
    const { container } = render(
      <MemoryRouter initialEntries={['/chat']}>
        <DesktopTitleBar />
      </MemoryRouter>,
    )
    expect(container.firstChild).toBeNull()
    expect(document.documentElement.classList.contains('has-custom-titlebar')).toBe(false)
  })

  it('wires minimize, maximize/restore, double-click, close, and native window-state events in desktop mode', async () => {
    const minimize = vi.fn().mockResolvedValue(undefined)
    const maximize = vi.fn().mockResolvedValueOnce(true).mockResolvedValueOnce(false)
    const close = vi.fn().mockResolvedValue(undefined)
    const isMaximized = vi.fn().mockResolvedValue(false)
    ;(window as unknown as { astrorderDesktop: unknown }).astrorderDesktop = {
      minimize,
      maximize,
      close,
      isMaximized,
    }

    render(
      <MemoryRouter initialEntries={['/chat']}>
        <DesktopTitleBar />
      </MemoryRouter>,
    )

    expect(document.documentElement.classList.contains('has-custom-titlebar')).toBe(true)
    expect(screen.getByText('星序')).toBeInTheDocument()
    expect(screen.getByText('ASTRORDER')).toBeInTheDocument()

    fireEvent.click(screen.getByRole('button', { name: '最小化' }))
    expect(minimize).toHaveBeenCalledTimes(1)

    fireEvent.click(screen.getByRole('button', { name: '最大化' }))
    await waitFor(() => expect(screen.getByRole('button', { name: '还原窗口' })).toBeInTheDocument())
    expect(maximize).toHaveBeenCalledTimes(1)

    const dragBar = document.querySelector('.desktop-titlebar-drag')
    expect(dragBar).not.toBeNull()
    fireEvent.doubleClick(dragBar!)
    await waitFor(() => expect(screen.getByRole('button', { name: '最大化' })).toBeInTheDocument())
    expect(maximize).toHaveBeenCalledTimes(2)

    act(() => {
      window.dispatchEvent(new CustomEvent('astrorder:window-state', { detail: { maximized: true } }))
    })
    expect(screen.getByRole('button', { name: '还原窗口' })).toBeInTheDocument()

    fireEvent.click(screen.getByRole('button', { name: '关闭窗口' }))
    expect(close).toHaveBeenCalledTimes(1)
  })

  it('shows settings tag and close label when rendered on /settings', () => {
    ;(window as unknown as { astrorderDesktop: unknown }).astrorderDesktop = {
      minimize: vi.fn(),
      maximize: vi.fn(),
      close: vi.fn(),
      isMaximized: vi.fn().mockResolvedValue(false),
    }

    render(
      <MemoryRouter initialEntries={['/settings?tab=appearance']}>
        <DesktopTitleBar />
      </MemoryRouter>,
    )

    expect(screen.getByText('SETTINGS · 设置')).toBeInTheDocument()
    expect(screen.getByRole('button', { name: '关闭设置窗口' })).toBeInTheDocument()
  })

  it('hides Windows window buttons and reserves traffic-light space on macOS', () => {
    ;(window as unknown as { astrorderDesktop: unknown }).astrorderDesktop = {
      platform: 'darwin',
      minimize: vi.fn(),
      maximize: vi.fn(),
      close: vi.fn(),
      isMaximized: vi.fn().mockResolvedValue(false),
    }

    render(
      <MemoryRouter initialEntries={['/chat']}>
        <DesktopTitleBar />
      </MemoryRouter>,
    )

    const header = screen.getByLabelText('窗口标题栏')
    expect(header).toHaveAttribute('data-platform', 'darwin')
    expect(document.documentElement.classList.contains('platform-darwin')).toBe(true)
    expect(screen.queryByRole('button', { name: '最小化' })).not.toBeInTheDocument()
    expect(screen.queryByRole('button', { name: '关闭窗口' })).not.toBeInTheDocument()
  })
})
