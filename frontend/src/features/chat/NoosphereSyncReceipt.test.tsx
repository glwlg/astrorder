import { fireEvent, render, screen } from '@testing-library/react'
import { MemoryRouter } from 'react-router-dom'
import { describe, expect, it } from 'vitest'
import type { Message } from '../../domain/types'
import { extractNoosphereSyncReceipt, NoosphereSyncReceiptStrip } from './NoosphereSyncReceipt'

function makeToolMsg(id: string, output: unknown): Message {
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
      name: 'run_command',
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
})
