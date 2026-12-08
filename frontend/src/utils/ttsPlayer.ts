import { api, type TTSEngineMode } from '../api/client'

const CODE_BLOCK_RE = /```[\s\S]*?```/g
const MARKDOWN_LINK_RE = /\[([^\]]+)\]\([^)]+\)/g
const SYMBOL_NOISE_RE = /[`*_#~>|]+/g
const WHITESPACE_RE = /\s+/g

export function cleanTextForTTS(raw: string): string {
  return String(raw || '')
    .replace(CODE_BLOCK_RE, ' ')
    .replace(MARKDOWN_LINK_RE, '$1')
    .replace(SYMBOL_NOISE_RE, ' ')
    .replace(WHITESPACE_RE, ' ')
    .trim()
}

/**
 * Splits spoken text into crisp sentences/clauses so the first chunk can start playing
 * with minimal TTFB while subsequent chunks are prefetched in parallel.
 */
export function splitTTSSentences(raw: string): string[] {
  const clean = cleanTextForTTS(raw)
  if (!clean) return []

  // Split on Chinese/English terminal punctuation while preserving punctuation on each segment.
  const rawParts = clean
    .split(/(?<=[。！？!?；;…\n])/)
    .map((s) => s.trim())
    .filter(Boolean)

  // Break oversized individual sentences on commas/clauses so no single chunk stalls TTFB.
  const atomic: string[] = []
  const maxClauseLen = 96
  for (const part of rawParts) {
    if (part.length <= maxClauseLen) {
      atomic.push(part)
      continue
    }
    const subParts = part
      .split(/(?<=[，,、：:])/)
      .map((s) => s.trim())
      .filter(Boolean)
    let buf = ''
    for (const sub of subParts) {
      if (buf && buf.length + sub.length > maxClauseLen) {
        atomic.push(buf)
        buf = sub
      } else {
        buf += sub
      }
      while (buf.length > maxClauseLen) {
        atomic.push(buf.slice(0, maxClauseLen))
        buf = buf.slice(maxClauseLen)
      }
    }
    if (buf) atomic.push(buf)
  }

  // Merge tiny fragments together while keeping chunk 0 short (~<=48 chars) for instant first audio.
  const chunks: string[] = []
  for (const seg of atomic) {
    if (chunks.length === 0) {
      chunks.push(seg)
      continue
    }
    const isFirstChunk = chunks.length === 1
    const limit = isFirstChunk ? 48 : 110
    const prev = chunks[chunks.length - 1]
    if (prev.length + seg.length <= limit) {
      chunks[chunks.length - 1] = `${prev}${seg}`
    } else {
      chunks.push(seg)
    }
  }
  return chunks.filter(Boolean)
}

export interface TTSSpeakOptions {
  voice?: string
  rate?: number
  engine?: TTSEngineMode
  model?: string
  language?: string
  fallbackToBrowser?: boolean
  onStart?: (info: { engine: string; elapsedMs: number; totalChunks: number }) => void
  onEnd?: () => void
  onError?: (err: Error) => void
}

export class ChunkedTTSPlayer {
  private runId = 0
  private activeAudio: HTMLAudioElement | null = null
  private activeUrl = ''
  private controllers: AbortController[] = []

  stop(): void {
    this.runId += 1
    for (const ctrl of this.controllers) {
      try {
        ctrl.abort()
      } catch {
        // ignore
      }
    }
    this.controllers = []
    if (this.activeAudio) {
      try {
        this.activeAudio.onended = null
        this.activeAudio.onerror = null
        this.activeAudio.pause()
      } catch {
        // ignore
      }
      this.activeAudio = null
    }
    if (this.activeUrl) {
      try {
        URL.revokeObjectURL(this.activeUrl)
      } catch {
        // ignore
      }
      this.activeUrl = ''
    }
    if (typeof window !== 'undefined' && 'speechSynthesis' in window) {
      try {
        window.speechSynthesis.cancel()
      } catch {
        // ignore
      }
    }
  }

  private playBlob(blob: Blob, token: number): Promise<void> {
    return new Promise((resolve, reject) => {
      if (token !== this.runId) {
        resolve()
        return
      }
      const url = URL.createObjectURL(blob)
      this.activeUrl = url
      const audio = new Audio(url)
      this.activeAudio = audio
      const cleanup = () => {
        if (this.activeAudio === audio) this.activeAudio = null
        if (this.activeUrl === url) {
          URL.revokeObjectURL(url)
          this.activeUrl = ''
        }
      }
      audio.onended = () => {
        cleanup()
        resolve()
      }
      audio.onerror = () => {
        cleanup()
        reject(new Error('音频播放失败'))
      }
      audio.play().catch((err) => {
        cleanup()
        reject(err instanceof Error ? err : new Error(String(err)))
      })
    })
  }

  private speakViaBrowser(text: string, rate: number, token: number, opts: TTSSpeakOptions): boolean {
    if (typeof window === 'undefined' || !('speechSynthesis' in window)) {
      return false
    }
    try {
      const utter = new SpeechSynthesisUtterance(text)
      utter.lang = 'zh-CN'
      utter.rate = rate
      utter.onend = () => {
        if (token === this.runId) opts.onEnd?.()
      }
      utter.onerror = () => {
        if (token === this.runId) opts.onEnd?.()
      }
      opts.onStart?.({ engine: 'browser', elapsedMs: 0, totalChunks: 1 })
      window.speechSynthesis.speak(utter)
      return true
    } catch {
      return false
    }
  }

  async speak(text: string, opts: TTSSpeakOptions = {}): Promise<void> {
    this.stop()
    const chunks = splitTTSSentences(text)
    if (chunks.length === 0) {
      opts.onEnd?.()
      return
    }
    const token = this.runId
    const rate = typeof opts.rate === 'number' && Number.isFinite(opts.rate) && opts.rate > 0 ? opts.rate : 1.05

    const fetchChunk = (idx: number) => {
      const ctrl = new AbortController()
      this.controllers.push(ctrl)
      return api.synthesizeTTS(
        {
          text: chunks[idx],
          voice: opts.voice,
          rate,
          engine: opts.engine,
          model: opts.model,
          language: opts.language,
        },
        ctrl.signal,
      )
    }

    let nextPromise: ReturnType<typeof fetchChunk> | null = fetchChunk(0)
    let started = false

    try {
      for (let i = 0; i < chunks.length; i += 1) {
        if (token !== this.runId) return
        const currentPromise = nextPromise || fetchChunk(i)
        // Prefetch the next sentence while current sentence is fetching/playing.
        nextPromise = i + 1 < chunks.length ? fetchChunk(i + 1) : null
        // Prevent unhandled rejection if run is cancelled while prefetched chunk fails.
        nextPromise?.catch(() => {})

        const result = await currentPromise
        if (token !== this.runId) return
        if (!started) {
          started = true
          opts.onStart?.({
            engine: result.engine || 'backend',
            elapsedMs: result.elapsedMs,
            totalChunks: chunks.length,
          })
        }
        await this.playBlob(result.blob, token)
      }
      if (token === this.runId) {
        opts.onEnd?.()
      }
    } catch (err) {
      if (token !== this.runId) return
      const error = err instanceof Error ? err : new Error(String(err))
      if (!started && opts.fallbackToBrowser !== false) {
        const ok = this.speakViaBrowser(cleanTextForTTS(text), rate, token, opts)
        if (ok) return
      }
      opts.onError?.(error)
      opts.onEnd?.()
    }
  }
}

export const sharedTTSPlayer = new ChunkedTTSPlayer()
