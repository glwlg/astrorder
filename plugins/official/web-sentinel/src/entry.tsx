import { defineAstrorderPlugin, type AstrorderPluginContext } from '@astrorder/sdk'
import { createWebSentinelApi } from './api'
import { SentinelRadarIcon } from './icons'
import { WebSentinelPage } from './WebSentinelPage'
import './websentinel.css'

export function activate(ctx: AstrorderPluginContext): void {
  const api = createWebSentinelApi(ctx)

  const BoundPage = () => <WebSentinelPage ctx={ctx} api={api} />
  const BoundSettings = () => <WebSentinelPage ctx={ctx} api={api} embedded />

  ctx.registerPage({
    id: 'webSentinel',
    title: '网页哨兵',
    navLabel: '哨兵',
    mobileLabel: '网页哨兵',
    mobileHeaderTitle: '网页哨兵',
    icon: SentinelRadarIcon,
    mobileIcon: SentinelRadarIcon,
    path: '/web-sentinel',
    routePaths: ['/web-sentinel', '/web-sentinel/*'],
    order: 94,
    hasSecondaryPanel: false,
    showInSidebar: true,
    showInMobileApps: true,
    component: BoundPage,
    command: {
      id: 'route:web-sentinel',
      title: '网页哨兵',
      subtitle: '/web-sentinel · Chrome/Edge 网页元素变更监控、OA 审批捕获与 Agent 触发',
      to: '/web-sentinel',
      keywords: 'web sentinel 网页 哨兵 插件 chrome edge oa 审批 监控 变更 webhook',
      icon: SentinelRadarIcon,
    },
  })

  ctx.registerSlot({
    settingsTitle: '网页哨兵 · 浏览器插件配对与事件流',
    settingsButtonLabel: '哨兵配置',
    settingsComponent: BoundSettings,
  })
}

export default defineAstrorderPlugin({ activate })
