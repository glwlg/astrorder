import { describe, expect, it } from 'vitest'
import { cleanTextForTTS, splitTTSSentences } from './ttsPlayer'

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
    expect(chunks.length).toBeGreaterThanOrEqual(3)
    for (const chunk of chunks) {
      expect(chunk.length).toBeLessThanOrEqual(115)
    }
  })
})
