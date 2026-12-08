import type { ReactNode } from 'react'
import { ActionIcon, Tooltip } from '@mantine/core'
import {
  IconExternalLink,
  IconLayoutNavbar,
  IconLayoutSidebar,
  IconLayoutSidebarLeftCollapse,
  IconLayoutSidebarLeftExpand,
} from '@tabler/icons-react'
import { PlusIcon, SidebarSimpleIcon } from '../../components/workbenchIcons'
import { SidecarTabs } from './SidecarTabs'
import type { SidecarTab } from './sidecarStore'
import './SidecarHeader.css'

export interface SidecarHeaderProps {
  tabs: SidecarTab[]
  activeId: string
  dirtyTabs: Record<string, boolean>
  orientation?: 'horizontal' | 'vertical'
  collapsed?: boolean
  onToggleLayout?: () => void
  onToggleCollapsed?: () => void
  onSelect: (tabId: string) => void
  onCloseTab: (tabId: string) => void
  onCloseOtherTabs?: (tabId: string) => void
  onCloseTabsBefore?: (tabId: string) => void
  onCloseTabsAfter?: (tabId: string) => void
  onCloseAllTabs?: () => void
  onPopoutTab?: (tabId: string) => void
  onNewPanel?: () => void
  onClose?: () => void
  closeLabel?: string
  extraAction?: ReactNode
}

export function SidecarHeader({
  tabs,
  activeId,
  dirtyTabs,
  orientation = 'horizontal',
  collapsed = false,
  onToggleLayout,
  onToggleCollapsed,
  onSelect,
  onCloseTab,
  onCloseOtherTabs,
  onCloseTabsBefore,
  onCloseTabsAfter,
  onCloseAllTabs,
  onPopoutTab,
  onNewPanel,
  onClose,
  closeLabel = '收起工作台',
  extraAction,
}: SidecarHeaderProps) {
  const isVertical = orientation === 'vertical'
  const hasFooterActions = Boolean(extraAction || (onPopoutTab && activeId) || onClose)

  if (isVertical) {
    return (
      <div
        className={`sidecar-header-bar is-vertical${collapsed ? ' is-collapsed' : ''}`}
        data-tab-orientation="vertical"
      >
        <div className="sidecar-vertical-top">
          {onToggleLayout && (
            <Tooltip label="切换到顶部标签栏" position="right">
              <ActionIcon
                className="sidecar-header-action"
                variant="subtle"
                onClick={onToggleLayout}
                aria-label="切换到顶部标签栏"
              >
                <IconLayoutNavbar size={16} aria-hidden="true" />
              </ActionIcon>
            </Tooltip>
          )}
          <div className="sidecar-vertical-top-right">
            {onNewPanel && (
              <Tooltip label="新建面板" position="right">
                <ActionIcon
                  className="sidecar-header-action"
                  variant="subtle"
                  onClick={onNewPanel}
                  aria-label="新建面板"
                >
                  <PlusIcon aria-hidden="true" />
                </ActionIcon>
              </Tooltip>
            )}
            {onToggleCollapsed && (
              <Tooltip label={collapsed ? '展开竖向标签栏' : '收起竖向标签栏'} position="right">
                <ActionIcon
                  className="sidecar-header-action"
                  variant="subtle"
                  onClick={onToggleCollapsed}
                  aria-label={collapsed ? '展开竖向标签栏' : '收起竖向标签栏'}
                  aria-expanded={!collapsed}
                >
                  {collapsed ? (
                    <IconLayoutSidebarLeftExpand size={16} aria-hidden="true" />
                  ) : (
                    <IconLayoutSidebarLeftCollapse size={16} aria-hidden="true" />
                  )}
                </ActionIcon>
              </Tooltip>
            )}
          </div>
        </div>

        <div className="sidecar-header-tabs is-vertical">
          <SidecarTabs
            tabs={tabs}
            activeId={activeId}
            dirtyTabs={dirtyTabs}
            orientation="vertical"
            collapsed={collapsed}
            onSelect={onSelect}
            onClose={onCloseTab}
            onPopout={onPopoutTab}
            onToggleLayout={onToggleLayout}
            onCloseOtherTabs={onCloseOtherTabs}
            onCloseTabsBefore={onCloseTabsBefore}
            onCloseTabsAfter={onCloseTabsAfter}
            onCloseAllTabs={onCloseAllTabs}
          />
        </div>

        {hasFooterActions && (
          <div className="sidecar-vertical-footer">
            {extraAction}
            {onPopoutTab && activeId && (
              <Tooltip label="弹出新窗口" position="right">
                <ActionIcon
                  className="sidecar-header-action"
                  variant="subtle"
                  onClick={() => onPopoutTab(activeId)}
                  aria-label="弹出新窗口"
                >
                  <IconExternalLink size={16} aria-hidden="true" />
                </ActionIcon>
              </Tooltip>
            )}
            {onClose && (
              <Tooltip label={closeLabel} position="right">
                <ActionIcon
                  className="sidecar-header-action"
                  variant="subtle"
                  onClick={onClose}
                  aria-label={closeLabel}
                >
                  <SidebarSimpleIcon mirrored weight="duotone" aria-hidden="true" />
                </ActionIcon>
              </Tooltip>
            )}
          </div>
        )}
      </div>
    )
  }

  return (
    <div className="sidecar-header-bar is-horizontal" data-tab-orientation="horizontal">
      <div className="sidecar-header-tabs is-horizontal">
        <SidecarTabs
          tabs={tabs}
          activeId={activeId}
          dirtyTabs={dirtyTabs}
          orientation="horizontal"
          onSelect={onSelect}
          onClose={onCloseTab}
          onPopout={onPopoutTab}
          onToggleLayout={onToggleLayout}
          onCloseOtherTabs={onCloseOtherTabs}
          onCloseTabsBefore={onCloseTabsBefore}
          onCloseTabsAfter={onCloseTabsAfter}
          onCloseAllTabs={onCloseAllTabs}
        />
        {onNewPanel && (
          <Tooltip label="新建面板">
            <ActionIcon
              className="sidecar-header-action sidecar-new-tab-btn"
              variant="subtle"
              onClick={onNewPanel}
              aria-label="新建面板"
            >
              <PlusIcon aria-hidden="true" />
            </ActionIcon>
          </Tooltip>
        )}
      </div>
      <div className="sidecar-header-controls">
        {onToggleLayout && tabs.length > 0 && (
          <Tooltip label="切换到左侧竖向标签栏">
            <ActionIcon
              className="sidecar-header-action"
              variant="subtle"
              onClick={onToggleLayout}
              aria-label="切换到左侧竖向标签栏"
            >
              <IconLayoutSidebar size={16} aria-hidden="true" />
            </ActionIcon>
          </Tooltip>
        )}
        {extraAction}
        {onPopoutTab && activeId && (
          <Tooltip label="弹出新窗口">
            <ActionIcon
              className="sidecar-header-action"
              variant="subtle"
              onClick={() => onPopoutTab(activeId)}
              aria-label="弹出新窗口"
            >
              <IconExternalLink size={16} aria-hidden="true" />
            </ActionIcon>
          </Tooltip>
        )}
        {onClose && (
          <Tooltip label={closeLabel}>
            <ActionIcon
              className="sidecar-header-action"
              variant="subtle"
              onClick={onClose}
              aria-label={closeLabel}
            >
              <SidebarSimpleIcon mirrored weight="duotone" aria-hidden="true" />
            </ActionIcon>
          </Tooltip>
        )}
      </div>
    </div>
  )
}
