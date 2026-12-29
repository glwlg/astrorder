import { cleanup, fireEvent, render, screen } from '@testing-library/react'
import { afterEach, describe, expect, it, vi } from 'vitest'
import type { NoospherePreFlightPack } from '../../api/client'
import { DecisionCard } from './DecisionCard'

afterEach(() => {
  cleanup()
})

const richPendingPack: NoospherePreFlightPack = {
  id: 'pf_rich_1',
  realm_id: 'realm_work',
  source: 'web_sentinel',
  connector_id: 'web_sentinel',
  connector_name: '网页哨兵',
  resource_id: 'rule_portal',
  resource_name: '门户待办',
  subtype_id: 'oa_change',
  subtype_name: 'OA 审批单',
  mount_id: 'mnt_oa_1',
  source_url: 'https://oa.example.com/ticket/99',
  screenshot_url: '/api/v1/attachments/shot-detail.png',
  autonomy_level: 'L3',
  status: 'pending',
  title: '核心网关证书续期变更申请',
  summary: '申请本周末自动更新内网网关 TLS 证书，不影响外部暴露面。',
  detail_fields: {
    申请人: '张敏',
    变更窗口: '周六 02:00-03:00',
    影响范围: '仅内网 API 网关',
  },
  detail_body: '已通过灰度验证并附带回滚脚本。',
  matched_principles: ['内网例行维护优先放行'],
  triggered_redlines: [],
  precedent_summary: '上周同类型证书续期选择「同意」并顺利完成',
  confidence: 0.94,
  reasoning_tier: 'escalated',
  recommendation: '符合内网例行维护准则，建议直接同意。',
  recommended_action: 'approve',
  recommended_option_id: 'approve',
  recommended_option_label: '同意并放行',
  draft_input: '同意按窗口期执行并做好回滚观察',
  options: [
    {
      id: 'approve',
      label: '同意并放行',
      style: 'primary',
      supports_input: true,
      default_input: '同意',
      input_placeholder: '请输入审批意见…',
    },
    {
      id: 'reject',
      label: '退回修改',
      style: 'danger',
      high_risk: true,
      requires_input: true,
    },
    {
      id: 'ignore',
      label: '暂忽略',
      style: 'ghost',
      no_external_exec: true,
    },
  ],
  agreement_stats: {
    total: 15,
    agreed: 14,
    overridden: 1,
    agreement_rate: 14 / 15,
    consecutive_agreed: 10,
    ready_for_auto: true,
  },
  created_at: '2026-12-08T09:30:00Z',
}

describe('DecisionCard', () => {
  it('renders rich connector header, agreement streak, native details without summary headings, and submits dynamic options with edited input + teaching reason', () => {
    const onAct = vi.fn()
    const onAskInChat = vi.fn()
    const onOpenMountSettings = vi.fn()
    const onPreviewImage = vi.fn()

    const { container } = render(
      <DecisionCard
        pack={richPendingPack}
        variant="chat"
        onAct={onAct}
        onAskInChat={onAskInChat}
        onOpenMountSettings={onOpenMountSettings}
        onPreviewImage={onPreviewImage}
      />,
    )

    // Header metadata
    expect(screen.getByText('网页哨兵 · 门户待办 / OA 审批单')).toBeInTheDocument()
    expect(screen.getByText('待我判断')).toBeInTheDocument()
    expect(screen.getByText('升级复核')).toBeInTheDocument()
    expect(screen.getByText('一致率 93% · 14/15')).toBeInTheDocument()

    // Ready-for-auto badge jumps to mount settings
    fireEvent.click(screen.getByRole('button', { name: /可开启自动托管/ }))
    expect(onOpenMountSettings).toHaveBeenCalledWith(richPendingPack)

    // Native <details> has zero headings inside <summary> (modern-web-guidance: accordion)
    const summaryEl = container.querySelector('details > summary')
    expect(summaryEl).toBeInTheDocument()
    expect(summaryEl?.querySelector('h1, h2, h3, h4, h5, h6')).toBeNull()
    expect(screen.getByText('张敏')).toBeInTheDocument()
    expect(screen.getByText('已通过灰度验证并附带回滚脚本。')).toBeInTheDocument()
    expect(screen.getByRole('link', { name: '打开原页' })).toHaveAttribute(
      'href',
      'https://oa.example.com/ticket/99',
    )
    fireEvent.click(screen.getByRole('button', { name: /查看详情截图/ }))
    expect(onPreviewImage).toHaveBeenCalledWith('/api/v1/attachments/shot-detail.png')

    // Brain judgment box
    expect(screen.getByText(/识海建议：同意并放行 · 置信度 94%/)).toBeInTheDocument()
    expect(screen.getByText('参考准则：内网例行维护优先放行')).toBeInTheDocument()
    expect(screen.getByText(/相似先例：上周同类型证书续期/)).toBeInTheDocument()

    // Inline prefilled editable input + required validation on empty reject
    const input = screen.getByLabelText('处理意见 / 回复内容') as HTMLInputElement
    expect(input.value).toBe('同意按窗口期执行并做好回滚观察')

    fireEvent.change(input, { target: { value: '   ' } })
    fireEvent.click(screen.getByRole('button', { name: /退回修改/ }))
    expect(onAct).not.toHaveBeenCalled()
    expect(screen.getByRole('alert')).toHaveTextContent('执行「退回修改」前请先填写内容')
    expect(input).toHaveAttribute('aria-invalid', 'true')

    // Filling input clears error and submits with optional teaching reason
    fireEvent.change(input, { target: { value: '请补充压测报告后再提交' } })
    expect(input).not.toHaveAttribute('aria-invalid', 'true')

    fireEvent.click(screen.getByRole('button', { name: /\+ 顺手教识海一句理由/ }))
    const reasonInput = screen.getByLabelText(/顺手教识海一句理由/)
    fireEvent.change(reasonInput, { target: { value: '周末网关变更必须附带压测报告' } })

    fireEvent.click(screen.getByRole('button', { name: /退回修改/ }))
    expect(onAct).toHaveBeenCalledWith(richPendingPack, {
      option_id: 'reject',
      user_input: '请补充压测报告后再提交',
      user_reason: '周末网关变更必须附带压测报告',
    })

    // In-chat follow-up button
    fireEvent.click(screen.getByRole('button', { name: '在对话中追问' }))
    expect(onAskInChat).toHaveBeenCalledWith(richPendingPack)
  })

  it('displays execution failure alert strip with one-click retry and manual page link', () => {
    const onAct = vi.fn()
    const failedPack: NoospherePreFlightPack = {
      ...richPendingPack,
      execution_status: 'failed',
      execution_error: '目标网页会话已过期，无法自动提交',
    }

    render(<DecisionCard pack={failedPack} onAct={onAct} />)

    expect(screen.getByText('执行未完成')).toBeInTheDocument()
    expect(screen.getByTestId('decision-card-error-pf_rich_1')).toHaveTextContent(
      '执行未完成：目标网页会话已过期，无法自动提交',
    )
    expect(screen.getByRole('link', { name: '打开原页手动处理' })).toHaveAttribute(
      'href',
      'https://oa.example.com/ticket/99',
    )

    fireEvent.click(screen.getByRole('button', { name: '一键重试' }))
    expect(onAct).toHaveBeenCalledWith(failedPack, { retry_only: true })
  })

  it('renders resolved receipts for auto-executed, overridden, and auto-reconciled states with execution screenshot preview', () => {
    const onPreviewImage = vi.fn()
    const autoExecutedPack: NoospherePreFlightPack = {
      ...richPendingPack,
      id: 'pf_auto_1',
      status: 'resolved',
      chosen_option_id: 'approve',
      chosen_option_label: '同意并放行',
      agreed_with_brain: true,
      auto_executed: true,
      execution_status: 'succeeded',
      execution_detail: '已自动填写审批意见并点击同意',
      execution_screenshot_url: '/api/v1/attachments/receipt-ok.png',
      resolved_at: '2026-12-08T09:31:00Z',
    }

    const { rerender } = render(
      <DecisionCard pack={autoExecutedPack} onAct={vi.fn()} onPreviewImage={onPreviewImage} />,
    )

    expect(screen.getByText('已自动托管')).toBeInTheDocument()
    const receipt = screen.getByTestId('decision-card-receipt-pf_auto_1')
    expect(receipt).toHaveTextContent('执行动作：同意并放行')
    expect(receipt).toHaveTextContent('已由识海自动执行')
    expect(receipt).toHaveTextContent('与识海一致')
    expect(receipt).toHaveTextContent('已自动填写审批意见并点击同意')

    fireEvent.click(screen.getByRole('button', { name: /查看执行回执截图/ }))
    expect(onPreviewImage).toHaveBeenCalledWith('/api/v1/attachments/receipt-ok.png')

    // Overridden human decision
    rerender(
      <DecisionCard
        pack={{
          ...autoExecutedPack,
          id: 'pf_overridden_1',
          auto_executed: false,
          agreed_with_brain: false,
          chosen_option_label: '退回修改',
          user_reason: '本月冻结期不放行',
        }}
        onAct={vi.fn()}
      />,
    )
    expect(screen.getByTestId('decision-card-receipt-pf_overridden_1')).toHaveTextContent('已纠偏学习')
    expect(screen.getByTestId('decision-card-receipt-pf_overridden_1')).toHaveTextContent('本月冻结期不放行')

    // Auto-reconciled upstream ticket (even if it previously had a stale execution_status='failed')
    rerender(
      <DecisionCard
        pack={{
          ...richPendingPack,
          id: 'pf_reconciled_1',
          status: 'auto_reconciled',
          execution_status: 'failed',
          execution_error: '等待浏览器扩展执行超时',
          execution_detail: '门户待办列表中该单据已消失',
        }}
        onAct={vi.fn()}
      />,
    )
    expect(screen.getByText('上游已销项')).toBeInTheDocument()
    expect(screen.queryByText('执行未完成')).not.toBeInTheDocument()
    expect(screen.queryByRole('button', { name: '一键重试' })).not.toBeInTheDocument()
    expect(screen.getByTestId('decision-card-receipt-pf_reconciled_1')).toHaveTextContent(
      '上游已处理 · 自动销项',
    )
  })

  it('falls back gracefully to legacy 确认放行 / 退回 / 忽略 buttons when options is empty', () => {
    const onAct = vi.fn()
    const legacyPack: NoospherePreFlightPack = {
      id: 'pf_legacy_1',
      realm_id: 'realm_work',
      source: 'manual',
      autonomy_level: 'L2',
      status: 'pending',
      title: '旧版预审工单',
      summary: '不带 options 字段的兼容测试',
      recommendation: '请人工确认',
      recommended_action: 'review',
      created_at: '2026-12-08T10:00:00Z',
    }

    render(<DecisionCard pack={legacyPack} onAct={onAct} />)

    fireEvent.click(screen.getByRole('button', { name: '确认放行' }))
    expect(onAct).toHaveBeenCalledWith(legacyPack, expect.objectContaining({ action: 'approve' }))

    fireEvent.click(screen.getByRole('button', { name: '退回' }))
    expect(onAct).toHaveBeenCalledWith(legacyPack, expect.objectContaining({ action: 'reject' }))

    fireEvent.click(screen.getByRole('button', { name: '忽略' }))
    expect(onAct).toHaveBeenCalledWith(legacyPack, expect.objectContaining({ action: 'dismiss' }))
  })

  it('renders Braun-ET66 live execution progress bar with role="status" and clears on resolved cards', () => {
    const onAct = vi.fn()
    const { rerender } = render(<DecisionCard pack={richPendingPack} busy onAct={onAct} />)

    const statusBar = screen.getByRole('status')
    expect(statusBar).toHaveAttribute('aria-live', 'polite')
    expect(statusBar).toHaveTextContent('正在下发指令至浏览器哨兵…')
    expect(statusBar).toHaveAttribute('data-step', 'dispatching')
    expect(statusBar.querySelector('.noo-dc-progress-dot')).toHaveAttribute('aria-hidden', 'true')

    rerender(
      <DecisionCard
        pack={richPendingPack}
        busy
        liveProgress={{ step: 'opening_detail', message: '正在打开详情页并等待加载…' }}
        onAct={onAct}
      />,
    )
    expect(screen.getByRole('status')).toHaveTextContent('正在打开详情页并等待加载…')
    expect(screen.getByRole('status')).toHaveAttribute('data-step', 'opening_detail')

    // Also renders liveProgress on pending card even when busy is false (e.g. background/auto execution)
    rerender(
      <DecisionCard
        pack={richPendingPack}
        busy={false}
        liveProgress={{ step: 'executing_action', message: '正在执行「同意并放行」…' }}
        onAct={onAct}
      />,
    )
    expect(screen.getByRole('status')).toHaveTextContent('正在执行「同意并放行」…')

    // Never renders live progress on non-pending (resolved) cards
    rerender(
      <DecisionCard
        pack={{ ...richPendingPack, status: 'resolved', chosen_option_label: '同意并放行' }}
        busy={false}
        liveProgress={{ step: 'capturing_receipt', message: '操作已触发，正在确认结果与截取回执…' }}
        onAct={onAct}
      />,
    )
    expect(screen.queryByRole('status')).not.toBeInTheDocument()
  })

  it('shows accurate non-sentinel busy status for meeting cards, reevaluation, and local options, and deduplicates source label', () => {
    const meetingPack: NoospherePreFlightPack = {
      id: 'pf_meeting_1',
      realm_id: 'realm_work',
      source: 'meetings',
      connector_id: 'meetings',
      connector_name: '会议纪要',
      resource_name: '会议纪要',
      autonomy_level: 'L2',
      status: 'pending',
      title: '财务系统接入范围与系统梳理分工确认',
      summary: '会议明确财务系统接入范围。',
      recommendation: '沉淀进识海记忆',
      recommended_action: 'approve',
      options: [
        { id: 'save_memory', label: '沉淀进识海记忆', style: 'primary', no_external_exec: true },
        { id: 'ignore', label: '忽略', style: 'ghost', no_external_exec: true },
      ],
      created_at: '2026-12-14T06:23:00Z',
    }
    const onAct = vi.fn()
    const onReevaluate = vi.fn()
    const { rerender } = render(
      <DecisionCard pack={meetingPack} busy={false} onAct={onAct} onReevaluate={onReevaluate} />,
    )

    // Deduplicated source pill: 会议纪要 (not 会议纪要 · 会议纪要)
    expect(screen.getByTitle('会议纪要')).toHaveTextContent('会议纪要')

    // Clicking 重审 then transitioning to busy shows reevaluation text (never browser sentinel)
    fireEvent.click(screen.getByRole('button', { name: `重新预审 ${meetingPack.title}` }))
    rerender(<DecisionCard pack={meetingPack} busy onAct={onAct} onReevaluate={onReevaluate} />)
    expect(screen.getByRole('status')).toHaveTextContent('正在使用识海准则重新研判…')
    expect(screen.getByRole('status')).toHaveAttribute('data-step', 'reevaluating')

    // Clicking a meeting action shows generic execution text (never browser sentinel)
    rerender(<DecisionCard pack={meetingPack} busy={false} onAct={onAct} onReevaluate={onReevaluate} />)
    fireEvent.click(screen.getByRole('button', { name: '沉淀进识海记忆' }))
    rerender(<DecisionCard pack={meetingPack} busy onAct={onAct} onReevaluate={onReevaluate} />)
    expect(screen.getByRole('status')).toHaveTextContent('正在执行操作…')
    expect(screen.getByRole('status')).toHaveAttribute('data-step', 'executing')

    // Clicking 刷新详情 on a web_sentinel card shows sentinel detail fetch text
    rerender(<DecisionCard pack={richPendingPack} busy={false} onAct={onAct} onReevaluate={onReevaluate} />)
    fireEvent.click(screen.getByRole('button', { name: `刷新详情 ${richPendingPack.title}` }))
    rerender(<DecisionCard pack={richPendingPack} busy onAct={onAct} onReevaluate={onReevaluate} />)
    expect(screen.getByRole('status')).toHaveTextContent('正在通过浏览器哨兵抓取最新详情…')
    expect(screen.getByRole('status')).toHaveAttribute('data-step', 'refreshing_detail')
  })

  it('does NOT pass draft_input as user_input when clicking an option that neither supports nor requires input', () => {
    const onAct = vi.fn()
    const clickOnlyApprovePack: NoospherePreFlightPack = {
      ...richPendingPack,
      id: 'pf_click_only_1',
      draft_input: '已核对范围与底线，符合例行规范',
      options: [
        {
          id: 'approve_click',
          label: '同 意',
          style: 'primary',
          supports_input: false,
          requires_input: false,
        },
        {
          id: 'reject_with_note',
          label: '退回修改',
          style: 'danger',
          requires_input: true,
        },
      ],
    }

    render(<DecisionCard pack={clickOnlyApprovePack} onAct={onAct} />)

    // Clicking a 1-step click option without input support must send user_input: undefined
    fireEvent.click(screen.getByRole('button', { name: '同 意' }))
    expect(onAct).toHaveBeenCalledWith(clickOnlyApprovePack, {
      option_id: 'approve_click',
      user_input: undefined,
      user_reason: undefined,
    })

    // Clicking an option that requires_input still sends the prefilled draft_input
    fireEvent.click(screen.getByRole('button', { name: '退回修改' }))
    expect(onAct).toHaveBeenLastCalledWith(clickOnlyApprovePack, {
      option_id: 'reject_with_note',
      user_input: '已核对范围与底线，符合例行规范',
      user_reason: undefined,
    })
  })

  it('renders multiline fields as full-width structured rows and wires live 刷新详情 button with refresh metadata', () => {
    const onAct = vi.fn()
    const onReevaluate = vi.fn()
    const multilinePack: NoospherePreFlightPack = {
      ...richPendingPack,
      id: 'pf_multiline_1',
      detail_refreshed_at: '2026-12-10T02:20:00Z',
      detail_refresh_note: '浏览器扩展当前离线，已基于已有详情重新研判',
      detail_fields: {
        发起人: '公令辉',
        流转意见:
          '公令辉 · [开始 / 提交] · 2026-12-10 09:14\n杨阳 · [运维管理人员评估 / 同意] · 2026-12-10 09:30',
        说明: '这是一段超过四十八个字符的单行详细变更说明文本用于测试自动跨两列通栏展示排版不会挤在半边窄列里',
      },
    }

    const { container } = render(
      <DecisionCard pack={multilinePack} onAct={onAct} onReevaluate={onReevaluate} />,
    )

    // Structured multiline rows rendered full-width
    const listItems = container.querySelectorAll('.noo-dc-kv-lines .noo-dc-kv-line')
    expect(listItems).toHaveLength(2)
    expect(listItems[0]).toHaveTextContent('公令辉 · [开始 / 提交] · 2026-12-10 09:14')
    expect(listItems[1]).toHaveTextContent('杨阳 · [运维管理人员评估 / 同意] · 2026-12-10 09:30')

    // Both multiline and long single-line rows span full width (.is-wide), short field stays compact
    const wideRows = container.querySelectorAll('.noo-dc-kv-row.is-wide')
    expect(wideRows).toHaveLength(2)

    // Refresh timestamp and note rendered cleanly
    expect(container.querySelector('.noo-dc-refresh-stamp')).toHaveTextContent(/更新于/)
    expect(screen.getByRole('status')).toHaveTextContent('浏览器扩展当前离线')

    // Live refresh button calls onReevaluate(pack, { refresh_detail: true })
    fireEvent.click(screen.getByRole('button', { name: `刷新详情 ${multilinePack.title}` }))
    expect(onReevaluate).toHaveBeenCalledWith(multilinePack, { refresh_detail: true })

    // Ordinary reevaluate button calls onReevaluate(pack)
    fireEvent.click(screen.getByRole('button', { name: `重新预审 ${multilinePack.title}` }))
    expect(onReevaluate).toHaveBeenLastCalledWith(multilinePack)
  })

  it('renders waiting precondition state without highlighting approve, supports inline 暂缓等待 deferral, and shows timing_drift badge on resolved receipts', () => {
    const onAct = vi.fn()
    const waitingPack: NoospherePreFlightPack = {
      ...richPendingPack,
      id: 'pf_wait_1',
      recommended_action: 'wait',
      recommended_option_id: '',
      recommended_option_label: '',
      wait_condition: '等待其他小组长在流转意见中同意后再放行',
      recommendation: '流转意见仅含提交记录，建议暂缓等待',
    }

    const { rerender } = render(<DecisionCard pack={waitingPack} onAct={onAct} />)
    expect(screen.getByText('等待前置条件')).toBeInTheDocument()
    expect(screen.getByText(/识海建议：暂缓等待/)).toBeInTheDocument()
    expect(screen.getByText('等待其他小组长在流转意见中同意后再放行')).toBeInTheDocument()
    expect(screen.queryByText('推荐')).not.toBeInTheDocument()

    // Click 暂缓等待 -> opens inline panel -> confirms defer with wait option_id
    fireEvent.click(screen.getByRole('button', { name: '暂缓等待' }))
    expect(screen.getByTestId('decision-card-defer-panel-pf_wait_1')).toBeInTheDocument()
    fireEvent.click(screen.getByRole('button', { name: '确认暂缓' }))
    expect(onAct).toHaveBeenLastCalledWith(waitingPack, {
      action: 'defer',
      option_id: 'wait',
      user_reason: '等待其他小组长在流转意见中同意后再放行',
    })

    // Resolved pack with timing_drift shows explicit warning pill instead of 与识海一致
    const driftResolvedPack: NoospherePreFlightPack = {
      ...richPendingPack,
      id: 'pf_drift_1',
      status: 'resolved',
      chosen_option_id: 'approve',
      chosen_option_label: '同意并放行',
      agreed_with_brain: false,
      timing_drift: true,
      resolved_at: '2026-12-16T06:00:00Z',
    }
    rerender(<DecisionCard pack={driftResolvedPack} onAct={onAct} />)
    expect(screen.getByText('时机错位（详情更新后放行）')).toBeInTheDocument()
  })

  it('renders interactive form_fields dropdowns with pre-selection badge, required validation, form_values submission, and resolved receipt', () => {
    const onAct = vi.fn()
    const dropdownPack: NoospherePreFlightPack = {
      ...richPendingPack,
      id: 'pf_dropdown_1',
      form_fields: [
        {
          key: '影响范围',
          label: '影响范围',
          kind: 'select',
          selector: '#field16025',
          options: ['一级', '二级', '三级', '紧急'],
          required: true,
        },
        {
          key: '变更类型',
          label: '变更类型',
          kind: 'select',
          selector: '[data-fieldmark="change_type"]',
          options: ['常规变更', '紧急变更'],
          current_value: '常规变更',
        },
      ],
      draft_form_values: {},
    }

    const { rerender } = render(<DecisionCard pack={dropdownPack} onAct={onAct} />)

    // Renders both dropdowns, showing required indicator and 原页已选 badge
    expect(screen.getByTestId('decision-card-form-fields-pf_dropdown_1')).toBeInTheDocument()
    const impactSelect = screen.getByLabelText(/影响范围/) as HTMLSelectElement
    const typeSelect = screen.getByLabelText(/变更类型/) as HTMLSelectElement
    expect(impactSelect.value).toBe('')
    expect(typeSelect.value).toBe('常规变更')
    expect(screen.getByText('原页已选')).toBeInTheDocument()

    // Clicking approve without selecting required 影响范围 is blocked with alert
    fireEvent.click(screen.getByRole('button', { name: /同意并放行/ }))
    expect(onAct).not.toHaveBeenCalled()
    expect(screen.getByRole('alert')).toHaveTextContent('执行「同意并放行」前请先选择必填项「影响范围」')
    expect(impactSelect).toHaveAttribute('aria-invalid', 'true')

    // Reject / ignore options are NOT blocked by missing required dropdown
    fireEvent.click(screen.getByRole('button', { name: /暂忽略/ }))
    expect(onAct).toHaveBeenCalledWith(dropdownPack, {
      option_id: 'ignore',
      user_input: undefined,
      user_reason: undefined,
    })
    onAct.mockClear()

    // Choosing 三级 clears error and submits form_values alongside option_id + user_input
    fireEvent.change(impactSelect, { target: { value: '三级' } })
    expect(impactSelect).not.toHaveAttribute('aria-invalid', 'true')
    fireEvent.click(screen.getByRole('button', { name: /同意并放行/ }))
    expect(onAct).toHaveBeenCalledWith(dropdownPack, {
      option_id: 'approve',
      user_input: '同意按窗口期执行并做好回滚观察',
      form_values: {
        影响范围: '三级',
        变更类型: '常规变更',
      },
      user_reason: undefined,
    })

    // Pack with AI draft_form_values shows 识海预选 badge and preselects option
    rerender(
      <DecisionCard
        pack={{
          ...dropdownPack,
          id: 'pf_dropdown_ai',
          draft_form_values: { 影响范围: '二级' },
        }}
        onAct={onAct}
      />,
    )
    expect(screen.getByText('识海预选')).toBeInTheDocument()
    expect((screen.getByLabelText(/影响范围/) as HTMLSelectElement).value).toBe('二级')

    // Resolved pack displays 已选表单 in receipt
    rerender(
      <DecisionCard
        pack={{
          ...dropdownPack,
          id: 'pf_dropdown_resolved',
          status: 'resolved',
          chosen_option_id: 'approve',
          chosen_option_label: '同意并放行',
          form_values: { 影响范围: '三级', 变更类型: '常规变更' },
          resolved_at: '2026-12-25T10:15:00Z',
        }}
        onAct={onAct}
      />,
    )
    const receipt = screen.getByTestId('decision-card-receipt-pf_dropdown_resolved')
    expect(receipt).toHaveTextContent('已选表单：影响范围：三级 · 变更类型：常规变更')
  })

  it('hydrates required dropdown from detail_fields when earlier approver already selected a value', () => {
    const onAct = vi.fn()
    const alreadyFilledPack: NoospherePreFlightPack = {
      ...richPendingPack,
      id: 'pf_dropdown_detail_hydrated',
      detail_fields: {
        ...richPendingPack.detail_fields,
        影响范围: '一级',
      },
      form_fields: [
        {
          key: '影响范围',
          label: '影响范围',
          kind: 'select',
          selector: '#weaSelect_4',
          options: ['一级', '二级', '三级', '紧急'],
          required: true,
        },
      ],
      draft_form_values: {},
    }

    render(<DecisionCard pack={alreadyFilledPack} onAct={onAct} />)
    const impactSelect = screen.getByLabelText(/影响范围/) as HTMLSelectElement
    expect(impactSelect.value).toBe('一级')
    expect(screen.getByText('原页已选')).toBeInTheDocument()

    // Approving succeeds in 1 click without forcing the reviewer to re-select
    fireEvent.click(screen.getByRole('button', { name: /同意并放行/ }))
    expect(onAct).toHaveBeenCalledTimes(1)
  })
})
