import { MantineProvider } from '@mantine/core'
import { cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react'
import { afterEach, describe, expect, it, vi } from 'vitest'
import { api, type AppUpdateStatusResponse } from '../../api/client'
import { AppUpdateCard } from './AppUpdateCard'

function mockStatus(overrides: Partial<AppUpdateStatusResponse> = {}): AppUpdateStatusResponse {
  return {
    current_version: '0.1.0',
    commit: 'abc1234',
    build_date: '2026-12-01T00:00:00Z',
    platform: 'darwin',
    arch: 'arm64',
    packaged: true,
    can_self_update: true,
    config: {
      repo: 'glwlg/astrorder',
      api_base: 'https://api.github.com',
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
    ...overrides,
  }
}

afterEach(() => {
  cleanup()
  vi.restoreAllMocks()
})

describe('AppUpdateCard', () => {
  it('checks GitHub updates, shows release notes, and requires confirmation before applying', async () => {
    vi.spyOn(api, 'getAppUpdateStatus').mockResolvedValueOnce(mockStatus())
    const readyStatus = mockStatus({
      update_available: true,
      release: {
        tag: 'v0.2.0',
        version: '0.2.0',
        name: 'Astrorder v0.2.0',
        notes: '支持 macOS 与 GitHub 在线更新',
        html_url: 'https://github.com/glwlg/astrorder/releases/tag/v0.2.0',
        prerelease: false,
        asset: {
          filename: 'Astrorder-0.2.0-darwin-arm64.zip',
          url: 'https://github.com/glwlg/astrorder/releases/download/v0.2.0/Astrorder-0.2.0-darwin-arm64.zip',
          sha256: 'aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa',
          size: 42 * 1024 * 1024,
          kind: 'macos-app-zip',
          platform: 'darwin',
          arch: 'arm64',
        },
      },
      download: {
        state: 'ready',
        version: '0.2.0',
        filename: 'Astrorder-0.2.0-darwin-arm64.zip',
        file_path: '/tmp/Astrorder-0.2.0-darwin-arm64.zip',
        sha256: 'aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa',
        downloaded_bytes: 42 * 1024 * 1024,
        total_bytes: 42 * 1024 * 1024,
        percent: 100,
      },
      daemon_update_pending: true,
    })
    const checkSpy = vi.spyOn(api, 'checkAppUpdate').mockResolvedValueOnce(readyStatus)
    const applySpy = vi.spyOn(api, 'applyAppUpdate').mockResolvedValueOnce({
      ...readyStatus,
      download: { ...readyStatus.download, state: 'applying' },
    })

    render(
      <MantineProvider>
        <AppUpdateCard />
      </MantineProvider>,
    )

    await waitFor(() => expect(screen.getByText('v0.1.0')).toBeInTheDocument())
    expect(screen.getByText('macOS · arm64')).toBeInTheDocument()

    fireEvent.click(screen.getByRole('button', { name: '检查更新' }))
    await waitFor(() => expect(screen.getByText('发现新版本 v0.2.0')).toBeInTheDocument())
    expect(checkSpy).toHaveBeenCalledTimes(1)
    expect(screen.getByText('检测到已暂存的小内核更新')).toBeInTheDocument()

    fireEvent.click(screen.getByRole('button', { name: '立即安装并重启' }))
    expect(screen.getByText('确认立即安装更新并重启桌面客户端？')).toBeInTheDocument()
    expect(applySpy).not.toHaveBeenCalled()

    fireEvent.click(screen.getByRole('button', { name: '确认安装并重启' }))
    await waitFor(() => expect(applySpy).toHaveBeenCalledTimes(1))
  })
})
