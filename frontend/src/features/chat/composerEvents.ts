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

  if (options.notifyOnFailure !== false) {
    notifications.show({
      color: 'red',
      message: options.failureMessage ?? '当前会话输入框不可用，无法发送内容',
    })
  }
  return false
}
