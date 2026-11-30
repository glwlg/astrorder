import { afterEach, beforeEach, describe, expect, it } from 'vitest'
import {
  BUILTIN_MULTI_REVIEW_PRESETS,
  buildMultiReviewPrompt,
  CUSTOM_MULTI_REVIEW_PRESETS_STORAGE_KEY,
  deleteCustomMultiReviewPreset,
  getAllMultiReviewPresets,
  loadCustomMultiReviewPresets,
  upsertCustomMultiReviewPreset,
} from './multiReviewTemplates'

describe('multiReviewTemplates', () => {
  beforeEach(() => {
    localStorage.clear()
  })

  afterEach(() => {
    localStorage.clear()
  })

  it('defines the 3 built-in high-signal parallel review presets with 3 lenses each', () => {
    expect(BUILTIN_MULTI_REVIEW_PRESETS).toHaveLength(3)

    const [security, architecture, frontend] = BUILTIN_MULTI_REVIEW_PRESETS
    expect(security.name).toBe('安全白盒三视角审查')
    expect(security.builtin).toBe(true)
    expect(security.lenses.map((l) => l.title)).toEqual([
      '鉴权/越权与租户隔离边界',
      '注入/凭据泄漏/SSRF/反序列化',
      '并发竞态/资源耗尽与 DoS 防护',
    ])

    expect(architecture.name).toBe('架构与数据一致性三视角审查')
    expect(architecture.builtin).toBe(true)
    expect(architecture.lenses.map((l) => l.title)).toEqual([
      '数据库事务/锁与幂等性',
      '模块边界/接口契约与向后兼容',
      '异常路径/超时重试与回滚安全',
    ])

    expect(frontend.name).toBe('前端体验与性能三视角审查')
    expect(frontend.builtin).toBe(true)
    expect(frontend.lenses.map((l) => l.title)).toEqual([
      '渲染性能/重渲染与内存泄漏',
      '交互边界/空态错误态与响应式',
      '状态同步/竞态与安全校验',
    ])
  })

  it('builds a structured Chinese multi-subagent prompt with evidence, cross-check, dedup, and severity table', () => {
    const preset = BUILTIN_MULTI_REVIEW_PRESETS[0]
    const prompt = buildMultiReviewPrompt({
      presetName: preset.name,
      lenses: preset.lenses.map((lens) => ({ ...lens, enabled: true })),
      scopeKind: 'uncommitted',
      mode: 'readonly',
    })

    expect(prompt).toContain('安全白盒三视角审查')
    expect(prompt).toContain('3 个独立的只读白盒审查子代理')
    expect(prompt).toContain('子代理 1｜鉴权/越权与租户隔离边界')
    expect(prompt).toContain('子代理 2｜注入/凭据泄漏/SSRF/反序列化')
    expect(prompt).toContain('子代理 3｜并发竞态/资源耗尽与 DoS 防护')
    expect(prompt).toContain('git diff')
    expect(prompt).toContain('仅审查不改代码')
    expect(prompt).toContain('file:line')
    expect(prompt).toContain('交叉核验')
    expect(prompt).toContain('去重')
    expect(prompt).toContain('Critical / High / Medium / Low')
    expect(prompt).toContain('一键跟进修复清单')
  })

  it('adapts subagent count, scope details, execution mode, and extra focus dynamically', () => {
    const preset = BUILTIN_MULTI_REVIEW_PRESETS[1]
    const prompt = buildMultiReviewPrompt({
      presetName: preset.name,
      lenses: [
        { ...preset.lenses[0], enabled: true },
        { ...preset.lenses[1], enabled: false },
        { ...preset.lenses[2], enabled: true },
      ],
      scopeKind: 'custom_path',
      customScope: 'app-server-go/internal/relay',
      mode: 'propose_fixes',
      extraInstructions: '重点关注断线重连时的幂等消息顺序',
    })

    expect(prompt).toContain('2 个独立的只读白盒审查子代理')
    expect(prompt).toContain('子代理 1｜数据库事务/锁与幂等性')
    expect(prompt).toContain('子代理 2｜异常路径/超时重试与回滚安全')
    expect(prompt).not.toContain('模块边界/接口契约与向后兼容')
    expect(prompt).toContain('app-server-go/internal/relay')
    expect(prompt).toContain('审查后自动给出修复方案')
    expect(prompt).toContain('所有并行子代理均保持只读独立审查')
    expect(prompt).toContain('重点关注断线重连时的幂等消息顺序')
  })

  it('formats recent_commits scope with default commit count or explicit range', () => {
    const lenses = [{ id: 'a', title: '视角 A', focus: '重点 A', enabled: true }]
    const defaultRecent = buildMultiReviewPrompt({
      presetName: '测试模板',
      lenses,
      scopeKind: 'recent_commits',
      mode: 'readonly',
    })
    expect(defaultRecent).toContain('最近 5 次提交')
    expect(defaultRecent).toContain('git log -n 5 -p')

    const customRecent = buildMultiReviewPrompt({
      presetName: '测试模板',
      lenses,
      scopeKind: 'recent_commits',
      customScope: 'HEAD~3..HEAD',
      mode: 'readonly',
    })
    expect(customRecent).toContain('HEAD~3..HEAD')
  })

  it('returns an empty prompt when no lenses are enabled', () => {
    expect(
      buildMultiReviewPrompt({
        presetName: '空模板',
        lenses: [{ id: 'a', title: '视角 A', focus: '重点 A', enabled: false }],
        scopeKind: 'uncommitted',
        mode: 'readonly',
      }),
    ).toBe('')
  })

  it('creates, updates, reloads, and deletes custom presets in localStorage', () => {
    const created = upsertCustomMultiReviewPreset({
      name: 'Relay 网关发版审计',
      description: '发布前专项核查',
      lenses: [
        { title: '握手鉴权与重放保护', focus: '检查签名与时间戳防重放' },
        { title: '流控背压与连接清理', focus: '检查慢消费者与泄漏' },
      ],
    })

    expect(created.saved.builtin).toBe(false)
    expect(created.presets).toHaveLength(1)
    expect(loadCustomMultiReviewPresets()).toHaveLength(1)
    expect(getAllMultiReviewPresets()).toHaveLength(4)

    const updated = upsertCustomMultiReviewPreset({
      id: created.saved.id,
      name: 'Relay 网关发版审计 v2',
      description: '更新说明',
      lenses: [
        { title: '握手鉴权与重放保护', focus: '检查签名与时间戳防重放' },
      ],
    })
    expect(updated.presets).toHaveLength(1)
    expect(updated.saved.id).toBe(created.saved.id)
    expect(updated.saved.name).toBe('Relay 网关发版审计 v2')
    expect(updated.saved.lenses).toHaveLength(1)

    // Deleting a built-in ID is a no-op
    expect(deleteCustomMultiReviewPreset(BUILTIN_MULTI_REVIEW_PRESETS[0].id)).toHaveLength(1)

    // Deleting the custom preset removes it cleanly
    expect(deleteCustomMultiReviewPreset(created.saved.id)).toHaveLength(0)
    expect(loadCustomMultiReviewPresets()).toEqual([])
  })

  it('validates custom presets and recovers gracefully from corrupt localStorage data', () => {
    expect(() =>
      upsertCustomMultiReviewPreset({ name: '   ', lenses: [{ title: 'A', focus: 'B' }] }),
    ).toThrow(/模板名称/)
    expect(() =>
      upsertCustomMultiReviewPreset({ name: '空视角', lenses: [{ title: '   ', focus: 'B' }] }),
    ).toThrow(/审查视角/)

    localStorage.setItem(CUSTOM_MULTI_REVIEW_PRESETS_STORAGE_KEY, '{not-valid-json')
    expect(loadCustomMultiReviewPresets()).toEqual([])

    localStorage.setItem(
      CUSTOM_MULTI_REVIEW_PRESETS_STORAGE_KEY,
      JSON.stringify([
        { id: 'security-whitebox', name: '伪装内置', lenses: [{ id: 'x', title: 'X', focus: 'Y' }] },
        { id: 'valid-custom', name: '合法模板', lenses: [{ id: 'l1', title: '视角1', focus: '内容1' }] },
        { id: 'broken-custom', name: '无视角', lenses: [] },
      ]),
    )
    const loaded = loadCustomMultiReviewPresets()
    expect(loaded).toHaveLength(1)
    expect(loaded[0].id).toBe('valid-custom')
    expect(loaded[0].builtin).toBe(false)
  })
})
