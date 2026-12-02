import { useEffect, useRef, useState } from 'react'
import { detectPaginationParam } from '../shared/api_replay'
import { ingestPriceSeries, requestAIClean, requestAIPlan, sendEventToAstrorder } from '../shared/client'
import {
  createEmptyScrapeField,
  createEmptyScrapeTask,
  formatRowsAsCSV,
  formatRowsAsJSON,
  formatRowsAsMarkdown,
  SCRAPE_PRESETS,
} from '../shared/scrape'
import {
  deleteScrapeTask,
  getLastScrapeResult,
  getScrapeCheckpoint,
  getScrapeProgress,
  getScrapeTasks,
  setLastScrapeResult,
  setScrapeCheckpoint,
  setScrapeProgress,
  upsertScrapeTask,
} from '../shared/storage'
import type {
  ApiReplayConfig,
  AstrorderTargets,
  DetailEnrichConfig,
  ExtensionSettings,
  PageSniffResult,
  PaginationMode,
  PickedElementResult,
  PickPurpose,
  RecordedApiCall,
  ScrapeCheckpoint,
  ScrapeDeliverFormat,
  ScrapeExtractType,
  ScrapeField,
  ScrapeProgress,
  ScrapeResult,
  ScrapeTask,
} from '../shared/types'
import {
  AlertIcon,
  ArrowLeftIcon,
  BoltIcon,
  BotIcon,
  CheckIcon,
  CopyIcon,
  CrosshairIcon,
  DownloadIcon,
  ListIcon,
  PauseIcon,
  PlayIcon,
  PlusIcon,
  RefreshIcon,
  SearchIcon,
  SendIcon,
  SparklesIcon,
  TrendIcon,
} from './icons'

interface ScrapePanelProps {
  settings: ExtensionSettings
  targets: AstrorderTargets | null
  defaultSessionKey: string
  defaultBot: string
  pickedElement: PickedElementResult | null
  onClearPicked: () => void
  onStartPicker: (opts: { listMode?: boolean; purpose: PickPurpose; rowSelector?: string }) => void
  onFlash: (kind: 'info' | 'ok' | 'err', text: string) => void
}

function downloadBlob(content: string, filename: string, mime: string) {
  const blob = new Blob([content], { type: mime })
  const url = URL.createObjectURL(blob)
  const a = document.createElement('a')
  a.href = url
  a.download = filename
  a.click()
  URL.revokeObjectURL(url)
}

async function queryActiveHttpTab(): Promise<chrome.tabs.Tab | null> {
  const cur = await chrome.tabs.query({ active: true, currentWindow: true })
  const tab = cur[0] || (await chrome.tabs.query({ active: true, lastFocusedWindow: true }))[0]
  if (!tab?.id || !tab.url || !/^https?:\/\//i.test(tab.url)) return null
  return tab
}

async function ensureContentOnTab(tabId: number): Promise<void> {
  try {
    const ping = (await chrome.tabs.sendMessage(tabId, { type: 'SENTINEL_PING' }, { frameId: 0 })) as
      | { ok?: boolean; version?: number }
      | undefined
    if (ping?.ok && (ping.version || 0) >= 3) return
  } catch {
    // Content script not loaded or outdated
  }
  await chrome.scripting.executeScript({
    target: { tabId, allFrames: true },
    files: ['content/content.js'],
  })
}

export function ScrapePanel({
  settings,
  targets,
  defaultSessionKey,
  defaultBot,
  pickedElement,
  onClearPicked,
  onStartPicker,
  onFlash,
}: ScrapePanelProps) {
  const [tasks, setTasks] = useState<ScrapeTask[]>([])
  const [editing, setEditing] = useState<ScrapeTask | null>(null)
  const [progress, setProgress] = useState<ScrapeProgress | null>(null)
  const [lastResult, setLastResult] = useState<ScrapeResult | null>(null)
  const [checkpoint, setCheckpoint] = useState<ScrapeCheckpoint | null>(null)
  const [delivering, setDelivering] = useState(false)

  // AI Copilot & Sniffer state
  const [aiGoal, setAiGoal] = useState('')
  const [aiBusy, setAiBusy] = useState(false)
  const [botDispatching, setBotDispatching] = useState(false)
  const [sniffResult, setSniffResult] = useState<PageSniffResult | null>(null)
  const [recordedApis, setRecordedApis] = useState<RecordedApiCall[]>([])
  const [cleaning, setCleaning] = useState(false)
  const [trackingSeries, setTrackingSeries] = useState(false)
  const [inspectFeedback, setInspectFeedback] = useState<{
    key: string
    ok: boolean
    matchedCount: number
    rowCount: number
    samples: string[]
    error?: string
  } | null>(null)

  type InspectParams = {
    key: string
    mode: 'rows' | 'column' | 'single'
    rowSelector?: string
    selector: string
    label?: string
    extractType?: ScrapeExtractType
  }
  const inspectSeqRef = useRef(0)
  const focusedInspectRef = useRef<InspectParams | null>(null)
  const hoverKeyRef = useRef<string | null>(null)

  const clearInspectOnPage = async () => {
    inspectSeqRef.current += 1
    setInspectFeedback(null)
    const tab = await queryActiveHttpTab()
    if (!tab?.id) return
    void chrome.tabs.sendMessage(tab.id, { type: 'SENTINEL_INSPECT_SELECTOR', clear: true }).catch(() => {})
  }

  const triggerInspectOnPage = async (params: InspectParams, source: 'hover' | 'focus' = 'focus') => {
    if (source === 'hover') {
      hoverKeyRef.current = params.key
    } else {
      focusedInspectRef.current = params
    }
    const seq = ++inspectSeqRef.current
    const tab = await queryActiveHttpTab()
    if (!tab?.id) {
      if (seq === inspectSeqRef.current) {
        setInspectFeedback({
          key: params.key,
          ok: false,
          matchedCount: 0,
          rowCount: 0,
          samples: [],
          error: '请先切到左侧普通网页（http/https）',
        })
      }
      return
    }
    const sendInspect = async () =>
      (await chrome.tabs.sendMessage(tab.id!, {
        type: 'SENTINEL_INSPECT_SELECTOR',
        mode: params.mode,
        rowSelector: params.rowSelector || '',
        selector: params.selector,
        label: params.label || '',
        extractType: params.extractType || 'text',
        scrollIntoView: source === 'focus',
      })) as
        | { ok?: boolean; matchedCount?: number; rowCount?: number; samples?: string[]; error?: string }
        | undefined

    try {
      await ensureContentOnTab(tab.id)
      let res = await sendInspect()
      if (!res) {
        await chrome.scripting.executeScript({
          target: { tabId: tab.id, allFrames: true },
          files: ['content/content.js'],
        })
        res = await sendInspect()
      }
      if (seq !== inspectSeqRef.current) return
      if (res) {
        setInspectFeedback({
          key: params.key,
          ok: Boolean(res.ok),
          matchedCount: res.matchedCount || 0,
          rowCount: res.rowCount || 0,
          samples: res.samples || [],
          error: res.error,
        })
      } else {
        setInspectFeedback({
          key: params.key,
          ok: false,
          matchedCount: 0,
          rowCount: 0,
          samples: [],
          error: '未收到页面响应，请刷新左侧网页后重试',
        })
      }
    } catch {
      if (seq === inspectSeqRef.current) {
        setInspectFeedback({
          key: params.key,
          ok: false,
          matchedCount: 0,
          rowCount: 0,
          samples: [],
          error: '无法注入页面脚本，请刷新左侧网页后重试',
        })
      }
    }
  }

  const handleInspectLeave = (key: string) => {
    if (hoverKeyRef.current === key) {
      hoverKeyRef.current = null
    }
    if (focusedInspectRef.current) {
      void triggerInspectOnPage(focusedInspectRef.current, 'focus')
    } else {
      void clearInspectOnPage()
    }
  }

  const handleInspectBlur = (key: string) => {
    if (focusedInspectRef.current?.key === key) {
      focusedInspectRef.current = null
    }
    if (!hoverKeyRef.current) {
      void clearInspectOnPage()
    }
  }

  useEffect(() => {
    return () => {
      void clearInspectOnPage()
    }
  }, [])

  const renderInspectBadge = (key: string) => {
    if (!inspectFeedback || inspectFeedback.key !== key) return null
    if (!inspectFeedback.ok || inspectFeedback.error) {
      return (
        <div className="sp-inspect-hint is-err">
          ⚠ 选择器无效：{inspectFeedback.error || '请检查语法'}
        </div>
      )
    }
    if (inspectFeedback.matchedCount === 0) {
      return (
        <div className="sp-inspect-hint is-err">
          ⚠ 当前页命中 0 项（页面已同步检查，请重新点选或调整选择器）
        </div>
      )
    }
    const ratio =
      inspectFeedback.rowCount > 0 && inspectFeedback.rowCount !== inspectFeedback.matchedCount
        ? `${inspectFeedback.matchedCount}/${inspectFeedback.rowCount}`
        : `${inspectFeedback.matchedCount}`
    const sample = inspectFeedback.samples[0] ? ` · 示例：${inspectFeedback.samples[0]}` : ''
    return (
      <div className="sp-inspect-hint is-ok">
        ✓ 页面已高亮命中 {ratio} 项{sample}
      </div>
    )
  }

  const preferredAgentDefaults = (): Pick<ScrapeTask, 'agentMode' | 'sessionKey' | 'bot'> => {
    if (defaultBot) {
      return { agentMode: 'bot', sessionKey: defaultSessionKey, bot: defaultBot }
    }
    return { agentMode: 'existing', sessionKey: defaultSessionKey, bot: '' }
  }

  useEffect(() => {
    void (async () => {
      const [t, p, r, cp] = await Promise.all([
        getScrapeTasks(),
        getScrapeProgress(),
        getLastScrapeResult(),
        getScrapeCheckpoint(),
      ])
      setTasks(t)
      setProgress(p)
      setLastResult(r)
      setCheckpoint(cp)
    })()

    const onChange = (changes: Record<string, chrome.storage.StorageChange>, area: string) => {
      if (area !== 'local') return
      if (changes.ws_scrape_tasks_v1) {
        setTasks((changes.ws_scrape_tasks_v1.newValue as ScrapeTask[]) || [])
      }
      if (changes.ws_scrape_progress_v1) {
        setProgress((changes.ws_scrape_progress_v1.newValue as ScrapeProgress) || null)
      }
      if (changes.ws_scrape_last_result_v1) {
        void getLastScrapeResult().then(setLastResult)
      }
      if (changes.ws_scrape_checkpoint_meta_v1) {
        void getScrapeCheckpoint().then(setCheckpoint)
      }
    }
    chrome.storage.onChanged.addListener(onChange)
    return () => chrome.storage.onChanged.removeListener(onChange)
  }, [])

  // Handle pick results targeted at ScrapePanel
  useEffect(() => {
    if (!pickedElement) return
    const purpose = pickedElement.purpose
    if (
      purpose !== 'scrape_row' &&
      purpose !== 'scrape_field' &&
      purpose !== 'scrape_next' &&
      purpose !== 'scrape_detail_field' &&
      purpose !== 'scrape_detail_click'
    ) {
      return
    }

    setEditing((prev) => {
      const base =
        prev ||
        createEmptyScrapeTask({
          name: `${pickedElement.pageTitle.slice(0, 18)} 采集`,
          urlPattern: pickedElement.pageUrl.split('#')[0],
          ...preferredAgentDefaults(),
        })

      if (purpose === 'scrape_row') {
        const autoFields =
          base.fields.length === 0 && pickedElement.detectedFields && pickedElement.detectedFields.length > 0
            ? pickedElement.detectedFields.map((f) => createEmptyScrapeField(f))
            : base.fields
        return {
          ...base,
          mode: 'list',
          urlPattern: base.urlPattern || pickedElement.pageUrl.split('#')[0],
          itemSelector: pickedElement.itemSelector || pickedElement.selector,
          fields: autoFields,
        }
      }

      if (purpose === 'scrape_field') {
        const nextIdx = base.fields.length + 1
        const rawName = pickedElement.suggestedName || `字段${nextIdx}`
        const uniqueName = base.fields.some((f) => f.name === rawName)
          ? `${rawName}${nextIdx}`
          : rawName
        const newField = createEmptyScrapeField({
          name: uniqueName,
          selector:
            base.mode === 'list'
              ? pickedElement.relativeSelector ?? pickedElement.selector
              : pickedElement.selector,
          extractType: pickedElement.suggestedExtractType || 'text',
        })
        return {
          ...base,
          urlPattern: base.urlPattern || pickedElement.pageUrl.split('#')[0],
          fields: [...base.fields, newField],
        }
      }

      if (purpose === 'scrape_next') {
        return {
          ...base,
          paginationMode: 'click_next',
          nextPageSelector: pickedElement.selector,
        }
      }

      if (purpose === 'scrape_detail_field') {
        const defaultLink =
          base.fields.find((f) => f.extractType === 'href')?.name ||
          base.fields.find((f) => /链接|url|href/i.test(f.name))?.name ||
          ''
        const prevDetail: DetailEnrichConfig = base.detailEnrich || {
          enabled: true,
          linkColumn: defaultLink,
          mode: defaultLink ? 'tab' : 'click_row',
          autoExtractBody: true,
          maxDetails: 20,
          delayMs: 650,
          fields: [],
        }
        const nextIdx = (prevDetail.fields?.length || 0) + 1
        const rawName = pickedElement.suggestedName || `详情字段${nextIdx}`
        const uniqueName = prevDetail.fields.some((f) => f.name === rawName)
          ? `${rawName}${nextIdx}`
          : rawName
        const newDetailField = createEmptyScrapeField({
          name: uniqueName,
          selector: pickedElement.selector,
          extractType: pickedElement.suggestedExtractType || 'text',
        })
        return {
          ...base,
          detailEnrich: {
            ...prevDetail,
            enabled: true,
            fields: [...prevDetail.fields, newDetailField],
          },
        }
      }

      if (purpose === 'scrape_detail_click') {
        const prevDetail: DetailEnrichConfig = base.detailEnrich || {
          enabled: true,
          linkColumn: '',
          mode: 'click_row',
          autoExtractBody: true,
          maxDetails: 20,
          delayMs: 700,
          fields: [],
        }
        return {
          ...base,
          detailEnrich: {
            ...prevDetail,
            enabled: true,
            mode: 'click_row',
            clickTargetSelector: pickedElement.relativeSelector ?? pickedElement.selector,
          },
        }
      }

      return base
    })
    onClearPicked()
  }, [pickedElement, defaultSessionKey, defaultBot, onClearPicked])

  const runPageSniff = async (): Promise<{ tab: chrome.tabs.Tab; sniff: PageSniffResult } | null> => {
    const tab = await queryActiveHttpTab()
    if (!tab?.id) {
      onFlash('err', '请先切到需要分析的普通网页（http/https）')
      return null
    }
    await ensureContentOnTab(tab.id)
    const resp = (await chrome.tabs.sendMessage(tab.id, { type: 'SENTINEL_SNIFF_PAGE' })) as {
      ok?: boolean
      sniff?: PageSniffResult
      error?: string
    } | undefined
    if (!resp?.ok || !resp.sniff) {
      onFlash('err', resp?.error || '嗅探当前页面失败，请刷新网页后重试')
      return null
    }
    setSniffResult(resp.sniff)
    setRecordedApis(resp.sniff.recordedApis || [])
    return { tab, sniff: resp.sniff }
  }

  const handleOneClickSniff = async () => {
    setAiBusy(true)
    try {
      const res = await runPageSniff()
      if (!res) return
      const { sniff } = res
      onFlash(
        'ok',
        `嗅探完成：发现 ${sniff.candidates.length} 个数据区、${sniff.nextPageCandidates.length} 个翻页按钮、${sniff.recordedApis.length} 个 JSON 接口`,
      )
    } catch (err) {
      onFlash('err', `嗅探失败：${err instanceof Error ? err.message : String(err)}`)
    } finally {
      setAiBusy(false)
    }
  }

  const handleAIPlanScrape = async () => {
    const goal = aiGoal.trim() || '抓取当前页面所有商品或表格列表数据，含标题、价格、链接并自动翻页'
    setAiBusy(true)
    try {
      const res = await runPageSniff()
      if (!res) return
      const { tab, sniff } = res
      const plan = await requestAIPlan(settings, { goal, mode: 'scrape', sniff })
      const planDetail = plan.detail_enrich
      const detailEnrich: DetailEnrichConfig | undefined = planDetail?.enabled
        ? {
            enabled: true,
            mode: planDetail.mode || (planDetail.link_column ? 'tab' : 'click_row'),
            linkColumn: planDetail.link_column || '',
            clickTargetSelector: planDetail.click_target_selector || '',
            autoExtractBody: planDetail.auto_extract_body !== false,
            maxDetails: planDetail.max_details || 20,
            delayMs: planDetail.delay_ms || 650,
            fields: (planDetail.fields || []).map((df) =>
              createEmptyScrapeField({
                name: df.name,
                selector: df.selector,
                extractType: df.extract_type || 'text',
              }),
            ),
          }
        : undefined
      const task = createEmptyScrapeTask({
        name: plan.task_name || plan.name || `${sniff.pageTitle.slice(0, 16)} 采集`,
        urlPattern: sniff.pageUrl.split('#')[0],
        mode: plan.mode === 'single' ? 'single' : 'list',
        itemSelector: plan.item_selector,
        fields: (plan.fields || []).map((f) =>
          createEmptyScrapeField({
            name: f.name,
            selector: f.selector,
            extractType: f.extract_type || 'text',
          }),
        ),
        paginationMode: plan.pagination_mode || 'click_next',
        nextPageSelector: plan.next_page_selector || '',
        maxPages: plan.max_pages || 5,
        preScrollPage: plan.pre_scroll_page ?? sniff.candidates[0]?.kind === 'ecommerce_grid',
        deliverFormat: plan.deliver_format || 'markdown',
        detailEnrich,
        ...preferredAgentDefaults(),
      })
      if (plan.prompt_template?.trim()) {
        task.promptTemplate = plan.prompt_template
      }
      setEditing(task)
      if (tab.id !== undefined && task.itemSelector) {
        void chrome.tabs
          .sendMessage(tab.id, {
            type: 'SENTINEL_PREVIEW_HIGHLIGHT',
            itemSelector: task.itemSelector,
            nextSelector: task.nextPageSelector,
            message: `✨ AI 已配好「${task.name}」并高亮预览，确认无误直接点开始采集！`,
          })
          .catch(() => {})
      }
      onFlash('ok', `${plan.used_llm ? '✨ AI 副驾驶' : '⚡ 智能嗅探'}已配好：${plan.explanation}`)
    } catch (err) {
      onFlash('err', `AI 配置失败：${err instanceof Error ? err.message : String(err)}`)
    } finally {
      setAiBusy(false)
    }
  }

  const handleDispatchGoalToBot = async () => {
    const goal = aiGoal.trim() || '嗅探并采集当前网页的列表及详情数据，整理为结构化 Markdown 表格与 CSV 文件'
    const targetBot = defaultBot || 'web-sentinel'
    setBotDispatching(true)
    try {
      const res = await runPageSniff()
      if (!res) return
      const { tab, sniff } = res
      const candLines = sniff.candidates
        .slice(0, 3)
        .map((c, i) => `  ${i + 1}. ${c.label}（selector: \`${c.itemSelector}\`，命中 ${c.matchedCount} 条，含链接=${c.hasRealLinks ? '是' : '否'}，字段：${c.fields.map((f) => f.name).join('、')}）`)
        .join('\n')
      const prompt = [
        `请协助我通过「网页哨兵」远程完成以下网页采集与整理任务：`,
        `- **用户目标**：${goal}`,
        `- **当前页面**：${sniff.pageTitle} (${sniff.pageUrl})`,
        `- **浏览器 Tab ID**：${tab.id}`,
        candLines ? `- **页面嗅探候选区**：\n${candLines}` : '- **页面嗅探候选区**：尚未命中明显列表，请先调用 `sniff_tab` 查看详情',
        ``,
        `请直接调用 \`astrorder-agent ext call web-sentinel remote_scrape\`（优先传 \`tab_id: ${tab.id}\` 与我的目标）执行采集；如需抓详情请在 goal 中保留「详情/下钻」关键词；完成后整理为清晰 Markdown 表格并把完整数据文件保存到当前工作区。`,
      ].join('\n')
      const resp = await sendEventToAstrorder(settings, {
        rule_name: `哨兵专才派单 · ${sniff.pageTitle.slice(0, 20)}`,
        source: 'bot_dispatch',
        page_url: sniff.pageUrl,
        page_title: sniff.pageTitle,
        raw_text: goal,
        timestamp: new Date().toISOString(),
        actions: {
          agent: {
            enabled: true,
            mode: 'bot',
            bot: targetBot,
            session_title: `[哨兵采集] ${goal.slice(0, 24)}`,
            prompt_template: prompt,
          },
        },
      })
      const agentAct = resp.event?.actions?.find((a) => a.kind === 'agent')
      if (agentAct && agentAct.status === 'error') {
        onFlash('err', `派单失败：${agentAct.error || '未知错误'}`)
      } else {
        onFlash('ok', `🤖 已派单给「网页哨兵专才」Bot（任务会话已创建，可在星序 Bot 工作室查看记录）`)
      }
    } catch (err) {
      onFlash('err', `派单给哨兵 Bot 失败：${err instanceof Error ? err.message : String(err)}`)
    } finally {
      setBotDispatching(false)
    }
  }

  const applySniffCandidate = async (idx: number) => {
    if (!sniffResult) return
    const cand = sniffResult.candidates[idx]
    if (!cand) return
    const nextCand = sniffResult.nextPageCandidates[0]
    const task = createEmptyScrapeTask({
      name: `${sniffResult.pageTitle.slice(0, 16)} · ${cand.kind === 'ecommerce_grid' ? '商品采集' : '列表采集'}`,
      urlPattern: sniffResult.pageUrl.split('#')[0],
      mode: 'list',
      itemSelector: cand.itemSelector,
      fields: cand.fields.map((f) =>
        createEmptyScrapeField({ name: f.name, selector: f.selector, extractType: f.extractType }),
      ),
      paginationMode: nextCand ? 'click_next' : 'scroll_load',
      nextPageSelector: nextCand?.selector || '',
      preScrollPage: cand.kind === 'ecommerce_grid',
      ...preferredAgentDefaults(),
    })
    setEditing(task)
    const tab = await queryActiveHttpTab()
    if (tab?.id) {
      void chrome.tabs
        .sendMessage(tab.id, {
          type: 'SENTINEL_PREVIEW_HIGHLIGHT',
          itemSelector: task.itemSelector,
          nextSelector: task.nextPageSelector,
        })
        .catch(() => {})
    }
  }

  const refreshRecordedApis = async () => {
    const tab = await queryActiveHttpTab()
    if (!tab?.id) {
      onFlash('err', '请先切到目标网页')
      return
    }
    try {
      await ensureContentOnTab(tab.id)
      const resp = (await chrome.tabs.sendMessage(tab.id, { type: 'SENTINEL_GET_RECORDED_APIS' })) as {
        ok?: boolean
        apis?: RecordedApiCall[]
      } | undefined
      const list = resp?.apis || []
      setRecordedApis(list)
      onFlash(
        list.length > 0 ? 'ok' : 'info',
        list.length > 0
          ? `已捕获 ${list.length} 个列表 JSON 接口，点击任一接口即可 100× 直采`
          : '暂未录到列表 JSON 接口：请在左侧网页点击一次「下一页」或刷新列表后再点此刷新',
      )
    } catch {
      onFlash('err', '读取页面录制接口失败')
    }
  }

  const applyRecordedApi = (api: RecordedApiCall) => {
    const bestArr = api.arrayPaths[0]
    const detected = detectPaginationParam(api.url, api.method, api.requestBody)
    const fieldMap = (bestArr?.sampleKeys || []).slice(0, 12).map((k) => ({ name: k, jsonPath: k }))
    const apiReplay: ApiReplayConfig = {
      enabled: true,
      urlTemplate: api.url,
      method: api.method === 'POST' ? 'POST' : 'GET',
      headers: api.requestHeaders || {},
      bodyTemplate: api.requestBody || '',
      pageParamLocation: detected?.location || 'query',
      pageParamName: detected?.name || 'page',
      startPage: detected ? (detected.currentValue <= 1 ? detected.currentValue : 1) : 1,
      pageStep: detected?.step || 1,
      arrayPath: bestArr?.path || '$',
      fieldMap,
    }
    setEditing((prev) => {
      const base =
        prev ||
        createEmptyScrapeTask({
          name: `API 直采 · ${bestArr?.path || '列表'}`,
          ...preferredAgentDefaults(),
        })
      return {
        ...base,
        mode: 'list',
        paginationMode: 'api_replay',
        waitMs: 300,
        maxPages: Math.max(base.maxPages, 20),
        apiReplay,
      }
    })
    onFlash('ok', `已绑定接口（数组路径：${apiReplay.arrayPath}，翻页参数：${apiReplay.pageParamName}）`)
  }

  const startFromPreset = async (presetId: string) => {
    const preset = SCRAPE_PRESETS.find((p) => p.id === presetId)
    if (!preset) return
    const tab = await queryActiveHttpTab()
    const url = tab?.url || ''
    const title = tab?.title || ''
    const built = preset.build(url, title, defaultSessionKey)
    if (defaultBot && !defaultSessionKey) {
      built.agentMode = 'bot'
      built.bot = defaultBot
    }
    setEditing(built)
  }

  const startNewTask = async (mode: 'list' | 'single') => {
    const tab = await queryActiveHttpTab()
    const url = tab?.url || ''
    const title = tab?.title ? `${tab.title.slice(0, 18)} 采集` : '网页结构化采集'
    setEditing(
      createEmptyScrapeTask({
        name: title,
        urlPattern: url.split('#')[0],
        mode,
        paginationMode: mode === 'list' ? 'click_next' : 'none',
        ...preferredAgentDefaults(),
      }),
    )
  }

  const handleSaveTask = async (task: ScrapeTask): Promise<ScrapeTask> => {
    const cleaned: ScrapeTask = {
      ...task,
      name: task.name.trim() || '未命名采集任务',
      fields: task.fields.filter((f) => f.name.trim()),
    }
    const next = await upsertScrapeTask(cleaned)
    setTasks(next)
    onFlash('ok', `已保存采集方案「${cleaned.name}」`)
    return cleaned
  }

  const handleRunScrape = async (task: ScrapeTask, autoDeliver: boolean) => {
    if (task.paginationMode === 'api_replay') {
      if (!task.apiReplay?.urlTemplate?.trim()) {
        onFlash('err', '请先选择已录制的 JSON 接口或填写接口 URL')
        return
      }
    } else if (task.mode === 'list' && !task.itemSelector.trim()) {
      onFlash('err', '请先用「AI 一句话配好」或点击「📋 圈选行或商品卡」锁定目标')
      return
    }
    if (task.mode === 'single' && task.fields.length === 0) {
      onFlash('err', '请至少点选一个要捕获的页面字段')
      return
    }
    if (task.paginationMode === 'click_next' && !task.nextPageSelector.trim()) {
      onFlash('err', '已启用点击翻页，请先点选「下一页」按钮，或切换为「不翻页 / 滚动加载」')
      return
    }
    const saved = await handleSaveTask(task)
    setEditing(saved)
    await chrome.runtime.sendMessage({
      type: 'SENTINEL_START_SCRAPE',
      task: saved,
      autoDeliver,
    })
    onFlash('info', autoDeliver ? '已启动自动采集，完成后自动投递给 Agent…' : '已启动自动采集…')
  }

  const handleResumeCheckpoint = async (autoDeliver: boolean) => {
    const resp = (await chrome.runtime.sendMessage({
      type: 'SENTINEL_RESUME_SCRAPE',
      autoDeliver,
    })) as { ok?: boolean; error?: string } | undefined
    if (resp?.ok) {
      onFlash('ok', '已从断点恢复继续采集…')
    } else {
      onFlash('err', resp?.error || '断点续采失败')
    }
  }

  const handleStopScrape = async () => {
    await chrome.runtime.sendMessage({ type: 'SENTINEL_STOP_SCRAPE' })
    onFlash('info', '正在暂停采集并保存断点（已抓数据安全保留）…')
  }

  const handleDeliverLastResult = async () => {
    if (!lastResult || lastResult.rows.length === 0) {
      onFlash('err', '暂无采集结果可投递')
      return
    }
    const targetTask =
      editing ||
      tasks.find((t) => t.id === lastResult.taskId) ||
      createEmptyScrapeTask({
        name: lastResult.taskName,
        ...preferredAgentDefaults(),
      })
    setDelivering(true)
    try {
      const resp = (await chrome.runtime.sendMessage({
        type: 'SENTINEL_DELIVER_SCRAPE',
        task: targetTask,
        result: lastResult,
      })) as { ok: boolean; detail: string }
      if (resp?.ok) {
        onFlash('ok', `投递成功：${resp.detail}`)
      } else {
        onFlash('err', `投递失败：${resp?.detail || '未知错误'}`)
      }
    } finally {
      setDelivering(false)
    }
  }

  const handleAICleanDataset = async () => {
    if (!lastResult || lastResult.rows.length === 0) return
    setCleaning(true)
    try {
      const res = await requestAIClean(settings, {
        columns: lastResult.columns,
        rows: lastResult.rows,
      })
      const mergedCols = Array.from(new Set([...lastResult.columns, ...(res.added_columns || [])]))
      const updated: ScrapeResult = {
        ...lastResult,
        columns: mergedCols,
        rows: res.rows,
      }
      await setLastScrapeResult(updated)
      setLastResult(updated)
      onFlash('ok', `✨ ${res.summary || `AI 已自动拆分 ${res.added_columns?.length || 0} 列规范字段`}`)
    } catch (err) {
      onFlash('err', `AI 清洗拆列失败：${err instanceof Error ? err.message : String(err)}`)
    } finally {
      setCleaning(false)
    }
  }

  const handleTrackPriceSeries = async () => {
    if (!lastResult || lastResult.rows.length === 0) return
    setTrackingSeries(true)
    try {
      const res = await ingestPriceSeries(settings, {
        sourceRule: lastResult.taskName,
        pageUrl: lastResult.pageUrl,
        rows: lastResult.rows.slice(0, 300),
      })
      const alertTip =
        res.alerts && res.alerts.length > 0
          ? `，其中触发 ${res.alerts.length} 条史低/降价提醒！`
          : '（可在星序「网页哨兵 → 价格与趋势」查看走势图）'
      onFlash('ok', `📈 已录入 ${res.ingested} 项价格/指标趋势${alertTip}`)
    } catch (err) {
      onFlash('err', `趋势追踪录入失败：${err instanceof Error ? err.message : String(err)}`)
    } finally {
      setTrackingSeries(false)
    }
  }

  const handleClearLastResult = async () => {
    await setLastScrapeResult(null)
    setLastResult(null)
    if (progress && progress.status !== 'running') {
      await setScrapeProgress(null)
      setProgress(null)
    }
    onFlash('info', '已删除最近采集数据')
  }

  const handleDeleteRow = async (rowIndex: number) => {
    if (!lastResult) return
    const nextRows = lastResult.rows.filter((_, idx) => idx !== rowIndex)
    if (nextRows.length === 0) {
      await handleClearLastResult()
      return
    }
    const updated: ScrapeResult = { ...lastResult, rows: nextRows }
    await setLastScrapeResult(updated)
    setLastResult(updated)
  }

  const isRunning = progress?.status === 'running'

  const updateField = (idx: number, patch: Partial<ScrapeField>) => {
    if (!editing) return
    setEditing({
      ...editing,
      fields: editing.fields.map((f, i) => (i === idx ? { ...f, ...patch } : f)),
    })
  }

  const removeField = (idx: number) => {
    if (!editing) return
    setEditing({
      ...editing,
      fields: editing.fields.filter((_, i) => i !== idx),
    })
  }

  const updateApiReplay = (patch: Partial<ApiReplayConfig>) => {
    if (!editing) return
    const cur: ApiReplayConfig = editing.apiReplay || {
      enabled: true,
      urlTemplate: '',
      method: 'GET',
      pageParamLocation: 'query',
      pageParamName: 'page',
      startPage: 1,
      pageStep: 1,
      arrayPath: '$',
      fieldMap: [],
    }
    setEditing({ ...editing, apiReplay: { ...cur, ...patch } })
  }

  const updateDetailEnrich = (patch: Partial<DetailEnrichConfig>) => {
    if (!editing) return
    const defaultLink =
      editing.fields.find((f) => f.extractType === 'href')?.name ||
      editing.fields.find((f) => /链接|url|href/i.test(f.name))?.name ||
      ''
    const cur: DetailEnrichConfig = editing.detailEnrich || {
      enabled: false,
      linkColumn: defaultLink,
      mode: defaultLink ? 'tab' : 'click_row',
      autoExtractBody: true,
      maxDetails: 20,
      delayMs: 650,
      fields: [],
    }
    setEditing({ ...editing, detailEnrich: { ...cur, ...patch } })
  }

  return (
    <div style={{ display: 'flex', flexDirection: 'column', gap: 10 }}>
      {/* Live Scrape Progress Banner */}
      {progress && (isRunning || progress.status === 'error' || progress.status === 'done' || progress.status === 'stopped') && (
        <div className={`sp-card ${isRunning ? 'sp-scrape-running' : ''}`}>
          <div className="sp-row-between">
            <strong className="sp-section-title">
              {isRunning ? (
                <>
                  <PlayIcon size={12} /> 正在自动采集…
                </>
              ) : progress.status === 'error' ? (
                <>
                  <AlertIcon size={12} /> 采集中断
                </>
              ) : (
                <>
                  <CheckIcon size={12} /> 采集状态
                </>
              )}
            </strong>
            {isRunning ? (
              <button type="button" className="sp-btn danger sm" onClick={() => void handleStopScrape()}>
                <PauseIcon size={11} /> 暂停并存断点
              </button>
            ) : (
              <button
                type="button"
                className="sp-btn ghost sm"
                onClick={async () => {
                  await setScrapeProgress(null)
                  setProgress(null)
                }}
              >
                关闭
              </button>
            )}
          </div>
          <div style={{ fontSize: 13 }}>{progress.message}</div>
          {isRunning && progress.maxPages > 0 && (
            <div className="sp-progress-bar">
              <div
                className="sp-progress-fill"
                style={{ width: `${Math.min(100, Math.round((progress.currentPage / progress.maxPages) * 100))}%` }}
              />
            </div>
          )}
        </div>
      )}

      {/* Checkpoint Resume Banner */}
      {checkpoint && !isRunning && (
        <div className="sp-card sp-checkpoint-banner">
          <div className="sp-row-between">
            <strong className="sp-section-title">
              <PauseIcon size={12} /> 未完成断点：{checkpoint.taskName}
            </strong>
            <span className="sp-pill orange">
              第 {checkpoint.currentPage} 页 · {checkpoint.rows.length} 条
            </span>
          </div>
          <div className="sp-row">
            <button
              type="button"
              className="sp-btn accent sm"
              onClick={() => void handleResumeCheckpoint(true)}
            >
              <PlayIcon size={10} /> 第 {checkpoint.currentPage + 1} 页续采并投递
            </button>
            <button
              type="button"
              className="sp-btn sm"
              onClick={() => void handleResumeCheckpoint(false)}
            >
              仅续采
            </button>
            <button
              type="button"
              className="sp-btn ghost sm"
              onClick={async () => {
                await setScrapeCheckpoint(null)
                setCheckpoint(null)
              }}
            >
              丢弃
            </button>
          </div>
        </div>
      )}

      {/* AI Copilot 1-Sentence Auto-Config Box */}
      {!editing && (
        <div className="sp-card sp-ai-card">
          <div className="sp-row-between">
            <strong className="sp-section-title">
              <SparklesIcon size={13} /> AI 副驾驶 · 一句话采集
            </strong>
            <span className="sp-pill violet">AUTONOMOUS</span>
          </div>
          <p className="sp-muted">
            「AI 极速填表」直连轻量模型秒级生成采集配置；「派给哨兵 Bot」会在星序 Bot 工作室创建可追溯的任务会话。
          </p>
          <textarea
            className="sp-textarea"
            style={{ minHeight: 58, fontFamily: 'inherit', fontSize: 13 }}
            value={aiGoal}
            onChange={(e) => setAiGoal(e.target.value)}
            onKeyDown={(e) => {
              if (e.key === 'Enter' && !e.shiftKey && !aiBusy && !botDispatching) {
                e.preventDefault()
                void handleAIPlanScrape()
              }
            }}
            placeholder="例如：抓取前 5 页工单列表与每条详情，提取单号、发起人与审批状态…"
          />
          <div className="sp-row">
            <button
              type="button"
              className="sp-btn accent sm"
              style={{ flex: 1 }}
              disabled={aiBusy || botDispatching}
              title="直连星序轻量辅助模型秒级填好下方采集表单（不创建 Bot 会话）"
              onClick={() => void handleAIPlanScrape()}
            >
              <CheckIcon size={11} /> {aiBusy ? '规划中…' : 'AI 极速填表'}
            </button>
            <button
              type="button"
              className="sp-btn violet sm"
              style={{ flex: 1 }}
              disabled={aiBusy || botDispatching}
              title="派生「网页哨兵专才」Bot 会话亲自远程采集整理，并在 Bot 工作室保留任务会话记录"
              onClick={() => void handleDispatchGoalToBot()}
            >
              <BotIcon size={12} /> {botDispatching ? '派单中…' : '派给哨兵 Bot'}
            </button>
            <button
              type="button"
              className="sp-btn sm"
              disabled={aiBusy || botDispatching}
              title="仅嗅探当前页面的表格、商品卡与 JSON 接口"
              onClick={() => void handleOneClickSniff()}
            >
              <SearchIcon size={12} /> 嗅探
            </button>
          </div>

          {sniffResult && (sniffResult.candidates.length > 0 || sniffResult.recordedApis.length > 0) && (
            <div className="sp-sniff-results">
              {sniffResult.candidates.map((cand, idx) => (
                <button
                  key={`${cand.itemSelector}-${idx}`}
                  type="button"
                  className="sp-sniff-item"
                  onClick={() => void applySniffCandidate(idx)}
                >
                  <div className="sp-row-between">
                    <strong>{cand.label}</strong>
                    <span className="sp-pill green">选用 →</span>
                  </div>
                  <div className="sp-rule-meta">
                    字段：{cand.fields.map((f) => f.name).join(' · ')}
                  </div>
                </button>
              ))}
              {sniffResult.recordedApis.slice(0, 2).map((api) => (
                <button
                  key={api.id}
                  type="button"
                  className="sp-sniff-item is-api"
                  onClick={() => applyRecordedApi(api)}
                >
                  <div className="sp-row-between">
                    <strong style={{ display: 'inline-flex', alignItems: 'center', gap: 4 }}>
                      <BoltIcon size={11} /> 已录到 JSON 接口（{api.arrayPaths[0]?.count || 0} 条/页）
                    </strong>
                    <span className="sp-pill violet">100× 直采 →</span>
                  </div>
                  <div className="sp-rule-meta">{api.method} {api.url}</div>
                </button>
              ))}
            </div>
          )}
        </div>
      )}

      {editing ? (
        <>
          <div className="sp-card">
            <div className="sp-row-between">
              <strong className="sp-section-title">配置采集方案</strong>
              <button type="button" className="sp-btn ghost sm" onClick={() => setEditing(null)}>
                <ArrowLeftIcon size={12} /> 返回列表
              </button>
            </div>

            <div className="sp-field">
              <label className="sp-label">采集任务名称</label>
              <input
                className="sp-input"
                value={editing.name}
                onChange={(e) => setEditing({ ...editing, name: e.target.value })}
                placeholder="例如：京东显卡价格采集 / OA 审批台账"
              />
            </div>

            <div className="sp-field">
              <label className="sp-label">采集类型</label>
              <select
                className="sp-select"
                value={editing.mode}
                onChange={(e) =>
                  setEditing({
                    ...editing,
                    mode: e.target.value as 'list' | 'single',
                    paginationMode: e.target.value === 'single' ? 'none' : editing.paginationMode,
                  })
                }
              >
                <option value="list">列表 / 表格多行采集（支持翻页 / API 直采）</option>
                <option value="single">单页多字段详情采集</option>
              </select>
            </div>

            {/* Step 1: Row / Card Selector (hidden when pure API replay) */}
            {editing.mode === 'list' && editing.paginationMode !== 'api_replay' && (
              <div
                className="sp-action-box"
                onMouseEnter={() => {
                  if (editing.itemSelector.trim()) {
                    void triggerInspectOnPage(
                      {
                        key: 'row',
                        mode: 'rows',
                        selector: editing.itemSelector,
                        label: '列表行',
                      },
                      'hover',
                    )
                  }
                }}
                onMouseLeave={() => handleInspectLeave('row')}
              >
                <div className="sp-row-between">
                  <strong style={{ fontSize: 13 }}>第 1 步：圈选一行 / 商品卡片</strong>
                  <button
                    type="button"
                    className="sp-btn sm"
                    onClick={() => onStartPicker({ listMode: true, purpose: 'scrape_row' })}
                  >
                    <ListIcon size={12} /> 圈选行或卡片
                  </button>
                </div>
                <input
                  className="sp-input"
                  value={editing.itemSelector}
                  onFocus={() =>
                    void triggerInspectOnPage(
                      {
                        key: 'row',
                        mode: 'rows',
                        selector: editing.itemSelector,
                        label: '列表行',
                      },
                      'focus',
                    )
                  }
                  onClick={() =>
                    void triggerInspectOnPage(
                      {
                        key: 'row',
                        mode: 'rows',
                        selector: editing.itemSelector,
                        label: '列表行',
                      },
                      'focus',
                    )
                  }
                  onChange={(e) => {
                    const nextVal = e.target.value
                    setEditing({ ...editing, itemSelector: nextVal })
                    void triggerInspectOnPage(
                      {
                        key: 'row',
                        mode: 'rows',
                        selector: nextVal,
                        label: '列表行',
                      },
                      'focus',
                    )
                  }}
                  onBlur={() => handleInspectBlur('row')}
                  placeholder="支持表格行与多列电商商品卡片，悬停或点击此框立即在页面高亮验证"
                />
                {renderInspectBadge('row')}
              </div>
            )}

            {/* Step 2: Fields Picker (hidden when pure API replay) */}
            {editing.paginationMode !== 'api_replay' && (
              <div className="sp-action-box">
                <div className="sp-row-between">
                  <strong style={{ fontSize: 13 }}>
                    第 {editing.mode === 'list' ? '2' : '1'} 步：选取捕获字段（{editing.fields.length}）
                  </strong>
                  <div className="sp-row">
                    <button
                      type="button"
                      className="sp-btn accent sm"
                      onClick={() =>
                        onStartPicker({
                          listMode: false,
                          purpose: 'scrape_field',
                          rowSelector: editing.mode === 'list' ? editing.itemSelector : '',
                        })
                      }
                    >
                      <CrosshairIcon size={12} /> 点选页面字段
                    </button>
                    <button
                      type="button"
                      className="sp-btn sm ghost"
                      onClick={() =>
                        setEditing({
                          ...editing,
                          fields: [...editing.fields, createEmptyScrapeField({ name: `字段${editing.fields.length + 1}` })],
                        })
                      }
                    >
                      <PlusIcon size={11} /> 手填
                    </button>
                  </div>
                </div>
                {editing.fields.length === 0 ? (
                  <p className="sp-muted">
                    {editing.mode === 'list'
                      ? '点击「🎯 点选页面字段」逐列点选（悬停可预览整列）；留空时将自动提取表格各列或整行文本。'
                      : '点击「🎯 点选页面字段」在页面上逐个点选标题、金额、状态、链接等元素。'}
                  </p>
                ) : (
                  editing.fields.map((f, idx) => {
                    const fieldKey = `field_${f.id}`
                    const fieldInspect = {
                      key: fieldKey,
                      mode: (editing.mode === 'list' ? 'column' : 'single') as 'column' | 'single',
                      rowSelector: editing.mode === 'list' ? editing.itemSelector : '',
                      selector: f.selector,
                      label: f.name || `字段${idx + 1}`,
                      extractType: f.extractType,
                    }
                    return (
                    <div
                      key={f.id}
                      className={`sp-scrape-field-row ${inspectFeedback?.key === fieldKey ? 'is-inspecting' : ''}`}
                      onMouseEnter={() => void triggerInspectOnPage(fieldInspect, 'hover')}
                      onMouseLeave={() => handleInspectLeave(fieldKey)}
                    >
                      <div className="sp-row" style={{ gap: 4 }}>
                        <input
                          className="sp-input"
                          style={{ width: '36%' }}
                          value={f.name}
                          onChange={(e) => updateField(idx, { name: e.target.value })}
                          placeholder="字段名"
                        />
                        <select
                          className="sp-select"
                          style={{ flex: 1 }}
                          value={f.extractType}
                          onChange={(e) => updateField(idx, { extractType: e.target.value as ScrapeExtractType })}
                        >
                          <option value="text">文本内容</option>
                          <option value="price">价格数字 (自动清洗 ¥/小数)</option>
                          <option value="href">商品/详情链接 (href)</option>
                          <option value="src">图片地址 (支持懒加载 src)</option>
                          <option value="attr">自定义属性</option>
                          <option value="html">HTML</option>
                        </select>
                        <button type="button" className="sp-btn danger sm" onClick={() => removeField(idx)}>
                          删
                        </button>
                      </div>
                      <input
                        className="sp-input"
                        value={f.selector}
                        onFocus={() => void triggerInspectOnPage(fieldInspect, 'focus')}
                        onClick={() => void triggerInspectOnPage(fieldInspect, 'focus')}
                        onChange={(e) => {
                          const nextVal = e.target.value
                          updateField(idx, { selector: nextVal })
                          void triggerInspectOnPage({ ...fieldInspect, selector: nextVal }, 'focus')
                        }}
                        onBlur={() => handleInspectBlur(fieldKey)}
                        placeholder={editing.mode === 'list' ? '行内相对选择器（悬停或点击即可在网页亮起验证）' : '元素 CSS 选择器（悬停或点击亮起预览）'}
                      />
                      {renderInspectBadge(fieldKey)}
                      {f.extractType === 'attr' && (
                        <input
                          className="sp-input"
                          value={f.attrName || ''}
                          onChange={(e) => updateField(idx, { attrName: e.target.value })}
                          placeholder="属性名，如 data-id"
                        />
                      )}
                    </div>
                  )})
                )}
              </div>
            )}

            {/* Step 3: Auto-Pagination, API Direct Replay & E-Commerce Lazy Load */}
            <div className="sp-action-box">
              <strong style={{ fontSize: 13 }}>
                翻页引擎 & 性能模式
              </strong>
              <select
                className="sp-select"
                value={editing.paginationMode}
                onChange={(e) => {
                  const nextMode = e.target.value as PaginationMode
                  setEditing({ ...editing, paginationMode: nextMode })
                  if (nextMode === 'api_replay') {
                    void refreshRecordedApis()
                  }
                }}
              >
                {editing.mode === 'list' && (
                  <>
                    <option value="click_next">点击「下一页」按钮自动翻页（通用推荐）</option>
                    <option value="api_replay">⚡ API 协议直采（零渲染，快 50~100 倍！）</option>
                    <option value="scroll_load">自动向下滚动加载（瀑布流/无限滚动）</option>
                  </>
                )}
                <option value="all_matching_tabs">批量采集当前窗口已打开的同类标签页（多商品对比）</option>
                <option value="none">不翻页（仅采集当前页）</option>
              </select>

              {/* API Protocol Replay Config */}
              {editing.paginationMode === 'api_replay' && (
                <div className="sp-api-replay-box">
                  <div className="sp-row-between">
                    <span className="sp-muted">在页面点一次翻页，即可录制并直接回放后台 JSON 接口</span>
                    <button type="button" className="sp-btn sm" onClick={() => void refreshRecordedApis()}>
                      <RefreshIcon size={12} /> 刷新接口列表
                    </button>
                  </div>
                  {recordedApis.length > 0 && (
                    <div className="sp-sniff-results">
                      {recordedApis.slice(0, 5).map((api) => (
                        <button
                          key={api.id}
                          type="button"
                          className="sp-sniff-item is-api"
                          onClick={() => applyRecordedApi(api)}
                        >
                          <div className="sp-row-between">
                            <strong>{api.method} · {api.arrayPaths[0]?.path || '$'} ({api.arrayPaths[0]?.count || 0} 条)</strong>
                            <span className="sp-pill blue">选用</span>
                          </div>
                          <div className="sp-rule-meta">{api.url}</div>
                        </button>
                      ))}
                    </div>
                  )}
                  <div className="sp-field">
                    <label className="sp-label">接口 URL 模板</label>
                    <input
                      className="sp-input"
                      value={editing.apiReplay?.urlTemplate || ''}
                      onChange={(e) => updateApiReplay({ urlTemplate: e.target.value })}
                      placeholder="https://example.com/api/list?page=1"
                    />
                  </div>
                  <div className="sp-field-grid">
                    <div className="sp-field">
                      <label className="sp-label">翻页参数名（支持嵌套如 pager.page）</label>
                      <input
                        className="sp-input"
                        value={editing.apiReplay?.pageParamName || 'page'}
                        onChange={(e) => updateApiReplay({ pageParamName: e.target.value })}
                      />
                    </div>
                    <div className="sp-field">
                      <label className="sp-label">数据数组路径 (arrayPath)</label>
                      <input
                        className="sp-input"
                        value={editing.apiReplay?.arrayPath || '$'}
                        onChange={(e) => updateApiReplay({ arrayPath: e.target.value })}
                      />
                    </div>
                  </div>
                  <div className="sp-field-grid">
                    <div className="sp-field">
                      <label className="sp-label">起始页码 / offset</label>
                      <input
                        type="number"
                        className="sp-input"
                        value={editing.apiReplay?.startPage ?? 1}
                        onChange={(e) => updateApiReplay({ startPage: Number(e.target.value) || 0 })}
                      />
                    </div>
                    <div className="sp-field">
                      <label className="sp-label">每页步长（页码填 1，offset 填每页条数）</label>
                      <input
                        type="number"
                        min={1}
                        className="sp-input"
                        value={editing.apiReplay?.pageStep ?? 1}
                        onChange={(e) => updateApiReplay({ pageStep: Math.max(1, Number(e.target.value) || 1) })}
                      />
                    </div>
                  </div>
                </div>
              )}

              {editing.paginationMode === 'all_matching_tabs' && (
                <div className="sp-field">
                  <label className="sp-label">匹配标签页 URL（留空则自动匹配当前域名全部标签页）</label>
                  <input
                    className="sp-input"
                    value={editing.urlPattern}
                    onChange={(e) => setEditing({ ...editing, urlPattern: e.target.value })}
                    placeholder="例如：https://item.jd.com/*"
                  />
                </div>
              )}

              {editing.paginationMode === 'click_next' && (
                <>
                  <div className="sp-row">
                    <input
                      className="sp-input"
                      style={{ flex: 1 }}
                      value={editing.nextPageSelector}
                      onMouseEnter={() => {
                        if (editing.nextPageSelector.trim()) {
                          void triggerInspectOnPage(
                            {
                              key: 'next',
                              mode: 'single',
                              selector: editing.nextPageSelector,
                              label: '下一页按钮',
                            },
                            'hover',
                          )
                        }
                      }}
                      onMouseLeave={() => handleInspectLeave('next')}
                      onFocus={() =>
                        void triggerInspectOnPage(
                          {
                            key: 'next',
                            mode: 'single',
                            selector: editing.nextPageSelector,
                            label: '下一页按钮',
                          },
                          'focus',
                        )
                      }
                      onClick={() =>
                        void triggerInspectOnPage(
                          {
                            key: 'next',
                            mode: 'single',
                            selector: editing.nextPageSelector,
                            label: '下一页按钮',
                          },
                          'focus',
                        )
                      }
                      onChange={(e) => {
                        const nextVal = e.target.value
                        setEditing({ ...editing, nextPageSelector: nextVal })
                        void triggerInspectOnPage(
                          {
                            key: 'next',
                            mode: 'single',
                            selector: nextVal,
                            label: '下一页按钮',
                          },
                          'focus',
                        )
                      }}
                      onBlur={() => handleInspectBlur('next')}
                      placeholder="点击右侧按钮在网页上点选「下一页」"
                    />
                    <button
                      type="button"
                      className="sp-btn accent sm"
                      onClick={() => onStartPicker({ listMode: false, purpose: 'scrape_next' })}
                    >
                      <CrosshairIcon size={12} /> 选下一页
                    </button>
                  </div>
                  {renderInspectBadge('next')}
                </>
              )}

              {editing.paginationMode !== 'none' && (
                <div className="sp-field-grid">
                  <div className="sp-field">
                    <label className="sp-label">
                      {editing.paginationMode === 'all_matching_tabs' ? '最多采集标签页' : '最多翻页数'}
                    </label>
                    <input
                      type="number"
                      min={1}
                      max={500}
                      className="sp-input"
                      value={editing.maxPages}
                      onChange={(e) => setEditing({ ...editing, maxPages: Math.max(1, Number(e.target.value) || 10) })}
                    />
                  </div>
                  <div className="sp-field">
                    <label className="sp-label">请求/翻页间隔 (ms)</label>
                    <input
                      type="number"
                      min={120}
                      max={15000}
                      className="sp-input"
                      value={editing.waitMs}
                      onChange={(e) => setEditing({ ...editing, waitMs: Math.max(120, Number(e.target.value) || 1000) })}
                    />
                  </div>
                </div>
              )}

              <div className="sp-row-between">
                <div className="sp-row">
                  <label className="sp-label">条数上限 (IndexedDB 支持万级)</label>
                  <input
                    type="number"
                    min={1}
                    max={50000}
                    className="sp-input"
                    style={{ width: 88 }}
                    value={editing.maxItems}
                    onChange={(e) => setEditing({ ...editing, maxItems: Math.max(1, Number(e.target.value) || 1000) })}
                  />
                </div>
                <label className="sp-check">
                  <input
                    type="checkbox"
                    checked={editing.dedupeByRow}
                    onChange={(e) => setEditing({ ...editing, dedupeByRow: e.target.checked })}
                  />
                  <span>跨页自动去重</span>
                </label>
              </div>

              {editing.paginationMode !== 'api_replay' && (
                <div className="sp-row">
                  <label className="sp-check">
                    <input
                      type="checkbox"
                      checked={Boolean(editing.preScrollPage)}
                      onChange={(e) => setEditing({ ...editing, preScrollPage: e.target.checked })}
                    />
                    <span>采集前慢速滚屏（加载电商底部商品与懒加载主图）</span>
                  </label>
                  <label className="sp-check">
                    <input
                      type="checkbox"
                      checked={editing.humanDelayJitter !== false}
                      onChange={(e) => setEditing({ ...editing, humanDelayJitter: e.target.checked })}
                    />
                    <span>随机延迟防频控（遇到安全验证自动存断点暂停）</span>
                  </label>
                </div>
              )}
            </div>

            {/* Step 3.5: Two-Stage Detail Page Drill-Down */}
            <details className="sp-action-box" open={Boolean(editing.detailEnrich?.enabled)}>
              <summary style={{ fontSize: 13, fontWeight: 700, cursor: 'pointer' }}>
                二级详情页自动钻取（列表 → 进详情页抓字段 / 正文，支持 OA 抽屉与电商）
              </summary>
              <label className="sp-check" style={{ marginTop: 6 }}>
                <input
                  type="checkbox"
                  checked={Boolean(editing.detailEnrich?.enabled)}
                  onChange={(e) => updateDetailEnrich({ enabled: e.target.checked })}
                />
                <span>启用二级详情页自动下钻（采集结果自动合并回同一行）</span>
              </label>
              {editing.detailEnrich?.enabled && (
                <>
                  <div className="sp-field">
                    <label className="sp-label">下钻引擎</label>
                    <select
                      className="sp-select"
                      value={editing.detailEnrich.mode}
                      onChange={(e) =>
                        updateDetailEnrich({ mode: e.target.value as 'fetch' | 'tab' | 'click_row' })
                      }
                    >
                      <option value="tab">静默后台标签页按链接下钻（电商/动态网页推荐）</option>
                      <option value="fetch">高速后台 Fetch 按链接下钻（免开页，速度最快）</option>
                      <option value="click_row">🖱️ 模拟点击列表行下钻（专为无 href 链接的 OA 抽屉/弹窗/JS 新页）</option>
                    </select>
                  </div>

                  {editing.detailEnrich.mode === 'click_row' ? (
                    <>
                      <div className="sp-field">
                        <label className="sp-label">行内点击触发位置（留空默认点行内标题/首链接）</label>
                        <div className="sp-row">
                          <input
                            className="sp-input"
                            style={{ flex: 1 }}
                            value={editing.detailEnrich.clickTargetSelector || ''}
                            onMouseEnter={() =>
                              void triggerInspectOnPage(
                                {
                                  key: 'detail_click',
                                  mode: 'column',
                                  rowSelector: editing.itemSelector,
                                  selector: editing.detailEnrich?.clickTargetSelector || '',
                                  label: '行内点击位置',
                                },
                                'hover',
                              )
                            }
                            onMouseLeave={() => handleInspectLeave('detail_click')}
                            onFocus={() =>
                              void triggerInspectOnPage(
                                {
                                  key: 'detail_click',
                                  mode: 'column',
                                  rowSelector: editing.itemSelector,
                                  selector: editing.detailEnrich?.clickTargetSelector || '',
                                  label: '行内点击位置',
                                },
                                'focus',
                              )
                            }
                            onClick={() =>
                              void triggerInspectOnPage(
                                {
                                  key: 'detail_click',
                                  mode: 'column',
                                  rowSelector: editing.itemSelector,
                                  selector: editing.detailEnrich?.clickTargetSelector || '',
                                  label: '行内点击位置',
                                },
                                'focus',
                              )
                            }
                            onChange={(e) => {
                              const nextVal = e.target.value
                              updateDetailEnrich({ clickTargetSelector: nextVal })
                              void triggerInspectOnPage(
                                {
                                  key: 'detail_click',
                                  mode: 'column',
                                  rowSelector: editing.itemSelector,
                                  selector: nextVal,
                                  label: '行内点击位置',
                                },
                                'focus',
                              )
                            }}
                            onBlur={() => handleInspectBlur('detail_click')}
                            placeholder="留空自动点行内可点击标题，悬停或点击即可高亮预览"
                          />
                          <button
                            type="button"
                            className="sp-btn accent sm"
                            onClick={() =>
                              onStartPicker({
                                listMode: false,
                                purpose: 'scrape_detail_click',
                                rowSelector: editing.itemSelector,
                              })
                            }
                          >
                            <CrosshairIcon size={12} /> 点选点击位
                          </button>
                        </div>
                        {renderInspectBadge('detail_click')}
                      </div>
                      <div className="sp-field">
                        <label className="sp-label">弹窗/抽屉关闭按钮选择器（留空自动识别关闭图标或按 Esc）</label>
                        <input
                          className="sp-input"
                          value={editing.detailEnrich.closeModalSelector || ''}
                          onChange={(e) => updateDetailEnrich({ closeModalSelector: e.target.value })}
                          placeholder="留空自动兼容 AntD / ElementUI 抽屉弹窗与返回上一页"
                        />
                      </div>
                    </>
                  ) : (
                    <div className="sp-field">
                      <label className="sp-label">链接来源列名（列表字段中类型为 href 的列）</label>
                      <input
                        className="sp-input"
                        value={editing.detailEnrich.linkColumn}
                        onChange={(e) => updateDetailEnrich({ linkColumn: e.target.value })}
                        placeholder="如：商品链接 / 详情链接"
                      />
                    </div>
                  )}

                  <label className="sp-check">
                    <input
                      type="checkbox"
                      checked={editing.detailEnrich.autoExtractBody !== false}
                      onChange={(e) => updateDetailEnrich({ autoExtractBody: e.target.checked })}
                    />
                    <span>✨ 免配选择器：自动提取详情页表单参数与核心正文（生成「详情正文」列）</span>
                  </label>

                  <div className="sp-field-grid">
                    <div className="sp-field">
                      <label className="sp-label">最多下钻详情条数</label>
                      <input
                        type="number"
                        min={1}
                        max={200}
                        className="sp-input"
                        value={editing.detailEnrich.maxDetails}
                        onChange={(e) => updateDetailEnrich({ maxDetails: Math.max(1, Number(e.target.value) || 20) })}
                      />
                    </div>
                    <div className="sp-field">
                      <label className="sp-label">每条详情间隔 (ms)</label>
                      <input
                        type="number"
                        min={150}
                        max={8000}
                        className="sp-input"
                        value={editing.detailEnrich.delayMs}
                        onChange={(e) => updateDetailEnrich({ delayMs: Math.max(150, Number(e.target.value) || 650) })}
                      />
                    </div>
                  </div>

                  <div className="sp-row-between">
                    <strong style={{ fontSize: 12.5 }}>
                      自定义详情页字段（{editing.detailEnrich.fields.length}，可选）
                    </strong>
                    <div className="sp-row">
                      <button
                        type="button"
                        className="sp-btn accent sm"
                        onClick={() =>
                          onStartPicker({
                            listMode: false,
                            purpose: 'scrape_detail_field',
                          })
                        }
                      >
                        <CrosshairIcon size={12} /> 去详情页点选字段
                      </button>
                      <button
                        type="button"
                        className="sp-btn sm ghost"
                        onClick={() =>
                          updateDetailEnrich({
                            fields: [
                              ...(editing.detailEnrich?.fields || []),
                              createEmptyScrapeField({ name: `详情参数${(editing.detailEnrich?.fields.length || 0) + 1}` }),
                            ],
                          })
                        }
                      >
                        + 手填
                      </button>
                    </div>
                  </div>
                  <p className="sp-muted">
                    先在浏览器里打开任意一条详情页（或点开 OA 抽屉），再点「🎯 去详情页点选字段」单击锁定即可零代码配好；不配字段也能靠上方自动正文提取！
                  </p>

                  {(editing.detailEnrich.fields || []).map((df, dIdx) => {
                    const dfKey = `detail_field_${df.id}`
                    const dfInspect = {
                      key: dfKey,
                      mode: 'single' as const,
                      selector: df.selector,
                      label: df.name || `详情字段${dIdx + 1}`,
                      extractType: df.extractType,
                    }
                    return (
                    <div
                      key={df.id}
                      className={`sp-scrape-field-row ${inspectFeedback?.key === dfKey ? 'is-inspecting' : ''}`}
                      onMouseEnter={() => {
                        if (df.selector.trim()) void triggerInspectOnPage(dfInspect, 'hover')
                      }}
                      onMouseLeave={() => handleInspectLeave(dfKey)}
                    >
                      <div className="sp-row" style={{ gap: 4 }}>
                        <input
                          className="sp-input"
                          style={{ width: '36%' }}
                          value={df.name}
                          onChange={(e) =>
                            updateDetailEnrich({
                              fields: editing.detailEnrich!.fields.map((x, i) =>
                                i === dIdx ? { ...x, name: e.target.value } : x,
                              ),
                            })
                          }
                          placeholder="详情字段名"
                        />
                        <select
                          className="sp-select"
                          style={{ flex: 1 }}
                          value={df.extractType}
                          onChange={(e) =>
                            updateDetailEnrich({
                              fields: editing.detailEnrich!.fields.map((x, i) =>
                                i === dIdx ? { ...x, extractType: e.target.value as ScrapeExtractType } : x,
                              ),
                            })
                          }
                        >
                          <option value="text">文本内容</option>
                          <option value="price">价格数字</option>
                          <option value="href">链接 (href)</option>
                          <option value="src">图片 (src)</option>
                          <option value="attr">自定义属性</option>
                        </select>
                        <button
                          type="button"
                          className="sp-btn danger sm"
                          onClick={() =>
                            updateDetailEnrich({
                              fields: editing.detailEnrich!.fields.filter((_, i) => i !== dIdx),
                            })
                          }
                        >
                          删
                        </button>
                      </div>
                      <input
                        className="sp-input"
                        value={df.selector}
                        onFocus={() => void triggerInspectOnPage(dfInspect, 'focus')}
                        onClick={() => void triggerInspectOnPage(dfInspect, 'focus')}
                        onChange={(e) => {
                          const nextVal = e.target.value
                          updateDetailEnrich({
                            fields: editing.detailEnrich!.fields.map((x, i) =>
                              i === dIdx ? { ...x, selector: nextVal } : x,
                            ),
                          })
                          void triggerInspectOnPage({ ...dfInspect, selector: nextVal }, 'focus')
                        }}
                        onBlur={() => handleInspectBlur(dfKey)}
                        placeholder="详情页 CSS 选择器（悬停或点击即可在详情页亮起预览）"
                      />
                      {renderInspectBadge(dfKey)}
                    </div>
                  )})}
                </>
              )}
            </details>

            {/* Step 4: Agent / Specialist Bot Delivery Target */}
            <div className="sp-action-box">
              <strong style={{ fontSize: 13 }}>投递给星序 Agent / 内置「网页哨兵专才」Bot</strong>
              <div className="sp-field-grid">
                <select
                  className="sp-select"
                  value={editing.agentMode}
                  onChange={(e) => setEditing({ ...editing, agentMode: e.target.value as 'existing' | 'new_session' | 'bot' })}
                >
                  <option value="bot">派单给专才 Bot（推荐）</option>
                  <option value="existing">发到已有会话</option>
                  <option value="new_session">新建 Agent 会话</option>
                </select>
                <select
                  className="sp-select"
                  value={editing.deliverFormat}
                  onChange={(e) => setEditing({ ...editing, deliverFormat: e.target.value as ScrapeDeliverFormat })}
                >
                  <option value="markdown">Markdown 表格 + JSON 附件</option>
                  <option value="csv">Markdown 预览 + CSV 附件</option>
                  <option value="json">JSON 数据 + JSON 附件</option>
                </select>
              </div>

              {editing.agentMode === 'existing' && (
                <select
                  className="sp-select"
                  value={editing.sessionKey}
                  onChange={(e) => setEditing({ ...editing, sessionKey: e.target.value })}
                >
                  <option value="">选择目标星序会话</option>
                  {(targets?.sessions || []).map((s) => (
                    <option key={s.key} value={s.key}>{s.title} ({s.agent_id})</option>
                  ))}
                </select>
              )}

              {editing.agentMode === 'new_session' && (
                <select
                  className="sp-select"
                  value={editing.agentId}
                  onChange={(e) => setEditing({ ...editing, agentId: e.target.value })}
                >
                  <option value="">选择目标 Agent</option>
                  {(targets?.agents || []).map((a) => (
                    <option key={a.id} value={a.id}>{a.name} ({a.kind || a.id})</option>
                  ))}
                </select>
              )}

              {editing.agentMode === 'bot' && (
                <select
                  className="sp-select"
                  value={editing.bot}
                  onChange={(e) => setEditing({ ...editing, bot: e.target.value })}
                >
                  <option value="">选择目标专才 Bot</option>
                  {(targets?.bots || []).map((b) => (
                    <option key={b.id} value={b.slug || b.id}>{b.name}</option>
                  ))}
                </select>
              )}

              <textarea
                className="sp-textarea"
                style={{ minHeight: 68 }}
                value={editing.promptTemplate}
                onChange={(e) => setEditing({ ...editing, promptTemplate: e.target.value })}
                placeholder="发送给 Agent 的分析提示词，可用 {{scrape.count}} {{scrape.pages}} {{scrape.data}}"
              />
            </div>

            <div style={{ display: 'flex', flexDirection: 'column', gap: 6 }}>
              <button
                type="button"
                className="sp-btn accent full"
                disabled={isRunning}
                onClick={() => void handleRunScrape(editing, true)}
              >
                <SendIcon size={12} /> 开始自动采集并投递给 Agent
              </button>
              <div className="sp-row">
                <button
                  type="button"
                  className="sp-btn"
                  style={{ flex: 1 }}
                  disabled={isRunning}
                  onClick={() => void handleRunScrape(editing, false)}
                >
                  <PlayIcon size={11} /> 仅采集并预览
                </button>
                <button
                  type="button"
                  className="sp-btn"
                  onClick={() => void handleSaveTask(editing)}
                >
                  保存方案
                </button>
              </div>
            </div>
          </div>
        </>
      ) : (
        <>
          {/* Quick Start Scrape */}
          <div className="sp-card">
            <div className="sp-row-between">
              <strong style={{ fontSize: 14 }}>场景模板与自定义采集</strong>
              <span className="sp-pill blue">电商 · 表格 · API直采</span>
            </div>
            <div className="sp-preset-grid" style={{ gridTemplateColumns: '1fr' }}>
              {SCRAPE_PRESETS.map((preset) => (
                <button
                  key={preset.id}
                  type="button"
                  className="sp-preset-card"
                  onClick={() => void startFromPreset(preset.id)}
                >
                  <span className="sp-preset-tag">{preset.badge}</span>
                  <span className="sp-preset-title">{preset.title}</span>
                  <span className="sp-preset-desc">{preset.description}</span>
                </button>
              ))}
            </div>
            <div className="sp-row">
              <button
                type="button"
                className="sp-btn sm"
                style={{ flex: 1 }}
                onClick={() => void startNewTask('list')}
              >
                + 自定义列表/API采集
              </button>
              <button
                type="button"
                className="sp-btn sm ghost"
                onClick={() => void startNewTask('single')}
              >
                + 自定义单页采集
              </button>
            </div>
          </div>

          {/* Saved Scrape Tasks */}
          {tasks.length > 0 && (
            <>
              <div className="sp-section-head">
                <div className="sp-section-label">
                  <span>已保存采集方案</span>
                  <span className="sp-count-box">{tasks.length}</span>
                </div>
              </div>
              {tasks.map((t) => (
                <article key={t.id} className="sp-rule-card">
                  <div className="sp-rule-head">
                    <span className="sp-rule-name">{t.name}</span>
                    <span className="sp-pill violet">
                      {t.paginationMode === 'api_replay'
                        ? `API直采 ≤${t.maxPages}页`
                        : t.paginationMode === 'click_next'
                          ? `翻页 ≤${t.maxPages}页`
                          : t.paginationMode === 'scroll_load'
                            ? `滚动 ≤${t.maxPages}批`
                            : '单页采集'}
                    </span>
                  </div>
                  <div className="sp-rule-strip">
                    <span className="sp-rule-strip-left">
                      字段：{t.fields.length > 0 ? t.fields.map((f) => f.name).join(' · ') : t.apiReplay?.arrayPath || '自动识别列'}
                    </span>
                  </div>
                  <div className="sp-rule-foot">
                    <button
                      type="button"
                      className="sp-flat-act is-primary"
                      disabled={isRunning}
                      onClick={() => void handleRunScrape(t, true)}
                    >
                      <PlayIcon size={10} /> 采集并投递
                    </button>
                    <div className="sp-row" style={{ gap: 8 }}>
                      <button
                        type="button"
                        className="sp-flat-act"
                        disabled={isRunning}
                        onClick={() => void handleRunScrape(t, false)}
                      >
                        仅采集
                      </button>
                      <button type="button" className="sp-flat-act" onClick={() => setEditing(t)}>
                        编辑
                      </button>
                      <button
                        type="button"
                        className="sp-flat-act is-danger"
                        onClick={async () => {
                          setTasks(await deleteScrapeTask(t.id))
                          onFlash('info', '已删除采集方案')
                        }}
                      >
                        删
                      </button>
                    </div>
                  </div>
                </article>
              ))}
            </>
          )}
        </>
      )}

      {/* Latest Captured Dataset Preview, AI Clean, Price Trend & Export */}
      {lastResult && lastResult.rows.length > 0 && (
        <div className="sp-card">
          <div className="sp-row-between">
            <strong style={{ fontSize: 13.5 }}>
              最近采集数据（{lastResult.pagesScraped} 页 · {lastResult.rows.length} 条）
            </strong>
            <div className="sp-row">
              <button
                type="button"
                className="sp-btn accent sm"
                disabled={delivering}
                onClick={() => void handleDeliverLastResult()}
              >
                <SendIcon size={11} /> {delivering ? '投递中…' : '投递给 Agent'}
              </button>
              <button
                type="button"
                className="sp-btn danger sm"
                title="删除全部最近采集数据"
                onClick={() => void handleClearLastResult()}
              >
                删除
              </button>
            </div>
          </div>

          {/* 2.0 Superpower Actions: AI Column Splitting + Price Trend Tracker */}
          <div className="sp-row">
            <button
              type="button"
              className="sp-btn violet sm"
              disabled={cleaning}
              onClick={() => void handleAICleanDataset()}
            >
              <SparklesIcon size={11} /> {cleaning ? '清洗拆列中…' : 'AI 清洗拆列'}
            </button>
            <button
              type="button"
              className="sp-btn sm"
              disabled={trackingSeries}
              onClick={() => void handleTrackPriceSeries()}
            >
              <TrendIcon size={11} /> {trackingSeries ? '录入中…' : '纳入价格趋势追踪'}
            </button>
          </div>

          <div className="sp-table-wrap">
            <table className="sp-table">
              <thead>
                <tr>
                  <th>#</th>
                  {lastResult.columns.slice(0, 8).map((col) => (
                    <th key={col}>{col}</th>
                  ))}
                  <th style={{ width: 28 }} />
                </tr>
              </thead>
              <tbody>
                {lastResult.rows.slice(0, 12).map((row, idx) => (
                  <tr key={idx}>
                    <td>{idx + 1}</td>
                    {lastResult.columns.slice(0, 8).map((col) => {
                      const val = row[col] || ''
                      const isImg =
                        /^https?:\/\/.+\.(?:jpg|jpeg|png|webp|avif|gif)(?:\?.*)?$/i.test(val) ||
                        (col === '主图' && /^https?:\/\//i.test(val))
                      return (
                        <td key={col} title={val}>
                          {isImg ? (
                            <img
                              src={val}
                              alt=""
                              style={{ width: 28, height: 28, objectFit: 'cover', borderRadius: 4, display: 'block' }}
                            />
                          ) : (
                            val.slice(0, 48)
                          )}
                        </td>
                      )
                    })}
                    <td>
                      <button
                        type="button"
                        className="sp-btn ghost sm"
                        style={{ padding: '1px 5px', color: 'var(--danger)' }}
                        title="删除此行"
                        onClick={() => void handleDeleteRow(idx)}
                      >
                        ×
                      </button>
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
          {lastResult.rows.length > 12 && (
            <p className="sp-muted">预览前 12 条（完整 {lastResult.rows.length} 条存储在 IndexedDB，可直接投递或导出）</p>
          )}

          <div className="sp-row">
            <button
              type="button"
              className="sp-btn sm"
              onClick={() => {
                const csv = formatRowsAsCSV(lastResult.rows, lastResult.columns)
                downloadBlob(csv, `${lastResult.taskName || 'scrape'}.csv`, 'text/csv;charset=utf-8')
                onFlash('ok', `已导出 CSV（${lastResult.rows.length} 条）`)
              }}
            >
              <DownloadIcon size={11} /> 导出 CSV
            </button>
            <button
              type="button"
              className="sp-btn sm"
              onClick={() => {
                const json = formatRowsAsJSON(lastResult.rows)
                downloadBlob(json, `${lastResult.taskName || 'scrape'}.json`, 'application/json')
                onFlash('ok', `已导出 JSON（${lastResult.rows.length} 条）`)
              }}
            >
              <DownloadIcon size={11} /> 导出 JSON
            </button>
            <button
              type="button"
              className="sp-btn sm ghost"
              onClick={async () => {
                const md = formatRowsAsMarkdown(lastResult.rows, lastResult.columns, 100)
                await navigator.clipboard.writeText(md)
                onFlash('ok', '已复制 Markdown 表格')
              }}
            >
              <CopyIcon size={11} /> 复制表格
            </button>
          </div>
        </div>
      )}
    </div>
  )
}
