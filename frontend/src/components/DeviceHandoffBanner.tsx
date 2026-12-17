import { IconDeviceLaptop, IconDeviceMobile, IconX } from '@tabler/icons-react'
import { useNavigate } from 'react-router-dom'
import {
  dismissDeviceHandoff,
  useDeviceHandoffCandidate,
  type ActiveDeviceViewer,
} from '../domain/deviceHandoff'
import { triggerIOSHaptic } from '../domain/iosBridge'
import { scopeKey } from '../domain/semantics'
import { useAstrorderStore } from '../state/store'

export interface DeviceHandoffBannerProps {
  surface: 'mobile' | 'desktop'
  currentAgentId?: string | null
  currentSessionId?: string | null
  onJump?: (viewer: ActiveDeviceViewer) => void
}

export function DeviceHandoffBanner({
  surface,
  currentAgentId,
  currentSessionId,
  onJump,
}: DeviceHandoffBannerProps) {
  const navigate = useNavigate()
  const candidate = useDeviceHandoffCandidate(currentAgentId, currentSessionId)
  const sessions = useAstrorderStore((s) => s.sessions)

  if (!candidate) return null

  const storeSession = sessions[scopeKey(candidate.agent_id, candidate.session_id)]
  const title = candidate.session_title?.trim() || storeSession?.title?.trim() || candidate.session_id.slice(0, 12)
  const isFromMobile = /iPhone|手机|移动/i.test(candidate.device_label)

  const handleJump = () => {
    triggerIOSHaptic('selection')
    dismissDeviceHandoff(candidate)
    if (onJump) {
      onJump(candidate)
      return
    }
    const prefix = surface === 'mobile' ? '/mobile/chat' : '/chat'
    navigate(`${prefix}/${encodeURIComponent(candidate.session_id)}?agent_id=${encodeURIComponent(candidate.agent_id)}`)
  }

  if (surface === 'mobile') {
    return (
      <div className="m-handoff-banner" role="region" aria-label="跨设备接力">
        <button type="button" className="m-handoff-jump" onClick={handleJump}>
          {isFromMobile ? <IconDeviceMobile size={16} aria-hidden="true" /> : <IconDeviceLaptop size={16} aria-hidden="true" />}
          <span className="m-handoff-copy">
            <strong>接力</strong> · 继续「{candidate.device_label}」正在看的《{title}》
          </span>
        </button>
        <button
          type="button"
          className="m-handoff-dismiss"
          aria-label="忽略跨设备接力"
          onClick={() => dismissDeviceHandoff(candidate)}
        >
          <IconX size={15} />
        </button>
      </div>
    )
  }

  return (
    <div
      role="region"
      aria-label="跨设备接力"
      style={{
        position: 'fixed',
        right: 20,
        bottom: 20,
        zIndex: 220,
        display: 'flex',
        alignItems: 'center',
        gap: 8,
        maxWidth: 'min(420px, calc(100vw - 40px))',
        padding: '8px 12px',
        borderRadius: 999,
        background: 'var(--astr-surface, #ffffff)',
        border: '1px solid var(--astr-border, #e4e4e7)',
        boxShadow: '0 10px 28px rgba(15, 23, 42, 0.16)',
        fontSize: 12.5,
      }}
    >
      <button
        type="button"
        onClick={handleJump}
        style={{
          display: 'inline-flex',
          alignItems: 'center',
          gap: 7,
          border: 0,
          background: 'transparent',
          color: 'var(--astr-text, #18181b)',
          cursor: 'pointer',
          padding: 0,
          minWidth: 0,
          textAlign: 'left',
        }}
      >
        <span
          style={{
            display: 'inline-flex',
            alignItems: 'center',
            justifyContent: 'center',
            width: 24,
            height: 24,
            borderRadius: 999,
            background: 'var(--astr-accent-soft, #ede9fe)',
            color: 'var(--astr-accent, #7540bd)',
            flexShrink: 0,
          }}
        >
          {isFromMobile ? <IconDeviceMobile size={14} /> : <IconDeviceLaptop size={14} />}
        </span>
        <span style={{ overflow: 'hidden', textOverflow: 'ellipsis', whiteSpace: 'nowrap' }}>
          <strong>接力</strong> · 继续「{candidate.device_label}」刚看的《{title}》
        </span>
      </button>
      <button
        type="button"
        aria-label="忽略跨设备接力"
        onClick={() => dismissDeviceHandoff(candidate)}
        style={{
          border: 0,
          background: 'transparent',
          color: 'var(--astr-muted, #71717a)',
          cursor: 'pointer',
          padding: 2,
          display: 'inline-flex',
          flexShrink: 0,
        }}
      >
        <IconX size={14} />
      </button>
    </div>
  )
}
