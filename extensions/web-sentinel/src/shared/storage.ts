import {
  loadCheckpointIDB,
  loadScrapeResultIDB,
  saveCheckpointIDB,
  saveScrapeResultIDB,
} from './idb'
import type {
  AstrorderTargets,
  AutoClickRule,
  AutoClickRuleState,
  ConfigSyncMeta,
  EventLogEntry,
  ExtensionSettings,
  PatrolHealth,
  RuleState,
  ScrapeCheckpoint,
  ScrapeProgress,
  ScrapeResult,
  ScrapeTask,
  SyncedConfigSnapshot,
  WatchRule,
} from './types'

const KEY_SETTINGS = 'ws_settings_v1'
const KEY_RULES = 'ws_rules_v1'
const KEY_STATES = 'ws_rule_states_v1'
const KEY_PATROL_HEALTH = 'ws_patrol_health_v1'
const KEY_LOGS = 'ws_event_logs_v1'
const KEY_TARGETS = 'ws_cached_targets_v1'
const KEY_UNREAD = 'ws_unread_badge_v1'
const KEY_SCRAPE_TASKS = 'ws_scrape_tasks_v1'
const KEY_SCRAPE_PROGRESS = 'ws_scrape_progress_v1'
const KEY_SCRAPE_LAST_RESULT = 'ws_scrape_last_result_v1'
const KEY_SCRAPE_CHECKPOINT_META = 'ws_scrape_checkpoint_meta_v1'
const KEY_SCRAPE_CANCEL = 'ws_scrape_cancel_v1'
const KEY_AUTO_CLICK_RULES = 'ws_auto_click_rules_v1'
const KEY_AUTO_CLICK_STATES = 'ws_auto_click_states_v1'
const KEY_CONFIG_SYNC_META = 'ws_config_sync_meta_v1'
const MAX_LOGS = 150

export const DEFAULT_SETTINGS: ExtensionSettings = {
  serverUrl: 'http://127.0.0.1:30001',
  pairingToken: '',
  quietHoursEnabled: false,
  quietStart: '22:00',
  quietEnd: '08:30',
  workdaysOnly: false,
  globalRedactPatterns: [
    '(?:password|passwd|secret|token|authorization)\\s*[:=]\\s*\\S+',
  ],
  defaultClipSessionKey: '',
  defaultClipAgentId: '',
  defaultClipBot: '',
  defaultClipIMChannel: '',
}

export async function getSettings(): Promise<ExtensionSettings> {
  const res = await chrome.storage.local.get(KEY_SETTINGS)
  return { ...DEFAULT_SETTINGS, ...(res[KEY_SETTINGS] || {}) }
}

export async function saveSettings(next: ExtensionSettings): Promise<void> {
  await chrome.storage.local.set({ [KEY_SETTINGS]: next })
}

export async function getRules(): Promise<WatchRule[]> {
  const res = await chrome.storage.local.get(KEY_RULES)
  return Array.isArray(res[KEY_RULES]) ? (res[KEY_RULES] as WatchRule[]) : []
}

export async function saveRules(rules: WatchRule[]): Promise<void> {
  await chrome.storage.local.set({ [KEY_RULES]: rules })
}

export async function upsertRule(rule: WatchRule): Promise<WatchRule[]> {
  const list = await getRules()
  const idx = list.findIndex((r) => r.id === rule.id)
  const stamped: WatchRule = { ...rule, updatedAt: new Date().toISOString() }
  if (idx >= 0) {
    list[idx] = stamped
  } else {
    list.unshift(stamped)
  }
  await saveRules(list)
  return list
}

export async function deleteRule(ruleId: string): Promise<WatchRule[]> {
  const list = (await getRules()).filter((r) => r.id !== ruleId)
  await saveRules(list)
  const states = await getRuleStates()
  if (states[ruleId]) {
    delete states[ruleId]
    await chrome.storage.local.set({ [KEY_STATES]: states })
  }
  return list
}

let stateWriteQueue: Promise<void> = Promise.resolve()

export async function getRuleStates(): Promise<Record<string, RuleState>> {
  const res = await chrome.storage.local.get(KEY_STATES)
  return (res[KEY_STATES] as Record<string, RuleState>) || {}
}

export async function updateRuleState(ruleId: string, state: RuleState): Promise<void> {
  const task = stateWriteQueue.then(async () => {
    const states = await getRuleStates()
    states[ruleId] = state
    await chrome.storage.local.set({ [KEY_STATES]: states })
  })
  stateWriteQueue = task.catch(() => {})
  return task
}

export async function patchRuleState(
  ruleId: string,
  patch: Partial<RuleState>,
): Promise<RuleState> {
  let merged: RuleState = { triggerCount: 0, ...patch }
  const task = stateWriteQueue.then(async () => {
    const states = await getRuleStates()
    merged = {
      ...(states[ruleId] || { triggerCount: 0 }),
      ...patch,
    }
    states[ruleId] = merged
    await chrome.storage.local.set({ [KEY_STATES]: states })
  })
  stateWriteQueue = task.catch(() => {})
  await task
  return merged
}

let patrolHealthWriteQueue: Promise<void> = Promise.resolve()

export async function getPatrolHealth(): Promise<PatrolHealth> {
  const res = await chrome.storage.local.get(KEY_PATROL_HEALTH)
  return (res[KEY_PATROL_HEALTH] as PatrolHealth) || {}
}

export async function patchPatrolHealth(patch: Partial<PatrolHealth>): Promise<PatrolHealth> {
  let next: PatrolHealth = {}
  const task = patrolHealthWriteQueue.then(async () => {
    const prev = await getPatrolHealth()
    next = { ...prev, ...patch }
    for (const key of Object.keys(next) as Array<keyof PatrolHealth>) {
      if (next[key] === undefined) {
        delete next[key]
      }
    }
    await chrome.storage.local.set({ [KEY_PATROL_HEALTH]: next })
  })
  patrolHealthWriteQueue = task.catch(() => {})
  await task
  return next
}

export async function getLogs(): Promise<EventLogEntry[]> {
  const res = await chrome.storage.local.get(KEY_LOGS)
  return Array.isArray(res[KEY_LOGS]) ? (res[KEY_LOGS] as EventLogEntry[]) : []
}

export async function appendLog(entry: EventLogEntry): Promise<void> {
  const list = await getLogs()
  list.unshift(entry)
  if (list.length > MAX_LOGS) list.length = MAX_LOGS
  await chrome.storage.local.set({ [KEY_LOGS]: list })
}

export async function clearLogs(): Promise<void> {
  await chrome.storage.local.set({ [KEY_LOGS]: [] })
}

export async function getCachedTargets(): Promise<AstrorderTargets | null> {
  const res = await chrome.storage.local.get(KEY_TARGETS)
  return (res[KEY_TARGETS] as AstrorderTargets) || null
}

export async function saveCachedTargets(targets: AstrorderTargets): Promise<void> {
  await chrome.storage.local.set({ [KEY_TARGETS]: targets })
}

export async function getUnreadBadge(): Promise<number> {
  const res = await chrome.storage.local.get(KEY_UNREAD)
  return typeof res[KEY_UNREAD] === 'number' ? res[KEY_UNREAD] : 0
}

export async function setUnreadBadge(count: number): Promise<void> {
  const safe = Math.max(0, Math.floor(count))
  await chrome.storage.local.set({ [KEY_UNREAD]: safe })
  try {
    await chrome.action.setBadgeText({ text: safe > 0 ? (safe > 99 ? '99+' : String(safe)) : '' })
    await chrome.action.setBadgeBackgroundColor({ color: '#E86228' })
  } catch {
    // Ignore badge API errors when action unavailable
  }
}

// ============================================================================
// Multi-Page Scraper Storage
// ============================================================================

export async function getScrapeTasks(): Promise<ScrapeTask[]> {
  const res = await chrome.storage.local.get(KEY_SCRAPE_TASKS)
  return Array.isArray(res[KEY_SCRAPE_TASKS]) ? (res[KEY_SCRAPE_TASKS] as ScrapeTask[]) : []
}

export async function saveScrapeTasks(tasks: ScrapeTask[]): Promise<void> {
  await chrome.storage.local.set({ [KEY_SCRAPE_TASKS]: tasks })
}

export async function upsertScrapeTask(task: ScrapeTask): Promise<ScrapeTask[]> {
  const list = await getScrapeTasks()
  const idx = list.findIndex((t) => t.id === task.id)
  const stamped: ScrapeTask = { ...task, updatedAt: new Date().toISOString() }
  if (idx >= 0) {
    list[idx] = stamped
  } else {
    list.unshift(stamped)
  }
  await saveScrapeTasks(list)
  return list
}

export async function deleteScrapeTask(taskId: string): Promise<ScrapeTask[]> {
  const list = (await getScrapeTasks()).filter((t) => t.id !== taskId)
  await saveScrapeTasks(list)
  return list
}

export async function getScrapeProgress(): Promise<ScrapeProgress | null> {
  const res = await chrome.storage.local.get(KEY_SCRAPE_PROGRESS)
  return (res[KEY_SCRAPE_PROGRESS] as ScrapeProgress) || null
}

export async function setScrapeProgress(progress: ScrapeProgress | null): Promise<void> {
  if (progress === null) {
    await chrome.storage.local.remove(KEY_SCRAPE_PROGRESS)
  } else {
    await chrome.storage.local.set({ [KEY_SCRAPE_PROGRESS]: progress })
  }
}

export async function getLastScrapeResult(): Promise<ScrapeResult | null> {
  const fromIDB = await loadScrapeResultIDB()
  if (fromIDB) return fromIDB
  const res = await chrome.storage.local.get(KEY_SCRAPE_LAST_RESULT)
  const raw = res[KEY_SCRAPE_LAST_RESULT] as (ScrapeResult & { __idb?: boolean }) | undefined
  if (!raw || raw.__idb) return null
  return raw
}

export async function setLastScrapeResult(result: ScrapeResult | null): Promise<void> {
  await saveScrapeResultIDB(result)
  if (result === null) {
    await chrome.storage.local.remove(KEY_SCRAPE_LAST_RESULT)
  } else {
    // Store lightweight metadata marker in chrome.storage.local so storage.onChanged
    // notifies the Side Panel immediately without hitting the 10MB storage.local cap.
    const marker = {
      __idb: true,
      id: result.id,
      rowCount: result.rows.length,
      updatedAt: Date.now(),
    }
    await chrome.storage.local.set({ [KEY_SCRAPE_LAST_RESULT]: marker })
  }
}

export async function getScrapeCheckpoint(): Promise<ScrapeCheckpoint | null> {
  return loadCheckpointIDB()
}

export async function setScrapeCheckpoint(checkpoint: ScrapeCheckpoint | null): Promise<void> {
  await saveCheckpointIDB(checkpoint)
  if (!checkpoint) {
    await chrome.storage.local.remove(KEY_SCRAPE_CHECKPOINT_META)
  } else {
    await chrome.storage.local.set({
      [KEY_SCRAPE_CHECKPOINT_META]: {
        taskId: checkpoint.taskId,
        taskName: checkpoint.taskName,
        currentPage: checkpoint.currentPage,
        rowCount: checkpoint.rows.length,
        updatedAt: checkpoint.updatedAt,
      },
    })
  }
}

export async function isScrapeCancelled(): Promise<boolean> {
  const res = await chrome.storage.local.get(KEY_SCRAPE_CANCEL)
  return Boolean(res[KEY_SCRAPE_CANCEL])
}

export async function setScrapeCancelled(flag: boolean): Promise<void> {
  await chrome.storage.local.set({ [KEY_SCRAPE_CANCEL]: flag })
}

// ============================================================================
// Popup Auto-Click Rules Storage
// ============================================================================

export async function getAutoClickRules(): Promise<AutoClickRule[]> {
  const res = await chrome.storage.local.get(KEY_AUTO_CLICK_RULES)
  return Array.isArray(res[KEY_AUTO_CLICK_RULES]) ? (res[KEY_AUTO_CLICK_RULES] as AutoClickRule[]) : []
}

export async function saveAutoClickRules(rules: AutoClickRule[]): Promise<void> {
  await chrome.storage.local.set({ [KEY_AUTO_CLICK_RULES]: rules })
}

export async function upsertAutoClickRule(rule: AutoClickRule): Promise<AutoClickRule[]> {
  const list = await getAutoClickRules()
  const idx = list.findIndex((r) => r.id === rule.id)
  const stamped: AutoClickRule = { ...rule, updatedAt: new Date().toISOString() }
  if (idx >= 0) {
    list[idx] = stamped
  } else {
    list.unshift(stamped)
  }
  await saveAutoClickRules(list)
  return list
}

export async function deleteAutoClickRule(ruleId: string): Promise<AutoClickRule[]> {
  const list = (await getAutoClickRules()).filter((r) => r.id !== ruleId)
  await saveAutoClickRules(list)
  const states = await getAutoClickStates()
  if (states[ruleId]) {
    delete states[ruleId]
    await chrome.storage.local.set({ [KEY_AUTO_CLICK_STATES]: states })
  }
  return list
}

let autoClickStateQueue: Promise<void> = Promise.resolve()

export async function getAutoClickStates(): Promise<Record<string, AutoClickRuleState>> {
  const res = await chrome.storage.local.get(KEY_AUTO_CLICK_STATES)
  return (res[KEY_AUTO_CLICK_STATES] as Record<string, AutoClickRuleState>) || {}
}

export async function recordAutoClickHit(
  ruleId: string,
  info: { pageUrl?: string; matchedText?: string },
): Promise<AutoClickRuleState> {
  let next: AutoClickRuleState = { clickCount: 1 }
  const task = autoClickStateQueue.then(async () => {
    const states = await getAutoClickStates()
    const prev = states[ruleId] || { clickCount: 0 }
    next = {
      clickCount: (prev.clickCount || 0) + 1,
      lastClickedAt: Date.now(),
      lastPageUrl: info.pageUrl || prev.lastPageUrl,
      lastMatchedText: info.matchedText || prev.lastMatchedText,
    }
    states[ruleId] = next
    await chrome.storage.local.set({ [KEY_AUTO_CLICK_STATES]: states })
  })
  autoClickStateQueue = task.catch(() => {})
  await task
  return next
}

// ============================================================================
// Config Sync Storage
// ============================================================================

export async function getConfigSyncMeta(): Promise<ConfigSyncMeta | null> {
  const res = await chrome.storage.local.get(KEY_CONFIG_SYNC_META)
  const raw = res[KEY_CONFIG_SYNC_META] as ConfigSyncMeta | undefined
  if (!raw || typeof raw !== 'object') return null
  return raw
}

export async function saveConfigSyncMeta(meta: ConfigSyncMeta): Promise<void> {
  await chrome.storage.local.set({ [KEY_CONFIG_SYNC_META]: meta })
}

/**
 * Atomically writes synced portable config + sync metadata to chrome.storage.local
 * while strictly preserving the local browser's serverUrl and pairingToken.
 */
export async function applySyncedConfigToLocal(
  snapshot: SyncedConfigSnapshot,
  meta: ConfigSyncMeta,
): Promise<ExtensionSettings> {
  const current = await getSettings()
  const { serverUrl: _u, pairingToken: _t, ...portable } = {
    ...DEFAULT_SETTINGS,
    ...(snapshot.settings || {}),
  } as ExtensionSettings
  const mergedSettings: ExtensionSettings = {
    ...DEFAULT_SETTINGS,
    ...portable,
    serverUrl: current.serverUrl,
    pairingToken: current.pairingToken,
  }
  await chrome.storage.local.set({
    [KEY_CONFIG_SYNC_META]: meta,
    [KEY_SETTINGS]: mergedSettings,
    [KEY_RULES]: Array.isArray(snapshot.rules) ? snapshot.rules : [],
    [KEY_SCRAPE_TASKS]: Array.isArray(snapshot.scrape_tasks) ? snapshot.scrape_tasks : [],
    [KEY_AUTO_CLICK_RULES]: Array.isArray(snapshot.auto_click_rules) ? snapshot.auto_click_rules : [],
  })
  return mergedSettings
}
