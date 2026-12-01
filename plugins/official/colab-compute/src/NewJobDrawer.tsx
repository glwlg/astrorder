import { useEffect, useMemo, useState } from 'react'
import { Drawer, NumberInput, SegmentedControl, Select, Stack, Switch, Text, TextInput, Textarea } from '@mantine/core'
import type { AstrorderPluginContext } from '@astrorder/sdk'
import type { ColabApiClient } from './api'
import type {
  AcceleratorSpec,
  BotOption,
  ColabSettings,
  ComputeJob,
  CreateJobPayload,
  HandoffRuntimeResponse,
  RuntimeInstance,
} from './types'

function pickPreferredBotForTemplate(bots: BotOption[], tpl: 'minimax_h3' | 'small_model' | 'custom'): string {
  if (bots.length === 0) return ''
  if (tpl === 'minimax_h3') {
    const videoMatch = bots.find((b) => {
      const haystack = `${b.name} ${b.slug} ${b.description || ''} ${b.workspace || ''} ${(b.tags || []).join(' ')}`.toLowerCase()
      return haystack.includes('视频') || haystack.includes('video') || haystack.includes('media') || haystack.includes('剪辑')
    })
    if (videoMatch) return videoMatch.id
  }
  return bots[0].id
}

interface NewJobDrawerProps {
  opened: boolean
  onClose: () => void
  ctx: AstrorderPluginContext
  api: ColabApiClient
  settings: ColabSettings
  runtimes?: RuntimeInstance[]
  catalog?: AcceleratorSpec[]
  balanceCU?: number
  onCreated: (job: ComputeJob) => void
  onHandedOff?: (result: HandoffRuntimeResponse) => void
}

const FALLBACK_GPUS = [
  { id: 'G4', vram: '96 GB', rate: 11.20 },
  { id: 'H100', vram: '80 GB', rate: 18.05 },
  { id: 'A100', vram: '40/80 GB', rate: 10.99 },
  { id: 'L4', vram: '24 GB', rate: 4.82 },
  { id: 'T4', vram: '16 GB', rate: 1.96 },
]

const TEMPLATES: Array<{
  id: 'minimax_h3' | 'small_model' | 'custom'
  title: string
  badge: string
  desc: string
  gpus: string[]
  defaultTitle: string
  defaultPrompt: string
}> = [
  {
    id: 'minimax_h3',
    title: 'MiniMax H3 视频生成',
    badge: '推荐 G4 96GB',
    desc: '自动挂载 Drive 权重缓存，大显存跑视频推理并回传 1080p MP4',
    gpus: ['G4', 'H100', 'A100'],
    defaultTitle: 'MiniMax H3 视频生成任务',
    defaultPrompt: '使用 MiniMax H3 生成 10 秒 1080p 宣传片片段，输出保存到 ./output/h3_demo.mp4',
  },
  {
    id: 'small_model',
    title: '小模型推理 / LoRA 微调',
    badge: '推荐 L4 24GB / A100',
    desc: '适合 Qwen / Llama 8B-14B 微调、量化推理或评测，省额度且卡池充裕',
    gpus: ['L4', 'A100', 'G4', 'T4'],
    defaultTitle: '小模型推理 / 微调任务',
    defaultPrompt: '在 Colab GPU 上运行小模型推理/微调脚本，完成后将权重和评测报告拉回工作区',
  },
  {
    id: 'custom',
    title: '自定义 Python / Notebook',
    badge: '通用环境',
    desc: '直接运行自定义 Python / !shell 脚本，或抢到卡后交由 Agent 接管调试',
    gpus: ['G4', 'A100', 'L4'],
    defaultTitle: 'Colab 自定义 GPU 任务',
    defaultPrompt: '',
  },
]

export function NewJobDrawer({
  opened,
  onClose,
  ctx,
  api,
  settings,
  runtimes = [],
  catalog = [],
  balanceCU,
  onCreated,
  onHandedOff,
}: NewJobDrawerProps) {
  const sessions = ctx.api.getSessions()
  const activeSession = ctx.api.getActiveSession()

  const [mode, setMode] = useState<'agent_managed' | 'script' | 'interactive'>('agent_managed')
  const [gpuSource, setGpuSource] = useState<'reuse' | 'acquire'>(runtimes.length > 0 ? 'reuse' : 'acquire')
  const [reuseEndpoint, setReuseEndpoint] = useState<string>(runtimes[0]?.endpoint || '')
  const [resetKernelOnReuse, setResetKernelOnReuse] = useState(true)
  const [relayProtected, setRelayProtected] = useState(true)
  const [template, setTemplate] = useState<'minimax_h3' | 'small_model' | 'custom'>('minimax_h3')
  const [title, setTitle] = useState('MiniMax H3 视频生成任务')
  const [prompt, setPrompt] = useState(TEMPLATES[0].defaultPrompt)
  const [script, setScript] = useState('')
  const [artifactPaths, setArtifactPaths] = useState('/content/output.mp4')
  const [outputDir, setOutputDir] = useState('output')
  const [gpuPriority, setGpuPriority] = useState<string[]>(['G4', 'H100', 'A100'])
  const [highMem, setHighMem] = useState(settings.default_high_mem)
  const [mountDrive, setMountDrive] = useState(true)
  const [offPeakOnly, setOffPeakOnly] = useState(settings.off_peak_only)
  const [maxWaitMinutes, setMaxWaitMinutes] = useState(settings.max_wait_minutes)
  const [autoStop, setAutoStop] = useState(false)
  const [idleMinutes, setIdleMinutes] = useState(settings.idle_release_minutes)
  const [notifySession, setNotifySession] = useState(settings.notify_session_on_event)
  const [selectedSessionKey, setSelectedSessionKey] = useState<string>(
    activeSession ? `${activeSession.agent_id}::${activeSession.id}` : '',
  )
  const [bots, setBots] = useState<BotOption[]>([])
  const [loadingBots, setLoadingBots] = useState(false)
  const [handoffTarget, setHandoffTarget] = useState<'bot' | 'session'>('bot')
  const [selectedBotId, setSelectedBotId] = useState<string>('')
  const [userPickedBot, setUserPickedBot] = useState(false)
  const [submitting, setSubmitting] = useState(false)

  useEffect(() => {
    if (!opened) return
    setMaxWaitMinutes(settings.max_wait_minutes)
    setIdleMinutes(settings.idle_release_minutes)
    setAutoStop(Boolean(settings.auto_stop_on_complete))
    setRelayProtected(!settings.auto_stop_on_complete)
    if (runtimes.length > 0) {
      setGpuSource('reuse')
      setReuseEndpoint((prev) =>
        prev && runtimes.some((r) => r.endpoint === prev) ? prev : runtimes[0].endpoint,
      )
    } else {
      setGpuSource('acquire')
      setReuseEndpoint('')
    }
    const cur = ctx.api.getActiveSession()
    if (cur && !selectedSessionKey) {
      setSelectedSessionKey(`${cur.agent_id}::${cur.id}`)
    }
    let alive = true
    setLoadingBots(true)
    void api
      .listBots()
      .then((list) => {
        if (!alive) return
        setBots(list)
        if (list.length > 0) {
          setSelectedBotId((prev) => {
            if (prev && list.some((b) => b.id === prev)) return prev
            return pickPreferredBotForTemplate(list, template)
          })
        } else {
          setHandoffTarget('session')
        }
      })
      .catch(() => {
        if (!alive) return
        setBots([])
      })
      .finally(() => {
        if (alive) setLoadingBots(false)
      })
    return () => {
      alive = false
    }
  }, [opened, api, ctx]) // eslint-disable-line react-hooks/exhaustive-deps

  const selectTemplate = (id: 'minimax_h3' | 'small_model' | 'custom') => {
    setTemplate(id)
    const spec = TEMPLATES.find((t) => t.id === id)
    if (!spec) return
    setTitle(spec.defaultTitle)
    setGpuPriority(spec.gpus)
    if (spec.defaultPrompt) {
      setPrompt(spec.defaultPrompt)
    }
    if (!userPickedBot && bots.length > 0) {
      setSelectedBotId(pickPreferredBotForTemplate(bots, id))
    }
  }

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

  const selectedBot = useMemo(
    () => bots.find((b) => b.id === selectedBotId) || null,
    [bots, selectedBotId],
  )

  const canReuseLiveGpu = mode === 'agent_managed' && runtimes.length > 0
  const isReusingLiveGpu = canReuseLiveGpu && gpuSource === 'reuse' && Boolean(reuseEndpoint)
  const selectedReuseRuntime = useMemo(
    () => runtimes.find((r) => r.endpoint === reuseEndpoint) || runtimes[0] || null,
    [runtimes, reuseEndpoint],
  )

  const handleSubmit = async () => {
    const useBotHandoff = mode === 'agent_managed' && handoffTarget === 'bot'
    if (mode === 'agent_managed') {
      if (useBotHandoff && !selectedBotId) {
        ctx.api.notify({
          title: '请选择接收任务的专业 Bot',
          message: '请先选择一个目标 Bot，或切换为「唤醒现有会话」，否则抢到 GPU 后将无人接管。',
          color: 'yellow',
        })
        return
      }
      if (!useBotHandoff && !selectedSessionKey) {
        ctx.api.notify({
          title: '请选择要唤醒的 Agent 会话',
          message: '请先选择一个现有会话，或切换为「交给专业 Bot」，否则抢到 GPU 后将无人接管。',
          color: 'yellow',
        })
        return
      }
      if (!prompt.trim()) {
        ctx.api.notify({
          title: '请填写任务需求说明',
          message: '请说明希望 Bot / Agent 执行的具体任务。',
          color: 'yellow',
        })
        return
      }
    }

    setSubmitting(true)
    try {
      const matchedSession = sessions.find(
        (s) => `${s.agent_id}::${s.id}` === selectedSessionKey,
      )

      if (isReusingLiveGpu && selectedReuseRuntime) {
        const res = await api.handoffRuntime(selectedReuseRuntime.endpoint, {
          target_bot_id: useBotHandoff ? selectedBotId : undefined,
          workspace: useBotHandoff
            ? selectedBot?.workspace || undefined
            : matchedSession?.workspace || undefined,
          connection_id: useBotHandoff
            ? selectedBot?.connection_id || undefined
            : matchedSession?.connection_id || undefined,
          agent_id: useBotHandoff ? undefined : matchedSession?.agent_id,
          session_id: useBotHandoff ? undefined : matchedSession?.id,
          title: title.trim() || undefined,
          prompt: prompt.trim(),
          output_dir: outputDir.trim() || 'output',
          reset_kernel: resetKernelOnReuse,
          keep_gpu_alive: relayProtected,
        })
        if (onHandedOff) {
          onHandedOff(res)
        } else {
          onCreated(res.job)
        }
        onClose()
        ctx.api.notify({
          title: `已直接复用在线 ${selectedReuseRuntime.accelerator}`,
          message: res.job.target_bot_name
            ? `已交接给 Bot「${res.job.target_bot_name}」（第 ${res.runtime.relay_count || 2} 棒），无需重新抢卡。`
            : `已唤醒目标会话接力执行（第 ${res.runtime.relay_count || 2} 棒），无需重新抢卡。`,
          color: 'teal',
        })
        return
      }

      const payload: CreateJobPayload = {
        title: title.trim() || undefined,
        mode,
        template,
        gpu_priority: gpuPriority,
        high_mem: highMem,
        mount_drive: mountDrive,
        drive_cache_dir: settings.drive_cache_dir,
        prompt: prompt.trim() || undefined,
        script: mode === 'script' ? script : undefined,
        artifact_paths:
          mode === 'script'
            ? artifactPaths
                .split(',')
                .map((s) => s.trim())
                .filter(Boolean)
            : undefined,
        output_dir: outputDir.trim() || 'output',
        target_bot_id: useBotHandoff ? selectedBotId : undefined,
        workspace: useBotHandoff
          ? selectedBot?.workspace || undefined
          : matchedSession?.workspace || undefined,
        connection_id: useBotHandoff
          ? selectedBot?.connection_id || undefined
          : matchedSession?.connection_id || undefined,
        agent_id: useBotHandoff ? undefined : matchedSession?.agent_id,
        session_id: useBotHandoff ? undefined : matchedSession?.id,
        max_wait_minutes: maxWaitMinutes,
        off_peak_only: offPeakOnly,
        auto_stop_on_complete: relayProtected ? false : autoStop,
        relay_protected: relayProtected,
        idle_release_minutes: idleMinutes,
        notify_session: notifySession,
      }

      const job = await api.createJob(payload)
      onCreated(job)
      onClose()
      ctx.api.notify({
        title: '已加入智能抢卡队列',
        message: job.target_bot_name
          ? `优先链：${job.gpu_priority.join(' → ')} · 抢到卡后将自动派单给 Bot「${job.target_bot_name}」。`
          : `优先链：${job.gpu_priority.join(' → ')} · 抢到卡后将自动通知并接管执行。`,
        color: 'teal',
      })
    } catch (err) {
      ctx.api.notify({
        title: isReusingLiveGpu ? '接力复用 GPU 失败' : '创建算力任务失败',
        message: err instanceof Error ? err.message : String(err),
        color: 'red',
      })
    } finally {
      setSubmitting(false)
    }
  }

  const botOptions = bots.map((b) => ({
    value: b.id,
    label: `${b.name}${b.workspace ? ` · ${b.workspace}` : ''}${b.default_model ? ` (${b.default_model})` : ''}`,
  }))

  const sessionOptions = sessions.slice(0, 40).map((s) => ({
    value: `${s.agent_id}::${s.id}`,
    label: `${s.title || s.id} (${s.workspace || s.agent_id})`,
  }))

  const gpuChoices = useMemo(() => {
    const byId = new Map(catalog.map((c) => [c.id, c]))
    return FALLBACK_GPUS.map((f) => {
      const live = byId.get(f.id)
      const rate = live?.approx_cu_per_hour ?? f.rate
      const vram = live?.vram_label || f.vram
      const prefix = live?.rate_measured ? '' : '~'
      return {
        id: f.id,
        rate,
        measured: Boolean(live?.rate_measured),
        label: `${f.id} (${vram} · ${prefix}${rate.toFixed(2)} CU/h)`,
      }
    })
  }, [catalog])

  const primaryGpu = gpuPriority[0] || 'G4'
  const primaryChoice = gpuChoices.find((g) => g.id === primaryGpu)
  const approxRate = primaryChoice?.rate ?? 11.20
  const primaryMeasured = Boolean(primaryChoice?.measured)

  return (
    <Drawer
      opened={opened}
      onClose={onClose}
      position="right"
      size={560}
      title={
        <div>
          <div style={{ display: 'flex', alignItems: 'center', gap: 8 }}>
            <span className="colab-status-dot colab-status-dot--indigo" />
            <span style={{ fontWeight: 650, fontSize: 15 }}>新建 Agent 算力任务</span>
          </div>
          <Text size="xs" c="dimmed" mt={2}>
            只需选好目标模型与需求，星序自动抢卡、挂载 Drive 缓存、执行并回传产物（默认不自动释放，支持多 Bot 接力复用）
          </Text>
        </div>
      }
      styles={{
        content: { display: 'flex', flexDirection: 'column' },
        body: { flex: 1, overflowY: 'auto', paddingBottom: 24 },
      }}
    >
      <Stack gap={14}>
        <SegmentedControl
          size="xs"
          fullWidth
          value={mode}
          onChange={(v) => setMode(v as 'agent_managed' | 'script' | 'interactive')}
          data={[
            { value: 'agent_managed', label: '交给 Agent 全托管 (推荐)' },
            { value: 'script', label: '执行自定义脚本' },
            { value: 'interactive', label: '仅抢卡交互使用' },
          ]}
        />

        {canReuseLiveGpu && (
          <div
            style={{
              padding: 12,
              borderRadius: 10,
              border: '1px solid rgba(21, 128, 61, 0.3)',
              background: 'rgba(21, 128, 61, 0.06)',
              display: 'flex',
              flexDirection: 'column',
              gap: 8,
            }}
          >
            <div style={{ display: 'flex', alignItems: 'center', justifyContent: 'space-between', gap: 8 }}>
              <Text size="xs" fw={650} style={{ color: '#15803d' }}>
                当前已有 {runtimes.length} 台在线 GPU，可直接多 Bot 接力复用（0 秒免排队）
              </Text>
              <span className="colab-chip colab-chip--accent">省额度防限流</span>
            </div>
            <SegmentedControl
              size="xs"
              fullWidth
              value={gpuSource}
              onChange={(v) => setGpuSource(v as 'reuse' | 'acquire')}
              data={[
                { value: 'reuse', label: `复用当前在线 GPU (${selectedReuseRuntime?.accelerator || 'GPU'})` },
                { value: 'acquire', label: '另起新卡排队抢卡' },
              ]}
            />
            {gpuSource === 'reuse' && runtimes.length > 1 && (
              <Select
                size="xs"
                label="选择要接力复用的在线实例"
                data={runtimes.map((r) => ({
                  value: r.endpoint,
                  label: `${r.accelerator} (${r.machine_shape}) · ${r.endpoint}${r.bound_bot_name ? ` · 当前：Bot「${r.bound_bot_name}」` : ''}`,
                }))}
                value={reuseEndpoint || null}
                onChange={(v) => setReuseEndpoint(v || runtimes[0].endpoint)}
              />
            )}
          </div>
        )}

        {/* Template selector */}
        <div>
          <div style={{ display: 'flex', justifyContent: 'space-between', marginBottom: 6 }}>
            <Text size="xs" fw={600}>任务模板快捷选择</Text>
            <Text size="xs" c="dimmed">自动匹配推荐卡型与缓存</Text>
          </div>
          <Stack gap={8}>
            {TEMPLATES.map((tpl) => {
              const selected = template === tpl.id
              return (
                <div
                  key={tpl.id}
                  role="button"
                  tabIndex={0}
                  className={`colab-template-card ${selected ? 'colab-template-card--selected' : ''}`}
                  onClick={() => selectTemplate(tpl.id)}
                  onKeyDown={(e) => {
                    if (e.key === 'Enter' || e.key === ' ') selectTemplate(tpl.id)
                  }}
                >
                  <div style={{ display: 'flex', alignItems: 'center', justifyContent: 'space-between', gap: 8 }}>
                    <Text size="xs" fw={600}>{tpl.title}</Text>
                    <span className={`colab-chip ${selected ? 'colab-chip--accent' : ''}`}>{tpl.badge}</span>
                  </div>
                  <Text size="xs" c="dimmed" mt={4}>{tpl.desc}</Text>
                </div>
              )
            })}
          </Stack>
        </div>

        <TextInput
          size="xs"
          label="任务名称"
          value={title}
          onChange={(e) => setTitle(e.currentTarget.value)}
        />

        {mode === 'agent_managed' ? (
          <div
            style={{
              padding: 12,
              borderRadius: 10,
              border: '1px solid var(--cb-border, #e4e6eb)',
              background: 'var(--cb-canvas, #f8f9fb)',
              display: 'flex',
              flexDirection: 'column',
              gap: 10,
            }}
          >
            <div style={{ display: 'flex', alignItems: 'center', justifyContent: 'space-between', gap: 8 }}>
              <Text size="xs" fw={600}>抢到卡后交给谁执行 *</Text>
              <Text size="xs" c="dimmed">带着 GPU 与 Drive 缓存自动派发</Text>
            </div>
            <SegmentedControl
              size="xs"
              fullWidth
              value={handoffTarget}
              onChange={(v) => setHandoffTarget(v as 'bot' | 'session')}
              data={[
                { value: 'bot', label: `交给专业 Bot (${bots.length})` },
                { value: 'session', label: `唤醒现有会话 (${sessionOptions.length})` },
              ]}
            />
            {handoffTarget === 'bot' ? (
              bots.length > 0 ? (
                <>
                  <Select
                    size="xs"
                    withAsterisk
                    label="目标专业 Bot"
                    description="抢到卡并挂载好 Drive 缓存后，自动向该 Bot 派单并在其专属工作区执行"
                    placeholder={loadingBots ? '正在加载 Bot 列表…' : '选择要派单的专业 Bot'}
                    searchable
                    data={botOptions}
                    value={selectedBotId || null}
                    onChange={(v) => {
                      setUserPickedBot(true)
                      setSelectedBotId(v || '')
                    }}
                  />
                  {selectedBot && (
                    <div className="colab-inset-strip" style={{ fontSize: 11.5, padding: '8px 10px' }}>
                      <span style={{ color: 'var(--cb-ink-secondary)', minWidth: 0, overflow: 'hidden', textOverflow: 'ellipsis', whiteSpace: 'nowrap' }}>
                        {selectedBot.description || `工作区：${selectedBot.workspace || '默认工作区'}`}
                      </span>
                      {selectedBot.default_agent_id && (
                        <span className="colab-chip">{selectedBot.default_agent_id}</span>
                      )}
                    </div>
                  )}
                </>
              ) : (
                <div className="colab-inset-strip" style={{ fontSize: 11.5 }}>
                  <span style={{ color: 'var(--cb-ink-secondary)' }}>
                    {loadingBots ? '正在加载专业 Bot 列表…' : '尚未创建专业 Bot，可切换为「唤醒现有会话」或前往「Bot」页面创建。'}
                  </span>
                  {!loadingBots && (
                    <button
                      type="button"
                      className="colab-btn colab-btn--sm"
                      onClick={() => {
                        onClose()
                        ctx.api.navigate('/bots')
                      }}
                    >
                      去创建 Bot
                    </button>
                  )}
                </div>
              )
            ) : (
              <Select
                size="xs"
                withAsterisk
                label="唤醒的现有 Agent 会话与工作区"
                description="抢到卡后带着下方需求唤醒该会话，产物直接回传到此工作区"
                placeholder="请选择一个现有会话"
                searchable
                data={sessionOptions}
                value={selectedSessionKey || null}
                onChange={(v) => setSelectedSessionKey(v || '')}
              />
            )}
          </div>
        ) : (
          sessionOptions.length > 0 && (
            <Select
              size="xs"
              label="通知的 Agent 会话与回传工作区（可选）"
              description="任务完成后将产物拉回该工作区并通知对应会话"
              searchable
              clearable
              data={sessionOptions}
              value={selectedSessionKey || null}
              onChange={(v) => setSelectedSessionKey(v || '')}
            />
          )
        )}

        {mode !== 'script' ? (
          <Textarea
            size="xs"
            withAsterisk={mode === 'agent_managed'}
            label={
              mode === 'agent_managed'
                ? handoffTarget === 'bot'
                  ? '任务需求说明（抢到卡后连同 GPU 派单给所选 Bot）'
                  : '任务需求说明（抢到卡后连同 GPU 唤醒所选会话）'
                : '备注说明（可选）'
            }
            minRows={3}
            value={prompt}
            onChange={(e) => setPrompt(e.currentTarget.value)}
            placeholder="例如：帮我用 MiniMax H3 渲染 10 秒宣传片并把 mp4 拉回 output 目录，完成后释放 GPU..."
          />
        ) : (
          <>
            <Textarea
              size="xs"
              label="远端执行脚本（支持 Python 或 !shell 命令）"
              minRows={5}
              value={script}
              onChange={(e) => setScript(e.currentTarget.value)}
              placeholder={"!nvidia-smi\nimport torch\nprint('CUDA:', torch.cuda.is_available())"}
              styles={{ input: { fontFamily: 'var(--cb-mono)', fontSize: 12 } }}
            />
            <div style={{ display: 'grid', gridTemplateColumns: '1.4fr 1fr', gap: 10 }}>
              <TextInput
                size="xs"
                label="待拉回远端产物路径（逗号分隔）"
                value={artifactPaths}
                onChange={(e) => setArtifactPaths(e.currentTarget.value)}
                styles={{ input: { fontFamily: 'var(--cb-mono)', fontSize: 11.5 } }}
              />
              <TextInput
                size="xs"
                label="工作区输出子目录"
                value={outputDir}
                onChange={(e) => setOutputDir(e.currentTarget.value)}
                styles={{ input: { fontFamily: 'var(--cb-mono)', fontSize: 11.5 } }}
              />
            </div>
          </>
        )}

        {isReusingLiveGpu ? (
          <div
            style={{
              padding: 12,
              borderRadius: 10,
              border: '1px solid var(--cb-border, #e4e6eb)',
              background: 'var(--cb-canvas, #f8f9fb)',
            }}
          >
            <Text size="xs" fw={600} mb={8}>多 Bot 接力复用选项</Text>
            <Stack gap={8}>
              <Switch
                size="xs"
                label="交接前自动重启远端 Jupyter Kernel 释放显存（推荐）"
                description="释放上一个 Bot 占用的显存，Google Drive 缓存与 /content 文件完整保留"
                checked={resetKernelOnReuse}
                onChange={(e) => setResetKernelOnReuse(e.currentTarget.checked)}
              />
              <Switch
                size="xs"
                label="开启「多 Bot 接力防误关保护」（推荐）"
                description="阻止新 Bot 调用 stop 自动关机，方便用完后再交接给下一个 Bot"
                checked={relayProtected}
                onChange={(e) => setRelayProtected(e.currentTarget.checked)}
              />
            </Stack>
          </div>
        ) : (
          <>
            {/* Priority Fallback Chain */}
            <div>
              <div style={{ display: 'flex', justifyContent: 'space-between', marginBottom: 6 }}>
                <Text size="xs" fw={600}>智能抢卡降级链（按先后顺序自动降级）</Text>
                <Text size="xs" c="dimmed">点击调整或增删</Text>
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

            {/* Guardrails Box */}
            <div
              style={{
                padding: 12,
                borderRadius: 10,
                border: '1px solid var(--cb-border, #e4e6eb)',
                background: 'var(--cb-canvas, #f8f9fb)',
              }}
            >
              <Text size="xs" fw={600} mb={8}>防风控排队 & 止损护栏</Text>
              <div style={{ display: 'grid', gridTemplateColumns: '1fr 1fr', gap: 10, marginBottom: 10 }}>
                <NumberInput
                  size="xs"
                  label="最长排队等待（分钟，0 = 持续抢卡）"
                  min={0}
                  max={43200}
                  value={maxWaitMinutes}
                  onChange={(v) => setMaxWaitMinutes(v === '' ? 0 : Math.max(0, Number(v) || 0))}
                />
                <NumberInput
                  size="xs"
                  label="空载自动释放（分钟，默认 0 = 不自动释放）"
                  min={0}
                  max={360}
                  value={idleMinutes}
                  onChange={(v) => setIdleMinutes(v === '' ? 0 : Math.max(0, Number(v) || 0))}
                />
              </div>
              <Stack gap={8}>
                <Switch
                  size="xs"
                  label="High-RAM 高内存实例（推荐视频/大模型）"
                  checked={highMem}
                  onChange={(e) => setHighMem(e.currentTarget.checked)}
                />
                <Switch
                  size="xs"
                  label={`自动挂载 Google Drive 缓存 (${settings.drive_cache_dir})`}
                  checked={mountDrive}
                  onChange={(e) => setMountDrive(e.currentTarget.checked)}
                />
                <Switch
                  size="xs"
                  label={`仅低峰时段错峰抢卡 (${settings.off_peak_start_hour}:00-${settings.off_peak_end_hour}:00)`}
                  checked={offPeakOnly}
                  onChange={(e) => setOffPeakOnly(e.currentTarget.checked)}
                />
                <Switch
                  size="xs"
                  label="开启「多 Bot 接力防误关保护」（推荐：抢到好卡留给多个 Bot 轮流复用）"
                  checked={relayProtected}
                  onChange={(e) => {
                    const checked = e.currentTarget.checked
                    setRelayProtected(checked)
                    if (checked) setAutoStop(false)
                  }}
                />
                {!relayProtected && (
                  <Switch
                    size="xs"
                    label="任务结束后自动拉回产物并允许立即释放 GPU 止损"
                    checked={autoStop}
                    onChange={(e) => setAutoStop(e.currentTarget.checked)}
                  />
                )}
                <Switch
                  size="xs"
                  label="抢到卡 / 任务完成后自动唤醒关联 Agent 会话"
                  checked={notifySession}
                  onChange={(e) => setNotifySession(e.currentTarget.checked)}
                />
              </Stack>
            </div>
          </>
        )}

        {/* Sticky-style footer */}
        <div
          style={{
            display: 'flex',
            alignItems: 'center',
            justifyContent: 'space-between',
            paddingTop: 12,
            borderTop: '1px solid var(--cb-border, #e4e6eb)',
            gap: 10,
          }}
        >
          <div className="colab-mono" style={{ fontSize: 11.5, color: 'var(--cb-ink-secondary, #525866)' }}>
            {isReusingLiveGpu && selectedReuseRuntime
              ? `直接复用 ${selectedReuseRuntime.accelerator} (${selectedReuseRuntime.endpoint})`
              : `首选 ${primaryGpu} ${primaryMeasured ? '' : '~'}${approxRate.toFixed(2)} CU/h`}
            {mode === 'agent_managed' && handoffTarget === 'bot' && selectedBot
              ? ` · 交给 Bot「${selectedBot.name}」`
              : typeof balanceCU === 'number'
                ? ` · 余额 ${balanceCU.toFixed(1)} CU`
                : ''}
          </div>
          <div style={{ display: 'flex', gap: 8 }}>
            <button type="button" className="colab-btn" onClick={onClose}>
              取消
            </button>
            <button
              type="button"
              className="colab-btn colab-btn--primary"
              onClick={() => void handleSubmit()}
              disabled={submitting}
            >
              {submitting
                ? '提交中…'
                : isReusingLiveGpu
                  ? '立即接力复用并启动'
                  : '加入抢卡队列并启动'}
            </button>
          </div>
        </div>
      </Stack>
    </Drawer>
  )
}
