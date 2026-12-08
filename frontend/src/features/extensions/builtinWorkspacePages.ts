import { createElement, lazy, Suspense, type ComponentType } from 'react'
import { Route, Routes } from 'react-router-dom'
import {
  IconArchive,
  IconChartBar,
  IconCompass,
  IconDatabase,
  IconId,
  IconLayoutGrid,
  IconMicrophone,
  IconNotebook,
  IconSparkles,
  IconUsers,
} from '@tabler/icons-react'
import {
  ChartLineUpIcon,
  CompassIcon,
  HardDrivesIcon,
  IdentificationCardIcon,
  MicrophoneIcon,
  NoosphereIcon,
  NotebookIcon,
  SquaresFourIcon,
  UsersThreeIcon,
} from '../../components/workbenchIcons'
import {
  WORKSPACE_AGENT_ACCOUNTS_PLUGIN_ID,
  WORKSPACE_ANALYTICS_GATEWAY_PLUGIN_ID,
  WORKSPACE_BACKUPS_PLUGIN_ID,
  WORKSPACE_DIGEST_PLUGIN_ID,
  WORKSPACE_GROUPS_PLUGIN_ID,
  WORKSPACE_LEARNING_RADAR_PLUGIN_ID,
  WORKSPACE_MEETINGS_PLUGIN_ID,
  WORKSPACE_MONITOR_PLUGIN_ID,
  WORKSPACE_NOOSPHERE_PLUGIN_ID,
} from '../plugins/builtinPlugins'
import { extensionRegistry } from './extensionRegistry'
import type {
  Disposable,
  ExtensionPageComponent,
  ExtensionPageComponentProps,
  ExtensionPageRegistration,
} from './types'

function lazyPage<TModule extends Record<string, unknown>>(
  loader: () => Promise<TModule>,
  exportName: keyof TModule,
): ExtensionPageComponent {
  return lazy(() =>
    loader().then((mod) => ({
      default: mod[exportName] as ComponentType<ExtensionPageComponentProps>,
    })),
  )
}

function createTestAgentAccountsPage(): ExtensionPageComponent {
  const LazyLayout = lazyPage(() => import('../agentAccounts/AgentAccountsLayout'), 'AgentAccountsLayout')
  const LazyAgy = lazyPage(() => import('../agentAccounts/AgyAccountsPage'), 'AgyAccountsPage')
  const LazyCodex = lazyPage(() => import('../agentAccounts/AgyAccountsPage'), 'CodexAccountsPage')
  const LazyGrok = lazyPage(() => import('../agentAccounts/AgyAccountsPage'), 'GrokAccountsPage')
  const LazyUnavailable = lazyPage(
    () => import('../agentAccounts/UnavailablePlatformPage'),
    'UnavailablePlatformPage',
  )
  return function TestAgentAccountsRoutedPage() {
    return createElement(
      Suspense,
      { fallback: null },
      createElement(
        Routes,
        null,
        createElement(
          Route,
          { element: createElement(LazyLayout) },
          createElement(Route, { index: true, element: createElement(LazyAgy) }),
          createElement(Route, { path: 'codex', element: createElement(LazyCodex) }),
          createElement(Route, { path: 'grok', element: createElement(LazyGrok) }),
          createElement(Route, { path: 'hermes', element: createElement(LazyUnavailable, { kind: 'hermes' } as ExtensionPageComponentProps) }),
        ),
      ),
    )
  }
}

// In production builds, all 9 workspace pages are delivered exclusively as
// official hot-loaded ESM plugins (`plugins/official/workspace-*`). Guarding
// the array with `import.meta.env.MODE === 'test'` guarantees Vite eliminates
// all 9 page chunks from `frontend/dist` and `desktop-wails/assets/app`.
export const BUILTIN_WORKSPACE_PAGES: readonly ExtensionPageRegistration[] =
  import.meta.env.MODE === 'test'
    ? [
  {
    pluginId: WORKSPACE_NOOSPHERE_PLUGIN_ID,
    id: 'noosphere',
    title: '识海',
    navLabel: '识海',
    mobileLabel: '识海',
    mobileHeaderTitle: '识海',
    mobileHeaderAriaLabel: '识海，打开会话列表',
    icon: NoosphereIcon,
    mobileIcon: IconSparkles,
    path: '/noosphere',
    mobilePath: '/mobile/noosphere',
    order: 30,
    hideInOfficeMode: false,
    hasSecondaryPanel: false,
    showInSidebar: true,
    showInMobileApps: true,
    mobileLayout: 'office',
    component: lazyPage(() => import('../noosphere/NoospherePage'), 'NoospherePage'),
    command: {
      id: 'route:noosphere',
      title: '识海（个人认知中枢与脉络）',
      subtitle: '/noosphere',
      to: '/noosphere',
      keywords: 'noosphere mind capsule 识海 脉络 图谱 星图 原则 记忆 推演 胶囊',
      icon: IconSparkles,
    },
    source: 'builtin',
  },
  {
    pluginId: WORKSPACE_MONITOR_PLUGIN_ID,
    id: 'monitor',
    title: '矩阵',
    navLabel: '矩阵',
    icon: SquaresFourIcon,
    mobileIcon: IconLayoutGrid,
    path: '/monitor',
    order: 40,
    hideInOfficeMode: true,
    hasSecondaryPanel: true,
    showInSidebar: true,
    showInMobileApps: false,
    component: lazyPage(() => import('../monitor/MonitorPage'), 'MonitorPage'),
    command: {
      id: 'route:matrix',
      title: '矩阵（多会话网格）',
      subtitle: '/monitor',
      to: '/monitor',
      keywords: 'matrix monitor 矩阵 监控室 多窗',
      icon: IconLayoutGrid,
    },
    source: 'builtin',
  },
  {
    pluginId: WORKSPACE_GROUPS_PLUGIN_ID,
    id: 'groups',
    title: '群聊协作',
    navLabel: '群聊',
    mobileLabel: '群聊',
    mobileHeaderTitle: '群聊',
    mobileHeaderAriaLabel: '群聊列表',
    icon: UsersThreeIcon,
    mobileIcon: IconUsers,
    path: '/groups',
    routePaths: ['/groups', '/groups/:groupId'],
    mobilePath: '/mobile/groups',
    order: 50,
    hideInOfficeMode: false,
    hasSecondaryPanel: true,
    showInSidebar: true,
    showInMobileApps: true,
    mobileLayout: 'custom',
    component: lazyPage(() => import('../chat/GroupsPage'), 'GroupsPage'),
    command: {
      id: 'route:groups',
      title: '群聊协作',
      subtitle: '/groups',
      to: '/groups',
      keywords: 'groups chat 群聊 接力',
      icon: IconUsers,
    },
    source: 'builtin',
  },
  {
    pluginId: WORKSPACE_ANALYTICS_GATEWAY_PLUGIN_ID,
    id: 'analytics',
    title: '用量统计',
    navLabel: '统计',
    mobileLabel: '用量统计',
    mobileHeaderTitle: '用量统计',
    mobileHeaderAriaLabel: '用量统计，打开会话列表',
    icon: ChartLineUpIcon,
    mobileIcon: IconChartBar,
    path: '/analytics',
    mobilePath: '/mobile/analytics',
    order: 60,
    hideInOfficeMode: true,
    hasSecondaryPanel: false,
    showInSidebar: true,
    showInMobileApps: true,
    mobileLayout: 'module',
    component: lazyPage(() => import('../analytics/AnalyticsPage'), 'AnalyticsPage'),
    command: {
      id: 'route:analytics',
      title: '用量统计',
      subtitle: '/analytics',
      to: '/analytics',
      keywords: 'analytics usage token 统计',
      icon: IconChartBar,
    },
    source: 'builtin',
  },
  {
    pluginId: WORKSPACE_BACKUPS_PLUGIN_ID,
    id: 'backups',
    title: '备份同步',
    navLabel: '备份',
    mobileLabel: '备份同步',
    mobileHeaderTitle: '备份同步',
    mobileHeaderAriaLabel: '备份同步，打开会话列表',
    icon: HardDrivesIcon,
    mobileIcon: IconArchive,
    path: '/backups',
    mobilePath: '/mobile/backups',
    order: 70,
    hideInOfficeMode: false,
    hasSecondaryPanel: false,
    showInSidebar: true,
    showInMobileApps: true,
    mobileLayout: 'module',
    component: lazyPage(() => import('../backups/BackupsPage'), 'BackupsPage'),
    command: {
      id: 'route:backups',
      title: '文件与目录备份',
      subtitle: '/backups',
      to: '/backups',
      keywords: 'backups 备份 快照',
      icon: IconDatabase,
    },
    source: 'builtin',
  },
  {
    pluginId: WORKSPACE_AGENT_ACCOUNTS_PLUGIN_ID,
    id: 'agentAccounts',
    title: 'Agent 账号管理',
    navLabel: '账号',
    icon: IdentificationCardIcon,
    mobileIcon: IconId,
    path: '/agent-accounts',
    routePaths: ['/agent-accounts', '/agent-accounts/*'],
    order: 80,
    hideInOfficeMode: true,
    hasSecondaryPanel: false,
    showInSidebar: true,
    showInMobileApps: false,
    component: createTestAgentAccountsPage(),
    command: {
      id: 'route:accounts',
      title: 'Agent 账号管理',
      subtitle: '/agent-accounts',
      to: '/agent-accounts',
      keywords: 'accounts quota 账号 额度',
      icon: IconId,
    },
    source: 'builtin',
  },
  {
    pluginId: WORKSPACE_DIGEST_PLUGIN_ID,
    id: 'digest',
    title: '工作复盘与周报',
    navLabel: '复盘',
    mobileLabel: '复盘',
    mobileHeaderTitle: '复盘',
    mobileHeaderAriaLabel: '工作复盘，打开会话列表',
    icon: NotebookIcon,
    mobileIcon: IconNotebook,
    path: '/digest',
    mobilePath: '/mobile/digest',
    order: 90,
    hideInOfficeMode: false,
    hasSecondaryPanel: false,
    showInSidebar: true,
    showInMobileApps: true,
    mobileLayout: 'office',
    component: lazyPage(() => import('../digest/DigestPage'), 'DigestPage'),
    command: {
      id: 'route:digest',
      title: '工作复盘与周报',
      subtitle: '/digest',
      to: '/digest',
      keywords: 'digest report weekly 复盘 周报 日报 总结',
      icon: IconNotebook,
    },
    source: 'builtin',
  },
  {
    pluginId: WORKSPACE_MEETINGS_PLUGIN_ID,
    id: 'meetings',
    title: '会议纪要与录音',
    navLabel: '会议',
    mobileLabel: '会议',
    mobileHeaderTitle: '会议',
    mobileHeaderAriaLabel: '会议记录，打开会话列表',
    icon: MicrophoneIcon,
    mobileIcon: IconMicrophone,
    path: '/meetings',
    mobilePath: '/mobile/meetings',
    order: 100,
    hideInOfficeMode: false,
    hasSecondaryPanel: false,
    showInSidebar: true,
    showInMobileApps: true,
    mobileLayout: 'office',
    component: lazyPage(() => import('../meetings/MeetingsPage'), 'MeetingsPage'),
    command: {
      id: 'route:meetings',
      title: '会议纪要与录音',
      subtitle: '/meetings',
      to: '/meetings',
      keywords: 'meetings audio minutes 会议 录音 纪要 行动项',
      icon: IconMicrophone,
    },
    source: 'builtin',
  },
  {
    pluginId: WORKSPACE_LEARNING_RADAR_PLUGIN_ID,
    id: 'learning',
    title: '成长雷达',
    navLabel: '成长',
    mobileLabel: '成长雷达',
    mobileHeaderTitle: '成长雷达',
    mobileHeaderAriaLabel: '成长雷达，打开会话列表',
    icon: CompassIcon,
    mobileIcon: IconCompass,
    path: '/learning',
    mobilePath: '/mobile/learning',
    order: 110,
    hideInOfficeMode: false,
    hasSecondaryPanel: false,
    showInSidebar: true,
    showInMobileApps: true,
    mobileLayout: 'custom',
    component: lazyPage(() => import('../learning/LearningRadarPage'), 'LearningRadarPage'),
    command: [
      {
        id: 'route:learning',
        title: '成长雷达（知识盲区与导师伴学）',
        subtitle: '/learning',
        to: '/learning',
        keywords: 'learning radar mentor study 成长 雷达 学习 盲区 导师',
        icon: IconCompass,
      },
      {
        id: 'route:learning-review',
        title: '成长雷达 · 间隔复习队列',
        subtitle: '/learning?tab=review',
        to: '/learning?tab=review',
        keywords: 'learning review leitner 间隔 复习 记忆 刷卡',
        icon: IconCompass,
      },
    ],
    source: 'builtin',
  },
]
    : []

export function registerBuiltinWorkspacePages(): Disposable[] {
  if (import.meta.env.MODE !== 'test') {
    return []
  }
  const disposables: Disposable[] = []
  for (const page of BUILTIN_WORKSPACE_PAGES) {
    if (!extensionRegistry.getPageById(page.pluginId, page.id)) {
      disposables.push(extensionRegistry.registerPage(page))
    }
  }
  return disposables
}
