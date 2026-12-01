import { MantineProvider } from '@mantine/core'
import { fireEvent, render, screen, waitFor } from '@testing-library/react'
import { afterEach, describe, expect, it, vi } from 'vitest'
import { api } from '../../../../api/client'
import type { ArtifactRef } from '../../../../domain/artifact'
import { draftStorage } from '../../../chat/draftStorage'
import { WebAIViewer, type WebAIDesktopBridge } from './WebAIViewer'

const baseArtifact: ArtifactRef = {
  id: 'webai:sess-1',
  name: 'AI 网页台',
  kind: 'workspace_file',
  mediaType: 'application/x-astrorder-web-ai',
  readUrl: '',
  writable: false,
  sessionId: 'sess-1',
  agentId: 'local-agy',
}

function renderViewer(isActive = true) {
  return render(
    <MantineProvider>
      <WebAIViewer artifact={baseArtifact} isActive={isActive} onDirtyChange={vi.fn()} />
    </MantineProvider>,
  )
}

describe('WebAIViewer', () => {
  afterEach(() => {
    vi.restoreAllMocks()
    delete (window as unknown as { astrorderDesktop?: WebAIDesktopBridge }).astrorderDesktop
    window.localStorage.clear()
  })

  it('renders single-row browser bar without global share buttons, supports per-site zoom & nav, and switches slots cleanly', async () => {
    const showWebAI = vi.fn().mockResolvedValue(undefined)
    const hideWebAI = vi.fn().mockResolvedValue(undefined)
    const navigateWebAI = vi.fn().mockResolvedValue(undefined)
    const setWebAIZoom = vi.fn().mockResolvedValue(undefined)
    const webAIGoBack = vi.fn().mockResolvedValue(undefined)
    const webAIGoForward = vi.fn().mockResolvedValue(undefined)
    const setWebAITheme = vi.fn().mockResolvedValue(undefined)
    const syncWebAITargets = vi.fn().mockResolvedValue(undefined)

    ;(window as unknown as { astrorderDesktop: WebAIDesktopBridge }).astrorderDesktop = {
      showWebAI,
      hideWebAI,
      navigateWebAI,
      setWebAIZoom,
      webAIGoBack,
      webAIGoForward,
      setWebAITheme,
      syncWebAITargets,
    }

    const { rerender } = renderViewer(true)

    expect(screen.getByRole('tab', { name: 'ChatGPT' })).toBeInTheDocument()
    expect(screen.getByRole('tab', { name: 'Gemini' })).toBeInTheDocument()
    expect(screen.getByRole('tab', { name: 'Grok' })).toBeInTheDocument()
    expect(screen.getByRole('tab', { name: 'NotebookLM' })).toBeInTheDocument()
    // Global share bar buttons must not clutter the header
    expect(screen.queryByRole('button', { name: /摘取回答/ })).not.toBeInTheDocument()
    expect(screen.queryByRole('button', { name: /贴板图文/ })).not.toBeInTheDocument()

    await waitFor(() => {
      expect(showWebAI).toHaveBeenCalledWith('chatgpt', 'https://chatgpt.com', expect.any(Object), false)
      expect(setWebAIZoom).toHaveBeenCalledWith('chatgpt', 1)
      expect(setWebAITheme).toHaveBeenCalled()
      expect(syncWebAITargets).toHaveBeenCalled()
    })

    // Zoom out updates per-site persisted zoom factor
    fireEvent.click(screen.getByRole('button', { name: '缩小页面' }))
    await waitFor(() => {
      expect(setWebAIZoom).toHaveBeenCalledWith('chatgpt', 0.95)
    })

    // Nav state event enables Back button and calls webAIGoBack
    window.dispatchEvent(
      new CustomEvent('astrorder:webai-nav', {
        detail: { slot: 'chatgpt', loading: false, canGoBack: true, canGoForward: false },
      }),
    )
    const backBtn = await waitFor(() => {
      const btn = screen.getByRole('button', { name: '后退' })
      expect(btn).not.toBeDisabled()
      return btn
    })
    fireEvent.click(backBtn)
    expect(webAIGoBack).toHaveBeenCalledWith('chatgpt')

    // NotebookLM defaults to 90% zoom for narrow sidecar readability
    fireEvent.click(screen.getByRole('tab', { name: 'NotebookLM' }))
    await waitFor(() => {
      expect(showWebAI).toHaveBeenCalledWith('notebooklm', 'https://notebooklm.google.com', expect.any(Object), false)
      expect(setWebAIZoom).toHaveBeenCalledWith('notebooklm', 0.9)
    })

    // Deactivating tab hides native WebView cleanly
    rerender(
      <MantineProvider>
        <WebAIViewer artifact={baseArtifact} isActive={false} onDirtyChange={vi.fn()} />
      </MantineProvider>,
    )
    await waitFor(() => {
      expect(hideWebAI).toHaveBeenCalledWith('')
    })
  })

  it('supports browser-mode fallback launcher and paste-to-agent', () => {
    const quotedEvents: Array<{ agentId?: string; sessionId?: string; text?: string }> = []
    const onQuote = (e: Event) => quotedEvents.push((e as CustomEvent).detail)
    window.addEventListener('astrorder:quote-to-composer', onQuote)

    renderViewer(true)
    fireEvent.click(screen.getByRole('tab', { name: 'NotebookLM' }))
    expect(screen.getByRole('button', { name: '在新窗口打开 NotebookLM' })).toBeInTheDocument()

    const box = screen.getByPlaceholderText(/NotebookLM/)
    fireEvent.change(box, { target: { value: '音频笔记核心要点整理' } })
    fireEvent.click(screen.getByRole('button', { name: '一键塞给当前干活 Agent' }))

    expect(quotedEvents[0]?.text).toContain('【来自 NotebookLM 网页参考】')
    expect(quotedEvents[0]?.text).toContain('音频笔记核心要点整理')
    window.removeEventListener('astrorder:quote-to-composer', onQuote)
  })

  it('ignores unrelated app-root DOM churn while still hiding for body-level modal portals', async () => {
    const showWebAI = vi.fn().mockResolvedValue(undefined)
    const hideWebAI = vi.fn().mockResolvedValue(undefined)
    ;(window as unknown as { astrorderDesktop: WebAIDesktopBridge }).astrorderDesktop = {
      showWebAI,
      hideWebAI,
    }

    const { container } = renderViewer(true)
    await waitFor(() => expect(showWebAI).toHaveBeenCalledTimes(1))

    const streamChunk = document.createElement('div')
    streamChunk.textContent = 'streaming token...'
    container.appendChild(streamChunk)
    await new Promise((r) => setTimeout(r, 40))
    expect(showWebAI).toHaveBeenCalledTimes(1)
    expect(hideWebAI).not.toHaveBeenCalled()

    const modal = document.createElement('div')
    modal.setAttribute('role', 'dialog')
    document.body.appendChild(modal)
    await waitFor(() => expect(hideWebAI).toHaveBeenCalledWith(''))
    modal.remove()
  })

  it('handles selection-pill, native right-click (quote/send/blackboard/forward/image), and left-to-right ask-webai', async () => {
    const setBlackboardSpy = vi.spyOn(api, 'setBlackboard').mockResolvedValue({ ok: true, key: 'k', value: {} })
    const loadDraftSpy = vi.spyOn(draftStorage, 'load').mockResolvedValue({ text: '', attachments: [], sessionRefs: [] })
    const saveDraftSpy = vi.spyOn(draftStorage, 'save').mockResolvedValue(undefined)
    const askWebAI = vi.fn().mockResolvedValue(undefined)
    const showWebAI = vi.fn().mockResolvedValue(undefined)
    const hideWebAI = vi.fn().mockResolvedValue(undefined)
    ;(window as unknown as { astrorderDesktop: WebAIDesktopBridge }).astrorderDesktop = {
      showWebAI,
      hideWebAI,
      askWebAI,
    }

    const quotes: Array<{ agentId?: string; sessionId?: string; text?: string; files?: File[] }> = []
    const sends: Array<{ agentId?: string; sessionId?: string; text?: string }> = []
    const onQuote = (e: Event) => quotes.push((e as CustomEvent).detail)
    const onSend = (e: Event) => sends.push((e as CustomEvent).detail)
    window.addEventListener('astrorder:quote-to-composer', onQuote)
    window.addEventListener('astrorder:send-to-composer', onSend)

    renderViewer(true)

    // Simulate chatgpt finished loading
    window.dispatchEvent(
      new CustomEvent('astrorder:webai-nav', {
        detail: { slot: 'chatgpt', loading: false, canGoBack: false, canGoForward: false },
      }),
    )

    // Right -> Left actions
    window.dispatchEvent(
      new CustomEvent('astrorder:webai-action', {
        detail: { slot: 'chatgpt', action: 'quote', text: '```sql\nSELECT 1;\n```' },
      }),
    )
    window.dispatchEvent(
      new CustomEvent('astrorder:webai-action', {
        detail: { slot: 'gemini', action: 'send', text: '按这个方案直接重构' },
      }),
    )
    window.dispatchEvent(
      new CustomEvent('astrorder:webai-action', {
        detail: { slot: 'grok', action: 'blackboard', text: '关键性能基准数据' },
      }),
    )
    window.dispatchEvent(
      new CustomEvent('astrorder:webai-action', {
        detail: {
          slot: 'chatgpt',
          action: 'forward',
          text: '转发给后端排查会话',
          targetAgentId: 'codex',
          targetSessionId: 'sess-backend',
          targetTitle: '后端排查',
        },
      }),
    )
    window.dispatchEvent(
      new CustomEvent('astrorder:webai-action', {
        detail: {
          slot: 'chatgpt',
          action: 'image',
          imageDataUrl:
            'data:image/png;base64,iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mNk+M9QDwADhgGAWjR9awAAAABJRU5ErkJggg==',
          mimeType: 'image/png',
          fileName: 'diagram.png',
        },
      }),
    )

    expect(quotes.length).toBe(2)
    expect(quotes[0]?.text).toContain('```sql')
    expect(quotes[1]?.files?.[0]?.name).toBe('diagram.png')
    expect(sends.length).toBe(1)
    expect(sends[0]?.text).toContain('按这个方案直接重构')

    await waitFor(() => {
      expect(setBlackboardSpy).toHaveBeenCalledWith(
        expect.stringMatching(/^web_ai_grok_/),
        expect.objectContaining({ source: 'Grok', content: '关键性能基准数据' }),
        'session:local-agy::sess-1',
      )
      expect(loadDraftSpy).toHaveBeenCalled()
      expect(saveDraftSpy).toHaveBeenCalledWith(
        'codex::sess-backend',
        expect.objectContaining({ text: expect.stringContaining('转发给后端排查会话') }),
      )
    })

    // Left -> Right ask-webai into loaded chatgpt slot
    window.dispatchEvent(
      new CustomEvent('astrorder:ask-webai', {
        detail: { text: '请帮我评审这段架构方案', providerIds: ['chatgpt', 'gemini'] },
      }),
    )
    await waitFor(() => {
      expect(askWebAI).toHaveBeenCalledWith('chatgpt', '请帮我评审这段架构方案', false)
    })

    window.removeEventListener('astrorder:quote-to-composer', onQuote)
    window.removeEventListener('astrorder:send-to-composer', onSend)
  })
})
