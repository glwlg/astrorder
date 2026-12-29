import { applyRedaction, renderClientTemplate } from './engine'
import type {
  DetailTableConfig,
  ScrapeActionStep,
  ScrapeDeliverFormat,
  ScrapeField,
  ScrapeInputParam,
  ScrapeResult,
  ScrapeTask,
} from './types'

export function createEmptyScrapeField(partial?: Partial<ScrapeField>): ScrapeField {
  return {
    id: `fld_${Date.now().toString(36)}_${Math.random().toString(36).slice(2, 5)}`,
    name: '字段',
    selector: '',
    extractType: 'text',
    attrName: '',
    ...partial,
  }
}

export function createEmptyInputParam(partial?: Partial<ScrapeInputParam>): ScrapeInputParam {
  return {
    id: `prm_${Date.now().toString(36)}_${Math.random().toString(36).slice(2, 5)}`,
    key: 'spu_id',
    label: '查询入参',
    defaultValue: '',
    placeholder: '输入查询条件…',
    ...partial,
  }
}

export function createEmptyActionStep(partial?: Partial<ScrapeActionStep>): ScrapeActionStep {
  return {
    id: `stp_${Date.now().toString(36)}_${Math.random().toString(36).slice(2, 5)}`,
    type: 'click_text',
    label: '页面操作',
    selector: '',
    matchText: '',
    paramKey: '',
    staticValue: '',
    ms: 500,
    optional: false,
    ...partial,
  }
}

export function resolveRuntimeParams(
  task: Pick<ScrapeTask, 'inputParams'>,
  overrides?: Record<string, string>,
): Record<string, string> {
  const out: Record<string, string> = {}
  for (const p of task.inputParams || []) {
    const k = (p.key || '').trim()
    if (!k) continue
    out[k] = p.defaultValue ?? ''
  }
  if (overrides) {
    for (const [rawKey, rawVal] of Object.entries(overrides)) {
      const k = rawKey.trim()
      if (!k || rawVal === undefined || rawVal === null) continue
      out[k] = String(rawVal)
    }
  }
  return out
}

export function resolveStepTemplate(template: string, params: Record<string, string>): string {
  if (!template) return ''
  return template.replace(/\{\{\s*([^{}]+?)\s*\}\}/g, (match, rawExpr: string) => {
    const expr = rawExpr.trim()
    const key = expr.startsWith('param.') ? expr.slice('param.'.length).trim() : expr
    if (Object.prototype.hasOwnProperty.call(params, key)) {
      return params[key] ?? ''
    }
    return match
  })
}

export function attachRuntimeParamsToRows(
  rows: Array<Record<string, string>>,
  task: Pick<ScrapeTask, 'inputParams' | 'attachParamsToRows'>,
  runtimeParams: Record<string, string>,
): Array<Record<string, string>> {
  const defs = (task.inputParams || []).filter((p) => (p.key || '').trim())
  if (defs.length === 0 || task.attachParamsToRows === false) return rows
  const extras: Array<[string, string]> = []
  for (const p of defs) {
    const key = p.key.trim()
    const col = (p.label || key).trim()
    const val = (runtimeParams[key] ?? p.defaultValue ?? '').trim()
    if (col && val) extras.push([col, val])
  }
  if (extras.length === 0) return rows
  return rows.map((row) => {
    const next: Record<string, string> = {}
    for (const [col, val] of extras) {
      if (!row[col]) next[col] = val
    }
    return { ...next, ...row }
  })
}

export function expandRowsWithDetailTable(
  parentRows: Array<Record<string, string>>,
  detailTables: Map<number, { columns: string[]; rows: Array<Record<string, string>> }>,
  config?: Partial<DetailTableConfig>,
): Array<Record<string, string>> {
  if (parentRows.length === 0 || detailTables.size === 0) return parentRows
  const expand = config?.expandRows !== false
  const prefix = (config?.columnPrefix || '').trim()
  const tableColName = (config?.tableColumnName || '明细表格').trim() || '明细表格'

  if (!expand) {
    return parentRows.map((row, idx) => {
      const table = detailTables.get(idx)
      if (!table || table.rows.length === 0) return row
      return {
        ...row,
        明细行数: String(table.rows.length),
        [tableColName]: JSON.stringify(table.rows),
      }
    })
  }

  const expanded: Array<Record<string, string>> = []
  for (let i = 0; i < parentRows.length; i++) {
    const parent = parentRows[i]
    const table = detailTables.get(i)
    if (!table || table.rows.length === 0) {
      expanded.push({ ...parent })
      continue
    }
    const parentKeys = new Set(Object.keys(parent))
    for (const child of table.rows) {
      const merged: Record<string, string> = { ...parent }
      for (const [ck, cv] of Object.entries(child)) {
        const cleanCol = ck.trim()
        if (!cleanCol) continue
        let targetCol = prefix ? `${prefix}${cleanCol}` : cleanCol
        if (!prefix && parentKeys.has(targetCol)) {
          targetCol = `明细_${cleanCol}`
        }
        merged[targetCol] = cv ?? ''
      }
      expanded.push(merged)
    }
  }
  return expanded
}

export function createEmptyScrapeTask(partial?: Partial<ScrapeTask>): ScrapeTask {
  const now = new Date().toISOString()
  return {
    id: `scrape_${Date.now().toString(36)}_${Math.random().toString(36).slice(2, 6)}`,
    name: '网页结构化采集任务',
    urlPattern: '',
    targetUrl: '',
    mode: 'list',
    itemSelector: '',
    fields: [],
    paginationMode: 'click_next',
    nextPageSelector: '',
    scrollContainerSelector: '',
    maxPages: 10,
    maxItems: 500,
    waitMs: 1500,
    preScrollPage: false,
    humanDelayJitter: true,
    dedupeByRow: true,
    deliverFormat: 'markdown',
    agentMode: 'existing',
    sessionKey: '',
    agentId: '',
    workspace: '',
    bot: '',
    sessionTitle: '[采集] {{task.name}}（{{scrape.count}} 条）',
    promptTemplate:
      '【网页哨兵 · 自动翻页采集数据】\n任务：{{task.name}}\n来源：{{page.title}}\n链接：{{page.url}}\n共采集 {{scrape.pages}} 页，合计 {{scrape.count}} 条结构化记录：\n\n{{scrape.data}}\n\n请帮我汇总分析这些数据，提炼核心结论、异常项与待跟进建议。',
    redactPatterns: [],
    createdAt: now,
    updatedAt: now,
    ...partial,
  }
}

export function resolveTaskTargetUrl(task: Pick<ScrapeTask, 'targetUrl' | 'urlPattern'>): string {
  const direct = (task.targetUrl || '').trim()
  if (/^https?:\/\//i.test(direct)) return direct
  const pat = (task.urlPattern || '').trim()
  if (/^https?:\/\//i.test(pat) && !pat.includes('*')) return pat
  return ''
}

export function cloneScrapeTask(
  task: ScrapeTask,
  existingNames: string[] = [],
): ScrapeTask {
  const now = new Date().toISOString()
  const baseName = (task.name || '采集方案').replace(/\s*\(副本(?:\s*\d+)?\)\s*$/, '').trim() || '采集方案'
  const existingSet = new Set(existingNames.map((n) => n.trim()))
  let nextName = `${baseName} (副本)`
  let idx = 2
  while (existingSet.has(nextName)) {
    nextName = `${baseName} (副本 ${idx++})`
  }
  const suffix = `${Date.now().toString(36)}_${Math.random().toString(36).slice(2, 5)}`
  const deepCopy: ScrapeTask = JSON.parse(JSON.stringify(task)) as ScrapeTask
  return {
    ...deepCopy,
    id: `scrape_${suffix}`,
    name: nextName,
    fields: (deepCopy.fields || []).map((f, i) => ({ ...f, id: `fld_${suffix}_${i}` })),
    inputParams: (deepCopy.inputParams || []).map((p, i) => ({ ...p, id: `prm_${suffix}_${i}` })),
    preSteps: (deepCopy.preSteps || []).map((s, i) => ({ ...s, id: `stp_${suffix}_${i}` })),
    ...(deepCopy.detailEnrich
      ? {
          detailEnrich: {
            ...deepCopy.detailEnrich,
            fields: (deepCopy.detailEnrich.fields || []).map((f, i) => ({ ...f, id: `dfld_${suffix}_${i}` })),
            drawerPreSteps: (deepCopy.detailEnrich.drawerPreSteps || []).map((s, i) => ({
              ...s,
              id: `dstp_${suffix}_${i}`,
            })),
          },
        }
      : {}),
    createdAt: now,
    updatedAt: now,
  }
}

export function buildAgentSchedulePrompt(
  task: ScrapeTask,
  currentParams?: Record<string, string>,
): string {
  const targetUrl = resolveTaskTargetUrl(task)
  const resolved = resolveRuntimeParams(task, currentParams)
  const paramDefs = (task.inputParams || []).filter((p) => (p.key || '').trim())

  const lines: string[] = [
    `请使用星序网页哨兵执行已保存的采集方案「${task.name}」（task_id: ${task.id}）完成今日数据采集与分析：`,
  ]
  if (targetUrl) {
    lines.push(`- 目标页面：${targetUrl}（执行时自动新建标签页并在采集完成后关闭）`)
  }
  lines.push(`- 导出规则：每一组入参单独执行一次采集，导出为一份独立的 CSV 文件保存到今日目录（如 ./exports/<今日日期>/），不要把多组入参混在一个文件里。`)

  if (paramDefs.length > 0) {
    const headerLabels = paramDefs.map((p) => `${p.label || p.key} (${p.key})`)
    const row1 = paramDefs.map((p) => resolved[p.key.trim()] || p.defaultValue || `<填写${p.label || p.key}>`)
    const row2 = paramDefs.map((p, idx) =>
      idx === paramDefs.length - 1 ? `<填写第2个${p.label || p.key}>` : row1[idx],
    )
    lines.push('')
    lines.push('### 待采集入参清单（按需增删修改以下行，每行对应一个独立 CSV 文件）')
    lines.push(`| # | ${headerLabels.join(' | ')} |`)
    lines.push(`| --- | ${paramDefs.map(() => '---').join(' | ')} |`)
    lines.push(`| 1 | ${row1.join(' | ')} |`)
    lines.push(`| 2 | ${row2.join(' | ')} |`)

    const exampleParamsObj: Record<string, string> = {}
    for (const p of paramDefs) {
      const k = p.key.trim()
      exampleParamsObj[k] = resolved[k] || p.defaultValue || `<${k}>`
    }
    const samplePayload = JSON.stringify({
      task_id: task.id,
      open_new_tab: true,
      output_dir: './exports/<今日日期>',
      params: exampleParamsObj,
    })
    lines.push('')
    lines.push('### 执行方式')
    lines.push('1. 按上表逐行串行调用以下命令（每行一组 `params`，自动产出一份对应 CSV 文件，返回结果中的 `csv_path` 即为该组入参导出的完整 CSV 路径）：')
    lines.push('```bash')
    lines.push(`aoa ext call web-sentinel remote_scrape --json '${samplePayload}'`)
    lines.push('```')
    lines.push('2. 若某组入参提示登录态过期或验证码拦截，请记录失败项并提醒我处理，其余已成功导出的文件正常保留。')
    lines.push('3. 全部采集完成后，依次读取每次返回的 `csv_path` 对应 CSV 文件，输出清晰的数据汇总表、核心指标变化与异常波动分析，并列出各导出文件路径。')
  } else {
    const samplePayload = JSON.stringify({
      task_id: task.id,
      open_new_tab: true,
      output_dir: './exports/<今日日期>',
    })
    lines.push('')
    lines.push('### 执行方式')
    lines.push('1. 调用以下命令执行采集并导出 CSV 文件：')
    lines.push('```bash')
    lines.push(`aoa ext call web-sentinel remote_scrape --json '${samplePayload}'`)
    lines.push('```')
    lines.push('2. 读取导出的完整 CSV 文件，输出结构化汇总表、关键趋势分析与异常项提醒。')
  }

  return lines.join('\n')
}

export function extractCleanPrice(raw: string): string {
  const text = String(raw ?? '')
    .replace(/\s*\.\s*/g, '.')
    .replace(/,/g, '')
    .trim()
  if (!text) return ''
  const match = text.match(/(?:[¥￥$€£]|RMB|CNY|USD)?\s*(\d+(?:\.\d{1,2})?)/i)
  if (!match) return text
  return match[1]
}

const PLACEHOLDER_IMG_RE =
  /(?:^data:image\/(?:gif|svg)|blank\.(?:gif|png)|spacer\.(?:gif|png)|placeholder|loading\.(?:gif|png|svg)|1x1\.(?:gif|png)|grey\.gif|pixel\.gif)/i

export function normalizeWebUrl(raw: string, baseUrl: string): string {
  const trimmed = (raw || '').trim()
  if (!trimmed || /^javascript:/i.test(trimmed) || trimmed === '#') return ''
  try {
    const fixed = trimmed.startsWith('//') ? `https:${trimmed}` : trimmed
    return new URL(fixed, baseUrl || 'https://localhost').href
  } catch {
    return trimmed
  }
}

export function pickBestImageUrl(
  candidates: Array<string | null | undefined>,
  srcset: string | null | undefined,
  baseUrl: string,
): string {
  const pool: string[] = []
  for (const c of candidates) {
    const val = (c || '').trim()
    if (val) pool.push(val)
  }
  if (srcset && srcset.trim()) {
    const entries = srcset
      .split(',')
      .map((part) => part.trim().split(/\s+/)[0])
      .filter(Boolean)
    // Prefer largest/last srcset candidate first
    for (let i = entries.length - 1; i >= 0; i--) {
      pool.push(entries[i])
    }
  }
  for (const item of pool) {
    if (PLACEHOLDER_IMG_RE.test(item)) continue
    const normalized = normalizeWebUrl(item, baseUrl)
    if (normalized) return normalized
  }
  return ''
}

export function detectAntiBotChallenge(url: string, title: string, bodySnippet: string): string | null {
  const u = (url || '').toLowerCase()
  const t = (title || '').toLowerCase()
  const b = (bodySnippet || '').toLowerCase()
  if (
    u.includes('punish') ||
    u.includes('captcha') ||
    u.includes('/verify') ||
    u.includes('sec.taobao') ||
    u.includes('risk_handler') ||
    u.includes('validatecaptcha')
  ) {
    return '页面跳转至安全验证地址，已自动暂停采集'
  }
  if (
    t.includes('验证码') ||
    t.includes('安全验证') ||
    t.includes('人机验证') ||
    t.includes('robot check') ||
    t.includes('access denied') ||
    t.includes('captcha')
  ) {
    return `检测到页面安全验证（${title}），已自动暂停采集`
  }
  if (
    b.includes('滑动验证') ||
    b.includes('请完成安全验证') ||
    b.includes('拖动滑块') ||
    b.includes('enter the characters you see below')
  ) {
    return '页面出现人机/滑块验证，已自动暂停并保留已采集数据'
  }
  return null
}

export interface ScrapePreset {
  id: string
  badge: string
  title: string
  description: string
  build: (activeUrl?: string, activeTitle?: string, defaultSessionKey?: string) => ScrapeTask
}

export const SCRAPE_PRESETS: ScrapePreset[] = [
  {
    id: 'ecommerce-list',
    badge: '电商推荐',
    title: '电商商品列表自动翻页',
    description: '自动吸附多列商品卡片并识别标题/价格/销量/店铺/主图/链接，支持懒加载滚屏与防风控延迟',
    build: (activeUrl, activeTitle, defaultSessionKey) =>
      createEmptyScrapeTask({
        name: activeTitle ? `${activeTitle.slice(0, 16)} 商品采集` : '电商商品列表采集',
        urlPattern: activeUrl ? activeUrl.split('#')[0] : '',
        targetUrl: activeUrl ? activeUrl.split('#')[0] : '',
        mode: 'list',
        paginationMode: 'click_next',
        maxPages: 5,
        maxItems: 200,
        waitMs: 2200,
        preScrollPage: true,
        humanDelayJitter: true,
        deliverFormat: 'csv',
        sessionKey: defaultSessionKey || '',
        promptTemplate:
          '【电商商品采集与比价分析】\n任务：{{task.name}}\n来源：{{page.title}}\n链接：{{page.url}}\n共采集 {{scrape.pages}} 页，合计 {{scrape.count}} 款商品：\n\n{{scrape.data}}\n\n请帮我做结构化商品分析：\n1. 价格分布（最低/最高/中位价）与主流价格带\n2. 综合价格、销量与店铺可信度，推荐性价比 Top 5 并附上链接\n3. 标出疑似引流低价款、异常标价或需要重点避坑的SKU。',
      }),
  },
  {
    id: 'table-pagination',
    badge: 'OA / 后台',
    title: '后台表格自动翻页采集',
    description: '点选一行自动吸附整行并读取表头列，支持 AntD / ElementUI / 传统分页表格',
    build: (activeUrl, activeTitle, defaultSessionKey) =>
      createEmptyScrapeTask({
        name: activeTitle ? `${activeTitle.slice(0, 18)} 采集` : '表格翻页采集',
        urlPattern: activeUrl ? activeUrl.split('#')[0] : '',
        targetUrl: activeUrl ? activeUrl.split('#')[0] : '',
        mode: 'list',
        paginationMode: 'click_next',
        maxPages: 10,
        maxItems: 500,
        waitMs: 1500,
        preScrollPage: false,
        humanDelayJitter: true,
        deliverFormat: 'markdown',
        sessionKey: defaultSessionKey || '',
      }),
  },
  {
    id: 'multi-tab-compare',
    badge: '多页对比',
    title: '已打开同类商品页批量对比',
    description: '在浏览器先打开多个候选商品详情页，点选要抓的字段后一键汇总所有同类标签页交给 Agent 横向对比',
    build: (activeUrl, activeTitle, defaultSessionKey) => {
      let hostPattern = ''
      try {
        if (activeUrl) {
          const u = new URL(activeUrl)
          hostPattern = `${u.origin}/*`
        }
      } catch {
        hostPattern = activeUrl || ''
      }
      return createEmptyScrapeTask({
        name: activeTitle ? `${activeTitle.slice(0, 16)} 多页对比` : '多商品详情页对比采集',
        urlPattern: hostPattern,
        mode: 'single',
        paginationMode: 'all_matching_tabs',
        maxPages: 20,
        maxItems: 50,
        waitMs: 1000,
        preScrollPage: false,
        humanDelayJitter: false,
        deliverFormat: 'markdown',
        sessionKey: defaultSessionKey || '',
        promptTemplate:
          '【多商品详情横向对比】\n共从已打开的 {{scrape.pages}} 个商品详情页提取 {{scrape.count}} 条数据：\n\n{{scrape.data}}\n\n请帮我制作清晰的横向对比表，分析核心参数差异、优缺点，并给出采购/选购建议。',
      })
    },
  },
  {
    id: 'drawer-table',
    badge: '抽屉 / 入参',
    title: '条件入参 + 抽屉明细表格采集',
    description: '适用于 URL 无入参的商家后台（如 Temu/电商/ERP）：采集前自动选店铺/填筛选条件并查询，逐行点击「查看详情」抽屉并按明细行 1:N 展开表格导出 CSV',
    build: (activeUrl, activeTitle, defaultSessionKey) =>
      createEmptyScrapeTask({
        name: activeTitle ? `${activeTitle.slice(0, 14)} 抽屉明细采集` : '抽屉明细表格采集',
        urlPattern: activeUrl ? activeUrl.split('#')[0] : '',
        targetUrl: activeUrl ? activeUrl.split('#')[0] : '',
        mode: 'list',
        paginationMode: 'click_next',
        maxPages: 5,
        maxItems: 5000,
        waitMs: 1500,
        preScrollPage: false,
        humanDelayJitter: true,
        dedupeByRow: false,
        deliverFormat: 'csv',
        attachParamsToRows: true,
        inputParams: [
          createEmptyInputParam({ key: 'spu_id', label: '商品 ID / 筛选词', defaultValue: '', placeholder: '每次采集前可直接填写新入参' }),
        ],
        preSteps: [],
        detailEnrich: {
          enabled: true,
          mode: 'click_row',
          linkColumn: '',
          clickTargetText: '查看详情',
          clickTargetSelector: '',
          closeModalSelector: '',
          autoExtractBody: false,
          maxDetails: 30,
          delayMs: 800,
          fields: [],
          detailTable: {
            enabled: true,
            tableSelector: '',
            expandRows: true,
            columnPrefix: '',
            maxRows: 200,
            scrollToLoad: true,
          },
        },
        sessionKey: defaultSessionKey || '',
        promptTemplate:
          '【商家后台 · 商品流量与抽屉明细采集】\n任务：{{task.name}}\n来源：{{page.title}}\n链接：{{page.url}}\n共采集 {{scrape.pages}} 页，展开合并后合计 {{scrape.count}} 条明细记录：\n\n{{scrape.data}}\n\n请按商品/站点维度汇总流量趋势、曝光点击转化率变化与核心异常点。',
      }),
  },
]

export function rowSignature(row: Record<string, string>): string {
  const keys = Object.keys(row).sort()
  return keys.map((k) => `${k}=${(row[k] || '').trim()}`).join('\x1f')
}

export function mergeScrapeRows(
  existing: Array<Record<string, string>>,
  incoming: Array<Record<string, string>>,
  dedupe: boolean,
  maxItems: number,
): { merged: Array<Record<string, string>>; addedCount: number } {
  const limit = Math.max(1, maxItems || 500)
  const merged = [...existing]
  const seen = dedupe ? new Set(existing.map(rowSignature)) : null
  let addedCount = 0

  for (const row of incoming) {
    if (merged.length >= limit) break
    const hasValue = Object.values(row).some((v) => String(v || '').trim() !== '')
    if (!hasValue) continue
    if (seen) {
      const sig = rowSignature(row)
      if (seen.has(sig)) continue
      seen.add(sig)
    }
    merged.push(row)
    addedCount++
  }

  return { merged, addedCount }
}

export function collectColumns(rows: Array<Record<string, string>>, fields?: ScrapeField[]): string[] {
  const cols: string[] = []
  const seen = new Set<string>()
  for (const f of fields || []) {
    const n = f.name.trim()
    if (n && !seen.has(n)) {
      seen.add(n)
      cols.push(n)
    }
  }
  for (const r of rows) {
    for (const k of Object.keys(r)) {
      if (!seen.has(k)) {
        seen.add(k)
        cols.push(k)
      }
    }
  }
  return cols
}

export function redactScrapeRows(
  rows: Array<Record<string, string>>,
  patterns: string[],
): Array<Record<string, string>> {
  if (!patterns || patterns.length === 0) return rows
  return rows.map((row) => {
    const next: Record<string, string> = {}
    for (const [k, v] of Object.entries(row)) {
      next[k] = applyRedaction(String(v ?? ''), patterns)
    }
    return next
  })
}

function escapeMdCell(val: string): string {
  return String(val ?? '')
    .replace(/\|/g, '\\|')
    .replace(/\r?\n/g, ' ')
    .trim()
}

export function formatRowsAsMarkdown(
  rows: Array<Record<string, string>>,
  columns: string[],
  maxRows = 50,
): string {
  if (rows.length === 0 || columns.length === 0) return '（无数据）'
  const slice = rows.slice(0, maxRows)
  const header = `| # | ${columns.map(escapeMdCell).join(' | ')} |`
  const sep = `| --- | ${columns.map(() => '---').join(' | ')} |`
  const body = slice.map(
    (r, idx) => `| ${idx + 1} | ${columns.map((c) => escapeMdCell(r[c] || '')).join(' | ')} |`,
  )
  const lines = [header, sep, ...body]
  if (rows.length > slice.length) {
    lines.push(`\n> 仅内联展示前 ${slice.length} 条，完整 ${rows.length} 条记录已作为数据附件一并附上。`)
  }
  return lines.join('\n')
}

function escapeCsvCell(val: string): string {
  const s = String(val ?? '')
  if (/[",\r\n]/.test(s)) {
    return `"${s.replace(/"/g, '""')}"`
  }
  return s
}

export function formatRowsAsCSV(
  rows: Array<Record<string, string>>,
  columns: string[],
): string {
  if (columns.length === 0) return ''
  // Include UTF-8 BOM so Excel opens Chinese CSV cleanly without garbled text
  const header = columns.map(escapeCsvCell).join(',')
  const body = rows.map((r) => columns.map((c) => escapeCsvCell(r[c] || '')).join(','))
  return '\uFEFF' + [header, ...body].join('\r\n')
}

export function formatRowsAsJSON(rows: Array<Record<string, string>>): string {
  return JSON.stringify(rows, null, 2)
}

export function buildScrapeDeliveryPayload(
  task: ScrapeTask,
  result: ScrapeResult,
): {
  prompt: string
  dataFileName: string
  dataFileType: string
  dataFileContent: string
} {
  const format: ScrapeDeliverFormat = task.deliverFormat || 'markdown'
  const inlineLimit = format === 'json' ? 25 : 40
  let inlineData = ''
  let dataFileName = ''
  let dataFileType = 'application/json'
  let dataFileContent = ''

  const safeSlug =
    (task.name || 'scrape')
      .replace(/[^a-zA-Z0-9\u4e00-\u9fa5_-]+/g, '_')
      .replace(/^_+|_+$/g, '')
      .slice(0, 32) || 'scrape'

  if (format === 'csv') {
    dataFileName = `${safeSlug}_${result.rows.length}rows.csv`
    dataFileType = 'text/csv'
    dataFileContent = formatRowsAsCSV(result.rows, result.columns)
    inlineData = formatRowsAsMarkdown(result.rows, result.columns, inlineLimit)
  } else if (format === 'json') {
    dataFileName = `${safeSlug}_${result.rows.length}rows.json`
    dataFileType = 'application/json'
    dataFileContent = formatRowsAsJSON(result.rows)
    const fence = '```'
    inlineData =
      result.rows.length <= inlineLimit
        ? `${fence}json\n${dataFileContent}\n${fence}`
        : `${fence}json\n${formatRowsAsJSON(result.rows.slice(0, inlineLimit))}\n${fence}\n> 仅内联展示前 ${inlineLimit} 条，完整 ${result.rows.length} 条记录已作为 JSON 附件附上。`
  } else {
    dataFileName = `${safeSlug}_${result.rows.length}rows.json`
    dataFileType = 'application/json'
    dataFileContent = formatRowsAsJSON(result.rows)
    inlineData = formatRowsAsMarkdown(result.rows, result.columns, inlineLimit)
  }

  const prompt = renderClientTemplate(task.promptTemplate, {
    'task.name': task.name,
    'page.title': result.pageTitle || result.pageUrl,
    'page.url': result.pageUrl,
    'scrape.count': String(result.rows.length),
    'scrape.pages': String(result.pagesScraped),
    'scrape.columns': result.columns.join(', '),
    'scrape.data': inlineData,
    timestamp: result.createdAt,
  })

  return {
    prompt,
    dataFileName,
    dataFileType,
    dataFileContent,
  }
}
