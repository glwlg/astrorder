import { MantineProvider } from '@mantine/core'
import { cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { api, type IdleReconnectStatusResponse } from '../../api/client'
import { AgentIdleReconnectSetting } from './AgentIdleReconnectSetting'

function makeStatus(overrides?: Partial<IdleReconnectStatusResponse>): IdleReconnectStatusResponse {
  return {
    settings: {
      enabled: true,
      window_start: '03:00',
      window_end: '06:00',
      min_idle_min: 10,
    },
    running: false,
    next_window_at: '2026-12-05T03:00:00+08:00',
    ...overrides,
  }
}

beforeEach(() => {
  vi.restoreAllMocks()
})

afterEach(() => {
  cleanup()
})

describe('AgentIdleReconnectSetting', () => {
  it('loads settings, validates equal start/end on submit with focus routing, and saves explicitly', async () => {
    vi.spyOn(api, 'getIdleReconnectSettings').mockResolvedValue(makeStatus())
    const updateSpy = vi.spyOn(api, 'updateIdleReconnectSettings').mockResolvedValue(
      makeStatus({
        settings: {
          enabled: true,
          window_start: '02:00',
          window_end: '05:00',
          min_idle_min: 15,
        },
      }),
    )

    render(
      <MantineProvider>
        <AgentIdleReconnectSetting />
      </MantineProvider>,
    )

    await waitFor(() => {
      expect(screen.getByLabelText('维护开始时间')).toHaveValue('03:00')
    })

    const startSelect = screen.getByLabelText('维护开始时间') as HTMLSelectElement
    const endSelect = screen.getByLabelText('维护结束时间') as HTMLSelectElement
    const idleSelect = screen.getByLabelText('无任务冷静期') as HTMLSelectElement

    // Changing selects must NOT auto-submit
    fireEvent.change(startSelect, { target: { value: '04:00' } })
    fireEvent.change(endSelect, { target: { value: '04:00' } })
    expect(updateSpy).not.toHaveBeenCalled()

    // Submitting equal start/end highlights error and focuses endSelect
    fireEvent.click(screen.getByRole('button', { name: '保存维护计划' }))
    expect(await screen.findByRole('alert')).toHaveTextContent('开始时间与结束时间不能相同')
    expect(endSelect).toHaveAttribute('aria-invalid', 'true')
    expect(document.activeElement).toBe(endSelect)
    expect(updateSpy).not.toHaveBeenCalled()

    // Fixing the values clears the error immediately
    fireEvent.change(startSelect, { target: { value: '02:00' } })
    fireEvent.change(endSelect, { target: { value: '05:00' } })
    fireEvent.change(idleSelect, { target: { value: '15' } })
    expect(screen.queryByRole('alert')).toBeNull()

    // Explicit submit persists the updated schedule and announces via status region
    fireEvent.click(screen.getByRole('button', { name: '保存维护计划' }))
    await waitFor(() => {
      expect(updateSpy).toHaveBeenCalledWith({
        enabled: true,
        window_start: '02:00',
        window_end: '05:00',
        min_idle_min: 15,
      })
    })
    expect(screen.getByRole('status')).toHaveTextContent('02:00–05:00')
  })

  it('triggers manual idle reconnect via secondary button and displays outcome', async () => {
    vi.spyOn(api, 'getIdleReconnectSettings').mockResolvedValue(makeStatus())
    const runSpy = vi.spyOn(api, 'runIdleReconnectNow').mockResolvedValue(
      makeStatus({
        last_run: {
          trigger: 'manual',
          started_at: '2026-12-04T06:50:00Z',
          finished_at: '2026-12-04T06:50:03Z',
          status: 'completed',
          message: '已安全重连 3 个 Agent',
          reconnected: 3,
          skipped_busy: 0,
          failed: 0,
        },
      }),
    )

    render(
      <MantineProvider>
        <AgentIdleReconnectSetting />
      </MantineProvider>,
    )

    await waitFor(() => {
      expect(screen.getByRole('button', { name: '立即重连空闲 Agent' })).toBeEnabled()
    })

    fireEvent.click(screen.getByRole('button', { name: '立即重连空闲 Agent' }))
    await waitFor(() => {
      expect(runSpy).toHaveBeenCalledTimes(1)
    })
    expect(screen.getByRole('status')).toHaveTextContent('已安全重连 3 个 Agent')
  })
})
