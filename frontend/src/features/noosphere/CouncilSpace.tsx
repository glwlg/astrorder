import {
  IconBrandTelegram,
  IconCheck,
  IconCopy,
  IconFeather,
  IconGavel,
  IconPlus,
  IconScale,
  IconSend,
  IconShieldLock,
  IconTrash,
} from '@tabler/icons-react'
import { useEffect, useMemo, useState } from 'react'
import { SkeuoIcon, type SkeuoIconName } from '../../components/SkeuoIcon'
import type {
  NoosphereCouncilRun,
  NoosphereDecisionsResponse,
  NoosphereGhostwriteRequest,
  NoosphereGhostwriteResponse,
  NoosphereMirrorResponse,
  NoosphereOverviewResponse,
  NoosphereStyleDNAProfile,
} from '../../api/client'
import { DecisionJournalDrawer } from './DecisionJournalDrawer'
import {
  audienceRoleLabel,
  getFirstWritableRealmId,
  getRealmBlueprint,
  resolveRealmKind,
} from './realmBlueprint'

export type CouncilSubMode = 'council' | 'ghostwrite' | 'decisions'

interface CouncilSpaceProps {
  overview: NoosphereOverviewResponse
  activeRealmId: string
  avatarPluginEnabled?: boolean
  prompt: string
  onPromptChange: (val: string) => void
  currentRun: NoosphereCouncilRun | null
  historyRuns: NoosphereCouncilRun[]
  onSelectRun: (run: NoosphereCouncilRun) => void
  councilLoading: boolean
  onDeliberate: (opts?: { mode?: 'llm' | 'local'; allowExternalLLM?: boolean }) => void
  // Optional compatibility props
  mirrorResult?: NoosphereMirrorResponse | null
  mirrorLoading?: boolean
  onRunMirror?: (prompt: string, saveAsMemory?: boolean, allowExternalLLM?: boolean) => void
  // Decision Journal (3rd first-class sub-mode)
  decisionsData?: NoosphereDecisionsResponse
  calibratingDecision?: boolean
  focusedDecisionId?: string | null
  requestedSubMode?: CouncilSubMode | null
  onConsumedRequestedSubMode?: () => void
  onSubModeChange?: (mode: CouncilSubMode) => void
  onCalibrateDecision?: (id: string, outcome: 'accurate' | 'partial' | 'regret', lesson: string) => void
  onCreateDecision?: (payload: {
    realm_id?: string
    title: string
    verdict: string
    linked_principle_ids?: string[]
    linked_entity_ids?: string[]
    review_days?: number
  }) => void
  // Counterparty-Aware Style DNA Ghostwriting
  styleDNA?: NoosphereStyleDNAProfile
  ghostwriteResult?: NoosphereGhostwriteResponse | null
  ghostwriteLoading?: boolean
  onDraftGhostwrite?: (req: NoosphereGhostwriteRequest) => void
  onAddVoiceSample?: (payload: {
    realm_id?: string
    target_entity_id?: string
    target_name?: string
    audience_role?: 'familiar' | 'leadership' | 'vendor' | 'team' | 'peer'
    channel?: string
    sample_text: string
    note?: string
  }) => void
  addingVoiceSample?: boolean
  onDeleteVoiceSample?: (id: string) => void
  // Action hooks for synthesized decision card
  decisionLoading: boolean
  onCommitDecision: (run: NoosphereCouncilRun, reviewDays: number) => void
  onCopyScript: (script: string, label?: string) => void
  onDispatchToSteward: (run: NoosphereCouncilRun) => void
}

const SEAT_SKEUO_ICON: Record<string, SkeuoIconName> = {
  guardian: 'approval-strict',
  pragmatist: 'learning',
  devil_advocate: 'target',
}

const DEFAULT_WORK_SEAT_TITLES = new Set(['边界审查', '务实推进', '风险挑战'])

export function CouncilSpace({
  overview,
  activeRealmId,
  avatarPluginEnabled = false,
  prompt,
  onPromptChange,
  currentRun,
  historyRuns,
  onSelectRun,
  councilLoading,
  onDeliberate,
  decisionsData,
  calibratingDecision = false,
  focusedDecisionId = null,
  requestedSubMode = null,
  onConsumedRequestedSubMode,
  onSubModeChange,
  onCalibrateDecision,
  onCreateDecision,
  styleDNA,
  ghostwriteResult,
  ghostwriteLoading = false,
  onDraftGhostwrite,
  onAddVoiceSample,
  addingVoiceSample = false,
  onDeleteVoiceSample,
  decisionLoading,
  onCommitDecision,
  onCopyScript,
  onDispatchToSteward,
}: CouncilSpaceProps) {
  const activeRealm = useMemo(
    () => (activeRealmId ? overview.realms.find((r) => r.id === activeRealmId) || null : null),
    [activeRealmId, overview.realms],
  )
  const realmKind = useMemo(
    () => resolveRealmKind(activeRealm, activeRealmId),
    [activeRealm, activeRealmId],
  )
  const blueprint = useMemo(
    () => getRealmBlueprint(realmKind, activeRealm?.name),
    [activeRealm?.name, realmKind],
  )
  const defaultWriteRealmId = useMemo(
    () => getFirstWritableRealmId(overview.realms, activeRealmId),
    [activeRealmId, overview.realms],
  )

  const [subMode, setSubMode] = useState<CouncilSubMode>(requestedSubMode || 'council')
  const [reviewDays, setReviewDays] = useState<number>(14)

  // Ghostwrite form state (strictly isolated from Voice Sample form!)
  const [gwEntityId, setGwEntityId] = useState('')
  const [gwTargetName, setGwTargetName] = useState('')
  const [gwRole, setGwRole] = useState<'auto' | 'familiar' | 'leadership' | 'vendor' | 'team' | 'peer'>('auto')
  const [gwChannel, setGwChannel] = useState<'wechat' | 'dingtalk' | 'email' | 'meeting'>('wechat')
  const [gwIntent, setGwIntent] = useState('')
  const [gwRealmId, setGwRealmId] = useState(defaultWriteRealmId)

  // Voice Sample form state (strictly separate variables!)
  const [showSampleForm, setShowSampleForm] = useState(false)
  const [sampleEntityId, setSampleEntityId] = useState('')
  const [sampleTargetName, setSampleTargetName] = useState('')
  const [sampleText, setSampleText] = useState('')
  const [sampleRole, setSampleRole] = useState<'familiar' | 'team' | 'leadership' | 'vendor' | 'peer'>('familiar')
  const [sampleChannel, setSampleChannel] = useState<'wechat' | 'dingtalk' | 'email' | 'meeting'>('wechat')
  const [showAllSamples, setShowAllSamples] = useState(false)
  const [confirmDeleteSampleId, setConfirmDeleteSampleId] = useState<string | null>(null)

  // Inline Decision Creation form inside Decisions sub-mode
  const [showNewDecisionForm, setShowNewDecisionForm] = useState(false)
  const [newDecTitle, setNewDecTitle] = useState('')
  const [newDecVerdict, setNewDecVerdict] = useState('')
  const [newDecReviewDays, setNewDecReviewDays] = useState(14)
  const [newDecRealmId, setNewDecRealmId] = useState(defaultWriteRealmId)
  const [newDecPrincipleIds, setNewDecPrincipleIds] = useState<string[]>([])
  const [newDecEntityIds, setNewDecEntityIds] = useState<string[]>([])

  useEffect(() => {
    if (requestedSubMode) {
      setSubMode(requestedSubMode)
      onConsumedRequestedSubMode?.()
    }
  }, [onConsumedRequestedSubMode, requestedSubMode])

  useEffect(() => {
    setGwEntityId('')
    setGwTargetName('')
    setGwRole('auto')
    setGwChannel(blueprint.ghostwriteChannels[0]?.value || 'wechat')
    setGwIntent('')
    setGwRealmId(defaultWriteRealmId)
    setSampleEntityId('')
    setSampleTargetName('')
    setSampleText('')
    setSampleRole(blueprint.ghostwriteSampleRoles[0]?.value || 'familiar')
    setSampleChannel(blueprint.ghostwriteChannels[0]?.value || 'wechat')
    setConfirmDeleteSampleId(null)
    setNewDecRealmId(defaultWriteRealmId)
    setNewDecPrincipleIds([])
    setNewDecEntityIds([])
  }, [activeRealmId, blueprint.ghostwriteChannels, blueprint.ghostwriteSampleRoles, defaultWriteRealmId])

  const displayRun = currentRun || historyRuns[0] || null
  const dueCount = decisionsData?.due?.length || 0
  const allSamples = styleDNA?.voice_samples || []
  const visibleSamples = showAllSamples ? allSamples : allSamples.slice(0, 4)
  const activeRealms = useMemo(() => overview.realms.filter((r) => !r.archived), [overview.realms])

  const alignment = displayRun?.matrix?.alignment_score ?? 90
  const tickCount = 36
  const filledTicks = Math.round((alignment / 100) * tickCount)

  const toggleIdInList = (list: string[], id: string) =>
    list.includes(id) ? list.filter((x) => x !== id) : [...list, id]

  return (
    <div className="noo-space-scroll">
      <div className="noo-space-inner noo-council-wrap" data-realm-kind={realmKind}>
        {/* Header Row */}
        <div className="noo-council-head">
          <div>
            <h2 className="noo-section-h2" style={{ display: 'flex', alignItems: 'center', gap: 9 }}>
              <SkeuoIcon name="brain" size={26} />
              决策推演
            </h2>
            <p className="noo-section-sub">
              结合个人原则、识海脉络与历史复盘，从多视角审视并沉淀可执行结论。
            </p>
          </div>
          <div className="noo-council-mode-switch" role="tablist" aria-label="推演、拟稿与回访模式切换">
            <button
              type="button"
              role="tab"
              aria-selected={subMode === 'council'}
              className={`noo-mode-pill${subMode === 'council' ? ' is-active' : ''}`}
              onClick={() => {
                setSubMode('council')
                onSubModeChange?.('council')
              }}
            >
              <SkeuoIcon name="multi-review" size={16} />
              多视角推演
            </button>
            <button
              type="button"
              role="tab"
              aria-selected={subMode === 'ghostwrite'}
              className={`noo-mode-pill${subMode === 'ghostwrite' ? ' is-active' : ''}`}
              onClick={() => {
                setSubMode('ghostwrite')
                onSubModeChange?.('ghostwrite')
              }}
            >
              <SkeuoIcon name="edit" size={16} />
              按对象拟稿
            </button>
            <button
              type="button"
              role="tab"
              aria-selected={subMode === 'decisions'}
              className={`noo-mode-pill${subMode === 'decisions' ? ' is-active' : ''}`}
              onClick={() => {
                setSubMode('decisions')
                onSubModeChange?.('decisions')
              }}
            >
              <IconScale size={15} />
              <span>决策回访</span>
              {dueCount > 0 && <span className="noo-tab-badge is-amber">{dueCount}</span>}
            </button>
          </div>
        </div>

        {/* Question Bar Card (Council mode) */}
        {subMode === 'council' && (
          <section className="noo-card noo-council-prompt-card" aria-label="议题输入">
            <div className="noo-council-prompt-top">
              <div className="noo-council-prompt-label">议题</div>
              <div className="noo-council-meta-pills">
                <span className="noo-badge is-cobalt">
                  {activeRealm ? `${activeRealm.name}域` : '全域视角'}
                </span>
                {activeRealm?.isolation === 'strict' && (
                  <span className="noo-badge">
                    <IconShieldLock size={11} />
                    严格隔离 · 脱敏护栏
                  </span>
                )}
                {displayRun && (
                  <span className="noo-badge">
                    耗时 {(displayRun.duration_ms / 1000).toFixed(1)}s ·{' '}
                    {displayRun.mode === 'llm' ? '模型推演' : '本地推演'}
                  </span>
                )}
              </div>
            </div>
            <textarea
              className="noo-textarea noo-council-textarea"
              rows={2}
              aria-label="推演议题"
              placeholder={blueprint.councilPlaceholder}
              value={prompt}
              onChange={(e) => onPromptChange(e.target.value)}
              onKeyDown={(e) => {
                if ((e.ctrlKey || e.metaKey) && e.key === 'Enter' && prompt.trim()) {
                  e.preventDefault()
                  onDeliberate()
                }
              }}
            />
            <div className="noo-council-prompt-foot">
              <div className="noo-quick-prompts">
                {blueprint.councilQuickPrompts.slice(0, 2).map((q) => (
                  <button
                    key={q}
                    type="button"
                    className="noo-chip-btn"
                    onClick={() => onPromptChange(q)}
                  >
                    {q.length > 26 ? `${q.slice(0, 26)}…` : q}
                  </button>
                ))}
              </div>
              <div className="noo-council-actions">
                <button
                  type="button"
                  className="noo-btn noo-btn-ghost"
                  disabled={councilLoading || !prompt.trim()}
                  onClick={() => onDeliberate({ mode: 'local' })}
                  title="不经外部模型，仅用本地识海图谱推演"
                >
                  仅本地推演
                </button>
                <button
                  type="button"
                  className="noo-btn noo-btn-primary"
                  disabled={councilLoading || !prompt.trim()}
                  onClick={() => onDeliberate()}
                >
                  <IconGavel size={15} />
                  {councilLoading ? '推演中…' : '开始推演'}
                </button>
              </div>
            </div>
          </section>
        )}

        {/* Counterparty-Aware Drafting */}
        {subMode === 'ghostwrite' && (
          <section className="noo-card noo-v4-card" aria-label="按对象拟稿">
            <div className="noo-card-head-row">
              <div style={{ display: 'flex', alignItems: 'center', gap: 7 }}>
                <IconFeather size={16} style={{ color: 'var(--noo-orange)' }} />
                <h3 className="noo-card-title">按对象拟稿</h3>
              </div>
              <div style={{ display: 'flex', alignItems: 'center', gap: 8, flexWrap: 'wrap' }}>
                {styleDNA && (
                  <span className="noo-muted-xs">
                    已采样 {styleDNA.sampled_utterances} 条发言 · {allSamples.length} 条原话范本 · 均句 {styleDNA.avg_sentence_chars} 字
                  </span>
                )}
                {onAddVoiceSample && (
                  <button
                    type="button"
                    className="noo-btn noo-btn-ghost noo-btn-xs"
                    onClick={() => setShowSampleForm((v) => !v)}
                  >
                    <IconPlus size={12} />
                    {showSampleForm ? '收起范本' : '收录原话范本'}
                  </button>
                )}
              </div>
            </div>

            {showSampleForm && onAddVoiceSample && (
              <div className="noo-voice-sample-form" data-testid="voice-sample-form">
                <div className="noo-v4-order-grid">
                  <input
                    className="noo-input"
                    aria-label="范本对象称呼"
                    placeholder={blueprint.ghostwriteSampleTargetPlaceholder}
                    value={sampleTargetName}
                    onChange={(e) => setSampleTargetName(e.target.value)}
                  />
                  <select
                    className="noo-select"
                    aria-label="范本语气档位"
                    value={sampleRole}
                    onChange={(e) => setSampleRole(e.target.value as typeof sampleRole)}
                  >
                    {blueprint.ghostwriteSampleRoles.map((r) => (
                      <option key={r.value} value={r.value}>
                        {r.label}
                      </option>
                    ))}
                  </select>
                </div>
                <div className="noo-v4-order-grid">
                  <select
                    className="noo-select"
                    aria-label="范本关联对象"
                    value={sampleEntityId}
                    onChange={(e) => {
                      const id = e.target.value
                      setSampleEntityId(id)
                      const hit = overview.entities.find((ent) => ent.id === id)
                      if (hit) setSampleTargetName(hit.name)
                    }}
                  >
                    <option value="">不绑定特定节点（按档位复用）</option>
                    {overview.entities
                      .filter((e) => !e.is_self && (e.kind === 'person' || e.kind === 'org'))
                      .map((e) => (
                        <option key={e.id} value={e.id}>
                          {e.name}
                        </option>
                      ))}
                  </select>
                  <select
                    className="noo-select"
                    aria-label="范本渠道"
                    value={sampleChannel}
                    onChange={(e) => setSampleChannel(e.target.value as typeof sampleChannel)}
                  >
                    {blueprint.ghostwriteChannels.map((ch) => (
                      <option key={ch.value} value={ch.value}>
                        {ch.label}
                      </option>
                    ))}
                  </select>
                </div>
                <textarea
                  className="noo-textarea"
                  rows={2}
                  aria-label="原话范本内容"
                  placeholder={blueprint.ghostwriteSamplePlaceholder}
                  value={sampleText}
                  onChange={(e) => setSampleText(e.target.value)}
                />
                <div style={{ display: 'flex', justifyContent: 'flex-end', gap: 8 }}>
                  <button
                    type="button"
                    className="noo-btn noo-btn-primary noo-btn-xs"
                    disabled={addingVoiceSample || !sampleText.trim()}
                    onClick={() => {
                      onAddVoiceSample({
                        realm_id: activeRealmId || gwRealmId,
                        target_entity_id: sampleEntityId || undefined,
                        target_name: sampleTargetName.trim() || undefined,
                        audience_role: sampleRole,
                        channel: sampleChannel,
                        sample_text: sampleText.trim(),
                      })
                      setSampleText('')
                      setSampleEntityId('')
                      setSampleTargetName('')
                      setShowSampleForm(false)
                    }}
                  >
                    {addingVoiceSample ? '保存中…' : '保存范本'}
                  </button>
                </div>
              </div>
            )}

            {allSamples.length > 0 && (
              <div className="noo-voice-samples-strip">
                {visibleSamples.map((s) => {
                  const confirming = confirmDeleteSampleId === s.id
                  return (
                    <div key={s.id} className="noo-voice-sample-chip">
                      <span className="noo-mini-tag">
                        {s.target_name || audienceRoleLabel(s.audience_role, realmKind)}
                      </span>
                      <span className="noo-voice-sample-text">{s.sample_text}</span>
                      {onDeleteVoiceSample && (
                        <div style={{ display: 'inline-flex', alignItems: 'center', gap: 4, flexShrink: 0 }}>
                          {confirming ? (
                            <>
                              <button
                                type="button"
                                className="noo-btn noo-btn-danger noo-btn-xs"
                                onClick={() => {
                                  setConfirmDeleteSampleId(null)
                                  onDeleteVoiceSample(s.id)
                                }}
                              >
                                确认删除
                              </button>
                              <button
                                type="button"
                                className="noo-btn noo-btn-ghost noo-btn-xs"
                                onClick={() => setConfirmDeleteSampleId(null)}
                              >
                                取消
                              </button>
                            </>
                          ) : (
                            <button
                              type="button"
                              className="noo-icon-btn"
                              aria-label="删除原话范本"
                              onClick={() => setConfirmDeleteSampleId(s.id)}
                            >
                              <IconTrash size={12} />
                            </button>
                          )}
                        </div>
                      )}
                    </div>
                  )
                })}
                {allSamples.length > 4 && (
                  <button
                    type="button"
                    className="noo-link-btn"
                    style={{ alignSelf: 'flex-start' }}
                    onClick={() => setShowAllSamples((v) => !v)}
                  >
                    {showAllSamples ? '收起部分范本' : `查看全部 ${allSamples.length} 条原话范本`}
                  </button>
                )}
              </div>
            )}

            {styleDNA && (
              <div className="noo-v4-dna-strip">
                <div className="noo-v4-dna-core">{styleDNA.core_style}</div>
                <div className="noo-v4-dna-tags">
                  {styleDNA.signature_phrases.slice(0, 5).map((ph) => (
                    <span key={ph} className="noo-mini-tag">常用表达：{ph}</span>
                  ))}
                  {styleDNA.forbidden_cliches.length > 0 && (
                    <span className="noo-mini-tag is-warn">
                      过滤套话：{styleDNA.forbidden_cliches.slice(0, 4).join(' / ')}
                    </span>
                  )}
                </div>
              </div>
            )}

            <div className="noo-v4-gw-grid">
              <div className="noo-field">
                <label>发给谁（自动关联识海人物与历史语境）</label>
                <select
                  className="noo-select"
                  value={gwEntityId}
                  onChange={(e) => {
                    const id = e.target.value
                    setGwEntityId(id)
                    const hit = overview.entities.find((ent) => ent.id === id)
                    setGwTargetName(hit?.name || '')
                  }}
                >
                  <option value="">手动输入或泛化对象…</option>
                  {overview.entities
                    .filter((e) => !e.is_self && (e.kind === 'person' || e.kind === 'org'))
                    .map((e) => (
                      <option key={e.id} value={e.id}>
                        {e.name}（{e.kind === 'org' ? '组织/机构' : '人物'}）
                      </option>
                    ))}
                </select>
              </div>
              <div className="noo-field">
                <label>对象称呼（可微调）</label>
                <input
                  className="noo-input"
                  placeholder={blueprint.ghostwriteTargetPlaceholder}
                  value={gwTargetName}
                  onChange={(e) => setGwTargetName(e.target.value)}
                />
              </div>
              <div className="noo-field">
                <label>对象关系（默认自动识别）</label>
                <select
                  className="noo-select"
                  value={gwRole}
                  onChange={(e) => setGwRole(e.target.value as typeof gwRole)}
                >
                  {blueprint.ghostwriteRoles.map((r) => (
                    <option key={r.value} value={r.value}>
                      {r.label}
                    </option>
                  ))}
                </select>
              </div>
              <div className="noo-field">
                <label>沟通渠道</label>
                <select
                  className="noo-select"
                  value={gwChannel}
                  onChange={(e) => setGwChannel(e.target.value as typeof gwChannel)}
                >
                  {blueprint.ghostwriteChannels.map((ch) => (
                    <option key={ch.value} value={ch.value}>
                      {ch.label}
                    </option>
                  ))}
                </select>
              </div>
            </div>

            {!activeRealmId && activeRealms.length > 0 && (
              <div className="noo-field" style={{ maxWidth: 260 }}>
                <label>归属领域</label>
                <select
                  className="noo-select"
                  aria-label="拟稿归属领域"
                  value={gwRealmId}
                  onChange={(e) => setGwRealmId(e.target.value)}
                >
                  {activeRealms.map((rm) => (
                    <option key={rm.id} value={rm.id}>
                      {rm.name}域
                    </option>
                  ))}
                </select>
              </div>
            )}

            <div className="noo-field">
              <label>核心意图（一句大白话就行）</label>
              <textarea
                className="noo-textarea"
                rows={2}
                placeholder={blueprint.ghostwriteIntentPlaceholder}
                value={gwIntent}
                onChange={(e) => setGwIntent(e.target.value)}
              />
            </div>

            <div style={{ display: 'flex', justifyContent: 'flex-end', gap: 8, flexWrap: 'wrap' }}>
              <button
                type="button"
                className="noo-btn noo-btn-ghost"
                disabled={ghostwriteLoading || !gwIntent.trim() || !onDraftGhostwrite}
                onClick={() =>
                  onDraftGhostwrite?.({
                    realm_id: activeRealmId || gwRealmId,
                    target_entity_id: gwEntityId || undefined,
                    target_name: gwTargetName.trim() || undefined,
                    audience_role: gwRole,
                    intent: gwIntent.trim(),
                    channel: gwChannel,
                    push_im: true,
                  })
                }
              >
                <IconBrandTelegram size={14} />
                生成并消息推送
              </button>
              <button
                type="button"
                className="noo-btn noo-btn-primary"
                disabled={ghostwriteLoading || !gwIntent.trim() || !onDraftGhostwrite}
                onClick={() =>
                  onDraftGhostwrite?.({
                    realm_id: activeRealmId || gwRealmId,
                    target_entity_id: gwEntityId || undefined,
                    target_name: gwTargetName.trim() || undefined,
                    audience_role: gwRole,
                    intent: gwIntent.trim(),
                    channel: gwChannel,
                  })
                }
              >
                <IconFeather size={14} />
                {ghostwriteLoading ? '拟稿中…' : '生成 3 版草稿'}
              </button>
            </div>

            {ghostwriteResult && (
              <div className="noo-v4-gw-output">
                <div className="noo-v4-gw-signals">
                  <span className="noo-badge is-cobalt">
                    {ghostwriteResult.role_label || audienceRoleLabel(ghostwriteResult.inferred_role, realmKind)}
                  </span>
                  {ghostwriteResult.context_signals.map((sig, i) => (
                    <span key={i} className="noo-mini-tag">{sig}</span>
                  ))}
                  {ghostwriteResult.im_pushed && (
                    <span className="noo-badge is-teal">已消息推送</span>
                  )}
                </div>

                {ghostwriteResult.matched_samples && ghostwriteResult.matched_samples.length > 0 && (
                  <div className="noo-voice-samples-strip" style={{ marginTop: 8 }}>
                    {ghostwriteResult.matched_samples.map((s) => (
                      <div key={s.id} className="noo-voice-sample-chip">
                        <span className="noo-mini-tag">
                          参考原话 · {s.target_name || audienceRoleLabel(s.audience_role, realmKind)}
                        </span>
                        <span className="noo-voice-sample-text">{s.sample_text}</span>
                      </div>
                    ))}
                  </div>
                )}

                <div className="noo-council-seats-grid" style={{ marginTop: 12 }}>
                  {ghostwriteResult.variants.map((v) => (
                    <article key={v.tone} className={`noo-card noo-v4-variant-card is-${v.tone}`}>
                      <div className="noo-card-head-row" style={{ marginBottom: 8 }}>
                        <strong>{v.label}</strong>
                        <button
                          type="button"
                          className="noo-btn noo-btn-ghost noo-btn-xs"
                          onClick={() => onCopyScript(v.content, v.label)}
                        >
                          <IconCopy size={12} />
                          复制
                        </button>
                      </div>
                      <p className="noo-script-text">{v.content}</p>
                    </article>
                  ))}
                </div>
              </div>
            )}
          </section>
        )}

        {/* Decision Review & Journal Sub-Mode */}
        {subMode === 'decisions' && (
          <div style={{ display: 'flex', flexDirection: 'column', gap: 14 }}>
            {showNewDecisionForm && onCreateDecision && (
              <section className="noo-card noo-v4-card" aria-label="新增决策记录">
                <div className="noo-card-head-row">
                  <h3 className="noo-card-title">记录新决策并设回访</h3>
                  <button
                    type="button"
                    className="noo-btn noo-btn-ghost noo-btn-xs"
                    onClick={() => setShowNewDecisionForm(false)}
                  >
                    收起
                  </button>
                </div>
                {!activeRealmId && activeRealms.length > 0 && (
                  <div className="noo-field" style={{ maxWidth: 260 }}>
                    <label>归属领域</label>
                    <select
                      className="noo-select"
                      aria-label="决策归属领域"
                      value={newDecRealmId}
                      onChange={(e) => setNewDecRealmId(e.target.value)}
                    >
                      {activeRealms.map((rm) => (
                        <option key={rm.id} value={rm.id}>
                          {rm.name}域
                        </option>
                      ))}
                    </select>
                  </div>
                )}
                <div className="noo-field">
                  <label>决策标题</label>
                  <input
                    className="noo-input"
                    placeholder={blueprint.decisionTitlePlaceholder}
                    value={newDecTitle}
                    onChange={(e) => setNewDecTitle(e.target.value)}
                  />
                </div>
                <div className="noo-field">
                  <label>结论与依据</label>
                  <textarea
                    className="noo-textarea"
                    rows={2}
                    placeholder="写清核心判断与前提条件，方便到期回访复盘…"
                    value={newDecVerdict}
                    onChange={(e) => setNewDecVerdict(e.target.value)}
                  />
                </div>
                <div className="noo-field">
                  <label>回访周期</label>
                  <div className="noo-review-days-picker" role="group" aria-label="回访周期">
                    {[7, 14, 30].map((d) => (
                      <button
                        key={d}
                        type="button"
                        className={`noo-day-pill${newDecReviewDays === d ? ' is-active' : ''}`}
                        onClick={() => setNewDecReviewDays(d)}
                      >
                        {d}天
                      </button>
                    ))}
                  </div>
                </div>
                {overview.principles.length > 0 && (
                  <div className="noo-field">
                    <label>关联原则（可选，回访时将自动校准其权重）</label>
                    <div className="noo-quick-prompts">
                      {overview.principles.slice(0, 8).map((p) => {
                        const selected = newDecPrincipleIds.includes(p.id)
                        return (
                          <button
                            key={p.id}
                            type="button"
                            className={`noo-chip-btn${selected ? ' is-selected' : ''}`}
                            aria-pressed={selected}
                            onClick={() => setNewDecPrincipleIds((cur) => toggleIdInList(cur, p.id))}
                          >
                            {selected ? '✓ ' : ''}{p.title}
                          </button>
                        )
                      })}
                    </div>
                  </div>
                )}
                {overview.entities.filter((e) => !e.is_self).length > 0 && (
                  <div className="noo-field">
                    <label>关联节点（可选）</label>
                    <div className="noo-quick-prompts">
                      {overview.entities
                        .filter((e) => !e.is_self)
                        .slice(0, 10)
                        .map((e) => {
                          const selected = newDecEntityIds.includes(e.id)
                          return (
                            <button
                              key={e.id}
                              type="button"
                              className={`noo-chip-btn${selected ? ' is-selected' : ''}`}
                              aria-pressed={selected}
                              onClick={() => setNewDecEntityIds((cur) => toggleIdInList(cur, e.id))}
                            >
                              {selected ? '✓ ' : ''}{e.name}
                            </button>
                          )
                        })}
                    </div>
                  </div>
                )}
                <div style={{ display: 'flex', justifyContent: 'flex-end', gap: 8 }}>
                  <button
                    type="button"
                    className="noo-btn noo-btn-ghost noo-btn-sm"
                    onClick={() => setShowNewDecisionForm(false)}
                  >
                    取消
                  </button>
                  <button
                    type="button"
                    className="noo-btn noo-btn-primary noo-btn-sm"
                    disabled={decisionLoading || !newDecTitle.trim() || !newDecVerdict.trim()}
                    onClick={() => {
                      onCreateDecision({
                        realm_id: activeRealmId || newDecRealmId,
                        title: newDecTitle.trim(),
                        verdict: newDecVerdict.trim(),
                        linked_principle_ids: newDecPrincipleIds,
                        linked_entity_ids: newDecEntityIds,
                        review_days: newDecReviewDays,
                      })
                      setNewDecTitle('')
                      setNewDecVerdict('')
                      setNewDecPrincipleIds([])
                      setNewDecEntityIds([])
                      setShowNewDecisionForm(false)
                    }}
                  >
                    {decisionLoading ? '保存中…' : '保存并设回访'}
                  </button>
                </div>
              </section>
            )}

            <DecisionJournalDrawer
              variant="panel"
              data={decisionsData}
              calibrating={calibratingDecision}
              realmKind={realmKind}
              focusedDecisionId={focusedDecisionId}
              onCalibrate={(id, outcome, lesson) => onCalibrateDecision?.(id, outcome, lesson)}
              onOpenNewDecision={() => setShowNewDecisionForm((v) => !v)}
            />
          </div>
        )}

        {/* Council Mode Output */}
        {subMode === 'council' && displayRun && (
          <>
            {displayRun.security_blocked_external && displayRun.security_warning && (
              <div className="noo-guard-banner" role="status">
                <IconShieldLock size={16} />
                <div style={{ flex: 1, minWidth: 0 }}>{displayRun.security_warning}</div>
                <button
                  type="button"
                  className="noo-btn noo-btn-ghost noo-btn-sm"
                  disabled={councilLoading}
                  onClick={() => onDeliberate({ allowExternalLLM: true })}
                >
                  仍用外部模型推演
                </button>
              </div>
            )}

            {/* 3 Parallel Debate Cards */}
            <div className="noo-council-seats-grid" role="region" aria-label="多视角分析">
              {displayRun.seats.map((seat) => {
                const iconName = SEAT_SKEUO_ICON[seat.role] || 'approval-strict'
                const seatTitle =
                  realmKind === 'work'
                    ? seat.title
                    : !seat.title || DEFAULT_WORK_SEAT_TITLES.has(seat.title)
                      ? blueprint.councilSeatTitles[seat.role] || seat.title
                      : seat.title
                return (
                  <article
                    key={seat.role}
                    className={`noo-card noo-seat-card is-${seat.accent}`}
                  >
                    <div className="noo-seat-head">
                      <div className="noo-seat-title-wrap">
                        <SkeuoIcon name={iconName} size={24} style={{ flexShrink: 0 }} />
                        <h3 className="noo-seat-title">{seatTitle}</h3>
                      </div>
                      <span className={`noo-stance-pill is-${seat.accent}`}>{seat.stance}</span>
                    </div>
                    <ul className="noo-seat-points">
                      {seat.points.map((pt, idx) => (
                        <li key={idx}>{pt}</li>
                      ))}
                    </ul>
                    {((seat.cited_principles && seat.cited_principles.length > 0) ||
                      (seat.cited_entities && seat.cited_entities.length > 0)) && (
                      <div className="noo-seat-tags">
                        {seat.cited_principles?.slice(0, 2).map((p) => (
                          <span key={p} className="noo-mini-tag">
                            原则：{p}
                          </span>
                        ))}
                        {seat.cited_entities?.slice(0, 2).map((e) => (
                          <span key={e} className="noo-mini-tag">
                            关联：{e}
                          </span>
                        ))}
                      </div>
                    )}
                  </article>
                )
              })}
            </div>

            {/* Bottom Convergence Card: Decision Summary */}
            <section className="noo-card noo-matrix-card" aria-label="决策建议">
              <div className="noo-matrix-header">
                <h3 className="noo-card-title">决策建议</h3>
                {displayRun.decision_id && (
                  <span className="noo-badge is-teal">
                    <IconCheck size={12} />
                    已记录决策并设回访
                  </span>
                )}
              </div>

              <div className="noo-matrix-verdict">{displayRun.matrix.verdict}</div>

              <div className="noo-matrix-grid">
                {/* Left: Alignment Dial + Checklist */}
                <div className="noo-matrix-left">
                  <div className="noo-alignment-dial" aria-label={`原则吻合度 ${alignment}%`}>
                    <svg viewBox="0 0 120 120" width="112" height="112">
                      {Array.from({ length: tickCount }).map((_, idx) => {
                        const angle = (idx / tickCount) * 360 - 90
                        const rad = (angle * Math.PI) / 180
                        const r1 = 46
                        const r2 = 54
                        const x1 = 60 + r1 * Math.cos(rad)
                        const y1 = 60 + r1 * Math.sin(rad)
                        const x2 = 60 + r2 * Math.cos(rad)
                        const y2 = 60 + r2 * Math.sin(rad)
                        const active = idx < filledTicks
                        return (
                          <line
                            key={idx}
                            x1={x1}
                            y1={y1}
                            x2={x2}
                            y2={y2}
                            stroke={active ? 'var(--noo-orange)' : 'var(--noo-hairline)'}
                            strokeWidth={active ? 2.4 : 1.5}
                            strokeLinecap="round"
                          />
                        )
                      })}
                      <text x="60" y="51" textAnchor="middle" className="noo-dial-sub">
                        原则吻合
                      </text>
                      <text x="60" y="74" textAnchor="middle" className="noo-dial-num">
                        {alignment}%
                      </text>
                    </svg>
                  </div>

                  <ul className="noo-matrix-checklist">
                    {displayRun.matrix.checklist.map((item, idx) => (
                      <li key={idx}>
                        <span className="noo-check-dot">
                          <IconCheck size={12} />
                        </span>
                        <span>{item}</span>
                      </li>
                    ))}
                  </ul>
                </div>

                {/* Right: Ready-to-Use Conclusion + Formal Decision Commit */}
                <div className="noo-matrix-right">
                  <div className="noo-script-box">
                    <div className="noo-script-label">{blueprint.councilConclusionLabel}</div>
                    <p className="noo-script-text">{displayRun.matrix.ready_script}</p>
                  </div>

                  <div className="noo-matrix-actions">
                    <div className="noo-review-days-picker" role="group" aria-label="回访周期">
                      {[7, 14, 30].map((d) => (
                        <button
                          key={d}
                          type="button"
                          className={`noo-day-pill${reviewDays === d ? ' is-active' : ''}`}
                          onClick={() => setReviewDays(d)}
                        >
                          {d}天
                        </button>
                      ))}
                    </div>
                    <button
                      type="button"
                      className="noo-btn noo-btn-primary"
                      disabled={decisionLoading || Boolean(displayRun.decision_id)}
                      onClick={() => onCommitDecision(displayRun, reviewDays)}
                    >
                      <IconCheck size={15} />
                      {displayRun.decision_id
                        ? '已存档'
                        : `记录决策并设 ${reviewDays} 天回访`}
                    </button>
                    <button
                      type="button"
                      className="noo-btn noo-btn-ghost"
                      onClick={() => onCopyScript(displayRun.matrix.ready_script, blueprint.councilConclusionLabel)}
                    >
                      <IconCopy size={14} />
                      {blueprint.councilCopyLabel}
                    </button>
                    {avatarPluginEnabled && (
                      <button
                        type="button"
                        className="noo-btn noo-btn-cobalt-outline"
                        onClick={() => onDispatchToSteward(displayRun)}
                      >
                        <IconSend size={14} />
                        交由识海跟进
                      </button>
                    )}
                  </div>
                </div>
              </div>
            </section>
          </>
        )}

        {/* Empty Council State */}
        {subMode === 'council' && !displayRun && (
          <div className="noo-card noo-empty-council">
            <IconGavel size={28} stroke={1.6} />
            <div>{blueprint.councilEmptyHint}</div>
          </div>
        )}

        {/* Recent Deliberation History */}
        {subMode === 'council' && historyRuns.length > 1 && (
          <section className="noo-card noo-council-history">
            <h4 className="noo-card-subtitle">近期推演记录</h4>
            <div className="noo-history-list">
              {historyRuns.slice(0, 6).map((run) => (
                <button
                  key={run.id}
                  type="button"
                  className={`noo-history-row${displayRun?.id === run.id ? ' is-selected' : ''}`}
                  onClick={() => onSelectRun(run)}
                >
                  <span className="noo-history-q">{run.prompt}</span>
                  <span className="noo-history-meta">
                    {run.decision_id ? '已存档 · ' : ''}
                    吻合 {run.matrix.alignment_score}% · {run.created_at.slice(5, 10)}
                  </span>
                </button>
              ))}
            </div>
          </section>
        )}
      </div>
    </div>
  )
}
