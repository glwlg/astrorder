import { createElement, type ComponentType } from 'react'
import {
  IconActivityHeartbeat,
  IconAdjustmentsHorizontal,
  IconArchive,
  IconBell,
  IconBellOff,
  IconBolt,
  IconBook2,
  IconBrain,
  IconBriefcase,
  IconBroadcast,
  IconChartBar,
  IconClock,
  IconCompass,
  IconCopy,
  IconCpu,
  IconDatabase,
  IconDeviceDesktop,
  IconEdit,
  IconFolder,
  IconGitBranch,
  IconGitCompare,
  IconHistory,
  IconHome,
  IconIdBadge2,
  IconInbox,
  IconInfoCircle,
  IconKeyboard,
  IconLayoutGrid,
  IconLayoutSidebarLeftCollapse,
  IconLayoutSidebarLeftExpand,
  IconListCheck,
  IconMessageCircle,
  IconMessages,
  IconMicrophone,
  IconMoon,
  IconPin,
  IconPlanet,
  IconPlayerPlay,
  IconPlayerStop,
  IconPlug,
  IconPuzzle,
  IconRadar,
  IconRefresh,
  IconRobot,
  IconSearch,
  IconSettings,
  IconShieldCheck,
  IconShieldLock,
  IconShieldOff,
  IconSparkles,
  IconSun,
  IconTarget,
  IconTerminal2,
  IconTopologyStar3,
  IconTrash,
  IconUsersGroup,
  IconWorld,
  IconChalkboard,
  IconArrowForwardUp,
} from '@tabler/icons-react'
import type { SkeuoIconName } from '../../components/SkeuoIcon'
import {
  appearanceRegistry,
  DEFAULT_ICON_PACK_ID,
  DEFAULT_PREVIEW_ICONS,
  DEFAULT_SKIN_ID,
  type IconPackRenderProps,
} from './appearanceRegistry'

export const BUILTIN_BRAUN_SKIN_PLUGIN_ID = 'builtin-skin-braun-et66'
export const BUILTIN_SWISS_SKIN_PLUGIN_ID = 'builtin-skin-swiss-clean'
export const BUILTIN_FROST_SKIN_PLUGIN_ID = 'builtin-skin-frost-glass'
export const BUILTIN_BRAUN_ICON_PACK_PLUGIN_ID = 'builtin-icon-pack-braun-et66'
export const BUILTIN_MINIMAL_ICON_PACK_PLUGIN_ID = 'builtin-icon-pack-minimal-line'

type VectorIconComponent = ComponentType<{
  size?: number | string
  stroke?: number
  color?: string
  className?: string
  style?: Record<string, unknown>
}>

const MINIMAL_LINE_ICON_MAP: Record<SkeuoIconName, VectorIconComponent> = {
  chat: IconMessageCircle,
  bot: IconRobot,
  inbox: IconInbox,
  groups: IconUsersGroup,
  monitor: IconLayoutGrid,
  analytics: IconChartBar,
  accounts: IconIdBadge2,
  backups: IconArchive,
  digest: IconBook2,
  meetings: IconMicrophone,
  compute: IconCpu,
  channels: IconBroadcast,
  'web-sentinel': IconRadar,
  'xshell-bridge': IconTerminal2,
  learning: IconCompass,
  'sidebar-collapse': IconLayoutSidebarLeftCollapse,
  'sidebar-expand': IconLayoutSidebarLeftExpand,
  'theme-sun': IconSun,
  'theme-moon': IconMoon,
  settings: IconSettings,
  'draft-shelf': IconInbox,
  'draft-shelf-filled': IconMessages,
  'multi-review': IconGitCompare,
  'approval-auto': IconShieldCheck,
  'approval-strict': IconShieldLock,
  'approval-full': IconShieldOff,
  search: IconSearch,
  history: IconHistory,
  folder: IconFolder,
  terminal: IconTerminal2,
  browser: IconWorld,
  database: IconDatabase,
  brain: IconBrain,
  blackboard: IconChalkboard,
  'git-branch': IconGitBranch,
  graph: IconTopologyStar3,
  sliders: IconAdjustmentsHorizontal,
  plugins: IconPuzzle,
  keyboard: IconKeyboard,
  lightning: IconBolt,
  globe: IconWorld,
  plug: IconPlug,
  heartbeat: IconActivityHeartbeat,
  desktop: IconDeviceDesktop,
  bell: IconBell,
  'bell-slash': IconBellOff,
  info: IconInfoCircle,
  home: IconHome,
  sparkle: IconSparkles,
  play: IconPlayerPlay,
  stop: IconPlayerStop,
  clock: IconClock,
  tasks: IconListCheck,
  edit: IconEdit,
  copy: IconCopy,
  handoff: IconArrowForwardUp,
  trash: IconTrash,
  refresh: IconRefresh,
  pin: IconPin,
  target: IconTarget,
  briefcase: IconBriefcase,
  noosphere: IconPlanet,
  'star-person': IconIdBadge2,
  'star-project': IconFolder,
  'star-org': IconUsersGroup,
  'star-asset': IconSparkles,
}

let builtinsRegistered = false

export function registerBuiltinAppearancePlugins(): void {
  if (builtinsRegistered) {
    appearanceRegistry.applyActiveToDom()
    return
  }
  builtinsRegistered = true

  // 1. Default Built-in Skin: Braun ET66 Industrial (warm putty-ivory / matte charcoal)
  appearanceRegistry.registerSkin({
    id: DEFAULT_SKIN_ID,
    pluginId: BUILTIN_BRAUN_SKIN_PLUGIN_ID,
    name: '博朗工业 · Braun ET66',
    description: '默认内置皮肤：温润雾灰陶瓷底壳、实体键帽立体压感与博朗橙硬件指示灯，浅深双色平衡防眩光。',
    source: 'builtin',
    colorSchemes: ['light', 'dark'],
    preview: {
      light: {
        bg: '#e4e2d8',
        sidebar: '#eceae1',
        surface: '#fbfaf7',
        accent: '#dc6028',
        text: '#1f2126',
        border: '#d6d3c8',
      },
      dark: {
        bg: '#111215',
        sidebar: '#16171b',
        surface: '#1b1c20',
        accent: '#ea6c32',
        text: '#f2f1ec',
        border: '#32353d',
      },
    },
  })

  // 2. Built-in Swappable Skin: Swiss Clean
  appearanceRegistry.registerSkin({
    id: 'swiss-clean',
    pluginId: BUILTIN_SWISS_SKIN_PLUGIN_ID,
    name: '瑞士清雅 · Swiss Clean',
    description: '极简纯白/冷曜石扁平皮肤，移除机身肌理与键帽阴影，聚焦文字阅读与高密度排布。',
    source: 'builtin',
    colorSchemes: ['light', 'dark'],
    preview: {
      light: {
        bg: '#f4f5f7',
        sidebar: '#f7f8fa',
        surface: '#ffffff',
        accent: '#2563eb',
        text: '#111827',
        border: '#e5e7eb',
      },
      dark: {
        bg: '#0c0e12',
        sidebar: '#11141b',
        surface: '#151921',
        accent: '#60a5fa',
        text: '#f3f4f6',
        border: '#252c38',
      },
    },
  })

  // 3. Built-in Swappable Skin: Frost Glass
  appearanceRegistry.registerSkin({
    id: 'frost-glass',
    pluginId: BUILTIN_FROST_SKIN_PLUGIN_ID,
    name: '星曜毛玻璃 · Frost Glass',
    description: '通透冰蓝纸面与深海夜幕毛玻璃悬浮卡片，轻盈现代，适合多窗并行与演示展示。',
    source: 'builtin',
    colorSchemes: ['light', 'dark'],
    preview: {
      light: {
        bg: '#eaf0f8',
        sidebar: '#eef3fb',
        surface: '#fbfdff',
        accent: '#4f46e5',
        text: '#0f172a',
        border: '#d4dfee',
      },
      dark: {
        bg: '#0b101b',
        sidebar: '#101829',
        surface: '#141d31',
        accent: '#818cf8',
        text: '#e8effc',
        border: '#253452',
      },
    },
  })

  // 4. Default Built-in Icon Pack: Braun ET66 Matte 3D Colorful Icons (59 WebPs)
  appearanceRegistry.registerIconPack({
    id: DEFAULT_ICON_PACK_ID,
    pluginId: BUILTIN_BRAUN_ICON_PACK_PLUGIN_ID,
    name: '博朗 ET66 拟物彩绘',
    description: '默认内置 59 枚 Dieter Rams 风格哑光 3D 彩绘图标，全端桌面与移动 PWA 统一覆盖。',
    source: 'builtin',
    previewIcons: [...DEFAULT_PREVIEW_ICONS],
    resolveIconUrl: (name) => `/ui-icons/${name}.webp`,
    renderStyle: 'skeuo',
    fallbackToBuiltin: true,
  })

  // 5. Built-in Swappable Icon Pack: Minimal Line Vector Icons (59 crisp SVGs)
  appearanceRegistry.registerIconPack({
    id: 'minimal-line',
    pluginId: BUILTIN_MINIMAL_ICON_PACK_PLUGIN_ID,
    name: '极简线性矢量',
    description: '高清晰度 1.75px 等宽线性矢量图标包，零位图体积、随明暗主题自动适配色温。',
    source: 'builtin',
    previewIcons: [...DEFAULT_PREVIEW_ICONS],
    renderStyle: 'vector',
    fallbackToBuiltin: false,
    renderIcon: (name: SkeuoIconName, props: IconPackRenderProps) => {
      const IconComp = MINIMAL_LINE_ICON_MAP[name] || IconSparkles
      return createElement(
        'span',
        {
          className: props.className
            ? `astr-skeuo-icon astr-vector-icon ${props.className}`
            : 'astr-skeuo-icon astr-vector-icon',
          'data-skeuo-icon': name,
          'data-active-weight': props.active ? 'true' : undefined,
          'aria-hidden': props['aria-label'] ? undefined : (props['aria-hidden'] ?? true),
          'aria-label': props['aria-label'],
          title: props.title,
          style: {
            display: 'inline-flex',
            alignItems: 'center',
            justifyContent: 'center',
            width: typeof props.size === 'number' ? `${props.size}px` : props.size,
            height: typeof props.size === 'number' ? `${props.size}px` : props.size,
            flexShrink: 0,
            ...(props.mirrored ? { transform: 'scaleX(-1)' } : undefined),
            ...props.style,
          },
        },
        createElement(IconComp, {
          size: Math.max(12, Math.round(props.numericSize * 0.9)),
          stroke: props.stroke ?? (props.active ? 2.1 : 1.75),
          color: props.color,
        }),
      )
    },
  })
}
