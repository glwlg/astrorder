import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react'
import { MantineProvider } from '@mantine/core'
import { ImageLightbox } from './ImageLightbox'
import { MobileMessageMenu } from '../features/mobile/MobileMessageMenu'
import { useExtensionStore } from '../features/extensions/extensionStore'
import { resetImShareCache } from '../features/imShare/channelShare'
import type { PluginView } from '../api/extensions'

const mockApiFetch = vi.fn()

vi.mock('../api/client', async () => {
  const actual = await vi.importActual<typeof import('../api/client')>('../api/client')
  return {
    ...actual,
    authenticatedApiFetch: (...args: unknown[]) => mockApiFetch(...args),
  }
})

function seedImBridgePlugin(enabled: boolean) {
  useExtensionStore.setState({
    hydrated: true,
    items: [
      {
        id: 'im-bridge',
        name: '消息通道',
        version: '1.0.0',
        category: 'workspace',
        source: 'builtin',
        enabled,
        default_enabled: true,
        permissions: [],
        granted_permissions: [],
        pending_permissions: [],
        permissions_granted: true,
        runtime_state: 'builtin',
        backend_type: 'builtin',
        signature_verified: true,
        settings: { mode: 'custom_ui' },
        contributes: {},
      } as PluginView,
    ],
  })
}

beforeEach(() => {
  vi.clearAllMocks()
  resetImShareCache()
})

afterEach(() => {
  cleanup()
  useExtensionStore.getState().reset()
  resetImShareCache()
})

describe('Universal IM channel forwarding', () => {
  it('hides share button in ImageLightbox when im-bridge is disabled', () => {
    seedImBridgePlugin(false)
    render(
      <MantineProvider>
        <ImageLightbox src="data:image/png;base64,iVBORw0KGgo=" onClose={vi.fn()} />
      </MantineProvider>,
    )
    expect(screen.queryByRole('button', { name: '发送到微信 / 钉钉 / Telegram' })).toBeNull()
  })

  it('opens in-dialog share sheet in ImageLightbox and forwards image source_url to WeChat', async () => {
    seedImBridgePlugin(true)
    mockApiFetch.mockImplementation(async (url: string) => {
      if (url === '/api/v1/ext/im-bridge/share-targets') {
        return new Response(
          JSON.stringify({
            targets: [
              { channel: 'wechat', label: '发到微信', short_label: '微信', enabled: true, configured: true, ready: true, state: 'connected', context_primed: true },
              { channel: 'dingtalk', label: '发到钉钉', short_label: '钉钉', enabled: true, configured: true, ready: true, state: 'connected' },
            ],
          }),
          { status: 200, headers: { 'Content-Type': 'application/json' } },
        )
      }
      if (url === '/api/v1/ext/im-bridge/send') {
        return new Response(
          JSON.stringify({ ok: true, kind: 'image', deliveries: [{ channel: 'wechat', target: 'alice@im.wechat', ok: true }] }),
          { status: 200, headers: { 'Content-Type': 'application/json' } },
        )
      }
      return new Response(new Blob(['png'], { type: 'image/png' }), { status: 200 })
    })

    render(
      <MantineProvider>
        <ImageLightbox src="/api/v1/files/raw?path=%2Ftmp%2Fqr.png" onClose={vi.fn()} />
      </MantineProvider>,
    )

    const sendBtn = screen.getByRole('button', { name: '发送到微信 / 钉钉 / Telegram' })
    fireEvent.click(sendBtn)

    const wxBtn = await screen.findByRole('menuitem', { name: /发到微信/ })
    expect(screen.getByRole('menuitem', { name: /发到钉钉/ })).toBeTruthy()
    fireEvent.click(wxBtn)

    await waitFor(() => {
      const sendCall = mockApiFetch.mock.calls.find(([u]) => u === '/api/v1/ext/im-bridge/send')
      expect(sendCall).toBeTruthy()
      const init = sendCall![1] as RequestInit
      const parsed = JSON.parse(String(init.body))
      expect(parsed.channel).toBe('wechat')
      expect(parsed.kind).toBe('image')
      expect(parsed.source_url).toBe('/api/v1/files/raw?path=%2Ftmp%2Fqr.png')
    })
  })

  it('offers one-tap 发到微信 in MobileMessageMenu when long-pressing an image with one channel configured', async () => {
    seedImBridgePlugin(true)
    mockApiFetch.mockImplementation(async (url: string) => {
      if (url === '/api/v1/ext/im-bridge/share-targets') {
        return new Response(
          JSON.stringify({
            targets: [
              { channel: 'wechat', label: '发到微信', short_label: '微信', enabled: true, configured: true, ready: true, state: 'connected', context_primed: true },
            ],
          }),
          { status: 200, headers: { 'Content-Type': 'application/json' } },
        )
      }
      return new Response(
        JSON.stringify({ ok: true, kind: 'image', deliveries: [{ channel: 'wechat', ok: true }] }),
        { status: 200, headers: { 'Content-Type': 'application/json' } },
      )
    })

    const el = document.createElement('article')
    document.body.appendChild(el)
    const onClose = vi.fn()

    render(
      <MantineProvider>
        <MobileMessageMenu
          anchor={{
            text: '',
            x: 120,
            y: 240,
            element: el,
            shareLabel: '发图',
            share: {
              kind: 'image',
              sourceUrl: '/api/v1/attachments/att-99',
              fileName: 'qr.png',
            },
          }}
          onClose={onClose}
          onCopy={vi.fn()}
          onQuote={vi.fn()}
        />
      </MantineProvider>,
    )

    const oneTapWeChat = await screen.findByRole('menuitem', { name: '发到微信' })
    fireEvent.click(oneTapWeChat)

    await waitFor(() => {
      expect(onClose).toHaveBeenCalled()
      const sendCall = mockApiFetch.mock.calls.find(([u]) => u === '/api/v1/ext/im-bridge/send')
      expect(sendCall).toBeTruthy()
      const parsed = JSON.parse(String((sendCall![1] as RequestInit).body))
      expect(parsed.channel).toBe('wechat')
      expect(parsed.source_url).toBe('/api/v1/attachments/att-99')
    })

    el.remove()
  })
})
