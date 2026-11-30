import { MantineProvider } from '@mantine/core'
import { cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { MultiAgentReviewModal } from './MultiAgentReviewModal'
import { loadCustomMultiReviewPresets } from './multiReviewTemplates'

describe('MultiAgentReviewModal', () => {
  beforeEach(() => {
    localStorage.clear()
  })

  afterEach(() => {
    cleanup()
    localStorage.clear()
    vi.restoreAllMocks()
  })

  function renderModal(overrides: Partial<React.ComponentProps<typeof MultiAgentReviewModal>> = {}) {
    const onClose = vi.fn()
    const onDispatch = vi.fn<(prompt: string) => void | Promise<void>>()
    const onInsertToComposer = vi.fn<(prompt: string) => void>()
    const view = render(
      <MantineProvider>
        <MultiAgentReviewModal
          opened
          workspace="/workspace/astrorder"
          onClose={onClose}
          onDispatch={onDispatch}
          onInsertToComposer={onInsertToComposer}
          {...overrides}
        />
      </MantineProvider>,
    )
    return { ...view, onClose, onDispatch, onInsertToComposer }
  }

  it('switches built-in presets, updates lenses & live preview, and dispatches review prompt', async () => {
    const { onDispatch, onClose } = renderModal()

    const preview = screen.getByLabelText('生成的并行审查提示词预览')
    expect(preview.textContent).toContain('安全白盒三视角审查')
    expect(preview.textContent).toContain('3 个独立的只读白盒审查子代理')
    expect(preview.textContent).toContain('鉴权/越权与租户隔离边界')

    fireEvent.click(screen.getByRole('button', { name: /架构与数据一致性三视角审查/ }))
    expect(preview.textContent).toContain('架构与数据一致性三视角审查')
    expect(preview.textContent).toContain('数据库事务/锁与幂等性')

    fireEvent.click(screen.getByRole('button', { name: /前端体验与性能三视角审查/ }))
    expect(preview.textContent).toContain('渲染性能/重渲染与内存泄漏')

    fireEvent.click(screen.getByRole('button', { name: '立即派发审查' }))
    await waitFor(() => expect(onDispatch).toHaveBeenCalledOnce())
    expect(onDispatch.mock.calls[0][0]).toContain('前端体验与性能三视角审查')
    expect(onDispatch.mock.calls[0][0]).toContain('file:line')
    expect(onClose).toHaveBeenCalledOnce()
  })

  it('allows toggling, editing, and adding review lenses and blocks dispatch when none are enabled', () => {
    renderModal()
    const preview = screen.getByLabelText('生成的并行审查提示词预览')

    // Uncheck first lens -> 2 active subagents
    const firstCheckbox = screen.getByRole('checkbox', { name: '启用视角：鉴权/越权与租户隔离边界' })
    fireEvent.click(firstCheckbox)
    expect(preview.textContent).toContain('2 个独立的只读白盒审查子代理')
    expect(preview.textContent).not.toContain('鉴权/越权与租户隔离边界')

    // Uncheck remaining 2 lenses -> validation alert & buttons disabled
    fireEvent.click(screen.getByRole('checkbox', { name: '启用视角：注入/凭据泄漏/SSRF/反序列化' }))
    fireEvent.click(screen.getByRole('checkbox', { name: '启用视角：并发竞态/资源耗尽与 DoS 防护' }))
    expect(screen.getByRole('alert')).toHaveTextContent('请至少启用 1 个包含名称的审查视角')
    expect(screen.getByRole('button', { name: '立即派发审查' })).toBeDisabled()
    expect(screen.getByRole('button', { name: '填入输入框' })).toBeDisabled()

    // Re-enable first lens and edit its title & focus
    fireEvent.click(firstCheckbox)
    fireEvent.click(screen.getByRole('button', { name: '编辑视角：鉴权/越权与租户隔离边界' }))
    fireEvent.change(screen.getByLabelText('视角名称'), { target: { value: 'Relay 租户隔离专项' } })
    fireEvent.change(screen.getByLabelText('审查重点'), { target: { value: '逐条核查租户 ID 透传与越权访问。' } })
    fireEvent.click(screen.getByRole('button', { name: '完成编辑' }))
    expect(preview.textContent).toContain('子代理 1｜Relay 租户隔离专项')
    expect(preview.textContent).toContain('逐条核查租户 ID 透传与越权访问。')

    // Add a custom lens
    fireEvent.click(screen.getByRole('button', { name: '添加视角' }))
    expect(preview.textContent).toContain('2 个独立的只读白盒审查子代理')
  })

  it('switches scope and execution mode and inserts prompt into composer', () => {
    const { onInsertToComposer, onClose } = renderModal()
    const preview = screen.getByLabelText('生成的并行审查提示词预览')

    // Switch to custom_path scope -> requires path input
    fireEvent.click(screen.getByText('指定模块或目录'))
    expect(screen.getByRole('button', { name: '填入输入框' })).toBeDisabled()
    expect(screen.getByRole('button', { name: '立即派发审查' })).toBeDisabled()

    fireEvent.change(screen.getByLabelText(/目标模块或目录/), {
      target: { value: 'app-server-go/internal/relay' },
    })
    expect(preview.textContent).toContain('app-server-go/internal/relay')

    // Toggle execution mode to propose_fixes
    fireEvent.click(screen.getByText('审查后自动给出修复方案'))
    expect(preview.textContent).toContain('审查后自动给出修复方案')

    // Toggle preview collapse and expand
    fireEvent.click(screen.getByRole('button', { name: '收起预览' }))
    expect(screen.queryByLabelText('生成的并行审查提示词预览')).not.toBeInTheDocument()
    fireEvent.click(screen.getByRole('button', { name: '展开预览' }))
    expect(screen.getByLabelText('生成的并行审查提示词预览')).toBeInTheDocument()

    // Insert into composer
    fireEvent.click(screen.getByRole('button', { name: '填入输入框' }))
    expect(onInsertToComposer).toHaveBeenCalledOnce()
    expect(onInsertToComposer.mock.calls[0][0]).toContain('app-server-go/internal/relay')
    expect(onInsertToComposer.mock.calls[0][0]).toContain('审查后自动给出修复方案')
    expect(onClose).toHaveBeenCalledOnce()
  })

  it('supports creating, editing, persisting, and deleting a custom preset', () => {
    renderModal()

    // Create a custom preset
    fireEvent.click(screen.getByRole('button', { name: '新建模板' }))
    fireEvent.change(screen.getByLabelText(/模板名称/), { target: { value: '支付链路发版审计' } })
    fireEvent.change(screen.getByLabelText('视角 1 名称'), { target: { value: '资金幂等与对账' } })
    fireEvent.change(screen.getByLabelText('视角 1 审查重点'), { target: { value: '检查扣款重入与对账单一致性。' } })
    fireEvent.click(screen.getByRole('button', { name: '保存模板' }))

    expect(loadCustomMultiReviewPresets()).toHaveLength(1)
    expect(loadCustomMultiReviewPresets()[0].name).toBe('支付链路发版审计')
    expect(screen.getByLabelText('生成的并行审查提示词预览').textContent).toContain('支付链路发版审计')
    expect(screen.getByLabelText('生成的并行审查提示词预览').textContent).toContain('资金幂等与对账')

    // Edit the saved custom preset
    fireEvent.click(screen.getByRole('button', { name: '编辑自定义模板 支付链路发版审计' }))
    fireEvent.change(screen.getByLabelText(/模板名称/), { target: { value: '支付链路发版审计 v2' } })
    fireEvent.click(screen.getByRole('button', { name: '保存模板' }))
    expect(loadCustomMultiReviewPresets()[0].name).toBe('支付链路发版审计 v2')

    // Delete the custom preset -> falls back cleanly to built-in preset
    fireEvent.click(screen.getByRole('button', { name: '删除自定义模板 支付链路发版审计 v2' }))
    expect(loadCustomMultiReviewPresets()).toHaveLength(0)
    expect(screen.getByLabelText('生成的并行审查提示词预览').textContent).toContain('安全白盒三视角审查')
  })
})
