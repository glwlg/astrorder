import { useEffect, useMemo, useState } from 'react'
import { useNavigate } from 'react-router-dom'
import {
  Badge,
  Button,
  Divider,
  Group,
  Menu,
  Modal,
  Popover,
  Stack,
  Text,
  TextInput,
  Tooltip,
  UnstyledButton,
} from '@mantine/core'
import { notifications } from '@mantine/notifications'
import { IconAlertTriangle } from '@tabler/icons-react'
import { useQueryClient } from '@tanstack/react-query'
import { useShallow } from 'zustand/react/shallow'
import { CaretUpIcon, CheckIcon, GitBranchIcon, PlusIcon } from '../../components/workbenchIcons'
import type { Session } from '../../domain/types'
import { useGitStatus } from '../../hooks/useGitStatus'
import { ComposerStatusBarSlots, GitMenuExtensionItems } from '../extensions/SlotRenderer'
import { useSidecarStore } from '../sidecar/sidecarStore'
import { WORKFLOW_GIT_WORKTREE_PLUGIN_ID } from '../plugins/builtinPlugins'
import { usePluginSettingsStore } from '../plugins/pluginSettingsStore'
import { NewSessionDialog } from '../../components/NewSessionDialog'
import { useAstrorderStore } from '../../state/store'
import {
  computeWorkspaceOccupancy,
  getStoredWorktreeOverrides,
  setSessionWorktreeOverride,
  subscribeWorktreeOverrides,
  suggestManagedWorktreeName,
} from './useSessionActiveWorktree'
import { createManagedWorktree, WorktreeGuardApiError } from './worktreeGuardApi'

function WorktreeNewSessionLauncher({
  session,
  onClose,
}: {
  session: Session
  onClose: () => void
}) {
  const navigate = useNavigate()
  const agents = useAstrorderStore((s) => s.agents)
  const rootWorkspace = session.worktree_root_workspace || session.workspace || ''
  const baseName = rootWorkspace.replace(/\\/g, '/').split('/').filter(Boolean).pop() || rootWorkspace
  const project = rootWorkspace ? {
    key: `workspace:${session.connection_id || 'local'}\u0000${rootWorkspace}`,
    label: session.project_name || baseName,
    sessions: [session],
    sessionCount: 1,
    latestUpdatedAt: session.updated_at,
    agentId: session.agent_id,
    workspace: rootWorkspace,
  } : null
  return (
    <NewSessionDialog
      agents={agents}
      project={project}
      initialAgentId={session.agent_id}
      initialWorkspace={rootWorkspace}
      initialWorktreeMode="create"
      onClose={onClose}
      onCreated={(created) => {
        navigate(`/chat/${encodeURIComponent(created.id)}?agent_id=${encodeURIComponent(created.agent_id)}`)
      }}
    />
  )
}

interface GitStatusBarProps {
  session: Session
}

export function GitStatusBar({ session }: GitStatusBarProps) {
  const [createModalOpened, setCreateModalOpened] = useState(false)
  const [createWorktreeSessionOpened, setCreateWorktreeSessionOpened] = useState(false)
  const [newBranchName, setNewBranchName] = useState('')
  const [switching, setSwitching] = useState(false)
  const [menuOpened, setMenuOpened] = useState(false)
  const [occupancyOpened, setOccupancyOpened] = useState(false)
  const [creatingManagedWorktree, setCreatingManagedWorktree] = useState(false)
  const [worktreeOverrides, setWorktreeOverrides] = useState<Record<string, string>>(() => getStoredWorktreeOverrides())
  const queryClient = useQueryClient()
  const allSessions = useAstrorderStore(useShallow((s) => Object.values(s.sessions)))
  const git = useGitStatus(session)
  const statusUnavailable = !session.workspace || git.isError
  const statusLoading = !statusUnavailable && git.isPending
  const branch = statusUnavailable ? null : git.data?.branch || null
  const branches = Array.isArray(git.data?.branches) ? [...new Set(git.data.branches)] : []
  const insertions = git.data?.insertions || 0
  const deletions = git.data?.deletions || 0
  const changedFiles = git.data?.changed_files || 0
  const openGitDiff = useSidecarStore((s) => s.openGitDiff)
  const openWorktrees = useSidecarStore((s) => s.openWorktrees)
  const worktreeEnabled = usePluginSettingsStore((s) => s.isPluginEnabled(WORKFLOW_GIT_WORKTREE_PLUGIN_ID))
  const isLinkedWorktree = Boolean(
    session.worktree_root_workspace
    && session.workspace
    && session.worktree_root_workspace.replace(/\\/g, '/').replace(/\/+$/, '').toLowerCase()
      !== session.workspace.replace(/\\/g, '/').replace(/\/+$/, '').toLowerCase(),
  )

  useEffect(() => {
    return subscribeWorktreeOverrides(() => {
      setWorktreeOverrides(getStoredWorktreeOverrides())
    })
  }, [])

  const occupancy = useMemo(
    () =>
      computeWorkspaceOccupancy(session, allSessions, {
        currentDirty: changedFiles > 0,
        activeOverrides: worktreeOverrides,
      }),
    [allSessions, changedFiles, session, worktreeOverrides],
  )

  const handleCreateManagedWorktree = async () => {
    const targetWorkspace = session.worktree_root_workspace || session.workspace
    if (!targetWorkspace || creatingManagedWorktree) return
    setCreatingManagedWorktree(true)
    try {
      const created = await createManagedWorktree({
        workspace: targetWorkspace,
        session_id: session.id,
        connection_id: session.connection_id,
        name: suggestManagedWorktreeName(session),
      })
      const sessionKey = `${session.agent_id}::${session.id}`
      setSessionWorktreeOverride(sessionKey, created.path, {
        branch: created.branch,
        head: created.head,
      })
      void queryClient.invalidateQueries({ queryKey: ['astrorder', 'git-worktrees'] })
      void queryClient.invalidateQueries({ queryKey: ['astrorder', 'git-status'] })
      setOccupancyOpened(false)
      notifications.show({
        color: 'teal',
        title: created.created ? '已创建隔离 Worktree' : '已切换至已有隔离 Worktree',
        message: `分支 ${created.branch} · ${created.path}`,
      })
    } catch (err: unknown) {
      notifications.show({
        color: 'red',
        message: err instanceof WorktreeGuardApiError
          ? err.detail
          : err instanceof Error
            ? err.message
            : '创建隔离 Worktree 失败',
      })
    } finally {
      setCreatingManagedWorktree(false)
    }
  }

  const handleSwitchBranch = async (targetBranch: string) => {
    if (targetBranch === branch || switching) return
    setSwitching(true)
    try {
      let localToken: string | null = null
      try {
        if (typeof localStorage !== 'undefined') {
          localToken = localStorage.getItem('astrorder:token')
        }
      } catch {}
      const headers: Record<string, string> = { 'Content-Type': 'application/json' }
      if (localToken) {
        headers['Authorization'] = `Bearer ${localToken}`
      }
      const resp = await fetch('/api/v1/git/branch', {
        method: 'POST',
        headers,
        body: JSON.stringify({
          branch: targetBranch,
          create: false,
          workspace: session.workspace,
          session_id: session.id,
          connection_id: session.connection_id,
        }),
      })
      if (!resp.ok) {
        const data = await resp.json().catch(() => ({}))
        notifications.show({
          color: 'red',
          message: data?.detail || '切换分支失败',
        })
      } else {
        await git.refetch()
      }
    } catch (err: unknown) {
      notifications.show({
        color: 'red',
        message: err instanceof Error ? err.message : '网络请求失败',
      })
    } finally {
      setSwitching(false)
    }
  }

  const handleCreateBranch = async () => {
    const cleanName = newBranchName.trim()
    if (!cleanName || switching) return
    setSwitching(true)
    try {
      let localToken: string | null = null
      try {
        if (typeof localStorage !== 'undefined') {
          localToken = localStorage.getItem('astrorder:token')
        }
      } catch {}
      const headers: Record<string, string> = { 'Content-Type': 'application/json' }
      if (localToken) {
        headers['Authorization'] = `Bearer ${localToken}`
      }
      const resp = await fetch('/api/v1/git/branch', {
        method: 'POST',
        headers,
        body: JSON.stringify({
          branch: cleanName,
          create: true,
          workspace: session.workspace,
          session_id: session.id,
          connection_id: session.connection_id,
        }),
      })
      if (!resp.ok) {
        const data = await resp.json().catch(() => ({}))
        notifications.show({
          color: 'red',
          message: data?.detail || '创建新分支失败',
        })
      } else {
        setCreateModalOpened(false)
        setNewBranchName('')
        await git.refetch()
      }
    } catch (err: unknown) {
      notifications.show({
        color: 'red',
        message: err instanceof Error ? err.message : '网络请求失败',
      })
    } finally {
      setSwitching(false)
    }
  }

  const handleOpenDiffTree = () => {
    if (!session.workspace || statusUnavailable) return
    openGitDiff(session.id, session.agent_id, session.workspace, session.connection_id || undefined)
  }

  return (
    <>
      <div
        className="composer-git-status-bar"
      >
        <div className="composer-git-left">
          {/* 左侧：分支选择器（点击切换/新建分支） */}
          <Menu opened={menuOpened} onChange={setMenuOpened} shadow="md" width={280} position="top-start" offset={8}
            middlewares={{
              flip: false,
              shift: { padding: 12 },
              size: {
                padding: 12,
                apply: ({ availableHeight, elements }) => {
                  elements.floating.style.setProperty('--branch-menu-available-height', `${availableHeight}px`)
                },
              },
            }}>
            <Menu.Target>
              <UnstyledButton
                className="composer-git-branch"
                styles={{
                  root: {
                    '&:hover': {
                      background: 'var(--astr-card-hover, rgba(0, 0, 0, 0.05))',
                    },
                  },
                }}
                title={isLinkedWorktree && session.workspace ? `Worktree: ${session.workspace} — 点击切换或创建分支` : '点击切换或创建分支'}
                aria-label="切换或创建 Git 分支"
                disabled={statusUnavailable || !branch || switching}
              >
                <GitBranchIcon size={20} aria-hidden="true" />
                {isLinkedWorktree && (
                  <Badge size="xs" variant="light" color="cyan" px={4} style={{ textTransform: 'none', flexShrink: 0 }}>
                    WT
                  </Badge>
                )}
                <Text size="xs" fw={600}>
                  {branch || (statusLoading ? '读取分支…' : '分支未知')}
                </Text>
                <CaretUpIcon className="composer-git-chevron" size={16} aria-hidden="true" />
              </UnstyledButton>
            </Menu.Target>

            <Menu.Dropdown className="composer-branch-menu">
              <Menu.Label>本地分支列表</Menu.Label>
              {branches.map((b) => (
                <Menu.Item
                  key={b}
                  leftSection={
                    b === branch ? (
                      <CheckIcon size={16} color="var(--astr-green)" />
                    ) : (
                      <span style={{ width: 16 }} />
                    )
                  }
                  onClick={() => void handleSwitchBranch(b)}
                >
                  <Text size="xs" fw={b === branch ? 600 : 400}>
                    {b}
                  </Text>
                </Menu.Item>
              ))}
              <Menu.Divider />
              <Menu.Item
                leftSection={<PlusIcon size={16} color="var(--astr-blue)" />}
                onClick={() => setCreateModalOpened(true)}
              >
                <Text size="xs" c="blue">
                  基于当前创建新分支...
                </Text>
              </Menu.Item>
              <GitMenuExtensionItems session={session} />
              {worktreeEnabled && session.workspace && (
                <>
                  <Menu.Divider />
                  <Menu.Label>Git Worktree 辅助</Menu.Label>
                  <Menu.Item
                    leftSection={<PlusIcon size={16} color="#0ea5e9" />}
                    onClick={() => setCreateWorktreeSessionOpened(true)}
                  >
                    <Text size="xs">
                      基于当前新建 Worktree 会话...
                    </Text>
                  </Menu.Item>
                  <Menu.Item
                    leftSection={<GitBranchIcon size={16} color="#0ea5e9" />}
                    onClick={() => openWorktrees(
                      session.id,
                      session.agent_id,
                      session.worktree_root_workspace || session.workspace || undefined,
                      session.connection_id || undefined,
                    )}
                  >
                    <Text size="xs">
                      管理 Git Worktree 工作区...
                    </Text>
                  </Menu.Item>
                </>
              )}
            </Menu.Dropdown>
          </Menu>

          <ComposerStatusBarSlots
            session={session}
            statusUnavailable={statusUnavailable}
            statusLoading={statusLoading}
            branch={branch}
            ahead={git.data?.ahead}
          />

          {!isLinkedWorktree && occupancy.hasConflict && (
            <Popover
              opened={occupancyOpened}
              onChange={setOccupancyOpened}
              width={340}
              position="top-start"
              shadow="md"
              withArrow
            >
              <Popover.Target>
                <UnstyledButton
                  type="button"
                  aria-label="查看共用工作区的并发会话"
                  onClick={() => setOccupancyOpened((o) => !o)}
                  style={{
                    display: 'inline-flex',
                    alignItems: 'center',
                    gap: 5,
                    padding: '2px 8px',
                    borderRadius: 999,
                    border: '1px solid rgba(217, 119, 6, 0.45)',
                    background: 'rgba(245, 158, 11, 0.14)',
                    color: '#b45309',
                    fontSize: 11.5,
                    fontWeight: 600,
                    lineHeight: 1.4,
                    cursor: 'pointer',
                  }}
                >
                  <IconAlertTriangle size={13} aria-hidden="true" />
                  <span>{occupancy.sharedMainSessions.length} 会话共用工作区</span>
                </UnstyledButton>
              </Popover.Target>
              <Popover.Dropdown p="sm">
                <Stack gap="xs">
                  <Group justify="space-between" align="center" gap="xs">
                    <Group gap={6} align="center">
                      <IconAlertTriangle size={15} color="#d97706" aria-hidden="true" />
                      <Text size="xs" fw={700}>
                        并发工作区占用保护
                      </Text>
                    </Group>
                    <Badge size="xs" variant="light" color="yellow" style={{ textTransform: 'none' }}>
                      {occupancy.sharedMainSessions.length} 未隔离
                    </Badge>
                  </Group>
                  <Text size="xs" c="dimmed">
                    以下活跃会话共用同一主工作区，并行编辑容易产生文件覆盖或锁冲突。
                  </Text>
                  <Stack gap={6} style={{ maxHeight: 180, overflowY: 'auto' }}>
                    {occupancy.occupyingSessions.map((item) => (
                      <Group
                        key={item.sessionKey}
                        justify="space-between"
                        align="center"
                        gap={6}
                        wrap="nowrap"
                        style={{
                          padding: '5px 8px',
                          borderRadius: 6,
                          background: item.isIsolated
                            ? 'rgba(14, 165, 233, 0.06)'
                            : 'rgba(245, 158, 11, 0.08)',
                          border: item.isIsolated
                            ? '1px solid rgba(14, 165, 233, 0.2)'
                            : '1px solid rgba(217, 119, 6, 0.22)',
                        }}
                      >
                        <div style={{ minWidth: 0, flex: 1 }}>
                          <Group gap={4} wrap="nowrap">
                            <Text size="xs" fw={item.isCurrent ? 600 : 500} truncate>
                              {item.session.title || item.session.id}
                            </Text>
                            {item.isCurrent && (
                              <Badge size="xs" variant="light" color="indigo" style={{ flexShrink: 0, textTransform: 'none' }}>
                                当前
                              </Badge>
                            )}
                          </Group>
                          <Text size="10px" c="dimmed" truncate>
                            {item.isRunning ? '运行中' : item.isRecentlyActive ? '近期活跃' : '空闲'}
                          </Text>
                        </div>
                        <Badge
                          size="xs"
                          variant="light"
                          color={item.isIsolated ? 'cyan' : 'yellow'}
                          style={{ flexShrink: 0, textTransform: 'none' }}
                        >
                          {item.isIsolated
                            ? item.worktreeBranch
                              ? `WT · ${item.worktreeBranch}`
                              : 'Worktree'
                            : '主工作区'}
                        </Badge>
                      </Group>
                    ))}
                  </Stack>
                  <Divider />
                  <Group justify="space-between" gap="xs">
                    <Button
                      size="compact-xs"
                      variant="subtle"
                      color="gray"
                      onClick={() => {
                        setOccupancyOpened(false)
                        openWorktrees(
                          session.id,
                          session.agent_id,
                          session.worktree_root_workspace || session.workspace || undefined,
                          session.connection_id || undefined,
                        )
                      }}
                    >
                      管理 Worktree
                    </Button>
                    <Button
                      size="compact-xs"
                      color="orange"
                      leftSection={<GitBranchIcon size={13} aria-hidden="true" />}
                      loading={creatingManagedWorktree}
                      onClick={() => void handleCreateManagedWorktree()}
                    >
                      创建隔离 Worktree
                    </Button>
                  </Group>
                </Stack>
              </Popover.Dropdown>
            </Popover>
          )}
        </div>

        {/* 右侧：代码变更数统计（点击在侧边栏展开 git diff 文件浏览器） */}
        <Tooltip label={isLinkedWorktree && session.workspace ? `点击在侧边栏查看 Worktree (${session.workspace}) 的修改文件与 Diff` : '点击在侧边栏查看所有修改的文件列表与 Diff'}>
          <UnstyledButton
            onClick={handleOpenDiffTree}
            aria-label="查看工作区 Git Diff"
            className="composer-git-changes"
            styles={{
              root: {
                '&:hover': {
                  background: 'var(--astr-card-hover, rgba(0, 0, 0, 0.05))',
                },
              },
            }}
          >
            {statusUnavailable ? (
              <span className="git-changed-files">工作区状态不可用</span>
            ) : statusLoading ? (
              <span className="git-changed-files">读取工作区…</span>
            ) : changedFiles > 0 ? (
              <>
                <span className="git-changed-files">
                  {changedFiles} 个文件变更
                </span>
                {(insertions > 0 || deletions > 0) && <>
                  <span
                    className="git-insertions"
                  >
                    +{insertions}
                  </span>
                  <span
                    className="git-deletions"
                  >
                    -{deletions}
                  </span>
                </>}
              </>
            ) : (
              <span className="git-changed-files">工作区无修改</span>
            )}
          </UnstyledButton>
        </Tooltip>
      </div>

      {/* 创建新分支 Modal 弹窗框 */}
      <Modal
        opened={createModalOpened}
        onClose={() => setCreateModalOpened(false)}
        title="创建并切换到新分支"
        size="sm"
        centered
      >
        <div style={{ display: 'flex', flexDirection: 'column', gap: '16px' }}>
          <TextInput
            label="新分支名称"
            placeholder="例如 feature/git-status-bar"
            value={newBranchName}
            onChange={(e) => setNewBranchName(e.currentTarget.value)}
            onKeyDown={(e) => {
              if (e.key === 'Enter') {
                e.preventDefault()
                void handleCreateBranch()
              }
            }}
            autoFocus
          />
          <Group justify="flex-end" gap="xs">
            <Button variant="default" size="xs" onClick={() => setCreateModalOpened(false)}>
              取消
            </Button>
            <Button
              size="xs"
              color="blue"
              loading={switching}
              disabled={!newBranchName.trim()}
              onClick={() => void handleCreateBranch()}
            >
              创建并切换
            </Button>
          </Group>
        </div>
      </Modal>
      {createWorktreeSessionOpened && (
        <WorktreeNewSessionLauncher
          session={session}
          onClose={() => setCreateWorktreeSessionOpened(false)}
        />
      )}
    </>
  )
}
