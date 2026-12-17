import { useEffect, useLayoutEffect, useRef, useState, type CSSProperties } from 'react'
import { createPortal } from 'react-dom'
import { IconArrowLeft, IconQuote, IconShare2, IconTextSize } from '@tabler/icons-react'
import { ChannelBridgeIcon, CopyDocsIcon, GearSixIcon } from '../../components/workbenchIcons'
import { isIOSNativeShell, shareViaIOS, triggerIOSHaptic } from '../../domain/iosBridge'
import {
  navigateToImBridgeSettings,
  shareToChannel,
  useImShareTargets,
} from '../imShare/channelShare'
import type { MessageActionAnchor } from './MobileTranscript'
import './mobileMessageMenu.css'

export function MobileMessageMenu({ anchor, onClose, onCopy, onQuote }: { anchor: MessageActionAnchor; onClose: () => void; onCopy: () => void; onQuote: () => void }) {
  const menu = useRef<HTMLDivElement>(null)
  const [position, setPosition] = useState<{ left: number; top: number; arrow: number; below: boolean } | null>(null)
  const [pickingChannel, setPickingChannel] = useState(false)
  const { enabled: imShareEnabled, readyTargets } = useImShareTargets(Boolean(anchor.share))

  useEffect(() => {
    setPickingChannel(false)
  }, [anchor])

  const showShare = imShareEnabled && Boolean(anchor.share)
  const isMediaShare = Boolean(anchor.share && anchor.share.kind !== 'text')
  const showNativeIOSShare = isIOSNativeShell() && Boolean((anchor.text || '').trim())

  useLayoutEffect(() => {
    const update = () => {
      const viewport = window.visualViewport
      const leftEdge = (viewport?.offsetLeft || 0) + 12
      const topEdge = (viewport?.offsetTop || 0) + 12
      const width = viewport?.width || window.innerWidth
      const height = menu.current?.offsetHeight || 64
      const menuWidth = menu.current?.offsetWidth || 260
      const left = Math.max(leftEdge, Math.min(anchor.x - menuWidth / 2, leftEdge + width - menuWidth - 12))
      const below = anchor.y - height - 14 < topEdge
      const top = below ? anchor.y + 14 : anchor.y - height - 14
      setPosition({ left, top: Math.max(topEdge, Math.min(top, topEdge + (viewport?.height || window.innerHeight) - height - 12)), arrow: Math.max(14, Math.min(menuWidth - 14, anchor.x - left)), below })
    }
    update()
    window.addEventListener('resize', update)
    window.visualViewport?.addEventListener('resize', update)
    return () => { window.removeEventListener('resize', update); window.visualViewport?.removeEventListener('resize', update) }
  }, [anchor, pickingChannel, readyTargets.length, showNativeIOSShare, showShare])

  useEffect(() => {
    const outside = (event: PointerEvent) => { if (!menu.current?.contains(event.target as Node)) onClose() }
    const scroll = () => onClose()
    const escape = (event: KeyboardEvent) => {
      if (event.key !== 'Escape') return
      event.preventDefault()
      event.stopPropagation()
      onClose()
      anchor.element.focus({ preventScroll: true })
    }
    document.addEventListener('pointerdown', outside, true)
    document.addEventListener('scroll', scroll, true)
    document.addEventListener('keydown', escape, true)
    menu.current?.querySelector<HTMLButtonElement>('button')?.focus({ preventScroll: true })
    return () => {
      document.removeEventListener('pointerdown', outside, true)
      document.removeEventListener('scroll', scroll, true)
      document.removeEventListener('keydown', escape, true)
    }
  }, [anchor.element, onClose])

  const select = () => {
    if (anchor.selectText) { anchor.selectText(); onClose(); return }
    const bubble = anchor.element.querySelector('.m-bubble')
    if (bubble) { const range = document.createRange(); range.selectNodeContents(bubble); const selection = window.getSelection(); selection?.removeAllRanges(); selection?.addRange(range) }
    onClose()
  }

  const sendDirect = (channel: string) => {
    const payload = anchor.share
    onClose()
    if (!payload) return
    void shareToChannel(channel, payload).catch(() => {})
  }

  const shareNativeIOS = () => {
    const text = (anchor.text || '').trim()
    triggerIOSHaptic('selection')
    onClose()
    if (!text) return
    void shareViaIOS({ title: '星序消息', text })
  }

  const renderShareTrigger = () => {
    if (!showShare) return null
    if (readyTargets.length === 1) {
      const only = readyTargets[0]
      return (
        <button role="menuitem" className="is-share-accent" onClick={() => sendDirect(only.channel)}>
          <ChannelBridgeIcon size={19} />
          <span>{only.label}</span>
        </button>
      )
    }
    return (
      <button role="menuitem" className="is-share-accent" onClick={() => setPickingChannel(true)}>
        <ChannelBridgeIcon size={19} />
        <span>{anchor.shareLabel || '转发'}</span>
      </button>
    )
  }

  return createPortal(
    <div
      ref={menu}
      role="menu"
      aria-label="消息操作"
      className="m-message-popover"
      data-placement={position?.below ? 'below' : 'above'}
      style={{
        left: position?.left,
        top: position?.top,
        visibility: position ? 'visible' : 'hidden',
      } as CSSProperties}
      onKeyDown={event => {
        if (event.key === 'Escape') { event.preventDefault(); onClose(); anchor.element.focus({ preventScroll: true }) }
        if (event.key === 'Tab') onClose()
        if (['ArrowLeft', 'ArrowRight', 'ArrowUp', 'ArrowDown'].includes(event.key)) {
          event.preventDefault()
          const buttons = Array.from(menu.current?.querySelectorAll('button') || [])
          const index = buttons.indexOf(document.activeElement as HTMLButtonElement)
          buttons[(index + (event.key === 'ArrowLeft' || event.key === 'ArrowUp' ? -1 : 1) + buttons.length) % buttons.length]?.focus()
        }
      }}
    >
      {pickingChannel ? (
        <>
          <button role="menuitem" onClick={() => setPickingChannel(false)}>
            <IconArrowLeft size={18} /><span>返回</span>
          </button>
          {readyTargets.length === 0 ? (
            <button role="menuitem" onClick={() => { onClose(); navigateToImBridgeSettings() }}>
              <GearSixIcon size={19} /><span>配置通道</span>
            </button>
          ) : (
            readyTargets.map((target) => (
              <button key={target.channel} role="menuitem" className="is-share-accent" onClick={() => sendDirect(target.channel)}>
                <ChannelBridgeIcon size={19} /><span>{target.label}</span>
              </button>
            ))
          )}
        </>
      ) : (
        <>
          {isMediaShare && renderShareTrigger()}
          <button role="menuitem" onClick={() => { onCopy(); onClose() }}><CopyDocsIcon size={19} /><span>复制</span></button>
          <button role="menuitem" onClick={select}><IconTextSize size={18} /><span>选择</span></button>
          <button role="menuitem" onClick={() => { onQuote(); onClose() }}><IconQuote size={18} /><span>引用</span></button>
          {showNativeIOSShare && (
            <button role="menuitem" onClick={shareNativeIOS}><IconShare2 size={18} /><span>系统分享</span></button>
          )}
          {!isMediaShare && renderShareTrigger()}
        </>
      )}
    </div>,
    document.body
  )
}
