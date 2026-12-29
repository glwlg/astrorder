import { useState } from 'react'
import { IconArrowUpRight, IconChevronDown, IconChevronRight } from '@tabler/icons-react'
import { useLocation, useNavigate } from 'react-router-dom'
import { usePluginSettingsStore, WORKSPACE_NOOSPHERE_PLUGIN_ID } from '../plugins/pluginSettingsStore'
import type { Message } from '../../domain/types'
import { extractToolArgs, unwrapCommand } from './toolPresentation'

export interface NoosphereSyncEntityRef {
  id: string
  label: string
  realmId?: string
}

export interface NoosphereSyncNoteLink {
  text: string
  tab?: 'constellation' | 'codex' | 'pulse' | 'council'
  paramKey?: 'memory' | 'principle' | 'decision' | 'entity'
  paramId?: string
  realmId?: string
}

export interface NoosphereSyncReceiptSummary {
  entitiesCount: number
  relationsCount: number
  memoriesCount: number
  principlesCount: number
  realmsCount: number
  decisionsCount: number
  proposalsResolved: number
  loopsResolved: number
  preflightsResolved: number
  samplesAdded: number
  briefingsPublished: number
  deletedCount: number
  councilRuns: number
  dreamRuns: number
  warroomRuns: number
  assimilateCreated: number
  identityUpdated: boolean
  primaryRealmId?: string
  entityRefs: NoosphereSyncEntityRef[]
  notes: string[]
  noteLinks: NoosphereSyncNoteLink[]
}

const INITIAL_ENTITY_PILLS = 14
const INITIAL_NOTES_SHOWN = 4

/**
 * Brace-balanced multi-JSON scanner that extracts every valid top-level JSON object
 * from compound shell command outputs (e.g. `cmd1 && cmd2`) while ignoring string escapes
 * and malformed prose braces.
 */
export function extractJsonCandidates(raw: string): Record<string, unknown>[] {
  const results: Record<string, unknown>[] = []
  const len = raw.length
  let i = 0
  while (i < len) {
    if (raw[i] !== '{') {
      i += 1
      continue
    }
    let depth = 0
    let inString = false
    let escaped = false
    let matchedEnd = -1
    for (let j = i; j < len; j += 1) {
      const ch = raw[j]
      if (inString) {
        if (escaped) {
          escaped = false
        } else if (ch === '\\') {
          escaped = true
        } else if (ch === '"') {
          inString = false
        }
        continue
      }
      if (ch === '"') {
        inString = true
      } else if (ch === '{') {
        depth += 1
      } else if (ch === '}') {
        depth -= 1
        if (depth === 0) {
          matchedEnd = j
          break
        }
      }
    }
    if (matchedEnd > i) {
      try {
        const parsed = JSON.parse(raw.slice(i, matchedEnd + 1))
        if (parsed && typeof parsed === 'object' && !Array.isArray(parsed)) {
          results.push(parsed as Record<string, unknown>)
          i = matchedEnd + 1
          continue
        }
      } catch {
        // Not valid JSON (e.g. prose/log braces); advance past opening brace
      }
    }
    i += 1
  }
  return results
}

function asPositiveInt(v: unknown): number {
  if (typeof v === 'number' && Number.isFinite(v) && v > 0) return Math.floor(v)
  return 0
}

const SHELL_TOOL_NAMES = new Set([
  'run_command',
  'commandexecution',
  'terminal',
  'bash',
  'sh',
  'zsh',
  'exec',
  'exec_command',
  'powershell',
  'pwsh',
  'cmd',
  'command_status',
  'send_command_input',
])

const NON_NOOSPHERE_TOOL_NAMES = new Set([
  'read_file',
  'fileread',
  'view_file',
  'view_file_outline',
  'view_code_item',
  'read_resource',
  'read',
  'list_dir',
  'write_file',
  'write_to_file',
  'edit',
  'edit_file',
  'replace_file_content',
  'multi_replace_file_content',
  'patch',
  'filechange',
  'sed_file',
  'notebook_edit',
  'find_by_name',
  'grep_search',
  'search_web',
  'web_search',
  'read_url_content',
  'open_browser_url',
  'update_steps',
  'ask_question',
  'manage_task',
  'manage_subagents',
  'invoke_subagent',
  'define_subagent',
  'send_message',
  'schedule',
  'run_workflow',
  'swarm',
  'post_message',
  'read_board',
  'swarm_wait',
])

const MIND_WRITE_CAPABILITY_RE =
  /^mind\.(?:identity\.set|realms\.upsert|entities\.(?:upsert|delete)|relations\.(?:upsert|delete)|memories\.(?:add|capture|delete)|principles\.(?:upsert|delete)|proposals\.(?:create|resolve|batch_resolve)|batch|assimilate|mirror|loops\.resolve|briefing\.publish|council|decisions\.(?:log|calibrate)|preflight\.(?:resolve|reconcile)|dream|reflex\.run|style\.samples\.(?:add|delete)|warroom)$/i

const MIND_CLI_WRITE_SUBCMD_RE =
  /^(?:identity\b|batch\b|capture\b|assimilate\b|council\b|dream\b|realms\s+upsert\b|entities\s+(?:upsert|delete)\b|relations\s+(?:upsert|delete)\b|memories\s+(?:add|capture|delete)\b|principles\s+(?:upsert|delete)\b|proposals\s+(?:create|resolve|batch-resolve|batch_resolve)\b|loops\s+resolve\b|briefing\s+publish\b|decisions\s+(?:log|calibrate)\b|preflight\s+(?:resolve|reconcile)\b|reflex\s+run\b|style(?:\s+samples?)?\s+(?:add|delete)\b)/i

function extractCommandLineFromTool(tool: Record<string, unknown>, args: Record<string, unknown>): string {
  for (const key of ['command', 'cmd', 'CommandLine', 'Command']) {
    if (typeof args[key] === 'string' && (args[key] as string).trim()) {
      return unwrapCommand(args[key] as string)
    }
  }
  const rawInput = tool.input
  if (typeof rawInput === 'string') {
    const trimmed = rawInput.trim()
    if (trimmed && !trimmed.startsWith('{')) {
      return unwrapCommand(trimmed)
    }
  }
  return ''
}

function isNoosphereWriteSegment(rawSegment: string): boolean {
  let seg = rawSegment.trim()
  if (!seg) return false
  // Strip shell grouping tokens, PowerShell call operator `&`, `rtk bypass`, and leading ENV=val assignments.
  seg = seg.replace(/^[({\s&]+/, '').trim()
  seg = seg.replace(/^rtk\s+bypass\s+/i, '').trim()
  while (/^[A-Za-z_][A-Za-z0-9_]*=(?:"[^"]*"|'[^']*'|[^\s]+)\s+/.test(seg)) {
    seg = seg.replace(/^[A-Za-z_][A-Za-z0-9_]*=(?:"[^"]*"|'[^']*'|[^\s]+)\s+/, '').trim()
  }

  // 1. Direct CLI invocation: [path/]aoa[.exe] or legacy [path/]astrorder-agent[.exe] [global-flags] mind <write-subcmd>
  const agentMatch = seg.match(
    /^(?:["'](?:[^"']*[\\/])?(?:aoa|astrorder-agent)(?:\.exe)?["']|(?:[^\s"'`]*[\\/])?(?:aoa|astrorder-agent)(?:\.exe)?)\s+([\s\S]+)$/i,
  )
  if (agentMatch) {
    let rest = agentMatch[1].trim()
    // Skip leading global flags before subcommand
    while (rest.startsWith('-')) {
      const flagWithVal = rest.match(/^--?(?:url|token|timeout|profile|caller|server|base-url)\s+(?:"[^"]*"|'[^']*'|[^\s]+)\s+([\s\S]+)$/i)
      if (flagWithVal) {
        rest = flagWithVal[1].trim()
        continue
      }
      const flagEq = rest.match(/^--?[A-Za-z0-9_-]+(?:=(?:"[^"]*"|'[^']*'|[^\s]+))?\s+([\s\S]+)$/)
      if (flagEq) {
        rest = flagEq[1].trim()
        continue
      }
      break
    }

    // `astrorder-agent invoke|call mind.<write_cap>`
    const invokeMatch = rest.match(/^(?:invoke|call)\s+(mind\.[a-z0-9_.-]+)/i)
    if (invokeMatch) {
      return MIND_WRITE_CAPABILITY_RE.test(invokeMatch[1])
    }

    // `astrorder-agent mind <subcmd>`
    const mindMatch = rest.match(/^mind\s+([\s\S]+)$/i)
    if (!mindMatch) return false
    const mindRest = mindMatch[1].trim()
    if (MIND_CLI_WRITE_SUBCMD_RE.test(mindRest)) return true
    if (/^mirror\b/i.test(mindRest) && /--save-as-memory\b/i.test(mindRest)) return true
    if (/^warroom\b/i.test(mindRest) && /(?:^|\s)(?:--objective|-o)(?:\s|=)/i.test(mindRest)) return true
    return false
  }

  // 2. Direct HTTP write to /api/v1/noosphere/
  if (
    /^(?:curl(?:\.exe)?|invoke-restmethod|invoke-webrequest|irm|iwr)\b/i.test(seg) &&
    /\/api\/v1\/noosphere\//i.test(seg) &&
    /(?:-X|--request|-Method)\s+["']?(?:POST|PUT|PATCH|DELETE)\b|(?:^|\s)(?:-d|--data|--data-raw|--data-binary|-Body)\b/i.test(
      seg,
    )
  ) {
    return true
  }

  return false
}

function hasNoosphereWriteCommand(commandStr: string): boolean {
  const segments = commandStr.split(/(?:&&|\|\||[;\n]|\s+\|\s+)+/)
  return segments.some((seg) => isNoosphereWriteSegment(seg))
}

function classifyToolInvocation(msg: Message): { allow: boolean; cmdText: string; hasExplicitCommand: boolean } {
  const tool = msg.tool as Record<string, unknown> | null | undefined
  if (!tool) return { allow: false, cmdText: '', hasExplicitCommand: false }

  const status = typeof tool.status === 'string' ? tool.status.toLowerCase() : ''
  if (status === 'failed' || status === 'error' || status === 'running') {
    return { allow: false, cmdText: '', hasExplicitCommand: false }
  }

  const toolName = typeof tool.name === 'string' ? tool.name.trim().toLowerCase() : ''
  if (toolName && NON_NOOSPHERE_TOOL_NAMES.has(toolName)) {
    return { allow: false, cmdText: '', hasExplicitCommand: false }
  }

  const args = extractToolArgs(tool)
  const cap = typeof args.capability === 'string' ? args.capability.trim() : ''
  const action = typeof args.action === 'string' ? args.action.trim() : ''

  // Direct MCP / AgentAPI Noosphere capability call
  const directMindCap =
    (toolName.startsWith('mind.') ? toolName : '') ||
    (toolName.includes('/mind.') ? toolName.slice(toolName.indexOf('/mind.') + 1) : '') ||
    (toolName.includes(':mind.') ? toolName.slice(toolName.indexOf(':mind.') + 1) : '') ||
    (cap.toLowerCase().startsWith('mind.') ? cap : '') ||
    (action.toLowerCase().startsWith('mind.') ? action : '')
  if (directMindCap) {
    return {
      allow: MIND_WRITE_CAPABILITY_RE.test(directMindCap),
      cmdText: directMindCap,
      hasExplicitCommand: true,
    }
  }

  // Shell / command execution tool
  const commandStr = extractCommandLineFromTool(tool, args)
  const isShellTool = SHELL_TOOL_NAMES.has(toolName) || Boolean(commandStr)
  if (!isShellTool) {
    return { allow: false, cmdText: toolName, hasExplicitCommand: false }
  }

  if (commandStr) {
    return {
      allow: hasNoosphereWriteCommand(commandStr),
      cmdText: commandStr,
      hasExplicitCommand: true,
    }
  }

  // Fallback for runtimes whose historical shell tool rows omit command arguments (e.g. legacy Hermes `terminal`)
  return { allow: true, cmdText: toolName, hasExplicitCommand: false }
}

function isLikelyNonMindShellDump(rawOutput: string): boolean {
  const head = rawOutput.slice(0, 400)
  if (/^Showing lines \d+/m.test(head)) return true
  if (/^---\s+a\//m.test(head) || /^\+\+\+\s+b\//m.test(head)) return true
  return false
}

function isReadOnlyJsonPayload(obj: Record<string, unknown>): boolean {
  // mind.overview
  if (Array.isArray(obj.realms) && Array.isArray(obj.entities) && obj.counts && typeof obj.counts === 'object') {
    return true
  }
  // mind.realms.projects (returns { ok: true, realm: {...}, matched_projects: [...], unmatched_projects: [...] })
  if (Array.isArray(obj.matched_projects) || Array.isArray(obj.unmatched_projects)) {
    return true
  }
  // mind.entities.get returns { ok: true, entity, relations: [...], memories: [...] }
  if (obj.entity && (Array.isArray(obj.relations) || Array.isArray(obj.memories))) {
    return true
  }
  // mind.capsule
  if (typeof obj.char_count === 'number' && typeof obj.text === 'string' && !obj.memory && !obj.saved_memory) {
    return true
  }
  // mind.pulse / mind.domino / mind.graphrag / mind.loops (read-only) / mind.saydo / mind.warroom (list)
  if (obj.pulse && typeof obj.pulse === 'object' && !obj.entity) return true
  if (Array.isArray(obj.hits) && !obj.entities_upserted) return true
  if (Array.isArray(obj.impacts) && !obj.entities_upserted) return true
  if (Array.isArray(obj.owed_to_me) && !obj.loop_id) return true
  if (Array.isArray(obj.missions) && !obj.mission) return true
  if (Array.isArray(obj.orders) && !obj.order && !obj.log) return true
  return false
}

function deleteLabelForId(deletedId: string): string {
  if (deletedId.startsWith('ent_')) return '已删除实体'
  if (deletedId.startsWith('rel_')) return '已删除关系'
  if (deletedId.startsWith('mem_')) return '已删除记忆'
  if (deletedId.startsWith('pri_')) return '已删除准则'
  if (deletedId.startsWith('vs_')) return '已删除原话范本'
  return '已移除记录'
}

/**
 * Extracts a compact Noosphere mutation summary from the tool messages executed during an assistant turn.
 * Returns null if the turn did not mutate Noosphere state.
 */
export function extractNoosphereSyncReceipt(turnToolMessages: Message[]): NoosphereSyncReceiptSummary | null {
  if (!turnToolMessages || turnToolMessages.length === 0) return null

  const summary: NoosphereSyncReceiptSummary = {
    entitiesCount: 0,
    relationsCount: 0,
    memoriesCount: 0,
    principlesCount: 0,
    realmsCount: 0,
    decisionsCount: 0,
    proposalsResolved: 0,
    loopsResolved: 0,
    preflightsResolved: 0,
    samplesAdded: 0,
    briefingsPublished: 0,
    deletedCount: 0,
    councilRuns: 0,
    dreamRuns: 0,
    warroomRuns: 0,
    assimilateCreated: 0,
    identityUpdated: false,
    entityRefs: [],
    notes: [],
    noteLinks: [],
  }
  const seenEntityIds = new Set<string>()
  const noteRealm = (raw: unknown) => {
    if (typeof raw === 'string' && raw.trim() && !summary.primaryRealmId) {
      summary.primaryRealmId = raw.trim()
    }
  }
  const pushEntity = (id: string, label: string, realmId?: string) => {
    const cleanId = id.trim()
    if (!cleanId || seenEntityIds.has(cleanId)) return
    seenEntityIds.add(cleanId)
    const cleanRealm = realmId?.trim() || undefined
    if (cleanRealm) noteRealm(cleanRealm)
    summary.entityRefs.push({ id: cleanId, label: label.trim() || cleanId, realmId: cleanRealm })
  }
  const pushNote = (link: NoosphereSyncNoteLink) => {
    const cleanText = link.text.trim()
    if (!cleanText) return
    summary.notes.push(cleanText)
    summary.noteLinks.push({ ...link, text: cleanText })
  }

  for (const msg of turnToolMessages) {
    if (msg.role !== 'tool' && msg.kind !== 'tool') continue
    const invocation = classifyToolInvocation(msg)
    if (!invocation.allow) continue
    const cmdText = invocation.cmdText

    const rawOutput =
      typeof msg.tool?.output === 'string' && msg.tool.output.trim()
        ? msg.tool.output
        : typeof msg.text === 'string'
          ? msg.text
          : ''
    if (!rawOutput || !rawOutput.includes('"ok"')) continue
    if (!invocation.hasExplicitCommand && isLikelyNonMindShellDump(rawOutput)) continue

    const candidates = extractJsonCandidates(rawOutput)
    for (const obj of candidates) {
      if (obj.ok !== true) continue
      if (isReadOnlyJsonPayload(obj)) continue

      // 1. mind.batch / mind.relations.upsert
      const entN = asPositiveInt(obj.entities_upserted)
      const relN = asPositiveInt(obj.relations_upserted)
      const memN = asPositiveInt(obj.memories_upserted)
      const priN = asPositiveInt(obj.principles_upserted)
      const realmN = asPositiveInt(obj.realms_upserted)
      if (entN || relN || memN || priN || realmN || obj.identity_updated === true) {
        summary.entitiesCount += entN
        summary.relationsCount += relN
        summary.memoriesCount += memN
        summary.principlesCount += priN
        summary.realmsCount += realmN
        const batchRealm =
          typeof obj.realm_id === 'string'
            ? obj.realm_id
            : typeof obj.default_realm_id === 'string'
              ? obj.default_realm_id
              : undefined
        if (batchRealm) noteRealm(batchRealm)
        if (obj.identity_updated === true) summary.identityUpdated = true
        // Prefer enriched BatchResponse.entities ([{ id, name, realm_id }]) over symbolic ref_map keys
        if (Array.isArray(obj.entities)) {
          for (const rawEnt of obj.entities) {
            if (!rawEnt || typeof rawEnt !== 'object') continue
            const ent = rawEnt as Record<string, unknown>
            if (typeof ent.id === 'string' && ent.id.startsWith('ent_')) {
              pushEntity(
                ent.id,
                typeof ent.name === 'string' && ent.name.trim() ? ent.name : ent.id,
                typeof ent.realm_id === 'string' ? ent.realm_id : batchRealm,
              )
            }
          }
        }
        if (obj.ref_map && typeof obj.ref_map === 'object' && !Array.isArray(obj.ref_map)) {
          for (const [ref, id] of Object.entries(obj.ref_map as Record<string, unknown>)) {
            if (typeof id === 'string' && id.startsWith('ent_')) {
              pushEntity(id, ref, batchRealm)
            }
          }
        }
        continue
      }

      // 2. mind.identity.set
      if (
        obj.identity &&
        typeof obj.identity === 'object' &&
        !Array.isArray(obj.identity) &&
        !Array.isArray(obj.realms) &&
        !Array.isArray(obj.entities)
      ) {
        summary.identityUpdated = true
        const ident = obj.identity as Record<string, unknown>
        if (typeof ident.owner_name === 'string' && ident.owner_name.trim()) {
          pushNote({ text: `身份：${ident.owner_name.trim()}`, tab: 'codex' })
        }
        continue
      }

      // 3. mind.realms.upsert
      if (obj.realm && typeof obj.realm === 'object' && !Array.isArray(obj.realm)) {
        const rm = obj.realm as Record<string, unknown>
        if (typeof rm.id === 'string' && rm.id.trim()) {
          summary.realmsCount += 1
          noteRealm(rm.id)
          if (typeof rm.name === 'string' && rm.name.trim()) {
            pushNote({ text: `领域：${rm.name.trim()}`, tab: 'codex', realmId: rm.id })
          }
          continue
        }
      }

      // 4. mind.entities.upsert (never mind.entities.get — relations/memories already filtered above)
      if (obj.entity && typeof obj.entity === 'object' && !Array.isArray(obj.entity)) {
        const ent = obj.entity as Record<string, unknown>
        if (typeof ent.id === 'string' && ent.id.startsWith('ent_')) {
          summary.entitiesCount += 1
          pushEntity(
            ent.id,
            typeof ent.name === 'string' ? ent.name : ent.id,
            typeof ent.realm_id === 'string' ? ent.realm_id : undefined,
          )
          continue
        }
      }

      // 5. mind.memories.add / capture / update
      if (obj.memory && typeof obj.memory === 'object' && !Array.isArray(obj.memory)) {
        const mem = obj.memory as Record<string, unknown>
        if (typeof mem.id === 'string' && mem.id.startsWith('mem_')) {
          summary.memoriesCount += 1
          const realmId = typeof mem.realm_id === 'string' ? mem.realm_id : undefined
          noteRealm(realmId)
          if (typeof mem.title === 'string' && mem.title.trim()) {
            pushNote({
              text: `记忆：${mem.title.trim()}`,
              tab: 'codex',
              paramKey: 'memory',
              paramId: mem.id,
              realmId,
            })
          }
          continue
        }
      }

      // 6. mind.mirror with saved_memory
      if (obj.saved_memory && typeof obj.saved_memory === 'object' && !Array.isArray(obj.saved_memory)) {
        const mem = obj.saved_memory as Record<string, unknown>
        if (typeof mem.id === 'string' && mem.id.startsWith('mem_')) {
          summary.memoriesCount += 1
          const realmId = typeof mem.realm_id === 'string' ? mem.realm_id : undefined
          noteRealm(realmId)
          if (typeof mem.title === 'string' && mem.title.trim()) {
            pushNote({
              text: `记忆：${mem.title.trim()}`,
              tab: 'codex',
              paramKey: 'memory',
              paramId: mem.id,
              realmId,
            })
          }
          continue
        }
      }

      // 7. mind.principles.upsert
      if (obj.principle && typeof obj.principle === 'object' && !Array.isArray(obj.principle)) {
        const pri = obj.principle as Record<string, unknown>
        if (typeof pri.id === 'string' && pri.id.startsWith('pri_')) {
          summary.principlesCount += 1
          const realmId = typeof pri.realm_id === 'string' ? pri.realm_id : undefined
          noteRealm(realmId)
          if (typeof pri.title === 'string' && pri.title.trim()) {
            pushNote({
              text: `准则：${pri.title.trim()}`,
              tab: 'codex',
              paramKey: 'principle',
              paramId: pri.id,
              realmId,
            })
          }
          continue
        }
      }

      // 8. mind.decisions.log
      if (obj.decision && typeof obj.decision === 'object' && !Array.isArray(obj.decision)) {
        const dec = obj.decision as Record<string, unknown>
        if (typeof dec.id === 'string' && dec.id.trim()) {
          summary.decisionsCount += 1
          const realmId = typeof dec.realm_id === 'string' ? dec.realm_id : undefined
          noteRealm(realmId)
          if (typeof dec.title === 'string' && dec.title.trim()) {
            pushNote({
              text: `决策：${dec.title.trim()}`,
              tab: 'council',
              paramKey: 'decision',
              paramId: dec.id,
              realmId,
            })
          }
          continue
        }
      }

      // 9. mind.proposals.create / resolve / batch_resolve
      if (obj.proposal && typeof obj.proposal === 'object' && !Array.isArray(obj.proposal)) {
        const prop = obj.proposal as Record<string, unknown>
        if (typeof prop.id === 'string' && prop.id.startsWith('prop_')) {
          const realmId = typeof prop.realm_id === 'string' ? prop.realm_id : undefined
          noteRealm(realmId)
          if (prop.status === 'pending') {
            summary.assimilateCreated += 1
            if (typeof prop.title === 'string' && prop.title.trim()) {
              pushNote({ text: `待确认：${prop.title.trim()}`, tab: 'pulse', realmId })
            }
          } else {
            summary.proposalsResolved += 1
          }
          continue
        }
      }
      if (
        asPositiveInt(obj.resolved) > 0 &&
        (Array.isArray(obj.proposals) || obj.action === 'accept' || obj.action === 'dismiss')
      ) {
        summary.proposalsResolved += asPositiveInt(obj.resolved)
        noteRealm(obj.realm_id)
        continue
      }

      // 10. mind.loops.resolve (skip read-only draft_nudge)
      if (
        typeof obj.loop_id === 'string' &&
        obj.loop_id.trim() &&
        typeof obj.action === 'string' &&
        obj.action !== 'draft_nudge'
      ) {
        summary.loopsResolved += 1
        const lp = obj.loop && typeof obj.loop === 'object' ? (obj.loop as Record<string, unknown>) : null
        const realmId = typeof lp?.realm_id === 'string' ? lp.realm_id : undefined
        noteRealm(realmId)
        if (typeof lp?.title === 'string' && lp.title.trim()) {
          pushNote({ text: `承诺：${lp.title.trim()}`, tab: 'pulse', realmId })
        }
        continue
      }

      // 11. mind.preflight.resolve / reconcile
      if (obj.pack && typeof obj.pack === 'object' && !Array.isArray(obj.pack)) {
        const pack = obj.pack as Record<string, unknown>
        if (typeof pack.id === 'string' && pack.id.trim()) {
          summary.preflightsResolved += 1
          const realmId = typeof pack.realm_id === 'string' ? pack.realm_id : undefined
          noteRealm(realmId)
          if (typeof pack.title === 'string' && pack.title.trim()) {
            pushNote({ text: `预审：${pack.title.trim()}`, tab: 'pulse', realmId })
          }
          continue
        }
      }
      if (
        asPositiveInt(obj.dismissed) > 0 &&
        !Array.isArray(obj.items) &&
        (Array.isArray(obj.dismissed_ids) || /\bpreflight\b/i.test(cmdText))
      ) {
        summary.preflightsResolved += asPositiveInt(obj.dismissed)
        continue
      }

      // 12. mind.assimilate
      if (asPositiveInt(obj.created_proposals) > 0 && typeof obj.assimilated_at === 'string') {
        summary.assimilateCreated += asPositiveInt(obj.created_proposals)
        noteRealm(obj.realm_id)
        continue
      }

      // 13. mind.council & mind.dream
      if (obj.run && typeof obj.run === 'object' && !Array.isArray(obj.run)) {
        const run = obj.run as Record<string, unknown>
        const runId = typeof run.id === 'string' ? run.id : ''
        const realmId = typeof run.realm_id === 'string' ? run.realm_id : undefined
        if (Array.isArray(run.seats) || runId.startsWith('council')) {
          summary.councilRuns += 1
          noteRealm(realmId)
          if (typeof run.prompt === 'string' && run.prompt.trim()) {
            pushNote({ text: `推演：${run.prompt.trim().slice(0, 28)}`, tab: 'council', realmId })
          }
          continue
        }
        if (typeof run.ran_at === 'string' || runId.startsWith('dream') || typeof run.created_proposals === 'number') {
          summary.dreamRuns += 1
          noteRealm(realmId)
          const created = asPositiveInt(run.created_proposals)
          pushNote({
            text: created > 0 ? `夜间整理：新增 ${created} 条待确认` : '夜间整理已完成',
            tab: 'pulse',
            realmId,
          })
          continue
        }
      }

      // 14. mind.warroom
      if (obj.mission && typeof obj.mission === 'object' && !Array.isArray(obj.mission)) {
        const mission = obj.mission as Record<string, unknown>
        if (typeof mission.id === 'string' && mission.id.trim()) {
          summary.warroomRuns += 1
          const realmId = typeof mission.realm_id === 'string' ? mission.realm_id : undefined
          noteRealm(realmId)
          const title =
            (typeof mission.title === 'string' && mission.title.trim()) ||
            (typeof mission.objective === 'string' && mission.objective.trim().slice(0, 28)) ||
            ''
          if (title) pushNote({ text: `协同推演：${title}`, tab: 'council', realmId })
          continue
        }
      }

      // 15. mind.style.samples.add
      if (obj.sample && typeof obj.sample === 'object' && !Array.isArray(obj.sample)) {
        const smp = obj.sample as Record<string, unknown>
        if (typeof smp.id === 'string' && smp.id.startsWith('vs_')) {
          summary.samplesAdded += 1
          const realmId = typeof smp.realm_id === 'string' ? smp.realm_id : undefined
          noteRealm(realmId)
          const who = typeof smp.target_name === 'string' && smp.target_name.trim() ? smp.target_name.trim() : '风格范本'
          pushNote({ text: `原话范本：${who}`, tab: 'codex', realmId })
          continue
        }
      }

      // 16. mind.briefing / mind.briefing.publish
      if (obj.briefing && typeof obj.briefing === 'object' && !Array.isArray(obj.briefing)) {
        const br = obj.briefing as Record<string, unknown>
        if (typeof br.id === 'string' && br.id.startsWith('brief_')) {
          summary.briefingsPublished += 1
          const realmId = typeof br.realm_id === 'string' ? br.realm_id : undefined
          noteRealm(realmId)
          if (typeof br.title === 'string' && br.title.trim()) {
            pushNote({ text: `简报：${br.title.trim()}`, tab: 'pulse', realmId })
          }
          continue
        }
      }

      // 17. mind.*.delete (entities / relations / memories / principles / style samples)
      if (typeof obj.deleted_id === 'string' && obj.deleted_id.trim()) {
        const delId = obj.deleted_id.trim()
        const isKnownMindPrefix = /^(ent_|rel_|mem_|pri_|vs_|realm_)/.test(delId)
        if (isKnownMindPrefix || /\bmind\b/i.test(cmdText)) {
          summary.deletedCount += 1
          pushNote({ text: deleteLabelForId(delId) })
          continue
        }
      }
    }
  }

  const total =
    summary.entitiesCount +
    summary.relationsCount +
    summary.memoriesCount +
    summary.principlesCount +
    summary.realmsCount +
    summary.decisionsCount +
    summary.proposalsResolved +
    summary.loopsResolved +
    summary.preflightsResolved +
    summary.samplesAdded +
    summary.briefingsPublished +
    summary.deletedCount +
    summary.councilRuns +
    summary.dreamRuns +
    summary.warroomRuns +
    summary.assimilateCreated +
    (summary.identityUpdated ? 1 : 0)

  return total > 0 ? summary : null
}

function resolvePrimaryDestination(receipt: NoosphereSyncReceiptSummary): {
  tab: 'constellation' | 'codex' | 'pulse' | 'council'
  label: string
} {
  if (receipt.entitiesCount > 0 || receipt.relationsCount > 0 || receipt.entityRefs.length > 0) {
    return { tab: 'constellation', label: '脉络' }
  }
  if (
    receipt.memoriesCount > 0 ||
    receipt.principlesCount > 0 ||
    receipt.identityUpdated ||
    receipt.samplesAdded > 0 ||
    receipt.realmsCount > 0
  ) {
    return { tab: 'codex', label: '准则' }
  }
  if (receipt.decisionsCount > 0 || receipt.councilRuns > 0 || receipt.warroomRuns > 0) {
    return { tab: 'council', label: '推演' }
  }
  return { tab: 'pulse', label: '总览' }
}

export function NoosphereSyncReceiptStrip({ receipt }: { receipt: NoosphereSyncReceiptSummary }) {
  const navigate = useNavigate()
  const location = useLocation()
  const noosphereEnabled = usePluginSettingsStore((s) => s.isPluginEnabled(WORKSPACE_NOOSPHERE_PLUGIN_ID))
  const [expanded, setExpanded] = useState(false)
  const [showAllEntities, setShowAllEntities] = useState(false)
  const [showAllNotes, setShowAllNotes] = useState(false)
  if (!noosphereEnabled) return null

  const basePath = location.pathname.startsWith('/mobile') ? '/mobile/noosphere' : '/noosphere'
  const destination = resolvePrimaryDestination(receipt)

  const badges: string[] = []
  if (receipt.entitiesCount > 0) badges.push(`${receipt.entitiesCount} 实体`)
  if (receipt.relationsCount > 0) badges.push(`${receipt.relationsCount} 关系`)
  if (receipt.memoriesCount > 0) badges.push(`${receipt.memoriesCount} 记忆`)
  if (receipt.principlesCount > 0) badges.push(`${receipt.principlesCount} 准则`)
  if (receipt.realmsCount > 0) badges.push(`${receipt.realmsCount} 领域`)
  if (receipt.decisionsCount > 0) badges.push(`${receipt.decisionsCount} 决策`)
  if (receipt.samplesAdded > 0) badges.push(`${receipt.samplesAdded} 范本`)
  if (receipt.proposalsResolved > 0) badges.push(`处理 ${receipt.proposalsResolved} 待确认`)
  if (receipt.loopsResolved > 0) badges.push(`跟进 ${receipt.loopsResolved} 承诺`)
  if (receipt.preflightsResolved > 0) badges.push(`处理 ${receipt.preflightsResolved} 预审`)
  if (receipt.briefingsPublished > 0) badges.push(`发布 ${receipt.briefingsPublished} 简报`)
  if (receipt.assimilateCreated > 0) badges.push(`提炼 ${receipt.assimilateCreated} 提案`)
  if (receipt.councilRuns > 0) badges.push(`${receipt.councilRuns} 次推演`)
  if (receipt.dreamRuns > 0) badges.push('夜间整理')
  if (receipt.warroomRuns > 0) badges.push(`${receipt.warroomRuns} 协同推演`)
  if (receipt.deletedCount > 0) badges.push(`清理 ${receipt.deletedCount} 项`)
  if (receipt.identityUpdated) badges.push('更新身份')

  const noteItems: NoosphereSyncNoteLink[] =
    receipt.noteLinks && receipt.noteLinks.length > 0
      ? receipt.noteLinks
      : receipt.notes.map((text) => ({ text }))
  const hasDetails = receipt.entityRefs.length > 0 || noteItems.length > 0

  const visibleEntities = showAllEntities
    ? receipt.entityRefs
    : receipt.entityRefs.slice(0, INITIAL_ENTITY_PILLS)
  const hiddenEntityCount = Math.max(0, receipt.entityRefs.length - visibleEntities.length)

  const visibleNotes = showAllNotes ? noteItems : noteItems.slice(0, INITIAL_NOTES_SHOWN)
  const hiddenNoteCount = Math.max(0, noteItems.length - visibleNotes.length)

  return (
    <div className="noo-chat-receipt" data-testid="noosphere-sync-receipt">
      <div className="noo-chat-receipt-bar">
        <img
          src="/ui-icons/noosphere.webp"
          alt=""
          className="noo-chat-receipt-icon"
          width={15}
          height={15}
          decoding="async"
        />
        <span className="noo-chat-receipt-label">已同步识海</span>
        <span className="noo-chat-receipt-badges">{badges.join(' · ')}</span>
        <div className="noo-chat-receipt-actions">
          {hasDetails && (
            <button
              type="button"
              className="noo-chat-receipt-btn"
              onClick={() => setExpanded((v) => !v)}
              aria-expanded={expanded}
            >
              {expanded ? <IconChevronDown size={12} /> : <IconChevronRight size={12} />}
              <span>{expanded ? '收起' : '明细'}</span>
            </button>
          )}
          <button
            type="button"
            className="noo-chat-receipt-btn is-link"
            onClick={() => {
              const params = new URLSearchParams({ tab: destination.tab })
              if (receipt.primaryRealmId) params.set('realm', receipt.primaryRealmId)
              navigate(`${basePath}?${params.toString()}`)
            }}
          >
            <span>{destination.label}</span>
            <IconArrowUpRight size={12} />
          </button>
        </div>
      </div>
      {expanded && hasDetails && (
        <div className="noo-chat-receipt-details">
          {receipt.entityRefs.length > 0 && (
            <div className="noo-chat-receipt-pills">
              {visibleEntities.map((ref) => (
                <button
                  key={ref.id}
                  type="button"
                  className="noo-chat-receipt-pill"
                  onClick={() => {
                    const params = new URLSearchParams({ tab: 'constellation', entity: ref.id })
                    const targetRealm = ref.realmId || receipt.primaryRealmId
                    if (targetRealm) params.set('realm', targetRealm)
                    navigate(`${basePath}?${params.toString()}`)
                  }}
                  title={`在识海脉络中定位 ${ref.label}`}
                >
                  {ref.label}
                </button>
              ))}
              {hiddenEntityCount > 0 && (
                <button
                  type="button"
                  className="noo-chat-receipt-more"
                  onClick={() => setShowAllEntities(true)}
                >
                  +{hiddenEntityCount} 更多
                </button>
              )}
            </div>
          )}
          {noteItems.length > 0 && (
            <div className="noo-chat-receipt-notes">
              {visibleNotes.map((note, i) => {
                if (note.tab && note.paramKey && note.paramId) {
                  return (
                    <button
                      key={`${note.paramKey}-${note.paramId}-${i}`}
                      type="button"
                      className="noo-chat-receipt-note is-link"
                      onClick={() => {
                        const params = new URLSearchParams({
                          tab: note.tab!,
                          [note.paramKey!]: note.paramId!,
                        })
                        const targetRealm = note.realmId || receipt.primaryRealmId
                        if (targetRealm) params.set('realm', targetRealm)
                        navigate(`${basePath}?${params.toString()}`)
                      }}
                    >
                      <span>{note.text}</span>
                      <IconArrowUpRight size={11} aria-hidden="true" />
                    </button>
                  )
                }
                return (
                  <span key={i} className="noo-chat-receipt-note">
                    {note.text}
                  </span>
                )
              })}
              {hiddenNoteCount > 0 && (
                <button
                  type="button"
                  className="noo-chat-receipt-more"
                  onClick={() => setShowAllNotes(true)}
                >
                  +{hiddenNoteCount} 更多
                </button>
              )}
            </div>
          )}
        </div>
      )}
    </div>
  )
}
