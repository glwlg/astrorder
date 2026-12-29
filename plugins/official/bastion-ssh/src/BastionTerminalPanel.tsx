import { useEffect, useId, useMemo, useRef, useState } from 'react'
import { Badge, Button, Group, Text, TextInput } from '@mantine/core'
import { useCurrentSession, type ArtifactRef, type Session } from '@astrorder/sdk'
import { Terminal } from '@xterm/xterm'
import { FitAddon } from '@xterm/addon-fit'
import '@xterm/xterm/css/xterm.css'
import {
  approvalMatchesChat,
  bindBastionSession,
  chatScopeKey,
  decideBastionApproval,
  disconnectBastionSession,
  downloadBastionPuttyBridge,
  fetchBastionTail,
  getBastionPluginContext,
  interruptBastionSession,
  isWebViewActivelyFocused,
  refreshBastionStatus,
  reportActiveChatSession,
  sessionMatchesChat,
  setActiveBastionSession,
  updateBastionConfig,
  useBastionStore,
  type BastionSessionSummary,
  type ChatSessionRef,
} from './bastionStore'

function BastionXtermCanvas({
  session,
  chatSession,
  isActive,
  showBindingBadge = false,
}: {
  session: BastionSessionSummary
  chatSession?: ChatSessionRef | null
  isActive: boolean
  showBindingBadge?: boolean
}) {
  const hostRef = useRef<HTMLDivElement>(null)
  const termRef = useRef<Terminal | null>(null)
  const fitRef = useRef<FitAddon | null>(null)
  const wsRef = useRef<WebSocket | null>(null)
  const [wsConnected, setWsConnected] = useState(false)
  const activeRef = useRef(isActive)
  activeRef.current = isActive

  const fitAndResize = () => {
    if (!activeRef.current) return
    fitRef.current?.fit()
    const term = termRef.current
    const ws = wsRef.current
    if (ws?.readyState === WebSocket.OPEN && term?.cols && term.rows) {
      ws.send(JSON.stringify({ type: 'resize', cols: term.cols, rows: term.rows }))
    }
  }

  const cleanup = () => {
    const ws = wsRef.current
    wsRef.current = null
    if (ws) {
      ws.onopen = null
      ws.onmessage = null
      ws.onerror = null
      ws.onclose = null
      ws.close()
    }
    termRef.current?.dispose()
    termRef.current = null
    fitRef.current = null
  }

  const connect = () => {
    const ctx = getBastionPluginContext()
    if (!hostRef.current || !ctx) return
    cleanup()
    setWsConnected(false)
    hostRef.current.innerHTML = ''

    const term = new Terminal({
      cursorBlink: true,
      fontFamily: 'Consolas, "Cascadia Mono", "Courier New", monospace',
      fontSize: 13,
      scrollback: 5000,
      theme: {
        background: '#101418',
        foreground: '#e6edf3',
        cursor: '#2dd4bf',
      },
    })
    const fit = new FitAddon()
    term.loadAddon(fit)
    term.open(hostRef.current)
    if (activeRef.current) fit.fit()

    termRef.current = term
    fitRef.current = fit

    void ctx.api
      .resolveWsUrl(`/ws/v1/bastion-ssh/sessions/${encodeURIComponent(session.id)}`)
      .then((wsUrl) => {
        if (termRef.current !== term) return
        const ws = new WebSocket(wsUrl)
        ws.binaryType = 'arraybuffer'
        wsRef.current = ws

        ws.onopen = () => {
          if (wsRef.current !== ws) return
          setWsConnected(true)
          fitAndResize()
          if (activeRef.current && !window.matchMedia('(pointer: coarse)').matches) {
            term.focus()
          }
        }
        ws.onmessage = (ev) => {
          if (wsRef.current !== ws) return
          term.write(typeof ev.data === 'string' ? ev.data : new Uint8Array(ev.data))
        }
        ws.onerror = () => {
          if (wsRef.current !== ws) return
          setWsConnected(false)
        }
        ws.onclose = () => {
          if (wsRef.current !== ws) return
          setWsConnected(false)
        }

        term.onData((data) => {
          if (ws.readyState === WebSocket.OPEN) {
            ws.send(data)
          }
        })
      })
      .catch((err) => {
        term.writeln(`\x1b[31m[终端连接失败: ${err instanceof Error ? err.message : String(err)}]\x1b[0m`)
      })
  }

  useEffect(() => {
    connect()
    const onResize = () => fitAndResize()
    const ro = new ResizeObserver(onResize)
    if (hostRef.current) ro.observe(hostRef.current)
    window.addEventListener('resize', onResize)
    return () => {
      ro.disconnect()
      window.removeEventListener('resize', onResize)
      cleanup()
    }
  }, [session.id])

  useEffect(() => {
    if (!isActive) return
    fitAndResize()
    if (!window.matchMedia('(pointer: coarse)').matches) {
      termRef.current?.focus()
    }
  }, [isActive])

  const handleQuoteTail = async () => {
    const ctx = getBastionPluginContext()
    if (!ctx) return
    const targetChat = chatSession?.id
      ? { sessionId: chatSession.id, agentId: chatSession.agent_id || '' }
      : ctx.api.getActiveSession()
    if (!targetChat) {
      ctx.api.notify({ color: 'yellow', message: '请先在左侧打开一个对话会话，再回传终端输出' })
      return
    }
    const tail = await fetchBastionTail(session.id, 60)
    if (!tail) {
      ctx.api.notify({ color: 'gray', message: '当前终端暂无可回传的输出' })
      return
    }
    const snippet = [
      `以下是 SSH 桥接终端「${session.title}」(${session.host}) 的最新输出，请协助分析：`,
      '```text',
      tail,
      '```',
    ].join('\n')
    ctx.api.quoteToComposer(targetChat, snippet)
    ctx.api.notify({ color: 'teal', message: '已将终端最近输出填入对话输入框' })
  }

  return (
    <div
      className="bastion-term-stage"
      role="tabpanel"
      aria-labelledby={`bastion-tab-${session.id}`}
    >
      <div className="bastion-term-subbar">
        <Group gap={8} wrap="nowrap" style={{ minWidth: 0 }}>
          <Badge size="xs" variant="dot" color={session.state === 'connected' && wsConnected ? 'teal' : 'gray'}>
            {session.state === 'connected'
              ? wsConnected
                ? session.client_type === 'xshell'
                  ? '官方 Xshell 同步'
                  : session.client_type === 'securecrt'
                    ? '官方 SecureCRT 同步'
                    : 'SSH 在线'
                : '连接中…'
              : '已断开'}
          </Badge>
          <span style={{ overflow: 'hidden', textOverflow: 'ellipsis', whiteSpace: 'nowrap' }}>
            {session.client_type === 'xshell' || session.client_type === 'securecrt'
              ? session.host && session.host !== session.title
                ? `${session.title} (${session.host})`
                : session.title
              : `${session.username}@${session.host}:${session.port}`}
          </span>
          {showBindingBadge && (
            <Badge size="xs" variant="outline" color={session.bound_session_id ? 'teal' : 'gray'}>
              {session.bound_session_id
                ? `绑定：${session.bound_session_title || session.bound_session_id}`
                : '未绑定会话'}
            </Badge>
          )}
        </Group>
        <Group gap={6} wrap="nowrap">
          <Button
            type="button"
            size="compact-xs"
            variant="subtle"
            color="gray"
            onClick={() => termRef.current?.clear()}
          >
            清屏
          </Button>
          <Button
            type="button"
            size="compact-xs"
            variant="subtle"
            color="orange"
            disabled={session.state !== 'connected'}
            onClick={() => void interruptBastionSession(session.id)}
          >
            Ctrl+C
          </Button>
          <Button
            type="button"
            size="compact-xs"
            variant="light"
            color="teal"
            onClick={() => void handleQuoteTail()}
          >
            回传输出给 Agent
          </Button>
        </Group>
      </div>
      <div ref={hostRef} className="bastion-term-canvas" />
    </div>
  )
}

export function BastionTerminalPanel({
  artifact,
  session: propSession,
  isActive = true,
  isSettingsView = false,
}: {
  artifact?: ArtifactRef
  session?: Session | null
  isActive?: boolean
  isSettingsView?: boolean
}) {
  const { status, loading, error, activeSessionId, activeSessionByChat } = useBastionStore()
  const currentSession = useCurrentSession()
  const [showSetup, setShowSetup] = useState(false)
  const [copiedKey, setCopiedKey] = useState<string>('')
  const [fallbackDraft, setFallbackDraft] = useState('')
  const [savingCfg, setSavingCfg] = useState(false)
  const [downloadingBridge, setDownloadingBridge] = useState(false)
  const [bindingId, setBindingId] = useState('')
  const tabRefs = useRef<Record<string, HTMLButtonElement | null>>({})
  const policyIdPrefix = useId()
  const manualRadioId = `${policyIdPrefix}-manual`
  const readonlyAutoRadioId = `${policyIdPrefix}-readonly-auto`
  const decisionHintId = `${policyIdPrefix}-decision-hint`

  const targetChat = useMemo<ChatSessionRef | null>(() => {
    if (isSettingsView) return null
    if (propSession?.id) return propSession
    if (artifact?.sessionId) {
      const ctx = getBastionPluginContext()
      const known = ctx?.api
        .getSessions()
        .find((s) => s.id === artifact.sessionId && (!artifact.agentId || s.agent_id === artifact.agentId))
      if (known) return known
      return {
        id: artifact.sessionId,
        agent_id: artifact.agentId || '',
        workspace: artifact.path,
        connection_id: artifact.connectionId,
      }
    }
    return currentSession || null
  }, [isSettingsView, propSession, artifact?.sessionId, artifact?.agentId, artifact?.path, artifact?.connectionId, currentSession])

  const chatKey = useMemo(() => chatScopeKey(targetChat), [targetChat])

  useEffect(() => {
    void refreshBastionStatus()
  }, [])

  useEffect(() => {
    if (isActive && !isSettingsView && targetChat?.id && isWebViewActivelyFocused()) {
      void reportActiveChatSession(targetChat)
    }
  }, [isActive, isSettingsView, targetChat?.id, targetChat?.agent_id, targetChat?.title])

  useEffect(() => {
    if (status?.config?.fallback_putty_path !== undefined) {
      setFallbackDraft(status.config.fallback_putty_path || '')
    }
  }, [status?.config?.fallback_putty_path])

  const allSessions = status?.sessions || []
  const sessions = useMemo(
    () =>
      isSettingsView
        ? allSessions
        : targetChat?.id
          ? allSessions.filter((s) => sessionMatchesChat(s, targetChat))
          : [],
    [allSessions, isSettingsView, targetChat],
  )
  const unboundOnlineSessions = useMemo(
    () =>
      isSettingsView
        ? []
        : allSessions.filter((s) => !s.bound_session_id && s.state === 'connected'),
    [allSessions, isSettingsView],
  )
  const otherBoundOnlineSessions = useMemo(
    () =>
      isSettingsView
        ? []
        : allSessions.filter(
            (s) => Boolean(s.bound_session_id) && !sessionMatchesChat(s, targetChat) && s.state === 'connected',
          ),
    [allSessions, isSettingsView, targetChat],
  )
  const onlineCount = useMemo(
    () => sessions.filter((s) => s.state === 'connected').length,
    [sessions],
  )
  const allApprovals = status?.pending_approvals || []
  const pendingApprovals = useMemo(
    () =>
      isSettingsView
        ? allApprovals
        : targetChat?.id
          ? allApprovals.filter((a) => approvalMatchesChat(a, targetChat, allSessions))
          : [],
    [allApprovals, allSessions, isSettingsView, targetChat],
  )
  const diagnostics = status?.diagnostics || []
  const xshellScriptPath = status?.xshell_script_path || ''
  const securecrtScriptPath = status?.securecrt_script_path || ''
  const bridgePath = status?.bridge_exe_path || ''
  const bridgeInstalled = Boolean(status?.bridge_exe_installed && bridgePath)
  const bridgeSupported = status?.bridge_exe_supported !== false
  const policy = status?.config?.policy || 'manual'
  const decisionModelConfigured = Boolean(status?.decision_model_configured)
  const decisionModelName = status?.decision_model_name || ''

  const selectedTerminalId = (chatKey ? activeSessionByChat[chatKey] : '') || activeSessionId
  const activeSession = useMemo(
    () => sessions.find((s) => s.id === selectedTerminalId) || sessions[0] || null,
    [sessions, selectedTerminalId],
  )

  const handleBindToCurrentChat = async (sess: BastionSessionSummary) => {
    if (!targetChat?.id) return
    setBindingId(sess.id)
    try {
      await bindBastionSession(sess.id, targetChat)
      setShowSetup(false)
      getBastionPluginContext()?.api.notify({
        color: 'teal',
        message: `已将终端「${sess.title}」绑定到当前会话`,
      })
    } catch (err) {
      getBastionPluginContext()?.api.notify({
        color: 'red',
        message: err instanceof Error ? err.message : '绑定终端失败',
      })
    } finally {
      setBindingId('')
    }
  }

  useEffect(() => {
    if (activeSession?.id) {
      tabRefs.current[activeSession.id]?.scrollIntoView({
        block: 'nearest',
        inline: 'nearest',
      })
    }
  }, [activeSession?.id])

  const setupVisible = showSetup || sessions.length === 0

  const handleCopyPath = async (key: string, value: string, successMsg: string) => {
    if (!value) return
    try {
      await navigator.clipboard.writeText(value)
      setCopiedKey(key)
      setTimeout(() => setCopiedKey((cur) => (cur === key ? '' : cur)), 1800)
      getBastionPluginContext()?.api.notify({
        color: 'teal',
        message: successMsg,
      })
    } catch {
      getBastionPluginContext()?.api.notify({ color: 'red', message: '复制失败，请手动选中路径复制' })
    }
  }

  const handlePolicyChange = async (nextPolicy: 'manual' | 'readonly_auto') => {
    if (!status) return
    setSavingCfg(true)
    try {
      await updateBastionConfig({
        ...status.config,
        policy: nextPolicy,
        fallback_putty_path: fallbackDraft,
      })
      getBastionPluginContext()?.api.notify({
        color: 'teal',
        message:
          nextPolicy === 'readonly_auto'
            ? decisionModelConfigured
              ? '已切换为「只读自动放行（决策模型校验多行只读脚本，非只读/高危均需审批）」'
              : '已切换为「只读自动放行」（未配置决策模型时仅静态单行白名单放行，其余转人工审批）'
            : '已切换为「全命令手动审批（每条 Agent 命令均需确认）」',
      })
    } finally {
      setSavingCfg(false)
    }
  }

  const handleDownloadPuttyBridge = async () => {
    setDownloadingBridge(true)
    try {
      const snap = await downloadBastionPuttyBridge()
      if (snap?.bridge_exe_path) {
        getBastionPluginContext()?.api.notify({
          color: 'teal',
          message: '已按需下载并校验 putty.exe 桥接程序',
        })
      }
    } catch (err) {
      getBastionPluginContext()?.api.notify({
        color: 'red',
        message: err instanceof Error ? err.message : '按需下载 putty.exe 失败',
      })
    } finally {
      setDownloadingBridge(false)
    }
  }

  const handleSaveFallback = async () => {
    if (!status) return
    setSavingCfg(true)
    try {
      await updateBastionConfig({
        ...status.config,
        fallback_putty_path: fallbackDraft.trim(),
      })
      getBastionPluginContext()?.api.notify({ color: 'teal', message: '备用真 PuTTY 路径已保存' })
    } finally {
      setSavingCfg(false)
    }
  }

  return (
    <div className="bastion-panel">
      <div className="bastion-topbar">
        <div className="bastion-topbar-left">
          <Text size="xs" fw={600}>
            SSH 桥接
          </Text>
          <Badge size="xs" variant="light" color={onlineCount > 0 ? 'teal' : 'gray'}>
            {isSettingsView
              ? onlineCount > 0
                ? `${onlineCount} 台在线（全局）`
                : '暂无在线终端'
              : onlineCount > 0
                ? `本会话 ${onlineCount} 台在线`
                : '当前会话未桥接'}
          </Badge>
          <button
            type="button"
            className={`bastion-policy-pill${policy === 'readonly_auto' ? ' is-auto' : ''}`}
            aria-pressed={policy === 'readonly_auto'}
            disabled={savingCfg || !status}
            title={
              policy === 'readonly_auto'
                ? '点击切换回全命令手动审批'
                : '点击开启只读自动放行（多行只读脚本由决策模型校验，非只读仍需审批）'
            }
            onClick={() => void handlePolicyChange(policy === 'readonly_auto' ? 'manual' : 'readonly_auto')}
          >
            {policy === 'readonly_auto'
              ? decisionModelConfigured
                ? '只读自动放行 · 决策模型'
                : '只读自动放行'
              : '手动审批'}
          </button>
        </div>
        <div className="bastion-topbar-actions">
          <Button
            type="button"
            size="compact-xs"
            variant={setupVisible ? 'light' : 'subtle'}
            color="teal"
            onClick={() => setShowSetup((v) => !v)}
          >
            {setupVisible && sessions.length > 0 ? '收起配置' : '接入与策略'}
          </Button>
          <Button
            type="button"
            size="compact-xs"
            variant="subtle"
            color="gray"
            loading={loading}
            onClick={() => void refreshBastionStatus()}
          >
            刷新
          </Button>
        </div>
      </div>

      {error && (
        <div style={{ padding: '8px 12px', fontSize: 12, color: '#dc2626' }}>
          加载状态失败：{error}
        </div>
      )}

      {!isSettingsView && targetChat?.id && unboundOnlineSessions.length > 0 && (
        <div className="bastion-unbound-banner">
          <Text size="xs" fw={600} c="teal.8">
            发现 {unboundOnlineSessions.length} 台未绑定会话的在线终端：
          </Text>
          <div className="bastion-other-list">
            {unboundOnlineSessions.map((sess) => (
              <div key={sess.id} className="bastion-other-item">
                <Text size="xs" fw={500} truncate>
                  {sess.title}
                </Text>
                <Button
                  type="button"
                  size="compact-xs"
                  color="teal"
                  variant="light"
                  loading={bindingId === sess.id}
                  onClick={() => void handleBindToCurrentChat(sess)}
                >
                  绑定到当前会话
                </Button>
              </div>
            ))}
          </div>
        </div>
      )}

      {pendingApprovals.length > 0 && (
        <div className="bastion-approvals-banner" role="region" aria-label="SSH 桥接命令待审批">
          <Text size="xs" fw={700} c="orange.8">
            Agent 请求在远程终端执行以下 {pendingApprovals.length} 条命令，请核对后决定：
          </Text>
          {pendingApprovals.map((item) => (
            <div key={item.id} className="bastion-approval-item">
              <Group justify="space-between" gap="xs">
                <Group gap={6}>
                  <Badge
                    size="xs"
                    color={item.risk === 'dangerous' ? 'red' : item.risk === 'write' ? 'orange' : 'teal'}
                  >
                    {item.risk === 'dangerous' ? '高危变更' : item.risk === 'write' ? '常规/写入' : '只读诊断'}
                  </Badge>
                  <Text size="xs" fw={600}>
                    {item.session_title} ({item.host})
                  </Text>
                </Group>
                <Text size="xs" c="dimmed">
                  {item.reason}
                </Text>
              </Group>
              <pre className="bastion-approval-cmd">{item.command}</pre>
              <Group justify="flex-end" gap="xs">
                <Button
                  type="button"
                  size="compact-xs"
                  variant="default"
                  onClick={() => void decideBastionApproval(item.id, false)}
                >
                  拒绝
                </Button>
                <Button
                  type="button"
                  size="compact-xs"
                  color={item.risk === 'dangerous' ? 'red' : 'teal'}
                  onClick={() => void decideBastionApproval(item.id, true)}
                >
                  批准执行
                </Button>
              </Group>
            </div>
          ))}
        </div>
      )}

      {setupVisible && (
        <div className="bastion-setup-drawer">
          <div className="bastion-setup-card">
            <div>
              <Group gap={6} mb={4} align="center">
                <Text size="xs" fw={600}>
                  官方 Xshell 原生脚本桥接
                </Text>
                <Badge size="xs" variant="light" color="teal">
                  推荐 · 兼容直连 / 跳板机 / 单点登录
                </Badge>
              </Group>
              <div className="bastion-path-row">
                <input
                  type="text"
                  readOnly
                  className="bastion-path-input"
                  value={xshellScriptPath || '请先完成本机部署以生成 astrorder-xshell-bridge.js'}
                  aria-label="星序官方 Xshell 桥接脚本路径"
                  onFocus={(e) => e.currentTarget.select()}
                />
                <Button
                  type="button"
                  size="compact-xs"
                  color="teal"
                  disabled={!xshellScriptPath}
                  onClick={() =>
                    void handleCopyPath(
                      'xshell',
                      xshellScriptPath,
                      '已复制官方 Xshell 桥接脚本路径，请在 Xshell 快速命令栏或「工具 → 脚本 → 运行」中选用',
                    )
                  }
                >
                  {copiedKey === 'xshell' ? '已复制' : '复制脚本路径'}
                </Button>
              </div>
            </div>

            <ol className="bastion-steps">
              <li>
                像平常一样用<strong>官方原版 Xshell</strong> 登录目标服务器（支持直连、跳板机与各类单点登录，无需替换官方客户端）。
              </li>
              <li>
                在官方 Xshell 里点 <strong>工具 → 脚本 → 运行</strong> 选中上方 <code>astrorder-xshell-bridge.js</code>（强烈建议顺手在 Xshell 底部「快速命令栏」新建一颗 <strong>「连星序」</strong> 按钮指向该脚本，以后每次登录点一下即可；也可填进默认会话「登录脚本」自动挂载）。
              </li>
              <li>
                Xshell 标签出现 <code>【星序】</code> 标记后，该终端自动<strong>绑定到当前激活的对话会话</strong>（不同会话互相隔离，审批也仅在所属会话内弹出），代码块右上角自动出现 <strong>「执行」</strong> 按钮。
              </li>
            </ol>

            <fieldset className="bastion-policy-fieldset" disabled={savingCfg}>
              <legend>Agent 主动执行（bastion-ssh.exec）审批策略</legend>
              <div className="bastion-policy-options">
                <div className="bastion-policy-option">
                  <input
                    id={manualRadioId}
                    type="radio"
                    name="bastion_policy"
                    value="manual"
                    checked={policy === 'manual'}
                    onChange={() => void handlePolicyChange('manual')}
                  />
                  <label htmlFor={manualRadioId}>
                    手动审批（默认 · 每条 Agent 命令均需你点击批准）
                  </label>
                </div>
                <div className="bastion-policy-option">
                  <input
                    id={readonlyAutoRadioId}
                    type="radio"
                    name="bastion_policy"
                    value="readonly_auto"
                    checked={policy === 'readonly_auto'}
                    aria-describedby={decisionHintId}
                    onChange={() => void handlePolicyChange('readonly_auto')}
                  />
                  <label htmlFor={readonlyAutoRadioId}>
                    只读自动放行（静态白名单秒放 + 决策模型校验多行只读脚本，非只读/高危均需人工审批确认）
                  </label>
                </div>
              </div>
              <div
                id={decisionHintId}
                className={`bastion-decision-hint${decisionModelConfigured ? ' is-ready' : ''}`}
              >
                {decisionModelConfigured
                  ? `决策模型已就绪${decisionModelName ? `（${decisionModelName}）` : ''}：复杂或多行脚本将先由决策模型判定，仅确认纯只读才直接执行，非只读、不确定或超时一律转人工审批。`
                  : '尚未配置决策模型：当前仅简单单行只读命令自动放行，多行脚本一律转人工审批（可在「设置 → AI 供应商 → 决策模型服务」中配置）。'}
              </div>
            </fieldset>

            <details className="bastion-alt-details">
              <summary>其他接入方式：官方 SecureCRT 脚本 / PuTTY 桥接直连</summary>
              <div className="bastion-alt-body">
                <div>
                  <Text size="xs" fw={600} mb={4}>
                    官方 SecureCRT Python 脚本（菜单 Script → Run 或 Button Bar 绑定）
                  </Text>
                  <div className="bastion-path-row">
                    <input
                      type="text"
                      readOnly
                      className="bastion-path-input"
                      value={securecrtScriptPath || '尚未部署 SecureCRT 桥接脚本'}
                      aria-label="星序官方 SecureCRT 桥接脚本路径"
                      onFocus={(e) => e.currentTarget.select()}
                    />
                    <Button
                      type="button"
                      size="compact-xs"
                      variant="default"
                      disabled={!securecrtScriptPath}
                      onClick={() =>
                        void handleCopyPath(
                          'securecrt',
                          securecrtScriptPath,
                          '已复制官方 SecureCRT 桥接脚本路径',
                        )
                      }
                    >
                      {copiedKey === 'securecrt' ? '已复制' : '复制'}
                    </Button>
                  </div>
                </div>

                <div>
                  <Text size="xs" fw={600} mb={4}>
                    PuTTY 桥接程序（Windows 按需下载，仅适用于不校验客户端签名的拉起环境）
                  </Text>
                  <div className="bastion-path-row">
                    <input
                      type="text"
                      readOnly
                      className="bastion-path-input"
                      value={
                        bridgeInstalled
                          ? bridgePath
                          : bridgeSupported
                            ? '未下载（点击右侧按钮从 GitHub 按需下载，免打包体积）'
                            : '仅 Windows 堡垒机环境需要'
                      }
                      aria-label="星序 PuTTY 桥接程序路径"
                      onFocus={(e) => e.currentTarget.select()}
                    />
                    {bridgeInstalled ? (
                      <Button
                        type="button"
                        size="compact-xs"
                        variant="default"
                        onClick={() =>
                          void handleCopyPath('putty', bridgePath, '已复制 PuTTY 桥接程序路径')
                        }
                      >
                        {copiedKey === 'putty' ? '已复制' : '复制'}
                      </Button>
                    ) : bridgeSupported ? (
                      <Button
                        type="button"
                        size="compact-xs"
                        variant="light"
                        color="teal"
                        loading={downloadingBridge}
                        onClick={() => void handleDownloadPuttyBridge()}
                      >
                        按需下载
                      </Button>
                    ) : null}
                  </div>
                </div>

                <Group gap="xs" align="flex-end" wrap="nowrap">
                  <TextInput
                    size="xs"
                    style={{ flex: 1 }}
                    label="备用真实 PuTTY 路径（可选）"
                    placeholder="例如：C:\Program Files\PuTTY\putty.exe（星序离线时自动回退）"
                    value={fallbackDraft}
                    onChange={(e) => setFallbackDraft(e.currentTarget.value)}
                  />
                  <Button
                    type="button"
                    size="xs"
                    variant="default"
                    loading={savingCfg}
                    onClick={() => void handleSaveFallback()}
                  >
                    保存
                  </Button>
                </Group>
              </div>
            </details>

            {!isSettingsView && targetChat?.id && otherBoundOnlineSessions.length > 0 && (
              <div>
                <Text size="xs" fw={600} c="dimmed" mb={4}>
                  其他会话已桥接的在线终端（{otherBoundOnlineSessions.length} 台 · 默认隔离不串台）：
                </Text>
                <div className="bastion-other-list">
                  {otherBoundOnlineSessions.map((sess) => (
                    <div key={sess.id} className="bastion-other-item">
                      <div style={{ minWidth: 0, flex: 1 }}>
                        <Text size="xs" fw={500} truncate>
                          {sess.title}
                        </Text>
                        <Text size="xs" c="dimmed" truncate>
                          当前归属：{sess.bound_session_title || sess.bound_session_id}
                        </Text>
                      </div>
                      <Button
                        type="button"
                        size="compact-xs"
                        variant="default"
                        loading={bindingId === sess.id}
                        onClick={() => void handleBindToCurrentChat(sess)}
                      >
                        转绑到此会话
                      </Button>
                    </div>
                  ))}
                </div>
              </div>
            )}

            {diagnostics.length > 0 && (
              <div>
                <Text size="xs" fw={600} c="dimmed">
                  最近终端接入记录（已脱敏，不含密码/令牌）：
                </Text>
                <div className="bastion-diag-list">
                  {diagnostics.slice(0, 4).map((d, idx) => (
                    <div key={`${d.timestamp}-${idx}`} className="bastion-diag-item">
                      <div>
                        <strong>{d.ok ? '成功' : '失败'}</strong> · {d.title || `${d.username}@${d.host}:${d.port}`}{' '}
                        {d.error ? `· ${d.error}` : ''}
                      </div>
                      {d.sanitized_args && d.sanitized_args.length > 0 && (
                        <div style={{ opacity: 0.75 }}>mode: {d.sanitized_args.join(' ')}</div>
                      )}
                    </div>
                  ))}
                </div>
              </div>
            )}
          </div>
        </div>
      )}

      {sessions.length > 0 && (
        <div className="bastion-tablist" role="tablist" aria-label="已桥接的远程终端会话">
          {sessions.map((sess) => {
            const selected = activeSession?.id === sess.id
            return (
              <div key={sess.id} className="bastion-tab-wrap">
                <button
                  ref={(el) => {
                    tabRefs.current[sess.id] = el
                  }}
                  type="button"
                  role="tab"
                  id={`bastion-tab-${sess.id}`}
                  className="bastion-tab"
                  aria-selected={selected ? 'true' : 'false'}
                  onClick={() => setActiveBastionSession(sess.id, chatKey)}
                >
                  <span className={`bastion-tab-dot${sess.state === 'connected' ? ' is-online' : ''}`} aria-hidden="true" />
                  <span>{sess.title}</span>
                </button>
                <button
                  type="button"
                  className="bastion-tab-close"
                  aria-label={`关闭终端 ${sess.title}`}
                  title="断开并关闭此标签"
                  onClick={() => void disconnectBastionSession(sess.id)}
                >
                  ×
                </button>
              </div>
            )
          })}
        </div>
      )}

      {activeSession ? (
        <BastionXtermCanvas
          session={activeSession}
          chatSession={targetChat}
          isActive={isActive}
          showBindingBadge={isSettingsView}
        />
      ) : (
        <div className="bastion-empty-stage">
          <Text size="sm" fw={600}>
            {isSettingsView ? '尚未接入远程终端' : '当前会话尚未桥接远程终端'}
          </Text>
          <Text size="xs" c="dimmed" maw={380}>
            {isSettingsView ? (
              <>
                先用<strong>官方原版 Xshell</strong> 登录目标主机，再运行上方 <code>astrorder-xshell-bridge.js</code>（或点 Xshell 快速命令栏一键按钮），星序就会实时同步并接管该终端。
              </>
            ) : (
              <>
                SSH 桥接按会话独立绑定：保持当前会话打开，在<strong>官方原版 Xshell</strong> 点击快速命令栏一键桥接按钮（<code>astrorder-xshell-bridge.js</code>）即可直接绑定到本会话。
                {otherBoundOnlineSessions.length > 0
                  ? `（其他会话另有 ${otherBoundOnlineSessions.length} 台在线终端，可在上方「接入与策略」中一键转绑到当前会话）`
                  : ''}
              </>
            )}
          </Text>
        </div>
      )}
    </div>
  )
}
