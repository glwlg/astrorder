import { afterEach, describe, expect, it, vi } from 'vitest'
import {
  extractStructuredTableFromScope,
  findCloseButtonInOverlay,
  findRowDetailClickTarget,
  findVisibleOverlayContainers,
  runScrapeActionSteps,
} from './drawer-table'

function mockRect(el: Element, rect: { left: number; top: number; width: number; height: number }) {
  const full: DOMRect = {
    x: rect.left,
    y: rect.top,
    left: rect.left,
    top: rect.top,
    width: rect.width,
    height: rect.height,
    right: rect.left + rect.width,
    bottom: rect.top + rect.height,
    toJSON: () => ({}),
  }
  vi.spyOn(el, 'getBoundingClientRect').mockReturnValue(full)
}

afterEach(() => {
  document.body.innerHTML = ''
  vi.restoreAllMocks()
})

describe('Web Sentinel Drawer Detection, Sub-Table Extraction & Pre-Scrape Steps', () => {
  it('detects custom React portal slide-over drawer without .ant-drawer or role="dialog" and finds top-right close button', () => {
    document.body.innerHTML = `
      <div id="root">
        <table><tbody><tr><td>主列表</td></tr></tbody></table>
      </div>
      <div id="astrorder-web-sentinel-toast-host" style="position:fixed;z-index:2147483647;">哨兵提示</div>
      <div id="portal-wrapper" style="position:fixed;inset:0;z-index:1050;">
        <div class="bg-mask" style="position:fixed;inset:0;"></div>
        <div class="x9f_panel" style="position:fixed;right:0;top:0;width:1100px;height:780px;z-index:1051;">
          <div class="x9f_hdr">
            <span>商品数据分析</span>
            <span class="x9f_close_wrap"><svg width="16" height="16"></svg></span>
          </div>
          <div class="x9f_body">
            <div>免钻孔双层卷帘 SPU ID: 9957673282 经营站点: 德国站</div>
          </div>
        </div>
      </div>
    `

    const portal = document.getElementById('portal-wrapper')!
    const mask = document.querySelector('.bg-mask')!
    const panel = document.querySelector('.x9f_panel')!
    const closeBtn = document.querySelector('.x9f_close_wrap')!
    const toast = document.getElementById('astrorder-web-sentinel-toast-host')!

    mockRect(portal, { left: 0, top: 0, width: 1280, height: 800 })
    mockRect(mask, { left: 0, top: 0, width: 1280, height: 800 })
    mockRect(panel, { left: 180, top: 0, width: 1100, height: 780 })
    mockRect(closeBtn, { left: 1244, top: 18, width: 20, height: 20 })
    mockRect(toast, { left: 900, top: 700, width: 300, height: 48 })

    const dialogs = findVisibleOverlayContainers(document)
    expect(dialogs).toHaveLength(1)
    expect(dialogs[0]).toBe(panel)

    const foundClose = findCloseButtonInOverlay(panel)
    expect(foundClose).toBe(closeBtn)
  })

  it('finds exact "查看详情" action link inside a row with obfuscated classes', () => {
    document.body.innerHTML = `
      <table><tbody>
        <tr id="row1">
          <td>免钻孔双层卷帘 SPU ID: 9957673282</td>
          <td>6123</td>
          <td>
            <div class="_a1"><a class="_b1">查看详情</a></div>
            <div class="_a1"><a class="_b1">去补货</a></div>
            <div class="_a1"><a class="_b1">去投放推广</a></div>
          </td>
        </tr>
      </tbody></table>
    `
    const row = document.getElementById('row1')!
    const target = findRowDetailClickTarget(row, '', '查看详情')
    expect(target.tagName).toBe('A')
    expect(target.textContent).toBe('查看详情')

    const prefixTarget = findRowDetailClickTarget(row, 'text:去补货', '')
    expect(prefixTarget.textContent).toBe('去补货')
  })

  it('extracts AntD/Temu split-header drawer table (separate thead & tbody tables, skipping measure rows & checkboxes)', () => {
    document.body.innerHTML = `
      <div id="drawer">
        <div class="beast-table-container">
          <div class="beast-table-header">
            <table>
              <thead>
                <tr>
                  <th><input type="checkbox" /></th>
                  <th>统计时间</th>
                  <th>商品曝光量 <span class="ant-table-column-sorter">↑↓</span></th>
                  <th>商品点击量</th>
                  <th>支付订单数</th>
                  <th>点击率</th>
                </tr>
              </thead>
            </table>
          </div>
          <div class="beast-table-body" style="overflow-y:auto;height:400px;">
            <table>
              <tbody>
                <tr class="ant-table-measure-row" aria-hidden="true"><td></td><td></td><td></td><td></td><td></td><td></td></tr>
                <tr>
                  <td><input type="checkbox" /></td>
                  <td>2026-12-28</td>
                  <td>6123</td>
                  <td>226</td>
                  <td>3</td>
                  <td>3.69%</td>
                </tr>
                <tr>
                  <td><input type="checkbox" /></td>
                  <td>2026-12-27</td>
                  <td>7071</td>
                  <td>239</td>
                  <td>3</td>
                  <td>3.38%</td>
                </tr>
              </tbody>
            </table>
          </div>
        </div>
      </div>
    `

    const drawer = document.getElementById('drawer')!
    const table = extractStructuredTableFromScope(drawer)
    expect(table.columns).toEqual(['统计时间', '商品曝光量', '商品点击量', '支付订单数', '点击率'])
    expect(table.rows).toEqual([
      {
        统计时间: '2026-12-28',
        商品曝光量: '6123',
        商品点击量: '226',
        支付订单数: '3',
        点击率: '3.69%',
      },
      {
        统计时间: '2026-12-27',
        商品曝光量: '7071',
        商品点击量: '239',
        支付订单数: '3',
        点击率: '3.38%',
      },
    ])
  })

  it('extracts ARIA role="grid" tables cleanly', () => {
    document.body.innerHTML = `
      <div id="scope">
        <div role="grid">
          <div role="row">
            <div role="columnheader">日期</div>
            <div role="columnheader">访客数</div>
          </div>
          <div role="row">
            <div role="cell">2026-12-28</div>
            <div role="cell">156</div>
          </div>
        </div>
      </div>
    `
    const table = extractStructuredTableFromScope(document.getElementById('scope')!)
    expect(table.columns).toEqual(['日期', '访客数'])
    expect(table.rows).toEqual([{ 日期: '2026-12-28', 访客数: '156' }])
  })

  it('executes pre-scrape SPA filter steps with runtime parameter interpolation', async () => {
    document.body.innerHTML = `
      <div id="shop-picker">Lakora Garden</div>
      <div id="region-bar">
        <button id="btn-us" type="button">美国</button>
        <button id="btn-eu" type="button">欧区</button>
      </div>
      <input id="spu-input" value="" />
      <button id="btn-query" type="button">查询</button>
    `
    const clicked: string[] = []
    document.getElementById('btn-eu')!.addEventListener('click', () => clicked.push('欧区'))
    document.getElementById('btn-query')!.addEventListener('click', () => clicked.push('查询'))
    const selectedCalls: string[] = []
    let filledValue = ''

    const res = await runScrapeActionSteps(
      [
        { id: 's1', type: 'select', label: '切换店铺', selector: '#shop-picker', paramKey: 'shop', ms: 100 },
        { id: 's2', type: 'click_text', label: '切换区域', paramKey: 'region', ms: 100 },
        { id: 's3', type: 'fill', label: '输入SPU', selector: '#spu-input', paramKey: 'spu_id', ms: 80 },
        { id: 's4', type: 'click_text', label: '点击查询', matchText: '查询', ms: 100 },
        { id: 's5', type: 'click', label: '可选元素', selector: '#not-exist', optional: true, ms: 80 },
      ],
      { shop: 'Lakora Garden', region: '欧区', spu_id: '9957673282' },
      {
        querySelector: (sel) => Array.from(document.querySelectorAll(sel)),
        findByText: (txt) =>
          Array.from(document.querySelectorAll('button')).find((b) => b.textContent?.trim() === txt) || null,
        setInputValue: (el, val) => {
          ;(el as HTMLInputElement).value = val
          filledValue = val
          return true
        },
        selectDropdownOption: async (_el, val) => {
          selectedCalls.push(val)
          return { ok: true, detail: `已选 ${val}` }
        },
      },
    )

    expect(res.ok).toBe(true)
    expect(res.executedCount).toBe(4)
    expect(selectedCalls).toEqual(['Lakora Garden'])
    expect(filledValue).toBe('9957673282')
    expect(clicked).toEqual(['欧区', '查询'])
  })
})
