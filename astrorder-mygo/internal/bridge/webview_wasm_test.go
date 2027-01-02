//go:build js && wasm

package bridge

import (
	"errors"
	"strings"
	"syscall/js"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

func installMockBrowserDOM(t *testing.T, origin string, isSecure bool) js.Value {
	t.Helper()
	setup := js.Global().Get("Function").New("origin", "isSecure", `
		const state = {
			origin,
			listeners: {},
			children: [],
			clickedAnchors: [],
			openCalls: [],
			openShouldBlock: false,
			execCopyResult: true,
			copiedText: '',
			revokedURLs: [],
			activeElement: null,
			blurredCount: 0,
		};
		function makeElement(tag) {
			const attrs = {};
			const el = {
				tagName: String(tag || '').toUpperCase(),
				style: {},
				attrs,
				isConnected: false,
				parentNode: null,
				value: '',
				href: '',
				download: '',
				rel: '',
				src: '',
				title: '',
				contentWindow: { id: 'cw-' + Math.random() },
				setAttribute(k, v) { attrs[k] = String(v); if (k === 'src') this.src = String(v); },
				getAttribute(k) { return Object.prototype.hasOwnProperty.call(attrs, k) ? attrs[k] : null; },
				removeAttribute(k) { delete attrs[k]; if (k === 'src') this.src = ''; },
				focus() { state.activeElement = this; },
				blur() { state.blurredCount++; if (state.activeElement === this) state.activeElement = null; },
				select() {},
				setSelectionRange() {},
				click() {
					if (this.tagName === 'A') {
						state.clickedAnchors.push({ href: this.href, download: this.download, rel: this.rel });
					}
				},
				remove() {
					if (this.parentNode && this.parentNode.removeChild) this.parentNode.removeChild(this);
				},
			};
			return el;
		}
		const body = {
			appendChild(el) {
				el.parentNode = body;
				el.isConnected = true;
				state.children.push(el);
				return el;
			},
			removeChild(el) {
				el.parentNode = null;
				el.isConnected = false;
				const i = state.children.indexOf(el);
				if (i >= 0) state.children.splice(i, 1);
				return el;
			},
		};
		const doc = {
			body,
			get activeElement() { return state.activeElement; },
			set activeElement(v) { state.activeElement = v; },
			createElement(tag) { return makeElement(tag); },
			querySelector() { return null; },
			execCommand(cmd) {
				if (cmd === 'copy') {
					if (state.activeElement && typeof state.activeElement.value === 'string') {
						state.copiedText = state.activeElement.value;
					}
					return state.execCopyResult;
				}
				return false;
			},
		};
		globalThis.document = doc;
		globalThis.location = { origin, search: '', pathname: '/', hash: '' };
		globalThis.window = {
			top: null,
			self: null,
			location: globalThis.location,
			isSecureContext: Boolean(isSecure),
		};
		globalThis.window.top = globalThis.window;
		globalThis.window.self = globalThis.window;
		globalThis.navigator = {};
		globalThis.addEventListener = function(type, fn) {
			(state.listeners[type] = state.listeners[type] || []).push(fn);
		};
		globalThis.removeEventListener = function(type, fn) {
			const arr = state.listeners[type] || [];
			const idx = arr.indexOf(fn);
			if (idx >= 0) arr.splice(idx, 1);
		};
		globalThis.open = function(url, target, features) {
			state.openCalls.push({ url, target, features });
			if (state.openShouldBlock) return null;
			return { opener: globalThis.window, closed: false };
		};
		globalThis.URL = {
			createObjectURL() { return 'blob:' + origin + '/mock-1'; },
			revokeObjectURL(u) { state.revokedURLs.push(u); },
		};
		globalThis.Blob = function(parts, opts) {
			this.parts = parts;
			this.type = opts && opts.type || '';
		};
		state.dispatchMessage = function(ev) {
			for (const fn of (state.listeners['message'] || []).slice()) {
				fn(ev);
			}
		};
		return state;
	`)
	st := setup.Invoke(origin, isSecure)
	t.Cleanup(func() {
		js.Global().Delete("document")
		js.Global().Delete("window")
		js.Global().Delete("location")
		js.Global().Delete("navigator")
		js.Global().Delete("addEventListener")
		js.Global().Delete("removeEventListener")
		js.Global().Delete("open")
	})
	return st
}

func TestWasmWebHostSecurityReloadOcclusionAndMessages(t *testing.T) {
	st := installMockBrowserDOM(t, "http://192.168.1.50:30001", false)

	host := NewWebHost()
	defer host.Release()

	navCh := make(chan string, 2)
	settingsCh := make(chan string, 2)
	escCh := make(chan struct{}, 2)
	host.SetOnNavigate(func(p string) { navCh <- p })
	host.SetOnOpenSettings(func(tab, pid string) { settingsCh <- tab + ":" + pid })
	host.SetOnEscape(func() { escCh <- struct{}{} })

	// 1. Trusted same-origin SPA embed route.
	if err := host.Ensure("/im-bridge?embed=1", "#131416"); err != nil {
		t.Fatalf("Ensure same-origin failed: %v", err)
	}
	if st.Get("children").Length() != 1 {
		t.Fatalf("expected 1 iframe appended, got %d", st.Get("children").Length())
	}
	iframe := st.Get("children").Index(0)
	if !iframe.Call("getAttribute", "sandbox").IsNull() {
		t.Fatalf("expected no sandbox on trusted same-origin SPA, got %v", iframe.Call("getAttribute", "sandbox"))
	}
	if !strings.Contains(iframe.Call("getAttribute", "allow").String(), "microphone") {
		t.Fatalf("expected same-origin SPA allow to include microphone")
	}

	// 2. Reload MUST keep the message listener registered!
	if err := host.Reload(); err != nil {
		t.Fatalf("Reload failed: %v", err)
	}
	if st.Get("listeners").Get("message").Length() != 1 {
		t.Fatalf("expected message listener to survive Reload, got %d", st.Get("listeners").Get("message").Length())
	}

	// 3. Reject cross-origin and wrong-source postMessages.
	st.Call("dispatchMessage", map[string]any{
		"origin": "https://evil.example",
		"source": iframe.Get("contentWindow"),
		"data":   map[string]any{"type": "astrorder:navigate", "path": "/chat/hacked"},
	})
	st.Call("dispatchMessage", map[string]any{
		"origin": "http://192.168.1.50:30001",
		"source": map[string]any{"id": "other-window"},
		"data":   map[string]any{"type": "astrorder:navigate", "path": "/chat/wrong-src"},
	})

	// 4. Accept trusted same-origin & exact contentWindow messages.
	st.Call("dispatchMessage", map[string]any{
		"origin": "http://192.168.1.50:30001",
		"source": iframe.Get("contentWindow"),
		"data":   map[string]any{"type": "astrorder:navigate", "path": "/chat/sess-42"},
	})
	st.Call("dispatchMessage", map[string]any{
		"origin": "http://192.168.1.50:30001",
		"source": iframe.Get("contentWindow"),
		"data":   map[string]any{"type": "astrorder:open-settings", "tab": "plugins", "pluginId": "im-bridge"},
	})
	st.Call("dispatchMessage", map[string]any{
		"origin": "http://192.168.1.50:30001",
		"source": iframe.Get("contentWindow"),
		"data":   map[string]any{"type": "astrorder:escape"},
	})

	select {
	case got := <-navCh:
		if got != "/chat/sess-42" {
			t.Fatalf("unexpected navigate path %q", got)
		}
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for astrorder:navigate")
	}
	select {
	case got := <-settingsCh:
		if got != "plugins:im-bridge" {
			t.Fatalf("unexpected settings payload %q", got)
		}
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for astrorder:open-settings")
	}
	select {
	case <-escCh:
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for astrorder:escape")
	}

	// 5. Overlay occlusion hides DOM iframe and blurs focus; restoring brings it back.
	host.syncFrameRect(ui.Rect{X: 100, Y: 40, W: 600, H: 500})
	if iframe.Get("style").Get("visibility").String() != "visible" {
		t.Fatalf("expected visible iframe after syncFrameRect")
	}
	st.Set("activeElement", iframe)
	host.SetOverlayOccluded(true)
	if iframe.Get("style").Get("visibility").String() != "hidden" || iframe.Get("style").Get("pointerEvents").String() != "none" {
		t.Fatalf("expected occluded iframe hidden with pointerEvents=none")
	}
	if st.Get("blurredCount").Int() == 0 {
		t.Fatalf("expected focused iframe to be blurred when occluded")
	}
	host.SetOverlayOccluded(false)
	if iframe.Get("style").Get("visibility").String() != "visible" || iframe.Get("style").Get("pointerEvents").String() != "auto" {
		t.Fatalf("expected iframe restored when un-occluded")
	}

	// 6. External URL (/viewer?url=https://...) applies strict sandbox & strips microphone/clipboard.
	if err := host.Ensure("https://external.example.org/docs", "#131416"); err != nil {
		t.Fatalf("Ensure external failed: %v", err)
	}
	if sb := iframe.Call("getAttribute", "sandbox").String(); sb == "" || !strings.Contains(sb, "allow-scripts") {
		t.Fatalf("expected strict sandbox on external URL, got %q", sb)
	}
	if al := iframe.Call("getAttribute", "allow").String(); strings.Contains(al, "microphone") || strings.Contains(al, "clipboard") {
		t.Fatalf("external URL must not have microphone/clipboard allow, got %q", al)
	}

	// 7. Virtual srcdoc inline preview uses sandbox="allow-scripts" (NO allow-same-origin!) and srcdoc attribute.
	srcURL := RegisterSrcDocHTML(BuildInlinePreviewHTMLDocument("svg", "Demo", "<svg></svg>"))
	if err := host.Ensure(srcURL+"?token=tok", "#131416"); err != nil {
		t.Fatalf("Ensure srcdoc failed: %v", err)
	}
	if sb := iframe.Call("getAttribute", "sandbox").String(); sb != "allow-scripts" {
		t.Fatalf("srcdoc sandbox = %q, want allow-scripts", sb)
	}
	if !iframe.Call("getAttribute", "allow").IsNull() {
		t.Fatalf("expected srcdoc allow attribute removed, got %v", iframe.Call("getAttribute", "allow"))
	}
	if !strings.Contains(iframe.Call("getAttribute", "srcdoc").String(), "<svg></svg>") {
		t.Fatalf("expected srcdoc attribute to contain inline SVG")
	}
}

func TestWasmClipboardDownloadAndPopupDetection(t *testing.T) {
	st := installMockBrowserDOM(t, "http://192.168.1.50:30001", false)

	// 1. Non-HTTPS LAN clipboard copy falls back to execCommand('copy').
	if err := WriteClipboardText("lan-copy-secret"); err != nil {
		t.Fatalf("WriteClipboardText LAN fallback failed: %v", err)
	}
	if got := st.Get("copiedText").String(); got != "lan-copy-secret" {
		t.Fatalf("expected execCommand copiedText=%q, got %q", "lan-copy-secret", got)
	}
	st.Set("execCopyResult", false)
	if err := WriteClipboardText("fail-copy"); !errors.Is(err, ErrClipboardUnavailable) {
		t.Fatalf("expected ErrClipboardUnavailable when execCommand returns false, got %v", err)
	}

	// 2. Popup blocker detection on OpenExternal.
	st.Set("openShouldBlock", true)
	if err := OpenExternal("https://example.com", nil); !errors.Is(err, ErrPopupBlocked) {
		t.Fatalf("expected ErrPopupBlocked when window.open returns null, got %v", err)
	}
	st.Set("openShouldBlock", false)
	if err := OpenExternal("https://example.com", nil); err != nil {
		t.Fatalf("expected OpenExternal success, got %v", err)
	}

	// 3. Blob download + streaming URL download + size ceiling guard.
	if err := TriggerBrowserDownload("report.md", "", []byte("# Hello")); err != nil {
		t.Fatalf("TriggerBrowserDownload failed: %v", err)
	}
	if err := TriggerBrowserDownloadURL("/api/v1/files/raw?path=big.zip&download=1", "big.zip"); err != nil {
		t.Fatalf("TriggerBrowserDownloadURL failed: %v", err)
	}
	anchors := st.Get("clickedAnchors")
	if anchors.Length() != 2 {
		t.Fatalf("expected 2 clicked download anchors, got %d", anchors.Length())
	}
	if anchors.Index(0).Get("download").String() != "report.md" {
		t.Fatalf("unexpected first download name: %q", anchors.Index(0).Get("download").String())
	}
	if anchors.Index(1).Get("download").String() != "big.zip" || !strings.Contains(anchors.Index(1).Get("href").String(), "download=1") {
		t.Fatalf("unexpected streaming anchor: %v", anchors.Index(1))
	}

	oversized := make([]byte, MaxBrowserBlobDownloadBytes+1)
	if err := TriggerBrowserDownload("huge.bin", "", oversized); !errors.Is(err, ErrDownloadTooLarge) {
		t.Fatalf("expected ErrDownloadTooLarge for >64MiB blob, got %v", err)
	}
}
