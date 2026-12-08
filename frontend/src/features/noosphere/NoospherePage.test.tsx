import { MantineProvider } from '@mantine/core'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { act, cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react'
import { MemoryRouter } from 'react-router-dom'
import { afterEach, describe, expect, it, vi } from 'vitest'
import { api, type NoosphereOverviewResponse } from '../../api/client'
import {
  usePluginSettingsStore,
  WORKSPACE_NOOSPHERE_AVATAR_PLUGIN_ID,
} from '../plugins/pluginSettingsStore'
import { NoospherePage } from './NoospherePage'

const MOCK_OVERVIEW: NoosphereOverviewResponse = {
  ok: true,
  active_realm_id: 'realm_work',
  identity: {
    owner_name: '郭路伟',
    tagline: '中后台架构小组长',
    voice_style: '结论先行 · 务实直接',
    core_values: ['结论先行', '重架构与安全', '务实推进'],
    created_at: '2026-12-07T08:00:00Z',
    updated_at: '2026-12-07T08:00:00Z',
  },
  meta: {
    total_confirmed: 3,
    total_dismissed: 1,
  },
  realms: [
    {
      id: 'realm_work',
      slug: 'work',
      name: '工作',
      subtitle: '事业与架构',
      accent: 'cobalt',
      isolation: 'strict',
      project_tags: ['公司'],
      auto_inject_capsule: true,
      auto_assimilate: true,
      sort_order: 1,
      created_at: '2026-12-07T08:00:00Z',
      updated_at: '2026-12-07T08:00:00Z',
    },
    {
      id: 'realm_invest',
      slug: 'invest',
      name: '个人投资',
      subtitle: '交易与模拟盘',
      accent: 'mustard',
      isolation: 'strict',
      project_names: ['stock'],
      auto_inject_capsule: true,
      auto_assimilate: true,
      sort_order: 2,
      created_at: '2026-12-07T08:00:00Z',
      updated_at: '2026-12-07T08:00:00Z',
    },
  ],
  entities: [
    {
      id: 'ent_self',
      realm_id: 'realm_work',
      kind: 'person',
      name: '郭路伟',
      summary: '中后台架构小组长',
      status: 'active',
      importance: 5,
      is_self: true,
      created_at: '2026-12-07T08:00:00Z',
      updated_at: '2026-12-07T08:00:00Z',
    },
    {
      id: 'ent_kexin',
      realm_id: 'realm_work',
      kind: 'project',
      name: '可信数据空间',
      summary: '集团级数据流通基础设施',
      status: 'active',
      importance: 5,
      linked_project: '可信空间',
      linked_paths: ['P:\\OneDrive\\可信数据空间', '/home/luwei/workspace/kexin'],
      attributes: { 承建厂商: '滴普科技', 阶段: '试点上线' },
      tags: ['建设期'],
      created_at: '2026-12-07T08:00:00Z',
      updated_at: '2026-12-07T08:00:00Z',
    },
    {
      id: 'ent_ydl',
      realm_id: 'realm_work',
      kind: 'person',
      name: '于丹丽',
      summary: '业务侧核心拍板人',
      status: 'active',
      importance: 4,
      created_at: '2026-12-07T08:00:00Z',
      updated_at: '2026-12-07T08:00:00Z',
    },
    {
      id: 'ent_long_org',
      realm_id: 'realm_work',
      kind: 'org',
      name: '无锡数据集团有限公司',
      summary: '长名称组织实体，必须渲染为球外高对比度标签',
      status: 'active',
      importance: 3,
      created_at: '2026-12-07T08:00:00Z',
      updated_at: '2026-12-07T08:00:00Z',
    },
  ],
  relations: [
    {
      id: 'rel_1',
      realm_id: 'realm_work',
      from_id: 'ent_ydl',
      to_id: 'ent_kexin',
      rel: 'business_decision_maker',
      label: '业务拍板',
      weight: 4,
      created_at: '2026-12-07T08:00:00Z',
      updated_at: '2026-12-07T08:00:00Z',
    },
  ],
  memories: [
    {
      id: 'mem_1',
      realm_id: 'realm_work',
      kind: 'decision',
      title: '初期暂不拉双专线',
      content: '于丹丽确认上线初期使用人较少，先按单链路打通验证',
      impact: 'high',
      occurred_at: '2026-12-07',
      entity_ids: ['ent_ydl', 'ent_kexin'],
      provenance: { source_type: 'meeting', source_title: '周例会' },
      created_at: '2026-12-07T08:00:00Z',
      updated_at: '2026-12-07T08:00:00Z',
    },
  ],
  principles: [
    {
      id: 'pri_1',
      realm_id: 'realm_work',
      category: 'redline',
      title: '管理端绝不外露',
      statement: '所有生产后台管理端严禁经 SLB 暴露至公网',
      confidence: 0.96,
      evidence_count: 4,
      active: true,
      created_at: '2026-12-07T08:00:00Z',
      updated_at: '2026-12-07T08:00:00Z',
    },
  ],
  proposals: [
    {
      id: 'prop_1',
      realm_id: 'realm_work',
      kind: 'memory',
      status: 'pending',
      title: '会议沉淀：周例会专线口径',
      summary: '确认初期先单链路验证，后续用的人多起来再扩容双专线',
      confidence: 0.88,
      provenance: { source_type: 'meeting', source_title: '运维周例会' },
      created_at: '2026-12-07T09:00:00Z',
    },
  ],
  live_sessions: [
    {
      key: 'local-codex::s1',
      agent_id: 'local-codex',
      session_id: 's1',
      title: '可信数据空间部署与安全方案审查',
      status: 'idle',
      project_name: '可信空间',
      updated_at: '2026-12-07T06:00:00Z',
    },
  ],
  live_todos: [
    {
      id: 'todo_1',
      source: 'personal',
      text: '[可信空间] 守住L1安全底线',
      priority: 'high',
      due_date: '2026-12-08',
      project_key: '可信空间',
      linked_session_key: 'local-codex::s1',
    },
  ],
  vault_checksum: '4f3e2b7d9a6c1e88',
  stats: {
    realm_count: 2,
    entity_count: 3,
    relation_count: 1,
    memory_count: 1,
    principle_count: 1,
    pending_proposals: 1,
    live_session_count: 1,
    open_todo_count: 1,
    sync_score: 88,
    realm_vitality: { realm_work: 88, realm_invest: 42 },
  },
  generated_at: '2026-12-07T09:10:00Z',
}

afterEach(() => {
  cleanup()
  vi.restoreAllMocks()
})

describe('NoospherePage', () => {
  it('renders Pulse resonance dial, proposals, Constellation dossier, and Codex chronicle', async () => {
    vi.spyOn(api, 'getNoosphereOverview').mockResolvedValue(MOCK_OVERVIEW)
    vi.spyOn(api, 'getNoosphereLoops').mockResolvedValue({
      ok: true,
      realm_id: 'realm_work',
      owed_to_me: [
        {
          id: 'todo:owed_1',
          realm_id: 'realm_work',
          category: 'owed_to_me',
          title: '双专线排期确认',
          counterparty: '于丹丽',
          overdue_days: 3,
          status_label: '逾期 3 天',
          severity: 'high',
          source: 'personal_todo',
          entity_id: 'ent_ydl',
          entity_name: '于丹丽',
        },
      ],
      my_commitments: [],
      stalled_loops: [],
      counts: { owed_to_me: 1, my_commitments: 0, stalled_loops: 0, total: 1 },
      entity_alerts: {
        ent_ydl: {
          entity_id: 'ent_ydl',
          entity_name: '于丹丽',
          severity: 'overdue',
          badge_text: '逾期 3 天 · 双专线排期',
          loop_id: 'todo:owed_1',
          overdue_days: 3,
        },
      },
      generated_at: '2026-12-07T09:10:00Z',
    })
    vi.spyOn(api, 'getNoosphereBriefings').mockResolvedValue({
      ok: true,
      total: 1,
      items: [
        {
          id: 'brief_1',
          realm_id: 'realm_work',
          kind: 'pre_meeting',
          title: '会前简报 · 可信空间周例会',
          summary: '围绕可信数据空间已完成 1 跳检索。',
          key_people: [{ label: '于丹丽', detail: '业务侧核心拍板人' }],
          open_loops: [{ label: '于丹丽 · 逾期 3 天', detail: '双专线排期确认', severity: 'high' }],
          redlines: [{ label: '管理端绝不外露', detail: '严禁公网暴露', severity: 'high' }],
          opening_script: '先核对双专线节点并守住安全底线。',
          recommended_actions: ['明确排期'],
          generated_at: '2026-12-07T09:05:00Z',
        },
      ],
    })
    vi.spyOn(api, 'getNoospherePreFlight').mockResolvedValue({
      ok: true,
      total: 1,
      items: [
        {
          id: 'pfp_1',
          realm_id: 'realm_work',
          source: 'oa_sentinel',
          autonomy_level: 'L3',
          status: 'pending',
          title: 'OA 审批 · 外部云盘接口放行申请',
          summary: '申请临时放行核心数据至外部云盘',
          triggered_redlines: ['管理端绝不外露'],
          recommendation: '建议退回走内网专线',
          recommended_action: 'reject',
          draft_reason: '触发核心安全红线，暂不予放行',
          created_at: '2026-12-07T09:00:00Z',
        },
      ],
    })
    vi.spyOn(api, 'getNoosphereDreamRuns').mockResolvedValue({ ok: true, total: 0, items: [] })
    vi.spyOn(api, 'getNoosphereCouncilRuns').mockResolvedValue({ ok: true, total: 0, items: [] })
    // V4 100× Engine spies
    vi.spyOn(api, 'getNoosphereStandingOrders').mockResolvedValue({
      ok: true,
      orders: [
        {
          id: 'order_oa_redline_guard',
          realm_id: 'realm_work',
          name: 'OA 审批红线预审',
          description: '捕获 OA 待审批变更自动核对红线并推微信/钉钉',
          trigger_type: 'oa_sentinel',
          autonomy_level: 'L3',
          action_kind: 'preflight_and_push_im',
          push_im: true,
          enabled: true,
          built_in: true,
          run_count: 2,
          created_at: '2026-12-07T08:00:00Z',
          updated_at: '2026-12-07T08:00:00Z',
        },
      ],
      logs: [],
    })
    const runOrderSpy = vi.spyOn(api, 'runNoosphereStandingOrder').mockResolvedValue({
      ok: true,
      log: {
        id: 'rflx_1',
        order_id: 'order_oa_redline_guard',
        order_name: 'OA 审批红线预审',
        realm_id: 'realm_work',
        trigger_type: 'oa_sentinel',
        trigger_summary: '手动立即触发',
        autonomy_level: 'L3',
        action_kind: 'preflight_and_push_im',
        status: 'pushed_im',
        output_summary: '巡检完成：已向 IM 推送红线预审摘要',
        im_pushed: true,
        ran_at: '2026-12-08T08:00:00Z',
      },
    })
    vi.spyOn(api, 'getNoosphereWarRoomMissions').mockResolvedValue({ ok: true, missions: [] })
    const warRoomSpy = vi.spyOn(api, 'launchNoosphereWarRoom').mockResolvedValue({
      ok: true,
      mission: {
        id: 'war_1',
        realm_id: 'realm_work',
        objective: '评估可信数据空间专线延期兜底方案',
        status: 'synthesized',
        tracks: [
          { id: 't1', role: 'graphrag', title: '步骤 1 · 图谱检索', status: 'completed', summary: '定位 2 个节点' },
          { id: 't2', role: 'risk_domino', title: '步骤 2 · 影响核查', status: 'completed', summary: '波及 2 个节点' },
        ],
        executive_brief: '【研判议题】评估可信数据空间专线延期兜底方案',
        spoken_summary: '专题研判已完成：定位 2 个节点与 1 条红线。',
        opening_script: '于丹丽，先同步下可信数据空间双专线的两套兜底方案。',
        key_risks: ['红线护栏：《管理端绝不外露》不可退让'],
        recommended_moves: ['48 小时先落最小闭环'],
        created_at: '2026-12-08T08:00:00Z',
        updated_at: '2026-12-08T08:00:00Z',
      },
    })
    vi.spyOn(api, 'getNoosphereSayDoGap').mockResolvedValue({
      ok: true,
      realm_id: 'realm_work',
      window_days: 14,
      alignment_score: 82,
      scanned_sessions: 12,
      scanned_meetings: 4,
      scanned_decisions: 2,
      scanned_loops: 3,
      attention_breakdown: [
        { category: 'strategic', label: '核心架构与主线建设', count: 7, percent: 50, accent: 'cobalt' },
        { category: 'governance', label: '会议、周报与审批协同', count: 4, percent: 29, accent: 'mustard' },
        { category: 'firefight', label: '运维救火与临时排障', count: 3, percent: 21, accent: 'orange' },
      ],
      gaps: [
        {
          id: 'gap_overdue_owed',
          severity: 'high',
          principle_or_goal: '对外承诺按期闭环',
          actual_behavior: '有 1 项对方待交付已逾期',
          evidence_summary: '需自动催办',
          recommended_reflex: '开启逾期自动拟催办规则',
          suggested_order_name: '逾期承诺自动催办',
          suggested_trigger_type: 'loop_overdue',
        },
      ],
      wins: ['精力分配健康'],
      executive_summary: '近 14 天统计 12 个会话，当前目标聚焦度 82/100。',
      generated_at: '2026-12-08T08:00:00Z',
    })
    vi.spyOn(api, 'getNoosphereStyleDNA').mockResolvedValue({
      ok: true,
      style_dna: {
        realm_id: 'realm_work',
        owner_name: '郭路伟',
        core_style: '结论先行、短句务实、零废话',
        avg_sentence_chars: 24,
        signature_phrases: ['先说结论', '最小闭环'],
        forbidden_cliches: ['赋能', '抓手', '颗粒度'],
        sampled_utterances: 18,
        sampled_decisions: 5,
        audience_profiles: [],
        updated_at: '2026-12-08T08:00:00Z',
      },
    })
    const ghostwriteSpy = vi.spyOn(api, 'draftNoosphereGhostwrite').mockResolvedValue({
      ok: true,
      target_name: '于丹丽',
      inferred_role: 'leadership',
      role_label: '对上级 / 决策层',
      context_signals: ['历史履约靠谱度 92%'],
      variants: [
        { tone: 'crisp', label: '直接精炼版', content: '于丹丽，同步下双专线结论：先最小闭环验证。' },
        { tone: 'diplomatic', label: '温和推进版', content: '于丹丽，向您简报两套专线方案。' },
        { tone: 'firm', label: '底线施压版', content: '于丹丽，先预警红线：管理端绝不外露。' },
      ],
      style_notes: '已按对上级口吻生成',
      generated_at: '2026-12-08T08:00:00Z',
    })
    vi.spyOn(api, 'getNoosphereEntityPulse').mockResolvedValue({
      ok: true,
      pulse: {
        entity_id: 'ent_kexin',
        entity_name: '可信数据空间',
        entity_kind: 'project',
        reliability_score: 88,
        has_reliability_evidence: true,
        temperature: 'hot',
        days_since_last_touch: 1,
        owed_to_me_count: 1,
        overdue_count: 0,
        i_owe_count: 0,
        recent_meetings_count: 2,
        related_decisions_count: 1,
        related_sessions_count: 3,
        risk_tag: '高频活跃',
        relationship_hint: '近期协作节奏紧密，重点守住既定里程碑与安全红线。',
        timeline: [],
        computed_at: '2026-12-08T08:00:00Z',
      },
    })
    const dominoSpy = vi.spyOn(api, 'simulateNoosphereDomino').mockResolvedValue({
      ok: true,
      source_entity_id: 'ent_kexin',
      source_entity_name: '可信数据空间',
      scenario: '交付延期两周',
      blast_radius_count: 1,
      impacted_entity_ids: ['ent_kexin', 'ent_ydl'],
      impacted_edge_ids: ['rel_1'],
      waves: [
        {
          entity_id: 'ent_ydl',
          entity_name: '于丹丽',
          entity_kind: 'person',
          hop: 1,
          severity: 'critical',
          risk_score: 85,
          path_labels: ['业务拍板'],
          impact_reason: '经由业务拍板传导，需提前同步预期',
        },
      ],
      triggered_redlines: ['管理端绝不外露'],
      notify_people: ['于丹丽'],
      mitigation_playbook: ['立即隔离冲击源'],
      heads_up_script: '于丹丽，提前同步一个可信数据空间进度风险及两套兜底方案。',
      simulated_at: '2026-12-08T08:00:00Z',
    })
    vi.spyOn(api, 'getNoosphereDecisions').mockResolvedValue({
      ok: true,
      realm_id: 'realm_work',
      items: [
        {
          id: 'dec_1',
          realm_id: 'realm_work',
          title: '可信空间首期采用双专线物理隔离',
          verdict: '先沙箱验证再上线',
          linked_principle_ids: ['pri_1'],
          linked_principle_titles: ['管理端绝不外露'],
          review_days: 14,
          decided_at: '2026-11-23T08:00:00Z',
          review_due_at: '2026-12-07T08:00:00Z',
          outcome: 'pending',
        },
      ],
      due: [
        {
          id: 'dec_1',
          realm_id: 'realm_work',
          title: '可信空间首期采用双专线物理隔离',
          verdict: '先沙箱验证再上线',
          linked_principle_ids: ['pri_1'],
          linked_principle_titles: ['管理端绝不外露'],
          review_days: 14,
          decided_at: '2026-11-23T08:00:00Z',
          review_due_at: '2026-12-07T08:00:00Z',
          outcome: 'pending',
        },
      ],
      stats: {
        total_decisions: 1,
        calibrated_count: 0,
        pending_due_count: 1,
        accurate_count: 0,
        partial_count: 0,
        regret_count: 0,
        accuracy_rate: 0,
        has_real_calibration: false,
        evolution: [],
      },
    })
    vi.spyOn(api, 'getNoosphereSchedule').mockResolvedValue({
      ok: true,
      schedule: {
        dream_hour: 3,
        dream_minute: 0,
        morning_hour: 8,
        morning_minute: 45,
        evening_hour: 18,
        evening_minute: 30,
        enable_dreamer: true,
        enable_briefings: true,
        enable_sensory: true,
      },
    })
    const councilSpy = vi.spyOn(api, 'deliberateNoosphereCouncil').mockResolvedValue({
      ok: true,
      run: {
        id: 'council_1',
        realm_id: 'realm_work',
        realm_name: '工作',
        prompt: '可信空间试点是否允许先上线后补审计？',
        mode: 'local',
        duration_ms: 42,
        seats: [
          { role: 'guardian', title: '边界审查', stance: '明确反对', accent: 'orange', points: ['1. 安全底线绝不后置'] },
          { role: 'pragmatist', title: '务实推进', stance: '有条件推进', accent: 'cobalt', points: ['1. 仅批脱敏沙箱演示'] },
          { role: 'devil_advocate', title: '风险挑战', stance: '风险警示', accent: 'amber', points: ['1. 警惕承诺漂移'] },
        ],
        matrix: {
          verdict: '仅批脱敏沙箱演示，严锁生产上线前置审计',
          alignment_score: 94,
          checklist: ['签发书面沙箱边界', '锁定 14 天审计硬截止日'],
          ready_script: '同意开展沙箱演示，但不接生产真实数据，安全审计作为正式上线唯一前置门禁。',
          recommended_review_days: 14,
        },
        matched_principles: MOCK_OVERVIEW.principles,
        matched_entities: [MOCK_OVERVIEW.entities[1]],
        matched_memories: MOCK_OVERVIEW.memories,
        created_at: '2026-12-07T09:15:00Z',
      },
    })
    const createDecisionSpy = vi.spyOn(api, 'createNoosphereDecision').mockResolvedValue({
      ok: true,
      decision: {
        id: 'dec_2',
        realm_id: 'realm_work',
        title: '可信空间试点是否允许先上线后补审计？',
        verdict: '仅批脱敏沙箱演示，严锁生产上线前置审计',
        review_days: 14,
        decided_at: '2026-12-07T09:16:00Z',
        review_due_at: '2026-12-21T09:16:00Z',
        outcome: 'pending',
      },
      stats: {
        total_decisions: 2,
        calibrated_count: 0,
        pending_due_count: 1,
        accurate_count: 0,
        partial_count: 0,
        regret_count: 0,
        accuracy_rate: 0,
        has_real_calibration: false,
        evolution: [],
      },
    })
    const calibrateSpy = vi.spyOn(api, 'calibrateNoosphereDecision').mockResolvedValue({
      ok: true,
      decision: {
        id: 'dec_1',
        realm_id: 'realm_work',
        title: '可信空间首期采用双专线物理隔离',
        verdict: '先沙箱验证再上线',
        review_days: 14,
        decided_at: '2026-11-23T08:00:00Z',
        review_due_at: '2026-12-07T08:00:00Z',
        outcome: 'accurate',
      },
      updated_principles: MOCK_OVERVIEW.principles,
      stats: {
        total_decisions: 1,
        calibrated_count: 1,
        pending_due_count: 0,
        accurate_count: 1,
        partial_count: 0,
        regret_count: 0,
        accuracy_rate: 100,
        has_real_calibration: true,
        evolution: [],
      },
    })
    const resolveSpy = vi.spyOn(api, 'resolveNoosphereProposal').mockResolvedValue({
      ok: true,
      proposal: { ...MOCK_OVERVIEW.proposals[0], status: 'accepted' },
    })
    const mirrorSpy = vi.spyOn(api, 'mirrorNoosphere').mockResolvedValue({
      ok: true,
      mode: 'local',
      llm_configured: true,
      answer: '优先守住管理端绝不外露的 L1 硬底线。',
      matched_principles: MOCK_OVERVIEW.principles,
      matched_entities: [MOCK_OVERVIEW.entities[1]],
      matched_memories: MOCK_OVERVIEW.memories,
      capsule_prompt: 'CAPSULE',
      security_channel: 'external_unmasked',
      security_blocked_external: true,
      security_warning: '当前「工作域」受敏感域脱敏策略保护，默认辅助模型未经过脱敏网关，已自动切换为本地识海推演。',
    })
    const captureSpy = vi.spyOn(api, 'captureNoosphereMemory').mockResolvedValue({
      ok: true,
      memory: MOCK_OVERVIEW.memories[0],
    })
    vi.spyOn(api, 'getConciergeState').mockResolvedValue({
      avatar_state: 'idle',
      bound_mode: true,
      steward_session_key: 'local-codex::sess-pm-1',
      steward_session_title: '识海化身 · pm',
      settings: {
        skin: 'orb',
        voice_policy: 'remote_voice_only',
        tts_voice: 'male',
        tts_rate: 1.08,
        l1_auto_execute: true,
        l2_auto_draft: true,
        l3_always_confirm: true,
        route_remote_to_concierge: true,
        avatar_enabled: true,
        bound_project_key: 'proj-pm',
        bound_project_name: 'pm',
        bound_workspace: '/home/luwei/workspace/glgc/pm',
        bound_agent_id: 'local-codex',
        steward_session_key: 'local-codex::sess-pm-1',
      },
      active_jobs: [],
      recent_jobs: [],
      pending_decisions: [],
      briefings: [],
      counts: { active_jobs: 0, pending_decisions: 0, unread_briefings: 0 },
      meeting_silent: false,
      updated_at: '2026-12-07T12:00:00Z',
    })
    vi.spyOn(api, 'getConciergeTargets').mockResolvedValue({
      ok: true,
      projects: [{ key: 'proj-pm', name: 'pm', workspace: '/home/luwei/workspace/glgc/pm' }],
      agents: [{ id: 'local-codex', name: 'Codex', kind: 'codex', status: 'ready' }],
    })
    vi.spyOn(api, 'getConciergeAgentsMD').mockResolvedValue({
      ok: true,
      bound: true,
      workspace: '/home/luwei/workspace/glgc/pm',
      path: '/home/luwei/workspace/glgc/pm/AGENTS.md',
      exists: true,
      has_noosphere_section: true,
      content: '# PM AGENTS.md\nastrorder-agent mind overview',
      recommended_section: '## 识海',
      default_template: '# 默认',
    })

    const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } })
    const { container } = render(
      <QueryClientProvider client={qc}>
        <MemoryRouter initialEntries={['/noosphere']}>
          <MantineProvider>
            <NoospherePage />
          </MantineProvider>
        </MemoryRouter>
      </QueryClientProvider>,
    )

    // 0. Root mounts with .route-page shell height contract, edge-anchored scroll panel,
    // and left-anchored tablist keeping top-center clear for the Dynamic Island
    expect(container.querySelector('.route-page.noo-page')).toBeInTheDocument()
    expect(container.querySelector('.noo-topbar-left .noo-tablist')).toBeInTheDocument()
    expect(container.querySelector('.noo-realm-strip .noo-realm-bar')).toBeInTheDocument()

    // 1. Pulse V3 view loads with Gauge, Commitment Radar, Pre-Flight Pack & Proposal stream
    const scores = await screen.findAllByText('88%')
    expect(scores.length).toBeGreaterThanOrEqual(1)
    expect(container.querySelector('.noo-scroll-panel')).toBeInTheDocument()
    expect(screen.getByText('会议沉淀：周例会专线口径')).toBeInTheDocument()
    expect(await screen.findByText(/OA 审批 · 外部云盘接口放行申请/)).toBeInTheDocument()
    expect((await screen.findAllByText(/双专线排期确认/)).length).toBeGreaterThanOrEqual(1)

    // Accept proposal
    fireEvent.click(screen.getByRole('button', { name: '写入识海' }))
    await waitFor(() => {
      expect(resolveSpy).toHaveBeenCalledWith('prop_1', 'accept', undefined)
    })

    // 1.1 Guardrail: verify refined Noosphere copy contains zero low-taste jargon
    const forbiddenJargon = [
      '承诺重力雷达',
      '夜间反刍',
      '灵魂胶囊',
      '赛博永生',
      '常驻军令',
      '自动反射弧',
      '知行偏差体检',
      '多智能体作战室',
      '会前 30 秒作战卡',
      '活体履约画像',
      '本尊拍板矩阵',
    ]
    for (const term of forbiddenJargon) {
      expect(container.textContent || '').not.toContain(term)
    }

    // Run Mirror reasoning & verify sensitive-realm guardrail warning + opt-in button
    const textarea = screen.getByPlaceholderText(/输入待决策事项、会议片段/)
    fireEvent.change(textarea, { target: { value: '可信空间要不要现在拉双专线？' } })
    fireEvent.click(screen.getByRole('button', { name: '按原则推演' }))
    expect(await screen.findByText(/优先守住管理端绝不外露/)).toBeInTheDocument()
    expect(screen.getByText(/受敏感域脱敏策略保护/)).toBeInTheDocument()
    fireEvent.click(screen.getByRole('button', { name: '仍用外部模型推演' }))
    await waitFor(() => {
      expect(mirrorSpy).toHaveBeenCalledWith(
        expect.objectContaining({ allow_external_llm: true }),
      )
    })

    // 1.4 Verify V4 Pulse Engines: Topic Analysis launch, Rule immediate run, & Focus Review
    expect(await screen.findByText('OA 审批红线预审')).toBeInTheDocument()
    expect(screen.getByText('聚焦度 82/100')).toBeInTheDocument()
    fireEvent.click(screen.getByRole('button', { name: '立即运行' }))
    await waitFor(() => {
      expect(runOrderSpy).toHaveBeenCalledWith('order_oa_redline_guard')
    })
    const warInput = screen.getByPlaceholderText(/输入复杂议题/)
    fireEvent.change(warInput, { target: { value: '评估可信数据空间专线延期兜底方案' } })
    fireEvent.click(screen.getByRole('button', { name: '发起研判' }))
    await waitFor(() => {
      expect(warRoomSpy).toHaveBeenCalledWith(
        expect.objectContaining({ objective: '评估可信数据空间专线延期兜底方案' }),
      )
    })

    // 1.5 Switch to Deliberation tab, run 3-seat deliberation & formally commit decision
    fireEvent.click(screen.getByRole('tab', { name: '推演' }))
    const councilInput = screen.getByPlaceholderText(/输入待决策事项、方案取舍/)
    fireEvent.change(councilInput, { target: { value: '可信空间试点是否允许先上线后补审计？' } })
    fireEvent.click(screen.getByRole('button', { name: '开始推演' }))
    expect(await screen.findByText('边界审查')).toBeInTheDocument()
    expect(screen.getByRole('heading', { name: '务实推进' })).toBeInTheDocument()
    expect(screen.getByText('风险挑战')).toBeInTheDocument()
    expect(councilSpy).toHaveBeenCalled()
    fireEvent.click(screen.getByRole('button', { name: /记录决策并设 14 天回访/ }))
    await waitFor(() => {
      expect(createDecisionSpy).toHaveBeenCalledWith(
        expect.objectContaining({ council_run_id: 'council_1', review_days: 14 }),
      )
    })
    // V4 Engine 5: Counterparty-Aware Ghostwriting
    fireEvent.click(screen.getByRole('tab', { name: '按对象拟稿' }))
    const gwIntentInput = screen.getByPlaceholderText(/例如：催滴普科技/)
    fireEvent.change(gwIntentInput, { target: { value: '同步双专线两套兜底方案' } })
    fireEvent.click(screen.getByRole('button', { name: '生成 3 版草稿' }))
    expect(await screen.findByText('直接精炼版')).toBeInTheDocument()
    expect(ghostwriteSpy).toHaveBeenCalled()

    // 2. Switch to Constellation (脉络) tab, verify Holographic Canvas, 3D/2D & Motion pause controls, Decision Review drawer, Commitments highlight, & 1-hop subgraph
    fireEvent.click(screen.getByRole('tab', { name: /脉络/ }))
    expect(container.querySelector('.noo-constellation-shell.is-atlas')).toBeInTheDocument()
    expect(container.querySelector('canvas.noo-cosmos-canvas')).toBeInTheDocument()
    const tiltBtn = screen.getByRole('button', { name: '全息 3D' })
    fireEvent.click(tiltBtn)
    expect(screen.getByRole('button', { name: '平面 2D' })).toBeInTheDocument()
    const pauseMotionBtn = screen.getByRole('button', { name: '暂停动效' })
    expect(pauseMotionBtn).not.toHaveAttribute('aria-pressed')
    fireEvent.click(pauseMotionBtn)
    expect(screen.getByRole('button', { name: '开启动效' })).toBeInTheDocument()
    expect((await screen.findAllByText('可信空间首期采用双专线物理隔离')).length).toBeGreaterThanOrEqual(1)
    fireEvent.click(screen.getByRole('button', { name: '保存回访结果' }))
    await waitFor(() => {
      expect(calibrateSpy).toHaveBeenCalledWith('dec_1', expect.objectContaining({ outcome: 'accurate' }))
    })
    const longOrgGroup = screen.getByRole('button', { name: '无锡数据集团有限公司（组织）' })
    expect(longOrgGroup.querySelector('.noo-star-label')).toBeInTheDocument()
    expect(longOrgGroup.querySelector('.noo-star-label-inner')).toBeNull()
    const starBtn = screen.getByRole('button', { name: '可信数据空间（项目）' })
    fireEvent.click(starBtn)
    expect(await screen.findByRole('complementary', { name: '可信数据空间 详细档案' })).toBeInTheDocument()
    expect(screen.getByText('集团级数据流通基础设施')).toBeInTheDocument()
    expect(screen.getByTestId('noo-dossier-linked-paths')).toBeInTheDocument()
    expect(screen.getByText('P:\\OneDrive\\可信数据空间')).toBeInTheDocument()
    expect(screen.getByTestId('noo-dossier-attributes')).toBeInTheDocument()
    expect(screen.getByText('承建厂商')).toBeInTheDocument()
    expect(screen.getByText('滴普科技')).toBeInTheDocument()
    // V4 Engine 4B + 6A: Collaboration Overview & Impact Simulation
    expect(await screen.findByText('协作概览')).toBeInTheDocument()
    expect(screen.getAllByText('88%').length).toBeGreaterThanOrEqual(1)
    fireEvent.click(screen.getByRole('button', { name: '影响推演' }))
    expect(await screen.findByRole('complementary', { name: '影响推演结果' })).toBeInTheDocument()
    expect(dominoSpy).toHaveBeenCalledWith(expect.objectContaining({ entity_id: 'ent_kexin' }))
    fireEvent.click(screen.getByRole('button', { name: '退出推演' }))
    // Focus 1-hop subgraph: unrelated longOrg node hides cleanly; switch back to 全域 restores it
    fireEvent.click(screen.getByRole('button', { name: '1跳子图' }))
    expect(screen.queryByRole('button', { name: '无锡数据集团有限公司（组织）' })).toBeNull()
    expect(screen.getByRole('button', { name: '于丹丽（人物）' })).toBeInTheDocument()
    fireEvent.click(screen.getByRole('button', { name: '全域' }))
    expect(screen.getByRole('button', { name: '无锡数据集团有限公司（组织）' })).toBeInTheDocument()

    // 3. Switch to Principles & Memories tab and capture a quick memory
    fireEvent.click(screen.getByRole('tab', { name: '准则' }))
    expect(screen.getAllByText('管理端绝不外露').length).toBeGreaterThanOrEqual(1)
    expect(screen.getByText('astrorder.noosphere.v1')).toBeInTheDocument()

    const quickInput = screen.getByPlaceholderText(/记下一条决策/)
    fireEvent.change(quickInput, { target: { value: '确定个人投资域先聚焦 stock 模拟盘复盘' } })
    fireEvent.click(screen.getByRole('button', { name: '记入时间轴' }))
    await waitFor(() => {
      expect(captureSpy).toHaveBeenCalledWith(
        expect.objectContaining({
          realm_id: 'realm_work',
          content: '确定个人投资域先聚焦 stock 模拟盘复盘',
        }),
      )
    })

    // 4. By default, workspace-noosphere-avatar is OFF: avatar controls are hidden and concierge is not polled
    expect(screen.queryByRole('button', { name: '识海化身' })).not.toBeInTheDocument()
    expect(screen.queryByText(/常驻化身/)).not.toBeInTheDocument()
    expect(screen.queryByRole('button', { name: /同步到化身/ })).not.toBeInTheDocument()

    // Opt-in enabling workspace-noosphere-avatar unlocks the Noosphere Avatar settings modal & Steward controls
    act(() => {
      usePluginSettingsStore.setState({
        enabledPlugins: { [WORKSPACE_NOOSPHERE_AVATAR_PLUGIN_ID]: true },
      })
    })
    const newSessionSpy = vi.spyOn(api, 'newConciergeSession').mockResolvedValue({
      ok: true,
      spoken_reply: '已为你重置识海化身会话',
      should_speak: false,
      state: {
        avatar_state: 'idle',
        bound_mode: true,
        settings: {
          skin: 'orb',
          voice_policy: 'remote_voice_only',
          tts_voice: 'male',
          tts_rate: 1.08,
          l1_auto_execute: true,
          l2_auto_draft: true,
          l3_always_confirm: true,
          route_remote_to_concierge: true,
          avatar_enabled: true,
          bound_project_key: 'proj-pm',
          bound_project_name: 'pm',
          bound_agent_id: 'local-codex',
        },
        active_jobs: [],
        recent_jobs: [],
        pending_decisions: [],
        briefings: [],
        counts: { active_jobs: 0, pending_decisions: 0, unread_briefings: 0 },
        meeting_silent: false,
        updated_at: '2026-12-07T12:01:00Z',
      },
    })
    fireEvent.click(await screen.findByRole('button', { name: '识海化身' }))
    expect(await screen.findByText(/识海化身设置/)).toBeInTheDocument()
    expect(await screen.findByText(/已就绪（含识海调用约定）/)).toBeInTheDocument()
    expect(screen.getByRole('button', { name: '查看 / 编辑 AGENTS.md' })).toBeInTheDocument()
    expect(screen.getByText(/桌面全屏语音球/)).toBeInTheDocument()
    expect(screen.getByRole('button', { name: '遥控器回声（推荐）' })).toBeInTheDocument()
    fireEvent.click(await screen.findByRole('button', { name: '开启新会话' }))
    await waitFor(() => {
      expect(newSessionSpy).toHaveBeenCalledTimes(1)
    })
    usePluginSettingsStore.getState().reset()
  })

  it('renders PreFlight cards with visual severity and primary actions matching AI recommendation semantics', async () => {
    vi.spyOn(api, 'getNoosphereOverview').mockResolvedValue(MOCK_OVERVIEW)
    vi.spyOn(api, 'getNoosphereLoops').mockResolvedValue({
      ok: true,
      realm_id: 'realm_work',
      owed_to_me: [],
      my_commitments: [],
      stalled_loops: [],
      counts: { owed_to_me: 0, my_commitments: 0, stalled_loops: 0, total: 0 },
      entity_alerts: {},
      generated_at: '2026-12-08T08:00:00Z',
    })
    vi.spyOn(api, 'getNoosphereBriefings').mockResolvedValue({ ok: true, total: 0, items: [] })
    vi.spyOn(api, 'getNoosphereDreamRuns').mockResolvedValue({ ok: true, total: 0, items: [] })
    vi.spyOn(api, 'getNoosphereCouncilRuns').mockResolvedValue({ ok: true, total: 0, items: [] })
    vi.spyOn(api, 'getNoosphereDecisions').mockResolvedValue({
      ok: true,
      realm_id: 'realm_work',
      items: [],
      due: [],
      stats: {
        total_decisions: 0,
        calibrated_count: 0,
        pending_due_count: 0,
        accurate_count: 0,
        partial_count: 0,
        regret_count: 0,
        accuracy_rate: 0,
        has_real_calibration: false,
        evolution: [],
      },
    })
    vi.spyOn(api, 'getNoosphereSchedule').mockResolvedValue({
      ok: true,
      schedule: {
        dream_hour: 3,
        dream_minute: 0,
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
      realm_id: 'realm_work',
      window_days: 14,
      alignment_score: 90,
      scanned_sessions: 0,
      scanned_meetings: 0,
      scanned_decisions: 0,
      scanned_loops: 0,
      attention_breakdown: [],
      gaps: [],
      wins: [],
      executive_summary: '',
      generated_at: '2026-12-08T08:00:00Z',
    })
    vi.spyOn(api, 'getNoosphereStyleDNA').mockResolvedValue({
      ok: true,
      style_dna: {
        realm_id: 'realm_work',
        owner_name: '测试用户',
        core_style: '结论先行',
        avg_sentence_chars: 20,
        signature_phrases: [],
        forbidden_cliches: [],
        sampled_utterances: 0,
        sampled_decisions: 0,
        audience_profiles: [],
        updated_at: '2026-12-08T08:00:00Z',
      },
    })
    vi.spyOn(api, 'getNoospherePreFlight').mockResolvedValue({
      ok: true,
      total: 3,
      items: [
        {
          id: 'pfp_approve',
          realm_id: 'realm_work',
          source: 'oa_sentinel',
          autonomy_level: 'L3',
          status: 'pending',
          title: 'OA 审批 · 差旅平台合规漏扫申请',
          summary: '其他部门申请对其系统执行例行漏洞扫描',
          triggered_redlines: [],
          matched_principles: ['非主责常规流程随行放行'],
          scope_relevance: 'out_of_scope',
          evaluation_mode: 'llm',
          evaluation_model: 'local-safe-model',
          confidence: 0.92,
          recommendation: '非本尊主责常规合规申请，可轻量放行',
          recommended_action: 'approve',
          created_at: '2026-12-08T09:00:00Z',
        },
        {
          id: 'pfp_local_review',
          realm_id: 'realm_work',
          source: 'oa_sentinel',
          autonomy_level: 'L3',
          status: 'pending',
          title: 'OA 审批 · 常规测试环境权限变更',
          summary: '本地离线兜底测试卡片',
          triggered_redlines: [],
          matched_principles: [],
          evaluation_mode: 'local',
          security_blocked_external: true,
          recommendation: '本地模式不做自动拦截判定，请本尊结合上下文确认或转入推演',
          recommended_action: 'review',
          created_at: '2026-12-08T09:01:00Z',
        },
        {
          id: 'pfp_danger_reject',
          realm_id: 'realm_work',
          source: 'oa_sentinel',
          autonomy_level: 'L3',
          status: 'pending',
          title: 'OA 审批 · 敏感明细直传公网盘',
          summary: '申请跳过脱敏外发核心明细',
          triggered_redlines: ['核心数据严禁外发'],
          scope_relevance: 'owned',
          evaluation_mode: 'llm',
          confidence: 0.95,
          recommendation: '高置信度违背核心红线，建议退回',
          recommended_action: 'reject',
          draft_reason: '请改走内网隔离脱敏方案',
          created_at: '2026-12-08T09:02:00Z',
        },
      ],
    })
    const reevalSpy = vi.spyOn(api, 'reevaluateNoospherePreFlight').mockResolvedValue({
      ok: true,
      pack: {
        id: 'pfp_local_review',
        realm_id: 'realm_work',
        source: 'oa_sentinel',
        autonomy_level: 'L3',
        status: 'pending',
        title: 'OA 审批 · 常规测试环境权限变更',
        summary: '本地离线兜底测试卡片',
        evaluation_mode: 'llm',
        recommendation: '已完成重新预审',
        recommended_action: 'approve',
        created_at: '2026-12-08T09:01:00Z',
      },
    })

    const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } })
    const { container } = render(
      <QueryClientProvider client={qc}>
        <MemoryRouter initialEntries={['/noosphere']}>
          <MantineProvider>
            <NoospherePage />
          </MantineProvider>
        </MemoryRouter>
      </QueryClientProvider>,
    )
    expect(await screen.findByText('OA 审批 · 差旅平台合规漏扫申请')).toBeInTheDocument()

    // Only the genuine redline-violation card gets .is-danger and the red "一键退回并附理由" button
    expect(container.querySelectorAll('.noo-preflight-item.is-danger')).toHaveLength(1)
    expect(container.querySelectorAll('.noo-preflight-item.is-approve')).toHaveLength(1)
    expect(container.querySelectorAll('.noo-preflight-item.is-review')).toHaveLength(1)
    expect(screen.getAllByRole('button', { name: '一键退回并附理由' })).toHaveLength(1)

    // Out-of-scope compliant approve card displays calm pill, reference principle, and lightweight approve CTA
    expect(screen.getByText('非主责 · 建议放行')).toBeInTheDocument()
    expect(screen.getByText('参考准则：非主责常规流程随行放行')).toBeInTheDocument()
    expect(screen.getByRole('button', { name: '轻量放行' })).toBeInTheDocument()

    // Local fallback card displays calm neutral state and supports one-click re-evaluate
    expect(screen.getByText('本地待确认')).toBeInTheDocument()
    fireEvent.click(screen.getByRole('button', { name: '重新预审 OA 审批 · 常规测试环境权限变更' }))
    await waitFor(() => {
      expect(reevalSpy).toHaveBeenCalledWith('pfp_local_review')
    })
  })
})
