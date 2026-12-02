import { MantineProvider } from '@mantine/core'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { cleanup, fireEvent, render, screen, waitFor, within } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { api, type SecretView } from '../../api/client'
import { SecretsSettingsPage } from './SecretsSettingsPage'

const sampleSecret: SecretView = {
  id: 'sec_api01',
  slug: 'open_api',
  name: '开放平台凭证',
  description: '通用加密键值组',
  enabled: true,
  allowed_hosts: ['api.example.com'],
  fields: [
    { key: 'app_id', label: 'App ID', sensitive: false, env_name: 'APP_ID', public_value: 'app_123456', has_value: true },
    { key: 'app_secret', label: 'App Secret', sensitive: true, env_name: 'APP_SECRET', masked_preview: 'abcd••••••wxyz', has_value: true },
  ],
  token_exchange: {
    url: 'https://api.example.com/oauth/token',
    method: 'POST',
    content_type: 'json',
    body_template: '{"appid":"{{secret:app_id}}","secret":"{{secret:app_secret}}"}',
    token_path: 'access_token',
    expires_in_path: 'expires_in',
    inject_in: 'query',
    inject_name: 'access_token',
  },
  created_at: '2026-12-02T07:00:00Z',
  updated_at: '2026-12-02T07:00:00Z',
  bound_bots: [
    { bot_id: 'bot_pub', bot_name: '发布专才 Bot', bot_slug: 'publisher', alias: 'open_api', allow_env_exec: false },
  ],
}

function renderPage() {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } })
  return render(
    <MantineProvider env="test">
      <QueryClientProvider client={client}>
        <SecretsSettingsPage />
      </QueryClientProvider>
    </MantineProvider>,
  )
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

describe('SecretsSettingsPage', () => {
  it('renders platform-agnostic masked secrets, bound bots, audit log, and runs verification', async () => {
    vi.spyOn(api, 'listSecrets').mockResolvedValue({ items: [sampleSecret] })
    vi.spyOn(api, 'listSecretAudit').mockResolvedValue({
      items: [
        {
          id: 'aud_1',
          timestamp: '2026-12-02T07:10:00Z',
          secret_id: 'sec_api01',
          secret_name: '开放平台凭证',
          alias: 'open_api',
          action: 'http',
          bot_id: 'bot_pub',
          bot_name: '发布专才 Bot',
          target: 'POST api.example.com/v1/posts',
          allowed: true,
          status: 'ok',
          detail: 'HTTP 200',
        },
      ],
    })
    const testSpy = vi.spyOn(api, 'testSecret').mockResolvedValue({
      ok: true,
      message: '短期令牌换取测试通过（有效时长约 7200 秒）',
      expires_in: 7200,
    })

    renderPage()

    expect(await screen.findByText('开放平台凭证')).toBeInTheDocument()
    expect(screen.getByText('app_123456')).toBeInTheDocument()
    expect(screen.getByText('abcd••••••wxyz')).toBeInTheDocument()
    expect(screen.getByText('已配置令牌换取')).toBeInTheDocument()
    expect(screen.getByText(/发布专才 Bot \(open_api · L1 零明文\)/)).toBeInTheDocument()
    expect(screen.getByText('POST api.example.com/v1/posts')).toBeInTheDocument()

    fireEvent.click(screen.getByRole('button', { name: '测试换取' }))
    await waitFor(() => expect(testSpy).toHaveBeenCalledWith('sec_api01'))
    expect(await screen.findByText(/短期令牌换取测试通过/)).toBeInTheDocument()
  })

  it('creates a generic secret via modal form with deferred validation and optional declarative token rule', async () => {
    vi.spyOn(api, 'listSecrets').mockResolvedValue({ items: [] })
    vi.spyOn(api, 'listSecretAudit').mockResolvedValue({ items: [] })
    const createSpy = vi.spyOn(api, 'createSecret').mockResolvedValue(sampleSecret)

    renderPage()
    fireEvent.click((await screen.findAllByRole('button', { name: '新建密钥' }))[0])

    const dialog = await screen.findByRole('dialog', { name: '新建密钥' })
    fireEvent.click(within(dialog).getByRole('button', { name: '加密保存密钥' }))
    expect(await within(dialog).findByText(/请输入密钥名称/)).toBeInTheDocument()
    expect(createSpy).not.toHaveBeenCalled()

    fireEvent.change(within(dialog).getByLabelText(/密钥名称/), { target: { value: '通用发布密钥' } })
    fireEvent.change(within(dialog).getByLabelText(/允许访问的目标域名白名单/), { target: { value: 'api.example.com' } })
    fireEvent.change(within(dialog).getByPlaceholderText(/输入敏感密钥/), { target: { value: 'sk_test_123456' } })

    fireEvent.click(within(dialog).getByRole('button', { name: '加密保存密钥' }))
    await waitFor(() =>
      expect(createSpy).toHaveBeenCalledWith(
        expect.objectContaining({
          name: '通用发布密钥',
          allowed_hosts: ['api.example.com'],
        }),
      ),
    )
  })

  it('dynamically renders plugin-contributed secret providers only when enabled plugins provide them', async () => {
    vi.spyOn(api, 'listSecrets').mockResolvedValue({
      items: [],
      providers: [
        {
          id: 'acme-sdk',
          plugin_id: 'acme-secret-plugin',
          plugin_name: 'Acme 适配插件',
          name: 'Acme 开放平台（插件）',
          description: '由插件注入的字段模板与令牌换取规则',
          default_slug: 'acme_api',
          default_allowed_hosts: ['api.acme.example'],
          fields: [
            { key: 'client_id', label: 'Client ID', sensitive: false, env_name: 'ACME_CLIENT_ID', required: true },
            { key: 'client_secret', label: 'Client Secret', sensitive: true, env_name: 'ACME_CLIENT_SECRET', required: true },
          ],
          token_exchange: {
            url: 'https://api.acme.example/oauth/token',
            method: 'POST',
            content_type: 'json',
            body_template: '{"client_id":"{{secret:client_id}}","client_secret":"{{secret:client_secret}}"}',
            token_path: 'access_token',
            expires_in_path: 'expires_in',
            inject_in: 'header_bearer',
          },
        },
      ],
    })
    vi.spyOn(api, 'listSecretAudit').mockResolvedValue({ items: [] })
    const createSpy = vi.spyOn(api, 'createSecret').mockResolvedValue(sampleSecret)

    renderPage()
    fireEvent.click((await screen.findAllByRole('button', { name: '新建密钥' }))[0])

    const dialog = await screen.findByRole('dialog', { name: '新建密钥' })
    const providerOption = await within(dialog).findByText('Acme 开放平台（插件）')
    fireEvent.click(providerOption)

    // Pre-filled fields & host from plugin provider
    expect((within(dialog).getByLabelText(/允许访问的目标域名白名单/) as HTMLInputElement).value).toBe('api.acme.example')

    fireEvent.change(within(dialog).getByLabelText(/密钥名称/), { target: { value: '主 Acme 账号' } })
    fireEvent.change(within(dialog).getByLabelText(/字段值（非敏感/), { target: { value: 'cli_001' } })
    fireEvent.change(within(dialog).getByLabelText(/密钥值（本机加密存储/), { target: { value: 'sec_999' } })

    fireEvent.click(within(dialog).getByRole('button', { name: '加密保存密钥' }))
    await waitFor(() =>
      expect(createSpy).toHaveBeenCalledWith(
        expect.objectContaining({
          name: '主 Acme 账号',
          provider_id: 'acme-sdk',
          allowed_hosts: ['api.acme.example'],
        }),
      ),
    )
  })
})
