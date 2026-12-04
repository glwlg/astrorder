import { IconPlus, IconStarFilled, IconTrash } from '@tabler/icons-react'
import { useId, useMemo } from 'react'
import type { BotAgentConfig } from '../../api/client'
import type { Agent, Session } from '../../domain/types'
import {
  formatBotAgentOptionLabel,
  formatBotEnvDisplay,
  pickNextAvailableAgentId,
  syncAgentConfigsDefault,
} from './botAgentConfigs'
import {
  effortOptionsForBotSelection,
  resolveBotModelSelection,
  splitBotModelSelection,
  useBotModelCatalog,
} from './useBotModelCatalog'
import { normalizeBotConnection } from './useBots'

interface BotAgentConfigRowProps {
  row: BotAgentConfig
  index: number
  totalCount: number
  idPrefix: string
  agents: Agent[]
  agentsMap: Record<string, Agent>
  sessions: Session[]
  usedAgentIds: Set<string>
  preferredConnectionId?: string
  enabled: boolean
  onChange: (next: BotAgentConfig) => void
  onSetDefault: () => void
  onRemove: () => void
}

function BotAgentConfigRow({
  row,
  index,
  totalCount,
  idPrefix,
  agents,
  agentsMap,
  sessions,
  usedAgentIds,
  preferredConnectionId,
  enabled,
  onChange,
  onSetDefault,
  onRemove,
}: BotAgentConfigRowProps) {
  const agent = agentsMap[row.agent_id]
  const displayName = formatBotAgentOptionLabel(row.agent_id, agent)
  const envLabel = formatBotEnvDisplay(agent?.connection_id, agent)
  const catalog = useBotModelCatalog(row.agent_id, agent, sessions, enabled && Boolean(row.agent_id))

  const selection = useMemo(
    () =>
      splitBotModelSelection(
        catalog.groups,
        catalog.isAntigravity,
        row.provider,
        row.model,
        row.effort,
      ),
    [catalog.groups, catalog.isAntigravity, row.provider, row.model, row.effort],
  )

  const effortMeta = useMemo(
    () => effortOptionsForBotSelection(catalog.groups, catalog.isAntigravity, selection.groupKey),
    [catalog.groups, catalog.isAntigravity, selection.groupKey],
  )

  const hasSelectedInCatalog =
    !selection.groupKey || catalog.groups.some((g) => g.key === selection.groupKey)

  const fallbackModelLabel = useMemo(() => {
    if (!selection.groupKey) return ''
    try {
      const parsed = JSON.parse(selection.groupKey) as [string, string]
      if (Array.isArray(parsed)) return parsed[1] || selection.groupKey
    } catch {
      // ignore
    }
    return selection.groupKey
  }, [selection.groupKey])

  const prefConn = normalizeBotConnection(preferredConnectionId)
  const { sameEnvAgents, otherEnvAgents } = useMemo(() => {
    const same: Agent[] = []
    const other: Agent[] = []
    for (const item of agents) {
      if (normalizeBotConnection(item.connection_id) === prefConn) {
        same.push(item)
      } else {
        other.push(item)
      }
    }
    return { sameEnvAgents: same, otherEnvAgents: other }
  }, [agents, prefConn])

  const agentSelectId = `${idPrefix}-agent-${index}`
  const modelSelectId = `${idPrefix}-model-${index}`
  const effortSelectId = `${idPrefix}-effort-${index}`

  const renderAgentOption = (item: Agent) => {
    const usedElsewhere = item.id !== row.agent_id && usedAgentIds.has(item.id)
    return (
      <option key={item.id} value={item.id} disabled={usedElsewhere}>
        {formatBotAgentOptionLabel(item.id, item)}
        {usedElsewhere ? '（已添加）' : ''}
      </option>
    )
  }

  return (
    <div className={`bot-agent-config-card${row.is_default ? ' is-default' : ''}`}>
      <div className="bot-agent-config-head">
        <div className="bot-agent-config-identity">
          <span className="bot-agent-config-index">#{index + 1}</span>
          {row.is_default ? (
            <span className="bot-agent-default-pill">
              <IconStarFilled size={11} aria-hidden="true" />
              <span>默认</span>
            </span>
          ) : (
            <button
              type="button"
              className="bot-agent-action-btn"
              aria-label={`设为默认 ${displayName}`}
              onClick={onSetDefault}
            >
              设为默认
            </button>
          )}
          <span className="bot-agent-env-pill">{envLabel}</span>
        </div>
        {totalCount > 1 && (
          <button
            type="button"
            className="bot-agent-remove-btn"
            aria-label={`移除 ${displayName}`}
            onClick={onRemove}
          >
            <IconTrash size={12} aria-hidden="true" />
            <span>移除</span>
          </button>
        )}
      </div>

      <div className="bot-agent-config-grid">
        <div className="bot-field">
          <label htmlFor={agentSelectId} className="bot-label">
            {row.is_default ? '默认执行 Agent' : `备用执行 Agent #${index + 1}`}
          </label>
          <select
            id={agentSelectId}
            className="bot-select"
            value={row.agent_id}
            onChange={(e) => {
              onChange({
                ...row,
                agent_id: e.target.value,
                provider: undefined,
                model: undefined,
                effort: undefined,
              })
            }}
          >
            {sameEnvAgents.length > 0 && otherEnvAgents.length > 0 ? (
              <>
                <optgroup label="当前运行环境">
                  {sameEnvAgents.map(renderAgentOption)}
                </optgroup>
                <optgroup label="其他环境">
                  {otherEnvAgents.map(renderAgentOption)}
                </optgroup>
              </>
            ) : (
              agents.map(renderAgentOption)
            )}
            {!agents.some((a) => a.id === row.agent_id) && row.agent_id && (
              <option value={row.agent_id}>{displayName}</option>
            )}
          </select>
        </div>

        <div className="bot-field">
          <label htmlFor={modelSelectId} className="bot-label">
            {row.is_default ? '默认模型' : '模型'}
          </label>
          <select
            id={modelSelectId}
            className="bot-select"
            value={selection.groupKey}
            onChange={(e) => {
              const nextKey = e.target.value
              const nextMeta = effortOptionsForBotSelection(
                catalog.groups,
                catalog.isAntigravity,
                nextKey,
              )
              let nextEffort = selection.effort
              if (nextMeta.disabled) {
                nextEffort = nextMeta.options[0]?.value || ''
              } else if (
                nextEffort &&
                !nextMeta.options.some((opt) => opt.value === nextEffort)
              ) {
                nextEffort = ''
              }
              const resolved = resolveBotModelSelection(
                catalog.groups,
                catalog.isAntigravity,
                nextKey,
                nextEffort,
              )
              onChange({
                ...row,
                provider: resolved.default_provider || undefined,
                model: resolved.default_model || undefined,
                effort: resolved.default_effort || undefined,
              })
            }}
          >
            <option value="">
              {catalog.isLoading ? '正在加载模型列表…' : '沿用 Agent 默认模型'}
            </option>
            {!hasSelectedInCatalog && selection.groupKey && (
              <option value={selection.groupKey}>{fallbackModelLabel}</option>
            )}
            {catalog.groups.map((g) => (
              <option key={g.key} value={g.key}>
                {g.label}
              </option>
            ))}
          </select>
        </div>

        <div className="bot-field">
          <label htmlFor={effortSelectId} className="bot-label">
            {row.is_default ? '默认思考强度' : '思考强度'}
          </label>
          <select
            id={effortSelectId}
            className="bot-select"
            value={effortMeta.disabled ? effortMeta.options[0]?.value || '' : selection.effort}
            disabled={effortMeta.disabled}
            onChange={(e) => {
              const nextEffort = e.target.value
              const resolved = resolveBotModelSelection(
                catalog.groups,
                catalog.isAntigravity,
                selection.groupKey,
                nextEffort,
              )
              onChange({
                ...row,
                provider: resolved.default_provider || undefined,
                model: resolved.default_model || undefined,
                effort: resolved.default_effort || undefined,
              })
            }}
          >
            <option value="">{effortMeta.placeholder}</option>
            {effortMeta.options.map((opt) => (
              <option key={opt.value} value={opt.value}>
                {opt.label}
              </option>
            ))}
          </select>
        </div>
      </div>
    </div>
  )
}

interface BotAgentConfigsEditorProps {
  value: BotAgentConfig[]
  onChange: (next: BotAgentConfig[]) => void
  agents: Agent[]
  agentsMap: Record<string, Agent>
  sessions: Session[]
  preferredConnectionId?: string
  enabled?: boolean
  legend?: string
  hint?: string
}

export function BotAgentConfigsEditor({
  value,
  onChange,
  agents,
  agentsMap,
  sessions,
  preferredConnectionId,
  enabled = true,
  legend = '执行 Agent 与模型配置',
  hint = '支持配置多个执行 Agent 并指定其中一个为默认；手动派单时可随时切换 Agent 并选用其自有模型。',
}: BotAgentConfigsEditorProps) {
  const idPrefix = useId()
  const rows = useMemo(() => syncAgentConfigsDefault(value), [value])
  const usedAgentIds = useMemo(() => new Set(rows.map((r) => r.agent_id)), [rows])
  const nextCandidateId = useMemo(
    () => pickNextAvailableAgentId(agents, usedAgentIds, preferredConnectionId),
    [agents, usedAgentIds, preferredConnectionId],
  )

  const handleUpdateRow = (index: number, nextRow: BotAgentConfig) => {
    const next = rows.map((item, i) => (i === index ? nextRow : item))
    onChange(syncAgentConfigsDefault(next))
  }

  const handleSetDefault = (index: number) => {
    const next = rows.map((item, i) => ({ ...item, is_default: i === index }))
    onChange(next)
  }

  const handleRemoveRow = (index: number) => {
    if (rows.length <= 1) return
    const next = rows.filter((_, i) => i !== index)
    onChange(syncAgentConfigsDefault(next))
  }

  const handleAddAgent = () => {
    if (!nextCandidateId) return
    const next: BotAgentConfig[] = [
      ...rows,
      {
        agent_id: nextCandidateId,
        is_default: rows.length === 0,
      },
    ]
    onChange(syncAgentConfigsDefault(next))
  }

  return (
    <fieldset className="bot-agents-fieldset">
      <legend className="bot-agents-legend">{legend}</legend>
      <p className="bot-field-hint bot-agents-hint">{hint}</p>

      <div className="bot-agent-config-list">
        {rows.map((row, index) => (
          <BotAgentConfigRow
            key={index}
            row={row}
            index={index}
            totalCount={rows.length}
            idPrefix={idPrefix}
            agents={agents}
            agentsMap={agentsMap}
            sessions={sessions}
            usedAgentIds={usedAgentIds}
            preferredConnectionId={preferredConnectionId}
            enabled={enabled}
            onChange={(nextRow) => handleUpdateRow(index, nextRow)}
            onSetDefault={() => handleSetDefault(index)}
            onRemove={() => handleRemoveRow(index)}
          />
        ))}
      </div>

      <div className="bot-agents-footer">
        <button
          type="button"
          className="bot-btn-secondary bot-btn-sm"
          disabled={!nextCandidateId}
          onClick={handleAddAgent}
        >
          <IconPlus size={13} aria-hidden="true" />
          <span>添加备用 Agent</span>
        </button>
        <span className="bot-field-hint">
          {nextCandidateId
            ? `当前已配置 ${rows.length} 个执行 Agent`
            : `已配置全部 ${rows.length} 个可用 Agent`}
        </span>
      </div>
    </fieldset>
  )
}
