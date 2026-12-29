import { defineAstrorderPlugin, type AstrorderPluginContext } from '@astrorder/sdk'
import { BastionCodeBlockFooter, BastionCodeBlockHeader } from './BastionCodeBlockAction'
import { BastionTerminalPanel } from './BastionTerminalPanel'
import {
  approvalMatchesChat,
  bindBastionSession,
  chatScopeKey,
  getBastionStoreSnapshot,
  isNativeMyGoClientKind,
  isWebViewActivelyFocused,
  refreshBastionStatus,
  reportActiveChatSession,
  sessionMatchesChat,
  setActiveBastionSession,
  setBastionPluginContext,
  type BastionApprovalItem,
  type BastionSessionSummary,
  type ChatSessionRef,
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

function isOnChatRoute(): boolean {
  if (typeof window === 'undefined') return false
  const p = window.location.pathname || '/'
  return p === '/' || /^\/(?:mobile\/)?chat(?:\/|$)/.test(p)
}

let cleanupWindowListeners: (() => void) | null = null

export default defineAstrorderPlugin({
  activate(ctx: AstrorderPluginContext) {
    setBastionPluginContext(ctx)

    const resolveFullChat = (ref?: ChatSessionRef | null): ChatSessionRef | undefined => {
      if (!ref?.id) return undefined
      const matched = ctx.api
        .getSessions()
        .find((s) => s.id === ref.id && (!ref.agent_id || s.agent_id === ref.agent_id))
      return matched || ref
    }

    const openPanel = (session?: ChatSessionRef | null) => {
      const target = resolveFullChat(session) || ctx.api.getActiveSession()
      ctx.api.openPluginPanel('bastion-terminal-panel', {
        title: 'SSH 桥接',
        mediaType: 'application/x-bastion-ssh',
        viewerId: 'bastion-ssh',
        sessionId: target?.id,
        agentId: target?.agent_id,
        workspacePath: target?.workspace || undefined,
        connectionId: target?.connection_id || undefined,
      })
    }

    const syncActiveChat = () => {
      if (!isWebViewActivelyFocused()) return
      if (!isOnChatRoute()) return
      const cur = ctx.api.getActiveSession()
      if (cur?.id) {
        void reportActiveChatSession(cur)
      }
    }

    if (typeof window !== 'undefined') {
      const onFocus = () => syncActiveChat()
      const onVisibility = () => {
        if (document.visibilityState === 'visible') syncActiveChat()
      }
      window.addEventListener('focus', onFocus)
      document.addEventListener('visibilitychange', onVisibility)
      cleanupWindowListeners = () => {
        window.removeEventListener('focus', onFocus)
        document.removeEventListener('visibilitychange', onVisibility)
      }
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
      component: ({ artifact, session, isActive }) => (
        <BastionTerminalPanel artifact={artifact} session={session} isActive={isActive} />
      ),
    })

    ctx.registerSlot({
      settingsTitle: 'SSH 桥接配置',
      settingsButtonLabel: '打开配置',
      settingsComponent: () => <BastionTerminalPanel isActive isSettingsView />,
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
          component: ({ artifact, session, isActive }) => (
            <BastionTerminalPanel artifact={artifact} session={session} isActive={isActive} />
          ),
        },
      },
    })

    ctx.registerCommand({
      id: 'open-bastion-ssh',
      title: '打开 SSH 桥接',
      subtitle: '查看当前会话绑定的远程 SSH 终端与 Xshell / SecureCRT / PuTTY 桥接配置',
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
      const sess = (ev.data?.session || {}) as Partial<BastionSessionSummary>
      const preferredClient = String(sess.bound_client_kind || ev.data?.preferred_client || '').trim()
      const active = isOnChatRoute() ? ctx.api.getActiveSession() : null
      void refreshBastionStatus()

      // When the bastion session was bound to the native MyGo desktop edition,
      // background WebView must stay silent and NEVER hijack/open/notify.
      if (isNativeMyGoClientKind(preferredClient)) {
        return
      }

      if (sess.bound_session_id) {
        if (typeof document !== 'undefined' && document.visibilityState === 'hidden') {
          return
        }
        const ownerRef: ChatSessionRef = {
          id: sess.bound_session_id,
          agent_id: sess.bound_agent_id,
          title: sess.bound_session_title,
        }
        if (sess.id) {
          setActiveBastionSession(sess.id, chatScopeKey(ownerRef))
        }
        // Only opens live if user is currently on ownerRef; otherwise stages quietly into ownerRef's Sidecar memory.
        openPanel(ownerRef)
        const isCurrent = Boolean(active && sessionMatchesChat(sess, active))
        ctx.api.notify({
          color: 'teal',
          title: 'SSH 桥接已连接',
          message: isCurrent
            ? sess.title
              ? `已接入当前会话：${sess.title}`
              : '新的远程终端已绑定到当前会话'
            : `${sess.title || '远程终端'} 已绑定到会话「${sess.bound_session_title || sess.bound_session_id}」`,
        })
        return
      }

      // Unbound terminal: ONLY auto-bind if this WebView window genuinely has active foreground focus
      // so a background or tray-hidden Wails instance never steals sessions from Native MyGo.
      if (sess.id && active?.id && isWebViewActivelyFocused()) {
        setActiveBastionSession(sess.id, chatScopeKey(active))
        void bindBastionSession(sess.id, active)
        openPanel(active)
        ctx.api.notify({
          color: 'teal',
          title: 'SSH 桥接已连接',
          message: sess.title ? `已接入并绑定到当前会话：${sess.title}` : '新的远程终端已绑定到当前会话',
        })
        return
      }

      if (isWebViewActivelyFocused()) {
        ctx.api.notify({
          color: 'teal',
          title: 'SSH 桥接已连接',
          message: sess.title
            ? `已接入：${sess.title}（未绑定会话，请在目标会话的「SSH 桥接」中一键绑定）`
            : '新的远程终端已就绪（未绑定会话）',
        })
      }
    })

    ctx.api.onHostEvent('bastion.session.closed', () => {
      void refreshBastionStatus()
    })

    ctx.api.onHostEvent('bastion.session.updated', () => {
      void refreshBastionStatus()
    })

    ctx.api.onHostEvent('bastion.approval.created', (ev) => {
      const approval = (ev.data?.approval || {}) as Partial<BastionApprovalItem>
      const active = isOnChatRoute() ? ctx.api.getActiveSession() : null
      const knownSessions = getBastionStoreSnapshot().status?.sessions || []
      void refreshBastionStatus()

      const matchedSess = knownSessions.find((s) => s.id === approval.session_id)
      if (isNativeMyGoClientKind(approval.chat_client_kind || matchedSess?.bound_client_kind)) {
        return
      }
      if (typeof document !== 'undefined' && document.visibilityState === 'hidden') {
        return
      }

      const isForActive = Boolean(
        active &&
          approval.session_id &&
          approvalMatchesChat(
            {
              chat_agent_id: approval.chat_agent_id,
              chat_session_id: approval.chat_session_id,
              session_id: approval.session_id,
            },
            active,
            knownSessions,
          ),
      )

      if (isForActive && active) {
        if (approval.session_id) {
          setActiveBastionSession(approval.session_id, chatScopeKey(active))
        }
        openPanel(active)
        ctx.api.notify({
          color: 'orange',
          title: 'SSH 桥接命令待审批',
          message: `${approval.session_title || '目标主机'}：${(approval.command || '').slice(0, 60)}`,
        })
        return
      }

      // Belongs to a DIFFERENT chat session: NEVER pop open SSH 桥接 in the currently viewed session.
      // Quietly stage the tab in the owning session's Sidecar memory so it is ready when switched back.
      if (approval.chat_session_id && approval.chat_agent_id) {
        const ownerRef: ChatSessionRef = {
          id: approval.chat_session_id,
          agent_id: approval.chat_agent_id,
          title: approval.chat_session_title,
        }
        if (approval.session_id) {
          setActiveBastionSession(approval.session_id, chatScopeKey(ownerRef))
        }
        openPanel(ownerRef)
      }

      const ownerLabel = approval.chat_session_title || approval.chat_session_id
      ctx.api.notify({
        color: 'orange',
        title: ownerLabel ? `SSH 桥接待审批 · ${ownerLabel}` : 'SSH 桥接命令待审批',
        message: `${approval.session_title || '目标主机'}：${(approval.command || '').slice(0, 56)}${ownerLabel ? '（请切回该会话审批）' : ''}`,
      })
    })

    ctx.api.onHostEvent('bastion.approval.resolved', () => {
      void refreshBastionStatus()
    })

    syncActiveChat()
    void refreshBastionStatus()
  },

  deactivate() {
    cleanupWindowListeners?.()
    cleanupWindowListeners = null
    setBastionPluginContext(null)
  },
})
