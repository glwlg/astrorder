import {
  useEffect,
  useId,
  useMemo,
  useRef,
  useState,
  type KeyboardEvent,
} from 'react'
import { Popover, Text, UnstyledButton } from '@mantine/core'
import { IconRefresh, IconSearch, IconX } from '@tabler/icons-react'
import { useQuery, useQueryClient } from '@tanstack/react-query'
import { api } from '../../api/client'
import { LightningIcon } from '../../components/workbenchIcons'
import type { Agent, AgentMention, Session } from '../../domain/types'
import './SessionModelControl.css'

export type SkillOrigin = 'workspace' | 'user' | 'official' | 'plugin' | 'system'

export interface PickerSkillItem {
  name: string
  display_name?: string
  description: string
  path?: string
  scope: string
  origin: SkillOrigin
  is_user: boolean
  tier: number
  source?: string
  plugin_id?: string
}

const RECENT_SKILLS_STORAGE_KEY = 'astrorder:recent-skills:v1'
const MAX_RECENT_SKILLS = 12

export function readRecentSkillNames(): string[] {
  try {
    if (typeof localStorage === 'undefined') return []
    const raw = localStorage.getItem(RECENT_SKILLS_STORAGE_KEY)
    if (!raw) return []
    const parsed = JSON.parse(raw)
    if (!Array.isArray(parsed)) return []
    return parsed
      .map((item) => String(item || '').trim().toLowerCase())
      .filter(Boolean)
      .slice(0, MAX_RECENT_SKILLS)
  } catch {
    return []
  }
}

export function recordRecentSkillName(name: string): string[] {
  const clean = name.trim().toLowerCase()
  if (!clean) return readRecentSkillNames()
  const next = [clean, ...readRecentSkillNames().filter((item) => item !== clean)].slice(0, MAX_RECENT_SKILLS)
  try {
    if (typeof localStorage !== 'undefined') {
      localStorage.setItem(RECENT_SKILLS_STORAGE_KEY, JSON.stringify(next))
    }
  } catch {
    // Ignore storage quota / private mode errors.
  }
  return next
}

function normalizePath(p?: string | null): string {
  return (p || '').replace(/\\/g, '/').replace(/\/+$/, '')
}

function classifyMentionSkill(mention: AgentMention, workspace?: string | null): PickerSkillItem {
  const name = mention.name.trim()
  const normPath = normalizePath(mention.path)
  const lowerPath = normPath.toLowerCase()
  const lowerName = name.toLowerCase()
  const normWs = normalizePath(workspace).toLowerCase()

  if (lowerPath.includes('/.system/') || lowerPath.includes('/builtin/skills/')) {
    return {
      name,
      description: mention.description || '',
      path: mention.path,
      scope: 'system',
      origin: 'system',
      is_user: false,
      tier: 4,
      source: 'native',
    }
  }
  if (lowerName === 'astrorder' || lowerName.startsWith('astrorder-')) {
    return {
      name,
      description: mention.description || '',
      path: mention.path,
      scope: 'global',
      origin: 'official',
      is_user: false,
      tier: 3,
      source: 'astrorder',
    }
  }
  if (normWs && lowerPath.startsWith(`${normWs}/`)) {
    return {
      name,
      description: mention.description || '',
      path: mention.path,
      scope: 'workspace',
      origin: 'workspace',
      is_user: true,
      tier: 0,
      source: 'workspace',
    }
  }
  return {
    name,
    description: mention.description || '',
    path: mention.path,
    scope: 'global',
    origin: 'user',
    is_user: true,
    tier: 1,
    source: 'native',
  }
}

export function mergeAndRankSessionSkills(
  sessionSkills: PickerSkillItem[],
  nativeMentions: AgentMention[] = [],
  options?: { query?: string; recentNames?: string[]; workspace?: string | null },
): PickerSkillItem[] {
  const byKey = new Map<string, PickerSkillItem>()
  const upsert = (item: PickerSkillItem) => {
    const key = item.name.trim().toLowerCase()
    if (!key) return
    const existing = byKey.get(key)
    if (!existing) {
      byKey.set(key, item)
      return
    }
    if (item.tier < existing.tier) {
      byKey.set(key, {
        ...item,
        description: item.description || existing.description,
        display_name: item.display_name || existing.display_name,
      })
      return
    }
    if (!existing.description && item.description) {
      byKey.set(key, { ...existing, description: item.description })
    }
  }

  for (const sk of sessionSkills) {
    upsert(sk)
  }
  for (const m of nativeMentions) {
    if (m.kind !== 'skill') continue
    if (m.path?.startsWith('system:')) continue
    upsert(classifyMentionSkill(m, options?.workspace))
  }

  const query = (options?.query || '').trim().toLowerCase()
  const recentOrder = new Map<string, number>()
  ;(options?.recentNames || []).forEach((name, idx) => {
    recentOrder.set(name.toLowerCase(), idx)
  })

  const matchScore = (item: PickerSkillItem): number => {
    if (!query) return 1
    const name = item.name.toLowerCase()
    const display = (item.display_name || '').toLowerCase()
    const desc = (item.description || '').toLowerCase()
    const path = (item.path || '').toLowerCase()
    const source = (item.source || '').toLowerCase()
    if (name === query || (display && display === query)) return 4
    if (name.startsWith(query) || (display && display.startsWith(query))) return 3
    if (name.includes(query) || (display && display.includes(query))) return 2
    if (desc.includes(query) || path.includes(query) || source.includes(query)) return 1
    return 0
  }

  const filtered = Array.from(byKey.values()).filter((item) => matchScore(item) > 0)
  filtered.sort((a, b) => {
    // 1. User's own skills ALWAYS stay ahead of official / plugin / system skills
    if (a.is_user !== b.is_user) return a.is_user ? -1 : 1
    // 2. When actively searching, stronger name match ranks higher inside each ownership partition
    if (query) {
      const diff = matchScore(b) - matchScore(a)
      if (diff !== 0) return diff
    }
    // 3. Tier priority (workspace -> user-custom -> user-installed -> official/plugin -> system)
    if (a.tier !== b.tier) return a.tier - b.tier
    // 4. Recent usage boost within the same tier
    const ra = recentOrder.get(a.name.toLowerCase()) ?? Number.MAX_SAFE_INTEGER
    const rb = recentOrder.get(b.name.toLowerCase()) ?? Number.MAX_SAFE_INTEGER
    if (ra !== rb) return ra - rb
    // 5. Alphabetical fallback
    return a.name.localeCompare(b.name, undefined, { sensitivity: 'base' })
  })

  return filtered
}

export function formatInlineSkillToken(skillName: string, agentKind?: string | null): string {
  const clean = skillName.trim()
  if (!clean) return ''
  const isCodex = agentKind === 'codex' || agentKind === 'codex-ssh'
  return isCodex ? `$${clean}` : `\`${clean}\``
}

export function insertSkillIntoText(
  text: string,
  selection: { start: number; end: number } | null | undefined,
  skillName: string,
  agentKind?: string | null,
): { text: string; caret: number } {
  const token = formatInlineSkillToken(skillName, agentKind)
  if (!token) return { text, caret: text.length }
  const len = text.length
  const rawStart = selection ? selection.start : len
  const rawEnd = selection ? selection.end : len
  const start = Math.max(0, Math.min(len, rawStart))
  const end = Math.max(start, Math.min(len, rawEnd))

  const before = text.slice(0, start)
  const after = text.slice(end)
  const needsLeadingSpace = before.length > 0 && !/(?:\s|[([（【「『、，,：:/])$/.test(before)
  const needsTrailingSpace = after.length === 0 || !/^(?:\s|[)\]）】」』，,。.、；;：:])/.test(after)
  const inserted = `${needsLeadingSpace ? ' ' : ''}${token}${needsTrailingSpace ? ' ' : ''}`

  return {
    text: `${before}${inserted}${after}`,
    caret: before.length + inserted.length,
  }
}

function originBadgeLabel(origin: SkillOrigin): string {
  switch (origin) {
    case 'workspace':
      return '工作区'
    case 'user':
      return '个人'
    case 'official':
      return '官方'
    case 'plugin':
      return '插件'
    case 'system':
      return '系统'
  }
}

interface SkillGroup {
  id: 'user' | 'official_plugin' | 'system'
  label: string
  items: PickerSkillItem[]
}

function groupRankedSkills(items: PickerSkillItem[]): SkillGroup[] {
  const userItems: PickerSkillItem[] = []
  const officialPluginItems: PickerSkillItem[] = []
  const systemItems: PickerSkillItem[] = []

  for (const item of items) {
    if (item.is_user) userItems.push(item)
    else if (item.origin === 'system') systemItems.push(item)
    else officialPluginItems.push(item)
  }

  const groups: SkillGroup[] = []
  if (userItems.length > 0) {
    groups.push({ id: 'user', label: '我的技能', items: userItems })
  }
  if (officialPluginItems.length > 0) {
    groups.push({ id: 'official_plugin', label: '官方与插件', items: officialPluginItems })
  }
  if (systemItems.length > 0) {
    groups.push({ id: 'system', label: '系统内置', items: systemItems })
  }
  return groups
}

export interface ComposerSkillPickerProps {
  session: Session
  agent?: Agent
  nativeMentions?: AgentMention[]
  variant?: 'status-bar' | 'office-chip'
  disabled?: boolean
  onInsertSkill: (skill: PickerSkillItem) => void
}

export function ComposerSkillPicker({
  session,
  agent,
  nativeMentions = [],
  variant = 'status-bar',
  disabled = false,
  onInsertSkill,
}: ComposerSkillPickerProps) {
  const [opened, setOpened] = useState(false)
  const [query, setQuery] = useState('')
  const [activeIndex, setActiveIndex] = useState(0)
  const [recentNames, setRecentNames] = useState<string[]>(() => readRecentSkillNames())
  const [liveStatus, setLiveStatus] = useState('')
  const [refreshing, setRefreshing] = useState(false)
  const triggerRef = useRef<HTMLButtonElement | null>(null)
  const searchInputRef = useRef<HTMLInputElement | null>(null)
  const listRef = useRef<HTMLDivElement | null>(null)
  const queryClient = useQueryClient()
  const baseId = useId()
  const searchInputId = `${baseId}-search`
  const listboxId = `${baseId}-listbox`

  const queryKey = useMemo(
    () => [
      'astrorder',
      'session-skills',
      session.agent_id,
      agent?.kind || '',
      session.connection_id || '',
      session.workspace || '',
    ],
    [session.agent_id, agent?.kind, session.connection_id, session.workspace],
  )

  const [prefetchReady, setPrefetchReady] = useState(false)
  useEffect(() => {
    if (!session.id || disabled) {
      setPrefetchReady(false)
      return
    }
    if (opened) {
      setPrefetchReady(true)
      return
    }
    setPrefetchReady(false)
    const timer = window.setTimeout(() => setPrefetchReady(true), 220)
    return () => window.clearTimeout(timer)
  }, [disabled, opened, session.id])

  // Prefetch shortly after session switch settles so clicking 「技能」 opens instantly
  // without competing with transcript render during the initial switch frame.
  const skillsQuery = useQuery({
    queryKey,
    queryFn: () =>
      api.getSessionSkills({
        agent_id: session.agent_id,
        agent_kind: agent?.kind,
        connection_id: session.connection_id,
        workspace: session.workspace,
      }),
    enabled: Boolean(session.id) && !disabled && (opened || prefetchReady),
    staleTime: 5 * 60_000,
    placeholderData: (previous) => previous,
    refetchOnWindowFocus: false,
    retry: false,
  })

  const rankedSkills = useMemo(
    () =>
      mergeAndRankSessionSkills(skillsQuery.data?.items || [], nativeMentions, {
        query,
        recentNames,
        workspace: session.workspace,
      }),
    [skillsQuery.data?.items, nativeMentions, query, recentNames, session.workspace],
  )

  const groups = useMemo(() => groupRankedSkills(rankedSkills), [rankedSkills])

  useEffect(() => {
    setActiveIndex(0)
  }, [query, opened])

  useEffect(() => {
    if (!opened) return
    const raf = requestAnimationFrame(() => {
      searchInputRef.current?.focus()
    })
    return () => cancelAnimationFrame(raf)
  }, [opened])

  useEffect(() => {
    if (!opened || !query.trim() || skillsQuery.isPending) {
      setLiveStatus('')
      return
    }
    const timer = window.setTimeout(() => {
      setLiveStatus(`找到 ${rankedSkills.length} 个匹配技能`)
    }, 220)
    return () => window.clearTimeout(timer)
  }, [opened, query, rankedSkills.length, skillsQuery.isPending])

  useEffect(() => {
    if (!opened || rankedSkills.length === 0) return
    const clamped = Math.min(activeIndex, rankedSkills.length - 1)
    const activeEl = listRef.current?.querySelector<HTMLElement>(`[data-skill-idx="${clamped}"]`)
    activeEl?.scrollIntoView?.({ block: 'nearest' })
  }, [activeIndex, opened, rankedSkills.length])

  const clampedActiveIndex = rankedSkills.length > 0 ? Math.min(activeIndex, rankedSkills.length - 1) : -1
  const activeOptionId = clampedActiveIndex >= 0 ? `${baseId}-opt-${clampedActiveIndex}` : undefined

  const handleRefresh = async () => {
    if (refreshing) return
    setRefreshing(true)
    try {
      const fresh = await api.getSessionSkills({
        agent_id: session.agent_id,
        agent_kind: agent?.kind,
        connection_id: session.connection_id,
        workspace: session.workspace,
        refresh: true,
      })
      queryClient.setQueryData(queryKey, fresh)
    } catch {
      void skillsQuery.refetch()
    } finally {
      setRefreshing(false)
    }
  }

  const commitSkill = (item: PickerSkillItem) => {
    setRecentNames(recordRecentSkillName(item.name))
    setOpened(false)
    setQuery('')
    onInsertSkill(item)
  }

  const handleSearchKeyDown = (event: KeyboardEvent<HTMLInputElement>) => {
    if (event.key === 'ArrowDown') {
      if (rankedSkills.length === 0) return
      event.preventDefault()
      setActiveIndex((prev) => (prev + 1) % rankedSkills.length)
      return
    }
    if (event.key === 'ArrowUp') {
      if (rankedSkills.length === 0) return
      event.preventDefault()
      setActiveIndex((prev) => (prev - 1 + rankedSkills.length) % rankedSkills.length)
      return
    }
    if (event.key === 'Home' && !query) {
      if (rankedSkills.length === 0) return
      event.preventDefault()
      setActiveIndex(0)
      return
    }
    if (event.key === 'End' && !query) {
      if (rankedSkills.length === 0) return
      event.preventDefault()
      setActiveIndex(rankedSkills.length - 1)
      return
    }
    if (event.key === 'Enter') {
      if (clampedActiveIndex >= 0 && rankedSkills[clampedActiveIndex]) {
        event.preventDefault()
        commitSkill(rankedSkills[clampedActiveIndex])
      }
      return
    }
    if (event.key === 'Escape') {
      event.preventDefault()
      if (query) {
        setQuery('')
      } else {
        setOpened(false)
        requestAnimationFrame(() => triggerRef.current?.focus())
      }
    }
  }

  const triggerClassName =
    variant === 'office-chip'
      ? 'office-tool-chip composer-skill-office-chip'
      : 'composer-workspace-pill composer-skill-pill'

  const isBusy = refreshing || skillsQuery.isFetching
  let flatIndex = 0

  return (
    <Popover
      opened={opened}
      onChange={(next) => {
        setOpened(next)
        if (!next) setQuery('')
      }}
      width={368}
      position="top-start"
      offset={8}
      shadow="md"
      transitionProps={{ duration: 100 }}
      middlewares={{
        flip: true,
        shift: { padding: 12 },
      }}
    >
      <Popover.Target>
        <UnstyledButton
          ref={triggerRef}
          type="button"
          className={triggerClassName}
          aria-expanded={opened}
          aria-label="技能"
          title="搜索并将技能名称插入输入框光标处"
          disabled={disabled}
          onClick={() => setOpened((o) => !o)}
        >
          <LightningIcon size={variant === 'office-chip' ? 13 : 14} aria-hidden="true" />
          <span>技能</span>
        </UnstyledButton>
      </Popover.Target>

      <Popover.Dropdown
        className="codex-model-popover-dropdown composer-skill-popover"
        role="dialog"
        aria-label="插入技能"
      >
        <div className="composer-skill-search-bar">
          <label htmlFor={searchInputId} className="composer-skill-sr-only">
            搜索技能
          </label>
          <IconSearch size={14} className="composer-skill-search-icon" aria-hidden="true" />
          <input
            ref={searchInputRef}
            id={searchInputId}
            type="text"
            className="composer-skill-search-input"
            placeholder="搜索技能名称或用途…"
            autoComplete="off"
            spellCheck={false}
            role="combobox"
            aria-autocomplete="list"
            aria-expanded={opened}
            aria-controls={listboxId}
            aria-activedescendant={activeOptionId}
            value={query}
            onChange={(e) => setQuery(e.currentTarget.value)}
            onKeyDown={handleSearchKeyDown}
          />
          {query && (
            <button
              type="button"
              className="composer-skill-icon-btn"
              aria-label="清空搜索"
              onClick={() => {
                setQuery('')
                searchInputRef.current?.focus()
              }}
            >
              <IconX size={13} aria-hidden="true" />
            </button>
          )}
          <button
            type="button"
            className="composer-skill-icon-btn"
            aria-label="刷新技能列表"
            title="重新扫描工作区与本机技能"
            disabled={isBusy}
            onClick={() => void handleRefresh()}
          >
            <IconRefresh
              size={13}
              className={isBusy ? 'astrorder-spin' : undefined}
              aria-hidden="true"
            />
          </button>
        </div>

        <div className="composer-skill-sr-only" aria-live="polite" aria-atomic="true">
          {liveStatus}
        </div>

        <div
          ref={listRef}
          id={listboxId}
          role="listbox"
          aria-label="可用技能列表"
          className="composer-skill-list"
        >
          {skillsQuery.isPending && rankedSkills.length === 0 ? (
            <div className="composer-skill-empty">
              <Text size="xs" c="dimmed">
                正在读取当前工作区与本机技能…
              </Text>
            </div>
          ) : skillsQuery.isError && rankedSkills.length === 0 ? (
            <div className="composer-skill-empty">
              <Text size="xs" c="dimmed">
                读取技能列表失败
              </Text>
              <button
                type="button"
                className="composer-skill-link-btn"
                onClick={() => void handleRefresh()}
              >
                重试
              </button>
            </div>
          ) : rankedSkills.length === 0 ? (
            <div className="composer-skill-empty">
              <Text size="xs" c="dimmed">
                {query.trim() ? `未找到匹配「${query.trim()}」的技能` : '当前环境暂未发现可用技能'}
              </Text>
              {query.trim() && (
                <button
                  type="button"
                  className="composer-skill-link-btn"
                  onClick={() => {
                    setQuery('')
                    searchInputRef.current?.focus()
                  }}
                >
                  清空搜索
                </button>
              )}
            </div>
          ) : (
            groups.map((group) => (
              <div key={group.id} className="composer-skill-group" role="group" aria-label={group.label}>
                <div className="composer-skill-group-header">
                  <span>{group.label}</span>
                  <span className="composer-skill-group-count">{group.items.length}</span>
                </div>
                {group.items.map((item) => {
                  const idx = flatIndex++
                  const isActive = idx === clampedActiveIndex
                  const optId = `${baseId}-opt-${idx}`
                  const showDisplay = Boolean(
                    item.display_name && item.display_name.toLowerCase() !== item.name.toLowerCase(),
                  )
                  return (
                    <button
                      key={`${item.origin}:${item.name}`}
                      id={optId}
                      type="button"
                      role="option"
                      aria-selected={isActive}
                      data-skill-idx={idx}
                      data-active={isActive ? 'true' : undefined}
                      className={`composer-skill-option${isActive ? ' is-active' : ''}`}
                      onMouseEnter={() => setActiveIndex(idx)}
                      onClick={() => commitSkill(item)}
                    >
                      <span className="composer-skill-option-body">
                        <span className="composer-skill-option-top">
                          <span className="composer-skill-option-name">{item.name}</span>
                          {showDisplay && (
                            <span className="composer-skill-option-display">{item.display_name}</span>
                          )}
                          <span className={`composer-skill-origin-tag is-${item.origin}`}>
                            {originBadgeLabel(item.origin)}
                          </span>
                        </span>
                        {item.description && (
                          <span className="composer-skill-option-desc">{item.description}</span>
                        )}
                      </span>
                    </button>
                  )
                })}
              </div>
            ))
          )}
        </div>

        <div className="composer-skill-footer">
          <span className="composer-skill-hint" aria-hidden="true">
            ↑↓ 切换 · Enter 插入到输入框 · Esc 关闭
          </span>
        </div>
      </Popover.Dropdown>
    </Popover>
  )
}
