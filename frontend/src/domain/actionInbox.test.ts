import { describe, expect, it } from 'vitest'
import { buildActionInboxItems, countUrgentInboxItems } from './actionInbox'
import { scopeKey } from './semantics'
import type { Agent, Approval, EventNotification, Message, Session } from './types'

const readyAgent: Agent = {
  id: 'agent-1',
  kind: 'antigravity',
  name: 'Antigravity',
  status: 'ready',
  capabilities: ['chat', 'stop', 'approvals'],
  limitation: null,
}

function makeSession(overrides: Partial<Session> & { id: string }): Session {
  return {
    agent_id: 'agent-1',
    title: `会话 ${overrides.id}`,
    workspace: '/workspace/demo',
    status: 'idle',
    updated_at: '2026-11-23T10:00:00Z',
    ...overrides,
  }
}

describe('buildActionInboxItems', () => {
  it('orders approvals, questions, errors, and unread ready sessions by priority and recency', () => {
    const sApproval = makeSession({ id: 's-app', title: '需审批会话', status: 'waiting_approval', updated_at: '2026-11-23T10:01:00Z' })
    const sQuestion = makeSession({ id: 's-q', title: '提问会话', status: 'idle', updated_at: '2026-11-23T10:02:00Z' })
    const sError = makeSession({ id: 's-err', title: '异常会话', status: 'idle', updated_at: '2026-11-23T10:03:00Z' })
    const sStaleSleptError = makeSession({ id: 's-slept', title: '三天前休眠会话', status: 'error', updated_at: '2026-11-20T07:10:00Z' })
    const sReady = makeSession({ id: 's-ready', title: '已完成会话', status: 'idle', updated_at: '2026-11-23T10:04:00Z' })
    const sRunning = makeSession({ id: 's-run', title: '运行中会话', status: 'running', updated_at: '2026-11-23T10:05:00Z' })

    const approval: Approval = {
      id: 'ap-1',
      agent_id: 'agent-1',
      session_id: 's-app',
      title: '执行数据库迁移',
      detail: 'alembic upgrade head',
      state: 'pending',
      target_id: 'ap-1',
      data: { created_at: '2026-11-23T10:01:00Z' },
    }
    const qMsg: Message = {
      id: 'm-q',
      agent_id: 'agent-1',
      session_id: 's-q',
      role: 'assistant',
      kind: 'message',
      text: '请选择部署方式',
      attachments: [],
      created_at: '2026-11-23T10:02:00Z',
      command_id: null,
      tool: null,
      delivery: 'async',
      questions: [{ title: '采用哪种部署方式？', options: ['蓝绿发布', '滚动发布'] }],
    }
    const errorNotice: EventNotification = {
      key: 'n-err',
      agent_id: 'agent-1',
      session_id: 's-err',
      kind: 'task_failed',
      title: '会话未完成',
      message: '编译阶段依赖拉取超时',
      created_at: '2026-11-23T10:03:00Z',
      cursor: 11,
    }
    const readyNotice: EventNotification = {
      key: 'n-ready',
      agent_id: 'agent-1',
      session_id: 's-ready',
      kind: 'task_completed',
      title: '已完成会话',
      message: '6 屏设计稿已全部生成并校验完成',
      created_at: '2026-11-23T10:04:00Z',
      cursor: 12,
    }

    const unreadSet = new Set([scopeKey('agent-1', 's-err'), scopeKey('agent-1', 's-ready'), scopeKey('agent-1', 's-run')])
    const items = buildActionInboxItems({
      sessions: [sApproval, sQuestion, sError, sStaleSleptError, sReady, sRunning],
      agents: { 'agent-1': readyAgent },
      approvals: { 'ap-1': approval },
      messages: { [scopeKey('agent-1', 's-q')]: { 'm-q': qMsg } },
      notifications: { 'n-err': errorNotice, 'n-ready': readyNotice },
      isUnread: (k) => unreadSet.has(k),
    })

    expect(items.map((i) => i.kind)).toEqual(['approval', 'question', 'error', 'ready'])
    expect(items.some((i) => i.sessionId === 's-slept')).toBe(false)
    expect(items[0].canApproveInline).toBe(true)
    expect(items[1].questionMessage?.id).toBe('m-q')
    expect(items[2].summary).toContain('编译阶段依赖拉取超时')
    expect(items[3].summary).toContain('6 屏设计稿')
    expect(items[3].canQuickReply).toBe(true)
    expect(countUrgentInboxItems(items)).toBe(3)
  })

  it('skips async questions that already have a subsequent user reply', () => {
    const sQuestion = makeSession({ id: 's-q', title: '已回答会话' })
    const key = scopeKey('agent-1', 's-q')
    const qMsg: Message = {
      id: 'm-1',
      agent_id: 'agent-1',
      session_id: 's-q',
      role: 'assistant',
      kind: 'message',
      text: '问一个问题',
      attachments: [],
      created_at: '2026-11-23T10:00:00Z',
      command_id: null,
      tool: null,
      delivery: 'async',
      questions: [{ title: '确认继续？', options: ['是', '否'] }],
    }
    const replyMsg: Message = {
      id: 'm-2',
      agent_id: 'agent-1',
      session_id: 's-q',
      role: 'user',
      kind: 'message',
      text: '是',
      attachments: [],
      created_at: '2026-11-23T10:01:00Z',
      command_id: 'c-1',
      tool: null,
    }

    const items = buildActionInboxItems({
      sessions: [sQuestion],
      agents: { 'agent-1': readyAgent },
      approvals: {},
      messages: { [key]: { 'm-1': qMsg, 'm-2': replyMsg } },
      notifications: {},
      isUnread: () => false,
    })

    expect(items).toEqual([])
  })

  it('ignores stale :live: async questions once native history marks them answered or session resumes running', () => {
    const sIdle = makeSession({ id: 's-agy', title: '监控Agent', status: 'idle' })
    const key = scopeKey('agent-1', 's-agy')
    const questions = [
      { title: '将插件从 Alloy 切换为 Grafana Beyla 后，现有 alloy 插件项如何处理?', options: ['A', 'B'] },
      { title: '本次改造范围按哪种节奏推进?', options: ['节奏1', '节奏2'] },
    ]
    const nativeAnswered: Message = {
      id: 'step-42',
      agent_id: 'agent-1',
      session_id: 's-agy',
      role: 'assistant',
      kind: 'message',
      text: '将插件从 Alloy 切换为 Grafana Beyla 后，现有 alloy 插件项如何处理?',
      attachments: [],
      created_at: '2026-11-24T02:55:00Z',
      command_id: null,
      tool: null,
      delivery: 'async',
      answered: true,
      questions,
    }
    const staleLiveCopy: Message = {
      ...nativeAnswered,
      id: 'antigravity:s-agy:live:7',
      created_at: '2026-11-24T02:55:03Z',
      answered: false,
    }

    // Even when the stale :live: copy has a newer timestamp and answered:false, deduplication clears it.
    expect(
      buildActionInboxItems({
        sessions: [sIdle],
        agents: { 'agent-1': readyAgent },
        approvals: {},
        messages: { [key]: { [nativeAnswered.id]: nativeAnswered, [staleLiveCopy.id]: staleLiveCopy } },
        notifications: {},
        isUnread: () => false,
      }),
    ).toEqual([])

    // Even with only the :live: copy present, an accepted answer command or running session or later tool activity clears it.
    expect(
      buildActionInboxItems({
        sessions: [makeSession({ id: 's-agy', title: '监控Agent', status: 'running' })],
        agents: { 'agent-1': readyAgent },
        approvals: {},
        messages: { [key]: { [staleLiveCopy.id]: staleLiveCopy } },
        notifications: {},
        isUnread: () => false,
      }),
    ).toEqual([])

    expect(
      buildActionInboxItems({
        sessions: [sIdle],
        agents: { 'agent-1': readyAgent },
        approvals: {},
        messages: { [key]: { [staleLiveCopy.id]: staleLiveCopy } },
        commands: {
          [`${key}::async-answer:step-42`]: {
            id: 'async-answer:step-42',
            agent_id: 'agent-1',
            session_id: 's-agy',
            action: 'send',
            target_id: 'step-42',
            text: `${questions[0].title}\nA\n\n${questions[1].title}\n节奏1`,
            attachments: [],
            state: 'completed',
            created_at: '2026-11-24T02:55:10Z',
            error: null,
          },
        },
        notifications: {},
        isUnread: () => false,
      }),
    ).toEqual([])

    expect(
      buildActionInboxItems({
        sessions: [sIdle],
        agents: { 'agent-1': readyAgent },
        approvals: {},
        messages: {
          [key]: {
            [staleLiveCopy.id]: staleLiveCopy,
            'step-43': {
              id: 'step-43',
              agent_id: 'agent-1',
              session_id: 's-agy',
              role: 'tool',
              kind: 'tool',
              text: 'Search all alloy references',
              attachments: [],
              created_at: '2026-11-24T02:55:20Z',
              command_id: null,
              tool: { name: 'search', status: 'completed' },
            },
          },
        },
        notifications: {},
        isUnread: () => false,
      }),
    ).toEqual([])
  })

  it('never renders a ready card for silent_in_app completions or stale resolved approval notices', () => {
    const sDelegated = makeSession({ id: 's-del', title: 'Agent 委派子会话', status: 'idle' })
    const sApproved = makeSession({ id: 's-ap-done', title: '已批准的委派会话', status: 'idle' })
    const keyDel = scopeKey('agent-1', 's-del')
    const keyAp = scopeKey('agent-1', 's-ap-done')

    const silentNotice: EventNotification = {
      key: 'n-silent',
      agent_id: 'agent-1',
      session_id: 's-del',
      kind: 'task_completed',
      title: '会话已完成',
      message: 'Agent 委派子会话 · 会话已完成',
      created_at: '2026-12-08T02:00:00Z',
      cursor: 20,
      silent_in_app: true,
    }
    const staleApprovalNotice: EventNotification = {
      key: 'n-ap',
      agent_id: 'agent-1',
      session_id: 's-ap-done',
      kind: 'approval_pending',
      title: '操作等待审批',
      message: '已批准的委派会话 · 操作等待审批',
      created_at: '2026-12-08T01:55:00Z',
      cursor: 19,
    }

    const items = buildActionInboxItems({
      sessions: [sDelegated, sApproved],
      agents: { 'agent-1': readyAgent },
      approvals: {},
      messages: {},
      notifications: { 'n-silent': silentNotice, 'n-ap': staleApprovalNotice },
      isUnread: (k) => k === keyDel || k === keyAp,
    })

    expect(items).toEqual([])
  })

  it('excludes all Noosphere managed-workspace and bound steward sessions from Action Inbox', () => {
    const lifeChat = makeSession({
      id: 's-life-dinner',
      title: '今晚吃什么',
      workspace: '/home/fixture/.astrorder/noosphere-realms/life',
      status: 'idle',
    })
    const legacyBoundChat = makeSession({
      id: 's-work-legacy',
      title: '识海',
      workspace: '/home/fixture/workspace/glgc/pm',
      status: 'idle',
    })
    const ordinaryCodeChat = makeSession({
      id: 's-code',
      title: '修复登录鉴权',
      workspace: '/home/fixture/workspace/astrorder',
      status: 'idle',
    })

    const notices: Record<string, EventNotification> = {
      'n-1': {
        key: 'n-1',
        agent_id: 'agent-1',
        session_id: 's-life-dinner',
        kind: 'task_completed',
        title: '会话已完成',
        message: '今晚吃什么 · 会话已完成',
        created_at: '2026-12-08T13:45:00Z',
        cursor: 31,
      },
      'n-2': {
        key: 'n-2',
        agent_id: 'agent-1',
        session_id: 's-work-legacy',
        kind: 'task_completed',
        title: '会话已完成',
        message: '识海 · 会话已完成',
        created_at: '2026-12-08T13:44:00Z',
        cursor: 30,
      },
      'n-3': {
        key: 'n-3',
        agent_id: 'agent-1',
        session_id: 's-code',
        kind: 'task_completed',
        title: '会话已完成',
        message: '修复登录鉴权 · 会话已完成',
        created_at: '2026-12-08T13:43:00Z',
        cursor: 29,
      },
    }

    const items = buildActionInboxItems({
      sessions: [lifeChat, legacyBoundChat, ordinaryCodeChat],
      agents: { 'agent-1': readyAgent },
      approvals: {},
      messages: {},
      notifications: notices,
      isUnread: () => true,
      excludedSessionKeys: new Set([scopeKey('agent-1', 's-work-legacy')]),
      excludedWorkspaces: new Set(['/home/fixture/workspace/glgc/pm']),
    })

    expect(items.map((i) => i.sessionId)).toEqual(['s-code'])
  })

  it('never lets broad or ordinary excludedWorkspaces silence non-Noosphere sessions', () => {
    const ordinaryCodeChat = makeSession({
      id: 's-code',
      title: '修复登录鉴权',
      workspace: '/home/fixture/workspace/astrorder',
      status: 'idle',
    })
    const siblingInBoundRepo = makeSession({
      id: 's-pm-normal',
      title: '普通项目开发会话',
      workspace: '/home/fixture/workspace/glgc/pm',
      status: 'idle',
    })
    const realmSession = makeSession({
      id: 's-realm-work',
      title: '工作域日常',
      workspace: '/home/fixture/.astrorder/noosphere-realms/work',
      status: 'idle',
    })

    const makeNotice = (id: string, cursor: number): EventNotification => ({
      key: `n-${id}`,
      agent_id: 'agent-1',
      session_id: id,
      kind: 'task_completed',
      title: '会话已完成',
      message: `${id} · 会话已完成`,
      created_at: `2026-12-09T10:0${cursor}:00Z`,
      cursor,
    })

    const items = buildActionInboxItems({
      sessions: [ordinaryCodeChat, siblingInBoundRepo, realmSession],
      agents: { 'agent-1': readyAgent },
      approvals: {},
      messages: {},
      notifications: {
        'n-s-code': makeNotice('s-code', 1),
        'n-s-pm-normal': makeNotice('s-pm-normal', 2),
        'n-s-realm-work': makeNotice('s-realm-work', 3),
      },
      isUnread: () => true,
      excludedWorkspaces: new Set(['/', '/home/fixture', '/home/fixture/workspace/glgc/pm']),
    })

    expect(items.map((i) => i.sessionId)).toEqual(['s-pm-normal', 's-code'])
  })

  it('excludes archived sessions from all Action Inbox categories', () => {
    const archivedApproval = makeSession({
      id: 's-arch-app',
      title: '归档待审批',
      status: 'waiting_approval',
      archived: true,
      archived_at: '2026-12-09T11:00:00Z',
    })
    const archivedReady = makeSession({
      id: 's-arch-ready',
      title: '归档已完成',
      status: 'idle',
      archived: true,
      archived_at: '2026-12-09T11:00:00Z',
    })
    const activeReady = makeSession({
      id: 's-active-ready',
      title: '活跃已完成',
      status: 'idle',
    })

    const items = buildActionInboxItems({
      sessions: [archivedApproval, archivedReady, activeReady],
      agents: { 'agent-1': readyAgent },
      approvals: {
        'ap-arch': {
          id: 'ap-arch',
          agent_id: 'agent-1',
          session_id: 's-arch-app',
          title: '旧审批',
          detail: 'cmd',
          state: 'pending',
          target_id: 'ap-arch',
          data: {},
        },
      },
      messages: {},
      notifications: {
        'n-arch': {
          key: 'n-arch',
          agent_id: 'agent-1',
          session_id: 's-arch-ready',
          kind: 'task_completed',
          title: '会话已完成',
          message: '归档已完成 · 会话已完成',
          created_at: '2026-12-09T10:00:00Z',
          cursor: 10,
        },
        'n-active': {
          key: 'n-active',
          agent_id: 'agent-1',
          session_id: 's-active-ready',
          kind: 'task_completed',
          title: '会话已完成',
          message: '活跃已完成 · 会话已完成',
          created_at: '2026-12-09T10:01:00Z',
          cursor: 11,
        },
      },
      isUnread: () => true,
    })

    expect(items.map((i) => i.sessionId)).toEqual(['s-active-ready'])
  })
})
