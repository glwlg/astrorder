import { ActionIcon, Menu, Tooltip } from '@mantine/core'
import { IconBrandTelegram, IconDownload, IconMessageCircle, IconSend, IconSettings } from '@tabler/icons-react'
import { useState, type ReactNode } from 'react'
import {
  navigateToImBridgeSettings,
  shareToChannel,
  useImShareTargets,
  type ImSharePayload,
  type ImShareTarget,
} from '../features/imShare/channelShare'
import './channelShare.css'

function ChannelIcon({ channel, size = 14 }: { channel: string; size?: number }) {
  if (channel === 'telegram') return <IconBrandTelegram size={size} aria-hidden="true" />
  if (channel === 'wechat' || channel === 'dingtalk') return <IconMessageCircle size={size} aria-hidden="true" />
  return <IconSend size={size} aria-hidden="true" />
}

function targetHint(target: ImShareTarget): string | undefined {
  if (target.channel === 'wechat' && !target.context_primed) return '发条消息激活'
  if (target.state === 'connected') return '在线'
  if (target.state === 'auth_expired') return '需重扫'
  return undefined
}

export interface ChannelShareButtonProps {
  getPayload: () => ImSharePayload | null
  ariaLabel?: string
  tooltip?: string
  className?: string
  iconSize?: number
  variant?: 'mantine' | 'native'
  onBeforeOpen?: () => void
}

/**
 * Universal "Send to IM channel" dropdown button (WeChat / DingTalk / Telegram).
 * Automatically hides itself when the im-bridge plugin is disabled.
 */
export function ChannelShareButton({
  getPayload,
  ariaLabel = '发送到微信 / 钉钉 / Telegram',
  tooltip = '发送到微信 / 钉钉 / Telegram',
  className,
  iconSize = 16,
  variant = 'mantine',
  onBeforeOpen,
}: ChannelShareButtonProps) {
  const [opened, setOpened] = useState(false)
  const [sendingChannel, setSendingChannel] = useState<string | null>(null)
  const { enabled, readyTargets, refresh } = useImShareTargets(opened)

  if (!enabled) return null

  const handleSend = async (channel: string) => {
    const payload = getPayload()
    if (!payload) return
    setSendingChannel(channel)
    try {
      await shareToChannel(channel, payload)
    } catch {
      // Notification already shown by shareToChannel
    } finally {
      setSendingChannel(null)
      setOpened(false)
    }
  }

  return (
    <Menu
      opened={opened}
      onChange={(next) => {
        if (next) {
          onBeforeOpen?.()
          void refresh(false)
        }
        setOpened(next)
      }}
      position="bottom-end"
      withinPortal
      shadow="md"
    >
      <Menu.Target>
        {variant === 'native' ? (
          <button
            type="button"
            className={className}
            aria-label={ariaLabel}
            title={tooltip}
            disabled={sendingChannel !== null}
            onClick={(e) => e.stopPropagation()}
          >
            <IconSend size={iconSize} aria-hidden="true" />
          </button>
        ) : (
          <Tooltip label={tooltip}>
            <ActionIcon
              className={className}
              variant="subtle"
              aria-label={ariaLabel}
              loading={sendingChannel !== null}
              onClick={(e) => e.stopPropagation()}
            >
              <IconSend size={iconSize} aria-hidden="true" />
            </ActionIcon>
          </Tooltip>
        )}
      </Menu.Target>
      <Menu.Dropdown onClick={(e) => e.stopPropagation()}>
        <Menu.Label>发送到通道</Menu.Label>
        {readyTargets.length === 0 ? (
          <Menu.Item
            leftSection={<IconSettings size={14} />}
            onClick={() => {
              setOpened(false)
              navigateToImBridgeSettings()
            }}
          >
            去配置微信 / 钉钉 / Telegram…
          </Menu.Item>
        ) : (
          <>
            {readyTargets.map((target) => {
              const hint = targetHint(target)
              return (
                <Menu.Item
                  key={target.channel}
                  leftSection={<span className={`im-share-dot im-share-dot--${target.channel}`} />}
                  rightSection={hint ? <span style={{ fontSize: 11, opacity: 0.65 }}>{hint}</span> : undefined}
                  disabled={sendingChannel !== null}
                  onClick={() => void handleSend(target.channel)}
                >
                  {target.label}
                </Menu.Item>
              )
            })}
            {readyTargets.length > 1 && (
              <>
                <Menu.Divider />
                <Menu.Item
                  leftSection={<span className="im-share-dot im-share-dot--all" />}
                  disabled={sendingChannel !== null}
                  onClick={() => void handleSend('all')}
                >
                  发送到全部已连通道
                </Menu.Item>
              </>
            )}
          </>
        )}
      </Menu.Dropdown>
    </Menu>
  )
}

/**
 * Drop-in Mantine <Menu.Item> entries for existing context menus (e.g. FileTreeViewer).
 */
export function ChannelShareMenuItems({
  payload,
  disabled,
  onDone,
}: {
  payload: ImSharePayload | null
  disabled?: boolean
  onDone?: () => void
}): ReactNode {
  const { enabled, readyTargets } = useImShareTargets(!disabled)
  if (!enabled) return null

  const trigger = (channel: string) => {
    onDone?.()
    if (!payload) return
    void shareToChannel(channel, payload).catch(() => {})
  }

  return (
    <>
      <Menu.Divider />
      <Menu.Label>发送到通道</Menu.Label>
      {readyTargets.length === 0 ? (
        <Menu.Item
          leftSection={<IconSettings size={14} />}
          style={{ whiteSpace: 'nowrap' }}
          onClick={() => {
            onDone?.()
            navigateToImBridgeSettings()
          }}
        >
          去配置微信 / 钉钉 / Telegram…
        </Menu.Item>
      ) : (
        readyTargets.map((target) => (
          <Menu.Item
            key={target.channel}
            leftSection={<ChannelIcon channel={target.channel} size={14} />}
            style={{ whiteSpace: 'nowrap' }}
            disabled={disabled || !payload}
            onClick={() => trigger(target.channel)}
          >
            {target.label}
          </Menu.Item>
        ))
      )}
    </>
  )
}

/**
 * Self-contained bottom action sheet rendered directly inside native <dialog>
 * (e.g. ImageLightbox) so it stays in the browser Top Layer above the modal image.
 */
export function ChannelShareDialogSheet({
  opened,
  title,
  getPayload,
  onDownload,
  onClose,
}: {
  opened: boolean
  title?: string
  getPayload: () => ImSharePayload | null
  onDownload?: () => void
  onClose: () => void
}) {
  const [sendingChannel, setSendingChannel] = useState<string | null>(null)
  const { enabled, readyTargets } = useImShareTargets(opened)

  if (!opened || !enabled) return null

  const handleSend = async (channel: string) => {
    const payload = getPayload()
    if (!payload) return
    setSendingChannel(channel)
    try {
      await shareToChannel(channel, payload)
      onClose()
    } catch {
      // Error toast already displayed by shareToChannel
    } finally {
      setSendingChannel(null)
    }
  }

  return (
    <div
      className="im-share-sheet-backdrop"
      role="presentation"
      onPointerDown={(e) => e.stopPropagation()}
      onClick={(e) => {
        if (e.target === e.currentTarget) onClose()
      }}
    >
      <div className="im-share-sheet" role="menu" aria-label="发送到消息通道">
        <div className="im-share-sheet-head">
          <span className="im-share-sheet-title">{title || '发送到消息通道'}</span>
        </div>
        <div className="im-share-sheet-list">
          {readyTargets.length === 0 ? (
            <button
              type="button"
              role="menuitem"
              className="im-share-sheet-btn"
              onClick={() => {
                onClose()
                navigateToImBridgeSettings()
              }}
            >
              <span className="im-share-sheet-btn-main">
                <IconSettings size={17} aria-hidden="true" />
                <span>去配置微信 / 钉钉 / Telegram 通道…</span>
              </span>
            </button>
          ) : (
            <>
              {readyTargets.map((target) => {
                const hint = sendingChannel === target.channel ? '发送中…' : targetHint(target)
                return (
                  <button
                    key={target.channel}
                    type="button"
                    role="menuitem"
                    className="im-share-sheet-btn"
                    disabled={sendingChannel !== null}
                    onClick={() => void handleSend(target.channel)}
                  >
                    <span className="im-share-sheet-btn-main">
                      <span className={`im-share-dot im-share-dot--${target.channel}`} />
                      <span>{target.label}</span>
                    </span>
                    {hint && <span className="im-share-sheet-hint">{hint}</span>}
                  </button>
                )
              })}
              {readyTargets.length > 1 && (
                <button
                  type="button"
                  role="menuitem"
                  className="im-share-sheet-btn"
                  disabled={sendingChannel !== null}
                  onClick={() => void handleSend('all')}
                >
                  <span className="im-share-sheet-btn-main">
                    <span className="im-share-dot im-share-dot--all" />
                    <span>发送到全部已连通道</span>
                  </span>
                </button>
              )}
            </>
          )}

          {onDownload && (
            <>
              <div className="im-share-sheet-divider" />
              <button
                type="button"
                role="menuitem"
                className="im-share-sheet-btn"
                onClick={() => {
                  onClose()
                  onDownload()
                }}
              >
                <span className="im-share-sheet-btn-main">
                  <IconDownload size={17} aria-hidden="true" />
                  <span>保存到本地</span>
                </span>
              </button>
            </>
          )}
        </div>
        <button type="button" className="im-share-sheet-cancel" onClick={onClose}>
          取消
        </button>
      </div>
    </div>
  )
}
