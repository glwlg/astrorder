import { useCallback, useEffect, useMemo, useState } from 'react'
import {
  ActionIcon,
  Badge,
  Button,
  Checkbox,
  Divider,
  Drawer,
  Group,
  Loader,
  Modal,
  Paper,
  ScrollArea,
  SegmentedControl,
  Select,
  Stack,
  Text,
  Textarea,
  TextInput,
  Tooltip,
} from '@mantine/core'
import { notifications } from '@mantine/notifications'
import {
  IconArchive,
  IconArchiveOff,
  IconBook2,
  IconBrain,
  IconCheck,
  IconClockCheck,
  IconFolder,
  IconPlus,
  IconRefresh,
  IconSearch,
  IconSparkles,
  IconX,
} from '@tabler/icons-react'
import {
  api,
  type NoosphereEntity,
  type NoosphereKnowledgeItem,
  type NoosphereKnowledgeKind,
  type NoosphereMemory,
  type NoosphereOverviewResponse,
  type NoospherePrinciple,
  type NoosphereRealm,
  type NoosphereRecallHit,
  type NoosphereRecallResponse,
} from '../../api/client'
import { MarkdownContent } from '../../components/MarkdownContent'
import type { Session } from '../../domain/types'

interface SidecarMemoryPanelProps {
  session?: Session | null
}

const KNOWLEDGE_KIND_LABELS: Record<string, string> = {
  experience: '排障经验',
  pattern: '复用模式',
  guide: '操作指南',
  project_rule: '项目规范',
  reference: '技术参考',
}

const KNOWLEDGE_KIND_COLORS: Record<string, string> = {
  experience: 'orange',
  pattern: 'indigo',
  guide: 'teal',
  project_rule: 'blue',
  reference: 'gray',
}

const ITEM_TYPE_LABELS: Record<string, string> = {
  knowledge: 'L2 经验',
  principle: 'L1 原则',
  memory: 'L1 记忆',
  entity: 'L1 实体',
}

const STATUS_LABELS: Record<string, { label: string; color: string }> = {
  active: { label: '有效', color: 'teal' },
  stale: { label: '已过期', color: 'yellow' },
  superseded: { label: '已替代', color: 'gray' },
}

const REALM_LABELS: Record<string, string> = {
  realm_work: '工作域',
  realm_invest: '投资域',
  realm_life: '生活域',
  '': '全域通用',
}

const PRINCIPLE_CATEGORY_LABELS: Record<string, string> = {
  redline: '红线',
  heuristic: '启发规则',
  boundary: '职责边界',
  voice: '表达风格',
  value: '价值观',
}

const MEMORY_KIND_LABELS: Record<string, string> = {
  decision: '决策',
  event: '事件',
  insight: '洞察',
  commitment: '承诺',
  preference: '偏好',
  milestone: '里程碑',
  note: '笔记',
}

const ENTITY_KIND_LABELS: Record<string, string> = {
  person: '人物',
  org: '组织',
  project: '项目',
  system: '系统',
  asset: '资产',
  goal: '目标',
  concept: '概念',
  place: '地点',
  habit: '习惯',
}

function normalizeSlashPath(raw?: string): string {
  return (raw || '').trim().replace(/\\/g, '/').replace(/\/+$/, '').toLowerCase()
}

function matchRealmForSession(
  realms: NoosphereRealm[],
  projectKey: string,
  workspace: string,
): string {
  const normWS = normalizeSlashPath(workspace)
  const normProj = projectKey.trim().toLowerCase()
  for (const rm of realms) {
    if (rm.archived) continue
    const mw = normalizeSlashPath(rm.managed_workspace)
    if (normWS && mw && (normWS === mw || normWS.startsWith(`${mw}/`))) return rm.id
  }
  for (const rm of realms) {
    if (rm.archived) continue
    for (const m of rm.workspace_mounts || []) {
      const mw = normalizeSlashPath(m.workspace)
      if (normWS && mw && (normWS === mw || normWS.startsWith(`${mw}/`))) return rm.id
    }
  }
  if (normProj) {
    for (const rm of realms) {
      if (rm.archived) continue
      if ((rm.project_names || []).some((pn) => pn.trim().toLowerCase() === normProj)) {
        return rm.id
      }
    }
  }
  return ''
}

function formatDateShort(raw?: string): string {
  if (!raw) return '未核验'
  const trimmed = raw.trim()
  if (trimmed.length >= 10) return trimmed.slice(0, 10)
  return trimmed
}

function deriveProjectKey(session?: Session | null): string {
  if (!session) return ''
  if (session.project_name?.trim()) return session.project_name.trim()
  if (session.workspace?.trim()) {
    const clean = session.workspace.trim().replace(/[\\/]+$/, '')
    const parts = clean.split(/[/\\]/).filter(Boolean)
    return parts[parts.length - 1] || ''
  }
  return ''
}

interface DrawerTarget {
  id: string
  layer: 'l1' | 'l2' | string
  itemType: string
  title: string
  kind: string
  realmId: string
  projectKey?: string
  topicKey?: string
  status: string
  l0Summary: string
  l1Overview?: string
  body?: string
  tags?: string[]
  verifiedAt?: string
  updatedAt?: string
  sourceRef?: string
  matchReasons?: string[]
}

export function SidecarMemoryPanel({ session }: SidecarMemoryPanelProps) {
  const sessionProjectKey = useMemo(() => deriveProjectKey(session), [session])
  const sessionWorkspace = useMemo(() => (session?.workspace || '').trim(), [session?.workspace])
  const hasSessionScope = Boolean(sessionProjectKey || sessionWorkspace)

  // Filter & Search state
  const [searchQuery, setSearchQuery] = useState('')
  const [layerFilter, setLayerFilter] = useState<'all' | 'l1' | 'l2'>('all')
  const [includeStale, setIncludeStale] = useState(false)
  const [scopeToProject, setScopeToProject] = useState(hasSessionScope)

  // Default L2 Knowledge list
  const [knowledgeItems, setKnowledgeItems] = useState<NoosphereKnowledgeItem[]>([])
  const [loadingList, setLoadingList] = useState(false)

  // Default L1 Cognitive overview
  const [l1Overview, setL1Overview] = useState<NoosphereOverviewResponse | null>(null)
  const [loadingL1, setLoadingL1] = useState(false)
  const [l1SubFilter, setL1SubFilter] = useState<'all' | 'principle' | 'memory' | 'entity'>('all')
  const [expandAllL1InAllMode, setExpandAllL1InAllMode] = useState(false)

  // Recall search results
  const [recallResponse, setRecallResponse] = useState<NoosphereRecallResponse | null>(null)
  const [searching, setSearching] = useState(false)

  // Detail Drawer
  const [drawerOpen, setDrawerOpen] = useState(false)
  const [drawerTarget, setDrawerTarget] = useState<DrawerTarget | null>(null)
  const [loadingDetail, setLoadingDetail] = useState(false)
  const [updatingStatus, setUpdatingStatus] = useState(false)

  // "+ 记录经验" Modal
  const [createOpen, setCreateOpen] = useState(false)
  const [formTitle, setFormTitle] = useState('')
  const [formKind, setFormKind] = useState<NoosphereKnowledgeKind>('experience')
  const [formRealmId, setFormRealmId] = useState('realm_work')
  const [formProjectKey, setFormProjectKey] = useState('')
  const [formTopicKey, setFormTopicKey] = useState('')
  const [formSummary, setFormSummary] = useState('')
  const [formBody, setFormBody] = useState('')
  const [formTags, setFormTags] = useState('')
  const [savingKnowledge, setSavingKnowledge] = useState(false)

  useEffect(() => {
    setScopeToProject(hasSessionScope)
  }, [hasSessionScope, sessionProjectKey])

  const loadKnowledgeList = useCallback(async () => {
    setLoadingList(true)
    try {
      const res = await api.listNoosphereKnowledge({
        project_key: scopeToProject && sessionProjectKey ? sessionProjectKey : undefined,
        status: includeStale ? '' : 'active',
        limit: 100,
      })
      setKnowledgeItems(Array.isArray(res.items) ? res.items : [])
    } catch (err: unknown) {
      notifications.show({
        color: 'red',
        message: err instanceof Error ? err.message : '加载识海经验库失败',
      })
    } finally {
      setLoadingList(false)
    }
  }, [includeStale, scopeToProject, sessionProjectKey])

  const loadL1Overview = useCallback(async () => {
    setLoadingL1(true)
    try {
      const res = await api.getNoosphereOverview()
      setL1Overview(res || null)
    } catch (err: unknown) {
      notifications.show({
        color: 'red',
        message: err instanceof Error ? err.message : '加载识海 L1 认知记忆失败',
      })
    } finally {
      setLoadingL1(false)
    }
  }, [])

  useEffect(() => {
    if (layerFilter === 'all' || layerFilter === 'l2') {
      void loadKnowledgeList()
    }
  }, [layerFilter, loadKnowledgeList])

  useEffect(() => {
    if (layerFilter === 'all' || layerFilter === 'l1') {
      void loadL1Overview()
    }
  }, [layerFilter, loadL1Overview])

  const runRecall = useCallback(
    async (queryText?: string) => {
      const q = (queryText !== undefined ? queryText : searchQuery).trim()
      if (!q) {
        setRecallResponse(null)
        return
      }
      setSearching(true)
      try {
        const res = await api.noosphereRecall({
          query: q,
          project_key: scopeToProject && sessionProjectKey ? sessionProjectKey : undefined,
          workspace: scopeToProject && sessionWorkspace ? sessionWorkspace : undefined,
          layer: layerFilter,
          detail: 'l0',
          include_stale: includeStale,
          limit: 20,
        })
        setRecallResponse(res)
      } catch (err: unknown) {
        notifications.show({
          color: 'red',
          message: err instanceof Error ? err.message : '识海语义召回失败',
        })
      } finally {
        setSearching(false)
      }
    },
    [includeStale, layerFilter, scopeToProject, searchQuery, sessionProjectKey, sessionWorkspace],
  )

  // Re-run active search when filters change
  useEffect(() => {
    if (recallResponse && searchQuery.trim()) {
      void runRecall(searchQuery)
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [layerFilter, includeStale, scopeToProject])

  const handleClearSearch = () => {
    setSearchQuery('')
    setRecallResponse(null)
  }

  const openPrincipleItem = (p: NoospherePrinciple) => {
    const body = p.rationale?.trim()
      ? `${p.statement}\n\n### 依据与背景\n${p.rationale.trim()}`
      : p.statement
    setDrawerTarget({
      id: p.id,
      layer: 'l1',
      itemType: 'principle',
      title: p.title,
      kind: p.category,
      realmId: p.realm_id || '',
      status: p.active ? 'active' : 'stale',
      l0Summary: p.statement,
      body,
      tags: p.tags,
      updatedAt: p.updated_at,
    })
    setLoadingDetail(false)
    setDrawerOpen(true)
  }

  const openMemoryItem = (m: NoosphereMemory) => {
    const summary = m.content.length > 140 ? `${m.content.slice(0, 140)}…` : m.content
    setDrawerTarget({
      id: m.id,
      layer: 'l1',
      itemType: 'memory',
      title: m.title,
      kind: m.kind,
      realmId: m.realm_id,
      status: m.status || 'active',
      l0Summary: summary,
      body: m.content,
      tags: m.tags,
      verifiedAt: m.occurred_at,
      updatedAt: m.updated_at,
    })
    setLoadingDetail(false)
    setDrawerOpen(true)
  }

  const openEntityItem = (e: NoosphereEntity) => {
    const parts: string[] = []
    if (e.summary?.trim()) parts.push(e.summary.trim())
    if (e.aliases && e.aliases.length > 0) parts.push(`**别名**：${e.aliases.join('、')}`)
    if (e.linked_project?.trim()) parts.push(`**关联项目**：\`${e.linked_project.trim()}\``)
    if (e.linked_paths && e.linked_paths.length > 0) {
      parts.push(`**关联路径**：\n${e.linked_paths.map((p) => `- \`${p}\``).join('\n')}`)
    }
    setDrawerTarget({
      id: e.id,
      layer: 'l1',
      itemType: 'entity',
      title: e.name,
      kind: e.kind,
      realmId: e.realm_id,
      projectKey: e.linked_project,
      status: e.status || 'active',
      l0Summary: e.summary?.trim() || `${ENTITY_KIND_LABELS[e.kind] || e.kind} · 重要度 ${e.importance}/5`,
      body: parts.join('\n\n') || e.name,
      tags: e.tags,
      updatedAt: e.updated_at,
    })
    setLoadingDetail(false)
    setDrawerOpen(true)
  }

  const openKnowledgeItem = async (item: NoosphereKnowledgeItem) => {
    setDrawerTarget({
      id: item.id,
      layer: 'l2',
      itemType: 'knowledge',
      title: item.title,
      kind: item.kind,
      realmId: item.realm_id,
      projectKey: item.project_key,
      topicKey: item.topic_key,
      status: item.status,
      l0Summary: item.l0_summary,
      l1Overview: item.l1_overview,
      body: item.body,
      tags: item.tags,
      verifiedAt: item.verified_at,
      updatedAt: item.updated_at,
      sourceRef: item.source_ref,
    })
    setDrawerOpen(true)
    setLoadingDetail(true)
    try {
      const res = await api.getNoosphereKnowledge(item.id)
      if (res.item) {
        const full = res.item
        setDrawerTarget({
          id: full.id,
          layer: 'l2',
          itemType: 'knowledge',
          title: full.title,
          kind: full.kind,
          realmId: full.realm_id,
          projectKey: full.project_key,
          topicKey: full.topic_key,
          status: full.status,
          l0Summary: full.l0_summary,
          l1Overview: full.l1_overview,
          body: full.body,
          tags: full.tags,
          verifiedAt: full.verified_at,
          updatedAt: full.updated_at,
          sourceRef: full.source_ref,
        })
      }
    } catch {
      // Fall back to list snapshot already rendered
    } finally {
      setLoadingDetail(false)
    }
  }

  const openRecallHit = async (hit: NoosphereRecallHit) => {
    setDrawerTarget({
      id: hit.id,
      layer: hit.layer,
      itemType: hit.item_type,
      title: hit.title,
      kind: hit.kind,
      realmId: hit.realm_id,
      projectKey: hit.project_key,
      topicKey: hit.topic_key,
      status: hit.status,
      l0Summary: hit.l0_summary,
      l1Overview: hit.l1_overview,
      body: hit.body,
      tags: hit.tags,
      verifiedAt: hit.verified_at,
      updatedAt: hit.updated_at,
      matchReasons: hit.match_reasons,
    })
    setDrawerOpen(true)

    if (hit.item_type === 'knowledge' || hit.layer === 'l2') {
      setLoadingDetail(true)
      try {
        const res = await api.getNoosphereKnowledge(hit.id)
        if (res.item) {
          const full = res.item
          setDrawerTarget((prev) => ({
            ...(prev || {
              id: full.id,
              layer: 'l2',
              itemType: 'knowledge',
              title: full.title,
              kind: full.kind,
              realmId: full.realm_id,
              status: full.status,
              l0Summary: full.l0_summary,
            }),
            title: full.title,
            kind: full.kind,
            realmId: full.realm_id,
            projectKey: full.project_key,
            topicKey: full.topic_key,
            status: full.status,
            l0Summary: full.l0_summary,
            l1Overview: full.l1_overview,
            body: full.body,
            tags: full.tags,
            verifiedAt: full.verified_at,
            updatedAt: full.updated_at,
            sourceRef: full.source_ref,
          }))
        }
      } catch {
        // Keep L0/L1 hit content
      } finally {
        setLoadingDetail(false)
      }
      return
    }

    if (!hit.body) {
      setLoadingDetail(true)
      try {
        const res = await api.noosphereRecall({
          query: hit.title || searchQuery.trim(),
          realm_id: hit.realm_id || undefined,
          layer: 'l1',
          detail: 'full',
          include_stale: true,
          limit: 8,
        })
        const matched = res.hits?.find((h) => h.id === hit.id)
        if (matched) {
          setDrawerTarget((prev) =>
            prev
              ? {
                  ...prev,
                  l1Overview: matched.l1_overview || prev.l1Overview,
                  body: matched.body || prev.body,
                  tags: matched.tags || prev.tags,
                }
              : prev,
          )
        }
      } catch {
        // Keep hit summary
      } finally {
        setLoadingDetail(false)
      }
    }
  }

  const handleVerifyKnowledge = async () => {
    if (!drawerTarget || drawerTarget.itemType !== 'knowledge') return
    setUpdatingStatus(true)
    try {
      const res = await api.setNoosphereKnowledgeStatus(drawerTarget.id, { verify: true })
      if (res.item) {
        setDrawerTarget((prev) =>
          prev
            ? {
                ...prev,
                status: res.item.status,
                verifiedAt: res.item.verified_at,
                updatedAt: res.item.updated_at,
              }
            : prev,
        )
      }
      notifications.show({ color: 'teal', message: '已刷新核验日期', icon: <IconCheck size={14} /> })
      void loadKnowledgeList()
      if (recallResponse && searchQuery.trim()) {
        void runRecall(searchQuery)
      }
    } catch (err: unknown) {
      notifications.show({
        color: 'red',
        message: err instanceof Error ? err.message : '核验刷新失败',
      })
    } finally {
      setUpdatingStatus(false)
    }
  }

  const handleToggleStale = async () => {
    if (!drawerTarget || drawerTarget.itemType !== 'knowledge') return
    const nextStatus = drawerTarget.status === 'active' ? 'stale' : 'active'
    setUpdatingStatus(true)
    try {
      const res = await api.setNoosphereKnowledgeStatus(drawerTarget.id, { status: nextStatus })
      if (res.item) {
        setDrawerTarget((prev) =>
          prev
            ? {
                ...prev,
                status: res.item.status,
                verifiedAt: res.item.verified_at,
                updatedAt: res.item.updated_at,
              }
            : prev,
        )
      }
      notifications.show({
        color: nextStatus === 'active' ? 'teal' : 'yellow',
        message: nextStatus === 'active' ? '已恢复为有效经验' : '已标为过期（默认召回将自动过滤）',
      })
      void loadKnowledgeList()
      if (recallResponse && searchQuery.trim()) {
        void runRecall(searchQuery)
      }
    } catch (err: unknown) {
      notifications.show({
        color: 'red',
        message: err instanceof Error ? err.message : '更新状态失败',
      })
    } finally {
      setUpdatingStatus(false)
    }
  }

  const openCreateModal = () => {
    setFormTitle('')
    setFormKind('experience')
    setFormRealmId('realm_work')
    setFormProjectKey(sessionProjectKey)
    setFormTopicKey('')
    setFormSummary('')
    setFormBody('')
    setFormTags('')
    setCreateOpen(true)
  }

  const handleSaveNewKnowledge = async () => {
    if (!formTitle.trim() || !formSummary.trim() || !formBody.trim()) {
      notifications.show({ color: 'yellow', message: '请填写标题、一句话摘要和详细正文' })
      return
    }
    setSavingKnowledge(true)
    try {
      const tags = formTags
        .split(/[,，\s]+/)
        .map((s) => s.trim())
        .filter(Boolean)
      await api.upsertNoosphereKnowledge({
        realm_id: formRealmId,
        project_key: formProjectKey.trim() || undefined,
        topic_key: formTopicKey.trim() || undefined,
        kind: formKind,
        title: formTitle.trim(),
        l0_summary: formSummary.trim(),
        body: formBody.trim(),
        tags,
      })
      notifications.show({
        color: 'teal',
        message: '已沉淀至识海经验库 (L2)',
        icon: <IconCheck size={14} />,
      })
      setCreateOpen(false)
      void loadKnowledgeList()
      if (recallResponse && searchQuery.trim()) {
        void runRecall(searchQuery)
      }
    } catch (err: unknown) {
      notifications.show({
        color: 'red',
        message: err instanceof Error ? err.message : '保存经验失败',
      })
    } finally {
      setSavingKnowledge(false)
    }
  }

  const groupedKnowledge = useMemo(() => {
    const map = new Map<string, NoosphereKnowledgeItem[]>()
    for (const item of knowledgeItems) {
      const groupKey = item.project_key?.trim() || '跨项目通用'
      const list = map.get(groupKey) || []
      list.push(item)
      map.set(groupKey, list)
    }
    return Array.from(map.entries()).sort((a, b) => {
      if (sessionProjectKey && a[0].toLowerCase() === sessionProjectKey.toLowerCase()) return -1
      if (sessionProjectKey && b[0].toLowerCase() === sessionProjectKey.toLowerCase()) return 1
      if (a[0] === '跨项目通用') return 1
      if (b[0] === '跨项目通用') return -1
      return a[0].localeCompare(b[0])
    })
  }, [knowledgeItems, sessionProjectKey])

  const matchedSessionRealmId = useMemo(() => {
    if (!l1Overview?.realms || !scopeToProject) return ''
    return matchRealmForSession(l1Overview.realms, sessionProjectKey, sessionWorkspace)
  }, [l1Overview?.realms, scopeToProject, sessionProjectKey, sessionWorkspace])

  const filteredL1 = useMemo(() => {
    const principles = (l1Overview?.principles || []).filter((p) => {
      if (!includeStale && !p.active) return false
      if (scopeToProject && matchedSessionRealmId) {
        return !p.realm_id || p.realm_id === matchedSessionRealmId
      }
      return true
    })
    const memories = (l1Overview?.memories || []).filter((m) => {
      if (!includeStale && m.status === 'superseded') return false
      if (scopeToProject && matchedSessionRealmId) {
        return m.realm_id === matchedSessionRealmId
      }
      return true
    })
    const entities = (l1Overview?.entities || []).filter((e) => {
      if (!includeStale && e.status === 'archived') return false
      if (scopeToProject && matchedSessionRealmId) {
        return e.realm_id === matchedSessionRealmId
      }
      return true
    })
    return {
      principles,
      memories,
      entities,
      total: principles.length + memories.length + entities.length,
    }
  }, [includeStale, l1Overview, matchedSessionRealmId, scopeToProject])

  const visibleRecallHits = useMemo(() => {
    const hits = recallResponse?.hits || []
    if (layerFilter === 'all') return hits
    return hits.filter((h) => h.layer === layerFilter)
  }, [layerFilter, recallResponse])

  const isSearchMode = recallResponse !== null
  const showL2Section = layerFilter === 'all' || layerFilter === 'l2'
  const showL1Section = layerFilter === 'all' || layerFilter === 'l1'

  return (
    <div style={{ height: '100%', display: 'flex', flexDirection: 'column', padding: '12px 14px', minHeight: 0 }}>
      {/* Header */}
      <Group justify="space-between" mb="xs" wrap="nowrap">
        <Group gap={6} wrap="nowrap" style={{ minWidth: 0 }}>
          <IconBrain size={18} color="var(--astr-indigo, #6366f1)" style={{ flexShrink: 0 }} />
          <Text fw={600} size="sm" truncate>
            识海知识与记忆
          </Text>
        </Group>
        <Group gap={4} wrap="nowrap">
          <Button
            size="compact-xs"
            variant="light"
            color="indigo"
            leftSection={<IconPlus size={12} />}
            onClick={openCreateModal}
          >
            记录经验
          </Button>
          <ActionIcon
            variant="subtle"
            color="gray"
            size="sm"
            onClick={() => {
              if (isSearchMode && searchQuery.trim()) {
                void runRecall(searchQuery)
              } else {
                if (showL2Section) void loadKnowledgeList()
                if (showL1Section) void loadL1Overview()
              }
            }}
            loading={loadingList || loadingL1 || searching}
            title="刷新识海知识"
            aria-label="刷新识海知识"
          >
            <IconRefresh size={14} />
          </ActionIcon>
        </Group>
      </Group>

      {/* Hybrid Semantic Search Bar */}
      <Group gap="xs" mb="xs" wrap="nowrap">
        <TextInput
          size="xs"
          aria-label="语义召回识海知识与记忆"
          placeholder="语义召回 L1 原则/记忆与 L2 排障经验..."
          style={{ flex: 1 }}
          value={searchQuery}
          onChange={(e) => setSearchQuery(e.currentTarget.value)}
          onKeyDown={(e) => {
            if (e.key === 'Enter' && !e.nativeEvent.isComposing) {
              void runRecall()
            }
          }}
          rightSection={
            searchQuery ? (
              <ActionIcon
                size="xs"
                variant="subtle"
                color="gray"
                aria-label="清空搜索"
                onClick={handleClearSearch}
              >
                <IconX size={12} />
              </ActionIcon>
            ) : undefined
          }
        />
        <Button
          size="xs"
          variant="filled"
          color="indigo"
          onClick={() => void runRecall()}
          loading={searching}
          aria-label="执行语义召回"
        >
          <IconSearch size={14} />
        </Button>
      </Group>

      {/* Filter Row */}
      <Stack gap={6} mb="sm">
        <SegmentedControl
          size="xs"
          fullWidth
          aria-label="检索层级筛选"
          value={layerFilter}
          onChange={(val) => setLayerFilter((val as 'all' | 'l1' | 'l2') || 'all')}
          data={[
            { value: 'all', label: '全部' },
            { value: 'l1', label: 'L1 认知' },
            { value: 'l2', label: 'L2 经验' },
          ]}
        />
        <Group justify="space-between" align="center" gap="xs" wrap="wrap">
          {hasSessionScope ? (
            <Tooltip
              label={
                scopeToProject
                  ? `已按当前会话项目「${sessionProjectKey || sessionWorkspace}」优先收敛，点击可切换为跨项目视图`
                  : '当前为全项目视图，点击可聚焦至当前会话项目'
              }
            >
              <Button
                size="compact-xs"
                variant={scopeToProject ? 'light' : 'subtle'}
                color={scopeToProject ? 'indigo' : 'gray'}
                leftSection={<IconFolder size={12} />}
                onClick={() => setScopeToProject((v) => !v)}
              >
                {scopeToProject ? `项目: ${sessionProjectKey || '当前工作区'}` : '全部项目'}
              </Button>
            </Tooltip>
          ) : (
            <Text size="xs" c="dimmed">
              按需召回 · 零自动注入
            </Text>
          )}
          <Checkbox
            size="xs"
            label="含已过期"
            checked={includeStale}
            onChange={(e) => setIncludeStale(e.currentTarget.checked)}
          />
        </Group>
      </Stack>

      {/* Results or Default L2 Knowledge Browser */}
      <ScrollArea style={{ flex: 1, minHeight: 0 }} type="auto">
        {isSearchMode ? (
          <Stack gap="xs">
            <Group justify="space-between" align="center">
              <Group gap={6}>
                <IconSparkles size={13} color="var(--astr-indigo, #6366f1)" />
                <Text size="xs" fw={600} c="indigo">
                  召回命中 ({visibleRecallHits.length})
                </Text>
                {recallResponse.mode && (
                  <Badge size="xs" variant="light" color="gray" style={{ textTransform: 'none' }}>
                    {recallResponse.mode}
                    {recallResponse.embedding_model ? ` · ${recallResponse.embedding_model}` : ''}
                  </Badge>
                )}
              </Group>
              <Button size="compact-xs" variant="subtle" color="gray" onClick={handleClearSearch}>
                返回列表
              </Button>
            </Group>

            {searching ? (
              <Group justify="center" py="lg">
                <Loader size="xs" color="indigo" />
                <Text size="xs" c="dimmed">
                  正在执行混合语义召回…
                </Text>
              </Group>
            ) : visibleRecallHits.length === 0 ? (
              <Paper withBorder p="md" radius="md" ta="center">
                <Text size="xs" c="dimmed" mb="xs">
                  未命中相关记忆或经验
                </Text>
                {scopeToProject && (
                  <Button
                    size="compact-xs"
                    variant="light"
                    color="indigo"
                    onClick={() => setScopeToProject(false)}
                  >
                    扩大到全部项目重试
                  </Button>
                )}
              </Paper>
            ) : (
              visibleRecallHits.map((hit) => {
                const statusInfo = STATUS_LABELS[hit.status]
                const kindLabel =
                  hit.item_type === 'knowledge'
                    ? KNOWLEDGE_KIND_LABELS[hit.kind] || hit.kind
                    : ITEM_TYPE_LABELS[hit.item_type] || hit.kind
                const kindColor =
                  hit.item_type === 'knowledge'
                    ? KNOWLEDGE_KIND_COLORS[hit.kind] || 'indigo'
                    : hit.item_type === 'principle'
                      ? 'grape'
                      : 'cyan'
                return (
                  <Paper
                    key={`${hit.item_type}:${hit.id}`}
                    withBorder
                    p="xs"
                    radius="md"
                    style={{ cursor: 'pointer', transition: 'border-color 0.15s ease' }}
                    onClick={() => void openRecallHit(hit)}
                  >
                    <Group justify="space-between" gap={4} mb={4} wrap="nowrap">
                      <Group gap={4} wrap="wrap" style={{ minWidth: 0 }}>
                        <Badge size="xs" variant="light" color={hit.layer === 'l2' ? 'indigo' : 'violet'}>
                          {hit.layer.toUpperCase()}
                        </Badge>
                        <Badge size="xs" variant="light" color={kindColor}>
                          {kindLabel}
                        </Badge>
                        {hit.project_key && (
                          <Badge size="xs" variant="outline" color="gray" style={{ textTransform: 'none' }}>
                            {hit.project_key}
                          </Badge>
                        )}
                        {hit.status !== 'active' && statusInfo && (
                          <Badge size="xs" variant="light" color={statusInfo.color}>
                            {statusInfo.label}
                          </Badge>
                        )}
                      </Group>
                      {hit.score > 0 && (
                        <Text size="xs" c="dimmed" style={{ flexShrink: 0 }}>
                          {hit.score.toFixed(2)}
                        </Text>
                      )}
                    </Group>
                    <Text size="xs" fw={600} lineClamp={1} mb={2}>
                      {hit.title}
                    </Text>
                    <Text size="xs" c="dimmed" lineClamp={2}>
                      {hit.l0_summary}
                    </Text>
                    <Group justify="space-between" mt={6} gap={4} wrap="wrap">
                      <Text size="11px" c="dimmed">
                        核验 {formatDateShort(hit.verified_at || hit.updated_at)}
                      </Text>
                      {hit.match_reasons && hit.match_reasons.length > 0 && (
                        <Group gap={4}>
                          {hit.match_reasons.slice(0, 2).map((reason) => (
                            <Badge key={reason} size="xs" variant="dot" color="gray" style={{ textTransform: 'none' }}>
                              {reason}
                            </Badge>
                          ))}
                        </Group>
                      )}
                    </Group>
                  </Paper>
                )
              })
            )}
          </Stack>
        ) : (
          <Stack gap="md">
            {/* L1 Cognitive Core Browse Section */}
            {showL1Section && (
              <Stack gap="xs">
                <Group justify="space-between" align="center" wrap="wrap" gap={4}>
                  <Group gap={5}>
                    <IconBrain size={14} color="var(--astr-violet, #7c3aed)" />
                    <Text size="xs" fw={600} c="dimmed">
                      认知主记忆 (L1 · {filteredL1.total})
                    </Text>
                  </Group>
                  <Group gap={4}>
                    {(
                      [
                        { id: 'all', label: '全部' },
                        { id: 'principle', label: `原则 ${filteredL1.principles.length}` },
                        { id: 'memory', label: `记忆 ${filteredL1.memories.length}` },
                        { id: 'entity', label: `星体 ${filteredL1.entities.length}` },
                      ] as const
                    ).map((tab) => (
                      <Button
                        key={tab.id}
                        size="compact-xs"
                        variant={l1SubFilter === tab.id ? 'light' : 'subtle'}
                        color={l1SubFilter === tab.id ? 'violet' : 'gray'}
                        onClick={() => setL1SubFilter(tab.id)}
                      >
                        {tab.label}
                      </Button>
                    ))}
                  </Group>
                </Group>

                {loadingL1 ? (
                  <Group justify="center" py="md">
                    <Loader size="xs" color="violet" />
                    <Text size="xs" c="dimmed">
                      正在加载识海 L1 认知记忆…
                    </Text>
                  </Group>
                ) : filteredL1.total === 0 ? (
                  <Paper withBorder p="md" radius="md" ta="center">
                    <Text size="xs" c="dimmed">
                      当前筛选下暂无 L1 认知条目
                    </Text>
                  </Paper>
                ) : (
                  <Stack gap="xs">
                    {(l1SubFilter === 'all' || l1SubFilter === 'principle') &&
                      filteredL1.principles.length > 0 && (
                        <Stack gap={6}>
                          <Text size="xs" fw={600} c="dimmed">
                            原则与红线 ({filteredL1.principles.length})
                          </Text>
                          {(layerFilter === 'all' && !expandAllL1InAllMode
                            ? filteredL1.principles.slice(0, 6)
                            : filteredL1.principles
                          ).map((p) => (
                            <Paper
                              key={p.id}
                              withBorder
                              p="xs"
                              radius="md"
                              style={{ cursor: 'pointer', opacity: p.active ? 1 : 0.72 }}
                              onClick={() => openPrincipleItem(p)}
                            >
                              <Group justify="space-between" gap={4} mb={4} wrap="nowrap">
                                <Group gap={4} wrap="wrap" style={{ minWidth: 0 }}>
                                  <Badge size="xs" variant="light" color="violet">
                                    L1 原则
                                  </Badge>
                                  <Badge
                                    size="xs"
                                    variant="light"
                                    color={p.category === 'redline' ? 'red' : 'grape'}
                                  >
                                    {PRINCIPLE_CATEGORY_LABELS[p.category] || p.category}
                                  </Badge>
                                  <Badge size="xs" variant="dot" color="gray">
                                    {REALM_LABELS[p.realm_id || ''] ?? (p.realm_id || '全域通用')}
                                  </Badge>
                                </Group>
                                <Text size="11px" c="dimmed" style={{ flexShrink: 0 }}>
                                  {formatDateShort(p.updated_at)}
                                </Text>
                              </Group>
                              <Text size="xs" fw={600} lineClamp={1} mb={2}>
                                {p.title}
                              </Text>
                              <Text size="xs" c="dimmed" lineClamp={2}>
                                {p.statement}
                              </Text>
                            </Paper>
                          ))}
                        </Stack>
                      )}

                    {(l1SubFilter === 'all' || l1SubFilter === 'memory') &&
                      filteredL1.memories.length > 0 && (
                        <Stack gap={6}>
                          <Text size="xs" fw={600} c="dimmed">
                            重要记忆与拍板 ({filteredL1.memories.length})
                          </Text>
                          {(layerFilter === 'all' && !expandAllL1InAllMode
                            ? filteredL1.memories.slice(0, 6)
                            : filteredL1.memories
                          ).map((m) => (
                            <Paper
                              key={m.id}
                              withBorder
                              p="xs"
                              radius="md"
                              style={{
                                cursor: 'pointer',
                                opacity: m.status === 'superseded' ? 0.72 : 1,
                              }}
                              onClick={() => openMemoryItem(m)}
                            >
                              <Group justify="space-between" gap={4} mb={4} wrap="nowrap">
                                <Group gap={4} wrap="wrap" style={{ minWidth: 0 }}>
                                  <Badge size="xs" variant="light" color="violet">
                                    L1 记忆
                                  </Badge>
                                  <Badge size="xs" variant="light" color="cyan">
                                    {MEMORY_KIND_LABELS[m.kind] || m.kind}
                                  </Badge>
                                  <Badge size="xs" variant="dot" color="gray">
                                    {REALM_LABELS[m.realm_id] ?? (m.realm_id || '全域通用')}
                                  </Badge>
                                  {m.pinned && (
                                    <Badge size="xs" variant="light" color="orange">
                                      置顶
                                    </Badge>
                                  )}
                                </Group>
                                <Text size="11px" c="dimmed" style={{ flexShrink: 0 }}>
                                  {formatDateShort(m.occurred_at || m.updated_at)}
                                </Text>
                              </Group>
                              <Text size="xs" fw={600} lineClamp={1} mb={2}>
                                {m.title}
                              </Text>
                              <Text size="xs" c="dimmed" lineClamp={2}>
                                {m.content}
                              </Text>
                            </Paper>
                          ))}
                        </Stack>
                      )}

                    {(l1SubFilter === 'all' || l1SubFilter === 'entity') &&
                      filteredL1.entities.length > 0 && (
                        <Stack gap={6}>
                          <Text size="xs" fw={600} c="dimmed">
                            星体与脉络 ({filteredL1.entities.length})
                          </Text>
                          {(layerFilter === 'all' && !expandAllL1InAllMode
                            ? filteredL1.entities.slice(0, 6)
                            : filteredL1.entities
                          ).map((e) => (
                            <Paper
                              key={e.id}
                              withBorder
                              p="xs"
                              radius="md"
                              style={{ cursor: 'pointer' }}
                              onClick={() => openEntityItem(e)}
                            >
                              <Group justify="space-between" gap={4} mb={4} wrap="nowrap">
                                <Group gap={4} wrap="wrap" style={{ minWidth: 0 }}>
                                  <Badge size="xs" variant="light" color="violet">
                                    L1 星体
                                  </Badge>
                                  <Badge size="xs" variant="light" color="teal">
                                    {ENTITY_KIND_LABELS[e.kind] || e.kind}
                                  </Badge>
                                  <Badge size="xs" variant="dot" color="gray">
                                    {REALM_LABELS[e.realm_id] ?? (e.realm_id || '全域通用')}
                                  </Badge>
                                </Group>
                                <Text size="11px" c="dimmed" style={{ flexShrink: 0 }}>
                                  {formatDateShort(e.updated_at)}
                                </Text>
                              </Group>
                              <Text size="xs" fw={600} lineClamp={1} mb={2}>
                                {e.name}
                              </Text>
                              {e.summary && (
                                <Text size="xs" c="dimmed" lineClamp={2}>
                                  {e.summary}
                                </Text>
                              )}
                            </Paper>
                          ))}
                        </Stack>
                      )}

                    {layerFilter === 'all' &&
                      !expandAllL1InAllMode &&
                      (filteredL1.principles.length > 6 ||
                        filteredL1.memories.length > 6 ||
                        filteredL1.entities.length > 6) && (
                        <Button
                          size="compact-xs"
                          variant="subtle"
                          color="violet"
                          onClick={() => setExpandAllL1InAllMode(true)}
                        >
                          展开全部 L1 认知条目 ({filteredL1.total})
                        </Button>
                      )}
                  </Stack>
                )}
              </Stack>
            )}

            {showL1Section && showL2Section && <Divider />}

            {/* L2 Knowledge Browse Section */}
            {showL2Section && (
              <Stack gap="sm">
                <Group justify="space-between" align="center">
                  <Group gap={5}>
                    <IconBook2 size={14} color="var(--astr-indigo, #6366f1)" />
                    <Text size="xs" fw={600} c="dimmed">
                      经验与规范库 (L2 · {knowledgeItems.length})
                    </Text>
                  </Group>
                </Group>

                {loadingList ? (
                  <Group justify="center" py="lg">
                    <Loader size="xs" color="indigo" />
                    <Text size="xs" c="dimmed">
                      正在加载识海经验库…
                    </Text>
                  </Group>
                ) : knowledgeItems.length === 0 ? (
                  <Paper withBorder p="md" radius="md" ta="center">
                    <Text size="xs" c="dimmed" mb="xs">
                      {scopeToProject && sessionProjectKey
                        ? `项目「${sessionProjectKey}」暂无活跃 L2 经验条目`
                        : '暂无活跃 L2 经验条目'}
                    </Text>
                    <Group justify="center" gap="xs">
                      {scopeToProject && (
                        <Button
                          size="compact-xs"
                          variant="light"
                          color="gray"
                          onClick={() => setScopeToProject(false)}
                        >
                          查看全部项目
                        </Button>
                      )}
                      <Button
                        size="compact-xs"
                        variant="light"
                        color="indigo"
                        leftSection={<IconPlus size={12} />}
                        onClick={openCreateModal}
                      >
                        记录首条经验
                      </Button>
                    </Group>
                  </Paper>
                ) : (
                  groupedKnowledge.map(([projectLabel, items]) => (
                    <Stack key={projectLabel} gap={6}>
                      <Group gap={6} align="center">
                        <IconFolder size={13} color="var(--astr-muted, #94a3b8)" />
                        <Text size="xs" fw={600} c="dimmed">
                          {projectLabel}
                        </Text>
                        <Badge size="xs" variant="light" color="gray">
                          {items.length}
                        </Badge>
                      </Group>
                      {items.map((item) => {
                        const statusInfo = STATUS_LABELS[item.status]
                        return (
                          <Paper
                            key={item.id}
                            withBorder
                            p="xs"
                            radius="md"
                            style={{
                              cursor: 'pointer',
                              opacity: item.status === 'active' ? 1 : 0.72,
                            }}
                            onClick={() => void openKnowledgeItem(item)}
                          >
                            <Group justify="space-between" gap={4} mb={4} wrap="nowrap">
                              <Group gap={4} wrap="wrap" style={{ minWidth: 0 }}>
                                <Badge
                                  size="xs"
                                  variant="light"
                                  color={KNOWLEDGE_KIND_COLORS[item.kind] || 'indigo'}
                                >
                                  {KNOWLEDGE_KIND_LABELS[item.kind] || item.kind}
                                </Badge>
                                {item.topic_key && (
                                  <Badge size="xs" variant="outline" color="gray" style={{ textTransform: 'none' }}>
                                    {item.topic_key}
                                  </Badge>
                                )}
                                {item.status !== 'active' && statusInfo && (
                                  <Badge size="xs" variant="light" color={statusInfo.color}>
                                    {statusInfo.label}
                                  </Badge>
                                )}
                              </Group>
                              <Text size="11px" c="dimmed" style={{ flexShrink: 0 }}>
                                {formatDateShort(item.verified_at || item.updated_at)}
                              </Text>
                            </Group>
                            <Text size="xs" fw={600} lineClamp={1} mb={2}>
                              {item.title}
                            </Text>
                            <Text size="xs" c="dimmed" lineClamp={2}>
                              {item.l0_summary}
                            </Text>
                          </Paper>
                        )
                      })}
                    </Stack>
                  ))
                )}
              </Stack>
            )}
          </Stack>
        )}
      </ScrollArea>

      {/* Detail Drawer */}
      <Drawer
        opened={drawerOpen}
        onClose={() => setDrawerOpen(false)}
        position="right"
        size="lg"
        title={
          <Group gap="xs" wrap="nowrap">
            <IconBook2 size={16} color="var(--astr-indigo, #6366f1)" />
            <Text size="sm" fw={600} truncate style={{ maxWidth: 360 }}>
              {drawerTarget?.title || '条目详情'}
            </Text>
          </Group>
        }
      >
        {drawerTarget && (
          <Stack gap="sm" style={{ height: 'calc(100vh - 90px)' }}>
            <Group gap={6} wrap="wrap">
              <Badge size="xs" variant="light" color={drawerTarget.layer === 'l2' ? 'indigo' : 'violet'}>
                {drawerTarget.layer === 'l2' ? 'L2 经验库' : 'L1 认知层'}
              </Badge>
              <Badge
                size="xs"
                variant="light"
                color={KNOWLEDGE_KIND_COLORS[drawerTarget.kind] || 'gray'}
              >
                {drawerTarget.itemType === 'knowledge'
                  ? KNOWLEDGE_KIND_LABELS[drawerTarget.kind] || drawerTarget.kind
                  : ITEM_TYPE_LABELS[drawerTarget.itemType] || drawerTarget.kind}
              </Badge>
              <Badge size="xs" variant="light" color={STATUS_LABELS[drawerTarget.status]?.color || 'gray'}>
                {STATUS_LABELS[drawerTarget.status]?.label || drawerTarget.status}
              </Badge>
              {drawerTarget.projectKey && (
                <Badge size="xs" variant="outline" color="gray" style={{ textTransform: 'none' }}>
                  项目: {drawerTarget.projectKey}
                </Badge>
              )}
              {drawerTarget.topicKey && (
                <Badge size="xs" variant="outline" color="indigo" style={{ textTransform: 'none' }}>
                  #{drawerTarget.topicKey}
                </Badge>
              )}
              <Badge size="xs" variant="dot" color="gray">
                {REALM_LABELS[drawerTarget.realmId] ?? (drawerTarget.realmId || '全域通用')}
              </Badge>
            </Group>

            <Group justify="space-between" align="center" wrap="wrap" gap="xs">
              <Text size="xs" c="dimmed">
                核验日期：{formatDateShort(drawerTarget.verifiedAt || drawerTarget.updatedAt)}
                {drawerTarget.updatedAt ? ` · 更新：${formatDateShort(drawerTarget.updatedAt)}` : ''}
              </Text>
              {drawerTarget.itemType === 'knowledge' && (
                <Group gap={6}>
                  <Button
                    size="compact-xs"
                    variant="light"
                    color="teal"
                    leftSection={<IconClockCheck size={13} />}
                    loading={updatingStatus}
                    onClick={() => void handleVerifyKnowledge()}
                  >
                    核验刷新
                  </Button>
                  <Button
                    size="compact-xs"
                    variant="light"
                    color={drawerTarget.status === 'active' ? 'yellow' : 'indigo'}
                    leftSection={
                      drawerTarget.status === 'active' ? (
                        <IconArchive size={13} />
                      ) : (
                        <IconArchiveOff size={13} />
                      )
                    }
                    loading={updatingStatus}
                    onClick={() => void handleToggleStale()}
                  >
                    {drawerTarget.status === 'active' ? '标为过期' : '恢复有效'}
                  </Button>
                </Group>
              )}
            </Group>

            <Paper withBorder p="xs" radius="md" style={{ background: 'var(--astr-surface-muted)' }}>
              <Text size="xs" fw={600} c="dimmed" mb={2}>
                L0 摘要
              </Text>
              <Text size="xs">{drawerTarget.l0Summary}</Text>
              {drawerTarget.l1Overview && (
                <>
                  <Divider my={6} />
                  <Text size="xs" fw={600} c="dimmed" mb={2}>
                    L1 概览
                  </Text>
                  <Text size="xs" style={{ whiteSpace: 'pre-wrap' }}>
                    {drawerTarget.l1Overview}
                  </Text>
                </>
              )}
            </Paper>

            {drawerTarget.tags && drawerTarget.tags.length > 0 && (
              <Group gap={4} wrap="wrap">
                {drawerTarget.tags.map((tag) => (
                  <Badge key={tag} size="xs" variant="light" color="gray" style={{ textTransform: 'none' }}>
                    {tag}
                  </Badge>
                ))}
              </Group>
            )}

            <Divider />

            <ScrollArea style={{ flex: 1, minHeight: 0 }} type="auto">
              {loadingDetail ? (
                <Group gap="xs" py="sm">
                  <Loader size="xs" color="indigo" />
                  <Text size="xs" c="dimmed">
                    正在加载完整正文…
                  </Text>
                </Group>
              ) : (
                <MarkdownContent
                  value={drawerTarget.body || drawerTarget.l1Overview || drawerTarget.l0Summary || '*(暂无详细正文)*'}
                />
              )}
            </ScrollArea>
          </Stack>
        )}
      </Drawer>

      {/* Create L2 Knowledge Modal */}
      <Modal
        opened={createOpen}
        onClose={() => setCreateOpen(false)}
        title="记录经验到识海 (L2)"
        size="lg"
        centered
      >
        <Stack gap="sm">
          <TextInput
            label="经验标题"
            placeholder="例如：Wails 打包版更新门禁排查要点"
            required
            value={formTitle}
            onChange={(e) => setFormTitle(e.currentTarget.value)}
          />
          <Group grow align="flex-start">
            <Select
              label="类型"
              value={formKind}
              allowDeselect={false}
              onChange={(val) => setFormKind((val as NoosphereKnowledgeKind) || 'experience')}
              data={[
                { value: 'experience', label: '排障经验 (experience)' },
                { value: 'pattern', label: '复用模式 (pattern)' },
                { value: 'guide', label: '操作指南 (guide)' },
                { value: 'project_rule', label: '项目规范 (project_rule)' },
                { value: 'reference', label: '技术参考 (reference)' },
              ]}
            />
            <Select
              label="归属领域"
              value={formRealmId}
              allowDeselect={false}
              onChange={(val) => setFormRealmId(val ?? 'realm_work')}
              data={[
                { value: 'realm_work', label: '工作域' },
                { value: 'realm_invest', label: '个人投资域' },
                { value: 'realm_life', label: '生活域' },
                { value: '', label: '全域通用' },
              ]}
            />
          </Group>
          <Group grow align="flex-start">
            <TextInput
              label="项目标识 (project_key)"
              placeholder="留空表示跨项目通用，如 astrorder"
              value={formProjectKey}
              onChange={(e) => setFormProjectKey(e.currentTarget.value)}
            />
            <TextInput
              label="主题键 (topic_key，可选)"
              placeholder="同键写入将自动覆盖防重复，如 wails-release"
              value={formTopicKey}
              onChange={(e) => setFormTopicKey(e.currentTarget.value)}
            />
          </Group>
          <TextInput
            label="一句话摘要 (L0)"
            placeholder="≤120 字精炼摘要，供按需语义召回快速判定相关性"
            required
            value={formSummary}
            onChange={(e) => setFormSummary(e.currentTarget.value)}
          />
          <Textarea
            label="详细正文 (Markdown)"
            placeholder="写下根因、关键约束、标准做法或验证命令（禁止贴入流水账对话原文）"
            required
            minRows={5}
            autosize
            value={formBody}
            onChange={(e) => setFormBody(e.currentTarget.value)}
          />
          <TextInput
            label="标签（可选，逗号分隔）"
            placeholder="例如：release, sqlite, embedding"
            value={formTags}
            onChange={(e) => setFormTags(e.currentTarget.value)}
          />
          <Group justify="flex-end" mt="xs">
            <Button variant="default" size="xs" onClick={() => setCreateOpen(false)}>
              取消
            </Button>
            <Button
              size="xs"
              color="indigo"
              loading={savingKnowledge}
              disabled={!formTitle.trim() || !formSummary.trim() || !formBody.trim()}
              onClick={() => void handleSaveNewKnowledge()}
            >
              保存到识海经验库
            </Button>
          </Group>
        </Stack>
      </Modal>
    </div>
  )
}
