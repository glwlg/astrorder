import { describe, expect, it } from 'vitest'
import {
  applyRedaction,
  evaluateSnapshot,
  extractJsonPath,
  extractNumber,
  getQuietHoursReason,
  isLikelyAuthRedirect,
  isWithinQuietHours,
  looksLikeHtmlPayload,
  matchesUrlPattern,
  normalizeXhrValue,
  resolveRulePageUrl,
} from './engine'
import { createEmptyRule } from './presets'
import { DEFAULT_SETTINGS } from './storage'

describe('Web Sentinel Engine', () => {
  it('matches wildcard, regex, and substring URL patterns', () => {
    expect(matchesUrlPattern('https://oa.corp.com/workflow/todo?tab=1', 'https://oa.corp.com/workflow/*')).toBe(true)
    expect(matchesUrlPattern('https://oa.corp.com/workflow/todo', '/workflow\\/(todo|approve)/i')).toBe(true)
    expect(matchesUrlPattern('https://oa.corp.com/home', '*todo*')).toBe(false)
    expect(matchesUrlPattern('https://example.com/a', '*')).toBe(true)
  })

  it('extracts JSON paths including nested arrays and normalizes OA rows', () => {
    const payload = {
      code: 0,
      data: {
        total: 3,
        list: [
          { id: 1, title: '差旅报销', applicant: '张三' },
          { id: 2, title: '服务器采购', applicant: '李四' },
        ],
      },
    }
    expect(extractJsonPath(payload, 'data.total')).toBe(3)
    const list = extractJsonPath(payload, 'data.list')
    const norm = normalizeXhrValue(list, 'title,applicant')
    expect(norm.items).toEqual(['差旅报销 · 张三', '服务器采购 · 李四'])
  })

  it('computes baseline then Set Diff for newly added OA approvals', () => {
    const rule = createEmptyRule({
      captureMode: 'list',
      conditionType: 'list_added',
      ignoreFirstSnapshot: true,
    })

    // 1. First snapshot establishes baseline without false-positive trigger
    const first = evaluateSnapshot(
      rule,
      undefined,
      {
        ruleId: rule.id,
        source: 'dom',
        pageUrl: 'https://oa.corp.com/todo',
        pageTitle: '我的待办',
        text: '报销单A\n请假单B',
        items: ['报销单A', '请假单B'],
        fields: {},
        matchedCount: 2,
      },
      1000,
    )
    expect(first.isBaseline).toBe(true)
    expect(first.shouldTrigger).toBe(false)

    // 2. Identical snapshot does not trigger
    const same = evaluateSnapshot(
      rule,
      first.nextState,
      {
        ruleId: rule.id,
        source: 'dom',
        pageUrl: 'https://oa.corp.com/todo',
        pageTitle: '我的待办',
        text: '报销单A\n请假单B',
        items: ['报销单A', '请假单B'],
        fields: {},
        matchedCount: 2,
      },
      2000,
    )
    expect(same.shouldTrigger).toBe(false)

    // 3. New OA item arrives -> triggers with exact added_items diff
    const added = evaluateSnapshot(
      rule,
      same.nextState,
      {
        ruleId: rule.id,
        source: 'dom',
        pageUrl: 'https://oa.corp.com/todo',
        pageTitle: '我的待办',
        text: '报销单A\n请假单B\n采购单C（紧急）',
        items: ['报销单A', '请假单B', '采购单C（紧急）'],
        fields: {},
        matchedCount: 3,
      },
      3000,
    )
    expect(added.shouldTrigger).toBe(true)
    expect(added.diff.added_items).toEqual(['采购单C（紧急）'])
    expect(added.nextState.triggerCount).toBe(1)
  })

  it('triggers on numeric badge increase and ignores decrease', () => {
    const rule = createEmptyRule({
      captureMode: 'dom',
      conditionType: 'number_increased',
      ignoreFirstSnapshot: true,
    })
    const base = evaluateSnapshot(
      rule,
      undefined,
      {
        ruleId: rule.id,
        source: 'dom',
        pageUrl: 'https://oa.corp.com',
        pageTitle: 'OA',
        text: '待审批 (2)',
        items: ['待审批 (2)'],
        fields: {},
        matchedCount: 1,
      },
      1000,
    )
    expect(extractNumber('待审批 (2)')).toBe(2)

    const down = evaluateSnapshot(
      rule,
      base.nextState,
      {
        ruleId: rule.id,
        source: 'dom',
        pageUrl: 'https://oa.corp.com',
        pageTitle: 'OA',
        text: '待审批 (1)',
        items: ['待审批 (1)'],
        fields: {},
        matchedCount: 1,
      },
      2000,
    )
    expect(down.shouldTrigger).toBe(false)

    const up = evaluateSnapshot(
      rule,
      down.nextState,
      {
        ruleId: rule.id,
        source: 'dom',
        pageUrl: 'https://oa.corp.com',
        pageTitle: 'OA',
        text: '待审批 (4)',
        items: ['待审批 (4)'],
        fields: {},
        matchedCount: 1,
      },
      3000,
    )
    expect(up.shouldTrigger).toBe(true)
    expect(up.diff.numeric_delta).toBe(3)
  })

  it('applies redaction patterns safely', () => {
    const out = applyRedaction('申请人手机 13812345678 token=abc123xyz', [
      '\\b1[3-9]\\d{9}\\b',
      'token=\\S+',
    ])
    expect(out).toBe('申请人手机 [已脱敏] [已脱敏]')
  })

  it('respects overnight quiet hours and weekend workdaysOnly filter', () => {
    const overnight = {
      ...DEFAULT_SETTINGS,
      quietHoursEnabled: true,
      quietStart: '22:00',
      quietEnd: '08:30',
      workdaysOnly: true,
    }
    // Wednesday 23:15 -> quiet
    expect(isWithinQuietHours(new Date('2026-12-02T23:15:00'), overnight)).toBe(true)
    expect(getQuietHoursReason(new Date('2026-12-02T23:15:00'), overnight)).toContain('22:00–08:30')
    // Wednesday 10:00 -> active
    expect(isWithinQuietHours(new Date('2026-12-02T10:00:00'), overnight)).toBe(false)
    expect(getQuietHoursReason(new Date('2026-12-02T10:00:00'), overnight)).toBeNull()
    // Saturday 11:00 -> quiet because workdaysOnly
    expect(isWithinQuietHours(new Date('2026-12-05T11:00:00'), overnight)).toBe(true)
    expect(getQuietHoursReason(new Date('2026-12-05T11:00:00'), overnight)).toContain('仅工作日巡检')
  })

  it('detects SSO / login redirects cleanly', () => {
    expect(
      isLikelyAuthRedirect(
        'https://oa.corp.com/workflow/todo',
        'https://sso.corp.com/cas/login?service=oa',
        '企业单点登录',
        '',
      ),
    ).toBeTruthy()
    expect(
      isLikelyAuthRedirect(
        'https://oa.corp.com/workflow/todo',
        'https://oa.corp.com/workflow/todo',
        '待我审批 - 公司OA',
        '<div>审批列表</div>',
      ),
    ).toBeNull()
  })

  it('does NOT trigger list_added when pending count drops 5 -> 4 on DOM badge or whole OA card', () => {
    // Case A: User picked the single badge "待办 5" -> "待办 4" while conditionType is list_added
    const badgeRule = createEmptyRule({
      captureMode: 'dom',
      conditionType: 'list_added',
      ignoreFirstSnapshot: true,
    })
    const b1 = evaluateSnapshot(
      badgeRule,
      undefined,
      {
        ruleId: badgeRule.id,
        source: 'dom',
        pageUrl: 'http://10.10.10.32:8080/portal',
        pageTitle: 'OA',
        text: '待办 5',
        items: ['待办 5'],
        fields: {},
        matchedCount: 1,
      },
      1000,
    )
    const b2 = evaluateSnapshot(
      badgeRule,
      b1.nextState,
      {
        ruleId: badgeRule.id,
        source: 'dom',
        pageUrl: 'http://10.10.10.32:8080/portal',
        pageTitle: 'OA',
        text: '待办 4',
        items: ['待办 4'],
        fields: {},
        matchedCount: 1,
      },
      2000,
    )
    expect(b2.shouldTrigger).toBe(false)

    // Increasing 4 -> 5 SHOULD trigger
    const b3 = evaluateSnapshot(
      badgeRule,
      b2.nextState,
      {
        ruleId: badgeRule.id,
        source: 'dom',
        pageUrl: 'http://10.10.10.32:8080/portal',
        pageTitle: 'OA',
        text: '待办 5',
        items: ['待办 5'],
        fields: {},
        matchedCount: 1,
      },
      3000,
    )
    expect(b3.shouldTrigger).toBe(true)

    // Case B: User picked entire OA card containing header "待办 5" + 5 rows, then handled 1 -> "待办 4" + 4 rows
    const cardRule = createEmptyRule({
      captureMode: 'dom',
      conditionType: 'list_added',
      ignoreFirstSnapshot: true,
    })
    const c1 = evaluateSnapshot(
      cardRule,
      undefined,
      {
        ruleId: cardRule.id,
        source: 'dom',
        pageUrl: 'http://10.10.10.32:8080/portal',
        pageTitle: 'OA',
        text: '待办 5\n审批1\n审批2\n审批3\n审批4\n审批5',
        items: ['待办 5', '审批1', '审批2', '审批3', '审批4', '审批5'],
        fields: {},
        matchedCount: 1,
      },
      1000,
    )
    const c2 = evaluateSnapshot(
      cardRule,
      c1.nextState,
      {
        ruleId: cardRule.id,
        source: 'dom',
        pageUrl: 'http://10.10.10.32:8080/portal',
        pageTitle: 'OA',
        text: '待办 4\n审批1\n审批2\n审批3\n审批4',
        items: ['待办 4', '审批1', '审批2', '审批3', '审批4'],
        fields: {},
        matchedCount: 1,
      },
      2000,
    )
    expect(c2.shouldTrigger).toBe(false)
    expect(c2.diff.added_items).toBeUndefined()
  })

  it('ignores transient SPA reload empty state (5 rows -> empty -> 4 rows) without false alert', () => {
    const rule = createEmptyRule({
      captureMode: 'list',
      conditionType: 'list_added',
      ignoreFirstSnapshot: true,
    })
    const s1 = evaluateSnapshot(
      rule,
      undefined,
      {
        ruleId: rule.id,
        source: 'dom',
        pageUrl: 'http://10.10.10.32:8080/portal',
        pageTitle: 'OA',
        text: 'A\nB\nC\nD\nE',
        items: ['A', 'B', 'C', 'D', 'E'],
        fields: {},
        matchedCount: 5,
      },
      1000,
    )
    // Transient empty list during SPA re-fetch
    const s2 = evaluateSnapshot(
      rule,
      s1.nextState,
      {
        ruleId: rule.id,
        source: 'dom',
        pageUrl: 'http://10.10.10.32:8080/portal',
        pageTitle: 'OA',
        text: '',
        items: [],
        fields: {},
        matchedCount: 0,
      },
      1500,
    )
    expect(s2.shouldTrigger).toBe(false)

    // Reloaded with 4 remaining items -> must compare against preserved 5-item baseline, NO alert!
    const s3 = evaluateSnapshot(
      rule,
      s2.nextState,
      {
        ruleId: rule.id,
        source: 'dom',
        pageUrl: 'http://10.10.10.32:8080/portal',
        pageTitle: 'OA',
        text: 'A\nB\nC\nD',
        items: ['A', 'B', 'C', 'D'],
        fields: {},
        matchedCount: 4,
      },
      2200,
    )
    expect(s3.shouldTrigger).toBe(false)
  })

  it('detects HTML responses vs JSON payloads and preserves recorded XHR replay metadata', () => {
    expect(looksLikeHtmlPayload('<!doctype html><html><body>OA Portal</body></html>')).toBe(true)
    expect(looksLikeHtmlPayload('  <HTML><head></head></html>')).toBe(true)
    expect(looksLikeHtmlPayload('{"data":{"data0":{"data":{"content":[]}}}}')).toBe(false)
    expect(looksLikeHtmlPayload('[{"title":"审批单"}]')).toBe(false)

    const rule = createEmptyRule({
      captureMode: 'xhr',
      conditionType: 'list_added',
      ignoreFirstSnapshot: true,
    })
    const reqMeta = {
      url: 'http://10.10.10.32:8080/guolian-v8/service/ctp-affair/graphql?ctpAffair',
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: '{"query":"{ todo }"}',
      capturedAt: 1000,
    }
    const r1 = evaluateSnapshot(
      rule,
      { triggerCount: 0, lastStatus: 'error', lastError: 'old error', lastRefreshedAt: 900 },
      {
        ruleId: rule.id,
        source: 'xhr',
        pageUrl: 'http://10.10.10.32:8080/guolian-v8/main/portal',
        pageTitle: '门户中心',
        text: '待办A\n待办B',
        items: ['待办A', '待办B'],
        fields: { api_url: reqMeta.url },
        matchedCount: 2,
        xhrRequest: reqMeta,
      },
      1000,
    )
    expect(r1.nextState.lastError).toBeUndefined()
    expect(r1.nextState.lastXhrRequest).toEqual(reqMeta)
    expect(r1.nextState.lastRefreshedAt).toBe(900)

    // Subsequent snapshot without xhrRequest preserves previously recorded blueprint
    const r2 = evaluateSnapshot(
      rule,
      r1.nextState,
      {
        ruleId: rule.id,
        source: 'scheduled',
        pageUrl: 'http://10.10.10.32:8080/guolian-v8/main/portal',
        pageTitle: '门户中心',
        text: '待办A\n待办B\n待办C',
        items: ['待办A', '待办B', '待办C'],
        fields: {},
        matchedCount: 3,
      },
      2000,
    )
    expect(r2.shouldTrigger).toBe(true)
    expect(r2.nextState.lastXhrRequest).toEqual(reqMeta)
    expect(r2.nextState.lastRefreshedAt).toBe(900)
  })

  it('resolves effective webpage URL instead of XHR API endpoint for notifications and logs', () => {
    const apiUrl =
      'http://10.10.10.32:8080/guolian-v8/service/ctp-affair/graphql?ctpAffairAffairCenterAffairSelectionInfoByConditionDataPost'
    const portalUrl = 'http://10.10.10.32:8080/guolian-v8/main/portal'

    // 1. Background SW replay passes API resp.url -> must resolve to rule.urlPattern (effective page URL)
    const oaRule = createEmptyRule({
      captureMode: 'xhr',
      urlPattern: portalUrl,
      targetUrl: '',
      xhrUrlPattern: '/guolian-v8/service/ctp-affair/graphql',
      xhrMethod: 'POST',
    })
    expect(resolveRulePageUrl(oaRule, apiUrl, apiUrl)).toBe(portalUrl)
    expect(resolveRulePageUrl(oaRule, undefined, apiUrl)).toBe(portalUrl)

    // 2. Even if targetUrl accidentally holds the API URL, urlPattern wins
    const badTargetRule = createEmptyRule({
      captureMode: 'xhr',
      urlPattern: portalUrl,
      targetUrl: apiUrl,
      xhrUrlPattern: '/guolian-v8/service/ct',
    })
    expect(resolveRulePageUrl(badTargetRule, apiUrl, apiUrl)).toBe(portalUrl)

    // 3. When live tab is open at a sub-route of portal, keep the live tab URL
    const livePortalUrl = `${portalUrl}#/todo`
    expect(resolveRulePageUrl(oaRule, livePortalUrl, apiUrl)).toBe(livePortalUrl)

    // 4. Wildcard urlPattern prefers specific matching non-API targetUrl, or strips wildcard cleanly
    const wildcardWithTarget = createEmptyRule({
      captureMode: 'xhr',
      urlPattern: 'http://10.10.10.32:8080/guolian-v8/main/*',
      targetUrl: 'http://10.10.10.32:8080/guolian-v8/main/portal?tab=todo',
      xhrUrlPattern: '/guolian-v8/service/ct',
    })
    expect(resolveRulePageUrl(wildcardWithTarget, apiUrl, apiUrl)).toBe(
      'http://10.10.10.32:8080/guolian-v8/main/portal?tab=todo',
    )

    const wildcardNoTarget = createEmptyRule({
      captureMode: 'xhr',
      urlPattern: 'http://10.10.10.32:8080/guolian-v8/main/*',
      targetUrl: '',
      xhrUrlPattern: '/guolian-v8/service/ct',
    })
    expect(resolveRulePageUrl(wildcardNoTarget, apiUrl, apiUrl)).toBe('http://10.10.10.32:8080/guolian-v8/main/')

    // 5. Pure direct GET JSON API rule with no webpage configured falls back to targetUrl
    const pureApiRule = createEmptyRule({
      captureMode: 'xhr',
      urlPattern: '*',
      targetUrl: 'https://api.example.com/status.json',
      xhrUrlPattern: '/status.json',
      xhrMethod: 'GET',
    })
    expect(resolveRulePageUrl(pureApiRule, undefined, 'https://api.example.com/status.json')).toBe(
      'https://api.example.com/status.json',
    )
  })
})
