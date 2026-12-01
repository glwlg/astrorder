import { useCallback, useState } from 'react'
import { Button, Group, Text, Title } from '@mantine/core'
import { notifications } from '@mantine/notifications'
import { IconCheck, IconCopy, IconExternalLink } from '@tabler/icons-react'
import type { AppUpdateStatusResponse } from '../../api/client'
import {
  getDesktopPlatform,
  getDesktopVersion,
  platformDisplayName,
} from '../../desktop/platform'
import { AppUpdateCard } from '../services/AppUpdateCard'

function openExternalUrl(url: string) {
  const bridge = (window as unknown as {
    astrorderDesktop?: { openExternal?: (u: string) => Promise<void> | void }
  }).astrorderDesktop
  if (bridge?.openExternal) {
    void Promise.resolve(bridge.openExternal(url)).catch(() => {
      window.open(url, '_blank', 'noopener,noreferrer')
    })
    return
  }
  window.open(url, '_blank', 'noopener,noreferrer')
}

function formatBuildDate(raw?: string): string {
  const clean = (raw || '').trim()
  if (!clean || clean === 'unknown') return '本地开发构建'
  const parsed = new Date(clean)
  if (Number.isNaN(parsed.getTime())) return clean
  return parsed.toLocaleString()
}

function formatVersionLabel(raw?: string): string {
  const clean = (raw || '').trim().replace(/^v/i, '')
  return clean ? `v${clean}` : '读取中…'
}

export function AboutSettingsPage() {
  const [status, setStatus] = useState<AppUpdateStatusResponse | null>(null)
  const [copied, setCopied] = useState(false)

  const handleStatusChange = useCallback((next: AppUpdateStatusResponse | null) => {
    setStatus(next)
  }, [])

  const desktopVersion = getDesktopVersion().trim()
  const currentVersion = status?.current_version?.trim() || desktopVersion
  const repo = status?.config.repo?.trim() || 'glwlg/astrorder'
  const repoUrl = `https://github.com/${repo}`
  const releasesUrl = `${repoUrl}/releases`
  const platform = status?.platform || getDesktopPlatform()
  const arch = status?.arch || ''
  const commit = status?.commit?.trim() || 'unknown'
  const buildDate = formatBuildDate(status?.build_date)
  const platformSummary = arch ? `${platformDisplayName(platform)} · ${arch}` : platformDisplayName(platform)

  const handleCopyDiagnostics = async () => {
    const lines = [
      `Astrorder ${formatVersionLabel(currentVersion)}`,
      desktopVersion && desktopVersion !== currentVersion ? `Desktop Shell: v${desktopVersion.replace(/^v/i, '')}` : '',
      `Commit: ${commit}`,
      `Build Date: ${status?.build_date || 'unknown'}`,
      `Platform: ${platform}${arch ? `/${arch}` : ''}`,
      `Mode: ${status?.packaged ? 'packaged' : 'development'}`,
      `Repo: ${repo}`,
    ].filter(Boolean)
    const text = lines.join('\n')
    try {
      await navigator.clipboard.writeText(text)
      setCopied(true)
      notifications.show({ color: 'teal', message: '已复制当前版本与环境信息' })
      window.setTimeout(() => setCopied(false), 1800)
    } catch {
      notifications.show({ color: 'red', message: '复制失败，请检查剪贴板权限' })
    }
  }

  return (
    <div className="about-settings-page">
      <div className="settings-page-heading">
        <Title order={2}>关于与更新</Title>
        <Text c="dimmed" size="sm">
          查看当前星序版本、运行环境、构建信息与 GitHub 在线更新
        </Text>
      </div>

      <section className="st-about-hero" aria-label="星序版本概览">
        <div className="st-about-hero-main">
          <div className="st-about-brand-mark" aria-hidden="true">
            <img src="/logo.png" alt="" width={34} height={34} draggable={false} />
          </div>
          <div className="st-about-hero-copy">
            <div className="st-about-title-line">
              <span className="st-about-brand-name">星序 Astrorder</span>
              <span className="st-status-pill is-ok" data-testid="about-version-pill">
                <span className="st-status-dot is-ok" aria-hidden="true" />
                {formatVersionLabel(currentVersion)}
              </span>
            </div>
            <div className="st-about-tagline">
              多智能体协同桌面工作台 · 双内核持续运行架构
            </div>
            <div className="st-about-pill-row">
              <span className="st-status-pill">{platformSummary}</span>
              <span className={`st-status-pill ${status?.packaged ? 'is-ok' : 'is-warn'}`}>
                <span
                  className={`st-status-dot ${status?.packaged ? 'is-ok' : 'is-warn'}`}
                  aria-hidden="true"
                />
                {status?.packaged ? '正式安装版' : '开发运行环境'}
              </span>
              {status?.daemon_update_pending && (
                <span className="st-status-pill is-orange">
                  <span className="st-status-dot is-orange" aria-hidden="true" />
                  小内核有待激活版本
                </span>
              )}
            </div>
          </div>
        </div>

        <Group gap="xs" wrap="wrap" className="st-about-hero-actions">
          <Button
            size="xs"
            variant="default"
            leftSection={copied ? <IconCheck size={14} /> : <IconCopy size={14} />}
            onClick={() => void handleCopyDiagnostics()}
          >
            {copied ? '已复制' : '复制版本信息'}
          </Button>
          <Button
            size="xs"
            variant="default"
            rightSection={<IconExternalLink size={13} />}
            onClick={() => openExternalUrl(repoUrl)}
          >
            GitHub 仓库
          </Button>
        </Group>
      </section>

      <div className="st-about-updater-wrap">
        <AppUpdateCard onStatusChange={handleStatusChange} />
      </div>

      <section className="st-section-block" aria-label="构建与运行信息">
        <div className="st-section-header">
          <div>
            <div className="st-section-title-row">版本与运行环境</div>
            <div className="st-section-subtitle">当前客户端与主服务的构建元数据及升级边界</div>
          </div>
        </div>

        <div className="st-setting-row is-compact">
          <div className="st-setting-row-copy">
            <div className="st-setting-row-title">当前版本</div>
            <div className="st-setting-row-desc">
              {desktopVersion && status?.current_version && desktopVersion !== status.current_version
                ? `主服务 ${formatVersionLabel(status.current_version)} · 桌面壳 ${formatVersionLabel(desktopVersion)}`
                : '主服务与桌面客户端当前运行版本号'}
            </div>
          </div>
          <span className="st-about-meta-mono" data-testid="about-current-version">
            {formatVersionLabel(currentVersion)}
          </span>
        </div>

        <div className="st-setting-row is-compact">
          <div className="st-setting-row-copy">
            <div className="st-setting-row-title">代码提交 (Commit)</div>
            <div className="st-setting-row-desc">编译时写入的 Git 短提交哈希</div>
          </div>
          <span className="st-about-meta-mono" data-testid="about-commit">
            {commit}
          </span>
        </div>

        <div className="st-setting-row is-compact">
          <div className="st-setting-row-copy">
            <div className="st-setting-row-title">构建时间</div>
            <div className="st-setting-row-desc">当前安装包或二进制构建完成时间</div>
          </div>
          <span className="st-about-meta-mono" data-testid="about-build-date">
            {buildDate}
          </span>
        </div>

        <div className="st-setting-row is-compact">
          <div className="st-setting-row-copy">
            <div className="st-setting-row-title">系统平台与架构</div>
            <div className="st-setting-row-desc">用于匹配 GitHub Releases 对应平台的安装包</div>
          </div>
          <span className="st-about-meta-mono" data-testid="about-platform">
            {platformSummary}
          </span>
        </div>

        <div className="st-setting-row is-compact">
          <div className="st-setting-row-copy">
            <div className="st-setting-row-title">在线自更新状态</div>
            <div className="st-setting-row-desc">
              {status?.can_self_update
                ? '已就绪：升级将自动更新桌面端、主服务、前端与官方插件，后台小内核持续运行不中断'
                : status?.unsupported_reason || '仅已安装的 Windows / macOS 桌面客户端支持应用内自动安装'}
            </div>
          </div>
          <span className={`st-status-pill ${status?.can_self_update ? 'is-ok' : ''}`}>
            {status?.can_self_update ? '支持自动更新' : '仅检查 / 手动安装'}
          </span>
        </div>

        <div className="st-setting-row is-compact">
          <div className="st-setting-row-copy">
            <div className="st-setting-row-title">发行记录与安装包</div>
            <div className="st-setting-row-desc">
              在 GitHub Releases 查看全部历史版本、更新日志与 SHA-256 校验清单（{repo}）
            </div>
          </div>
          <Button
            size="xs"
            variant="default"
            rightSection={<IconExternalLink size={13} />}
            onClick={() => openExternalUrl(releasesUrl)}
          >
            查看全部版本
          </Button>
        </div>
      </section>
    </div>
  )
}
