import type {
  NoosphereOverviewResponse,
  NoosphereRealm,
} from '../../api/client'

export type RealmKind = 'panoramic' | 'work' | 'invest' | 'life' | 'custom'

export interface EntityKindOption {
  value: string
  label: string
  dot: string
}

export const ALL_ENTITY_KINDS: EntityKindOption[] = [
  { value: 'person', label: '人物', dot: '#0284c7' },
  { value: 'place', label: '地点 / 场所', dot: '#0d9488' },
  { value: 'project', label: '项目', dot: '#d97706' },
  { value: 'asset', label: '标的 / 资产', dot: '#c09038' },
  { value: 'goal', label: '目标', dot: '#7c3aed' },
  { value: 'habit', label: '节律 / 习惯', dot: '#578576' },
  { value: 'org', label: '组织 / 机构', dot: '#586f91' },
  { value: 'system', label: '系统', dot: '#4f46e5' },
  { value: 'concept', label: '主题 / 概念', dot: '#76726a' },
]

export interface ConstellationFilterOption {
  key: string
  label: string
  dot?: string
  matchKinds?: string[]
}

export interface GhostwriteRoleOption {
  value: 'auto' | 'familiar' | 'leadership' | 'vendor' | 'team' | 'peer'
  label: string
}

export interface GhostwriteChannelOption {
  value: 'wechat' | 'dingtalk' | 'email' | 'meeting'
  label: string
}

export interface RealmBriefingLabels {
  title: string
  morningBtn: string
  eveningBtn: string
  inputPlaceholder: string
  generateBtn: string
  defaultTopic: string
  emptyHint: string
  keyPeopleLabel: string
  openLoopsLabel: string
  redlinesLabel: string
  scriptLabel: string
  scriptCopyLabel: string
}

export interface RealmBlueprint {
  kind: RealmKind
  defaultEntityKind: string
  constellationFilters: ConstellationFilterOption[]
  relationLabelPlaceholder: string
  relationNotePlaceholder: string
  relationSuggestions: string[]
  pulseQuickPrompts: string[]
  councilQuickPrompts: string[]
  councilPlaceholder: string
  councilEmptyHint: string
  councilSeatTitles: Record<'guardian' | 'pragmatist' | 'devil_advocate', string>
  councilConclusionLabel: string
  councilCopyLabel: string
  ghostwriteRoles: GhostwriteRoleOption[]
  ghostwriteSampleRoles: Array<{
    value: 'familiar' | 'leadership' | 'vendor' | 'team' | 'peer'
    label: string
  }>
  ghostwriteChannels: GhostwriteChannelOption[]
  ghostwriteTargetPlaceholder: string
  ghostwriteSampleTargetPlaceholder: string
  ghostwriteIntentPlaceholder: string
  ghostwriteSamplePlaceholder: string
  briefingLabels: RealmBriefingLabels
  showDomino: boolean
  dominoPlaceholder: string
  decisionLessonPlaceholder: string
  decisionTitlePlaceholder: string
  principleTitlePlaceholder: string
  principleRationalePlaceholder: string
  boundaryCategoryLabel: string
  panoramicHint: string
}

export function resolveRealmKind(
  realm: Pick<NoosphereRealm, 'id' | 'slug'> | null | undefined,
  activeRealmId: string,
): RealmKind {
  const id = (activeRealmId || '').trim()
  if (!id) return 'panoramic'
  const slug = (realm?.slug || id.replace(/^realm_/i, '')).trim().toLowerCase()
  if (id === 'realm_work' || slug === 'work' || slug === 'career') return 'work'
  if (
    id === 'realm_invest' ||
    slug === 'invest' ||
    slug === 'finance' ||
    slug === 'trading' ||
    slug === 'wealth'
  ) {
    return 'invest'
  }
  if (
    id === 'realm_life' ||
    slug === 'life' ||
    slug === 'family' ||
    slug === 'personal'
  ) {
    return 'life'
  }
  return 'custom'
}

export function resolveRealmKindFromOverview(
  overview: Pick<NoosphereOverviewResponse, 'active_realm_id' | 'realms'>,
): RealmKind {
  const activeId = (overview.active_realm_id || '').trim()
  if (!activeId) return 'panoramic'
  const realm = overview.realms.find((r) => r.id === activeId)
  return resolveRealmKind(realm, activeId)
}

export function getFirstWritableRealmId(
  realms: NoosphereRealm[],
  preferredRealmId?: string,
): string {
  const activeRealms = realms.filter((r) => !r.archived)
  if (preferredRealmId && activeRealms.some((r) => r.id === preferredRealmId)) {
    return preferredRealmId
  }
  return activeRealms[0]?.id || realms[0]?.id || 'realm_work'
}

export function conciergeJobStatusLabel(status: string): string {
  switch ((status || '').trim().toLowerCase()) {
    case 'running':
      return '执行中'
    case 'completed':
      return '已完成'
    case 'failed':
      return '执行异常'
    case 'waiting_approval':
      return '待确认'
    case 'canceled':
    case 'cancelled':
      return '已取消'
    default:
      return status || '处理中'
  }
}

export function autonomyLevelLabel(level: string): string {
  switch ((level || '').trim().toUpperCase()) {
    case 'L1':
      return '自动处理'
    case 'L2':
      return '草拟待审'
    case 'L3':
      return '人工确认'
    default:
      return level || '常规'
  }
}

export function audienceRoleLabel(role: string, realmKind?: RealmKind): string {
  const key = (role || '').trim().toLowerCase()
  if (realmKind === 'life') {
    if (key === 'familiar') return '家人/伴侣'
    if (key === 'leadership') return '长辈'
    if (key === 'team') return '挚友'
    if (key === 'peer') return '日常沟通'
  }
  if (realmKind === 'invest') {
    if (key === 'team') return '复盘备忘'
    if (key === 'peer') return '策略讨论'
    if (key === 'vendor') return '专业顾问'
  }
  switch (key) {
    case 'leadership':
      return '上级/决策层'
    case 'vendor':
      return '合作方'
    case 'team':
      return '团队伙伴'
    case 'peer':
      return '平级协作'
    case 'familiar':
      return '熟人'
    case 'family':
      return '家人/伴侣'
    case 'friend':
      return '挚友'
    case 'advisor':
      return '专业顾问'
    case 'auto':
      return '自动识别'
    default:
      return role || '通用对象'
  }
}

export function principleCategoryLabel(
  cat: string,
  kind: RealmKind = 'work',
): { label: string; color: string } {
  switch (cat) {
    case 'redline':
      return { label: '硬底线', color: 'var(--noo-orange)' }
    case 'heuristic':
      return { label: '权衡准则', color: 'var(--noo-mustard)' }
    case 'boundary':
      return {
        label:
          kind === 'life'
            ? '生活边界'
            : kind === 'invest'
              ? '风控边界'
              : kind === 'custom'
                ? '行动边界'
                : '职责边界',
        color: 'var(--noo-teal)',
      }
    case 'voice':
      return { label: '表达风格', color: 'var(--noo-cobalt)' }
    case 'value':
      return { label: '核心价值观', color: 'var(--noo-indigo)' }
    default:
      return { label: '原则', color: 'var(--noo-slate)' }
  }
}

export function getRealmBlueprint(kind: RealmKind, realmName?: string): RealmBlueprint {
  const customTitle = (realmName || '本域').trim()
  switch (kind) {
    case 'work':
      return {
        kind: 'work',
        defaultEntityKind: 'project',
        constellationFilters: [
          { key: 'all', label: '全部' },
          { key: 'person', label: '人物', dot: '#0284c7' },
          { key: 'project', label: '项目', dot: '#d97706' },
          { key: 'system', label: '系统', dot: '#4f46e5' },
          { key: 'org', label: '组织', dot: '#0d9488' },
          { key: 'goal', label: '目标', dot: '#7c3aed' },
        ],
        relationLabelPlaceholder: '例如：项目负责 / 业务对齐 / 外部合作',
        relationNotePlaceholder: '补充协作语境或职责说明',
        relationSuggestions: ['项目负责', '业务对齐', '技术协作', '外部合作'],
        pulseQuickPrompts: [
          '今天最该亲自盯紧哪一件事？',
          '如何在守住核心里程碑的同时稳妥回应临时需求？',
        ],
        councilQuickPrompts: [
          '核心项目节点紧张时，是否接受先上线演示、后补安全验收的折中方案？',
          '面对跨部门临时插队需求，如何在守住核心里程碑的同时稳妥回应？',
          '本季度的系统改造是先做最小可用闭环，还是先推全量架构升级？',
        ],
        councilPlaceholder: '输入待决策事项、方案取舍或对外口径…（Ctrl+Enter 立即推演）',
        councilEmptyHint: '输入待定工作议题，从边界审查、务实推进与风险挑战三个视角展开分析。',
        councilSeatTitles: {
          guardian: '边界审查',
          pragmatist: '务实推进',
          devil_advocate: '风险挑战',
        },
        councilConclusionLabel: '建议口径',
        councilCopyLabel: '复制口径',
        ghostwriteRoles: [
          { value: 'auto', label: '自动识别' },
          { value: 'leadership', label: '上级 / 决策层' },
          { value: 'team', label: '团队伙伴' },
          { value: 'peer', label: '跨部门协作' },
          { value: 'vendor', label: '合作方' },
          { value: 'familiar', label: '熟人' },
        ],
        ghostwriteSampleRoles: [
          { value: 'familiar', label: '熟人 / 口语直给' },
          { value: 'team', label: '团队伙伴' },
          { value: 'peer', label: '跨部门协作' },
          { value: 'leadership', label: '上级 / 决策层' },
          { value: 'vendor', label: '合作方' },
        ],
        ghostwriteChannels: [
          { value: 'wechat', label: '微信消息' },
          { value: 'dingtalk', label: '钉钉消息' },
          { value: 'email', label: '正式邮件' },
          { value: 'meeting', label: '会议口头发言' },
        ],
        ghostwriteTargetPlaceholder: '例如：王经理 / 合作方负责人',
        ghostwriteSampleTargetPlaceholder: '发给谁（可选，如：项目协作伙伴）',
        ghostwriteIntentPlaceholder: '例如：同步本周交付节点，请对方在周五前确认验收报告，否则上线节奏顺延',
        ghostwriteSamplePlaceholder: '贴一条你真实发过的沟通原话，识海会学习你的表达习惯并校准语气档位…',
        briefingLabels: {
          title: '会前简报',
          morningBtn: '晨报',
          eveningBtn: '晚报',
          inputPlaceholder: '输入会议主题或人名…',
          generateBtn: '生成简报',
          defaultTopic: '专项对齐会',
          emptyHint: '输入会议主题或点击右上角「晨报 / 晚报」，汇总相关人物、待跟进承诺与底线原则。',
          keyPeopleLabel: '关键人物：',
          openLoopsLabel: '待核对承诺：',
          redlinesLabel: '守住红线：',
          scriptLabel: '开场口径：',
          scriptCopyLabel: '开场口径',
        },
        showDomino: true,
        dominoPlaceholder: '推演假设（默认：进度延期或关键依赖受阻）',
        decisionLessonPlaceholder: '一句验收结果或复盘经验（如：按期闭环，风险可控）…',
        decisionTitlePlaceholder: '例如：核心网关首期采用灰度双轨上线',
        principleTitlePlaceholder: '例如：生产变更必须具备可回滚方案',
        principleRationalePlaceholder: '例如：季度架构评审会确认',
        boundaryCategoryLabel: '职责边界',
        panoramicHint: '会前简报 · 待审 · 承诺',
      }

    case 'invest':
      return {
        kind: 'invest',
        defaultEntityKind: 'asset',
        constellationFilters: [
          { key: 'all', label: '全部' },
          { key: 'asset', label: '标的', dot: '#c09038' },
          { key: 'concept', label: '主题', dot: '#76726a' },
          { key: 'goal', label: '目标', dot: '#7c3aed' },
          { key: 'person', label: '人物', dot: '#0284c7' },
          { key: 'org', label: '机构', dot: '#0d9488' },
        ],
        relationLabelPlaceholder: '例如：核心持仓 / 关联赛道 / 宏观驱动',
        relationNotePlaceholder: '补充逻辑关联或观察要点',
        relationSuggestions: ['核心持仓', '关联赛道', '宏观驱动', '观察标的'],
        pulseQuickPrompts: [
          '这笔仓位调整是否触碰我的止损或单标上限红线？',
          '复盘近期操作，哪条交易纪律执行最薄弱？',
        ],
        councilQuickPrompts: [
          '持仓标的短期回撤触及预警线时，应按纪律减仓还是等待基本面确认？',
          '单一方向仓位偏高时，如何分批再平衡以兼顾收益与回撤控制？',
          '面对热门赛道连续上涨，如何判断是否值得参与以及设定止损位？',
        ],
        councilPlaceholder: '输入交易决策、仓位调整或策略取舍…（Ctrl+Enter 立即推演）',
        councilEmptyHint: '输入待定投资议题，从风控底线、策略执行与反向压力测试三个视角展开审视。',
        councilSeatTitles: {
          guardian: '风控底线',
          pragmatist: '策略执行',
          devil_advocate: '反向压力测试',
        },
        councilConclusionLabel: '执行结论',
        councilCopyLabel: '复制结论',
        ghostwriteRoles: [
          { value: 'auto', label: '自动识别' },
          { value: 'team', label: '复盘备忘' },
          { value: 'peer', label: '策略讨论' },
          { value: 'vendor', label: '专业顾问' },
        ],
        ghostwriteSampleRoles: [
          { value: 'team', label: '复盘备忘' },
          { value: 'peer', label: '策略讨论' },
          { value: 'vendor', label: '专业顾问' },
        ],
        ghostwriteChannels: [
          { value: 'wechat', label: '微信交流' },
          { value: 'email', label: '复盘备忘 / 邮件' },
          { value: 'meeting', label: '讨论发言' },
        ],
        ghostwriteTargetPlaceholder: '例如：投研伙伴 / 理财顾问 / 复盘记录',
        ghostwriteSampleTargetPlaceholder: '对象或场景（可选，如：复盘笔记）',
        ghostwriteIntentPlaceholder: '例如：整理本次调仓的逻辑前提、目标区间与止损纪律，形成复盘备忘',
        ghostwriteSamplePlaceholder: '贴一条你平时的复盘笔记或策略讨论原话，用于校准表达风格…',
        briefingLabels: {
          title: '复盘简报',
          morningBtn: '盘前准备',
          eveningBtn: '盘后复盘',
          inputPlaceholder: '输入标的、板块或策略主题…',
          generateBtn: '生成复盘',
          defaultTopic: '仓位与策略复盘',
          emptyHint: '输入标的或策略主题，或点击右上角「盘前准备 / 盘后复盘」，汇总关联仓位原则与复盘记录。',
          keyPeopleLabel: '核心关注标的：',
          openLoopsLabel: '纪律核查点：',
          redlinesLabel: '风控红线：',
          scriptLabel: '复盘要点：',
          scriptCopyLabel: '复盘要点',
        },
        showDomino: true,
        dominoPlaceholder: '推演假设（默认：标的剧烈波动或核心逻辑失效）',
        decisionLessonPlaceholder: '一句复盘结论（如：按纪律分批止盈，回撤受控）…',
        decisionTitlePlaceholder: '例如：单一行业仓位不超过总资产 25%',
        principleTitlePlaceholder: '例如：单笔交易亏损触及止损线必须无条件离场',
        principleRationalePlaceholder: '例如：年度组合复盘总结',
        boundaryCategoryLabel: '风控边界',
        panoramicHint: '复盘简报 · 标的 · 纪律',
      }

    case 'life':
      return {
        kind: 'life',
        defaultEntityKind: 'person',
        constellationFilters: [
          { key: 'all', label: '全部' },
          { key: 'person', label: '人物', dot: '#0284c7' },
          { key: 'place', label: '地点', dot: '#0d9488' },
          { key: 'habit', label: '节律', dot: '#578576' },
          { key: 'goal', label: '目标', dot: '#7c3aed' },
          { key: 'concept', label: '主题', dot: '#76726a' },
        ],
        relationLabelPlaceholder: '例如：家人 / 挚友 / 常住地 / 共同爱好',
        relationNotePlaceholder: '补充相处偏好或生活细节',
        relationSuggestions: ['家人', '挚友', '常住地', '常去场所', '共同爱好'],
        pulseQuickPrompts: [
          '这个周末怎么安排更松弛舒服？',
          '按我的生活原则，这件事值不值得投入精力？',
        ],
        councilQuickPrompts: [
          '周末同时有家庭陪伴与个人休整计划，怎么安排双方都更舒心？',
          '一项高预算消费或长期投入，从生活质量与长期价值看值不值得做？',
          '如何调整近期作息与运动节律，让日常精力保持稳定？',
        ],
        councilPlaceholder: '输入生活取舍、家庭安排或个人计划…（Ctrl+Enter 立即推演）',
        councilEmptyHint: '输入纠结的生活安排或重要选择，从生活边界、从容推进与换位思考三个视角理清思路。',
        councilSeatTitles: {
          guardian: '生活边界',
          pragmatist: '从容推进',
          devil_advocate: '换位思考',
        },
        councilConclusionLabel: '行动建议',
        councilCopyLabel: '复制建议',
        ghostwriteRoles: [
          { value: 'auto', label: '自动识别' },
          { value: 'familiar', label: '家人 / 伴侣' },
          { value: 'leadership', label: '长辈' },
          { value: 'team', label: '挚友' },
          { value: 'peer', label: '日常沟通' },
        ],
        ghostwriteSampleRoles: [
          { value: 'familiar', label: '家人 / 伴侣' },
          { value: 'leadership', label: '长辈' },
          { value: 'team', label: '挚友' },
          { value: 'peer', label: '日常沟通' },
        ],
        ghostwriteChannels: [
          { value: 'wechat', label: '微信消息' },
          { value: 'meeting', label: '当面沟通' },
          { value: 'dingtalk', label: '短信 / 便签' },
        ],
        ghostwriteTargetPlaceholder: '例如：伴侣 / 父母 / 好友',
        ghostwriteSampleTargetPlaceholder: '发给谁（可选，如：家人或挚友）',
        ghostwriteIntentPlaceholder: '例如：和家人商量这周末去郊外走走，还是在家轻松做顿饭',
        ghostwriteSamplePlaceholder: '贴一条你平时和家人或朋友聊天的自然原话，让草稿更贴近你的口吻…',
        briefingLabels: {
          title: '生活简报',
          morningBtn: '今日安排',
          eveningBtn: '日终回顾',
          inputPlaceholder: '输入出行、纪念日或生活主题…',
          generateBtn: '生成摘要',
          defaultTopic: '近期生活安排',
          emptyHint: '输入生活主题，汇总相关人物偏好、安排节点与生活原则。',
          keyPeopleLabel: '相关人物：',
          openLoopsLabel: '待办安排：',
          redlinesLabel: '生活边界：',
          scriptLabel: '行动建议：',
          scriptCopyLabel: '行动建议',
        },
        showDomino: false,
        dominoPlaceholder: '推演假设（如：行程调整对周末安排的影响）',
        decisionLessonPlaceholder: '一句事后感受或心得（如：节奏舒缓，家人都很开心）…',
        decisionTitlePlaceholder: '例如：每周保留至少半天完全不看工作消息的家庭时间',
        principleTitlePlaceholder: '例如：优先保证睡眠与每周三次规律运动',
        principleRationalePlaceholder: '例如：近期作息复盘确认',
        boundaryCategoryLabel: '生活边界',
        panoramicHint: '生活档案 · 随记 · 防冲突',
      }

    case 'custom':
      return {
        kind: 'custom',
        defaultEntityKind: 'goal',
        constellationFilters: [
          { key: 'all', label: '全部' },
          { key: 'person', label: '人物', dot: '#0284c7' },
          { key: 'project', label: '项目', dot: '#d97706' },
          { key: 'place', label: '地点', dot: '#0d9488' },
          { key: 'asset', label: '标的', dot: '#c09038' },
          { key: 'goal', label: '目标', dot: '#7c3aed' },
          { key: 'habit', label: '节律', dot: '#578576' },
          { key: 'concept', label: '主题', dot: '#76726a' },
        ],
        relationLabelPlaceholder: '例如：核心主题 / 关联人物 / 关键节点',
        relationNotePlaceholder: '补充关联背景或备注',
        relationSuggestions: ['核心主题', '重要关联', '参考来源', '阶段目标'],
        pulseQuickPrompts: [
          `围绕「${customTitle}」，近期最值得推进哪一步？`,
          `按「${customTitle}」的原则，目前有哪些事项需要取舍？`,
        ],
        councilQuickPrompts: [
          `在时间与精力有限的前提下，「${customTitle}」近期最该聚焦哪一个目标？`,
          `推进「${customTitle}」计划时，应先跑通最小闭环还是打磨完整方案？`,
          `如何为「${customTitle}」设立清晰的边界与节奏，避免半途而废？`,
        ],
        councilPlaceholder: `输入「${customTitle}」待决策事项或行动方案…（Ctrl+Enter 立即推演）`,
        councilEmptyHint: `输入「${customTitle}」相关议题，从原则边界、务实推进与反向审视三个视角展开分析。`,
        councilSeatTitles: {
          guardian: '原则边界',
          pragmatist: '务实推进',
          devil_advocate: '反向审视',
        },
        councilConclusionLabel: '行动建议',
        councilCopyLabel: '复制建议',
        ghostwriteRoles: [
          { value: 'auto', label: '自动识别' },
          { value: 'familiar', label: '熟人' },
          { value: 'team', label: '团队伙伴' },
          { value: 'peer', label: '平级协作' },
          { value: 'leadership', label: '上级 / 决策层' },
          { value: 'vendor', label: '合作方' },
        ],
        ghostwriteSampleRoles: [
          { value: 'familiar', label: '熟人' },
          { value: 'team', label: '团队伙伴' },
          { value: 'peer', label: '平级协作' },
          { value: 'leadership', label: '上级 / 决策层' },
          { value: 'vendor', label: '合作方' },
        ],
        ghostwriteChannels: [
          { value: 'wechat', label: '微信消息' },
          { value: 'dingtalk', label: '钉钉消息' },
          { value: 'email', label: '正式邮件' },
          { value: 'meeting', label: '当面 / 会议发言' },
        ],
        ghostwriteTargetPlaceholder: '例如：沟通对象称呼',
        ghostwriteSampleTargetPlaceholder: '发给谁（可选）',
        ghostwriteIntentPlaceholder: `例如：用简洁自然的语气同步「${customTitle}」的当前进展与下一步计划`,
        ghostwriteSamplePlaceholder: '贴一条你真实发过的沟通原话，用于校准表达风格…',
        briefingLabels: {
          title: `${customTitle}简报`,
          morningBtn: '阶段梳理',
          eveningBtn: '复盘小结',
          inputPlaceholder: `输入${customTitle}主题或关键节点…`,
          generateBtn: '生成简报',
          defaultTopic: `${customTitle}阶段梳理`,
          emptyHint: `输入${customTitle}主题，汇总关联节点、记录与原则。`,
          keyPeopleLabel: '核心节点：',
          openLoopsLabel: '待推进事项：',
          redlinesLabel: '关键边界：',
          scriptLabel: '行动建议：',
          scriptCopyLabel: '行动建议',
        },
        showDomino: true,
        dominoPlaceholder: '推演假设（默认：计划变更对关联节点的影响）',
        decisionLessonPlaceholder: '一句事后复盘或心得体会…',
        decisionTitlePlaceholder: `例如：明确「${customTitle}」本季度核心目标`,
        principleTitlePlaceholder: `例如：保持「${customTitle}」每周固定投入节奏`,
        principleRationalePlaceholder: '例如：阶段复盘确认',
        boundaryCategoryLabel: '行动边界',
        panoramicHint: '专属档案 · 随记 · 推演',
      }

    case 'panoramic':
    default:
      return {
        kind: 'panoramic',
        defaultEntityKind: 'project',
        constellationFilters: [
          { key: 'all', label: '全部' },
          { key: 'person', label: '人物', dot: '#0284c7' },
          { key: 'project', label: '项目', dot: '#d97706' },
          { key: 'place', label: '地点', dot: '#0d9488' },
          { key: 'asset', label: '标的', dot: '#c09038' },
          { key: 'goal', label: '目标', dot: '#7c3aed' },
          { key: 'habit', label: '节律', dot: '#578576' },
          { key: 'concept', label: '主题', dot: '#76726a' },
        ],
        relationLabelPlaceholder: '例如：关键关联 / 协作关系 / 家人挚友',
        relationNotePlaceholder: '补充关联背景或备注',
        relationSuggestions: ['重要关联', '项目协作', '家人/挚友', '关注主题'],
        pulseQuickPrompts: [
          '本周工作与生活节奏怎么平衡更从容？',
          '目前跨领域哪件事最值得优先拍板？',
        ],
        councilQuickPrompts: [
          '未来两周工作交付与家庭安排存在时间冲突，如何统筹与取舍？',
          '面对多线并行的个人目标，哪些事项应主动收敛、哪些必须亲自推进？',
          '如何平衡短期效率目标与长期身心健康节律？',
        ],
        councilPlaceholder: '输入跨领域统筹问题或重要取舍…（Ctrl+Enter 立即推演）',
        councilEmptyHint: '输入跨领域议题，综合全域原则与记忆从三个视角展开平衡分析。',
        councilSeatTitles: {
          guardian: '原则边界',
          pragmatist: '务实推进',
          devil_advocate: '反向审视',
        },
        councilConclusionLabel: '行动建议',
        councilCopyLabel: '复制建议',
        ghostwriteRoles: [
          { value: 'auto', label: '自动识别' },
          { value: 'familiar', label: '熟人 / 家人' },
          { value: 'team', label: '团队伙伴' },
          { value: 'peer', label: '平级协作' },
          { value: 'leadership', label: '上级 / 决策层' },
          { value: 'vendor', label: '合作方' },
        ],
        ghostwriteSampleRoles: [
          { value: 'familiar', label: '熟人' },
          { value: 'team', label: '团队伙伴' },
          { value: 'peer', label: '平级协作' },
          { value: 'leadership', label: '上级 / 决策层' },
          { value: 'vendor', label: '合作方' },
        ],
        ghostwriteChannels: [
          { value: 'wechat', label: '微信消息' },
          { value: 'dingtalk', label: '钉钉消息' },
          { value: 'email', label: '正式邮件' },
          { value: 'meeting', label: '当面 / 会议发言' },
        ],
        ghostwriteTargetPlaceholder: '例如：沟通对象称呼',
        ghostwriteSampleTargetPlaceholder: '发给谁（可选）',
        ghostwriteIntentPlaceholder: '例如：用简洁清晰的语气同步当前安排与关键时间点',
        ghostwriteSamplePlaceholder: '贴一条你真实发过的沟通原话，识海会自动学习你的口吻…',
        briefingLabels: {
          title: '全域简报',
          morningBtn: '晨报',
          eveningBtn: '晚报',
          inputPlaceholder: '输入跨领域主题或人物…',
          generateBtn: '生成简报',
          defaultTopic: '全域重点梳理',
          emptyHint: '输入主题或生成晨/晚简报，汇总跨领域关键事项与边界。',
          keyPeopleLabel: '关键人物：',
          openLoopsLabel: '待核对事项：',
          redlinesLabel: '守住红线：',
          scriptLabel: '行动建议：',
          scriptCopyLabel: '行动建议',
        },
        showDomino: true,
        dominoPlaceholder: '推演假设（默认：计划变动对跨域节点的影响）',
        decisionLessonPlaceholder: '一句复盘结论或经验总结…',
        decisionTitlePlaceholder: '例如：下季度优先保障核心项目与健康作息双底线',
        principleTitlePlaceholder: '例如：重要决策先对齐长期目标再看短期得失',
        principleRationalePlaceholder: '例如：季度个人复盘确认',
        boundaryCategoryLabel: '职责边界',
        panoramicHint: '全域总览 · 跨海防冲突',
      }
  }
}
