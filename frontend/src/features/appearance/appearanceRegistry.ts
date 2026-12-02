import { useSyncExternalStore, type CSSProperties, type ReactNode } from 'react'
import type { SkeuoIconName } from '../../components/SkeuoIcon'

export const DEFAULT_SKIN_ID = 'braun-et66'
export const DEFAULT_ICON_PACK_ID = 'braun-et66'
export const SKIN_PACK_STORAGE_KEY = 'astrorder:skin-pack'
export const ICON_PACK_STORAGE_KEY = 'astrorder:icon-pack'

export const DEFAULT_PREVIEW_ICONS: readonly SkeuoIconName[] = [
  'chat',
  'bot',
  'groups',
  'digest',
  'meetings',
  'settings',
]

export interface SkinPreviewPalette {
  bg: string
  sidebar: string
  surface: string
  accent: string
  text: string
  border?: string
}

export interface SkinContribution {
  id: string
  pluginId: string
  name: string
  description?: string
  source?: 'builtin' | 'official' | 'external' | 'esm'
  colorSchemes?: Array<'light' | 'dark'>
  preview?: {
    light: SkinPreviewPalette
    dark?: SkinPreviewPalette
  }
  /** CSS variables applied ONLY while this skin is selected */
  tokens?: {
    light?: Record<string, string>
    dark?: Record<string, string>
  }
  /** Optional stylesheet URLs dynamically mounted ONLY while this skin is selected */
  stylesheets?: string[]
  /** Optional extra data-* attributes on <html> while active */
  rootDataset?: Record<string, string>
  apply?: () => void
  dispose?: () => void
}

export interface IconPackRenderProps {
  size: number | string
  numericSize: number
  active: boolean
  weight?: string
  color?: string
  stroke?: number
  mirrored?: boolean
  className?: string
  style?: CSSProperties
  'aria-hidden'?: boolean | 'true' | 'false'
  'aria-label'?: string
  title?: string
}

export interface IconPackContribution {
  id: string
  pluginId: string
  name: string
  description?: string
  source?: 'builtin' | 'official' | 'external' | 'esm'
  previewIcons?: SkeuoIconName[]
  icons?: Partial<Record<SkeuoIconName, string>>
  resolveIconUrl?: (
    name: SkeuoIconName,
    ctx: { colorScheme: 'light' | 'dark' },
  ) => string | null | undefined
  renderIcon?: (name: SkeuoIconName, props: IconPackRenderProps) => ReactNode | null
  /** Optional stylesheet URLs dynamically mounted ONLY while this icon pack is selected */
  stylesheets?: string[]
  /** Fallback to built-in Braun ET66 assets for icon keys not supplied by this pack (default: true) */
  fallbackToBuiltin?: boolean
  /** Render hint: 'skeuo' preserves subtle 3D drop-shadow, 'vector' keeps razor-sharp flat icons */
  renderStyle?: 'skeuo' | 'vector' | 'custom'
}

export interface AppearanceDisposable {
  dispose: () => void
}

const VALID_ID_RE = /^[a-z0-9][a-z0-9._-]{0,63}$/
const ACTIVE_SKIN_STYLE_ID = 'astrorder-active-skin-tokens'
const ACTIVE_SKIN_LINK_ATTR = 'data-astrorder-active-skin-css'
const ACTIVE_ICON_LINK_ATTR = 'data-astrorder-active-icon-css'

function normalizePackId(raw: unknown): string | null {
  if (typeof raw !== 'string') return null
  const trimmed = raw.trim().toLowerCase()
  if (!trimmed || !VALID_ID_RE.test(trimmed)) return null
  return trimmed
}

function readStoredId(key: string, fallback: string): string {
  if (typeof localStorage === 'undefined') return fallback
  try {
    const val = normalizePackId(localStorage.getItem(key))
    return val || fallback
  } catch {
    return fallback
  }
}

function writeStoredId(key: string, id: string): void {
  if (typeof localStorage === 'undefined') return
  try {
    localStorage.setItem(key, id)
  } catch {
    // Ignore storage quota errors in private browsing.
  }
}

function isSafeCssVarName(name: string): boolean {
  return /^--[a-zA-Z0-9_-]+$/.test(name)
}

function isSafeCssValue(val: string): boolean {
  return typeof val === 'string' && !/[;{}<>]/.test(val)
}

function buildTokenStyleText(skin: SkinContribution): string {
  const blocks: string[] = []
  const lightEntries = Object.entries(skin.tokens?.light || {}).filter(
    ([k, v]) => isSafeCssVarName(k) && isSafeCssValue(v),
  )
  if (lightEntries.length > 0) {
    const decls = lightEntries.map(([k, v]) => `  ${k}: ${v};`).join('\n')
    blocks.push(`:root:root[data-astr-skin="${skin.id}"] {\n${decls}\n}`)
  }
  const darkEntries = Object.entries(skin.tokens?.dark || {}).filter(
    ([k, v]) => isSafeCssVarName(k) && isSafeCssValue(v),
  )
  if (darkEntries.length > 0) {
    const decls = darkEntries.map(([k, v]) => `  ${k}: ${v};`).join('\n')
    blocks.push(
      `:root:root[data-mantine-color-scheme="dark"][data-astr-skin="${skin.id}"] {\n${decls}\n}`,
    )
  }
  return blocks.join('\n\n')
}

function syncDynamicLinks(attr: string, hrefs: string[] | undefined): void {
  if (typeof document === 'undefined' || !document.head) return
  const existing = Array.from(document.head.querySelectorAll<HTMLLinkElement>(`link[${attr}]`))
  const desired = (hrefs || []).map((h) => h.trim()).filter(Boolean)
  const desiredSet = new Set(desired)

  for (const link of existing) {
    const rawHref = link.getAttribute('href') || ''
    if (!desiredSet.has(rawHref)) {
      link.remove()
    }
  }
  const mounted = new Set(
    Array.from(document.head.querySelectorAll<HTMLLinkElement>(`link[${attr}]`)).map(
      (l) => l.getAttribute('href') || '',
    ),
  )
  for (const href of desired) {
    if (mounted.has(href)) continue
    const link = document.createElement('link')
    link.rel = 'stylesheet'
    link.href = href
    link.setAttribute(attr, 'true')
    document.head.appendChild(link)
  }
}

export interface AppearanceSnapshot {
  version: number
  skins: SkinContribution[]
  iconPacks: IconPackContribution[]
  requestedSkinId: string
  requestedIconPackId: string
  activeSkinId: string
  activeIconPackId: string
  activeSkin: SkinContribution | null
  activeIconPack: IconPackContribution | null
}

class AppearanceRegistry {
  private skins = new Map<string, SkinContribution>()
  private iconPacks = new Map<string, IconPackContribution>()
  private requestedSkinId: string = readStoredId(SKIN_PACK_STORAGE_KEY, DEFAULT_SKIN_ID)
  private requestedIconPackId: string = readStoredId(ICON_PACK_STORAGE_KEY, DEFAULT_ICON_PACK_ID)
  private appliedSkinId: string | null = null
  private appliedSkinDatasetKeys: string[] = []
  private appliedSkinDispose: (() => void) | null = null
  private listeners = new Set<() => void>()
  private version = 0
  private snapshotCache: AppearanceSnapshot | null = null

  private notify(): void {
    this.version += 1
    this.snapshotCache = null
    this.applyActiveToDom()
    for (const listener of this.listeners) {
      listener()
    }
  }

  private resolveSkin(): SkinContribution | null {
    return (
      this.skins.get(this.requestedSkinId) ||
      this.skins.get(DEFAULT_SKIN_ID) ||
      this.skins.values().next().value ||
      null
    )
  }

  private resolveIconPack(): IconPackContribution | null {
    return (
      this.iconPacks.get(this.requestedIconPackId) ||
      this.iconPacks.get(DEFAULT_ICON_PACK_ID) ||
      this.iconPacks.values().next().value ||
      null
    )
  }

  applyActiveToDom(): void {
    if (typeof document === 'undefined') return
    const root = document.documentElement
    const skin = this.resolveSkin()
    const iconPack = this.resolveIconPack()
    const nextSkinId = skin?.id || this.requestedSkinId || DEFAULT_SKIN_ID
    const nextIconPackId = iconPack?.id || this.requestedIconPackId || DEFAULT_ICON_PACK_ID

    // Clean up previous skin hook / dataset when switching
    if (this.appliedSkinId !== nextSkinId) {
      if (this.appliedSkinDispose) {
        try {
          this.appliedSkinDispose()
        } catch {
          // Ignore custom dispose failures.
        }
        this.appliedSkinDispose = null
      }
      for (const attr of this.appliedSkinDatasetKeys) {
        root.removeAttribute(attr)
      }
      this.appliedSkinDatasetKeys = []
      this.appliedSkinId = nextSkinId
    }

    root.setAttribute('data-astr-skin', nextSkinId)
    root.setAttribute('data-astr-icon-pack', nextIconPackId)
    root.setAttribute('data-astr-icon-style', iconPack?.renderStyle || 'skeuo')

    if (skin?.rootDataset) {
      for (const [k, v] of Object.entries(skin.rootDataset)) {
        const attrName = k.startsWith('data-') ? k : `data-astr-skin-${k}`
        root.setAttribute(attrName, v)
        if (!this.appliedSkinDatasetKeys.includes(attrName)) {
          this.appliedSkinDatasetKeys.push(attrName)
        }
      }
    }

    // Inject active skin CSS tokens ONLY while selected
    const cssText = skin ? buildTokenStyleText(skin) : ''
    let styleEl = document.getElementById(ACTIVE_SKIN_STYLE_ID) as HTMLStyleElement | null
    if (cssText) {
      if (!styleEl && document.head) {
        styleEl = document.createElement('style')
        styleEl.id = ACTIVE_SKIN_STYLE_ID
        document.head.appendChild(styleEl)
      }
      if (styleEl && styleEl.textContent !== cssText) {
        styleEl.textContent = cssText
      }
    } else if (styleEl) {
      styleEl.remove()
    }

    syncDynamicLinks(ACTIVE_SKIN_LINK_ATTR, skin?.stylesheets)
    syncDynamicLinks(ACTIVE_ICON_LINK_ATTR, iconPack?.stylesheets)

    if (skin?.apply && !this.appliedSkinDispose) {
      try {
        skin.apply()
      } catch {
        // Ignore skin apply failures.
      }
      this.appliedSkinDispose = skin.dispose || null
    }
  }

  registerSkin(spec: SkinContribution): AppearanceDisposable {
    const id = normalizePackId(spec.id)
    if (!id) {
      throw new Error(`Invalid skin id "${spec.id}"`)
    }
    const normalized: SkinContribution = {
      ...spec,
      id,
      colorSchemes: spec.colorSchemes?.length ? spec.colorSchemes : ['light', 'dark'],
    }
    this.skins.set(id, normalized)
    this.notify()
    return {
      dispose: () => {
        if (this.skins.get(id) === normalized) {
          this.skins.delete(id)
          this.notify()
        }
      },
    }
  }

  registerIconPack(spec: IconPackContribution): AppearanceDisposable {
    const id = normalizePackId(spec.id)
    if (!id) {
      throw new Error(`Invalid icon pack id "${spec.id}"`)
    }
    const normalized: IconPackContribution = {
      ...spec,
      id,
      fallbackToBuiltin: spec.fallbackToBuiltin !== false,
      renderStyle: spec.renderStyle || (spec.renderIcon && !spec.icons && !spec.resolveIconUrl ? 'vector' : 'skeuo'),
    }
    this.iconPacks.set(id, normalized)
    this.notify()
    return {
      dispose: () => {
        if (this.iconPacks.get(id) === normalized) {
          this.iconPacks.delete(id)
          this.notify()
        }
      },
    }
  }

  setActiveSkin(skinId: string, opts?: { persistLocal?: boolean }): string {
    const normalized = normalizePackId(skinId) || DEFAULT_SKIN_ID
    this.requestedSkinId = normalized
    if (opts?.persistLocal !== false) {
      writeStoredId(SKIN_PACK_STORAGE_KEY, normalized)
    }
    this.notify()
    return this.resolveSkin()?.id || normalized
  }

  setActiveIconPack(packId: string, opts?: { persistLocal?: boolean }): string {
    const normalized = normalizePackId(packId) || DEFAULT_ICON_PACK_ID
    this.requestedIconPackId = normalized
    if (opts?.persistLocal !== false) {
      writeStoredId(ICON_PACK_STORAGE_KEY, normalized)
    }
    this.notify()
    return this.resolveIconPack()?.id || normalized
  }

  syncFromPluginConfigs(configs: Record<string, Record<string, unknown>> | undefined | null): void {
    const cfg = configs?.['theme-appearance']
    if (!cfg || typeof cfg !== 'object') return
    let changed = false
    const nextSkin = normalizePackId(cfg.skinId)
    if (nextSkin && nextSkin !== this.requestedSkinId) {
      this.requestedSkinId = nextSkin
      writeStoredId(SKIN_PACK_STORAGE_KEY, nextSkin)
      changed = true
    }
    const nextIconPack = normalizePackId(cfg.iconPackId)
    if (nextIconPack && nextIconPack !== this.requestedIconPackId) {
      this.requestedIconPackId = nextIconPack
      writeStoredId(ICON_PACK_STORAGE_KEY, nextIconPack)
      changed = true
    }
    if (changed) {
      this.notify()
    }
  }

  syncFromStorage(): void {
    const nextSkin = readStoredId(SKIN_PACK_STORAGE_KEY, DEFAULT_SKIN_ID)
    const nextIcon = readStoredId(ICON_PACK_STORAGE_KEY, DEFAULT_ICON_PACK_ID)
    if (nextSkin !== this.requestedSkinId || nextIcon !== this.requestedIconPackId) {
      this.requestedSkinId = nextSkin
      this.requestedIconPackId = nextIcon
      this.notify()
    }
  }

  getSkins(): SkinContribution[] {
    return Array.from(this.skins.values())
  }

  getIconPacks(): IconPackContribution[] {
    return Array.from(this.iconPacks.values())
  }

  getActiveSkin(): SkinContribution | null {
    return this.resolveSkin()
  }

  getActiveIconPack(): IconPackContribution | null {
    return this.resolveIconPack()
  }

  getIconPackById(id: string): IconPackContribution | null {
    return this.iconPacks.get(id) || null
  }

  getSkinById(id: string): SkinContribution | null {
    return this.skins.get(id) || null
  }

  getSnapshot(): AppearanceSnapshot {
    if (!this.snapshotCache) {
      const activeSkin = this.resolveSkin()
      const activeIconPack = this.resolveIconPack()
      this.snapshotCache = {
        version: this.version,
        skins: Array.from(this.skins.values()),
        iconPacks: Array.from(this.iconPacks.values()),
        requestedSkinId: this.requestedSkinId,
        requestedIconPackId: this.requestedIconPackId,
        activeSkinId: activeSkin?.id || this.requestedSkinId,
        activeIconPackId: activeIconPack?.id || this.requestedIconPackId,
        activeSkin,
        activeIconPack,
      }
    }
    return this.snapshotCache
  }

  subscribe = (listener: () => void): (() => void) => {
    this.listeners.add(listener)
    return () => {
      this.listeners.delete(listener)
    }
  }
}

export const appearanceRegistry = new AppearanceRegistry()

export function useAppearanceRegistry(): AppearanceSnapshot {
  return useSyncExternalStore(
    appearanceRegistry.subscribe,
    () => appearanceRegistry.getSnapshot(),
    () => appearanceRegistry.getSnapshot(),
  )
}

export function useActiveSkin(): SkinContribution | null {
  return useAppearanceRegistry().activeSkin
}

export function useActiveIconPack(): IconPackContribution | null {
  return useAppearanceRegistry().activeIconPack
}
