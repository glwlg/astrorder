import { memo, useEffect, useLayoutEffect, useMemo, useRef, useState, type CSSProperties, type MouseEvent as ReactMouseEvent, type TouchEvent as ReactTouchEvent } from 'react'
import { createPortal } from 'react-dom'
import { IconArchive, IconArchiveOff, IconBriefcase, IconChevronDown, IconChevronRight, IconCode, IconDotsVertical, IconPlus, IconRobot } from '@tabler/icons-react'
import {
  CopyDocsIcon,
  DatabaseIcon,
  DesktopIcon,
  EditPencilIcon,
  GitBranchIcon,
  HandoffTransferIcon,
  PinThumbtackIcon,
  TrashBinIcon,
} from '../../components/workbenchIcons'
import type { Agent, Session } from '../../domain/types'
import type { MessageSearchHit } from '../../api/client'
import { sessionHandoffTargets } from '../../domain/handoff'
import { scopeKey } from '../../domain/semantics'
import { displaySessionTitle, formatRelativeTime, resolveSessionDisplayTitle, sessionActivityStatus, type ProjectGroup } from '../../components/sessionRailModel'
import { ProjectGlyph, projectAppearanceColor, type ProjectAppearanceMap } from '../../components/projectAppearance'
import { useAstrorderStore } from '../../state/store'
import { useShallow } from 'zustand/react/shallow'
import './mobileMessageMenu.css'
import { SessionActivityBorder } from '../../components/AnimatedStatus'
import { AgentBrandIcon } from '../../components/AgentBrandIcon'
import { StatusDot } from '../../components/Status'
import { useSessionUnread } from '../../hooks/useSessionUnread'
import { findBotForWorkspace, useBotsOptional } from '../bots/useBots'
import { useIsOfficeProfile } from '../office/appProfile'
import { isProjectInOfficeMode, setProjectOfficeMode, useOfficeModeRegistry } from '../office/officeWorkspaceMode'
import { hapticFeedback } from './mobileGestures'

type SessionMenu = { session: Session; x: number; y: number }
type ProjectMenu = { project: ProjectGroup; x: number; y: number }

export const MobileSessionDrawer = memo(function MobileSessionDrawer({ groups, archivedSessions = [], pins, pinnedProjects, selectedKey, appearance, onSelect, onPrefetchSession, onPin, onPinProject, onCreate, onRenameProject, onDeleteProject, onDeleteSession, onArchiveSession, onUnarchiveSession, onManageProjectDatabase, onCopyProjectPath, onOpenBot, onToggleProjectOfficeMode, agents, onHandoffSession, onRenameSession, onCopySessionId, onForkSession, onForkWorktreeSession, isSearching, searchHits, searchLoading, onSelectSearchHit }: {
  groups: ProjectGroup[]; archivedSessions?: Session[]; pins: Record<string, boolean>; selectedKey: string; appearance: ProjectAppearanceMap
  onSelect: (session: Session) => void; onPrefetchSession?: (session: Session) => void; onPin: (session: Session) => void
  pinnedProjects: string[]; onPinProject: (project: ProjectGroup) => void
  onCreate?: (project: ProjectGroup) => void
  onRenameProject?: (project: ProjectGroup) => void
  onDeleteProject?: (project: ProjectGroup, event?: { clientX: number; clientY: number }) => void
  onDeleteSession?: (session: Session, event?: { clientX: number; clientY: number }) => void
  onArchiveSession?: (session: Session) => void
  onUnarchiveSession?: (session: Session) => void
  onManageProjectDatabase?: (project: ProjectGroup) => void
  onCopyProjectPath?: (project: ProjectGroup) => void
  onOpenBot?: (botId: string) => void
  onToggleProjectOfficeMode?: (project: ProjectGroup, nextOffice: boolean) => void
  agents?: Record<string, Agent>
  onHandoffSession?: (session: Session) => void
  onRenameSession?: (session: Session) => void
  onCopySessionId?: (session: Session) => void
  onForkSession?: (session: Session) => void
  onForkWorktreeSession?: (session: Session) => void
  isSearching?: boolean
  searchHits?: MessageSearchHit[]
  searchLoading?: boolean
  onSelectSearchHit?: (hit: MessageSearchHit) => void
}) {
  const [collapsed, setCollapsed] = useState<Record<string, boolean>>(() => {
    try {
      return JSON.parse(localStorage.getItem('astrorder:mobile-collapsed-projects') || '{}')
    } catch {
      return {}
    }
  })
  const { isUnread } = useSessionUnread()
  const [expanded, setExpanded] = useState<Record<string, boolean>>({})
  const [pinnedExpanded, setPinnedExpanded] = useState(false)
  const [archivedExpanded, setArchivedExpanded] = useState(false)
  const [sessionMenu, setSessionMenu] = useState<SessionMenu | null>(null)
  const [projectMenu, setProjectMenu] = useState<ProjectMenu | null>(null)
  const suppressSelect = useRef(false)
  const hold = useRef<ReturnType<typeof setTimeout> | null>(null)
  const menuRef = useRef<HTMLDivElement>(null)
  const commands = useAstrorderStore(useShallow((state) => state.commands))
  const officeModeRegistry = useOfficeModeRegistry()
  const isOfficeProfile = useIsOfficeProfile()
  const registeredBots = useBotsOptional()
  const botForGroup = (project: ProjectGroup) =>
    findBotForWorkspace(
      registeredBots,
      project.workspace,
      project.sessions[0]?.connection_id || (project.agentId ? agents?.[project.agentId]?.connection_id : undefined),
    )
  const sessionToGroupMap = useMemo(() => {
    const map = new Map<string, ProjectGroup>()
    for (const group of groups) {
      for (const session of group.sessions) {
        map.set(scopeKey(session.agent_id, session.id), group)
      }
    }
    return map
  }, [groups])
  const currentProjectKey =
    groups.find((group) => group.sessions.some((session) => scopeKey(session.agent_id, session.id) === selectedKey))?.key
    ?? groups[0]?.key
  const isCollapsed = (key: string) => {
    if (isSearching) return false
    return collapsed[key] ?? key !== currentProjectKey
  }
  const toggleCollapsed = (key: string) => {
    const nextState = !isCollapsed(key)
    setCollapsed((prev) => {
      const next = { ...prev, [key]: nextState }
      try {
        localStorage.setItem('astrorder:mobile-collapsed-projects', JSON.stringify(next))
      } catch {}
      return next
    })
  }
  const pinned = groups.flatMap((group) => group.sessions).filter((session) => pins[scopeKey(session.agent_id, session.id)])
  const selectedPinnedIndex = pinned.findIndex((session) => scopeKey(session.agent_id, session.id) === selectedKey)
  const showAllPinned = Boolean(isSearching) || pinnedExpanded || pinned.length <= 4 || selectedPinnedIndex >= 4
  const visiblePinned = showAllPinned ? pinned : pinned.slice(0, 4)
  const cancelHold = () => { if (hold.current) clearTimeout(hold.current); hold.current = null }
  useEffect(() => () => cancelHold(), [])
  useLayoutEffect(() => {
    const anchor = sessionMenu || projectMenu
    if (!anchor) return
    const update = () => {
      const menu = menuRef.current
      if (!menu) return
      const viewport = window.visualViewport
      const height = menu.getBoundingClientRect().height
      const topEdge = (viewport?.offsetTop || 0) + 12
      const top = sessionMenu ? anchor.y - height - 8 : anchor.y + 8
      menu.style.top = `${Math.max(topEdge, Math.min(top, topEdge + (viewport?.height || window.innerHeight) - height - 24))}px`
    }
    update()
    window.addEventListener('resize', update)
    window.visualViewport?.addEventListener('resize', update)
    return () => { window.removeEventListener('resize', update); window.visualViewport?.removeEventListener('resize', update) }
  }, [sessionMenu, projectMenu])
  useEffect(() => {
    if (!sessionMenu && !projectMenu) return
    const close = (event: PointerEvent) => {
      const target = event.target as HTMLElement | null
      if (target?.closest('[role="menu"]')) return
      setSessionMenu(null)
      setProjectMenu(null)
    }
    document.addEventListener('pointerdown', close, true)
    return () => document.removeEventListener('pointerdown', close, true)
  }, [sessionMenu, projectMenu])

  const openSessionMenu = (session: Session, x: number, y: number) => {
    cancelHold()
    suppressSelect.current = true
    setProjectMenu(null)
    setSessionMenu({ session, x, y })
    hapticFeedback(20)
  }

  const handoffTargets = (session: Session) => sessionHandoffTargets(session, agents || {})

  const row = (session: Session) => {
    const key = scopeKey(session.agent_id, session.id)
    const title = displaySessionTitle(session)
    const activityStatus = sessionActivityStatus(session, commands)
    const isRunning = activityStatus === 'running'
    const parentGroup = sessionToGroupMap.get(key)
    const projectCustom = (parentGroup && appearance[parentGroup.key]) ||
      appearance[session.project_id || ''] ||
      (session.project_id ? appearance[`project:${session.project_id}`] : undefined)
    const resolvedAccent = projectAppearanceColor(projectCustom)
    return <div
      className={`m-session-row m-hold ${key === selectedKey ? 'selected' : ''} ${isRunning ? 'is-running' : ''}`}
      key={key}
      style={{
        '--session-running-color': resolvedAccent || (session.agent_id.includes('codex') ? 'var(--astr-teal, #12b886)' : 'var(--astr-indigo, #5b6cff)'),
      } as CSSProperties}
    >
      <SessionActivityBorder status={activityStatus} />
      <button
        aria-label={title}
        onClick={() => {
          if (suppressSelect.current) { suppressSelect.current = false; return }
          onSelect(session)
        }}
        onContextMenu={(event: ReactMouseEvent<HTMLButtonElement>) => {
          event.preventDefault()
          openSessionMenu(session, event.clientX, event.clientY)
        }}
        onPointerEnter={() => onPrefetchSession?.(session)}
        onTouchStart={(event: ReactTouchEvent<HTMLButtonElement>) => {
          onPrefetchSession?.(session)
          cancelHold()
          suppressSelect.current = false
          const point = event.touches[0]
          hold.current = setTimeout(() => {
            openSessionMenu(session, point.clientX, point.clientY)
            hapticFeedback(20)
          }, 500)
        }}
        onTouchMove={cancelHold}
        onTouchEnd={cancelHold}
        onTouchCancel={cancelHold}
      >
        {agents?.[session.agent_id] && (
          <span className="m-session-icon" aria-hidden="true">
            <AgentBrandIcon kind={agents[session.agent_id].kind} size={15} />
          </span>
        )}
        {parentGroup && appearance[parentGroup.key]?.icon && (
          <ProjectGlyph
            iconName={appearance[parentGroup.key]?.icon}
            colorName={appearance[parentGroup.key]?.color}
            size={13}
            style={{ opacity: 0.85 }}
          />
        )}
        <span>{title}</span>
        <small>{formatRelativeTime(session.updated_at)}</small>
        {activityStatus === 'idle' && isUnread(key) ? <StatusDot status="unread" /> : activityStatus !== 'idle' && <StatusDot status={activityStatus} />}
      </button>
      <button className="m-session-more" aria-label={`会话操作 ${title}`} onClick={event => {
        event.stopPropagation()
        cancelHold()
        suppressSelect.current = false
        setProjectMenu(null)
        const rect = event.currentTarget.getBoundingClientRect()
        setSessionMenu({ session, x: rect.right, y: rect.bottom })
      }}><IconDotsVertical size={16} /></button>
    </div>
  }

  return <div className="m-project-list">
    {!!pinned.length && (
      <section className="m-pinned-sessions" aria-label="置顶会话">
        <h3><PinThumbtackIcon size={16} />置顶会话</h3>
        {visiblePinned.map(row)}
        {pinned.length > 4 && !isSearching && (
          <button
            className="m-disclosure-chip"
            onClick={() => setPinnedExpanded((prev) => !prev)}
            aria-label={showAllPinned ? '收起置顶会话' : `展开剩余 ${pinned.length - visiblePinned.length} 个置顶会话`}
          >
            <IconChevronDown
              size={14}
              style={{
                transform: showAllPinned ? 'rotate(180deg)' : 'none',
                transition: 'transform 0.2s cubic-bezier(0.16, 1, 0.3, 1)',
              }}
            />
            <span>{showAllPinned ? '收起置顶' : `展开全部置顶 (${pinned.length - visiblePinned.length})`}</span>
          </button>
        )}
      </section>
    )}
    {groups.map((project) => {
      const regular = project.sessions.filter((session) => !pins[scopeKey(session.agent_id, session.id)])
      const collapsedNow = isCollapsed(project.key)
      const selectedIndex = regular.findIndex((session) => scopeKey(session.agent_id, session.id) === selectedKey)
      const showAll = expanded[project.key] || selectedIndex >= 5
      const visible = showAll ? regular : regular.slice(0, 5)
      const matchedBot = botForGroup(project)
      const isProjectExplicitOffice = isProjectInOfficeMode(officeModeRegistry, project.key, project.workspace)
      return <section key={project.key}>
        <div className="m-project">
          <button
            className="m-project-toggle"
            aria-expanded={!collapsedNow}
            aria-label={project.label}
            onClick={() => toggleCollapsed(project.key)}
          >
            {collapsedNow ? <IconChevronRight size={15} /> : <IconChevronDown size={15} />}
            <ProjectGlyph iconName={appearance[project.key]?.icon} colorName={appearance[project.key]?.color} size={16} />
            <b>{project.label}</b>
            {matchedBot && (
              <span
                className="m-project-tag m-project-tag--bot"
                title={`已注册为 Bot：${matchedBot.name}`}
              >
                Bot
              </span>
            )}
            {!isOfficeProfile && isProjectExplicitOffice && (
              <span
                className="m-project-tag m-project-tag--office"
                title="办公空间模式（已隐藏 Git / 终端 / 数据库等开发工具）"
              >
                办公
              </span>
            )}
            {project.remoteLabel && <small>{project.remoteLabel}</small>}
            <span className="m-project-count">{project.sessionCount}</span>
            {pinnedProjects.includes(project.key) && <PinThumbtackIcon size={15} aria-label="已置顶" />}
          </button>
          <button
            className="m-project-more"
            aria-label={`项目操作 ${project.label}`}
            onClick={(event) => {
              event.stopPropagation()
              setSessionMenu(null)
              const rect = event.currentTarget.getBoundingClientRect()
              setProjectMenu({ project, x: rect.right, y: rect.bottom })
            }}
          >
            <IconDotsVertical size={16} />
          </button>
        </div>
        {!collapsedNow && <div className="m-project-sessions">
          {visible.map(row)}
          {regular.length > 5 && (
            <button
              className="m-disclosure-chip"
              onClick={() => setExpanded((prev) => ({ ...prev, [project.key]: !prev[project.key] }))}
              aria-label={showAll ? '收起更多会话' : `展开剩余 ${regular.length - 5} 个会话`}
            >
              <IconChevronDown
                size={14}
                style={{
                  transform: showAll ? 'rotate(180deg)' : 'none',
                  transition: 'transform 0.2s cubic-bezier(0.16, 1, 0.3, 1)',
                }}
              />
              <span>{showAll ? '收起会话' : `展开更多 (${regular.length - 5})`}</span>
            </button>
          )}
        </div>}
      </section>
    })}
    {archivedSessions.length > 0 && (
      <section className="m-archived-sessions" aria-label="已归档会话">
        <div className="m-project">
          <button
            type="button"
            className="m-project-toggle"
            aria-expanded={archivedExpanded || Boolean(isSearching)}
            aria-label={`已归档 (${archivedSessions.length})`}
            onClick={() => setArchivedExpanded((prev) => !prev)}
          >
            {archivedExpanded || isSearching ? <IconChevronDown size={15} /> : <IconChevronRight size={15} />}
            <IconArchive size={15} aria-hidden="true" />
            <b>已归档</b>
            <span>{archivedSessions.length}</span>
          </button>
        </div>
        {(archivedExpanded || isSearching) && (
          <div className="m-project-sessions">
            {archivedSessions.map(row)}
          </div>
        )}
      </section>
    )}
    {isSearching && (searchLoading || (searchHits && searchHits.length > 0)) && (
      <section className="m-msg-search-section" aria-label="历史消息命中">
        <div className="m-msg-search-head">
          <span>历史消息命中</span>
          <span>{searchLoading ? '检索中…' : `${searchHits?.length || 0} 条`}</span>
        </div>
        {searchHits?.map((hit) => (
          <button
            key={`${hit.agent_id}:${hit.session_id}:${hit.id}`}
            type="button"
            className="m-msg-search-hit"
            onClick={() => onSelectSearchHit?.(hit)}
          >
            <span className="m-msg-search-hit-top">
              <span style={{ display: 'inline-flex', alignItems: 'center', gap: 6, minWidth: 0 }}>
                <AgentBrandIcon kind={hit.agent_kind || agents?.[hit.agent_id]?.kind} size={14} />
                <span style={{ overflow: 'hidden', textOverflow: 'ellipsis', whiteSpace: 'nowrap' }}>
                  {resolveSessionDisplayTitle(useAstrorderStore.getState().sessions, hit.agent_id, hit.session_id, {
                    title: hit.session_title,
                    workspace: hit.workspace,
                  })}
                </span>
              </span>
              <span className="m-msg-search-hit-time">{formatRelativeTime(hit.created_at)}</span>
            </span>
            <span className="m-msg-search-hit-snippet">{hit.role === 'user' ? '我：' : '回复：'}{hit.snippet}</span>
          </button>
        ))}
      </section>
    )}
    {sessionMenu && createPortal(
      <div ref={menuRef} role="menu" aria-label="会话操作" className="m-message-popover m-drawer-menu" style={{ '--menu-x': `${sessionMenu.x - 114}px` } as CSSProperties}>
        <button role="menuitem" onClick={() => { onPin(sessionMenu.session); setSessionMenu(null) }}>
          <PinThumbtackIcon size={18} />
          {pins[scopeKey(sessionMenu.session.agent_id, sessionMenu.session.id)] ? '取消置顶' : '置顶'}
        </button>
        {onRenameSession && (
          <button role="menuitem" onClick={() => { onRenameSession(sessionMenu.session); setSessionMenu(null) }}>
            <EditPencilIcon size={18} />重命名
          </button>
        )}
        {onCopySessionId && (
          <button role="menuitem" onClick={() => { onCopySessionId(sessionMenu.session); setSessionMenu(null) }}>
            <CopyDocsIcon size={18} />复制 ID
          </button>
        )}
        {onForkSession && agents?.[sessionMenu.session.agent_id]?.kind !== 'antigravity' && agents?.[sessionMenu.session.agent_id]?.kind !== 'antigravity-ssh' && (
          <button role="menuitem" onClick={() => { onForkSession(sessionMenu.session); setSessionMenu(null) }}>
            <DesktopIcon size={18} />创建聊天分支
          </button>
        )}
        {onForkWorktreeSession && agents?.[sessionMenu.session.agent_id]?.kind !== 'antigravity' && agents?.[sessionMenu.session.agent_id]?.kind !== 'antigravity-ssh' && (
          <button role="menuitem" onClick={() => { onForkWorktreeSession(sessionMenu.session); setSessionMenu(null) }}>
            <GitBranchIcon size={18} />在新工作树中创建分支
          </button>
        )}
        {onHandoffSession && handoffTargets(sessionMenu.session).length > 0 && (
          <button
            role="menuitem"
            disabled={sessionMenu.session.status !== 'idle'}
            onClick={() => {
              onHandoffSession(sessionMenu.session)
              setSessionMenu(null)
            }}
          >
            <HandoffTransferIcon size={18} />交接
          </button>
        )}
        {sessionMenu.session.archived && onUnarchiveSession && (
          <button role="menuitem" onClick={() => { onUnarchiveSession(sessionMenu.session); setSessionMenu(null) }}>
            <IconArchiveOff size={18} />取消归档
          </button>
        )}
        {!sessionMenu.session.archived && onArchiveSession && sessionActivityStatus(sessionMenu.session, commands) !== 'running' && sessionActivityStatus(sessionMenu.session, commands) !== 'waiting_approval' && (
          <button role="menuitem" onClick={() => { onArchiveSession(sessionMenu.session); setSessionMenu(null) }}>
            <IconArchive size={18} />归档
          </button>
        )}
        {onDeleteSession && <button role="menuitem" onClick={() => { onDeleteSession(sessionMenu.session, { clientX: sessionMenu.x, clientY: sessionMenu.y }); setSessionMenu(null) }}>
          <TrashBinIcon size={18} />删除
        </button>}
      </div>,
      document.body,
    )}
    {projectMenu && (() => {
      const menuProject = projectMenu.project
      const menuBot = botForGroup(menuProject)
      const menuExplicitOffice = isProjectInOfficeMode(officeModeRegistry, menuProject.key, menuProject.workspace)
      return createPortal(
      <div ref={menuRef} role="menu" aria-label={`项目操作 ${menuProject.label}`} className="m-message-popover m-drawer-menu" style={{ '--menu-x': `${projectMenu.x - 114}px` } as CSSProperties}>
        <button role="menuitem" onClick={() => { onPinProject(menuProject); setProjectMenu(null) }}>
          <PinThumbtackIcon size={18} />
          {pinnedProjects.includes(menuProject.key) ? '取消置顶项目' : '置顶项目'}
        </button>
        {onCreate && <button role="menuitem" onClick={() => { onCreate(menuProject); setProjectMenu(null) }}><IconPlus size={17} />新建会话</button>}
        {menuBot && onOpenBot && (
          <button role="menuitem" onClick={() => { onOpenBot(menuBot.id); setProjectMenu(null) }}>
            <IconRobot size={17} />打开 Bot 工作台
          </button>
        )}
        {onRenameProject && !menuProject.key.startsWith('unmarked:') && (
          <button role="menuitem" onClick={() => { onRenameProject(menuProject); setProjectMenu(null) }}>
            <EditPencilIcon size={18} />重命名项目
          </button>
        )}
        {onCopyProjectPath && menuProject.workspace?.trim() && (
          <button role="menuitem" onClick={() => { onCopyProjectPath(menuProject); setProjectMenu(null) }}>
            <CopyDocsIcon size={18} />复制项目路径
          </button>
        )}
        {!isOfficeProfile && !menuProject.key.startsWith('unmarked:') && (
          <button
            role="menuitem"
            onClick={() => {
              const nextOffice = !menuExplicitOffice
              if (onToggleProjectOfficeMode) {
                onToggleProjectOfficeMode(menuProject, nextOffice)
              } else {
                setProjectOfficeMode({ projectKey: menuProject.key, workspace: menuProject.workspace }, nextOffice)
              }
              setProjectMenu(null)
            }}
          >
            {menuExplicitOffice ? <IconCode size={17} /> : <IconBriefcase size={17} />}
            {menuExplicitOffice ? '切换回开发项目' : '切换为办公空间'}
          </button>
        )}
        {onManageProjectDatabase && !menuExplicitOffice && !menuProject.key.startsWith('unmarked:') && (
          <button role="menuitem" onClick={() => { onManageProjectDatabase(menuProject); setProjectMenu(null) }}>
            <DatabaseIcon size={18} />关联数据库
          </button>
        )}
        {onDeleteProject && !menuProject.key.startsWith('unmarked:') && (
          <button role="menuitem" onClick={(event) => { onDeleteProject(menuProject, event); setProjectMenu(null) }}>
            <TrashBinIcon size={18} />删除项目
          </button>
        )}
      </div>,
      document.body,
    )
    })()}
  </div>
})
