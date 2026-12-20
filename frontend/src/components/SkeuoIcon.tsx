import type { CSSProperties, FC, ReactNode } from 'react'
import {
  useActiveIconPack,
  type IconPackContribution,
  type IconPackRenderProps,
} from '../features/appearance/appearanceRegistry'

export const SKEUO_ICON_NAMES = [
  'chat',
  'bot',
  'inbox',
  'groups',
  'monitor',
  'analytics',
  'accounts',
  'backups',
  'digest',
  'meetings',
  'compute',
  'channels',
  'web-sentinel',
  'learning',
  'sidebar-collapse',
  'sidebar-expand',
  'theme-sun',
  'theme-moon',
  'settings',
  'draft-shelf',
  'draft-shelf-filled',
  'multi-review',
  'approval-auto',
  'approval-strict',
  'approval-full',
  'search',
  'history',
  'folder',
  'terminal',
  'browser',
  'database',
  'brain',
  'blackboard',
  'git-branch',
  'graph',
  'sliders',
  'plugins',
  'keyboard',
  'lightning',
  'globe',
  'plug',
  'heartbeat',
  'desktop',
  'bell',
  'bell-slash',
  'info',
  'home',
  'sparkle',
  'play',
  'stop',
  'clock',
  'tasks',
  'edit',
  'copy',
  'handoff',
  'trash',
  'refresh',
  'pin',
  'target',
  'briefcase',
  'xshell-bridge',
  'noosphere',
  'star-person',
  'star-project',
  'star-org',
  'star-asset',
] as const

export type SkeuoIconName = (typeof SKEUO_ICON_NAMES)[number]

export interface SkeuoIconProps {
  size?: number | string
  weight?: string
  color?: string
  stroke?: number
  mirrored?: boolean
  className?: string
  style?: CSSProperties
  'aria-hidden'?: boolean | 'true' | 'false'
  'aria-label'?: string
  title?: string
}

export function skeuoIconSrc(name: SkeuoIconName): string {
  return `/ui-icons/${name}.webp`
}

function currentDocumentColorScheme(): 'light' | 'dark' {
  if (typeof document === 'undefined') return 'light'
  return document.documentElement.getAttribute('data-mantine-color-scheme') === 'dark'
    ? 'dark'
    : 'light'
}

export function renderIconWithPack(
  pack: IconPackContribution | null,
  name: SkeuoIconName,
  props: SkeuoIconProps,
): ReactNode {
  const {
    size = 20,
    weight,
    color,
    stroke,
    mirrored,
    className,
    style,
    'aria-hidden': ariaHidden,
    'aria-label': ariaLabel,
    title,
  } = props
  const numericSize = typeof size === 'number' ? size : Number.parseInt(size, 10) || 20
  const sizeValue = typeof size === 'number' ? `${size}px` : size
  const active = weight === 'duotone' || weight === 'fill'

  if (pack?.renderIcon) {
    const renderProps: IconPackRenderProps = {
      size,
      numericSize,
      active,
      weight,
      color,
      stroke,
      mirrored,
      className,
      style,
      'aria-hidden': ariaHidden,
      'aria-label': ariaLabel,
      title,
    }
    const custom = pack.renderIcon(name, renderProps)
    if (custom !== null && custom !== undefined) {
      return custom
    }
  }

  let src: string | null | undefined = pack?.icons?.[name]
  if (!src && pack?.resolveIconUrl) {
    src = pack.resolveIconUrl(name, { colorScheme: currentDocumentColorScheme() })
  }
  if (!src && pack?.fallbackToBuiltin !== false) {
    src = skeuoIconSrc(name)
  }

  const mergedStyle: CSSProperties = {
    width: sizeValue,
    height: sizeValue,
    ...(mirrored ? { transform: 'scaleX(-1)' } : undefined),
    ...style,
  }

  return (
    <img
      src={src || skeuoIconSrc(name)}
      alt={ariaLabel ?? ''}
      width={numericSize}
      height={numericSize}
      decoding="async"
      draggable={false}
      aria-hidden={ariaLabel ? undefined : (ariaHidden ?? true)}
      aria-label={ariaLabel}
      title={title}
      data-skeuo-icon={name}
      data-active-weight={active ? 'true' : undefined}
      className={className ? `astr-skeuo-icon ${className}` : 'astr-skeuo-icon'}
      style={mergedStyle}
    />
  )
}

export function IconPackPreviewIcon({
  pack,
  name,
  size = 20,
  className,
}: {
  pack: IconPackContribution
  name: SkeuoIconName
  size?: number
  className?: string
}) {
  return <>{renderIconWithPack(pack, name, { size, className })}</>
}

export function SkeuoIcon({
  name,
  ...rest
}: SkeuoIconProps & { name: SkeuoIconName }) {
  const activePack = useActiveIconPack()
  return <>{renderIconWithPack(activePack, name, rest)}</>
}

export function createSkeuoIcon(name: SkeuoIconName, defaultSize = 20): FC<SkeuoIconProps> {
  function BoundSkeuoIcon(props: SkeuoIconProps) {
    return <SkeuoIcon name={name} size={props.size ?? defaultSize} {...props} />
  }
  BoundSkeuoIcon.displayName = `SkeuoIcon(${name})`
  return BoundSkeuoIcon
}
