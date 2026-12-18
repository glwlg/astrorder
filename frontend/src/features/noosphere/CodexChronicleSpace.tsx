import {
  IconArchive,
  IconArchiveOff,
  IconBook,
  IconBook2,
  IconCalendar,
  IconCheck,
  IconChevronDown,
  IconChevronUp,
  IconClockCheck,
  IconCopy,
  IconCpu,
  IconDownload,
  IconEdit,
  IconFileText,
  IconPin,
  IconPinnedOff,
  IconPlus,
  IconRefresh,
  IconSend,
  IconShieldCheck,
  IconSparkles,
  IconTrash,
  IconUpload,
} from '@tabler/icons-react'
import { lazy, Suspense, useEffect, useMemo, useRef, useState } from 'react'
import { SkeuoIcon } from '../../components/SkeuoIcon'

const LazyMarkdownContent = lazy(() =>
  import('../../components/MarkdownContent').then((m) => ({ default: m.MarkdownContent })),
)
import type {
  NoosphereCaptureRequest,
  NoosphereEmbeddingStatus,
  NoosphereIdentity,
  NoosphereKnowledgeItem,
  NoosphereKnowledgeKind,
  NoosphereKnowledgeUpsertRequest,
  NoosphereMemory,
  NoosphereOverviewResponse,
  NoospherePrinciple,
  NoosphereRealm,
} from '../../api/client'
import {
  memoryKindLabel,
  provenanceLabel,
  realmAccentColor,
} from './constellationLayout'
import {
  getFirstWritableRealmId,
  getRealmBlueprint,
  principleCategoryLabel,
  resolveRealmKindFromOverview,
} from './realmBlueprint'

export type CodexViewMode = 'all' | 'core' | 'knowledge'

interface CodexChronicleSpaceProps {
  overview: NoosphereOverviewResponse
  focusedMemoryId?: string | null
  focusedPrincipleId?: string | null
  initialCodexView?: CodexViewMode
  onCodexViewChange?: (view: CodexViewMode) => void
  onEditIdentity: () => void
  onPreviewCapsule: () => void
  onAddPrinciple: (payload: {
    id?: string
    realm_id: string
    category: string
    title: string
    statement: string
    rationale?: string
    confidence?: number
    active?: boolean
  }) => void
  onTogglePrincipleActive?: (principle: NoospherePrinciple, active: boolean) => void
  onDeletePrinciple: (id: string) => void
  onQuickCapture: (content: string, kind: string, realmId?: string) => void
  onUpdateMemory?: (payload: NoosphereCaptureRequest & { id: string }) => void
  onDeleteMemory: (id: string) => void
  onSaveRealm?: (payload: Partial<NoosphereRealm> & { name: string }) => void
  onOpenNewRealm?: () => void
  onOpenRealmAgents?: (realmId: string) => void
  onExportVaultJSON: () => void
  onExportBiographyMD: () => void
  onImportVaultFile: (file: File) => void
  onCopyChecksum: (checksum: string) => void
  knowledgeItems?: NoosphereKnowledgeItem[]
  knowledgeLoading?: boolean
  onSaveKnowledge?: (payload: NoosphereKnowledgeUpsertRequest) => void
  onVerifyKnowledge?: (item: NoosphereKnowledgeItem) => void
  onToggleKnowledgeStatus?: (item: NoosphereKnowledgeItem, nextStatus: 'active' | 'stale') => void
  onDeleteKnowledge?: (id: string) => void
  embeddingStatus?: NoosphereEmbeddingStatus | null
  reindexingEmbeddings?: boolean
  onReindexEmbeddings?: () => void
}

const PRINCIPLE_CATEGORY_KEYS = ['all', 'redline', 'heuristic', 'boundary', 'voice', 'value'] as const
const MEMORY_KIND_KEYS = ['all', 'decision', 'insight', 'event', 'milestone', 'commitment', 'preference', 'note'] as const
const KNOWLEDGE_KIND_KEYS = ['all', 'experience', 'pattern', 'guide', 'project_rule', 'reference'] as const

const KNOWLEDGE_KIND_META: Record<string, { label: string; color: string }> = {
  experience: { label: '排障经验', color: 'var(--noo-orange)' },
  pattern: { label: '复用模式', color: 'var(--noo-cobalt)' },
  guide: { label: '操作指南', color: 'var(--noo-teal)' },
  project_rule: { label: '项目规范', color: '#6366f1' },
  reference: { label: '技术参考', color: 'var(--noo-ink-muted)' },
}

function formatShortDate(raw?: string): string {
  if (!raw) return '未核验'
  const clean = raw.trim()
  return clean.length >= 10 ? clean.slice(0, 10) : clean
}

function SemiConfidenceDial({ value, color }: { value: number; color: string }) {
  const pct = Math.max(0, Math.min(100, Math.round(value * 100)))
  const r = 22
  const cx = 28
  const cy = 28
  const circ = Math.PI * r
  const offset = circ * (1 - pct / 100)
  return (
    <svg className="noo-semi-dial" viewBox="0 0 56 34" aria-label={`置信度 ${pct}%`}>
      <path
        d={`M ${cx - r} ${cy} A ${r} ${r} 0 0 1 ${cx + r} ${cy}`}
        fill="none"
        stroke="var(--noo-hairline)"
        strokeWidth="3.5"
        strokeLinecap="round"
      />
      <path
        d={`M ${cx - r} ${cy} A ${r} ${r} 0 0 1 ${cx + r} ${cy}`}
        fill="none"
        stroke={color}
        strokeWidth="3.5"
        strokeLinecap="round"
        strokeDasharray={circ}
        strokeDashoffset={offset}
      />
      <text
        x={cx}
        y={cy + 2}
        textAnchor="middle"
        fontSize="10.5"
        fontWeight="700"
        fill="var(--noo-ink)"
      >
        {pct}%
      </text>
    </svg>
  )
}

export function CodexChronicleSpace({
  overview,
  focusedMemoryId = null,
  focusedPrincipleId = null,
  initialCodexView = 'all',
  onCodexViewChange,
  onEditIdentity,
  onPreviewCapsule,
  onAddPrinciple,
  onTogglePrincipleActive,
  onDeletePrinciple,
  onQuickCapture,
  onUpdateMemory,
  onDeleteMemory,
  onSaveRealm,
  onOpenNewRealm,
  onOpenRealmAgents,
  onExportVaultJSON,
  onExportBiographyMD,
  onImportVaultFile,
  onCopyChecksum,
  knowledgeItems = [],
  knowledgeLoading = false,
  onSaveKnowledge,
  onVerifyKnowledge,
  onToggleKnowledgeStatus,
  onDeleteKnowledge,
  embeddingStatus = null,
  reindexingEmbeddings = false,
  onReindexEmbeddings,
}: CodexChronicleSpaceProps) {
  const realmKind = useMemo(() => resolveRealmKindFromOverview(overview), [overview])
  const activeRealm = useMemo(
    () => (overview.active_realm_id ? overview.realms.find((r) => r.id === overview.active_realm_id) || null : null),
    [overview.active_realm_id, overview.realms],
  )
  const blueprint = useMemo(
    () => getRealmBlueprint(realmKind, activeRealm?.name),
    [activeRealm?.name, realmKind],
  )
  const activeRealms = useMemo(() => overview.realms.filter((r) => !r.archived), [overview.realms])
  const defaultWriteRealmId = useMemo(
    () => getFirstWritableRealmId(overview.realms, overview.active_realm_id),
    [overview.active_realm_id, overview.realms],
  )
  const realmById = useMemo(() => new Map(overview.realms.map((r) => [r.id, r])), [overview.realms])

  // Principles search/filter & form state
  const [prSearch, setPrSearch] = useState('')
  const [prCatFilter, setPrCatFilter] = useState<string>('all')
  const [showPrincipleForm, setShowPrincipleForm] = useState(false)
  const [editingPrinciple, setEditingPrinciple] = useState<NoospherePrinciple | null>(null)
  const [prCat, setPrCat] = useState('redline')
  const [prScope, setPrScope] = useState<string>(defaultWriteRealmId)
  const [prTitle, setPrTitle] = useState('')
  const [prStatement, setPrStatement] = useState('')
  const [prRationale, setPrRationale] = useState('')
  const [confirmDeletePrincipleId, setConfirmDeletePrincipleId] = useState<string | null>(null)

  // Memories search/filter, quick capture & inline edit state
  const [captureText, setCaptureText] = useState('')
  const [captureKind, setCaptureKind] = useState('decision')
  const [captureRealmId, setCaptureRealmId] = useState(defaultWriteRealmId)
  const [memSearch, setMemSearch] = useState('')
  const [memKindFilter, setMemKindFilter] = useState<string>('all')
  const [showSuperseded, setShowSuperseded] = useState(false)
  const [editingMemoryId, setEditingMemoryId] = useState<string | null>(null)
  const [editMemTitle, setEditMemTitle] = useState('')
  const [editMemContent, setEditMemContent] = useState('')
  const [editMemKind, setEditMemKind] = useState('note')
  const [editMemDate, setEditMemDate] = useState('')
  const [editMemTimeBlocking, setEditMemTimeBlocking] = useState(false)
  const [confirmDeleteMemoryId, setConfirmDeleteMemoryId] = useState<string | null>(null)

  // Realm inline editor state
  const [editingRealmId, setEditingRealmId] = useState<string | null>(null)
  const [rmName, setRmName] = useState('')
  const [rmSubtitle, setRmSubtitle] = useState('')
  const [rmAccent, setRmAccent] = useState('cobalt')
  const [rmDesc, setRmDesc] = useState('')

  // Sub-view switcher & L2 Knowledge library state
  const [codexView, setCodexView] = useState<CodexViewMode>(initialCodexView)
  useEffect(() => {
    setCodexView(initialCodexView)
  }, [initialCodexView])
  const selectCodexView = (next: CodexViewMode) => {
    setCodexView(next)
    onCodexViewChange?.(next)
  }
  const [knSearch, setKnSearch] = useState('')
  const [knKindFilter, setKnKindFilter] = useState<string>('all')
  const [knProjectFilter, setKnProjectFilter] = useState<string>('all')
  const [showStaleKnowledge, setShowStaleKnowledge] = useState(false)
  const [expandedKnowledgeId, setExpandedKnowledgeId] = useState<string | null>(null)
  const [showKnowledgeForm, setShowKnowledgeForm] = useState(false)
  const [editingKnowledge, setEditingKnowledge] = useState<NoosphereKnowledgeItem | null>(null)
  const [knKind, setKnKind] = useState<NoosphereKnowledgeKind>('experience')
  const [knRealmId, setKnRealmId] = useState<string>(defaultWriteRealmId)
  const [knProjectKey, setKnProjectKey] = useState('')
  const [knTopicKey, setKnTopicKey] = useState('')
  const [knTitle, setKnTitle] = useState('')
  const [knSummary, setKnSummary] = useState('')
  const [knOverview, setKnOverview] = useState('')
  const [knBody, setKnBody] = useState('')
  const [knTags, setKnTags] = useState('')
  const [confirmDeleteKnowledgeId, setConfirmDeleteKnowledgeId] = useState<string | null>(null)

  const fileInputRef = useRef<HTMLInputElement | null>(null)
  const principleRowRefs = useRef<Record<string, HTMLDivElement | null>>({})
  const memoryRowRefs = useRef<Record<string, HTMLElement | null>>({})

  useEffect(() => {
    setCaptureRealmId(defaultWriteRealmId)
    setPrScope(defaultWriteRealmId)
    setKnRealmId(overview.active_realm_id || defaultWriteRealmId)
    setConfirmDeletePrincipleId(null)
    setConfirmDeleteMemoryId(null)
    setConfirmDeleteKnowledgeId(null)
    setEditingMemoryId(null)
  }, [defaultWriteRealmId, overview.active_realm_id])

  // Deep-link focus for principle
  useEffect(() => {
    if (!focusedPrincipleId) return
    setPrSearch('')
    setPrCatFilter('all')
    const el = principleRowRefs.current[focusedPrincipleId]
    el?.scrollIntoView?.({ behavior: 'smooth', block: 'center' })
  }, [focusedPrincipleId, overview.principles])

  // Deep-link focus for memory
  useEffect(() => {
    if (!focusedMemoryId) return
    setMemSearch('')
    setMemKindFilter('all')
    const hit = overview.memories.find((m) => m.id === focusedMemoryId)
    if (hit?.status === 'superseded') setShowSuperseded(true)
    const el = memoryRowRefs.current[focusedMemoryId]
    el?.scrollIntoView?.({ behavior: 'smooth', block: 'center' })
  }, [focusedMemoryId, overview.memories])

  const identity: NoosphereIdentity = overview.identity

  const filteredPrinciples = useMemo(() => {
    const q = prSearch.trim().toLowerCase()
    return overview.principles.filter((p) => {
      if (prCatFilter !== 'all' && p.category !== prCatFilter) return false
      if (q) {
        const hay = `${p.title} ${p.statement} ${p.rationale || ''}`.toLowerCase()
        if (!hay.includes(q)) return false
      }
      return true
    })
  }, [overview.principles, prCatFilter, prSearch])

  const supersededCount = useMemo(
    () => overview.memories.filter((m) => m.status === 'superseded').length,
    [overview.memories],
  )

  const groupedMemories = useMemo(() => {
    const q = memSearch.trim().toLowerCase()
    const groups: Array<{ month: string; items: NoosphereMemory[] }> = []
    const byMonth = new Map<string, NoosphereMemory[]>()
    for (const m of overview.memories) {
      if (!showSuperseded && m.status === 'superseded') continue
      if (memKindFilter !== 'all' && m.kind !== memKindFilter) continue
      if (q) {
        const hay = `${m.title} ${m.content} ${(m.tags || []).join(' ')}`.toLowerCase()
        if (!hay.includes(q)) continue
      }
      const raw = m.occurred_at || m.created_at || ''
      const ym = raw.length >= 7 ? `${raw.slice(0, 4)} · ${Number(raw.slice(5, 7))}月` : '时间未标'
      const list = byMonth.get(ym) || []
      list.push(m)
      byMonth.set(ym, list)
    }
    for (const [month, items] of byMonth.entries()) {
      const sorted = [...items].sort((a, b) => Number(Boolean(b.pinned)) - Number(Boolean(a.pinned)))
      groups.push({ month, items: sorted })
    }
    return groups
  }, [memKindFilter, memSearch, overview.memories, showSuperseded])

  const openNewPrinciple = () => {
    setEditingPrinciple(null)
    setPrCat('redline')
    setPrScope(defaultWriteRealmId)
    setPrTitle('')
    setPrStatement('')
    setPrRationale('')
    setShowPrincipleForm(true)
  }

  const openEditPrinciple = (p: NoospherePrinciple) => {
    setEditingPrinciple(p)
    setPrCat(p.category)
    setPrScope(p.realm_id || 'universal')
    setPrTitle(p.title)
    setPrStatement(p.statement)
    setPrRationale(p.rationale || '')
    setShowPrincipleForm(true)
  }

  const submitPrinciple = () => {
    if (!prTitle.trim() && !prStatement.trim()) return
    onAddPrinciple({
      id: editingPrinciple?.id,
      realm_id: prScope,
      category: prCat,
      title: prTitle.trim() || prStatement.trim().slice(0, 28),
      statement: prStatement.trim() || prTitle.trim(),
      rationale: prRationale.trim(),
      confidence: editingPrinciple?.confidence ?? 0.9,
      active: editingPrinciple?.active ?? true,
    })
    setShowPrincipleForm(false)
    setEditingPrinciple(null)
  }

  const submitQuickCapture = () => {
    const t = captureText.trim()
    if (!t) return
    onQuickCapture(t, captureKind, overview.active_realm_id || captureRealmId)
    setCaptureText('')
  }

  const startEditMemory = (m: NoosphereMemory) => {
    setEditingMemoryId(m.id)
    setEditMemTitle(m.title)
    setEditMemContent(m.content)
    setEditMemKind(m.kind || 'note')
    setEditMemDate(m.scheduled_date || '')
    setEditMemTimeBlocking(Boolean(m.time_blocking))
  }

  const saveEditMemory = (m: NoosphereMemory) => {
    if (!onUpdateMemory || (!editMemTitle.trim() && !editMemContent.trim())) return
    onUpdateMemory({
      id: m.id,
      realm_id: m.realm_id,
      kind: editMemKind,
      title: editMemTitle.trim() || editMemContent.trim().slice(0, 32),
      content: editMemContent.trim() || editMemTitle.trim(),
      impact: m.impact,
      occurred_at: m.occurred_at,
      scheduled_date: editMemDate || undefined,
      time_range: m.time_range,
      time_blocking: editMemTimeBlocking,
      tags: m.tags,
      entity_ids: m.entity_ids,
      pinned: m.pinned,
    })
    setEditingMemoryId(null)
  }

  const togglePinMemory = (m: NoosphereMemory) => {
    if (!onUpdateMemory) return
    onUpdateMemory({
      id: m.id,
      realm_id: m.realm_id,
      kind: m.kind,
      title: m.title,
      content: m.content,
      impact: m.impact,
      occurred_at: m.occurred_at,
      scheduled_date: m.scheduled_date,
      time_range: m.time_range,
      time_blocking: m.time_blocking,
      tags: m.tags,
      entity_ids: m.entity_ids,
      pinned: !m.pinned,
    })
  }

  const startEditRealm = (rm: NoosphereRealm) => {
    setEditingRealmId(rm.id)
    setRmName(rm.name)
    setRmSubtitle(rm.subtitle || '')
    setRmAccent(rm.accent || 'cobalt')
    setRmDesc(rm.description || '')
  }

  const saveEditRealm = (rm: NoosphereRealm) => {
    if (!onSaveRealm || !rmName.trim()) return
    onSaveRealm({
      ...rm,
      id: rm.id,
      name: rmName.trim(),
      subtitle: rmSubtitle.trim(),
      accent: rmAccent,
      description: rmDesc.trim(),
    })
    setEditingRealmId(null)
  }

  const checksum = overview.vault_checksum || '0000000000000000'
  const isPanoramic = !overview.active_realm_id

  const knowledgeProjects = useMemo(() => {
    const set = new Set<string>()
    for (const item of knowledgeItems) {
      if (item.project_key?.trim()) set.add(item.project_key.trim())
    }
    return Array.from(set).sort((a, b) => a.localeCompare(b))
  }, [knowledgeItems])

  const staleKnowledgeCount = useMemo(
    () => knowledgeItems.filter((item) => item.status !== 'active').length,
    [knowledgeItems],
  )

  const filteredKnowledge = useMemo(() => {
    const q = knSearch.trim().toLowerCase()
    return knowledgeItems.filter((item) => {
      if (!showStaleKnowledge && item.status !== 'active') return false
      if (knKindFilter !== 'all' && item.kind !== knKindFilter) return false
      if (knProjectFilter !== 'all') {
        if (knProjectFilter === '__general__') {
          if (item.project_key?.trim()) return false
        } else if ((item.project_key || '').trim() !== knProjectFilter) {
          return false
        }
      }
      if (q) {
        const hay = `${item.title} ${item.l0_summary} ${item.l1_overview || ''} ${item.body} ${item.project_key || ''} ${item.topic_key || ''} ${(item.tags || []).join(' ')}`.toLowerCase()
        if (!hay.includes(q)) return false
      }
      return true
    })
  }, [knKindFilter, knProjectFilter, knSearch, knowledgeItems, showStaleKnowledge])

  const openNewKnowledge = () => {
    setEditingKnowledge(null)
    setKnKind('experience')
    setKnRealmId(overview.active_realm_id || defaultWriteRealmId)
    setKnProjectKey('')
    setKnTopicKey('')
    setKnTitle('')
    setKnSummary('')
    setKnOverview('')
    setKnBody('')
    setKnTags('')
    setShowKnowledgeForm(true)
  }

  const openEditKnowledge = (item: NoosphereKnowledgeItem) => {
    setEditingKnowledge(item)
    setKnKind((item.kind as NoosphereKnowledgeKind) || 'experience')
    setKnRealmId(item.realm_id || '')
    setKnProjectKey(item.project_key || '')
    setKnTopicKey(item.topic_key || '')
    setKnTitle(item.title)
    setKnSummary(item.l0_summary)
    setKnOverview(item.l1_overview || '')
    setKnBody(item.body)
    setKnTags((item.tags || []).join(', '))
    setShowKnowledgeForm(true)
  }

  const submitKnowledge = () => {
    if (!onSaveKnowledge || !knTitle.trim() || !knSummary.trim() || !knBody.trim()) return
    const tags = knTags
      .split(/[,，\s]+/)
      .map((s) => s.trim())
      .filter(Boolean)
    onSaveKnowledge({
      id: editingKnowledge?.id,
      realm_id: knRealmId,
      project_key: knProjectKey.trim() || undefined,
      topic_key: knTopicKey.trim() || undefined,
      kind: knKind,
      title: knTitle.trim(),
      l0_summary: knSummary.trim(),
      l1_overview: knOverview.trim() || undefined,
      body: knBody.trim(),
      tags,
      status: editingKnowledge?.status || 'active',
    })
    setShowKnowledgeForm(false)
    setEditingKnowledge(null)
  }

  const isReindexingNow = Boolean(reindexingEmbeddings || embeddingStatus?.reindexing)
  const activeKnowledgeCount = useMemo(
    () => knowledgeItems.filter((i) => i.status === 'active').length,
    [knowledgeItems],
  )

  return (
    <div className="noo-scroll-panel">
      <div className="noo-panel-inner">
        <div className="noo-codex-grid-wrap">
          {/* Top Compact Toolbar: Sub-view Switcher + Embedding Index Status Pill */}
          <div className="noo-codex-toolbar" aria-label="准则空间视图与向量索引状态">
            <div className="noo-codex-view-pills" role="group" aria-label="准则视图切换">
              <button
                type="button"
                className={`noo-chip-btn${codexView === 'all' ? ' is-selected' : ''}`}
                aria-pressed={codexView === 'all'}
                onClick={() => selectCodexView('all')}
              >
                全览
              </button>
              <button
                type="button"
                className={`noo-chip-btn${codexView === 'core' ? ' is-selected' : ''}`}
                aria-pressed={codexView === 'core'}
                onClick={() => selectCodexView('core')}
              >
                原则与记忆 (L1)
              </button>
              <button
                type="button"
                className={`noo-chip-btn${codexView === 'knowledge' ? ' is-selected' : ''}`}
                aria-pressed={codexView === 'knowledge'}
                onClick={() => selectCodexView('knowledge')}
              >
                经验库 (L2 · {activeKnowledgeCount})
              </button>
            </div>

            <div className="noo-embed-bar" data-testid="noosphere-embedding-status-bar">
              <span
                className={`noo-embed-dot${
                  isReindexingNow
                    ? ' is-busy'
                    : embeddingStatus?.configured && !embeddingStatus?.last_error
                      ? ' is-ok'
                      : embeddingStatus?.last_error
                        ? ' is-err'
                        : ''
                }`}
                aria-hidden="true"
              />
              <IconCpu size={14} className="noo-embed-icon" aria-hidden="true" />
              <span className="noo-embed-text">
                {embeddingStatus?.configured ? (
                  <>
                    向量索引 · <strong>{embeddingStatus.model || '已配置'}</strong> ·{' '}
                    {embeddingStatus.indexed_total}/{embeddingStatus.expected_total}
                    {embeddingStatus.dims ? ` (${embeddingStatus.dims}维)` : ''}
                  </>
                ) : (
                  <>向量索引 · 未配置</>
                )}
              </span>
              {embeddingStatus?.last_error && (
                <span className="noo-embed-err" title={embeddingStatus.last_error}>
                  异常
                </span>
              )}
              {!embeddingStatus?.configured && (
                <button
                  type="button"
                  className="noo-link-btn"
                  onClick={() =>
                    window.dispatchEvent(new CustomEvent('astrorder:open-settings', { detail: { tab: 'models' } }))
                  }
                >
                  去配置
                </button>
              )}
              {onReindexEmbeddings && (
                <button
                  type="button"
                  className="noo-btn noo-btn-ghost noo-btn-xs"
                  disabled={isReindexingNow || !embeddingStatus?.configured}
                  onClick={onReindexEmbeddings}
                >
                  <IconRefresh size={12} className={isReindexingNow ? 'astrorder-spin' : ''} />
                  {isReindexingNow ? '索引中…' : '重建索引'}
                </button>
              )}
            </div>
          </div>

          {codexView !== 'knowledge' && (
          <div className="noo-codex-grid">
            {/* Left Column: Principles & Profile */}
            <section className="noo-card noo-panel-card" aria-label="决策原则">
              <div className="noo-section-head">
                <div>
                  <h2 className="noo-section-title">
                    <SkeuoIcon name="approval-strict" size={22} />
                    决策原则
                  </h2>
                  <p className="noo-section-sub">
                    底线、权衡准则与表达风格，作为识海推理与草拟的长期依据。
                  </p>
                </div>
                <button type="button" className="noo-btn noo-btn-sm" onClick={openNewPrinciple}>
                  <IconPlus size={14} />
                  新增原则
                </button>
              </div>

              {/* Owner Profile Banner */}
              <div className="noo-fingerprint-card">
                <div className="noo-fingerprint-left">
                  <SkeuoIcon name="accounts" size={44} style={{ flexShrink: 0 }} />
                  <div style={{ minWidth: 0 }}>
                    <div style={{ fontSize: 11.5, color: 'var(--noo-ink-soft)', marginBottom: 2 }}>
                      个人画像
                    </div>
                    <div className="noo-fingerprint-name">
                      {identity.owner_name || '未命名'}
                      {identity.tagline ? ` · ${identity.tagline}` : ''}
                    </div>
                    <div className="noo-fingerprint-tags">
                      {identity.core_values && identity.core_values.length > 0 ? (
                        identity.core_values.slice(0, 4).map((v, idx) => (
                          <span
                            key={v}
                            className={`noo-badge ${idx === 0 ? 'is-orange' : idx === 1 ? 'is-cobalt' : 'is-teal'}`}
                          >
                            {v}
                          </span>
                        ))
                      ) : (
                        <span className="noo-muted-xs">暂未填写核心关注点，可点击「编辑画像」补充</span>
                      )}
                    </div>
                  </div>
                </div>
                <div style={{ display: 'flex', gap: 6, flexWrap: 'wrap' }}>
                  <button type="button" className="noo-btn noo-btn-sm noo-btn-accept" onClick={onPreviewCapsule}>
                    <IconSparkles size={13} />
                    预览上下文
                  </button>
                  <button type="button" className="noo-btn noo-btn-sm" onClick={onEditIdentity}>
                    <IconEdit size={13} />
                    编辑画像
                  </button>
                </div>
              </div>

              {/* Search & Category Filter for Principles */}
              <div className="noo-codex-filter-bar">
                <input
                  type="search"
                  className="noo-input noo-codex-search"
                  aria-label="搜索原则"
                  placeholder="搜索原则标题、陈述或溯源…"
                  value={prSearch}
                  onChange={(e) => setPrSearch(e.target.value)}
                />
                <div className="noo-codex-filter-chips" role="group" aria-label="按原则类型筛选">
                  {PRINCIPLE_CATEGORY_KEYS.map((cat) => {
                    const label = cat === 'all' ? '全部' : principleCategoryLabel(cat, realmKind).label
                    return (
                      <button
                        key={cat}
                        type="button"
                        className={`noo-chip-btn${prCatFilter === cat ? ' is-selected' : ''}`}
                        aria-pressed={prCatFilter === cat}
                        onClick={() => setPrCatFilter(cat)}
                      >
                        {label}
                      </button>
                    )
                  })}
                </div>
              </div>

              {/* Inline Add/Edit Principle Form */}
              {showPrincipleForm && (
                <div className="noo-codex-inline-form">
                  <div style={{ display: 'grid', gridTemplateColumns: '1fr 1fr', gap: 10 }}>
                    <div className="noo-field">
                      <label>原则类型</label>
                      <select className="noo-select" value={prCat} onChange={(e) => setPrCat(e.target.value)}>
                        <option value="redline">硬底线</option>
                        <option value="heuristic">权衡准则</option>
                        <option value="boundary">{blueprint.boundaryCategoryLabel}</option>
                        <option value="voice">表达风格</option>
                        <option value="value">核心价值观</option>
                      </select>
                    </div>
                    <div className="noo-field">
                      <label>归属领域</label>
                      <select className="noo-select" value={prScope} onChange={(e) => setPrScope(e.target.value)}>
                        <option value="universal">全域通用</option>
                        {activeRealms.map((rm) => (
                          <option key={rm.id} value={rm.id}>
                            仅限 {rm.name}域
                          </option>
                        ))}
                      </select>
                    </div>
                  </div>
                  <div className="noo-field">
                    <label>原则标题</label>
                    <input
                      className="noo-input"
                      placeholder={blueprint.principleTitlePlaceholder}
                      value={prTitle}
                      onChange={(e) => setPrTitle(e.target.value)}
                    />
                  </div>
                  <div className="noo-field">
                    <label>规则陈述</label>
                    <textarea
                      className="noo-mirror-textarea"
                      style={{ minHeight: 68 }}
                      placeholder="写下清晰的判断标准，推演与上下文注入时将优先遵循…"
                      value={prStatement}
                      onChange={(e) => setPrStatement(e.target.value)}
                    />
                  </div>
                  <div className="noo-field">
                    <label>来源与背景（可选）</label>
                    <input
                      className="noo-input"
                      placeholder={blueprint.principleRationalePlaceholder}
                      value={prRationale}
                      onChange={(e) => setPrRationale(e.target.value)}
                    />
                  </div>
                  <div style={{ display: 'flex', justifyContent: 'flex-end', gap: 8 }}>
                    <button type="button" className="noo-btn noo-btn-sm" onClick={() => setShowPrincipleForm(false)}>
                      取消
                    </button>
                    <button
                      type="button"
                      className="noo-btn noo-btn-sm noo-btn-primary"
                      disabled={!prTitle.trim() && !prStatement.trim()}
                      onClick={submitPrinciple}
                    >
                      保存原则
                    </button>
                  </div>
                </div>
              )}

              {/* Hairline Grouped Principle Rows */}
              {overview.principles.length === 0 ? (
                <div className="noo-empty-calm">
                  暂无原则。点击右上角「新增原则」，或在日常对话中让识海帮你逐步沉淀。
                </div>
              ) : filteredPrinciples.length === 0 ? (
                <div className="noo-empty-calm">
                  <span>未找到匹配的原则。</span>
                  <button
                    type="button"
                    className="noo-link-btn"
                    style={{ marginLeft: 8 }}
                    onClick={() => {
                      setPrSearch('')
                      setPrCatFilter('all')
                    }}
                  >
                    清空筛选
                  </button>
                </div>
              ) : (
                <div className="noo-principle-list">
                  {filteredPrinciples.map((p) => {
                    const meta = principleCategoryLabel(p.category, realmKind)
                    const isFocused = focusedPrincipleId === p.id
                    const confirmingDel = confirmDeletePrincipleId === p.id
                    const pRealm = p.realm_id ? realmById.get(p.realm_id) : null
                    return (
                      <div
                        key={p.id}
                        ref={(el) => {
                          principleRowRefs.current[p.id] = el
                        }}
                        className={`noo-principle-row${p.active === false ? ' is-inactive' : ''}${isFocused ? ' is-deeplink-focus' : ''}`}
                      >
                        <div className="noo-principle-cat">
                          <span className="noo-realm-dot" style={{ background: meta.color }} />
                          <span>{meta.label}</span>
                        </div>
                        <div className="noo-principle-copy">
                          <div className="noo-principle-title">
                            {p.title}
                            {!p.realm_id ? (
                              <span className="noo-prov-pill" style={{ marginLeft: 8 }}>
                                全域
                              </span>
                            ) : isPanoramic && pRealm ? (
                              <span className="noo-prov-pill" style={{ marginLeft: 8 }}>
                                {pRealm.name}
                              </span>
                            ) : null}
                            {p.active === false && (
                              <span className="noo-prov-pill" style={{ marginLeft: 6 }}>
                                已停用
                              </span>
                            )}
                          </div>
                          <div className="noo-principle-stmt">{p.statement}</div>
                          {p.rationale && (
                            <div style={{ fontSize: 11.5, color: 'var(--noo-ink-soft)', marginTop: 4 }}>
                              溯源：{p.rationale}
                            </div>
                          )}
                        </div>
                        <div className="noo-principle-gauge">
                          <SemiConfidenceDial value={p.confidence} color={meta.color} />
                          <div style={{ display: 'flex', flexDirection: 'column', alignItems: 'flex-end', gap: 5 }}>
                            <span className="noo-principle-cal">{p.evidence_count || 1} 次校准</span>
                            <div style={{ display: 'flex', alignItems: 'center', gap: 4 }}>
                              {onTogglePrincipleActive && (
                                <input
                                  type="checkbox"
                                  className="noo-switch-input"
                                  aria-label={`启用原则 ${p.title}`}
                                  checked={p.active !== false}
                                  onChange={(e) => onTogglePrincipleActive(p, e.target.checked)}
                                  {...({ switch: '' } as Record<string, unknown>)}
                                />
                              )}
                              <button
                                type="button"
                                className="noo-icon-btn"
                                aria-label="编辑原则"
                                onClick={() => openEditPrinciple(p)}
                              >
                                <IconEdit size={13} />
                              </button>
                              {confirmingDel ? (
                                <>
                                  <button
                                    type="button"
                                    className="noo-btn noo-btn-danger noo-btn-xs"
                                    onClick={() => {
                                      setConfirmDeletePrincipleId(null)
                                      onDeletePrinciple(p.id)
                                    }}
                                  >
                                    确认删
                                  </button>
                                  <button
                                    type="button"
                                    className="noo-btn noo-btn-ghost noo-btn-xs"
                                    onClick={() => setConfirmDeletePrincipleId(null)}
                                  >
                                    取消
                                  </button>
                                </>
                              ) : (
                                <button
                                  type="button"
                                  className="noo-icon-btn"
                                  aria-label="删除原则"
                                  onClick={() => setConfirmDeletePrincipleId(p.id)}
                                >
                                  <IconTrash size={13} />
                                </button>
                              )}
                            </div>
                          </div>
                        </div>
                      </div>
                    )
                  })}
                </div>
              )}
            </section>

            {/* Right Column: Memory Timeline + Realm Management + Archive */}
            <div className="noo-codex-right-col">
              {/* Upper: Memory Timeline */}
              <section className="noo-card noo-panel-card" aria-label="记忆时间轴">
                <div className="noo-section-head">
                  <div>
                    <h2 className="noo-section-title">
                      <SkeuoIcon name="history" size={22} />
                      记忆时间轴
                    </h2>
                    <p className="noo-section-sub">
                      关键决策、重要节点与长期洞察的按月归档。
                    </p>
                  </div>
                  {supersededCount > 0 && (
                    <button
                      type="button"
                      className="noo-btn noo-btn-ghost noo-btn-xs"
                      onClick={() => setShowSuperseded((v) => !v)}
                    >
                      {showSuperseded ? '隐藏已纠偏历史' : `显示已纠偏历史 (${supersededCount})`}
                    </button>
                  )}
                </div>

                {/* Inline Quick Capture */}
                <div className="noo-capture-bar">
                  <select
                    aria-label="记忆类型"
                    value={captureKind}
                    onChange={(e) => setCaptureKind(e.target.value)}
                    className="noo-capture-select"
                  >
                    <option value="decision">决策</option>
                    <option value="insight">洞察</option>
                    <option value="event">事件</option>
                    <option value="milestone">里程碑</option>
                    <option value="note">随手记</option>
                  </select>
                  {isPanoramic && activeRealms.length > 0 && (
                    <select
                      aria-label="归属领域"
                      value={captureRealmId}
                      onChange={(e) => setCaptureRealmId(e.target.value)}
                      className="noo-capture-select"
                    >
                      {activeRealms.map((rm) => (
                        <option key={rm.id} value={rm.id}>
                          {rm.name}
                        </option>
                      ))}
                    </select>
                  )}
                  <input
                    className="noo-capture-input"
                    placeholder="记下一条决策、想法或重要事件…"
                    value={captureText}
                    onChange={(e) => setCaptureText(e.target.value)}
                    onKeyDown={(e) => {
                      if (e.key === 'Enter' && !e.nativeEvent.isComposing) {
                        e.preventDefault()
                        submitQuickCapture()
                      }
                    }}
                  />
                  <button
                    type="button"
                    className="noo-capture-send"
                    aria-label="记入时间轴"
                    disabled={!captureText.trim()}
                    onClick={submitQuickCapture}
                  >
                    <IconSend size={15} />
                  </button>
                </div>

                {/* Memory Search & Kind Filter */}
                <div className="noo-codex-filter-bar">
                  <input
                    type="search"
                    className="noo-input noo-codex-search"
                    aria-label="搜索记忆"
                    placeholder="搜索记忆标题或内容…"
                    value={memSearch}
                    onChange={(e) => setMemSearch(e.target.value)}
                  />
                  <div className="noo-codex-filter-chips" role="group" aria-label="按记忆类型筛选">
                    {MEMORY_KIND_KEYS.map((k) => (
                      <button
                        key={k}
                        type="button"
                        className={`noo-chip-btn${memKindFilter === k ? ' is-selected' : ''}`}
                        aria-pressed={memKindFilter === k}
                        onClick={() => setMemKindFilter(k)}
                      >
                        {k === 'all' ? '全部' : memoryKindLabel(k)}
                      </button>
                    ))}
                  </div>
                </div>

                {overview.memories.length === 0 ? (
                  <div className="noo-empty-calm">
                    暂无记录。在上方随手记一句，或点击顶栏「同步记忆」从近期会议与会话中提取。
                  </div>
                ) : groupedMemories.length === 0 ? (
                  <div className="noo-empty-calm">
                    <span>未找到匹配的记忆。</span>
                    <button
                      type="button"
                      className="noo-link-btn"
                      style={{ marginLeft: 8 }}
                      onClick={() => {
                        setMemSearch('')
                        setMemKindFilter('all')
                      }}
                    >
                      清空筛选
                    </button>
                  </div>
                ) : (
                  <div>
                    {groupedMemories.map((grp) => (
                      <div key={grp.month}>
                        <div className="noo-chronicle-month">
                          <IconCalendar size={14} color="var(--noo-ink-soft)" />
                          {grp.month}
                        </div>
                        <div className="noo-chronicle-list">
                          {grp.items.map((m) => {
                            const isEditing = editingMemoryId === m.id
                            const isFocused = focusedMemoryId === m.id
                            const confirmingDel = confirmDeleteMemoryId === m.id
                            const memRealm = realmById.get(m.realm_id)
                            return (
                              <article
                                key={m.id}
                                ref={(el) => {
                                  memoryRowRefs.current[m.id] = el
                                }}
                                className={`noo-chronicle-entry${m.status === 'superseded' ? ' is-superseded' : ''}${isFocused ? ' is-deeplink-focus' : ''}`}
                              >
                                <span
                                  className={`noo-chronicle-dot${m.impact === 'high' || m.pinned ? ' is-high' : ''}`}
                                />
                                <div className="noo-chronicle-date">
                                  {(m.occurred_at || m.created_at).slice(5, 10)}
                                </div>
                                {isEditing ? (
                                  <div style={{ gridColumn: '3 / -1', display: 'flex', flexDirection: 'column', gap: 6 }}>
                                    <div style={{ display: 'grid', gridTemplateColumns: '1fr auto', gap: 6 }}>
                                      <input
                                        className="noo-input"
                                        aria-label="编辑记忆标题"
                                        value={editMemTitle}
                                        onChange={(e) => setEditMemTitle(e.target.value)}
                                      />
                                      <select
                                        className="noo-select"
                                        aria-label="编辑记忆类型"
                                        value={editMemKind}
                                        onChange={(e) => setEditMemKind(e.target.value)}
                                      >
                                        <option value="decision">决策</option>
                                        <option value="insight">洞察</option>
                                        <option value="event">事件</option>
                                        <option value="milestone">里程碑</option>
                                        <option value="commitment">承诺</option>
                                        <option value="preference">偏好校准</option>
                                        <option value="note">随手记</option>
                                      </select>
                                    </div>
                                    <textarea
                                      className="noo-textarea"
                                      rows={2}
                                      aria-label="编辑记忆正文"
                                      value={editMemContent}
                                      onChange={(e) => setEditMemContent(e.target.value)}
                                    />
                                    <div style={{ display: 'flex', alignItems: 'center', justifyContent: 'space-between', flexWrap: 'wrap', gap: 8 }}>
                                      <div style={{ display: 'flex', alignItems: 'center', gap: 8, flexWrap: 'wrap' }}>
                                        <input
                                          type="date"
                                          className="noo-input"
                                          style={{ width: 'auto', height: 28, padding: '0 8px', fontSize: 12 }}
                                          aria-label="日程日期"
                                          value={editMemDate}
                                          onChange={(e) => setEditMemDate(e.target.value)}
                                        />
                                        <label style={{ display: 'inline-flex', alignItems: 'center', gap: 5, fontSize: 12, color: 'var(--noo-ink-muted)', cursor: 'pointer' }}>
                                          <input
                                            type="checkbox"
                                            checked={editMemTimeBlocking}
                                            onChange={(e) => setEditMemTimeBlocking(e.target.checked)}
                                          />
                                          占用时段（防冲突）
                                        </label>
                                      </div>
                                      <div style={{ display: 'flex', gap: 6 }}>
                                        <button
                                          type="button"
                                          className="noo-btn noo-btn-ghost noo-btn-xs"
                                          onClick={() => setEditingMemoryId(null)}
                                        >
                                          取消
                                        </button>
                                        <button
                                          type="button"
                                          className="noo-btn noo-btn-primary noo-btn-xs"
                                          onClick={() => saveEditMemory(m)}
                                        >
                                          <IconCheck size={12} />
                                          保存
                                        </button>
                                      </div>
                                    </div>
                                  </div>
                                ) : (
                                  <>
                                    <div style={{ minWidth: 0 }}>
                                      <div className="noo-chronicle-title">
                                        {m.pinned && (
                                          <span className="noo-badge is-orange" style={{ marginRight: 6 }}>
                                            置顶
                                          </span>
                                        )}
                                        {m.title}
                                        {isPanoramic && memRealm && (
                                          <span className="noo-prov-pill" style={{ marginLeft: 6 }}>
                                            <span
                                              className="noo-realm-dot"
                                              style={{ background: realmAccentColor(memRealm.accent), display: 'inline-block', marginRight: 4 }}
                                            />
                                            {memRealm.name}
                                          </span>
                                        )}
                                        {m.scheduled_date && (
                                          <span className="noo-prov-pill" style={{ marginLeft: 6 }}>
                                            日程 {m.scheduled_date.slice(5, 10)}
                                            {m.time_range ? ` ${m.time_range}` : ''}
                                          </span>
                                        )}
                                        {m.status === 'superseded' && (
                                          <span className="noo-prov-pill" style={{ marginLeft: 6 }}>
                                            已纠偏 · 历史版本
                                          </span>
                                        )}
                                      </div>
                                      <div className="noo-chronicle-content">{m.content}</div>
                                      {m.status === 'superseded' && m.superseded_reason && (
                                        <div style={{ fontSize: 11, color: 'var(--noo-ink-soft)', marginTop: 3 }}>
                                          纠偏说明：{m.superseded_reason}
                                        </div>
                                      )}
                                    </div>
                                    <div style={{ display: 'flex', flexDirection: 'column', alignItems: 'flex-end', gap: 5 }}>
                                      <span className="noo-prov-pill">
                                        {provenanceLabel(m.provenance?.source_type, memoryKindLabel(m.kind))}
                                      </span>
                                      <div style={{ display: 'flex', alignItems: 'center', gap: 3 }}>
                                        {onUpdateMemory && (
                                          <>
                                            <button
                                              type="button"
                                              className={`noo-icon-btn${m.pinned ? ' is-pinned' : ''}`}
                                              aria-label={m.pinned ? '取消置顶记忆' : '置顶记忆'}
                                              title={m.pinned ? '取消置顶' : '置顶'}
                                              onClick={() => togglePinMemory(m)}
                                            >
                                              {m.pinned ? <IconPinnedOff size={13} /> : <IconPin size={13} />}
                                            </button>
                                            <button
                                              type="button"
                                              className="noo-icon-btn"
                                              aria-label="编辑记忆"
                                              onClick={() => startEditMemory(m)}
                                            >
                                              <IconEdit size={13} />
                                            </button>
                                          </>
                                        )}
                                        {confirmingDel ? (
                                          <>
                                            <button
                                              type="button"
                                              className="noo-btn noo-btn-danger noo-btn-xs"
                                              onClick={() => {
                                                setConfirmDeleteMemoryId(null)
                                                onDeleteMemory(m.id)
                                              }}
                                            >
                                              确认删
                                            </button>
                                            <button
                                              type="button"
                                              className="noo-btn noo-btn-ghost noo-btn-xs"
                                              onClick={() => setConfirmDeleteMemoryId(null)}
                                            >
                                              取消
                                            </button>
                                          </>
                                        ) : (
                                          <button
                                            type="button"
                                            className="noo-icon-btn"
                                            aria-label="删除记忆"
                                            onClick={() => setConfirmDeleteMemoryId(m.id)}
                                          >
                                            <IconTrash size={13} />
                                          </button>
                                        )}
                                      </div>
                                    </div>
                                  </>
                                )}
                              </article>
                            )
                          })}
                        </div>
                      </div>
                    ))}
                  </div>
                )}
              </section>

              {/* Middle: Realms & Guidance Management */}
              <section className="noo-card noo-panel-card" aria-label="领域与指引" data-testid="codex-realm-manage-card">
                <div className="noo-section-head">
                  <div>
                    <h2 className="noo-section-title">
                      <SkeuoIcon name="noosphere" size={22} />
                      领域与指引
                    </h2>
                    <p className="noo-section-sub">
                      管理各隔离领域的名称、简介、色调与专属识海指引。
                    </p>
                  </div>
                  {onOpenNewRealm && (
                    <button type="button" className="noo-btn noo-btn-sm" onClick={onOpenNewRealm}>
                      <IconPlus size={14} />
                      新建领域
                    </button>
                  )}
                </div>

                <div className="noo-realm-manage-list">
                  {activeRealms.map((rm) => {
                    const isEditing = editingRealmId === rm.id
                    return (
                      <div key={rm.id} className="noo-realm-manage-row">
                        {isEditing ? (
                          <div style={{ width: '100%', display: 'flex', flexDirection: 'column', gap: 8 }}>
                            <div style={{ display: 'grid', gridTemplateColumns: '1fr 1fr', gap: 8 }}>
                              <input
                                className="noo-input"
                                aria-label="领域名称"
                                placeholder="领域名称"
                                value={rmName}
                                onChange={(e) => setRmName(e.target.value)}
                              />
                              <select
                                className="noo-select"
                                aria-label="领域色调"
                                value={rmAccent}
                                onChange={(e) => setRmAccent(e.target.value)}
                              >
                                <option value="cobalt">钴蓝（工作 / 逻辑）</option>
                                <option value="mustard">芥末金（投资 / 资产）</option>
                                <option value="teal">青松绿（生活 / 成长）</option>
                                <option value="orange">朱砂橙（核心焦点）</option>
                                <option value="indigo">靛蓝（探索 / 创造）</option>
                              </select>
                            </div>
                            <input
                              className="noo-input"
                              aria-label="领域简介"
                              placeholder="一句话简介"
                              value={rmSubtitle}
                              onChange={(e) => setRmSubtitle(e.target.value)}
                            />
                            <textarea
                              className="noo-textarea"
                              rows={2}
                              aria-label="领域详细说明"
                              placeholder="可选：补充该领域的边界、关注主题或注意事项"
                              value={rmDesc}
                              onChange={(e) => setRmDesc(e.target.value)}
                            />
                            <div style={{ display: 'flex', justifyContent: 'flex-end', gap: 6 }}>
                              <button
                                type="button"
                                className="noo-btn noo-btn-ghost noo-btn-xs"
                                onClick={() => setEditingRealmId(null)}
                              >
                                取消
                              </button>
                              <button
                                type="button"
                                className="noo-btn noo-btn-primary noo-btn-xs"
                                disabled={!rmName.trim()}
                                onClick={() => saveEditRealm(rm)}
                              >
                                保存领域
                              </button>
                            </div>
                          </div>
                        ) : (
                          <>
                            <div className="noo-realm-manage-main">
                              <div className="noo-realm-manage-title">
                                <span
                                  className="noo-realm-dot"
                                  style={{ background: realmAccentColor(rm.accent) }}
                                />
                                <strong>{rm.name}</strong>
                                {rm.subtitle && <span className="noo-muted-xs">· {rm.subtitle}</span>}
                              </div>
                              {rm.description && (
                                <div className="noo-muted-xs" style={{ marginTop: 3 }}>
                                  {rm.description}
                                </div>
                              )}
                            </div>
                            <div style={{ display: 'flex', gap: 6, flexShrink: 0 }}>
                              {onSaveRealm && (
                                <button
                                  type="button"
                                  className="noo-btn noo-btn-ghost noo-btn-xs"
                                  aria-label={`编辑领域 ${rm.name}`}
                                  onClick={() => startEditRealm(rm)}
                                >
                                  <IconEdit size={12} />
                                  编辑
                                </button>
                              )}
                              {onOpenRealmAgents && (
                                <button
                                  type="button"
                                  className="noo-btn noo-btn-ghost noo-btn-xs"
                                  aria-label={`打开 ${rm.name} 识海指引`}
                                  onClick={() => onOpenRealmAgents(rm.id)}
                                >
                                  <IconFileText size={12} />
                                  识海指引
                                </button>
                              )}
                            </div>
                          </>
                        )}
                      </div>
                    )
                  })}
                </div>
              </section>

              {/* Lower: Archive & Backup (content-first: technical checksum/schema collapsed in native <details>) */}
              <section className="noo-card noo-vault-card" aria-label="档案与备份">
                <div className="noo-section-head">
                  <div>
                    <h2 className="noo-section-title">
                      <SkeuoIcon name="backups" size={22} />
                      档案与备份
                    </h2>
                    <p className="noo-section-sub">
                      数据完全存储在本机，支持随时一键导出备份与迁移恢复。
                    </p>
                  </div>
                </div>

                <div className="noo-vault-body">
                  <img
                    className="noo-vault-orb"
                    src="/ui-icons/noosphere.webp"
                    alt=""
                    width={86}
                    height={86}
                    decoding="async"
                  />
                  <div className="noo-vault-info">
                    <div className="noo-vault-metrics">
                      <span>{overview.stats.entity_count} 节点</span>
                      <span>·</span>
                      <span>{overview.stats.principle_count} 原则</span>
                      <span>·</span>
                      <span>{overview.stats.memory_count} 记忆</span>
                      <span>·</span>
                      <span>{Math.round(overview.stats.sync_score)}% 完整度</span>
                    </div>
                    <details className="noo-vault-details">
                      <summary className="noo-vault-summary">高级校验信息</summary>
                      <div className="noo-vault-details-body">
                        <div className="noo-muted-xs">
                          数据格式：<span className="noo-vault-schema">astrorder.noosphere.v1</span>
                        </div>
                        <button
                          type="button"
                          className="noo-vault-hash"
                          title="点击复制完整校验摘要"
                          onClick={() => onCopyChecksum(checksum)}
                        >
                          <IconShieldCheck size={14} />
                          <span>SHA-256: {checksum}…</span>
                          <IconCopy size={12} />
                        </button>
                      </div>
                    </details>
                  </div>
                </div>

                <div className="noo-vault-actions">
                  <button type="button" className="noo-btn noo-btn-primary" onClick={onExportVaultJSON}>
                    <IconDownload size={15} />
                    导出完整备份
                  </button>
                  <button type="button" className="noo-btn" onClick={onExportBiographyMD}>
                    <IconBook size={15} />
                    导出可读文档
                  </button>
                  <button
                    type="button"
                    className="noo-btn noo-btn-ghost"
                    onClick={() => fileInputRef.current?.click()}
                  >
                    <IconUpload size={14} />
                    导入恢复
                  </button>
                  <input
                    ref={fileInputRef}
                    type="file"
                    accept=".json,application/json"
                    style={{ display: 'none' }}
                    onChange={(e) => {
                      const f = e.target.files?.[0]
                      if (f) {
                        onImportVaultFile(f)
                        e.target.value = ''
                      }
                    }}
                  />
                </div>
              </section>
            </div>
          </div>
          )}

          {/* L2 Experience & Knowledge Library Section */}
          {codexView !== 'core' && (
            <section
              className="noo-card noo-panel-card noo-knowledge-section"
              aria-label="经验库 (L2)"
              data-testid="codex-knowledge-section"
            >
              <div className="noo-section-head">
                <div>
                  <h2 className="noo-section-title">
                    <IconBook2 size={20} color="var(--noo-cobalt)" />
                    经验库 (L2)
                    <span className="noo-prov-pill" style={{ marginLeft: 8 }}>
                      {activeKnowledgeCount} 条有效
                    </span>
                  </h2>
                  <p className="noo-section-sub">
                    按项目与主题沉淀的排障经验、复用模式、操作指南与项目规范，支持语义按需召回与定期核验防过期。
                  </p>
                </div>
                <div style={{ display: 'flex', gap: 6, flexWrap: 'wrap' }}>
                  {staleKnowledgeCount > 0 && (
                    <button
                      type="button"
                      className="noo-btn noo-btn-ghost noo-btn-xs"
                      onClick={() => setShowStaleKnowledge((v) => !v)}
                    >
                      {showStaleKnowledge ? '隐藏已过期' : `含已过期 (${staleKnowledgeCount})`}
                    </button>
                  )}
                  {onSaveKnowledge && (
                    <button type="button" className="noo-btn noo-btn-sm" onClick={openNewKnowledge}>
                      <IconPlus size={14} />
                      新增经验
                    </button>
                  )}
                </div>
              </div>

              {/* Search, Kind Chips & Project Filter */}
              <div className="noo-codex-filter-bar">
                <div className="noo-knowledge-search-row">
                  <input
                    type="search"
                    className="noo-input noo-codex-search"
                    aria-label="搜索经验库"
                    placeholder="搜索经验标题、摘要、项目标识、主题键或正文…"
                    value={knSearch}
                    onChange={(e) => setKnSearch(e.target.value)}
                  />
                  {knowledgeProjects.length > 0 && (
                    <select
                      className="noo-select noo-knowledge-proj-select"
                      aria-label="按项目筛选经验"
                      value={knProjectFilter}
                      onChange={(e) => setKnProjectFilter(e.target.value)}
                    >
                      <option value="all">全部项目</option>
                      <option value="__general__">跨项目通用</option>
                      {knowledgeProjects.map((proj) => (
                        <option key={proj} value={proj}>
                          {proj}
                        </option>
                      ))}
                    </select>
                  )}
                </div>
                <div className="noo-codex-filter-chips" role="group" aria-label="按经验类型筛选">
                  {KNOWLEDGE_KIND_KEYS.map((k) => (
                    <button
                      key={k}
                      type="button"
                      className={`noo-chip-btn${knKindFilter === k ? ' is-selected' : ''}`}
                      aria-pressed={knKindFilter === k}
                      onClick={() => setKnKindFilter(k)}
                    >
                      {k === 'all' ? '全部' : KNOWLEDGE_KIND_META[k]?.label || k}
                    </button>
                  ))}
                </div>
              </div>

              {/* Inline Create / Edit L2 Knowledge Form */}
              {showKnowledgeForm && (
                <div className="noo-codex-inline-form" data-testid="codex-knowledge-form">
                  <div style={{ display: 'grid', gridTemplateColumns: '1fr 1fr', gap: 10 }}>
                    <div className="noo-field">
                      <label htmlFor="noo-kn-kind">经验类型</label>
                      <select
                        id="noo-kn-kind"
                        className="noo-select"
                        aria-label="经验类型"
                        value={knKind}
                        onChange={(e) => setKnKind(e.target.value as NoosphereKnowledgeKind)}
                      >
                        <option value="experience">排障经验</option>
                        <option value="pattern">复用模式</option>
                        <option value="guide">操作指南</option>
                        <option value="project_rule">项目规范</option>
                        <option value="reference">技术参考</option>
                      </select>
                    </div>
                    <div className="noo-field">
                      <label htmlFor="noo-kn-realm">经验归属领域</label>
                      <select
                        id="noo-kn-realm"
                        className="noo-select"
                        aria-label="经验归属领域"
                        value={knRealmId}
                        onChange={(e) => setKnRealmId(e.target.value)}
                      >
                        <option value="">全域通用</option>
                        {activeRealms.map((rm) => (
                          <option key={rm.id} value={rm.id}>
                            仅限 {rm.name}域
                          </option>
                        ))}
                      </select>
                    </div>
                  </div>
                  <div style={{ display: 'grid', gridTemplateColumns: '1fr 1fr', gap: 10 }}>
                    <div className="noo-field">
                      <label htmlFor="noo-kn-project">项目标识（可选）</label>
                      <input
                        id="noo-kn-project"
                        className="noo-input"
                        placeholder="留空为跨项目通用，例如 astrorder"
                        value={knProjectKey}
                        onChange={(e) => setKnProjectKey(e.target.value)}
                      />
                    </div>
                    <div className="noo-field">
                      <label htmlFor="noo-kn-topic">主题键（可选，同键自动覆盖）</label>
                      <input
                        id="noo-kn-topic"
                        className="noo-input"
                        placeholder="短横线标识，例如 sqlite-fts5-cjk"
                        value={knTopicKey}
                        onChange={(e) => setKnTopicKey(e.target.value)}
                      />
                    </div>
                  </div>
                  <div className="noo-field">
                    <label htmlFor="noo-kn-title">经验标题</label>
                    <input
                      id="noo-kn-title"
                      className="noo-input"
                      placeholder="清晰概括问题、规范或结论"
                      value={knTitle}
                      onChange={(e) => setKnTitle(e.target.value)}
                    />
                  </div>
                  <div className="noo-field">
                    <label htmlFor="noo-kn-summary">一句话摘要 (L0)</label>
                    <input
                      id="noo-kn-summary"
                      className="noo-input"
                      placeholder="≤120 字精炼摘要，召回时优先展示"
                      value={knSummary}
                      onChange={(e) => setKnSummary(e.target.value)}
                    />
                  </div>
                  <div className="noo-field">
                    <label htmlFor="noo-kn-overview">要点概览 (L1，可选)</label>
                    <textarea
                      id="noo-kn-overview"
                      className="noo-textarea"
                      rows={2}
                      placeholder="可选：3~5 条核心要点"
                      value={knOverview}
                      onChange={(e) => setKnOverview(e.target.value)}
                    />
                  </div>
                  <div className="noo-field">
                    <label htmlFor="noo-kn-body">详细正文 (Markdown)</label>
                    <textarea
                      id="noo-kn-body"
                      className="noo-mirror-textarea"
                      style={{ minHeight: 96 }}
                      placeholder="记录完整根因、方案、边界条件与验证步骤…"
                      value={knBody}
                      onChange={(e) => setKnBody(e.target.value)}
                    />
                  </div>
                  <div className="noo-field">
                    <label htmlFor="noo-kn-tags">标签（可选，逗号分隔）</label>
                    <input
                      id="noo-kn-tags"
                      className="noo-input"
                      placeholder="例如：release, sqlite, go"
                      value={knTags}
                      onChange={(e) => setKnTags(e.target.value)}
                    />
                  </div>
                  <div style={{ display: 'flex', justifyContent: 'flex-end', gap: 8 }}>
                    <button
                      type="button"
                      className="noo-btn noo-btn-sm"
                      onClick={() => {
                        setShowKnowledgeForm(false)
                        setEditingKnowledge(null)
                      }}
                    >
                      取消
                    </button>
                    <button
                      type="button"
                      className="noo-btn noo-btn-sm noo-btn-primary"
                      disabled={!knTitle.trim() || !knSummary.trim() || !knBody.trim()}
                      onClick={submitKnowledge}
                    >
                      保存经验
                    </button>
                  </div>
                </div>
              )}

              {/* Knowledge List */}
              {knowledgeLoading ? (
                <div className="noo-empty-calm">正在加载经验库…</div>
              ) : knowledgeItems.length === 0 ? (
                <div className="noo-empty-calm">
                  当前领域暂无 L2 经验条目。点击右上角「新增经验」，将重要排障结论与项目规范沉淀于此。
                </div>
              ) : filteredKnowledge.length === 0 ? (
                <div className="noo-empty-calm">
                  <span>未找到匹配的经验条目。</span>
                  <button
                    type="button"
                    className="noo-link-btn"
                    style={{ marginLeft: 8 }}
                    onClick={() => {
                      setKnSearch('')
                      setKnKindFilter('all')
                      setKnProjectFilter('all')
                      setShowStaleKnowledge(true)
                    }}
                  >
                    清空筛选
                  </button>
                </div>
              ) : (
                <div className="noo-knowledge-list">
                  {filteredKnowledge.map((item) => {
                    const kindMeta = KNOWLEDGE_KIND_META[item.kind] || {
                      label: item.kind,
                      color: 'var(--noo-ink-muted)',
                    }
                    const itemRealm = item.realm_id ? realmById.get(item.realm_id) : null
                    const isExpanded = expandedKnowledgeId === item.id
                    const confirmingDel = confirmDeleteKnowledgeId === item.id
                    return (
                      <article
                        key={item.id}
                        className={`noo-knowledge-row${item.status !== 'active' ? ' is-stale' : ''}`}
                      >
                        <div className="noo-knowledge-row-head">
                          <div className="noo-knowledge-row-meta">
                            <span className="noo-knowledge-kind">
                              <span className="noo-realm-dot" style={{ background: kindMeta.color }} />
                              <span>{kindMeta.label}</span>
                            </span>
                            {item.project_key && (
                              <span className="noo-prov-pill">{item.project_key}</span>
                            )}
                            {item.topic_key && (
                              <span className="noo-prov-pill">#{item.topic_key}</span>
                            )}
                            {!item.realm_id ? (
                              <span className="noo-prov-pill">全域</span>
                            ) : isPanoramic && itemRealm ? (
                              <span className="noo-prov-pill">{itemRealm.name}</span>
                            ) : null}
                            {item.status === 'stale' && (
                              <span className="noo-badge is-orange">已过期</span>
                            )}
                            {item.status === 'superseded' && (
                              <span className="noo-prov-pill">已替代</span>
                            )}
                            <span className="noo-muted-xs">
                              核验 {formatShortDate(item.verified_at || item.updated_at)}
                            </span>
                          </div>

                          <div className="noo-knowledge-row-actions">
                            <button
                              type="button"
                              className="noo-btn noo-btn-ghost noo-btn-xs"
                              onClick={() =>
                                setExpandedKnowledgeId((prev) => (prev === item.id ? null : item.id))
                              }
                            >
                              {isExpanded ? <IconChevronUp size={12} /> : <IconChevronDown size={12} />}
                              {isExpanded ? '收起' : '全文'}
                            </button>
                            {onVerifyKnowledge && (
                              <button
                                type="button"
                                className="noo-btn noo-btn-ghost noo-btn-xs"
                                title="刷新核验日期，确认该经验仍有效"
                                onClick={() => onVerifyKnowledge(item)}
                              >
                                <IconClockCheck size={12} />
                                核验
                              </button>
                            )}
                            {onToggleKnowledgeStatus && item.status !== 'superseded' && (
                              <button
                                type="button"
                                className="noo-btn noo-btn-ghost noo-btn-xs"
                                onClick={() =>
                                  onToggleKnowledgeStatus(
                                    item,
                                    item.status === 'active' ? 'stale' : 'active',
                                  )
                                }
                              >
                                {item.status === 'active' ? (
                                  <>
                                    <IconArchive size={12} />
                                    标过期
                                  </>
                                ) : (
                                  <>
                                    <IconArchiveOff size={12} />
                                    恢复
                                  </>
                                )}
                              </button>
                            )}
                            {onSaveKnowledge && (
                              <button
                                type="button"
                                className="noo-icon-btn"
                                aria-label="编辑经验"
                                onClick={() => openEditKnowledge(item)}
                              >
                                <IconEdit size={13} />
                              </button>
                            )}
                            {onDeleteKnowledge &&
                              (confirmingDel ? (
                                <>
                                  <button
                                    type="button"
                                    className="noo-btn noo-btn-danger noo-btn-xs"
                                    onClick={() => {
                                      setConfirmDeleteKnowledgeId(null)
                                      onDeleteKnowledge(item.id)
                                    }}
                                  >
                                    确认删
                                  </button>
                                  <button
                                    type="button"
                                    className="noo-btn noo-btn-ghost noo-btn-xs"
                                    onClick={() => setConfirmDeleteKnowledgeId(null)}
                                  >
                                    取消
                                  </button>
                                </>
                              ) : (
                                <button
                                  type="button"
                                  className="noo-icon-btn"
                                  aria-label="删除经验"
                                  onClick={() => setConfirmDeleteKnowledgeId(item.id)}
                                >
                                  <IconTrash size={13} />
                                </button>
                              ))}
                          </div>
                        </div>

                        <div className="noo-knowledge-title">{item.title}</div>
                        <div className="noo-knowledge-summary">{item.l0_summary}</div>

                        {item.tags && item.tags.length > 0 && (
                          <div className="noo-knowledge-tags">
                            {item.tags.map((tag) => (
                              <span key={tag} className="noo-prov-pill">
                                {tag}
                              </span>
                            ))}
                          </div>
                        )}

                        {isExpanded && (
                          <div className="noo-knowledge-body-preview">
                            {item.l1_overview && (
                              <div className="noo-knowledge-l1-box">
                                <div className="noo-muted-xs" style={{ marginBottom: 4, fontWeight: 600 }}>
                                  L1 要点概览
                                </div>
                                <div style={{ whiteSpace: 'pre-wrap', fontSize: 12.5 }}>{item.l1_overview}</div>
                              </div>
                            )}
                            <Suspense
                              fallback={
                                <div className="noo-muted-xs" style={{ whiteSpace: 'pre-wrap' }}>
                                  {item.body}
                                </div>
                              }
                            >
                              <LazyMarkdownContent value={item.body} />
                            </Suspense>
                          </div>
                        )}
                      </article>
                    )
                  })}
                </div>
              )}
            </section>
          )}
        </div>
      </div>
    </div>
  )
}
