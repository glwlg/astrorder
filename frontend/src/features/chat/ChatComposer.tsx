import { IconPaperclip, IconPlus, IconPlayerStop, IconX } from '@tabler/icons-react'
import { BrainIcon, LightningIcon, MicrophoneIcon, MultiReviewIcon } from '../../components/workbenchIcons'
import { Badge, Button, Group, Paper, Stack, Text, Textarea, Tooltip } from '@mantine/core'
import { InlineNotice } from '../../components/InlineNotice'
import { useQueryClient } from '@tanstack/react-query'
import { type ChangeEvent, type ClipboardEvent, type DragEvent, type KeyboardEvent, lazy, memo, Suspense, useCallback, useEffect, useMemo, useRef, useState, useSyncExternalStore } from 'react'
import { useShallow } from 'zustand/react/shallow'
import { ApiError, api } from '../../api/client'
import { isDraftSendable, newCommandId, scopeKey } from '../../domain/semantics'
import type { Agent, Command, CommandAction, DraftAttachment, DraftState, Message, Session, SessionRef, Task } from '../../domain/types'
import { selectCommands, useAstrorderStore } from '../../state/store'
import { submitBrowserCommand } from './commandActions'
import { applyVoiceTranscript, useBLERemoteVoice, useVoiceInput } from './useVoiceInput'
import { SessionModelControl } from './SessionModelControl'
import { ComposerSkillPicker, insertSkillIntoText, type PickerSkillItem } from './ComposerSkillPicker'
import { GitStatusBar } from './GitStatusBar'
import { GoalManager } from './GoalManager'
import { clipboardFiles } from './composerMedia'
import { notifySessionSubmitted } from '../../hooks/useSessionOrder'
import '../agents/agentsLayout.css'
import { ApprovalModeControl } from './ApprovalModeControl'
import { sharedServerOutbox } from '../mobile/serverOutbox'
import type { OutboxEntry } from '../mobile/mobileOutbox'
import { mobileOutboxStorage } from '../mobile/mobileOutboxStorage'
import { AgentCommandMenu, AgentMentionMenu, buildCommandMenuItems, type CommandMenuItem, filterAgentMentions, formatAgentMention, isMultiReviewSlashTrigger, useAgentCommands, useAgentMentions, useFileMentions, useGitBranches } from './AgentCommandMenu'
import { useBots } from '../bots/useBots'
import { useSidecarStore } from '../sidecar/sidecarStore'
import { expandSystemMentions } from './systemMentions'
import { draftStorage, usePersistentDraft } from './draftStorage'
import { isUnsentError, removeUnsentMessage, restoreUnsentDraft, sendErrorMessage } from './sendFailure'
import { DraftShelfControl } from './DraftShelfControl'
import { resolveProjectDraftShelf } from './draftShelfScope'
import { displaySessionTitle } from '../../components/sessionRailModel'
import { queueBlockReason } from './queueBlockReason'
import { VOICE_INPUT_PLUGIN_ID } from '../plugins/builtinPlugins'
import { extensionRegistry } from '../extensions/extensionRegistry'
import { usePluginSettingsStore } from '../plugins/pluginSettingsStore'
import { useIsOfficeExperience } from '../office/appProfile'
import { OfficeSourcesBar, type PinnedOfficeSource } from '../office/OfficeSourcesBar'
import { buildPersonaPromptBlock, ensureOfficePersonaSynced, readCachedOfficePersona } from '../office/officePersona'

const MultiAgentReviewModal = lazy(() =>
  import('./MultiAgentReviewModal').then((m) => ({ default: m.MultiAgentReviewModal })),
)
const OfficeTemplateModal = lazy(() =>
  import('../office/OfficeTemplateModal').then((m) => ({ default: m.OfficeTemplateModal })),
)


const UNCOMMITTED_REVIEW_MESSAGE = '请检查我未提交的更改'

export interface InterpretedGatewayError {
  type: 'quota' | 'disconnect' | 'auth' | 'context' | 'generic'
  title: string
  description: string
  isKnownGatewayIssue: boolean
  suggestions?: string[]
  recommendedModel?: { provider: string; model: string; label: string }
}

export function interpretGatewayError(rawError?: string | null): InterpretedGatewayError | null {
  if (!rawError || typeof rawError !== 'string') return null
  const lower = rawError.toLowerCase()
  if (
    lower.includes('quota') ||
    lower.includes('rate limit') ||
    lower.includes('rate_limit') ||
    lower.includes('429') ||
    lower.includes('insufficient_quota') ||
    lower.includes('allowance') ||
    lower.includes('额度') ||
    lower.includes('超出限额')
  ) {
    return {
      type: 'quota',
      title: '当前模型额度已用完或请求受限',
      description: '所选模型的调用额度已用完或暂时触发速率限制，建议在下方切换其他可用模型，或精简对话内容后稍后重试。',
      isKnownGatewayIssue: true,
      suggestions: ['在下方模型选择器中切换其他可用模型', '开启新对话或精简当前对话内容后重试'],
    }
  }
  if (
    lower.includes('server disconnected without sending a response') ||
    lower.includes('remoteprotocolerror') ||
    lower.includes('apiconnectionerror') ||
    lower.includes('connection error') ||
    lower.includes('econnrefused') ||
    lower.includes('etimedout') ||
    lower.includes('502 bad gateway') ||
    lower.includes('网关连接')
  ) {
    return {
      type: 'disconnect',
      title: '网关服务断开或连接超时',
      description: '上游 LLM 服务断开连接或未返回响应，可能是网络抖动或网关暂时脱机。',
      isKnownGatewayIssue: true,
    }
  }
  if (
    lower.includes('account is paused') ||
    lower.includes('account paused') ||
    lower.includes('suspended') ||
    lower.includes('deactivated') ||
    lower.includes('401') ||
    lower.includes('unauthorized') ||
    lower.includes('账号已暂停')
  ) {
    return {
      type: 'auth',
      title: '网关上游账号已暂停或凭据失效',
      description: '当前模型所绑定的上游服务账号已被暂停或失效，请在网关后台检查账号健康状态。',
      isKnownGatewayIssue: true,
    }
  }
  if (
    lower.includes('context_length_exceeded') ||
    lower.includes('maximum context length') ||
    lower.includes('context window') ||
    lower.includes('上下文长度超出')
  ) {
    return {
      type: 'context',
      title: '上下文超出模型窗口限制',
      description: '输入及历史消息已达到当前模型的上下文上限，建议发送 /compact 压缩会话或切换至长上下文模型。',
      isKnownGatewayIssue: true,
    }
  }
  return {
    type: 'generic',
    title: '命令执行异常',
    description: rawError,
    isKnownGatewayIssue: false,
  }
}

const EMPTY_DRAFT: DraftState = { text: '', attachments: [], sessionRefs: [] }
const EMPTY_COMMAND_ITEMS: CommandMenuItem[] = []
const EMPTY_MENTION_ITEMS: import('../../domain/types').AgentMention[] = []

const MemoGoalManager = memo(GoalManager)
const MemoGitStatusBar = memo(GitStatusBar)
const MemoDraftShelfControl = memo(DraftShelfControl)
const MemoApprovalModeControl = memo(ApprovalModeControl)
const MemoSessionModelControl = memo(SessionModelControl)
const MemoAgentCommandMenu = memo(AgentCommandMenu)
const MemoAgentMentionMenu = memo(AgentMentionMenu)

const DraftImageThumb = memo(function DraftImageThumb({
  file,
  onClick,
}: {
  file: File
  onClick: () => void
}) {
  const [url, setUrl] = useState('')
  useEffect(() => {
    const objectUrl = URL.createObjectURL(file)
    setUrl(objectUrl)
    return () => {
      URL.revokeObjectURL(objectUrl)
    }
  }, [file])
  if (!url) return null
  return (
    <img
      className="draft-thumb"
      src={url}
      alt={file.name}
      onClick={(e) => {
        e.stopPropagation()
        onClick()
      }}
      style={{ cursor: 'zoom-in' }}
      title="查看大图"
    />
  )
})

function fileToDataUrl(file: File): Promise<string> {
  return new Promise((resolve, reject) => {
    const reader = new FileReader()
    reader.onload = () => resolve(String(reader.result))
    reader.onerror = () => reject(reader.error)
    reader.readAsDataURL(file)
  })
}

function parseSessionDrag(event: DragEvent): SessionRef | null {
  const raw = event.dataTransfer?.getData('application/x-astrorder-session')
  if (!raw) return null
  try {
    const item = JSON.parse(raw)
    const agentId = item.agent_id
    const id = item.id
    if (!agentId || !id) return null
    return { key: item.key || `${agentId}::${id}`, agent_id: agentId, id, title: item.title || '未命名会话' }
  } catch {
    return null
  }
}

function composeOutgoingText(text: string, refs: SessionRef[], sessionKey: string): string {
  const processed = expandSystemMentions(text, sessionKey)

  if (!refs.length) return processed
  const lines = refs.map((ref) => `- ${ref.title || '未命名会话'} (${ref.key})`)
  const block = `星序会话引用：\n${lines.join('\n')}\n需要这些会话的内容时，加载 astrorder-sessions 技能，通过技能目录内的 astrorder-agent sessions read --key <会话键> 读取上列会话。`
  return processed.trim() ? `${block}\n\n${processed}` : block
}
function hasCapability(agent: Agent | undefined, capability: string): boolean {
  if (!agent) return capability === 'chat' // 默认允许聊天，不设无谓门槛
  return Boolean(agent.capabilities?.includes(capability) || capability === 'chat')
}

function errorMessage(error: unknown): string {
  return sendErrorMessage(error)
}

function localCommand(session: Session, id: string, action: CommandAction, text: string): Command {
  return {
    id,
    session_id: session.id,
    agent_id: session.agent_id,
    action,
    state: 'received',
    text,
    attachments: [],
    created_at: new Date().toISOString(),
    error: null,
    target_id: null,
  }
}

export const ChatComposer = memo(function ChatComposer({
  session,
  agent,
  tasks = [],
  usage,
  onHeightChange,
  onPreviewImage,
  onInterceptSend,
}: {
  session: Session
  agent?: Agent
  tasks?: Task[]
  usage?: { last_input_tokens: number; context_window: number; context_available?: boolean; source?: string; speed?: number | null }
  onHeightChange?: (height: number) => void
  onPreviewImage?: (images: string[], index: number) => void
  onInterceptSend?: (text: string, files: File[]) => Promise<boolean>
}) {
  const queryClient = useQueryClient()
  const draftKey = scopeKey(session.agent_id, session.id)
  const draftShelfTarget = useMemo(() => resolveProjectDraftShelf(session, agent), [agent, session])
  const sessionTitleForShelf = useMemo(() => displaySessionTitle(session), [session])
  const { draft, setDraft: updateDraft } = usePersistentDraft(session.agent_id, session.id)
  const commands = useAstrorderStore(useShallow((state) => selectCommands(state, session.agent_id, session.id)))
  const [submitting, setSubmitting] = useState(false)
  const voicePluginEnabled = usePluginSettingsStore((s) => s.isPluginEnabled(VOICE_INPUT_PLUGIN_ID))
  const voice = useVoiceInput(draftKey, (transcript, event) => updateDraft(current => ({
    ...current,
    text: applyVoiceTranscript(current.text, transcript, event),
  })))
  const textareaRef = useRef<HTMLTextAreaElement>(null)
  const submitDirectRef = useRef<((text: string, options?: { preserveDraft?: boolean }) => Promise<void>) | null>(null)
  const canSendDirectRef = useRef(false)
  const remoteVoice = useBLERemoteVoice({
    textareaRef,
    onText: (transcript, event) => updateDraft(current => ({
      ...current,
      text: applyVoiceTranscript(current.text, transcript, event),
    })),
    onAutoSubmit: (text) => {
      if (canSendDirectRef.current && submitDirectRef.current) {
        void submitDirectRef.current(text, { preserveDraft: true })
        return
      }
      updateDraft((current) => ({
        ...current,
        text: current.text.trim() ? `${current.text.replace(/\s+$/, '')}\n${text}` : text,
      }))
      requestAnimationFrame(() => textareaRef.current?.focus())
    },
  })
  const submittingRef = useRef(false)
  const [error, setError] = useState<string | null>(null)
  const [submittedCommandId, setSubmittedCommandId] = useState<string | null>(null)
  const [dismissedFailedCommandId, setDismissedFailedCommandId] = useState<string | null>(null)
  const [recoveryDraft, setRecoveryDraft] = useState<DraftState | null>(null)
  useEffect(() => {
    let mounted = true
    setRecoveryDraft(null)
    setDismissedFailedCommandId(null)
    void draftStorage.load(`sending:${scopeKey(session.agent_id, session.id)}`).then(saved => {
      if (mounted && saved) setRecoveryDraft(saved)
    }).catch(nextError => { if (mounted) setError(errorMessage(nextError)) })
    return () => { mounted = false }
  }, [session.agent_id, session.id])
  const [commandIndex, setCommandIndex] = useState(0)
  const [dismissedMenuText, setDismissedMenuText] = useState<string | null>(null)
  const quoteAttachRef = useRef<(files: File[]) => void>(() => {})
  useEffect(() => {
    const onQuote = (event: Event) => {
      const detail = (event as CustomEvent<{ agentId?: string; sessionId?: string; text?: string; files?: File[] }>).detail
      const hasText = Boolean(detail?.text)
      const incomingFiles = Array.isArray(detail?.files) ? detail.files.filter((f): f is File => f instanceof File) : []
      if (!hasText && incomingFiles.length === 0) return
      if (detail?.agentId && detail.agentId !== session.agent_id) return
      if (detail?.sessionId && detail.sessionId !== session.id) return
      event.preventDefault()
      if (hasText && detail.text) {
        updateDraft((current) => {
          const prefix = current.text.trim() ? `${current.text.replace(/\s+$/, '')}\n` : ''
          return { ...current, text: `${prefix}${detail.text}` }
        })
      }
      if (incomingFiles.length > 0) {
        quoteAttachRef.current(incomingFiles)
      }
      requestAnimationFrame(() => textareaRef.current?.focus())
    }
    window.addEventListener('astrorder:quote-to-composer', onQuote)
    return () => window.removeEventListener('astrorder:quote-to-composer', onQuote)
  }, [session.agent_id, session.id, updateDraft])
  useEffect(() => {
    const onSendDirect = (event: Event) => {
      const detail = (event as CustomEvent<{ agentId?: string; sessionId?: string; text?: string }>).detail
      if (!detail?.text) return
      if (detail.agentId && detail.agentId !== session.agent_id) return
      if (detail.sessionId && detail.sessionId !== session.id) return
      event.preventDefault()
      if (canSendDirectRef.current && submitDirectRef.current) {
        void submitDirectRef.current(detail.text, { preserveDraft: true })
        return
      }
      // Fall back to appending into draft so the user never loses the result if busy/unavailable.
      updateDraft((current) => {
        const prefix = current.text.trim() ? `${current.text.replace(/\s+$/, '')}\n` : ''
        return { ...current, text: `${prefix}${detail.text}` }
      })
      requestAnimationFrame(() => textareaRef.current?.focus())
    }
    window.addEventListener('astrorder:send-to-composer', onSendDirect)
    return () => window.removeEventListener('astrorder:send-to-composer', onSendDirect)
  }, [session.agent_id, session.id, updateDraft])
  useEffect(() => {
    const onFocusComposer = (event: Event) => {
      const targetKey = (event as CustomEvent<string>).detail
      if (!targetKey || targetKey === draftKey) {
        requestAnimationFrame(() => textareaRef.current?.focus())
      }
    }
    window.addEventListener('astrorder:focus-composer', onFocusComposer)
    return () => window.removeEventListener('astrorder:focus-composer', onFocusComposer)
  }, [draftKey])
  const [sessionDragOver, setSessionDragOver] = useState(false)
  const [fileDragOver, setFileDragOver] = useState(false)
  const [outbox] = useState(() => sharedServerOutbox(mobileOutboxStorage))
  const queue = useSyncExternalStore(outbox.subscribe, outbox.snapshot)
  const [outboxReady, setOutboxReady] = useState(false)
  const fileInputRef = useRef<HTMLInputElement>(null)
  const attachmentKeyRef = useRef(0)
  const cardRef = useRef<HTMLDivElement>(null)

  useEffect(() => {
    const el = cardRef.current
    if (!el) return
    let lastHeight = -1
    let pendingRaf = 0
    const commitHeight = (measuredHeight?: number) => {
      const height = Math.ceil(
        measuredHeight && measuredHeight > 0
          ? measuredHeight
          : el.getBoundingClientRect().height || el.offsetHeight || 124,
      )
      if (height > 0 && height !== lastHeight) {
        lastHeight = height
        el.parentElement?.style.setProperty('--composer-height', `${height}px`)
        window.dispatchEvent(new CustomEvent('astrorder:composer-height', { detail: { key: draftKey, height } }))
        onHeightChange?.(height)
      }
    }
    const scheduleHeight = (measuredHeight?: number) => {
      if (pendingRaf) window.cancelAnimationFrame(pendingRaf)
      pendingRaf = window.requestAnimationFrame(() => {
        pendingRaf = 0
        commitHeight(measuredHeight)
      })
    }
    commitHeight()
    if (typeof ResizeObserver !== 'undefined') {
      const observer = new ResizeObserver((entries) => {
        const entry = entries[entries.length - 1]
        const borderSize = Array.isArray(entry?.borderBoxSize) ? entry.borderBoxSize[0]?.blockSize : undefined
        const nextHeight = borderSize || entry?.contentRect?.height
        scheduleHeight(nextHeight)
      })
      observer.observe(el)
      return () => {
        if (pendingRaf) window.cancelAnimationFrame(pendingRaf)
        observer.disconnect()
        el.parentElement?.style.removeProperty('--composer-height')
      }
    }
    return () => {
      if (pendingRaf) window.cancelAnimationFrame(pendingRaf)
      el.parentElement?.style.removeProperty('--composer-height')
    }
  }, [draftKey, onHeightChange])

  const canChat = hasCapability(agent, 'chat')
  const canAttach = hasCapability(agent, 'attachments')
  const supportsImages = agent?.kind !== 'grok'
  const nativeBusy = session.status === 'running' || session.status === 'waiting_approval'
  const busy = submitting || nativeBusy
  const pending = useMemo(
    () => queue.filter(row => row.payload.agent_id === session.agent_id && row.payload.session_id === session.id && !['accepted', 'running', 'completed'].includes(row.state)),
    [queue, session.agent_id, session.id],
  )
  const queuePause = !nativeBusy && pending.some(row => row.state === 'queued') ? queueBlockReason(commands, session.agent_id, session.id) : null
  const canStop = hasCapability(agent, 'stop') && busy
  const sessionRefs = draft.sessionRefs || []
  const hasDraft = isDraftSendable(draft.text, draft.attachments, sessionRefs)
  const hasDraftContent = Boolean(draft.text || draft.attachments.length || sessionRefs.length)
  const textareaSelectionRef = useRef<{ start: number; end: number } | null>(null)
  const isOfficeWorkspace = useIsOfficeExperience(session)
  useEffect(() => {
    if (isOfficeWorkspace) {
      void ensureOfficePersonaSynced()
    }
  }, [isOfficeWorkspace])
  const [pinnedSources, setPinnedSources] = useState<PinnedOfficeSource[]>([])
  const [templateModalOpen, setTemplateModalOpen] = useState(false)
  const [multiReviewModalOpen, setMultiReviewModalOpen] = useState(false)
  useEffect(() => {
    setPinnedSources([])
    setMultiReviewModalOpen(false)
  }, [session.agent_id, session.id])
  useEffect(() => {
    const onOpenMultiReview = (event: Event) => {
      const targetKey = (event as CustomEvent<string>).detail
      if (!targetKey || targetKey === draftKey) {
        setMultiReviewModalOpen(true)
      }
    }
    window.addEventListener('astrorder:open-multi-review', onOpenMultiReview)
    return () => window.removeEventListener('astrorder:open-multi-review', onOpenMultiReview)
  }, [draftKey])
  useEffect(() => {
    const onPinSource = (event: Event) => {
      const detail = (event as CustomEvent<{ path?: string; name?: string; ext?: string }>).detail
      if (!detail?.path) return
      const name = detail.name || detail.path.split(/[/\\]/).pop() || detail.path
      const ext = detail.ext || (name.includes('.') ? name.split('.').pop() || '' : '')
      setPinnedSources((prev) => {
        if (prev.some((item) => item.path === detail.path) || prev.length >= 8) return prev
        return [...prev, { path: detail.path!, name, ext }]
      })
    }
    window.addEventListener('astrorder:pin-office-source', onPinSource)
    return () => window.removeEventListener('astrorder:pin-office-source', onPinSource)
  }, [])
  const commandMenuOpen = (/^\/[^\s]*$/.test(draft.text) || (!isOfficeWorkspace && /^\/(?:review|审查)(?:\s.*)?$/i.test(draft.text))) && dismissedMenuText !== draft.text
  const resourcesReady = !agent || agent.status === 'ready'
  const commandQuery = useAgentCommands(session, resourcesReady)
  const gitBranchesQuery = useGitBranches(session, commandMenuOpen && resourcesReady && !isOfficeWorkspace)
  const agentCommands = useMemo(
    () => (commandMenuOpen
      ? buildCommandMenuItems(commandQuery.data?.items || [], isOfficeWorkspace ? [] : (gitBranchesQuery.data || []), draft.text, { officeMode: isOfficeWorkspace })
      : EMPTY_COMMAND_ITEMS),
    [commandMenuOpen, commandQuery.data?.items, gitBranchesQuery.data, draft.text, isOfficeWorkspace],
  )
  const mentionMatch = draft.text.match(/(?:^|[^A-Za-z0-9._%+-])(@[^\s@]*)$/)
  const mentionMenuOpen = Boolean(mentionMatch) && dismissedMenuText !== draft.text
  const mentionText = mentionMatch?.[1]?.slice(1) || ''
  const mentionQuery = useAgentMentions(session, resourcesReady)
  const fileMentionQuery = useFileMentions(session, mentionText, mentionMenuOpen && resourcesReady)
  const botsMentionQuery = useBots(mentionMenuOpen)
  const botMentions = useMemo<import('../../domain/types').AgentMention[]>(
    () =>
      (botsMentionQuery.data?.items || []).map((bot) => ({
        name: `Bot:${bot.slug}`,
        description: `${bot.name}${bot.description ? ` · ${bot.description}` : ''}`,
        kind: 'bot' as const,
        path: `bot:${bot.slug}`,
        botSlug: bot.slug,
      })),
    [botsMentionQuery.data?.items],
  )
  const agentMentions = useMemo(
    () => (mentionMenuOpen
      ? filterAgentMentions(
          [...botMentions, ...(mentionQuery.data?.items || []), ...(fileMentionQuery.data || [])],
          draft.text,
          { officeMode: isOfficeWorkspace },
        )
      : EMPTY_MENTION_ITEMS),
    [mentionMenuOpen, botMentions, mentionQuery.data?.items, fileMentionQuery.data, draft.text, isOfficeWorkspace],
  )
  // 执行中且输入为空时停止；有草稿时先排队，由用户显式选择是否立即引导。
  const isStopAction = busy && !hasDraft
  const submittedCommand = submittedCommandId ? commands.find((item) => item.id === submittedCommandId) : undefined
  const latestSendCommand = useMemo(() => {
    let latest: Command | undefined
    for (const item of commands) {
      if (item.action !== 'send') continue
      if (!latest || item.created_at > latest.created_at) latest = item
    }
    return latest
  }, [commands])
  const failedSessionCommand = !submittedCommand && latestSendCommand && latestSendCommand.state === 'failed' && latestSendCommand.error && latestSendCommand.id !== dismissedFailedCommandId
    ? latestSendCommand
    : undefined
  const activeFailedCommand = submittedCommand && (submittedCommand.state === 'failed' || submittedCommand.state === 'unknown')
    ? submittedCommand
    : failedSessionCommand
  const submittedCommandError = activeFailedCommand
    ? activeFailedCommand.error || (activeFailedCommand.state === 'failed' ? '原生命令执行失败。' : '原生命令执行结果未确认。')
    : null
  const visibleError = error || submittedCommandError

  useEffect(() => {
    let mounted = true
    void outbox.load().then(() => { if (mounted) setOutboxReady(true) }).catch(nextError => setError(errorMessage(nextError)))
    return () => { mounted = false }
  }, [outbox])

  useEffect(() => {
    if (outboxReady) void outbox.reconcile(commands, [session]).catch(nextError => setError(errorMessage(nextError)))
  }, [commands, outbox, outboxReady, session])

  useEffect(() => {
    if (outboxReady && !nativeBusy && agent?.status === 'ready' && pending.some(row => row.state === 'queued')) {
      void outbox.flush(session.agent_id, session.id).catch(nextError => setError(errorMessage(nextError)))
    }
  }, [agent?.status, nativeBusy, outbox, outboxReady, pending, session.agent_id, session.id])

  const setText = (text: string) => updateDraft(current => ({ ...current, text }))
  const addSessionRef = (ref: SessionRef) => {
    const selfKey = scopeKey(session.agent_id, session.id)
    if (ref.key === selfKey || (ref.agent_id === session.agent_id && ref.id === session.id)) return
    if (sessionRefs.some((item) => item.key === ref.key)) return
    updateDraft({ ...draft, sessionRefs: [...sessionRefs, ref] })
  }
  const removeSessionRef = (key: string) => {
    updateDraft({ ...draft, sessionRefs: sessionRefs.filter((item) => item.key !== key) })
  }
  const syncTextareaSelection = useCallback(() => {
    const el = textareaRef.current
    if (!el) return
    textareaSelectionRef.current = {
      start: el.selectionStart ?? el.value.length,
      end: el.selectionEnd ?? el.value.length,
    }
  }, [])
  const insertSkillAtCaret = useCallback((skill: PickerSkillItem) => {
    const el = textareaRef.current
    const selection = textareaSelectionRef.current || (el ? { start: el.selectionStart ?? el.value.length, end: el.selectionEnd ?? el.value.length } : null)
    let nextCaret = 0
    updateDraft((current) => {
      const result = insertSkillIntoText(current.text, selection, skill.name, agent?.kind)
      nextCaret = result.caret
      return { ...current, text: result.text }
    })
    textareaSelectionRef.current = { start: nextCaret, end: nextCaret }
    setDismissedMenuText(null)
    requestAnimationFrame(() => {
      const input = textareaRef.current
      if (!input) return
      input.focus()
      try {
        input.setSelectionRange(nextCaret, nextCaret)
      } catch {
        // Ignore selection range errors on detached inputs.
      }
    })
  }, [agent?.kind, updateDraft])
  const handleSessionDragOver = (event: DragEvent<HTMLDivElement>) => {
    const types = Array.from(event.dataTransfer?.types || [])
    if (types.includes('application/x-astrorder-session')) {
      event.preventDefault()
      event.dataTransfer.dropEffect = 'copy'
      setSessionDragOver(true)
      return
    }
    if (canAttach && (types.includes('Files') || event.dataTransfer?.items?.length)) {
      event.preventDefault()
      event.dataTransfer.dropEffect = 'copy'
      setFileDragOver(true)
    }
  }
  const handleSessionDrop = (event: DragEvent<HTMLDivElement>) => {
    event.preventDefault()
    setSessionDragOver(false)
    setFileDragOver(false)
    const ref = parseSessionDrag(event)
    if (ref) {
      addSessionRef(ref)
      return
    }
    if (canAttach && event.dataTransfer?.files?.length) {
      addDroppedFiles([...Array.from(event.dataTransfer.files)])
    }
  }

  const selectAgentMention = (item: import('../../domain/types').AgentMention) => {
    setText(draft.text.replace(/@[^\s@]*$/, formatAgentMention(item)))
    setCommandIndex(0)
  }

  const addFiles = (event: ChangeEvent<HTMLInputElement>) => {
    addDroppedFiles([...(event.currentTarget.files || [])])
    event.currentTarget.value = ''
  }

  const addDroppedFiles = (files: File[]) => {
    if (!files.length || !canAttach) return
    if (!supportsImages) {
      const rejected = files.filter((file) => file.type.startsWith('image/'))
      if (rejected.length > 0) {
        setError('当前智能体不支持图片附件')
        files = files.filter((file) => !file.type.startsWith('image/'))
      }
      if (!files.length) return
    }
    const additions: DraftAttachment[] = files.map((file) => {
      attachmentKeyRef.current += 1
      return { key: `draft-attachment-${attachmentKeyRef.current}`, file }
    })
    updateDraft((current) => ({ ...current, attachments: [...current.attachments, ...additions] }))
  }
  quoteAttachRef.current = addDroppedFiles

  const handlePaste = (event: ClipboardEvent<HTMLTextAreaElement>) => {
    const files = clipboardFiles(event)
    if (!files.length || !canAttach) return
    event.preventDefault()
    addDroppedFiles(files)
  }

  const removeAttachment = (key: string) => {
    updateDraft({ ...draft, attachments: draft.attachments.filter((item) => item.key !== key) })
  }
  const previewDraftImage = (key: string) => {
    const images = draft.attachments.filter((item) => item.file.type.startsWith('image/'))
    const index = Math.max(0, images.findIndex((item) => item.key === key))
    void Promise.all(images.map((item) => fileToDataUrl(item.file))).then((urls) => {
      if (!urls.length) return
      if (onPreviewImage) {
        onPreviewImage(urls, index)
        return
      }
      const desktop = (window as unknown as { astrorderDesktop?: { openPreview?: (payload: { images: string[]; index: number }) => Promise<void> } }).astrorderDesktop
      if (desktop?.openPreview) return desktop.openPreview({ images: urls, index })
    }).catch(nextError => setError(errorMessage(nextError)))
  }

  const submitDirectMessage = async (customText: string, options?: { preserveDraft?: boolean }) => {
    if (submitting || submittingRef.current || !canChat) return
    if (recoveryDraft) { setError('请先核对并恢复上一条消息，再发送新消息。'); return }
    let finalDirectText = customText
    if (extensionRegistry.getActiveMessageInterceptors().length > 0) {
      const intercepted = await extensionRegistry.runMessageInterceptors({
        session,
        text: customText,
        attachments: [],
        metadata: { direct: true },
      })
      if (intercepted.cancelled) {
        setError(intercepted.reason || '发送已被扩展插件拦截')
        return
      }
      finalDirectText = intercepted.text
    }
    const originalDraft: DraftState = { text: finalDirectText, attachments: [], sessionRefs: [] }
    const commandId = newCommandId()
    const command = localCommand(session, commandId, 'send', finalDirectText)
    const store = useAstrorderStore.getState()

    const optimisticMessage: Message = {
      id: `optimistic-${commandId}`,
      session_id: session.id,
      agent_id: session.agent_id,
      role: 'user',
      kind: 'message',
      text: finalDirectText,
      attachments: [],
      created_at: new Date().toISOString(),
      command_id: commandId,
      tool: null,
    }
    store.commitOptimisticSend({
      command,
      optimisticMessage,
      clearDraft: !options?.preserveDraft,
      markRunning: false,
    })

    submittingRef.current = true
    setSubmitting(true)
    setError(null)
    setSubmittedCommandId(commandId)
    let dispatched = false
    try {
      await draftStorage.save(`sending:${scopeKey(session.agent_id, session.id)}`, originalDraft)
      const result = await submitBrowserCommand({
        commandId,
        session,
        text: finalDirectText,
        files: [],
        action: 'send',
        targetId: null,
        uploadAttachment: api.uploadAttachment,
        createCommand: payload => { dispatched = true; return api.createCommand(payload) },
      })
      store.updateOutboxAttachments(session.agent_id, session.id, commandId, result.attachments)
      store.mergeCommands([result.command])
      if (!['failed', 'unknown', 'received'].includes(result.command.state)) await draftStorage.remove(`sending:${scopeKey(session.agent_id, session.id)}`)
      notifySessionSubmitted(session)
      await queryClient.invalidateQueries({ queryKey: ['astrorder', 'commands', session.agent_id, session.id] })
      if (['completed', 'failed', 'cancelled'].includes(result.command.state)) {
        await queryClient.invalidateQueries({ queryKey: ['astrorder', 'messages', session.agent_id, session.id] })
      }
    } catch (nextError) {
      const status = nextError instanceof ApiError && nextError.status >= 400 && nextError.status < 500 ? 'failed' : 'unknown'
      store.markOutboxError(session.agent_id, session.id, commandId, errorMessage(nextError), status)
      let detail = errorMessage(nextError)
      if (!dispatched || isUnsentError(nextError)) {
        try {
          detail += ' ' + await restoreUnsentDraft(session.agent_id, session.id, originalDraft)
          await draftStorage.remove(`sending:${scopeKey(session.agent_id, session.id)}`)
          removeUnsentMessage(session.agent_id, session.id, commandId)
        } catch (saveError) { detail += ` ${errorMessage(saveError)}` }
      } else setRecoveryDraft(originalDraft)
      setError(detail)
    } finally {
      submittingRef.current = false
      setSubmitting(false)
    }
  }
  useEffect(() => {
    submitDirectRef.current = submitDirectMessage
    canSendDirectRef.current = Boolean(canChat && !submitting && !recoveryDraft)
  })

  const dispatchMultiReviewPrompt = async (promptText: string) => {
    const trimmed = promptText.trim()
    if (!trimmed) return
    if (!canChat) {
      setError('当前 Agent 不支持聊天发送。')
      return
    }
    if (recoveryDraft) {
      setError('请先核对并恢复上一条消息，再发送新消息。')
      return
    }
    if (nativeBusy) {
      if (submitting || submittingRef.current) return
      let outgoing = trimmed
      if (extensionRegistry.getActiveMessageInterceptors().length > 0) {
        const intercepted = await extensionRegistry.runMessageInterceptors({
          session,
          text: outgoing,
          attachments: [],
          metadata: { direct: true, multiReview: true },
        })
        if (intercepted.cancelled) {
          setError(intercepted.reason || '发送已被扩展插件拦截')
          return
        }
        outgoing = intercepted.text
      }
      submittingRef.current = true
      setSubmitting(true)
      setError(null)
      try {
        if (!outboxReady) await outbox.load()
        await outbox.enqueue({
          id: newCommandId(),
          agent_id: session.agent_id,
          session_id: session.id,
          action: 'send',
          text: outgoing,
          attachment_ids: [],
          target_id: null,
        }, [], [])
        notifySessionSubmitted(session)
      } catch (nextError) {
        setError(errorMessage(nextError))
      } finally {
        submittingRef.current = false
        setSubmitting(false)
      }
      return
    }
    await submitDirectMessage(trimmed, { preserveDraft: true })
  }

  const insertMultiReviewPrompt = (promptText: string) => {
    const trimmed = promptText.trim()
    if (!trimmed) return
    updateDraft((current) => ({
      ...current,
      text: current.text.trim() ? `${current.text.replace(/\s+$/, '')}\n\n${trimmed}` : trimmed,
    }))
    setDismissedMenuText(null)
    requestAnimationFrame(() => textareaRef.current?.focus())
  }

  const selectAgentCommand = (item: CommandMenuItem | import('../../domain/types').AgentCommand) => {
    if ('kind' in item) {
      if (item.kind === 'header') return
      if (item.kind === 'multi_review') {
        setText('')
        setDismissedMenuText(null)
        setCommandIndex(0)
        setMultiReviewModalOpen(true)
        return
      }
      if (item.kind === 'office_prompt') {
        setText(item.template)
        setDismissedMenuText(item.template)
        setCommandIndex(0)
        requestAnimationFrame(() => textareaRef.current?.focus())
        return
      }
      if (item.kind === 'review_uncommitted') {
        useSidecarStore.getState().openGitDiff(session.id, session.agent_id, session.workspace || undefined, session.connection_id || undefined)
        updateDraft(EMPTY_DRAFT)
        setDismissedMenuText(null)
        void submitDirectMessage(UNCOMMITTED_REVIEW_MESSAGE)
        return
      }
      if (item.kind === 'review_branch') {
        useSidecarStore.getState().openGitDiff(session.id, session.agent_id, session.workspace || undefined, session.connection_id || undefined, item.branch)
        updateDraft(EMPTY_DRAFT)
        setDismissedMenuText(null)
        void submitDirectMessage(`请对照 ${item.branch} 审查我的更改`)
        return
      }
      if (item.kind === 'command') {
        if (item.command.name === 'review') {
          setText('/review ')
          setDismissedMenuText(null)
          setCommandIndex(0)
          return
        }
        const text = `/${item.command.name}${item.command.input_hint ? ' ' : ''}`
        setText(text)
        setDismissedMenuText(text)
        setCommandIndex(0)
        return
      }
    }
    const text = `/${item.name}${item.input_hint ? ' ' : ''}`
    setText(text)
    setDismissedMenuText(text)
    setCommandIndex(0)
  }

  const submit = async (action: CommandAction, targetId: string | null = null) => {
    if (action === 'send' && recoveryDraft) { setError('请先核对并恢复上一条消息，再发送新消息。'); return }
    const originalDraft = { ...draft, attachments: [...draft.attachments], sessionRefs: [...(draft.sessionRefs || [])] }
    const files = draft.attachments.filter(item => !item.attachment).map((item) => item.file)
    const uploadedAttachments = draft.attachments.flatMap(item => item.attachment ? [item.attachment] : [])
    let outgoing = composeOutgoingText(draft.text, sessionRefs, `${session.agent_id}::${session.id}`)
    if (action === 'send') {
      if (draft.attachments.length === 0 && sessionRefs.length === 0 && isMultiReviewSlashTrigger(draft.text)) {
        setText('')
        setDismissedMenuText(null)
        setCommandIndex(0)
        setMultiReviewModalOpen(true)
        return
      }
      if (!isDraftSendable(draft.text, draft.attachments, sessionRefs)) return
      if (!canChat) {
        setError('当前 Agent 不支持聊天发送。')
        return
      }
    }
    if (submitting || submittingRef.current) return

    if (action === 'send' && isOfficeWorkspace) {
      const personaBlock = buildPersonaPromptBlock(readCachedOfficePersona())
      if (pinnedSources.length > 0) {
        submittingRef.current = true
        setSubmitting(true)
        setError(null)
        try {
          const extracted = await api.extractOfficeSources({
            paths: pinnedSources.map((s) => s.path),
            session_id: session.id,
            connection_id: session.connection_id || undefined,
          })
          if (extracted.assembled_context?.trim()) {
            outgoing = `${extracted.assembled_context.trim()}\n\n请基于以上资料作答，引用具体数据或结论时请标注 [资料 1]、[资料 2] 等出处。\n\n${outgoing}`
          } else {
            const refs = pinnedSources.map((s, idx) => `- [资料 ${idx + 1}] ${s.name} (${s.path})`).join('\n')
            outgoing = `参考工作空间资料：\n${refs}\n\n${outgoing}`
          }
        } catch {
          const refs = pinnedSources.map((s, idx) => `- [资料 ${idx + 1}] ${s.name} (${s.path})`).join('\n')
          outgoing = `参考工作空间资料：\n${refs}\n\n${outgoing}`
        } finally {
          submittingRef.current = false
          setSubmitting(false)
        }
      }
      if (personaBlock && !outgoing.includes('【个人办公偏好参考')) {
        outgoing = `${outgoing}\n\n${personaBlock}`
      }
    }

    if (action === 'send' && onInterceptSend && files.length === 0 && uploadedAttachments.length === 0 && sessionRefs.length === 0) {
      submittingRef.current = true
      setSubmitting(true)
      setError(null)
      try {
        if (await onInterceptSend(draft.text, files)) {
          updateDraft(EMPTY_DRAFT)
          return
        }
      } catch (nextError) {
        setError(errorMessage(nextError))
        return
      } finally {
        submittingRef.current = false
        setSubmitting(false)
      }
    }

    if (action === 'send' && extensionRegistry.getActiveMessageInterceptors().length > 0) {
      const intercepted = await extensionRegistry.runMessageInterceptors({
        session,
        text: outgoing,
        attachments: files,
        metadata: { isOfficeWorkspace },
      })
      if (intercepted.cancelled) {
        setError(intercepted.reason || '发送已被扩展插件拦截')
        return
      }
      outgoing = intercepted.text
    }

    if (action === 'send' && nativeBusy) {
      submittingRef.current = true
      setSubmitting(true)
      setError(null)
      try {
        if (!outboxReady) await outbox.load()
        await outbox.enqueue({
          id: newCommandId(),
          agent_id: session.agent_id,
          session_id: session.id,
          action: 'send',
          text: outgoing,
          attachment_ids: [],
          target_id: null,
        }, files, uploadedAttachments)
        updateDraft(EMPTY_DRAFT)
        notifySessionSubmitted(session)
      } catch (nextError) {
        setError(errorMessage(nextError))
      } finally {
        submittingRef.current = false
        setSubmitting(false)
      }
      return
    }

    const commandId = newCommandId()
    const command = localCommand(session, commandId, action, action === 'send' ? outgoing : '')
    const store = useAstrorderStore.getState()

    // 乐观更新：单次原子提交 outbox + 用户消息 + 清空草稿 + running 状态，消除按回车时的多次连锁重渲染
    const optimisticMessage: Message | null = action === 'send' && command.text
      ? {
          id: `optimistic-${commandId}`,
          session_id: session.id,
          agent_id: session.agent_id,
          role: 'user',
          kind: 'message',
          text: command.text,
          attachments: [],
          created_at: new Date().toISOString(),
          command_id: commandId,
          tool: null,
        }
      : null
    store.commitOptimisticSend({
      command,
      optimisticMessage,
      clearDraft: action === 'send',
      markRunning: action === 'send',
    })

    submittingRef.current = true
    setSubmitting(true)
    setError(null)
    setSubmittedCommandId(commandId)
    let dispatched = false
    try {
      if (action === 'send') await draftStorage.save(`sending:${scopeKey(session.agent_id, session.id)}`, originalDraft)
      const result = await submitBrowserCommand({
        commandId,
        session,
        text: command.text,
        files: action === 'send' ? files : [],
        uploadedAttachments: action === 'send' ? uploadedAttachments : [],
        action,
        targetId,
        uploadAttachment: api.uploadAttachment,
        createCommand: payload => { dispatched = true; return api.createCommand(payload) },
      })
      store.updateOutboxAttachments(session.agent_id, session.id, commandId, result.attachments)
      store.mergeCommands([result.command])
      if (action === 'send') {
        if (!['failed', 'unknown', 'received'].includes(result.command.state)) await draftStorage.remove(`sending:${scopeKey(session.agent_id, session.id)}`)
        if (result.command.state !== 'failed' && result.command.state !== 'unknown') {
          notifySessionSubmitted(session)
        }
      }
      await queryClient.invalidateQueries({ queryKey: ['astrorder', 'commands', session.agent_id, session.id] })
      if (action !== 'send' || ['completed', 'failed', 'cancelled'].includes(result.command.state)) {
        await queryClient.invalidateQueries({ queryKey: ['astrorder', 'messages', session.agent_id, session.id] })
      }
    } catch (nextError) {
      // 发送失败则撤回 running 乐观状态
      store.updateSession(session.agent_id, session.id, { status: session.status || 'idle' })
      const status = nextError instanceof ApiError && nextError.status >= 400 && nextError.status < 500 ? 'failed' : 'unknown'
      store.markOutboxError(session.agent_id, session.id, commandId, errorMessage(nextError), status)
      let detail = errorMessage(nextError)
      if (action === 'send' && (!dispatched || isUnsentError(nextError))) {
        try {
          detail += ' ' + await restoreUnsentDraft(session.agent_id, session.id, originalDraft)
          await draftStorage.remove(`sending:${scopeKey(session.agent_id, session.id)}`)
          removeUnsentMessage(session.agent_id, session.id, commandId)
        } catch (saveError) { detail += ` ${errorMessage(saveError)}` }
      }
      if (action === 'send' && dispatched && !isUnsentError(nextError)) setRecoveryDraft(originalDraft)
      setError(detail)
    } finally {
      submittingRef.current = false
      setSubmitting(false)
    }
  }

  const steerQueued = async (commandId: string) => {
    if (submitting || submittingRef.current) return
    submittingRef.current = true
    setSubmitting(true)
    setError(null)
    try {
      const entry = outbox.snapshot().find(row => row.payload.id === commandId && row.payload.agent_id === session.agent_id && row.payload.session_id === session.id)
      if (!entry) return
      if (entry.state === 'unknown') {
        const result = await api.getCommands(session.id, session.agent_id)
        useAstrorderStore.getState().mergeCommands(result.items)
        await outbox.reconcile(result.items, [session])
      } else {
        const nextId = entry.state === 'failed' ? await outbox.retry(session.agent_id, session.id, commandId) : commandId
        if (!nextId) return
        await outbox.flush(session.agent_id, session.id, nextId)
      }
      const failed = outbox.snapshot().find(row => row.payload.agent_id === session.agent_id && row.payload.session_id === session.id && (row.state === 'failed' || row.state === 'unknown'))
      if (failed?.error) setError(failed.error)
      await queryClient.invalidateQueries({ queryKey: ['astrorder', 'commands', session.agent_id, session.id] })
      await queryClient.invalidateQueries({ queryKey: ['astrorder', 'messages', session.agent_id, session.id] })
    } catch (nextError) {
      setError(errorMessage(nextError))
    } finally {
      submittingRef.current = false
      setSubmitting(false)
    }
  }

  const deleteQueued = async (commandId: string) => {
    try {
      await outbox.remove(session.agent_id, session.id, commandId)
      useAstrorderStore.getState().removeOutbox(session.agent_id, session.id, commandId)
    } catch (err) {
      setError(errorMessage(err))
    }
  }

  const editQueued = async (entry: OutboxEntry) => {
    try {
      await outbox.remove(session.agent_id, session.id, entry.payload.id)
      useAstrorderStore.getState().removeOutbox(session.agent_id, session.id, entry.payload.id)
      const nextText = entry.payload.text
        ? (draft.text ? `${entry.payload.text}
${draft.text}` : entry.payload.text)
        : draft.text
      const restoredAttachments: DraftAttachment[] = [
        ...entry.attachments.map(attachment => ({ key: crypto.randomUUID(), file: new File([], attachment.name, { type: attachment.media_type }), attachment })),
        ...(entry.files || []).map((file) => {
          attachmentKeyRef.current += 1
          return { key: `draft-attachment-${attachmentKeyRef.current}`, file }
        }),
      ]
      updateDraft({
        text: nextText,
        attachments: [...restoredAttachments, ...draft.attachments],
      })
      setTimeout(() => {
        textareaRef.current?.focus()
      }, 50)
    } catch (err) {
      setError(errorMessage(err))
    }
  }

  const handleKeyDown = (event: KeyboardEvent<HTMLTextAreaElement>) => {
    const choices = mentionMenuOpen ? agentMentions : agentCommands
    if (choices.length && ['ArrowDown', 'ArrowUp'].includes(event.key)) {
      event.preventDefault()
      const dir = event.key === 'ArrowDown' ? 1 : -1
      setCommandIndex(index => {
        let next = (index + dir + choices.length) % choices.length
        if ('kind' in choices[next] && (choices[next] as any).kind === 'header') {
          next = (next + dir + choices.length) % choices.length
        }
        return next
      })
      return
    }
    if (choices.length && (event.key === 'Tab' || (event.key === 'Enter' && !event.shiftKey))) {
      event.preventDefault()
      if (mentionMenuOpen) selectAgentMention(agentMentions[Math.min(commandIndex, agentMentions.length - 1)])
      else selectAgentCommand(agentCommands[Math.min(commandIndex, agentCommands.length - 1)])
      return
    }
    if (event.key === 'Escape' && commandMenuOpen) {
      event.preventDefault()
      setDismissedMenuText(draft.text)
      return
    }
    if (event.key === 'Escape' && mentionMenuOpen) {
      event.preventDefault()
      setDismissedMenuText(draft.text)
      return
    }
    if (event.key === 'Enter' && !event.shiftKey && !event.nativeEvent.isComposing) {
      event.preventDefault()
      if (!submitting && hasDraft) void submit('send')
    }
  }


  const getCurrentDraft = useCallback(
    () => useAstrorderStore.getState().drafts[draftKey] || EMPTY_DRAFT,
    [draftKey],
  )
  const handleDraftShelfReplace = useCallback((expected: DraftState, replacement: DraftState) => {
    const current = useAstrorderStore.getState().drafts[draftKey]
    if (current ? current !== expected : Boolean(expected.text || expected.attachments.length || expected.sessionRefs?.length)) return false
    useAstrorderStore.getState().setDraft(session.agent_id, session.id, replacement)
    textareaRef.current?.focus()
    return true
  }, [draftKey, session.agent_id, session.id])

  const statusBarSkillPicker = useMemo(
    () => (
      <ComposerSkillPicker
        session={session}
        agent={agent}
        nativeMentions={mentionQuery.data?.items || EMPTY_MENTION_ITEMS}
        variant="status-bar"
        disabled={!canChat || submitting}
        onInsertSkill={insertSkillAtCaret}
      />
    ),
    [session, agent, mentionQuery.data?.items, canChat, submitting, insertSkillAtCaret],
  )
  const officeSkillPicker = useMemo(
    () => (
      <ComposerSkillPicker
        session={session}
        agent={agent}
        nativeMentions={mentionQuery.data?.items || EMPTY_MENTION_ITEMS}
        variant="office-chip"
        disabled={!canChat || submitting}
        onInsertSkill={insertSkillAtCaret}
      />
    ),
    [session, agent, mentionQuery.data?.items, canChat, submitting, insertSkillAtCaret],
  )

  return (
    <>
      <Paper
        ref={cardRef}
        className={`composer-card${sessionDragOver ? ' is-session-drag-over' : ''}${fileDragOver ? ' is-file-drag-over' : ''}`}
        withBorder
        radius="lg"
        onDragOver={handleSessionDragOver}
        onDragLeave={(e) => {
          if (!e.currentTarget.contains(e.relatedTarget as Node)) {
            setSessionDragOver(false)
            setFileDragOver(false)
          }
        }}
        onDrop={handleSessionDrop}
      >
        {!isOfficeWorkspace && <MemoGoalManager key={`${session.agent_id}::${session.id}`} session={session} agent={agent} tasks={tasks} />}
        {!isOfficeWorkspace && <MemoGitStatusBar session={session} extraControls={statusBarSkillPicker} />}
        {isOfficeWorkspace && (
          <OfficeSourcesBar
            session={session}
            pinnedSources={pinnedSources}
            onChangeSources={setPinnedSources}
            skillPicker={officeSkillPicker}
            onSendPromptToChat={(promptText) => {
              if (canChat && !submitting && !recoveryDraft && !nativeBusy) {
                void submitDirectMessage(promptText, { preserveDraft: true })
              } else {
                updateDraft((current) => ({
                  ...current,
                  text: current.text.trim() ? `${current.text.replace(/\s+$/, '')}\n${promptText}` : promptText,
                }))
                requestAnimationFrame(() => textareaRef.current?.focus())
              }
            }}
            onOpenTemplateModal={() => setTemplateModalOpen(true)}
          />
        )}
        <Stack gap="xs">
        {remoteVoice.status !== 'idle' && (
          <Group
            role="status"
            gap="xs"
            px={10}
            py={4}
            justify="space-between"
            style={{
              borderRadius: 999,
              background: remoteVoice.status === 'recording' ? 'rgba(239, 68, 68, 0.12)' : 'rgba(99, 102, 241, 0.12)',
              border: remoteVoice.status === 'recording' ? '1px solid rgba(239, 68, 68, 0.35)' : '1px solid rgba(99, 102, 241, 0.35)',
            }}
          >
            <Group gap={6} wrap="nowrap">
              <span
                aria-hidden="true"
                style={{
                  width: 8,
                  height: 8,
                  borderRadius: '50%',
                  background: remoteVoice.status === 'recording' ? '#ef4444' : '#6366f1',
                  display: 'inline-block',
                }}
              />
              <Text size="xs" fw={500}>
                {remoteVoice.status === 'recording'
                  ? `${remoteVoice.device} 正在聆听…`
                  : `${remoteVoice.device} 正在识别语音…`}
              </Text>
            </Group>
            {remoteVoice.status === 'recording' && (
              <Button size="compact-xs" variant="subtle" color="red" onClick={remoteVoice.stop}>
                停止
              </Button>
            )}
          </Group>
        )}
        {remoteVoice.error && <Text size="xs" c="red" role="alert">{remoteVoice.error}</Text>}
        {queuePause && <Text size="xs" c="dimmed" role="status">{queuePause}</Text>}
        {recoveryDraft && <InlineNotice title="有一条发送结果待核对的消息" actions={<Button variant="subtle" size="compact-xs" onClick={() => void restoreUnsentDraft(session.agent_id, session.id, recoveryDraft).then(async detail => {
          await draftStorage.remove(`sending:${scopeKey(session.agent_id, session.id)}`)
          setRecoveryDraft(null)
          setError(`${detail} 再次发送前请确认原消息未被接收。`)
        }).catch(nextError => setError(errorMessage(nextError)))}>恢复内容</Button>}>文字与附件已保留。请先核对会话记录，避免重复发送。</InlineNotice>}
        {pending.map(entry => (
          <Paper key={entry.payload.id} withBorder radius="md" p="xs" aria-label="排队消息">
            <Group justify="space-between" gap="xs" wrap="nowrap">
              <Group gap="xs" wrap="nowrap" style={{ minWidth: 0, flex: 1 }}>
                <Text size="sm" lineClamp={1} style={{ wordBreak: 'break-all' }}>
                  {entry.payload.text || '附件消息'}
                </Text>
                {((entry.files && entry.files.length > 0) || (entry.attachments && entry.attachments.length > 0)) && (
                  <Badge size="xs" variant="light" color="gray" style={{ flexShrink: 0 }}>
                    {(entry.files?.length || 0) + (entry.attachments?.length || 0)} 个附件
                  </Badge>
                )}
              </Group>
              <Group gap={6} wrap="nowrap" style={{ flexShrink: 0 }}>
                {entry.state === 'queued' && (
                  <>
                    <Button size="compact-xs" variant="light" color="indigo" disabled={session.status === 'waiting_approval' && (agent?.kind === 'antigravity' || agent?.kind === 'antigravity-ssh')} onClick={() => void steerQueued(entry.payload.id)}>
                      {nativeBusy ? '立即引导' : '发送'}
                    </Button>
                    <Button size="compact-xs" variant="subtle" color="blue" onClick={() => void editQueued(entry)}>
                      编辑
                    </Button>
                    <Button size="compact-xs" variant="subtle" color="red" onClick={() => void deleteQueued(entry.payload.id)}>
                      删除
                    </Button>
                  </>
                )}
                {entry.state !== 'queued' && (
                  <>
                    <Text size="xs" c={entry.state === 'failed' || entry.state === 'unknown' ? 'red' : 'dimmed'}>
                      {entry.state === 'submitting' ? '发送中…' : entry.state === 'failed' ? '发送失败' : entry.state === 'unknown' ? '结果待核对' : '已提交'}
                    </Text>
                    {(entry.state === 'failed' || entry.state === 'unknown') && (
                      <Button size="compact-xs" variant="light" color="yellow" onClick={() => void steerQueued(entry.payload.id)}>
                        {entry.state === 'unknown' ? '核对结果' : '重试'}
                      </Button>
                    )}
                    {entry.state === 'failed' && <Button size="compact-xs" variant="subtle" color="blue" onClick={() => void editQueued(entry)}>
                      编辑
                    </Button>}
                    {(entry.state === 'failed' || entry.state === 'unknown') && <Button size="compact-xs" variant="subtle" color="red" title={entry.state === 'unknown' ? '移除记录不会撤回已发送的消息' : undefined} onClick={() => void deleteQueued(entry.payload.id)}>
                      删除
                    </Button>}
                  </>
                )}
              </Group>
            </Group>
          </Paper>
        ))}
        {visibleError && (() => {
          const parsed = interpretGatewayError(visibleError)
          return (
            <InlineNotice
              alert
              title={parsed?.isKnownGatewayIssue ? parsed.title : '请求未完成'}
              onClose={() => {
                setError(null)
                setSubmittedCommandId(null)
                if (activeFailedCommand?.id) setDismissedFailedCommandId(activeFailedCommand.id)
              }}
            >
              <div>{parsed?.description || visibleError}</div>
              {parsed?.isKnownGatewayIssue && visibleError !== parsed.description && (
                <Text size="xs" c="dimmed" mt={4} style={{ whiteSpace: 'pre-wrap', wordBreak: 'break-word' }}>
                  {visibleError}
                </Text>
              )}
              {parsed?.type === 'quota' && (
                <Group gap="xs" mt={6} wrap="wrap">
                  <Text size="xs" c="dimmed">
                    {parsed.suggestions?.join('；') || '可在下方切换其他可用模型或精简对话后重试'}
                  </Text>
                  <Button
                    size="compact-xs"
                    variant="default"
                    onClick={() => {
                      window.dispatchEvent(new CustomEvent('astrorder:open-settings', { detail: { tab: 'models' } }))
                    }}
                  >
                    检查 AI 供应商
                  </Button>
                </Group>
              )}
            </InlineNotice>
          )
        })()}
        {draft.attachments.length > 0 && (
          <div className="draft-attachments" aria-label="待发送附件">
            {draft.attachments.map((item) => (
              <span
                className="draft-attachment"
                key={item.key}
                tabIndex={0}
                onKeyDown={(e) => {
                  if (e.key === 'Delete' || e.key === 'Backspace') {
                    e.preventDefault()
                    removeAttachment(item.key)
                  }
                }}
                title={`${item.file.name} (可按 Delete/Backspace 移除)`}
              >
                {item.file.type.startsWith('image/') ? (
                  <DraftImageThumb file={item.file} onClick={() => previewDraftImage(item.key)} />
                ) : (
                  <IconPaperclip size={14} aria-hidden="true" />
                )}
                <span className="draft-name">{item.file.name}</span>
                <button type="button" className="draft-remove" onClick={() => removeAttachment(item.key)} aria-label={`移除 ${item.file.name}`}>
                  <IconX size={13} />
                </button>
              </span>
            ))}
          </div>
        )}
        {!canChat && <Text size="xs" c="dimmed">此 Agent 未报告 chat 能力，发送控件已禁用。</Text>}
        {sessionRefs.length > 0 && (
          <div className="composer-session-refs" aria-label="引用的会话">
            {sessionRefs.map((ref) => (
              <span className="composer-session-ref" key={ref.key}>
                <span className="composer-session-ref-title">{ref.title || '未命名会话'}</span>
                <button type="button" className="draft-remove" onClick={() => removeSessionRef(ref.key)} aria-label={`移除引用 ${ref.title || '未命名会话'}`}>
                  <IconX size={13} />
                </button>
              </span>
            ))}
          </div>
        )}
        <div style={{ position: 'relative' }}>
          <MemoAgentCommandMenu agent={agent} items={agentCommands} activeIndex={commandIndex} onSelect={selectAgentCommand} />
          <MemoAgentMentionMenu agent={agent} items={agentMentions} activeIndex={commandIndex} onSelect={selectAgentMention} />
          <Textarea
            ref={textareaRef}
            className="composer-input"
            aria-label="消息内容"
            placeholder={
              isOfficeWorkspace
                ? '输入你的办公任务，输入 / 调出办公指令，或使用上方资料包与场景模板'
                : supportsImages
                  ? '随心输入，可粘贴图片'
                  : '随心输入'
            }
            variant="unstyled"
            autosize
            minRows={1}
            maxRows={8}
            value={draft.text}
            onChange={(event) => {
              if (commandIndex !== 0) setCommandIndex(0)
              if (dismissedMenuText !== null) setDismissedMenuText(null)
              setText(event.currentTarget.value)
              textareaSelectionRef.current = {
                start: event.currentTarget.selectionStart ?? event.currentTarget.value.length,
                end: event.currentTarget.selectionEnd ?? event.currentTarget.value.length,
              }
            }}
            onSelect={syncTextareaSelection}
            onClick={syncTextareaSelection}
            onKeyUp={syncTextareaSelection}
            onBlur={syncTextareaSelection}
            onPaste={handlePaste}
            onKeyDown={handleKeyDown}
            disabled={!canChat || submitting}
          />
        </div>
        <Group className="composer-row" align="center" gap="xs" wrap="nowrap">
          <Button
            className="attachment-button"
            component="label"
            variant="subtle"
            color="gray"
            disabled={!canAttach || !canChat || submitting}
            aria-label={canAttach ? '添加附件' : '附件能力未提供'}
          >
            <IconPlus size={20} />
            <input ref={fileInputRef} hidden type="file" multiple accept={supportsImages ? undefined : 'text/*,.txt,.md,.docx,.doc,.xlsx,.xls,.pptx,.ppt,.pdf,.wps,.csv,.json,.py,.go,.ts,.tsx,.js,.jsx,.html,.css,.yaml,.yml,.toml,.xml,.log,.sh,.bat,.ps1'} onChange={addFiles} />
          </Button>
          <div style={{ position: 'relative', flexShrink: 0 }}>
            <MemoDraftShelfControl
              key={draftShelfTarget.scope}
              scope={draftShelfTarget.scope}
              draftStorageKey={draftKey}
              legacyScope={draftShelfTarget.isProjectScoped ? draftKey : undefined}
              projectLabel={draftShelfTarget.isProjectScoped ? draftShelfTarget.label : undefined}
              sourceSessionTitle={draftShelfTarget.isProjectScoped ? sessionTitleForShelf : undefined}
              hasDraftContent={hasDraftContent}
              getDraft={getCurrentDraft}
              disabled={submitting || voice.status !== 'idle'}
              onError={setError}
              onReplace={handleDraftShelfReplace}
            />
          </div>
          <MemoApprovalModeControl session={session} agentKind={agent?.kind} iconOnly />
          <Tooltip
            label={isOfficeWorkspace ? '多模型并行会审 (/multi-review)' : '多代理并行白盒审查 (/multi-review)'}
            position="top"
            withArrow
          >
            <Button
              className="attachment-button"
              variant="subtle"
              color="gray"
              disabled={!canChat || submitting}
              aria-label={isOfficeWorkspace ? '多模型会审' : '并行审查'}
              onClick={() => setMultiReviewModalOpen(true)}
            >
              <MultiReviewIcon size={20} />
            </Button>
          </Tooltip>
          <span className="composer-toolbar-spacer" />
          {!isOfficeWorkspace && usage && (
            <>
              <Badge
                variant="light"
                color="gray"
                size="sm"
                leftSection={<BrainIcon size={14} />}
                title={usage.source === 'native_last_request' ? '原生记录的上次请求输入用量' : '当前上下文用量'}
              >
                {usage.context_available === false ? '上下文未取得' : usage.context_window && usage.context_window > 0
                  ? `${(usage.last_input_tokens / 1000).toFixed(1)}k / ${(usage.context_window / 1000).toFixed(0)}k`
                  : `${(usage.last_input_tokens / 1000).toFixed(1)}k`}
              </Badge>
              {usage.speed && usage.speed > 0 && (
                <Badge
                  variant="light"
                  color="gray"
                  size="sm"
                  leftSection={<LightningIcon size={14} />}
                  title="最近一轮生成速度（含思考 Token）"
                >
                  {`${Number(usage.speed.toFixed(1))} tok/s`}
                </Badge>
              )}
            </>
          )}
          <MemoSessionModelControl key={`model:${draftKey}`} session={session} />
          {voicePluginEnabled && (
            <Button
              className="attachment-button"
              variant="subtle"
              color="gray"
              disabled={voice.status === 'transcribing' || (voice.status === 'idle' && (!canChat || submitting))}
              aria-label={voice.status === 'recording' || voice.status === 'requesting' ? '停止录音' : voice.status === 'transcribing' ? '正在转写' : '语音输入'}
              loading={voice.status === 'transcribing'}
              onClick={voice.toggle}
            >
              {voice.status === 'recording' || voice.status === 'requesting' ? <IconPlayerStop size={19} color="var(--mantine-color-red-6)" /> : <MicrophoneIcon size={20} />}
            </Button>
          )}

          <div className="composer-submit-wrap">
              <Button
                className="send-button"
                color={isStopAction ? 'red' : 'violet'}
                data-action={isStopAction ? 'stop' : 'send'}
                radius="xl"
                disabled={submitting || (isStopAction ? !canStop : !canChat || !hasDraft)}
                onClick={() => void submit(isStopAction ? 'stop' : 'send', isStopAction ? session.id : null)}
                aria-label={isStopAction ? '停止' : nativeBusy ? '加入队列' : '发送'}
                aria-busy={submitting}
              >
                <span>{isStopAction ? '停止' : nativeBusy ? '排队' : '发送'}</span>
                {isStopAction && <IconPlayerStop size={18} />}
              </Button>
          </div>
        </Group>

        </Stack>
      </Paper>
      {voice.error && <div role="alert">{voice.error}</div>}
      {voice.status === 'transcribing' && <div role="status">正在转写…</div>}
      {multiReviewModalOpen && (
        <Suspense fallback={null}>
          <MultiAgentReviewModal
            opened={multiReviewModalOpen}
            workspace={session.workspace}
            canDispatch={canChat && !submitting && !recoveryDraft}
            dispatchDisabledReason={
              !canChat
                ? '当前 Agent 不支持聊天发送'
                : recoveryDraft
                  ? '请先核对并恢复上一条待确认消息'
                  : null
            }
            busyHint={nativeBusy ? '当前会话正在执行中，点击「立即派发审查」将自动加入待发队列。' : null}
            onClose={() => setMultiReviewModalOpen(false)}
            onDispatch={dispatchMultiReviewPrompt}
            onInsertToComposer={insertMultiReviewPrompt}
          />
        </Suspense>
      )}
      {isOfficeWorkspace && templateModalOpen && (
        <Suspense fallback={null}>
          <OfficeTemplateModal
            opened={templateModalOpen}
            workspace={session.workspace}
            sessionId={session.id}
            connectionId={session.connection_id}
            pinnedSourcePaths={pinnedSources.map((s) => s.path)}
            onClose={() => setTemplateModalOpen(false)}
            onSendToChat={(promptText) => {
              if (canChat && !submitting && !recoveryDraft && !nativeBusy) {
                void submitDirectMessage(promptText, { preserveDraft: true })
              } else {
                updateDraft((current) => ({
                  ...current,
                  text: current.text.trim() ? `${current.text.replace(/\s+$/, '')}\n${promptText}` : promptText,
                }))
                requestAnimationFrame(() => textareaRef.current?.focus())
              }
            }}
            onGeneratedDocument={({ title, markdown }) => {
              const safeName = `${title.replace(/[<>:"/\\|?*]+/g, '_').slice(0, 40) || 'AI_模板文档'}.md`
              useSidecarStore.getState().openArtifact(
                {
                  id: `template-doc:${Date.now()}`,
                  sessionId: session.id,
                  agentId: session.agent_id,
                  connectionId: session.connection_id || undefined,
                  name: safeName,
                  kind: 'workspace_file',
                  readUrl: '',
                  mediaType: 'text/markdown',
                  writable: false,
                  metadata: {
                    inlineContent: markdown,
                    inlineEditable: true,
                    preferRich: true,
                  },
                },
                'monaco-viewer',
              )
            }}
          />
        </Suspense>
      )}
    </>
  )
})
