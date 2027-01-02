/**
 * Astrorder Web Sentinel — Stateless Manifest V3 Service Worker.
 * All listeners are registered synchronously at top level; all mutable state
 * lives in chrome.storage.local so service worker sleep/wake is 100% lossless.
 */
import { buildReplayRequest, extractApiRows, extractApiScalarFields } from '../shared/api_replay'
import {
  runPreStepsWithReloadResilience,
  type NavigationObserver,
  type PreStepsRunnerResult,
  type SingleStepResponse,
} from './pre-steps-runner'
import {
  fetchSyncedConfig,
  ingestPriceSeries,
  pollRemoteCommands,
  postRemoteCommandResult,
  pushSyncedConfig,
  requestAIClean,
  requestAIHeal,
  requestAIPlan,
  sendCustomWebhook,
  sendEventToAstrorder,
  syncRuleCatalog,
  type BridgeIngestPayload,
} from '../shared/client'
import {
  extractSyncableSettings,
  hashValue,
  reconcileConfig,
  type ConfigSyncMode,
  type ConfigSyncOutcome,
} from '../shared/config_sync'
import {
  AUTH_EXPIRED_ERROR,
  buildItemMetaMap,
  buildRuleCatalog,
  checkActionAuthExpired,
  clampRefreshIntervalMin,
  cleanFallbackListFields,
  compactSourceFields,
  computeDetailContentHash,
  computeDetailRetryDelayMs,
  computeStableItemId,
  createEmptyDrilldownProfile,
  evaluateRefreshedDetailCandidate,
  extractPopulatedFieldKeys,
  extractStepVarsFromValue,
  extractXhrItemRecords,
  interpolateDetailUrlTemplate,
  interpolateStepTemplate,
  isDirectDetailUrl,
  isLikelyIntermediateRedirectUrl,
  isPortalListUrl,
  isSameHostUrl,
  isTabCreatedByTarget,
  matchDrilldownProfile,
  MAX_DRILLDOWN_ITEMS_PER_TICK,
  MAX_PENDING_DETAIL_REFRESH_PER_TICK,
  mergeFormFields,
  parseExecuteActionPayload,
  resolveItemDetailUrl,
  resolveRemovedItems,
  sanitizeFormFields,
  serializeActionTemplate,
  shouldWatchPendingCreatedTab,
  validateExtractedDetailResult,
} from '../shared/drilldown'
import {
  applyRedaction,
  DEFAULT_AUTH_REDIRECT_PATTERNS,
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
import { createEmptyRule } from '../shared/presets'
import {
  attachRuntimeParamsToRows,
  buildScrapeDeliveryPayload,
  collectColumns,
  createEmptyScrapeTask,
  expandRowsWithDetailTable,
  mergeScrapeRows,
  redactScrapeRows,
  resolveRuntimeParams,
  resolveTaskTargetUrl,
} from '../shared/scrape'
import {
  appendLog,
  applySyncedConfigToLocal,
  getAutoClickRules,
  getConfigSyncMeta,
  getLastScrapeResult,
  getPatrolHealth,
  getRules,
  getRuleStates,
  getScrapeCheckpoint,
  getScrapeProgress,
  getScrapeTasks,
  getSettings,
  getUnreadBadge,
  isScrapeCancelled,
  patchPatrolHealth,
  patchRuleState,
  recordAutoClickHit,
  saveConfigSyncMeta,
  setLastScrapeResult,
  setScrapeCancelled,
  setScrapeCheckpoint,
  setScrapeProgress,
  setUnreadBadge,
  updateRuleState,
  upsertScrapeTask,
} from '../shared/storage'
import type {
  CapturedItemRecord,
  CaptureRect,
  CapturedSnapshot,
  EventDiffPayload,
  EventLogEntry,
  ExtensionSettings,
  IngestItemPayload,
  PageSniffResult,
  PatrolHealth,
  SentinelFormField,
  RecordedXhrRequest,
  RefreshDetailPayload,
  RemoteCommand,
  RuleItemMeta,
  ScrapeCheckpoint,
  ScrapeField,
  ScrapeResult,
  ScrapeActionStep,
  ScrapeTask,
  SentinelActionTemplate,
  WatchDrilldownProfile,
  WatchRule,
} from '../shared/types'
import {
  SentinelWsBridge,
  type WsProgressReporter,
  type WsResultSender,
} from './ws-bridge'

const PATROL_ALARM_NAME = 'web-sentinel-patrol'
const REMOTE_BRIDGE_ALARM_NAME = 'web-sentinel-remote-bridge'
const NOTIF_URL_PREFIX = 'ws_notif_url_'
const MENU_ROOT = 'ws-root'
const MENU_CLIP_AGENT = 'ws-clip-agent'
const MENU_CLIP_TODO = 'ws-clip-todo'
const MENU_CLIP_IM = 'ws-clip-im'
const MENU_PICK_NEW = 'ws-pick-new'

function getExtensionManifestVersion(): string {
  try {
    return chrome.runtime.getManifest().version || '2.3.2'
  } catch {
    return '2.3.2'
  }
}

const wsBridge = new SentinelWsBridge({
  getSettings,
  getTabs: () => collectOpenTabSummaries(),
  getCatalogRules: async () => buildRuleCatalog(await getRules()),
  getVersion: getExtensionManifestVersion,
  onCommand: async (cmd, reportProgress, sendResult) => {
    const settings = await getSettings()
    await executeRemoteCommand(settings, cmd, { reportProgress, sendResult })
  },
  postResultFallback: (settings, cmdId, result) => postRemoteCommandResult(settings, cmdId, result),
  syncCatalogFallback: (settings, rules) => syncRuleCatalog(settings, rules),
  onConnected: () => {
    scheduleConfigSync('auto', 0)
  },
  onHttpFallback: () => {
    void ensureHttpPollFallback()
  },
})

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

async function ensureRemoteBridgeAlarm(): Promise<void> {
  try {
    const existing = await chrome.alarms.get(REMOTE_BRIDGE_ALARM_NAME)
    if (!existing) {
      await chrome.alarms.create(REMOTE_BRIDGE_ALARM_NAME, {
        delayInMinutes: 0.5,
        periodInMinutes: 0.5,
      })
    }
  } catch {
    // Ignore on older Chromium versions where periodInMinutes < 1 may be rejected; retry with 1 min
    try {
      await chrome.alarms.create(REMOTE_BRIDGE_ALARM_NAME, {
        delayInMinutes: 1,
        periodInMinutes: 1,
      })
    } catch {
      // Ignore
    }
  }
}

async function ensureExtensionSetup() {
  try {
    await chrome.sidePanel.setPanelBehavior({ openPanelOnActionClick: true })
  } catch {
    // Older Chromium fallback handled by chrome.action.onClicked
  }

  await ensurePatrolAlarm()
  await ensureRemoteBridgeAlarm()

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
  void (async () => {
    await ensureExtensionSetup()
    void wsBridge.ensureConnected({ force: true })
    void syncCatalogToAstrorder()
    scheduleConfigSync('auto', 0)
    await runPatrolCycle('startup')
  })()
})

chrome.runtime.onStartup.addListener(() => {
  void (async () => {
    await ensureExtensionSetup()
    void wsBridge.ensureConnected({ force: true })
    void syncCatalogToAstrorder()
    scheduleConfigSync('auto', 0)
    await runPatrolCycle('startup')
  })()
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
  baseUrl = '',
): Promise<{
  title: string
  text: string
  items: string[]
  itemRecords?: CapturedItemRecord[]
  fields: Record<string, string>
  matchedCount: number
}> {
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
    baseUrl,
    captureMode: rule.captureMode === 'list' ? 'list' : 'dom',
    selector: rule.selector,
    itemSelector: rule.itemSelector,
    fields: rule.fields || [],
  })) as {
    ok: boolean
    title?: string
    text?: string
    items?: string[]
    itemRecords?: CapturedItemRecord[]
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
    itemRecords: resp.itemRecords,
    fields: resp.fields || {},
    matchedCount: resp.matchedCount || 0,
  }
}

// ============================================================================
// Rule & Subtype Catalog Sync (POST /api/v1/web-sentinel/bridge/catalog)
// ============================================================================

let catalogSyncInFlight = false
let catalogSyncPending = false

async function syncCatalogToAstrorder(): Promise<void> {
  if (catalogSyncInFlight) {
    catalogSyncPending = true
    return
  }
  catalogSyncInFlight = true
  try {
    do {
      catalogSyncPending = false
      const [settings, rules] = await Promise.all([getSettings(), getRules()])
      if (!settings.serverUrl?.trim() || !settings.pairingToken?.trim()) {
        break
      }
      await wsBridge.syncCatalog(buildRuleCatalog(rules), settings)
    } while (catalogSyncPending)
  } catch {
    // Back off quietly when Astrorder backend is offline or unreachable
  } finally {
    catalogSyncInFlight = false
  }
}

// ============================================================================
// Portable Config Sync (GET/POST /api/v1/web-sentinel/bridge/config)
// ============================================================================

const CONFIG_SYNC_DEBOUNCE_MS = 600
let configSyncTail: Promise<void> = Promise.resolve()
let configSyncTimer: ReturnType<typeof setTimeout> | null = null
let configSyncPendingMode: ConfigSyncMode | null = null

const SYNC_MODE_RANK: Record<ConfigSyncMode, number> = {
  push: 1,
  auto: 2,
  pull: 3,
}

const configSyncDeps = {
  getSettings,
  getRules,
  getScrapeTasks,
  getAutoClickRules,
  getMeta: getConfigSyncMeta,
  saveMeta: saveConfigSyncMeta,
  applyLocal: applySyncedConfigToLocal,
  fetchRemote: fetchSyncedConfig,
  pushRemote: pushSyncedConfig,
}

function runConfigSync(mode: ConfigSyncMode): Promise<ConfigSyncOutcome> {
  if (configSyncTimer !== null) {
    clearTimeout(configSyncTimer)
    configSyncTimer = null
    configSyncPendingMode = null
  }
  const task = configSyncTail.then(() => reconcileConfig(configSyncDeps, { mode }))
  configSyncTail = task.then(
    () => undefined,
    () => undefined,
  )
  return task
}

function scheduleConfigSync(mode: ConfigSyncMode, delayMs = CONFIG_SYNC_DEBOUNCE_MS): void {
  if (
    !configSyncPendingMode ||
    SYNC_MODE_RANK[mode] > SYNC_MODE_RANK[configSyncPendingMode]
  ) {
    configSyncPendingMode = mode
  }
  if (configSyncTimer !== null) {
    clearTimeout(configSyncTimer)
    configSyncTimer = null
  }
  const run = () => {
    const nextMode = configSyncPendingMode || mode
    configSyncPendingMode = null
    configSyncTimer = null
    void runConfigSync(nextMode).catch(() => {
      // Back off quietly when Astrorder backend is offline or unreachable
    })
  }
  if (delayMs <= 0) {
    run()
  } else {
    configSyncTimer = setTimeout(run, delayMs)
  }
}

chrome.storage.onChanged.addListener((changes, areaName) => {
  if (areaName !== 'local') return
  if (changes.ws_settings_v1) {
    void wsBridge.handleSettingsChanged()
  }
  if (changes.ws_rules_v1 || changes.ws_settings_v1) {
    void syncCatalogToAstrorder()
  }
  // Skip echo when applySyncedConfigToLocal atomically updates config + sync meta together.
  if (changes.ws_config_sync_meta_v1) {
    return
  }
  if (changes.ws_rules_v1 || changes.ws_scrape_tasks_v1 || changes.ws_auto_click_rules_v1) {
    scheduleConfigSync('push')
    return
  }
  if (changes.ws_settings_v1) {
    const prevHash = hashValue(
      extractSyncableSettings(changes.ws_settings_v1.oldValue as Partial<ExtensionSettings> | undefined),
    )
    const nextHash = hashValue(
      extractSyncableSettings(changes.ws_settings_v1.newValue as Partial<ExtensionSettings> | undefined),
    )
    scheduleConfigSync(prevHash !== nextHash ? 'push' : 'auto', prevHash !== nextHash ? CONFIG_SYNC_DEBOUNCE_MS : 0)
  }
})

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

function isRealHttpUrl(url: string | undefined): boolean {
  return Boolean(url && /^https?:\/\//i.test(url.trim()))
}

/**
 * Waits for a newly opened or navigated tab to settle on a real http(s) URL with
 * status === 'complete'. Safely handles tabs already complete when checked, ignores
 * intermediate `about:blank` / empty URLs, and re-waits when client-side SSO redirects
 * trigger additional navigation hops.
 */
async function waitForNavigatedTabReady(
  tabId: number,
  timeoutMs = 15000,
  options?: {
    shouldKeepWaiting?: (url: string) => boolean
    maxHoldMs?: number
  },
): Promise<chrome.tabs.Tab | null> {
  const deadline = Date.now() + Math.max(2000, timeoutMs)

  const waitForCompleteOnce = async (remainingMs: number): Promise<chrome.tabs.Tab | null> => {
    const initial = await chrome.tabs.get(tabId).catch(() => null)
    if (!initial) return null
    if (initial.status === 'complete' && isRealHttpUrl(initial.url)) {
      return initial
    }
    if (remainingMs <= 0) return initial
    return await new Promise<chrome.tabs.Tab | null>((resolve) => {
      let settled = false
      const finish = (tab: chrome.tabs.Tab | null) => {
        if (settled) return
        settled = true
        clearTimeout(timer)
        chrome.tabs.onUpdated.removeListener(onUpdated)
        chrome.tabs.onRemoved.removeListener(onRemoved)
        resolve(tab)
      }
      const onUpdated = (updatedId: number, _info: chrome.tabs.TabChangeInfo, tab: chrome.tabs.Tab) => {
        if (updatedId !== tabId) return
        if (tab.status === 'complete' && isRealHttpUrl(tab.url)) {
          finish(tab)
        }
      }
      const onRemoved = (removedId: number) => {
        if (removedId === tabId) finish(null)
      }
      const timer = setTimeout(() => {
        void chrome.tabs.get(tabId).then(finish, () => finish(null))
      }, remainingMs)
      chrome.tabs.onUpdated.addListener(onUpdated)
      chrome.tabs.onRemoved.addListener(onRemoved)
      void chrome.tabs.get(tabId).then(
        (cur) => {
          if (cur && cur.status === 'complete' && isRealHttpUrl(cur.url)) {
            finish(cur)
          }
        },
        () => finish(null),
      )
    })
  }

  let lastTab: chrome.tabs.Tab | null = null
  for (let round = 0; round < 6; round++) {
    const remaining = deadline - Date.now()
    if (remaining <= 0) break
    const tab = await waitForCompleteOnce(remaining)
    if (!tab) return null
    lastTab = tab
    const urlAtComplete = tab.url || ''

    const wantsHold = Boolean(options?.shouldKeepWaiting?.(urlAtComplete))
    const settleMs = wantsHold
      ? Math.min(options?.maxHoldMs ?? 5500, Math.max(0, deadline - Date.now()))
      : Math.min(350, Math.max(0, deadline - Date.now()))

    if (wantsHold && settleMs > 0) {
      const holdDeadline = Date.now() + settleMs
      let redirected = false
      while (Date.now() < holdDeadline) {
        await new Promise((r) => setTimeout(r, 350))
        const probe = await chrome.tabs.get(tabId).catch(() => null)
        if (!probe) return null
        lastTab = probe
        if (probe.url !== urlAtComplete || probe.status !== 'complete') {
          redirected = true
          break
        }
      }
      if (redirected) continue
      return lastTab
    }

    if (settleMs > 0) {
      await new Promise((r) => setTimeout(r, settleMs))
    }
    const afterSettle = await chrome.tabs.get(tabId).catch(() => null)
    if (!afterSettle) return null
    lastTab = afterSettle
    if (
      afterSettle.status === 'complete' &&
      isRealHttpUrl(afterSettle.url) &&
      afterSettle.url === urlAtComplete
    ) {
      return afterSettle
    }
  }
  return lastTab
}

async function getTabFrameIds(tabId: number): Promise<number[]> {
  try {
    const results = await chrome.scripting.executeScript({
      target: { tabId, allFrames: true },
      func: () => window.location.href,
    })
    const ids = results
      .map((r) => r.frameId)
      .filter((id): id is number => typeof id === 'number')
    if (ids.length > 0) {
      const unique = Array.from(new Set(ids))
      unique.sort((a, b) => (a === 0 ? -1 : b === 0 ? 1 : a - b))
      return unique
    }
  } catch {
    // Restricted or closed tab
  }
  return [0]
}

async function sendFrameMessageSafe<T>(
  tabId: number,
  frameId: number,
  message: unknown,
  timeoutMs = 8000,
): Promise<T | undefined> {
  try {
    return (await withTimeout(
      chrome.tabs.sendMessage(tabId, message, { frameId }),
      timeoutMs,
      '页面帧通信',
    )) as T
  } catch (err) {
    const msg = err instanceof Error ? err.message : String(err)
    if (/receiving end does not exist|could not establish connection|message port closed/i.test(msg)) {
      await chrome.scripting
        .executeScript({
          target: { tabId, frameIds: [frameId] },
          files: ['content/content.js'],
        })
        .catch(() => {})
      return (await withTimeout(
        chrome.tabs.sendMessage(tabId, message, { frameId }),
        timeoutMs,
        '页面帧通信',
      )) as T
    }
    throw err
  }
}

async function extractDetailAcrossAllFrames(
  tabId: number,
  scrapeFields: ScrapeField[],
  autoExtractBody: boolean,
  waitForFieldsMs = 7500,
): Promise<{ values: Record<string, string>; formFields: SentinelFormField[]; url: string }> {
  await ensureContentScriptOnTab(tabId).catch(() => {})
  const topResp = await sendFrameMessageSafe<{
    ok?: boolean
    values?: Record<string, string>
    formFields?: SentinelFormField[]
    url?: string
  }>(
    tabId,
    0,
    {
      type: 'SENTINEL_EXTRACT_DETAIL_FIELDS',
      fields: scrapeFields,
      autoExtractBody,
      waitForFieldsMs,
      formFieldsBudgetMs: 2400,
    },
    Math.max(16_000, waitForFieldsMs + 7000),
  ).catch(() => undefined)

  const merged: Record<string, string> = { ...(topResp?.values || {}) }
  let mergedFormFields: SentinelFormField[] = sanitizeFormFields(topResp?.formFields)
  const topUrl = topResp?.url || ''

  const configuredFields = scrapeFields.filter((f) => Boolean(f.selector?.trim()))
  const missingFields = configuredFields.filter((f) => {
    const name = (f.name || '').trim() || f.selector || '详情字段'
    return !(merged[name] || '').trim()
  })
  const populatedInTop = configuredFields.length - missingFields.length
  const needBody = autoExtractBody && (merged['详情正文'] || '').trim().length < 40
  const frameIds = (await getTabFrameIds(tabId)).filter((id) => id !== 0)

  if (frameIds.length > 0 && (missingFields.length > 0 || needBody)) {
    // If frame 0 ALREADY extracted populated configured fields, the form lives in frame 0
    // (remaining missingFields are likely legitimately empty optional fields on this ticket).
    // Do a fast parallel zero-wait snapshot across subframes instead of serially sleeping 3.5s per iframe!
    // Only wait in subframes (still in parallel!) when frame 0 found 0 configured fields.
    const formLikelyInSubframe = populatedInTop === 0 && (configuredFields.length > 0 || needBody)
    const subWaitMs = formLikelyInSubframe ? Math.min(2400, Math.max(1200, Math.floor(waitForFieldsMs * 0.35))) : 0
    const msgTimeoutMs = formLikelyInSubframe ? Math.max(5500, subWaitMs + 3000) : 1800
    const wantSubFormFields = mergedFormFields.length === 0

    const subResults = await Promise.all(
      frameIds.slice(0, 6).map((frameId) =>
        sendFrameMessageSafe<{
          ok?: boolean
          values?: Record<string, string>
          formFields?: SentinelFormField[]
        }>(
          tabId,
          frameId,
          {
            type: 'SENTINEL_EXTRACT_DETAIL_FIELDS',
            fields: missingFields,
            autoExtractBody: needBody,
            waitForFieldsMs: subWaitMs,
            extractFormFields: wantSubFormFields,
            formFieldsBudgetMs: wantSubFormFields ? 1000 : 0,
            allowSubframe: true,
          },
          msgTimeoutMs,
        ).catch(() => undefined),
      ),
    )

    for (const subResp of subResults) {
      if (!subResp?.ok) continue
      if (subResp.values) {
        for (const [k, v] of Object.entries(subResp.values)) {
          const val = (v || '').trim()
          if (!val) continue
          if (k === '详情正文') {
            if ((merged['详情正文'] || '').trim().length < val.length) {
              merged['详情正文'] = val
            }
          } else if (!(merged[k] || '').trim()) {
            merged[k] = val
          }
        }
      }
      if (subResp.formFields?.length) {
        mergedFormFields = mergeFormFields(mergedFormFields, subResp.formFields)
      }
    }
  } else if (frameIds.length > 0 && mergedFormFields.length === 0) {
    // Frame 0 already yielded all fields & body; run a fast parallel probe (wait=0, hard 1.8s cap)
    // across up to 3 subframes in case editable form dropdowns live in a cross-origin iframe.
    const subResults = await Promise.all(
      frameIds.slice(0, 3).map((frameId) =>
        sendFrameMessageSafe<{ ok?: boolean; formFields?: SentinelFormField[] }>(
          tabId,
          frameId,
          {
            type: 'SENTINEL_EXTRACT_DETAIL_FIELDS',
            fields: [],
            autoExtractBody: false,
            waitForFieldsMs: 0,
            formFieldsBudgetMs: 1000,
            allowSubframe: true,
          },
          1800,
        ).catch(() => undefined),
      ),
    )
    for (const subResp of subResults) {
      if (subResp?.ok && subResp.formFields?.length) {
        mergedFormFields = mergeFormFields(mergedFormFields, subResp.formFields)
      }
    }
  }

  return { values: merged, formFields: mergedFormFields, url: topUrl }
}

interface ClickRowMessagePayload {
  itemSelector: string
  rowIndex: number
  matchText?: string
  clickTargetSelector?: string
  closeModalSelector?: string
  fields: ScrapeField[]
  autoExtractBody: boolean
  stayOpen?: boolean
  waitMs: number
  waitForSelectorMs?: number
}

interface ClickRowOutcome {
  ok?: boolean
  outcome?: 'modal' | 'navigated' | 'none'
  newUrl?: string
  values?: Record<string, string>
  formFields?: SentinelFormField[]
  error?: string
}

async function clickRowAcrossFrames(
  tabId: number,
  payload: ClickRowMessagePayload,
): Promise<{ clickRes?: ClickRowOutcome; channelClosedForNav: boolean }> {
  await ensureContentScriptOnTab(tabId).catch(() => {})
  let clickRes: ClickRowOutcome | undefined
  try {
    clickRes = await sendFrameMessageSafe<ClickRowOutcome>(
      tabId,
      0,
      {
        type: 'SENTINEL_CLICK_ROW_FOR_DETAIL',
        ...payload,
      },
      Math.max(8000, (payload.waitMs || 2200) + (payload.waitForSelectorMs || 0) + 4000),
    )
  } catch {
    return { clickRes: undefined, channelClosedForNav: true }
  }

  if (clickRes?.ok) {
    return { clickRes, channelClosedForNav: false }
  }

  // Fallback for cross-origin iframes (e.g. OA portal embedding a cross-origin todo list iframe)
  const subFrameIds = (await getTabFrameIds(tabId)).filter((id) => id !== 0)
  for (const frameId of subFrameIds) {
    try {
      const subRes = await sendFrameMessageSafe<ClickRowOutcome>(
        tabId,
        frameId,
        {
          type: 'SENTINEL_CLICK_ROW_FOR_DETAIL',
          ...payload,
          waitForSelectorMs: Math.min(1200, payload.waitForSelectorMs || 0),
          allowSubframe: true,
        },
        Math.max(7000, (payload.waitMs || 2200) + 3500),
      )
      if (subRes?.ok) {
        return { clickRes: subRes, channelClosedForNav: false }
      }
      if (subRes?.error && !clickRes?.error) {
        clickRes = subRes
      }
    } catch {
      return { clickRes: undefined, channelClosedForNav: true }
    }
  }

  return { clickRes, channelClosedForNav: false }
}

interface ExecuteActionFrameResult {
  ok?: boolean
  detail?: string
  page_url?: string
  error_code?: string
  missing_selector?: string
  status?: number
  response_snippet?: string
  error?: string
}

async function executeActionAcrossFrames(
  tabId: number,
  params: {
    requestedUrl: string
    authRedirectPatterns: string
    action: SentinelActionTemplate
    userInput: string
    formValues?: Record<string, string>
    formFields?: SentinelFormField[]
    itemId?: string
    itemTitle?: string
    detailUrl?: string
  },
  onDispatched?: () => void,
): Promise<ExecuteActionFrameResult | undefined> {
  await ensureContentScriptOnTab(tabId).catch(() => {})

  if (params.action.kind === 'api_replay') {
    onDispatched?.()
    return await sendFrameMessageSafe<ExecuteActionFrameResult>(
      tabId,
      0,
      {
        type: 'SENTINEL_EXECUTE_ACTION',
        ...params,
      },
      30_000,
    )
  }

  const initialFrameIds = await getTabFrameIds(tabId)
  if (initialFrameIds.length <= 1) {
    onDispatched?.()
    return await sendFrameMessageSafe<ExecuteActionFrameResult>(
      tabId,
      0,
      {
        type: 'SENTINEL_EXECUTE_ACTION',
        ...params,
        waitForSelectorsMs: 4500,
      },
      30_000,
    )
  }

  // Multi-frame OA detail page (may include cross-origin form/action iframes):
  // Try frame 0 briefly first, then poll across all frames up to 4500ms total.
  const deadline = Date.now() + 4500
  let lastResult: ExecuteActionFrameResult | undefined

  onDispatched?.()
  const firstRes = await sendFrameMessageSafe<ExecuteActionFrameResult>(
    tabId,
    0,
    {
      type: 'SENTINEL_EXECUTE_ACTION',
      ...params,
      waitForSelectorsMs: 1200,
    },
    20_000,
  ).catch(() => undefined)
  if (firstRes && (firstRes.ok || firstRes.error_code !== 'selector_not_found')) {
    return firstRes
  }
  if (firstRes) {
    lastResult = firstRes
  } else {
    const alive = await chrome.tabs.get(tabId).catch(() => null)
    if (!alive) return undefined
  }

  while (true) {
    const alive = await chrome.tabs.get(tabId).catch(() => null)
    if (!alive) return undefined
    const frameIds = await getTabFrameIds(tabId)
    for (const frameId of frameIds) {
      const res = await sendFrameMessageSafe<ExecuteActionFrameResult>(
        tabId,
        frameId,
        {
          type: 'SENTINEL_EXECUTE_ACTION',
          ...params,
          waitForSelectorsMs: 0,
          allowSubframe: frameId !== 0,
        },
        20_000,
      ).catch(() => undefined)
      if (!res) {
        const stillAlive = await chrome.tabs.get(tabId).catch(() => null)
        if (!stillAlive) return undefined
        continue
      }
      if (res.ok || res.error_code !== 'selector_not_found') {
        return res
      }
      if (frameId === 0 || !lastResult) {
        lastResult = res
      }
    }
    if (Date.now() >= deadline) break
    await new Promise((r) => setTimeout(r, 350))
  }

  return lastResult
}

interface PortalDrilldownBatchState {
  refreshedTabIds: Set<number>
  tempPortalTabId?: number
}

async function isTabActivelyFocused(tab: chrome.tabs.Tab | undefined): Promise<boolean> {
  if (!tab?.active || tab.windowId === undefined) return false
  const focusedWin = await chrome.windows.getLastFocused().catch(() => null)
  return Boolean(focusedWin?.focused && focusedWin.id === tab.windowId)
}

let pendingManagedTabCreates = 0

async function createManagedTab(createProperties: chrome.tabs.CreateProperties): Promise<chrome.tabs.Tab> {
  pendingManagedTabCreates++
  try {
    return await chrome.tabs.create(createProperties)
  } finally {
    pendingManagedTabCreates = Math.max(0, pendingManagedTabCreates - 1)
  }
}

const ruleExecutionChains = new Map<string, Promise<void>>()
const activeRuleLocks = new Set<string>()
const pendingUserCommandsByRule = new Map<string, number>()
const lastActiveReconcileAt = new Map<string, number>()
const ACTIVE_RECONCILE_INTERVAL_MS = 10 * 60_000

function hasPendingUserCommand(ruleId: string): boolean {
  const key = (ruleId || '').trim()
  return Boolean(key && (pendingUserCommandsByRule.get(key) || 0) > 0)
}

async function withPriorityRuleLock<T>(ruleId: string, fn: () => Promise<T>): Promise<T> {
  const key = (ruleId || '').trim()
  if (key) {
    pendingUserCommandsByRule.set(key, (pendingUserCommandsByRule.get(key) || 0) + 1)
  }
  try {
    return await withRuleLock(key, fn)
  } finally {
    if (key) {
      const next = (pendingUserCommandsByRule.get(key) || 1) - 1
      if (next <= 0) pendingUserCommandsByRule.delete(key)
      else pendingUserCommandsByRule.set(key, next)
    }
  }
}

async function withRuleLock<T>(ruleId: string, fn: () => Promise<T>): Promise<T> {
  const key = (ruleId || '').trim()
  if (!key) return await fn()
  const prev = ruleExecutionChains.get(key) || Promise.resolve()
  let release!: () => void
  const next = new Promise<void>((resolve) => {
    release = resolve
  })
  const chain = prev.then(() => next)
  ruleExecutionChains.set(key, chain)
  await prev
  activeRuleLocks.add(key)
  try {
    return await fn()
  } finally {
    activeRuleLocks.delete(key)
    release()
    if (ruleExecutionChains.get(key) === chain) {
      ruleExecutionChains.delete(key)
    }
  }
}

async function getPortalBlueprintAndTab(
  rule: WatchRule,
  senderTab?: chrome.tabs.Tab,
): Promise<{ blueprint: RecordedXhrRequest | null; liveTab: chrome.tabs.Tab | undefined }> {
  const states = await getRuleStates()
  let blueprint: RecordedXhrRequest | null = states[rule.id]?.lastXhrRequest || null
  let liveTab = senderTab
  if (!liveTab?.id) {
    const openTabs = await chrome.tabs.query({}).catch(() => [])
    liveTab = findMatchingOpenTabs(rule, openTabs)[0]
  }
  if (liveTab?.id !== undefined && !liveTab.discarded && rule.xhrUrlPattern) {
    const resp = await sendTabMessageSafe<{ ok?: boolean; request?: RecordedXhrRequest | null }>(
      liveTab.id,
      {
        type: 'SENTINEL_GET_MATCHING_XHR',
        ruleId: rule.id,
        xhrUrlPattern: rule.xhrUrlPattern,
        xhrMethod: rule.xhrMethod,
      },
      { timeoutMs: 4000, retryInject: false },
    ).catch(() => undefined)
    if (resp?.ok && resp.request && (!blueprint || resp.request.capturedAt >= blueprint.capturedAt)) {
      blueprint = resp.request
    }
  }
  return { blueprint, liveTab }
}

async function fetchPortalAuthenticatedJson(
  url: string,
  method: 'GET' | 'POST',
  headers: Record<string, string>,
  body: string | undefined,
  liveTab?: chrome.tabs.Tab,
): Promise<{ ok: boolean; status: number; text: string; error?: string }> {
  if (liveTab?.id !== undefined && !liveTab.discarded) {
    try {
      const rep = await sendTabMessageSafe<{ ok?: boolean; status?: number; text?: string; error?: string }>(
        liveTab.id,
        {
          type: 'SENTINEL_API_REPLAY_FETCH',
          url,
          method,
          headers,
          body: method !== 'GET' ? body : undefined,
        },
        { timeoutMs: 10_000, retryInject: true },
      )
      if (rep && (rep.status || 0) > 0) {
        return {
          ok: Boolean(rep.ok || ((rep.status || 0) >= 200 && (rep.status || 0) < 300)),
          status: rep.status || 0,
          text: rep.text || '',
          error: rep.error,
        }
      }
    } catch {
      // fall through to service worker credentialed fetch
    }
  }
  try {
    const init: RequestInit = {
      method,
      credentials: 'include',
      redirect: 'follow',
      headers,
    }
    if (method !== 'GET' && body !== undefined) {
      init.body = body
    }
    const resp = await fetchWithTimeout(url, init, 10_000)
    return {
      ok: resp.ok,
      status: resp.status,
      text: await resp.text(),
    }
  } catch (err) {
    return {
      ok: false,
      status: 0,
      text: '',
      error: err instanceof Error ? err.message : String(err),
    }
  }
}

async function backfillItemSourceFieldsFromXhr(
  rule: WatchRule,
  itemId: string,
  itemTitle: string,
  senderTab?: chrome.tabs.Tab,
): Promise<Record<string, string> | undefined> {
  if (rule.captureMode !== 'xhr' || !rule.xhrJsonPath) return undefined
  const { blueprint, liveTab } = await getPortalBlueprintAndTab(rule, senderTab)
  if (!blueprint?.url) return undefined
  const method = (blueprint.method || 'GET').toUpperCase() === 'POST' ? 'POST' : 'GET'
  const rep = await fetchPortalAuthenticatedJson(
    blueprint.url,
    method,
    blueprint.headers || {},
    blueprint.body,
    liveTab,
  )
  if (!rep.ok || !rep.text) return undefined
  try {
    const json: unknown = JSON.parse(rep.text)
    const extracted = extractJsonPath(json, rule.xhrJsonPath)
    const effectivePageUrl = resolveRulePageUrl(rule, liveTab?.url, blueprint.url) || rule.targetUrl || ''
    const records = extractXhrItemRecords(extracted, rule.xhrItemField, effectivePageUrl)
    const titleLower = (itemTitle || '').trim().toLowerCase()
    for (const rec of records) {
      const recId = computeStableItemId(rule.id, {
        text: rec.text,
        detailUrl: rec.detailUrl,
        fields: rec.fields,
      })
      const recTitleLower = (rec.title || rec.text || '').trim().toLowerCase()
      if (
        (itemId && recId === itemId) ||
        (titleLower && recTitleLower && (recTitleLower === titleLower || recTitleLower.includes(titleLower) || titleLower.includes(recTitleLower)))
      ) {
        return compactSourceFields(rec.fields)
      }
    }
  } catch {
    // ignore parse failures
  }
  return undefined
}

async function resolveDetailUrlViaApiSteps(
  rule: WatchRule,
  profile: WatchDrilldownProfile,
  seedFields: Record<string, string> | undefined,
  senderTab?: chrome.tabs.Tab,
): Promise<{ url: string; authExpired?: boolean; error?: string }> {
  const steps = profile.detailUrlResolveSteps
  if (!steps || steps.length === 0) return { url: '' }
  const vars: Record<string, string> = {}
  for (const [k, v] of Object.entries(seedFields || {})) {
    if (v) vars[k] = String(v)
  }
  const { blueprint, liveTab } = await getPortalBlueprintAndTab(rule, senderTab)
  const portalAuthHeaders: Record<string, string> = {}
  for (const [hk, hv] of Object.entries(blueprint?.headers || {})) {
    const low = hk.toLowerCase()
    if (
      !hv ||
      low === 'content-length' ||
      low === 'host' ||
      low === 'origin' ||
      low === 'referer' ||
      low === 'cookie'
    ) {
      continue
    }
    portalAuthHeaders[hk] = hv
  }

  let lastExtracted = ''
  const baseUrl = resolveRulePageUrl(rule, liveTab?.url, blueprint?.url) || rule.targetUrl || ''
  for (let i = 0; i < steps.length; i++) {
    const step = steps[i]
    const rawStepUrl = interpolateStepTemplate(step.url, vars, false)
    if (!rawStepUrl) {
      return { url: '', error: `跳转解析步骤 ${i + 1} 缺少模板变量` }
    }
    let stepUrl = rawStepUrl
    if (!/^https?:\/\//i.test(stepUrl) && baseUrl && /^https?:\/\//i.test(baseUrl)) {
      try {
        stepUrl = new URL(stepUrl, baseUrl).href
      } catch {
        return { url: '', error: `跳转解析步骤 ${i + 1} URL 无效` }
      }
    }
    const method: 'GET' | 'POST' = (step.method || (step.body ? 'POST' : 'GET')).toUpperCase() === 'POST' ? 'POST' : 'GET'
    const headers: Record<string, string> = { ...portalAuthHeaders }
    if (method === 'GET') {
      for (const hk of Object.keys(headers)) {
        if (hk.toLowerCase() === 'content-type') delete headers[hk]
      }
    } else if (!Object.keys(headers).some((hk) => hk.toLowerCase() === 'content-type')) {
      headers['Content-Type'] = 'application/json'
    }
    for (const [hk, hv] of Object.entries(step.headers || {})) {
      headers[hk] = hv
    }
    const renderedBody = step.body ? interpolateStepTemplate(step.body, vars, true) : undefined
    if (step.body && !renderedBody) {
      return { url: '', error: `跳转解析步骤 ${i + 1} 请求体缺少变量` }
    }
    const rep = await fetchPortalAuthenticatedJson(stepUrl, method, headers, renderedBody, liveTab)
    if (rep.status === 401 || rep.status === 403) {
      return { url: '', authExpired: true, error: `跳转解析接口返回 HTTP ${rep.status}，请重新登录目标站点` }
    }
    if (!rep.ok || !rep.text) {
      return { url: '', error: rep.error || `跳转解析接口步骤 ${i + 1} 失败（HTTP ${rep.status}）` }
    }
    let parsedJson: unknown
    try {
      parsedJson = JSON.parse(rep.text)
    } catch {
      return { url: '', error: `跳转解析接口步骤 ${i + 1} 返回非 JSON 内容` }
    }
    const extracted = extractJsonPath(parsedJson, step.extractPath)
    const val = typeof extracted === 'string' ? extracted.trim() : extracted != null ? String(extracted).trim() : ''
    if (!val) {
      return { url: '', error: `跳转解析接口步骤 ${i + 1} 未提取到 ${step.extractPath}` }
    }
    lastExtracted = val
    if (step.saveAs) {
      Object.assign(vars, extractStepVarsFromValue(step.saveAs, val, step.parseQueryParams !== false))
    }
  }

  let resolvedUrl = lastExtracted
  if (resolvedUrl && !/^https?:\/\//i.test(resolvedUrl) && baseUrl && /^https?:\/\//i.test(baseUrl)) {
    try {
      resolvedUrl = new URL(resolvedUrl, baseUrl).href
    } catch {
      resolvedUrl = ''
    }
  }
  return { url: isRealHttpUrl(resolvedUrl) ? resolvedUrl : '' }
}

async function extractSingleProfileDetail(
  rule: WatchRule,
  profile: WatchDrilldownProfile,
  detailUrl: string,
  record: CapturedItemRecord | undefined,
  senderTab: chrome.tabs.Tab | undefined,
  itemText = '',
  portalBatchState?: PortalDrilldownBatchState,
): Promise<{
  detailUrl: string
  detailFields: Record<string, string>
  formFields?: SentinelFormField[]
  detailBody: string
  screenshotBase64: string
  diagnostic?: string
}> {
  const scrapeFields: ScrapeField[] = (profile.fields || []).map((f, idx) => ({
    id: f.id || `wdf_${idx}`,
    name: f.name,
    selector: f.selector,
    extractType: f.extractType || 'text',
    attrName: f.attrName,
    ...(f.subFields ? { subFields: f.subFields } : {}),
    ...(f.joiner !== undefined ? { joiner: f.joiner } : {}),
    ...(f.maxItems ? { maxItems: f.maxItems } : {}),
  }))
  const configuredFieldCount = scrapeFields.filter((f) => Boolean(f.selector?.trim())).length
  const autoExtractBody = Boolean(profile.autoExtractBody || scrapeFields.length === 0)
  let apiResolveDiagnostic = ''
  let freshResolvedDetailUrl = ''
  if (profile.detailUrlResolveSteps?.length && profile.detailMode !== 'click_row') {
    const resolved = await resolveDetailUrlViaApiSteps(rule, profile, record?.fields, senderTab)
    if (resolved.url && isDirectDetailUrl(resolved.url, rule)) {
      freshResolvedDetailUrl = resolved.url
    } else if (resolved.authExpired) {
      return {
        detailUrl: '',
        detailFields: {},
        detailBody: '',
        screenshotBase64: '',
        diagnostic: resolved.error || AUTH_EXPIRED_ERROR,
      }
    } else if (resolved.error) {
      apiResolveDiagnostic = resolved.error
    }
  }
  const sanitizedDetailUrl =
    freshResolvedDetailUrl || (isDirectDetailUrl(detailUrl, rule) ? detailUrl.trim() : '')
  const hasDirectDetailUrl = Boolean(sanitizedDetailUrl)
  const matchText = (record?.title || itemText || record?.text || '').trim()
  const keepWaitingOnRedirect = (url: string) =>
    isPortalListUrl(url, rule) || isLikelyIntermediateRedirectUrl(url)

  const resolvePostExtractUrl = async (
    tabId: number,
    extractedUrl: string,
    fallbackUrl: string,
  ): Promise<string> => {
    const freshTab = await chrome.tabs.get(tabId).catch(() => null)
    if (isRealHttpUrl(freshTab?.url)) return freshTab!.url!
    if (isRealHttpUrl(extractedUrl)) return extractedUrl
    return fallbackUrl
  }

  const splitExtracted = (values: Record<string, string>): { fields: Record<string, string>; body: string } => {
    let body = ''
    const out: Record<string, string> = {}
    for (const [k, v] of Object.entries(values || {})) {
      if (!v) continue
      if (k === '详情正文') {
        body = v
      } else {
        out[k] = v
      }
    }
    return { fields: out, body }
  }

  // Mode 1: Fast cookie-authenticated fetch + offscreen DOMParser
  if (profile.detailMode === 'fetch' && hasDirectDetailUrl) {
    try {
      const resp = await fetchWithTimeout(
        sanitizedDetailUrl,
        { method: 'GET', credentials: 'include', redirect: 'follow' },
        9000,
      )
      if (resp.ok) {
        const html = await resp.text()
        const finalUrl = resp.url || sanitizedDetailUrl
        const authIssue = rule.detectAuthExpiry
          ? isLikelyAuthRedirect(sanitizedDetailUrl, finalUrl, '', html.slice(0, 4000), rule.authRedirectPatterns)
          : null
        if (!authIssue) {
          const extracted = await parseDetailHtmlOffscreen(html, finalUrl, scrapeFields, autoExtractBody)
          const parsed = splitExtracted(extracted)
          const validation = validateExtractedDetailResult({
            finalUrl,
            fields: parsed.fields,
            body: parsed.body,
            configuredFieldCount,
            rule,
            portalDiagnostic: '详情请求被重定向回来源列表页，未获取到有效详情字段',
          })
          if (!validation.valid) {
            return {
              detailUrl: '',
              detailFields: {},
              detailBody: '',
              screenshotBase64: '',
              diagnostic: validation.diagnostic,
            }
          }
          return {
            detailUrl: isDirectDetailUrl(finalUrl, rule) ? finalUrl : '',
            detailFields: parsed.fields,
            detailBody: parsed.body,
            screenshotBase64: '',
          }
        }
        return {
          detailUrl: '',
          detailFields: {},
          detailBody: '',
          screenshotBase64: '',
          diagnostic: authIssue,
        }
      }
    } catch (err) {
      return {
        detailUrl: sanitizedDetailUrl,
        detailFields: {},
        detailBody: '',
        screenshotBase64: '',
        diagnostic: err instanceof Error ? err.message : '详情页 Fetch 失败',
      }
    }
    return { detailUrl: sanitizedDetailUrl, detailFields: {}, detailBody: '', screenshotBase64: '' }
  }

  // Mode 2 (direct tab): Quiet background tab drilldown when we have a direct non-portal detail URL.
  // If a previously saved direct URL is stale/expired/polluted (0 configured fields or redirected back
  // to portal), fall through to Mode 3 (portal click-row) when matchText is available to self-heal it.
  let directTabFallbackDiagnostic = apiResolveDiagnostic
  if (profile.detailMode !== 'click_row' && hasDirectDetailUrl) {
    let tempTabId: number | undefined
    try {
      const created = await createManagedTab({ url: sanitizedDetailUrl, active: false })
      tempTabId = created.id
      if (tempTabId !== undefined) {
        const readyTab = await waitForNavigatedTabReady(tempTabId, 18_000, {
          shouldKeepWaiting: keepWaitingOnRedirect,
          maxHoldMs: 10_000,
        })
        const finalUrl = readyTab?.url || sanitizedDetailUrl
        const authIssue = rule.detectAuthExpiry
          ? isLikelyAuthRedirect(sanitizedDetailUrl, finalUrl, readyTab?.title || '', '', rule.authRedirectPatterns)
          : null
        if (authIssue) {
          // If a cached direct OA URL expired (and we did not just mint a fresh SSO ticket), fall through to portal click to re-login via SSO
          if (!freshResolvedDetailUrl && matchText) {
            directTabFallbackDiagnostic = authIssue
          } else {
            return {
              detailUrl: '',
              detailFields: {},
              detailBody: '',
              screenshotBase64: '',
              diagnostic: authIssue,
            }
          }
        } else {
          const extracted = await extractDetailAcrossAllFrames(tempTabId, scrapeFields, autoExtractBody, 7500)
          const parsed = splitExtracted(extracted.values)
          const resolvedFinalUrl = await resolvePostExtractUrl(
            tempTabId,
            extracted.url,
            isRealHttpUrl(readyTab?.url) ? readyTab!.url! : finalUrl,
          )
          const validation = validateExtractedDetailResult({
            finalUrl: resolvedFinalUrl,
            fields: parsed.fields,
            body: parsed.body,
            configuredFieldCount,
            rule,
            portalDiagnostic: '详情标签页最终停留在来源列表页，未提取到详情字段',
          })
          if (validation.valid) {
            let shot = ''
            if (profile.captureScreenshot && readyTab?.active) {
              shot = await tryCaptureVisibleScreenshot(readyTab.windowId)
            }
            return {
              detailUrl: isDirectDetailUrl(resolvedFinalUrl, rule) ? resolvedFinalUrl : '',
              detailFields: parsed.fields,
              formFields: extracted.formFields,
              detailBody: parsed.body,
              screenshotBase64: shot,
            }
          }
          directTabFallbackDiagnostic = validation.diagnostic || ''
          if (!matchText) {
            return {
              detailUrl: '',
              detailFields: {},
              detailBody: '',
              screenshotBase64: '',
              diagnostic: directTabFallbackDiagnostic,
            }
          }
        }
      }
    } catch (err) {
      directTabFallbackDiagnostic = err instanceof Error ? err.message : '后台标签页下钻异常'
      if (!matchText) {
        return {
          detailUrl: '',
          detailFields: {},
          detailBody: '',
          screenshotBase64: '',
          diagnostic: directTabFallbackDiagnostic,
        }
      }
    } finally {
      if (tempTabId !== undefined) {
        await chrome.tabs.remove(tempTabId).catch(() => {})
      }
    }
  }

  // Mode 3: Click-row / Click-by-Title-Text drilldown on the live portal tab
  // Runs explicitly for click_row mode, whenever an item lacks a direct detailUrl, or as self-healing fallback
  // when a stale direct detailUrl failed to yield configured detail fields.
  if (profile.detailMode === 'click_row' || !hasDirectDetailUrl || Boolean(directTabFallbackDiagnostic)) {
    let portalTab: chrome.tabs.Tab | undefined
    if (senderTab?.id !== undefined) {
      const liveSender = await chrome.tabs.get(senderTab.id).catch(() => null)
      if (liveSender?.id !== undefined) portalTab = liveSender
    }
    if (!portalTab) {
      const openTabs = await chrome.tabs.query({})
      portalTab = findMatchingOpenTabs(rule, openTabs)[0]
    }

    const tryClickRowOnTab = async (
      targetTabId: number,
      waitForSelectorMs: number,
    ): Promise<{
      clickRes?: ClickRowOutcome
      channelClosedForNav: boolean
      openedTabId?: number
    }> => {
      const targetTabInfo = await chrome.tabs.get(targetTabId).catch(() => null)
      const targetTabUrl = targetTabInfo?.url || rule.targetUrl || ''
      let openedTabId: number | undefined
      let rejectedTabNote = ''
      const pendingCandidateTabIds = new Set<number>()
      let resolveOpenedTab: ((id: number) => void) | null = null
      const openedTabPromise = new Promise<number>((resolve) => {
        resolveOpenedTab = resolve
      })
      const claimTab = (tabId: number) => {
        if (openedTabId !== undefined) return
        openedTabId = tabId
        resolveOpenedTab?.(tabId)
      }
      const onTabCreated = (createdTab: chrome.tabs.Tab) => {
        if (openedTabId !== undefined) return
        const guardCtx = {
          targetTabId,
          targetWindowId: targetTabInfo?.windowId,
          targetTabIndex: targetTabInfo?.index,
          targetUrl: targetTabUrl,
          hasPendingManagedCreate: pendingManagedTabCreates > 0,
        }
        if (isTabCreatedByTarget(createdTab, guardCtx)) {
          claimTab(createdTab.id!)
          return
        }
        if (createdTab.id !== undefined && shouldWatchPendingCreatedTab(createdTab, guardCtx)) {
          const extTab = createdTab as chrome.tabs.Tab & { pendingUrl?: string }
          const initUrl = (extTab.pendingUrl || extTab.url || '').trim()
          if (isSameHostUrl(targetTabUrl, initUrl) && !isPortalListUrl(initUrl, rule)) {
            claimTab(createdTab.id)
            return
          }
          pendingCandidateTabIds.add(createdTab.id)
        }
        if (!rejectedTabNote && pendingManagedTabCreates === 0) {
          const extTab = createdTab as chrome.tabs.Tab & { pendingUrl?: string; openerTabId?: number }
          const u = (extTab.pendingUrl || extTab.url || '').slice(0, 80)
          rejectedTabNote = `ignoredTab(op=${extTab.openerTabId ?? 'none'},w=${extTab.windowId ?? '?'}!=${targetTabInfo?.windowId ?? '?'},idx=${extTab.index ?? '?'}/${targetTabInfo?.index ?? '?'},u=${u})`
        }
      }
      const onTabUpdated = (
        tabId: number,
        changeInfo: { url?: string },
        tab: chrome.tabs.Tab,
      ) => {
        if (openedTabId !== undefined || !pendingCandidateTabIds.has(tabId)) return
        const nextUrl = (changeInfo.url || tab.url || '').trim()
        if (!nextUrl || nextUrl === 'about:blank') return
        if (isSameHostUrl(targetTabUrl, nextUrl) && !isPortalListUrl(nextUrl, rule)) {
          claimTab(tabId)
        } else if (/^https?:\/\//i.test(nextUrl) && !isPortalListUrl(nextUrl, rule) && isLikelyIntermediateRedirectUrl(nextUrl)) {
          claimTab(tabId)
        }
      }
      chrome.tabs.onCreated.addListener(onTabCreated)
      chrome.tabs.onUpdated.addListener(onTabUpdated)

      let clickRes: ClickRowOutcome | undefined
      let channelClosedForNav = false
      try {
        const res = await clickRowAcrossFrames(targetTabId, {
          itemSelector: rule.captureMode === 'xhr' ? '' : rule.itemSelector || '',
          rowIndex: typeof record?.rowIndex === 'number' ? record.rowIndex : -1,
          matchText,
          clickTargetSelector: profile.clickTargetSelector || '',
          fields: scrapeFields,
          autoExtractBody,
          waitMs: 2600,
          waitForSelectorMs,
        })
        clickRes = res.clickRes
        channelClosedForNav = res.channelClosedForNav
      } finally {
        // Re-check any watched blank candidate tabs that may already have resolved to the OA host
        if (openedTabId === undefined && pendingCandidateTabIds.size > 0) {
          for (const cid of pendingCandidateTabIds) {
            const cTab = await chrome.tabs.get(cid).catch(() => null)
            const cUrl = (cTab?.url || '').trim()
            if (cUrl && isSameHostUrl(targetTabUrl, cUrl) && !isPortalListUrl(cUrl, rule)) {
              claimTab(cid)
              break
            }
          }
        }
        // Wait up to 3500ms if click succeeded with outcome === 'none' in case window.open fires asynchronously after SSO API
        if (
          openedTabId === undefined &&
          !channelClosedForNav &&
          clickRes?.ok !== false &&
          clickRes?.outcome === 'none'
        ) {
          await Promise.race([
            openedTabPromise,
            new Promise<void>((r) => setTimeout(r, 3500)),
          ])
        }
        chrome.tabs.onCreated.removeListener(onTabCreated)
        chrome.tabs.onUpdated.removeListener(onTabUpdated)
      }
      // Never claim or close an unrelated tab if content script did not even locate/click a row
      if (clickRes?.ok === false) {
        openedTabId = undefined
      }
      if (openedTabId === undefined && rejectedTabNote && clickRes && !clickRes.error) {
        clickRes = { ...clickRes, error: `${matchText ? `已尝试点击「${matchText.slice(0, 32)}」但未匹配到新标签` : '未匹配到新标签'} (${rejectedTabNote})` }
      }
      return { clickRes, channelClosedForNav, openedTabId }
    }

    let localTempPortalTabId: number | undefined
    let activePortalTabId: number | undefined = portalTab?.id
    let clickRes: ClickRowOutcome | undefined
    let channelClosedForNav = false
    let openedTabId: number | undefined

    try {
      // Pass 1: Fast path on existing open portal tab (if already loaded & up to date)
      const isFreshTempSender =
        portalTab?.id !== undefined && portalBatchState?.tempPortalTabId === portalTab.id
      if (portalTab?.id !== undefined) {
        if (portalTab.discarded) {
          await reloadTabAndWait(portalTab.id, 14_000).catch(() => {})
          await new Promise((r) => setTimeout(r, 1500))
        }
        const pass1 = await tryClickRowOnTab(portalTab.id, isFreshTempSender ? 9500 : 2200)
        clickRes = pass1.clickRes
        channelClosedForNav = pass1.channelClosedForNav
        openedTabId = pass1.openedTabId
      }

      // Pass 2: If no portal tab was open OR the open portal DOM was stale (XHR returned a brand-new item
      // that has not rendered in the portal tab yet), refresh an inactive portal tab or open a quiet background
      // portal tab so the latest list renders, then click the row!
      const needsFreshPortalDom =
        !isFreshTempSender &&
        (portalTab?.id === undefined ||
          (openedTabId === undefined && !channelClosedForNav && !clickRes?.ok))

      if (needsFreshPortalDom) {
        const canonicalTargetUrl = isRealHttpUrl(rule.targetUrl) ? rule.targetUrl.trim() : ''
        const portalUrl = canonicalTargetUrl || resolveRulePageUrl(rule, portalTab?.url) || ''
        const portalTabOnPortal = Boolean(portalTab?.url && isPortalListUrl(portalTab.url, rule))
        let freshTabId: number | undefined

        if (portalBatchState?.tempPortalTabId !== undefined) {
          const existingTemp = await chrome.tabs.get(portalBatchState.tempPortalTabId).catch(() => null)
          if (existingTemp?.id !== undefined) {
            freshTabId = existingTemp.id
          } else {
            portalBatchState.tempPortalTabId = undefined
          }
        }

        if (
          freshTabId === undefined &&
          portalTab?.id !== undefined &&
          portalTabOnPortal &&
          !portalBatchState?.refreshedTabIds.has(portalTab.id) &&
          !(await isTabActivelyFocused(portalTab))
        ) {
          await reloadTabAndWait(portalTab.id, 12_000).catch(() => {})
          await new Promise((r) => setTimeout(r, 2000))
          portalBatchState?.refreshedTabIds.add(portalTab.id)
          freshTabId = portalTab.id
        } else if (freshTabId === undefined && isRealHttpUrl(portalUrl)) {
          const created = await createManagedTab({ url: portalUrl, active: false }).catch(() => null)
          if (created?.id !== undefined) {
            if (portalBatchState) {
              portalBatchState.tempPortalTabId = created.id
            } else {
              localTempPortalTabId = created.id
            }
            await waitForNavigatedTabReady(created.id, 14_000).catch(() => null)
            await new Promise((r) => setTimeout(r, 2000))
            freshTabId = created.id
          }
        }

        if (freshTabId !== undefined) {
          activePortalTabId = freshTabId
          const pass2 = await tryClickRowOnTab(freshTabId, 9500)
          clickRes = pass2.clickRes
          channelClosedForNav = pass2.channelClosedForNav
          openedTabId = pass2.openedTabId
        } else if (portalTab?.id === undefined) {
          return {
            detailUrl: '',
            detailFields: {},
            detailBody: '',
            screenshotBase64: '',
            diagnostic:
              directTabFallbackDiagnostic ||
              '未找到已打开的来源列表标签页，且无法静默打开来源页进行自动点击下钻',
          }
        }
      }

      if (clickRes?.outcome === 'modal' && clickRes.values) {
        const parsed = splitExtracted(clickRes.values)
        if (configuredFieldCount > 0 && Object.keys(parsed.fields).length === 0) {
          return {
            detailUrl: '',
            detailFields: {},
            detailBody: '',
            screenshotBase64: '',
            diagnostic: '列表页出现弹窗但未匹配任何详情字段，已跳过防止列表页内容污染',
          }
        }
        return {
          detailUrl: hasDirectDetailUrl && !directTabFallbackDiagnostic ? sanitizedDetailUrl : '',
          detailFields: parsed.fields,
          formFields: sanitizeFormFields(clickRes.formFields),
          detailBody: parsed.body,
          screenshotBase64: '',
        }
      }
      if (openedTabId !== undefined) {
        try {
          const readyTab = await waitForNavigatedTabReady(openedTabId, 18_000, {
            shouldKeepWaiting: keepWaitingOnRedirect,
            maxHoldMs: 5500,
          })
          const finalUrl = readyTab?.url || ''
          const authIssue = rule.detectAuthExpiry
            ? isLikelyAuthRedirect('', finalUrl, readyTab?.title || '', '', rule.authRedirectPatterns)
            : null
          if (authIssue) {
            return {
              detailUrl: '',
              detailFields: {},
              detailBody: '',
              screenshotBase64: '',
              diagnostic: authIssue,
            }
          }
          const extracted = await extractDetailAcrossAllFrames(openedTabId, scrapeFields, autoExtractBody, 7500)
          const parsed = splitExtracted(extracted.values)
          const resolvedFinalUrl = await resolvePostExtractUrl(
            openedTabId,
            extracted.url,
            isRealHttpUrl(readyTab?.url) ? readyTab!.url! : finalUrl,
          )
          const validation = validateExtractedDetailResult({
            finalUrl: resolvedFinalUrl,
            fields: parsed.fields,
            body: parsed.body,
            configuredFieldCount,
            rule,
            portalDiagnostic: '点击条目后打开的新标签页仍停留在来源列表页，未成功跳转到详情页',
          })
          if (!validation.valid) {
            return {
              detailUrl: '',
              detailFields: {},
              detailBody: '',
              screenshotBase64: '',
              diagnostic: validation.diagnostic,
            }
          }
          let shot = ''
          if (profile.captureScreenshot && readyTab?.active) {
            shot = await tryCaptureVisibleScreenshot(readyTab.windowId)
          }
          return {
            detailUrl: isDirectDetailUrl(resolvedFinalUrl, rule) ? resolvedFinalUrl : '',
            detailFields: parsed.fields,
            formFields: extracted.formFields,
            detailBody: parsed.body,
            screenshotBase64: shot,
          }
        } finally {
          await chrome.tabs.remove(openedTabId).catch(() => {})
        }
      }
      if ((clickRes?.outcome === 'navigated' || channelClosedForNav) && activePortalTabId !== undefined) {
        try {
          const readyTab = await waitForNavigatedTabReady(activePortalTabId, 18_000, {
            shouldKeepWaiting: keepWaitingOnRedirect,
            maxHoldMs: 5500,
          })
          const extracted = await extractDetailAcrossAllFrames(activePortalTabId, scrapeFields, autoExtractBody, 7500)
          const parsed = splitExtracted(extracted.values)
          const resolvedFinalUrl = await resolvePostExtractUrl(
            activePortalTabId,
            extracted.url,
            readyTab?.url || clickRes?.newUrl || '',
          )
          const validation = validateExtractedDetailResult({
            finalUrl: resolvedFinalUrl,
            fields: parsed.fields,
            body: parsed.body,
            configuredFieldCount,
            rule,
            portalDiagnostic: '页面导航后仍停留在来源列表页，未获取到有效详情内容',
          })
          if (!validation.valid) {
            return {
              detailUrl: '',
              detailFields: {},
              detailBody: '',
              screenshotBase64: '',
              diagnostic: validation.diagnostic,
            }
          }
          return {
            detailUrl: isDirectDetailUrl(resolvedFinalUrl, rule) ? resolvedFinalUrl : '',
            detailFields: parsed.fields,
            formFields: extracted.formFields,
            detailBody: parsed.body,
            screenshotBase64: '',
          }
        } finally {
          if (activePortalTabId !== localTempPortalTabId && activePortalTabId !== portalBatchState?.tempPortalTabId) {
            await chrome.tabs.goBack(activePortalTabId).catch(() => {})
            await new Promise((r) => setTimeout(r, 900))
          }
        }
      }
      return {
        detailUrl: '',
        detailFields: {},
        detailBody: '',
        screenshotBase64: '',
        diagnostic:
          clickRes?.error ||
          directTabFallbackDiagnostic ||
          (matchText
            ? `已尝试在来源列表页点击「${matchText.slice(0, 36)}」，但未检测到新标签页、页面跳转或详情弹窗`
            : '点击列表行后未检测到详情页打开'),
      }
    } catch (err) {
      return {
        detailUrl: '',
        detailFields: {},
        detailBody: '',
        screenshotBase64: '',
        diagnostic: err instanceof Error ? err.message : '列表页点击下钻异常',
      }
    } finally {
      if (localTempPortalTabId !== undefined) {
        await chrome.tabs.remove(localTempPortalTabId).catch(() => {})
      }
    }
  }

  return { detailUrl: '', detailFields: {}, detailBody: '', screenshotBase64: '' }
}

interface DrilledItemMetaStat {
  hasDrilledData: boolean
  fieldKeys: string[]
  fieldCount: number
  bodyLen: number
  refreshIntervalMin?: number
  diagnostic?: string
}

async function drilldownAddedItems(
  rule: WatchRule,
  snapshot: CapturedSnapshot,
  addedItems: string[],
  itemMetaMap: Record<string, RuleItemMeta>,
  combinedRedacts: string[],
  senderTab?: chrome.tabs.Tab,
): Promise<{ items: IngestItemPayload[]; statsByItemId: Record<string, DrilledItemMetaStat> }> {
  if (!addedItems || addedItems.length === 0) return { items: [], statsByItemId: {} }
  const capped = addedItems.slice(0, MAX_DRILLDOWN_ITEMS_PER_TICK)
  const recordByText = new Map<string, CapturedItemRecord>()
  for (const rec of snapshot.itemRecords || []) {
    const k = (rec.text || '').trim()
    if (k && !recordByText.has(k)) recordByText.set(k, rec)
  }

  const deadline = Date.now() + 75_000
  const results: IngestItemPayload[] = []
  const statsByItemId: Record<string, DrilledItemMetaStat> = {}
  const portalBatchState: PortalDrilldownBatchState = { refreshedTabIds: new Set<number>() }

  try {
    for (const rawText of capped) {
      const itemText = (rawText || '').trim()
      if (!itemText) continue
      const record = recordByText.get(itemText)
      const meta = itemMetaMap[itemText]
      const itemId =
        meta?.itemId ||
        computeStableItemId(rule.id, {
          text: itemText,
          detailUrl: record?.detailUrl,
          fields: record?.fields,
        })

      const matched = matchDrilldownProfile(rule.drilldownProfiles, {
        itemText,
        title: record?.title || meta?.title,
        detailUrl: record?.detailUrl || meta?.detailUrl,
        fields: record?.fields,
        pageUrl: snapshot.pageUrl,
      })

      const rawDetailUrl = matched?.resolvedDetailUrl || record?.detailUrl || meta?.detailUrl || ''
      let finalDetailUrl = isDirectDetailUrl(rawDetailUrl, rule) ? rawDetailUrl : ''
      let drilledFields: Record<string, string> = {}
      let drilledFormFields: SentinelFormField[] = []
      let detailBody = ''
      let itemShot = ''
      let detailDiagnostic = ''

      if (matched?.profile && Date.now() < deadline && !hasPendingUserCommand(rule.id)) {
        const drilled = await extractSingleProfileDetail(
          rule,
          matched.profile,
          finalDetailUrl,
          record,
          senderTab,
          itemText,
          portalBatchState,
        )
        if (isDirectDetailUrl(drilled.detailUrl, rule)) {
          finalDetailUrl = drilled.detailUrl
        }
        drilledFields = drilled.detailFields
        drilledFormFields = sanitizeFormFields(drilled.formFields)
        detailBody = drilled.detailBody
        itemShot = drilled.screenshotBase64
        detailDiagnostic = (drilled.diagnostic || '').trim()
      } else if (matched?.profile) {
        detailDiagnostic = '本轮新增条目下钻超时，已排入下次巡检自动补抓'
      }

      const mergedFields = cleanFallbackListFields(record?.fields, drilledFields)
      const cleanFields: Record<string, string> = {}
      for (const [k, v] of Object.entries(mergedFields)) {
        cleanFields[k] = applyRedaction(v, combinedRedacts)
      }
      const cleanTitle = applyRedaction(record?.title || meta?.title || itemText, combinedRedacts).slice(0, 180)
      const cleanBody = applyRedaction(detailBody, combinedRedacts)
      const cleanSummary = applyRedaction(
        itemText.length > 0 ? itemText : cleanBody.slice(0, 180) || cleanTitle,
        combinedRedacts,
      ).slice(0, 260)

      const fieldKeys = extractPopulatedFieldKeys(drilledFields)
      const hasDrilledData = fieldKeys.length > 0 || cleanBody.trim().length > 0
      statsByItemId[itemId] = {
        hasDrilledData,
        fieldKeys,
        fieldCount: fieldKeys.length,
        bodyLen: cleanBody.trim().length,
        refreshIntervalMin: matched?.profile?.refreshIntervalMin,
        ...(detailDiagnostic && !hasDrilledData ? { diagnostic: detailDiagnostic } : {}),
      }

      const actions = matched?.profile
        ? matched.profile.actions
            .filter((a) => a.label?.trim() || a.steps?.length > 0 || a.api_replay?.url?.trim())
            .map((a) =>
              serializeActionTemplate(a as unknown as Partial<SentinelActionTemplate> & Record<string, unknown>),
            )
        : []

      results.push({
        item_id: itemId,
        title: cleanTitle,
        summary: cleanSummary,
        detail_url: finalDetailUrl,
        subtype_id: matched?.profile?.id || '',
        subtype_name: matched?.profile?.name || '',
        detail_fields: cleanFields,
        ...(drilledFormFields.length > 0 ? { form_fields: drilledFormFields } : {}),
        detail_body: cleanBody,
        ...(detailDiagnostic && !hasDrilledData ? { detail_diagnostic: detailDiagnostic } : {}),
        ...(itemShot ? { screenshot_base64: itemShot } : {}),
        actions,
      })
    }
  } finally {
    if (portalBatchState.tempPortalTabId !== undefined) {
      await chrome.tabs.remove(portalBatchState.tempPortalTabId).catch(() => {})
    }
  }

  return { items: results, statsByItemId }
}

async function refreshDuePendingDetails(
  rule: WatchRule,
  snapshot: CapturedSnapshot,
  itemMetaMap: Record<string, RuleItemMeta>,
  excludeItemTexts: Set<string>,
  combinedRedacts: string[],
  senderTab: chrome.tabs.Tab | undefined,
  now: number,
  settings: ExtensionSettings,
): Promise<{ refreshedCount: number; updatedMeta: Record<string, RuleItemMeta>; metaChanged: boolean }> {
  const updatedMeta: Record<string, RuleItemMeta> = { ...itemMetaMap }
  if (
    !settings.pairingToken.trim() ||
    !rule.drilldownProfiles?.some((p) => p.refreshPendingDetails) ||
    !snapshot.items ||
    snapshot.items.length === 0
  ) {
    return { refreshedCount: 0, updatedMeta, metaChanged: false }
  }

  const recordByText = new Map<string, CapturedItemRecord>()
  for (const rec of snapshot.itemRecords || []) {
    const k = (rec.text || '').trim()
    if (k && !recordByText.has(k)) recordByText.set(k, rec)
  }

  type DueCandidate = {
    itemText: string
    itemId: string
    meta: RuleItemMeta | undefined
    record: CapturedItemRecord | undefined
    profile: WatchDrilldownProfile
    detailUrl: string
    lastRefreshedAt: number
    needsBackfill: boolean
  }
  const candidates: DueCandidate[] = []

  for (const rawText of snapshot.items.slice(0, 80)) {
    const itemText = (rawText || '').trim()
    if (!itemText || excludeItemTexts.has(itemText)) continue
    const record = recordByText.get(itemText)
    const meta = updatedMeta[itemText]
    const matched = matchDrilldownProfile(rule.drilldownProfiles, {
      itemText,
      title: record?.title || meta?.title,
      detailUrl: record?.detailUrl || meta?.detailUrl,
      fields: record?.fields,
      pageUrl: snapshot.pageUrl,
    })
    if (!matched?.profile?.refreshPendingDetails) continue

    const intervalMs = clampRefreshIntervalMin(matched.profile.refreshIntervalMin) * 60_000
    const lastRefreshedAt = meta?.detailRefreshedAt || 0
    const nextEligibleAt = meta?.detailRetryAfter ?? (lastRefreshedAt > 0 ? lastRefreshedAt + intervalMs : 0)
    if (nextEligibleAt > 0 && now < nextEligibleAt) continue

    const itemId =
      meta?.itemId ||
      computeStableItemId(rule.id, {
        text: itemText,
        detailUrl: record?.detailUrl || meta?.detailUrl,
        fields: record?.fields,
      })
    const rawDetailUrl = matched.resolvedDetailUrl || record?.detailUrl || meta?.detailUrl || ''
    const detailUrl = isDirectDetailUrl(rawDetailUrl, rule) ? rawDetailUrl : ''
    const configuredFieldCount = (matched.profile.fields || []).filter((f) => Boolean(f.selector?.trim())).length
    const hasPollutedPortalUrl = Boolean(meta?.detailUrl && isPortalListUrl(meta.detailUrl, rule))
    const needsBackfill =
      !meta?.detailHash ||
      hasPollutedPortalUrl ||
      (configuredFieldCount > 0
        ? (meta?.detailFieldCount || 0) === 0
        : (meta?.detailFieldCount || 0) === 0 && (meta?.detailBodyLen || 0) === 0)
    candidates.push({
      itemText,
      itemId,
      meta,
      record,
      profile: matched.profile,
      detailUrl,
      lastRefreshedAt,
      needsBackfill,
    })
  }

  if (candidates.length === 0) {
    return { refreshedCount: 0, updatedMeta, metaChanged: false }
  }

  // Prioritize items with missing details before refreshing already-populated items
  candidates.sort((a, b) => {
    if (a.needsBackfill !== b.needsBackfill) return a.needsBackfill ? -1 : 1
    return a.lastRefreshedAt - b.lastRefreshedAt
  })
  const batch = candidates.slice(0, MAX_PENDING_DETAIL_REFRESH_PER_TICK)
  const deadline = Date.now() + 25_000
  const changedItems: IngestItemPayload[] = []
  let metaChanged = false
  const portalBatchState: PortalDrilldownBatchState = { refreshedTabIds: new Set<number>() }

  try {
    for (const cand of batch) {
      if (Date.now() >= deadline || hasPendingUserCommand(rule.id)) break
      const intervalMs = clampRefreshIntervalMin(cand.profile.refreshIntervalMin) * 60_000
      const effectiveSourceFields = compactSourceFields(cand.record?.fields) || cand.meta?.sourceFields
      const effectiveRecord: CapturedItemRecord | undefined = cand.record
        ? {
            ...cand.record,
            ...(effectiveSourceFields && !cand.record.fields ? { fields: effectiveSourceFields } : {}),
          }
        : effectiveSourceFields
          ? {
              text: cand.itemText,
              title: cand.meta?.title || cand.itemText,
              ...(cand.meta?.detailUrl ? { detailUrl: cand.meta.detailUrl } : {}),
              fields: effectiveSourceFields,
            }
          : undefined
      const drilled = await extractSingleProfileDetail(
        rule,
        cand.profile,
        cand.detailUrl,
        effectiveRecord,
        senderTab,
        cand.itemText,
        portalBatchState,
      )
      const finalDetailUrl = isDirectDetailUrl(drilled.detailUrl, rule)
        ? drilled.detailUrl
        : isDirectDetailUrl(cand.detailUrl, rule)
          ? cand.detailUrl
          : ''
      const prevDirectUrl = isDirectDetailUrl(cand.meta?.detailUrl, rule) ? cand.meta!.detailUrl! : ''
      const mergedFields = cleanFallbackListFields(cand.record?.fields, drilled.detailFields)
      const cleanFields: Record<string, string> = {}
      for (const [k, v] of Object.entries(mergedFields)) {
        cleanFields[k] = applyRedaction(v, combinedRedacts)
      }
      const cleanBody = applyRedaction(drilled.detailBody || '', combinedRedacts)
      const drilledFormFields = sanitizeFormFields(drilled.formFields)
      const hasDrilledData =
        Object.keys(drilled.detailFields || {}).length > 0 ||
        Boolean(cleanBody.trim()) ||
        drilledFormFields.length > 0
      const newHash = hasDrilledData ? computeDetailContentHash(cleanFields, cleanBody, drilledFormFields) : ''
      const prevHash = cand.meta?.detailHash || ''
      const evalCheck = evaluateRefreshedDetailCandidate(cand.meta, {
        drilledFields: drilled.detailFields,
        detailBody: cleanBody,
        detailHash: newHash,
      })

      if (!hasDrilledData) {
        // Failed refresh: do NOT lock out for full 10-minute interval; schedule fast retry on next patrol tick!
        updatedMeta[cand.itemText] = {
          itemId: cand.itemId,
          title: (cand.record?.title || cand.meta?.title || cand.itemText).slice(0, 180),
          ...(finalDetailUrl ? { detailUrl: finalDetailUrl } : prevDirectUrl ? { detailUrl: prevDirectUrl } : {}),
          ...(effectiveSourceFields ? { sourceFields: effectiveSourceFields } : {}),
          ...(prevHash ? { detailHash: prevHash } : {}),
          ...(cand.meta?.detailFieldCount !== undefined ? { detailFieldCount: cand.meta.detailFieldCount } : {}),
          ...(cand.meta?.detailFieldKeys?.length ? { detailFieldKeys: cand.meta.detailFieldKeys } : {}),
          ...(cand.meta?.detailBodyLen !== undefined ? { detailBodyLen: cand.meta.detailBodyLen } : {}),
          ...(cand.meta?.detailRefreshedAt ? { detailRefreshedAt: cand.meta.detailRefreshedAt } : {}),
          detailRetryAfter: now + computeDetailRetryDelayMs(cand.profile.refreshIntervalMin, true),
          ...(drilled.diagnostic ? { detailDiagnostic: drilled.diagnostic } : {}),
        }
        metaChanged = true
        continue
      }

      if (evalCheck.reason === 'partial_regression') {
        // Guard against transient partial async render overwriting a previously complete detail card
        updatedMeta[cand.itemText] = {
          itemId: cand.itemId,
          title: (cand.record?.title || cand.meta?.title || cand.itemText).slice(0, 180),
          ...(finalDetailUrl ? { detailUrl: finalDetailUrl } : prevDirectUrl ? { detailUrl: prevDirectUrl } : {}),
          ...(effectiveSourceFields ? { sourceFields: effectiveSourceFields } : {}),
          ...(prevHash ? { detailHash: prevHash } : {}),
          ...(cand.meta?.detailFieldCount !== undefined ? { detailFieldCount: cand.meta.detailFieldCount } : {}),
          ...(cand.meta?.detailFieldKeys?.length ? { detailFieldKeys: cand.meta.detailFieldKeys } : {}),
          ...(cand.meta?.detailBodyLen !== undefined ? { detailBodyLen: cand.meta.detailBodyLen } : {}),
          ...(cand.meta?.detailRefreshedAt ? { detailRefreshedAt: cand.meta.detailRefreshedAt } : {}),
          detailRetryAfter: now + computeDetailRetryDelayMs(cand.profile.refreshIntervalMin, true),
          detailDiagnostic: '本次重抓字段不完整（异步内容可能未加载完），已保留上次完整详情并延后重试',
        }
        metaChanged = true
        continue
      }

      updatedMeta[cand.itemText] = {
        itemId: cand.itemId,
        title: (cand.record?.title || cand.meta?.title || cand.itemText).slice(0, 180),
        ...(finalDetailUrl ? { detailUrl: finalDetailUrl } : prevDirectUrl ? { detailUrl: prevDirectUrl } : {}),
        ...(effectiveSourceFields ? { sourceFields: effectiveSourceFields } : {}),
        ...(newHash ? { detailHash: newHash } : prevHash ? { detailHash: prevHash } : {}),
        detailFieldCount: Math.max(cand.meta?.detailFieldCount || 0, evalCheck.fieldCount),
        ...(evalCheck.fieldKeys.length > 0
          ? { detailFieldKeys: evalCheck.fieldKeys }
          : cand.meta?.detailFieldKeys?.length
            ? { detailFieldKeys: cand.meta.detailFieldKeys }
            : {}),
        detailBodyLen: Math.max(cand.meta?.detailBodyLen || 0, evalCheck.bodyLen),
        detailRefreshedAt: now,
        detailRetryAfter: now + intervalMs,
      }
      metaChanged = true

      if (evalCheck.accept) {
        const cleanTitle = applyRedaction(cand.record?.title || cand.meta?.title || cand.itemText, combinedRedacts).slice(
          0,
          180,
        )
        const cleanSummary = applyRedaction(
          cand.itemText.length > 0 ? cand.itemText : cleanBody.slice(0, 180) || cleanTitle,
          combinedRedacts,
        ).slice(0, 260)
        const actions = cand.profile.actions
          .filter((a) => a.label?.trim() || a.steps?.length > 0 || a.api_replay?.url?.trim())
          .map((a) =>
            serializeActionTemplate(a as unknown as Partial<SentinelActionTemplate> & Record<string, unknown>),
          )
        changedItems.push({
          item_id: cand.itemId,
          title: cleanTitle,
          summary: cleanSummary,
          detail_url: finalDetailUrl,
          subtype_id: cand.profile.id,
          subtype_name: cand.profile.name,
          detail_fields: cleanFields,
          ...(drilledFormFields.length > 0 ? { form_fields: drilledFormFields } : {}),
          detail_body: cleanBody,
          ...(drilled.screenshotBase64 ? { screenshot_base64: drilled.screenshotBase64 } : {}),
          actions,
        })
      }
    }
  } finally {
    if (portalBatchState.tempPortalTabId !== undefined) {
      await chrome.tabs.remove(portalBatchState.tempPortalTabId).catch(() => {})
    }
  }

  if (metaChanged) {
    await patchRuleState(rule.id, { lastItemMeta: updatedMeta }).catch(() => {})
  }

  if (changedItems.length > 0) {
    await sendEventToAstrorder(settings, {
      rule_id: rule.id,
      rule_name: rule.name,
      source: snapshot.source,
      page_url: snapshot.pageUrl,
      page_title: snapshot.pageTitle,
      selector: rule.captureMode === 'list' ? rule.itemSelector : rule.selector,
      matched_count: snapshot.matchedCount,
      fields: snapshot.fields,
      items: changedItems,
      detail_refresh: true,
      timestamp: new Date(now).toISOString(),
      actions: {},
    }).catch(() => {})
  }

  return { refreshedCount: changedItems.length, updatedMeta, metaChanged }
}

async function processSnapshot(
  rawSnapshot: CapturedSnapshot,
  senderTab?: chrome.tabs.Tab,
  forceRun = false,
): Promise<{ status: string; summary: string; triggered: boolean }> {
  return await withRuleLock(rawSnapshot.ruleId, () =>
    processSnapshotUnlocked(rawSnapshot, senderTab, forceRun),
  )
}

async function processSnapshotUnlocked(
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
  const prevState = states[rule.id]
  const outcome = evaluateSnapshot(rule, prevState, snapshot, now)

  const isTransientEmpty =
    !outcome.shouldTrigger && !outcome.isBaseline && outcome.nextState.emptySinceAt !== undefined
  const nextItemMeta = isTransientEmpty
    ? prevState?.lastItemMeta || {}
    : buildItemMetaMap(
        rule.id,
        outcome.nextState.lastItems || [],
        snapshot.itemRecords,
        prevState?.lastItemMeta,
      )

  await updateRuleState(rule.id, {
    ...outcome.nextState,
    lastItemMeta: nextItemMeta,
  })

  const removedResolved =
    !isTransientEmpty && !outcome.isBaseline && (outcome.diff.removed_items?.length || 0) > 0
      ? resolveRemovedItems(rule.id, outcome.diff.removed_items, prevState?.lastItemMeta)
      : { removed_item_ids: [], removed_item_titles: [] }

  const hasAuthoritativeList =
    (rule.captureMode === 'list' || rule.captureMode === 'xhr') &&
    !isTransientEmpty &&
    !snapshot.authExpired
  const activeSnapshotPayload = hasAuthoritativeList
    ? (() => {
        const resolved = resolveRemovedItems(rule.id, outcome.nextState.lastItems || [], nextItemMeta)
        return {
          active_snapshot: true as const,
          active_item_ids: resolved.removed_item_ids,
          active_item_titles: resolved.removed_item_titles,
        }
      })()
    : undefined

  if (!outcome.shouldTrigger) {
    // Auto-reconciliation:
    // 1. Edge-triggered removal sync whenever tracked items disappear from the list.
    // 2. Periodic level-triggered reconcile_only sync (and immediate on SW boot) so stale cards whose
    //    removal edge was ever missed (crash/reload/concurrency) are still auto-closed by Astrorder.
    const shouldSendRemoval = removedResolved.removed_item_ids.length > 0
    const shouldSendQuietReconcile =
      !shouldSendRemoval &&
      Boolean(activeSnapshotPayload) &&
      now - (lastActiveReconcileAt.get(rule.id) || 0) >= ACTIVE_RECONCILE_INTERVAL_MS
    if ((shouldSendRemoval || shouldSendQuietReconcile) && settings.pairingToken.trim()) {
      await sendEventToAstrorder(settings, {
        rule_id: rule.id,
        rule_name: rule.name,
        source: snapshot.source,
        page_url: snapshot.pageUrl,
        page_title: snapshot.pageTitle,
        selector: rule.captureMode === 'list' ? rule.itemSelector : rule.selector,
        matched_count: snapshot.matchedCount,
        diff: outcome.diff,
        fields: snapshot.fields,
        items: [],
        ...(shouldSendRemoval
          ? {
              removed_item_ids: removedResolved.removed_item_ids,
              removed_item_titles: removedResolved.removed_item_titles,
            }
          : { reconcile_only: true }),
        ...(activeSnapshotPayload || {}),
        fingerprint: outcome.fingerprint,
        timestamp: new Date(now).toISOString(),
        actions: {},
      })
        .then(() => {
          if (activeSnapshotPayload) lastActiveReconcileAt.set(rule.id, now)
        })
        .catch(() => {})
    }
    if (
      !isTransientEmpty &&
      !outcome.isBaseline &&
      (!rule.respectQuietHours || !isWithinQuietHours(new Date(now), settings))
    ) {
      const refreshed = await refreshDuePendingDetails(
        rule,
        snapshot,
        nextItemMeta,
        new Set<string>(),
        combinedRedacts,
        senderTab,
        now,
        settings,
      ).catch(() => ({ refreshedCount: 0, updatedMeta: nextItemMeta, metaChanged: false }))
      if (refreshed.refreshedCount > 0) {
        return {
          status: 'refreshed',
          summary: `已刷新 ${refreshed.refreshedCount} 条条目最新详情并同步更新`,
          triggered: false,
        }
      }
    }
    return {
      status: outcome.isBaseline ? 'baseline' : 'unchanged',
      summary: outcome.reason,
      triggered: false,
    }
  }

  if (!forceRun && rule.respectQuietHours && isWithinQuietHours(new Date(now), settings)) {
    return { status: 'quiet_hours', summary: '免打扰时段内跳过推送', triggered: false }
  }

  // Per-item granular drilldown for newly added items (capped at MAX_DRILLDOWN_ITEMS_PER_TICK)
  const drilldownResult =
    outcome.diff.added_items && outcome.diff.added_items.length > 0
      ? await drilldownAddedItems(
          rule,
          snapshot,
          outcome.diff.added_items,
          nextItemMeta,
          combinedRedacts,
          senderTab,
        )
      : { items: [] as IngestItemPayload[], statsByItemId: {} as Record<string, DrilledItemMetaStat> }
  const ingestedItems = drilldownResult.items

  // Persist newly discovered direct detail_url + detailHash + retry schedule into lastItemMeta
  let effectiveMetaMap: Record<string, RuleItemMeta> = { ...nextItemMeta }
  if (ingestedItems.length > 0) {
    let metaUpdated = false
    for (const ing of ingestedItems) {
      const stat = drilldownResult.statsByItemId[ing.item_id]
      const hasDrilledData = Boolean(stat?.hasDrilledData)
      const detailHash = hasDrilledData ? computeDetailContentHash(ing.detail_fields, ing.detail_body) : ''
      const retryDelayMs = computeDetailRetryDelayMs(stat?.refreshIntervalMin, !hasDrilledData)
      const directDetailUrl = isDirectDetailUrl(ing.detail_url, rule) ? ing.detail_url : ''
      for (const [key, m] of Object.entries(effectiveMetaMap)) {
        if (m.itemId === ing.item_id) {
          const existingDirectUrl = isDirectDetailUrl(m.detailUrl, rule) ? m.detailUrl : ''
          effectiveMetaMap[key] = {
            ...m,
            ...(directDetailUrl
              ? { detailUrl: directDetailUrl }
              : existingDirectUrl
                ? { detailUrl: existingDirectUrl }
                : { detailUrl: undefined }),
            ...(detailHash ? { detailHash } : {}),
            ...(hasDrilledData
              ? {
                  detailFieldCount: stat?.fieldCount || 0,
                  detailFieldKeys: stat?.fieldKeys || [],
                  detailBodyLen: stat?.bodyLen || 0,
                  detailRefreshedAt: now,
                  detailRetryAfter: now + retryDelayMs,
                  detailDiagnostic: undefined,
                }
              : {
                  detailRetryAfter: now + retryDelayMs,
                  ...(stat?.diagnostic ? { detailDiagnostic: stat.diagnostic } : {}),
                }),
          }
          metaUpdated = true
        }
      }
    }
    if (metaUpdated) {
      await patchRuleState(rule.id, { lastItemMeta: effectiveMetaMap }).catch(() => {})
    }
  }

  // Also refresh any other still-pending items whose refresh interval is due
  if (
    !isTransientEmpty &&
    !outcome.isBaseline &&
    Date.now() - now < 35_000 &&
    rule.drilldownProfiles?.some((p) => p.refreshPendingDetails)
  ) {
    const excludeSet = new Set((outcome.diff.added_items || []).map((s) => (s || '').trim()).filter(Boolean))
    await refreshDuePendingDetails(
      rule,
      snapshot,
      effectiveMetaMap,
      excludeSet,
      combinedRedacts,
      senderTab,
      now,
      settings,
    ).catch(() => {})
  }

  // Capture screenshot if any downstream action wants one and sender tab is active
  let screenshotBase64 = ''
  const wantsShot =
    (rule.actions.astrorderAgent.enabled && rule.actions.astrorderAgent.attachScreenshot) ||
    (rule.actions.astrorderIM.enabled && rule.actions.astrorderIM.sendScreenshot)
  if (wantsShot && senderTab?.active) {
    screenshotBase64 = await tryCaptureVisibleScreenshot(senderTab.windowId, snapshot.captureRect)
  }

  const results = await dispatchRuleActions(
    rule,
    snapshot,
    outcome.diff,
    outcome.fingerprint,
    screenshotBase64,
    settings,
    ingestedItems,
    removedResolved,
    activeSnapshotPayload,
  )
  if (activeSnapshotPayload && results.some((r) => r.channel === 'astrorder' && r.ok)) {
    lastActiveReconcileAt.set(rule.id, now)
  }
  const drilldownDiagnostics = ingestedItems
    .filter((it) => Boolean(it.detail_diagnostic))
    .map((it) => `「${it.title.slice(0, 24)}」${it.detail_diagnostic}`)
  if (drilldownDiagnostics.length > 0) {
    results.push({
      channel: 'detail_drilldown',
      ok: false,
      detail: `部分条目详情下钻未成功（将在下次巡检自动补抓）：${drilldownDiagnostics.join('；')}`.slice(0, 260),
    })
  }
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
  ingestedItems: IngestItemPayload[] = [],
  removedResolved: { removed_item_ids: string[]; removed_item_titles: string[] } = {
    removed_item_ids: [],
    removed_item_titles: [],
  },
  activeSnapshotPayload?: {
    active_snapshot: true
    active_item_ids: string[]
    active_item_titles: string[]
  },
): Promise<Array<{ channel: string; ok: boolean; detail: string }>> {
  const results: Array<{ channel: string; ok: boolean; detail: string }> = []
  const nowIso = new Date().toISOString()

  const needsAstrorder =
    rule.actions.astrorderAgent.enabled ||
    rule.actions.astrorderTodo.enabled ||
    rule.actions.astrorderDynamicIsland.enabled ||
    rule.actions.astrorderIM.enabled
  const shouldPostAstrorder = needsAstrorder || Boolean(settings.pairingToken.trim())

  if (shouldPostAstrorder) {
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
      ...(ingestedItems.length > 0 ? { items: ingestedItems } : {}),
      ...(removedResolved.removed_item_ids.length > 0
        ? {
            removed_item_ids: removedResolved.removed_item_ids,
            removed_item_titles: removedResolved.removed_item_titles,
          }
        : {}),
      ...(activeSnapshotPayload || {}),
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
        results.push({
          channel: '星序桥接',
          ok: true,
          detail: ingestedItems.length > 0 ? `已送达星序（${ingestedItems.length} 项）` : '已送达星序',
        })
      }
    } catch (err) {
      if (needsAstrorder) {
        results.push({
          channel: '星序桥接',
          ok: false,
          detail: err instanceof Error ? err.message : String(err),
        })
      }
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
    const itemRecords = extractXhrItemRecords(extracted, rule.xhrItemField, effectivePageUrl)
    const res = await processSnapshot(
      {
        ruleId: rule.id,
        source: 'scheduled',
        pageUrl: effectivePageUrl,
        pageTitle,
        text: normalized.text,
        items: normalized.items,
        ...(itemRecords.length > 0 ? { itemRecords } : {}),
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
    const created = await createManagedTab({ url: bgTabUrl, active: false })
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

      const parsed = await parseHtmlOffscreen(bodyText, rule, resp.url || targetUrl)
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
          ...(parsed.itemRecords ? { itemRecords: parsed.itemRecords } : {}),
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
    const created = await createManagedTab({ url: targetUrl, active: false })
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

const PATROL_MEM_LOCK_STALE_MS = 120_000
let patrolCycleStartedAt = 0
let lastWatchdogCheckAt = 0

async function runPatrolCycle(
  source: 'alarm' | 'watchdog' | 'manual' | 'startup',
  options?: { forceAll?: boolean; ignoreQuietHours?: boolean },
): Promise<{ checkedRules: number; skippedQuietRules: number; errorRules: number; busy?: boolean }> {
  const now = Date.now()
  const breakLock = source === 'manual' || Boolean(options?.forceAll)
  const memLockActive =
    patrolCycleStartedAt > 0 &&
    now - patrolCycleStartedAt >= 0 &&
    now - patrolCycleStartedAt < PATROL_MEM_LOCK_STALE_MS
  if (!breakLock && memLockActive) {
    return { checkedRules: 0, skippedQuietRules: 0, errorRules: 0, busy: true }
  }
  const prevHealth = await getPatrolHealth().catch((): PatrolHealth => ({}))
  if (!breakLock && isPatrolLockActive(prevHealth.inProgressSince, now)) {
    return { checkedRules: 0, skippedQuietRules: 0, errorRules: 0, busy: true }
  }

  const cycleToken = Math.max(now, patrolCycleStartedAt + 1)
  patrolCycleStartedAt = cycleToken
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

    void wsBridge.ensureConnected()
    void syncCatalogToAstrorder()

    const [rules, states, settings, openTabs, focusedWin] = await Promise.all([
      getRules(),
      getRuleStates(),
      getSettings(),
      chrome.tabs.query({}),
      chrome.windows.getLastFocused().catch(() => null),
    ])
    const nowDate = new Date(now)
    const quietActive = !options?.ignoreQuietHours && isWithinQuietHours(nowDate, settings)

    // Pass 1: Protect watched tabs from discard + periodic page auto-refresh (hard-capped at 25s so it can never hang runPatrolCycle!)
    const reloadedTabIds = new Set<number>()
    const refreshedNonScheduledRules: Array<{ rule: WatchRule; tab: chrome.tabs.Tab }> = []
    try {
      await withTimeout(
        (async () => {
          // Keep all watched tabs protected from Chrome/Edge Memory Saver auto-discarding
          await protectWatchedTabsFromDiscard(rules, openTabs)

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
        })(),
        25_000,
        '巡检刷新阶段',
      )
    } catch (pass1Err) {
      lastErrorMessage = pass1Err instanceof Error ? pass1Err.message : String(pass1Err)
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
      if (activeRuleLocks.has(rule.id)) {
        continue
      }
      checkedRules++
      try {
        const patrolTimeoutMs = (rule.drilldownProfiles?.length || 0) > 0 ? 95_000 : 45_000
        const res = await withTimeout(
          runSingleRulePatrol(rule, Boolean(options?.forceAll)),
          patrolTimeoutMs,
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
    if (patrolCycleStartedAt === cycleToken) {
      patrolCycleStartedAt = 0
    }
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
  if (alarm.name === REMOTE_BRIDGE_ALARM_NAME) {
    void wsBridge.ensureConnected({ force: true })
    if (!wsBridge.isConnected() && !wsBridge.isAuthPaused() && wsBridge.getConsecutiveOpenFailures() >= 3) {
      void ensureHttpPollFallback()
    }
    return
  }
  if (alarm.name !== PATROL_ALARM_NAME) return
  void wsBridge.ensureConnected()
  void runPatrolCycle('alarm')
})

chrome.windows.onFocusChanged.addListener((windowId) => {
  if (windowId === chrome.windows.WINDOW_ID_NONE) return
  void wsBridge.ensureConnected()
  kickWatchdogIfStale()
})

chrome.tabs.onActivated.addListener(() => {
  void wsBridge.ensureConnected()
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

const REQUIRED_CONTENT_SCRIPT_VERSION = 17

async function ensureContentScriptOnTab(tabId: number): Promise<void> {
  try {
    const ping = (await chrome.tabs.sendMessage(tabId, { type: 'SENTINEL_PING' }, { frameId: 0 })) as
      | { ok?: boolean; version?: number }
      | undefined
    if (ping?.ok && (ping.version || 0) >= REQUIRED_CONTENT_SCRIPT_VERSION) {
      return
    }
  } catch {
    // Content script not injected or outdated
  }
  await chrome.scripting.executeScript({
    target: { tabId, allFrames: true },
    files: ['content/content.js'],
  })
}

async function waitForTabCompleteIfLoading(tabId: number, timeoutMs = 18_000): Promise<void> {
  const tab = await chrome.tabs.get(tabId).catch(() => null)
  if (!tab || tab.status === 'complete') return
  await waitForTabLoad(tabId, timeoutMs).catch(() => {})
}

function createTabNavigationObserver(tabId: number): NavigationObserver {
  let started = false
  let completed = false
  let disposed = false
  let initialUrl = ''
  const waiters = new Set<() => void>()

  void chrome.tabs
    .get(tabId)
    .then((t) => {
      if (!disposed && t?.url && !initialUrl) {
        initialUrl = t.url
      }
    })
    .catch(() => {})

  const notifyWaiters = () => {
    for (const fn of Array.from(waiters)) {
      try {
        fn()
      } catch {
        // ignore
      }
    }
  }

  const onUpdated = (updatedId: number, changeInfo: chrome.tabs.TabChangeInfo) => {
    if (disposed || updatedId !== tabId) return
    if (changeInfo.status === 'loading') {
      started = true
      completed = false
      notifyWaiters()
      return
    }
    if (changeInfo.url && initialUrl && changeInfo.url !== initialUrl) {
      started = true
      if (changeInfo.status !== 'complete') {
        completed = false
      }
      notifyWaiters()
    }
    if (changeInfo.status === 'complete' && started) {
      completed = true
      notifyWaiters()
    }
  }

  chrome.tabs.onUpdated.addListener(onUpdated)

  return {
    didStartNavigating: () => started,
    didCompleteNavigation: () => completed,
    confirmNavigation: async (probeMs = 450) => {
      if (started) return true
      if (disposed) return false
      const deadline = Date.now() + Math.max(80, probeMs)
      while (!disposed) {
        if (started) return true
        const curTab = await chrome.tabs.get(tabId).catch(() => null)
        if (!curTab) return false
        if (curTab.status === 'loading') {
          started = true
          completed = false
          return true
        }
        if (curTab.url && initialUrl && curTab.url !== initialUrl) {
          started = true
          completed = curTab.status === 'complete'
          return true
        }
        const remaining = deadline - Date.now()
        if (remaining <= 0) break
        const waitSlice = Math.min(80, remaining)
        await new Promise<void>((resolve) => {
          let settled = false
          const done = () => {
            if (settled) return
            settled = true
            clearTimeout(timer)
            waiters.delete(done)
            resolve()
          }
          const timer = setTimeout(done, waitSlice)
          waiters.add(done)
        })
      }
      return started
    },
    waitForComplete: async (timeoutMs: number, expectSoon = false) => {
      if (disposed) return { reloaded: started, timedOut: false }
      const deadline = Date.now() + Math.max(1000, timeoutMs)
      const expectDeadline = Date.now() + (expectSoon ? 1400 : 0)

      while (!disposed && Date.now() < deadline) {
        if (completed) {
          return { reloaded: true, timedOut: false }
        }
        const curTab = await chrome.tabs.get(tabId).catch(() => null)
        if (!curTab) {
          return { reloaded: started, timedOut: false }
        }
        if (curTab.status === 'loading') {
          started = true
          completed = false
        } else if (curTab.status === 'complete') {
          if (started) {
            completed = true
            return { reloaded: true, timedOut: false }
          }
          if (!expectSoon || Date.now() >= expectDeadline) {
            return { reloaded: started, timedOut: false }
          }
        }
        const waitSlice = Math.min(250, Math.max(20, deadline - Date.now()))
        await new Promise<void>((resolve) => {
          let settled = false
          const done = () => {
            if (settled) return
            settled = true
            clearTimeout(timer)
            waiters.delete(done)
            resolve()
          }
          const timer = setTimeout(done, waitSlice)
          waiters.add(done)
        })
      }
      return { reloaded: started, timedOut: !completed }
    },
    dispose: () => {
      if (disposed) return
      disposed = true
      chrome.tabs.onUpdated.removeListener(onUpdated)
      notifyWaiters()
      waiters.clear()
    },
  }
}

async function runPreStepsOnTab(
  tabId: number,
  steps: ScrapeActionStep[],
  params: Record<string, string>,
  opts?: {
    checkCancelled?: boolean
    onProgress?: (info: { stepIndex: number; totalSteps: number; message: string }) => Promise<void> | void
  },
): Promise<PreStepsRunnerResult> {
  return await runPreStepsWithReloadResilience(steps, params, {
    ensureContentScript: () => ensureContentScriptOnTab(tabId),
    sendSingleStep: async (step, runtimeParams, sendOpts) =>
      (await chrome.tabs.sendMessage(
        tabId,
        {
          type: 'SENTINEL_RUN_SCRAPE_STEPS',
          steps: [step],
          params: runtimeParams,
          skipPostWait: sendOpts.skipPostWait,
        },
        { frameId: 0 },
      )) as SingleStepResponse | undefined,
    waitForNetworkQuietOnTab: async (maxMs) => {
      await chrome.tabs.sendMessage(
        tabId,
        { type: 'SENTINEL_WAIT_NET_QUIET', maxMs },
        { frameId: 0 },
      )
    },
    waitForTabCompleteIfLoading: (timeoutMs) => waitForTabCompleteIfLoading(tabId, timeoutMs),
    tabExists: async () => Boolean(await chrome.tabs.get(tabId).catch(() => null)),
    watchNavigation: () => createTabNavigationObserver(tabId),
    isCancelled: opts?.checkCancelled ? () => isScrapeCancelled() : undefined,
    onProgress: opts?.onProgress,
  })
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
  runtimeParams: Record<string, string> = {},
): Promise<Array<Record<string, string>>> {
  const cfg = task.detailEnrich
  if (!cfg?.enabled || cfg.mode !== 'click_row') return pageRows
  const hasDetailTable = Boolean(cfg.detailTable?.enabled)
  const autoExtractBody = Boolean(
    cfg.autoExtractBody === true ||
      (cfg.autoExtractBody !== false && !hasDetailTable && (!cfg.fields || cfg.fields.length === 0)),
  )
  const delayMs = Math.max(250, Math.min(8000, cfg.delayMs || 700))
  const out = pageRows.map((r) => ({ ...r }))
  const detailTables = new Map<number, { columns: string[]; rows: Array<Record<string, string>> }>()
  const matchCol = (cfg.rowMatchColumn || '').trim()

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
      message: `第 ${state.page} 页 · 正在点击第 ${rowIndex + 1} 行${hasDetailTable ? '提取抽屉明细表格' : '下钻详情'}（累计 ${state.drilled + 1}/${state.maxDetails}）…`,
      previewRows: out.slice(Math.max(0, rowIndex - 4), rowIndex + 1),
      startedAt: state.startedAt,
      updatedAt: Date.now(),
    })

    // Watch if clicking the row spawns a new tab (window.open / target="_blank")
    const scrapeTabInfo = await chrome.tabs.get(tabId).catch(() => null)
    let openedTabId: number | undefined
    const onTabCreated = (createdTab: chrome.tabs.Tab) => {
      if (
        openedTabId === undefined &&
        isTabCreatedByTarget(createdTab, {
          targetTabId: tabId,
          targetWindowId: scrapeTabInfo?.windowId,
          targetTabIndex: scrapeTabInfo?.index,
          targetUrl: scrapeTabInfo?.url || '',
          hasPendingManagedCreate: pendingManagedTabCreates > 0,
        })
      ) {
        openedTabId = createdTab.id!
      }
    }
    chrome.tabs.onCreated.addListener(onTabCreated)

    let matchText = ''
    if (matchCol && out[rowIndex][matchCol]) {
      matchText = out[rowIndex][matchCol]
    } else if (!task.itemSelector?.trim()) {
      // Fallback for api_replay list + click_row: pick first substantive string/ID cell on the row
      matchText =
        Object.values(out[rowIndex]).find((v) => {
          const s = (v || '').trim()
          return s.length >= 4 && !/^https?:\/\//i.test(s)
        }) || ''
    }

    let clickRes:
      | {
          ok?: boolean
          outcome?: 'modal' | 'navigated' | 'none'
          newUrl?: string
          values?: Record<string, string>
          tableColumns?: string[]
          tableRows?: Array<Record<string, string>>
        }
      | undefined
    let channelClosedForNav = false
    try {
      await ensureContentScriptOnTab(tabId)
      clickRes = (await chrome.tabs.sendMessage(tabId, {
        type: 'SENTINEL_CLICK_ROW_FOR_DETAIL',
        itemSelector: task.itemSelector || '',
        rowIndex,
        matchText,
        clickTargetSelector: cfg.clickTargetSelector || '',
        clickTargetText: cfg.clickTargetText || '',
        drawerSelector: cfg.drawerSelector || '',
        closeModalSelector: cfg.closeModalSelector || '',
        drawerPreSteps: cfg.drawerPreSteps || [],
        detailTable: cfg.detailTable,
        runtimeParams,
        fields: cfg.fields || [],
        autoExtractBody,
        waitMs: Math.max(1800, delayMs + 1400),
      })) as typeof clickRes
    } catch {
      // Full-page navigation closes the message channel immediately
      channelClosedForNav = true
    } finally {
      // Give window.open a brief window to fire onCreated if click returned fast
      if (openedTabId === undefined && clickRes?.ok !== false && clickRes?.outcome === 'none') {
        await new Promise((r) => setTimeout(r, 450))
      }
      chrome.tabs.onCreated.removeListener(onTabCreated)
    }
    if (clickRes?.ok === false) {
      openedTabId = undefined
    }

    try {
      if (clickRes?.outcome === 'modal') {
        // Case 1: Drawer / Modal opened & extracted inline
        if (clickRes.values) {
          for (const [k, v] of Object.entries(clickRes.values)) {
            if (v) out[rowIndex][k] = v
          }
        }
        if (hasDetailTable && clickRes.tableRows && clickRes.tableRows.length > 0) {
          detailTables.set(rowIndex, {
            columns: clickRes.tableColumns || Object.keys(clickRes.tableRows[0] || {}),
            rows: clickRes.tableRows,
          })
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
            detailTable: cfg.detailTable,
            drawerPreSteps: cfg.drawerPreSteps || [],
            runtimeParams,
            drawerSelector: cfg.drawerSelector || '',
          })) as
            | {
                ok?: boolean
                values?: Record<string, string>
                tableColumns?: string[]
                tableRows?: Array<Record<string, string>>
                url?: string
              }
            | undefined
          if (det?.ok && det.values) {
            for (const [k, v] of Object.entries(det.values)) {
              if (v) out[rowIndex][k] = v
            }
          }
          if (hasDetailTable && det?.tableRows && det.tableRows.length > 0) {
            detailTables.set(rowIndex, {
              columns: det.tableColumns || Object.keys(det.tableRows[0] || {}),
              rows: det.tableRows,
            })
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
            detailTable: cfg.detailTable,
            drawerPreSteps: cfg.drawerPreSteps || [],
            runtimeParams,
            drawerSelector: cfg.drawerSelector || '',
          })) as
            | {
                ok?: boolean
                values?: Record<string, string>
                tableColumns?: string[]
                tableRows?: Array<Record<string, string>>
                url?: string
              }
            | undefined
          if (det?.ok && det.values) {
            for (const [k, v] of Object.entries(det.values)) {
              if (v) out[rowIndex][k] = v
            }
          }
          if (hasDetailTable && det?.tableRows && det.tableRows.length > 0) {
            detailTables.set(rowIndex, {
              columns: det.tableColumns || Object.keys(det.tableRows[0] || {}),
              rows: det.tableRows,
            })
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

  if (hasDetailTable && detailTables.size > 0) {
    return expandRowsWithDetailTable(out, detailTables, cfg.detailTable)
  }
  return out
}

async function enrichRowsWithDetailPages(
  tabId: number,
  task: ScrapeTask,
  rows: Array<Record<string, string>>,
  startedAt: number,
  pagesScraped: number,
  maxPages: number,
  runtimeParams: Record<string, string> = {},
): Promise<Array<Record<string, string>>> {
  const cfg = task.detailEnrich
  if (!cfg?.enabled) {
    return rows
  }

  // Case A: Detail API direct replay (works seamlessly after BOTH api_replay and DOM main lists!)
  if (cfg.mode === 'api_replay') {
    const apiCfg = cfg.detailApiReplay
    if (!apiCfg?.urlTemplate?.trim()) return rows
    const maxDetails = Math.max(1, Math.min(500, cfg.maxDetails || 30))
    const delayMs = Math.max(100, Math.min(8000, cfg.delayMs || 350))
    const limit = Math.min(rows.length, maxDetails)
    const out = rows.map((r) => ({ ...r }))
    const detailTables = new Map<number, { columns: string[]; rows: Array<Record<string, string>> }>()
    await ensureContentScriptOnTab(tabId)

    for (let rowIdx = 0; rowIdx < limit; rowIdx++) {
      if (await isScrapeCancelled()) break
      await setScrapeProgress({
        taskId: task.id,
        taskName: task.name,
        status: 'running',
        currentPage: pagesScraped,
        maxPages,
        rowCount: out.length,
        lastPageAdded: 0,
        message: `⚡ 详情接口直采中：${rowIdx + 1} / ${limit}…`,
        previewRows: out.slice(-6),
        startedAt,
        updatedAt: Date.now(),
      })
      try {
        const req = buildReplayRequest(apiCfg, 1, { params: runtimeParams, row: out[rowIdx] })
        const resp = (await chrome.tabs.sendMessage(tabId, {
          type: 'SENTINEL_API_REPLAY_FETCH',
          url: req.url,
          method: req.method,
          headers: req.headers,
          body: req.body,
        })) as { ok?: boolean; status?: number; text?: string } | undefined
        if (resp?.ok && resp.text) {
          const parsedJson: unknown = JSON.parse(resp.text)
          const arrPath = (apiCfg.arrayPath || '').trim()
          const subRows = arrPath ? extractApiRows(parsedJson, arrPath, apiCfg.fieldMap || []) : []
          if (subRows.length > 0) {
            const cols = collectColumns(subRows)
            detailTables.set(rowIdx, { columns: cols, rows: subRows })
          } else {
            const scalars = extractApiScalarFields(parsedJson, apiCfg.fieldMap || [])
            for (const [k, v] of Object.entries(scalars)) {
              if (v) out[rowIdx][k] = v
            }
          }
        }
      } catch {
        // Skip failed row detail cleanly
      }
      if (rowIdx + 1 < limit) {
        await new Promise((r) => setTimeout(r, delayMs))
      }
    }

    if (detailTables.size > 0) {
      return expandRowsWithDetailTable(out, detailTables, cfg.detailTable || { enabled: true, expandRows: true })
    }
    return out
  }

  // Case B: click_row already ran per-page in DOM mode; if main list came from api_replay, run it now against visible rows
  if (cfg.mode === 'click_row') {
    if (task.paginationMode === 'api_replay') {
      return await enrichCurrentPageByRowClick(
        tabId,
        task,
        rows,
        {
          drilled: 0,
          maxDetails: Math.max(1, Math.min(200, cfg.maxDetails || 20)),
          startedAt,
          page: pagesScraped || 1,
          maxPages,
          totalSoFar: 0,
        },
        runtimeParams,
      )
    }
    return rows
  }

  const hasDetailTable = Boolean(cfg.detailTable?.enabled)
  const autoExtractBody = Boolean(
    cfg.autoExtractBody === true ||
      (cfg.autoExtractBody !== false && !hasDetailTable && (!cfg.fields || cfg.fields.length === 0)),
  )
  if (!cfg.linkColumn?.trim() || (!autoExtractBody && !hasDetailTable && (!cfg.fields || cfg.fields.length === 0))) {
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
  const detailTables = new Map<number, { columns: string[]; rows: Array<Record<string, string>> }>()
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
      const created = await createManagedTab({ url, active: false })
      tempTabId = created.id
      if (tempTabId !== undefined) {
        await waitForTabLoad(tempTabId, 14000)
        await new Promise((r) => setTimeout(r, 1200))
        await ensureContentScriptOnTab(tempTabId)
        const resp = (await chrome.tabs.sendMessage(tempTabId, {
          type: 'SENTINEL_EXTRACT_DETAIL_FIELDS',
          fields: cfg.fields || [],
          autoExtractBody,
          detailTable: cfg.detailTable,
          drawerPreSteps: cfg.drawerPreSteps || [],
          runtimeParams,
          drawerSelector: cfg.drawerSelector || '',
        })) as
          | {
              ok?: boolean
              values?: Record<string, string>
              tableColumns?: string[]
              tableRows?: Array<Record<string, string>>
            }
          | undefined
        if (resp?.ok && resp.values) {
          for (const [k, v] of Object.entries(resp.values)) {
            if (v) out[rowIdx][k] = v
          }
        }
        if (hasDetailTable && resp?.tableRows && resp.tableRows.length > 0) {
          detailTables.set(rowIdx, {
            columns: resp.tableColumns || Object.keys(resp.tableRows[0] || {}),
            rows: resp.tableRows,
          })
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
  if (hasDetailTable && detailTables.size > 0) {
    return expandRowsWithDetailTable(out, detailTables, cfg.detailTable)
  }
  return out
}

async function runScrapeTask(
  task: ScrapeTask,
  autoDeliver: boolean,
  options?: { resumeCheckpoint?: ScrapeCheckpoint; targetTabId?: number; runtimeParams?: Record<string, string> },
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
    const effectiveParams = resolveRuntimeParams(effectiveTask, options?.runtimeParams)

    // Pre-Scrape Input Parameters & SPA/Full-Reload Filter Steps (runs step-by-step from service worker)
    if (!resume && effectiveTask.preSteps && effectiveTask.preSteps.length > 0) {
      await setScrapeProgress({
        taskId: effectiveTask.id,
        taskName: effectiveTask.name,
        status: 'running',
        currentPage: 0,
        maxPages,
        rowCount: collected.length,
        lastPageAdded: 0,
        message: `正在按入参执行前置筛选操作（共 ${effectiveTask.preSteps.length} 步）…`,
        previewRows: [],
        startedAt,
        updatedAt: Date.now(),
      })
      const stepRes = await runPreStepsOnTab(tabId, effectiveTask.preSteps, effectiveParams, {
        checkCancelled: true,
        onProgress: async ({ message }) => {
          await setScrapeProgress({
            taskId: effectiveTask.id,
            taskName: effectiveTask.name,
            status: 'running',
            currentPage: 0,
            maxPages,
            rowCount: collected.length,
            lastPageAdded: 0,
            message,
            previewRows: [],
            startedAt,
            updatedAt: Date.now(),
          })
        },
      })
      if (!stepRes.ok) {
        if (await isScrapeCancelled()) {
          stoppedByUser = true
        } else {
          throw new Error(stepRes.error || '前置筛选步骤执行失败，请检查选择器或入参配置')
        }
      }
      // Refresh tab URL/title if switching account/region reloaded or navigated the page
      await waitForTabCompleteIfLoading(tabId, 18_000)
      await ensureContentScriptOnTab(tabId).catch(() => {})
      const refreshedTab = await chrome.tabs.get(tabId).catch(() => null)
      if (refreshedTab?.url) lastPageUrl = refreshedTab.url
      if (refreshedTab?.title) lastPageTitle = refreshedTab.title
      await new Promise((r) => setTimeout(r, 350))
    }

    // Mode 0: API Protocol Direct Replay (50~100x faster, zero DOM rendering!)
    if (stoppedByUser) {
      // User cancelled during pre-steps; skip extraction modes cleanly
    } else if (effectiveTask.paginationMode === 'api_replay') {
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
        const req = buildReplayRequest(apiCfg, page, { params: effectiveParams })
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
          pageRows = await enrichCurrentPageByRowClick(
            tabId,
            effectiveTask,
            pageRows,
            clickDetailState,
            effectiveParams,
          )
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

    // Two-stage detail page / drawer / detail API drill-down if enabled!
    if (!stoppedByUser && effectiveTask.detailEnrich?.enabled && collected.length > 0) {
      collected = await enrichRowsWithDetailPages(
        tabId,
        effectiveTask,
        collected,
        startedAt,
        pagesScraped,
        maxPages,
        effectiveParams,
      )
    }

    collected = attachRuntimeParamsToRows(collected, effectiveTask, effectiveParams)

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

type DrilldownActionTabResult =
  | {
      ok: true
      targetTabId: number
      targetTabWindowId?: number
      createdTempTab: boolean
      tempPortalTabId?: number
      openedModal: boolean
      navigatedBack: boolean
    }
  | {
      ok: false
      error_code: string
      error: string
      page_url?: string
      tempPortalTabId?: number
    }

async function drilldownTabFromPortalForAction(
  rule: WatchRule,
  profile: WatchDrilldownProfile | undefined,
  itemTitle: string,
  openTabs: chrome.tabs.Tab[],
  authPatterns: string,
  reportProgress?: WsProgressReporter,
): Promise<DrilldownActionTabResult> {
  let portalTab = findMatchingOpenTabs(rule, openTabs)[0]
  let tempPortalTabId: number | undefined

  if (portalTab?.id !== undefined) {
    if (portalTab.discarded) {
      await reloadTabAndWait(portalTab.id, 14_000).catch(() => {})
      await new Promise((r) => setTimeout(r, 1200))
      portalTab = (await chrome.tabs.get(portalTab.id).catch(() => portalTab)) || portalTab
    }
  } else if (rule.targetUrl && isRealHttpUrl(rule.targetUrl)) {
    const created = await createManagedTab({ url: rule.targetUrl, active: false })
    if (created.id !== undefined) {
      tempPortalTabId = created.id
      const readyPortal = await waitForNavigatedTabReady(created.id, 16_000)
      portalTab = readyPortal || created
    }
  }

  if (!portalTab?.id) {
    return {
      ok: false,
      error_code: 'target_tab_not_found',
      error: '未找到已打开的来源列表标签页，且规则未配置可用的目标 URL',
    }
  }

  const portalTabId = portalTab.id
  const portalInfo = await chrome.tabs.get(portalTabId).catch(() => portalTab)
  const portalUrl = portalInfo?.url || rule.targetUrl || ''
  const portalAuthReason = checkActionAuthExpired(
    rule.targetUrl || '',
    portalUrl,
    portalInfo?.title || '',
    '',
    authPatterns,
  )
  if (portalAuthReason) {
    return {
      ok: false,
      error_code: 'auth_expired',
      error: AUTH_EXPIRED_ERROR,
      page_url: portalUrl,
      tempPortalTabId,
    }
  }

  const cleanTitle = (itemTitle || '').trim()
  if (!cleanTitle) {
    return {
      ok: false,
      error_code: 'drilldown_failed',
      error: '缺少目标条目标题，无法在来源列表页自动定位下钻',
      page_url: portalUrl,
      tempPortalTabId,
    }
  }

  const portalTabInfo = await chrome.tabs.get(portalTabId).catch(() => null)
  const portalTabUrl = portalTabInfo?.url || rule.targetUrl || ''
  let openedTabId: number | undefined
  const pendingCandidateTabIds = new Set<number>()
  let resolveOpenedTab: ((id: number) => void) | null = null
  const openedTabPromise = new Promise<number>((resolve) => {
    resolveOpenedTab = resolve
  })
  const claimPortalChild = (tabId: number) => {
    if (openedTabId !== undefined) return
    openedTabId = tabId
    resolveOpenedTab?.(tabId)
  }
  const onTabCreated = (createdTab: chrome.tabs.Tab) => {
    if (openedTabId !== undefined) return
    const guardCtx = {
      targetTabId: portalTabId,
      targetWindowId: portalTabInfo?.windowId,
      targetTabIndex: portalTabInfo?.index,
      targetUrl: portalTabUrl,
      hasPendingManagedCreate: pendingManagedTabCreates > 0,
    }
    if (isTabCreatedByTarget(createdTab, guardCtx)) {
      claimPortalChild(createdTab.id!)
      return
    }
    if (createdTab.id !== undefined && shouldWatchPendingCreatedTab(createdTab, guardCtx)) {
      const extTab = createdTab as chrome.tabs.Tab & { pendingUrl?: string }
      const initUrl = (extTab.pendingUrl || extTab.url || '').trim()
      if (isSameHostUrl(portalTabUrl, initUrl) && !isPortalListUrl(initUrl, rule)) {
        claimPortalChild(createdTab.id)
        return
      }
      pendingCandidateTabIds.add(createdTab.id)
    }
  }
  const onTabUpdated = (tabId: number, changeInfo: { url?: string }, tab: chrome.tabs.Tab) => {
    if (openedTabId !== undefined || !pendingCandidateTabIds.has(tabId)) return
    const nextUrl = (changeInfo.url || tab.url || '').trim()
    if (!nextUrl || nextUrl === 'about:blank') return
    if (isSameHostUrl(portalTabUrl, nextUrl) && !isPortalListUrl(nextUrl, rule)) {
      claimPortalChild(tabId)
    }
  }
  chrome.tabs.onCreated.addListener(onTabCreated)
  chrome.tabs.onUpdated.addListener(onTabUpdated)

  let clickRes: ClickRowOutcome | undefined
  let channelClosedForNav = false
  try {
    const res = await clickRowAcrossFrames(portalTabId, {
      itemSelector: '',
      rowIndex: -1,
      matchText: cleanTitle,
      clickTargetSelector: profile?.clickTargetSelector || '',
      fields: [],
      autoExtractBody: false,
      stayOpen: true,
      waitMs: 3000,
      waitForSelectorMs: tempPortalTabId !== undefined ? 4500 : 2000,
    })
    clickRes = res.clickRes
    channelClosedForNav = res.channelClosedForNav
  } finally {
    if (openedTabId === undefined && pendingCandidateTabIds.size > 0) {
      for (const cid of pendingCandidateTabIds) {
        const cTab = await chrome.tabs.get(cid).catch(() => null)
        const cUrl = (cTab?.url || '').trim()
        if (cUrl && isSameHostUrl(portalTabUrl, cUrl) && !isPortalListUrl(cUrl, rule)) {
          claimPortalChild(cid)
          break
        }
      }
    }
    if (openedTabId === undefined && !channelClosedForNav && clickRes?.ok !== false && clickRes?.outcome === 'none') {
      await Promise.race([
        openedTabPromise,
        new Promise<void>((r) => setTimeout(r, 2500)),
      ])
    }
    chrome.tabs.onCreated.removeListener(onTabCreated)
    chrome.tabs.onUpdated.removeListener(onTabUpdated)
  }
  if (clickRes?.ok === false) {
    openedTabId = undefined
  }

  if (openedTabId !== undefined) {
    reportProgress?.('opening_detail', '正在打开详情页并等待加载…')
    const readyDetailTab = await waitForNavigatedTabReady(openedTabId, 16_000)
    return {
      ok: true,
      targetTabId: openedTabId,
      targetTabWindowId: readyDetailTab?.windowId,
      createdTempTab: true,
      tempPortalTabId,
      openedModal: false,
      navigatedBack: false,
    }
  }

  if (clickRes?.outcome === 'modal') {
    reportProgress?.('opening_detail', '正在打开详情页并等待加载…')
    return {
      ok: true,
      targetTabId: portalTabId,
      targetTabWindowId: portalInfo?.windowId,
      createdTempTab: tempPortalTabId !== undefined,
      openedModal: true,
      navigatedBack: false,
    }
  }

  if (clickRes?.outcome === 'navigated' || channelClosedForNav) {
    reportProgress?.('opening_detail', '正在打开详情页并等待加载…')
    const readyNavTab = await waitForNavigatedTabReady(portalTabId, 16_000)
    return {
      ok: true,
      targetTabId: portalTabId,
      targetTabWindowId: readyNavTab?.windowId ?? portalInfo?.windowId,
      createdTempTab: tempPortalTabId !== undefined,
      openedModal: false,
      navigatedBack: tempPortalTabId === undefined,
    }
  }

  return {
    ok: false,
    error_code: 'drilldown_failed',
    error:
      clickRes?.error ||
      `未能在来源列表页通过标题「${cleanTitle.slice(0, 36)}」打开对应详情页（条目可能已处理或不在当前页）`,
    page_url: portalUrl,
    tempPortalTabId,
  }
}

async function runActionOnTab(
  tabId: number,
  requestedUrl: string,
  authPatterns: string,
  action: SentinelActionTemplate,
  effectiveInput: string,
  itemId: string | undefined,
  itemTitle: string | undefined,
  detailUrl: string,
  reportProgress?: WsProgressReporter,
  formValues?: Record<string, string>,
  formFields?: SentinelFormField[],
): Promise<{
  curUrl: string
  authExpired: boolean
  execRes?: ExecuteActionFrameResult
}> {
  reportProgress?.('verifying_page', '正在校验登录态与页面操作按钮…')
  const curTab = await chrome.tabs.get(tabId).catch(() => null)
  if (!curTab) {
    return {
      curUrl: detailUrl || '',
      authExpired: false,
      execRes: {
        ok: false,
        error_code: 'target_tab_not_found',
        page_url: detailUrl || '',
        error: '目标详情页标签页已关闭',
      },
    }
  }
  const curUrl = curTab.url || detailUrl || ''
  const curTitle = curTab.title || ''
  const tabAuthReason = checkActionAuthExpired(requestedUrl, curUrl, curTitle, '', authPatterns)
  if (tabAuthReason) {
    return { curUrl, authExpired: true }
  }

  const buildSelfClosedSuccess = (): ExecuteActionFrameResult => ({
    ok: true,
    detail: `已完成「${action.label || '操作'}」（目标详情页提交后已自动关闭）`,
    page_url: curUrl,
  })

  let actionDispatched = false
  let tabClosedAfterDispatch = false
  const onTabRemoved = (removedId: number) => {
    if (removedId === tabId && actionDispatched) {
      tabClosedAfterDispatch = true
    }
  }
  chrome.tabs.onRemoved.addListener(onTabRemoved)

  try {
    reportProgress?.('executing_action', `正在执行「${action.label || '操作'}」…`)
    const execRes = await executeActionAcrossFrames(
      tabId,
      {
        requestedUrl,
        authRedirectPatterns: authPatterns,
        action,
        userInput: effectiveInput,
        formValues,
        formFields,
        itemId,
        itemTitle,
        detailUrl,
      },
      () => {
        actionDispatched = true
      },
    )
    if (!execRes && actionDispatched) {
      if (tabClosedAfterDispatch) {
        return { curUrl, authExpired: false, execRes: buildSelfClosedSuccess() }
      }
      const stillAlive = await chrome.tabs.get(tabId).catch(() => null)
      if (!stillAlive) {
        return { curUrl, authExpired: false, execRes: buildSelfClosedSuccess() }
      }
    }
    return { curUrl, authExpired: false, execRes }
  } catch (err) {
    const msg = err instanceof Error ? err.message : String(err)
    const isTabOrChannelClosed =
      tabClosedAfterDispatch ||
      /no tab with id|message channel closed|message port closed|receiving end does not exist|tab was closed|could not establish connection/i.test(
        msg,
      )
    if (actionDispatched && isTabOrChannelClosed) {
      if (!tabClosedAfterDispatch) {
        await new Promise((r) => setTimeout(r, 150))
      }
      const stillAlive = tabClosedAfterDispatch ? null : await chrome.tabs.get(tabId).catch(() => null)
      if (tabClosedAfterDispatch || !stillAlive) {
        return { curUrl, authExpired: false, execRes: buildSelfClosedSuccess() }
      }
    }
    throw err
  } finally {
    chrome.tabs.onRemoved.removeListener(onTabRemoved)
  }
}

async function executeRemoteCommand(
  settings: ExtensionSettings,
  cmd: RemoteCommand,
  callbacks?: {
    reportProgress?: WsProgressReporter
    sendResult?: WsResultSender
  },
): Promise<void> {
  const reportProgress: WsProgressReporter = (step, message) => {
    try {
      callbacks?.reportProgress?.(step, message)
    } catch {
      // ignore progress reporting errors
    }
  }
  const sendResult: WsResultSender = async (result) => {
    if (callbacks?.sendResult) {
      await callbacks.sendResult(result)
      return
    }
    await postRemoteCommandResult(settings, cmd.id, result)
  }

  try {
    if (cmd.action === 'list_tabs') {
      const tabs = await collectOpenTabSummaries()
      await sendResult({ ok: true, data: { tabs } })
      return
    }

    if (cmd.action === 'list_scrape_tasks') {
      const savedTasks = await getScrapeTasks()
      const tasks = savedTasks.map((t) => ({
        id: t.id,
        name: t.name,
        target_url: resolveTaskTargetUrl(t),
        url_pattern: t.urlPattern || '',
        mode: t.mode,
        pagination_mode: t.paginationMode,
        has_detail_table: Boolean(t.detailEnrich?.enabled && t.detailEnrich.detailTable?.enabled),
        input_params: (t.inputParams || []).map((p) => ({
          key: p.key,
          label: p.label,
          default_value: p.defaultValue,
          ...(p.options && p.options.length > 0 ? { options: p.options } : {}),
        })),
        updated_at: t.updatedAt,
      }))
      await sendResult({ ok: true, data: { tasks } })
      return
    }

    if (cmd.action === 'sniff_page') {
      const tab = await resolveRemoteTargetTab(cmd.payload?.tab_id)
      if (!tab?.id) {
        await sendResult({ ok: false, error: '未找到可嗅探的 http/https 标签页' })
        return
      }
      await ensureContentScriptOnTab(tab.id)
      const resp = (await chrome.tabs.sendMessage(tab.id, { type: 'SENTINEL_SNIFF_PAGE' })) as {
        ok?: boolean
        sniff?: PageSniffResult
        error?: string
      } | undefined
      if (!resp?.ok || !resp.sniff) {
        await sendResult({ ok: false, error: resp?.error || '页面嗅探失败' })
        return
      }
      await sendResult({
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
      const rawParams = cmd.payload?.params
      const runtimeParams: Record<string, string> = {}
      if (rawParams && typeof rawParams === 'object' && !Array.isArray(rawParams)) {
        for (const [k, v] of Object.entries(rawParams as Record<string, unknown>)) {
          if (k.trim() && v !== undefined && v !== null) {
            runtimeParams[k.trim()] = String(v)
          }
        }
      }

      // Resolve saved scrape task first so we know its bound targetUrl before opening/selecting a tab!
      const reqTaskId = String(cmd.payload?.task_id || '').trim()
      const reqTaskName = String(cmd.payload?.task_name || '').trim()
      let savedTask: ScrapeTask | undefined
      if (reqTaskId || reqTaskName) {
        const savedTasks = await getScrapeTasks()
        const found = savedTasks.find(
          (t) =>
            (reqTaskId && t.id === reqTaskId) ||
            (reqTaskName && t.name.trim().toLowerCase() === reqTaskName.toLowerCase()),
        )
        if (!found) {
          await sendResult({
            ok: false,
            error: `未找到已保存的采集方案「${reqTaskId || reqTaskName}」`,
          })
          return
        }
        savedTask = { ...found }
      }

      const explicitTabId = cmd.payload?.tab_id
      const hasExplicitTab =
        explicitTabId !== undefined && explicitTabId !== null && Number.isInteger(Number(explicitTabId)) && Number(explicitTabId) > 0
      const boundTargetUrl =
        String(cmd.payload?.target_url || '').trim() || (savedTask ? resolveTaskTargetUrl(savedTask) : '')
      const shouldOpenNewTab =
        !hasExplicitTab &&
        /^https?:\/\//i.test(boundTargetUrl) &&
        cmd.payload?.open_new_tab !== false &&
        cmd.payload?.reuse_tab !== true

      let tab: chrome.tabs.Tab | undefined
      let createdTempTab = false
      let keepTempTab = Boolean(cmd.payload?.keep_tab)

      try {
        if (hasExplicitTab) {
          tab = await resolveRemoteTargetTab(explicitTabId)
        } else if (shouldOpenNewTab) {
          reportProgress('opening_tab', `正在新建标签页打开 ${boundTargetUrl}…`)
          const created = await createManagedTab({ url: boundTargetUrl, active: false })
          if (created.id !== undefined) {
            createdTempTab = true
            tab = (await waitForNavigatedTabReady(created.id, 22_000)) || created
            // Allow SPA frameworks (React/Vue) to hydrate initial filters & table shell
            await new Promise((r) => setTimeout(r, 1800))
          }
        } else if (savedTask && (savedTask.urlPattern || boundTargetUrl)) {
          const allTabs = await chrome.tabs.query({})
          const matchPat = (savedTask.urlPattern || boundTargetUrl).trim()
          const existing = allTabs.find(
            (t) => t.id !== undefined && t.url && /^https?:\/\//i.test(t.url) && matchesUrlPattern(t.url, matchPat),
          )
          if (existing?.id !== undefined) {
            tab = existing
            if (existing.discarded) {
              await reloadTabAndWait(existing.id, 16_000).catch(() => {})
              await new Promise((r) => setTimeout(r, 1200))
              tab = (await chrome.tabs.get(existing.id).catch(() => existing)) || existing
            }
          } else if (/^https?:\/\//i.test(boundTargetUrl)) {
            reportProgress('opening_tab', `未发现已打开页面，正在新建标签页打开 ${boundTargetUrl}…`)
            const created = await createManagedTab({ url: boundTargetUrl, active: false })
            if (created.id !== undefined) {
              createdTempTab = true
              tab = (await waitForNavigatedTabReady(created.id, 22_000)) || created
              await new Promise((r) => setTimeout(r, 1800))
            }
          }
        }
        if (!tab) {
          tab = await resolveRemoteTargetTab(explicitTabId)
        }
        if (!tab?.id || !tab.url) {
          await sendResult({ ok: false, error: '未找到可采集的 http/https 标签页（请在采集方案中配置目标网页 URL 或打开目标页）' })
          return
        }

        await ensureContentScriptOnTab(tab.id)

        let task: ScrapeTask
        let planExplanation = ''
        const goal = String(cmd.payload?.goal || '提取页面列表结构化数据').trim()

        if (savedTask) {
          task = savedTask
          planExplanation = `使用已保存采集方案「${savedTask.name}」执行`
        } else {
          const sniffResp = (await chrome.tabs.sendMessage(tab.id, { type: 'SENTINEL_SNIFF_PAGE' })) as {
            ok?: boolean
            sniff?: PageSniffResult
          } | undefined
          const sniff = sniffResp?.sniff
          if (!sniff) {
            await sendResult({ ok: false, error: '无法嗅探目标页面结构' })
            return
          }

          const plan = await requestAIPlan(settings, { goal, mode: 'scrape', sniff })
          planExplanation = plan.explanation || ''
          task = createEmptyScrapeTask({
            urlPattern: tab.url.split('#')[0],
            targetUrl: tab.url.split('#')[0],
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
              clickTargetText: plan.detail_enrich.click_target_text || '',
              autoExtractBody: plan.detail_enrich.auto_extract_body !== false,
              maxDetails: plan.detail_enrich.max_details || 20,
              delayMs: plan.detail_enrich.delay_ms || 650,
              ...(plan.detail_enrich.detail_table?.enabled
                ? {
                    detailTable: {
                      enabled: true,
                      tableSelector: plan.detail_enrich.detail_table.table_selector || '',
                      expandRows: plan.detail_enrich.detail_table.expand_rows !== false,
                      columnPrefix: plan.detail_enrich.detail_table.column_prefix || '',
                      maxRows: plan.detail_enrich.detail_table.max_rows || 200,
                      scrollToLoad: true,
                    },
                  }
                : {}),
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
          task.maxPages = plan.max_pages || 5
        }

        const maxPagesReq = Number(cmd.payload?.max_pages)
        const maxItemsReq = Number(cmd.payload?.max_items)
        if (Number.isFinite(maxPagesReq) && maxPagesReq > 0) task.maxPages = Math.min(50, maxPagesReq)
        if (Number.isFinite(maxItemsReq) && maxItemsReq > 0) task.maxItems = Math.min(10000, maxItemsReq)

        const effectiveParams = resolveRuntimeParams(task, runtimeParams)

        await chrome.tabs
          .sendMessage(tab.id, {
            type: 'SENTINEL_PREVIEW_HIGHLIGHT',
            itemSelector: task.itemSelector,
            nextSelector: task.nextPageSelector,
            message: `星序 Agent 正在远程采集：${task.name}`,
          })
          .catch(() => {})

        const result = await runScrapeTask(task, false, { targetTabId: tab.id, runtimeParams: effectiveParams })
        if (!result) {
          const latestProg = await getScrapeProgress().catch(() => null)
          await sendResult({
            ok: false,
            error: latestProg?.message || '远程采集未返回结果',
          })
          return
        }
        if (result.stoppedByUser) {
          // Keep newly opened tab visible/open when paused due to anti-bot verification or auth check
          keepTempTab = true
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

        await sendResult({
          ok: true,
          data: {
            task_id: task.id,
            task_name: task.name,
            params: effectiveParams,
            plan_explanation: planExplanation,
            page_url: result.pageUrl,
            page_title: result.pageTitle,
            pages_scraped: result.pagesScraped,
            stopped_by_user: Boolean(result.stoppedByUser),
            opened_new_tab: createdTempTab,
            row_count: finalRows.length,
            columns: finalCols,
            rows: finalRows.slice(0, 5000),
            cleaned_summary: cleanedSummary || undefined,
            series_ingested: seriesIngested || undefined,
            series_alerts: seriesAlerts.length > 0 ? seriesAlerts : undefined,
          },
        })
      } finally {
        if (createdTempTab && tab?.id !== undefined && !keepTempTab) {
          await chrome.tabs.remove(tab.id).catch(() => {})
        }
      }
      return
    }

    if (cmd.action === 'execute_action') {
      const parsed = parseExecuteActionPayload(cmd.payload)
      if (!parsed.ok) {
        await sendResult({
          ok: false,
          data: { error_code: parsed.error_code },
          error: parsed.error,
        })
        return
      }

      const { payload: actPayload, effectiveInput } = parsed
      const [rules, states] = await Promise.all([getRules(), getRuleStates()])
      const matchedRule = actPayload.rule_id ? rules.find((r) => r.id === actPayload.rule_id) : undefined
      const matchedProfile =
        matchedRule?.drilldownProfiles?.find((p) => p.id === actPayload.subtype_id) ||
        matchedRule?.drilldownProfiles?.[0]
      const authPatterns =
        actPayload.auth_redirect_patterns || matchedRule?.authRedirectPatterns || DEFAULT_AUTH_REDIRECT_PATTERNS
      let detailUrl = (actPayload.detail_url || '').trim()
      const itemTitle = (actPayload.item_title || '').trim()

      const openTabs = await chrome.tabs.query({})
      let freshActionSsoUrl = ''
      if (matchedRule && matchedProfile?.detailUrlResolveSteps?.length) {
        const ruleState = states[matchedRule.id]
        let seedFields: Record<string, string> | undefined
        if (ruleState?.lastItemMeta) {
          for (const [k, m] of Object.entries(ruleState.lastItemMeta)) {
            if ((actPayload.item_id && m.itemId === actPayload.item_id) || (itemTitle && (m.title === itemTitle || k === itemTitle))) {
              seedFields = m.sourceFields
              break
            }
          }
        }
        if (!seedFields) {
          seedFields = await backfillItemSourceFieldsFromXhr(
            matchedRule,
            actPayload.item_id || '',
            itemTitle,
            findMatchingOpenTabs(matchedRule, openTabs)[0],
          )
        }
        if (seedFields) {
          reportProgress('opening_detail', '正在通过接口换取最新详情跳转链接…')
          const resolved = await resolveDetailUrlViaApiSteps(
            matchedRule,
            matchedProfile,
            seedFields,
            findMatchingOpenTabs(matchedRule, openTabs)[0],
          )
          if (resolved.url && isDirectDetailUrl(resolved.url, matchedRule)) {
            freshActionSsoUrl = resolved.url
            detailUrl = resolved.url
          }
        }
      }
      const hasDirectDetailUrl = isRealHttpUrl(detailUrl) && !isPortalListUrl(detailUrl, matchedRule)

      const finishSuccess = async (
        tabId: number,
        windowId: number | undefined,
        execRes: ExecuteActionFrameResult,
        fallbackUrl: string,
      ) => {
        reportProgress('capturing_receipt', '操作已触发，正在确认结果与截取回执…')
        await new Promise((r) => setTimeout(r, 1000))
        const postTab = await chrome.tabs.get(tabId).catch(() => null)
        let screenshotBase64 = ''
        if (postTab?.active) {
          screenshotBase64 = await tryCaptureVisibleScreenshot(postTab.windowId ?? windowId)
        }
        await sendResult({
          ok: true,
          data: {
            detail: execRes.detail || `已完成「${actPayload.action.label || '操作'}」`,
            page_url: postTab?.url || execRes.page_url || fallbackUrl,
            ...(screenshotBase64 ? { screenshot_base64: screenshotBase64 } : {}),
          },
        })
      }

      const finishExecFailure = async (execRes: ExecuteActionFrameResult | undefined, fallbackUrl: string) => {
        await sendResult({
          ok: false,
          data: {
            error_code: execRes?.error_code || 'execution_error',
            ...(execRes?.missing_selector ? { missing_selector: execRes.missing_selector } : {}),
            ...(execRes?.status ? { status: execRes.status } : {}),
            ...(execRes?.response_snippet ? { response_snippet: execRes.response_snippet } : {}),
            page_url: execRes?.page_url || fallbackUrl,
          },
          error: execRes?.error || '页面操作执行失败',
        })
      }

      let needPortalDrilldown = !hasDirectDetailUrl

      // Step 1: Direct detail URL path when detailUrl is genuinely a detail page (not the portal list URL)
      if (hasDirectDetailUrl) {
        reportProgress('opening_detail', '正在打开详情页并等待加载…')
        let targetTabId: number | undefined
        let targetTabWindowId: number | undefined
        let createdTempTab = false
        try {
          const normalizedTarget = detailUrl.replace(/\/+$/, '')
          const existing = openTabs.find((t) => {
            if (t.id === undefined || !t.url) return false
            return t.url === detailUrl || t.url.replace(/\/+$/, '') === normalizedTarget
          })
          if (existing?.id !== undefined) {
            targetTabId = existing.id
            targetTabWindowId = existing.windowId
            if (existing.discarded) {
              await reloadTabAndWait(targetTabId, 14_000).catch(() => {})
              await new Promise((r) => setTimeout(r, 1200))
            }
          } else {
            const created = await createManagedTab({ url: detailUrl, active: false })
            targetTabId = created.id
            targetTabWindowId = created.windowId
            createdTempTab = true
            if (targetTabId !== undefined) {
              await waitForNavigatedTabReady(targetTabId, 18_000, {
                shouldKeepWaiting: (url) =>
                  (matchedRule ? isPortalListUrl(url, matchedRule) : false) || isLikelyIntermediateRedirectUrl(url),
                maxHoldMs: 10_000,
              })
            }
          }

          if (targetTabId === undefined) {
            await sendResult({
              ok: false,
              data: { error_code: 'target_tab_not_found' },
              error: '无法打开目标详情页标签页',
            })
            return
          }

          const run = await runActionOnTab(
            targetTabId,
            detailUrl,
            authPatterns,
            actPayload.action,
            effectiveInput,
            actPayload.item_id,
            itemTitle || undefined,
            detailUrl,
            reportProgress,
            actPayload.form_values,
            actPayload.form_fields,
          )
          if (run.authExpired) {
            if (!freshActionSsoUrl && matchedRule && itemTitle) {
              needPortalDrilldown = true
            } else {
              await sendResult({
                ok: false,
                data: { error_code: 'auth_expired', page_url: run.curUrl },
                error: AUTH_EXPIRED_ERROR,
              })
              return
            }
          } else if (run.execRes?.ok) {
            await finishSuccess(targetTabId, targetTabWindowId, run.execRes, run.curUrl)
            return
          } else if (run.execRes?.error_code === 'selector_not_found' && matchedRule && itemTitle) {
            needPortalDrilldown = true
          } else {
            await finishExecFailure(run.execRes, run.curUrl)
            return
          }
        } finally {
          if (createdTempTab && targetTabId !== undefined) {
            await chrome.tabs.remove(targetTabId).catch(() => {})
          }
        }
      }

      // Step 2: Portal click-by-title-text drilldown (for XHR/OA portals with no static detail URL or portal URL fallback)
      if (needPortalDrilldown && matchedRule && itemTitle) {
        reportProgress('locating_portal', '正在来源列表页定位条目…')
        let drilled: DrilldownActionTabResult | undefined
        try {
          drilled = await drilldownTabFromPortalForAction(
            matchedRule,
            matchedProfile,
            itemTitle,
            openTabs,
            authPatterns,
            reportProgress,
          )
          if (!drilled.ok) {
            await sendResult({
              ok: false,
              data: {
                error_code: drilled.error_code,
                ...(drilled.page_url ? { page_url: drilled.page_url } : {}),
              },
              error: drilled.error,
            })
            return
          }

          const run = await runActionOnTab(
            drilled.targetTabId,
            '',
            authPatterns,
            actPayload.action,
            effectiveInput,
            actPayload.item_id,
            itemTitle,
            detailUrl,
            reportProgress,
            actPayload.form_values,
            actPayload.form_fields,
          )
          if (run.authExpired) {
            await sendResult({
              ok: false,
              data: { error_code: 'auth_expired', page_url: run.curUrl },
              error: AUTH_EXPIRED_ERROR,
            })
            return
          }
          if (!run.execRes?.ok) {
            await finishExecFailure(run.execRes, run.curUrl)
            return
          }
          await finishSuccess(drilled.targetTabId, drilled.targetTabWindowId, run.execRes, run.curUrl)
          return
        } finally {
          if (drilled?.ok) {
            if (drilled.createdTempTab) {
              await chrome.tabs.remove(drilled.targetTabId).catch(() => {})
            } else if (drilled.navigatedBack) {
              await chrome.tabs.goBack(drilled.targetTabId).catch(() => {})
            }
            if (drilled.tempPortalTabId !== undefined && drilled.tempPortalTabId !== drilled.targetTabId) {
              await chrome.tabs.remove(drilled.tempPortalTabId).catch(() => {})
            }
          } else if (drilled?.tempPortalTabId !== undefined) {
            await chrome.tabs.remove(drilled.tempPortalTabId).catch(() => {})
          }
        }
      }

      // Step 3: Fallback when rule or item_title is absent (e.g. direct rule-tab action without item title)
      reportProgress('locating_portal', '正在来源列表页定位条目…')
      let fallbackTabId: number | undefined
      let fallbackWindowId: number | undefined
      let createdFallbackTab = false
      const requestedUrl = detailUrl || matchedRule?.targetUrl || matchedRule?.urlPattern || ''
      try {
        const ruleTab = matchedRule ? findMatchingOpenTabs(matchedRule, openTabs)[0] : undefined
        if (ruleTab?.id !== undefined) {
          fallbackTabId = ruleTab.id
          fallbackWindowId = ruleTab.windowId
          if (ruleTab.discarded) {
            await reloadTabAndWait(fallbackTabId, 14_000).catch(() => {})
            await new Promise((r) => setTimeout(r, 1200))
          }
        } else if (matchedRule?.targetUrl && isRealHttpUrl(matchedRule.targetUrl)) {
          reportProgress('opening_detail', '正在打开详情页并等待加载…')
          const created = await createManagedTab({ url: matchedRule.targetUrl, active: false })
          fallbackTabId = created.id
          fallbackWindowId = created.windowId
          createdFallbackTab = true
          if (fallbackTabId !== undefined) {
            await waitForNavigatedTabReady(fallbackTabId, 16_000)
          }
        }

        if (fallbackTabId === undefined) {
          await sendResult({
            ok: false,
            data: { error_code: 'target_tab_not_found' },
            error: '未找到目标详情页或匹配的已打开规则标签页',
          })
          return
        }

        const run = await runActionOnTab(
          fallbackTabId,
          requestedUrl,
          authPatterns,
          actPayload.action,
          effectiveInput,
          actPayload.item_id,
          itemTitle || undefined,
          detailUrl,
          reportProgress,
          actPayload.form_values,
          actPayload.form_fields,
        )
        if (run.authExpired) {
          await sendResult({
            ok: false,
            data: { error_code: 'auth_expired', page_url: run.curUrl },
            error: AUTH_EXPIRED_ERROR,
          })
          return
        }
        if (!run.execRes?.ok) {
          await finishExecFailure(run.execRes, run.curUrl)
          return
        }
        await finishSuccess(fallbackTabId, fallbackWindowId, run.execRes, run.curUrl)
      } finally {
        if (createdFallbackTab && fallbackTabId !== undefined) {
          await chrome.tabs.remove(fallbackTabId).catch(() => {})
        }
      }
      return
    }

    if (cmd.action === 'refresh_detail') {
      const raw = (cmd.payload || {}) as RefreshDetailPayload
      const ruleId = String(raw.rule_id || '').trim()
      const subtypeId = String(raw.subtype_id || '').trim()
      const itemId = String(raw.item_id || '').trim()
      const itemTitle = String(raw.item_title || '').trim()
      let detailUrl = String(raw.detail_url || '').trim()
      const initialRules = await getRules()
      const preMatchedRule =
        (ruleId ? initialRules.find((r) => r.id === ruleId) : undefined) ||
        (detailUrl ? initialRules.find((r) => r.urlPattern && matchesUrlPattern(detailUrl, r.urlPattern)) : undefined)

      await withPriorityRuleLock(preMatchedRule?.id || ruleId, async () => {
        const [rules, states, settings, openTabs] = await Promise.all([
          getRules(),
          getRuleStates(),
          getSettings(),
          chrome.tabs.query({}),
        ])

        const matchedRule =
          (ruleId ? rules.find((r) => r.id === ruleId) : undefined) ||
          (detailUrl ? rules.find((r) => r.urlPattern && matchesUrlPattern(detailUrl, r.urlPattern)) : undefined)
        const ruleState = matchedRule ? states[matchedRule.id] : undefined

        // Recover persisted direct detailUrl from lastItemMeta if payload lacks a specific non-portal detail URL
        let matchedMetaKey = ''
        if (ruleState?.lastItemMeta) {
          for (const [key, meta] of Object.entries(ruleState.lastItemMeta)) {
            if ((itemId && meta.itemId === itemId) || (itemTitle && (meta.title === itemTitle || key === itemTitle))) {
              matchedMetaKey = key
              if (
                (!isRealHttpUrl(detailUrl) || (matchedRule && isPortalListUrl(detailUrl, matchedRule))) &&
                meta.detailUrl &&
                isDirectDetailUrl(meta.detailUrl, matchedRule)
              ) {
                detailUrl = meta.detailUrl
              }
              break
            }
          }
        }
        if (matchedRule && isPortalListUrl(detailUrl, matchedRule)) {
          detailUrl = ''
        }

        // Fast-path: if the rule tracks a list/xhr queue and a recent healthy snapshot confirms
        // this item is no longer present, tell Astrorder immediately so it auto-reconciles the card.
        const isListRule = matchedRule?.captureMode === 'list' || matchedRule?.captureMode === 'xhr'
        const stateAgeMs = ruleState?.lastCheckedAt ? Date.now() - ruleState.lastCheckedAt : Number.POSITIVE_INFINITY
        const stateHealthy =
          Boolean(ruleState) &&
          stateAgeMs < 15 * 60_000 &&
          ruleState?.emptySinceAt === undefined &&
          ruleState?.lastStatus !== 'auth_expired' &&
          ruleState?.lastStatus !== 'error' &&
          ruleState?.lastStatus !== 'skipped'
        if (isListRule && stateHealthy && !matchedMetaKey && (itemId || itemTitle)) {
          const titleLower = itemTitle.toLowerCase()
          const stillInLastItems = (ruleState?.lastItems || []).some((rawItem) => {
            const norm = (rawItem || '').trim().toLowerCase()
            return Boolean(norm && titleLower && (norm.includes(titleLower) || titleLower.includes(norm)))
          })
          if (!stillInLastItems) {
            await sendResult({
              ok: false,
              data: { error_code: 'item_not_found' },
              error: '源站列表中已不存在该条目，已自动销项',
            })
            return
          }
        }

        const explicitProfile =
          subtypeId && matchedRule?.drilldownProfiles
            ? matchedRule.drilldownProfiles.find((p) => p.id === subtypeId)
            : undefined
        const matchedFromTitle =
          !explicitProfile && matchedRule?.drilldownProfiles?.length
            ? matchDrilldownProfile(matchedRule.drilldownProfiles, {
                itemText: itemTitle || matchedMetaKey,
                title: itemTitle,
                detailUrl,
                pageUrl: matchedRule.targetUrl || matchedRule.urlPattern || detailUrl,
              })?.profile
            : undefined
        const effectiveProfile: WatchDrilldownProfile =
          explicitProfile ||
          matchedFromTitle ||
          matchedRule?.drilldownProfiles?.[0] ||
          createEmptyDrilldownProfile({
            name: '实时详情刷新',
            detailMode: isRealHttpUrl(detailUrl) ? 'tab' : 'click_row',
            autoExtractBody: true,
          })

        const effectiveRule: WatchRule =
          matchedRule ||
          createEmptyRule({
            id: ruleId || 'adhoc_refresh',
            name: '实时详情刷新',
            urlPattern: detailUrl,
            targetUrl: detailUrl,
            selector: 'body',
            detectAuthExpiry: true,
            authRedirectPatterns: String(raw.auth_redirect_patterns || DEFAULT_AUTH_REDIRECT_PATTERNS),
            drilldownProfiles: [effectiveProfile],
          })

        reportProgress('opening_detail', '正在重新抓取最新详情页字段…')
        let senderTab: chrome.tabs.Tab | undefined = matchedRule
          ? findMatchingOpenTabs(matchedRule, openTabs)[0]
          : undefined
        let itemSourceFields: Record<string, string> | undefined =
          matchedMetaKey ? ruleState?.lastItemMeta?.[matchedMetaKey]?.sourceFields : undefined
        if (
          matchedRule &&
          effectiveProfile.detailUrlResolveSteps?.length &&
          !itemSourceFields
        ) {
          itemSourceFields = await backfillItemSourceFieldsFromXhr(
            matchedRule,
            itemId,
            itemTitle || matchedMetaKey,
            senderTab,
          )
        }
        const canResolveViaApi = Boolean(
          effectiveProfile.detailUrlResolveSteps?.length && itemSourceFields && effectiveProfile.detailMode !== 'click_row',
        )
        let tempPortalTabId: number | undefined
        const needsPortalTab =
          !canResolveViaApi &&
          (effectiveProfile.detailMode === 'click_row' || !isDirectDetailUrl(detailUrl, matchedRule))
        const refreshBatchState: PortalDrilldownBatchState = { refreshedTabIds: new Set<number>() }
        if (needsPortalTab && matchedRule && !senderTab && matchedRule.targetUrl && isRealHttpUrl(matchedRule.targetUrl)) {
          reportProgress('locating_portal', '正在后台打开来源列表页定位条目…')
          const created = await createManagedTab({ url: matchedRule.targetUrl, active: false })
          tempPortalTabId = created.id
          if (tempPortalTabId !== undefined) {
            refreshBatchState.tempPortalTabId = tempPortalTabId
            senderTab = (await waitForNavigatedTabReady(tempPortalTabId, 14_000)) || created
            await new Promise((r) => setTimeout(r, 1500))
          }
        }

        try {
          const syntheticRecord: CapturedItemRecord | undefined =
            itemTitle || matchedMetaKey || itemSourceFields
              ? {
                  text: matchedMetaKey || itemTitle,
                  title: itemTitle || matchedMetaKey,
                  ...(isDirectDetailUrl(detailUrl, matchedRule) ? { detailUrl } : {}),
                  fields: itemSourceFields || {},
                }
              : undefined

          const drilled = await extractSingleProfileDetail(
            effectiveRule,
            effectiveProfile,
            detailUrl,
            syntheticRecord,
            senderTab,
            itemTitle || matchedMetaKey,
            refreshBatchState,
          )

          const combinedRedacts = [...(settings.globalRedactPatterns || []), ...(effectiveRule.redactPatterns || [])]
          const cleanFields: Record<string, string> = {}
          for (const [k, v] of Object.entries(drilled.detailFields || {})) {
            const val = applyRedaction(v, combinedRedacts)
            if (val) cleanFields[k] = val
          }
          const cleanBody = applyRedaction(drilled.detailBody || '', combinedRedacts)
          const drilledFormFields = sanitizeFormFields(drilled.formFields)
          const finalDetailUrl = isDirectDetailUrl(drilled.detailUrl, matchedRule)
            ? drilled.detailUrl
            : isDirectDetailUrl(detailUrl, matchedRule)
              ? detailUrl
              : ''
          const hasData = Object.keys(cleanFields).length > 0 || cleanBody.length > 0 || drilledFormFields.length > 0

          if (!hasData && drilled.diagnostic) {
            const isAuthErr = /登录|auth|sso/i.test(drilled.diagnostic)
            await sendResult({
              ok: false,
              data: {
                error_code: isAuthErr ? 'auth_expired' : 'detail_extract_failed',
                detail_url: finalDetailUrl,
              },
              error: drilled.diagnostic,
            })
            return
          }

          const refreshedAt = new Date().toISOString()
          if (matchedRule && matchedMetaKey && ruleState?.lastItemMeta?.[matchedMetaKey]) {
            const nextHash = computeDetailContentHash(cleanFields, cleanBody, drilledFormFields)
            const fieldKeys = extractPopulatedFieldKeys(cleanFields)
            const intervalMs = clampRefreshIntervalMin(effectiveProfile.refreshIntervalMin) * 60_000
            const nowMs = Date.now()
            const prevMeta = ruleState.lastItemMeta[matchedMetaKey]
            const safePrevDetailUrl = isDirectDetailUrl(prevMeta.detailUrl, matchedRule) ? prevMeta.detailUrl : undefined
            const updatedMeta: Record<string, RuleItemMeta> = {
              ...ruleState.lastItemMeta,
              [matchedMetaKey]: {
                ...prevMeta,
                detailUrl: isDirectDetailUrl(finalDetailUrl, matchedRule) ? finalDetailUrl : safePrevDetailUrl,
                ...(itemSourceFields ? { sourceFields: itemSourceFields } : {}),
                ...(nextHash ? { detailHash: nextHash } : {}),
                ...(hasData
                  ? {
                      detailFieldCount: fieldKeys.length,
                      detailFieldKeys: fieldKeys,
                      detailBodyLen: cleanBody.length,
                      detailRefreshedAt: nowMs,
                      detailRetryAfter: nowMs + intervalMs,
                      detailDiagnostic: undefined,
                    }
                  : {
                      detailRetryAfter: nowMs + computeDetailRetryDelayMs(effectiveProfile.refreshIntervalMin, true),
                    }),
              },
            }
            await patchRuleState(matchedRule.id, { lastItemMeta: updatedMeta }).catch(() => {})
          }

          await sendResult({
            ok: true,
            data: {
              detail_url: finalDetailUrl,
              detail_fields: cleanFields,
              ...(drilledFormFields.length > 0 ? { form_fields: drilledFormFields } : {}),
              detail_body: cleanBody,
              ...(drilled.screenshotBase64 ? { screenshot_base64: drilled.screenshotBase64 } : {}),
              subtype_id: effectiveProfile.id,
              subtype_name: effectiveProfile.name,
              refreshed_at: refreshedAt,
            },
          })
        } finally {
          if (tempPortalTabId !== undefined) {
            await chrome.tabs.remove(tempPortalTabId).catch(() => {})
          }
        }
      })
      return
    }

    await sendResult({ ok: false, error: `未知远程指令: ${cmd.action}` })
  } catch (err) {
    await sendResult({
      ok: false,
      error: err instanceof Error ? err.message : String(err),
    }).catch(() => {})
  }
}

async function ensureHttpPollFallback(): Promise<void> {
  if (remotePollRunning || wsBridge.isConnected() || wsBridge.isAuthPaused()) return
  remotePollRunning = true
  try {
    let consecutiveErrors = 0
    let consecutiveFastEmpties = 0
    // Fallback HTTP long-poll ONLY used when persistent WebSocket fails to upgrade 3x in a row
    // (e.g. restrictive corporate proxy stripping WS); stops immediately once WS reconnects.
    for (let round = 0; round < 10; round++) {
      if (wsBridge.isConnected() || wsBridge.isAuthPaused()) {
        break
      }
      const settings = await getSettings()
      if (!settings.serverUrl?.trim() || !settings.pairingToken?.trim()) {
        break
      }
      try {
        const tabs = await collectOpenTabSummaries()
        const startedAt = Date.now()
        const res = await pollRemoteCommands(settings, tabs, 14)
        const elapsedMs = Date.now() - startedAt
        consecutiveErrors = 0
        if (res.commands && res.commands.length > 0) {
          consecutiveFastEmpties = 0
          for (const cmd of res.commands) {
            if (cmd.expires_at) {
              const expMs = Date.parse(cmd.expires_at)
              if (Number.isFinite(expMs) && Date.now() > expMs) {
                continue
              }
            }
            void executeRemoteCommand(settings, cmd)
          }
        } else if (elapsedMs < 1_000) {
          // Guard against proxy/server short-circuiting long-poll: back off so 10 rounds never burn in <100ms.
          consecutiveFastEmpties += 1
          await new Promise((r) => setTimeout(r, Math.min(5_000, 1_000 * consecutiveFastEmpties)))
        } else {
          consecutiveFastEmpties = 0
        }
      } catch {
        consecutiveErrors += 1
        if (consecutiveErrors >= 4) {
          break
        }
        await new Promise((r) => setTimeout(r, Math.min(8_000, 1200 * consecutiveErrors)))
      }
    }
  } finally {
    remotePollRunning = false
  }
}

// Keep newly loaded watched tabs exempt from Chrome/Edge Memory Saver discarding,
// and notify content scripts on SPA URL transitions (`history.pushState`/`replaceState`/hash).
chrome.tabs.onUpdated.addListener((tabId, changeInfo, tab) => {
  if (changeInfo.url && /^https?:\/\//i.test(changeInfo.url)) {
    void chrome.tabs
      .sendMessage(tabId, {
        type: 'SENTINEL_URL_CHANGED',
        url: changeInfo.url,
      })
      .catch(() => {})
    if (tab.autoDiscardable !== false) {
      void (async () => {
        const rules = await getRules()
        if (rules.some((r) => r.enabled && findMatchingOpenTabs(r, [tab]).length > 0)) {
          await chrome.tabs.update(tabId, { autoDiscardable: false }).catch(() => {})
        }
      })()
    }
  }
  if (changeInfo.status !== 'complete' || !tab.url || !/^https?:\/\//i.test(tab.url)) return
  void wsBridge.ensureConnected()
  if (tab.autoDiscardable === false) return
  void (async () => {
    const rules = await getRules()
    if (rules.some((r) => r.enabled && findMatchingOpenTabs(r, [tab]).length > 0)) {
      await chrome.tabs.update(tabId, { autoDiscardable: false }).catch(() => {})
    }
  })()
})

// Kick patrol alarm, keepalive bridge alarm, rule catalog sync & persistent WS bridge whenever SW starts up
void ensurePatrolAlarm()
void ensureRemoteBridgeAlarm()
void wsBridge.ensureConnected({ force: true })
void syncCatalogToAstrorder()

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

  if (message.type === 'SENTINEL_TEST_DRILLDOWN') {
    void (async () => {
      try {
        const rule = message.rule as WatchRule | undefined
        const profileId = String(message.profileId || '').trim()
        if (!rule) {
          sendResponse({ ok: false, error: '缺少规则配置' })
          return
        }
        const profile = (rule.drilldownProfiles || []).find((p) => p.id === profileId)
        if (!profile) {
          sendResponse({ ok: false, error: '未找到对应的详情分型配置' })
          return
        }

        const [openTabs, states] = await Promise.all([chrome.tabs.query({}), getRuleStates()])
        const portalTab = findMatchingOpenTabs(rule, openTabs)[0]
        const ruleState = states[rule.id]
        const basePageUrl = portalTab?.url || rule.targetUrl || rule.urlPattern || ''

        let candidateRecords: CapturedItemRecord[] = []
        let candidateItems: string[] = []

        // 1. Prefer live extraction from the open portal tab (so unsaved rules & fresh XHR records work!)
        if (rule.captureMode === 'xhr') {
          let blueprint: RecordedXhrRequest | null = ruleState?.lastXhrRequest || null
          if (portalTab?.id !== undefined) {
            try {
              const xhrResp = await sendTabMessageSafe<{ ok?: boolean; request?: RecordedXhrRequest | null }>(
                portalTab.id,
                {
                  type: 'SENTINEL_GET_MATCHING_XHR',
                  ruleId: rule.id,
                  xhrUrlPattern: rule.xhrUrlPattern,
                  xhrMethod: rule.xhrMethod,
                },
                { timeoutMs: 5000, retryInject: true },
              )
              if (xhrResp?.ok && xhrResp.request && (!blueprint || xhrResp.request.capturedAt >= blueprint.capturedAt)) {
                blueprint = xhrResp.request
              }
            } catch {
              // ignore
            }
          }
          if (blueprint) {
            let bodyText = ''
            if (portalTab?.id !== undefined) {
              try {
                const rep = await sendTabMessageSafe<{ ok?: boolean; status?: number; text?: string }>(
                  portalTab.id,
                  {
                    type: 'SENTINEL_API_REPLAY_FETCH',
                    url: blueprint.url,
                    method: blueprint.method || 'GET',
                    headers: blueprint.headers || {},
                    body: blueprint.method && blueprint.method !== 'GET' ? blueprint.body : undefined,
                  },
                  { timeoutMs: 10_000, retryInject: true },
                )
                if (rep?.ok && rep.text) bodyText = rep.text
              } catch {
                // fallback to SW fetch
              }
            }
            if (!bodyText) {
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
                const resp = await fetchWithTimeout(blueprint.url, init, 10_000)
                if (resp.ok) bodyText = await resp.text()
              } catch {
                // ignore
              }
            }
            if (bodyText && !looksLikeHtmlPayload(bodyText)) {
              try {
                const parsedJson: unknown = JSON.parse(bodyText)
                const extracted = extractJsonPath(parsedJson, rule.xhrJsonPath)
                const normalized = normalizeXhrValue(extracted, rule.xhrItemField)
                candidateItems = normalized.items
                candidateRecords = extractXhrItemRecords(extracted, rule.xhrItemField, basePageUrl)
              } catch {
                // ignore JSON parse issues
              }
            }
          }
        } else if (portalTab?.id !== undefined) {
          try {
            const snapResp = await sendTabMessageSafe<{ ok?: boolean; snapshot?: CapturedSnapshot }>(
              portalTab.id,
              { type: 'SENTINEL_EXTRACT_RULE', rule },
              { timeoutMs: 6000, retryInject: true },
            )
            if (snapResp?.ok && snapResp.snapshot) {
              candidateItems = snapResp.snapshot.items || []
              candidateRecords = snapResp.snapshot.itemRecords || []
            }
          } catch {
            // ignore
          }
        }

        // 2. Fallback to persisted rule state items/meta
        if (candidateItems.length === 0 && ruleState?.lastItems && ruleState.lastItems.length > 0) {
          candidateItems = ruleState.lastItems
        }

        // Pick first item matching this profile, else first available item
        let chosenRecord: CapturedItemRecord | undefined
        let chosenItemText = ''
        let chosenMeta: RuleItemMeta | undefined

        if (candidateRecords.length > 0) {
          const matchedRec = candidateRecords.find((rec) =>
            Boolean(
              matchDrilldownProfile([profile], {
                itemText: rec.text,
                title: rec.title,
                detailUrl: rec.detailUrl,
                fields: rec.fields,
                pageUrl: basePageUrl,
              }),
            ),
          )
          chosenRecord = matchedRec || candidateRecords[0]
          chosenItemText = chosenRecord.text
          chosenMeta = ruleState?.lastItemMeta?.[chosenItemText]
        } else if (candidateItems.length > 0) {
          chosenItemText = candidateItems[0]
          chosenMeta = ruleState?.lastItemMeta?.[chosenItemText]
        }

        const itemTitle = (chosenRecord?.title || chosenMeta?.title || chosenItemText).trim()
        const resolvedDirectUrl = resolveItemDetailUrl(
          { detailUrl: chosenRecord?.detailUrl || chosenMeta?.detailUrl, fields: chosenRecord?.fields || {} },
          profile.linkField,
          basePageUrl,
        )
        const resolvedUrl =
          resolvedDirectUrl ||
          interpolateDetailUrlTemplate(profile.detailUrlTemplate, {
            itemText: chosenItemText,
            title: itemTitle,
            fields: chosenRecord?.fields,
            pageUrl: basePageUrl,
          })

        if (!itemTitle && !resolvedUrl) {
          sendResponse({
            ok: false,
            error: '未获取到可测试的列表条目，请先打开目标列表页（必要时刷新页面或点击一次“立即检测”）后再试',
          })
          return
        }

        const drilled = await extractSingleProfileDetail(
          rule,
          profile,
          resolvedUrl,
          chosenRecord,
          portalTab,
          chosenItemText,
        )
        const finalUrl = drilled.detailUrl || resolvedUrl
        const drilledFormFields = sanitizeFormFields(drilled.formFields)
        const extractedFieldCount = Object.keys(drilled.detailFields || {}).length
        const hasExtracted =
          extractedFieldCount > 0 || Boolean((drilled.detailBody || '').trim()) || drilledFormFields.length > 0
        const ok = hasExtracted || (isRealHttpUrl(finalUrl) && !drilled.diagnostic)

        sendResponse({
          ok,
          itemTitle,
          detailUrl: finalUrl,
          detailFields: drilled.detailFields || {},
          formFields: drilledFormFields,
          detailBody: drilled.detailBody || '',
          error:
            drilled.diagnostic ||
            (!ok
              ? '已触发下钻，但未提取到详情字段或正文（请核对详情页字段选择器、URL 模板、跳转解析步骤或确保来源列表页保持打开）'
              : undefined),
        })
      } catch (err) {
        sendResponse({
          ok: false,
          error: err instanceof Error ? err.message : String(err),
        })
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

  if (message.type === 'SENTINEL_RUN_PRE_STEPS_ON_TAB') {
    const targetTabId = Number(message.tabId)
    const steps = Array.isArray(message.steps) ? (message.steps as ScrapeActionStep[]) : []
    const params =
      message.params && typeof message.params === 'object'
        ? (message.params as Record<string, string>)
        : {}
    if (!Number.isInteger(targetTabId) || targetTabId <= 0) {
      sendResponse({ ok: false, executedCount: 0, logs: [], reloadedCount: 0, error: '无效的标签页 ID' })
      return false
    }
    void (async () => {
      try {
        const res = await runPreStepsOnTab(targetTabId, steps, params)
        sendResponse(res)
      } catch (err) {
        sendResponse({
          ok: false,
          executedCount: 0,
          logs: [],
          reloadedCount: 0,
          error: err instanceof Error ? err.message : String(err),
        })
      }
    })()
    return true
  }

  if (message.type === 'SENTINEL_START_SCRAPE') {
    const task = message.task as ScrapeTask | undefined
    const autoDeliver = Boolean(message.autoDeliver)
    const runtimeParams =
      message.runtimeParams && typeof message.runtimeParams === 'object'
        ? (message.runtimeParams as Record<string, string>)
        : undefined
    if (!task) {
      sendResponse({ ok: false, error: '采集任务配置缺失' })
      return false
    }
    void runScrapeTask(task, autoDeliver, { runtimeParams })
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

  if (message.type === 'SENTINEL_AUTO_CLICKED') {
    const p = (message.payload || {}) as {
      ruleId?: string
      ruleName?: string
      pageUrl?: string
      pageTitle?: string
      matchedText?: string
      selectorUsed?: string
    }
    if (!p.ruleId) {
      sendResponse({ ok: false })
      return false
    }
    void (async () => {
      try {
        await recordAutoClickHit(p.ruleId!, {
          pageUrl: p.pageUrl || '',
          matchedText: p.matchedText || '',
        })
        await appendLog({
          id: `aclog_${Date.now().toString(36)}_${Math.random().toString(36).slice(2, 6)}`,
          ruleId: p.ruleId!,
          ruleName: p.ruleName || '弹框自动点击',
          source: 'auto_click',
          pageUrl: p.pageUrl || '',
          pageTitle: p.pageTitle || '',
          summary: `自动点击弹框目标「${(p.matchedText || p.selectorUsed || '按钮').slice(0, 32)}」`,
          timestamp: new Date().toISOString(),
          results: [{ channel: 'auto_click', ok: true, detail: p.selectorUsed || '已点击' }],
        })
        sendResponse({ ok: true })
      } catch {
        sendResponse({ ok: false })
      }
    })()
    return true
  }

  if (message.type === 'SENTINEL_PING_REMOTE_BRIDGE') {
    void ensurePatrolAlarm()
    void wsBridge.ensureConnected({ force: true })
    void syncCatalogToAstrorder()
    scheduleConfigSync('auto', 0)
    sendResponse({ ok: true })
    return false
  }

  if (message.type === 'SENTINEL_SYNC_CONFIG') {
    const mode: ConfigSyncMode =
      message.mode === 'pull' || message.mode === 'push' ? message.mode : 'auto'
    void (async () => {
      try {
        const outcome = await runConfigSync(mode)
        sendResponse({ ok: true, outcome })
      } catch (err) {
        sendResponse({
          ok: false,
          error: err instanceof Error ? err.message : String(err),
        })
      }
    })()
    return true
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
