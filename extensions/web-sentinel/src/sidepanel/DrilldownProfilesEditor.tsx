import { useState } from 'react'
import {
  clampRefreshIntervalMin,
  createEmptyActionStep,
  createEmptyActionTemplate,
  createEmptyDrilldownField,
  createEmptyDrilldownProfile,
  createEmptyDrilldownSubField,
} from '../shared/drilldown'
import type {
  PickPurpose,
  ScrapeExtractType,
  SentinelActionKind,
  SentinelActionStep,
  SentinelActionStepType,
  SentinelActionStyle,
  SentinelActionTemplate,
  SentinelFormField,
  WatchDetailUrlResolveStep,
  WatchDrilldownField,
  WatchDrilldownProfile,
  WatchDrilldownSubField,
} from '../shared/types'
import { CrosshairIcon, PlayIcon, PlusIcon, TrashIcon } from './icons'

export interface DrilldownTestResult {
  ok: boolean
  itemTitle?: string
  detailUrl?: string
  detailFields?: Record<string, string>
  formFields?: SentinelFormField[]
  detailBody?: string
  error?: string
}

export type DrilldownPickTarget = {
  purpose: Extract<
    PickPurpose,
    | 'watch_detail_field'
    | 'watch_detail_list_row'
    | 'watch_detail_list_subfield'
    | 'watch_action_button'
    | 'watch_action_input'
    | 'watch_action_confirm'
  >
  profileId: string
  actionId?: string
  fieldId?: string
  rowSelector?: string
}

interface InspectCallbacks {
  inspectHint: { key: string; ok: boolean; text: string } | null
  onInspect: (
    params: {
      key: string
      mode?: 'rows' | 'column' | 'single'
      rowSelector?: string
      selector?: string
      label?: string
    },
    source: 'hover' | 'focus',
  ) => void
  onLeave: (key: string) => void
  onBlur: (key: string) => void
}

interface DrilldownProfilesEditorProps {
  profiles: WatchDrilldownProfile[]
  pickNotice?: string | null
  onChange: (next: WatchDrilldownProfile[]) => void
  onRequestPick: (target: DrilldownPickTarget) => void
  onTestDrilldown?: (profileId: string) => Promise<DrilldownTestResult>
  inspect: InspectCallbacks
}

const DETAIL_MODE_LABELS: Record<WatchDrilldownProfile['detailMode'], string> = {
  tab: '后台标签页',
  fetch: '免标签 Fetch',
  click_row: '点击行展开',
}

function ApiHeadersEditor({
  headers,
  onChange,
}: {
  headers: Record<string, string> | undefined
  onChange: (next: Record<string, string>) => void
}) {
  const [raw, setRaw] = useState(() =>
    headers && Object.keys(headers).length > 0 ? JSON.stringify(headers, null, 2) : '{"Content-Type": "application/json"}',
  )
  const [parseErr, setParseErr] = useState(false)

  return (
    <div className="sp-field">
      <label className="sp-label">请求头 JSON（可选，支持 {'{{user_input}}'}）</label>
      <textarea
        className="sp-textarea"
        style={{ minHeight: 48 }}
        value={raw}
        onChange={(e) => {
          const val = e.target.value
          setRaw(val)
          if (!val.trim()) {
            setParseErr(false)
            onChange({})
            return
          }
          try {
            const parsed = JSON.parse(val) as unknown
            if (parsed && typeof parsed === 'object' && !Array.isArray(parsed)) {
              const out: Record<string, string> = {}
              for (const [k, v] of Object.entries(parsed as Record<string, unknown>)) {
                if (k.trim() && v !== undefined && v !== null) out[k.trim()] = String(v)
              }
              setParseErr(false)
              onChange(out)
            } else {
              setParseErr(true)
            }
          } catch {
            setParseErr(true)
          }
        }}
      />
      {parseErr && <div className="sp-inspect-hint is-err">请求头需为合法 JSON 对象</div>}
    </div>
  )
}

export function DrilldownProfilesEditor({
  profiles,
  pickNotice,
  onChange,
  onRequestPick,
  onTestDrilldown,
  inspect,
}: DrilldownProfilesEditorProps) {
  const [testingProfileId, setTestingProfileId] = useState<string | null>(null)
  const [testResults, setTestResults] = useState<Record<string, DrilldownTestResult>>({})
  const [rawJsonStepProfiles, setRawJsonStepProfiles] = useState<Record<string, boolean>>({})
  const [rawJsonStepErrors, setRawJsonStepErrors] = useState<Record<string, string>>({})
  const totalActions = profiles.reduce((acc, p) => acc + (p.actions?.length || 0), 0)

  const addResolveStep = (profileId: string) => {
    updateProfile(profileId, (p) => {
      const prev = p.detailUrlResolveSteps || []
      const nextStep: WatchDetailUrlResolveStep = {
        url: '',
        method: prev.length === 0 ? 'GET' : 'POST',
        extractPath: '',
        ...(prev.length === 0 ? { saveAs: 'step1', parseQueryParams: true } : {}),
      }
      return { ...p, detailUrlResolveSteps: [...prev, nextStep] }
    })
  }

  const updateResolveStep = (
    profileId: string,
    stepIdx: number,
    patch: Partial<WatchDetailUrlResolveStep>,
  ) => {
    updateProfile(profileId, (p) => {
      const steps = (p.detailUrlResolveSteps || []).map((s, idx) =>
        idx === stepIdx ? { ...s, ...patch } : s,
      )
      return { ...p, detailUrlResolveSteps: steps }
    })
  }

  const removeResolveStep = (profileId: string, stepIdx: number) => {
    updateProfile(profileId, (p) => {
      const steps = (p.detailUrlResolveSteps || []).filter((_, idx) => idx !== stepIdx)
      return { ...p, detailUrlResolveSteps: steps.length > 0 ? steps : undefined }
    })
  }

  const moveResolveStep = (profileId: string, stepIdx: number, delta: -1 | 1) => {
    updateProfile(profileId, (p) => {
      const steps = [...(p.detailUrlResolveSteps || [])]
      const targetIdx = stepIdx + delta
      if (targetIdx < 0 || targetIdx >= steps.length) return p
      const [moved] = steps.splice(stepIdx, 1)
      steps.splice(targetIdx, 0, moved)
      return { ...p, detailUrlResolveSteps: steps }
    })
  }

  const handleTestDrilldown = async (profileId: string) => {
    if (!onTestDrilldown || testingProfileId) return
    setTestingProfileId(profileId)
    try {
      const res = await onTestDrilldown(profileId)
      setTestResults((prev) => ({ ...prev, [profileId]: res }))
    } catch (err) {
      setTestResults((prev) => ({
        ...prev,
        [profileId]: {
          ok: false,
          error: err instanceof Error ? err.message : '测试下钻失败',
        },
      }))
    } finally {
      setTestingProfileId(null)
    }
  }

  const addProfile = () => {
    const nextIdx = profiles.length + 1
    onChange([
      ...profiles,
      createEmptyDrilldownProfile({
        name: `分型 ${nextIdx}`,
      }),
    ])
  }

  const updateProfile = (profileId: string, updater: (p: WatchDrilldownProfile) => WatchDrilldownProfile) => {
    onChange(profiles.map((p) => (p.id === profileId ? updater(p) : p)))
  }

  const removeProfile = (profileId: string) => {
    onChange(profiles.filter((p) => p.id !== profileId))
  }

  const addField = (profileId: string) => {
    updateProfile(profileId, (p) => ({
      ...p,
      fields: [...p.fields, createEmptyDrilldownField()],
    }))
  }

  const updateField = (profileId: string, fieldIdx: number, patch: Partial<WatchDrilldownField>) => {
    updateProfile(profileId, (p) => ({
      ...p,
      fields: p.fields.map((f, i) => (i === fieldIdx ? { ...f, ...patch } : f)),
    }))
  }

  const removeField = (profileId: string, fieldIdx: number) => {
    updateProfile(profileId, (p) => ({
      ...p,
      fields: p.fields.filter((_, i) => i !== fieldIdx),
    }))
  }

  const addSubField = (profileId: string, fieldIdx: number) => {
    updateProfile(profileId, (p) => ({
      ...p,
      fields: p.fields.map((f, i) =>
        i === fieldIdx
          ? {
              ...f,
              subFields: [
                ...(f.subFields || []),
                createEmptyDrilldownSubField({
                  name: `子项${(f.subFields?.length || 0) + 1}`,
                }),
              ],
            }
          : f,
      ),
    }))
  }

  const updateSubField = (
    profileId: string,
    fieldIdx: number,
    subIdx: number,
    patch: Partial<WatchDrilldownSubField>,
  ) => {
    updateProfile(profileId, (p) => ({
      ...p,
      fields: p.fields.map((f, i) =>
        i === fieldIdx
          ? {
              ...f,
              subFields: (f.subFields || []).map((sf, j) => (j === subIdx ? { ...sf, ...patch } : sf)),
            }
          : f,
      ),
    }))
  }

  const removeSubField = (profileId: string, fieldIdx: number, subIdx: number) => {
    updateProfile(profileId, (p) => ({
      ...p,
      fields: p.fields.map((f, i) =>
        i === fieldIdx
          ? {
              ...f,
              subFields: (f.subFields || []).filter((_, j) => j !== subIdx),
            }
          : f,
      ),
    }))
  }

  const addAction = (profileId: string) => {
    updateProfile(profileId, (p) => ({
      ...p,
      actions: [
        ...p.actions,
        createEmptyActionTemplate({
          label: p.actions.length === 0 ? '同意' : `操作 ${p.actions.length + 1}`,
          style: p.actions.length === 0 ? 'primary' : 'default',
          steps: [createEmptyActionStep({ type: 'click', selector: '' })],
        }),
      ],
    }))
  }

  const updateAction = (
    profileId: string,
    actionId: string,
    updater: (a: SentinelActionTemplate) => SentinelActionTemplate,
  ) => {
    updateProfile(profileId, (p) => ({
      ...p,
      actions: p.actions.map((a) => (a.id === actionId ? updater(a) : a)),
    }))
  }

  const removeAction = (profileId: string, actionId: string) => {
    updateProfile(profileId, (p) => ({
      ...p,
      actions: p.actions.filter((a) => a.id !== actionId),
    }))
  }

  const addStep = (profileId: string, actionId: string, type: SentinelActionStepType = 'click') => {
    updateAction(profileId, actionId, (a) => ({
      ...a,
      steps: [
        ...a.steps,
        type === 'wait'
          ? createEmptyActionStep({ type: 'wait', ms: 400, selector: undefined })
          : type === 'fill'
            ? createEmptyActionStep({ type: 'fill', selector: a.input_selector || '', value_from: 'user_input' })
            : type === 'select'
              ? createEmptyActionStep({ type: 'select', selector: '', value_from: 'static', optional: true })
              : createEmptyActionStep({ type: 'click', selector: '' }),
      ],
    }))
  }

  const updateStep = (
    profileId: string,
    actionId: string,
    stepIdx: number,
    patch: Partial<SentinelActionStep>,
  ) => {
    updateAction(profileId, actionId, (a) => ({
      ...a,
      steps: a.steps.map((s, i) => (i === stepIdx ? { ...s, ...patch } : s)),
    }))
  }

  const removeStep = (profileId: string, actionId: string, stepIdx: number) => {
    updateAction(profileId, actionId, (a) => ({
      ...a,
      steps: a.steps.filter((_, i) => i !== stepIdx),
    }))
  }

  const moveStep = (profileId: string, actionId: string, stepIdx: number, delta: -1 | 1) => {
    updateAction(profileId, actionId, (a) => {
      const next = [...a.steps]
      const target = stepIdx + delta
      if (target < 0 || target >= next.length) return a
      const [item] = next.splice(stepIdx, 1)
      next.splice(target, 0, item)
      return { ...a, steps: next }
    })
  }

  const bindSelectorInspect = (
    key: string,
    selector: string,
    label: string,
    mode: 'rows' | 'column' | 'single' = 'single',
    rowSelector?: string,
  ) => ({
    onMouseEnter: () => {
      if (selector.trim()) {
        inspect.onInspect({ key, mode, rowSelector, selector, label }, 'hover')
      }
    },
    onMouseLeave: () => inspect.onLeave(key),
    onFocus: () => {
      if (selector.trim()) {
        inspect.onInspect({ key, mode, rowSelector, selector, label }, 'focus')
      }
    },
    onBlur: () => inspect.onBlur(key),
  })

  return (
    <section className="sp-card sp-drilldown-section" aria-label="分型下钻与可执行动作">
      <details className="sp-drilldown-disclosure" open={profiles.length > 0}>
        <summary className="sp-drilldown-summary">
          <span className="sp-drilldown-summary-title">分型下钻与可执行动作</span>
          <span className="sp-count-box">
            {profiles.length > 0 ? `${profiles.length} 分型 · ${totalActions} 动作` : '可选'}
          </span>
        </summary>

        <div className="sp-drilldown-body">
          <p className="sp-muted">
            为同一列表的不同条目类型配置下钻详情提取（支持按详情 URL、关键词或列表字段分流）以及详情页可执行动作。打开任意一条详情页后，可直接点选页面字段与操作按钮。
          </p>

          {pickNotice && <div className="sp-banner ok">{pickNotice}</div>}

          {profiles.length === 0 ? (
            <button type="button" className="sp-btn sm full" onClick={addProfile}>
              <PlusIcon size={12} /> 添加第一个分型下钻配置
            </button>
          ) : (
            <>
              {profiles.map((profile, pIdx) => (
                <details key={profile.id} className="sp-profile-card" open>
                  <summary className="sp-profile-summary">
                    <span className="sp-profile-summary-name">
                      {profile.name.trim() || `分型 ${pIdx + 1}`}
                    </span>
                    <span className="sp-profile-summary-meta">
                      {DETAIL_MODE_LABELS[profile.detailMode]} · {profile.fields.length}字段 ·{' '}
                      {profile.actions.length}动作
                    </span>
                  </summary>

                  <div className="sp-profile-body">
                    <div className="sp-field-grid">
                      <div className="sp-field">
                        <label className="sp-label">分型名称</label>
                        <input
                          className="sp-input"
                          value={profile.name}
                          onChange={(e) =>
                            updateProfile(profile.id, (p) => ({ ...p, name: e.target.value }))
                          }
                          placeholder="例如：变更单 / 客服工单 / 商品详情"
                        />
                      </div>
                      <div className="sp-field">
                        <label className="sp-label">详情下钻方式</label>
                        <select
                          className="sp-select"
                          value={profile.detailMode}
                          onChange={(e) =>
                            updateProfile(profile.id, (p) => ({
                              ...p,
                              detailMode: e.target.value as WatchDrilldownProfile['detailMode'],
                            }))
                          }
                        >
                          <option value="tab">后台标签页（SPA 推荐）</option>
                          <option value="fetch">免标签 Fetch（静态 HTML）</option>
                          <option value="click_row">模拟点击列表行（弹窗/抽屉）</option>
                        </select>
                      </div>
                    </div>

                    {/* Matching & Routing Rules */}
                    <div className="sp-drill-subbox">
                      <span className="sp-drill-subhead">路由匹配条件（全空为默认兜底分型，填多项需同时满足）</span>
                      <div className="sp-field-grid">
                        <div className="sp-field">
                          <label className="sp-label">详情 URL 匹配</label>
                          <input
                            className="sp-input sp-mono"
                            value={profile.matchUrlPattern}
                            onChange={(e) =>
                              updateProfile(profile.id, (p) => ({ ...p, matchUrlPattern: e.target.value }))
                            }
                            placeholder="如 */orders/* 或 /detail\/view/"
                          />
                        </div>
                        <div className="sp-field">
                          <label className="sp-label">条目关键词匹配</label>
                          <input
                            className="sp-input"
                            value={profile.matchKeyword}
                            onChange={(e) =>
                              updateProfile(profile.id, (p) => ({ ...p, matchKeyword: e.target.value }))
                            }
                            placeholder="如 变更|工单|订单"
                          />
                        </div>
                      </div>
                      <div className="sp-field-grid">
                        <div className="sp-field">
                          <label className="sp-label">列表字段名（可选）</label>
                          <input
                            className="sp-input sp-mono"
                            value={profile.matchField}
                            onChange={(e) =>
                              updateProfile(profile.id, (p) => ({ ...p, matchField: e.target.value }))
                            }
                            placeholder="如 category / type"
                          />
                        </div>
                        <div className="sp-field">
                          <label className="sp-label">字段值匹配</label>
                          <input
                            className="sp-input sp-mono"
                            value={profile.matchFieldPattern}
                            onChange={(e) =>
                              updateProfile(profile.id, (p) => ({
                                ...p,
                                matchFieldPattern: e.target.value,
                              }))
                            }
                            placeholder="如 high|pending"
                          />
                        </div>
                      </div>
                      <div className="sp-field-grid">
                        <div className="sp-field">
                          <label className="sp-label">详情链接字段名（留空自动识别）</label>
                          <input
                            className="sp-input sp-mono"
                            value={profile.linkField}
                            onChange={(e) =>
                              updateProfile(profile.id, (p) => ({ ...p, linkField: e.target.value }))
                            }
                            placeholder="如 detailUrl / itemLink"
                          />
                        </div>
                        {profile.detailMode === 'click_row' && (
                          <div className="sp-field">
                            <label className="sp-label">行内点击元素选择器</label>
                            <input
                              className="sp-input sp-mono"
                              value={profile.clickTargetSelector}
                              onChange={(e) =>
                                updateProfile(profile.id, (p) => ({
                                  ...p,
                                  clickTargetSelector: e.target.value,
                                }))
                              }
                              placeholder="如 a.title 或 td:first-child"
                            />
                          </div>
                        )}
                      </div>
                      <div className="sp-field">
                        <label className="sp-label">详情页 URL 模板（可选）</label>
                        <input
                          className="sp-input sp-mono"
                          value={profile.detailUrlTemplate || ''}
                          onChange={(e) =>
                            updateProfile(profile.id, (p) => ({
                              ...p,
                              detailUrlTemplate: e.target.value,
                            }))
                          }
                          placeholder="如 https://app.example.com/detail?id={{id}}；留空则在来源列表页按标题自动点击下钻"
                        />
                      </div>

                      {/* Visual Multi-Step API Jump URL Resolver */}
                      <div
                        className="sp-field"
                        style={{
                          marginTop: 6,
                          padding: 8,
                          border: '1px solid var(--border)',
                          borderRadius: 8,
                          background: 'var(--bg-subtle, rgba(0,0,0,0.02))',
                        }}
                      >
                        <div className="sp-row-between" style={{ gap: 6, flexWrap: 'wrap' }}>
                          <span className="sp-label" style={{ margin: 0, fontWeight: 600 }}>
                            多步 API 跳转解析
                            {profile.detailUrlResolveSteps?.length
                              ? ` · ${profile.detailUrlResolveSteps.length} 步`
                              : '（可选）'}
                          </span>
                          <div className="sp-row" style={{ gap: 4 }}>
                            <button
                              type="button"
                              className="sp-flat-act"
                              onClick={() =>
                                setRawJsonStepProfiles((prev) => ({
                                  ...prev,
                                  [profile.id]: !prev[profile.id],
                                }))
                              }
                            >
                              {rawJsonStepProfiles[profile.id] ? '可视化视图' : 'JSON 视图'}
                            </button>
                            <button
                              type="button"
                              className="sp-flat-act is-primary"
                              onClick={() => {
                                setRawJsonStepProfiles((prev) => ({ ...prev, [profile.id]: false }))
                                addResolveStep(profile.id)
                              }}
                            >
                              <PlusIcon size={11} /> 添加步骤
                            </button>
                          </div>
                        </div>

                        {Boolean(profile.detailUrlResolveSteps?.length) && (
                          <div
                            style={{
                              display: 'flex',
                              flexWrap: 'wrap',
                              alignItems: 'center',
                              gap: 4,
                              marginTop: 6,
                              fontSize: 11,
                              color: 'var(--muted)',
                            }}
                          >
                            <span className="sp-badge">{'{{id}}'}</span>
                            {(profile.detailUrlResolveSteps || []).map((st, idx) => (
                              <span key={idx} style={{ display: 'inline-flex', alignItems: 'center', gap: 4 }}>
                                <span>→</span>
                                <span className="sp-badge">
                                  #{idx + 1} {(st.method || (st.body ? 'POST' : 'GET')).toUpperCase()}
                                  {st.saveAs ? ` → ${st.saveAs}` : ''}
                                </span>
                              </span>
                            ))}
                            <span>→</span>
                            <span className="sp-badge">目标详情 URL</span>
                          </div>
                        )}

                        {rawJsonStepProfiles[profile.id] ? (
                          <div style={{ marginTop: 6 }}>
                            <textarea
                              className="sp-input sp-mono"
                              rows={6}
                              defaultValue={
                                profile.detailUrlResolveSteps?.length
                                  ? JSON.stringify(profile.detailUrlResolveSteps, null, 2)
                                  : ''
                              }
                              key={`${profile.id}_${JSON.stringify(profile.detailUrlResolveSteps || [])}`}
                              onBlur={(e) => {
                                const raw = e.target.value.trim()
                                if (!raw) {
                                  setRawJsonStepErrors((prev) => ({ ...prev, [profile.id]: '' }))
                                  updateProfile(profile.id, (p) => ({ ...p, detailUrlResolveSteps: undefined }))
                                  return
                                }
                                try {
                                  const parsed = JSON.parse(raw)
                                  if (!Array.isArray(parsed)) {
                                    setRawJsonStepErrors((prev) => ({ ...prev, [profile.id]: '需为 JSON 数组' }))
                                    return
                                  }
                                  setRawJsonStepErrors((prev) => ({ ...prev, [profile.id]: '' }))
                                  updateProfile(profile.id, (p) => ({ ...p, detailUrlResolveSteps: parsed }))
                                } catch {
                                  setRawJsonStepErrors((prev) => ({ ...prev, [profile.id]: 'JSON 格式无效，未覆盖原配置' }))
                                }
                              }}
                              placeholder='[{"url":"https://api.example.com/item/{{id}}","method":"GET","extractPath":"data.jumpUrl","saveAs":"jumpUrl"}]'
                            />
                            {rawJsonStepErrors[profile.id] && (
                              <div className="sp-inspect-hint is-err">{rawJsonStepErrors[profile.id]}</div>
                            )}
                          </div>
                        ) : (profile.detailUrlResolveSteps || []).length === 0 ? (
                          <p className="sp-muted" style={{ margin: '6px 0 0', fontSize: 11 }}>
                            适用于目标详情链接需先调接口换取一次性跳转地址 / 临时登录票据的站点，自动复用当前站点会话头与 Cookie。
                          </p>
                        ) : (
                          <div style={{ display: 'flex', flexDirection: 'column', gap: 6, marginTop: 6 }}>
                            {(profile.detailUrlResolveSteps || []).map((step, sIdx, arr) => {
                              const method = (step.method || (step.body ? 'POST' : 'GET')).toUpperCase() as 'GET' | 'POST'
                              const isLast = sIdx === arr.length - 1
                              const saveKey = (step.saveAs || '').trim()
                              return (
                                <div key={sIdx} className="sp-scrape-field-row" style={{ padding: 8, gap: 6 }}>
                                  <div className="sp-row-between" style={{ gap: 6 }}>
                                    <div className="sp-row" style={{ gap: 6, alignItems: 'center' }}>
                                      <span className="sp-badge">步骤 {sIdx + 1}</span>
                                      <select
                                        className="sp-select"
                                        style={{ width: 78, padding: '2px 6px' }}
                                        value={method}
                                        onChange={(e) =>
                                          updateResolveStep(profile.id, sIdx, {
                                            method: e.target.value as 'GET' | 'POST',
                                          })
                                        }
                                      >
                                        <option value="GET">GET</option>
                                        <option value="POST">POST</option>
                                      </select>
                                      {isLast && (
                                        <span style={{ fontSize: 11, color: 'var(--muted)' }}>
                                          输出最终详情 URL
                                        </span>
                                      )}
                                    </div>
                                    <div className="sp-row" style={{ gap: 2 }}>
                                      <button
                                        type="button"
                                        className="sp-icon-btn"
                                        title="上移"
                                        disabled={sIdx === 0}
                                        onClick={() => moveResolveStep(profile.id, sIdx, -1)}
                                      >
                                        ↑
                                      </button>
                                      <button
                                        type="button"
                                        className="sp-icon-btn"
                                        title="下移"
                                        disabled={isLast}
                                        onClick={() => moveResolveStep(profile.id, sIdx, 1)}
                                      >
                                        ↓
                                      </button>
                                      <button
                                        type="button"
                                        className="sp-icon-btn"
                                        title="删除步骤"
                                        onClick={() => removeResolveStep(profile.id, sIdx)}
                                      >
                                        <TrashIcon size={12} />
                                      </button>
                                    </div>
                                  </div>

                                  <div className="sp-field">
                                    <label className="sp-label">请求 URL（支持 {'{{字段名}}'} 或上一步变量）</label>
                                    <input
                                      className="sp-input sp-mono"
                                      value={step.url}
                                      onChange={(e) =>
                                        updateResolveStep(profile.id, sIdx, { url: e.target.value })
                                      }
                                      placeholder="如 https://api.example.com/item/get-url/{{id}}"
                                    />
                                  </div>

                                  <div className="sp-field-grid">
                                    <div className="sp-field">
                                      <label className="sp-label">JSON 提取路径</label>
                                      <input
                                        className="sp-input sp-mono"
                                        value={step.extractPath}
                                        onChange={(e) =>
                                          updateResolveStep(profile.id, sIdx, { extractPath: e.target.value })
                                        }
                                        placeholder="如 data.content.url"
                                      />
                                    </div>
                                    <div className="sp-field">
                                      <label className="sp-label">存为变量（最后一步可留空）</label>
                                      <input
                                        className="sp-input sp-mono"
                                        value={step.saveAs || ''}
                                        onChange={(e) =>
                                          updateResolveStep(profile.id, sIdx, {
                                            saveAs: e.target.value || undefined,
                                          })
                                        }
                                        placeholder={isLast ? '留空直接作为详情 URL' : '如 jumpUrl'}
                                      />
                                    </div>
                                  </div>

                                  {saveKey && (
                                    <label className="sp-check" style={{ fontSize: 11 }}>
                                      <input
                                        type="checkbox"
                                        checked={step.parseQueryParams !== false}
                                        onChange={(e) =>
                                          updateResolveStep(profile.id, sIdx, {
                                            parseQueryParams: e.target.checked,
                                          })
                                        }
                                      />
                                      <span>
                                        自动拆分 URL 查询参数（下一步可用 {`{{${saveKey}}}`}
                                        {step.parseQueryParams !== false ? ` 与 {{${saveKey}.参数名}}` : ''}）
                                      </span>
                                    </label>
                                  )}

                                  {method === 'POST' && (
                                    <div className="sp-field">
                                      <label className="sp-label">POST 请求体模板（JSON，自动转义变量）</label>
                                      <textarea
                                        className="sp-input sp-mono"
                                        rows={3}
                                        value={step.body || ''}
                                        onChange={(e) =>
                                          updateResolveStep(profile.id, sIdx, { body: e.target.value })
                                        }
                                        placeholder='{"id":"{{id}}","target":"{{jumpUrl.target}}"}'
                                      />
                                    </div>
                                  )}
                                </div>
                              )
                            })}
                          </div>
                        )}
                      </div>
                    </div>

                    {/* Detail Field Extraction */}
                    <div className="sp-drill-subbox">
                      <div className="sp-row-between" style={{ flexWrap: 'wrap', gap: 4 }}>
                        <span className="sp-drill-subhead">详情页字段提取</span>
                        <div className="sp-row" style={{ gap: 4, flexWrap: 'wrap' }}>
                          <button
                            type="button"
                            className="sp-flat-act is-primary"
                            onClick={() =>
                              onRequestPick({
                                purpose: 'watch_detail_field',
                                profileId: profile.id,
                              })
                            }
                          >
                            <CrosshairIcon size={11} /> 点选字段
                          </button>
                          <button
                            type="button"
                            className="sp-flat-act is-primary"
                            title="点选多行列表容器（如流转意见），再逐个点选行内人名与操作自动组合排版"
                            onClick={() =>
                              onRequestPick({
                                purpose: 'watch_detail_list_row',
                                profileId: profile.id,
                              })
                            }
                          >
                            <CrosshairIcon size={11} /> 点选列表组合
                          </button>
                          <button
                            type="button"
                            className="sp-flat-act"
                            onClick={() => addField(profile.id)}
                          >
                            <PlusIcon size={11} /> 手动加
                          </button>
                        </div>
                      </div>

                      <div className="sp-row" style={{ gap: 12, flexWrap: 'wrap' }}>
                        <label className="sp-check">
                          <input
                            type="checkbox"
                            checked={profile.autoExtractBody}
                            onChange={(e) =>
                              updateProfile(profile.id, (p) => ({
                                ...p,
                                autoExtractBody: e.target.checked,
                              }))
                            }
                          />
                          <span>自动提取详情正文与表单键值</span>
                        </label>
                        <label className="sp-check">
                          <input
                            type="checkbox"
                            checked={Boolean(profile.captureScreenshot)}
                            onChange={(e) =>
                              updateProfile(profile.id, (p) => ({
                                ...p,
                                captureScreenshot: e.target.checked,
                              }))
                            }
                          />
                          <span>可见时附带截图</span>
                        </label>
                      </div>

                      <div className="sp-row" style={{ gap: 8, flexWrap: 'wrap', alignItems: 'center' }}>
                        <label className="sp-check">
                          <input
                            type="checkbox"
                            checked={Boolean(profile.refreshPendingDetails)}
                            onChange={(e) =>
                              updateProfile(profile.id, (p) => ({
                                ...p,
                                refreshPendingDetails: e.target.checked,
                                refreshIntervalMin: clampRefreshIntervalMin(p.refreshIntervalMin),
                              }))
                            }
                          />
                          <span>定期重抓条目详情（追踪详情字段与进度变化）</span>
                        </label>
                        {profile.refreshPendingDetails && (
                          <span className="sp-row" style={{ gap: 4, fontSize: 12, alignItems: 'center' }}>
                            <span>每</span>
                            <input
                              type="number"
                              min={2}
                              max={180}
                              className="sp-input"
                              style={{ width: 58, padding: '2px 6px', textAlign: 'center' }}
                              value={clampRefreshIntervalMin(profile.refreshIntervalMin)}
                              onChange={(e) =>
                                updateProfile(profile.id, (p) => ({
                                  ...p,
                                  refreshIntervalMin: clampRefreshIntervalMin(Number(e.target.value)),
                                }))
                              }
                            />
                            <span>分钟</span>
                          </span>
                        )}
                      </div>

                      {profile.fields.map((field, fIdx) => {
                        const hintKey = `dp_${profile.id}_f_${fIdx}`
                        const isListField = field.extractType === 'list'
                        const fieldKeyId = field.id || `idx_${fIdx}`
                        return (
                          <div key={field.id || fIdx} className="sp-scrape-field-row">
                            <div className="sp-row" style={{ gap: 4 }}>
                              <input
                                className="sp-input"
                                style={{ flex: 1 }}
                                value={field.name}
                                onChange={(e) => updateField(profile.id, fIdx, { name: e.target.value })}
                                placeholder={isListField ? '字段名（如 处理记录）' : '字段名（如 金额/发起人）'}
                              />
                              <select
                                className="sp-select"
                                style={{ width: 96 }}
                                value={field.extractType}
                                onChange={(e) => {
                                  const nextType = e.target.value as ScrapeExtractType
                                  updateField(profile.id, fIdx, {
                                    extractType: nextType,
                                    ...(nextType === 'list' && !field.joiner ? { joiner: ' · ', maxItems: 30 } : {}),
                                  })
                                }}
                              >
                                <option value="text">文本</option>
                                <option value="list">列表组合</option>
                                <option value="price">金额</option>
                                <option value="href">链接</option>
                                <option value="src">图片</option>
                                <option value="attr">属性</option>
                                <option value="html">HTML</option>
                              </select>
                              <button
                                type="button"
                                className="sp-flat-act is-danger"
                                aria-label="删除字段"
                                onClick={() => removeField(profile.id, fIdx)}
                              >
                                <TrashIcon size={12} />
                              </button>
                            </div>
                            <div className="sp-row" style={{ gap: 4 }}>
                              <input
                                className="sp-input sp-mono"
                                style={{ flex: 1 }}
                                value={field.selector}
                                {...bindSelectorInspect(
                                  hintKey,
                                  field.selector,
                                  field.name || `详情字段${fIdx + 1}`,
                                  isListField ? 'rows' : 'single',
                                )}
                                onChange={(e) => {
                                  const val = e.target.value
                                  updateField(profile.id, fIdx, { selector: val })
                                  if (val.trim()) {
                                    inspect.onInspect(
                                      {
                                        key: hintKey,
                                        mode: isListField ? 'rows' : 'single',
                                        selector: val,
                                        label: field.name || `详情字段${fIdx + 1}`,
                                      },
                                      'focus',
                                    )
                                  }
                                }}
                                placeholder={
                                  isListField
                                    ? '多行容器选择器（如 div.wf-req-sign-list-content）'
                                    : '详情页 CSS 选择器'
                                }
                              />
                              {isListField && (
                                <button
                                  type="button"
                                  className="sp-flat-act"
                                  title="在详情页重新点选多行列表容器"
                                  onClick={() =>
                                    onRequestPick({
                                      purpose: 'watch_detail_list_row',
                                      profileId: profile.id,
                                      fieldId: fieldKeyId,
                                    })
                                  }
                                >
                                  <CrosshairIcon size={11} /> 选行容器
                                </button>
                              )}
                              {field.extractType === 'attr' && (
                                <input
                                  className="sp-input sp-mono"
                                  style={{ width: 92 }}
                                  value={field.attrName || ''}
                                  onChange={(e) =>
                                    updateField(profile.id, fIdx, { attrName: e.target.value })
                                  }
                                  placeholder="属性名"
                                />
                              )}
                            </div>
                            {isListField && (
                              <div
                                style={{
                                  marginTop: 6,
                                  padding: '6px 8px',
                                  borderRadius: 6,
                                  background: 'rgba(0,0,0,0.03)',
                                  border: '1px dashed rgba(0,0,0,0.12)',
                                  display: 'flex',
                                  flexDirection: 'column',
                                  gap: 6,
                                }}
                              >
                                <div className="sp-row-between" style={{ gap: 6, flexWrap: 'wrap' }}>
                                  <span style={{ fontSize: 11.5, fontWeight: 600, opacity: 0.85 }}>
                                    行内子项（每行按顺序拼接）
                                  </span>
                                  <div className="sp-row" style={{ gap: 4 }}>
                                    <button
                                      type="button"
                                      className="sp-flat-act is-primary"
                                      disabled={!field.selector.trim()}
                                      title={
                                        field.selector.trim()
                                          ? '点击页面行内的人名、操作、时间等子元素，自动计算相对选择器'
                                          : '请先点选或填写上方的多行容器选择器'
                                      }
                                      onClick={() =>
                                        onRequestPick({
                                          purpose: 'watch_detail_list_subfield',
                                          profileId: profile.id,
                                          fieldId: fieldKeyId,
                                          rowSelector: field.selector.trim(),
                                        })
                                      }
                                    >
                                      <CrosshairIcon size={10} /> 点选子项
                                    </button>
                                    <button
                                      type="button"
                                      className="sp-flat-act"
                                      onClick={() => addSubField(profile.id, fIdx)}
                                    >
                                      <PlusIcon size={10} /> 手动加
                                    </button>
                                  </div>
                                </div>

                                <div className="sp-row" style={{ gap: 6, fontSize: 11.5, alignItems: 'center' }}>
                                  <span style={{ opacity: 0.75 }}>拼接符</span>
                                  <select
                                    className="sp-select"
                                    style={{ width: 84, padding: '2px 6px', fontSize: 11.5 }}
                                    value={field.joiner ?? ' · '}
                                    onChange={(e) =>
                                      updateField(profile.id, fIdx, { joiner: e.target.value })
                                    }
                                  >
                                    <option value=" · "> · </option>
                                    <option value=" | "> | </option>
                                    <option value=" - "> - </option>
                                    <option value=" ">空格</option>
                                  </select>
                                  <span style={{ opacity: 0.75, marginLeft: 4 }}>最多</span>
                                  <input
                                    type="number"
                                    min={1}
                                    max={100}
                                    className="sp-input"
                                    style={{ width: 52, padding: '2px 6px', fontSize: 11.5, textAlign: 'center' }}
                                    value={field.maxItems || 30}
                                    onChange={(e) =>
                                      updateField(profile.id, fIdx, {
                                        maxItems: Math.max(1, Math.min(100, Number(e.target.value) || 30)),
                                      })
                                    }
                                  />
                                  <span style={{ opacity: 0.75 }}>行</span>
                                </div>

                                {(field.subFields || []).length === 0 ? (
                                  <div className="sp-muted" style={{ fontSize: 11.5, margin: 0 }}>
                                    未配置子项时将提取每行完整文本；点「点选子项」可只抓人名、操作、时间等组成整洁单行。
                                  </div>
                                ) : (
                                  (field.subFields || []).map((sf, sfIdx) => {
                                    const sfHintKey = `${hintKey}_sf_${sfIdx}`
                                    return (
                                      <div key={sf.id || sfIdx} style={{ display: 'flex', flexDirection: 'column', gap: 3 }}>
                                        <div className="sp-row" style={{ gap: 4 }}>
                                          <input
                                            className="sp-input"
                                            style={{ width: 78, fontSize: 11.5 }}
                                            value={sf.name}
                                            onChange={(e) =>
                                              updateSubField(profile.id, fIdx, sfIdx, { name: e.target.value })
                                            }
                                            placeholder="如 人名"
                                          />
                                          <input
                                            className="sp-input sp-mono"
                                            style={{ flex: 1, fontSize: 11.5 }}
                                            value={sf.selector}
                                            {...bindSelectorInspect(
                                              sfHintKey,
                                              sf.selector,
                                              `${field.name || '列表'} · ${sf.name || `子项${sfIdx + 1}`}`,
                                              'column',
                                              field.selector,
                                            )}
                                            onChange={(e) => {
                                              const val = e.target.value
                                              updateSubField(profile.id, fIdx, sfIdx, { selector: val })
                                              if (val.trim() && field.selector.trim()) {
                                                inspect.onInspect(
                                                  {
                                                    key: sfHintKey,
                                                    mode: 'column',
                                                    rowSelector: field.selector.trim(),
                                                    selector: val,
                                                    label: `${field.name || '列表'} · ${sf.name || `子项${sfIdx + 1}`}`,
                                                  },
                                                  'focus',
                                                )
                                              }
                                            }}
                                            placeholder="行内相对 CSS 选择器"
                                          />
                                          <button
                                            type="button"
                                            className="sp-flat-act is-danger"
                                            aria-label="删除子项"
                                            onClick={() => removeSubField(profile.id, fIdx, sfIdx)}
                                          >
                                            <TrashIcon size={11} />
                                          </button>
                                        </div>
                                        {inspect.inspectHint?.key === sfHintKey && (
                                          <div
                                            className={`sp-inspect-hint ${inspect.inspectHint.ok ? 'is-ok' : 'is-err'}`}
                                          >
                                            {inspect.inspectHint.text}
                                          </div>
                                        )}
                                      </div>
                                    )
                                  })
                                )}
                              </div>
                            )}
                            {inspect.inspectHint?.key === hintKey && (
                              <div
                                className={`sp-inspect-hint ${inspect.inspectHint.ok ? 'is-ok' : 'is-err'}`}
                              >
                                {inspect.inspectHint.text}
                              </div>
                            )}
                          </div>
                        )
                      })}
                    </div>

                    {/* Declared Executable Actions */}
                    <div className="sp-drill-subbox">
                      <div className="sp-row-between">
                        <span className="sp-drill-subhead">
                          可执行动作（{profile.actions.length}）
                        </span>
                        <div className="sp-row" style={{ gap: 4 }}>
                          <button
                            type="button"
                            className="sp-flat-act is-primary"
                            onClick={() =>
                              onRequestPick({
                                purpose: 'watch_action_button',
                                profileId: profile.id,
                              })
                            }
                          >
                            <CrosshairIcon size={11} /> 点选按钮建动作
                          </button>
                          <button
                            type="button"
                            className="sp-flat-act"
                            onClick={() => addAction(profile.id)}
                          >
                            <PlusIcon size={11} /> 手动添加
                          </button>
                        </div>
                      </div>

                      {profile.actions.map((act) => {
                        const inputHintKey = `dp_${profile.id}_a_${act.id}_inp`
                        return (
                          <div key={act.id} className="sp-drill-action-card">
                            <div className="sp-row" style={{ gap: 5 }}>
                              <input
                                className="sp-input"
                                style={{ flex: 1 }}
                                value={act.label}
                                onChange={(e) =>
                                  updateAction(profile.id, act.id, (a) => ({
                                    ...a,
                                    label: e.target.value,
                                  }))
                                }
                                placeholder="动作名称（如 同意 / 驳回）"
                              />
                              <select
                                className="sp-select"
                                style={{ width: 82 }}
                                value={act.style}
                                onChange={(e) =>
                                  updateAction(profile.id, act.id, (a) => ({
                                    ...a,
                                    style: e.target.value as SentinelActionStyle,
                                  }))
                                }
                              >
                                <option value="primary">主操作</option>
                                <option value="default">普通</option>
                                <option value="danger">警示</option>
                              </select>
                              <button
                                type="button"
                                className="sp-flat-act is-danger"
                                aria-label="删除动作"
                                onClick={() => removeAction(profile.id, act.id)}
                              >
                                <TrashIcon size={12} />
                              </button>
                            </div>

                            <div className="sp-row-between">
                              <select
                                className="sp-select"
                                style={{ width: '56%' }}
                                value={act.kind}
                                onChange={(e) => {
                                  const nextKind = e.target.value as SentinelActionKind
                                  updateAction(profile.id, act.id, (a) => ({
                                    ...a,
                                    kind: nextKind,
                                    ...(nextKind === 'api_replay' && !a.api_replay
                                      ? {
                                          api_replay: {
                                            url: '',
                                            method: 'POST',
                                            headers: { 'Content-Type': 'application/json' },
                                            body_template: '{"comment": "{{user_input}}"}',
                                          },
                                        }
                                      : {}),
                                  }))
                                }}
                              >
                                <option value="dom_steps">页面 DOM 步骤执行</option>
                                <option value="api_replay">同源接口回放（fetch）</option>
                              </select>

                              <label className="sp-check">
                                <input
                                  type="checkbox"
                                  checked={act.high_risk}
                                  onChange={(e) =>
                                    updateAction(profile.id, act.id, (a) => ({
                                      ...a,
                                      high_risk: e.target.checked,
                                    }))
                                  }
                                />
                                <span>高危标记</span>
                              </label>
                            </div>

                            {/* User Input Options */}
                            <div className="sp-row" style={{ gap: 10 }}>
                              <label className="sp-check">
                                <input
                                  type="checkbox"
                                  checked={act.supports_input}
                                  onChange={(e) =>
                                    updateAction(profile.id, act.id, (a) => ({
                                      ...a,
                                      supports_input: e.target.checked,
                                      requires_input: e.target.checked ? a.requires_input : false,
                                    }))
                                  }
                                />
                                <span>支持输入意见</span>
                              </label>
                              {act.supports_input && (
                                <label className="sp-check">
                                  <input
                                    type="checkbox"
                                    checked={act.requires_input}
                                    onChange={(e) =>
                                      updateAction(profile.id, act.id, (a) => ({
                                        ...a,
                                        requires_input: e.target.checked,
                                      }))
                                    }
                                  />
                                  <span>必填</span>
                                </label>
                              )}
                            </div>

                            {act.supports_input && (
                              <>
                                <div className="sp-field-grid">
                                  <div className="sp-field">
                                    <label className="sp-label">默认输入内容</label>
                                    <input
                                      className="sp-input"
                                      value={act.default_input}
                                      onChange={(e) =>
                                        updateAction(profile.id, act.id, (a) => ({
                                          ...a,
                                          default_input: e.target.value,
                                        }))
                                      }
                                      placeholder="如 已确认"
                                    />
                                  </div>
                                  <div className="sp-field">
                                    <label className="sp-label">输入框提示语</label>
                                    <input
                                      className="sp-input"
                                      value={act.input_placeholder}
                                      onChange={(e) =>
                                        updateAction(profile.id, act.id, (a) => ({
                                          ...a,
                                          input_placeholder: e.target.value,
                                        }))
                                      }
                                      placeholder="请输入备注或处理说明…"
                                    />
                                  </div>
                                </div>
                                {act.kind === 'dom_steps' && (
                                  <div className="sp-field">
                                    <div className="sp-row-between">
                                      <label className="sp-label">文本输入框 CSS 选择器</label>
                                      <button
                                        type="button"
                                        className="sp-flat-act is-primary"
                                        onClick={() =>
                                          onRequestPick({
                                            purpose: 'watch_action_input',
                                            profileId: profile.id,
                                            actionId: act.id,
                                          })
                                        }
                                      >
                                        <CrosshairIcon size={11} /> 点选输入框
                                      </button>
                                    </div>
                                    <input
                                      className="sp-input sp-mono"
                                      value={act.input_selector}
                                      {...bindSelectorInspect(
                                        inputHintKey,
                                        act.input_selector,
                                        `${act.label || '动作'}输入框`,
                                      )}
                                      onChange={(e) =>
                                        updateAction(profile.id, act.id, (a) => ({
                                          ...a,
                                          input_selector: e.target.value,
                                        }))
                                      }
                                      placeholder="textarea.comment-input"
                                    />
                                    {inspect.inspectHint?.key === inputHintKey && (
                                      <div
                                        className={`sp-inspect-hint ${inspect.inspectHint.ok ? 'is-ok' : 'is-err'}`}
                                      >
                                        {inspect.inspectHint.text}
                                      </div>
                                    )}
                                  </div>
                                )}
                              </>
                            )}

                            {/* DOM Steps Editor */}
                            {act.kind === 'dom_steps' ? (
                              <div className="sp-drill-steps-wrap">
                                <div className="sp-row" style={{ gap: 4 }}>
                                  <button
                                    type="button"
                                    className="sp-btn sm"
                                    onClick={() =>
                                      onRequestPick({
                                        purpose: 'watch_action_button',
                                        profileId: profile.id,
                                        actionId: act.id,
                                      })
                                    }
                                  >
                                    <CrosshairIcon size={11} /> 主按钮
                                  </button>
                                  <button
                                    type="button"
                                    className="sp-btn sm"
                                    onClick={() =>
                                      onRequestPick({
                                        purpose: 'watch_action_input',
                                        profileId: profile.id,
                                        actionId: act.id,
                                      })
                                    }
                                  >
                                    <CrosshairIcon size={11} /> 输入框
                                  </button>
                                  <button
                                    type="button"
                                    className="sp-btn sm"
                                    onClick={() =>
                                      onRequestPick({
                                        purpose: 'watch_action_confirm',
                                        profileId: profile.id,
                                        actionId: act.id,
                                      })
                                    }
                                  >
                                    <CrosshairIcon size={11} /> 二次确认
                                  </button>
                                  <button
                                    type="button"
                                    className="sp-flat-act"
                                    style={{ marginLeft: 'auto' }}
                                    onClick={() => addStep(profile.id, act.id, 'click')}
                                  >
                                    <PlusIcon size={11} /> 步骤
                                  </button>
                                </div>

                                {act.steps.map((step, sIdx) => {
                                  const stepHintKey = `dp_${profile.id}_a_${act.id}_s_${sIdx}`
                                  return (
                                    <div key={sIdx} className="sp-drill-step-row">
                                      <div className="sp-row" style={{ gap: 4 }}>
                                        <span className="sp-count-box">{sIdx + 1}</span>
                                        <select
                                          className="sp-select"
                                          style={{ width: 88 }}
                                          value={step.type}
                                          onChange={(e) => {
                                            const t = e.target.value as SentinelActionStepType
                                            updateStep(profile.id, act.id, sIdx, {
                                              type: t,
                                              ...(t === 'wait'
                                                ? { ms: step.ms || 400, selector: undefined }
                                                : t === 'fill'
                                                  ? {
                                                      selector: step.selector || act.input_selector || '',
                                                      value_from: step.value_from || 'user_input',
                                                    }
                                                  : t === 'select'
                                                    ? {
                                                        selector: step.selector || '',
                                                        value_from: step.value_from || 'static',
                                                        optional: step.optional ?? true,
                                                      }
                                                    : { selector: step.selector || '' }),
                                            })
                                          }}
                                        >
                                          <option value="fill">填写</option>
                                          <option value="select">选择下拉</option>
                                          <option value="click">点击</option>
                                          <option value="wait">等待</option>
                                        </select>

                                        {step.type === 'wait' ? (
                                          <input
                                            type="number"
                                            min={50}
                                            max={15000}
                                            className="sp-input sp-mono"
                                            style={{ flex: 1 }}
                                            value={step.ms ?? 400}
                                            onChange={(e) =>
                                              updateStep(profile.id, act.id, sIdx, {
                                                ms: Math.max(50, Number(e.target.value) || 400),
                                              })
                                            }
                                            placeholder="毫秒"
                                          />
                                        ) : (
                                          <input
                                            className="sp-input sp-mono"
                                            style={{ flex: 1 }}
                                            value={step.selector || ''}
                                            {...bindSelectorInspect(
                                              stepHintKey,
                                              step.selector || '',
                                              `步骤 ${sIdx + 1}`,
                                            )}
                                            onChange={(e) =>
                                              updateStep(profile.id, act.id, sIdx, {
                                                selector: e.target.value,
                                              })
                                            }
                                            placeholder={
                                              step.type === 'fill'
                                                ? '输入框 CSS 选择器'
                                                : step.type === 'select'
                                                  ? '下拉框 CSS 选择器（兼容原生/AntD/Element）'
                                                  : '按钮 CSS 选择器'
                                            }
                                          />
                                        )}

                                        <button
                                          type="button"
                                          className="sp-flat-act"
                                          aria-label="上移步骤"
                                          title="上移"
                                          disabled={sIdx === 0}
                                          onClick={() => moveStep(profile.id, act.id, sIdx, -1)}
                                        >
                                          ↑
                                        </button>
                                        <button
                                          type="button"
                                          className="sp-flat-act"
                                          aria-label="下移步骤"
                                          title="下移"
                                          disabled={sIdx === act.steps.length - 1}
                                          onClick={() => moveStep(profile.id, act.id, sIdx, 1)}
                                        >
                                          ↓
                                        </button>
                                        <button
                                          type="button"
                                          className="sp-flat-act is-danger"
                                          aria-label="删除步骤"
                                          onClick={() => removeStep(profile.id, act.id, sIdx)}
                                        >
                                          <TrashIcon size={11} />
                                        </button>
                                      </div>

                                      {step.type !== 'wait' && (
                                        <div className="sp-row-between" style={{ gap: 6 }}>
                                          <label className="sp-check" style={{ fontSize: 12 }}>
                                            <input
                                              type="checkbox"
                                              checked={Boolean(step.optional)}
                                              onChange={(e) =>
                                                updateStep(profile.id, act.id, sIdx, {
                                                  optional: e.target.checked,
                                                })
                                              }
                                            />
                                            <span>
                                              {step.type === 'select'
                                                ? '可选（已有选中值或只读时自动跳过）'
                                                : '可选（弹窗确认等动态元素）'}
                                            </span>
                                          </label>

                                          {(step.type === 'fill' || step.type === 'select') && (
                                            <select
                                              className="sp-select"
                                              style={{ width: 108, padding: '3px 6px', fontSize: 12 }}
                                              value={
                                                step.value_from ||
                                                (step.type === 'select' ? 'static' : 'user_input')
                                              }
                                              onChange={(e) =>
                                                updateStep(profile.id, act.id, sIdx, {
                                                  value_from: e.target.value as 'user_input' | 'static',
                                                })
                                              }
                                            >
                                              <option value="user_input">取用户输入</option>
                                              <option value="static">固定选项/文本</option>
                                            </select>
                                          )}
                                        </div>
                                      )}

                                      {(step.type === 'fill' || step.type === 'select') &&
                                        (step.value_from || (step.type === 'select' ? 'static' : 'user_input')) ===
                                          'static' && (
                                        <input
                                          className="sp-input"
                                          value={step.static_value || ''}
                                          onChange={(e) =>
                                            updateStep(profile.id, act.id, sIdx, {
                                              static_value: e.target.value,
                                            })
                                          }
                                          placeholder={
                                            step.type === 'select'
                                              ? '要选择的下拉选项显示文本（如 二级 / 三级）'
                                              : '固定填写的文本内容'
                                          }
                                        />
                                      )}

                                      {inspect.inspectHint?.key === stepHintKey && (
                                        <div
                                          className={`sp-inspect-hint ${inspect.inspectHint.ok ? 'is-ok' : 'is-err'}`}
                                        >
                                          {inspect.inspectHint.text}
                                        </div>
                                      )}
                                    </div>
                                  )
                                })}
                              </div>
                            ) : (
                              /* API Replay Editor */
                              <div className="sp-api-replay-box">
                                <div className="sp-row" style={{ gap: 4 }}>
                                  <select
                                    className="sp-select"
                                    style={{ width: 90 }}
                                    value={act.api_replay?.method || 'POST'}
                                    onChange={(e) =>
                                      updateAction(profile.id, act.id, (a) => ({
                                        ...a,
                                        api_replay: {
                                          url: a.api_replay?.url || '',
                                          headers: a.api_replay?.headers || {},
                                          body_template: a.api_replay?.body_template || '',
                                          method: e.target.value,
                                        },
                                      }))
                                    }
                                  >
                                    <option value="POST">POST</option>
                                    <option value="PUT">PUT</option>
                                    <option value="PATCH">PATCH</option>
                                    <option value="DELETE">DELETE</option>
                                    <option value="GET">GET</option>
                                  </select>
                                  <input
                                    className="sp-input sp-mono"
                                    style={{ flex: 1 }}
                                    value={act.api_replay?.url || ''}
                                    onChange={(e) =>
                                      updateAction(profile.id, act.id, (a) => ({
                                        ...a,
                                        api_replay: {
                                          method: a.api_replay?.method || 'POST',
                                          headers: a.api_replay?.headers || {},
                                          body_template: a.api_replay?.body_template || '',
                                          url: e.target.value,
                                        },
                                      }))
                                    }
                                    placeholder="同源接口 URL（支持 {{user_input}}）"
                                  />
                                </div>
                                <ApiHeadersEditor
                                  headers={act.api_replay?.headers}
                                  onChange={(nextHeaders) =>
                                    updateAction(profile.id, act.id, (a) => ({
                                      ...a,
                                      api_replay: {
                                        url: a.api_replay?.url || '',
                                        method: a.api_replay?.method || 'POST',
                                        body_template: a.api_replay?.body_template || '',
                                        headers: nextHeaders,
                                      },
                                    }))
                                  }
                                />
                                <div className="sp-field">
                                  <label className="sp-label">
                                    请求体模板（支持 {'{{user_input}} {{item_id}} {{item_title}}'}）
                                  </label>
                                  <textarea
                                    className="sp-textarea"
                                    style={{ minHeight: 54 }}
                                    value={act.api_replay?.body_template || ''}
                                    onChange={(e) =>
                                      updateAction(profile.id, act.id, (a) => ({
                                        ...a,
                                        api_replay: {
                                          url: a.api_replay?.url || '',
                                          method: a.api_replay?.method || 'POST',
                                          headers: a.api_replay?.headers || {},
                                          body_template: e.target.value,
                                        },
                                      }))
                                    }
                                    placeholder='{"action": "approve", "comment": "{{user_input}}"}'
                                  />
                                </div>
                              </div>
                            )}
                          </div>
                        )
                      })}
                    </div>

                    {testResults[profile.id] && (
                      <div
                        className={`sp-banner ${testResults[profile.id].ok ? 'ok' : 'err'}`}
                        style={{ display: 'flex', flexDirection: 'column', gap: 4, fontSize: 11.5 }}
                      >
                        <div style={{ fontWeight: 600 }}>
                          {testResults[profile.id].ok ? '下钻测试成功' : '下钻测试未完整提取'}
                          {testResults[profile.id].itemTitle
                            ? ` · 条目：${testResults[profile.id].itemTitle!.slice(0, 48)}`
                            : ''}
                        </div>
                        {testResults[profile.id].detailUrl && (
                          <div className="sp-mono" style={{ wordBreak: 'break-all', opacity: 0.9 }}>
                            详情地址：{testResults[profile.id].detailUrl}
                          </div>
                        )}
                        {testResults[profile.id].detailFields &&
                          Object.keys(testResults[profile.id].detailFields!).length > 0 && (
                            <div style={{ display: 'flex', flexDirection: 'column', gap: 2 }}>
                              {Object.entries(testResults[profile.id].detailFields!)
                                .slice(0, 8)
                                .map(([k, v]) => (
                                  <div key={k} style={{ wordBreak: 'break-word', whiteSpace: 'pre-wrap' }}>
                                    <strong>{k}：</strong>
                                    {v.slice(0, 360)}
                                    {v.length > 360 ? '…' : ''}
                                  </div>
                                ))}
                            </div>
                          )}
                        {testResults[profile.id].formFields &&
                          testResults[profile.id].formFields!.length > 0 && (
                            <div style={{ display: 'flex', flexDirection: 'column', gap: 2 }}>
                              <strong>自动识别到可交互下拉框：</strong>
                              {testResults[profile.id].formFields!.map((ff) => (
                                <div key={ff.key} style={{ wordBreak: 'break-word' }}>
                                  <span>
                                    {ff.label || ff.key}
                                    {ff.required ? ' *' : ''}：
                                  </span>
                                  <span>[{ff.options.join(' / ')}]</span>
                                  {ff.current_value ? `（当前：${ff.current_value}）` : ''}
                                </div>
                              ))}
                            </div>
                          )}
                        {testResults[profile.id].detailBody && (
                          <div style={{ opacity: 0.85, wordBreak: 'break-word' }}>
                            <strong>详情正文：</strong>
                            {testResults[profile.id].detailBody!.slice(0, 180)}
                            {testResults[profile.id].detailBody!.length > 180 ? '…' : ''}
                          </div>
                        )}
                        {testResults[profile.id].error && (
                          <div>诊断：{testResults[profile.id].error}</div>
                        )}
                      </div>
                    )}

                    <div className="sp-rule-foot">
                      <span className="sp-muted sp-mono" style={{ fontSize: 11 }}>
                        ID: {profile.id}
                      </span>
                      <div className="sp-row" style={{ gap: 6 }}>
                        {onTestDrilldown && (
                          <button
                            type="button"
                            className="sp-flat-act is-primary"
                            disabled={testingProfileId !== null}
                            onClick={() => void handleTestDrilldown(profile.id)}
                          >
                            <PlayIcon size={10} />{' '}
                            {testingProfileId === profile.id ? '下钻测试中…' : '测试下钻'}
                          </button>
                        )}
                        <button
                          type="button"
                          className="sp-flat-act is-danger"
                          onClick={() => removeProfile(profile.id)}
                        >
                          <TrashIcon size={11} /> 删除此分型
                        </button>
                      </div>
                    </div>
                  </div>
                </details>
              ))}

              <button type="button" className="sp-btn sm full" onClick={addProfile}>
                <PlusIcon size={12} /> 新增分型下钻配置
              </button>
            </>
          )}
        </div>
      </details>
    </section>
  )
}
