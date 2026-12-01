import {
  defineAstrorderPlugin,
  type AstrorderPluginContext,
  type PluginPanelContext,
  type ViewerContext,
} from '@astrorder/sdk'
import {
  createImBridgeApi,
  IM_BRIDGE_MEDIA_TYPE,
  IM_BRIDGE_PANEL_ID,
  IM_BRIDGE_PLUGIN_ID,
} from './api'
import { ChannelHubIcon } from './icons'
import { ImBridgePage } from './ImBridgePage'
import { ImBridgeSidecarPanel } from './ImBridgeSidecarPanel'
import './imbridge.css'

export function activate(ctx: AstrorderPluginContext): void {
  const api = createImBridgeApi(ctx)

  const BoundPage = () => <ImBridgePage ctx={ctx} api={api} />
  const BoundSettings = () => <ImBridgePage ctx={ctx} api={api} embedded />
  const BoundSidecarPanel = (props: PluginPanelContext | ViewerContext) => (
    <ImBridgeSidecarPanel ctx={ctx} api={api} session={props.session} />
  )

  ctx.registerPage({
    id: 'imBridge',
    title: '消息通道',
    navLabel: '通道',
    mobileLabel: '通道',
    mobileHeaderTitle: '消息通道',
    icon: ChannelHubIcon,
    mobileIcon: ChannelHubIcon,
    path: '/im-bridge',
    routePaths: ['/im-bridge', '/im-bridge/*'],
    order: 93,
    hasSecondaryPanel: false,
    showInSidebar: true,
    showInMobileApps: true,
    component: BoundPage,
    command: {
      id: 'route:im-bridge',
      title: '消息通道',
      subtitle: '/im-bridge · 微信（官方 iLink Bot）、钉钉与 Telegram 通道及二维码直推',
      to: '/im-bridge',
      keywords: 'im wechat 微信 ilink dingtalk 钉钉 telegram tg 二维码 qrcode 小游戏 推送 通道',
      icon: ChannelHubIcon,
    },
  })

  ctx.registerViewer({
    id: IM_BRIDGE_PLUGIN_ID,
    title: '消息通道',
    description: '快捷推送二维码/图片到微信、钉钉或 Telegram 并查看通道在线态',
    version: ctx.version,
    category: 'workspace',
    badgeLabel: '[消息通道]',
    tabColor: '#0ca678',
    icon: ChannelHubIcon,
    mimeTypes: [IM_BRIDGE_MEDIA_TYPE],
    supports: (artifact) =>
      artifact.mediaType === IM_BRIDGE_MEDIA_TYPE || artifact.id.startsWith('im-bridge:')
        ? 100
        : 0,
    component: BoundSidecarPanel,
    capabilities: { canEdit: false },
  })

  ctx.registerSlot({
    settingsTitle: '微信 / 钉钉 / Telegram 消息通道配置',
    settingsButtonLabel: '通道配置',
    settingsComponent: BoundSettings,
    welcomeMenuItems: [
      {
        id: 'im-bridge-entry',
        label: '消息通道（微信/钉钉/TG）',
        shortcut: 'IM',
        icon: ChannelHubIcon,
        iconColor: '#0ca678',
        onClick: (session) => {
          ctx.api.openPluginPanel(IM_BRIDGE_PANEL_ID, {
            title: '消息通道',
            mediaType: IM_BRIDGE_MEDIA_TYPE,
            sessionId: session.id,
            agentId: session.agent_id,
            workspacePath: session.workspace || undefined,
            connectionId: session.connection_id || undefined,
          })
        },
      },
    ],
    panels: {
      [IM_BRIDGE_PANEL_ID]: {
        title: '消息通道',
        badgeLabel: '[消息通道]',
        tabColor: '#0ca678',
        mediaType: IM_BRIDGE_MEDIA_TYPE,
        component: BoundSidecarPanel,
      },
    },
  })
}

export function deactivate(): void {
  // Registrations are automatically released via ctx.subscriptions.
}

export default defineAstrorderPlugin({
  activate,
  deactivate,
})
