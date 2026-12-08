import { Modal } from '@mantine/core'
import { notifications } from '@mantine/notifications'
import {
  IconCopy,
  IconPlus,
  IconSparkles,
} from '@tabler/icons-react'
import { SkeuoIcon } from '../../components/SkeuoIcon'
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { useCallback, useEffect, useId, useMemo, useRef, useState } from 'react'
import { useNavigate, useSearchParams } from 'react-router-dom'
import {
  api,
  type NoosphereCapsuleResponse,
  type NoosphereCouncilRun,
  type NoosphereDominoResponse,
  type NoosphereEntity,
  type NoosphereGhostwriteRequest,
  type NoosphereGhostwriteResponse,
  type NoosphereGraphRAGResponse,
  type NoosphereLaunchWarRoomRequest,
  type NoosphereMirrorResponse,
  type NoosphereOpenLoop,
  type NoospherePreFlightPack,
  type NoosphereScheduleConfig,
  type NoosphereStandingOrder,
  type NoosphereVaultSnapshot,
} from '../../api/client'
import {
  usePluginSettingsStore,
  WORKSPACE_NOOSPHERE_AVATAR_PLUGIN_ID,
  WORKSPACE_NOOSPHERE_PLUGIN_ID,
} from '../plugins/pluginSettingsStore'
import { CodexChronicleSpace } from './CodexChronicleSpace'
import { CouncilSpace } from './CouncilSpace'
import { OrreryConstellation } from './OrreryConstellation'
import { PulseSpace } from './PulseSpace'
import { realmAccentColor } from './constellationLayout'
import { sharedTTSPlayer } from '../../utils/ttsPlayer'
import './noosphere.css'

type NoosphereSpace = 'pulse' | 'council' | 'constellation' | 'codex'

const SPACES: Array<{ id: NoosphereSpace; label: string }> = [
  { id: 'pulse', label: '总览' },
  { id: 'council', label: '推演' },
  { id: 'constellation', label: '脉络' },
  { id: 'codex', label: '准则' },
]

function downloadTextFile(filename: string, content: string, mime: string) {
  const blob = new Blob([content], { type: mime })
  const url = URL.createObjectURL(blob)
  const a = document.createElement('a')
  a.href = url
  a.download = filename
  document.body.appendChild(a)
  a.click()
  a.remove()
  URL.revokeObjectURL(url)
}

export function NoospherePage() {
  const navigate = useNavigate()
  const [searchParams] = useSearchParams()
  const queryClient = useQueryClient()
  const idPrefix = useId()

  const initialTab = searchParams.get('tab')
  const initialSpace: NoosphereSpace =
    initialTab === 'council' || initialTab === 'constellation' || initialTab === 'codex' || initialTab === 'pulse'
      ? initialTab
      : 'pulse'
  const [activeRealmId, setActiveRealmId] = useState<string>('realm_work')
  const [activeSpace, setActiveSpace] = useState<NoosphereSpace>(initialSpace)
  const [selectedEntityId, setSelectedEntityId] = useState<string | null>(searchParams.get('entity'))

  useEffect(() => {
    const tab = searchParams.get('tab')
    if (tab === 'council' || tab === 'constellation' || tab === 'codex' || tab === 'pulse') {
      setActiveSpace(tab)
    }
    const entityParam = searchParams.get('entity')
    if (entityParam) {
      setSelectedEntityId(entityParam)
      if (!tab) setActiveSpace('constellation')
    }
  }, [searchParams])
  const [mirrorPrompt, setMirrorPrompt] = useState('')
  const [mirrorResult, setMirrorResult] = useState<NoosphereMirrorResponse | null>(null)

  // V3 State: Council, Decision Journal, PreFlight, Schedule
  const [councilPrompt, setCouncilPrompt] = useState('')
  const [activeCouncilRun, setActiveCouncilRun] = useState<NoosphereCouncilRun | null>(null)
  const [decisionDrawerOpen, setDecisionDrawerOpen] = useState<boolean | null>(null)
  const [loopResolvingId, setLoopResolvingId] = useState<string | null>(null)
  const [preflightActingId, setPreflightActingId] = useState<string | null>(null)
  const [scheduleModalOpen, setScheduleModalOpen] = useState(false)
  const [scheduleDraft, setScheduleDraft] = useState<NoosphereScheduleConfig>({
    dream_hour: 3,
    dream_minute: 0,
    morning_hour: 8,
    morning_minute: 45,
    evening_hour: 18,
    evening_minute: 30,
    enable_dreamer: true,
    enable_briefings: true,
    enable_sensory: true,
    im_bridge_enabled: false,
    im_bridge_channel: '',
    im_push_briefings: false,
    im_push_l3: true,
  })
  // V4 100× Engine States
  const [ghostwriteResult, setGhostwriteResult] = useState<NoosphereGhostwriteResponse | null>(null)
  const [dominoResult, setDominoResult] = useState<NoosphereDominoResponse | null>(null)
  const [graphRAGResult, setGraphRAGResult] = useState<NoosphereGraphRAGResponse | null>(null)
  const [reflexRunningId, setReflexRunningId] = useState<string | null>(null)
  const [preflightModalOpen, setPreflightModalOpen] = useState(false)
  const [pfTitle, setPfTitle] = useState('')
  const [pfSummary, setPfSummary] = useState('')
  const [pfSource, setPfSource] = useState<'oa_sentinel' | 'gitlab_ci' | 'manual'>('oa_sentinel')
  const [decisionModalOpen, setDecisionModalOpen] = useState(false)
  const [decTitle, setDecTitle] = useState('')
  const [decVerdict, setDecVerdict] = useState('')
  const [decReviewDays, setDecReviewDays] = useState(14)

  // Modals
  const [realmModalOpen, setRealmModalOpen] = useState(false)
  const [realmName, setRealmName] = useState('')
  const [realmSlug, setRealmSlug] = useState('')
  const [realmSubtitle, setRealmSubtitle] = useState('')
  const [realmAccent, setRealmAccent] = useState('teal')
  const [realmProjectTags, setRealmProjectTags] = useState('')
  const [realmProjectNames, setRealmProjectNames] = useState('')

  const [entityModalOpen, setEntityModalOpen] = useState(false)
  const [editingEntity, setEditingEntity] = useState<NoosphereEntity | null>(null)
  const [entName, setEntName] = useState('')
  const [entKind, setEntKind] = useState('project')
  const [entSummary, setEntSummary] = useState('')
  const [entImportance, setEntImportance] = useState(4)
  const [entStatus, setEntStatus] = useState('active')
  const [entTags, setEntTags] = useState('')
  const [entProject, setEntProject] = useState('')
  const [entPaths, setEntPaths] = useState('')
  const [entAttrs, setEntAttrs] = useState('')
  const [entIsSelf, setEntIsSelf] = useState(false)

  const [identityModalOpen, setIdentityModalOpen] = useState(false)
  const [idOwnerName, setIdOwnerName] = useState('')
  const [idTagline, setIdTagline] = useState('')
  const [idBio, setIdBio] = useState('')
  const [idVoice, setIdVoice] = useState('')
  const [idValues, setIdValues] = useState('')

  const [capsuleModalOpen, setCapsuleModalOpen] = useState(false)
  const [capsulePreview, setCapsulePreview] = useState<NoosphereCapsuleResponse | null>(null)
  const [avatarModalOpen, setAvatarModalOpen] = useState(false)
  const [conciergeCommand, setConciergeCommand] = useState('')
  const [desktopAvatarOpen, setDesktopAvatarOpen] = useState<boolean | null>(null)
  const [bindProjectKey, setBindProjectKey] = useState('')
  const [bindAgentId, setBindAgentId] = useState('')
  const [agentsMDOpen, setAgentsMDOpen] = useState(false)
  const [agentsMDDraft, setAgentsMDDraft] = useState('')

  const avatarPluginEnabled = usePluginSettingsStore(
    (s) =>
      s.isPluginEnabled(WORKSPACE_NOOSPHERE_PLUGIN_ID) &&
      s.isPluginEnabled(WORKSPACE_NOOSPHERE_AVATAR_PLUGIN_ID),
  )

  const desktopAvatarBridge =
    typeof window !== 'undefined'
      ? (
          window as unknown as {
            astrorderDesktop?: {
              toggleNoosphereAvatar?: () => Promise<boolean>
              noosphereAvatarVisible?: () => Promise<boolean>
              showNoosphereAvatar?: () => Promise<void>
            }
          }
        ).astrorderDesktop
      : undefined
  const hasDesktopAvatar = avatarPluginEnabled && Boolean(desktopAvatarBridge?.toggleNoosphereAvatar)

  const conciergeQuery = useQuery({
    queryKey: ['astrorder', 'concierge', 'state'],
    queryFn: () => api.getConciergeState(),
    enabled: avatarPluginEnabled,
    staleTime: 10_000,
    retry: false,
  })

  const conciergeTargetsQuery = useQuery({
    queryKey: ['astrorder', 'concierge', 'targets'],
    queryFn: () => api.getConciergeTargets(),
    enabled: avatarPluginEnabled && avatarModalOpen,
    staleTime: 30_000,
  })

  const speakerProfilesQuery = useQuery({
    queryKey: ['astrorder', 'audio', 'speaker-profiles'],
    queryFn: () => api.listSpeakerProfiles(),
    enabled: avatarPluginEnabled && avatarModalOpen,
    staleTime: 20_000,
  })

  const voiceprintPluginQuery = useQuery({
    queryKey: ['astrorder', 'audio', 'voiceprint-plugin'],
    queryFn: () => api.getVoiceprintPlugin(),
    enabled: avatarPluginEnabled && avatarModalOpen,
    staleTime: 20_000,
  })

  const ttsConfigQuery = useQuery({
    queryKey: ['astrorder', 'audio', 'tts-config'],
    queryFn: () => api.getTTSConfig(),
    enabled: avatarPluginEnabled && avatarModalOpen,
    staleTime: 15_000,
  })
  const [ttsPreviewing, setTtsPreviewing] = useState(false)

  const conciergeAgentsMDQuery = useQuery({
    queryKey: ['astrorder', 'concierge', 'agents-md', conciergeQuery.data?.settings?.bound_workspace || ''],
    queryFn: () => api.getConciergeAgentsMD(),
    enabled: avatarPluginEnabled && avatarModalOpen && Boolean(conciergeQuery.data?.bound_mode),
    staleTime: 10_000,
  })

  const saveAgentsMDMutation = useMutation({
    mutationFn: (payload: { mode?: '' | 'init' | 'append_noosphere'; content?: string }) =>
      api.saveConciergeAgentsMD(payload),
    onSuccess: (res) => {
      queryClient.setQueryData(
        ['astrorder', 'concierge', 'agents-md', conciergeQuery.data?.settings?.bound_workspace || ''],
        res,
      )
      setAgentsMDDraft(res.content || '')
      notifications.show({
        title: 'AGENTS.md 已保存',
        message: `Agent 平台将自动加载 ${res.path || 'AGENTS.md'} 驱动识海化身`,
        color: 'teal',
      })
    },
    onError: (err: Error) => {
      notifications.show({ title: '保存 AGENTS.md 失败', message: err.message, color: 'red' })
    },
  })

  useEffect(() => {
    const cfg = conciergeQuery.data?.settings
    if (!cfg) return
    setBindProjectKey(cfg.bound_project_key || '')
    setBindAgentId(cfg.bound_agent_id || '')
  }, [conciergeQuery.data?.settings])

  useEffect(() => {
    if (!avatarPluginEnabled) {
      setAvatarModalOpen(false)
      setDesktopAvatarOpen(false)
      return
    }
    if (!desktopAvatarBridge?.noosphereAvatarVisible) return
    const syncVisible = () => {
      void desktopAvatarBridge
        .noosphereAvatarVisible?.()
        .then((visible) => setDesktopAvatarOpen(Boolean(visible)))
        .catch(() => {})
    }
    syncVisible()
    window.addEventListener('focus', syncVisible)
    return () => window.removeEventListener('focus', syncVisible)
  }, [avatarPluginEnabled, avatarModalOpen, desktopAvatarBridge])

  const updateConciergeMutation = useMutation({
    mutationFn: (patch: Parameters<typeof api.updateConciergeSettings>[0]) =>
      api.updateConciergeSettings(patch),
    onSuccess: (res) => {
      queryClient.setQueryData(['astrorder', 'concierge', 'state'], res.state)
    },
    onError: (err: Error) => {
      notifications.show({ title: '更新化身配置失败', message: err.message, color: 'red' })
    },
  })

  const newConciergeSessionMutation = useMutation({
    mutationFn: (prompt?: string) => api.newConciergeSession({ prompt: prompt || '', source: 'text' }),
    onSuccess: (res) => {
      queryClient.setQueryData(['astrorder', 'concierge', 'state'], res.state)
      notifications.show({ title: '已开启新会话', message: res.spoken_reply, color: 'teal' })
    },
    onError: (err: Error) => {
      notifications.show({ title: '开启新会话失败', message: err.message, color: 'red' })
    },
  })

  const sendConciergeMutation = useMutation({
    mutationFn: (text: string) =>
      api.sendConciergeUtterance({ text, source: 'text', realm_id: activeRealmId || undefined }),
    onSuccess: (res) => {
      setConciergeCommand('')
      queryClient.setQueryData(['astrorder', 'concierge', 'state'], res.state)
      notifications.show({ title: '识海化身已响应', message: res.spoken_reply, color: 'teal' })
    },
    onError: (err: Error) => {
      notifications.show({ title: '指令派发失败', message: err.message, color: 'red' })
    },
  })

  const resolveConciergeDecisionMutation = useMutation({
    mutationFn: (payload: { decision_id: string; action: 'approve' | 'reject' | 'todo' }) =>
      api.resolveConciergeDecision(payload),
    onSuccess: (res) => {
      queryClient.setQueryData(['astrorder', 'concierge', 'state'], res.state)
      notifications.show({ title: '已处理请示', message: res.spoken_reply, color: 'teal' })
    },
    onError: (err: Error) => {
      notifications.show({ title: '处理请示失败', message: err.message, color: 'red' })
    },
  })

  const tabRefs = useRef<Record<NoosphereSpace, HTMLButtonElement | null>>({
    pulse: null,
    council: null,
    constellation: null,
    codex: null,
  })
  const panelRefs = useRef<Record<NoosphereSpace, HTMLDivElement | null>>({
    pulse: null,
    council: null,
    constellation: null,
    codex: null,
  })

  const overviewQuery = useQuery({
    queryKey: ['astrorder', 'noosphere', activeRealmId],
    queryFn: () => api.getNoosphereOverview(activeRealmId || undefined),
    staleTime: 8_000,
  })

  const loopsQuery = useQuery({
    queryKey: ['astrorder', 'noosphere', 'loops', activeRealmId],
    queryFn: () => api.getNoosphereLoops(activeRealmId || undefined),
    staleTime: 15_000,
  })

  const briefingsQuery = useQuery({
    queryKey: ['astrorder', 'noosphere', 'briefings', activeRealmId],
    queryFn: () => api.getNoosphereBriefings(activeRealmId || undefined, 6),
    staleTime: 20_000,
  })

  const preflightQuery = useQuery({
    queryKey: ['astrorder', 'noosphere', 'preflight', activeRealmId],
    queryFn: () => api.getNoospherePreFlight(activeRealmId || undefined, 'pending'),
    staleTime: 10_000,
  })

  const dreamRunsQuery = useQuery({
    queryKey: ['astrorder', 'noosphere', 'dream', activeRealmId],
    queryFn: () => api.getNoosphereDreamRuns(activeRealmId || undefined, 5),
    staleTime: 30_000,
  })

  const councilRunsQuery = useQuery({
    queryKey: ['astrorder', 'noosphere', 'council', activeRealmId],
    queryFn: () => api.getNoosphereCouncilRuns(activeRealmId || undefined, 12),
    staleTime: 20_000,
  })

  const decisionsQuery = useQuery({
    queryKey: ['astrorder', 'noosphere', 'decisions', activeRealmId],
    queryFn: () => api.getNoosphereDecisions(activeRealmId || undefined),
    staleTime: 15_000,
  })

  const scheduleQuery = useQuery({
    queryKey: ['astrorder', 'noosphere', 'schedule'],
    queryFn: () => api.getNoosphereSchedule(),
    staleTime: 60_000,
  })

  // V4 100× Engine Queries & Mutations
  const standingOrdersQuery = useQuery({
    queryKey: ['astrorder', 'noosphere', 'standing-orders', activeRealmId],
    queryFn: () => api.getNoosphereStandingOrders(activeRealmId || undefined),
    staleTime: 20_000,
  })

  const warRoomQuery = useQuery({
    queryKey: ['astrorder', 'noosphere', 'warroom', activeRealmId],
    queryFn: () => api.getNoosphereWarRoomMissions(activeRealmId || undefined),
    staleTime: 20_000,
  })

  const sayDoGapQuery = useQuery({
    queryKey: ['astrorder', 'noosphere', 'saydo', activeRealmId],
    queryFn: () => api.getNoosphereSayDoGap(activeRealmId || undefined, 14),
    staleTime: 60_000,
  })

  const styleDNAQuery = useQuery({
    queryKey: ['astrorder', 'noosphere', 'style-dna', activeRealmId],
    queryFn: () => api.getNoosphereStyleDNA(activeRealmId || undefined),
    staleTime: 60_000,
  })

  const entityPulseQuery = useQuery({
    queryKey: ['astrorder', 'noosphere', 'entity-pulse', selectedEntityId || ''],
    queryFn: () => api.getNoosphereEntityPulse(selectedEntityId!),
    enabled: Boolean(selectedEntityId),
    staleTime: 15_000,
  })

  const launchWarRoomMutation = useMutation({
    mutationFn: (req: NoosphereLaunchWarRoomRequest) =>
      api.launchNoosphereWarRoom({ ...req, realm_id: req.realm_id || activeRealmId || 'realm_work' }),
    onSuccess: (res) => {
      void queryClient.invalidateQueries({ queryKey: ['astrorder', 'noosphere', 'warroom'] })
      notifications.show({
        title: '专题研判已完成',
        message: res.mission.spoken_summary || '简报与建议口径已就绪',
        color: 'teal',
      })
    },
    onError: (err: Error) => {
      notifications.show({ title: '发起研判失败', message: err.message, color: 'red' })
    },
  })

  const upsertStandingOrderMutation = useMutation({
    mutationFn: (order: Partial<NoosphereStandingOrder>) =>
      api.upsertNoosphereStandingOrder({ ...order, realm_id: order.realm_id || activeRealmId || 'realm_work' }),
    onSuccess: (res) => {
      void queryClient.invalidateQueries({ queryKey: ['astrorder', 'noosphere', 'standing-orders'] })
      notifications.show({
        title: '自动规则已更新',
        message: `${res.order.name}（${res.order.enabled ? '已启用' : '已暂停'}）`,
        color: 'teal',
      })
    },
    onError: (err: Error) => {
      notifications.show({ title: '保存自动规则失败', message: err.message, color: 'red' })
    },
  })

  const deleteStandingOrderMutation = useMutation({
    mutationFn: (orderId: string) => api.deleteNoosphereStandingOrder(orderId),
    onSuccess: () => {
      void queryClient.invalidateQueries({ queryKey: ['astrorder', 'noosphere', 'standing-orders'] })
      notifications.show({ title: '自动规则已删除', message: '', color: 'gray' })
    },
    onError: (err: Error) => {
      notifications.show({ title: '删除自动规则失败', message: err.message, color: 'red' })
    },
  })

  const runStandingOrderMutation = useMutation({
    mutationFn: async (orderId: string) => {
      setReflexRunningId(orderId)
      try {
        return await api.runNoosphereStandingOrder(orderId)
      } finally {
        setReflexRunningId(null)
      }
    },
    onSuccess: (res) => {
      void queryClient.invalidateQueries({ queryKey: ['astrorder', 'noosphere', 'standing-orders'] })
      notifications.show({
        title: `规则已执行 · ${res.log.order_name}`,
        message: res.log.output_summary,
        color: res.log.im_pushed ? 'teal' : 'blue',
      })
    },
    onError: (err: Error) => {
      notifications.show({ title: '执行自动规则失败', message: err.message, color: 'red' })
    },
  })

  const ghostwriteMutation = useMutation({
    mutationFn: (req: NoosphereGhostwriteRequest) => api.draftNoosphereGhostwrite(req),
    onSuccess: (res) => {
      setGhostwriteResult(res)
      notifications.show({
        title: `草稿已生成（${res.role_label}）`,
        message: res.im_pushed ? '3 版草稿已同步推送 IM' : '3 版草稿已就绪',
        color: 'teal',
      })
    },
    onError: (err: Error) => {
      notifications.show({ title: '拟稿失败', message: err.message, color: 'red' })
    },
  })

  const dominoMutation = useMutation({
    mutationFn: (payload: { entityId: string; scenario?: string }) =>
      api.simulateNoosphereDomino({
        entity_id: payload.entityId,
        scenario: payload.scenario,
        realm_id: activeRealmId || undefined,
      }),
    onSuccess: (res) => {
      setDominoResult(res)
      notifications.show({
        title: `影响推演完成 · ${res.source_entity_name}`,
        message: `预计波及 ${res.blast_radius_count} 个关联节点，已高亮传导链路`,
        color: 'orange',
      })
    },
    onError: (err: Error) => {
      notifications.show({ title: '影响推演失败', message: err.message, color: 'red' })
    },
  })

  const graphRAGMutation = useMutation({
    mutationFn: (query: string) =>
      api.searchNoosphereGraphRAG({
        realm_id: activeRealmId || undefined,
        query,
        max_hops: 2,
        limit: 10,
      }),
    onSuccess: (res) => {
      setGraphRAGResult(res)
      setDominoResult(null)
    },
    onError: (err: Error) => {
      notifications.show({ title: '图谱检索失败', message: err.message, color: 'red' })
    },
  })

  useEffect(() => {
    if (scheduleQuery.data?.schedule) {
      setScheduleDraft(scheduleQuery.data.schedule)
    }
  }, [scheduleQuery.data?.schedule])

  const invalidateNoosphere = useCallback(() => {
    void queryClient.invalidateQueries({ queryKey: ['astrorder', 'noosphere'] })
    void queryClient.invalidateQueries({ queryKey: ['astrorder', 'concierge'] })
  }, [queryClient])

  // Sync hidden="until-found" beforematch events to switch tabs on browser Ctrl+F
  useEffect(() => {
    const cleanups: Array<() => void> = []
    for (const space of SPACES) {
      const el = panelRefs.current[space.id]
      if (!el) continue
      const onBeforeMatch = () => setActiveSpace(space.id)
      el.addEventListener('beforematch', onBeforeMatch)
      cleanups.push(() => el.removeEventListener('beforematch', onBeforeMatch))
    }
    return () => cleanups.forEach((fn) => fn())
  }, [])

  const selectSpace = (next: NoosphereSpace, focusTab = false) => {
    setActiveSpace(next)
    const btn = tabRefs.current[next]
    if (btn) {
      btn.scrollIntoView?.({ block: 'nearest', inline: 'nearest' })
      if (focusTab) btn.focus()
    }
  }

  const handleTabKeyDown = (e: React.KeyboardEvent, idx: number) => {
    if (e.key === 'ArrowRight') {
      e.preventDefault()
      selectSpace(SPACES[(idx + 1) % SPACES.length].id, true)
    } else if (e.key === 'ArrowLeft') {
      e.preventDefault()
      selectSpace(SPACES[(idx - 1 + SPACES.length) % SPACES.length].id, true)
    } else if (e.key === 'Home') {
      e.preventDefault()
      selectSpace(SPACES[0].id, true)
    } else if (e.key === 'End') {
      e.preventDefault()
      selectSpace(SPACES[SPACES.length - 1].id, true)
    }
  }

  // Mutations
  const assimilateMutation = useMutation({
    mutationFn: () =>
      api.assimilateNoosphere({ realm_id: activeRealmId || 'realm_work', since: '14d' }),
    onSuccess: (res) => {
      invalidateNoosphere()
      notifications.show({
        title: '记忆同步完成',
        message:
          res.created_proposals > 0
            ? `已从会议、待办与会话中提取 ${res.created_proposals} 条新提案`
            : `已扫描 ${res.scanned_meetings} 场会议 / ${res.scanned_feedbacks} 条校准 / ${res.scanned_sessions} 个会话，暂无新增提案`,
        color: 'teal',
      })
    },
    onError: (err: Error) => {
      notifications.show({ title: '记忆同步失败', message: err.message, color: 'red' })
    },
  })

  const resolveProposalMutation = useMutation({
    mutationFn: (vars: { id: string; action: 'accept' | 'dismiss'; overrides?: Record<string, unknown> }) =>
      api.resolveNoosphereProposal(vars.id, vars.action, vars.overrides),
    onSuccess: (_, vars) => {
      invalidateNoosphere()
      notifications.show({
        title: vars.action === 'accept' ? '已写入识海' : '已忽略提案',
        message: vars.action === 'accept' ? '记录已归档' : '该提案已移出队列',
        color: vars.action === 'accept' ? 'orange' : 'gray',
      })
    },
  })

  const mirrorMutation = useMutation({
    mutationFn: (vars: { prompt: string; saveAsMemory?: boolean; allowExternalLLM?: boolean }) =>
      api.mirrorNoosphere({
        realm_id: activeRealmId || undefined,
        prompt: vars.prompt,
        save_as_memory: vars.saveAsMemory,
        allow_external_llm: vars.allowExternalLLM,
      }),
    onSuccess: (res) => {
      setMirrorResult(res)
      if (res.saved_memory) {
        invalidateNoosphere()
        notifications.show({ title: '已记录到时间轴', message: res.saved_memory.title, color: 'teal' })
      }
    },
    onError: (err: Error) => {
      notifications.show({ title: '推演失败', message: err.message, color: 'red' })
    },
  })

  const captureMutation = useMutation({
    mutationFn: (vars: { content: string; kind?: string }) =>
      api.captureNoosphereMemory({
        realm_id: activeRealmId || 'realm_work',
        kind: vars.kind || 'note',
        content: vars.content,
      }),
    onSuccess: (res) => {
      invalidateNoosphere()
      setMirrorPrompt('')
      notifications.show({ title: '已记录到时间轴', message: res.memory.title, color: 'teal' })
    },
  })

  const upsertRealmMutation = useMutation({
    mutationFn: () =>
      api.upsertNoosphereRealm({
        name: realmName.trim(),
        slug: realmSlug.trim() || undefined,
        subtitle: realmSubtitle.trim() || undefined,
        accent: realmAccent,
        isolation: 'strict',
        project_tags: realmProjectTags
          .split(',')
          .map((s) => s.trim())
          .filter(Boolean),
        project_names: realmProjectNames
          .split(',')
          .map((s) => s.trim())
          .filter(Boolean),
        auto_inject_capsule: true,
        auto_assimilate: true,
      }),
    onSuccess: (res) => {
      invalidateNoosphere()
      setActiveRealmId(res.realm.id)
      setRealmModalOpen(false)
      setRealmName('')
      setRealmSlug('')
      setRealmSubtitle('')
      setRealmProjectTags('')
      setRealmProjectNames('')
      notifications.show({ title: '已创建新领域', message: `「${res.realm.name}域」已启用隔离边界`, color: 'teal' })
    },
  })

  const serializeEntityAttrs = (attrs?: Record<string, unknown>): string => {
    if (!attrs) return ''
    return Object.entries(attrs)
      .filter(([k, v]) => k.trim() && v !== null && v !== undefined && String(v).trim() !== '')
      .map(([k, v]) => {
        if (typeof v === 'string' || typeof v === 'number' || typeof v === 'boolean') {
          return `${k}: ${v}`
        }
        try {
          return `${k}: ${JSON.stringify(v)}`
        } catch {
          return `${k}: ${String(v)}`
        }
      })
      .join('\n')
  }

  const parseEntityAttrs = (raw: string): Record<string, unknown> => {
    const out: Record<string, unknown> = {}
    for (const line of raw.split('\n')) {
      const trimmed = line.trim()
      if (!trimmed) continue
      const match = trimmed.match(/^([^:：]+)[:：]\s*(.*)$/)
      if (!match) continue
      const key = match[1].trim()
      const valStr = match[2].trim()
      if (!key || !valStr) continue
      if ((valStr.startsWith('[') && valStr.endsWith(']')) || (valStr.startsWith('{') && valStr.endsWith('}'))) {
        try {
          out[key] = JSON.parse(valStr)
          continue
        } catch {
          // Fall back to plain string
        }
      }
      out[key] = valStr
    }
    return out
  }

  const upsertEntityMutation = useMutation({
    mutationFn: () =>
      api.upsertNoosphereEntity({
        id: editingEntity?.id,
        realm_id: editingEntity?.realm_id || activeRealmId || 'realm_work',
        name: entName.trim(),
        kind: entKind,
        summary: entSummary.trim(),
        importance: entImportance,
        status: entStatus,
        is_self: entIsSelf,
        linked_project: entProject.trim() || undefined,
        linked_paths: entPaths
          .split('\n')
          .map((s) => s.trim())
          .filter(Boolean),
        attributes: parseEntityAttrs(entAttrs),
        replace_linked_paths: true,
        replace_attributes: true,
        tags: entTags
          .split(',')
          .map((s) => s.trim())
          .filter(Boolean),
      }),
    onSuccess: (res) => {
      invalidateNoosphere()
      setSelectedEntityId(res.entity.id)
      setEntityModalOpen(false)
      setEditingEntity(null)
    },
  })

  const deleteEntityMutation = useMutation({
    mutationFn: (id: string) => api.deleteNoosphereEntity(id),
    onSuccess: () => {
      setSelectedEntityId(null)
      invalidateNoosphere()
    },
  })

  const addRelationMutation = useMutation({
    mutationFn: (vars: { fromId: string; toId: string; rel: string; label: string; note: string }) =>
      api.upsertNoosphereRelation({
        realm_id: activeRealmId || 'realm_work',
        from_id: vars.fromId,
        to_id: vars.toId,
        rel: vars.rel,
        label: vars.label,
        note: vars.note,
      }),
    onSuccess: () => invalidateNoosphere(),
  })

  const deleteRelationMutation = useMutation({
    mutationFn: (id: string) => api.deleteNoosphereRelation(id),
    onSuccess: () => invalidateNoosphere(),
  })

  const upsertPrincipleMutation = useMutation({
    mutationFn: (payload: {
      id?: string
      realm_id: string
      category: string
      title: string
      statement: string
      rationale?: string
      confidence?: number
    }) => api.upsertNoospherePrinciple({ ...payload, active: true }),
    onSuccess: () => {
      invalidateNoosphere()
      notifications.show({ title: '原则已更新', message: '将在后续上下文注入与推演中生效', color: 'teal' })
    },
  })

  const deletePrincipleMutation = useMutation({
    mutationFn: (id: string) => api.deleteNoospherePrinciple(id),
    onSuccess: () => invalidateNoosphere(),
  })

  const deleteMemoryMutation = useMutation({
    mutationFn: (id: string) => api.deleteNoosphereMemory(id),
    onSuccess: () => invalidateNoosphere(),
  })

  const saveIdentityMutation = useMutation({
    mutationFn: () =>
      api.saveNoosphereIdentity({
        owner_name: idOwnerName.trim(),
        tagline: idTagline.trim(),
        bio: idBio.trim(),
        voice_style: idVoice.trim(),
        core_values: idValues
          .split(/[,，]/)
          .map((s) => s.trim())
          .filter(Boolean),
      }),
    onSuccess: () => {
      invalidateNoosphere()
      setIdentityModalOpen(false)
      notifications.show({ title: '个人画像已更新', message: '识海身份信息已同步', color: 'teal' })
    },
  })

  // V3 Proactive / Council / Decision Mutations
  const dreamMutation = useMutation({
    mutationFn: () =>
      api.runNoosphereDream({
        realm_id: activeRealmId || 'realm_work',
        trigger: 'manual',
        warm_briefing: true,
      }),
    onSuccess: (res) => {
      invalidateNoosphere()
      notifications.show({
        title: '夜间整理完成',
        message: res.run.highlights?.[0] || `新增 ${res.run.created_proposals} 条待确认提案`,
        color: 'teal',
      })
    },
    onError: (err: Error) => {
      notifications.show({ title: '整理失败', message: err.message, color: 'red' })
    },
  })

  const briefingMutation = useMutation({
    mutationFn: (vars: { kind: 'pre_meeting' | 'morning' | 'evening'; topic?: string; broadcast?: boolean }) =>
      api.generateNoosphereBriefing({
        realm_id: activeRealmId || 'realm_work',
        kind: vars.kind,
        topic: vars.topic,
        broadcast_avatar: vars.broadcast,
      }),
    onSuccess: (res, vars) => {
      invalidateNoosphere()
      notifications.show({
        title: vars.broadcast ? '已推送至桌面化身与移动端' : '简报已生成',
        message: res.briefing.title,
        color: 'teal',
      })
    },
    onError: (err: Error) => {
      notifications.show({ title: '生成简报失败', message: err.message, color: 'red' })
    },
  })

  const createPreFlightMutation = useMutation({
    mutationFn: () =>
      api.createNoospherePreFlight({
        realm_id: activeRealmId || 'realm_work',
        source: pfSource,
        title: pfTitle.trim(),
        summary: pfSummary.trim(),
      }),
    onSuccess: (res) => {
      invalidateNoosphere()
      setPreflightModalOpen(false)
      setPfTitle('')
      setPfSummary('')
      const isHighRiskReject =
        res.pack.recommended_action === 'reject' && (res.pack.triggered_redlines?.length || 0) > 0
      notifications.show({
        title: res.pack.evaluation_mode === 'llm' ? 'AI 语义预审已生成' : '预审摘要已生成（本地模式）',
        message: res.pack.recommendation,
        color: isHighRiskReject ? 'orange' : res.pack.recommended_action === 'approve' ? 'teal' : 'blue',
      })
    },
  })

  const councilMutation = useMutation({
    mutationFn: (vars: { prompt: string; mode?: 'llm' | 'local'; allowExternalLLM?: boolean }) =>
      api.deliberateNoosphereCouncil({
        realm_id: activeRealmId || 'realm_work',
        prompt: vars.prompt,
        mode: vars.mode,
        allow_external_llm: vars.allowExternalLLM,
      }),
    onSuccess: (res) => {
      setActiveCouncilRun(res.run)
      invalidateNoosphere()
    },
    onError: (err: Error) => {
      notifications.show({ title: '推演失败', message: err.message, color: 'red' })
    },
  })

  const createDecisionMutation = useMutation({
    mutationFn: (payload: Parameters<typeof api.createNoosphereDecision>[0]) =>
      api.createNoosphereDecision(payload),
    onSuccess: (res) => {
      invalidateNoosphere()
      setDecisionModalOpen(false)
      setDecTitle('')
      setDecVerdict('')
      if (activeCouncilRun && res.decision.council_run_id === activeCouncilRun.id) {
        setActiveCouncilRun({ ...activeCouncilRun, decision_id: res.decision.id })
      }
      notifications.show({
        title: '已记录决策并设回访',
        message: `将在 ${res.decision.review_days} 天后（${res.decision.review_due_at.slice(0, 10)}）提醒回访`,
        color: 'teal',
      })
    },
    onError: (err: Error) => {
      notifications.show({ title: '记录决策失败', message: err.message, color: 'red' })
    },
  })

  const calibrateDecisionMutation = useMutation({
    mutationFn: (vars: { id: string; outcome: 'accurate' | 'partial' | 'regret'; lesson: string }) =>
      api.calibrateNoosphereDecision(vars.id, { outcome: vars.outcome, lesson: vars.lesson }),
    onSuccess: (res) => {
      invalidateNoosphere()
      notifications.show({
        title: '回访结果已保存',
        message:
          res.updated_principles.length > 0
            ? `已更新 ${res.updated_principles.length} 条关联原则权重`
            : '回访记录已保存',
        color: 'teal',
      })
    },
  })

  const saveScheduleMutation = useMutation({
    mutationFn: (cfg: NoosphereScheduleConfig) => api.updateNoosphereSchedule(cfg),
    onSuccess: () => {
      invalidateNoosphere()
      setScheduleModalOpen(false)
      notifications.show({ title: '定时配置已保存', message: '夜间整理与晨/晚简报时间已更新', color: 'teal' })
    },
  })

  const batchResolveProposalsMutation = useMutation({
    mutationFn: (action: 'accept' | 'dismiss') =>
      api.batchResolveNoosphereProposals({
        realm_id: activeRealmId || 'realm_work',
        all_pending: true,
        action,
      }),
    onSuccess: (res) => {
      invalidateNoosphere()
      notifications.show({
        title: res.action === 'accept' ? '已批量采纳提案' : '已批量驳回提案',
        message: `共处理 ${res.resolved} 条待确认提案`,
        color: 'teal',
      })
    },
    onError: (err: Error) => {
      notifications.show({ title: '批量处理失败', message: err.message, color: 'red' })
    },
  })

  const addVoiceSampleMutation = useMutation({
    mutationFn: (payload: Parameters<typeof api.addNoosphereVoiceSample>[0]) =>
      api.addNoosphereVoiceSample({
        realm_id: activeRealmId || 'realm_work',
        ...payload,
      }),
    onSuccess: (res) => {
      invalidateNoosphere()
      notifications.show({
        title: '已收录真实原话范本',
        message: res.sample.target_name ? `已同步校准「${res.sample.target_name}」的语气档位` : '后续拟稿将优先参考你的真实口吻',
        color: 'teal',
      })
    },
    onError: (err: Error) => {
      notifications.show({ title: '保存范本失败', message: err.message, color: 'red' })
    },
  })

  const deleteVoiceSampleMutation = useMutation({
    mutationFn: (id: string) => api.deleteNoosphereVoiceSample(id),
    onSuccess: () => {
      invalidateNoosphere()
      notifications.show({ title: '已删除原话范本', message: '', color: 'gray' })
    },
  })

  const handleResolveLoop = async (
    lp: NoosphereOpenLoop,
    action: 'close' | 'draft_nudge' | 'delegate' | 'restore',
  ) => {
    setLoopResolvingId(lp.id)
    try {
      const res = await api.resolveNoosphereLoop({
        loop_id: lp.id,
        realm_id: lp.realm_id || activeRealmId || 'realm_work',
        action,
      })
      if (action === 'delegate') {
        invalidateNoosphere()
        notifications.show({ title: '已转为「委派 · 节点知情」', message: lp.title, color: 'teal' })
      } else if (action === 'restore') {
        invalidateNoosphere()
        notifications.show({ title: '已恢复主动跟进', message: lp.title, color: 'teal' })
      } else if (res.closed) {
        invalidateNoosphere()
        notifications.show({ title: '已标记闭环', message: lp.title, color: 'teal' })
      }
      return res.draft_nudge
    } catch (err) {
      notifications.show({ title: '操作失败', message: String(err), color: 'red' })
      return undefined
    } finally {
      setLoopResolvingId(null)
    }
  }

  const handleActPreFlight = async (
    pack: NoospherePreFlightPack,
    action: 'approve' | 'reject' | 'dispatch_fix' | 'escalate_council' | 'dismiss',
  ) => {
    setPreflightActingId(pack.id)
    try {
      if (action === 'escalate_council') {
        await api.actOnNoospherePreFlight(pack.id, { action: 'escalate_council' })
        invalidateNoosphere()
        const q = `请围绕「${pack.title}」进行三席辩论：${pack.summary}`
        setCouncilPrompt(q)
        selectSpace('council')
        councilMutation.mutate({ prompt: q })
        return
      }
      if (action === 'dispatch_fix') {
        await api.actOnNoospherePreFlight(pack.id, { action: 'dispatch_fix' })
        void api.sendConciergeUtterance({
          text: pack.draft_reason || `帮我派发排查并修复：${pack.title}（${pack.summary}）`,
          source: 'text',
          realm_id: pack.realm_id || activeRealmId || 'realm_work',
        })
        invalidateNoosphere()
        notifications.show({ title: '已交由化身派发修复', message: pack.title, color: 'teal' })
        return
      }
      await api.actOnNoospherePreFlight(pack.id, {
        action,
        note: action === 'reject' || action === 'approve' ? pack.draft_reason || undefined : undefined,
      })
      if (action === 'reject' && pack.draft_reason) {
        void navigator.clipboard?.writeText(pack.draft_reason)
      }
      invalidateNoosphere()
      notifications.show({
        title:
          action === 'reject'
            ? pack.draft_reason
              ? '已退回并复制理由草稿'
              : '已记录退回'
            : action === 'approve'
              ? '已确认放行'
              : '已移出队列',
        message: pack.title,
        color: action === 'reject' ? 'orange' : 'teal',
      })
    } catch (err) {
      notifications.show({ title: '预审操作失败', message: String(err), color: 'red' })
    } finally {
      setPreflightActingId(null)
    }
  }

  const handleReevaluatePreFlight = async (pack: NoospherePreFlightPack) => {
    setPreflightActingId(pack.id)
    try {
      const res = await api.reevaluateNoospherePreFlight(pack.id)
      invalidateNoosphere()
      const isHighRiskReject =
        res.pack.recommended_action === 'reject' && (res.pack.triggered_redlines?.length || 0) > 0
      notifications.show({
        title: res.pack.evaluation_mode === 'llm' ? '已完成 AI 重新预审' : '已按本地模式刷新预审',
        message: res.pack.recommendation,
        color: isHighRiskReject ? 'orange' : res.pack.recommended_action === 'approve' ? 'teal' : 'blue',
      })
    } catch (err) {
      notifications.show({ title: '重新预审失败', message: String(err), color: 'red' })
    } finally {
      setPreflightActingId(null)
    }
  }

  const handleCopyText = (text: string, label: string) => {
    void navigator.clipboard?.writeText(text)
    notifications.show({ title: `${label}已复制`, message: text.slice(0, 60), color: 'teal' })
  }

  const handleOpenLinkedPath = (targetPath: string) => {
    const clean = targetPath.trim()
    if (!clean) return
    if (/^https?:\/\//i.test(clean)) {
      window.open(clean, '_blank', 'noopener,noreferrer')
      return
    }
    void api.openFile(clean, 'open').catch((err) => {
      void navigator.clipboard?.writeText(clean)
      notifications.show({
        title: '无法直接打开路径（已复制）',
        message: err instanceof Error ? err.message : clean,
        color: 'orange',
      })
    })
  }

  const openNewEntityModal = () => {
    setEditingEntity(null)
    setEntName('')
    setEntKind('project')
    setEntSummary('')
    setEntImportance(4)
    setEntStatus('active')
    setEntTags('')
    setEntProject('')
    setEntPaths('')
    setEntAttrs('')
    setEntIsSelf(false)
    setEntityModalOpen(true)
  }

  const openEditEntityModal = (ent: NoosphereEntity) => {
    setEditingEntity(ent)
    setEntName(ent.name)
    setEntKind(ent.kind)
    setEntSummary(ent.summary || '')
    setEntImportance(ent.importance || 3)
    setEntStatus(ent.status || 'active')
    setEntTags((ent.tags || []).join(', '))
    setEntProject(ent.linked_project || '')
    setEntPaths((ent.linked_paths || []).join('\n'))
    setEntAttrs(serializeEntityAttrs(ent.attributes))
    setEntIsSelf(Boolean(ent.is_self))
    setEntityModalOpen(true)
  }

  const openEditIdentityModal = () => {
    const id = overviewQuery.data?.identity
    setIdOwnerName(id?.owner_name || '')
    setIdTagline(id?.tagline || '')
    setIdBio(id?.bio || '')
    setIdVoice(id?.voice_style || '')
    setIdValues((id?.core_values || []).join('，'))
    setIdentityModalOpen(true)
  }

  const handlePreviewCapsule = async () => {
    try {
      const res = await api.getNoosphereCapsule({
        realm_id: activeRealmId || undefined,
        max_chars: 2600,
      })
      setCapsulePreview(res)
      setCapsuleModalOpen(true)
    } catch (err) {
      notifications.show({ title: '读取上下文失败', message: String(err), color: 'red' })
    }
  }

  const handleExportVaultJSON = async () => {
    try {
      const res = await api.exportNoosphereVault('json')
      if (!res.vault) return
      const stamp = new Date().toISOString().slice(0, 10)
      downloadTextFile(
        `astrorder-noosphere-vault-${stamp}.json`,
        JSON.stringify(res.vault, null, 2),
        'application/json;charset=utf-8',
      )
      notifications.show({ title: '识海备份已导出', message: 'JSON 档案已保存到本地', color: 'teal' })
    } catch (err) {
      notifications.show({ title: '导出失败', message: String(err), color: 'red' })
    }
  }

  const handleExportBiographyMD = async () => {
    try {
      const res = await api.exportNoosphereVault('markdown')
      if (!res.markdown) return
      const stamp = new Date().toISOString().slice(0, 10)
      downloadTextFile(
        `astrorder-noosphere-biography-${stamp}.md`,
        res.markdown,
        'text/markdown;charset=utf-8',
      )
      notifications.show({ title: '识海档案已生成', message: 'Markdown 完整档案已导出', color: 'teal' })
    } catch (err) {
      notifications.show({ title: '生成失败', message: String(err), color: 'red' })
    }
  }

  const handleImportVaultFile = async (file: File) => {
    try {
      const text = await file.text()
      const parsed = JSON.parse(text) as NoosphereVaultSnapshot
      await api.importNoosphereVault(parsed, false)
      invalidateNoosphere()
      notifications.show({ title: '备份已合并恢复', message: `校验码 ${parsed.checksum?.slice(0, 12) || ''}`, color: 'teal' })
    } catch (err) {
      notifications.show({ title: '导入失败', message: String(err), color: 'red' })
    }
  }

  const handleOpenSession = (sessionKey: string) => {
    const idx = sessionKey.indexOf('::')
    const sessionId = idx >= 0 ? sessionKey.slice(idx + 2) : sessionKey
    navigate(`/chat/${encodeURIComponent(sessionId)}`)
  }

  const handleStartSessionWithCapsule = async (capsulePrompt: string) => {
    try {
      await navigator.clipboard?.writeText(capsulePrompt)
      notifications.show({
        title: '已复制识海上下文',
        message: '正在前往会话页，直接粘贴即可带完整识海上下文开始对话',
        color: 'teal',
      })
    } catch {
      // ignore clipboard errors
    }
    navigate('/chat')
  }

  const overview = overviewQuery.data
  const pendingPreFlightCount = preflightQuery.data?.items?.length || 0
  const dueDecisionCount = decisionsQuery.data?.due?.length || 0
  const pendingCount = (overview?.stats.pending_proposals || 0) + pendingPreFlightCount
  const sched = scheduleQuery.data?.schedule || scheduleDraft
  const dreamTimeLabel = `${String(sched.dream_hour).padStart(2, '0')}:${String(sched.dream_minute).padStart(2, '0')}`

  const realms = useMemo(() => overview?.realms || [], [overview?.realms])

  return (
    <div className="route-page noo-page">
      {/* Top Bar: Left Brand+Tabs & Right Utilities — Center Lane Reserved Clear for Dynamic Island */}
      <header className="noo-topbar">
        <div className="noo-topbar-left">
          <div className="noo-brand" style={{ flexDirection: 'row', alignItems: 'center', gap: 9 }}>
            <SkeuoIcon name="noosphere" size={28} style={{ flexShrink: 0 }} />
            <div style={{ display: 'flex', flexDirection: 'column', lineHeight: 1.05 }}>
              <h1 className="noo-brand-title">识海</h1>
              <span className="noo-brand-sub">NOOSPHERE</span>
            </div>
          </div>

          <span className="noo-topbar-divider" aria-hidden="true" />

          {/* 3-Space Accessible Tablist positioned left of Dynamic Island lane */}
          <div className="noo-tablist" role="tablist" aria-label="识海空间视图">
            {SPACES.map((sp, idx) => {
              const selected = activeSpace === sp.id
              return (
                <button
                  key={sp.id}
                  ref={(el) => {
                    tabRefs.current[sp.id] = el
                  }}
                  id={`${idPrefix}-tab-${sp.id}`}
                  type="button"
                  role="tab"
                  className="noo-tab"
                  aria-selected={selected}
                  tabIndex={selected ? 0 : -1}
                  onClick={() => selectSpace(sp.id)}
                  onKeyDown={(e) => handleTabKeyDown(e, idx)}
                >
                  <span>{sp.label}</span>
                  {sp.id === 'pulse' && pendingCount > 0 && (
                    <span className="noo-tab-badge">{pendingCount}</span>
                  )}
                  {sp.id === 'constellation' && dueDecisionCount > 0 && (
                    <span className="noo-tab-badge is-amber">{dueDecisionCount}</span>
                  )}
                </button>
              )
            })}
          </div>
        </div>

        {/* Right Utility Actions */}
        <div className="noo-topbar-right">
          {hasDesktopAvatar && (
            <button
              type="button"
              className="noo-util-btn is-accent"
              onClick={async () => {
                try {
                  const visible = await desktopAvatarBridge?.toggleNoosphereAvatar?.()
                  setDesktopAvatarOpen(Boolean(visible))
                } catch (err) {
                  notifications.show({ title: '切换语音球失败', message: String(err), color: 'red' })
                }
              }}
              title="开启或收起桌面全屏语音球（也可按 ESC 收起）"
            >
              <SkeuoIcon name="sparkle" size={16} />
              {desktopAvatarOpen ? '收起语音球' : '开启语音球'}
            </button>
          )}
          <button
            type="button"
            className="noo-util-btn"
            onClick={() => setScheduleModalOpen(true)}
            title="配置夜间整理与晨/晚简报时间"
          >
            <SkeuoIcon name="theme-moon" size={16} />
            夜间整理 {dreamTimeLabel}
          </button>
          {avatarPluginEnabled && (
            <button
              type="button"
              className="noo-util-btn"
              onClick={() => setAvatarModalOpen(true)}
              title="配置识海化身绑定的常驻项目、语音播报与声纹门禁"
            >
              <span className="noo-pulse-dot" />
              <SkeuoIcon name="bot" size={16} />
              识海化身
            </button>
          )}
          <button
            type="button"
            className="noo-util-btn"
            disabled={assimilateMutation.isPending}
            onClick={() => assimilateMutation.mutate()}
            title="从近期会议、待办与会话中提取新记忆提案"
          >
            <span className={`noo-pulse-dot${assimilateMutation.isPending ? ' is-syncing' : ''}`} />
            <SkeuoIcon name="refresh" size={15} />
            {assimilateMutation.isPending ? '同步中…' : '同步记忆'}
          </button>
          <button
            type="button"
            className="noo-util-btn"
            onClick={() => selectSpace('codex')}
            title="查看决策原则与识海档案"
          >
            <SkeuoIcon name="backups" size={16} />
            识海档案
          </button>
        </div>
      </header>

      {/* Secondary Sub-Strip: Realms + Persistent Steward Binding Indicator */}
      <div className="noo-realm-strip">
        <div className="noo-realm-bar" role="group" aria-label="领域切换">
          <button
            type="button"
            className={`noo-realm-pill${activeRealmId === '' ? ' is-active' : ''}`}
            data-accent="panoramic"
            onClick={() => {
              setActiveRealmId('')
              setSelectedEntityId(null)
            }}
          >
            全景
          </button>
          {realms.map((rm) => (
            <button
              key={rm.id}
              type="button"
              className={`noo-realm-pill${activeRealmId === rm.id ? ' is-active' : ''}`}
              data-accent={rm.accent}
              onClick={() => {
                setActiveRealmId(rm.id)
                setSelectedEntityId(null)
              }}
            >
              <span className="noo-realm-dot" style={{ background: realmAccentColor(rm.accent) }} />
              {rm.name}
            </button>
          ))}
          <button
            type="button"
            className="noo-realm-pill noo-realm-add"
            aria-label="新建领域"
            title="新建领域"
            onClick={() => setRealmModalOpen(true)}
          >
            <IconPlus size={14} />
          </button>
        </div>

        {avatarPluginEnabled && (
          <button
            type="button"
            className={`noo-steward-chip${conciergeQuery.data?.bound_mode ? ' is-bound' : ''}`}
            onClick={() => setAvatarModalOpen(true)}
            title="点击配置识海化身绑定的常驻项目与执行体"
          >
            <span
              className="noo-realm-dot"
              style={{ background: conciergeQuery.data?.bound_mode ? 'var(--noo-cobalt)' : 'var(--noo-ink-soft)' }}
            />
            {conciergeQuery.data?.bound_mode
              ? `常驻化身：${conciergeQuery.data.settings.bound_project_name || conciergeQuery.data.settings.bound_project_key || '已绑定'}${conciergeQuery.data.steward_session_key ? ' · 续聊中' : ''}`
              : '绑定化身常驻项目 →'}
          </button>
        )}
      </div>

      {/* Main Content Panels */}
      {overviewQuery.isLoading || !overview ? (
        <div className="noo-empty-calm" style={{ marginTop: 90 }}>
          正在唤醒识海…
        </div>
      ) : (
        <div className="noo-panels-host">
          {/* Panel 1: 脉冲 · Proactive Consciousness Hub */}
          <div
            ref={(el) => {
              panelRefs.current.pulse = el
            }}
            className="noo-tabpanel"
            role="tabpanel"
            aria-labelledby={`${idPrefix}-tab-pulse`}
            {...(activeSpace !== 'pulse' ? ({ hidden: 'until-found' } as Record<string, unknown>) : {})}
          >
            <PulseSpace
              overview={overview}
              avatarPluginEnabled={avatarPluginEnabled}
              loopsData={loopsQuery.data}
              briefings={briefingsQuery.data?.items || []}
              preflightPacks={preflightQuery.data?.items || []}
              dreamRuns={dreamRunsQuery.data?.items || []}
              decisionStats={decisionsQuery.data?.stats}
              mirrorPrompt={mirrorPrompt}
              onMirrorPromptChange={setMirrorPrompt}
              mirrorResult={mirrorResult}
              mirrorLoading={mirrorMutation.isPending}
              captureLoading={captureMutation.isPending}
              assimilateLoading={assimilateMutation.isPending}
              dreamLoading={dreamMutation.isPending}
              briefingLoading={briefingMutation.isPending}
              loopResolvingId={loopResolvingId}
              preflightActingId={preflightActingId}
              onRunMirror={(prompt, save, allowExternal) =>
                mirrorMutation.mutate({ prompt, saveAsMemory: save, allowExternalLLM: allowExternal })
              }
              onCaptureThought={(content) => captureMutation.mutate({ content, kind: 'note' })}
              onResolveProposal={(id, action, overrides) =>
                resolveProposalMutation.mutate({ id, action, overrides })
              }
              onBatchResolveProposals={(action) => batchResolveProposalsMutation.mutate(action)}
              batchResolvingProposals={batchResolveProposalsMutation.isPending}
              onAssimilate={() => assimilateMutation.mutate()}
              onRunDream={() => dreamMutation.mutate()}
              onResolveLoop={handleResolveLoop}
              onGenerateBriefing={(kind, topic, broadcast) =>
                briefingMutation.mutate({ kind, topic, broadcast })
              }
              onActPreFlight={(pack, action) => void handleActPreFlight(pack, action)}
              onReevaluatePreFlight={(pack) => void handleReevaluatePreFlight(pack)}
              onOpenNewPreFlight={() => setPreflightModalOpen(true)}
              onOpenCouncil={(prefill) => {
                if (prefill?.trim()) setCouncilPrompt(prefill.trim())
                selectSpace('council')
              }}
              onOpenDecisionDrawer={() => {
                setSelectedEntityId(null)
                setDecisionDrawerOpen(true)
                selectSpace('constellation')
              }}
              onOpenSession={handleOpenSession}
              onJumpToConstellation={(entityId) => {
                if (entityId) setSelectedEntityId(entityId)
                selectSpace('constellation')
              }}
              onStartSessionWithCapsule={handleStartSessionWithCapsule}
              onCopyText={handleCopyText}
              warRoomMissions={warRoomQuery.data?.missions || []}
              warRoomLoading={launchWarRoomMutation.isPending}
              onLaunchWarRoom={(req) => launchWarRoomMutation.mutate(req)}
              standingOrders={standingOrdersQuery.data?.orders || []}
              reflexLogs={standingOrdersQuery.data?.logs || []}
              reflexRunningId={reflexRunningId}
              onToggleStandingOrder={(ord, enabled) =>
                upsertStandingOrderMutation.mutate({ ...ord, enabled })
              }
              onRunStandingOrder={(orderId) => runStandingOrderMutation.mutate(orderId)}
              onCreateStandingOrder={(ord) => upsertStandingOrderMutation.mutate(ord)}
              onDeleteStandingOrder={(orderId) => deleteStandingOrderMutation.mutate(orderId)}
              sayDoGap={sayDoGapQuery.data}
              sayDoLoading={sayDoGapQuery.isFetching}
              onRefreshSayDoGap={() => void sayDoGapQuery.refetch()}
            />
          </div>

          {/* Panel 2: 议会 · Council of Minds */}
          <div
            ref={(el) => {
              panelRefs.current.council = el
            }}
            className="noo-tabpanel"
            role="tabpanel"
            aria-labelledby={`${idPrefix}-tab-council`}
            {...(activeSpace !== 'council' ? ({ hidden: 'until-found' } as Record<string, unknown>) : {})}
          >
            <CouncilSpace
              overview={overview}
              activeRealmId={activeRealmId}
              prompt={councilPrompt}
              onPromptChange={setCouncilPrompt}
              currentRun={activeCouncilRun}
              historyRuns={councilRunsQuery.data?.items || []}
              onSelectRun={(run) => {
                setActiveCouncilRun(run)
                setCouncilPrompt(run.prompt)
              }}
              councilLoading={councilMutation.isPending}
              onDeliberate={(opts) =>
                councilMutation.mutate({
                  prompt: councilPrompt.trim(),
                  mode: opts?.mode,
                  allowExternalLLM: opts?.allowExternalLLM,
                })
              }
              mirrorResult={mirrorResult}
              mirrorLoading={mirrorMutation.isPending}
              onRunMirror={(prompt, save, allowExternal) =>
                mirrorMutation.mutate({ prompt, saveAsMemory: save, allowExternalLLM: allowExternal })
              }
              styleDNA={styleDNAQuery.data?.style_dna}
              ghostwriteResult={ghostwriteResult}
              ghostwriteLoading={ghostwriteMutation.isPending}
              onDraftGhostwrite={(req) => ghostwriteMutation.mutate(req)}
              onAddVoiceSample={(payload) => addVoiceSampleMutation.mutate(payload)}
              addingVoiceSample={addVoiceSampleMutation.isPending}
              onDeleteVoiceSample={(id) => deleteVoiceSampleMutation.mutate(id)}
              decisionLoading={createDecisionMutation.isPending}
              onCommitDecision={(run, days) =>
                createDecisionMutation.mutate({
                  realm_id: run.realm_id || activeRealmId || 'realm_work',
                  title: run.prompt.slice(0, 48),
                  verdict: run.matrix.verdict,
                  stance_summary: run.seats.map((s) => `${s.title}:${s.stance}`).join(' / '),
                  ready_script: run.matrix.ready_script,
                  linked_principle_ids: run.matched_principles.slice(0, 3).map((p) => p.id),
                  linked_entity_ids: run.matched_entities.slice(0, 4).map((e) => e.id),
                  council_run_id: run.id,
                  review_days: days,
                })
              }
              onCopyScript={(script) => handleCopyText(script, '建议口径')}
              onDispatchToSteward={(run) => {
                const msg = `我已就「${run.prompt.slice(0, 36)}」确定方案：${run.matrix.verdict}。请帮我落待办并跟进这些要点：${run.matrix.checklist.join('；')}`
                sendConciergeMutation.mutate(msg)
              }}
            />
          </div>

          {/* Panel 3: 星图 · Constellation + Gravity Radar + Decision Journal */}
          <div
            ref={(el) => {
              panelRefs.current.constellation = el
            }}
            className="noo-tabpanel"
            role="tabpanel"
            aria-labelledby={`${idPrefix}-tab-constellation`}
            {...(activeSpace !== 'constellation' ? ({ hidden: 'until-found' } as Record<string, unknown>) : {})}
          >
            <OrreryConstellation
              entities={overview.entities}
              relations={overview.relations}
              memories={overview.memories}
              realms={overview.realms}
              liveSessions={overview.live_sessions}
              activeRealmId={activeRealmId}
              selectedEntityId={selectedEntityId}
              entityAlerts={loopsQuery.data?.entity_alerts}
              decisionsData={decisionsQuery.data}
              decisionDrawerOpen={decisionDrawerOpen ?? dueDecisionCount > 0}
              onToggleDecisionDrawer={setDecisionDrawerOpen}
              calibratingDecision={calibrateDecisionMutation.isPending}
              onCalibrateDecision={(id, outcome, lesson) =>
                calibrateDecisionMutation.mutate({ id, outcome, lesson })
              }
              onOpenNewDecision={() => setDecisionModalOpen(true)}
              onSelectEntity={setSelectedEntityId}
              onOpenNewEntity={openNewEntityModal}
              onEditEntity={openEditEntityModal}
              onDeleteEntity={(id) => deleteEntityMutation.mutate(id)}
              onAddRelation={(fromId, toId, rel, label, note) =>
                addRelationMutation.mutate({ fromId, toId, rel, label, note })
              }
              onDeleteRelation={(id) => deleteRelationMutation.mutate(id)}
              onOpenSession={handleOpenSession}
              onMirrorAboutEntity={(ent) => {
                const prompt = `围绕「${ent.name}」，结合我的识海原则和历史记忆，帮我梳理当前最关键的判断与下一步建议。`
                setCouncilPrompt(prompt)
                selectSpace('council')
                councilMutation.mutate({ prompt })
              }}
              selectedEntityPulse={entityPulseQuery.data?.pulse || null}
              dominoResult={dominoResult}
              dominoLoading={dominoMutation.isPending}
              onSimulateDomino={(ent, scenario) =>
                dominoMutation.mutate({ entityId: ent.id, scenario })
              }
              onClearDomino={() => setDominoResult(null)}
              graphRAGResult={graphRAGResult}
              graphRAGLoading={graphRAGMutation.isPending}
              onRunGraphRAG={(q) => graphRAGMutation.mutate(q)}
              onClearGraphRAG={() => setGraphRAGResult(null)}
              onCopyText={handleCopyText}
              onOpenPath={handleOpenLinkedPath}
            />
          </div>

          {/* Panel 3: 法典 · Mind Codex & Chronicle */}
          <div
            ref={(el) => {
              panelRefs.current.codex = el
            }}
            className="noo-tabpanel"
            role="tabpanel"
            aria-labelledby={`${idPrefix}-tab-codex`}
            {...(activeSpace !== 'codex' ? ({ hidden: 'until-found' } as Record<string, unknown>) : {})}
          >
            <CodexChronicleSpace
              overview={overview}
              onEditIdentity={openEditIdentityModal}
              onPreviewCapsule={handlePreviewCapsule}
              onAddPrinciple={(payload) => upsertPrincipleMutation.mutate(payload)}
              onDeletePrinciple={(id) => deletePrincipleMutation.mutate(id)}
              onQuickCapture={(content, kind) => captureMutation.mutate({ content, kind })}
              onDeleteMemory={(id) => deleteMemoryMutation.mutate(id)}
              onExportVaultJSON={handleExportVaultJSON}
              onExportBiographyMD={handleExportBiographyMD}
              onImportVaultFile={handleImportVaultFile}
              onCopyChecksum={(cs) => {
                void navigator.clipboard?.writeText(cs)
                notifications.show({ title: '校验摘要已复制', message: cs, color: 'teal' })
              }}
            />
          </div>
        </div>
      )}

      {/* Modal: New Realm */}
      <Modal
        opened={realmModalOpen}
        onClose={() => setRealmModalOpen(false)}
        title="新建领域"
        centered
      >
        <div className="noo-field">
          <label>领域名称</label>
          <input
            className="noo-input"
            placeholder="例如：个人项目 / 健康 / 家庭"
            value={realmName}
            onChange={(e) => setRealmName(e.target.value)}
          />
        </div>
        <div style={{ display: 'grid', gridTemplateColumns: '1fr 1fr', gap: 10 }}>
          <div className="noo-field">
            <label>英文标识（供 CLI 使用）</label>
            <input
              className="noo-input"
              placeholder="例如：create / health"
              value={realmSlug}
              onChange={(e) => setRealmSlug(e.target.value)}
            />
          </div>
          <div className="noo-field">
            <label>标识色调</label>
            <select className="noo-select" value={realmAccent} onChange={(e) => setRealmAccent(e.target.value)}>
              <option value="cobalt">钴蓝（工作 / 逻辑）</option>
              <option value="mustard">芥末金（投资 / 资产）</option>
              <option value="teal">青松绿（生活 / 成长）</option>
              <option value="orange">朱砂橙（核心焦点）</option>
              <option value="indigo">靛蓝（探索 / 创造）</option>
            </select>
          </div>
        </div>
        <div className="noo-field">
          <label>简介</label>
          <input
            className="noo-input"
            placeholder="一句话描述该领域覆盖的范围"
            value={realmSubtitle}
            onChange={(e) => setRealmSubtitle(e.target.value)}
          />
        </div>
        <div className="noo-field">
          <label>绑定项目标签（逗号分隔，自动按域隔离上下文）</label>
          <input
            className="noo-input"
            placeholder="例如：公司"
            value={realmProjectTags}
            onChange={(e) => setRealmProjectTags(e.target.value)}
          />
        </div>
        <div className="noo-field">
          <label>绑定项目名（逗号分隔）</label>
          <input
            className="noo-input"
            placeholder="例如：stock, game"
            value={realmProjectNames}
            onChange={(e) => setRealmProjectNames(e.target.value)}
          />
        </div>
        <div style={{ display: 'flex', justifyContent: 'flex-end', gap: 8, marginTop: 14 }}>
          <button type="button" className="noo-btn" onClick={() => setRealmModalOpen(false)}>
            取消
          </button>
          <button
            type="button"
            className="noo-btn noo-btn-primary"
            disabled={!realmName.trim() || upsertRealmMutation.isPending}
            onClick={() => upsertRealmMutation.mutate()}
          >
            创建领域
          </button>
        </div>
      </Modal>

      {/* Modal: Create / Edit Entity */}
      <Modal
        opened={entityModalOpen}
        onClose={() => setEntityModalOpen(false)}
        title={editingEntity ? `编辑节点 · ${editingEntity.name}` : '新建节点'}
        centered
      >
        <div style={{ display: 'grid', gridTemplateColumns: '1fr 1fr', gap: 10 }}>
          <div className="noo-field">
            <label>名称</label>
            <input
              className="noo-input"
              placeholder="人物 / 项目 / 系统 / 标的 / 目标"
              value={entName}
              onChange={(e) => setEntName(e.target.value)}
            />
          </div>
          <div className="noo-field">
            <label>类型</label>
            <select className="noo-select" value={entKind} onChange={(e) => setEntKind(e.target.value)}>
              <option value="person">人物</option>
              <option value="org">组织</option>
              <option value="project">项目</option>
              <option value="system">系统</option>
              <option value="asset">资产 / 标的</option>
              <option value="goal">长期目标</option>
              <option value="habit">节律习惯</option>
              <option value="concept">概念</option>
            </select>
          </div>
        </div>
        <div className="noo-field">
          <label>画像概述</label>
          <textarea
            className="noo-mirror-textarea"
            style={{ minHeight: 72 }}
            placeholder="简洁描述 ta 的角色、核心目标或当前关注点"
            value={entSummary}
            onChange={(e) => setEntSummary(e.target.value)}
          />
        </div>
        <div style={{ display: 'grid', gridTemplateColumns: '1fr 1fr', gap: 10 }}>
          <div className="noo-field">
            <label>重要度（1–5）</label>
            <select
              className="noo-select"
              value={entImportance}
              onChange={(e) => setEntImportance(Number(e.target.value))}
            >
              <option value={5}>5 · 核心</option>
              <option value={4}>4 · 重点</option>
              <option value={3}>3 · 常规</option>
              <option value={2}>2 · 次要</option>
              <option value={1}>1 · 参考</option>
            </select>
          </div>
          <div className="noo-field">
            <label>状态</label>
            <select className="noo-select" value={entStatus} onChange={(e) => setEntStatus(e.target.value)}>
              <option value="active">活跃</option>
              <option value="watch">关注</option>
              <option value="blocked">风险</option>
              <option value="done">已闭环</option>
              <option value="archived">归档</option>
            </select>
          </div>
        </div>
        <div style={{ display: 'grid', gridTemplateColumns: '1fr 1fr', gap: 10 }}>
          <div className="noo-field">
            <label>关联星序项目名（可选）</label>
            <input
              className="noo-input"
              placeholder="例如：可信空间 / stock"
              value={entProject}
              onChange={(e) => setEntProject(e.target.value)}
            />
          </div>
          <div className="noo-field">
            <label>标签（逗号分隔）</label>
            <input
              className="noo-input"
              placeholder="例如：核心班子, 建设期"
              value={entTags}
              onChange={(e) => setEntTags(e.target.value)}
            />
          </div>
        </div>
        <div className="noo-field">
          <label>关联路径（每行一条：目录、代码仓或链接）</label>
          <textarea
            className="noo-mirror-textarea"
            style={{ minHeight: 62, fontFamily: 'var(--astr-session-mono-font, monospace)', fontSize: 12 }}
            placeholder={'P:\\OneDrive\\工作资料\\项目目录\n/home/luwei/workspace/repo'}
            value={entPaths}
            onChange={(e) => setEntPaths(e.target.value)}
          />
        </div>
        <div className="noo-field">
          <label>结构化属性（每行「键: 值」）</label>
          <textarea
            className="noo-mirror-textarea"
            style={{ minHeight: 62, fontSize: 12 }}
            placeholder={'承建厂商: 滴普科技\n运行状态: 在产二开'}
            value={entAttrs}
            onChange={(e) => setEntAttrs(e.target.value)}
          />
        </div>
        <label style={{ display: 'flex', alignItems: 'center', gap: 8, fontSize: 12.5, color: 'var(--noo-ink-muted)', cursor: 'pointer', marginTop: 4 }}>
          <input type="checkbox" checked={entIsSelf} onChange={(e) => setEntIsSelf(e.target.checked)} />
          设为核心主节点
        </label>
        <div style={{ display: 'flex', justifyContent: 'flex-end', gap: 8, marginTop: 16 }}>
          <button type="button" className="noo-btn" onClick={() => setEntityModalOpen(false)}>
            取消
          </button>
          <button
            type="button"
            className="noo-btn noo-btn-primary"
            disabled={!entName.trim() || upsertEntityMutation.isPending}
            onClick={() => upsertEntityMutation.mutate()}
          >
            保存节点
          </button>
        </div>
      </Modal>

      {/* Modal: Edit Owner Profile */}
      <Modal
        opened={identityModalOpen}
        onClose={() => setIdentityModalOpen(false)}
        title="编辑个人画像"
        centered
      >
        <div className="noo-field">
          <label>称呼</label>
          <input className="noo-input" value={idOwnerName} onChange={(e) => setIdOwnerName(e.target.value)} />
        </div>
        <div className="noo-field">
          <label>角色定位</label>
          <input
            className="noo-input"
            placeholder="例如：中后台架构小组长"
            value={idTagline}
            onChange={(e) => setIdTagline(e.target.value)}
          />
        </div>
        <div className="noo-field">
          <label>表达风格</label>
          <input
            className="noo-input"
            placeholder="例如：结论先行、务实直接、重架构与安全"
            value={idVoice}
            onChange={(e) => setIdVoice(e.target.value)}
          />
        </div>
        <div className="noo-field">
          <label>核心关注点（逗号分隔）</label>
          <input
            className="noo-input"
            placeholder="结论先行，重架构与安全，务实推进"
            value={idValues}
            onChange={(e) => setIdValues(e.target.value)}
          />
        </div>
        <div className="noo-field">
          <label>个人简介（可选）</label>
          <textarea
            className="noo-mirror-textarea"
            style={{ minHeight: 72 }}
            value={idBio}
            onChange={(e) => setIdBio(e.target.value)}
          />
        </div>
        <div style={{ display: 'flex', justifyContent: 'flex-end', gap: 8, marginTop: 14 }}>
          <button type="button" className="noo-btn" onClick={() => setIdentityModalOpen(false)}>
            取消
          </button>
          <button
            type="button"
            className="noo-btn noo-btn-primary"
            disabled={!idOwnerName.trim() || saveIdentityMutation.isPending}
            onClick={() => saveIdentityMutation.mutate()}
          >
            保存画像
          </button>
        </div>
      </Modal>

      {/* Modal: Preview Auto-Injected Context */}
      <Modal
        opened={capsuleModalOpen}
        onClose={() => setCapsuleModalOpen(false)}
        title={`上下文预览 · ${capsulePreview?.realm_name || '全景'}`}
        size="lg"
        centered
      >
        <div style={{ fontSize: 12.5, color: 'var(--noo-ink-muted)', marginBottom: 10 }}>
          在该领域发起会话或生成纪要时，将按域隔离自动注入以下摘要（共{' '}
          {capsulePreview?.char_count || 0} 字）：
        </div>
        <pre className="noo-capsule-pre">
          {capsulePreview?.text || '当前域暂无足够的原则或节点，添加后将自动生成。'}
        </pre>
        <div style={{ display: 'flex', justifyContent: 'flex-end', gap: 8, marginTop: 14 }}>
          <button
            type="button"
            className="noo-btn"
            disabled={!capsulePreview?.text}
            onClick={() => {
              if (capsulePreview?.text) {
                void navigator.clipboard?.writeText(capsulePreview.text)
                notifications.show({ title: '上下文已复制', message: '可直接粘贴到任意对话中', color: 'teal' })
              }
            }}
          >
            <IconCopy size={14} />
            复制文本
          </button>
          <button type="button" className="noo-btn noo-btn-primary" onClick={() => setCapsuleModalOpen(false)}>
            关闭
          </button>
        </div>
      </Modal>

      {/* Modal: Noosphere Avatar Settings */}
      <Modal
        opened={avatarPluginEnabled && avatarModalOpen}
        onClose={() => setAvatarModalOpen(false)}
        title="识海化身设置"
        size="lg"
        centered
      >
        {(() => {
          const cState = conciergeQuery.data
          const cfg = cState?.settings
          return (
            <div style={{ display: 'flex', flexDirection: 'column', gap: 14 }}>
              <div
                style={{
                  display: 'flex',
                  alignItems: 'center',
                  justifyContent: 'space-between',
                  flexWrap: 'wrap',
                  gap: 10,
                  padding: '12px 14px',
                  borderRadius: 12,
                  border: '1px solid var(--noo-hairline)',
                  background: 'var(--noo-surface-subtle)',
                }}
              >
                <div style={{ flex: '1 1 280px', minWidth: 0 }}>
                  <div style={{ fontSize: 13, fontWeight: 700, color: 'var(--noo-ink)' }}>
                    桌面全屏语音球
                  </div>
                  <div style={{ fontSize: 12, color: 'var(--noo-ink-muted)', marginTop: 3, lineHeight: 1.5 }}>
                    默认静默收起；可点右侧按钮、托盘菜单或按蓝牙语音遥控器唤出，按 <code>ESC</code> 收起。
                  </div>
                </div>
                {hasDesktopAvatar && (
                  <button
                    type="button"
                    className="noo-btn noo-btn-primary"
                    onClick={async () => {
                      try {
                        const visible = await desktopAvatarBridge?.toggleNoosphereAvatar?.()
                        setDesktopAvatarOpen(Boolean(visible))
                        notifications.show({
                          title: visible ? '已开启桌面语音球' : '已收起桌面语音球',
                          message: visible
                            ? '按 ESC 或点击右上角随时收起'
                            : '可随时在顶栏、系统托盘或遥控器再次唤出',
                          color: 'teal',
                        })
                      } catch (err) {
                        notifications.show({ title: '切换语音球失败', message: String(err), color: 'red' })
                      }
                    }}
                  >
                    <IconSparkles size={15} />
                    {desktopAvatarOpen ? '收起语音球' : '开启语音球'}
                  </button>
                )}
              </div>

              {/* Persistent Bound Project & Agent (Special Sticky-Session Steward Bot) */}
              <div
                style={{
                  padding: '12px 14px',
                  borderRadius: 12,
                  border: '1px solid var(--noo-hairline)',
                  background: 'var(--noo-surface-subtle)',
                  display: 'flex',
                  flexDirection: 'column',
                  gap: 10,
                }}
              >
                <div style={{ display: 'flex', alignItems: 'center', justifyContent: 'space-between', gap: 8, flexWrap: 'wrap' }}>
                  <div>
                    <div style={{ fontSize: 13, fontWeight: 700 }}>
                      绑定专属项目与执行体（常驻续聊模式）
                    </div>
                    <div style={{ fontSize: 11.5, color: 'var(--noo-ink-muted)', marginTop: 2 }}>
                      绑定后类似专属 Bot，由工作区内的 <code>AGENTS.md</code> 原生驱动（不向消息硬塞隐藏文本），且每次语音/文字对话都在<strong>同一会话续聊</strong>，直接说「开启新会话」或点下方按钮才轮转新会话。
                    </div>
                  </div>
                  {cState?.bound_mode && (
                    <div style={{ display: 'flex', gap: 6 }}>
                      {cState.steward_session_key && (
                        <button
                          type="button"
                          className="noo-btn"
                          onClick={() => {
                            setAvatarModalOpen(false)
                            handleOpenSession(cState.steward_session_key!)
                          }}
                        >
                          查看常驻对话
                        </button>
                      )}
                      <button
                        type="button"
                        className="noo-btn noo-btn-primary"
                        disabled={newConciergeSessionMutation.isPending}
                        onClick={() => newConciergeSessionMutation.mutate(undefined)}
                      >
                        开启新会话
                      </button>
                    </div>
                  )}
                </div>

                <div style={{ display: 'grid', gridTemplateColumns: '1fr 1fr auto', gap: 8, alignItems: 'center' }}>
                  <select
                    className="noo-select"
                    aria-label="绑定化身项目"
                    value={bindProjectKey}
                    onChange={(e) => setBindProjectKey(e.target.value)}
                  >
                    <option value="">不绑定（使用轻量识海调度）</option>
                    {(conciergeTargetsQuery.data?.projects || []).map((p) => (
                      <option key={p.key} value={p.key}>
                        {p.workspace ? `${p.name} (${p.workspace})` : p.name}
                      </option>
                    ))}
                  </select>
                  <select
                    className="noo-select"
                    aria-label="绑定化身执行体"
                    value={bindAgentId}
                    onChange={(e) => setBindAgentId(e.target.value)}
                  >
                    <option value="">自动选择默认执行体</option>
                    {(conciergeTargetsQuery.data?.agents || []).map((a) => (
                      <option key={a.id} value={a.id}>
                        {a.name} ({a.kind})
                      </option>
                    ))}
                  </select>
                  <button
                    type="button"
                    className="noo-btn noo-btn-primary"
                    disabled={updateConciergeMutation.isPending}
                    onClick={() => {
                      const proj = (conciergeTargetsQuery.data?.projects || []).find((p) => p.key === bindProjectKey)
                      updateConciergeMutation.mutate(
                        {
                          bound_project_key: bindProjectKey,
                          bound_project_name: proj?.name || '',
                          bound_workspace: proj?.workspace || '',
                          bound_connection_id: proj?.connection_id || '',
                          bound_agent_id: bindAgentId,
                        },
                        {
                          onSuccess: () => {
                            void queryClient.invalidateQueries({ queryKey: ['astrorder', 'concierge', 'agents-md'] })
                            notifications.show({
                              title: bindProjectKey ? '已绑定常驻化身项目' : '已切回轻量识海模式',
                              message: bindProjectKey
                                ? `后续与化身对话将由「${proj?.name || bindProjectKey}」的 AGENTS.md 驱动并在常驻会话中续聊`
                                : '已解绑常驻项目',
                              color: 'teal',
                            })
                          },
                        },
                      )
                    }}
                  >
                    保存绑定
                  </button>
                </div>

                {cState?.bound_mode && (
                  <div
                    style={{
                      display: 'flex',
                      alignItems: 'center',
                      justifyContent: 'space-between',
                      gap: 8,
                      flexWrap: 'wrap',
                      paddingTop: 6,
                      borderTop: '1px dashed var(--noo-hairline)',
                      fontSize: 12,
                    }}
                  >
                    <div style={{ color: 'var(--noo-ink-muted)' }}>
                      工作区 <code>AGENTS.md</code>：
                      {conciergeAgentsMDQuery.isLoading ? (
                        '检查中…'
                      ) : conciergeAgentsMDQuery.data?.exists ? (
                        conciergeAgentsMDQuery.data.has_noosphere_section ? (
                          <strong style={{ color: 'var(--noo-teal)' }}>已就绪（含识海调用约定）</strong>
                        ) : (
                          <strong style={{ color: 'var(--noo-cobalt)' }}>已存在（可按需追加识海调用章节）</strong>
                        )
                      ) : (
                        <strong style={{ color: 'var(--noo-orange)' }}>尚未创建</strong>
                      )}
                    </div>
                    <div style={{ display: 'flex', gap: 6, flexWrap: 'wrap' }}>
                      {conciergeAgentsMDQuery.data?.exists && !conciergeAgentsMDQuery.data.has_noosphere_section && (
                        <button
                          type="button"
                          className="noo-btn"
                          disabled={saveAgentsMDMutation.isPending}
                          onClick={() => saveAgentsMDMutation.mutate({ mode: 'append_noosphere' })}
                        >
                          追加识海调用指引
                        </button>
                      )}
                      {!conciergeAgentsMDQuery.data?.exists && conciergeAgentsMDQuery.data?.bound && (
                        <button
                          type="button"
                          className="noo-btn"
                          disabled={saveAgentsMDMutation.isPending}
                          onClick={() => saveAgentsMDMutation.mutate({ mode: 'init' })}
                        >
                          生成默认 AGENTS.md
                        </button>
                      )}
                      <button
                        type="button"
                        className="noo-btn"
                        disabled={!conciergeAgentsMDQuery.data?.bound}
                        onClick={() => {
                          const doc = conciergeAgentsMDQuery.data
                          setAgentsMDDraft(doc?.exists ? doc.content : doc?.default_template || '')
                          setAgentsMDOpen(true)
                        }}
                      >
                        查看 / 编辑 AGENTS.md
                      </button>
                    </div>
                  </div>
                )}

                {cState?.steward_session_key && (
                  <div style={{ fontSize: 11.5, color: 'var(--noo-ink-muted)' }}>
                    当前常驻会话：<code>{cState.steward_session_title || cState.steward_session_key}</code>
                    {cState.steward_busy ? '（正在思考回复…）' : '（续聊就绪）'}
                  </div>
                )}
              </div>

              <div style={{ display: 'flex', flexWrap: 'wrap', gap: 8, alignItems: 'center' }}>
                <span style={{ fontSize: 12.5, fontWeight: 600, color: 'var(--noo-ink)' }}>语音播报策略：</span>
                {(
                  [
                    ['remote_voice_only', '遥控器回声（推荐）'],
                    ['always', '全程语音播报'],
                    ['muted', '静音'],
                  ] as const
                ).map(([val, label]) => (
                  <button
                    key={val}
                    type="button"
                    className={`noo-btn${(cfg?.voice_policy || 'remote_voice_only') === val ? ' noo-btn-primary' : ''}`}
                    onClick={() => updateConciergeMutation.mutate({ voice_policy: val })}
                  >
                    {label}
                  </button>
                ))}
              </div>

              <div
                style={{
                  display: 'flex',
                  alignItems: 'center',
                  justifyContent: 'space-between',
                  gap: 10,
                  flexWrap: 'wrap',
                  padding: '10px 12px',
                  borderRadius: 10,
                  border: '1px solid var(--noo-hairline)',
                  background: 'var(--noo-surface-subtle)',
                }}
              >
                <div style={{ fontSize: 12, color: 'var(--noo-ink-muted)', flex: '1 1 200px' }}>
                  <strong style={{ color: 'var(--noo-ink)' }}>语音合成引擎</strong>：
                  {ttsConfigQuery.data?.effective_engine === 'cloud'
                    ? `云端神经语音（${ttsConfigQuery.data.cloud_model || 'tts-1'}${ttsConfigQuery.data.cloud_voice ? ` · ${ttsConfigQuery.data.cloud_voice}` : ''}）`
                    : ttsConfigQuery.data?.effective_engine === 'local'
                      ? `本机离线神经语音（${ttsConfigQuery.data.local_plugin?.model || 'Kokoro v1.1-zh'}）`
                      : '系统兜底语音（建议在插件管理启用本机 Kokoro 或配置云端 TTS）'}
                </div>
                <div style={{ display: 'flex', alignItems: 'center', gap: 6, flexWrap: 'wrap' }}>
                  <select
                    className="noo-select"
                    style={{ width: 'auto', minWidth: 110 }}
                    aria-label="识海播报音色"
                    value={cfg?.tts_voice || 'auto'}
                    onChange={(e) => updateConciergeMutation.mutate({ tts_voice: e.target.value })}
                  >
                    <option value="auto">跟随全局音色</option>
                    <option value="female">女声</option>
                    <option value="male">男声</option>
                    {(ttsConfigQuery.data?.local_voices || []).map((v) => (
                      <option key={v.id} value={v.id}>
                        本地 · {v.name}
                      </option>
                    ))}
                  </select>
                  <select
                    className="noo-select"
                    style={{ width: 'auto', minWidth: 86 }}
                    aria-label="识海播报语速"
                    value={String(cfg?.tts_rate || 1.05)}
                    onChange={(e) => updateConciergeMutation.mutate({ tts_rate: Number(e.target.value) || 1.05 })}
                  >
                    <option value="0.9">0.9x</option>
                    <option value="1">1.0x</option>
                    <option value="1.05">1.05x</option>
                    <option value="1.15">1.15x</option>
                    <option value="1.25">1.25x</option>
                  </select>
                  <button
                    type="button"
                    className="noo-btn"
                    onClick={() => {
                      if (ttsPreviewing) {
                        sharedTTSPlayer.stop()
                        setTtsPreviewing(false)
                        return
                      }
                      setTtsPreviewing(true)
                      void sharedTTSPlayer.speak('你好，我是星序识海化身，当前语音清晰自然。', {
                        voice: cfg?.tts_voice || 'auto',
                        rate: Number(cfg?.tts_rate || 1.05),
                        fallbackToBrowser: false,
                        onError: (err) => notifications.show({ color: 'red', message: err.message }),
                        onEnd: () => setTtsPreviewing(false),
                      })
                    }}
                  >
                    {ttsPreviewing ? '停止试听' : '试听'}
                  </button>
                  <button
                    type="button"
                    className="noo-btn"
                    onClick={() => {
                      setAvatarModalOpen(false)
                      navigate('/plugins')
                    }}
                  >
                    引擎设置
                  </button>
                </div>
              </div>

              <div style={{ display: 'flex', flexWrap: 'wrap', gap: 12, fontSize: 12.5 }}>
                <label style={{ display: 'inline-flex', alignItems: 'center', gap: 6, cursor: 'pointer' }}>
                  <input
                    type="checkbox"
                    checked={cfg?.l1_auto_execute ?? true}
                    onChange={(e) => updateConciergeMutation.mutate({ l1_auto_execute: e.target.checked })}
                  />
                  L1 自动代办（巡检/待办/记忆）
                </label>
                <label style={{ display: 'inline-flex', alignItems: 'center', gap: 6, cursor: 'pointer' }}>
                  <input
                    type="checkbox"
                    checked={cfg?.l2_auto_draft ?? true}
                    onChange={(e) => updateConciergeMutation.mutate({ l2_auto_draft: e.target.checked })}
                  />
                  L2 自动拟稿（分析与草拟）
                </label>
                <label style={{ display: 'inline-flex', alignItems: 'center', gap: 6, cursor: 'pointer' }}>
                  <input
                    type="checkbox"
                    checked={cfg?.route_remote_to_concierge ?? true}
                    onChange={(e) => updateConciergeMutation.mutate({ route_remote_to_concierge: e.target.checked })}
                  />
                  蓝牙语音遥控器直连化身
                </label>
                <label style={{ display: 'inline-flex', alignItems: 'center', gap: 6, cursor: 'pointer' }}>
                  <input
                    type="checkbox"
                    checked={cfg?.voiceprint_gate_enabled ?? true}
                    onChange={(e) => updateConciergeMutation.mutate({ voiceprint_gate_enabled: e.target.checked })}
                  />
                  仅识别本人声纹（复用会议声纹库）
                </label>
              </div>

              {(cfg?.voiceprint_gate_enabled ?? true) && (
                <div
                  style={{
                    display: 'flex',
                    alignItems: 'center',
                    justifyContent: 'space-between',
                    gap: 10,
                    flexWrap: 'wrap',
                    padding: '10px 12px',
                    borderRadius: 10,
                    border: '1px solid var(--noo-hairline)',
                    background: 'var(--noo-surface-subtle)',
                  }}
                >
                  <div style={{ fontSize: 12, color: 'var(--noo-ink-muted)', flex: '1 1 200px' }}>
                    <strong style={{ color: 'var(--noo-ink)' }}>本人声纹过滤</strong>：
                    {voiceprintPluginQuery.data?.state === 'ready'
                      ? `引擎就绪 · 已录入 ${speakerProfilesQuery.data?.items?.length || voiceprintPluginQuery.data.profile_count || 0} 条声纹`
                      : '请在会议设置中启用本地声纹识别并录入你的声纹'}
                  </div>
                  <select
                    className="noo-select"
                    style={{ width: 'auto', minWidth: 180 }}
                    aria-label="选择本人声纹"
                    value={cfg?.owner_voiceprint_id || ''}
                    onChange={(e) => {
                      const id = e.target.value
                      const found = (speakerProfilesQuery.data?.items || []).find((p) => p.id === id)
                      updateConciergeMutation.mutate({
                        owner_voiceprint_id: id,
                        owner_voiceprint_name: found?.name || '',
                      })
                    }}
                  >
                    <option value="">自动匹配本人声纹（默认）</option>
                    {(speakerProfilesQuery.data?.items || []).map((sp) => (
                      <option key={sp.id} value={sp.id}>
                        {sp.name}（{sp.sample_count} 份样本）
                      </option>
                    ))}
                  </select>
                </div>
              )}

              <form
                style={{ display: 'flex', gap: 8 }}
                onSubmit={(e) => {
                  e.preventDefault()
                  if (conciergeCommand.trim()) sendConciergeMutation.mutate(conciergeCommand.trim())
                }}
              >
                <input
                  className="noo-input"
                  style={{ flex: 1 }}
                  value={conciergeCommand}
                  onChange={(e) => setConciergeCommand(e.target.value)}
                  placeholder="直接向识海化身下达指令（支持跨工作/投资域一句话多任务分发）…"
                />
                <button
                  type="submit"
                  className="noo-btn noo-btn-primary"
                  disabled={!conciergeCommand.trim() || sendConciergeMutation.isPending}
                >
                  {sendConciergeMutation.isPending ? '调度中…' : '下达指令'}
                </button>
              </form>

              {cState?.last_reply?.text && (
                <div style={{ padding: '10px 12px', borderRadius: 10, background: 'var(--noo-surface-alt)', fontSize: 13 }}>
                  <div style={{ fontSize: 11.5, color: 'var(--noo-ink-muted)', marginBottom: 4 }}>最新化身回应</div>
                  <div>{cState.last_reply.text}</div>
                </div>
              )}

              {(cState?.pending_decisions?.length || 0) > 0 && (
                <div style={{ display: 'flex', flexDirection: 'column', gap: 8 }}>
                  <div style={{ fontSize: 12, fontWeight: 700, color: '#d97706' }}>
                    待确认事项（{cState?.pending_decisions.length}）
                  </div>
                  {cState?.pending_decisions.map((dec) => (
                    <div
                      key={dec.id}
                      style={{
                        padding: '10px 12px',
                        borderRadius: 10,
                        border: '1px solid rgba(217, 119, 6, 0.35)',
                        background: 'var(--noo-surface-alt)',
                      }}
                    >
                      <div style={{ fontWeight: 600, fontSize: 13 }}>{dec.title}</div>
                      <div style={{ fontSize: 12, color: 'var(--noo-ink-muted)', margin: '4px 0 8px' }}>{dec.summary}</div>
                      <div style={{ display: 'flex', gap: 8 }}>
                        <button
                          type="button"
                          className="noo-btn noo-btn-primary"
                          onClick={() => resolveConciergeDecisionMutation.mutate({ decision_id: dec.id, action: 'approve' })}
                        >
                          ✓ 批准
                        </button>
                        <button
                          type="button"
                          className="noo-btn"
                          onClick={() => resolveConciergeDecisionMutation.mutate({ decision_id: dec.id, action: 'reject' })}
                        >
                          ✕ 退回
                        </button>
                        <button
                          type="button"
                          className="noo-btn"
                          onClick={() => resolveConciergeDecisionMutation.mutate({ decision_id: dec.id, action: 'todo' })}
                        >
                          记待办
                        </button>
                      </div>
                    </div>
                  ))}
                </div>
              )}

              <div style={{ display: 'flex', flexDirection: 'column', gap: 6 }}>
                <div style={{ fontSize: 12, fontWeight: 600, color: 'var(--noo-ink-muted)' }}>
                  后台派发运转（运行中 {cState?.counts.active_jobs ?? 0} / 近期 {cState?.recent_jobs.length ?? 0}）
                </div>
                {[...(cState?.active_jobs || []), ...(cState?.recent_jobs || []).slice(0, 5)].map((job) => (
                  <button
                    key={job.id}
                    type="button"
                    className="noo-btn"
                    style={{ justifyContent: 'space-between', textAlign: 'left', padding: '8px 10px' }}
                    onClick={() => {
                      if (job.session_key) {
                        setAvatarModalOpen(false)
                        handleOpenSession(job.session_key)
                      }
                    }}
                  >
                    <span>
                      <strong>{job.title}</strong>
                      {job.realm_name ? ` · ${job.realm_name}` : ''}
                      {job.channel_tag ? ` · ${job.channel_tag}` : ''}
                      {job.brief_summary ? ` — ${job.brief_summary}` : ''}
                    </span>
                    <span style={{ fontSize: 11.5, opacity: 0.8 }}>{job.status}</span>
                  </button>
                ))}
              </div>
            </div>
          )
        })()}
      </Modal>

      {/* Modal: View / Edit Bound Steward Workspace AGENTS.md */}
      <Modal
        opened={agentsMDOpen}
        onClose={() => setAgentsMDOpen(false)}
        title={`化身规则 · ${conciergeAgentsMDQuery.data?.path || 'AGENTS.md'}`}
        size="xl"
        centered
      >
        <div style={{ fontSize: 12.5, color: 'var(--noo-ink-muted)', marginBottom: 10 }}>
          Agent 会自动加载工作区根目录的 <code>AGENTS.md</code> 驱动识海化身。
        </div>
        <textarea
          className="noo-input"
          rows={18}
          style={{ fontFamily: 'ui-monospace, Consolas, monospace', fontSize: 12.5, lineHeight: 1.55 }}
          value={agentsMDDraft}
          onChange={(e) => setAgentsMDDraft(e.target.value)}
        />
        <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center', gap: 8, marginTop: 12 }}>
          <button
            type="button"
            className="noo-btn"
            onClick={() => {
              const sec = conciergeAgentsMDQuery.data?.recommended_section || ''
              if (sec && !agentsMDDraft.includes('astrorder-agent mind')) {
                setAgentsMDDraft((cur) => (cur.trim() ? `${cur.trimEnd()}\n\n---\n\n${sec}\n` : `${sec}\n`))
              }
            }}
          >
            插入识海调用指引片段
          </button>
          <div style={{ display: 'flex', gap: 8 }}>
            <button type="button" className="noo-btn" onClick={() => setAgentsMDOpen(false)}>
              取消
            </button>
            <button
              type="button"
              className="noo-btn noo-btn-primary"
              disabled={saveAgentsMDMutation.isPending}
              onClick={() => {
                saveAgentsMDMutation.mutate(
                  { content: agentsMDDraft },
                  { onSuccess: () => setAgentsMDOpen(false) },
                )
              }}
            >
              {saveAgentsMDMutation.isPending ? '保存中…' : '保存 AGENTS.md'}
            </button>
          </div>
        </div>
      </Modal>
      {/* Modal: Schedule & Push Config */}
      <Modal
        opened={scheduleModalOpen}
        onClose={() => setScheduleModalOpen(false)}
        title="定时任务与推送"
        centered
      >
        <div className="noo-field">
          <label>
            <input
              type="checkbox"
              checked={scheduleDraft.enable_dreamer}
              onChange={(e) => setScheduleDraft({ ...scheduleDraft, enable_dreamer: e.target.checked })}
              style={{ marginRight: 6 }}
            />
            启用夜间整理（自动去重、补充脉络关联与原则校验）
          </label>
          <div style={{ display: 'flex', gap: 8, marginTop: 6 }}>
            <input
              type="number"
              min={0}
              max={23}
              className="noo-input"
              value={scheduleDraft.dream_hour}
              onChange={(e) => setScheduleDraft({ ...scheduleDraft, dream_hour: Number(e.target.value) })}
              aria-label="夜间整理小时"
            />
            <input
              type="number"
              min={0}
              max={59}
              className="noo-input"
              value={scheduleDraft.dream_minute}
              onChange={(e) => setScheduleDraft({ ...scheduleDraft, dream_minute: Number(e.target.value) })}
              aria-label="夜间整理分钟"
            />
          </div>
        </div>
        <div className="noo-field">
          <label>
            <input
              type="checkbox"
              checked={scheduleDraft.enable_briefings}
              onChange={(e) => setScheduleDraft({ ...scheduleDraft, enable_briefings: e.target.checked })}
              style={{ marginRight: 6 }}
            />
            启用每日晨间 / 晚间简报
          </label>
          <div style={{ display: 'grid', gridTemplateColumns: '1fr 1fr', gap: 8, marginTop: 6 }}>
            <div>
              <small style={{ color: 'var(--noo-ink-muted)' }}>晨间简报（时:分）</small>
              <div style={{ display: 'flex', gap: 6, marginTop: 4 }}>
                <input
                  type="number"
                  min={0}
                  max={23}
                  className="noo-input"
                  value={scheduleDraft.morning_hour}
                  onChange={(e) => setScheduleDraft({ ...scheduleDraft, morning_hour: Number(e.target.value) })}
                />
                <input
                  type="number"
                  min={0}
                  max={59}
                  className="noo-input"
                  value={scheduleDraft.morning_minute}
                  onChange={(e) => setScheduleDraft({ ...scheduleDraft, morning_minute: Number(e.target.value) })}
                />
              </div>
            </div>
            <div>
              <small style={{ color: 'var(--noo-ink-muted)' }}>日终复盘（时:分）</small>
              <div style={{ display: 'flex', gap: 6, marginTop: 4 }}>
                <input
                  type="number"
                  min={0}
                  max={23}
                  className="noo-input"
                  value={scheduleDraft.evening_hour}
                  onChange={(e) => setScheduleDraft({ ...scheduleDraft, evening_hour: Number(e.target.value) })}
                />
                <input
                  type="number"
                  min={0}
                  max={59}
                  className="noo-input"
                  value={scheduleDraft.evening_minute}
                  onChange={(e) => setScheduleDraft({ ...scheduleDraft, evening_minute: Number(e.target.value) })}
                />
              </div>
            </div>
          </div>
        </div>
        <div className="noo-field">
          <label>
            <input
              type="checkbox"
              checked={scheduleDraft.enable_sensory}
              onChange={(e) => setScheduleDraft({ ...scheduleDraft, enable_sensory: e.target.checked })}
              style={{ marginRight: 6 }}
            />
            启用自动预审（网页哨兵 OA 待审 / GitLab CI 失败 / 会话异常）
          </label>
        </div>
        <div className="noo-field" style={{ borderTop: '1px solid var(--noo-hairline-soft)', paddingTop: 12 }}>
          <label>
            <input
              type="checkbox"
              className="noo-switch-input"
              checked={Boolean(scheduleDraft.im_bridge_enabled)}
              onChange={(e) => setScheduleDraft({ ...scheduleDraft, im_bridge_enabled: e.target.checked })}
              style={{ marginRight: 6 }}
              {...({ switch: '' } as Record<string, unknown>)}
            />
            启用 IM 主动推送（简报与高危红线提醒推送至微信/钉钉）
          </label>
          {scheduleDraft.im_bridge_enabled && (
            <div style={{ display: 'flex', flexDirection: 'column', gap: 8, marginTop: 10, paddingLeft: 6 }}>
              <select
                className="noo-select"
                aria-label="IM 推送通道"
                value={scheduleDraft.im_bridge_channel || ''}
                onChange={(e) => setScheduleDraft({ ...scheduleDraft, im_bridge_channel: e.target.value })}
              >
                <option value="">自动路由已连接通道（推荐）</option>
                <option value="wechat">仅微信（iLink Bot）</option>
                <option value="dingtalk">仅钉钉</option>
                <option value="telegram">仅 Telegram</option>
              </select>
              <label style={{ fontSize: 12.5 }}>
                <input
                  type="checkbox"
                  checked={Boolean(scheduleDraft.im_push_briefings)}
                  onChange={(e) => setScheduleDraft({ ...scheduleDraft, im_push_briefings: e.target.checked })}
                  style={{ marginRight: 6 }}
                />
                晨间 / 晚间简报自动推送微信/钉钉
              </label>
              <label style={{ fontSize: 12.5 }}>
                <input
                  type="checkbox"
                  checked={scheduleDraft.im_push_l3 !== false}
                  onChange={(e) => setScheduleDraft({ ...scheduleDraft, im_push_l3: e.target.checked })}
                  style={{ marginRight: 6 }}
                />
                高危红线预审即时提醒
              </label>
            </div>
          )}
        </div>
        <div style={{ display: 'flex', justifyContent: 'flex-end', gap: 8, marginTop: 14 }}>
          <button type="button" className="noo-btn" onClick={() => setScheduleModalOpen(false)}>
            取消
          </button>
          <button
            type="button"
            className="noo-btn noo-btn-primary"
            disabled={saveScheduleMutation.isPending}
            onClick={() => saveScheduleMutation.mutate(scheduleDraft)}
          >
            保存配置
          </button>
        </div>
      </Modal>

      {/* Modal: Submit Pre-Flight Evaluation */}
      <Modal
        opened={preflightModalOpen}
        onClose={() => setPreflightModalOpen(false)}
        title="提交事项预审"
        centered
      >
        <div className="noo-field">
          <label>来源类型</label>
          <select
            className="noo-select"
            value={pfSource}
            onChange={(e) => setPfSource(e.target.value as 'oa_sentinel' | 'gitlab_ci' | 'manual')}
          >
            <option value="oa_sentinel">OA 审批（识海语义预审）</option>
            <option value="gitlab_ci">GitLab CI / 构建异常（自动诊断）</option>
            <option value="manual">通用事项预审</option>
          </select>
        </div>
        <div className="noo-field">
          <label>事项标题</label>
          <input
            className="noo-input"
            placeholder="例如：OA 审批 · 外部云盘接口放行申请"
            value={pfTitle}
            onChange={(e) => setPfTitle(e.target.value)}
          />
        </div>
        <div className="noo-field">
          <label>关键内容 / Diff 摘要</label>
          <textarea
            className="noo-textarea"
            rows={3}
            placeholder="粘贴审批要点或异常摘要，系统将自动比对底线与历史先例…"
            value={pfSummary}
            onChange={(e) => setPfSummary(e.target.value)}
          />
        </div>
        <div style={{ display: 'flex', justifyContent: 'flex-end', gap: 8, marginTop: 12 }}>
          <button type="button" className="noo-btn" onClick={() => setPreflightModalOpen(false)}>
            取消
          </button>
          <button
            type="button"
            className="noo-btn noo-btn-primary"
            disabled={!pfTitle.trim() || createPreFlightMutation.isPending}
            onClick={() => createPreFlightMutation.mutate()}
          >
            生成预审摘要
          </button>
        </div>
      </Modal>

      {/* Modal: Log New Decision */}
      <Modal
        opened={decisionModalOpen}
        onClose={() => setDecisionModalOpen(false)}
        title="记录决策并设置回访"
        centered
      >
        <div className="noo-field">
          <label>决策标题</label>
          <input
            className="noo-input"
            placeholder="例如：可信空间首期采用双专线物理隔离"
            value={decTitle}
            onChange={(e) => setDecTitle(e.target.value)}
          />
        </div>
        <div className="noo-field">
          <label>结论与依据</label>
          <textarea
            className="noo-textarea"
            rows={3}
            placeholder="写清结论与核心前提，便于到期回访复盘…"
            value={decVerdict}
            onChange={(e) => setDecVerdict(e.target.value)}
          />
        </div>
        <div className="noo-field">
          <label>回访周期</label>
          <select
            className="noo-select"
            value={decReviewDays}
            onChange={(e) => setDecReviewDays(Number(e.target.value))}
          >
            <option value={7}>7 天后回访</option>
            <option value={14}>14 天后回访（推荐）</option>
            <option value={30}>30 天后回访</option>
          </select>
        </div>
        <div style={{ display: 'flex', justifyContent: 'flex-end', gap: 8, marginTop: 12 }}>
          <button type="button" className="noo-btn" onClick={() => setDecisionModalOpen(false)}>
            取消
          </button>
          <button
            type="button"
            className="noo-btn noo-btn-primary"
            disabled={!decTitle.trim() || !decVerdict.trim() || createDecisionMutation.isPending}
            onClick={() =>
              createDecisionMutation.mutate({
                realm_id: activeRealmId || 'realm_work',
                title: decTitle.trim(),
                verdict: decVerdict.trim(),
                review_days: decReviewDays,
              })
            }
          >
            保存并设回访
          </button>
        </div>
      </Modal>
    </div>
  )
}
