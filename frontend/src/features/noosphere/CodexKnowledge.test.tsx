import { MantineProvider } from '@mantine/core'
import { cleanup, fireEvent, render, screen } from '@testing-library/react'
import { afterEach, describe, expect, it, vi } from 'vitest'
import type {
  NoosphereEmbeddingStatus,
  NoosphereKnowledgeItem,
  NoosphereOverviewResponse,
} from '../../api/client'
import { CodexChronicleSpace } from './CodexChronicleSpace'

const OVERVIEW: NoosphereOverviewResponse = {
  ok: true,
  active_realm_id: 'realm_work',
  identity: {
    owner_name: '林远',
    tagline: '架构负责人',
    core_values: ['务实推进'],
    created_at: '2026-12-01T00:00:00Z',
    updated_at: '2026-12-10T00:00:00Z',
  },
  meta: { total_confirmed: 1, total_dismissed: 0 },
  realms: [
    {
      id: 'realm_work',
      slug: 'work',
      name: '工作',
      subtitle: '研发与架构',
      accent: 'cobalt',
      isolation: 'strict',
      auto_inject_capsule: true,
      auto_assimilate: true,
      sort_order: 1,
      created_at: '2026-12-01T00:00:00Z',
      updated_at: '2026-12-10T00:00:00Z',
    },
  ],
  entities: [],
  relations: [],
  memories: [],
  principles: [],
  proposals: [],
  live_sessions: [],
  live_todos: [],
  vault_checksum: '1234567890abcdef',
  stats: {
    realm_count: 1,
    entity_count: 0,
    relation_count: 0,
    memory_count: 0,
    principle_count: 0,
    pending_proposals: 0,
    live_session_count: 0,
    open_todo_count: 0,
    sync_score: 70,
    realm_vitality: { realm_work: 70 },
  },
  generated_at: '2026-12-10T00:00:00Z',
}

const KNOWLEDGE_ITEMS: NoosphereKnowledgeItem[] = [
  {
    id: 'know_1',
    realm_id: 'realm_work',
    project_key: 'astrorder',
    topic_key: 'embedding-fallback',
    kind: 'pattern',
    title: '向量通道脱敏降级策略',
    l0_summary: '未勾选脱敏通道的外部供应商在敏感域自动降级为 FTS5+图谱检索',
    body: '确保工作域数据不外发到非脱敏外部接口。',
    tags: ['security', 'embedding'],
    status: 'active',
    verified_at: '2026-12-10T01:00:00Z',
    created_at: '2026-12-08T01:00:00Z',
    updated_at: '2026-12-10T01:00:00Z',
  },
]

const EMBED_STATUS: NoosphereEmbeddingStatus = {
  ok: true,
  configured: true,
  provider_name: 'Magpie 网关',
  model: 'group/eb',
  dims: 1024,
  indexed_total: 42,
  expected_total: 45,
  reindexing: false,
}

afterEach(() => {
  cleanup()
  vi.restoreAllMocks()
})

describe('CodexChronicleSpace L2 Knowledge & Embedding Index status', () => {
  it('renders embedding status bar, triggers reindex, and supports L2 knowledge create/verify/stale/delete', () => {
    const saveSpy = vi.fn()
    const verifySpy = vi.fn()
    const toggleStatusSpy = vi.fn()
    const deleteSpy = vi.fn()
    const reindexSpy = vi.fn()

    render(
      <MantineProvider>
        <CodexChronicleSpace
          overview={OVERVIEW}
          onEditIdentity={vi.fn()}
          onPreviewCapsule={vi.fn()}
          onAddPrinciple={vi.fn()}
          onDeletePrinciple={vi.fn()}
          onQuickCapture={vi.fn()}
          onDeleteMemory={vi.fn()}
          onExportVaultJSON={vi.fn()}
          onExportBiographyMD={vi.fn()}
          onImportVaultFile={vi.fn()}
          onCopyChecksum={vi.fn()}
          knowledgeItems={KNOWLEDGE_ITEMS}
          onSaveKnowledge={saveSpy}
          onVerifyKnowledge={verifySpy}
          onToggleKnowledgeStatus={toggleStatusSpy}
          onDeleteKnowledge={deleteSpy}
          embeddingStatus={EMBED_STATUS}
          onReindexEmbeddings={reindexSpy}
        />
      </MantineProvider>,
    )

    // Embedding status bar & reindex button
    const embedBar = screen.getByTestId('noosphere-embedding-status-bar')
    expect(embedBar.textContent).toContain('group/eb')
    expect(embedBar.textContent).toContain('42/45')
    fireEvent.click(screen.getByRole('button', { name: '重建索引' }))
    expect(reindexSpy).toHaveBeenCalledTimes(1)

    // L2 knowledge item interactions
    expect(screen.getByText('向量通道脱敏降级策略')).toBeInTheDocument()
    fireEvent.click(screen.getByRole('button', { name: '核验' }))
    expect(verifySpy).toHaveBeenCalledWith(expect.objectContaining({ id: 'know_1' }))

    fireEvent.click(screen.getByRole('button', { name: '标过期' }))
    expect(toggleStatusSpy).toHaveBeenCalledWith(expect.objectContaining({ id: 'know_1' }), 'stale')

    fireEvent.click(screen.getByRole('button', { name: '删除经验' }))
    fireEvent.click(screen.getByRole('button', { name: '确认删' }))
    expect(deleteSpy).toHaveBeenCalledWith('know_1')

    // Create new L2 knowledge entry
    fireEvent.click(screen.getByRole('button', { name: '新增经验' }))
    fireEvent.change(screen.getByLabelText('经验标题'), { target: { value: 'Go WAL 校验规范' } })
    fireEvent.change(screen.getByLabelText('一句话摘要 (L0)'), { target: { value: '使用只读校验避免锁争用' } })
    fireEvent.change(screen.getByLabelText('详细正文 (Markdown)'), { target: { value: '详细说明 WAL 校验步骤。' } })
    fireEvent.click(screen.getByRole('button', { name: '保存经验' }))

    expect(saveSpy).toHaveBeenCalledWith(
      expect.objectContaining({
        title: 'Go WAL 校验规范',
        l0_summary: '使用只读校验避免锁争用',
        body: '详细说明 WAL 校验步骤。',
        realm_id: 'realm_work',
      }),
    )
  })
})
