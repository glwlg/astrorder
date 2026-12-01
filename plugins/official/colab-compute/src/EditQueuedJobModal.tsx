import { useEffect, useMemo, useState } from 'react'
import { Modal, NumberInput, Stack, Switch, Text, TextInput, Textarea } from '@mantine/core'
import type { AstrorderPluginContext } from '@astrorder/sdk'
import type { ColabApiClient } from './api'
import type { AcceleratorSpec, ColabSettings, ComputeJob } from './types'

interface EditQueuedJobModalProps {
  job: ComputeJob | null
  onClose: () => void
  ctx: AstrorderPluginContext
  api: ColabApiClient
  settings?: ColabSettings
  catalog?: AcceleratorSpec[]
  onUpdated: (job: ComputeJob) => void
}

const FALLBACK_GPUS = [
  { id: 'G4', vram: '96 GB', rate: 11.20 },
  { id: 'H100', vram: '80 GB', rate: 18.05 },
  { id: 'A100', vram: '40/80 GB', rate: 10.99 },
  { id: 'L4', vram: '24 GB', rate: 4.82 },
  { id: 'T4', vram: '16 GB', rate: 1.96 },
]

function formatElapsedMin(createdAt?: string): number {
  if (!createdAt) return 0
  const ts = Date.parse(createdAt)
  if (Number.isNaN(ts)) return 0
  return Math.max(0, Math.floor((Date.now() - ts) / 60000))
}

function formatHoursMinutes(minutes: number): string {
  const m = Math.max(0, Math.floor(minutes))
  const h = Math.floor(m / 60)
  const r = m % 60
  if (h === 0) return `${r} 分钟`
  if (r === 0) return `${h} 小时`
  return `${h} 小时 ${r} 分钟`
}

function formatDeadlineClock(createdAt: string | undefined, maxWaitMinutes: number): string {
  if (maxWaitMinutes <= 0) return '跨天持续抢卡（不自动超时）'
  const base = createdAt ? Date.parse(createdAt) : Date.now()
  if (Number.isNaN(base)) return `${formatHoursMinutes(maxWaitMinutes)}后截止`
  const deadlineMs = base + maxWaitMinutes * 60000
  const remainMin = Math.ceil((deadlineMs - Date.now()) / 60000)
  const d = new Date(deadlineMs)
  const hh = String(d.getHours()).padStart(2, '0')
  const mm = String(d.getMinutes()).padStart(2, '0')
  const isTomorrow = d.getDate() !== new Date().getDate()
  const dayPrefix = isTomorrow ? '明天 ' : ''
  if (remainMin <= 0) {
    return `已超过当前排队时长（将在下一轮超时，建议延长时间或设为 0 持续抢卡）`
  }
  return `剩余约 ${formatHoursMinutes(remainMin)}（预计 ${dayPrefix}${hh}:${mm} 截止）`
}

export function EditQueuedJobModal({
  job,
  onClose,
  ctx,
  api,
  settings,
  catalog = [],
  onUpdated,
}: EditQueuedJobModalProps) {
  const [title, setTitle] = useState('')
  const [gpuPriority, setGpuPriority] = useState<string[]>(['G4'])
  const [maxWaitMinutes, setMaxWaitMinutes] = useState(0)
  const [highMem, setHighMem] = useState(true)
  const [mountDrive, setMountDrive] = useState(true)
  const [offPeakOnly, setOffPeakOnly] = useState(false)
  const [relayProtected, setRelayProtected] = useState(true)
  const [idleMinutes, setIdleMinutes] = useState(0)
  const [prompt, setPrompt] = useState('')
  const [probeNow, setProbeNow] = useState(false)
  const [saving, setSaving] = useState(false)

  useEffect(() => {
    if (!job) return
    setTitle(job.title || '')
    setGpuPriority(job.gpu_priority?.length ? [...job.gpu_priority] : ['G4'])
    setMaxWaitMinutes(job.max_wait_minutes ?? 0)
    setHighMem(Boolean(job.high_mem))
    setMountDrive(Boolean(job.mount_drive))
    setOffPeakOnly(Boolean(job.off_peak_only))
    setRelayProtected(Boolean(job.relay_protected))
    setIdleMinutes(job.idle_release_minutes ?? 0)
    setPrompt(job.prompt || '')
    setProbeNow(false)
  }, [job])

  const gpuChoices = useMemo(() => {
    const byId = new Map(catalog.map((c) => [c.id, c]))
    return FALLBACK_GPUS.map((f) => {
      const live = byId.get(f.id)
      const rate = live?.approx_cu_per_hour ?? f.rate
      const vram = live?.vram_label || f.vram
      const prefix = live?.rate_measured ? '' : '~'
      return {
        id: f.id,
        label: `${f.id} (${vram} · ${prefix}${rate.toFixed(2)} CU/h)`,
      }
    })
  }, [catalog])

  const elapsedMin = formatElapsedMin(job?.created_at)

  const toggleGpu = (gpuId: string) => {
    setGpuPriority((prev) => {
      if (prev.includes(gpuId)) {
        return prev.length > 1 ? prev.filter((g) => g !== gpuId) : prev
      }
      return [...prev, gpuId]
    })
  }

  const moveGpu = (idx: number, delta: -1 | 1) => {
    setGpuPriority((prev) => {
      const next = [...prev]
      const target = idx + delta
      if (target < 0 || target >= next.length) return prev
      const [item] = next.splice(idx, 1)
      next.splice(target, 0, item)
      return next
    })
  }

  const handleSave = async () => {
    if (!job) return
    setSaving(true)
    try {
      const updated = await api.updateJob(job.id, {
        title: title.trim() || job.title,
        gpu_priority: gpuPriority,
        high_mem: highMem,
        mount_drive: mountDrive,
        max_wait_minutes: maxWaitMinutes,
        off_peak_only: offPeakOnly,
        relay_protected: relayProtected,
        auto_stop_on_complete: relayProtected ? false : Boolean(job.auto_stop_on_complete),
        idle_release_minutes: idleMinutes,
        prompt: prompt.trim(),
        probe_now: probeNow,
      })
      onUpdated(updated)
      onClose()
      ctx.api.notify({
        title: '排队参数已热更新',
        message:
          updated.max_wait_minutes === 0
            ? `卡型：${updated.gpu_priority.join(' → ')} · 已设为持续抢卡（不超时）`
            : `卡型：${updated.gpu_priority.join(' → ')} · 最长排队 ${formatHoursMinutes(updated.max_wait_minutes)}`,
        color: 'teal',
      })
    } catch (err) {
      ctx.api.notify({
        title: '调整排队参数失败',
        message: err instanceof Error ? err.message : String(err),
        color: 'red',
      })
    } finally {
      setSaving(false)
    }
  }

  const willExpireImmediately =
    maxWaitMinutes > 0 && elapsedMin >= maxWaitMinutes

  return (
    <Modal
      opened={Boolean(job)}
      onClose={() => {
        if (!saving) onClose()
      }}
      title={<span style={{ fontWeight: 650, fontSize: 15 }}>调整排队任务参数（热生效 · 不断队）</span>}
      centered
      size="lg"
    >
      {job && (
        <Stack gap="sm">
          <div
            className="colab-inset-strip"
            style={{
              flexDirection: 'column',
              alignItems: 'stretch',
              gap: 4,
              borderColor: willExpireImmediately ? 'rgba(180, 83, 9, 0.45)' : undefined,
              background: willExpireImmediately ? 'rgba(245, 158, 11, 0.08)' : undefined,
            }}
          >
            <div style={{ display: 'flex', alignItems: 'center', justifyContent: 'space-between', gap: 8, flexWrap: 'wrap' }}>
              <span style={{ fontWeight: 600, fontSize: 12.5 }}>
                已排队 {formatHoursMinutes(elapsedMin)}（第 {job.attempt_count} 轮探测）
              </span>
              <span className="colab-mono" style={{ fontSize: 11, color: 'var(--cb-ink-muted)' }}>
                {job.id}
              </span>
            </div>
            <Text size="xs" style={{ color: willExpireImmediately ? 'var(--cb-amber)' : 'var(--cb-ink-secondary)' }}>
              当前设置：{formatDeadlineClock(job.created_at, maxWaitMinutes)}
            </Text>
          </div>

          <TextInput
            size="xs"
            label="任务名称"
            value={title}
            onChange={(e) => setTitle(e.currentTarget.value)}
          />

          {/* Max wait quick presets + custom minutes */}
          <div>
            <Text size="xs" fw={600} mb={6}>最长排队时长（设为 0 = 持续抢卡直到抢到）</Text>
            <div style={{ display: 'flex', flexWrap: 'wrap', gap: 6, marginBottom: 8 }}>
              {[
                { label: '持续抢卡（不超时）', minutes: 0 },
                { label: '共 4 小时', minutes: 240 },
                { label: '共 8 小时', minutes: 480 },
                { label: '共 12 小时', minutes: 720 },
                { label: '共 24 小时', minutes: 1440 },
                { label: '从现在起再抢 +2h', minutes: elapsedMin + 120 },
              ].map((preset) => {
                const active = maxWaitMinutes === preset.minutes
                return (
                  <button
                    key={preset.label}
                    type="button"
                    className={`colab-btn colab-btn--sm ${active ? 'colab-btn--primary' : ''}`}
                    onClick={() => setMaxWaitMinutes(preset.minutes)}
                  >
                    {preset.label}
                  </button>
                )
              })}
            </div>
            <div style={{ display: 'grid', gridTemplateColumns: 'repeat(auto-fit, minmax(180px, 1fr))', gap: 10 }}>
              <NumberInput
                size="xs"
                label="自定义最长排队（分钟，0 = 无限）"
                min={0}
                max={43200}
                value={maxWaitMinutes}
                onChange={(v) => setMaxWaitMinutes(v === '' ? 0 : Math.max(0, Number(v) || 0))}
              />
              <NumberInput
                size="xs"
                label="抢到后空载自动释放（分钟，0 = 不自动释放）"
                min={0}
                max={360}
                value={idleMinutes}
                onChange={(v) => setIdleMinutes(v === '' ? 0 : Math.max(0, Number(v) || 0))}
              />
            </div>
          </div>

          {/* Priority fallback chain */}
          <div>
            <div style={{ display: 'flex', justifyContent: 'space-between', marginBottom: 6 }}>
              <Text size="xs" fw={600}>抢卡卡型与降级链（修改后会立即按新卡型探测）</Text>
              <Text size="xs" c="dimmed">可临时加上 A100 / H100 兜底</Text>
            </div>
            <div style={{ display: 'flex', flexWrap: 'wrap', gap: 6, alignItems: 'center', marginBottom: 8 }}>
              {gpuPriority.map((gpuId, idx) => (
                <div key={gpuId} style={{ display: 'inline-flex', alignItems: 'center', gap: 4 }}>
                  <span className={`colab-chip ${idx === 0 ? 'colab-chip--accent' : ''}`}>
                    {idx + 1}. {gpuId}
                    {idx > 0 && (
                      <button
                        type="button"
                        onClick={() => moveGpu(idx, -1)}
                        style={{ border: 'none', background: 'none', cursor: 'pointer', padding: '0 2px', color: 'inherit' }}
                        title="提前优先级"
                      >
                        ↑
                      </button>
                    )}
                    {gpuPriority.length > 1 && (
                      <button
                        type="button"
                        onClick={() => toggleGpu(gpuId)}
                        style={{ border: 'none', background: 'none', cursor: 'pointer', padding: '0 2px', color: 'inherit' }}
                        title="移除"
                      >
                        ×
                      </button>
                    )}
                  </span>
                  {idx < gpuPriority.length - 1 && <span style={{ color: '#868e96', fontSize: 11 }}>→</span>}
                </div>
              ))}
            </div>
            <div style={{ display: 'flex', flexWrap: 'wrap', gap: 6 }}>
              {gpuChoices.filter((g) => !gpuPriority.includes(g.id)).map((g) => (
                <button
                  key={g.id}
                  type="button"
                  className="colab-btn colab-btn--sm"
                  onClick={() => toggleGpu(g.id)}
                >
                  + {g.label}
                </button>
              ))}
            </div>
          </div>

          <Textarea
            size="xs"
            label="抢到卡后下发给 Bot / 会话的任务说明（Prompt）"
            minRows={3}
            autosize
            value={prompt}
            onChange={(e) => setPrompt(e.currentTarget.value)}
          />

          <div
            style={{
              padding: 12,
              borderRadius: 10,
              border: '1px solid var(--cb-border)',
              background: 'var(--cb-canvas)',
            }}
          >
            <Stack gap={8}>
              <Switch
                size="xs"
                label="开启「多 Bot 接力防误关保护」（默认不自动释放 GPU）"
                checked={relayProtected}
                onChange={(e) => setRelayProtected(e.currentTarget.checked)}
              />
              <Switch
                size="xs"
                label="High-RAM 高内存实例（推荐视频/大模型）"
                checked={highMem}
                onChange={(e) => setHighMem(e.currentTarget.checked)}
              />
              <Switch
                size="xs"
                label="抢到后自动挂载 Google Drive 模型缓存"
                checked={mountDrive}
                onChange={(e) => setMountDrive(e.currentTarget.checked)}
              />
              <Switch
                size="xs"
                label={`仅低峰时段错峰抢卡 (${settings?.off_peak_start_hour ?? 8}:00-${settings?.off_peak_end_hour ?? 20}:00)`}
                checked={offPeakOnly}
                onChange={(e) => setOffPeakOnly(e.currentTarget.checked)}
              />
              <Switch
                size="xs"
                label="保存后立即触发一轮探测（跳过当前退避倒计时）"
                checked={probeNow}
                onChange={(e) => setProbeNow(e.currentTarget.checked)}
              />
            </Stack>
          </div>

          <div style={{ display: 'flex', justifyContent: 'flex-end', gap: 8, marginTop: 4 }}>
            <button type="button" className="colab-btn" onClick={onClose} disabled={saving}>
              取消
            </button>
            <button
              type="button"
              className="colab-btn colab-btn--primary"
              onClick={() => void handleSave()}
              disabled={saving}
            >
              {saving ? '保存中…' : '保存调整并热生效'}
            </button>
          </div>
        </Stack>
      )}
    </Modal>
  )
}
