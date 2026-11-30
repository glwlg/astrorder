export interface ReviewLens {
  id: string
  title: string
  focus: string
  enabled?: boolean
}

export interface MultiReviewPreset {
  id: string
  name: string
  shortLabel: string
  category: string
  description: string
  builtin: boolean
  lenses: ReviewLens[]
}

export type ReviewScopeKind = 'uncommitted' | 'recent_commits' | 'custom_path'

export type ReviewExecutionMode = 'readonly' | 'propose_fixes'

export interface MultiReviewConfig {
  presetName: string
  lenses: ReviewLens[]
  scopeKind: ReviewScopeKind
  customScope?: string
  recentCommitCount?: number
  mode: ReviewExecutionMode
  extraInstructions?: string
}

export const CUSTOM_MULTI_REVIEW_PRESETS_STORAGE_KEY = 'astrorder:multi-review-presets:v1'

export const BUILTIN_MULTI_REVIEW_PRESETS: readonly MultiReviewPreset[] = [
  {
    id: 'security-whitebox',
    name: '安全白盒三视角审查',
    shortLabel: '安全白盒',
    category: '安全审计',
    description: '并发启动 3 个只读子代理，围绕鉴权隔离、注入泄漏与并发 DoS 开展源码级白盒安全审计',
    builtin: true,
    lenses: [
      {
        id: 'sec-auth-tenant',
        title: '鉴权/越权与租户隔离边界',
        focus: '排查认证绕过、横向/纵向越权（IDOR/BOLA）、RBAC/ACL 权限校验缺失、Token/Session 生命周期与伪造风险，以及多租户/工作区/连接维度的数据与路径隔离边界。',
      },
      {
        id: 'sec-injection-secrets-ssrf',
        title: '注入/凭据泄漏/SSRF/反序列化',
        focus: '排查 SQL/命令/模板/路径穿越/XSS 注入、硬编码或日志泄漏的密钥与 Token、SSRF 与开放重定向，以及不安全反序列化、原型污染和危险动态执行。',
      },
      {
        id: 'sec-concurrency-dos',
        title: '并发竞态/资源耗尽与 DoS 防护',
        focus: '排查 TOCTOU 竞态与锁竞争、无界内存/连接/协程/文件句柄增长、请求体与循环无上限、缺少限流/超时/背压保护，以及 ReDoS 或算法复杂度放大导致的拒绝服务风险。',
      },
    ],
  },
  {
    id: 'architecture-consistency',
    name: '架构与数据一致性三视角审查',
    shortLabel: '架构与一致性',
    category: '架构可靠性',
    description: '并发审视数据库事务幂等、模块契约兼容性及异常回滚路径，提前拦截隐蔽数据损坏',
    builtin: true,
    lenses: [
      {
        id: 'arch-tx-idempotency',
        title: '数据库事务/锁与幂等性',
        focus: '审查事务边界与隔离级别、跨表/跨状态写入的原子性、锁顺序与潜在死锁、并发更新丢失，以及消息重试与重复提交场景下的幂等键和状态机守卫。',
      },
      {
        id: 'arch-contract-compat',
        title: '模块边界/接口契约与向后兼容',
        focus: '审查模块职责边界与循环依赖、API/RPC/持久化 Schema 的向后兼容性、字段空值与默认值演进风险，以及跨层不变量和错误码语义是否一致。',
      },
      {
        id: 'arch-error-rollback',
        title: '异常路径/超时重试与回滚安全',
        focus: '审查被吞掉的错误、缺失的超时与 Context 取消传递、无退避的重试风暴、部分失败后的补偿与回滚安全性，以及进程崩溃重启后的恢复一致性。',
      },
    ],
  },
  {
    id: 'frontend-ux-perf',
    name: '前端体验与性能三视角审查',
    shortLabel: '前端性能体验',
    category: '前端工程',
    description: '并发排查渲染重绘与内存泄漏、交互边界与响应式体验、以及异步状态竞态和安全校验',
    builtin: true,
    lenses: [
      {
        id: 'fe-render-memory',
        title: '渲染性能/重渲染与内存泄漏',
        focus: '排查高频无效重渲染、不稳定的回调/Selector/依赖数组、长列表未虚拟化或主线程长任务（LoAF），以及事件监听、定时器、Observer、ObjectURL 和订阅未清理导致的内存泄漏。',
      },
      {
        id: 'fe-ux-edge-responsive',
        title: '交互边界/空态错误态与响应式',
        focus: '排查加载态/空态/错误态/断网态缺失、表单重复提交防护、键盘导航与焦点管理（含中文输入法组合态 IME）、极端文案溢出及窄屏/移动端响应式布局错位。',
      },
      {
        id: 'fe-state-race-security',
        title: '状态同步/竞态与安全校验',
        focus: '排查切换会话/页签时的异步竞态与过期响应覆盖新状态、乐观更新失败回滚不一致、XSS/不安全 HTML 与危险链接协议（javascript:）校验，以及本地存储异常容错。',
      },
    ],
  },
] as const

const BUILTIN_PRESET_IDS = new Set(BUILTIN_MULTI_REVIEW_PRESETS.map((preset) => preset.id))

function getStorage(): Storage | null {
  try {
    if (typeof localStorage === 'undefined') return null
    return localStorage
  } catch {
    return null
  }
}

export function createLensId(prefix = 'lens'): string {
  return `${prefix}-${Date.now().toString(36)}-${Math.random().toString(36).slice(2, 6)}`
}

export function createCustomPresetId(): string {
  return `custom-${Date.now().toString(36)}-${Math.random().toString(36).slice(2, 6)}`
}

function sanitizeLens(raw: unknown, index: number): ReviewLens | null {
  if (!raw || typeof raw !== 'object') return null
  const candidate = raw as Partial<ReviewLens>
  const title = typeof candidate.title === 'string' ? candidate.title.trim() : ''
  if (!title) return null
  const focus = typeof candidate.focus === 'string' ? candidate.focus.trim() : ''
  const id = typeof candidate.id === 'string' && candidate.id.trim()
    ? candidate.id.trim()
    : `lens-${index + 1}`
  return {
    id,
    title,
    focus: focus || `围绕「${title}」开展深度源码级白盒排查，定位真实可触发缺陷。`,
  }
}

function sanitizeCustomPreset(raw: unknown): MultiReviewPreset | null {
  if (!raw || typeof raw !== 'object') return null
  const candidate = raw as Partial<MultiReviewPreset>
  const id = typeof candidate.id === 'string' ? candidate.id.trim() : ''
  const name = typeof candidate.name === 'string' ? candidate.name.trim() : ''
  if (!id || !name || BUILTIN_PRESET_IDS.has(id)) return null
  const rawLenses = Array.isArray(candidate.lenses) ? candidate.lenses : []
  const lenses = rawLenses
    .map((item, idx) => sanitizeLens(item, idx))
    .filter((item): item is ReviewLens => item !== null)
  if (lenses.length === 0) return null
  const shortLabel = typeof candidate.shortLabel === 'string' && candidate.shortLabel.trim()
    ? candidate.shortLabel.trim()
    : name.slice(0, 12)
  const category = typeof candidate.category === 'string' && candidate.category.trim()
    ? candidate.category.trim()
    : '自定义模板'
  const description = typeof candidate.description === 'string' && candidate.description.trim()
    ? candidate.description.trim()
    : `自定义 ${lenses.length} 视角并行白盒审查模板`
  return {
    id,
    name,
    shortLabel,
    category,
    description,
    builtin: false,
    lenses,
  }
}

export function loadCustomMultiReviewPresets(): MultiReviewPreset[] {
  const storage = getStorage()
  if (!storage) return []
  try {
    const raw = storage.getItem(CUSTOM_MULTI_REVIEW_PRESETS_STORAGE_KEY)
    if (!raw) return []
    const parsed = JSON.parse(raw)
    if (!Array.isArray(parsed)) return []
    const seen = new Set<string>()
    const result: MultiReviewPreset[] = []
    for (const item of parsed) {
      const normalized = sanitizeCustomPreset(item)
      if (!normalized || seen.has(normalized.id)) continue
      seen.add(normalized.id)
      result.push(normalized)
    }
    return result
  } catch {
    return []
  }
}

export function saveCustomMultiReviewPresets(presets: MultiReviewPreset[]): MultiReviewPreset[] {
  const normalized: MultiReviewPreset[] = []
  const seen = new Set<string>()
  for (const preset of presets) {
    const clean = sanitizeCustomPreset({ ...preset, builtin: false })
    if (!clean || seen.has(clean.id)) continue
    seen.add(clean.id)
    normalized.push(clean)
  }
  const storage = getStorage()
  if (storage) {
    try {
      storage.setItem(CUSTOM_MULTI_REVIEW_PRESETS_STORAGE_KEY, JSON.stringify(normalized))
    } catch {
      // Ignore storage quota/security failures so the in-memory UI still functions.
    }
  }
  return normalized
}

export interface UpsertCustomPresetInput {
  id?: string
  name: string
  shortLabel?: string
  category?: string
  description?: string
  lenses: Array<{ id?: string; title: string; focus: string }>
}

export function upsertCustomMultiReviewPreset(
  input: UpsertCustomPresetInput,
): { saved: MultiReviewPreset; presets: MultiReviewPreset[] } {
  const name = input.name.trim()
  if (!name) {
    throw new Error('请填写自定义模板名称')
  }
  const lenses = input.lenses
    .map((item, idx) => sanitizeLens({ ...item, id: item.id || createLensId(`custom-lens-${idx + 1}`) }, idx))
    .filter((item): item is ReviewLens => item !== null)
  if (lenses.length === 0) {
    throw new Error('请至少配置 1 个有效的审查视角')
  }
  const requestedId = input.id?.trim()
  const id = requestedId && !BUILTIN_PRESET_IDS.has(requestedId) ? requestedId : createCustomPresetId()
  const saved: MultiReviewPreset = {
    id,
    name,
    shortLabel: input.shortLabel?.trim() || name.slice(0, 12),
    category: input.category?.trim() || '自定义模板',
    description: input.description?.trim() || `自定义 ${lenses.length} 视角并行白盒审查模板`,
    builtin: false,
    lenses,
  }
  const existing = loadCustomMultiReviewPresets()
  const idx = existing.findIndex((item) => item.id === saved.id)
  const next = idx >= 0
    ? existing.map((item, index) => (index === idx ? saved : item))
    : [...existing, saved]
  const persisted = saveCustomMultiReviewPresets(next)
  return { saved, presets: persisted }
}

export function deleteCustomMultiReviewPreset(id: string): MultiReviewPreset[] {
  if (!id || BUILTIN_PRESET_IDS.has(id)) {
    return loadCustomMultiReviewPresets()
  }
  const next = loadCustomMultiReviewPresets().filter((item) => item.id !== id)
  return saveCustomMultiReviewPresets(next)
}

export function getAllMultiReviewPresets(): MultiReviewPreset[] {
  return [...BUILTIN_MULTI_REVIEW_PRESETS, ...loadCustomMultiReviewPresets()]
}

function formatScopeSection(config: MultiReviewConfig): string {
  const customScope = config.customScope?.trim() || ''
  if (config.scopeKind === 'uncommitted') {
    return '- **当前未提交改动（git diff）**：请优先结合 `git status`、`git diff` 与 `git diff --cached` 定位全部变更，并沿调用链向上下游读取相关真实源码做完整白盒审查。'
  }
  if (config.scopeKind === 'recent_commits') {
    if (customScope) {
      return `- **最近提交（范围：\`${customScope}\`）**：请优先通过 \`git log -p\` / \`git diff\` 审查上述提交范围的改动，并追踪受影响的上下游调用链源码进行白盒验证。`
    }
    const count = config.recentCommitCount && config.recentCommitCount > 0 ? Math.floor(config.recentCommitCount) : 5
    return `- **最近提交（最近 ${count} 次提交）**：请优先检查 \`git log -n ${count} -p\` 涉及的全部变更，并沿调用链读取受影响的上下文源码进行完整白盒审查。`
  }
  const target = customScope || '（未指定具体路径，请先确认目标模块或目录）'
  return `- **指定模块或目录**：\`${target}\`。请对该范围下的入口文件、核心实现、状态流转与外部边界开展完整源码级白盒审查。`
}

export function buildMultiReviewPrompt(config: MultiReviewConfig): string {
  const activeLenses = config.lenses
    .filter((lens) => lens.enabled !== false && lens.title.trim().length > 0)
    .map((lens) => ({
      title: lens.title.trim(),
      focus: lens.focus.trim() || `围绕「${lens.title.trim()}」开展深度源码级白盒排查，定位真实可触发缺陷。`,
    }))

  if (activeLenses.length === 0) return ''

  const presetTitle = config.presetName.trim() || '多视角并行白盒审查'
  const lensCount = activeLenses.length
  const lensLines = activeLenses.map(
    (lens, idx) => `${idx + 1}. **子代理 ${idx + 1}｜${lens.title}**：${lens.focus}`,
  )

  const scopeLines = [formatScopeSection(config)]
  const extra = config.extraInstructions?.trim()
  if (extra) {
    scopeLines.push(`- **补充关注点**：${extra}`)
  }

  const executionConstraint =
    config.mode === 'propose_fixes'
      ? '- **审查后自动给出修复方案（子代理严格只读）**：所有并行子代理均保持只读独立审查，禁止改动任何源码或配置；主代理在完成真代码交叉核验、去重与风险定级后，请暂不直接修改工作区文件，而是为每条已证实风险（优先覆盖 `Critical / High / Medium`）自动给出可直接落地的修复方案，包括建议修改的 `file:line`、核心改动代码片段、边界兼容性注意事项与回归测试命令，便于我一键确认实施修复。'
      : '- **仅审查不改代码（严格只读，推荐）**：主代理与全部并行子代理均严格只读，禁止修改任何源码、配置文件或执行写入/破坏性命令；本轮仅输出完整白盒审查报告，待我确认编号后再按需开展修复。'

  const detailFormatNote =
    config.mode === 'propose_fixes'
      ? '并逐项附带可直接落地的修复方案（核心改动片段、边界注意点与回归测试验证步骤）。'
      : '给出清晰复现路径与修复方向建议（暂不改代码）。'

  return [
    `【多代理并行白盒审查任务 · ${presetTitle}】`,
    '',
    '一、审查范围',
    ...scopeLines,
    '',
    `二、并行子代理编排（并发启动 ${lensCount} 个只读审查子代理）`,
    `请立即并发启动 **${lensCount} 个独立的只读白盒审查子代理**（每个视角分配 1 个子代理，并发执行、互不干扰），各自专注以下审查维度：`,
    ...lensLines,
    '',
    '三、执行模式与边界约束',
    executionConstraint,
    '',
    '四、源码证据与交叉核验要求',
    '1. **精确 `file:line` 源码证据**：每条结论必须附带确切的 `file:line` 文件路径与行号（以及关键函数/符号与触发条件），严禁凭空猜测、泛泛而谈或仅复述通用检查清单。',
    '2. **逐条真代码交叉核验**：汇总前主代理必须对照真实源码逐条核验每个子代理的发现；凡不可达、已被框架或上游逻辑兜底、或前提不成立的误报必须剔除。',
    '3. **根因去重与归并**：对多个子代理从不同视角命中的同一根因问题进行去重合并，保留最完整的攻击/故障触发链与影响面评估。',
    '',
    '五、输出格式（按严重级别排序，便于一键跟进修复）',
    '1. **风险分级汇总表**（按 `Critical / High / Medium / Low` 从高到低排序）：',
    '   | 编号 | 严重级别 | 审查视角 | 源码位置 (`file:line`) | 问题摘要 | 触发条件与影响面 | 建议动作 |',
    `2. **逐项证据详情**：按 \`Critical → High → Medium → Low\` 顺序展开每条已核实问题的源码证据、触发路径与边界分析，${detailFormatNote}`,
    '3. **已核验排除的误报简述**（如有）：简述已排查确认不存在风险的条目及源码依据，减少后续重复排查。',
    '4. **一键跟进修复清单**：在报告末尾按编号列出可立即执行的修复项，方便我直接回复编号（如“修复 #1 #2”）触发后续修复。',
  ].join('\n')
}
