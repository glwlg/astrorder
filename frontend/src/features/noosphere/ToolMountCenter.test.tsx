import { cleanup, fireEvent, render, screen } from '@testing-library/react'
import { afterEach, describe, expect, it, vi } from 'vitest'
import type { NoosphereConnectorInfo, NoosphereToolMount } from '../../api/client'
import { ToolMountCenter } from './ToolMountCenter'

afterEach(() => {
  cleanup()
})

const ALL_CONNECTORS: NoosphereConnectorInfo[] = [
  {
    id: 'web_sentinel',
    name: '网页哨兵',
    description: '实时感知浏览器待办与审批页变化并支持回写执行',
    icon: 'web-sentinel',
    available: true,
    resources: [
      {
        id: 'rule_portal',
        name: '门户待办',
        subtypes: [
          { id: 'oa_approval', name: 'OA 审批单' },
          { id: 'expense_claim', name: '报销单' },
        ],
      },
    ],
  },
  {
    id: 'gitlab_ci',
    name: 'GitLab CI',
    description: '流水线失败感知与一键派发排查',
    icon: 'git-branch',
    available: true,
    resources: [{ id: 'repo_opscore', name: 'OpsCore' }],
  },
  {
    id: 'im_bridge',
    name: '消息通道 IM',
    description: '微信 / 钉钉 / Telegram 消息感知与回复',
    icon: 'channels',
    available: false,
    unavailable_reason: '尚未绑定任何 IM 通道',
    resources: [],
  },
  {
    id: 'bastion_ssh',
    name: '堡垒机 SSH',
    description: '远程服务器巡检与只读排障',
    icon: 'xshell-bridge',
    available: true,
    resources: [],
  },
  {
    id: 'todos',
    name: '待办收件箱',
    description: '个人待办与到期事项提醒',
    icon: 'inbox',
    available: true,
    resources: [],
  },
  {
    id: 'meetings',
    name: '会议纪要',
    description: '会后行动项与决策沉淀',
    icon: 'meetings',
    available: true,
    resources: [],
  },
  {
    id: 'learning_radar',
    name: '学习雷达',
    description: '高价值论文与动态摘要筛选',
    icon: 'learning',
    available: true,
    resources: [],
  },
  {
    id: 'workspace_watch',
    name: '目录文件哨兵',
    description: '监控本地目录新增报表与文档变更',
    icon: 'folder',
    available: true,
    resources: [],
  },
]

const SAMPLE_MOUNT: NoosphereToolMount = {
  id: 'mnt_1',
  realm_id: 'realm_work',
  connector_id: 'web_sentinel',
  connector_name: '网页哨兵',
  resource_id: 'rule_portal',
  resource_name: '门户待办',
  subtype_id: 'oa_approval',
  subtype_name: 'OA 审批单',
  enabled: true,
  reasoning_tier: 'fast',
  escalate_to_flagship: true,
  autonomy_mode: 'manual',
  auto_min_confidence: 0.9,
  notify_im: true,
  stats: {
    total: 15,
    agreed: 14,
    overridden: 1,
    agreement_rate: 14 / 15,
    consecutive_agreed: 10,
    ready_for_auto: true,
  },
}

describe('ToolMountCenter', () => {
  it('renders mounted tool agreement stats, invites guarded autonomy, and persists inline setting updates + 2-click delete', () => {
    const onUpsert = vi.fn()
    const onDelete = vi.fn()

    const { rerender } = render(
      <ToolMountCenter
        realmId="realm_work"
        realmName="工作"
        mounts={[SAMPLE_MOUNT]}
        connectors={ALL_CONNECTORS}
        onUpsertMount={onUpsert}
        onDeleteMount={onDelete}
      />,
    )

    expect(screen.getByText('工具挂载中心 (1/1)')).toBeInTheDocument()
    expect(screen.getByText('网页哨兵 · 门户待办')).toBeInTheDocument()
    expect(screen.getByText('OA 审批单')).toBeInTheDocument()

    // Agreement stats + auto-autonomy invitation
    const inviteBtn = screen.getByRole('button', { name: /已连续一致 10 次，可开启自动托管/ })
    fireEvent.click(inviteBtn)
    expect(onUpsert).toHaveBeenCalledWith(
      expect.objectContaining({
        id: 'mnt_1',
        autonomy_mode: 'auto_high_confidence',
        auto_min_confidence: 0.9,
      }),
    )

    // Toggle reasoning tier to flagship
    fireEvent.change(screen.getByLabelText('推理档位'), { target: { value: 'flagship' } })
    expect(onUpsert).toHaveBeenCalledWith(
      expect.objectContaining({
        id: 'mnt_1',
        reasoning_tier: 'flagship',
        escalate_to_flagship: false,
      }),
    )

    // Toggle enabled switch off
    fireEvent.click(screen.getByLabelText('启用挂载 网页哨兵 · 门户待办'))
    expect(onUpsert).toHaveBeenCalledWith(
      expect.objectContaining({ id: 'mnt_1', enabled: false }),
    )

    // When autonomy_mode is auto_high_confidence, slider adjusts auto_min_confidence (85%..99%)
    rerender(
      <ToolMountCenter
        realmId="realm_work"
        realmName="工作"
        mounts={[{ ...SAMPLE_MOUNT, autonomy_mode: 'auto_high_confidence', auto_min_confidence: 0.92 }]}
        connectors={ALL_CONNECTORS}
        onUpsertMount={onUpsert}
        onDeleteMount={onDelete}
      />,
    )
    const slider = screen.getByLabelText('置信度门槛') as HTMLInputElement
    expect(slider.value).toBe('92')
    fireEvent.change(slider, { target: { value: '96' } })
    expect(onUpsert).toHaveBeenCalledWith(
      expect.objectContaining({ id: 'mnt_1', auto_min_confidence: 0.96 }),
    )

    // 2-click safe delete
    fireEvent.click(screen.getByRole('button', { name: '移除挂载 网页哨兵 · 门户待办' }))
    expect(onDelete).not.toHaveBeenCalled()
    fireEvent.click(screen.getByRole('button', { name: '确认移除' }))
    expect(onDelete).toHaveBeenCalledWith('mnt_1')
  })

  it('lists all 8 connectors in the add panel with availability status and submits resource + subtype mount to current realm', async () => {
    const onOpenAddPanel = vi.fn()
    const onUpsert = vi.fn()

    render(
      <ToolMountCenter
        realmId="realm_invest"
        realmName="个人投资"
        mounts={[]}
        connectors={ALL_CONNECTORS}
        onOpenAddPanel={onOpenAddPanel}
        onUpsertMount={onUpsert}
        onDeleteMount={vi.fn()}
      />,
    )

    expect(screen.getByTestId('tmc-empty-state')).toBeInTheDocument()

    // Open add panel
    fireEvent.click(screen.getByTestId('tmc-add-mount-btn'))
    expect(onOpenAddPanel).toHaveBeenCalledTimes(1)

    // All 8 Astrorder connectors are listed with availability badges
    for (const conn of ALL_CONNECTORS) {
      expect(screen.getByTestId(`tmc-connector-${conn.id}`)).toBeInTheDocument()
    }

    // Selecting unavailable connector shows unavailable_reason clearly
    fireEvent.click(screen.getByTestId('tmc-connector-im_bridge'))
    expect(screen.getByText(/尚未绑定任何 IM 通道/)).toBeInTheDocument()

    // Pick Web Sentinel -> pick resource with subtypes -> pick subtype -> switch tier -> submit
    fireEvent.click(screen.getByTestId('tmc-connector-web_sentinel'))
    fireEvent.change(screen.getByLabelText('监听资源范围'), { target: { value: 'rule_portal' } })
    fireEvent.change(screen.getByLabelText('业务子类型筛选（可选）'), { target: { value: 'expense_claim' } })
    fireEvent.change(screen.getByLabelText('研判模型档位'), { target: { value: 'flagship' } })
    fireEvent.change(screen.getByLabelText('补充偏好说明（可选）'), {
      target: { value: '差旅报销超过 5000 元需重点提醒' },
    })

    fireEvent.click(screen.getByRole('button', { name: '挂载到当前域' }))
    expect(onUpsert).toHaveBeenCalledWith(
      expect.objectContaining({
        realm_id: 'realm_invest',
        connector_id: 'web_sentinel',
        connector_name: '网页哨兵',
        resource_id: 'rule_portal',
        resource_name: '门户待办',
        subtype_id: 'expense_claim',
        subtype_name: '报销单',
        enabled: true,
        reasoning_tier: 'flagship',
        escalate_to_flagship: false,
        autonomy_mode: 'manual',
        notify_im: true,
        playbook_hint: '差旅报销超过 5000 元需重点提醒',
      }),
    )
  })
})
