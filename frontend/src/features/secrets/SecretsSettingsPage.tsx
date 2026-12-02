import { useCallback, useEffect, useId, useMemo, useRef, useState, type FormEvent } from 'react'
import {
  ActionIcon,
  Alert,
  Badge,
  Button,
  Code,
  Group,
  Loader,
  Modal,
  Select,
  Stack,
  Switch,
  Text,
  Textarea,
  TextInput,
  Tooltip,
} from '@mantine/core'
import { notifications } from '@mantine/notifications'
import { useQuery, useQueryClient } from '@tanstack/react-query'
import {
  IconAlertTriangle,
  IconCheck,
  IconEye,
  IconEyeOff,
  IconKey,
  IconLock,
  IconPlugConnected,
  IconPlus,
  IconPuzzle,
  IconRefresh,
  IconRobot,
  IconShieldCheck,
  IconTrash,
  IconWorld,
} from '@tabler/icons-react'
import {
  api,
  type SecretAuditRecord,
  type SecretFieldInput,
  type SecretProviderSpec,
  type SecretTestResult,
  type SecretTokenExchangeConfig,
  type SecretView,
} from '../../api/client'
import './secrets.css'

const SECRETS_QUERY_KEY = ['astrorder', 'secrets'] as const
const SECRETS_AUDIT_QUERY_KEY = ['astrorder', 'secrets-audit'] as const

interface DraftField {
  uid: string
  key: string
  label: string
  sensitive: boolean
  env_name: string
  value: string
  hasExistingValue: boolean
  maskedPreview: string
  placeholder: string
  revealed: boolean
}

function actionLabel(action: string): string {
  switch (action) {
    case 'http':
      return 'L1 代理请求'
    case 'token':
      return 'L1 令牌代换'
    case 'gateway_issue':
      return 'L1 颁发网关'
    case 'gateway_proxy':
      return 'L1 网关转发'
    case 'exec_lease':
      return 'L2 子进程注入'
    case 'test':
      return '连通测试'
    default:
      return action
  }
}

function formatAuditTime(ts?: string): string {
  if (!ts) return '—'
  const d = new Date(ts)
  if (Number.isNaN(d.getTime())) return ts
  return d.toLocaleString('zh-CN', {
    month: '2-digit',
    day: '2-digit',
    hour: '2-digit',
    minute: '2-digit',
    second: '2-digit',
    hour12: false,
  })
}

function createInitialFields(): DraftField[] {
  return [
    {
      uid: `field-init-${Date.now()}-0`,
      key: 'api_key',
      label: '密钥值',
      sensitive: true,
      env_name: 'API_KEY',
      value: '',
      hasExistingValue: false,
      maskedPreview: '',
      placeholder: '输入敏感密钥（加密存储）',
      revealed: false,
    },
  ]
}

function draftFieldsFromProvider(provider: SecretProviderSpec): DraftField[] {
  return provider.fields.map((f, idx) => ({
    uid: `provider-${provider.id}-${f.key}-${idx}`,
    key: f.key,
    label: f.label || f.key,
    sensitive: f.sensitive,
    env_name: f.env_name || '',
    value: '',
    hasExistingValue: false,
    maskedPreview: '',
    placeholder: f.placeholder || '',
    revealed: false,
  }))
}

function openPluginsSettings() {
  window.dispatchEvent(
    new CustomEvent('astrorder:open-settings', {
      detail: { tab: 'plugins' },
    }),
  )
}

function draftFieldsFromSecret(secret: SecretView): DraftField[] {
  return secret.fields.map((f, idx) => ({
    uid: `${secret.id}-${f.key}-${idx}`,
    key: f.key,
    label: f.label || f.key,
    sensitive: f.sensitive,
    env_name: f.env_name || '',
    value: f.sensitive ? '' : f.public_value || '',
    hasExistingValue: f.has_value,
    maskedPreview: f.masked_preview || '',
    placeholder: f.sensitive && f.has_value ? `已加密保存（${f.masked_preview || '••••'}），留空保持不变` : '',
    revealed: false,
  }))
}

export function SecretsSettingsPage() {
  const queryClient = useQueryClient()
  const formTitleId = useId()
  const nameErrorId = useId()
  const fieldsErrorId = useId()
  const nameInputRef = useRef<HTMLInputElement>(null)

  const secretsQuery = useQuery({
    queryKey: SECRETS_QUERY_KEY,
    queryFn: () => api.listSecrets(),
  })

  const auditQuery = useQuery({
    queryKey: SECRETS_AUDIT_QUERY_KEY,
    queryFn: () => api.listSecretAudit({ limit: 30 }),
  })

  const items = useMemo(() => secretsQuery.data?.items || [], [secretsQuery.data?.items])
  const providers = useMemo(() => secretsQuery.data?.providers || [], [secretsQuery.data?.providers])
  const providerById = useMemo(() => {
    const map = new Map<string, SecretProviderSpec>()
    for (const p of providers) map.set(p.id, p)
    return map
  }, [providers])
  const auditItems: SecretAuditRecord[] = useMemo(() => auditQuery.data?.items || [], [auditQuery.data?.items])

  useEffect(() => {
    const onProvidersChanged = () => {
      void queryClient.invalidateQueries({ queryKey: SECRETS_QUERY_KEY })
    }
    window.addEventListener('astrorder:secret-providers-changed', onProvidersChanged)
    return () => window.removeEventListener('astrorder:secret-providers-changed', onProvidersChanged)
  }, [queryClient])

  // Modal state
  const [modalOpen, setModalOpen] = useState(false)
  const [editingSecret, setEditingSecret] = useState<SecretView | null>(null)
  const [selectedProviderId, setSelectedProviderId] = useState('')
  const [name, setName] = useState('')
  const [slug, setSlug] = useState('')
  const [description, setDescription] = useState('')
  const [allowedHostsText, setAllowedHostsText] = useState('')
  const [fields, setFields] = useState<DraftField[]>([])

  // Optional generic declarative token exchange state
  const [enableTokenExchange, setEnableTokenExchange] = useState(false)
  const [tokenUrl, setTokenUrl] = useState('')
  const [tokenContentType, setTokenContentType] = useState<'json' | 'form'>('json')
  const [tokenBodyTemplate, setTokenBodyTemplate] = useState('')
  const [tokenPath, setTokenPath] = useState('access_token')
  const [expiresInPath, setExpiresInPath] = useState('expires_in')
  const [injectIn, setInjectIn] = useState<'header_bearer' | 'header' | 'query'>('header_bearer')
  const [injectName, setInjectName] = useState('access_token')

  const [saving, setSaving] = useState(false)
  const [nameError, setNameError] = useState<string | null>(null)
  const [fieldsError, setFieldsError] = useState<string | null>(null)
  const [nameTouched, setNameTouched] = useState(false)

  const [testingId, setTestingId] = useState<string | null>(null)
  const [testResults, setTestResults] = useState<Record<string, SecretTestResult>>({})
  const [deleteTarget, setDeleteTarget] = useState<SecretView | null>(null)
  const [deleting, setDeleting] = useState(false)

  const invalidateAll = useCallback(() => {
    void queryClient.invalidateQueries({ queryKey: SECRETS_QUERY_KEY })
    void queryClient.invalidateQueries({ queryKey: SECRETS_AUDIT_QUERY_KEY })
    void queryClient.invalidateQueries({ queryKey: ['astrorder', 'bots'] })
  }, [queryClient])

  const applyProviderPreset = useCallback(
    (providerId: string) => {
      setSelectedProviderId(providerId)
      if (!providerId) {
        setSlug('')
        setAllowedHostsText('')
        setFields(createInitialFields())
        setEnableTokenExchange(false)
        setTokenUrl('')
        setTokenContentType('json')
        setTokenBodyTemplate('')
        setTokenPath('access_token')
        setExpiresInPath('expires_in')
        setInjectIn('header_bearer')
        setInjectName('access_token')
        setFieldsError(null)
        return
      }
      const p = providerById.get(providerId)
      if (!p) return
      setSlug(p.default_slug || '')
      setAllowedHostsText((p.default_allowed_hosts || []).join(', '))
      setFields(draftFieldsFromProvider(p))
      const tc = p.token_exchange
      setEnableTokenExchange(Boolean(tc?.url))
      setTokenUrl(tc?.url || '')
      setTokenContentType(tc?.content_type === 'form' ? 'form' : 'json')
      setTokenBodyTemplate(tc?.body_template || '')
      setTokenPath(tc?.token_path || 'access_token')
      setExpiresInPath(tc?.expires_in_path || 'expires_in')
      setInjectIn(tc?.inject_in === 'query' ? 'query' : tc?.inject_in === 'header' ? 'header' : 'header_bearer')
      setInjectName(tc?.inject_name || 'access_token')
      setFieldsError(null)
    },
    [providerById],
  )

  const openCreateModal = useCallback(() => {
    setEditingSecret(null)
    setSelectedProviderId('')
    setName('')
    setSlug('')
    setDescription('')
    setAllowedHostsText('')
    setFields(createInitialFields())
    setEnableTokenExchange(false)
    setTokenUrl('')
    setTokenContentType('json')
    setTokenBodyTemplate('')
    setTokenPath('access_token')
    setExpiresInPath('expires_in')
    setInjectIn('header_bearer')
    setInjectName('access_token')
    setNameError(null)
    setFieldsError(null)
    setNameTouched(false)
    setModalOpen(true)
  }, [])

  const openEditModal = useCallback((secret: SecretView) => {
    setEditingSecret(secret)
    setSelectedProviderId(secret.provider_id || '')
    setName(secret.name)
    setSlug(secret.slug)
    setDescription(secret.description || '')
    setAllowedHostsText((secret.allowed_hosts || []).join(', '))
    setFields(draftFieldsFromSecret(secret))
    const tc = secret.token_exchange
    setEnableTokenExchange(Boolean(tc?.url))
    setTokenUrl(tc?.url || '')
    setTokenContentType(tc?.content_type === 'form' ? 'form' : 'json')
    setTokenBodyTemplate(tc?.body_template || '')
    setTokenPath(tc?.token_path || 'access_token')
    setExpiresInPath(tc?.expires_in_path || 'expires_in')
    setInjectIn(tc?.inject_in === 'query' ? 'query' : tc?.inject_in === 'header' ? 'header' : 'header_bearer')
    setInjectName(tc?.inject_name || 'access_token')
    setNameError(null)
    setFieldsError(null)
    setNameTouched(false)
    setModalOpen(true)
  }, [])

  const handleAddField = () => {
    setFields((prev) => [
      ...prev,
      {
        uid: `field-${Date.now()}-${prev.length}`,
        key: '',
        label: '',
        sensitive: true,
        env_name: '',
        value: '',
        hasExistingValue: false,
        maskedPreview: '',
        placeholder: '',
        revealed: false,
      },
    ])
  }

  const handleUpdateField = (uid: string, patch: Partial<DraftField>) => {
    setFields((prev) => prev.map((f) => (f.uid === uid ? { ...f, ...patch } : f)))
    if (fieldsError) setFieldsError(null)
  }

  const handleRemoveField = (uid: string) => {
    setFields((prev) => prev.filter((f) => f.uid !== uid))
  }

  const handleSubmit = async (e: FormEvent) => {
    e.preventDefault()
    if (saving) return

    const trimmedName = name.trim()
    if (!trimmedName) {
      setNameTouched(true)
      setNameError('请输入密钥名称')
      nameInputRef.current?.focus()
      return
    }

    const preparedFields: SecretFieldInput[] = []
    for (const f of fields) {
      const k = f.key.trim()
      if (!k) {
        setFieldsError('存在未填写字段键名的条目，请补全或移除空行。')
        return
      }
      if (!editingSecret && f.sensitive && !f.value.trim()) {
        setFieldsError(`请填写加密字段「${f.label || k}」的值。`)
        return
      }
      const entry: SecretFieldInput = {
        key: k,
        label: f.label.trim() || k,
        sensitive: f.sensitive,
        env_name: f.env_name.trim() || undefined,
      }
      if (f.value.trim() !== '') {
        entry.value = f.value.trim()
      } else if (!f.sensitive) {
        entry.value = ''
      }
      preparedFields.push(entry)
    }

    if (preparedFields.length === 0) {
      setFieldsError('至少需要配置一个字段。')
      return
    }

    let tokenExchange: SecretTokenExchangeConfig | undefined
    if (enableTokenExchange) {
      if (!tokenUrl.trim()) {
        setFieldsError('开启短期令牌换取规则后，请填写令牌接口 URL。')
        return
      }
      tokenExchange = {
        url: tokenUrl.trim(),
        method: 'POST',
        content_type: tokenContentType,
        body_template: tokenBodyTemplate.trim() || undefined,
        token_path: tokenPath.trim() || 'access_token',
        expires_in_path: expiresInPath.trim() || 'expires_in',
        inject_in: injectIn,
        inject_name: injectIn === 'header_bearer' ? undefined : injectName.trim() || 'access_token',
      }
    }

    const allowedHosts = allowedHostsText
      .split(/[\n,，;\s]+/)
      .map((s) => s.trim())
      .filter(Boolean)

    setSaving(true)
    try {
      if (editingSecret) {
        await api.updateSecret(editingSecret.id, {
          name: trimmedName,
          slug: slug.trim() || undefined,
          provider_id: selectedProviderId,
          description: description.trim(),
          allowed_hosts: allowedHosts,
          fields: preparedFields,
          token_exchange: tokenExchange,
          clear_token_exchange: !enableTokenExchange,
        })
        notifications.show({ color: 'teal', message: `已更新密钥「${trimmedName}」并加密保存` })
      } else {
        await api.createSecret({
          name: trimmedName,
          slug: slug.trim() || undefined,
          provider_id: selectedProviderId || undefined,
          description: description.trim() || undefined,
          allowed_hosts: allowedHosts,
          fields: preparedFields,
          token_exchange: tokenExchange,
        })
        notifications.show({ color: 'teal', message: `已创建密钥「${trimmedName}」，可在专才 Bot 中引用` })
      }
      setModalOpen(false)
      invalidateAll()
    } catch (err) {
      notifications.show({
        color: 'red',
        message: err instanceof Error ? err.message : '保存密钥失败',
      })
    } finally {
      setSaving(false)
    }
  }

  const handleToggleEnabled = async (secret: SecretView, enabled: boolean) => {
    try {
      await api.updateSecret(secret.id, { enabled })
      notifications.show({
        color: enabled ? 'teal' : 'orange',
        message: enabled ? `已启用密钥「${secret.name}」` : `已停用密钥「${secret.name}」，所有临时代理令牌已立即失效`,
      })
      invalidateAll()
    } catch (err) {
      notifications.show({
        color: 'red',
        message: err instanceof Error ? err.message : '切换状态失败',
      })
    }
  }

  const handleTestSecret = async (secret: SecretView) => {
    setTestingId(secret.id)
    try {
      const res = await api.testSecret(secret.id)
      setTestResults((prev) => ({ ...prev, [secret.id]: res }))
      notifications.show({
        color: res.ok ? 'teal' : 'orange',
        title: res.ok ? '密钥验证通过' : '验证未通过',
        message: res.hint || res.message,
      })
      void queryClient.invalidateQueries({ queryKey: SECRETS_AUDIT_QUERY_KEY })
    } catch (err) {
      notifications.show({
        color: 'red',
        message: err instanceof Error ? err.message : '验证密钥失败',
      })
    } finally {
      setTestingId(null)
    }
  }

  const handleConfirmDelete = async () => {
    if (!deleteTarget || deleting) return
    setDeleting(true)
    try {
      await api.deleteSecret(deleteTarget.id)
      notifications.show({ color: 'teal', message: `已永久删除密钥「${deleteTarget.name}」及其加密文件` })
      setDeleteTarget(null)
      invalidateAll()
    } catch (err) {
      notifications.show({
        color: 'red',
        message: err instanceof Error ? err.message : '删除密钥失败',
      })
    } finally {
      setDeleting(false)
    }
  }

  return (
    <div className="secrets-page">
      <div className="secrets-header">
        <div>
          <h2 className="secrets-title">密钥管理</h2>
          <p className="secrets-subtitle">
            通用加密密钥保险库：本机加密保存任意平台的单值密钥或多字段键值对，按专才 Bot 最小权限授权，默认零明文代理调用，无需把密钥明文发给 Agent。
          </p>
        </div>
        <Group gap="xs">
          <Button
            type="button"
            variant="default"
            size="xs"
            leftSection={<IconPuzzle size={14} />}
            onClick={openPluginsSettings}
          >
            扩展适配插件{providers.length > 0 ? ` (${providers.length})` : ''}
          </Button>
          <Button
            type="button"
            variant="default"
            size="xs"
            leftSection={<IconRefresh size={14} />}
            onClick={invalidateAll}
          >
            刷新
          </Button>
          <Button
            type="button"
            color="indigo"
            size="xs"
            leftSection={<IconPlus size={14} />}
            onClick={openCreateModal}
          >
            新建密钥
          </Button>
        </Group>
      </div>

      <div className="secrets-security-strip" aria-label="安全机制说明">
        <div className="secrets-security-item">
          <IconLock size={16} style={{ flexShrink: 0, marginTop: 2, color: 'var(--mantine-color-teal-6)' }} aria-hidden="true" />
          <span>
            <strong>本机静态加密</strong>：Windows 使用当前用户 DPAPI，Linux/macOS 使用 AES-256-GCM 独立密文落盘，界面与日志永不回显明文。
          </span>
        </div>
        <div className="secrets-security-item">
          <IconShieldCheck size={16} style={{ flexShrink: 0, marginTop: 2, color: 'var(--mantine-color-indigo-6)' }} aria-hidden="true" />
          <span>
            <strong>L1 通用零明文代理（默认）</strong>：任意 HTTPS 接口通过 <Code>{'{{secret:字段}}'}</Code> 占位符代理、本地反向网关或声明式令牌换取，强制校验域名白名单并脱敏响应。
          </span>
        </div>
        <div className="secrets-security-item">
          <IconKey size={16} style={{ flexShrink: 0, marginTop: 2, color: 'var(--mantine-color-orange-6)' }} aria-hidden="true" />
          <span>
            <strong>L2 子进程注入（按需开启）</strong>：兼容需要本地签名的官方 SDK；密钥不进入 Agent 自身环境，仅注入单次子进程并对输出实时脱敏与审计。
          </span>
        </div>
      </div>

      {secretsQuery.isLoading ? (
        <Group gap="xs" py="md">
          <Loader size="xs" />
          <Text size="sm" c="dimmed">正在加载密钥库…</Text>
        </Group>
      ) : secretsQuery.isError ? (
        <Alert color="red" icon={<IconAlertTriangle size={16} />} title="加载密钥列表失败">
          <Text size="xs">{secretsQuery.error instanceof Error ? secretsQuery.error.message : '请稍后重试'}</Text>
        </Alert>
      ) : items.length === 0 ? (
        <Alert color="indigo" icon={<IconKey size={16} />} title="尚未配置任何密钥">
          <Stack gap="xs">
            <Text size="xs">
              新建一个通用密钥条目（支持单值 API Key 或多字段键值对、域名白名单以及可选的声明式短期令牌换取规则），再到对应专才 Bot 的「配置与协作 → 密钥引用」勾选授权即可安全使用。
            </Text>
            <Group gap="xs">
              <Button type="button" size="xs" color="indigo" onClick={openCreateModal}>
                新建密钥
              </Button>
            </Group>
          </Stack>
        </Alert>
      ) : (
        <div className="secrets-list">
          {items.map((secret) => {
            const testRes = testResults[secret.id]
            const linkedProvider = secret.provider_id ? providerById.get(secret.provider_id) : undefined
            return (
              <article key={secret.id} className={`secret-card${secret.enabled ? '' : ' is-disabled'}`}>
                <div className="secret-card-head">
                  <div>
                    <div className="secret-card-title-row">
                      <h3 className="secret-card-name">{secret.name}</h3>
                      <Code>{secret.slug}</Code>
                      <Badge size="xs" variant="light" color="gray" style={{ textTransform: 'none' }}>
                        {secret.fields.length} 个字段
                      </Badge>
                      {linkedProvider && (
                        <Badge size="xs" variant="light" color="violet" style={{ textTransform: 'none' }}>
                          插件：{linkedProvider.name}
                        </Badge>
                      )}
                      {secret.token_exchange?.url && (
                        <Badge size="xs" variant="light" color="indigo" style={{ textTransform: 'none' }}>
                          已配置令牌换取
                        </Badge>
                      )}
                      {!secret.enabled && (
                        <Badge size="xs" variant="light" color="gray">
                          已停用
                        </Badge>
                      )}
                    </div>
                    {secret.description && (
                      <Text size="xs" c="dimmed" mt={4}>
                        {secret.description}
                      </Text>
                    )}
                  </div>

                  <Group gap="xs" align="center" wrap="nowrap">
                    <Tooltip label={secret.enabled ? '点击停用（立即撤销临时代理令牌）' : '点击启用'}>
                      <div>
                        <Switch
                          size="xs"
                          checked={secret.enabled}
                          aria-label={`启用密钥 ${secret.name}`}
                          onChange={(e) => void handleToggleEnabled(secret, e.currentTarget.checked)}
                        />
                      </div>
                    </Tooltip>
                    <Button
                      type="button"
                      size="compact-xs"
                      variant="light"
                      color="teal"
                      leftSection={<IconPlugConnected size={13} />}
                      loading={testingId === secret.id}
                      onClick={() => void handleTestSecret(secret)}
                    >
                      {linkedProvider?.test_endpoint ? '插件校验' : secret.token_exchange?.url ? '测试换取' : '校验加密'}
                    </Button>
                    <Button
                      type="button"
                      size="compact-xs"
                      variant="default"
                      onClick={() => openEditModal(secret)}
                    >
                      编辑
                    </Button>
                    <ActionIcon
                      type="button"
                      size="sm"
                      variant="subtle"
                      color="red"
                      aria-label={`删除密钥 ${secret.name}`}
                      onClick={() => setDeleteTarget(secret)}
                    >
                      <IconTrash size={14} />
                    </ActionIcon>
                  </Group>
                </div>

                <div className="secret-card-fields">
                  {secret.fields.map((field) => (
                    <div key={field.key} className="secret-field-chip">
                      <div className="secret-field-chip-top">
                        <span>{field.label || field.key}</span>
                        <span>
                          {field.sensitive ? '加密' : '公开'} · <Code fz={10}>{field.key}</Code>
                        </span>
                      </div>
                      <div className="secret-field-chip-val" title={field.sensitive ? '敏感值已加密隐藏' : field.public_value}>
                        {field.sensitive
                          ? field.has_value
                            ? field.masked_preview || '••••••••'
                            : '（未填写）'
                          : field.public_value || '（未填写）'}
                      </div>
                    </div>
                  ))}
                </div>

                <div className="secret-card-meta">
                  <div className="secret-meta-group">
                    <IconWorld size={13} aria-hidden="true" />
                    <span>白名单域名：</span>
                    {secret.allowed_hosts.length > 0 ? (
                      secret.allowed_hosts.map((h) => (
                        <Badge key={h} size="xs" variant="outline" color="gray" style={{ textTransform: 'none' }}>
                          {h}
                        </Badge>
                      ))
                    ) : (
                      <Text size="xs" c="orange">未配置（L1 代理请求将被拦截）</Text>
                    )}
                  </div>

                  <div className="secret-meta-group">
                    <IconRobot size={13} aria-hidden="true" />
                    <span>已授权 Bot：</span>
                    {secret.bound_bots.length > 0 ? (
                      secret.bound_bots.map((b) => (
                        <Badge
                          key={`${b.bot_id}-${b.alias}`}
                          size="xs"
                          variant="light"
                          color={b.allow_env_exec ? 'orange' : 'teal'}
                          style={{ textTransform: 'none' }}
                        >
                          {b.bot_name} ({b.alias} · {b.allow_env_exec ? 'L1+L2' : 'L1 零明文'})
                        </Badge>
                      ))
                    ) : (
                      <span>暂未绑定（前往专才 Bot → 配置与协作引用）</span>
                    )}
                  </div>
                </div>

                {testRes && (
                  <Alert
                    color={testRes.ok ? 'teal' : 'orange'}
                    icon={testRes.ok ? <IconCheck size={15} /> : <IconAlertTriangle size={15} />}
                    title={testRes.ok ? '校验通过' : '校验未通过'}
                  >
                    <Stack gap={4}>
                      <Text size="xs">{testRes.message}</Text>
                      {testRes.hint && (
                        <Text size="xs" fw={600}>
                          {testRes.hint}
                        </Text>
                      )}
                    </Stack>
                  </Alert>
                )}
              </article>
            )
          })}
        </div>
      )}

      <section className="secret-audit-section" aria-label="密钥调用审计">
        <Group justify="space-between" align="center">
          <div>
            <Text size="sm" fw={600}>最近调用审计</Text>
            <Text size="xs" c="dimmed">记录所有专才 Bot 的代理请求、令牌代换、子进程注入与越权拦截记录（不含明文值）。</Text>
          </div>
          <Button
            type="button"
            size="compact-xs"
            variant="subtle"
            leftSection={<IconRefresh size={13} />}
            loading={auditQuery.isFetching}
            onClick={() => void auditQuery.refetch()}
          >
            刷新审计
          </Button>
        </Group>

        {auditItems.length === 0 ? (
          <Text size="xs" c="dimmed">暂无调用记录。</Text>
        ) : (
          <div className="secret-audit-table-wrap">
            <table className="secret-audit-table">
              <thead>
                <tr>
                  <th>时间</th>
                  <th>方式</th>
                  <th>密钥 / 别名</th>
                  <th>专才 Bot</th>
                  <th>目标</th>
                  <th>结果</th>
                </tr>
              </thead>
              <tbody>
                {auditItems.map((row) => (
                  <tr key={row.id}>
                    <td style={{ whiteSpace: 'nowrap' }}>{formatAuditTime(row.timestamp)}</td>
                    <td style={{ whiteSpace: 'nowrap' }}>
                      <Badge
                        size="xs"
                        variant="light"
                        color={row.action === 'exec_lease' ? 'orange' : 'indigo'}
                        style={{ textTransform: 'none' }}
                      >
                        {actionLabel(row.action)}
                      </Badge>
                    </td>
                    <td>
                      {row.secret_name || row.alias || '—'}
                      {row.alias && row.secret_name ? ` (${row.alias})` : ''}
                    </td>
                    <td>{row.bot_name || '—'}</td>
                    <td className="secret-audit-target">{row.target || '—'}</td>
                    <td>
                      <Badge
                        size="xs"
                        variant="light"
                        color={row.status === 'ok' ? 'teal' : row.status === 'denied' ? 'red' : 'orange'}
                        style={{ textTransform: 'none' }}
                      >
                        {row.status === 'ok' ? '通过' : row.status === 'denied' ? '已拦截' : '失败'}
                      </Badge>
                      {row.detail && (
                        <Text size="xs" c="dimmed" mt={2}>
                          {row.detail}
                        </Text>
                      )}
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        )}
      </section>

      {/* Create / Edit Secret Modal (100% generic, platform-agnostic) */}
      <Modal
        opened={modalOpen}
        onClose={() => {
          if (!saving) setModalOpen(false)
        }}
        title={<span id={formTitleId}>{editingSecret ? `编辑密钥：${editingSecret.name}` : '新建密钥'}</span>}
        size="lg"
        centered
      >
        <form onSubmit={(e) => void handleSubmit(e)} aria-labelledby={formTitleId} noValidate>
          <Stack gap="sm">
            {!editingSecret && providers.length > 0 && (
              <fieldset className="secret-provider-fieldset">
                <legend>使用已启用插件提供的密钥模板（可选，默认纯通用自定义）</legend>
                <div className="secret-provider-grid">
                  <label className={`secret-provider-option${selectedProviderId === '' ? ' is-selected' : ''}`}>
                    <input
                      type="radio"
                      name="secret_provider"
                      value=""
                      checked={selectedProviderId === ''}
                      onChange={() => applyProviderPreset('')}
                    />
                    <span>
                      <span className="secret-provider-option-title">通用自定义密钥</span>
                      <span className="secret-provider-option-meta">自由配置任意字段、白名单与可选令牌换取规则</span>
                    </span>
                  </label>
                  {providers.map((p) => {
                    const checked = selectedProviderId === p.id
                    return (
                      <label key={p.id} className={`secret-provider-option${checked ? ' is-selected' : ''}`}>
                        <input
                          type="radio"
                          name="secret_provider"
                          value={p.id}
                          checked={checked}
                          onChange={() => applyProviderPreset(p.id)}
                        />
                        <span>
                          <span className="secret-provider-option-title">{p.name}</span>
                          <span className="secret-provider-option-meta">
                            来自插件「{p.plugin_name}」{p.description ? ` · ${p.description}` : ''}
                          </span>
                        </span>
                      </label>
                    )
                  })}
                </div>
              </fieldset>
            )}

            {!editingSecret && providers.length === 0 && (
              <Text size="xs" c="dimmed">
                当前为纯通用密钥模式。如需某个平台的预填字段、错误诊断或专属 SDK 校验，可在「功能与插件」中按需启用对应密钥适配插件。
              </Text>
            )}

            <Group grow align="flex-start">
              <div>
                <TextInput
                  ref={nameInputRef}
                  label="密钥名称"
                  required
                  value={name}
                  placeholder="例如：开放平台主账号 / 内部发布接口"
                  aria-invalid={nameError ? 'true' : 'false'}
                  aria-describedby={nameError ? nameErrorId : undefined}
                  onChange={(e) => {
                    setName(e.currentTarget.value)
                    if (nameError) setNameError(null)
                  }}
                  onBlur={() => {
                    setNameTouched(true)
                    if (!name.trim()) {
                      setNameError('请输入密钥名称')
                    }
                  }}
                />
                {nameTouched && nameError && (
                  <p id={nameErrorId} className="secret-input-error" role="status">
                    {nameError}
                  </p>
                )}
              </div>

              <TextInput
                label="引用标识（Slug，可选）"
                value={slug}
                placeholder="例如：media_api（留空自动生成）"
                autoCorrect="off"
                autoCapitalize="none"
                spellCheck={false}
                onChange={(e) => setSlug(e.currentTarget.value)}
              />
            </Group>

            <TextInput
              label="备注说明（可选）"
              value={description}
              placeholder="用途与适用范围说明"
              onChange={(e) => setDescription(e.currentTarget.value)}
            />

            <TextInput
              label="允许访问的目标域名白名单（逗号分隔）"
              description="L1 零明文代理与本地网关仅允许向白名单内的 HTTPS 域名注入密钥（支持 *.example.com），防止提示词注入导致密钥外泄。"
              value={allowedHostsText}
              placeholder="例如：api.example.com, *.internal.corp"
              autoCorrect="off"
              autoCapitalize="none"
              spellCheck={false}
              onChange={(e) => setAllowedHostsText(e.currentTarget.value)}
            />

            <Stack gap={6}>
              <Group justify="space-between" align="center">
                <Text size="xs" fw={600}>
                  键值字段（可自由增删，占位符用法：<Code>{'{{secret:字段键名}}'}</Code>）
                </Text>
                <Button type="button" size="compact-xs" variant="subtle" leftSection={<IconPlus size={12} />} onClick={handleAddField}>
                  添加字段
                </Button>
              </Group>

              {fields.map((field) => (
                <div key={field.uid} className="secret-field-row-card">
                  <div className="secret-field-inline-grid">
                    <TextInput
                      size="xs"
                      label="字段键名"
                      value={field.key}
                      placeholder="如 app_id / api_key"
                      autoCorrect="off"
                      autoCapitalize="none"
                      spellCheck={false}
                      onChange={(e) => handleUpdateField(field.uid, { key: e.currentTarget.value })}
                    />
                    <TextInput
                      size="xs"
                      label="显示名称"
                      value={field.label}
                      placeholder="便于识别的标签"
                      onChange={(e) => handleUpdateField(field.uid, { label: e.currentTarget.value })}
                    />
                    <TextInput
                      size="xs"
                      label="默认环境变量名（L2 可选）"
                      value={field.env_name}
                      placeholder="如 APP_SECRET"
                      autoCorrect="off"
                      autoCapitalize="none"
                      spellCheck={false}
                      onChange={(e) => handleUpdateField(field.uid, { env_name: e.currentTarget.value })}
                    />
                    <Group gap={6} align="center" pb={4}>
                      <Switch
                        size="xs"
                        label="加密"
                        checked={field.sensitive}
                        onChange={(e) => handleUpdateField(field.uid, { sensitive: e.currentTarget.checked })}
                      />
                      {fields.length > 1 && (
                        <ActionIcon
                          type="button"
                          size="sm"
                          variant="subtle"
                          color="red"
                          aria-label={`移除字段 ${field.key || field.label}`}
                          onClick={() => handleRemoveField(field.uid)}
                        >
                          <IconTrash size={13} />
                        </ActionIcon>
                      )}
                    </Group>
                  </div>

                  <Group gap="xs" align="flex-end" wrap="nowrap">
                    <TextInput
                      size="xs"
                      style={{ flex: 1 }}
                      label={field.sensitive ? '密钥值（本机加密存储，支持粘贴）' : '字段值（非敏感，Bot 可见）'}
                      type={field.sensitive && !field.revealed ? 'password' : 'text'}
                      autoComplete={field.sensitive ? 'new-password' : 'off'}
                      autoCorrect="off"
                      autoCapitalize="none"
                      spellCheck={false}
                      value={field.value}
                      placeholder={
                        field.placeholder ||
                        (editingSecret && field.sensitive && field.hasExistingValue
                          ? `已保存（${field.maskedPreview || '••••'}），留空保持原值`
                          : '输入值')
                      }
                      onChange={(e) => handleUpdateField(field.uid, { value: e.currentTarget.value })}
                    />
                    {field.sensitive && (
                      <ActionIcon
                        type="button"
                        variant="default"
                        size="md"
                        aria-pressed={field.revealed}
                        aria-label={field.revealed ? `隐藏 ${field.label || field.key} 输入` : `临时显示 ${field.label || field.key} 输入`}
                        onClick={() => handleUpdateField(field.uid, { revealed: !field.revealed })}
                      >
                        {field.revealed ? <IconEyeOff size={15} /> : <IconEye size={15} />}
                      </ActionIcon>
                    )}
                  </Group>
                </div>
              ))}
            </Stack>

            {/* Optional generic declarative short-lived token exchange rule */}
            <div className="secret-field-row-card">
              <Switch
                size="xs"
                checked={enableTokenExchange}
                onChange={(e) => setEnableTokenExchange(e.currentTarget.checked)}
                label="配置通用短期令牌换取规则（可选：用于将长期密钥换取为短期 access_token，通用于任意 OAuth / AppSecret 平台）"
              />
              {enableTokenExchange && (
                <Stack gap="xs" mt={4}>
                  <Group grow align="flex-start">
                    <TextInput
                      size="xs"
                      label="令牌换取接口 URL"
                      value={tokenUrl}
                      placeholder="https://api.example.com/oauth/token"
                      autoCorrect="off"
                      autoCapitalize="none"
                      spellCheck={false}
                      onChange={(e) => setTokenUrl(e.currentTarget.value)}
                    />
                    <Select
                      size="xs"
                      label="请求体格式"
                      value={tokenContentType}
                      onChange={(v) => setTokenContentType(v === 'form' ? 'form' : 'json')}
                      data={[
                        { value: 'json', label: 'JSON (application/json)' },
                        { value: 'form', label: 'Form (x-www-form-urlencoded)' },
                      ]}
                    />
                  </Group>
                  <Textarea
                    size="xs"
                    minRows={2}
                    autosize
                    label="请求体模板（支持 {{secret:字段键名}} 占位符）"
                    placeholder='{"grant_type":"client_credential","appid":"{{secret:app_id}}","secret":"{{secret:app_secret}}"}'
                    value={tokenBodyTemplate}
                    autoCorrect="off"
                    autoCapitalize="none"
                    spellCheck={false}
                    onChange={(e) => setTokenBodyTemplate(e.currentTarget.value)}
                  />
                  <Group grow align="flex-start">
                    <TextInput
                      size="xs"
                      label="Token 提取 JSON 路径"
                      value={tokenPath}
                      placeholder="access_token 或 data.token"
                      autoCorrect="off"
                      autoCapitalize="none"
                      spellCheck={false}
                      onChange={(e) => setTokenPath(e.currentTarget.value)}
                    />
                    <TextInput
                      size="xs"
                      label="有效期字段路径"
                      value={expiresInPath}
                      placeholder="expires_in"
                      autoCorrect="off"
                      autoCapitalize="none"
                      spellCheck={false}
                      onChange={(e) => setExpiresInPath(e.currentTarget.value)}
                    />
                  </Group>
                  <Group grow align="flex-start">
                    <Select
                      size="xs"
                      label="代理自动注入位置"
                      value={injectIn}
                      onChange={(v) =>
                        setInjectIn(v === 'query' ? 'query' : v === 'header' ? 'header' : 'header_bearer')
                      }
                      data={[
                        { value: 'header_bearer', label: 'Header: Authorization Bearer' },
                        { value: 'header', label: '自定义 HTTP Header' },
                        { value: 'query', label: 'URL Query 参数' },
                      ]}
                    />
                    {injectIn !== 'header_bearer' && (
                      <TextInput
                        size="xs"
                        label={injectIn === 'query' ? 'Query 参数名' : 'Header 名称'}
                        value={injectName}
                        placeholder="如 access_token 或 X-API-Token"
                        autoCorrect="off"
                        autoCapitalize="none"
                        spellCheck={false}
                        onChange={(e) => setInjectName(e.currentTarget.value)}
                      />
                    )}
                  </Group>
                </Stack>
              )}
            </div>

            {fieldsError && (
              <p id={fieldsErrorId} className="secret-input-error" role="status">
                {fieldsError}
              </p>
            )}

            <Group justify="flex-end" gap="xs" mt="xs">
              <Button type="button" variant="default" size="xs" disabled={saving} onClick={() => setModalOpen(false)}>
                取消
              </Button>
              <Button type="submit" color="indigo" size="xs" loading={saving}>
                {editingSecret ? '保存更新' : '加密保存密钥'}
              </Button>
            </Group>
          </Stack>
        </form>
      </Modal>

      {/* Delete confirmation modal */}
      <Modal
        opened={Boolean(deleteTarget)}
        onClose={() => {
          if (!deleting) setDeleteTarget(null)
        }}
        title="删除密钥"
        size="sm"
        centered
      >
        <Stack gap="sm">
          <Text size="sm">
            确定永久删除密钥「<strong>{deleteTarget?.name}</strong>」吗？其本机加密文件与所有已颁发的临时网关令牌将立即清除。
          </Text>
          {deleteTarget && deleteTarget.bound_bots.length > 0 && (
            <Alert color="orange" icon={<IconAlertTriangle size={15} />}>
              <Text size="xs">
                当前有 {deleteTarget.bound_bots.length} 个专才 Bot 引用了此密钥（
                {deleteTarget.bound_bots.map((b) => b.bot_name).join('、')}），删除后这些 Bot 将无法继续调用。
              </Text>
            </Alert>
          )}
          <Group justify="flex-end" gap="xs">
            <Button type="button" variant="default" size="xs" disabled={deleting} onClick={() => setDeleteTarget(null)}>
              取消
            </Button>
            <Button type="button" color="red" size="xs" loading={deleting} onClick={() => void handleConfirmDelete()}>
              确认删除
            </Button>
          </Group>
        </Stack>
      </Modal>
    </div>
  )
}
