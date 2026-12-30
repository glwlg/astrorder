import { describe, expect, it } from 'vitest'
import {
  attachRuntimeParamsToRows,
  buildAgentSchedulePrompt,
  buildScrapeDeliveryPayload,
  cloneScrapeTask,
  collectColumns,
  createEmptyInputParam,
  createEmptyScrapeTask,
  detectAntiBotChallenge,
  expandRowsWithDetailTable,
  extractCleanPrice,
  formatRowsAsCSV,
  formatRowsAsMarkdown,
  mergeScrapeRows,
  pickBestImageUrl,
  redactScrapeRows,
  resolveRuntimeParams,
  resolveTaskTargetUrl,
} from './scrape'

describe('Web Sentinel Multi-Page Scraper Engine', () => {
  it('merges and deduplicates rows across pages respecting maxItems', () => {
    const page1 = [
      { 标题: '报销单A', 申请人: '张三' },
      { 标题: '采购单B', 申请人: '李四' },
    ]
    const page2 = [
      { 标题: '采购单B', 申请人: '李四' }, // duplicate across pagination boundary
      { 标题: '合同审批C', 申请人: '王五' },
      { 标题: '立项审批D', 申请人: '赵六' },
    ]
    const r1 = mergeScrapeRows([], page1, true, 3)
    expect(r1.addedCount).toBe(2)
    expect(r1.merged).toHaveLength(2)

    const r2 = mergeScrapeRows(r1.merged, page2, true, 3)
    expect(r2.addedCount).toBe(1)
    expect(r2.merged).toHaveLength(3)
    expect(r2.merged[2].标题).toBe('合同审批C')
  })

  it('formats Markdown tables and Excel-compatible UTF-8 BOM CSV cleanly', () => {
    const rows = [
      { 标题: 'A|B 审批', 金额: '1,200' },
      { 标题: '包含"引号"', 金额: '800' },
    ]
    const cols = collectColumns(rows)
    const md = formatRowsAsMarkdown(rows, cols, 10)
    expect(md).toContain('| 1 | A\\|B 审批 | 1,200 |')

    const csv = formatRowsAsCSV(rows, cols)
    expect(csv.startsWith('\uFEFF')).toBe(true)
    expect(csv).toContain('"1,200"')
    expect(csv).toContain('"包含""引号"""')
  })

  it('redacts sensitive values inside scraped rows and builds delivery payload', () => {
    const redacted = redactScrapeRows(
      [{ 标题: '审批单', 手机: '13812345678' }],
      ['\\b1[3-9]\\d{9}\\b'],
    )
    expect(redacted[0].手机).toBe('[已脱敏]')

    const task = createEmptyScrapeTask({ name: 'OA历史单据采集', deliverFormat: 'csv' })
    const delivery = buildScrapeDeliveryPayload(task, {
      id: 'res_1',
      taskId: task.id,
      taskName: task.name,
      pageUrl: 'https://oa.corp.com/list',
      pageTitle: 'OA 审批台账',
      pagesScraped: 3,
      columns: ['标题', '手机'],
      rows: redacted,
      createdAt: '2026-12-02T13:30:00Z',
    })
    expect(delivery.dataFileType).toBe('text/csv')
    expect(delivery.dataFileName).toContain('1rows.csv')
    expect(delivery.prompt).toContain('共采集 3 页，合计 1 条')
    expect(delivery.prompt).toContain('[已脱敏]')
  })

  it('extracts clean numeric prices from split/formatted e-commerce tags', () => {
    expect(extractCleanPrice('¥ 1,299 .50')).toBe('1299.50')
    expect(extractCleanPrice('￥99.00起')).toBe('99.00')
    expect(extractCleanPrice('$49.99')).toBe('49.99')
    expect(extractCleanPrice('券后价 ¥ 288')).toBe('288')
  })

  it('resolves lazy-loaded e-commerce image URLs and skips placeholder gifs', () => {
    const img = pickBestImageUrl(
      ['data:image/gif;base64,R0lGODlhAQABAIAAAAAAAP///yH5BAEAAAAALAAAAAABAAEAAAIBRAA7', '//img14.360buyimg.com/n7/jfs/t1/demo.jpg'],
      null,
      'https://search.jd.com/Search?keyword=keyboard',
    )
    expect(img).toBe('https://img14.360buyimg.com/n7/jfs/t1/demo.jpg')
  })

  it('detects anti-bot CAPTCHA / verification gates so scraper pauses cleanly', () => {
    expect(
      detectAntiBotChallenge('https://sec.taobao.com/punish?x=1', '安全验证', '请拖动滑块完成验证'),
    ).toBeTruthy()
    expect(
      detectAntiBotChallenge('https://search.jd.com/Search?keyword=ssd', '固态硬盘 - 商品搜索 - 京东', '¥399.00 自营'),
    ).toBeNull()
  })

  it('resolves runtime params, attaches them to rows, and 1:N expands drawer detail tables cleanly', () => {
    const task = createEmptyScrapeTask({
      inputParams: [
        createEmptyInputParam({ key: 'account', label: '账号', defaultValue: 'Demo Account' }),
        createEmptyInputParam({ key: 'region', label: '区域', defaultValue: '区域A' }),
      ],
      attachParamsToRows: true,
    })
    const params = resolveRuntimeParams(task, { region: '区域B' })
    expect(params).toEqual({ account: 'Demo Account', region: '区域B' })

    const parentRows = [
      { 编号: 'ITEM-1001', 分组: '分组1', 曝光量: '6123' },
      { 编号: 'ITEM-1001', 分组: '分组2', 曝光量: '350' },
    ]
    const tables = new Map<number, { columns: string[]; rows: Array<Record<string, string>> }>([
      [
        0,
        {
          columns: ['统计时间', '曝光量', '点击率'],
          rows: [
            { 统计时间: '2026-12-28', 曝光量: '6123', 点击率: '3.69%' },
            { 统计时间: '2026-12-27', 曝光量: '7071', 点击率: '3.38%' },
          ],
        },
      ],
    ])

    const expanded = expandRowsWithDetailTable(parentRows, tables, { enabled: true, expandRows: true })
    expect(expanded).toHaveLength(3) // 2 rows for 分组1 + 1 preserved parent row for 分组2
    expect(expanded[0]).toEqual({
      编号: 'ITEM-1001',
      分组: '分组1',
      曝光量: '6123',
      统计时间: '2026-12-28',
      明细_曝光量: '6123',
      点击率: '3.69%',
    })
    expect(expanded[2]).toEqual({ 编号: 'ITEM-1001', 分组: '分组2', 曝光量: '350' })

    const withParams = attachRuntimeParamsToRows(expanded, task, params)
    expect(withParams[0].账号).toBe('Demo Account')
    expect(withParams[0].区域).toBe('区域B')

    const nested = expandRowsWithDetailTable(parentRows, tables, {
      enabled: true,
      expandRows: false,
      tableColumnName: '明细列表',
    })
    expect(nested).toHaveLength(2)
    expect(nested[0].明细行数).toBe('2')
    expect(JSON.parse(nested[0].明细列表)).toHaveLength(2)
  })

  it('clones scrape tasks deeply with deduplicated copy names and generates Agent schedule prompts', () => {
    const orig = createEmptyScrapeTask({
      id: 'scrape_demo_1',
      name: '报表数据 抽屉明细采集',
      urlPattern: 'https://portal.example.com/main/metrics',
      targetUrl: 'https://portal.example.com/main/metrics',
      inputParams: [
        createEmptyInputParam({ key: 'account', label: '账号', defaultValue: 'Demo Account' }),
        createEmptyInputParam({ key: 'region', label: '区域/站点', defaultValue: '区域A' }),
        createEmptyInputParam({ key: 'item_id', label: '条目编号', defaultValue: 'ITEM-1001' }),
      ],
    })

    expect(resolveTaskTargetUrl(orig)).toBe('https://portal.example.com/main/metrics')
    expect(resolveTaskTargetUrl({ urlPattern: 'https://example.com/*', targetUrl: '' })).toBe('')

    const copy1 = cloneScrapeTask(orig, [orig.name])
    expect(copy1.id).not.toBe(orig.id)
    expect(copy1.name).toBe('报表数据 抽屉明细采集 (副本)')
    copy1.inputParams![0].defaultValue = 'Other Account'
    expect(orig.inputParams![0].defaultValue).toBe('Demo Account')

    const copy2 = cloneScrapeTask(orig, [orig.name, copy1.name])
    expect(copy2.name).toBe('报表数据 抽屉明细采集 (副本 2)')

    const prompt = buildAgentSchedulePrompt(orig, { item_id: 'ITEM-2002' })
    expect(prompt).toContain('task_id: scrape_demo_1')
    expect(prompt).toContain('https://portal.example.com/main/metrics')
    expect(prompt).toContain('Demo Account')
    expect(prompt).toContain('ITEM-2002')
    expect(prompt).toContain('aoa ext call web-sentinel remote_scrape')
    expect(prompt).toContain('"open_new_tab":true')
    expect(prompt).toContain('csv_path')
  })
})
