import { useCallback, useEffect, useState } from 'react'
import { Modal, Stack, Text, TextInput } from '@mantine/core'
import type { AstrorderPluginContext, Session } from '@astrorder/sdk'
import type { ColabApiClient } from './api'
import { CloudDriveIcon, ExternalLinkIcon, GpuChipIcon, PowerStopIcon, RefreshIcon, TerminalIcon } from './icons'
import type { OverviewResponse } from './types'

interface ColabSidecarPanelProps {
  ctx: AstrorderPluginContext
  api: ColabApiClient
  session?: Session | null
}

function formatBytes(bytes: number): string {
  if (bytes < 1024) return `${bytes} B`
  if (bytes < 1024 * 1024) return `${(bytes / 1024).toFixed(1)} KB`
  return `${(bytes / (1024 * 1024)).toFixed(1)} MB`
}

export function ColabSidecarPanel({ ctx, api, session }: ColabSidecarPanelProps) {
  const [overview, setOverview] = useState<OverviewResponse | null>(null)
  const [quickCode, setQuickCode] = useState('!nvidia-smi')
  const [runningCode, setRunningCode] = useState(false)
  const [execOutput, setExecOutput] = useState<string>('')
  const [stopping, setStopping] = useState(false)
  const [confirmStopOpen, setConfirmStopOpen] = useState(false)
  const [mountingDrive, setMountingDrive] = useState(false)

  const load = useCallback(async () => {
    try {
      const ov = await api.getOverview(false)
      setOverview(ov)
    } catch {
      // keep previous snapshot
    }
  }, [api])

  useEffect(() => {
    void load()
    const timer = window.setInterval(() => void load(), 6000)
    return () => window.clearInterval(timer)
  }, [load])

  const runtime = overview?.runtimes?.[0] || null
  const activeJob =
    overview?.jobs?.find((j) => runtime && j.endpoint === runtime.endpoint) ||
    overview?.jobs?.[0] ||
    null
  const recentArtifact = overview?.jobs
    ?.flatMap((j) => j.synced_artifacts || [])
    ?.[0]

  const handleStop = async () => {
    if (!runtime) return
    setStopping(true)
    try {
      await api.unassignRuntime(runtime.endpoint)
      ctx.api.notify({ title: '已释放 GPU 止损', message: `${runtime.accelerator} (${runtime.endpoint}) 已停止计费。`, color: 'teal' })
      await load()
    } catch (err) {
      ctx.api.notify({ title: '释放失败', message: err instanceof Error ? err.message : String(err), color: 'red' })
    } finally {
      setStopping(false)
    }
  }

  const handleMountDrive = async () => {
    if (!runtime) return
    setMountingDrive(true)
    try {
      const res = await api.mountDrive(runtime.endpoint, overview?.settings?.drive_cache_dir)
      ctx.api.notify({
        title: 'Drive 模型缓存已挂载',
        message: `${res.cache_path}（已缓存 ${res.total_size_gb.toFixed(2)} GB）`,
        color: 'teal',
      })
      await load()
    } catch (err) {
      ctx.api.notify({ title: '挂载失败', message: err instanceof Error ? err.message : String(err), color: 'red' })
    } finally {
      setMountingDrive(false)
    }
  }

  const handleRunQuickCode = async () => {
    if (!runtime || !quickCode.trim()) return
    setRunningCode(true)
    try {
      const res = await api.execOnRuntime(runtime.endpoint, quickCode.trim(), 120)
      setExecOutput([res.stdout, res.stderr, res.error_text].filter(Boolean).join('\n') || '(无输出)')
      await load()
    } catch (err) {
      setExecOutput(err instanceof Error ? err.message : String(err))
    } finally {
      setRunningCode(false)
    }
  }

  const vramPct = Math.min(100, Math.round(runtime?.telemetry?.vram_percent || 0))
  const vramUsedGb = runtime?.telemetry?.vram_used_mb ? (runtime.telemetry.vram_used_mb / 1024).toFixed(1) : null
  const vramTotalGb = runtime?.telemetry?.vram_total_mb ? (runtime.telemetry.vram_total_mb / 1024).toFixed(1) : null

  return (
    <div className="colab-sidecar">
      <div className="colab-card-head" style={{ padding: '10px 14px' }}>
        <div className="colab-card-title" style={{ fontSize: 13 }}>
          <GpuChipIcon size={15} color="#4f46e5" />
          <span>{runtime ? `${runtime.accelerator} · ${runtime.machine_shape}` : 'Colab 算力监控'}</span>
        </div>
        <div style={{ display: 'flex', gap: 6 }}>
          <button type="button" className="colab-btn colab-btn--sm" onClick={() => void load()} title="刷新">
            <RefreshIcon size={13} />
          </button>
          <button
            type="button"
            className="colab-btn colab-btn--sm"
            onClick={() => ctx.api.navigate('/colab-compute')}
          >
            <span>完整控制台</span>
            <ExternalLinkIcon size={12} />
          </button>
        </div>
      </div>

      <div className="colab-sidecar-scroll">
        {!overview?.account?.connected ? (
          <div className="colab-inset-strip" style={{ flexDirection: 'column', alignItems: 'flex-start' }}>
            <Text size="xs" fw={600}>尚未绑定 Google Colab 账号</Text>
            <Text size="xs" c="dimmed">请先进入「算力台」一键登录 Google 账号完成绑定。</Text>
            <button
              type="button"
              className="colab-btn colab-btn--primary colab-btn--sm"
              onClick={() => ctx.api.navigate('/colab-compute')}
            >
              前往绑定账号
            </button>
          </div>
        ) : runtime ? (
          <>
            <div style={{ display: 'flex', alignItems: 'center', justifyContent: 'space-between', gap: 8 }}>
              <div>
                <div style={{ fontWeight: 650, fontSize: 13.5 }}>
                  {runtime.telemetry?.gpu_name || `${runtime.accelerator} GPU`}
                </div>
                <div className="colab-mono" style={{ fontSize: 11.5, color: 'var(--cb-ink-muted)', marginTop: 2 }}>
                  <span className="colab-status-dot colab-status-dot--green" style={{ marginRight: 6 }} />
                  {runtime.endpoint}
                </div>
              </div>
              <button
                type="button"
                className="colab-btn colab-btn--danger colab-btn--sm"
                onClick={() => setConfirmStopOpen(true)}
                disabled={stopping}
              >
                <PowerStopIcon size={13} />
                <span>立即释放止损</span>
              </button>
            </div>

            <div>
              {vramUsedGb && vramTotalGb && (
                <div style={{ marginBottom: 10 }}>
                  <div style={{ display: 'flex', justifyContent: 'space-between', fontSize: 11.5 }}>
                    <span style={{ color: 'var(--cb-ink-secondary)' }}>显存占用</span>
                    <span className="colab-mono">
                      {vramUsedGb} / {vramTotalGb} GB ({vramPct}%)
                    </span>
                  </div>
                  <div className="colab-bar-track">
                    <div className="colab-bar-fill" style={{ width: `${vramPct}%` }} />
                  </div>
                </div>
              )}

              <div style={{ display: 'flex', justifyContent: 'space-between', fontSize: 11.5 }}>
                <span style={{ color: 'var(--cb-ink-secondary)' }}>算力余额</span>
                <span className="colab-mono">
                  {runtime.rate_measured ? '' : '~'}
                  {(runtime.approx_cu_per_hour || 0).toFixed(2)} CU/h · 余额{' '}
                  {overview.quota ? `${overview.quota.current_balance.toFixed(1)} CU` : '--'}
                </span>
              </div>
            </div>

            <div className="colab-inset-strip colab-mono" style={{ fontSize: 11, justifyContent: 'space-between', gap: 8 }}>
              <span>
                {runtime.relay_protected
                  ? `🛡 多 Bot 接力防误关已开启${runtime.relay_count && runtime.relay_count > 1 ? `（第 ${runtime.relay_count} 棒）` : ''}`
                  : runtime.auto_guard_enabled
                    ? `ⓘ 防忘关开启：连续空载 ${runtime.idle_release_minutes}m 自动释放止损`
                    : 'ⓘ 后台持续保活中（已关闭空载自动释放，用完请手动释放止损）'}
              </span>
              <button
                type="button"
                className="colab-btn colab-btn--sm"
                onClick={() => ctx.api.navigate('/colab-compute')}
              >
                交接下一棒
              </button>
            </div>

            {runtime.drive_auth_url ? (
              <div className="colab-inset-strip" style={{ flexDirection: 'column', alignItems: 'flex-start', borderColor: 'rgba(180, 83, 9, 0.45)', background: 'rgba(245, 158, 11, 0.08)' }}>
                <Text size="xs" fw={600} style={{ color: 'var(--cb-amber)' }}>
                  Google Drive 挂载待授权（点允许后 3 秒内自动继续）
                </Text>
                <div style={{ display: 'flex', gap: 6, width: '100%' }}>
                  <button
                    type="button"
                    className="colab-btn colab-btn--primary colab-btn--sm"
                    style={{ flex: 1 }}
                    onClick={() => ctx.api.openExternal(runtime.drive_auth_url!)}
                  >
                    打开授权页 ↗
                  </button>
                  <button
                    type="button"
                    className="colab-btn colab-btn--sm"
                    style={{ flex: 1 }}
                    onClick={() => void api.confirmDriveAuth(runtime.endpoint).then(() => load())}
                  >
                    立即继续挂载
                  </button>
                </div>
              </div>
            ) : (
              <div className="colab-inset-strip" style={{ fontSize: 11.5 }}>
                <span className="colab-mono">
                  {runtime.drive_mounted
                    ? `✓ Drive 缓存：${runtime.drive_cache_path || '/content/drive/MyDrive/astrorder-models'} (${(runtime.drive_cache_size_gb || 0).toFixed(1)} GB)`
                    : 'Drive 模型缓存未挂载'}
                </span>
                <button
                  type="button"
                  className="colab-btn colab-btn--sm"
                  onClick={() => void handleMountDrive()}
                  disabled={mountingDrive}
                >
                  <CloudDriveIcon size={12} />
                  <span>{mountingDrive ? '挂载中…' : runtime.drive_mounted ? '刷新缓存' : '挂载 Drive'}</span>
                </button>
              </div>
            )}

            {/* Quick remote exec */}
            <div style={{ display: 'flex', gap: 6 }}>
              <TextInput
                size="xs"
                style={{ flex: 1 }}
                value={quickCode}
                onChange={(e) => setQuickCode(e.currentTarget.value)}
                placeholder="输入 Python 或 !nvidia-smi..."
                styles={{ input: { fontFamily: 'var(--cb-mono)', fontSize: 11.5 } }}
                onKeyDown={(e) => {
                  if (e.key === 'Enter') void handleRunQuickCode()
                }}
              />
              <button
                type="button"
                className="colab-btn colab-btn--primary colab-btn--sm"
                onClick={() => void handleRunQuickCode()}
                disabled={runningCode}
              >
                <TerminalIcon size={12} />
                <span>{runningCode ? '执行中' : '执行'}</span>
              </button>
            </div>
          </>
        ) : (
          <div className="colab-inset-strip" style={{ flexDirection: 'column', alignItems: 'flex-start' }}>
            <div style={{ display: 'flex', alignItems: 'center', justifyContent: 'space-between', width: '100%' }}>
              <span style={{ fontWeight: 600, fontSize: 12.5 }}>
                {overview.active_queued > 0 ? `正在排队抢卡 (${overview.active_queued})` : '当前无活跃 GPU（0 消耗）'}
              </span>
              {overview.quota && (
                <span className="colab-chip">剩 {overview.quota.current_balance.toFixed(1)} CU</span>
              )}
            </div>
            <Text size="xs" c="dimmed">
              在对话中直接要求 Agent 抢卡运行 MiniMax H3 或小模型，或前往算力台创建抢卡队列。
            </Text>
          </div>
        )}

        {/* Compact Dark Log Terminal */}
        <div className="colab-terminal" style={{ maxHeight: 220 }}>
          {execOutput ? (
            <div>{execOutput}</div>
          ) : activeJob?.logs && activeJob.logs.length > 0 ? (
            activeJob.logs.slice(-14).map((l, idx) => (
              <div key={idx}>
                <span className="colab-log-ts">[{l.timestamp}]</span>
                <span className={`colab-log-${l.level}`}>{l.text}</span>
              </div>
            ))
          ) : (
            <div style={{ color: '#94a3b8' }}>[Colab] 等待远程 GPU 执行日志…</div>
          )}
        </div>

        {/* Recent Synced Artifact */}
        {recentArtifact && (
          <div className="colab-card" style={{ padding: 12 }}>
            <Text size="xs" fw={600} mb={6}>最近回传产物</Text>
            <div className="colab-mono" style={{ fontSize: 12, fontWeight: 600 }}>
              {recentArtifact.workspace_path.split(/[\\/]/).pop()}
            </div>
            <Text size="xs" c="dimmed" mt={2} className="colab-mono">
              {formatBytes(recentArtifact.size_bytes)} · 已同步工作区
            </Text>
            <div style={{ display: 'flex', gap: 8, marginTop: 10 }}>
              {session && (
                <button
                  type="button"
                  className="colab-btn colab-btn--primary colab-btn--sm"
                  style={{ flex: 1 }}
                  onClick={() => ctx.api.quoteToComposer(session, `@${recentArtifact.workspace_path}`)}
                >
                  引用到输入框
                </button>
              )}
              <button
                type="button"
                className="colab-btn colab-btn--sm"
                style={{ flex: 1 }}
                onClick={() => ctx.api.navigate('/colab-compute')}
              >
                在算力台查看
              </button>
            </div>
          </div>
        )}
      </div>

      <Modal
        opened={confirmStopOpen}
        onClose={() => {
          if (!stopping) setConfirmStopOpen(false)
        }}
        centered
        size="sm"
        title={<span style={{ fontWeight: 650, fontSize: 14 }}>确认立即释放该 GPU 实例？</span>}
      >
        <Stack gap={12}>
          {runtime && (
            <div className="colab-inset-strip" style={{ flexDirection: 'column', alignItems: 'flex-start', gap: 4 }}>
              <Text size="xs" fw={600}>
                {runtime.telemetry?.gpu_name || `${runtime.accelerator} (${runtime.variant})`}
              </Text>
              <Text size="xs" c="dimmed" className="colab-mono">
                {runtime.endpoint}
              </Text>
            </div>
          )}
          <Text size="xs" c="dimmed">
            释放后该云端 GPU 实例会立即销毁且不可恢复；正在运行的下载或推理任务会被中断。
          </Text>
          <div style={{ display: 'flex', justifyContent: 'flex-end', gap: 8 }}>
            <button
              type="button"
              className="colab-btn colab-btn--sm"
              onClick={() => setConfirmStopOpen(false)}
              disabled={stopping}
            >
              取消
            </button>
            <button
              type="button"
              className="colab-btn colab-btn--danger colab-btn--sm"
              onClick={async () => {
                await handleStop()
                setConfirmStopOpen(false)
              }}
              disabled={stopping}
            >
              <PowerStopIcon size={13} />
              <span>{stopping ? '正在释放…' : '确认立即释放'}</span>
            </button>
          </div>
        </Stack>
      </Modal>
    </div>
  )
}
