import { useCallback, useEffect, useMemo, useRef, useState } from 'react'
import {
  ActionIcon,
  Alert,
  Badge,
  Button,
  Group,
  Loader,
  Modal,
  Paper,
  ScrollArea,
  Stack,
  Text,
  TextInput,
  
  UnstyledButton,
} from '@mantine/core'
import { notifications } from '@mantine/notifications'
import {
  IconArrowUp,
  IconBriefcase,
  IconCode,
  IconFolder,
  IconFolderPlus,
  IconPlus,
  IconRefresh,
  IconServer,
  IconSparkles,
  IconX,
} from '@tabler/icons-react'
import { useNavigate } from 'react-router-dom'
import { useQueryClient } from '@tanstack/react-query'
import { api, authenticatedApiFetch } from '../api/client'
import type { Agent, SshConnection } from '../domain/types'
import { AgentBrandIcon } from './AgentBrandIcon'
import { BrandedSelect } from './BrandedSelect'
import { useAppProfile } from '../features/office/appProfile'
import { openOnboardingWizard } from '../features/office/OnboardingWizard'
import { setProjectOfficeMode } from '../features/office/officeWorkspaceMode'
const emptyAgents: Record<string, Agent> = {}

interface DirectoryItem {
  name: string
  path: string
  is_dir: boolean
}

interface TreeResponse {
  root: string
  name: string
  parent?: string | null
  drives?: string[]
  items: DirectoryItem[]
}

export function AddProjectModal({
  opened,
  onClose,
  agents = emptyAgents,
}: {
  opened: boolean
  onClose: () => void
  agents?: Record<string, Agent>
}) {
  let navigate: ReturnType<typeof useNavigate> | null = null
  try {
    // eslint-disable-next-line react-hooks/rules-of-hooks
    navigate = useNavigate()
  } catch {
    navigate = null
  }
  const queryClient = useQueryClient()
  const appProfile = useAppProfile()
  const [spaceKind, setSpaceKind] = useState<'office' | 'developer'>(() =>
    appProfile === 'office' ? 'office' : 'developer',
  )
  const isOfficeSpace = spaceKind === 'office'

  useEffect(() => {
    if (opened) {
      setSpaceKind(appProfile === 'office' ? 'office' : 'developer')
      if (appProfile === 'office') setConnectionId('local')
    }
  }, [opened, appProfile])

  const [connectionId, setConnectionId] = useState<string>('local')
  const [serverList, setServerList] = useState<Array<{ value: string; label: string }>>([
    { value: 'local', label: '本机 (Local)' },
  ])
  const [loadingServers, setLoadingServers] = useState(false)

  // 目录选择与树形浏览状态
  const [currentPath, setCurrentPath] = useState<string>('')
  const [pathInput, setPathInput] = useState<string>('')
  const [selectedPath, setSelectedPath] = useState<string>('')
  const [parentPath, setParentPath] = useState<string | null>(null)
  const [drives, setDrives] = useState<string[]>([])
  const [dirItems, setDirItems] = useState<DirectoryItem[]>([])
  const [loadingTree, setLoadingTree] = useState(false)
  const [treeError, setTreeError] = useState<string | null>(null)
  const treeRequest = useRef(0)
  const treeAbort = useRef<AbortController | null>(null)

  // 项目属性
  const [projectName, setProjectName] = useState('')
  const projectNameCustomizedRef = useRef(false)
  const [selectedAgentId, setSelectedAgentId] = useState('')
  const [submitting, setSubmitting] = useState(false)

  // 新建文件夹状态
  const [creatingDir, setCreatingDir] = useState(false)
  const [newDirName, setNewDirName] = useState('')
  const [submittingDir, setSubmittingDir] = useState(false)

  // 1. 获取服务器列表 (本机 + 所有已连接或保存的 SSH 服务器)
  useEffect(() => {
    if (!opened) return
    let mounted = true
    setLoadingServers(true)
    void api.getConnections().then((res) => {
      if (!mounted) return
      const list: Array<{ value: string; label: string }> = [{ value: 'local', label: '本机 (Local)' }]
      const sshItems: SshConnection[] = Array.isArray(res.ssh?.items)
        ? res.ssh.items
        : Array.isArray(res.ssh)
          ? (res.ssh as unknown as SshConnection[])
          : []
      for (const conn of sshItems) {
        if (conn && conn.id) {
          const name = conn.display_name || conn.settings?.host || conn.id
          const user = conn.settings?.user || 'root'
          const host = conn.settings?.host || 'remote'
          list.push({
            value: conn.id,
            label: `${name} (${user}@${host})`,
          })
        }
      }
      // 补充通过 agents 发现但未在 sshItems 里的远程 connection_id
      const seen = new Set(list.map((item) => item.value))
      for (const a of Object.values(agents)) {
        if (a.connection_id && a.connection_id !== 'local' && !seen.has(a.connection_id)) {
          seen.add(a.connection_id)
          list.push({ value: a.connection_id, label: `SSH: ${a.name || a.connection_id}` })
        }
      }
      setServerList(list)
    }).catch(() => {
      // 降级使用现有 agents 的 connection_id
      const list: Array<{ value: string; label: string }> = [{ value: 'local', label: '本机 (Local)' }]
      const seen = new Set<string>()
      for (const a of Object.values(agents)) {
        if (a.connection_id && a.connection_id !== 'local' && !seen.has(a.connection_id)) {
          seen.add(a.connection_id)
          list.push({ value: a.connection_id, label: `SSH: ${a.name || a.connection_id}` })
        }
      }
      setServerList(list)
    }).finally(() => {
      if (mounted) setLoadingServers(false)
    })
    return () => { mounted = false }
  }, [opened, agents])

  // 可选 Agent 列表
  const agentOptions = useMemo(() => {
    return Object.values(agents)
      .filter((a) => {
        if (a.status !== 'ready') return false
        if (connectionId === 'local') return !a.connection_id || a.connection_id === 'local'
        return a.connection_id === connectionId
      })
      .map((a) => ({ value: a.id, label: `${a.name} (${a.kind})` }))
  }, [agents, connectionId])

  useEffect(() => {
    if (agentOptions.length === 0) {
      if (selectedAgentId) setSelectedAgentId('')
      return
    }
    if (!selectedAgentId || !agentOptions.some((opt) => opt.value === selectedAgentId)) {
      setSelectedAgentId(agentOptions[0].value)
    }
  }, [agentOptions, selectedAgentId])

  const effectiveAgentId = useMemo(() => {
    if (selectedAgentId && agentOptions.some((opt) => opt.value === selectedAgentId)) {
      return selectedAgentId
    }
    return agentOptions[0]?.value || ''
  }, [agentOptions, selectedAgentId])
  const hasReadyAgent = Boolean(effectiveAgentId)

  // 2. 加载选定服务器下的目录树
  const fetchDirectory = useCallback(async (pathQuery: string) => {
    const requestId = ++treeRequest.current
    treeAbort.current?.abort()
    const controller = new AbortController()
    treeAbort.current = controller
    setLoadingTree(true)
    setTreeError(null)
    try {
      const trimmedPath = pathQuery.trim()
      const params = new URLSearchParams()
      if (trimmedPath) params.set('path', trimmedPath)
      if (connectionId && connectionId !== 'local') params.set('connection_id', connectionId)
      params.set('depth', '1')
      params.set('hide_hidden', '1')
      if (!trimmedPath) params.set('default_home', '1')

      const res = await authenticatedApiFetch(`/api/v1/files/tree?${params.toString()}`, { signal: controller.signal })
      if (!res.ok) {
        const body = await res.json().catch(() => null) as { detail?: string } | null
        throw new Error(`加载目录树失败 (${res.status})${body?.detail ? `：${body.detail}` : ''}`)
      }
      const data: TreeResponse = await res.json()
      if (requestId !== treeRequest.current || controller.signal.aborted) return
      const dirs = (data.items || []).filter((item) => item.is_dir)
      setDirItems(dirs)
      setCurrentPath(data.root)
      setPathInput(data.root)
      setParentPath(data.parent || null)
      setDrives(data.drives || [])
      setSelectedPath(data.root)
      const norm = data.root.replace(/\\/g, '/').replace(/\/+$/, '')
      const baseName = norm.split('/').filter(Boolean).pop() || ''
      if (!projectNameCustomizedRef.current) {
        setProjectName(baseName)
      }
    } catch (err: unknown) {
      if (requestId !== treeRequest.current || controller.signal.aborted) return
      setTreeError(err instanceof Error ? err.message : '加载目录树失败')
    } finally {
      if (requestId === treeRequest.current) setLoadingTree(false)
    }
  }, [connectionId])

  // 切换服务器时重置并重新拉取默认目录（Linux 默认用户 Home 目录）
  useEffect(() => {
    if (!opened) return
    setCurrentPath('')
    setPathInput('')
    setSelectedPath('')
    setParentPath(null)
    setDrives([])
    setDirItems([])
    setProjectName('')
    projectNameCustomizedRef.current = false
    setCreatingDir(false)
    setNewDirName('')
    void fetchDirectory('')
    return () => {
      ++treeRequest.current
      treeAbort.current?.abort()
    }
  }, [connectionId, opened, fetchDirectory])

  // 选择文件夹
  const handleSelectFolder = (folderPath: string) => {
    setSelectedPath(folderPath)
    setPathInput(folderPath)
    const norm = folderPath.replace(/\\/g, '/').replace(/\/+$/, '')
    const baseName = norm.split('/').filter(Boolean).pop() || ''
    if (baseName && !projectNameCustomizedRef.current) {
      setProjectName(baseName)
    }
  }

  // 双击或点击进入文件夹
  const handleEnterFolder = (folderPath: string) => {
    handleSelectFolder(folderPath)
    void fetchDirectory(folderPath)
  }

  // 手动输入路径跳转
  const handleNavigatePathInput = () => {
    const trimmed = pathInput.trim()
    if (!trimmed) {
      void fetchDirectory('')
      return
    }
    void fetchDirectory(trimmed)
  }

  // 返回上一级目录
  const handleGoParent = () => {
    if (parentPath) {
      handleSelectFolder(parentPath)
      void fetchDirectory(parentPath)
    }
  }

  // 新建子文件夹
  const handleCreateDirectory = async () => {
    const trimmed = newDirName.trim()
    if (!trimmed || submittingDir || !currentPath) return
    setSubmittingDir(true)
    try {
      const res = await api.createDirectory(
        currentPath,
        trimmed,
        connectionId === 'local' ? null : connectionId
      )
      notifications.show({
        color: 'teal',
        message: `文件夹「${trimmed}」创建成功`,
      })
      setNewDirName('')
      setCreatingDir(false)
      // 刷新当前目录并直接选中新创建的文件夹作为项目路径
      await fetchDirectory(currentPath)
      if (res.path) {
        handleSelectFolder(res.path)
      }
    } catch (err: unknown) {
      notifications.show({
        color: 'red',
        message: err instanceof Error ? err.message : '创建文件夹失败',
      })
    } finally {
      setSubmittingDir(false)
    }
  }

  // 3. 提交新建项目
  const handleSubmit = async () => {
    if (!selectedPath.trim() || !effectiveAgentId || submitting) return
    setSubmitting(true)
    try {
      const finalName = projectName.trim() || selectedPath.replace(/\\/g, '/').split('/').filter(Boolean).pop() || (isOfficeSpace ? '未命名空间' : '未命名项目')
      const effectiveConn = isOfficeSpace ? null : (connectionId === 'local' ? null : connectionId)
      const res = await api.createProject({
        workspace: selectedPath.trim(),
        name: finalName,
        connection_id: effectiveConn,
        agent_id: effectiveAgentId,
      })

      if (isOfficeSpace) {
        const projKey = res.project?.project_id
          ? `project:${res.project.source_id || 'local'}\u0000${res.project.project_id}`
          : ''
        setProjectOfficeMode({ projectKey: projKey, workspace: selectedPath.trim() }, true)
      }

      // 同时自动为该新项目创建一个会话，以便用户直接进入对话
      const sessionRes = await api.createSession({
        agent_id: effectiveAgentId,
        workspace: selectedPath.trim(),
        title: isOfficeSpace ? '新对话' : '新会话',
        project_id: res.project.project_id,
        project_name: finalName,
      })

      // 刷新项目与会话缓存
      await queryClient.invalidateQueries({ queryKey: ['astrorder', 'projects'] })
      await queryClient.invalidateQueries({ queryKey: ['astrorder', 'sessions'] })
      await queryClient.invalidateQueries({ queryKey: ['astrorder', 'bootstrap'] })

      notifications.show({
        color: 'teal',
        message: isOfficeSpace ? `办公空间「${finalName}」已成功创建` : `项目「${finalName}」已成功创建`,
      })

      onClose()
      if (navigate) {
        navigate(`/chat/${encodeURIComponent(sessionRes.id)}?agent_id=${encodeURIComponent(sessionRes.agent_id)}`)
      } else if (typeof window !== 'undefined') {
        window.location.href = `/chat/${encodeURIComponent(sessionRes.id)}?agent_id=${encodeURIComponent(sessionRes.agent_id)}`
      }
    } catch (err: unknown) {
      notifications.show({
        color: 'red',
        message: err instanceof Error ? err.message : '创建项目失败',
      })
    } finally {
      setSubmitting(false)
    }
  }

  return (
    <Modal
      opened={opened}
      onClose={() => !submitting && onClose()}
      title={
        <Group gap={8}>
          <IconFolderPlus size={20} color="var(--astr-indigo, #5b6cff)" />
          <Text fw={700} size="md">{isOfficeSpace ? '新建办公空间' : '新增项目'}</Text>
        </Group>
      }
      size="lg"
      radius="lg"
      centered
    >
      <Stack gap="md">
        {/* 空间类型：办公空间 vs 开发项目 */}
        <div style={{ display: 'grid', gridTemplateColumns: '1fr 1fr', gap: 10 }}>
          <button
            type="button"
            onClick={() => {
              setSpaceKind('office')
              setConnectionId('local')
            }}
            aria-pressed={isOfficeSpace}
            style={{
              display: 'flex',
              alignItems: 'flex-start',
              gap: 10,
              padding: '10px 12px',
              borderRadius: 10,
              cursor: 'pointer',
              textAlign: 'left',
              background: isOfficeSpace ? 'var(--astr-surface, #ffffff)' : 'var(--astr-surface-muted, #f8fafc)',
              border: isOfficeSpace ? '1.5px solid #18181b' : '1px solid var(--astr-border, #e5e7eb)',
            }}
          >
            <IconBriefcase size={16} style={{ marginTop: 2, flexShrink: 0 }} />
            <div>
              <div style={{ fontSize: 13, fontWeight: 600 }}>办公空间</div>
              <div style={{ fontSize: 11, color: 'var(--astr-muted)', marginTop: 2 }}>
                文档撰写、资料整理与汇报，隐藏开发工具
              </div>
            </div>
          </button>
          <button
            type="button"
            onClick={() => setSpaceKind('developer')}
            aria-pressed={!isOfficeSpace}
            style={{
              display: 'flex',
              alignItems: 'flex-start',
              gap: 10,
              padding: '10px 12px',
              borderRadius: 10,
              cursor: 'pointer',
              textAlign: 'left',
              background: !isOfficeSpace ? 'var(--astr-surface, #ffffff)' : 'var(--astr-surface-muted, #f8fafc)',
              border: !isOfficeSpace ? '1.5px solid #18181b' : '1px solid var(--astr-border, #e5e7eb)',
            }}
          >
            <IconCode size={16} style={{ marginTop: 2, flexShrink: 0 }} />
            <div>
              <div style={{ fontSize: 13, fontWeight: 600 }}>开发项目</div>
              <div style={{ fontSize: 11, color: 'var(--astr-muted)', marginTop: 2 }}>
                代码仓库、Git 分支、终端与远端 SSH 服务器
              </div>
            </div>
          </button>
        </div>

        {/* Step 1: 先选服务器（仅开发项目展示） */}
        {!isOfficeSpace && (
          <BrandedSelect
            label="1. 选择运行服务器"
            description="指定项目所在的本地环境或远端 SSH 服务器"
            options={serverList.map((srv) => ({
              value: srv.value,
              label: srv.label,
              icon: loadingServers ? <Loader size={13} /> : <IconServer size={14} color="var(--astr-indigo)" />,
            }))}
            value={connectionId}
            onChange={setConnectionId}
            disabled={loadingServers || submitting}
          />
        )}

        {/* Step 2: 选择文件夹 (复用文件树组件/浏览) */}
        <div>
          <Group justify="space-between" align="flex-end" mb={4}>
            <div>
              <Text size="sm" fw={500}>{isOfficeSpace ? '1. 选择工作文件夹' : '2. 选择项目文件夹'}</Text>
              <Text size="xs" c="dimmed">
                {isOfficeSpace
                  ? '浏览或输入本机文件夹路径（回车进入），用于存放资料、文档与汇报产出'
                  : '在下方浏览或直接输入路径（支持 ~ 与隐藏目录，回车进入）选择代码根目录'}
              </Text>
            </div>
            <Button
              size="compact-xs"
              variant="light"
              leftSection={<IconPlus size={13} />}
              onClick={() => {
                setCreatingDir((v) => !v)
                setNewDirName('')
              }}
              disabled={loadingTree || submitting || !currentPath}
            >
              新建文件夹
            </Button>
          </Group>
          
          <Paper withBorder radius="md" p="xs" style={{ background: 'var(--astr-surface-muted, #f8fafc)' }}>
            {/* 新建文件夹输入栏 */}
            {creatingDir && (
              <Group gap={6} mb="xs" wrap="nowrap" p="xs" style={{ background: 'var(--astr-surface, #ffffff)', borderRadius: 6, border: '1px dashed var(--mantine-color-blue-4)' }}>
                <IconFolderPlus size={16} color="var(--mantine-color-blue-6)" style={{ flexShrink: 0 }} />
                <TextInput
                  size="xs"
                  placeholder="输入新文件夹名称"
                  value={newDirName}
                  onChange={(e) => setNewDirName(e.currentTarget.value)}
                  onKeyDown={(e) => {
                    if (e.key === 'Enter') {
                      e.preventDefault()
                      void handleCreateDirectory()
                    } else if (e.key === 'Escape') {
                      setCreatingDir(false)
                    }
                  }}
                  autoFocus
                  style={{ flex: 1 }}
                  disabled={submittingDir}
                />
                <Button
                  size="compact-xs"
                  variant="filled"
                  color="blue"
                  onClick={() => void handleCreateDirectory()}
                  loading={submittingDir}
                  disabled={!newDirName.trim()}
                >
                  创建
                </Button>
                <ActionIcon
                  size="sm"
                  variant="subtle"
                  color="gray"
                  onClick={() => setCreatingDir(false)}
                  disabled={submittingDir}
                >
                  <IconX size={14} />
                </ActionIcon>
              </Group>
            )}

            {/* 路径导航条与上一级按钮 */}
            <Group justify="space-between" mb="xs" wrap="wrap" gap="xs">
              <Group gap={6} wrap="nowrap" style={{ minWidth: 0, flex: 1 }}>
                <ActionIcon
                  variant="subtle"
                  size="sm"
                  onClick={handleGoParent}
                  disabled={!parentPath || loadingTree}
                  title="返回上一级目录"
                >
                  <IconArrowUp size={14} />
                </ActionIcon>
                <TextInput
                  size="xs"
                  value={pathInput}
                  onChange={(e) => setPathInput(e.currentTarget.value)}
                  onKeyDown={(e) => {
                    if (e.key === 'Enter') {
                      e.preventDefault()
                      handleNavigatePathInput()
                    }
                  }}
                  placeholder="输入路径按回车跳转"
                  style={{ flex: 1, minWidth: 140 }}
                  styles={{ input: { fontFamily: 'monospace', fontSize: 11 } }}
                  disabled={loadingTree}
                  rightSection={
                    <ActionIcon
                      variant="transparent"
                      size="xs"
                      color="gray"
                      onClick={handleNavigatePathInput}
                      title="跳转/刷新"
                    >
                      <IconRefresh size={12} />
                    </ActionIcon>
                  }
                />
                {pathInput.trim() !== '' && pathInput.trim() !== currentPath && (
                  <Button
                    size="compact-xs"
                    variant="light"
                    color="indigo"
                    onClick={handleNavigatePathInput}
                    disabled={loadingTree}
                    style={{ flexShrink: 0 }}
                  >
                    前往
                  </Button>
                )}
              </Group>
              {drives.length > 0 && (
                <Group gap={4} wrap="nowrap" style={{ flexShrink: 0 }}>
                  {drives.map((d) => {
                    const isCurrentDrive = currentPath.toUpperCase().startsWith(d.toUpperCase())
                    return (
                      <Button
                        key={d}
                        size="compact-xs"
                        variant={isCurrentDrive ? 'filled' : 'light'}
                        color="indigo"
                        onClick={() => {
                          setPathInput(d)
                          void fetchDirectory(d)
                        }}
                        style={{ fontFamily: 'monospace', fontWeight: 600, fontSize: 11 }}
                      >
                        {d.replace(/\\$/, '')}
                      </Button>
                    )
                  })}
                </Group>
              )}
            </Group>

            {/* 目录列表 */}
            <ScrollArea.Autosize mah={220}>
              {loadingTree ? (
                <Group justify="center" p="md">
                  <Loader size="sm" />
                  <Text size="xs" c="dimmed">正在读取目录树…</Text>
                </Group>
              ) : treeError ? (
                <Stack gap={6} p="xs">
                  <Text size="xs" c="red">{treeError}</Text>
                  {currentPath && pathInput.trim() !== currentPath && (
                    <Group>
                      <Button
                        size="compact-xs"
                        variant="subtle"
                        color="gray"
                        onClick={() => {
                          setPathInput(currentPath)
                          setTreeError(null)
                        }}
                      >
                        返回当前目录
                      </Button>
                    </Group>
                  )}
                </Stack>
              ) : dirItems.length === 0 ? (
                <Text size="xs" c="dimmed" p="xs" ta="center">当前目录下无子文件夹，可直接选用此目录</Text>
              ) : (
                <Stack gap={2}>
                  {dirItems.map((item) => {
                    const isSelected = selectedPath === item.path
                    return (
                      <UnstyledButton
                        key={item.path}
                        onClick={() => handleSelectFolder(item.path)}
                        onDoubleClick={() => handleEnterFolder(item.path)}
                        p="xs"
                        style={{
                          borderRadius: 6,
                          background: isSelected ? 'color-mix(in srgb, var(--astr-indigo, #5b6cff) 14%, transparent)' : undefined,
                          border: isSelected ? '1px solid color-mix(in srgb, var(--astr-indigo, #5b6cff) 35%, transparent)' : '1px solid transparent',
                        }}
                      >
                        <Group justify="space-between" wrap="nowrap">
                          <Group gap={8} wrap="nowrap" style={{ minWidth: 0 }}>
                            <IconFolder size={16} color={isSelected ? 'var(--astr-indigo, #5b6cff)' : 'var(--astr-muted)'} />
                            <Text size="xs" fw={isSelected ? 600 : 500} truncate style={{ color: 'var(--astr-text)' }}>
                              {item.name}
                            </Text>
                          </Group>
                          <Group gap={4} wrap="nowrap">
                            <Button
                              size="compact-xs"
                              variant="subtle"
                              onClick={(e) => {
                                e.stopPropagation()
                                handleEnterFolder(item.path)
                              }}
                            >
                              进入
                            </Button>
                          </Group>
                        </Group>
                      </UnstyledButton>
                    )
                  })}
                </Stack>
              )}
            </ScrollArea.Autosize>
          </Paper>

          {selectedPath && (
            <Group gap={6} mt={6}>
              <Badge size="xs" color="teal" variant="light">已选目录</Badge>
              <Text size="xs" c="dimmed" style={{ fontFamily: 'monospace', wordBreak: 'break-all' }}>
                {selectedPath}
              </Text>
            </Group>
          )}
        </div>

        {/* Step 3: 项目名称 */}
        <TextInput
          label={isOfficeSpace ? '2. 工作空间名称' : '3. 项目展示名称'}
          placeholder={isOfficeSpace ? '例如：Q4 市场企划 / 客户方案' : '例如：my-project'}
          value={projectName}
          onChange={(e) => {
            const val = e.currentTarget.value
            setProjectName(val)
            projectNameCustomizedRef.current = val.trim().length > 0
          }}
          disabled={submitting}
        />

        {/* Step 4: 默认 Agent（无就绪 Agent 时显示友好引导，绝不硬编码回退 codex） */}
        {!hasReadyAgent ? (
          <Alert color="indigo" variant="light" radius="md">
            <Group justify="space-between" align="center" gap="sm" wrap="wrap">
              <div style={{ flex: 1, minWidth: 200 }}>
                <Text size="xs" fw={600}>
                  {connectionId === 'local'
                    ? '当前尚未检测到可用的 AI 助手引擎'
                    : '该远端服务器暂无就绪的 AI 助手'}
                </Text>
                <Text size="xs" c="dimmed" mt={2}>
                  {connectionId === 'local'
                    ? '请先通过初始化向导完成引擎安装或登录配置，随后即可创建并开始对话。'
                    : '请先确认远端连接状态，或切换回本机并通过初始化向导配置 AI 助手。'}
                </Text>
              </div>
              <Button
                size="compact-xs"
                color="dark"
                leftSection={<IconSparkles size={13} />}
                onClick={() => {
                  onClose()
                  openOnboardingWizard()
                }}
              >
                打开初始化向导
              </Button>
            </Group>
          </Alert>
        ) : agentOptions.length > (isOfficeSpace ? 1 : 0) ? (
          <BrandedSelect
            label={isOfficeSpace ? '3. 默认 AI 助手' : '4. 初始智能体'}
            options={agentOptions.map((opt) => ({
              value: opt.value,
              label: opt.label,
              icon: <AgentBrandIcon kind={agents[opt.value]?.kind} size={15} />,
            }))}
            value={effectiveAgentId}
            onChange={setSelectedAgentId}
            disabled={submitting}
          />
        ) : null}

        <Group justify="flex-end" gap="sm" mt="md">
          <Button variant="subtle" color="gray" onClick={onClose} disabled={submitting}>
            取消
          </Button>
          <Button
            color="indigo"
            onClick={() => void handleSubmit()}
            loading={submitting}
            disabled={!selectedPath.trim() || !projectName.trim() || !hasReadyAgent}
          >
            {isOfficeSpace ? '创建办公空间' : '确定创建项目'}
          </Button>
        </Group>
      </Stack>
    </Modal>
  )
}
