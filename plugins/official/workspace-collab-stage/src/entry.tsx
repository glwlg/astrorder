import { Suspense, lazy, type ComponentProps } from 'react'
import { IconDeviceDesktop } from '@tabler/icons-react'
import { defineAstrorderPlugin, type AstrorderPluginContext } from '@astrorder/sdk'
import { workbenchIcons } from '@astrorder/workspace-bridge'

const LazyStudioFloorPage = lazy(() =>
  import('../../../../frontend/src/features/studio/StudioFloorPage').then((m) => ({
    default: m.StudioFloorPage,
  })),
)

function StudioFloorRoute(props: ComponentProps<typeof LazyStudioFloorPage>) {
  return (
    <Suspense fallback={<div style={{ padding: 24, fontSize: 13, opacity: 0.6 }}>正在加载工位大厅…</div>}>
      <LazyStudioFloorPage {...props} />
    </Suspense>
  )
}

export function activate(ctx: AstrorderPluginContext): void {
  ctx.registerPage({
    id: 'studio',
    title: '工位大厅',
    navLabel: '工位',
    icon: workbenchIcons.DesktopIcon,
    mobileIcon: IconDeviceDesktop,
    path: '/studio',
    order: 42,
    hideInOfficeMode: false,
    hasSecondaryPanel: false,
    showInSidebar: true,
    showInMobileApps: false,
    component: StudioFloorRoute,
    command: {
      id: 'route:studio',
      title: '工位大厅（全会话 Live2D 工位实景）',
      subtitle: '/studio',
      to: '/studio',
      keywords: 'studio floor desk stage collab robot avatar 工位 大厅 小剧场 人偶 子代理 茶水间',
      icon: IconDeviceDesktop,
    },
  })
}

export function deactivate(): void {}

export default defineAstrorderPlugin({ activate, deactivate })
