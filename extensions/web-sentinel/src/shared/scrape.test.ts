import { describe, expect, it } from 'vitest'
import {
  buildScrapeDeliveryPayload,
  collectColumns,
  createEmptyScrapeTask,
  detectAntiBotChallenge,
  extractCleanPrice,
  formatRowsAsCSV,
  formatRowsAsMarkdown,
  mergeScrapeRows,
  pickBestImageUrl,
  redactScrapeRows,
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
})
