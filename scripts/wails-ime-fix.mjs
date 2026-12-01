import { spawnSync } from 'node:child_process'
import { createHash } from 'node:crypto'
import { chmodSync, copyFileSync, cpSync, lstatSync, mkdirSync, mkdtempSync, readdirSync, readFileSync, rmSync, writeFileSync } from 'node:fs'
import os from 'node:os'
import path from 'node:path'
import { fileURLToPath } from 'node:url'

const moduleName = 'github.com/wailsapp/wails/v3'
const patchedVersion = 'v3.0.0'
const windowSource = path.join('pkg', 'application', 'webview_window_windows.go')
const contextMenuTarget = path.join('internal', 'webview2', 'pkg', 'edge', 'context_menu.go')
const contextMenuTemplate = path.join(path.dirname(fileURLToPath(import.meta.url)), 'wails-edge-context-menu.go.tmpl')
const windowSourceHash = '4efc69a4af30eb970313142c3c61f6c14a50aa7f0a3c5a8271da036f0e7f0572'
const focusCall = '\t\t\tw.restoreWebviewFocus()\n'

const setZoomOriginal = `func (w *windowsWebviewWindow) setZoom(zoom float64) {
\tif zoom < 1.0 {
\t\tzoom = 1.0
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
\tw32.ShowWindow(w.hwnd, w32.SW_SHOW)
\tw.windowShown = true
\tw.showRequested = true
\tw.updateContentProtection()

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
\tw32.ShowWindow(w.hwnd, w32.SW_SHOW)
\tw.windowShown = true
\tw.showRequested = true
\tw.updateContentProtection()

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

export function patchWailsWindowsSource(source) {
  return patchWailsExternalWebviewPerf(patchWailsActivation(source))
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
