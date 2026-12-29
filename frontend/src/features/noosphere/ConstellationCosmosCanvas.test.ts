import { describe, expect, it } from 'vitest'
import type { NoosphereEntity, NoosphereRealm, NoosphereRelation } from '../../api/client'
import { computeOrreryLayout } from './constellationLayout'
import { computeStratified3DLayout, semanticLayerIdForEntity } from './ConstellationCosmosCanvas'

function makeEntity(
  id: string,
  kind: string,
  realmId = 'realm_work',
  opts: Partial<NoosphereEntity> = {},
): NoosphereEntity {
  return {
    id,
    realm_id: realmId,
    kind,
    name: opts.name || id,
    summary: '',
    status: 'active',
    importance: opts.importance ?? 3,
    is_self: opts.is_self ?? false,
    created_at: '2026-12-01T00:00:00Z',
    updated_at: '2026-12-01T00:00:00Z',
    ...opts,
  }
}

const REALMS: NoosphereRealm[] = [
  { id: 'realm_work', slug: 'work', name: '工作', subtitle: '事业与项目', accent: 'cobalt', isolation: 'shared', auto_inject_capsule: true, auto_assimilate: true, sort_order: 1, archived: false, created_at: '2026-12-01T00:00:00Z', updated_at: '2026-12-01T00:00:00Z' },
  { id: 'realm_life', slug: 'life', name: '生活', subtitle: '家庭与日常', accent: 'teal', isolation: 'shared', auto_inject_capsule: true, auto_assimilate: true, sort_order: 2, archived: false, created_at: '2026-12-01T00:00:00Z', updated_at: '2026-12-01T00:00:00Z' },
  { id: 'realm_invest', slug: 'invest', name: '投资', subtitle: '资产与标的', accent: 'mustard', isolation: 'strict', auto_inject_capsule: true, auto_assimilate: true, sort_order: 3, archived: false, created_at: '2026-12-01T00:00:00Z', updated_at: '2026-12-01T00:00:00Z' },
]

describe('computeStratified3DLayout', () => {
  it('maps single-realm entities into 4 vertical semantic strata top-to-bottom', () => {
    const entities: NoosphereEntity[] = [
      makeEntity('e_self', 'person', 'realm_work', { is_self: true, name: '陆维' }),
      makeEntity('e_goal', 'goal', 'realm_work', { name: 'Q4 目标' }),
      makeEntity('e_person', 'person', 'realm_work', { name: '张工' }),
      makeEntity('e_org', 'org', 'realm_work', { name: '数据部' }),
      makeEntity('e_proj', 'project', 'realm_work', { name: '数据中台' }),
      makeEntity('e_sys', 'system', 'realm_work', { name: 'K8s 集群' }),
      makeEntity('e_asset', 'asset', 'realm_work', { name: '算力卡' }),
    ]
    const relations: NoosphereRelation[] = [
      { id: 'r1', realm_id: 'realm_work', from_id: 'e_self', to_id: 'e_person', rel: 'collab', label: '协作', weight: 3, created_at: '', updated_at: '' },
      { id: 'r2', realm_id: 'realm_work', from_id: 'e_person', to_id: 'e_proj', rel: 'owns', label: '负责', weight: 3, created_at: '', updated_at: '' },
      { id: 'r3', realm_id: 'realm_work', from_id: 'e_proj', to_id: 'e_sys', rel: 'uses', label: '运行于', weight: 3, created_at: '', updated_at: '' },
    ]
    const orrery = computeOrreryLayout(entities, REALMS, 'realm_work')
    const layout = computeStratified3DLayout(orrery.stars, relations, REALMS, 'realm_work')

    expect(layout.mode).toBe('semantic')
    expect(layout.layers.map((l) => l.id)).toEqual(['core', 'people', 'work', 'infra'])
    // Strict vertical monotonicity from top (negative y) to bottom (positive y)
    for (let i = 1; i < layout.layers.length; i++) {
      expect(layout.layers[i].y).toBeGreaterThan(layout.layers[i - 1].y)
    }

    const layerY = new Map(layout.layers.map((l) => [l.id, l.y]))
    for (const node of layout.nodes) {
      const expectedLayer = semanticLayerIdForEntity(node.star.entity)
      expect(node.layerId).toBe(expectedLayer)
      expect(node.pos3D.y).toBe(layerY.get(expectedLayer))
    }
  })

  it('auto-collapses empty semantic layers in sparse realms', () => {
    const entities: NoosphereEntity[] = [
      makeEntity('p1', 'person', 'realm_life'),
      makeEntity('s1', 'system', 'realm_life'),
    ]
    const orrery = computeOrreryLayout(entities, REALMS, 'realm_life')
    const layout = computeStratified3DLayout(orrery.stars, [], REALMS, 'realm_life')

    expect(layout.mode).toBe('semantic')
    expect(layout.layers.map((l) => l.id)).toEqual(['people', 'infra'])
    expect(layout.layers[0].y).toBe(-116)
    expect(layout.layers[1].y).toBe(116)
  })

  it('stratifies panoramic multi-realm view by Realm with top owner anchor', () => {
    const entities: NoosphereEntity[] = [
      makeEntity('self', 'person', 'realm_work', { is_self: true, name: '我' }),
      makeEntity('w1', 'person', 'realm_work', { name: '同事A' }),
      makeEntity('w2', 'system', 'realm_work', { name: '网关' }),
      makeEntity('l1', 'place', 'realm_life', { name: '太湖步道' }),
      makeEntity('i1', 'project', 'realm_invest', { name: '指数定投' }),
    ]
    const orrery = computeOrreryLayout(entities, REALMS, '')
    const layout = computeStratified3DLayout(orrery.stars, [], REALMS, '')

    expect(layout.mode).toBe('realm')
    expect(layout.layers.map((l) => l.id)).toEqual(['__self_core__', 'realm_work', 'realm_life', 'realm_invest'])
    expect(layout.layers.map((l) => l.label)).toEqual(['核心锚点', '工作域', '生活域', '投资域'])
    for (let i = 1; i < layout.layers.length; i++) {
      expect(layout.layers[i].y).toBeGreaterThan(layout.layers[i - 1].y)
    }
  })
})
