import { MantineProvider } from '@mantine/core'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { act, render, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, expect, it, vi } from 'vitest'
import type { Agent, Session } from '../../domain/types'
import { SessionAccountsHoverCard } from './SessionAccountsHoverCard'
import { agyAccountsApi, codexAccountsApi, grokAccountsApi } from './agyAccountsApi'

const agent: Agent = { id: 'dev-agy', kind: 'antigravity-ssh', name: 'AGY · 开发机', connection_id: 'dev', status: 'ready', capabilities: [], limitation: null }
const session: Session = { id: 'chat', title: '会话', agent_id: agent.id, connection_id: 'dev', status: 'idle', workspace: null, updated_at: '' }
const codexAgent: Agent = { id: 'dev-codex', kind: 'codex-ssh', name: 'Codex · 开发机', connection_id: 'dev', status: 'ready', capabilities: [], limitation: null }
const codexSession: Session = { id: 'chat-codex', title: '会话', agent_id: codexAgent.id, connection_id: 'dev', status: 'idle', workspace: null, updated_at: '' }

function preview(owner: Agent, selected: Session) {
  return render(<MantineProvider env="test"><QueryClientProvider client={new QueryClient()}>
    <SessionAccountsHoverCard link={<a href="/agent-accounts">账号</a>} agent={owner} session={selected} />
  </QueryClientProvider></MantineProvider>)
}
afterEach(() => { localStorage.clear(); vi.restoreAllMocks() })

it.each(['state', 'quota'])('finishes a manual Codex refresh when the card closes during the %s read', async phase => {
  const user = userEvent.setup()
  const old = { as_of: '2026-11-21T04:00:00Z', groups: [{ name: 'Codex', buckets: [
    { id: 'w', name: 'Week', window: 'weekly', remaining_fraction: .011 },
  ] }] }
  const fresh = { ...old, as_of: '2026-11-21T14:18:00Z', groups: [{ ...old.groups[0],
    buckets: [{ ...old.groups[0].buckets[0], remaining_fraction: 1 }] }] }
  const key = 'astrorder:account-quota:v1:codex:a'
  localStorage.setItem(key, JSON.stringify(old))
  vi.spyOn(codexAccountsApi, 'accounts').mockResolvedValue({ items: [{ id: 'a', name: '工作账号' }] })
  let finish!: () => void
  const gate = new Promise<void>(resolve => { finish = resolve })
  const state = { current_account_id: 'a', quota_supported: true }
  const stateRead = vi.spyOn(codexAccountsApi, 'targetState').mockResolvedValueOnce(state)
    .mockImplementation(async () => { if (phase === 'state') await gate; return state })
  const quotaRead = vi.spyOn(codexAccountsApi, 'quota').mockImplementation(async () => {
    if (phase === 'quota') await gate
    return fresh
  })

  preview(codexAgent, codexSession)
  const link = screen.getByRole('link', { name: '账号' })
  await user.hover(link)
  await screen.findByText('1.1%')
  await user.click(screen.getByRole('button', { name: '刷新额度' }))
  await waitFor(() => phase === 'state' ? expect(stateRead).toHaveBeenCalledTimes(2) : expect(quotaRead).toHaveBeenCalledTimes(1))
  await user.hover(document.body)
  await waitFor(() => expect(screen.queryByRole('list', { name: '当前平台的账号' })).not.toBeInTheDocument())
  await act(async () => { finish(); await gate })
  await waitFor(() => expect(JSON.parse(localStorage.getItem(key)!)).toEqual(fresh))
  await user.hover(link)
  expect(await screen.findByText('100%')).toBeVisible()
  expect(quotaRead).toHaveBeenCalledTimes(1)
})

it('refreshes only the active AGY account on hover while preserving cached snapshots and quick switching', async () => {
  const user = userEvent.setup()
  let active = 'a'
  vi.spyOn(agyAccountsApi, 'accounts').mockResolvedValue({ items: [{ id: 'a', name: '主账号' }, { id: 'b', name: '备用' }] })
  vi.spyOn(agyAccountsApi, 'targetState').mockImplementation(async () => ({
    current_account_id: active,
    quota_supported: true,
    quota_paused: false,
    quota_current_only: true,
  }))
  const quota = vi.spyOn(agyAccountsApi, 'quota').mockResolvedValue({
    as_of: '2026-12-01T04:00:00Z',
    plan: 'Google AI Pro',
    groups: [{ name: 'Gemini Models', buckets: [{ id: '5h', name: '', window: 'five_hour', remaining_fraction: 0.76 }] }],
  })
  const apply = vi.spyOn(agyAccountsApi, 'switch').mockImplementation(async (_, id) => { active = id; return { account_id: id, restarted: true } })
  localStorage.setItem('astrorder:agy-quota:v2:b', JSON.stringify({
    as_of: '2026-11-21T04:00:00Z',
    groups: [{ name: 'Gemini Models', buckets: [{ id: '5h', name: '', window: 'five_hour', remaining_fraction: 0.91 }] }],
  }))
  preview(agent, session)
  expect(agyAccountsApi.accounts).not.toHaveBeenCalled()
  await user.hover(screen.getByRole('link', { name: '账号' }))
  const list = await screen.findByRole('list', { name: '当前平台的账号' })
  expect(await within(list).findAllByRole('listitem')).toHaveLength(2)
  expect(screen.getByText('Antigravity 额度')).toBeVisible()
  expect(within(list).getByText('91%')).toBeVisible()
  expect(quota).not.toHaveBeenCalled()
  expect(apply).not.toHaveBeenCalled()

  // Manual refresh probes ONLY the currently active account 'a', never inactive 'b'.
  await user.click(screen.getByRole('button', { name: '刷新额度' }))
  expect(await within(list).findByText('76%')).toBeVisible()
  expect(quota.mock.calls.map(([env, id]) => [env, id])).toEqual([['dev', 'a']])

  // Switching account works cleanly without forcing.
  await user.click(within(list).getByRole('button', { name: '切换到 备用' }))
  await waitFor(() => expect(apply).toHaveBeenCalledExactlyOnceWith('dev', 'b', false))
  await waitFor(() => expect(within(list).getByText('备用').closest('li')).toHaveTextContent('当前使用'))
})

it('shows the session platform without loading accounts on an unsupported Hermes session', async () => {
  const user = userEvent.setup()
  const accounts = vi.spyOn(agyAccountsApi, 'accounts')
  preview({ ...agent, kind: 'hermes' }, session)
  await user.hover(screen.getByRole('link', { name: '账号' }))
  expect(await screen.findByText('Hermes 尚未接入账号管理。')).toBeVisible()
  expect(accounts).not.toHaveBeenCalled()
})

it('loads Codex accounts, quota with reset times, and switches via codexAccountsApi on a Codex session', async () => {
  const user = userEvent.setup()
  const agySpy = vi.spyOn(agyAccountsApi, 'accounts')
  const resetMs = Date.parse('2026-11-26T08:00:00Z')
  let active = 'c1'
  vi.spyOn(codexAccountsApi, 'accounts').mockResolvedValue({
    items: [
      { id: 'c1', name: 'Codex 主力', email: 'main@example.com' },
      { id: 'c2', name: 'Codex 备用' },
    ],
  })
  vi.spyOn(codexAccountsApi, 'targetState').mockImplementation(async () => ({ current_account_id: active, quota_supported: true }))
  vi.spyOn(codexAccountsApi, 'quota').mockResolvedValue({
    as_of: '2026-11-26T02:00:00Z',
    plan: 'ChatGPT Plus',
    groups: [{ name: 'Codex', buckets: [{ id: '5h', name: '5 小时', window: '5h', remaining_fraction: 0.91, reset_at: resetMs }] }],
  })
  const switchSpy = vi.spyOn(codexAccountsApi, 'switch').mockImplementation(async (_, id) => {
    active = id
    return { account_id: id, restarted: true }
  })

  preview(codexAgent, codexSession)
  await user.hover(screen.getByRole('link', { name: '账号' }))
  expect(await screen.findByText('Codex 额度')).toBeVisible()
  expect(agySpy).not.toHaveBeenCalled()

  await user.click(screen.getByRole('button', { name: '刷新额度' }))
  const list = await screen.findByRole('list', { name: '当前平台的账号' })
  expect((await within(list).findAllByText('91%')).length).toBeGreaterThan(0)
  expect((await within(list).findAllByText('Plus')).length).toBeGreaterThan(0)
  expect((await within(list).findAllByText(/重置$/)).length).toBeGreaterThan(0)

  await user.click(within(list).getByRole('button', { name: '切换到 Codex 备用' }))
  await waitFor(() => expect(switchSpy).toHaveBeenCalledWith('dev', 'c2', false))
})

it('loads Grok accounts and subscription summary via grokAccountsApi on a Grok session', async () => {
  const user = userEvent.setup()
  const agySpy = vi.spyOn(agyAccountsApi, 'accounts')
  vi.spyOn(grokAccountsApi, 'accounts').mockResolvedValue({ items: [{ id: 'g1', name: 'Grok 账号' }] })
  vi.spyOn(grokAccountsApi, 'targetState').mockResolvedValue({ current_account_id: 'g1', quota_supported: true })
  vi.spyOn(grokAccountsApi, 'quota').mockResolvedValue({
    as_of: '2026-11-26T02:00:00Z',
    plan: 'SuperGrok',
    detail: '已认证（grok@x.ai）',
    groups: [],
  })

  preview({ ...agent, id: 'local-grok', kind: 'grok', name: 'Grok', connection_id: 'local' }, { ...session, agent_id: 'local-grok', connection_id: 'local' })
  await user.hover(screen.getByRole('link', { name: '账号' }))
  expect(await screen.findByText('Grok 额度')).toBeVisible()
  expect(agySpy).not.toHaveBeenCalled()

  await user.click(screen.getByRole('button', { name: '刷新额度' }))
  expect(await screen.findByText('SuperGrok')).toBeVisible()
  expect(await screen.findByText('已认证（grok@x.ai）')).toBeVisible()
})

it('displays reset times next to each quota period row when reset_at is present on Codex', async () => {
  const user = userEvent.setup()
  const fiveHourReset = Date.parse('2026-11-26T06:30:00Z')
  const weeklyCodexReset = Date.parse('2026-12-01T00:00:00Z')
  const snapshot = {
    as_of: '2026-11-26T01:30:00Z',
    groups: [
      {
        name: 'Codex',
        buckets: [
          { id: '5h', name: '5h', window: 'five_hour', remaining_fraction: 0.977, reset_at: fiveHourReset },
          { id: 'weekly', name: 'Week', window: 'weekly', remaining_fraction: 0.617, reset_at: weeklyCodexReset },
        ],
      },
    ],
  }
  vi.spyOn(codexAccountsApi, 'accounts').mockResolvedValue({ items: [{ id: 'u', name: 'codex-main' }] })
  vi.spyOn(codexAccountsApi, 'targetState').mockResolvedValue({ current_account_id: 'u', quota_supported: true })
  localStorage.setItem('astrorder:account-quota:v1:codex:u', JSON.stringify(snapshot))

  preview(codexAgent, codexSession)
  await user.hover(screen.getByRole('link', { name: '账号' }))
  const list = await screen.findByRole('list', { name: '当前平台的账号' })
  const shortRow = within(await within(list).findByRole('group', { name: '5 小时额度' }))
  const weeklyRow = within(within(list).getByRole('group', { name: '每周额度' }))

  expect(shortRow.getByText(/重置$/)).toHaveAttribute('datetime', new Date(fiveHourReset).toISOString())
  expect(weeklyRow.getByText(/重置$/)).toHaveAttribute('datetime', new Date(weeklyCodexReset).toISOString())
})

it('shows each model group reset time inline on the same period row when groups have different weekly resets', async () => {
  const user = userEvent.setup()
  const geminiReset = Date.parse('2026-12-20T01:00:00Z')
  const claudeReset = Date.parse('2026-12-18T09:21:00Z')
  const snapshot = {
    as_of: '2026-12-17T02:57:00Z',
    groups: [
      {
        name: 'Gemini Models',
        buckets: [{ id: 'gemini-weekly', name: 'Weekly', window: 'weekly', remaining_fraction: 0.434, reset_at: geminiReset }],
      },
      {
        name: 'Claude and GPT models',
        buckets: [{ id: 'claude-weekly', name: 'Weekly', window: 'weekly', remaining_fraction: 0, reset_at: claudeReset }],
      },
    ],
  }
  vi.spyOn(agyAccountsApi, 'accounts').mockResolvedValue({ items: [{ id: 'u', name: 'anixitesu' }] })
  vi.spyOn(agyAccountsApi, 'targetState').mockResolvedValue({ current_account_id: 'u', quota_supported: true })
  localStorage.setItem('astrorder:agy-quota:v2:u', JSON.stringify(snapshot))

  preview(agent, session)
  await user.hover(screen.getByRole('link', { name: '账号' }))
  const list = await screen.findByRole('list', { name: '当前平台的账号' })
  const weeklyRow = within(await within(list).findByRole('group', { name: '每周额度' }))
  const geminiMeter = within(weeklyRow.getByRole('meter', { name: /Gemini Models/ }))
  const claudeMeter = within(weeklyRow.getByRole('meter', { name: /Claude and GPT models/ }))

  expect(geminiMeter.getByText(/^↻/)).toHaveAttribute('datetime', new Date(geminiReset).toISOString())
  expect(claudeMeter.getByText(/^↻/)).toHaveAttribute('datetime', new Date(claudeReset).toISOString())
})
