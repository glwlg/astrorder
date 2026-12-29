import { cleanup, fireEvent, render, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { MantineProvider } from '@mantine/core'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { MemoryRouter } from 'react-router-dom'
import { afterEach, expect, it, vi } from 'vitest'
import { AgyAccountsPage, CodexAccountsPage, GrokAccountsPage } from './AgyAccountsPage'
import { agyAccountsApi, codexAccountsApi, grokAccountsApi } from './agyAccountsApi'
import { SessionAccountsHoverCard } from './SessionAccountsHoverCard'
import type { Agent, Session } from '../../domain/types'

afterEach(() => {
  cleanup()
  localStorage.clear()
  vi.restoreAllMocks()
})

it('restores AGY quota display for the active account while never probing inactive accounts', async () => {
  HTMLDialogElement.prototype.showModal = function showModal() { this.setAttribute('open', '') }
  HTMLDialogElement.prototype.close = function close() { this.removeAttribute('open') }

  const user = userEvent.setup()
  const agent: Agent = { id: 'agy-wsl', kind: 'antigravity-ssh', name: 'WSL', connection_id: 'wsl', status: 'ready', capabilities: [], limitation: null }
  const session: Session = { id: 's', agent_id: agent.id, connection_id: 'wsl', status: 'idle', title: '', workspace: null, updated_at: '' }
  vi.spyOn(agyAccountsApi, 'targets').mockResolvedValue({ items: [{ id: 'local', name: '本机' }, { id: 'wsl', name: 'WSL' }] })
  vi.spyOn(agyAccountsApi, 'accounts').mockResolvedValue({ items: [{ id: 'a', name: '共享账号' }, { id: 'b', name: '备用账号' }] })
  vi.spyOn(agyAccountsApi, 'targetState').mockImplementation(async env => ({
    current_account_id: env === 'wsl' ? 'a' : '',
    quota_supported: true,
    quota_paused: false,
    quota_current_only: true,
  }))
  const quota = vi.spyOn(agyAccountsApi, 'quota').mockResolvedValue({
    as_of: '2026-12-01T04:00:00Z',
    plan: 'Google AI Pro',
    groups: [{ name: 'Gemini Models', buckets: [{ id: 'w', name: '', window: 'weekly', remaining_fraction: 0.85 }] }],
  })
  render(<MantineProvider env="test"><MemoryRouter initialEntries={['/agent-accounts?environment=wsl']}>
    <QueryClientProvider client={new QueryClient()}>
      <AgyAccountsPage /><SessionAccountsHoverCard link={<a href="/agent-accounts">账号</a>} agent={agent} session={session} />
    </QueryClientProvider>
  </MemoryRouter></MantineProvider>)

  const activeRow = within(await screen.findByRole('row', { name: /共享账号/ }))
  const inactiveRow = within(screen.getByRole('row', { name: /备用账号/ }))
  expect(await activeRow.findByRole('button', { name: '重新应用 共享账号' })).toBeEnabled()
  expect(screen.queryByText('AGY 额度查询已暂停')).not.toBeInTheDocument()
  expect(activeRow.getByRole('button', { name: '刷新 共享账号 的额度' })).toBeEnabled()
  expect(inactiveRow.queryByRole('button', { name: /刷新 备用账号/ })).not.toBeInTheDocument()
  expect(inactiveRow.getByText('仅探测当前在用账号')).toBeVisible()

  // Refresh settings only exposes current-account interval for AGY.
  await user.click(screen.getByRole('button', { name: '刷新设置' }))
  expect(screen.queryByLabelText('全部账号刷新间隔')).not.toBeInTheDocument()
  expect(screen.getByLabelText('当前账号刷新间隔')).toBeVisible()
  await user.click(screen.getByRole('button', { name: '完成' }))

  // Clicking 刷新当前额度 probes ONLY the active account 'a', never 'b'.
  await user.click(screen.getByRole('button', { name: '刷新当前额度' }))
  expect(await activeRow.findByText('85%')).toBeVisible()
  expect(activeRow.getByText('Google AI Pro')).toBeVisible()
  expect(quota.mock.calls.map(([env, id]) => [env, id])).toEqual([['wsl', 'a']])

  // Hover card shows active quota summary and inactive hint without probing 'b'.
  const link = screen.getByRole('link', { name: '账号' })
  await user.hover(link)
  const card = within(await screen.findByRole('list', { name: '当前平台的账号' }))
  expect(screen.getByRole('button', { name: '刷新额度' })).toBeEnabled()
  expect(await card.findByText('85%')).toBeVisible()
  expect(card.getByText('切换后可查看额度')).toBeVisible()
  expect(card.getByRole('button', { name: '切换到 备用账号' })).toBeEnabled()
  await user.click(screen.getByRole('button', { name: '刷新额度' }))
  await waitFor(() => expect(quota).toHaveBeenCalledTimes(2))
  expect(quota.mock.calls.map(([env, id]) => [env, id])).toEqual([['wsl', 'a'], ['wsl', 'a']])
})

it('renders CodexAccountsPage and GrokAccountsPage with platform quotas and delete support', async () => {
  HTMLDialogElement.prototype.showModal = function showModal() { this.setAttribute('open', '') }
  HTMLDialogElement.prototype.close = function close() { this.removeAttribute('open') }

  vi.spyOn(codexAccountsApi, 'targets').mockResolvedValue({ items: [{ id: 'local', name: 'Codex · 本机' }] })
  vi.spyOn(codexAccountsApi, 'targetState').mockResolvedValue({ current_account_id: 'cx-1', quota_supported: true })
  vi.spyOn(codexAccountsApi, 'accounts').mockResolvedValue({
    items: [
      { id: 'cx-1', name: '主力 Codex', email: 'codex@example.com' },
      { id: 'cx-2', name: '备用 Codex' },
    ],
  })
  vi.spyOn(codexAccountsApi, 'quota').mockResolvedValue({
    plan: 'ChatGPT Plus',
    as_of: '2026-11-26T02:00:00Z',
    groups: [{ name: 'Codex', buckets: [{ id: '5h', name: '5 小时', window: '5h', remaining_fraction: 0.96, reset_at: Date.parse('2026-11-26T07:00:00Z') }] }],
  })
  const delCodex = vi.spyOn(codexAccountsApi, 'deleteAccount').mockResolvedValue({ deleted: true, account_id: 'cx-2' })

  render(<MantineProvider env="test"><MemoryRouter><QueryClientProvider client={new QueryClient()}>
    <CodexAccountsPage />
  </QueryClientProvider></MemoryRouter></MantineProvider>)

  const row = within(await screen.findByRole('row', { name: /主力 Codex/ }))
  expect(row.getByText('codex@example.com')).toBeVisible()
  fireEvent.click(row.getByRole('button', { name: '刷新 主力 Codex 的额度' }))
  expect(await row.findByText('96%')).toBeVisible()
  expect(row.getByText('ChatGPT Plus')).toBeVisible()

  const spareRow = within(screen.getByRole('row', { name: /备用 Codex/ }))
  fireEvent.click(spareRow.getByRole('button', { name: '删除 备用 Codex' }))
  fireEvent.click(await screen.findByRole('button', { name: '确认删除' }))
  await waitFor(() => expect(delCodex).toHaveBeenCalledWith('cx-2'))

  cleanup()

  vi.spyOn(grokAccountsApi, 'targets').mockResolvedValue({ items: [{ id: 'local', name: 'Grok · 本机' }] })
  vi.spyOn(grokAccountsApi, 'targetState').mockResolvedValue({ current_account_id: 'gk-1', quota_supported: true })
  vi.spyOn(grokAccountsApi, 'accounts').mockResolvedValue({ items: [{ id: 'gk-1', name: 'Grok 主号' }] })
  vi.spyOn(grokAccountsApi, 'quota').mockResolvedValue({
    plan: 'SuperGrok',
    detail: '已认证（xai@example.com）',
    as_of: '2026-11-26T02:00:00Z',
    groups: [],
  })

  render(<MantineProvider env="test"><MemoryRouter><QueryClientProvider client={new QueryClient()}>
    <GrokAccountsPage />
  </QueryClientProvider></MemoryRouter></MantineProvider>)

  const grokRow = within(await screen.findByRole('row', { name: /Grok 主号/ }))
  fireEvent.click(grokRow.getByRole('button', { name: '刷新 Grok 主号 的额度' }))
  expect(await grokRow.findByText('SuperGrok')).toBeVisible()
  expect(grokRow.getByText('已认证（xai@example.com）')).toBeVisible()
})

it('still allows switching AGY accounts when probing the broken current account fails', async () => {
  HTMLDialogElement.prototype.showModal = function showModal() { this.setAttribute('open', '') }
  HTMLDialogElement.prototype.close = function close() { this.removeAttribute('open') }

  vi.spyOn(agyAccountsApi, 'targets').mockResolvedValue({ items: [{ id: 'debian', name: 'AGY · Debian' }] })
  vi.spyOn(agyAccountsApi, 'accounts').mockResolvedValue({
    items: [
      { id: 'acc-1', name: 'anixitesu' },
      { id: 'acc-2', name: 'guojuzi1994' },
    ],
  })
  vi.spyOn(agyAccountsApi, 'targetState').mockRejectedValue(new Error('当前账号凭证已失效'))
  const switchSpy = vi.spyOn(agyAccountsApi, 'switch').mockResolvedValue({ account_id: 'acc-1', restarted: true })

  render(<MantineProvider env="test"><MemoryRouter initialEntries={['/agent-accounts?environment=debian']}>
    <QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}>
      <AgyAccountsPage />
    </QueryClientProvider>
  </MemoryRouter></MantineProvider>)

  const row = within(await screen.findByRole('row', { name: /anixitesu/ }))
  fireEvent.click(row.getByRole('button', { name: '切换到 anixitesu' }))
  fireEvent.click(await screen.findByRole('button', { name: '确认切换' }))
  await waitFor(() => expect(switchSpy).toHaveBeenCalledWith('debian', 'acc-1', false))
})

it('supports manual single-account refresh for inactive AGY accounts and account deletion on Linux/WSL targets', async () => {
  HTMLDialogElement.prototype.showModal = function showModal() { this.setAttribute('open', '') }
  HTMLDialogElement.prototype.close = function close() { this.removeAttribute('open') }

  const user = userEvent.setup()
  let saved = [
    { id: 'acc-1', name: 'anixitesu' },
    { id: 'acc-2', name: 'guojuzi1994' },
  ]
  localStorage.setItem('astrorder:agy-quota:v2:acc-2', JSON.stringify({
    as_of: '2026-11-27T12:06:00Z',
    plan: 'Google AI Pro',
    groups: [{ name: 'Gemini Models', buckets: [{ id: '5h', name: '', window: 'five_hour', remaining_fraction: 1 }] }],
  }))
  vi.spyOn(agyAccountsApi, 'targets').mockResolvedValue({ items: [{ id: 'wsl', name: 'AGY · WSL' }] })
  vi.spyOn(agyAccountsApi, 'accounts').mockImplementation(async () => ({ items: [...saved] }))
  vi.spyOn(agyAccountsApi, 'targetState').mockResolvedValue({
    current_account_id: 'acc-1',
    quota_supported: true,
    isolated_quota_supported: true,
    quota_paused: false,
    quota_current_only: true,
  })
  const quotaSpy = vi.spyOn(agyAccountsApi, 'quota').mockImplementation(async (_env, id) => ({
    as_of: '2026-12-21T02:40:00Z',
    plan: id === 'acc-2' ? 'Google AI Ultra' : 'Google AI Pro',
    groups: [{ name: 'Gemini Models', buckets: [{ id: '5h', name: '', window: 'five_hour', remaining_fraction: id === 'acc-2' ? 0.64 : 0.95 }] }],
  }))
  const deleteSpy = vi.spyOn(agyAccountsApi, 'deleteAccount').mockImplementation(async id => {
    saved = saved.filter(item => item.id !== id)
    return { deleted: true, account_id: id }
  })

  render(<MantineProvider env="test"><MemoryRouter initialEntries={['/agent-accounts?environment=wsl']}>
    <QueryClientProvider client={new QueryClient()}>
      <AgyAccountsPage />
    </QueryClientProvider>
  </MemoryRouter></MantineProvider>)

  const activeRow = within(await screen.findByRole('row', { name: /anixitesu/ }))
  const inactiveRow = within(screen.getByRole('row', { name: /guojuzi1994/ }))

  // Top toolbar bulk refresh still probes ONLY the active account.
  await user.click(screen.getByRole('button', { name: '刷新当前额度' }))
  expect(await activeRow.findByText('95%')).toBeVisible()
  expect(quotaSpy.mock.calls.map(([env, id, , opts]) => [env, id, opts])).toEqual([
    ['wsl', 'acc-1', { fresh: true }],
  ])

  // Inactive account row exposes individual refresh button when isolated_quota_supported=true.
  const inactiveRefresh = inactiveRow.getByRole('button', { name: '刷新 guojuzi1994 的额度' })
  expect(inactiveRefresh).toBeEnabled()
  await user.click(inactiveRefresh)
  expect(await inactiveRow.findByText('64%')).toBeVisible()
  expect(inactiveRow.getByText('Google AI Ultra')).toBeVisible()
  expect(quotaSpy.mock.calls.map(([env, id, , opts]) => [env, id, opts])).toEqual([
    ['wsl', 'acc-1', { fresh: true }],
    ['wsl', 'acc-2', { fresh: true, manual: true }],
  ])

  // Delete button works on AGY accounts and cleans up the cached localStorage snapshot.
  await user.click(inactiveRow.getByRole('button', { name: '删除 guojuzi1994' }))
  expect(await screen.findByRole('button', { name: '取消' })).toHaveFocus()
  await user.click(screen.getByRole('button', { name: '确认删除' }))
  await waitFor(() => expect(deleteSpy).toHaveBeenCalledWith('acc-2'))
  await waitFor(() => expect(screen.queryByRole('row', { name: /guojuzi1994/ })).not.toBeInTheDocument())
  expect(localStorage.getItem('astrorder:agy-quota:v2:acc-2')).toBeNull()
})
