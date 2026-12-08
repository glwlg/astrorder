import { useMemo, useRef, useState } from 'react'
import { ActionIcon, Tooltip } from '@mantine/core'
import { IconLayoutSidebar } from '@tabler/icons-react'
import { ImageLightbox } from '../../../../components/ImageLightbox'
import { MarkdownContent } from '../../../../components/MarkdownContent'
import type { Session } from '../../../../domain/types'
import './markdownPreview.css'

interface MarkdownHeadingItem {
  index: number
  level: number
  text: string
}

function extractMarkdownHeadings(markdown: string): MarkdownHeadingItem[] {
  const lines = markdown.replace(/\r\n/g, '\n').split('\n')
  const items: MarkdownHeadingItem[] = []
  let fenceChar: '`' | '~' | null = null
  let fenceLen = 0

  for (const rawLine of lines) {
    const trimmed = rawLine.trim()
    if (!fenceChar) {
      const openMatch = trimmed.match(/^(`{3,}|~{3,})/)
      if (openMatch) {
        fenceChar = openMatch[1][0] as '`' | '~'
        fenceLen = openMatch[1].length
        continue
      }
    } else {
      const closeRe = new RegExp(`^${fenceChar}{${fenceLen},}\\s*$`)
      if (closeRe.test(trimmed)) {
        fenceChar = null
        fenceLen = 0
      }
      continue
    }
    const headingMatch = trimmed.match(/^(#{1,4})\s+(.+?)(?:\s+#+\s*)?$/)
    if (headingMatch) {
      const cleaned = headingMatch[2]
        .replace(/`([^`]+)`/g, '$1')
        .replace(/\*\*([^*]+)\*\*/g, '$1')
        .replace(/__([^_]+)__/g, '$1')
        .replace(/\*([^*]+)\*/g, '$1')
        .replace(/\[([^\]]+)\]\([^)]+\)/g, '$1')
        .trim()
      if (cleaned) {
        items.push({
          index: items.length,
          level: headingMatch[1].length,
          text: cleaned,
        })
      }
    }
  }
  return items
}

export interface MarkdownPreviewViewProps {
  markdown: string
  session?: Session | null
  compact?: boolean
}

export function MarkdownPreviewView({
  markdown,
  session,
  compact = false,
}: MarkdownPreviewViewProps) {
  const contentRef = useRef<HTMLDivElement>(null)
  const headings = useMemo(() => extractMarkdownHeadings(markdown), [markdown])
  const hasOutline = headings.length >= 2
  const [showOutline, setShowOutline] = useState(!compact)
  const [activeIndex, setActiveIndex] = useState<number>(0)
  const [lightboxImage, setLightboxImage] = useState<string | null>(null)

  const scrollToHeading = (index: number) => {
    setActiveIndex(index)
    if (compact) setShowOutline(false)
    const nodes = contentRef.current?.querySelectorAll('h1, h2, h3, h4')
    const target = nodes?.[index]
    if (target && typeof target.scrollIntoView === 'function') {
      target.scrollIntoView({ behavior: 'smooth', block: 'start' })
    }
  }

  return (
    <div className={`md-preview-root${compact ? ' is-compact' : ''}`} data-testid="markdown-preview-view">
      {hasOutline && showOutline && (
        <>
          {compact && (
            <button
              type="button"
              className="md-preview-outline-backdrop"
              aria-label="关闭目录大纲"
              onClick={() => setShowOutline(false)}
            />
          )}
          <aside className="md-preview-outline" aria-label="文档目录">
            <div className="md-preview-outline-header">
              <span className="md-preview-outline-title">目录</span>
              <Tooltip label="收起目录">
                <ActionIcon
                  variant="subtle"
                  size="xs"
                  color="gray"
                  aria-label="收起目录大纲"
                  onClick={() => setShowOutline(false)}
                >
                  <IconLayoutSidebar size={14} />
                </ActionIcon>
              </Tooltip>
            </div>
            <div className="md-preview-outline-list">
              {headings.map((item) => (
                <button
                  key={`${item.index}-${item.text}`}
                  type="button"
                  className={`md-preview-outline-btn${activeIndex === item.index ? ' is-active' : ''}`}
                  style={{ paddingLeft: 8 + Math.max(0, item.level - 1) * 12 }}
                  title={item.text}
                  onClick={() => scrollToHeading(item.index)}
                >
                  {item.text}
                </button>
              ))}
            </div>
          </aside>
        </>
      )}

      <div className="md-preview-scroll">
        {hasOutline && !showOutline && (
          <div className="md-preview-outline-toggle">
            <Tooltip label="展开目录">
              <ActionIcon
                variant="subtle"
                size="sm"
                color="gray"
                aria-label="展开目录大纲"
                onClick={() => setShowOutline(true)}
              >
                <IconLayoutSidebar size={15} />
              </ActionIcon>
            </Tooltip>
          </div>
        )}
        <article ref={contentRef} className="md-preview-article">
          <MarkdownContent
            value={markdown}
            session={session ?? undefined}
            onImageClick={(url) => setLightboxImage(url)}
          />
        </article>
      </div>

      {lightboxImage && (
        <ImageLightbox
          images={[lightboxImage]}
          index={0}
          onIndexChange={() => undefined}
          onClose={() => setLightboxImage(null)}
        />
      )}
    </div>
  )
}
