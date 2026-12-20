import { Modal } from '@mantine/core'
import { notifications } from '@mantine/notifications'
import {
  IconCopy,
  IconFileText,
  IconPlus,
  IconSparkles,
} from '@tabler/icons-react'
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { useCallback, useEffect, useId, useMemo, useRef, useState } from 'react'
import { useNavigate, useSearchParams } from 'react-router-dom'
import { applyQueryParamPatch, type QueryParamPatch } from '../../hooks/useRouteQuerySync'
import {
  api,
  type NoosphereCaptureRequest,
  type NoosphereCapsuleResponse,
  type NoosphereConnectorInfo,
  type NoosphereCouncilRun,
  type NoosphereDominoResponse,
  type NoosphereEntity,
  type NoosphereGhostwriteRequest,
  type NoosphereGhostwriteResponse,
  type NoosphereGraphRAGResponse,
  type NoosphereKnowledgeItem,
  type NoosphereKnowledgeUpsertRequest,
  type NoosphereLaunchWarRoomRequest,
  type NoosphereMirrorResponse,
  type NoosphereOpenLoop,
  type NoospherePreFlightActRequest,
  type NoospherePreFlightPack,
  type NoosphereRealm,
  type NoosphereScheduleConfig,
  type NoosphereToolMount,
  type NoosphereVaultSnapshot,
} from '../../api/client'
import {
  usePluginSettingsStore,
  WORKSPACE_NOOSPHERE_AVATAR_PLUGIN_ID,
  WORKSPACE_NOOSPHERE_PLUGIN_ID,
} from '../plugins/pluginSettingsStore'
import { CodexChronicleSpace, type CodexViewMode } from './CodexChronicleSpace'
import { CouncilSpace, type CouncilSubMode } from './CouncilSpace'
import { OrreryConstellation } from './OrreryConstellation'
import { PulseSpace } from './PulseSpace'
import { RealmAgentsModal } from './RealmAgentsModal'
import { Mindstream } from './Mindstream'
import { SelfInbox } from './SelfInbox'
import { useDecisionLiveProgress } from './useDecisionLiveProgress'
import { realmAccentColor } from './constellationLayout'
import {
  ALL_ENTITY_KINDS,
  conciergeJobStatusLabel,
  getFirstWritableRealmId,
  getRealmBlueprint,
  resolveRealmKind,
} from './realmBlueprint'
import { sharedTTSPlayer } from '../../utils/ttsPlayer'
import './noosphere.css'

type NoosphereSpace = 'pulse' | 'council' | 'constellation' | 'codex' | 'flow'

const SPACES: Array<{ id: NoosphereSpace; label: string }> = [
  { id: 'pulse', label: '总览' },
  { id: 'flow', label: '分身' },
  { id: 'council', label: '推演' },
  { id: 'constellation', label: '脉络' },
  { id: 'codex', label: '准则' },
]

function isSpace(tab: string | null): tab is NoosphereSpace {
  return SPACES.some(space => space.id === tab)
}

function isCouncilSubMode(value: string | null): value is CouncilSubMode {
  return value === 'council' || value === 'ghostwrite' || value === 'decisions'
}

function isCodexViewMode(value: string | null): value is CodexViewMode {
  return value === 'all' || value === 'core' || value === 'knowledge'
}

type PulseLoopTab = 'owed_to_me' | 'my_commitments' | 'stalled_loops' | 'delegated_loops'

function isPulseLoopTab(value: string | null): value is PulseLoopTab {
  return (
    value === 'owed_to_me' ||
    value === 'my_commitments' ||
    value === 'stalled_loops' ||
    value === 'delegated_loops'
  )
}

function parseRealmParam(raw: string | null, defaultRealm: string): string {
  if (raw === null) return defaultRealm
  if (raw === 'all') return ''
  return raw
}

function serializeRealmParam(realmId: string, space: NoosphereSpace): string | null {
  if (space === 'flow') {
    return realmId || null
  }
  if (realmId === 'realm_work') return null
  return realmId === '' ? 'all' : realmId
}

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
  const [searchParams, setSearchParams] = useSearchParams()
  const queryClient = useQueryClient()
  const idPrefix = useId()
  const lastWrittenSearchRef = useRef<string | null>(null)

  const patchNoosphereParams = useCallback(
    (patch: QueryParamPatch) => {
      setSearchParams(
        (prev) => {
          const { next, changed } = applyQueryParamPatch(prev, patch)
          if (!changed) return prev
          lastWrittenSearchRef.current = next.toString()
          return next
        },
        { replace: true },
      )
    },
    [setSearchParams],
  )

  const initialTab = searchParams.get('tab')
  const initialEntityParam = searchParams.get('entity')
  const initialMemoryParam = searchParams.get('memory')
  const initialPrincipleParam = searchParams.get('principle')
  const initialDecisionParam = searchParams.get('decision')
  const initialDecisionFilterParam = searchParams.get('decisions')
  const initialMountParam = searchParams.get('mount')
  const initialCouncilParam = searchParams.get('council')
  const initialCodexParam = searchParams.get('codex')
  const initialLoopParam = searchParams.get('loops')
  const initialSpace: NoosphereSpace =
    isSpace(initialTab)
      ? initialTab
      : initialEntityParam
        ? 'constellation'
        : initialMemoryParam || initialPrincipleParam
          ? 'codex'
          : initialDecisionParam
            ? 'council'
            : 'pulse'
  const initialRealmParam = searchParams.get('realm') ?? searchParams.get('realm_id')
  const [activeRealmId, setActiveRealmId] = useState<string>(() =>
    parseRealmParam(initialRealmParam, initialSpace === 'flow' ? '' : 'realm_work'),
  )
  const [flowScopeRealm, setFlowScopeRealm] = useState<string>(() =>
    initialSpace === 'flow' ? parseRealmParam(initialRealmParam, '') : '',
  )
  const [activeSpace, setActiveSpace] = useState<NoosphereSpace>(initialSpace)
  const [selectedEntityId, setSelectedEntityId] = useState<string | null>(initialEntityParam)
  const [focusedMemoryId, setFocusedMemoryId] = useState<string | null>(initialMemoryParam)
  const [focusedPrincipleId, setFocusedPrincipleId] = useState<string | null>(initialPrincipleParam)
  const [focusedDecisionId, setFocusedDecisionId] = useState<string | null>(initialDecisionParam)
  const [focusedMountId, setFocusedMountId] = useState<string | null>(initialMountParam)
  const [codexView, setCodexView] = useState<CodexViewMode>(() =>
    isCodexViewMode(initialCodexParam) ? initialCodexParam : 'all',
  )
  const [pulseLoopTab, setPulseLoopTab] = useState<PulseLoopTab>(() =>
    isPulseLoopTab(initialLoopParam) ? initialLoopParam : 'owed_to_me',
  )
  const [requestedCouncilSubMode, setRequestedCouncilSubMode] = useState<CouncilSubMode | null>(
    isCouncilSubMode(initialCouncilParam)
      ? initialCouncilParam
      : initialDecisionParam && initialTab !== 'constellation'
        ? 'decisions'
        : null,
  )
  const [requestedDecisionFilter, setRequestedDecisionFilter] = useState<{
    filter: 'pending' | 'all'
    seq: number
  } | null>(
    initialDecisionFilterParam === 'all' || initialDecisionFilterParam === 'pending'
      ? { filter: initialDecisionFilterParam, seq: 1 }
      : null,
  )
  const resolvedDeepLinkEntityRef = useRef<string>('')

  useEffect(() => {
    const currentStr = searchParams.toString()
    if (lastWrittenSearchRef.current !== null && currentStr === lastWrittenSearchRef.current) {
      lastWrittenSearchRef.current = null
      return
    }
    const tab = searchParams.get('tab')
    if (isSpace(tab)) {
      setActiveSpace(tab)
    }
    const realmParam = searchParams.get('realm') ?? searchParams.get('realm_id')
    if (realmParam !== null || tab === 'flow') {
      setActiveRealmId(parseRealmParam(realmParam, ''))
    }
    if (tab === 'flow') {
      setFlowScopeRealm(parseRealmParam(realmParam, ''))
    }
    const entityParam = searchParams.get('entity')
    if (entityParam) {
      setSelectedEntityId(entityParam)
      if (!tab) setActiveSpace('constellation')
    }
    const memoryParam = searchParams.get('memory')
    if (memoryParam) {
      setFocusedMemoryId(memoryParam)
      if (!tab) setActiveSpace('codex')
    }
    const principleParam = searchParams.get('principle')
    if (principleParam) {
      setFocusedPrincipleId(principleParam)
      if (!tab) setActiveSpace('codex')
    }
    const decisionParam = searchParams.get('decision')
    if (decisionParam) {
      setFocusedDecisionId(decisionParam)
      if (tab === 'constellation') {
        setSelectedEntityId(null)
        setDecisionDrawerOpen(true)
      } else {
        setRequestedCouncilSubMode('decisions')
        if (!tab) setActiveSpace('council')
      }
    }
    const councilParam = searchParams.get('council')
    if (isCouncilSubMode(councilParam)) {
      setRequestedCouncilSubMode(councilParam)
    }
    const codexParam = searchParams.get('codex')
    if (isCodexViewMode(codexParam)) {
      setCodexView(codexParam)
    }
    const loopParam = searchParams.get('loops')
    if (isPulseLoopTab(loopParam)) {
      setPulseLoopTab(loopParam)
    }
    const mountParam = searchParams.get('mount')
    if (mountParam) {
      setFocusedMountId(mountParam)
      if (!tab) setActiveSpace('pulse')
    }
    const decisionsFilterParam = searchParams.get('decisions')
    if (decisionsFilterParam === 'all' || decisionsFilterParam === 'pending') {
      setRequestedDecisionFilter((prev) => ({
        filter: decisionsFilterParam,
        seq: (prev?.seq || 0) + 1,
      }))
      if (!tab) setActiveSpace('pulse')
    }
  }, [searchParams])
  const [mirrorPrompt, setMirrorPrompt] = useState('')
  const [mirrorResult, setMirrorResult] = useState<NoosphereMirrorResponse | null>(null)

  // V3 State: Council, Decision Journal, PreFlight, Schedule
  const [councilPrompt, setCouncilPrompt] = useState('')
  const [activeCouncilRun, setActiveCouncilRun] = useState<NoosphereCouncilRun | null>(null)
  const [decisionDrawerOpen, setDecisionDrawerOpen] = useState<boolean | null>(null)
  const [loopResolvingId, setLoopResolvingId] = useState<string | null>(null)
  const [preflightActingIds, setPreflightActingIds] = useState<Record<string, boolean>>({})
  const [optimisticDismissedIds, setOptimisticDismissedIds] = useState<Record<string, boolean>>({})
  const [preflightErrors, setPreflightErrors] = useState<Record<string, string>>({})
  const lastPreFlightReqRef = useRef<Record<string, NoospherePreFlightActRequest>>({})
  const preflightActingId = useMemo(
    () => Object.keys(preflightActingIds)[0] ?? null,
    [preflightActingIds],
  )
  const [connectorsRequested, setConnectorsRequested] = useState(false)
  const [savingMountId, setSavingMountId] = useState<string | null>(null)
  const [deletingMountId, setDeletingMountId] = useState<string | null>(null)
  const [lightboxImage, setLightboxImage] = useState<string | null>(null)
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
  const [preflightModalOpen, setPreflightModalOpen] = useState(false)
  const [pfTitle, setPfTitle] = useState('')
  const [pfSummary, setPfSummary] = useState('')
  const [pfSource, setPfSource] = useState<'oa_sentinel' | 'gitlab_ci' | 'manual'>('oa_sentinel')
  const [pfRealmId, setPfRealmId] = useState('realm_work')
  const [decisionModalOpen, setDecisionModalOpen] = useState(false)
  const [decTitle, setDecTitle] = useState('')
  const [decVerdict, setDecVerdict] = useState('')
  const [decReviewDays, setDecReviewDays] = useState(14)
  const [decRealmId, setDecRealmId] = useState('realm_work')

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
  const [entRealmId, setEntRealmId] = useState('realm_work')
  const [entAliases, setEntAliases] = useState('')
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
  const [liveDuplexKeyDraft, setLiveDuplexKeyDraft] = useState('')
  const [desktopAvatarOpen, setDesktopAvatarOpen] = useState<boolean | null>(null)
  const [bindProjectKey, setBindProjectKey] = useState('')
  const [bindAgentId, setBindAgentId] = useState('')
  const [realmAgentsModalOpen, setRealmAgentsModalOpen] = useState(false)
  const [realmAgentsInitialId, setRealmAgentsInitialId] = useState<string | undefined>(undefined)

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

  const liveDuplexStatusQuery = useQuery({
    queryKey: ['astrorder', 'live', 'duplex-status'],
    queryFn: () => api.getLiveDuplexStatus(),
    enabled: avatarPluginEnabled && avatarModalOpen,
    staleTime: 15_000,
  })
  const [ttsPreviewing, setTtsPreviewing] = useState(false)

  const handleSwitchRealm = useCallback((nextRealmId: string) => {
    setActiveRealmId(nextRealmId)
    setSelectedEntityId(null)
    setMirrorResult(null)
    setMirrorPrompt('')
    setActiveCouncilRun(null)
    setCouncilPrompt('')
    setGhostwriteResult(null)
    setDominoResult(null)
    setGraphRAGResult(null)
    setDecisionDrawerOpen(false)
    setFocusedMemoryId(null)
    setFocusedPrincipleId(null)
    setFocusedDecisionId(null)
    patchNoosphereParams({
      realm: serializeRealmParam(nextRealmId, activeSpace),
      realm_id: null,
      entity: null,
      memory: null,
      principle: null,
      decision: null,
    })
  }, [activeSpace, patchNoosphereParams])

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
      void queryClient.invalidateQueries({ queryKey: ['astrorder', 'live', 'duplex-status'] })
    },
    onError: (err: Error) => {
      notifications.show({ title: '更新识海助手配置失败', message: err.message, color: 'red' })
    },
  })

  const newConciergeSessionMutation = useMutation({
    mutationFn: (prompt?: string) =>
      api.newConciergeSession({
        prompt: prompt || '',
        source: 'text',
        realm_id: activeRealmId || undefined,
      }),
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
      notifications.show({ title: '识海助手已响应', message: res.spoken_reply, color: 'teal' })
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
    flow: null,
    council: null,
    constellation: null,
    codex: null,
  })
  const panelRefs = useRef<Record<NoosphereSpace, HTMLDivElement | null>>({
    pulse: null,
    flow: null,
    council: null,
    constellation: null,
    codex: null,
  })

  const overviewQuery = useQuery({
    queryKey: ['astrorder', 'noosphere', activeRealmId],
    queryFn: () => api.getNoosphereOverview(activeRealmId || undefined),
    staleTime: 8_000,
  })

  const realms = useMemo(() => {
    const raw = overviewQuery.data?.realms || []
    if (raw.length < 2) return raw
    const invest = raw.find((r) => r.id === 'realm_invest')
    const life = raw.find((r) => r.id === 'realm_life')
    if (invest && life && invest.sort_order === 2 && life.sort_order === 3) {
      return [...raw].sort((a, b) => {
        const oa = a.id === 'realm_life' ? 2 : a.id === 'realm_invest' ? 3 : a.sort_order
        const ob = b.id === 'realm_life' ? 2 : b.id === 'realm_invest' ? 3 : b.sort_order
        return oa - ob
      })
    }
    return raw
  }, [overviewQuery.data?.realms])
  const activeRealmObj = useMemo(
    () => (activeRealmId ? realms.find((r) => r.id === activeRealmId) || null : null),
    [activeRealmId, realms],
  )
  const activeRealmKind = useMemo(
    () => resolveRealmKind(activeRealmObj, activeRealmId),
    [activeRealmId, activeRealmObj],
  )
  const activeBlueprint = useMemo(
    () => getRealmBlueprint(activeRealmKind, activeRealmObj?.name),
    [activeRealmKind, activeRealmObj?.name],
  )
  const defaultWriteRealmId = useMemo(
    () => getFirstWritableRealmId(realms, activeRealmId),
    [activeRealmId, realms],
  )

  const scheduleRadarQuery = useQuery({
    queryKey: ['astrorder', 'noosphere', 'schedule-radar', activeRealmId],
    queryFn: () =>
      typeof api.getNoosphereScheduleRadar === 'function'
        ? api.getNoosphereScheduleRadar(activeRealmId || undefined, 14)
        : Promise.resolve({ ok: true, days: 14, items: [], generated_at: '' }),
    staleTime: 20_000,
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

  const isWorkRealm = activeRealmKind === 'work'
  const isWorkOrPanoramic = activeRealmKind === 'work' || activeRealmKind === 'panoramic'

  const preflightQuery = useQuery({
    queryKey: ['astrorder', 'noosphere', 'preflight', activeRealmId || 'all'],
    queryFn: async () => {
      try {
        return await api.getNoospherePreFlight(activeRealmId || undefined, 'all', 40)
      } catch {
        return { ok: true, items: [] as NoospherePreFlightPack[], total: 0 }
      }
    },
    staleTime: 10_000,
  })

  const preflightItems = useMemo(
    () => preflightQuery.data?.items || overviewQuery.data?.preflight_packs || [],
    [overviewQuery.data?.preflight_packs, preflightQuery.data?.items],
  )
  const {
    liveProgressByTicketId: preflightLiveProgress,
    getLiveProgress: getPreFlightLiveProgress,
    clearLiveProgress: clearPreFlightLiveProgress,
  } = useDecisionLiveProgress(preflightItems)

  const mountsQuery = useQuery({
    queryKey: ['astrorder', 'noosphere', 'mounts', activeRealmId || 'all'],
    queryFn: async () => {
      if (typeof api.listNoosphereToolMounts !== 'function') {
        return { ok: true, items: [] as NoosphereToolMount[], total: 0 }
      }
      try {
        return await api.listNoosphereToolMounts(activeRealmId || undefined)
      } catch {
        return { ok: true, items: [] as NoosphereToolMount[], total: 0 }
      }
    },
    staleTime: 15_000,
  })

  const connectorsQuery = useQuery({
    queryKey: ['astrorder', 'noosphere', 'connectors'],
    queryFn: async () => {
      if (typeof api.getNoosphereConnectors !== 'function') {
        return { ok: true, connectors: [] as NoosphereConnectorInfo[], items: [] as NoosphereConnectorInfo[], total: 0 }
      }
      try {
        return await api.getNoosphereConnectors()
      } catch {
        return { ok: true, connectors: [] as NoosphereConnectorInfo[], items: [] as NoosphereConnectorInfo[], total: 0 }
      }
    },
    enabled: connectorsRequested,
    staleTime: 30_000,
    retry: false,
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

  // V4 Engine Queries & Tool Mount Mutations
  const warRoomQuery = useQuery({
    queryKey: ['astrorder', 'noosphere', 'warroom', activeRealmId],
    queryFn: () => api.getNoosphereWarRoomMissions(activeRealmId || undefined),
    staleTime: 20_000,
  })

  const sayDoGapQuery = useQuery({
    queryKey: ['astrorder', 'noosphere', 'saydo', activeRealmId],
    queryFn: () => api.getNoosphereSayDoGap(activeRealmId || undefined, 14),
    enabled: isWorkRealm,
    staleTime: 60_000,
  })

  const styleDNAQuery = useQuery({
    queryKey: ['astrorder', 'noosphere', 'style-dna', activeRealmId],
    queryFn: () => api.getNoosphereStyleDNA(activeRealmId || undefined),
    staleTime: 60_000,
  })

  const knowledgeQuery = useQuery({
    queryKey: ['astrorder', 'noosphere', 'knowledge', activeRealmId || 'all'],
    queryFn: async () => {
      if (typeof api.listNoosphereKnowledge !== 'function') {
        return { ok: true, items: [] as NoosphereKnowledgeItem[], total: 0 }
      }
      try {
        return await api.listNoosphereKnowledge({
          realm_id: activeRealmId || undefined,
          limit: 200,
        })
      } catch {
        return { ok: true, items: [] as NoosphereKnowledgeItem[], total: 0 }
      }
    },
    enabled: activeSpace === 'codex',
    staleTime: 15_000,
    retry: false,
  })

  const embeddingStatusQuery = useQuery({
    queryKey: ['astrorder', 'noosphere', 'embeddings', 'status'],
    queryFn: async () => {
      if (typeof api.getNoosphereEmbeddingStatus !== 'function') {
        return null
      }
      try {
        return await api.getNoosphereEmbeddingStatus()
      } catch {
        return null
      }
    },
    enabled: activeSpace === 'codex',
    staleTime: 20_000,
    retry: false,
  })

  const entityPulseQuery = useQuery({
    queryKey: ['astrorder', 'noosphere', 'entity-pulse', selectedEntityId || ''],
    queryFn: () => api.getNoosphereEntityPulse(selectedEntityId!),
    enabled: Boolean(
      selectedEntityId &&
        selectedEntityId !== '__noosphere_self_anchor__' &&
        isWorkOrPanoramic,
    ),
    staleTime: 15_000,
  })

  // Auto-resolve target entity's true Realm when navigated via ?entity=<id> without explicit realm param
  useEffect(() => {
    const ov = overviewQuery.data
    if (!selectedEntityId || selectedEntityId === '__noosphere_self_anchor__' || !ov || !activeRealmId) return
    if (ov.entities.some((e) => e.id === selectedEntityId)) return
    const lookupKey = `${activeRealmId}:${selectedEntityId}`
    if (resolvedDeepLinkEntityRef.current === lookupKey) return
    resolvedDeepLinkEntityRef.current = lookupKey
    let cancelled = false
    void api
      .getNoosphereOverview()
      .then((panoramic) => {
        if (cancelled) return
        const hit = panoramic.entities.find((e) => e.id === selectedEntityId)
        if (hit && hit.realm_id && hit.realm_id !== activeRealmId) {
          setActiveRealmId(hit.realm_id)
        }
      })
      .catch(() => {})
    return () => {
      cancelled = true
    }
  }, [activeRealmId, overviewQuery.data, selectedEntityId])

  const launchWarRoomMutation = useMutation({
    mutationFn: (req: NoosphereLaunchWarRoomRequest) =>
      api.launchNoosphereWarRoom({ ...req, realm_id: req.realm_id || activeRealmId || defaultWriteRealmId }),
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

  const upsertToolMountMutation = useMutation({
    mutationFn: async (payload: Partial<NoosphereToolMount> & { connector_id: string }) => {
      if (payload.id) setSavingMountId(payload.id)
      try {
        return await api.upsertNoosphereToolMount({
          ...payload,
          realm_id: payload.realm_id || activeRealmId || defaultWriteRealmId,
        })
      } finally {
        setSavingMountId(null)
      }
    },
    onSuccess: (res) => {
      void queryClient.invalidateQueries({ queryKey: ['astrorder', 'noosphere', 'mounts'] })
      void queryClient.invalidateQueries({ queryKey: ['astrorder', 'noosphere'] })
      const label = [res.mount.connector_name || res.mount.connector_id, res.mount.resource_name]
        .filter(Boolean)
        .join(' · ')
      notifications.show({
        title: '工具挂载已保存',
        message: `${label}（${res.mount.enabled ? '已启用' : '已暂停'}）`,
        color: 'teal',
      })
    },
    onError: (err: Error) => {
      notifications.show({ title: '保存工具挂载失败', message: err.message, color: 'red' })
    },
  })

  const deleteToolMountMutation = useMutation({
    mutationFn: async (mountId: string) => {
      setDeletingMountId(mountId)
      try {
        return await api.deleteNoosphereToolMount(mountId)
      } finally {
        setDeletingMountId(null)
      }
    },
    onSuccess: () => {
      void queryClient.invalidateQueries({ queryKey: ['astrorder', 'noosphere', 'mounts'] })
      void queryClient.invalidateQueries({ queryKey: ['astrorder', 'noosphere'] })
      notifications.show({ title: '已移除工具挂载', message: '', color: 'gray' })
    },
    onError: (err: Error) => {
      notifications.show({ title: '移除工具挂载失败', message: err.message, color: 'red' })
    },
  })

  const ghostwriteMutation = useMutation({
    mutationFn: (req: NoosphereGhostwriteRequest) => api.draftNoosphereGhostwrite(req),
    onSuccess: (res) => {
      setGhostwriteResult(res)
      notifications.show({
        title: `草稿已生成（${res.role_label}）`,
        message: res.im_pushed ? '3 版草稿已同步消息推送' : '3 版草稿已就绪',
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

  const [flowSeenAt, setFlowSeenAt] = useState<number>(() => {
    try {
      return Number(window.localStorage.getItem('astrorder:noosphere:flow_seen_at') || '0') || 0
    } catch {
      return 0
    }
  })

  const selectSpace = (next: NoosphereSpace, focusTab = false, extraPatch?: QueryParamPatch) => {
    if (next === 'flow') {
      setFlowScopeRealm('')
      const latestThought = overviewQuery.data?.stats.self_latest_thought_at || 0
      if (latestThought > flowSeenAt) {
        setFlowSeenAt(latestThought)
      }
    }
    setActiveSpace(next)
    patchNoosphereParams({
      tab: next === 'pulse' ? null : next,
      realm: serializeRealmParam(next === 'flow' ? '' : activeRealmId, next),
      realm_id: null,
      ...(next !== 'pulse' ? { decisions: null, loops: null, mount: null } : {}),
      ...(next !== 'council' ? { council: null, decision: null } : {}),
      ...(next !== 'constellation' ? { entity: null } : {}),
      ...(next !== 'codex' ? { codex: null, memory: null, principle: null } : {}),
      ...extraPatch,
    })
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
      api.assimilateNoosphere({ realm_id: activeRealmId || defaultWriteRealmId, since: '14d' }),
    onSuccess: (res) => {
      invalidateNoosphere()
      notifications.show({
        title: '记忆同步完成',
        message:
          res.created_proposals > 0
            ? `已从会议、待办与会话中提取 ${res.created_proposals} 条待确认记忆`
            : `已扫描 ${res.scanned_meetings} 场会议 / ${res.scanned_feedbacks} 条校准 / ${res.scanned_sessions} 个会话，暂无新增待确认记忆`,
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
    onSuccess: (res, vars) => {
      const proposalKind =
        res?.proposal?.kind ||
        overviewQuery.data?.proposals?.find((item) => item.id === vars.id)?.kind
      const isProjectBindingAccept =
        vars.action === 'accept' && proposalKind === 'project_binding'
      invalidateNoosphere()
      if (isProjectBindingAccept) {
        void queryClient.invalidateQueries({ queryKey: ['astrorder', 'projects'] })
        void queryClient.invalidateQueries({ queryKey: ['astrorder', 'noosphere'] })
        notifications.show({
          title: '已确认项目归属',
          message: '已确认项目归属并自动打上标签，后续夜间整理将自动关注该项目会话',
          color: 'teal',
        })
        return
      }
      notifications.show({
        title: vars.action === 'accept' ? '已收入识海' : '已略过',
        message: vars.action === 'accept' ? '记录已归档' : '该待确认记忆已移出队列',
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
    mutationFn: (vars: {
      content: string
      kind?: string
      realmId?: string
      scheduled_date?: string
      time_range?: string
      time_blocking?: boolean
    }) =>
      api.captureNoosphereMemory({
        realm_id: vars.realmId || activeRealmId || defaultWriteRealmId,
        kind: vars.kind || 'note',
        content: vars.content,
        scheduled_date: vars.scheduled_date || undefined,
        time_range: vars.time_range || undefined,
        time_blocking: vars.time_blocking,
      }),
    onSuccess: (res) => {
      invalidateNoosphere()
      setMirrorPrompt('')
      notifications.show({ title: '已记录到时间轴', message: res.memory.title, color: 'teal' })
    },
  })

  const updateMemoryMutation = useMutation({
    mutationFn: (payload: NoosphereCaptureRequest & { id: string }) =>
      api.updateNoosphereMemory(payload),
    onSuccess: () => {
      invalidateNoosphere()
      notifications.show({ title: '记忆已更新', message: '', color: 'teal' })
    },
    onError: (err: Error) => {
      notifications.show({ title: '更新记忆失败', message: err.message, color: 'red' })
    },
  })

  const saveRealmInlineMutation = useMutation({
    mutationFn: (payload: Partial<NoosphereRealm> & { name: string }) =>
      api.upsertNoosphereRealm(payload),
    onSuccess: (res) => {
      invalidateNoosphere()
      notifications.show({ title: '领域信息已更新', message: `「${res.realm.name}」已保存`, color: 'teal' })
    },
    onError: (err: Error) => {
      notifications.show({ title: '保存领域失败', message: err.message, color: 'red' })
    },
  })

  const saveKnowledgeMutation = useMutation({
    mutationFn: (payload: NoosphereKnowledgeUpsertRequest) =>
      payload.id
        ? api.updateNoosphereKnowledge(payload.id, payload)
        : api.upsertNoosphereKnowledge(payload),
    onSuccess: (res) => {
      void queryClient.invalidateQueries({ queryKey: ['astrorder', 'noosphere', 'knowledge'] })
      void queryClient.invalidateQueries({ queryKey: ['astrorder', 'noosphere', 'embeddings'] })
      notifications.show({
        title: '经验条目已保存',
        message: res.item.title,
        color: 'teal',
      })
    },
    onError: (err: Error) => {
      notifications.show({ title: '保存经验失败', message: err.message, color: 'red' })
    },
  })

  const setKnowledgeStatusMutation = useMutation({
    mutationFn: (vars: { id: string; status?: 'active' | 'stale' | 'superseded'; verify?: boolean }) =>
      api.setNoosphereKnowledgeStatus(vars.id, { status: vars.status, verify: vars.verify }),
    onSuccess: (_res, vars) => {
      void queryClient.invalidateQueries({ queryKey: ['astrorder', 'noosphere', 'knowledge'] })
      notifications.show({
        title: vars.verify
          ? '核验日期已刷新'
          : vars.status === 'stale'
            ? '已标为过期'
            : '已恢复有效',
        message: '',
        color: vars.status === 'stale' ? 'yellow' : 'teal',
      })
    },
    onError: (err: Error) => {
      notifications.show({ title: '更新经验状态失败', message: err.message, color: 'red' })
    },
  })

  const deleteKnowledgeMutation = useMutation({
    mutationFn: (id: string) => api.deleteNoosphereKnowledge(id),
    onSuccess: () => {
      void queryClient.invalidateQueries({ queryKey: ['astrorder', 'noosphere', 'knowledge'] })
      void queryClient.invalidateQueries({ queryKey: ['astrorder', 'noosphere', 'embeddings'] })
      notifications.show({ title: '已删除经验条目', message: '', color: 'gray' })
    },
    onError: (err: Error) => {
      notifications.show({ title: '删除经验失败', message: err.message, color: 'red' })
    },
  })

  const reindexEmbeddingsMutation = useMutation({
    mutationFn: () =>
      api.reindexNoosphereEmbeddings({ realm_id: activeRealmId || undefined }),
    onSuccess: (res) => {
      if (res.status) {
        queryClient.setQueryData(['astrorder', 'noosphere', 'embeddings', 'status'], res.status)
      } else {
        void queryClient.invalidateQueries({ queryKey: ['astrorder', 'noosphere', 'embeddings'] })
      }
      notifications.show({
        title: '向量索引重建完成',
        message: `新增/更新 ${res.indexed} 条，跳过 ${res.skipped} 条${res.failed > 0 ? `，失败 ${res.failed} 条` : ''}`,
        color: res.failed > 0 ? 'yellow' : 'teal',
      })
    },
    onError: (err: Error) => {
      notifications.show({ title: '重建向量索引失败', message: err.message, color: 'red' })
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
      handleSwitchRealm(res.realm.id)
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
        realm_id: entRealmId || editingEntity?.realm_id || activeRealmId || defaultWriteRealmId,
        name: entName.trim(),
        kind: entKind,
        aliases: entAliases
          .split(/[,，]/)
          .map((s) => s.trim())
          .filter(Boolean),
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
          .split(/[,，]/)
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
    mutationFn: (vars: { fromId: string; toId: string; rel: string; label: string; note: string }) => {
      const fromEnt = overviewQuery.data?.entities.find((e) => e.id === vars.fromId)
      return api.upsertNoosphereRelation({
        realm_id: activeRealmId || fromEnt?.realm_id || defaultWriteRealmId,
        from_id: vars.fromId,
        to_id: vars.toId,
        rel: vars.rel,
        label: vars.label,
        note: vars.note,
      })
    },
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
      active?: boolean
    }) => api.upsertNoospherePrinciple({ ...payload, active: payload.active ?? true }),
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
    mutationFn: async (): Promise<
      | { mode: 'flagship'; res: Awaited<ReturnType<typeof api.ensureNoosphereRealmNightlySchedule>> }
      | { mode: 'fallback'; res: Awaited<ReturnType<typeof api.runNoosphereDream>> }
    > => {
      const targetRealmId = activeRealmId || defaultWriteRealmId
      if (targetRealmId && typeof api.ensureNoosphereRealmNightlySchedule === 'function') {
        const rawKey = (
          conciergeQuery.data?.realm_session_keys?.[targetRealmId] ||
          conciergeQuery.data?.settings?.realm_session_keys?.[targetRealmId] ||
          (targetRealmId === 'realm_work' ? conciergeQuery.data?.steward_session_key : '') ||
          ''
        ).trim()
        const sepIdx = rawKey.indexOf('::')
        const agentId = sepIdx > 0 ? rawKey.slice(0, sepIdx).trim() : ''
        const sessionId = sepIdx > 0 ? rawKey.slice(sepIdx + 2).trim() : ''
        try {
          const res = await api.ensureNoosphereRealmNightlySchedule(targetRealmId, {
            ...(agentId && sessionId ? { agent_id: agentId, session_id: sessionId } : {}),
            run_now: true,
          })
          return { mode: 'flagship', res }
        } catch {
          // Fall back cleanly to structured meeting/graph dream cycle if no flagship session exists yet
        }
      }
      const res = await api.runNoosphereDream({
        realm_id: targetRealmId,
        trigger: 'manual',
        warm_briefing: true,
      })
      return { mode: 'fallback', res }
    },
    onSuccess: (outcome) => {
      invalidateNoosphere()
      if (outcome.mode === 'flagship') {
        void queryClient.invalidateQueries({ queryKey: ['astrorder', 'session-schedules'] })
        notifications.show({
          title: '已启动深度夜间整理',
          message: '已交由本域识海会话执行深度整理，完成后将呈现在待确认列表',
          color: 'teal',
        })
        return
      }
      notifications.show({
        title: '夜间整理完成',
        message: outcome.res.run.highlights?.[0] || `新增 ${outcome.res.run.created_proposals} 条待确认记忆`,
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
        realm_id: activeRealmId || defaultWriteRealmId,
        kind: vars.kind,
        topic: vars.topic,
        broadcast_avatar: vars.broadcast,
      }),
    onSuccess: (res, vars) => {
      invalidateNoosphere()
      notifications.show({
        title: vars.broadcast ? '已推送至桌面语音与移动端' : '简报已生成',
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
        realm_id: activeRealmId || pfRealmId || defaultWriteRealmId,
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
        title:
          res.pack.evaluation_mode === 'decision_model'
            ? '决策模型预审已生成'
            : res.pack.evaluation_mode === 'llm'
              ? 'AI 语义预审已生成'
              : '预审摘要已生成（本地模式）',
        message: res.pack.evaluation_mode === 'local' && res.pack.evaluation_note ? res.pack.evaluation_note : res.pack.recommendation,
        color: isHighRiskReject ? 'orange' : res.pack.recommended_action === 'approve' ? 'teal' : 'blue',
      })
    },
  })

  const councilMutation = useMutation({
    mutationFn: (vars: { prompt: string; mode?: 'llm' | 'local'; allowExternalLLM?: boolean }) =>
      api.deliberateNoosphereCouncil({
        realm_id: activeRealmId || defaultWriteRealmId,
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
        realm_id: activeRealmId || defaultWriteRealmId,
        all_pending: true,
        action,
      }),
    onSuccess: (res) => {
      invalidateNoosphere()
      notifications.show({
        title: res.action === 'accept' ? '已全部收入识海' : '已全部略过',
        message: `共处理 ${res.resolved} 条待确认记忆`,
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
        realm_id: activeRealmId || defaultWriteRealmId,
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

  const setPackActing = useCallback((packId: string, acting: boolean) => {
    setPreflightActingIds((prev) => {
      if (acting) {
        if (prev[packId]) return prev
        return { ...prev, [packId]: true }
      }
      if (!(packId in prev)) return prev
      const next = { ...prev }
      delete next[packId]
      return next
    })
  }, [])

  // Prune optimistic dismissals once the backend has reflected the terminal or failed state
  // and no in-flight execution remains for that card.
  useEffect(() => {
    setOptimisticDismissedIds((prev) => {
      const keys = Object.keys(prev)
      if (keys.length === 0) return prev
      const byId = new Map(preflightItems.map((p) => [p.id, p]))
      let changed = false
      const next = { ...prev }
      for (const id of keys) {
        if (preflightActingIds[id]) continue
        const serverPack = byId.get(id)
        if (!serverPack || serverPack.status !== 'pending' || serverPack.execution_status === 'failed') {
          delete next[id]
          changed = true
        }
      }
      return changed ? next : prev
    })
  }, [preflightActingIds, preflightItems])

  const emitDecisionFailureAlert = useCallback(
    (pack: NoospherePreFlightPack, errorMsg: string) => {
      const realmQuery = pack.realm_id ? `&realm=${encodeURIComponent(pack.realm_id)}` : ''
      const targetPath = `/noosphere?tab=pulse&decisions=all${realmQuery}`
      const title = '审批执行失败 · 前往全部记录重试'
      const message = `${pack.title}：${errorMsg}`
      const detail: {
        cursor: number
        key: string
        kind: 'task_failed'
        title: string
        message: string
        agent_id: string
        session_id: string
        target_path: string
        created_at: string
        __handled: boolean
      } = {
        cursor: 0,
        key: `noosphere-preflight-fail:${pack.id}:${Date.now()}`,
        kind: 'task_failed',
        title,
        message,
        agent_id: 'noosphere',
        session_id: pack.id,
        target_path: targetPath,
        created_at: new Date().toISOString(),
        __handled: false,
      }
      if (typeof window !== 'undefined') {
        window.dispatchEvent(new CustomEvent('astrorder:island-notification', { detail }))
      }
      if (!detail.__handled) {
        notifications.show({
          id: detail.key,
          title,
          message,
          color: 'red',
          autoClose: 8500,
        })
      }
    },
    [],
  )

  const handleActPreFlight = async (
    pack: NoospherePreFlightPack,
    req: NoospherePreFlightActRequest,
  ) => {
    const effectiveReq =
      req.retry_only && pack.execution_status !== 'failed' && lastPreFlightReqRef.current[pack.id]
        ? lastPreFlightReqRef.current[pack.id]
        : req
    const isDeferAction =
      effectiveReq.action === 'defer' ||
      effectiveReq.action === 'wait' ||
      effectiveReq.option_id === 'wait'
    const isOptimisticDismiss =
      !isDeferAction && effectiveReq.action !== 'escalate_council' && !effectiveReq.retry_only

    if (isOptimisticDismiss) {
      lastPreFlightReqRef.current[pack.id] = effectiveReq
      setOptimisticDismissedIds((prev) => (prev[pack.id] ? prev : { ...prev, [pack.id]: true }))
      if (pack.status === 'pending' && pack.execution_status !== 'failed') {
        queryClient.setQueryData<{
          pendingProposals: number
          pendingPreflight: number
          dueDecisions: number
          selfUnread?: number
          selfDrafts?: number
        } | null>(['astrorder', 'noosphere', 'sidebar-pulse'], (prev) =>
          prev ? { ...prev, pendingPreflight: Math.max(0, (prev.pendingPreflight || 0) - 1) } : prev,
        )
      }
    }
    setPackActing(pack.id, true)
    clearPreFlightLiveProgress(pack)
    setPreflightErrors((prev) => {
      if (!(pack.id in prev)) return prev
      const next = { ...prev }
      delete next[pack.id]
      return next
    })
    try {
      if (effectiveReq.action === 'escalate_council') {
        await api.actOnNoospherePreFlight(pack.id, {
          action: 'escalate_council',
          user_reason: effectiveReq.user_reason,
        })
        invalidateNoosphere()
        const q = `请围绕「${pack.title}」进行三席辩论：${pack.summary}`
        setCouncilPrompt(q)
        selectSpace('council')
        councilMutation.mutate({ prompt: q })
        return
      }
      if (effectiveReq.action === 'dispatch_fix') {
        const res = await api.actOnNoospherePreFlight(pack.id, {
          action: 'dispatch_fix',
          user_reason: effectiveReq.user_reason,
        })
        if (res.execution_ok === false) {
          const msg = res.pack.execution_error || '派发修复未完成，可在全部记录中重试'
          setPreflightErrors((prev) => ({ ...prev, [pack.id]: msg }))
          emitDecisionFailureAlert(pack, msg)
          invalidateNoosphere()
          return
        }
        delete lastPreFlightReqRef.current[pack.id]
        void api.sendConciergeUtterance({
          text: pack.draft_reason || `帮我派发排查并修复：${pack.title}（${pack.summary}）`,
          source: 'text',
          realm_id: pack.realm_id || activeRealmId || 'realm_work',
        })
        invalidateNoosphere()
        return
      }
      const res = await api.actOnNoospherePreFlight(pack.id, effectiveReq)
      if (isDeferAction) {
        invalidateNoosphere()
        return
      }
      if (effectiveReq.action === 'reject' && pack.draft_reason && !effectiveReq.option_id) {
        void navigator.clipboard?.writeText(pack.draft_reason)
      }
      invalidateNoosphere()
      if (res.execution_ok === false) {
        const msg = res.pack.execution_error || '外部工具返回执行失败，可前往全部记录重试或打开原页手动处理'
        setPreflightErrors((prev) => ({ ...prev, [pack.id]: msg }))
        emitDecisionFailureAlert(pack, msg)
        return
      }
      delete lastPreFlightReqRef.current[pack.id]
    } catch (err) {
      const msg = err instanceof Error ? err.message : String(err)
      setPreflightErrors((prev) => ({ ...prev, [pack.id]: msg }))
      emitDecisionFailureAlert(pack, msg)
      invalidateNoosphere()
    } finally {
      setPackActing(pack.id, false)
      clearPreFlightLiveProgress(pack)
    }
  }

  const handleReevaluatePreFlight = async (
    pack: NoospherePreFlightPack,
    opts?: { refresh_detail?: boolean },
  ) => {
    setPackActing(pack.id, true)
    try {
      const res = opts?.refresh_detail
        ? await api.reevaluateNoospherePreFlight(pack.id, { refresh_detail: true })
        : await api.reevaluateNoospherePreFlight(pack.id)
      invalidateNoosphere()
      const isHighRiskReject =
        res.pack.recommended_action === 'reject' && (res.pack.triggered_redlines?.length || 0) > 0
      if (opts?.refresh_detail && res.pack.detail_refresh_note) {
        notifications.show({
          title: '已基于已有详情重审',
          message: res.pack.detail_refresh_note,
          color: 'yellow',
        })
      } else {
        notifications.show({
          title: opts?.refresh_detail
            ? '已刷新最新详情并重审'
            : res.pack.evaluation_mode === 'decision_model'
              ? '已完成决策模型预审'
              : res.pack.evaluation_mode === 'llm'
                ? '已完成 AI 重新预审'
                : '已按本地模式刷新预审',
          message:
            res.pack.evaluation_mode === 'local' && res.pack.evaluation_note
              ? res.pack.evaluation_note
              : res.pack.recommendation,
          color: isHighRiskReject ? 'orange' : res.pack.recommended_action === 'approve' ? 'teal' : 'blue',
        })
      }
    } catch (err) {
      notifications.show({
        title: opts?.refresh_detail ? '刷新详情失败' : '重新预审失败',
        message: String(err),
        color: 'red',
      })
    } finally {
      setPackActing(pack.id, false)
      clearPreFlightLiveProgress(pack)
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
    setEntKind(activeBlueprint.defaultEntityKind)
    setEntRealmId(defaultWriteRealmId)
    setEntAliases('')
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
    setEntRealmId(ent.realm_id || defaultWriteRealmId)
    setEntAliases((ent.aliases || []).join(', '))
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

  const openNewDecisionModal = () => {
    setDecRealmId(defaultWriteRealmId)
    setDecTitle('')
    setDecVerdict('')
    setDecReviewDays(14)
    setDecisionModalOpen(true)
  }

  const openNewPreFlightModal = () => {
    setPfRealmId(defaultWriteRealmId)
    setPfTitle('')
    setPfSummary('')
    setPreflightModalOpen(true)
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
  const pendingPreFlightCount = preflightItems.filter(
    (p) => p.status === 'pending' && p.execution_status !== 'failed' && !optimisticDismissedIds[p.id],
  ).length
  const dueDecisionCount = decisionsQuery.data?.due?.length || 0
  const pendingCount = (overview?.stats.pending_proposals || 0) + pendingPreFlightCount
  const selfAttentionCount =
    (overview?.stats.unread_self_messages || 0) + (overview?.stats.self_draft_count || 0)
  const latestSelfThoughtAt = overview?.stats.self_latest_thought_at || 0
  const effectiveFlowSeenAt =
    activeSpace === 'flow' ? Math.max(flowSeenAt, latestSelfThoughtAt) : flowSeenAt
  useEffect(() => {
    if (activeSpace !== 'flow' || latestSelfThoughtAt <= flowSeenAt) return
    try {
      window.localStorage.setItem('astrorder:noosphere:flow_seen_at', String(latestSelfThoughtAt))
    } catch {
      // ignore storage quota/privacy failures
    }
  }, [activeSpace, flowSeenAt, latestSelfThoughtAt])
  const hasUnseenSelfThought =
    activeSpace !== 'flow' && selfAttentionCount === 0 && latestSelfThoughtAt > effectiveFlowSeenAt
  const resolvedToolMounts = useMemo(() => {
    const fromApi = mountsQuery.data?.items
    if (fromApi && fromApi.length > 0) return fromApi
    return overview?.mounts || fromApi || []
  }, [mountsQuery.data?.items, overview?.mounts])
  const sched = scheduleQuery.data?.schedule || scheduleDraft
  const dreamTimeLabel = `${String(sched.dream_hour).padStart(2, '0')}:${String(sched.dream_minute).padStart(2, '0')}`
  const activeRealms = useMemo(() => realms.filter((r) => !r.archived), [realms])

  return (
    <div className="route-page noo-page">
      {/* Top Bar: Left Brand+Tabs & Right Utilities — Center Lane Reserved Clear for Dynamic Island */}
      <header className="noo-topbar">
        <div className="noo-topbar-left">
          <div className="noo-brand" style={{ flexDirection: 'row', alignItems: 'center', gap: 9 }}>
            <svg width="24" height="24" viewBox="0 0 24 24" fill="none" aria-hidden="true" style={{ flexShrink: 0 }}>
              <circle cx="12" cy="12" r="10" stroke="var(--noo-ink)" strokeWidth="1.2" />
              <circle cx="12" cy="12" r="5.5" stroke="var(--noo-gold)" strokeWidth="1.2" />
              <circle cx="12" cy="12" r="1.8" fill="var(--noo-ink)" />
            </svg>
            <div style={{ display: 'flex', flexDirection: 'column', lineHeight: 1.05 }}>
              <h1 className="noo-brand-title">识海</h1>
              <span className="noo-brand-sub">NOOSPHERE</span>
            </div>
          </div>

          <span className="noo-topbar-divider" aria-hidden="true" />

          {/* Accessible Tablist positioned left of Dynamic Island lane */}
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
                  {sp.id === 'flow' && selfAttentionCount > 0 && (
                    <span className="noo-tab-badge is-amber">{selfAttentionCount}</span>
                  )}
                  {sp.id === 'flow' && hasUnseenSelfThought && (
                    <span className="noo-tab-dot" title="分身有新想法" aria-label="分身有新想法" />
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
              {desktopAvatarOpen ? '收起语音球' : '开启语音球'}
            </button>
          )}
          <button
            type="button"
            className="noo-util-btn is-ghost"
            onClick={() => setScheduleModalOpen(true)}
            title="配置夜间整理与晨/晚简报时间"
          >
            夜间整理 {dreamTimeLabel}
          </button>
          {avatarPluginEnabled && (
            <button
              type="button"
              className="noo-util-btn"
              onClick={() => setAvatarModalOpen(true)}
              title="配置识海助手绑定的常驻项目、语音播报与声纹门禁"
            >
              <span className="noo-pulse-dot" />
              识海语音
            </button>
          )}
          <button
            type="button"
            className="noo-util-btn"
            disabled={assimilateMutation.isPending}
            onClick={() => assimilateMutation.mutate()}
            title="从近期会议、待办与会话中提取待确认记忆"
          >
            <span className={`noo-pulse-dot${assimilateMutation.isPending ? ' is-syncing' : ''}`} />
            {assimilateMutation.isPending ? '同步中…' : '同步记忆'}
          </button>
        </div>
      </header>

      {/* Secondary Sub-Strip: Minimal Monochrome Realm Bar (hidden in unified 分身 twin space) */}
      {activeSpace !== 'flow' && (
      <div className="noo-realm-strip">
        <div className="noo-realm-bar" role="group" aria-label="领域切换">
          <button
            type="button"
            className={`noo-realm-pill${activeRealmId === '' ? ' is-active' : ''}`}
            data-accent="panoramic"
            onClick={() => handleSwitchRealm('')}
          >
            全景
          </button>
          {realms.map((rm) => (
            <button
              key={rm.id}
              type="button"
              className={`noo-realm-pill${activeRealmId === rm.id ? ' is-active' : ''}`}
              data-accent={rm.accent}
              onClick={() => handleSwitchRealm(rm.id)}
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
          <SelfInbox />
          {realms.length > 0 && (
            <button
              type="button"
              className="noo-realm-pill"
              title="告诉识海在当前领域如何理解你、如何回应与守住边界"
              onClick={() => {
                setRealmAgentsInitialId(activeRealmId || realms[0]?.id)
                setRealmAgentsModalOpen(true)
              }}
              data-testid="noo-open-realm-agents-btn"
            >
              <IconFileText size={13} />
              <span>{activeRealmId ? '本域指引' : '识海指引'}</span>
            </button>
          )}
        </div>

        {avatarPluginEnabled && (
          <button
            type="button"
            className={`noo-steward-chip${conciergeQuery.data?.bound_mode ? ' is-bound' : ''}`}
            onClick={() => setAvatarModalOpen(true)}
            title="点击配置识海助手绑定的常驻项目与执行体"
          >
            <span
              className="noo-realm-dot"
              style={{ background: conciergeQuery.data?.bound_mode ? 'var(--noo-cobalt)' : 'var(--noo-ink-soft)' }}
            />
            {conciergeQuery.data?.bound_mode
              ? `识海助手：${conciergeQuery.data.settings.bound_project_name || conciergeQuery.data.settings.bound_project_key || '已绑定'}${conciergeQuery.data.steward_session_key ? ' · 续聊中' : ''}`
              : '绑定识海助手项目 →'}
          </button>
        )}
      </div>
      )}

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
              dreamTimeLabel={dreamTimeLabel}
              scheduleRadarItems={scheduleRadarQuery.data?.items}
              loopsData={loopsQuery.data}
              briefings={briefingsQuery.data?.items || []}
              preflightPacks={preflightItems}
              preflightErrors={preflightErrors}
              preflightLiveProgress={preflightLiveProgress}
              resolvePreFlightLiveProgress={getPreFlightLiveProgress}
              dreamRuns={dreamRunsQuery.data?.items || []}
              nightlySchedule={dreamRunsQuery.data?.nightly_schedule}
              decisionStats={decisionsQuery.data?.stats}
              decisionsData={decisionsQuery.data}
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
              preflightActingIds={preflightActingIds}
              optimisticDismissedIds={optimisticDismissedIds}
              requestedDecisionFilter={requestedDecisionFilter}
              onDecisionFilterChange={(nextFilter) => {
                patchNoosphereParams({ decisions: nextFilter === 'all' ? 'all' : null })
              }}
              initialLoopTab={pulseLoopTab}
              onLoopTabChange={(nextLoopTab) => {
                setPulseLoopTab(nextLoopTab)
                patchNoosphereParams({ loops: nextLoopTab === 'owed_to_me' ? null : nextLoopTab })
              }}
              onRunMirror={(prompt, save, allowExternal) =>
                mirrorMutation.mutate({ prompt, saveAsMemory: save, allowExternalLLM: allowExternal })
              }
              onCaptureThought={(content, kind, opts) =>
                captureMutation.mutate({
                  content,
                  kind: kind || 'note',
                  realmId: opts?.realmId,
                  scheduled_date: opts?.scheduled_date,
                  time_range: opts?.time_range,
                  time_blocking: opts?.time_blocking,
                })
              }
              onUpdateMemory={(payload) => updateMemoryMutation.mutate(payload)}
              onSelectRealm={handleSwitchRealm}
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
              onActPreFlight={(pack, req) => handleActPreFlight(pack, req)}
              onReevaluatePreFlight={(pack, opts) => void handleReevaluatePreFlight(pack, opts)}
              onOpenNewPreFlight={openNewPreFlightModal}
              onPreviewImage={(url) => setLightboxImage(url)}
              onOpenCouncil={(prefill) => {
                if (prefill?.trim()) setCouncilPrompt(prefill.trim())
                setRequestedCouncilSubMode('council')
                selectSpace('council', false, { council: null })
              }}
              onOpenDecisionDrawer={() => {
                setRequestedCouncilSubMode('decisions')
                selectSpace('council', false, { council: 'decisions' })
              }}
              onOpenSession={handleOpenSession}
              onJumpToConstellation={(entityId) => {
                if (entityId) setSelectedEntityId(entityId)
                selectSpace('constellation', false, { entity: entityId || null })
              }}
              onStartSessionWithCapsule={handleStartSessionWithCapsule}
              onCopyText={handleCopyText}
              toolMounts={resolvedToolMounts}
              connectors={connectorsQuery.data?.connectors || []}
              connectorsLoading={connectorsQuery.isFetching}
              savingMountId={savingMountId}
              deletingMountId={deletingMountId}
              initialHighlightMountId={focusedMountId}
              onOpenMountAddPanel={() => setConnectorsRequested(true)}
              onUpsertToolMount={(payload) => upsertToolMountMutation.mutateAsync(payload)}
              onDeleteToolMount={(mountId) => deleteToolMountMutation.mutateAsync(mountId)}
              warRoomMissions={warRoomQuery.data?.missions || []}
              warRoomLoading={launchWarRoomMutation.isPending}
              onLaunchWarRoom={(req) => launchWarRoomMutation.mutate(req)}
              sayDoGap={sayDoGapQuery.data}
              sayDoLoading={sayDoGapQuery.isFetching}
              onRefreshSayDoGap={() => void sayDoGapQuery.refetch()}
            />
          </div>

          <div ref={el => { panelRefs.current.flow = el }} className="noo-tabpanel" role="tabpanel"
            aria-labelledby={`${idPrefix}-tab-flow`} hidden={activeSpace !== 'flow'}>
            {activeSpace === 'flow' && (
              <Mindstream
                key={flowScopeRealm}
                realm={flowScopeRealm}
                onClearRealm={
                  flowScopeRealm
                    ? () => {
                        setFlowScopeRealm('')
                        patchNoosphereParams({ realm: null, realm_id: null })
                      }
                    : undefined
                }
              />
            )}
          </div>

          {/* Panel 2: 推演 · Council of Minds */}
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
              avatarPluginEnabled={avatarPluginEnabled}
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
              decisionsData={decisionsQuery.data}
              calibratingDecision={calibrateDecisionMutation.isPending}
              focusedDecisionId={focusedDecisionId}
              requestedSubMode={requestedCouncilSubMode}
              onConsumedRequestedSubMode={() => setRequestedCouncilSubMode(null)}
              onSubModeChange={(nextMode) => {
                patchNoosphereParams({
                  tab: 'council',
                  council: nextMode === 'council' ? null : nextMode,
                })
              }}
              onCalibrateDecision={(id, outcome, lesson) =>
                calibrateDecisionMutation.mutate({ id, outcome, lesson })
              }
              onCreateDecision={(payload) => createDecisionMutation.mutate(payload)}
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
                  realm_id: run.realm_id || activeRealmId || defaultWriteRealmId,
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
              onCopyScript={(script, label) => handleCopyText(script, label || activeBlueprint.councilConclusionLabel)}
              onDispatchToSteward={(run) => {
                const msg = `我已就「${run.prompt.slice(0, 36)}」确定方案：${run.matrix.verdict}。请帮我落待办并跟进这些要点：${run.matrix.checklist.join('；')}`
                sendConciergeMutation.mutate(msg)
              }}
            />
          </div>

          {/* Panel 3: 脉络 · Constellation + Decision Journal */}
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
              ownerIdentity={overview.identity}
              activeRealmId={activeRealmId}
              selectedEntityId={selectedEntityId}
              entityAlerts={loopsQuery.data?.entity_alerts}
              decisionsData={decisionsQuery.data}
              decisionDrawerOpen={decisionDrawerOpen ?? dueDecisionCount > 0}
              focusedDecisionId={focusedDecisionId}
              onToggleDecisionDrawer={setDecisionDrawerOpen}
              onOpenIdentity={() => selectSpace('codex')}
              calibratingDecision={calibrateDecisionMutation.isPending}
              onCalibrateDecision={(id, outcome, lesson) =>
                calibrateDecisionMutation.mutate({ id, outcome, lesson })
              }
              onOpenNewDecision={openNewDecisionModal}
              onSelectEntity={(nextEntityId) => {
                setSelectedEntityId(nextEntityId)
                patchNoosphereParams({
                  tab: 'constellation',
                  entity: nextEntityId || null,
                })
              }}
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
                setRequestedCouncilSubMode('council')
                selectSpace('council')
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

          {/* Panel 4: 准则 · Mind Codex & Chronicle */}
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
              focusedMemoryId={focusedMemoryId}
              focusedPrincipleId={focusedPrincipleId}
              initialCodexView={codexView}
              onCodexViewChange={(nextView) => {
                setCodexView(nextView)
                patchNoosphereParams({
                  tab: 'codex',
                  codex: nextView === 'all' ? null : nextView,
                })
              }}
              onEditIdentity={openEditIdentityModal}
              onPreviewCapsule={handlePreviewCapsule}
              onAddPrinciple={(payload) => upsertPrincipleMutation.mutate(payload)}
              onTogglePrincipleActive={(p, active) =>
                upsertPrincipleMutation.mutate({
                  id: p.id,
                  realm_id: p.realm_id || 'universal',
                  category: p.category,
                  title: p.title,
                  statement: p.statement,
                  rationale: p.rationale,
                  confidence: p.confidence,
                  active,
                })
              }
              onDeletePrinciple={(id) => deletePrincipleMutation.mutate(id)}
              onQuickCapture={(content, kind, realmId) =>
                captureMutation.mutate({ content, kind, realmId })
              }
              onUpdateMemory={(payload) => updateMemoryMutation.mutate(payload)}
              onDeleteMemory={(id) => deleteMemoryMutation.mutate(id)}
              onSaveRealm={(payload) => saveRealmInlineMutation.mutate(payload)}
              onOpenNewRealm={() => setRealmModalOpen(true)}
              onOpenRealmAgents={(realmId) => {
                setRealmAgentsInitialId(realmId)
                setRealmAgentsModalOpen(true)
              }}
              onExportVaultJSON={handleExportVaultJSON}
              onExportBiographyMD={handleExportBiographyMD}
              onImportVaultFile={handleImportVaultFile}
              onCopyChecksum={(cs) => {
                void navigator.clipboard?.writeText(cs)
                notifications.show({ title: '校验摘要已复制', message: cs, color: 'teal' })
              }}
              knowledgeItems={knowledgeQuery.data?.items || []}
              knowledgeLoading={knowledgeQuery.isLoading}
              onSaveKnowledge={(payload) => saveKnowledgeMutation.mutate(payload)}
              onVerifyKnowledge={(item) =>
                setKnowledgeStatusMutation.mutate({ id: item.id, verify: true })
              }
              onToggleKnowledgeStatus={(item, nextStatus) =>
                setKnowledgeStatusMutation.mutate({ id: item.id, status: nextStatus })
              }
              onDeleteKnowledge={(id) => deleteKnowledgeMutation.mutate(id)}
              embeddingStatus={embeddingStatusQuery.data || null}
              reindexingEmbeddings={reindexEmbeddingsMutation.isPending}
              onReindexEmbeddings={() => reindexEmbeddingsMutation.mutate()}
            />
          </div>
        </div>
      )}

      <Modal
        opened={Boolean(lightboxImage)}
        onClose={() => setLightboxImage(null)}
        title="回执截图"
        size="xl"
        centered
      >
        {lightboxImage && (
          <div style={{ display: 'flex', flexDirection: 'column', gap: 12, alignItems: 'center' }}>
            <img
              src={lightboxImage}
              alt="回执截图"
              style={{
                maxWidth: '100%',
                maxHeight: '76vh',
                objectFit: 'contain',
                borderRadius: 10,
                border: '1px solid rgba(15, 23, 42, 0.12)',
              }}
            />
            <a
              href={lightboxImage}
              target="_blank"
              rel="noopener noreferrer"
              className="noo-link-btn"
              style={{ alignSelf: 'flex-end', fontSize: 12 }}
            >
              在新窗口打开原图 ↗
            </a>
          </div>
        )}
      </Modal>

      {realmAgentsModalOpen && realms.length > 0 && (
        <RealmAgentsModal
          opened={realmAgentsModalOpen}
          realms={realms}
          initialRealmId={realmAgentsInitialId || activeRealmId || realms[0]?.id}
          connectionId={conciergeQuery.data?.settings?.bound_connection_id || undefined}
          hintWorkspace={conciergeQuery.data?.settings?.bound_workspace || undefined}
          onClose={() => setRealmAgentsModalOpen(false)}
          onUpdated={() => {
            void queryClient.invalidateQueries({ queryKey: ['astrorder', 'noosphere'] })
          }}
        />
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
            <label>领域简码（选填）</label>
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
            placeholder="例如：alpha-app, portfolio"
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
              placeholder="人物 / 地点 / 项目 / 标的 / 目标"
              value={entName}
              onChange={(e) => setEntName(e.target.value)}
            />
          </div>
          <div className="noo-field">
            <label>类型</label>
            <select className="noo-select" aria-label="节点类型" value={entKind} onChange={(e) => setEntKind(e.target.value)}>
              {ALL_ENTITY_KINDS.map((k) => (
                <option key={k.value} value={k.value}>
                  {k.label}
                </option>
              ))}
            </select>
          </div>
        </div>
        {(!activeRealmId || Boolean(editingEntity)) && activeRealms.length > 0 && (
          <div className="noo-field">
            <label>归属领域</label>
            <select
              className="noo-select"
              aria-label="节点归属领域"
              value={entRealmId}
              onChange={(e) => setEntRealmId(e.target.value)}
            >
              {activeRealms.map((rm) => (
                <option key={rm.id} value={rm.id}>
                  {rm.name}域
                </option>
              ))}
            </select>
          </div>
        )}
        <div className="noo-field">
          <label>别名（可选，逗号分隔）</label>
          <input
            className="noo-input"
            placeholder="例如：常用简称、英文名或外号"
            value={entAliases}
            onChange={(e) => setEntAliases(e.target.value)}
          />
        </div>
        <div className="noo-field">
          <label>画像概述</label>
          <textarea
            className="noo-mirror-textarea"
            style={{ minHeight: 72 }}
            placeholder="简洁描述其角色、核心目标或当前关注点"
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
              placeholder="例如：核心平台 / 个人站点"
              value={entProject}
              onChange={(e) => setEntProject(e.target.value)}
            />
          </div>
          <div className="noo-field">
            <label>标签（逗号分隔）</label>
            <input
              className="noo-input"
              placeholder="例如：核心主线, 长期关注"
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
            placeholder={'~/Documents/projects/alpha\nhttps://example.com/docs'}
            value={entPaths}
            onChange={(e) => setEntPaths(e.target.value)}
          />
        </div>
        <div className="noo-field">
          <label>结构化属性（每行「键: 值」）</label>
          <textarea
            className="noo-mirror-textarea"
            style={{ minHeight: 62, fontSize: 12 }}
            placeholder={'负责方向: 核心研发\n当前阶段: 方案推进中'}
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
            placeholder="例如：产品研发负责人 / 独立开发者"
            value={idTagline}
            onChange={(e) => setIdTagline(e.target.value)}
          />
        </div>
        <div className="noo-field">
          <label>表达风格</label>
          <input
            className="noo-input"
            placeholder="例如：结论先行、简洁务实、条理清晰"
            value={idVoice}
            onChange={(e) => setIdVoice(e.target.value)}
          />
        </div>
        <div className="noo-field">
          <label>核心关注点（逗号分隔）</label>
          <input
            className="noo-input"
            placeholder="例如：长期主义，稳健推进，清晰沟通"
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

      {/* Modal: Noosphere Voice & Assistant Settings */}
      <Modal
        opened={avatarPluginEnabled && avatarModalOpen}
        onClose={() => setAvatarModalOpen(false)}
        title="识海语音与助手设置"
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

              {/* Persistent Bound Project & Agent (Sticky-Session Steward) */}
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
                      绑定后自动读取当前领域的识海指引，且每次语音或文字对话都在<strong>同一会话续聊</strong>，直接说「开启新会话」或点右侧按钮才开启新对话。
                    </div>
                  </div>
                  {cState?.bound_mode && (
                    <div style={{ display: 'flex', gap: 6 }}>
                      {((activeRealmId && cState.realm_session_keys?.[activeRealmId]) || cState.steward_session_key) && (
                        <button
                          type="button"
                          className="noo-btn"
                          onClick={() => {
                            const key =
                              (activeRealmId && cState.realm_session_keys?.[activeRealmId]) ||
                              cState.steward_session_key!
                            setAvatarModalOpen(false)
                            handleOpenSession(key)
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
                    aria-label="绑定识海助手项目"
                    value={bindProjectKey}
                    onChange={(e) => setBindProjectKey(e.target.value)}
                  >
                    <option value="">不绑定（使用轻量识海调度）</option>
                    {(conciergeTargetsQuery.data?.projects || [])
                      .filter((p) => !/(^|\/)noosphere-realms(\/|$)/i.test((p.workspace || '').trim().replaceAll('\\', '/')))
                      .map((p) => (
                      <option key={p.key} value={p.key}>
                        {p.workspace ? `${p.name} (${p.workspace})` : p.name}
                      </option>
                    ))}
                  </select>
                  <select
                    className="noo-select"
                    aria-label="绑定识海助手执行体"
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
                            notifications.show({
                              title: bindProjectKey ? '已绑定识海助手项目' : '已切回轻量识海模式',
                              message: bindProjectKey
                                ? `后续对话将遵循「${proj?.name || bindProjectKey}」的识海指引并在常驻会话中续聊`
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

                {realms.length > 0 && (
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
                      识海指引：统一管理各领域的理解偏好、回应风格与边界约定。
                    </div>
                    <button
                      type="button"
                      className="noo-btn"
                      onClick={() => {
                        setAvatarModalOpen(false)
                        setRealmAgentsInitialId(activeRealmId || realms[0]?.id)
                        setRealmAgentsModalOpen(true)
                      }}
                    >
                      <IconFileText size={14} />
                      管理识海指引
                    </button>
                  </div>
                )}

                {(() => {
                  const activeRealmSessKey =
                    (activeRealmId && cState?.realm_session_keys?.[activeRealmId]) || cState?.steward_session_key
                  const activeRealmSessTitle =
                    (activeRealmId && cState?.realm_session_titles?.[activeRealmId]) || cState?.steward_session_title
                  const realmEntries = Object.entries(cState?.realm_session_keys || {}).filter(([, k]) => Boolean(k))
                  if (!activeRealmSessKey && realmEntries.length === 0) return null
                  return (
                    <div style={{ display: 'flex', flexDirection: 'column', gap: 6, fontSize: 11.5, color: 'var(--noo-ink-muted)' }}>
                      {activeRealmSessKey && (
                        <div>
                          当前域常驻会话：<code>{activeRealmSessTitle || activeRealmSessKey}</code>
                          {cState?.steward_busy ? '（正在思考回复…）' : '（续聊就绪）'}
                        </div>
                      )}
                      {realmEntries.length > 0 && (
                        <div style={{ display: 'flex', flexWrap: 'wrap', gap: 6, alignItems: 'center' }}>
                          <span>各域专属会话：</span>
                          {realmEntries.map(([rid, sessKey]) => {
                            const rLabel = realms.find((r) => r.id === rid)?.name || rid
                            return (
                              <button
                                key={rid}
                                type="button"
                                className="noo-btn"
                                style={{ height: 26, padding: '0 8px', fontSize: 11 }}
                                onClick={() => {
                                  setAvatarModalOpen(false)
                                  handleOpenSession(sessKey)
                                }}
                              >
                                {rLabel} · 进入对话
                              </button>
                            )
                          })}
                        </div>
                      )}
                    </div>
                  )
                })()}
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
                  <strong style={{ color: 'var(--noo-ink)' }}>语音播报引擎</strong>：
                  {ttsConfigQuery.data?.effective_engine === 'cloud'
                    ? `云端神经语音（${ttsConfigQuery.data.cloud_model || '默认模型'}${ttsConfigQuery.data.cloud_voice ? ` · ${ttsConfigQuery.data.cloud_voice}` : ''}）`
                    : ttsConfigQuery.data?.effective_engine === 'local'
                      ? `本机离线神经语音（${ttsConfigQuery.data.local_plugin?.model || 'Kokoro v1.1-zh'}）`
                      : '系统兜底语音（建议在插件管理启用本机离线语音或配置云端语音播报）'}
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
                      void sharedTTSPlayer.speak('你好，我是星序识海助手，当前语音清晰自然。', {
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
                  自动处理常规事项（巡检/待办/记忆）
                </label>
                <label style={{ display: 'inline-flex', alignItems: 'center', gap: 6, cursor: 'pointer' }}>
                  <input
                    type="checkbox"
                    checked={cfg?.l2_auto_draft ?? true}
                    onChange={(e) => updateConciergeMutation.mutate({ l2_auto_draft: e.target.checked })}
                  />
                  草拟待审（自动分析与起草）
                </label>
                <label style={{ display: 'inline-flex', alignItems: 'center', gap: 6, cursor: 'pointer' }}>
                  <input
                    type="checkbox"
                    checked={cfg?.route_remote_to_concierge ?? true}
                    onChange={(e) => updateConciergeMutation.mutate({ route_remote_to_concierge: e.target.checked })}
                  />
                  蓝牙语音遥控器直连识海助手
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

              {/* Gemini Live Duplex 1 Full-Duplex Audio-Visual Engine */}
              <div
                style={{
                  display: 'flex',
                  flexDirection: 'column',
                  gap: 10,
                  padding: '12px 14px',
                  borderRadius: 12,
                  border: '1px solid var(--noo-hairline)',
                  background: 'var(--noo-surface-subtle)',
                }}
              >
                <div style={{ display: 'flex', alignItems: 'center', justifyContent: 'space-between', gap: 10, flexWrap: 'wrap' }}>
                  <label style={{ display: 'inline-flex', alignItems: 'center', gap: 7, cursor: 'pointer', fontSize: 13, fontWeight: 650 }}>
                    <input
                      type="checkbox"
                      checked={Boolean(cfg?.live_duplex_enabled)}
                      onChange={(e) => updateConciergeMutation.mutate({ live_duplex_enabled: e.target.checked })}
                    />
                    Gemini Live Duplex 1 双全工实时语音
                  </label>
                  <span
                    style={{
                      fontSize: 11.5,
                      fontWeight: 600,
                      padding: '2px 8px',
                      borderRadius: 999,
                      background: liveDuplexStatusQuery.data?.ready ? 'rgba(16, 185, 129, 0.14)' : 'rgba(245, 158, 11, 0.14)',
                      color: liveDuplexStatusQuery.data?.ready ? '#059669' : '#d97706',
                    }}
                  >
                    {liveDuplexStatusQuery.data?.ready
                      ? `Key 已就绪${liveDuplexStatusQuery.data.key_source?.startsWith('ai_provider:') ? ` · 复用 ${liveDuplexStatusQuery.data.key_source.slice(12)}` : ''}`
                      : '待配置 AI Studio Key'}
                  </span>
                </div>
                <div style={{ fontSize: 12, color: 'var(--noo-ink-muted)', lineHeight: 1.5 }}>
                  支持边听边说、自然插话打断（Barge-in）、后台思考调用屏幕指引（Guide）与星序总管委派；Key 仅存本机后端，绝不暴露到前端。
                </div>
                <div style={{ display: 'grid', gridTemplateColumns: 'repeat(auto-fit, minmax(150px, 1fr))', gap: 8 }}>
                  <label style={{ display: 'flex', flexDirection: 'column', gap: 4, fontSize: 11.5, color: 'var(--noo-ink-muted)' }}>
                    模型
                    <select
                      className="noo-select"
                      aria-label="Gemini Live 模型"
                      value={cfg?.live_duplex_model || 'gemini-live-duplex-1'}
                      onChange={(e) => updateConciergeMutation.mutate({ live_duplex_model: e.target.value })}
                    >
                      {(liveDuplexStatusQuery.data?.available_models || ['gemini-live-duplex-1', 'gemini-live-1']).map((m) => (
                        <option key={m} value={m}>
                          {m === 'gemini-live-duplex-1' ? 'gemini-live-duplex-1（双全工推荐）' : m}
                        </option>
                      ))}
                    </select>
                  </label>
                  <label style={{ display: 'flex', flexDirection: 'column', gap: 4, fontSize: 11.5, color: 'var(--noo-ink-muted)' }}>
                    音色（Voice）
                    <select
                      className="noo-select"
                      aria-label="Gemini Live 音色"
                      value={cfg?.live_duplex_voice || 'Fola'}
                      onChange={(e) => updateConciergeMutation.mutate({ live_duplex_voice: e.target.value })}
                    >
                      {(liveDuplexStatusQuery.data?.available_voices || ['Fola', 'Puck', 'Charon', 'Kore', 'Fenrir', 'Aoede', 'Leda', 'Orus', 'Zephyr']).map((v) => (
                        <option key={v} value={v}>
                          {v === 'Fola' ? 'Fola（默认）' : v}
                        </option>
                      ))}
                    </select>
                  </label>
                  <label style={{ display: 'flex', flexDirection: 'column', gap: 4, fontSize: 11.5, color: 'var(--noo-ink-muted)' }}>
                    后台思考档位
                    <select
                      className="noo-select"
                      aria-label="Gemini Live 思考档位"
                      value={cfg?.live_duplex_thinking_level || 'medium'}
                      onChange={(e) => updateConciergeMutation.mutate({ live_duplex_thinking_level: e.target.value })}
                    >
                      <option value="low">Low（极速）</option>
                      <option value="medium">Medium（均衡推荐）</option>
                      <option value="high">High（深度推理）</option>
                    </select>
                  </label>
                </div>

                <div style={{ display: 'flex', flexWrap: 'wrap', gap: 14, fontSize: 12 }}>
                  <label style={{ display: 'inline-flex', alignItems: 'center', gap: 6, cursor: 'pointer' }}>
                    <input
                      type="checkbox"
                      checked={Boolean(cfg?.live_duplex_screen_vision)}
                      onChange={(e) => updateConciergeMutation.mutate({ live_duplex_screen_vision: e.target.checked })}
                    />
                    实时看屏（1fps 变化门控 + 自动涂黑敏感应用）
                  </label>
                  <label style={{ display: 'inline-flex', alignItems: 'center', gap: 6, cursor: 'pointer' }}>
                    <input
                      type="checkbox"
                      checked={cfg?.live_duplex_google_search ?? true}
                      onChange={(e) => updateConciergeMutation.mutate({ live_duplex_google_search: e.target.checked })}
                    />
                    Google Search 实时联网
                  </label>
                </div>

                <div style={{ display: 'flex', alignItems: 'center', gap: 8, flexWrap: 'wrap' }}>
                  <input
                    className="noo-input"
                    type="password"
                    autoComplete="off"
                    style={{ flex: '1 1 210px', fontSize: 12.5 }}
                    aria-label="Google AI Studio API Key"
                    placeholder={
                      cfg?.live_duplex_api_key_set
                        ? `已保存独立 Key（${cfg.live_duplex_masked_key || '****'}），输入新 Key 可覆盖`
                        : '粘贴 Google AI Studio API Key（留空则自动复用模型设置中的 Gemini Key）'
                    }
                    value={liveDuplexKeyDraft}
                    onChange={(e) => setLiveDuplexKeyDraft(e.target.value)}
                  />
                  <button
                    type="button"
                    className="noo-btn noo-btn-primary"
                    disabled={!liveDuplexKeyDraft.trim() || updateConciergeMutation.isPending}
                    onClick={() => {
                      const key = liveDuplexKeyDraft.trim()
                      if (!key) return
                      updateConciergeMutation.mutate(
                        { live_duplex_api_key: key },
                        {
                          onSuccess: () => {
                            setLiveDuplexKeyDraft('')
                            notifications.show({ title: '已保存 Gemini API Key', message: '全息化身已可启用双全工语音', color: 'teal' })
                          },
                        },
                      )
                    }}
                  >
                    保存 Key
                  </button>
                  {cfg?.live_duplex_api_key_set && (
                    <button
                      type="button"
                      className="noo-btn"
                      disabled={updateConciergeMutation.isPending}
                      onClick={() => updateConciergeMutation.mutate({ clear_live_duplex_api_key: true })}
                    >
                      清除
                    </button>
                  )}
                </div>
              </div>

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
                  placeholder="直接向识海助手下达指令（支持跨领域一句话多任务分发）…"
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
                  <div style={{ fontSize: 11.5, color: 'var(--noo-ink-muted)', marginBottom: 4 }}>最新助手回应</div>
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
                  后台派发运转（执行中 {cState?.counts.active_jobs ?? 0} / 近期 {cState?.recent_jobs.length ?? 0}）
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
                    <span style={{ fontSize: 11.5, opacity: 0.8 }}>{conciergeJobStatusLabel(job.status)}</span>
                  </button>
                ))}
              </div>
            </div>
          )
        })()}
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
                  aria-label="晨间简报小时"
                  value={scheduleDraft.morning_hour}
                  onChange={(e) => setScheduleDraft({ ...scheduleDraft, morning_hour: Number(e.target.value) })}
                />
                <input
                  type="number"
                  min={0}
                  max={59}
                  className="noo-input"
                  aria-label="晨间简报分钟"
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
                  aria-label="日终复盘小时"
                  value={scheduleDraft.evening_hour}
                  onChange={(e) => setScheduleDraft({ ...scheduleDraft, evening_hour: Number(e.target.value) })}
                />
                <input
                  type="number"
                  min={0}
                  max={59}
                  className="noo-input"
                  aria-label="日终复盘分钟"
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
            启用自动预审（审批预审 / 构建异常排查 / 会话异常）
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
            启用消息推送（简报与高危红线提醒推送至微信/钉钉）
          </label>
          {scheduleDraft.im_bridge_enabled && (
            <div style={{ display: 'flex', flexDirection: 'column', gap: 8, marginTop: 10, paddingLeft: 6 }}>
              <select
                className="noo-select"
                aria-label="消息推送通道"
                value={scheduleDraft.im_bridge_channel || ''}
                onChange={(e) => setScheduleDraft({ ...scheduleDraft, im_bridge_channel: e.target.value })}
              >
                <option value="">自动路由已连接通道（推荐）</option>
                <option value="wechat">仅微信</option>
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
        {!activeRealmId && activeRealms.length > 0 && (
          <div className="noo-field">
            <label>归属领域</label>
            <select
              className="noo-select"
              aria-label="预审归属领域"
              value={pfRealmId}
              onChange={(e) => setPfRealmId(e.target.value)}
            >
              {activeRealms.map((rm) => (
                <option key={rm.id} value={rm.id}>
                  {rm.name}域
                </option>
              ))}
            </select>
          </div>
        )}
        <div className="noo-field">
          <label>来源类型</label>
          <select
            className="noo-select"
            value={pfSource}
            onChange={(e) => setPfSource(e.target.value as 'oa_sentinel' | 'gitlab_ci' | 'manual')}
          >
            <option value="oa_sentinel">审批预审（识海语义比对）</option>
            <option value="gitlab_ci">构建异常排查（自动诊断）</option>
            <option value="manual">通用事项预审</option>
          </select>
        </div>
        <div className="noo-field">
          <label>事项标题</label>
          <input
            className="noo-input"
            placeholder="例如：审批申请 · 外部接口临时放行"
            value={pfTitle}
            onChange={(e) => setPfTitle(e.target.value)}
          />
        </div>
        <div className="noo-field">
          <label>关键内容 / 变更摘要</label>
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
        {!activeRealmId && activeRealms.length > 0 && (
          <div className="noo-field">
            <label>归属领域</label>
            <select
              className="noo-select"
              aria-label="决策归属领域"
              value={decRealmId}
              onChange={(e) => setDecRealmId(e.target.value)}
            >
              {activeRealms.map((rm) => (
                <option key={rm.id} value={rm.id}>
                  {rm.name}域
                </option>
              ))}
            </select>
          </div>
        )}
        <div className="noo-field">
          <label>决策标题</label>
          <input
            className="noo-input"
            placeholder={activeBlueprint.decisionTitlePlaceholder}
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
                realm_id: activeRealmId || decRealmId || defaultWriteRealmId,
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
