import { useCallback, useEffect, useMemo, useState } from 'react'
import {
  Autocomplete,
  Button,
  Checkbox,
  Group,
  PasswordInput,
  SegmentedControl,
  Select,
  Stack,
  Switch,
  TextInput,
} from '@mantine/core'
import { notifications } from '@mantine/notifications'
import {
  IconBrain,
  IconCheck,
  IconCpu,
  IconEdit,
  IconLoader2,
  IconPlugConnected,
  IconPlus,
  IconRefresh,
  IconServer,
  IconShieldCheck,
  IconSparkles,
  IconTrash,
  IconX,
} from '@tabler/icons-react'
import {
  api,
  type AiProvider,
  type AiProviderProtocol,
  type AiProviderVendor,
  type AiProvidersConfig,
} from '../../api/client'
import { useAstrorderStore } from '../../state/store'
import {
  AI_PROVIDERS_SYNC_KEY,
  broadcastAiProvidersSync,
} from '../meetings/meetingSessionStore'
import { openOnboardingWizard } from '../office/OnboardingWizard'
import { useSettingsMode } from '../settings/settingsMode'

interface ProviderPreset {
  id: string
  label: string
  name: string
  protocol: AiProviderProtocol
  vendor: AiProviderVendor
  baseUrl: string
  managementUrl?: string
  defaultModels?: string[]
}

const PROVIDER_PRESETS: ProviderPreset[] = [
  {
    id: 'openai',
    label: 'OpenAI',
    name: 'OpenAI',
    protocol: 'openai',
    vendor: '',
    baseUrl: 'https://api.openai.com/v1',
    defaultModels: ['gpt-4.1-mini', 'gpt-4o-mini'],
  },
  {
    id: 'gemini',
    label: 'Google Gemini',
    name: 'Google Gemini',
    protocol: 'gemini',
    vendor: '',
    baseUrl: 'https://generativelanguage.googleapis.com/v1beta',
    defaultModels: ['gemini-2.5-flash', 'gemini-2.5-pro'],
  },
  {
    id: 'deepseek',
    label: 'DeepSeek',
    name: 'DeepSeek',
    protocol: 'openai',
    vendor: '',
    baseUrl: 'https://api.deepseek.com/v1',
    defaultModels: ['deepseek-chat', 'deepseek-reasoner'],
  },
  {
    id: 'qwen',
    label: '通义千问',
    name: '通义千问',
    protocol: 'openai',
    vendor: '',
    baseUrl: 'https://dashscope.aliyuncs.com/compatible-mode/v1',
    defaultModels: ['qwen-plus', 'qwen-turbo'],
  },
  {
    id: 'openrouter',
    label: 'OpenRouter',
    name: 'OpenRouter',
    protocol: 'openai',
    vendor: '',
    baseUrl: 'https://openrouter.ai/api/v1',
  },
  {
    id: 'magpie',
    label: 'Magpie 网关',
    name: 'Magpie 网关',
    protocol: 'openai',
    vendor: 'magpie',
    baseUrl: '',
    managementUrl: '',
  },
  {
    id: 'opencodex',
    label: 'OpenCodeX 网关',
    name: 'OpenCodeX 网关',
    protocol: 'openai',
    vendor: 'opencodex',
    baseUrl: '',
    managementUrl: '',
  },
  {
    id: 'custom',
    label: '自定义兼容接口',
    name: '',
    protocol: 'openai',
    vendor: '',
    baseUrl: '',
  },
]

interface EditorState {
  id?: string
  name: string
  protocol: AiProviderProtocol
  vendor: AiProviderVendor
  baseUrl: string
  apiKey: string
  apiKeySet: boolean
  maskedKey: string
  managementUrl: string
  managementKey: string
  managementKeySet: boolean
  maskedManagementKey: string
  models: string[]
  enabled: boolean
  sensitiveSafe: boolean
  sensitiveSafeTouched: boolean
  testModel: string
}

function isLikelyPrivateUrl(rawUrl: string): boolean {
  try {
    const host = new URL(rawUrl.trim()).hostname.toLowerCase()
    if (!host) return false
    if (host === 'localhost' || host === '127.0.0.1' || host === '::1') return true
    if (host.endsWith('.local') || host.endsWith('.internal') || host.endsWith('.lan')) return true
    if (/^10\./.test(host) || /^192\.168\./.test(host) || /^172\.(1[6-9]|2\d|3[01])\./.test(host)) return true
    return false
  } catch {
    return false
  }
}

function emptyEditor(): EditorState {
  return {
    name: '',
    protocol: 'openai',
    vendor: '',
    baseUrl: '',
    apiKey: '',
    apiKeySet: false,
    maskedKey: '',
    managementUrl: '',
    managementKey: '',
    managementKeySet: false,
    maskedManagementKey: '',
    models: [],
    enabled: true,
    sensitiveSafe: false,
    sensitiveSafeTouched: false,
    testModel: '',
  }
}

function editorFromProvider(p: AiProvider): EditorState {
  const vendor: AiProviderVendor =
    p.vendor === 'magpie' || p.vendor === 'opencodex' ? p.vendor : ''
  return {
    id: p.id,
    name: p.name,
    protocol: p.protocol === 'gemini' ? 'gemini' : 'openai',
    vendor,
    baseUrl: p.base_url,
    apiKey: '',
    apiKeySet: p.api_key_set,
    maskedKey: p.masked_key || '',
    managementUrl: p.management_url || '',
    managementKey: '',
    managementKeySet: Boolean(p.management_key_set),
    maskedManagementKey: p.masked_management_key || '',
    models: Array.isArray(p.models) ? [...p.models] : [],
    enabled: p.enabled,
    sensitiveSafe: Boolean(p.sensitive_safe),
    sensitiveSafeTouched: true,
    testModel: p.models?.[0] || '',
  }
}

function displayHost(rawUrl: string): string {
  try {
    return new URL(rawUrl).host
  } catch {
    return rawUrl || '未填写地址'
  }
}

function protocolBadgeLabel(protocol: string): string {
  if (protocol === 'agent') return '免 Key · Agent 直连'
  return protocol === 'gemini' ? 'Gemini 兼容' : 'OpenAI 兼容'
}

function vendorBadgeLabel(vendor?: string): string {
  if (vendor === 'magpie') return 'Magpie'
  if (vendor === 'opencodex') return 'OpenCodeX'
  return ''
}

export function AiProvidersSettingsSection() {
  const { mode: settingsMode, managedByWorkbench } = useSettingsMode()
  const isAdvancedSettings = !managedByWorkbench || settingsMode === 'advanced'
  const agentsMap = useAstrorderStore((s) => s.agents)
  const [config, setConfig] = useState<AiProvidersConfig>({
    providers: [],
    default_provider_id: '',
    default_model: '',
    default_reasoning: 'low',
    effective_configured: false,
  })
  const [loading, setLoading] = useState(true)

  // Default universal model bar state
  const [universalSource, setUniversalSource] = useState<'api' | 'agent'>('api')
  const [defaultProviderId, setDefaultProviderId] = useState('')
  const [defaultModel, setDefaultModel] = useState('')
  const [defaultReasoning, setDefaultReasoning] = useState('low')
  const [savingDefault, setSavingDefault] = useState(false)
  const [testingDefault, setTestingDefault] = useState(false)

  // Semantic retrieval embedding model bar state
  const [embeddingProviderId, setEmbeddingProviderId] = useState('')
  const [embeddingModel, setEmbeddingModel] = useState('')
  const [savingEmbedding, setSavingEmbedding] = useState(false)
  const [testingEmbedding, setTestingEmbedding] = useState(false)
  const [embeddingTestFeedback, setEmbeddingTestFeedback] = useState<{ ok: boolean; text: string } | null>(null)

  // Agent-backed (keyless) universal model bar state
  const [selectedAgentId, setSelectedAgentId] = useState('')
  const [agentModels, setAgentModels] = useState<string[]>([])
  const [agentModel, setAgentModel] = useState('')
  const [agentSensitiveSafe, setAgentSensitiveSafe] = useState(false)
  const [fetchingAgentModels, setFetchingAgentModels] = useState(false)
  const [savingAgentDefault, setSavingAgentDefault] = useState(false)
  const [testingAgentDefault, setTestingAgentDefault] = useState(false)

  // Provider editor state (inline create / edit)
  const [editorMode, setEditorMode] = useState<'closed' | 'create' | 'edit'>('closed')
  const [editor, setEditor] = useState<EditorState>(emptyEditor)
  const [manualModelInput, setManualModelInput] = useState('')
  const [modelFilter, setModelFilter] = useState('')
  const [fetchingEditorModels, setFetchingEditorModels] = useState(false)
  const [testingEditor, setTestingEditor] = useState(false)
  const [editorTestFeedback, setEditorTestFeedback] = useState<{ ok: boolean; text: string } | null>(null)
  const [savingProvider, setSavingProvider] = useState(false)

  // Per-row actions
  const [fetchingRowId, setFetchingRowId] = useState<string | null>(null)
  const [togglingRowId, setTogglingRowId] = useState<string | null>(null)
  const [deletingRowId, setDeletingRowId] = useState<string | null>(null)

  const availableAgents = useMemo(() => {
    const all = Object.values(agentsMap)
    const active = all.filter((a) => a.status === 'ready')
    const pool = active.length > 0 ? active : all
    return [...pool].sort((a, b) => {
      const aLocal = !a.connection_id || a.connection_id === 'local' ? 0 : 1
      const bLocal = !b.connection_id || b.connection_id === 'local' ? 0 : 1
      if (aLocal !== bLocal) return aLocal - bLocal
      const aReady = a.status === 'ready' ? 0 : 1
      const bReady = b.status === 'ready' ? 0 : 1
      if (aReady !== bReady) return aReady - bReady
      return a.name.localeCompare(b.name)
    })
  }, [agentsMap])

  const applyConfig = useCallback((next: AiProvidersConfig) => {
    setConfig(next)
    setDefaultProviderId(next.default_provider_id || '')
    setDefaultModel(next.default_model || '')
    setDefaultReasoning(next.default_reasoning || 'low')
    setEmbeddingProviderId(next.embedding_provider_id || '')
    setEmbeddingModel(next.embedding_model || '')
    const defProv = next.providers.find((p) => p.id === next.default_provider_id)
    if (defProv?.protocol === 'agent') {
      setUniversalSource('agent')
      if (defProv.agent_id) {
        setSelectedAgentId(defProv.agent_id)
      }
      setAgentModel(next.default_model || defProv.models?.[0] || '')
      if (defProv.models?.length) {
        setAgentModels(defProv.models)
      }
    } else if (next.providers.filter((p) => p.enabled && p.protocol !== 'agent').length === 0) {
      // No HTTP provider yet — default to keyless Agent mode if an Agent is connected
      const hasAnyAgent = Object.keys(useAstrorderStore.getState().agents).length > 0
      setUniversalSource(hasAnyAgent ? 'agent' : 'api')
    } else {
      setUniversalSource('api')
    }
  }, [])

  const load = useCallback(async () => {
    setLoading(true)
    try {
      const res = await api.getAiProviders()
      applyConfig(res)
    } catch (error: unknown) {
      notifications.show({
        color: 'red',
        message: error instanceof Error ? error.message : '读取 AI 供应商配置失败',
      })
    } finally {
      setLoading(false)
    }
  }, [applyConfig])

  useEffect(() => {
    void load()
    const onGatewayChanged = (event: Event) => {
      const detail = (event as CustomEvent<{ source?: string }>).detail
      if (detail?.source === 'ai-providers') return
      void load()
    }
    const onStorage = (event: StorageEvent) => {
      if (event.key === AI_PROVIDERS_SYNC_KEY) {
        void load()
      }
    }
    window.addEventListener('astrorder:gateway-config-changed', onGatewayChanged)
    window.addEventListener('storage', onStorage)
    return () => {
      window.removeEventListener('astrorder:gateway-config-changed', onGatewayChanged)
      window.removeEventListener('storage', onStorage)
    }
  }, [load])

  const enabledProviders = useMemo(
    () => config.providers.filter((p) => p.enabled),
    [config.providers],
  )

  const enabledHttpProviders = useMemo(
    () => config.providers.filter((p) => p.enabled && p.protocol !== 'agent'),
    [config.providers],
  )

  const selectedDefaultProvider = useMemo(
    () =>
      config.providers.find((p) => p.id === defaultProviderId) ||
      enabledHttpProviders[0] ||
      enabledProviders[0] ||
      null,
    [config.providers, defaultProviderId, enabledHttpProviders, enabledProviders],
  )

  const defaultModelOptions = useMemo(() => {
    const models = selectedDefaultProvider?.models || []
    return Array.from(new Set(models.filter(Boolean)))
  }, [selectedDefaultProvider])

  const selectedEmbeddingProvider = useMemo(
    () => enabledHttpProviders.find((p) => p.id === embeddingProviderId) || null,
    [enabledHttpProviders, embeddingProviderId],
  )

  const embeddingProviderSelectData = useMemo(
    () =>
      enabledHttpProviders.map((p) => {
        const suffix = p.vendor ? vendorBadgeLabel(p.vendor) : protocolBadgeLabel(p.protocol)
        return {
          value: p.id,
          label: `${p.name}（${suffix}）`,
        }
      }),
    [enabledHttpProviders],
  )

  const embeddingModelOptions = useMemo(() => {
    const models = selectedEmbeddingProvider?.models || []
    const isEmbedLike = (m: string) => {
      const lower = m.toLowerCase()
      return (
        lower === 'group/eb' ||
        lower.endsWith('/eb') ||
        lower.includes('embed') ||
        lower.includes('bge') ||
        lower.includes('gte')
      )
    }
    const embedFirst = models.filter(isEmbedLike)
    const rest = models.filter((m) => !isEmbedLike(m))
    const suggested = selectedEmbeddingProvider?.vendor === 'magpie' ? ['group/eb'] : []
    return Array.from(new Set([...suggested, ...embedFirst, ...rest].filter(Boolean)))
  }, [selectedEmbeddingProvider])

  const effectiveSelectedAgent = useMemo(
    () => availableAgents.find((a) => a.id === selectedAgentId) || availableAgents[0] || null,
    [availableAgents, selectedAgentId],
  )

  const fetchModelsForAgent = useCallback(async (agentId: string, silent = false) => {
    if (!agentId) return
    setFetchingAgentModels(true)
    try {
      const res = await api.fetchAiProviderModels({ protocol: 'agent', agent_id: agentId })
      const list = Array.isArray(res.models) ? res.models : []
      setAgentModels(list)
      setAgentModel((prev) => (prev && list.includes(prev) ? prev : prev || list[0] || ''))
      if (!silent) {
        notifications.show({
          color: 'teal',
          message: list.length > 0 ? `已读取 ${list.length} 个 Agent 可用模型` : '当前 Agent 未返回额外模型列表，可直接使用其默认模型',
        })
      }
    } catch (error: unknown) {
      if (!silent) {
        notifications.show({
          color: 'red',
          title: '读取 Agent 模型失败',
          message: error instanceof Error ? error.message : '无法读取该 Agent 的模型列表',
        })
      }
    } finally {
      setFetchingAgentModels(false)
    }
  }, [])

  useEffect(() => {
    if (universalSource !== 'agent') return
    if (!effectiveSelectedAgent) return
    if (!selectedAgentId) {
      setSelectedAgentId(effectiveSelectedAgent.id)
    }
    const savedAgentProv = config.providers.find(
      (p) => p.protocol === 'agent' && p.agent_id === effectiveSelectedAgent.id,
    )
    if (savedAgentProv) {
      setAgentSensitiveSafe(Boolean(savedAgentProv.sensitive_safe))
    } else {
      const k = (effectiveSelectedAgent.kind || '').toLowerCase()
      setAgentSensitiveSafe(k === 'codex' || k === 'codex-ssh')
    }
    if (savedAgentProv?.models?.length) {
      setAgentModels(savedAgentProv.models)
    }
    void fetchModelsForAgent(effectiveSelectedAgent.id, true)
  }, [universalSource, effectiveSelectedAgent?.id]) // eslint-disable-line react-hooks/exhaustive-deps

  const handleSaveAgentDefault = async () => {
    if (!effectiveSelectedAgent) return
    setSavingAgentDefault(true)
    try {
      const chosenModel = agentModel.trim()
      const mergedModels = Array.from(new Set([...agentModels, ...(chosenModel ? [chosenModel] : [])]))
      const res = await api.saveAiProvider({
        name: `${effectiveSelectedAgent.name}（免 Key 直连）`,
        protocol: 'agent',
        agent_id: effectiveSelectedAgent.id,
        agent_kind: effectiveSelectedAgent.kind,
        models: mergedModels,
        enabled: true,
        sensitive_safe: agentSensitiveSafe,
        set_as_default: true,
        default_model: chosenModel || mergedModels[0] || '',
      })
      applyConfig(res.config)
      broadcastAiProvidersSync()
      notifications.show({
        color: 'teal',
        message: `已将通用模型直连至「${effectiveSelectedAgent.name}」（免 API Key）`,
        icon: <IconCheck size={16} />,
      })
    } catch (error: unknown) {
      notifications.show({
        color: 'red',
        message: error instanceof Error ? error.message : '保存免 Key 直连设置失败',
      })
    } finally {
      setSavingAgentDefault(false)
    }
  }

  const handleTestAgentDefault = async () => {
    if (!effectiveSelectedAgent) return
    setTestingAgentDefault(true)
    try {
      const res = await api.testAiProvider({
        protocol: 'agent',
        agent_id: effectiveSelectedAgent.id,
        model: agentModel.trim() || undefined,
      })
      notifications.show({
        color: 'teal',
        title: 'Agent 免 Key 直连正常',
        message: `${effectiveSelectedAgent.name}${res.model ? ` · ${res.model}` : ''}${res.latency_ms ? `（${res.latency_ms}ms）` : ''}`,
      })
    } catch (error: unknown) {
      notifications.show({
        color: 'red',
        title: 'Agent 直连测试失败',
        message: error instanceof Error ? error.message : '调用所选 Agent 失败',
      })
    } finally {
      setTestingAgentDefault(false)
    }
  }

  const openCreateEditor = () => {
    setEditor(emptyEditor())
    setManualModelInput('')
    setModelFilter('')
    setEditorTestFeedback(null)
    setEditorMode('create')
  }

  const openEditEditor = (provider: AiProvider) => {
    setEditor(editorFromProvider(provider))
    setManualModelInput('')
    setModelFilter('')
    setEditorTestFeedback(null)
    setEditorMode('edit')
  }

  const closeEditor = () => {
    setEditorMode('closed')
    setEditorTestFeedback(null)
  }

  const applyPreset = (preset: ProviderPreset) => {
    setEditor((prev) => ({
      ...prev,
      name: preset.name,
      protocol: preset.protocol,
      vendor: preset.vendor,
      baseUrl: preset.baseUrl,
      managementUrl: preset.managementUrl ?? '',
      models: preset.defaultModels ? [...preset.defaultModels] : prev.models,
      testModel: preset.defaultModels?.[0] || prev.testModel,
    }))
    setEditorTestFeedback(null)
  }

  const handleSaveDefault = async () => {
    if (!defaultProviderId || !defaultModel.trim()) return
    setSavingDefault(true)
    try {
      const updated = await api.setDefaultAiProvider({
        provider_id: defaultProviderId,
        model: defaultModel.trim(),
        reasoning: defaultReasoning,
      })
      applyConfig(updated)
      broadcastAiProvidersSync()
      notifications.show({
        color: 'teal',
        message: '默认通用模型已保存',
        icon: <IconCheck size={16} />,
      })
    } catch (error: unknown) {
      notifications.show({
        color: 'red',
        message: error instanceof Error ? error.message : '保存默认模型失败',
      })
    } finally {
      setSavingDefault(false)
    }
  }

  const handleTestDefault = async () => {
    if (!defaultProviderId || !defaultModel.trim()) return
    setTestingDefault(true)
    try {
      const res = await api.testAiProvider({
        provider_id: defaultProviderId,
        model: defaultModel.trim(),
        reasoning: defaultReasoning,
      })
      notifications.show({
        color: 'teal',
        title: '默认模型连接正常',
        message: `${res.model || defaultModel}${res.latency_ms ? `（${res.latency_ms}ms）` : ''}`,
      })
    } catch (error: unknown) {
      notifications.show({
        color: 'red',
        title: '连接测试失败',
        message: error instanceof Error ? error.message : '调用默认模型失败',
      })
    } finally {
      setTestingDefault(false)
    }
  }

  const handleSaveEmbedding = async (clearOverride = false) => {
    const nextProviderId = clearOverride ? '' : embeddingProviderId
    const nextModel = clearOverride ? '' : embeddingModel.trim()
    if (!clearOverride && (!nextProviderId || !nextModel)) return
    setSavingEmbedding(true)
    setEmbeddingTestFeedback(null)
    try {
      const updated = await api.setEmbeddingAiProvider({
        provider_id: nextProviderId,
        model: nextModel,
      })
      applyConfig(updated)
      broadcastAiProvidersSync()
      notifications.show({
        color: 'teal',
        message: clearOverride
          ? '已恢复自动识别向量模型'
          : `向量模型已保存（${nextModel}）`,
        icon: <IconCheck size={16} />,
      })
    } catch (error: unknown) {
      notifications.show({
        color: 'red',
        message: error instanceof Error ? error.message : '保存向量模型失败',
      })
    } finally {
      setSavingEmbedding(false)
    }
  }

  const handleTestEmbedding = async () => {
    const useExplicit = Boolean(embeddingProviderId && embeddingModel.trim())
    if (!useExplicit && !config.effective_embedding_configured) return
    setTestingEmbedding(true)
    setEmbeddingTestFeedback(null)
    try {
      const res = await api.testEmbeddingAiProvider(
        useExplicit
          ? { provider_id: embeddingProviderId, model: embeddingModel.trim() }
          : {},
      )
      if (!res.ok) {
        const errMsg = res.error || '向量连通性测试失败'
        setEmbeddingTestFeedback({ ok: false, text: errMsg })
        notifications.show({ color: 'red', title: '向量测试失败', message: errMsg })
        return
      }
      const dimsLabel = typeof res.dims === 'number' && res.dims > 0 ? `${res.dims} 维` : ''
      const latencyLabel = typeof res.latency_ms === 'number' ? `${res.latency_ms}ms` : ''
      const summary = [res.model || embeddingModel.trim(), dimsLabel, latencyLabel].filter(Boolean).join(' · ')
      setEmbeddingTestFeedback({ ok: true, text: `连通正常 · ${summary}` })
      notifications.show({
        color: 'teal',
        title: '向量模型连通正常',
        message: summary,
      })
    } catch (error: unknown) {
      const errMsg = error instanceof Error ? error.message : '调用向量接口失败'
      setEmbeddingTestFeedback({ ok: false, text: errMsg })
      notifications.show({
        color: 'red',
        title: '向量测试失败',
        message: errMsg,
      })
    } finally {
      setTestingEmbedding(false)
    }
  }

  const handleFetchModelsForRow = async (provider: AiProvider) => {
    setFetchingRowId(provider.id)
    try {
      const res = await api.fetchAiProviderModels({ provider_id: provider.id })
      setConfig((prev) => ({
        ...prev,
        providers: prev.providers.map((p) =>
          p.id === provider.id ? { ...p, models: res.models } : p,
        ),
      }))
      if (editorMode === 'edit' && editor.id === provider.id) {
        setEditor((prev) => ({
          ...prev,
          models: res.models,
          testModel: prev.testModel || res.models[0] || '',
        }))
      }
      broadcastAiProvidersSync()
      notifications.show({
        color: 'teal',
        message: `已从「${provider.name}」拉取 ${res.count} 个模型`,
        icon: <IconCheck size={16} />,
      })
    } catch (error: unknown) {
      notifications.show({
        color: 'red',
        title: '拉取模型失败',
        message: error instanceof Error ? error.message : '无法获取模型目录',
      })
    } finally {
      setFetchingRowId(null)
    }
  }

  const handleToggleRowEnabled = async (provider: AiProvider, enabled: boolean) => {
    setTogglingRowId(provider.id)
    try {
      const res = await api.saveAiProvider({
        id: provider.id,
        name: provider.name,
        protocol: provider.protocol,
        vendor: provider.vendor || '',
        base_url: provider.base_url,
        agent_id: provider.agent_id,
        agent_kind: provider.agent_kind,
        management_url: provider.management_url || '',
        models: provider.models,
        enabled,
        sensitive_safe: Boolean(provider.sensitive_safe),
      })
      applyConfig(res.config)
      broadcastAiProvidersSync()
    } catch (error: unknown) {
      notifications.show({
        color: 'red',
        message: error instanceof Error ? error.message : '更新供应商状态失败',
      })
    } finally {
      setTogglingRowId(null)
    }
  }

  const handleToggleRowSensitiveSafe = async (provider: AiProvider, sensitiveSafe: boolean) => {
    setTogglingRowId(provider.id)
    try {
      const res = await api.saveAiProvider({
        id: provider.id,
        name: provider.name,
        protocol: provider.protocol,
        vendor: provider.vendor || '',
        base_url: provider.base_url,
        agent_id: provider.agent_id,
        agent_kind: provider.agent_kind,
        management_url: provider.management_url || '',
        models: provider.models,
        enabled: provider.enabled,
        sensitive_safe: sensitiveSafe,
      })
      applyConfig(res.config)
      broadcastAiProvidersSync()
      if (editorMode === 'edit' && editor.id === provider.id) {
        setEditor((prev) => ({ ...prev, sensitiveSafe, sensitiveSafeTouched: true }))
      }
      notifications.show({
        color: 'teal',
        message: sensitiveSafe
          ? `已将「${provider.name}」标记为脱敏 / 敏感域可用`
          : `已取消「${provider.name}」的敏感域可用标记`,
      })
    } catch (error: unknown) {
      notifications.show({
        color: 'red',
        message: error instanceof Error ? error.message : '更新脱敏通道设置失败',
      })
    } finally {
      setTogglingRowId(null)
    }
  }

  const handleDeleteRow = async (provider: AiProvider) => {
    setDeletingRowId(provider.id)
    try {
      const updated = await api.deleteAiProvider(provider.id)
      applyConfig(updated)
      if (editorMode === 'edit' && editor.id === provider.id) {
        closeEditor()
      }
      broadcastAiProvidersSync()
      notifications.show({ color: 'teal', message: `已删除供应商「${provider.name}」` })
    } catch (error: unknown) {
      notifications.show({
        color: 'red',
        message: error instanceof Error ? error.message : '删除供应商失败',
      })
    } finally {
      setDeletingRowId(null)
    }
  }

  const handleFetchModelsInEditor = async () => {
    if (!editor.baseUrl.trim()) {
      notifications.show({ color: 'red', message: '请先填写接口地址 (Base URL)' })
      return
    }
    setFetchingEditorModels(true)
    try {
      const res = await api.fetchAiProviderModels({
        provider_id: editor.id,
        protocol: editor.protocol,
        base_url: editor.baseUrl.trim(),
        api_key: editor.apiKey.trim() || undefined,
      })
      setEditor((prev) => ({
        ...prev,
        models: res.models,
        testModel: prev.testModel && res.models.includes(prev.testModel)
          ? prev.testModel
          : res.models[0] || prev.testModel,
      }))
      if (editor.id) {
        setConfig((prev) => ({
          ...prev,
          providers: prev.providers.map((p) =>
            p.id === editor.id ? { ...p, models: res.models } : p,
          ),
        }))
        broadcastAiProvidersSync()
      }
      notifications.show({
        color: 'teal',
        message: `成功拉取 ${res.count} 个可用模型`,
        icon: <IconCheck size={16} />,
      })
    } catch (error: unknown) {
      notifications.show({
        color: 'red',
        title: '拉取模型失败',
        message: error instanceof Error ? error.message : '请检查接口地址与 API Key',
      })
    } finally {
      setFetchingEditorModels(false)
    }
  }

  const handleAddManualModel = () => {
    const id = manualModelInput.trim()
    if (!id) return
    setEditor((prev) => {
      if (prev.models.includes(id)) return prev
      return {
        ...prev,
        models: [...prev.models, id],
        testModel: prev.testModel || id,
      }
    })
    setManualModelInput('')
  }

  const handleRemoveEditorModel = (id: string) => {
    setEditor((prev) => {
      const next = prev.models.filter((m) => m !== id)
      return {
        ...prev,
        models: next,
        testModel: prev.testModel === id ? next[0] || '' : prev.testModel,
      }
    })
  }

  const handleTestInEditor = async () => {
    const modelToTest = editor.testModel.trim() || editor.models[0] || ''
    if (!editor.baseUrl.trim()) {
      setEditorTestFeedback({ ok: false, text: '请先填写接口地址' })
      return
    }
    if (!modelToTest) {
      setEditorTestFeedback({ ok: false, text: '请先拉取或手动添加一个模型' })
      return
    }
    setTestingEditor(true)
    setEditorTestFeedback(null)
    try {
      const res = await api.testAiProvider({
        provider_id: editor.id,
        protocol: editor.protocol,
        base_url: editor.baseUrl.trim(),
        api_key: editor.apiKey.trim() || undefined,
        model: modelToTest,
        reasoning: defaultReasoning,
      })
      setEditorTestFeedback({
        ok: true,
        text: `连接正常 · ${res.model || modelToTest}${res.latency_ms ? ` (${res.latency_ms}ms)` : ''}`,
      })
    } catch (error: unknown) {
      setEditorTestFeedback({
        ok: false,
        text: error instanceof Error ? error.message : '测试失败',
      })
    } finally {
      setTestingEditor(false)
    }
  }

  const handleSaveProvider = async () => {
    if (!editor.baseUrl.trim()) {
      notifications.show({ color: 'red', message: '请填写接口地址 (Base URL)' })
      return
    }
    setSavingProvider(true)
    try {
      const isVendorGateway = editor.protocol === 'openai' && (editor.vendor === 'magpie' || editor.vendor === 'opencodex')
      const res = await api.saveAiProvider({
        id: editor.id,
        name: editor.name.trim(),
        protocol: editor.protocol,
        vendor: isVendorGateway ? editor.vendor : '',
        base_url: editor.baseUrl.trim(),
        ...(editor.apiKey.trim() ? { api_key: editor.apiKey.trim() } : {}),
        management_url: isVendorGateway ? editor.managementUrl.trim() : '',
        ...(isVendorGateway && editor.vendor === 'magpie' && editor.managementKey.trim()
          ? { management_key: editor.managementKey.trim() }
          : {}),
        models: editor.models,
        enabled: editor.enabled,
        sensitive_safe: editor.sensitiveSafe,
        set_as_default: config.providers.length === 0,
        default_model: editor.testModel || editor.models[0] || undefined,
      })
      applyConfig(res.config)
      broadcastAiProvidersSync()
      if (isVendorGateway) {
        window.dispatchEvent(new CustomEvent('astrorder:gateway-config-changed', { detail: { source: 'ai-providers' } }))
      }
      notifications.show({
        color: 'teal',
        message: editorMode === 'edit' ? `已更新「${res.provider.name}」` : `已添加「${res.provider.name}」`,
        icon: <IconCheck size={16} />,
      })
      closeEditor()
    } catch (error: unknown) {
      notifications.show({
        color: 'red',
        message: error instanceof Error ? error.message : '保存 AI 供应商失败',
      })
    } finally {
      setSavingProvider(false)
    }
  }

  const filteredEditorModels = useMemo(() => {
    const q = modelFilter.trim().toLowerCase()
    if (!q) return editor.models
    return editor.models.filter((m) => m.toLowerCase().includes(q))
  }, [editor.models, modelFilter])

  const defaultProviderSelectData = useMemo(
    () =>
      enabledProviders.map((p) => {
        const suffix = p.vendor ? vendorBadgeLabel(p.vendor) : protocolBadgeLabel(p.protocol)
        return {
          value: p.id,
          label: `${p.name}（${suffix}）`,
        }
      }),
    [enabledProviders],
  )

  const canSaveDefault = Boolean(defaultProviderId && defaultModel.trim())
  const isGatewayVendor =
    editor.protocol === 'openai' && (editor.vendor === 'magpie' || editor.vendor === 'opencodex')

  return (
    <>
      {/* Section 1: Default Universal Model */}
      <section className="st-section-block" aria-label="默认通用模型">
        <div className="st-section-header">
          <div>
            <div className="st-section-title-row">
              <IconSparkles size={17} stroke={1.7} />
              <span>默认通用模型</span>
            </div>
            <div className="st-section-subtitle">
              用于工作复盘、周报生成、文档精修与自动标题；会议纪要也可直接复用或在会议页单独切换模型
            </div>
          </div>
          <span className="st-status-pill">
            <span className={`st-status-dot${config.effective_configured ? ' is-ok' : ''}`} />
            <span>
              {config.effective_configured
                ? `${config.effective_provider_name || '已配置'}${config.effective_model ? ` · ${config.effective_model}` : ''}`
                : '待配置'}
            </span>
          </span>
        </div>

        <Stack gap="sm">
          <SegmentedControl
            size="xs"
            fullWidth
            aria-label="通用模型接入方式"
            value={universalSource}
            onChange={(val) => setUniversalSource(val === 'agent' ? 'agent' : 'api')}
            data={[
              { value: 'agent', label: '直连已接入 Agent（免 API Key）' },
              { value: 'api', label: '使用 API 供应商' },
            ]}
          />

          {universalSource === 'agent' ? (
            availableAgents.length === 0 ? (
              <div className="st-inline-notice" style={{ marginBottom: 0 }}>
                <span>暂未检测到已接入的 AI 助手引擎，可先通过初始化向导安装或连接本机 Agent。</span>
                <button
                  type="button"
                  className="st-text-link"
                  onClick={() => openOnboardingWizard()}
                >
                  <IconPlugConnected size={14} />
                  <span>打开初始化向导</span>
                </button>
              </div>
            ) : (
              <Stack gap="sm">
                <div className="st-section-subtitle" style={{ marginTop: 0 }}>
                  没有独立 API Key 时，直接复用已登录的 Agent 引擎及所选模型，驱动会议纪要、周报复盘、文档精修与自动标题。
                </div>
                <Group align="flex-end" wrap="nowrap">
                  <Select
                    label="对接 Agent 引擎"
                    aria-label="免 Key 直连 Agent"
                    style={{ flex: 1.25, minWidth: 0 }}
                    value={effectiveSelectedAgent?.id || null}
                    allowDeselect={false}
                    data={availableAgents.map((a) => ({
                      value: a.id,
                      label: `${a.name} · ${!a.connection_id || a.connection_id === 'local' ? '本机' : a.connection_id}`,
                    }))}
                    onChange={(val) => {
                      if (!val) return
                      setSelectedAgentId(val)
                      setAgentModel('')
                      setAgentModels([])
                      void fetchModelsForAgent(val, true)
                    }}
                  />
                  <Autocomplete
                    label="选择模型"
                    aria-label="Agent 直连默认模型"
                    style={{ flex: 1.15, minWidth: 0 }}
                    placeholder={agentModels.length > 0 ? '选择模型（留空使用引擎默认）' : '留空使用该 Agent 当前默认模型'}
                    value={agentModel}
                    data={agentModels}
                    onChange={setAgentModel}
                    rightSection={
                      effectiveSelectedAgent ? (
                        <button
                          type="button"
                          className="st-inline-icon-btn"
                          title="读取该 Agent 的可用模型列表"
                          aria-label="刷新 Agent 模型列表"
                          disabled={fetchingAgentModels}
                          onClick={() => void fetchModelsForAgent(effectiveSelectedAgent.id)}
                        >
                          {fetchingAgentModels ? (
                            <IconLoader2 size={13} className="astrorder-spin" />
                          ) : (
                            <IconRefresh size={13} />
                          )}
                        </button>
                      ) : undefined
                    }
                  />
                </Group>
                <div className="st-sensitive-toggle-box">
                  <Checkbox
                    size="xs"
                    checked={agentSensitiveSafe}
                    onChange={(e) => setAgentSensitiveSafe(e.currentTarget.checked)}
                    label="允许用于敏感域（该 Agent 已走脱敏网关或内网通道）"
                    description="勾选后，识海「工作域」等敏感域的语义预审与推演可直接调用该 Agent 通道。"
                  />
                </div>
                <Group justify="flex-end" mt={2}>
                  <Button
                    variant="default"
                    size="xs"
                    disabled={!effectiveSelectedAgent}
                    loading={testingAgentDefault}
                    onClick={() => void handleTestAgentDefault()}
                  >
                    测试连接
                  </Button>
                  <Button
                    size="xs"
                    disabled={!effectiveSelectedAgent}
                    loading={savingAgentDefault}
                    onClick={() => void handleSaveAgentDefault()}
                  >
                    保存为默认通用模型
                  </Button>
                </Group>
              </Stack>
            )
          ) : enabledProviders.length === 0 ? (
            <div className="st-inline-notice" style={{ marginBottom: 0 }}>
              <span>{loading ? '正在读取 AI 供应商配置…' : '尚未配置可用的 AI 供应商，可在下方添加，或切换至「直连已接入 Agent（免 API Key）」。'}</span>
              {!loading && editorMode === 'closed' && (
                <button type="button" className="st-text-link" onClick={openCreateEditor}>
                  <IconPlus size={14} />
                  <span>立即添加</span>
                </button>
              )}
            </div>
          ) : (
            <Stack gap="sm">
              <Group align="flex-end" wrap="nowrap">
                <Select
                  label="默认供应商"
                  aria-label="默认 AI 供应商"
                  style={{ flex: 1.25, minWidth: 0 }}
                  value={defaultProviderId || null}
                  data={defaultProviderSelectData}
                  allowDeselect={false}
                  onChange={(val) => {
                    const nextId = val || ''
                    setDefaultProviderId(nextId)
                    const nextProv = config.providers.find((p) => p.id === nextId)
                    if (nextProv && nextProv.models.length > 0 && !nextProv.models.includes(defaultModel)) {
                      setDefaultModel(nextProv.models[0])
                    }
                  }}
                />
                <Autocomplete
                  label="默认模型"
                  aria-label="默认模型名称"
                  style={{ flex: 1.15, minWidth: 0 }}
                  placeholder={defaultModelOptions.length > 0 ? '选择或输入模型 ID' : '输入模型 ID 或先拉取模型'}
                  value={defaultModel}
                  data={defaultModelOptions}
                  onChange={setDefaultModel}
                  rightSection={
                    selectedDefaultProvider ? (
                      <button
                        type="button"
                        className="st-inline-icon-btn"
                        title="从当前供应商拉取最新模型列表"
                        aria-label="刷新默认供应商模型列表"
                        disabled={fetchingRowId === selectedDefaultProvider.id}
                        onClick={() => void handleFetchModelsForRow(selectedDefaultProvider)}
                      >
                        {fetchingRowId === selectedDefaultProvider.id ? (
                          <IconLoader2 size={13} className="astrorder-spin" />
                        ) : (
                          <IconRefresh size={13} />
                        )}
                      </button>
                    ) : undefined
                  }
                />
                <Select
                  label="思考程度"
                  aria-label="默认模型思考程度"
                  w={104}
                  style={{ flexShrink: 0 }}
                  value={defaultReasoning}
                  allowDeselect={false}
                  onChange={(val) => setDefaultReasoning(val || 'low')}
                  data={[
                    { value: 'none', label: '关闭' },
                    { value: 'low', label: '低' },
                    { value: 'medium', label: '中' },
                    { value: 'high', label: '高' },
                  ]}
                />
              </Group>
              <Group justify="flex-end" mt={2}>
                <Button
                  variant="default"
                  size="xs"
                  disabled={!canSaveDefault}
                  loading={testingDefault}
                  onClick={() => void handleTestDefault()}
                >
                  测试连接
                </Button>
                <Button
                  size="xs"
                  disabled={!canSaveDefault}
                  loading={savingDefault}
                  onClick={() => void handleSaveDefault()}
                >
                  保存默认设置
                </Button>
              </Group>
            </Stack>
          )}
        </Stack>
      </section>

      {/* Section 1.5: Semantic Retrieval Embedding Model */}
      <section className="st-section-block" aria-label="语义检索向量模型（Embedding）">
        <div className="st-section-header">
          <div>
            <div className="st-section-title-row">
              <IconBrain size={17} stroke={1.7} />
              <span>语义检索向量模型（Embedding）</span>
            </div>
            <div className="st-section-subtitle">
              用于识海 L1/L2 语义召回与向量索引；未显式指定时自动优先识别 Magpie 网关中的 group/eb
            </div>
          </div>
          <span className="st-status-pill">
            <span className={`st-status-dot${config.effective_embedding_configured ? ' is-ok' : ''}`} />
            <span>
              {config.effective_embedding_configured
                ? `${config.effective_embedding_provider_name || '已配置'}${config.effective_embedding_model ? ` · ${config.effective_embedding_model}` : ''}`
                : '未配置'}
            </span>
          </span>
        </div>

        {enabledHttpProviders.length === 0 ? (
          <div className="st-inline-notice" style={{ marginBottom: 0 }}>
            <span>
              {loading
                ? '正在读取供应商配置…'
                : '添加兼容 OpenAI / Gemini 的 HTTP 供应商（如 Magpie 网关）后，即可配置识海语义检索向量模型。'}
            </span>
          </div>
        ) : (
          <Stack gap="sm">
            <Group align="flex-end" wrap="nowrap">
              <Select
                label="向量供应商"
                aria-label="语义检索向量供应商"
                style={{ flex: 1.25, minWidth: 0 }}
                placeholder={
                  config.effective_embedding_configured
                    ? `自动识别（${config.effective_embedding_provider_name || '已匹配'}）`
                    : '选择 HTTP 供应商（如 Magpie）'
                }
                value={embeddingProviderId || null}
                data={embeddingProviderSelectData}
                clearable
                onChange={(val) => {
                  const nextId = val || ''
                  setEmbeddingProviderId(nextId)
                  setEmbeddingTestFeedback(null)
                  if (!nextId) {
                    setEmbeddingModel('')
                    return
                  }
                  const nextProv = enabledHttpProviders.find((p) => p.id === nextId)
                  if (nextProv) {
                    const preferred =
                      nextProv.models.find((m) => m.toLowerCase() === 'group/eb') ||
                      nextProv.models.find((m) => /embed|bge|\/eb$/i.test(m)) ||
                      (nextProv.vendor === 'magpie' ? 'group/eb' : '')
                    if (preferred && !embeddingModel.trim()) {
                      setEmbeddingModel(preferred)
                    }
                  }
                }}
              />
              <Autocomplete
                label="向量模型"
                aria-label="语义检索向量模型"
                style={{ flex: 1.15, minWidth: 0 }}
                placeholder={config.effective_embedding_model || '例如：group/eb 或 text-embedding-3-small'}
                value={embeddingModel}
                data={embeddingModelOptions}
                onChange={(val) => {
                  setEmbeddingModel(val)
                  setEmbeddingTestFeedback(null)
                }}
                rightSection={
                  selectedEmbeddingProvider ? (
                    <button
                      type="button"
                      className="st-inline-icon-btn"
                      title="拉取该供应商最新模型列表"
                      aria-label="刷新向量供应商模型列表"
                      disabled={fetchingRowId === selectedEmbeddingProvider.id}
                      onClick={() => void handleFetchModelsForRow(selectedEmbeddingProvider)}
                    >
                      {fetchingRowId === selectedEmbeddingProvider.id ? (
                        <IconLoader2 size={13} className="astrorder-spin" />
                      ) : (
                        <IconRefresh size={13} />
                      )}
                    </button>
                  ) : undefined
                }
              />
            </Group>
            <Group justify="space-between" align="center" mt={2} wrap="wrap" gap="xs">
              <div style={{ minWidth: 0 }}>
                {embeddingTestFeedback && (
                  <span className={`st-test-feedback ${embeddingTestFeedback.ok ? 'is-ok' : 'is-err'}`}>
                    {embeddingTestFeedback.ok ? <IconCheck size={13} /> : <IconX size={13} />}
                    <span>{embeddingTestFeedback.text}</span>
                  </span>
                )}
              </div>
              <Group gap="xs">
                {Boolean(config.embedding_provider_id || config.embedding_model) && (
                  <Button
                    variant="subtle"
                    color="gray"
                    size="xs"
                    loading={savingEmbedding}
                    onClick={() => void handleSaveEmbedding(true)}
                  >
                    恢复自动
                  </Button>
                )}
                <Button
                  variant="default"
                  size="xs"
                  disabled={!(embeddingProviderId && embeddingModel.trim()) && !config.effective_embedding_configured}
                  loading={testingEmbedding}
                  onClick={() => void handleTestEmbedding()}
                >
                  测试向量
                </Button>
                <Button
                  size="xs"
                  disabled={!embeddingProviderId || !embeddingModel.trim()}
                  loading={savingEmbedding}
                  onClick={() => void handleSaveEmbedding(false)}
                >
                  保存向量设置
                </Button>
              </Group>
            </Group>
          </Stack>
        )}
      </section>

      {/* Section 2: Configured AI Providers Directory */}
      <section className="st-section-block" aria-label="AI 供应商列表">
        <div className="st-section-header">
          <div>
            <div className="st-section-title-row">
              <IconServer size={17} stroke={1.7} />
              <span>AI 供应商</span>
              {config.providers.length > 0 && (
                <span className="st-count-pill">{config.providers.length}</span>
              )}
            </div>
            <div className="st-section-subtitle">
              可配置多个官方接口或中转网关（兼容 OpenAI / 兼容 Gemini），支持自动拉取模型并在各场景复用
            </div>
          </div>
          <Button
            size="xs"
            leftSection={<IconPlus size={14} />}
            onClick={openCreateEditor}
            disabled={editorMode === 'create'}
          >
            添加供应商
          </Button>
        </div>

        {/* Inline Create / Edit Provider Form */}
        {editorMode !== 'closed' && (
          <div className="st-provider-editor" role="region" aria-label={editorMode === 'edit' ? '编辑 AI 供应商' : '添加 AI 供应商'}>
            <div className="st-provider-editor-head">
              <span className="st-provider-editor-title">
                {editorMode === 'edit' ? `编辑供应商 · ${editor.name || '未命名'}` : '新增 AI 供应商'}
              </span>
              <button
                type="button"
                className="st-inline-icon-btn"
                aria-label="关闭编辑器"
                onClick={closeEditor}
              >
                <IconX size={15} />
              </button>
            </div>

            {editorMode === 'create' && (
              <div className="st-preset-row" aria-label="快速预设">
                <span className="st-preset-label">快速填充</span>
                <div className="st-preset-chips">
                  {PROVIDER_PRESETS.filter((preset) => isAdvancedSettings || !preset.vendor).map((preset) => (
                    <button
                      key={preset.id}
                      type="button"
                      className="st-preset-chip"
                      onClick={() => applyPreset(preset)}
                    >
                      {preset.label}
                    </button>
                  ))}
                </div>
              </div>
            )}

            <Stack gap="sm">
              <div className="st-editor-protocol-grid">
                <div>
                  <div className="st-field-label">接口协议</div>
                  <SegmentedControl
                    size="xs"
                    fullWidth
                    aria-label="供应商接口协议"
                    value={editor.protocol}
                    onChange={(val) => {
                      const proto: AiProviderProtocol = val === 'gemini' ? 'gemini' : 'openai'
                      setEditor((prev) => ({
                        ...prev,
                        protocol: proto,
                        vendor: proto === 'gemini' ? '' : prev.vendor,
                        baseUrl:
                          !prev.baseUrl.trim() && proto === 'gemini'
                            ? 'https://generativelanguage.googleapis.com/v1beta'
                            : prev.baseUrl,
                      }))
                    }}
                    data={[
                      { value: 'openai', label: '兼容 OpenAI' },
                      { value: 'gemini', label: '兼容 Gemini' },
                    ]}
                  />
                </div>

                {editor.protocol === 'openai' && (isAdvancedSettings || Boolean(editor.vendor)) && (
                  <div>
                    <div className="st-field-label">接口扩展</div>
                    <SegmentedControl
                      size="xs"
                      fullWidth
                      aria-label="OpenAI 网关扩展类型"
                      value={editor.vendor}
                      onChange={(val) => {
                        const vendor: AiProviderVendor =
                          val === 'magpie' || val === 'opencodex' ? val : ''
                        setEditor((prev) => ({
                          ...prev,
                          vendor,
                          name:
                            prev.name ||
                            (vendor === 'magpie'
                              ? 'Magpie 网关'
                              : vendor === 'opencodex'
                                ? 'OpenCodeX 网关'
                                : ''),
                        }))
                      }}
                      data={[
                        { value: '', label: '标准接口' },
                        { value: 'magpie', label: 'Magpie' },
                        { value: 'opencodex', label: 'OpenCodeX' },
                      ]}
                    />
                  </div>
                )}
              </div>

              {isGatewayVendor && (
                <div className="st-vendor-hint">
                  {editor.vendor === 'magpie'
                    ? 'Magpie 基于 OpenAI 兼容协议，补充管理地址与访问参数后可同时用于用量统计、配额查询与 Agent 模型同步。'
                    : 'OpenCodeX 基于 OpenAI 兼容协议，补充管理地址后可同时用于用量统计与 Agent 模型同步。'}
                </div>
              )}

              <Group grow align="flex-start">
                <TextInput
                  label="供应商名称"
                  aria-label="供应商名称"
                  placeholder={editor.protocol === 'gemini' ? '例如：Google Gemini' : '例如：OpenAI / DeepSeek / 公司网关'}
                  value={editor.name}
                  onChange={(e) => {
                    const val = e.currentTarget.value
                    setEditor((prev) => ({ ...prev, name: val }))
                  }}
                />
                <TextInput
                  label="接口地址 (Base URL)"
                  aria-label="供应商接口地址"
                  placeholder={
                    editor.protocol === 'gemini'
                      ? 'https://generativelanguage.googleapis.com/v1beta'
                      : 'https://api.openai.com/v1'
                  }
                  value={editor.baseUrl}
                  onChange={(e) => {
                    const val = e.currentTarget.value
                    setEditor((prev) => ({
                      ...prev,
                      baseUrl: val,
                      sensitiveSafe: prev.sensitiveSafeTouched ? prev.sensitiveSafe : isLikelyPrivateUrl(val),
                    }))
                  }}
                />
              </Group>

              <Group grow align="flex-start">
                <PasswordInput
                  label="API Key"
                  aria-label="供应商 API Key"
                  placeholder={
                    editor.apiKeySet
                      ? `${editor.maskedKey || '已保存'}（留空保持不变）`
                      : editor.protocol === 'gemini'
                        ? 'AIza...'
                        : 'sk-...'
                  }
                  value={editor.apiKey}
                  onChange={(e) => {
                    const val = e.currentTarget.value
                    setEditor((prev) => ({ ...prev, apiKey: val }))
                  }}
                />
                {isGatewayVendor && (
                  <TextInput
                    label="管理地址 (Management URL)"
                    aria-label="网关管理地址"
                    placeholder={editor.vendor === 'magpie' ? 'https://magpie.example.com' : 'https://ocx.example.com'}
                    value={editor.managementUrl}
                    onChange={(e) => {
                      const val = e.currentTarget.value
                      setEditor((prev) => ({ ...prev, managementUrl: val }))
                    }}
                  />
                )}
              </Group>

              {isGatewayVendor && editor.vendor === 'magpie' && (
                <PasswordInput
                  label="管理端访问参数 (k)"
                  aria-label="Magpie 管理端访问参数"
                  placeholder={
                    editor.managementKeySet
                      ? `${editor.maskedManagementKey || '已保存'}（留空保持不变）`
                      : 'Magpie 管理页链接中的 k 参数（可选）'
                  }
                  value={editor.managementKey}
                  onChange={(e) => {
                    const val = e.currentTarget.value
                    setEditor((prev) => ({ ...prev, managementKey: val }))
                  }}
                />
              )}

              <div className="st-sensitive-toggle-box">
                <Checkbox
                  size="xs"
                  checked={editor.sensitiveSafe}
                  onChange={(e) => {
                    const checked = e.currentTarget.checked
                    setEditor((prev) => ({
                      ...prev,
                      sensitiveSafe: checked,
                      sensitiveSafeTouched: true,
                    }))
                  }}
                  label="允许用于敏感域（脱敏网关 / 内网安全通道）"
                  description="勾选后，识海「工作域」等敏感域的语义预审、推演与简报可直接调用该供应商；未勾选则敏感域自动跳过，防止敏感信息外发。"
                />
              </div>

              {/* Models Directory Fetch & Manage */}
              <div className="st-models-panel">
                <div className="st-models-panel-head">
                  <div className="st-models-panel-title">
                    <IconCpu size={14} />
                    <span>可用模型目录 ({editor.models.length})</span>
                  </div>
                  <Group gap={6}>
                    <Button
                      size="compact-xs"
                      variant="default"
                      leftSection={<IconRefresh size={12} />}
                      loading={fetchingEditorModels}
                      disabled={!editor.baseUrl.trim()}
                      onClick={() => void handleFetchModelsInEditor()}
                    >
                      拉取模型
                    </Button>
                  </Group>
                </div>

                <div className="st-models-add-row">
                  <TextInput
                    size="xs"
                    style={{ flex: 1 }}
                    placeholder="手动补充模型 ID（按回车添加，适合不开放 /models 的接口）"
                    value={manualModelInput}
                    onChange={(e) => setManualModelInput(e.currentTarget.value)}
                    onKeyDown={(e) => {
                      if (e.key === 'Enter') {
                        e.preventDefault()
                        handleAddManualModel()
                      }
                    }}
                  />
                  <Button
                    size="xs"
                    variant="default"
                    disabled={!manualModelInput.trim()}
                    onClick={handleAddManualModel}
                  >
                    添加
                  </Button>
                </div>

                {editor.models.length > 10 && (
                  <TextInput
                    size="xs"
                    placeholder="筛选已拉取的模型…"
                    value={modelFilter}
                    onChange={(e) => setModelFilter(e.currentTarget.value)}
                  />
                )}

                {editor.models.length > 0 ? (
                  <div className="st-model-chips">
                    {filteredEditorModels.map((modelId) => {
                      const isSelectedForTest = editor.testModel === modelId
                      return (
                        <span
                          key={modelId}
                          className={`st-model-chip${isSelectedForTest ? ' is-selected' : ''}`}
                        >
                          <button
                            type="button"
                            className="st-model-chip-label"
                            title="点击选中用于连接测试"
                            onClick={() => setEditor((prev) => ({ ...prev, testModel: modelId }))}
                          >
                            {modelId}
                          </button>
                          <button
                            type="button"
                            className="st-model-chip-remove"
                            aria-label={`移除模型 ${modelId}`}
                            onClick={() => handleRemoveEditorModel(modelId)}
                          >
                            <IconX size={11} />
                          </button>
                        </span>
                      )
                    })}
                  </div>
                ) : (
                  <div className="st-models-empty">
                    点击右上角「拉取模型」自动获取该接口下的全部模型，或直接手动输入模型 ID。
                  </div>
                )}
              </div>

              <div className="st-provider-editor-footer">
                <div className="st-provider-editor-test">
                  <Button
                    size="xs"
                    variant="default"
                    loading={testingEditor}
                    disabled={!editor.baseUrl.trim() || (!editor.testModel && editor.models.length === 0)}
                    onClick={() => void handleTestInEditor()}
                  >
                    测试连接{editor.testModel ? ` · ${editor.testModel}` : ''}
                  </Button>
                  {editorTestFeedback && (
                    <span className={`st-test-feedback ${editorTestFeedback.ok ? 'is-ok' : 'is-err'}`}>
                      {editorTestFeedback.ok ? <IconCheck size={13} /> : <IconX size={13} />}
                      <span>{editorTestFeedback.text}</span>
                    </span>
                  )}
                </div>
                <Group gap="xs">
                  <Button size="xs" variant="default" onClick={closeEditor}>
                    取消
                  </Button>
                  <Button
                    size="xs"
                    loading={savingProvider}
                    disabled={!editor.baseUrl.trim()}
                    onClick={() => void handleSaveProvider()}
                  >
                    保存供应商
                  </Button>
                </Group>
              </div>
            </Stack>
          </div>
        )}

        {/* Saved Providers Flat Hairline List */}
        {config.providers.length === 0 ? (
          editorMode === 'closed' && (
            <div className="st-empty-providers">
              {isAdvancedSettings
                ? '还没有配置任何 AI 供应商。支持添加 OpenAI、Google Gemini、DeepSeek、OneAPI、Magpie、OpenCodeX 等多个供应商。'
                : '还没有配置任何 AI 供应商。支持添加 OpenAI、Google Gemini、DeepSeek、通义千问等主流接口。'}
            </div>
          )
        ) : (
          <div className="st-provider-list">
            {config.providers.map((provider) => {
              const isDefault = provider.id === config.default_provider_id
              const vendorLabel = vendorBadgeLabel(provider.vendor)
              const isEditing = editorMode === 'edit' && editor.id === provider.id
              return (
                <div
                  key={provider.id}
                  className={`st-provider-row${!provider.enabled ? ' is-disabled' : ''}${isEditing ? ' is-editing' : ''}`}
                >
                  <div className="st-provider-row-main">
                    <div className="st-provider-row-title-line">
                      <span
                        className={`st-status-dot${provider.enabled && (provider.protocol === 'agent' ? Boolean(provider.agent_id) : provider.api_key_set) ? ' is-ok' : ''}`}
                        aria-hidden="true"
                      />
                      <span className="st-provider-row-name">{provider.name}</span>
                      <span className="st-provider-tag">{protocolBadgeLabel(provider.protocol)}</span>
                      {vendorLabel && (
                        <span className="st-provider-tag is-vendor">{vendorLabel}</span>
                      )}
                      {provider.sensitive_safe && (
                        <span className="st-provider-tag is-safe" title="已勾选允许用于工作域等敏感域（脱敏/内网通道）">
                          <IconShieldCheck size={11} style={{ marginRight: 3 }} />
                          敏感域可用
                        </span>
                      )}
                      {isDefault && <span className="st-provider-tag is-default">默认</span>}
                      {provider.id === config.embedding_provider_id && (
                        <span className="st-provider-tag">向量</span>
                      )}
                    </div>
                    <div className="st-provider-row-meta">
                      <span>
                        {provider.protocol === 'agent'
                          ? `直连 Agent：${provider.agent_id || provider.agent_kind || '本地引擎'}`
                          : displayHost(provider.base_url)}
                      </span>
                      <span>·</span>
                      <span>
                        {provider.models.length > 0
                          ? `${provider.models.length} 个模型`
                          : provider.protocol === 'agent'
                            ? '使用引擎默认模型'
                            : '尚未拉取模型'}
                      </span>
                      {provider.masked_key && (
                        <>
                          <span>·</span>
                          <span>{provider.masked_key}</span>
                        </>
                      )}
                      {vendorLabel && provider.management_url && (
                        <>
                          <span>·</span>
                          <span>管理端已配置</span>
                        </>
                      )}
                    </div>
                  </div>

                  <div className="st-provider-row-actions">
                    <button
                      type="button"
                      className={`st-row-action-btn${provider.sensitive_safe ? ' is-safe-active' : ''}`}
                      disabled={togglingRowId === provider.id}
                      title={
                        provider.sensitive_safe
                          ? '当前已允许用于敏感域（脱敏/内网通道），点击取消'
                          : '点击勾选为脱敏/内网通道，允许用于识海敏感域'
                      }
                      aria-pressed={Boolean(provider.sensitive_safe)}
                      onClick={() => void handleToggleRowSensitiveSafe(provider, !provider.sensitive_safe)}
                    >
                      <IconShieldCheck size={13} />
                      <span>{provider.sensitive_safe ? '脱敏通道' : '设为脱敏'}</span>
                    </button>
                    <button
                      type="button"
                      className="st-row-action-btn"
                      disabled={fetchingRowId === provider.id}
                      onClick={() => void handleFetchModelsForRow(provider)}
                    >
                      {fetchingRowId === provider.id ? (
                        <IconLoader2 size={13} className="astrorder-spin" />
                      ) : (
                        <IconRefresh size={13} />
                      )}
                      <span>拉取模型</span>
                    </button>
                    {provider.protocol !== 'agent' && (
                      <button
                        type="button"
                        className="st-row-action-btn"
                        onClick={() => openEditEditor(provider)}
                      >
                        <IconEdit size={13} />
                        <span>编辑</span>
                      </button>
                    )}
                    <Switch
                      size="xs"
                      aria-label={`启用供应商 ${provider.name}`}
                      checked={provider.enabled}
                      disabled={togglingRowId === provider.id}
                      onChange={(e) => void handleToggleRowEnabled(provider, e.currentTarget.checked)}
                    />
                    <button
                      type="button"
                      className="st-inline-icon-btn is-danger"
                      title="删除供应商"
                      aria-label={`删除供应商 ${provider.name}`}
                      disabled={deletingRowId === provider.id}
                      onClick={() => void handleDeleteRow(provider)}
                    >
                      <IconTrash size={14} />
                    </button>
                  </div>
                </div>
              )
            })}
          </div>
        )}
      </section>
    </>
  )
}
