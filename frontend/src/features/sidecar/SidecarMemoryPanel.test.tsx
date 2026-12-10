import { MantineProvider } from '@mantine/core'
import { cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react'
import { afterEach, describe, expect, it, vi } from 'vitest'
import { api, type NoosphereKnowledgeItem, type NoosphereOverviewResponse } from '../../api/client'
import type { Session } from '../../domain/types'
import { SidecarMemoryPanel } from './SidecarMemoryPanel'

const sampleSession: Session = {
  id: 'sess-1',
  agent_id: 'codex-1',
  title: 'Astrorder Build',
  project_name: 'astrorder',
  workspace: '/home/luwei/workspace/glwlg/astrorder',
  status: 'idle',
  updated_at: '2026-12-10T00:00:00Z',
}

const sampleKnowledge: NoosphereKnowledgeItem = {
  id: 'know_wails_1',
  realm_id: 'realm_work',
  project_key: 'astrorder',
  topic_key: 'wails-packaged-release',
  kind: 'project_rule',
  title: '正式打包版发布门禁',
  l0_summary: '必须构建 packaged=true 并通过 5 项本地发布门禁校验',
  l1_overview: '- 使用 deploy-local.mjs\n- 校验 verify-local-release.mjs',
  body: '## 发布规范\n\n运行 `node scripts/deploy-local.mjs --frontend --app` 后执行 5 项门禁。',
  tags: ['release', 'wails'],
  status: 'active',
  verified_at: '2026-12-10T01:00:00Z',
  created_at: '2026-12-09T01:00:00Z',
  updated_at: '2026-12-10T01:00:00Z',
}

const sampleOverview = {
  ok: true,
  active_realm_id: '',
  identity: { owner_name: '本尊', created_at: '2026-12-01T00:00:00Z', updated_at: '2026-12-01T00:00:00Z' },
  meta: { total_confirmed: 1, total_dismissed: 0 },
  realms: [
    {
      id: 'realm_work',
      slug: 'work',
      name: '工作',
      accent: 'cobalt',
      isolation: 'strict',
      project_names: ['astrorder'],
      auto_inject_capsule: true,
      auto_assimilate: true,
      sort_order: 1,
      created_at: '2026-12-01T00:00:00Z',
      updated_at: '2026-12-01T00:00:00Z',
    },
  ],
  entities: [
    {
      id: 'ent_astr_1',
      realm_id: 'realm_work',
      kind: 'project',
      name: '星序 Astrorder',
      summary: '多 Agent 编排工作台',
      importance: 5,
      linked_project: 'astrorder',
      created_at: '2026-12-01T00:00:00Z',
      updated_at: '2026-12-10T00:00:00Z',
    },
  ],
  relations: [],
  memories: [
    {
      id: 'mem_1',
      realm_id: 'realm_work',
      kind: 'decision',
      title: '统一识海退役 OpenViking',
      content: '识海作为星序唯一记忆中枢，普通会话按需召回零自动注入。',
      impact: 'high',
      status: 'active',
      occurred_at: '2026-12-10T00:00:00Z',
      created_at: '2026-12-10T00:00:00Z',
      updated_at: '2026-12-10T00:00:00Z',
    },
  ],
  principles: [
    {
      id: 'pri_1',
      realm_id: 'realm_work',
      category: 'redline',
      title: '脱敏网关双轨路由',
      statement: '敏感工作代码严禁走未脱敏外部通道',
      confidence: 0.95,
      evidence_count: 3,
      active: true,
      created_at: '2026-12-01T00:00:00Z',
      updated_at: '2026-12-10T00:00:00Z',
    },
  ],
  proposals: [],
  live_sessions: [],
  live_todos: [],
  stats: {
    realm_count: 1,
    entity_count: 1,
    relation_count: 0,
    memory_count: 1,
    principle_count: 1,
    pending_proposals: 0,
    live_session_count: 0,
    open_todo_count: 0,
    sync_score: 90,
  },
  generated_at: '2026-12-10T00:00:00Z',
} as NoosphereOverviewResponse

afterEach(() => {
  cleanup()
  vi.restoreAllMocks()
})

describe('SidecarMemoryPanel (Noosphere Recall & L2 Knowledge)', () => {
  it('lists project-scoped L2 knowledge, supports hybrid recall, detail drawer actions, and creating knowledge', async () => {
    const listSpy = vi.spyOn(api, 'listNoosphereKnowledge').mockResolvedValue({
      ok: true,
      items: [sampleKnowledge],
      total: 1,
    })
    vi.spyOn(api, 'getNoosphereOverview').mockResolvedValue(sampleOverview)
    const getSpy = vi.spyOn(api, 'getNoosphereKnowledge').mockResolvedValue({
      ok: true,
      item: sampleKnowledge,
    })
    const statusSpy = vi.spyOn(api, 'setNoosphereKnowledgeStatus').mockImplementation(async (_id, payload) => ({
      ok: true,
      item: {
        ...sampleKnowledge,
        status: payload.status || sampleKnowledge.status,
        verified_at: payload.verify ? '2026-12-10T02:00:00Z' : sampleKnowledge.verified_at,
      },
    }))
    const recallSpy = vi.spyOn(api, 'noosphereRecall').mockResolvedValue({
      ok: true,
      query: '发布门禁',
      realm_id: 'realm_work',
      project_key: 'astrorder',
      mode: 'hybrid',
      embedding_model: 'group/eb',
      hits: [
        {
          id: sampleKnowledge.id,
          item_type: 'knowledge',
          layer: 'l2',
          kind: 'project_rule',
          realm_id: 'realm_work',
          project_key: 'astrorder',
          topic_key: 'wails-packaged-release',
          title: sampleKnowledge.title,
          l0_summary: sampleKnowledge.l0_summary,
          status: 'active',
          verified_at: sampleKnowledge.verified_at,
          updated_at: sampleKnowledge.updated_at,
          score: 0.91,
          match_reasons: ['vector', 'fts5'],
        },
      ],
    })
    const upsertSpy = vi.spyOn(api, 'upsertNoosphereKnowledge').mockResolvedValue({
      ok: true,
      item: {
        ...sampleKnowledge,
        id: 'know_new_2',
        title: 'SQLite FTS5 中文分词',
        l0_summary: '使用混合 2-gram + ASCII 词元写入 search_tokens',
      },
    })

    render(
      <MantineProvider>
        <SidecarMemoryPanel session={sampleSession} />
      </MantineProvider>,
    )

    // Auto-scoped to active session project_name
    await waitFor(() => {
      expect(listSpy).toHaveBeenCalledWith(
        expect.objectContaining({ project_key: 'astrorder', status: 'active' }),
      )
    })
    expect(await screen.findByText('正式打包版发布门禁')).toBeInTheDocument()
    expect(screen.getByText('必须构建 packaged=true 并通过 5 项本地发布门禁校验')).toBeInTheDocument()

    // Execute hybrid semantic recall
    const searchInput = screen.getByLabelText('语义召回识海知识与记忆')
    fireEvent.change(searchInput, { target: { value: '发布门禁' } })
    fireEvent.click(screen.getByRole('button', { name: '执行语义召回' }))

    await waitFor(() => {
      expect(recallSpy).toHaveBeenCalledWith(
        expect.objectContaining({
          query: '发布门禁',
          project_key: 'astrorder',
          workspace: sampleSession.workspace,
          layer: 'all',
          detail: 'l0',
          include_stale: false,
        }),
      )
    })
    expect(await screen.findByText(/召回命中 \(1\)/)).toBeInTheDocument()
    expect(screen.getByText(/hybrid · group\/eb/)).toBeInTheDocument()

    // Click recall hit -> opens Drawer, loads full L2 body, verifies and toggles stale
    fireEvent.click(screen.getByText('正式打包版发布门禁'))
    await waitFor(() => {
      expect(getSpy).toHaveBeenCalledWith('know_wails_1')
    })
    expect(await screen.findByRole('button', { name: '核验刷新' })).toBeInTheDocument()
    fireEvent.click(screen.getByRole('button', { name: '核验刷新' }))
    await waitFor(() => {
      expect(statusSpy).toHaveBeenCalledWith('know_wails_1', { verify: true })
    })

    fireEvent.click(screen.getByRole('button', { name: '标为过期' }))
    await waitFor(() => {
      expect(statusSpy).toHaveBeenCalledWith('know_wails_1', { status: 'stale' })
    })

    // Close drawer and create new L2 knowledge entry
    fireEvent.click(screen.getByRole('button', { name: '记录经验' }))
    fireEvent.change(await screen.findByLabelText(/经验标题/), { target: { value: 'SQLite FTS5 中文分词' } })
    fireEvent.change(screen.getByLabelText(/一句话摘要/), {
      target: { value: '使用混合 2-gram + ASCII 词元写入 search_tokens' },
    })
    fireEvent.change(screen.getByLabelText(/详细正文/), {
      target: { value: '在 modernc.org/sqlite 中采用 unicode61 + 预分词写入 search_tokens。' },
    })
    fireEvent.click(screen.getByRole('button', { name: '保存到识海经验库' }))

    await waitFor(() => {
      expect(upsertSpy).toHaveBeenCalledWith(
        expect.objectContaining({
          title: 'SQLite FTS5 中文分词',
          project_key: 'astrorder',
          kind: 'experience',
        }),
      )
    })
  })

  it('switches browse list cleanly between 全部 / L1 认知 / L2 经验', async () => {
    vi.spyOn(api, 'listNoosphereKnowledge').mockResolvedValue({
      ok: true,
      items: [sampleKnowledge],
      total: 1,
    })
    vi.spyOn(api, 'getNoosphereOverview').mockResolvedValue(sampleOverview)

    render(
      <MantineProvider>
        <SidecarMemoryPanel session={sampleSession} />
      </MantineProvider>,
    )

    // Default "全部" shows both L1 and L2
    expect(await screen.findByText('正式打包版发布门禁')).toBeInTheDocument()
    expect(await screen.findByText('脱敏网关双轨路由')).toBeInTheDocument()

    // Click "L1 认知" -> L2 disappears, L1 stays visible and clickable
    fireEvent.click(screen.getByText('L1 认知'))
    await waitFor(() => {
      expect(screen.queryByText('正式打包版发布门禁')).toBeNull()
    })
    expect(screen.getByText('脱敏网关双轨路由')).toBeInTheDocument()
    expect(screen.getByText('统一识海退役 OpenViking')).toBeInTheDocument()
    expect(screen.getByText('星序 Astrorder')).toBeInTheDocument()

    // Click an L1 principle -> opens Drawer with statement
    fireEvent.click(screen.getByText('脱敏网关双轨路由'))
    expect(await screen.findByText('L1 认知层')).toBeInTheDocument()
    expect(screen.getAllByText('敏感工作代码严禁走未脱敏外部通道').length).toBeGreaterThan(0)

    // Click "L2 经验" -> L1 disappears, L2 reappears
    fireEvent.click(screen.getByText('L2 经验'))
    await waitFor(() => {
      expect(screen.queryByText('统一识海退役 OpenViking')).toBeNull()
    })
    expect(await screen.findByText('正式打包版发布门禁')).toBeInTheDocument()
  })
})
