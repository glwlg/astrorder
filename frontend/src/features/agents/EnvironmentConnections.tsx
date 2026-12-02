import { useState, useRef, useMemo, useEffect, type ReactNode } from 'react'
import { ActionIcon, Badge, Button, Checkbox, Group, Loader, Menu, Modal, Paper, Progress, Stack, Table, Text, TextInput, Title } from '@mantine/core'
import { IconArrowUpCircle, IconDotsVertical, IconDownload, IconPlayerPlay, IconPlayerStop, IconPuzzle, IconRefresh, IconRocket, IconTerminal } from '@tabler/icons-react'
import { notifications } from '@mantine/notifications'
import { useQuery, useQueryClient } from '@tanstack/react-query'

import { AgentBrandIcon, agentKindLabel } from '../../components/AgentBrandIcon'
import { SettingsDrawer } from '../../components/SettingsDrawer'
import { api } from '../../api/client'
import type { SshConnection } from '../../domain/types'
import { useBackgroundTasks } from '../../state/backgroundTasks'
import { useAstrorderStore } from '../../state/store'
import { trackUpgradeJob } from '../../state/upgradeTasks'
import { useUserIdle } from '../../hooks/useUserIdle'
import { ForceAgentRestartDialog } from './ForceAgentRestartDialog'
import { usePluginSettingsStore } from '../plugins/pluginSettingsStore'
import { canonicalAgentKind, type ManagedAgentKind } from '../plugins/builtinPlugins'
import { AgentEnableModal } from '../toolchain/AgentEnableModal'
import { EnvironmentBootstrapModal } from '../toolchain/EnvironmentBootstrapModal'

const blank = { display_name: '', host: '', port: '22', user: '', ssh_config_alias: '', identity_file: '', workspace: '', codex_executable: '', grok_executable: '', antigravity_executable: '' }
export function EnvironmentConnections({ embedded = false, renderAgentConfiguration }: { embedded?: boolean; renderAgentConfiguration?: (environmentId: string, kind: string) => ReactNode }) {
  const client = useQueryClient()
  const userIdle = useUserIdle()
  const query = useQuery({ queryKey: ['astrorder', 'environments'], queryFn: api.getEnvironments, retry: false, refetchIntervalInBackground: false, refetchInterval: userIdle ? false : 10000 })
  const connections = useQuery({ queryKey: ['astrorder', 'connections'], queryFn: api.getConnections })
  const [busy, setBusy] = useState<string | null>(null)
  const [editing, setEditing] = useState<string | null>(null)
  const [editingOpened, setEditingOpened] = useState(false)
  const [form, setForm] = useState(blank)
  const [selectedId, setSelectedId] = useState('local')
  const [configuration, setConfiguration] = useState<{ environmentId: string; kind: string } | null>(null)
  const [configurationOpened, setConfigurationOpened] = useState(false)
  const [forceRestart, setForceRestart] = useState<{ id: string; name: string } | null>(null)
  const [toolchainConfig, setToolchainConfig] = useState<{ environmentId: string; kind: ManagedAgentKind } | null>(null)
  const [bootstrapEnvId, setBootstrapEnvId] = useState<string | null>(null)
  const enabledPlugins = usePluginSettingsStore((s) => s.enabledPlugins)
  const isAgentEnabled = usePluginSettingsStore((s) => s.isAgentEnabled)
  const items = useMemo(
    () =>
      (query.data?.items ?? []).map((env) => ({
        ...env,
        agents: env.agents.filter((agent) => isAgentEnabled(agent.kind)),
      })),
    [query.data?.items, enabledPlugins, isAgentEnabled],
  )
  const selected = items.find(item => item.id === selectedId) ?? items[0]

  // 一键升级与批量升级状态
  const [batchStarting, setBatchStarting] = useState(false)
  const [batchTaskId, setBatchTaskId] = useState<string | null>(null)
  const batchTask = useBackgroundTasks((state) => batchTaskId ? state.tasks[batchTaskId] : undefined)
  const batchUpgrading = batchStarting || batchTask?.status === 'running'
  const batchLogs = batchTask?.log || ''
  const batchOutcome = batchTask?.detail || ''
  const batchProgress = { current: batchTask?.upgrade?.current || 0, total: batchTask?.upgrade?.total || 0, currentName: batchTask?.upgrade?.target || '' }
  const [batchModalOpen, setBatchModalOpen] = useState(false)
  const [batchMode, setBatchMode] = useState<'node' | 'all'>('all')
  const [selectedAgentIds, setSelectedAgentIds] = useState<Record<string, boolean>>({})
  const [targetsLoading, setTargetsLoading] = useState(false)
  const [upgradeTargets, setUpgradeTargets] = useState<Array<{
    id: string
    name: string
    kind: string
    status: string
    connection_id: string
    current_version: string
    latest_version: string
    has_update: boolean
    version_error?: string
  }>>([])
  const batchLogPreRef = useRef<HTMLPreElement | null>(null)

  useEffect(() => {
    if (batchLogPreRef.current) batchLogPreRef.current.scrollTop = batchLogPreRef.current.scrollHeight
  }, [batchLogs])
  useEffect(() => {
    if (batchTask && batchTask.status !== 'running') void client.invalidateQueries({ queryKey: ['astrorder'] })
  }, [batchTask?.status, client])

  // 打开批量升级前预先读取当前和最新版本号列表
  const openBatchUpgradeDialog = async (mode: 'node' | 'all') => {
    if (batchTask?.status !== 'running') {
      setBatchTaskId(null)
    }
    setBatchMode(mode)
    setBatchModalOpen(true)
    setTargetsLoading(true)
    try {
      const res = await api.getUpgradeTargets()
      const list = res.items || []
      setUpgradeTargets(list)
      // 默认全选该模式下的 Agent
      const filtered = list.filter((a) => {
        if (mode === 'node') {
          if (!selected) return false
          return selected.id === 'local'
            ? !a.connection_id || a.connection_id === 'local'
            : a.connection_id === selected.id
        }
        return true
      })
      // 默认仅选中可以升级的 Agent（若全部都已最新则不勾选或全不选）
      const initialSelected: Record<string, boolean> = {}
      for (const t of filtered) {
        if (t.has_update) {
          initialSelected[t.id] = true
        }
      }
      setSelectedAgentIds(initialSelected)
    } catch (err: unknown) {
      notifications.show({ color: 'red', message: (err as Error)?.message || '读取 Agent 目标列表失败' })
    } finally {
      setTargetsLoading(false)
    }
  }

  // 待升级的目标列表（根据当前打开的模式 node / all 过滤）
  const displayedTargets = useMemo(() => {
    return upgradeTargets.filter((a) => {
      if (!isAgentEnabled(a.kind)) return false
      if (batchMode === 'node') {
        if (!selected) return false
        return selected.id === 'local'
          ? !a.connection_id || a.connection_id === 'local'
          : a.connection_id === selected.id
      }
      return true
    })
  }, [upgradeTargets, batchMode, selected, enabledPlugins, isAgentEnabled])

  // 执行勾选的 Agent 批量升级
  const startSelectedUpgrade = async () => {
    if (batchUpgrading) return
    const targets = displayedTargets.filter((t) => selectedAgentIds[t.id])
    if (targets.length === 0) {
      notifications.show({ color: 'yellow', message: '请至少勾选一个要升级的 Agent。' })
      return
    }

    const title = batchMode === 'node'
      ? `批量升级 [${selected?.name}] Agent (${targets.length})`
      : `批量升级 Agent (${targets.length})`
    setBatchStarting(true)
    try {
      const job = await api.startUpgradeJob(targets.map((target) => target.id), title)
      trackUpgradeJob(job)
      setBatchTaskId(job.id)
    } catch (error) {
      notifications.show({ color: 'red', message: error instanceof Error ? error.message : '启动批量升级失败' })
    } finally {
      setBatchStarting(false)
    }
  }
  const run = async (key: string, action: () => Promise<unknown>) => {
    setBusy(key)
    try {
      await action()
      await client.invalidateQueries({ queryKey: ['astrorder'] })
      if (typeof api.getBootstrap === 'function') {
        try {
          const boot = await api.getBootstrap()
          if (boot) useAstrorderStore.getState().hydrateBootstrap(boot)
        } catch {
          // Non-fatal: WebSocket event projection will also hydrate store.agents
        }
      }
    }
    catch (error) { notifications.show({ color: 'red', message: error instanceof Error ? error.message : '操作未确认' }) }
    finally { setBusy(null) }
  }
  const edit = (row?: SshConnection) => {
    setEditing(row?.id || 'new')
    setEditingOpened(true)
    setForm({
      display_name: row?.display_name || '',
      host: row?.settings?.host || '',
      port: String(row?.settings?.port || 22),
      user: row?.settings?.user || '',
      ssh_config_alias: row?.settings?.ssh_config_alias || '',
      identity_file: row?.settings?.identity_file || '',
      workspace: row?.settings?.workspace || '',
      codex_executable: row?.settings?.codex_executable || '',
      grok_executable: row?.settings?.grok_executable || '',
      antigravity_executable: row?.settings?.antigravity_executable || '',
    })
  }
  const save = async () => {
    const previous = connections.data?.ssh.items.find(row => row.id === editing)?.settings
    const payload = {
      ...previous,
      ...form,
      hermes_path: previous?.hermes_path || null,
      workspace: form.workspace.trim() || previous?.workspace || null,
      codex_executable: form.codex_executable.trim() || null,
      grok_executable: form.grok_executable.trim() || null,
      antigravity_executable: form.antigravity_executable.trim() || null,
      port: Number(form.port),
      profile_name: previous?.profile_name || 'default',
      connection_id: editing === 'new' ? null : editing,
    }
    const saved = editing === 'new' ? await api.saveSshConnection(payload) : await api.updateSshConnection(editing!, payload)
    setEditingOpened(false)
    await api.discoverEnvironment(saved.id)
  }
  const hostAddress = (id: string) => {
    const settings = connections.data?.ssh.items.find(row => row.id === id)?.settings
    return id === 'local' ? '本机自动发现' : settings?.host ? `${settings.user ? `${settings.user}@` : ''}${settings.host}:${settings.port || 22}` : settings?.ssh_config_alias || 'SSH'
  }
  return <section className={`environment-connections${embedded ? ' is-embedded' : ''}`}>
    {embedded && <div className="mobile-connection-toolbar">
      <label className="mobile-connection-select"><span>运行环境</span><select aria-label="运行环境" value={selected?.id ?? ''} onChange={event => setSelectedId(event.currentTarget.value)} disabled={!items.length}>
        {!items.length && <option value="">{query.isLoading ? '正在读取环境…' : '暂无运行环境'}</option>}
        {items.map(item => <option key={item.id} value={item.id}>{item.name}</option>)}
      </select></label>
      <Menu position="bottom-end" withinPortal><Menu.Target><ActionIcon variant="default" size={44} aria-label="环境操作"><IconDotsVertical size={20} /></ActionIcon></Menu.Target><Menu.Dropdown>
        <Menu.Item disabled={!selected || !!busy} onClick={() => selected && void run(selected.id, () => api.discoverEnvironment(selected.id))}>重新发现 Agent</Menu.Item>
        <Menu.Item onClick={() => edit()}>添加 SSH 连接</Menu.Item>
        {selected?.method === 'ssh' && <Menu.Item onClick={() => edit(connections.data?.ssh.items.find(row => row.id === selected.id))}>配置 SSH</Menu.Item>}
        <Menu.Divider />
        <Menu.Item disabled={!selected || batchUpgrading} onClick={() => void openBatchUpgradeDialog('node')}>升级本节点 Agent</Menu.Item>
        <Menu.Item disabled={batchUpgrading} onClick={() => void openBatchUpgradeDialog('all')}>全节点升级</Menu.Item>
        {selected?.method === 'ssh' && <Menu.Item disabled={!!busy || !selected.agents.some(agent => agent.state === 'connected')} onClick={() => void run(`disconnect:${selected.id}`, async () => { for (const agent of selected.agents) { if (agent.state === 'connected') await api.changeEnvironmentAgent(selected.id, agent.kind, false) } })}>断开环境</Menu.Item>}
      </Menu.Dropdown></Menu>
      {selected && <details className="mobile-connection-host-info"><summary>{selected.method === 'local' ? '本机' : 'SSH'} · {selected.agents.filter(agent => agent.state === 'connected').length} / {selected.agents.length} 个 Agent 已接入<span>环境详情</span></summary><p>{hostAddress(selected.id)}{selected.os ? ` · ${selected.os}` : ''}</p></details>}
      {query.isError && <Button variant="default" onClick={() => void query.refetch()}>重新读取连接环境</Button>}
    </div>}
    <div className="connection-hosts-layout">
      {!embedded && <nav className="connection-hosts" aria-label="运行环境">
        <div className="connection-hosts-heading"><Text fw={600} size="xs">主机节点 ({items.length})</Text><Text size="xs" c="dimmed">选择环境</Text></div>
        {query.isLoading && <Text size="xs" role="status">正在发现本机 Agent…</Text>}
        {query.isError && <Button variant="subtle" onClick={() => void query.refetch()}>重新读取连接环境</Button>}
        <div className="connection-host-list">{items.map(item => <button className="connection-host" type="button" key={item.id} aria-pressed={selected?.id === item.id} onClick={() => setSelectedId(item.id)}>
          <span className="connection-host-name">{item.name}<small>{item.agents.some(agent => agent.state === 'error') ? '异常' : item.agents.some(agent => agent.state === 'connected') ? '已连接' : item.discovered ? '已发现' : '待发现'}</small></span>
          <span className="connection-host-address">{hostAddress(item.id)}</span>
          <span className="connection-host-meta">{item.agents.filter(agent => agent.state === 'connected').length} 接入 Agent{item.os ? ` · ${item.os}` : ''}</span>
        </button>)}</div>
        <Stack gap={6} mt="auto">
          <Button variant="default" size="xs" className="connection-add-host" onClick={() => edit()}>添加 SSH 连接</Button>
          <Button
            variant="light"
            color="indigo"
            size="xs"
            leftSection={<IconArrowUpCircle size={14} />}
            loading={batchUpgrading}
            onClick={() => void openBatchUpgradeDialog('all')}
            title="一键选择升级全部环境节点下的所有 Agent"
          >
            全节点升级
          </Button>
        </Stack>
      </nav>}
      <div className="connection-host-detail">
        {selected ? <>
          {!embedded && <header className="connection-detail-header"><div><Group gap="sm"><Title order={3} size="h4">{selected.name}</Title><Text className="connection-address" size="xs">{hostAddress(selected.id)}</Text></Group><Text size="xs" c="dimmed" mt={6}>{selected.method === 'local' ? '本机' : 'SSH'} · {selected.agents.filter(agent => agent.state === 'connected').length} 个 Agent 已接入</Text></div><Group gap="xs">
            <Button
              size="xs"
              variant="light"
              color="teal"
              leftSection={<IconRocket size={14} />}
              onClick={() => setBootstrapEnvId(selected.id === 'local' ? 'local' : `ssh:${selected.id}`)}
              title={`在 [${selected.name}] 上批量检测并安装常用工具与 Agent`}
            >
              初始化环境
            </Button>
            <Button
              size="xs"
              variant="light"
              color="indigo"
              leftSection={<IconArrowUpCircle size={14} />}
              loading={batchUpgrading}
              onClick={() => void openBatchUpgradeDialog('node')}
              title={`一键按序升级当前主机 [${selected.name}] 下的所有 Agent`}
            >
              升级本节点 Agent
            </Button>
            <Button size="xs" variant="default" loading={busy === selected.id} disabled={!!busy} onClick={() => void run(selected.id, () => api.discoverEnvironment(selected.id))}>{selected.discovered ? '重新发现' : '验证 SSH 并发现 Agent'}</Button>
            {selected.method === 'ssh' && <Button size="xs" variant="default" onClick={() => edit(connections.data?.ssh.items.find(row => row.id === selected.id))}>配置 SSH</Button>}
          </Group></header>}
          <div className="connection-agent-list"><Group justify="space-between" mb="sm"><Text size="xs" fw={600}>{embedded ? 'Agent 连接' : '托管 Agent 实例与执行通道'}</Text><Text size="xs" c="dimmed">{embedded ? `${selected.agents.length} 个 Agent` : '运行配置与状态'}</Text></Group>
            {selected.agents.map(agent => <article className="connection-agent-card" key={agent.kind}>
              <span className="connection-agent-icon"><AgentBrandIcon kind={agent.kind} size={22} /></span>
              <div className="connection-agent-description"><Group gap="xs"><Text fw={600} size="sm">{agentKindLabel(agent.kind)}</Text>{agent.daemon_mode && <Text size="xs" c="dimmed" data-testid={`environment-daemon-mode-${selected.id}-${agent.kind}`}>守护进程托管</Text>}</Group>
                {embedded && <details className="mobile-connection-agent-info"><summary>执行路径</summary><Text size="xs" c="dimmed" className="connection-agent-path">{agent.executable || agent.detail || '尚未发现执行路径'}</Text></details>}
                {!embedded && <Text size="xs" c={agent.state === 'error' ? 'red' : 'dimmed'} className="connection-agent-path">{agent.executable || agent.detail || '尚未发现执行路径'}</Text>}
                {Boolean(agent.detail) && (agent.state === 'error' ? (embedded || Boolean(agent.executable)) : (agent.state !== 'connected' && Boolean(agent.executable))) && <Text size="xs" c={agent.state === 'error' ? 'red' : 'yellow'} className="connection-agent-error">{agent.detail}</Text>}
              </div>
              <Text size="xs" className="connection-agent-state" data-state={agent.state} data-available={agent.available ? 'true' : undefined} c={agent.state === 'error' ? 'red' : 'dimmed'}>{agent.state === 'connected' ? '已接入' : agent.state === 'error' ? '连接失败' : agent.state === 'authentication_required' ? '需要登录' : agent.state === 'unsupported' ? '暂不支持' : agent.available ? '已发现' : selected.discovered ? '未安装' : '待发现'}</Text>
              <Group gap="xs" wrap="nowrap">
                {renderAgentConfiguration && <Button size="compact-xs" variant="default" onClick={() => { setConfiguration({ environmentId: selected.id, kind: agent.kind }); setConfigurationOpened(true) }} aria-label={`配置 ${agentKindLabel(agent.kind)}`}>配置</Button>}
                {!agent.available && <Button size="compact-xs" variant="light" color="indigo" leftSection={<IconDownload size={12} />} onClick={() => setToolchainConfig({ environmentId: selected.id === 'local' ? 'local' : `ssh:${selected.id}`, kind: canonicalAgentKind(agent.kind) as ManagedAgentKind })}>安装/路径</Button>}
                {agent.state !== 'connected' && <Button size="compact-xs" disabled={!!busy || !agent.available || Boolean(agent.detail?.includes('尚不支持'))} loading={busy === `${selected.id}:${agent.kind}`} onClick={() => void run(`${selected.id}:${agent.kind}`, () => api.changeEnvironmentAgent(selected.id, agent.kind, true))}>接入</Button>}
                <Menu position="bottom-end" withinPortal><Menu.Target><ActionIcon variant="default" size="sm" aria-label={`${agentKindLabel(agent.kind)} 更多操作`}><IconDotsVertical size={15} /></ActionIcon></Menu.Target><Menu.Dropdown>
                  <Menu.Item leftSection={<IconDownload size={13} />} onClick={() => setToolchainConfig({ environmentId: selected.id === 'local' ? 'local' : `ssh:${selected.id}`, kind: canonicalAgentKind(agent.kind) as ManagedAgentKind })}>安装 / 路径配置</Menu.Item>
                  <Menu.Item disabled={!!busy || agent.state !== 'connected'} onClick={() => void run(`${selected.id}:${agent.kind}`, () => api.changeEnvironmentAgent(selected.id, agent.kind, false))}>断开</Menu.Item>
                  <Menu.Item disabled={!!busy || (!agent.available && agent.state !== 'connected')} onClick={() => void run(`restart:${selected.id}:${agent.kind}`, () => api.restartEnvironmentAgent(selected.id, agent.kind))}>重启</Menu.Item>
                  {agent.kind === 'antigravity' && (
                    <Menu.Item color="red" disabled={!!busy || (!agent.available && agent.state !== 'connected')} onClick={() => setForceRestart({ id: selected.id, name: selected.name })}>强制重启</Menu.Item>
                  )}
                </Menu.Dropdown></Menu>
              </Group>
            </article>)}
            {!selected.agents.length && <Stack gap="xs" py="lg" align="flex-start">
              <Text size="sm" c="dimmed">当前没有已启用的 Agent 插件，可在插件管理中按需启用或引导安装。</Text>
              <Button size="xs" variant="light" color="indigo" leftSection={<IconPuzzle size={14} />} onClick={() => { window.dispatchEvent(new CustomEvent('astrorder:open-settings', { detail: { tab: 'plugins' } })) }}>前往插件管理启用 Agent</Button>
            </Stack>}
          </div>
          {!embedded && <footer className="connection-detail-footer"><Text size="xs" c="dimmed">{hostAddress(selected.id)}</Text>{selected.method === 'ssh' && <Button size="compact-xs" variant="subtle" disabled={!!busy || !selected.agents.some(agent => agent.state === 'connected')} onClick={() => void run(`disconnect:${selected.id}`, async () => { for (const agent of selected.agents) { if (agent.state === 'connected') await api.changeEnvironmentAgent(selected.id, agent.kind, false) } })}>断开环境</Button>}</footer>}
        </> : <Text c="dimmed" p="lg">{query.isLoading ? '正在读取运行环境…' : `${!embedded ? '连接管理 · ' : ''}选择或添加一个运行环境`}</Text>}
      </div>
    </div>
    {forceRestart && (
      <ForceAgentRestartDialog
        environment={forceRestart.name}
        onClose={() => setForceRestart(null)}
        onConfirm={() => void run(`restart:${forceRestart.id}:antigravity`, () => api.restartEnvironmentAgent(forceRestart.id, 'antigravity', true))}
      />
    )}
    <AgentEnableModal
      opened={Boolean(toolchainConfig)}
      kind={toolchainConfig?.kind || null}
      initialEnvironmentId={toolchainConfig?.environmentId || 'local'}
      configureOnly
      onClose={() => setToolchainConfig(null)}
      onEnabled={() => { void client.invalidateQueries({ queryKey: ['astrorder'] }) }}
    />
    <EnvironmentBootstrapModal
      opened={Boolean(bootstrapEnvId)}
      initialEnvironmentId={bootstrapEnvId || 'local'}
      onClose={() => setBootstrapEnvId(null)}
      onCompleted={() => { void client.invalidateQueries({ queryKey: ['astrorder'] }) }}
    />
    <SettingsDrawer closeButtonProps={{ 'aria-label': '关闭运行配置' }} opened={configurationOpened} onClose={() => setConfigurationOpened(false)} onExitTransitionEnd={() => setConfiguration(null)} title={configuration ? `${agentKindLabel(configuration.kind)} · 运行配置` : '运行配置'}>{configuration && renderAgentConfiguration?.(configuration.environmentId, configuration.kind)}</SettingsDrawer>
    <SettingsDrawer closeButtonProps={{ 'aria-label': '关闭 SSH 配置' }} opened={editingOpened} onClose={() => setEditingOpened(false)} onExitTransitionEnd={() => setEditing(null)} title={editing === 'new' ? '配置 SSH 连接' : '修改 SSH 连接'}>
      <Stack>{([['display_name', '连接名称'], ['ssh_config_alias', 'SSH 配置别名'], ['host', '主机'], ['port', '端口'], ['user', '用户'], ['identity_file', '私钥文件引用（不读取或上传）'], ['workspace', '默认远程工作区路径（选填）'], ['codex_executable', 'Codex 远程可执行路径（选填，留空自动探测）'], ['grok_executable', 'Grok 远程可执行路径（选填，留空自动探测）'], ['antigravity_executable', 'Antigravity (agy) 远程可执行路径（选填，留空自动探测）']] as const).map(([field, label]) => <TextInput key={field} label={label} value={form[field]} onChange={event => { const value = event.currentTarget.value; setForm(current => ({ ...current, [field]: value })) }} />)}
        <Text size="sm" c="dimmed">使用系统 SSH 和已审核的主机指纹；保存后自动发现 Agent，不会自动启动或接入它们。</Text>
        <Button loading={busy === 'save'} onClick={() => void run('save', save)}>保存并发现 Agent</Button>
      </Stack>
    </SettingsDrawer>

    {/* 批量升级进度与版本列表弹窗 */}
    <Modal
      opened={batchModalOpen}
      onClose={() => setBatchModalOpen(false)}
      title={
        <Group gap={8}>
          <IconTerminal size={18} color="var(--astr-indigo)" />
          <Text fw={600} size="sm">
            {batchUpgrading ? 'Agent 批量升级中心 · 正在执行' : 'Agent 批量版本检测与升级'}
          </Text>
          {batchUpgrading && <Badge size="xs" color="indigo" variant="light">升级进行中…</Badge>}
        </Group>
      }
      size="xl"
      radius="md"
    >
      <Stack gap="sm">
        {targetsLoading ? (
          <Group justify="center" p="xl">
            <Loader size="sm" />
            <Text size="sm" c="dimmed">正在探测各环境节点的 Agent 当前版本与最新发布版本…</Text>
          </Group>
        ) : !batchUpgrading && !batchLogs ? (
          <>
            <Paper p="xs" withBorder radius="sm" style={{ background: 'var(--astr-surface-muted)' }}>
              <Group justify="space-between">
                <Group gap="xs">
                  <Checkbox
                    size="xs"
                    label="全选所有 Agent"
                    checked={displayedTargets.length > 0 && displayedTargets.every(t => selectedAgentIds[t.id])}
                    indeterminate={displayedTargets.some(t => selectedAgentIds[t.id]) && !displayedTargets.every(t => selectedAgentIds[t.id])}
                    onChange={(e) => {
                      const checked = e.currentTarget.checked
                      const next: Record<string, boolean> = { ...selectedAgentIds }
                      for (const t of displayedTargets) {
                        next[t.id] = checked
                      }
                      setSelectedAgentIds(next)
                    }}
                  />
                  <Button
                    size="compact-xs"
                    variant="subtle"
                    onClick={() => {
                      const next: Record<string, boolean> = {}
                      for (const t of displayedTargets) {
                        if (t.has_update) next[t.id] = true
                      }
                      setSelectedAgentIds(next)
                    }}
                  >
                    仅选有新版本 ({displayedTargets.filter(t => t.has_update).length})
                  </Button>
                </Group>
                <Text size="xs" c="dimmed">
                  已选中 {displayedTargets.filter(t => selectedAgentIds[t.id]).length} / {displayedTargets.length} 个 Agent
                </Text>
              </Group>
            </Paper>

            <Paper withBorder radius="sm" style={{ maxHeight: '360px', overflowY: 'auto' }}>
              <Table verticalSpacing="xs" striped highlightOnHover>
                <Table.Thead>
                  <Table.Tr>
                    <Table.Th style={{ width: 40 }} />
                    <Table.Th>Agent 名称</Table.Th>
                    <Table.Th>所属环境</Table.Th>
                    <Table.Th>当前版本</Table.Th>
                    <Table.Th>官方最新版本</Table.Th>
                    <Table.Th style={{ textAlign: 'right' }}>版本状态</Table.Th>
                  </Table.Tr>
                </Table.Thead>
                <Table.Tbody>
                  {displayedTargets.map((target) => (
                    <Table.Tr key={target.id}>
                      <Table.Td>
                        <Checkbox
                          size="xs"
                          checked={Boolean(selectedAgentIds[target.id])}
                          onChange={(e) => {
                            const checked = e.currentTarget.checked
                            setSelectedAgentIds((prev) => ({ ...prev, [target.id]: checked }))
                          }}
                        />
                      </Table.Td>
                      <Table.Td>
                        <Group gap={6}>
                          <AgentBrandIcon kind={target.kind as any} size={16} />
                          <Text size="xs" fw={600}>{target.name}</Text>
                        </Group>
                      </Table.Td>
                      <Table.Td>
                        <Text size="xs" c="dimmed">
                          {target.connection_id === 'local' ? '本机' : (items.find(i => i.id === target.connection_id)?.name || target.connection_id)}
                        </Text>
                      </Table.Td>
                      <Table.Td>
                        <Text size="xs" ff="monospace">{target.current_version}</Text>
                      </Table.Td>
                      <Table.Td>
                        <Text size="xs" ff="monospace" c={target.has_update ? 'teal' : undefined}>
                          {target.latest_version}
                        </Text>
                      </Table.Td>
                      <Table.Td style={{ textAlign: 'right' }}>
                        {target.version_error ? (
                          <Text size="xs" c="orange" title={target.version_error}>检查失败</Text>
                        ) : target.has_update ? (
                          <Badge size="xs" color="teal" variant="light">可升级</Badge>
                        ) : target.current_version === '未知' ? (
                          <Badge size="xs" color="gray" variant="outline">版本未知</Badge>
                        ) : (
                          <Badge size="xs" color="gray" variant="light">已是最新</Badge>
                        )}
                      </Table.Td>
                    </Table.Tr>
                  ))}
                  {displayedTargets.length === 0 && (
                    <Table.Tr>
                      <Table.Td colSpan={6} style={{ textAlign: 'center', color: 'var(--astr-text-muted)' }}>
                        未发现符合条件的 Agent
                      </Table.Td>
                    </Table.Tr>
                  )}
                </Table.Tbody>
              </Table>
            </Paper>

            <Group justify="space-between" mt="xs">
              <Button
                variant="subtle"
                size="xs"
                leftSection={<IconRefresh size={14} />}
                onClick={() => void openBatchUpgradeDialog(batchMode)}
              >
                重新检测
              </Button>
              <Group gap="xs">
                <Button variant="default" size="xs" onClick={() => setBatchModalOpen(false)}>取消</Button>
                <Button
                  color="indigo"
                  size="xs"
                  leftSection={<IconPlayerPlay size={14} />}
                  onClick={() => void startSelectedUpgrade()}
                  disabled={displayedTargets.filter(t => selectedAgentIds[t.id]).length === 0}
                >
                  开始升级选中 Agent ({displayedTargets.filter(t => selectedAgentIds[t.id]).length})
                </Button>
              </Group>
            </Group>
          </>
        ) : (
          <>
            <Paper p="xs" withBorder radius="sm" style={{ background: 'var(--astr-surface-muted)' }}>
              <Group justify="space-between" mb={6}>
                <Text size="xs" fw={600}>
                  总进度：{batchProgress.current} / {batchProgress.total}
                </Text>
                <Text size="xs" c="dimmed">
                  {batchUpgrading ? (batchProgress.currentName ? `正在升级: ${batchProgress.currentName}` : '正在准备升级队列…') : batchOutcome}
                </Text>
              </Group>
              <Progress
                value={batchProgress.total ? (batchProgress.current / batchProgress.total) * 100 : 0}
                size="sm"
                radius="xl"
                animated={batchUpgrading}
                color={batchTask?.status === 'failed' ? 'red' : batchTask?.status === 'completed' ? 'teal' : 'indigo'}
              />
            </Paper>

            <Paper p="sm" withBorder radius="sm" style={{ background: '#090d16', maxHeight: '380px', overflowY: 'auto' }}>
              <pre ref={batchLogPreRef} style={{ margin: 0, fontSize: '11px', fontFamily: 'monospace', color: '#86efac', whiteSpace: 'pre-wrap', wordBreak: 'break-all' }}>
                {batchLogs || (batchUpgrading ? '正在初始化批量升级任务…' : '任务尚未开始。')}
              </pre>
            </Paper>

            <Group justify="space-between" align="center">
              <Text size="xs" c="dimmed">
                {batchUpgrading ? '关闭此弹窗将自动放入后台任务继续执行。' : ''}
              </Text>
              <Group gap="xs">
                {batchUpgrading && (
                  <Button
                    size="xs"
                    color="red"
                    variant="subtle"
                    leftSection={<IconPlayerStop size={14} />}
                    onClick={() => {
                      if (batchTaskId) useBackgroundTasks.getState().cancel(batchTaskId)
                    }}
                  >
                    中止升级
                  </Button>
                )}
                {!batchUpgrading && (
                  <Button
                    size="xs"
                    variant="light"
                    onClick={() => {
                      setBatchTaskId(null)
                      void openBatchUpgradeDialog(batchMode)
                    }}
                  >
                    返回列表
                  </Button>
                )}
                <Button size="xs" variant="default" onClick={() => setBatchModalOpen(false)}>
                  {batchUpgrading ? '放入后台运行' : '关闭'}
                </Button>
              </Group>
            </Group>
          </>
        )}
      </Stack>
    </Modal>
  </section>
}
