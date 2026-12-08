import { useEffect, useId, useLayoutEffect, useMemo, useRef, useState } from 'react'
import { Badge, Button, Group, Text } from '@mantine/core'
import { useCurrentSession, type CodeBlockActionProps } from '@astrorder/sdk'
import {
  chatScopeKey,
  clearCodeBlockRun,
  getBastionPluginContext,
  interruptBastionSession,
  isDangerousShellCommand,
  resolveCodeBlockInstanceKey,
  runBastionCodeBlock,
  sessionMatchesChat,
  setActiveBastionSession,
  useBastionStore,
} from './bastionStore'

function stripCommonPromptPrefix(rawCode: string): string {
  const lines = rawCode.trim().split(/\r?\n/)
  const cleaned = lines.map((line) => line.replace(/^\s*(?:\[[^\]]+\][#$]\s*|\$\s+)/, ''))
  return cleaned.join('\n').trim()
}

export function BastionCodeBlockHeader({ code, session }: CodeBlockActionProps) {
  const { status, activeSessionId, activeSessionByChat, codeRuns } = useBastionStore()
  const currentSession = useCurrentSession()
  const chatTarget = session || currentSession
  const chatKey = useMemo(() => chatScopeKey(chatTarget), [chatTarget])
  const onlineSessions = useMemo(
    () =>
      chatTarget?.id
        ? (status?.sessions || []).filter((s) => s.state === 'connected' && sessionMatchesChat(s, chatTarget))
        : [],
    [status?.sessions, chatTarget],
  )

  const [selectedId, setSelectedId] = useState('')
  const [blockKey, setBlockKey] = useState('')
  const barRef = useRef<HTMLSpanElement>(null)
  const dialogRef = useRef<HTMLDialogElement>(null)
  const titleId = useId()
  const runState = blockKey ? codeRuns[blockKey] : undefined

  useLayoutEffect(() => {
    const id = resolveCodeBlockInstanceKey(barRef.current)
    if (id && id !== blockKey) {
      setBlockKey(id)
    }
  })

  const scopedActiveId = (chatKey ? activeSessionByChat[chatKey] : '') || activeSessionId
  const targetSession = useMemo(() => {
    if (onlineSessions.length === 0) return null
    return (
      onlineSessions.find((s) => s.id === selectedId) ||
      onlineSessions.find((s) => s.id === scopedActiveId) ||
      onlineSessions[0]
    )
  }, [onlineSessions, selectedId, scopedActiveId])

  useEffect(() => {
    const dlg = dialogRef.current
    if (!dlg) return
    const handleClose = () => {
      const choice = dlg.returnValue
      dlg.returnValue = ''
      if (choice === 'confirm' && targetSession) {
        const key = blockKey || resolveCodeBlockInstanceKey(barRef.current)
        if (!key) return
        if (key !== blockKey) setBlockKey(key)
        const cmd = stripCommonPromptPrefix(code)
        void runBastionCodeBlock(key, targetSession.id, targetSession.title, cmd)
      }
    }
    dlg.addEventListener('close', handleClose)
    return () => dlg.removeEventListener('close', handleClose)
  }, [blockKey, code, targetSession])

  if (!targetSession || !code.trim()) {
    return null
  }

  const commandToRun = stripCommonPromptPrefix(code)
  const dangerous = isDangerousShellCommand(commandToRun)

  const handleRunClick = (e: React.MouseEvent) => {
    e.stopPropagation()
    if (runState?.running) {
      void interruptBastionSession(targetSession.id)
      return
    }
    if (dangerous && dialogRef.current) {
      dialogRef.current.showModal()
      return
    }
    const key = blockKey || resolveCodeBlockInstanceKey(barRef.current)
    if (!key) return
    if (key !== blockKey) setBlockKey(key)
    void runBastionCodeBlock(key, targetSession.id, targetSession.title, commandToRun)
  }

  const handleFillTerminal = (e: React.MouseEvent) => {
    e.stopPropagation()
    setActiveBastionSession(targetSession.id, chatKey)
    getBastionPluginContext()?.api.openPluginPanel('bastion-terminal-panel', {
      title: 'SSH 桥接',
      mediaType: 'application/x-bastion-ssh',
      viewerId: 'bastion-ssh',
      sessionId: chatTarget?.id,
      agentId: chatTarget?.agent_id,
      workspacePath: chatTarget?.workspace || undefined,
      connectionId: chatTarget?.connection_id || undefined,
    })
    const key = blockKey || resolveCodeBlockInstanceKey(barRef.current) || `raw_${Date.now()}`
    void runBastionCodeBlock(key, targetSession.id, targetSession.title, commandToRun, {
      raw: true,
      sendEnter: false,
    })
    getBastionPluginContext()?.api.notify({
      color: 'teal',
      message: `已填入「${targetSession.title}」终端（未自动回车，可修改后执行）`,
    })
  }

  return (
    <span ref={barRef} className="bastion-cb-bar" onClick={(e) => e.stopPropagation()}>
      {onlineSessions.length > 1 && (
        <select
          className="bastion-cb-select"
          aria-label="选择目标远程终端"
          value={targetSession.id}
          onChange={(e) => setSelectedId(e.target.value)}
        >
          {onlineSessions.map((s) => (
            <option key={s.id} value={s.id}>
              {s.title}
            </option>
          ))}
        </select>
      )}
      <button
        type="button"
        className={`bastion-cb-btn${runState?.running ? ' is-danger' : dangerous ? ' is-danger' : ''}`}
        onClick={handleRunClick}
        title={
          runState?.running
            ? '发送 Ctrl+C 中断当前命令'
            : `在 SSH 桥接终端「${targetSession.title}」执行并自动捕获输出`
        }
      >
        <span>
          {runState?.running
            ? '停止 (Ctrl+C)'
            : dangerous
              ? `确认执行 (${targetSession.title})`
              : `执行 (${targetSession.title})`}
        </span>
      </button>
      <button
        type="button"
        className="bastion-cb-btn is-secondary"
        onClick={handleFillTerminal}
        title="仅填入右侧 SSH 桥接终端输入框，不自动回车"
      >
        填到终端
      </button>

      {/* Native <dialog> modal for destructive command confirmation (modern-web-guidance: dialog) */}
      <dialog ref={dialogRef} className="bastion-confirm-dialog" aria-labelledby={titleId}>
        <div className="bastion-confirm-body">
          <h1 id={titleId} className="bastion-confirm-title">
            确认在「{targetSession.title}」执行高危/变更命令？
          </h1>
          <Text size="xs" c="dimmed">
            主机：{targetSession.username}@{targetSession.host}:{targetSession.port}。该命令包含删除、权限或服务变更操作，请核对无误后再继续：
          </Text>
          <pre className="bastion-approval-cmd">{commandToRun}</pre>
          <form method="dialog" className="bastion-confirm-actions">
            <Button type="submit" value="cancel" variant="default" size="xs" autoFocus>
              取消
            </Button>
            <Button type="submit" value="confirm" color="red" size="xs">
              确认执行
            </Button>
          </form>
        </div>
      </dialog>
    </span>
  )
}

export function BastionCodeBlockFooter({ session }: CodeBlockActionProps) {
  const { codeRuns } = useBastionStore()
  const [blockKey, setBlockKey] = useState('')
  const anchorRef = useRef<HTMLDivElement>(null)

  useLayoutEffect(() => {
    const id = resolveCodeBlockInstanceKey(anchorRef.current)
    if (id && id !== blockKey) {
      setBlockKey(id)
    }
  })

  const runState = blockKey ? codeRuns[blockKey] : undefined

  if (!runState || runState.result?.raw) {
    return <div ref={anchorRef} hidden />
  }

  const handleSendToAgent = () => {
    const ctx = getBastionPluginContext()
    if (!ctx) return
    const targetChat = session || ctx.api.getActiveSession()
    if (!targetChat) {
      ctx.api.notify({ color: 'yellow', message: '未找到当前对话会话' })
      return
    }
    const res = runState.result
    const exitNote =
      res && res.exit_code >= 0
        ? `exit=${res.exit_code}${res.timed_out ? '，超时截断' : ''}`
        : res?.timed_out
          ? '超时截断'
          : ''
    const body = res
      ? [
          `我已在「${runState.sessionTitle}」执行命令${exitNote ? `（${exitNote}）` : ''}：`,
          '```bash',
          res.command,
          '```',
          '输出如下，请继续协助排查：',
          '```text',
          res.output || '(无输出)',
          '```',
        ].join('\n')
      : `执行出错：${runState.error || '未知错误'}`
    ctx.api.quoteToComposer(targetChat, body)
    ctx.api.notify({ color: 'teal', message: '已将执行结果填入对话输入框，可直接发送给 Agent' })
  }

  const handleOpenTerminal = () => {
    const ctx = getBastionPluginContext()
    const targetChat = session || ctx?.api.getActiveSession()
    setActiveBastionSession(runState.sessionId, chatScopeKey(targetChat))
    ctx?.api.openPluginPanel('bastion-terminal-panel', {
      title: 'SSH 桥接',
      mediaType: 'application/x-bastion-ssh',
      viewerId: 'bastion-ssh',
      sessionId: targetChat?.id,
      agentId: targetChat?.agent_id,
      workspacePath: targetChat?.workspace || undefined,
      connectionId: targetChat?.connection_id || undefined,
    })
  }

  return (
    <div ref={anchorRef} className="bastion-cb-result">
      <div className="bastion-cb-result-head">
        <Group gap={6}>
          <Badge
            size="xs"
            color={
              runState.running
                ? 'blue'
                : runState.error
                  ? 'red'
                  : runState.result?.timed_out
                    ? 'orange'
                    : runState.result?.ok
                      ? 'teal'
                      : 'red'
            }
          >
            {runState.running
              ? '正在远程终端执行…'
              : runState.error
                ? '执行失败'
                : runState.result?.timed_out
                  ? '已超时（部分输出）'
                  : runState.result && runState.result.exit_code >= 0
                    ? `exit ${runState.result.exit_code}`
                    : '已完成'}
          </Badge>
          <Text size="xs" c="dimmed">
            {runState.sessionTitle}
            {runState.result ? ` · ${runState.result.duration_ms} ms` : ''}
          </Text>
        </Group>
        <Group gap={6}>
          {!runState.running && (
            <Button type="button" size="compact-xs" color="teal" variant="light" onClick={handleSendToAgent}>
              发给 Agent 继续排查
            </Button>
          )}
          <Button type="button" size="compact-xs" variant="subtle" color="gray" onClick={handleOpenTerminal}>
            查看终端
          </Button>
          <Button
            type="button"
            size="compact-xs"
            variant="subtle"
            color="gray"
            onClick={() => clearCodeBlockRun(blockKey)}
          >
            关闭
          </Button>
        </Group>
      </div>
      {runState.error ? (
        <Text size="xs" c="red">
          {runState.error}
        </Text>
      ) : runState.result ? (
        <pre className="bastion-cb-result-pre">{runState.result.output || '(命令已执行，无标准输出)'}</pre>
      ) : null}
    </div>
  )
}
