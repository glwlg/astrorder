import { describe, expect, it } from 'vitest'
import {
  buildCommandMenuItems,
  filterAgentCommands,
  filterAgentMentions,
  formatAgentMention,
  isMultiReviewSlashTrigger,
  MULTI_REVIEW_MENU_ITEM,
} from './AgentCommandMenu'

describe('agent composer menus', () => {
  it('shows primary command list including multi-review on "/" and expands review options on "/review"', () => {
    const commands = [
      { name: 'compact', description: '压缩上下文', input_hint: null },
      { name: 'review', description: '代码审查', input_hint: null },
    ]
    const branches = ['master', 'origin/master', 'feat/login']

    // 1. 输入 "/" 时展示一级常规命令与内置 /multi-review，不抢先展开分支列表
    const rootMenu = buildCommandMenuItems(commands, branches, '/')
    expect(rootMenu.some(item => item.kind === 'review_branch' || item.kind === 'review_uncommitted')).toBe(false)
    expect(rootMenu.map(item => (item.kind === 'command' ? item.command.name : item.kind === 'multi_review' ? item.name : item.kind)))
      .toEqual(['review', 'multi-review', 'compact'])

    // 2. 输入 "/review" 时切入二级分支审查选择菜单，同时保留 /multi-review 入口
    const reviewMenu = buildCommandMenuItems(commands, branches, '/review')
    expect(reviewMenu[0]).toEqual({ kind: 'review_uncommitted', label: '审查未提交的更改' })
    expect(reviewMenu[1]).toEqual(MULTI_REVIEW_MENU_ITEM)
    expect(reviewMenu[2]).toEqual({ kind: 'header', label: '对照基础分支审查' })
    expect(reviewMenu.slice(3)).toEqual([
      { kind: 'review_branch', branch: 'master', label: 'master' },
      { kind: 'review_branch', branch: 'origin/master', label: 'origin/master' },
      { kind: 'review_branch', branch: 'feat/login', label: 'feat/login' },
    ])

    // 3. 带分支过滤的 "/review feat"
    const filterMenu = buildCommandMenuItems(commands, branches, '/review feat')
    expect(filterMenu.filter(item => item.kind === 'review_branch')).toEqual([
      { kind: 'review_branch', branch: 'feat/login', label: 'feat/login' },
    ])
    expect(filterMenu.some(item => item.kind === 'multi_review')).toBe(false)
  })

  it('surfaces /multi-review for Chinese and English aliases in dev mode and hides it in office mode', () => {
    const commands = [{ name: 'compact', description: '压缩上下文', input_hint: null }]
    for (const query of ['/', '/multi-review', '/multi', '/并行审查', '/白盒审查', '/安全审查', '/rev']) {
      const items = buildCommandMenuItems(commands, [], query)
      expect(items.some(item => item.kind === 'multi_review' && item.name === 'multi-review'), `query=${query}`).toBe(true)
    }

    const officeItems = buildCommandMenuItems(commands, [], '/', { officeMode: true })
    expect(officeItems.some(item => item.kind === 'multi_review')).toBe(false)

    expect(isMultiReviewSlashTrigger('/multi-review')).toBe(true)
    expect(isMultiReviewSlashTrigger('/并行审查')).toBe(true)
    expect(isMultiReviewSlashTrigger('/白盒审查')).toBe(true)
    expect(isMultiReviewSlashTrigger('/安全审查')).toBe(true)
    expect(isMultiReviewSlashTrigger('/review')).toBe(false)
  })

  it('filters slash commands and skill mentions', () => {
    expect(filterAgentCommands([
      { name: 'compact', description: '压缩上下文', input_hint: null },
      { name: 'review', description: '审查变更', input_hint: null },
    ], '/rev').map(item => item.name)).toEqual(['review'])
    expect(filterAgentMentions([
      { name: 'openai-docs', description: 'OpenAI 文档', kind: 'skill', path: '/skills/openai-docs' },
      { name: 'src/App.tsx', description: '/repo/src/App.tsx', kind: 'file', path: '/repo/src/App.tsx' },
    ], '请用 @open').map(item => item.name)).toEqual(['openai-docs'])
  })

  it('formats file mentions as markdown links and keeps skills as native mentions', () => {
    expect(formatAgentMention({ name: 'backend/src/astrorder/main.py', description: '', kind: 'file', path: 'P:/workspace/backend/src/astrorder/main.py' }))
      .toBe('[main.py](backend/src/astrorder/main.py) ')
    expect(formatAgentMention({ name: 'browser', description: '', kind: 'skill', path: '/skills/browser' }))
      .toBe('@browser ')
  })

  it('offers the Astrorder browser command for Chinese and English searches', () => {
    for (const text of ['@浏览', '@browser']) {
      const item = filterAgentMentions([], text)[0]
      expect(item.path).toBe('system:browser')
      expect(formatAgentMention(item)).toBe('@浏览器 ')
    }
  })

  it('keeps Bot:<slug> mentions and office docs available in office mode while hiding dev-only Swarm and Blackboard mentions', () => {
    const items = [
      { name: 'Bot:weekly-helper', description: '周报助手', kind: 'bot' as const, path: 'bot:weekly-helper', botSlug: 'weekly-helper' },
      { name: 'Q4方案.docx', description: '/office/Q4方案.docx', kind: 'file' as const, path: '/office/Q4方案.docx' },
    ]
    const devRes = filterAgentMentions(items, '@', { officeMode: false })
    expect(devRes.some((item) => item.name === 'Bot:weekly-helper')).toBe(true)
    expect(devRes.some((item) => item.path === 'system:swarm')).toBe(true)

    const officeRes = filterAgentMentions(items, '@', { officeMode: true })
    expect(officeRes.some((item) => item.name === 'Bot:weekly-helper')).toBe(true)
    expect(officeRes.some((item) => item.name === 'Q4方案.docx')).toBe(true)
    expect(officeRes.some((item) => item.path === 'system:swarm')).toBe(false)
    expect(officeRes.some((item) => item.path === 'system:blackboard')).toBe(false)
  })
})
