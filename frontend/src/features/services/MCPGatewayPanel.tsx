import { useCallback, useEffect, useMemo, useState } from 'react'
import {
  Badge,
  Button,
  Card,
  Checkbox,
  Code,
  Drawer,
  Group,
  Modal,
  Paper,
  ScrollArea,
  Select,
  SimpleGrid,
  Stack,
  Switch,
  Tabs,
  Text,
  TextInput,
  Tooltip,
} from '@mantine/core'
import { notifications } from '@mantine/notifications'
import {
  IconAlertTriangle,
  IconArrowsExchange,
  IconBolt,
  IconCheck,
  IconCode,
  IconCopy,
  IconDownload,
  IconEdit,
  IconKey,
  IconListDetails,
  IconNetwork,
  IconPlus,
  IconRefresh,
  IconRotateClockwise,
  IconSend,
  IconTrash,
} from '@tabler/icons-react'
import {
  api,
  type McpGatewayAccountInput,
  type McpGatewayCallLog,
  type McpGatewayDispatchResponse,
  type McpGatewayNetworkInfo,
  type McpGatewayProbeResult,
  type McpGatewayService,
} from '../../api/client'

export interface GatewayTargetOption {
  id: string
  name: string
  kind?: string
}

export interface AgentMcpCandidate {
  target_id: string
  target_name: string
  agent: string
  name: string
  transport: string
  url?: string
  enabled: boolean
}

export interface MCPGatewayPanelProps {
  targets: GatewayTargetOption[]
  currentTargetId: string
  currentTargetName: string
  currentTargetMcps: AgentMcpCandidate[]
  createTriggerNonce?: number
  pendingImport?: AgentMcpCandidate | null
  onPendingImportHandled?: () => void
  onGatewayCountChange?: (count: number) => void
  onAgentConfigsChanged?: () => void
}

interface KVRow {
  key: string
  value: string
}

interface AccountDraft {
  id?: string
  name: string
  note: string
  enabled: boolean
  upstream_url_override: string
  headers: KVRow[]
  query_params: KVRow[]
}

const DISPATCH_AGENTS = [
  { id: 'antigravity', label: 'Antigravity' },
  { id: 'codex', label: 'Codex' },
  { id: 'grok', label: 'Grok' },
  { id: 'hermes', label: 'Hermes' },
] as const

const REDACTED = '••••••••'

function makeEmptyAccount(index: number): AccountDraft {
  return {
    name: index === 0 ? '主账号' : `备用账号 ${index}`,
    note: '',
    enabled: true,
    upstream_url_override: '',
    headers: [{ key: 'X-Goog-Api-Key', value: '' }],
    query_params: [],
  }
}

function accountMetaToDraft(acc: McpGatewayService['accounts'][number]): AccountDraft {
  const headers: KVRow[] = (acc.header_keys || []).map((k) => ({
    key: k,
    value: REDACTED,
  }))
  const queryParams: KVRow[] = (acc.query_param_keys || []).map((k) => ({
    key: k,
    value: REDACTED,
  }))
  return {
    id: acc.id,
    name: acc.name,
    note: acc.note || '',
    enabled: acc.enabled,
    upstream_url_override: acc.upstream_url_override || '',
    headers: headers.length > 0 ? headers : [{ key: 'Authorization', value: '' }],
    query_params: queryParams,
  }
}

function kvRowsToRecord(rows: KVRow[]): Record<string, string> {
  const out: Record<string, string> = {}
  for (const row of rows) {
    const k = row.key.trim()
    const v = row.value.trim()
    if (k && v) {
      out[k] = v
    }
  }
  return out
}

function copyText(text: string, label: string) {
  if (typeof navigator !== 'undefined' && navigator.clipboard?.writeText) {
    void navigator.clipboard.writeText(text).then(
      () => notifications.show({ color: 'teal', message: `已复制 ${label}` }),
      () => notifications.show({ color: 'red', message: '复制失败，请手动选中复制' }),
    )
    return
  }
  notifications.show({ color: 'yellow', message: '当前环境不支持自动剪贴板，请手动复制' })
}

function buildSnippets(slug: string, url: string, token: string, requireAuth: boolean) {
  const authHeaderLine = requireAuth && token ? `"Authorization": "Bearer ${token}"` : ''
  const antigravityJson = JSON.stringify(
    {
      mcpServers: {
        [slug]: requireAuth && token
          ? { serverUrl: url, headers: { Authorization: `Bearer ${token}` } }
          : { serverUrl: url },
      },
    },
    null,
    2,
  )
  const cursorJson = JSON.stringify(
    {
      mcpServers: {
        [slug]: requireAuth && token
          ? { url, headers: { Authorization: `Bearer ${token}` } }
          : { url },
      },
    },
    null,
    2,
  )
  const codexToml = [
    `[mcp_servers.${slug}]`,
    `url = "${url}"`,
    ...(requireAuth && token
      ? ['', `[mcp_servers.${slug}.http_headers]`, `Authorization = "Bearer ${token}"`]
      : []),
  ].join('\n')
  const grokToml = [
    `[mcp_servers.${slug}]`,
    `url = "${url}"`,
    ...(requireAuth && token
      ? ['', `[mcp_servers.${slug}.headers]`, `Authorization = "Bearer ${token}"`]
      : []),
  ].join('\n')
  const hermesYaml = [
    'mcp_servers:',
    `  ${slug}:`,
    `    url: "${url}"`,
    ...(requireAuth && token
      ? ['    headers:', `      Authorization: "Bearer ${token}"`]
      : []),
  ].join('\n')
  void authHeaderLine
  return { antigravityJson, codexToml, grokToml, hermesYaml, cursorJson }
}

function formatShortTime(iso?: string): string {
  if (!iso) return '—'
  const d = new Date(iso)
  if (Number.isNaN(d.getTime())) return iso
  return d.toLocaleTimeString('zh-CN', { hour12: false })
}

export function MCPGatewayPanel({
  targets,
  currentTargetId,
  currentTargetName,
  currentTargetMcps,
  createTriggerNonce = 0,
  pendingImport,
  onPendingImportHandled,
  onGatewayCountChange,
  onAgentConfigsChanged,
}: MCPGatewayPanelProps) {
  const [loading, setLoading] = useState(true)
  const [services, setServices] = useState<McpGatewayService[]>([])
  const [network, setNetwork] = useState<McpGatewayNetworkInfo | null>(null)
  const [logs, setLogs] = useState<McpGatewayCallLog[]>([])
  const [customBaseDraft, setCustomBaseDraft] = useState('')
  const [savingBase, setSavingBase] = useState(false)
  const [editingBase, setEditingBase] = useState(false)

  // Probe state keyed by `${serviceId}:${accountId || 'active'}`
  const [probeMap, setProbeMap] = useState<Record<string, { loading?: boolean; result?: McpGatewayProbeResult }>>({})
  const [switchingKey, setSwitchingKey] = useState<string | null>(null)

  // Create / Edit Service Modal
  const [editorOpen, setEditorOpen] = useState(false)
  const [editingService, setEditingService] = useState<McpGatewayService | null>(null)
  const [formSlug, setFormSlug] = useState('')
  const [formDisplayName, setFormDisplayName] = useState('')
  const [formDescription, setFormDescription] = useState('')
  const [formUpstreamURL, setFormUpstreamURL] = useState('')
  const [formRequireAuth, setFormRequireAuth] = useState(true)
  const [formAutoFailover, setFormAutoFailover] = useState(true)
  const [formAccounts, setFormAccounts] = useState<AccountDraft[]>([makeEmptyAccount(0)])
  const [savingService, setSavingService] = useState(false)

  // Dispatch Modal
  const [dispatchService, setDispatchService] = useState<McpGatewayService | null>(null)
  const [dispatchServerName, setDispatchServerName] = useState('')
  const [dispatchMatrix, setDispatchMatrix] = useState<Record<string, boolean>>({})
  const [dispatching, setDispatching] = useState(false)
  const [dispatchResult, setDispatchResult] = useState<McpGatewayDispatchResponse | null>(null)

  // Snippets & Token Modal
  const [snippetService, setSnippetService] = useState<McpGatewayService | null>(null)
  const [snippetData, setSnippetData] = useState<{ gateway_token: string; local_url: string; lan_url: string; require_auth: boolean } | null>(null)
  const [snippetUrlMode, setSnippetUrlMode] = useState<'lan' | 'local'>('lan')
  const [snippetTab, setSnippetTab] = useState<string>('antigravity')
  const [loadingSnippet, setLoadingSnippet] = useState(false)
  const [rotatingToken, setRotatingToken] = useState(false)

  // Import Modal
  const [importOpen, setImportOpen] = useState(false)
  const [importCandidateKey, setImportCandidateKey] = useState('')
  const [importMode, setImportMode] = useState<'new' | 'append'>('new')
  const [importAppendServiceId, setImportAppendServiceId] = useState('')
  const [importSlug, setImportSlug] = useState('')
  const [importDisplayName, setImportDisplayName] = useState('')
  const [importAccountName, setImportAccountName] = useState('')
  const [importReplaceSource, setImportReplaceSource] = useState(true)
  const [importing, setImporting] = useState(false)

  // Call Logs Drawer
  const [logsOpen, setLogsOpen] = useState(false)
  const [logsFilterServiceId, setLogsFilterServiceId] = useState<string>('')

  const httpCandidates = useMemo(
    () =>
      currentTargetMcps.filter(
        (m) => Boolean(m.url) && !String(m.url).includes('/mcp/'),
      ),
    [currentTargetMcps],
  )

  const loadState = useCallback(async () => {
    setLoading(true)
    try {
      const data = await api.getMcpGatewayState()
      setServices(data.services || [])
      setNetwork(data.network || null)
      setLogs(data.logs || [])
      setCustomBaseDraft(data.settings?.custom_base_url || '')
      onGatewayCountChange?.((data.services || []).length)
    } catch (err) {
      notifications.show({
        color: 'red',
        message: err instanceof Error ? err.message : '加载 MCP 网关状态失败',
      })
    } finally {
      setLoading(false)
    }
  }, [onGatewayCountChange])

  useEffect(() => {
    void loadState()
  }, [loadState])

  const openCreateModal = useCallback(() => {
    setEditingService(null)
    setFormSlug('')
    setFormDisplayName('')
    setFormDescription('')
    setFormUpstreamURL('')
    setFormRequireAuth(true)
    setFormAutoFailover(true)
    setFormAccounts([makeEmptyAccount(0)])
    setEditorOpen(true)
  }, [])

  useEffect(() => {
    if (createTriggerNonce > 0) {
      openCreateModal()
    }
  }, [createTriggerNonce, openCreateModal])

  const openEditModal = useCallback((srv: McpGatewayService, appendEmptyAccount = false) => {
    setEditingService(srv)
    setFormSlug(srv.slug)
    setFormDisplayName(srv.display_name)
    setFormDescription(srv.description || '')
    setFormUpstreamURL(srv.upstream_url)
    setFormRequireAuth(srv.require_auth)
    setFormAutoFailover(srv.auto_failover)
    const drafts = (srv.accounts || []).map(accountMetaToDraft)
    if (drafts.length === 0) {
      drafts.push(makeEmptyAccount(0))
    }
    if (appendEmptyAccount) {
      drafts.push(makeEmptyAccount(drafts.length))
    }
    setFormAccounts(drafts)
    setEditorOpen(true)
  }, [])

  const openImportModalWithCandidate = useCallback(
    (cand?: AgentMcpCandidate | null) => {
      const target = cand || httpCandidates[0] || null
      if (target) {
        setImportCandidateKey(`${target.agent}::${target.name}`)
        const cleanSlug = target.name.toLowerCase().replace(/[^a-z0-9._-]+/g, '-').replace(/^-+|-+$/g, '') || 'mcp'
        setImportSlug(cleanSlug)
        setImportDisplayName(target.name)
        setImportAccountName(`来自 ${target.target_name} (${target.agent})`)
        const matchingService = services.find((s) => s.slug === cleanSlug)
        if (matchingService) {
          setImportMode('append')
          setImportAppendServiceId(matchingService.id)
        } else {
          setImportMode('new')
          setImportAppendServiceId(services[0]?.id || '')
        }
      } else {
        setImportCandidateKey('')
        setImportSlug('')
        setImportDisplayName('')
        setImportAccountName('')
        setImportMode('new')
        setImportAppendServiceId(services[0]?.id || '')
      }
      setImportReplaceSource(true)
      setImportOpen(true)
    },
    [httpCandidates, services],
  )

  useEffect(() => {
    if (pendingImport) {
      openImportModalWithCandidate(pendingImport)
      onPendingImportHandled?.()
    }
  }, [pendingImport, openImportModalWithCandidate, onPendingImportHandled])

  const handleSaveCustomBase = async () => {
    setSavingBase(true)
    try {
      const res = await api.updateMcpGatewaySettings({ custom_base_url: customBaseDraft.trim() })
      setNetwork(res.network)
      setEditingBase(false)
      notifications.show({ color: 'teal', message: '已保存 MCP 网关跨机访问基地址' })
    } catch (err) {
      notifications.show({ color: 'red', message: err instanceof Error ? err.message : '保存失败' })
    } finally {
      setSavingBase(false)
    }
  }

  const handleSaveService = async () => {
    if (!formSlug.trim() || !formUpstreamURL.trim()) {
      notifications.show({ color: 'red', message: '请填写服务标识（slug）和上游 MCP 地址' })
      return
    }
    const accountsPayload: McpGatewayAccountInput[] = formAccounts.map((a, idx) => ({
      id: a.id,
      name: a.name.trim() || (idx === 0 ? '主账号' : `备用账号 ${idx}`),
      note: a.note.trim() || undefined,
      enabled: a.enabled,
      upstream_url_override: a.upstream_url_override.trim() || undefined,
      headers: kvRowsToRecord(a.headers),
      query_params: kvRowsToRecord(a.query_params),
    }))
    setSavingService(true)
    try {
      if (editingService) {
        await api.updateMcpGatewayService(editingService.id, {
          slug: formSlug.trim().toLowerCase(),
          display_name: formDisplayName.trim() || formSlug.trim(),
          description: formDescription.trim(),
          upstream_url: formUpstreamURL.trim(),
          require_auth: formRequireAuth,
          auto_failover: formAutoFailover,
          accounts: accountsPayload,
        })
        notifications.show({ color: 'teal', message: `已更新 MCP 网关服务 ${formDisplayName.trim() || formSlug}` })
      } else {
        await api.createMcpGatewayService({
          slug: formSlug.trim().toLowerCase(),
          display_name: formDisplayName.trim() || formSlug.trim(),
          description: formDescription.trim() || undefined,
          upstream_url: formUpstreamURL.trim(),
          require_auth: formRequireAuth,
          auto_failover: formAutoFailover,
          accounts: accountsPayload,
        })
        notifications.show({ color: 'teal', message: `已创建 MCP 网关服务 /mcp/${formSlug.trim().toLowerCase()}` })
      }
      setEditorOpen(false)
      await loadState()
    } catch (err) {
      notifications.show({ color: 'red', message: err instanceof Error ? err.message : '保存失败' })
    } finally {
      setSavingService(false)
    }
  }

  const handleToggleServiceField = async (srv: McpGatewayService, patch: { enabled?: boolean; auto_failover?: boolean }) => {
    try {
      const updated = await api.updateMcpGatewayService(srv.id, patch)
      setServices((prev) => prev.map((item) => (item.id === srv.id ? updated : item)))
    } catch (err) {
      notifications.show({ color: 'red', message: err instanceof Error ? err.message : '更新失败' })
    }
  }

  const handleDeleteService = async (srv: McpGatewayService) => {
    if (!window.confirm(`确定删除网关服务「${srv.display_name}」(/mcp/${srv.slug}) 吗？其加密托管的上游 Key 将一并销毁。`)) {
      return
    }
    try {
      await api.deleteMcpGatewayService(srv.id)
      notifications.show({ color: 'teal', message: `已删除 MCP 网关服务 ${srv.display_name}` })
      await loadState()
    } catch (err) {
      notifications.show({ color: 'red', message: err instanceof Error ? err.message : '删除失败' })
    }
  }

  const handleSwitchAccount = async (srv: McpGatewayService, accountId: string, accountName: string) => {
    const key = `${srv.id}:${accountId}`
    setSwitchingKey(key)
    try {
      const updated = await api.switchMcpGatewayAccount(srv.id, accountId)
      setServices((prev) => prev.map((item) => (item.id === srv.id ? updated : item)))
      notifications.show({
        color: 'teal',
        message: `${srv.display_name} 已热切至「${accountName}」，所有机器上的 Agent 下一次调用立即生效`,
      })
    } catch (err) {
      notifications.show({ color: 'red', message: err instanceof Error ? err.message : '切换账号失败' })
    } finally {
      setSwitchingKey(null)
    }
  }

  const handleProbe = async (srv: McpGatewayService, accountId?: string) => {
    const key = `${srv.id}:${accountId || 'active'}`
    setProbeMap((prev) => ({ ...prev, [key]: { loading: true, result: prev[key]?.result } }))
    try {
      const result = await api.probeMcpGatewayService(srv.id, accountId)
      setProbeMap((prev) => ({ ...prev, [key]: { loading: false, result } }))
    } catch (err) {
      setProbeMap((prev) => ({
        ...prev,
        [key]: {
          loading: false,
          result: {
            ok: false,
            latency_ms: 0,
            tools_count: 0,
            tools: [],
            message: err instanceof Error ? err.message : '探测失败',
          },
        },
      }))
    }
  }

  const openSnippetsModal = async (srv: McpGatewayService) => {
    setSnippetService(srv)
    setSnippetData(null)
    setLoadingSnippet(true)
    try {
      const tok = await api.getMcpGatewayToken(srv.id)
      setSnippetData(tok)
    } catch (err) {
      notifications.show({ color: 'red', message: err instanceof Error ? err.message : '读取网关 Token 失败' })
    } finally {
      setLoadingSnippet(false)
    }
  }

  const handleRotateToken = async () => {
    if (!snippetService) return
    if (!window.confirm(`确定轮换「${snippetService.display_name}」的网关 Token 吗？轮换后旧 Token 会立刻失效，需要对各 Agent 重新下发一次。`)) {
      return
    }
    setRotatingToken(true)
    try {
      const res = await api.rotateMcpGatewayToken(snippetService.id)
      setSnippetData((prev) => (prev ? { ...prev, gateway_token: res.gateway_token } : prev))
      setServices((prev) => prev.map((item) => (item.id === snippetService.id ? res.service : item)))
      notifications.show({ color: 'teal', message: '网关 Token 已轮换，请点击「一键下发到 Agent」同步到各机器' })
    } catch (err) {
      notifications.show({ color: 'red', message: err instanceof Error ? err.message : '轮换失败' })
    } finally {
      setRotatingToken(false)
    }
  }

  const openDispatchModal = (srv: McpGatewayService) => {
    setDispatchService(srv)
    setDispatchServerName(srv.slug)
    setDispatchResult(null)
    const initial: Record<string, boolean> = {}
    for (const t of targets) {
      initial[`${t.id}|antigravity`] = t.id === currentTargetId
    }
    setDispatchMatrix(initial)
  }

  const handleConfirmDispatch = async () => {
    if (!dispatchService) return
    const selectedTargets = Object.entries(dispatchMatrix)
      .filter(([, checked]) => checked)
      .map(([k]) => {
        const idx = k.lastIndexOf('|')
        return { target_id: k.slice(0, idx), agent: k.slice(idx + 1) }
      })
    if (selectedTargets.length === 0) {
      notifications.show({ color: 'yellow', message: '请至少勾选一个目标机器与 Agent' })
      return
    }
    setDispatching(true)
    setDispatchResult(null)
    try {
      const res = await api.dispatchMcpGatewayService(dispatchService.id, {
        server_name: dispatchServerName.trim() || dispatchService.slug,
        targets: selectedTargets,
      })
      setDispatchResult(res)
      if (res.success_count === res.total_targets) {
        notifications.show({ color: 'teal', message: `已全部下发成功（${res.success_count}/${res.total_targets}）` })
      } else {
        notifications.show({ color: 'orange', message: `下发完成：成功 ${res.success_count}/${res.total_targets}` })
      }
      onAgentConfigsChanged?.()
    } catch (err) {
      notifications.show({ color: 'red', message: err instanceof Error ? err.message : '下发失败' })
    } finally {
      setDispatching(false)
    }
  }

  const handleConfirmImport = async () => {
    const selected = httpCandidates.find((c) => `${c.agent}::${c.name}` === importCandidateKey)
    if (!selected) {
      notifications.show({ color: 'red', message: '请选择要导入的 HTTP MCP 服务器' })
      return
    }
    setImporting(true)
    try {
      const res = await api.importMcpGatewayService({
        target_id: selected.target_id,
        agent: selected.agent,
        server_name: selected.name,
        slug: importMode === 'new' ? importSlug.trim() : undefined,
        display_name: importMode === 'new' ? importDisplayName.trim() : undefined,
        account_name: importAccountName.trim() || undefined,
        append_to_service_id: importMode === 'append' ? importAppendServiceId : undefined,
        replace_source_mcp: importReplaceSource,
      })
      notifications.show({
        color: 'teal',
        message: res.replaced_source
          ? `已导入「${selected.name}」并自动将源 Agent 切换至星序 MCP 网关`
          : `已导入「${selected.name}」到 MCP 网关`,
      })
      setImportOpen(false)
      await loadState()
      if (res.replaced_source) {
        onAgentConfigsChanged?.()
      }
    } catch (err) {
      notifications.show({ color: 'red', message: err instanceof Error ? err.message : '导入失败' })
    } finally {
      setImporting(false)
    }
  }

  const handleClearLogs = async () => {
    try {
      await api.clearMcpGatewayLogs(logsFilterServiceId || undefined)
      await loadState()
      notifications.show({ color: 'teal', message: '已清空调用日志' })
    } catch (err) {
      notifications.show({ color: 'red', message: err instanceof Error ? err.message : '清空失败' })
    }
  }

  const filteredLogs = useMemo(() => {
    if (!logsFilterServiceId) return logs
    return logs.filter((l) => l.service_id === logsFilterServiceId)
  }, [logs, logsFilterServiceId])

  const effectiveBase = network?.effective_lan_base_url || network?.local_base_url || 'http://127.0.0.1:30001'

  const snippetTexts = useMemo(() => {
    if (!snippetService || !snippetData) return null
    const url = snippetUrlMode === 'local' ? snippetData.local_url : snippetData.lan_url
    return buildSnippets(snippetService.slug, url, snippetData.gateway_token, snippetData.require_auth)
  }, [snippetService, snippetData, snippetUrlMode])

  return (
    <div style={{ flex: 1, padding: 20, overflow: 'auto' }}>
      {/* Top Gateway Info & Network Reachability Banner */}
      <Paper withBorder radius="md" p="md" mb="md" style={{ background: 'var(--cap-card-bg)' }}>
        <Group justify="space-between" align="flex-start" wrap="wrap" gap="sm">
          <div style={{ flex: 1, minWidth: 280 }}>
            <Group gap="xs" align="center">
              <IconNetwork size={18} color="var(--astr-indigo, #4c6ef5)" />
              <h3 style={{ margin: 0, fontSize: 15, fontWeight: 700, color: 'var(--cap-text-primary)' }}>
                星序 MCP 网关
              </h3>
              <Badge size="xs" variant="light" color="indigo">
                统一代理 · 多账号 Key 热切
              </Badge>
              {network && (
                <Badge size="xs" variant="light" color={network.lan_accessible ? 'teal' : 'yellow'}>
                  {network.lan_accessible ? '局域网可达' : '仅本机监听'}
                </Badge>
              )}
            </Group>
            <Text size="xs" c="dimmed" mt={4}>
              各机器 Agent 只需一次性指向星序网关地址，上游真实 API Key 加密托管在星序内；换号或轮换 Key 时在此一键切换，所有机器下一次调用立即生效。
            </Text>

            {network && (
              <Group gap="sm" mt={10} wrap="wrap" align="center">
                <Text size="xs" c="dimmed">
                  本机入口：<Code>{network.local_base_url}/mcp/&lt;slug&gt;</Code>
                </Text>
                <Text size="xs" c="dimmed">
                  跨机入口：<Code>{effectiveBase}/mcp/&lt;slug&gt;</Code>
                </Text>
                {!editingBase ? (
                  <Button size="compact-xs" variant="subtle" color="gray" onClick={() => setEditingBase(true)}>
                    自定义跨机基地址
                  </Button>
                ) : (
                  <Group gap={6} wrap="nowrap">
                    <TextInput
                      size="xs"
                      w={240}
                      placeholder="例如 http://192.168.1.50:30001"
                      value={customBaseDraft}
                      onChange={(e) => setCustomBaseDraft(e.currentTarget.value)}
                    />
                    <Button size="compact-xs" color="indigo" loading={savingBase} onClick={() => void handleSaveCustomBase()}>
                      保存
                    </Button>
                    <Button size="compact-xs" variant="subtle" color="gray" onClick={() => setEditingBase(false)}>
                      取消
                    </Button>
                  </Group>
                )}
              </Group>
            )}

            {network && !network.lan_accessible && (
              <Group gap={6} mt={8}>
                <IconAlertTriangle size={14} color="#e8590c" />
                <Text size="xs" c="orange">
                  当前星序仅监听 {network.listen_addr}：本机与 WSL Agent 可直接访问；如需远端 SSH 机器直连，请在「设置 → 网络」开启局域网监听。
                </Text>
              </Group>
            )}
          </div>

          <Group gap="xs" wrap="wrap">
            <Button
              size="xs"
              variant="default"
              leftSection={<IconListDetails size={14} />}
              onClick={() => setLogsOpen(true)}
            >
              调用日志 ({logs.length})
            </Button>
            <Button
              size="xs"
              variant="light"
              color="teal"
              leftSection={<IconDownload size={14} />}
              onClick={() => openImportModalWithCandidate(null)}
            >
              从现有 Agent 导入
            </Button>
            <Button
              size="xs"
              color="indigo"
              leftSection={<IconPlus size={14} />}
              onClick={openCreateModal}
            >
              新建网关 MCP
            </Button>
          </Group>
        </Group>
      </Paper>

      {/* Managed Services List */}
      {loading && services.length === 0 ? (
        <div style={{ padding: 48, textAlign: 'center', color: 'var(--cap-text-muted)', fontSize: 13 }}>
          正在加载 MCP 网关配置...
        </div>
      ) : services.length === 0 ? (
        <Paper withBorder radius="md" p="xl" style={{ textAlign: 'center', background: 'var(--cap-card-bg)' }}>
          <IconNetwork size={32} color="var(--astr-muted)" style={{ opacity: 0.6 }} />
          <Text fw={700} size="sm" mt="sm">尚未纳管任何 MCP 网关服务</Text>
          <Text size="xs" c="dimmed" mt={4} maw={480} mx="auto">
            你可以直接从「{currentTargetName}」现有的 Stitch / Magpie 等 HTTP MCP 一键导入，或手动新建网关服务并添加多个账号 Key 档案。
          </Text>
          <Group justify="center" gap="sm" mt="md">
            <Button size="xs" variant="light" color="teal" leftSection={<IconDownload size={14} />} onClick={() => openImportModalWithCandidate(null)}>
              从现有 Agent 一键导入
            </Button>
            <Button size="xs" color="indigo" leftSection={<IconPlus size={14} />} onClick={openCreateModal}>
              新建网关 MCP
            </Button>
          </Group>
        </Paper>
      ) : (
        <Stack gap="md">
          {services.map((srv) => {
            const gatewayUrl = `${effectiveBase}/mcp/${srv.slug}`
            const activeProbe = probeMap[`${srv.id}:active`]
            return (
              <Card key={srv.id} withBorder radius="md" p="md" style={{ background: 'var(--cap-card-bg)' }}>
                {/* Card Header */}
                <Group justify="space-between" align="flex-start" wrap="wrap" gap="sm">
                  <div>
                    <Group gap="xs" align="center" wrap="wrap">
                      <IconNetwork size={16} color="var(--astr-indigo, #4c6ef5)" />
                      <Text fw={750} size="sm">{srv.display_name}</Text>
                      <Code>/mcp/{srv.slug}</Code>
                      <Badge size="xs" variant="light" color={srv.enabled ? 'teal' : 'gray'}>
                        {srv.enabled ? '● 运行中' : '○ 已停用'}
                      </Badge>
                      {srv.auto_failover && (
                        <Badge size="xs" variant="light" color="orange" leftSection={<IconBolt size={10} />}>
                          401/429 自动切号
                        </Badge>
                      )}
                      {srv.total_calls > 0 && (
                        <Badge size="xs" variant="outline" color="gray">
                          {srv.total_calls} 次调用{srv.last_latency_ms ? ` · ${srv.last_latency_ms}ms` : ''}
                        </Badge>
                      )}
                    </Group>
                    {srv.description && (
                      <Text size="xs" c="dimmed" mt={3}>{srv.description}</Text>
                    )}
                  </div>

                  <Group gap="xs" wrap="nowrap">
                    <Tooltip label="当上游返回 401/403/429 时自动重试并切到下一个备用账号">
                      <Switch
                        size="xs"
                        color="orange"
                        label="自动切号"
                        checked={srv.auto_failover}
                        onChange={(e) => void handleToggleServiceField(srv, { auto_failover: e.currentTarget.checked })}
                      />
                    </Tooltip>
                    <Switch
                      size="sm"
                      color="teal"
                      aria-label={`启停网关服务 ${srv.display_name}`}
                      checked={srv.enabled}
                      onChange={(e) => void handleToggleServiceField(srv, { enabled: e.currentTarget.checked })}
                    />
                    <Button size="compact-xs" variant="subtle" color="gray" aria-label={`编辑网关服务 ${srv.display_name}`} onClick={() => openEditModal(srv)}>
                      <IconEdit size={14} />
                    </Button>
                    <Button size="compact-xs" variant="subtle" color="red" aria-label={`删除网关服务 ${srv.display_name}`} onClick={() => void handleDeleteService(srv)}>
                      <IconTrash size={14} />
                    </Button>
                  </Group>
                </Group>

                {/* Endpoints summary */}
                <Group gap="md" mt="sm" wrap="wrap" style={{ fontSize: 12, color: 'var(--cap-text-secondary)' }}>
                  <Group gap={4} wrap="nowrap">
                    <strong>网关地址:</strong>
                    <Code>{gatewayUrl}</Code>
                    <Button
                      size="compact-xs"
                      variant="subtle"
                      color="gray"
                      aria-label={`复制 ${srv.slug} 网关地址`}
                      onClick={() => copyText(gatewayUrl, '网关地址')}
                    >
                      <IconCopy size={12} />
                    </Button>
                  </Group>
                  <div style={{ wordBreak: 'break-all' }}>
                    <strong>上游:</strong> {srv.upstream_url}
                  </div>
                  <div>
                    <strong>网关 Token:</strong> <Code>{srv.gateway_token_masked}</Code>
                  </div>
                </Group>

                {/* Multi-Account Key Hot-Switcher */}
                <div style={{ marginTop: 14, paddingTop: 12, borderTop: '1px solid var(--cap-border)' }}>
                  <Group justify="space-between" mb={8}>
                    <Group gap={6}>
                      <IconKey size={14} color="var(--astr-muted)" />
                      <Text size="xs" fw={700}>上游账号与 Key 档案 ({srv.accounts.length})</Text>
                      <Text size="xs" c="dimmed">点击切换即刻全网生效，无需改 Agent 配置</Text>
                    </Group>
                    <Button
                      size="compact-xs"
                      variant="subtle"
                      color="indigo"
                      leftSection={<IconPlus size={12} />}
                      onClick={() => openEditModal(srv, true)}
                    >
                      添加账号
                    </Button>
                  </Group>

                  <SimpleGrid cols={{ base: 1, sm: 2, lg: 3 }} spacing="xs">
                    {srv.accounts.map((acc) => {
                      const isActive = acc.id === srv.active_account_id
                      const pState = probeMap[`${srv.id}:${acc.id}`]
                      const isSwitching = switchingKey === `${srv.id}:${acc.id}`
                      return (
                        <Paper
                          key={acc.id}
                          withBorder
                          radius="md"
                          p="xs"
                          style={{
                            borderColor: isActive ? 'var(--astr-indigo, #4c6ef5)' : undefined,
                            background: isActive ? 'color-mix(in srgb, var(--astr-indigo, #4c6ef5) 7%, transparent)' : 'transparent',
                            opacity: acc.enabled ? 1 : 0.6,
                          }}
                        >
                          <Group justify="space-between" align="flex-start" wrap="nowrap" gap={6}>
                            <div style={{ minWidth: 0, flex: 1 }}>
                              <Group gap={5} wrap="nowrap">
                                <Text size="xs" fw={700} truncate>{acc.name}</Text>
                                {isActive && (
                                  <Badge size="xs" color="indigo" variant="filled">当前生效</Badge>
                                )}
                                {!acc.enabled && (
                                  <Badge size="xs" color="gray" variant="light">停用</Badge>
                                )}
                              </Group>
                              <Text size="xs" c="dimmed" mt={2} style={{ fontFamily: 'monospace', fontSize: 11 }} truncate>
                                {acc.masked_preview}
                              </Text>
                              {acc.note && (
                                <Text size="xs" c="dimmed" truncate>{acc.note}</Text>
                              )}
                            </div>

                            {!isActive && acc.enabled && (
                              <Button
                                size="compact-xs"
                                variant="light"
                                color="indigo"
                                loading={isSwitching}
                                leftSection={<IconArrowsExchange size={12} />}
                                onClick={() => void handleSwitchAccount(srv, acc.id, acc.name)}
                              >
                                切换
                              </Button>
                            )}
                          </Group>

                          <Group justify="space-between" mt={8} pt={6} style={{ borderTop: '1px dashed var(--cap-border)' }}>
                            <Text
                              size="xs"
                              c={pState?.result ? (pState.result.ok ? 'teal' : 'red') : acc.last_error ? 'red' : 'dimmed'}
                              style={{ fontSize: 11, flex: 1, minWidth: 0 }}
                              truncate
                              title={pState?.result?.message || acc.last_error || undefined}
                            >
                              {pState?.loading
                                ? '正在握手探测...'
                                : pState?.result
                                  ? `${pState.result.ok ? '✓' : '✗'} ${pState.result.message} (${pState.result.latency_ms}ms)`
                                  : acc.call_count > 0
                                    ? `${acc.call_count} 次调用${acc.last_status ? ` · HTTP ${acc.last_status}` : ''}`
                                    : '未调用'}
                            </Text>
                            <Button
                              size="compact-xs"
                              variant="subtle"
                              color="teal"
                              loading={Boolean(pState?.loading)}
                              onClick={() => void handleProbe(srv, acc.id)}
                            >
                              测试
                            </Button>
                          </Group>
                        </Paper>
                      )
                    })}
                  </SimpleGrid>
                </div>

                {/* Card Action Footer */}
                <Group justify="space-between" align="center" mt="md" pt="xs" style={{ borderTop: '1px solid var(--cap-border)' }} wrap="wrap" gap="xs">
                  <Text
                    size="xs"
                    c={activeProbe?.result ? (activeProbe.result.ok ? 'teal' : 'red') : 'dimmed'}
                  >
                    {activeProbe?.loading
                      ? '正在测试当前账号 MCP 握手与工具列表...'
                      : activeProbe?.result
                        ? `${activeProbe.result.ok ? '✓' : '✗'} ${activeProbe.result.message} · ${activeProbe.result.latency_ms}ms`
                        : srv.last_call_at
                          ? `最近调用 ${formatShortTime(srv.last_call_at)} · HTTP ${srv.last_status || '—'}`
                          : '就绪'}
                  </Text>

                  <Group gap="xs" wrap="wrap">
                    <Button
                      size="xs"
                      variant="subtle"
                      color="teal"
                      loading={Boolean(activeProbe?.loading)}
                      leftSection={<IconRefresh size={13} />}
                      onClick={() => void handleProbe(srv)}
                    >
                      连通测试
                    </Button>
                    <Button
                      size="xs"
                      variant="default"
                      leftSection={<IconCode size={13} />}
                      onClick={() => void openSnippetsModal(srv)}
                    >
                      配置片段
                    </Button>
                    <Button
                      size="xs"
                      color="indigo"
                      leftSection={<IconSend size={13} />}
                      onClick={() => openDispatchModal(srv)}
                    >
                      一键下发到 Agent
                    </Button>
                  </Group>
                </Group>
              </Card>
            )
          })}
        </Stack>
      )}

      {/* ===================== Modal 1: Create / Edit Gateway Service ===================== */}
      <Modal
        opened={editorOpen}
        onClose={() => setEditorOpen(false)}
        title={editingService ? `编辑 MCP 网关服务 · ${editingService.display_name}` : '新建 MCP 网关服务'}
        size="lg"
      >
        <Stack gap="sm">
          <Group grow>
            <TextInput
              label="服务标识 (Slug)"
              description="生成网关路径 /mcp/<slug>"
              placeholder="stitch"
              required
              value={formSlug}
              onChange={(e) => setFormSlug(e.currentTarget.value)}
            />
            <TextInput
              label="显示名称"
              description="便于识别的友好名称"
              placeholder="Google Stitch"
              value={formDisplayName}
              onChange={(e) => setFormDisplayName(e.currentTarget.value)}
            />
          </Group>

          <TextInput
            label="上游 MCP 地址 (Streamable HTTP / SSE)"
            placeholder="https://stitch.googleapis.com/mcp"
            required
            value={formUpstreamURL}
            onChange={(e) => setFormUpstreamURL(e.currentTarget.value)}
          />

          <TextInput
            label="备注说明（可选）"
            placeholder="用于 UI 设计稿生成，支持多 Google 账号切换"
            value={formDescription}
            onChange={(e) => setFormDescription(e.currentTarget.value)}
          />

          <Group gap="lg">
            <Switch
              label="启用网关 Bearer Token 认证（推荐）"
              checked={formRequireAuth}
              onChange={(e) => setFormRequireAuth(e.currentTarget.checked)}
            />
            <Switch
              label="401 / 403 / 429 自动故障切换到备用账号"
              color="orange"
              checked={formAutoFailover}
              onChange={(e) => setFormAutoFailover(e.currentTarget.checked)}
            />
          </Group>

          <div style={{ marginTop: 6, paddingTop: 10, borderTop: '1px solid var(--cap-border)' }}>
            <Group justify="space-between" mb={8}>
              <Text size="sm" fw={700}>上游账号与 Key 档案</Text>
              <Button
                size="compact-xs"
                variant="light"
                color="indigo"
                leftSection={<IconPlus size={12} />}
                onClick={() => setFormAccounts((prev) => [...prev, makeEmptyAccount(prev.length)])}
              >
                新增账号档案
              </Button>
            </Group>

            <Stack gap="sm">
              {formAccounts.map((acc, idx) => (
                <Paper key={acc.id || `draft-${idx}`} withBorder radius="md" p="sm">
                  <Group justify="space-between" mb="xs">
                    <Group gap="xs" style={{ flex: 1 }}>
                      <TextInput
                        size="xs"
                        w={160}
                        placeholder="账号名称"
                        aria-label={`账号 ${idx + 1} 名称`}
                        value={acc.name}
                        onChange={(e) => {
                          const val = e.currentTarget.value
                          setFormAccounts((prev) => prev.map((it, i) => (i === idx ? { ...it, name: val } : it)))
                        }}
                      />
                      <TextInput
                        size="xs"
                        style={{ flex: 1 }}
                        placeholder="备注（可选，如 个人主号 / 团队额度）"
                        value={acc.note}
                        onChange={(e) => {
                          const val = e.currentTarget.value
                          setFormAccounts((prev) => prev.map((it, i) => (i === idx ? { ...it, note: val } : it)))
                        }}
                      />
                    </Group>
                    <Group gap="xs">
                      <Switch
                        size="xs"
                        label="启用"
                        checked={acc.enabled}
                        onChange={(e) => {
                          const checked = e.currentTarget.checked
                          setFormAccounts((prev) => prev.map((it, i) => (i === idx ? { ...it, enabled: checked } : it)))
                        }}
                      />
                      {formAccounts.length > 1 && (
                        <Button
                          size="compact-xs"
                          variant="subtle"
                          color="red"
                          onClick={() => setFormAccounts((prev) => prev.filter((_, i) => i !== idx))}
                        >
                          <IconTrash size={13} />
                        </Button>
                      )}
                    </Group>
                  </Group>

                  <Stack gap={6}>
                    <Group justify="space-between">
                      <Text size="xs" c="dimmed" fw={600}>鉴权请求头 (Headers，编辑时留空或保持 {REDACTED} 不变)</Text>
                      <Group gap={4}>
                        <Button
                          size="compact-xs"
                          variant="subtle"
                          onClick={() =>
                            setFormAccounts((prev) =>
                              prev.map((it, i) =>
                                i === idx ? { ...it, headers: [...it.headers, { key: 'X-Goog-Api-Key', value: '' }] } : it,
                              ),
                            )
                          }
                        >
                          + X-Goog-Api-Key
                        </Button>
                        <Button
                          size="compact-xs"
                          variant="subtle"
                          onClick={() =>
                            setFormAccounts((prev) =>
                              prev.map((it, i) =>
                                i === idx ? { ...it, headers: [...it.headers, { key: 'Authorization', value: 'Bearer ' }] } : it,
                              ),
                            )
                          }
                        >
                          + Bearer
                        </Button>
                      </Group>
                    </Group>

                    {acc.headers.map((row, hIdx) => (
                      <Group key={hIdx} gap={6} wrap="nowrap">
                        <TextInput
                          size="xs"
                          w={170}
                          placeholder="Header 名"
                          value={row.key}
                          onChange={(e) => {
                            const val = e.currentTarget.value
                            setFormAccounts((prev) =>
                              prev.map((it, i) =>
                                i === idx
                                  ? { ...it, headers: it.headers.map((r, ri) => (ri === hIdx ? { ...r, key: val } : r)) }
                                  : it,
                              ),
                            )
                          }}
                        />
                        <TextInput
                          size="xs"
                          style={{ flex: 1 }}
                          placeholder="粘贴真实 API Key（加密保存）"
                          value={row.value}
                          onChange={(e) => {
                            const val = e.currentTarget.value
                            setFormAccounts((prev) =>
                              prev.map((it, i) =>
                                i === idx
                                  ? { ...it, headers: it.headers.map((r, ri) => (ri === hIdx ? { ...r, value: val } : r)) }
                                  : it,
                              ),
                            )
                          }}
                        />
                        <Button
                          size="compact-xs"
                          variant="subtle"
                          color="gray"
                          onClick={() =>
                            setFormAccounts((prev) =>
                              prev.map((it, i) =>
                                i === idx ? { ...it, headers: it.headers.filter((_, ri) => ri !== hIdx) } : it,
                              ),
                            )
                          }
                        >
                          <IconTrash size={12} />
                        </Button>
                      </Group>
                    ))}

                    <TextInput
                      size="xs"
                      label="上游地址覆盖（可选，若此账号使用不同端点）"
                      placeholder="留空则使用上方统一上游地址"
                      value={acc.upstream_url_override}
                      onChange={(e) => {
                        const val = e.currentTarget.value
                        setFormAccounts((prev) =>
                          prev.map((it, i) => (i === idx ? { ...it, upstream_url_override: val } : it)),
                        )
                      }}
                    />
                  </Stack>
                </Paper>
              ))}
            </Stack>
          </div>

          <Group justify="flex-end" mt="sm">
            <Button variant="default" size="xs" onClick={() => setEditorOpen(false)}>取消</Button>
            <Button color="indigo" size="xs" loading={savingService} onClick={() => void handleSaveService()}>
              {editingService ? '保存修改' : '创建网关服务'}
            </Button>
          </Group>
        </Stack>
      </Modal>

      {/* ===================== Modal 2: One-Click Multi-Machine Agent Dispatch ===================== */}
      <Modal
        opened={Boolean(dispatchService)}
        onClose={() => setDispatchService(null)}
        title={`一键下发到多机 Agent · ${dispatchService?.display_name || ''}`}
        size="lg"
      >
        <Stack gap="sm">
          <Text size="xs" c="dimmed">
            星序会为每台机器自动计算可达的网关地址（本机用 <Code>127.0.0.1</Code>，WSL/SSH 机器自动使用跨机基地址或宿主机 IP）并写入稳定的网关 Token；后续在星序切换账号 Key 时不再需要重复下发。
          </Text>

          <TextInput
            size="xs"
            label="写入 Agent 配置的 MCP 名称"
            description="建议与原名称一致（如 stitch），可直接覆盖旧直连配置"
            value={dispatchServerName}
            onChange={(e) => setDispatchServerName(e.currentTarget.value)}
          />

          <Paper withBorder radius="md" p="sm">
            <Group justify="space-between" mb="xs">
              <Text size="xs" fw={700}>选择目标机器 × Agent</Text>
              <Button
                size="compact-xs"
                variant="subtle"
                onClick={() => {
                  const next: Record<string, boolean> = {}
                  for (const t of targets) {
                    for (const ag of DISPATCH_AGENTS) {
                      next[`${t.id}|${ag.id}`] = true
                    }
                  }
                  setDispatchMatrix(next)
                }}
              >
                全选
              </Button>
            </Group>
            <Stack gap="xs">
              {targets.map((t) => (
                <Group key={t.id} justify="space-between" wrap="wrap" gap="xs">
                  <Text size="xs" fw={600} w={160} truncate title={t.name}>{t.name}</Text>
                  <Group gap="md">
                    {DISPATCH_AGENTS.map((ag) => {
                      const key = `${t.id}|${ag.id}`
                      return (
                        <Checkbox
                          key={key}
                          size="xs"
                          label={ag.label}
                          checked={Boolean(dispatchMatrix[key])}
                          onChange={(e) => {
                            const checked = e.currentTarget.checked
                            setDispatchMatrix((prev) => ({ ...prev, [key]: checked }))
                          }}
                        />
                      )
                    })}
                  </Group>
                </Group>
              ))}
            </Stack>
          </Paper>

          {dispatchResult && (
            <Paper withBorder radius="md" p="sm">
              <Text size="xs" fw={700} mb={6}>
                下发结果（成功 {dispatchResult.success_count} / {dispatchResult.total_targets}）
              </Text>
              <Stack gap={6}>
                {dispatchResult.reports.map((rep, idx) => (
                  <Group key={idx} justify="space-between" wrap="wrap" gap="xs">
                    <Group gap={6}>
                      <Badge size="xs" color={rep.ok ? 'teal' : 'red'}>{rep.ok ? '成功' : '失败'}</Badge>
                      <Text size="xs" fw={600}>{rep.target_name || rep.target_id} · {rep.agent}</Text>
                    </Group>
                    <Text size="xs" c={rep.ok ? 'dimmed' : 'red'} style={{ fontFamily: 'monospace' }}>
                      {rep.ok ? rep.gateway_url : rep.message}
                    </Text>
                  </Group>
                ))}
              </Stack>
            </Paper>
          )}

          <Group justify="flex-end" mt="xs">
            <Button variant="default" size="xs" onClick={() => setDispatchService(null)}>关闭</Button>
            <Button color="indigo" size="xs" loading={dispatching} leftSection={<IconSend size={13} />} onClick={() => void handleConfirmDispatch()}>
              立即下发
            </Button>
          </Group>
        </Stack>
      </Modal>

      {/* ===================== Modal 3: Client Config Snippets & Token Rotation ===================== */}
      <Modal
        opened={Boolean(snippetService)}
        onClose={() => setSnippetService(null)}
        title={`客户端配置片段 · ${snippetService?.display_name || ''}`}
        size="lg"
      >
        {loadingSnippet || !snippetData || !snippetTexts ? (
          <Text size="xs" c="dimmed" py="md">正在读取配置片段...</Text>
        ) : (
          <Stack gap="sm">
            <Group justify="space-between" wrap="wrap">
              <Group gap="xs">
                <Button
                  size="compact-xs"
                  variant={snippetUrlMode === 'lan' ? 'filled' : 'default'}
                  color="indigo"
                  onClick={() => setSnippetUrlMode('lan')}
                >
                  跨机/局域网地址
                </Button>
                <Button
                  size="compact-xs"
                  variant={snippetUrlMode === 'local' ? 'filled' : 'default'}
                  color="indigo"
                  onClick={() => setSnippetUrlMode('local')}
                >
                  本机 127.0.0.1
                </Button>
              </Group>

              <Button
                size="compact-xs"
                variant="light"
                color="orange"
                loading={rotatingToken}
                leftSection={<IconRotateClockwise size={12} />}
                onClick={() => void handleRotateToken()}
              >
                轮换网关 Token
              </Button>
            </Group>

            <Tabs value={snippetTab} onChange={(v) => v && setSnippetTab(v)}>
              <Tabs.List>
                <Tabs.Tab value="antigravity">Antigravity</Tabs.Tab>
                <Tabs.Tab value="codex">Codex</Tabs.Tab>
                <Tabs.Tab value="grok">Grok</Tabs.Tab>
                <Tabs.Tab value="hermes">Hermes</Tabs.Tab>
                <Tabs.Tab value="cursor">Claude / Cursor</Tabs.Tab>
              </Tabs.List>

              {([
                ['antigravity', snippetTexts.antigravityJson, 'Antigravity JSON'],
                ['codex', snippetTexts.codexToml, 'Codex TOML'],
                ['grok', snippetTexts.grokToml, 'Grok TOML'],
                ['hermes', snippetTexts.hermesYaml, 'Hermes YAML'],
                ['cursor', snippetTexts.cursorJson, 'Claude/Cursor JSON'],
              ] as const).map(([key, content, label]) => (
                <Tabs.Panel key={key} value={key} pt="sm">
                  <Code block style={{ fontSize: 12, whiteSpace: 'pre-wrap' }}>{content}</Code>
                  <Group justify="flex-end" mt="xs">
                    <Button size="xs" color="indigo" leftSection={<IconCopy size={13} />} onClick={() => copyText(content, label)}>
                      复制 {label}
                    </Button>
                  </Group>
                </Tabs.Panel>
              ))}
            </Tabs>
          </Stack>
        )}
      </Modal>

      {/* ===================== Modal 4: Import From Existing Agent MCP ===================== */}
      <Modal
        opened={importOpen}
        onClose={() => setImportOpen(false)}
        title={`从「${currentTargetName}」现有 Agent 导入到 MCP 网关`}
        size="md"
      >
        <Stack gap="sm">
          {httpCandidates.length === 0 ? (
            <Text size="xs" c="dimmed" py="sm">
              当前节点「{currentTargetName}」下没有可导入的直连 HTTP/SSE MCP 服务器（已在网关中的或本地 stdio 类型不会列出）。你可以先在左上角切换其他机器，或直接点击「新建网关 MCP」。
            </Text>
          ) : (
            <>
              <Select
                label="选择要导入的 HTTP MCP"
                size="xs"
                value={importCandidateKey}
                onChange={(val) => {
                  if (!val) return
                  setImportCandidateKey(val)
                  const cand = httpCandidates.find((c) => `${c.agent}::${c.name}` === val)
                  if (cand) {
                    const clean = cand.name.toLowerCase().replace(/[^a-z0-9._-]+/g, '-').replace(/^-+|-+$/g, '') || 'mcp'
                    setImportSlug(clean)
                    setImportDisplayName(cand.name)
                    setImportAccountName(`来自 ${cand.target_name} (${cand.agent})`)
                  }
                }}
                data={httpCandidates.map((c) => ({
                  value: `${c.agent}::${c.name}`,
                  label: `${c.name} (${c.agent}) — ${c.url || ''}`,
                }))}
              />

              {services.length > 0 && (
                <Group gap="xs">
                  <Button size="compact-xs" variant={importMode === 'new' ? 'filled' : 'default'} color="indigo" onClick={() => setImportMode('new')}>
                    新建网关服务
                  </Button>
                  <Button size="compact-xs" variant={importMode === 'append' ? 'filled' : 'default'} color="indigo" onClick={() => setImportMode('append')}>
                    追加为已有服务的备用账号
                  </Button>
                </Group>
              )}

              {importMode === 'append' && services.length > 0 ? (
                <Select
                  label="追加到哪个网关服务"
                  size="xs"
                  value={importAppendServiceId}
                  onChange={(v) => v && setImportAppendServiceId(v)}
                  data={services.map((s) => ({ value: s.id, label: `${s.display_name} (/mcp/${s.slug})` }))}
                />
              ) : (
                <Group grow>
                  <TextInput label="服务标识 (Slug)" size="xs" value={importSlug} onChange={(e) => setImportSlug(e.currentTarget.value)} />
                  <TextInput label="显示名称" size="xs" value={importDisplayName} onChange={(e) => setImportDisplayName(e.currentTarget.value)} />
                </Group>
              )}

              <TextInput
                label="导入后的账号档案名称"
                size="xs"
                value={importAccountName}
                onChange={(e) => setImportAccountName(e.currentTarget.value)}
              />

              <Checkbox
                size="xs"
                label="导入成功后，立即将这个源 Agent 的配置切换为走星序 MCP 网关"
                checked={importReplaceSource}
                onChange={(e) => setImportReplaceSource(e.currentTarget.checked)}
              />
            </>
          )}

          <Group justify="flex-end" mt="xs">
            <Button variant="default" size="xs" onClick={() => setImportOpen(false)}>取消</Button>
            {httpCandidates.length > 0 && (
              <Button color="teal" size="xs" loading={importing} leftSection={<IconCheck size={13} />} onClick={() => void handleConfirmImport()}>
                确认导入
              </Button>
            )}
          </Group>
        </Stack>
      </Modal>

      {/* ===================== Drawer: Gateway Call Logs ===================== */}
      <Drawer
        opened={logsOpen}
        onClose={() => setLogsOpen(false)}
        position="right"
        size="lg"
        title="MCP 网关调用日志"
      >
        <Stack gap="sm" h="100%">
          <Group justify="space-between">
            <Select
              size="xs"
              w={220}
              clearable
              placeholder="按 MCP 服务筛选"
              value={logsFilterServiceId || null}
              onChange={(v) => setLogsFilterServiceId(v || '')}
              data={services.map((s) => ({ value: s.id, label: `${s.display_name} (/mcp/${s.slug})` }))}
            />
            <Group gap="xs">
              <Button size="xs" variant="default" leftSection={<IconRefresh size={13} />} onClick={() => void loadState()}>
                刷新
              </Button>
              <Button size="xs" variant="subtle" color="red" onClick={() => void handleClearLogs()}>
                清空
              </Button>
            </Group>
          </Group>

          <ScrollArea style={{ flex: 1 }}>
            <Stack gap="xs">
              {filteredLogs.length === 0 ? (
                <Text size="xs" c="dimmed" ta="center" py="xl">暂无网关调用记录</Text>
              ) : (
                filteredLogs.map((item) => (
                  <Paper key={item.id} withBorder radius="sm" p="xs">
                    <Group justify="space-between" wrap="wrap" gap={6}>
                      <Group gap={6}>
                        <Badge size="xs" color={item.status_code >= 200 && item.status_code < 400 ? 'teal' : 'red'}>
                          {item.status_code || 'ERR'}
                        </Badge>
                        <Code>/mcp/{item.service_slug}</Code>
                        {item.rpc_method && <Badge size="xs" variant="light" color="indigo">{item.rpc_method}</Badge>}
                        {item.failover && <Badge size="xs" variant="light" color="orange">自动切号</Badge>}
                      </Group>
                      <Text size="xs" c="dimmed">{formatShortTime(item.timestamp)} · {item.latency_ms}ms</Text>
                    </Group>
                    <Group gap="sm" mt={4} style={{ fontSize: 11, color: 'var(--cap-text-secondary)' }}>
                      {item.account_name && <span>账号: <strong>{item.account_name}</strong></span>}
                      {item.client_hint && <span>来源: {item.client_hint}</span>}
                    </Group>
                    {item.failover_detail && (
                      <Text size="xs" c="orange" mt={2}>{item.failover_detail}</Text>
                    )}
                    {item.error && (
                      <Text size="xs" c="red" mt={2} style={{ wordBreak: 'break-all' }}>{item.error}</Text>
                    )}
                  </Paper>
                ))
              )}
            </Stack>
          </ScrollArea>
        </Stack>
      </Drawer>
    </div>
  )
}
