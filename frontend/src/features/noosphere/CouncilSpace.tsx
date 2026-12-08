import {
  IconBrandTelegram,
  IconCheck,
  IconCopy,
  IconFeather,
  IconGavel,
  IconPlus,
  IconSend,
  IconShieldLock,
  IconSparkles,
  IconTrash,
} from '@tabler/icons-react'
import { useState } from 'react'
import { SkeuoIcon, type SkeuoIconName } from '../../components/SkeuoIcon'
import type {
  NoosphereCouncilRun,
  NoosphereGhostwriteRequest,
  NoosphereGhostwriteResponse,
  NoosphereMirrorResponse,
  NoosphereOverviewResponse,
  NoosphereStyleDNAProfile,
} from '../../api/client'
import { MarkdownContent } from '../../components/MarkdownContent'

interface CouncilSpaceProps {
  overview: NoosphereOverviewResponse
  activeRealmId: string
  prompt: string
  onPromptChange: (val: string) => void
  currentRun: NoosphereCouncilRun | null
  historyRuns: NoosphereCouncilRun[]
  onSelectRun: (run: NoosphereCouncilRun) => void
  councilLoading: boolean
  onDeliberate: (opts?: { mode?: 'llm' | 'local'; allowExternalLLM?: boolean }) => void
  // Quick Mirror sub-mode
  mirrorResult: NoosphereMirrorResponse | null
  mirrorLoading: boolean
  onRunMirror: (prompt: string, saveAsMemory?: boolean, allowExternalLLM?: boolean) => void
  // V4 Engine 5: Counterparty-Aware Style DNA Ghostwriting
  styleDNA?: NoosphereStyleDNAProfile
  ghostwriteResult?: NoosphereGhostwriteResponse | null
  ghostwriteLoading?: boolean
  onDraftGhostwrite?: (req: NoosphereGhostwriteRequest) => void
  onAddVoiceSample?: (payload: {
    target_entity_id?: string
    target_name?: string
    audience_role?: 'familiar' | 'leadership' | 'vendor' | 'team' | 'peer'
    channel?: string
    sample_text: string
    note?: string
  }) => void
  addingVoiceSample?: boolean
  onDeleteVoiceSample?: (id: string) => void
  // Action hooks from 《本尊拍板矩阵》
  decisionLoading: boolean
  onCommitDecision: (run: NoosphereCouncilRun, reviewDays: number) => void
  onCopyScript: (script: string) => void
  onDispatchToSteward: (run: NoosphereCouncilRun) => void
}

const SEAT_SKEUO_ICON: Record<string, SkeuoIconName> = {
  guardian: 'approval-strict',
  pragmatist: 'learning',
  devil_advocate: 'target',
}

export function CouncilSpace({
  overview,
  activeRealmId,
  prompt,
  onPromptChange,
  currentRun,
  historyRuns,
  onSelectRun,
  councilLoading,
  onDeliberate,
  mirrorResult,
  mirrorLoading,
  onRunMirror,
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
  const [subMode, setSubMode] = useState<'council' | 'mirror' | 'ghostwrite'>('council')
  const [reviewDays, setReviewDays] = useState<number>(14)
  const [gwEntityId, setGwEntityId] = useState('')
  const [gwTargetName, setGwTargetName] = useState('')
  const [gwRole, setGwRole] = useState<'auto' | 'familiar' | 'leadership' | 'vendor' | 'team' | 'peer'>('auto')
  const [gwChannel, setGwChannel] = useState<'wechat' | 'dingtalk' | 'email' | 'meeting'>('wechat')
  const [gwIntent, setGwIntent] = useState('')
  const [showSampleForm, setShowSampleForm] = useState(false)
  const [sampleText, setSampleText] = useState('')
  const [sampleRole, setSampleRole] = useState<'familiar' | 'team' | 'leadership' | 'vendor' | 'peer'>('familiar')

  const activeRealm = overview.realms.find((r) => r.id === activeRealmId)
  const displayRun = currentRun || historyRuns[0] || null

  const quickDilemmas = [
    '可信数据空间试点是否接受厂商先上线演示、后补安全审计的折中方案？',
    '面对跨部门临时插队需求，如何在守住核心里程碑的同时稳妥回应？',
    '这个季度的系统改造是先做最小可用闭环，还是先推全量架构升级？',
  ]

  const alignment = displayRun?.matrix?.alignment_score ?? 90
  const tickCount = 36
  const filledTicks = Math.round((alignment / 100) * tickCount)

  return (
    <div className="noo-space-scroll">
      <div className="noo-space-inner noo-council-wrap">
        {/* Header Row */}
        <div className="noo-council-head">
          <div>
            <h2 className="noo-section-h2" style={{ display: 'flex', alignItems: 'center', gap: 9 }}>
              <SkeuoIcon name="brain" size={26} />
              决策推演
            </h2>
            <p className="noo-section-sub">
              结合个人底线、识海脉络与历史先例，从多立场推演并沉淀可执行结论。
            </p>
          </div>
          <div className="noo-council-mode-switch" role="tablist" aria-label="推演与拟稿模式切换">
            <button
              type="button"
              role="tab"
              aria-selected={subMode === 'council'}
              className={`noo-mode-pill${subMode === 'council' ? ' is-active' : ''}`}
              onClick={() => setSubMode('council')}
            >
              <SkeuoIcon name="multi-review" size={16} />
              多视角推演
            </button>
            <button
              type="button"
              role="tab"
              aria-selected={subMode === 'mirror'}
              className={`noo-mode-pill${subMode === 'mirror' ? ' is-active' : ''}`}
              onClick={() => setSubMode('mirror')}
            >
              <SkeuoIcon name="sparkle" size={16} />
              快速推演
            </button>
            <button
              type="button"
              role="tab"
              aria-selected={subMode === 'ghostwrite'}
              className={`noo-mode-pill${subMode === 'ghostwrite' ? ' is-active' : ''}`}
              onClick={() => setSubMode('ghostwrite')}
            >
              <SkeuoIcon name="edit" size={16} />
              按对象拟稿
            </button>
          </div>
        </div>

        {/* Question Bar Card (Council & Mirror modes) */}
        {subMode !== 'ghostwrite' && (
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
              {displayRun && subMode === 'council' && (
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
            placeholder="输入待决策事项、方案取舍或对外口径…（Ctrl+Enter 立即推演）"
            value={prompt}
            onChange={(e) => onPromptChange(e.target.value)}
            onKeyDown={(e) => {
              if ((e.ctrlKey || e.metaKey) && e.key === 'Enter' && prompt.trim()) {
                e.preventDefault()
                if (subMode === 'council') onDeliberate()
                else onRunMirror(prompt.trim(), false)
              }
            }}
          />
          <div className="noo-council-prompt-foot">
            <div className="noo-quick-prompts">
              {quickDilemmas.slice(0, 2).map((q) => (
                <button
                  key={q}
                  type="button"
                  className="noo-chip-btn"
                  onClick={() => onPromptChange(q)}
                >
                  {q.slice(0, 24)}…
                </button>
              ))}
            </div>
            <div className="noo-council-actions">
              {subMode === 'council' ? (
                <>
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
                </>
              ) : (
                <>
                  <button
                    type="button"
                    className="noo-btn noo-btn-ghost"
                    disabled={mirrorLoading || !prompt.trim()}
                    onClick={() => onRunMirror(prompt.trim(), true)}
                  >
                    推演并记录
                  </button>
                  <button
                    type="button"
                    className="noo-btn noo-btn-primary"
                    disabled={mirrorLoading || !prompt.trim()}
                    onClick={() => onRunMirror(prompt.trim(), false)}
                  >
                    <IconSparkles size={15} />
                    {mirrorLoading ? '推演中…' : '按原则推演'}
                  </button>
                </>
              )}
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
              <div style={{ display: 'flex', alignItems: 'center', gap: 8 }}>
                {styleDNA && (
                  <span className="noo-muted-xs">
                    已采样 {styleDNA.sampled_utterances} 条发言 · {styleDNA.voice_samples?.length || 0} 条原话范本 · 均句 {styleDNA.avg_sentence_chars} 字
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
              <div className="noo-voice-sample-form">
                <div className="noo-v4-order-grid">
                  <input
                    className="noo-input"
                    placeholder="发给谁（可选，如：万亚磊）"
                    value={gwTargetName}
                    onChange={(e) => setGwTargetName(e.target.value)}
                  />
                  <select
                    className="noo-select"
                    aria-label="范本语气档位"
                    value={sampleRole}
                    onChange={(e) => setSampleRole(e.target.value as typeof sampleRole)}
                  >
                    <option value="familiar">熟人 / 口语直给</option>
                    <option value="team">团队内部 / 执行伙伴</option>
                    <option value="peer">跨组平级协同</option>
                    <option value="leadership">对上级 / 决策层</option>
                    <option value="vendor">对厂商 / 外部合作方</option>
                  </select>
                </div>
                <textarea
                  className="noo-textarea"
                  rows={2}
                  placeholder="贴一条你真实发过的微信/钉钉原话，识海会自动学习你的口吻并校准该对象的亲疏档位…"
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
                        target_entity_id: gwEntityId || undefined,
                        target_name: gwTargetName.trim() || undefined,
                        audience_role: sampleRole,
                        channel: gwChannel,
                        sample_text: sampleText.trim(),
                      })
                      setSampleText('')
                      setShowSampleForm(false)
                    }}
                  >
                    {addingVoiceSample ? '保存中…' : '保存范本'}
                  </button>
                </div>
              </div>
            )}

            {styleDNA && styleDNA.voice_samples && styleDNA.voice_samples.length > 0 && (
              <div className="noo-voice-samples-strip">
                {styleDNA.voice_samples.slice(0, 3).map((s) => (
                  <div key={s.id} className="noo-voice-sample-chip">
                    <span className="noo-mini-tag">{s.target_name || s.audience_role}</span>
                    <span className="noo-voice-sample-text">{s.sample_text}</span>
                    {onDeleteVoiceSample && (
                      <button
                        type="button"
                        className="noo-icon-btn"
                        aria-label="删除原话范本"
                        onClick={() => onDeleteVoiceSample(s.id)}
                      >
                        <IconTrash size={11} />
                      </button>
                    )}
                  </div>
                ))}
              </div>
            )}

            {styleDNA && (
              <div className="noo-v4-dna-strip">
                <div className="noo-v4-dna-core">{styleDNA.core_style}</div>
                <div className="noo-v4-dna-tags">
                  {styleDNA.signature_phrases.slice(0, 5).map((ph) => (
                    <span key={ph} className="noo-mini-tag">常用表达：{ph}</span>
                  ))}
                  <span className="noo-mini-tag is-warn">
                    过滤套话：{styleDNA.forbidden_cliches.slice(0, 4).join(' / ')}
                  </span>
                </div>
              </div>
            )}

            <div className="noo-v4-gw-grid">
              <div className="noo-field">
                <label>发给谁（自动关联识海人物/厂商与未闭环承诺）</label>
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
                        {e.name}（{e.kind === 'org' ? '厂商/组织' : '人物'}）
                      </option>
                    ))}
                </select>
              </div>
              <div className="noo-field">
                <label>对象称呼（可微调）</label>
                <input
                  className="noo-input"
                  placeholder="例如：刘总 / 滴普项目经理"
                  value={gwTargetName}
                  onChange={(e) => setGwTargetName(e.target.value)}
                />
              </div>
              <div className="noo-field">
                <label>对方角色（默认按识海自动识别）</label>
                <select
                  className="noo-select"
                  value={gwRole}
                  onChange={(e) => setGwRole(e.target.value as typeof gwRole)}
                >
                  <option value="auto">自动识别</option>
                  <option value="familiar">熟人 / 口语直给</option>
                  <option value="leadership">对上级 / 决策层</option>
                  <option value="vendor">对厂商 / 外部合作方</option>
                  <option value="team">对团队 / 执行伙伴</option>
                  <option value="peer">对跨部门平级协同</option>
                </select>
              </div>
              <div className="noo-field">
                <label>发送渠道</label>
                <select
                  className="noo-select"
                  value={gwChannel}
                  onChange={(e) => setGwChannel(e.target.value as typeof gwChannel)}
                >
                  <option value="wechat">微信消息</option>
                  <option value="dingtalk">钉钉消息</option>
                  <option value="email">正式邮件</option>
                  <option value="meeting">会议口头发言</option>
                </select>
              </div>
            </div>

            <div className="noo-field">
              <label>核心意图（一句大白话就行）</label>
              <textarea
                className="noo-textarea"
                rows={2}
                placeholder="例如：催滴普科技这周五前把数据管理二开测试报告交上来，否则验收节点顺延"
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
                    realm_id: activeRealmId || 'realm_work',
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
                生成并推送微信/钉钉
              </button>
              <button
                type="button"
                className="noo-btn noo-btn-primary"
                disabled={ghostwriteLoading || !gwIntent.trim() || !onDraftGhostwrite}
                onClick={() =>
                  onDraftGhostwrite?.({
                    realm_id: activeRealmId || 'realm_work',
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
                  <span className="noo-badge is-cobalt">{ghostwriteResult.role_label}</span>
                  {ghostwriteResult.context_signals.map((sig, i) => (
                    <span key={i} className="noo-mini-tag">{sig}</span>
                  ))}
                  {ghostwriteResult.im_pushed && (
                    <span className="noo-badge is-teal">已推送 IM</span>
                  )}
                </div>

                {ghostwriteResult.matched_samples && ghostwriteResult.matched_samples.length > 0 && (
                  <div className="noo-voice-samples-strip" style={{ marginTop: 8 }}>
                    {ghostwriteResult.matched_samples.map((s) => (
                      <div key={s.id} className="noo-voice-sample-chip">
                        <span className="noo-mini-tag">参考原话 · {s.target_name || s.audience_role}</span>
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
                          onClick={() => onCopyScript(v.content)}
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
                return (
                  <article
                    key={seat.role}
                    className={`noo-card noo-seat-card is-${seat.accent}`}
                  >
                    <div className="noo-seat-head">
                      <div className="noo-seat-title-wrap">
                        <SkeuoIcon name={iconName} size={24} style={{ flexShrink: 0 }} />
                        <h3 className="noo-seat-title">{seat.title}</h3>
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

                {/* Right: Ready-to-Send Script + Formal Decision Commit */}
                <div className="noo-matrix-right">
                  <div className="noo-script-box">
                    <div className="noo-script-label">建议口径</div>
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
                      onClick={() => onCopyScript(displayRun.matrix.ready_script)}
                    >
                      <IconCopy size={14} />
                      复制口径
                    </button>
                    <button
                      type="button"
                      className="noo-btn noo-btn-cobalt-outline"
                      onClick={() => onDispatchToSteward(displayRun)}
                    >
                      <IconSend size={14} />
                      交由化身跟进
                    </button>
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
            <div>输入待定议题，从底线、务实推进与反方质疑三个视角展开分析。</div>
          </div>
        )}

        {/* Quick Mirror Mode Output */}
        {subMode === 'mirror' && mirrorResult && (
          <section className="noo-card noo-mirror-output-card">
            {mirrorResult.security_blocked_external && mirrorResult.security_warning && (
              <div className="noo-guard-banner" style={{ marginBottom: 12 }}>
                <IconShieldLock size={15} />
                <span style={{ flex: 1 }}>{mirrorResult.security_warning}</span>
                <button
                  type="button"
                  className="noo-btn noo-btn-ghost noo-btn-sm"
                  onClick={() => onRunMirror(prompt.trim(), false, true)}
                >
                  仍用外部模型
                </button>
              </div>
            )}
            <MarkdownContent value={mirrorResult.answer} />
          </section>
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
