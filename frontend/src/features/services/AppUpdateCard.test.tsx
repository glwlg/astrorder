import { MantineProvider } from '@mantine/core'
import { cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react'
import { afterEach, describe, expect, it, vi } from 'vitest'
import { api, type AppUpdateStatusResponse } from '../../api/client'
import { useMeetingSessionStore } from '../meetings/meetingSessionStore'
import { AppUpdateCard, parseReleaseNotes } from './AppUpdateCard'

vi.mock('@mantine/notifications', () => ({
  notifications: {
    show: vi.fn(),
  },
}))

function mockStatus(overrides: Partial<AppUpdateStatusResponse> = {}): AppUpdateStatusResponse {
  return {
    current_version: '0.1.1',
    commit: '7bf30c5',
    build_date: '2026-12-01T11:31:37Z',
    platform: 'windows',
    arch: 'amd64',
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
  useMeetingSessionStore.getState()._resetForTests()
  vi.restoreAllMocks()
})

describe('parseReleaseNotes', () => {
  it('extracts GitHub Full Changelog compare link cleanly from markdown body', () => {
    const parsed = parseReleaseNotes(
      '## 更新内容\n- 修复 **Windows** 升级 (`37ac6d8`)\n\n**Full Changelog**: https://github.com/glwlg/astrorder/compare/v0.1.1...v0.1.2',
    )
    expect(parsed.markdown).toBe('## 更新内容\n- 修复 **Windows** 升级 (`37ac6d8`)')
    expect(parsed.compareUrl).toBe('https://github.com/glwlg/astrorder/compare/v0.1.1...v0.1.2')
    expect(parsed.compareLabel).toBe('v0.1.1 → v0.1.2')
  })

  it('handles notes that only contain Full Changelog URL', () => {
    const parsed = parseReleaseNotes(
      '**Full Changelog**: https://github.com/glwlg/astrorder/compare/v0.1.1...v0.1.2',
    )
    expect(parsed.markdown).toBe('')
    expect(parsed.compareUrl).toBe('https://github.com/glwlg/astrorder/compare/v0.1.1...v0.1.2')
    expect(parsed.compareLabel).toBe('v0.1.1 → v0.1.2')
  })
})

describe('AppUpdateCard', () => {
  it('renders formatted markdown release notes with compare chip and auto-reloads PWA once updated server returns', async () => {
    vi.spyOn(api, 'getAppUpdateStatus').mockResolvedValueOnce(mockStatus())
    const readyStatus = mockStatus({
      update_available: true,
      release: {
        tag: 'v0.1.2',
        version: '0.1.2',
        name: 'Astrorder v0.1.2',
        notes: '## 更新内容\n- **修复** Windows Job Object 启动与 `installer.nsi` 关闭逻辑\n\n**Full Changelog**: https://github.com/glwlg/astrorder/compare/v0.1.1...v0.1.2',
        html_url: 'https://github.com/glwlg/astrorder/releases/tag/v0.1.2',
        published_at: '2026-12-01T12:09:58Z',
        prerelease: false,
        asset: {
          filename: 'Astrorder-Setup-0.1.2.exe',
          url: 'https://github.com/glwlg/astrorder/releases/download/v0.1.2/Astrorder-Setup-0.1.2.exe',
          sha256: 'aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa',
          size: 115 * 1024 * 1024,
          kind: 'nsis',
          platform: 'windows',
          arch: 'amd64',
        },
      },
      download: {
        state: 'ready',
        version: '0.1.2',
        filename: 'Astrorder-Setup-0.1.2.exe',
        file_path: 'C:\\Users\\luwei\\AppData\\Local\\Astrorder\\updates\\0.1.2\\Astrorder-Setup-0.1.2.exe',
        sha256: 'aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa',
        downloaded_bytes: 115 * 1024 * 1024,
        total_bytes: 115 * 1024 * 1024,
        percent: 100,
      },
      daemon_update_pending: true,
    })
    const checkSpy = vi.spyOn(api, 'checkAppUpdate').mockResolvedValueOnce(readyStatus)
    const applySpy = vi.spyOn(api, 'applyAppUpdate').mockResolvedValueOnce({
      ...readyStatus,
      download: { ...readyStatus.download, state: 'applying' },
    })

    // Simulate server going offline briefly during NSIS upgrade, then coming back on v0.1.2.
    const fetchSpy = vi
      .spyOn(globalThis, 'fetch')
      .mockRejectedValueOnce(new TypeError('Failed to fetch'))
      .mockResolvedValueOnce(
        new Response(JSON.stringify({ status: 'ok', version: '0.1.2' }), {
          status: 200,
          headers: { 'Content-Type': 'application/json' },
        }),
      )

    const onTriggerReload = vi.fn().mockResolvedValue(undefined)

    render(
      <MantineProvider>
        <AppUpdateCard
          healthPollInitialDelayMs={10}
          healthPollIntervalMs={10}
          onTriggerReload={onTriggerReload}
        />
      </MantineProvider>,
    )

    await waitFor(() => expect(screen.getByText('v0.1.1')).toBeInTheDocument())
    expect(screen.getByText('Windows · amd64')).toBeInTheDocument()

    fireEvent.click(screen.getByRole('button', { name: '检查更新' }))
    await waitFor(() => expect(screen.getByText('发现新版本 v0.1.2')).toBeInTheDocument())
    expect(checkSpy).toHaveBeenCalledTimes(1)
    expect(screen.getByText('检测到已暂存的小内核更新')).toBeInTheDocument()

    // Markdown rendered cleanly without raw ** syntax and with structured compare button
    expect(screen.getByTestId('release-notes-box')).toBeInTheDocument()
    expect(screen.queryByText(/\*\*Full Changelog\*\*/)).toBeNull()
    expect(screen.getByRole('button', { name: /提交对比 v0\.1\.1 → v0\.1\.2/ })).toBeInTheDocument()
    expect(screen.getByText('installer.nsi')).toBeInTheDocument()

    fireEvent.click(screen.getByRole('button', { name: '立即安装并重启' }))
    expect(screen.getByText('确认立即安装更新并重启桌面客户端？')).toBeInTheDocument()
    expect(applySpy).not.toHaveBeenCalled()

    fireEvent.click(screen.getByRole('button', { name: '确认安装并重启' }))
    await waitFor(() => expect(applySpy).toHaveBeenCalledTimes(1))

    // Wait for /health offline -> v0.1.2 recovery -> automatic PWA reload trigger
    await waitFor(
      () => {
        expect(onTriggerReload).toHaveBeenCalledTimes(1)
      },
      { timeout: 3000 },
    )
    expect(fetchSpy).toHaveBeenCalledTimes(2)
  })

  it('skips automatic reload after server upgrade when a meeting recording is active and allows manual refresh', async () => {
    const applyingStatus = mockStatus({
      update_available: true,
      release: {
        tag: 'v0.1.2',
        version: '0.1.2',
        name: 'Astrorder v0.1.2',
        notes: '## 更新内容\n- 修复录音期间误刷新',
        html_url: 'https://github.com/glwlg/astrorder/releases/tag/v0.1.2',
        published_at: '2026-12-01T12:09:58Z',
        prerelease: false,
        asset: null,
      },
      download: {
        state: 'applying',
        version: '0.1.2',
        downloaded_bytes: 100,
        total_bytes: 100,
        percent: 100,
      },
    })
    vi.spyOn(api, 'getAppUpdateStatus').mockResolvedValueOnce(applyingStatus)
    vi.spyOn(globalThis, 'fetch').mockResolvedValueOnce(
      new Response(JSON.stringify({ status: 'ok', version: '0.1.2' }), {
        status: 200,
        headers: { 'Content-Type': 'application/json' },
      }),
    )

    useMeetingSessionStore.setState({ recordState: 'recording' })
    const onTriggerReload = vi.fn().mockResolvedValue(undefined)

    render(
      <MantineProvider>
        <AppUpdateCard
          healthPollInitialDelayMs={10}
          healthPollIntervalMs={10}
          onTriggerReload={onTriggerReload}
        />
      </MantineProvider>,
    )

    await waitFor(
      () => {
        expect(screen.getByTestId('update-deferred-alert')).toBeInTheDocument()
      },
      { timeout: 3000 },
    )
    expect(screen.queryByTestId('update-restarting-alert')).toBeNull()
    expect(onTriggerReload).not.toHaveBeenCalled()

    // Explicit manual refresh click still reloads when user chooses to do so
    fireEvent.click(screen.getByRole('button', { name: '立即刷新页面' }))
    await waitFor(() => {
      expect(onTriggerReload).toHaveBeenCalledTimes(1)
    })
  })
})
