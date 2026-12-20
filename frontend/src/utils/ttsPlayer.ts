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

  // Break oversized individual sentences on commas/clauses so every chunk stays ~1 sentence (<=52 chars)
  // for fast, even synthesis latency and zero dead silence gaps between sentences.
  const atomic: string[] = []
  const maxClauseLen = 52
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

  // Keep sentence-by-sentence cadence: only merge tiny fragments (e.g. "好的。" + short follow-up <= 32 chars),
  // never fusing full sentences into oversized 80-110 char blocks that stall TTS and cause gaps.
  const chunks: string[] = []
  for (const seg of atomic) {
    if (chunks.length === 0) {
      chunks.push(seg)
      continue
    }
    const prev = chunks[chunks.length - 1]
    const isTinyFragment = prev.length <= 10 || seg.length <= 10
    if (isTinyFragment && prev.length + seg.length <= 32) {
      chunks[chunks.length - 1] = `${prev}${seg}`
    } else {
      chunks.push(seg)
    }
  }
  return chunks.filter(Boolean)
}

export type TTSPriority = 'progress' | 'final'

export interface TTSSpeakOptions {
  voice?: string
  rate?: number
  engine?: TTSEngineMode
  model?: string
  language?: string
  fallbackToBrowser?: boolean
  audioContext?: AudioContext | null
  priority?: TTSPriority
  maxProgressGraceMs?: number
  onStart?: (info: { engine: string; elapsedMs: number; totalChunks: number }) => void
  onEnd?: () => void
  onError?: (err: Error) => void
}

// Minimal 44-byte silent mono PCM WAV used to gesture-unlock a reusable HTMLAudioElement on iOS Safari.
const SILENT_WAV_DATA_URI =
  'data:audio/wav;base64,UklGRigAAABXQVZFZm10IBIAAAABAAEARKwAAIhYAQACABAAAABkYXRhAgAAAAEA'

function requestPlaybackAudioSession(): void {
  if (typeof navigator === 'undefined') return
  try {
    const session = (navigator as unknown as { audioSession?: { type?: string } }).audioSession
    // Use 'play-and-record' (NOT 'playback'): on iOS Safari / WKWebView, 'play-and-record'
    // still bypasses the hardware Silent/Mute switch for TTS playback while remaining
    // compatible with `getUserMedia` microphone capture. Setting 'playback' poisons the
    // entire page with "AudioSession category is not compatible with audio capture."
    if (session && session.type !== 'play-and-record') {
      session.type = 'play-and-record'
    }
  } catch {
    // Ignore on browsers without Navigator.audioSession
  }
}

export class ChunkedTTSPlayer {
  private runId = 0
  private primedAudio: HTMLAudioElement | null = null
  private activeAudio: HTMLAudioElement | null = null
  private activeSource: AudioBufferSourceNode | null = null
  private audioCtx: AudioContext | null = null
  private activeUrl = ''
  private controllers: AbortController[] = []
  private activePriority: TTSPriority | null = null
  private activeStarted = false
  private activeDonePromise: Promise<void> | null = null
  private activeDoneResolve: (() => void) | null = null
  private activePlaybackResolve: (() => void) | null = null
  private suppressActiveEndCallback = false
  private handoffToken = 0
  private pendingFinalHandoff = false
  private pendingFinalControllers: AbortController[] = []
  private handoffTimer: ReturnType<typeof setTimeout> | null = null
  private handoffWakeResolve: (() => void) | null = null

  /**
   * Unlocks audio playback on iOS Safari / Mobile PWA during a user gesture (pointerdown/tap):
   * 1. Switches Navigator.audioSession to 'play-and-record' so audio ignores the iPhone Silent/Mute switch
   *    without breaking microphone `getUserMedia` capture.
   * 2. Primes a reusable HTMLAudioElement inside the gesture (Media Playback channel — always audible
   *    even when iPhone Silent Mode is on, and stays unlocked for delayed async replies).
   * 3. Unlocks Web AudioContext (reusing a caller-supplied shared AudioContext when provided) as fallback.
   */
  unlock(sharedAudioCtx?: AudioContext | null): void {
    if (typeof window === 'undefined') return
    requestPlaybackAudioSession()

    // 1. Prime a persistent HTMLAudioElement inside the user gesture.
    if (typeof Audio !== 'undefined') {
      try {
        if (!this.primedAudio) {
          const el = new Audio()
          el.setAttribute('playsinline', '')
          ;(el as HTMLAudioElement & { playsInline?: boolean }).playsInline = true
          this.primedAudio = el
        }
        // Only play the silent primer when no real TTS clip is actively loaded on this element.
        if (!this.activeUrl) {
          const el = this.primedAudio
          el.src = SILENT_WAV_DATA_URI
          const p = el.play()
          if (p && typeof p.then === 'function') {
            p.then(() => {
              if (!this.activeUrl && el.src === SILENT_WAV_DATA_URI) {
                try {
                  el.pause()
                } catch {
                  // ignore
                }
              }
            }).catch(() => {})
          }
        }
      } catch {
        // ignore in mock/jsdom environments
      }
    }

    // 2. Also unlock AudioContext as secondary fallback (reusing shared context if provided).
    const Ctor =
      window.AudioContext ||
      (window as unknown as { webkitAudioContext?: typeof AudioContext }).webkitAudioContext
    if (!Ctor && !sharedAudioCtx) return
    try {
      if (sharedAudioCtx && sharedAudioCtx.state !== 'closed') {
        this.audioCtx = sharedAudioCtx
      } else if ((!this.audioCtx || this.audioCtx.state === 'closed') && Ctor) {
        this.audioCtx = new Ctor()
      }
      if (!this.audioCtx) return
      if (this.audioCtx.state === 'suspended') {
        void this.audioCtx.resume().catch(() => {})
      }
      if (
        typeof this.audioCtx.createBuffer === 'function' &&
        typeof this.audioCtx.createBufferSource === 'function'
      ) {
        const silent = this.audioCtx.createBuffer(1, 1, 22050)
        const src = this.audioCtx.createBufferSource()
        src.buffer = silent
        src.connect(this.audioCtx.destination)
        src.start(0)
      }
    } catch {
      // ignore unlock errors in restricted/mock environments
    }
  }

  private cancelPendingHandoff(): void {
    this.handoffToken += 1
    this.pendingFinalHandoff = false
    if (this.handoffTimer !== null) {
      clearTimeout(this.handoffTimer)
      this.handoffTimer = null
    }
    for (const ctrl of this.pendingFinalControllers) {
      try {
        ctrl.abort()
      } catch {
        // ignore
      }
    }
    this.pendingFinalControllers = []
    const wake = this.handoffWakeResolve
    this.handoffWakeResolve = null
    wake?.()
  }

  private stopPlaybackOnly(): void {
    this.runId += 1
    this.activePriority = null
    this.activeStarted = false
    this.suppressActiveEndCallback = false
    const resolveDone = this.activeDoneResolve
    this.activeDoneResolve = null
    this.activeDonePromise = null
    for (const ctrl of this.controllers) {
      try {
        ctrl.abort()
      } catch {
        // ignore
      }
    }
    this.controllers = []
    if (this.activeSource) {
      try {
        this.activeSource.onended = null
        this.activeSource.stop()
        this.activeSource.disconnect()
      } catch {
        // ignore
      }
      this.activeSource = null
    }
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
    const wakePlayback = this.activePlaybackResolve
    this.activePlaybackResolve = null
    wakePlayback?.()
    resolveDone?.()
  }

  stop(): void {
    this.cancelPendingHandoff()
    this.stopPlaybackOnly()
  }

  private beginActiveRun(priority: TTSPriority): number {
    this.activePriority = priority
    this.activeStarted = false
    this.suppressActiveEndCallback = false
    this.activeDonePromise = new Promise<void>((resolve) => {
      this.activeDoneResolve = resolve
    })
    return this.runId
  }

  private completeActiveRun(token: number, onEnd?: () => void): void {
    if (token !== this.runId) return
    const shouldNotifyEnd = !this.suppressActiveEndCallback
    const resolveDone = this.activeDoneResolve
    this.activePriority = null
    this.activeStarted = false
    this.suppressActiveEndCallback = false
    this.activeDoneResolve = null
    this.activeDonePromise = null
    resolveDone?.()
    if (shouldNotifyEnd) {
      onEnd?.()
    }
  }

  private async playViaAudioContext(
    ctx: AudioContext,
    blob: Blob,
    token: number,
    onPlaying?: () => void,
  ): Promise<void> {
    if (
      ctx.state === 'closed' ||
      typeof ctx.decodeAudioData !== 'function' ||
      typeof ctx.createBufferSource !== 'function' ||
      typeof blob.arrayBuffer !== 'function'
    ) {
      throw new Error('Web Audio unavailable')
    }
    requestPlaybackAudioSession()
    if (ctx.state === 'suspended' || (ctx.state as string) === 'interrupted') {
      await ctx.resume()
    }
    const raw = await blob.arrayBuffer()
    if (token !== this.runId) return
    const decoded = await ctx.decodeAudioData(raw.slice(0))
    if (token !== this.runId) return

    await new Promise<void>((resolve) => {
      if (token !== this.runId) {
        resolve()
        return
      }
      const src = ctx.createBufferSource()
      src.buffer = decoded
      src.connect(ctx.destination)
      this.activeSource = src
      const settle = () => {
        if (this.activePlaybackResolve === settle) this.activePlaybackResolve = null
        if (this.activeSource === src) this.activeSource = null
        try {
          src.disconnect()
        } catch {
          // ignore
        }
        resolve()
      }
      this.activePlaybackResolve = settle
      src.onended = settle
      onPlaying?.()
      src.start(0)
    })
  }

  private playViaAudioElement(
    blob: Blob,
    token: number,
    onPlaying?: () => void,
  ): Promise<void> {
    return new Promise((resolve, reject) => {
      if (token !== this.runId) {
        resolve()
        return
      }
      if (typeof Audio === 'undefined') {
        reject(new Error('HTMLAudioElement unavailable'))
        return
      }
      requestPlaybackAudioSession()
      const url = URL.createObjectURL(blob)
      this.activeUrl = url
      const audio = this.primedAudio || new Audio()
      audio.setAttribute('playsinline', '')
      ;(audio as HTMLAudioElement & { playsInline?: boolean }).playsInline = true
      audio.onended = null
      audio.onerror = null
      audio.src = url
      this.activeAudio = audio
      const cleanup = () => {
        audio.onended = null
        audio.onerror = null
        if (this.activeAudio === audio) this.activeAudio = null
        if (this.activeUrl === url) {
          URL.revokeObjectURL(url)
          this.activeUrl = ''
        }
      }
      const settle = () => {
        if (this.activePlaybackResolve === settle) this.activePlaybackResolve = null
        cleanup()
        resolve()
      }
      this.activePlaybackResolve = settle
      audio.onended = settle
      audio.onerror = () => {
        if (this.activePlaybackResolve === settle) this.activePlaybackResolve = null
        cleanup()
        reject(new Error('音频播放失败'))
      }
      audio
        .play()
        .then(() => {
          if (token === this.runId) {
            onPlaying?.()
          }
        })
        .catch((err) => {
          if (this.activePlaybackResolve === settle) this.activePlaybackResolve = null
          cleanup()
          reject(err instanceof Error ? err : new Error(String(err)))
        })
    })
  }

  private async playBlob(
    blob: Blob,
    token: number,
    externalCtx?: AudioContext | null,
    onPlaying?: () => void,
  ): Promise<void> {
    // Prefer HTMLAudioElement first: on iOS Safari/PWA, <audio> uses the Media Playback channel
    // (plays aloud even when the iPhone hardware Silent Switch is ON), whereas Web Audio API
    // uses the Ambient channel and can be completely silenced by the mute switch.
    try {
      await this.playViaAudioElement(blob, token, onPlaying)
      return
    } catch (elemErr) {
      if (token !== this.runId) return
      const ctx =
        this.audioCtx && this.audioCtx.state !== 'closed'
          ? this.audioCtx
          : externalCtx && externalCtx.state !== 'closed'
            ? externalCtx
            : null
      if (ctx && typeof ctx.decodeAudioData === 'function') {
        await this.playViaAudioContext(ctx, blob, token, onPlaying)
        return
      }
      throw elemErr
    }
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
        this.completeActiveRun(token, opts.onEnd)
      }
      utter.onerror = () => {
        this.completeActiveRun(token, opts.onEnd)
      }
      this.activeStarted = true
      opts.onStart?.({ engine: 'browser', elapsedMs: 0, totalChunks: 1 })
      window.speechSynthesis.speak(utter)
      return true
    } catch {
      this.activeStarted = false
      return false
    }
  }

  async speak(text: string, opts: TTSSpeakOptions = {}): Promise<void> {
    const priority: TTSPriority = opts.priority === 'progress' ? 'progress' : 'final'
    const chunks = splitTTSSentences(text)

    if (priority === 'progress') {
      if (chunks.length === 0) return
      // Never interrupt or delay a real final reply or an in-flight final handoff.
      if (this.activePriority === 'final' || this.pendingFinalHandoff) return
      // Never chop another progress cue that is already playing audio.
      if (this.activePriority === 'progress' && this.activeStarted) return
      this.stopPlaybackOnly()
    } else if (chunks.length === 0) {
      this.stop()
      opts.onEnd?.()
      return
    }

    const rate = typeof opts.rate === 'number' && Number.isFinite(opts.rate) && opts.rate > 0 ? opts.rate : 1.05
    const synthesizeChunk = (chunkText: string, bucket: AbortController[]) => {
      const ctrl = new AbortController()
      bucket.push(ctrl)
      const promise = api.synthesizeTTS(
        {
          text: chunkText,
          voice: opts.voice,
          rate,
          engine: opts.engine,
          model: opts.model,
          language: opts.language,
        },
        ctrl.signal,
      )
      return { ctrl, promise }
    }

    let prefetchedChunk0: ReturnType<typeof api.synthesizeTTS> | null = null

    if (priority === 'final') {
      if (this.activePriority === 'progress' && this.activeStarted) {
        // Seamless Progress -> Final Handoff:
        // Let the short progress cue finish within maxProgressGraceMs while prefetching
        // chunk 0 of the final reply in parallel so there is zero chop and minimal gap.
        this.cancelPendingHandoff()
        const myHandoffToken = ++this.handoffToken
        this.pendingFinalHandoff = true
        this.suppressActiveEndCallback = true
        const progressDone = this.activeDonePromise
        const progressRunId = this.runId
        const graceMs =
          typeof opts.maxProgressGraceMs === 'number' &&
          Number.isFinite(opts.maxProgressGraceMs) &&
          opts.maxProgressGraceMs >= 0
            ? opts.maxProgressGraceMs
            : 2000

        const prefetched = synthesizeChunk(chunks[0], this.pendingFinalControllers)
        prefetched.promise.catch(() => {})

        let finishedNaturally = false
        if (progressDone && graceMs > 0) {
          finishedNaturally = await new Promise<boolean>((resolve) => {
            let settled = false
            const done = (natural: boolean) => {
              if (settled) return
              settled = true
              if (this.handoffTimer !== null) {
                clearTimeout(this.handoffTimer)
                this.handoffTimer = null
              }
              this.handoffWakeResolve = null
              resolve(natural)
            }
            this.handoffWakeResolve = () => done(false)
            this.handoffTimer = setTimeout(() => done(false), graceMs)
            void progressDone.then(() => {
              done(myHandoffToken === this.handoffToken && this.runId === progressRunId)
            })
          })
        }

        if (myHandoffToken !== this.handoffToken) return

        if (finishedNaturally) {
          await new Promise<void>((resolve) => {
            let settled = false
            const done = () => {
              if (settled) return
              settled = true
              if (this.handoffTimer !== null) {
                clearTimeout(this.handoffTimer)
                this.handoffTimer = null
              }
              this.handoffWakeResolve = null
              resolve()
            }
            this.handoffWakeResolve = done
            this.handoffTimer = setTimeout(done, 120)
          })
          if (myHandoffToken !== this.handoffToken) return
        }

        this.stopPlaybackOnly()
        this.pendingFinalControllers = this.pendingFinalControllers.filter((c) => c !== prefetched.ctrl)
        this.pendingFinalHandoff = false
        this.controllers.push(prefetched.ctrl)
        prefetchedChunk0 = prefetched.promise
      } else {
        // Idle, unstarted progress synthesis, or interrupting an older final reply: stop immediately.
        this.stop()
      }
    }

    const token = this.beginActiveRun(priority)
    const fetchChunk = (idx: number) => synthesizeChunk(chunks[idx], this.controllers).promise

    let nextPromise: ReturnType<typeof api.synthesizeTTS> | null = prefetchedChunk0 || fetchChunk(0)
    let started = false

    try {
      for (let i = 0; i < chunks.length; i += 1) {
        if (token !== this.runId) return
        if (priority === 'progress' && i > 0 && this.pendingFinalHandoff) break

        const currentPromise = nextPromise || fetchChunk(i)
        nextPromise = null

        // Wait for chunk i to finish BEFORE prefetching chunk i+1 so single-GPU TTS servers
        // aren't choked by 2 concurrent synthesis requests on the very first sentence!
        const result = await currentPromise
        if (token !== this.runId) return

        // Now that chunk i is ready to play (taking several seconds), prefetch chunk i+1 in the background.
        if (i + 1 < chunks.length && !(priority === 'progress' && this.pendingFinalHandoff)) {
          nextPromise = fetchChunk(i + 1)
          nextPromise.catch(() => {})
        }

        await this.playBlob(result.blob, token, opts.audioContext, () => {
          if (!started && token === this.runId) {
            started = true
            this.activeStarted = true
            opts.onStart?.({
              engine: result.engine || 'backend',
              elapsedMs: result.elapsedMs,
              totalChunks: chunks.length,
            })
          }
        })
      }
      this.completeActiveRun(token, opts.onEnd)
    } catch (err) {
      if (token !== this.runId) return
      const error = err instanceof Error ? err : new Error(String(err))
      if (!started && opts.fallbackToBrowser !== false) {
        const ok = this.speakViaBrowser(cleanTextForTTS(text), rate, token, opts)
        if (ok) return
      }
      opts.onError?.(error)
      this.completeActiveRun(token, opts.onEnd)
    }
  }
}

export const sharedTTSPlayer = new ChunkedTTSPlayer()
