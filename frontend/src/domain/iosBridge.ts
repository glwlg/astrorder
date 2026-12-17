export type IOSHapticStyle =
  | 'selection'
  | 'light'
  | 'medium'
  | 'heavy'
  | 'rigid'
  | 'soft'
  | 'success'
  | 'warning'
  | 'error'

export interface IOSAudioNowPlayingMeta {
  title?: string
  subtitle?: string
  paused?: boolean
}

export interface IOSClipboardImagePayload {
  dataUrl: string
  mimeType?: string
  fileName?: string
}

export interface AstrorderIOSBridge {
  version: string
  isNativeShell: boolean
  notificationPermission?: 'granted' | 'denied' | 'default'
  isForeground?: boolean
  network?: {
    online: boolean
    interfaceType: string
  }
  hasClipboardImage?: boolean
  clipboardChangeCount?: number
  openSettings?: () => void
  scanQR?: () => void
  signalReady?: () => void
  setAudioKeepAlive?: (enabled: boolean, meta?: IOSAudioNowPlayingMeta) => void
  setIdleTimerDisabled?: (disabled: boolean) => void
  setBadge?: (count: number) => void
  haptic?: (style?: IOSHapticStyle) => void
  requestNotificationPermission?: () => Promise<'granted' | 'denied' | 'default'>
  notify?: (notice: {
    title: string
    body: string
    tag: string
    url: string
    force?: boolean
    approvalMeta?: {
      agentId: string
      sessionId: string
      targetId: string
    }
  }) => Promise<boolean>
  share?: (opts: { title?: string; text?: string; url?: string }) => Promise<boolean>
  saveImage?: (src: string, fileName?: string) => Promise<boolean>
  readClipboardImage?: () => Promise<IOSClipboardImagePayload | null | false>
}

export function getIOSBridge(): AstrorderIOSBridge | undefined {
  if (typeof window === 'undefined') return undefined
  const bridge = (window as unknown as { astrorderIOS?: AstrorderIOSBridge }).astrorderIOS
  return bridge?.isNativeShell ? bridge : undefined
}

export function isIOSNativeShell(): boolean {
  return Boolean(getIOSBridge())
}

export function signalIOSReady(): void {
  try {
    const bridge = getIOSBridge()
    if (bridge) {
      if (typeof document !== 'undefined' && document.documentElement) {
        document.documentElement.dataset.astrorderIosShell = '1'
      }
      bridge.signalReady?.()
    }
  } catch {
    // ignore
  }
}

export function setIOSAudioKeepAlive(enabled: boolean, meta?: IOSAudioNowPlayingMeta): void {
  try {
    const fn = getIOSBridge()?.setAudioKeepAlive
    if (!fn) return
    if (meta) fn(enabled, meta)
    else fn(enabled)
  } catch {
    // ignore
  }
}

export function triggerIOSHaptic(style: IOSHapticStyle = 'light'): void {
  try {
    getIOSBridge()?.haptic?.(style)
  } catch {
    // ignore
  }
}

export function setIOSIdleTimerDisabled(disabled: boolean): void {
  try {
    getIOSBridge()?.setIdleTimerDisabled?.(disabled)
  } catch {
    // ignore
  }
}

export function syncIOSBadge(count: number): void {
  try {
    const safe = Number.isFinite(count) ? Math.max(0, Math.floor(count)) : 0
    getIOSBridge()?.setBadge?.(safe)
  } catch {
    // ignore
  }
}

export function openIOSNativeSettings(): void {
  try {
    getIOSBridge()?.openSettings?.()
  } catch {
    // ignore
  }
}

export function scanQRViaIOS(): void {
  try {
    getIOSBridge()?.scanQR?.()
  } catch {
    // ignore
  }
}

export async function shareViaIOS(opts: {
  title?: string
  text?: string
  url?: string
}): Promise<boolean> {
  const fn = getIOSBridge()?.share
  if (typeof fn !== 'function') return false
  try {
    return Boolean(await fn(opts))
  } catch {
    return false
  }
}

export async function saveImageViaIOS(src: string, fileName?: string): Promise<boolean> {
  const fn = getIOSBridge()?.saveImage
  if (typeof fn !== 'function') return false
  try {
    return Boolean(await fn(src, fileName))
  } catch {
    return false
  }
}

export function getIOSClipboardImageState(): { hasImage: boolean; changeCount: number } {
  const bridge = getIOSBridge()
  if (!bridge) return { hasImage: false, changeCount: 0 }
  return {
    hasImage: Boolean(bridge.hasClipboardImage),
    changeCount: typeof bridge.clipboardChangeCount === 'number' ? bridge.clipboardChangeCount : 0,
  }
}

export async function readClipboardImageFileViaIOS(): Promise<File | null> {
  const fn = getIOSBridge()?.readClipboardImage
  if (typeof fn !== 'function') return null
  try {
    const res = await fn()
    if (!res || typeof res !== 'object' || typeof res.dataUrl !== 'string') return null
    const commaIdx = res.dataUrl.indexOf(',')
    if (commaIdx < 0) return null
    const b64 = res.dataUrl.slice(commaIdx + 1)
    const bin = atob(b64)
    const bytes = new Uint8Array(bin.length)
    for (let i = 0; i < bin.length; i++) {
      bytes[i] = bin.charCodeAt(i)
    }
    const mimeType = res.mimeType || 'image/jpeg'
    const fileName = res.fileName || `clipboard-${Date.now()}.jpg`
    return new File([bytes], fileName, { type: mimeType })
  } catch {
    return null
  }
}
