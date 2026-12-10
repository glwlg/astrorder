import { MantineProvider } from '@mantine/core'
import { cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react'
import { afterEach, describe, expect, it, vi } from 'vitest'
import { api } from '../api/client'
import type { Agent, Session } from '../domain/types'
import { useBackgroundTasks } from '../state/backgroundTasks'
import { useAstrorderStore } from '../state/store'
import { scopeKey } from '../domain/semantics'
import { HandoffDialog } from './HandoffDialog'

const sourceSession: Session = {
  id: 'codex-1',
  agent_id: 'remote-codex',
  title: 'Codex 工作',
  workspace: '/repo',
  connection_id: 'ssh-wsl',
  status: 'idle',
  updated_at: '2026-09-07T10:00:00Z',
  source_id: 'source-remote-codex',
}

const agyAgent: Agent = {
  id: 'remote-agy',
  kind: 'antigravity-ssh',
  name: 'WSL AGY',
  status: 'ready',
  capabilities: [],
  limitation: null,
  source_id: 'source-remote-agy',
  connection_id: 'ssh-wsl',
}

afterEach(() => {
  cleanup()
  vi.restoreAllMocks()
  for (const task of Object.values(useBackgroundTasks.getState().tasks)) {
    useBackgroundTasks.getState().dismiss(task.id)
  }
  useAstrorderStore.getState().resetRuntime()
})

describe('HandoffDialog Antigravity model + effort separation', () => {
  it('groups multi-effort Antigravity variants into one base model and exposes its exact effort choices', async () => {
    vi.spyOn(api, 'listSessionSchedules').mockResolvedValue({ items: [] })
    vi.spyOn(api, 'getSessionModels').mockResolvedValue({
      items: [
        { provider: 'antigravity', model: 'gemini-4-neon-high', label: 'Gemini 4 Neon (High)' },
        { provider: 'antigravity', model: 'gemini-4-neon-xhigh', label: 'Gemini 4 Neon (XHigh)' },
        { provider: 'antigravity', model: 'gemini-4-neon-low', label: 'Gemini 4 Neon (Low)' },
        { provider: 'antigravity', model: 'gemini-pro-orchestrator', label: 'Orchestrator (Carbon)' },
      ],
    })
    const handoff = vi.spyOn(api, 'handoffSession').mockResolvedValue({
      ...sourceSession,
      id: 'agy-target',
      agent_id: agyAgent.id,
    })

    render(
      <MantineProvider>
        <HandoffDialog
          source={sourceSession}
          targets={[agyAgent]}
          sessions={[sourceSession]}
          onClose={vi.fn()}
          onTransferred={vi.fn()}
          onOpenTransferred={vi.fn()}
        />
      </MantineProvider>,
    )

    // Open model dropdown and verify duplicates are collapsed.
    const modelTrigger = await screen.findByRole('button', { name: '模型' })
    await waitFor(() => expect(modelTrigger).not.toBeDisabled())
    fireEvent.click(modelTrigger)

    expect(await screen.findByRole('menuitem', { name: /Gemini 4 Neon/ })).toBeInTheDocument()
    expect(screen.queryByRole('menuitem', { name: /Gemini 4 Neon \(High\)/ })).not.toBeInTheDocument()
    expect(screen.getByRole('menuitem', { name: /Orchestrator \(Carbon\)/ })).toBeInTheDocument()

    // Select Gemini 4 Neon -> reveals thinking effort selector with Neon's supported levels.
    fireEvent.click(screen.getByRole('menuitem', { name: /Gemini 4 Neon/ }))
    const effortTrigger = await screen.findByRole('button', { name: '思考程度' })
    fireEvent.click(effortTrigger)
    expect(await screen.findByRole('menuitem', { name: '超高' })).toBeInTheDocument()
    expect(screen.queryByRole('menuitem', { name: '最高' })).not.toBeInTheDocument()
    fireEvent.click(screen.getByRole('menuitem', { name: '超高' }))

    useAstrorderStore.getState().upsertSession(sourceSession)
    fireEvent.click(screen.getByRole('button', { name: '交接' }))
    await waitFor(() =>
      expect(handoff).toHaveBeenCalledWith('codex-1', 'remote-codex', 'remote-agy', expect.any(String), {
        provider: 'antigravity',
        model: 'gemini-4-neon-xhigh',
        effort: '',
        archive_source: true,
        migrate_schedules: false,
      }),
    )
    await waitFor(() =>
      expect(useAstrorderStore.getState().sessions[scopeKey('remote-codex', 'codex-1')]?.archived).toBe(true),
    )
  })

  it('allows unchecking auto-archive source session before handoff', async () => {
    vi.spyOn(api, 'listSessionSchedules').mockResolvedValue({ items: [] })
    vi.spyOn(api, 'getSessionModels').mockResolvedValue({
      items: [{ provider: 'antigravity', model: 'gemini-pro-orchestrator', label: 'Orchestrator (Carbon)' }],
    })
    const handoff = vi.spyOn(api, 'handoffSession').mockResolvedValue({
      ...sourceSession,
      id: 'agy-target-2',
      agent_id: agyAgent.id,
    })
    useAstrorderStore.getState().upsertSession(sourceSession)

    render(
      <MantineProvider>
        <HandoffDialog
          source={sourceSession}
          targets={[agyAgent]}
          sessions={[sourceSession]}
          onClose={vi.fn()}
          onTransferred={vi.fn()}
          onOpenTransferred={vi.fn()}
        />
      </MantineProvider>,
    )

    const archiveCheckbox = screen.getByRole('checkbox', {
      name: '交接完成后自动归档原会话并释放内存（保留历史与 Token 统计）',
    })
    expect(archiveCheckbox).toBeChecked()
    fireEvent.click(archiveCheckbox)
    expect(archiveCheckbox).not.toBeChecked()

    const modelTrigger = await screen.findByRole('button', { name: '模型' })
    await waitFor(() => expect(modelTrigger).not.toBeDisabled())
    fireEvent.click(modelTrigger)
    fireEvent.click(await screen.findByRole('menuitem', { name: /Orchestrator \(Carbon\)/ }))
    fireEvent.click(screen.getByRole('button', { name: '交接' }))

    await waitFor(() =>
      expect(handoff).toHaveBeenCalledWith('codex-1', 'remote-codex', 'remote-agy', expect.any(String), {
        provider: 'antigravity',
        model: 'gemini-pro-orchestrator',
        effort: '',
        archive_source: false,
        migrate_schedules: false,
      }),
    )
    expect(useAstrorderStore.getState().sessions[scopeKey('remote-codex', 'codex-1')]?.archived).not.toBe(true)
  })

  it('defaults migrate_schedules to true when source session has schedules', async () => {
    vi.spyOn(api, 'listSessionSchedules').mockResolvedValue({
      items: [
        {
          id: 'sched-1',
          agent_id: sourceSession.agent_id,
          session_id: sourceSession.id,
          name: '每日晨报',
          prompt: '总结今日计划',
          enabled: true,
          schedule_kind: 'daily',
          cron_expr: '',
          interval_minutes: 0,
          daily_time: '09:00',
          weekday_mask: 0,
          timezone: 'Asia/Shanghai',
          when_busy: 'skip',
          misfire_policy: 'grace_once',
          misfire_grace_sec: 900,
          last_status: '',
          last_error: '',
          last_command_id: '',
          consecutive_failures: 0,
          pause_reason: '',
          created_at: '2026-12-01T00:00:00Z',
          updated_at: '2026-12-01T00:00:00Z',
        },
      ],
    })
    vi.spyOn(api, 'getSessionModels').mockResolvedValue({
      items: [{ provider: 'antigravity', model: 'gemini-pro-orchestrator', label: 'Orchestrator (Carbon)' }],
    })
    const handoff = vi.spyOn(api, 'handoffSession').mockResolvedValue({
      ...sourceSession,
      id: 'agy-target-3',
      agent_id: agyAgent.id,
      migrated_schedules_count: 1,
    })

    render(
      <MantineProvider>
        <HandoffDialog
          source={sourceSession}
          targets={[agyAgent]}
          sessions={[sourceSession]}
          onClose={vi.fn()}
          onTransferred={vi.fn()}
          onOpenTransferred={vi.fn()}
        />
      </MantineProvider>,
    )

    const migrateCheckbox = await screen.findByRole('checkbox', {
      name: /同时将原会话的 1 个定时任务交接给新会话/,
    })
    expect(migrateCheckbox).toBeChecked()
    expect(migrateCheckbox).not.toBeDisabled()

    const modelTrigger = await screen.findByRole('button', { name: '模型' })
    await waitFor(() => expect(modelTrigger).not.toBeDisabled())
    fireEvent.click(modelTrigger)
    fireEvent.click(await screen.findByRole('menuitem', { name: /Orchestrator \(Carbon\)/ }))
    fireEvent.click(screen.getByRole('button', { name: '交接' }))

    await waitFor(() =>
      expect(handoff).toHaveBeenCalledWith('codex-1', 'remote-codex', 'remote-agy', expect.any(String), {
        provider: 'antigravity',
        model: 'gemini-pro-orchestrator',
        effort: '',
        archive_source: true,
        migrate_schedules: true,
      }),
    )
  })
})
