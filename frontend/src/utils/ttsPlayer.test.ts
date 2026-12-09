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
    expect(audioSession.type).toBe('playback')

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
