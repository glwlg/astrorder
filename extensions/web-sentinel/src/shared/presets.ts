import { DEFAULT_AUTH_REDIRECT_PATTERNS } from './engine'
import type { AutoClickRule, RuleActions, WatchRule } from './types'

export function createEmptyAutoClickRule(partial?: Partial<AutoClickRule>): AutoClickRule {
  const now = new Date().toISOString()
  return {
    id: `ac_${Date.now().toString(36)}_${Math.random().toString(36).slice(2, 6)}`,
    name: '新弹框自动点击规则',
    enabled: true,
    urlPattern: '',
    triggerSelector: '',
    triggerText: '',
    clickSelector: '',
    clickText: '',
    onlyInOverlay: true,
    delayMs: 300,
    cooldownSec: 3,
    showToast: true,
    createdAt: now,
    updatedAt: now,
    ...partial,
  }
}

export function createDefaultActions(): RuleActions {
  return {
    astrorderAgent: {
      enabled: false,
      mode: 'existing',
      sessionKey: '',
      agentId: '',
      workspace: '',
      bot: '',
      sessionTitle: '[哨兵] {{rule.name}}',
      promptTemplate:
        '【网页哨兵 · {{rule.name}}】\n页面：{{page.title}}\n链接：{{page.url}}\n摘要：{{diff.summary}}\n\n新增条目：\n{{diff.added}}\n\n请帮我梳理核心变化、潜在风险并给出处理建议。',
      attachScreenshot: true,
    },
    astrorderTodo: {
      enabled: true,
      titleTemplate: '[{{rule.name}}] {{diff.summary}}',
      priority: 'high',
      dueToday: true,
      owner: '',
      projectKey: 'web-sentinel',
    },
    astrorderDynamicIsland: {
      enabled: true,
      kind: 'approval_pending',
      titleTemplate: '网页哨兵 · {{rule.name}}',
      messageTemplate: '{{diff.summary}}',
    },
    astrorderIM: {
      enabled: false,
      channel: '',
      target: '',
      messageTemplate:
        '【{{rule.name}}】\n{{diff.summary}}\n{{diff.added}}\n直达：{{page.url}}',
      sendScreenshot: true,
    },
    browserNotification: {
      enabled: true,
    },
    webhook: {
      enabled: false,
      url: '',
      method: 'POST',
      headersJson: '{}',
      bodyTemplate:
        '{\n  "rule": "{{rule.name}}",\n  "url": "{{page.url}}",\n  "summary": "{{diff.summary}}",\n  "timestamp": "{{timestamp}}"\n}',
    },
  }
}

export function createEmptyRule(partial?: Partial<WatchRule>): WatchRule {
  const now = new Date().toISOString()
  return {
    id: `rule_${Date.now().toString(36)}_${Math.random().toString(36).slice(2, 6)}`,
    name: '新网页监控规则',
    enabled: true,
    urlPattern: '',
    targetUrl: '',
    captureMode: 'dom',
    selector: '',
    itemSelector: '',
    iframeUrlFilter: '',
    fields: [],
    xhrUrlPattern: '',
    xhrMethod: 'ANY',
    xhrJsonPath: '',
    xhrItemField: '',
    conditionType: 'any_change',
    conditionValue: '',
    debounceMs: 1500,
    cooldownSec: 60,
    ignoreFirstSnapshot: true,
    redactPatterns: [],
    scheduleEnabled: false,
    scheduleIntervalMin: 5,
    patrolMode: 'auto',
    autoRefreshEnabled: false,
    autoRefreshIntervalMin: 10,
    autoRefreshSkipActiveTab: false,
    respectQuietHours: true,
    detectAuthExpiry: true,
    authRedirectPatterns: DEFAULT_AUTH_REDIRECT_PATTERNS,
    actions: createDefaultActions(),
    createdAt: now,
    updatedAt: now,
    ...partial,
  }
}

export interface RulePreset {
  id: string
  badge: string
  title: string
  description: string
  build: (activeUrl?: string) => WatchRule
}

export const RULE_PRESETS: RulePreset[] = [
  {
    id: 'oa-approval-list',
    badge: '列表推荐',
    title: '列表新增条目监控',
    description: '监控目标列表每一行，出现新增条目时提取 Diff，写入待我决策、灵动岛或消息推送',
    build: (activeUrl) => {
      const actions = createDefaultActions()
      actions.astrorderTodo.enabled = true
      actions.astrorderDynamicIsland.enabled = true
      actions.astrorderIM.enabled = true
      return createEmptyRule({
        name: '列表新增监控',
        urlPattern: activeUrl || '',
        targetUrl: activeUrl || '',
        captureMode: 'list',
        conditionType: 'list_added',
        scheduleEnabled: true,
        scheduleIntervalMin: 5,
        patrolMode: 'auto',
        actions,
      })
    },
  },
  {
    id: 'badge-counter-up',
    badge: '角标红点',
    title: '数字 / 角标增大监控',
    description: '圈选菜单栏未读数或数量角标，只要数字变大就立即告警',
    build: (activeUrl) => {
      const actions = createDefaultActions()
      actions.astrorderTodo.enabled = true
      actions.astrorderDynamicIsland.enabled = true
      return createEmptyRule({
        name: '数字角标变更提醒',
        urlPattern: activeUrl || '',
        targetUrl: activeUrl || '',
        captureMode: 'dom',
        conditionType: 'number_increased',
        scheduleEnabled: true,
        scheduleIntervalMin: 3,
        patrolMode: 'auto',
        actions,
      })
    },
  },
  {
    id: 'spa-xhr-json',
    badge: 'SPA 接口',
    title: 'XHR / Fetch 接口 JSON 监控',
    description: '绕过复杂前端渲染，直接旁路监听页面接口 JSON 字段（如 data.list 或 data.total）',
    build: (activeUrl) => {
      const actions = createDefaultActions()
      actions.astrorderTodo.enabled = true
      actions.astrorderDynamicIsland.enabled = true
      return createEmptyRule({
        name: 'SPA 接口列表监听',
        urlPattern: activeUrl || '',
        targetUrl: activeUrl || '',
        captureMode: 'xhr',
        xhrUrlPattern: '/api/*list*',
        xhrMethod: 'ANY',
        xhrJsonPath: 'data.list',
        xhrItemField: 'title,owner',
        conditionType: 'list_added',
        actions,
      })
    },
  },
  {
    id: 'keyword-alert',
    badge: '告警/监控',
    title: '页面异常关键词触发 Agent',
    description: '页面出现 ERROR / 失败 / 异常 / 紧急等关键词时自动唤醒 Agent 分析排查',
    build: (activeUrl) => {
      const actions = createDefaultActions()
      actions.astrorderAgent.enabled = true
      actions.astrorderDynamicIsland.enabled = true
      actions.astrorderDynamicIsland.kind = 'task_failed'
      return createEmptyRule({
        name: '页面异常关键词告警',
        urlPattern: activeUrl || '',
        targetUrl: activeUrl || '',
        captureMode: 'dom',
        conditionType: 'regex',
        conditionValue: '失败|异常|紧急|ERROR|CRITICAL',
        actions,
      })
    },
  },
]
