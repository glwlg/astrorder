import {
  IconBook,
  IconCalendar,
  IconCopy,
  IconDownload,
  IconEdit,
  IconPlus,
  IconSend,
  IconShieldCheck,
  IconSparkles,
  IconTrash,
  IconUpload,
} from '@tabler/icons-react'
import { useMemo, useRef, useState } from 'react'
import { SkeuoIcon } from '../../components/SkeuoIcon'
import type {
  NoosphereIdentity,
  NoosphereMemory,
  NoosphereOverviewResponse,
  NoospherePrinciple,
} from '../../api/client'
import {
  memoryKindLabel,
  principleCategoryMeta,
  provenanceLabel,
} from './constellationLayout'

interface CodexChronicleSpaceProps {
  overview: NoosphereOverviewResponse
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
  }) => void
  onDeletePrinciple: (id: string) => void
  onQuickCapture: (content: string, kind: string) => void
  onDeleteMemory: (id: string) => void
  onExportVaultJSON: () => void
  onExportBiographyMD: () => void
  onImportVaultFile: (file: File) => void
  onCopyChecksum: (checksum: string) => void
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
  onEditIdentity,
  onPreviewCapsule,
  onAddPrinciple,
  onDeletePrinciple,
  onQuickCapture,
  onDeleteMemory,
  onExportVaultJSON,
  onExportBiographyMD,
  onImportVaultFile,
  onCopyChecksum,
}: CodexChronicleSpaceProps) {
  const [captureText, setCaptureText] = useState('')
  const [captureKind, setCaptureKind] = useState('decision')
  const [showSuperseded, setShowSuperseded] = useState(false)
  const [showPrincipleForm, setShowPrincipleForm] = useState(false)
  const [editingPrinciple, setEditingPrinciple] = useState<NoospherePrinciple | null>(null)
  const [prCat, setPrCat] = useState('redline')
  const [prScope, setPrScope] = useState<string>(overview.active_realm_id || 'realm_work')
  const [prTitle, setPrTitle] = useState('')
  const [prStatement, setPrStatement] = useState('')
  const [prRationale, setPrRationale] = useState('')
  const fileInputRef = useRef<HTMLInputElement | null>(null)

  const identity: NoosphereIdentity = overview.identity

  const supersededCount = useMemo(
    () => overview.memories.filter((m) => m.status === 'superseded').length,
    [overview.memories],
  )

  const groupedMemories = useMemo(() => {
    const groups: Array<{ month: string; items: NoosphereMemory[] }> = []
    const byMonth = new Map<string, NoosphereMemory[]>()
    for (const m of overview.memories) {
      if (!showSuperseded && m.status === 'superseded') continue
      const raw = m.occurred_at || m.created_at || ''
      const ym = raw.length >= 7 ? `${raw.slice(0, 4)} · ${Number(raw.slice(5, 7))}月` : '时间未标'
      const list = byMonth.get(ym) || []
      list.push(m)
      byMonth.set(ym, list)
    }
    for (const [month, items] of byMonth.entries()) {
      groups.push({ month, items })
    }
    return groups
  }, [overview.memories, showSuperseded])

  const openNewPrinciple = () => {
    setEditingPrinciple(null)
    setPrCat('redline')
    setPrScope(overview.active_realm_id || 'realm_work')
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
    })
    setShowPrincipleForm(false)
    setEditingPrinciple(null)
  }

  const submitQuickCapture = () => {
    const t = captureText.trim()
    if (!t) return
    onQuickCapture(t, captureKind)
    setCaptureText('')
  }

  const checksum = overview.vault_checksum || '0000000000000000'

  return (
    <div className="noo-scroll-panel">
      <div className="noo-panel-inner">
        <div className="noo-codex-grid-wrap">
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
                      {(identity.core_values && identity.core_values.length > 0
                        ? identity.core_values
                        : ['结论先行', '重架构与安全', '务实推进']
                      )
                        .slice(0, 4)
                        .map((v, idx) => (
                          <span
                            key={v}
                            className={`noo-badge ${idx === 0 ? 'is-orange' : idx === 1 ? 'is-cobalt' : 'is-teal'}`}
                          >
                            {v}
                          </span>
                        ))}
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

              {/* Inline Add/Edit Principle Form */}
              {showPrincipleForm && (
                <div
                  style={{
                    padding: 14,
                    borderRadius: 12,
                    border: '1px solid var(--noo-hairline)',
                    background: 'var(--noo-surface-subtle)',
                    marginBottom: 16,
                  }}
                >
                  <div style={{ display: 'grid', gridTemplateColumns: '1fr 1fr', gap: 10 }}>
                    <div className="noo-field">
                      <label>原则类型</label>
                      <select className="noo-select" value={prCat} onChange={(e) => setPrCat(e.target.value)}>
                        <option value="redline">硬底线</option>
                        <option value="heuristic">权衡准则</option>
                        <option value="boundary">职责边界</option>
                        <option value="voice">表达风格</option>
                        <option value="value">核心价值观</option>
                      </select>
                    </div>
                    <div className="noo-field">
                      <label>生效范围</label>
                      <select className="noo-select" value={prScope} onChange={(e) => setPrScope(e.target.value)}>
                        <option value="universal">全域通用</option>
                        {overview.realms.map((rm) => (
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
                      placeholder="例如：重抓架构安全与可维护性"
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
                      placeholder="例如：2026-12-07 方案评审确认"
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
                  暂无原则。点击右上角新增，或通过 <code>astrorder-agent mind principles upsert</code> 写入。
                </div>
              ) : (
                <div className="noo-principle-list">
                  {overview.principles.map((p) => {
                    const meta = principleCategoryMeta(p.category)
                    return (
                      <div key={p.id} className="noo-principle-row">
                        <div className="noo-principle-cat">
                          <span className="noo-realm-dot" style={{ background: meta.color }} />
                          <span>{meta.label}</span>
                        </div>
                        <div className="noo-principle-copy">
                          <div className="noo-principle-title">
                            {p.title}
                            {!p.realm_id && (
                              <span className="noo-prov-pill" style={{ marginLeft: 8 }}>
                                全域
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
                          <div style={{ display: 'flex', flexDirection: 'column', alignItems: 'flex-end', gap: 2 }}>
                            <span className="noo-principle-cal">{p.evidence_count || 1} 次校准</span>
                            <div style={{ display: 'flex', gap: 2 }}>
                              <button
                                type="button"
                                className="noo-btn noo-btn-ghost"
                                style={{ padding: '0 4px', height: 22 }}
                                aria-label="编辑原则"
                                onClick={() => openEditPrinciple(p)}
                              >
                                <IconEdit size={12} />
                              </button>
                              <button
                                type="button"
                                className="noo-btn noo-btn-ghost"
                                style={{ padding: '0 4px', height: 22 }}
                                aria-label="删除原则"
                                onClick={() => onDeletePrinciple(p.id)}
                              >
                                <IconTrash size={12} />
                              </button>
                            </div>
                          </div>
                        </div>
                      </div>
                    )
                  })}
                </div>
              )}
            </section>

            {/* Right Column: Memory Timeline + Archive */}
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
                    style={{
                      border: 'none',
                      background: 'transparent',
                      color: 'var(--noo-ink-muted)',
                      fontSize: 12,
                      fontWeight: 600,
                      outline: 'none',
                      cursor: 'pointer',
                    }}
                  >
                    <option value="decision">决策</option>
                    <option value="insight">洞察</option>
                    <option value="event">事件</option>
                    <option value="milestone">里程碑</option>
                    <option value="note">随手记</option>
                  </select>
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

                {groupedMemories.length === 0 ? (
                  <div className="noo-empty-calm">
                    暂无记录。在上方随手记一句，或点击顶栏「同步记忆」从近期会议与会话中提取。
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
                          {grp.items.map((m) => (
                            <article
                              key={m.id}
                              className={`noo-chronicle-entry${m.status === 'superseded' ? ' is-superseded' : ''}`}
                            >
                              <span
                                className={`noo-chronicle-dot${m.impact === 'high' || m.pinned ? ' is-high' : ''}`}
                              />
                              <div className="noo-chronicle-date">
                                {(m.occurred_at || m.created_at).slice(5, 10)}
                              </div>
                              <div style={{ minWidth: 0 }}>
                                <div className="noo-chronicle-title">
                                  {m.title}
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
                                <button
                                  type="button"
                                  className="noo-btn noo-btn-ghost"
                                  style={{ height: 22, padding: '0 4px' }}
                                  aria-label="删除记忆"
                                  onClick={() => onDeleteMemory(m.id)}
                                >
                                  <IconTrash size={12} />
                                </button>
                              </div>
                            </article>
                          ))}
                        </div>
                      </div>
                    ))}
                  </div>
                )}
              </section>

              {/* Lower: Archive & Backup */}
              <section className="noo-card noo-vault-card" aria-label="档案与备份">
                <div className="noo-section-head">
                  <div>
                    <h2 className="noo-section-title">
                      <SkeuoIcon name="backups" size={22} />
                      档案与备份
                    </h2>
                    <p className="noo-section-sub">
                      开放 JSON 格式，本地存储，随时完整导出与迁移恢复。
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
                    <div>
                      <div style={{ fontSize: 11, color: 'var(--noo-ink-soft)' }}>数据格式</div>
                      <div className="noo-vault-schema">astrorder.noosphere.v1</div>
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
                    <div className="noo-vault-metrics">
                      <span>{overview.stats.entity_count} 实体</span>
                      <span>·</span>
                      <span>{overview.stats.principle_count} 原则</span>
                      <span>·</span>
                      <span>{overview.stats.memory_count} 记忆</span>
                      <span>·</span>
                      <span>{Math.round(overview.stats.sync_score)}% 完整度</span>
                    </div>
                  </div>
                </div>

                <div className="noo-vault-actions">
                  <button type="button" className="noo-btn noo-btn-primary" onClick={onExportVaultJSON}>
                    <IconDownload size={15} />
                    导出备份 JSON
                  </button>
                  <button type="button" className="noo-btn" onClick={onExportBiographyMD}>
                    <IconBook size={15} />
                    导出档案 MD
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
        </div>
      </div>
    </div>
  )
}
