import { Suspense, lazy, type ComponentProps } from 'react'
import { IconSparkles } from '@tabler/icons-react'
import { defineAstrorderPlugin, type AstrorderPluginContext } from '@astrorder/sdk'
import { workbenchIcons } from '@astrorder/workspace-bridge'

const LazyNoospherePage = lazy(() =>
  import('../../../../frontend/src/features/noosphere/NoospherePage').then((m) => ({
    default: m.NoospherePage,
  })),
)

function NoospherePageRoute(props: ComponentProps<typeof LazyNoospherePage>) {
  return (
    <Suspense fallback={<div style={{ padding: 24, fontSize: 13, opacity: 0.6 }}>正在唤醒识海…</div>}>
      <LazyNoospherePage {...props} />
    </Suspense>
  )
}

export function activate(ctx: AstrorderPluginContext): void {
  ctx.registerPage({
    id: 'noosphere',
    title: '识海',
    navLabel: '识海',
    mobileLabel: '识海',
    mobileHeaderTitle: '识海',
    mobileHeaderAriaLabel: '识海，打开会话列表',
    icon: workbenchIcons.NoosphereIcon,
    mobileIcon: IconSparkles,
    path: '/noosphere',
    mobilePath: '/mobile/noosphere',
    order: 30,
    hideInOfficeMode: false,
    hasSecondaryPanel: false,
    showInSidebar: true,
    showInMobileApps: true,
    mobileLayout: 'office',
    component: NoospherePageRoute,
    command: {
      id: 'route:noosphere',
      title: '识海（个人认知中枢与脉络）',
      subtitle: '/noosphere',
      to: '/noosphere',
      keywords: 'noosphere mind capsule 识海 脉络 图谱 星图 原则 记忆 推演 胶囊',
      icon: IconSparkles,
    },
  })
}

export function deactivate(): void {}

export default defineAstrorderPlugin({ activate, deactivate })
