import { useEffect, useState } from 'react'
import type { AstrorderPluginContext, StatusBarSlotContext } from '@astrorder/sdk'
import { COLAB_MEDIA_TYPE, COLAB_PANEL_ID, type ColabApiClient } from './api'
import { GpuChipIcon } from './icons'
import type { OverviewResponse } from './types'

interface ColabStatusPillProps extends StatusBarSlotContext {
  ctx: AstrorderPluginContext
  api: ColabApiClient
}

export function ColabStatusPill({ ctx, api, session }: ColabStatusPillProps) {
  const [overview, setOverview] = useState<OverviewResponse | null>(null)

  useEffect(() => {
    let active = true
    const load = () => {
      void api
        .getOverview(false)
        .then((ov) => {
          if (active) setOverview(ov)
        })
        .catch(() => {})
    }
    load()
    const timer = window.setInterval(load, 12000)
    return () => {
      active = false
      window.clearInterval(timer)
    }
  }, [api])

  if (!overview?.account?.connected) {
    return null
  }

  const activeRt = overview.runtimes[0]
  const queued = overview.active_queued
  const balance = overview.quota ? `剩 ${Math.round(overview.quota.current_balance).toLocaleString('en-US')} CU` : ''

  let dotClass = 'colab-status-dot--indigo'
  let text = balance ? `Colab · ${balance}` : 'Colab 已连接'
  let pulsing = false

  if (activeRt) {
    dotClass = 'colab-status-dot--green'
    pulsing = true
    const rate = `${(activeRt.approx_cu_per_hour || 0).toFixed(1)} CU/h`
    text = `Colab ${activeRt.accelerator} · ${rate}${balance ? ` · ${balance}` : ''}`
  } else if (queued > 0) {
    dotClass = 'colab-status-dot--amber'
    pulsing = true
    text = `Colab 抢卡中 (${queued})${balance ? ` · ${balance}` : ''}`
  }

  const handleOpen = () => {
    ctx.api.openPluginPanel(COLAB_PANEL_ID, {
      title: activeRt ? `Colab ${activeRt.accelerator}` : 'Colab 算力',
      mediaType: COLAB_MEDIA_TYPE,
      sessionId: session.id,
      agentId: session.agent_id,
      workspacePath: session.workspace || undefined,
      connectionId: session.connection_id || undefined,
    })
  }

  return (
    <button
      type="button"
      className={`colab-pill-btn ${activeRt || queued > 0 ? 'colab-pill-btn--active' : ''}`}
      onClick={handleOpen}
      title="点击展开右侧 Colab 算力监控、日志与一键释放面板"
    >
      <span className={`colab-status-dot ${dotClass} ${pulsing ? 'colab-pill-pulse' : ''}`} />
      <GpuChipIcon size={12} />
      <span>{text}</span>
    </button>
  )
}
