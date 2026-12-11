import { describe, expect, it, vi } from 'vitest'
import type { PushSyncedConfigResult } from './client'
import {
  extractSyncableSettings,
  reconcileConfig,
  type ConfigSyncDeps,
} from './config_sync'
import { createEmptyRule } from './presets'
import { createEmptyScrapeTask } from './scrape'
import { DEFAULT_SETTINGS } from './storage'
import type {
  ConfigSyncMeta,
  ExtensionSettings,
  RemoteSyncedConfig,
  ScrapeTask,
  SyncedConfigSnapshot,
  WatchRule,
} from './types'

interface MemPeer {
  settings: ExtensionSettings
  rules: WatchRule[]
  scrapeTasks: ScrapeTask[]
  meta: ConfigSyncMeta | null
}

function makeServer() {
  let remote: RemoteSyncedConfig | null = null
  return {
    getRemote: () => remote,
    setRemote: (cfg: RemoteSyncedConfig | null) => {
      remote = cfg
    },
    fetchRemote: vi.fn(async () => ({
      ok: true,
      exists: remote !== null,
      config: remote ? structuredClone(remote) : null,
    })),
    pushRemote: vi.fn(
      async (
        _settings: ExtensionSettings,
        payload: SyncedConfigSnapshot & { base_revision: number; force?: boolean },
      ): Promise<PushSyncedConfigResult> => {
        const curRev = remote?.revision ?? 0
        if (!payload.force && curRev > 0 && payload.base_revision !== curRev) {
          return {
            ok: false,
            conflict: true,
            config: remote ? structuredClone(remote) : null,
            detail: 'conflict',
          }
        }
        remote = {
          revision: curRev + 1,
          updated_at: '2026-12-11T05:00:00Z',
          settings: extractSyncableSettings(payload.settings),
          rules: structuredClone(payload.rules),
          scrape_tasks: structuredClone(payload.scrape_tasks),
        }
        return { ok: true, conflict: false, config: structuredClone(remote) }
      },
    ),
  }
}

function makeDeps(peer: MemPeer, server: ReturnType<typeof makeServer>): ConfigSyncDeps {
  return {
    getSettings: async () => structuredClone(peer.settings),
    getRules: async () => structuredClone(peer.rules),
    getScrapeTasks: async () => structuredClone(peer.scrapeTasks),
    getMeta: async () => (peer.meta ? structuredClone(peer.meta) : null),
    saveMeta: async (meta) => {
      peer.meta = structuredClone(meta)
    },
    applyLocal: async (snapshot, meta) => {
      peer.meta = structuredClone(meta)
      peer.settings = {
        ...DEFAULT_SETTINGS,
        ...extractSyncableSettings(snapshot.settings),
        serverUrl: peer.settings.serverUrl,
        pairingToken: peer.settings.pairingToken,
      }
      peer.rules = structuredClone(snapshot.rules)
      peer.scrapeTasks = structuredClone(snapshot.scrape_tasks)
    },
    fetchRemote: server.fetchRemote,
    pushRemote: server.pushRemote,
  }
}

describe('Web Sentinel Config Sync', () => {
  it('strips connection & pairing fields while preserving all portable settings', () => {
    const portable = extractSyncableSettings({
      ...DEFAULT_SETTINGS,
      serverUrl: 'http://192.168.1.10:30001',
      pairingToken: 'wsnt_secret_token',
      quietHoursEnabled: true,
      quietStart: '23:15',
      workdaysOnly: true,
      defaultClipSessionKey: 'codex::s1',
      globalRedactPatterns: ['api_key=\\S+'],
    }) as Record<string, unknown>

    expect(portable.serverUrl).toBeUndefined()
    expect(portable.pairingToken).toBeUndefined()
    expect(portable.quietHoursEnabled).toBe(true)
    expect(portable.quietStart).toBe('23:15')
    expect(portable.workdaysOnly).toBe(true)
    expect(portable.defaultClipSessionKey).toBe('codex::s1')
    expect(portable.globalRedactPatterns).toEqual(['api_key=\\S+'])
  })

  it('does not occupy revision 1 when a brand-new empty browser connects to an empty server', async () => {
    const server = makeServer()
    const emptyPeer: MemPeer = {
      settings: { ...DEFAULT_SETTINGS, serverUrl: 'http://127.0.0.1:30001', pairingToken: 'wsnt_a' },
      rules: [],
      scrapeTasks: [],
      meta: null,
    }

    const res = await reconcileConfig(makeDeps(emptyPeer, server), { mode: 'auto' })
    expect(res.status).toBe('idle')
    expect(server.getRemote()).toBeNull()
    expect(server.pushRemote).not.toHaveBeenCalled()
  })

  it('pushes existing browser config, restores cleanly to a fresh browser, and skips echo pushes', async () => {
    const server = makeServer()
    const ruleA = createEmptyRule({ id: 'r1', name: 'OA待审批', updatedAt: '2026-12-11T01:00:00Z' })
    const taskA = createEmptyScrapeTask({ id: 't1', name: '电商比价', updatedAt: '2026-12-11T01:00:00Z' })

    const browserA: MemPeer = {
      settings: {
        ...DEFAULT_SETTINGS,
        serverUrl: 'http://127.0.0.1:30001',
        pairingToken: 'wsnt_token_a',
        quietHoursEnabled: true,
        defaultClipBot: 'web-sentinel',
      },
      rules: [ruleA],
      scrapeTasks: [taskA],
      meta: null,
    }

    const pushed = await reconcileConfig(makeDeps(browserA, server), { mode: 'auto' })
    expect(pushed.status).toBe('pushed')
    expect(pushed.revision).toBe(1)
    expect(server.getRemote()?.rules).toHaveLength(1)
    expect(server.getRemote()?.scrape_tasks).toHaveLength(1)
    expect((server.getRemote()?.settings as Record<string, unknown>).pairingToken).toBeUndefined()

    // Fresh browser B pairs with its own serverUrl/token and automatically restores everything.
    const browserB: MemPeer = {
      settings: {
        ...DEFAULT_SETTINGS,
        serverUrl: 'http://127.0.0.1:30001/',
        pairingToken: 'wsnt_token_b',
      },
      rules: [],
      scrapeTasks: [],
      meta: null,
    }
    const pulled = await reconcileConfig(makeDeps(browserB, server), { mode: 'auto' })
    expect(pulled.status).toBe('pulled')
    expect(pulled.revision).toBe(1)
    expect(browserB.rules.map((r) => r.id)).toEqual(['r1'])
    expect(browserB.scrapeTasks.map((t) => t.id)).toEqual(['t1'])
    expect(browserB.settings.quietHoursEnabled).toBe(true)
    expect(browserB.settings.defaultClipBot).toBe('web-sentinel')
    // Pairing fields on browser B must never be overwritten.
    expect(browserB.settings.serverUrl).toBe('http://127.0.0.1:30001/')
    expect(browserB.settings.pairingToken).toBe('wsnt_token_b')

    // Echo push immediately after pull must be a no-op (zero extra push requests).
    server.pushRemote.mockClear()
    const noop = await reconcileConfig(makeDeps(browserB, server), { mode: 'push' })
    expect(noop.status).toBe('up_to_date')
    expect(server.pushRemote).not.toHaveBeenCalled()
  })

  it('propagates rule deletions on incremental push and merges without data loss on 409 conflicts', async () => {
    const server = makeServer()
    const r1 = createEmptyRule({ id: 'r1', name: '规则1', updatedAt: '2026-12-11T01:00:00Z' })
    const r2 = createEmptyRule({ id: 'r2', name: '规则2', updatedAt: '2026-12-11T01:00:00Z' })

    const peerA: MemPeer = {
      settings: { ...DEFAULT_SETTINGS, serverUrl: 'http://127.0.0.1:30001', pairingToken: 'wsnt_t' },
      rules: [r1, r2],
      scrapeTasks: [],
      meta: null,
    }
    await reconcileConfig(makeDeps(peerA, server), { mode: 'auto' }) // rev 1

    const peerB: MemPeer = {
      settings: { ...DEFAULT_SETTINGS, serverUrl: 'http://127.0.0.1:30001', pairingToken: 'wsnt_t' },
      rules: [],
      scrapeTasks: [],
      meta: null,
    }
    await reconcileConfig(makeDeps(peerB, server), { mode: 'auto' }) // rev 1 pulled

    // Peer A deletes r2 and updates r1 -> rev 2.
    peerA.rules = [{ ...r1, name: '规则1-A更新', updatedAt: '2026-12-11T02:00:00Z' }]
    peerA.settings.workdaysOnly = true
    const delRes = await reconcileConfig(makeDeps(peerA, server), { mode: 'push' })
    expect(delRes.status).toBe('pushed')
    expect(delRes.revision).toBe(2)
    expect(server.getRemote()?.rules.map((r) => r.id)).toEqual(['r1'])

    // Peer B (still at rev 1) offline edits r1 (newer) and adds r3 -> triggers 409 conflict -> auto merges -> rev 3.
    const r3 = createEmptyRule({ id: 'r3', name: '规则3-B新增', updatedAt: '2026-12-11T03:00:00Z' })
    peerB.rules = [
      { ...r1, name: '规则1-B更新', updatedAt: '2026-12-11T03:00:00Z' },
      r3,
    ]
    peerB.settings.quietHoursEnabled = true
    const mergeRes = await reconcileConfig(makeDeps(peerB, server), { mode: 'push' })
    expect(mergeRes.status).toBe('merged')
    expect(mergeRes.revision).toBe(3)
    expect(peerB.rules.find((r) => r.id === 'r1')?.name).toBe('规则1-B更新')
    expect(peerB.rules.find((r) => r.id === 'r3')?.name).toBe('规则3-B新增')
    // Non-default setting from peer A (workdaysOnly) and peer B (quietHoursEnabled) both survive merge.
    expect(peerB.settings.workdaysOnly).toBe(true)
    expect(peerB.settings.quietHoursEnabled).toBe(true)
  })
})
