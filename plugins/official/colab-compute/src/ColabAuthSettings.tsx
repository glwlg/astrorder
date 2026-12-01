import { useEffect, useState } from 'react'
import { NumberInput, Stack, Switch, Text, TextInput } from '@mantine/core'
import type { AstrorderPluginContext } from '@astrorder/sdk'
import type { ColabApiClient } from './api'
import { CloudDriveIcon, ExternalLinkIcon, RefreshIcon, ShieldIcon } from './icons'
import type { AuthFlowSession, ColabSettings, OverviewResponse, ProbeReport } from './types'

interface ColabAuthSettingsProps {
  ctx: AstrorderPluginContext
  api: ColabApiClient
  overview: OverviewResponse | null
  onUpdated?: (next: OverviewResponse) => void
  embedded?: boolean
}

export function ColabAuthSettings({
  ctx,
  api,
  overview,
  onUpdated,
  embedded = false,
}: ColabAuthSettingsProps) {
  const [localOverview, setLocalOverview] = useState<OverviewResponse | null>(overview)
  const [authCode, setAuthCode] = useState('')
  const [startingFlow, setStartingFlow] = useState(false)
  const [activeFlow, setActiveFlow] = useState<AuthFlowSession | null>(null)
  const [exchanging, setExchanging] = useState(false)
  const [testing, setTesting] = useState(false)
  const [disconnecting, setDisconnecting] = useState(false)
  const [savingSettings, setSavingSettings] = useState(false)
  const [probe, setProbe] = useState<ProbeReport | null>(null)
  const [settings, setSettings] = useState<ColabSettings | null>(overview?.settings ?? null)

  useEffect(() => {
    if (overview) {
      setLocalOverview(overview)
      setSettings(overview.settings)
    }
  }, [overview])

  useEffect(() => {
    if (overview) return
    let active = true
    void api
      .getOverview(false)
      .then((ov) => {
        if (!active) return
        setLocalOverview(ov)
        setSettings(ov.settings)
      })
      .catch(() => {})
    return () => {
      active = false
    }
  }, [api, overview])

  // Poll loopback OAuth session automatically while waiting for browser sign-in
  useEffect(() => {
    if (!activeFlow || activeFlow.mode !== 'loopback' || activeFlow.status !== 'pending') {
      return
    }
    let stopped = false
    const timer = window.setInterval(() => {
      void api
        .getAuthFlowSession()
        .then(async (sess) => {
          if (stopped || !sess) return
          if (sess.id && activeFlow.id && sess.id !== activeFlow.id) return
          if (sess.status === 'completed') {
            setActiveFlow(sess)
            if (sess.report) setProbe(sess.report)
            const next = await api.getOverview(false)
            setLocalOverview(next)
            setSettings(next.settings)
            onUpdated?.(next)
            ctx.api.notify({
              title: 'Google Colab 一键绑定成功',
              message: sess.report?.message || '已自动获取加密凭据并完成连通性检测。',
              color: 'teal',
            })
          } else if (sess.status === 'failed' || sess.status === 'expired') {
            setActiveFlow(sess)
            ctx.api.notify({
              title: 'Google 授权未完成',
              message: sess.error || '请重试登录。',
              color: 'red',
            })
          }
        })
        .catch(() => {})
    }, 1500)
    return () => {
      stopped = true
      window.clearInterval(timer)
    }
  }, [activeFlow, api, ctx, onUpdated])

  const activeOverview = localOverview
  const account = activeOverview?.account

  const handleStartOAuth = async (mode: 'loopback' | 'remote') => {
    setStartingFlow(true)
    try {
      const flow = await api.startAuthFlow(mode)
      setActiveFlow(flow)
      if (flow.auth_url) {
        ctx.api.openExternal(flow.auth_url)
      }
      ctx.api.notify({
        title: mode === 'loopback' ? '已打开 Google 登录页' : '已打开远程授权码页面',
        message:
          mode === 'loopback'
            ? '在浏览器点允许后会自动回调星序完成绑定，无需复制授权码。'
            : '在浏览器点允许后，复制页面显示的 Authorization Code 贴回右侧输入框即可。',
        color: 'indigo',
      })
    } catch (err) {
      ctx.api.notify({
        title: '启动 Google 授权失败',
        message: err instanceof Error ? err.message : String(err),
        color: 'red',
      })
    } finally {
      setStartingFlow(false)
    }
  }

  const handleExchangeCode = async () => {
    const trimmed = authCode.trim()
    if (!trimmed) {
      ctx.api.notify({ title: '请粘贴授权码', message: '请先点「远程复制授权码」打开 Google 授权页并复制授权码。', color: 'yellow' })
      return
    }
    setExchanging(true)
    try {
      const report = await api.exchangeAuthCode(trimmed)
      setProbe(report)
      setAuthCode('')
      setActiveFlow(null)
      const next = await api.getOverview(false)
      setLocalOverview(next)
      setSettings(next.settings)
      onUpdated?.(next)
      ctx.api.notify({
        title: report.ok ? 'Google Colab 绑定成功' : '授权已保存，但连通性异常',
        message: report.message,
        color: report.ok ? 'teal' : 'yellow',
      })
    } catch (err) {
      ctx.api.notify({
        title: '授权码验证失败',
        message: err instanceof Error ? err.message : String(err),
        color: 'red',
      })
    } finally {
      setExchanging(false)
    }
  }

  const handleTestProbe = async () => {
    setTesting(true)
    try {
      const report = await api.testConnection()
      setProbe(report)
      const next = await api.getOverview(false)
      setLocalOverview(next)
      onUpdated?.(next)
      ctx.api.notify({
        title: report.ok ? '只读连通性测试通过（0 CU 消耗）' : '连通性检测未通过',
        message: report.message,
        color: report.ok ? 'teal' : 'red',
      })
    } catch (err) {
      ctx.api.notify({
        title: '连通性测试失败',
        message: err instanceof Error ? err.message : String(err),
        color: 'red',
      })
    } finally {
      setTesting(false)
    }
  }

  const handleDisconnect = async () => {
    setDisconnecting(true)
    try {
      await api.disconnectAccount()
      setProbe(null)
      setActiveFlow(null)
      const next = await api.getOverview(false)
      setLocalOverview(next)
      onUpdated?.(next)
      ctx.api.notify({ title: '已清除本地 Google Token', message: '加密凭据已从星序本地凭据库移除。', color: 'gray' })
    } catch (err) {
      ctx.api.notify({
        title: '解绑失败',
        message: err instanceof Error ? err.message : String(err),
        color: 'red',
      })
    } finally {
      setDisconnecting(false)
    }
  }

  const handleSaveSettings = async () => {
    if (!settings) return
    setSavingSettings(true)
    try {
      const saved = await api.updateSettings(settings)
      setSettings(saved)
      const next = await api.getOverview(false)
      setLocalOverview(next)
      onUpdated?.(next)
      ctx.api.notify({ title: '已保存算力与防风控配置', message: '新策略将应用于后续抢卡与守护任务。', color: 'teal' })
    } catch (err) {
      ctx.api.notify({
        title: '保存失败',
        message: err instanceof Error ? err.message : String(err),
        color: 'red',
      })
    } finally {
      setSavingSettings(false)
    }
  }

  return (
    <div
      className={`colab-auth-settings${embedded ? ' colab-auth-settings--embedded' : ''}`}
      style={{ padding: embedded ? 4 : 0 }}
    >
      <Stack gap={16}>
        {/* PKCE One-Click Loopback + Remote Fallback OAuth Card */}
        <div className="colab-card">
          <div className="colab-card-head">
            <div className="colab-card-title">
              <ShieldIcon size={16} />
              <span>Google Colab 账号授权（免配置 GCP · 标准 PKCE）</span>
            </div>
            <span className="colab-chip">本地加密凭据库</span>
          </div>
          <div className="colab-card-body">
            <Text size="xs" c="dimmed" style={{ lineHeight: 1.6 }}>
              直接复用 Google 官方 Colab CLI 标准 PKCE 授权，无需新建 GCP 项目或绑卡。首选左侧「一键浏览器登录」（本机回调免复制），异地或手机访问星序时可使用右侧「远程授权码」完成绑定。
            </Text>

            <div className="colab-auth-grid">
              {/* Primary: One-click loopback */}
              <div className="colab-step-card colab-step-card--primary">
                <div className="colab-step-head">
                  <span className="colab-step-num colab-step-num--solid">推荐 · 一键登录</span>
                  <ShieldIcon size={15} color="var(--cb-accent)" />
                </div>
                <div className="colab-step-title">一键浏览器登录（免复制）</div>
                <div className="colab-step-actions">
                  <button
                    type="button"
                    className="colab-btn colab-btn--primary"
                    style={{ width: '100%' }}
                    onClick={() => void handleStartOAuth('loopback')}
                    disabled={startingFlow}
                  >
                    <span>{startingFlow ? '正在启动本机回调…' : '一键登录 Google 账号'}</span>
                    <ExternalLinkIcon size={13} />
                  </button>
                </div>
              </div>

              {/* Secondary: Remote PKCE copy-paste fallback */}
              <div className="colab-step-card">
                <div className="colab-step-head">
                  <span className="colab-step-num">备选 · 远程授权码</span>
                  <ExternalLinkIcon size={15} color="var(--cb-ink-muted)" />
                </div>
                <div className="colab-step-title">远程复制授权码（异地 / 手机访问）</div>
                <div className="colab-step-actions">
                  <button
                    type="button"
                    className="colab-btn colab-btn--sm"
                    style={{ width: '100%' }}
                    onClick={() => void handleStartOAuth('remote')}
                    disabled={startingFlow}
                  >
                    <span>1. 打开远程 Google 授权页</span>
                    <ExternalLinkIcon size={13} />
                  </button>
                  <div className="colab-step-inline">
                    <TextInput
                      size="xs"
                      style={{ flex: 1, minWidth: 0 }}
                      placeholder="2. 粘贴远程 Authorization Code..."
                      value={authCode}
                      onChange={(e) => setAuthCode(e.currentTarget.value)}
                      styles={{ input: { fontFamily: 'var(--cb-mono)', fontSize: 11.5 } }}
                    />
                    <button
                      type="button"
                      className="colab-btn colab-btn--sm"
                      onClick={() => void handleExchangeCode()}
                      disabled={exchanging || !authCode.trim()}
                    >
                      {exchanging ? '验证中…' : '验证绑定'}
                    </button>
                  </div>
                </div>
              </div>
            </div>

            {activeFlow?.status === 'pending' && activeFlow.mode === 'loopback' && (
              <div className="colab-inset-strip" style={{ borderColor: 'var(--cb-accent-border)' }}>
                <span style={{ display: 'inline-flex', alignItems: 'center', gap: 8 }}>
                  <span className="colab-status-dot colab-status-dot--indigo colab-pill-pulse" />
                  <span>正在等待浏览器完成 Google 授权回调（如浏览器未弹出，可点击右侧重新打开）…</span>
                </span>
                {activeFlow.auth_url && (
                  <button
                    type="button"
                    className="colab-btn colab-btn--sm"
                    onClick={() => ctx.api.openExternal(activeFlow.auth_url!)}
                  >
                    重新打开授权页 ↗
                  </button>
                )}
              </div>
            )}

            {/* Connected Account Summary */}
            <div className="colab-inset-strip">
              <div style={{ display: 'flex', alignItems: 'center', gap: 10, flexWrap: 'wrap' }}>
                <span
                  className={`colab-status-dot ${
                    account?.connected ? 'colab-status-dot--green' : 'colab-status-dot--muted'
                  }`}
                />
                <span style={{ fontWeight: 600 }}>
                  {account?.connected
                    ? `已绑定 · ${account.email || account.masked_email || 'Google 账号'}`
                    : '尚未绑定 Google 账号'}
                </span>
                {account?.connected && activeOverview?.quota?.subscription_tier && (
                  <span className="colab-chip colab-chip--accent">
                    {activeOverview.quota.subscription_tier}
                  </span>
                )}
                {activeOverview?.quota && (
                  <span className="colab-chip">
                    余额 {activeOverview.quota.current_balance.toFixed(1)} CU
                  </span>
                )}
              </div>
              <div style={{ display: 'flex', alignItems: 'center', gap: 8 }}>
                <button
                  type="button"
                  className="colab-btn colab-btn--sm"
                  onClick={() => void handleTestProbe()}
                  disabled={testing || !account?.connected}
                >
                  <RefreshIcon size={13} />
                  <span>{testing ? '探测中…' : '测试只读连通性 (0 CU)'}</span>
                </button>
                {account?.connected && (
                  <button
                    type="button"
                    className="colab-btn colab-btn--danger colab-btn--sm"
                    onClick={() => void handleDisconnect()}
                    disabled={disconnecting}
                  >
                    清除本地 Token
                  </button>
                )}
              </div>
            </div>

            {probe && (
              <div className="colab-terminal" style={{ maxHeight: 160 }}>
                <div>
                  <span className="colab-log-ts">[{probe.checked_at.slice(11, 19)}]</span>
                  <span className={probe.ok ? 'colab-log-ok' : 'colab-log-error'}>
                    {probe.ok ? '✓ ' : '✗ '}
                    {probe.message}
                  </span>
                </div>
                <div>
                  <span className="colab-log-info">
                    Tunnel API: {probe.tunnel_api_ok ? 'OK' : 'FAIL'} · PA user-info:{' '}
                    {probe.pa_user_info_ok ? 'OK' : 'fallback'} · Public API:{' '}
                    {probe.public_api_ok ? 'OK' : 'disabled'}
                  </span>
                </div>
                {probe.quota?.eligible_gpus && probe.quota.eligible_gpus.length > 0 && (
                  <div className="colab-log-ok">
                    账号可用卡型: {probe.quota.eligible_gpus.join(', ')}
                  </div>
                )}
                {probe.warnings && probe.warnings.map((w, idx) => (
                  <div key={idx} className="colab-log-warn">
                    ! {w}
                  </div>
                ))}
              </div>
            )}
          </div>
        </div>

        {/* Drive Cache, Anti-Abuse & Proxy Settings */}
        {settings && (
          <div className="colab-card">
            <div className="colab-card-head">
              <div className="colab-card-title">
                <CloudDriveIcon size={16} />
                <span>模型缓存、防风控退避与网络代理</span>
              </div>
              <button
                type="button"
                className="colab-btn colab-btn--primary colab-btn--sm"
                onClick={() => void handleSaveSettings()}
                disabled={savingSettings}
              >
                {savingSettings ? '保存中…' : '保存设置'}
              </button>
            </div>
            <div className="colab-card-body">
              <div className="colab-settings-grid">
                <TextInput
                  size="xs"
                  label="Google Drive 模型缓存目录"
                  description="模型权重存放路径，换卡免重复下载"
                  value={settings.drive_cache_dir}
                  onChange={(e) => setSettings({ ...settings, drive_cache_dir: e.currentTarget.value })}
                  styles={{ input: { fontFamily: 'var(--cb-mono)' } }}
                />
                <TextInput
                  size="xs"
                  label="HTTP / HTTPS / SOCKS 代理（可选）"
                  description="留空则继承系统 HTTP_PROXY / HTTPS_PROXY"
                  placeholder="例如 http://127.0.0.1:7890"
                  value={settings.proxy_url || ''}
                  onChange={(e) => setSettings({ ...settings, proxy_url: e.currentTarget.value })}
                  styles={{ input: { fontFamily: 'var(--cb-mono)' } }}
                />
                <NumberInput
                  size="xs"
                  label="基础退避间隔（秒）"
                  description="池满 412 首次重试等待（含 ±20% 抖动）"
                  min={15}
                  max={300}
                  value={settings.base_backoff_sec}
                  onChange={(v) => setSettings({ ...settings, base_backoff_sec: Number(v) || 30 })}
                />
                <NumberInput
                  size="xs"
                  label="最大退避上限（秒）"
                  description="指数退避封顶时长，防止高频刷接口"
                  min={30}
                  max={3600}
                  value={settings.max_backoff_sec}
                  onChange={(v) => setSettings({ ...settings, max_backoff_sec: Number(v) || 300 })}
                />
                <NumberInput
                  size="xs"
                  label="空载自动释放阈值（分钟）"
                  description="默认 0 关闭自动释放（仅后台保活），设 >0 启用防忘关"
                  min={0}
                  max={360}
                  value={settings.idle_release_minutes}
                  onChange={(v) => setSettings({ ...settings, idle_release_minutes: v === '' ? 0 : Math.max(0, Number(v) || 0) })}
                />
                <NumberInput
                  size="xs"
                  label="默认最长排队时长（分钟）"
                  description="设为 0 表示跨天持续抢卡，不自动超时"
                  min={0}
                  max={43200}
                  value={settings.max_wait_minutes}
                  onChange={(v) => setSettings({ ...settings, max_wait_minutes: v === '' ? 0 : Math.max(0, Number(v) || 0) })}
                />
              </div>

              <div className="colab-switch-row">
                <Switch
                  size="xs"
                  label="默认请求 High-RAM 高内存实例"
                  checked={settings.default_high_mem}
                  onChange={(e) => setSettings({ ...settings, default_high_mem: e.currentTarget.checked })}
                />
                <Switch
                  size="xs"
                  label="任务完成后自动释放 GPU（默认关闭：保持保活供多 Bot 复用，由你手动释放）"
                  checked={settings.auto_stop_on_complete}
                  onChange={(e) => setSettings({ ...settings, auto_stop_on_complete: e.currentTarget.checked })}
                />
                <Switch
                  size="xs"
                  label="抢到卡 / 完成任务自动唤醒 Agent 会话"
                  checked={settings.notify_session_on_event}
                  onChange={(e) => setSettings({ ...settings, notify_session_on_event: e.currentTarget.checked })}
                />
              </div>
            </div>
          </div>
        )}
      </Stack>
    </div>
  )
}
