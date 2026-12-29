import { spawnSync } from 'node:child_process'
import { createHash } from 'node:crypto'
import { chmodSync, copyFileSync, cpSync, lstatSync, mkdirSync, mkdtempSync, readdirSync, readFileSync, rmSync, writeFileSync } from 'node:fs'
import os from 'node:os'
import path from 'node:path'
import { fileURLToPath } from 'node:url'

const moduleName = 'github.com/wailsapp/wails/v3'
const patchedVersion = 'v3.2.0'
const windowSource = path.join('pkg', 'application', 'webview_window_windows.go')
const fluidFontsSource = path.join('internal', 'fluidui', 'gpudraw', 'fonts.go')
const fluidFontCacheSource = path.join('internal', 'fluidui', 'gpudraw', 'font_cache.go')
const fluidTextSource = path.join('internal', 'fluidui', 'gpudraw', 'text.go')
const fluidColrSource = path.join('internal', 'fluidui', 'typesetting', 'font', 'opentype', 'tables', 'glyphs_colr_src.go')
const fluidWindowSource = path.join('pkg', 'fluidui', 'window', 'window.go')
const fluidWindowNativeSource = path.join('pkg', 'fluidui', 'window', 'window_native.go')
const fluidMarkdownSource = path.join('pkg', 'fluidui', 'markdown.go')
const fluidMarkdownSelectionSource = path.join('pkg', 'fluidui', 'markdown_selection.go')
const fluidDocumentMeasureSource = path.join('pkg', 'fluidui', 'document_measure.go')
const fluidRendererTextSource = path.join('pkg', 'fluidui', 'renderer_text.go')
const fluidStageScrollSource = path.join('internal', 'fluidui', 'stage', 'scroll.go')
const fluidScrollPhysicsSource = path.join('pkg', 'fluidui', 'scroll_physics.go')
const fluidMessageScrollerSource = path.join('pkg', 'fluidui', 'message_scroller.go')
const fluidWidgetInputSource = path.join('pkg', 'fluidui', 'widget_input.go')
const fluidCursorSource = path.join('pkg', 'fluidui', 'cursor.go')
const fluidSelectSource = path.join('pkg', 'fluidui', 'select.go')
const contextMenuTarget = path.join('internal', 'webview2', 'pkg', 'edge', 'context_menu.go')
const contextMenuTemplate = path.join(path.dirname(fileURLToPath(import.meta.url)), 'wails-edge-context-menu.go.tmpl')
const windowSourceHash = 'abce4b2649bf6a2e0b5537a4a855a2d16362446f5b958e0891007603248a4ffc'
const fluidFontsSourceHash = 'e84df0a2c1d63f69e08d4dd36054523b9546746b62ae4ae9210d2f01eb241747'
const fluidFontCacheSourceHash = '4ee54ddf322f23ab1c664da4d74f730842666140769b25f76de7d7728e89362a'
const fluidTextSourceHash = 'eaf19bd7c6fec8e2b6df42fae97bece83f8f27e94fb85c2611fca89a8fb2d2e0'
const fluidColrSourceHash = '4223b4ebcfb6db3d7cc99be96ae2463e2f0b7b946aec2041f03d8637effff244'
const fluidWindowSourceHash = '5fe9fbd5a52ff813b3b1bf7e554387f528321b0cc0b247bcd51c19fe3b9ed2b8'
const fluidWindowNativeSourceHash = '3460278a3ec416554b3793f48c20bf0bac6770e7f484809450e7013d921114d6'
const fluidMarkdownSourceHash = '5c0e12a1baefc35822631137db2df182c8d9f0e418f4a945741008ca1421cfcd'
const fluidMarkdownSelectionSourceHash = 'bfd3e1aa96de02aa1e64de8803e8aefb1001bf23320f7071083dcdf89f18d821'
const fluidDocumentMeasureSourceHash = 'f2655e5621934f0c20439d8bc8d3deeb1a3ab875a2856e2b8ff987dc5c7e9ace'
const fluidRendererTextSourceHash = '76888a90540c3710bc9ba25ada9726d9d77ae757e0fcae46005e50f99dccc438'
const fluidStageScrollSourceHash = '5dff1b6e2e092467bc24f1942f05bdbfb5a27d1e74133ddade175be80fe0a40b'
const fluidScrollPhysicsSourceHash = 'ecfd942278d43346af8ce4bee89bacf062557e386f96aaaa2f02fb1adfdb6c26'
const fluidMessageScrollerSourceHash = 'd7c5a8af808d5f8a13012e7b3f54710ce862384008ba1fd597c067846e86be0a'
const fluidWidgetInputSourceHash = '8982a4ce7cdaef99a8f1a8a707c9fd75d74831ae9c8f00851e99ac54da5cd5c2'
const fluidCursorSourceHash = '01ea30522d2a12573a110b83bc031cf393ae859d731aedef4eda4d3b90694c5c'
const fluidSelectSourceHash = '0d3e4ff2ec08bf7b3d44eff1194edcc341b8db9d653baf67ee62966420908dd6'
const focusCall = '\t\t\tw.restoreWebviewFocus()\n'

const setZoomOriginal = `func (w *windowsWebviewWindow) setZoom(zoom float64) {
\tzoom, ok := zoomFactor(zoom, w.parent.options.Frameless)
\tif !ok {
\t\treturn
\t}
\tw.chromium.PutZoomFactor(zoom)
}`

const setZoomPatched = `func (w *windowsWebviewWindow) setZoom(zoom float64) {
\tif zoom < 0.5 {
\t\tzoom = 0.5
\t}
\tif zoom > 3.0 {
\t\tzoom = 3.0
\t}
\tw.chromium.PutZoomFactor(zoom)
}`

const showMethodOriginal = `func (w *windowsWebviewWindow) show() {
\t// Always show the window container immediately (decouple from WebView state)
\t// This fixes issue #2861 where efficiency mode prevents window visibility
\tcommand := w32.SW_SHOW
\tif w.parent.options.ShowInactive {
\t\tcommand = w32.SW_SHOWNOACTIVATE
\t}
\tw32.ShowWindow(w.hwnd, command)
\tif w.parent.options.ShowInactive {
\t\tw32.SetWindowPos(w.hwnd, w32.HWND_BOTTOM, 0, 0, 0, 0, w32.SWP_NOMOVE|w32.SWP_NOSIZE|w32.SWP_NOACTIVATE)
\t} else if w.parent.options.NativeContent != nil && !w.windowShown {
\t\t// Showing does not take the foreground from what started a slow first frame. This
\t\t// succeeds where the process has the right to it, and does nothing where it has not.
\t\tw32.SetForegroundWindow(w.hwnd)
\t}
\tw.windowShown = true
\tw.showRequested = true
\tw.updateContentProtection()
\tif w.parent.options.NativeContent != nil {
\t\treturn
\t}

\t// Show WebView if navigation has completed
\tif w.webviewNavigationCompleted {
\t\tw.chromium.Show()
\t\t// Cancel timeout since we can show immediately
\t\tif w.visibilityTimeout != nil {
\t\t\tw.visibilityTimeout.Stop()
\t\t\tw.visibilityTimeout = nil
\t\t}
\t} else {
\t\t// Start timeout to show WebView if navigation is delayed (fallback for efficiency mode)
\t\tif w.visibilityTimeout == nil {
\t\t\tw.visibilityTimeout = time.AfterFunc(3*time.Second, func() {
\t\t\t\t// Show WebView even if navigation hasn't completed
\t\t\t\t// This prevents permanent invisibility in efficiency mode
\t\t\t\tif !w.webviewNavigationCompleted && w.chromium != nil {
\t\t\t\t\tw.chromium.Show()
\t\t\t\t}
\t\t\t\tw.visibilityTimeout = nil
\t\t\t})
\t\t}
\t}
}`

const showMethodPatched = `func isExternalWebURL(raw string) bool {
\tu, err := url.Parse(strings.TrimSpace(raw))
\tif err != nil || (u.Scheme != "http" && u.Scheme != "https") {
\t\treturn false
\t}
\thost := strings.ToLower(u.Hostname())
\treturn host != "" && host != "wails.localhost" && !strings.HasSuffix(host, ".wails.localhost")
}

func (w *windowsWebviewWindow) show() {
\t// Always show the window container immediately (decouple from WebView state)
\t// This fixes issue #2861 where efficiency mode prevents window visibility
\tcommand := w32.SW_SHOW
\tif w.parent.options.ShowInactive {
\t\tcommand = w32.SW_SHOWNOACTIVATE
\t}
\tw32.ShowWindow(w.hwnd, command)
\tif w.parent.options.ShowInactive && !w.parent.options.AlwaysOnTop {
\t\tw32.SetWindowPos(w.hwnd, w32.HWND_BOTTOM, 0, 0, 0, 0, w32.SWP_NOMOVE|w32.SWP_NOSIZE|w32.SWP_NOACTIVATE)
\t} else if w.parent.options.ShowInactive && w.parent.options.AlwaysOnTop {
\t\tw32.SetWindowPos(w.hwnd, w32.HWND_TOPMOST, 0, 0, 0, 0, w32.SWP_NOMOVE|w32.SWP_NOSIZE|w32.SWP_NOACTIVATE)
\t} else if w.parent.options.NativeContent != nil && !w.windowShown {
\t\tw32.SetForegroundWindow(w.hwnd)
\t}
\tw.windowShown = true
\tw.showRequested = true
\tw.updateContentProtection()
\tif w.parent.options.NativeContent != nil {
\t\treturn
\t}

\t// Show WebView if navigation has completed, or immediately for external web
\t// pages so Chromium paints progressively without background-tab throttling.
\tif w.webviewNavigationCompleted || (isExternalWebURL(w.parent.options.URL) && w.chromium != nil && w.chromium.GetController() != nil) {
\t\tw.chromium.Resize()
\t\tw.chromium.Show()
\t\t// Cancel timeout since we can show immediately
\t\tif w.visibilityTimeout != nil {
\t\t\tw.visibilityTimeout.Stop()
\t\t\tw.visibilityTimeout = nil
\t\t}
\t} else {
\t\t// Start timeout to show WebView if navigation is delayed (fallback for efficiency mode)
\t\tif w.visibilityTimeout == nil {
\t\t\tw.visibilityTimeout = time.AfterFunc(3*time.Second, func() {
\t\t\t\t// Marshal back to the STA UI thread so COM PutIsVisible succeeds.
\t\t\t\tInvokeAsync(func() {
\t\t\t\t\tif !w.webviewNavigationCompleted && w.windowShown && w.chromium != nil && w.chromium.GetController() != nil {
\t\t\t\t\t\tw.chromium.Show()
\t\t\t\t\t}
\t\t\t\t\tw.visibilityTimeout = nil
\t\t\t\t})
\t\t\t})
\t\t}
\t}
}`

const resourceFilterOriginal = `\tif err := chromium.AddWebResourceRequestedFilterWithError("*", edge.COREWEBVIEW2_WEB_RESOURCE_CONTEXT_ALL); err != nil {
\t\treturn w.setupChromiumConfigError(recovering, err)
\t}`

const resourceFilterPatched = `\tif isExternalWebURL(w.parent.options.URL) {
\t\t// External URL windows skip Wails runtime.Core injection, so mark runtimeLoaded
\t\t// immediately here; otherwise WebviewWindow.ExecJS queues forever in pendingJS.
\t\tw.parent.pendingJSMutex.Lock()
\t\tw.parent.runtimeLoaded = true
\t\tpendingExternalJS := w.parent.pendingJS
\t\tw.parent.pendingJS = nil
\t\tw.parent.pendingJSMutex.Unlock()
\t\tfor _, pending := range pendingExternalJS {
\t\t\tw.execJS(pending)
\t\t}
\t\tif strings.HasPrefix(w.parent.options.Name, "web-ai-") {
\t\t\tif w.parent.options.JS != "" {
\t\t\t\tchromium.Init(w.parent.options.JS)
\t\t\t}
\t\t\twinID := w.parent.id
\t\t\twinName := w.parent.options.Name
\t\t\tchromium.InstallExternalContextMenu(func(payloadJSON string) {
\t\t\t\tgo func() {
\t\t\t\t\twindowMessageBuffer <- &windowMessage{
\t\t\t\t\t\twindowId: winID,
\t\t\t\t\t\tmessage:  payloadJSON,
\t\t\t\t\t}
\t\t\t\t}()
\t\t\t})
\t\t\tglobalApplication.customEventProcessor.RegisterHook("astrorder:webai-internal", func(ev *CustomEvent) {
\t\t\t\traw, ok := ev.Data.(string)
\t\t\t\tif !ok || raw == "" {
\t\t\t\t\treturn
\t\t\t\t}
\t\t\t\tif strings.HasPrefix(raw, "targets|") {
\t\t\t\t\tedge.SetExternalContextTargetsJSON(strings.TrimPrefix(raw, "targets|"))
\t\t\t\t\tev.Cancel()
\t\t\t\t\treturn
\t\t\t\t}
\t\t\t\tif strings.HasPrefix(raw, "cmd|"+winName+"|") {
\t\t\t\t\tcmd := strings.TrimPrefix(raw, "cmd|"+winName+"|")
\t\t\t\t\tev.Cancel()
\t\t\t\t\tInvokeAsync(func() {
\t\t\t\t\t\tif w.parent.isDestroyed() || w.chromium == nil {
\t\t\t\t\t\t\treturn
\t\t\t\t\t\t}
\t\t\t\t\t\tswitch cmd {
\t\t\t\t\t\tcase "back":
\t\t\t\t\t\t\t_ = w.chromium.GoBack()
\t\t\t\t\t\tcase "forward":
\t\t\t\t\t\t\t_ = w.chromium.GoForward()
\t\t\t\t\t\tcase "suspend":
\t\t\t\t\t\t\tif !w.windowShown {
\t\t\t\t\t\t\t\t_ = w.chromium.TrySuspend()
\t\t\t\t\t\t\t}
\t\t\t\t\t\tcase "resume":
\t\t\t\t\t\t\t_ = w.chromium.Resume()
\t\t\t\t\t\tcase "theme-dark":
\t\t\t\t\t\t\tw.updateTheme(true)
\t\t\t\t\t\t\tw.setBackgroundColour(NewRGB(22, 24, 29))
\t\t\t\t\t\tcase "theme-light":
\t\t\t\t\t\t\tw.updateTheme(false)
\t\t\t\t\t\t\tw.setBackgroundColour(NewRGB(248, 247, 243))
\t\t\t\t\t\t}
\t\t\t\t\t})
\t\t\t\t}
\t\t\t})
\t\t}
\t} else {
\t\tif err := chromium.AddWebResourceRequestedFilterWithError("*", edge.COREWEBVIEW2_WEB_RESOURCE_CONTEXT_ALL); err != nil {
\t\t\treturn w.setupChromiumConfigError(recovering, err)
\t\t}
\t}`

const navigationStartingOriginal = `func (w *windowsWebviewWindow) navigationStarting(_ *edge.ICoreWebView2) {
\tw.setNonClientHitTestRegions(nil)
}`

const navigationStartingPatched = `func (w *windowsWebviewWindow) navigationStarting(_ *edge.ICoreWebView2) {
\tw.setNonClientHitTestRegions(nil)
\tif isExternalWebURL(w.parent.options.URL) && strings.HasPrefix(w.parent.options.Name, "web-ai-") && w.chromium != nil {
\t\tcanBack, canFwd := w.chromium.NavState()
\t\twinID := w.parent.id
\t\tpayload := fmt.Sprintf("{\\"type\\":\\"astrorder:webai-nav\\",\\"loading\\":true,\\"canGoBack\\":%v,\\"canGoForward\\":%v}", canBack, canFwd)
\t\tgo func() {
\t\t\twindowMessageBuffer <- &windowMessage{windowId: winID, message: payload}
\t\t}()
\t}
}`

const runtimeInjectOriginal = `\t// Inject runtime core and window-specific flags together so side-effect
\t// runtime modules see a consistent _wails configuration at startup.
\tjs := runtime.Core(globalApplication.impl.GetFlags(globalApplication.options))
\tjs += fmt.Sprintf(
\t\t"window._wails.flags.enableFileDrop = %v; window._wails.flags.nonClientRegionTracking = %v;",
\t\tw.parent.options.EnableFileDrop,
\t\tw.parent.options.Windows.WebView2CompositionHosting,
\t)
\tw.execJS(js)`

const runtimeInjectPatched = `\t// External web pages do not use Wails bindings; skipping runtime.Core
\t// injection avoids wasted JS execution and strict-CSP noise on third-party sites.
\tif !isExternalWebURL(w.parent.options.URL) {
\t\t// Inject runtime core and window-specific flags together so side-effect
\t\t// runtime modules see a consistent _wails configuration at startup.
\t\tjs := runtime.Core(globalApplication.impl.GetFlags(globalApplication.options))
\t\tjs += fmt.Sprintf(
\t\t\t"window._wails.flags.enableFileDrop = %v; window._wails.flags.nonClientRegionTracking = %v;",
\t\t\tw.parent.options.EnableFileDrop,
\t\t\tw.parent.options.Windows.WebView2CompositionHosting,
\t\t)
\t\tw.execJS(js)
\t} else if strings.HasPrefix(w.parent.options.Name, "web-ai-") && w.chromium != nil {
\t\tcanBack, canFwd := w.chromium.NavState()
\t\twinID := w.parent.id
\t\tpayload := fmt.Sprintf("{\\"type\\":\\"astrorder:webai-nav\\",\\"loading\\":false,\\"canGoBack\\":%v,\\"canGoForward\\":%v}", canBack, canFwd)
\t\tgo func() {
\t\t\twindowMessageBuffer <- &windowMessage{windowId: winID, message: payload}
\t\t}()
\t}`

const navVisibilityHackOriginal = `\t// Hack to make it visible: https://github.com/MicrosoftEdge/WebView2Feedback/issues/1077#issuecomment-825375026
\terr := w.chromium.Hide()
\tif err != nil {
\t\tglobalApplication.handleFatalError(err)
\t}
\terr = w.chromium.Show()
\tif err != nil {
\t\tglobalApplication.handleFatalError(err)
\t}`

const navVisibilityHackPatched = `\tif !(isExternalWebURL(w.parent.options.URL) && w.windowShown) {
\t\t// Hack to make it visible: https://github.com/MicrosoftEdge/WebView2Feedback/issues/1077#issuecomment-825375026
\t\terr := w.chromium.Hide()
\t\tif err != nil {
\t\t\tglobalApplication.handleFatalError(err)
\t\t}
\t\terr = w.chromium.Show()
\t\tif err != nil {
\t\t\tglobalApplication.handleFatalError(err)
\t\t}
\t}`

function replaceUnique(text, needle, replacement, label) {
  const parts = text.split(needle)
  if (parts.length !== 2) throw new Error(`Expected exactly one Wails ${label} block (found ${parts.length - 1})`)
  return parts.join(replacement)
}

// Wails 3.0.0 calls MoveFocus while WM_ACTIVATE is still being processed.
// With Windows Chinese IMEs this can put composition at the screen origin.
// Keep WM_SETFOCUS and the remaining keyboard-focus handling intact.
export function patchWailsActivation(source) {
  const digest = createHash('sha256').update(source).digest('hex')
  if (digest !== windowSourceHash) throw new Error(`Unexpected Wails ${patchedVersion} window source: ${digest}`)
  const parts = source.toString('utf8').split(focusCall)
  if (parts.length !== 3) throw new Error('Expected two Wails activation focus calls')
  return parts.join('')
}

// Wails 3.0.0 registers a wildcard "*" WebResourceRequested COM filter, hides
// the WebView2 controller until NavigationCompleted (throttling the renderer as
// a background tab and calling PutIsVisible off the STA thread after 3s), and
// injects Wails runtime.Core JS into every window — even embedded third-party
// HTTPS pages (e.g. ChatGPT, Gemini, Grok, NotebookLM). Bypass these hooks for
// external HTTP(S) windows so they run at native Edge speed with progressive
// paint and an unmodified Edge User-Agent.
export function patchWailsExternalWebviewPerf(sourceText) {
  let patched = replaceUnique(sourceText, setZoomOriginal, setZoomPatched, 'setZoom() lower bound')
  patched = replaceUnique(patched, showMethodOriginal, showMethodPatched, 'show() method')
  patched = replaceUnique(patched, resourceFilterOriginal, resourceFilterPatched, 'WebResourceRequested wildcard filter')
  patched = replaceUnique(patched, navigationStartingOriginal, navigationStartingPatched, 'navigationStarting() method')
  patched = replaceUnique(patched, runtimeInjectOriginal, runtimeInjectPatched, 'navigationCompleted runtime injection')
  patched = replaceUnique(patched, navVisibilityHackOriginal, navVisibilityHackPatched, 'navigationCompleted visibility toggle')
  return patched
}

const fluidFontsImportOriginal = `\t"os"
\t"slices"
\t"unicode"`

const fluidFontsImportPatched = `\t"os"
\t"path/filepath"
\t"runtime"
\t"slices"
\t"strings"
\t"unicode"`

const fluidFontsLoadOriginal = `func (f *fontFallback) load(file FontFile) (*text.GoTextFaceSource, error) {
\tif source, ok := f.files[file]; ok {
\t\treturn source, nil
\t}
\tsource, err := f.loadSource(file)
\tif err != nil {
\t\treturn nil, err
\t}
\tif err := f.registerHinting(source, file); err != nil {
\t\treturn nil, err
\t}

\tf.files[file] = source
\treturn source, nil
}`

const fluidFontsLoadPatched = `func canonicalFontFileKey(file FontFile) FontFile {
\tif runtime.GOOS == "windows" && filepath.IsAbs(file.Path) {
\t\tfile.Path = strings.ToLower(filepath.Clean(file.Path))
\t}
\treturn file
}

func (f *fontFallback) load(file FontFile) (*text.GoTextFaceSource, error) {
\tkey := canonicalFontFileKey(file)
\tif source, ok := f.files[key]; ok {
\t\treturn source, nil
\t}
\tsource, err := f.loadSource(file)
\tif err != nil {
\t\treturn nil, err
\t}
\tif err := f.registerHinting(source, file); err != nil {
\t\treturn nil, err
\t}

\tf.files[key] = source
\treturn source, nil
}`

const fluidFontsSystemSourceOriginal = `func (f *fontFallback) systemSource(location fontscan.Location) *text.GoTextFaceSource {
\tfile := FontFile{Path: location.File, Index: int(location.Index)}
\tsource, err := f.load(file)
\tif err != nil {
\t\tf.err = errors.Join(f.err, fmt.Errorf("system fallback font %q: %w", location.File, err))
\t\tf.files[file] = nil // Do not retry a broken file during each layout.
\t\treturn nil
\t}
\treturn source
}

func (f *fontFallback) sourceForSystemFace(face *font.Face) *text.GoTextFaceSource {
\tif face == nil || face.Font == nil {
\t\treturn nil
\t}
\tlocation := f.system.FontLocation(face.Font)
\tif location.File == "" {
\t\treturn nil // Unknown fonts must not alias the same empty cache key.
\t}
\tfile := FontFile{Path: location.File, Index: int(location.Index)}
\tif source, ok := f.files[file]; ok {
\t\treturn source
\t}
\t// Font tables are immutable; the constructor allocates a fresh mutable
\t// Face and source caches, isolating variations and bitmap sizing.
\tsource, err := text.NewGoTextFaceSourceFromFont(face.Font)
\tif err == nil {
\t\terr = f.registerHinting(source, file)
\t}
\tif err != nil {
\t\tf.err = errors.Join(f.err, fmt.Errorf("system fallback font %q: %w", location.File, err))
\t\tf.files[file] = nil
\t\treturn nil
\t}
\tf.files[file] = source
\treturn source
}`

const fluidFontsSystemSourcePatched = `func (f *fontFallback) systemSource(location fontscan.Location) *text.GoTextFaceSource {
\tfile := FontFile{Path: location.File, Index: int(location.Index)}
\tsource, err := f.load(file)
\tif err != nil {
\t\tf.err = errors.Join(f.err, fmt.Errorf("system fallback font %q: %w", location.File, err))
\t\tf.files[canonicalFontFileKey(file)] = nil // Do not retry a broken file during each layout.
\t\treturn nil
\t}
\treturn source
}

func (f *fontFallback) sourceForSystemFace(face *font.Face) *text.GoTextFaceSource {
\tif face == nil || face.Font == nil {
\t\treturn nil
\t}
\tlocation := f.system.FontLocation(face.Font)
\tif location.File == "" {
\t\treturn nil // Unknown fonts must not alias the same empty cache key.
\t}
\tfile := FontFile{Path: location.File, Index: int(location.Index)}
\tkey := canonicalFontFileKey(file)
\tif source, ok := f.files[key]; ok {
\t\treturn source
\t}
\t// Font tables are immutable; the constructor allocates a fresh mutable
\t// Face and source caches, isolating variations and bitmap sizing.
\tsource, err := text.NewGoTextFaceSourceFromFont(face.Font)
\tif err == nil {
\t\terr = f.registerHinting(source, file)
\t}
\tif err != nil {
\t\tf.err = errors.Join(f.err, fmt.Errorf("system fallback font %q: %w", location.File, err))
\t\tf.files[key] = nil
\t\treturn nil
\t}
\tf.files[key] = source
\treturn source
}`

const fluidFontsPreferredQueryOriginal = `\tf.system.SetQuery(fontscan.Query{Families: families, Aspect: font.Aspect{Style: font.StyleNormal, Weight: font.Weight(weight), Stretch: font.StretchNormal}})`

const fluidFontsPreferredQueryPatched = `\t// Normalize fallback query weight to WeightNormal so rare symbols/emojis in
\t// headings do not load additional 40MB bold CJK font collections into RAM.
\tf.system.SetQuery(fontscan.Query{Families: families, Aspect: font.Aspect{Style: font.StyleNormal, Weight: font.WeightNormal, Stretch: font.StretchNormal}})`

const fluidFontsChooseSystemOriginal = `func (f *fontFallback) chooseSystem(cluster []rune, family fluidui.FontFamily, weight int, emoji bool) *text.GoTextFaceSource {
\tmonochrome, colored := f.preferredSystemSource(cluster, family, weight, emoji)
\tif monochrome != nil && (!emoji || colored) {
\t\treturn monochrome
\t}
\tfor _, fp := range f.matchingSystemFonts(cluster, weight) {
\t\tsource := f.systemSource(fp.Location)
\t\tif source == nil {
\t\t\tcontinue
\t\t}
\t\tsupported, colored := sourceSupports(source, cluster)
\t\tif !supported {
\t\t\tcontinue
\t\t}
\t\tif !emoji || colored {
\t\t\treturn source
\t\t}
\t\tif monochrome == nil {
\t\t\tmonochrome = source
\t\t}
\t}
\treturn monochrome
}`

const fluidFontsChooseSystemPatched = `func isEmojiFontFootprint(fp fontscan.Footprint) bool {
\tfam := strings.ToLower(fp.Family)
\tfile := strings.ToLower(fp.Location.File)
\treturn strings.Contains(fam, "emoji") || strings.Contains(file, "emoji") || strings.Contains(file, "emj")
}

func (f *fontFallback) chooseSystem(cluster []rune, family fluidui.FontFamily, weight int, emoji bool) *text.GoTextFaceSource {
\tmonochrome, colored := f.preferredSystemSource(cluster, family, weight, emoji)
\tif monochrome != nil && (!emoji || colored) {
\t\treturn monochrome
\t}
\t// On Windows 11, COLRv1 emoji glyphs in seguiemj.ttf report colored=false
\t// from GlyphSupport. Bound candidate probes, skip non-emoji text fonts when
\t// a monochrome emoji fallback already exists, and evict rejected probe fonts
\t// from f.files so one emoji never loads gigabytes of CJK fonts into RAM.
\tconst maxFallbackProbes = 8
\tprobed := 0
\tfor _, fp := range f.matchingSystemFonts(cluster, weight) {
\t\tif emoji && monochrome != nil && !isEmojiFontFootprint(fp) {
\t\t\tcontinue
\t\t}
\t\tif probed >= maxFallbackProbes {
\t\t\tbreak
\t\t}
\t\tprobed++
\t\tfile := canonicalFontFileKey(FontFile{Path: fp.Location.File, Index: int(fp.Location.Index)})
\t\t_, alreadyLoaded := f.files[file]
\t\tsource := f.systemSource(fp.Location)
\t\tif source == nil {
\t\t\tcontinue
\t\t}
\t\tsupported, colored := sourceSupports(source, cluster)
\t\tif !supported {
\t\t\tif !alreadyLoaded {
\t\t\t\tdelete(f.files, file)
\t\t\t}
\t\t\tcontinue
\t\t}
\t\tif !emoji || colored {
\t\t\treturn source
\t\t}
\t\tif monochrome == nil {
\t\t\tmonochrome = source
\t\t} else if !alreadyLoaded {
\t\t\tdelete(f.files, file)
\t\t}
\t}
\treturn monochrome
}`

const fluidWindowOptionsOriginal = `\t\tb, e := gpudraw.NewWithOptions(pw, ph, scale, gpudraw.Options{FontData: view.FontData, MonoFontData: view.MonoFontData, MonoBoldFontData: view.MonoBoldFontData, Smoothing: view.FontSmoothing, SystemFonts: true})`

const fluidWindowOptionsPatched = `\t\tb, e := gpudraw.NewWithOptions(pw, ph, scale, gpudraw.Options{FontData: view.FontData, BoldFontData: view.BoldFontData, MonoFontData: view.MonoFontData, MonoBoldFontData: view.MonoBoldFontData, Smoothing: view.FontSmoothing, SystemFonts: true, FontCache: &sharedFluidFontCache})`

const fluidWindowCacheDeclOriginal = `// What a window's frame has been asked to be. Zero is nothing yet.`

const fluidWindowCacheDeclPatched = `// sharedFluidFontCache shares weak-referenced immutable fallback font tables across FluidUI windows.
var sharedFluidFontCache gpudraw.FontCache

// What a window's frame has been asked to be. Zero is nothing yet.`

const fluidWindowFrameObserverOriginal = `\t\tif view.host.FrameObserver != nil {
\t\t\tview.host.FrameObserver(m)
\t\t}`

const fluidWindowFrameObserverPatched = `\t\tif view.onFrameMetrics != nil {
\t\t\tview.onFrameMetrics(m.Repainted, m.Partial, m.Width, m.Height, m.CPUSubmissionTime)
\t\t}
\t\tif view.host.FrameObserver != nil {
\t\t\tview.host.FrameObserver(m)
\t\t}`

const fluidWindowStructFieldOriginal = `\t// OnThemeFrame receives each theme shown while Theme changes, including the
\t// steps of a morph, for colours resolved ahead of paint.
\tOnThemeFrame func(fluidui.Theme)
\t// FontData optionally supplies the embedded primary text face. Empty uses Inter.
\tFontData []byte`

const fluidWindowStructFieldPatched = `\t// OnThemeFrame receives each theme shown while Theme changes, including the
\t// steps of a morph, for colours resolved ahead of paint.
\tOnThemeFrame   func(fluidui.Theme)
\tonFrameMetrics func(repainted, partial bool, width, height int, cpu time.Duration)
\t// FontData optionally supplies the embedded primary text face. Empty uses Inter.
\tFontData []byte
\t// BoldFontData optionally supplies a separate bold primary face for weight >= 600.
\tBoldFontData []byte`

const fluidWindowTypeDeclOriginal = `// ErrUnsupportedPlatform reports that the native Wails toolkit host is unavailable.`

const fluidWindowTypeDeclPatched = `// SetFrameMetricsHook registers a callback invoked after each GPU frame draw.
func (v *View) SetFrameMetricsHook(fn func(repainted, partial bool, width, height int, cpu time.Duration)) {
\tif v != nil {
\t\tv.onFrameMetrics = fn
\t}
}

// SetBoldFontData supplies a separate bold primary face for weight >= 600.
func (v *View) SetBoldFontData(data []byte) {
\tif v != nil {
\t\tv.BoldFontData = data
\t}
}

// ErrUnsupportedPlatform reports that the native Wails toolkit host is unavailable.`

export function patchWailsWindowsSource(source) {
  return patchWailsExternalWebviewPerf(patchWailsActivation(source))
}

const fluidFontsOptionsFieldOriginal = `\tFontData []byte
\t// MonoFontData and MonoBoldFontData replace the bundled monospace faces, the`

const fluidFontsOptionsFieldPatched = `\tFontData     []byte
\tBoldFontData []byte
\t// MonoFontData and MonoBoldFontData replace the bundled monospace faces, the`

const fluidFontsLoadBoldOriginal = `\tf, err := newFontCacheWithData(options.FontFile, options.FontData)
\tif err != nil {
\t\treturn nil, err
\t}`

const fluidFontsLoadBoldPatched = `\tf, err := newFontCacheWithData(options.FontFile, options.FontData)
\tif err != nil {
\t\treturn nil, err
\t}
\tif len(options.BoldFontData) > 0 {
\t\tif bold, boldErr := loadSharedEmbeddedPrimarySource(options.BoldFontData); boldErr == nil {
\t\t\tf.boldSource = bold
\t\t}
\t}`

const fluidFontsFallbackStructOriginal = `type fontFallback struct {
\thinted     *hintedFonts
\texplicit   []*text.GoTextFaceSource`

const fluidFontsFallbackStructPatched = `type fontFallback struct {
\thinted        *hintedFonts
\tprimarySource *text.GoTextFaceSource
\texplicit      []*text.GoTextFaceSource`

const fluidFontsInitFallbackOriginal = `\tf.fallback = &fontFallback{files: make(map[FontFile]*text.GoTextFaceSource), cache: options.FontCache, chosen: make(map[clusterFontKey]*text.GoTextFaceSource)}`

const fluidFontsInitFallbackPatched = `\tvar primaryFallback *text.GoTextFaceSource
\tif len(options.FontData) > 0 || options.FontFile != "" {
\t\tprimaryFallback = f.source
\t}
\tf.fallback = &fontFallback{primarySource: primaryFallback, files: make(map[FontFile]*text.GoTextFaceSource), cache: options.FontCache, chosen: make(map[clusterFontKey]*text.GoTextFaceSource)}`

const fluidFontsChooseOriginal = `func (f *fontFallback) choose(cluster []rune, family fluidui.FontFamily, weight int, emoji bool) *text.GoTextFaceSource {
\tfor _, source := range f.explicit {
\t\tif supported, _ := sourceSupports(source, cluster); supported {
\t\t\treturn source
\t\t}
\t}`

const fluidFontsChoosePatched = `func (f *fontFallback) choose(cluster []rune, family fluidui.FontFamily, weight int, emoji bool) *text.GoTextFaceSource {
\tfor _, source := range f.explicit {
\t\tif supported, _ := sourceSupports(source, cluster); supported {
\t\t\treturn source
\t\t}
\t}
\t// Reuse an already-loaded CJK primary face for monospace non-emoji text (e.g.
\t// Chinese comments in code blocks) instead of loading a second 100MB system CJK font.
\tif !emoji && family == fluidui.MonospaceFont && f.primarySource != nil {
\t\tif supported, _ := sourceSupports(f.primarySource, cluster); supported {
\t\t\treturn f.primarySource
\t\t}
\t}`

const fluidTextImportOriginal = `\t"sort"
\t"weak"

\t"github.com/wailsapp/wails/v3/internal/fluidui/assets"`

const fluidTextImportPatched = `\t"sort"
\t"sync"
\t"unsafe"
\t"weak"

\t"github.com/wailsapp/wails/v3/internal/fluidui/assets"
\t"github.com/wailsapp/wails/v3/internal/fluidui/typesetting/font"`

const fluidTextCacheStructOriginal = `type fontCache struct {
\tsource         *text.GoTextFaceSource
\tmono, monoBold *text.GoTextFaceSource`

const fluidTextCacheStructPatched = `type fontCache struct {
\tsource         *text.GoTextFaceSource
\tboldSource     *text.GoTextFaceSource
\tmono, monoBold *text.GoTextFaceSource`

const fluidTextCloseOriginal = `\tf.seen, f.faces, f.source, f.mono, f.monoBold = nil, nil, nil, nil, nil`
const fluidTextClosePatched = `\tf.seen, f.faces, f.source, f.boldSource, f.mono, f.monoBold = nil, nil, nil, nil, nil, nil`

const fluidTextFaceBoldOriginal = `\tsource := f.source
\tif f.family == fluidui.MonospaceFont {
\t\tsource = f.mono
\t\tif weight >= 600 {
\t\t\tsource = f.monoBold
\t\t}
\t}`

const fluidTextFaceBoldPatched = `\tsource := f.source
\tif f.family == fluidui.MonospaceFont {
\t\tsource = f.mono
\t\tif weight >= 600 {
\t\t\tsource = f.monoBold
\t\t}
\t} else if weight >= 600 && f.boldSource != nil {
\t\tsource = f.boldSource
\t}`

const fluidTextPrimaryOriginal = `func newFontCacheWithData(path string, embedded []byte) (*fontCache, error) {
\tdata, err := primaryFontDataWithEmbedded(path, embedded)
\tif err != nil {
\t\treturn nil, fmt.Errorf("read GPU font: %w", err)
\t}
\tsource, err := text.NewGoTextFaceSource(bytes.NewReader(data))
\tif err != nil {
\t\treturn nil, fmt.Errorf("parse GPU font: %w", err)
\t}
\tmono, err := text.NewGoTextFaceSource(bytes.NewReader(assets.IoskeleyMonoTermRegular))
\tif err != nil {
\t\treturn nil, fmt.Errorf("parse bundled Ioskeley Mono Term: %w", err)
\t}
\tmonoBold, err := text.NewGoTextFaceSource(bytes.NewReader(assets.IoskeleyMonoTermSemiBold))
\tif err != nil {
\t\treturn nil, fmt.Errorf("parse bundled Ioskeley Mono Term SemiBold: %w", err)
\t}`

const fluidTextPrimaryPatched = `type embeddedPrimaryKey struct {
\tptr  uintptr
\tsize int
}

var (
\tembeddedPrimaryMu    sync.Mutex
\tembeddedPrimaryCache = map[embeddedPrimaryKey]weak.Pointer[font.Font]{}
)

func loadSharedEmbeddedPrimarySource(embedded []byte) (*text.GoTextFaceSource, error) {
\tkey := embeddedPrimaryKey{ptr: uintptr(unsafe.Pointer(unsafe.SliceData(embedded))), size: len(embedded)}
\tembeddedPrimaryMu.Lock()
\tif wp, ok := embeddedPrimaryCache[key]; ok {
\t\tif parsed := wp.Value(); parsed != nil {
\t\t\tembeddedPrimaryMu.Unlock()
\t\t\treturn text.NewGoTextFaceSourceFromFont(parsed)
\t\t}
\t}
\tembeddedPrimaryMu.Unlock()
\tsource, err := text.NewGoTextFaceSourceAt(bytes.NewReader(embedded), 0)
\tif err != nil {
\t\treturn nil, err
\t}
\tif face, ok := source.UnsafeInternal().(*font.Face); ok && face != nil && face.Font != nil {
\t\tembeddedPrimaryMu.Lock()
\t\tembeddedPrimaryCache[key] = weak.Make(face.Font)
\t\tembeddedPrimaryMu.Unlock()
\t}
\treturn source, nil
}

func newFontCacheWithData(path string, embedded []byte) (*fontCache, error) {
\tvar (
\t\tsource *text.GoTextFaceSource
\t\terr    error
\t)
\tif len(embedded) > 0 {
\t\tsource, err = loadSharedEmbeddedPrimarySource(embedded)
\t} else {
\t\tvar data []byte
\t\tdata, err = primaryFontDataWithEmbedded(path, nil)
\t\tif err != nil {
\t\t\treturn nil, fmt.Errorf("read GPU font: %w", err)
\t\t}
\t\tsource, err = text.NewGoTextFaceSource(bytes.NewReader(data))
\t}
\tif err != nil {
\t\treturn nil, fmt.Errorf("parse GPU font: %w", err)
\t}
\tmono, err := loadSharedEmbeddedPrimarySource(assets.IoskeleyMonoTermRegular)
\tif err != nil {
\t\treturn nil, fmt.Errorf("parse bundled Ioskeley Mono Term: %w", err)
\t}
\tmonoBold, err := loadSharedEmbeddedPrimarySource(assets.IoskeleyMonoTermSemiBold)
\tif err != nil {
\t\treturn nil, fmt.Errorf("parse bundled Ioskeley Mono Term SemiBold: %w", err)
\t}`

const fluidFontCacheImportOriginal = `\t"path/filepath"
\t"runtime"
\t"sync"`

const fluidFontCacheImportPatched = `\t"path/filepath"
\t"runtime"
\t"strings"
\t"sync"`

const fluidFontCacheLocationOriginal = `func fontTableLocation(file FontFile, instance uint16) (fontTableKey, FontFile, error) {
\tkey := fontTableKey{FontFile: file, instance: instance}
\tif file.Path == "" || filepath.IsAbs(file.Path) {
\t\treturn key, file, nil
\t}`

const fluidFontCacheLocationPatched = `func fontTableLocation(file FontFile, instance uint16) (fontTableKey, FontFile, error) {
\tkey := fontTableKey{FontFile: file, instance: instance}
\tif file.Path == "" || filepath.IsAbs(file.Path) {
\t\tif runtime.GOOS == "windows" && file.Path != "" {
\t\t\tkey.Path = strings.ToLower(filepath.Clean(file.Path))
\t\t}
\t\treturn key, file, nil
\t}`

const fluidColrParseOriginal = `\tswitch header.Version {
\tcase 0:
\t\treturn COLR1{colr0: header}, nil
\tcase 1:
\t\tout, _, err := ParseCOLR1(src)
\t\treturn out, err`

const fluidColrParsePatched = `\tswitch header.Version {
\tcase 0:
\t\treturn COLR1{colr0: header}, nil
\tcase 1:
\t\t// FluidUI's GPU text renderer only rasterizes COLRv0 layer lists. When a
\t\t// dual-version emoji font (e.g. Windows 11 seguiemj.ttf) provides COLRv0
\t\t// records, skip parsing the ~32MB COLRv1 layer graph so color emoji render
\t\t// in full color without wasting heap or triggering fallback probes.
\t\tif header.numBaseGlyphRecords > 0 {
\t\t\treturn COLR1{colr0: header}, nil
\t\t}
\t\tout, _, err := ParseCOLR1(src)
\t\treturn out, err`

export function patchWailsFluidFonts(source) {
  const digest = createHash('sha256').update(source).digest('hex')
  if (digest !== fluidFontsSourceHash) throw new Error(`Unexpected Wails ${patchedVersion} FluidUI fonts source: ${digest}`)
  let patched = replaceUnique(source.toString('utf8'), fluidFontsImportOriginal, fluidFontsImportPatched, 'gpudraw/fonts.go imports')
  patched = replaceUnique(patched, fluidFontsOptionsFieldOriginal, fluidFontsOptionsFieldPatched, 'gpudraw/fonts.go Options.BoldFontData')
  patched = replaceUnique(patched, fluidFontsLoadBoldOriginal, fluidFontsLoadBoldPatched, 'gpudraw/fonts.go load BoldFontData')
  patched = replaceUnique(patched, fluidFontsFallbackStructOriginal, fluidFontsFallbackStructPatched, 'gpudraw/fonts.go fontFallback struct')
  patched = replaceUnique(patched, fluidFontsInitFallbackOriginal, fluidFontsInitFallbackPatched, 'gpudraw/fonts.go fontFallback init')
  patched = replaceUnique(patched, fluidFontsLoadOriginal, fluidFontsLoadPatched, 'gpudraw/fonts.go load()')
  patched = replaceUnique(patched, fluidFontsSystemSourceOriginal, fluidFontsSystemSourcePatched, 'gpudraw/fonts.go systemSource/sourceForSystemFace')
  patched = replaceUnique(patched, fluidFontsChooseOriginal, fluidFontsChoosePatched, 'gpudraw/fonts.go choose()')
  patched = replaceUnique(patched, fluidFontsChooseSystemOriginal, fluidFontsChooseSystemPatched, 'gpudraw/fonts.go chooseSystem()')
  patched = replaceUnique(patched, fluidFontsPreferredQueryOriginal, fluidFontsPreferredQueryPatched, 'gpudraw/fonts.go preferredSystemSource query weight')
  return patched
}

export function patchWailsFluidFontCache(source) {
  const digest = createHash('sha256').update(source).digest('hex')
  if (digest !== fluidFontCacheSourceHash) throw new Error(`Unexpected Wails ${patchedVersion} FluidUI font_cache source: ${digest}`)
  let patched = replaceUnique(source.toString('utf8'), fluidFontCacheImportOriginal, fluidFontCacheImportPatched, 'gpudraw/font_cache.go imports')
  patched = replaceUnique(patched, fluidFontCacheLocationOriginal, fluidFontCacheLocationPatched, 'gpudraw/font_cache.go Windows path case normalization')
  return patched
}

export function patchWailsFluidColr(source) {
  const digest = createHash('sha256').update(source).digest('hex')
  if (digest !== fluidColrSourceHash) throw new Error(`Unexpected Wails ${patchedVersion} FluidUI glyphs_colr source: ${digest}`)
  return replaceUnique(source.toString('utf8'), fluidColrParseOriginal, fluidColrParsePatched, 'tables/glyphs_colr_src.go COLRv0 fast path')
}

export function patchWailsFluidText(source) {
  const digest = createHash('sha256').update(source).digest('hex')
  if (digest !== fluidTextSourceHash) throw new Error(`Unexpected Wails ${patchedVersion} FluidUI text source: ${digest}`)
  let patched = replaceUnique(source.toString('utf8'), fluidTextImportOriginal, fluidTextImportPatched, 'gpudraw/text.go imports')
  patched = replaceUnique(patched, fluidTextCacheStructOriginal, fluidTextCacheStructPatched, 'gpudraw/text.go fontCache.boldSource')
  patched = replaceUnique(patched, fluidTextCloseOriginal, fluidTextClosePatched, 'gpudraw/text.go fontCache.close()')
  patched = replaceUnique(patched, fluidTextFaceBoldOriginal, fluidTextFaceBoldPatched, 'gpudraw/text.go fontCache.face() bold selection')
  patched = replaceUnique(patched, fluidTextPrimaryOriginal, fluidTextPrimaryPatched, 'gpudraw/text.go newFontCacheWithData()')
  return patched
}

export function patchWailsFluidWindow(source) {
  const digest = createHash('sha256').update(source).digest('hex')
  if (digest !== fluidWindowSourceHash) throw new Error(`Unexpected Wails ${patchedVersion} FluidUI window source: ${digest}`)
  let patched = replaceUnique(source.toString('utf8'), fluidWindowTypeDeclOriginal, fluidWindowTypeDeclPatched, 'window.go FrameMetrics type')
  patched = replaceUnique(patched, fluidWindowStructFieldOriginal, fluidWindowStructFieldPatched, 'window.go OnFrameMetrics field')
  return patched
}

export function patchWailsFluidWindowNative(source) {
  const digest = createHash('sha256').update(source).digest('hex')
  if (digest !== fluidWindowNativeSourceHash) throw new Error(`Unexpected Wails ${patchedVersion} FluidUI window_native source: ${digest}`)
  let patched = replaceUnique(source.toString('utf8'), fluidWindowCacheDeclOriginal, fluidWindowCacheDeclPatched, 'window_native.go shared font cache decl')
  patched = replaceUnique(patched, fluidWindowOptionsOriginal, fluidWindowOptionsPatched, 'window_native.go gpudraw.NewWithOptions')
  patched = replaceUnique(patched, fluidWindowFrameObserverOriginal, fluidWindowFrameObserverPatched, 'window_native.go OnFrameMetrics dispatch')
  return patched
}

const fluidMarkdownStructOriginal = `\tdocument markdownDocument
\tdirty    bool
\tlayout   *markdownLayout
\tonLink   func(string)`

const fluidMarkdownStructPatched = `\tdocument    markdownDocument
\tdirty       bool
\tlayout      *markdownLayout
\tlayoutCache []*markdownLayout
\tonLink      func(string)`

const fluidMarkdownSetTextOriginal = `\tv.dirty, v.layout = true, nil`
const fluidMarkdownSetTextPatched = `\tv.dirty, v.layout, v.layoutCache = true, nil, nil`

const fluidMarkdownMeasureOriginal = `func (v *MarkdownView) measure(ui *UI, _ *Widget, width, _ float64) (float64, float64) {
\tif !finite(width) || width <= 0 {
\t\twidth = 640
\t}
\tif v.dirty || v.layout == nil || math.Abs(v.layout.width-width) > .5 {
\t\tv.layout = v.buildLayout(ui, width)
\t\tv.dirty = false
\t\tv.clampSelection()
\t}
\tv.applyLinkLayout()
\treturn width, max(1, v.layout.height)
}`

const fluidMarkdownMeasurePatched = `func (v *MarkdownView) measure(ui *UI, _ *Widget, width, _ float64) (float64, float64) {
\tif !finite(width) || width <= 0 {
\t\twidth = 640
\t}
\tif v.dirty {
\t\tv.layoutCache = nil
\t\tv.layout = v.buildLayout(ui, width)
\t\tv.layoutCache = append(v.layoutCache, v.layout)
\t\tv.dirty = false
\t\tv.clampSelection()
\t\tv.applyLinkLayout()
\t\treturn width, max(1, v.layout.height)
\t}
\tif v.layout != nil && math.Abs(v.layout.width-width) <= .5 {
\t\treturn width, max(1, v.layout.height)
\t}
\t// Cache recent width layouts (up to 4) so multi-pass flex measurement
\t// (intrinsic pass vs final cross-axis width inside MessageScroller) never
\t// rebuilds every MarkdownView twice on every repaint frame.
\tfor _, cached := range v.layoutCache {
\t\tif math.Abs(cached.width-width) <= .5 {
\t\t\tv.layout = cached
\t\t\tif len(v.linkWidgets) > 0 || len(v.tableWidgets) > 0 {
\t\t\t\tv.applyLinkLayout()
\t\t\t}
\t\t\treturn width, max(1, v.layout.height)
\t\t}
\t}
\tlayout := v.buildLayout(ui, width)
\tif len(v.layoutCache) >= 4 {
\t\tcopy(v.layoutCache, v.layoutCache[1:])
\t\tv.layoutCache[len(v.layoutCache)-1] = layout
\t} else {
\t\tv.layoutCache = append(v.layoutCache, layout)
\t}
\tv.layout = layout
\tv.clampSelection()
\tv.applyLinkLayout()
\treturn width, max(1, v.layout.height)
}`

const fluidDocumentMeasureLimitOriginal = `\t\tif len(widths) < 512 {`
const fluidDocumentMeasureLimitPatched = `\t\tif len(widths) < 4096 {`

const fluidRendererTextImportOriginal = `import (
\t"reflect"
\t"weak"
)`

const fluidRendererTextImportPatched = `import (
\t"reflect"
\t"sync"
\t"weak"
)`

const fluidRendererTextMeasureOriginal = `// Document queries are immutable synthetic TextKind values with no parent.
// Keep both scoped callbacks even for backends that defer or decline them.
func (r *Renderer) measureDocumentText(text string, size float64, weight int, family FontFamily) (width, height float64) {
\tif family == "" {
\t\tfamily = SansFont
\t}
\tr.WithFontFamily(family, func() {
\t\tr.WithTextDirection(LeftToRight, func() {
\t\t\twidth, height = r.measureTextWidget(text, size, weight)
\t\t})
\t})
\treturn width, height
}`

const fluidRendererTextMeasurePatched = `type docTextMeasurement struct {
\trenderer           *Renderer
\ttext               string
\tsize               float64
\tweight             int
\twidth, height      float64
\tfontScope, measure func()
}

var docTextMeasurements = sync.Pool{New: func() any {
\tm := new(docTextMeasurement)
\tm.fontScope, m.measure = m.withDirection, m.measureText
\treturn m
}}

func (m *docTextMeasurement) withDirection() {
\tm.renderer.WithTextDirection(LeftToRight, m.measure)
}

func (m *docTextMeasurement) measureText() {
\tm.width, m.height = m.renderer.measureTextWidget(m.text, m.size, m.weight)
}

func releaseDocTextMeasurement(m *docTextMeasurement) {
\tm.renderer, m.text = nil, ""
\tm.width, m.height = 0, 0
\tdocTextMeasurements.Put(m)
}

// Document queries are immutable synthetic TextKind values with no parent.
// Use pooled pre-bound scope callbacks on synchronous GPU backends to avoid
// allocating two closures per rune during Markdown layout.
func (r *Renderer) measureDocumentText(text string, size float64, weight int, family FontFamily) (width, height float64) {
\tif family == "" {
\t\tfamily = SansFont
\t}
\tif scopes, ok := r.gpu.(gpuSynchronousScopes); r.gpu == nil || ok && scopes.SynchronousDrawingScopes(r.gpu) {
\t\tm := docTextMeasurements.Get().(*docTextMeasurement)
\t\tm.renderer, m.text, m.size, m.weight = r, text, size, weight
\t\tdefer releaseDocTextMeasurement(m)
\t\tr.WithFontFamily(family, m.fontScope)
\t\treturn m.width, m.height
\t}
\tr.WithFontFamily(family, func() {
\t\tr.WithTextDirection(LeftToRight, func() {
\t\t\twidth, height = r.measureTextWidget(text, size, weight)
\t\t})
\t})
\treturn width, height
}`

const fluidMarkdownBodyOriginal = `const markdownBodySize, markdownBodyLine = 14.0, 22.0`
const fluidMarkdownBodyPatched = `const markdownBodySize, markdownBodyLine = 14.5, 25.0`

const fluidMarkdownHeadingOriginal = `func markdownHeadingMetrics(level int) (size, line float64, weight int) {
\tswitch level {
\tcase 1:
\t\treturn 30, 38, 700
\tcase 2:
\t\treturn 25, 33, 650
\tcase 3:
\t\treturn 21, 28, 600
\tcase 4:
\t\treturn 18, 25, 600
\tcase 5:
\t\treturn 16, 23, 600
\tdefault:
\t\treturn 14, 21, 600
\t}
}`

const fluidMarkdownHeadingPatched = `func markdownHeadingMetrics(level int) (size, line float64, weight int) {
\tswitch level {
\tcase 1:
\t\treturn 21, 29, 700
\tcase 2:
\t\treturn 17.5, 25, 650
\tcase 3:
\t\treturn 15.5, 23, 600
\tcase 4:
\t\treturn 14.25, 21, 600
\tcase 5:
\t\treturn 13.5, 20, 600
\tdefault:
\t\treturn 13, 19, 600
\t}
}`

const fluidMarkdownWrapOriginal = `\t\twordWidth := c.measure(token.text, runSize, runWeight, family)
\t\tif hasContent && cursor+wordWidth > x+width {
\t\t\tflush()
\t\t\tnextBreak = markdownBreakJoin
\t\t}
\t\tif wordWidth > width && width > 0 {
\t\t\t// Break an oversized word at grapheme boundaries so it never paints
\t\t\t// outside the viewport.
\t\t\tfor _, r := range token.text {
\t\t\t\tpiece := string(r)
\t\t\t\tpieceWidth := c.measure(piece, runSize, runWeight, family)
\t\t\t\tif hasContent && cursor+pieceWidth > x+width {
\t\t\t\t\tflush()
\t\t\t\t\tnextBreak = markdownBreakJoin
\t\t\t\t}
\t\t\t\tadd(piece, token.span, pieceWidth)
\t\t\t}
\t\t\tcontinue
\t\t}`

const fluidMarkdownWrapPatched = `\t\twordWidth := c.measure(token.text, runSize, runWeight, family)
\t\thasBreakableCJK := false
\t\tfor _, r := range token.text {
\t\t\tif (r >= 0x2E80 && r <= 0x9FFF) || (r >= 0xF900 && r <= 0xFAFF) || (r >= 0xFF00 && r <= 0xFFEF) || (r >= 0x3000 && r <= 0x303F) {
\t\t\t\thasBreakableCJK = true
\t\t\t\tbreak
\t\t\t}
\t\t}
\t\tif width > 0 && (wordWidth > width || (hasBreakableCJK && hasContent && cursor+wordWidth > x+width)) {
\t\t\t// Flow CJK / oversized tokens directly into the remaining line width
\t\t\t// (preventing orphan line breaks after inline bold/code spans) and
\t\t\t// coalesce each visual line into a single shaped run with Kinsoku hanging punctuation.
\t\t\tvar buf strings.Builder
\t\t\tbufWidth := 0.0
\t\t\tflushBuf := func() {
\t\t\t\tif buf.Len() > 0 {
\t\t\t\t\tsegment := buf.String()
\t\t\t\t\tmeasured := c.measure(segment, runSize, runWeight, family)
\t\t\t\t\tif measured <= 0 {
\t\t\t\t\t\tmeasured = bufWidth
\t\t\t\t\t}
\t\t\t\t\tadd(segment, token.span, measured)
\t\t\t\t\tbuf.Reset()
\t\t\t\t\tbufWidth = 0
\t\t\t\t}
\t\t\t}
\t\t\tfor _, r := range token.text {
\t\t\t\tpiece := string(r)
\t\t\t\tpieceWidth := c.measure(piece, runSize, runWeight, family)
\t\t\t\tnoLineStart := strings.ContainsRune("，。：；、！？）》」】.,:;!?)]}", r)
\t\t\t\toverflows := cursor+bufWidth+pieceWidth > x+width
\t\t\t\tif overflows && noLineStart && cursor+bufWidth+pieceWidth <= x+width+pieceWidth*0.75 {
\t\t\t\t\toverflows = false
\t\t\t\t}
\t\t\t\tif (hasContent || buf.Len() > 0) && overflows {
\t\t\t\t\tflushBuf()
\t\t\t\t\tflush()
\t\t\t\t\tnextBreak = markdownBreakJoin
\t\t\t\t}
\t\t\t\tbuf.WriteRune(r)
\t\t\t\tbufWidth += pieceWidth
\t\t\t}
\t\t\tflushBuf()
\t\t\tcontinue
\t\t}
\t\tif hasContent && cursor+wordWidth > x+width {
\t\t\tflush()
\t\t\tnextBreak = markdownBreakJoin
\t\t}`

const fluidMarkdownPaintOriginal = `func (v *MarkdownView) paint(r *Renderer, _ *Widget, bounds Rect) {
\tif v.layout == nil {
\t\treturn
\t}
\tfocus := v.focusedLink()
\tr.clip(bounds, 0, func() {
\t\tfor _, box := range v.layout.boxes {
\t\t\trect := offsetMarkdownRect(box.rect, bounds)
\t\t\tswitch box.kind {
\t\t\tcase markdownBoxCode, markdownBoxInlineCode:
\t\t\t\tr.Fill(rect, box.radius, r.Theme.Muted)
\t\t\tcase markdownBoxQuote:
\t\t\t\tr.Fill(rect, 0, r.Theme.Border)
\t\t\tcase markdownBoxRule, markdownBoxTableBorder:
\t\t\t\tr.Fill(rect, 0, r.Theme.Border)
\t\t\tcase markdownBoxTableHeader:
\t\t\t\tr.Fill(rect, 0, r.Theme.Muted)
\t\t\tcase markdownBoxTaskOpen, markdownBoxTaskDone:
\t\t\t\tr.Checkbox(rect, State{Checked: box.kind == markdownBoxTaskDone, Disabled: true})
\t\t\t}
\t\t}
\t\tfor index, table := range v.layout.tables {
\t\t\tif index >= len(v.tableWidgets) || v.ui.focused != v.tableWidgets[index].ID || index >= len(v.tableStates) {
\t\t\t\tcontinue
\t\t\t}
\t\t\trect := table.cellRect(v.tableStates[index].row, v.tableStates[index].col)
\t\t\tif rect.W > 0 && rect.H > 0 {
\t\t\t\tr.Fill(offsetMarkdownRect(rect, bounds), 3, alpha(r.Theme.Primary, .12))
\t\t\t}
\t\t}
\t\tv.paintSelection(r, bounds)
\t\tfor _, block := range v.layout.code {
\t\t\tv.paintCode(r, block, bounds)
\t\t}
\t\tfor _, image := range v.layout.images {
\t\t\tv.paintImage(r, image, bounds)
\t\t}
\t\tfor _, line := range v.layout.lines {
\t\t\tfor _, run := range line.runs {
\t\t\t\tv.paintRun(r, line, run, focus, bounds)
\t\t\t}
\t\t}
\t\tv.paintCaret(r, bounds)
\t})
}`

const fluidMarkdownPaintPatched = `func (v *MarkdownView) paint(r *Renderer, _ *Widget, bounds Rect) {
\tif v.layout == nil {
\t\treturn
\t}
\tcull := v.ui != nil && v.ui.Viewport.H > 0
\tminY, maxY := -48.0, 0.0
\tif cull {
\t\tmaxY = v.ui.Viewport.H + 48.0
\t\tif bounds.Y+bounds.H < minY || bounds.Y > maxY {
\t\t\treturn
\t\t}
\t}
\tfocus := v.focusedLink()
\tr.clip(bounds, 0, func() {
\t\tfor _, box := range v.layout.boxes {
\t\t\trect := offsetMarkdownRect(box.rect, bounds)
\t\t\tif cull && (rect.Y+rect.H < minY || rect.Y > maxY) {
\t\t\t\tcontinue
\t\t\t}
\t\t\tswitch box.kind {
\t\t\tcase markdownBoxCode, markdownBoxInlineCode:
\t\t\t\tr.Fill(rect, box.radius, r.Theme.Muted)
\t\t\tcase markdownBoxQuote:
\t\t\t\tr.Fill(rect, 0, r.Theme.Border)
\t\t\tcase markdownBoxRule, markdownBoxTableBorder:
\t\t\t\tr.Fill(rect, 0, r.Theme.Border)
\t\t\tcase markdownBoxTableHeader:
\t\t\t\tr.Fill(rect, 0, r.Theme.Muted)
\t\t\tcase markdownBoxTaskOpen, markdownBoxTaskDone:
\t\t\t\tr.Checkbox(rect, State{Checked: box.kind == markdownBoxTaskDone, Disabled: true})
\t\t\t}
\t\t}
\t\tfor index, table := range v.layout.tables {
\t\t\tif index >= len(v.tableWidgets) || v.ui.focused != v.tableWidgets[index].ID || index >= len(v.tableStates) {
\t\t\t\tcontinue
\t\t\t}
\t\t\trect := table.cellRect(v.tableStates[index].row, v.tableStates[index].col)
\t\t\tif rect.W > 0 && rect.H > 0 {
\t\t\t\tr.Fill(offsetMarkdownRect(rect, bounds), 3, alpha(r.Theme.Primary, .12))
\t\t\t}
\t\t}
\t\tv.paintSelection(r, bounds)
\t\tfor _, block := range v.layout.code {
\t\t\tv.paintCodeCulled(r, block, bounds, cull, minY, maxY)
\t\t}
\t\tfor _, image := range v.layout.images {
\t\t\tif cull && (bounds.Y+image.rect.Y+image.rect.H < minY || bounds.Y+image.rect.Y > maxY) {
\t\t\t\tcontinue
\t\t\t}
\t\t\tv.paintImage(r, image, bounds)
\t\t}
\t\tfor _, line := range v.layout.lines {
\t\t\tif cull && (bounds.Y+line.y+line.h < minY || bounds.Y+line.y > maxY) {
\t\t\t\tcontinue
\t\t\t}
\t\t\tfor _, run := range line.runs {
\t\t\t\tv.paintRun(r, line, run, focus, bounds)
\t\t\t}
\t\t}
\t\tv.paintCaret(r, bounds)
\t})
}`

const fluidMarkdownPaintCodeOriginal = `func (v *MarkdownView) paintCode(r *Renderer, block markdownCodeBlock, origin Rect) {
\tr.WithFontFamily(MonospaceFont, func() {
\t\tfor _, line := range block.lines {
\t\t\tif line.text == "" {
\t\t\t\tcontinue
\t\t\t}
\t\t\tr.widgetSyntaxText(block.syntax, Rect{origin.X + block.x, origin.Y + line.y, block.w, 19}, line.text, line.offset, 13, 400, r.Theme.Foreground)
\t\t}
\t})
}`

const fluidMarkdownPaintCodePatched = `func (v *MarkdownView) paintCodeCulled(r *Renderer, block markdownCodeBlock, origin Rect, cull bool, minY, maxY float64) {
\tif len(block.lines) == 0 {
\t\treturn
\t}
\tif cull {
\t\tfirstY := origin.Y + block.lines[0].y
\t\tlastBottom := origin.Y + block.lines[len(block.lines)-1].y + 19
\t\tif lastBottom < minY || firstY > maxY {
\t\t\treturn
\t\t}
\t}
\tr.WithFontFamily(MonospaceFont, func() {
\t\tfor _, line := range block.lines {
\t\t\tif line.text == "" {
\t\t\t\tcontinue
\t\t\t}
\t\t\ty := origin.Y + line.y
\t\t\tif cull && (y+19 < minY || y > maxY) {
\t\t\t\tcontinue
\t\t\t}
\t\t\tr.widgetSyntaxText(block.syntax, Rect{origin.X + block.x, y, block.w, 19}, line.text, line.offset, 13, 400, r.Theme.Foreground)
\t\t}
\t})
}`

const fluidMarkdownSelectionOriginal = `func markdownSelectLineForRuns(runs []markdownRun, y, lineHeight float64, brk markdownLineBreak, measure func(string, float64, int, FontFamily) float64, srcStart, srcEnd int, srcOK bool) markdownSelectLine {
\tline := markdownSelectLine{y: y, h: lineHeight, breakKind: brk, srcStart: srcStart, srcEnd: srcEnd, srcOK: srcOK}
\tvar text strings.Builder
\tfor _, run := range runs {
\t\tif run.text == "" {
\t\t\tcontinue
\t\t}
\t\tif len(line.boundaries) == 0 {
\t\t\tline.boundaries = append(line.boundaries, run.x)
\t\t}
\t\tprefix := ""
\t\tfor _, r := range run.text {
\t\t\ttext.WriteRune(r)
\t\t\tprefix += string(r)
\t\t\tline.boundaries = append(line.boundaries, run.x+measure(prefix, run.size, run.weight, run.family))
\t\t}
\t}
\tline.text = text.String()
\tif len(line.boundaries) == 0 {
\t\tline.boundaries = append(line.boundaries, 0)
\t}
\treturn line
}

func markdownSelectLineForCode(text string, x, y, lineHeight float64, brk markdownLineBreak, measure func(string, float64, int, FontFamily) float64, srcStart, srcEnd int, srcOK bool) markdownSelectLine {
\tline := markdownSelectLine{y: y, h: lineHeight, text: text, breakKind: brk, srcStart: srcStart, srcEnd: srcEnd, srcOK: srcOK}
\tline.boundaries = make([]float64, 0, utf8.RuneCountInString(text)+1)
\tline.boundaries = append(line.boundaries, x)
\tprefix := ""
\tfor _, r := range text {
\t\tprefix += string(r)
\t\tline.boundaries = append(line.boundaries, x+measure(prefix, 13, 400, MonospaceFont))
\t}
\treturn line
}`

const fluidMarkdownSelectionPatched = `func isIndependentAdvanceRune(r rune) bool {
\treturn (r >= 0x2E80 && r <= 0x9FFF) || (r >= 0xF900 && r <= 0xFAFF) || (r >= 0xFF00 && r <= 0xFFEF)
}

func markdownSelectLineForRuns(runs []markdownRun, y, lineHeight float64, brk markdownLineBreak, measure func(string, float64, int, FontFamily) float64, srcStart, srcEnd int, srcOK bool) markdownSelectLine {
\tline := markdownSelectLine{y: y, h: lineHeight, breakKind: brk, srcStart: srcStart, srcEnd: srcEnd, srcOK: srcOK}
\tvar text strings.Builder
\tfor _, run := range runs {
\t\tif run.text == "" {
\t\t\tcontinue
\t\t}
\t\tif len(line.boundaries) == 0 {
\t\t\tline.boundaries = append(line.boundaries, run.x)
\t\t}
\t\tsegX := run.x
\t\tsegStart := -1
\t\tfor i, r := range run.text {
\t\t\ttext.WriteRune(r)
\t\t\tif isIndependentAdvanceRune(r) {
\t\t\t\tif segStart >= 0 {
\t\t\t\t\tsegX += measure(run.text[segStart:i], run.size, run.weight, run.family)
\t\t\t\t\tsegStart = -1
\t\t\t\t}
\t\t\t\tsegX += measure(string(r), run.size, run.weight, run.family)
\t\t\t\tline.boundaries = append(line.boundaries, segX)
\t\t\t\tcontinue
\t\t\t}
\t\t\tif segStart < 0 {
\t\t\t\tsegStart = i
\t\t\t}
\t\t\tnext := i + utf8.RuneLen(r)
\t\t\tline.boundaries = append(line.boundaries, segX+measure(run.text[segStart:next], run.size, run.weight, run.family))
\t\t}
\t}
\tline.text = text.String()
\tif len(line.boundaries) == 0 {
\t\tline.boundaries = append(line.boundaries, 0)
\t}
\treturn line
}

func markdownSelectLineForCode(text string, x, y, lineHeight float64, brk markdownLineBreak, measure func(string, float64, int, FontFamily) float64, srcStart, srcEnd int, srcOK bool) markdownSelectLine {
\tline := markdownSelectLine{y: y, h: lineHeight, text: text, breakKind: brk, srcStart: srcStart, srcEnd: srcEnd, srcOK: srcOK}
\tline.boundaries = make([]float64, 0, utf8.RuneCountInString(text)+1)
\tline.boundaries = append(line.boundaries, x)
\tcurX := x
\tfor _, r := range text {
\t\tcurX += measure(string(r), 13, 400, MonospaceFont)
\t\tline.boundaries = append(line.boundaries, curX)
\t}
\treturn line
}`

const fluidStageScrollNativeOriginal = `\t} else if !e.Precise {
\t\tdx *= 40
\t\tdy *= 40
\t}`

const fluidStageScrollNativePatched = `\t} else if !e.Precise {
\t\tdx *= 96
\t\tdy *= 96
\t}`

const fluidStageScrollWheelOriginal = `\tg.UI.Wheel(float64(x), float64(y), -dx*40, -dy*40)`
const fluidStageScrollWheelPatched = `\tg.UI.Wheel(float64(x), float64(y), -dx*96, -dy*96)`

const fluidScrollElasticOriginal = `func scrollElastic(w *Widget, horizontal bool, limits ScrollOffset) bool {
\to := scrollOptions(w)
\tmode, automatic := o.VerticalElasticity, limits.Y > 0 || limits.X == 0 || o.PullToRefresh
\tif horizontal {
\t\tmode, automatic = o.HorizontalElasticity, limits.X > 0
\t}
\treturn mode == ScrollElasticAllowed || (mode == ScrollElasticAutomatic && automatic)
}`

const fluidScrollElasticPatched = `func scrollElastic(w *Widget, horizontal bool, limits ScrollOffset) bool {
\to := scrollOptions(w)
\t// Disable automatic macOS-style rubber-band overscroll on Windows desktop
\t// wheel scrolling unless PullToRefresh or ScrollElasticAllowed is requested.
\tif !horizontal && o.PullToRefresh {
\t\treturn o.VerticalElasticity != ScrollElasticNone
\t}
\tmode := o.VerticalElasticity
\tif horizontal {
\t\tmode = o.HorizontalElasticity
\t}
\treturn mode == ScrollElasticAllowed
}`

const fluidMessageScrollerPrependOriginal = `\t\tinsert := start
\t\tif len(s.messages) > 0 {
\t\t\tfor i, w := range s.ui.widgets[:start] {
\t\t\t\tif w.ID == s.messages[0] {
\t\t\t\t\tinsert = i
\t\t\t\t\tbreak
\t\t\t\t}
\t\t\t}
\t\t}`

const fluidMessageScrollerPrependPatched = `\t\tinsert := start
\t\tfor _, existingID := range s.messages {
\t\t\tif s.ui.byID[existingID] == nil {
\t\t\t\tcontinue
\t\t\t}
\t\t\tfor i, w := range s.ui.widgets[:start] {
\t\t\t\tif w.ID == existingID {
\t\t\t\t\tinsert = i
\t\t\t\t\tbreak
\t\t\t\t}
\t\t\t}
\t\t\tif insert < start {
\t\t\t\tbreak
\t\t\t}
\t\t}`

const fluidWidgetAcceptsInputOriginal = `func (w *Widget) acceptsInput() bool {
\treturn w.customInteractive() || !isDecoration(w.Kind) || w.Draggable || w.OnPointer != nil || w.OnKey != nil ||
\t\tw.Motion != nil && (w.Motion.Drag != nil || w.Motion.WhileHover.HasAny() || w.Motion.WhileTap.HasAny())
}`

const fluidWidgetAcceptsInputPatched = `func (w *Widget) acceptsInput() bool {
\treturn w.customInteractive() || !isDecoration(w.Kind) || w.Draggable || w.Trigger != "" || w.CloseTarget != "" || w.OnPointer != nil || w.OnKey != nil ||
\t\tw.Motion != nil && (w.Motion.Drag != nil || w.Motion.WhileHover.HasAny() || w.Motion.WhileTap.HasAny())
}`

const fluidCursorTriggerOriginal = `\tif w.Draggable {
\t\treturn CursorGrab
\t}
\tswitch w.Kind {`

const fluidCursorTriggerPatched = `\tif w.Draggable {
\t\treturn CursorGrab
\t}
\tif w.Trigger != "" || w.CloseTarget != "" {
\t\treturn CursorPointer
\t}
\tswitch w.Kind {`

const fluidSelectPopupWidthOriginal = `\tif w.Kind == DropdownKind && (w.PopupBounds.W <= 0 || w.PopupBounds.H <= 0) {
\t\tb.W = max(b.W, ui.menuNaturalWidth(w.Options, ui.menuFontSize(w)))
\t}`

const fluidSelectPopupWidthPatched = `\tif (w.Kind == DropdownKind || w.Kind == SelectKind) && (w.PopupBounds.W <= 0 || w.PopupBounds.H <= 0) {
\t\tnatW := ui.menuNaturalWidth(w.Options, ui.menuFontSize(w))
\t\tif w.Kind == SelectKind {
\t\t\tnatW += 36
\t\t\tif natW > 380 {
\t\t\t\tnatW = 380
\t\t\t}
\t\t}
\t\tb.W = max(b.W, natW)
\t}`

export function patchWailsFluidMarkdown(source) {
  const digest = createHash('sha256').update(source).digest('hex')
  if (digest !== fluidMarkdownSourceHash) throw new Error(`Unexpected Wails ${patchedVersion} FluidUI markdown source: ${digest}`)
  let patched = replaceUnique(source.toString('utf8'), fluidMarkdownStructOriginal, fluidMarkdownStructPatched, 'markdown.go layoutCache field')
  patched = replaceUnique(patched, fluidMarkdownSetTextOriginal, fluidMarkdownSetTextPatched, 'markdown.go SetText cache reset')
  patched = replaceUnique(patched, fluidMarkdownMeasureOriginal, fluidMarkdownMeasurePatched, 'markdown.go multi-width layout cache')
  patched = replaceUnique(patched, fluidMarkdownBodyOriginal, fluidMarkdownBodyPatched, 'markdown.go body typography')
  patched = replaceUnique(patched, fluidMarkdownHeadingOriginal, fluidMarkdownHeadingPatched, 'markdown.go heading metrics')
  patched = replaceUnique(patched, fluidMarkdownWrapOriginal, fluidMarkdownWrapPatched, 'markdown.go CJK run coalescing')
  patched = replaceUnique(patched, fluidMarkdownPaintOriginal, fluidMarkdownPaintPatched, 'markdown.go viewport culling')
  patched = replaceUnique(patched, fluidMarkdownPaintCodeOriginal, fluidMarkdownPaintCodePatched, 'markdown.go culled code paint')
  return patched
}

export function patchWailsFluidDocumentMeasure(source) {
  const digest = createHash('sha256').update(source).digest('hex')
  if (digest !== fluidDocumentMeasureSourceHash) throw new Error(`Unexpected Wails ${patchedVersion} FluidUI document_measure source: ${digest}`)
  return replaceUnique(source.toString('utf8'), fluidDocumentMeasureLimitOriginal, fluidDocumentMeasureLimitPatched, 'document_measure.go CJK width cache cap')
}

export function patchWailsFluidRendererText(source) {
  const digest = createHash('sha256').update(source).digest('hex')
  if (digest !== fluidRendererTextSourceHash) throw new Error(`Unexpected Wails ${patchedVersion} FluidUI renderer_text source: ${digest}`)
  let patched = replaceUnique(source.toString('utf8'), fluidRendererTextImportOriginal, fluidRendererTextImportPatched, 'renderer_text.go imports')
  patched = replaceUnique(patched, fluidRendererTextMeasureOriginal, fluidRendererTextMeasurePatched, 'renderer_text.go pooled measureDocumentText')
  return patched
}

export function patchWailsFluidMarkdownSelection(source) {
  const digest = createHash('sha256').update(source).digest('hex')
  if (digest !== fluidMarkdownSelectionSourceHash) throw new Error(`Unexpected Wails ${patchedVersion} FluidUI markdown_selection source: ${digest}`)
  return replaceUnique(source.toString('utf8'), fluidMarkdownSelectionOriginal, fluidMarkdownSelectionPatched, 'markdown_selection.go O(N) CJK & code boundaries')
}

export function patchWailsFluidStageScroll(source) {
  const digest = createHash('sha256').update(source).digest('hex')
  if (digest !== fluidStageScrollSourceHash) throw new Error(`Unexpected Wails ${patchedVersion} FluidUI stage/scroll source: ${digest}`)
  let patched = replaceUnique(source.toString('utf8'), fluidStageScrollNativeOriginal, fluidStageScrollNativePatched, 'stage/scroll.go native discrete wheel step')
  patched = replaceUnique(patched, fluidStageScrollWheelOriginal, fluidStageScrollWheelPatched, 'stage/scroll.go fallback wheel step')
  return patched
}

export function patchWailsFluidScrollPhysics(source) {
  const digest = createHash('sha256').update(source).digest('hex')
  if (digest !== fluidScrollPhysicsSourceHash) throw new Error(`Unexpected Wails ${patchedVersion} FluidUI scroll_physics source: ${digest}`)
  return replaceUnique(source.toString('utf8'), fluidScrollElasticOriginal, fluidScrollElasticPatched, 'scroll_physics.go disable automatic overscroll')
}

export function patchWailsFluidMessageScroller(source) {
  const digest = createHash('sha256').update(source).digest('hex')
  if (digest !== fluidMessageScrollerSourceHash) throw new Error(`Unexpected Wails ${patchedVersion} FluidUI message_scroller source: ${digest}`)
  return replaceUnique(source.toString('utf8'), fluidMessageScrollerPrependOriginal, fluidMessageScrollerPrependPatched, 'message_scroller.go Prepend first-alive anchor')
}

export function patchWailsFluidWidgetInput(source) {
  const digest = createHash('sha256').update(source).digest('hex')
  if (digest !== fluidWidgetInputSourceHash) throw new Error(`Unexpected Wails ${patchedVersion} FluidUI widget_input source: ${digest}`)
  return replaceUnique(source.toString('utf8'), fluidWidgetAcceptsInputOriginal, fluidWidgetAcceptsInputPatched, 'widget_input.go Trigger acceptsInput')
}

export function patchWailsFluidCursor(source) {
  const digest = createHash('sha256').update(source).digest('hex')
  if (digest !== fluidCursorSourceHash) throw new Error(`Unexpected Wails ${patchedVersion} FluidUI cursor source: ${digest}`)
  return replaceUnique(source.toString('utf8'), fluidCursorTriggerOriginal, fluidCursorTriggerPatched, 'cursor.go Trigger pointer cursor')
}

export function patchWailsFluidSelect(source) {
  const digest = createHash('sha256').update(source).digest('hex')
  if (digest !== fluidSelectSourceHash) throw new Error(`Unexpected Wails ${patchedVersion} FluidUI select source: ${digest}`)
  return replaceUnique(source.toString('utf8'), fluidSelectPopupWidthOriginal, fluidSelectPopupWidthPatched, 'select.go auto-widen select popup')
}

function go(args, cwd, env) {
  const result = spawnSync('go', args, { cwd, env, encoding: 'utf8', windowsHide: true })
  if (result.error) throw result.error
  if (result.status !== 0) throw new Error(`go ${args.join(' ')} failed: ${(result.stderr || result.stdout).trim()}`)
  return result.stdout
}

// Go module-cache files are read-only. The isolated copy must be writable both
// for the patch and for reliable cleanup on Windows and POSIX.
function makeWritable(target) {
  const stat = lstatSync(target)
  if (stat.isSymbolicLink()) return
  chmodSync(target, stat.isDirectory() ? 0o700 : 0o600)
  if (stat.isDirectory()) for (const name of readdirSync(target)) makeWritable(path.join(target, name))
}

export function prepareWailsImeFix(desktop, baseEnv) {
  const env = { ...baseEnv, GOWORK: 'off' }
  const module = JSON.parse(go(['list', '-m', '-json', moduleName], desktop, env))
  if (module.Version !== patchedVersion || module.Replace || !module.Dir) {
    throw new Error(`Wails IME fix requires the unmodified ${moduleName} ${patchedVersion} module`)
  }
  const original = readFileSync(path.join(module.Dir, windowSource))
  const patched = patchWailsWindowsSource(original)
  const originalFluidFonts = readFileSync(path.join(module.Dir, fluidFontsSource))
  const patchedFluidFonts = patchWailsFluidFonts(originalFluidFonts)
  const originalFluidFontCache = readFileSync(path.join(module.Dir, fluidFontCacheSource))
  const patchedFluidFontCache = patchWailsFluidFontCache(originalFluidFontCache)
  const originalFluidText = readFileSync(path.join(module.Dir, fluidTextSource))
  const patchedFluidText = patchWailsFluidText(originalFluidText)
  const originalFluidColr = readFileSync(path.join(module.Dir, fluidColrSource))
  const patchedFluidColr = patchWailsFluidColr(originalFluidColr)
  const originalFluidWindow = readFileSync(path.join(module.Dir, fluidWindowSource))
  const patchedFluidWindow = patchWailsFluidWindow(originalFluidWindow)
  const originalFluidWindowNative = readFileSync(path.join(module.Dir, fluidWindowNativeSource))
  const patchedFluidWindowNative = patchWailsFluidWindowNative(originalFluidWindowNative)
  const originalFluidMarkdown = readFileSync(path.join(module.Dir, fluidMarkdownSource))
  const patchedFluidMarkdown = patchWailsFluidMarkdown(originalFluidMarkdown)
  const originalFluidMarkdownSel = readFileSync(path.join(module.Dir, fluidMarkdownSelectionSource))
  const patchedFluidMarkdownSel = patchWailsFluidMarkdownSelection(originalFluidMarkdownSel)
  const originalFluidDocMeasure = readFileSync(path.join(module.Dir, fluidDocumentMeasureSource))
  const patchedFluidDocMeasure = patchWailsFluidDocumentMeasure(originalFluidDocMeasure)
  const originalFluidRendererText = readFileSync(path.join(module.Dir, fluidRendererTextSource))
  const patchedFluidRendererText = patchWailsFluidRendererText(originalFluidRendererText)
  const originalFluidStageScroll = readFileSync(path.join(module.Dir, fluidStageScrollSource))
  const patchedFluidStageScroll = patchWailsFluidStageScroll(originalFluidStageScroll)
  const originalFluidScrollPhysics = readFileSync(path.join(module.Dir, fluidScrollPhysicsSource))
  const patchedFluidScrollPhysics = patchWailsFluidScrollPhysics(originalFluidScrollPhysics)
  const originalFluidMessageScroller = readFileSync(path.join(module.Dir, fluidMessageScrollerSource))
  const patchedFluidMessageScroller = patchWailsFluidMessageScroller(originalFluidMessageScroller)
  const originalFluidWidgetInput = readFileSync(path.join(module.Dir, fluidWidgetInputSource))
  const patchedFluidWidgetInput = patchWailsFluidWidgetInput(originalFluidWidgetInput)
  const originalFluidCursor = readFileSync(path.join(module.Dir, fluidCursorSource))
  const patchedFluidCursor = patchWailsFluidCursor(originalFluidCursor)
  const originalFluidSelect = readFileSync(path.join(module.Dir, fluidSelectSource))
  const patchedFluidSelect = patchWailsFluidSelect(originalFluidSelect)
  const scratch = mkdtempSync(path.join(os.tmpdir(), 'astrorder-wails-ime-'))
  const cleanup = () => {
    makeWritable(scratch)
    rmSync(scratch, { recursive: true })
  }
  try {
    const copy = path.join(scratch, 'wails')
    mkdirSync(copy)
    for (const name of ['go.mod', 'go.sum', 'LICENSE']) copyFileSync(path.join(module.Dir, name), path.join(copy, name))
    for (const name of ['pkg', 'internal']) cpSync(path.join(module.Dir, name), path.join(copy, name), { recursive: true })
    const target = path.join(copy, windowSource)
    chmodSync(target, 0o600)
    writeFileSync(target, patched)
    const fluidFontsTarget = path.join(copy, fluidFontsSource)
    chmodSync(fluidFontsTarget, 0o600)
    writeFileSync(fluidFontsTarget, patchedFluidFonts)
    const fluidFontCacheTarget = path.join(copy, fluidFontCacheSource)
    chmodSync(fluidFontCacheTarget, 0o600)
    writeFileSync(fluidFontCacheTarget, patchedFluidFontCache)
    const fluidTextTarget = path.join(copy, fluidTextSource)
    chmodSync(fluidTextTarget, 0o600)
    writeFileSync(fluidTextTarget, patchedFluidText)
    const fluidColrTarget = path.join(copy, fluidColrSource)
    chmodSync(fluidColrTarget, 0o600)
    writeFileSync(fluidColrTarget, patchedFluidColr)
    const fluidWindowApiTarget = path.join(copy, fluidWindowSource)
    chmodSync(fluidWindowApiTarget, 0o600)
    writeFileSync(fluidWindowApiTarget, patchedFluidWindow)
    const fluidWindowTarget = path.join(copy, fluidWindowNativeSource)
    chmodSync(fluidWindowTarget, 0o600)
    writeFileSync(fluidWindowTarget, patchedFluidWindowNative)
    const fluidMarkdownTarget = path.join(copy, fluidMarkdownSource)
    chmodSync(fluidMarkdownTarget, 0o600)
    writeFileSync(fluidMarkdownTarget, patchedFluidMarkdown)
    const fluidMarkdownSelTarget = path.join(copy, fluidMarkdownSelectionSource)
    chmodSync(fluidMarkdownSelTarget, 0o600)
    writeFileSync(fluidMarkdownSelTarget, patchedFluidMarkdownSel)
    const fluidDocMeasureTarget = path.join(copy, fluidDocumentMeasureSource)
    chmodSync(fluidDocMeasureTarget, 0o600)
    writeFileSync(fluidDocMeasureTarget, patchedFluidDocMeasure)
    const fluidRendererTextTarget = path.join(copy, fluidRendererTextSource)
    chmodSync(fluidRendererTextTarget, 0o600)
    writeFileSync(fluidRendererTextTarget, patchedFluidRendererText)
    const fluidStageScrollTarget = path.join(copy, fluidStageScrollSource)
    chmodSync(fluidStageScrollTarget, 0o600)
    writeFileSync(fluidStageScrollTarget, patchedFluidStageScroll)
    const fluidScrollPhysicsTarget = path.join(copy, fluidScrollPhysicsSource)
    chmodSync(fluidScrollPhysicsTarget, 0o600)
    writeFileSync(fluidScrollPhysicsTarget, patchedFluidScrollPhysics)
    const fluidMessageScrollerTarget = path.join(copy, fluidMessageScrollerSource)
    chmodSync(fluidMessageScrollerTarget, 0o600)
    writeFileSync(fluidMessageScrollerTarget, patchedFluidMessageScroller)
    const fluidWidgetInputTarget = path.join(copy, fluidWidgetInputSource)
    chmodSync(fluidWidgetInputTarget, 0o600)
    writeFileSync(fluidWidgetInputTarget, patchedFluidWidgetInput)
    const fluidCursorTarget = path.join(copy, fluidCursorSource)
    chmodSync(fluidCursorTarget, 0o600)
    writeFileSync(fluidCursorTarget, patchedFluidCursor)
    const fluidSelectTarget = path.join(copy, fluidSelectSource)
    chmodSync(fluidSelectTarget, 0o600)
    writeFileSync(fluidSelectTarget, patchedFluidSelect)
    const contextMenuDest = path.join(copy, contextMenuTarget)
    chmodSync(path.dirname(contextMenuDest), 0o700)
    copyFileSync(contextMenuTemplate, contextMenuDest)
    chmodSync(contextMenuDest, 0o600)
    const modfile = path.join(scratch, 'desktop.mod')
    copyFileSync(path.join(desktop, 'go.mod'), modfile)
    copyFileSync(path.join(desktop, 'go.sum'), path.join(scratch, 'desktop.sum'))
    go(['mod', 'edit', '-modfile', modfile, `-replace=${moduleName}=${copy}`], desktop, env)
    return { env, modfile, cleanup }
  } catch (error) {
    cleanup()
    throw error
  }
}
