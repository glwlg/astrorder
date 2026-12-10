import { useCallback, useEffect, useRef, useState } from 'react'
import {
  createEmptyActionStep,
  createEmptyActionTemplate,
  createEmptyDrilldownField,
  createEmptyDrilldownProfile,
  createEmptyDrilldownSubField,
} from '../shared/drilldown'
import type {
  AstrorderTargets,
  CaptureMode,
  ConditionType,
  PatrolMode,
  PickedElementResult,
  PickedXhrSelection,
  PickPurpose,
  RecordedXhrRequest,
  WatchDrilldownProfile,
  WatchRule,
} from '../shared/types'
import {
  DrilldownProfilesEditor,
  type DrilldownPickTarget,
  type DrilldownTestResult,
} from './DrilldownProfilesEditor'
import { ArrowLeftIcon, BroadcastIcon, CrosshairIcon, ListIcon, PlusIcon, SearchIcon } from './icons'
import { PICKED_XHR_STORAGE_KEY } from './XhrPickerWindow'

interface RuleEditorProps {
  initialRule: WatchRule
  autoOpenXhrPicker?: boolean
  targets: AstrorderTargets | null
  pickedElement: PickedElementResult | null
  onClearPicked: () => void
  onStartPicker: (
    optsOrListMode: boolean | { listMode?: boolean; purpose?: PickPurpose; rowSelector?: string },
  ) => void
  onSave: (rule: WatchRule) => Promise<void>
  onCancel: () => void
}

export function RuleEditor({
  initialRule,
  autoOpenXhrPicker,
  targets,
  pickedElement,
  onClearPicked,
  onStartPicker,
  onSave,
  onCancel,
}: RuleEditorProps) {
  const [rule, setRule] = useState<WatchRule>(initialRule)
  const [redactText, setRedactText] = useState((initialRule.redactPatterns || []).join('\n'))
  const [saving, setSaving] = useState(false)
  const [previewInfo, setPreviewInfo] = useState<string | null>(null)
  const [testingSelector, setTestingSelector] = useState(false)
  const [inspectHint, setInspectHint] = useState<{ key: string; ok: boolean; text: string } | null>(null)
  const [drillPickNotice, setDrillPickNotice] = useState<string | null>(null)
  const [seededXhrNotice, setSeededXhrNotice] = useState<string | null>(null)
  const pendingDrillPickRef = useRef<DrilldownPickTarget | null>(null)
  const pendingSeedXhrRef = useRef<RecordedXhrRequest | null>(null)
  const xhrPickerWinIdRef = useRef<number | null>(null)
  const lastConsumedXhrPickAtRef = useRef<number>(0)
  const autoOpenedRef = useRef(false)

  const inspectSeqRef = useRef(0)
  const focusedRuleInspectRef = useRef<{
    key: string
    mode?: 'rows' | 'column' | 'single'
    rowSelector?: string
    selector?: string
    label?: string
  } | null>(null)
  const hoverRuleKeyRef = useRef<string | null>(null)

  const queryRuleActiveTab = async (): Promise<chrome.tabs.Tab | null> => {
    const cur = await chrome.tabs.query({ active: true, currentWindow: true })
    const tab = cur[0] || (await chrome.tabs.query({ active: true, lastFocusedWindow: true }))[0]
    if (!tab?.id || !tab.url || !/^https?:\/\//i.test(tab.url)) return null
    return tab
  }

  const sendRuleInspect = async (
    params: {
      key: string
      clear?: boolean
      mode?: 'rows' | 'column' | 'single'
      rowSelector?: string
      selector?: string
      label?: string
    },
    source: 'hover' | 'focus' = 'focus',
  ) => {
    const seq = ++inspectSeqRef.current
    const activeTab = await queryRuleActiveTab()
    if (params.clear) {
      setInspectHint(null)
      if (activeTab?.id) {
        void chrome.tabs.sendMessage(activeTab.id, { type: 'SENTINEL_INSPECT_SELECTOR', clear: true }).catch(() => {})
      }
      return
    }
    if (source === 'hover') {
      hoverRuleKeyRef.current = params.key
    } else {
      focusedRuleInspectRef.current = params
    }
    if (!activeTab?.id) {
      if (seq === inspectSeqRef.current) {
        setInspectHint({ key: params.key, ok: false, text: '请先切到左侧普通网页（http/https）' })
      }
      return
    }
    const callInspect = async () =>
      (await chrome.tabs.sendMessage(activeTab.id!, {
        type: 'SENTINEL_INSPECT_SELECTOR',
        mode: params.mode || 'single',
        rowSelector: params.rowSelector || '',
        selector: params.selector || '',
        label: params.label || '',
        scrollIntoView: source === 'focus',
      })) as { ok?: boolean; matchedCount?: number; rowCount?: number; samples?: string[]; error?: string } | undefined

    try {
      try {
        const ping = (await chrome.tabs.sendMessage(activeTab.id, { type: 'SENTINEL_PING' }, { frameId: 0 })) as
          | { ok?: boolean; version?: number }
          | undefined
        if (!ping?.ok || (ping.version || 0) < 10) {
          await chrome.scripting.executeScript({
            target: { tabId: activeTab.id, allFrames: true },
            files: ['content/content.js'],
          })
        }
      } catch {
        await chrome.scripting.executeScript({
          target: { tabId: activeTab.id, allFrames: true },
          files: ['content/content.js'],
        })
      }
      let res = await callInspect()
      if (!res) {
        await chrome.scripting.executeScript({
          target: { tabId: activeTab.id, allFrames: true },
          files: ['content/content.js'],
        })
        res = await callInspect()
      }
      if (seq !== inspectSeqRef.current) return
      if (!res) {
        setInspectHint({ key: params.key, ok: false, text: '未收到页面响应，请刷新左侧网页后重试' })
        return
      }
      if (!res.ok || res.error) {
        setInspectHint({ key: params.key, ok: false, text: `选择器无效：${res.error || '请检查语法'}` })
      } else if (!res.matchedCount) {
        setInspectHint({ key: params.key, ok: false, text: '当前页命中 0 项（页面已同步检查）' })
      } else {
        const sample = res.samples?.[0] ? ` · 示例：${res.samples[0]}` : ''
        setInspectHint({ key: params.key, ok: true, text: `已高亮命中 ${res.matchedCount} 项${sample}` })
      }
    } catch {
      if (seq === inspectSeqRef.current) {
        setInspectHint({ key: params.key, ok: false, text: '无法高亮当前页（请刷新左侧网页后重试）' })
      }
    }
  }

  const handleRuleInspectLeave = (key: string) => {
    if (hoverRuleKeyRef.current === key) hoverRuleKeyRef.current = null
    if (focusedRuleInspectRef.current) {
      void sendRuleInspect(focusedRuleInspectRef.current, 'focus')
    } else {
      void sendRuleInspect({ key, clear: true })
    }
  }

  const handleRuleInspectBlur = (key: string) => {
    if (focusedRuleInspectRef.current?.key === key) focusedRuleInspectRef.current = null
    if (!hoverRuleKeyRef.current) {
      void sendRuleInspect({ key, clear: true })
    }
  }

  useEffect(() => {
    return () => {
      void sendRuleInspect({ key: '', clear: true })
    }
  }, [])

  useEffect(() => {
    if (!pickedElement) return
    const purpose = pickedElement.purpose

    if (
      purpose === 'watch_detail_field' ||
      purpose === 'watch_detail_list_row' ||
      purpose === 'watch_detail_list_subfield' ||
      purpose === 'watch_action_button' ||
      purpose === 'watch_action_input' ||
      purpose === 'watch_action_confirm'
    ) {
      const target = pendingDrillPickRef.current
      pendingDrillPickRef.current = null

      let notice = ''
      setRule((prev) => {
        const currentProfiles: WatchDrilldownProfile[] =
          prev.drilldownProfiles && prev.drilldownProfiles.length > 0
            ? [...prev.drilldownProfiles]
            : [createEmptyDrilldownProfile({ name: '默认详情分型' })]

        let targetIdx = target?.profileId
          ? currentProfiles.findIndex((p) => p.id === target.profileId)
          : 0
        if (targetIdx < 0) targetIdx = 0

        const profile = { ...currentProfiles[targetIdx] }

        if (purpose === 'watch_detail_field') {
          const nextIdx = profile.fields.length + 1
          const rawName = (pickedElement.suggestedName || '').trim() || `详情字段${nextIdx}`
          const uniqueName = profile.fields.some((f) => f.name === rawName)
            ? `${rawName}${nextIdx}`
            : rawName
          profile.fields = [
            ...profile.fields,
            createEmptyDrilldownField({
              name: uniqueName,
              selector: pickedElement.selector,
              extractType: pickedElement.suggestedExtractType || 'text',
            }),
          ]
          notice = `已添加分型「${profile.name}」的详情字段「${uniqueName}」`
        } else if (purpose === 'watch_detail_list_row') {
          const rowSel = (pickedElement.itemSelector || pickedElement.selector || '').trim()
          const targetFieldIdx = target?.fieldId
            ? profile.fields.findIndex((f, idx) => (f.id || `idx_${idx}`) === target.fieldId)
            : -1
          if (targetFieldIdx >= 0) {
            const existing = profile.fields[targetFieldIdx]
            profile.fields = profile.fields.map((f, idx) =>
              idx === targetFieldIdx
                ? {
                    ...f,
                    extractType: 'list',
                    selector: rowSel,
                    joiner: f.joiner || ' · ',
                    maxItems: f.maxItems || 30,
                  }
                : f,
            )
            notice = `已更新列表字段「${existing.name || `字段${targetFieldIdx + 1}`}」的行容器（命中 ${pickedElement.matchedCount} 行），请继续点选行内子项`
          } else {
            const nextIdx = profile.fields.length + 1
            const rawName = `列表组合${nextIdx}`
            profile.fields = [
              ...profile.fields,
              createEmptyDrilldownField({
                name: rawName,
                selector: rowSel,
                extractType: 'list',
                joiner: ' · ',
                maxItems: 30,
                subFields: [],
              }),
            ]
            notice = `已新增列表组合字段「${rawName}」（命中 ${pickedElement.matchedCount} 行），请点「点选子项」勾选每行要拼接的人名/操作等`
          }
        } else if (purpose === 'watch_detail_list_subfield') {
          let targetFieldIdx = target?.fieldId
            ? profile.fields.findIndex((f, idx) => (f.id || `idx_${idx}`) === target.fieldId)
            : -1
          if (targetFieldIdx < 0) {
            targetFieldIdx = profile.fields.findIndex((f) => f.extractType === 'list')
          }
          if (targetFieldIdx >= 0) {
            const existing = profile.fields[targetFieldIdx]
            const prevSubs = existing.subFields || []
            const nextSubIdx = prevSubs.length + 1
            const rawName = (pickedElement.suggestedName || '').trim() || `子项${nextSubIdx}`
            const uniqueName = prevSubs.some((sf) => sf.name === rawName)
              ? `${rawName}${nextSubIdx}`
              : rawName
            const relSel = (pickedElement.relativeSelector || pickedElement.selector || '').trim()
            const subType: 'text' | 'href' | 'attr' =
              pickedElement.suggestedExtractType === 'href' ? 'href' : 'text'
            profile.fields = profile.fields.map((f, idx) =>
              idx === targetFieldIdx
                ? {
                    ...f,
                    subFields: [
                      ...prevSubs,
                      createEmptyDrilldownSubField({
                        name: uniqueName,
                        selector: relSel,
                        extractType: subType,
                      }),
                    ],
                  }
                : f,
            )
            notice = `已为「${existing.name || '列表组合'}」添加行内子项「${uniqueName}」（命中 ${pickedElement.matchedCount} 项）`
          }
        } else if (purpose === 'watch_action_button') {
          const suggestedLabel = (pickedElement.suggestedName || '').trim() || '执行操作'
          const actIdx = target?.actionId
            ? profile.actions.findIndex((a) => a.id === target.actionId)
            : -1
          if (actIdx >= 0) {
            const existing = profile.actions[actIdx]
            const steps = [...existing.steps]
            const clickIdx = steps.findIndex((s) => s.type === 'click' && !s.optional)
            if (clickIdx >= 0) {
              steps[clickIdx] = { ...steps[clickIdx], selector: pickedElement.selector }
            } else {
              steps.push(createEmptyActionStep({ type: 'click', selector: pickedElement.selector, optional: false }))
            }
            profile.actions = profile.actions.map((a, i) =>
              i === actIdx
                ? { ...a, label: a.label.trim() ? a.label : suggestedLabel, steps }
                : a,
            )
            notice = `已更新动作「${existing.label || suggestedLabel}」的主操作按钮选择器`
          } else {
            const looksDanger = /驳回|拒绝|退回|删除|撤回|作废/.test(suggestedLabel)
            const looksHighRisk = /驳回|拒绝|删除|打款|付款|转账|作废/.test(suggestedLabel)
            const created = createEmptyActionTemplate({
              label: suggestedLabel,
              style: looksDanger ? 'danger' : 'primary',
              high_risk: looksHighRisk,
              steps: [
                createEmptyActionStep({
                  type: 'click',
                  selector: pickedElement.selector,
                  optional: false,
                }),
              ],
            })
            profile.actions = [...profile.actions, created]
            notice = `已为分型「${profile.name}」新建动作「${suggestedLabel}」`
          }
        } else if (purpose === 'watch_action_input') {
          const actions = [...profile.actions]
          let actIdx = target?.actionId
            ? actions.findIndex((a) => a.id === target.actionId)
            : actions.length - 1
          if (actIdx < 0) {
            actions.push(createEmptyActionTemplate({ label: '审批处理' }))
            actIdx = actions.length - 1
          }
          const existing = actions[actIdx]
          const steps = [...existing.steps]
          const fillIdx = steps.findIndex((s) => s.type === 'fill')
          if (fillIdx >= 0) {
            steps[fillIdx] = {
              ...steps[fillIdx],
              selector: pickedElement.selector,
              value_from: 'user_input',
            }
          } else {
            steps.unshift(
              createEmptyActionStep({
                type: 'fill',
                selector: pickedElement.selector,
                value_from: 'user_input',
                optional: !existing.requires_input,
              }),
            )
          }
          actions[actIdx] = {
            ...existing,
            supports_input: true,
            input_selector: pickedElement.selector,
            input_placeholder: existing.input_placeholder || pickedElement.inputPlaceholder || '',
            steps,
          }
          profile.actions = actions
          notice = pickedElement.isInputElement
            ? `已绑定输入框选择器到动作「${existing.label || '操作'}」（已识别原生输入控件）`
            : `已填入选择器到动作「${existing.label || '操作'}」（提示：所选节点非原生 input/textarea，请核对）`
        } else if (purpose === 'watch_action_confirm') {
          const actions = [...profile.actions]
          let actIdx = target?.actionId
            ? actions.findIndex((a) => a.id === target.actionId)
            : actions.length - 1
          if (actIdx < 0) {
            actions.push(createEmptyActionTemplate({ label: '确认操作' }))
            actIdx = actions.length - 1
          }
          const existing = actions[actIdx]
          const steps = [...existing.steps]
          if (steps.length > 0 && steps[steps.length - 1].type !== 'wait') {
            steps.push(createEmptyActionStep({ type: 'wait', ms: 400, selector: undefined, optional: false }))
          }
          steps.push(
            createEmptyActionStep({
              type: 'click',
              selector: pickedElement.selector,
              optional: true,
            }),
          )
          actions[actIdx] = { ...existing, steps }
          profile.actions = actions
          notice = `已为动作「${existing.label || '操作'}」追加二次确认按钮「${pickedElement.suggestedName || '确认'}」（可选弹窗步骤）`
        }

        currentProfiles[targetIdx] = profile
        return { ...prev, drilldownProfiles: currentProfiles }
      })

      if (notice) setDrillPickNotice(notice)
      onClearPicked()
      return
    }

    if (purpose && purpose !== 'rule') {
      return
    }

    setRule((prev) => {
      const nextMode: CaptureMode = pickedElement.isListMode ? 'list' : 'dom'
      let nextCond = prev.conditionType
      if (pickedElement.isListMode) {
        if (prev.conditionType === 'any_change' || prev.conditionType === 'number_increased') {
          nextCond = 'list_added'
        }
      } else if (pickedElement.isLikelyNumericCounter) {
        nextCond = 'number_increased'
      }
      return {
        ...prev,
        urlPattern: prev.urlPattern || pickedElement.pageUrl.split('#')[0],
        targetUrl: prev.targetUrl || pickedElement.pageUrl,
        captureMode: nextMode,
        selector: pickedElement.selector,
        itemSelector: pickedElement.itemSelector || pickedElement.selector,
        iframeUrlFilter: pickedElement.isIframe ? pickedElement.frameUrl : prev.iframeUrlFilter,
        conditionType: nextCond,
      }
    })
    const hint = pickedElement.isLikelyNumericCounter
      ? `识别为数字角标「${pickedElement.sampleText}」，已自动切换为「数字增大」条件`
      : pickedElement.isListMode
        ? `识别为列表（${pickedElement.matchedCount} 条）：${pickedElement.sampleItems.slice(0, 2).join(' / ')}`
        : `单元素预览：「${pickedElement.sampleText.slice(0, 80)}」`
    setPreviewInfo(hint)
    onClearPicked()
  }, [pickedElement, onClearPicked])

  const handlePreviewSelector = async () => {
    setTestingSelector(true)
    try {
      const activeTab = await queryRuleActiveTab()
      if (!activeTab?.id) {
        setPreviewInfo('未找到当前活动网页标签')
        return
      }
      const resp = (await chrome.tabs.sendMessage(activeTab.id, {
        type: 'SENTINEL_EXTRACT_RULE',
        rule,
      })) as {
        ok?: boolean
        snapshot?: { matchedCount: number; text: string; items: string[] }
      } | undefined
      if (!resp?.ok || !resp.snapshot) {
        setPreviewInfo('当前页面未匹配到该选择器（请确认已切到目标页面或重新圈选）')
        return
      }
      const snap = resp.snapshot
      if (snap.matchedCount === 0) {
        setPreviewInfo('当前页面匹配 0 项，请检查选择器或重新圈选')
      } else if (snap.items.length > 1) {
        setPreviewInfo(`匹配 ${snap.matchedCount} 项（共 ${snap.items.length} 行）：${snap.items.slice(0, 2).join(' / ')}`)
      } else {
        setPreviewInfo(`匹配 ${snap.matchedCount} 项，内容：「${snap.text.slice(0, 100)}」`)
      }
    } catch {
      setPreviewInfo('无法读取当前页面（请刷新目标页后重试）')
    } finally {
      setTestingSelector(false)
    }
  }

  const update = <K extends keyof WatchRule>(key: K, value: WatchRule[K]) => {
    setRule((prev) => ({ ...prev, [key]: value }))
  }

  const updateActions = (updater: (prev: WatchRule['actions']) => WatchRule['actions']) => {
    setRule((prev) => ({ ...prev, actions: updater(prev.actions) }))
  }

  const addFieldRow = () => {
    update('fields', [...rule.fields, { name: '', selector: '', attr: '' }])
  }

  const updateFieldRow = (idx: number, patch: Partial<{ name: string; selector: string; attr: string }>) => {
    const next = rule.fields.map((item, i) => (i === idx ? { ...item, ...patch } : item))
    update('fields', next)
  }

  const removeFieldRow = (idx: number) => {
    update('fields', rule.fields.filter((_, i) => i !== idx))
  }

  const handleSubmit = async (e: React.FormEvent) => {
    e.preventDefault()
    setSaving(true)
    try {
      const cleanedRedacts = redactText
        .split('\n')
        .map((s) => s.trim())
        .filter(Boolean)
      const cleanedFields = rule.fields.filter((f) => f.name.trim())
      const cleanedProfiles = (rule.drilldownProfiles || []).map((p) => ({
        ...p,
        name: p.name.trim() || '默认分型',
        detailUrlTemplate: (p.detailUrlTemplate || '').trim(),
        fields: (p.fields || []).filter((f) => f.name.trim() || f.selector.trim()),
        actions: (p.actions || []).filter(
          (a) => a.label.trim() || a.steps.length > 0 || Boolean(a.api_replay?.url?.trim()),
        ),
      }))
      const savedRule: WatchRule = {
        ...rule,
        name: rule.name.trim() || '未命名监控规则',
        redactPatterns: cleanedRedacts,
        fields: cleanedFields,
        drilldownProfiles: cleanedProfiles,
      }
      await onSave(savedRule)
      if (pendingSeedXhrRef.current) {
        await chrome.runtime
          .sendMessage({
            type: 'SENTINEL_SEED_RULE_XHR',
            ruleId: savedRule.id,
            request: pendingSeedXhrRef.current,
          })
          .catch(() => {})
      }
    } finally {
      setSaving(false)
    }
  }

  const applyPickedXhrSelection = useCallback(
    (sel: PickedXhrSelection) => {
      if (!sel || !sel.pickedAt || sel.pickedAt <= lastConsumedXhrPickAtRef.current) return
      if (sel.ruleId && sel.ruleId !== rule.id) return
      lastConsumedXhrPickAtRef.current = sel.pickedAt

      setRule((prev) => {
        let nextCond = prev.conditionType
        if (sel.pathKind === 'array') {
          if (prev.conditionType === 'any_change' || prev.conditionType === 'number_increased') {
            nextCond = 'list_added'
          }
        } else if (sel.pathKind === 'scalar' && sel.isNumericScalar) {
          if (prev.conditionType === 'any_change' || prev.conditionType === 'list_added') {
            nextCond = 'number_increased'
          }
        }
        return {
          ...prev,
          captureMode: 'xhr',
          urlPattern: prev.urlPattern.trim() || (sel.pageUrl ? sel.pageUrl.split('#')[0] : ''),
          targetUrl: prev.targetUrl.trim() || sel.pageUrl || '',
          xhrUrlPattern: sel.urlPattern,
          xhrMethod: sel.method,
          xhrJsonPath: sel.jsonPath,
          xhrItemField: sel.itemField,
          conditionType: nextCond,
        }
      })

      if (sel.request?.url) {
        pendingSeedXhrRef.current = sel.request
      }
      setSeededXhrNotice(
        `已回填 ${sel.method} ${sel.urlPattern.slice(0, 44)}${sel.itemField ? ` · 字段：${sel.itemField}` : ''}（已录制真实请求参数）`,
      )
      void chrome.storage.local.remove(PICKED_XHR_STORAGE_KEY).catch(() => {})
    },
    [rule.id],
  )

  useEffect(() => {
    const onMsg: Parameters<typeof chrome.runtime.onMessage.addListener>[0] = (msg) => {
      if (msg && typeof msg === 'object' && msg.type === 'SENTINEL_XHR_PICKED' && msg.selection) {
        applyPickedXhrSelection(msg.selection as PickedXhrSelection)
      }
    }
    const onStorage: Parameters<typeof chrome.storage.onChanged.addListener>[0] = (changes, area) => {
      if (area === 'local' && changes[PICKED_XHR_STORAGE_KEY]?.newValue) {
        applyPickedXhrSelection(changes[PICKED_XHR_STORAGE_KEY].newValue as PickedXhrSelection)
      }
    }
    chrome.runtime.onMessage.addListener(onMsg)
    chrome.storage.onChanged.addListener(onStorage)
    return () => {
      chrome.runtime.onMessage.removeListener(onMsg)
      chrome.storage.onChanged.removeListener(onStorage)
    }
  }, [applyPickedXhrSelection])

  const handleOpenXhrPicker = useCallback(async () => {
    const activeTab = await queryRuleActiveTab()
    const tabId = activeTab?.id || 0
    const pickerUrl = chrome.runtime.getURL(
      `sidepanel/index.html?mode=xhr-picker&tabId=${encodeURIComponent(String(tabId))}&ruleId=${encodeURIComponent(rule.id)}`,
    )
    if (xhrPickerWinIdRef.current !== null) {
      try {
        await chrome.windows.update(xhrPickerWinIdRef.current, { focused: true })
        return
      } catch {
        xhrPickerWinIdRef.current = null
      }
    }
    const created = await chrome.windows.create({
      url: pickerUrl,
      type: 'popup',
      width: 1160,
      height: 740,
      focused: true,
    })
    xhrPickerWinIdRef.current = created?.id ?? null
  }, [rule.id])

  useEffect(() => {
    if (autoOpenXhrPicker && !autoOpenedRef.current) {
      autoOpenedRef.current = true
      void handleOpenXhrPicker()
    }
  }, [autoOpenXhrPicker, handleOpenXhrPicker])

  return (
    <form style={{ display: 'flex', flexDirection: 'column', gap: 10 }} onSubmit={(e) => void handleSubmit(e)}>
      <div className="sp-card">
        <div className="sp-row-between">
          <h2 className="sp-section-title">{initialRule.name ? `编辑规则` : '新建监控规则'}</h2>
          <button type="button" className="sp-btn ghost sm" onClick={onCancel}>
            <ArrowLeftIcon size={12} /> 返回列表
          </button>
        </div>

        {/* Visual Element & API Picker Callout */}
        <div className="sp-action-box">
          <div className="sp-row-between">
            <strong style={{ fontSize: 13 }}>可视化圈选 / 接口抓包选取</strong>
            <span className="sp-mono" style={{ fontSize: 11.5, color: 'var(--faint)' }}>
              DOM · LIST · XHR
            </span>
          </div>
          <div className="sp-row">
            <button
              type="button"
              className="sp-btn accent sm"
              style={{ flex: 1 }}
              onClick={() => onStartPicker(false)}
            >
              <CrosshairIcon size={12} /> 圈选单元素
            </button>
            <button
              type="button"
              className="sp-btn sm"
              style={{ flex: 1 }}
              onClick={() => onStartPicker(true)}
            >
              <ListIcon size={12} /> 圈选审批列表
            </button>
          </div>
          <button type="button" className="sp-btn orange-soft sm full" onClick={() => void handleOpenXhrPicker()}>
            <BroadcastIcon size={12} /> 弹出宽屏接口抓包器（查看 JSON 树并点选字段）
          </button>
        </div>

        <div className="sp-field">
          <label className="sp-label">规则名称</label>
          <input
            className="sp-input"
            value={rule.name}
            onChange={(e) => update('name', e.target.value)}
            placeholder="例如：公司 OA 待审批列表"
            required
          />
        </div>

        <div className="sp-field">
          <label className="sp-label">生效页面 URL 匹配（支持 * 通配符、子串或 /正则/）</label>
          <input
            className="sp-input sp-mono"
            value={rule.urlPattern}
            onChange={(e) => update('urlPattern', e.target.value)}
            placeholder="例如：https://oa.company.com/todo*"
          />
        </div>

        <div className="sp-field-grid">
          <div className="sp-field">
            <label className="sp-label">捕获模式</label>
            <select
              className="sp-select"
              value={rule.captureMode}
              onChange={(e) => update('captureMode', e.target.value as CaptureMode)}
            >
              <option value="dom">DOM 单元素监控</option>
              <option value="list">结构化列表（多行 Diff）</option>
              <option value="xhr">XHR / Fetch 接口 JSON</option>
            </select>
          </div>
          <div className="sp-field">
            <label className="sp-label">触发条件</label>
            <select
              className="sp-select"
              value={rule.conditionType}
              onChange={(e) => update('conditionType', e.target.value as ConditionType)}
            >
              <option value="list_added">列表新增条目（OA 推荐）</option>
              <option value="number_increased">数字增大（红点角标推荐）</option>
              <option value="any_change">任意内容变更</option>
              <option value="number_gt">数值大于阈值</option>
              <option value="number_lt">数值小于阈值</option>
              <option value="contains">包含关键词</option>
              <option value="not_contains">不包含关键词</option>
              <option value="regex">命中正则表达式</option>
            </select>
          </div>
        </div>

        {['number_gt', 'number_lt', 'contains', 'not_contains', 'regex'].includes(rule.conditionType) && (
          <div className="sp-field">
            <label className="sp-label">条件阈值 / 关键词 / 正则</label>
            <input
              className="sp-input sp-mono"
              value={rule.conditionValue}
              onChange={(e) => update('conditionValue', e.target.value)}
              placeholder="例如：0 或 报销|审批|紧急"
            />
          </div>
        )}

        {rule.captureMode === 'xhr' ? (
          <>
            <div className="sp-action-box" style={{ gap: 6 }}>
              <div className="sp-row-between">
                <strong style={{ fontSize: 13, display: 'inline-flex', alignItems: 'center', gap: 5 }}>
                  <BroadcastIcon size={12} /> 可视化接口与字段选择器
                </strong>
                <button type="button" className="sp-btn accent sm" onClick={() => void handleOpenXhrPicker()}>
                  打开宽屏抓包窗口
                </button>
              </div>
              {seededXhrNotice ? (
                <div className="sp-inspect-hint is-ok" style={{ marginTop: 0 }}>
                  {seededXhrNotice}
                </div>
              ) : (
                <span className="sp-muted">
                  点击右侧弹出独立宽屏窗口：左侧为接口流，右侧像 Chrome 控制台一样展开完整 JSON 预览树、负载和标头，直接点选数组与字段自动回填。
                </span>
              )}
            </div>
            <div className="sp-field-grid">
              <div className="sp-field">
                <label className="sp-label">接口 URL 匹配</label>
                <input
                  className="sp-input sp-mono"
                  value={rule.xhrUrlPattern}
                  onChange={(e) => update('xhrUrlPattern', e.target.value)}
                  placeholder="/api/workflow/todo*"
                />
              </div>
              <div className="sp-field">
                <label className="sp-label">请求方法</label>
                <select
                  className="sp-select"
                  value={rule.xhrMethod}
                  onChange={(e) => update('xhrMethod', e.target.value as 'ANY' | 'GET' | 'POST')}
                >
                  <option value="ANY">任意 (GET/POST)</option>
                  <option value="GET">GET</option>
                  <option value="POST">POST</option>
                </select>
              </div>
            </div>
            <div className="sp-field-grid">
              <div className="sp-field">
                <label className="sp-label">JSON 提取路径</label>
                <input
                  className="sp-input sp-mono"
                  value={rule.xhrJsonPath}
                  onChange={(e) => update('xhrJsonPath', e.target.value)}
                  placeholder="例如：data.list 或 data.total"
                />
              </div>
              <div className="sp-field">
                <label className="sp-label">数组条目摘要字段（逗号分隔）</label>
                <input
                  className="sp-input sp-mono"
                  value={rule.xhrItemField}
                  onChange={(e) => update('xhrItemField', e.target.value)}
                  placeholder="例如：title,applicant,amount"
                />
              </div>
            </div>
            <p className="sp-muted" style={{ marginTop: 2 }}>
              自动录制该接口真实请求头与 POST/GET 请求体；立即检测与后台巡检会直接回放真实接口，无需修改目标页 URL。
            </p>
          </>
        ) : (
          <>
            <div className="sp-field">
              <div className="sp-row-between">
                <label className="sp-label">
                  {rule.captureMode === 'list' ? '列表行 CSS 选择器' : '目标元素 CSS 选择器'}
                </label>
                <button
                  type="button"
                  className="sp-flat-act is-primary"
                  disabled={testingSelector}
                  onClick={() => void handlePreviewSelector()}
                >
                  <SearchIcon size={11} /> {testingSelector ? '抓取中…' : '测试预览'}
                </button>
              </div>
              <input
                className="sp-input sp-mono"
                value={rule.captureMode === 'list' ? rule.itemSelector : rule.selector}
                onMouseEnter={() => {
                  const sel = rule.captureMode === 'list' ? rule.itemSelector : rule.selector
                  if (sel.trim()) {
                    void sendRuleInspect(
                      {
                        key: 'main',
                        mode: rule.captureMode === 'list' ? 'rows' : 'single',
                        selector: sel,
                        label: rule.captureMode === 'list' ? '监控列表行' : '监控元素',
                      },
                      'hover',
                    )
                  }
                }}
                onMouseLeave={() => handleRuleInspectLeave('main')}
                onFocus={() =>
                  void sendRuleInspect(
                    {
                      key: 'main',
                      mode: rule.captureMode === 'list' ? 'rows' : 'single',
                      selector: rule.captureMode === 'list' ? rule.itemSelector : rule.selector,
                      label: rule.captureMode === 'list' ? '监控列表行' : '监控元素',
                    },
                    'focus',
                  )
                }
                onClick={() =>
                  void sendRuleInspect(
                    {
                      key: 'main',
                      mode: rule.captureMode === 'list' ? 'rows' : 'single',
                      selector: rule.captureMode === 'list' ? rule.itemSelector : rule.selector,
                      label: rule.captureMode === 'list' ? '监控列表行' : '监控元素',
                    },
                    'focus',
                  )
                }
                onChange={(e) => {
                  const val = e.target.value
                  if (rule.captureMode === 'list') {
                    update('itemSelector', val)
                  } else {
                    update('selector', val)
                  }
                  void sendRuleInspect(
                    {
                      key: 'main',
                      mode: rule.captureMode === 'list' ? 'rows' : 'single',
                      selector: val,
                      label: rule.captureMode === 'list' ? '监控列表行' : '监控元素',
                    },
                    'focus',
                  )
                }}
                onBlur={() => handleRuleInspectBlur('main')}
                placeholder="悬停或点击此框在页面实时高亮验证"
              />
              {inspectHint?.key === 'main' && (
                <div className={`sp-inspect-hint ${inspectHint.ok ? 'is-ok' : 'is-err'}`}>{inspectHint.text}</div>
              )}
              {previewInfo && <div className="sp-banner ok">{previewInfo}</div>}
            </div>

            {rule.iframeUrlFilter && (
              <div className="sp-field">
                <label className="sp-label">iframe 子框架 URL 过滤（可选）</label>
                <input
                  className="sp-input sp-mono"
                  value={rule.iframeUrlFilter}
                  onChange={(e) => update('iframeUrlFilter', e.target.value)}
                />
              </div>
            )}

            <div className="sp-field">
              <div className="sp-row-between">
                <label className="sp-label">结构化子字段提取（可选，供 {'{{fields.xxx}}'} 模板）</label>
                <button type="button" className="sp-flat-act is-primary" onClick={addFieldRow}>
                  <PlusIcon size={11} /> 添加字段
                </button>
              </div>
              {rule.fields.map((f, idx) => (
                <div key={idx} style={{ display: 'flex', flexDirection: 'column', gap: 3 }}>
                  <div className="sp-row" style={{ gap: 4 }}>
                    <input
                      className="sp-input"
                      style={{ width: '32%' }}
                      placeholder="字段名"
                      value={f.name}
                      onChange={(e) => updateFieldRow(idx, { name: e.target.value })}
                    />
                    <input
                      className="sp-input sp-mono"
                      style={{ flex: 1 }}
                      placeholder="子选择器"
                      value={f.selector}
                      onMouseEnter={() => {
                        if (f.selector.trim()) {
                          void sendRuleInspect(
                            {
                              key: `rf_${idx}`,
                              mode: rule.captureMode === 'list' ? 'column' : 'single',
                              rowSelector: rule.captureMode === 'list' ? rule.itemSelector : '',
                              selector: f.selector,
                              label: f.name || `字段${idx + 1}`,
                            },
                            'hover',
                          )
                        }
                      }}
                      onMouseLeave={() => handleRuleInspectLeave(`rf_${idx}`)}
                      onFocus={() =>
                        void sendRuleInspect(
                          {
                            key: `rf_${idx}`,
                            mode: rule.captureMode === 'list' ? 'column' : 'single',
                            rowSelector: rule.captureMode === 'list' ? rule.itemSelector : '',
                            selector: f.selector,
                            label: f.name || `字段${idx + 1}`,
                          },
                          'focus',
                        )
                      }
                      onClick={() =>
                        void sendRuleInspect(
                          {
                            key: `rf_${idx}`,
                            mode: rule.captureMode === 'list' ? 'column' : 'single',
                            rowSelector: rule.captureMode === 'list' ? rule.itemSelector : '',
                            selector: f.selector,
                            label: f.name || `字段${idx + 1}`,
                          },
                          'focus',
                        )
                      }
                      onChange={(e) => {
                        const val = e.target.value
                        updateFieldRow(idx, { selector: val })
                        void sendRuleInspect(
                          {
                            key: `rf_${idx}`,
                            mode: rule.captureMode === 'list' ? 'column' : 'single',
                            rowSelector: rule.captureMode === 'list' ? rule.itemSelector : '',
                            selector: val,
                            label: f.name || `字段${idx + 1}`,
                          },
                          'focus',
                        )
                      }}
                      onBlur={() => handleRuleInspectBlur(`rf_${idx}`)}
                    />
                    <button type="button" className="sp-btn danger sm" onClick={() => removeFieldRow(idx)}>
                      删
                    </button>
                  </div>
                  {inspectHint?.key === `rf_${idx}` && (
                    <div className={`sp-inspect-hint ${inspectHint.ok ? 'is-ok' : 'is-err'}`}>
                      {inspectHint.text}
                    </div>
                  )}
                </div>
              ))}
            </div>
          </>
        )}
      </div>

      {/* Scheduled Background Patrol, Anti-Freeze Auto-Refresh & Anti-Noise */}
      <div className="sp-card">
        <h3 className="sp-section-title">后台巡检 · 定时刷新防假死 &amp; 防抖</h3>
        <label className="sp-check">
          <input
            type="checkbox"
            checked={rule.scheduleEnabled}
            onChange={(e) => update('scheduleEnabled', e.target.checked)}
          />
          <span>开启后台定时巡检（关闭 OA 网页也能自动检查）</span>
        </label>

        {rule.scheduleEnabled && (
          <>
            <div className="sp-field">
              <label className="sp-label">巡检完整目标 URL</label>
              <input
                className="sp-input sp-mono"
                value={rule.targetUrl}
                onChange={(e) => update('targetUrl', e.target.value)}
                placeholder="https://oa.company.com/workflow/todo"
              />
            </div>
            <div className="sp-field-grid">
              <div className="sp-field">
                <label className="sp-label">巡检间隔（分钟）</label>
                <input
                  type="number"
                  min={1}
                  max={1440}
                  className="sp-input sp-mono"
                  value={rule.scheduleIntervalMin}
                  onChange={(e) => update('scheduleIntervalMin', Math.max(1, Number(e.target.value) || 5))}
                />
              </div>
              <div className="sp-field">
                <label className="sp-label">后台巡检方式</label>
                <select
                  className="sp-select"
                  value={rule.patrolMode}
                  onChange={(e) => update('patrolMode', e.target.value as PatrolMode)}
                >
                  <option value="auto">自动（录制接口/活页优先 → 后台页）</option>
                  <option value="background_tab">后台静默标签页（SPA 推荐）</option>
                  <option value="fetch">免标签页 Fetch（纯接口/静态页）</option>
                </select>
              </div>
            </div>
          </>
        )}

        <div className="sp-divider" />

        <label className="sp-check">
          <input
            type="checkbox"
            checked={Boolean(rule.autoRefreshEnabled)}
            onChange={(e) => update('autoRefreshEnabled', e.target.checked)}
          />
          <span>开启定时刷新页面（防止 OA / SPA 页面假死收不到变更）</span>
        </label>

        {rule.autoRefreshEnabled && (
          <div className="sp-action-box" style={{ gap: 6 }}>
            <div className="sp-field-grid">
              <div className="sp-field">
                <label className="sp-label">自动刷新间隔（分钟）</label>
                <input
                  type="number"
                  min={1}
                  max={1440}
                  className="sp-input sp-mono"
                  value={rule.autoRefreshIntervalMin ?? 10}
                  onChange={(e) =>
                    update('autoRefreshIntervalMin', Math.max(1, Number(e.target.value) || 10))
                  }
                />
              </div>
              <div className="sp-field" style={{ justifyContent: 'flex-end' }}>
                <label className="sp-check" style={{ marginTop: 14 }}>
                  <input
                    type="checkbox"
                    checked={Boolean(rule.autoRefreshSkipActiveTab)}
                    onChange={(e) => update('autoRefreshSkipActiveTab', e.target.checked)}
                  />
                  <span>停留此页时跳过刷新</span>
                </label>
              </div>
            </div>
            <span className="sp-muted">
              到期静默重载匹配该规则的已打开标签页（自动跳过「重新加载站点？」未保存提示并防浏览器内存回收休眠；遵循免打扰时段）。
            </span>
          </div>
        )}

        <div className="sp-field-grid">
          <div className="sp-field">
            <label className="sp-label">防抖延迟 (ms)</label>
            <input
              type="number"
              min={300}
              className="sp-input sp-mono"
              value={rule.debounceMs}
              onChange={(e) => update('debounceMs', Math.max(300, Number(e.target.value) || 1500))}
            />
          </div>
          <div className="sp-field">
            <label className="sp-label">冷却期 (秒)</label>
            <input
              type="number"
              min={0}
              className="sp-input sp-mono"
              value={rule.cooldownSec}
              onChange={(e) => update('cooldownSec', Math.max(0, Number(e.target.value) || 0))}
            />
          </div>
        </div>

        <div className="sp-row">
          <label className="sp-check">
            <input
              type="checkbox"
              checked={rule.ignoreFirstSnapshot}
              onChange={(e) => update('ignoreFirstSnapshot', e.target.checked)}
            />
            <span>首次建基线不误报</span>
          </label>
          <label className="sp-check">
            <input
              type="checkbox"
              checked={rule.detectAuthExpiry}
              onChange={(e) => update('detectAuthExpiry', e.target.checked)}
            />
            <span>检测 SSO 过期</span>
          </label>
          <label className="sp-check">
            <input
              type="checkbox"
              checked={rule.respectQuietHours}
              onChange={(e) => update('respectQuietHours', e.target.checked)}
            />
            <span>遵守免打扰</span>
          </label>
        </div>

        <div className="sp-field">
          <label className="sp-label">敏感信息脱敏正则（每行一条，上报前替换为 [已脱敏]）</label>
          <textarea
            className="sp-textarea"
            style={{ minHeight: 46 }}
            value={redactText}
            onChange={(e) => setRedactText(e.target.value)}
            placeholder="例如：\b1[3-9]\d{9}\b"
          />
        </div>
      </div>

      {/* Multi-Type Portal Drilldown Profiles & Declared Executable Actions */}
      <DrilldownProfilesEditor
        profiles={rule.drilldownProfiles || []}
        pickNotice={drillPickNotice}
        onChange={(nextProfiles) => update('drilldownProfiles', nextProfiles)}
        onRequestPick={(target) => {
          pendingDrillPickRef.current = target
          setDrillPickNotice(null)
          onStartPicker({
            listMode: target.purpose === 'watch_detail_list_row',
            purpose: target.purpose,
            rowSelector: target.rowSelector,
          })
        }}
        onTestDrilldown={async (profileId) => {
          const resp = (await chrome.runtime.sendMessage({
            type: 'SENTINEL_TEST_DRILLDOWN',
            rule,
            profileId,
          })) as DrilldownTestResult | undefined
          return (
            resp || {
              ok: false,
              error: '后台服务未返回测试结果，请重载扩展后重试',
            }
          )
        }}
        inspect={{
          inspectHint,
          onInspect: (params, source) => void sendRuleInspect(params, source),
          onLeave: handleRuleInspectLeave,
          onBlur: handleRuleInspectBlur,
        }}
      />

      {/* Trigger Actions */}
      <div className="sp-card">
        <h3 className="sp-section-title">触发动作（多通道并行联动）</h3>

        <div className="sp-action-box">
          <label className="sp-check">
            <input
              type="checkbox"
              checked={rule.actions.astrorderTodo.enabled}
              onChange={(e) =>
                updateActions((a) => ({
                  ...a,
                  astrorderTodo: { ...a.astrorderTodo, enabled: e.target.checked },
                }))
              }
            />
            <strong>写入星序「待我决策」个人待办</strong>
          </label>
          {rule.actions.astrorderTodo.enabled && (
            <>
              <input
                className="sp-input"
                value={rule.actions.astrorderTodo.titleTemplate}
                onChange={(e) =>
                  updateActions((a) => ({
                    ...a,
                    astrorderTodo: { ...a.astrorderTodo, titleTemplate: e.target.value },
                  }))
                }
                placeholder="待办标题模板，如 [{{rule.name}}] {{diff.summary}}"
              />
              <div className="sp-row-between">
                <select
                  className="sp-select"
                  style={{ width: '48%' }}
                  value={rule.actions.astrorderTodo.priority}
                  onChange={(e) =>
                    updateActions((a) => ({
                      ...a,
                      astrorderTodo: { ...a.astrorderTodo, priority: e.target.value as 'high' | 'medium' | 'low' },
                    }))
                  }
                >
                  <option value="high">高优先级（紧急）</option>
                  <option value="medium">中优先级</option>
                  <option value="low">低优先级</option>
                </select>
                <label className="sp-check">
                  <input
                    type="checkbox"
                    checked={rule.actions.astrorderTodo.dueToday}
                    onChange={(e) =>
                      updateActions((a) => ({
                        ...a,
                        astrorderTodo: { ...a.astrorderTodo, dueToday: e.target.checked },
                      }))
                    }
                  />
                  <span>今日到期</span>
                </label>
              </div>
            </>
          )}
        </div>

        <div className="sp-action-box">
          <label className="sp-check">
            <input
              type="checkbox"
              checked={rule.actions.astrorderDynamicIsland.enabled}
              onChange={(e) =>
                updateActions((a) => ({
                  ...a,
                  astrorderDynamicIsland: { ...a.astrorderDynamicIsland, enabled: e.target.checked },
                }))
              }
            />
            <strong>推送星序灵动岛实时提醒</strong>
          </label>
        </div>

        <div className="sp-action-box">
          <label className="sp-check">
            <input
              type="checkbox"
              checked={rule.actions.astrorderIM.enabled}
              onChange={(e) =>
                updateActions((a) => ({
                  ...a,
                  astrorderIM: { ...a.astrorderIM, enabled: e.target.checked },
                }))
              }
            />
            <strong>转发到微信 / 钉钉 / Telegram</strong>
          </label>
          {rule.actions.astrorderIM.enabled && (
            <>
              <div className="sp-row-between">
                <select
                  className="sp-select"
                  style={{ width: '58%' }}
                  value={rule.actions.astrorderIM.channel}
                  onChange={(e) =>
                    updateActions((a) => ({
                      ...a,
                      astrorderIM: {
                        ...a.astrorderIM,
                        channel: e.target.value as '' | 'wechat' | 'dingtalk' | 'telegram' | 'all',
                      },
                    }))
                  }
                >
                  <option value="">默认在线通道</option>
                  <option value="wechat">微信（官方 iLink Bot）</option>
                  <option value="dingtalk">钉钉机器人</option>
                  <option value="telegram">Telegram Bot</option>
                  <option value="all">全部在线通道</option>
                </select>
                <label className="sp-check">
                  <input
                    type="checkbox"
                    checked={rule.actions.astrorderIM.sendScreenshot}
                    onChange={(e) =>
                      updateActions((a) => ({
                        ...a,
                        astrorderIM: { ...a.astrorderIM, sendScreenshot: e.target.checked },
                      }))
                    }
                  />
                  <span>附带截图</span>
                </label>
              </div>
              <textarea
                className="sp-textarea"
                style={{ minHeight: 54 }}
                value={rule.actions.astrorderIM.messageTemplate}
                onChange={(e) =>
                  updateActions((a) => ({
                    ...a,
                    astrorderIM: { ...a.astrorderIM, messageTemplate: e.target.value },
                  }))
                }
              />
            </>
          )}
        </div>

        <div className="sp-action-box">
          <label className="sp-check">
            <input
              type="checkbox"
              checked={rule.actions.astrorderAgent.enabled}
              onChange={(e) =>
                updateActions((a) => ({
                  ...a,
                  astrorderAgent: { ...a.astrorderAgent, enabled: e.target.checked },
                }))
              }
            />
            <strong>自动触发星序 Agent / 专才 Bot 任务</strong>
          </label>
          {rule.actions.astrorderAgent.enabled && (
            <>
              <div className="sp-field">
                <label className="sp-label">触发方式</label>
                <select
                  className="sp-select"
                  value={rule.actions.astrorderAgent.mode}
                  onChange={(e) =>
                    updateActions((a) => ({
                      ...a,
                      astrorderAgent: { ...a.astrorderAgent, mode: e.target.value as 'existing' | 'new_session' | 'bot' },
                    }))
                  }
                >
                  <option value="existing">发送到已有星序会话</option>
                  <option value="new_session">在指定 Agent 新建会话执行</option>
                  <option value="bot">派单给指定专才 Bot</option>
                </select>
              </div>

              {rule.actions.astrorderAgent.mode === 'existing' && (
                <div className="sp-field">
                  <label className="sp-label">目标会话</label>
                  <select
                    className="sp-select"
                    value={rule.actions.astrorderAgent.sessionKey}
                    onChange={(e) =>
                      updateActions((a) => ({
                        ...a,
                        astrorderAgent: { ...a.astrorderAgent, sessionKey: e.target.value },
                      }))
                    }
                  >
                    <option value="">请选择星序会话（需先在「设置」同步）</option>
                    {(targets?.sessions || []).map((s) => (
                      <option key={s.key} value={s.key}>
                        {s.title} ({s.agent_id})
                      </option>
                    ))}
                  </select>
                </div>
              )}

              {rule.actions.astrorderAgent.mode === 'new_session' && (
                <div className="sp-field">
                  <label className="sp-label">目标 Agent</label>
                  <select
                    className="sp-select"
                    value={rule.actions.astrorderAgent.agentId}
                    onChange={(e) =>
                      updateActions((a) => ({
                        ...a,
                        astrorderAgent: { ...a.astrorderAgent, agentId: e.target.value },
                      }))
                    }
                  >
                    <option value="">请选择 Agent</option>
                    {(targets?.agents || []).map((ag) => (
                      <option key={ag.id} value={ag.id}>
                        {ag.name} ({ag.kind || ag.id})
                      </option>
                    ))}
                  </select>
                </div>
              )}

              {rule.actions.astrorderAgent.mode === 'bot' && (
                <div className="sp-field">
                  <label className="sp-label">目标专才 Bot</label>
                  <select
                    className="sp-select"
                    value={rule.actions.astrorderAgent.bot}
                    onChange={(e) =>
                      updateActions((a) => ({
                        ...a,
                        astrorderAgent: { ...a.astrorderAgent, bot: e.target.value },
                      }))
                    }
                  >
                    <option value="">请选择 Bot</option>
                    {(targets?.bots || []).map((b) => (
                      <option key={b.id} value={b.slug || b.id}>
                        {b.name}
                      </option>
                    ))}
                  </select>
                </div>
              )}

              <div className="sp-field">
                <label className="sp-label">
                  Prompt 模板（支持 {'{{rule.name}} {{page.url}} {{diff.summary}} {{diff.added}} {{fields.xxx}}'}）
                </label>
                <textarea
                  className="sp-textarea"
                  value={rule.actions.astrorderAgent.promptTemplate}
                  onChange={(e) =>
                    updateActions((a) => ({
                      ...a,
                      astrorderAgent: { ...a.astrorderAgent, promptTemplate: e.target.value },
                    }))
                  }
                />
              </div>

              <label className="sp-check">
                <input
                  type="checkbox"
                  checked={rule.actions.astrorderAgent.attachScreenshot}
                  onChange={(e) =>
                    updateActions((a) => ({
                      ...a,
                      astrorderAgent: { ...a.astrorderAgent, attachScreenshot: e.target.checked },
                    }))
                  }
                />
                <span>同时将当前网页画面作为图片附件传给 Agent</span>
              </label>
            </>
          )}
        </div>

        <div className="sp-action-box">
          <label className="sp-check">
            <input
              type="checkbox"
              checked={rule.actions.browserNotification.enabled}
              onChange={(e) =>
                updateActions((a) => ({
                  ...a,
                  browserNotification: { enabled: e.target.checked },
                }))
              }
            />
            <strong>浏览器原生系统通知（点击直达目标标签页）</strong>
          </label>
        </div>

        <div className="sp-action-box">
          <label className="sp-check">
            <input
              type="checkbox"
              checked={rule.actions.webhook.enabled}
              onChange={(e) =>
                updateActions((a) => ({
                  ...a,
                  webhook: { ...a.webhook, enabled: e.target.checked },
                }))
              }
            />
            <strong>自定义 HTTP Webhook（对接飞书/企微/自建服务）</strong>
          </label>
          {rule.actions.webhook.enabled && (
            <>
              <input
                className="sp-input sp-mono"
                value={rule.actions.webhook.url}
                onChange={(e) =>
                  updateActions((a) => ({
                    ...a,
                    webhook: { ...a.webhook, url: e.target.value },
                  }))
                }
                placeholder="https://hooks.example.com/..."
              />
              <textarea
                className="sp-textarea"
                style={{ minHeight: 54 }}
                value={rule.actions.webhook.bodyTemplate}
                onChange={(e) =>
                  updateActions((a) => ({
                    ...a,
                    webhook: { ...a.webhook, bodyTemplate: e.target.value },
                  }))
                }
              />
            </>
          )}
        </div>
      </div>

      <div className="sp-row">
        <button type="submit" className="sp-btn accent" style={{ flex: 1 }} disabled={saving}>
          {saving ? '保存中…' : '保存监控规则'}
        </button>
        <button type="button" className="sp-btn" onClick={onCancel}>
          取消
        </button>
      </div>
    </form>
  )
}
