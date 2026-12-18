import { useCallback, useEffect, useMemo, useRef, useState } from 'react'
import { useInRouterContext, useLocation, useSearchParams } from 'react-router-dom'
import { Loader, Modal, SegmentedControl, Stack, Text } from '@mantine/core'
import type { AstrorderPluginContext } from '@astrorder/sdk'
import type { ColabApiClient } from './api'
import { ColabAuthSettings } from './ColabAuthSettings'
import { EditQueuedJobModal } from './EditQueuedJobModal'
import { HandoffRuntimeModal } from './HandoffRuntimeModal'
import {
  CloudDriveIcon,
  ExternalLinkIcon,
  GpuChipIcon,
  PlayIcon,
  PlusIcon,
  PowerStopIcon,
  RefreshIcon,
  RelaySwapIcon,
  ShieldIcon,
  TerminalIcon,
} from './icons'
import { NewJobDrawer } from './NewJobDrawer'
import type { ComputeJob, DrivePreauthStatus, OverviewResponse, RuntimeInstance } from './types'

function isDrivePreauthActive(st?: DrivePreauthStatus | null): boolean {
  return Boolean(
    st && (st.state === 'allocating' || st.state === 'mounting' || st.state === 'waiting_consent' || st.state === 'releasing'),
  )
}

type ConfirmAction =
  | { kind: 'unassign_one'; runtime: RuntimeInstance }
  | { kind: 'unassign_all'; runtimes: RuntimeInstance[] }
  | { kind: 'cancel_job'; job: ComputeJob }

interface ColabDashboardPageProps {
  ctx: AstrorderPluginContext
  api: ColabApiClient
}

function formatDurationSince(iso?: string): string {
  if (!iso) return '--:--:--'
  const ts = Date.parse(iso)
  if (Number.isNaN(ts)) return '--:--:--'
  const sec = Math.max(0, Math.floor((Date.now() - ts) / 1000))
  const h = String(Math.floor(sec / 3600)).padStart(2, '0')
  const m = String(Math.floor((sec % 3600) / 60)).padStart(2, '0')
  const s = String(sec % 60).padStart(2, '0')
  return `${h}:${m}:${s}`
}

function formatBytes(bytes: number): string {
  if (bytes < 1024) return `${bytes} B`
  if (bytes < 1024 * 1024) return `${(bytes / 1024).toFixed(1)} KB`
  return `${(bytes / (1024 * 1024)).toFixed(1)} MB`
}

function formatRelativeAge(iso?: string): string {
  if (!iso) return ''
  const ts = Date.parse(iso)
  if (Number.isNaN(ts)) return ''
  const sec = Math.max(0, Math.floor((Date.now() - ts) / 1000))
  if (sec < 60) return `${sec}s 前`
  const min = Math.floor(sec / 60)
  if (min < 60) return `${min}m 前`
  return `${Math.floor(min / 60)}h 前`
}

function formatRetryCountdown(iso?: string): string {
  if (!iso) return ''
  const ts = Date.parse(iso)
  if (Number.isNaN(ts)) return ''
  const sec = Math.max(0, Math.ceil((ts - Date.now()) / 1000))
  const m = String(Math.floor(sec / 60)).padStart(2, '0')
  const s = String(sec % 60).padStart(2, '0')
  return `${m}:${s}`
}

function formatQueueWaitBadge(job: ComputeJob): { label: string; title: string; urgent: boolean; infinite: boolean } {
  const maxMin = job.max_wait_minutes ?? 0
  if (maxMin <= 0) {
    return {
      label: '持续抢卡',
      title: '已设为持续抢卡（不自动超时），点击「调整」可修改策略',
      urgent: false,
      infinite: true,
    }
  }
  const createdMs = job.created_at ? Date.parse(job.created_at) : Number.NaN
  if (Number.isNaN(createdMs)) {
    return {
      label: `限 ${maxMin}m`,
      title: `最长排队 ${maxMin} 分钟，点击「调整」可延长或改为持续抢卡`,
      urgent: false,
      infinite: false,
    }
  }
  const deadlineMs = createdMs + maxMin * 60000
  const remainMin = Math.ceil((deadlineMs - Date.now()) / 60000)
  const d = new Date(deadlineMs)
  const hh = String(d.getHours()).padStart(2, '0')
  const mm = String(d.getMinutes()).padStart(2, '0')
  const dayPrefix = d.getDate() !== new Date().getDate() ? '明天 ' : ''
  const clockText = `${dayPrefix}${hh}:${mm}`
  if (remainMin <= 0) {
    return {
      label: '即将超时',
      title: `已达到 ${maxMin} 分钟上限（原定 ${clockText} 截止），点击「调整」可立即延长或改为持续抢卡`,
      urgent: true,
      infinite: false,
    }
  }
  const h = Math.floor(remainMin / 60)
  const m = remainMin % 60
  const remainText = h > 0 ? (m > 0 ? `剩 ${h}h${m}m` : `剩 ${h}h`) : `剩 ${m}m`
  return {
    label: remainText,
    title: `最长排队 ${maxMin} 分钟 · 预计 ${clockText} 截止（点击「调整」可延长或改为持续抢卡）`,
    urgent: remainMin <= 45,
    infinite: false,
  }
}

interface ColabRouteQuery {
  enabled: boolean
  searchParams: URLSearchParams
  patchParams: (patch: Record<string, string | null | undefined>) => void
}

const COLAB_DISABLED_QUERY: ColabRouteQuery = {
  enabled: false,
  searchParams: new URLSearchParams(),
  patchParams: () => {},
}

function ColabRouterBoundDashboard(props: ColabDashboardPageProps) {
  const location = useLocation()
  const [searchParams, setSearchParams] = useSearchParams()
  const enabled =
    location.pathname === '/colab-compute' ||
    location.pathname.startsWith('/colab-compute/') ||
    location.pathname === '/mobile/colab-compute' ||
    location.pathname.startsWith('/mobile/colab-compute/')
  const patchParams = useCallback(
    (patch: Record<string, string | null | undefined>) => {
      if (!enabled) return
      setSearchParams(
        (prev) => {
          const next = new URLSearchParams(prev)
          let changed = false
          for (const [k, v] of Object.entries(patch)) {
            const clean = v == null ? '' : v.trim()
            const cur = next.get(k)
            if (!clean) {
              if (cur !== null) {
                next.delete(k)
                changed = true
              }
            } else if (cur !== clean) {
              next.set(k, clean)
              changed = true
            }
          }
          return changed ? next : prev
        },
        { replace: true },
      )
    },
    [enabled, setSearchParams],
  )
  const routeQuery = useMemo<ColabRouteQuery>(
    () => ({ enabled, searchParams: enabled ? searchParams : COLAB_DISABLED_QUERY.searchParams, patchParams }),
    [enabled, patchParams, searchParams],
  )
  return <ColabDashboardPageContent {...props} routeQuery={routeQuery} />
}

export function ColabDashboardPage(props: ColabDashboardPageProps) {
  const inRouter = useInRouterContext()
  if (!inRouter) {
    return <ColabDashboardPageContent {...props} routeQuery={COLAB_DISABLED_QUERY} />
  }
  return <ColabRouterBoundDashboard {...props} />
}

function ColabDashboardPageContent({
  ctx,
  api,
  routeQuery,
}: ColabDashboardPageProps & { routeQuery: ColabRouteQuery }) {
  const [overview, setOverview] = useState<OverviewResponse | null>(null)
  const [loading, setLoading] = useState(true)
  const [refreshing, setRefreshing] = useState(false)
  const [showSettingsView, setShowSettingsViewState] = useState(
    () => routeQuery.searchParams.get('view') === 'settings',
  )
  const [drawerOpen, setDrawerOpen] = useState(false)
  const [jobTab, setJobTabState] = useState<'active' | 'completed' | 'stopped'>(() => {
    const t = routeQuery.searchParams.get('tab')
    return t === 'completed' || t === 'stopped' ? t : 'active'
  })
  const [selectedJobId, setSelectedJobIdState] = useState<string>(
    () => routeQuery.searchParams.get('job') || '',
  )
  const showSettingsViewRef = useRef(showSettingsView)
  showSettingsViewRef.current = showSettingsView
  const setShowSettingsView = useCallback(
    (next: boolean | ((prev: boolean) => boolean)) => {
      const resolved = typeof next === 'function' ? next(showSettingsViewRef.current) : next
      showSettingsViewRef.current = resolved
      setShowSettingsViewState(resolved)
      routeQuery.patchParams({ view: resolved ? 'settings' : null })
    },
    [routeQuery],
  )
  const setJobTab = useCallback(
    (next: 'active' | 'completed' | 'stopped') => {
      setJobTabState(next)
      routeQuery.patchParams({ tab: next === 'active' ? null : next })
    },
    [routeQuery],
  )
  const setSelectedJobId = useCallback(
    (next: string) => {
      setSelectedJobIdState(next)
      routeQuery.patchParams({ job: next || null })
    },
    [routeQuery],
  )
  const [busyEndpoint, setBusyEndpoint] = useState<string>('')
  const [confirmAction, setConfirmAction] = useState<ConfirmAction | null>(null)
  const [confirmBusy, setConfirmBusy] = useState(false)
  const [handoffRuntime, setHandoffRuntime] = useState<RuntimeInstance | null>(null)
  const [editingJob, setEditingJob] = useState<ComputeJob | null>(null)
  const [startingPreauth, setStartingPreauth] = useState(false)
  const [cancelingPreauth, setCancelingPreauth] = useState(false)
  const [dismissedPreauthId, setDismissedPreauthId] = useState<string>('')
  const notifiedDriveAuthRef = useRef<Set<string>>(new Set())
  const prevPreauthStateRef = useRef<string>('idle')
  const [, setTick] = useState(0)

  const loadOverview = useCallback(
    async (liveRefresh = false) => {
      if (liveRefresh) setRefreshing(true)
      try {
        const data = liveRefresh ? await api.refresh() : await api.getOverview(false)
        setOverview(data)
        if (!selectedJobId && data.jobs.length > 0) {
          setSelectedJobIdState(data.jobs[0].id)
        }
      } catch (err) {
        if (liveRefresh) {
          ctx.api.notify({
            title: '刷新 Colab 状态失败',
            message: err instanceof Error ? err.message : String(err),
            color: 'red',
          })
        }
      } finally {
        setLoading(false)
        setRefreshing(false)
      }
    },
    [api, ctx, selectedJobId],
  )

  useEffect(() => {
    void loadOverview(false)
    void loadOverview(true)
  }, []) // eslint-disable-line react-hooks/exhaustive-deps

  const drivePreauthActive = isDrivePreauthActive(overview?.drive_preauth)

  // Gentle UI polling while page is mounted (2s during Drive pre-auth, 8s normally) + 1s local countdown tick
  useEffect(() => {
    const poll = window.setInterval(() => {
      void loadOverview(false)
    }, drivePreauthActive ? 2000 : 8000)
    const clock = window.setInterval(() => {
      setTick((t) => (t + 1) % 1000000)
    }, 1000)
    return () => {
      window.clearInterval(poll)
      window.clearInterval(clock)
    }
  }, [loadOverview, drivePreauthActive])

  useEffect(() => {
    const dp = overview?.drive_preauth
    const curState = dp?.state || 'idle'
    const prevState = prevPreauthStateRef.current
    prevPreauthStateRef.current = curState
    if (prevState === curState || prevState === 'idle') return
    if (curState === 'completed') {
      ctx.api.notify({
        title: 'Google Drive 预授权已完成',
        message: dp?.stage_label || '缓存目录校验通过，后续抢卡任务将自动静默挂载。',
        color: 'teal',
      })
    } else if (curState === 'failed') {
      ctx.api.notify({
        title: 'Google Drive 预授权失败',
        message: dp?.error || dp?.stage_label || '请重试。',
        color: 'red',
      })
    }
  }, [overview?.drive_preauth, ctx.api])

  const filteredJobs = useMemo(() => {
    const all = overview?.jobs || []
    return all.filter((j) => {
      if (jobTab === 'active') {
        return j.state === 'queued' || j.state === 'acquiring' || j.state === 'running' || j.state === 'syncing'
      }
      if (jobTab === 'completed') {
        return j.state === 'completed'
      }
      return j.state === 'failed' || j.state === 'canceled' || j.state === 'circuit_broken'
    })
  }, [overview?.jobs, jobTab])

  const selectedJob: ComputeJob | null = useMemo(() => {
    const all = overview?.jobs || []
    return all.find((j) => j.id === selectedJobId) || all[0] || null
  }, [overview?.jobs, selectedJobId])

  const activeJobsCount = useMemo(
    () =>
      (overview?.jobs || []).filter(
        (j) => j.state === 'queued' || j.state === 'acquiring' || j.state === 'running' || j.state === 'syncing',
      ).length,
    [overview?.jobs],
  )
  const completedJobsCount = useMemo(
    () => (overview?.jobs || []).filter((j) => j.state === 'completed').length,
    [overview?.jobs],
  )
  const stoppedJobsCount = useMemo(
    () =>
      (overview?.jobs || []).filter(
        (j) => j.state === 'failed' || j.state === 'canceled' || j.state === 'circuit_broken',
      ).length,
    [overview?.jobs],
  )

  useEffect(() => {
    const rts = overview?.runtimes || []
    for (const rt of rts) {
      if (!rt.drive_auth_url) continue
      const key = `${rt.endpoint}::${rt.drive_auth_url}`
      if (notifiedDriveAuthRef.current.has(key)) continue
      notifiedDriveAuthRef.current.add(key)
      ctx.api.notify({
        title: `Google Drive 挂载待授权（${rt.accelerator}）`,
        message: `实例 ${rt.endpoint} 需在浏览器点一次「允许」，点完后星序将在 3 秒内自动继续挂载。`,
        color: 'orange',
      })
    }
  }, [overview?.runtimes, ctx.api])

  const handleConfirmSubmit = async () => {
    if (!confirmAction) return
    setConfirmBusy(true)
    try {
      if (confirmAction.kind === 'unassign_one') {
        await handleUnassign(confirmAction.runtime.endpoint)
      } else if (confirmAction.kind === 'unassign_all') {
        await handleUnassignAll()
      } else if (confirmAction.kind === 'cancel_job') {
        await handleCancelJob(confirmAction.job.id)
      }
      setConfirmAction(null)
    } finally {
      setConfirmBusy(false)
    }
  }

  const handleUnassign = async (endpoint: string) => {
    setBusyEndpoint(endpoint)
    try {
      await api.unassignRuntime(endpoint)
      ctx.api.notify({
        title: '已释放 GPU 实例',
        message: `实例 ${endpoint} 已停止计费。`,
        color: 'teal',
      })
      await loadOverview(true)
    } catch (err) {
      ctx.api.notify({
        title: '释放实例失败',
        message: err instanceof Error ? err.message : String(err),
        color: 'red',
      })
    } finally {
      setBusyEndpoint('')
    }
  }

  const handleUnassignAll = async () => {
    setBusyEndpoint('__all__')
    try {
      const res = await api.unassignAll()
      ctx.api.notify({
        title: `已释放 ${res.released} 台 GPU 实例`,
        message: res.errors?.length ? res.errors.join('；') : '所有活跃实例均已安全停机止损。',
        color: res.ok ? 'teal' : 'yellow',
      })
      await loadOverview(true)
    } catch (err) {
      ctx.api.notify({
        title: '批量释放失败',
        message: err instanceof Error ? err.message : String(err),
        color: 'red',
      })
    } finally {
      setBusyEndpoint('')
    }
  }

  const handleToggleRuntimeGuard = async (rt: RuntimeInstance) => {
    setBusyEndpoint(rt.endpoint)
    const nextMin = rt.auto_guard_enabled ? 0 : 60
    try {
      await api.setRuntimeGuard(rt.endpoint, nextMin)
      await loadOverview(false)
      ctx.api.notify({
        title: nextMin === 0 ? '已关闭空载自动释放' : `已开启空载 ${nextMin}m 自动释放`,
        message:
          nextMin === 0
            ? `${rt.endpoint} 将保持后台保活，不会因空载被自动释放。`
            : `${rt.endpoint} 连续空载超过 ${nextMin} 分钟后将自动释放止损。`,
        color: nextMin === 0 ? 'teal' : 'indigo',
      })
    } catch (err) {
      ctx.api.notify({
        title: '更新自动释放策略失败',
        message: err instanceof Error ? err.message : String(err),
        color: 'red',
      })
    } finally {
      setBusyEndpoint('')
    }
  }

  const handleMountDrive = async (endpoint: string) => {
    setBusyEndpoint(endpoint)
    try {
      const res = await api.mountDrive(endpoint, overview?.settings?.drive_cache_dir)
      await loadOverview(false)
      ctx.api.notify({
        title: 'Google Drive 模型缓存已挂载',
        message: `${res.cache_path}（已缓存 ${res.total_size_gb.toFixed(2)} GB），HF/Torch/ModelScope 与 /content/models 已自动接管。`,
        color: 'teal',
      })
    } catch (err) {
      ctx.api.notify({
        title: '挂载 Google Drive 失败',
        message: err instanceof Error ? err.message : String(err),
        color: 'red',
      })
    } finally {
      setBusyEndpoint('')
    }
  }

  const handleContinueDriveAuth = async (endpoint: string) => {
    try {
      await api.confirmDriveAuth(endpoint)
      ctx.api.notify({
        title: '已继续完成 Drive 挂载',
        message: '正在向 Colab 实例下发持久化凭据并接管模型缓存目录…',
        color: 'indigo',
      })
      window.setTimeout(() => void loadOverview(false), 1500)
    } catch (err) {
      ctx.api.notify({
        title: '继续挂载失败',
        message: err instanceof Error ? err.message : String(err),
        color: 'red',
      })
    }
  }

  const handleStartDrivePreauth = async () => {
    setStartingPreauth(true)
    try {
      const st = await api.preauthDrive({ drive_cache_dir: overview?.settings?.drive_cache_dir })
      setDismissedPreauthId('')
      await loadOverview(false)
      ctx.api.notify({
        title: '已启动 Google Drive 挂载预授权',
        message: st.stage_label || '自动复用空闲实例或分配低功耗 CPU 临时实例进行验证，完成后自动释放。',
        color: 'indigo',
      })
    } catch (err) {
      ctx.api.notify({
        title: '启动 Drive 预授权失败',
        message: err instanceof Error ? err.message : String(err),
        color: 'red',
      })
    } finally {
      setStartingPreauth(false)
    }
  }

  const handleCancelDrivePreauth = async () => {
    setCancelingPreauth(true)
    try {
      await api.cancelDrivePreauth()
      await loadOverview(false)
      ctx.api.notify({
        title: '已取消 Drive 预授权',
        message: '如分配了临时实例，已同步自动释放。',
        color: 'gray',
      })
    } catch (err) {
      ctx.api.notify({
        title: '取消预授权失败',
        message: err instanceof Error ? err.message : String(err),
        color: 'red',
      })
    } finally {
      setCancelingPreauth(false)
    }
  }

  const handleToggleRelayProtect = async (rt: RuntimeInstance) => {
    const nextProtected = !rt.relay_protected
    setBusyEndpoint(rt.endpoint)
    try {
      await api.setRuntimeRelayProtect(rt.endpoint, nextProtected)
      await loadOverview(false)
      ctx.api.notify({
        title: nextProtected ? '已开启多 Bot 接力防误关保护' : '已关闭防 Bot 误关保护',
        message: nextProtected
          ? `${rt.accelerator} (${rt.endpoint}) 将拦截 Bot 自行调用 stop 关机，仅允许你在算力台手动释放。`
          : `已允许当前任务 Bot 在完成后自行调用 stop 释放 ${rt.accelerator}。`,
        color: nextProtected ? 'teal' : 'gray',
      })
    } catch (err) {
      ctx.api.notify({
        title: '更新防误关保护失败',
        message: err instanceof Error ? err.message : String(err),
        color: 'red',
      })
    } finally {
      setBusyEndpoint('')
    }
  }

  const handleFallbackJob = async (jobId: string) => {
    try {
      await api.fallbackJob(jobId)
      await loadOverview(false)
      ctx.api.notify({ title: '已触发优先降级', message: '队列任务已切至下一优先卡型并立即尝试。', color: 'indigo' })
    } catch (err) {
      ctx.api.notify({
        title: '降级操作失败',
        message: err instanceof Error ? err.message : String(err),
        color: 'red',
      })
    }
  }

  const handleCancelJob = async (jobId: string) => {
    try {
      await api.cancelJob(jobId, true)
      await loadOverview(false)
      ctx.api.notify({ title: '任务已取消', message: '如已分配实例，已同步释放止损。', color: 'gray' })
    } catch (err) {
      ctx.api.notify({
        title: '取消任务失败',
        message: err instanceof Error ? err.message : String(err),
        color: 'red',
      })
    }
  }

  const handleRequeueJob = async (job: ComputeJob) => {
    if (job.mode === 'agent_managed' && !job.target_bot_id && !job.session_id) {
      setDrawerOpen(true)
      ctx.api.notify({
        title: '请先选择接收任务的专业 Bot 或会话',
        message: '该历史任务未绑定接管目标，请在右侧抽屉选择 Bot 后重新提交。',
        color: 'indigo',
      })
      return
    }
    try {
      const created = await api.createJob({
        title: job.title,
        mode: job.mode,
        template: job.template,
        gpu_priority: job.gpu_priority,
        high_mem: job.high_mem,
        mount_drive: job.mount_drive,
        drive_cache_dir: job.drive_cache_dir,
        prompt: job.prompt,
        script: job.script,
        artifact_paths: job.artifact_paths,
        output_dir: job.output_dir,
        workspace: job.workspace,
        connection_id: job.connection_id,
        target_bot_id: job.target_bot_id,
        agent_id: job.target_bot_id ? undefined : job.agent_id,
        session_id: job.target_bot_id ? undefined : job.session_id,
        max_wait_minutes: 0,
        off_peak_only: job.off_peak_only,
        auto_stop_on_complete: false,
        relay_protected: true,
        idle_release_minutes: settings?.idle_release_minutes ?? 0,
        notify_session: job.notify_session,
      })
      setSelectedJobId(created.id)
      setJobTab('active')
      await loadOverview(false)
      ctx.api.notify({
        title: '已重新加入跨天持续抢卡队列',
        message: `优先链：${created.gpu_priority.join(' → ')}`,
        color: 'teal',
      })
    } catch (err) {
      ctx.api.notify({
        title: '重新入队失败',
        message: err instanceof Error ? err.message : String(err),
        color: 'red',
      })
    }
  }

  const handleCopyLogs = async () => {
    if (!selectedJob?.logs?.length) return
    const text = selectedJob.logs.map((l) => `[${l.timestamp}] ${l.text}`).join('\n')
    try {
      await navigator.clipboard.writeText(text)
      ctx.api.notify({ title: '已复制执行日志', message: `共 ${selectedJob.logs.length} 行。`, color: 'teal' })
    } catch {
      ctx.api.notify({ title: '复制失败', message: '浏览器剪贴板不可用。', color: 'yellow' })
    }
  }

  if (loading && !overview) {
    return (
      <div className="colab-workbench colab-workbench--loading">
        <Loader size="sm" color="violet" />
        <Text size="xs" c="dimmed">正在加载 Colab 算力台…</Text>
      </div>
    )
  }

  const account = overview?.account
  const quota = overview?.quota
  const runtimes = overview?.runtimes || []
  const settings = overview?.settings
  const drivePreauth = overview?.drive_preauth
  const showPreauthBanner = Boolean(
    drivePreauth &&
      drivePreauth.state !== 'idle' &&
      (isDrivePreauthActive(drivePreauth) || (drivePreauth.id && drivePreauth.id !== dismissedPreauthId)),
  )
  const nextRetryJob = (overview?.jobs || []).find((j) => j.state === 'queued' && j.next_retry_at)
  const retryCountdown = formatRetryCountdown(nextRetryJob?.next_retry_at)

  return (
    <div className="colab-workbench">
      {/* Page Header Bar */}
      <header className="colab-header">
        <div className="colab-header-inner">
          <div className="colab-header-left">
            <h1 className="colab-title">Colab 算力台</h1>
            {quota?.subscription_tier && (
              <span className="colab-chip">
                {quota.subscription_tier}
              </span>
            )}
            <span style={{ display: 'inline-flex', alignItems: 'center', gap: 6, fontSize: 12.5, color: 'var(--cb-ink-secondary)' }}>
              <span
                className={`colab-status-dot ${
                  account?.connected ? 'colab-status-dot--green' : 'colab-status-dot--muted'
                }`}
              />
              {account?.connected
                ? `已连接 · ${account.email || account.masked_email || 'Google 账号'}`
                : '未绑定 Google 账号'}
            </span>
          </div>

          <div style={{ display: 'flex', alignItems: 'center', gap: 8, flexWrap: 'wrap' }}>
            {account?.connected && (
              <button
                type="button"
                className="colab-btn"
                onClick={() => setShowSettingsView((v) => !v)}
              >
                <ShieldIcon size={14} />
                <span>{showSettingsView ? '返回算力大盘' : '账号与缓存设置'}</span>
              </button>
            )}
            <button
              type="button"
              className="colab-btn"
              onClick={() => void loadOverview(true)}
              disabled={refreshing}
              title="从 Google Colab 同步实时余额与活跃实例"
            >
              <RefreshIcon size={14} />
              <span>{refreshing ? '同步中' : '刷新'}</span>
            </button>
            <button
              type="button"
              className="colab-btn colab-btn--primary"
              onClick={() => {
                if (!account?.connected) {
                  setShowSettingsView(true)
                  ctx.api.notify({
                    title: '请先绑定 Google 账号',
                    message: '点击「一键登录 Google 账号」完成绑定后即可自动抢卡运行 MiniMax H3 与小模型。',
                    color: 'indigo',
                  })
                  return
                }
                setDrawerOpen(true)
              }}
            >
              <PlusIcon size={14} />
              <span>新建 Agent 算力任务</span>
            </button>
          </div>
        </div>
      </header>

      <div className="colab-scroll">
        <div className="colab-container">
          {showSettingsView || !account?.connected ? (
            <ColabAuthSettings
              ctx={ctx}
              api={api}
              overview={overview}
              onUpdated={(next) => {
                const wasConnected = Boolean(overview?.account?.connected)
                setOverview(next)
                if (!wasConnected && next.account.connected) {
                  setShowSettingsView(false)
                }
              }}
            />
          ) : (
            <>
              {/* Top 4-column KPI strip */}
              <section className="colab-kpi-grid" aria-label="核心算力指标">
                <div className="colab-card colab-kpi-card">
                  <div className="colab-kpi-top">
                    <span>剩余 Compute Units</span>
                    <GpuChipIcon size={15} color="#868e96" />
                  </div>
                  <div className="colab-kpi-value">
                    {quota ? `${quota.current_balance.toLocaleString('en-US', { maximumFractionDigits: 1 })} CU` : '-- CU'}
                  </div>
                  <div className="colab-kpi-sub">
                    实时同步 Google Colab 账号算力余额
                  </div>
                </div>

                <div className="colab-card colab-kpi-card">
                  <div className="colab-kpi-top">
                    <span>当前消耗速率</span>
                    <RefreshIcon size={14} color="#4f46e5" />
                  </div>
                  <div className="colab-kpi-value">
                    {quota ? `${quota.consumption_rate_hourly.toFixed(2)} CU/h` : '0.00 CU/h'}
                  </div>
                  <div className="colab-kpi-sub">
                    活跃 GPU: {runtimes.length} 台
                    {quota && quota.estimated_hours_left && quota.estimated_hours_left > 0
                      ? ` · 按当前速率约可用 ${Math.round(quota.estimated_hours_left)} 小时`
                      : ' · 待机状态不扣费'}
                  </div>
                </div>

                <div className="colab-card colab-kpi-card">
                  <div className="colab-kpi-top">
                    <span>智能抢卡队列</span>
                    <span
                      className={`colab-status-dot ${
                        (overview?.active_queued || 0) > 0
                          ? 'colab-status-dot--amber colab-pill-pulse'
                          : 'colab-status-dot--indigo'
                      }`}
                    />
                  </div>
                  <div className="colab-kpi-value">
                    {overview?.active_queued || 0} 排队中
                  </div>
                  <div className="colab-kpi-sub">
                    {retryCountdown
                      ? `温和退避模式 · 下次探测 ${retryCountdown} · 防风控守护正常`
                      : `指数退避 + 抖动 (${settings?.base_backoff_sec || 30}s → ${settings?.max_backoff_sec || 300}s)`}
                  </div>
                </div>

                <div className="colab-card colab-kpi-card">
                  <div className="colab-kpi-top">
                    <span>Google Drive 模型缓存</span>
                    <button
                      type="button"
                      className={`colab-btn colab-btn--sm ${!account?.drive_verified_at && !runtimes.some((r) => r.drive_mounted) && !drivePreauthActive ? 'colab-btn--primary' : ''}`}
                      style={{ height: 24, padding: '0 8px', fontSize: 11 }}
                      onClick={() => void handleStartDrivePreauth()}
                      disabled={startingPreauth || drivePreauthActive}
                      aria-busy={startingPreauth || drivePreauthActive}
                      title="自动复用空闲实例或拉起低功耗 CPU 临时实例完成 Google Drive 首次授权并在完成后自动释放"
                    >
                      <CloudDriveIcon size={12} />
                      <span>
                        {drivePreauthActive
                          ? '预授权中…'
                          : startingPreauth
                            ? '启动中…'
                            : account?.drive_verified_at
                              ? '重新预授权'
                              : '一键预授权'}
                      </span>
                    </button>
                  </div>
                  {(() => {
                    const mountedRt = runtimes.find((r) => r.drive_mounted)
                    const pendingAuthRt = runtimes.find((r) => r.drive_auth_url)
                    if (drivePreauthActive && drivePreauth) {
                      return (
                        <>
                          <div
                            className="colab-kpi-value"
                            style={{ color: drivePreauth.state === 'waiting_consent' ? 'var(--cb-amber)' : 'var(--cb-accent)' }}
                          >
                            {drivePreauth.state === 'waiting_consent' ? '待浏览器批准' : '预授权校验中'}
                          </div>
                          <div className="colab-kpi-sub" title={drivePreauth.stage_label}>
                            {drivePreauth.stage_label || '正在验证 Google Drive 挂载…'}
                          </div>
                        </>
                      )
                    }
                    if (pendingAuthRt) {
                      return (
                        <>
                          <div className="colab-kpi-value" style={{ color: 'var(--cb-amber)' }}>待首次批准</div>
                          <div className="colab-kpi-sub">
                            点击下方「打开 Drive 授权页」点一次允许，以后永久自动挂载
                          </div>
                        </>
                      )
                    }
                    if (mountedRt) {
                      const modelsSummary = mountedRt.drive_cached_models?.length
                        ? mountedRt.drive_cached_models.map((m) => `${m.name} (${m.size_gb}GB)`).join(' · ')
                        : `${mountedRt.drive_cache_path || settings?.drive_cache_dir}`
                      return (
                        <>
                          <div className="colab-kpi-value">
                            已挂载{mountedRt.drive_cache_size_gb ? ` · ${mountedRt.drive_cache_size_gb.toFixed(1)} GB` : ''}
                          </div>
                          <div className="colab-kpi-sub colab-mono" title={modelsSummary}>
                            {modelsSummary}
                          </div>
                        </>
                      )
                    }
                    if (account?.drive_verified_at) {
                      return (
                        <>
                          <div className="colab-kpi-value" style={{ color: 'var(--cb-green)' }}>已预授权就绪</div>
                          <div className="colab-kpi-sub colab-mono" title={account.drive_cache_path || settings?.drive_cache_dir}>
                            {account.drive_cache_path || settings?.drive_cache_dir || '/MyDrive/astrorder-models'} · 后续静默挂载
                          </div>
                        </>
                      )
                    }
                    return (
                      <>
                        <div className="colab-kpi-value" style={{ color: 'var(--cb-amber)' }}>待预授权验证</div>
                        <div className="colab-kpi-sub" title="新账号建议先点右上角一键预授权，自动用低功耗设备验证后即刻释放">
                          新账号点「一键预授权」免等正式任务才发现挂载异常
                        </div>
                      </>
                    )
                  })()}
                </div>
              </section>

              {/* Active or Recently Finished Drive Pre-Authorization Status Strip */}
              {showPreauthBanner && drivePreauth && (
                <div
                  role={
                    drivePreauth.state === 'waiting_consent' || drivePreauth.state === 'failed'
                      ? 'alert'
                      : drivePreauth.state === 'completed' || drivePreauth.state === 'canceled'
                        ? 'status'
                        : undefined
                  }
                  className="colab-inset-strip"
                  style={{
                    borderColor:
                      drivePreauth.state === 'waiting_consent'
                        ? 'rgba(180, 83, 9, 0.45)'
                        : drivePreauth.state === 'failed'
                          ? 'var(--cb-crimson-border)'
                          : drivePreauth.state === 'completed'
                            ? 'rgba(21, 128, 61, 0.35)'
                            : 'var(--cb-accent-border)',
                    background:
                      drivePreauth.state === 'waiting_consent'
                        ? 'rgba(245, 158, 11, 0.08)'
                        : drivePreauth.state === 'failed'
                          ? 'var(--cb-crimson-tint)'
                          : drivePreauth.state === 'completed'
                            ? 'rgba(21, 128, 61, 0.06)'
                            : 'var(--cb-accent-tint)',
                  }}
                >
                  <div style={{ display: 'flex', alignItems: 'center', gap: 10, flexWrap: 'wrap', minWidth: 0, flex: 1 }}>
                    <span
                      aria-hidden="true"
                      className={`colab-status-dot ${
                        drivePreauth.state === 'completed'
                          ? 'colab-status-dot--green'
                          : drivePreauth.state === 'failed'
                            ? 'colab-status-dot--crimson'
                            : drivePreauth.state === 'waiting_consent'
                              ? 'colab-status-dot--amber colab-pill-pulse'
                              : drivePreauth.state === 'canceled'
                                ? 'colab-status-dot--muted'
                                : 'colab-status-dot--indigo colab-pill-pulse'
                      }`}
                    />
                    <span style={{ fontWeight: 600, fontSize: 12.5 }}>
                      Google Drive 挂载预授权：
                    </span>
                    <span
                      style={{
                        fontSize: 12.5,
                        color:
                          drivePreauth.state === 'waiting_consent'
                            ? 'var(--cb-amber)'
                            : drivePreauth.state === 'failed'
                              ? 'var(--cb-crimson)'
                              : drivePreauth.state === 'completed'
                                ? 'var(--cb-green)'
                                : 'var(--cb-ink-secondary)',
                      }}
                    >
                      {drivePreauth.state === 'failed'
                        ? drivePreauth.error || drivePreauth.stage_label || '预授权失败'
                        : drivePreauth.stage_label || '正在验证…'}
                    </span>
                    {drivePreauth.endpoint && (
                      <span className="colab-chip">
                        {drivePreauth.reused_runtime ? '复用' : '临时'} {drivePreauth.accelerator || 'CPU'} · {drivePreauth.endpoint}
                      </span>
                    )}
                    {drivePreauth.drive_cache_path && drivePreauth.state === 'completed' && (
                      <span className="colab-chip colab-chip--green">{drivePreauth.drive_cache_path}</span>
                    )}
                  </div>
                  <div style={{ display: 'flex', alignItems: 'center', gap: 6, flexShrink: 0, flexWrap: 'wrap' }}>
                    {drivePreauth.state === 'waiting_consent' && drivePreauth.drive_auth_url && (
                      <>
                        <button
                          type="button"
                          className="colab-btn colab-btn--primary colab-btn--sm"
                          onClick={() => ctx.api.openExternal(drivePreauth.drive_auth_url!)}
                        >
                          <span>打开 Drive 授权页</span>
                          <ExternalLinkIcon size={12} />
                        </button>
                        {drivePreauth.endpoint && (
                          <button
                            type="button"
                            className="colab-btn colab-btn--sm"
                            onClick={() => void handleContinueDriveAuth(drivePreauth.endpoint!)}
                          >
                            已点允许，立即继续
                          </button>
                        )}
                      </>
                    )}
                    {drivePreauthActive ? (
                      <button
                        type="button"
                        className="colab-btn colab-btn--danger colab-btn--sm"
                        onClick={() => void handleCancelDrivePreauth()}
                        disabled={cancelingPreauth}
                      >
                        {cancelingPreauth ? '取消中…' : '取消'}
                      </button>
                    ) : (
                      <>
                        {drivePreauth.state === 'failed' && (
                          <button
                            type="button"
                            className="colab-btn colab-btn--primary colab-btn--sm"
                            onClick={() => void handleStartDrivePreauth()}
                            disabled={startingPreauth}
                          >
                            重试预授权
                          </button>
                        )}
                        <button
                          type="button"
                          className="colab-btn colab-btn--sm"
                          onClick={() => setDismissedPreauthId(drivePreauth.id || '__dismissed__')}
                        >
                          知道了
                        </button>
                      </>
                    )}
                  </div>
                </div>
              )}

              {/* Main Split Workbench 62% / 38% */}
              <div className="colab-split">
                {/* LEFT COLUMN */}
                <div className="colab-col">
                  {/* Active GPU Instances Card */}
                  <section className="colab-card">
                    <div className="colab-card-head">
                      <div className="colab-card-title">
                        <span>活跃 GPU 实例 ({runtimes.length})</span>
                        <span className="colab-chip">Auto-Guard</span>
                      </div>
                      {runtimes.length > 0 && (
                        <button
                          type="button"
                          className="colab-btn colab-btn--danger colab-btn--sm"
                          onClick={() => setConfirmAction({ kind: 'unassign_all', runtimes })}
                          disabled={busyEndpoint === '__all__'}
                        >
                          <PowerStopIcon size={13} />
                          <span>全部释放止损</span>
                        </button>
                      )}
                    </div>
                    <div className="colab-card-body">
                      {runtimes.length === 0 ? (
                        <div className="colab-inset-strip" style={{ justifyContent: 'center', padding: '22px 16px' }}>
                          <Stack gap={4} align="center">
                            <Text size="xs" fw={500}>当前无运行中的 GPU 实例（0 消耗）</Text>
                            <Text size="xs" c="dimmed">
                              点击右上角「新建 Agent 算力任务」，或在对话中直接让 Agent 帮您抢卡跑 MiniMax H3 / 小模型。
                            </Text>
                          </Stack>
                        </div>
                      ) : (
                        runtimes.map((rt: RuntimeInstance) => {
                          const vramUsedGb = rt.telemetry?.vram_used_mb
                            ? (rt.telemetry.vram_used_mb / 1024).toFixed(1)
                            : null
                          const vramTotalGb = rt.telemetry?.vram_total_mb
                            ? (rt.telemetry.vram_total_mb / 1024).toFixed(1)
                            : null
                          const vramPct = Math.min(100, Math.round(rt.telemetry?.vram_percent || 0))
                          const utilPct = Math.min(100, Math.round(rt.telemetry?.gpu_util_pct || 0))
                          return (
                            <div key={rt.endpoint} className="colab-instance">
                              <div className="colab-instance-top">
                                <div style={{ display: 'flex', alignItems: 'center', gap: 8, flexWrap: 'wrap' }}>
                                  <span className="colab-status-dot colab-status-dot--green" />
                                  <span style={{ fontWeight: 650, fontSize: 13.5 }}>
                                    {rt.telemetry?.gpu_name || `${rt.accelerator} (${rt.variant})`}
                                  </span>
                                  <span className="colab-chip colab-chip--accent">
                                    {rt.accelerator} · {rt.machine_shape}
                                  </span>
                                  {rt.relay_count && rt.relay_count > 1 && (
                                    <span className="colab-chip colab-chip--accent">
                                      接力第 {rt.relay_count} 棒
                                    </span>
                                  )}
                                  {rt.relay_protected && (
                                    <span className="colab-chip" style={{ color: '#0f766e', borderColor: 'rgba(15, 118, 110, 0.35)', background: 'rgba(15, 118, 110, 0.08)' }}>
                                      防 Bot 误关
                                    </span>
                                  )}
                                </div>
                                <span className="colab-mono" style={{ fontSize: 12, color: 'var(--cb-ink-secondary)', display: 'inline-flex', alignItems: 'center', gap: 5 }}>
                                  <span>
                                    {rt.rate_measured ? '' : '~'}
                                    {(rt.approx_cu_per_hour || 0).toFixed(2)} CU/h
                                  </span>
                                  {rt.rate_measured && (
                                    <span className="colab-chip" style={{ fontSize: 10, padding: '0 5px', color: '#0f766e', borderColor: 'rgba(15, 118, 110, 0.3)', background: 'rgba(15, 118, 110, 0.08)' }}>
                                      实测
                                    </span>
                                  )}
                                </span>
                              </div>

                              <div style={{ display: 'flex', gap: 14, flexWrap: 'wrap', fontSize: 12, color: 'var(--cb-ink-muted)' }} className="colab-mono">
                                <span>{rt.endpoint}</span>
                                <span>已运行 {formatDurationSince(rt.created_at)}</span>
                                {rt.auto_guard_enabled ? (
                                  <span style={{ color: 'var(--cb-amber, #b45309)' }}>
                                    空载 {rt.idle_release_minutes}m 自动释放
                                  </span>
                                ) : (
                                  <span style={{ color: 'var(--cb-green, #0f766e)' }}>
                                    后台三层保活中（不自动释放）
                                  </span>
                                )}
                                {rt.last_keepalive_error ? (
                                  <span style={{ color: 'var(--cb-amber, #b45309)' }} title={rt.last_keepalive_error}>
                                    保活重试中：{rt.last_keepalive_error.slice(0, 48)}
                                  </span>
                                ) : rt.last_keepalive_at ? (
                                  <span style={{ color: 'var(--cb-green, #0f766e)' }}>
                                    心跳 {formatRelativeAge(rt.last_keepalive_at)}
                                    {rt.last_kernel_heartbeat_at ? ` · Kernel ${formatRelativeAge(rt.last_kernel_heartbeat_at)}` : ''}
                                  </span>
                                ) : null}
                              </div>

                              {vramUsedGb && vramTotalGb && (
                                <div className="colab-bar-grid">
                                  <div>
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
                                  <div>
                                    <div style={{ display: 'flex', justifyContent: 'space-between', fontSize: 11.5 }}>
                                      <span style={{ color: 'var(--cb-ink-secondary)' }}>GPU 利用率</span>
                                      <span className="colab-mono">{utilPct}%</span>
                                    </div>
                                    <div className="colab-bar-track">
                                      <div className="colab-bar-fill" style={{ width: `${utilPct}%` }} />
                                    </div>
                                  </div>
                                </div>
                              )}

                              {rt.drive_auth_url && (
                                <div className="colab-inset-strip" style={{ borderColor: 'rgba(180, 83, 9, 0.45)', background: 'rgba(245, 158, 11, 0.08)' }}>
                                  <span style={{ color: 'var(--cb-amber)', fontWeight: 550 }}>
                                    Google Drive 挂载待授权：打开授权页点一次「允许」后，星序将在 3 秒内自动检测并继续挂载
                                  </span>
                                  <div style={{ display: 'flex', gap: 6 }}>
                                    <button
                                      type="button"
                                      className="colab-btn colab-btn--primary colab-btn--sm"
                                      onClick={() => ctx.api.openExternal(rt.drive_auth_url!)}
                                    >
                                      <span>打开 Drive 授权页</span>
                                      <ExternalLinkIcon size={12} />
                                    </button>
                                    <button
                                      type="button"
                                      className="colab-btn colab-btn--sm"
                                      onClick={() => void handleContinueDriveAuth(rt.endpoint)}
                                    >
                                      立即继续挂载
                                    </button>
                                  </div>
                                </div>
                              )}

                              {rt.drive_mounted && (
                                <div className="colab-inset-strip">
                                  <span className="colab-mono" style={{ fontSize: 11.5 }}>
                                    ✓ Drive 持久化缓存已挂载：{rt.drive_cache_path || settings?.drive_cache_dir}
                                    {rt.drive_cached_models && rt.drive_cached_models.length > 0
                                      ? ` · 已缓存 ${rt.drive_cached_models.map((m) => `${m.name}(${m.size_gb}G)`).join(', ')}`
                                      : ' · HF/Torch/ModelScope/MiniMax-H3 自动落盘'}
                                  </span>
                                  <span className="colab-chip colab-chip--accent">免重下</span>
                                </div>
                              )}

                              {(rt.bound_bot_name || rt.bound_job_title) && (
                                <div className="colab-inset-strip">
                                  <span>
                                    {rt.bound_bot_name
                                      ? `Bot「${rt.bound_bot_name}」托管中${rt.bound_job_title ? ` · ${rt.bound_job_title}` : ''}`
                                      : `Agent 托管中 · ${rt.bound_job_title}`}
                                  </span>
                                  <div style={{ display: 'flex', alignItems: 'center', gap: 6 }}>
                                    <span className="colab-chip colab-chip--accent">
                                      {rt.auto_guard_enabled ? `空载 ${rt.idle_release_minutes}m 自动释放` : '后台持续保活'}
                                    </span>
                                    {rt.bound_session_id && rt.bound_agent_id && (
                                      <button
                                        type="button"
                                        className="colab-btn colab-btn--sm"
                                        onClick={() =>
                                          ctx.api.navigate(
                                            `/chat/${encodeURIComponent(rt.bound_session_id!)}?agent_id=${encodeURIComponent(rt.bound_agent_id!)}`,
                                          )
                                        }
                                      >
                                        <span>查看执行会话</span>
                                        <ExternalLinkIcon size={12} />
                                      </button>
                                    )}
                                  </div>
                                </div>
                              )}

                              <div style={{ display: 'flex', alignItems: 'center', justifyContent: 'space-between', gap: 8, flexWrap: 'wrap' }}>
                                <div style={{ display: 'flex', gap: 8, flexWrap: 'wrap' }}>
                                  <button
                                    type="button"
                                    className="colab-btn colab-btn--primary colab-btn--sm"
                                    onClick={() => setHandoffRuntime(rt)}
                                    disabled={busyEndpoint === rt.endpoint}
                                  >
                                    <RelaySwapIcon size={13} />
                                    <span>交接给其他 Bot</span>
                                  </button>
                                  <button
                                    type="button"
                                    className="colab-btn colab-btn--sm"
                                    onClick={() => void handleToggleRelayProtect(rt)}
                                    disabled={busyEndpoint === rt.endpoint}
                                    title="开启后将拦截 Bot 自行调用 stop 释放 GPU，方便轮流交接给多个 Bot"
                                  >
                                    <ShieldIcon size={13} />
                                    <span>{rt.relay_protected ? '防 Bot 误关：开' : '开启防 Bot 误关'}</span>
                                  </button>
                                  <button
                                    type="button"
                                    className="colab-btn colab-btn--sm"
                                    onClick={() => void handleMountDrive(rt.endpoint)}
                                    disabled={busyEndpoint === rt.endpoint}
                                  >
                                    <CloudDriveIcon size={13} />
                                    <span>{rt.drive_mounted ? '刷新 Drive 缓存' : '挂载 Drive 缓存'}</span>
                                  </button>
                                  {rt.colab_web_url && (
                                    <button
                                      type="button"
                                      className="colab-btn colab-btn--sm"
                                      onClick={() => ctx.api.openExternal(rt.colab_web_url!)}
                                    >
                                      <ExternalLinkIcon size={13} />
                                      <span>打开 Colab</span>
                                    </button>
                                  )}
                                  <button
                                    type="button"
                                    className="colab-btn colab-btn--sm"
                                    onClick={() => void handleToggleRuntimeGuard(rt)}
                                    disabled={busyEndpoint === rt.endpoint}
                                  >
                                    <span>{rt.auto_guard_enabled ? '关闭自动释放' : '开启 60m 防忘关'}</span>
                                  </button>
                                </div>
                                <button
                                  type="button"
                                  className="colab-btn colab-btn--danger colab-btn--sm"
                                  onClick={() => setConfirmAction({ kind: 'unassign_one', runtime: rt })}
                                  disabled={busyEndpoint === rt.endpoint}
                                >
                                  <PowerStopIcon size={13} />
                                  <span>立即释放</span>
                                </button>
                              </div>
                            </div>
                          )
                        })
                      )}
                    </div>
                  </section>

                  {/* Queue & History Jobs Card */}
                  <section className="colab-card">
                    <div className="colab-card-head">
                      <div className="colab-card-title">抢卡队列与历史任务</div>
                      <SegmentedControl
                        size="xs"
                        value={jobTab}
                        onChange={(v) => setJobTab(v as 'active' | 'completed' | 'stopped')}
                        data={[
                          { value: 'active', label: `进行中 (${activeJobsCount})` },
                          { value: 'completed', label: `已完成 (${completedJobsCount})` },
                          { value: 'stopped', label: `已拦截/释放 (${stoppedJobsCount})` },
                        ]}
                      />
                    </div>
                    <div className="colab-card-body">
                      {filteredJobs.length === 0 ? (
                        <Text size="xs" c="dimmed" ta="center" py="md">
                          当前分类暂无任务记录
                        </Text>
                      ) : (
                        filteredJobs.map((job) => {
                          const isSelected = selectedJob?.id === job.id
                          const isQueued = job.state === 'queued' || job.state === 'acquiring'
                          const cd = formatRetryCountdown(job.next_retry_at)
                          const waitBadge = isQueued ? formatQueueWaitBadge(job) : null
                          return (
                            <div
                              key={job.id}
                              className={`colab-job-row ${isSelected ? 'colab-job-row--selected' : ''}`}
                              onClick={() => setSelectedJobId(job.id)}
                            >
                              <div style={{ minWidth: 0, flex: 1 }}>
                                <div style={{ display: 'flex', alignItems: 'center', gap: 8, flexWrap: 'wrap' }}>
                                  <span style={{ fontWeight: 600, fontSize: 13 }}>{job.title}</span>
                                  <span className="colab-chip">
                                    {job.assigned_gpu || job.gpu_priority.join(' → ')}
                                  </span>
                                  {waitBadge && (
                                    <span
                                      className="colab-chip"
                                      title={waitBadge.title}
                                      style={
                                        waitBadge.urgent
                                          ? {
                                              color: '#b45309',
                                              borderColor: 'rgba(180, 83, 9, 0.35)',
                                              background: 'rgba(245, 158, 11, 0.12)',
                                            }
                                          : waitBadge.infinite
                                            ? {
                                                color: '#0f766e',
                                                borderColor: 'rgba(15, 118, 110, 0.3)',
                                                background: 'rgba(15, 118, 110, 0.08)',
                                              }
                                            : undefined
                                      }
                                    >
                                      {waitBadge.label}
                                    </span>
                                  )}
                                  {isQueued && job.off_peak_only && (
                                    <span className="colab-chip" title="仅在低峰时段探测抢卡">
                                      仅低峰
                                    </span>
                                  )}
                                  {isQueued && job.relay_protected && (
                                    <span className="colab-chip" title="抢到后开启多 Bot 接力防误关保护（不自动释放）">
                                      防误关
                                    </span>
                                  )}
                                  {job.target_bot_name && (
                                    <span className="colab-chip colab-chip--accent">
                                      Bot · {job.target_bot_name}
                                    </span>
                                  )}
                                  {job.estimated_cu ? (
                                    <span className="colab-mono" style={{ fontSize: 11.5, color: 'var(--cb-ink-muted)' }}>
                                      ~{job.estimated_cu.toFixed(2)} CU
                                    </span>
                                  ) : null}
                                </div>

                                <div style={{ display: 'flex', alignItems: 'center', gap: 8, marginTop: 6, flexWrap: 'wrap' }}>
                                  <span
                                    className={`colab-status-dot ${
                                      job.state === 'completed'
                                        ? 'colab-status-dot--green'
                                        : job.state === 'circuit_broken' || job.state === 'failed'
                                          ? 'colab-status-dot--crimson'
                                          : isQueued
                                            ? 'colab-status-dot--amber'
                                            : 'colab-status-dot--indigo'
                                    }`}
                                  />
                                  <span style={{ fontSize: 12, color: 'var(--cb-ink-secondary)' }}>
                                    {job.stage_label || job.state}
                                    {cd ? ` · 下次探测 ${cd}` : ''}
                                  </span>
                                </div>

                                {job.synced_artifacts && job.synced_artifacts.length > 0 && (
                                  <div style={{ display: 'flex', gap: 6, flexWrap: 'wrap', marginTop: 6 }}>
                                    {job.synced_artifacts.map((art) => (
                                      <span key={art.workspace_path} className="colab-chip colab-chip--accent">
                                        {art.workspace_path.split(/[\\/]/).pop()} · {formatBytes(art.size_bytes)}
                                      </span>
                                    ))}
                                  </div>
                                )}
                              </div>

                              <div
                                style={{ display: 'flex', alignItems: 'center', gap: 6, flexShrink: 0 }}
                                onClick={(e) => e.stopPropagation()}
                              >
                                {job.dispatched_session_id && job.dispatched_agent_id && (
                                  <button
                                    type="button"
                                    className="colab-btn colab-btn--sm"
                                    onClick={() =>
                                      ctx.api.navigate(
                                        `/chat/${encodeURIComponent(job.dispatched_session_id!)}?agent_id=${encodeURIComponent(job.dispatched_agent_id!)}`,
                                      )
                                    }
                                  >
                                    <span>查看 Bot 会话</span>
                                    <ExternalLinkIcon size={12} />
                                  </button>
                                )}
                                {isQueued && (
                                  <button
                                    type="button"
                                    className="colab-btn colab-btn--sm"
                                    onClick={() => setEditingJob(job)}
                                    title="在线调整排队时长、卡型降级链、任务说明与防误关设置（不断队）"
                                  >
                                    调整
                                  </button>
                                )}
                                {isQueued && job.active_priority_index + 1 < job.gpu_priority.length && (
                                  <button
                                    type="button"
                                    className="colab-btn colab-btn--sm"
                                    onClick={() => void handleFallbackJob(job.id)}
                                  >
                                    优先降级
                                  </button>
                                )}
                                {(isQueued || job.state === 'running' || job.state === 'syncing') && (
                                  <button
                                    type="button"
                                    className="colab-btn colab-btn--sm"
                                    onClick={() => setConfirmAction({ kind: 'cancel_job', job })}
                                  >
                                    取消
                                  </button>
                                )}
                                {(job.state === 'failed' || job.state === 'canceled' || job.state === 'circuit_broken') && (
                                  <button
                                    type="button"
                                    className="colab-btn colab-btn--sm"
                                    onClick={() => void handleRequeueJob(job)}
                                  >
                                    重新抢卡
                                  </button>
                                )}
                                {job.state === 'completed' && job.synced_artifacts && job.synced_artifacts.length > 0 && (
                                  <button
                                    type="button"
                                    className="colab-btn colab-btn--primary colab-btn--sm"
                                    onClick={() => {
                                      const art = job.synced_artifacts![0]
                                      ctx.api.notify({
                                        title: '产物已同步至工作区',
                                        message: art.workspace_path,
                                        color: 'teal',
                                      })
                                    }}
                                  >
                                    <PlayIcon size={11} color="currentColor" />
                                    <span>查看产物</span>
                                  </button>
                                )}
                              </div>
                            </div>
                          )
                        })
                      )}
                    </div>
                  </section>
                </div>

                {/* RIGHT COLUMN */}
                <div className="colab-col">
                  {/* GPU Pool Availability & Cost Reference */}
                  <section className="colab-card">
                    <div className="colab-card-head">
                      <div className="colab-card-title">GPU 卡池可用性与成本参考</div>
                      <span className="colab-mono" style={{ fontSize: 11, color: 'var(--cb-ink-muted)' }}>
                        动态定价 · 运行后按实测自动校准
                      </span>
                    </div>
                    <div className="colab-card-body" style={{ padding: '8px 14px 12px', overflowX: 'auto' }}>
                      <table className="colab-catalog-table">
                        <thead>
                          <tr>
                            <th>卡型</th>
                            <th>显存</th>
                            <th>实测/参考成本</th>
                            <th>推荐场景</th>
                            <th style={{ textAlign: 'right' }}>拥挤度</th>
                          </tr>
                        </thead>
                        <tbody>
                          {(overview?.catalog || []).slice(0, 5).map((item) => {
                            const dotClass =
                              item.scarcity === 'extreme'
                                ? 'colab-status-dot--crimson'
                                : item.scarcity === 'high' || item.scarcity === 'medium'
                                  ? 'colab-status-dot--amber'
                                  : 'colab-status-dot--green'
                            return (
                              <tr key={item.id}>
                                <td style={{ fontWeight: 600 }}>
                                  <span className="colab-mono">{item.id}</span>
                                </td>
                                <td className="colab-mono" style={{ color: 'var(--cb-ink-secondary)', whiteSpace: 'nowrap' }}>
                                  {item.vram_label}
                                </td>
                                <td className="colab-mono" style={{ whiteSpace: 'nowrap' }}>
                                  <span style={{ display: 'inline-flex', alignItems: 'center', gap: 4 }}>
                                    <span>
                                      {item.rate_measured ? '' : '~'}
                                      {item.approx_cu_per_hour.toFixed(2)} CU/h
                                    </span>
                                    {item.rate_measured && (
                                      <span className="colab-chip" style={{ fontSize: 9.5, padding: '0 4px', color: '#0f766e', borderColor: 'rgba(15, 118, 110, 0.3)', background: 'rgba(15, 118, 110, 0.08)' }}>
                                        实测
                                      </span>
                                    )}
                                  </span>
                                </td>
                                <td style={{ color: 'var(--cb-ink-secondary)' }}>
                                  {item.recommended_for}
                                </td>
                                <td style={{ textAlign: 'right', whiteSpace: 'nowrap' }}>
                                  <span style={{ display: 'inline-flex', alignItems: 'center', gap: 5 }}>
                                    <span className={`colab-status-dot ${dotClass}`} />
                                    <span style={{ fontSize: 11.5 }}>{item.scarcity_label}</span>
                                  </span>
                                </td>
                              </tr>
                            )
                          })}
                        </tbody>
                      </table>
                    </div>
                  </section>

                  {/* Live Execution Log & Artifact Stream */}
                  <section className="colab-card">
                    <div className="colab-card-head">
                      <div className="colab-card-title">
                        <TerminalIcon size={15} />
                        <span>实时执行日志 & 产物回传</span>
                      </div>
                      <button
                        type="button"
                        className="colab-btn colab-btn--sm"
                        onClick={() => void handleCopyLogs()}
                        disabled={!selectedJob?.logs?.length}
                      >
                        复制日志
                      </button>
                    </div>
                    <div className="colab-card-body">
                      <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center', fontSize: 12 }}>
                        <span className="colab-mono" style={{ color: 'var(--cb-ink-secondary)' }}>
                          {selectedJob
                            ? `${selectedJob.assigned_gpu || selectedJob.gpu_priority[0] || 'GPU'} · ${selectedJob.title}`
                            : '尚无选中的任务流'}
                        </span>
                        {selectedJob && !['completed', 'failed', 'canceled', 'circuit_broken'].includes(selectedJob.state) && (
                          <span style={{ display: 'inline-flex', alignItems: 'center', gap: 5, fontSize: 11, color: 'var(--cb-accent)' }} className="colab-mono">
                            <span className="colab-status-dot colab-status-dot--indigo colab-pill-pulse" />
                            LIVE
                          </span>
                        )}
                      </div>

                      <div className="colab-terminal">
                        {selectedJob?.logs && selectedJob.logs.length > 0 ? (
                          selectedJob.logs.map((line, i) => (
                            <div key={i}>
                              <span className="colab-log-ts">[{line.timestamp}]</span>
                              <span className={`colab-log-${line.level}`}>{line.text}</span>
                            </div>
                          ))
                        ) : (
                          <div style={{ color: '#94a3b8' }}>
                            [就绪] 发起抢卡或 Agent 任务后，此处将实时流式输出抢卡退避进度、GPU 显存与 MiniMax H3 / 模型渲染日志。
                          </div>
                        )}
                      </div>
                    </div>
                  </section>
                </div>
              </div>
            </>
          )}
        </div>
      </div>

      <Modal
        opened={confirmAction !== null}
        onClose={() => {
          if (!confirmBusy) setConfirmAction(null)
        }}
        centered
        size="sm"
        title={
          <span style={{ fontWeight: 650, fontSize: 14.5 }}>
            {confirmAction?.kind === 'unassign_all'
              ? `确认释放全部 ${confirmAction.runtimes.length} 台活跃实例？`
              : confirmAction?.kind === 'unassign_one'
                ? `确认立即释放 ${confirmAction.runtime.accelerator} 实例？`
                : confirmAction?.kind === 'cancel_job' && confirmAction.job.endpoint
                  ? '确认取消任务并释放已分配 GPU？'
                  : '确认取消当前排队任务？'}
          </span>
        }
      >
        <Stack gap={12}>
          {confirmAction?.kind === 'unassign_one' && (
            <>
              <div className="colab-inset-strip" style={{ flexDirection: 'column', alignItems: 'flex-start', gap: 4 }}>
                <Text size="xs" fw={600}>
                  {confirmAction.runtime.telemetry?.gpu_name || `${confirmAction.runtime.accelerator} (${confirmAction.runtime.variant})`}
                </Text>
                <Text size="xs" c="dimmed" className="colab-mono">
                  {confirmAction.runtime.endpoint}
                </Text>
                {(confirmAction.runtime.bound_bot_name || confirmAction.runtime.bound_job_title) && (
                  <Text size="xs" c="dimmed">
                    当前绑定：{confirmAction.runtime.bound_bot_name ? `Bot「${confirmAction.runtime.bound_bot_name}」· ` : ''}
                    {confirmAction.runtime.bound_job_title || ''}
                  </Text>
                )}
              </div>
              <Text size="xs" c="dimmed">
                释放后该云端实例将立即销毁且不可恢复；正在进行的模型下载或视频渲染会被中断，如需再次使用需要重新抢卡。
              </Text>
            </>
          )}

          {confirmAction?.kind === 'unassign_all' && (
            <>
              <Stack gap={6}>
                {confirmAction.runtimes.map((item) => (
                  <div key={item.endpoint} className="colab-inset-strip" style={{ justifyContent: 'space-between', padding: '6px 10px' }}>
                    <span style={{ fontWeight: 600, fontSize: 12 }}>
                      {item.accelerator} · {item.bound_job_title || item.variant}
                    </span>
                    <span className="colab-mono" style={{ fontSize: 11, color: 'var(--cb-ink-muted)' }}>
                      {item.endpoint}
                    </span>
                  </div>
                ))}
              </Stack>
              <Text size="xs" c="dimmed">
                此操作会立即销毁以上全部 {confirmAction.runtimes.length} 台云端实例并停止计费，不可撤销，请确认没有正在渲染的任务。
              </Text>
            </>
          )}

          {confirmAction?.kind === 'cancel_job' && (
            <>
              <div className="colab-inset-strip" style={{ flexDirection: 'column', alignItems: 'flex-start', gap: 4 }}>
                <Text size="xs" fw={600}>{confirmAction.job.title}</Text>
                {confirmAction.job.endpoint && (
                  <Text size="xs" c="dimmed" className="colab-mono">
                    已绑定实例：{confirmAction.job.assigned_gpu || 'GPU'} · {confirmAction.job.endpoint}
                  </Text>
                )}
              </div>
              <Text size="xs" c="dimmed">
                {confirmAction.job.endpoint
                  ? '取消运行中任务会同步释放该云端 GPU 实例并停止计费，未拉回工作区的远端临时文件将会丢失。'
                  : '确认停止该任务的自动排队抢卡？后续可随时点击「重新抢卡」恢复。'}
              </Text>
            </>
          )}

          <div style={{ display: 'flex', justifyContent: 'flex-end', gap: 8, marginTop: 4 }}>
            <button
              type="button"
              className="colab-btn colab-btn--sm"
              onClick={() => setConfirmAction(null)}
              disabled={confirmBusy}
            >
              我再想想
            </button>
            <button
              type="button"
              className="colab-btn colab-btn--danger colab-btn--sm"
              onClick={() => void handleConfirmSubmit()}
              disabled={confirmBusy}
            >
              <PowerStopIcon size={13} />
              <span>
                {confirmBusy
                  ? '正在执行…'
                  : confirmAction?.kind === 'unassign_all'
                    ? `确认释放全部 (${confirmAction.runtimes.length})`
                    : confirmAction?.kind === 'cancel_job' && !confirmAction.job.endpoint
                      ? '确认取消排队'
                      : '确认立即释放'}
              </span>
            </button>
          </div>
        </Stack>
      </Modal>

      <HandoffRuntimeModal
        runtime={handoffRuntime}
        onClose={() => setHandoffRuntime(null)}
        ctx={ctx}
        api={api}
        onHandedOff={(res) => {
          setSelectedJobId(res.job.id)
          setJobTab('active')
          void loadOverview(false)
        }}
      />

      <EditQueuedJobModal
        job={editingJob}
        onClose={() => setEditingJob(null)}
        ctx={ctx}
        api={api}
        settings={settings}
        catalog={overview?.catalog || []}
        onUpdated={(updated) => {
          setSelectedJobId(updated.id)
          void loadOverview(false)
        }}
      />

      {settings && (
        <NewJobDrawer
          opened={drawerOpen}
          onClose={() => setDrawerOpen(false)}
          ctx={ctx}
          api={api}
          settings={settings}
          runtimes={overview?.runtimes || []}
          catalog={overview?.catalog || []}
          balanceCU={quota?.current_balance}
          onCreated={(job) => {
            setSelectedJobId(job.id)
            setJobTab('active')
            void loadOverview(false)
          }}
          onHandedOff={(res) => {
            setSelectedJobId(res.job.id)
            setJobTab('active')
            void loadOverview(false)
          }}
        />
      )}
    </div>
  )
}
