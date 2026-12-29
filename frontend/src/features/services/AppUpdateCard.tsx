import { useCallback, useEffect, useMemo, useRef, useState } from 'react'
import {
  Alert,
  Badge,
  Button,
  Card,
  Group,
  Progress,
  Stack,
  Switch,
  Text,
  TextInput,
} from '@mantine/core'
import { notifications } from '@mantine/notifications'
import {
  IconCheck,
  IconChevronDown,
  IconChevronUp,
  IconCloudDownload,
  IconExternalLink,
  IconGitCompare,
  IconRefresh,
  IconSettings,
  IconShieldCheck,
} from '@tabler/icons-react'
import ReactMarkdown from 'react-markdown'
import remarkGfm from 'remark-gfm'
import {
  api,
  type AppUpdateConfig,
  type AppUpdateStatusResponse,
} from '../../api/client'
import { getDesktopPid, platformDisplayName } from '../../desktop/platform'
import { refreshAndReloadAfterAppUpdate } from '../../desktop/pwaUpdate'
import { hasActiveRecording } from '../../domain/recordingGuard'

function formatBytes(bytes: number): string {
  if (!Number.isFinite(bytes) || bytes <= 0) return '0 B'
  const units = ['B', 'KB', 'MB', 'GB']
  let value = bytes
  let idx = 0
  while (value >= 1024 && idx < units.length - 1) {
    value /= 1024
    idx += 1
  }
  return `${value.toFixed(idx === 0 ? 0 : 1)} ${units[idx]}`
}

function formatPublishedDate(raw?: string): string {
  const clean = (raw || '').trim()
  if (!clean) return ''
  const parsed = new Date(clean)
  if (Number.isNaN(parsed.getTime())) return ''
  return parsed.toLocaleDateString()
}

function isSafeHttpUrl(url?: string): url is string {
  if (!url) return false
  try {
    const parsed = new URL(url)
    return parsed.protocol === 'https:' || parsed.protocol === 'http:'
  } catch {
    return false
  }
}

function openExternalUrl(url: string) {
  if (!isSafeHttpUrl(url)) return
  const bridge = (window as unknown as { astrorderDesktop?: { openExternal?: (u: string) => Promise<void> | void } }).astrorderDesktop
  if (bridge?.openExternal) {
    void Promise.resolve(bridge.openExternal(url)).catch(() => {
      window.open(url, '_blank', 'noopener,noreferrer')
    })
    return
  }
  window.open(url, '_blank', 'noopener,noreferrer')
}

export interface ParsedReleaseNotes {
  markdown: string
  compareUrl: string | null
  compareLabel: string | null
}

const FULL_CHANGELOG_LINE_RE = /^\s*(?:\*\*Full Changelog\*\*|Full Changelog)\s*:\s*(https?:\/\/\S+)\s*$/i
const COMPARE_RANGE_RE = /\/compare\/([^/\s?]+)\.\.\.([^/\s?#]+)/i

export function parseReleaseNotes(raw?: string | null): ParsedReleaseNotes {
  const text = (raw || '').replace(/\r\n/g, '\n').trim()
  if (!text) {
    return { markdown: '', compareUrl: null, compareLabel: null }
  }
  let compareUrl: string | null = null
  const keptLines: string[] = []
  for (const line of text.split('\n')) {
    const match = FULL_CHANGELOG_LINE_RE.exec(line)
    if (match && isSafeHttpUrl(match[1])) {
      compareUrl = match[1]
      continue
    }
    keptLines.push(line)
  }
  let compareLabel: string | null = null
  if (compareUrl) {
    const rangeMatch = COMPARE_RANGE_RE.exec(compareUrl)
    if (rangeMatch) {
      compareLabel = `${rangeMatch[1]} → ${rangeMatch[2]}`
    }
  }
  return {
    markdown: keptLines.join('\n').trim(),
    compareUrl,
    compareLabel,
  }
}

function normalizeVersionTag(raw?: string | null): string {
  return (raw || '').trim().replace(/^v/i, '')
}

function ReleaseNotesBox({ notes, publishedAt }: { notes?: string; publishedAt?: string }) {
  const parsed = useMemo(() => parseReleaseNotes(notes), [notes])
  const publishedLabel = useMemo(() => formatPublishedDate(publishedAt), [publishedAt])

  if (!parsed.markdown && !parsed.compareUrl) return null

  return (
    <div className="st-release-notes" data-testid="release-notes-box">
      <div className="st-release-notes-header">
        <span className="st-release-notes-title">更新日志</span>
        {publishedLabel && <span className="st-release-notes-date">{publishedLabel}</span>}
      </div>

      {parsed.markdown ? (
        <div className="st-release-notes-md">
          <ReactMarkdown
            remarkPlugins={[[remarkGfm, { singleTilde: false }]]}
            components={{
              a: ({ href, children }) =>
                isSafeHttpUrl(href) ? (
                  <a
                    href={href}
                    rel="noopener noreferrer"
                    onClick={(event) => {
                      event.preventDefault()
                      openExternalUrl(href)
                    }}
                  >
                    {children}
                  </a>
                ) : (
                  <span>{children}</span>
                ),
            }}
          >
            {parsed.markdown}
          </ReactMarkdown>
        </div>
      ) : (
        <div className="st-release-notes-empty">
          本版本未附加详细文字说明，可通过下方对比链接查看完整代码变更。
        </div>
      )}

      {parsed.compareUrl && (
        <div className="st-release-notes-footer">
          <button
            type="button"
            className="st-release-notes-compare"
            onClick={() => openExternalUrl(parsed.compareUrl!)}
          >
            <IconGitCompare size={13} aria-hidden="true" />
            <span>{parsed.compareLabel ? `提交对比 ${parsed.compareLabel}` : '查看完整提交对比'}</span>
            <IconExternalLink size={12} aria-hidden="true" />
          </button>
        </div>
      )}
    </div>
  )
}

type ReloadPhase = 'idle' | 'waiting' | 'reloading' | 'deferred' | 'timeout'

export interface AppUpdateCardProps {
  onStatusChange?: (status: AppUpdateStatusResponse | null) => void
  /** Optional override for post-apply /health polling interval (ms, mainly for tests). */
  healthPollIntervalMs?: number
  /** Optional override for initial grace period before first /health poll (ms, mainly for tests). */
  healthPollInitialDelayMs?: number
  /** Optional override for max wait duration before offering manual refresh (ms, mainly for tests). */
  maxWaitForRestartMs?: number
  /** Optional override for reload action after server finishes restarting (mainly for tests). */
  onTriggerReload?: () => Promise<void> | void
}

export function AppUpdateCard({
  onStatusChange,
  healthPollIntervalMs = 1500,
  healthPollInitialDelayMs = 2000,
  maxWaitForRestartMs = 120000,
  onTriggerReload,
}: AppUpdateCardProps = {}) {
  const [status, setStatus] = useState<AppUpdateStatusResponse | null>(null)
  const [loading, setLoading] = useState(true)
  const [checking, setChecking] = useState(false)
  const [downloading, setDownloading] = useState(false)
  const [applying, setApplying] = useState(false)
  const [confirmInstall, setConfirmInstall] = useState(false)
  const [configOpen, setConfigOpen] = useState(false)
  const [savingConfig, setSavingConfig] = useState(false)
  const [reloadPhase, setReloadPhase] = useState<ReloadPhase>('idle')
  const [reloadedVersion, setReloadedVersion] = useState('')
  const [repoInput, setRepoInput] = useState('glwlg/astrorder')
  const [mirrorInput, setMirrorInput] = useState('')
  const [autoCheckInput, setAutoCheckInput] = useState(true)
  const [prereleaseInput, setPrereleaseInput] = useState(false)

  const applyMetaRef = useRef<{
    targetVersion: string
    previousVersion: string
    startedAt: number
    sawOffline: boolean
  } | null>(null)

  const syncForm = useCallback((next: AppUpdateStatusResponse) => {
    setRepoInput(next.config.repo || 'glwlg/astrorder')
    setMirrorInput(next.config.download_mirror || '')
    setAutoCheckInput(next.config.auto_check)
    setPrereleaseInput(next.config.include_prerelease)
  }, [])

  const fetchStatus = useCallback(async (syncInputs = false) => {
    try {
      const next = await api.getAppUpdateStatus()
      setStatus(next)
      if (syncInputs) syncForm(next)
    } catch (error) {
      if (syncInputs) {
        notifications.show({
          color: 'red',
          message: error instanceof Error ? error.message : '获取在线更新状态失败',
        })
      }
    } finally {
      setLoading(false)
    }
  }, [syncForm])

  useEffect(() => {
    void fetchStatus(true)
  }, [fetchStatus])

  useEffect(() => {
    onStatusChange?.(status)
  }, [onStatusChange, status])

  const dlState = status?.download.state
  useEffect(() => {
    if (dlState !== 'downloading' && dlState !== 'verifying') return
    const timer = window.setInterval(() => {
      void fetchStatus(false)
    }, 500)
    return () => window.clearInterval(timer)
  }, [dlState, fetchStatus])

  // If the page loads or refreshes while an update is already being applied, enter restart-watch mode.
  useEffect(() => {
    if (dlState === 'applying' && reloadPhase === 'idle') {
      applyMetaRef.current = {
        targetVersion: normalizeVersionTag(status?.download.version || status?.release?.version),
        previousVersion: normalizeVersionTag(status?.current_version),
        startedAt: Date.now(),
        sawOffline: false,
      }
      setReloadPhase('waiting')
    }
  }, [dlState, reloadPhase, status?.current_version, status?.download.version, status?.release?.version])

  const triggerReload = useCallback(
    async (force = false) => {
      if (!force && hasActiveRecording()) {
        setReloadPhase('deferred')
        return
      }
      if (onTriggerReload) {
        await onTriggerReload()
        return
      }
      const res = await refreshAndReloadAfterAppUpdate({ force })
      if (!res.reloaded && res.deferredReason === 'recording') {
        setReloadPhase('deferred')
      }
    },
    [onTriggerReload],
  )

  // After applying an update, wait for the server to restart onto the new version,
  // refresh the PWA Service Worker cache, and reload the page automatically.
  useEffect(() => {
    if (reloadPhase !== 'waiting') return
    let cancelled = false
    let timerId: number | null = null

    const scheduleNext = (delayMs: number) => {
      if (cancelled) return
      timerId = window.setTimeout(() => {
        void pollHealth()
      }, delayMs)
    }

    const pollHealth = async () => {
      if (cancelled) return
      const meta = applyMetaRef.current
      if (!meta) return
      if (Date.now() - meta.startedAt > maxWaitForRestartMs) {
        setReloadPhase('timeout')
        return
      }
      try {
        const res = await fetch(`/health?_=${Date.now()}`, {
          method: 'GET',
          cache: 'no-store',
        })
        if (!res.ok) {
          meta.sawOffline = true
          scheduleNext(healthPollIntervalMs)
          return
        }
        const data = (await res.json().catch(() => null)) as { status?: string; version?: string } | null
        const liveVersion = normalizeVersionTag(data?.version)
        const versionMatched = Boolean(meta.targetVersion) && liveVersion === meta.targetVersion
        const versionChanged = Boolean(meta.previousVersion) && Boolean(liveVersion) && liveVersion !== meta.previousVersion
        const recoveredAfterRestart = meta.sawOffline && data?.status === 'ok'

        if (versionMatched || versionChanged || recoveredAfterRestart) {
          if (cancelled) return
          const nextVer = liveVersion || meta.targetVersion
          setReloadedVersion(nextVer)
          setReloadPhase(hasActiveRecording() ? 'deferred' : 'reloading')
          return
        }
      } catch {
        meta.sawOffline = true
      }
      scheduleNext(healthPollIntervalMs)
    }

    scheduleNext(healthPollInitialDelayMs)
    return () => {
      cancelled = true
      if (timerId !== null) window.clearTimeout(timerId)
    }
  }, [healthPollInitialDelayMs, healthPollIntervalMs, maxWaitForRestartMs, reloadPhase])

  useEffect(() => {
    if (reloadPhase === 'deferred') {
      notifications.show({
        id: 'astrorder-app-update-deferred',
        color: 'orange',
        title: '更新已完成（已暂停自动刷新）',
        message: reloadedVersion
          ? `主服务已升级至 v${reloadedVersion}，检测到当前有进行中的录音，已跳过自动刷新，请在录音结束后手动刷新页面。`
          : '主服务已重启完成，检测到当前有进行中的录音，已跳过自动刷新，请在录音结束后手动刷新页面。',
        autoClose: false,
      })
      return
    }
    if (reloadPhase !== 'reloading') return
    if (hasActiveRecording()) {
      setReloadPhase('deferred')
      return
    }
    notifications.show({
      color: 'teal',
      title: '更新已完成',
      message: reloadedVersion
        ? `主服务已升级至 v${reloadedVersion}，正在自动刷新页面加载新版资源…`
        : '主服务已重启完成，正在自动刷新页面…',
      autoClose: 4000,
    })
    let cancelled = false
    const timer = window.setTimeout(() => {
      if (!cancelled) {
        void triggerReload(false)
      }
    }, 350)
    return () => {
      cancelled = true
      window.clearTimeout(timer)
    }
  }, [reloadPhase, reloadedVersion, triggerReload])

  const handleCheck = async () => {
    setChecking(true)
    setConfirmInstall(false)
    try {
      const next = await api.checkAppUpdate()
      setStatus(next)
      if (next.update_available && next.release) {
        notifications.show({
          color: 'blue',
          message: `发现新版本 v${next.release.version}`,
        })
      } else {
        notifications.show({
          color: 'teal',
          message: '当前已是最新版本',
        })
      }
    } catch (error) {
      notifications.show({
        color: 'red',
        message: error instanceof Error ? error.message : '检查 GitHub 更新失败',
      })
      void fetchStatus(false)
    } finally {
      setChecking(false)
    }
  }

  const handleDownload = async () => {
    setDownloading(true)
    try {
      const next = await api.downloadAppUpdate()
      setStatus(next)
    } catch (error) {
      notifications.show({
        color: 'red',
        message: error instanceof Error ? error.message : '启动更新下载失败',
      })
    } finally {
      setDownloading(false)
    }
  }

  const handleApply = async () => {
    setApplying(true)
    const previousVersion = normalizeVersionTag(status?.current_version)
    const expectedTarget = normalizeVersionTag(status?.download.version || status?.release?.version)
    try {
      const next = await api.applyAppUpdate(getDesktopPid())
      setStatus(next)
      setConfirmInstall(false)
      applyMetaRef.current = {
        targetVersion: normalizeVersionTag(next.download.version || expectedTarget),
        previousVersion,
        startedAt: Date.now(),
        sawOffline: false,
      }
      setReloadPhase('waiting')
      notifications.show({
        color: 'teal',
        title: '正在安装更新',
        message: '客户端与主服务将自动更新并重启，完成后页面会自动刷新；后台小内核会话保持运行。',
        autoClose: 8000,
      })
    } catch (error) {
      notifications.show({
        color: 'red',
        message: error instanceof Error ? error.message : '安装更新失败',
      })
    } finally {
      setApplying(false)
    }
  }

  const handleSaveConfig = async () => {
    setSavingConfig(true)
    try {
      const payload: AppUpdateConfig = {
        repo: repoInput.trim() || 'glwlg/astrorder',
        api_base: status?.config.api_base,
        download_mirror: mirrorInput.trim(),
        auto_check: autoCheckInput,
        include_prerelease: prereleaseInput,
      }
      const next = await api.saveAppUpdateConfig(payload)
      setStatus(next)
      syncForm(next)
      notifications.show({ color: 'teal', message: '在线更新配置已保存' })
    } catch (error) {
      notifications.show({
        color: 'red',
        message: error instanceof Error ? error.message : '保存更新配置失败',
      })
    } finally {
      setSavingConfig(false)
    }
  }

  const release = status?.release
  const download = status?.download
  const isDownloading = download?.state === 'downloading' || download?.state === 'verifying'
  const isReady = download?.state === 'ready' && Boolean(download.file_path)
  const isApplying =
    reloadPhase !== 'deferred' &&
    reloadPhase !== 'timeout' &&
    (download?.state === 'applying' || reloadPhase === 'waiting' || reloadPhase === 'reloading')
  const activeTargetVersion = download?.version || release?.version || reloadedVersion

  return (
    <Card withBorder radius="md" p="lg">
      <Stack gap="md">
        <Group justify="space-between" align="flex-start" wrap="wrap" gap="sm">
          <div>
            <Group gap="xs" align="center" wrap="wrap">
              <Text fw={600}>在线更新 (GitHub Releases)</Text>
              {status && (
                <Badge size="sm" variant="light" color="gray">
                  v{status.current_version}
                </Badge>
              )}
              {status && (
                <Badge size="sm" variant="outline" color="gray">
                  {platformDisplayName(status.platform)} · {status.arch}
                </Badge>
              )}
            </Group>
            <Text size="sm" c="dimmed" mt={2}>
              从 GitHub 仓库 {status?.config.repo || 'glwlg/astrorder'} 拉取新版本，自动校验 SHA-256。升级不中断小内核后台会话。
            </Text>
          </div>

          <Group gap="xs">
            <Button
              size="xs"
              variant="subtle"
              leftSection={<IconSettings size={14} />}
              rightSection={configOpen ? <IconChevronUp size={14} /> : <IconChevronDown size={14} />}
              onClick={() => setConfigOpen((prev) => !prev)}
            >
              更新源
            </Button>
            <Button
              size="xs"
              variant="light"
              leftSection={<IconRefresh size={14} />}
              loading={checking || Boolean(status?.checking)}
              disabled={loading || isDownloading || isApplying}
              onClick={() => void handleCheck()}
            >
              检查更新
            </Button>
          </Group>
        </Group>

        {status?.daemon_update_pending && (
          <Alert color="blue" variant="light" title="检测到已暂存的小内核更新">
            <Text size="xs">
              新版后台会话服务（小内核）已就绪，不会自动中断当前会话。你可以在系统托盘/菜单栏点击「小内核 → 更新小内核」，或在「内核管理」页面手动切换。
            </Text>
          </Alert>
        )}

        {status?.check_error && (
          <Alert color="red" variant="light">
            <Text size="xs">{status.check_error}</Text>
          </Alert>
        )}

        {download?.state === 'error' && download.error && (
          <Alert color="red" variant="light">
            <Text size="xs">{download.error}</Text>
          </Alert>
        )}

        {status?.update_available && release && (
          <Card withBorder radius="sm" p="md" bg="var(--mantine-color-body)">
            <Stack gap="sm">
              <Group justify="space-between" align="center" wrap="wrap" gap="xs">
                <Group gap="xs" wrap="wrap">
                  <Badge color="teal" variant="filled">
                    发现新版本 v{release.version}
                  </Badge>
                  {release.prerelease && (
                    <Badge color="orange" variant="light">预发布</Badge>
                  )}
                  {release.asset && (
                    <Text size="xs" c="dimmed">
                      {release.asset.filename} ({formatBytes(release.asset.size)})
                    </Text>
                  )}
                </Group>
                {release.html_url && (
                  <Button
                    size="compact-xs"
                    variant="subtle"
                    rightSection={<IconExternalLink size={12} />}
                    onClick={() => openExternalUrl(release.html_url)}
                  >
                    Release 页面
                  </Button>
                )}
              </Group>

              <ReleaseNotesBox notes={release.notes} publishedAt={release.published_at} />

              {isDownloading && download && (
                <Stack gap={4}>
                  <Group justify="space-between">
                    <Text size="xs" c="dimmed">
                      {download.state === 'verifying'
                        ? '正在校验 SHA-256 完整性…'
                        : `正在下载更新包：${formatBytes(download.downloaded_bytes)} / ${formatBytes(download.total_bytes)}`}
                    </Text>
                    <Text size="xs" fw={600}>
                      {Math.round(download.percent)}%
                    </Text>
                  </Group>
                  <Progress value={download.percent} animated size="sm" />
                </Stack>
              )}

              {isReady && download && reloadPhase === 'idle' && (
                <Alert color="teal" variant="light" icon={<IconShieldCheck size={16} />}>
                  <Stack gap={4}>
                    <Text size="xs" fw={600}>
                      更新包 {download.filename} 已下载并通过 SHA-256 校验
                    </Text>
                    {download.sha256 && (
                      <Text size="xs" c="dimmed" ff="monospace">
                        SHA-256: {download.sha256.slice(0, 24)}…
                      </Text>
                    )}
                  </Stack>
                </Alert>
              )}

              {isApplying && (
                <Alert color="blue" variant="light" data-testid="update-restarting-alert">
                  <Stack gap="xs">
                    <Text size="xs">
                      {reloadPhase === 'reloading'
                        ? `主服务已升级至 v${reloadedVersion || activeTargetVersion}，正在同步 PWA 缓存并自动刷新页面…`
                        : `正在安装 v${activeTargetVersion} 并重启主服务，等待新版本就绪后自动刷新页面（后台小内核会话保持运行）…`}
                    </Text>
                    <Progress value={100} animated size="xs" />
                    <Group justify="flex-end">
                      <Button
                        size="compact-xs"
                        variant="subtle"
                        leftSection={<IconRefresh size={12} />}
                        onClick={() => void triggerReload(true)}
                      >
                        立即刷新页面
                      </Button>
                    </Group>
                  </Stack>
                </Alert>
              )}

              {reloadPhase === 'deferred' && (
                <Alert color="orange" variant="light" title="更新已完成（已暂停自动刷新）" data-testid="update-deferred-alert">
                  <Stack gap="xs">
                    <Text size="xs">
                      {reloadedVersion
                        ? `主服务已升级至 v${reloadedVersion}，但检测到当前有进行中的录音，已跳过自动刷新以免中断录音。请在录音结束后手动点击下方按钮刷新页面。`
                        : '主服务已重启完成，但检测到当前有进行中的录音，已跳过自动刷新以免中断录音。请在录音结束后手动点击下方按钮刷新页面。'}
                    </Text>
                    <Group gap="xs">
                      <Button
                        size="xs"
                        leftSection={<IconRefresh size={14} />}
                        onClick={() => void triggerReload(true)}
                      >
                        立即刷新页面
                      </Button>
                    </Group>
                  </Stack>
                </Alert>
              )}

              {reloadPhase === 'timeout' && (
                <Alert color="orange" variant="light" title="等待新版本恢复超时">
                  <Stack gap="xs">
                    <Text size="xs">
                      安装可能已完成，但当前页面尚未检测到新服务自动重连。请点击下方按钮手动刷新页面以加载新版本。
                    </Text>
                    <Group gap="xs">
                      <Button
                        size="xs"
                        leftSection={<IconRefresh size={14} />}
                        onClick={() => void triggerReload(true)}
                      >
                        立即刷新页面
                      </Button>
                    </Group>
                  </Stack>
                </Alert>
              )}

              {!status.can_self_update && status.unsupported_reason && (
                <Text size="xs" c="dimmed">
                  {status.unsupported_reason}
                </Text>
              )}

              {confirmInstall ? (
                <Alert color="orange" variant="light" title="确认立即安装更新并重启桌面客户端？">
                  <Stack gap="xs">
                    <Text size="xs">
                      升级过程会自动更新桌面客户端、主服务、前端与官方插件并重新打开窗口，PWA 页面也会在升级完成后自动刷新；后台小内核（会话服务）保持运行不中断，新版本小内核会自动暂存为待激活状态。
                    </Text>
                    <Group gap="xs">
                      <Button
                        size="xs"
                        color="teal"
                        loading={applying}
                        onClick={() => void handleApply()}
                      >
                        确认安装并重启
                      </Button>
                      <Button
                        size="xs"
                        variant="subtle"
                        color="gray"
                        disabled={applying}
                        onClick={() => setConfirmInstall(false)}
                      >
                        取消
                      </Button>
                    </Group>
                  </Stack>
                </Alert>
              ) : (
                <Group gap="xs" wrap="wrap">
                  {!isReady && !isApplying && reloadPhase !== 'timeout' && reloadPhase !== 'deferred' && (
                    <Button
                      size="xs"
                      leftSection={<IconCloudDownload size={14} />}
                      loading={downloading || isDownloading}
                      disabled={!release.asset || isApplying}
                      onClick={() => void handleDownload()}
                    >
                      {isDownloading ? '下载中…' : '下载更新'}
                    </Button>
                  )}
                  {isReady && !isApplying && reloadPhase !== 'timeout' && (
                    <Button
                      size="xs"
                      color="teal"
                      leftSection={<IconCheck size={14} />}
                      disabled={!status.can_self_update || isApplying}
                      onClick={() => setConfirmInstall(true)}
                    >
                      立即安装并重启
                    </Button>
                  )}
                  {release.manual_asset?.url && (
                    <Button
                      size="xs"
                      variant="default"
                      rightSection={<IconExternalLink size={13} />}
                      onClick={() => openExternalUrl(release.manual_asset!.url)}
                    >
                      手动下载 DMG
                    </Button>
                  )}
                </Group>
              )}
            </Stack>
          </Card>
        )}

        {status && !status.update_available && status.last_checked_at && !status.check_error && (
          <Text size="xs" c="dimmed">
            当前版本已是最新（上次检查：{new Date(status.last_checked_at).toLocaleString()}）
          </Text>
        )}

        {configOpen && (
          <Card withBorder radius="sm" p="md" bg="var(--mantine-color-body)">
            <Stack gap="sm">
              <TextInput
                size="xs"
                label="GitHub 仓库 (owner/repo)"
                value={repoInput}
                onChange={(event) => setRepoInput(event.currentTarget.value)}
                placeholder="glwlg/astrorder"
              />
              <TextInput
                size="xs"
                label="下载加速镜像（可选）"
                description="中国大陆网络可填加速前缀如 https://ghfast.top（同时加速更新检查与安装包下载），留空直连 GitHub；若镜像失败将自动回退直连。"
                value={mirrorInput}
                onChange={(event) => setMirrorInput(event.currentTarget.value)}
                placeholder="https://ghfast.top"
              />
              <Group justify="space-between" wrap="wrap" gap="sm">
                <Switch
                  size="xs"
                  label="启动时自动检查更新"
                  checked={autoCheckInput}
                  onChange={(event) => setAutoCheckInput(event.currentTarget.checked)}
                />
                <Switch
                  size="xs"
                  label="包含预发布版本 (Pre-release)"
                  checked={prereleaseInput}
                  onChange={(event) => setPrereleaseInput(event.currentTarget.checked)}
                />
              </Group>
              <Group justify="flex-end">
                <Button size="xs" loading={savingConfig} onClick={() => void handleSaveConfig()}>
                  保存更新配置
                </Button>
              </Group>
            </Stack>
          </Card>
        )}
      </Stack>
    </Card>
  )
}
