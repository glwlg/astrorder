import { MantineProvider } from '@mantine/core'
import { cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { api, type AppUpdateStatusResponse } from '../../api/client'
import { AboutSettingsPage } from './AboutSettingsPage'

vi.mock('@mantine/notifications', () => ({
  notifications: {
    show: vi.fn(),
  },
}))

const baseStatus: AppUpdateStatusResponse = {
  current_version: '0.1.0',
  commit: 'a0f0bbf',
  build_date: '2026-12-01T11:13:50Z',
  platform: 'windows',
  arch: 'amd64',
  packaged: true,
  can_self_update: true,
  config: {
    repo: 'glwlg/astrorder',
    download_mirror: '',
    auto_check: true,
    include_prerelease: false,
  },
  checking: false,
  update_available: false,
  release: null,
  download: {
    state: 'idle',
    downloaded_bytes: 0,
    total_bytes: 0,
    percent: 0,
  },
  daemon_update_pending: false,
}

describe('AboutSettingsPage', () => {
  beforeEach(() => {
    vi.restoreAllMocks()
  })

  afterEach(() => {
    cleanup()
    delete (window as unknown as { astrorderDesktop?: unknown }).astrorderDesktop
  })

  it('displays current version, commit, platform, and supports update check and copying diagnostics', async () => {
    vi.spyOn(api, 'getAppUpdateStatus').mockResolvedValue(baseStatus)
    vi.spyOn(api, 'checkAppUpdate').mockResolvedValue({
      ...baseStatus,
      update_available: true,
      release: {
        tag: 'v0.1.1',
        version: '0.1.1',
        name: 'Astrorder v0.1.1',
        notes: '新增设置关于页',
        html_url: 'https://github.com/glwlg/astrorder/releases/tag/v0.1.1',
        prerelease: false,
        asset: {
          filename: 'Astrorder-Setup-0.1.1.exe',
          url: 'https://github.com/glwlg/astrorder/releases/download/v0.1.1/Astrorder-Setup-0.1.1.exe',
          sha256: 'aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa',
          size: 110 * 1024 * 1024,
          kind: 'nsis',
          platform: 'windows',
          arch: 'amd64',
        },
      },
    })

    const writeText = vi.fn().mockResolvedValue(undefined)
    Object.defineProperty(navigator, 'clipboard', {
      configurable: true,
      value: { writeText },
    })

    render(
      <MantineProvider>
        <AboutSettingsPage />
      </MantineProvider>,
    )

    await waitFor(() => {
      expect(screen.getByTestId('about-version-pill')).toHaveTextContent('v0.1.0')
    })

    expect(screen.getByTestId('about-current-version')).toHaveTextContent('v0.1.0')
    expect(screen.getByTestId('about-commit')).toHaveTextContent('a0f0bbf')
    expect(screen.getByTestId('about-platform')).toHaveTextContent('Windows · amd64')
    expect(screen.getByText('正式安装版')).toBeInTheDocument()
    expect(screen.getByText('支持自动更新')).toBeInTheDocument()

    fireEvent.click(screen.getByRole('button', { name: '复制版本信息' }))
    await waitFor(() => {
      expect(writeText).toHaveBeenCalledWith(expect.stringContaining('Astrorder v0.1.0'))
      expect(writeText).toHaveBeenCalledWith(expect.stringContaining('Commit: a0f0bbf'))
    })

    fireEvent.click(screen.getByRole('button', { name: '检查更新' }))
    await waitFor(() => {
      expect(screen.getByText('发现新版本 v0.1.1')).toBeInTheDocument()
      expect(screen.getByRole('button', { name: '下载更新' })).toBeInTheDocument()
    })
  })
})
