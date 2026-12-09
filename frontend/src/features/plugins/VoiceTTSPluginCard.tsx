import { useCallback, useEffect, useRef, useState } from 'react'
import {
  ActionIcon,
  Badge,
  Button,
  Card,
  Collapse,
  Group,
  PasswordInput,
  Progress,
  SegmentedControl,
  Select,
  Stack,
  Switch,
  Text,
  TextInput,
  Tooltip,
} from '@mantine/core'
import { notifications } from '@mantine/notifications'
import {
  IconAdjustments,
  IconChevronDown,
  IconChevronUp,
  IconPlayerPlay,
  IconPlayerStop,
  IconVolume,
} from '@tabler/icons-react'
import {
  api,
  type AiProvider,
  type LocalTTSPluginStatus,
  type TTSConfigResponse,
  type TTSEngineMode,
} from '../../api/client'
import { sharedTTSPlayer } from '../../utils/ttsPlayer'
import { VOICE_TTS_PLUGIN_ID } from './builtinPlugins'
import { usePluginSettingsStore } from './pluginSettingsStore'

const ENGINE_LABELS: Record<string, string> = {
  cloud: '云端神经语音',
  local: '本机 Kokoro 离线',
  system: '系统兜底语音',
  auto: '自动路由',
  none: '未就绪',
}

const RATE_OPTIONS = [
  { value: '0.85', label: '0.85x（舒缓）' },
  { value: '0.95', label: '0.95x（略慢）' },
  { value: '1', label: '1.0x（标准）' },
  { value: '1.05', label: '1.05x（推荐）' },
  { value: '1.15', label: '1.15x（轻快）' },
  { value: '1.25', label: '1.25x（较快）' },
  { value: '1.4', label: '1.4x（极速）' },
]

type PreviewTarget = 'active' | 'local-female' | 'local-male'

export function VoiceTTSPluginCard() {
  const isEnabled = usePluginSettingsStore((s) => s.isPluginEnabled(VOICE_TTS_PLUGIN_ID))
  const togglePlugin = usePluginSettingsStore((s) => s.togglePlugin)

  const [cfg, setCfg] = useState<TTSConfigResponse | null>(null)
  const [localStatus, setLocalStatus] = useState<LocalTTSPluginStatus | null>(null)
  const [providers, setProviders] = useState<AiProvider[]>([])
  const [expanded, setExpanded] = useState(false)
  const [loading, setLoading] = useState(true)
  const [saving, setSaving] = useState(false)
  const [togglingLocal, setTogglingLocal] = useState(false)
  const [previewTarget, setPreviewTarget] = useState<PreviewTarget | null>(null)
  const previewing = previewTarget !== null

  // Editable draft fields
  const [engine, setEngine] = useState<TTSEngineMode>('auto')
  const [cloudProviderId, setCloudProviderId] = useState('')
  const [cloudBaseUrl, setCloudBaseUrl] = useState('')
  const [cloudApiKey, setCloudApiKey] = useState('')
  const [cloudModel, setCloudModel] = useState('')
  const [cloudVoice, setCloudVoice] = useState('')
  const [cloudMaleVoice, setCloudMaleVoice] = useState('')
  const [cloudFemaleVoice, setCloudFemaleVoice] = useState('')
  const [cloudLanguage, setCloudLanguage] = useState('')
  const [localFemaleSid, setLocalFemaleSid] = useState('3')
  const [localMaleSid, setLocalMaleSid] = useState('58')
  const [defaultVoice, setDefaultVoice] = useState<'female' | 'male'>('female')
  const [defaultRate, setDefaultRate] = useState('1.05')

  const mountedRef = useRef(true)
  const pollTimerRef = useRef<number | null>(null)

  const stopPolling = useCallback(() => {
    if (pollTimerRef.current !== null) {
      window.clearInterval(pollTimerRef.current)
      pollTimerRef.current = null
    }
  }, [])

  const applyConfigToDraft = useCallback((next: TTSConfigResponse) => {
    setCfg(next)
    if (next.local_plugin) setLocalStatus(next.local_plugin)
    setEngine(next.engine || 'auto')
    setCloudProviderId(next.cloud_provider_id || '')
    setCloudBaseUrl(next.cloud_base_url || '')
    setCloudApiKey('')
    setCloudModel(next.cloud_model || '')
    setCloudVoice(next.cloud_voice || '')
    setCloudMaleVoice(next.cloud_male_voice || '')
    setCloudFemaleVoice(next.cloud_female_voice || '')
    setCloudLanguage(next.cloud_language || '')
    setLocalFemaleSid(String(next.local_female_sid ?? 3))
    setLocalMaleSid(String(next.local_male_sid ?? 58))
    setDefaultVoice(String(next.default_voice || 'female').toLowerCase() === 'male' ? 'male' : 'female')
    setDefaultRate(String(next.default_rate ?? 1.05))
  }, [])

  const pollLocalStatus = useCallback(async () => {
    try {
      const next = await api.getLocalTTSPlugin()
      if (!mountedRef.current) return
      setLocalStatus(next)
      if (next.state !== 'installing') {
        stopPolling()
        const refreshed = await api.getTTSConfig().catch(() => null)
        if (mountedRef.current && refreshed) setCfg(refreshed)
      }
    } catch {
      stopPolling()
    }
  }, [stopPolling])

  const startPollingIfNeeded = useCallback(
    (status: LocalTTSPluginStatus | null | undefined) => {
      if (!status || status.state !== 'installing') {
        stopPolling()
        return
      }
      if (typeof document !== 'undefined' && document.visibilityState === 'hidden') return
      if (pollTimerRef.current === null) {
        pollTimerRef.current = window.setInterval(() => {
          if (typeof document !== 'undefined' && document.visibilityState === 'hidden') {
            stopPolling()
            return
          }
          void pollLocalStatus()
        }, 1500)
      }
    },
    [pollLocalStatus, stopPolling],
  )

  const refresh = useCallback(async () => {
    try {
      const [ttsCfg, aiCfg] = await Promise.all([
        api.getTTSConfig(),
        api.getAiProviders().catch(() => null),
      ])
      if (!mountedRef.current) return
      applyConfigToDraft(ttsCfg)
      if (aiCfg?.providers) {
        setProviders(aiCfg.providers.filter((p) => p.enabled && p.protocol === 'openai'))
      }
      startPollingIfNeeded(ttsCfg.local_plugin)
      setLoading(false)
    } catch {
      if (mountedRef.current) setLoading(false)
    }
  }, [applyConfigToDraft, startPollingIfNeeded])

  useEffect(() => {
    mountedRef.current = true
    void refresh()
    return () => {
      mountedRef.current = false
      stopPolling()
    }
  }, [refresh, stopPolling])

  const toggleLocalEngine = async () => {
    if (!localStatus || togglingLocal) return
    setTogglingLocal(true)
    try {
      const next = await api.setLocalTTSPlugin(!localStatus.enabled)
      if (!mountedRef.current) return
      setLocalStatus(next)
      startPollingIfNeeded(next)
      const refreshed = await api.getTTSConfig().catch(() => null)
      if (mountedRef.current && refreshed) setCfg(refreshed)
    } catch (err) {
      notifications.show({
        color: 'red',
        title: '本机语音引擎切换失败',
        message: err instanceof Error ? err.message : '操作失败',
      })
    } finally {
      if (mountedRef.current) setTogglingLocal(false)
    }
  }

  const handleSave = async (clearKey = false) => {
    if (saving) return
    setSaving(true)
    try {
      const nextRate = Number(defaultRate) || 1.05
      const next = await api.updateTTSConfig({
        engine,
        cloud_provider_id: cloudProviderId,
        cloud_base_url: cloudBaseUrl.trim(),
        ...(clearKey
          ? { clear_cloud_api_key: true }
          : cloudApiKey.trim()
            ? { cloud_api_key: cloudApiKey.trim() }
            : {}),
        cloud_model: cloudModel.trim(),
        cloud_voice: cloudVoice.trim(),
        cloud_male_voice: cloudMaleVoice.trim(),
        cloud_female_voice: cloudFemaleVoice.trim(),
        cloud_language: cloudLanguage.trim(),
        local_female_sid: Number(localFemaleSid) || 3,
        local_male_sid: Number(localMaleSid) || 58,
        default_voice: defaultVoice,
        default_rate: nextRate,
      })
      // Keep Concierge (Mobile Noosphere + Desktop Avatar) aligned with global TTS default voice & speed.
      void api.updateConciergeSettings({ tts_voice: 'auto', tts_rate: nextRate }).catch(() => {})
      if (!mountedRef.current) return
      applyConfigToDraft(next)
      notifications.show({ color: 'teal', message: '语音合成配置已保存，识海播报将同步生效' })
    } catch (err) {
      notifications.show({
        color: 'red',
        title: '保存语音合成配置失败',
        message: err instanceof Error ? err.message : '保存失败',
      })
    } finally {
      if (mountedRef.current) setSaving(false)
    }
  }

  const findLocalVoiceName = (sidStr: string) => {
    const found = (cfg?.local_voices || []).find((v) => String(v.sid) === sidStr)
    return found ? found.name : `kokoro:${sidStr}`
  }

  const handlePreview = async (target: PreviewTarget = 'active') => {
    if (previewTarget === target) {
      sharedTTSPlayer.stop()
      setPreviewTarget(null)
      return
    }
    sharedTTSPlayer.stop()
    sharedTTSPlayer.unlock()
    setPreviewTarget(target)

    const rate = Number(defaultRate) || 1.05
    const cloudAvailable = Boolean(cfg?.cloud_configured || cloudBaseUrl.trim() || cloudProviderId)

    let reqEngine: TTSEngineMode | undefined = engine
    let reqVoice: string = defaultVoice
    let reqModel: string | undefined
    let reqLanguage: string | undefined
    let previewLabel = defaultVoice === 'male' ? '默认男声' : '默认女声'

    if (target === 'local-female') {
      reqEngine = 'local'
      reqVoice = `kokoro:${localFemaleSid}`
      previewLabel = findLocalVoiceName(localFemaleSid)
    } else if (target === 'local-male') {
      reqEngine = 'local'
      reqVoice = `kokoro:${localMaleSid}`
      previewLabel = findLocalVoiceName(localMaleSid)
    } else if (engine === 'local' || (engine === 'auto' && !cloudAvailable)) {
      const sid = defaultVoice === 'male' ? localMaleSid : localFemaleSid
      reqEngine = engine === 'local' ? 'local' : undefined
      reqVoice = `kokoro:${sid}`
      previewLabel = findLocalVoiceName(sid)
    } else if (engine === 'cloud' || (engine === 'auto' && cloudAvailable)) {
      const genderVoice = defaultVoice === 'male' ? cloudMaleVoice.trim() : cloudFemaleVoice.trim()
      reqVoice = genderVoice || cloudVoice.trim() || defaultVoice
      reqModel = cloudModel.trim() || undefined
      reqLanguage = cloudLanguage.trim() || undefined
      previewLabel = reqVoice
    } else if (engine === 'system') {
      reqEngine = 'system'
      reqVoice = defaultVoice
      previewLabel = defaultVoice === 'male' ? '系统男声' : '系统女声'
    }

    await sharedTTSPlayer.speak('你好，这里是星序识海语音播报测试，当前语音流畅清晰。', {
      voice: reqVoice,
      rate,
      engine: reqEngine,
      model: reqModel,
      language: reqLanguage,
      fallbackToBrowser: false,
      onStart: (info) => {
        const label = ENGINE_LABELS[info.engine] || info.engine
        notifications.show({
          color: 'teal',
          message: `正在试听「${previewLabel}」（${label} · 首包 ${info.elapsedMs}ms）`,
        })
      },
      onError: (err) => {
        notifications.show({
          color: 'red',
          title: '试听合成失败',
          message: err.message,
        })
      },
      onEnd: () => {
        if (mountedRef.current) setPreviewTarget((cur) => (cur === target ? null : cur))
      },
    })
  }

  const effectiveBadge = ENGINE_LABELS[cfg?.effective_engine || 'none'] || '未就绪'
  const localReady = localStatus?.state === 'ready'
  const localStateLabel =
    localStatus?.state === 'installing'
      ? `正在下载模型（约 ${localStatus.download_mb || 348} MB）`
      : localStatus?.state === 'ready'
        ? `${localStatus.model || 'Kokoro v1.1-zh'} 已就绪`
        : localStatus?.state === 'error'
          ? localStatus.error || '加载失败'
          : localStatus?.supported === false
            ? '当前平台请使用云端神经语音或系统原生兜底'
            : `未启用（按需下载约 ${localStatus?.download_mb || 348} MB，纯 CPU 离线）`

  const femaleVoiceOptions = (cfg?.local_voices || [])
    .filter((v) => v.gender === 'female')
    .map((v) => ({ value: String(v.sid), label: `${v.name} · ${v.style}` }))
  const maleVoiceOptions = (cfg?.local_voices || [])
    .filter((v) => v.gender === 'male')
    .map((v) => ({ value: String(v.sid), label: `${v.name} · ${v.style}` }))

  const providerOptions = [
    { value: '', label: '手动填写独立语音接口地址' },
    ...providers.map((p) => ({ value: p.id, label: `复用 AI 服务商：${p.name}` })),
  ]

  const showCloudForm = engine === 'auto' || engine === 'cloud'
  const showLocalVoiceForm = engine === 'auto' || engine === 'local'

  return (
    <Card withBorder className="plugins-tile">
      <div>
        <div className="plugins-tile-head">
          <div className="plugins-tile-title-row">
            <span
              className={`plugins-tile-icon${isEnabled ? '' : ' is-muted'}`}
              style={isEnabled && (cfg?.cloud_configured || localReady) ? { color: '#10b981' } : undefined}
              aria-hidden="true"
            >
              <IconVolume size={17} />
            </span>
            <Text fw={600} size="sm">语音合成与播报 (TTS)</Text>
            <Badge size="xs" variant="light" color={cfg?.effective_engine === 'cloud' || cfg?.effective_engine === 'local' ? 'teal' : 'gray'}>
              当前生效: {effectiveBadge}
            </Badge>
          </div>
          <Switch
            aria-label="启用或禁用 语音合成与播报"
            size="sm"
            checked={isEnabled}
            onChange={(e) => togglePlugin(VOICE_TTS_PLUGIN_ID, e.currentTarget.checked)}
          />
        </div>

        <div className="plugins-tile-desc">
          为识海化身、移动端播报与朗读提供高自然度文字转语音，支持云端 OpenAI 兼容神经语音与本机离线 Kokoro 引擎双轨协同。
        </div>

        {isEnabled && localStatus && (
          <Group justify="space-between" align="center" gap="xs" mt={10} wrap="nowrap">
            <Text size="xs" c={localStatus.state === 'error' ? 'red' : localReady ? 'teal' : 'dimmed'}>
              本机离线神经语音：{localStateLabel}
            </Text>
            <Switch
              size="xs"
              aria-label="启用本机离线 Kokoro 语音合成"
              checked={Boolean(localStatus.enabled)}
              disabled={loading || togglingLocal || localStatus.supported === false}
              onChange={() => { void toggleLocalEngine() }}
            />
          </Group>
        )}
        {isEnabled && localStatus?.state === 'installing' && (
          <Progress value={(localStatus.progress || 0) * 100} size="xs" mt={8} />
        )}
      </div>

      <div>
        <div className="plugins-tile-footer is-split">
          <Group gap={6}>
            <Button
              type="button"
              variant="subtle"
              size="compact-xs"
              color="gray"
              aria-expanded={expanded}
              leftSection={<IconAdjustments size={13} />}
              rightSection={expanded ? <IconChevronUp size={13} /> : <IconChevronDown size={13} />}
              onClick={() => setExpanded(!expanded)}
            >
              语音配置
            </Button>
            {isEnabled && (
              <Button
                type="button"
                variant="light"
                size="compact-xs"
                color={previewing ? 'red' : 'teal'}
                aria-pressed={previewing}
                leftSection={previewing ? <IconPlayerStop size={12} /> : <IconPlayerPlay size={12} />}
                onClick={() => { void handlePreview('active') }}
              >
                {previewing ? '停止' : '试听'}
              </Button>
            )}
          </Group>
          <Text size="xs" c="dimmed">
            {isEnabled ? '生效中' : '已停用'}
          </Text>
        </div>

        <Collapse expanded={expanded}>
          <form
            onSubmit={(e) => {
              e.preventDefault()
              void handleSave(false)
            }}
          >
            <Stack gap="xs" mt="xs" p="xs" style={{ background: 'var(--st-rail, var(--astr-surface-muted))', borderRadius: 8 }}>
              <Select
                size="xs"
                label="合成引擎路由策略"
                allowDeselect={false}
                value={engine}
                onChange={(val) => {
                  if (val) setEngine(val as TTSEngineMode)
                }}
                data={[
                  { value: 'auto', label: '自动路由（云端优先 → 本机离线 → 系统兜底）' },
                  { value: 'cloud', label: '云端神经语音（OpenAI /v1/audio/speech 兼容）' },
                  { value: 'local', label: '本机离线神经语音（Kokoro v1.1-zh）' },
                  { value: 'system', label: '仅系统原生兜底语音' },
                ]}
              />

              <Stack gap={4}>
                <Text size="xs" fw={500}>默认播报声音</Text>
                <SegmentedControl
                  size="xs"
                  fullWidth
                  aria-label="默认播报声音"
                  value={defaultVoice}
                  onChange={(val) => setDefaultVoice(val === 'male' ? 'male' : 'female')}
                  data={[
                    { value: 'female', label: '女声（默认）' },
                    { value: 'male', label: '男声' },
                  ]}
                />
              </Stack>

              {showCloudForm && (
                <>
                  <Select
                    size="xs"
                    label="云端接口来源"
                    allowDeselect={false}
                    value={cloudProviderId}
                    onChange={(val) => setCloudProviderId(val || '')}
                    data={providerOptions}
                  />
                  <TextInput
                    size="xs"
                    label="云端 TTS 接口地址"
                    placeholder="例如 https://api.openai.com/v1/audio/speech 或自建网关"
                    value={cloudBaseUrl}
                    onChange={(e) => setCloudBaseUrl(e.currentTarget.value)}
                  />
                  <Group align="flex-end" gap="xs" wrap="nowrap">
                    <PasswordInput
                      size="xs"
                      style={{ flex: 1 }}
                      label={cfg?.cloud_api_key_set ? `API Key（当前：${cfg.cloud_api_key_masked || '已配置'}）` : 'API Key'}
                      placeholder={cfg?.cloud_api_key_set ? '留空保持当前密钥不变' : 'sk-...'}
                      value={cloudApiKey}
                      onChange={(e) => setCloudApiKey(e.currentTarget.value)}
                    />
                    {cfg?.cloud_api_key_set && (
                      <Button type="button" size="xs" variant="subtle" color="red" onClick={() => { void handleSave(true) }} disabled={saving}>
                        清除密钥
                      </Button>
                    )}
                  </Group>
                  <Group grow gap="xs">
                    <TextInput
                      size="xs"
                      label="模型 (model)"
                      placeholder="如 qwen-tts / tts-1"
                      value={cloudModel}
                      onChange={(e) => setCloudModel(e.currentTarget.value)}
                    />
                    <TextInput
                      size="xs"
                      label="默认音色 (voice)"
                      placeholder="如 Serena / alloy"
                      value={cloudVoice}
                      onChange={(e) => setCloudVoice(e.currentTarget.value)}
                    />
                  </Group>
                  <Group grow gap="xs">
                    <TextInput
                      size="xs"
                      label="语言参数 (可选)"
                      placeholder="如 Chinese（Qwen-TTS 建议填）"
                      value={cloudLanguage}
                      onChange={(e) => setCloudLanguage(e.currentTarget.value)}
                    />
                    <Select
                      size="xs"
                      label="默认语速"
                      allowDeselect={false}
                      value={RATE_OPTIONS.some((o) => o.value === defaultRate) ? defaultRate : '1.05'}
                      onChange={(val) => { if (val) setDefaultRate(val) }}
                      data={RATE_OPTIONS}
                    />
                  </Group>
                  <Group grow gap="xs">
                    <TextInput
                      size="xs"
                      label="女声映射 (可选)"
                      placeholder="留空用默认音色"
                      value={cloudFemaleVoice}
                      onChange={(e) => setCloudFemaleVoice(e.currentTarget.value)}
                    />
                    <TextInput
                      size="xs"
                      label="男声映射 (可选)"
                      placeholder="留空用默认音色"
                      value={cloudMaleVoice}
                      onChange={(e) => setCloudMaleVoice(e.currentTarget.value)}
                    />
                  </Group>
                </>
              )}

              {showLocalVoiceForm && femaleVoiceOptions.length > 0 && maleVoiceOptions.length > 0 && (
                <Stack gap="xs">
                  <Group align="flex-end" gap={6} wrap="nowrap">
                    <Select
                      size="xs"
                      style={{ flex: 1, minWidth: 0 }}
                      label={defaultVoice === 'female' ? '本机离线女声（当前默认）' : '本机离线女声'}
                      allowDeselect={false}
                      value={localFemaleSid}
                      onChange={(val) => { if (val) setLocalFemaleSid(val) }}
                      data={femaleVoiceOptions}
                    />
                    <Tooltip label="试听所选本机女声">
                      <ActionIcon
                        type="button"
                        size={36}
                        variant="light"
                        color={previewTarget === 'local-female' ? 'red' : 'teal'}
                        aria-label="试听本机女声"
                        aria-pressed={previewTarget === 'local-female'}
                        onClick={() => { void handlePreview('local-female') }}
                      >
                        {previewTarget === 'local-female' ? <IconPlayerStop size={15} /> : <IconPlayerPlay size={15} />}
                      </ActionIcon>
                    </Tooltip>
                  </Group>
                  <Group align="flex-end" gap={6} wrap="nowrap">
                    <Select
                      size="xs"
                      style={{ flex: 1, minWidth: 0 }}
                      label={defaultVoice === 'male' ? '本机离线男声（当前默认）' : '本机离线男声'}
                      allowDeselect={false}
                      value={localMaleSid}
                      onChange={(val) => { if (val) setLocalMaleSid(val) }}
                      data={maleVoiceOptions}
                    />
                    <Tooltip label="试听所选本机男声">
                      <ActionIcon
                        type="button"
                        size={36}
                        variant="light"
                        color={previewTarget === 'local-male' ? 'red' : 'teal'}
                        aria-label="试听本机男声"
                        aria-pressed={previewTarget === 'local-male'}
                        onClick={() => { void handlePreview('local-male') }}
                      >
                        {previewTarget === 'local-male' ? <IconPlayerStop size={15} /> : <IconPlayerPlay size={15} />}
                      </ActionIcon>
                    </Tooltip>
                  </Group>
                </Stack>
              )}

              {!showCloudForm && (
                <Select
                  size="xs"
                  label="默认语速"
                  allowDeselect={false}
                  value={RATE_OPTIONS.some((o) => o.value === defaultRate) ? defaultRate : '1.05'}
                  onChange={(val) => { if (val) setDefaultRate(val) }}
                  data={RATE_OPTIONS}
                />
              )}

              <Group justify="flex-end" gap="xs" mt={4}>
                <Button
                  type="button"
                  size="xs"
                  variant="light"
                  color={previewTarget === 'active' ? 'red' : 'teal'}
                  aria-pressed={previewTarget === 'active'}
                  leftSection={previewTarget === 'active' ? <IconPlayerStop size={13} /> : <IconPlayerPlay size={13} />}
                  onClick={() => { void handlePreview('active') }}
                >
                  {previewTarget === 'active' ? '停止试听' : '试听当前配置'}
                </Button>
                <Button type="submit" size="xs" loading={saving}>
                  保存配置
                </Button>
              </Group>
            </Stack>
          </form>
        </Collapse>
      </div>
    </Card>
  )
}
