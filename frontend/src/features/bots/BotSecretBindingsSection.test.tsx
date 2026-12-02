import { MantineProvider } from '@mantine/core'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { api, type BotSummary, type SecretView } from '../../api/client'
import { BotSecretBindingsSection } from './BotSecretBindingsSection'

const secretItem: SecretView = {
  id: 'sec_api1',
  slug: 'pub_api',
  name: '开放平台凭证',
  enabled: true,
  allowed_hosts: ['api.example.com'],
  fields: [
    { key: 'app_id', label: 'App ID', sensitive: false, env_name: 'APP_ID', public_value: 'app123', has_value: true },
    { key: 'app_secret', label: 'App Secret', sensitive: true, env_name: 'APP_SECRET', masked_preview: '••••', has_value: true },
  ],
  created_at: '2026-12-02T07:00:00Z',
  updated_at: '2026-12-02T07:00:00Z',
  bound_bots: [],
}

const sampleBot: BotSummary = {
  id: 'bot_media',
  slug: 'media-pub',
  name: '自媒体双平台发布专员',
  description: '发布抖音/小红书/微信公众号',
  workspace: '/home/luwei/workspace/media',
  default_agent_id: 'antigravity',
  created_at: '2026-12-02T07:00:00Z',
  updated_at: '2026-12-02T07:00:00Z',
  has_agents_md: true,
  skills: [],
  session_count: 0,
  running_count: 0,
  secret_bindings: [],
}

beforeEach(() => {
  vi.stubGlobal('ResizeObserver', class {
    observe() {}
    unobserve() {}
    disconnect() {}
  })
})

afterEach(() => {
  cleanup()
  vi.restoreAllMocks()
  vi.unstubAllGlobals()
})

describe('BotSecretBindingsSection', () => {
  it('binds a vault secret to a bot in L1 zero-exposure mode by default and allows toggling L2', async () => {
    vi.spyOn(api, 'listSecrets').mockResolvedValue({ items: [secretItem] })
    const updateSpy = vi.spyOn(api, 'updateBot').mockResolvedValue({ bot: sampleBot })
    const onUpdated = vi.fn()

    const client = new QueryClient({ defaultOptions: { queries: { retry: false } } })
    const { rerender } = render(
      <MantineProvider env="test">
        <QueryClientProvider client={client}>
          <BotSecretBindingsSection bot={sampleBot} active={true} onUpdated={onUpdated} />
        </QueryClientProvider>
      </MantineProvider>,
    )

    const bindBtn = await screen.findByRole('button', { name: /授权给此 Bot/ })
    fireEvent.click(bindBtn)

    await waitFor(() =>
      expect(updateSpy).toHaveBeenCalledWith('bot_media', {
        secret_bindings: [{ secret_id: 'sec_api1', alias: 'pub_api', allow_env_exec: false }],
      }),
    )
    expect(onUpdated).toHaveBeenCalled()

    const boundBot: BotSummary = {
      ...sampleBot,
      secret_bindings: [{ secret_id: 'sec_api1', alias: 'pub_api', allow_env_exec: false }],
    }
    rerender(
      <MantineProvider env="test">
        <QueryClientProvider client={client}>
          <BotSecretBindingsSection bot={boundBot} active={true} onUpdated={onUpdated} />
        </QueryClientProvider>
      </MantineProvider>,
    )

    expect(screen.getByText('L1 零明文代理（推荐）')).toBeInTheDocument()
    const l2Checkbox = screen.getByRole('checkbox', { name: /允许 L2 受控子进程环境变量注入/ })
    fireEvent.click(l2Checkbox)
    await waitFor(() =>
      expect(updateSpy).toHaveBeenLastCalledWith('bot_media', {
        secret_bindings: [{ secret_id: 'sec_api1', alias: 'pub_api', allow_env_exec: true }],
      }),
    )
  })
})
