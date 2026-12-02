import { defineAstrorderPlugin, type AstrorderPluginContext } from '@astrorder/sdk'

function notifyProvidersChanged(): void {
  if (typeof window !== 'undefined') {
    window.dispatchEvent(new CustomEvent('astrorder:secret-providers-changed'))
  }
}

export function activate(_ctx: AstrorderPluginContext): void {
  notifyProvidersChanged()
}

export function deactivate(): void {
  notifyProvidersChanged()
}

export default defineAstrorderPlugin({ activate, deactivate })
