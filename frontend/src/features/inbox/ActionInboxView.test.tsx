import { MantineProvider } from '@mantine/core'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { api } from '../../api/client'
import { useAstrorderStore } from '../../state/store'
import { ActionInboxView } from './ActionInboxView'
import { ActionInboxPage } from './ActionInboxPage'
import { MemoryRouter } from 'react-router-dom'

describe('ActionInboxView', () => {
  beforeEach(() => {
    localStorage.clear()
    useAstrorderStore.getState().resetRuntime()
  })

  afterEach(() => {
    cleanup()
    vi.restoreAllMocks()
  })

  it('approves a pending request inline and sends quick replies on ready sessions', async () => {
    const createCommand = vi.spyOn(api, 'createCommand').mockImplementation(async (payload) => ({
      ...payload,
      state: 'accepted',
      attachments: [],
      created_at: '2026-11-23T10:10:00Z',
      error: null,
    }))

    useAstrorderStore.getState().hydrateBootstrap({
      protocol_version: 1,
      cursor: 10,
      agents: [{
        id: 'agent-1',
        kind: 'antigravity',
        name: 'Antigravity',
        status: 'ready',
        capabilities: ['chat', 'approvals'],
        limitation: null,
      }],
      sessions: [
        { id: 's-app', agent_id: 'agent-1', title: '审批会话', workspace: '/repo', status: 'waiting_approval', updated_at: '2026-11-23T10:00:00Z' },
        { id: 's-err', agent_id: 'agent-1', title: '失败会话', workspace: '/repo', status: 'idle', updated_at: '2026-11-23T10:03:00Z' },
        { id: 's-slept', agent_id: 'agent-1', title: '休眠旧会话', workspace: '/repo', status: 'error', updated_at: '2026-11-20T10:00:00Z' },
        { id: 's-done', agent_id: 'agent-1', title: '完工会话', workspace: '/repo', status: 'idle', updated_at: '2026-11-23T10:05:00Z' },
      ],
    })
    useAstrorderStore.setState({
      approvals: {
        'ap-1': {
          id: 'ap-1',
          agent_id: 'agent-1',
          session_id: 's-app',
          title: '运行测试脚本',
          detail: 'npm test',
          state: 'pending',
          target_id: 'ap-1',
          data: { created_at: '2026-11-23T10:01:00Z' },
        },
      },
      notifications: {
        'n-err': {
          key: 'n-err',
          agent_id: 'agent-1',
          session_id: 's-err',
          kind: 'task_failed',
          title: '失败会话',
          message: '单测执行失败',
          created_at: '2026-11-23T10:03:00Z',
          cursor: 9,
        },
        'n-1': {
          key: 'n-1',
          agent_id: 'agent-1',
          session_id: 's-done',
          kind: 'task_completed',
          title: '完工会话',
          message: '前端构建和单测已全部通过',
          created_at: '2026-11-23T10:05:00Z',
          cursor: 10,
        },
      },
    })

    const onOpenSession = vi.fn()
    render(
      <MantineProvider>
        <QueryClientProvider client={new QueryClient()}>
          <ActionInboxView onOpenSession={onOpenSession} />
        </QueryClientProvider>
      </MantineProvider>,
    )

    expect(screen.getByText('审批会话')).toBeInTheDocument()
    expect(screen.getByText('失败会话')).toBeInTheDocument()
    expect(screen.getByText('完工会话')).toBeInTheDocument()
    expect(screen.queryByText('休眠旧会话')).not.toBeInTheDocument()

    // Inline approval
    fireEvent.click(screen.getByRole('button', { name: '批准执行' }))
    await waitFor(() => expect(createCommand).toHaveBeenCalledWith(expect.objectContaining({
      agent_id: 'agent-1',
      session_id: 's-app',
      action: 'approve',
      target_id: 'ap-1',
    })))

    // Inline quick reply on completed session
    const replyInput = screen.getByLabelText('快捷回复 完工会话')
    fireEvent.change(replyInput, { target: { value: '请直接提交推送' } })
    fireEvent.submit(replyInput.closest('form')!)
    await waitFor(() => expect(createCommand).toHaveBeenCalledWith(expect.objectContaining({
      agent_id: 'agent-1',
      session_id: 's-done',
      action: 'send',
      text: '请直接提交推送',
    })))
  })

  it('clears an async question card immediately once answered via command receipt or native history', async () => {
    const qMsg = {
      id: 'antigravity:s-mon:live:1',
      agent_id: 'agent-1',
      session_id: 's-mon',
      role: 'assistant' as const,
      kind: 'message' as const,
      text: '请选择改造节奏',
      attachments: [],
      created_at: '2026-11-24T02:55:00Z',
      command_id: null,
      tool: null,
      delivery: 'async' as const,
      answered: false,
      questions: [{ title: '本次改造范围按哪种节奏推进?', options: ['方案A', '方案B'] }],
    }
    vi.spyOn(api, 'createCommand').mockResolvedValue({
      id: `async-answer:${qMsg.id}`,
      agent_id: 'agent-1',
      session_id: 's-mon',
      action: 'send',
      target_id: qMsg.id,
      text: '方案A',
      attachments: [],
      state: 'accepted',
      created_at: '2026-11-24T02:55:05Z',
      error: null,
    })
    vi.spyOn(api, 'getMessages').mockResolvedValue({ items: [qMsg], next_cursor: null })

    useAstrorderStore.getState().hydrateBootstrap({
      protocol_version: 1,
      cursor: 1,
      agents: [{
        id: 'agent-1',
        kind: 'antigravity',
        name: 'Antigravity',
        status: 'ready',
        capabilities: ['chat', 'approvals'],
        limitation: null,
      }],
      sessions: [
        { id: 's-mon', agent_id: 'agent-1', title: '监控Agent', workspace: '/repo', status: 'idle', updated_at: '2026-11-24T02:55:00Z' },
      ],
    })
    useAstrorderStore.getState().mergeMessages('agent-1', 's-mon', [qMsg])

    render(
      <MantineProvider>
        <QueryClientProvider client={new QueryClient()}>
          <ActionInboxView onOpenSession={vi.fn()} />
        </QueryClientProvider>
      </MantineProvider>,
    )

    expect(screen.getByText('监控Agent')).toBeInTheDocument()
    fireEvent.click(screen.getByRole('radio', { name: '方案A' }))
    fireEvent.click(screen.getByRole('button', { name: '发送回答' }))

    await waitFor(() => expect(screen.queryByText('监控Agent')).not.toBeInTheDocument())
    expect(screen.getByText('全部处理完毕')).toBeInTheDocument()
  })

  it('creates a friendly scheduled reminder from the 定时提醒 tab and refreshes the list immediately', async () => {
    const schedules: Array<import('../../domain/types').SessionSchedule> = []
    vi.spyOn(api, 'listTodos').mockResolvedValue({ items: [], open_count: 0 })
    vi.spyOn(api, 'listMeetingActionItems').mockResolvedValue({ items: [], open_count: 0 })
    vi.spyOn(api, 'listAllSchedules').mockImplementation(async () => ({ items: [...schedules] }))
    const createSchedule = vi.spyOn(api, 'createSessionSchedule').mockImplementation(async (sessionId, payload) => {
      const created: import('../../domain/types').SessionSchedule = {
        id: 'sched-new-1',
        agent_id: payload.agent_id,
        session_id: sessionId,
        name: payload.name || '工作日早会提醒',
        prompt: payload.prompt,
        enabled: true,
        schedule_kind: payload.schedule_kind,
        cron_expr: payload.cron_expr || '',
        interval_minutes: payload.interval_minutes || 0,
        daily_time: payload.daily_time || '',
        weekday_mask: payload.weekday_mask || 0,
        run_at: payload.run_at,
        timezone: payload.timezone || 'Asia/Shanghai',
        when_busy: payload.when_busy || 'skip',
        misfire_policy: 'grace_once',
        misfire_grace_sec: 300,
        last_status: '',
        last_error: '',
        last_command_id: '',
        consecutive_failures: 0,
        pause_reason: '',
        created_at: '2026-11-27T09:00:00Z',
        updated_at: '2026-11-27T09:00:00Z',
      }
      schedules.push(created)
      return created
    })

    useAstrorderStore.getState().hydrateBootstrap({
      protocol_version: 1,
      cursor: 1,
      agents: [{
        id: 'agent-1',
        kind: 'codex',
        name: 'Codex',
        status: 'ready',
        capabilities: ['chat'],
        limitation: null,
      }],
      sessions: [
        { id: 's-daily', agent_id: 'agent-1', title: '日常办公助手', workspace: '/docs', project_name: '办公空间', status: 'idle', updated_at: '2026-11-27T09:00:00Z' },
      ],
    })

    render(
      <MantineProvider>
        <QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}>
          <ActionInboxView onOpenSession={vi.fn()} />
        </QueryClientProvider>
      </MantineProvider>,
    )

    fireEvent.click(screen.getByRole('tab', { name: /定时提醒/ }))
    expect(await screen.findByRole('button', { name: '新建提醒' })).toBeInTheDocument()
    expect(screen.getByRole('button', { name: '新建第一条提醒' })).toBeInTheDocument()

    fireEvent.click(screen.getByRole('button', { name: '新建提醒' }))
    const dialog = await screen.findByRole('dialog', { name: '新建定时提醒' })

    fireEvent.change(dialog.querySelector('input[placeholder*="每日晨报"]')!, {
      target: { value: '工作日晨会提醒' },
    })
    fireEvent.change(dialog.querySelector('textarea')!, {
      target: { value: '提醒我汇总今日待办和会议议程' },
    })
    fireEvent.click(screen.getByRole('radio', { name: '每工作日' }))
    fireEvent.change(screen.getByLabelText('提醒时间'), { target: { value: '08:30' } })
    expect(screen.getByLabelText('关联目标对话')).toHaveValue('agent-1::s-daily')

    fireEvent.click(screen.getByRole('button', { name: '创建提醒' }))

    await waitFor(() => {
      expect(createSchedule).toHaveBeenCalledWith(
        's-daily',
        expect.objectContaining({
          agent_id: 'agent-1',
          name: '工作日晨会提醒',
          prompt: '提醒我汇总今日待办和会议议程',
          enabled: true,
          schedule_kind: 'weekly',
          daily_time: '08:30',
          weekday_mask: 62,
        }),
      )
    })

    expect(await screen.findByText('工作日晨会提醒')).toBeInTheDocument()
    expect(screen.getByText('工作日 08:30')).toBeInTheDocument()
  })

  it('pins alert patrol schedules at the top of All and Schedule tabs while showing OK patrol runs calmly in green', async () => {
    const okPatrol = {
      id: 'sched-ok',
      agent_id: 'agent-1',
      session_id: 's-stock',
      name: '早盘 09:40 巡检',
      prompt: '检查早盘数据',
      enabled: true,
      schedule_kind: 'cron' as const,
      cron_expr: '40 9 * * 1-5',
      interval_minutes: 0,
      daily_time: '',
      weekday_mask: 0,
      timezone: 'Asia/Shanghai',
      when_busy: 'skip' as const,
      misfire_policy: 'grace_once' as const,
      misfire_grace_sec: 900,
      last_status: 'sent',
      last_error: '',
      last_command_id: 'cmd-1',
      consecutive_failures: 0,
      pause_reason: '',
      created_at: '2026-11-30T01:00:00Z',
      updated_at: '2026-11-30T01:40:00Z',
      session_title: 'Stock开发',
      patrol_mode: true,
      alert_keywords: '',
      last_patrol_status: 'ok' as const,
      last_patrol_summary: '早盘巡检通过：0 失败，0 家缺口，全部正常',
    }
    const alertPatrol = {
      ...okPatrol,
      id: 'sched-alert',
      name: '盘后 17:00 巡检',
      cron_expr: '0 17 * * 1-5',
      last_patrol_status: 'alert' as const,
      last_patrol_summary: '发现异常（超时、缺口）：港股数据拉取超时，3 家缺口',
    }

    vi.spyOn(api, 'listTodos').mockResolvedValue({ items: [], open_count: 0 })
    vi.spyOn(api, 'listMeetingActionItems').mockResolvedValue({ items: [], open_count: 0 })
    vi.spyOn(api, 'listAllSchedules').mockResolvedValue({
      // Deliberately return OK first to prove alert is pinned ahead of OK
      items: [okPatrol, alertPatrol],
    })

    useAstrorderStore.getState().hydrateBootstrap({
      protocol_version: 1,
      cursor: 1,
      agents: [{
        id: 'agent-1',
        kind: 'codex',
        name: 'Codex',
        status: 'ready',
        capabilities: ['chat'],
        limitation: null,
      }],
      sessions: [
        { id: 's-stock', agent_id: 'agent-1', title: 'Stock开发', workspace: '/stock', status: 'idle', updated_at: '2026-11-30T09:00:00Z' },
      ],
    })

    const onOpenSession = vi.fn()
    render(
      <MantineProvider>
        <QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}>
          <ActionInboxView onOpenSession={onOpenSession} />
        </QueryClientProvider>
      </MantineProvider>,
    )

    // In 'all' tab: alert patrol is pinned & highlighted; OK patrol is silent!
    expect(await screen.findByText('盘后 17:00 巡检')).toBeInTheDocument()
    expect(screen.getByText('巡检异常')).toBeInTheDocument()
    expect(screen.getByText('发现异常（超时、缺口）：港股数据拉取超时，3 家缺口')).toBeInTheDocument()
    expect(screen.queryByText('早盘 09:40 巡检')).not.toBeInTheDocument()

    // Clicking 进入排查 jumps straight to the patrol session
    fireEvent.click(screen.getByRole('button', { name: '进入排查' }))
    expect(onOpenSession).toHaveBeenCalledWith('agent-1', 's-stock')

    // Switch to 定时提醒 tab: alert pinned FIRST, OK shown calmly AFTER as green card
    fireEvent.click(screen.getByRole('tab', { name: /定时提醒/ }))
    expect(await screen.findByText('早盘 09:40 巡检')).toBeInTheDocument()
    expect(screen.getByText('巡检正常')).toBeInTheDocument()
    expect(screen.getByText('早盘巡检通过：0 失败，0 家缺口，全部正常')).toBeInTheDocument()

    const cards = Array.from(document.querySelectorAll('article[data-patrol-status]'))
    expect(cards.map((el) => el.getAttribute('data-patrol-status'))).toEqual(['alert', 'ok'])
  })

  it('allows creating a patrol schedule using visual Cron mode in the reminder modal', async () => {
    vi.spyOn(api, 'listTodos').mockResolvedValue({ items: [], open_count: 0 })
    vi.spyOn(api, 'listMeetingActionItems').mockResolvedValue({ items: [], open_count: 0 })
    vi.spyOn(api, 'listAllSchedules').mockResolvedValue({ items: [] })
    const createSchedule = vi.spyOn(api, 'createSessionSchedule').mockImplementation(async (sessionId, payload) => ({
      id: 'sched-cron-1',
      agent_id: payload.agent_id,
      session_id: sessionId,
      name: payload.name || '早盘巡检',
      prompt: payload.prompt,
      enabled: true,
      schedule_kind: payload.schedule_kind,
      cron_expr: payload.cron_expr || '',
      interval_minutes: 0,
      daily_time: '',
      weekday_mask: 0,
      timezone: payload.timezone || 'Asia/Shanghai',
      when_busy: 'skip',
      misfire_policy: 'grace_once',
      misfire_grace_sec: 900,
      last_status: '',
      last_error: '',
      last_command_id: '',
      consecutive_failures: 0,
      pause_reason: '',
      created_at: '2026-11-30T01:00:00Z',
      updated_at: '2026-11-30T01:00:00Z',
    }))

    useAstrorderStore.getState().hydrateBootstrap({
      protocol_version: 1,
      cursor: 1,
      agents: [{
        id: 'agent-1',
        kind: 'codex',
        name: 'Codex',
        status: 'ready',
        capabilities: ['chat'],
        limitation: null,
      }],
      sessions: [
        { id: 's-stock', agent_id: 'agent-1', title: 'Stock开发', workspace: '/stock', status: 'idle', updated_at: '2026-11-30T09:00:00Z' },
      ],
    })

    render(
      <MantineProvider>
        <QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}>
          <ActionInboxView onOpenSession={vi.fn()} />
        </QueryClientProvider>
      </MantineProvider>,
    )

    fireEvent.click(screen.getByRole('tab', { name: /定时提醒/ }))
    fireEvent.click(await screen.findByRole('button', { name: '新建提醒' }))
    const dialog = await screen.findByRole('dialog', { name: '新建定时提醒' })

    fireEvent.change(dialog.querySelector('input[placeholder*="每日晨报"]')!, {
      target: { value: '早盘行情巡检' },
    })
    fireEvent.change(dialog.querySelector('textarea')!, {
      target: { value: '检查全市场开盘数据缺口' },
    })

    fireEvent.click(screen.getByRole('radio', { name: '可视化 Cron' }))
    expect(screen.getByTestId('cron-builder')).toBeInTheDocument()
    fireEvent.click(screen.getByRole('button', { name: '每个工作日早盘 09:40' }))
    expect(screen.getByTestId('cron-zh-description')).toHaveTextContent('每个工作日 09:40')

    fireEvent.click(screen.getByRole('switch', { name: '巡检模式（正常静默、异常强提醒）' }))
    fireEvent.change(screen.getByLabelText('异常告警关键词（可选）'), {
      target: { value: '缺口,超时' },
    })

    fireEvent.click(screen.getByRole('button', { name: '创建提醒' }))

    await waitFor(() => {
      expect(createSchedule).toHaveBeenCalledWith(
        's-stock',
        expect.objectContaining({
          agent_id: 'agent-1',
          name: '早盘行情巡检',
          prompt: '检查全市场开盘数据缺口',
          schedule_kind: 'cron',
          cron_expr: '40 9 * * 1-5',
          patrol_mode: true,
          alert_keywords: '缺口,超时',
        }),
      )
    })
  })

  it('renders linked session jump, source doc preview chip, reminder and recurrence badges on enhanced todos', async () => {
    const onOpenSession = vi.fn()
    vi.spyOn(api, 'listAllSchedules').mockResolvedValue({ items: [] })
    vi.spyOn(api, 'listTodos').mockResolvedValue({
      items: [
        {
          id: 'todo_enh_1',
          text: '复核方案审查结论并归档',
          status: 'open',
          priority: 'high',
          due_date: '2026-12-11',
          project_key: 'k8s',
          note: '重点核对限流与熔断参数',
          linked_session_key: 'agent-1::s-review',
          source_path: '/workspace/k8s/gateway-plan.md',
          reminder_at: '2026-12-11T09:30:00+08:00',
          recurrence: 'weekly:fri',
        },
      ],
      open_count: 1,
    })

    useAstrorderStore.getState().hydrateBootstrap({
      protocol_version: 1,
      cursor: 1,
      agents: [{
        id: 'agent-1',
        kind: 'codex',
        name: 'Codex',
        status: 'ready',
        capabilities: ['chat'],
        limitation: null,
      }],
      sessions: [
        { id: 's-review', agent_id: 'agent-1', title: '网关方案只读审查', workspace: '/workspace/k8s', project_name: 'k8s', status: 'idle', updated_at: '2026-12-07T09:00:00Z' },
      ],
    })

    render(
      <MantineProvider>
        <QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}>
          <ActionInboxView onOpenSession={onOpenSession} />
        </QueryClientProvider>
      </MantineProvider>,
    )

    expect(await screen.findByText('复核方案审查结论并归档')).toBeInTheDocument()
    expect(screen.getByText('重点核对限流与熔断参数')).toBeInTheDocument()
    expect(screen.getByText('每周五')).toBeInTheDocument()

    const sessionJumpBtn = screen.getByRole('button', { name: '网关方案只读审查' })
    fireEvent.click(sessionJumpBtn)
    expect(onOpenSession).toHaveBeenCalledWith('agent-1', 's-review')

    const docBtn = screen.getByRole('button', { name: 'gateway-plan.md' })
    fireEvent.click(docBtn)
    expect(onOpenSession).toHaveBeenCalledTimes(2)
  })

  it('submits one-click decision calibration feedback with optional note from Action Inbox todo card', async () => {
    vi.spyOn(api, 'listAllSchedules').mockResolvedValue({ items: [] })
    vi.spyOn(api, 'listTodos').mockResolvedValue({
      items: [
        {
          id: 'todo_cal_1',
          text: '评估网关熔断阈值细化参数',
          status: 'open',
          priority: 'high',
          project_key: '可信空间',
        },
      ],
      open_count: 1,
    })
    const submitFeedback = vi.spyOn(api, 'submitTodoFeedback').mockResolvedValue({
      ok: true,
      feedback: {
        id: 'tfb_1',
        todo_id: 'todo_cal_1',
        todo_text: '评估网关熔断阈值细化参数',
        decision: 'fix_in_execution',
        decision_label: '降级落地调',
        reason: '留到落地联调阶段处理',
        notified_session: 'agent-1::hub-1',
        created_at: '2026-12-07T08:00:00Z',
      },
      item: {
        id: 'todo_cal_1',
        text: '评估网关熔断阈值细化参数',
        status: 'open',
        priority: 'low',
        project_key: '可信空间',
        last_decision: 'fix_in_execution',
        last_decision_note: '留到落地联调阶段处理',
      },
      notified_session: 'agent-1::hub-1',
    })

    render(
      <MantineProvider>
        <QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}>
          <ActionInboxView onOpenSession={vi.fn()} />
        </QueryClientProvider>
      </MantineProvider>,
    )

    expect(await screen.findByText('评估网关熔断阈值细化参数')).toBeInTheDocument()
    fireEvent.click(screen.getByRole('button', { name: '决策校准 评估网关熔断阈值细化参数' }))
    const noteInput = screen.getByLabelText('校准批注')
    fireEvent.change(noteInput, { target: { value: '留到落地联调阶段处理' } })
    fireEvent.click(screen.getByRole('button', { name: '降级落地调' }))

    await waitFor(() => {
      expect(submitFeedback).toHaveBeenCalledWith('todo_cal_1', {
        decision: 'fix_in_execution',
        reason: '留到落地联调阶段处理',
      })
    })
  })

  it('mounts ActionInboxPage with route-page scroll container and edits both todo title and details cleanly (IME-safe)', async () => {
    vi.spyOn(api, 'listAllSchedules').mockResolvedValue({ items: [] })
    vi.spyOn(api, 'listTodos').mockResolvedValue({
      items: [
        {
          id: 'todo_edit_1',
          text: '[可信空间] 核实强依赖无锡城市可信空间的政策依据',
          note: '12.07与万亚磊确认原始口径',
          status: 'open',
          priority: 'high',
          due_date: '2026-12-08',
        },
      ],
      open_count: 1,
    })
    const patchTodo = vi.spyOn(api, 'patchTodo').mockResolvedValue({
      id: 'todo_edit_1',
      text: '[可信空间] 核实强依赖政策依据与断联降级机制',
      note: '已补充下午周会预警要点',
      status: 'open',
      priority: 'high',
      due_date: '2026-12-08',
    })

    const { container } = render(
      <MantineProvider>
        <QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}>
          <MemoryRouter>
            <ActionInboxPage />
          </MemoryRouter>
        </QueryClientProvider>
      </MantineProvider>,
    )

    expect(container.querySelector('.route-page.action-inbox-page')).toBeInTheDocument()
    expect(await screen.findByText('[可信空间] 核实强依赖无锡城市可信空间的政策依据')).toBeInTheDocument()

    fireEvent.click(screen.getByRole('button', { name: '编辑待办 [可信空间] 核实强依赖无锡城市可信空间的政策依据' }))

    const titleField = screen.getByLabelText('编辑待办标题') as HTMLTextAreaElement
    const noteField = screen.getByLabelText('编辑待办详情') as HTMLTextAreaElement
    expect(titleField.value).toBe('[可信空间] 核实强依赖无锡城市可信空间的政策依据')
    expect(noteField.value).toBe('12.07与万亚磊确认原始口径')

    // IME-confirming Enter (keyCode 229) must NOT submit prematurely
    fireEvent.keyDown(titleField, { key: 'Enter', keyCode: 229 })
    expect(patchTodo).not.toHaveBeenCalled()

    fireEvent.change(titleField, { target: { value: '[可信空间] 核实强依赖政策依据与断联降级机制' } })
    fireEvent.change(noteField, { target: { value: '已补充下午周会预警要点' } })
    fireEvent.click(screen.getByRole('button', { name: '保存' }))

    await waitFor(() => {
      expect(patchTodo).toHaveBeenCalledWith(
        'todo_edit_1',
        expect.objectContaining({
          text: '[可信空间] 核实强依赖政策依据与断联降级机制',
          note: '已补充下午周会预警要点',
          priority: 'high',
          due_date: '2026-12-08',
        }),
      )
    })
  })

  it('aligns meeting action items with personal todos (unified layout, note/recurrence edit, calibration, delete, meeting chip)', async () => {
    vi.spyOn(api, 'listAllSchedules').mockResolvedValue({ items: [] })
    vi.spyOn(api, 'listTodos').mockResolvedValue({ items: [], open_count: 0 })
    vi.spyOn(api, 'listMeetingActionItems').mockResolvedValue({
      items: [
        {
          id: 'act_align_1',
          meeting_id: 'mtg_align_1',
          meeting_title: '合同技术条款审核职责与流程对齐',
          text: '与天涯沟通项目实施中的技术关注点',
          note: '重点关注验收环节接口边界',
          owner: '郭路伟',
          due_date: '2026-12-10',
          priority: 'high',
          status: 'open',
          recurrence: 'weekly:fri',
          project_key: '可信空间',
        },
      ],
      open_count: 1,
    })

    const patchMtg = vi.spyOn(api, 'patchMeetingActionItem').mockResolvedValue({
      id: 'act_align_1',
      meeting_id: 'mtg_align_1',
      meeting_title: '合同技术条款审核职责与流程对齐',
      text: '与天涯对齐实施关注点与验收清单',
      note: '补充安全合规条款核对',
      owner: '郭路伟',
      due_date: '2026-12-10',
      priority: 'high',
      status: 'open',
      recurrence: 'weekdays',
    })
    const fbMtg = vi.spyOn(api, 'submitMeetingActionFeedback').mockResolvedValue({
      ok: true,
      feedback: {
        id: 'tfb_mtg_1',
        todo_id: 'act_align_1',
        todo_text: '与天涯沟通项目实施中的技术关注点',
        decision: 'fix_in_execution',
        decision_label: '降级落地调',
        reason: '验收前落地跟进即可',
        notified_session: 'agent-1::hub-1',
        created_at: '2026-12-07T08:00:00Z',
      },
      item: {
        id: 'act_align_1',
        meeting_id: 'mtg_align_1',
        meeting_title: '合同技术条款审核职责与流程对齐',
        text: '与天涯沟通项目实施中的技术关注点',
        status: 'open',
        priority: 'low',
        last_decision: 'fix_in_execution',
      },
      notified_session: 'agent-1::hub-1',
    })
    const delMtg = vi.spyOn(api, 'deleteMeetingActionItem').mockResolvedValue({
      ok: true,
      item_id: 'act_align_1',
    })

    const navEvents: string[] = []
    const onNav = (e: Event) => {
      navEvents.push((e as CustomEvent<{ to: string }>).detail.to)
    }
    window.addEventListener('astrorder:navigate', onNav)

    try {
      render(
        <MantineProvider>
          <QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}>
            <ActionInboxView onOpenSession={vi.fn()} />
          </QueryClientProvider>
        </MantineProvider>,
      )

      expect(await screen.findByText('与天涯沟通项目实施中的技术关注点')).toBeInTheDocument()
      expect(screen.getByText('重点关注验收环节接口边界')).toBeInTheDocument()
      expect(screen.getByText('每周五')).toBeInTheDocument()

      // Clicking the compact meeting-minutes chip navigates directly to the source meeting
      fireEvent.click(screen.getByRole('button', { name: '合同技术条款审核职责与流程对齐' }))
      expect(navEvents).toEqual(['/meetings?id=mtg_align_1'])

      // Spacious stacked editor with title + note + recurrence + IME safety
      fireEvent.click(screen.getByRole('button', { name: '编辑会议行动项 与天涯沟通项目实施中的技术关注点' }))
      const titleField = screen.getByLabelText('编辑会议行动项标题') as HTMLTextAreaElement
      const noteField = screen.getByLabelText('编辑会议行动项详情') as HTMLTextAreaElement
      expect(titleField.value).toBe('与天涯沟通项目实施中的技术关注点')
      expect(noteField.value).toBe('重点关注验收环节接口边界')

      fireEvent.keyDown(titleField, { key: 'Enter', keyCode: 229 })
      expect(patchMtg).not.toHaveBeenCalled()

      fireEvent.change(titleField, { target: { value: '与天涯对齐实施关注点与验收清单' } })
      fireEvent.change(noteField, { target: { value: '补充安全合规条款核对' } })
      fireEvent.change(screen.getByLabelText('编辑会议行动项重复周期'), { target: { value: 'weekdays' } })
      fireEvent.click(screen.getByRole('button', { name: '保存' }))

      await waitFor(() => {
        expect(patchMtg).toHaveBeenCalledWith(
          expect.objectContaining({
            meeting_id: 'mtg_align_1',
            item_id: 'act_align_1',
            text: '与天涯对齐实施关注点与验收清单',
            note: '补充安全合规条款核对',
            owner: '郭路伟',
            due_date: '2026-12-10',
            priority: 'high',
            recurrence: 'weekdays',
          }),
        )
      })

      // One-click decision calibration on meeting action item
      fireEvent.click(screen.getByRole('button', { name: '决策校准 与天涯沟通项目实施中的技术关注点' }))
      fireEvent.change(screen.getByLabelText('校准批注'), { target: { value: '验收前落地跟进即可' } })
      fireEvent.click(screen.getByRole('button', { name: '降级落地调' }))
      await waitFor(() => {
        expect(fbMtg).toHaveBeenCalledWith({
          meeting_id: 'mtg_align_1',
          item_id: 'act_align_1',
          decision: 'fix_in_execution',
          reason: '验收前落地跟进即可',
        })
      })

      // Delete meeting action item
      fireEvent.click(screen.getByRole('button', { name: '删除会议行动项 与天涯沟通项目实施中的技术关注点' }))
      await waitFor(() => {
        expect(delMtg).toHaveBeenCalledWith('mtg_align_1', 'act_align_1')
      })
    } finally {
      window.removeEventListener('astrorder:navigate', onNav)
    }
  })
})
