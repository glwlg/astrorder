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
  IconRefresh,
  IconX,
} from '@tabler/icons-react'
import { useQuery, useQueryClient } from '@tanstack/react-query'
import type { GitWorktreeEntry, Session } from '../../domain/types'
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
  detectedWorktree: GitWorktreeEntry | null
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
  detectedWorktree,
  bannerDismissed,
  onSwitchToWorktree,
  onResetToMain,
  onDismissBanner,
  onRefreshWorktrees,
}: SessionWorktreeBannerProps) {
  const queryClient = useQueryClient()
  const mainWorkspace = useMemo(
    () => (session.worktree_root_workspace || session.workspace || '').trim(),
    [session.worktree_root_workspace, session.workspace],
  )
  const normalizedMain = useMemo(() => normalizeWorktreePath(mainWorkspace), [mainWorkspace])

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

  const displayedActive = activeWorktree || nativeLinkedWorktree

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
  const [preview, setPreview] = useState<MainSyncResponse | null>(null)
  const [previewError, setPreviewError] = useState<string | null>(null)
  const [preserveDirty, setPreserveDirty] = useState(true)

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
      preview.status !== 'up_to_date' &&
      preview.status !== 'conflicted' &&
      preview.can_fast_forward &&
      preview.conflict_files.length === 0 &&
      preview.ahead_count === 0 &&
      (!preview.requires_stash || preserveDirty),
  )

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

  const showActiveBanner = Boolean(displayedActive)
  const showDetectedBanner = Boolean(!displayedActive && detectedWorktree && !bannerDismissed)
  const showBehindOnlyBanner = Boolean(
    !showActiveBanner &&
      !showDetectedBanner &&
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

      {showBehindOnlyBanner && syncStatus && (
        <div className="chat-worktree-banner" role="status">
          <div className="chat-worktree-banner-info">
            <IconRefresh size={14} className="chat-worktree-banner-icon" aria-hidden="true" />
            <Badge size="xs" variant="light" color="yellow" style={{ flexShrink: 0, textTransform: 'none' }}>
              主工作区落后
            </Badge>
            <span className="chat-worktree-banner-text" title={syncStatus.main_workspace || mainWorkspace}>
              主工作区（{syncStatus.branch || '当前分支'}）落后 <code>{syncStatus.remote_ref}</code>{' '}
              <strong>{mainBehindCount}</strong> 个提交
              {syncStatus.dirty_count > 0 ? ` · 含 ${syncStatus.dirty_count} 项未提交改动` : ''}
            </span>
          </div>
          <div className="chat-worktree-banner-actions">
            <button
              type="button"
              className="chat-worktree-banner-btn is-primary"
              onClick={openSyncModal}
            >
              同步主工作区
            </button>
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
      )}

      <Modal
        opened={syncModalOpen}
        onClose={() => {
          if (!syncSubmitting) setSyncModalOpen(false)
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
              disabled={syncSubmitting}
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
                <Alert color="red" icon={<IconAlertTriangle size={16} />} title="检测到未提交文件冲突">
                  <Stack gap={6}>
                    <Text size="xs">{preview.message}</Text>
                    {preview.conflict_files.length > 0 && (
                      <Stack gap={2}>
                        <Text size="xs" fw={600}>
                          冲突文件（{preview.conflict_files.length}）：
                        </Text>
                        {preview.conflict_files.slice(0, 10).map((f) => (
                          <Code key={f} style={{ fontSize: 11 }}>
                            {f}
                          </Code>
                        ))}
                        {preview.conflict_files.length > 10 && (
                          <Text size="xs" c="dimmed">
                            以及其他 {preview.conflict_files.length - 10} 个文件
                          </Text>
                        )}
                      </Stack>
                    )}
                  </Stack>
                </Alert>
              )}

              {preview.status === 'blocked' && (
                <Alert color="orange" icon={<IconAlertTriangle size={16} />} title="无法直接快进">
                  <Text size="xs">{preview.message}</Text>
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
                          <Text size="xs" c="dimmed">
                            未提交文件：{preview.dirty_files.slice(0, 6).join(', ')}
                            {preview.dirty_files.length > 6 ? ` 等 ${preview.dirty_files.length} 个` : ''}
                          </Text>
                        )}
                      </>
                    )}
                  </Stack>
                </Alert>
              )}

              {preview.incoming_files.length > 0 && preview.status !== 'up_to_date' && (
                <Stack gap={4}>
                  <Text size="xs" fw={600} c="dimmed">
                    即将拉入的变更文件（{preview.incoming_files.length}）：
                  </Text>
                  <div
                    style={{
                      maxHeight: 120,
                      overflowY: 'auto',
                      padding: '6px 8px',
                      borderRadius: 6,
                      border: '1px solid var(--astr-border, rgba(0,0,0,0.1))',
                      background: 'var(--astr-surface-muted, rgba(0,0,0,0.03))',
                    }}
                  >
                    {preview.incoming_files.slice(0, 12).map((file) => (
                      <Text key={file} size="xs" ff="monospace">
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
            </>
          )}

          <Group justify="flex-end" gap="xs" mt="xs">
            <Button
              variant="default"
              size="xs"
              disabled={syncSubmitting}
              onClick={() => setSyncModalOpen(false)}
            >
              取消
            </Button>
            <Button
              size="xs"
              color="indigo"
              loading={syncSubmitting}
              disabled={!canConfirmSync}
              onClick={() => void handleConfirmSync()}
            >
              确认同步
            </Button>
          </Group>
        </Stack>
      </Modal>
    </>
  )
}
