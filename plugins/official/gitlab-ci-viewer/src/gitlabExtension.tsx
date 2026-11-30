import { useCallback, useEffect, useId, useRef, useState } from 'react'
import { Tooltip, UnstyledButton } from '@mantine/core'
import type {
  AstrorderPluginContext,
  Session,
  StatusBarSlotContext,
} from '@astrorder/sdk'
import type {
  GitLabApiClient,
  GitLabJobSummary,
  GitLabPipelineDetailResponse,
  GitLabPipelinesResponse,
} from './api'
import {
  AlertTriangleIcon,
  BellIcon,
  BellOffIcon,
  BellRingingIcon,
  ExternalLinkIcon,
  GitlabIcon,
  ListDetailsIcon,
  MessageForwardIcon,
} from './icons'
import {
  buildGitLabProjectKey,
  formatPipelineDuration,
  gitLabStatusMeta,
  isActiveGitLabStatus,
  notifyGitPushForProject,
  useGitLabPipelines,
  useGitLabWatches,
} from './useGitLabCI'

export const GITLAB_CI_PLUGIN_ID = 'gitlab-ci-viewer'
export const GITLAB_CI_PANEL_ID = 'ci-panel'

export function openGitLabCIPanel(
  ctx: AstrorderPluginContext,
  session: Session,
  pipelineId?: number,
): void {
  if (!session.workspace) {
    ctx.api.notify({ color: 'yellow', message: '该会话没有可确认的工作区目录。' })
    return
  }
  ctx.api.openPluginPanel(GITLAB_CI_PANEL_ID, {
    title: 'GitLab CI',
    mediaType: 'application/x-gitlab-ci',
    viewerId: GITLAB_CI_PLUGIN_ID,
    sessionId: session.id,
    agentId: session.agent_id,
    workspacePath: session.workspace || undefined,
    connectionId: session.connection_id || undefined,
    params: pipelineId && pipelineId > 0 ? { pipeline_id: pipelineId } : undefined,
  })
}

export function formatGitLabStatusQuote(data: GitLabPipelinesResponse): string {
  const repoPath = data.repo?.project_path || 'GitLab 仓库'
  const pipeline = data.latest_pipeline
  if (!pipeline) {
    const branchPart = data.repo?.branch ? `（分支 \`${data.repo.branch}\`）` : ''
    return `[GitLab CI 状态] ${repoPath} · 暂无流水线记录${branchPart}\n`
  }
  const meta = gitLabStatusMeta(pipeline.status)
  const parts = [
    `[GitLab CI 状态] ${repoPath}`,
    `Pipeline #${pipeline.id}`,
    `${meta.label} (${pipeline.status})`,
    `分支 \`${pipeline.ref}\` @ \`${pipeline.short_sha}\``,
  ]
  if (pipeline.duration) {
    parts.push(`耗时 ${formatPipelineDuration(pipeline.duration)}`)
  }
  if (pipeline.author_name) {
    parts.push(`提交人 ${pipeline.author_name}`)
  }
  if (pipeline.matches_head) {
    parts.push('当前 HEAD')
  }
  const commitLine = pipeline.commit_title ? `\n提交：${pipeline.commit_title}` : ''
  const urlLine = pipeline.web_url ? `\n链接：${pipeline.web_url}` : ''
  return `${parts.join(' · ')}${commitLine}${urlLine}\n`
}

export function formatGitLabPipelineJobsQuote(
  data: GitLabPipelinesResponse,
  detail: GitLabPipelineDetailResponse,
): string {
  const repoPath = detail.repo?.project_path || data.repo?.project_path || 'GitLab 仓库'
  const pipeline = detail.pipeline
  const meta = gitLabStatusMeta(pipeline.status)
  const failedJobs = (detail.jobs || []).filter((j) => j.status === 'failed' && !j.is_bridge)
  const targetJobs: GitLabJobSummary[] =
    failedJobs.length > 0
      ? failedJobs
      : (detail.jobs || []).filter((j) => !j.is_bridge).slice(0, 8)
  const tag = failedJobs.length > 0 ? '[GitLab CI 失败作业]' : '[GitLab CI 作业概况]'
  const commitPart = pipeline.commit_title ? ` · ${pipeline.commit_title}` : ''
  const header = `${tag} ${repoPath} · Pipeline #${pipeline.id} · ${meta.label} (${pipeline.status}) · 分支 \`${pipeline.ref}\` @ \`${pipeline.short_sha}\`${commitPart}`
  if (targetJobs.length === 0) {
    return `${header}\n`
  }
  const lines = targetJobs.map((job) => {
    const jMeta = gitLabStatusMeta(job.status)
    const attrs = [`#${job.id}`, `stage: \`${job.stage}\``, jMeta.label]
    if (job.failure_reason) attrs.push(`失败原因: \`${job.failure_reason}\``)
    if (job.duration) attrs.push(`耗时 ${formatPipelineDuration(job.duration)}`)
    return `- \`${job.name}\` (${attrs.join(', ')})`
  })
  return `${header}\n${lines.join('\n')}\n`
}

export interface GitLabComposerStatusPillProps extends StatusBarSlotContext {
  ctx: AstrorderPluginContext
  api: GitLabApiClient
}

export function GitLabComposerStatusPill({
  ctx,
  api,
  session,
  statusUnavailable,
  statusLoading,
  branch,
  ahead,
}: GitLabComposerStatusPillProps) {
  const gitlab = useGitLabPipelines(api, session, {
    enabled: !statusUnavailable && !statusLoading && Boolean(branch),
    limit: 15,
    branch,
    isPanelActive: false,
  })
  // Detect manual `git push` (e.g. external terminal) when ahead drops from >0 to 0 on the same project+branch.
  const prevAheadRef = useRef<{ projectKey: string; branch: string; ahead: number } | null>(null)
  useEffect(() => {
    const projectKey = buildGitLabProjectKey(session.workspace, session.connection_id)
    const normBranch = (branch || '').trim()
    if (!projectKey || !normBranch || typeof ahead !== 'number') return
    const prev = prevAheadRef.current
    prevAheadRef.current = { projectKey, branch: normBranch, ahead }
    if (
      prev &&
      prev.projectKey === projectKey &&
      prev.branch === normBranch &&
      prev.ahead > 0 &&
      ahead === 0
    ) {
      notifyGitPushForProject(session.workspace, session.connection_id, {
        sessionId: session.id,
        delayMs: 2_000,
      })
    }
  }, [ahead, branch, session.connection_id, session.id, session.workspace])
  const rawId = useId()
  const menuId = `gitlab-ci-ctx-${rawId.replace(/[^a-zA-Z0-9_-]/g, '')}`
  const anchorRef = useRef<HTMLSpanElement | null>(null)
  const popoverRef = useRef<HTMLDivElement | null>(null)
  const menuListRef = useRef<HTMLDivElement | null>(null)
  const [fallbackOpen, setFallbackOpen] = useState(false)
  const [fallbackPos, setFallbackPos] = useState<{ left: number; bottom: number } | null>(null)
  const [quotingJobs, setQuotingJobs] = useState(false)

  const closeMenu = useCallback(() => {
    setFallbackOpen(false)
    const el = popoverRef.current
    if (el && typeof (el as HTMLElement & { hidePopover?: () => void }).hidePopover === 'function') {
      try {
        if (el.matches(':popover-open')) {
          ;(el as HTMLElement & { hidePopover: () => void }).hidePopover()
        }
      } catch {
        // Ignore if already closed or unsupported
      }
    }
  }, [])

  const focusFirstMenuItem = useCallback(() => {
    const first = menuListRef.current?.querySelector<HTMLButtonElement>('button:not(:disabled)')
    first?.focus()
  }, [])

  useEffect(() => {
    const el = popoverRef.current
    if (!el) return
    const onToggle = (ev: Event) => {
      const toggleEv = ev as Event & { newState?: string }
      if (toggleEv.newState === 'open') {
        requestAnimationFrame(focusFirstMenuItem)
      } else if (toggleEv.newState === 'closed') {
        setFallbackOpen(false)
      }
    }
    el.addEventListener('toggle', onToggle)
    return () => el.removeEventListener('toggle', onToggle)
  }, [focusFirstMenuItem])

  useEffect(() => {
    if (!fallbackOpen) return
    requestAnimationFrame(focusFirstMenuItem)
    const onPointerDown = (ev: MouseEvent) => {
      if (popoverRef.current?.contains(ev.target as Node)) return
      setFallbackOpen(false)
    }
    const onKeyDown = (ev: KeyboardEvent) => {
      if (ev.key === 'Escape') {
        ev.preventDefault()
        setFallbackOpen(false)
      }
    }
    document.addEventListener('mousedown', onPointerDown, true)
    document.addEventListener('keydown', onKeyDown, true)
    return () => {
      document.removeEventListener('mousedown', onPointerDown, true)
      document.removeEventListener('keydown', onKeyDown, true)
    }
  }, [fallbackOpen, focusFirstMenuItem])

  const matchedGitLab = Boolean(!statusUnavailable && gitlab.data?.matched)
  const latestCandidate = gitlab.data?.latest_pipeline || gitlab.data?.pipelines?.[0] || null
  const watches = useGitLabWatches(api, session, {
    enabled: matchedGitLab,
    refreshToken: latestCandidate ? `${latestCandidate.id}:${latestCandidate.status}` : '',
  })

  if (!matchedGitLab || !gitlab.data) {
    return null
  }
  const gitlabData = gitlab.data
  const latestPipeline = latestCandidate
  const latestPipelineMeta = latestPipeline ? gitLabStatusMeta(latestPipeline.status) : null
  const activeWatch = latestPipeline ? watches.findActiveWatchForPipeline(latestPipeline.id) : null
  const isLatestActive = Boolean(latestPipeline && isActiveGitLabStatus(latestPipeline.status))
  const canToggleWatch = Boolean(latestPipeline && session.id && (isLatestActive || activeWatch))

  const handleToggleWatch = async () => {
    if (!latestPipeline || !session.id) return
    try {
      if (activeWatch) {
        await watches.cancelWatch(activeWatch.id)
        ctx.api.notify({ color: 'gray', message: `已取消 Pipeline #${latestPipeline.id} 的完成通知监控` })
      } else if (isLatestActive) {
        const res = await watches.startWatch(latestPipeline.id, {
          notifyOnSuccess: true,
          autoFetchFailedLogs: true,
        })
        ctx.api.notify({
          color: 'indigo',
          message: res.reused
            ? `Pipeline #${latestPipeline.id} 已在监控中，完成后将通知本会话`
            : `已开启 Pipeline #${latestPipeline.id} 监控：完成后通知本会话，失败自动拉日志`,
        })
      }
    } catch (err) {
      ctx.api.notify({ color: 'red', message: err instanceof Error ? err.message : '切换流水线监控失败' })
    }
  }

  const openContextMenu = (e: React.MouseEvent<HTMLButtonElement>) => {
    e.preventDefault()
    e.stopPropagation()
    const x = e.clientX
    const y = e.clientY
    const popoverEl = popoverRef.current
    const anchorEl = anchorRef.current
    if (!popoverEl || !anchorEl) return

    anchorEl.style.left = `${x}px`
    anchorEl.style.top = `${y}px`

    const menuWidth = 224
    const clampedLeft = Math.max(8, Math.min(window.innerWidth - menuWidth - 8, x))
    const bottomOffset = Math.max(8, window.innerHeight - y + 6)
    const supportsPopover = typeof (popoverEl as HTMLElement & { showPopover?: unknown }).showPopover === 'function'
    const supportsAnchor =
      typeof CSS !== 'undefined' &&
      typeof CSS.supports === 'function' &&
      CSS.supports('position-area: block-start')

    if (supportsPopover) {
      if (!supportsAnchor) {
        popoverEl.style.left = `${clampedLeft}px`
        popoverEl.style.bottom = `${bottomOffset}px`
        popoverEl.style.top = 'auto'
      } else {
        popoverEl.style.removeProperty('left')
        popoverEl.style.removeProperty('bottom')
        popoverEl.style.removeProperty('top')
      }
      try {
        if (popoverEl.matches(':popover-open')) {
          ;(popoverEl as HTMLElement & { hidePopover: () => void }).hidePopover()
        }
      } catch {
        // Ignore if not currently open
      }
      try {
        ;(popoverEl as HTMLElement & { showPopover: (opts?: { source?: HTMLElement }) => void }).showPopover({
          source: anchorEl,
        })
      } catch {
        try {
          ;(popoverEl as HTMLElement & { showPopover: () => void }).showPopover()
        } catch {
          setFallbackPos({ left: clampedLeft, bottom: bottomOffset })
          setFallbackOpen(true)
        }
      }
    } else {
      setFallbackPos({ left: clampedLeft, bottom: bottomOffset })
      setFallbackOpen(true)
    }
  }

  const handleMenuKeyDown = (e: React.KeyboardEvent<HTMLDivElement>) => {
    if (e.key === 'Escape') {
      e.preventDefault()
      closeMenu()
      return
    }
    if ('focusGroup' in HTMLElement.prototype) return
    const items = Array.from(menuListRef.current?.querySelectorAll<HTMLButtonElement>('button:not(:disabled)') || [])
    if (items.length === 0) return
    const currentIdx = items.indexOf(document.activeElement as HTMLButtonElement)
    if (e.key === 'ArrowDown') {
      e.preventDefault()
      items[(currentIdx + 1 + items.length) % items.length]?.focus()
    } else if (e.key === 'ArrowUp') {
      e.preventDefault()
      items[(currentIdx - 1 + items.length) % items.length]?.focus()
    } else if (e.key === 'Home') {
      e.preventDefault()
      items[0]?.focus()
    } else if (e.key === 'End') {
      e.preventDefault()
      items[items.length - 1]?.focus()
    }
  }

  const handleQuoteStatus = () => {
    closeMenu()
    ctx.api.quoteToComposer(session, formatGitLabStatusQuote(gitlabData))
    ctx.api.notify({ color: 'indigo', message: '已引用 GitLab CI 状态到对话框' })
  }

  const handleQuotePipelineJobs = async () => {
    closeMenu()
    if (!latestPipeline) {
      handleQuoteStatus()
      return
    }
    setQuotingJobs(true)
    try {
      const detail = await api.getPipelineDetail(latestPipeline.id, {
        workspace: session.workspace || undefined,
        connection_id: session.connection_id || undefined,
        session_id: session.id,
      })
      ctx.api.quoteToComposer(session, formatGitLabPipelineJobsQuote(gitlabData, detail))
      ctx.api.notify({
        color: 'indigo',
        message:
          latestPipeline.status === 'failed'
            ? `已引用 Pipeline #${latestPipeline.id} 失败作业详情到对话框`
            : `已引用 Pipeline #${latestPipeline.id} 作业概况到对话框`,
      })
    } catch {
      ctx.api.quoteToComposer(session, formatGitLabStatusQuote(gitlabData))
      ctx.api.notify({ color: 'blue', message: '拉取作业明细失败，已降级引用 CI 状态摘要' })
    } finally {
      setQuotingJobs(false)
    }
  }

  return (
    <span className="composer-gitlab-pill-wrap">
      <Tooltip
        label={
          latestPipeline
            ? `${gitlabData.repo?.project_path || 'GitLab'} · #${latestPipeline.id} (${latestPipeline.ref} @ ${latestPipeline.short_sha}${
                latestPipeline.matches_head
                  ? ' · 当前 HEAD'
                  : latestPipeline.matches_branch
                    ? ' · 分支最新'
                    : ''
              })${
                latestPipeline.commit_title
                  ? ` · ${
                      latestPipeline.commit_title.length > 64
                        ? `${latestPipeline.commit_title.slice(0, 64)}…`
                        : latestPipeline.commit_title
                    }`
                  : ''
              }${
                activeWatch ? ' · 已监控（完成后通知会话 / 失败自动拉日志）' : ''
              } — 左键查看流水线与日志，右键引用到对话框`
            : `${gitlabData.repo?.project_path || 'GitLab'} — 左键查看流水线，右键引用到对话框`
        }
      >
        <UnstyledButton
          className={`composer-gitlab-pill${latestPipelineMeta ? ` is-${latestPipelineMeta.tone}` : ''}${activeWatch ? ' is-watching' : ''}`}
          aria-label="查看 GitLab CI 流水线"
          aria-haspopup="menu"
          onClick={() => openGitLabCIPanel(ctx, session, latestPipeline?.id)}
          onContextMenu={openContextMenu}
        >
          <GitlabIcon size={13} color="#e24329" />
          {latestPipeline && latestPipelineMeta ? (
            <>
              <span
                className={`composer-gitlab-dot${latestPipelineMeta.spinning ? ' is-pulsing' : ''}`}
                style={{ backgroundColor: latestPipelineMeta.dotColor }}
              />
              <span className="composer-gitlab-id">#{latestPipeline.id}</span>
              <span>{latestPipelineMeta.label}</span>
              {activeWatch && (
                <span className="composer-gitlab-watch-badge" aria-label="已开启完成通知">
                  <BellRingingIcon size={11} />
                </span>
              )}
            </>
          ) : (
            <span>GitLab CI</span>
          )}
        </UnstyledButton>
      </Tooltip>

      {canToggleWatch && latestPipeline && (
        <Tooltip
          label={
            activeWatch
              ? `正在监控 #${latestPipeline.id}（完成后通知本会话 / 失败自动拉日志）· 点击取消监控`
              : `开启 #${latestPipeline.id} 监控：完成后通知本会话，失败自动拉日志`
          }
          withArrow
        >
          <UnstyledButton
            className={`composer-gitlab-watch-btn${activeWatch ? ' is-active' : ''}`}
            aria-label={activeWatch ? '取消流水线完成通知监控' : '开启流水线完成通知监控'}
            aria-pressed={Boolean(activeWatch)}
            disabled={watches.mutating}
            onClick={(e) => {
              e.stopPropagation()
              void handleToggleWatch()
            }}
          >
            {activeWatch ? <BellRingingIcon size={12} /> : <BellIcon size={12} />}
          </UnstyledButton>
        </Tooltip>
      )}

      <span ref={anchorRef} className="composer-gitlab-menu-anchor" aria-hidden="true" />
      <div
        ref={popoverRef}
        id={menuId}
        {...({ popover: 'auto' } as Record<string, string>)}
        className="composer-gitlab-context-menu"
        data-open={fallbackOpen ? 'true' : undefined}
        style={
          fallbackOpen && fallbackPos
            ? { display: 'block', left: `${fallbackPos.left}px`, bottom: `${fallbackPos.bottom}px` }
            : undefined
        }
      >
        <div
          ref={menuListRef}
          role="menu"
          aria-label="GitLab CI 状态操作"
          {...({ focusgroup: 'menu nomemory' } as Record<string, string>)}
          className="composer-gitlab-context-list"
          onKeyDown={handleMenuKeyDown}
        >
          {canToggleWatch && latestPipeline && (
            <>
              <button
                type="button"
                role="menuitem"
                className="composer-gitlab-context-item"
                disabled={watches.mutating}
                onClick={() => {
                  closeMenu()
                  void handleToggleWatch()
                }}
              >
                {activeWatch ? (
                  <BellOffIcon size={14} />
                ) : (
                  <BellIcon size={14} color="var(--astr-accent, var(--astr-blue, #4f46e5))" />
                )}
                <span>
                  {activeWatch
                    ? `取消完成通知（#${latestPipeline.id}）`
                    : '完成后通知会话 / 失败自动拉日志'}
                </span>
              </button>
              <div role="separator" className="composer-gitlab-context-sep" />
            </>
          )}

          <button
            type="button"
            role="menuitem"
            className="composer-gitlab-context-item"
            onClick={handleQuoteStatus}
          >
            <MessageForwardIcon size={14} />
            <span>引用 CI 状态到对话框</span>
          </button>

          {latestPipeline && (
            <button
              type="button"
              role="menuitem"
              className="composer-gitlab-context-item"
              disabled={quotingJobs}
              onClick={() => { void handleQuotePipelineJobs() }}
            >
              {latestPipeline.status === 'failed' ? (
                <AlertTriangleIcon size={14} color="var(--astr-red, #e03131)" />
              ) : (
                <ListDetailsIcon size={14} />
              )}
              <span>
                {latestPipeline.status === 'failed'
                  ? '引用失败作业详情到对话框'
                  : '引用流水线作业概况到对话框'}
              </span>
            </button>
          )}

          <div role="separator" className="composer-gitlab-context-sep" />

          <button
            type="button"
            role="menuitem"
            className="composer-gitlab-context-item"
            onClick={() => {
              closeMenu()
              openGitLabCIPanel(ctx, session, latestPipeline?.id)
            }}
          >
            <GitlabIcon size={14} color="#e24329" />
            <span>打开 GitLab CI 面板</span>
          </button>

          {latestPipeline?.web_url && (
            <button
              type="button"
              role="menuitem"
              className="composer-gitlab-context-item"
              onClick={() => {
                closeMenu()
                ctx.api.openExternal(latestPipeline.web_url)
              }}
            >
              <ExternalLinkIcon size={14} />
              <span>在 GitLab 网页中打开</span>
            </button>
          )}
        </div>
      </div>
    </span>
  )
}
