import { fireEvent, render, screen } from '@testing-library/react'
import { MemoryRouter, useLocation } from 'react-router-dom'
import { describe, expect, it } from 'vitest'
import type { Message } from '../../domain/types'
import { extractNoosphereSyncReceipt, NoosphereSyncReceiptStrip } from './NoosphereSyncReceipt'

function makeToolMsg(
  id: string,
  output: unknown,
  toolOverride?: { name?: string; input?: unknown },
): Message {
  return {
    id,
    session_id: 's1',
    agent_id: 'a1',
    role: 'tool',
    kind: 'tool',
    text: typeof output === 'string' ? output : JSON.stringify(output),
    attachments: [],
    command_id: null,
    created_at: '2026-12-08T02:13:02Z',
    tool: {
      name: toolOverride?.name ?? 'run_command',
      ...(toolOverride?.input !== undefined ? { input: toolOverride.input } : {}),
      output: typeof output === 'string' ? output : JSON.stringify(output),
      status: 'completed',
    },
  }
}

describe('NoosphereSyncReceipt', () => {
  it('aggregates mind.batch, voice sample, and proposal receipts cleanly', () => {
    const receipt = extractNoosphereSyncReceipt([
      makeToolMsg('t1', {
        ok: true,
        entities_upserted: 3,
        relations_upserted: 2,
        memories_upserted: 1,
        ref_map: {
          'person:wyl': 'ent_wyl_1',
          'sys:kexin': 'ent_kexin_1',
        },
      }),
      makeToolMsg('t2', {
        ok: true,
        sample: { id: 'vs_123', target_name: '万亚磊', audience_role: 'familiar' },
      }),
      makeToolMsg('t3', { ok: true, status: 'unrelated_tool' }),
    ])

    expect(receipt).not.toBeNull()
    expect(receipt?.entitiesCount).toBe(3)
    expect(receipt?.relationsCount).toBe(2)
    expect(receipt?.memoriesCount).toBe(1)
    expect(receipt?.samplesAdded).toBe(1)
    expect(receipt?.entityRefs).toHaveLength(2)
  })

  it('returns null when no Noosphere mutation occurred', () => {
    const receipt = extractNoosphereSyncReceipt([
      makeToolMsg('t1', { ok: true, items: [], total: 0 }),
    ])
    expect(receipt).toBeNull()
  })

  it('renders collapsed summary and expands clickable star pills', () => {
    const receipt = extractNoosphereSyncReceipt([
      makeToolMsg('t1', {
        ok: true,
        entities_upserted: 2,
        relations_upserted: 1,
        ref_map: { 'org:taihucloud': 'ent_taihu' },
      }),
    ])!

    render(
      <MemoryRouter>
        <NoosphereSyncReceiptStrip receipt={receipt} />
      </MemoryRouter>,
    )

    expect(screen.getByTestId('noosphere-sync-receipt')).toBeInTheDocument()
    expect(screen.getByText('已同步识海')).toBeInTheDocument()
    expect(screen.getByText('2 实体 · 1 关系')).toBeInTheDocument()
    expect(screen.queryByText('org:taihucloud')).not.toBeInTheDocument()

    fireEvent.click(screen.getByRole('button', { name: /明细/ }))
    expect(screen.getByRole('button', { name: 'org:taihucloud' })).toBeInTheDocument()
  })

  it('carries entity realm_id into constellation deep-link so clicking 无锡 lands directly in realm_life', () => {
    const receipt = extractNoosphereSyncReceipt([
      makeToolMsg('t1', {
        ok: true,
        entity: { id: 'ent_f1752fdb20db', realm_id: 'realm_life', name: '无锡', kind: 'place' },
      }),
      makeToolMsg('t2', {
        ok: true,
        memory: { id: 'mem_4edfe68df3af', realm_id: 'realm_life', title: '常住城市：无锡' },
      }),
    ])!

    expect(receipt.primaryRealmId).toBe('realm_life')
    expect(receipt.entityRefs[0]).toEqual({ id: 'ent_f1752fdb20db', label: '无锡', realmId: 'realm_life' })

    function LocationProbe() {
      const loc = useLocation()
      return <div data-testid="loc-probe">{`${loc.pathname}${loc.search}`}</div>
    }

    render(
      <MemoryRouter initialEntries={['/']}>
        <NoosphereSyncReceiptStrip receipt={receipt} />
        <LocationProbe />
      </MemoryRouter>,
    )

    fireEvent.click(screen.getByRole('button', { name: /明细/ }))
    fireEvent.click(screen.getByRole('button', { name: '无锡' }))
    expect(screen.getByTestId('loc-probe').textContent).toBe(
      '/noosphere?tab=constellation&entity=ent_f1752fdb20db&realm=realm_life',
    )
  })

  it('does NOT produce a false positive for read-only mind.entities.get lookups', () => {
    const receiptByShape = extractNoosphereSyncReceipt([
      makeToolMsg('t-get-shape', {
        ok: true,
        entity: { id: 'ent_read_1', realm_id: 'realm_work', name: '某系统', kind: 'system' },
        relations: [],
        memories: [],
      }),
    ])
    expect(receiptByShape).toBeNull()

    const receiptByCmd = extractNoosphereSyncReceipt([
      makeToolMsg(
        't-get-cmd',
        {
          ok: true,
          entity: { id: 'ent_read_2', realm_id: 'realm_work', name: '某人', kind: 'person' },
        },
        { name: 'run_command', input: { command: 'astrorder-agent mind entities get --name 某人' } },
      ),
    ])
    expect(receiptByCmd).toBeNull()
  })

  it('extracts multiple JSON payloads from compound && shell outputs cleanly', () => {
    const compoundOutput = [
      'info {non-json prefix}',
      JSON.stringify({
        ok: true,
        entity: { id: 'ent_ro', realm_id: 'realm_work', name: '只读实体' },
        relations: [],
        memories: [],
      }),
      JSON.stringify({
        ok: true,
        entity: { id: 'ent_new_1', realm_id: 'realm_life', name: '太湖步道' },
      }),
      JSON.stringify({
        ok: true,
        memory: { id: 'mem_walk_1', realm_id: 'realm_life', title: '周末常去太湖步道散步' },
      }),
    ].join('\n')

    const receipt = extractNoosphereSyncReceipt([
      makeToolMsg('t-compound', compoundOutput, {
        name: 'run_command',
        input: {
          command:
            'astrorder-agent mind entities get --name 只读实体 && astrorder-agent mind entities upsert --name 太湖步道 && astrorder-agent mind memories add --title 周末常去太湖步道散步',
        },
      }),
    ])

    expect(receipt).not.toBeNull()
    expect(receipt?.entitiesCount).toBe(1)
    expect(receipt?.memoriesCount).toBe(1)
    expect(receipt?.entityRefs.map((e) => e.label)).toEqual(['太湖步道'])
  })

  it('captures mind.decisions.log and enriched BatchResponse.entities with human names', () => {
    const receipt = extractNoosphereSyncReceipt([
      makeToolMsg('t-batch', {
        ok: true,
        entities_upserted: 1,
        realms_upserted: 1,
        entities: [{ id: 'ent_alpha', name: '星序核心架构', realm_id: 'realm_work' }],
        ref_map: { 'sys:astrorder': 'ent_alpha' },
      }),
      makeToolMsg('t-dec', {
        ok: true,
        decision: { id: 'dec_001', realm_id: 'realm_work', title: '采用小内核独立进程更新' },
      }),
    ])

    expect(receipt).not.toBeNull()
    expect(receipt?.entitiesCount).toBe(1)
    expect(receipt?.realmsCount).toBe(1)
    expect(receipt?.decisionsCount).toBe(1)
    // Enriched entity name takes precedence over symbolic ref_map key
    expect(receipt?.entityRefs[0]).toEqual({
      id: 'ent_alpha',
      label: '星序核心架构',
      realmId: 'realm_work',
    })
    expect(receipt?.noteLinks[0]).toEqual(
      expect.objectContaining({
        tab: 'council',
        paramKey: 'decision',
        paramId: 'dec_001',
        realmId: 'realm_work',
      }),
    )
  })

  it('routes top-right link smartly (constellation vs codex vs pulse) and builds mobile links in /mobile context', () => {
    function LocationProbe() {
      const loc = useLocation()
      return <div data-testid="loc-probe">{`${loc.pathname}${loc.search}`}</div>
    }

    // 1. Memories/principles only -> 准则 (codex) + clickable memory note
    const codexReceipt = extractNoosphereSyncReceipt([
      makeToolMsg('t-mem', {
        ok: true,
        memory: { id: 'mem_pref_1', realm_id: 'realm_life', title: '喝咖啡不加糖' },
      }),
    ])!
    const view1 = render(
      <MemoryRouter initialEntries={['/mobile/chat/s1']}>
        <NoosphereSyncReceiptStrip receipt={codexReceipt} />
        <LocationProbe />
      </MemoryRouter>,
    )
    fireEvent.click(screen.getByRole('button', { name: '准则' }))
    expect(screen.getByTestId('loc-probe').textContent).toBe('/mobile/noosphere?tab=codex&realm=realm_life')
    fireEvent.click(screen.getByRole('button', { name: /明细/ }))
    fireEvent.click(screen.getByRole('button', { name: /记忆：喝咖啡不加糖/ }))
    expect(screen.getByTestId('loc-probe').textContent).toBe(
      '/mobile/noosphere?tab=codex&memory=mem_pref_1&realm=realm_life',
    )
    view1.unmount()

    // 2. Briefings/loops/preflight only -> 总览 (pulse)
    const pulseReceipt = extractNoosphereSyncReceipt([
      makeToolMsg('t-loop', {
        ok: true,
        loop_id: 'lp_1',
        action: 'close',
        loop: { id: 'lp_1', realm_id: 'realm_work', title: '确认发布节奏' },
      }),
    ])!
    render(
      <MemoryRouter initialEntries={['/chat/s1']}>
        <NoosphereSyncReceiptStrip receipt={pulseReceipt} />
        <LocationProbe />
      </MemoryRouter>,
    )
    fireEvent.click(screen.getByRole('button', { name: '总览' }))
    expect(screen.getByTestId('loc-probe').textContent).toBe('/noosphere?tab=pulse&realm=realm_work')
  })

  it('shows +N 更多 button when entity pills or notes exceed initial slice and expands on click', () => {
    const entities = Array.from({ length: 16 }, (_, idx) => ({
      id: `ent_${idx + 1}`,
      name: `节点${idx + 1}`,
      realm_id: 'realm_work',
    }))
    const receipt = extractNoosphereSyncReceipt([
      makeToolMsg('t-many', {
        ok: true,
        entities_upserted: 16,
        entities,
      }),
    ])!
    render(
      <MemoryRouter>
        <NoosphereSyncReceiptStrip receipt={receipt} />
      </MemoryRouter>,
    )
    fireEvent.click(screen.getByRole('button', { name: /明细/ }))
    const moreBtn = screen.getByRole('button', { name: '+2 更多' })
    expect(moreBtn).toBeInTheDocument()
    expect(screen.queryByRole('button', { name: '节点16' })).not.toBeInTheDocument()
    fireEvent.click(moreBtn)
    expect(screen.getByRole('button', { name: '节点16' })).toBeInTheDocument()
  })

  it('does NOT misreport normal schedules or todos mutations as Noosphere syncs', () => {
    const scheduleReceipt = extractNoosphereSyncReceipt([
      makeToolMsg(
        't-sched-1',
        {
          ok: true,
          schedule: {
            id: 'sched-cg-203100',
            name: 'CrazyGames审核巡检(203100)',
            prompt: '检查审核状态',
          },
        },
        {
          name: 'run_command',
          input: {
            CommandLine:
              '/home/luwei/.gemini/config/skills/astrorder-sessions/scripts/astrorder-agent schedules create --name "CrazyGames审核巡检(203100)"',
          },
        },
      ),
      makeToolMsg('t-sched-no-input', {
        ok: true,
        schedule: { id: 'sched-2', title: '普通巡检' },
      }),
      makeToolMsg('t-todo', {
        ok: true,
        item: { id: 'todo-1', text: '修复游戏碰撞体积' },
      }),
    ])
    expect(scheduleReceipt).toBeNull()
  })

  it('does NOT trigger on read_file, edit_file, cat, or test outputs containing historical Noosphere JSON', () => {
    const historicalLog = [
      'Showing lines 1-239 of 239',
      '202: {',
      '203:   "ok": true,',
      '204:   "action": "dismiss",',
      '205:   "resolved": 1,',
      '206:   "proposals": [{ "id": "prop_45588c4bda5e", "realm_id": "realm_life" }]',
      '207: }',
    ].join('\n')

    const readReceipt = extractNoosphereSyncReceipt([
      makeToolMsg('t-read', historicalLog, {
        name: 'read_file',
        input: JSON.stringify({ Path: '/home/luwei/.gemini/antigravity-cli/brain/test/steps/31614/output.txt' }),
      }),
      makeToolMsg(
        't-cat',
        { ok: true, action: 'dismiss', resolved: 1, proposals: [{ id: 'prop_1' }] },
        { name: 'run_command', input: { CommandLine: 'cat /tmp/steps/31614/output.txt' } },
      ),
      makeToolMsg(
        't-test',
        { ok: true, entities_upserted: 3, memories_upserted: 2 },
        { name: 'run_command', input: { CommandLine: 'npx vitest run src/features/chat/NoosphereSyncReceipt.test.tsx' } },
      ),
    ])
    expect(readReceipt).toBeNull()
  })

  it('does NOT trigger on read-only mind realms projects (single or compound &&)', () => {
    const receipt = extractNoosphereSyncReceipt([
      makeToolMsg(
        't-projects',
        [
          JSON.stringify({
            ok: true,
            realm: { id: 'realm_work', name: '工作' },
            matched_projects: [],
            unmatched_projects: [],
          }),
          JSON.stringify({
            ok: true,
            realm: { id: 'realm_life', name: '生活' },
            matched_projects: [],
            unmatched_projects: [],
          }),
        ].join('\n'),
        {
          name: 'run_command',
          input: {
            CommandLine:
              '/home/luwei/.gemini/config/skills/astrorder-sessions/scripts/astrorder-agent mind realms projects --realm realm_work && /home/luwei/.gemini/config/skills/astrorder-sessions/scripts/astrorder-agent mind realms projects --realm realm_life',
          },
        },
      ),
    ])
    expect(receipt).toBeNull()
  })

  it('distinguishes mind proposals create (pending) from resolve and supports Antigravity stringified input & piped batch', () => {
    const createdReceipt = extractNoosphereSyncReceipt([
      makeToolMsg(
        't-prop-create',
        {
          ok: true,
          proposal: {
            id: 'prop_bind_1',
            realm_id: 'realm_life',
            status: 'pending',
            title: '建议将项目「家庭账本」归入生活域',
          },
        },
        {
          name: 'run_command',
          input: JSON.stringify({
            CommandLine:
              '/home/luwei/.gemini/config/skills/astrorder-sessions/scripts/astrorder-agent mind proposals create --realm realm_life --kind project_binding --title "建议将项目「家庭账本」归入生活域"',
          }),
        },
      ),
    ])
    expect(createdReceipt).not.toBeNull()
    expect(createdReceipt?.assimilateCreated).toBe(1)
    expect(createdReceipt?.proposalsResolved).toBe(0)

    const pipedBatchReceipt = extractNoosphereSyncReceipt([
      makeToolMsg(
        't-piped-batch',
        { ok: true, entities_upserted: 2, memories_upserted: 1, realm_id: 'realm_work' },
        {
          name: 'run_command',
          input: { CommandLine: 'cat /tmp/payload.json | astrorder-agent mind batch --stdin' },
        },
      ),
    ])
    expect(pipedBatchReceipt).not.toBeNull()
    expect(pipedBatchReceipt?.entitiesCount).toBe(2)
    expect(pipedBatchReceipt?.memoriesCount).toBe(1)

    const aoaBatchReceipt = extractNoosphereSyncReceipt([
      makeToolMsg(
        't-aoa-batch',
        { ok: true, entities_upserted: 3, memories_upserted: 2, realm_id: 'realm_work' },
        {
          name: 'run_command',
          input: { CommandLine: '/home/luwei/.gemini/config/plugins/astrorder-skills/scripts/aoa mind batch --file /tmp/payload.json' },
        },
      ),
    ])
    expect(aoaBatchReceipt).not.toBeNull()
    expect(aoaBatchReceipt?.entitiesCount).toBe(3)
    expect(aoaBatchReceipt?.memoriesCount).toBe(2)
  })
})
