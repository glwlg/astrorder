import { useContext, useEffect, useMemo, useState } from 'react'
import { QueryClientContext } from '@tanstack/react-query'
import { Button, Checkbox, Group, Modal, Stack, Text } from '@mantine/core'
import { notifications } from '@mantine/notifications'
import { IconBolt, IconCpu } from '@tabler/icons-react'
import { api } from '../api/client'
import type { Agent, Session, SessionSchedule } from '../domain/types'
import { useAstrorderStore } from '../state/store'
import { REASONING_EFFORTS } from '../features/chat/composerMedia'
import {
  groupModelChoices,
  parseAntigravityModelId,
  resolveGroupVariant,
  type ModelChoice,
} from '../features/chat/antigravityModels'
import { AgentBrandIcon, agentKindLabel } from './AgentBrandIcon'
import { BrandedSelect } from './BrandedSelect'
import { useBackgroundTasks } from '../state/backgroundTasks'
import { usePluginSettingsStore } from '../features/plugins/pluginSettingsStore'

function agentLabel(agent: Agent): string {
  return `${agentKindLabel(agent.kind)} · ${agent.name || agent.id} · ${agent.connection_id || '本机'}`
}

export function HandoffDialog({
  source,
  targets: rawTargets,
  sessions,
  onClose,
  onTransferred,
  onOpenTransferred,
}: {
  source: Session
  targets: Agent[]
  sessions: Session[]
  onClose: () => void
  onTransferred: (session: Session, target: Agent) => void
  onOpenTransferred: (session: Session) => void
}) {
  const enabledPlugins = usePluginSettingsStore((s) => s.enabledPlugins)
  const isAgentEnabled = usePluginSettingsStore((s) => s.isAgentEnabled)
  const targets = useMemo(
    () => rawTargets.filter((agent) => isAgentEnabled(agent.kind)),
    [rawTargets, enabledPlugins, isAgentEnabled],
  )
  const initialAgentId = targets.some((agent) => agent.id === source.agent_id)
    ? source.agent_id
    : targets.length === 1
      ? targets[0].id
      : ''
  const [agentId, setAgentId] = useState(initialAgentId)
  const [models, setModels] = useState<ModelChoice[]>([])
  const [modelKey, setModelKey] = useState('')
  const [effort, setEffort] = useState('')
  const selectedTarget = targets.find((agent) => agent.id === agentId)
  const isAntigravityTarget = selectedTarget?.kind === 'antigravity' || selectedTarget?.kind === 'antigravity-ssh'
  const canProbeWithoutSession = isAntigravityTarget || selectedTarget?.kind === 'codex'
  const probe = sessions.find((session) => session.agent_id === agentId)
  const modelSessionId = probe?.id ?? (canProbeWithoutSession ? '__probe__' : '')
  const initialTarget = targets.find((agent) => agent.id === initialAgentId)
  const initialHasModelSource = Boolean(
    initialAgentId &&
      (sessions.some((session) => session.agent_id === initialAgentId) ||
        initialTarget?.kind === 'antigravity' ||
        initialTarget?.kind === 'antigravity-ssh' ||
        initialTarget?.kind === 'codex'),
  )
  const queryClient = useContext(QueryClientContext)
  const [loadingModels, setLoadingModels] = useState(initialHasModelSource)
  const [modelError, setModelError] = useState('')
  const [archiveSource, setArchiveSource] = useState(true)
  const [sourceSchedules, setSourceSchedules] = useState<SessionSchedule[]>([])
  const [schedulesLoaded, setSchedulesLoaded] = useState(false)
  const [migrateSchedules, setMigrateSchedules] = useState(true)

  useEffect(() => {
    let active = true
    setSchedulesLoaded(false)
    const listFn = api.listSessionSchedules
    if (typeof listFn !== 'function') {
      setSourceSchedules([])
      setSchedulesLoaded(true)
      return () => { active = false }
    }
    void listFn(source.id, source.agent_id)
      .then((res) => {
        if (active) setSourceSchedules(res?.items ?? [])
      })
      .catch(() => {
        if (active) setSourceSchedules([])
      })
      .finally(() => {
        if (active) setSchedulesLoaded(true)
      })
    return () => { active = false }
  }, [source.agent_id, source.id])

  useEffect(() => {
    if (!agentId || !modelSessionId) return
    let active = true
    void api.getSessionModels(modelSessionId, agentId)
      .then(({ items }) => {
        if (active) setModels(items)
      })
      .catch((error) => {
        if (active) setModelError(error instanceof Error ? error.message : '读取可用模型失败')
      })
      .finally(() => {
        if (active) setLoadingModels(false)
      })
    return () => { active = false }
  }, [agentId, modelSessionId])

  const groupedModels = useMemo(
    () => groupModelChoices(models, { treatAllAsAntigravity: isAntigravityTarget }),
    [isAntigravityTarget, models],
  )
  // Auto-preselect the source session's current model & effort when handing off to the same Agent.
  useEffect(() => {
    if (modelKey || agentId !== source.agent_id || groupedModels.length === 0) return
    const srcModel = (source.selected_model || '').trim()
    if (!srcModel) return
    const matched = groupedModels.find((group) =>
      group.key === srcModel ||
      group.baseModel === srcModel ||
      group.defaultVariant.model === srcModel ||
      group.efforts.some((item) => item.choice.model === srcModel),
    )
    if (!matched) return
    setModelKey(matched.key)
    if (isAntigravityTarget) {
      if (matched.isGrouped && matched.efforts.length > 1) {
        const parsed = parseAntigravityModelId(srcModel)
        const matchingEffort = matched.efforts.find((item) => item.choice.model === srcModel || item.effort === parsed.effort)
        setEffort(matchingEffort?.effort || matched.efforts[0].effort)
      } else {
        setEffort('')
      }
    } else if (source.selected_reasoning_effort) {
      setEffort(source.selected_reasoning_effort)
    }
  }, [agentId, groupedModels, isAntigravityTarget, modelKey, source.agent_id, source.selected_model, source.selected_reasoning_effort])
  const selectedGroup = groupedModels.find((item) => item.key === modelKey) ?? null
  const agyNeedsEffort = isAntigravityTarget && Boolean(selectedGroup?.isGrouped && selectedGroup.efforts.length > 1)
  const showEffortSelect = !isAntigravityTarget || agyNeedsEffort
  const effortOptions = agyNeedsEffort
    ? selectedGroup!.efforts.map((item) => ({ value: item.effort, label: item.label }))
    : REASONING_EFFORTS

  const changeAgent = (value: string) => {
    if (value === agentId) return
    const nextTarget = targets.find((agent) => agent.id === value)
    const nextCanProbe = nextTarget?.kind === 'antigravity' || nextTarget?.kind === 'antigravity-ssh' || nextTarget?.kind === 'codex'
    setAgentId(value)
    setModels([])
    setModelKey('')
    setEffort('')
    setModelError('')
    setLoadingModels(Boolean(value && (sessions.some((session) => session.agent_id === value) || nextCanProbe)))
  }

  const changeModel = (nextKey: string) => {
    setModelKey(nextKey)
    if (!isAntigravityTarget) return
    const nextGroup = groupedModels.find((item) => item.key === nextKey)
    if (nextGroup?.isGrouped && nextGroup.efforts.length > 1) {
      const resolved = resolveGroupVariant(nextGroup, effort)
      setEffort(parseAntigravityModelId(resolved.model).effort || nextGroup.efforts[0].effort)
    } else {
      setEffort('')
    }
  }

  const submit = () => {
    const target = targets.find((agent) => agent.id === agentId)
    if (!target || !selectedGroup || (showEffortSelect && !effort)) return
    const resolvedModel = resolveGroupVariant(selectedGroup, effort)
    onClose()
    const operationId = crypto.randomUUID()
    const taskId = useBackgroundTasks.getState().add({
      title: '交接会话',
      detail: `${source.title} → ${agentLabel(target)} · ${resolvedModel.label}`,
      cancel: () => api.cancelHandoff(operationId),
    })
    const shouldMigrateSchedules = migrateSchedules && sourceSchedules.length > 0
    void api.handoffSession(source.id, source.agent_id, target.id, operationId, {
        provider: resolvedModel.provider,
        model: resolvedModel.model,
        effort: isAntigravityTarget ? '' : effort,
        archive_source: archiveSource,
        migrate_schedules: shouldMigrateSchedules,
      })
      .then((created) => {
        if (archiveSource) {
          useAstrorderStore.getState().updateSession(source.agent_id, source.id, {
            archived: true,
            archived_at: new Date().toISOString(),
          })
        }
        if ((shouldMigrateSchedules || archiveSource) && queryClient) {
          void queryClient.invalidateQueries({ queryKey: ['astrorder', 'session-schedules'] })
          void queryClient.invalidateQueries({ queryKey: ['astrorder', 'schedules-all'] })
        }
        onTransferred(created, target)
        const migratedCount = created.migrated_schedules_count ?? 0
        const summary = migratedCount > 0
          ? `已交接给 ${agentLabel(target)}（已同步交接 ${migratedCount} 个定时任务）`
          : `已交接给 ${agentLabel(target)}`
        useBackgroundTasks.getState().complete(taskId, summary, {
          actionLabel: '打开',
          action: () => onOpenTransferred(created),
        })
      })
      .catch((error) => {
        if (useBackgroundTasks.getState().tasks[taskId]?.status === 'cancelled') return
        const message = error instanceof Error ? error.message : '会话交接失败，请重试'
        useBackgroundTasks.getState().fail(taskId, message)
        notifications.show({ color: 'red', message })
      })
  }

  return <Modal opened onClose={onClose} title="交接会话" centered size="sm">
    <Stack>
      <BrandedSelect
        label="目标 Agent"
        placeholder="请选择 Agent"
        value={agentId}
        onChange={changeAgent}
        options={targets.map((agent) => ({
          value: agent.id,
          label: agent.id === source.agent_id ? `${agentLabel(agent)}（当前 · 新开会话）` : agentLabel(agent),
          icon: <AgentBrandIcon kind={agent.kind} size={15} />,
        }))}
      />
      <BrandedSelect
        label="模型"
        placeholder={loadingModels ? '正在读取模型…' : '请选择模型'}
        value={modelKey}
        onChange={changeModel}
        disabled={!agentId || loadingModels}
        options={groupedModels.map((item) => ({
          value: item.key,
          label: item.label,
          description: item.provider,
          icon: <IconCpu size={14} color="var(--astr-indigo)" />,
        }))}
      />
      {(modelError || (agentId && !modelSessionId)) && <Text size="sm" c="red">{modelError || '目标 Agent 尚无会话，无法读取可用模型。'}</Text>}
      {showEffortSelect && (
        <BrandedSelect
          label="思考程度"
          placeholder="请选择思考程度"
          value={effort}
          onChange={setEffort}
          options={effortOptions.map((item) => ({
            value: item.value,
            label: item.label,
            icon: <IconBolt size={14} color="var(--astr-indigo)" />,
          }))}
        />
      )}
      <Checkbox
        size="xs"
        checked={sourceSchedules.length > 0 ? migrateSchedules : false}
        disabled={schedulesLoaded && sourceSchedules.length === 0}
        onChange={(event) => setMigrateSchedules(event.currentTarget.checked)}
        label={
          sourceSchedules.length > 0
            ? `同时将原会话的 ${sourceSchedules.length} 个定时任务交接给新会话（${sourceSchedules.slice(0, 2).map((s) => s.name).join('、')}${sourceSchedules.length > 2 ? ' 等' : ''}）`
            : schedulesLoaded
              ? '同时交接原会话的定时任务（当前会话暂无定时任务）'
              : '正在检查原会话的定时任务…'
        }
      />
      <Checkbox
        size="xs"
        checked={archiveSource}
        onChange={(event) => setArchiveSource(event.currentTarget.checked)}
        label="交接完成后自动归档原会话并释放内存（保留历史与 Token 统计）"
      />
      {archiveSource && sourceSchedules.length > 0 && !migrateSchedules && (
        <Text size="xs" c="dimmed">
          提示：未勾选定时任务交接时，原会话归档后其定时任务会自动暂停且不再执行。
        </Text>
      )}
      <Group justify="flex-end">
        <Button variant="default" onClick={onClose}>取消</Button>
        <Button onClick={submit} disabled={!agentId || !modelKey || (showEffortSelect && !effort)}>交接</Button>
      </Group>
    </Stack>
  </Modal>
}
