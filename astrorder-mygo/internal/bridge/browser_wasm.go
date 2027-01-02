//go:build js && wasm

package bridge

import (
	"errors"
	"fmt"
	"strings"
	"syscall/js"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

// WriteClipboardText copies text to the browser clipboard.
// On non-HTTPS LAN origins (e.g. http://192.168.x.x) where navigator.clipboard
// is unavailable outside a secure context, it synchronously falls back to a
// temporary <textarea> + document.execCommand('copy') and returns a real error
// if copying fails (never reporting fake success).
func WriteClipboardText(text string) error {
	if !hasBrowserDOM() {
		if mygo.App.IsReady() {
			mygo.Clipboard.WriteText(text)
		}
		return nil
	}

	win := js.Global().Get("window")
	isSecure := !win.IsUndefined() && !win.IsNull() && win.Get("isSecureContext").Truthy()
	nav := js.Global().Get("navigator")
	var clip js.Value
	if !nav.IsUndefined() && !nav.IsNull() {
		clip = nav.Get("clipboard")
	}

	// Non-HTTPS LAN / insecure context or missing Clipboard API:
	// use synchronous execCommand('copy') directly so we keep the user gesture
	// and can report exact success/failure immediately.
	if !isSecure || clip.IsUndefined() || clip.IsNull() || clip.Get("writeText").Type() != js.TypeFunction {
		if execCommandCopy(text) {
			if mygo.App.IsReady() {
				mygo.Clipboard.WriteText(text)
			}
			return nil
		}
		return ErrClipboardUnavailable
	}

	// In HTTPS / localhost secure contexts, try navigator.clipboard.writeText
	// first while user activation is fresh, with synchronous panic guard and
	// async rejection fallback to execCommand('copy').
	var callErr error
	func() {
		defer func() {
			if r := recover(); r != nil {
				callErr = fmt.Errorf("clipboard.writeText threw: %v", r)
			}
		}()
		p := clip.Call("writeText", text)
		if !p.IsUndefined() && !p.IsNull() && p.Get("then").Type() == js.TypeFunction {
			var onOK, onErr js.Func
			onOK = js.FuncOf(func(js.Value, []js.Value) any {
				onOK.Release()
				onErr.Release()
				return nil
			})
			onErr = js.FuncOf(func(js.Value, []js.Value) any {
				onOK.Release()
				onErr.Release()
				_ = execCommandCopy(text)
				return nil
			})
			p.Call("then", onOK, onErr)
		}
	}()
	if callErr != nil {
		if execCommandCopy(text) {
			return nil
		}
		return ErrClipboardUnavailable
	}
	return nil
}

func execCommandCopy(text string) (ok bool) {
	if !hasBrowserDOM() {
		return false
	}
	defer func() {
		if recover() != nil {
			ok = false
		}
	}()
	doc := js.Global().Get("document")
	body := doc.Get("body")
	prevFocus := doc.Get("activeElement")

	ta := doc.Call("createElement", "textarea")
	ta.Set("value", text)
	ta.Call("setAttribute", "readonly", "")
	style := ta.Get("style")
	style.Set("position", "fixed")
	style.Set("top", "-9999px")
	style.Set("left", "-9999px")
	style.Set("opacity", "0")
	style.Set("pointerEvents", "none")

	body.Call("appendChild", ta)
	defer func() {
		parent := ta.Get("parentNode")
		if !parent.IsUndefined() && !parent.IsNull() {
			parent.Call("removeChild", ta)
		}
		if !prevFocus.IsUndefined() && !prevFocus.IsNull() && prevFocus.Get("focus").Type() == js.TypeFunction {
			prevFocus.Call("focus")
		}
	}()

	ta.Call("focus")
	ta.Call("select")
	if ta.Get("setSelectionRange").Type() == js.TypeFunction {
		ta.Call("setSelectionRange", 0, len(text))
	}
	res := doc.Call("execCommand", "copy")
	return res.Truthy()
}

// WriteClipboardImage writes PNG image bytes to the browser clipboard using
// ClipboardItem when supported in a secure context; otherwise returns a clear
// error instead of fake success.
func WriteClipboardImage(pngBytes []byte) error {
	if len(pngBytes) == 0 {
		return errors.New("bridge: empty image payload")
	}
	if !hasBrowserDOM() {
		return ErrClipboardUnavailable
	}
	win := js.Global().Get("window")
	if win.IsUndefined() || win.IsNull() || !win.Get("isSecureContext").Truthy() {
		return errors.New("非 HTTPS 环境下浏览器不支持直接复制图片，请改用下载")
	}
	nav := js.Global().Get("navigator")
	if nav.IsUndefined() || nav.IsNull() {
		return ErrClipboardUnavailable
	}
	clip := nav.Get("clipboard")
	clipItemCtor := js.Global().Get("ClipboardItem")
	if clip.IsUndefined() || clip.IsNull() || clip.Get("write").Type() != js.TypeFunction || clipItemCtor.Type() != js.TypeFunction {
		return errors.New("当前浏览器不支持复制图片到剪贴板，请改用下载")
	}
	var writeErr error
	func() {
		defer func() {
			if r := recover(); r != nil {
				writeErr = fmt.Errorf("复制图片失败: %v", r)
			}
		}()
		u8 := js.Global().Get("Uint8Array").New(len(pngBytes))
		js.CopyBytesToJS(u8, pngBytes)
		blob := js.Global().Get("Blob").New([]any{u8}, map[string]any{"type": "image/png"})
		item := clipItemCtor.New(map[string]any{"image/png": blob})
		p := clip.Call("write", []any{item})
		if !p.IsUndefined() && !p.IsNull() && p.Get("catch").Type() == js.TypeFunction {
			p.Call("catch", js.Global().Get("Function").Get("prototype"))
		}
	}()
	return writeErr
}

// TriggerBrowserDownload saves in-memory bytes via Blob + URL.createObjectURL +
// temporary <a download> and schedules automatic ObjectURL revocation so memory
// never leaks. Enforces MaxBrowserBlobDownloadBytes to prevent WASM OOM.
func TriggerBrowserDownload(filename, mimeType string, data []byte) error {
	if !hasBrowserDOM() {
		return ErrDownloadUnavailable
	}
	if len(data) > MaxBrowserBlobDownloadBytes {
		return ErrDownloadTooLarge
	}
	safeName := SanitizeDownloadFilename(filename)
	mimeType = strings.TrimSpace(mimeType)
	if mimeType == "" {
		mimeType = DetectDownloadMIME(safeName, data)
	}

	var dlErr error
	func() {
		defer func() {
			if r := recover(); r != nil {
				dlErr = fmt.Errorf("浏览器下载触发失败: %v", r)
			}
		}()
		doc := js.Global().Get("document")
		body := doc.Get("body")
		urlObj := js.Global().Get("URL")
		if urlObj.IsUndefined() || urlObj.IsNull() || urlObj.Get("createObjectURL").Type() != js.TypeFunction {
			dlErr = ErrDownloadUnavailable
			return
		}
		u8 := js.Global().Get("Uint8Array").New(len(data))
		if len(data) > 0 {
			js.CopyBytesToJS(u8, data)
		}
		blob := js.Global().Get("Blob").New([]any{u8}, map[string]any{"type": mimeType})
		objURL := urlObj.Call("createObjectURL", blob)

		anchor := doc.Call("createElement", "a")
		anchor.Set("href", objURL)
		anchor.Set("download", safeName)
		anchor.Set("rel", "noopener")
		anchor.Get("style").Set("display", "none")
		body.Call("appendChild", anchor)
		anchor.Call("click")
		body.Call("removeChild", anchor)

		var revokeFn js.Func
		revokeFn = js.FuncOf(func(js.Value, []js.Value) any {
			revokeFn.Release()
			defer func() { _ = recover() }()
			urlObj.Call("revokeObjectURL", objURL)
			return nil
		})
		js.Global().Call("setTimeout", revokeFn, 15000)
	}()
	return dlErr
}

// TriggerBrowserDownloadURL streams a backend download URL (e.g.
// /api/v1/files/raw?path=...&download=1) directly through the browser's native
// download manager using a temporary <a download> without buffering file bytes
// inside WASM linear memory.
func TriggerBrowserDownloadURL(downloadURL, filename string) error {
	if !hasBrowserDOM() {
		return ErrDownloadUnavailable
	}
	cleanURL, err := ValidateExternalURL(downloadURL)
	if err != nil {
		return err
	}
	safeName := SanitizeDownloadFilename(filename)
	var dlErr error
	func() {
		defer func() {
			if r := recover(); r != nil {
				dlErr = fmt.Errorf("触发流式下载失败: %v", r)
			}
		}()
		doc := js.Global().Get("document")
		body := doc.Get("body")
		anchor := doc.Call("createElement", "a")
		anchor.Set("href", cleanURL)
		anchor.Set("download", safeName)
		anchor.Set("rel", "noopener")
		anchor.Get("style").Set("display", "none")
		body.Call("appendChild", anchor)
		anchor.Call("click")
		body.Call("removeChild", anchor)
	}()
	return dlErr
}

// openExternalPlatform opens targetURL synchronously in a new browser tab,
// checks for popup blocking (returning ErrPopupBlocked when window.open returns
// null), and severs window.opener to protect against reverse tabnabbing.
func openExternalPlatform(targetURL string, c *ui.Context) (err error) {
	cleanURL, vErr := ValidateExternalURL(targetURL)
	if vErr != nil {
		return vErr
	}
	if !hasBrowserDOM() {
		if c != nil {
			c.OpenURL(cleanURL)
		}
		return nil
	}
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("无法打开外部链接: %v", r)
		}
	}()
	// Do NOT pass "noopener" in windowFeatures because per HTML Living Standard
	// that forces window.open to return null even when opening succeeds.
	// Instead, check the returned WindowProxy for popup blocking and then sever
	// opener immediately.
	opened := js.Global().Call("open", cleanURL, "_blank")
	if opened.IsNull() || opened.IsUndefined() {
		return ErrPopupBlocked
	}
	func() {
		defer func() { _ = recover() }()
		opened.Set("opener", js.Null())
	}()
	return nil
}
