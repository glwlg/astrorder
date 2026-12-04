import type { BotAgentConfig, BotProfile } from '../../api/client'
import type { Agent } from '../../domain/types'
import { connectionName } from '../../components/AgentSessionFilter'
import { normalizeBotConnection } from './useBots'

const AGENT_KIND_LABELS: Record<string, string> = {
  antigravity: 'Antigravity',
  'antigravity-ssh': 'Antigravity',
  codex: 'Codex',
  'codex-ssh': 'Codex',
  hermes: 'Hermes',
  ssh: 'Hermes',
  grok: 'Grok',
  'grok-ssh': 'Grok',
}

export function formatBotEnvDisplay(
  connectionId: string | undefined | null,
  agent: Agent | undefined,
): string {
  if (agent) return connectionName(agent)
  if (!connectionId || connectionId === 'local') return '本机'
  if (connectionId.startsWith('wsl:')) return connectionId.slice(4) || 'WSL'
  if (connectionId.startsWith('ssh-')) return 'SSH'
  return connectionId
}

export function formatBotAgentKindLabel(agentId: string, agent: Agent | undefined): string {
  if (agent) {
    return AGENT_KIND_LABELS[agent.kind] || agent.name || agent.id
  }
  const low = agentId.toLowerCase()
  if (low.includes('antigravity')) return 'Antigravity'
  if (low.includes('codex')) return 'Codex'
  if (low.includes('hermes')) return 'Hermes'
  if (low.includes('grok')) return 'Grok'
  return agentId
}

export function formatBotAgentOptionLabel(agentId: string, agent: Agent | undefined): string {
  const agentLabel = formatBotAgentKindLabel(agentId, agent)
  if (!agent) return agentLabel
  const envLabel = formatBotEnvDisplay(agent.connection_id, agent)
  const display = agent.name || `${agentLabel} · ${envLabel}`
  const suffix = `${agentLabel} · ${envLabel}`
  const redundant =
    display.toLowerCase().includes(agentLabel.toLowerCase()) &&
    display.toLowerCase().includes(envLabel.toLowerCase())
  return redundant ? display : `${display} (${suffix})`
}

export function syncAgentConfigsDefault(
  rows: BotAgentConfig[],
  preferredDefaultId?: string,
): BotAgentConfig[] {
  const deduped: BotAgentConfig[] = []
  const idxById = new Map<string, number>()
  for (const row of rows) {
    const aid = (row.agent_id || '').trim()
    if (!aid) continue
    const existingIdx = idxById.get(aid)
    if (existingIdx !== undefined) {
      if (row.is_default) {
        deduped[existingIdx] = { ...deduped[existingIdx], is_default: true }
      }
      continue
    }
    idxById.set(aid, deduped.length)
    deduped.push({
      agent_id: aid,
      provider: (row.provider || '').trim() || undefined,
      model: (row.model || '').trim() || undefined,
      effort: (row.effort || '').trim() || undefined,
      is_default: Boolean(row.is_default),
    })
  }
  if (deduped.length === 0) return []
  let defaultIdx = deduped.findIndex((item) => item.is_default)
  if (defaultIdx < 0 && preferredDefaultId) {
    const pref = preferredDefaultId.trim()
    defaultIdx = deduped.findIndex((item) => item.agent_id === pref)
  }
  if (defaultIdx < 0) defaultIdx = 0
  return deduped.map((item, idx) => ({
    ...item,
    is_default: idx === defaultIdx,
  }))
}

export function normalizeBotAgentConfigs(
  bot: Pick<
    BotProfile,
    'default_agent_id' | 'default_provider' | 'default_model' | 'default_effort' | 'agent_configs'
  >,
): BotAgentConfig[] {
  if (bot.agent_configs && bot.agent_configs.length > 0) {
    const synced = syncAgentConfigsDefault(bot.agent_configs, bot.default_agent_id)
    if (synced.length > 0) return synced
  }
  const aid = (bot.default_agent_id || '').trim()
  if (!aid) return []
  return [
    {
      agent_id: aid,
      provider: (bot.default_provider || '').trim() || undefined,
      model: (bot.default_model || '').trim() || undefined,
      effort: (bot.default_effort || '').trim() || undefined,
      is_default: true,
    },
  ]
}

export function extractDefaultBotAgentConfig(
  rows: BotAgentConfig[],
): BotAgentConfig | undefined {
  return rows.find((item) => item.is_default) || rows[0]
}

export function pickNextAvailableAgentId(
  agents: Agent[],
  usedIds: Set<string>,
  preferredConnectionId?: string,
): string | null {
  const candidates = agents.filter((a) => !usedIds.has(a.id))
  if (candidates.length === 0) return null
  const prefConn = normalizeBotConnection(preferredConnectionId)
  const sameEnv = candidates.filter((a) => normalizeBotConnection(a.connection_id) === prefConn)
  const sameEnvReady = sameEnv.find((a) => a.status === 'ready')
  if (sameEnvReady) return sameEnvReady.id
  if (sameEnv[0]) return sameEnv[0].id
  const anyReady = candidates.find((a) => a.status === 'ready')
  return anyReady?.id || candidates[0].id
}

export function buildDispatchAgentLabels(
  configs: BotAgentConfig[],
  agentsMap: Record<string, Agent>,
): Record<string, string> {
  const kindCounts = new Map<string, number>()
  for (const cfg of configs) {
    const kindLabel = formatBotAgentKindLabel(cfg.agent_id, agentsMap[cfg.agent_id])
    kindCounts.set(kindLabel, (kindCounts.get(kindLabel) || 0) + 1)
  }
  const labels: Record<string, string> = {}
  for (const cfg of configs) {
    const agent = agentsMap[cfg.agent_id]
    const kindLabel = formatBotAgentKindLabel(cfg.agent_id, agent)
    if ((kindCounts.get(kindLabel) || 0) > 1) {
      const envLabel = formatBotEnvDisplay(agent?.connection_id, agent)
      const display = agent?.name?.trim()
      labels[cfg.agent_id] = display || `${kindLabel} · ${envLabel}`
    } else {
      labels[cfg.agent_id] = kindLabel
    }
  }
  return labels
}
