import { useCallback, useEffect, useMemo, useRef, useState } from 'react'
import { Button, Popover, Stack, Text, TextInput, Tooltip } from '@mantine/core'
import { notifications } from '@mantine/notifications'
import {
  IconArrowLeft,
  IconArrowRight,
  IconBrandOpenai,
  IconExternalLink,
  IconHome,
  IconMinus,
  IconNotebook,
  IconPlus,
  IconRefresh,
  IconShare3,
  IconSparkles,
  IconWorld,
  IconX,
} from '@tabler/icons-react'
import { useShallow } from 'zustand/react/shallow'
import { api } from '../../../../api/client'
import { displaySessionTitle } from '../../../../components/sessionRailModel'
import { scopeKey } from '../../../../domain/semantics'
import { selectSessions, useAstrorderStore } from '../../../../state/store'
import { draftStorage } from '../../../chat/draftStorage'
import {
  collectOverlappingCutouts,
  hasBlockingModalOverlay,
  observeNativeOverlayMutations,
  type EmbeddedBounds,
} from '../../../integrations/NativeEmbeddedView'
import type { ViewerContext } from '../../types'
import {
  BUILTIN_WEB_AI_PROVIDERS,
  WEB_AI_ZOOM_MAX,
  WEB_AI_ZOOM_MIN,
  WEB_AI_ZOOM_STEP,
  clampWebAIZoom,
  consumePendingWebAIAsk,
  dataUrlToImageFile,
  defaultZoomForWebAIProvider,
  formatWebAIShareText,
  loadActiveWebAIProvider,
  loadCustomWebAISites,
  loadWebAIZoomMap,
  normalizeCustomWebAIUrl,
  saveActiveWebAIProvider,
  saveCustomWebAISites,
  saveWebAIZoom,
  slugifyCustomSlot,
  type WebAIProvider,
} from './webAiPresets'
import './webAiViewer.css'

export interface NativeClipboardPayload {
  kind: 'text' | 'image' | 'empty'
  text?: string
  imageDataUrl?: string
  mimeType?: string
  fileName?: string
}

export interface WebAINativeActionEvent {
  slot?: string
  action:
    | 'quote'
    | 'send'
    | 'blackboard'
    | 'forward'
    | 'image'
    | 'forward_image'
    | 'ask_done'
    | 'ask_fallback'
    | 'notice'
  text?: string
  imageDataUrl?: string
  mimeType?: string
  fileName?: string
  targetAgentId?: string
  targetSessionId?: string
  targetTitle?: string
}

export interface WebAINavEvent {
  slot?: string
  loading?: boolean
  canGoBack?: boolean
  canGoForward?: boolean
}

export interface WebAIAskRequestDetail {
  text: string
  providerIds?: string[]
  autoSubmit?: boolean
}

export interface WebAITargetSessionPayload {
  agentId: string
  sessionId: string
  title: string
}

export interface WebAIDesktopBridge {
  showWebAI?: (slot: string, url: string, bounds: EmbeddedBounds, refresh: boolean) => Promise<void>
  hideWebAI?: (slot?: string) => Promise<void>
  navigateWebAI?: (slot: string, url: string) => Promise<void>
  focusWebAI?: (slot?: string) => Promise<void>
  extractWebAI?: (slot?: string) => Promise<NativeClipboardPayload>
  setWebAIZoom?: (slot: string, factor: number) => Promise<void>
  webAIGoBack?: (slot: string) => Promise<void>
  webAIGoForward?: (slot: string) => Promise<void>
  setWebAITheme?: (theme: string) => Promise<void>
  syncWebAITargets?: (targets: WebAITargetSessionPayload[]) => Promise<void>
  askWebAI?: (slot: string, prompt: string, autoSubmit: boolean) => Promise<void>
  readClipboard?: () => Promise<NativeClipboardPayload>
  openExternal?: (url: string) => Promise<void>
}

function getDesktopBridge(): WebAIDesktopBridge | null {
  if (typeof window === 'undefined') return null
  const desktop = (window as unknown as { astrorderDesktop?: WebAIDesktopBridge }).astrorderDesktop
  if (!desktop?.showWebAI || !desktop?.hideWebAI) return null
  return desktop
}

function ProviderMark({ provider }: { provider: WebAIProvider }) {
  if (provider.icon === 'chatgpt') return <IconBrandOpenai size={15} aria-hidden="true" />
  if (provider.icon === 'gemini') return <IconSparkles size={15} aria-hidden="true" />
  if (provider.icon === 'grok') {
    return <img src="/grok-logo.png" alt="" aria-hidden="true" draggable={false} />
  }
  if (provider.icon === 'notebooklm') return <IconNotebook size={15} aria-hidden="true" />
  return <IconWorld size={15} aria-hidden="true" />
}

function boundsSignature(
  slot: string,
  url: string,
  revision: number,
  hidden: boolean,
  bounds?: EmbeddedBounds,
): string {
  if (hidden) return `hidden:${slot}:${revision}`
  if (!bounds) return ''
  const cuts = (bounds.cutouts || [])
    .map((c) => `${c.x},${c.y},${c.width},${c.height},${c.radius || 0}`)
    .join('|')
  return `${slot}:${url}:${revision}:${Math.round(bounds.x)},${Math.round(bounds.y)},${Math.round(bounds.width)},${Math.round(bounds.height)}:${cuts}`
}

function makeWebAIKey(prefix: string): string {
  return `${prefix}-${Date.now().toString(36)}`
}

export function WebAIViewer({ artifact, isActive }: ViewerContext) {
  const desktop = getDesktopBridge()
  const hostRef = useRef<HTMLDivElement>(null)
  const initialProviderHint =
    typeof artifact.metadata?.providerId === 'string' ? artifact.metadata.providerId : undefined

  const [customSites, setCustomSites] = useState<WebAIProvider[]>(() => loadCustomWebAISites())
  const providers = useMemo<WebAIProvider[]>(
    () => [...BUILTIN_WEB_AI_PROVIDERS, ...customSites],
    [customSites],
  )
  const [activeId, setActiveId] = useState<string>(() =>
    loadActiveWebAIProvider(providers, initialProviderHint),
  )
  const [lastProviderHint, setLastProviderHint] = useState<string | undefined>(initialProviderHint)
  if (initialProviderHint !== lastProviderHint) {
    setLastProviderHint(initialProviderHint)
    if (initialProviderHint && providers.some((p) => p.id === initialProviderHint)) {
      setActiveId(initialProviderHint)
      saveActiveWebAIProvider(initialProviderHint)
    }
  }
  const activeProvider = useMemo(
    () => providers.find((p) => p.id === activeId) || providers[0],
    [activeId, providers],
  )

  const [zoomMap, setZoomMap] = useState<Record<string, number>>(() => loadWebAIZoomMap())
  const activeZoom = useMemo(
    () => clampWebAIZoom(zoomMap[activeProvider.id] ?? defaultZoomForWebAIProvider(activeProvider.id)),
    [activeProvider.id, zoomMap],
  )

  const [navBySlot, setNavBySlot] = useState<Record<string, { loading: boolean; canGoBack: boolean; canGoForward: boolean }>>({})
  const activeNav = navBySlot[activeProvider.id] || { loading: false, canGoBack: false, canGoForward: false }

  const [pendingAskSlots, setPendingAskSlots] = useState<Record<string, { text: string; autoSubmit: boolean }>>({})
  const pendingAskRef = useRef<Record<string, { text: string; autoSubmit: boolean }>>({})
  const mountedSlotsRef = useRef<Set<string>>(new Set())

  const [revision, setRevision] = useState(0)
  const [nativeError, setNativeError] = useState('')
  const [addOpen, setAddOpen] = useState(false)
  const [newName, setNewName] = useState('')
  const [newUrl, setNewUrl] = useState('')
  const [addError, setAddError] = useState('')
  const [pasteDraft, setPasteDraft] = useState('')

  const agentId = artifact.agentId || ''
  const sessionId = artifact.sessionId || ''

  const allSessions = useAstrorderStore(useShallow(selectSessions))

  const otherWorkingSessions = useMemo(() => {
    const currentKey = scopeKey(agentId, sessionId)
    return allSessions
      .filter((s) => scopeKey(s.agent_id, s.id) !== currentKey)
      .sort((a, b) => {
        const aLive = a.status === 'running' || a.status === 'waiting_approval' ? 0 : 1
        const bLive = b.status === 'running' || b.status === 'waiting_approval' ? 0 : 1
        if (aLive !== bLive) return aLive - bLive
        return (b.updated_at || '').localeCompare(a.updated_at || '')
      })
      .slice(0, 6)
  }, [agentId, allSessions, sessionId])

  const selectProvider = useCallback((id: string) => {
    setActiveId(id)
    saveActiveWebAIProvider(id)
    setNativeError('')
  }, [])

  // Sync other working sessions into WebView2's native right-click "✦ 转发到其他会话" submenu.
  useEffect(() => {
    if (!desktop?.syncWebAITargets) return
    const targets: WebAITargetSessionPayload[] = otherWorkingSessions.map((s) => ({
      agentId: s.agent_id,
      sessionId: s.id,
      title: displaySessionTitle(s),
    }))
    void desktop.syncWebAITargets(targets).catch(() => undefined)
  }, [desktop, otherWorkingSessions])

  // Sync Astrorder dark/light theme into all native WebView2 slots.
  useEffect(() => {
    if (!desktop?.setWebAITheme || typeof document === 'undefined') return
    const pushTheme = () => {
      const scheme = document.documentElement.getAttribute('data-mantine-color-scheme') === 'dark' ? 'dark' : 'light'
      void desktop.setWebAITheme?.(scheme).catch(() => undefined)
    }
    pushTheme()
    if (typeof MutationObserver === 'undefined') return
    const obs = new MutationObserver(pushTheme)
    obs.observe(document.documentElement, { attributes: true, attributeFilter: ['data-mantine-color-scheme'] })
    return () => obs.disconnect()
  }, [desktop])

  // Apply persisted per-site zoom whenever the active slot or zoom factor changes.
  useEffect(() => {
    if (!isActive || !desktop?.setWebAIZoom) return
    void desktop.setWebAIZoom(activeProvider.id, activeZoom).catch(() => undefined)
  }, [activeProvider.id, activeZoom, desktop, isActive])

  const updateZoom = useCallback(
    (nextFactor: number) => {
      const clamped = clampWebAIZoom(nextFactor)
      setZoomMap((prev) => ({ ...prev, [activeProvider.id]: clamped }))
      saveWebAIZoom(activeProvider.id, clamped)
      void desktop?.setWebAIZoom?.(activeProvider.id, clamped).catch(() => undefined)
    },
    [activeProvider.id, desktop],
  )

  const clearPendingSlot = useCallback((slotId: string) => {
    if (!pendingAskRef.current[slotId]) return
    const next = { ...pendingAskRef.current }
    delete next[slotId]
    pendingAskRef.current = next
    setPendingAskSlots(next)
  }, [])

  const flushPendingAskForSlot = useCallback(
    (slotId: string) => {
      const queued = pendingAskRef.current[slotId]
      if (!queued || !desktop?.askWebAI) return
      clearPendingSlot(slotId)
      void desktop.askWebAI(slotId, queued.text, queued.autoSubmit).catch(() => undefined)
    },
    [clearPendingSlot, desktop],
  )

  // Listen for WebView2 navigation start/complete events to drive the 2px progress line,
  // back/forward button state, and queued multi-provider prompt injection.
  useEffect(() => {
    const onNav = (event: Event) => {
      const detail = (event as CustomEvent<WebAINavEvent>).detail
      const slot = detail?.slot
      if (!slot) return
      setNavBySlot((prev) => ({
        ...prev,
        [slot]: {
          loading: Boolean(detail.loading),
          canGoBack: Boolean(detail.canGoBack),
          canGoForward: Boolean(detail.canGoForward),
        },
      }))
      if (!detail.loading) {
        mountedSlotsRef.current.add(slot)
        if (pendingAskRef.current[slot]) {
          window.setTimeout(() => flushPendingAskForSlot(slot), 350)
        }
      }
    }
    window.addEventListener('astrorder:webai-nav', onNav)
    return () => window.removeEventListener('astrorder:webai-nav', onNav)
  }, [flushPendingAskForSlot])

  // Sync native Wails child WebView2 position, visibility, and floating overlay cutouts.
  useEffect(() => {
    if (!desktop?.showWebAI || !desktop?.hideWebAI) return
    if (!isActive) {
      void desktop.hideWebAI('').catch(() => undefined)
      return
    }

    let alive = true
    let first = true
    let lastSig = ''
    let rafId: number | null = null
    let settleTimers: number[] = []

    const clearSettle = () => {
      for (const id of settleTimers) window.clearTimeout(id)
      settleTimers = []
    }

    const syncNow = () => {
      rafId = null
      if (!alive || !hostRef.current) return
      if (hasBlockingModalOverlay() || document.querySelector('.sidecar-resizer[data-resizing="true"]')) {
        const sig = boundsSignature(activeProvider.id, activeProvider.url, revision, true)
        if (sig !== lastSig) {
          lastSig = sig
          void desktop.hideWebAI?.('').catch(() => undefined)
        }
        return
      }
      const hostRect = hostRef.current.getBoundingClientRect()
      const cutouts = collectOverlappingCutouts(hostRect)
      const bounds: EmbeddedBounds = {
        x: hostRect.x,
        y: hostRect.y,
        width: hostRect.width,
        height: hostRect.height,
        ...(cutouts.length > 0 ? { cutouts } : {}),
      }
      const refresh = first && revision > 0
      const sig = boundsSignature(activeProvider.id, activeProvider.url, revision, false, bounds)
      if (!first && sig === lastSig) return
      const wasFirst = first
      first = false
      lastSig = sig
      void desktop
        .showWebAI?.(activeProvider.id, activeProvider.url, bounds, refresh)
        .then(() => {
          if (!alive) return
          if (wasFirst && pendingAskRef.current[activeProvider.id] && mountedSlotsRef.current.has(activeProvider.id)) {
            window.setTimeout(() => flushPendingAskForSlot(activeProvider.id), 160)
          }
        })
        .catch((err: unknown) => {
          if (alive) setNativeError(err instanceof Error ? err.message : '加载网页 AI 视图失败')
        })
    }

    const scheduleSync = (withSettle = false) => {
      if (!alive) return
      if (rafId === null) rafId = window.requestAnimationFrame(syncNow)
      if (withSettle) {
        clearSettle()
        settleTimers = [80, 220].map((ms) => window.setTimeout(() => scheduleSync(false), ms))
      }
    }

    syncNow()
    const resizeObserver =
      typeof ResizeObserver !== 'undefined' ? new ResizeObserver(() => scheduleSync(false)) : null
    if (resizeObserver && hostRef.current) resizeObserver.observe(hostRef.current)

    const disconnectOverlayMutations = observeNativeOverlayMutations(hostRef.current, () => {
      scheduleSync(true)
    })

    const onWindowChange = () => scheduleSync(false)
    window.addEventListener('resize', onWindowChange)

    return () => {
      alive = false
      clearSettle()
      if (rafId !== null) window.cancelAnimationFrame(rafId)
      resizeObserver?.disconnect()
      disconnectOverlayMutations()
      window.removeEventListener('resize', onWindowChange)
      void desktop.hideWebAI?.('').catch(() => undefined)
    }
  }, [activeProvider.id, activeProvider.url, desktop, flushPendingAskForSlot, isActive, revision])

  const deliverToCurrentAgent = useCallback(
    (payload: NativeClipboardPayload, sourceProvider: WebAIProvider = activeProvider): boolean => {
      if (!agentId || !sessionId) {
        notifications.show({ color: 'yellow', message: '请先在左侧打开一个干活会话' })
        return false
      }
      if (payload.kind === 'image' && payload.imageDataUrl) {
        const file = dataUrlToImageFile(
          payload.imageDataUrl,
          payload.fileName || `${sourceProvider.id}-image.png`,
        )
        if (!file) {
          notifications.show({ color: 'red', message: '图片解码失败' })
          return false
        }
        window.dispatchEvent(
          new CustomEvent('astrorder:quote-to-composer', {
            detail: {
              agentId,
              sessionId,
              text: `【来自 ${sourceProvider.name} 生成图参考】`,
              files: [file],
            },
          }),
        )
        notifications.show({
          color: 'teal',
          message: `已将 ${sourceProvider.name} 图片塞入当前 Agent 输入框`,
        })
        return true
      }
      if (payload.kind === 'text' && payload.text?.trim()) {
        const formatted = formatWebAIShareText(sourceProvider.name, payload.text)
        window.dispatchEvent(
          new CustomEvent('astrorder:quote-to-composer', {
            detail: { agentId, sessionId, text: formatted },
          }),
        )
        notifications.show({
          color: 'teal',
          message: `已将 ${sourceProvider.name} 内容填入当前 Agent 输入框`,
        })
        return true
      }
      return false
    },
    [activeProvider, agentId, sessionId],
  )

  const forwardPayloadToTargetSession = useCallback(
    async (
      targetAgentId: string,
      targetSessionId: string,
      title: string,
      payload: NativeClipboardPayload,
      sourceProvider: WebAIProvider,
    ) => {
      const key = scopeKey(targetAgentId, targetSessionId)
      const existing = (await draftStorage.load(key)) || { text: '', attachments: [], sessionRefs: [] }
      const nextAttachments = [...(existing.attachments || [])]
      let addedText = ''
      if (payload.kind === 'image' && payload.imageDataUrl) {
        const file = dataUrlToImageFile(
          payload.imageDataUrl,
          payload.fileName || `${sourceProvider.id}-image.png`,
        )
        if (!file) {
          notifications.show({ color: 'red', message: '图片解码失败' })
          return
        }
        nextAttachments.push({ key: makeWebAIKey('webai'), file })
        addedText = `【来自 ${sourceProvider.name} 生成图参考】`
      } else if (payload.kind === 'text' && payload.text?.trim()) {
        addedText = formatWebAIShareText(sourceProvider.name, payload.text)
      } else {
        return
      }
      const nextText = existing.text.trim()
        ? `${existing.text.replace(/\s+$/, '')}\n\n${addedText}`
        : addedText
      await draftStorage.save(key, {
        ...existing,
        text: nextText,
        attachments: nextAttachments,
      })
      notifications.show({
        color: 'teal',
        message: `已将 ${sourceProvider.name} 内容转发到「${title || targetSessionId}」输入框`,
      })
    },
    [],
  )

  // Handle direct actions pushed from the in-page selection pill and Edge native right-click menu.
  useEffect(() => {
    const onNativeAction = (event: Event) => {
      const detail = (event as CustomEvent<WebAINativeActionEvent>).detail
      if (!detail || !detail.action) return
      const sourceProvider = providers.find((p) => p.id === detail.slot) || activeProvider

      if (detail.action === 'notice') {
        if (detail.text?.trim()) {
          notifications.show({ color: 'yellow', message: detail.text.trim() })
        }
        return
      }

      if (detail.action === 'ask_done') {
        notifications.show({
          color: 'teal',
          message:
            detail.text === 'sent'
              ? `已直接提问 ${sourceProvider.name}`
              : `已将内容填入 ${sourceProvider.name} 输入框`,
        })
        return
      }

      if (detail.action === 'ask_fallback') {
        const text = detail.text?.trim() || ''
        if (text && navigator.clipboard?.writeText) {
          void navigator.clipboard.writeText(text).catch(() => undefined)
        }
        notifications.show({
          color: 'yellow',
          message: `右侧 ${sourceProvider.name} 输入框尚未就绪，已复制内容，按 Ctrl+V 即可提问`,
        })
        return
      }

      if (detail.action === 'image' && detail.imageDataUrl) {
        deliverToCurrentAgent(
          {
            kind: 'image',
            imageDataUrl: detail.imageDataUrl,
            mimeType: detail.mimeType,
            fileName: detail.fileName,
          },
          sourceProvider,
        )
        return
      }

      if (
        detail.action === 'forward_image' &&
        detail.imageDataUrl &&
        detail.targetAgentId &&
        detail.targetSessionId
      ) {
        void forwardPayloadToTargetSession(
          detail.targetAgentId,
          detail.targetSessionId,
          detail.targetTitle || detail.targetSessionId,
          {
            kind: 'image',
            imageDataUrl: detail.imageDataUrl,
            mimeType: detail.mimeType,
            fileName: detail.fileName,
          },
          sourceProvider,
        ).catch((err: unknown) => {
          notifications.show({
            color: 'red',
            message: err instanceof Error ? err.message : '转发图片到目标会话失败',
          })
        })
        return
      }

      const cleanText = detail.text?.trim() || ''
      if (!cleanText) return

      if (detail.action === 'forward' && detail.targetAgentId && detail.targetSessionId) {
        void forwardPayloadToTargetSession(
          detail.targetAgentId,
          detail.targetSessionId,
          detail.targetTitle || detail.targetSessionId,
          { kind: 'text', text: cleanText },
          sourceProvider,
        ).catch((err: unknown) => {
          notifications.show({
            color: 'red',
            message: err instanceof Error ? err.message : '转发内容到目标会话失败',
          })
        })
        return
      }

      if (!agentId || !sessionId) {
        notifications.show({ color: 'yellow', message: '请先在左侧打开一个干活会话' })
        return
      }

      if (detail.action === 'quote') {
        deliverToCurrentAgent({ kind: 'text', text: cleanText }, sourceProvider)
        return
      }

      if (detail.action === 'send') {
        const formatted = formatWebAIShareText(sourceProvider.name, cleanText)
        window.dispatchEvent(
          new CustomEvent('astrorder:send-to-composer', {
            detail: { agentId, sessionId, text: formatted },
          }),
        )
        notifications.show({
          color: 'teal',
          message: `已将 ${sourceProvider.name} 选中内容直接发送给当前 Agent`,
        })
        return
      }

      if (detail.action === 'blackboard') {
        const namespace = `session:${agentId}::${sessionId}`
        const key = `web_ai_${sourceProvider.id}_${Date.now().toString(36)}`
        void api
          .setBlackboard(
            key,
            {
              source: sourceProvider.name,
              url: sourceProvider.url,
              content: cleanText.slice(0, 12000),
              captured_at: new Date().toISOString(),
            },
            namespace,
          )
          .then(() => {
            notifications.show({
              color: 'teal',
              message: `已将 ${sourceProvider.name} 选中结论存入当前会话黑板`,
            })
          })
          .catch((err: unknown) => {
            notifications.show({
              color: 'red',
              message: err instanceof Error ? err.message : '写入共享黑板失败',
            })
          })
      }
    }

    window.addEventListener('astrorder:webai-action', onNativeAction)
    return () => window.removeEventListener('astrorder:webai-action', onNativeAction)
  }, [activeProvider, agentId, deliverToCurrentAgent, forwardPayloadToTargetSession, providers, sessionId])

  // Handle Left -> Right ask-webai requests (single site or multi-site comparison).
  const handleAskRequest = useCallback(
    (detail: WebAIAskRequestDetail) => {
      const prompt = detail.text?.trim() || ''
      if (!prompt) return
      const validTargets = (detail.providerIds || [])
        .filter((id) => providers.some((p) => p.id === id))
      const targets = validTargets.length > 0 ? validTargets : [activeProvider.id]
      const autoSubmit = Boolean(detail.autoSubmit)
      const primary = targets[0]

      if (!desktop?.askWebAI) {
        if (navigator.clipboard?.writeText) {
          void navigator.clipboard.writeText(prompt).catch(() => undefined)
        }
        selectProvider(primary)
        notifications.show({
          color: 'teal',
          message: `已复制内容，打开对应网页 AI 按 Ctrl+V 即可提问`,
        })
        return
      }

      // Queue prompt for every target slot; immediately inject into already-loaded ones
      // and switch focus to the primary provider. Unloaded comparison tabs show an
      // orange dot and auto-inject as soon as the user switches to them.
      const nextPending = { ...pendingAskRef.current }
      for (const slotId of targets) {
        nextPending[slotId] = { text: prompt, autoSubmit }
      }
      pendingAskRef.current = nextPending
      setPendingAskSlots(nextPending)

      if (primary !== activeProvider.id) {
        selectProvider(primary)
      }

      for (const slotId of targets) {
        if (mountedSlotsRef.current.has(slotId)) {
          window.setTimeout(() => flushPendingAskForSlot(slotId), slotId === primary ? 120 : 240)
        }
      }

      // Fallback timer for primary slot if already loaded before nav listener attached.
      if (!mountedSlotsRef.current.has(primary)) {
        window.setTimeout(() => {
          if (pendingAskRef.current[primary]) {
            flushPendingAskForSlot(primary)
          }
        }, 700)
      }

      if (targets.length > 1) {
        notifications.show({
          color: 'teal',
          message: `已投递给 ${targets.length} 家网页 AI：切到带橙点的标签页将自动填入问题对比`,
        })
      }
    },
    [activeProvider.id, desktop, flushPendingAskForSlot, providers, selectProvider],
  )

  useEffect(() => {
    const queued = consumePendingWebAIAsk()
    const timer = queued ? window.setTimeout(() => handleAskRequest(queued), 0) : null
    const onAsk = (event: Event) => {
      const detail = (event as CustomEvent<WebAIAskRequestDetail>).detail
      if (detail) handleAskRequest(detail)
    }
    window.addEventListener('astrorder:ask-webai', onAsk)
    return () => {
      if (timer !== null) window.clearTimeout(timer)
      window.removeEventListener('astrorder:ask-webai', onAsk)
    }
  }, [handleAskRequest])

  const handleAddCustomSite = () => {
    const trimmedName = newName.trim()
    const normalized = normalizeCustomWebAIUrl(newUrl)
    if (!trimmedName) {
      setAddError('请输入站点名称')
      return
    }
    if (!normalized) {
      setAddError('请输入有效的 http/https 网址')
      return
    }
    const existingIds = new Set(providers.map((p) => p.id))
    const slot = slugifyCustomSlot(trimmedName, existingIds)
    const nextSite: WebAIProvider = {
      id: slot,
      name: trimmedName.slice(0, 24),
      url: normalized,
      hint: '自定义网页 AI',
      icon: 'custom',
      builtin: false,
    }
    const nextCustom = [...customSites, nextSite]
    setCustomSites(nextCustom)
    saveCustomWebAISites(nextCustom)
    setNewName('')
    setNewUrl('')
    setAddError('')
    setAddOpen(false)
    selectProvider(slot)
  }

  const handleRemoveCustomSite = (siteId: string, event: React.MouseEvent) => {
    event.stopPropagation()
    void desktop?.hideWebAI?.(siteId).catch(() => undefined)
    const nextCustom = customSites.filter((s) => s.id !== siteId)
    setCustomSites(nextCustom)
    saveCustomWebAISites(nextCustom)
    if (activeId === siteId) {
      selectProvider(BUILTIN_WEB_AI_PROVIDERS[0].id)
    }
  }

  const handleOpenExternal = () => {
    if (desktop?.openExternal) {
      void desktop.openExternal(activeProvider.url)
    } else {
      window.open(activeProvider.url, '_blank', 'noopener,noreferrer')
    }
  }

  const handleBrowserPaste = (event: React.ClipboardEvent<HTMLTextAreaElement>) => {
    const files = Array.from(event.clipboardData?.files || []).filter((f) => f.type.startsWith('image/'))
    if (files.length > 0 && agentId && sessionId) {
      event.preventDefault()
      window.dispatchEvent(
        new CustomEvent('astrorder:quote-to-composer', {
          detail: {
            agentId,
            sessionId,
            text: `【来自 ${activeProvider.name} 生成图参考】`,
            files,
          },
        }),
      )
      notifications.show({ color: 'teal', message: `已将粘贴的图片塞入当前 Agent 输入框` })
    }
  }

  return (
    <div className="web-ai-viewer">
      {/* Single-row Braun browser header: provider switcher + pure browser controls */}
      <div className="web-ai-toolbar">
        <div className="web-ai-tabs" role="tablist" aria-label="网页 AI 站点">
          {providers.map((provider) => {
            const selected = provider.id === activeProvider.id
            const hasPendingAsk = Boolean(pendingAskSlots[provider.id])
            return (
              <button
                key={provider.id}
                type="button"
                role="tab"
                aria-selected={selected}
                className={`web-ai-tab${selected ? ' is-active' : ''}`}
                onClick={() => selectProvider(provider.id)}
                title={hasPendingAsk ? `${provider.name} · 切换后自动填入待问内容` : `${provider.name} · ${provider.hint}`}
              >
                <span className="web-ai-tab-icon">
                  <ProviderMark provider={provider} />
                </span>
                <span>{provider.name}</span>
                {hasPendingAsk && <span className="web-ai-tab-dot" aria-label="待投递提问" />}
                {!provider.builtin && (
                  <span
                    role="button"
                    tabIndex={0}
                    className="web-ai-tab-remove"
                    aria-label={`移除 ${provider.name}`}
                    onClick={(e) => handleRemoveCustomSite(provider.id, e)}
                    onKeyDown={(e) => {
                      if (e.key === 'Enter' || e.key === ' ') {
                        e.preventDefault()
                        handleRemoveCustomSite(provider.id, e as unknown as React.MouseEvent)
                      }
                    }}
                  >
                    <IconX size={11} aria-hidden="true" />
                  </span>
                )}
              </button>
            )
          })}

          <Popover opened={addOpen} onChange={setAddOpen} position="bottom-start" width={260} shadow="md">
            <Popover.Target>
              <button
                type="button"
                className="web-ai-icon-btn"
                onClick={() => setAddOpen((prev) => !prev)}
                aria-label="添加自定义网页 AI"
                title="添加自定义网页 AI（如 Claude / Perplexity / DeepSeek）"
              >
                <IconPlus size={14} aria-hidden="true" />
              </button>
            </Popover.Target>
            <Popover.Dropdown>
              <Stack gap={8}>
                <Text size="xs" fw={700}>添加自定义网页 AI</Text>
                <TextInput
                  size="xs"
                  placeholder="名称，如 Claude / Perplexity"
                  value={newName}
                  onChange={(e) => {
                    setNewName(e.currentTarget.value)
                    setAddError('')
                  }}
                />
                <TextInput
                  size="xs"
                  placeholder="网址，如 https://claude.ai"
                  value={newUrl}
                  onChange={(e) => {
                    setNewUrl(e.currentTarget.value)
                    setAddError('')
                  }}
                  onKeyDown={(e) => {
                    if (e.key === 'Enter') handleAddCustomSite()
                  }}
                />
                {addError && <Text size="xs" c="red">{addError}</Text>}
                <Button size="xs" onClick={handleAddCustomSite}>添加站点</Button>
              </Stack>
            </Popover.Dropdown>
          </Popover>
        </div>

        <div className="web-ai-nav-actions">
          {desktop && (
            <>
              <Tooltip label="后退" position="bottom">
                <button
                  type="button"
                  className="web-ai-icon-btn"
                  disabled={!activeNav.canGoBack}
                  onClick={() => void desktop.webAIGoBack?.(activeProvider.id)}
                  aria-label="后退"
                >
                  <IconArrowLeft size={14} aria-hidden="true" />
                </button>
              </Tooltip>
              <Tooltip label="前进" position="bottom">
                <button
                  type="button"
                  className="web-ai-icon-btn"
                  disabled={!activeNav.canGoForward}
                  onClick={() => void desktop.webAIGoForward?.(activeProvider.id)}
                  aria-label="前进"
                >
                  <IconArrowRight size={14} aria-hidden="true" />
                </button>
              </Tooltip>
              <Tooltip label="回到站点首页" position="bottom">
                <button
                  type="button"
                  className="web-ai-icon-btn"
                  onClick={() => void desktop.navigateWebAI?.(activeProvider.id, activeProvider.url)}
                  aria-label="回到站点首页"
                >
                  <IconHome size={14} aria-hidden="true" />
                </button>
              </Tooltip>
              <Tooltip label="刷新当前页面" position="bottom">
                <button
                  type="button"
                  className="web-ai-icon-btn"
                  onClick={() => setRevision((r) => r + 1)}
                  aria-label="刷新当前页面"
                >
                  <IconRefresh size={14} aria-hidden="true" />
                </button>
              </Tooltip>
              <div className="web-ai-zoom-group" role="group" aria-label="页面缩放">
                <button
                  type="button"
                  className="web-ai-zoom-btn"
                  disabled={activeZoom <= WEB_AI_ZOOM_MIN}
                  onClick={() => updateZoom(activeZoom - WEB_AI_ZOOM_STEP)}
                  aria-label="缩小页面"
                  title="缩小页面（按站点记忆）"
                >
                  <IconMinus size={11} aria-hidden="true" />
                </button>
                <button
                  type="button"
                  className="web-ai-zoom-btn web-ai-zoom-label"
                  onClick={() => updateZoom(1)}
                  aria-label={`当前缩放 ${Math.round(activeZoom * 100)}%，点击重置为 100%`}
                  title="点击重置为 100%（按站点独立记忆）"
                >
                  {Math.round(activeZoom * 100)}%
                </button>
                <button
                  type="button"
                  className="web-ai-zoom-btn"
                  disabled={activeZoom >= WEB_AI_ZOOM_MAX}
                  onClick={() => updateZoom(activeZoom + WEB_AI_ZOOM_STEP)}
                  aria-label="放大页面"
                  title="放大页面（按站点记忆）"
                >
                  <IconPlus size={11} aria-hidden="true" />
                </button>
              </div>
            </>
          )}
          <Tooltip label="在外部浏览器打开" position="bottom">
            <button
              type="button"
              className="web-ai-icon-btn"
              onClick={handleOpenExternal}
              aria-label="在外部浏览器打开"
            >
              <IconExternalLink size={14} aria-hidden="true" />
            </button>
          </Tooltip>
        </div>

        <div className={`web-ai-progress${activeNav.loading ? ' is-loading' : ''}`} aria-hidden="true" />
      </div>

      {nativeError && (
        <div className="web-ai-error-banner" role="alert">
          <span>{nativeError}</span>
          <button
            type="button"
            className="web-ai-icon-btn"
            onClick={() => setNativeError('')}
            aria-label="关闭提示"
          >
            <IconX size={12} />
          </button>
        </div>
      )}

      {/* Embedded WebView Host or Browser Fallback */}
      <div className="web-ai-host" ref={hostRef} data-testid="web-ai-host">
        {desktop ? (
          <div className="web-ai-native-placeholder" aria-live="polite">
            <ProviderMark provider={activeProvider} />
            <span>正在挂载 {activeProvider.name} 原生持久化视图…</span>
            <Text size="xs" c="dimmed">
              划选文本弹出快捷条 · 右键选区/图片一键发往当前或指定会话
            </Text>
          </div>
        ) : (
          <div className="web-ai-browser-fallback">
            <div className="web-ai-fallback-card">
              <div className="web-ai-fallback-head">
                <ProviderMark provider={activeProvider} />
                <div>
                  <h3 className="web-ai-fallback-title">{activeProvider.name}</h3>
                  <Text size="xs" c="dimmed">{activeProvider.url}</Text>
                </div>
              </div>
              <p className="web-ai-fallback-desc">
                由于 {activeProvider.name} 限制浏览器 iframe 嵌入，在桌面端（Astrorder.exe）中会自动启用原生持久化 WebView 直接内嵌；在当前浏览器模式下可新窗口打开，并在下方直接粘贴文本或图片一键塞给左侧干活 Agent。
              </p>
              <Button
                size="xs"
                leftSection={<IconExternalLink size={14} />}
                onClick={handleOpenExternal}
              >
                在新窗口打开 {activeProvider.name}
              </Button>
              <textarea
                className="web-ai-paste-box"
                placeholder={`把 ${activeProvider.name} 的回答文字粘贴在这里，或直接 Ctrl+V 粘贴生成的图片…`}
                value={pasteDraft}
                onChange={(e) => setPasteDraft(e.currentTarget.value)}
                onPaste={handleBrowserPaste}
              />
              {pasteDraft.trim() && (
                <Button
                  size="xs"
                  variant="light"
                  leftSection={<IconShare3 size={14} />}
                  onClick={() => {
                    if (deliverToCurrentAgent({ kind: 'text', text: pasteDraft })) {
                      setPasteDraft('')
                    }
                  }}
                >
                  一键塞给当前干活 Agent
                </Button>
              )}
            </div>
          </div>
        )}
      </div>
    </div>
  )
}
