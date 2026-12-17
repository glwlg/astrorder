import { MantineProvider } from '@mantine/core'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react'
import { MemoryRouter } from 'react-router-dom'
import { afterEach, describe, expect, it, vi } from 'vitest'
import { api, type NoosphereOverviewResponse } from '../../api/client'
import { CodexChronicleSpace } from './CodexChronicleSpace'
import { CouncilSpace } from './CouncilSpace'
import { NoospherePage } from './NoospherePage'
import { RealmAgentsModal } from './RealmAgentsModal'

const REALMS = [
  {
    id: 'realm_work',
    slug: 'work',
    name: '工作',
    subtitle: '项目与研发',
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
    subtitle: '资产与纪律',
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
    subtitle: '家人与日常',
    accent: 'teal',
    isolation: 'strict',
    auto_inject_capsule: false,
    auto_assimilate: false,
    sort_order: 3,
    created_at: '2026-10-01T00:00:00Z',
    updated_at: '2026-10-08T00:00:00Z',
  },
]

function buildOverview(activeRealmId: string): NoosphereOverviewResponse {
  return {
    ok: true,
    active_realm_id: activeRealmId,
    identity: {
      owner_name: '林远',
      tagline: '独立架构师',
      core_values: [],
      created_at: '2026-10-01T00:00:00Z',
      updated_at: '2026-10-08T00:00:00Z',
    },
    meta: { total_confirmed: 2, total_dismissed: 0 },
    realms: REALMS,
    entities: [
      {
        id: 'ent_place_1',
        realm_id: 'realm_life',
        kind: 'place',
        name: '西湖绿道',
        aliases: ['西湖步道', '湖边跑道'],
        summary: '周末晨跑首选地点',
        status: 'active',
        importance: 4,
        created_at: '2026-10-01T00:00:00Z',
        updated_at: '2026-10-08T00:00:00Z',
      },
      {
        id: 'ent_proj_1',
        realm_id: 'realm_work',
        kind: 'project',
        name: '星云平台',
        summary: '主线项目',
        status: 'active',
        importance: 5,
        created_at: '2026-10-01T00:00:00Z',
        updated_at: '2026-10-08T00:00:00Z',
      },
    ],
    relations: [],
    memories: [
      {
        id: 'mem_1',
        realm_id: 'realm_work',
        kind: 'decision',
        title: '核心服务启用灰度发布',
        content: '所有生产变更必须先灰度 10% 观察指标',
        impact: 'high',
        occurred_at: '2026-10-05',
        created_at: '2026-10-05T08:00:00Z',
        updated_at: '2026-10-05T08:00:00Z',
      },
      {
        id: 'mem_2',
        realm_id: 'realm_life',
        kind: 'event',
        title: '周末家庭公园野餐',
        content: '带折叠椅和保温壶，上午九点出发',
        impact: 'medium',
        occurred_at: '2026-10-06',
        created_at: '2026-10-06T08:00:00Z',
        updated_at: '2026-10-06T08:00:00Z',
      },
    ],
    principles: [
      {
        id: 'pri_1',
        realm_id: 'realm_work',
        category: 'redline',
        title: '变更必须可回滚',
        statement: '无回滚预案不上线',
        confidence: 0.95,
        evidence_count: 3,
        active: true,
        created_at: '2026-10-01T00:00:00Z',
        updated_at: '2026-10-05T00:00:00Z',
      },
      {
        id: 'pri_2',
        realm_id: 'realm_life',
        category: 'boundary',
        title: '周末不处理非紧急工单',
        statement: '保护家庭休息与个人充电时间',
        confidence: 0.9,
        evidence_count: 2,
        active: true,
        created_at: '2026-10-01T00:00:00Z',
        updated_at: '2026-10-05T00:00:00Z',
      },
    ],
    proposals: [],
    live_sessions: [],
    live_todos: [],
    vault_checksum: 'abcdef1234567890',
    stats: {
      realm_count: 3,
      entity_count: 2,
      relation_count: 0,
      memory_count: 2,
      principle_count: 2,
      pending_proposals: 0,
      live_session_count: 0,
      open_todo_count: 0,
      sync_score: 75,
      realm_vitality: { realm_work: 80, realm_invest: 50, realm_life: 60 },
    },
    generated_at: '2026-10-08T09:00:00Z',
  }
}

function mockBaseNoosphereAPIs(defaultRealm = 'realm_work') {
  vi.spyOn(api, 'getNoosphereOverview').mockImplementation(async (rid) =>
    buildOverview(rid === undefined ? '' : rid),
  )
  vi.spyOn(api, 'getNoosphereScheduleRadar').mockResolvedValue({
    ok: true,
    days: 14,
    items: [],
    generated_at: '2026-10-08T09:00:00Z',
  })
  vi.spyOn(api, 'getNoosphereLoops').mockResolvedValue({
    ok: true,
    realm_id: defaultRealm,
    owed_to_me: [],
    my_commitments: [],
    stalled_loops: [],
    counts: { owed_to_me: 0, my_commitments: 0, stalled_loops: 0, total: 0 },
    entity_alerts: {},
    generated_at: '2026-10-08T09:00:00Z',
  })
  vi.spyOn(api, 'getNoosphereBriefings').mockResolvedValue({ ok: true, total: 0, items: [] })
  vi.spyOn(api, 'getNoospherePreFlight').mockResolvedValue({
    ok: true,
    total: 2,
    items: [
      {
        id: 'pf_work_1',
        realm_id: 'realm_work',
        source: 'oa_sentinel',
        autonomy_level: 'L3',
        status: 'pending',
        title: '工作域待审事项',
        summary: '仅工作域可见',
        recommendation: '待确认',
        recommended_action: 'review',
        created_at: '2026-10-08T09:00:00Z',
      },
    ],
  })
  vi.spyOn(api, 'getNoosphereDreamRuns').mockResolvedValue({ ok: true, total: 0, items: [] })
  vi.spyOn(api, 'getNoosphereCouncilRuns').mockResolvedValue({ ok: true, total: 0, items: [] })
  vi.spyOn(api, 'getNoosphereDecisions').mockResolvedValue({
    ok: true,
    realm_id: defaultRealm,
    items: [
      {
        id: 'dec_1',
        realm_id: 'realm_work',
        title: '首期采用单区域部署',
        verdict: '先验证核心路径再扩容',
        review_days: 14,
        decided_at: '2026-09-20T00:00:00Z',
        review_due_at: '2026-10-04T00:00:00Z',
        outcome: 'pending',
      },
      {
        id: 'dec_2',
        realm_id: 'realm_work',
        title: '核心模块拆分独立仓',
        verdict: '降低耦合，独立发版',
        review_days: 30,
        decided_at: '2026-09-25T00:00:00Z',
        review_due_at: '2026-10-25T00:00:00Z',
        outcome: 'pending',
      },
      {
        id: 'dec_hist',
        realm_id: 'realm_work',
        title: '采用自动化回归门禁',
        verdict: '所有合并必须跑完单测',
        lesson: '线上故障率下降明显',
        review_days: 14,
        decided_at: '2026-09-01T00:00:00Z',
        review_due_at: '2026-09-15T00:00:00Z',
        calibrated_at: '2026-09-16T00:00:00Z',
        outcome: 'accurate',
      },
    ],
    due: [
      {
        id: 'dec_1',
        realm_id: 'realm_work',
        title: '首期采用单区域部署',
        verdict: '先验证核心路径再扩容',
        review_days: 14,
        decided_at: '2026-09-20T00:00:00Z',
        review_due_at: '2026-10-04T00:00:00Z',
        outcome: 'pending',
      },
    ],
    stats: {
      total_decisions: 3,
      calibrated_count: 1,
      pending_due_count: 1,
      accurate_count: 1,
      partial_count: 0,
      regret_count: 0,
      accuracy_rate: 100,
      has_real_calibration: true,
      evolution: [],
    },
  })
  vi.spyOn(api, 'getNoosphereSchedule').mockResolvedValue({
    ok: true,
    schedule: {
      dream_hour: 3,
      dream_minute: 30,
      morning_hour: 8,
      morning_minute: 45,
      evening_hour: 18,
      evening_minute: 30,
      enable_dreamer: true,
      enable_briefings: true,
      enable_sensory: true,
    },
  })
  vi.spyOn(api, 'getNoosphereStandingOrders').mockResolvedValue({ ok: true, orders: [], logs: [] })
  vi.spyOn(api, 'getNoosphereWarRoomMissions').mockResolvedValue({ ok: true, missions: [] })
  vi.spyOn(api, 'getNoosphereSayDoGap').mockResolvedValue({
    ok: true,
    realm_id: defaultRealm,
    window_days: 14,
    alignment_score: 85,
    scanned_sessions: 1,
    scanned_meetings: 0,
    scanned_decisions: 1,
    scanned_loops: 0,
    attention_breakdown: [],
    gaps: [],
    wins: [],
    executive_summary: '摘要',
    generated_at: '2026-10-08T09:00:00Z',
  })
  vi.spyOn(api, 'getNoosphereStyleDNA').mockResolvedValue({
    ok: true,
    style_dna: {
      realm_id: defaultRealm,
      owner_name: '林远',
      core_style: '简洁直接',
      avg_sentence_chars: 18,
      signature_phrases: [],
      forbidden_cliches: [],
      sampled_utterances: 5,
      sampled_decisions: 2,
      voice_samples: [],
      audience_profiles: [],
      updated_at: '2026-10-08T09:00:00Z',
    },
  })
}

afterEach(() => {
  cleanup()
  vi.restoreAllMocks()
})

describe('Noosphere space regressions & invariants', () => {
  it('opens a scoped private stream and returns to the original conversation without reading it automatically', async () => {
    mockBaseNoosphereAPIs('realm_life')
    const topic = { id: 'garden', title: '育苗试验', realm_id: 'realm_life', realm: '生活', user: true, origin: '惦记', contacted: true, basis: '已播种' }
    const data = {
      revision: 4, enabled: true, topics: [topic, { ...topic, id: 'water', title: '灌溉', contacted: false, research: true },
        { ...topic, id: 'light', title: '补光', contacted: false, draft: '需要多晒太阳吗？' }],
      released: [{ id: 'soil', title: '换土', at: 1716998400 }],
    }
    const flow = vi.spyOn(api, 'getSelfFlow').mockImplementation(async realm => realm === 'realm_life' ? data : { ...data, topics: [], released: [] })
    const update = vi.spyOn(api, 'updateSelfFlow').mockResolvedValue({ ...data, revision: 5, released: [] })
    vi.spyOn(api, 'getSelfUnread').mockResolvedValue({ unread: 1 })
    const read = vi.spyOn(api, 'readSelfMessage').mockResolvedValue({ ok: true })
    const history = vi.spyOn(api, 'getSelfMessages').mockResolvedValue({ revision: 4, more: false, realms: { realm_life: '生活' },
      items: [{ id: 'one', cursor: 1, topic_id: 'garden', title: topic.title, realm_id: 'realm_life', body: '要浇水吗？', role: 'assistant', origin: '惦记', created_at: 1716998400, read_at: 0 }] })
    const { container } = render(<QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}>
      <MemoryRouter initialEntries={['/noosphere?tab=flow&realm=realm_life']}><MantineProvider><NoospherePage /></MantineProvider></MemoryRouter>
    </QueryClientProvider>)
    expect(await screen.findByText('育苗试验')).toBeInTheDocument()
    expect(container.querySelector('.route-page .noo-space-scroll[aria-label="心流内容"]')).toBeInTheDocument()
    expect(screen.getByRole('tab', { name: '分身' })).toHaveAttribute('aria-selected', 'true')
    expect(screen.queryByRole('group', { name: '领域切换' })).not.toBeInTheDocument()
    expect(flow.mock.calls[0][0]).toBe('realm_life')
    expect(screen.getByText('正在探索 · 1')).toBeInTheDocument()
    expect(screen.getByText('想和你聊聊 · 1')).toBeInTheDocument()
    fireEvent.click(screen.getAllByText('为什么想到这个？')[0])
    expect(screen.getAllByText('依据：已播种')[0]).toBeVisible()
    fireEvent.click(screen.getByText('重新惦记'))
    await waitFor(() => expect(screen.queryByText('换土')).not.toBeInTheDocument())
    expect(update).toHaveBeenCalledWith('realm_life', { action: 'reopen', topic_id: 'soil', revision: 4 })
    expect(history).not.toHaveBeenCalled()
    fireEvent.click(screen.getByText('接着聊'))
    const row = await screen.findByRole('button', { name: /生活 · 育苗试验/ })
    expect(history).toHaveBeenCalledWith(0, 'garden')
    expect(read).not.toHaveBeenCalled()
    fireEvent.click(row)
    expect(await screen.findByText('要浇水吗？')).toBeInTheDocument()
    await waitFor(() => expect(read.mock.calls[0]?.[0]).toBe('one'))
  })

  it('clears stale cross-realm state on realm switch and hides ghost PreFlight badge in panoramic mode', async () => {
    mockBaseNoosphereAPIs('realm_work')
    vi.spyOn(api, 'mirrorNoosphere').mockResolvedValue({
      ok: true,
      mode: 'local',
      llm_configured: false,
      answer: '工作域专属推演结论_ABC',
      matched_principles: [],
      matched_entities: [],
      matched_memories: [],
      capsule_prompt: 'CAP',
    })

    const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } })
    render(
      <QueryClientProvider client={qc}>
        <MemoryRouter initialEntries={['/noosphere']}>
          <MantineProvider>
            <NoospherePage />
          </MantineProvider>
        </MemoryRouter>
      </QueryClientProvider>,
    )

    // Work mode shows 1 PreFlight item in 总览 tab badge
    expect(await screen.findByText('工作域待审事项')).toBeInTheDocument()
    expect(screen.getByRole('tab', { name: /总览/ }).textContent).toContain('1')

    // Run mirror in Work realm
    const mirrorBox = screen.getByPlaceholderText(/输入待决策事项、会议片段/)
    fireEvent.change(mirrorBox, { target: { value: '工作域待清空问题' } })
    fireEvent.click(screen.getByRole('button', { name: '按原则推演' }))
    expect(await screen.findByText(/工作域专属推演结论_ABC/)).toBeInTheDocument()

    // Switch to Life realm -> mirror prompt & result must be cleared!
    fireEvent.click(screen.getByRole('button', { name: '生活' }))
    const lifeTextarea = (await screen.findByPlaceholderText(/写下一句生活想法/)) as HTMLTextAreaElement
    expect(screen.queryByText(/工作域专属推演结论_ABC/)).toBeNull()
    expect(lifeTextarea.value).toBe('')

    // Switch to Panoramic -> 总览 tab badge reflects visible panoramic pending PreFlight items
    fireEvent.click(screen.getByRole('button', { name: '全景' }))
    await waitFor(() => {
      expect(screen.getByTestId('pulse-panoramic-radar-card')).toBeInTheDocument()
    })
    expect(screen.getByRole('tab', { name: /总览/ }).textContent).toContain('1')
  })

  it('surfaces digital-twin unread/draft badge and unseen thought dot on 分身 tab and clears dot on visit', async () => {
    window.localStorage.removeItem('astrorder:noosphere:flow_seen_at')
    mockBaseNoosphereAPIs('realm_work')
    vi.spyOn(api, 'getNoosphereOverview').mockImplementation(async (rid) => {
      const ov = buildOverview(rid === undefined ? '' : rid)
      return {
        ...ov,
        stats: {
          ...ov.stats,
          unread_self_messages: 1,
          self_draft_count: 1,
          self_latest_thought_at: 1797471003,
        },
      }
    })
    vi.spyOn(api, 'getSelfFlow').mockResolvedValue({
      revision: 2, enabled: true, topics: [], released: [],
    })
    vi.spyOn(api, 'getNoosphereSelf').mockResolvedValue({
      generation: 1, revision: 2, paused: false, stale: false, realm_ids: [], sources: {}, facts: [],
    })

    const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } })
    const { rerender } = render(
      <QueryClientProvider client={qc}>
        <MemoryRouter initialEntries={['/noosphere']}>
          <MantineProvider>
            <NoospherePage />
          </MantineProvider>
        </MemoryRouter>
      </QueryClientProvider>,
    )

    // 分身 tab shows combined unread + draft count = 2
    await waitFor(() => {
      expect(screen.getByRole('tab', { name: /分身/ }).textContent).toContain('2')
    })

    // When unread+drafts drop to 0 while a newer thought exists, show unseen dot until visiting 分身
    vi.spyOn(api, 'getNoosphereOverview').mockImplementation(async (rid) => {
      const ov = buildOverview(rid === undefined ? '' : rid)
      return {
        ...ov,
        stats: { ...ov.stats, unread_self_messages: 0, self_draft_count: 0, self_latest_thought_at: 1797471003 },
      }
    })
    await qc.invalidateQueries({ queryKey: ['astrorder', 'noosphere'] })
    rerender(
      <QueryClientProvider client={qc}>
        <MemoryRouter initialEntries={['/noosphere']}>
          <MantineProvider>
            <NoospherePage />
          </MantineProvider>
        </MemoryRouter>
      </QueryClientProvider>,
    )
    expect(await screen.findByLabelText('分身有新想法')).toBeInTheDocument()
    fireEvent.click(screen.getByRole('tab', { name: /分身/ }))
    await waitFor(() => {
      expect(screen.queryByLabelText('分身有新想法')).not.toBeInTheDocument()
    })
  })

  it('preserves place entity kind, aliases, and allows explicit realm selection in panoramic mode', async () => {
    mockBaseNoosphereAPIs('')
    const upsertEntSpy = vi.spyOn(api, 'upsertNoosphereEntity').mockResolvedValue({
      ok: true,
      entity: {
        id: 'ent_place_1',
        realm_id: 'realm_life',
        kind: 'place',
        name: '西湖绿道',
        aliases: ['西湖步道', '湖边跑道'],
        summary: '周末晨跑首选地点',
        importance: 4,
        created_at: '2026-10-01T00:00:00Z',
        updated_at: '2026-10-08T00:00:00Z',
      },
    })
    const captureSpy = vi.spyOn(api, 'captureNoosphereMemory').mockResolvedValue({
      ok: true,
      memory: buildOverview('').memories[0],
    })

    const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } })
    render(
      <QueryClientProvider client={qc}>
        <MemoryRouter initialEntries={['/noosphere?realm=&tab=constellation']}>
          <MantineProvider>
            <NoospherePage />
          </MantineProvider>
        </MemoryRouter>
      </QueryClientProvider>,
    )

    // Click existing 'place' entity and open Edit modal -> kind 'place' must be preserved!
    fireEvent.click(await screen.findByRole('button', { name: '西湖绿道（场所）' }))
    fireEvent.click(await screen.findByRole('button', { name: '编辑节点' }))
    const kindSelect = (await screen.findByLabelText('节点类型')) as HTMLSelectElement
    expect(kindSelect.value).toBe('place')
    const realmSelect = screen.getByLabelText('节点归属领域') as HTMLSelectElement
    expect(realmSelect.value).toBe('realm_life')
    fireEvent.click(screen.getByRole('button', { name: '保存节点' }))
    await waitFor(() => {
      expect(upsertEntSpy).toHaveBeenCalledWith(
        expect.objectContaining({
          id: 'ent_place_1',
          kind: 'place',
          realm_id: 'realm_life',
          aliases: ['西湖步道', '湖边跑道'],
        }),
      )
    })

    // Switch to Codex in panoramic mode and explicitly pick realm_invest for quick capture
    fireEvent.click(screen.getByRole('tab', { name: '准则' }))
    const codexRealmSelect = screen.getByLabelText('归属领域') as HTMLSelectElement
    fireEvent.change(codexRealmSelect, { target: { value: 'realm_invest' } })
    fireEvent.change(screen.getByPlaceholderText(/记下一条决策/), {
      target: { value: '定投纪律确认：不追涨' },
    })
    fireEvent.click(screen.getByRole('button', { name: '记入时间轴' }))
    await waitFor(() => {
      expect(captureSpy).toHaveBeenCalledWith(
        expect.objectContaining({
          realm_id: 'realm_invest',
          content: '定投纪律确认：不追涨',
        }),
      )
    })
  })

  it('adapts CouncilSpace for Life/Invest, isolates voice sample state, and supports interactive Decision Review tab', () => {
    const calibrateSpy = vi.fn()
    const createDecSpy = vi.fn()
    const addSampleSpy = vi.fn()
    const overview = buildOverview('realm_life')

    render(
      <MantineProvider>
        <CouncilSpace
          overview={overview}
          activeRealmId="realm_life"
          avatarPluginEnabled={false}
          prompt=""
          onPromptChange={vi.fn()}
          currentRun={{
            id: 'c_life_1',
            realm_id: 'realm_life',
            prompt: '周末怎么安排更舒服？',
            mode: 'local',
            duration_ms: 120,
            seats: [
              { role: 'guardian', title: '边界审查', stance: '守住休息', accent: 'orange', points: ['预留半天放空'] },
              { role: 'pragmatist', title: '务实推进', stance: '轻松出行', accent: 'cobalt', points: ['近郊散步'] },
              { role: 'devil_advocate', title: '风险挑战', stance: '避免赶场', accent: 'amber', points: ['不要排太满'] },
            ],
            matrix: {
              verdict: '周六上午公园野餐，周日居家休整',
              alignment_score: 92,
              checklist: ['提前备好野餐垫'],
              ready_script: '周六上午出门晒太阳，周日好好在家补觉。',
              recommended_review_days: 7,
            },
            matched_principles: [],
            matched_entities: [],
            matched_memories: [],
            created_at: '2026-10-08T09:00:00Z',
          }}
          historyRuns={[]}
          onSelectRun={vi.fn()}
          councilLoading={false}
          onDeliberate={vi.fn()}
          decisionsData={{
            ok: true,
            realm_id: 'realm_life',
            items: [
              {
                id: 'd1',
                realm_id: 'realm_life',
                title: '决定一',
                verdict: '结论一',
                review_days: 7,
                decided_at: '2026-10-01T00:00:00Z',
                review_due_at: '2026-10-08T00:00:00Z',
                outcome: 'pending',
              },
              {
                id: 'd2',
                realm_id: 'realm_life',
                title: '决定二',
                verdict: '结论二',
                review_days: 14,
                decided_at: '2026-10-02T00:00:00Z',
                review_due_at: '2026-10-16T00:00:00Z',
                outcome: 'pending',
              },
              {
                id: 'd3',
                realm_id: 'realm_life',
                title: '已复盘决定',
                verdict: '早睡计划',
                lesson: '精力明显变好',
                review_days: 7,
                decided_at: '2026-09-20T00:00:00Z',
                review_due_at: '2026-09-27T00:00:00Z',
                calibrated_at: '2026-09-28T00:00:00Z',
                outcome: 'accurate',
              },
            ],
            due: [],
            stats: {
              total_decisions: 3,
              calibrated_count: 1,
              pending_due_count: 0,
              accurate_count: 1,
              partial_count: 0,
              regret_count: 0,
              accuracy_rate: 100,
              has_real_calibration: true,
              evolution: [],
            },
          }}
          onCalibrateDecision={calibrateSpy}
          onCreateDecision={createDecSpy}
          styleDNA={{
            realm_id: 'realm_life',
            owner_name: '林远',
            core_style: '温和自然',
            avg_sentence_chars: 16,
            signature_phrases: [],
            forbidden_cliches: [],
            sampled_utterances: 2,
            sampled_decisions: 1,
            voice_samples: [
              { id: 'vs1', realm_id: 'realm_life', audience_role: 'family', sample_text: '周末一起去公园走走吧', created_at: '2026-10-01T00:00:00Z' },
            ],
            audience_profiles: [],
            updated_at: '2026-10-08T00:00:00Z',
          }}
          onAddVoiceSample={addSampleSpy}
          decisionLoading={false}
          onCommitDecision={vi.fn()}
          onCopyScript={vi.fn()}
          onDispatchToSteward={vi.fn()}
        />
      </MantineProvider>,
    )

    // Life realm seat titles & conclusion label ("行动建议", NOT "建议口径")
    expect(screen.getByText('生活边界')).toBeInTheDocument()
    expect(screen.getByText('从容推进')).toBeInTheDocument()
    expect(screen.getByText('换位思考')).toBeInTheDocument()
    expect(screen.getByText('行动建议')).toBeInTheDocument()
    expect(screen.queryByText('建议口径')).toBeNull()

    // Ghostwrite tab: voice sample audience role translated ('family' -> '家人/伴侣') & sample form isolated from ghostwrite target name!
    fireEvent.click(screen.getByRole('tab', { name: '按对象拟稿' }))
    expect(screen.getByText('家人/伴侣')).toBeInTheDocument()
    const gwTargetInput = screen.getByPlaceholderText(/例如：伴侣/) as HTMLInputElement
    fireEvent.change(gwTargetInput, { target: { value: '小陈' } })
    fireEvent.click(screen.getByRole('button', { name: '收录原话范本' }))
    const sampleTargetInput = screen.getByLabelText('范本对象称呼') as HTMLInputElement
    fireEvent.change(sampleTargetInput, { target: { value: '老爸' } })
    // Changing sample target does NOT clobber ghostwrite target!
    expect(gwTargetInput.value).toBe('小陈')

    // 3rd sub-mode tab: 决策回访 -> click ANY pending decision ('决定二') to calibrate, click historical ('已复盘决定') to inspect!
    fireEvent.click(screen.getByRole('tab', { name: /决策回访/ }))
    fireEvent.click(screen.getByRole('button', { name: /决定二/ }))
    fireEvent.click(screen.getByRole('button', { name: '保存回访结果' }))
    expect(calibrateSpy).toHaveBeenCalledWith('d2', 'accurate', '')

    fireEvent.click(screen.getByRole('button', { name: /已复盘决定/ }))
    expect(screen.getByText('回访复盘：')).toBeInTheDocument()
    expect(screen.getAllByText(/精力明显变好/).length).toBeGreaterThanOrEqual(2)

    // Create new decision with linked principle & entity
    fireEvent.click(screen.getByRole('button', { name: '记录新决策' }))
    fireEvent.change(screen.getByPlaceholderText(/每周保留至少半天/), { target: { value: '每周三晚上游泳' } })
    fireEvent.change(screen.getByPlaceholderText(/写清核心判断/), { target: { value: '坚持规律有氧运动' } })
    fireEvent.click(screen.getByRole('button', { name: '周末不处理非紧急工单' }))
    fireEvent.click(screen.getByRole('button', { name: '西湖绿道' }))
    fireEvent.click(screen.getByRole('button', { name: '保存并设回访' }))
    expect(createDecSpy).toHaveBeenCalledWith(
      expect.objectContaining({
        title: '每周三晚上游泳',
        linked_principle_ids: ['pri_2'],
        linked_entity_ids: ['ent_place_1'],
      }),
    )
  })

  it('supports Codex search/filter, principle active switch, memory pin/inline-edit, realm management, and empty core_values without work fallback', () => {
    const togglePrincipleSpy = vi.fn()
    const updateMemSpy = vi.fn()
    const saveRealmSpy = vi.fn()
    const openAgentsSpy = vi.fn()
    const overview = buildOverview('')

    render(
      <MantineProvider>
        <CodexChronicleSpace
          overview={overview}
          onEditIdentity={vi.fn()}
          onPreviewCapsule={vi.fn()}
          onAddPrinciple={vi.fn()}
          onTogglePrincipleActive={togglePrincipleSpy}
          onDeletePrinciple={vi.fn()}
          onQuickCapture={vi.fn()}
          onUpdateMemory={updateMemSpy}
          onDeleteMemory={vi.fn()}
          onSaveRealm={saveRealmSpy}
          onOpenNewRealm={vi.fn()}
          onOpenRealmAgents={openAgentsSpy}
          onExportVaultJSON={vi.fn()}
          onExportBiographyMD={vi.fn()}
          onImportVaultFile={vi.fn()}
          onCopyChecksum={vi.fn()}
        />
      </MantineProvider>,
    )

    // Empty core_values does NOT render hardcoded work fallback tags
    expect(screen.queryByText('重架构与安全')).toBeNull()
    expect(screen.getByText(/暂未填写核心关注点/)).toBeInTheDocument()

    // Search principles
    fireEvent.change(screen.getByLabelText('搜索原则'), { target: { value: '回滚' } })
    expect(screen.getByText('变更必须可回滚')).toBeInTheDocument()
    expect(screen.queryByText('周末不处理非紧急工单')).toBeNull()
    fireEvent.change(screen.getByLabelText('搜索原则'), { target: { value: '' } })

    // Toggle principle active switch
    fireEvent.click(screen.getByLabelText('启用原则 变更必须可回滚'))
    expect(togglePrincipleSpy).toHaveBeenCalledWith(expect.objectContaining({ id: 'pri_1' }), false)

    // Filter memories by kind & pin memory
    fireEvent.click(screen.getByRole('button', { name: '事件' }))
    expect(screen.getByText('周末家庭公园野餐')).toBeInTheDocument()
    expect(screen.queryByText('核心服务启用灰度发布')).toBeNull()
    fireEvent.click(screen.getByRole('button', { name: '置顶记忆' }))
    expect(updateMemSpy).toHaveBeenCalledWith(expect.objectContaining({ id: 'mem_2', pinned: true }))

    // Inline edit memory
    fireEvent.click(screen.getByRole('button', { name: '编辑记忆' }))
    fireEvent.change(screen.getByLabelText('编辑记忆标题'), { target: { value: '周末公园野餐（已改期）' } })
    fireEvent.click(screen.getByRole('button', { name: '保存' }))
    expect(updateMemSpy).toHaveBeenCalledWith(
      expect.objectContaining({ id: 'mem_2', title: '周末公园野餐（已改期）' }),
    )

    // Realm management card: inline edit & 1-click open 识海指引
    expect(screen.getByTestId('codex-realm-manage-card')).toBeInTheDocument()
    fireEvent.click(screen.getByRole('button', { name: '打开 生活 识海指引' }))
    expect(openAgentsSpy).toHaveBeenCalledWith('realm_life')

    fireEvent.click(screen.getByRole('button', { name: '编辑领域 生活' }))
    fireEvent.change(screen.getByLabelText('领域简介'), { target: { value: '家人、健康与旅行' } })
    fireEvent.click(screen.getByRole('button', { name: '保存领域' }))
    expect(saveRealmSpy).toHaveBeenCalledWith(
      expect.objectContaining({ id: 'realm_life', subtitle: '家人、健康与旅行' }),
    )
  })

  it('guards unsaved edits when switching realm tabs inside RealmAgentsModal', async () => {
    vi.spyOn(api, 'getNoosphereRealmWorkspace').mockImplementation(async (rid) => ({
      ok: true,
      workspace: {
        realm_id: rid,
        realm_name: rid === 'realm_life' ? '生活' : '工作',
        slug: rid.replace('realm_', ''),
        workspace: `~/realms/${rid}`,
        agents_md_path: `~/realms/${rid}/AGENTS.md`,
        agents_md: `initial content for ${rid}`,
        exists: true,
        agents_md_exists: true,
        managed: true,
      },
    }))

    render(
      <MantineProvider>
        <RealmAgentsModal
          opened
          realms={REALMS}
          initialRealmId="realm_work"
          onClose={vi.fn()}
        />
      </MantineProvider>,
    )

    const textarea = (await screen.findByLabelText('指引正文')) as HTMLTextAreaElement
    await waitFor(() => {
      expect(textarea.value).toBe('initial content for realm_work')
    })

    // Modify draft so isDirty = true, then try switching to 生活 tab
    fireEvent.change(textarea, { target: { value: 'unsaved edits in work' } })
    fireEvent.click(screen.getByRole('tab', { name: '生活' }))

    // Must NOT discard edits immediately; shows inline confirmation button '放弃并切换'
    expect(textarea.value).toBe('unsaved edits in work')
    expect(screen.getByRole('button', { name: '放弃并切换' })).toBeInTheDocument()

    // Confirming '放弃并切换' switches realm and loads 生活 content
    fireEvent.click(screen.getByRole('button', { name: '放弃并切换' }))
    await waitFor(() => {
      expect(textarea.value).toBe('initial content for realm_life')
    })
  })

  it('supports deep links ?decision= and ?memory=', async () => {
    mockBaseNoosphereAPIs('realm_work')
    const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } })
    render(
      <QueryClientProvider client={qc}>
        <MemoryRouter initialEntries={['/noosphere?decision=dec_2']}>
          <MantineProvider>
            <NoospherePage />
          </MantineProvider>
        </MemoryRouter>
      </QueryClientProvider>,
    )

    // Deep link ?decision=dec_2 lands on Council -> 决策回访 sub-mode with dec_2 selected!
    expect(await screen.findByRole('tab', { name: /决策回访/ })).toHaveAttribute('aria-selected', 'true')
    expect((await screen.findAllByText('核心模块拆分独立仓')).length).toBeGreaterThanOrEqual(1)

    cleanup()
    const qc2 = new QueryClient({ defaultOptions: { queries: { retry: false } } })
    const { container } = render(
      <QueryClientProvider client={qc2}>
        <MemoryRouter initialEntries={['/noosphere?realm=&memory=mem_2']}>
          <MantineProvider>
            <NoospherePage />
          </MantineProvider>
        </MemoryRouter>
      </QueryClientProvider>,
    )
    expect(await screen.findByRole('tab', { name: '准则' })).toHaveAttribute('aria-selected', 'true')
    await waitFor(() => {
      expect(container.querySelector('.noo-chronicle-entry.is-deeplink-focus')).toBeInTheDocument()
    })
    expect(screen.getByText('周末家庭公园野餐')).toBeInTheDocument()
  })
})
