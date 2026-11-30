import { useCallback, useEffect, useMemo, useRef, useState } from 'react'
import { Button, Group, Text } from '@mantine/core'
import type { ArtifactRef, AstrorderPluginContext, ViewerContext } from '@astrorder/sdk'
import { injectSqlIntoDbxFrame } from './dbxBridge'
import {
  DBX_DEFAULT_UPSTREAM_URL,
  DBX_PROXY_ENTRY_URL,
  EMPTY_SQL_LIST,
  dbxSidecarStore,
  useDbxSidecarStore,
  type DbxSqlEntry,
} from './dbxStore'
import {
  CheckIcon,
  CloseIcon,
  CodeIcon,
  CopyIcon,
  DatabaseIcon,
  ExternalLinkIcon,
  PlayerPlayIcon,
  RefreshIcon,
  SettingsIcon,
} from './icons'

const WSLC_START_CMD =
  'wslc run -d --name astrorder-dbx --restart always -p 127.0.0.1:14224:4224 -e DBX_DISABLE_PASSWORD=true -e DBX_PUBLIC_BASE_PATH=/api/v1/plugins/dbx -v astrorder-dbx-data:/app/data t8y2/dbx:latest'
const HIDDEN_IFRAME_UNMOUNT_GRACE_MS = 20_000

interface DbxStatusPayload {
  configured: boolean
  upstream_url: string
  base_path: string
  reachable: boolean
  authenticated: boolean
  password_required: boolean
  setup_required: boolean
  context_path_mismatch?: boolean
  error?: string
}

function buildProxyEntryUrl(revision: number): string {
  const params = new URLSearchParams()
  try {
    const token = typeof localStorage !== 'undefined' ? localStorage.getItem('astrorder:token') : null
    if (token) params.set('token', token)
  } catch {
    // Ignore storage access errors
  }
  if (revision > 0) params.set('_r', String(revision))
  const qs = params.toString()
  return qs ? `${DBX_PROXY_ENTRY_URL}?${qs}` : DBX_PROXY_ENTRY_URL
}

function resolveSqlFullPath(rawPath: string, workspace?: string | null): string {
  const cleaned = rawPath.trim()
  const ws = workspace ? workspace.trim() : ''
  if (!ws) return cleaned
  const isWindowsAbsolute = /^[a-zA-Z]:[/\\]/.test(cleaned) || cleaned.startsWith('\\\\')
  const isLinuxAbsolute = /^\/(?:home|mnt|Users|tmp|var|private|opt|etc|usr|root)\b/i.test(cleaned)
  const workspaceRoot = ws.replace(/[/\\]+$/, '')
  const isWithinWorkspace =
    cleaned === ws ||
    cleaned.startsWith(`${workspaceRoot}/`) ||
    cleaned.startsWith(`${workspaceRoot}\\`)
  const isAlreadyFull =
    isWindowsAbsolute ||
    isWithinWorkspace ||
    (isLinuxAbsolute && (ws.startsWith('/') || cleaned.startsWith(ws)))
  if (isAlreadyFull) return cleaned
  const relativePart = cleaned.replace(/^[/\\]+/, '')
  const sep = ws.includes('\\') ? '\\' : '/'
  return `${ws}${sep}${relativePart}`
}

function buildSqlSourceArtifact(
  entry: DbxSqlEntry,
  fallbackAgentId: string,
  fallbackConnectionId: string | undefined,
  workspace: string | null | undefined,
): ArtifactRef {
  const sessionId = entry.sessionId
  const agentId = entry.agentId || fallbackAgentId
  const connectionId = entry.connectionId || fallbackConnectionId
  const fullPath = resolveSqlFullPath(entry.path, workspace)
  const queryParams = new URLSearchParams()
  queryParams.set('path', fullPath)
  queryParams.set('session_id', sessionId)
  if (connectionId) {
    queryParams.set('connection_id', connectionId)
  }
  try {
    const token = typeof localStorage !== 'undefined' ? localStorage.getItem('astrorder:token') : null
    if (token) {
      queryParams.set('token', token)
    }
  } catch {
    // Ignore storage access errors
  }
  const readUrl =
    fullPath.startsWith('/api/v1/files/raw') ||
    fullPath.startsWith('http://') ||
    fullPath.startsWith('https://')
      ? fullPath
      : `/api/v1/files/raw?${queryParams.toString()}`

  return {
    id: `local:${sessionId}:${fullPath}`,
    sessionId,
    agentId,
    connectionId,
    name: entry.filename,
    kind: 'workspace_file',
    path: fullPath,
    readUrl,
    mediaType: 'text/plain',
    writable: true,
    metadata: entry.line ? { line: entry.line } : undefined,
  }
}

export interface DbxViewerProps extends ViewerContext {
  ctx: AstrorderPluginContext
}

export function DbxViewer({ ctx, artifact, session, isActive = true }: DbxViewerProps) {
  const sessionKey = artifact.sessionId || session?.id || 'global'
  const provider = ctx.api.usePluginConfig<string>('provider', 'dbx')
  const configuredUpstream = ctx.api.usePluginConfig<string>('upstreamUrl', DBX_DEFAULT_UPSTREAM_URL)
  const configuredCustomUrl = ctx.api.usePluginConfig<string>('customUrl', '')

  const isCustomProvider = provider === 'custom-web'
  const normalizedCustomUrl = (configuredCustomUrl || '').trim()
  const isValidCustomUrl = /^https?:\/\/[^/\s]+/i.test(normalizedCustomUrl)
  const sqlItems = useDbxSidecarStore((s) => s.itemsBySession[sessionKey] || EMPTY_SQL_LIST)
  const pendingRequest = useDbxSidecarStore((s) => s.pendingRequest)
  const hasPendingForSession = Boolean(
    pendingRequest &&
      (pendingRequest.sessionId === sessionKey || pendingRequest.sessionId === 'global'),
  )

  const [status, setStatus] = useState<DbxStatusPayload | null>(null)
  const [checking, setChecking] = useState(false)
  const [iframeRevision, setIframeRevision] = useState(0)
  const [iframeLoaded, setIframeLoaded] = useState(false)
  const [liveStatus, setLiveStatus] = useState('')
  // Never mount the hidden DBX iframe or poll dbx-status while the tab/sidecar is inactive;
  // unmount after a brief grace period when hidden so DBX's internal polling stops completely.
  const [frameMounted, setFrameMounted] = useState(() => Boolean(isActive || hasPendingForSession))

  const iframeRef = useRef<HTMLIFrameElement | null>(null)
  const toolbarRef = useRef<HTMLDivElement | null>(null)

  useEffect(() => {
    if (isActive || hasPendingForSession) {
      setFrameMounted(true)
      return
    }
    if (!frameMounted) return
    const timer = window.setTimeout(() => {
      setFrameMounted(false)
      setIframeLoaded(false)
    }, HIDDEN_IFRAME_UNMOUNT_GRACE_MS)
    return () => window.clearTimeout(timer)
  }, [frameMounted, hasPendingForSession, isActive])

  const checkStatus = useCallback(async () => {
    if (isCustomProvider) {
      setChecking(false)
      setStatus({
        configured: isValidCustomUrl,
        upstream_url: normalizedCustomUrl,
        base_path: '',
        reachable: isValidCustomUrl,
        authenticated: true,
        password_required: false,
        setup_required: false,
        error: isValidCustomUrl
          ? ''
          : '请在「插件管理 → 数据库管理工具 → 参数配置」中填写自定义 Web 工具地址',
      })
      return
    }
    setChecking(true)
    try {
      const res = await ctx.api.fetch('/api/v1/plugins/dbx-status')
      if (!res.ok) {
        setStatus({
          configured: true,
          upstream_url: configuredUpstream || DBX_DEFAULT_UPSTREAM_URL,
          base_path: '/api/v1/plugins/dbx',
          reachable: false,
          authenticated: false,
          password_required: false,
          setup_required: false,
          error: `状态检查失败（HTTP ${res.status}）`,
        })
        return
      }
      const payload = (await res.json()) as DbxStatusPayload
      setStatus(payload)
    } catch (err) {
      setStatus({
        configured: true,
        upstream_url: configuredUpstream || DBX_DEFAULT_UPSTREAM_URL,
        base_path: '/api/v1/plugins/dbx',
        reachable: false,
        authenticated: false,
        password_required: false,
        setup_required: false,
        error: err instanceof Error ? err.message : '无法检查数据库服务状态',
      })
    } finally {
      setChecking(false)
    }
  }, [configuredUpstream, ctx.api, isCustomProvider, isValidCustomUrl, normalizedCustomUrl])

  useEffect(() => {
    if (!frameMounted) return
    void checkStatus()
  }, [checkStatus, frameMounted])

  // Roving tabindex fallback only when native focusgroup is unavailable.
  useEffect(() => {
    const bar = toolbarRef.current
    if (!bar || 'focusGroup' in HTMLElement.prototype) return

    const getControls = () =>
      Array.from(bar.querySelectorAll<HTMLButtonElement>('button')).filter(
        (btn) => btn.offsetParent !== null || btn.getClientRects().length > 0,
      )

    const syncInitial = () => {
      const controls = getControls()
      if (!controls.some((btn) => btn.tabIndex === 0) && controls[0]) {
        controls.forEach((btn, idx) => {
          btn.tabIndex = idx === 0 ? 0 : -1
        })
      }
    }
    syncInitial()

    const handleFocusIn = (event: FocusEvent) => {
      const controls = getControls()
      const target = event.target as HTMLButtonElement | null
      if (target && controls.includes(target)) {
        controls.forEach((btn) => {
          btn.tabIndex = btn === target ? 0 : -1
        })
      }
    }

    const handleKeyDown = (event: KeyboardEvent) => {
      const controls = getControls()
      if (controls.length === 0) return
      const currentIndex = controls.indexOf(document.activeElement as HTMLButtonElement)
      if (currentIndex < 0) return

      const rtl = getComputedStyle(bar).direction === 'rtl'
      let nextIndex = -1
      if (event.key === 'ArrowRight') nextIndex = (currentIndex + (rtl ? -1 : 1) + controls.length) % controls.length
      else if (event.key === 'ArrowLeft') nextIndex = (currentIndex + (rtl ? 1 : -1) + controls.length) % controls.length
      else if (event.key === 'Home') nextIndex = 0
      else if (event.key === 'End') nextIndex = controls.length - 1
      else return

      event.preventDefault()
      controls.forEach((btn, idx) => {
        btn.tabIndex = idx === nextIndex ? 0 : -1
      })
      controls[nextIndex]?.focus()
    }

    bar.addEventListener('focusin', handleFocusIn)
    bar.addEventListener('keydown', handleKeyDown)
    return () => {
      bar.removeEventListener('focusin', handleFocusIn)
      bar.removeEventListener('keydown', handleKeyDown)
    }
  }, [status?.reachable])

  // Deliver queued SQL into the live same-origin DBX iframe whenever a request
  // arrives or the iframe finishes loading. For custom web providers, keep the
  // SQL ready in the checklist strip for one-click copy.
  useEffect(() => {
    if (!pendingRequest) return
    if (pendingRequest.sessionId !== sessionKey && pendingRequest.sessionId !== 'global') return

    const list = dbxSidecarStore.getState().itemsBySession[pendingRequest.sessionId] || EMPTY_SQL_LIST
    const entry = list.find((item) => item.id === pendingRequest.entryId)
    if (!entry) {
      dbxSidecarStore.clearPendingRequest(pendingRequest.requestId)
      return
    }

    if (isCustomProvider) {
      dbxSidecarStore.clearPendingRequest(pendingRequest.requestId)
      dbxSidecarStore.markEntryStatus(pendingRequest.sessionId, entry.id, 'injected')
      const hint = `已将 ${entry.filename} 加入顶部 SQL 清单，点击复制按钮即可粘贴到当前数据库工具执行`
      setLiveStatus(hint)
      ctx.api.notify({ color: 'teal', message: hint })
      return
    }

    if (!status?.reachable || status.context_path_mismatch || !iframeLoaded) return

    const controller = new AbortController()
    void injectSqlIntoDbxFrame(
      iframeRef.current,
      {
        filename: entry.filename,
        path: entry.path,
        content: entry.content,
        line: entry.line,
        forceNew: pendingRequest.forceNew,
      },
      { signal: controller.signal },
    ).then((result) => {
      if (controller.signal.aborted) return
      dbxSidecarStore.clearPendingRequest(pendingRequest.requestId)
      if (result.ok) {
        dbxSidecarStore.markEntryStatus(pendingRequest.sessionId, entry.id, 'injected')
        const hint = result.connectionBound
          ? `已将 ${entry.filename} 载入右侧数据库工具（请确认目标数据库后手动执行）`
          : `已将 ${entry.filename} 载入右侧数据库工具（请先选择目标连接后手动执行）`
        setLiveStatus(hint)
        ctx.api.notify({ color: 'teal', message: hint })
      } else {
        dbxSidecarStore.markEntryStatus(pendingRequest.sessionId, entry.id, 'failed', result.reason)
        setLiveStatus(result.reason || '载入数据库工具失败')
        ctx.api.notify({
          color: 'yellow',
          title: `未能自动载入 ${entry.filename}`,
          message: result.reason || '可点击上方 SQL 标签重试或复制 SQL 粘贴到查询窗口',
        })
      }
    })

    return () => controller.abort()
  }, [
    ctx.api,
    pendingRequest,
    sessionKey,
    isCustomProvider,
    status?.reachable,
    status?.context_path_mismatch,
    iframeLoaded,
  ])

  const iframeSrc = useMemo(
    () => (isCustomProvider ? normalizedCustomUrl : buildProxyEntryUrl(iframeRevision)),
    [iframeRevision, isCustomProvider, normalizedCustomUrl],
  )

  useEffect(() => {
    setIframeLoaded(false)
  }, [provider, iframeSrc])

  const handleRefresh = () => {
    setIframeLoaded(false)
    setIframeRevision((v) => v + 1)
    void checkStatus()
    setLiveStatus('正在重新连接数据库服务')
  }

  const handleOpenExternal = () => {
    const targetUrl =
      isCustomProvider && isValidCustomUrl ? normalizedCustomUrl : DBX_PROXY_ENTRY_URL
    ctx.api.openExternal(targetUrl)
  }

  const handleOpenPluginSettings = () => {
    ctx.api.openSettings({ tab: 'plugins', pluginId: ctx.pluginId })
  }

  const handleCopySql = async (entry: DbxSqlEntry) => {
    try {
      if (!navigator.clipboard?.writeText) throw new Error('clipboard unavailable')
      await navigator.clipboard.writeText(entry.content)
      setLiveStatus(`已复制 ${entry.filename} 的 SQL 内容`)
      ctx.api.notify({ color: 'teal', message: `已复制 ${entry.filename} 的 SQL 内容` })
    } catch {
      setLiveStatus('复制失败')
      ctx.api.notify({ color: 'red', message: '无法写入剪贴板' })
    }
  }

  const handleCopyLaunchCmd = async () => {
    try {
      if (!navigator.clipboard?.writeText) throw new Error('clipboard unavailable')
      await navigator.clipboard.writeText(WSLC_START_CMD)
      setLiveStatus('已复制 wslc 启动命令')
      ctx.api.notify({ color: 'teal', message: '已复制 wslc 启动命令' })
    } catch {
      setLiveStatus('复制启动命令失败')
    }
  }

  const handleOpenSourceInMonaco = (entry: DbxSqlEntry) => {
    if (entry.isSnippet) {
      ctx.api.openArtifact(
        {
          id: entry.path,
          name: entry.filename,
          kind: 'workspace_file',
          mediaType: 'text/plain',
          readUrl: '',
          writable: false,
          sessionId: entry.sessionId,
          agentId: entry.agentId || artifact.agentId,
          connectionId: entry.connectionId || artifact.connectionId,
          metadata: { inlineContent: entry.content },
        },
        'monaco-viewer',
      )
      return
    }
    const sqlArtifact = buildSqlSourceArtifact(
      entry,
      artifact.agentId,
      artifact.connectionId,
      session?.workspace,
    )
    ctx.api.openArtifact(sqlArtifact, 'monaco-viewer')
  }

  const canRenderFrame = isCustomProvider
    ? isValidCustomUrl
    : Boolean(status?.reachable && !status?.context_path_mismatch)
  const upstreamDisplay = isCustomProvider
    ? normalizedCustomUrl || '未配置 Web 地址'
    : status?.upstream_url || configuredUpstream || DBX_DEFAULT_UPSTREAM_URL
  const statusDotClass = checking
    ? 'is-checking'
    : canRenderFrame
      ? 'is-online'
      : 'is-offline'

  return (
    <div className="sidecar-dbx-viewer">
      <div
        ref={toolbarRef}
        className="sidecar-dbx-toolbar"
        role="toolbar"
        aria-label="数据库工作台工具栏"
        {...({ focusgroup: 'toolbar wrap' } as Record<string, string>)}
      >
        <div className="sidecar-dbx-toolbar-left">
          <span
            className={`sidecar-dbx-status-dot ${statusDotClass}`}
            aria-hidden="true"
            title={
              canRenderFrame
                ? '数据库服务已连接'
                : checking
                  ? '正在检测数据库服务'
                  : '数据库服务未连接'
            }
          />
          <DatabaseIcon size={15} style={{ color: 'var(--astr-indigo)', flexShrink: 0 }} />
          <span className="sidecar-dbx-title">数据库</span>
          <span className="sidecar-dbx-upstream" title={upstreamDisplay}>
            {upstreamDisplay}
          </span>
        </div>

        <div className="sidecar-dbx-toolbar-group" role="group" aria-label="数据库页面操作">
          <button
            type="button"
            className="sidecar-dbx-btn"
            aria-label="刷新数据库工作台"
            title="刷新"
            onClick={handleRefresh}
          >
            <RefreshIcon size={14} />
            <span className="sidecar-dbx-btn-label">刷新</span>
          </button>
          <button
            type="button"
            className="sidecar-dbx-btn"
            aria-label="在新标签页打开数据库工作台"
            title="在新标签页打开"
            onClick={handleOpenExternal}
          >
            <ExternalLinkIcon size={14} />
            <span className="sidecar-dbx-btn-label">新窗口</span>
          </button>
        </div>
        <span className="sidecar-dbx-separator" role="separator" aria-orientation="vertical" />
        <div className="sidecar-dbx-toolbar-group" role="group" aria-label="数据库插件配置">
          <button
            type="button"
            className="sidecar-dbx-btn"
            aria-label="管理数据库插件"
            title="管理数据库插件"
            onClick={handleOpenPluginSettings}
          >
            <SettingsIcon size={14} />
          </button>
        </div>
      </div>

      {sqlItems.length > 0 && (
        <div className="sidecar-dbx-sql-strip" role="region" aria-label="本次会话待执行 SQL 清单">
          <span className="sidecar-dbx-sql-strip-label">SQL 清单 ({sqlItems.length})</span>
          {sqlItems.map((entry) => (
            <div
              key={entry.id}
              className={`sidecar-dbx-sql-chip ${entry.executed ? 'is-executed' : ''} ${entry.status === 'failed' ? 'is-failed' : ''}`}
            >
              <button
                type="button"
                className="sidecar-dbx-chip-action"
                aria-pressed={entry.executed}
                aria-label={entry.executed ? `取消标记 ${entry.filename} 已执行` : `标记 ${entry.filename} 已执行`}
                title={entry.executed ? '已标记执行完成（点击取消）' : '标记为已手动执行'}
                onClick={() => dbxSidecarStore.toggleExecuted(sessionKey, entry.id)}
              >
                <CheckIcon size={13} />
              </button>
              <button
                type="button"
                className="sidecar-dbx-sql-name"
                title={`${entry.path}\n点击重新载入到查询标签页`}
                onClick={() => dbxSidecarStore.requestInject(sessionKey, entry.id)}
              >
                <PlayerPlayIcon size={11} />
                <span>{entry.filename}</span>
              </button>
              <button
                type="button"
                className="sidecar-dbx-chip-action"
                aria-label={`复制 ${entry.filename} 的 SQL`}
                title="复制 SQL 内容"
                onClick={() => { void handleCopySql(entry) }}
              >
                <CopyIcon size={12} />
              </button>
              <button
                type="button"
                className="sidecar-dbx-chip-action"
                aria-label={`查看 ${entry.filename} 源码`}
                title="在编辑器查看源码"
                onClick={() => handleOpenSourceInMonaco(entry)}
              >
                <CodeIcon size={12} />
              </button>
              <button
                type="button"
                className="sidecar-dbx-chip-action"
                aria-label={`移除 ${entry.filename}`}
                title="从清单移除"
                onClick={() => dbxSidecarStore.removeEntry(sessionKey, entry.id)}
              >
                <CloseIcon size={12} />
              </button>
            </div>
          ))}
        </div>
      )}

      <p role="status" className="dbx-sr-only">
        {liveStatus}
      </p>

      <div className="sidecar-dbx-stage">
        {frameMounted && canRenderFrame ? (
          <iframe
            ref={iframeRef}
            key={`${provider}-${iframeRevision}`}
            src={iframeSrc}
            title="数据库工作台"
            className="sidecar-dbx-iframe"
            onLoad={() => setIframeLoaded(true)}
          />
        ) : (
          <div className="sidecar-dbx-fallback">
            <div className="sidecar-dbx-fallback-card">
              <Group gap="xs">
                <DatabaseIcon size={20} style={{ color: 'var(--astr-indigo)' }} />
                <Text fw={600} size="sm">
                  {checking ? '正在检测数据库服务…' : '数据库服务暂不可用'}
                </Text>
              </Group>
              <Text size="xs" c="dimmed">
                当前插件实现：<code>{isCustomProvider ? '自定义 Web 工具' : 'DBX'}</code> · 服务地址：<code>{upstreamDisplay}</code>
              </Text>
              {status?.error && (
                <Text size="xs" c="red">
                  {status.error}
                </Text>
              )}
              {!isCustomProvider && (
                <>
                  <Text size="xs" c="dimmed">
                    本机可用 Windows 自带 <code>wslc</code> 容器启动 DBX（无密码、仅监听本机回环）：
                  </Text>
                  <pre className="sidecar-dbx-cmd">{WSLC_START_CMD}</pre>
                </>
              )}
              <Group gap="xs">
                <Button
                  size="xs"
                  color="indigo"
                  leftSection={<RefreshIcon size={14} />}
                  loading={checking}
                  onClick={() => { void checkStatus() }}
                >
                  重新检测
                </Button>
                {!isCustomProvider && (
                  <Button
                    size="xs"
                    variant="light"
                    color="gray"
                    leftSection={<CopyIcon size={14} />}
                    onClick={() => { void handleCopyLaunchCmd() }}
                  >
                    复制启动命令
                  </Button>
                )}
                <Button
                  size="xs"
                  variant="subtle"
                  color="indigo"
                  leftSection={<SettingsIcon size={14} />}
                  onClick={handleOpenPluginSettings}
                >
                  修改工具配置
                </Button>
              </Group>
            </div>
          </div>
        )}
      </div>
    </div>
  )
}
