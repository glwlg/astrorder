import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { act, cleanup, render } from '@testing-library/react'
import { afterEach, expect, it, vi } from 'vitest'
import { AgyQuotaRefreshProvider, useAccountPageRefreshTarget } from './AgyQuotaRefreshProvider'
import { agyAccountsApi, codexAccountsApi, type AccountPlatform } from './agyAccountsApi'
import { resetUserIdleForTest } from '../../hooks/useUserIdle'

function AccountsPageTarget({ id, platform = 'antigravity' }: { id: string; platform?: AccountPlatform }) {
  useAccountPageRefreshTarget(id, false, platform)
  return null
}

afterEach(() => {
  cleanup()
  resetUserIdleForTest()
  localStorage.clear()
  vi.restoreAllMocks()
  vi.useRealTimers()
})

it('schedules Antigravity quota refresh strictly for the active account and ignores legacy all-accounts interval', async () => {
  vi.useFakeTimers()
  vi.spyOn(document, 'hidden', 'get').mockReturnValue(false)
  // Legacy localStorage entry with all=1 and current=5: must ignore all=1 and only refresh active account every 5m.
  localStorage.setItem('astrorder:account-refresh:antigravity:v1', JSON.stringify({ all: 1, current: 5 }))
  const accountsSpy = vi.spyOn(agyAccountsApi, 'accounts').mockResolvedValue({
    items: [{ id: 'dev-user', name: '主力' }, { id: 'spare-user', name: '备用' }],
  })
  const stateSpy = vi.spyOn(agyAccountsApi, 'targetState').mockResolvedValue({
    current_account_id: 'dev-user',
    quota_supported: true,
    quota_paused: false,
    quota_current_only: true,
  })
  const quotaSpy = vi.spyOn(agyAccountsApi, 'quota').mockResolvedValue({ as_of: '2026-12-01T00:00:00Z', groups: [] })
  const client = new QueryClient()
  render(<QueryClientProvider client={client}>
    <AgyQuotaRefreshProvider sessionEnvironment="dev" sessionPlatform="antigravity">
      <AccountsPageTarget id="dev" platform="antigravity" />
    </AgyQuotaRefreshProvider>
  </QueryClientProvider>)

  // At 4 minutes, legacy all=1 did NOT trigger any refresh.
  await act(() => vi.advanceTimersByTimeAsync(4 * 60_000))
  expect(stateSpy).not.toHaveBeenCalled()
  expect(quotaSpy).not.toHaveBeenCalled()

  // At 5 minutes, current=5 refreshes ONLY the active account ('dev-user'), never 'spare-user'.
  await act(() => vi.advanceTimersByTimeAsync(1 * 60_000))
  expect(quotaSpy.mock.calls.map(([env, id]) => [env, id])).toEqual([['dev', 'dev-user']])
  expect(accountsSpy).not.toHaveBeenCalled()
})

it('refreshes only the active Codex account across chat and the account page, with the hovercard closed', async () => {
  vi.useFakeTimers()
  vi.spyOn(document, 'hidden', 'get').mockReturnValue(false)
  localStorage.setItem('astrorder:account-refresh:codex:v1', JSON.stringify({ all: 0, current: 5 }))
  const library = vi.spyOn(codexAccountsApi, 'accounts')
  vi.spyOn(codexAccountsApi, 'targetState').mockImplementation(async env => ({ current_account_id: `${env}-user`, quota_supported: true }))
  const quota = vi.spyOn(codexAccountsApi, 'quota').mockResolvedValue({ as_of: '2026-11-21T04:00:00Z', groups: [] })
  const client = new QueryClient()
  const view = (session: string, page?: string) => <QueryClientProvider client={client}>
    <AgyQuotaRefreshProvider sessionEnvironment={session} sessionPlatform="codex">
      {page && <AccountsPageTarget id={page} platform="codex" />}
    </AgyQuotaRefreshProvider>
  </QueryClientProvider>
  const ui = render(view('dev'))
  const advance = (minutes: number) => act(() => vi.advanceTimersByTimeAsync(minutes * 60_000))
  await advance(4)
  ui.rerender(view(''))
  await advance(3)
  expect(quota).not.toHaveBeenCalled()
  ui.rerender(view('', 'dev'))
  await advance(0)
  expect(quota.mock.calls.map(([env, id]) => [env, id])).toEqual([['dev', 'dev-user']])
  expect(localStorage.getItem('astrorder:account-quota:v1:codex:dev-user')).toContain('as_of')
  ui.rerender(view('wsl'))
  await advance(5)
  expect(quota.mock.calls.map(([env, id]) => [env, id])).toEqual([['dev', 'dev-user'], ['wsl', 'wsl-user']])
  expect(library).not.toHaveBeenCalled()
})

it('pauses scheduled Codex quota refresh after overnight user inactivity and resumes on return', async () => {
  vi.useFakeTimers()
  vi.spyOn(document, 'hidden', 'get').mockReturnValue(false)
  localStorage.setItem('astrorder:account-refresh:codex:v1', JSON.stringify({ all: 0, current: 5 }))
  vi.spyOn(codexAccountsApi, 'targetState').mockImplementation(async env => ({ current_account_id: `${env}-user`, quota_supported: true }))
  const quota = vi.spyOn(codexAccountsApi, 'quota').mockResolvedValue({ as_of: '2026-11-25T00:00:00Z', groups: [] })
  const client = new QueryClient()
  render(<QueryClientProvider client={client}>
    <AgyQuotaRefreshProvider sessionEnvironment="dev" sessionPlatform="codex">{null}</AgyQuotaRefreshProvider>
  </QueryClientProvider>)
  const advance = (minutes: number) => act(() => vi.advanceTimersByTimeAsync(minutes * 60_000))

  // While within the 15-minute active window, 5m and 10m refreshes fire normally.
  await advance(14)
  expect(quota).toHaveBeenCalledTimes(2)

  // Past 15 minutes with no interaction (e.g. overnight unattended desktop), refreshes pause completely.
  await advance(60 * 8)
  expect(quota).toHaveBeenCalledTimes(2)

  // When the user returns and interacts, one catch-up refresh runs cleanly.
  await act(async () => {
    window.dispatchEvent(new Event('pointerdown'))
    await vi.advanceTimersByTimeAsync(0)
  })
  expect(quota).toHaveBeenCalledTimes(3)
})
