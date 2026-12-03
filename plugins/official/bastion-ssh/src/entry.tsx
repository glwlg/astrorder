import { defineAstrorderPlugin, type AstrorderPluginContext } from '@astrorder/sdk'
import { BastionCodeBlockFooter, BastionCodeBlockHeader } from './BastionCodeBlockAction'
import { BastionTerminalPanel } from './BastionTerminalPanel'
import {
  refreshBastionStatus,
  setActiveBastionSession,
  setBastionPluginContext,
} from './bastionStore'
import './bastion.css'

function XshellBridgeIcon({ size = 20, className }: { size?: number; className?: string }) {
  return (
    <img
      src="/ui-icons/xshell-bridge.webp"
      alt=""
      width={size}
      height={size}
      decoding="async"
      draggable={false}
      aria-hidden="true"
      className={className ? `astr-skeuo-icon ${className}` : 'astr-skeuo-icon'}
      style={{ width: size, height: size, flexShrink: 0 }}
    />
  )
}

export default defineAstrorderPlugin({
  activate(ctx: AstrorderPluginContext) {
    setBastionPluginContext(ctx)

    const openPanel = (session?: { id?: string; agent_id?: string; workspace?: string; connection_id?: string }) => {
      ctx.api.openPluginPanel('bastion-terminal-panel', {
        title: 'SSH 桥接',
        mediaType: 'application/x-bastion-ssh',
        viewerId: 'bastion-ssh',
        sessionId: session?.id,
        agentId: session?.agent_id,
        workspacePath: session?.workspace || undefined,
        connectionId: session?.connection_id || undefined,
      })
    }

    ctx.registerViewer({
      id: 'bastion-ssh',
      title: 'SSH 桥接',
      description: '将官方 Xshell / SecureCRT（及可选 PuTTY）SSH 终端实时桥接至星序工作台',
      category: 'development',
      badgeLabel: '[SSH 桥接]',
      tabColor: '#0f766e',
      icon: XshellBridgeIcon,
      mimeTypes: ['application/x-bastion-ssh'],
      component: ({ isActive }) => <BastionTerminalPanel isActive={isActive} />,
    })

    ctx.registerSlot({
      settingsTitle: 'SSH 桥接配置',
      settingsButtonLabel: '打开配置',
      settingsComponent: () => <BastionTerminalPanel isActive />,
      welcomeMenuItems: [
        {
          id: 'bastion-ssh-open',
          label: 'SSH 桥接',
          icon: XshellBridgeIcon,
          onClick: (session) => openPanel(session),
        },
      ],
      panels: {
        'bastion-terminal-panel': {
          title: 'SSH 桥接',
          mediaType: 'application/x-bastion-ssh',
          badgeLabel: '[SSH 桥接]',
          tabColor: '#0f766e',
          component: ({ isActive }) => <BastionTerminalPanel isActive={isActive} />,
        },
      },
    })

    ctx.registerCommand({
      id: 'open-bastion-ssh',
      title: '打开 SSH 桥接',
      subtitle: '查看已连接的远程 SSH 终端与 Xshell / SecureCRT / PuTTY 桥接配置',
      keywords: ['xshell', 'ssh', 'bridge', 'securecrt', 'putty', 'bastion', '桥接', '终端'],
      badge: 'SSH',
      category: 'action',
      icon: XshellBridgeIcon,
      run: () => openPanel(),
    })

    ctx.registerCodeBlockAction({
      id: 'bastion-shell-exec',
      languages: ['bash', 'sh', 'shell', 'zsh', 'console', 'linux', 'k8s', 'kubernetes', 'cmd'],
      order: 40,
      headerComponent: BastionCodeBlockHeader,
      footerComponent: BastionCodeBlockFooter,
    })

    ctx.api.onHostEvent('bastion.session.created', (ev) => {
      const sess = (ev.data?.session || {}) as { id?: string; title?: string }
      if (sess.id) {
        setActiveBastionSession(sess.id)
      }
      void refreshBastionStatus()
      openPanel()
      ctx.api.notify({
        color: 'teal',
        title: 'SSH 桥接已连接',
        message: sess.title ? `已接入：${sess.title}` : '新的远程终端已就绪',
      })
    })

    ctx.api.onHostEvent('bastion.session.closed', () => {
      void refreshBastionStatus()
    })

    ctx.api.onHostEvent('bastion.session.updated', () => {
      void refreshBastionStatus()
    })

    ctx.api.onHostEvent('bastion.approval.created', (ev) => {
      const approval = (ev.data?.approval || {}) as { session_id?: string; session_title?: string; command?: string }
      if (approval.session_id) {
        setActiveBastionSession(approval.session_id)
      }
      void refreshBastionStatus()
      openPanel()
      ctx.api.notify({
        color: 'orange',
        title: 'SSH 桥接命令待审批',
        message: `${approval.session_title || '目标主机'}：${(approval.command || '').slice(0, 60)}`,
      })
    })

    ctx.api.onHostEvent('bastion.approval.resolved', () => {
      void refreshBastionStatus()
    })

    void refreshBastionStatus()
  },

  deactivate() {
    setBastionPluginContext(null)
  },
})
