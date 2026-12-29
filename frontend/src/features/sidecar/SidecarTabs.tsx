import { useEffect, useRef, useState } from 'react'
import { createPortal } from 'react-dom'
import { Menu, Tooltip } from '@mantine/core'
import {
  IconArrowDown,
  IconArrowUp,
  IconExternalLink,
  IconLayoutNavbar,
  IconLayoutSidebar,
} from '@tabler/icons-react'
import {
  ArrowLeftIcon,
  ArrowRightIcon,
  BrowserIcon,
  DotsThreeIcon,
  FolderSimpleIcon,
  InfoIcon,
  TerminalWindowIcon,
  XIcon,
} from '../../components/workbenchIcons'
import { artifactViewerRegistry } from './registry'
import { useSidecarStore, type SidecarTab } from './sidecarStore'

export interface SidecarTabsProps {
  tabs: SidecarTab[]
  activeId: string
  dirtyTabs: Record<string, boolean>
  orientation?: 'horizontal' | 'vertical'
  collapsed?: boolean
  onSelect: (tabId: string) => void
  onClose: (tabId: string) => void
  onPopout?: (tabId: string) => void
  onToggleLayout?: () => void
  onCloseOtherTabs?: (tabId: string) => void
  onCloseTabsBefore?: (tabId: string) => void
  onCloseTabsAfter?: (tabId: string) => void
  onCloseAllTabs?: () => void
}

function renderTabIcon(tab: SidecarTab) {
  const viewer = tab.artifact ? artifactViewerRegistry.findViewer(tab.artifact) : null
  if (tab.type === 'details') {
    return <InfoIcon size={15} color="var(--astr-muted)" aria-hidden="true" />
  }
  if (tab.id.startsWith('filetree:')) {
    return <FolderSimpleIcon size={15} weight="duotone" color="var(--astr-blue)" aria-hidden="true" />
  }
  if (tab.id.startsWith('terminal:')) {
    return <TerminalWindowIcon size={15} weight="duotone" color="var(--astr-blue)" aria-hidden="true" />
  }
  if (tab.id.startsWith('browser:')) {
    return <BrowserIcon size={15} weight="duotone" color="var(--astr-blue)" aria-hidden="true" />
  }
  if (viewer?.icon) {
    return <viewer.icon size={14} aria-hidden="true" />
  }
  return <InfoIcon size={15} color="var(--astr-muted)" aria-hidden="true" />
}

export function SidecarTabs({
  tabs,
  activeId,
  dirtyTabs,
  orientation = 'horizontal',
  collapsed = false,
  onSelect,
  onClose,
  onPopout,
  onToggleLayout,
  onCloseOtherTabs,
  onCloseTabsBefore,
  onCloseTabsAfter,
  onCloseAllTabs,
}: SidecarTabsProps) {
  const [contextMenuTabId, setContextMenuTabId] = useState<string | null>(null)
  const [menuOpened, setMenuOpened] = useState(false)
  const [menuPosition, setMenuPosition] = useState<{ x: number; y: number }>({ x: 0, y: 0 })
  const tabsBarRef = useRef<HTMLDivElement>(null)
  const tabButtonRefs = useRef<Record<string, HTMLButtonElement | null>>({})

  const isVertical = orientation === 'vertical'
  const isCompactVertical = isVertical && collapsed

  useEffect(() => {
    const el = tabButtonRefs.current[activeId]
    if (el && typeof el.scrollIntoView === 'function') {
      el.scrollIntoView({ behavior: 'smooth', block: 'nearest', inline: 'nearest' })
    }
  }, [activeId, tabs.length, orientation])

  const storeCloseOtherTabs = useSidecarStore((state) => state.closeOtherTabs)
  const storeCloseTabsToRight = useSidecarStore((state) => state.closeTabsToRight)
  const storeCloseTabsToLeft = useSidecarStore((state) => state.closeTabsToLeft)
  const storeCloseAllTabs = useSidecarStore((state) => state.closeAllTabs)

  const handleCloseOther = onCloseOtherTabs ?? storeCloseOtherTabs
  const handleCloseAfter = onCloseTabsAfter ?? storeCloseTabsToRight
  const handleCloseBefore = onCloseTabsBefore ?? storeCloseTabsToLeft
  const handleCloseAll = onCloseAllTabs ?? storeCloseAllTabs

  const handleWheel = (e: React.WheelEvent<HTMLDivElement>) => {
    if (isVertical || !tabsBarRef.current) return
    if (Math.abs(e.deltaY) > Math.abs(e.deltaX)) {
      e.preventDefault()
      tabsBarRef.current.scrollLeft += e.deltaY
    }
  }

  const handleTabKeyDown = (e: React.KeyboardEvent<HTMLButtonElement>, index: number) => {
    if (tabs.length <= 1) return
    const prevKey = isVertical ? 'ArrowUp' : 'ArrowLeft'
    const nextKey = isVertical ? 'ArrowDown' : 'ArrowRight'
    let nextIndex = -1
    if (e.key === prevKey) {
      nextIndex = (index - 1 + tabs.length) % tabs.length
    } else if (e.key === nextKey) {
      nextIndex = (index + 1) % tabs.length
    } else if (e.key === 'Home') {
      nextIndex = 0
    } else if (e.key === 'End') {
      nextIndex = tabs.length - 1
    }
    if (nextIndex < 0) return
    e.preventDefault()
    const target = tabs[nextIndex]
    if (!target) return
    onSelect(target.id)
    tabButtonRefs.current[target.id]?.focus()
  }

  if (tabs.length === 0) return null

  const targetIndex = contextMenuTabId ? tabs.findIndex((t) => t.id === contextMenuTabId) : -1
  const canCloseBefore = targetIndex > 0
  const canCloseAfter = targetIndex >= 0 && targetIndex < tabs.length - 1
  const canCloseOther = tabs.length > 1
  const targetTab = contextMenuTabId ? tabs.find((t) => t.id === contextMenuTabId) : null

  return (
    <>
      <div
        ref={tabsBarRef}
        role="tablist"
        aria-label="已打开的标签页"
        aria-orientation={orientation}
        onWheel={handleWheel}
        className={`sidecar-tabs-bar${isVertical ? ' is-vertical' : ' is-horizontal'}${isCompactVertical ? ' is-collapsed' : ''}`}
      >
        {tabs.map((tab, index) => {
          const isActive = tab.id === activeId
          const isDirty = Boolean(dirtyTabs[tab.id])

          const tabButton = (
            <button
              ref={(el) => {
                tabButtonRefs.current[tab.id] = el
              }}
              type="button"
              role="tab"
              aria-selected={isActive}
              tabIndex={isActive ? 0 : -1}
              className="sidecar-tab-trigger"
              title={isCompactVertical ? undefined : tab.title}
              onClick={() => onSelect(tab.id)}
              onKeyDown={(e) => handleTabKeyDown(e, index)}
              onAuxClick={(e) => {
                if (e.button === 1 && tab.closable) {
                  e.preventDefault()
                  onClose(tab.id)
                }
              }}
            >
              <span className="sidecar-tab-icon">{renderTabIcon(tab)}</span>
              {!isCompactVertical && (
                <span className="sidecar-tab-title">{tab.title}</span>
              )}
              {isDirty && (
                <Tooltip label="有未保存的修改">
                  <span className="sidecar-tab-dirty" aria-label="有未保存的修改" />
                </Tooltip>
              )}
            </button>
          )

          return (
            <div
              key={tab.id}
              className={`sidecar-tab${isActive ? ' is-active' : ''}${tab.closable ? ' is-closable' : ''}`}
              onContextMenu={(e) => {
                e.preventDefault()
                e.stopPropagation()
                setContextMenuTabId(tab.id)
                setMenuPosition({ x: e.clientX, y: e.clientY })
                setMenuOpened(true)
              }}
            >
              {isCompactVertical ? (
                <Tooltip label={tab.title} position="right" withArrow openDelay={160}>
                  {tabButton}
                </Tooltip>
              ) : (
                tabButton
              )}

              {tab.closable && !isCompactVertical && (
                <button
                  type="button"
                  className="sidecar-tab-close"
                  aria-label={`关闭 ${tab.title}`}
                  title="关闭标签页"
                  onClick={(e) => {
                    e.stopPropagation()
                    onClose(tab.id)
                  }}
                >
                  <XIcon size={12} aria-hidden="true" />
                </button>
              )}
            </div>
          )
        })}
      </div>

      {/* 右键上下文菜单 */}
      {menuOpened && createPortal(
        <Menu
          key={`${menuPosition.x}:${menuPosition.y}`}
          opened
          onChange={setMenuOpened}
          withinPortal
          middlewares={{ flip: true, shift: true }}
          shadow="md"
          width={184}
          position={isVertical ? 'right-start' : 'bottom-start'}
        >
          <Menu.Target>
            <span
              style={{
                position: 'fixed',
                left: menuPosition.x,
                top: menuPosition.y,
                width: 1,
                height: 1,
                visibility: 'hidden',
                pointerEvents: 'none',
              }}
            />
          </Menu.Target>
        <Menu.Dropdown>
          {onToggleLayout && (
            <>
              <Menu.Item
                leftSection={
                  isVertical ? <IconLayoutNavbar size={14} /> : <IconLayoutSidebar size={14} />
                }
                onClick={onToggleLayout}
              >
                {isVertical ? '切换到顶部标签栏' : '切换到左侧竖向标签'}
              </Menu.Item>
              <Menu.Divider />
            </>
          )}
          {onPopout && contextMenuTabId && (
            <>
              <Menu.Item
                leftSection={<IconExternalLink size={14} />}
                onClick={() => {
                  if (contextMenuTabId) onPopout(contextMenuTabId)
                }}
              >
                弹出新窗口
              </Menu.Item>
              <Menu.Divider />
            </>
          )}
          {targetTab?.closable && (
            <Menu.Item
              leftSection={<XIcon size={14} />}
              onClick={() => {
                if (contextMenuTabId) onClose(contextMenuTabId)
              }}
            >
              关闭标签页
            </Menu.Item>
          )}
          <Menu.Item
            leftSection={<DotsThreeIcon size={14} />}
            disabled={!canCloseOther}
            onClick={() => {
              if (contextMenuTabId) handleCloseOther(contextMenuTabId)
            }}
          >
            关闭其他标签页
          </Menu.Item>
          <Menu.Item
            leftSection={isVertical ? <IconArrowDown size={14} /> : <ArrowRightIcon size={14} />}
            disabled={!canCloseAfter}
            onClick={() => {
              if (contextMenuTabId) handleCloseAfter(contextMenuTabId)
            }}
          >
            {isVertical ? '关闭下方标签页' : '关闭右侧标签页'}
          </Menu.Item>
          <Menu.Item
            leftSection={isVertical ? <IconArrowUp size={14} /> : <ArrowLeftIcon size={14} />}
            disabled={!canCloseBefore}
            onClick={() => {
              if (contextMenuTabId) handleCloseBefore(contextMenuTabId)
            }}
          >
            {isVertical ? '关闭上方标签页' : '关闭左侧标签页'}
          </Menu.Item>
          <Menu.Divider />
          <Menu.Item
            color="red"
            leftSection={<XIcon size={14} />}
            onClick={() => handleCloseAll()}
          >
            关闭全部标签页
          </Menu.Item>
        </Menu.Dropdown>
      </Menu>,
        document.body,
      )}
    </>
  )
}
