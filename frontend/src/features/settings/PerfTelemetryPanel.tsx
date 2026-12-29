import { useCallback, useEffect, useMemo, useRef, useState } from 'react'
import {
  Alert,
  Badge,
  Button,
  Group,
  Paper,
  SegmentedControl,
  Skeleton,
  Stack,
  Table,
  Text,
  Title,
} from '@mantine/core'
import { notifications } from '@mantine/notifications'
import {
  IconActivityHeartbeat,
  IconAlertCircle,
  IconAlertTriangle,
  IconCheck,
  IconCircleCheck,
  IconCopy,
  IconRefresh,
  IconSend,
  IconTrash,
} from '@tabler/icons-react'
import { request } from '../../api/client'

export type HealthGrade = 'healthy' | 'warning' | 'degraded'
export type WindowHoursOption = '1' | '6' | '24'
export type ApiSortMode = 'frequency' | 'p95' | '5xx'
export type TrendMetricKey = 'loaf' | 'heap' | 'dom' | 'api'

export interface PerfHealthReason {
  code: string
  severity: 'warning' | 'degraded'
  metric: string
  value: string
  threshold: string
  message: string
}

export interface PerfEndpointStat {
  route: string
  count: number
  error_count: number
  count_5xx: number
  p50_ms: number
  p95_ms: number
  max_ms: number
  avg_kb: number
  source: string
}

export interface PerfTrendPoint {
  bucket_start: string
  label: string
  samples: number
  loaf_count: number
  loaf_blocking_ms: number
  inp_max_ms: number
  heap_max_mb: number
  dom_max: number
  api_requests: number
  api_5xx: number
}

export interface PerfDashboardData {
  generated_at: string
  window_hours: number
  window_start: string
  window_end: string
  sample_count: number
  client_count: number
  active_hours: number
  health: {
    grade: HealthGrade
    reasons: PerfHealthReason[]
  }
  loaf: {
    count: number
    per_hour: number
    blocking_sec_per_hour: number
    blocking_total_sec: number
    max_ms: number
    blocking_max_ms: number
  }
  inp: {
    p50_ms: number
    p95_ms: number
    max_ms: number
    poor_count: number
    slow_count: number
    sample_count: number
  }
  heap: {
    p50_mb: number
    p95_mb: number
    max_mb: number
    sample_count: number
  }
  dom: {
    p50: number
    p95: number
    max: number
    over_8k_samples: number
    sample_count: number
  }
  session_switches: {
    count: number
    p50_ms: number
    p95_ms: number
    max_ms: number
  }
  native_ui?: {
    sample_count: number
    repainted_frames: number
    partial_frames: number
    jank_16ms_count: number
    severe_50ms_count: number
    jank_rate_pct: number
    frame_p50_ms: number
    frame_p95_ms: number
    frame_max_ms: number
    render_count: number
    render_p95_ms: number
    render_max_ms: number
    stream_flushes: number
    working_set_p95_mb: number
    working_set_max_mb: number
    private_p95_mb: number
    private_max_mb: number
    go_heap_p95_mb: number
    go_heap_max_mb: number
    windows?: Array<{
      window: string
      samples: number
      repainted_frames: number
      partial_frames: number
      jank_16ms_count: number
      severe_50ms_count: number
      jank_rate_pct: number
      frame_p50_ms: number
      frame_p95_ms: number
      frame_max_ms: number
      render_count: number
      render_p95_ms: number
      render_max_ms: number
      stream_flushes: number
      working_set_p95_mb: number
      working_set_max_mb: number
    }>
  }
  api: {
    source: 'app_log' | 'client_perf' | 'hybrid' | 'none' | string
    app_log_available: boolean
    total_requests: number
    total_errors: number
    total_5xx: number
    top_by_frequency: PerfEndpointStat[]
    top_by_p95: PerfEndpointStat[]
    top_by_5xx: PerfEndpointStat[]
  }
  trend: PerfTrendPoint[]
  server_runtime?: {
    heap_alloc_mb?: number
    heap_inuse_mb?: number
    sys_mb?: number
    num_gc?: number
    goroutines?: number
  }
  sources?: {
    telemetry_dir?: string
    app_log_path?: string
    app_log_available?: boolean
    client_perf_lines_parsed?: number
    app_log_lines_parsed?: number
    corrupt_lines_skipped?: number
  }
  markdown_snapshot: string
}

type CardTone = 'ok' | 'warn' | 'bad' | 'neutral'

const HEALTH_STYLE: Record<
  HealthGrade,
  { color: string; toneClass: string; bg: string; border: string; iconColor: string; label: string; title: string }
> = {
  healthy: {
    color: 'teal',
    toneClass: 'st-status-badge is-ok',
    bg: 'color-mix(in oklab, var(--astr-teal, #3f7d58) 10%, var(--st-paper, #fbfaf7))',
    border: 'color-mix(in oklab, var(--astr-teal, #3f7d58) 32%, var(--st-hairline, #dcdad0))',
    iconColor: 'var(--astr-teal, #3f7d58)',
    label: '健康',
    title: '运行状态健康',
  },
  warning: {
    color: 'yellow',
    toneClass: 'st-status-badge is-warn',
    bg: 'color-mix(in oklab, var(--astr-yellow, #b07419) 11%, var(--st-paper, #fbfaf7))',
    border: 'color-mix(in oklab, var(--astr-yellow, #b07419) 36%, var(--st-hairline, #dcdad0))',
    iconColor: 'var(--astr-yellow, #b07419)',
    label: '需关注',
    title: '检测到潜在性能告警',
  },
  degraded: {
    color: 'red',
    toneClass: 'st-status-badge is-err',
    bg: 'color-mix(in oklab, var(--astr-red, #c94c1d) 10%, var(--st-paper, #fbfaf7))',
    border: 'color-mix(in oklab, var(--astr-red, #c94c1d) 36%, var(--st-hairline, #dcdad0))',
    iconColor: 'var(--astr-red, #c94c1d)',
    label: '性能退化',
    title: '检测到明显性能退化或异常',
  },
}

const TONE_DOT: Record<CardTone, string> = {
  ok: 'var(--astr-teal, #3f7d58)',
  warn: 'var(--astr-yellow, #b07419)',
  bad: 'var(--astr-red, #c94c1d)',
  neutral: 'var(--st-faint, #8a8d93)',
}

function formatSourceLabel(source: string): string {
  switch (source) {
    case 'app_log':
      return 'app.log'
    case 'client_perf':
      return 'client-perf'
    case 'hybrid':
      return '混合来源'
    default:
      return '暂无数据'
  }
}

function formatBucketLabel(point: PerfTrendPoint): string {
  if (point.bucket_start) {
    const dt = new Date(point.bucket_start)
    if (!Number.isNaN(dt.getTime())) {
      const hh = String(dt.getHours()).padStart(2, '0')
      const mm = String(dt.getMinutes()).padStart(2, '0')
      return `${hh}:${mm}`
    }
  }
  return point.label
}

function formatNumber(n: number): string {
  return new Intl.NumberFormat('zh-CN').format(n)
}

async function copyTextToClipboard(text: string): Promise<boolean> {
  if (typeof navigator !== 'undefined' && navigator.clipboard?.writeText) {
    try {
      await navigator.clipboard.writeText(text)
      return true
    } catch {
      // fall through to legacy textarea copy
    }
  }
  if (typeof document === 'undefined') return false
  try {
    const textarea = document.createElement('textarea')
    textarea.value = text
    textarea.setAttribute('readonly', '')
    textarea.style.position = 'fixed'
    textarea.style.opacity = '0'
    document.body.appendChild(textarea)
    textarea.select()
    const ok = document.execCommand?.('copy') ?? false
    document.body.removeChild(textarea)
    return ok
  } catch {
    return false
  }
}

function KpiCard({
  title,
  value,
  sub,
  tone,
}: {
  title: string
  value: string
  sub: string
  tone: CardTone
}) {
  return (
    <Paper
      withBorder
      radius="md"
      p="sm"
      style={{
        background: 'var(--st-paper)',
        borderColor: 'var(--st-hairline)',
        boxShadow: 'var(--st-card-shadow, var(--astr-shadow-soft))',
        display: 'flex',
        flexDirection: 'column',
        gap: 4,
        minWidth: 0,
      }}
    >
      <Group justify="space-between" gap={6} wrap="nowrap">
        <Text size="xs" c="dimmed" fw={500} truncate>
          {title}
        </Text>
        <span
          aria-hidden="true"
          style={{
            width: 8,
            height: 8,
            borderRadius: '50%',
            flexShrink: 0,
            background: TONE_DOT[tone],
          }}
        />
      </Group>
      <Text
        fw={700}
        size="lg"
        lh={1.2}
        style={{ fontVariantNumeric: 'tabular-nums', color: 'var(--st-ink)' }}
      >
        {value}
      </Text>
      <Text size="xs" c="dimmed" lh={1.4} style={{ wordBreak: 'break-word' }}>
        {sub}
      </Text>
    </Paper>
  )
}

function TrendBarChart({
  trend,
  metric,
}: {
  trend: PerfTrendPoint[]
  metric: TrendMetricKey
}) {
  const width = 560
  const height = 128
  const padTop = 14
  const padBottom = 22
  const padLeft = 6
  const padRight = 6
  const plotW = width - padLeft - padRight
  const plotH = height - padTop - padBottom

  const config = useMemo(() => {
    switch (metric) {
      case 'loaf':
        return {
          aria: 'LoAF 主线程卡顿趋势图',
          unit: '次',
          barColor: 'var(--astr-yellow, #b07419)',
          warnColor: 'var(--astr-red, #c94c1d)',
          threshold: null as number | null,
          getValue: (p: PerfTrendPoint) => p.loaf_count,
          getTip: (p: PerfTrendPoint, lbl: string) =>
            `${lbl} · LoAF ${p.loaf_count} 次，阻塞 ${Math.round(p.loaf_blocking_ms)}ms（${p.samples} 样本）`,
          isHigh: (v: number) => v >= 20,
        }
      case 'heap':
        return {
          aria: 'JS Heap 内存峰值趋势图',
          unit: 'MB',
          barColor: 'var(--astr-accent, #7540bd)',
          warnColor: 'var(--astr-red, #c94c1d)',
          threshold: 512,
          getValue: (p: PerfTrendPoint) => p.heap_max_mb,
          getTip: (p: PerfTrendPoint, lbl: string) =>
            `${lbl} · JS Heap 峰值 ${p.heap_max_mb} MB（${p.samples} 样本）`,
          isHigh: (v: number) => v >= 512,
        }
      case 'dom':
        return {
          aria: 'DOM 节点峰值趋势图',
          unit: '节点',
          barColor: 'var(--astr-teal, #3f7d58)',
          warnColor: 'var(--astr-red, #c94c1d)',
          threshold: 8000,
          getValue: (p: PerfTrendPoint) => p.dom_max,
          getTip: (p: PerfTrendPoint, lbl: string) =>
            `${lbl} · DOM 峰值 ${formatNumber(p.dom_max)} 节点（${p.samples} 样本）`,
          isHigh: (v: number) => v > 8000,
        }
      case 'api':
        return {
          aria: 'API 请求量与 5xx 错误趋势图',
          unit: '次',
          barColor: 'var(--astr-braun-orange, #dc6028)',
          warnColor: 'var(--astr-red, #c94c1d)',
          threshold: null as number | null,
          getValue: (p: PerfTrendPoint) => p.api_requests,
          getTip: (p: PerfTrendPoint, lbl: string) =>
            `${lbl} · API 请求 ${formatNumber(p.api_requests)} 次，5xx ${p.api_5xx} 次`,
          isHigh: (_v: number, p: PerfTrendPoint) => p.api_5xx > 0,
        }
    }
  }, [metric])

  const values = trend.map((p) => config.getValue(p))
  const peak = Math.max(0, ...values)
  const scaleMax = Math.max(1, peak, config.threshold && peak > config.threshold * 0.6 ? config.threshold : 0)

  if (trend.length === 0 || peak === 0) {
    return (
      <Text size="xs" c="dimmed" ta="center" py="lg">
        当前指标在所选时间窗口内暂无波动数据
      </Text>
    )
  }

  const slotW = plotW / trend.length
  const barW = Math.max(4, Math.min(24, slotW * 0.66))
  const barOffset = (slotW - barW) / 2
  const thresholdY =
    config.threshold && config.threshold <= scaleMax
      ? padTop + plotH - (config.threshold / scaleMax) * plotH
      : null

  const firstLabel = formatBucketLabel(trend[0])
  const midLabel = formatBucketLabel(trend[Math.floor(trend.length / 2)])
  const lastLabel = formatBucketLabel(trend[trend.length - 1])

  return (
    <div>
      <Group justify="space-between" mb={4}>
        <Text size="xs" c="dimmed">
          峰值：{metric === 'dom' || metric === 'api' || metric === 'loaf' ? formatNumber(Math.round(peak)) : peak.toFixed(1)} {config.unit}
        </Text>
        {config.threshold !== null && (
          <Text size="xs" c="dimmed">
            警戒线：{formatNumber(config.threshold)} {config.unit}
          </Text>
        )}
      </Group>
      <svg
        viewBox={`0 0 ${width} ${height}`}
        width="100%"
        height={height}
        role="img"
        aria-label={config.aria}
        style={{ display: 'block', overflow: 'visible' }}
      >
        {/* Gridlines */}
        <line
          x1={padLeft}
          y1={padTop}
          x2={width - padRight}
          y2={padTop}
          stroke="var(--st-hairline, #dcdad0)"
          strokeDasharray="3 3"
          strokeWidth={1}
        />
        <line
          x1={padLeft}
          y1={padTop + plotH / 2}
          x2={width - padRight}
          y2={padTop + plotH / 2}
          stroke="var(--st-hairline, #dcdad0)"
          strokeDasharray="3 3"
          strokeWidth={1}
        />
        <line
          x1={padLeft}
          y1={padTop + plotH}
          x2={width - padRight}
          y2={padTop + plotH}
          stroke="var(--st-hairline, #dcdad0)"
          strokeWidth={1}
        />

        {/* Threshold guide */}
        {thresholdY !== null && (
          <line
            x1={padLeft}
            y1={thresholdY}
            x2={width - padRight}
            y2={thresholdY}
            stroke="var(--astr-red, #c94c1d)"
            strokeOpacity={0.58}
            strokeDasharray="4 3"
            strokeWidth={1}
          />
        )}

        {/* Bars */}
        {trend.map((pt, idx) => {
          const val = config.getValue(pt)
          const barH = val > 0 ? Math.max(3, (val / scaleMax) * plotH) : 0
          const x = padLeft + idx * slotW + barOffset
          const y = padTop + plotH - barH
          const lbl = formatBucketLabel(pt)
          const fill = config.isHigh(val, pt) ? config.warnColor : config.barColor
          return (
            <g key={pt.bucket_start || `${idx}-${pt.label}`}>
              <rect
                x={x}
                y={y}
                width={barW}
                height={barH}
                rx={2}
                fill={fill}
                fillOpacity={val > 0 ? 0.9 : 0}
              >
                <title>{config.getTip(pt, lbl)}</title>
              </rect>
              {metric === 'api' && pt.api_5xx > 0 && (
                <circle
                  cx={x + barW / 2}
                  cy={Math.max(padTop + 4, y - 5)}
                  r={3}
                  fill="var(--astr-red, #c94c1d)"
                >
                  <title>{`${lbl} · 5xx 错误 ${pt.api_5xx} 次`}</title>
                </circle>
              )}
            </g>
          )
        })}

        {/* X-axis labels */}
        <text
          x={padLeft}
          y={height - 4}
          fontSize="10"
          fill="var(--st-muted, #5d6169)"
          textAnchor="start"
        >
          {firstLabel}
        </text>
        <text
          x={width / 2}
          y={height - 4}
          fontSize="10"
          fill="var(--st-muted, #5d6169)"
          textAnchor="middle"
        >
          {midLabel}
        </text>
        <text
          x={width - padRight}
          y={height - 4}
          fontSize="10"
          fill="var(--st-muted, #5d6169)"
          textAnchor="end"
        >
          {lastLabel}
        </text>
      </svg>
    </div>
  )
}

export function PerfTelemetryPanel() {
  const [hours, setHours] = useState<WindowHoursOption>('24')
  const [apiSort, setApiSort] = useState<ApiSortMode>('frequency')
  const [trendMetric, setTrendMetric] = useState<TrendMetricKey>('loaf')
  const [data, setData] = useState<PerfDashboardData | null>(null)
  const [loading, setLoading] = useState(true)
  const [refreshing, setRefreshing] = useState(false)
  const [error, setError] = useState('')
  const [confirmClear, setConfirmClear] = useState(false)
  const [clearing, setClearing] = useState(false)
  const [copied, setCopied] = useState(false)

  const requestSeqRef = useRef(0)
  const copyTimerRef = useRef<ReturnType<typeof setTimeout> | null>(null)

  useEffect(() => {
    return () => {
      if (copyTimerRef.current) clearTimeout(copyTimerRef.current)
    }
  }, [])

  const fetchDashboard = useCallback(async (targetHours: WindowHoursOption) => {
    const seq = ++requestSeqRef.current
    try {
      const result = await request<PerfDashboardData>(
        `/telemetry/client-perf/dashboard?hours=${encodeURIComponent(targetHours)}`,
      )
      if (seq !== requestSeqRef.current) return
      setData(result)
      setError('')
    } catch (err) {
      if (seq !== requestSeqRef.current) return
      setError(err instanceof Error ? err.message : '读取性能遥测数据失败')
    } finally {
      if (seq === requestSeqRef.current) {
        setLoading(false)
        setRefreshing(false)
      }
    }
  }, [])

  const triggerReload = useCallback(
    (targetHours: WindowHoursOption) => {
      setRefreshing(true)
      setError('')
      void fetchDashboard(targetHours)
    },
    [fetchDashboard],
  )

  useEffect(() => {
    let active = true
    const seq = ++requestSeqRef.current
    void request<PerfDashboardData>(
      `/telemetry/client-perf/dashboard?hours=${encodeURIComponent(hours)}`,
    )
      .then((result) => {
        if (!active || seq !== requestSeqRef.current) return
        setData(result)
        setError('')
      })
      .catch((err) => {
        if (!active || seq !== requestSeqRef.current) return
        setError(err instanceof Error ? err.message : '读取性能遥测数据失败')
      })
      .finally(() => {
        if (!active || seq !== requestSeqRef.current) return
        setLoading(false)
        setRefreshing(false)
      })
    return () => {
      active = false
    }
  }, [hours])

  const handleClear = async () => {
    setClearing(true)
    try {
      await request<{ ok: boolean; cleared: boolean }>('/telemetry/client-perf', {
        method: 'DELETE',
      })
      setConfirmClear(false)
      notifications.show({
        color: 'teal',
        message: '已清空本地性能遥测记录',
      })
      setRefreshing(true)
      setError('')
      await fetchDashboard(hours)
    } catch (err) {
      notifications.show({
        color: 'red',
        message: err instanceof Error ? err.message : '清空性能遥测失败',
      })
    } finally {
      setClearing(false)
    }
  }

  const handleCopySummary = async () => {
    if (!data?.markdown_snapshot) return
    const ok = await copyTextToClipboard(data.markdown_snapshot)
    if (ok) {
      setCopied(true)
      if (copyTimerRef.current) clearTimeout(copyTimerRef.current)
      copyTimerRef.current = setTimeout(() => setCopied(false), 2000)
      notifications.show({
        color: 'teal',
        message: '已复制诊断摘要到剪贴板',
      })
    } else {
      notifications.show({
        color: 'red',
        message: '复制失败，请从下方展开原文手动复制',
      })
    }
  }

  const handleTroubleshoot = async () => {
    if (!data?.markdown_snapshot) return
    const prompt = `请根据以下星序本机性能诊断摘要帮我定位性能瓶颈与接口异常，并给出排查和修复建议：\n\n${data.markdown_snapshot}`
    await copyTextToClipboard(prompt)
    window.dispatchEvent(
      new CustomEvent('astrorder:quote-to-composer', {
        detail: { text: prompt },
      }),
    )
    window.dispatchEvent(new CustomEvent('astrorder:close-settings'))
    window.dispatchEvent(
      new CustomEvent('astrorder:navigate', {
        detail: { to: '/chat' },
      }),
    )
    notifications.show({
      color: 'teal',
      message: '已携带诊断摘要跳转排查（并已同步复制到剪贴板）',
    })
  }

  const activeEndpoints: PerfEndpointStat[] = useMemo(() => {
    if (!data) return []
    switch (apiSort) {
      case 'frequency':
        return data.api.top_by_frequency ?? []
      case 'p95':
        return data.api.top_by_p95 ?? []
      case '5xx':
        return data.api.top_by_5xx ?? []
    }
  }, [data, apiSort])

  const healthMeta = data ? HEALTH_STYLE[data.health.grade] ?? HEALTH_STYLE.healthy : HEALTH_STYLE.healthy
  const HealthIcon =
    data?.health.grade === 'degraded'
      ? IconAlertCircle
      : data?.health.grade === 'warning'
        ? IconAlertTriangle
        : IconCircleCheck

  const loafTone: CardTone = !data || data.sample_count === 0
    ? 'neutral'
    : data.loaf.blocking_sec_per_hour >= 30 || data.loaf.per_hour >= 120 || data.loaf.max_ms >= 1000
      ? 'bad'
      : data.loaf.blocking_sec_per_hour >= 10 || data.loaf.per_hour >= 40 || data.loaf.max_ms >= 400
        ? 'warn'
        : 'ok'

  const inpTone: CardTone = !data || data.inp.sample_count === 0
    ? 'neutral'
    : data.inp.p95_ms >= 500 || data.inp.poor_count >= 10
      ? 'bad'
      : data.inp.p95_ms >= 200 || data.inp.poor_count >= 1
        ? 'warn'
        : 'ok'

  const heapTone: CardTone = !data || data.heap.sample_count === 0
    ? 'neutral'
    : data.heap.max_mb >= 1024 || data.heap.p95_mb >= 768
      ? 'bad'
      : data.heap.max_mb >= 512 || data.heap.p95_mb >= 384
        ? 'warn'
        : 'ok'

  const domTone: CardTone = !data || data.dom.sample_count === 0
    ? 'neutral'
    : data.dom.max >= 15000 || data.dom.p95 >= 10000
      ? 'bad'
      : data.dom.max > 8000 || data.dom.over_8k_samples >= 1
        ? 'warn'
        : 'ok'

  const switchTone: CardTone = !data || data.session_switches.count === 0
    ? 'neutral'
    : data.session_switches.p95_ms >= 1500
      ? 'bad'
      : data.session_switches.p95_ms >= 500
        ? 'warn'
        : 'ok'

  const api5xxTone: CardTone = !data || data.api.total_requests === 0
    ? 'neutral'
    : data.api.total_5xx >= 10
      ? 'bad'
      : data.api.total_5xx >= 1
        ? 'warn'
        : 'ok'

  const nativeUI = data?.native_ui
  const nativeFrameTone: CardTone = !nativeUI || nativeUI.repainted_frames === 0
    ? 'neutral'
    : nativeUI.frame_p95_ms >= 33.4 || (nativeUI.repainted_frames >= 30 && nativeUI.jank_rate_pct >= 25) || nativeUI.severe_50ms_count >= 10
      ? 'bad'
      : nativeUI.frame_p95_ms >= 16.7 || (nativeUI.repainted_frames >= 30 && nativeUI.jank_rate_pct >= 10) || nativeUI.severe_50ms_count >= 3
        ? 'warn'
        : 'ok'

  const nativeMemTone: CardTone = !nativeUI || nativeUI.working_set_max_mb <= 0
    ? 'neutral'
    : nativeUI.working_set_max_mb >= 1024 || nativeUI.working_set_p95_mb >= 768
      ? 'bad'
      : nativeUI.working_set_max_mb >= 512 || nativeUI.working_set_p95_mb >= 384
        ? 'warn'
        : 'ok'

  const nativeRenderTone: CardTone = !nativeUI || nativeUI.render_count === 0
    ? 'neutral'
    : nativeUI.render_p95_ms >= 250
      ? 'bad'
      : nativeUI.render_p95_ms >= 80
        ? 'warn'
        : 'ok'

  const nativeWindowLabel = (name: string) => {
    switch (name) {
      case 'noosphere-chat':
        return '识海会话'
      case 'quick-hud':
        return '快捷指挥'
      case 'meeting-capsule':
        return '会议悬浮气泡'
      default:
        return name
    }
  }

  return (
    <div className="perf-telemetry-panel" style={{ maxWidth: 920, margin: '0 auto', paddingBottom: 28 }}>
      <div className="settings-page-heading">
        <Group justify="space-between" align="flex-end" gap="sm" wrap="wrap">
          <div>
            <Group gap={8} align="center">
              <IconActivityHeartbeat size={20} stroke={1.8} aria-hidden="true" />
              <Title order={2}>诊断与性能</Title>
            </Group>
            <Text c="dimmed" size="sm" mt={4}>
              只读聚合本机客户端性能遥测与服务端请求日志，快速定位卡顿、内存膨胀与高频/慢接口
            </Text>
          </div>
          <Group gap="xs" wrap="wrap">
            <SegmentedControl
              size="xs"
              aria-label="统计时间窗口"
              value={hours}
              onChange={(val) => {
                setRefreshing(true)
                setHours(val as WindowHoursOption)
              }}
              data={[
                { value: '1', label: '1h' },
                { value: '6', label: '6h' },
                { value: '24', label: '24h' },
              ]}
            />
            <Button
              size="xs"
              variant="default"
              leftSection={<IconRefresh size={14} />}
              loading={refreshing}
              onClick={() => triggerReload(hours)}
            >
              刷新
            </Button>
            <Button
              size="xs"
              variant="subtle"
              color="red"
              data-destructive="true"
              leftSection={<IconTrash size={14} />}
              disabled={clearing || confirmClear}
              onClick={() => setConfirmClear(true)}
            >
              清空遥测
            </Button>
          </Group>
        </Group>
      </div>

      <Stack gap="md">
        {confirmClear && (
          <Alert
            color="red"
            variant="light"
            title="确认清空本地性能遥测记录？"
            icon={<IconAlertTriangle size={16} />}
          >
            <Group justify="space-between" align="center" gap="sm" wrap="wrap">
              <Text size="xs">
                将删除本地 `client-perf.jsonl` 及内存缓存快照（不影响 `app.log`），清空后需等待约 30 秒重新累积数据。
              </Text>
              <Group gap="xs">
                <Button
                  size="xs"
                  variant="default"
                  disabled={clearing}
                  onClick={() => setConfirmClear(false)}
                >
                  取消
                </Button>
                <Button
                  size="xs"
                  color="red"
                  data-destructive="true"
                  loading={clearing}
                  onClick={() => void handleClear()}
                >
                  确认清空
                </Button>
              </Group>
            </Group>
          </Alert>
        )}

        {error && (
          <Alert color="red" title="性能诊断数据读取失败" icon={<IconAlertCircle size={16} />}>
            <Group justify="space-between" align="center" gap="sm" wrap="wrap">
              <Text size="xs">{error}</Text>
              <Button size="xs" variant="light" color="red" onClick={() => triggerReload(hours)}>
                重试
              </Button>
            </Group>
          </Alert>
        )}

        {loading && !data ? (
          <Stack gap="sm" role="status" aria-label="正在加载性能诊断数据">
            <Skeleton height={84} radius="md" />
            <div
              style={{
                display: 'grid',
                gridTemplateColumns: 'repeat(auto-fit, minmax(210px, 1fr))',
                gap: 10,
              }}
            >
              {Array.from({ length: 6 }).map((_, i) => (
                <Skeleton key={i} height={88} radius="md" />
              ))}
            </div>
            <Skeleton height={180} radius="md" />
          </Stack>
        ) : data ? (
          <>
            {/* Health Banner */}
            <Paper
              radius="md"
              p="md"
              data-health-grade={data.health.grade}
              style={{
                background: healthMeta.bg,
                border: `1px solid ${healthMeta.border}`,
              }}
            >
              <Group justify="space-between" align="flex-start" gap="sm" wrap="wrap">
                <Group gap="sm" align="flex-start" wrap="nowrap" style={{ flex: '1 1 320px', minWidth: 0 }}>
                  <HealthIcon
                    size={20}
                    style={{
                      marginTop: 2,
                      flexShrink: 0,
                      color: healthMeta.iconColor,
                    }}
                  />
                  <Stack gap={4} style={{ minWidth: 0 }}>
                    <Group gap={8} wrap="wrap">
                      <Text fw={700} size="sm" style={{ color: 'var(--st-ink)' }}>
                        {healthMeta.title}
                      </Text>
                      <Badge size="xs" color={healthMeta.color} variant="filled" className={healthMeta.toneClass}>
                        {healthMeta.label}
                      </Badge>
                      <Text size="xs" c="dimmed">
                        最近 {data.window_hours}h · {formatNumber(data.sample_count)} 条快照 · {data.client_count} 个客户端 · 活跃 {data.active_hours}h
                      </Text>
                    </Group>

                    {data.health.reasons.length > 0 ? (
                      <Stack gap={4} mt={4}>
                        {data.health.reasons.map((reason) => (
                          <Group key={reason.code} gap={6} wrap="wrap" align="baseline">
                            <Badge
                              size="xs"
                              variant="light"
                              color={reason.severity === 'degraded' ? 'red' : 'yellow'}
                              className={reason.severity === 'degraded' ? 'st-status-badge is-err' : 'st-status-badge is-warn'}
                            >
                              {reason.severity === 'degraded' ? '严重' : '告警'}
                            </Badge>
                            <Text size="xs" fw={500} style={{ color: 'var(--st-ink)' }}>
                              {reason.message}
                            </Text>
                            <Text size="xs" c="dimmed">
                              （阈值 {reason.threshold}）
                            </Text>
                          </Group>
                        ))}
                      </Stack>
                    ) : (
                      <Text size="xs" c="dimmed">
                        {data.sample_count === 0 && data.api.total_requests === 0
                          ? '当前时间窗口内暂无遥测样本，使用应用约 30 秒后会自动上报首条性能快照。'
                          : '所有核心性能与接口错误指标均处于健康阈值内。'}
                      </Text>
                    )}
                  </Stack>
                </Group>

                <Group gap="xs" wrap="wrap">
                  <Button
                    size="xs"
                    variant="default"
                    leftSection={copied ? <IconCheck size={14} /> : <IconCopy size={14} />}
                    onClick={() => void handleCopySummary()}
                  >
                    {copied ? '已复制摘要' : '复制诊断摘要'}
                  </Button>
                  <Button
                    size="xs"
                    variant="filled"
                    color="dark"
                    leftSection={<IconSend size={14} />}
                    onClick={() => void handleTroubleshoot()}
                  >
                    带摘要去排查
                  </Button>
                </Group>
              </Group>
            </Paper>

            {/* 6 Compact KPI Cards */}
            <div
              style={{
                display: 'grid',
                gridTemplateColumns: 'repeat(auto-fit, minmax(215px, 1fr))',
                gap: 10,
              }}
            >
              <KpiCard
                title="LoAF 频率"
                value={`${data.loaf.per_hour} 次/h`}
                sub={`阻塞 ${data.loaf.blocking_sec_per_hour}s/h · 峰值 ${data.loaf.max_ms}ms · 共 ${formatNumber(data.loaf.count)} 次`}
                tone={loafTone}
              />
              <KpiCard
                title="INP P95"
                value={data.inp.sample_count > 0 ? `${data.inp.p95_ms} ms` : '—'}
                sub={`P50 ${data.inp.p50_ms}ms · 峰值 ${data.inp.max_ms}ms · ≥200ms ${data.inp.poor_count} 次`}
                tone={inpTone}
              />
              <KpiCard
                title="JS Heap"
                value={data.heap.sample_count > 0 ? `${data.heap.p95_mb} MB` : '—'}
                sub={
                  data.heap.sample_count > 0
                    ? `P50 ${data.heap.p50_mb}MB · 峰值 ${data.heap.max_mb}MB`
                    : '当前浏览器未暴露 JS Heap 指标'
                }
                tone={heapTone}
              />
              <KpiCard
                title="DOM 节点"
                value={data.dom.sample_count > 0 ? formatNumber(data.dom.p95) : '—'}
                sub={`P50 ${formatNumber(data.dom.p50)} · 峰值 ${formatNumber(data.dom.max)} · 超 8k 样本 ${data.dom.over_8k_samples}`}
                tone={domTone}
              />
              <KpiCard
                title="会话切换延迟"
                value={data.session_switches.count > 0 ? `${data.session_switches.p95_ms} ms` : '—'}
                sub={`P50 ${data.session_switches.p50_ms}ms · 峰值 ${data.session_switches.max_ms}ms · ${data.session_switches.count} 次`}
                tone={switchTone}
              />
              <KpiCard
                title="5xx 错误数"
                value={formatNumber(data.api.total_5xx)}
                sub={`总请求 ${formatNumber(data.api.total_requests)} · 4xx/5xx ${formatNumber(data.api.total_errors)} · ${formatSourceLabel(data.api.source)}`}
                tone={api5xxTone}
              />
            </div>

            {nativeUI && nativeUI.sample_count > 0 && (
              <Paper
                withBorder
                radius="md"
                p="md"
                style={{ background: 'var(--st-paper)', borderColor: 'var(--st-hairline)' }}
              >
                <Group justify="space-between" align="center" gap="sm" mb="sm" wrap="wrap">
                  <div>
                    <Text fw={600} size="sm" style={{ color: 'var(--st-ink)' }}>
                      原生桌面窗口指标
                    </Text>
                    <Text size="xs" c="dimmed">
                      覆盖 {nativeUI.sample_count} 条原生采样 · 共重绘 {formatNumber(nativeUI.repainted_frames)} 帧
                    </Text>
                  </div>
                </Group>
                <div
                  style={{
                    display: 'grid',
                    gridTemplateColumns: 'repeat(auto-fit, minmax(215px, 1fr))',
                    gap: 10,
                    marginBottom: nativeUI.windows && nativeUI.windows.length > 0 ? 12 : 0,
                  }}
                >
                  <KpiCard
                    title="原生帧提交 P95"
                    value={nativeUI.repainted_frames > 0 ? `${nativeUI.frame_p95_ms} ms` : '—'}
                    sub={`P50 ${nativeUI.frame_p50_ms}ms · 峰值 ${nativeUI.frame_max_ms}ms · 掉帧 ${nativeUI.jank_rate_pct}%`}
                    tone={nativeFrameTone}
                  />
                  <KpiCard
                    title="原生排版/渲染 P95"
                    value={nativeUI.render_count > 0 ? `${nativeUI.render_p95_ms} ms` : '—'}
                    sub={`峰值 ${nativeUI.render_max_ms}ms · 排版 ${nativeUI.render_count} 次 · 流式刷新 ${nativeUI.stream_flushes} 次`}
                    tone={nativeRenderTone}
                  />
                  <KpiCard
                    title="桌面进程内存"
                    value={nativeUI.working_set_max_mb > 0 ? `${nativeUI.working_set_p95_mb} MB` : '—'}
                    sub={`峰值 ${nativeUI.working_set_max_mb}MB · Go Heap P95 ${nativeUI.go_heap_p95_mb}MB`}
                    tone={nativeMemTone}
                  />
                </div>
                {nativeUI.windows && nativeUI.windows.length > 0 && (
                  <Table horizontalSpacing="sm" verticalSpacing={6} fz="xs">
                    <Table.Thead>
                      <Table.Tr>
                        <Table.Th>窗口</Table.Th>
                        <Table.Th style={{ textAlign: 'right' }}>重绘帧数</Table.Th>
                        <Table.Th style={{ textAlign: 'right' }}>帧 P50 / P95 / Max</Table.Th>
                        <Table.Th style={{ textAlign: 'right' }}>掉帧率</Table.Th>
                        <Table.Th style={{ textAlign: 'right' }}>排版 P95</Table.Th>
                        <Table.Th style={{ textAlign: 'right' }}>进程内存 P95</Table.Th>
                      </Table.Tr>
                    </Table.Thead>
                    <Table.Tbody>
                      {nativeUI.windows.map((win) => (
                        <Table.Tr key={win.window}>
                          <Table.Td>{nativeWindowLabel(win.window)}</Table.Td>
                          <Table.Td style={{ textAlign: 'right', fontVariantNumeric: 'tabular-nums' }}>
                            {formatNumber(win.repainted_frames)}
                          </Table.Td>
                          <Table.Td style={{ textAlign: 'right', fontVariantNumeric: 'tabular-nums' }}>
                            {win.frame_p50_ms} / {win.frame_p95_ms} / {win.frame_max_ms} ms
                          </Table.Td>
                          <Table.Td style={{ textAlign: 'right', fontVariantNumeric: 'tabular-nums' }}>
                            {win.jank_rate_pct}%
                          </Table.Td>
                          <Table.Td style={{ textAlign: 'right', fontVariantNumeric: 'tabular-nums' }}>
                            {win.render_count > 0 ? `${win.render_p95_ms} ms` : '—'}
                          </Table.Td>
                          <Table.Td style={{ textAlign: 'right', fontVariantNumeric: 'tabular-nums' }}>
                            {win.working_set_max_mb > 0 ? `${win.working_set_p95_mb} MB` : '—'}
                          </Table.Td>
                        </Table.Tr>
                      ))}
                    </Table.Tbody>
                  </Table>
                )}
              </Paper>
            )}

            {/* Lightweight Pure-SVG Trend Section */}
            <Paper
              withBorder
              radius="md"
              p="md"
              style={{ background: 'var(--st-paper)', borderColor: 'var(--st-hairline)' }}
            >
              <Group justify="space-between" align="center" gap="sm" mb="sm" wrap="wrap">
                <div>
                  <Text fw={600} size="sm" style={{ color: 'var(--st-ink)' }}>
                    时间趋势
                  </Text>
                  <Text size="xs" c="dimmed">
                    按时间分桶查看最近 {data.window_hours} 小时的关键波动
                  </Text>
                </div>
                <SegmentedControl
                  size="xs"
                  aria-label="趋势指标切换"
                  value={trendMetric}
                  onChange={(val) => setTrendMetric(val as TrendMetricKey)}
                  data={[
                    { value: 'loaf', label: 'LoAF' },
                    { value: 'heap', label: 'JS Heap' },
                    { value: 'dom', label: 'DOM' },
                    { value: 'api', label: 'API / 5xx' },
                  ]}
                />
              </Group>
              <TrendBarChart trend={data.trend} metric={trendMetric} />
            </Paper>

            {/* Top 10 API Table */}
            <Paper
              withBorder
              radius="md"
              p="md"
              style={{ background: 'var(--st-paper)', borderColor: 'var(--st-hairline)' }}
            >
              <Group justify="space-between" align="center" gap="sm" mb="sm" wrap="wrap">
                <Group gap="xs" align="center">
                  <Text fw={600} size="sm" style={{ color: 'var(--st-ink)' }}>
                    Top 10 接口统计
                  </Text>
                  <Badge size="xs" variant="light" color="gray">
                    {formatSourceLabel(data.api.source)}
                  </Badge>
                </Group>
                <SegmentedControl
                  size="xs"
                  aria-label="接口排序方式"
                  value={apiSort}
                  onChange={(val) => setApiSort(val as ApiSortMode)}
                  data={[
                    { value: 'frequency', label: '按调用频次' },
                    { value: 'p95', label: '按 P95 耗时' },
                    { value: '5xx', label: '按 5xx 错误' },
                  ]}
                />
              </Group>

              {activeEndpoints.length === 0 ? (
                <Text size="xs" c="dimmed" ta="center" py="md">
                  {apiSort === '5xx'
                    ? '当前时间窗口内无 5xx 错误接口'
                    : '当前时间窗口内暂无接口统计数据'}
                </Text>
              ) : (
                <Table.ScrollContainer minWidth={520}>
                  <Table striped="odd" highlightOnHover verticalSpacing={6} horizontalSpacing="xs">
                    <Table.Thead>
                      <Table.Tr>
                        <Table.Th>接口路由</Table.Th>
                        <Table.Th ta="right">调用次数</Table.Th>
                        <Table.Th ta="right">P50</Table.Th>
                        <Table.Th ta="right">P95</Table.Th>
                        <Table.Th ta="right">Max</Table.Th>
                        <Table.Th ta="right">5xx / 异常</Table.Th>
                      </Table.Tr>
                    </Table.Thead>
                    <Table.Tbody>
                      {activeEndpoints.map((ep) => (
                        <Table.Tr key={`${ep.route}-${ep.source}`}>
                          <Table.Td>
                            <Text
                              size="xs"
                              ff="monospace"
                              style={{ wordBreak: 'break-all', color: 'var(--st-ink)' }}
                            >
                              {ep.route}
                            </Text>
                          </Table.Td>
                          <Table.Td ta="right" style={{ fontVariantNumeric: 'tabular-nums' }}>
                            <Text size="xs" fw={ep.count >= 1000 ? 700 : 500} c={ep.count >= 3000 ? 'red' : undefined}>
                              {formatNumber(ep.count)}
                            </Text>
                          </Table.Td>
                          <Table.Td ta="right" style={{ fontVariantNumeric: 'tabular-nums' }}>
                            <Text size="xs" c="dimmed">{ep.p50_ms}ms</Text>
                          </Table.Td>
                          <Table.Td ta="right" style={{ fontVariantNumeric: 'tabular-nums' }}>
                            <Text
                              size="xs"
                              fw={ep.p95_ms >= 1000 ? 700 : 500}
                              c={ep.p95_ms >= 3000 ? 'red' : ep.p95_ms >= 1000 ? 'orange' : undefined}
                            >
                              {ep.p95_ms}ms
                            </Text>
                          </Table.Td>
                          <Table.Td ta="right" style={{ fontVariantNumeric: 'tabular-nums' }}>
                            <Text size="xs" c="dimmed">{ep.max_ms}ms</Text>
                          </Table.Td>
                          <Table.Td ta="right" style={{ fontVariantNumeric: 'tabular-nums' }}>
                            {ep.count_5xx > 0 ? (
                              <Badge size="xs" color="red" variant="light" className="st-status-badge is-err">
                                {ep.count_5xx} / {ep.error_count}
                              </Badge>
                            ) : ep.error_count > 0 ? (
                              <Text size="xs" c="dimmed">0 / {ep.error_count}</Text>
                            ) : (
                              <Text size="xs" c="dimmed">0</Text>
                            )}
                          </Table.Td>
                        </Table.Tr>
                      ))}
                    </Table.Tbody>
                  </Table>
                </Table.ScrollContainer>
              )}
            </Paper>

            {/* Footer runtime metadata & collapsible Markdown snapshot */}
            <Paper
              withBorder
              radius="md"
              p="sm"
              style={{ background: 'var(--st-paper)', borderColor: 'var(--st-hairline)' }}
            >
              <Group justify="space-between" gap="xs" wrap="wrap">
                <Text size="xs" c="dimmed">
                  App Server 运行时：
                  {data.server_runtime?.heap_alloc_mb !== undefined
                    ? `Heap ${data.server_runtime.heap_alloc_mb} MB · Goroutines ${data.server_runtime.goroutines ?? '—'}`
                    : '—'}
                </Text>
                <Text size="xs" c="dimmed">
                  生成时间：{new Date(data.generated_at).toLocaleString('zh-CN')}
                </Text>
              </Group>
              <details style={{ marginTop: 8 }}>
                <summary
                  style={{
                    cursor: 'pointer',
                    fontSize: 12,
                    color: 'var(--st-muted)',
                    userSelect: 'none',
                  }}
                >
                  展开 Markdown 诊断摘要原文
                </summary>
                <pre
                  style={{
                    marginTop: 8,
                    marginBottom: 0,
                    padding: 10,
                    borderRadius: 8,
                    background: 'var(--st-input, var(--astr-surface-muted, #f0efe9))',
                    border: '1px solid var(--st-hairline, var(--astr-border, #dcdad0))',
                    boxShadow: 'var(--st-well-shadow, var(--astr-well-shadow))',
                    fontSize: 11.5,
                    lineHeight: 1.5,
                    overflowX: 'auto',
                    whiteSpace: 'pre-wrap',
                    wordBreak: 'break-word',
                    color: 'var(--st-body)',
                  }}
                >
                  {data.markdown_snapshot}
                </pre>
              </details>
            </Paper>
          </>
        ) : null}
      </Stack>
    </div>
  )
}
