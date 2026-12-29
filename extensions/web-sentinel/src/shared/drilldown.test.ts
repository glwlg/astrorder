import { describe, expect, it } from 'vitest'
import {
  AUTH_EXPIRED_ERROR,
  buildItemMetaMap,
  buildRuleCatalog,
  checkActionAuthExpired,
  clampRefreshIntervalMin,
  cleanFallbackListFields,
  collectPreFlightSelectors,
  computeDetailContentHash,
  computeDetailRetryDelayMs,
  computeStableItemId,
  createEmptyActionStep,
  createEmptyActionTemplate,
  createEmptyDrilldownField,
  createEmptyDrilldownProfile,
  createEmptyDrilldownSubField,
  evaluateRefreshedDetailCandidate,
  extractPopulatedFieldKeys,
  extractStepVarsFromValue,
  extractXhrItemRecords,
  FAILED_DETAIL_RETRY_MS,
  formatCompositeListRows,
  interpolateDetailUrlTemplate,
  interpolateStepTemplate,
  isDirectDetailUrl,
  isLikelyIntermediateRedirectUrl,
  isPortalListUrl,
  isSameHostUrl,
  isTabCreatedByTarget,
  matchDrilldownProfile,
  normalizeMultilineDetailText,
  parseExecuteActionPayload,
  renderApiReplaySpec,
  resolveExecutableSteps,
  resolveItemDetailUrl,
  resolveRemovedItems,
  SELECTOR_NOT_FOUND_ERROR,
  serializeActionStep,
  shouldWatchPendingCreatedTab,
  validateExtractedDetailResult,
  validatePreFlightSelectors,
} from './drilldown'
import { normalizeXhrValue, redactSnapshot } from './engine'
import { createEmptyRule } from './presets'

describe('Web Sentinel Multi-Type Drilldown, Catalog & Safe Action Execution', () => {
  it('routes multi-type portal items to the matching drilldown profile with linkField & catch-all fallback', () => {
    const catchAll = createEmptyDrilldownProfile({
      id: 'sub_default',
      name: '通用详情',
      autoExtractBody: true,
    })
    const financeProfile = createEmptyDrilldownProfile({
      id: 'sub_finance',
      name: '财务报销审批',
      matchField: 'system',
      matchFieldPattern: '财务|费控',
      linkField: 'openPath',
      matchUrlPattern: '*/finance/claim/*',
      detailMode: 'tab',
    })
    const itsmProfile = createEmptyDrilldownProfile({
      id: 'sub_itsm',
      name: 'IT 工单',
      matchUrlPattern: 'https://itsm.corp.com/ticket/*',
      detailMode: 'fetch',
    })
    const hrKeywordProfile = createEmptyDrilldownProfile({
      id: 'sub_hr',
      name: '人事请假',
      matchKeyword: '请假|调休|年假',
      detailMode: 'tab',
    })

    // Catch-all intentionally placed FIRST to verify specific profiles still win!
    const profiles = [catchAll, financeProfile, itsmProfile, hrKeywordProfile]

    // 1. Matches finance via matchField + custom linkField resolved against pageUrl + matchUrlPattern (AND)
    const mFinance = matchDrilldownProfile(profiles, {
      itemText: '差旅报销单 #8821 · 张三',
      fields: { system: '财务费控系统', openPath: '/finance/claim/8821' },
      pageUrl: 'https://portal.corp.com/todo',
    })
    expect(mFinance?.profile.id).toBe('sub_finance')
    expect(mFinance?.resolvedDetailUrl).toBe('https://portal.corp.com/finance/claim/8821')

    // 2. AND semantics: system matches finance, but URL does NOT match */finance/claim/* -> falls back to catch-all
    const mFinanceMismatchUrl = matchDrilldownProfile(profiles, {
      itemText: '资产领用 #102',
      fields: { system: '财务费控系统', openPath: '/asset/102' },
      pageUrl: 'https://portal.corp.com/todo',
    })
    expect(mFinanceMismatchUrl?.profile.id).toBe('sub_default')

    // 3. Matches IT ticket via detailUrl wildcard
    const mItsm = matchDrilldownProfile(profiles, {
      itemText: '开通 VPN 权限',
      detailUrl: 'https://itsm.corp.com/ticket/9910',
      fields: {},
      pageUrl: 'https://portal.corp.com/todo',
    })
    expect(mItsm?.profile.id).toBe('sub_itsm')
    expect(mItsm?.resolvedDetailUrl).toBe('https://itsm.corp.com/ticket/9910')

    // 4. Matches HR via pipe-separated matchKeyword
    const mHr = matchDrilldownProfile(profiles, {
      itemText: '李四提交了年假申请（3天）',
      fields: {},
    })
    expect(mHr?.profile.id).toBe('sub_hr')

    // 5. Unmatched item without catch-all returns null
    const noMatch = matchDrilldownProfile([financeProfile, itsmProfile], {
      itemText: '行政通知',
      fields: { system: '行政' },
    })
    expect(noMatch).toBeNull()
  })

  it('extracts XHR item records aligned 1:1 with normalizeXhrValue and resolves relative detail links', () => {
    const rawList = [
      {
        affairId: 'AF-1001',
        title: 'GPU 服务器采购申请',
        applicant: '王五',
        meta: { dept: '研发中心' },
        pcUrl: '/oa/detail/AF-1001',
      },
      {
        affairId: 'AF-1002',
        title: '出差报销单',
        applicant: '赵六',
        pcUrl: 'https://fin.corp.com/claim/2002',
      },
    ]

    const norm = normalizeXhrValue(rawList, 'title,applicant')
    const records = extractXhrItemRecords(rawList, 'title,applicant', 'https://oa.corp.com/portal/index')

    expect(records).toHaveLength(2)
    expect(records.map((r) => r.text)).toEqual(norm.items)
    expect(records[0].title).toBe('GPU 服务器采购申请')
    expect(records[0].detailUrl).toBe('https://oa.corp.com/oa/detail/AF-1001')
    expect(records[0].fields['meta.dept']).toBe('研发中心')
    expect(records[0].fields.affairId).toBe('AF-1001')
    expect(records[1].detailUrl).toBe('https://fin.corp.com/claim/2002')
    expect(resolveItemDetailUrl(records[0], 'pcUrl', 'https://oa.corp.com/portal/index')).toBe(
      'https://oa.corp.com/oa/detail/AF-1001',
    )
  })

  it('computes deterministic item_id and preserves exact IDs for auto-reconciliation on removal', () => {
    const ruleId = 'rule_oa_inbox'
    const id1 = computeStableItemId(ruleId, {
      text: '采购审批 · 王五',
      detailUrl: 'https://oa.corp.com/item/42',
      fields: { affairId: 'AF-42' },
    })
    const id1Again = computeStableItemId(ruleId, {
      text: '采购审批 · 王五（状态微调）',
      detailUrl: 'https://oa.corp.com/item/42',
      fields: { affairId: 'AF-42' },
    })
    expect(id1).toMatch(/^wsi_[0-9a-f]{16}$/)
    expect(id1).toBe(id1Again)

    // Different rules produce distinct item IDs even for identical text
    const otherRuleId = computeStableItemId('rule_other', {
      text: '采购审批 · 王五',
      fields: { affairId: 'AF-42' },
    })
    expect(otherRuleId).not.toBe(id1)

    // Tick 1: baseline with 2 items including XHR affairId metadata
    const meta1 = buildItemMetaMap(
      ruleId,
      ['采购审批 · 王五', '报销单 · 赵六'],
      [
        {
          text: '采购审批 · 王五',
          title: '采购审批',
          detailUrl: 'https://oa.corp.com/item/42',
          fields: { affairId: 'AF-42' },
        },
        {
          text: '报销单 · 赵六',
          title: '报销单',
          detailUrl: 'https://fin.corp.com/claim/7',
          fields: {},
        },
      ],
    )
    expect(meta1['采购审批 · 王五'].itemId).toBe(id1)

    // Tick 2: item 1 survives even if itemRecords omitted; keeps exact same itemId
    const meta2 = buildItemMetaMap(ruleId, ['采购审批 · 王五'], undefined, meta1)
    expect(meta2['采购审批 · 王五'].itemId).toBe(id1)

    // Tick 2 removal: item 2 disappeared -> exact ID and clean title recovered from prevMeta
    const removed = resolveRemovedItems(ruleId, ['报销单 · 赵六', '历史未记录条'], meta1)
    expect(removed.removed_item_ids).toEqual([
      meta1['报销单 · 赵六'].itemId,
      computeStableItemId(ruleId, { text: '历史未记录条' }),
    ])
    expect(removed.removed_item_titles).toEqual(['报销单', '历史未记录条'])
  })

  it('serializes WatchRule catalog strictly matching the Go backend JSON contract', () => {
    const approveAction = createEmptyActionTemplate({
      id: 'act_approve',
      label: '同意',
      kind: 'dom_steps',
      style: 'primary',
      high_risk: false,
      supports_input: true,
      requires_input: false,
      input_selector: 'textarea#opinion',
      default_input: '同意',
      input_placeholder: '请输入审批意见',
      steps: [
        createEmptyActionStep({
          type: 'fill',
          selector: 'textarea#opinion',
          value_from: 'user_input',
          optional: false,
        }),
        createEmptyActionStep({
          type: 'click',
          selector: 'button.btn-approve',
          optional: false,
        }),
        createEmptyActionStep({ type: 'wait', ms: 400 }),
        createEmptyActionStep({
          type: 'click',
          selector: '.ant-modal-confirm-btns .ant-btn-primary',
          optional: true,
        }),
      ],
    })

    const apiRejectAction = createEmptyActionTemplate({
      id: 'act_reject_api',
      label: '接口驳回',
      kind: 'api_replay',
      style: 'danger',
      high_risk: true,
      supports_input: true,
      requires_input: true,
      input_placeholder: '请说明驳回原因',
      steps: [],
      api_replay: {
        url: 'https://oa.corp.com/api/reject',
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body_template: '{"reason": "{{user_input}}"}',
      },
    })

    const profile = createEmptyDrilldownProfile({
      id: 'sub_oa_expense',
      name: '费用报销',
      matchUrlPattern: '*/expense/*',
      matchKeyword: '报销',
      matchField: 'category',
      matchFieldPattern: 'finance',
      detailMode: 'tab',
      linkField: 'pcUrl',
      clickTargetSelector: '',
      autoExtractBody: true,
      fields: [
        createEmptyDrilldownField({
          name: '报销金额',
          selector: '.amount-val',
          extractType: 'price',
          attrName: '',
        }),
      ],
      actions: [approveAction, apiRejectAction],
    })

    const rule = createEmptyRule({
      id: 'rule_portal_1',
      name: '统一门户待办',
      enabled: true,
      urlPattern: 'https://portal.corp.com/inbox*',
      targetUrl: 'https://portal.corp.com/inbox',
      captureMode: 'xhr',
      authRedirectPatterns: 'cas/login,sso',
      drilldownProfiles: [profile],
      updatedAt: '2026-12-09T06:00:00Z',
    })

    const catalog = buildRuleCatalog([rule])
    expect(catalog).toHaveLength(1)

    const entry = catalog[0]
    expect(entry).toEqual({
      id: 'rule_portal_1',
      name: '统一门户待办',
      enabled: true,
      url_pattern: 'https://portal.corp.com/inbox*',
      target_url: 'https://portal.corp.com/inbox',
      capture_mode: 'xhr',
      auth_redirect_patterns: 'cas/login,sso',
      updated_at: '2026-12-09T06:00:00Z',
      subtypes: [
        {
          id: 'sub_oa_expense',
          name: '费用报销',
          match_url_pattern: '*/expense/*',
          match_keyword: '报销',
          match_field: 'category',
          match_field_pattern: 'finance',
          detail_mode: 'tab',
          link_field: 'pcUrl',
          click_target_selector: '',
          auto_extract_body: true,
          fields: [
            {
              name: '报销金额',
              selector: '.amount-val',
              extract_type: 'price',
              attr_name: '',
            },
          ],
          actions: [
            {
              id: 'act_approve',
              label: '同意',
              kind: 'dom_steps',
              style: 'primary',
              high_risk: false,
              supports_input: true,
              requires_input: false,
              input_selector: 'textarea#opinion',
              default_input: '同意',
              input_placeholder: '请输入审批意见',
              steps: [
                {
                  type: 'fill',
                  selector: 'textarea#opinion',
                  value_from: 'user_input',
                  optional: false,
                },
                {
                  type: 'click',
                  selector: 'button.btn-approve',
                  optional: false,
                },
                {
                  type: 'wait',
                  ms: 400,
                  optional: false,
                },
                {
                  type: 'click',
                  selector: '.ant-modal-confirm-btns .ant-btn-primary',
                  optional: true,
                },
              ],
            },
            {
              id: 'act_reject_api',
              label: '接口驳回',
              kind: 'api_replay',
              style: 'danger',
              high_risk: true,
              supports_input: true,
              requires_input: true,
              input_selector: '',
              default_input: '',
              input_placeholder: '请说明驳回原因',
              steps: [],
              api_replay: {
                url: 'https://oa.corp.com/api/reject',
                method: 'POST',
                headers: { 'Content-Type': 'application/json' },
                body_template: '{"reason": "{{user_input}}"}',
              },
            },
          ],
        },
      ],
    })
  })

  it('validates execute_action payloads, required inputs, and pre-flight non-optional selectors strictly', () => {
    // 1. Missing required input aborts safely before touching any tab
    const missingInput = parseExecuteActionPayload({
      rule_id: 'r1',
      detail_url: 'https://oa.corp.com/doc/1',
      action: {
        id: 'a1',
        label: '驳回',
        kind: 'dom_steps',
        requires_input: true,
        supports_input: true,
        input_selector: '#reason',
        steps: [{ type: 'click', selector: '#reject-btn' }],
      },
      user_input: '   ',
    })
    expect(missingInput.ok).toBe(false)
    if (!missingInput.ok) {
      expect(missingInput.error_code).toBe('input_required')
    }

    // 2. Auto-prepends fill step from input_selector when steps lack explicit fill
    const withInput = parseExecuteActionPayload({
      rule_id: 'r1',
      detail_url: 'https://oa.corp.com/doc/1',
      action: {
        id: 'a1',
        label: '驳回',
        kind: 'dom_steps',
        requires_input: true,
        supports_input: true,
        input_selector: '#reason',
        steps: [
          { type: 'click', selector: '#reject-btn', optional: false },
          { type: 'wait', ms: 400 },
          { type: 'click', selector: '.confirm-ok', optional: true },
        ],
      },
      user_input: '发票金额不符',
    })
    expect(withInput.ok).toBe(true)
    if (withInput.ok) {
      const steps = resolveExecutableSteps(withInput.payload.action, withInput.effectiveInput)
      expect(steps).toHaveLength(4)
      expect(steps[0]).toMatchObject({ type: 'fill', selector: '#reason', optional: false })

      // Only non-optional fill/click steps are checked pre-flight (NOT wait, NOT optional modal confirm!)
      const preSelectors = collectPreFlightSelectors(steps)
      expect(preSelectors.map((s) => s.selector)).toEqual(['#reason', '#reject-btn'])

      // Missing non-optional selector aborts safely with exact error_code & message!
      const failed = validatePreFlightSelectors(steps, (sel) => sel === '#reason')
      expect(failed.ok).toBe(false)
      if (!failed.ok) {
        expect(failed.error_code).toBe('selector_not_found')
        expect(failed.missing_selector).toBe('#reject-btn')
        expect(failed.error).toBe(SELECTOR_NOT_FOUND_ERROR)
      }

      // Present non-optional selectors pass even though optional .confirm-ok is NOT in DOM yet!
      const passed = validatePreFlightSelectors(
        steps,
        (sel) => sel === '#reason' || sel === '#reject-btn',
      )
      expect(passed).toEqual({ ok: true, checkedCount: 2 })
    }
  })

  it('renders api_replay templates with {{user_input}} substitution and JSON string escaping', () => {
    const rendered = renderApiReplaySpec(
      {
        url: 'https://oa.corp.com/api/approve?id={{item_id}}',
        method: 'post',
        headers: {
          'Content-Type': 'application/json',
          'X-Item': '{{item_id}}',
        },
        body_template: '{"comment":"{{user_input}}","title":"{{item_title}}"}',
      },
      {
        user_input: '同意，注意"发票"\n需附清单',
        item_id: 'DOC-99',
        item_title: '差旅报销',
      },
    )

    expect(rendered.url).toBe('https://oa.corp.com/api/approve?id=DOC-99')
    expect(rendered.method).toBe('POST')
    expect(rendered.headers['X-Item']).toBe('DOC-99')
    expect(JSON.parse(rendered.body || '{}')).toEqual({
      comment: '同意，注意"发票"\n需附清单',
      title: '差旅报销',
    })
  })

  it('detects expired auth state via redirect, login form, or reused login tab before executing actions', () => {
    expect(
      checkActionAuthExpired(
        'https://oa.corp.com/doc/123',
        'https://sso.corp.com/cas/login?next=/doc/123',
        '统一认证',
        '',
        'cas/login,sso',
      ),
    ).toBeTruthy()

    // Reused tab with empty requestedUrl already sitting on /signin
    expect(
      checkActionAuthExpired('', 'https://oa.corp.com/signin', 'OA Portal', '', 'login,signin'),
    ).toBeTruthy()

    // Password form rendered inline on same URL
    expect(
      checkActionAuthExpired(
        'https://oa.corp.com/doc/123',
        'https://oa.corp.com/doc/123',
        'OA Portal',
        '<input type="password"> 请先登录系统',
      ),
    ).toBeTruthy()

    // Authenticated detail page passes cleanly
    expect(
      checkActionAuthExpired(
        'https://oa.corp.com/doc/123',
        'https://oa.corp.com/doc/123',
        '差旅报销单 - 公司OA',
        '申请人：张三 金额：1200元',
      ),
    ).toBeNull()

    expect(AUTH_EXPIRED_ERROR).toBe('目标页面登录已过期，请先重新登录后重试')
  })

  it('keeps snapshot.items and snapshot.itemRecords aligned after redaction while preserving detailUrl', () => {
    const snap = redactSnapshot(
      {
        ruleId: 'r1',
        source: 'dom',
        pageUrl: 'https://oa.corp.com/todo',
        pageTitle: '待办',
        text: '报销单 手机13812345678',
        items: ['报销单 手机13812345678'],
        itemRecords: [
          {
            text: '报销单 手机13812345678',
            title: '报销单 13812345678',
            detailUrl: 'https://oa.corp.com/doc/55',
            fields: { phone: '13812345678', dept: '财务' },
          },
        ],
        fields: { phone: '13812345678' },
        matchedCount: 1,
      },
      ['\\b1[3-9]\\d{9}\\b'],
    )

    expect(snap.items[0]).toBe('报销单 手机[已脱敏]')
    expect(snap.itemRecords?.[0].text).toBe(snap.items[0])
    expect(snap.itemRecords?.[0].title).toBe('报销单 [已脱敏]')
    expect(snap.itemRecords?.[0].fields.phone).toBe('[已脱敏]')
    expect(snap.itemRecords?.[0].detailUrl).toBe('https://oa.corp.com/doc/55')
  })

  it('interpolates detailUrlTemplate from XHR fields and serializes detail_url_template in catalog when present', () => {
    const templateProfile = createEmptyDrilldownProfile({
      id: 'sub_seeyon_tmpl',
      name: 'Seeyon 协同审批',
      matchUrlPattern: '*/collaboration/summary*',
      detailUrlTemplate: '/seeyon/collaboration/summary?affairId={{id}}&objectId={{objectId}}',
      detailMode: 'tab',
    })
    const catchAllTemplate = createEmptyDrilldownProfile({
      id: 'sub_fallback_tmpl',
      name: '通用模板分型',
      detailUrlTemplate: 'http://10.10.10.32:8080/oa/view?id={{id}}&title={{title}}',
      detailMode: 'tab',
    })

    // 1. Relative template resolves against portal pageUrl and matches matchUrlPattern
    const matched = matchDrilldownProfile([catchAllTemplate, templateProfile], {
      itemText: '年度预算审批单',
      title: '年度预算审批单',
      fields: {
        id: '88291033',
        objectId: '99102033',
        appName: '协同',
      },
      pageUrl: 'http://10.10.10.32:8080/guolian-v8/main/portal',
    })
    expect(matched?.profile.id).toBe('sub_seeyon_tmpl')
    expect(matched?.resolvedDetailUrl).toBe(
      'http://10.10.10.32:8080/seeyon/collaboration/summary?affairId=88291033&objectId=99102033',
    )

    // 2. Missing referenced placeholder returns empty string instead of broken partial URL
    expect(
      interpolateDetailUrlTemplate('/seeyon/detail?affairId={{id}}&obj={{objectId}}', {
        itemText: '缺少字段条目',
        fields: { id: '88291033' },
        pageUrl: 'http://10.10.10.32:8080/guolian-v8/main/portal',
      }),
    ).toBe('')

    // 3. Direct detailUrl / linkField still takes precedence over detailUrlTemplate
    const directWin = matchDrilldownProfile([catchAllTemplate], {
      itemText: '带直链条目',
      detailUrl: 'http://10.10.10.32:8080/direct/item/7',
      fields: { id: '7' },
      pageUrl: 'http://10.10.10.32:8080/guolian-v8/main/portal',
    })
    expect(directWin?.resolvedDetailUrl).toBe('http://10.10.10.32:8080/direct/item/7')

    // 4. Catalog includes detail_url_template only when non-empty
    const ruleWithTemplate = createEmptyRule({
      id: 'rule_seeyon',
      name: '待审批接口监听',
      captureMode: 'xhr',
      drilldownProfiles: [templateProfile],
    })
    const catalog = buildRuleCatalog([ruleWithTemplate])
    expect(catalog[0].subtypes[0].detail_url_template).toBe(
      '/seeyon/collaboration/summary?affairId={{id}}&objectId={{objectId}}',
    )
  })

  it('cleanFallbackListFields prioritizes drilled detail fields, strips internal GraphQL noise, and maps displayname fields cleanly', () => {
    const rawGraphqlFields: Record<string, string> = {
      id: '-79128371928371923',
      objectId: '88271625142312312',
      templateId: '551423123123',
      receiveAccountId: '100001234567890',
      affairRead: 'false',
      attachment: 'false',
      g_l_index: '0',
      dealTime: '0',
      importance: '1',
      objectState: '0',
      top: 'false',
      workflow: 'true',
      subState: '11',
      __typename: 'CtpAffair',
      title: '关于采购GPU服务器的请示',
      appName: '协同',
      subAppName: '表单流程',
      'startMemberId___displayname.id': '1234567890123',
      'startMemberId___displayname.name': '张三',
      'startMemberId___displayname.type': 'Member',
      'startDepartmentId___displayname.name': '信息科技部',
      'customOwnerId___displayname.name': '李四',
    }
    const drilledFields: Record<string, string> = {
      采购金额: '128,000.00',
      审批事由: 'AI 算力集群扩容',
      发起人: '张三（详情页）',
    }

    // With drilled fields: drilled fields come FIRST, noisy GraphQL columns stripped, displaynames mapped cleanly
    const merged = cleanFallbackListFields(rawGraphqlFields, drilledFields)
    expect(Object.keys(merged).slice(0, 3)).toEqual(['采购金额', '审批事由', '发起人'])
    expect(merged['采购金额']).toBe('128,000.00')
    expect(merged['发起人']).toBe('张三（详情页）')
    expect(merged['发起部门']).toBe('信息科技部')
    expect(merged.customOwner).toBe('李四')
    expect(merged.appName).toBe('协同')
    expect(merged.subAppName).toBe('表单流程')
    expect(merged.title).toBe('关于采购GPU服务器的请示')

    // All internal noise keys must be stripped
    for (const noisyKey of [
      'id',
      'objectId',
      'templateId',
      'receiveAccountId',
      'affairRead',
      'attachment',
      'g_l_index',
      'dealTime',
      'importance',
      'objectState',
      'top',
      'workflow',
      'subState',
      '__typename',
      'startMemberId___displayname.id',
      'startMemberId___displayname.type',
    ]) {
      expect(merged[noisyKey]).toBeUndefined()
    }

    // Without drilled fields: still strips pure internal noise and keeps human fields
    const fallbackOnly = cleanFallbackListFields(rawGraphqlFields, {})
    expect(fallbackOnly['发起人']).toBe('张三')
    expect(fallbackOnly['发起部门']).toBe('信息科技部')
    expect(fallbackOnly.appName).toBe('协同')
    expect(fallbackOnly.affairRead).toBeUndefined()
    expect(fallbackOnly.g_l_index).toBeUndefined()
    expect(fallbackOnly.receiveAccountId).toBeUndefined()

    // Original rawFields object is NEVER mutated (id & objectId preserved for templates & stable IDs!)
    expect(rawGraphqlFields.id).toBe('-79128371928371923')
    expect(rawGraphqlFields.objectId).toBe('88271625142312312')
  })

  it('detects portal list URLs vs real drilled-down detail URLs with isPortalListUrl', () => {
    const portalRule = createEmptyRule({
      id: 'rule_portal_oa',
      name: '待审批接口监听',
      urlPattern: 'http://10.10.10.32:8080/guolian-v8/main/portal*',
      targetUrl: 'http://10.10.10.32:8080/guolian-v8/main/portal',
      captureMode: 'xhr',
      drilldownProfiles: [
        createEmptyDrilldownProfile({
          id: 'sub_oa_1',
          name: '协同详情',
          matchUrlPattern: '*/collaboration/summary*',
        }),
      ],
    })

    // Empty URL -> portal list (must drill down)
    expect(isPortalListUrl('', portalRule)).toBe(true)
    expect(isPortalListUrl('   ', portalRule)).toBe(true)

    // Exact portal URL & portal URL with query/slash -> true
    expect(isPortalListUrl('http://10.10.10.32:8080/guolian-v8/main/portal', portalRule)).toBe(true)
    expect(isPortalListUrl('http://10.10.10.32:8080/guolian-v8/main/portal/?tab=todo', portalRule)).toBe(true)

    // Matches portal urlPattern while NOT matching profile.matchUrlPattern -> true
    expect(isPortalListUrl('http://10.10.10.32:8080/guolian-v8/main/portal/home', portalRule)).toBe(true)

    // Real OA detail URL -> false (open directly!)
    expect(
      isPortalListUrl(
        'http://10.10.10.32:8080/seeyon/collaboration/summary?affairId=88291',
        portalRule,
      ),
    ).toBe(false)

    // Profile matchUrlPattern wins even when rule.urlPattern is broad
    const broadRule = createEmptyRule({
      id: 'rule_broad',
      urlPattern: 'http://10.10.10.32:8080/guolian-v8/*',
      targetUrl: 'http://10.10.10.32:8080/guolian-v8/main/portal',
      drilldownProfiles: [
        createEmptyDrilldownProfile({
          id: 'sub_detail',
          matchUrlPattern: '*/guolian-v8/detail/*',
        }),
      ],
    })
    expect(isPortalListUrl('http://10.10.10.32:8080/guolian-v8/detail/9901', broadRule)).toBe(false)
    expect(isPortalListUrl('http://10.10.10.32:8080/guolian-v8/main/portal', broadRule)).toBe(true)

    // SPA hash detail route on same pathname -> false
    expect(
      isPortalListUrl('http://10.10.10.32:8080/guolian-v8/main/portal#/detail/88291', portalRule),
    ).toBe(false)
  })

  it('formats composite list rows, preserves multiline detail text, hashes detail diffs, and preserves refresh metadata across ticks', () => {
    // 1. Composite list formatting for OA approval logs
    const formatted = formatCompositeListRows(
      [
        ['刘新平', '[运维负责人 / 同意]', '2026-12-09 15:30:34'],
        ['杨阳', '[运维管理人员评估 / 同意]', '2026-12-09 15:29:55'],
        ['', '   '],
        ['华铭', '[运维管理人员评估 / 同意]', ''],
      ],
      ' · ',
      10,
    )
    expect(formatted).toBe(
      '刘新平 · [运维负责人 / 同意] · 2026-12-09 15:30:34\n' +
        '杨阳 · [运维管理人员评估 / 同意] · 2026-12-09 15:29:55\n' +
        '华铭 · [运维管理人员评估 / 同意]',
    )

    // 2. Multiline text preserves intentional line breaks while tidying excessive whitespace
    expect(
      normalizeMultilineDetailText('  第一行   内容 \r\n\r\n\r\n  第二行\t内容  \n'),
    ).toBe('第一行 内容\n\n第二行 内容')

    // 3. Deterministic detail hash ignores key ordering but detects new approver line
    const hashA = computeDetailContentHash(
      { 发起人: '公令辉', 流转意见: '公令辉 · [开始 / 提交]' },
      '正文A',
    )
    const hashASame = computeDetailContentHash(
      { 流转意见: '公令辉 · [开始 / 提交]', 发起人: '公令辉' },
      '正文A',
    )
    const hashB = computeDetailContentHash(
      {
        发起人: '公令辉',
        流转意见: '公令辉 · [开始 / 提交]\n杨阳 · [运维管理人员评估 / 同意]',
      },
      '正文A',
    )
    expect(hashA).toBeTruthy()
    expect(hashA).toBe(hashASame)
    expect(hashB).not.toBe(hashA)

    // 4. buildItemMetaMap preserves detailHash and detailRefreshedAt across patrol ticks
    const nextMeta = buildItemMetaMap(
      'rule_oa',
      ['系统变更-公令辉'],
      undefined,
      {
        '系统变更-公令辉': {
          itemId: 'wsi_1234',
          title: '系统变更-公令辉',
          detailUrl: 'http://oa.local/detail/1',
          detailHash: hashA,
          detailRefreshedAt: 1700000000000,
        },
      },
    )
    expect(nextMeta['系统变更-公令辉'].detailHash).toBe(hashA)
    expect(nextMeta['系统变更-公令辉'].detailRefreshedAt).toBe(1700000000000)

    // 5. Catalog serializes list subFields and periodic refresh config cleanly
    expect(clampRefreshIntervalMin(1)).toBe(2)
    expect(clampRefreshIntervalMin(999)).toBe(180)
    expect(clampRefreshIntervalMin(undefined)).toBe(10)

    const listField = createEmptyDrilldownField({
      name: '流转意见',
      selector: 'div.wf-req-sign-list-content',
      extractType: 'list',
      joiner: ' · ',
      maxItems: 20,
      subFields: [
        createEmptyDrilldownSubField({ name: '人名', selector: 'a.user-name' }),
        createEmptyDrilldownSubField({ name: '操作', selector: 'span.sign-op' }),
      ],
    })
    const profile = createEmptyDrilldownProfile({
      id: 'sub_oa',
      name: 'OA-系统变更',
      refreshPendingDetails: true,
      refreshIntervalMin: 15,
      fields: [listField],
    })
    const catalog = buildRuleCatalog([
      createEmptyRule({
        id: 'rule_oa',
        name: '待审批',
        drilldownProfiles: [profile],
      }),
    ])
    expect(catalog[0].subtypes[0].refresh_pending_details).toBe(true)
    expect(catalog[0].subtypes[0].refresh_interval_min).toBe(15)
    expect(catalog[0].subtypes[0].fields[0].extract_type).toBe('list')
    expect(catalog[0].subtypes[0].fields[0].sub_fields).toHaveLength(2)
    expect(catalog[0].subtypes[0].fields[0].joiner).toBe(' · ')
  })

  it('guards against portal-URL pollution, schedules fast retry on failure, and blocks partial async regressions', () => {
    const oaRule = createEmptyRule({
      id: 'rule_oa',
      name: '待审批接口监听',
      urlPattern: 'http://10.10.10.32:8080/guolian-v8/main/portal',
      targetUrl: 'http://10.10.10.32:8080/guolian-v8/main/portal',
      captureMode: 'xhr',
    })

    // 1. Portal list URL must NEVER be treated as a direct detail URL
    expect(isDirectDetailUrl('http://10.10.10.32:8080/guolian-v8/main/portal', oaRule)).toBe(false)
    expect(isDirectDetailUrl('', oaRule)).toBe(false)
    expect(
      isDirectDetailUrl(
        'http://10.10.10.32:48080/spa/workflow/static4form/index.html?#/main/workflow/req?requestid=597893&_key=j2abrg',
        oaRule,
      ),
    ).toBe(true)

    // 2. SSO/jump intermediate URL detection
    expect(isLikelyIntermediateRedirectUrl('http://10.10.10.32:8080/sso/login?ticket=abc')).toBe(true)
    expect(isLikelyIntermediateRedirectUrl('http://10.10.10.32:8080/guolian-v8/redirect?to=oa')).toBe(true)
    expect(
      isLikelyIntermediateRedirectUrl(
        'http://10.10.10.32:48080/spa/workflow/static4form/index.html?#/main/workflow/req?requestid=597893',
      ),
    ).toBe(false)

    // 3. Failed drilldown uses fast retry (90s) instead of full 10-minute cooldown
    expect(computeDetailRetryDelayMs(10, true)).toBe(FAILED_DETAIL_RETRY_MS)
    expect(computeDetailRetryDelayMs(10, false)).toBe(10 * 60_000)

    // 4. Anti-regression guard: reject degraded partial scrape that drops 流转意见
    const fullFields = {
      描述: '新党建系统后端应用服务器ip',
      附件: '上传附件',
      影响范围: '三级',
      流转意见: '杨阳 · [运维管理人员评估 / 同意]',
    }
    const fullBody = '完整详情正文'.repeat(80)
    const fullHash = computeDetailContentHash(fullFields, fullBody)
    const initialCheck = evaluateRefreshedDetailCandidate(undefined, {
      drilledFields: fullFields,
      detailBody: fullBody,
      detailHash: fullHash,
    })
    expect(initialCheck.accept).toBe(true)
    expect(initialCheck.fieldCount).toBe(4)

    const prevMeta = {
      detailHash: fullHash,
      detailFieldCount: initialCheck.fieldCount,
      detailFieldKeys: initialCheck.fieldKeys,
      detailBodyLen: initialCheck.bodyLen,
    }

    // Partial render missing 流转意见 must be rejected
    const partialFields = {
      描述: '新党建系统后端应用服务器ip',
      附件: '上传附件',
      影响范围: '三级',
    }
    const partialHash = computeDetailContentHash(partialFields, '残缺正文')
    const regCheck = evaluateRefreshedDetailCandidate(prevMeta, {
      drilledFields: partialFields,
      detailBody: '残缺正文',
      detailHash: partialHash,
    })
    expect(regCheck.accept).toBe(false)
    expect(regCheck.reason).toBe('partial_regression')

    // Genuine approval progress (all 4 fields present, 流转意见 updated) must be accepted
    const updatedFields = {
      ...fullFields,
      流转意见: '华铭 · [运维管理人员评估 / 同意]\n杨阳 · [运维管理人员评估 / 同意]',
    }
    const updatedHash = computeDetailContentHash(updatedFields, fullBody + '\n华铭同意')
    const progressCheck = evaluateRefreshedDetailCandidate(prevMeta, {
      drilledFields: updatedFields,
      detailBody: fullBody + '\n华铭同意',
      detailHash: updatedHash,
    })
    expect(progressCheck.accept).toBe(true)

    // 5. buildItemMetaMap preserves drilldown retry & field-count metadata across ticks
    const nextMeta = buildItemMetaMap('rule_oa', ['新党建系统网络临时申请'], undefined, {
      新党建系统网络临时申请: {
        itemId: 'wsi_test',
        title: '新党建系统网络临时申请',
        detailHash: fullHash,
        detailFieldCount: 4,
        detailFieldKeys: extractPopulatedFieldKeys(fullFields),
        detailBodyLen: fullBody.length,
        detailRefreshedAt: 1000,
        detailRetryAfter: 2000,
        detailDiagnostic: 'prev note',
      },
    })
    expect(nextMeta['新党建系统网络临时申请'].detailFieldCount).toBe(4)
    expect(nextMeta['新党建系统网络临时申请'].detailFieldKeys).toHaveLength(4)
    expect(nextMeta['新党建系统网络临时申请'].detailRetryAfter).toBe(2000)
    expect(nextMeta['新党建系统网络临时申请'].detailDiagnostic).toBe('prev note')
  })

  it('blocks portal subpath pollution, ssoToken handoffs, unrelated tab hijacks, and 0-field body contamination', () => {
    const rule = createEmptyRule({
      id: 'rule_mx5ullp0_ut6a',
      urlPattern: 'http://10.10.10.32:8080/guolian-v8/main/portal',
      targetUrl: 'http://10.10.10.32:8080/guolian-v8/main/portal',
      drilldownProfiles: [
        createEmptyDrilldownProfile({
          id: 'sub_mxfuf7r6_mvcb',
          name: 'OA-IT基础设施权限',
          matchKeyword: 'IT基础设施权限申请',
          detailMode: 'tab',
          autoExtractBody: true,
        }),
      ],
    })

    // 1. Portal subpath (e.g. Seeyon spacemenu) must be recognized as a portal list URL, not a direct detail URL
    const spacemenuUrl = 'http://10.10.10.32:8080/guolian-v8/main/portal/main/portal/spacemenu/8822794096440156979'
    expect(isPortalListUrl(spacemenuUrl, rule)).toBe(true)
    expect(isDirectDetailUrl(spacemenuUrl, rule)).toBe(false)
    // Distinct detail subpaths / cross-port Weaver form URLs remain valid direct detail URLs
    expect(isPortalListUrl('http://10.10.10.32:8080/guolian-v8/main/portal/detail/9901', rule)).toBe(false)
    expect(
      isDirectDetailUrl(
        'http://10.10.10.32:48080/spa/workflow/static4form/index.html?#/main/workflow/req?requestid=596966&_key=qqg7b8',
        rule,
      ),
    ).toBe(true)

    // 2. Unconsumed ?ssoToken= URLs must stay in redirect-wait state until SPA transitions to #/main/workflow/req
    expect(
      isLikelyIntermediateRedirectUrl(
        'http://10.10.10.32:48080/spa/workflow/static4form/index.html?ssoToken=abc123',
      ),
    ).toBe(true)
    expect(
      isLikelyIntermediateRedirectUrl(
        'http://10.10.10.32:48080/spa/workflow/static4form/index.html?#/main/workflow/req?requestid=596966&_key=qqg7b8',
      ),
    ).toBe(false)

    // 3. Tab creation guard must allow same-host/blank Edge noopener & popup tabs while rejecting unrelated hosts/internal tabs
    const ctx = {
      targetTabId: 100,
      targetWindowId: 1,
      targetTabIndex: 2,
      targetUrl: 'http://10.10.10.32:8080/guolian-v8/main/portal',
      hasPendingManagedCreate: false,
    }
    expect(isTabCreatedByTarget({ id: 201, openerTabId: 100, windowId: 1, index: 8 }, ctx)).toBe(true)
    expect(isTabCreatedByTarget({ id: 202, openerTabId: 500, windowId: 1, index: 3 }, ctx)).toBe(false)
    expect(
      isTabCreatedByTarget(
        { id: 203, windowId: 1, index: 3, pendingUrl: 'http://10.10.10.32:48080/spa' },
        { ...ctx, hasPendingManagedCreate: true },
      ),
    ).toBe(false)
    expect(isTabCreatedByTarget({ id: 204, windowId: 1, index: 3, pendingUrl: 'chrome://newtab/' }, ctx)).toBe(false)
    expect(isTabCreatedByTarget({ id: 2041, windowId: 1, index: 9, pendingUrl: 'edge://newtab/' }, ctx)).toBe(false)
    expect(
      isTabCreatedByTarget({ id: 205, windowId: 1, index: 3, pendingUrl: 'http://10.10.10.32:48080/spa' }, ctx),
    ).toBe(true)
    // Edge end-of-strip noopener tab & popup window targeting same OA host or initial about:blank must be accepted
    expect(
      isTabCreatedByTarget({ id: 2051, windowId: 1, index: 9, pendingUrl: 'http://10.10.10.32:48080/spa' }, ctx),
    ).toBe(true)
    expect(isTabCreatedByTarget({ id: 2052, windowId: 1, index: 9, pendingUrl: '' }, ctx)).toBe(true)
    expect(
      isTabCreatedByTarget({ id: 2053, windowId: 2, index: 0, pendingUrl: 'http://10.10.10.32:48080/spa' }, ctx),
    ).toBe(true)
    // Unrelated external host tab opened at non-adjacent index or different window stays rejected
    expect(
      isTabCreatedByTarget({ id: 206, windowId: 1, index: 9, pendingUrl: 'http://10.20.8.100:31110/ops-mg/' }, ctx),
    ).toBe(false)
    expect(
      isTabCreatedByTarget({ id: 207, windowId: 2, index: 0, pendingUrl: 'http://10.20.8.100:31110/ops-mg/' }, ctx),
    ).toBe(false)
    // Edge quirk: background portal tab (idx=0) opens blank window.open('', '_blank') at idx=9 with active tab's openerTabId
    expect(
      shouldWatchPendingCreatedTab(
        { id: 208, openerTabId: 500, windowId: 1, pendingUrl: '' },
        ctx,
      ),
    ).toBe(true)
    expect(
      shouldWatchPendingCreatedTab(
        { id: 209, openerTabId: 500, windowId: 1, pendingUrl: 'http://10.20.8.100:31110/ops-mg/' },
        ctx,
      ),
    ).toBe(false)
    expect(
      shouldWatchPendingCreatedTab(
        { id: 210, openerTabId: 500, windowId: 1, pendingUrl: 'edge://newtab/' },
        ctx,
      ),
    ).toBe(false)
    expect(
      isSameHostUrl(
        'http://10.10.10.32:8080/guolian-v8/main/portal',
        'http://10.10.10.32:48080/spa/workflow/static4form/index.html?#/main/workflow/req?requestid=598001',
      ),
    ).toBe(true)

    // 4. Profiles with configured CSS fields must reject pages that match 0 fields (prevents portal/ops-mg body pollution)
    expect(
      validateExtractedDetailResult({
        finalUrl: 'http://10.20.8.100:31110/ops-mg/web/#/alert-events?eventUid=ep-1',
        fields: {},
        body: '告警事件正文'.repeat(100),
        configuredFieldCount: 2,
        rule,
      }).valid,
    ).toBe(false)
    expect(
      validateExtractedDetailResult({
        finalUrl: spacemenuUrl,
        fields: {},
        body: '集团门户首页日程会议纪要'.repeat(50),
        configuredFieldCount: 0,
        rule,
      }).valid,
    ).toBe(false)
    expect(
      validateExtractedDetailResult({
        finalUrl:
          'http://10.10.10.32:48080/spa/workflow/static4form/index.html?#/main/workflow/req?requestid=596966',
        fields: { 资源权限描述: '财务AI系统网络权限' },
        body: '表单正文内容',
        configuredFieldCount: 2,
        rule,
      }).valid,
    ).toBe(true)
  })

  it('chains multi-step portal API jump URL resolution and preserves sourceFields across ticks', () => {
    const meta1 = buildItemMetaMap(
      'rule_oa',
      ['系统（网络）变更-强超-2026-12-11'],
      [
        {
          text: '系统（网络）变更-强超-2026-12-11',
          title: '系统（网络）变更-强超-2026-12-11',
          fields: {
            id: '4903487959245689479',
            objectId: '5487824711103021100',
            appName: 'CipBasePlugin-3965312220515755579',
          },
        },
      ],
    )
    expect(meta1['系统（网络）变更-强超-2026-12-11']?.sourceFields?.id).toBe('4903487959245689479')
    const meta2 = buildItemMetaMap('rule_oa', ['系统（网络）变更-强超-2026-12-11'], undefined, meta1)
    expect(meta2['系统（网络）变更-强超-2026-12-11']?.sourceFields?.id).toBe('4903487959245689479')

    const vars: Record<string, string> = { ...(meta2['系统（网络）变更-强超-2026-12-11']?.sourceFields || {}) }
    expect(
      interpolateStepTemplate(
        'http://10.10.10.32:8080/guolian-v8/service/ctp-affair/affair-center/get-url-and-read/{{id}}',
        vars,
      ),
    ).toBe('http://10.10.10.32:8080/guolian-v8/service/ctp-affair/affair-center/get-url-and-read/4903487959245689479')

    const webUrl =
      '/cip-connector/transit/agent?title=%E7%B3%BB%E7%BB%9F&openType=NEWWINDOW&ownerCapabilityId=-5614263207950179993&todoFullUrl=http%3A%2F%2F10.10.10.32%3A48080%2Fmsdev%2FOAlogin.jsp%3Fmsgurl%3D%252Fspa%252Fworkflow%252Fstatic4form%252Findex.html%253F%2523%252Fmain%252Fworkflow%252Freq%253Frequestid%253D597014&&affairId=4903487959245689479&id='
    Object.assign(vars, extractStepVarsFromValue('webUrl', webUrl, true))
    expect(vars['webUrl.affairId']).toBe('4903487959245689479')
    expect(vars['webUrl.ownerCapabilityId']).toBe('-5614263207950179993')
    expect(vars['webUrl.todoFullUrl']).toBe(
      'http://10.10.10.32:48080/msdev/OAlogin.jsp?msgurl=%2Fspa%2Fworkflow%2Fstatic4form%2Findex.html%3F%23%2Fmain%2Fworkflow%2Freq%3Frequestid%3D597014',
    )

    const bodyTmpl =
      '{"query":"query graphqlLoader ($params0: cipConnectorPlugRedirectUrlAffairWebPostInputBody) { \\n  data0: cipConnectorPlugRedirectUrlAffairWebPost(body: $params0) { code data { content } message status } }","variables":{"params0":{"affairId":"{{webUrl.affairId}}","capabilityId":"{{webUrl.ownerCapabilityId}}","todoFullUrl":"{{webUrl.todoFullUrl}}"}}}'
    const parsedBody = JSON.parse(interpolateStepTemplate(bodyTmpl, vars, true))
    expect(parsedBody.variables.params0).toEqual({
      affairId: '4903487959245689479',
      capabilityId: '-5614263207950179993',
      todoFullUrl:
        'http://10.10.10.32:48080/msdev/OAlogin.jsp?msgurl=%2Fspa%2Fworkflow%2Fstatic4form%2Findex.html%3F%23%2Fmain%2Fworkflow%2Freq%3Frequestid%3D597014',
    })
    expect(
      isLikelyIntermediateRedirectUrl(
        'http://10.10.10.32:48080/msdev/OAlogin.jsp?msgurl=%2Fspa%2Fworkflow%2Fstatic4form%2Findex.html%3F%23%2Fmain%2Fworkflow%2Freq%3Frequestid%3D597014&ticket=4279af52-4cfc-4448-b872-78ac68aa9e6a',
      ),
    ).toBe(true)
  })

  it('serializes select dropdown action steps with default static value and optional pre-flight bypass', () => {
    const step = serializeActionStep({
      type: 'select',
      selector: '.field16025_swapDiv .ant-select-selection',
      static_value: '二级',
      optional: true,
    })
    expect(step).toEqual({
      type: 'select',
      selector: '.field16025_swapDiv .ant-select-selection',
      value_from: 'static',
      static_value: '二级',
      optional: true,
    })
    // Optional select step is skipped during pre-flight so readonly/already-filled forms still pass
    const preflight = validatePreFlightSelectors([step], () => false)
    expect(preflight.ok).toBe(true)
  })

  it('binds user/Agent form_values to explicit select steps and auto-synthesizes select steps before click', () => {
    const formFields = [
      {
        key: '影响范围',
        label: '影响范围',
        kind: 'select' as const,
        selector: '#field16025',
        options: ['一级', '二级', '三级', '紧急'],
        required: true,
      },
      {
        key: '变更类型',
        label: '变更类型',
        kind: 'select' as const,
        selector: '[data-fieldmark="change_type"]',
        options: ['常规变更', '紧急变更'],
      },
    ]

    const parsed = parseExecuteActionPayload({
      rule_id: 'rule_oa',
      action: {
        id: 'act_approve',
        label: '同意',
        kind: 'dom_steps',
        steps: [
          { type: 'fill', selector: 'textarea#opinion', value_from: 'user_input' },
          { type: 'select', selector: '#field16025', value_from: 'static', static_value: '二级', optional: true },
          { type: 'click', selector: 'button.btn-submit' },
        ],
      },
      user_input: '同意',
      form_values: { 影响范围: '三级', 变更类型: '常规变更' },
      form_fields: formFields,
    })
    expect(parsed.ok).toBe(true)
    if (!parsed.ok) throw new Error('expected ok')
    expect(parsed.payload.form_values).toEqual({ 影响范围: '三级', 变更类型: '常规变更' })
    expect(parsed.payload.form_fields).toHaveLength(2)

    const resolved = resolveExecutableSteps(
      parsed.payload.action,
      parsed.effectiveInput,
      parsed.payload.form_values,
      parsed.payload.form_fields,
    )
    // Explicit #field16025 step gets overridden with value_from='form_field' and static_value='三级';
    // Unconfigured 变更类型 gets auto-synthesized BEFORE the click step!
    expect(resolved).toEqual([
      { type: 'fill', selector: 'textarea#opinion', value_from: 'user_input', optional: false },
      {
        type: 'select',
        selector: '#field16025',
        field_key: '影响范围',
        value_from: 'form_field',
        static_value: '三级',
        optional: false,
      },
      {
        type: 'select',
        selector: '[data-fieldmark="change_type"]',
        field_key: '变更类型',
        value_from: 'form_field',
        static_value: '常规变更',
        optional: false,
      },
      { type: 'click', selector: 'button.btn-submit', optional: false },
    ])

    // Pre-flight selector validation succeeds via label fallback even if CSS selector changed!
    const preflightWithLabelFallback = validatePreFlightSelectors(
      resolved,
      (sel) => sel === 'textarea#opinion' || sel === 'button.btn-submit',
      (label) => label === '影响范围' || label === '变更类型',
    )
    expect(preflightWithLabelFallback.ok).toBe(true)

    // Pre-flight fails cleanly when neither selector nor label fallback matches
    const preflightMissing = validatePreFlightSelectors(
      resolved,
      (sel) => sel === 'textarea#opinion' || sel === 'button.btn-submit',
      (label) => label === '影响范围',
    )
    expect(preflightMissing.ok).toBe(false)
    if (!preflightMissing.ok) {
      expect(preflightMissing.missing_selector).toBe('[data-fieldmark="change_type"]')
    }

    // Detail content hash changes when form_fields options or current_value change
    const hashA = computeDetailContentHash({ 申请人: '张三' }, '正文', formFields)
    const hashB = computeDetailContentHash({ 申请人: '张三' }, '正文', [
      { ...formFields[0], current_value: '三级' },
      formFields[1],
    ])
    expect(hashA).not.toBe(hashB)
  })
})
