import { notifications } from '@mantine/notifications'

export interface QuoteToComposerDetail {
  agentId?: string
  sessionId?: string
  text?: string
  files?: File[]
}

export interface SendToComposerDetail {
  agentId?: string
  sessionId?: string
  text: string
}

export interface ComposerDispatchOptions {
  /** Show an error toast when no active composer accepts the event. Defaults to true. */
  notifyOnFailure?: boolean
  failureMessage?: string
}

const COMPOSER_BROADCAST_CHANNEL = 'astrorder:composer'

interface CrossWindowComposerMessage {
  type: 'quote' | 'send'
  detail: {
    agentId?: string
    sessionId?: string
    text: string
  }
}

function isPopoutWindowContext(): boolean {
  return typeof window !== 'undefined' && window.location?.pathname === '/popout'
}

function broadcastCrossWindowComposerEvent(
  type: 'quote' | 'send',
  detail: { agentId?: string; sessionId?: string; text?: string },
): boolean {
  if (!detail.text || typeof BroadcastChannel === 'undefined') return false
  try {
    const channel = new BroadcastChannel(COMPOSER_BROADCAST_CHANNEL)
    const message: CrossWindowComposerMessage = {
      type,
      detail: {
        agentId: detail.agentId,
        sessionId: detail.sessionId,
        text: detail.text,
      },
    }
    channel.postMessage(message)
    channel.close()
    return true
  } catch {
    return false
  }
}

export function subscribeCrossWindowComposerEvents(): () => void {
  if (typeof window === 'undefined' || typeof BroadcastChannel === 'undefined') {
    return () => {}
  }
  let channel: BroadcastChannel
  try {
    channel = new BroadcastChannel(COMPOSER_BROADCAST_CHANNEL)
  } catch {
    return () => {}
  }
  const onMessage = (ev: MessageEvent<CrossWindowComposerMessage>) => {
    const data = ev.data
    if (!data || !data.detail?.text) return
    if (data.type === 'quote') {
      window.dispatchEvent(
        new CustomEvent<QuoteToComposerDetail>('astrorder:quote-to-composer', {
          cancelable: true,
          detail: data.detail,
        }),
      )
    } else if (data.type === 'send') {
      window.dispatchEvent(
        new CustomEvent<SendToComposerDetail>('astrorder:send-to-composer', {
          cancelable: true,
          detail: data.detail,
        }),
      )
    }
  }
  channel.addEventListener('message', onMessage)
  return () => {
    channel.removeEventListener('message', onMessage)
    channel.close()
  }
}

/**
 * Dispatches content to the active session's composer without showing a redundant
 * success toast (the composer immediately displays and focuses the inserted text).
 * Only notifies the user with an error toast when no matching composer handled it.
 */
export function dispatchQuoteToComposer(
  detail: QuoteToComposerDetail,
  options: ComposerDispatchOptions = {},
): boolean {
  if (typeof window === 'undefined') return false
  const hasText = Boolean(detail.text)
  const hasFiles = Array.isArray(detail.files) && detail.files.length > 0
  if (!hasText && !hasFiles) return false

  const event = new CustomEvent<QuoteToComposerDetail>('astrorder:quote-to-composer', {
    cancelable: true,
    detail,
  })
  window.dispatchEvent(event)
  if (event.defaultPrevented) return true

  if (isPopoutWindowContext() && hasText && broadcastCrossWindowComposerEvent('quote', detail)) {
    notifications.show({
      color: 'teal',
      message: '已引用到主窗口输入框',
    })
    return true
  }

  if (options.notifyOnFailure !== false) {
    notifications.show({
      color: 'red',
      message: options.failureMessage ?? '当前会话输入框不可用，无法填入内容',
    })
  }
  return false
}

/**
 * Dispatches a direct-send request to the active session's composer.
 * Only notifies the user with an error toast when no matching composer handled it.
 */
export function dispatchSendToComposer(
  detail: SendToComposerDetail,
  options: ComposerDispatchOptions = {},
): boolean {
  if (typeof window === 'undefined' || !detail.text) return false

  const event = new CustomEvent<SendToComposerDetail>('astrorder:send-to-composer', {
    cancelable: true,
    detail,
  })
  window.dispatchEvent(event)
  if (event.defaultPrevented) return true

  if (isPopoutWindowContext() && broadcastCrossWindowComposerEvent('send', detail)) {
    notifications.show({
      color: 'teal',
      message: '已发送到主窗口会话',
    })
    return true
  }

  if (options.notifyOnFailure !== false) {
    notifications.show({
      color: 'red',
      message: options.failureMessage ?? '当前会话输入框不可用，无法发送内容',
    })
  }
  return false
}
