import { readFileSync } from 'node:fs'
import path from 'node:path'
import { describe, expect, it } from 'vitest'

const srcDir = path.resolve(import.meta.dirname)
const readCss = (rel: string) => readFileSync(path.join(srcDir, rel), 'utf8')

describe('Desktop optical centering and viewport-centered dynamic island CSS contracts', () => {
  it('pins the AttentionIsland to the physical viewport center (left: 50%) using 100dvw', () => {
    const css = readCss('components/attentionIsland.css')
    const baseBlock = css.slice(css.indexOf('.attention-island {'), css.indexOf('.attention-island.is-standalone'))
    expect(baseBlock).toContain('left: 50%;')
    expect(baseBlock).not.toContain('--astr-shell-rail-width')
    expect(baseBlock).toContain('100dvw')
    expect(baseBlock).not.toContain('100vw')
  })

  it('optically centers single-column desktop chat elements and disables offset when sidecar or sidechat is active', () => {
    const css = readCss('brightWorkbench.css')
    expect(css).toContain('container: chat-page / inline-size;')
    expect(css).toContain('.chat-column { --astr-reading-width: 1280px;')
    expect(css).toContain('.chat-layout:not(.has-details) > .chat-column:not(.sidechat-viewer) { --astr-column-optical-rail: var(--astr-optical-rail-width, 0px); }')
    expect(css).toContain('--astr-optical-pad: clamp(0px, calc(100cqi - var(--astr-reading-width, 1280px) - 96px), var(--astr-column-optical-rail, 0px));')
    expect(css).toContain('padding-inline-end: var(--astr-optical-pad, 0px);')
    expect(css).toContain('left: calc(50% - var(--astr-optical-shift, 0px));')
    expect(css).toContain('right: max(28px, calc((100% - var(--astr-reading-width)) / 2 + 24px + var(--astr-optical-shift, 0px)));')
    expect(css).toContain('.astrorder-shell { --astr-optical-rail-width: var(--astr-shell-rail-width, 352px); }')
    expect(css).toContain('.astrorder-shell:not(.is-sidebar-resizing)')
  })

  it('optically centers welcome deck, office home stage, and single-column group chat', () => {
    const welcomeCss = readCss('features/chat/welcomeDeck.css')
    expect(welcomeCss).toContain('.chat-page > .welcome-workspace-stage')
    expect(welcomeCss).toContain('--astr-welcome-optical-pad: clamp(0px, calc(100cqi - 740px - 80px), var(--astr-optical-rail-width, 0px));')
    expect(welcomeCss).toContain('padding-inline-end: calc(20px + var(--astr-welcome-optical-pad));')
    expect(welcomeCss).toContain('calc(50% - var(--astr-welcome-optical-pad, 0px) / 2) 18%')

    const officeCss = readCss('features/office/officeStudio.css')
    expect(officeCss).toContain('.chat-page > .office-home-stage')
    expect(officeCss).toContain('--astr-office-optical-pad: clamp(0px, calc(100cqi - 1040px - 96px), var(--astr-optical-rail-width, 0px));')

    const groupCss = readCss('features/chat/groupChat.css')
    expect(groupCss).toContain('--group-reading-width: 1280px;')
    expect(groupCss).toContain('.chat-layout.group-chat-layout.has-group-sidecar .bot-group-chat-page')
    expect(groupCss).toContain('--astr-group-optical-pad: clamp(0px, calc(100cqi - var(--group-reading-width, 1280px) - 96px), var(--astr-group-optical-rail, 0px));')
    expect(groupCss).toContain('inset-inline-start: calc(50% - var(--astr-group-optical-pad) / 2);')
  })
})
