import { describe, expect, it } from 'vitest'
import { matchSelfTopics, matchStudyBooks, parseNoosphereChatIntent } from './selfChatIntent'

describe('parseNoosphereChatIntent', () => {
  it('parses remember phrases with natural relative time hints', () => {
    expect(parseNoosphereChatIntent('帮我惦记着下周核对供应商报价')).toEqual({
      kind: 'remember',
      topic: '核对供应商报价',
      hours: 168,
      raw: '帮我惦记着下周核对供应商报价',
    })
    expect(parseNoosphereChatIntent('请帮我惦记一下：明天看体检报告')).toEqual({
      kind: 'remember',
      topic: '看体检报告',
      hours: 24,
      raw: '请帮我惦记一下：明天看体检报告',
    })
    expect(parseNoosphereChatIntent('你记着关注3天后接口压测结果')).toEqual({
      kind: 'remember',
      topic: '接口压测结果',
      hours: 72,
      raw: '你记着关注3天后接口压测结果',
    })
  })

  it('never hijacks deterministic clock reminders or normal chat', () => {
    expect(parseNoosphereChatIntent('周一 10 点提醒我开会')).toBeNull()
    expect(parseNoosphereChatIntent('明天提醒我去拿快递')).toBeNull()
    expect(parseNoosphereChatIntent('帮我看看这段代码怎么优化')).toBeNull()
    expect(parseNoosphereChatIntent('忘掉这件事')).toBeNull()
  })

  it('parses snooze, release, and study artifact lookup phrases', () => {
    expect(parseNoosphereChatIntent('报价核对先放放')).toEqual({
      kind: 'snooze',
      query: '报价核对',
      hours: 24,
      raw: '报价核对先放放',
    })
    expect(parseNoosphereChatIntent('别再提换花盆了')).toEqual({
      kind: 'release',
      query: '换花盆',
      raw: '别再提换花盆了',
    })
    expect(parseNoosphereChatIntent('不用再惦记：旧版插件兼容')).toEqual({
      kind: 'release',
      query: '旧版插件兼容',
      raw: '不用再惦记：旧版插件兼容',
    })
    expect(parseNoosphereChatIntent('上次那个原型怎么样了？')).toEqual({
      kind: 'artifact',
      query: '',
      raw: '上次那个原型怎么样了？',
    })
    expect(parseNoosphereChatIntent('看看书房的报价试算')).toEqual({
      kind: 'artifact',
      query: '报价',
      raw: '看看书房的报价试算',
    })
  })

  it('matches topics with realm scoping and preserves ambiguity instead of guessing', () => {
    const topics = [
      { id: 't1', title: '报价对比', realm_id: 'realm_work' },
      { id: 't2', title: '报价维护费', realm_id: 'realm_work' },
      { id: 't3', title: '报价提醒', realm_id: 'realm_life' },
    ]
    expect(matchSelfTopics(topics, '报价', 'realm_work').map((t) => t.id)).toEqual(['t1', 't2'])
    expect(matchSelfTopics(topics, '报价对比', 'realm_work').map((t) => t.id)).toEqual(['t1'])
    expect(matchSelfTopics(topics, '报价', 'realm_life').map((t) => t.id)).toEqual(['t3'])
  })

  it('matches study books cleanly', () => {
    const books = [
      { id: 'b1', title: '报价变化率试算', sha256: 'h1', created_at: 1, status: '样例通过', kept: true },
      { id: 'b2', title: '季度复盘笔记', sha256: 'h2', created_at: 2, status: '已整理', kept: false },
    ]
    expect(matchStudyBooks(books, '').map((b) => b.id)).toEqual(['b1', 'b2'])
    expect(matchStudyBooks(books, '报价').map((b) => b.id)).toEqual(['b1'])
  })
})
