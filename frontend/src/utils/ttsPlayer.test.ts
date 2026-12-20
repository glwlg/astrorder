import { afterEach, describe, expect, it, vi } from 'vitest'
import { api } from '../api/client'
import { ChunkedTTSPlayer, cleanTextForTTS, splitTTSSentences } from './ttsPlayer'

describe('ttsPlayer sentence chunking', () => {
  it('cleans markdown syntax and code blocks before speaking', () => {
    const cleaned = cleanTextForTTS('### **收到**，请看 [巡检报告](https://example.com)。```ts\nconsole.log(1)\n```')
    expect(cleaned).toBe('收到 ，请看 巡检报告。')
  })

  it('keeps the first chunk short for crisp TTFB and preserves full long text without 260-char truncation', () => {
    const text =
      '这是第一句很短的开场。接下来第二句详细说明整个系统的语音合成链路，包括云端神经语音与本地离线引擎的无缝切换机制。第三句补充说明在断网状态下也能自动降级到本地模型，保证识海随时可用。第四句继续验证超过三百字以后不会再被硬截断，而是按句子逐段平滑播报完毕。' +
      '第五句再加一段补充说明，确保总长度明显超过原来的二百六十字上限，完整保留全部内容。'
    const chunks = splitTTSSentences(text)
    expect(chunks.length).toBeGreaterThanOrEqual(3)
    expect(chunks[0].length).toBeLessThanOrEqual(52)
    expect(chunks.join('')).toBe(cleanTextForTTS(text))
  })

  it('splits very long single sentences without terminal punctuation cleanly', () => {
    const longRun = '甲乙丙丁戊己庚辛壬癸，'.repeat(25)
    const chunks = splitTTSSentences(longRun)
    expect(chunks.length).toBeGreaterThanOrEqual(5)
    for (const chunk of chunks) {
      expect(chunk.length).toBeLessThanOrEqual(56)
    }
  })

  it('keeps multi-sentence replies sentence-by-sentence instead of merging into slow 80+ char blocks', () => {
    const recipe =
      '我先挑最省事又最鲜的虾仁蒸嫩豆腐讲一下。嫩豆腐切厚片铺盘子里，摆上剥好的虾仁，淋一勺料酒去腥，水开上锅大火蒸八分钟。倒掉盘里多余的水，撒一把葱花，淋两勺蒸鱼豉油，再浇一点点热油就能吃，全程十分钟。这两个你更想试哪一个？'
    const chunks = splitTTSSentences(recipe)
    expect(chunks.length).toBe(4)
    for (const chunk of chunks) {
      expect(chunk.length).toBeLessThanOrEqual(52)
    }
    expect(chunks.join('')).toBe(recipe)
  })
})

describe('ChunkedTTSPlayer iOS playback routing', () => {
  afterEach(() => {
    vi.restoreAllMocks()
    vi.unstubAllGlobals()
  })

  it('prefers gesture-primed HTMLAudioElement over AudioContext so iPhone silent switch does not mute TTS', async () => {
    const audioSession = { type: 'auto' }
    Object.defineProperty(navigator, 'audioSession', {
      configurable: true,
      value: audioSession,
    })

    const playedSrcs: string[] = []
    class FakeAudio {
      src = ''
      playsInline = false
      onended: (() => void) | null = null
      onerror: (() => void) | null = null
      setAttribute() {}
      pause() {}
      play() {
        playedSrcs.push(this.src)
        if (this.src.startsWith('blob:')) {
          setTimeout(() => this.onended?.(), 0)
        }
        return Promise.resolve()
      }
    }
    vi.stubGlobal('Audio', FakeAudio)
    vi.spyOn(URL, 'createObjectURL').mockReturnValue('blob:fake-tts-wav')
    vi.spyOn(URL, 'revokeObjectURL').mockImplementation(() => {})

    const decodeSpy = vi.fn()
    vi.stubGlobal(
      'AudioContext',
      class FakeAudioContext {
        state = 'running'
        destination = {}
        resume = vi.fn().mockResolvedValue(undefined)
        createBuffer = vi.fn().mockReturnValue({})
        createBufferSource = vi.fn().mockReturnValue({
          buffer: null,
          connect: vi.fn(),
          start: vi.fn(),
          stop: vi.fn(),
          disconnect: vi.fn(),
          onended: null,
        })
        decodeAudioData = decodeSpy
      },
    )

    vi.spyOn(api, 'synthesizeTTS').mockResolvedValue({
      blob: new Blob([new Uint8Array([1, 2, 3, 4])], { type: 'audio/wav' }),
      contentType: 'audio/wav',
      engine: 'local',
      elapsedMs: 680,
    })

    const player = new ChunkedTTSPlayer()
    player.unlock()
    expect(audioSession.type).toBe('play-and-record')

    const onStart = vi.fn()
    const onEnd = vi.fn()
    await player.speak('你好测试。', { onStart, onEnd, fallbackToBrowser: false })

    expect(playedSrcs.some((s) => s.startsWith('data:audio/wav;base64,'))).toBe(true)
    expect(playedSrcs).toContain('blob:fake-tts-wav')
    expect(decodeSpy).not.toHaveBeenCalled()
    expect(onStart).toHaveBeenCalledWith(expect.objectContaining({ engine: 'local', elapsedMs: 680 }))
    expect(onEnd).toHaveBeenCalledTimes(1)
  })
})

describe('ChunkedTTSPlayer priority & seamless progress-to-final handoff', () => {
  interface ControlledAudioInstance {
    src: string
    paused: boolean
    finish: () => void
  }

  function installControlledAudio() {
    const instances: ControlledAudioInstance[] = []
    let urlSeq = 0

    class ControlledAudio {
      src = ''
      playsInline = false
      paused = false
      onended: (() => void) | null = null
      onerror: (() => void) | null = null
      setAttribute() {}
      pause() {
        this.paused = true
      }
      play() {
        this.paused = false
        const inst: ControlledAudioInstance = {
          src: this.src,
          paused: false,
          finish: () => {
            this.onended?.()
          },
        }
        const origPause = this.pause.bind(this)
        this.pause = () => {
          origPause()
          inst.paused = true
        }
        instances.push(inst)
        return Promise.resolve()
      }
    }

    vi.stubGlobal('Audio', ControlledAudio)
    vi.spyOn(URL, 'createObjectURL').mockImplementation(() => `blob:tts-${++urlSeq}`)
    vi.spyOn(URL, 'revokeObjectURL').mockImplementation(() => {})
    return instances
  }

  function makeSynthResult(label: string) {
    return {
      blob: new Blob([label], { type: 'audio/wav' }),
      contentType: 'audio/wav',
      engine: 'local',
      elapsedMs: 120,
    }
  }

  afterEach(() => {
    vi.useRealTimers()
    vi.restoreAllMocks()
    vi.unstubAllGlobals()
  })

  it('ignores progress cues while a final utterance is active', async () => {
    const audios = installControlledAudio()
    const synthSpy = vi.spyOn(api, 'synthesizeTTS').mockImplementation(async (payload) => makeSynthResult(payload.text))

    const player = new ChunkedTTSPlayer()
    const finalOnStart = vi.fn()
    const finalOnEnd = vi.fn()
    const progressOnStart = vi.fn()
    const progressOnEnd = vi.fn()

    const finalPromise = player.speak('这是正式回复。', {
      priority: 'final',
      fallbackToBrowser: false,
      onStart: finalOnStart,
      onEnd: finalOnEnd,
    })

    await vi.waitFor(() => expect(audios.length).toBe(1))
    expect(finalOnStart).toHaveBeenCalledTimes(1)

    await player.speak('正在继续查询进展。', {
      priority: 'progress',
      fallbackToBrowser: false,
      onStart: progressOnStart,
      onEnd: progressOnEnd,
    })

    expect(synthSpy).toHaveBeenCalledTimes(1)
    expect(progressOnStart).not.toHaveBeenCalled()
    expect(progressOnEnd).not.toHaveBeenCalled()
    expect(audios[0].paused).toBe(false)

    audios[0].finish()
    await finalPromise
    expect(finalOnEnd).toHaveBeenCalledTimes(1)
  })

  it('ignores a second progress cue while a progress cue is already playing', async () => {
    const audios = installControlledAudio()
    const synthSpy = vi.spyOn(api, 'synthesizeTTS').mockImplementation(async (payload) => makeSynthResult(payload.text))

    const player = new ChunkedTTSPlayer()
    const p1Start = vi.fn()
    const p1End = vi.fn()
    const p2Start = vi.fn()
    const p2End = vi.fn()

    const p1Promise = player.speak('正在检查仓库状态。', {
      priority: 'progress',
      fallbackToBrowser: false,
      onStart: p1Start,
      onEnd: p1End,
    })

    await vi.waitFor(() => expect(p1Start).toHaveBeenCalledTimes(1))

    await player.speak('正在汇总结果。', {
      priority: 'progress',
      fallbackToBrowser: false,
      onStart: p2Start,
      onEnd: p2End,
    })

    expect(synthSpy).toHaveBeenCalledTimes(1)
    expect(p2Start).not.toHaveBeenCalled()
    expect(p2End).not.toHaveBeenCalled()
    expect(audios[0].paused).toBe(false)

    audios[0].finish()
    await p1Promise
    expect(p1End).toHaveBeenCalledTimes(1)
  })

  it('immediately aborts unstarted progress synthesis when a final reply arrives', async () => {
    const audios = installControlledAudio()
    const signals: Array<{ text: string; signal?: AbortSignal }> = []

    vi.spyOn(api, 'synthesizeTTS').mockImplementation((payload, signal) => {
      signals.push({ text: payload.text, signal })
      if (payload.text.includes('正在查询')) {
        return new Promise((_resolve, reject) => {
          signal?.addEventListener('abort', () => reject(new DOMException('Aborted', 'AbortError')))
        })
      }
      return Promise.resolve(makeSynthResult(payload.text))
    })

    const player = new ChunkedTTSPlayer()
    const progStart = vi.fn()
    const progEnd = vi.fn()
    const finalStart = vi.fn()
    const finalEnd = vi.fn()

    const progPromise = player.speak('正在查询你的日程。', {
      priority: 'progress',
      fallbackToBrowser: false,
      onStart: progStart,
      onEnd: progEnd,
    })

    expect(signals).toHaveLength(1)
    expect(signals[0].signal?.aborted).toBe(false)

    const finalPromise = player.speak('今天下午三点有评审会。', {
      priority: 'final',
      fallbackToBrowser: false,
      onStart: finalStart,
      onEnd: finalEnd,
    })

    expect(signals[0].signal?.aborted).toBe(true)
    await progPromise
    expect(progStart).not.toHaveBeenCalled()
    expect(progEnd).not.toHaveBeenCalled()

    await vi.waitFor(() => expect(audios.length).toBe(1))
    expect(finalStart).toHaveBeenCalledTimes(1)
    audios[0].finish()
    await finalPromise
    expect(finalEnd).toHaveBeenCalledTimes(1)
  })

  it('prefetches final chunk 0 in parallel and hands off after playing progress finishes naturally without premature onEnd', async () => {
    vi.useFakeTimers()
    const audios = installControlledAudio()
    const synthesizedTexts: string[] = []
    vi.spyOn(api, 'synthesizeTTS').mockImplementation(async (payload) => {
      synthesizedTexts.push(payload.text)
      return makeSynthResult(payload.text)
    })

    const player = new ChunkedTTSPlayer()
    const progStart = vi.fn()
    const progEnd = vi.fn()
    const finalStart = vi.fn()
    const finalEnd = vi.fn()

    const progPromise = player.speak('正在检索会议纪要。', {
      priority: 'progress',
      fallbackToBrowser: false,
      onStart: progStart,
      onEnd: progEnd,
    })

    await Promise.resolve()
    await Promise.resolve()
    await Promise.resolve()
    expect(audios).toHaveLength(1)
    expect(progStart).toHaveBeenCalledTimes(1)

    const finalPromise = player.speak('已经整理好了今天的会议纪要。一共有三项待办需要你确认。', {
      priority: 'final',
      maxProgressGraceMs: 2000,
      fallbackToBrowser: false,
      onStart: finalStart,
      onEnd: finalEnd,
    })

    // Final chunk 0 is prefetched immediately while progress keeps playing unchopped.
    expect(audios[0].paused).toBe(false)
    expect(synthesizedTexts).toEqual(['正在检索会议纪要。', '已经整理好了今天的会议纪要。'])
    expect(finalStart).not.toHaveBeenCalled()

    // Late progress cue arriving during handoff must be ignored.
    await player.speak('晚到的进度。', { priority: 'progress', fallbackToBrowser: false })
    expect(synthesizedTexts).toHaveLength(2)

    // Progress finishes naturally -> progress onEnd MUST be suppressed during handoff.
    audios[0].finish()
    await progPromise
    expect(progEnd).not.toHaveBeenCalled()

    // 120ms natural breath pause before final chunk 0 begins playing.
    await vi.advanceTimersByTimeAsync(80)
    expect(finalStart).not.toHaveBeenCalled()
    await vi.advanceTimersByTimeAsync(50)

    expect(audios).toHaveLength(2)
    expect(finalStart).toHaveBeenCalledTimes(1)
    expect(synthesizedTexts).toContain('一共有三项待办需要你确认。')

    audios[1].finish()
    await Promise.resolve()
    await Promise.resolve()
    await Promise.resolve()
    expect(audios).toHaveLength(3)

    audios[2].finish()
    await finalPromise
    expect(progEnd).not.toHaveBeenCalled()
    expect(finalEnd).toHaveBeenCalledTimes(1)
  })

  it('interrupts stalled progress after maxProgressGraceMs and immediately plays prefetched final chunk', async () => {
    vi.useFakeTimers()
    const audios = installControlledAudio()
    const synthesizedTexts: string[] = []
    vi.spyOn(api, 'synthesizeTTS').mockImplementation(async (payload) => {
      synthesizedTexts.push(payload.text)
      return makeSynthResult(payload.text)
    })

    const player = new ChunkedTTSPlayer()
    const progEnd = vi.fn()
    const finalStart = vi.fn()
    const finalEnd = vi.fn()

    const progPromise = player.speak('正在拉取远端日志，请稍候。', {
      priority: 'progress',
      fallbackToBrowser: false,
      onEnd: progEnd,
    })

    await Promise.resolve()
    await Promise.resolve()
    await Promise.resolve()
    expect(audios).toHaveLength(1)

    const finalPromise = player.speak('日志已经查完了，没有异常。', {
      priority: 'final',
      maxProgressGraceMs: 400,
      fallbackToBrowser: false,
      onStart: finalStart,
      onEnd: finalEnd,
    })

    expect(synthesizedTexts).toEqual(['正在拉取远端日志，请稍候。', '日志已经查完了，没有异常。'])

    await vi.advanceTimersByTimeAsync(350)
    expect(audios[0].paused).toBe(false)
    expect(finalStart).not.toHaveBeenCalled()

    await vi.advanceTimersByTimeAsync(60)
    await progPromise
    expect(audios[0].paused).toBe(true)
    expect(progEnd).not.toHaveBeenCalled()
    expect(audios).toHaveLength(2)
    expect(finalStart).toHaveBeenCalledTimes(1)

    audios[1].finish()
    await finalPromise
    expect(finalEnd).toHaveBeenCalledTimes(1)
  })

  it('stop() cleanly cancels active progress, pending final handoff prefetch, and grace timers', async () => {
    vi.useFakeTimers()
    const audios = installControlledAudio()
    let finalPrefetchSignal: AbortSignal | undefined

    vi.spyOn(api, 'synthesizeTTS').mockImplementation((payload, signal) => {
      if (payload.text.includes('正式回答')) {
        finalPrefetchSignal = signal
        return new Promise((_resolve, reject) => {
          signal?.addEventListener('abort', () => reject(new DOMException('Aborted', 'AbortError')))
        })
      }
      return Promise.resolve(makeSynthResult(payload.text))
    })

    const player = new ChunkedTTSPlayer()
    const progEnd = vi.fn()
    const finalStart = vi.fn()
    const finalEnd = vi.fn()

    const progPromise = player.speak('正在读取状态。', {
      priority: 'progress',
      fallbackToBrowser: false,
      onEnd: progEnd,
    })

    await Promise.resolve()
    await Promise.resolve()
    await Promise.resolve()
    expect(audios).toHaveLength(1)

    const finalPromise = player.speak('正式回答来了。', {
      priority: 'final',
      maxProgressGraceMs: 2000,
      fallbackToBrowser: false,
      onStart: finalStart,
      onEnd: finalEnd,
    })

    expect(finalPrefetchSignal).toBeDefined()
    expect(finalPrefetchSignal?.aborted).toBe(false)

    player.stop()
    await Promise.all([progPromise, finalPromise])

    expect(audios[0].paused).toBe(true)
    expect(finalPrefetchSignal?.aborted).toBe(true)

    await vi.advanceTimersByTimeAsync(5000)
    expect(progEnd).not.toHaveBeenCalled()
    expect(finalStart).not.toHaveBeenCalled()
    expect(finalEnd).not.toHaveBeenCalled()
  })
})
