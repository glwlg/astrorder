import { useCallback, useEffect, useMemo, useRef, useState } from 'react'
import { fetchAstrorderTargets, pingAstrorder, requestAIPlan } from '../shared/client'
import { getQuietHoursReason } from '../shared/engine'
import { createEmptyRule, RULE_PRESETS } from '../shared/presets'
import {
  clearLogs,
  DEFAULT_SETTINGS,
  deleteAutoClickRule,
  deleteRule,
  getAutoClickRules,
  getAutoClickStates,
  getCachedTargets,
  getConfigSyncMeta,
  getLogs,
  getPatrolHealth,
  getRules,
  getRuleStates,
  getSettings,
  saveCachedTargets,
  saveRules,
  saveSettings,
  upsertAutoClickRule,
  upsertRule,
} from '../shared/storage'
import type { ConfigSyncOutcome } from '../shared/config_sync'
import type {
  AstrorderTargets,
  AutoClickRule,
  AutoClickRuleState,
  ConfigSyncMeta,
  EventLogEntry,
  ExtensionSettings,
  PageSniffResult,
  PatrolHealth,
  PickedElementResult,
  PickPurpose,
  RuleState,
  WatchRule,
} from '../shared/types'
import {
  BroadcastIcon,
  CrosshairIcon,
  ExternalLinkIcon,
  GearIcon,
  PlayIcon,
  PlusIcon,
  RadarIcon,
  SendIcon,
  SparklesIcon,
} from './icons'
import { AutoClickPanel } from './AutoClickPanel'
import { RuleEditor } from './RuleEditor'
import { ScrapePanel } from './ScrapePanel'

type TabId = 'rules' | 'scrape' | 'logs' | 'clip' | 'settings'

const CONDITION_LABELS: Record<string, string> = {
  list_added: '仅列表新增',
  number_increased: '仅数字增大',
  any_change: '任意变化',
  number_gt: '数值大于',
  number_lt: '数值小于',
  contains: '包含关键词',
  not_contains: '不含关键词',
  regex: '正则匹配',
}

function fmtTime(ts?: number | string): string {
  if (!ts) return '尚未检测'
  const d = new Date(ts)
  if (Number.isNaN(d.getTime())) return String(ts)
  const p = (n: number) => String(n).padStart(2, '0')
  return `${p(d.getMonth() + 1)}-${p(d.getDate())} ${p(d.getHours())}:${p(d.getMinutes())}`
}

function fmtRelativeAgo(ts?: number, now = Date.now()): string {
  if (!ts) return '尚未巡检'
  const diffSec = Math.max(0, Math.floor((now - ts) / 1000))
  if (diffSec < 60) return '刚刚'
  if (diffSec < 3600) return `${Math.floor(diffSec / 60)} 分钟前`
  if (diffSec < 86400) return `${Math.floor(diffSec / 3600)} 小时前`
  return fmtTime(ts)
}

function getExtensionVersion(): string {
  try {
    return chrome.runtime.getManifest().version || '2.3.2'
  } catch {
    return '2.3.2'
  }
}

function formatEndpointHost(url: string): string {
  try {
    const u = new URL(url)
    return u.host || url
  } catch {
    return url || '127.0.0.1:30001'
  }
}

export function App() {
  const [tab, setTab] = useState<TabId>('rules')
  const [settings, setSettings] = useState<ExtensionSettings>(DEFAULT_SETTINGS)
  const [rules, setRules] = useState<WatchRule[]>([])
  const [states, setStates] = useState<Record<string, RuleState>>({})
  const [autoClickRules, setAutoClickRules] = useState<AutoClickRule[]>([])
  const [autoClickStates, setAutoClickStates] = useState<Record<string, AutoClickRuleState>>({})
  const [patrolHealth, setPatrolHealth] = useState<PatrolHealth>({})
  const [patrolRunningNow, setPatrolRunningNow] = useState(false)
  const [nowTick, setNowTick] = useState(() => Date.now())
  const [logs, setLogs] = useState<EventLogEntry[]>([])
  const [targets, setTargets] = useState<AstrorderTargets | null>(null)
  const [connected, setConnected] = useState(false)
  const [banner, setBanner] = useState<{ kind: 'info' | 'ok' | 'err'; text: string } | null>(null)

  const [editingRule, setEditingRule] = useState<WatchRule | null>(null)
  const [autoOpenXhrOnEdit, setAutoOpenXhrOnEdit] = useState(false)
  const [pickedElement, setPickedElement] = useState<PickedElementResult | null>(null)
  const [pickerTabId, setPickerTabId] = useState<number | null>(null)
  const [pickerPurpose, setPickerPurpose] = useState<PickPurpose>('rule')
  const [runningRuleId, setRunningRuleId] = useState<string | null>(null)
  const [monitorAiGoal, setMonitorAiGoal] = useState('')
  const [monitorAiBusy, setMonitorAiBusy] = useState(false)

  // Quick Clip state
  const [clipText, setClipText] = useState('')
  const [clipNote, setClipNote] = useState('')
  const [clipDest, setClipDest] = useState<'agent' | 'todo' | 'im'>('agent')
  const [clipAgentMode, setClipAgentMode] = useState<'existing' | 'new_session' | 'bot'>('existing')
  const [clipSessionKey, setClipSessionKey] = useState('')
  const [clipAgentId, setClipAgentId] = useState('')
  const [clipBot, setClipBot] = useState('')
  const [clipIMChannel, setClipIMChannel] = useState('')
  const [clipScreenshot, setClipScreenshot] = useState(true)
  const [clipping, setClipping] = useState(false)

  // Settings form helpers
  const [globalRedactText, setGlobalRedactText] = useState('')
  const [testingConn, setTestingConn] = useState(false)
  const [syncMeta, setSyncMeta] = useState<ConfigSyncMeta | null>(null)
  const [syncingConfig, setSyncingConfig] = useState(false)
  const importInputRef = useRef<HTMLInputElement>(null)

  const flash = useCallback((kind: 'info' | 'ok' | 'err', text: string) => {
    setBanner({ kind, text })
  }, [])

  const hydrateAll = useCallback(async () => {
    const [s, r, st, acr, acs, ph, l, cachedT, sm] = await Promise.all([
      getSettings(),
      getRules(),
      getRuleStates(),
      getAutoClickRules(),
      getAutoClickStates(),
      getPatrolHealth(),
      getLogs(),
      getCachedTargets(),
      getConfigSyncMeta(),
    ])
    setSettings(s)
    setGlobalRedactText((s.globalRedactPatterns || []).join('\n'))
    setClipSessionKey((prev) => prev || s.defaultClipSessionKey || '')
    setClipAgentId((prev) => prev || s.defaultClipAgentId || '')
    setClipBot((prev) => prev || s.defaultClipBot || '')
    setClipIMChannel((prev) => prev || s.defaultClipIMChannel || '')
    setRules(r)
    setStates(st)
    setAutoClickRules(acr)
    setAutoClickStates(acs)
    setPatrolHealth(ph)
    setLogs(l)
    if (cachedT) setTargets(cachedT)
    setSyncMeta(sm)

    if (s.pairingToken.trim()) {
      try {
        await pingAstrorder(s)
        setConnected(true)
        const freshTargets = await fetchAstrorderTargets(s)
        setTargets(freshTargets)
        await saveCachedTargets(freshTargets)
        const sentinelBot = (freshTargets.bots || []).find(
          (b) => b.slug === 'web-sentinel' || b.id === 'plugin-bot-web-sentinel',
        )
        if (sentinelBot) {
          setClipBot((prev) => prev || s.defaultClipBot || sentinelBot.slug || sentinelBot.id)
        }
        void chrome.runtime.sendMessage({ type: 'SENTINEL_PING_REMOTE_BRIDGE' }).catch(() => {})
      } catch {
        setConnected(false)
      }
    }
  }, [])

  useEffect(() => {
    void hydrateAll()
    void chrome.runtime.sendMessage({ type: 'SENTINEL_CLEAR_BADGE' }).catch(() => {})
    void chrome.runtime
      .sendMessage({ type: 'SENTINEL_GET_PATROL_HEALTH' })
      .then((resp: { ok?: boolean; health?: PatrolHealth } | undefined) => {
        if (resp?.ok && resp.health) setPatrolHealth(resp.health)
      })
      .catch(() => {})

    const tickTimer = window.setInterval(() => setNowTick(Date.now()), 30_000)

    const onStorageChange = (changes: Record<string, chrome.storage.StorageChange>, area: string) => {
      if (area !== 'local') return
      if (changes.ws_settings_v1) {
        const nextS: ExtensionSettings = {
          ...DEFAULT_SETTINGS,
          ...((changes.ws_settings_v1.newValue as Partial<ExtensionSettings>) || {}),
        }
        setSettings(nextS)
        setGlobalRedactText((nextS.globalRedactPatterns || []).join('\n'))
        setClipSessionKey((prev) => prev || nextS.defaultClipSessionKey || '')
        setClipAgentId((prev) => prev || nextS.defaultClipAgentId || '')
        setClipBot((prev) => prev || nextS.defaultClipBot || '')
        setClipIMChannel((prev) => prev || nextS.defaultClipIMChannel || '')
      }
      if (changes.ws_config_sync_meta_v1) {
        setSyncMeta((changes.ws_config_sync_meta_v1.newValue as ConfigSyncMeta) || null)
      }
      if (changes.ws_rules_v1) setRules((changes.ws_rules_v1.newValue as WatchRule[]) || [])
      if (changes.ws_rule_states_v1) setStates((changes.ws_rule_states_v1.newValue as Record<string, RuleState>) || {})
      if (changes.ws_auto_click_rules_v1) {
        setAutoClickRules((changes.ws_auto_click_rules_v1.newValue as AutoClickRule[]) || [])
      }
      if (changes.ws_auto_click_states_v1) {
        setAutoClickStates((changes.ws_auto_click_states_v1.newValue as Record<string, AutoClickRuleState>) || {})
      }
      if (changes.ws_patrol_health_v1) setPatrolHealth((changes.ws_patrol_health_v1.newValue as PatrolHealth) || {})
      if (changes.ws_event_logs_v1) setLogs((changes.ws_event_logs_v1.newValue as EventLogEntry[]) || [])
      if (changes.ws_last_pick_v1?.newValue) {
        const picked = changes.ws_last_pick_v1.newValue as PickedElementResult
        setPickerTabId(null)
        setPickedElement(picked)
        if (
          picked.purpose === 'scrape_row' ||
          picked.purpose === 'scrape_field' ||
          picked.purpose === 'scrape_next' ||
          picked.purpose === 'scrape_detail_field' ||
          picked.purpose === 'scrape_detail_click' ||
          picked.purpose === 'scrape_detail_close' ||
          picked.purpose === 'scrape_detail_table' ||
          picked.purpose === 'scrape_detail_step' ||
          picked.purpose === 'scrape_pre_target'
        ) {
          setTab('scrape')
          const msg =
            picked.purpose === 'scrape_row'
              ? `已锁定列表行（匹配 ${picked.matchedCount} 行）`
              : picked.purpose === 'scrape_field'
                ? `已添加字段「${picked.suggestedName || '字段'}」（匹配 ${picked.matchedCount} 项）`
                : picked.purpose === 'scrape_detail_field'
                  ? `已添加详情页下钻字段「${picked.suggestedName || '详情字段'}」`
                  : picked.purpose === 'scrape_detail_click'
                    ? `已锁定行内点击位置${picked.sampleText ? `「${picked.sampleText.slice(0, 12)}」` : ''}`
                    : picked.purpose === 'scrape_detail_close'
                      ? '已锁定抽屉/弹窗关闭按钮'
                      : picked.purpose === 'scrape_detail_table'
                        ? '已锁定抽屉内数据表格容器'
                        : picked.purpose === 'scrape_detail_step'
                          ? `已锁定抽屉内操作元素「${picked.suggestedName || '按钮'}」`
                          : picked.purpose === 'scrape_pre_target'
                            ? `已锁定前置筛选元素「${picked.suggestedName || '控件'}」`
                            : '已锁定「下一页」翻页按钮'
          flash('ok', msg)
        } else if (
          picked.purpose === 'watch_detail_field' ||
          picked.purpose === 'watch_detail_list_row' ||
          picked.purpose === 'watch_detail_list_subfield' ||
          picked.purpose === 'watch_action_button' ||
          picked.purpose === 'watch_action_input' ||
          picked.purpose === 'watch_action_confirm'
        ) {
          setTab('rules')
          const msg =
            picked.purpose === 'watch_detail_field'
              ? `已选取分型详情字段「${picked.suggestedName || '详情字段'}」`
              : picked.purpose === 'watch_detail_list_row'
                ? `已锁定列表行容器（命中 ${picked.matchedCount} 行），请继续点选行内子项`
                : picked.purpose === 'watch_detail_list_subfield'
                  ? `已添加行内子项「${picked.suggestedName || '子项'}」（命中 ${picked.matchedCount} 项）`
                  : picked.purpose === 'watch_action_button'
                ? `已选取页面操作按钮「${picked.suggestedName || '操作'}」`
                : picked.purpose === 'watch_action_input'
                  ? picked.isInputElement
                    ? `已选取意见输入框「${picked.suggestedName || '输入框'}」`
                    : '已选取输入区域（非原生 input/textarea，请核对选择器）'
                  : `已选取二次确认按钮「${picked.suggestedName || '确认'}」`
          flash('ok', msg)
        } else if (
          picked.purpose === 'auto_click_trigger' ||
          picked.purpose === 'auto_click_target'
        ) {
          setTab('rules')
          setEditingRule(null)
          flash(
            'ok',
            picked.purpose === 'auto_click_trigger'
              ? `已锁定弹框触发元素「${(picked.sampleText || picked.suggestedName || '元素').slice(0, 14)}」`
              : `已锁定弹框点击按钮「${(picked.sampleText || picked.suggestedName || '按钮').slice(0, 14)}」，请确认后保存`,
          )
        } else {
          setTab('rules')
          setAutoOpenXhrOnEdit(false)
          setEditingRule((cur) =>
            cur ||
            createEmptyRule({
              name: `${picked.pageTitle.slice(0, 20)} 监控`,
              urlPattern: picked.pageUrl.split('#')[0],
              targetUrl: picked.pageUrl,
              captureMode: picked.isListMode ? 'list' : 'dom',
              selector: picked.selector,
              itemSelector: picked.itemSelector,
              conditionType: picked.isLikelyNumericCounter
                ? 'number_increased'
                : picked.isListMode
                  ? 'list_added'
                  : 'any_change',
            }),
          )
          flash('ok', `已圈选目标（匹配 ${picked.matchedCount} 项），请完善条件后保存`)
        }
      }
    }
    chrome.storage.onChanged.addListener(onStorageChange)
    const onRuntimeMsg = (msg: { type?: string } | undefined) => {
      if (msg?.type === 'SENTINEL_PICKER_CLOSED') {
        setPickerTabId(null)
      }
    }
    chrome.runtime.onMessage.addListener(onRuntimeMsg)
    return () => {
      window.clearInterval(tickTimer)
      chrome.storage.onChanged.removeListener(onStorageChange)
      chrome.runtime.onMessage.removeListener(onRuntimeMsg)
    }
  }, [hydrateAll, flash])

  // Forward keyboard shortcuts from Side Panel straight to the webpage picker
  useEffect(() => {
    if (pickerTabId === null) return
    const sendKey = (key: string) => {
      void chrome.tabs.sendMessage(pickerTabId, { type: 'SENTINEL_PICKER_KEY', key }).catch(() => {})
      if (key === 'Escape') setPickerTabId(null)
    }
    const onKeyDown = (e: KeyboardEvent) => {
      const tag = (e.target as HTMLElement | null)?.tagName?.toLowerCase()
      if (tag === 'input' || tag === 'textarea' || tag === 'select') return
      if (
        e.key === 'ArrowUp' ||
        e.key === 'ArrowDown' ||
        e.key === 'Enter' ||
        e.key === 'Escape' ||
        e.key === ' ' ||
        e.key === 'Backspace' ||
        e.key.toLowerCase() === 'l' ||
        e.key.toLowerCase() === 'r'
      ) {
        e.preventDefault()
        sendKey(e.key)
      }
    }
    window.addEventListener('keydown', onKeyDown, true)
    return () => window.removeEventListener('keydown', onKeyDown, true)
  }, [pickerTabId])

  const getActiveTab = async (): Promise<chrome.tabs.Tab | undefined> => {
    const cur = await chrome.tabs.query({ active: true, currentWindow: true })
    if (cur[0]) return cur[0]
    const [activeTab] = await chrome.tabs.query({ active: true, lastFocusedWindow: true })
    return activeTab
  }

  const handleStartPicker = async (
    optsOrListMode: boolean | { listMode?: boolean; purpose?: PickPurpose; rowSelector?: string },
  ) => {
    const opts =
      typeof optsOrListMode === 'boolean'
        ? { listMode: optsOrListMode, purpose: 'rule' as PickPurpose, rowSelector: '' }
        : {
            listMode: Boolean(optsOrListMode.listMode),
            purpose: optsOrListMode.purpose || ('rule' as PickPurpose),
            rowSelector: optsOrListMode.rowSelector || '',
          }
    const activeTab = await getActiveTab()
    if (!activeTab?.id || !activeTab.url || !/^https?:\/\//i.test(activeTab.url)) {
      flash('err', '请先切到要操作的普通网页（http/https），再点击圈选')
      return
    }
    const msgPayload = {
      type: 'SENTINEL_START_PICKER',
      listMode: opts.listMode,
      purpose: opts.purpose,
      rowSelector: opts.rowSelector,
    }
    const hintText =
      opts.purpose === 'scrape_next'
        ? '请在左侧网页单击锁定「下一页」按钮，再点贴边绿条确认（双击直接确认）'
        : opts.purpose === 'scrape_field'
          ? '请在左侧网页单击锁定要捕获的字段，可点贴边绿条扩缩层级（双击直接确认）'
          : opts.purpose === 'scrape_detail_field'
            ? '请在已打开的详情页中单击锁定要下钻抓取的字段（双击直接确认）'
            : opts.purpose === 'scrape_detail_click'
              ? '请在列表页的任意一行里单击要模拟点击进入详情的位置（如「查看详情」按钮）'
              : opts.purpose === 'scrape_detail_close'
                ? '请在已打开的抽屉/弹窗中单击锁定右上角关闭按钮（×）'
                : opts.purpose === 'scrape_detail_table'
                  ? '请在已打开的抽屉/详情页中单击目标表格任意单元格，系统会自动吸附整张表格'
                  : opts.purpose === 'scrape_detail_step'
                    ? '请在已打开的抽屉内单击要先切换的标签或按钮（如 明细 tab / 按周）'
                    : opts.purpose === 'scrape_pre_target'
                      ? '请在左侧网页单击要自动操作的筛选控件（下拉菜单、切换按钮、输入框或查询按钮）'
                      : opts.purpose === 'scrape_row'
                ? '请在左侧网页单击锁定任意一行，可点贴边绿条扩缩层级（双击直接确认）'
                : opts.purpose === 'watch_detail_field'
                  ? '请在已打开的详情页单击锁定要提取的字段（双击直接确认）'
                  : opts.purpose === 'watch_detail_list_row'
                    ? '请在详情页单击任意一条流转记录外框，系统会自动匹配所有同类行（可按 ↑/↓ 微调）'
                    : opts.purpose === 'watch_detail_list_subfield'
                      ? '请在刚才锁定的任意一行内单击人名、操作或时间等子元素，系统会同步匹配每一行'
                      : opts.purpose === 'watch_action_button'
                    ? '请在已打开的详情页单击锁定要执行的操作按钮（如 同意 / 驳回）'
                    : opts.purpose === 'watch_action_input'
                      ? '请在已打开的详情页单击锁定意见输入框或文本域（双击直接确认）'
                      : opts.purpose === 'watch_action_confirm'
                        ? '请在弹窗中单击锁定二次确认按钮（将作为可选确认步骤追加）'
                        : opts.purpose === 'auto_click_trigger'
                          ? '请在已弹出的弹框上单击锁定特征元素或弹框外框（双击直接确认）'
                          : opts.purpose === 'auto_click_target'
                            ? '请在已弹出的弹框中单击锁定要自动点击的按钮（双击直接确认）'
                            : '在左侧网页单击锁定目标元素（移动鼠标不再跑偏），双击直接确认；键盘 ↑/↓/L/空格 已直通生效'
    try {
      try {
        const ping = (await chrome.tabs.sendMessage(activeTab.id, { type: 'SENTINEL_PING' }, { frameId: 0 })) as
          | { ok?: boolean; version?: number }
          | undefined
        if (!ping?.ok || (ping.version || 0) < 16) {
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
      await chrome.tabs.sendMessage(activeTab.id, msgPayload)
      setPickerTabId(activeTab.id)
      setPickerPurpose(opts.purpose)
      flash('info', hintText)
    } catch (err) {
      flash('err', `无法在该页面启动圈选器：${err instanceof Error ? err.message : String(err)}`)
    }
  }

  const handleQuickWideXhrCapture = async () => {
    const activeTab = await getActiveTab()
    const activeUrl = activeTab?.url && /^https?:\/\//i.test(activeTab.url) ? activeTab.url : ''
    const title = activeTab?.title ? `${activeTab.title.slice(0, 16)} 接口监听` : 'SPA 接口 JSON 监听'
    const draft = createEmptyRule({
      name: title,
      urlPattern: activeUrl ? activeUrl.split('#')[0] : '',
      targetUrl: activeUrl,
      captureMode: 'xhr',
      conditionType: 'list_added',
      scheduleEnabled: true,
      scheduleIntervalMin: 5,
    })
    if (settings.defaultClipSessionKey) {
      draft.actions.astrorderAgent.sessionKey = settings.defaultClipSessionKey
    }
    setAutoOpenXhrOnEdit(true)
    setEditingRule(draft)
  }

  const handleNewFromPreset = async (presetId: string) => {
    const preset = RULE_PRESETS.find((p) => p.id === presetId)
    if (!preset) return
    const activeTab = await getActiveTab()
    const activeUrl = activeTab?.url && /^https?:\/\//i.test(activeTab.url) ? activeTab.url : ''
    const draft = preset.build(activeUrl)
    if (settings.defaultClipSessionKey) {
      draft.actions.astrorderAgent.sessionKey = settings.defaultClipSessionKey
    }
    setAutoOpenXhrOnEdit(false)
    setEditingRule(draft)
  }

  const handleSaveRule = async (rule: WatchRule) => {
    const next = await upsertRule(rule)
    setRules(next)
    setEditingRule(null)
    setAutoOpenXhrOnEdit(false)
    flash('ok', `已保存规则「${rule.name}」`)
  }

  const handleToggleRule = async (rule: WatchRule) => {
    const next = await upsertRule({ ...rule, enabled: !rule.enabled })
    setRules(next)
  }

  const handleDeleteRule = async (ruleId: string) => {
    const next = await deleteRule(ruleId)
    setRules(next)
    flash('info', '已删除监控规则')
  }

  const handleSaveAutoClickRule = async (rule: AutoClickRule) => {
    const next = await upsertAutoClickRule(rule)
    setAutoClickRules(next)
    flash('ok', `已保存弹框自动点击规则「${rule.name}」`)
  }

  const handleToggleAutoClickRule = async (rule: AutoClickRule) => {
    const next = await upsertAutoClickRule({ ...rule, enabled: !rule.enabled })
    setAutoClickRules(next)
  }

  const handleDeleteAutoClickRule = async (ruleId: string) => {
    const next = await deleteAutoClickRule(ruleId)
    setAutoClickRules(next)
    flash('info', '已删除弹框自动点击规则')
  }

  const handleRunRuleNow = async (ruleId: string) => {
    setRunningRuleId(ruleId)
    try {
      const resp = (await chrome.runtime.sendMessage({
        type: 'SENTINEL_RUN_RULE_NOW',
        ruleId,
      })) as { ok: boolean; status?: string; summary?: string; error?: string }
      if (resp?.ok) {
        flash('ok', `检测结果：${resp.summary || resp.status}`)
      } else {
        flash('err', resp?.error || '检测失败')
      }
    } finally {
      setRunningRuleId(null)
    }
  }

  const handleRunPatrolNow = async (ignoreQuietHours = true) => {
    setPatrolRunningNow(true)
    try {
      const resp = (await chrome.runtime.sendMessage({
        type: 'SENTINEL_RUN_PATROL_NOW',
        forceAll: true,
        ignoreQuietHours,
      })) as {
        ok?: boolean
        summary?: { checkedRules: number; skippedQuietRules: number; errorRules: number; busy?: boolean }
        health?: PatrolHealth
        error?: string
      }
      if (resp?.health) setPatrolHealth(resp.health)
      if (resp?.ok) {
        if (resp.summary?.busy) {
          flash('info', '后台巡检正在进行中，请稍候片刻')
        } else {
          const checked = resp.summary?.checkedRules ?? 0
          const errs = resp.summary?.errorRules ?? 0
          if (checked === 0) {
            flash('info', '当前没有已开启的定时巡检规则')
          } else if (errs > 0) {
            flash('err', `全量巡检完成：已检 ${checked} 条，异常 ${errs} 条（详见下方规则卡片）`)
          } else {
            flash('ok', `全量巡检完成：已检测 ${checked} 条定时规则，全部正常`)
          }
        }
      } else {
        flash('err', resp?.error || '手动触发巡检失败')
      }
    } finally {
      setPatrolRunningNow(false)
      setNowTick(Date.now())
    }
  }

  const handleExportRules = () => {
    const blob = new Blob([JSON.stringify(rules, null, 2)], { type: 'application/json' })
    const url = URL.createObjectURL(blob)
    const a = document.createElement('a')
    a.href = url
    a.download = `astrorder-web-sentinel-rules-${new Date().toISOString().slice(0, 10)}.json`
    a.click()
    URL.revokeObjectURL(url)
    flash('ok', `已导出 ${rules.length} 条监控规则`)
  }

  const handleImportRules = async (file?: File) => {
    if (!file) return
    try {
      const text = await file.text()
      const parsed = JSON.parse(text) as unknown
      if (!Array.isArray(parsed)) throw new Error('JSON 必须是规则数组')
      const merged = [...rules]
      for (const item of parsed as WatchRule[]) {
        if (!item || typeof item !== 'object' || !item.name) continue
        const clean = createEmptyRule({ ...item, id: item.id || undefined })
        const idx = merged.findIndex((r) => r.id === clean.id)
        if (idx >= 0) merged[idx] = clean
        else merged.unshift(clean)
      }
      await saveRules(merged)
      setRules(merged)
      flash('ok', `已导入规则，当前共 ${merged.length} 条`)
    } catch (err) {
      flash('err', `导入失败：${err instanceof Error ? err.message : String(err)}`)
    }
  }

  // Quick Clip helpers
  const loadActivePageClip = async () => {
    const activeTab = await getActiveTab()
    if (!activeTab?.id) {
      flash('err', '未找到当前活动标签页')
      return
    }
    try {
      const resp = (await chrome.tabs.sendMessage(activeTab.id, { type: 'SENTINEL_GET_PAGE_CLIP' })) as {
        ok?: boolean
        selection?: string
        bodyText?: string
      }
      const picked = resp?.selection || resp?.bodyText?.slice(0, 1800) || activeTab.title || ''
      setClipText(picked)
      flash('ok', resp?.selection ? '已读取网页选中文本' : '已提取当前网页正文摘录')
    } catch {
      setClipText(activeTab.title || activeTab.url || '')
      flash('info', '该页面不支持正文提取，已填入页面标题与链接')
    }
  }

  const handleSendQuickClip = async () => {
    setClipping(true)
    try {
      const resp = (await chrome.runtime.sendMessage({
        type: 'SENTINEL_QUICK_CLIP',
        payload: {
          destination: clipDest,
          mode: clipAgentMode,
          sessionKey: clipSessionKey,
          agentId: clipAgentId,
          bot: clipBot,
          imChannel: clipIMChannel,
          text: clipText,
          note: clipNote,
          includeScreenshot: clipScreenshot,
        },
      })) as { ok: boolean; detail: string }
      if (resp?.ok) {
        flash('ok', `快捷投喂成功：${resp.detail}`)
        setClipNote('')
      } else {
        flash('err', `投喂失败：${resp?.detail || '未知错误'}`)
      }
    } finally {
      setClipping(false)
    }
  }

  const formatSyncSummary = (outcome?: ConfigSyncOutcome): string => {
    if (!outcome) return ''
    switch (outcome.status) {
      case 'pulled':
        return `，已从星序恢复 ${outcome.rulesCount} 条规则与 ${outcome.scrapeTasksCount} 个采集任务（v${outcome.revision}）`
      case 'pushed':
        return `，配置已上传星序（v${outcome.revision}）`
      case 'merged':
        return `，已合并双端配置并同步（v${outcome.revision}）`
      case 'up_to_date':
        return outcome.revision > 0 ? `，配置已是最新（v${outcome.revision}）` : ''
      default:
        return ''
    }
  }

  const triggerConfigSync = async (mode: 'auto' | 'pull') => {
    setSyncingConfig(true)
    try {
      const resp = (await chrome.runtime.sendMessage({
        type: 'SENTINEL_SYNC_CONFIG',
        mode,
      })) as { ok?: boolean; outcome?: ConfigSyncOutcome; error?: string } | undefined
      if (!resp?.ok || !resp.outcome) {
        flash('err', `同步配置失败：${resp?.error || '未知错误'}`)
        return
      }
      const o = resp.outcome
      if (o.status === 'skipped') {
        flash('info', '请先填写星序服务地址与配对 Token')
      } else if (o.status === 'idle') {
        flash('info', mode === 'pull' ? '星序暂未保存过哨兵配置' : '当前为默认空配置，暂无需上传')
      } else {
        flash('ok', `配置同步完成${formatSyncSummary(o)}`)
      }
    } catch (err) {
      flash('err', `同步配置失败：${err instanceof Error ? err.message : String(err)}`)
    } finally {
      setSyncingConfig(false)
    }
  }

  // Settings save & test
  const handleSaveAndTest = async () => {
    setTestingConn(true)
    const nextSettings: ExtensionSettings = {
      ...settings,
      globalRedactPatterns: globalRedactText
        .split('\n')
        .map((s) => s.trim())
        .filter(Boolean),
    }
    await saveSettings(nextSettings)
    setSettings(nextSettings)

    if (!nextSettings.pairingToken.trim()) {
      setConnected(false)
      setTestingConn(false)
      flash('info', '设置已保存（未填配对 Token，可使用浏览器通知与 Webhook）')
      return
    }

    try {
      await pingAstrorder(nextSettings)
      const freshTargets = await fetchAstrorderTargets(nextSettings)
      setTargets(freshTargets)
      await saveCachedTargets(freshTargets)
      setConnected(true)
      let syncNote = ''
      try {
        const syncResp = (await chrome.runtime.sendMessage({
          type: 'SENTINEL_SYNC_CONFIG',
          mode: 'auto',
        })) as { ok?: boolean; outcome?: ConfigSyncOutcome } | undefined
        if (syncResp?.ok) {
          syncNote = formatSyncSummary(syncResp.outcome)
        }
      } catch {
        // Non-fatal: connection succeeded; background sync will retry
      }
      flash(
        'ok',
        `已连通星序！同步到 ${freshTargets.agents.length} 个 Agent、${freshTargets.sessions.length} 个会话、${freshTargets.bots.length} 个 Bot${syncNote}`,
      )
    } catch (err) {
      setConnected(false)
      flash('err', `连接星序失败：${err instanceof Error ? err.message : String(err)}`)
    } finally {
      setTestingConn(false)
    }
  }

  const handleAIPlanMonitor = async () => {
    const goal = monitorAiGoal.trim() || '监控当前页面的核心列表或待处理列表，有新增条目时立即提醒我'
    setMonitorAiBusy(true)
    try {
      const activeTab = await getActiveTab()
      if (!activeTab?.id || !activeTab.url || !/^https?:\/\//i.test(activeTab.url)) {
        flash('err', '请先切到要监控的普通网页（http/https）')
        return
      }
      try {
        await chrome.tabs.sendMessage(activeTab.id, { type: 'SENTINEL_STOP_PICKER' })
      } catch {
        await chrome.scripting.executeScript({
          target: { tabId: activeTab.id, allFrames: true },
          files: ['content/content.js'],
        })
      }
      const sniffResp = (await chrome.tabs.sendMessage(activeTab.id, { type: 'SENTINEL_SNIFF_PAGE' })) as {
        ok?: boolean
        sniff?: PageSniffResult
        error?: string
      } | undefined
      if (!sniffResp?.ok || !sniffResp.sniff) {
        flash('err', sniffResp?.error || '嗅探当前网页失败')
        return
      }
      const plan = await requestAIPlan(settings, { goal, mode: 'monitor', sniff: sniffResp.sniff })
      const sentinelBot = targets?.bots?.find(
        (b) => b.slug === 'web-sentinel' || b.id === 'plugin-bot-web-sentinel',
      )
      const rule = createEmptyRule({
        name: plan.task_name || `${sniffResp.sniff.pageTitle.slice(0, 18)} 监控`,
        urlPattern: sniffResp.sniff.pageUrl.split('#')[0],
        targetUrl: sniffResp.sniff.pageUrl,
        captureMode: 'list',
        selector: plan.item_selector,
        itemSelector: plan.item_selector,
        conditionType: plan.condition_type || 'list_added',
        scheduleEnabled: true,
        scheduleIntervalMin: 5,
      })
      if (sentinelBot) {
        rule.actions.astrorderAgent.mode = 'bot'
        rule.actions.astrorderAgent.bot = sentinelBot.slug || sentinelBot.id
      }
      setAutoOpenXhrOnEdit(false)
      setEditingRule(rule)
      if (plan.item_selector) {
        void chrome.tabs
          .sendMessage(activeTab.id, {
            type: 'SENTINEL_PREVIEW_HIGHLIGHT',
            itemSelector: plan.item_selector,
            message: 'AI 已锁定监控区域并高亮预览，确认后点击保存规则',
          })
          .catch(() => {})
      }
      flash('ok', `${plan.used_llm ? 'AI 副驾驶' : '智能嗅探'}已配好监控：${plan.explanation}`)
    } catch (err) {
      flash('err', `AI 配置监控失败：${err instanceof Error ? err.message : String(err)}`)
    } finally {
      setMonitorAiBusy(false)
    }
  }

  const endpointHost = useMemo(() => formatEndpointHost(settings.serverUrl), [settings.serverUrl])
  const extensionVersion = useMemo(() => getExtensionVersion(), [])
  const quietReason = useMemo(() => getQuietHoursReason(new Date(nowTick), settings), [nowTick, settings])
  const hasScheduledRules = useMemo(
    () => rules.some((r) => r.enabled && (r.scheduleEnabled || r.autoRefreshEnabled)),
    [rules],
  )
  const hasQuietAffectedRule = useMemo(
    () => rules.some((r) => r.enabled && (r.scheduleEnabled || r.autoRefreshEnabled) && r.respectQuietHours),
    [rules],
  )
  const isPatrolInProgress = Boolean(
    patrolRunningNow || (patrolHealth.inProgressSince && nowTick - patrolHealth.inProgressSince < 90_000),
  )
  const lastHeartbeatTs = patrolHealth.lastCompletedAt || patrolHealth.lastTickAt
  const isPatrolStale = Boolean(
    hasScheduledRules && !isPatrolInProgress && lastHeartbeatTs && nowTick - lastHeartbeatTs > 3 * 60_000,
  )

  return (
    <div className="sp-shell">
      {/* 1. Compact Machined Header (44px) + Segmented Tab Bar */}
      <header className="sp-topbar">
        <div className="sp-brand-bar">
          <div className="sp-brand-left">
            <span className="sp-brand-mark">
              <RadarIcon size={13} />
            </span>
            <span className="sp-brand-title">星序哨兵</span>
            <span className="sp-ver-tag">v{extensionVersion}</span>
            <span className="sp-vsep" />
            <span className={`sp-conn-inline${connected ? ' ok' : ''}`}>
              <span className={`sp-diode ${connected ? 'green' : 'amber'}`} aria-hidden="true" />
              {connected ? '已就绪' : '待配对'}
            </span>
          </div>

          <button
            type="button"
            className={`sp-icon-btn${tab === 'settings' ? ' is-active' : ''}`}
            title="连接与偏好设置"
            aria-label="连接与偏好设置"
            onClick={() => setTab('settings')}
          >
            <GearIcon size={14} />
          </button>
        </div>

        <div className="sp-nav-wrap">
          <nav className="sp-nav" role="tablist" aria-label="扩展功能导航">
            <button
              type="button"
              role="tab"
              aria-selected={tab === 'rules'}
              className="sp-nav-btn"
              onClick={() => setTab('rules')}
            >
              <span>监控</span>
              {rules.length > 0 && <span className="sp-badge">{rules.length}</span>}
            </button>
            <button
              type="button"
              role="tab"
              aria-selected={tab === 'scrape'}
              className="sp-nav-btn"
              onClick={() => setTab('scrape')}
            >
              <span>采集</span>
            </button>
            <button
              type="button"
              role="tab"
              aria-selected={tab === 'logs'}
              className="sp-nav-btn"
              onClick={() => {
                setTab('logs')
                void chrome.runtime.sendMessage({ type: 'SENTINEL_CLEAR_BADGE' }).catch(() => {})
              }}
            >
              <span>记录</span>
              {logs.length > 0 && <span className="sp-badge">{logs.length}</span>}
            </button>
            <button
              type="button"
              role="tab"
              aria-selected={tab === 'clip'}
              className="sp-nav-btn"
              onClick={() => setTab('clip')}
            >
              <span>投喂</span>
            </button>
            <button
              type="button"
              role="tab"
              aria-selected={tab === 'settings'}
              className="sp-nav-btn"
              onClick={() => setTab('settings')}
            >
              <span>设置</span>
            </button>
          </nav>
        </div>
      </header>

      <main className="sp-body">
        {pickerTabId !== null && (
          <div className="sp-card sp-checkpoint-banner">
            <div className="sp-row-between">
              <strong className="sp-section-title">
                <CrosshairIcon size={13} /> 正在圈选网页元素（键盘直通生效）
              </strong>
              <button
                type="button"
                className="sp-btn ghost sm"
                onClick={() => {
                  void chrome.tabs.sendMessage(pickerTabId, { type: 'SENTINEL_PICKER_KEY', key: 'Escape' }).catch(() => {})
                  setPickerTabId(null)
                }}
              >
                退出圈选
              </button>
            </div>
            <p className="sp-muted">
              在网页中<strong>单击锁定</strong>，<strong>双击</strong>直接确认；也可用下方微调键：
            </p>
            <div className="sp-row">
              <button
                type="button"
                className="sp-btn sm"
                onClick={() => void chrome.tabs.sendMessage(pickerTabId, { type: 'SENTINEL_PICKER_KEY', key: 'ArrowUp' }).catch(() => {})}
              >
                ↑ 扩大一级
              </button>
              <button
                type="button"
                className="sp-btn sm"
                onClick={() => void chrome.tabs.sendMessage(pickerTabId, { type: 'SENTINEL_PICKER_KEY', key: 'ArrowDown' }).catch(() => {})}
              >
                ↓ 缩小一级
              </button>
              {pickerPurpose === 'rule' && (
                <button
                  type="button"
                  className="sp-btn sm"
                  onClick={() => void chrome.tabs.sendMessage(pickerTabId, { type: 'SENTINEL_PICKER_KEY', key: 'l' }).catch(() => {})}
                >
                  单/列表 (L)
                </button>
              )}
              <button
                type="button"
                className="sp-btn sm"
                onClick={() => void chrome.tabs.sendMessage(pickerTabId, { type: 'SENTINEL_PICKER_KEY', key: ' ' }).catch(() => {})}
              >
                锁定 (空格)
              </button>
              <button
                type="button"
                className="sp-btn accent sm"
                onClick={() => void chrome.tabs.sendMessage(pickerTabId, { type: 'SENTINEL_PICKER_KEY', key: 'Enter' }).catch(() => {})}
              >
                确认选中
              </button>
            </div>
          </div>
        )}

        {banner && (
          <div
            role={banner.kind === 'err' ? 'alert' : 'status'}
            aria-live={banner.kind === 'err' ? 'assertive' : 'polite'}
            className={`sp-banner ${banner.kind === 'ok' ? 'ok' : banner.kind === 'err' ? 'err' : ''}`}
          >
            {banner.text}
          </div>
        )}

        {/* TAB 1: WATCH RULES */}
        {tab === 'rules' && (
          editingRule ? (
            <RuleEditor
              initialRule={editingRule}
              autoOpenXhrPicker={autoOpenXhrOnEdit}
              targets={targets}
              pickedElement={pickedElement}
              onClearPicked={() => setPickedElement(null)}
              onStartPicker={(listMode) => void handleStartPicker(listMode)}
              onSave={handleSaveRule}
              onCancel={() => {
                setEditingRule(null)
                setAutoOpenXhrOnEdit(false)
              }}
            />
          ) : (
            <>
              {/* Primary Quick-Action Dock (Astrorder Violet 2px Top Hairline) */}
              <section className="sp-card sp-ai-card">
                <div className="sp-input-wrap">
                  <input
                    className="sp-input"
                    style={{ paddingRight: 44 }}
                    value={monitorAiGoal}
                    onChange={(e) => setMonitorAiGoal(e.target.value)}
                    onKeyDown={(e) => {
                      if (e.key === 'Enter' && !monitorAiBusy) void handleAIPlanMonitor()
                    }}
                    placeholder="说一句话，AI 帮配网页监控或变更提醒…"
                  />
                  <span className="sp-input-kbd">↵ 回车</span>
                </div>

                <div className="sp-dock-grid">
                  <button
                    type="button"
                    className="sp-btn accent sm"
                    onClick={() => void handleStartPicker(true)}
                  >
                    <CrosshairIcon size={12} /> 圈选网页
                  </button>
                  <button
                    type="button"
                    className="sp-btn sm"
                    onClick={() => void handleQuickWideXhrCapture()}
                    title="弹出 1160×740 宽屏 DevTools 接口抓包器，查看完整 JSON 树并勾选字段"
                  >
                    <BroadcastIcon size={12} /> 宽屏抓包
                  </button>
                  <button
                    type="button"
                    className="sp-btn violet sm"
                    disabled={monitorAiBusy}
                    onClick={() => void handleAIPlanMonitor()}
                  >
                    <SparklesIcon size={12} /> {monitorAiBusy ? '规划中…' : 'AI 一键配'}
                  </button>
                </div>
              </section>

              {/* Quiet Hours / Weekend Pause Notice */}
              {quietReason && hasQuietAffectedRule && (
                <div className="sp-quiet-bar">
                  <div className="sp-quiet-bar-top">
                    <span className="sp-diode amber" aria-hidden="true" />
                    <span className="sp-quiet-bar-text">
                      <strong>定时巡检已暂停</strong> · {quietReason}
                    </span>
                  </div>
                  <div className="sp-quiet-bar-actions">
                    <button
                      type="button"
                      className="sp-flat-act"
                      onClick={() => setTab('settings')}
                    >
                      调整免打扰设置
                    </button>
                    <button
                      type="button"
                      className="sp-flat-act is-primary"
                      disabled={isPatrolInProgress}
                      onClick={() => void handleRunPatrolNow(true)}
                    >
                      {isPatrolInProgress ? '巡检中…' : '忽略免打扰立即全检'}
                    </button>
                  </div>
                </div>
              )}

              {/* Background Patrol Heartbeat Telemetry */}
              {hasScheduledRules && (
                <div className={`sp-patrol-bar${isPatrolStale ? ' is-stale' : ''}`}>
                  <div className="sp-patrol-left">
                    <span
                      className={`sp-diode ${isPatrolInProgress ? 'orange' : isPatrolStale ? 'danger' : 'green'}`}
                      aria-hidden="true"
                    />
                    <span className="sp-patrol-text">
                      {isPatrolInProgress
                        ? '后台巡检执行中…'
                        : isPatrolStale
                          ? `巡检心跳停滞（上次 ${fmtRelativeAgo(lastHeartbeatTs, nowTick)}）`
                          : lastHeartbeatTs
                            ? `后台巡检正常 · 心跳 ${fmtRelativeAgo(lastHeartbeatTs, nowTick)}`
                            : '后台巡检已就绪 · 等待首次心跳'}
                    </span>
                  </div>
                  <button
                    type="button"
                    className="sp-flat-act is-primary sp-patrol-btn"
                    disabled={isPatrolInProgress}
                    onClick={() => void handleRunPatrolNow(true)}
                  >
                    {isPatrolInProgress ? '巡检中…' : isPatrolStale ? '恢复巡检' : '立即全检'}
                  </button>
                </div>
              )}

              {/* Watch Rule List Header */}
              <div className="sp-section-head">
                <div className="sp-section-label">
                  <span>监控规则</span>
                  <span className="sp-count-box">{rules.length}</span>
                </div>
                <div className="sp-row" style={{ gap: 6 }}>
                  <button
                    type="button"
                    className="sp-flat-act is-primary"
                    onClick={() => {
                      setAutoOpenXhrOnEdit(false)
                      setEditingRule(createEmptyRule())
                    }}
                  >
                    <PlusIcon size={11} /> 新建
                  </button>
                  <span className="sp-vsep" />
                  <button
                    type="button"
                    className="sp-flat-act"
                    onClick={handleExportRules}
                    disabled={rules.length === 0}
                  >
                    导出
                  </button>
                  <button
                    type="button"
                    className="sp-flat-act"
                    onClick={() => importInputRef.current?.click()}
                  >
                    导入
                  </button>
                  <input
                    ref={importInputRef}
                    type="file"
                    accept="application/json"
                    style={{ display: 'none' }}
                    onChange={(e) => {
                      void handleImportRules(e.target.files?.[0])
                      e.target.value = ''
                    }}
                  />
                </div>
              </div>

              {rules.length === 0 ? (
                <div className="sp-card">
                  <p className="sp-muted" style={{ textAlign: 'center', padding: '10px 4px' }}>
                    还没有监控规则。打开目标网页，点上方「圈选网页」「宽屏抓包」或选用下方场景模板即可 10 秒建好。
                  </p>
                </div>
              ) : (
                rules.map((rule) => {
                  const st = states[rule.id]
                  const isAuth = st?.lastStatus === 'auth_expired'
                  const isErr = st?.lastStatus === 'error'
                  const isSkipped = st?.lastStatus === 'skipped'
                  const isQuietPaused = Boolean(
                    rule.enabled && (rule.scheduleEnabled || rule.autoRefreshEnabled) && rule.respectQuietHours && quietReason,
                  )
                  const modeTag =
                    rule.captureMode === 'xhr'
                      ? st?.lastXhrRequest
                        ? `${st.lastXhrRequest.method} · 录制接口`
                        : `${rule.xhrMethod === 'ANY' ? 'XHR' : rule.xhrMethod} · 接口 JSON`
                      : rule.captureMode === 'list'
                        ? 'DOM Diff'
                        : 'DOM 元素'
                  const condLabel = CONDITION_LABELS[rule.conditionType] || rule.conditionType
                  const subtypeCount = rule.drilldownProfiles?.length || 0
                  const subtypePart = subtypeCount > 0 ? ` · ${subtypeCount}分型` : ''
                  const schedulePart = rule.scheduleEnabled ? ` · 每${rule.scheduleIntervalMin}分巡检` : ''
                  const rightMeta = rule.autoRefreshEnabled
                    ? `${rule.autoRefreshIntervalMin || 10}分刷新`
                    : rule.captureMode === 'xhr'
                      ? '接口监听'
                      : '实时监听'
                  const diodeTone = !rule.enabled
                    ? ''
                    : isAuth || isErr || isSkipped || isQuietPaused
                      ? 'amber'
                      : 'green'

                  return (
                    <article
                      key={rule.id}
                      className={`sp-rule-card${isAuth ? ' auth-alert' : isErr || isSkipped ? ' is-warn' : ''}`}
                    >
                      <div className="sp-rule-head">
                        <div className="sp-rule-title-wrap">
                          <span className={`sp-diode ${diodeTone}`} aria-hidden="true" />
                          <span className="sp-rule-name" title={rule.name}>
                            {rule.name}
                          </span>
                        </div>
                        <label className="sp-toggle" title={rule.enabled ? '规则已开启（点击暂停）' : '规则已暂停（点击开启）'}>
                          <input
                            type="checkbox"
                            checked={rule.enabled}
                            onChange={() => void handleToggleRule(rule)}
                          />
                          <span className="sp-toggle-track" />
                        </label>
                      </div>

                      {/* Single Recessed Monospace Telemetry Strip */}
                      <div className="sp-rule-strip">
                        <span className="sp-rule-strip-left">
                          <strong>{modeTag}</strong> · {condLabel}
                          {subtypePart}
                          {schedulePart}
                        </span>
                        <span className={`sp-rule-strip-right${rule.autoRefreshEnabled ? ' is-amber' : ''}`}>
                          {rightMeta}
                        </span>
                      </div>

                      {/* Compact Reading Row */}
                      <div className="sp-rule-reading" title={st?.lastText || rule.urlPattern}>
                        <span className="sp-rule-reading-left">
                          {st?.lastItems && st.lastItems.length > 0 ? (
                            <>
                              当前 <strong>{st.lastItems.length}</strong> 项
                            </>
                          ) : st?.lastText ? (
                            <>值 {st.lastText.slice(0, 18)}</>
                          ) : (
                            rule.urlPattern || '任意页面'
                          )}
                          {' · '}
                          {fmtTime(st?.lastCheckedAt)}
                        </span>
                        {isAuth ? (
                          <span className="sp-rule-reading-right err">登录态过期</span>
                        ) : isErr ? (
                          <span className="sp-rule-reading-right warn">检测异常</span>
                        ) : isSkipped ? (
                          <span className="sp-rule-reading-right warn">已跳过</span>
                        ) : isQuietPaused ? (
                          <span className="sp-rule-reading-right warn">免打扰暂停</span>
                        ) : (
                          <span className="sp-rule-reading-right ok">触发 {st?.triggerCount || 0} 次</span>
                        )}
                      </div>

                      {st?.lastError && (
                        <div className={`sp-rule-error${isSkipped ? ' is-warn' : ''}`}>
                          {st.lastError}
                        </div>
                      )}

                      {/* Flat Hairline Footer */}
                      <div className="sp-rule-foot">
                        <button
                          type="button"
                          className="sp-flat-act is-primary"
                          disabled={runningRuleId === rule.id}
                          onClick={() => void handleRunRuleNow(rule.id)}
                        >
                          <PlayIcon size={10} />
                          {runningRuleId === rule.id ? '检测中…' : '立即检测'}
                        </button>
                        <div className="sp-row" style={{ gap: 8 }}>
                          <button
                            type="button"
                            className="sp-flat-act"
                            onClick={() => {
                              setAutoOpenXhrOnEdit(false)
                              setEditingRule(rule)
                            }}
                          >
                            编辑
                          </button>
                          <button
                            type="button"
                            className="sp-flat-act is-danger"
                            onClick={() => void handleDeleteRule(rule.id)}
                          >
                            删除
                          </button>
                        </div>
                      </div>
                    </article>
                  )
                })
              )}

              {/* Popup Auto-Click Rules Section */}
              <AutoClickPanel
                rules={autoClickRules}
                states={autoClickStates}
                pickedElement={pickedElement}
                onClearPicked={() => setPickedElement(null)}
                onStartPicker={(opts) => void handleStartPicker(opts)}
                onSaveRule={handleSaveAutoClickRule}
                onToggleRule={handleToggleAutoClickRule}
                onDeleteRule={handleDeleteAutoClickRule}
                onFlash={flash}
              />

              {/* Compact Quick Preset Templates */}
              <details className="sp-preset-disclosure" open={rules.length === 0}>
                <summary>
                  <span>场景快速模板（{RULE_PRESETS.length}）</span>
                  <span style={{ fontSize: 12, color: 'var(--muted)' }}>列表 · 价格 · 接口</span>
                </summary>
                <div className="sp-preset-grid">
                  {RULE_PRESETS.map((preset) => (
                    <button
                      key={preset.id}
                      type="button"
                      className="sp-preset-card"
                      onClick={() => void handleNewFromPreset(preset.id)}
                    >
                      <span className="sp-preset-tag">{preset.badge}</span>
                      <span className="sp-preset-title">{preset.title}</span>
                      <span className="sp-preset-desc">{preset.description}</span>
                    </button>
                  ))}
                </div>
              </details>
            </>
          )
        )}

        {/* TAB 2: SCRAPE */}
        {tab === 'scrape' && (
          <ScrapePanel
            settings={settings}
            targets={targets}
            defaultSessionKey={settings.defaultClipSessionKey}
            defaultBot={
              settings.defaultClipBot ||
              targets?.bots?.find((b) => b.slug === 'web-sentinel' || b.id === 'plugin-bot-web-sentinel')?.slug ||
              ''
            }
            pickedElement={pickedElement}
            onClearPicked={() => setPickedElement(null)}
            onStartPicker={(opts) => void handleStartPicker(opts)}
            onFlash={flash}
          />
        )}

        {/* TAB 3: LOGS */}
        {tab === 'logs' && (
          <>
            <div className="sp-section-head">
              <div className="sp-section-label">
                <span>变更与触发日志</span>
                <span className="sp-count-box">{logs.length}</span>
              </div>
              {logs.length > 0 && (
                <button
                  type="button"
                  className="sp-flat-act is-danger"
                  onClick={async () => {
                    await clearLogs()
                    setLogs([])
                    flash('info', '已清空本地记录')
                  }}
                >
                  清空记录
                </button>
              )}
            </div>

            {logs.length === 0 ? (
              <div className="sp-card">
                <p className="sp-muted" style={{ textAlign: 'center', padding: '14px 4px' }}>
                  暂无捕获记录。当监控网页发生变化或执行快捷投喂时，会实时沉淀在这里。
                </p>
              </div>
            ) : (
              logs.map((entry) => (
                <article key={entry.id} className={`sp-rule-card${entry.authExpired ? ' auth-alert' : ''}`}>
                  <div className="sp-row-between">
                    <strong style={{ fontSize: 13.5 }}>{entry.ruleName}</strong>
                    <span className="sp-muted sp-mono">{fmtTime(entry.timestamp)}</span>
                  </div>
                  <div style={{ fontSize: 13.5 }}>{entry.summary}</div>

                  {(entry.diff?.added_items?.length || entry.diff?.removed_items?.length) ? (
                    <div className="sp-diff-box">
                      {entry.diff.added_items?.map((it, idx) => (
                        <div key={`a-${idx}`} className="sp-diff-add">
                          + {it}
                        </div>
                      ))}
                      {entry.diff.removed_items?.map((it, idx) => (
                        <div key={`r-${idx}`} className="sp-diff-rem">
                          - {it}
                        </div>
                      ))}
                    </div>
                  ) : null}

                  <div className="sp-rule-foot">
                    <div className="sp-pills">
                      {entry.results.map((r, i) => (
                        <span key={i} className={`sp-pill ${r.ok ? 'green' : 'danger'}`} title={r.detail}>
                          {r.channel}: {r.ok ? '成功' : r.detail}
                        </span>
                      ))}
                    </div>
                    {entry.pageUrl && (
                      <button
                        type="button"
                        className="sp-flat-act is-primary"
                        onClick={() => void chrome.tabs.create({ url: entry.pageUrl })}
                      >
                        原网页 <ExternalLinkIcon size={11} />
                      </button>
                    )}
                  </div>
                </article>
              ))
            )}
          </>
        )}

        {/* TAB 4: QUICK CLIP */}
        {tab === 'clip' && (
          <div className="sp-card">
            <div className="sp-row-between">
              <strong className="sp-section-title">当前网页快捷投喂</strong>
              <button type="button" className="sp-btn sm" onClick={() => void loadActivePageClip()}>
                读取当前页/选区
              </button>
            </div>
            <p className="sp-muted">
              将当前浏览的详情页、报错页或网页选区，连同可见画面截图一键送到星序 Agent、待我决策或微信/钉钉/Telegram。
            </p>

            <div className="sp-field">
              <label className="sp-label">附言 / 指令（可选）</label>
              <input
                className="sp-input"
                value={clipNote}
                onChange={(e) => setClipNote(e.target.value)}
                placeholder="例如：帮我总结当前页面的关键信息与异常点"
              />
            </div>

            <div className="sp-field">
              <label className="sp-label">投喂内容</label>
              <textarea
                className="sp-textarea"
                style={{ minHeight: 86 }}
                value={clipText}
                onChange={(e) => setClipText(e.target.value)}
                placeholder="点右上角「读取当前页/选区」，或直接粘贴文本"
              />
            </div>

            <div className="sp-field">
              <label className="sp-label">目标动作</label>
              <select
                className="sp-select"
                value={clipDest}
                onChange={(e) => setClipDest(e.target.value as 'agent' | 'todo' | 'im')}
              >
                <option value="agent">发给星序 Agent / 专才 Bot</option>
                <option value="todo">写入「待我决策」个人待办</option>
                <option value="im">转发到微信 / 钉钉 / Telegram</option>
              </select>
            </div>

            {clipDest === 'agent' && (
              <>
                <select
                  className="sp-select"
                  value={clipAgentMode}
                  onChange={(e) => setClipAgentMode(e.target.value as 'existing' | 'new_session' | 'bot')}
                >
                  <option value="existing">发到已有会话</option>
                  <option value="new_session">新建 Agent 会话</option>
                  <option value="bot">派单给专才 Bot</option>
                </select>
                {clipAgentMode === 'existing' && (
                  <select className="sp-select" value={clipSessionKey} onChange={(e) => setClipSessionKey(e.target.value)}>
                    <option value="">选择星序会话</option>
                    {(targets?.sessions || []).map((s) => (
                      <option key={s.key} value={s.key}>
                        {s.title} ({s.agent_id})
                      </option>
                    ))}
                  </select>
                )}
                {clipAgentMode === 'new_session' && (
                  <select className="sp-select" value={clipAgentId} onChange={(e) => setClipAgentId(e.target.value)}>
                    <option value="">选择 Agent</option>
                    {(targets?.agents || []).map((a) => (
                      <option key={a.id} value={a.id}>
                        {a.name}
                      </option>
                    ))}
                  </select>
                )}
                {clipAgentMode === 'bot' && (
                  <select className="sp-select" value={clipBot} onChange={(e) => setClipBot(e.target.value)}>
                    <option value="">选择 Bot</option>
                    {(targets?.bots || []).map((b) => (
                      <option key={b.id} value={b.slug || b.id}>
                        {b.name}
                      </option>
                    ))}
                  </select>
                )}
              </>
            )}

            {clipDest === 'im' && (
              <select className="sp-select" value={clipIMChannel} onChange={(e) => setClipIMChannel(e.target.value)}>
                <option value="">默认在线通道</option>
                <option value="wechat">微信</option>
                <option value="dingtalk">钉钉</option>
                <option value="telegram">Telegram</option>
                <option value="all">全部在线通道</option>
              </select>
            )}

            <label className="sp-check">
              <input
                type="checkbox"
                checked={clipScreenshot}
                onChange={(e) => setClipScreenshot(e.target.checked)}
              />
              <span>附带当前可见网页截图</span>
            </label>

            <button
              type="button"
              className="sp-btn accent full"
              disabled={clipping}
              onClick={() => void handleSendQuickClip()}
            >
              <SendIcon size={12} /> {clipping ? '正在发送…' : '立即投喂到星序'}
            </button>
          </div>
        )}

        {/* TAB 5: SETTINGS */}
        {tab === 'settings' && (
          <>
            <div className="sp-card">
              <h3 className="sp-section-title">星序服务连接</h3>
              <p className="sp-muted">请打开星序「网页哨兵」页面复制服务地址与配对 Token。</p>

              <div className="sp-field">
                <label className="sp-label">星序服务地址</label>
                <input
                  className="sp-input sp-mono"
                  value={settings.serverUrl}
                  onChange={(e) => setSettings((s) => ({ ...s, serverUrl: e.target.value }))}
                  placeholder="http://127.0.0.1:30001"
                />
              </div>

              <div className="sp-field">
                <label className="sp-label">配对 Token（wsnt_...）</label>
                <input
                  type="password"
                  className="sp-input sp-mono"
                  value={settings.pairingToken}
                  onChange={(e) => setSettings((s) => ({ ...s, pairingToken: e.target.value }))}
                  placeholder="粘贴星序「网页哨兵」生成的 Token"
                />
              </div>

              <button
                type="button"
                className="sp-btn accent full"
                disabled={testingConn}
                onClick={() => void handleSaveAndTest()}
              >
                {testingConn ? '连接并同步中…' : '保存设置并测试连接'}
              </button>

              {targets && (
                <div className="sp-pills">
                  <span className="sp-pill green">Agent: {targets.agents.length}</span>
                  <span className="sp-pill blue">会话: {targets.sessions.length}</span>
                  <span className="sp-pill violet">Bot: {targets.bots.length}</span>
                  <span className="sp-pill">IM: {targets.im_channels.filter((c) => c.ready).length} 在线</span>
                </div>
              )}

              <div className="sp-divider" />
              <div className="sp-row-between">
                <span className="sp-muted">
                  配置同步（不含连接配对与日志）：
                  {syncMeta?.revision ? `v${syncMeta.revision} · ${fmtTime(syncMeta.syncedAt)}` : '尚未同步'}
                </span>
              </div>
              <div className="sp-row">
                <button
                  type="button"
                  className="sp-btn"
                  disabled={syncingConfig || !settings.pairingToken.trim()}
                  onClick={() => void triggerConfigSync('auto')}
                >
                  {syncingConfig ? '同步中…' : '立即同步'}
                </button>
                <button
                  type="button"
                  className="sp-btn"
                  disabled={syncingConfig || !settings.pairingToken.trim()}
                  onClick={() => void triggerConfigSync('pull')}
                >
                  从星序拉取覆盖
                </button>
              </div>
            </div>

            <div className="sp-card">
              <h3 className="sp-section-title">免打扰时段 &amp; 全局脱敏</h3>
              <label className="sp-check">
                <input
                  type="checkbox"
                  checked={settings.quietHoursEnabled}
                  onChange={(e) => setSettings((s) => ({ ...s, quietHoursEnabled: e.target.checked }))}
                />
                <span>启用夜间免打扰（期间不推送通知）</span>
              </label>
              {settings.quietHoursEnabled && (
                <div className="sp-field-grid">
                  <div className="sp-field">
                    <label className="sp-label">免打扰开始</label>
                    <input
                      type="time"
                      className="sp-input sp-mono"
                      value={settings.quietStart}
                      onChange={(e) => setSettings((s) => ({ ...s, quietStart: e.target.value }))}
                    />
                  </div>
                  <div className="sp-field">
                    <label className="sp-label">免打扰结束</label>
                    <input
                      type="time"
                      className="sp-input sp-mono"
                      value={settings.quietEnd}
                      onChange={(e) => setSettings((s) => ({ ...s, quietEnd: e.target.value }))}
                    />
                  </div>
                </div>
              )}
              <label className="sp-check">
                <input
                  type="checkbox"
                  checked={settings.workdaysOnly}
                  onChange={(e) => setSettings((s) => ({ ...s, workdaysOnly: e.target.checked }))}
                />
                <span>仅工作日（周一至周五）巡检提醒</span>
              </label>

              <div className="sp-divider" />

              <div className="sp-field">
                <label className="sp-label">右键菜单默认投喂会话</label>
                <select
                  className="sp-select"
                  value={settings.defaultClipSessionKey}
                  onChange={(e) => setSettings((s) => ({ ...s, defaultClipSessionKey: e.target.value }))}
                >
                  <option value="">未指定（需先同步会话）</option>
                  {(targets?.sessions || []).map((s) => (
                    <option key={s.key} value={s.key}>
                      {s.title} ({s.agent_id})
                    </option>
                  ))}
                </select>
              </div>

              <div className="sp-field">
                <label className="sp-label">全局脱敏正则（每行一条）</label>
                <textarea
                  className="sp-textarea"
                  value={globalRedactText}
                  onChange={(e) => setGlobalRedactText(e.target.value)}
                />
              </div>

              <button type="button" className="sp-btn full" onClick={() => void handleSaveAndTest()}>
                保存偏好设置
              </button>
            </div>
          </>
        )}
      </main>

      {/* 26px Precision Telemetry Footer */}
      <footer className="sp-footer-bar">
        <span className="sp-footer-left">
          <span className={`sp-diode ${connected ? 'green' : 'amber'}`} />
          <span>{endpointHost}</span>
        </span>
        <span>ASTRORDER ET66</span>
      </footer>
    </div>
  )
}
