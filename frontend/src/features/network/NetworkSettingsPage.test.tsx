import { MantineProvider } from '@mantine/core'
import { cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { NetworkSettingsPage } from './NetworkSettingsPage'

const mocks = vi.hoisted(() => ({
  getNetworkConfig: vi.fn(),
  updateNetworkConfig: vi.fn(),
}))

vi.mock('../../api/client', () => ({
  api: {
    getNetworkConfig: mocks.getNetworkConfig,
    updateNetworkConfig: mocks.updateNetworkConfig,
  },
}))

vi.mock('@mantine/notifications', () => ({
  notifications: { show: vi.fn() },
}))

beforeEach(() => {
  vi.clearAllMocks()
  mocks.getNetworkConfig.mockResolvedValue({
    public_url: 'https://astrorder.example.com',
    allowed_origins: ['https://astrorder.example.com', 'http://192.168.1.50:30001'],
    local_ip: '192.168.1.50',
    port: 30001,
    token: 'test-token',
  })
})

afterEach(cleanup)

describe('NetworkSettingsPage mobile QR direct-connect card', () => {
  it('renders direct-connect QR code and switches between public URL and LAN URL', async () => {
    render(
      <MantineProvider>
        <NetworkSettingsPage />
      </MantineProvider>,
    )

    expect(await screen.findByText('手机扫码直连星序（iOS App / 移动端）')).toBeInTheDocument()
    await waitFor(() => {
      expect(
        screen.getByLabelText('手机扫码直连二维码：https://astrorder.example.com'),
      ).toBeInTheDocument()
    })

    fireEvent.click(screen.getByText('局域网直连'))
    await waitFor(() => {
      expect(
        screen.getByLabelText('手机扫码直连二维码：http://192.168.1.50:30001'),
      ).toBeInTheDocument()
    })
  })
})
