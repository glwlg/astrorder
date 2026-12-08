/**
 * Astrorder Web Sentinel — Stateless Manifest V3 Service Worker.
 * All listeners are registered synchronously at top level; all mutable state
 * lives in chrome.storage.local so service worker sleep/wake is 100% lossless.
 */
import { buildReplayRequest, extractApiRows } from '../shared/api_replay'
import {
  ingestPriceSeries,
  pollRemoteCommands,
  postRemoteCommandResult,
  requestAIClean,
  requestAIHeal,
  requestAIPlan,
  sendCustomWebhook,
  sendEventToAstrorder,
  type BridgeIngestPayload,
} from '../shared/client'
import {
  evaluateSnapshot,
  extractJsonPath,
  getQuietHoursReason,
  isLikelyAuthRedirect,
  isWithinQuietHours,
  looksLikeHtmlPayload,
  matchesUrlPattern,
  normalizeXhrValue,
  redactSnapshot,
  resolveRulePageUrl,
} from '../shared/engine'
import {
  fetchWithTimeout,
  isAlarmStale,
  isPatrolLockActive,
  isRuleDueForPatrol,
  PATROL_PERIOD_MINUTES,
  shouldTriggerWatchdogPatrol,
  withTimeout,
} from '../shared/patrol'
import {
  buildScrapeDeliveryPayload,
  collectColumns,
  createEmptyScrapeTask,
  mergeScrapeRows,
  redactScrapeRows,
} from '../shared/scrape'
import {
  appendLog,
  getLastScrapeResult,
  getPatrolHealth,
  getRules,
  getRuleStates,
  getScrapeCheckpoint,
  getScrapeTasks,
  getSettings,
  getUnreadBadge,
  isScrapeCancelled,
  patchPatrolHealth,
  patchRuleState,
  setLastScrapeResult,
  setScrapeCancelled,
  setScrapeCheckpoint,
  setScrapeProgress,
  setUnreadBadge,
  updateRuleState,
  upsertScrapeTask,
} from '../shared/storage'
import type {
  CaptureRect,
  CapturedSnapshot,
  EventDiffPayload,
  EventLogEntry,
  ExtensionSettings,
  PageSniffResult,
  RecordedXhrRequest,
  RemoteCommand,
  ScrapeCheckpoint,
  ScrapeField,
  ScrapeResult,
  ScrapeTask,
  WatchRule,
} from '../shared/types'

const PATROL_ALARM_NAME = 'web-sentinel-patrol'
const NOTIF_URL_PREFIX = 'ws_notif_url_'
const MENU_ROOT = 'ws-root'
const MENU_CLIP_AGENT = 'ws-clip-agent'
const MENU_CLIP_TODO = 'ws-clip-todo'
const MENU_CLIP_IM = 'ws-clip-im'
const MENU_PICK_NEW = 'ws-pick-new'

// ============================================================================
// Setup: Side Panel, Context Menus & 1-Min Patrol Alarm
// ============================================================================

async function ensurePatrolAlarm(forceRecreate = false): Promise<number | undefined> {
  try {
    const existing = await chrome.alarms.get(PATROL_ALARM_NAME)
    const now = Date.now()
    if (forceRecreate || isAlarmStale(existing, now, PATROL_PERIOD_MINUTES)) {
      if (existing) {
        await chrome.alarms.clear(PATROL_ALARM_NAME).catch(() => {})
      }
      await chrome.alarms.create(PATROL_ALARM_NAME, {
        delayInMinutes: forceRecreate ? 0.5 : PATROL_PERIOD_MINUTES,
        periodInMinutes: PATROL_PERIOD_MINUTES,
      })
      const recreated = await chrome.alarms.get(PATROL_ALARM_NAME).catch(() => undefined)
      const nextAt = recreated?.scheduledTime || now + PATROL_PERIOD_MINUTES * 60_000
      await patchPatrolHealth({ nextAlarmAt: nextAt }).catch(() => {})
      return nextAt
    }
    return existing?.scheduledTime
  } catch {
    // Ignore alarm registration failures
    return undefined
  }
}

async function ensureExtensionSetup() {
  try {
    await chrome.sidePanel.setPanelBehavior({ openPanelOnActionClick: true })
  } catch {
    // Older Chromium fallback handled by chrome.action.onClicked
  }

  await ensurePatrolAlarm()

  try {
    await chrome.contextMenus.removeAll()
    chrome.contextMenus.create({
      id: MENU_ROOT,
      title: '星序网页哨兵',
      contexts: ['page', 'selection', 'link'],
    })
    chrome.contextMenus.create({
      id: MENU_CLIP_AGENT,
      parentId: MENU_ROOT,
      title: '投喂当前内容给星序 Agent',
      contexts: ['page', 'selection', 'link'],
    })
    chrome.contextMenus.create({
      id: MENU_CLIP_TODO,
      parentId: MENU_ROOT,
      title: '写入星序「待我决策」个人待办',
      contexts: ['page', 'selection', 'link'],
    })
    chrome.contextMenus.create({
      id: MENU_CLIP_IM,
      parentId: MENU_ROOT,
      title: '转发到微信 / 钉钉 / Telegram',
      contexts: ['page', 'selection', 'link'],
    })
    chrome.contextMenus.create({
      id: MENU_PICK_NEW,
      parentId: MENU_ROOT,
      title: '可视化圈选元素并新建监控规则',
      contexts: ['page', 'selection', 'link'],
    })
  } catch {
    // Ignore duplicate menu errors
  }
}

chrome.runtime.onInstalled.addListener(() => {
  void ensureExtensionSetup().then(() => runPatrolCycle('startup'))
})

chrome.runtime.onStartup.addListener(() => {
  void ensureExtensionSetup().then(() => runPatrolCycle('startup'))
})

chrome.action.onClicked.addListener((tab) => {
  if (tab.windowId !== undefined) {
    void chrome.sidePanel.open({ windowId: tab.windowId }).catch(() => {})
  }
})

// ============================================================================
// Native Browser Notifications (click focuses matching tab or opens URL)
// ============================================================================

chrome.notifications.onClicked.addListener((notificationId) => {
  void (async () => {
    const key = NOTIF_URL_PREFIX + notificationId
    const res = await chrome.storage.local.get(key)
    const stored = res[key] as string | { url?: string; urlPattern?: string } | undefined
    const targetUrl =
      typeof stored === 'string'
        ? stored
        : stored && typeof stored === 'object' && typeof stored.url === 'string'
          ? stored.url
          : ''
    const urlPattern =
      stored && typeof stored === 'object' && typeof stored.urlPattern === 'string'
        ? stored.urlPattern.trim()
        : ''
    await chrome.storage.local.remove(key)
    await chrome.notifications.clear(notificationId)

    const cleanTarget = targetUrl.trim()
    const targetPrefix = cleanTarget.split('#')[0]
    const tabs = await chrome.tabs.query({})
    const existing = tabs.find((t) => {
      if (!t.url || !/^https?:\/\//i.test(t.url)) return false
      if (cleanTarget && (t.url === cleanTarget || (targetPrefix && t.url.startsWith(targetPrefix)))) {
        return true
      }
      if (urlPattern && urlPattern !== '*' && matchesUrlPattern(t.url, urlPattern)) {
        return true
      }
      return false
    })
    if (existing && existing.id !== undefined) {
      await chrome.tabs.update(existing.id, { active: true })
      if (existing.windowId !== undefined) {
        await chrome.windows.update(existing.windowId, { focused: true })
      }
    } else if (/^https?:\/\//i.test(cleanTarget)) {
      await chrome.tabs.create({ url: cleanTarget, active: true })
    }
  })()
})

async function showBrowserNotification(
  title: string,
  message: string,
  url?: string,
  urlPattern?: string,
) {
  const id = `ws_${Date.now().toString(36)}_${Math.random().toString(36).slice(2, 6)}`
  const cleanUrl = (url || '').trim()
  const cleanPattern = (urlPattern || '').trim()
  if (cleanUrl || cleanPattern) {
    await chrome.storage.local.set({
      [NOTIF_URL_PREFIX + id]: { url: cleanUrl, urlPattern: cleanPattern },
    })
  }
  await chrome.notifications.create(id, {
    type: 'basic',
    iconUrl: chrome.runtime.getURL('icons/icon-128.png'),
    title,
    message: message.slice(0, 260),
    priority: 2,
  })
}

async function sendTabToast(tabId: number | undefined, message: string, isError = false) {
  if (tabId === undefined) return
  try {
    await chrome.tabs.sendMessage(tabId, { type: 'SENTINEL_TOAST', message, isError })
  } catch {
    // Tab may not allow content scripts (chrome:// etc.)
  }
}

async function blobToDataUrl(blob: Blob): Promise<string> {
  const bytes = new Uint8Array(await blob.arrayBuffer())
  let binary = ''
  const chunkSize = 0x8000
  for (let i = 0; i < bytes.length; i += chunkSize) {
    binary += String.fromCharCode(...bytes.subarray(i, i + chunkSize))
  }
  return `data:${blob.type || 'image/jpeg'};base64,${btoa(binary)}`
}

async function cropScreenshotToRect(dataUrl: string, rect?: CaptureRect): Promise<string> {
  if (!dataUrl || !rect || rect.width < 16 || rect.height < 16) return dataUrl
  if (typeof OffscreenCanvas === 'undefined' || typeof createImageBitmap === 'undefined') {
    return dataUrl
  }
  try {
    const resp = await fetch(dataUrl)
    const blob = await resp.blob()
    const bitmap = await createImageBitmap(blob)
    try {
      const scaleX = rect.viewportWidth > 0 ? bitmap.width / rect.viewportWidth : rect.dpr || 1
      const scaleY = rect.viewportHeight > 0 ? bitmap.height / rect.viewportHeight : rect.dpr || 1
      const sx = Math.max(0, Math.min(bitmap.width - 1, Math.round(rect.x * scaleX)))
      const sy = Math.max(0, Math.min(bitmap.height - 1, Math.round(rect.y * scaleY)))
      const sw = Math.min(bitmap.width - sx, Math.max(1, Math.round(rect.width * scaleX)))
      const sh = Math.min(bitmap.height - sy, Math.max(1, Math.round(rect.height * scaleY)))
      if (sw < 16 || sh < 16) return dataUrl

      const canvas = new OffscreenCanvas(sw, sh)
      const ctx = canvas.getContext('2d')
      if (!ctx) return dataUrl
      ctx.drawImage(bitmap, sx, sy, sw, sh, 0, 0, sw, sh)
      const croppedBlob = await canvas.convertToBlob({ type: 'image/jpeg', quality: 0.86 })
      return await blobToDataUrl(croppedBlob)
    } finally {
      bitmap.close()
    }
  } catch {
    return dataUrl
  }
}

async function tryCaptureVisibleScreenshot(windowId?: number, rect?: CaptureRect): Promise<string> {
  try {
    const dataUrl = await chrome.tabs.captureVisibleTab(windowId ?? chrome.windows.WINDOW_ID_CURRENT, {
      format: 'jpeg',
      quality: 85,
    })
    if (!dataUrl) return ''
    return rect ? await cropScreenshotToRect(dataUrl, rect) : dataUrl
  } catch {
    return ''
  }
}

// ============================================================================
// Offscreen HTML Parser Helper
// ============================================================================

async function ensureOffscreenParser(): Promise<void> {
  const existing = await chrome.offscreen.hasDocument?.().catch(() => false)
  if (!existing) {
    await chrome.offscreen.createDocument({
      url: 'offscreen/offscreen.html',
      reasons: [chrome.offscreen.Reason.DOM_PARSER],
      justification: 'Parse HTML pages for Web Sentinel patrols and detail-page scraping',
    })
  }
}

async function parseDetailHtmlOffscreen(
  html: string,
  baseUrl: string,
  fields: ScrapeField[],
  autoExtractBody = false,
): Promise<Record<string, string>> {
  await ensureOffscreenParser()
  const resp = (await chrome.runtime.sendMessage({
    type: 'OFFSCREEN_PARSE_SCRAPE_FIELDS',
    html,
    baseUrl,
    fields,
    autoExtractBody,
  })) as { ok?: boolean; values?: Record<string, string> } | undefined
  return resp?.ok && resp.values ? resp.values : {}
}

async function parseHtmlOffscreen(
  html: string,
  rule: WatchRule,
): Promise<{ title: string; text: string; items: string[]; fields: Record<string, string>; matchedCount: number }> {
  const offscreenUrl = chrome.runtime.getURL('offscreen/offscreen.html')
  const contexts = await chrome.runtime.getContexts({
    contextTypes: [chrome.runtime.ContextType.OFFSCREEN_DOCUMENT],
    documentUrls: [offscreenUrl],
  })
  if (contexts.length === 0) {
    await chrome.offscreen.createDocument({
      url: offscreenUrl,
      reasons: [chrome.offscreen.Reason.DOM_PARSER],
      justification: 'Parse HTML responses from scheduled cookie-authenticated webpage patrols',
    })
  }
  const resp = (await chrome.runtime.sendMessage({
    type: 'OFFSCREEN_PARSE_HTML',
    html,
    captureMode: rule.captureMode === 'list' ? 'list' : 'dom',
    selector: rule.selector,
    itemSelector: rule.itemSelector,
    fields: rule.fields || [],
  })) as {
    ok: boolean
    title?: string
    text?: string
    items?: string[]
    fields?: Record<string, string>
    matchedCount?: number
    error?: string
  }
  if (!resp?.ok) {
    throw new Error(resp?.error || 'Offscreen HTML parse failed')
  }
  return {
    title: resp.title || '',
    text: resp.text || '',
    items: resp.items || [],
    fields: resp.fields || {},
    matchedCount: resp.matchedCount || 0,
  }
}

// ============================================================================
// Snapshot Processing & Multi-Channel Action Dispatch
// ============================================================================

async function handleAuthExpired(
  rule: WatchRule,
  reason: string,
  pageUrl: string,
  pageTitle: string,
  settings: ExtensionSettings,
) {
  const states = await getRuleStates()
  const prev = states[rule.id] || { triggerCount: 0 }
  const now = Date.now()
  // Throttle auth-expired alerts to at most once every 30 minutes per rule
  if (prev.lastAuthAlertAt && now - prev.lastAuthAlertAt < 30 * 60 * 1000) {
    await updateRuleState(rule.id, {
      ...prev,
      lastCheckedAt: now,
      lastStatus: 'auth_expired',
      lastError: reason,
    })
    return
  }

  await updateRuleState(rule.id, {
    ...prev,
    lastCheckedAt: now,
    lastAuthAlertAt: now,
    lastStatus: 'auth_expired',
    lastError: reason,
  })

  const results: Array<{ channel: string; ok: boolean; detail: string }> = []
  const nowIso = new Date(now).toISOString()

  if (settings.pairingToken.trim()) {
    try {
      await sendEventToAstrorder(settings, {
        rule_id: rule.id,
        rule_name: rule.name,
        source: 'auth_expired',
        page_url: pageUrl,
        page_title: pageTitle,
        auth_expired: true,
        diff: { summary: reason },
        timestamp: nowIso,
        actions: {
          dynamic_island: {
            enabled: true,
            kind: 'task_failed',
            title_template: `登录态过期 · ${rule.name}`,
            message_template: reason,
          },
          im: rule.actions.astrorderIM.enabled
            ? {
                enabled: true,
                channel: rule.actions.astrorderIM.channel,
                target: rule.actions.astrorderIM.target,
                message_template: `【网页哨兵 · 登录态过期】\n规则：${rule.name}\n原因：${reason}\n请点击重新登录：${pageUrl}`,
              }
            : undefined,
        },
      })
      results.push({ channel: '星序提醒', ok: true, detail: '已上报登录态过期' })
    } catch (err) {
      results.push({ channel: '星序提醒', ok: false, detail: err instanceof Error ? err.message : String(err) })
    }
  }

  if (rule.actions.browserNotification.enabled) {
    await showBrowserNotification(
      `登录态已过期 · ${rule.name}`,
      `${reason}（点击重新登录）`,
      pageUrl,
      rule.urlPattern,
    )
    results.push({ channel: '浏览器通知', ok: true, detail: '已弹窗提醒' })
  }

  await appendLog({
    id: `log_${now.toString(36)}`,
    ruleId: rule.id,
    ruleName: rule.name,
    source: 'auth_expired',
    pageUrl,
    pageTitle,
    summary: reason,
    authExpired: true,
    timestamp: nowIso,
    results,
  })
  await setUnreadBadge((await getUnreadBadge()) + 1)
}

async function processSnapshot(
  rawSnapshot: CapturedSnapshot,
  senderTab?: chrome.tabs.Tab,
  forceRun = false,
): Promise<{ status: string; summary: string; triggered: boolean }> {
  const [rules, states, settings] = await Promise.all([getRules(), getRuleStates(), getSettings()])
  const rule = rules.find((r) => r.id === rawSnapshot.ruleId)
  if (!rule || (!rule.enabled && !forceRun)) {
    return { status: 'ignored', summary: '规则未启用或不存在', triggered: false }
  }

  const effectivePageUrl =
    resolveRulePageUrl(
      rule,
      rawSnapshot.pageUrl,
      rawSnapshot.xhrRequest?.url || rawSnapshot.fields?.api_url,
    ) || rawSnapshot.pageUrl

  if (rawSnapshot.authExpired) {
    if (rule.detectAuthExpiry) {
      await handleAuthExpired(
        rule,
        rawSnapshot.authReason || '检测到目标页面登录态已过期',
        effectivePageUrl,
        rawSnapshot.pageTitle,
        settings,
      )
    }
    return { status: 'auth_expired', summary: rawSnapshot.authReason || '登录态过期', triggered: true }
  }

  const combinedRedacts = [...(settings.globalRedactPatterns || []), ...(rule.redactPatterns || [])]
  const snapshot: CapturedSnapshot = {
    ...redactSnapshot(rawSnapshot, combinedRedacts),
    pageUrl: effectivePageUrl,
  }
  const now = Date.now()
  const outcome = evaluateSnapshot(rule, states[rule.id], snapshot, now)

  await updateRuleState(rule.id, outcome.nextState)

  if (!outcome.shouldTrigger) {
    return {
      status: outcome.isBaseline ? 'baseline' : 'unchanged',
      summary: outcome.reason,
      triggered: false,
    }
  }

  if (!forceRun && rule.respectQuietHours && isWithinQuietHours(new Date(now), settings)) {
    return { status: 'quiet_hours', summary: '免打扰时段内跳过推送', triggered: false }
  }

  // Capture screenshot if any downstream action wants one and sender tab is active
  let screenshotBase64 = ''
  const wantsShot =
    (rule.actions.astrorderAgent.enabled && rule.actions.astrorderAgent.attachScreenshot) ||
    (rule.actions.astrorderIM.enabled && rule.actions.astrorderIM.sendScreenshot)
  if (wantsShot && senderTab?.active) {
    screenshotBase64 = await tryCaptureVisibleScreenshot(senderTab.windowId, snapshot.captureRect)
  }

  const results = await dispatchRuleActions(rule, snapshot, outcome.diff, outcome.fingerprint, screenshotBase64, settings)
  const nowIso = new Date(now).toISOString()

  const logEntry: EventLogEntry = {
    id: `log_${now.toString(36)}_${Math.random().toString(36).slice(2, 5)}`,
    ruleId: rule.id,
    ruleName: rule.name,
    source: snapshot.source,
    pageUrl: snapshot.pageUrl,
    pageTitle: snapshot.pageTitle,
    summary: outcome.diff.summary || outcome.reason,
    diff: outcome.diff,
    fields: snapshot.fields,
    timestamp: nowIso,
    results,
  }
  await appendLog(logEntry)
  await setUnreadBadge((await getUnreadBadge()) + 1)

  return { status: 'triggered', summary: logEntry.summary, triggered: true }
}

async function dispatchRuleActions(
  rule: WatchRule,
  snapshot: CapturedSnapshot,
  diff: EventDiffPayload,
  fingerprint: string,
  screenshotBase64: string,
  settings: ExtensionSettings,
): Promise<Array<{ channel: string; ok: boolean; detail: string }>> {
  const results: Array<{ channel: string; ok: boolean; detail: string }> = []
  const nowIso = new Date().toISOString()

  const needsAstrorder =
    rule.actions.astrorderAgent.enabled ||
    rule.actions.astrorderTodo.enabled ||
    rule.actions.astrorderDynamicIsland.enabled ||
    rule.actions.astrorderIM.enabled

  if (needsAstrorder) {
    const payload: BridgeIngestPayload = {
      rule_id: rule.id,
      rule_name: rule.name,
      source: snapshot.source,
      page_url: snapshot.pageUrl,
      page_title: snapshot.pageTitle,
      selector: rule.captureMode === 'list' ? rule.itemSelector : rule.selector,
      matched_count: snapshot.matchedCount,
      diff,
      fields: snapshot.fields,
      raw_text: snapshot.text.slice(0, 4000),
      screenshot_base64: screenshotBase64 || undefined,
      fingerprint,
      timestamp: nowIso,
      actions: {
        agent: rule.actions.astrorderAgent.enabled
          ? {
              enabled: true,
              mode: rule.actions.astrorderAgent.mode,
              session_key: rule.actions.astrorderAgent.sessionKey,
              agent_id: rule.actions.astrorderAgent.agentId,
              workspace: rule.actions.astrorderAgent.workspace,
              bot: rule.actions.astrorderAgent.bot,
              session_title: rule.actions.astrorderAgent.sessionTitle,
              prompt_template: rule.actions.astrorderAgent.promptTemplate,
              attach_screenshot: rule.actions.astrorderAgent.attachScreenshot,
            }
          : undefined,
        todo: rule.actions.astrorderTodo.enabled
          ? {
              enabled: true,
              title_template: rule.actions.astrorderTodo.titleTemplate,
              priority: rule.actions.astrorderTodo.priority,
              due_today: rule.actions.astrorderTodo.dueToday,
              owner: rule.actions.astrorderTodo.owner,
              project_key: rule.actions.astrorderTodo.projectKey,
            }
          : undefined,
        dynamic_island: rule.actions.astrorderDynamicIsland.enabled
          ? {
              enabled: true,
              kind: rule.actions.astrorderDynamicIsland.kind,
              title_template: rule.actions.astrorderDynamicIsland.titleTemplate,
              message_template: rule.actions.astrorderDynamicIsland.messageTemplate,
            }
          : undefined,
        im: rule.actions.astrorderIM.enabled
          ? {
              enabled: true,
              channel: rule.actions.astrorderIM.channel,
              target: rule.actions.astrorderIM.target,
              message_template: rule.actions.astrorderIM.messageTemplate,
              send_screenshot: rule.actions.astrorderIM.sendScreenshot,
            }
          : undefined,
      },
    }

    try {
      const resp = await sendEventToAstrorder(settings, payload)
      const actions = resp.event?.actions || []
      if (actions.length > 0) {
        for (const act of actions) {
          results.push({
            channel: `星序:${act.kind}`,
            ok: act.status === 'ok',
            detail: act.status === 'ok' ? act.detail || '完成' : act.error || '失败',
          })
        }
      } else {
        results.push({ channel: '星序桥接', ok: true, detail: '已送达星序' })
      }
    } catch (err) {
      results.push({
        channel: '星序桥接',
        ok: false,
        detail: err instanceof Error ? err.message : String(err),
      })
    }
  }

  if (rule.actions.browserNotification.enabled) {
    try {
      const clickUrl = resolveRulePageUrl(
        rule,
        snapshot.pageUrl,
        snapshot.xhrRequest?.url || snapshot.fields?.api_url,
      )
      await showBrowserNotification(
        `星序哨兵 · ${rule.name}`,
        diff.summary || snapshot.text.slice(0, 140),
        clickUrl || snapshot.pageUrl,
        rule.urlPattern,
      )
      results.push({ channel: '浏览器通知', ok: true, detail: '已弹出桌面通知' })
    } catch (err) {
      results.push({
        channel: '浏览器通知',
        ok: false,
        detail: err instanceof Error ? err.message : String(err),
      })
    }
  }

  if (rule.actions.webhook.enabled && rule.actions.webhook.url.trim()) {
    try {
      const vars: Record<string, string> = {
        'rule.id': rule.id,
        'rule.name': rule.name,
        'page.url': snapshot.pageUrl,
        'page.title': snapshot.pageTitle,
        'diff.summary': diff.summary || '',
        'diff.before': diff.before || '',
        'diff.after': diff.after || '',
        'diff.added': (diff.added_items || []).join('\n'),
        'diff.removed': (diff.removed_items || []).join('\n'),
        raw_text: snapshot.text,
        timestamp: nowIso,
      }
      for (const [k, v] of Object.entries(snapshot.fields || {})) {
        vars[`fields.${k}`] = v
      }
      const whRes = await sendCustomWebhook(rule.actions.webhook, vars)
      results.push({ channel: 'Webhook', ok: true, detail: whRes.detail })
    } catch (err) {
      results.push({
        channel: 'Webhook',
        ok: false,
        detail: err instanceof Error ? err.message : String(err),
      })
    }
  }

  return results
}

// ============================================================================
// Background Scheduled Patrol (works even when OA tab is closed!)
// ============================================================================

const pendingRuleXhrWaiters = new Map<
  string,
  Array<(res: { status: string; summary: string; triggered: boolean }) => void>
>()

function resolveRuleXhrWaiters(
  ruleId: string,
  res: { status: string; summary: string; triggered: boolean },
) {
  const list = pendingRuleXhrWaiters.get(ruleId)
  if (!list || list.length === 0) return
  pendingRuleXhrWaiters.delete(ruleId)
  for (const fn of list) {
    try {
      fn(res)
    } catch {
      // ignore
    }
  }
}

function waitForRuleXhrSnapshot(
  ruleId: string,
  timeoutMs = 16000,
): { promise: Promise<{ status: string; summary: string; triggered: boolean } | null>; cancel: () => void } {
  let settled = false
  let timer: ReturnType<typeof setTimeout> | null = null
  let resolverRef: ((res: { status: string; summary: string; triggered: boolean }) => void) | null = null

  const cleanup = () => {
    if (timer) {
      clearTimeout(timer)
      timer = null
    }
    if (resolverRef) {
      const list = pendingRuleXhrWaiters.get(ruleId)
      if (list) {
        const next = list.filter((fn) => fn !== resolverRef)
        if (next.length > 0) pendingRuleXhrWaiters.set(ruleId, next)
        else pendingRuleXhrWaiters.delete(ruleId)
      }
      resolverRef = null
    }
  }

  const promise = new Promise<{ status: string; summary: string; triggered: boolean } | null>((resolve) => {
    const onCapture = (res: { status: string; summary: string; triggered: boolean }) => {
      if (settled) return
      settled = true
      cleanup()
      resolve(res)
    }
    resolverRef = onCapture
    const list = pendingRuleXhrWaiters.get(ruleId) || []
    list.push(onCapture)
    pendingRuleXhrWaiters.set(ruleId, list)
    timer = setTimeout(() => {
      if (settled) return
      settled = true
      cleanup()
      resolve(null)
    }, timeoutMs)
  })

  return {
    promise,
    cancel: () => {
      if (settled) return
      settled = true
      cleanup()
    },
  }
}

async function waitForTabLoad(tabId: number, timeoutMs = 15000): Promise<chrome.tabs.Tab> {
  return new Promise((resolve, reject) => {
    const timer = setTimeout(() => {
      chrome.tabs.onUpdated.removeListener(onUpdated)
      reject(new Error('后台巡检标签页加载超时'))
    }, timeoutMs)

    const onUpdated = (updatedId: number, changeInfo: chrome.tabs.TabChangeInfo, tab: chrome.tabs.Tab) => {
      if (updatedId === tabId && changeInfo.status === 'complete') {
        clearTimeout(timer)
        chrome.tabs.onUpdated.removeListener(onUpdated)
        resolve(tab)
      }
    }
    chrome.tabs.onUpdated.addListener(onUpdated)
  })
}

/**
 * Neutralizes `beforeunload` dialogs ("重新加载站点？你所做的更改可能未保存。") across all
 * frames for a short 10s window strictly for extension-initiated reloads, then reloads the tab.
 */
async function prepareSilentBeforeUnloadBypass(tabId: number): Promise<void> {
  try {
    await chrome.scripting.executeScript({
      target: { tabId, allFrames: true },
      world: 'MAIN',
      func: () => {
        const BYPASS_KEY = '__ASTRORDER_SENTINEL_BYPASS_BEFOREUNLOAD_UNTIL__'
        const GUARD_KEY = '__ASTRORDER_SENTINEL_CAPTURE_GUARD__'
        const w = window as unknown as Record<string, unknown>
        w[BYPASS_KEY] = Date.now() + 10_000
        try {
          window.onbeforeunload = null
        } catch {
          // ignore
        }
        try {
          document.body?.removeAttribute('onbeforeunload')
          document.documentElement?.removeAttribute('onbeforeunload')
        } catch {
          // ignore
        }
        if (!w[GUARD_KEY]) {
          w[GUARD_KEY] = true
          try {
            window.addEventListener(
              'beforeunload',
              (ev: BeforeUnloadEvent) => {
                const until = Number(w[BYPASS_KEY] || 0)
                if (until > 0 && Date.now() < until) {
                  ev.stopImmediatePropagation()
                  try {
                    delete (ev as unknown as { returnValue?: unknown }).returnValue
                  } catch {
                    // ignore
                  }
                }
              },
              { capture: true },
            )
          } catch {
            // ignore
          }
        }
      },
    })
  } catch {
    // Ignore restricted pages (chrome://, discarded tabs, etc.)
  }
}

async function silentReloadTab(tabId: number): Promise<void> {
  await prepareSilentBeforeUnloadBypass(tabId)
  await chrome.tabs.reload(tabId)
}

async function reloadTabAndWait(tabId: number, timeoutMs = 15000): Promise<void> {
  const waitP = waitForTabLoad(tabId, timeoutMs).catch(() => null)
  await silentReloadTab(tabId)
  await waitP
}

/**
 * Prevents Chrome/Edge Memory Saver from auto-discarding tabs actively monitored by
 * Web Sentinel so background DOM/XHR listeners keep firing without needing user clicks.
 */
async function protectWatchedTabsFromDiscard(rules: WatchRule[], openTabs: chrome.tabs.Tab[]): Promise<void> {
  const protectedIds = new Set<number>()
  for (const rule of rules) {
    if (!rule.enabled) continue
    for (const tab of findMatchingOpenTabs(rule, openTabs)) {
      if (tab.id !== undefined && tab.autoDiscardable !== false && !protectedIds.has(tab.id)) {
        protectedIds.add(tab.id)
        await chrome.tabs.update(tab.id, { autoDiscardable: false }).catch(() => {})
      }
    }
  }
}

function findMatchingOpenTabs(rule: WatchRule, openTabs: chrome.tabs.Tab[]): chrome.tabs.Tab[] {
  const pattern = (rule.urlPattern || '').trim()
  const targetPrefix = (rule.targetUrl || '').trim().split('#')[0]
  return openTabs.filter((t) => {
    if (t.id === undefined || !t.url || !/^https?:\/\//i.test(t.url)) return false
    if (pattern) return matchesUrlPattern(t.url, pattern)
    if (targetPrefix && /^https?:\/\//i.test(targetPrefix)) {
      return t.url.split('#')[0] === targetPrefix || t.url.startsWith(targetPrefix)
    }
    return false
  })
}

async function recordRuleRefreshed(ruleId: string, now = Date.now()): Promise<void> {
  await patchRuleState(ruleId, { lastRefreshedAt: now })
}

async function sendTabMessageSafe<T>(
  tabId: number,
  message: unknown,
  options?: { timeoutMs?: number; retryInject?: boolean },
): Promise<T | undefined> {
  const timeoutMs = options?.timeoutMs ?? 8000
  const retryInject = options?.retryInject !== false
  try {
    return (await withTimeout(chrome.tabs.sendMessage(tabId, message), timeoutMs, '页面通信')) as T
  } catch (err) {
    const msg = err instanceof Error ? err.message : String(err)
    const isDisconnected =
      /receiving end does not exist|could not establish connection|message port closed/i.test(msg)
    if (retryInject && isDisconnected) {
      await ensureContentScriptOnTab(tabId).catch(() => {})
      return (await withTimeout(chrome.tabs.sendMessage(tabId, message), timeoutMs, '页面通信')) as T
    }
    throw err
  }
}

async function evaluateXhrPayload(
  rule: WatchRule,
  reqMeta: RecordedXhrRequest,
  status: number,
  bodyText: string,
  pageUrl: string,
  pageTitle: string,
  liveTab: chrome.tabs.Tab | undefined,
  forceRun: boolean,
  responseUrl?: string,
): Promise<{ handled: boolean; result?: { status: string; summary: string; triggered: boolean } }> {
  const effectivePageUrl = resolveRulePageUrl(rule, pageUrl, reqMeta.url) || pageUrl

  if (status === 401 || status === 403) {
    const res = await processSnapshot(
      {
        ruleId: rule.id,
        source: 'scheduled',
        pageUrl: effectivePageUrl,
        pageTitle,
        text: `接口返回 HTTP ${status}`,
        items: [],
        fields: { api_url: reqMeta.url, status: String(status) },
        matchedCount: 0,
        xhrRequest: reqMeta,
        authExpired: true,
        authReason: `接口 ${reqMeta.url} 返回 HTTP ${status}，需要重新登录`,
      },
      liveTab,
      forceRun,
    )
    return { handled: true, result: res }
  }

  if (!bodyText || looksLikeHtmlPayload(bodyText)) {
    if (rule.detectAuthExpiry && bodyText) {
      const authReason = isLikelyAuthRedirect(
        reqMeta.url,
        responseUrl || effectivePageUrl,
        '',
        bodyText.slice(0, 4000),
        rule.authRedirectPatterns,
      )
      if (authReason) {
        const res = await processSnapshot(
          {
            ruleId: rule.id,
            source: 'scheduled',
            pageUrl: effectivePageUrl,
            pageTitle,
            text: '',
            items: [],
            fields: { api_url: reqMeta.url },
            matchedCount: 0,
            xhrRequest: reqMeta,
            authExpired: true,
            authReason,
          },
          liveTab,
          forceRun,
        )
        return { handled: true, result: res }
      }
    }
    return { handled: false }
  }

  try {
    const json: unknown = JSON.parse(bodyText)
    const extracted = extractJsonPath(json, rule.xhrJsonPath)
    const normalized = normalizeXhrValue(extracted, rule.xhrItemField)
    const res = await processSnapshot(
      {
        ruleId: rule.id,
        source: 'scheduled',
        pageUrl: effectivePageUrl,
        pageTitle,
        text: normalized.text,
        items: normalized.items,
        fields: { api_url: reqMeta.url },
        matchedCount: normalized.items.length || (normalized.text ? 1 : 0),
        xhrRequest: reqMeta,
      },
      liveTab,
      forceRun,
    )
    return { handled: true, result: res }
  } catch {
    return { handled: false }
  }
}

async function runXhrRulePatrol(
  rule: WatchRule,
  liveTab: chrome.tabs.Tab | undefined,
  forceRun: boolean,
): Promise<{ status: string; summary: string; triggered: boolean }> {
  const states = await getRuleStates()
  let blueprint: RecordedXhrRequest | null = states[rule.id]?.lastXhrRequest || null
  let lastAttemptError = ''

  // 0. If matching live tab was discarded by browser Memory Saver, wake it before talking to it
  if (liveTab?.id !== undefined && liveTab.discarded) {
    try {
      await reloadTabAndWait(liveTab.id, 15000)
      await new Promise((r) => setTimeout(r, 2200))
    } catch {
      // Continue with fallback replay paths
    }
  }

  // 1. Prefer the freshest recorded XHR blueprint from the live tab (carries latest auth headers & POST body!)
  if (liveTab?.id !== undefined) {
    try {
      const resp = await sendTabMessageSafe<{ ok?: boolean; request?: RecordedXhrRequest | null }>(
        liveTab.id,
        {
          type: 'SENTINEL_GET_MATCHING_XHR',
          ruleId: rule.id,
          xhrUrlPattern: rule.xhrUrlPattern,
          xhrMethod: rule.xhrMethod,
        },
        { timeoutMs: 8000, retryInject: true },
      )
      if (resp?.ok && resp.request && (!blueprint || resp.request.capturedAt >= blueprint.capturedAt)) {
        blueprint = resp.request
      }
    } catch {
      // Content script may not be loaded on older tab; continue
    }
  }

  const pageUrl = resolveRulePageUrl(rule, liveTab?.url, blueprint?.url) || liveTab?.url || rule.targetUrl || rule.urlPattern
  const pageTitle = liveTab?.title || rule.name

  // 2. Replay the exact recorded XHR request (works for POST GraphQL, custom headers, body & cookies!)
  if (blueprint && rule.patrolMode !== 'background_tab') {
    // 2a. Fastest & most authentic: replay in liveTab's MAIN world (inherits page origin, cookies, Referer)
    if (liveTab?.id !== undefined) {
      try {
        const rep = await sendTabMessageSafe<{ ok?: boolean; status?: number; text?: string; error?: string }>(
          liveTab.id,
          {
            type: 'SENTINEL_API_REPLAY_FETCH',
            url: blueprint.url,
            method: blueprint.method || 'GET',
            headers: blueprint.headers || {},
            body: blueprint.method && blueprint.method !== 'GET' ? blueprint.body : undefined,
          },
          { timeoutMs: 12_000, retryInject: true },
        )
        if (rep && (rep.status || 0) > 0) {
          const evalRes = await evaluateXhrPayload(
            rule,
            { ...blueprint, capturedAt: Date.now() },
            rep.status || 0,
            rep.text || '',
            pageUrl,
            pageTitle,
            liveTab,
            forceRun,
          )
          if (evalRes.handled && evalRes.result) {
            return evalRes.result
          }
        } else if (rep?.error) {
          lastAttemptError = rep.error
        }
      } catch (err) {
        lastAttemptError = err instanceof Error ? err.message : String(err)
        // Fall through to service worker fetch / page reload
      }
    }

    // 2b. Service Worker credentialed replay with hard 12s timeout (prevents LAN/VPN blackhole hangs!)
    try {
      const method = (blueprint.method || 'GET').toUpperCase()
      const init: RequestInit = {
        method,
        credentials: 'include',
        redirect: 'follow',
        headers: blueprint.headers || {},
      }
      if (method !== 'GET' && method !== 'HEAD' && blueprint.body !== undefined) {
        init.body = blueprint.body
      }
      const resp = await fetchWithTimeout(blueprint.url, init, 12_000)
      const bodyText = await resp.text()
      const evalRes = await evaluateXhrPayload(
        rule,
        { ...blueprint, capturedAt: Date.now() },
        resp.status,
        bodyText,
        pageUrl,
        pageTitle,
        liveTab,
        forceRun,
        resp.url,
      )
      if (evalRes.handled && evalRes.result) {
        return evalRes.result
      }
      lastAttemptError = `接口返回非 JSON 内容（HTTP ${resp.status}），登录态可能已失效`
    } catch (err) {
      lastAttemptError = err instanceof Error ? err.message : String(err)
      // Fall through to live/background tab capture
    }
  }

  // 3. If no blueprint yet AND targetUrl itself is a direct GET JSON API matching xhrUrlPattern, try direct fetch
  const targetUrl = (rule.targetUrl || '').trim()
  const targetMatchesApi =
    Boolean(targetUrl && /^https?:\/\//i.test(targetUrl)) &&
    (!rule.xhrUrlPattern.trim() || matchesUrlPattern(targetUrl, rule.xhrUrlPattern)) &&
    (rule.xhrMethod === 'ANY' || rule.xhrMethod === 'GET')

  if (targetMatchesApi && rule.patrolMode !== 'background_tab') {
    try {
      const resp = await fetchWithTimeout(
        targetUrl,
        {
          method: 'GET',
          credentials: 'include',
          redirect: 'follow',
        },
        12_000,
      )
      const bodyText = await resp.text()
      const evalRes = await evaluateXhrPayload(
        rule,
        { url: targetUrl, method: 'GET', headers: {}, body: '', capturedAt: Date.now() },
        resp.status,
        bodyText,
        pageUrl,
        rule.name,
        liveTab,
        forceRun,
        resp.url || targetUrl,
      )
      if (evalRes.handled && evalRes.result) {
        return evalRes.result
      }
    } catch (err) {
      lastAttemptError = err instanceof Error ? err.message : String(err)
      // Fall through to SPA tab capture
    }
  }

  // 4. Live-tab reload or quiet background-tab load to let the SPA fire its real XHR & capture it!
  if (liveTab?.id !== undefined && rule.patrolMode !== 'background_tab') {
    const waiter = waitForRuleXhrSnapshot(rule.id, 16000)
    try {
      await recordRuleRefreshed(rule.id)
      await silentReloadTab(liveTab.id)
      const captured = await waiter.promise
      if (captured) return captured

      const curTab = await chrome.tabs.get(liveTab.id).catch(() => liveTab)
      if (rule.detectAuthExpiry && curTab?.url) {
        const authReason = isLikelyAuthRedirect(
          pageUrl,
          curTab.url,
          curTab.title || '',
          '',
          rule.authRedirectPatterns,
        )
        if (authReason) {
          return await processSnapshot(
            {
              ruleId: rule.id,
              source: 'scheduled',
              pageUrl: curTab.url,
              pageTitle: curTab.title || rule.name,
              text: '',
              items: [],
              fields: {},
              matchedCount: 0,
              authExpired: true,
              authReason,
            },
            curTab,
            forceRun,
          )
        }
      }
      const errMsg = `已刷新页面但 16 秒内未捕获到匹配「${rule.xhrUrlPattern || '接口'}」的 JSON 响应`
      await patchRuleState(rule.id, {
        lastCheckedAt: Date.now(),
        lastStatus: 'error',
        lastError: errMsg,
      })
      return { status: 'error', summary: errMsg, triggered: false }
    } catch (err) {
      waiter.cancel()
      const errMsg = err instanceof Error ? err.message : String(err)
      await patchRuleState(rule.id, {
        lastCheckedAt: Date.now(),
        lastStatus: 'error',
        lastError: errMsg,
      })
      return { status: 'error', summary: errMsg, triggered: false }
    }
  }

  const bgTabUrl = resolveRulePageUrl(rule, undefined, blueprint?.url) || targetUrl
  if (!bgTabUrl || !/^https?:\/\//i.test(bgTabUrl)) {
    const skipMsg = lastAttemptError
      ? `后台接口回放失败（${lastAttemptError}），且未打开匹配网页或填写目标 URL`
      : '未打开匹配网页且未填写巡检目标 URL（打开目标页触发一次接口后即可自动录制回放）'
    await patchRuleState(rule.id, {
      lastCheckedAt: Date.now(),
      lastStatus: lastAttemptError ? 'error' : 'skipped',
      lastError: skipMsg,
    })
    return {
      status: lastAttemptError ? 'error' : 'skipped',
      summary: skipMsg,
      triggered: false,
    }
  }

  // Quiet background tab load to intercept the SPA's XHR call
  let tempTabId: number | undefined
  const waiter = waitForRuleXhrSnapshot(rule.id, 18000)
  try {
    const created = await chrome.tabs.create({ url: bgTabUrl, active: false })
    tempTabId = created.id
    if (tempTabId === undefined) throw new Error('无法创建后台巡检标签页')
    const captured = await waiter.promise
    if (captured) return captured

    const curTab = await chrome.tabs.get(tempTabId).catch(() => null)
    const finalUrl = curTab?.url || bgTabUrl
    const finalTitle = curTab?.title || rule.name
    if (rule.detectAuthExpiry) {
      const authReason = isLikelyAuthRedirect(bgTabUrl, finalUrl, finalTitle, '', rule.authRedirectPatterns)
      if (authReason) {
        return await processSnapshot(
          {
            ruleId: rule.id,
            source: 'scheduled',
            pageUrl: finalUrl,
            pageTitle: finalTitle,
            text: '',
            items: [],
            fields: {},
            matchedCount: 0,
            authExpired: true,
            authReason,
          },
          undefined,
          forceRun,
        )
      }
    }
    const errMsg = lastAttemptError
      ? `接口回放失败（${lastAttemptError}），后台打开目标页 18 秒内也未捕获到 JSON 响应`
      : `后台静默打开目标页 18 秒内未捕获到匹配「${rule.xhrUrlPattern || '接口'}」的 JSON 响应`
    await patchRuleState(rule.id, {
      lastCheckedAt: Date.now(),
      lastStatus: 'error',
      lastError: errMsg,
    })
    return { status: 'error', summary: errMsg, triggered: false }
  } catch (err) {
    waiter.cancel()
    const errMsg = err instanceof Error ? err.message : String(err)
    await patchRuleState(rule.id, {
      lastCheckedAt: Date.now(),
      lastStatus: 'error',
      lastError: errMsg,
    })
    return { status: 'error', summary: errMsg, triggered: false }
  } finally {
    if (tempTabId !== undefined) {
      await chrome.tabs.remove(tempTabId).catch(() => {})
    }
  }
}

async function runSingleRulePatrol(
  rule: WatchRule,
  forceRun = false,
): Promise<{ status: string; summary: string; triggered: boolean }> {
  const openTabs = await chrome.tabs.query({})
  const liveTab = findMatchingOpenTabs(rule, openTabs)[0]

  // Dedicated 3-tier XHR patrol (live MAIN-world replay -> credentialed replay -> SPA reload / silent tab capture)
  if (rule.captureMode === 'xhr') {
    return await runXhrRulePatrol(rule, liveTab, forceRun)
  }

  // 1. Check if any live open tab already matches this DOM/list rule
  if (liveTab && liveTab.id !== undefined) {
    try {
      if (liveTab.discarded) {
        await reloadTabAndWait(liveTab.id, 15000)
        await new Promise((r) => setTimeout(r, 2200))
      } else if (rule.autoRefreshEnabled) {
        const states = await getRuleStates()
        const refreshMs = Math.max(1, rule.autoRefreshIntervalMin || 10) * 60 * 1000
        const lastRefreshed = states[rule.id]?.lastRefreshedAt || 0
        const dueForRefresh = forceRun || Date.now() - lastRefreshed >= refreshMs - 10_000
        let skipActive = false
        if (!forceRun && rule.autoRefreshSkipActiveTab && liveTab.active) {
          const focusedWin = await chrome.windows.getLastFocused().catch(() => null)
          if (focusedWin?.focused && focusedWin.id === liveTab.windowId) {
            skipActive = true
          }
        }
        if (dueForRefresh && !skipActive) {
          await reloadTabAndWait(liveTab.id, 15000)
          await recordRuleRefreshed(rule.id)
          await new Promise((r) => setTimeout(r, 2200))
        }
      }

      const resp = await sendTabMessageSafe<{ ok?: boolean; snapshot?: CapturedSnapshot }>(
        liveTab.id,
        {
          type: 'SENTINEL_EXTRACT_RULE',
          rule,
        },
        { timeoutMs: 8000, retryInject: true },
      )
      if (resp?.ok && resp.snapshot) {
        return await processSnapshot(resp.snapshot, liveTab, forceRun)
      }
    } catch {
      // Fall through to background patrol if content script wasn't injected yet
    }
  }

  const targetUrl = (rule.targetUrl || '').trim()
  if (!targetUrl || !/^https?:\/\//i.test(targetUrl)) {
    const skipMsg = '未配置后台巡检目标 URL（请打开目标页或填写完整 URL）'
    await patchRuleState(rule.id, {
      lastCheckedAt: Date.now(),
      lastStatus: 'skipped',
      lastError: skipMsg,
    })
    return { status: 'skipped', summary: skipMsg, triggered: false }
  }

  // 2. Fast credentialed Fetch patrol (great for server-rendered HTML OAs!)
  const useFetch = rule.patrolMode === 'fetch'
  if (useFetch) {
    try {
      const resp = await fetchWithTimeout(
        targetUrl,
        {
          method: 'GET',
          credentials: 'include',
          redirect: 'follow',
        },
        12_000,
      )
      if (resp.status === 401 || resp.status === 403) {
        return await processSnapshot(
          {
            ruleId: rule.id,
            source: 'scheduled',
            pageUrl: targetUrl,
            pageTitle: rule.name,
            text: '',
            items: [],
            fields: {},
            matchedCount: 0,
            authExpired: true,
            authReason: `后台巡检返回 HTTP ${resp.status}，需要重新登录`,
          },
          undefined,
          forceRun,
        )
      }
      const bodyText = await resp.text()
      if (rule.detectAuthExpiry) {
        const authReason = isLikelyAuthRedirect(
          targetUrl,
          resp.url || targetUrl,
          '',
          bodyText.slice(0, 4000),
          rule.authRedirectPatterns,
        )
        if (authReason) {
          return await processSnapshot(
            {
              ruleId: rule.id,
              source: 'scheduled',
              pageUrl: resp.url || targetUrl,
              pageTitle: rule.name,
              text: '',
              items: [],
              fields: {},
              matchedCount: 0,
              authExpired: true,
              authReason,
            },
            undefined,
            forceRun,
          )
        }
      }

      const parsed = await parseHtmlOffscreen(bodyText, rule)
      if (rule.detectAuthExpiry) {
        const titleAuth = isLikelyAuthRedirect(
          targetUrl,
          resp.url || targetUrl,
          parsed.title,
          bodyText.slice(0, 4000),
          rule.authRedirectPatterns,
        )
        if (titleAuth) {
          return await processSnapshot(
            {
              ruleId: rule.id,
              source: 'scheduled',
              pageUrl: resp.url || targetUrl,
              pageTitle: parsed.title || rule.name,
              text: '',
              items: [],
              fields: {},
              matchedCount: 0,
              authExpired: true,
              authReason: titleAuth,
            },
            undefined,
            forceRun,
          )
        }
      }
      return await processSnapshot(
        {
          ruleId: rule.id,
          source: 'scheduled',
          pageUrl: resp.url || targetUrl,
          pageTitle: parsed.title || rule.name,
          text: parsed.text,
          items: parsed.items,
          fields: parsed.fields,
          matchedCount: parsed.matchedCount,
        },
        undefined,
        forceRun,
      )
    } catch (err) {
      const errMsg = err instanceof Error ? err.message : String(err)
      await patchRuleState(rule.id, {
        lastCheckedAt: Date.now(),
        lastStatus: 'error',
        lastError: errMsg,
      })
      return { status: 'error', summary: errMsg, triggered: false }
    }
  }

  // 3. Quiet background tab patrol for complex SPAs (opens inactive tab, waits settle, extracts, closes!)
  let tempTabId: number | undefined
  try {
    const created = await chrome.tabs.create({ url: targetUrl, active: false })
    tempTabId = created.id
    if (tempTabId === undefined) throw new Error('无法创建后台巡检标签页')
    const loadedTab = await waitForTabLoad(tempTabId, 16000)
    // Wait briefly for SPA hydration / XHR render
    await new Promise((r) => setTimeout(r, 2500))
    const currentTab = await chrome.tabs.get(tempTabId)
    const finalUrl = currentTab.url || loadedTab.url || targetUrl
    const finalTitle = currentTab.title || loadedTab.title || rule.name

    if (rule.detectAuthExpiry) {
      const authReason = isLikelyAuthRedirect(targetUrl, finalUrl, finalTitle, '', rule.authRedirectPatterns)
      if (authReason) {
        return await processSnapshot(
          {
            ruleId: rule.id,
            source: 'scheduled',
            pageUrl: finalUrl,
            pageTitle: finalTitle,
            text: '',
            items: [],
            fields: {},
            matchedCount: 0,
            authExpired: true,
            authReason,
          },
          undefined,
          forceRun,
        )
      }
    }

    let resp = await sendTabMessageSafe<{ ok?: boolean; snapshot?: CapturedSnapshot }>(
      tempTabId,
      {
        type: 'SENTINEL_EXTRACT_RULE',
        rule,
      },
      { timeoutMs: 8000, retryInject: true },
    )
    // Give slower SPA dashboards one extra 2.5s hydration window when first pass matched 0 elements
    if (!resp?.ok || !resp.snapshot || resp.snapshot.matchedCount === 0) {
      await new Promise((r) => setTimeout(r, 2500))
      resp = await sendTabMessageSafe<{ ok?: boolean; snapshot?: CapturedSnapshot }>(
        tempTabId,
        {
          type: 'SENTINEL_EXTRACT_RULE',
          rule,
        },
        { timeoutMs: 8000, retryInject: true },
      )
    }

    if (resp?.ok && resp.snapshot && resp.snapshot.matchedCount > 0) {
      return await processSnapshot(resp.snapshot, undefined, forceRun)
    }
    const emptyMsg = '后台巡检页未匹配到目标选择器（页面可能需重新登录、正在加载或结构已变更）'
    await patchRuleState(rule.id, {
      lastCheckedAt: Date.now(),
      lastStatus: 'error',
      lastError: emptyMsg,
    })
    return { status: 'empty', summary: emptyMsg, triggered: false }
  } catch (err) {
    const errMsg = err instanceof Error ? err.message : String(err)
    await patchRuleState(rule.id, {
      lastCheckedAt: Date.now(),
      lastStatus: 'error',
      lastError: errMsg,
    })
    return { status: 'error', summary: errMsg, triggered: false }
  } finally {
    if (tempTabId !== undefined) {
      await chrome.tabs.remove(tempTabId).catch(() => {})
    }
  }
}

let patrolCycleInFlight = false
let lastWatchdogCheckAt = 0

async function runPatrolCycle(
  source: 'alarm' | 'watchdog' | 'manual' | 'startup',
  options?: { forceAll?: boolean; ignoreQuietHours?: boolean },
): Promise<{ checkedRules: number; skippedQuietRules: number; errorRules: number }> {
  const now = Date.now()
  if (patrolCycleInFlight) {
    return { checkedRules: 0, skippedQuietRules: 0, errorRules: 0 }
  }
  const prevHealth = await getPatrolHealth().catch((): PatrolHealth => ({}))
  if (!options?.forceAll && isPatrolLockActive(prevHealth.inProgressSince, now)) {
    return { checkedRules: 0, skippedQuietRules: 0, errorRules: 0 }
  }

  patrolCycleInFlight = true
  let checkedRules = 0
  let skippedQuietRules = 0
  let errorRules = 0
  let lastErrorMessage = ''

  try {
    const nextAlarmAt = await ensurePatrolAlarm(source === 'manual')
    await patchPatrolHealth({
      lastTickAt: now,
      lastTriggerSource: source,
      inProgressSince: now,
      ...(nextAlarmAt ? { nextAlarmAt } : {}),
    })

    void ensureRemoteCommandPoller()

    const [rules, states, settings, openTabs, focusedWin] = await Promise.all([
      getRules(),
      getRuleStates(),
      getSettings(),
      chrome.tabs.query({}),
      chrome.windows.getLastFocused().catch(() => null),
    ])
    const nowDate = new Date(now)
    const quietActive = !options?.ignoreQuietHours && isWithinQuietHours(nowDate, settings)

    // Keep all watched tabs protected from Chrome/Edge Memory Saver auto-discarding
    await protectWatchedTabsFromDiscard(rules, openTabs)

    // Pass 1: Periodic page auto-refresh (anti-freeze for OA / SPA tabs; runs independently of scheduleEnabled!)
    const reloadedTabIds = new Set<number>()
    const refreshedNonScheduledRules: Array<{ rule: WatchRule; tab: chrome.tabs.Tab }> = []
    const reloadPromises: Array<Promise<void>> = []
    for (const rule of rules) {
      if (!rule.enabled || !rule.autoRefreshEnabled) continue
      if (rule.respectQuietHours && quietActive) continue
      const refreshMs = Math.max(1, rule.autoRefreshIntervalMin || 10) * 60 * 1000
      const lastRefreshed = states[rule.id]?.lastRefreshedAt || 0
      if (!options?.forceAll && now - lastRefreshed < refreshMs - 10_000) continue

      const matchingTabs = findMatchingOpenTabs(rule, openTabs)
      if (matchingTabs.length === 0) continue

      let refreshedAny = false
      let firstRefreshedTab: chrome.tabs.Tab | undefined
      for (const tab of matchingTabs) {
        if (tab.id === undefined) continue
        if (
          !options?.forceAll &&
          rule.autoRefreshSkipActiveTab &&
          tab.active &&
          focusedWin?.focused &&
          focusedWin.id === tab.windowId
        ) {
          continue
        }
        if (!reloadedTabIds.has(tab.id)) {
          reloadedTabIds.add(tab.id)
          reloadPromises.push(reloadTabAndWait(tab.id, 15000).catch(() => {}))
        }
        if (!firstRefreshedTab) firstRefreshedTab = tab
        refreshedAny = true
      }
      if (refreshedAny) {
        await recordRuleRefreshed(rule.id, now)
        if (!rule.scheduleEnabled && firstRefreshedTab && (rule.captureMode === 'dom' || rule.captureMode === 'list')) {
          refreshedNonScheduledRules.push({ rule, tab: firstRefreshedTab })
        }
      }
    }

    // Wait for silently reloaded tabs to finish loading + SPA hydration before reading them
    if (reloadPromises.length > 0) {
      await Promise.allSettled(reloadPromises)
      await new Promise((r) => setTimeout(r, 3000))
    }

    // Proactively extract DOM/list snapshots for refreshed rules that don't have scheduleEnabled on
    for (const { rule, tab } of refreshedNonScheduledRules) {
      if (tab.id === undefined) continue
      try {
        const resp = await sendTabMessageSafe<{ ok?: boolean; snapshot?: CapturedSnapshot }>(
          tab.id,
          {
            type: 'SENTINEL_EXTRACT_RULE',
            rule,
          },
          { timeoutMs: 8000, retryInject: true },
        )
        if (resp?.ok && resp.snapshot && resp.snapshot.matchedCount > 0) {
          await processSnapshot(resp.snapshot, tab, false)
        }
      } catch {
        // Content script's own MutationObserver / initial check will still handle it
      }
    }

    // Pass 2: Scheduled background patrol (strictly isolated per rule with a hard 45s cap)
    const latestStates = reloadedTabIds.size > 0 ? await getRuleStates() : states
    for (const rule of rules) {
      if (!rule.enabled || !rule.scheduleEnabled) continue
      if (rule.respectQuietHours && quietActive) {
        skippedQuietRules++
        continue
      }
      if (!options?.forceAll && !isRuleDueForPatrol(rule, latestStates[rule.id], Date.now())) {
        continue
      }
      checkedRules++
      try {
        const res = await withTimeout(
          runSingleRulePatrol(rule, Boolean(options?.forceAll)),
          45_000,
          `规则「${rule.name}」巡检`,
        )
        if (res.status === 'error' || res.status === 'empty') {
          errorRules++
          lastErrorMessage = `${rule.name}：${res.summary}`
        }
      } catch (err) {
        errorRules++
        const errMsg = err instanceof Error ? err.message : String(err)
        lastErrorMessage = `${rule.name}：${errMsg}`
        await patchRuleState(rule.id, {
          lastCheckedAt: Date.now(),
          lastStatus: 'error',
          lastError: errMsg,
        }).catch(() => {})
      }
    }

    return { checkedRules, skippedQuietRules, errorRules }
  } catch (err) {
    lastErrorMessage = err instanceof Error ? err.message : String(err)
    return { checkedRules, skippedQuietRules, errorRules }
  } finally {
    patrolCycleInFlight = false
    const freshAlarm = await chrome.alarms.get(PATROL_ALARM_NAME).catch(() => undefined)
    await patchPatrolHealth({
      lastCompletedAt: Date.now(),
      inProgressSince: undefined,
      lastCheckedRules: checkedRules,
      lastSkippedQuietRules: skippedQuietRules,
      lastErrorRules: errorRules,
      lastErrorMessage: lastErrorMessage || undefined,
      ...(freshAlarm?.scheduledTime ? { nextAlarmAt: freshAlarm.scheduledTime } : {}),
    }).catch(() => {})
  }
}

function kickWatchdogIfStale() {
  const now = Date.now()
  if (now - lastWatchdogCheckAt < 30_000) return
  lastWatchdogCheckAt = now
  void (async () => {
    const [rules, health] = await Promise.all([getRules(), getPatrolHealth()])
    const hasActive = rules.some((r) => r.enabled && (r.scheduleEnabled || r.autoRefreshEnabled))
    await ensurePatrolAlarm()
    if (shouldTriggerWatchdogPatrol(health, Date.now(), hasActive)) {
      await runPatrolCycle('watchdog')
    }
  })()
}

chrome.alarms.onAlarm.addListener((alarm) => {
  if (alarm.name !== PATROL_ALARM_NAME) return
  void runPatrolCycle('alarm')
})

chrome.windows.onFocusChanged.addListener((windowId) => {
  if (windowId === chrome.windows.WINDOW_ID_NONE) return
  kickWatchdogIfStale()
})

chrome.tabs.onActivated.addListener(() => {
  kickWatchdogIfStale()
})

// ============================================================================
// Context Menus & Quick Clip ("快捷投喂")
// ============================================================================

async function runQuickClip(params: {
  tab?: chrome.tabs.Tab
  destination: 'agent' | 'todo' | 'im'
  mode?: 'existing' | 'new_session' | 'bot'
  sessionKey?: string
  agentId?: string
  bot?: string
  imChannel?: string
  text: string
  note?: string
  includeScreenshot?: boolean
  pageUrl?: string
  pageTitle?: string
}): Promise<{ ok: boolean; detail: string }> {
  const settings = await getSettings()
  const pageUrl = params.pageUrl || params.tab?.url || ''
  const pageTitle = params.pageTitle || params.tab?.title || pageUrl
  const combinedText = [params.note?.trim(), params.text.trim()].filter(Boolean).join('\n\n')
  const screenshotBase64 = params.includeScreenshot
    ? await tryCaptureVisibleScreenshot(params.tab?.windowId)
    : ''

  const actions: BridgeIngestPayload['actions'] = {
    dynamic_island: {
      enabled: true,
      kind: 'task_completed',
      title_template: '网页哨兵 · 快捷投喂已送达',
      message_template: `${pageTitle}`,
    },
  }

  if (params.destination === 'agent') {
    const mode = params.mode || (params.bot ? 'bot' : params.sessionKey ? 'existing' : 'new_session')
    actions.agent = {
      enabled: true,
      mode,
      session_key: params.sessionKey || settings.defaultClipSessionKey,
      agent_id: params.agentId || settings.defaultClipAgentId,
      bot: params.bot || settings.defaultClipBot,
      session_title: `[投喂] ${pageTitle.slice(0, 28)}`,
      prompt_template: `【网页快捷投喂】\n来源：${pageTitle}\n链接：${pageUrl}\n\n${combinedText}`,
      attach_screenshot: Boolean(screenshotBase64),
    }
  } else if (params.destination === 'todo') {
    actions.todo = {
      enabled: true,
      title_template: combinedText.slice(0, 80) || pageTitle,
      priority: 'high',
      due_today: true,
      project_key: 'web-sentinel',
    }
  } else if (params.destination === 'im') {
    actions.im = {
      enabled: true,
      channel: params.imChannel || settings.defaultClipIMChannel || '',
      message_template: `【网页速递 · ${pageTitle}】\n${combinedText.slice(0, 1200)}\n链接：${pageUrl}`,
      send_screenshot: Boolean(screenshotBase64),
    }
  }

  const resp = await sendEventToAstrorder(settings, {
    rule_id: 'quick-clip',
    rule_name: '快捷投喂',
    source: 'clip',
    page_url: pageUrl,
    page_title: pageTitle,
    raw_text: combinedText,
    diff: { summary: combinedText.slice(0, 120) || pageTitle },
    screenshot_base64: screenshotBase64 || undefined,
    timestamp: new Date().toISOString(),
    actions,
  })

  const firstAction = resp.event?.actions?.find((a) => a.kind !== 'dynamic_island')
  const ok = !firstAction || firstAction.status === 'ok'
  const detail = firstAction?.status === 'error' ? firstAction.error || '执行失败' : firstAction?.detail || '已送达星序'

  await appendLog({
    id: `clip_${Date.now().toString(36)}`,
    ruleId: 'quick-clip',
    ruleName: '快捷投喂',
    source: 'clip',
    pageUrl,
    pageTitle,
    summary: combinedText.slice(0, 120) || pageTitle,
    timestamp: new Date().toISOString(),
    results: [{ channel: params.destination, ok, detail }],
  })

  return { ok, detail }
}

chrome.contextMenus.onClicked.addListener((info, tab) => {
  void (async () => {
    if (info.menuItemId === MENU_PICK_NEW) {
      if (tab?.windowId !== undefined) {
        await chrome.sidePanel.open({ windowId: tab.windowId }).catch(() => {})
      }
      if (tab?.id !== undefined) {
        await chrome.tabs.sendMessage(tab.id, { type: 'SENTINEL_START_PICKER', listMode: false }).catch(() => {})
      }
      return
    }

    let text = (info.selectionText || info.linkUrl || '').trim()
    if (!text && tab?.id !== undefined) {
      try {
        const clip = (await chrome.tabs.sendMessage(tab.id, { type: 'SENTINEL_GET_PAGE_CLIP' })) as {
          bodyText?: string
        }
        text = clip?.bodyText?.slice(0, 2000) || tab.title || ''
      } catch {
        text = tab.title || info.pageUrl || ''
      }
    }

    const dest =
      info.menuItemId === MENU_CLIP_TODO
        ? 'todo'
        : info.menuItemId === MENU_CLIP_IM
          ? 'im'
          : 'agent'

    try {
      const res = await runQuickClip({
        tab,
        destination: dest,
        text,
        includeScreenshot: dest !== 'todo',
        pageUrl: info.pageUrl || tab?.url || '',
        pageTitle: tab?.title || info.pageUrl || '',
      })
      await sendTabToast(tab?.id, res.ok ? `星序哨兵：${res.detail}` : `发送失败：${res.detail}`, !res.ok)
    } catch (err) {
      const msg = err instanceof Error ? err.message : String(err)
      await sendTabToast(tab?.id, `星序哨兵发送失败：${msg}`, true)
    }
  })()
})

// ============================================================================
// Multi-Page Auto-Pagination Structured Scraper ("数据采集")
// ============================================================================

async function ensureContentScriptOnTab(tabId: number): Promise<void> {
  try {
    await chrome.tabs.sendMessage(tabId, { type: 'SENTINEL_STOP_PICKER' })
  } catch {
    await chrome.scripting.executeScript({
      target: { tabId, allFrames: true },
      files: ['content/content.js'],
    })
  }
}

async function deliverScrapeResultToAgent(
  task: ScrapeTask,
  result: ScrapeResult,
  tabId?: number,
): Promise<{ ok: boolean; detail: string }> {
  const settings = await getSettings()
  const delivery = buildScrapeDeliveryPayload(task, result)

  const mode = task.agentMode || (task.bot ? 'bot' : task.sessionKey ? 'existing' : 'new_session')
  const sessionKey = task.sessionKey || settings.defaultClipSessionKey
  const agentId = task.agentId || settings.defaultClipAgentId
  const bot = task.bot || settings.defaultClipBot

  const resp = await sendEventToAstrorder(settings, {
    rule_id: task.id,
    rule_name: task.name || '网页结构化采集',
    source: 'scrape',
    page_url: result.pageUrl,
    page_title: result.pageTitle,
    diff: {
      summary: `自动采集 ${result.pagesScraped} 页，共 ${result.rows.length} 条记录（字段：${result.columns.join('、') || '内容'}）`,
    },
    raw_text: delivery.prompt.slice(0, 8000),
    data_file_name: delivery.dataFileName,
    data_file_type: delivery.dataFileType,
    data_file_content: delivery.dataFileContent,
    scrape_rows: result.rows.length,
    scrape_pages: result.pagesScraped,
    timestamp: new Date().toISOString(),
    actions: {
      agent: {
        enabled: true,
        mode,
        session_key: sessionKey,
        agent_id: agentId,
        workspace: task.workspace || '',
        bot,
        session_title:
          task.sessionTitle
            ?.replace(/\{\{\s*task\.name\s*\}\}/g, task.name)
            .replace(/\{\{\s*scrape\.count\s*\}\}/g, String(result.rows.length)) ||
          `[采集] ${task.name}（${result.rows.length} 条）`,
        prompt_template: delivery.prompt,
      },
      dynamic_island: {
        enabled: true,
        kind: 'task_completed',
        title_template: `网页采集完成 · ${task.name}`,
        message_template: `共采集 ${result.pagesScraped} 页 / ${result.rows.length} 条，已投递给 Agent`,
      },
    },
  })

  const agentOutcome = resp.event?.actions?.find((a) => a.kind === 'agent')
  const ok = !agentOutcome || agentOutcome.status === 'ok'
  const detail =
    agentOutcome?.status === 'error'
      ? agentOutcome.error || '投递 Agent 失败'
      : agentOutcome?.detail || `已投递 ${result.rows.length} 条采集数据`

  await appendLog({
    id: `scrape_${Date.now().toString(36)}`,
    ruleId: task.id,
    ruleName: task.name,
    source: 'clip',
    pageUrl: result.pageUrl,
    pageTitle: result.pageTitle,
    summary: `翻页采集 ${result.pagesScraped} 页，共 ${result.rows.length} 条`,
    timestamp: new Date().toISOString(),
    results: [{ channel: 'Agent 采集投递', ok, detail }],
  })

  await sendTabToast(tabId, ok ? `星序采集：${detail}` : `投递失败：${detail}`, !ok)
  return { ok, detail }
}

async function tryAutoHealScrapeSelector(
  tabId: number,
  task: ScrapeTask,
  settings: ExtensionSettings,
): Promise<string | null> {
  if (!settings.serverUrl?.trim() || !settings.pairingToken?.trim()) return null
  try {
    const sniffResp = (await chrome.tabs.sendMessage(tabId, { type: 'SENTINEL_SNIFF_PAGE' })) as {
      ok?: boolean
      sniff?: PageSniffResult
    } | undefined
    const sniff = sniffResp?.sniff
    if (!sniff) return null
    const heal = await requestAIHeal(settings, {
      pageUrl: sniff.pageUrl,
      pageTitle: sniff.pageTitle,
      brokenSelector: task.itemSelector,
      expectedSample: task.name,
      domOutline: sniff.domOutline,
      candidateSelectors: sniff.candidates.map((c) => c.itemSelector),
    })
    const candidate = (heal.healed_selector || '').trim()
    if (candidate && candidate !== task.itemSelector) {
      return candidate
    }
  } catch {
    // Ignore auto-heal failures
  }
  return null
}

async function enrichCurrentPageByRowClick(
  tabId: number,
  task: ScrapeTask,
  pageRows: Array<Record<string, string>>,
  state: { drilled: number; maxDetails: number; startedAt: number; page: number; maxPages: number; totalSoFar: number },
): Promise<Array<Record<string, string>>> {
  const cfg = task.detailEnrich
  if (!cfg?.enabled || cfg.mode !== 'click_row') return pageRows
  const autoExtractBody = Boolean(cfg.autoExtractBody || !cfg.fields || cfg.fields.length === 0)
  const delayMs = Math.max(250, Math.min(8000, cfg.delayMs || 700))
  const out = pageRows.map((r) => ({ ...r }))

  for (let rowIndex = 0; rowIndex < out.length; rowIndex++) {
    if (state.drilled >= state.maxDetails) break
    if (await isScrapeCancelled()) break

    await setScrapeProgress({
      taskId: task.id,
      taskName: task.name,
      status: 'running',
      currentPage: state.page,
      maxPages: state.maxPages,
      rowCount: state.totalSoFar + out.length,
      lastPageAdded: 0,
      message: `第 ${state.page} 页 · 正在点击第 ${rowIndex + 1} 行下钻详情（累计 ${state.drilled + 1}/${state.maxDetails}）…`,
      previewRows: out.slice(Math.max(0, rowIndex - 4), rowIndex + 1),
      startedAt: state.startedAt,
      updatedAt: Date.now(),
    })

    // Watch if clicking the row spawns a new tab (window.open / target="_blank")
    let openedTabId: number | undefined
    const onTabCreated = (createdTab: chrome.tabs.Tab) => {
      if (createdTab.id !== undefined && createdTab.id !== tabId && openedTabId === undefined) {
        openedTabId = createdTab.id
      }
    }
    chrome.tabs.onCreated.addListener(onTabCreated)

    let clickRes:
      | { ok?: boolean; outcome?: 'modal' | 'navigated' | 'none'; newUrl?: string; values?: Record<string, string> }
      | undefined
    let channelClosedForNav = false
    try {
      await ensureContentScriptOnTab(tabId)
      clickRes = (await chrome.tabs.sendMessage(tabId, {
        type: 'SENTINEL_CLICK_ROW_FOR_DETAIL',
        itemSelector: task.itemSelector,
        rowIndex,
        clickTargetSelector: cfg.clickTargetSelector || '',
        closeModalSelector: cfg.closeModalSelector || '',
        fields: cfg.fields || [],
        autoExtractBody,
        waitMs: Math.max(1500, delayMs + 1200),
      })) as typeof clickRes
    } catch {
      // Full-page navigation closes the message channel immediately
      channelClosedForNav = true
    } finally {
      // Give window.open a brief window to fire onCreated if click returned fast
      if (openedTabId === undefined && clickRes?.outcome === 'none') {
        await new Promise((r) => setTimeout(r, 450))
      }
      chrome.tabs.onCreated.removeListener(onTabCreated)
    }

    try {
      if (clickRes?.outcome === 'modal' && clickRes.values) {
        // Case 1: OA Drawer / Modal opened & extracted inline
        for (const [k, v] of Object.entries(clickRes.values)) {
          if (v) out[rowIndex][k] = v
        }
        state.drilled++
      } else if (openedTabId !== undefined) {
        // Case 2: Clicking opened a new browser tab (OA detail window / target=_blank)
        try {
          await waitForTabLoad(openedTabId, 14000).catch(() => {})
          await new Promise((r) => setTimeout(r, 1200))
          await ensureContentScriptOnTab(openedTabId)
          const det = (await chrome.tabs.sendMessage(openedTabId, {
            type: 'SENTINEL_EXTRACT_DETAIL_FIELDS',
            fields: cfg.fields || [],
            autoExtractBody,
          })) as { ok?: boolean; values?: Record<string, string>; url?: string } | undefined
          if (det?.ok && det.values) {
            for (const [k, v] of Object.entries(det.values)) {
              if (v) out[rowIndex][k] = v
            }
          }
          if (det?.url && !out[rowIndex]['详情链接']) {
            out[rowIndex]['详情链接'] = det.url
          }
          state.drilled++
        } finally {
          await chrome.tabs.remove(openedTabId).catch(() => {})
          await chrome.tabs.update(tabId, { active: true }).catch(() => {})
        }
      } else if (clickRes?.outcome === 'navigated' || channelClosedForNav) {
        // Case 3: Same-tab SPA route push or full-page navigation -> extract & goBack()
        try {
          if (channelClosedForNav) {
            await waitForTabLoad(tabId, 14000).catch(() => {})
          }
          await new Promise((r) => setTimeout(r, 1100))
          await ensureContentScriptOnTab(tabId)
          const det = (await chrome.tabs.sendMessage(tabId, {
            type: 'SENTINEL_EXTRACT_DETAIL_FIELDS',
            fields: cfg.fields || [],
            autoExtractBody,
          })) as { ok?: boolean; values?: Record<string, string>; url?: string } | undefined
          if (det?.ok && det.values) {
            for (const [k, v] of Object.entries(det.values)) {
              if (v) out[rowIndex][k] = v
            }
          }
          if (det?.url && !out[rowIndex]['详情链接']) {
            out[rowIndex]['详情链接'] = det.url
          }
          state.drilled++
        } finally {
          await chrome.tabs.goBack(tabId).catch(() => {})
          await new Promise((r) => setTimeout(r, 1200))
          await ensureContentScriptOnTab(tabId).catch(() => {})
        }
      }
    } catch {
      // Continue remaining rows gracefully
    }

    await new Promise((r) => setTimeout(r, delayMs))
  }

  return out
}

async function enrichRowsWithDetailPages(
  task: ScrapeTask,
  rows: Array<Record<string, string>>,
  startedAt: number,
  pagesScraped: number,
  maxPages: number,
): Promise<Array<Record<string, string>>> {
  const cfg = task.detailEnrich
  if (!cfg?.enabled || cfg.mode === 'click_row') {
    return rows
  }
  const autoExtractBody = Boolean(cfg.autoExtractBody || !cfg.fields || cfg.fields.length === 0)
  if (!cfg.linkColumn?.trim() || (!autoExtractBody && (!cfg.fields || cfg.fields.length === 0))) {
    return rows
  }
  const linkCol = cfg.linkColumn.trim()
  const maxDetails = Math.max(1, Math.min(200, cfg.maxDetails || 30))
  const delayMs = Math.max(150, Math.min(8000, cfg.delayMs || 600))

  const targetIndices: number[] = []
  for (let i = 0; i < rows.length && targetIndices.length < maxDetails; i++) {
    const rawUrl = (rows[i][linkCol] || '').trim()
    if (/^https?:\/\//i.test(rawUrl)) {
      targetIndices.push(i)
    }
  }
  if (targetIndices.length === 0) return rows

  const out = rows.map((r) => ({ ...r }))
  let completed = 0

  const reportDetailProgress = async () => {
    await setScrapeProgress({
      taskId: task.id,
      taskName: task.name,
      status: 'running',
      currentPage: pagesScraped,
      maxPages,
      rowCount: out.length,
      lastPageAdded: 0,
      message: `二级详情页钻取中：${completed} / ${targetIndices.length}…`,
      previewRows: out.slice(-6),
      startedAt,
      updatedAt: Date.now(),
    })
  }
  await reportDetailProgress()

  if (cfg.mode === 'fetch') {
    const concurrency = 2
    let cursor = 0
    const worker = async () => {
      while (cursor < targetIndices.length) {
        if (await isScrapeCancelled()) return
        const rowIdx = targetIndices[cursor++]
        const url = out[rowIdx][linkCol]
        try {
          const resp = await fetch(url, { method: 'GET', credentials: 'include' })
          if (resp.ok) {
            const html = await resp.text()
            const extracted = await parseDetailHtmlOffscreen(html, url, cfg.fields || [], autoExtractBody)
            for (const [k, v] of Object.entries(extracted)) {
              if (v) out[rowIdx][k] = v
            }
          }
        } catch {
          // Skip unreachable detail pages cleanly
        }
        completed++
        await reportDetailProgress()
        await new Promise((r) => setTimeout(r, delayMs))
      }
    }
    await Promise.all(Array.from({ length: Math.min(concurrency, targetIndices.length) }, () => worker()))
    return out
  }

  // Quiet background tab drill-down (for JS-rendered detail pages)
  for (const rowIdx of targetIndices) {
    if (await isScrapeCancelled()) break
    const url = out[rowIdx][linkCol]
    let tempTabId: number | undefined
    try {
      const created = await chrome.tabs.create({ url, active: false })
      tempTabId = created.id
      if (tempTabId !== undefined) {
        await waitForTabLoad(tempTabId, 14000)
        await new Promise((r) => setTimeout(r, 1200))
        await ensureContentScriptOnTab(tempTabId)
        const resp = (await chrome.tabs.sendMessage(tempTabId, {
          type: 'SENTINEL_EXTRACT_DETAIL_FIELDS',
          fields: cfg.fields || [],
          autoExtractBody,
        })) as { ok?: boolean; values?: Record<string, string> } | undefined
        if (resp?.ok && resp.values) {
          for (const [k, v] of Object.entries(resp.values)) {
            if (v) out[rowIdx][k] = v
          }
        }
      }
    } catch {
      // Skip failed detail tab
    } finally {
      if (tempTabId !== undefined) {
        await chrome.tabs.remove(tempTabId).catch(() => {})
      }
    }
    completed++
    await reportDetailProgress()
    await new Promise((r) => setTimeout(r, delayMs))
  }
  return out
}

async function runScrapeTask(
  task: ScrapeTask,
  autoDeliver: boolean,
  options?: { resumeCheckpoint?: ScrapeCheckpoint; targetTabId?: number },
): Promise<ScrapeResult | null> {
  let activeTab: chrome.tabs.Tab | undefined
  if (options?.targetTabId !== undefined) {
    activeTab = await chrome.tabs.get(options.targetTabId).catch(() => undefined)
  }
  if (!activeTab) {
    ;[activeTab] = await chrome.tabs.query({ active: true, lastFocusedWindow: true })
  }
  if (!activeTab?.id || !activeTab.url || !/^https?:\/\//i.test(activeTab.url)) {
    await setScrapeProgress({
      taskId: task.id,
      taskName: task.name,
      status: 'error',
      currentPage: 0,
      maxPages: task.maxPages,
      rowCount: 0,
      lastPageAdded: 0,
      message: '请先切到要采集的普通网页（http/https）',
      previewRows: [],
      startedAt: Date.now(),
      updatedAt: Date.now(),
    })
    return null
  }

  const tabId = activeTab.id
  const startedAt = Date.now()
  const resume = options?.resumeCheckpoint
  const maxPages =
    task.mode === 'single' || task.paginationMode === 'none'
      ? 1
      : Math.max(1, Math.min(500, task.maxPages || 10))
  const maxItems = Math.max(1, Math.min(50000, task.maxItems || 1000))

  await setScrapeCancelled(false)
  let collected: Array<Record<string, string>> = resume ? [...resume.rows] : []
  let pagesScraped = resume ? resume.currentPage : 0
  const startPageNum = resume ? Math.max(1, resume.currentPage + 1) : 1
  let stoppedByUser = false
  let lastPageUrl = resume?.pageUrl || activeTab.url || ''
  let lastPageTitle = resume?.pageTitle || activeTab.title || lastPageUrl
  let consecutiveEmptyAdds = 0
  let effectiveTask: ScrapeTask = task

  await setScrapeProgress({
    taskId: task.id,
    taskName: task.name,
    status: 'running',
    currentPage: startPageNum,
    maxPages,
    rowCount: collected.length,
    lastPageAdded: 0,
    message: resume
      ? `从第 ${startPageNum} 页断点继续（已恢复 ${collected.length} 条）…`
      : task.paginationMode === 'api_replay'
        ? '准备通过 API 协议直采引擎发起高速翻页请求…'
        : '准备连接当前页面并提取第 1 页…',
    previewRows: collected.slice(-6),
    startedAt,
    updatedAt: Date.now(),
  })

  const persistCheckpoint = async (curPage: number) => {
    const cp: ScrapeCheckpoint = {
      taskId: effectiveTask.id,
      taskName: effectiveTask.name,
      tabId,
      pageUrl: lastPageUrl,
      pageTitle: lastPageTitle,
      currentPage: curPage,
      maxPages,
      columns: collectColumns(collected, effectiveTask.fields),
      rows: collected,
      seenFingerprints: [],
      updatedAt: new Date().toISOString(),
    }
    await setScrapeCheckpoint(cp)
  }

  try {
    const settings = await getSettings()

    // Mode 0: API Protocol Direct Replay (50~100x faster, zero DOM rendering!)
    if (effectiveTask.paginationMode === 'api_replay') {
      const apiCfg = effectiveTask.apiReplay
      if (!apiCfg?.urlTemplate?.trim()) {
        throw new Error('请先在 API 协议直采设置中选择已录制的接口或填写接口 URL')
      }
      await ensureContentScriptOnTab(tabId)
      const apiDelay = Math.max(120, Math.min(5000, effectiveTask.waitMs || 350))

      for (let page = startPageNum; page <= maxPages; page++) {
        if (await isScrapeCancelled()) {
          stoppedByUser = true
          break
        }
        const req = buildReplayRequest(apiCfg, page)
        const resp = (await chrome.tabs.sendMessage(tabId, {
          type: 'SENTINEL_API_REPLAY_FETCH',
          url: req.url,
          method: req.method,
          headers: req.headers,
          body: req.body,
        })) as { ok?: boolean; status?: number; text?: string; error?: string } | undefined

        if (!resp?.ok) {
          if (resp?.status === 401 || resp?.status === 403) {
            stoppedByUser = true
            await sendTabToast(tabId, `API 返回 HTTP ${resp.status}，登录态可能过期，已保存断点`, true)
            break
          }
          throw new Error(resp?.error || `API 直采第 ${page} 页失败（HTTP ${resp?.status || 0}）`)
        }

        let parsedJson: unknown
        try {
          parsedJson = JSON.parse(resp.text || 'null')
        } catch {
          throw new Error(`第 ${page} 页接口未返回有效 JSON`)
        }
        const pageRows = extractApiRows(parsedJson, apiCfg.arrayPath, apiCfg.fieldMap || [])
        const { merged, addedCount } = mergeScrapeRows(
          collected,
          pageRows,
          effectiveTask.dedupeByRow !== false,
          maxItems,
        )
        collected = merged
        pagesScraped = page
        await persistCheckpoint(page)

        await setScrapeProgress({
          taskId: effectiveTask.id,
          taskName: effectiveTask.name,
          status: 'running',
          currentPage: page,
          maxPages,
          rowCount: collected.length,
          lastPageAdded: addedCount,
          message: `⚡ API 协议直采第 ${page} / ${maxPages} 页（本页 +${addedCount}，累计 ${collected.length} 条）`,
          previewRows: collected.slice(-6),
          startedAt,
          updatedAt: Date.now(),
        })

        if (collected.length >= maxItems || page >= maxPages || pageRows.length === 0 || addedCount === 0) {
          break
        }
        const jitter = effectiveTask.humanDelayJitter ? Math.floor(Math.random() * 250) : 0
        await new Promise((r) => setTimeout(r, apiDelay + jitter))
      }
    } else if (effectiveTask.paginationMode === 'all_matching_tabs') {
      // Mode A: Batch-harvest all already-opened matching tabs in this window
      const winTabs = await chrome.tabs.query({ windowId: activeTab.windowId })
      let pattern = (effectiveTask.urlPattern || '').trim()
      if (!pattern) {
        try {
          pattern = `${new URL(activeTab.url).origin}/*`
        } catch {
          pattern = '*'
        }
      }
      const matchedTabs = winTabs.filter(
        (t) => t.id !== undefined && t.url && /^https?:\/\//i.test(t.url) && matchesUrlPattern(t.url, pattern),
      )
      const totalTabs = Math.min(maxPages, Math.max(1, matchedTabs.length))

      for (let idx = Math.max(0, startPageNum - 1); idx < totalTabs; idx++) {
        if (await isScrapeCancelled()) {
          stoppedByUser = true
          break
        }
        const t = matchedTabs[idx]
        if (t.id === undefined) continue
        try {
          await ensureContentScriptOnTab(t.id)
          if (effectiveTask.preScrollPage) {
            await chrome.tabs.sendMessage(t.id, { type: 'SENTINEL_SCRAPE_PRESCROLL' }).catch(() => {})
          }
          const extracted = (await chrome.tabs.sendMessage(t.id, {
            type: 'SENTINEL_SCRAPE_EXTRACT_PAGE',
            task: effectiveTask,
          })) as {
            ok?: boolean
            pageUrl?: string
            pageTitle?: string
            rows?: Array<Record<string, string>>
            challengeDetected?: string
          } | undefined
          if (extracted?.challengeDetected) {
            stoppedByUser = true
            break
          }
          const tabRows = (extracted?.rows || []).map((r) => ({
            ...r,
            来源页面: r['来源页面'] || extracted?.pageTitle || t.title || '',
            页面链接: r['页面链接'] || extracted?.pageUrl || t.url || '',
          }))
          const { merged, addedCount } = mergeScrapeRows(
            collected,
            tabRows,
            effectiveTask.dedupeByRow !== false,
            maxItems,
          )
          collected = merged
          pagesScraped = idx + 1
          await persistCheckpoint(pagesScraped)
          await setScrapeProgress({
            taskId: effectiveTask.id,
            taskName: effectiveTask.name,
            status: 'running',
            currentPage: idx + 1,
            maxPages: totalTabs,
            rowCount: collected.length,
            lastPageAdded: addedCount,
            message: `已采集第 ${idx + 1} / ${totalTabs} 个标签页（累计 ${collected.length} 条）`,
            previewRows: collected.slice(-6),
            startedAt,
            updatedAt: Date.now(),
          })
        } catch {
          // Skip tabs that cannot be scripted
        }
      }
    } else {
      // Mode B: DOM Multi-Page Pagination (click_next / scroll_load / none) with Auto-Healing & Checkpoints
      await ensureContentScriptOnTab(tabId)
      const clickDetailState = {
        drilled: 0,
        maxDetails: Math.max(1, Math.min(200, effectiveTask.detailEnrich?.maxDetails || 20)),
        startedAt,
        page: 1,
        maxPages,
        totalSoFar: collected.length,
      }

      for (let page = startPageNum; page <= maxPages; page++) {
        if (await isScrapeCancelled()) {
          stoppedByUser = true
          break
        }

        if (effectiveTask.preScrollPage) {
          await setScrapeProgress({
            taskId: effectiveTask.id,
            taskName: effectiveTask.name,
            status: 'running',
            currentPage: page,
            maxPages,
            rowCount: collected.length,
            lastPageAdded: 0,
            message: `第 ${page} 页：正在慢速滚屏以触发懒加载商品与主图…`,
            previewRows: collected.slice(-6),
            startedAt,
            updatedAt: Date.now(),
          })
          await chrome.tabs.sendMessage(tabId, { type: 'SENTINEL_SCRAPE_PRESCROLL' }).catch(() => {})
        }

        let extracted = (await chrome.tabs.sendMessage(tabId, {
          type: 'SENTINEL_SCRAPE_EXTRACT_PAGE',
          task: effectiveTask,
        })) as {
          ok?: boolean
          pageUrl?: string
          pageTitle?: string
          rows?: Array<Record<string, string>>
          pageFingerprint?: string
          nextPageFound?: boolean
          nextPageDisabled?: boolean
          challengeDetected?: string
        } | undefined

        // Selector Auto-Healing when page 1 yields 0 rows!
        if (
          page === 1 &&
          effectiveTask.mode === 'list' &&
          effectiveTask.itemSelector.trim() &&
          extracted?.ok &&
          !extracted.challengeDetected &&
          (extracted.rows?.length || 0) === 0
        ) {
          await setScrapeProgress({
            taskId: effectiveTask.id,
            taskName: effectiveTask.name,
            status: 'running',
            currentPage: 1,
            maxPages,
            rowCount: collected.length,
            lastPageAdded: 0,
            message: '检测到原选择器失效，正在呼叫 AI 自动自愈修复选择器…',
            previewRows: collected.slice(-6),
            startedAt,
            updatedAt: Date.now(),
          })
          const healed = await tryAutoHealScrapeSelector(tabId, effectiveTask, settings)
          if (healed) {
            effectiveTask = { ...effectiveTask, itemSelector: healed }
            const retry = (await chrome.tabs.sendMessage(tabId, {
              type: 'SENTINEL_SCRAPE_EXTRACT_PAGE',
              task: effectiveTask,
            })) as typeof extracted
            if (retry?.ok && (retry.rows?.length || 0) > 0) {
              extracted = retry
              await upsertScrapeTask(effectiveTask).catch(() => {})
              await sendTabToast(tabId, `AI 已自动自愈选择器并恢复提取（命中 ${retry.rows!.length} 条）`)
            }
          }
        }

        if (!extracted?.ok) {
          throw new Error(`第 ${page} 页提取失败（请确认选择器有效并保持页面打开）`)
        }

        if (extracted.challengeDetected) {
          stoppedByUser = true
          await persistCheckpoint(pagesScraped)
          await sendTabToast(tabId, `${extracted.challengeDetected}（已保存断点，完成验证后可一键继续）`, true)
          break
        }

        pagesScraped = page
        lastPageUrl = extracted.pageUrl || lastPageUrl
        lastPageTitle = extracted.pageTitle || lastPageTitle

        let pageRows = extracted.rows || []
        if (
          effectiveTask.detailEnrich?.enabled &&
          effectiveTask.detailEnrich.mode === 'click_row' &&
          pageRows.length > 0 &&
          clickDetailState.drilled < clickDetailState.maxDetails
        ) {
          clickDetailState.page = page
          clickDetailState.totalSoFar = collected.length
          pageRows = await enrichCurrentPageByRowClick(tabId, effectiveTask, pageRows, clickDetailState)
          if (await isScrapeCancelled()) {
            stoppedByUser = true
          }
        }

        const { merged, addedCount } = mergeScrapeRows(
          collected,
          pageRows,
          effectiveTask.dedupeByRow !== false,
          maxItems,
        )
        collected = merged
        await persistCheckpoint(page)

        await setScrapeProgress({
          taskId: effectiveTask.id,
          taskName: effectiveTask.name,
          status: 'running',
          currentPage: page,
          maxPages,
          rowCount: collected.length,
          lastPageAdded: addedCount,
          message: `已完成第 ${page} / ${maxPages} 页（本页新增 ${addedCount} 条，累计 ${collected.length} 条）`,
          previewRows: collected.slice(-6),
          startedAt,
          updatedAt: Date.now(),
        })

        if (
          stoppedByUser ||
          collected.length >= maxItems ||
          page >= maxPages ||
          effectiveTask.paginationMode === 'none' ||
          effectiveTask.mode === 'single'
        ) {
          break
        }

        if (page > startPageNum && addedCount === 0) {
          consecutiveEmptyAdds++
          if (effectiveTask.paginationMode === 'click_next' || consecutiveEmptyAdds >= 2) {
            break
          }
        } else {
          consecutiveEmptyAdds = 0
        }

        if (effectiveTask.paginationMode === 'click_next') {
          if (!extracted.nextPageFound || extracted.nextPageDisabled) {
            break
          }
        }

        if (await isScrapeCancelled()) {
          stoppedByUser = true
          break
        }

        if (effectiveTask.humanDelayJitter) {
          const jitterMs = 450 + Math.floor(Math.random() * 1250)
          await new Promise((r) => setTimeout(r, jitterMs))
        }

        await setScrapeProgress({
          taskId: effectiveTask.id,
          taskName: effectiveTask.name,
          status: 'running',
          currentPage: page,
          maxPages,
          rowCount: collected.length,
          lastPageAdded: addedCount,
          message:
            effectiveTask.paginationMode === 'scroll_load'
              ? `正在向下滚动加载第 ${page + 1} 批数据…`
              : `正在点击翻页前往第 ${page + 1} 页…`,
          previewRows: collected.slice(-6),
          startedAt,
          updatedAt: Date.now(),
        })

        try {
          const adv = (await chrome.tabs.sendMessage(tabId, {
            type: 'SENTINEL_SCRAPE_ADVANCE',
            task: effectiveTask,
            prevFingerprint: extracted.pageFingerprint || '',
          })) as { ok?: boolean; advanced?: boolean; reason?: string } | undefined

          if (!adv?.advanced) {
            break
          }
        } catch {
          try {
            await waitForTabLoad(tabId, 16000)
            await new Promise((r) => setTimeout(r, Math.max(800, effectiveTask.waitMs || 1500)))
            await ensureContentScriptOnTab(tabId)
          } catch {
            break
          }
        }
      }
    }

    // Two-stage detail page drill-down if enabled!
    if (!stoppedByUser && effectiveTask.detailEnrich?.enabled && collected.length > 0) {
      collected = await enrichRowsWithDetailPages(
        effectiveTask,
        collected,
        startedAt,
        pagesScraped,
        maxPages,
      )
    }

    const redacts = [...(settings.globalRedactPatterns || []), ...(effectiveTask.redactPatterns || [])]
    const cleanRows = redactScrapeRows(collected, redacts)
    const columns = collectColumns(cleanRows, effectiveTask.fields)

    const result: ScrapeResult = {
      id: `sres_${Date.now().toString(36)}`,
      taskId: effectiveTask.id,
      taskName: effectiveTask.name,
      pageUrl: lastPageUrl,
      pageTitle: lastPageTitle,
      pagesScraped,
      stoppedByUser,
      columns,
      rows: cleanRows,
      createdAt: new Date().toISOString(),
    }
    await setLastScrapeResult(result)

    if (!stoppedByUser) {
      await setScrapeCheckpoint(null)
    } else if (collected.length > 0) {
      await persistCheckpoint(pagesScraped)
    }

    let finalMessage = stoppedByUser
      ? `已暂停并保存断点：共保留 ${pagesScraped} 页 / ${cleanRows.length} 条数据`
      : `采集完成：共 ${pagesScraped} 页 / ${cleanRows.length} 条数据`

    if (autoDeliver && cleanRows.length > 0) {
      try {
        const delRes = await deliverScrapeResultToAgent(effectiveTask, result, tabId)
        finalMessage = delRes.ok
          ? `${finalMessage} · ${delRes.detail}`
          : `${finalMessage}（投递失败：${delRes.detail}）`
      } catch (err) {
        finalMessage = `${finalMessage}（投递失败：${err instanceof Error ? err.message : String(err)}）`
      }
    } else {
      await sendTabToast(tabId, finalMessage)
    }

    await setScrapeProgress({
      taskId: effectiveTask.id,
      taskName: effectiveTask.name,
      status: stoppedByUser ? 'stopped' : 'done',
      currentPage: pagesScraped,
      maxPages,
      rowCount: cleanRows.length,
      lastPageAdded: 0,
      message: finalMessage,
      previewRows: cleanRows.slice(0, 8),
      startedAt,
      updatedAt: Date.now(),
    })
    return result
  } catch (err) {
    const msg = err instanceof Error ? err.message : String(err)
    if (collected.length > 0) {
      await persistCheckpoint(pagesScraped)
    }
    await setScrapeProgress({
      taskId: effectiveTask.id,
      taskName: effectiveTask.name,
      status: 'error',
      currentPage: pagesScraped,
      maxPages,
      rowCount: collected.length,
      lastPageAdded: 0,
      message: `采集中断：${msg}${collected.length > 0 ? '（已保留断点，可一键续采）' : ''}`,
      previewRows: collected.slice(0, 6),
      startedAt,
      updatedAt: Date.now(),
    })
    await sendTabToast(tabId, `采集失败：${msg}`, true)
    return null
  }
}

// ============================================================================
// Web Sentinel 2.0: Agent Remote Control Poller (list_tabs / sniff_page / run_scrape)
// ============================================================================

let remotePollRunning = false

async function collectOpenTabSummaries(): Promise<
  Array<{ id: number; title: string; url: string; active?: boolean }>
> {
  const tabs = await chrome.tabs.query({})
  return tabs
    .filter((t) => t.id !== undefined && t.url && /^https?:\/\//i.test(t.url))
    .slice(0, 30)
    .map((t) => ({
      id: t.id!,
      title: (t.title || t.url || '').slice(0, 120),
      url: t.url || '',
      active: Boolean(t.active),
    }))
}

async function resolveRemoteTargetTab(tabIdRaw: unknown): Promise<chrome.tabs.Tab | undefined> {
  const numericId = typeof tabIdRaw === 'number' ? tabIdRaw : Number(tabIdRaw)
  if (Number.isInteger(numericId) && numericId > 0) {
    const t = await chrome.tabs.get(numericId).catch(() => undefined)
    if (t?.id && t.url && /^https?:\/\//i.test(t.url)) return t
  }
  const [active] = await chrome.tabs.query({ active: true, lastFocusedWindow: true })
  if (active?.id && active.url && /^https?:\/\//i.test(active.url)) return active
  const all = await chrome.tabs.query({})
  return all.find((t) => t.id !== undefined && t.url && /^https?:\/\//i.test(t.url))
}

async function executeRemoteCommand(settings: ExtensionSettings, cmd: RemoteCommand): Promise<void> {
  try {
    if (cmd.action === 'list_tabs') {
      const tabs = await collectOpenTabSummaries()
      await postRemoteCommandResult(settings, cmd.id, { ok: true, data: { tabs } })
      return
    }

    if (cmd.action === 'sniff_page') {
      const tab = await resolveRemoteTargetTab(cmd.payload?.tab_id)
      if (!tab?.id) {
        await postRemoteCommandResult(settings, cmd.id, { ok: false, error: '未找到可嗅探的 http/https 标签页' })
        return
      }
      await ensureContentScriptOnTab(tab.id)
      const resp = (await chrome.tabs.sendMessage(tab.id, { type: 'SENTINEL_SNIFF_PAGE' })) as {
        ok?: boolean
        sniff?: PageSniffResult
        error?: string
      } | undefined
      if (!resp?.ok || !resp.sniff) {
        await postRemoteCommandResult(settings, cmd.id, { ok: false, error: resp?.error || '页面嗅探失败' })
        return
      }
      await postRemoteCommandResult(settings, cmd.id, {
        ok: true,
        data: {
          tab_id: tab.id,
          page_url: resp.sniff.pageUrl,
          page_title: resp.sniff.pageTitle,
          candidates: resp.sniff.candidates,
          next_page_candidates: resp.sniff.nextPageCandidates,
          recorded_apis: resp.sniff.recordedApis.map((a) => ({
            url: a.url,
            method: a.method,
            array_paths: a.arrayPaths,
          })),
        },
      })
      return
    }

    if (cmd.action === 'run_scrape') {
      const tab = await resolveRemoteTargetTab(cmd.payload?.tab_id)
      if (!tab?.id || !tab.url) {
        await postRemoteCommandResult(settings, cmd.id, { ok: false, error: '未找到可采集的 http/https 标签页' })
        return
      }
      await ensureContentScriptOnTab(tab.id)
      const sniffResp = (await chrome.tabs.sendMessage(tab.id, { type: 'SENTINEL_SNIFF_PAGE' })) as {
        ok?: boolean
        sniff?: PageSniffResult
      } | undefined
      const sniff = sniffResp?.sniff
      if (!sniff) {
        await postRemoteCommandResult(settings, cmd.id, { ok: false, error: '无法嗅探目标页面结构' })
        return
      }

      const goal = String(cmd.payload?.goal || '提取页面列表结构化数据').trim()
      const plan = await requestAIPlan(settings, { goal, mode: 'scrape', sniff })
      const task = createEmptyScrapeTask({
        urlPattern: tab.url.split('#')[0],
        name: plan.task_name || plan.name || tab.title || '远程采集',
      })
      task.itemSelector = plan.item_selector
      task.fields = (plan.fields || []).map((f, idx) => ({
        id: `rf_${idx}_${Date.now().toString(36)}`,
        name: f.name,
        selector: f.selector,
        extractType: f.extract_type || 'text',
      }))
      if (plan.detail_enrich?.enabled) {
        task.detailEnrich = {
          enabled: true,
          mode: plan.detail_enrich.mode || (plan.detail_enrich.link_column ? 'tab' : 'click_row'),
          linkColumn: plan.detail_enrich.link_column || '',
          clickTargetSelector: plan.detail_enrich.click_target_selector || '',
          autoExtractBody: plan.detail_enrich.auto_extract_body !== false,
          maxDetails: plan.detail_enrich.max_details || 20,
          delayMs: plan.detail_enrich.delay_ms || 650,
          fields: (plan.detail_enrich.fields || []).map((df, idx) => ({
            id: `rdf_${idx}_${Date.now().toString(36)}`,
            name: df.name,
            selector: df.selector,
            extractType: df.extract_type || 'text',
          })),
        }
      }
      task.paginationMode = plan.pagination_mode || 'none'
      task.nextPageSelector = plan.next_page_selector || ''
      const maxPagesReq = Number(cmd.payload?.max_pages)
      const maxItemsReq = Number(cmd.payload?.max_items)
      task.maxPages = Number.isFinite(maxPagesReq) && maxPagesReq > 0 ? Math.min(50, maxPagesReq) : plan.max_pages || 5
      task.maxItems = Number.isFinite(maxItemsReq) && maxItemsReq > 0 ? Math.min(5000, maxItemsReq) : 200

      await chrome.tabs
        .sendMessage(tab.id, {
          type: 'SENTINEL_PREVIEW_HIGHLIGHT',
          itemSelector: task.itemSelector,
          nextSelector: task.nextPageSelector,
          message: `星序 Agent 正在远程采集：${task.name}`,
        })
        .catch(() => {})

      const result = await runScrapeTask(task, false, { targetTabId: tab.id })
      if (!result) {
        await postRemoteCommandResult(settings, cmd.id, { ok: false, error: '远程采集未返回结果' })
        return
      }

      let finalRows = result.rows
      let finalCols = result.columns
      let cleanedSummary = ''
      if (cmd.payload?.auto_clean && finalRows.length > 0) {
        try {
          const cleaned = await requestAIClean(settings, {
            columns: finalCols,
            rows: finalRows.slice(0, 150),
            goal,
          })
          if (cleaned.rows?.length) {
            finalRows = cleaned.rows
            finalCols = [...finalCols, ...(cleaned.added_columns || [])]
            cleanedSummary = cleaned.summary || ''
          }
        } catch {
          // keep raw rows if AI clean unavailable
        }
      }

      let seriesIngested = 0
      let seriesAlerts: unknown[] = []
      if (cmd.payload?.track_price && finalRows.length > 0) {
        try {
          const tracked = await ingestPriceSeries(settings, {
            sourceRule: task.name,
            pageUrl: result.pageUrl,
            rows: finalRows.slice(0, 200),
          })
          seriesIngested = tracked.ingested
          seriesAlerts = tracked.alerts || []
        } catch {
          // ignore series errors
        }
      }

      await postRemoteCommandResult(settings, cmd.id, {
        ok: true,
        data: {
          task_name: task.name,
          plan_explanation: plan.explanation,
          page_url: result.pageUrl,
          page_title: result.pageTitle,
          pages_scraped: result.pagesScraped,
          row_count: finalRows.length,
          columns: finalCols,
          rows: finalRows.slice(0, 150),
          cleaned_summary: cleanedSummary || undefined,
          series_ingested: seriesIngested || undefined,
          series_alerts: seriesAlerts.length > 0 ? seriesAlerts : undefined,
        },
      })
      return
    }

    await postRemoteCommandResult(settings, cmd.id, { ok: false, error: `未知远程指令: ${cmd.action}` })
  } catch (err) {
    await postRemoteCommandResult(settings, cmd.id, {
      ok: false,
      error: err instanceof Error ? err.message : String(err),
    }).catch(() => {})
  }
}

async function ensureRemoteCommandPoller(): Promise<void> {
  if (remotePollRunning) return
  remotePollRunning = true
  try {
    // Poll up to 4 long-poll cycles (~50s) per SW wake; alarm re-triggers continuously
    for (let round = 0; round < 4; round++) {
      const settings = await getSettings()
      if (!settings.serverUrl?.trim() || !settings.pairingToken?.trim()) {
        break
      }
      try {
        const tabs = await collectOpenTabSummaries()
        const res = await pollRemoteCommands(settings, tabs, 12)
        if (res.commands && res.commands.length > 0) {
          for (const cmd of res.commands) {
            await executeRemoteCommand(settings, cmd)
          }
        }
      } catch {
        // Back off quietly when Astrorder backend isn't reachable
        break
      }
    }
  } finally {
    remotePollRunning = false
  }
}

// Keep newly loaded watched tabs exempt from Chrome/Edge Memory Saver discarding
chrome.tabs.onUpdated.addListener((tabId, changeInfo, tab) => {
  if (changeInfo.status !== 'complete' || !tab.url || !/^https?:\/\//i.test(tab.url)) return
  if (tab.autoDiscardable === false) return
  void (async () => {
    const rules = await getRules()
    if (rules.some((r) => r.enabled && findMatchingOpenTabs(r, [tab]).length > 0)) {
      await chrome.tabs.update(tabId, { autoDiscardable: false }).catch(() => {})
    }
  })()
})

// Kick patrol alarm & remote bridge poller whenever SW starts up
void ensurePatrolAlarm()
void ensureRemoteCommandPoller()

// ============================================================================
// Runtime Message Router (Content Scripts <-> Side Panel <-> Service Worker)
// ============================================================================

chrome.runtime.onMessage.addListener((message, sender, sendResponse) => {
  if (!message || typeof message !== 'object') return false

  if (message.type === 'SENTINEL_SNAPSHOT') {
    void (async () => {
      try {
        const snap = message.payload as CapturedSnapshot
        const res = await processSnapshot(snap, sender.tab, false)
        if (snap?.ruleId && snap.source === 'xhr') {
          resolveRuleXhrWaiters(snap.ruleId, res)
        }
        sendResponse({ ok: true, ...res })
      } catch (err) {
        sendResponse({ ok: false, error: err instanceof Error ? err.message : String(err) })
      }
    })()
    return true
  }

  if (message.type === 'SENTINEL_SEED_RULE_XHR') {
    void (async () => {
      try {
        const ruleId = String(message.ruleId || '').trim()
        const reqMeta = message.request as RecordedXhrRequest | undefined
        if (ruleId && reqMeta?.url) {
          const states = await getRuleStates()
          await updateRuleState(ruleId, {
            ...(states[ruleId] || { triggerCount: 0 }),
            lastXhrRequest: reqMeta,
          })
        }
        sendResponse({ ok: true })
      } catch (err) {
        sendResponse({ ok: false, error: err instanceof Error ? err.message : String(err) })
      }
    })()
    return true
  }

  if (message.type === 'SENTINEL_RUN_RULE_NOW') {
    void (async () => {
      try {
        const rules = await getRules()
        const rule = rules.find((r) => r.id === message.ruleId)
        if (!rule) {
          sendResponse({ ok: false, error: '未找到对应规则' })
          return
        }
        const res = await runSingleRulePatrol(rule, true)
        sendResponse({ ok: true, ...res })
      } catch (err) {
        sendResponse({ ok: false, error: err instanceof Error ? err.message : String(err) })
      }
    })()
    return true
  }

  if (message.type === 'SENTINEL_QUICK_CLIP') {
    void (async () => {
      try {
        const [activeTab] = await chrome.tabs.query({ active: true, lastFocusedWindow: true })
        const res = await runQuickClip({
          tab: activeTab,
          ...(message.payload as Omit<Parameters<typeof runQuickClip>[0], 'tab'>),
        })
        sendResponse(res)
      } catch (err) {
        sendResponse({ ok: false, detail: err instanceof Error ? err.message : String(err) })
      }
    })()
    return true
  }

  if (message.type === 'SENTINEL_CLEAR_BADGE') {
    void (async () => {
      try {
        await setUnreadBadge(0)
        sendResponse({ ok: true })
      } catch {
        sendResponse({ ok: false })
      }
    })()
    return true
  }

  if (message.type === 'SENTINEL_PICK_RESULT') {
    void (async () => {
      await chrome.storage.local.set({ ws_last_pick_v1: { ...message.payload, pickedAt: Date.now() } })
      sendResponse({ ok: true })
    })()
    return true
  }

  if (message.type === 'SENTINEL_START_SCRAPE') {
    const task = message.task as ScrapeTask | undefined
    const autoDeliver = Boolean(message.autoDeliver)
    if (!task) {
      sendResponse({ ok: false, error: '采集任务配置缺失' })
      return false
    }
    void runScrapeTask(task, autoDeliver)
    sendResponse({ ok: true, started: true })
    return false
  }

  if (message.type === 'SENTINEL_STOP_SCRAPE') {
    void (async () => {
      await setScrapeCancelled(true)
      sendResponse({ ok: true })
    })()
    return true
  }

  if (message.type === 'SENTINEL_RESUME_SCRAPE') {
    void (async () => {
      try {
        const cp = await getScrapeCheckpoint()
        if (!cp) {
          sendResponse({ ok: false, error: '当前没有可恢复的采集断点' })
          return
        }
        const tasks = await getScrapeTasks()
        const task = (message.task as ScrapeTask | undefined) || tasks.find((t) => t.id === cp.taskId)
        if (!task) {
          sendResponse({ ok: false, error: '未找到断点对应的采集任务' })
          return
        }
        void runScrapeTask(task, Boolean(message.autoDeliver), {
          resumeCheckpoint: cp,
          targetTabId: cp.tabId,
        })
        sendResponse({ ok: true, started: true })
      } catch (err) {
        sendResponse({ ok: false, error: err instanceof Error ? err.message : String(err) })
      }
    })()
    return true
  }

  if (message.type === 'SENTINEL_SILENT_RELOAD_TAB') {
    const targetTabId = Number(message.tabId)
    if (!Number.isInteger(targetTabId) || targetTabId <= 0) {
      sendResponse({ ok: false, error: '无效的标签页 ID' })
      return false
    }
    void (async () => {
      try {
        await silentReloadTab(targetTabId)
        sendResponse({ ok: true })
      } catch (err) {
        sendResponse({ ok: false, error: err instanceof Error ? err.message : String(err) })
      }
    })()
    return true
  }

  if (message.type === 'SENTINEL_PING_REMOTE_BRIDGE') {
    void ensurePatrolAlarm()
    void ensureRemoteCommandPoller()
    sendResponse({ ok: true })
    return false
  }

  if (message.type === 'SENTINEL_GET_PATROL_HEALTH') {
    void (async () => {
      try {
        const nextAlarmAt = await ensurePatrolAlarm()
        const [health, settings, rules] = await Promise.all([getPatrolHealth(), getSettings(), getRules()])
        const hasActive = rules.some((r) => r.enabled && (r.scheduleEnabled || r.autoRefreshEnabled))
        if (shouldTriggerWatchdogPatrol(health, Date.now(), hasActive)) {
          void runPatrolCycle('watchdog')
        }
        sendResponse({
          ok: true,
          health: { ...health, ...(nextAlarmAt ? { nextAlarmAt } : {}) },
          quietReason: getQuietHoursReason(new Date(), settings),
        })
      } catch (err) {
        sendResponse({ ok: false, error: err instanceof Error ? err.message : String(err) })
      }
    })()
    return true
  }

  if (message.type === 'SENTINEL_RUN_PATROL_NOW') {
    void (async () => {
      try {
        const summary = await runPatrolCycle('manual', {
          forceAll: Boolean(message.forceAll),
          ignoreQuietHours: Boolean(message.ignoreQuietHours),
        })
        const health = await getPatrolHealth()
        sendResponse({ ok: true, summary, health })
      } catch (err) {
        sendResponse({ ok: false, error: err instanceof Error ? err.message : String(err) })
      }
    })()
    return true
  }

  if (message.type === 'SENTINEL_DELIVER_SCRAPE') {
    void (async () => {
      try {
        const task = message.task as ScrapeTask
        const result = (message.result as ScrapeResult | undefined) || (await getLastScrapeResult())
        if (!result || result.rows.length === 0) {
          sendResponse({ ok: false, detail: '当前没有可投递的采集结果' })
          return
        }
        const [activeTab] = await chrome.tabs.query({ active: true, lastFocusedWindow: true })
        const res = await deliverScrapeResultToAgent(task, result, activeTab?.id)
        sendResponse(res)
      } catch (err) {
        sendResponse({ ok: false, detail: err instanceof Error ? err.message : String(err) })
      }
    })()
    return true
  }

  return false
})
