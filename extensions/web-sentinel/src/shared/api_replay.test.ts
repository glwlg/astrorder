import { describe, expect, it } from 'vitest'
import {
  buildReplayRequest,
  buildSmartXhrUrlPattern,
  detectPaginationParam,
  extractApiRows,
  extractApiScalarFields,
  extractArrayCandidates,
  inspectJsonForMonitor,
} from './api_replay'

describe('api_replay protocol analysis & replay engine', () => {
  it('extracts nested array candidates ordered by richness', () => {
    const payload = {
      code: 0,
      meta: { tags: ['a', 'b'] },
      data: {
        filters: [{ id: 1 }, { id: 2 }],
        items: [
          { title: 'RTX 4090', price: 12999, shop: '旗舰店', sales: '500+' },
          { title: 'RTX 4080S', price: 8299, shop: '自营店', sales: '1000+' },
          { title: 'RX 7900 XT', price: 5499, shop: '官方店', sales: '800+' },
        ],
      },
    }
    const candidates = extractArrayCandidates(payload)
    expect(candidates.length).toBeGreaterThan(0)
    expect(candidates[0].path).toBe('data.items')
    expect(candidates[0].count).toBe(3)
    expect(candidates[0].sampleKeys).toContain('price')
  })

  it('detects query and JSON POST pagination parameters accurately', () => {
    const q = detectPaginationParam('https://shop.example/api/search?kw=gpu&pageNum=2&pageSize=20', 'GET')
    expect(q).toEqual({
      location: 'query',
      name: 'pageNum',
      currentValue: 2,
      step: 1,
    })

    const post = detectPaginationParam(
      'https://oa.internal/api/todo/query',
      'POST',
      JSON.stringify({ filter: { status: 'open' }, pager: { offset: 40 }, limit: 20 }),
    )
    expect(post).toEqual({
      location: 'body_json',
      name: 'pager.offset',
      currentValue: 40,
      step: 20,
    })
  })

  it('builds replay requests for query and nested JSON bodies', () => {
    const req1 = buildReplayRequest(
      {
        enabled: true,
        urlTemplate: 'https://shop.example/api/search?kw=gpu&page=1',
        method: 'GET',
        pageParamLocation: 'query',
        pageParamName: 'page',
        startPage: 1,
        pageStep: 1,
        arrayPath: 'data.items',
        fieldMap: [],
      },
      3,
    )
    expect(req1.url).toBe('https://shop.example/api/search?kw=gpu&page=3')

    const req2 = buildReplayRequest(
      {
        enabled: true,
        urlTemplate: 'https://oa.internal/api/list',
        method: 'POST',
        bodyTemplate: JSON.stringify({ pager: { offset: 0 }, limit: 20 }),
        pageParamLocation: 'body_json',
        pageParamName: 'pager.offset',
        startPage: 0,
        pageStep: 20,
        arrayPath: 'data.rows',
        fieldMap: [],
      },
      4,
    )
    expect(JSON.parse(req2.body || '{}').pager.offset).toBe(60)
  })

  it('extracts structured rows from nested JSON paths', () => {
    const payload = {
      data: {
        list: [
          { title: '商品A', pricing: { sale: 199 }, shop: { name: '店A' } },
          { title: '商品B', pricing: { sale: 299 }, shop: { name: '店B' } },
        ],
      },
    }
    const rows = extractApiRows(payload, 'data.list', [
      { name: '标题', jsonPath: 'title' },
      { name: '价格', jsonPath: 'pricing.sale' },
      { name: '店铺', jsonPath: 'shop.name' },
    ])
    expect(rows).toEqual([
      { 标题: '商品A', 价格: '199', 店铺: '店A' },
      { 标题: '商品B', 价格: '299', 店铺: '店B' },
    ])
  })

  it('deeply inspects enterprise GraphQL JSON for monitor picker (depth >= 5, single item, nested fields, scalars)', () => {
    const oaGraphql = {
      code: 0,
      data: {
        data0: {
          data: {
            total: 1,
            content: {
              affairList: [
                {
                  id: '13392',
                  title: '可信数据空间技术要求',
                  creator: { name: '郭路伟' },
                  createDate: '2026-12-02 16:19',
                },
              ],
            },
          },
        },
      },
    }
    const inspected = inspectJsonForMonitor(oaGraphql)
    expect(inspected.arrayCandidates.length).toBe(1)
    expect(inspected.arrayCandidates[0].path).toBe('data.data0.data.content.affairList')
    expect(inspected.arrayCandidates[0].count).toBe(1)
    expect(inspected.arrayCandidates[0].fields[0].key).toBe('title')
    expect(inspected.arrayCandidates[0].fields.some((f) => f.key === 'creator.name' && f.sample === '郭路伟')).toBe(
      true,
    )
    expect(inspected.scalarCandidates.some((s) => s.path === 'data.data0.data.total' && s.value === '1')).toBe(true)
  })

  it('builds resilient XHR URL patterns preserving GraphQL operation names and stripping volatile timestamps', () => {
    expect(
      buildSmartXhrUrlPattern(
        'http://10.10.10.32:8080/guolian-v8/service/ctp-affair/graphql?ctpAffairAffairCenterAffairSelectionInfoByConditionDataPost',
      ),
    ).toBe('/guolian-v8/service/ctp-affair/graphql?ctpAffairAffairCenterAffairSelectionInfoByConditionDataPost')

    expect(
      buildSmartXhrUrlPattern('https://oa.corp.com/api/workflow/todo?type=pending&_t=1733123456&page=1'),
    ).toBe('/api/workflow/todo*type=pending*')
  })

  it('interpolates runtime params and row fields safely in URL query, headers, and JSON body', () => {
    const req = buildReplayRequest(
      {
        enabled: true,
        urlTemplate: 'https://portal.example.com/api/metrics/detail?region={{param.region}}&page={{page}}',
        method: 'POST',
        headers: { 'x-account-name': '{{account}}' },
        bodyTemplate: '{"itemIds": ["{{item_id}}"], "siteId": {{row.siteId}}, "note": "{{row.title}}", "pageNo": 1}',
        pageParamLocation: 'body_json',
        pageParamName: 'pageNo',
        startPage: 1,
        pageStep: 1,
        arrayPath: 'result.dailyList',
        fieldMap: [],
      },
      2,
      {
        params: { account: 'Demo Account', region: '区域A', item_id: 'ITEM-1001' },
        row: { siteId: '49', title: '示例"条目"' },
      },
    )
    expect(req.url).toBe(
      `https://portal.example.com/api/metrics/detail?region=${encodeURIComponent('区域A')}&page=2`,
    )
    expect(req.headers['x-account-name']).toBe('Demo Account')
    const parsed = JSON.parse(req.body || '{}')
    expect(parsed).toEqual({
      itemIds: ['ITEM-1001'],
      siteId: 49,
      note: '示例"条目"',
      pageNo: 2,
    })

    const scalar = extractApiScalarFields(
      { result: { itemName: '示例条目A', exposure: 6123 } },
      [
        { name: '名称', jsonPath: 'result.itemName' },
        { name: '曝光', jsonPath: 'result.exposure' },
      ],
    )
    expect(scalar).toEqual({ 名称: '示例条目A', 曝光: '6123' })
  })
})
