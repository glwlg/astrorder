import fs from 'node:fs'
import path from 'node:path'
import { describe, expect, it } from 'vitest'

/**
 * Permanent regression guard against putting centered max-width + margin: 0 auto
 * directly on the scrolling `.route-page` root container, which causes the
 * browser scrollbar to float in the middle of wide viewports.
 */
describe('route-page viewport-edge scrollbar contract', () => {
  it('keeps global .route-page full-width with margin: 0 and max-width: none in index.css', () => {
    const cssPath = path.resolve(process.cwd(), 'src/index.css')
    const css = fs.readFileSync(cssPath, 'utf8')
    const match = css.match(/(?:^|\n)\.route-page\s*\{([^}]*)\}/)
    expect(match).not.toBeNull()
    const body = match![1]
    expect(body).toMatch(/width\s*:\s*100%/)
    expect(body).toMatch(/max-width\s*:\s*none/)
    expect(body).toMatch(/margin\s*:\s*0\b/)
    expect(body).not.toMatch(/max-width\s*:\s*\d+px/)
    expect(body).not.toMatch(/margin\s*:\s*0\s+auto/)
  })

  it('keeps page-level .route-page stylesheets free of centered max-width scroll containers', () => {
    const checks: Array<{ rel: string; selector: RegExp }> = [
      { rel: 'src/features/studio/studioFloor.css', selector: /\.studio-floor-page\s*\{([^}]*)\}/ },
      { rel: 'src/features/agentAccounts/AgyAccountsPage.css', selector: /\.agent-accounts-layout\.route-page\s*\{([^}]*)\}/ },
      { rel: 'src/features/plugins/PluginsPage.css', selector: /(?:^|\n)\.plugins-page\s*\{([^}]*)\}/ },
      { rel: 'src/features/meetings/meetings.css', selector: /(?:^|\n)\.mtg-studio\s*\{([^}]*)\}/ },
    ]
    for (const { rel, selector } of checks) {
      const css = fs.readFileSync(path.resolve(process.cwd(), rel), 'utf8')
      const match = css.match(selector)
      expect(match, `${rel} should match ${selector}`).not.toBeNull()
      const body = match![1]
      expect(body, `${rel} must not set pixel max-width on outer .route-page`).not.toMatch(/max-width\s*:\s*\d+px/)
      expect(body, `${rel} must not center outer .route-page with margin: 0 auto`).not.toMatch(/margin\s*:\s*0\s+auto/)
    }
  })
})
