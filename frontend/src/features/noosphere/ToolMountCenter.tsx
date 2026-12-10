import { IconBolt, IconPlus, IconTrash } from '@tabler/icons-react'
import { useEffect, useId, useMemo, useRef, useState, type FormEvent } from 'react'
import type {
  NoosphereConnectorInfo,
  NoosphereRealm,
  NoosphereToolMount,
} from '../../api/client'
import { SkeuoIcon } from '../../components/SkeuoIcon'
import { resolveConnectorIcon } from './connectorIcons'
import './toolMountCenter.css'

export interface ToolMountCenterProps {
  realmId: string
  realmName?: string
  realms?: NoosphereRealm[]
  mounts: NoosphereToolMount[]
  connectors: NoosphereConnectorInfo[]
  connectorsLoading?: boolean
  savingMountId?: string | null
  deletingMountId?: string | null
  highlightMountId?: string | null
  onOpenAddPanel?: () => void
  onUpsertMount: (
    payload: Partial<NoosphereToolMount> & { connector_id: string },
  ) => void | Promise<unknown>
  onDeleteMount: (mountId: string) => void | Promise<unknown>
}

const EMPTY_REALMS: NoosphereRealm[] = []

export function ToolMountCenter({
  realmId,
  realmName,
  realms = EMPTY_REALMS,
  mounts,
  connectors,
  connectorsLoading = false,
  savingMountId = null,
  deletingMountId = null,
  highlightMountId = null,
  onOpenAddPanel,
  onUpsertMount,
  onDeleteMount,
}: ToolMountCenterProps) {
  const idPrefix = useId()
  const [showAddPanel, setShowAddPanel] = useState(false)
  const [selectedConnectorId, setSelectedConnectorId] = useState('')
  const [selectedResourceId, setSelectedResourceId] = useState('*')
  const [selectedSubtypeId, setSelectedSubtypeId] = useState('')
  const [newReasoningTier, setNewReasoningTier] = useState<'fast' | 'flagship'>('fast')
  const [newAutonomyMode, setNewAutonomyMode] = useState<'manual' | 'auto_high_confidence'>('manual')
  const [newAutoMinConfidencePct, setNewAutoMinConfidencePct] = useState(90)
  const [newNotifyIM, setNewNotifyIM] = useState(true)
  const [newPlaybookHint, setNewPlaybookHint] = useState('')
  const [pickedRealmId, setPickedRealmId] = useState('')
  const [confirmDeleteState, setConfirmDeleteState] = useState<{ realmId: string; mountId: string } | null>(null)
  const [submittingNew, setSubmittingNew] = useState(false)

  const itemRefs = useRef<Record<string, HTMLDivElement | null>>({})

  const firstRealmId = realms[0]?.id || 'realm_work'
  const confirmDeleteId =
    confirmDeleteState && confirmDeleteState.realmId === realmId ? confirmDeleteState.mountId : null
  const targetRealmId =
    realmId || (pickedRealmId && realms.some((r) => r.id === pickedRealmId) ? pickedRealmId : firstRealmId)

  const effectiveConnectorId = useMemo(() => {
    if (selectedConnectorId && connectors.some((c) => c.id === selectedConnectorId)) {
      return selectedConnectorId
    }
    const preferred = connectors.find((c) => c.available) || connectors[0]
    return preferred?.id || ''
  }, [connectors, selectedConnectorId])

  // Scroll highlighted mount into view when deep-linked from a DecisionCard
  useEffect(() => {
    if (!highlightMountId) return
    const el = itemRefs.current[highlightMountId]
    if (el) {
      el.scrollIntoView?.({ behavior: 'smooth', block: 'center' })
    }
  }, [highlightMountId])

  const selectedConnector = useMemo(
    () => connectors.find((c) => c.id === effectiveConnectorId) || null,
    [connectors, effectiveConnectorId],
  )
  const selectedResource = useMemo(
    () =>
      selectedConnector && selectedResourceId !== '*'
        ? selectedConnector.resources.find((r) => r.id === selectedResourceId) || null
        : null,
    [selectedConnector, selectedResourceId],
  )
  const availableSubtypes = selectedResource?.subtypes || []

  const enabledCount = mounts.filter((m) => m.enabled).length
  const realmMap = useMemo(() => {
    const map = new Map<string, NoosphereRealm>()
    for (const r of realms) map.set(r.id, r)
    return map
  }, [realms])

  const handleToggleAddPanel = () => {
    setShowAddPanel((prev) => {
      const next = !prev
      if (next) onOpenAddPanel?.()
      return next
    })
  }

  const handleSelectConnector = (connector: NoosphereConnectorInfo) => {
    setSelectedConnectorId(connector.id)
    setSelectedResourceId('*')
    setSelectedSubtypeId('')
  }

  const handleSelectResource = (nextResId: string) => {
    setSelectedResourceId(nextResId)
    setSelectedSubtypeId('')
  }

  const handleCreateMount = async (event: FormEvent<HTMLFormElement>) => {
    event.preventDefault()
    if (!selectedConnector || submittingNew) return
    const resolvedSubtype = availableSubtypes.find((s) => s.id === selectedSubtypeId)
    const effectiveRealmId = realmId || targetRealmId || 'realm_work'
    setSubmittingNew(true)
    try {
      await onUpsertMount({
        realm_id: effectiveRealmId,
        connector_id: selectedConnector.id,
        connector_name: selectedConnector.name,
        resource_id: selectedResourceId || '*',
        resource_name: selectedResource ? selectedResource.name : '全部',
        subtype_id: resolvedSubtype?.id || '',
        subtype_name: resolvedSubtype?.name || '',
        enabled: true,
        reasoning_tier: newReasoningTier,
        escalate_to_flagship: newReasoningTier === 'fast',
        autonomy_mode: newAutonomyMode,
        auto_min_confidence: Number((newAutoMinConfidencePct / 100).toFixed(2)),
        notify_im: newNotifyIM,
        playbook_hint: newPlaybookHint.trim() || undefined,
      })
      setShowAddPanel(false)
      setNewPlaybookHint('')
      setSelectedResourceId('*')
      setSelectedSubtypeId('')
    } finally {
      setSubmittingNew(false)
    }
  }

  const submitLabel = realmId
    ? '挂载到当前域'
    : `挂载到「${realmMap.get(targetRealmId)?.name || '所选域'}」`

  return (
    <section
      className="noo-card noo-tmc-card"
      aria-label="工具挂载中心"
      data-testid="tool-mount-center"
    >
      <div className="noo-card-head-row">
        <div style={{ display: 'flex', alignItems: 'center', gap: 8 }}>
          <SkeuoIcon name="plug" size={22} />
          <h3 className="noo-card-title">
            工具挂载中心 ({enabledCount}/{mounts.length})
          </h3>
        </div>
        <button
          type="button"
          className="noo-btn noo-btn-cobalt-outline noo-btn-xs"
          aria-expanded={showAddPanel}
          aria-controls={`${idPrefix}-add-panel`}
          onClick={handleToggleAddPanel}
          data-testid="tmc-add-mount-btn"
        >
          <IconPlus size={13} aria-hidden="true" />
          {showAddPanel ? '收起面板' : '挂载新工具'}
        </button>
      </div>

      {/* Inline Add Mount Form */}
      {showAddPanel && (
        <form
          id={`${idPrefix}-add-panel`}
          className="noo-tmc-add-form"
          aria-labelledby={`${idPrefix}-add-heading`}
          onSubmit={(e) => void handleCreateMount(e)}
          data-testid="tmc-add-panel"
        >
          <h4 id={`${idPrefix}-add-heading`} className="noo-tmc-form-heading">
            选择要接入{realmName ? `「${realmName}」` : '当前域'}的工具能力
          </h4>

          {connectorsLoading && connectors.length === 0 ? (
            <div className="noo-calm-inline">正在读取可用工具连接器…</div>
          ) : connectors.length === 0 ? (
            <div className="noo-calm-inline">当前未发现已注册的工具连接器。</div>
          ) : (
            <div className="noo-tmc-connector-grid" role="group" aria-label="可用工具连接器">
              {connectors.map((conn) => {
                const selected = conn.id === effectiveConnectorId
                const iconName = resolveConnectorIcon(conn.id, conn.icon)
                return (
                  <button
                    key={conn.id}
                    type="button"
                    aria-pressed={selected}
                    className={`noo-tmc-connector-btn${conn.available ? '' : ' is-unavailable'}`}
                    onClick={() => handleSelectConnector(conn)}
                    data-testid={`tmc-connector-${conn.id}`}
                  >
                    <div className="noo-tmc-connector-top">
                      <span className="noo-tmc-connector-name-wrap">
                        <SkeuoIcon name={iconName} size={16} aria-hidden="true" />
                        <span>{conn.name}</span>
                      </span>
                      <span className={`noo-tmc-avail-pill ${conn.available ? 'is-ready' : 'is-off'}`}>
                        {conn.available ? '已就绪' : '未就绪'}
                      </span>
                    </div>
                    {conn.description && (
                      <span className="noo-tmc-connector-desc">{conn.description}</span>
                    )}
                  </button>
                )
              })}
            </div>
          )}

          {selectedConnector && !selectedConnector.available && selectedConnector.unavailable_reason && (
            <div className="noo-tmc-unavail-note" role="status">
              {selectedConnector.name}暂未就绪：{selectedConnector.unavailable_reason}（仍可预先挂载，就绪后自动生效）
            </div>
          )}

          {selectedConnector && (
            <>
              <div className="noo-tmc-form-grid">
                {!realmId && realms.length > 0 && (
                  <div className="noo-tmc-ctrl-field">
                    <label className="noo-tmc-ctrl-label" htmlFor={`${idPrefix}-new-realm`}>
                      目标领域
                    </label>
                    <select
                      id={`${idPrefix}-new-realm`}
                      name="realm_id"
                      className="noo-tmc-select"
                      value={targetRealmId}
                      onChange={(e) => setPickedRealmId(e.target.value)}
                    >
                      {realms.filter((r) => !r.archived).map((rm) => (
                        <option key={rm.id} value={rm.id}>
                          {rm.name}
                        </option>
                      ))}
                    </select>
                  </div>
                )}

                <div className="noo-tmc-ctrl-field">
                  <label className="noo-tmc-ctrl-label" htmlFor={`${idPrefix}-new-resource`}>
                    监听资源范围
                  </label>
                  <select
                    id={`${idPrefix}-new-resource`}
                    name="resource_id"
                    className="noo-tmc-select"
                    value={selectedResourceId}
                    onChange={(e) => handleSelectResource(e.target.value)}
                  >
                    <option value="*">全部（自动覆盖全部资源）</option>
                    {selectedConnector.resources.map((res) => (
                      <option key={res.id} value={res.id}>
                        {res.name}
                      </option>
                    ))}
                  </select>
                </div>

                {availableSubtypes.length > 0 && (
                  <div className="noo-tmc-ctrl-field">
                    <label className="noo-tmc-ctrl-label" htmlFor={`${idPrefix}-new-subtype`}>
                      业务子类型筛选（可选）
                    </label>
                    <select
                      id={`${idPrefix}-new-subtype`}
                      name="subtype_id"
                      className="noo-tmc-select"
                      value={selectedSubtypeId}
                      onChange={(e) => setSelectedSubtypeId(e.target.value)}
                    >
                      <option value="">全部子类型</option>
                      {availableSubtypes.map((st) => (
                        <option key={st.id} value={st.id}>
                          {st.name}
                        </option>
                      ))}
                    </select>
                  </div>
                )}

                <div className="noo-tmc-ctrl-field">
                  <label className="noo-tmc-ctrl-label" htmlFor={`${idPrefix}-new-tier`}>
                    研判模型档位
                  </label>
                  <select
                    id={`${idPrefix}-new-tier`}
                    name="reasoning_tier"
                    className="noo-tmc-select"
                    value={newReasoningTier}
                    onChange={(e) =>
                      setNewReasoningTier(e.target.value === 'flagship' ? 'flagship' : 'fast')
                    }
                  >
                    <option value="fast">快速初判 + 不确定升级</option>
                    <option value="flagship">主力 Agent 研判</option>
                  </select>
                </div>

                <div className="noo-tmc-ctrl-field">
                  <label className="noo-tmc-ctrl-label" htmlFor={`${idPrefix}-new-autonomy`}>
                    执行托管模式
                  </label>
                  <select
                    id={`${idPrefix}-new-autonomy`}
                    name="autonomy_mode"
                    className="noo-tmc-select"
                    value={newAutonomyMode}
                    onChange={(e) =>
                      setNewAutonomyMode(
                        e.target.value === 'auto_high_confidence'
                          ? 'auto_high_confidence'
                          : 'manual',
                      )
                    }
                  >
                    <option value="manual">人工确认</option>
                    <option value="auto_high_confidence">高置信度自动托管</option>
                  </select>
                </div>
              </div>

              {newAutonomyMode === 'auto_high_confidence' && (
                <div className="noo-tmc-slider-field">
                  <label htmlFor={`${idPrefix}-new-conf`}>自动托管置信度门槛</label>
                  <input
                    id={`${idPrefix}-new-conf`}
                    name="auto_min_confidence"
                    type="range"
                    className="noo-tmc-range"
                    min={85}
                    max={99}
                    step={1}
                    value={newAutoMinConfidencePct}
                    onChange={(e) => setNewAutoMinConfidencePct(Number(e.target.value))}
                  />
                  <span className="noo-tmc-range-val">{newAutoMinConfidencePct}%</span>
                </div>
              )}

              <div className="noo-tmc-ctrl-field">
                <label className="noo-tmc-ctrl-label" htmlFor={`${idPrefix}-new-hint`}>
                  补充偏好说明（可选）
                </label>
                <input
                  id={`${idPrefix}-new-hint`}
                  name="playbook_hint"
                  type="text"
                  className="noo-input"
                  value={newPlaybookHint}
                  onChange={(e) => setNewPlaybookHint(e.target.value)}
                  placeholder="例如：优先提示高风险变更，常规项建议快速处理"
                />
              </div>

              <div className="noo-tmc-form-footer">
                <label className="noo-switch-label" htmlFor={`${idPrefix}-new-im`}>
                  <input
                    id={`${idPrefix}-new-im`}
                    name="notify_im"
                    type="checkbox"
                    className="noo-switch-input"
                    checked={newNotifyIM}
                    onChange={(e) => setNewNotifyIM(e.target.checked)}
                    {...({ switch: '' } as Record<string, unknown>)}
                  />
                  有待判断事项时同步推送 IM
                </label>

                <div style={{ display: 'flex', gap: 8 }}>
                  <button
                    type="button"
                    className="noo-btn noo-btn-ghost noo-btn-xs"
                    onClick={() => setShowAddPanel(false)}
                  >
                    取消
                  </button>
                  <button
                    type="submit"
                    className="noo-btn noo-btn-primary noo-btn-xs"
                    disabled={submittingNew || !selectedConnector}
                  >
                    {submittingNew ? '挂载中…' : submitLabel}
                  </button>
                </div>
              </div>
            </>
          )}
        </form>
      )}

      {/* Mounted Tools List */}
      {mounts.length === 0 ? (
        <div className="noo-calm-inline" data-testid="tmc-empty-state">
          当前域尚未挂载外部工具。点击右上角「挂载新工具」，把需要关注的外部渠道或能力接入本域，识海将在对话中自动呈现决策卡并持续学习你的判断标准。
        </div>
      ) : (
        <div className="noo-tmc-list">
          {mounts.map((mount) => {
            const busy = savingMountId === mount.id || deletingMountId === mount.id
            const confirmingDel = confirmDeleteId === mount.id
            const iconName = resolveConnectorIcon(mount.connector_id)
            const displayTitle = [
              mount.connector_name || mount.connector_id,
              mount.resource_name || (mount.resource_id === '*' ? '全部' : mount.resource_id),
            ]
              .filter(Boolean)
              .join(' · ')
            const stats = mount.stats
            const confidencePct = Math.max(
              85,
              Math.min(99, Math.round((mount.auto_min_confidence || 0.9) * 100)),
            )
            const mountRealm = !realmId && mount.realm_id ? realmMap.get(mount.realm_id) : null
            const subtypeStatEntries = mount.subtype_stats
              ? Object.entries(mount.subtype_stats).filter(([, st]) => st.total > 0)
              : []

            return (
              <div
                key={mount.id}
                ref={(el) => {
                  itemRefs.current[mount.id] = el
                }}
                className="noo-tmc-item-host"
                data-mount-id={mount.id}
              >
                <div
                  className={`noo-tmc-item${mount.enabled ? '' : ' is-disabled'}${highlightMountId === mount.id ? ' is-highlighted' : ''}`}
                  data-testid={`tmc-mount-card-${mount.id}`}
                >
                  <div className="noo-tmc-item-head">
                    <div className="noo-tmc-item-id">
                      <SkeuoIcon name={iconName} size={20} aria-hidden="true" />
                      <div className="noo-tmc-item-title-col">
                        <div className="noo-tmc-item-title-line">
                          <span className="noo-tmc-item-name">{displayTitle}</span>
                          {mount.subtype_name && (
                            <span className="noo-tmc-sub-pill">{mount.subtype_name}</span>
                          )}
                          {mountRealm && (
                            <span className="noo-tmc-sub-pill">{mountRealm.name}</span>
                          )}
                        </div>
                        {mount.playbook_hint && (
                          <span className="noo-tmc-hint-note">偏好：{mount.playbook_hint}</span>
                        )}
                      </div>
                    </div>

                    <div className="noo-tmc-head-actions">
                      <label className="noo-switch-label" htmlFor={`${idPrefix}-en-${mount.id}`}>
                        <input
                          id={`${idPrefix}-en-${mount.id}`}
                          type="checkbox"
                          className="noo-switch-input"
                          aria-label={`启用挂载 ${displayTitle}`}
                          checked={mount.enabled}
                          disabled={busy}
                          onChange={(e) =>
                            void onUpsertMount({ ...mount, enabled: e.target.checked })
                          }
                          {...({ switch: '' } as Record<string, unknown>)}
                        />
                        {mount.enabled ? '已启用' : '已暂停'}
                      </label>

                      {confirmingDel ? (
                        <>
                          <button
                            type="button"
                            className="noo-btn noo-btn-danger noo-btn-xs"
                            disabled={busy}
                            onClick={() => {
                              setConfirmDeleteState(null)
                              void onDeleteMount(mount.id)
                            }}
                          >
                            确认移除
                          </button>
                          <button
                            type="button"
                            className="noo-btn noo-btn-ghost noo-btn-xs"
                            onClick={() => setConfirmDeleteState(null)}
                          >
                            取消
                          </button>
                        </>
                      ) : (
                        <button
                          type="button"
                          className="noo-icon-btn"
                          aria-label={`移除挂载 ${displayTitle}`}
                          title="移除该挂载"
                          disabled={busy}
                          onClick={() => setConfirmDeleteState({ realmId, mountId: mount.id })}
                        >
                          <IconTrash size={13} aria-hidden="true" />
                        </button>
                      )}
                    </div>
                  </div>

                  {/* Agreement Stats & Auto-Autonomy Invitation */}
                  {stats && stats.total > 0 && (
                    <div className="noo-tmc-stats-row">
                      <span>
                        已判断 <strong>{stats.total}</strong> 次 · 一致率{' '}
                        <strong>{Math.round(stats.agreement_rate * 100)}%</strong> · 连续一致{' '}
                        <strong>{stats.consecutive_agreed}</strong> 次
                      </span>
                      {stats.ready_for_auto && mount.autonomy_mode !== 'auto_high_confidence' && (
                        <button
                          type="button"
                          className="noo-tmc-auto-invite"
                          disabled={busy}
                          onClick={() =>
                            void onUpsertMount({
                              ...mount,
                              autonomy_mode: 'auto_high_confidence',
                              auto_min_confidence: mount.auto_min_confidence || 0.9,
                            })
                          }
                        >
                          <IconBolt size={12} aria-hidden="true" />
                          已连续一致 {stats.consecutive_agreed} 次，可开启自动托管
                        </button>
                      )}
                    </div>
                  )}

                  {subtypeStatEntries.length > 0 && (
                    <div className="noo-tmc-subtype-stats">
                      {subtypeStatEntries.map(([stKey, stVal]) => (
                        <span key={stKey} className="noo-tmc-sub-pill">
                          {stKey}：{Math.round(stVal.agreement_rate * 100)}% ({stVal.agreed}/{stVal.total})
                        </span>
                      ))}
                    </div>
                  )}

                  {/* Inline Quick Config Controls */}
                  <div className="noo-tmc-controls">
                    <div className="noo-tmc-ctrl-field">
                      <label className="noo-tmc-ctrl-label" htmlFor={`${idPrefix}-tier-${mount.id}`}>
                        推理档位
                      </label>
                      <select
                        id={`${idPrefix}-tier-${mount.id}`}
                        className="noo-tmc-select"
                        disabled={busy}
                        value={mount.reasoning_tier === 'flagship' ? 'flagship' : 'fast'}
                        onChange={(e) => {
                          const tier = e.target.value === 'flagship' ? 'flagship' : 'fast'
                          void onUpsertMount({
                            ...mount,
                            reasoning_tier: tier,
                            escalate_to_flagship: tier === 'fast',
                          })
                        }}
                      >
                        <option value="fast">快速初判 + 不确定升级</option>
                        <option value="flagship">主力 Agent 研判</option>
                      </select>
                    </div>

                    <div className="noo-tmc-ctrl-field">
                      <label className="noo-tmc-ctrl-label" htmlFor={`${idPrefix}-auto-${mount.id}`}>
                        托管模式
                      </label>
                      <select
                        id={`${idPrefix}-auto-${mount.id}`}
                        className="noo-tmc-select"
                        disabled={busy}
                        value={
                          mount.autonomy_mode === 'auto_high_confidence'
                            ? 'auto_high_confidence'
                            : 'manual'
                        }
                        onChange={(e) => {
                          const mode =
                            e.target.value === 'auto_high_confidence'
                              ? 'auto_high_confidence'
                              : 'manual'
                          void onUpsertMount({
                            ...mount,
                            autonomy_mode: mode,
                            auto_min_confidence: mount.auto_min_confidence || 0.9,
                          })
                        }}
                      >
                        <option value="manual">人工确认</option>
                        <option value="auto_high_confidence">高置信度自动托管</option>
                      </select>
                    </div>
                  </div>

                  <div className="noo-tmc-footer-row">
                    {mount.autonomy_mode === 'auto_high_confidence' && (
                      <div className="noo-tmc-slider-field">
                        <label htmlFor={`${idPrefix}-conf-${mount.id}`}>置信度门槛</label>
                        <input
                          id={`${idPrefix}-conf-${mount.id}`}
                          type="range"
                          className="noo-tmc-range"
                          min={85}
                          max={99}
                          step={1}
                          disabled={busy}
                          value={confidencePct}
                          onChange={(e) =>
                            void onUpsertMount({
                              ...mount,
                              auto_min_confidence: Number((Number(e.target.value) / 100).toFixed(2)),
                            })
                          }
                        />
                        <span className="noo-tmc-range-val">{confidencePct}%</span>
                      </div>
                    )}

                    <label className="noo-switch-label" htmlFor={`${idPrefix}-im-${mount.id}`}>
                      <input
                        id={`${idPrefix}-im-${mount.id}`}
                        type="checkbox"
                        className="noo-switch-input"
                        checked={Boolean(mount.notify_im)}
                        disabled={busy}
                        onChange={(e) =>
                          void onUpsertMount({ ...mount, notify_im: e.target.checked })
                        }
                        {...({ switch: '' } as Record<string, unknown>)}
                      />
                      IM 转发提醒
                    </label>
                  </div>
                </div>
              </div>
            )
          })}
        </div>
      )}
    </section>
  )
}
