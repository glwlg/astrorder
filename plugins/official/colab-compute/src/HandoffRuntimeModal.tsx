import { useEffect, useMemo, useState } from 'react'
import { Modal, SegmentedControl, Select, Stack, Switch, Text, TextInput, Textarea } from '@mantine/core'
import type { AstrorderPluginContext } from '@astrorder/sdk'
import type { ColabApiClient } from './api'
import { RelaySwapIcon, ShieldIcon } from './icons'
import type { BotOption, HandoffRuntimeResponse, RuntimeInstance } from './types'

interface HandoffRuntimeModalProps {
  runtime: RuntimeInstance | null
  onClose: () => void
  ctx: AstrorderPluginContext
  api: ColabApiClient
  onHandedOff: (result: HandoffRuntimeResponse) => void
}

export function HandoffRuntimeModal({
  runtime,
  onClose,
  ctx,
  api,
  onHandedOff,
}: HandoffRuntimeModalProps) {
  const sessions = ctx.api.getSessions()
  const activeSession = ctx.api.getActiveSession()

  const [bots, setBots] = useState<BotOption[]>([])
  const [loadingBots, setLoadingBots] = useState(false)
  const [handoffTarget, setHandoffTarget] = useState<'bot' | 'session'>('bot')
  const [selectedBotId, setSelectedBotId] = useState('')
  const [selectedSessionKey, setSelectedSessionKey] = useState(
    activeSession ? `${activeSession.agent_id}::${activeSession.id}` : '',
  )
  const [title, setTitle] = useState('')
  const [prompt, setPrompt] = useState('')
  const [outputDir, setOutputDir] = useState('output')
  const [resetKernel, setResetKernel] = useState(true)
  const [keepGpuAlive, setKeepGpuAlive] = useState(true)
  const [submitting, setSubmitting] = useState(false)

  useEffect(() => {
    if (!runtime) return
    setTitle('')
    setPrompt('')
    setOutputDir('output')
    setResetKernel(true)
    setKeepGpuAlive(true)

    const cur = ctx.api.getActiveSession()
    if (cur && (!selectedSessionKey || selectedSessionKey === `${runtime.bound_agent_id}::${runtime.bound_session_id}`)) {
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
          setHandoffTarget('bot')
          const differentBot = list.find((b) => b.name !== runtime.bound_bot_name)
          setSelectedBotId((prev) => {
            if (prev && list.some((b) => b.id === prev)) return prev
            return (differentBot || list[0]).id
          })
        } else {
          setHandoffTarget('session')
        }
      })
      .catch(() => {
        if (!alive) return
        setBots([])
        setHandoffTarget('session')
      })
      .finally(() => {
        if (alive) setLoadingBots(false)
      })
    return () => {
      alive = false
    }
  }, [runtime, api, ctx]) // eslint-disable-line react-hooks/exhaustive-deps

  const selectedBot = useMemo(
    () => bots.find((b) => b.id === selectedBotId) || null,
    [bots, selectedBotId],
  )

  const botOptions = bots.map((b) => ({
    value: b.id,
    label: `${b.name}${b.workspace ? ` · ${b.workspace}` : ''}${b.default_model ? ` (${b.default_model})` : ''}`,
  }))

  const sessionOptions = sessions.slice(0, 40).map((s) => ({
    value: `${s.agent_id}::${s.id}`,
    label: `${s.title || s.id} (${s.workspace || s.agent_id})`,
  }))

  const handleSubmit = async () => {
    if (!runtime) return
    const useBot = handoffTarget === 'bot'
    if (useBot && !selectedBotId) {
      ctx.api.notify({
        title: '请选择接收 GPU 的专业 Bot',
        message: '请先选择一个目标 Bot，或切换到「唤醒现有会话」。',
        color: 'yellow',
      })
      return
    }
    if (!useBot && !selectedSessionKey) {
      ctx.api.notify({
        title: '请选择接收 GPU 的会话',
        message: '请先选择一个现有会话，或切换到「交给专业 Bot」。',
        color: 'yellow',
      })
      return
    }
    if (!prompt.trim()) {
      ctx.api.notify({
        title: '请填写下一棒任务说明',
        message: '请说明交接后希望目标 Bot / 会话在这台 GPU 上执行的任务。',
        color: 'yellow',
      })
      return
    }

    setSubmitting(true)
    try {
      const matchedSession = sessions.find((s) => `${s.agent_id}::${s.id}` === selectedSessionKey)
      const res = await api.handoffRuntime(runtime.endpoint, {
        target_bot_id: useBot ? selectedBotId : undefined,
        workspace: useBot ? selectedBot?.workspace || undefined : matchedSession?.workspace || undefined,
        connection_id: useBot ? selectedBot?.connection_id || undefined : matchedSession?.connection_id || undefined,
        agent_id: useBot ? undefined : matchedSession?.agent_id,
        session_id: useBot ? undefined : matchedSession?.id,
        title: title.trim() || undefined,
        prompt: prompt.trim(),
        output_dir: outputDir.trim() || 'output',
        reset_kernel: resetKernel,
        keep_gpu_alive: keepGpuAlive,
      })
      onHandedOff(res)
      onClose()
      const targetDesc = res.job.target_bot_name
        ? `Bot「${res.job.target_bot_name}」`
        : '目标会话'
      ctx.api.notify({
        title: `已交接 ${runtime.accelerator} 给 ${targetDesc}`,
        message: `${res.kernel_reset ? '已自动重启远端 Kernel 清空显存，' : ''}免排队直接复用当前 GPU（第 ${res.runtime.relay_count || 2} 棒）。`,
        color: 'teal',
      })
    } catch (err) {
      ctx.api.notify({
        title: '交接 GPU 失败',
        message: err instanceof Error ? err.message : String(err),
        color: 'red',
      })
    } finally {
      setSubmitting(false)
    }
  }

  const nextRelayNumber = (runtime?.relay_count || (runtime?.bound_job_id ? 1 : 0)) + 1

  return (
    <Modal
      opened={Boolean(runtime)}
      onClose={() => {
        if (!submitting) onClose()
      }}
      title={
        <div style={{ display: 'flex', alignItems: 'center', gap: 8 }}>
          <RelaySwapIcon size={16} />
          <span style={{ fontWeight: 650 }}>交接在线 GPU 给下一个 Bot / 会话</span>
        </div>
      }
      centered
      size="lg"
    >
      {runtime && (
        <Stack gap="md">
          <div className="colab-inset-strip" style={{ flexDirection: 'column', alignItems: 'stretch', gap: 6 }}>
            <div style={{ display: 'flex', alignItems: 'center', justifyContent: 'space-between', gap: 8, flexWrap: 'wrap' }}>
              <div style={{ display: 'flex', alignItems: 'center', gap: 8, flexWrap: 'wrap' }}>
                <span className="colab-dot colab-dot--live" />
                <strong style={{ fontSize: 13.5 }}>
                  {runtime.accelerator} ({runtime.machine_shape})
                </strong>
                <span className="colab-chip colab-chip--accent">第 {nextRelayNumber} 棒</span>
                {runtime.drive_mounted && <span className="colab-chip colab-chip--accent">Drive 模型库已挂载</span>}
              </div>
              <span className="colab-mono" style={{ fontSize: 11.5, color: 'var(--cb-ink-muted)' }}>
                {runtime.endpoint}
              </span>
            </div>
            <Text size="xs" c="dimmed">
              当前托管：
              {runtime.bound_bot_name
                ? `Bot「${runtime.bound_bot_name}」`
                : runtime.bound_job_title || '当前在线实例'}
              {' · 交接后原任务将记为已完成，不释放 GPU，直接无缝复用现有环境与 Drive 缓存。'}
            </Text>
          </div>

          <SegmentedControl
            fullWidth
            value={handoffTarget}
            onChange={(v) => setHandoffTarget(v as 'bot' | 'session')}
            data={[
              { label: `交给专业 Bot（${bots.length} 个可选）`, value: 'bot' },
              { label: '唤醒现有会话', value: 'session' },
            ]}
          />

          {handoffTarget === 'bot' ? (
            <Select
              label="接收 GPU 的专业 Bot"
              description="将自动派单新建该 Bot 的执行会话，并附带这台 GPU 的 endpoint、Drive 已缓存模型和防误关策略"
              placeholder={loadingBots ? '正在读取专业 Bot 列表…' : '选择目标专业 Bot'}
              data={botOptions}
              value={selectedBotId || null}
              onChange={(v) => setSelectedBotId(v || '')}
              searchable
              disabled={loadingBots || bots.length === 0}
              nothingFoundMessage="暂无可用专业 Bot，请切换为「唤醒现有会话」"
            />
          ) : (
            <Select
              label="接收 GPU 的现有会话"
              description="直接向已打开的会话发送 GPU 接力通知并唤醒执行"
              placeholder="选择现有会话"
              data={sessionOptions}
              value={selectedSessionKey || null}
              onChange={(v) => setSelectedSessionKey(v || '')}
              searchable
              nothingFoundMessage="暂无可选会话"
            />
          )}

          <TextInput
            label="本棒任务标题（可选）"
            placeholder={selectedBot ? `例如：用 ${runtime.accelerator} 跑 ${selectedBot.name} 任务` : `接力复用 ${runtime.accelerator} 任务`}
            value={title}
            onChange={(e) => setTitle(e.currentTarget.value)}
          />

          <Textarea
            label="下一棒任务需求说明（将完整发送给目标 Bot / 会话）"
            description="可直接说明要调用的 Drive 模型（如 /content/drive/MyDrive/astrorder-models/ 下的 Wan2.2 / Z-Image-Turbo / Qwen-Image-2.1 / MiniMax H3）与期望输出路径"
            minRows={4}
            autosize
            placeholder="例如：复用当前在线 G4 与 /content/drive/MyDrive/astrorder-models/image/Z-Image-Turbo 生成 4 张产品概念图，保存到 ./output/poster_*.png"
            value={prompt}
            onChange={(e) => setPrompt(e.currentTarget.value)}
          />

          <TextInput
            label="产物回传相对目录"
            value={outputDir}
            onChange={(e) => setOutputDir(e.currentTarget.value)}
          />

          <div
            style={{
              display: 'flex',
              flexDirection: 'column',
              gap: 10,
              padding: '12px 14px',
              borderRadius: 10,
              border: '1px solid var(--cb-border)',
              background: 'var(--cb-surface-subtle)',
            }}
          >
            <Switch
              label="交接前自动重启远端 Jupyter Kernel 释放显存（推荐）"
              description="清空上一棒残留的 PyTorch / GPU 显存，避免 OOM；Google Drive 挂载与 /content 磁盘文件完整保留"
              checked={resetKernel}
              onChange={(e) => setResetKernel(e.currentTarget.checked)}
            />
            <Switch
              label={
                <span style={{ display: 'inline-flex', alignItems: 'center', gap: 5 }}>
                  <ShieldIcon size={14} />
                  <span>开启「多 Bot 接力防误关保护」（推荐）</span>
                </span>
              }
              description="阻止 Bot 完成后自行调用 stop 释放 GPU，方便你用完后继续交接给下一棒；仅允许你在算力台手动释放"
              checked={keepGpuAlive}
              onChange={(e) => setKeepGpuAlive(e.currentTarget.checked)}
            />
          </div>

          <div style={{ display: 'flex', justifyContent: 'flex-end', gap: 8, marginTop: 4 }}>
            <button
              type="button"
              className="colab-btn"
              onClick={onClose}
              disabled={submitting}
            >
              取消
            </button>
            <button
              type="button"
              className="colab-btn colab-btn--primary"
              onClick={() => void handleSubmit()}
              disabled={submitting}
            >
              <RelaySwapIcon size={14} />
              <span>{submitting ? '正在清理显存并交接…' : '立即交接并唤醒执行'}</span>
            </button>
          </div>
        </Stack>
      )}
    </Modal>
  )
}
