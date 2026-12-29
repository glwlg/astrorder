import assert from 'node:assert/strict'
import { spawnSync } from 'node:child_process'
import { createHash } from 'node:crypto'
import { existsSync, readFileSync } from 'node:fs'
import path from 'node:path'
import { fileURLToPath } from 'node:url'
import test from 'node:test'
import {
  patchWailsActivation,
  patchWailsExternalWebviewPerf,
  patchWailsFluidColr,
  patchWailsFluidCursor,
  patchWailsFluidDocumentMeasure,
  patchWailsFluidFontCache,
  patchWailsFluidFonts,
  patchWailsFluidMarkdown,
  patchWailsFluidMarkdownSelection,
  patchWailsFluidMessageScroller,
  patchWailsFluidRendererText,
  patchWailsFluidScrollPhysics,
  patchWailsFluidSelect,
  patchWailsFluidStageScroll,
  patchWailsFluidText,
  patchWailsFluidWidgetInput,
  patchWailsFluidWindow,
  patchWailsFluidWindowNative,
  patchWailsWindowsSource,
  prepareWailsImeFix,
} from './wails-ime-fix.mjs'

const desktop = path.resolve(path.dirname(fileURLToPath(import.meta.url)), '..', 'desktop-wails')
const env = { ...process.env, GOWORK: 'off', GOOS: 'windows', GOARCH: 'amd64', CGO_ENABLED: '0' }
const moduleName = 'github.com/wailsapp/wails/v3'
const sourcePath = path.join('pkg', 'application', 'webview_window_windows.go')
const fluidFontsPath = path.join('internal', 'fluidui', 'gpudraw', 'fonts.go')
const fluidFontCachePath = path.join('internal', 'fluidui', 'gpudraw', 'font_cache.go')
const fluidTextPath = path.join('internal', 'fluidui', 'gpudraw', 'text.go')
const fluidColrPath = path.join('internal', 'fluidui', 'typesetting', 'font', 'opentype', 'tables', 'glyphs_colr_src.go')
const fluidWindowPath = path.join('pkg', 'fluidui', 'window', 'window.go')
const fluidWindowNativePath = path.join('pkg', 'fluidui', 'window', 'window_native.go')
const fluidMarkdownPath = path.join('pkg', 'fluidui', 'markdown.go')
const fluidMarkdownSelPath = path.join('pkg', 'fluidui', 'markdown_selection.go')
const fluidDocMeasurePath = path.join('pkg', 'fluidui', 'document_measure.go')
const fluidRendererTextPath = path.join('pkg', 'fluidui', 'renderer_text.go')
const fluidStageScrollPath = path.join('internal', 'fluidui', 'stage', 'scroll.go')
const fluidScrollPhysicsPath = path.join('pkg', 'fluidui', 'scroll_physics.go')
const fluidMessageScrollerPath = path.join('pkg', 'fluidui', 'message_scroller.go')
const fluidWidgetInputPath = path.join('pkg', 'fluidui', 'widget_input.go')
const fluidCursorPath = path.join('pkg', 'fluidui', 'cursor.go')
const fluidSelectPath = path.join('pkg', 'fluidui', 'select.go')

function moduleInfo(args = []) {
  const result = spawnSync('go', ['list', ...args, '-m', '-json', moduleName], { cwd: desktop, env, encoding: 'utf8' })
  assert.equal(result.status, 0, result.stderr)
  return JSON.parse(result.stdout)
}

test('patches only activation focus calls and retains the regular focus handling', () => {
  const source = readFileSync(path.join(moduleInfo().Dir, sourcePath))
  const patched = patchWailsActivation(source)
  const sourceText = source.toString('utf8')
  assert.equal(sourceText.split('\t\t\tw.restoreWebviewFocus()\n').length - 1, 2)
  assert.equal(patched, sourceText.replaceAll('\t\t\tw.restoreWebviewFocus()\n', ''))
  assert.match(patched, /case w32\.WM_SETFOCUS:\s+if w\.focusHandoff\.shouldRestoreWebview\(\) {\s+w\.focus\(\)/)
  assert.match(patched, /chromium\.MoveFocusRequestedCallback = w\.moveFocusRequested/)
})

test('rejects an unexpected upstream source instead of building without the fix', () => {
  const source = readFileSync(path.join(moduleInfo().Dir, sourcePath))
  assert.throws(() => patchWailsActivation(Buffer.concat([source, Buffer.from('\n')])), /Unexpected Wails/)
})

test('patches external webview performance bottlenecks, preload JS, and native context menu hook while preserving local wails.localhost handling', () => {
  const source = readFileSync(path.join(moduleInfo().Dir, sourcePath))
  const patched = patchWailsWindowsSource(source)
  assert.match(patched, /func isExternalWebURL\(raw string\) bool/)
  assert.match(patched, /if zoom < 0\.5 \{\s+zoom = 0\.5/)
  assert.match(patched, /w\.parent\.runtimeLoaded = true/)
  assert.match(patched, /chromium\.InstallExternalContextMenu\(/)
  assert.match(patched, /astrorder:webai-internal/)
  assert.match(patched, /astrorder:webai-nav/)
  assert.match(patched, /chromium\.AddWebResourceRequestedFilterWithError\("\*"/)
  assert.match(patched, /if w\.webviewNavigationCompleted \|\| \(isExternalWebURL\(w\.parent\.options\.URL\) && w\.chromium != nil && w\.chromium\.GetController\(\) != nil\)/)
  assert.match(patched, /if !isExternalWebURL\(w\.parent\.options\.URL\) \{\s+\/\/ Inject runtime core/)
  assert.match(patched, /if !\(isExternalWebURL\(w\.parent\.options\.URL\) && w\.windowShown\)/)
  assert.throws(() => patchWailsExternalWebviewPerf('func unrelated() {}'), /Expected exactly one Wails/)
})

test('patches FluidUI font fallback probe leak and enables shared FontCache across windows', () => {
  const fontsSource = readFileSync(path.join(moduleInfo().Dir, fluidFontsPath))
  const patchedFonts = patchWailsFluidFonts(fontsSource)
  assert.match(patchedFonts, /func isEmojiFontFootprint\(fp fontscan\.Footprint\) bool/)
  assert.match(patchedFonts, /if emoji && monochrome != nil && !isEmojiFontFootprint\(fp\)/)
  assert.match(patchedFonts, /family == fluidui\.MonospaceFont && f\.primarySource != nil/)
  assert.match(patchedFonts, /func canonicalFontFileKey\(file FontFile\) FontFile/)
  assert.match(patchedFonts, /Weight: font\.WeightNormal/)
  assert.match(patchedFonts, /delete\(f\.files, file\)/)
  assert.throws(() => patchWailsFluidFonts(Buffer.concat([fontsSource, Buffer.from('\n')])), /Unexpected Wails/)

  const fontCacheSource = readFileSync(path.join(moduleInfo().Dir, fluidFontCachePath))
  const patchedFontCache = patchWailsFluidFontCache(fontCacheSource)
  assert.match(patchedFontCache, /runtime\.GOOS == "windows"/)
  assert.match(patchedFontCache, /strings\.ToLower\(filepath\.Clean\(file\.Path\)\)/)
  assert.throws(() => patchWailsFluidFontCache(Buffer.concat([fontCacheSource, Buffer.from('\n')])), /Unexpected Wails/)

  const textSource = readFileSync(path.join(moduleInfo().Dir, fluidTextPath))
  const patchedText = patchWailsFluidText(textSource)
  assert.match(patchedText, /func loadSharedEmbeddedPrimarySource\(embedded \[\]byte\)/)
  assert.match(patchedText, /loadSharedEmbeddedPrimarySource\(assets\.IoskeleyMonoTermRegular\)/)
  assert.match(patchedText, /loadSharedEmbeddedPrimarySource\(assets\.IoskeleyMonoTermSemiBold\)/)
  assert.throws(() => patchWailsFluidText(Buffer.concat([textSource, Buffer.from('\n')])), /Unexpected Wails/)

  const colrSource = readFileSync(path.join(moduleInfo().Dir, fluidColrPath))
  const patchedColr = patchWailsFluidColr(colrSource)
  assert.match(patchedColr, /if header\.numBaseGlyphRecords > 0/)
  assert.throws(() => patchWailsFluidColr(Buffer.concat([colrSource, Buffer.from('\n')])), /Unexpected Wails/)

  const winSource = readFileSync(path.join(moduleInfo().Dir, fluidWindowPath))
  const patchedWin = patchWailsFluidWindow(winSource)
  assert.match(patchedWin, /func \(v \*View\) SetFrameMetricsHook\(/)
  assert.match(patchedWin, /onFrameMetrics func\(repainted, partial bool/)
  assert.throws(() => patchWailsFluidWindow(Buffer.concat([winSource, Buffer.from('\n')])), /Unexpected Wails/)

  const winNativeSource = readFileSync(path.join(moduleInfo().Dir, fluidWindowNativePath))
  const patchedWinNative = patchWailsFluidWindowNative(winNativeSource)
  assert.match(patchedWinNative, /var sharedFluidFontCache gpudraw\.FontCache/)
  assert.match(patchedWinNative, /FontCache: &sharedFluidFontCache/)
  assert.match(patchedWinNative, /view\.onFrameMetrics\(m\.Repainted/)
  assert.throws(() => patchWailsFluidWindowNative(Buffer.concat([winNativeSource, Buffer.from('\n')])), /Unexpected Wails/)
})

test('patches FluidUI Markdown CJK run coalescing, viewport culling, selection boundaries, and wheel scroll step', () => {
  const mdSource = readFileSync(path.join(moduleInfo().Dir, fluidMarkdownPath))
  const patchedMd = patchWailsFluidMarkdown(mdSource)
  assert.match(patchedMd, /layoutCache \[\]\*markdownLayout/)
  assert.match(patchedMd, /markdownBodySize, markdownBodyLine = 14\.5, 25\.0/)
  assert.match(patchedMd, /hasBreakableCJK/)
  assert.match(patchedMd, /var buf strings\.Builder/)
  assert.match(patchedMd, /paintCodeCulled\(r, block, bounds, cull, minY, maxY\)/)
  assert.throws(() => patchWailsFluidMarkdown(Buffer.concat([mdSource, Buffer.from('\n')])), /Unexpected Wails/)

  const docMeasureSource = readFileSync(path.join(moduleInfo().Dir, fluidDocMeasurePath))
  const patchedDocMeasure = patchWailsFluidDocumentMeasure(docMeasureSource)
  assert.match(patchedDocMeasure, /if len\(widths\) < 4096/)
  assert.throws(() => patchWailsFluidDocumentMeasure(Buffer.concat([docMeasureSource, Buffer.from('\n')])), /Unexpected Wails/)

  const rendererTextSource = readFileSync(path.join(moduleInfo().Dir, fluidRendererTextPath))
  const patchedRendererText = patchWailsFluidRendererText(rendererTextSource)
  assert.match(patchedRendererText, /var docTextMeasurements = sync\.Pool/)
  assert.throws(() => patchWailsFluidRendererText(Buffer.concat([rendererTextSource, Buffer.from('\n')])), /Unexpected Wails/)

  const selSource = readFileSync(path.join(moduleInfo().Dir, fluidMarkdownSelPath))
  const patchedSel = patchWailsFluidMarkdownSelection(selSource)
  assert.match(patchedSel, /func isIndependentAdvanceRune\(r rune\) bool/)
  assert.throws(() => patchWailsFluidMarkdownSelection(Buffer.concat([selSource, Buffer.from('\n')])), /Unexpected Wails/)

  const scrollSource = readFileSync(path.join(moduleInfo().Dir, fluidStageScrollPath))
  const patchedScroll = patchWailsFluidStageScroll(scrollSource)
  assert.match(patchedScroll, /dy \*= 96/)
  assert.match(patchedScroll, /-dy\*96/)
  assert.throws(() => patchWailsFluidStageScroll(Buffer.concat([scrollSource, Buffer.from('\n')])), /Unexpected Wails/)

  const physicsSource = readFileSync(path.join(moduleInfo().Dir, fluidScrollPhysicsPath))
  const patchedPhysics = patchWailsFluidScrollPhysics(physicsSource)
  assert.match(patchedPhysics, /return mode == ScrollElasticAllowed/)
  assert.throws(() => patchWailsFluidScrollPhysics(Buffer.concat([physicsSource, Buffer.from('\n')])), /Unexpected Wails/)

  const scrollerSource = readFileSync(path.join(moduleInfo().Dir, fluidMessageScrollerPath))
  const patchedScroller = patchWailsFluidMessageScroller(scrollerSource)
  assert.match(patchedScroller, /for _, existingID := range s\.messages/)
  assert.throws(() => patchWailsFluidMessageScroller(Buffer.concat([scrollerSource, Buffer.from('\n')])), /Unexpected Wails/)

  const widgetInputSource = readFileSync(path.join(moduleInfo().Dir, fluidWidgetInputPath))
  const patchedWidgetInput = patchWailsFluidWidgetInput(widgetInputSource)
  assert.match(patchedWidgetInput, /w\.Trigger != "" \|\| w\.CloseTarget != ""/)
  assert.throws(() => patchWailsFluidWidgetInput(Buffer.concat([widgetInputSource, Buffer.from('\n')])), /Unexpected Wails/)

  const cursorSource = readFileSync(path.join(moduleInfo().Dir, fluidCursorPath))
  const patchedCursor = patchWailsFluidCursor(cursorSource)
  assert.match(patchedCursor, /if w\.Trigger != "" \|\| w\.CloseTarget != "" \{\s+return CursorPointer/)
  assert.throws(() => patchWailsFluidCursor(Buffer.concat([cursorSource, Buffer.from('\n')])), /Unexpected Wails/)

  const selectSource = readFileSync(path.join(moduleInfo().Dir, fluidSelectPath))
  const patchedSelect = patchWailsFluidSelect(selectSource)
  assert.match(patchedSelect, /w\.Kind == DropdownKind \|\| w\.Kind == SelectKind/)
  assert.throws(() => patchWailsFluidSelect(Buffer.concat([selectSource, Buffer.from('\n')])), /Unexpected Wails/)
})

test('build replacement is isolated and leaves the module cache unchanged', () => {
  const originalPath = path.join(moduleInfo().Dir, sourcePath)
  const digest = () => createHash('sha256').update(readFileSync(originalPath)).digest('hex')
  const before = digest()
  const fix = prepareWailsImeFix(desktop, env)
  let copiedPath
  try {
    const module = moduleInfo(['-modfile', fix.modfile])
    assert.equal(module.Version, 'v3.2.0')
    copiedPath = path.join(module.Replace.Dir, sourcePath)
    assert.equal(readFileSync(copiedPath, 'utf8'), patchWailsWindowsSource(readFileSync(originalPath)))
    const copiedFonts = path.join(module.Replace.Dir, fluidFontsPath)
    assert.equal(readFileSync(copiedFonts, 'utf8'), patchWailsFluidFonts(readFileSync(path.join(moduleInfo().Dir, fluidFontsPath))))
    const copiedFontCache = path.join(module.Replace.Dir, fluidFontCachePath)
    assert.equal(readFileSync(copiedFontCache, 'utf8'), patchWailsFluidFontCache(readFileSync(path.join(moduleInfo().Dir, fluidFontCachePath))))
    const copiedText = path.join(module.Replace.Dir, fluidTextPath)
    assert.equal(readFileSync(copiedText, 'utf8'), patchWailsFluidText(readFileSync(path.join(moduleInfo().Dir, fluidTextPath))))
    const copiedColr = path.join(module.Replace.Dir, fluidColrPath)
    assert.equal(readFileSync(copiedColr, 'utf8'), patchWailsFluidColr(readFileSync(path.join(moduleInfo().Dir, fluidColrPath))))
    const copiedFluidWinApi = path.join(module.Replace.Dir, fluidWindowPath)
    assert.equal(readFileSync(copiedFluidWinApi, 'utf8'), patchWailsFluidWindow(readFileSync(path.join(moduleInfo().Dir, fluidWindowPath))))
    const copiedFluidWin = path.join(module.Replace.Dir, fluidWindowNativePath)
    assert.equal(readFileSync(copiedFluidWin, 'utf8'), patchWailsFluidWindowNative(readFileSync(path.join(moduleInfo().Dir, fluidWindowNativePath))))
    const copiedFluidMd = path.join(module.Replace.Dir, fluidMarkdownPath)
    assert.equal(readFileSync(copiedFluidMd, 'utf8'), patchWailsFluidMarkdown(readFileSync(path.join(moduleInfo().Dir, fluidMarkdownPath))))
    const copiedFluidMdSel = path.join(module.Replace.Dir, fluidMarkdownSelPath)
    assert.equal(readFileSync(copiedFluidMdSel, 'utf8'), patchWailsFluidMarkdownSelection(readFileSync(path.join(moduleInfo().Dir, fluidMarkdownSelPath))))
    const copiedDocMeasure = path.join(module.Replace.Dir, fluidDocMeasurePath)
    assert.equal(readFileSync(copiedDocMeasure, 'utf8'), patchWailsFluidDocumentMeasure(readFileSync(path.join(moduleInfo().Dir, fluidDocMeasurePath))))
    const copiedRendererText = path.join(module.Replace.Dir, fluidRendererTextPath)
    assert.equal(readFileSync(copiedRendererText, 'utf8'), patchWailsFluidRendererText(readFileSync(path.join(moduleInfo().Dir, fluidRendererTextPath))))
    const copiedStageScroll = path.join(module.Replace.Dir, fluidStageScrollPath)
    assert.equal(readFileSync(copiedStageScroll, 'utf8'), patchWailsFluidStageScroll(readFileSync(path.join(moduleInfo().Dir, fluidStageScrollPath))))
    const copiedScrollPhysics = path.join(module.Replace.Dir, fluidScrollPhysicsPath)
    assert.equal(readFileSync(copiedScrollPhysics, 'utf8'), patchWailsFluidScrollPhysics(readFileSync(path.join(moduleInfo().Dir, fluidScrollPhysicsPath))))
    const copiedMessageScroller = path.join(module.Replace.Dir, fluidMessageScrollerPath)
    assert.equal(readFileSync(copiedMessageScroller, 'utf8'), patchWailsFluidMessageScroller(readFileSync(path.join(moduleInfo().Dir, fluidMessageScrollerPath))))
    const copiedWidgetInput = path.join(module.Replace.Dir, fluidWidgetInputPath)
    assert.equal(readFileSync(copiedWidgetInput, 'utf8'), patchWailsFluidWidgetInput(readFileSync(path.join(moduleInfo().Dir, fluidWidgetInputPath))))
    const copiedCursor = path.join(module.Replace.Dir, fluidCursorPath)
    assert.equal(readFileSync(copiedCursor, 'utf8'), patchWailsFluidCursor(readFileSync(path.join(moduleInfo().Dir, fluidCursorPath))))
    const contextMenuPath = path.join(module.Replace.Dir, 'internal', 'webview2', 'pkg', 'edge', 'context_menu.go')
    assert.equal(existsSync(contextMenuPath), true)
    assert.match(readFileSync(contextMenuPath, 'utf8'), /func \(e \*Chromium\) InstallExternalContextMenu/)
    assert.equal(digest(), before)
  } finally {
    fix.cleanup()
  }
  assert.equal(existsSync(copiedPath), false)
  assert.equal(digest(), before)
})
