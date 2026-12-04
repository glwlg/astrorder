import { MantineProvider } from '@mantine/core'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react'
import { afterEach, describe, expect, it, vi } from 'vitest'
import { api } from '../../api/client'
import type { Agent, Session } from '../../domain/types'
import {
  ComposerSkillPicker,
  insertSkillIntoText,
  mergeAndRankSessionSkills,
  type PickerSkillItem,
} from './ComposerSkillPicker'

const sampleSession: Session = {
  id: 'sess-1',
  agent_id: 'codex-local',
  title: 'Shop Pricing',
  workspace: '/work/shop',
  status: 'idle',
  updated_at: '2026-12-04T00:00:00Z',
}

const sampleAgent: Agent = {
  id: 'codex-local',
  name: 'Codex',
  kind: 'codex',
  status: 'ready',
  capabilities: ['chat', 'stop', 'attachments'],
  limitation: null,
}

afterEach(() => {
  cleanup()
  vi.restoreAllMocks()
  try {
    localStorage.removeItem('astrorder:recent-skills:v1')
  } catch {
    // Ignore
  }
})

describe('mergeAndRankSessionSkills', () => {
  const baseSkills: PickerSkillItem[] = [
    {
      name: 'astrorder-browser',
      display_name: '浏览器控制',
      description: '控制星序内置浏览器',
      path: '/home/u/.codex/skills/astrorder-browser/SKILL.md',
      scope: 'global',
      origin: 'official',
      is_user: false,
      tier: 3,
      source: 'astrorder-installed',
    },
    {
      name: 'wechat-mp-publish',
      display_name: '微信公众号发布',
      description: '发布公众号草稿',
      path: '/home/u/.codex/skills/wechat-mp-publish/SKILL.md',
      scope: 'global',
      origin: 'plugin',
      is_user: false,
      tier: 3,
      source: 'astrorder-plugin-installed',
    },
    {
      name: 'temu-price-recorder',
      description: '记录商品价格并导出',
      path: '/home/u/.codex/skills/temu-price-recorder/SKILL.md',
      scope: 'global',
      origin: 'user',
      is_user: true,
      tier: 1,
      source: 'codex-native',
    },
    {
      name: 'temu-flux-pricing',
      description: 'Temu 活动定价提报流程',
      path: '/work/shop/.agents/skills/temu-flux-pricing/SKILL.md',
      scope: 'workspace',
      origin: 'workspace',
      is_user: true,
      tier: 0,
      source: 'workspace',
    },
    {
      name: 'context7',
      description: '社区文档查询',
      path: '/home/u/.agents/skills/context7/SKILL.md',
      scope: 'global',
      origin: 'user',
      is_user: true,
      tier: 2,
      source: 'upstash/context7',
    },
  ]

  it('always ranks workspace and user skills ahead of official, plugin, and system skills', () => {
    const ranked = mergeAndRankSessionSkills(
      baseSkills,
      [
        { name: 'system-internal', description: 'Built-in', kind: 'skill', path: '/home/u/.codex/skills/.system/system-internal/SKILL.md' },
        { name: 'temu-flux-pricing', description: 'duplicate', kind: 'skill', path: '/work/shop/.agents/skills/temu-flux-pricing/SKILL.md' },
      ],
      { recentNames: ['astrorder-browser'], workspace: '/work/shop' },
    )

    expect(ranked.map((s) => s.name)).toEqual([
      'temu-flux-pricing',
      'temu-price-recorder',
      'context7',
      'astrorder-browser',
      'wechat-mp-publish',
      'system-internal',
    ])
  })

  it('filters by name, Chinese display name, and description while keeping user skills first', () => {
    const byName = mergeAndRankSessionSkills(baseSkills, [], { query: 'temu' })
    expect(byName.map((s) => s.name)).toEqual(['temu-flux-pricing', 'temu-price-recorder'])

    const byChineseDisplay = mergeAndRankSessionSkills(baseSkills, [], { query: '公众号' })
    expect(byChineseDisplay.map((s) => s.name)).toEqual(['wechat-mp-publish'])
  })
})

describe('insertSkillIntoText', () => {
  it('inserts $skill for Codex and backtick skill for Antigravity with smart spacing and caret placement', () => {
    expect(insertSkillIntoText('', { start: 0, end: 0 }, 'temu-flux-pricing', 'codex')).toEqual({
      text: '$temu-flux-pricing ',
      caret: '$temu-flux-pricing '.length,
    })

    expect(insertSkillIntoText('用', { start: 1, end: 1 }, 'vr-floorplan-panorama', 'antigravity')).toEqual({
      text: '用 `vr-floorplan-panorama` ',
      caret: '用 `vr-floorplan-panorama` '.length,
    })

    // Mid-sentence insertion at caret
    const step1 = insertSkillIntoText('先用处理表格，再用上传', { start: 2, end: 2 }, 'temu-flux-pricing', 'codex')
    expect(step1.text).toBe('先用 $temu-flux-pricing 处理表格，再用上传')
    expect(step1.text.slice(0, step1.caret)).toBe('先用 $temu-flux-pricing ')

    // Second skill insertion in same sentence
    const idx = step1.text.indexOf('上传')
    const step2 = insertSkillIntoText(step1.text, { start: idx, end: idx }, 'astrorder-browser', 'codex')
    expect(step2.text).toBe('先用 $temu-flux-pricing 处理表格，再用 $astrorder-browser 上传')
  })
})

describe('ComposerSkillPicker component', () => {
  it('prefetches skills before opening, renders user skills first, and inserts selected skill via search + Enter', async () => {
    const spy = vi.spyOn(api, 'getSessionSkills').mockResolvedValue({
      target_id: 'ssh:wsl',
      agent_family: 'antigravity',
      workspace: '/work/shop',
      items: [
        {
          name: 'temu-flux-pricing',
          description: 'Temu 活动定价',
          path: '/work/shop/.agents/skills/temu-flux-pricing/SKILL.md',
          scope: 'workspace',
          origin: 'workspace',
          is_user: true,
          tier: 0,
        },
        {
          name: 'my-excel-helper',
          description: 'Excel 清洗助手',
          path: '/home/u/.gemini/config/skills/my-excel-helper/SKILL.md',
          scope: 'global',
          origin: 'user',
          is_user: true,
          tier: 1,
        },
        {
          name: 'astrorder-browser',
          display_name: '浏览器控制',
          description: '控制内置浏览器',
          path: '/home/u/.gemini/config/skills/astrorder-browser/SKILL.md',
          scope: 'global',
          origin: 'official',
          is_user: false,
          tier: 3,
        },
      ],
    })

    const onInsertSkill = vi.fn()
    const client = new QueryClient({ defaultOptions: { queries: { retry: false } } })

    render(
      <MantineProvider env="test">
        <QueryClientProvider client={client}>
          <ComposerSkillPicker
            session={sampleSession}
            agent={{ ...sampleAgent, kind: 'antigravity-ssh' }}
            onInsertSkill={onInsertSkill}
          />
        </QueryClientProvider>
      </MantineProvider>,
    )

    // Prefetch runs immediately on mount before user clicks 「技能」
    await waitFor(() => {
      expect(spy).toHaveBeenCalledTimes(1)
    })

    fireEvent.click(screen.getByRole('button', { name: '技能' }))

    await waitFor(() => {
      expect(screen.getAllByRole('option')).toHaveLength(3)
    })
    expect(screen.getByText('我的技能')).toBeInTheDocument()
    expect(screen.getByText('官方与插件')).toBeInTheDocument()

    const options = screen.getAllByRole('option')
    expect(options.map((el) => el.textContent)).toEqual([
      expect.stringContaining('temu-flux-pricing'),
      expect.stringContaining('my-excel-helper'),
      expect.stringContaining('astrorder-browser'),
    ])

    const search = screen.getByLabelText('搜索技能')
    fireEvent.change(search, { target: { value: 'excel' } })
    expect(screen.getAllByRole('option')).toHaveLength(1)
    expect(screen.getByRole('option')).toHaveTextContent('my-excel-helper')

    fireEvent.keyDown(search, { key: 'Enter' })
    expect(onInsertSkill).toHaveBeenCalledWith(expect.objectContaining({ name: 'my-excel-helper' }))
    client.clear()
  })

  it('passes refresh=true when clicking the refresh button', async () => {
    const spy = vi.spyOn(api, 'getSessionSkills').mockResolvedValue({
      target_id: 'ssh:wsl',
      agent_family: 'antigravity',
      workspace: '/work/shop',
      items: [],
    })

    const client = new QueryClient({ defaultOptions: { queries: { retry: false } } })
    render(
      <MantineProvider env="test">
        <QueryClientProvider client={client}>
          <ComposerSkillPicker
            session={sampleSession}
            agent={sampleAgent}
            onInsertSkill={vi.fn()}
          />
        </QueryClientProvider>
      </MantineProvider>,
    )

    await waitFor(() => expect(spy).toHaveBeenCalledTimes(1))
    fireEvent.click(screen.getByRole('button', { name: '技能' }))
    fireEvent.click(screen.getByRole('button', { name: '刷新技能列表' }))

    await waitFor(() => {
      expect(spy).toHaveBeenCalledWith(expect.objectContaining({ refresh: true }))
    })
    client.clear()
  })
})
