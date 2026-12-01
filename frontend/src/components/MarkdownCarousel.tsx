import { useCallback, useEffect, useMemo, useRef, useState, type ReactNode } from 'react'
import { IconChevronLeft, IconChevronRight } from '@tabler/icons-react'
import './markdownCarousel.css'

const SLIDE_LINE_RE = /^\s*<!--\s*slide\s*-->\s*$/i
const SLIDE_INLINE_RE = /<!--\s*slide\s*-->/i
const SINGLE_IMAGE_RE = /^!\[([^\]]*)\]\((?:<[^>]+>|[^)\s]+)(?:\s+"[^"]*")?\)$/

/**
 * Splits a fenced `carousel` markdown block into trimmed slides using `<!-- slide -->`
 * markers while ignoring markers inside nested fenced code blocks.
 */
export function parseCarouselSlides(raw: string): string[] {
  const normalized = raw.replace(/\r\n/g, '\n').trim()
  if (!normalized) return []

  const lines = normalized.split('\n')
  const slides: string[] = []
  let buf: string[] = []
  let fenceChar: '`' | '~' | null = null
  let fenceLen = 0

  for (const line of lines) {
    const trimmed = line.trim()
    if (!fenceChar) {
      const openMatch = trimmed.match(/^(`{3,}|~{3,})/)
      if (openMatch) {
        fenceChar = openMatch[1][0] as '`' | '~'
        fenceLen = openMatch[1].length
        buf.push(line)
        continue
      }
      if (SLIDE_LINE_RE.test(trimmed)) {
        const slide = buf.join('\n').trim()
        if (slide) slides.push(slide)
        buf = []
        continue
      }
    } else {
      const closeRe = new RegExp(`^${fenceChar}{${fenceLen},}\\s*$`)
      if (closeRe.test(trimmed)) {
        fenceChar = null
        fenceLen = 0
      }
    }
    buf.push(line)
  }

  const tail = buf.join('\n').trim()
  if (tail) slides.push(tail)

  if (slides.length === 1 && SLIDE_INLINE_RE.test(slides[0]) && !/^(`{3,}|~{3,})/m.test(slides[0])) {
    return slides[0]
      .split(SLIDE_INLINE_RE)
      .map((s) => s.trim())
      .filter(Boolean)
  }
  return slides
}

/**
 * Extracts alt text when a slide consists solely of a single Markdown image so the
 * description can be rendered cleanly as a caption below the image.
 */
export function extractSingleImageAlt(slideMarkdown: string): string | null {
  const match = slideMarkdown.trim().match(SINGLE_IMAGE_RE)
  if (!match) return null
  const alt = match[1].trim()
  return alt || null
}

function prefersReducedMotion(): boolean {
  if (typeof window === 'undefined' || typeof window.matchMedia !== 'function') return false
  return window.matchMedia('(prefers-reduced-motion: reduce)').matches
}

export interface MarkdownCarouselProps {
  raw: string
  renderSlide: (slideMarkdown: string, index: number, total: number) => ReactNode
}

export function MarkdownCarousel({ raw, renderSlide }: MarkdownCarouselProps) {
  const slides = useMemo(() => parseCarouselSlides(raw), [raw])
  const captions = useMemo(() => slides.map(extractSingleImageAlt), [slides])
  const total = slides.length

  const [activeIndex, setActiveIndex] = useState(0)
  const [announcement, setAnnouncement] = useState('')
  const trackRef = useRef<HTMLDivElement>(null)
  const prevBtnRef = useRef<HTMLButtonElement>(null)
  const nextBtnRef = useRef<HTMLButtonElement>(null)
  const pendingTargetRef = useRef<number | null>(null)
  const pendingOriginLeftRef = useRef<number | null>(null)
  const lastSettledRef = useRef<number>(0)
  const rafRef = useRef<number | null>(null)
  const settleTimerRef = useRef<number | null>(null)

  const clampIndex = useCallback(
    (idx: number) => Math.max(0, Math.min(total - 1, idx)),
    [total],
  )

  const measureNearestIndex = useCallback((): number => {
    const track = trackRef.current
    if (!track || total <= 1) return 0
    const children = track.children
    if (!children.length) return 0
    const trackCenter = track.scrollLeft + track.clientWidth / 2
    let nearest = 0
    let bestDist = Infinity
    for (let i = 0; i < children.length; i++) {
      const el = children[i] as HTMLElement
      const center = el.offsetLeft + el.offsetWidth / 2
      const dist = Math.abs(center - trackCenter)
      if (dist < bestDist) {
        bestDist = dist
        nearest = i
      }
    }
    return clampIndex(nearest)
  }, [clampIndex, total])

  const handleSettle = useCallback(() => {
    const track = trackRef.current
    if (
      pendingTargetRef.current !== null &&
      pendingOriginLeftRef.current !== null &&
      track &&
      track.clientWidth > 0 &&
      Math.abs(track.scrollLeft - pendingOriginLeftRef.current) < 1
    ) {
      // Ignore an earlier settle firing at the exact scroll position where a new scroll was just requested.
      return
    }
    const settled = pendingTargetRef.current !== null && (!track || track.clientWidth === 0)
      ? pendingTargetRef.current
      : measureNearestIndex()
    pendingTargetRef.current = null
    pendingOriginLeftRef.current = null
    setActiveIndex(settled)
    if (settled !== lastSettledRef.current) {
      lastSettledRef.current = settled
      setAnnouncement(`第 ${settled + 1} 张，共 ${total} 张`)
    }
  }, [measureNearestIndex, total])

  const scrollToSlide = useCallback((nextIdx: number) => {
    if (total <= 1) return
    const target = clampIndex(nextIdx)
    const wasPrevFocused = typeof document !== 'undefined' && document.activeElement === prevBtnRef.current
    const wasNextFocused = typeof document !== 'undefined' && document.activeElement === nextBtnRef.current

    const track = trackRef.current
    const slideEl = track?.children[target] as HTMLElement | undefined
    const willScroll = Boolean(
      track &&
      slideEl &&
      track.clientWidth > 0 &&
      typeof track.scrollTo === 'function' &&
      Math.abs(slideEl.offsetLeft - track.scrollLeft) >= 1,
    )

    pendingTargetRef.current = willScroll ? target : null
    pendingOriginLeftRef.current = willScroll && track ? track.scrollLeft : null
    setActiveIndex(target)
    if (target !== lastSettledRef.current) {
      lastSettledRef.current = target
      setAnnouncement(`第 ${target + 1} 张，共 ${total} 张`)
    }

    // Redirect focus if the currently focused prev/next control becomes disabled at an end.
    if (target === 0 && wasPrevFocused) {
      nextBtnRef.current?.focus()
    } else if (target === total - 1 && wasNextFocused) {
      prevBtnRef.current?.focus()
    }

    if (willScroll && track && slideEl) {
      track.scrollTo({
        left: slideEl.offsetLeft,
        behavior: prefersReducedMotion() ? 'instant' : 'smooth',
      })
    }
  }, [clampIndex, total])

  const stepSlide = useCallback((delta: number) => {
    const base = pendingTargetRef.current ?? clampIndex(activeIndex)
    scrollToSlide(base + delta)
  }, [activeIndex, clampIndex, scrollToSlide])

  useEffect(() => {
    const track = trackRef.current
    if (!track || total <= 1) return

    const supportsScrollEnd = typeof window !== 'undefined' && 'onscrollend' in window

    const onScroll = () => {
      if (pendingTargetRef.current === null && rafRef.current === null) {
        rafRef.current = window.requestAnimationFrame(() => {
          rafRef.current = null
          const nearest = measureNearestIndex()
          setActiveIndex((prev) => (prev === nearest ? prev : nearest))
        })
      }
      if (!supportsScrollEnd) {
        if (settleTimerRef.current !== null) window.clearTimeout(settleTimerRef.current)
        settleTimerRef.current = window.setTimeout(() => {
          settleTimerRef.current = null
          handleSettle()
        }, 140)
      }
    }

    const onScrollEnd = () => {
      handleSettle()
    }

    track.addEventListener('scroll', onScroll, { passive: true })
    if (supportsScrollEnd) {
      track.addEventListener('scrollend', onScrollEnd)
    }

    return () => {
      track.removeEventListener('scroll', onScroll)
      if (supportsScrollEnd) {
        track.removeEventListener('scrollend', onScrollEnd)
      }
      if (rafRef.current !== null) {
        window.cancelAnimationFrame(rafRef.current)
        rafRef.current = null
      }
      if (settleTimerRef.current !== null) {
        window.clearTimeout(settleTimerRef.current)
        settleTimerRef.current = null
      }
    }
  }, [handleSettle, measureNearestIndex, total])

  if (total === 0) return null

  const current = clampIndex(activeIndex)

  return (
    <section
      className="md-carousel"
      aria-roledescription="carousel"
      aria-label={`轮播视图（共 ${total} 项）`}
    >
      {total > 1 && (
        <div className="md-carousel-header">
          <span className="md-carousel-counter">
            {current + 1} / {total}
          </span>
          <div className="md-carousel-controls">
            <button
              ref={prevBtnRef}
              type="button"
              className="md-carousel-nav-btn"
              aria-label="上一张"
              disabled={current <= 0}
              onClick={() => stepSlide(-1)}
            >
              <IconChevronLeft size={16} aria-hidden="true" />
            </button>
            <button
              ref={nextBtnRef}
              type="button"
              className="md-carousel-nav-btn"
              aria-label="下一张"
              disabled={current >= total - 1}
              onClick={() => stepSlide(1)}
            >
              <IconChevronRight size={16} aria-hidden="true" />
            </button>
          </div>
        </div>
      )}

      <div
        ref={trackRef}
        className="md-carousel-track"
        tabIndex={0}
        role="group"
        aria-label="幻灯片列表"
      >
        {slides.map((slide, idx) => (
          <div
            key={idx}
            className="md-carousel-slide"
            role="group"
            aria-roledescription="slide"
            aria-label={`第 ${idx + 1} 张，共 ${total} 张`}
          >
            <div className="md-carousel-slide-body">
              {renderSlide(slide, idx, total)}
            </div>
            {captions[idx] && (
              <p className="md-carousel-caption">{captions[idx]}</p>
            )}
          </div>
        ))}
      </div>

      <p className="md-carousel-sr-only" role="status" aria-live="polite">
        {announcement}
      </p>

      {total > 1 && (
        <nav className="md-carousel-markers" aria-label="选择幻灯片">
          {slides.map((_, idx) => (
            <button
              key={idx}
              type="button"
              className="md-carousel-marker"
              aria-label={`跳转到第 ${idx + 1} 张`}
              aria-current={idx === current ? 'true' : undefined}
              onClick={() => scrollToSlide(idx)}
            >
              <span className="md-carousel-marker-dot" aria-hidden="true" />
            </button>
          ))}
        </nav>
      )}
    </section>
  )
}
