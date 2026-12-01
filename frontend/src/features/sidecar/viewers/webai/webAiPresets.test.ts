import { describe, expect, it } from 'vitest'
import type { Message } from '../../../../domain/types'
import {
  BUILTIN_WEB_AI_PROVIDERS,
  dataUrlToImageFile,
  formatSessionContextForWebAI,
  formatWebAIShareText,
  loadCustomWebAISites,
  normalizeCustomWebAIUrl,
  saveCustomWebAISites,
  slugifyCustomSlot,
} from './webAiPresets'

describe('webAiPresets', () => {
  it('provides ChatGPT, Gemini, Grok, and NotebookLM presets in order', () => {
    expect(BUILTIN_WEB_AI_PROVIDERS.map((p) => p.id)).toEqual([
      'chatgpt',
      'gemini',
      'grok',
      'notebooklm',
    ])
    expect(BUILTIN_WEB_AI_PROVIDERS.map((p) => p.url)).toEqual([
      'https://chatgpt.com',
      'https://gemini.google.com/app',
      'https://grok.com',
      'https://notebooklm.google.com',
    ])
  })

  it('normalizes and persists custom Web AI sites safely', () => {
    expect(normalizeCustomWebAIUrl('claude.ai')).toBe('https://claude.ai/')
    expect(normalizeCustomWebAIUrl('javascript:alert(1)')).toBeNull()
    expect(normalizeCustomWebAIUrl('https://user:pass@example.com')).toBeNull()

    const slot = slugifyCustomSlot('Claude AI', new Set(['chatgpt', 'gemini']))
    expect(slot).toBe('custom-claude-ai')

    saveCustomWebAISites([
      { id: slot, name: 'Claude AI', url: 'https://claude.ai/', hint: '自定义网页 AI', icon: 'custom' },
    ])
    expect(loadCustomWebAISites()).toEqual([
      { id: slot, name: 'Claude AI', url: 'https://claude.ai/', hint: '自定义网页 AI', icon: 'custom', builtin: false },
    ])
  })

  it('formats shared research text, session context, and PNG data URLs into image File attachments', () => {
    expect(formatWebAIShareText('Gemini', '  结论一\r\n结论二  ')).toBe(
      '【来自 Gemini 网页参考】\n结论一\n结论二\n',
    )

    const messages: Message[] = [
      {
        id: 'u1',
        session_id: 's1',
        agent_id: 'a1',
        role: 'user',
        kind: 'message',
        text: '帮我调研一下 Wails v3 多 WebView 方案',
        attachments: [],
        command_id: null,
        tool: null,
        created_at: '2026-12-01T12:00:00Z',
      },
      {
        id: 'a1',
        session_id: 's1',
        agent_id: 'a1',
        role: 'assistant',
        kind: 'message',
        text: '推荐用持久化子 WebView 池并配合系统剪贴板。',
        attachments: [],
        command_id: null,
        tool: null,
        created_at: '2026-12-01T12:00:10Z',
      },
    ]
    const ctx = formatSessionContextForWebAI('集成网页 AI', messages)
    expect(ctx).toContain('主题：集成网页 AI')
    expect(ctx).toContain('Wails v3 多 WebView')
    expect(ctx).toContain('持久化子 WebView 池')

    // 1x1 transparent PNG
    const tinyPng =
      'data:image/png;base64,iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mNk+M9QDwADhgGAWjR9awAAAABJRU5ErkJggg=='
    const file = dataUrlToImageFile(tinyPng, 'gemini-art.png')
    expect(file).toBeInstanceOf(File)
    expect(file?.name).toBe('gemini-art.png')
    expect(file?.type).toBe('image/png')
    expect(file?.size).toBeGreaterThan(20)
  })
})
