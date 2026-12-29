import { memo, useCallback, useEffect, useMemo, useRef, useState } from 'react'
import { ActionIcon, Badge, Button, Group, LoadingOverlay, SegmentedControl, Text, Tooltip } from '@mantine/core'
import { notifications } from '@mantine/notifications'
import {
  IconChevronLeft,
  IconChevronRight,
  IconCopy,
  IconDownload,
  IconExternalLink,
  IconLayoutSidebar,
  IconListDetails,
  IconMessageForward,
  IconPresentation,
  IconRefresh,
  IconZoomIn,
  IconZoomOut,
} from '@tabler/icons-react'
import {
  PptxViewer as PptxRendererViewer,
  RECOMMENDED_ZIP_LIMITS,
  type SlideHandle,
} from '@aiden0z/pptx-renderer'
import { api, authenticatedApiFetch, type PptxPreviewResponse, type PptxSlidePreview } from '../../../../api/client'
import { ExportMenu } from '../../../office/export/ExportMenu'
import { dispatchQuoteToComposer } from '../../../chat/composerEvents'
import { downloadFile, openFileWithSystemApp } from '../../fileTransfer'
import type { ViewerContext } from '../../types'
import './pptxViewer.css'

type PptxViewMode = 'visual' | 'outline'

function slideToMarkdown(slide: PptxSlidePreview): string {
  const lines: string[] = [`## 第 ${slide.index} 页：${slide.title}`]
  for (const p of slide.paragraphs || []) {
    const indent = '  '.repeat(Math.max(0, p.level || 0))
    lines.push(`${indent}- ${p.text}`)
  }
  for (const tbl of slide.tables || []) {
    if (!tbl.rows.length) continue
    lines.push('')
    tbl.rows.forEach((row, idx) => {
      lines.push(`| ${row.map((c) => c.replace(/\|/g, '\\|')).join(' | ')} |`)
      if (idx === 0) {
        lines.push(`| ${row.map(() => '---').join(' | ')} |`)
      }
    })
  }
  if (slide.notes?.trim()) {
    lines.push('', `> 演讲备注：${slide.notes.trim()}`)
  }
  return lines.join('\n')
}

const PptxSlideThumbnail = memo(function PptxSlideThumbnail({
  viewer,
  slideIndex,
  aspectRatio,
}: {
  viewer: PptxRendererViewer
  slideIndex: number
  aspectRatio: string
}) {
  const hostRef = useRef<HTMLDivElement | null>(null)
  const [visible, setVisible] = useState(() => slideIndex < 6)

  useEffect(() => {
    if (visible) return
    const el = hostRef.current
    if (!el || typeof IntersectionObserver === 'undefined') {
      setVisible(true)
      return
    }
    const observer = new IntersectionObserver(
      (entries) => {
        if (entries.some((entry) => entry.isIntersecting)) {
          setVisible(true)
          observer.disconnect()
        }
      },
      { rootMargin: '220px 0px' },
    )
    observer.observe(el)
    return () => observer.disconnect()
  }, [visible])

  useEffect(() => {
    if (!visible) return
    const host = hostRef.current
    if (!host) return
    host.replaceChildren()
    let handle: SlideHandle | null = null
    try {
      const targetWidth = Math.max(120, Math.round(host.clientWidth || 166))
      handle = viewer.renderThumbnailToContainer(slideIndex, host, { width: targetWidth })
    } catch {
      // Ignore individual thumbnail render failures; outline metadata still renders below.
    }
    return () => {
      try {
        handle?.dispose()
      } catch {
        // ignore cleanup errors
      }
      host.replaceChildren()
    }
  }, [viewer, slideIndex, visible])

  return (
    <div
      ref={hostRef}
      className="pptx-thumb-canvas"
      style={{ aspectRatio }}
      aria-hidden="true"
    />
  )
})

export function PptxViewer({ artifact, session, toolbarAction, isActive = true, surface = 'desktop' }: ViewerContext) {
  const [deck, setDeck] = useState<PptxPreviewResponse | null>(null)
  const [visualViewer, setVisualViewer] = useState<PptxRendererViewer | null>(null)
  const [visualMeta, setVisualMeta] = useState<{ slideCount: number; width: number; height: number } | null>(null)
  const [visualError, setVisualError] = useState('')
  const [viewMode, setViewMode] = useState<PptxViewMode>('visual')
  const [zoomPercent, setZoomPercent] = useState(100)
  const [loading, setLoading] = useState(true)
  const [error, setError] = useState('')
  const [activeIndex, setActiveIndex] = useState(0)
  const [showOutline, setShowOutline] = useState(() => surface !== 'mobile')
  const [revision, setRevision] = useState(0)

  const visualHostRef = useRef<HTMLDivElement | null>(null)
  const viewerInstanceRef = useRef<PptxRendererViewer | null>(null)
  const prevViewModeRef = useRef<PptxViewMode>(viewMode)

  const filePath = artifact.path || artifact.name
  const effectiveSessionId = session?.id || artifact.sessionId
  const effectiveConnectionId = session?.connection_id || artifact.connectionId || null

  const rawPptxUrl = useMemo(() => {
    if (artifact.readUrl && !artifact.readUrl.startsWith('/api/v1/files/read')) {
      return artifact.readUrl
    }
    if (!filePath) return ''
    const params = new URLSearchParams({ path: filePath })
    if (effectiveSessionId) params.set('session_id', effectiveSessionId)
    if (effectiveConnectionId) params.set('connection_id', effectiveConnectionId)
    return `/api/v1/files/raw?${params.toString()}`
  }, [artifact.readUrl, effectiveConnectionId, effectiveSessionId, filePath])

  const disposeVisualViewer = useCallback(() => {
    if (viewerInstanceRef.current) {
      try {
        viewerInstanceRef.current.destroy()
      } catch {
        // ignore dispose errors
      }
      viewerInstanceRef.current = null
    }
    visualHostRef.current?.replaceChildren()
    setVisualViewer(null)
    setVisualMeta(null)
  }, [])

  useEffect(() => {
    if (!filePath) {
      setError('缺少 PPT 文件路径')
      setLoading(false)
      return
    }

    const controller = new AbortController()
    setLoading(true)
    setError('')
    setVisualError('')
    setZoomPercent(100)
    disposeVisualViewer()

    const loadPreviewMetadata = async (): Promise<{ ok: boolean; data?: PptxPreviewResponse; message?: string }> => {
      try {
        const res = await api.previewPptx({
          path: filePath,
          sessionId: effectiveSessionId,
          connectionId: effectiveConnectionId,
        })
        if (!controller.signal.aborted) {
          setDeck(res)
        }
        return { ok: true, data: res }
      } catch (cause) {
        return {
          ok: false,
          message: cause instanceof Error ? cause.message : '加载 PPT 大纲失败',
        }
      }
    }

    const loadVisualDeck = async (): Promise<{ ok: boolean; message?: string }> => {
      if (!rawPptxUrl) {
        return { ok: false, message: '缺少 PPT 原始文件地址' }
      }
      try {
        const response = await authenticatedApiFetch(rawPptxUrl, { signal: controller.signal })
        if (!response.ok) {
          throw new Error(`读取 PPT 文件失败 (${response.status})`)
        }
        const arrayBuffer = await response.arrayBuffer()
        if (controller.signal.aborted) return { ok: false }
        if (!arrayBuffer || arrayBuffer.byteLength === 0) {
          throw new Error('PPT 文件内容为空')
        }
        const host = visualHostRef.current
        if (!host) {
          throw new Error('PPT 渲染画布未就绪')
        }
        host.replaceChildren()
        const instance = new PptxRendererViewer(host, {
          fitMode: 'contain',
          zoomPercent: 100,
          externalMedia: 'block',
          pdfjs: false,
          lazyMedia: true,
          lazySlides: true,
          zipLimits: RECOMMENDED_ZIP_LIMITS,
          onSlideChange: (idx) => {
            if (!controller.signal.aborted) {
              setActiveIndex(idx)
            }
          },
        })
        viewerInstanceRef.current = instance
        await instance.open(arrayBuffer, {
          renderMode: 'slide',
          signal: controller.signal,
          lazyMedia: true,
          lazySlides: true,
        })
        if (controller.signal.aborted) {
          instance.destroy()
          if (viewerInstanceRef.current === instance) {
            viewerInstanceRef.current = null
          }
          return { ok: false }
        }
        if (instance.slideCount <= 0) {
          throw new Error('PPT 中未找到可渲染的幻灯片')
        }
        setVisualViewer(instance)
        setVisualMeta({
          slideCount: instance.slideCount,
          width: instance.slideWidth || 960,
          height: instance.slideHeight || 540,
        })
        return { ok: true }
      } catch (cause) {
        if (controller.signal.aborted) return { ok: false }
        disposeVisualViewer()
        const message = cause instanceof Error ? cause.message : 'PPT 视觉渲染失败'
        setVisualError(message)
        return { ok: false, message }
      }
    }

    void (async () => {
      const [metaResult, visualResult] = await Promise.all([loadPreviewMetadata(), loadVisualDeck()])
      if (controller.signal.aborted) return

      setActiveIndex(0)
      if (visualResult.ok) {
        setViewMode('visual')
        setError('')
      } else if (metaResult.ok) {
        setViewMode('outline')
        setError('')
      } else {
        setError(visualResult.message || metaResult.message || '加载 PPT 失败')
      }
      setLoading(false)
    })()

    return () => {
      controller.abort()
      disposeVisualViewer()
    }
  }, [disposeVisualViewer, effectiveConnectionId, effectiveSessionId, filePath, rawPptxUrl, revision])

  const outlineSlides = deck?.slides || []
  const totalSlides = visualMeta?.slideCount || deck?.slide_count || outlineSlides.length
  const safeActiveIndex = Math.min(activeIndex, Math.max(0, totalSlides - 1))
  const currentOutlineSlide = outlineSlides[safeActiveIndex] || null
  const slideAspectRatio = visualMeta && visualMeta.width > 0 && visualMeta.height > 0
    ? `${visualMeta.width} / ${visualMeta.height}`
    : '16 / 9'

  // Sync visual slide when activeIndex changes or returning from outline mode.
  useEffect(() => {
    const prevMode = prevViewModeRef.current
    prevViewModeRef.current = viewMode
    const instance = viewerInstanceRef.current
    if (!instance || viewMode !== 'visual' || !visualMeta) return
    if (instance.currentSlideIndex !== safeActiveIndex) {
      void instance.goToSlide(safeActiveIndex)
    } else if (prevMode === 'outline') {
      const raf = window.requestAnimationFrame(() => {
        void instance.goToSlide(safeActiveIndex)
      })
      return () => window.cancelAnimationFrame(raf)
    }
  }, [safeActiveIndex, viewMode, visualMeta])

  // Sync zoom percentage with visual renderer.
  useEffect(() => {
    const instance = viewerInstanceRef.current
    if (!instance || !visualMeta) return
    if (instance.zoomPercent !== zoomPercent) {
      void instance.setZoom(zoomPercent)
    }
  }, [zoomPercent, visualMeta])

  const allSlidesMarkdown = useMemo(() => {
    if (!outlineSlides.length) return ''
    const header = deck?.title ? `# ${deck.title}\n\n` : ''
    return `${header}${outlineSlides.map(slideToMarkdown).join('\n\n')}`
  }, [deck?.title, outlineSlides])

  useEffect(() => {
    if (!isActive || totalSlides <= 0) return
    const onKeyDown = (e: KeyboardEvent) => {
      const target = e.target as HTMLElement | null
      if (target && (target.tagName === 'INPUT' || target.tagName === 'TEXTAREA' || target.isContentEditable)) return
      if (e.key === 'ArrowRight' || e.key === 'PageDown') {
        setActiveIndex((prev) => Math.min(totalSlides - 1, prev + 1))
      } else if (e.key === 'ArrowLeft' || e.key === 'PageUp') {
        setActiveIndex((prev) => Math.max(0, prev - 1))
      }
    }
    window.addEventListener('keydown', onKeyDown)
    return () => window.removeEventListener('keydown', onKeyDown)
  }, [isActive, totalSlides])

  const quoteToChat = (scope: 'slide' | 'all') => {
    if (!deck || !currentOutlineSlide) return
    const text =
      scope === 'slide'
        ? `请参考 PPT《${deck.name}》第 ${currentOutlineSlide.index} 页内容：\n\n${slideToMarkdown(currentOutlineSlide)}`
        : `请参考 PPT《${deck.name}》（共 ${deck.slide_count} 页）大纲与要点：\n\n${outlineSlides.map(slideToMarkdown).join('\n\n')}`
    dispatchQuoteToComposer({
      agentId: session?.agent_id || artifact.agentId,
      sessionId: effectiveSessionId,
      text: text.slice(0, 6000),
    })
  }

  const copyCurrentSlide = async () => {
    if (!currentOutlineSlide) return
    try {
      await navigator.clipboard.writeText(slideToMarkdown(currentOutlineSlide))
      notifications.show({ color: 'teal', message: `已复制第 ${currentOutlineSlide.index} 页内容` })
    } catch {
      notifications.show({ color: 'red', message: '复制失败' })
    }
  }

  const openNative = async () => {
    if (!filePath) return
    await openFileWithSystemApp(filePath, {
      action: 'open',
      sessionId: effectiveSessionId,
      connectionId: effectiveConnectionId,
    })
  }

  const isCoverSlide = useMemo(() => {
    if (!currentOutlineSlide) return false
    return (
      currentOutlineSlide.index === 1 &&
      (currentOutlineSlide.paragraphs?.length || 0) <= 2 &&
      (currentOutlineSlide.tables?.length || 0) === 0 &&
      (currentOutlineSlide.images?.length || 0) === 0
    )
  }, [currentOutlineSlide])

  const slideIndices = useMemo(() => Array.from({ length: totalSlides }, (_, idx) => idx), [totalSlides])
  const hasVisual = Boolean(visualViewer && visualMeta)
  const hasOutline = outlineSlides.length > 0
  const effectiveViewMode: PptxViewMode =
    viewMode === 'visual' && hasVisual
      ? 'visual'
      : hasOutline
        ? 'outline'
        : 'visual'

  return (
    <div className="pptx-viewer-root" aria-label={`PPT 预览：${artifact.name}`}>
      <div className="pptx-viewer-toolbar">
        <Group gap={6} wrap="nowrap" style={{ minWidth: 0 }}>
          <Tooltip label={showOutline ? '收起幻灯片导航' : '展开幻灯片导航'}>
            <ActionIcon
              variant={showOutline ? 'light' : 'subtle'}
              size="sm"
              aria-label="切换页签大纲"
              onClick={() => setShowOutline((v) => !v)}
            >
              <IconLayoutSidebar size={15} />
            </ActionIcon>
          </Tooltip>
          <Text size="xs" fw={600} truncate title={artifact.name} maw={220}>
            {deck?.title || artifact.name}
          </Text>
          {totalSlides > 0 && (
            <Badge size="xs" variant="light" color="orange">
              {safeActiveIndex + 1} / {totalSlides} 页
            </Badge>
          )}
        </Group>

        <Group gap={4} wrap="nowrap">
          {hasVisual && hasOutline && (
            <SegmentedControl
              size="xs"
              value={effectiveViewMode}
              onChange={(val) => setViewMode(val as PptxViewMode)}
              data={[
                {
                  value: 'visual',
                  label: (
                    <span className="pptx-mode-label">
                      <IconPresentation size={12} aria-hidden="true" />
                      <span>幻灯片</span>
                    </span>
                  ),
                },
                {
                  value: 'outline',
                  label: (
                    <span className="pptx-mode-label">
                      <IconListDetails size={12} aria-hidden="true" />
                      <span>大纲</span>
                    </span>
                  ),
                },
              ]}
            />
          )}
          {effectiveViewMode === 'visual' && hasVisual && (
            <Group gap={2} wrap="nowrap" className="pptx-zoom-group">
              <Tooltip label="缩小">
                <ActionIcon
                  variant="subtle"
                  size="sm"
                  aria-label="缩小幻灯片"
                  disabled={zoomPercent <= 50}
                  onClick={() => setZoomPercent((z) => Math.max(50, z - 25))}
                >
                  <IconZoomOut size={14} />
                </ActionIcon>
              </Tooltip>
              <Tooltip label="重置为适应宽度">
                <button
                  type="button"
                  className="pptx-zoom-pill"
                  onClick={() => setZoomPercent(100)}
                >
                  {zoomPercent}%
                </button>
              </Tooltip>
              <Tooltip label="放大">
                <ActionIcon
                  variant="subtle"
                  size="sm"
                  aria-label="放大幻灯片"
                  disabled={zoomPercent >= 200}
                  onClick={() => setZoomPercent((z) => Math.min(200, z + 25))}
                >
                  <IconZoomIn size={14} />
                </ActionIcon>
              </Tooltip>
            </Group>
          )}
          {totalSlides > 1 && (
            <>
              <ActionIcon
                variant="subtle"
                size="sm"
                aria-label="上一页"
                disabled={safeActiveIndex <= 0}
                onClick={() => setActiveIndex((prev) => Math.max(0, prev - 1))}
              >
                <IconChevronLeft size={15} />
              </ActionIcon>
              <ActionIcon
                variant="subtle"
                size="sm"
                aria-label="下一页"
                disabled={safeActiveIndex >= totalSlides - 1}
                onClick={() => setActiveIndex((prev) => Math.min(totalSlides - 1, prev + 1))}
              >
                <IconChevronRight size={15} />
              </ActionIcon>
            </>
          )}
          <Button
            size="compact-xs"
            variant="light"
            color="indigo"
            leftSection={<IconMessageForward size={13} />}
            disabled={!currentOutlineSlide}
            onClick={() => quoteToChat('slide')}
          >
            引用当前页
          </Button>
          <Button
            size="compact-xs"
            variant="subtle"
            color="gray"
            disabled={!outlineSlides.length}
            onClick={() => quoteToChat('all')}
          >
            引用整份
          </Button>
          <Tooltip label="复制当前页">
            <ActionIcon variant="subtle" size="sm" aria-label="复制当前页" disabled={!currentOutlineSlide} onClick={() => void copyCurrentSlide()}>
              <IconCopy size={14} />
            </ActionIcon>
          </Tooltip>
          <ExportMenu
            markdown={allSlidesMarkdown}
            title={deck?.title || artifact.name}
            fileName={(deck?.name || artifact.name).replace(/\.pptx$/i, '')}
            workspace={session?.workspace}
            sessionId={effectiveSessionId}
            connectionId={effectiveConnectionId}
            variant="button"
            buttonLabel="导出"
          />
          {toolbarAction}
          <Tooltip label="重新加载">
            <ActionIcon variant="subtle" size="sm" aria-label="重新加载" onClick={() => setRevision((r) => r + 1)}>
              <IconRefresh size={14} />
            </ActionIcon>
          </Tooltip>
          {filePath && (
            <Tooltip label="用系统默认应用打开">
              <ActionIcon variant="subtle" size="sm" aria-label="外部打开" onClick={() => void openNative()}>
                <IconExternalLink size={14} />
              </ActionIcon>
            </Tooltip>
          )}
          {rawPptxUrl && (
            <Tooltip label="下载">
              <ActionIcon
                variant="subtle"
                size="sm"
                aria-label="下载文件"
                onClick={() => void downloadFile(`${rawPptxUrl}${rawPptxUrl.includes('?') ? '&' : '?'}download=1`, artifact.name)}
              >
                <IconDownload size={14} />
              </ActionIcon>
            </Tooltip>
          )}
        </Group>
      </div>

      <div className="pptx-viewer-body">
        <LoadingOverlay visible={loading} />
        {error ? (
          <div style={{ padding: 28, textAlign: 'center', width: '100%' }}>
            <Text size="sm" c="dimmed">{error}</Text>
            <Group justify="center" gap="xs" mt="md">
              <Button size="xs" variant="light" onClick={() => setRevision((r) => r + 1)}>
                重试
              </Button>
              {filePath && (
                <Button size="xs" variant="default" leftSection={<IconExternalLink size={13} />} onClick={() => void openNative()}>
                  用系统默认应用打开
                </Button>
              )}
            </Group>
          </div>
        ) : (
          <>
            {showOutline && totalSlides > 0 && (
              <aside className="pptx-outline-rail" aria-label="幻灯片页签">
                {slideIndices.map((idx) => {
                  const sl = outlineSlides[idx]
                  const slideNumber = sl?.index ?? idx + 1
                  const slideTitle = sl?.title || `第 ${slideNumber} 页`
                  return (
                    <button
                      key={idx}
                      type="button"
                      className={`pptx-thumb-btn${idx === safeActiveIndex ? ' is-active' : ''}`}
                      onClick={() => setActiveIndex(idx)}
                    >
                      {visualViewer && visualMeta && (
                        <PptxSlideThumbnail
                          viewer={visualViewer}
                          slideIndex={idx}
                          aspectRatio={slideAspectRatio}
                        />
                      )}
                      <div className="pptx-thumb-meta">
                        <span>第 {slideNumber} 页</span>
                        <span>
                          {sl?.tables?.length ? '表 ' : ''}
                          {sl?.images?.length ? '图' : ''}
                        </span>
                      </div>
                      <div className="pptx-thumb-title">{slideTitle}</div>
                    </button>
                  )
                })}
              </aside>
            )}

            <main className="pptx-stage-scroll">
              <section
                className={`pptx-visual-shell${!hasVisual ? ' is-empty' : ''}`}
                aria-label={`第 ${safeActiveIndex + 1} 页幻灯片视图`}
                style={{
                  display: effectiveViewMode === 'visual' ? 'block' : 'none',
                }}
              >
                <div
                  ref={visualHostRef}
                  className="pptx-visual-host"
                  data-testid="pptx-visual-host"
                />
              </section>

              {effectiveViewMode === 'outline' && currentOutlineSlide && (
                <>
                  {visualError && (
                    <div className="pptx-fallback-banner" role="status">
                      <span>当前以大纲文本模式展示（可点击右上角「用系统默认应用打开」在 PowerPoint / WPS 中查看完整版式）</span>
                    </div>
                  )}
                  <section className={`pptx-slide-card${isCoverSlide ? ' is-cover' : ''}`} aria-label={`第 ${currentOutlineSlide.index} 页`}>
                    <div className="pptx-slide-top-accent" aria-hidden="true" />
                    <h2 className="pptx-slide-title">{currentOutlineSlide.title}</h2>

                    {currentOutlineSlide.paragraphs.length > 0 && (
                      <div className="pptx-slide-paragraphs">
                        {currentOutlineSlide.paragraphs.map((p, idx) => (
                          <p
                            key={idx}
                            className={`pptx-slide-para${p.bold ? ' is-bold' : ''}`}
                            style={{ paddingLeft: (p.level || 0) * 20 }}
                          >
                            {p.text}
                          </p>
                        ))}
                      </div>
                    )}

                    {(currentOutlineSlide.tables || []).map((tbl, ti) => (
                      <div key={ti} className="pptx-slide-table-wrap">
                        <table className="pptx-slide-table">
                          {tbl.rows.length > 0 && (
                            <thead>
                              <tr>
                                {tbl.rows[0].map((cell, ci) => (
                                  <th key={ci}>{cell}</th>
                                ))}
                              </tr>
                            </thead>
                          )}
                          {tbl.rows.length > 1 && (
                            <tbody>
                              {tbl.rows.slice(1).map((row, ri) => (
                                <tr key={ri}>
                                  {row.map((cell, ci) => (
                                    <td key={ci}>{cell}</td>
                                  ))}
                                </tr>
                              ))}
                            </tbody>
                          )}
                        </table>
                      </div>
                    ))}

                    {(currentOutlineSlide.images || []).length > 0 && (
                      <div className="pptx-slide-images">
                        {currentOutlineSlide.images!.map((uri, ii) => (
                          <img key={ii} src={uri} alt={`幻灯片插图 ${ii + 1}`} />
                        ))}
                      </div>
                    )}

                    <div className="pptx-slide-footer">
                      {currentOutlineSlide.index} / {totalSlides}
                    </div>
                  </section>
                </>
              )}

              {currentOutlineSlide?.notes?.trim() && (
                <section className="pptx-notes-panel" aria-label="演讲备注">
                  <h4>演讲备注</h4>
                  <p>{currentOutlineSlide.notes}</p>
                </section>
              )}
            </main>
          </>
        )}
      </div>
    </div>
  )
}
