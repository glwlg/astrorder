import {
  defineAstrorderPlugin,
  type AstrorderPluginContext,
  type PluginPanelContext,
  type ViewerContext,
} from '@astrorder/sdk'
import {
  COLAB_MEDIA_TYPE,
  COLAB_PANEL_ID,
  COLAB_PLUGIN_ID,
  createColabApi,
} from './api'
import { ColabAuthSettings } from './ColabAuthSettings'
import { ColabDashboardPage } from './ColabDashboardPage'
import { ColabSidecarPanel } from './ColabSidecarPanel'
import { GpuChipIcon } from './icons'
import './colab.css'

export function activate(ctx: AstrorderPluginContext): void {
  const api = createColabApi(ctx)

  const BoundDashboardPage = () => <ColabDashboardPage ctx={ctx} api={api} />
  const BoundSidecarPanel = (props: PluginPanelContext | ViewerContext) => (
    <ColabSidecarPanel ctx={ctx} api={api} session={props.session} />
  )
  const BoundSettingsSection = (props: { embedded?: boolean; onClose?: () => void }) => (
    <ColabAuthSettings ctx={ctx} api={api} overview={null} embedded={props.embedded ?? true} />
  )

  // 1. Dedicated Sidebar Page ("算力台" -> /colab-compute)
  ctx.registerPage({
    id: 'colabCompute',
    title: 'Colab 算力台',
    navLabel: '算力',
    mobileLabel: '算力',
    mobileHeaderTitle: 'Colab 算力台',
    icon: GpuChipIcon,
    mobileIcon: GpuChipIcon,
    path: '/colab-compute',
    routePaths: ['/colab-compute', '/colab-compute/*'],
    order: 92,
    hideInOfficeMode: true,
    hasSecondaryPanel: false,
    showInSidebar: true,
    showInMobileApps: false,
    component: BoundDashboardPage,
    command: {
      id: 'route:colab-compute',
      title: 'Colab 算力台',
      subtitle: '/colab-compute · Google Colab GPU 算力管理与智能抢卡队列',
      to: '/colab-compute',
      keywords: 'colab gpu minimax h3 compute units g4 h100 a100 算力 抢卡',
      icon: GpuChipIcon,
    },
  })

  // 2. Sidecar Artifact Viewer
  ctx.registerViewer({
    id: COLAB_PLUGIN_ID,
    title: 'Colab 算力监控',
    description: '实时查看 Google Colab 活跃 GPU、显存、执行日志、产物同步与一键释放止损',
    version: ctx.version,
    category: 'runtime',
    badgeLabel: '[Colab 算力]',
    tabColor: '#4f46e5',
    icon: GpuChipIcon,
    mimeTypes: [COLAB_MEDIA_TYPE],
    supports: (artifact) =>
      artifact.mediaType === COLAB_MEDIA_TYPE || artifact.id.startsWith('colab:')
        ? 100
        : 0,
    component: BoundSidecarPanel,
    capabilities: { canEdit: false },
  })

  // 3. Welcome Menu Entry, Custom Settings & Sidecar Panel
  ctx.registerSlot({
    settingsTitle: 'Google Colab 账号授权与算力策略',
    settingsButtonLabel: '授权与配置',
    settingsComponent: BoundSettingsSection,
    welcomeMenuItems: [
      {
        id: 'colab-compute-entry',
        label: 'Colab 算力台',
        shortcut: 'GPU',
        icon: GpuChipIcon,
        iconColor: '#4f46e5',
        hideInOfficeMode: true,
        onClick: (session) => {
          ctx.api.openPluginPanel(COLAB_PANEL_ID, {
            title: 'Colab 算力',
            mediaType: COLAB_MEDIA_TYPE,
            sessionId: session.id,
            agentId: session.agent_id,
            workspacePath: session.workspace || undefined,
            connectionId: session.connection_id || undefined,
          })
        },
      },
    ],
    panels: {
      [COLAB_PANEL_ID]: {
        title: 'Colab 算力',
        badgeLabel: '[Colab 算力]',
        tabColor: '#4f46e5',
        mediaType: COLAB_MEDIA_TYPE,
        component: BoundSidecarPanel,
      },
    },
  })
}

export function deactivate(): void {
  // All page, viewer, and slot registrations are automatically released via ctx.subscriptions.
}

export default defineAstrorderPlugin({
  activate,
  deactivate,
})
