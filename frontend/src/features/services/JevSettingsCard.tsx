import { useCallback, useEffect, useId, useRef, useState, type FormEvent } from 'react'
import { Alert, Badge, Button, Card, Code, Group, PasswordInput, SegmentedControl, Select, Stack, Text, TextInput } from '@mantine/core'
import { IconCpu, IconRefresh, IconRotateClockwise, IconSparkles, IconTrash } from '@tabler/icons-react'
import { notifications } from '@mantine/notifications'
import { api, type SystemOneConfig, type SystemOneConfigPatch, type SystemOneTestDetails } from '../../api/client'
import { resetQuickConfirmDecisionCache } from '../../components/QuickConfirmBar'

const DEFAULT_SYSTEMONE_URL = 'https://api.typesafe.ai/v1/systemone'
const DEFAULT_SYSTEMONE_MODEL = 'jev-latest'

const errorMessage = (error: unknown) => error instanceof Error ? error.message : '请求失败，请重试'

function validateStandaloneUrl(raw: string): string {
  const trimmed = raw.trim()
  if (!trimmed) return ''
  try {
    const parsed = new URL(trimmed)
    if ((parsed.protocol !== 'http:' && parsed.protocol !== 'https:') || !parsed.host || parsed.username || parsed.password || parsed.hash) {
      return '请输入 http:// 或 https:// 开头的有效完整接口 URL（不含凭据和锚点）'
    }
    return ''
  } catch {
    return '请输入 http:// 或 https:// 开头的有效完整接口 URL'
  }
}

function isPrivateEndpointUrl(raw: string): boolean {
  const trimmed = raw.trim()
  if (!trimmed) return false
  try {
    const host = new URL(trimmed).hostname.toLowerCase()
    if (host === 'localhost' || host === '::1' || host.endsWith('.local') || host.endsWith('.internal') || host.endsWith('.lan')) {
      return true
    }
    const ipv4 = host.match(/^(\d{1,3})\.(\d{1,3})\.(\d{1,3})\.(\d{1,3})$/)
    if (!ipv4) return false
    const [a, b] = [Number(ipv4[1]), Number(ipv4[2])]
    return a === 127 || a === 10 || (a === 192 && b === 168) || (a === 172 && b >= 16 && b <= 31) || (a === 100 && b >= 64 && b <= 127)
  } catch {
    return false
  }
}

export function SystemOneSettingsCard() {
  const headingId = useId()
  const urlInputRef = useRef<HTMLInputElement>(null)
  const [config, setConfig] = useState<SystemOneConfig | null>(null)
  const [mode, setMode] = useState<SystemOneConfig['mode']>('official')
  const [model, setModel] = useState('')
  const [customUrl, setCustomUrl] = useState(DEFAULT_SYSTEMONE_URL)
  const [customModel, setCustomModel] = useState(DEFAULT_SYSTEMONE_MODEL)
  const [urlError, setUrlError] = useState('')
  const [inputKey, setInputKey] = useState('')
  const [models, setModels] = useState<Array<{ id: string; label: string }>>([])
  const [modelError, setModelError] = useState('')
  const [loading, setLoading] = useState(true)
  const [loadingModels, setLoadingModels] = useState(false)
  const [busy, setBusy] = useState<'save' | 'test' | 'clear' | null>(null)
  const [testResult, setTestResult] = useState<SystemOneTestDetails | null>(null)

  const syncStandaloneInputs = useCallback((value: SystemOneConfig) => {
    const defUrl = value.default_url || DEFAULT_SYSTEMONE_URL
    const defModel = value.default_model || DEFAULT_SYSTEMONE_MODEL
    setCustomUrl(value.custom_url?.trim() || defUrl)
    setCustomModel(value.custom_model?.trim() || defModel)
    setUrlError('')
  }, [])

  useEffect(() => {
    let mounted = true
    void api.getSystemOneConfig().then(value => {
      if (!mounted) return
      setConfig(value)
      setMode(value.mode)
      setModel(value.model)
      syncStandaloneInputs(value)
    }).catch(error => notifications.show({ color: 'red', message: errorMessage(error) }))
      .finally(() => { if (mounted) setLoading(false) })
    return () => { mounted = false }
  }, [syncStandaloneInputs])

  const loadModels = useCallback(async () => {
    setLoadingModels(true)
    setModelError('')
    setModels([])
    try {
      const value = await api.getSystemOneModels()
      setModels(value.items)
      setConfig(current => current ? { ...current, gateway_type: value.gateway_type, gateway_url: value.gateway_url, gateway_configured: true } : current)
      if (!value.items.length) setModelError('当前网关没有可用的决策模型，请先在网关中启用决策模型。')
    } catch (error) {
      setModelError(errorMessage(error))
    } finally { setLoadingModels(false) }
  }, [])

  useEffect(() => { if (!loading && mode === 'gateway') void loadModels() }, [loading, mode, loadModels])

  const defaultUrl = config?.default_url || DEFAULT_SYSTEMONE_URL
  const defaultModel = config?.default_model || DEFAULT_SYSTEMONE_MODEL
  const trimmedUrl = customUrl.trim()
  const trimmedModel = customModel.trim()
  const isDefaultStandalone = (!trimmedUrl || trimmedUrl === defaultUrl) && (!trimmedModel || trimmedModel === defaultModel)
  const effectiveStandaloneUrl = trimmedUrl || defaultUrl
  const privateCustomEndpoint = Boolean(trimmedUrl && trimmedUrl !== defaultUrl && isPrivateEndpointUrl(effectiveStandaloneUrl))

  const payload = (): SystemOneConfigPatch => {
    if (mode === 'gateway') {
      return { mode, model }
    }
    const normalizedUrl = !trimmedUrl || trimmedUrl === defaultUrl ? '' : trimmedUrl
    const normalizedModel = !trimmedModel || trimmedModel === defaultModel ? '' : trimmedModel
    const prevCustomUrl = config?.custom_url?.trim() || ''
    const prevCustomModel = config?.custom_model?.trim() || ''
    return {
      mode,
      ...(normalizedUrl !== prevCustomUrl ? { custom_url: normalizedUrl } : {}),
      ...(normalizedModel !== prevCustomModel ? { custom_model: normalizedModel } : {}),
      ...(inputKey.trim() ? { api_key: inputKey.trim() } : {}),
    }
  }

  const validateBeforeAction = () => {
    if (mode === 'official') {
      const err = validateStandaloneUrl(customUrl)
      if (err) {
        setUrlError(err)
        urlInputRef.current?.focus()
        return false
      }
    }
    return true
  }

  const save = async (event?: FormEvent) => {
    event?.preventDefault()
    if (!validateBeforeAction()) return
    setBusy('save')
    try {
      const saved = await api.updateSystemOneConfig(payload())
      setConfig(saved)
      syncStandaloneInputs(saved)
      resetQuickConfirmDecisionCache()
      setInputKey('')
      setTestResult(null)
      notifications.show({ color: 'teal', message: '决策模型配置已保存' })
    } catch (error) { notifications.show({ color: 'red', message: errorMessage(error) }) }
    finally { setBusy(null) }
  }
  const clearKey = async () => {
    setBusy('clear')
    try {
      const saved = await api.updateSystemOneConfig({ mode: 'official', api_key: null })
      setConfig(saved)
      resetQuickConfirmDecisionCache()
      setInputKey('')
      setTestResult(null)
      notifications.show({ color: 'gray', message: '已清除保存的决策模型独立 Key' })
    } catch (error) { notifications.show({ color: 'red', message: errorMessage(error) }) }
    finally { setBusy(null) }
  }
  const test = async () => {
    if (!validateBeforeAction()) return
    setBusy('test')
    setTestResult(null)
    try {
      const result = await api.testSystemOneConnection(payload())
      setTestResult(result.details)
      notifications.show({ color: 'teal', message: '决策模型连通性测试通过' })
    } catch (error) { notifications.show({ color: 'red', message: errorMessage(error) }) }
    finally { setBusy(null) }
  }
  const resetToOfficialDefaults = () => {
    setCustomUrl(defaultUrl)
    setCustomModel(defaultModel)
    setUrlError('')
    setTestResult(null)
  }

  const valid = mode === 'gateway'
    ? Boolean(config?.gateway_configured && models.some(item => item.id === model) && !loadingModels && !modelError)
    : Boolean(privateCustomEndpoint || inputKey.trim() || config?.masked_key)
  const disabled = loading || Boolean(busy) || !config

  return <Card withBorder radius="md" p="md" style={{ background: 'var(--astr-surface)' }}>
    <form aria-labelledby={headingId} onSubmit={event => void save(event)} noValidate>
      <Group justify="space-between" mb="md">
        <Group gap="xs"><IconCpu size={18} /><div>
          <Text id={headingId} fw={600} size="sm">决策模型服务</Text>
          <Text size="xs" c="dimmed">用于自动判断待发队列是否需要人工确认、多助手群聊接力路由、SSH 只读脚本审核与智能浏览器动作决策。</Text>
        </div></Group>
        <Badge size="xs" variant="light" color={config?.configured ? 'teal' : 'gray'}>{config?.configured ? '已配置' : '未配置'}</Badge>
      </Group>
      <Stack gap="sm">
        <SegmentedControl fullWidth aria-label="决策模型连接方式" value={mode} disabled={disabled} onChange={value => { setMode(value as SystemOneConfig['mode']); setTestResult(null) }} data={[
          { value: 'gateway', label: '通过 LLM 网关' }, { value: 'official', label: '独立决策模型' },
        ]} />
        {mode === 'gateway' ? <>
          <Text size="xs" c="dimmed">使用当前 LLM 网关的地址和密钥。</Text>
          <Text size="xs">{config?.gateway_type === 'magpie' ? 'Magpie' : 'OpenCodeX'} · {config?.gateway_url}</Text>
          <Group align="flex-end">
            <Select style={{ flex: 1 }} label="决策模型" placeholder={loadingModels ? '正在读取模型…' : '选择模型'} searchable value={model} onChange={value => { setModel(value || ''); setTestResult(null) }} disabled={disabled || loadingModels} data={models.map(item => ({ value: item.id, label: item.label === item.id ? item.id : `${item.label} · ${item.id}` }))} nothingFoundMessage="没有匹配的模型" />
            <Button type="button" variant="subtle" leftSection={<IconRefresh size={14} />} onClick={() => void loadModels()} loading={loadingModels} disabled={disabled}>刷新模型</Button>
          </Group>
          {modelError && <Alert color="red">{modelError}</Alert>}
          {!modelError && !loadingModels && model && !models.some(item => item.id === model) && <Text size="xs" c="orange">当前网关未提供已选模型 {model}，请重新选择。</Text>}
        </> : <>
          <Group justify="space-between" align="center">
            <Text size="xs" c="dimmed">默认指向官方 System One 接口，也可修改为自建或第三方兼容 /v1/systemone 协议的端点。</Text>
            {!isDefaultStandalone && (
              <Button type="button" size="compact-xs" variant="subtle" color="gray" leftSection={<IconRotateClockwise size={13} />} onClick={resetToOfficialDefaults} disabled={disabled}>
                恢复官方默认
              </Button>
            )}
          </Group>
          <TextInput
            ref={urlInputRef}
            name="custom_url"
            type="url"
            label="决策模型接口 URL"
            description="支持官方地址或任意兼容 System One 协议的完整接口 URL（留空自动回退官方默认地址）。"
            placeholder={defaultUrl}
            value={customUrl}
            error={urlError || undefined}
            autoComplete="url"
            autoCorrect="off"
            autoCapitalize="none"
            spellCheck={false}
            enterKeyHint="next"
            onChange={event => {
              const next = event.currentTarget.value
              setCustomUrl(next)
              setTestResult(null)
              if (urlError && !validateStandaloneUrl(next)) {
                setUrlError('')
              }
            }}
            onBlur={() => setUrlError(validateStandaloneUrl(customUrl))}
            disabled={disabled}
          />
          <TextInput
            name="custom_model"
            type="text"
            label="模型名称"
            description="留空默认使用 jev-latest；接入自建或第三方兼容接口时可改为对应决策模型 ID。"
            placeholder={defaultModel}
            value={customModel}
            autoComplete="off"
            autoCorrect="off"
            autoCapitalize="none"
            spellCheck={false}
            enterKeyHint="next"
            onChange={event => { setCustomModel(event.currentTarget.value); setTestResult(null) }}
            disabled={disabled}
          />
          {config?.masked_key && <Group justify="space-between">
            <Text size="xs">已保存的独立 Key：<Code>{config.masked_key}</Code></Text>
            <Button type="button" size="xs" variant="subtle" color="red" leftSection={<IconTrash size={14} />} onClick={() => void clearKey()} loading={busy === 'clear'} disabled={disabled}>清除独立 Key</Button>
          </Group>}
          <PasswordInput
            name="api_key"
            label="决策模型 API Key"
            description={privateCustomEndpoint ? '检测到本地或内网接口，如服务无需鉴权可留空。' : undefined}
            placeholder={config?.masked_key ? '留空保留已保存的 Key' : privateCustomEndpoint ? '选填（本地/内网免鉴权可留空）' : '填写决策模型 API Key'}
            value={inputKey}
            autoComplete="off"
            enterKeyHint="done"
            onChange={event => { setInputKey(event.currentTarget.value); setTestResult(null) }}
            disabled={disabled}
          />
        </>}
        <Group justify="flex-end">
          <Button type="button" variant="light" onClick={() => void test()} loading={busy === 'test'} disabled={disabled || !valid}>测试连通性</Button>
          <Button type="submit" loading={busy === 'save'} disabled={disabled || !valid}>保存配置</Button>
        </Group>
        {testResult && <Alert color="teal" title="决策模型判定结果" icon={<IconSparkles size={16} />} role="status" aria-live="polite">
          <Text size="xs">推荐组件：<b>{testResult.component}</b>{typeof testResult.confidence === 'number' && <> · 置信度：<b>{(testResult.confidence * 100).toFixed(0)}%</b></>}{testResult.usage && <> · Token：{testResult.usage.input_tokens ?? 0} 输入 / {testResult.usage.output_tokens ?? 0} 输出</>}</Text>
        </Alert>}
      </Stack>
    </form>
  </Card>
}
