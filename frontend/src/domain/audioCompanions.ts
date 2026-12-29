import { create } from 'zustand'
import { api, type AudioCompanionInfo } from '../api/client'

const VOICE_COMPANION_STORAGE_KEY = 'astrorder:voice-companion-id'

function readStoredVoiceCompanionId(): string {
  try {
    return localStorage.getItem(VOICE_COMPANION_STORAGE_KEY) || ''
  } catch {
    return ''
  }
}

function writeStoredVoiceCompanionId(value: string) {
  try {
    if (value) localStorage.setItem(VOICE_COMPANION_STORAGE_KEY, value)
    else localStorage.removeItem(VOICE_COMPANION_STORAGE_KEY)
  } catch {}
}

export interface AudioCompanionStoreState {
  companions: AudioCompanionInfo[]
  binaryAvailable: boolean
  loaded: boolean
  loading: boolean
  preferredVoiceCompanionId: string
  refresh: () => Promise<AudioCompanionInfo[]>
  applyEvent: (payload: Record<string, unknown>) => void
  setPreferredVoiceCompanionId: (id: string) => void
}

export const useAudioCompanionStore = create<AudioCompanionStoreState>((set, get) => ({
  companions: [],
  binaryAvailable: false,
  loaded: false,
  loading: false,
  preferredVoiceCompanionId: readStoredVoiceCompanionId(),

  refresh: async () => {
    set({ loading: true })
    try {
      const res = await api.getAudioCompanions()
      const list = Array.isArray(res?.companions) ? res.companions : []
      set({
        companions: list,
        binaryAvailable: Boolean(res?.binary_available),
        loaded: true,
        loading: false,
      })
      return list
    } catch {
      set({ loading: false, loaded: true })
      return get().companions
    }
  },

  applyEvent: (payload) => {
    const raw = payload.companions
    const list = Array.isArray(raw) ? (raw as AudioCompanionInfo[]) : get().companions
    const binaryAvailable =
      typeof payload.binary_available === 'boolean'
        ? payload.binary_available
        : get().binaryAvailable
    set({ companions: list, binaryAvailable, loaded: true })
  },

  setPreferredVoiceCompanionId: (id) => {
    const clean = id.trim()
    writeStoredVoiceCompanionId(clean)
    set({ preferredVoiceCompanionId: clean })
  },
}))

export function resolveOnlineCompanion(
  companions: AudioCompanionInfo[],
  preferredId?: string,
): AudioCompanionInfo | null {
  if (!companions.length) return null
  const clean = (preferredId || '').trim()
  if (clean) {
    const exact = companions.find((c) => c.id === clean)
    if (exact) return exact
  }
  return companions[0] || null
}

export function buildCompanionPairingCode(
  serverUrl: string,
  token: string,
  deviceName?: string,
): string {
  const cleanUrl = serverUrl.trim().replace(/\/+$/, '')
  const cleanToken = token.trim()
  if (!cleanUrl || !cleanToken) return ''
  const params = new URLSearchParams({ url: cleanUrl, token: cleanToken })
  if (deviceName?.trim()) {
    params.set('name', deviceName.trim())
  }
  return `astrorder-companion://pair?${params.toString()}`
}

export function buildCompanionDownloadUrl(tokenOverride?: string | null): string {
  let token = tokenOverride ?? null
  if (tokenOverride === undefined) {
    try {
      token = localStorage.getItem('astrorder:token')
    } catch {}
  }
  return token
    ? `/api/v1/audio/companion/download?token=${encodeURIComponent(token)}`
    : '/api/v1/audio/companion/download'
}
