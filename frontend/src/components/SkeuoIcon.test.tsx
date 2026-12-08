import { existsSync } from 'node:fs'
import path from 'node:path'
import { cleanup, render } from '@testing-library/react'
import { afterEach, describe, expect, it } from 'vitest'
import { SkeuoIcon, type SkeuoIconName } from './SkeuoIcon'
import {
  ApprovalAutoIcon,
  ApprovalFullIcon,
  ApprovalStrictIcon,
  ChannelBridgeIcon,
  ChatCircleDotsIcon,
  DraftShelfIcon,
  MultiReviewIcon,
  SidebarSimpleIcon,
  WebSentinelIcon,
  XshellBridgeIcon,
} from './workbenchIcons'

const ALL_ICONS: SkeuoIconName[] = [
  'chat', 'bot', 'inbox', 'groups', 'monitor', 'analytics', 'accounts', 'backups',
  'digest', 'meetings', 'compute', 'channels', 'web-sentinel', 'learning', 'sidebar-collapse', 'sidebar-expand',
  'theme-sun', 'theme-moon', 'settings', 'draft-shelf', 'draft-shelf-filled', 'multi-review', 'approval-auto',
  'approval-strict', 'approval-full', 'search', 'history', 'folder', 'terminal',
  'browser', 'database', 'brain', 'blackboard', 'git-branch', 'graph', 'sliders',
  'plugins', 'keyboard', 'lightning', 'globe', 'plug', 'heartbeat', 'desktop',
  'bell', 'bell-slash', 'info', 'home', 'sparkle',
  'play', 'stop', 'clock', 'tasks', 'edit', 'copy', 'handoff', 'trash',
  'refresh', 'pin', 'target', 'briefcase', 'xshell-bridge', 'noosphere',
  'star-person', 'star-project', 'star-org', 'star-asset',
]

afterEach(() => {
  cleanup()
})

describe('SkeuoIcon', () => {
  it('ships every 3D glass WebP asset under public/ui-icons', () => {
    const publicDir = path.resolve(__dirname, '../../public/ui-icons')
    for (const name of ALL_ICONS) {
      expect(existsSync(path.join(publicDir, `${name}.webp`)), `${name}.webp missing`).toBe(true)
    }
  })

  it('renders crisp img elements with size, active weight, and mirrored support', () => {
    const { container } = render(
      <>
        <ChatCircleDotsIcon size={24} weight="duotone" />
        <SidebarSimpleIcon size={22} mirrored />
        <DraftShelfIcon size={20} />
        <MultiReviewIcon size={20} />
        <ApprovalStrictIcon size={19} />
        <ApprovalAutoIcon size={19} />
        <ApprovalFullIcon size={19} />
        <ChannelBridgeIcon size={22} />
        <WebSentinelIcon size={22} />
        <XshellBridgeIcon size={20} />
      </>,
    )
    const imgs = Array.from(container.querySelectorAll('img.astr-skeuo-icon'))
    expect(imgs).toHaveLength(10)
    expect(imgs[0]).toHaveAttribute('src', '/ui-icons/chat.webp')
    expect(imgs[0]).toHaveAttribute('data-active-weight', 'true')
    expect(imgs[0]).toHaveAttribute('decoding', 'async')
    expect(imgs[1]).toHaveAttribute('src', '/ui-icons/sidebar-collapse.webp')
    expect(imgs[1]).toHaveStyle({ transform: 'scaleX(-1)' })
    expect(imgs[2]).toHaveAttribute('src', '/ui-icons/draft-shelf.webp')
    expect(imgs[3]).toHaveAttribute('src', '/ui-icons/multi-review.webp')
    expect(imgs[4]).toHaveAttribute('src', '/ui-icons/approval-strict.webp')
    expect(imgs[5]).toHaveAttribute('src', '/ui-icons/approval-auto.webp')
    expect(imgs[6]).toHaveAttribute('src', '/ui-icons/approval-full.webp')
    expect(imgs[7]).toHaveAttribute('src', '/ui-icons/channels.webp')
    expect(imgs[8]).toHaveAttribute('src', '/ui-icons/web-sentinel.webp')
    expect(imgs[9]).toHaveAttribute('src', '/ui-icons/xshell-bridge.webp')
  })

  it('supports direct SkeuoIcon rendering with accessible label when provided', () => {
    const { getByRole } = render(<SkeuoIcon name="compute" size={24} aria-label="算力" />)
    const img = getByRole('img', { name: '算力' })
    expect(img).toHaveAttribute('src', '/ui-icons/compute.webp')
    expect(img).not.toHaveAttribute('aria-hidden')
  })
})
