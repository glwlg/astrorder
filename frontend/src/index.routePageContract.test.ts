import fs from 'node:fs'
import path from 'node:path'
import { describe, expect, it } from 'vitest'
import { findActiveExtensionPage, hasSecondarySidebarPanel, isPrimaryChatRoute } from './app/shellNavigation'

const SRC_ROOT = path.resolve(__dirname)

function walkCssFiles(dir: string): string[] {
  const out: string[] = []
  for (const entry of fs.readdirSync(dir, { withFileTypes: true })) {
    const full = path.join(dir, entry.name)
    if (entry.isDirectory()) {
      out.push(...walkCssFiles(full))
    } else if (entry.isFile() && entry.name.endsWith('.css')) {
      out.push(full)
    }
  }
  return out
}

function parseHexColor(hex: string): [number, number, number] {
  const clean = hex.replace('#', '').trim()
  const full = clean.length === 3 ? clean.split('').map((c) => c + c).join('') : clean
  return [
    parseInt(full.slice(0, 2), 16),
    parseInt(full.slice(2, 4), 16),
    parseInt(full.slice(4, 6), 16),
  ]
}

function parseCssColorOverBg(value: string, bg: [number, number, number]): [number, number, number] {
  const trimmed = value.trim()
  if (trimmed.startsWith('#')) return parseHexColor(trimmed)
  const m = trimmed.match(/rgba?\(\s*([\d.]+)\s*,\s*([\d.]+)\s*,\s*([\d.]+)(?:\s*,\s*([\d.]+))?\s*\)/i)
  if (!m) throw new Error(`Unsupported color expression: ${value}`)
  const r = Number(m[1])
  const g = Number(m[2])
  const b = Number(m[3])
  const a = m[4] === undefined ? 1 : Number(m[4])
  return [
    r * a + bg[0] * (1 - a),
    g * a + bg[1] * (1 - a),
    b * a + bg[2] * (1 - a),
  ]
}

function relativeLuminance([r, g, b]: [number, number, number]): number {
  const toLinear = (c: number) => {
    const s = c / 255
    return s <= 0.03928 ? s / 12.92 : ((s + 0.055) / 1.055) ** 2.4
  }
  return 0.2126 * toLinear(r) + 0.7152 * toLinear(g) + 0.0722 * toLinear(b)
}

function wcagContrastRatio(c1: [number, number, number], c2: [number, number, number]): number {
  const l1 = relativeLuminance(c1)
  const l2 = relativeLuminance(c2)
  const [bright, dark] = l1 >= l2 ? [l1, l2] : [l2, l1]
  return (bright + 0.05) / (dark + 0.05)
}

/**
 * Executable enforcement of Astrorder's frontend shell, route-page,
 * WCAG 1.4.11 scrollbar contrast, and positive compact-navigation contracts.
 */
describe('route-page viewport-edge scrollbar and shell contract', () => {
  it('keeps global .route-page full-width with margin: 0 and max-width: none in index.css', () => {
    const css = fs.readFileSync(path.join(SRC_ROOT, 'index.css'), 'utf8')
    const match = css.match(/(?:^|\n)\.route-page\s*\{([^}]*)\}/)
    expect(match).not.toBeNull()
    const body = match![1]
    expect(body).toMatch(/width\s*:\s*100%/)
    expect(body).toMatch(/max-width\s*:\s*none/)
    expect(body).toMatch(/margin\s*:\s*0\b/)
    expect(body).not.toMatch(/max-width\s*:\s*\d+px/)
    expect(body).not.toMatch(/margin\s*:\s*0\s+auto/)
  })

  it('forbids centered pixel max-width or margin: 0 auto on any .route-page rule across all stylesheets', () => {
    const cssFiles = walkCssFiles(SRC_ROOT)
    expect(cssFiles.length).toBeGreaterThan(10)

    const violations: string[] = []
    for (const filePath of cssFiles) {
      const rel = path.relative(SRC_ROOT, filePath)
      const css = fs.readFileSync(filePath, 'utf8')
      const blockRe = /([^{}]+)\{([^{}]*)\}/g
      let m: RegExpExecArray | null
      while ((m = blockRe.exec(css)) !== null) {
        const selector = m[1].trim()
        const body = m[2]
        const targetsRoutePageRoot = selector
          .split(',')
          .some((part) => /\.route-page\s*$/.test(part.trim()) || /\.route-page(?:\.[a-zA-Z0-9_-]+)+\s*$/.test(part.trim()))
        if (!targetsRoutePageRoot) continue
        if (/max-width\s*:\s*\d+px/.test(body)) {
          violations.push(`${rel}: "${selector}" sets pixel max-width on outer .route-page`)
        }
        if (/margin\s*:\s*0\s+auto/.test(body)) {
          violations.push(`${rel}: "${selector}" sets margin: 0 auto on outer .route-page`)
        }
      }
    }
    expect(violations).toEqual([])
  })

  it('enforces scrollbar-width: thin, WCAG 1.4.11 (>= 3:1) scrollbar-color contrast, and @supports WebKit fallback', () => {
    const css = fs.readFileSync(path.join(SRC_ROOT, 'index.css'), 'utf8')
    expect(css).toMatch(/scrollbar-width\s*:\s*thin/)
    expect(css).toMatch(/scrollbar-color\s*:\s*var\(--astr-scrollbar-thumb\)/)
    expect(css).toMatch(/@supports\s+not\s*\(\s*scrollbar-color\s*:\s*auto\s*\)/)
    expect(css).toMatch(/::-webkit-scrollbar-thumb/)

    const lightBgMatch = css.match(/:root\s*\{[^}]*--astr-bg\s*:\s*([^;]+);/)
    const darkBgMatch = css.match(/:root\[data-mantine-color-scheme='dark'\]\s*\{[^}]*--astr-bg\s*:\s*([^;]+);/)
    const lightThumbMatch = css.match(/:root\s*\{[^}]*--astr-scrollbar-thumb\s*:\s*([^;]+);/)
    const darkThumbMatch = css.match(/:root\[data-mantine-color-scheme='dark'\]\s*\{[^}]*--astr-scrollbar-thumb\s*:\s*([^;]+);/)

    expect(lightBgMatch).not.toBeNull()
    expect(darkBgMatch).not.toBeNull()
    expect(lightThumbMatch).not.toBeNull()
    expect(darkThumbMatch).not.toBeNull()

    const lightBg = parseHexColor(lightBgMatch![1])
    const darkBg = parseHexColor(darkBgMatch![1])
    const lightThumb = parseCssColorOverBg(lightThumbMatch![1], lightBg)
    const darkThumb = parseCssColorOverBg(darkThumbMatch![1], darkBg)

    expect(wcagContrastRatio(lightThumb, lightBg), 'light scrollbar thumb contrast must meet WCAG 1.4.11 >= 3:1').toBeGreaterThanOrEqual(3.0)
    expect(wcagContrastRatio(darkThumb, darkBg), 'dark scrollbar thumb contrast must meet WCAG 1.4.11 >= 3:1').toBeGreaterThanOrEqual(3.0)
  })

  it('requires every top-level page mounted under AppShellLayout to attach the route-page class', () => {
    const topLevelPageFiles = [
      'features/chat/ChatPage.tsx',
      'features/bots/BotsPage.tsx',
      'features/inbox/ActionInboxPage.tsx',
      'features/plugins/PluginsPage.tsx',
      'features/noosphere/NoospherePage.tsx',
      'features/monitor/MonitorPage.tsx',
      'features/studio/StudioFloorPage.tsx',
      'features/chat/GroupsPage.tsx',
      'features/analytics/AnalyticsPage.tsx',
      'features/backups/BackupsPage.tsx',
      'features/agentAccounts/AgentAccountsLayout.tsx',
      'features/digest/DigestPage.tsx',
      'features/meetings/MeetingsPage.tsx',
      'features/learning/LearningRadarPage.tsx',
      'features/integrations/IntegrationPage.tsx',
    ]

    // Also dynamically verify every lazy workspace page in builtinWorkspacePages.ts is covered
    const builtinSrc = fs.readFileSync(path.join(SRC_ROOT, 'features/extensions/builtinWorkspacePages.ts'), 'utf8')
    const importRe = /import\(['"]\.\.\/([^'"]+)['"]\)/g
    let m: RegExpExecArray | null
    const discovered = new Set(topLevelPageFiles)
    while ((m = importRe.exec(builtinSrc)) !== null) {
      const rel = `features/${m[1]}.tsx`
      if (rel.includes('AgyAccountsPage') || rel.includes('UnavailablePlatformPage')) continue
      discovered.add(rel)
    }

    const missing: string[] = []
    for (const rel of discovered) {
      const full = path.join(SRC_ROOT, rel)
      expect(fs.existsSync(full), `Missing page file ${rel}`).toBe(true)
      const src = fs.readFileSync(full, 'utf8')
      if (!src.includes('route-page')) {
        missing.push(rel)
      }
    }
    expect(missing, 'All top-level AppShellLayout pages must render with route-page').toEqual([])
  })

  it('defaults arbitrary non-chat routes to 64px compact navigation via positive predicates (no exclusion table)', () => {
    expect(isPrimaryChatRoute('/')).toBe(true)
    expect(isPrimaryChatRoute('/chat')).toBe(true)
    expect(isPrimaryChatRoute('/chat/sess-123')).toBe(true)
    expect(isPrimaryChatRoute('/chat/group-abc')).toBe(false)

    // Existing non-chat pages & arbitrary brand-new future routes automatically get compact 64px nav
    for (const route of ['/bots', '/inbox', '/plugins', '/meetings', '/noosphere', '/studio', '/brand-new-page-2027']) {
      expect(hasSecondarySidebarPanel(route, undefined), `${route} must default to compact nav`).toBe(false)
    }

    // Extension pages opt in positively via hasSecondaryPanel: true
    expect(hasSecondarySidebarPanel('/custom-panel-page', { hasSecondaryPanel: true })).toBe(true)
    expect(hasSecondarySidebarPanel('/custom-plain-page', { hasSecondaryPanel: false })).toBe(false)

    const foundGroup = findActiveExtensionPage('/chat/group-42', [
      { id: 'groups', pluginId: 'workspace-groups', title: '群聊', path: '/groups', component: () => null },
    ])
    expect(foundGroup?.id).toBe('groups')

    // Ensure both AppShellLayout and Sidebar consume the shared positive helper
    const layoutSrc = fs.readFileSync(path.join(SRC_ROOT, 'app/AppShellLayout.tsx'), 'utf8')
    const sidebarSrc = fs.readFileSync(path.join(SRC_ROOT, 'components/Sidebar.tsx'), 'utf8')
    expect(layoutSrc).toContain('hasSecondarySidebarPanel')
    expect(sidebarSrc).toContain('hasSecondarySidebarPanel')
  })
})
