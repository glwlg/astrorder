export type DesktopPlatform = 'darwin' | 'windows' | 'linux' | 'unknown'

interface DesktopPlatformBridge {
  platform?: string
  arch?: string
  version?: string
  desktopPid?: number
}

function getBridge(): DesktopPlatformBridge | undefined {
  if (typeof window === 'undefined') return undefined
  return (window as unknown as { astrorderDesktop?: DesktopPlatformBridge }).astrorderDesktop
}

export function getDesktopPlatform(): DesktopPlatform {
  const bridgePlatform = getBridge()?.platform?.toLowerCase()
  if (bridgePlatform === 'darwin' || bridgePlatform === 'windows' || bridgePlatform === 'linux') {
    return bridgePlatform
  }
  if (typeof navigator !== 'undefined') {
    const raw = `${navigator.platform || ''} ${navigator.userAgent || ''}`.toLowerCase()
    if (raw.includes('mac') || raw.includes('darwin')) return 'darwin'
    if (raw.includes('win')) return 'windows'
    if (raw.includes('linux')) return 'linux'
  }
  return 'unknown'
}

export function isMacPlatform(): boolean {
  return getDesktopPlatform() === 'darwin'
}

export function getDesktopVersion(): string {
  return getBridge()?.version || ''
}

export function getDesktopPid(): number {
  const pid = getBridge()?.desktopPid
  return typeof pid === 'number' && pid > 0 ? pid : 0
}

export function platformDisplayName(platform: string = getDesktopPlatform()): string {
  switch (platform.toLowerCase()) {
    case 'darwin':
      return 'macOS'
    case 'windows':
      return 'Windows'
    case 'linux':
      return 'Linux'
    default:
      return '桌面系统'
  }
}

export function formatShortcutForDisplay(binding: string | null | undefined, mac = isMacPlatform()): string {
  if (!binding) return ''
  if (!mac) return binding
  return binding
    .split('+')
    .map((part) => {
      if (part === 'Ctrl') return '⌘'
      if (part === 'Alt') return '⌥'
      if (part === 'Shift') return '⇧'
      return part
    })
    .join('')
}
