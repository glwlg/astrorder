import { useCallback, useEffect, useState } from 'react'
import {
  Alert,
  Badge,
  Button,
  Card,
  Group,
  Progress,
  ScrollArea,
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
  IconRefresh,
  IconSettings,
  IconShieldCheck,
} from '@tabler/icons-react'
import {
  api,
  type AppUpdateConfig,
  type AppUpdateStatusResponse,
} from '../../api/client'
import { getDesktopPid, platformDisplayName } from '../../desktop/platform'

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

function openExternalUrl(url: string) {
  const bridge = (window as unknown as { astrorderDesktop?: { openExternal?: (u: string) => Promise<void> | void } }).astrorderDesktop
  if (bridge?.openExternal) {
    void Promise.resolve(bridge.openExternal(url)).catch(() => {
      window.open(url, '_blank', 'noopener,noreferrer')
    })
    return
  }
  window.open(url, '_blank', 'noopener,noreferrer')
}

export interface AppUpdateCardProps {
  onStatusChange?: (status: AppUpdateStatusResponse | null) => void
}

export function AppUpdateCard({ onStatusChange }: AppUpdateCardProps = {}) {
  const [status, setStatus] = useState<AppUpdateStatusResponse | null>(null)
  const [loading, setLoading] = useState(true)
  const [checking, setChecking] = useState(false)
  const [downloading, setDownloading] = useState(false)
  const [applying, setApplying] = useState(false)
  const [confirmInstall, setConfirmInstall] = useState(false)
  const [configOpen, setConfigOpen] = useState(false)
  const [savingConfig, setSavingConfig] = useState(false)
  const [repoInput, setRepoInput] = useState('glwlg/astrorder')
  const [mirrorInput, setMirrorInput] = useState('')
  const [autoCheckInput, setAutoCheckInput] = useState(true)
  const [prereleaseInput, setPrereleaseInput] = useState(false)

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
    try {
      const next = await api.applyAppUpdate(getDesktopPid())
      setStatus(next)
      setConfirmInstall(false)
      notifications.show({
        color: 'teal',
        title: '正在安装更新',
        message: '客户端与主服务将自动更新并重启，后台小内核会话保持运行。',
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
  const isApplying = download?.state === 'applying'

  return (
    <Card withBorder radius="md" p="lg">
      <Stack gap="md">
        <Group justify="space-between" align="flex-start" wrap="wrap" gap="sm">
          <div>
            <Group gap="xs" align="center">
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
                <Group gap="xs">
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
                    Release 说明
                  </Button>
                )}
              </Group>

              {release.notes && (
                <ScrollArea.Autosize mah={140} type="auto">
                  <Text size="xs" style={{ whiteSpace: 'pre-wrap' }}>
                    {release.notes}
                  </Text>
                </ScrollArea.Autosize>
              )}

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

              {isReady && download && (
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
                <Alert color="blue" variant="light">
                  <Text size="xs">
                    正在调用独立更新控制器安装 v{download?.version} 并重启桌面客户端，后台小内核会话保持运行…
                  </Text>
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
                      升级过程会自动更新桌面客户端、主服务、前端与官方插件并重新打开窗口；后台小内核（会话服务）保持运行不中断，新版本小内核会自动暂存为待激活状态。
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
                  {!isReady && (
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
                  {isReady && (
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
                description="中国大陆网络可填加速前缀如 https://ghfast.top，留空直连 GitHub；若镜像失败将自动回退直连。"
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
