import { Suspense, lazy } from 'react'
import {
  defineAstrorderPlugin,
  type AstrorderPluginContext,
  type PluginPanelContext,
  type StatusBarSlotContext,
  type ViewerContext,
} from '@astrorder/sdk'
import { createGitLabApi } from './api'
import {
  GITLAB_CI_PANEL_ID,
  GITLAB_CI_PLUGIN_ID,
  GitLabComposerStatusPill,
  openGitLabCIPanel,
} from './gitlabExtension'
import { GitlabIcon } from './icons'
import {
  notifyGitPushForProject,
  setGitLabDefaultApi,
  textContainsGitPush,
} from './useGitLabCI'
import './gitlabci.css'

const LazyGitLabCIViewer = lazy(() =>
  import('./GitLabCIViewer').then((mod) => ({ default: mod.GitLabCIViewer })),
)

const LazyGitLabSettingsSection = lazy(() =>
  import('./GitLabSettingsSection').then((mod) => ({ default: mod.GitLabSettingsSection })),
)

export function activate(ctx: AstrorderPluginContext): void {
  const api = createGitLabApi(ctx.api.fetch)
  setGitLabDefaultApi(api)

  // Project-level `git push` watcher: starts CI polling automatically after a push
  // in any session belonging to the project, and stops once CI completes.
  const seenPushIds = new Set<string>()
  const resolveSessionProject = (sessionId?: string, agentId?: string) => {
    if (!sessionId) return null
    const sessions = ctx.api.getSessions()
    const match =
      sessions.find((s) => s.id === sessionId && (!agentId || s.agent_id === agentId)) ||
      sessions.find((s) => s.id === sessionId)
    if (!match?.workspace) return null
    return {
      workspace: match.workspace,
      connectionId: match.connection_id,
      sessionId: match.id,
    }
  }

  const extractPushSignalText = (event: { type: string; data?: Record<string, unknown> }): string => {
    const data = event.data
    if (!data || typeof data !== 'object') return ''
    if (event.type === 'message.upsert') {
      const tool = data.tool as Record<string, unknown> | null | undefined
      if (tool && typeof tool === 'object') {
        const args = (tool.args || tool.arguments || tool.input) as Record<string, unknown> | string | undefined
        if (typeof args === 'string') return args
        if (args && typeof args === 'object') {
          const cmd = args.command || args.cmd || args.CommandLine || args.Command
          if (typeof cmd === 'string') return cmd
        }
        const title = tool.title || tool.command || tool.summary
        if (typeof title === 'string') return title
      }
      return ''
    }
    if (event.type === 'task.upsert') {
      const status = typeof data.status === 'string' ? data.status : ''
      if (status && status !== 'running' && status !== 'completed') return ''
      const parts = [data.title, data.summary, data.command].filter((v): v is string => typeof v === 'string')
      return parts.join(' ')
    }
    return ''
  }

  const pushSub = ctx.api.onHostEvent('*', (event) => {
    if (event.type !== 'message.upsert' && event.type !== 'task.upsert') return
    const text = extractPushSignalText(event)
    if (!textContainsGitPush(text)) return
    const data = event.data || {}
    const entityId = typeof data.id === 'string' ? data.id : ''
    if (entityId) {
      if (seenPushIds.has(entityId)) return
      seenPushIds.add(entityId)
      if (seenPushIds.size > 200) {
        const first = seenPushIds.values().next().value
        if (first) seenPushIds.delete(first)
      }
    }
    const sid =
      (typeof event.session_id === 'string' && event.session_id) ||
      (typeof data.session_id === 'string' && data.session_id) ||
      (typeof data.target_id === 'string' && data.target_id) ||
      ''
    const aid =
      (typeof event.agent_id === 'string' && event.agent_id) ||
      (typeof data.agent_id === 'string' && data.agent_id) ||
      ''
    const target = resolveSessionProject(sid, aid)
    if (target) {
      notifyGitPushForProject(target.workspace, target.connectionId, {
        sessionId: target.sessionId,
      })
    }
  })
  ctx.subscriptions.push(pushSub)

  if (typeof window !== 'undefined') {
    const onGitPushed = (ev: Event) => {
      const detail = (ev as CustomEvent<{ workspace?: string; connectionId?: string; sessionId?: string }>).detail
      if (detail?.workspace) {
        notifyGitPushForProject(detail.workspace, detail.connectionId, {
          sessionId: detail.sessionId,
        })
        return
      }
      const active = ctx.api.getActiveSession()
      if (active?.workspace) {
        notifyGitPushForProject(active.workspace, active.connection_id, {
          sessionId: active.id,
        })
      }
    }
    window.addEventListener('astrorder:git-pushed', onGitPushed)
    ctx.subscriptions.push({
      dispose: () => window.removeEventListener('astrorder:git-pushed', onGitPushed),
    })
  }

  const BoundGitLabCIViewer = (props: ViewerContext) => (
    <Suspense fallback={<div style={{ padding: 16, fontSize: 13, opacity: 0.7 }}>正在加载 GitLab CI 视图…</div>}>
      <LazyGitLabCIViewer {...props} ctx={ctx} api={api} />
    </Suspense>
  )

  const BoundGitLabCIPanelAdapter = ({
    artifact,
    session,
    isActive,
    surface,
    onClose,
  }: PluginPanelContext) => (
    <Suspense fallback={<div style={{ padding: 16, fontSize: 13, opacity: 0.7 }}>正在加载 GitLab CI 视图…</div>}>
      <LazyGitLabCIViewer
        ctx={ctx}
        api={api}
        artifact={artifact}
        session={session}
        isActive={isActive}
        surface={surface}
        onClose={onClose}
      />
    </Suspense>
  )

  const BoundGitLabSettingsSection = (props: { embedded?: boolean; onClose?: () => void }) => (
    <Suspense fallback={<div style={{ padding: 12, fontSize: 13, opacity: 0.7 }}>正在加载 GitLab 配置…</div>}>
      <LazyGitLabSettingsSection {...props} ctx={ctx} api={api} />
    </Suspense>
  )

  const BoundStatusBarPill = (props: StatusBarSlotContext) => (
    <GitLabComposerStatusPill {...props} ctx={ctx} api={api} />
  )

  ctx.registerViewer({
    id: GITLAB_CI_PLUGIN_ID,
    title: 'GitLab CI/CD 流水线',
    description: '直连自建或云端 GitLab，查看当前仓库提交后的 CI 流水线、阶段作业与实时日志，支持重试与手动触发',
    version: ctx.version,
    category: 'development',
    badgeLabel: '[GitLab CI]',
    tabColor: '#e24329',
    icon: GitlabIcon,
    mimeTypes: ['application/x-gitlab-ci'],
    supports: (artifact) =>
      artifact.mediaType === 'application/x-gitlab-ci' || artifact.id.startsWith('gitlabci:')
        ? 100
        : 0,
    component: BoundGitLabCIViewer,
    capabilities: {
      canEdit: false,
    },
  })

  ctx.registerSlot({
    settingsTitle: 'GitLab CI / CD 实例配置',
    settingsButtonLabel: '配置实例',
    settingsComponent: BoundGitLabSettingsSection,
    statusBarComponent: BoundStatusBarPill,
    gitMenuItems: [
      {
        id: 'open-gitlab-ci',
        groupLabel: 'CI / CD',
        label: '查看 GitLab CI 流水线...',
        icon: GitlabIcon,
        iconColor: '#e24329',
        requiresWorkspace: true,
        onClick: (session) => openGitLabCIPanel(ctx, session),
      },
    ],
    welcomeMenuItems: [
      {
        id: 'gitlab-ci',
        label: 'GitLab CI 流水线',
        shortcut: 'CI / CD',
        icon: GitlabIcon,
        iconColor: '#e24329',
        requiresWorkspace: true,
        hideInOfficeMode: true,
        onClick: (session) => openGitLabCIPanel(ctx, session),
      },
    ],
    panels: {
      [GITLAB_CI_PANEL_ID]: {
        title: 'GitLab CI',
        badgeLabel: '[GitLab CI]',
        tabColor: '#e24329',
        mediaType: 'application/x-gitlab-ci',
        component: BoundGitLabCIPanelAdapter,
      },
    },
  })
}

export function deactivate(): void {
  // All viewer and slot registrations are automatically released via ctx.subscriptions.
}

export default defineAstrorderPlugin({
  activate,
  deactivate,
})
