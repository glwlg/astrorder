import { MantineProvider } from '@mantine/core'
import { notifications } from '@mantine/notifications'
import { cleanup, fireEvent, render, screen, waitFor, within } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { request } from '../../api/client'
import { PerfTelemetryPanel, type PerfDashboardData } from './PerfTelemetryPanel'

vi.mock('../../api/client', () => ({
  request: vi.fn(),
}))

const mockedRequest = vi.mocked(request)

function makeDashboard(overrides: Partial<PerfDashboardData> = {}): PerfDashboardData {
  return {
    generated_at: '2026-11-30T12:00:00Z',
    window_hours: 24,
    window_start: '2026-11-29T12:00:00Z',
    window_end: '2026-11-30T12:00:00Z',
    sample_count: 42,
    client_count: 2,
    active_hours: 1.5,
    health: {
      grade: 'degraded',
      reasons: [
        {
          code: 'api_polling_storm',
          severity: 'degraded',
          metric: 'api.top_frequency',
          value: 'GET /connections/:id/status (18699 次)',
          threshold: '>= 3000 次且 >= 500/h',
          message: '疑似高频轮询风暴：GET /connections/:id/status 累计调用 18699 次',
        },
        {
          code: 'dom_bloat',
          severity: 'warning',
          metric: 'dom.max',
          value: 'P95 9200 · 峰值 12500',
          threshold: '> 8000 节点',
          message: 'DOM 节点数超过 8k 警戒线',
        },
      ],
    },
    loaf: {
      count: 68,
      per_hour: 45.3,
      blocking_sec_per_hour: 12.4,
      blocking_total_sec: 18.6,
      max_ms: 480,
      blocking_max_ms: 430,
    },
    inp: {
      p50_ms: 85,
      p95_ms: 260,
      max_ms: 340,
      poor_count: 3,
      slow_count: 11,
      sample_count: 11,
    },
    heap: {
      p50_mb: 168.4,
      p95_mb: 312.5,
      max_mb: 380.2,
      sample_count: 42,
    },
    dom: {
      p50: 4200,
      p95: 9200,
      max: 12500,
      over_8k_samples: 6,
      sample_count: 42,
    },
    session_switches: {
      count: 14,
      p50_ms: 95,
      p95_ms: 280,
      max_ms: 360,
    },
    api: {
      source: 'app_log',
      app_log_available: true,
      total_requests: 19240,
      total_errors: 18,
      total_5xx: 5,
      top_by_frequency: [
        {
          route: 'GET /connections/:id/status',
          count: 18699,
          error_count: 0,
          count_5xx: 0,
          p50_ms: 8,
          p95_ms: 22,
          max_ms: 90,
          avg_kb: 0.4,
          source: 'app_log',
        },
        {
          route: 'GET /sessions',
          count: 320,
          error_count: 2,
          count_5xx: 0,
          p50_ms: 15,
          p95_ms: 60,
          max_ms: 150,
          avg_kb: 12.5,
          source: 'app_log',
        },
      ],
      top_by_p95: [
        {
          route: 'POST /sessions/:id/commands',
          count: 48,
          error_count: 5,
          count_5xx: 5,
          p50_ms: 420,
          p95_ms: 2450,
          max_ms: 3800,
          avg_kb: 4.2,
          source: 'app_log',
        },
      ],
      top_by_5xx: [
        {
          route: 'POST /sessions/:id/commands',
          count: 48,
          error_count: 5,
          count_5xx: 5,
          p50_ms: 420,
          p95_ms: 2450,
          max_ms: 3800,
          avg_kb: 4.2,
          source: 'app_log',
        },
      ],
    },
    trend: [
      {
        bucket_start: '2026-11-30T10:00:00Z',
        label: '10:00',
        samples: 14,
        loaf_count: 18,
        loaf_blocking_ms: 3200,
        inp_max_ms: 190,
        heap_max_mb: 240,
        dom_max: 7200,
        api_requests: 6200,
        api_5xx: 1,
      },
      {
        bucket_start: '2026-11-30T11:00:00Z',
        label: '11:00',
        samples: 28,
        loaf_count: 50,
        loaf_blocking_ms: 9200,
        inp_max_ms: 340,
        heap_max_mb: 380.2,
        dom_max: 12500,
        api_requests: 13040,
        api_5xx: 4,
      },
    ],
    server_runtime: {
      heap_alloc_mb: 38.5,
      goroutines: 76,
    },
    markdown_snapshot: '## Astrorder 性能自检摘要（最近 24h）\n- **健康等级**: **DEGRADED（性能退化）**',
    ...overrides,
  }
}

function renderPanel() {
  return render(
    <MantineProvider>
      <PerfTelemetryPanel />
    </MantineProvider>,
  )
}

beforeEach(() => {
  vi.clearAllMocks()
  mockedRequest.mockReset()
})

afterEach(() => {
  cleanup()
  vi.restoreAllMocks()
})

describe('PerfTelemetryPanel', () => {
  it('loads 24h dashboard, renders health reasons, 6 KPI cards, pure SVG trend bars, and API table', async () => {
    mockedRequest.mockResolvedValueOnce(makeDashboard())

    const { container } = renderPanel()

    await waitFor(() => {
      expect(screen.getByText('检测到明显性能退化或异常')).toBeInTheDocument()
    })
    expect(mockedRequest).toHaveBeenCalledWith('/telemetry/client-perf/dashboard?hours=24')

    // Health reasons
    expect(screen.getByText(/疑似高频轮询风暴/)).toBeInTheDocument()
    expect(screen.getByText(/DOM 节点数超过 8k 警戒线/)).toBeInTheDocument()

    // 6 KPI cards
    expect(screen.getByText('LoAF 频率')).toBeInTheDocument()
    expect(screen.getByText('45.3 次/h')).toBeInTheDocument()
    expect(screen.getByText('INP P95')).toBeInTheDocument()
    expect(screen.getByText('260 ms')).toBeInTheDocument()
    expect(screen.getByText('JS Heap', { selector: 'p' })).toBeInTheDocument()
    expect(screen.getByText('312.5 MB')).toBeInTheDocument()
    expect(screen.getByText('DOM 节点')).toBeInTheDocument()
    expect(screen.getByText('9,200')).toBeInTheDocument()
    expect(screen.getByText('会话切换延迟')).toBeInTheDocument()
    expect(screen.getByText('280 ms')).toBeInTheDocument()
    expect(screen.getByText('5xx 错误数')).toBeInTheDocument()

    // Pure-SVG trend bars
    const svg = screen.getByRole('img', { name: 'LoAF 主线程卡顿趋势图' })
    expect(svg.querySelectorAll('rect').length).toBe(2)

    // Switch trend metric to DOM & API/5xx
    fireEvent.click(screen.getByText('DOM', { selector: 'span' }))
    expect(screen.getByRole('img', { name: 'DOM 节点峰值趋势图' })).toBeInTheDocument()

    fireEvent.click(screen.getByText('API / 5xx', { selector: 'span' }))
    const apiSvg = screen.getByRole('img', { name: 'API 请求量与 5xx 错误趋势图' })
    expect(apiSvg.querySelectorAll('circle').length).toBe(2)

    // Top 10 API table defaults to frequency sort, and toggles to P95 and 5xx
    const table = container.querySelector('table')!
    expect(within(table).getByText('GET /connections/:id/status')).toBeInTheDocument()
    expect(within(table).queryByText('POST /sessions/:id/commands')).toBeNull()

    fireEvent.click(screen.getByText('按 P95 耗时', { selector: 'span' }))
    expect(within(table).getByText('POST /sessions/:id/commands')).toBeInTheDocument()
    expect(within(table).getByText('2450ms')).toBeInTheDocument()

    fireEvent.click(screen.getByText('按 5xx 错误', { selector: 'span' }))
    expect(within(table).getByText('POST /sessions/:id/commands')).toBeInTheDocument()
    expect(within(table).getByText('5 / 5')).toBeInTheDocument()
  })

  it('switches time window (1h / 6h / 24h) and supports manual refresh', async () => {
    mockedRequest
      .mockResolvedValueOnce(makeDashboard({ window_hours: 24 }))
      .mockResolvedValueOnce(makeDashboard({ window_hours: 1 }))
      .mockResolvedValueOnce(makeDashboard({ window_hours: 1 }))

    renderPanel()
    await waitFor(() => {
      expect(screen.getByText(/最近 24h ·/)).toBeInTheDocument()
    })

    fireEvent.click(screen.getByText('1h', { selector: 'span' }))
    await waitFor(() => {
      expect(mockedRequest).toHaveBeenCalledWith('/telemetry/client-perf/dashboard?hours=1')
      expect(screen.getByText(/最近 1h ·/)).toBeInTheDocument()
    })

    fireEvent.click(screen.getByRole('button', { name: '刷新' }))
    await waitFor(() => {
      expect(mockedRequest).toHaveBeenCalledTimes(3)
    })
  })

  it('confirms before clearing telemetry and reloads empty healthy state', async () => {
    const toastSpy = vi.spyOn(notifications, 'show').mockImplementation(() => '')
    const emptyHealthy = makeDashboard({
      sample_count: 0,
      client_count: 0,
      active_hours: 0,
      health: { grade: 'healthy', reasons: [] },
      api: {
        source: 'none',
        app_log_available: false,
        total_requests: 0,
        total_errors: 0,
        total_5xx: 0,
        top_by_frequency: [],
        top_by_p95: [],
        top_by_5xx: [],
      },
      trend: [],
    })
    mockedRequest
      .mockResolvedValueOnce(makeDashboard())
      .mockResolvedValueOnce({ ok: true, cleared: true })
      .mockResolvedValueOnce(emptyHealthy)

    renderPanel()
    await waitFor(() => {
      expect(screen.getByText('检测到明显性能退化或异常')).toBeInTheDocument()
    })

    // First click shows confirmation without calling DELETE yet
    fireEvent.click(screen.getByRole('button', { name: '清空遥测' }))
    expect(screen.getByText('确认清空本地性能遥测记录？')).toBeInTheDocument()
    expect(mockedRequest).toHaveBeenCalledTimes(1)

    // Cancel hides confirmation
    fireEvent.click(screen.getByRole('button', { name: '取消' }))
    expect(screen.queryByText('确认清空本地性能遥测记录？')).toBeNull()

    // Confirm triggers DELETE and refreshes
    fireEvent.click(screen.getByRole('button', { name: '清空遥测' }))
    fireEvent.click(screen.getByRole('button', { name: '确认清空' }))

    await waitFor(() => {
      expect(mockedRequest).toHaveBeenCalledWith('/telemetry/client-perf', { method: 'DELETE' })
      expect(screen.getByText('运行状态健康')).toBeInTheDocument()
    })
    expect(toastSpy).toHaveBeenCalledWith(
      expect.objectContaining({ color: 'teal', message: expect.stringContaining('已清空') }),
    )
  })

  it('copies markdown snapshot and dispatches troubleshoot quote + navigation events', async () => {
    const writeText = vi.fn().mockResolvedValue(undefined)
    Object.defineProperty(navigator, 'clipboard', {
      value: { writeText },
      configurable: true,
    })
    const toastSpy = vi.spyOn(notifications, 'show').mockImplementation(() => '')

    const quoted: Array<{ text?: string }> = []
    const navigated: Array<{ to?: string }> = []
    let closedSettings = false

    const onQuote = (e: Event) => quoted.push((e as CustomEvent<{ text?: string }>).detail)
    const onNav = (e: Event) => navigated.push((e as CustomEvent<{ to?: string }>).detail)
    const onClose = () => { closedSettings = true }

    window.addEventListener('astrorder:quote-to-composer', onQuote)
    window.addEventListener('astrorder:navigate', onNav)
    window.addEventListener('astrorder:close-settings', onClose)

    try {
      const fixture = makeDashboard()
      mockedRequest.mockResolvedValueOnce(fixture)

      renderPanel()
      await waitFor(() => {
        expect(screen.getByRole('button', { name: '复制诊断摘要' })).toBeInTheDocument()
      })

      fireEvent.click(screen.getByRole('button', { name: '复制诊断摘要' }))
      await waitFor(() => {
        expect(writeText).toHaveBeenCalledWith(fixture.markdown_snapshot)
        expect(screen.getByRole('button', { name: '已复制摘要' })).toBeInTheDocument()
      })

      fireEvent.click(screen.getByRole('button', { name: '带摘要去排查' }))
      await waitFor(() => {
        expect(quoted).toHaveLength(1)
        expect(quoted[0].text).toContain(fixture.markdown_snapshot)
        expect(navigated).toEqual([{ to: '/chat' }])
        expect(closedSettings).toBe(true)
      })
      expect(toastSpy).toHaveBeenCalled()
    } finally {
      window.removeEventListener('astrorder:quote-to-composer', onQuote)
      window.removeEventListener('astrorder:navigate', onNav)
      window.removeEventListener('astrorder:close-settings', onClose)
    }
  })

  it('shows error alert on fetch failure and recovers on retry', async () => {
    mockedRequest
      .mockRejectedValueOnce(new Error('network offline'))
      .mockResolvedValueOnce(makeDashboard({ health: { grade: 'healthy', reasons: [] } }))

    renderPanel()
    await waitFor(() => {
      expect(screen.getByText('性能诊断数据读取失败')).toBeInTheDocument()
      expect(screen.getByText('network offline')).toBeInTheDocument()
    })

    fireEvent.click(screen.getByRole('button', { name: '重试' }))
    await waitFor(() => {
      expect(screen.getByText('运行状态健康')).toBeInTheDocument()
    })
  })

  it('renders native desktop window metrics section when native_ui telemetry is present', async () => {
    mockedRequest.mockResolvedValueOnce(
      makeDashboard({
        health: { grade: 'healthy', reasons: [] },
        native_ui: {
          sample_count: 4,
          repainted_frames: 240,
          partial_frames: 45,
          jank_16ms_count: 2,
          severe_50ms_count: 0,
          jank_rate_pct: 0.8,
          frame_p50_ms: 1.1,
          frame_p95_ms: 3.6,
          frame_max_ms: 18.4,
          render_count: 5,
          render_p95_ms: 21.5,
          render_max_ms: 26.0,
          stream_flushes: 14,
          working_set_p95_mb: 118.4,
          working_set_max_mb: 132.0,
          private_p95_mb: 129.0,
          private_max_mb: 141.0,
          go_heap_p95_mb: 44.2,
          go_heap_max_mb: 52.0,
          windows: [
            {
              window: 'noosphere-chat',
              samples: 3,
              repainted_frames: 210,
              partial_frames: 40,
              jank_16ms_count: 2,
              severe_50ms_count: 0,
              jank_rate_pct: 1.0,
              frame_p50_ms: 1.1,
              frame_p95_ms: 3.6,
              frame_max_ms: 18.4,
              render_count: 5,
              render_p95_ms: 21.5,
              render_max_ms: 26.0,
              stream_flushes: 14,
              working_set_p95_mb: 118.4,
              working_set_max_mb: 132.0,
            },
          ],
        },
      }),
    )

    renderPanel()
    await waitFor(() => {
      expect(screen.getByText('原生桌面窗口指标')).toBeInTheDocument()
      expect(screen.getByText('3.6 ms')).toBeInTheDocument()
      expect(screen.getAllByText('118.4 MB').length).toBeGreaterThanOrEqual(2)
      expect(screen.getByText('识海会话')).toBeInTheDocument()
    })
  })
})
