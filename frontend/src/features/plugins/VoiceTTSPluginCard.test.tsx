import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react'
import { MantineProvider } from '@mantine/core'
import { VoiceTTSPluginCard } from './VoiceTTSPluginCard'
import { VOICE_TTS_PLUGIN_ID } from './builtinPlugins'
import { usePluginSettingsStore } from './pluginSettingsStore'
import { api, type TTSConfigResponse } from '../../api/client'
import { sharedTTSPlayer } from '../../utils/ttsPlayer'

const baseConfig: TTSConfigResponse = {
  engine: 'local',
  effective_engine: 'local',
  cloud_configured: false,
  cloud_api_key_set: false,
  local_female_sid: 3,
  local_male_sid: 58,
  default_voice: 'female',
  default_rate: 1.15,
  system_supported: true,
  local_plugin: {
    id: 'sherpa-kokoro-tts',
    name: '本地神经语音合成',
    model: 'Kokoro v1.1-zh (FP32 高清 · 103 音色)',
    model_id: 'kokoro-multi-lang-v1_1',
    enabled: true,
    state: 'ready',
    available: true,
    supported: true,
    progress: null,
    error: null,
    num_speakers: 103,
    sample_rate: 24000,
    download_mb: 348,
  },
  local_voices: [
    { id: 'kokoro:3', sid: 3, name: '温润女声 (zf_001)', gender: 'female', style: '自然清晰 · 推荐女声' },
    { id: 'kokoro:12', sid: 12, name: '柔和女声 (zf_018)', gender: 'female', style: '亲切舒缓' },
    { id: 'kokoro:58', sid: 58, name: '沉稳男声 (zm_009)', gender: 'male', style: '自然清晰 · 推荐男声' },
    { id: 'kokoro:66', sid: 66, name: '亲和男声 (zm_020)', gender: 'male', style: '轻松对话' },
  ],
}

describe('VoiceTTSPluginCard', () => {
  beforeEach(() => {
    usePluginSettingsStore.setState((prev) => ({
      ...prev,
      enabledPlugins: { ...prev.enabledPlugins, [VOICE_TTS_PLUGIN_ID]: true },
    }))
    vi.spyOn(api, 'getTTSConfig').mockResolvedValue(baseConfig)
    vi.spyOn(api, 'getAiProviders').mockResolvedValue({ providers: [] } as never)
    vi.spyOn(api, 'updateTTSConfig').mockImplementation(async (patch) => ({
      ...baseConfig,
      ...patch,
      local_female_sid: patch.local_female_sid ?? baseConfig.local_female_sid,
      local_male_sid: patch.local_male_sid ?? baseConfig.local_male_sid,
      default_voice: patch.default_voice ?? baseConfig.default_voice,
      default_rate: patch.default_rate ?? baseConfig.default_rate,
    }))
    vi.spyOn(api, 'updateConciergeSettings').mockResolvedValue({ ok: true } as never)
    vi.spyOn(sharedTTSPlayer, 'unlock').mockImplementation(() => {})
    vi.spyOn(sharedTTSPlayer, 'stop').mockImplementation(() => {})
    vi.spyOn(sharedTTSPlayer, 'speak').mockResolvedValue(undefined)
  })

  afterEach(() => {
    cleanup()
    vi.restoreAllMocks()
  })

  it('auditions unsaved draft voice selections and dedicated male/female preview buttons', async () => {
    render(
      <MantineProvider>
        <VoiceTTSPluginCard />
      </MantineProvider>,
    )

    await waitFor(() => {
      expect(screen.getByText(/Kokoro v1.1-zh \(FP32 高清 · 103 音色\) 已就绪/)).toBeTruthy()
    })

    // Expand voice config panel
    fireEvent.click(screen.getByRole('button', { name: /语音配置/ }))

    // Audition inline male voice directly while default is still female
    const previewMaleBtn = await waitFor(() =>
      screen.getByRole('button', { name: '试听本机男声', hidden: true }),
    )
    fireEvent.click(previewMaleBtn)
    expect(sharedTTSPlayer.speak).toHaveBeenLastCalledWith(
      expect.any(String),
      expect.objectContaining({
        engine: 'local',
        voice: 'kokoro:58',
        rate: 1.15,
      }),
    )

    // Switch default broadcast gender to male and click "试听当前配置" BEFORE saving
    fireEvent.click(screen.getByText('男声'))
    fireEvent.click(screen.getByRole('button', { name: /试听当前配置/, hidden: true }))
    expect(sharedTTSPlayer.speak).toHaveBeenLastCalledWith(
      expect.any(String),
      expect.objectContaining({
        engine: 'local',
        voice: 'kokoro:58',
        rate: 1.15,
      }),
    )

    // Save config -> persists default_voice: 'male' and syncs concierge tts_voice: 'auto'
    fireEvent.click(screen.getByRole('button', { name: '保存配置', hidden: true }))
    await waitFor(() => {
      expect(api.updateTTSConfig).toHaveBeenCalledWith(
        expect.objectContaining({
          engine: 'local',
          default_voice: 'male',
          local_female_sid: 3,
          local_male_sid: 58,
          default_rate: 1.15,
        }),
      )
      expect(api.updateConciergeSettings).toHaveBeenCalledWith({
        tts_voice: 'auto',
        tts_rate: 1.15,
      })
    })
  })
})
