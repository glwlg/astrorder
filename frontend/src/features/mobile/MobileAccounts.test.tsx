import { MantineProvider } from '@mantine/core'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { cleanup, fireEvent, render, screen, waitFor, within } from '@testing-library/react'
import { MemoryRouter } from 'react-router-dom'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { api } from '../../api/client'
import type { Agent, Session } from '../../domain/types'
import { useAstrorderStore } from '../../state/store'
import { agyAccountsApi, codexAccountsApi } from '../agentAccounts/agyAccountsApi'
import { MobileWorkspace } from './MobileWorkspace'

const clients: QueryClient[] = []

beforeEach(() => {
  HTMLDialogElement.prototype.showModal = function showModal() {
    this.setAttribute('open', '')
  }
  HTMLDialogElement.prototype.close = function close() {
    this.removeAttribute('open')
  }
})

afterEach(() => {
  cleanup()
  localStorage.clear()
  clients.forEach(client => client.clear())
  clients.length = 0
  vi.restoreAllMocks()
})

describe('Mobile account switching', () => {
  it('opens from app settings, defaults to the active AGY machine, refreshes quotas, and switches accounts cleanly', async () => {
    const wslAgent: Agent = {
      id: 'agy-wsl',
      kind: 'antigravity-ssh',
      name: 'WSL · Antigravity',
      connection_id: 'wsl',
      status: 'ready',
      capabilities: ['chat', 'stop'],
      limitation: null,
    }
    const wslSession: Session = {
      id: 'sess-1',
      agent_id: wslAgent.id,
      connection_id: 'wsl',
      title: '移动端账号测试',
      status: 'idle',
      workspace: '/home/luwei/workspace',
      updated_at: '2026-11-22T12:00:00Z',
    }
    useAstrorderStore.getState().resetRuntime()
    useAstrorderStore.setState({
      agents: { [wslAgent.id]: wslAgent },
      sessions: { [`${wslAgent.id}::${wslSession.id}`]: wslSession },
      connection: 'connected',
    })

    vi.spyOn(api, 'getOpenSessions').mockResolvedValue({ known_agent_ids: [wslAgent.id], items: [] })
    vi.spyOn(api, 'getMessages').mockResolvedValue({ items: [], next_cursor: null })
    vi.spyOn(api, 'getCommands').mockResolvedValue({ items: [] })
    vi.spyOn(api, 'getTasks').mockResolvedValue({ items: [] })
    vi.spyOn(api, 'getSessionModel').mockResolvedValue({ provider: 'antigravity', model: 'gemini-4', label: 'gemini-4' } as never)
    vi.spyOn(api, 'getSessionUsage').mockResolvedValue({ context_available: false, context_window: 0, last_input_tokens: 0 } as never)

    let activeByEnv: Record<string, string> = { local: 'acc-1', wsl: 'acc-1' }
    vi.spyOn(agyAccountsApi, 'targets').mockResolvedValue({
      items: [
        { id: 'local', name: '本机' },
        { id: 'wsl', name: 'WSL' },
      ],
    })
    vi.spyOn(agyAccountsApi, 'accounts').mockResolvedValue({
      items: [
        { id: 'acc-1', name: '主工作号' },
        { id: 'acc-2', name: '备用 Pro' },
      ],
    })
    vi.spyOn(agyAccountsApi, 'targetState').mockImplementation(async env => ({
      current_account_id: activeByEnv[env] ?? '',
      quota_supported: true,
      quota_paused: false,
      quota_current_only: true,
    }))
    const quotaSpy = vi.spyOn(agyAccountsApi, 'quota').mockResolvedValue({
      as_of: '2026-12-01T04:00:00Z',
      plan: 'Google AI Pro',
      groups: [{ name: 'Gemini Models', buckets: [{ id: '5h', name: '5 小时', window: '5h', remaining_fraction: 0.82 }] }],
    })
    const switchSpy = vi.spyOn(agyAccountsApi, 'switch').mockImplementation(async (env, id) => {
      activeByEnv = { ...activeByEnv, [env]: id }
      return { account_id: id, restarted: true }
    })

    const client = new QueryClient({ defaultOptions: { queries: { retry: false } } })
    clients.push(client)

    render(
      <MantineProvider>
        <QueryClientProvider client={client}>
          <MemoryRouter initialEntries={[`/mobile/chat/${wslSession.id}?agent_id=${wslAgent.id}`]}>
            <MobileWorkspace />
          </MemoryRouter>
        </QueryClientProvider>
      </MantineProvider>,
    )

    fireEvent.click(await screen.findByRole('button', { name: '应用设置' }))
    fireEvent.click(await screen.findByRole('menuitem', { name: '账号切换' }))

    const sheet = (await screen.findByRole('dialog', { name: '账号切换' })) as HTMLElement
    expect(sheet).toHaveClass('m-accounts-sheet')

    // Automatically selects the active session's WSL target machine
    const select = within(sheet).getByRole('combobox', { name: '目标 Agent' })
    await waitFor(() => expect(select).toHaveValue('wsl'))

    // Renders mobile card list (no wide desktop table)
    expect(within(sheet).queryByRole('table')).not.toBeInTheDocument()
    const list = await within(sheet).findByRole('list', { name: 'AGY 账号列表' })
    expect(within(list).getByText('主工作号')).toBeVisible()
    expect(within(list).getByText('备用 Pro')).toBeVisible()
    expect(within(list).getByText('主工作号').closest('article')).toHaveTextContent('当前使用')

    // AGY quota refreshes ONLY the active account and never probes inactive accounts
    expect(within(sheet).queryByText('AGY 额度查询已暂停')).not.toBeInTheDocument()
    expect(within(sheet).getByRole('button', { name: '刷新设置' })).toBeEnabled()
    expect(within(list).getByRole('button', { name: '刷新 主工作号 的额度' })).toBeEnabled()
    expect(within(list).queryByRole('button', { name: '刷新 备用 Pro 的额度' })).not.toBeInTheDocument()
    fireEvent.click(within(sheet).getByRole('button', { name: '刷新当前额度' }))
    expect(await within(list).findByText('82%')).toBeVisible()
    expect(quotaSpy.mock.calls.map(([env, id]) => [env, id])).toEqual([['wsl', 'acc-1']])

    // Switch to backup account via confirmation dialog
    fireEvent.click(within(list).getByRole('button', { name: '切换到 备用 Pro' }))
    const confirmBtn = await screen.findByRole('button', { name: '确认切换' })
    fireEvent.click(confirmBtn)

    await waitFor(() => expect(switchSpy).toHaveBeenCalledWith('wsl', 'acc-2', false))
    await waitFor(() => expect(within(list).getByText('备用 Pro').closest('article')).toHaveTextContent('当前使用'))

    // Switching machine dropdown switches target cleanly
    fireEvent.change(select, { target: { value: 'local' } })
    await waitFor(() => expect(within(list).getByText('主工作号').closest('article')).toHaveTextContent('当前使用'))

    // Switching platform tab to Codex loads Codex targets and accounts
    vi.spyOn(codexAccountsApi, 'targets').mockResolvedValue({ items: [{ id: 'local', name: 'Codex · 本机' }] })
    vi.spyOn(codexAccountsApi, 'accounts').mockResolvedValue({ items: [{ id: 'c-1', name: 'Codex 账号' }] })
    vi.spyOn(codexAccountsApi, 'targetState').mockResolvedValue({ current_account_id: 'c-1', quota_supported: true })
    const codexTab = within(sheet).getByRole('tab', { name: 'Codex' })
    fireEvent.click(codexTab)
    const codexList = await within(sheet).findByRole('list', { name: 'Codex 账号列表' })
    expect(within(codexList).getByText('Codex 账号')).toBeVisible()
  })

  it('still opens the switch dialog when current targetState probe fails (unusable current account)', async () => {
    const debianAgent: Agent = {
      id: 'agy-debian',
      kind: 'antigravity-ssh',
      name: 'AGY · Debian',
      connection_id: 'debian',
      status: 'ready',
      capabilities: ['chat', 'stop'],
      limitation: null,
    }
    const debianSession: Session = {
      id: 'sess-debian',
      agent_id: debianAgent.id,
      connection_id: 'debian',
      title: 'Debian 异常账号测试',
      status: 'idle',
      workspace: '/home/luwei',
      updated_at: '2026-12-04T11:00:00Z',
    }
    useAstrorderStore.getState().resetRuntime()
    useAstrorderStore.setState({
      agents: { [debianAgent.id]: debianAgent },
      sessions: { [`${debianAgent.id}::${debianSession.id}`]: debianSession },
      connection: 'connected',
    })

    vi.spyOn(api, 'getOpenSessions').mockResolvedValue({ known_agent_ids: [debianAgent.id], items: [] })
    vi.spyOn(api, 'getMessages').mockResolvedValue({ items: [], next_cursor: null })
    vi.spyOn(api, 'getCommands').mockResolvedValue({ items: [] })
    vi.spyOn(api, 'getTasks').mockResolvedValue({ items: [] })
    vi.spyOn(api, 'getSessionModel').mockResolvedValue({ provider: 'antigravity', model: 'gemini-4', label: 'gemini-4' } as never)
    vi.spyOn(api, 'getSessionUsage').mockResolvedValue({ context_available: false, context_window: 0, last_input_tokens: 0 } as never)

    vi.spyOn(agyAccountsApi, 'targets').mockResolvedValue({ items: [{ id: 'debian', name: 'AGY · Debian' }] })
    vi.spyOn(agyAccountsApi, 'accounts').mockResolvedValue({
      items: [
        { id: 'acc-1', name: 'anixitesu' },
        { id: 'acc-2', name: 'guojuzi1994' },
      ],
    })
    vi.spyOn(agyAccountsApi, 'targetState').mockRejectedValue(new Error('当前账号不可用'))
    const switchSpy = vi.spyOn(agyAccountsApi, 'switch').mockResolvedValue({ account_id: 'acc-1', restarted: true })

    const client = new QueryClient({ defaultOptions: { queries: { retry: false } } })
    clients.push(client)

    render(
      <MantineProvider>
        <QueryClientProvider client={client}>
          <MemoryRouter initialEntries={[`/mobile/chat/${debianSession.id}?agent_id=${debianAgent.id}`]}>
            <MobileWorkspace />
          </MemoryRouter>
        </QueryClientProvider>
      </MantineProvider>,
    )

    fireEvent.click(await screen.findByRole('button', { name: '应用设置' }))
    fireEvent.click(await screen.findByRole('menuitem', { name: '账号切换' }))

    const sheet = (await screen.findByRole('dialog', { name: '账号切换' })) as HTMLElement
    const list = await within(sheet).findByRole('list', { name: 'AGY 账号列表' })
    fireEvent.click(within(list).getByRole('button', { name: '切换到 anixitesu' }))
    fireEvent.click(await screen.findByRole('button', { name: '确认切换' }))
    await waitFor(() => expect(switchSpy).toHaveBeenCalledWith('debian', 'acc-1', false))
  })

  it('supports manual single-account refresh for inactive AGY cards and account deletion on mobile', async () => {
    const wslAgent: Agent = {
      id: 'agy-wsl',
      kind: 'antigravity-ssh',
      name: 'WSL · Antigravity',
      connection_id: 'wsl',
      status: 'ready',
      capabilities: ['chat', 'stop'],
      limitation: null,
    }
    const wslSession: Session = {
      id: 'sess-2',
      agent_id: wslAgent.id,
      connection_id: 'wsl',
      title: '移动端单刷与删除',
      status: 'idle',
      workspace: '/home/luwei/workspace',
      updated_at: '2026-12-21T02:00:00Z',
    }
    useAstrorderStore.getState().resetRuntime()
    useAstrorderStore.setState({
      agents: { [wslAgent.id]: wslAgent },
      sessions: { [`${wslAgent.id}::${wslSession.id}`]: wslSession },
      connection: 'connected',
    })

    vi.spyOn(api, 'getOpenSessions').mockResolvedValue({ known_agent_ids: [wslAgent.id], items: [] })
    vi.spyOn(api, 'getMessages').mockResolvedValue({ items: [], next_cursor: null })
    vi.spyOn(api, 'getCommands').mockResolvedValue({ items: [] })
    vi.spyOn(api, 'getTasks').mockResolvedValue({ items: [] })
    vi.spyOn(api, 'getSessionModel').mockResolvedValue({ provider: 'antigravity', model: 'gemini-4', label: 'gemini-4' } as never)
    vi.spyOn(api, 'getSessionUsage').mockResolvedValue({ context_available: false, context_window: 0, last_input_tokens: 0 } as never)

    let saved = [
      { id: 'acc-1', name: 'anixitesu' },
      { id: 'acc-2', name: 'guojuzi1994' },
    ]
    vi.spyOn(agyAccountsApi, 'targets').mockResolvedValue({ items: [{ id: 'wsl', name: 'AGY · WSL' }] })
    vi.spyOn(agyAccountsApi, 'accounts').mockImplementation(async () => ({ items: [...saved] }))
    vi.spyOn(agyAccountsApi, 'targetState').mockResolvedValue({
      current_account_id: 'acc-1',
      quota_supported: true,
      isolated_quota_supported: true,
      quota_paused: false,
      quota_current_only: true,
    })
    const quotaSpy = vi.spyOn(agyAccountsApi, 'quota').mockResolvedValue({
      as_of: '2026-12-21T02:40:00Z',
      plan: 'Google AI Ultra',
      groups: [{ name: 'Gemini Models', buckets: [{ id: '5h', name: '5 小时', window: '5h', remaining_fraction: 0.71 }] }],
    })
    const deleteSpy = vi.spyOn(agyAccountsApi, 'deleteAccount').mockImplementation(async id => {
      saved = saved.filter(item => item.id !== id)
      return { deleted: true, account_id: id }
    })

    const client = new QueryClient({ defaultOptions: { queries: { retry: false } } })
    clients.push(client)

    render(
      <MantineProvider>
        <QueryClientProvider client={client}>
          <MemoryRouter initialEntries={[`/mobile/chat/${wslSession.id}?agent_id=${wslAgent.id}`]}>
            <MobileWorkspace />
          </MemoryRouter>
        </QueryClientProvider>
      </MantineProvider>,
    )

    fireEvent.click(await screen.findByRole('button', { name: '应用设置' }))
    fireEvent.click(await screen.findByRole('menuitem', { name: '账号切换' }))

    const sheet = (await screen.findByRole('dialog', { name: '账号切换' })) as HTMLElement
    const list = await within(sheet).findByRole('list', { name: 'AGY 账号列表' })
    const refreshInactive = await within(list).findByRole('button', { name: '刷新 guojuzi1994 的额度' })
    fireEvent.click(refreshInactive)
    expect(await within(list).findByText('71%')).toBeVisible()
    expect(quotaSpy.mock.calls.map(([env, id, , opts]) => [env, id, opts])).toEqual([
      ['wsl', 'acc-2', { fresh: true, manual: true }],
    ])

    fireEvent.click(within(list).getByRole('button', { name: '删除 guojuzi1994' }))
    fireEvent.click(await screen.findByRole('button', { name: '确认删除' }))
    await waitFor(() => expect(deleteSpy).toHaveBeenCalledWith('acc-2'))
    await waitFor(() => expect(within(list).queryByText('guojuzi1994')).not.toBeInTheDocument())
  })
})
