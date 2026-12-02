import { useCallback, useEffect, useMemo, useRef, useState } from 'react'
import {
  Alert,
  Badge,
  Button,
  Code,
  Group,
  Loader,
  Modal,
  Stack,
  Switch,
  Text,
  Tooltip,
} from '@mantine/core'
import { notifications } from '@mantine/notifications'
import {
  IconAlertTriangle,
  IconCheck,
  IconCopy,
  IconGitBranch,
  IconPencil,
  IconRefresh,
  IconShieldCheck,
  IconSparkles,
  IconX,
} from '@tabler/icons-react'
import { useQuery, useQueryClient } from '@tanstack/react-query'
import { api } from '../../api/client'
import { scopeKey } from '../../domain/semantics'
import { dispatchQuoteToComposer } from './composerEvents'
import type { GitWorktreeEntry, Session } from '../../domain/types'
import { useAstrorderStore } from '../../state/store'
import { normalizeWorktreePath, sameWorktreePath } from './useSessionActiveWorktree'
import {
  fetchMainSyncStatus,
  syncMainWorkspace,
  WorktreeGuardApiError,
  type MainSyncResponse,
  type MainSyncStatusResponse,
} from './worktreeGuardApi'

export interface SessionWorktreeBannerProps {
  session: Session
  activeWorktree: GitWorktreeEntry | null
  currentWorktree?: GitWorktreeEntry | null
  resolvedMainWorkspace?: string | null
  detectedWorktree: GitWorktreeEntry | null
  worktreeDetecting?: boolean
  bannerDismissed: boolean
  onSwitchToWorktree: (path: string) => void
  onResetToMain: () => void
  onDismissBanner: () => void
  onRefreshWorktrees?: () => void
}

function shortSha(sha?: string | null): string {
  const s = (sha || '').trim()
  return s.length > 7 ? s.slice(0, 7) : s
}

export function buildAiSyncPrompt(
  preview: MainSyncResponse,
  fallbackWorkspace: string,
  otherRunningTitles: readonly string[] = [],
): string {
  const ws = preview.main_workspace || fallbackWorkspace
  const branch = preview.branch || '当前分支'
  const remoteRef = preview.remote_ref || 'origin/master'
  const shaRange =
    preview.before_sha && preview.remote_sha && preview.before_sha !== preview.remote_sha
      ? `（${shortSha(preview.before_sha)} → ${shortSha(preview.remote_sha)}）`
      : ''
  const lines: string[] = [
    `请帮我把主工作区（${ws}，分支 ${branch}）同步到最新 ${remoteRef}${shaRange}，并妥善解决可能存在的代码冲突：`,
  ]
  const stats: string[] = []
  if (preview.behind_count > 0) stats.push(`落后 ${preview.behind_count} 个提交`)
  if (preview.ahead_count > 0) stats.push(`本地领先 ${preview.ahead_count} 个提交`)
  if (preview.dirty_count > 0) stats.push(`含 ${preview.dirty_count} 项未提交改动`)
  if (preview.conflict_files.length > 0) stats.push(`${preview.conflict_files.length} 个文件与远端重叠`)
  if (stats.length > 0) {
    lines.push(`- 当前状态：${stats.join('，')}`)
  }
  if (preview.conflict_files.length > 0) {
    const sample = preview.conflict_files.slice(0, 15).join('、')
    const more =
      preview.conflict_files.length > 15 ? ` 等共 ${preview.conflict_files.length} 个文件` : ''
    lines.push(`- 重点重叠文件：${sample}${more}`)
  }
  if (otherRunningTitles.length > 0) {
    lines.push(
      `- 并发提示：当前另有会话在主工作区运行（${otherRunningTitles.slice(0, 3).join('、')}），请格外注意保留其他会话未提交改动，切勿误删或覆盖。`,
    )
  }
  lines.push(
    '- 操作要求：',
    '  1. 先检查 git status 与远端新增提交（git log --oneline HEAD..' + remoteRef + '），理解远端变更与本地改动意图；',
    '  2. 严禁直接 git reset --hard、git checkout -- 或丢弃任何本地未提交改动；',
    '  3. 安全拉取并合并远端更新，逐一解决重叠文件冲突，同时保留本地有效改动与远端最新逻辑；',
    '  4. 完成后确认工作区无残留冲突标记并做必要验证，简要汇报合并与冲突处理结果。',
  )
  return lines.join('\n')
}

function formatError(err: unknown, fallback: string): string {
  if (err instanceof WorktreeGuardApiError) return err.detail
  if (err instanceof Error && err.message.trim()) return err.message
  return fallback
}

async function copyTextToClipboard(text: string): Promise<boolean> {
  if (!text) return false
  try {
    if (typeof navigator !== 'undefined' && navigator.clipboard?.writeText) {
      await navigator.clipboard.writeText(text)
      return true
    }
  } catch {
    // fallback below
  }
  try {
    if (typeof document !== 'undefined') {
      const textarea = document.createElement('textarea')
      textarea.value = text
      textarea.style.position = 'fixed'
      textarea.style.opacity = '0'
      document.body.appendChild(textarea)
      textarea.select()
      const ok = document.execCommand('copy')
      document.body.removeChild(textarea)
      return ok
    }
  } catch {
    return false
  }
  return false
}

export function SessionWorktreeBanner({
  session,
  activeWorktree,
  currentWorktree = null,
  resolvedMainWorkspace = null,
  detectedWorktree,
  worktreeDetecting = false,
  bannerDismissed,
  onSwitchToWorktree,
  onResetToMain,
  onDismissBanner,
  onRefreshWorktrees,
}: SessionWorktreeBannerProps) {
  const queryClient = useQueryClient()
  const mainWorkspace = useMemo(
    () => (session.worktree_root_workspace || resolvedMainWorkspace || session.workspace || '').trim(),
    [resolvedMainWorkspace, session.worktree_root_workspace, session.workspace],
  )
  const normalizedMain = useMemo(() => normalizeWorktreePath(mainWorkspace), [mainWorkspace])
  const allSessions = useAstrorderStore((s) => s.sessions)
  const otherRunningOnMain = useMemo(() => {
    if (!normalizedMain) return []
    return Object.values(allSessions).filter((other) => {
      if (other.id === session.id && other.agent_id === session.agent_id) return false
      if (other.status !== 'running' && other.status !== 'waiting_approval') return false
      return normalizeWorktreePath(other.workspace || '') === normalizedMain
    })
  }, [allSessions, normalizedMain, session.agent_id, session.id])

  const nativeLinkedWorktree = useMemo<GitWorktreeEntry | null>(() => {
    if (activeWorktree) return null
    if (!session.worktree_root_workspace || !session.workspace) return null
    if (sameWorktreePath(session.worktree_root_workspace, session.workspace)) return null
    return {
      path: session.workspace,
      head: '',
      branch: session.worktree_branch || '',
      detached: false,
      bare: false,
      is_main: false,
      is_current: true,
      is_clone: false,
      locked: false,
      prunable: false,
      status_loaded: false,
      dirty: false,
      changed_files: 0,
      ahead: 0,
      behind: 0,
    }
  }, [activeWorktree, session.workspace, session.worktree_branch, session.worktree_root_workspace])

  const displayedActive = activeWorktree || nativeLinkedWorktree || currentWorktree

  const syncStatusQuery = useQuery<MainSyncStatusResponse>({
    queryKey: ['astrorder', 'git-sync-status', normalizedMain, (session.connection_id || '').trim()],
    queryFn: ({ signal }) =>
      fetchMainSyncStatus(
        {
          workspace: mainWorkspace,
          session_id: session.id,
          connection_id: session.connection_id,
        },
        signal,
      ),
    enabled: Boolean(mainWorkspace),
    retry: false,
    staleTime: 60_000,
    refetchOnWindowFocus: false,
    refetchIntervalInBackground: false,
  })

  const syncStatus = syncStatusQuery.data || null
  const mainBehindCount = syncStatus?.behind_count || 0
  const [dismissedBehindSha, setDismissedBehindSha] = useState<string>('')
  const behindBannerDismissed = Boolean(
    syncStatus?.remote_sha && dismissedBehindSha && dismissedBehindSha === syncStatus.remote_sha,
  )

  const [copiedPath, setCopiedPath] = useState<string>('')
  const copyTimerRef = useRef<ReturnType<typeof setTimeout> | null>(null)
  useEffect(() => {
    return () => {
      if (copyTimerRef.current) clearTimeout(copyTimerRef.current)
    }
  }, [])

  const handleCopyPath = useCallback(async (path: string) => {
    const ok = await copyTextToClipboard(path)
    if (ok) {
      setCopiedPath(path)
      if (copyTimerRef.current) clearTimeout(copyTimerRef.current)
      copyTimerRef.current = setTimeout(() => setCopiedPath(''), 1800)
      notifications.show({
        color: 'teal',
        message: `已复制路径：${path}`,
      })
    } else {
      notifications.show({
        color: 'red',
        message: '复制路径失败，请手动选中复制',
      })
    }
  }, [])

  // Sync modal state
  const [syncModalOpen, setSyncModalOpen] = useState(false)
  const [previewLoading, setPreviewLoading] = useState(false)
  const [syncSubmitting, setSyncSubmitting] = useState(false)
  const [aiSubmitting, setAiSubmitting] = useState(false)
  const [preview, setPreview] = useState<MainSyncResponse | null>(null)
  const [previewError, setPreviewError] = useState<string | null>(null)
  const [preserveDirty, setPreserveDirty] = useState(true)
  const isReadOnly = session.control_state === 'readonly'
  const isCurrentSessionBusy = session.status === 'running' || session.status === 'waiting_approval'

  const loadSyncPreview = useCallback(async () => {
    if (!mainWorkspace) return
    setPreviewLoading(true)
    setPreviewError(null)
    try {
      const res = await syncMainWorkspace({
        workspace: mainWorkspace,
        session_id: session.id,
        connection_id: session.connection_id,
        dry_run: true,
        preserve_dirty: true,
      })
      setPreview(res)
      if (res.dirty_count > 0 && res.conflict_files.length === 0) {
        setPreserveDirty(true)
      }
    } catch (err) {
      setPreview(null)
      setPreviewError(formatError(err, '检查主工作区同步状态失败'))
    } finally {
      setPreviewLoading(false)
    }
  }, [mainWorkspace, session.connection_id, session.id])

  const openSyncModal = useCallback(() => {
    setSyncModalOpen(true)
    void loadSyncPreview()
  }, [loadSyncPreview])

  const handleConfirmSync = useCallback(async () => {
    if (!mainWorkspace || syncSubmitting) return
    setSyncSubmitting(true)
    setPreviewError(null)
    try {
      const res = await syncMainWorkspace({
        workspace: mainWorkspace,
        session_id: session.id,
        connection_id: session.connection_id,
        dry_run: false,
        preserve_dirty: preserveDirty,
      })
      if (res.synced) {
        setSyncModalOpen(false)
        setPreview(res)
        const shaSummary =
          res.before_sha && res.after_sha
            ? `（${shortSha(res.before_sha)} → ${shortSha(res.after_sha)}）`
            : ''
        const stashNote = res.stashed && res.stash_restored ? '，并已恢复本地未提交改动' : ''
        notifications.show({
          color: 'teal',
          title: '主工作区同步完成',
          message: `已快进 ${res.commit_count} 个提交${shaSummary}${stashNote}`,
        })
        void queryClient.invalidateQueries({ queryKey: ['astrorder', 'git-sync-status'] })
        void queryClient.invalidateQueries({ queryKey: ['astrorder', 'git-status'] })
        void queryClient.invalidateQueries({ queryKey: ['astrorder', 'git-worktrees'] })
        onRefreshWorktrees?.()
      } else {
        setPreview(res)
        notifications.show({
          color: res.status === 'up_to_date' ? 'blue' : 'orange',
          message: res.message || '主工作区未能执行快进同步',
        })
      }
    } catch (err) {
      const msg = formatError(err, '同步主工作区失败')
      setPreviewError(msg)
      notifications.show({
        color: 'red',
        message: msg,
      })
    } finally {
      setSyncSubmitting(false)
    }
  }, [mainWorkspace, onRefreshWorktrees, preserveDirty, queryClient, session.connection_id, session.id, syncSubmitting])

  const canConfirmSync = Boolean(
    preview &&
      !previewLoading &&
      !syncSubmitting &&
      !aiSubmitting &&
      preview.status !== 'up_to_date' &&
      preview.status !== 'conflicted' &&
      preview.can_fast_forward &&
      preview.conflict_files.length === 0 &&
      preview.ahead_count === 0 &&
      (!preview.requires_stash || preserveDirty),
  )

  const canDelegateToAi = Boolean(
    preview &&
      !previewLoading &&
      !syncSubmitting &&
      !aiSubmitting &&
      !isReadOnly &&
      preview.status !== 'up_to_date',
  )

  const needsAiMerge = Boolean(
    preview &&
      preview.status !== 'up_to_date' &&
      (preview.status === 'conflicted' ||
        preview.status === 'blocked' ||
        preview.conflict_files.length > 0 ||
        preview.ahead_count > 0 ||
        !preview.can_fast_forward),
  )

  const handleFillAiSync = useCallback(() => {
    if (!preview) return
    const prompt = buildAiSyncPrompt(
      preview,
      mainWorkspace,
      otherRunningOnMain.map((s) => s.title || s.id),
    )
    dispatchQuoteToComposer({
      agentId: session.agent_id,
      sessionId: session.id,
      text: prompt,
    })
    setSyncModalOpen(false)
  }, [mainWorkspace, otherRunningOnMain, preview, session.agent_id, session.id])

  const handleSendAiSync = useCallback(async () => {
    if (!preview || aiSubmitting || isReadOnly) return
    setAiSubmitting(true)
    setPreviewError(null)
    try {
      const prompt = buildAiSyncPrompt(
        preview,
        mainWorkspace,
        otherRunningOnMain.map((s) => s.title || s.id),
      )
      const command = await api.createCommand({
        id: crypto.randomUUID(),
        agent_id: session.agent_id,
        session_id: session.id,
        action: 'send',
        text: prompt,
        attachment_ids: [],
        target_id: null,
      })
      useAstrorderStore.getState().mergeCommands([command])
      if (['failed', 'cancelled'].includes(command.state)) {
        throw new Error(command.error || '发送同步指令给 AI 失败，请重试。')
      }
      window.dispatchEvent(
        new CustomEvent('astrorder:session-submitted', {
          detail: scopeKey(session.agent_id, session.id),
        }),
      )
      setSyncModalOpen(false)
      notifications.show({
        color: 'teal',
        title: isCurrentSessionBusy ? '已排队交给 AI' : '已交给 AI 更新并解冲突',
        message: isCurrentSessionBusy
          ? '指令已加入当前会话队列，将在本轮结束后执行主工作区同步与冲突解决。'
          : 'AI 正在检查远端变更、保留本地改动并解决冲突。',
      })
    } catch (err) {
      const msg = formatError(err, '交给 AI 同步失败')
      setPreviewError(msg)
      notifications.show({ color: 'red', message: msg })
    } finally {
      setAiSubmitting(false)
    }
  }, [
    aiSubmitting,
    isCurrentSessionBusy,
    isReadOnly,
    mainWorkspace,
    otherRunningOnMain,
    preview,
    session.agent_id,
    session.id,
  ])

  const renderCopyButton = (path: string) => {
    const isCopied = copiedPath === path
    return (
      <Tooltip label={isCopied ? '已复制路径' : '复制路径'}>
        <button
          type="button"
          className="chat-worktree-banner-dismiss"
          aria-label="复制路径"
          onClick={() => void handleCopyPath(path)}
        >
          {isCopied ? <IconCheck size={13} aria-hidden="true" /> : <IconCopy size={13} aria-hidden="true" />}
        </button>
      </Tooltip>
    )
  }

  // Prioritize workspace / worktree identification before falling back to main-branch lag alerts.
  const showActiveBanner = Boolean(displayedActive)
  const showDetectedBanner = Boolean(!displayedActive && detectedWorktree && !bannerDismissed)
  const showBehindOnlyBanner = Boolean(
    !showActiveBanner &&
      !detectedWorktree &&
      !worktreeDetecting &&
      syncStatus &&
      syncStatus.has_remote &&
      mainBehindCount > 0 &&
      !behindBannerDismissed,
  )

  if (!showActiveBanner && !showDetectedBanner && !showBehindOnlyBanner && !syncModalOpen) {
    return null
  }

  return (
    <>
      {showActiveBanner && displayedActive && (
        <div className="chat-worktree-banner is-active" role="status">
          <div className="chat-worktree-banner-info">
            <IconGitBranch size={14} className="chat-worktree-banner-icon" aria-hidden="true" />
            <Badge
              size="xs"
              variant="light"
              color={displayedActive.is_clone ? 'violet' : 'cyan'}
              style={{ flexShrink: 0, textTransform: 'none' }}
            >
              {displayedActive.is_clone ? '隔离副本' : 'Worktree'}
            </Badge>
            <span className="chat-worktree-banner-text" title={displayedActive.path}>
              <code>{displayedActive.path}</code>
              {displayedActive.branch && (
                <span className="chat-worktree-banner-branch">({displayedActive.branch})</span>
              )}
            </span>
            {renderCopyButton(displayedActive.path)}
            {mainBehindCount > 0 && (
              <Badge
                size="xs"
                variant="light"
                color="yellow"
                style={{ flexShrink: 0, textTransform: 'none' }}
              >
                主工作区落后 {mainBehindCount} 提交
              </Badge>
            )}
          </div>
          <div className="chat-worktree-banner-actions">
            {mainWorkspace && (
              <button
                type="button"
                className={`chat-worktree-banner-btn${mainBehindCount > 0 ? ' is-primary' : ''}`}
                onClick={openSyncModal}
              >
                <IconRefresh size={12} aria-hidden="true" />
                同步主工作区
              </button>
            )}
            {activeWorktree &&
              detectedWorktree &&
              !sameWorktreePath(detectedWorktree.path, activeWorktree.path) && (
                <button
                  type="button"
                  className="chat-worktree-banner-btn is-primary"
                  onClick={() => onSwitchToWorktree(detectedWorktree.path)}
                >
                  切至最新{detectedWorktree.is_clone ? '隔离副本' : ' Worktree'}
                </button>
              )}
            {activeWorktree && (
              <button
                type="button"
                className="chat-worktree-banner-btn"
                onClick={onResetToMain}
              >
                切回主工作区
              </button>
            )}
          </div>
        </div>
      )}

      {showDetectedBanner && detectedWorktree && (
        <div className="chat-worktree-banner" role="status">
          <div className="chat-worktree-banner-info">
            <IconGitBranch size={14} className="chat-worktree-banner-icon" aria-hidden="true" />
            <Badge
              size="xs"
              variant="light"
              color={detectedWorktree.is_clone ? 'violet' : 'indigo'}
              style={{ flexShrink: 0, textTransform: 'none' }}
            >
              {detectedWorktree.is_clone ? '隔离副本' : 'Worktree'}
            </Badge>
            <span className="chat-worktree-banner-text" title={detectedWorktree.path}>
              检测到 Agent 正在 <code>{detectedWorktree.path}</code>
              {detectedWorktree.branch && (
                <span className="chat-worktree-banner-branch">({detectedWorktree.branch})</span>
              )}{' '}
              中工作
            </span>
            {renderCopyButton(detectedWorktree.path)}
            {mainBehindCount > 0 && (
              <Badge
                size="xs"
                variant="light"
                color="yellow"
                style={{ flexShrink: 0, textTransform: 'none' }}
              >
                主工作区落后 {mainBehindCount} 提交
              </Badge>
            )}
          </div>
          <div className="chat-worktree-banner-actions">
            {mainBehindCount > 0 && mainWorkspace && (
              <button
                type="button"
                className="chat-worktree-banner-btn"
                onClick={openSyncModal}
              >
                <IconRefresh size={12} aria-hidden="true" />
                同步主工作区
              </button>
            )}
            <button
              type="button"
              className="chat-worktree-banner-btn is-primary"
              onClick={() => onSwitchToWorktree(detectedWorktree.path)}
            >
              切换至此{detectedWorktree.is_clone ? '隔离副本' : ' Worktree '}视图
            </button>
            <button
              type="button"
              className="chat-worktree-banner-dismiss"
              aria-label="暂时忽略 Worktree 切换提示"
              title="暂时忽略"
              onClick={onDismissBanner}
            >
              <IconX size={13} aria-hidden="true" />
            </button>
          </div>
        </div>
      )}

      {showBehindOnlyBanner && syncStatus && (() => {
        const conflictCount = syncStatus.conflict_files?.length || 0
        const hasConflicts = conflictCount > 0
        const isDiverged = syncStatus.ahead_count > 0
        const safeWithDirty = !hasConflicts && !isDiverged && syncStatus.dirty_count > 0 && syncStatus.can_fast_forward
        const actionLabel = hasConflicts || isDiverged
          ? '让 AI 更新解冲突'
          : '预检并同步'
        const actionTooltip = hasConflicts || isDiverged
          ? '可一键交给 AI 安全拉取远端更新并逐一解决重叠文件冲突，不会直接覆盖本地改动'
          : '点击先执行只读预检，不会直接改动代码；无冲突可一键快进，也可交给 AI 处理'
        return (
          <div className="chat-worktree-banner" role="status">
            <div className="chat-worktree-banner-info">
              <IconRefresh size={14} className="chat-worktree-banner-icon" aria-hidden="true" />
              <Badge size="xs" variant="light" color="yellow" style={{ flexShrink: 0, textTransform: 'none' }}>
                主工作区落后
              </Badge>
              {hasConflicts && (
                <Badge size="xs" variant="light" color="red" style={{ flexShrink: 0, textTransform: 'none' }}>
                  存在 {conflictCount} 个冲突文件
                </Badge>
              )}
              <span className="chat-worktree-banner-text" title={syncStatus.main_workspace || mainWorkspace}>
                主工作区（{syncStatus.branch || '当前分支'}）落后 <code>{syncStatus.remote_ref}</code>{' '}
                <strong>{mainBehindCount}</strong> 个提交
                {isDiverged
                  ? ` · 本地领先 ${syncStatus.ahead_count} 提交（已分叉）`
                  : syncStatus.dirty_count > 0
                    ? hasConflicts
                      ? ` · 含 ${syncStatus.dirty_count} 项未提交改动（${conflictCount} 个与远端重叠）`
                      : safeWithDirty
                        ? ` · 含 ${syncStatus.dirty_count} 项未提交改动（与远端无文件冲突）`
                        : ` · 含 ${syncStatus.dirty_count} 项未提交改动`
                    : ''}
              </span>
            </div>
            <div className="chat-worktree-banner-actions">
              <Tooltip label={actionTooltip} multiline maw={280}>
                <button
                  type="button"
                  className="chat-worktree-banner-btn is-primary"
                  onClick={openSyncModal}
                >
                  {(hasConflicts || isDiverged) && <IconSparkles size={12} aria-hidden="true" />}
                  {actionLabel}
                </button>
              </Tooltip>
              <button
                type="button"
                className="chat-worktree-banner-dismiss"
                aria-label="暂时忽略主工作区落后提示"
                title="暂时忽略"
                onClick={() => setDismissedBehindSha(syncStatus.remote_sha || 'dismissed')}
              >
                <IconX size={13} aria-hidden="true" />
              </button>
            </div>
          </div>
        )
      })()}

      <Modal
        opened={syncModalOpen}
        onClose={() => {
          if (!syncSubmitting && !aiSubmitting) setSyncModalOpen(false)
        }}
        title="同步主工作区"
        size="md"
        centered
      >
        <Stack gap="sm">
          <Group justify="space-between" align="center" wrap="nowrap">
            <Text size="xs" c="dimmed" truncate title={preview?.main_workspace || mainWorkspace}>
              主工作区：<Code>{preview?.main_workspace || mainWorkspace}</Code>
            </Text>
            <Button
              size="compact-xs"
              variant="subtle"
              leftSection={<IconRefresh size={13} />}
              loading={previewLoading}
              disabled={syncSubmitting || aiSubmitting}
              onClick={() => void loadSyncPreview()}
            >
              重新检查
            </Button>
          </Group>

          {previewLoading && (
            <Group gap="xs" py="sm">
              <Loader size="xs" />
              <Text size="xs" c="dimmed">
                正在执行 git fetch 并检查主工作区快进安全性…
              </Text>
            </Group>
          )}

          {previewError && (
            <Alert color="red" icon={<IconAlertTriangle size={16} />} title="检查失败">
              <Text size="xs">{previewError}</Text>
            </Alert>
          )}

          {!previewLoading && preview && (
            <>
              <Group gap="xs" wrap="wrap">
                {preview.branch && (
                  <Badge size="sm" variant="light" color="indigo" style={{ textTransform: 'none' }}>
                    {preview.branch} ← {preview.remote_ref}
                  </Badge>
                )}
                {preview.behind_count > 0 && (
                  <Badge size="sm" variant="light" color="blue" style={{ textTransform: 'none' }}>
                    落后 {preview.behind_count} 提交
                  </Badge>
                )}
                {preview.ahead_count > 0 && (
                  <Badge size="sm" variant="light" color="orange" style={{ textTransform: 'none' }}>
                    领先 {preview.ahead_count} 提交
                  </Badge>
                )}
                {preview.before_sha && preview.remote_sha && preview.before_sha !== preview.remote_sha && (
                  <Text size="xs" c="dimmed" ff="monospace">
                    {shortSha(preview.before_sha)} → {shortSha(preview.remote_sha)}
                  </Text>
                )}
              </Group>

              {preview.status === 'up_to_date' && (
                <Alert color="teal" title="已是最新">
                  <Text size="xs">{preview.message}</Text>
                </Alert>
              )}

              {preview.status === 'conflicted' && (
                <Alert
                  color="indigo"
                  icon={<IconSparkles size={16} />}
                  title={`检测到 ${preview.conflict_files.length} 个未提交文件与远端重叠`}
                  styles={{ body: { minWidth: 0 }, message: { minWidth: 0 } }}
                >
                  <Stack gap={6}>
                    <Text size="xs">
                      已自动跳过直接快进以保护本地改动。点击下方按钮直接交给 AI 拉取远端提交、保留本地修改并逐一解决冲突。
                    </Text>
                    {(preview.conflict_files.length > 0 || preview.incoming_files.length > 0) && (
                      <details style={{ fontSize: 12 }}>
                        <summary
                          style={{
                            cursor: 'pointer',
                            color: 'var(--mantine-color-dimmed)',
                            userSelect: 'none',
                          }}
                        >
                          按需展开涉及文件（重叠 {preview.conflict_files.length}
                          {preview.incoming_files.length > 0 ? ` · 远端变更 ${preview.incoming_files.length}` : ''}）
                        </summary>
                        <div
                          style={{
                            marginTop: 6,
                            maxHeight: 140,
                            overflowY: 'auto',
                            padding: '6px 8px',
                            borderRadius: 6,
                            border: '1px solid var(--astr-border, rgba(0,0,0,0.1))',
                            background: 'var(--astr-surface, rgba(255,255,255,0.65))',
                          }}
                        >
                          <Stack gap={2}>
                            {preview.conflict_files.slice(0, 20).map((f) => (
                              <Text
                                key={f}
                                size="xs"
                                ff="monospace"
                                style={{ overflowWrap: 'anywhere', wordBreak: 'break-all' }}
                              >
                                {f}
                              </Text>
                            ))}
                            {preview.conflict_files.length > 20 && (
                              <Text size="xs" c="dimmed">
                                … 另有 {preview.conflict_files.length - 20} 个重叠文件
                              </Text>
                            )}
                          </Stack>
                        </div>
                      </details>
                    )}
                  </Stack>
                </Alert>
              )}

              {preview.status === 'blocked' && (
                <Alert
                  color="orange"
                  icon={<IconAlertTriangle size={16} />}
                  title="无法直接快进（可交给 AI 合并）"
                  styles={{ body: { minWidth: 0 }, message: { minWidth: 0 } }}
                >
                  <Stack gap={6}>
                    <Text size="xs">{preview.message}</Text>
                    {preview.incoming_files.length > 0 && (
                      <details style={{ fontSize: 12 }}>
                        <summary
                          style={{
                            cursor: 'pointer',
                            color: 'var(--mantine-color-dimmed)',
                            userSelect: 'none',
                          }}
                        >
                          按需展开远端变更文件（{preview.incoming_files.length}）
                        </summary>
                        <div
                          style={{
                            marginTop: 6,
                            maxHeight: 140,
                            overflowY: 'auto',
                            padding: '6px 8px',
                            borderRadius: 6,
                            border: '1px solid var(--astr-border, rgba(0,0,0,0.1))',
                            background: 'var(--astr-surface, rgba(255,255,255,0.65))',
                          }}
                        >
                          <Stack gap={2}>
                            {preview.incoming_files.slice(0, 20).map((file) => (
                              <Text
                                key={file}
                                size="xs"
                                ff="monospace"
                                style={{ overflowWrap: 'anywhere', wordBreak: 'break-all' }}
                              >
                                {file}
                              </Text>
                            ))}
                            {preview.incoming_files.length > 20 && (
                              <Text size="xs" c="dimmed">
                                … 另有 {preview.incoming_files.length - 20} 个文件
                              </Text>
                            )}
                          </Stack>
                        </div>
                      </details>
                    )}
                  </Stack>
                </Alert>
              )}

              {preview.status === 'dry_run' && preview.can_fast_forward && (
                <Alert
                  color={preview.requires_stash ? 'yellow' : 'teal'}
                  title={preview.requires_stash ? '存在未提交改动（与远程更新无文件冲突）' : '预检通过，可安全快进'}
                >
                  <Stack gap="xs">
                    <Text size="xs">{preview.message}</Text>
                    {preview.requires_stash && (
                      <>
                        <Switch
                          size="xs"
                          checked={preserveDirty}
                          onChange={(e) => setPreserveDirty(e.currentTarget.checked)}
                          label="保留未提交改动（临时 Stash → 快进 → 自动恢复，失败自动回滚）"
                        />
                        {preview.dirty_files.length > 0 && (
                          <Text size="xs" c="dimmed" style={{ overflowWrap: 'anywhere' }}>
                            未提交文件：{preview.dirty_files.slice(0, 6).join(', ')}
                            {preview.dirty_files.length > 6 ? ` 等 ${preview.dirty_files.length} 个` : ''}
                          </Text>
                        )}
                      </>
                    )}
                  </Stack>
                </Alert>
              )}

              {(preview.requires_stash || needsAiMerge) && otherRunningOnMain.length > 0 && (
                <Alert
                  color="orange"
                  icon={<IconAlertTriangle size={16} />}
                  title={`另有 ${otherRunningOnMain.length} 个会话正在此主工作区运行`}
                >
                  <Text size="xs">
                    正在运行：{otherRunningOnMain.slice(0, 3).map((s) => s.title || s.id).join('、')}
                    {otherRunningOnMain.length > 3 ? ` 等 ${otherRunningOnMain.length} 个会话` : ''}
                    。建议等并发会话空闲后再同步，或在交给 AI 同步时注意保留其他会话未提交改动。
                  </Text>
                </Alert>
              )}

              {!needsAiMerge && preview.incoming_files.length > 0 && preview.status !== 'up_to_date' && (
                <Stack gap={4}>
                  <Text size="xs" fw={600} c="dimmed">
                    远端变更文件（{preview.incoming_files.length}）：
                  </Text>
                  <div
                    style={{
                      maxHeight: 112,
                      overflowY: 'auto',
                      padding: '6px 8px',
                      borderRadius: 6,
                      border: '1px solid var(--astr-border, rgba(0,0,0,0.1))',
                      background: 'var(--astr-surface-muted, rgba(0,0,0,0.03))',
                    }}
                  >
                    {preview.incoming_files.slice(0, 12).map((file) => (
                      <Text
                        key={file}
                        size="xs"
                        ff="monospace"
                        style={{ overflowWrap: 'anywhere', wordBreak: 'break-all' }}
                      >
                        {file}
                      </Text>
                    ))}
                    {preview.incoming_files.length > 12 && (
                      <Text size="xs" c="dimmed">
                        … 另有 {preview.incoming_files.length - 12} 个文件
                      </Text>
                    )}
                  </div>
                </Stack>
              )}

              <Group gap={6} wrap="nowrap" align="flex-start">
                <IconShieldCheck size={14} style={{ flexShrink: 0, marginTop: 2, opacity: 0.7 }} aria-hidden="true" />
                <Text size="xs" c="dimmed">
                  {isReadOnly && needsAiMerge
                    ? '当前会话为只读模式，无法发送指令给 AI；请切换到可写会话后再交给 AI 合并解决。'
                    : '预检仅只读，绝不直接覆盖本地代码；无冲突时支持 `--ff-only` 安全快进（失败自动回滚），有冲突或分叉时可直接交给 AI 合并解决。'}
                </Text>
              </Group>
            </>
          )}

          <Group justify="flex-end" gap="xs" mt="xs" wrap="wrap">
            <Button
              variant="default"
              size="xs"
              disabled={syncSubmitting || aiSubmitting}
              onClick={() => setSyncModalOpen(false)}
            >
              {preview?.status === 'up_to_date' ? '关闭' : '取消'}
            </Button>
            {needsAiMerge ? (
              <>
                <Button
                  size="xs"
                  variant="default"
                  leftSection={<IconPencil size={13} />}
                  disabled={!canDelegateToAi}
                  onClick={handleFillAiSync}
                >
                  填入输入框
                </Button>
                <Button
                  size="xs"
                  color="indigo"
                  leftSection={<IconSparkles size={14} />}
                  loading={aiSubmitting}
                  disabled={!canDelegateToAi}
                  onClick={() => void handleSendAiSync()}
                >
                  {isCurrentSessionBusy ? '排队让 AI 解冲突' : '让 AI 更新并解冲突'}
                </Button>
              </>
            ) : (
              <>
                {canDelegateToAi && (
                  <Button
                    size="xs"
                    variant="light"
                    color="indigo"
                    leftSection={<IconSparkles size={13} />}
                    loading={aiSubmitting}
                    disabled={syncSubmitting}
                    onClick={() => void handleSendAiSync()}
                  >
                    交给 AI 同步
                  </Button>
                )}
                <Button
                  size="xs"
                  color="indigo"
                  loading={syncSubmitting}
                  disabled={!canConfirmSync}
                  onClick={() => void handleConfirmSync()}
                >
                  确认同步
                </Button>
              </>
            )}
          </Group>
        </Stack>
      </Modal>
    </>
  )
}
