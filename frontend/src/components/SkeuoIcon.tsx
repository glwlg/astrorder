import type { CSSProperties, FC } from 'react'

export type SkeuoIconName =
  | 'chat'
  | 'bot'
  | 'inbox'
  | 'groups'
  | 'monitor'
  | 'analytics'
  | 'accounts'
  | 'backups'
  | 'digest'
  | 'meetings'
  | 'compute'
  | 'channels'
  | 'learning'
  | 'sidebar-collapse'
  | 'sidebar-expand'
  | 'theme-sun'
  | 'theme-moon'
  | 'settings'
  | 'draft-shelf'
  | 'draft-shelf-filled'
  | 'multi-review'
  | 'approval-auto'
  | 'approval-strict'
  | 'approval-full'
  | 'search'
  | 'history'
  | 'folder'
  | 'terminal'
  | 'browser'
  | 'database'
  | 'brain'
  | 'blackboard'
  | 'git-branch'
  | 'graph'
  | 'sliders'
  | 'plugins'
  | 'keyboard'
  | 'lightning'
  | 'globe'
  | 'plug'
  | 'heartbeat'
  | 'desktop'
  | 'bell'
  | 'bell-slash'
  | 'info'
  | 'home'
  | 'sparkle'
  | 'play'
  | 'stop'
  | 'clock'
  | 'tasks'
  | 'edit'
  | 'copy'
  | 'handoff'
  | 'trash'
  | 'refresh'
  | 'pin'
  | 'target'
  | 'briefcase'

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

export function SkeuoIcon({
  name,
  size = 20,
  weight,
  mirrored,
  className,
  style,
  'aria-hidden': ariaHidden,
  'aria-label': ariaLabel,
  title,
}: SkeuoIconProps & { name: SkeuoIconName }) {
  const numericSize = typeof size === 'number' ? size : Number.parseInt(size, 10) || 20
  const sizeValue = typeof size === 'number' ? `${size}px` : size
  const active = weight === 'duotone' || weight === 'fill'
  const mergedStyle: CSSProperties = {
    width: sizeValue,
    height: sizeValue,
    ...(mirrored ? { transform: 'scaleX(-1)' } : undefined),
    ...style,
  }
  return (
    <img
      src={skeuoIconSrc(name)}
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

export function createSkeuoIcon(name: SkeuoIconName, defaultSize = 20): FC<SkeuoIconProps> {
  function BoundSkeuoIcon(props: SkeuoIconProps) {
    return <SkeuoIcon name={name} size={props.size ?? defaultSize} {...props} />
  }
  BoundSkeuoIcon.displayName = `SkeuoIcon(${name})`
  return BoundSkeuoIcon
}
