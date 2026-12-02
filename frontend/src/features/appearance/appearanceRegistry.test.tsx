import { MantineProvider } from '@mantine/core'
import { act, fireEvent, render, screen } from '@testing-library/react'
import { afterEach, describe, expect, it } from 'vitest'
import { SkeuoIcon } from '../../components/SkeuoIcon'
import { createScopedPluginContext } from '../extensions/pluginSdk'
import {
  appearanceRegistry,
  DEFAULT_ICON_PACK_ID,
  DEFAULT_SKIN_ID,
} from './appearanceRegistry'
import { registerBuiltinAppearancePlugins } from './builtinAppearancePlugins'
import { AppearanceSettingsPage } from './AppearanceSettingsPage'

describe('Pluggable Skin & Icon-Pack System', () => {
  afterEach(() => {
    localStorage.clear()
    appearanceRegistry.setActiveSkin(DEFAULT_SKIN_ID, { persistLocal: false })
    appearanceRegistry.setActiveIconPack(DEFAULT_ICON_PACK_ID, { persistLocal: false })
  })

  it('registers built-in Braun ET66 defaults and allows swapping skin and icon pack independently', () => {
    registerBuiltinAppearancePlugins()

    const { container } = render(
      <MantineProvider>
        <SkeuoIcon name="chat" size={20} />
      </MantineProvider>,
    )

    // Default: Braun ET66 skin + Braun ET66 3D WebP icon pack
    expect(document.documentElement.getAttribute('data-astr-skin')).toBe('braun-et66')
    expect(document.documentElement.getAttribute('data-astr-icon-pack')).toBe('braun-et66')
    expect(container.querySelector('img[data-skeuo-icon="chat"]')?.getAttribute('src')).toBe('/ui-icons/chat.webp')

    // Swap ONLY skin -> icons stay Braun ET66 WebP
    act(() => {
      appearanceRegistry.setActiveSkin('swiss-clean')
    })
    expect(document.documentElement.getAttribute('data-astr-skin')).toBe('swiss-clean')
    expect(document.documentElement.getAttribute('data-astr-icon-pack')).toBe('braun-et66')
    expect(container.querySelector('img[data-skeuo-icon="chat"]')?.getAttribute('src')).toBe('/ui-icons/chat.webp')

    // Swap ONLY icon pack -> skin stays swiss-clean, icons switch to crisp vector SVG
    act(() => {
      appearanceRegistry.setActiveIconPack('minimal-line')
    })
    expect(document.documentElement.getAttribute('data-astr-skin')).toBe('swiss-clean')
    expect(document.documentElement.getAttribute('data-astr-icon-pack')).toBe('minimal-line')
    expect(document.documentElement.getAttribute('data-astr-icon-style')).toBe('vector')
    expect(container.querySelector('img[data-skeuo-icon="chat"]')).toBeNull()
    expect(container.querySelector('.astr-vector-icon[data-skeuo-icon="chat"] svg')).not.toBeNull()
  })

  it('supports external ESM plugin skin/icon registration, scoped tokens, partial icon fallback, and clean dispose fallback', () => {
    registerBuiltinAppearancePlugins()

    const ctx = createScopedPluginContext({
      id: 'acme-retro-theme',
      version: '1.0.0',
      category: 'appearance',
      source: 'external',
      esm_base_url: '/api/v1/ext/acme-retro-theme/_esm',
      content_digest: 'abc123',
    })

    const skinDisp = ctx.registerSkin({
      id: 'acme-retro',
      name: '复古纸感皮肤',
      tokens: {
        light: { '--astr-surface': '#fffaf0' },
        dark: { '--astr-surface': '#191612' },
      },
      stylesheets: [ctx.api.resolveAssetUrl('ui/retro.css')],
    })

    const iconDisp = ctx.registerIconPack({
      id: 'acme-pixel-icons',
      name: '像素图标包',
      icons: {
        chat: ctx.api.resolveAssetUrl('assets/chat.png'),
      },
    })

    const { container } = render(
      <MantineProvider>
        <div>
          <SkeuoIcon name="chat" size={20} />
          <SkeuoIcon name="settings" size={20} />
        </div>
      </MantineProvider>,
    )

    act(() => {
      appearanceRegistry.setActiveSkin('acme-retro')
    })
    expect(document.documentElement.getAttribute('data-astr-skin')).toBe('acme-retro')
    expect(document.getElementById('astrorder-active-skin-tokens')?.textContent).toContain('--astr-surface: #fffaf0;')
    expect(
      document.head.querySelector('link[data-astrorder-active-skin-css]')?.getAttribute('href'),
    ).toBe('/api/v1/ext/acme-retro-theme/_esm/ui/retro.css?v=abc123')

    act(() => {
      appearanceRegistry.setActiveIconPack('acme-pixel-icons')
    })
    // Overridden icon uses external ESM asset; unspecified icon gracefully falls back to built-in Braun WebP
    expect(container.querySelector('img[data-skeuo-icon="chat"]')?.getAttribute('src')).toBe(
      '/api/v1/ext/acme-retro-theme/_esm/assets/chat.png?v=abc123',
    )
    expect(container.querySelector('img[data-skeuo-icon="settings"]')?.getAttribute('src')).toBe(
      '/ui-icons/settings.webp',
    )

    // Unloading the plugin cleanly removes injected skin CSS and falls back to built-in braun-et66
    act(() => {
      skinDisp.dispose()
      iconDisp.dispose()
    })
    expect(document.documentElement.getAttribute('data-astr-skin')).toBe('braun-et66')
    expect(document.head.querySelector('link[data-astrorder-active-skin-css]')).toBeNull()
    expect(container.querySelector('img[data-skeuo-icon="chat"]')?.getAttribute('src')).toBe('/ui-icons/chat.webp')
  })

  it('renders independent Skin and Icon Pack pickers inside AppearanceSettingsPage', () => {
    render(
      <MantineProvider>
        <AppearanceSettingsPage embedded />
      </MantineProvider>,
    )

    const swissSkinBtn = screen.getByRole('button', { name: /应用界面皮肤 瑞士清雅/ })
    const minimalIconBtn = screen.getByRole('button', { name: /应用图标包 极简线性矢量/ })

    fireEvent.click(swissSkinBtn)
    expect(document.documentElement.getAttribute('data-astr-skin')).toBe('swiss-clean')
    expect(document.documentElement.getAttribute('data-astr-icon-pack')).toBe('braun-et66')

    fireEvent.click(minimalIconBtn)
    expect(document.documentElement.getAttribute('data-astr-skin')).toBe('swiss-clean')
    expect(document.documentElement.getAttribute('data-astr-icon-pack')).toBe('minimal-line')
  })
})
