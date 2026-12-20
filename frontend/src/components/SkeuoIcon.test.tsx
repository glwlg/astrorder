import { existsSync, readdirSync, readFileSync } from 'node:fs'
import path from 'node:path'
import { cleanup, render } from '@testing-library/react'
import { afterEach, describe, expect, it } from 'vitest'
import { SKEUO_ICON_NAMES, SkeuoIcon, skeuoIconSrc } from './SkeuoIcon'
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

function parseWebpHeader(filePath: string): { width: number; height: number; alpha: boolean } {
  const buf = readFileSync(filePath)
  if (buf.subarray(0, 4).toString('ascii') !== 'RIFF' || buf.subarray(8, 12).toString('ascii') !== 'WEBP') {
    throw new Error(`${filePath}: not a RIFF/WEBP file`)
  }
  const chunk = buf.subarray(12, 16).toString('ascii')
  if (chunk === 'VP8X') {
    const flags = buf[20]
    const alpha = Boolean(flags & 0x10)
    const width = 1 + (buf[24] | (buf[25] << 8) | (buf[26] << 16))
    const height = 1 + (buf[27] | (buf[28] << 8) | (buf[29] << 16))
    return { width, height, alpha }
  }
  if (chunk === 'VP8L') {
    const bits = buf.readUInt32LE(21)
    const width = (bits & 0x3fff) + 1
    const height = ((bits >> 14) & 0x3fff) + 1
    const alpha = Boolean((bits >> 28) & 1)
    return { width, height, alpha }
  }
  throw new Error(`${filePath}: unsupported or non-alpha WebP chunk ${chunk}`)
}

afterEach(() => {
  cleanup()
})

describe('SkeuoIcon', () => {
  it('maintains bijective parity between SKEUO_ICON_NAMES and 128x128 RGBA WebP assets in public/ui-icons', () => {
    const publicDir = path.resolve(__dirname, '../../public/ui-icons')
    const diskNames = readdirSync(publicDir)
      .filter((f) => f.endsWith('.webp'))
      .map((f) => f.slice(0, -5))
      .sort()
    const declaredNames = [...SKEUO_ICON_NAMES].sort()

    expect(diskNames).toEqual(declaredNames)

    for (const name of SKEUO_ICON_NAMES) {
      const filePath = path.join(publicDir, `${name}.webp`)
      expect(existsSync(filePath), `${name}.webp missing`).toBe(true)
      expect(skeuoIconSrc(name)).toBe(`/ui-icons/${name}.webp`)
      const meta = parseWebpHeader(filePath)
      expect(meta, `${name}.webp must be 128x128 RGBA WebP`).toEqual({
        width: 128,
        height: 128,
        alpha: true,
      })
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
