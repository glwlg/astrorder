import type { PushSyncedConfigResult } from './client'
import { DEFAULT_SETTINGS } from './storage'
import type {
  AutoClickRule,
  ConfigSyncMeta,
  ExtensionSettings,
  RemoteSyncedConfig,
  ScrapeTask,
  SyncedConfigSnapshot,
  SyncedExtensionSettings,
  WatchRule,
} from './types'

export type ConfigSyncMode = 'auto' | 'push' | 'pull'

export interface ConfigSyncOutcome {
  status: 'skipped' | 'idle' | 'up_to_date' | 'pushed' | 'pulled' | 'merged'
  revision: number
  rulesCount: number
  scrapeTasksCount: number
  autoClickRulesCount?: number
  syncedAt?: string
}

export interface ConfigSyncDeps {
  getSettings: () => Promise<ExtensionSettings>
  getRules: () => Promise<WatchRule[]>
  getScrapeTasks: () => Promise<ScrapeTask[]>
  getAutoClickRules?: () => Promise<AutoClickRule[]>
  getMeta: () => Promise<ConfigSyncMeta | null>
  saveMeta: (meta: ConfigSyncMeta) => Promise<void>
  applyLocal: (snapshot: SyncedConfigSnapshot, meta: ConfigSyncMeta) => Promise<unknown>
  fetchRemote: (
    settings: ExtensionSettings,
  ) => Promise<{ ok: boolean; exists: boolean; config: RemoteSyncedConfig | null }>
  pushRemote: (
    settings: ExtensionSettings,
    payload: SyncedConfigSnapshot & { base_revision: number; force?: boolean },
  ) => Promise<PushSyncedConfigResult>
}

export function normalizeServerKey(serverUrl: string): string {
  return (serverUrl || '').trim().replace(/\/+$/, '').toLowerCase()
}

export function extractSyncableSettings(
  settings?: Partial<ExtensionSettings> | Record<string, unknown> | null,
): SyncedExtensionSettings {
  const merged = {
    ...DEFAULT_SETTINGS,
    ...(settings && typeof settings === 'object' ? settings : {}),
  } as Record<string, unknown>

  delete merged.serverUrl
  delete merged.pairingToken
  delete merged.server_url
  delete merged.pairing_token

  return {
    quietHoursEnabled: Boolean(merged.quietHoursEnabled),
    quietStart: typeof merged.quietStart === 'string' ? merged.quietStart : DEFAULT_SETTINGS.quietStart,
    quietEnd: typeof merged.quietEnd === 'string' ? merged.quietEnd : DEFAULT_SETTINGS.quietEnd,
    workdaysOnly: Boolean(merged.workdaysOnly),
    globalRedactPatterns: Array.isArray(merged.globalRedactPatterns)
      ? merged.globalRedactPatterns.map((x) => String(x)).filter(Boolean)
      : [...DEFAULT_SETTINGS.globalRedactPatterns],
    defaultClipSessionKey:
      typeof merged.defaultClipSessionKey === 'string' ? merged.defaultClipSessionKey : '',
    defaultClipAgentId:
      typeof merged.defaultClipAgentId === 'string' ? merged.defaultClipAgentId : '',
    defaultClipBot: typeof merged.defaultClipBot === 'string' ? merged.defaultClipBot : '',
    defaultClipIMChannel:
      typeof merged.defaultClipIMChannel === 'string' ? merged.defaultClipIMChannel : '',
  }
}

const DEFAULT_SYNCABLE_SETTINGS = extractSyncableSettings(DEFAULT_SETTINGS)

export function normalizeSnapshot(
  raw?: Partial<SyncedConfigSnapshot> | null,
): SyncedConfigSnapshot {
  return {
    settings: extractSyncableSettings(raw?.settings),
    rules: Array.isArray(raw?.rules) ? raw.rules : [],
    scrape_tasks: Array.isArray(raw?.scrape_tasks) ? raw.scrape_tasks : [],
    auto_click_rules: Array.isArray(raw?.auto_click_rules) ? raw.auto_click_rules : [],
  }
}

function stableStringify(value: unknown): string {
  if (value === null || typeof value !== 'object') {
    return JSON.stringify(value)
  }
  if (Array.isArray(value)) {
    return `[${value.map((item) => stableStringify(item)).join(',')}]`
  }
  const obj = value as Record<string, unknown>
  const keys = Object.keys(obj).sort()
  const parts: string[] = []
  for (const k of keys) {
    if (obj[k] === undefined) continue
    parts.push(`${JSON.stringify(k)}:${stableStringify(obj[k])}`)
  }
  return `{${parts.join(',')}}`
}

// Fast deterministic non-crypto fingerprint (dual 32-bit FNV-1a + length) to detect local changes
// without duplicating the full JSON snapshot inside ws_config_sync_meta_v1.
export function hashValue(value: unknown): string {
  const str = stableStringify(value)
  let h1 = 0x811c9dc5
  let h2 = 0x01000193
  for (let i = 0; i < str.length; i++) {
    const c = str.charCodeAt(i)
    h1 ^= c
    h1 = Math.imul(h1, 0x01000193)
    h2 ^= c + (i & 0xff)
    h2 = Math.imul(h2, 0x01000193)
  }
  return `${(h1 >>> 0).toString(16).padStart(8, '0')}${(h2 >>> 0).toString(16).padStart(8, '0')}:${str.length}`
}

export function hashConfigSnapshot(snapshot: SyncedConfigSnapshot): string {
  return hashValue(normalizeSnapshot(snapshot))
}

const DEFAULT_SETTINGS_HASH = hashValue(DEFAULT_SYNCABLE_SETTINGS)

export function isDefaultEmptySnapshot(snapshot: SyncedConfigSnapshot): boolean {
  const norm = normalizeSnapshot(snapshot)
  return (
    norm.rules.length === 0 &&
    norm.scrape_tasks.length === 0 &&
    (norm.auto_click_rules?.length || 0) === 0 &&
    hashValue(norm.settings) === DEFAULT_SETTINGS_HASH
  )
}

function parseIsoMs(iso?: string): number {
  if (!iso) return 0
  const ms = Date.parse(iso)
  return Number.isFinite(ms) ? ms : 0
}

export function mergeItemsById<T extends { id: string; updatedAt?: string }>(
  remote: T[],
  local: T[],
): T[] {
  const byId = new Map<string, T>()
  const order: string[] = []
  for (const item of local) {
    if (!item?.id) continue
    if (!byId.has(item.id)) order.push(item.id)
    byId.set(item.id, item)
  }
  for (const item of remote) {
    if (!item?.id) continue
    const existing = byId.get(item.id)
    if (!existing) {
      order.push(item.id)
      byId.set(item.id, item)
    } else if (parseIsoMs(item.updatedAt) > parseIsoMs(existing.updatedAt)) {
      byId.set(item.id, item)
    }
  }
  return order.map((id) => byId.get(id)!).filter(Boolean)
}

export function mergeSyncableSettings(
  remote: SyncedExtensionSettings,
  local: SyncedExtensionSettings,
): SyncedExtensionSettings {
  const pick = <K extends keyof SyncedExtensionSettings>(key: K): SyncedExtensionSettings[K] =>
    stableStringify(local[key]) === stableStringify(DEFAULT_SYNCABLE_SETTINGS[key])
      ? remote[key]
      : local[key]
  return {
    quietHoursEnabled: pick('quietHoursEnabled'),
    quietStart: pick('quietStart'),
    quietEnd: pick('quietEnd'),
    workdaysOnly: pick('workdaysOnly'),
    globalRedactPatterns: pick('globalRedactPatterns'),
    defaultClipSessionKey: pick('defaultClipSessionKey'),
    defaultClipAgentId: pick('defaultClipAgentId'),
    defaultClipBot: pick('defaultClipBot'),
    defaultClipIMChannel: pick('defaultClipIMChannel'),
  }
}

export function mergeSnapshots(
  remote: SyncedConfigSnapshot,
  local: SyncedConfigSnapshot,
): SyncedConfigSnapshot {
  const r = normalizeSnapshot(remote)
  const l = normalizeSnapshot(local)
  return {
    settings: mergeSyncableSettings(r.settings, l.settings),
    rules: mergeItemsById(r.rules, l.rules),
    scrape_tasks: mergeItemsById(r.scrape_tasks, l.scrape_tasks),
    auto_click_rules: mergeItemsById(r.auto_click_rules || [], l.auto_click_rules || []),
  }
}

export async function reconcileConfig(
  deps: ConfigSyncDeps,
  opts?: { mode?: ConfigSyncMode },
): Promise<ConfigSyncOutcome> {
  const mode: ConfigSyncMode = opts?.mode ?? 'auto'
  const [settings, rules, scrapeTasks, autoClickRules, rawMeta] = await Promise.all([
    deps.getSettings(),
    deps.getRules(),
    deps.getScrapeTasks(),
    deps.getAutoClickRules ? deps.getAutoClickRules() : Promise.resolve([] as AutoClickRule[]),
    deps.getMeta(),
  ])

  const serverKey = normalizeServerKey(settings.serverUrl)
  if (!serverKey || !settings.pairingToken.trim()) {
    return {
      status: 'skipped',
      revision: 0,
      rulesCount: rules.length,
      scrapeTasksCount: scrapeTasks.length,
      autoClickRulesCount: autoClickRules.length,
    }
  }

  const sameServer = rawMeta && rawMeta.serverKey === serverKey
  const baseRevision = sameServer ? Math.max(0, Number(rawMeta.revision) || 0) : 0
  const lastHash = sameServer ? rawMeta.lastHash || '' : ''

  const localSnap = normalizeSnapshot({
    settings: extractSyncableSettings(settings),
    rules,
    scrape_tasks: scrapeTasks,
    auto_click_rules: autoClickRules,
  })
  const localHash = hashConfigSnapshot(localSnap)

  const applyRemote = async (
    remote: RemoteSyncedConfig,
    status: 'pulled' | 'merged',
  ): Promise<ConfigSyncOutcome> => {
    const snap = normalizeSnapshot(remote)
    const meta: ConfigSyncMeta = {
      serverKey,
      revision: remote.revision,
      syncedAt: remote.updated_at || new Date().toISOString(),
      lastHash: hashConfigSnapshot(snap),
    }
    await deps.applyLocal(snap, meta)
    return {
      status,
      revision: meta.revision,
      rulesCount: snap.rules.length,
      scrapeTasksCount: snap.scrape_tasks.length,
      autoClickRulesCount: snap.auto_click_rules?.length || 0,
      syncedAt: meta.syncedAt,
    }
  }

  const pushAndMergeOnConflict = async (
    snapshot: SyncedConfigSnapshot,
    rev: number,
  ): Promise<ConfigSyncOutcome> => {
    const res = await deps.pushRemote(settings, {
      ...snapshot,
      base_revision: rev,
    })
    if (res.ok) {
      const savedSnap = normalizeSnapshot(res.config)
      const meta: ConfigSyncMeta = {
        serverKey,
        revision: res.config.revision,
        syncedAt: res.config.updated_at || new Date().toISOString(),
        lastHash: hashConfigSnapshot(savedSnap),
      }
      await deps.saveMeta(meta)
      return {
        status: 'pushed',
        revision: meta.revision,
        rulesCount: savedSnap.rules.length,
        scrapeTasksCount: savedSnap.scrape_tasks.length,
        syncedAt: meta.syncedAt,
      }
    }

    // 409 Conflict: resolve by pulling if local didn't change, or merging remote + local once.
    const latestRemote = res.config || (await deps.fetchRemote(settings)).config
    if (!latestRemote) {
      throw new Error(res.detail || '同步冲突且无法获取星序最新配置')
    }
    if ((lastHash && localHash === lastHash) || isDefaultEmptySnapshot(snapshot)) {
      return applyRemote(latestRemote, 'pulled')
    }
    const merged = mergeSnapshots(latestRemote, snapshot)
    const retry = await deps.pushRemote(settings, {
      ...merged,
      base_revision: latestRemote.revision,
    })
    if (!retry.ok) {
      throw new Error(retry.detail || '合并配置后仍发生版本冲突，请稍后重试')
    }
    return applyRemote(retry.config, 'merged')
  }

  // Explicit pull from Astrorder (overwrites local portable config, preserves pairing fields).
  if (mode === 'pull') {
    const fetched = await deps.fetchRemote(settings)
    if (!fetched.exists || !fetched.config) {
      return {
        status: 'idle',
        revision: baseRevision,
        rulesCount: localSnap.rules.length,
        scrapeTasksCount: localSnap.scrape_tasks.length,
      }
    }
    return applyRemote(fetched.config, 'pulled')
  }

  // Fast incremental push when we already have an established server revision.
  if (mode === 'push' && baseRevision > 0) {
    if (lastHash && localHash === lastHash) {
      return {
        status: 'up_to_date',
        revision: baseRevision,
        rulesCount: localSnap.rules.length,
        scrapeTasksCount: localSnap.scrape_tasks.length,
        syncedAt: rawMeta?.syncedAt,
      }
    }
    return pushAndMergeOnConflict(localSnap, baseRevision)
  }

  // Full reconcile (auto, or first push before we know server revision).
  const fetched = await deps.fetchRemote(settings)
  if (!fetched.exists || !fetched.config) {
    // Do not occupy revision 1 with an empty brand-new extension.
    if (isDefaultEmptySnapshot(localSnap)) {
      return {
        status: 'idle',
        revision: 0,
        rulesCount: 0,
        scrapeTasksCount: 0,
      }
    }
    return pushAndMergeOnConflict(localSnap, 0)
  }

  const remote = fetched.config
  const remoteSnap = normalizeSnapshot(remote)
  const remoteHash = hashConfigSnapshot(remoteSnap)

  // Already identical content -> just align local meta.
  if (remoteHash === localHash) {
    const meta: ConfigSyncMeta = {
      serverKey,
      revision: remote.revision,
      syncedAt: remote.updated_at || new Date().toISOString(),
      lastHash: localHash,
    }
    await deps.saveMeta(meta)
    return {
      status: 'up_to_date',
      revision: meta.revision,
      rulesCount: localSnap.rules.length,
      scrapeTasksCount: localSnap.scrape_tasks.length,
      syncedAt: meta.syncedAt,
    }
  }

  // Same base revision, local changed offline -> push local changes.
  if (baseRevision === remote.revision) {
    return pushAndMergeOnConflict(localSnap, remote.revision)
  }

  // Remote is ahead (or this is a fresh browser) and local has no unpushed changes -> pull cleanly.
  if (isDefaultEmptySnapshot(localSnap) || (lastHash && localHash === lastHash)) {
    return applyRemote(remote, 'pulled')
  }

  // Both sides have distinct custom configs -> merge without losing either side, then push.
  const merged = mergeSnapshots(remoteSnap, localSnap)
  const retry = await deps.pushRemote(settings, {
    ...merged,
    base_revision: remote.revision,
  })
  if (!retry.ok) {
    throw new Error(retry.detail || '合并同步配置失败，请重试')
  }
  return applyRemote(retry.config, 'merged')
}
