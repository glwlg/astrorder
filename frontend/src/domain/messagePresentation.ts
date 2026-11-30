import type { Message } from './types'

const normalizedMessageCache = new WeakMap<Message, Message>()

/** Older Codex projections stored native item types in the display kind. */
export function normalizeMessagePresentation(message: Message): Message {
  const kind = String(message.kind)
  if (kind !== 'reasoning' && kind !== 'agentMessage' && kind !== 'plan' && kind !== 'userMessage') {
    return message
  }
  const cached = normalizedMessageCache.get(message)
  if (cached) return cached
  const normalized: Message =
    kind === 'reasoning'
      ? { ...message, role: 'assistant', kind: 'thinking' }
      : kind === 'userMessage'
        ? { ...message, role: 'user', kind: 'message' }
        : { ...message, role: 'assistant', kind: 'message' }
  normalizedMessageCache.set(message, normalized)
  return normalized
}

export function isMessageActivity(message: Message | null): boolean {
  return Boolean(message && (message.kind === 'thinking' || message.kind === 'tool' || message.role === 'tool'))
}

export function hasMessageContent(message: Message): boolean {
  return Boolean(message.text.trim() || message.attachments.length || message.tool || message.delivery === 'async' && message.questions?.length)
}
