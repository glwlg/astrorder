import {
  IconCheck,
  IconChevronDown,
  IconCopy,
  IconFile,
  IconFileText,
  IconFolder,
  IconLayoutSidebarRight,
  IconMovie,
  IconPhoto,
  IconRefresh,
  IconRobot,
  IconTransfer,
  IconX,
} from '@tabler/icons-react'
import { notifications } from '@mantine/notifications'
import { useQuery } from '@tanstack/react-query'
import { useEffect, useMemo, useRef, useState } from 'react'
import type { BotSummary } from '../../api/client'
import type { Session } from '../../domain/types'
import {
  botDeliverablesApi,
  deliverableKindLabel,
  formatDeliverableSize,
  withRawAuthToken,
  type BotDeliverableItem,
  type DeliverableKind,
} from './botDeliverablesApi'

export interface BotDeliverablesCardProps {
  bot: BotSummary
  jobId: string
  session?: Session
  otherBots: BotSummary[]
  onOpenInSidecar?: (item: BotDeliverableItem) => void
  onRelayToBot?: (targetBot: BotSummary, items: BotDeliverableItem[], outputDir: string) => void
  onClose?: () => void
}

function DeliverableKindIcon({ kind, size = 14 }: { kind: DeliverableKind; size?: number }) {
  switch (kind) {
    case 'video':
      return <IconMovie size={size} aria-hidden="true" />
    case 'image':
      return <IconPhoto size={size} aria-hidden="true" />
    case 'subtitle':
    case 'document':
      return <IconFileText size={size} aria-hidden="true" />
    default:
      return <IconFile size={size} aria-hidden="true" />
  }
}

export function BotDeliverablesCard({
  bot,
  jobId,
  session,
  otherBots,
  onOpenInSidecar,
  onRelayToBot,
  onClose,
}: BotDeliverablesCardProps) {
  const [relayMenuOpen, setRelayMenuOpen] = useState(false)
  const [copiedPath, setCopiedPath] = useState<string | null>(null)
  const relayMenuRef = useRef<HTMLDivElement | null>(null)

  const deliverablesQuery = useQuery({
    queryKey: ['astrorder', 'bot-deliverables', bot.id, jobId, session?.id || ''],
    queryFn: () =>
      botDeliverablesApi.listJobDeliverables(bot.id, jobId, {
        sessionId: session?.id,
        agentId: session?.agent_id,
      }),
    staleTime: 10_000,
    retry: false,
  })

  useEffect(() => {
    if (!relayMenuOpen) return
    const handlePointerDown = (event: MouseEvent) => {
      if (relayMenuRef.current && !relayMenuRef.current.contains(event.target as Node)) {
        setRelayMenuOpen(false)
      }
    }
    const handleKeyDown = (event: KeyboardEvent) => {
      if (event.key === 'Escape') setRelayMenuOpen(false)
    }
    document.addEventListener('mousedown', handlePointerDown)
    document.addEventListener('keydown', handleKeyDown)
    return () => {
      document.removeEventListener('mousedown', handlePointerDown)
      document.removeEventListener('keydown', handleKeyDown)
    }
  }, [relayMenuOpen])

  const items = useMemo(() => deliverablesQuery.data?.items || [], [deliverablesQuery.data?.items])
  const outputDir = deliverablesQuery.data?.output_dir || ''

  const videos = useMemo(() => items.filter((item) => item.kind === 'video'), [items])
  const images = useMemo(() => items.filter((item) => item.kind === 'image'), [items])
  const files = useMemo(
    () => items.filter((item) => item.kind !== 'video' && item.kind !== 'image'),
    [items],
  )

  const posterItem = useMemo(() => {
    if (images.length === 0) return undefined
    return (
      images.find((img) => /poster|cover|thumb/i.test(img.name)) ||
      images[0]
    )
  }, [images])

  const vttTrack = useMemo(
    () => items.find((item) => item.kind === 'subtitle' && item.name.toLowerCase().endsWith('.vtt')),
    [items],
  )

  const handleCopyPath = async (item: BotDeliverableItem) => {
    try {
      await navigator.clipboard?.writeText(item.path)
      setCopiedPath(item.path)
      setTimeout(() => {
        setCopiedPath((prev) => (prev === item.path ? null : prev))
      }, 1800)
      notifications.show({
        color: 'teal',
        message: `已复制产物路径：${item.name}`,
      })
    } catch {
      notifications.show({
        color: 'red',
        message: '复制路径失败，请手动复制',
      })
    }
  }

  const handleRelaySelect = (targetBot: BotSummary) => {
    setRelayMenuOpen(false)
    onRelayToBot?.(targetBot, items, outputDir)
  }

  return (
    <section className="bot-deliverables-card" aria-label="任务交付产物">
      <div className="bot-deliverables-header">
        <div className="bot-deliverables-title-wrap">
          <IconFolder size={14} className="bot-deliverables-folder-icon" aria-hidden="true" />
          <span className="bot-deliverables-title">交付产物</span>
          <span className="bot-count-pill">{items.length}</span>
          {outputDir && (
            <code className="bot-deliverables-dir" title={outputDir}>
              {outputDir}
            </code>
          )}
        </div>

        <div className="bot-deliverables-toolbar">
          <button
            type="button"
            className="bot-icon-btn"
            title="刷新产物列表"
            aria-label="刷新产物列表"
            disabled={deliverablesQuery.isFetching}
            onClick={() => void deliverablesQuery.refetch()}
          >
            <IconRefresh size={13} aria-hidden="true" />
          </button>

          {items.length > 0 && (
            <div className="bot-relay-dropdown" ref={relayMenuRef}>
              <button
                type="button"
                className="bot-btn-secondary bot-btn-sm bot-relay-trigger"
                aria-haspopup="menu"
                aria-expanded={relayMenuOpen}
                disabled={otherBots.length === 0}
                title={
                  otherBots.length === 0
                    ? '暂无其他已注册 Bot 可接力'
                    : `将本任务 ${items.length} 个交付产物一键接力给其他 Bot`
                }
                onClick={() => setRelayMenuOpen((open) => !open)}
              >
                <IconTransfer size={13} aria-hidden="true" />
                <span>接力给其他 Bot</span>
                <IconChevronDown size={12} aria-hidden="true" />
              </button>

              {relayMenuOpen && otherBots.length > 0 && (
                <div
                  className="bot-relay-menu"
                  role="menu"
                  aria-label="选择接力目标 Bot"
                >
                  <div className="bot-relay-menu-head">
                    携带全部 {items.length} 个产物接力至：
                  </div>
                  {otherBots.map((target) => (
                    <button
                      key={target.id}
                      type="button"
                      role="menuitem"
                      className="bot-relay-menu-item"
                      onClick={() => handleRelaySelect(target)}
                    >
                      <span className="bot-relay-menu-icon">
                        <IconRobot size={13} aria-hidden="true" />
                      </span>
                      <span className="bot-relay-menu-copy">
                        <span className="bot-relay-menu-name">{target.name}</span>
                        <span className="bot-relay-menu-sub">
                          @{target.slug}
                          {target.description ? ` · ${target.description}` : ''}
                        </span>
                      </span>
                    </button>
                  ))}
                </div>
              )}
            </div>
          )}

          {onClose && (
            <button
              type="button"
              className="bot-icon-btn"
              title="收起产物面板"
              aria-label="收起产物面板"
              onClick={onClose}
            >
              <IconX size={13} aria-hidden="true" />
            </button>
          )}
        </div>
      </div>

      {deliverablesQuery.isLoading ? (
        <div className="bot-deliverables-state">正在扫描任务产物目录…</div>
      ) : deliverablesQuery.isError ? (
        <div className="bot-deliverables-state is-error">
          <span>
            扫描产物失败：
            {deliverablesQuery.error instanceof Error
              ? deliverablesQuery.error.message
              : '无法读取任务输出目录'}
          </span>
          <button
            type="button"
            className="bot-btn-ghost bot-btn-sm"
            onClick={() => void deliverablesQuery.refetch()}
          >
            重试
          </button>
        </div>
      ) : items.length === 0 ? (
        <div className="bot-deliverables-state">
          当前任务目录暂无已发现的交付产物（默认扫描工作区 <code>output/{jobId}/</code>）。
        </div>
      ) : (
        <div className="bot-deliverables-body">
          {/* 1. Inline HTML5 Video Previews */}
          {videos.length > 0 && (
            <div className="bot-deliverables-videos">
              {videos.map((video) => {
                const videoSrc = withRawAuthToken(video.raw_url)
                const posterSrc = posterItem ? withRawAuthToken(posterItem.raw_url) : undefined
                return (
                  <div key={video.path} className="bot-deliverable-video-card">
                    <div className="bot-deliverable-video-stage">
                      <video
                        className="bot-deliverable-video-el"
                        controls
                        preload="metadata"
                        playsInline
                        poster={posterSrc}
                        src={videoSrc}
                        aria-label={`视频预览 ${video.name}`}
                      >
                        {vttTrack && (
                          <track
                            kind="subtitles"
                            src={withRawAuthToken(vttTrack.raw_url)}
                            label={vttTrack.name}
                          />
                        )}
                      </video>
                    </div>
                    <div className="bot-deliverable-card-foot">
                      <div className="bot-deliverable-meta">
                        <span className="bot-deliverable-kind-tag is-video">
                          <IconMovie size={11} aria-hidden="true" />
                          <span>视频</span>
                        </span>
                        <span className="bot-deliverable-name" title={video.relative_path}>
                          {video.name}
                        </span>
                        <span className="bot-deliverable-size">{formatDeliverableSize(video.size)}</span>
                      </div>
                      <div className="bot-deliverable-actions">
                        <button
                          type="button"
                          className="bot-btn-ghost bot-btn-sm"
                          aria-label={`复制路径 ${video.name}`}
                          onClick={() => void handleCopyPath(video)}
                        >
                          {copiedPath === video.path ? (
                            <IconCheck size={12} aria-hidden="true" />
                          ) : (
                            <IconCopy size={12} aria-hidden="true" />
                          )}
                          <span>复制路径</span>
                        </button>
                        {onOpenInSidecar && (
                          <button
                            type="button"
                            className="bot-btn-ghost bot-btn-sm"
                            aria-label={`在侧边栏打开 ${video.name}`}
                            onClick={() => onOpenInSidecar(video)}
                          >
                            <IconLayoutSidebarRight size={12} aria-hidden="true" />
                            <span>侧边栏打开</span>
                          </button>
                        )}
                      </div>
                    </div>
                  </div>
                )
              })}
            </div>
          )}

          {/* 2. Poster & Image Thumbnails */}
          {images.length > 0 && (
            <div className="bot-deliverables-images" aria-label="图片与封面产物">
              {images.map((img) => (
                <div key={img.path} className="bot-deliverable-image-card">
                  <button
                    type="button"
                    className="bot-deliverable-thumb-btn"
                    title={`预览 ${img.name}`}
                    onClick={() => onOpenInSidecar?.(img)}
                  >
                    <img
                      className="bot-deliverable-thumb"
                      src={withRawAuthToken(img.raw_url)}
                      alt={img.name}
                      loading="lazy"
                    />
                  </button>
                  <div className="bot-deliverable-image-foot">
                    <div className="bot-deliverable-image-info">
                      <span className="bot-deliverable-name" title={img.relative_path}>
                        {img.name}
                      </span>
                      <span className="bot-deliverable-size">{formatDeliverableSize(img.size)}</span>
                    </div>
                    <div className="bot-deliverable-icon-actions">
                      <button
                        type="button"
                        className="bot-icon-btn"
                        title="复制路径"
                        aria-label={`复制路径 ${img.name}`}
                        onClick={() => void handleCopyPath(img)}
                      >
                        {copiedPath === img.path ? (
                          <IconCheck size={12} aria-hidden="true" />
                        ) : (
                          <IconCopy size={12} aria-hidden="true" />
                        )}
                      </button>
                      {onOpenInSidecar && (
                        <button
                          type="button"
                          className="bot-icon-btn"
                          title="在侧边栏打开"
                          aria-label={`在侧边栏打开 ${img.name}`}
                          onClick={() => onOpenInSidecar(img)}
                        >
                          <IconLayoutSidebarRight size={12} aria-hidden="true" />
                        </button>
                      )}
                    </div>
                  </div>
                </div>
              ))}
            </div>
          )}

          {/* 3. Subtitles, Documents & Other Deliverables */}
          {files.length > 0 && (
            <ul className="bot-deliverables-file-list" aria-label="字幕与文档产物">
              {files.map((item) => (
                <li key={item.path} className="bot-deliverable-file-row">
                  <div className="bot-deliverable-meta">
                    <span className={`bot-deliverable-kind-tag is-${item.kind}`}>
                      <DeliverableKindIcon kind={item.kind} size={11} />
                      <span>{deliverableKindLabel(item.kind)}</span>
                    </span>
                    <span className="bot-deliverable-name" title={item.path}>
                      {item.name}
                    </span>
                    <span className="bot-deliverable-rel" title={item.relative_path}>
                      {item.relative_path}
                    </span>
                    <span className="bot-deliverable-size">{formatDeliverableSize(item.size)}</span>
                  </div>
                  <div className="bot-deliverable-actions">
                    <button
                      type="button"
                      className="bot-btn-ghost bot-btn-sm"
                      aria-label={`复制路径 ${item.name}`}
                      onClick={() => void handleCopyPath(item)}
                    >
                      {copiedPath === item.path ? (
                        <IconCheck size={12} aria-hidden="true" />
                      ) : (
                        <IconCopy size={12} aria-hidden="true" />
                      )}
                      <span>复制路径</span>
                    </button>
                    {onOpenInSidecar && (
                      <button
                        type="button"
                        className="bot-btn-ghost bot-btn-sm"
                        aria-label={`在侧边栏打开 ${item.name}`}
                        onClick={() => onOpenInSidecar(item)}
                      >
                        <IconLayoutSidebarRight size={12} aria-hidden="true" />
                        <span>侧边栏打开</span>
                      </button>
                    )}
                  </div>
                </li>
              ))}
            </ul>
          )}
        </div>
      )}
    </section>
  )
}
