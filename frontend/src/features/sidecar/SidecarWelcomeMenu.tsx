import type { ReactNode } from 'react'
import { Text, UnstyledButton } from '@mantine/core'
import {
  BrainIcon, BrowserIcon, ChalkboardSimpleIcon, ChatsCircleIcon, DatabaseIcon, FolderSimpleIcon, GitBranchIcon, GraphIcon, MicrophoneIcon, NotebookIcon, SparkleIcon, TerminalWindowIcon,
} from '../../components/workbenchIcons'
import type { Session } from '../../domain/types'
import { useShortcutStore } from '../shortcuts/shortcuts'

export interface SidecarWelcomeExtraItem {
  id: string
  icon: ReactNode
  label: string
  shortcut?: string
  onClick: () => void
}

interface SidecarWelcomeMenuProps {
  session: Session
  isOfficeMode?: boolean
  onOpenFileTree?: () => void
  onOpenTerminal?: () => void
  onOpenBrowser?: () => void
  onOpenWebAI?: () => void
  onOpenDatabase?: () => void
  onOpenSideChat?: () => void
  onOpenAgentGraph?: () => void
  onOpenBlackboard?: () => void
  onOpenMemory?: () => void
  onOpenWorktrees?: () => void
  onOpenDigest?: () => void
  onOpenMeetings?: () => void
  extraItems?: SidecarWelcomeExtraItem[]
}

export function SidecarWelcomeMenu({
  session,
  isOfficeMode = false,
  onOpenFileTree,
  onOpenTerminal,
  onOpenBrowser,
  onOpenWebAI,
  onOpenDatabase,
  onOpenSideChat,
  onOpenAgentGraph,
  onOpenBlackboard,
  onOpenMemory,
  onOpenWorktrees,
  onOpenDigest,
  onOpenMeetings,
  extraItems,
}: SidecarWelcomeMenuProps) {
  const bindings = useShortcutStore(state => state.bindings)
  const menuItems: Array<{ id: string; icon: ReactNode; label: string; shortcut?: string; onClick: () => void }> = [
    ...(onOpenWebAI
      ? [
          {
            id: 'webai',
            icon: <SparkleIcon size={20} weight="duotone" color="var(--astr-braun-orange)" />,
            label: 'AI 网页台',
            shortcut: 'Web AI',
            onClick: onOpenWebAI,
          },
        ]
      : []),
    ...(onOpenMeetings
      ? [
          {
            id: 'meetings',
            icon: <MicrophoneIcon size={20} weight="duotone" color="#0ea5e9" />,
            label: '会议纪要',
            shortcut: '办公',
            onClick: onOpenMeetings,
          },
        ]
      : []),
    ...(onOpenDigest
      ? [
          {
            id: 'digest',
            icon: <NotebookIcon size={20} weight="duotone" color="#6366f1" />,
            label: '工作复盘',
            shortcut: '办公',
            onClick: onOpenDigest,
          },
        ]
      : []),
    ...(onOpenBlackboard
      ? [
          {
            id: 'blackboard',
            icon: <ChalkboardSimpleIcon size={20} weight="duotone" color="var(--astr-blue)" />,
            label: '黑板',
            shortcut: bindings.blackboard || '未设置',
            onClick: onOpenBlackboard,
          },
        ]
      : []),
    ...(onOpenMemory
      ? [
          {
            id: 'memory',
            icon: <BrainIcon size={20} weight="duotone" color="var(--astr-blue)" />,
            label: '知识记忆',
            shortcut: bindings.memory || '未设置',
            onClick: onOpenMemory,
          },
        ]
      : []),
    ...(onOpenFileTree
      ? [
          {
            id: 'filetree',
            icon: <FolderSimpleIcon size={20} weight="duotone" color="var(--astr-blue)" />,
            label: '文件',
            shortcut: bindings.fileTree || '未设置',
            onClick: onOpenFileTree,
          },
        ]
      : []),
    ...(onOpenWorktrees
      ? [
          {
            id: 'worktrees',
            icon: <GitBranchIcon size={20} weight="duotone" color="#0ea5e9" />,
            label: 'Worktree 工作区',
            shortcut: '并行分支',
            onClick: onOpenWorktrees,
          },
        ]
      : []),
    ...(extraItems || []),
    ...(onOpenSideChat
      ? [
          {
            id: 'sidechat',
            icon: <ChatsCircleIcon size={20} weight="duotone" color="var(--astr-blue)" />,
            label: '侧边聊天',
            shortcut: bindings.sideChat || '未设置',
            onClick: onOpenSideChat,
          },
        ]
      : []),
    ...(onOpenAgentGraph
      ? [
          {
            id: 'agentgraph',
            icon: <GraphIcon size={20} weight="duotone" color="var(--astr-blue)" />,
            label: '决策与轨迹',
            shortcut: bindings.agentGraph || '未设置',
            onClick: onOpenAgentGraph,
          },
        ]
      : []),
    ...(onOpenBrowser
      ? [
          {
            id: 'browser',
            icon: <BrowserIcon size={20} weight="duotone" color="var(--astr-blue)" />,
            label: '浏览器',
            shortcut: bindings.browser || '未设置',
            onClick: onOpenBrowser,
          },
        ]
      : []),
    ...(onOpenTerminal
      ? [
          {
            id: 'terminal',
            icon: <TerminalWindowIcon size={20} weight="duotone" color="var(--astr-blue)" />,
            label: '终端',
            shortcut: bindings.terminal || '未设置',
            onClick: onOpenTerminal,
          },
        ]
      : []),
    ...(onOpenDatabase
      ? [
          {
            id: 'database',
            icon: <DatabaseIcon size={20} weight="duotone" color="#0f766e" />,
            label: '数据库',
            shortcut: '工作台',
            onClick: onOpenDatabase,
          },
        ]
      : []),
  ]

  return (
    <div
      className="sidecar-welcome-container"
      style={{
        display: 'flex',
        flexDirection: 'column',
        alignItems: 'center',
        justifyContent: 'center',
        minHeight: '100%',
        padding: '32px 24px',
      }}
    >
      <div style={{ width: '100%', maxWidth: '560px' }}>
        <div
          className="sidecar-welcome-list"
        >
          {menuItems.length > 0 ? (
            menuItems.map((item) => (
              <UnstyledButton
                key={item.id}
                onClick={item.onClick}
                className="sidecar-welcome-item"
              >
                <div style={{ display: 'flex', alignItems: 'center', gap: '12px', minWidth: 0, overflow: 'hidden' }}>
                  <span style={{ display: 'flex', alignItems: 'center', justifyContent: 'center', flexShrink: 0 }}>
                    {item.icon}
                  </span>
                  <Text size="sm" fw={500} truncate>
                    {item.label}
                  </Text>
                </div>
                {item.shortcut ? (
                  <Text
                    size="xs"
                    c="dimmed"
                    className="sidecar-welcome-shortcut"
                    style={{ flexShrink: 0, whiteSpace: 'nowrap' }}
                  >
                    {item.shortcut}
                  </Text>
                ) : null}
              </UnstyledButton>
            ))
          ) : (
            <div style={{ padding: '18px 16px', textAlign: 'center' }}>
              <Text size="xs" c="dimmed">
                当前未启用侧边工作台工具插件，可在「设置 → 插件」中开启。
              </Text>
            </div>
          )}
        </div>

        {/* 推荐工作区信息 */}
        {session.workspace && onOpenFileTree && (
          <div style={{ marginTop: '20px' }}>
            <div style={{ display: 'flex', alignItems: 'center', gap: '6px', marginBottom: '8px' }}>
              <SparkleIcon size={14} color="var(--astr-indigo)" />
              <Text size="xs" fw={600} c="dimmed">
                {isOfficeMode ? '办公文档目录' : '推荐工作区'}
              </Text>
            </div>
            <UnstyledButton
              onClick={onOpenFileTree}
              className="sidecar-workspace-link"
            >
              <Text size="xs" fw={500} truncate title={session.workspace}>
                {session.project_name ? `${session.project_name} · ` : ''}
                {session.workspace}
              </Text>
            </UnstyledButton>
          </div>
        )}
      </div>
    </div>
  )
}
