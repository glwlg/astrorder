import type { SkeuoIconName } from '../../components/SkeuoIcon'

const VALID_SKEUO_ICONS = new Set<string>([
  'web-sentinel',
  'git-branch',
  'channels',
  'xshell-bridge',
  'inbox',
  'meetings',
  'learning',
  'folder',
  'plug',
  'bot',
  'brain',
  'globe',
  'terminal',
  'tasks',
  'bell',
  'lightning',
  'noosphere',
  'approval-strict',
  'approval-auto',
])

export function resolveConnectorIcon(connectorId?: string, iconHint?: string): SkeuoIconName {
  if (iconHint && VALID_SKEUO_ICONS.has(iconHint)) {
    return iconHint as SkeuoIconName
  }
  const key = (connectorId || '').trim().toLowerCase()
  switch (key) {
    case 'web_sentinel':
    case 'oa_sentinel':
      return 'web-sentinel'
    case 'gitlab_ci':
    case 'gitlab':
      return 'git-branch'
    case 'im_bridge':
    case 'im':
    case 'channels':
      return 'channels'
    case 'bastion_ssh':
    case 'ssh':
    case 'xshell':
      return 'xshell-bridge'
    case 'todos':
    case 'personal_todos':
    case 'todo':
      return 'inbox'
    case 'meetings':
    case 'meeting':
      return 'meetings'
    case 'learning_radar':
    case 'learning':
      return 'learning'
    case 'workspace_watch':
    case 'file_sentinel':
    case 'workspace':
      return 'folder'
    case 'session_approval':
    case 'session_error':
      return 'bot'
    default:
      return 'plug'
  }
}

export function fallbackSourceLabel(source?: string): string {
  const key = (source || '').trim().toLowerCase()
  switch (key) {
    case 'web_sentinel':
      return '网页哨兵'
    case 'oa_sentinel':
      return '审批哨兵'
    case 'gitlab_ci':
      return 'GitLab CI'
    case 'im_bridge':
      return '消息通道'
    case 'bastion_ssh':
      return '堡垒机 SSH'
    case 'todos':
      return '待办收件箱'
    case 'meetings':
      return '会议纪要'
    case 'learning_radar':
      return '学习雷达'
    case 'workspace_watch':
      return '目录哨兵'
    case 'session_approval':
      return '会话审批'
    case 'session_error':
      return '会话异常'
    case 'manual':
      return '手动提交'
    default:
      return source?.trim() || '外部工具'
  }
}

export function isSafeHttpOrRelativeUrl(raw?: string | null): boolean {
  if (!raw) return false
  const trimmed = raw.trim()
  return /^https?:\/\//i.test(trimmed) || trimmed.startsWith('/')
}
