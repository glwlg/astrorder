import { defineAstrorderPlugin, type AstrorderPluginContext } from '@astrorder/sdk'

const BOUND_CACHE_KEY = 'astrorder:noosphere-home:bound-cache'

function notifyAvatarStateChanged(enabled: boolean): void {
  if (typeof window === 'undefined') return
  window.dispatchEvent(
    new CustomEvent('astrorder:noosphere-avatar-plugin-changed', {
      detail: { enabled },
    }),
  )
}

export function activate(_ctx: AstrorderPluginContext): void {
  notifyAvatarStateChanged(true)
}

export function deactivate(): void {
  notifyAvatarStateChanged(false)
  if (typeof window === 'undefined') return
  try {
    window.localStorage.removeItem(BOUND_CACHE_KEY)
  } catch {
    // ignore storage errors
  }
  try {
    const desktopBridge = (
      window as unknown as {
        astrorderDesktop?: { hideNoosphereAvatar?: () => Promise<void> }
      }
    ).astrorderDesktop
    void desktopBridge?.hideNoosphereAvatar?.().catch(() => {})
  } catch {
    // ignore desktop bridge errors
  }
}

export default defineAstrorderPlugin({ activate, deactivate })
