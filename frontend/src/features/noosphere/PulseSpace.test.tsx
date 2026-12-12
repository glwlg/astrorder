import { MantineProvider } from '@mantine/core'
import { cleanup, fireEvent, render, screen } from '@testing-library/react'
import { afterEach, describe, expect, it, vi } from 'vitest'
import type { NoosphereBattleBriefing, NoosphereOverviewResponse, NoosphereProposal } from '../../api/client'
import { OrreryConstellation } from './OrreryConstellation'
import { PulseSpace, resolvePulseRealmMode } from './PulseSpace'

afterEach(() => {
  cleanup()
})

const baseRealms = [
  {
    id: 'realm_work',
    slug: 'work',
    name: '工作',
    subtitle: '架构与项目管理',
    accent: 'cobalt',
    isolation: 'strict',
    auto_inject_capsule: true,
    auto_assimilate: true,
    sort_order: 1,
    created_at: '2026-10-01T00:00:00Z',
    updated_at: '2026-10-08T00:00:00Z',
  },
  {
    id: 'realm_invest',
    slug: 'invest',
    name: '个人投资',
    subtitle: '交易体系与资产复盘',
    accent: 'mustard',
    isolation: 'strict',
    auto_inject_capsule: true,
    auto_assimilate: true,
    sort_order: 2,
    created_at: '2026-10-01T00:00:00Z',
    updated_at: '2026-10-08T00:00:00Z',
  },
  {
    id: 'realm_life',
    slug: 'life',
    name: '生活',
    subtitle: '家庭、健康、重要人际与人生编年',
    accent: 'teal',
    isolation: 'strict',
    auto_inject_capsule: false,
    auto_assimilate: false,
    sort_order: 3,
    created_at: '2026-10-01T00:00:00Z',
    updated_at: '2026-10-08T00:00:00Z',
  },
  {
    id: 'realm_studio',
    slug: 'studio',
    name: '独立创作',
    subtitle: '写作与个人作品',
    accent: 'indigo',
    isolation: 'strict',
    auto_inject_capsule: true,
    auto_assimilate: false,
    sort_order: 4,
    created_at: '2026-10-01T00:00:00Z',
    updated_at: '2026-10-08T00:00:00Z',
  },
]

function makeOverview(activeRealmId: string): NoosphereOverviewResponse {
  const lifeMemories = Array.from({ length: 6 }, (_, i) => ({
    id: `m-life-${i + 1}`,
    realm_id: 'realm_life',
    kind: i === 0 ? 'preference' : 'event',
    title: i === 0 ? '常住城市与周末偏好' : `生活安排第 ${i + 1} 条`,
    content: i === 0 ? '喜欢安静公园散步' : `周末休闲安排 ${i + 1}`,
    impact: 'medium',
    occurred_at: `2026-10-0${i + 1}`,
    created_at: '2026-10-08T00:00:00Z',
    updated_at: '2026-10-08T00:00:00Z',
  }))

  return {
    ok: true,
    active_realm_id: activeRealmId,
    identity: { owner_name: '测试用户', created_at: '2026-10-01T00:00:00Z', updated_at: '2026-10-08T00:00:00Z' },
    meta: { total_confirmed: 5, total_dismissed: 1 },
    realms: baseRealms,
    entities:
      activeRealmId === 'realm_invest'
        ? [
            {
              id: 'ent_asset_1',
              realm_id: 'realm_invest',
              kind: 'asset',
              name: '宽基指数 ETF',
              summary: '核心底仓配置',
              status: 'active',
              importance: 5,
              created_at: '2026-10-01T00:00:00Z',
              updated_at: '2026-10-08T00:00:00Z',
            },
          ]
        : [],
    relations: [],
    memories: activeRealmId === 'realm_life' ? lifeMemories : [],
    principles: [],
    proposals: [],
    live_sessions: [],
    live_todos: [],
    cross_realm_conflicts: [
      {
        source: 'realm_memory',
        realm_id: 'realm_work',
        realm_name: '工作',
        accent: 'cobalt',
        title: '周日下午发布值班',
        scheduled_date: '2026-10-13',
        time_range: '14:00-17:00',
      },
    ],
    stats: {
      realm_count: 4,
      entity_count: activeRealmId === 'realm_invest' ? 1 : 0,
      relation_count: 0,
      memory_count: activeRealmId === 'realm_life' ? 6 : 0,
      principle_count: 0,
      pending_proposals: 0,
      live_session_count: 0,
      open_todo_count: 0,
      sync_score: activeRealmId === 'realm_work' ? 100 : 12,
      realm_vitality: { realm_work: 100, realm_invest: 10, realm_life: 12, realm_studio: 24 },
    },
    generated_at: '2026-10-08T13:50:00Z',
  }
}

function renderPulse(
  activeRealmId: string,
  overrides: {
    onSelectRealm?: (id: string) => void
    onCaptureThought?: React.ComponentProps<typeof PulseSpace>['onCaptureThought']
    onLaunchWarRoom?: React.ComponentProps<typeof PulseSpace>['onLaunchWarRoom']
    onResolveProposal?: React.ComponentProps<typeof PulseSpace>['onResolveProposal']
    proposals?: NoosphereProposal[]
    briefings?: NoosphereBattleBriefing[]
    dreamTimeLabel?: string
    nightlySchedule?: React.ComponentProps<typeof PulseSpace>['nightlySchedule']
  } = {},
) {
  const overview = makeOverview(activeRealmId)
  if (overrides.proposals) {
    overview.proposals = overrides.proposals
    overview.stats.pending_proposals = overrides.proposals.length
  }
  return render(
    <MantineProvider>
      <PulseSpace
        overview={overview}
        dreamTimeLabel={overrides.dreamTimeLabel || '04:15'}
        briefings={overrides.briefings || []}
        preflightPacks={[]}
        dreamRuns={[]}
        nightlySchedule={overrides.nightlySchedule}
        mirrorPrompt=""
        onMirrorPromptChange={vi.fn()}
        mirrorResult={null}
        mirrorLoading={false}
        captureLoading={false}
        assimilateLoading={false}
        dreamLoading={false}
        briefingLoading={false}
        loopResolvingId={null}
        preflightActingId={null}
        onRunMirror={vi.fn()}
        onCaptureThought={overrides.onCaptureThought || vi.fn()}
        onSelectRealm={overrides.onSelectRealm || vi.fn()}
        onResolveProposal={overrides.onResolveProposal || vi.fn()}
        onAssimilate={vi.fn()}
        onRunDream={vi.fn()}
        onResolveLoop={vi.fn(async () => undefined)}
        onGenerateBriefing={vi.fn()}
        onActPreFlight={vi.fn()}
        onOpenNewPreFlight={vi.fn()}
        onOpenCouncil={vi.fn()}
        onOpenDecisionDrawer={vi.fn()}
        onOpenSession={vi.fn()}
        onJumpToConstellation={vi.fn()}
        onStartSessionWithCapsule={vi.fn()}
        onCopyText={vi.fn()}
        onLaunchWarRoom={overrides.onLaunchWarRoom}
        sayDoGap={{
          ok: true,
          realm_id: 'realm_work',
          window_days: 14,
          alignment_score: 76,
          scanned_sessions: 125,
          scanned_meetings: 3,
          scanned_decisions: 2,
          scanned_loops: 0,
          attention_breakdown: [{ category: 'strategic', label: '核心架构与主线建设', count: 10, percent: 81, accent: 'cobalt' }],
          gaps: [],
          wins: [],
          executive_summary: '工作域复盘',
          generated_at: '2026-10-08T13:50:00Z',
        }}
      />
    </MantineProvider>,
  )
}

describe('PulseSpace realm-adaptive layout', () => {
  it('renders a calm life canvas with true memory count, expand/collapse, schedule picker, cross-realm radar, and zero office clutter', () => {
    const captureSpy = vi.fn()
    const { container } = renderPulse('realm_life', { onCaptureThought: captureSpy, dreamTimeLabel: '04:30' })
    expect(screen.getByTestId('pulse-gauge-life')).toBeInTheDocument()
    expect(screen.getByTestId('pulse-life-schedule-card')).toBeInTheDocument()
    expect(screen.getByTestId('pulse-schedule-radar-card')).toBeInTheDocument()
    expect(screen.getByTestId('pulse-mirror-life')).toBeInTheDocument()
    expect(screen.getByText('生活档案')).toBeInTheDocument()
    expect(screen.getByText('生活记录与安排')).toBeInTheDocument()
    expect(screen.getByText('共 6 条')).toBeInTheDocument()
    expect(screen.getByText('常住城市与周末偏好')).toBeInTheDocument()
    expect(screen.queryByText('生活安排第 6 条')).not.toBeInTheDocument()

    // Expand shows all 6 items
    fireEvent.click(screen.getByRole('button', { name: '展开全部 (6)' }))
    expect(screen.getByText('生活安排第 6 条')).toBeInTheDocument()

    // Schedule date + time_blocking capture works
    const noteInput = screen.getByPlaceholderText(/记一条生活安排/)
    fireEvent.change(noteInput, { target: { value: '周六家庭郊游' } })
    fireEvent.change(screen.getByLabelText('安排日期'), { target: { value: '2026-10-18' } })
    fireEvent.click(screen.getByLabelText(/占用时段/))
    fireEvent.click(screen.getByRole('button', { name: '记入本域' }))
    expect(captureSpy).toHaveBeenCalledWith('周六家庭郊游', 'event', {
      scheduled_date: '2026-10-18',
      time_blocking: true,
    })

    // Privacy-safe cross-realm schedule radar shows time-blocker title + date + time_range
    expect(screen.getByText('跨域日程防冲突')).toBeInTheDocument()
    expect(screen.getByText('周日下午发布值班')).toBeInTheDocument()
    expect(screen.getByText(/10-13 14:00-17:00/)).toBeInTheDocument()

    // Real dreamTimeLabel is rendered (not hardcoded 03:00), and developer self-narration is removed
    expect(container.textContent).toContain('每日 04:30')
    expect(container.textContent).not.toContain('本页保持纯净')
    expect(container.textContent).not.toMatch(/会前简报|OA 待审批|GitLab CI|待审事项|承诺追踪|自动规则|精力复盘|核查代码与日志|待对方交付/)
    // Unified Tool Mount Center & Decision Log are available in Life realm without office clutter
    expect(screen.getByTestId('tool-mount-center')).toBeInTheDocument()
    expect(screen.getByTestId('pulse-decision-log-card')).toBeInTheDocument()
  })

  it('renders custom realm with custom mode copy instead of forcing Life copy', () => {
    expect(resolvePulseRealmMode(makeOverview('realm_studio'))).toBe('custom')
    const { container } = renderPulse('realm_studio')
    expect(screen.getByTestId('pulse-gauge-custom')).toBeInTheDocument()
    expect(screen.getByTestId('pulse-custom-schedule-card')).toBeInTheDocument()
    expect(screen.getByText('独立创作档案')).toBeInTheDocument()
    expect(screen.getByText('独立创作记录与安排')).toBeInTheDocument()
    expect(container.textContent).not.toContain('生活记录与安排')
    expect(container.textContent).not.toContain('生活推演')
  })

  it('renders investment-specific briefing labels, historical briefing switcher, focus card, and respects avatarPluginEnabled', () => {
    const launchWarSpy = vi.fn()
    const briefings: NoosphereBattleBriefing[] = [
      {
        id: 'br_1',
        realm_id: 'realm_invest',
        kind: 'evening',
        title: '盘后复盘 · 周二',
        summary: '复盘仓位结构',
        key_people: [{ label: '宽基指数 ETF', detail: '核心持仓' }],
        open_loops: [{ label: '止损位复核', detail: '检查均线破位规则' }],
        redlines: [{ label: '单标上限 20%', detail: '分散风控' }],
        opening_script: '保持定投节奏，不追高热门题材。',
        recommended_actions: [],
        generated_at: '2026-10-08T16:00:00Z',
      },
      {
        id: 'br_2',
        realm_id: 'realm_invest',
        kind: 'morning',
        title: '盘前准备 · 周一',
        summary: '盘前观察列表',
        key_people: [{ label: '红利低波指数', detail: '防守仓位' }],
        open_loops: [],
        redlines: [],
        opening_script: '等待回调再加仓。',
        recommended_actions: [],
        generated_at: '2026-10-07T08:30:00Z',
      },
    ]
    const { container } = renderPulse('realm_invest', { briefings, onLaunchWarRoom: launchWarSpy })
    expect(screen.getByTestId('pulse-gauge-invest')).toBeInTheDocument()
    expect(screen.getByTestId('pulse-invest-focus-card')).toBeInTheDocument()
    expect(screen.getByText('个人投资档案')).toBeInTheDocument()
    expect(screen.getByText('复盘简报')).toBeInTheDocument()
    expect(screen.getByText('核心关注标的：')).toBeInTheDocument()
    expect(screen.getByText('纪律核查点：')).toBeInTheDocument()
    expect(screen.getByText(/复盘要点：/)).toBeInTheDocument()
    expect(screen.getByText('盘前准备')).toBeInTheDocument()
    expect(screen.getByText('盘后复盘')).toBeInTheDocument()
    expect(screen.getByText('策略与纪律推演')).toBeInTheDocument()

    // Switch historical briefing
    fireEvent.click(screen.getByRole('tab', { name: '盘前准备 · 周一' }))
    expect(screen.getByText('红利低波指数')).toBeInTheDocument()

    // WarRoom button respects avatarPluginEnabled (false by default)
    fireEvent.change(screen.getByPlaceholderText(/输入复杂投资议题/), {
      target: { value: '评估红利与成长再平衡' },
    })
    fireEvent.click(screen.getByRole('button', { name: '发起研判' }))
    expect(launchWarSpy).toHaveBeenCalledWith(
      expect.objectContaining({ broadcast_avatar: false, objective: '评估红利与成长再平衡' }),
    )

    expect(container.textContent).not.toMatch(/OA 待审批|GitLab CI|会前简报|委派知情|精力复盘|核查代码与日志|关键人物：|待核对承诺：|开场口径：/)
  })

  it('renders full executive suite for realm_work and realm shortcuts for panoramic view', () => {
    renderPulse('realm_work')
    expect(screen.getByText('会前简报')).toBeInTheDocument()
    expect(screen.getByText('承诺追踪')).toBeInTheDocument()
    expect(screen.getByTestId('pulse-schedule-radar-card')).toBeInTheDocument()
    expect(screen.getByText('工具挂载中心 (0/0)')).toBeInTheDocument()
    expect(screen.getByRole('heading', { name: /决策记录与一致率/ })).toBeInTheDocument()
    expect(screen.getByRole('heading', { name: /精力复盘/ })).toBeInTheDocument()

    cleanup()
    const onSelect = vi.fn()
    renderPulse('', { onSelectRealm: onSelect })
    expect(screen.getByTestId('pulse-panoramic-radar-card')).toBeInTheDocument()
    fireEvent.click(screen.getByRole('button', { name: /会前简报 · 待审 · 承诺/ }))
    expect(onSelect).toHaveBeenCalledWith('realm_work')
  })

  it('anchors the unified Self star in realm_life constellation, hides Domino & Work alerts, and preserves Graph-RAG hits alongside local search', () => {
    const lifePlace = {
      id: 'ent_life_city',
      realm_id: 'realm_life',
      kind: 'place',
      name: '滨湖公园',
      summary: '周末常去的散步地点',
      status: 'active',
      importance: 4,
      created_at: '2026-10-08T00:00:00Z',
      updated_at: '2026-10-08T00:00:00Z',
    }
    const lifePerson = {
      id: 'ent_life_friend',
      realm_id: 'realm_life',
      kind: 'person',
      name: '陈林',
      summary: '大学好友',
      status: 'active',
      importance: 4,
      created_at: '2026-10-08T00:00:00Z',
      updated_at: '2026-10-08T00:00:00Z',
    }
    const { container, rerender } = render(
      <MantineProvider>
        <OrreryConstellation
          entities={[lifePlace, lifePerson]}
          relations={[]}
          memories={[]}
          realms={baseRealms}
          liveSessions={[]}
          ownerIdentity={{ owner_name: '测试用户', created_at: '2026-10-01T00:00:00Z', updated_at: '2026-10-08T00:00:00Z' }}
          activeRealmId="realm_life"
          selectedEntityId="ent_life_city"
          entityAlerts={{
            ent_work_only: {
              entity_id: 'ent_work_only',
              entity_name: '工作项目',
              severity: 'overdue',
              badge_text: '工作域逾期',
              loop_id: 'loop_work_1',
              overdue_days: 2,
            },
          }}
          onSelectEntity={vi.fn()}
          onOpenNewEntity={vi.fn()}
          onEditEntity={vi.fn()}
          onDeleteEntity={vi.fn()}
          onAddRelation={vi.fn()}
          onDeleteRelation={vi.fn()}
          onOpenSession={vi.fn()}
          onMirrorAboutEntity={vi.fn()}
          onSimulateDomino={vi.fn()}
        />
      </MantineProvider>,
    )

    // 3 stars (unified Self sun + 2 life entities) and 2 orbital tether relations
    expect(container.textContent).toContain('3 节点 · 2 关联')
    expect(screen.getAllByText('测试用户').length).toBeGreaterThanOrEqual(2)
    // Work-only 承诺高亮 & Domino are hidden in Life constellation, and has-drawer class is set
    expect(container.textContent).not.toContain('承诺高亮')
    expect(screen.queryByRole('button', { name: '影响推演' })).toBeNull()
    expect(container.querySelector('.noo-constellation-shell.is-atlas.has-drawer')).toBeInTheDocument()

    // Life realm-specific filter includes 地点
    expect(screen.getByRole('button', { name: '地点' })).toBeInTheDocument()

    // Empty filtered state appears when search matches nothing, and reset button restores nodes
    const searchInput = screen.getByPlaceholderText('搜索节点或关系…')
    fireEvent.change(searchInput, { target: { value: '不存在的关键词XYZ' } })
    expect(screen.getByTestId('noo-constellation-empty-filter')).toBeInTheDocument()
    fireEvent.click(screen.getByRole('button', { name: '重置筛选' }))
    expect(screen.queryByTestId('noo-constellation-empty-filter')).toBeNull()

    // Graph-RAG coexistence: local search doesn't match '陈林', but Graph-RAG returns 1-hop hit '陈林' -> stays visible!
    fireEvent.change(searchInput, { target: { value: '滨湖公园' } })
    expect(screen.queryByRole('button', { name: '陈林（人物）' })).toBeNull()
    rerender(
      <MantineProvider>
        <OrreryConstellation
          entities={[lifePlace, lifePerson]}
          relations={[]}
          memories={[]}
          realms={baseRealms}
          liveSessions={[]}
          ownerIdentity={{ owner_name: '测试用户', created_at: '2026-10-01T00:00:00Z', updated_at: '2026-10-08T00:00:00Z' }}
          activeRealmId="realm_life"
          selectedEntityId={null}
          graphRAGResult={{
            ok: true,
            realm_id: 'realm_life',
            query: '滨湖公园',
            tokens: ['滨湖公园'],
            entities: [
              { entity: lifePlace, score: 1, hop: 0, reasons: ['名称命中'] },
              { entity: lifePerson, score: 0.8, hop: 1, reasons: ['常同行伙伴'] },
            ],
            memories: [],
            principles: [],
            decisions: [],
            relations: [],
            summary: '找到 2 个关联节点',
          }}
          onSelectEntity={vi.fn()}
          onOpenNewEntity={vi.fn()}
          onEditEntity={vi.fn()}
          onDeleteEntity={vi.fn()}
          onAddRelation={vi.fn()}
          onDeleteRelation={vi.fn()}
          onOpenSession={vi.fn()}
          onMirrorAboutEntity={vi.fn()}
        />
      </MantineProvider>,
    )
    expect(screen.getByRole('button', { name: '陈林（人物）' })).toBeInTheDocument()
  })

  it('renders project_binding proposal with 项目归属 badge, project & tag preview pills, and 确认并打标签 action', () => {
    const resolveSpy = vi.fn()
    renderPulse('realm_work', {
      onResolveProposal: resolveSpy,
      proposals: [
        {
          id: 'prop_bind_astrorder',
          realm_id: 'realm_work',
          kind: 'project_binding',
          status: 'pending',
          title: '建议将「astrorder」归属到工作域',
          summary: '夜间整理发现该项目近 7 天有多条核心架构讨论，建议纳入工作域并打标签',
          confidence: 0.94,
          payload: {
            project_name: 'astrorder',
            tag: '工作主线',
          },
          provenance: {
            source_type: 'dreamer',
          },
          created_at: '2026-10-08T03:05:00Z',
        },
      ],
    })

    const badge = screen.getByText('项目归属')
    expect(badge).toHaveClass('noo-badge', 'is-cobalt')

    const meta = screen.getByTestId('proposal-binding-meta-prop_bind_astrorder')
    expect(meta).toHaveTextContent('项目：astrorder')
    expect(meta).toHaveTextContent('确认后打标签：工作主线')

    const acceptBtn = screen.getByRole('button', { name: '确认并打标签' })
    expect(screen.queryByRole('button', { name: '收入识海' })).toBeNull()
    fireEvent.click(acceptBtn)
    expect(resolveSpy).toHaveBeenCalledTimes(1)
    expect(resolveSpy).toHaveBeenCalledWith('prop_bind_astrorder', 'accept', undefined)
  })

  it('shows flagship nightly schedule status and deep-consolidation provenance instead of legacy snippet counts', () => {
    renderPulse('realm_work', {
      nightlySchedule: {
        exists: true,
        enabled: true,
        realm_id: 'realm_work',
        realm_name: '工作',
        daily_time: '03:00',
        last_run_at: '2026-12-09T19:00:00Z',
      },
      proposals: [
        {
          id: 'prop_etcd_rule',
          realm_id: 'realm_work',
          kind: 'memory',
          status: 'pending',
          title: 'K8s Master etcd 存储选型红线',
          summary:
            '国联 K8s 集群采购结论：Master 节点 etcd 必须使用独立低延迟 SSD（fsync < 10ms），严禁与日志盘共享机械盘导致选主抖动。',
          confidence: 0.92,
          payload: {},
          provenance: {
            source_type: 'nightly_agent',
            source_title: 'K8s 集群存储架构评审',
          },
          created_at: '2026-12-10T03:02:00Z',
        },
      ],
    })

    expect(screen.getByRole('heading', { name: '待收入识海' })).toBeInTheDocument()
    expect(screen.getByText(/上次深度整理/)).toBeInTheDocument()
    expect(screen.getByText(/由工作域识海会话提炼独立知识点/)).toBeInTheDocument()
    expect(screen.getByText(/来源：识海深度梳理（K8s 集群存储架构评审）/)).toBeInTheDocument()
    expect(screen.getByText('夜间整理')).toBeInTheDocument()
  })

  it('distinguishes daytime real-time captured meeting proposals from nightly consolidation items', () => {
    renderPulse('realm_work', {
      proposals: [
        {
          id: 'prop_day_mtg',
          realm_id: 'realm_work',
          kind: 'memory',
          status: 'pending',
          title: '会议沉淀：跨云专线方案确认会',
          summary: '确定主备两条专线架构。',
          confidence: 0.88,
          payload: {},
          provenance: {
            source_type: 'meeting',
            source_title: '跨云专线方案确认会',
          },
          created_at: '2026-12-11T09:46:31Z',
        },
        {
          id: 'prop_night_rule',
          realm_id: 'realm_work',
          kind: 'principle',
          status: 'pending',
          title: '专线验收标准',
          summary: '上线前必须完成主备切换压测。',
          confidence: 0.91,
          payload: {},
          provenance: {
            source_type: 'nightly_agent',
            source_title: '夜间深度整理',
          },
          created_at: '2026-12-11T03:00:00Z',
        },
      ],
    })

    expect(screen.getByText('实时捕获')).toBeInTheDocument()
    expect(screen.getByText('夜间整理')).toBeInTheDocument()
  })
})
