import {
  IconAlertTriangle,
  IconBolt,
  IconCheck,
  IconClockPause,
  IconExternalLink,
  IconMessageCircle,
  IconPhoto,
  IconRefresh,
  IconShieldExclamation,
  IconSparkles,
} from '@tabler/icons-react'
import { useId, useMemo, useRef, useState } from 'react'
import type {
  NoosphereDecisionOptionSpec,
  NoospherePreFlightActRequest,
  NoospherePreFlightPack,
} from '../../api/client'
import { SkeuoIcon } from '../../components/SkeuoIcon'
import { fallbackSourceLabel, isSafeHttpOrRelativeUrl, resolveConnectorIcon } from './connectorIcons'
import './decisionCard.css'

export type DecisionCardBusyAction = 'act' | 'reevaluate' | 'refresh_detail'

export interface DecisionCardProps {
  pack: NoospherePreFlightPack
  variant?: 'chat' | 'panel'
  busy?: boolean
  busyAction?: DecisionCardBusyAction | null
  highlighted?: boolean
  inlineError?: string | null
  liveProgress?: { step?: string; message: string } | null
  onAct: (pack: NoospherePreFlightPack, req: NoospherePreFlightActRequest) => void | Promise<unknown>
  onReevaluate?: (
    pack: NoospherePreFlightPack,
    opts?: { refresh_detail?: boolean },
  ) => void | Promise<unknown>
  onAskInChat?: (pack: NoospherePreFlightPack) => void
  onOpenMountSettings?: (pack: NoospherePreFlightPack) => void
  onOpenModelSettings?: () => void
  onPreviewImage?: (url: string) => void
}

function splitMultilineFieldLines(raw: string): string[] {
  return raw
    .replace(/\r\n?/g, '\n')
    .split('\n')
    .map((line) => line.trim())
    .filter(Boolean)
}

function formatCardTimestamp(iso?: string): string {
  if (!iso) return ''
  const ts = Date.parse(iso)
  if (!Number.isFinite(ts) || ts <= 0) return ''
  const d = new Date(ts)
  const now = new Date()
  const hh = String(d.getHours()).padStart(2, '0')
  const mm = String(d.getMinutes()).padStart(2, '0')
  const sameDay =
    d.getFullYear() === now.getFullYear() &&
    d.getMonth() === now.getMonth() &&
    d.getDate() === now.getDate()
  if (sameDay) return `${hh}:${mm}`
  const mo = String(d.getMonth() + 1).padStart(2, '0')
  const dy = String(d.getDate()).padStart(2, '0')
  return `${mo}-${dy} ${hh}:${mm}`
}

function resolveTierBadge(pack: NoospherePreFlightPack): { label: string; kind: string } | null {
  const tier = (pack.reasoning_tier || '').toLowerCase()
  if (tier === 'flagship') return { label: '主力研判', kind: 'flagship' }
  if (tier === 'escalated') return { label: '升级复核', kind: 'escalated' }
  if (tier === 'fast') return { label: '快速研判', kind: 'fast' }
  if (tier === 'local') return { label: '本地研判', kind: 'local' }
  if (pack.evaluation_mode === 'flagship') return { label: '主力研判', kind: 'flagship' }
  if (pack.evaluation_mode === 'decision_model') return { label: '快速研判', kind: 'fast' }
  if (pack.evaluation_mode === 'llm') return { label: '主力研判', kind: 'flagship' }
  return null
}

function legacyStatusLabel(status: string): string {
  switch (status) {
    case 'approved':
      return '已确认放行'
    case 'rejected':
      return '已退回'
    case 'dispatched':
      return '已派发处理'
    case 'escalated':
      return '已转入推演'
    case 'dismissed':
      return '已忽略'
    case 'resolved':
      return '已处理'
    case 'auto_reconciled':
      return '上游已处理'
    default:
      return status
  }
}

function resolvePageFormFieldValue(
  f: { key: string; label?: string; current_value?: string; options: string[] },
  detailFields?: Record<string, string>,
): string {
  const direct = (f.current_value || '').trim()
  if (direct) return direct
  if (!detailFields) return ''
  const raw = (detailFields[f.key] || (f.label ? detailFields[f.label] : '') || '').trim()
  if (!raw) return ''
  const hit = f.options.find((opt) => opt.trim().toLowerCase() === raw.toLowerCase())
  return hit ? hit.trim() : ''
}

export function DecisionCard({
  pack,
  variant = 'panel',
  busy = false,
  busyAction = null,
  highlighted = false,
  inlineError,
  liveProgress,
  onAct,
  onReevaluate,
  onAskInChat,
  onOpenMountSettings,
  onOpenModelSettings,
  onPreviewImage,
}: DecisionCardProps) {
  const fieldId = useId()
  const inputRef = useRef<HTMLInputElement>(null)
  const formSelectRefs = useRef<Record<string, HTMLSelectElement | null>>({})

  const dynamicOptions = useMemo(
    () => (Array.isArray(pack.options) && pack.options.length > 0 ? pack.options : []),
    [pack.options],
  )
  const formFields = useMemo(
    () =>
      Array.isArray(pack.form_fields)
        ? pack.form_fields.filter((f) => f && f.key?.trim() && Array.isArray(f.options) && f.options.length > 0)
        : [],
    [pack.form_fields],
  )
  const defaultFormValues = useMemo(() => {
    const out: Record<string, string> = {}
    for (const f of formFields) {
      const fromSaved = pack.form_values?.[f.key]
      const fromDraft = pack.draft_form_values?.[f.key]
      const fromPage = resolvePageFormFieldValue(f, pack.detail_fields)
      out[f.key] = (fromSaved || fromDraft || fromPage || '').trim()
    }
    return out
  }, [formFields, pack.detail_fields, pack.draft_form_values, pack.form_values])
  const hasDynamicOptions = dynamicOptions.length > 0
  const hasInputOption = useMemo(
    () => dynamicOptions.some((o) => o.supports_input || o.requires_input),
    [dynamicOptions],
  )
  const defaultInputOption = useMemo(
    () =>
      dynamicOptions.find((o) => o.id === pack.recommended_option_id && (o.supports_input || o.requires_input)) ||
      dynamicOptions.find((o) => o.supports_input || o.requires_input),
    [dynamicOptions, pack.recommended_option_id],
  )

  const defaultInput = pack.draft_input ?? defaultInputOption?.default_input ?? ''
  const [inputDraftState, setInputDraftState] = useState<{ packId: string; value: string } | null>(null)
  const [formDraftState, setFormDraftState] = useState<{
    packId: string
    values: Record<string, string>
  } | null>(null)
  const [formValidationState, setFormValidationState] = useState<{
    packId: string
    fieldKey: string
    message: string
  } | null>(null)
  const [userReason, setUserReason] = useState('')
  const [showReasonField, setShowReasonField] = useState(false)
  const [showDeferPanel, setShowDeferPanel] = useState(false)
  const [deferReason, setDeferReason] = useState('等待其他小组长在流转意见中同意后再放行')
  const [validationState, setValidationState] = useState<{ packId: string; message: string } | null>(null)
  const [pendingOp, setPendingOp] = useState<{
    packId: string
    kind: 'act_sentinel' | 'act_local' | 'reevaluate' | 'refresh_detail'
  } | null>(null)

  const userInput =
    inputDraftState && inputDraftState.packId === pack.id ? inputDraftState.value : defaultInput
  const selectedFormValues = useMemo(() => {
    if (formDraftState && formDraftState.packId === pack.id) {
      return { ...defaultFormValues, ...formDraftState.values }
    }
    return defaultFormValues
  }, [defaultFormValues, formDraftState, pack.id])
  const formValidationError =
    formValidationState && formValidationState.packId === pack.id ? formValidationState : null
  const inputValidationError =
    validationState && validationState.packId === pack.id ? validationState.message : null

  const redlines = pack.triggered_redlines || []
  const matchedPrinciples = pack.matched_principles || []
  const isPending = pack.status === 'pending'
  const isAutoReconciled = pack.status === 'auto_reconciled'
  const isExecFailed = !isAutoReconciled && pack.status !== 'dismissed' && pack.execution_status === 'failed'
  const isHighRiskReject = pack.recommended_action === 'reject' && redlines.length > 0
  const isSentinelSource =
    (pack.connector_id || '').toLowerCase() === 'web_sentinel' ||
    (pack.source || '').toLowerCase() === 'web_sentinel'
  const canRefreshLiveDetail = isPending && Boolean(onReevaluate) && isSentinelSource

  const isWaitingPrecondition = isPending && (pack.recommended_action === 'wait' || Boolean(pack.user_deferred_at))
  const canDeferTicket = isPending && (hasDynamicOptions || isSentinelSource || pack.recommended_action === 'approve' || pack.recommended_action === 'wait')

  const tone: 'danger' | 'approve' | 'wait' | 'dispatch' | 'dismiss' | 'review' | 'resolved' | 'reconciled' | 'failed' =
    isExecFailed
      ? 'failed'
      : isAutoReconciled
        ? 'reconciled'
        : !isPending
          ? 'resolved'
          : isHighRiskReject
            ? 'danger'
            : isWaitingPrecondition
              ? 'wait'
              : pack.recommended_action === 'approve'
                ? 'approve'
                : pack.recommended_action === 'dispatch_fix'
                  ? 'dispatch'
                  : pack.recommended_action === 'dismiss'
                    ? 'dismiss'
                    : 'review'

  const connectorLabel = (pack.connector_name || fallbackSourceLabel(pack.connector_id || pack.source) || '').trim()
  const resourceLabel = (pack.resource_name || '').trim()
  const sourceParts = [
    connectorLabel,
    resourceLabel && resourceLabel !== connectorLabel ? resourceLabel : '',
  ].filter(Boolean)
  const sourceLabelText =
    sourceParts.join(' · ') + (pack.subtype_name ? ` / ${pack.subtype_name}` : '')
  const iconName = resolveConnectorIcon(pack.connector_id || pack.source)

  const statusPill = useMemo(() => {
    if (isExecFailed || (isPending && Boolean(inlineError))) return { label: '执行未完成', cls: 'is-failed' }
    if (isPending && busy) return { label: '正在执行…', cls: 'is-pending' }
    if (isAutoReconciled) return { label: '上游已销项', cls: 'is-reconciled' }
    if (!isPending) {
      if (pack.auto_executed) return { label: '已自动托管', cls: 'is-auto' }
      if (pack.status === 'dismissed') return { label: '已忽略', cls: 'is-dismiss' }
      return { label: '已执行', cls: 'is-executed' }
    }
    if (pack.user_deferred_at) return { label: '已暂缓等待', cls: 'is-wait' }
    if (pack.recommended_action === 'wait') return { label: '等待前置条件', cls: 'is-wait' }
    // Preserve clear legacy nuance when dynamic options are absent
    if (!hasDynamicOptions) {
      if (tone === 'danger') return { label: '红线风险 · 建议退回', cls: 'is-danger' }
      if (tone === 'approve') {
        return {
          label: pack.scope_relevance === 'out_of_scope' ? '非主责 · 建议放行' : '合规 · 建议放行',
          cls: 'is-approve',
        }
      }
      if (tone === 'dispatch') return { label: '异常诊断 · 可派发', cls: 'is-dispatch' }
      if (tone === 'dismiss') return { label: '低优先 · 可忽略', cls: 'is-dismiss' }
      if (pack.evaluation_mode === 'local') return { label: '本地待确认', cls: 'is-review' }
    }
    return { label: '待我判断', cls: 'is-pending' }
  }, [busy, hasDynamicOptions, inlineError, isAutoReconciled, isExecFailed, isPending, pack.auto_executed, pack.evaluation_mode, pack.recommended_action, pack.scope_relevance, pack.status, pack.user_deferred_at, tone])

  const tierBadge = resolveTierBadge(pack)
  const stats = pack.agreement_stats
  const detailEntries = useMemo(
    () =>
      pack.detail_fields
        ? Object.entries(pack.detail_fields).filter(([k, v]) => k.trim() && String(v).trim())
        : [],
    [pack.detail_fields],
  )
  const safeSourceUrl = isSafeHttpOrRelativeUrl(pack.source_url) ? pack.source_url!.trim() : ''
  const safeScreenshotUrl = isSafeHttpOrRelativeUrl(pack.screenshot_url) ? pack.screenshot_url!.trim() : ''
  const safeExecScreenshotUrl = isSafeHttpOrRelativeUrl(pack.execution_screenshot_url)
    ? pack.execution_screenshot_url!.trim()
    : ''
  const hasExpandableDetails = Boolean(
    detailEntries.length > 0 || pack.detail_body?.trim() || safeSourceUrl || safeScreenshotUrl,
  )

  const confidencePct =
    typeof pack.confidence === 'number' && pack.confidence > 0
      ? Math.round(pack.confidence * 100)
      : null
  const recommendedText =
    pack.recommended_action === 'wait' && !pack.recommended_option_label
      ? '暂缓等待'
      : pack.recommended_option_label || pack.recommendation
  const separateReasoning =
    pack.recommended_action === 'wait' && !pack.recommended_option_label
      ? (pack.wait_condition || pack.recommendation || '').trim()
      : pack.recommended_option_label &&
          pack.recommendation &&
          pack.recommendation.trim() !== pack.recommended_option_label.trim()
        ? pack.recommendation.trim()
        : ''

  const collectFormValuesPayload = (): Record<string, string> | undefined => {
    if (formFields.length === 0) return undefined
    const out: Record<string, string> = {}
    for (const f of formFields) {
      const val = (selectedFormValues[f.key] || '').trim()
      if (val) out[f.key] = val
    }
    return Object.keys(out).length > 0 ? out : undefined
  }

  const validateRequiredFormFields = (actionLabel: string): boolean => {
    for (const f of formFields) {
      if (!f.required) continue
      const val = (selectedFormValues[f.key] || '').trim()
      if (!val) {
        setFormValidationState({
          packId: pack.id,
          fieldKey: f.key,
          message: `执行「${actionLabel}」前请先选择必填项「${f.label || f.key}」`,
        })
        formSelectRefs.current[f.key]?.focus()
        return false
      }
    }
    setFormValidationState(null)
    return true
  }

  const handleClickDynamicOption = (opt: NoosphereDecisionOptionSpec) => {
    if (busy) return
    const isRejectOrIgnore =
      Boolean(opt.no_external_exec) ||
      opt.style === 'danger' ||
      /(?:ignore|dismiss|reject|return|decline|退回|拒绝|驳回|忽略)/i.test(`${opt.id} ${opt.label}`)
    if (!isRejectOrIgnore && formFields.length > 0 && !validateRequiredFormFields(opt.label)) {
      return
    }
    const optionAcceptsInput = Boolean(opt.supports_input || opt.requires_input)
    if (opt.requires_input && !userInput.trim()) {
      setValidationState({ packId: pack.id, message: `执行「${opt.label}」前请先填写内容` })
      inputRef.current?.focus()
      return
    }
    setValidationState(null)
    setFormValidationState(null)
    setPendingOp({
      packId: pack.id,
      kind: isSentinelSource && !opt.no_external_exec ? 'act_sentinel' : 'act_local',
    })
    const formValuesPayload = opt.no_external_exec ? undefined : collectFormValuesPayload()
    void onAct(pack, {
      option_id: opt.id,
      user_input: optionAcceptsInput ? userInput.trim() || undefined : undefined,
      ...(formValuesPayload ? { form_values: formValuesPayload } : {}),
      user_reason: userReason.trim() || undefined,
    })
  }

  const handleClickLegacyAction = (
    action: 'approve' | 'reject' | 'dispatch_fix' | 'escalate_council' | 'dismiss',
  ) => {
    if (busy) return
    if (action === 'approve' && formFields.length > 0 && !validateRequiredFormFields('确认放行')) {
      return
    }
    setFormValidationState(null)
    setPendingOp({
      packId: pack.id,
      kind:
        isSentinelSource && action !== 'dismiss' && action !== 'escalate_council'
          ? 'act_sentinel'
          : 'act_local',
    })
    const formValuesPayload =
      action === 'dismiss' || action === 'escalate_council' ? undefined : collectFormValuesPayload()
    void onAct(pack, {
      action,
      note:
        userReason.trim() ||
        (action === 'reject' || action === 'approve' ? pack.draft_reason || undefined : undefined),
      ...(formValuesPayload ? { form_values: formValuesPayload } : {}),
      user_reason: userReason.trim() || undefined,
    })
  }

  const handleClickDeferConfirm = () => {
    if (busy) return
    const reason = (deferReason || userReason).trim() || '前置条件未满足（等待流转意见更新后再处理）'
    setShowDeferPanel(false)
    setPendingOp({ packId: pack.id, kind: 'act_local' })
    void onAct(pack, {
      action: 'defer',
      option_id: 'wait',
      user_reason: reason,
    })
  }

  const handleClickReevaluate = (opts?: { refresh_detail?: boolean }) => {
    if (busy || !onReevaluate) return
    setPendingOp({
      packId: pack.id,
      kind: opts?.refresh_detail ? 'refresh_detail' : 'reevaluate',
    })
    if (opts) {
      void onReevaluate(pack, opts)
    } else {
      void onReevaluate(pack)
    }
  }

  const handlePreviewScreenshot = (url: string) => {
    if (onPreviewImage) {
      onPreviewImage(url)
      return
    }
    window.open(url, '_blank', 'noopener,noreferrer')
  }

  const errorText = inlineError || (isExecFailed ? pack.execution_error || '外部工具执行未完成，请重试或前往原页手动处理' : '')
  const showErrorStrip = Boolean(isExecFailed || inlineError)
  const fallbackBusyStatus = useMemo((): { step: string; message: string } => {
    const localOp = pendingOp && pendingOp.packId === pack.id ? pendingOp.kind : null
    if (busyAction === 'refresh_detail' || localOp === 'refresh_detail') {
      return { step: 'refreshing_detail', message: '正在通过浏览器哨兵抓取最新详情…' }
    }
    if (busyAction === 'reevaluate' || localOp === 'reevaluate') {
      return { step: 'reevaluating', message: '正在使用识海准则重新研判…' }
    }
    if (localOp === 'act_local' || !isSentinelSource) {
      return { step: 'executing', message: '正在执行操作…' }
    }
    return { step: 'dispatching', message: '正在下发指令至浏览器哨兵…' }
  }, [busyAction, isSentinelSource, pack.id, pendingOp])
  const liveProgressMessage = isPending
    ? liveProgress?.message?.trim() || (busy ? fallbackBusyStatus.message : '')
    : ''
  const liveProgressStep = liveProgress?.step || fallbackBusyStatus.step

  return (
    <div className="noo-dc-host" data-decision-card-id={pack.id}>
      <article
        className={`noo-dc-card noo-preflight-item is-${tone} is-variant-${variant}${highlighted ? ' is-highlighted' : ''}`}
        data-testid={`decision-card-${pack.id}`}
        aria-label={pack.title}
      >
        {/* 1. Header: Source, Agreement Streak, Status, Reasoning Tier, Timestamp */}
        <header className="noo-dc-header">
          <div className="noo-dc-header-left">
            <span className="noo-dc-source-pill" title={sourceLabelText}>
              <SkeuoIcon name={iconName} size={14} aria-hidden="true" />
              <span className="noo-dc-source-text">{sourceLabelText}</span>
            </span>

            <span className={`noo-dc-status-pill ${statusPill.cls}`}>
              {statusPill.label}
            </span>

            {stats && stats.total > 0 && (
              <span
                className="noo-dc-chip is-streak"
                title={`已共同判断 ${stats.total} 次，连续一致 ${stats.consecutive_agreed} 次`}
              >
                一致率 {Math.round(stats.agreement_rate * 100)}% · {stats.agreed}/{stats.total}
              </span>
            )}

            {stats?.ready_for_auto && !pack.auto_executed && (
              onOpenMountSettings ? (
                <button
                  type="button"
                  className="noo-dc-auto-hint"
                  onClick={() => onOpenMountSettings(pack)}
                  title="前往工具挂载中心开启高置信度自动托管"
                >
                  <IconBolt size={12} aria-hidden="true" />
                  可开启自动托管
                </button>
              ) : (
                <span className="noo-dc-auto-hint">
                  <IconBolt size={12} aria-hidden="true" />
                  可开启自动托管
                </span>
              )
            )}
          </div>

          <div className="noo-dc-header-right">
            {pack.evaluation_mode === 'local' && onOpenModelSettings && isPending && (
              <button
                type="button"
                className="noo-dc-config-btn"
                title={
                  pack.evaluation_note ||
                  (pack.security_blocked_external
                    ? '敏感域已拦截未勾选脱敏通道的外部模型；请前往「设置 → AI 供应商」勾选「敏感域可用」'
                    : '尚未配置可用模型；请点击前往「设置 → AI 供应商」配置模型')
                }
                onClick={onOpenModelSettings}
              >
                本地回退 · 去「设置 → AI 供应商」配置
              </button>
            )}

            {tierBadge && (
              <span
                className={`noo-dc-chip is-tier is-tier-${tierBadge.kind}`}
                title={pack.evaluation_model ? `模型：${pack.evaluation_model}` : undefined}
              >
                {tierBadge.label}
              </span>
            )}

            {canRefreshLiveDetail && onReevaluate && (
              <button
                type="button"
                className="noo-dc-small-btn is-refresh-detail"
                disabled={busy}
                aria-label={`刷新详情 ${pack.title}`}
                title="通过网页哨兵重新抓取最新详情字段（如流转意见）并重新研判"
                onClick={() => handleClickReevaluate({ refresh_detail: true })}
              >
                <IconRefresh size={12} aria-hidden="true" />
                刷新详情
              </button>
            )}

            {isPending && onReevaluate && (
              <button
                type="button"
                className="noo-dc-small-btn"
                disabled={busy}
                aria-label={`重新预审 ${pack.title}`}
                title="使用当前识海准则重新研判"
                onClick={() => handleClickReevaluate()}
              >
                <IconRefresh size={12} aria-hidden="true" />
                重审
              </button>
            )}

            {pack.created_at && (
              <time className="noo-dc-time" dateTime={pack.created_at}>
                {formatCardTimestamp(pack.created_at)}
              </time>
            )}
          </div>
        </header>

        {/* 2. Body: Title, Summary, Expandable Native <details> */}
        <div className="noo-dc-body">
          <div className="noo-dc-title">{pack.title}</div>
          {pack.summary && <p className="noo-dc-summary">{pack.summary}</p>}
        </div>

        {hasExpandableDetails && (
          <details className="noo-dc-details">
            <summary className="noo-dc-details-summary">
              <span>查看详情</span>
              {detailEntries.length > 0 && (
                <span className="noo-dc-time">（{detailEntries.length} 项字段）</span>
              )}
              {pack.detail_refreshed_at && (
                <span className="noo-dc-refresh-stamp" title={`详情刷新时间：${pack.detail_refreshed_at}`}>
                  · 更新于 {formatCardTimestamp(pack.detail_refreshed_at)}
                </span>
              )}
            </summary>
            <div className="noo-dc-details-body">
              {pack.detail_refresh_note && (
                <div className="noo-dc-refresh-note" role="status">
                  {pack.detail_refresh_note}
                </div>
              )}
              {detailEntries.length > 0 && (
                <dl className="noo-dc-kv-grid">
                  {detailEntries.map(([key, val]) => {
                    const lines = splitMultilineFieldLines(val)
                    const isMultiline = lines.length > 1
                    const visualLen = val.replace(/[^\u0000-\u00ff]/g, 'xx').length
                    const isWide = isMultiline || visualLen > 48
                    return (
                      <div
                        key={key}
                        className={`noo-dc-kv-row${isWide ? ' is-wide' : ''}${isMultiline ? ' is-multiline' : ''}`}
                      >
                        <dt className="noo-dc-kv-key">{key}</dt>
                        <dd className="noo-dc-kv-val">
                          {isMultiline ? (
                            <ul className="noo-dc-kv-lines">
                              {lines.map((line, lineIdx) => (
                                <li key={`${key}-${lineIdx}`} className="noo-dc-kv-line">
                                  {line}
                                </li>
                              ))}
                            </ul>
                          ) : (
                            val
                          )}
                        </dd>
                      </div>
                    )
                  })}
                </dl>
              )}
              {pack.detail_body?.trim() && (
                <p className="noo-dc-detail-text">{pack.detail_body.trim()}</p>
              )}
              {(safeSourceUrl || safeScreenshotUrl) && (
                <div className="noo-dc-detail-footer">
                  {safeSourceUrl && (
                    <a
                      href={safeSourceUrl}
                      target="_blank"
                      rel="noopener noreferrer"
                      className="noo-dc-ext-link"
                    >
                      <IconExternalLink size={13} aria-hidden="true" />
                      打开原页
                    </a>
                  )}
                  {safeScreenshotUrl && (
                    <button
                      type="button"
                      className="noo-dc-thumb-btn"
                      onClick={() => handlePreviewScreenshot(safeScreenshotUrl)}
                    >
                      <img src={safeScreenshotUrl} alt="单据详情截图预览" className="noo-dc-thumb-img" />
                      <span>查看详情截图</span>
                    </button>
                  )}
                </div>
              )}
            </div>
          </details>
        )}

        {/* 3. Brain Judgment Box */}
        <div className={`noo-dc-judgment${redlines.length > 0 ? ' is-danger' : isWaitingPrecondition ? ' is-wait' : ''}`}>
          <div className="noo-dc-judgment-head">
            <span className="noo-dc-rec-line">
              {isWaitingPrecondition ? (
                <IconClockPause size={14} aria-hidden="true" />
              ) : (
                <IconSparkles size={14} aria-hidden="true" />
              )}
              <span>
                识海建议：{recommendedText}
                {confidencePct !== null ? ` · 置信度 ${confidencePct}%` : ''}
              </span>
            </span>
          </div>
          {separateReasoning && <p className="noo-dc-reasoning">{separateReasoning}</p>}
          {isPending && pack.user_deferred_at && (
            <div className="noo-dc-defer-strip" role="status" data-testid={`decision-card-deferred-${pack.id}`}>
              <IconClockPause size={13} aria-hidden="true" />
              <span>
                已标记暂缓等待（{formatCardTimestamp(pack.user_deferred_at)}）
                {pack.user_deferred_reason ? ` · ${pack.user_deferred_reason}` : ' · 等待流转意见更新后自动重审'}
              </span>
            </div>
          )}

          {(redlines.length > 0 || matchedPrinciples.length > 0) && (
            <div className="noo-dc-tags">
              {redlines.slice(0, 3).map((rl) => (
                <span key={rl} className="noo-dc-tag is-redline">
                  <IconAlertTriangle size={12} aria-hidden="true" />
                  触发红线：{rl}
                </span>
              ))}
              {matchedPrinciples.slice(0, 3).map((mp) => (
                <span key={mp} className="noo-dc-tag is-principle">
                  参考准则：{mp}
                </span>
              ))}
            </div>
          )}

          {pack.precedent_summary && (
            <div className="noo-dc-precedent">相似先例：{pack.precedent_summary}</div>
          )}
        </div>

        {/* 4. Execution Failure Alert Strip (both pending retry & resolved exec failure) */}
        {showErrorStrip && (
          <div className="noo-dc-error-strip" role="alert" data-testid={`decision-card-error-${pack.id}`}>
            <span className="noo-dc-error-msg">
              <IconAlertTriangle size={15} style={{ flexShrink: 0, marginTop: 1 }} aria-hidden="true" />
              <span>执行未完成：{errorText}</span>
            </span>
            <div className="noo-dc-error-actions">
              {(isExecFailed || (isPending && Boolean(inlineError))) && (
                <button
                  type="button"
                  className="noo-dc-btn is-danger"
                  disabled={busy}
                  onClick={() => void onAct(pack, { retry_only: true })}
                >
                  <IconRefresh size={13} aria-hidden="true" />
                  {busy ? '重试中…' : '一键重试'}
                </button>
              )}
              {safeSourceUrl && (
                <a
                  href={safeSourceUrl}
                  target="_blank"
                  rel="noopener noreferrer"
                  className="noo-dc-ext-link"
                >
                  <IconExternalLink size={13} aria-hidden="true" />
                  打开原页手动处理
                </a>
              )}
            </div>
          </div>
        )}

        {/* 5. Pending Interactive Action Bar */}
        {isPending ? (
          <div className="noo-dc-interact">
            {formFields.length > 0 && (
              <div
                className="noo-dc-form-fields"
                data-testid={`decision-card-form-fields-${pack.id}`}
              >
                {formFields.map((ff, idx) => {
                  const selId = `${fieldId}-form-${idx}`
                  const errId = `${selId}-err`
                  const curVal = selectedFormValues[ff.key] || ''
                  const labelText = ff.label || ff.key
                  const userEdited = Boolean(
                    formDraftState &&
                      formDraftState.packId === pack.id &&
                      Object.prototype.hasOwnProperty.call(formDraftState.values, ff.key),
                  )
                  const isBrainPreselected =
                    !userEdited &&
                    Boolean(curVal) &&
                    Boolean(pack.draft_form_values?.[ff.key]) &&
                    pack.draft_form_values?.[ff.key] === curVal
                  const pageVal = resolvePageFormFieldValue(ff, pack.detail_fields)
                  const isPagePreselected =
                    !userEdited &&
                    !isBrainPreselected &&
                    Boolean(curVal) &&
                    Boolean(pageVal) &&
                    pageVal === curVal
                  const fieldErr =
                    formValidationError && formValidationError.fieldKey === ff.key
                      ? formValidationError.message
                      : null
                  const renderOptions =
                    curVal && !ff.options.includes(curVal) ? [curVal, ...ff.options] : ff.options
                  return (
                    <div key={ff.key} className="noo-dc-field">
                      <label className="noo-dc-field-label noo-dc-form-field-label" htmlFor={selId}>
                        <span>{labelText}</span>
                        {ff.required && !pageVal && (
                          <span className="noo-dc-required-star" aria-hidden="true">
                            *
                          </span>
                        )}
                        {isBrainPreselected && (
                          <span className="noo-dc-form-badge is-brain">识海预选</span>
                        )}
                        {isPagePreselected && (
                          <span className="noo-dc-form-badge is-page">原页已选</span>
                        )}
                      </label>
                      <select
                        ref={(el) => {
                          formSelectRefs.current[ff.key] = el
                        }}
                        id={selId}
                        className="noo-dc-input noo-dc-select"
                        value={curVal}
                        disabled={busy}
                        required={Boolean(ff.required)}
                        aria-required={ff.required ? 'true' : undefined}
                        aria-invalid={fieldErr ? 'true' : undefined}
                        aria-describedby={fieldErr ? errId : undefined}
                        onChange={(e) => {
                          const nextVal = e.target.value
                          setFormDraftState((prev) => ({
                            packId: pack.id,
                            values: {
                              ...(prev && prev.packId === pack.id ? prev.values : {}),
                              [ff.key]: nextVal,
                            },
                          }))
                          if (fieldErr) setFormValidationState(null)
                        }}
                      >
                        <option value="">{ff.placeholder || `请选择${labelText}…`}</option>
                        {renderOptions.map((optVal) => (
                          <option key={optVal} value={optVal}>
                            {optVal}
                          </option>
                        ))}
                      </select>
                      {fieldErr && (
                        <span id={errId} className="noo-dc-field-error" role="alert">
                          {fieldErr}
                        </span>
                      )}
                    </div>
                  )
                })}
              </div>
            )}

            {hasInputOption && (
              <div className="noo-dc-field">
                <label className="noo-dc-field-label" htmlFor={`${fieldId}-input`}>
                  处理意见 / 回复内容
                </label>
                <input
                  ref={inputRef}
                  id={`${fieldId}-input`}
                  type="text"
                  className="noo-dc-input"
                  value={userInput}
                  disabled={busy}
                  aria-invalid={inputValidationError ? 'true' : undefined}
                  aria-describedby={inputValidationError ? `${fieldId}-input-err` : undefined}
                  placeholder={defaultInputOption?.input_placeholder || '填写审批意见或回复内容…'}
                  onChange={(e) => {
                    setInputDraftState({ packId: pack.id, value: e.target.value })
                    if (inputValidationError) setValidationState(null)
                  }}
                />
                {inputValidationError && (
                  <span id={`${fieldId}-input-err`} className="noo-dc-field-error" role="alert">
                    {inputValidationError}
                  </span>
                )}
              </div>
            )}

            {showReasonField ? (
              <div className="noo-dc-field">
                <label className="noo-dc-field-label" htmlFor={`${fieldId}-reason`}>
                  顺手教识海一句理由（可选，用于下次自动对齐你的标准）
                </label>
                <input
                  id={`${fieldId}-reason`}
                  type="text"
                  className="noo-dc-input"
                  value={userReason}
                  disabled={busy}
                  placeholder="例如：非核心项目例行申请可直接同意，或涉及公网变更必须退回"
                  onChange={(e) => setUserReason(e.target.value)}
                />
              </div>
            ) : (
              <button
                type="button"
                className="noo-dc-reason-toggle"
                onClick={() => setShowReasonField(true)}
              >
                + 顺手教识海一句理由（可选）
              </button>
            )}

            {showDeferPanel && (
              <div
                id={`${fieldId}-defer-panel`}
                className="noo-dc-defer-panel"
                data-testid={`decision-card-defer-panel-${pack.id}`}
              >
                <label className="noo-dc-field-label" htmlFor={`${fieldId}-defer-reason`}>
                  说明暂缓原因（卡片保持待审、不调用外部审批，同时作为纠偏样本教给识海）
                </label>
                <div className="noo-dc-defer-chips">
                  {[
                    '等待其他小组长在流转意见中同意后再放行',
                    '前置审批或附件信息待补充，先暂缓观察',
                  ].map((preset) => (
                    <button
                      key={preset}
                      type="button"
                      className={`noo-dc-defer-chip${deferReason === preset ? ' is-active' : ''}`}
                      disabled={busy}
                      onClick={() => setDeferReason(preset)}
                    >
                      {preset}
                    </button>
                  ))}
                </div>
                <div className="noo-dc-defer-row">
                  <input
                    id={`${fieldId}-defer-reason`}
                    type="text"
                    className="noo-dc-input"
                    value={deferReason}
                    disabled={busy}
                    placeholder="填写暂缓理由…"
                    onChange={(e) => setDeferReason(e.target.value)}
                  />
                  <button
                    type="button"
                    className="noo-dc-btn is-wait-confirm"
                    disabled={busy}
                    onClick={handleClickDeferConfirm}
                  >
                    确认暂缓
                  </button>
                  <button
                    type="button"
                    className="noo-dc-btn is-ghost"
                    disabled={busy}
                    onClick={() => setShowDeferPanel(false)}
                  >
                    取消
                  </button>
                </div>
              </div>
            )}

            <div className="noo-dc-actions">
              <div className="noo-dc-btn-group">
                {hasDynamicOptions ? (
                  dynamicOptions.map((opt) => {
                    const isRecommended = Boolean(
                      pack.recommended_action !== 'wait' &&
                        pack.recommended_option_id &&
                        opt.id === pack.recommended_option_id,
                    )
                    const styleCls =
                      opt.style === 'danger'
                        ? 'is-danger'
                        : opt.style === 'primary'
                          ? 'is-primary'
                          : opt.style === 'ghost'
                            ? 'is-ghost'
                            : 'is-secondary'
                    return (
                      <button
                        key={opt.id}
                        type="button"
                        className={`noo-dc-btn ${styleCls}${isRecommended ? ' is-recommended' : ''}`}
                        disabled={busy}
                        title={opt.high_risk ? '高风险动作，请确认后执行' : undefined}
                        onClick={() => handleClickDynamicOption(opt)}
                      >
                        {opt.high_risk && <IconShieldExclamation size={14} aria-hidden="true" />}
                        <span>{opt.label}</span>
                        {isRecommended && <span className="noo-dc-rec-dot">推荐</span>}
                      </button>
                    )
                  })
                ) : tone === 'danger' ? (
                  <>
                    <button
                      type="button"
                      className="noo-dc-btn is-danger is-recommended"
                      disabled={busy}
                      onClick={() => handleClickLegacyAction('reject')}
                    >
                      <IconShieldExclamation size={14} aria-hidden="true" />
                      一键退回并附理由
                    </button>
                    <button
                      type="button"
                      className="noo-dc-btn is-ghost"
                      disabled={busy}
                      onClick={() => handleClickLegacyAction('escalate_council')}
                    >
                      转入推演
                    </button>
                    <button
                      type="button"
                      className="noo-dc-btn is-ghost"
                      disabled={busy}
                      onClick={() => handleClickLegacyAction('approve')}
                    >
                      仍批准放行
                    </button>
                  </>
                ) : tone === 'dispatch' ? (
                  <>
                    <button
                      type="button"
                      className="noo-dc-btn is-secondary is-recommended"
                      disabled={busy}
                      onClick={() => handleClickLegacyAction('dispatch_fix')}
                    >
                      派发修复
                    </button>
                    <button
                      type="button"
                      className="noo-dc-btn is-ghost"
                      disabled={busy}
                      onClick={() => handleClickLegacyAction('dismiss')}
                    >
                      忽略
                    </button>
                  </>
                ) : tone === 'approve' ? (
                  <>
                    <button
                      type="button"
                      className="noo-dc-btn is-primary is-recommended"
                      disabled={busy}
                      onClick={() => handleClickLegacyAction('approve')}
                    >
                      <IconCheck size={14} aria-hidden="true" />
                      {pack.scope_relevance === 'out_of_scope' ? '轻量放行' : '确认放行'}
                    </button>
                    <button
                      type="button"
                      className="noo-dc-btn is-ghost"
                      disabled={busy}
                      onClick={() => handleClickLegacyAction('reject')}
                    >
                      退回
                    </button>
                    <button
                      type="button"
                      className="noo-dc-btn is-ghost"
                      disabled={busy}
                      onClick={() => handleClickLegacyAction('dismiss')}
                    >
                      忽略
                    </button>
                  </>
                ) : (
                  <>
                    <button
                      type="button"
                      className="noo-dc-btn is-primary"
                      disabled={busy}
                      onClick={() => handleClickLegacyAction('approve')}
                    >
                      确认放行
                    </button>
                    <button
                      type="button"
                      className="noo-dc-btn is-danger"
                      disabled={busy}
                      onClick={() => handleClickLegacyAction('reject')}
                    >
                      退回
                    </button>
                    <button
                      type="button"
                      className="noo-dc-btn is-ghost"
                      disabled={busy}
                      onClick={() => handleClickLegacyAction('dismiss')}
                    >
                      忽略
                    </button>
                  </>
                )}
                {canDeferTicket && (
                  <button
                    type="button"
                    className={`noo-dc-btn is-ghost noo-dc-defer-trigger${showDeferPanel ? ' is-active' : ''}`}
                    disabled={busy}
                    aria-expanded={showDeferPanel}
                    aria-controls={`${fieldId}-defer-panel`}
                    title="当前时机未到或前置条件未满足，标记暂缓等待并纠偏识海（不调外部审批）"
                    onClick={() => {
                      if (!showDeferPanel && userReason.trim()) {
                        setDeferReason(userReason.trim())
                      }
                      setShowDeferPanel((prev) => !prev)
                    }}
                  >
                    <IconClockPause size={14} aria-hidden="true" />
                    <span>暂缓等待</span>
                  </button>
                )}
              </div>

              {onAskInChat && (
                <button
                  type="button"
                  className="noo-dc-ask-btn"
                  disabled={busy}
                  onClick={() => onAskInChat(pack)}
                >
                  <IconMessageCircle size={13} aria-hidden="true" />
                  在对话中追问
                </button>
              )}
            </div>

            {liveProgressMessage && (
              <div
                className="noo-dc-progress-strip"
                role="status"
                aria-live="polite"
                aria-atomic="true"
                data-testid={`decision-card-progress-${pack.id}`}
                data-step={liveProgressStep}
              >
                <span className="noo-dc-progress-dot" aria-hidden="true" />
                <span className="noo-dc-progress-text">{liveProgressMessage}</span>
              </div>
            )}
          </div>
        ) : isAutoReconciled ? (
          <div className="noo-dc-receipt" data-testid={`decision-card-receipt-${pack.id}`}>
            <div className="noo-dc-receipt-top">
              <span className="noo-dc-receipt-chosen">上游已处理 · 自动销项</span>
              {pack.resolved_at && (
                <time className="noo-dc-time" dateTime={pack.resolved_at}>
                  {formatCardTimestamp(pack.resolved_at)}
                </time>
              )}
            </div>
            {(pack.execution_detail || pack.resolution_note) && (
              <div className="noo-dc-receipt-detail">{pack.execution_detail || pack.resolution_note}</div>
            )}
          </div>
        ) : (
          <div className="noo-dc-receipt" data-testid={`decision-card-receipt-${pack.id}`}>
            <div className="noo-dc-receipt-top">
              <span className="noo-dc-receipt-chosen">
                执行动作：{pack.chosen_option_label || legacyStatusLabel(pack.status)}
              </span>
              {pack.auto_executed && (
                <span className="noo-dc-agree-pill is-auto">
                  <IconBolt size={11} aria-hidden="true" />
                  已由识海自动执行
                </span>
              )}
              {typeof pack.agreed_with_brain === 'boolean' && (
                <span className={`noo-dc-agree-pill ${pack.agreed_with_brain && !pack.timing_drift ? 'is-agreed' : 'is-overridden'}`}>
                  {pack.timing_drift
                    ? '时机错位（详情更新后放行）'
                    : pack.agreed_with_brain
                      ? '与识海一致'
                      : '已纠偏学习'}
                </span>
              )}
              {pack.resolved_at && (
                <time className="noo-dc-time" dateTime={pack.resolved_at}>
                  {formatCardTimestamp(pack.resolved_at)}
                </time>
              )}
            </div>

            {pack.form_values && Object.keys(pack.form_values).length > 0 && (
              <div className="noo-dc-receipt-detail">
                已选表单：
                {Object.entries(pack.form_values)
                  .map(([k, v]) => `${k}：${v}`)
                  .join(' · ')}
              </div>
            )}
            {pack.user_input && (
              <div className="noo-dc-receipt-detail">提交内容：{pack.user_input}</div>
            )}
            {pack.user_reason && (
              <div className="noo-dc-receipt-detail">教学理由：{pack.user_reason}</div>
            )}
            {(pack.execution_detail || pack.resolution_note) && (
              <div className="noo-dc-receipt-detail">
                执行回执：{pack.execution_detail || pack.resolution_note}
              </div>
            )}

            {safeExecScreenshotUrl && (
              <div>
                <button
                  type="button"
                  className="noo-dc-thumb-btn"
                  onClick={() => handlePreviewScreenshot(safeExecScreenshotUrl)}
                >
                  <img
                    src={safeExecScreenshotUrl}
                    alt="执行回执截图"
                    className="noo-dc-thumb-img"
                  />
                  <IconPhoto size={13} aria-hidden="true" />
                  <span>查看执行回执截图</span>
                </button>
              </div>
            )}
          </div>
        )}
      </article>
    </div>
  )
}
