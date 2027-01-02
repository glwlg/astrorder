//go:build js && wasm

package chat

import (
	"fmt"
	"os"
	"path"
	"strings"
	"sync"
	"syscall/js"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"astrorder.dev/mygo/internal/bridge"
	"astrorder.dev/mygo/internal/state"
)

const maxWasmPasteFileBytes = 20 * 1024 * 1024 // 20 MiB safety limit aligned with composer_drop.go

// isChatPasteActive reports whether the chat composer is currently the active
// top-level surface eligible to consume window-level clipboard file pastes.
func (v *View) isChatPasteActive() bool {
	if v == nil || v.store == nil {
		return false
	}
	if v.HasActiveSQLModal() || v.renamingSessionKey != "" || v.schedFormOpen || v.changesPanelOpen {
		return false
	}
	var active bool
	v.store.Read(func(st *state.State) {
		if st.Lightbox.Open {
			return
		}
		if st.ActiveRoute == state.RouteChat {
			active = true
			return
		}
		if st.ActiveRoute == state.RouteNoosphere && st.Noosphere.ChatHomeActive {
			active = true
		}
	})
	return active
}

// isForeignEditableFocused reports whether browser DOM focus currently resides
// inside an embedded <iframe> or an external DOM input outside .mygo-window.
func isForeignEditableFocused() bool {
	defer func() { _ = recover() }()
	doc := js.Global().Get("document")
	if doc.IsUndefined() || doc.IsNull() {
		return false
	}
	el := doc.Get("activeElement")
	if el.IsUndefined() || el.IsNull() {
		return false
	}
	tag := strings.ToUpper(strings.TrimSpace(el.Get("tagName").String()))
	if tag == "IFRAME" {
		return true
	}
	if tag == "INPUT" || tag == "TEXTAREA" || el.Get("isContentEditable").Truthy() {
		if closest := el.Get("closest"); closest.Type() == js.TypeFunction {
			inMyGo := el.Call("closest", ".mygo-window")
			if inMyGo.IsUndefined() || inMyGo.IsNull() {
				return true
			}
		}
	}
	return false
}

// installPlatformPasteHook listens to browser window "paste" events as a
// fallback when focus is on the Chat canvas outside the focused textarea,
// strictly scoped to active Chat views and automatically unmounted via
// ui.OnCleanup so listeners and js.Func closures never leak.
func (v *View) installPlatformPasteHook() {
	if v.pasteHookInstalled {
		return
	}
	win := js.Global()
	if win.IsUndefined() || win.IsNull() || win.Get("addEventListener").Type() != js.TypeFunction {
		return
	}
	v.pasteHookInstalled = true

	var cleanupOnce sync.Once
	var cb js.Func
	cb = js.FuncOf(func(_ js.Value, args []js.Value) any {
		defer func() { _ = recover() }()
		if len(args) == 0 {
			return nil
		}
		ev := args[0]
		// MyGo v1.0.0-beta.20 surface.paste calls preventDefault() and routes
		// pasted files/images through SurfaceCommand("paste") -> OnPaste ->
		// tryPasteMediaFromClipboard(). Skip already-handled events to avoid duplicates.
		if ev.Get("defaultPrevented").Truthy() {
			return nil
		}
		if isForeignEditableFocused() || !v.isChatPasteActive() {
			return nil
		}
		cd := ev.Get("clipboardData")
		if cd.IsUndefined() || cd.IsNull() {
			return nil
		}
		items := cd.Get("items")
		if items.IsUndefined() || items.IsNull() {
			return nil
		}
		n := items.Length()
		for i := 0; i < n; i++ {
			item := items.Index(i)
			if item.IsUndefined() || item.IsNull() || item.Get("kind").String() != "file" {
				continue
			}
			file := item.Call("getAsFile")
			if file.IsUndefined() || file.IsNull() {
				continue
			}
			name := strings.TrimSpace(file.Get("name").String())
			mtype := strings.TrimSpace(file.Get("type").String())
			if name == "" {
				ext := ".png"
				if strings.Contains(mtype, "jpeg") {
					ext = ".jpg"
				} else if strings.Contains(mtype, "webp") {
					ext = ".webp"
				} else if strings.Contains(mtype, "gif") {
					ext = ".gif"
				}
				name = fmt.Sprintf("paste-%s%s", time.Now().Format("150405"), ext)
			}
			// Guard against oversized clipboard blobs BEFORE allocating WASM RAM.
			if szVal := file.Get("size"); szVal.Type() == js.TypeNumber && int64(szVal.Float()) > maxWasmPasteFileBytes {
				v.store.PushToast(fmt.Sprintf("附件 %s 超过 20MB 上限，已跳过", name), state.ToastWarning, 3200*time.Millisecond)
				v.invalidate()
				continue
			}

			promise := file.Call("arrayBuffer")
			if promise.IsUndefined() || promise.IsNull() || promise.Get("then").Type() != js.TypeFunction {
				continue
			}
			fileName := name
			fileMIME := mtype
			var settledOnce sync.Once
			var thenFn, catchFn js.Func
			releasePair := func() {
				settledOnce.Do(func() {
					thenFn.Release()
					catchFn.Release()
				})
			}
			thenFn = js.FuncOf(func(_ js.Value, pArgs []js.Value) any {
				defer releasePair()
				defer func() { _ = recover() }()
				if len(pArgs) == 0 || !v.isChatPasteActive() {
					return nil
				}
				u8 := js.Global().Get("Uint8Array").New(pArgs[0])
				nBytes := u8.Get("byteLength").Int()
				if nBytes <= 0 {
					return nil
				}
				if nBytes > maxWasmPasteFileBytes {
					v.store.PushToast(fmt.Sprintf("附件 %s 超过 20MB 上限，已跳过", fileName), state.ToastWarning, 3200*time.Millisecond)
					v.invalidate()
					return nil
				}
				buf := make([]byte, nBytes)
				js.CopyBytesToGo(buf, u8)
				v.stageAttachmentBytes(fileName, fileMIME, "", buf)
				v.store.PushToast("已粘贴附件："+fileName, state.ToastSuccess, 2500*time.Millisecond)
				v.invalidate()
				return nil
			})
			catchFn = js.FuncOf(func(_ js.Value, _ []js.Value) any {
				defer releasePair()
				v.store.PushToast("读取剪贴板文件失败："+fileName, state.ToastWarning, 3000*time.Millisecond)
				v.invalidate()
				return nil
			})
			promise.Call("then", thenFn, catchFn)
		}
		return nil
	})

	win.Call("addEventListener", "paste", cb)
	if ui.Current() != nil {
		ui.OnCleanup(func() {
			cleanupOnce.Do(func() {
				v.pasteHookInstalled = false
				defer func() { _ = recover() }()
				if !win.IsUndefined() && !win.IsNull() && win.Get("removeEventListener").Type() == js.TypeFunction {
					win.Call("removeEventListener", "paste", cb)
				}
				cb.Release()
			})
		})
	}
}

// tryPasteMediaFromClipboard reads files or images placed into MyGo's web
// clipboard by PR #3023's native paste handler (virtual /mygo-drop paths and
// transfer.PNG), enforcing the 20 MiB per-file limit before attaching.
func (v *View) tryPasteMediaFromClipboard() bool {
	if !mygo.App.IsReady() {
		return false
	}
	if files, err := mygo.Clipboard.ReadFiles(); err == nil && len(files) > 0 {
		valid := make([]string, 0, len(files))
		skippedBig := 0
		for _, p := range files {
			clean := strings.TrimSpace(p)
			if clean == "" {
				continue
			}
			info, statErr := os.Stat(clean)
			if statErr != nil || info.IsDir() {
				continue
			}
			if info.Size() > maxWasmPasteFileBytes {
				skippedBig++
				continue
			}
			valid = append(valid, clean)
		}
		if len(valid) > 0 {
			v.AttachFiles(valid)
			if len(valid) == 1 {
				v.store.PushToast("已粘贴附件："+path.Base(valid[0]), state.ToastSuccess, 2500*time.Millisecond)
			} else {
				v.store.PushToast(fmt.Sprintf("已粘贴 %d 个附件", len(valid)), state.ToastSuccess, 2500*time.Millisecond)
			}
		}
		if skippedBig > 0 {
			v.store.PushToast(fmt.Sprintf("%d 个附件超过 20MB 上限，已跳过", skippedBig), state.ToastWarning, 3200*time.Millisecond)
		}
		if len(valid) > 0 || skippedBig > 0 {
			v.invalidate()
			return true
		}
	}
	if imgBytes := mygo.Clipboard.ReadImage(); len(imgBytes) > 0 {
		if len(imgBytes) > maxWasmPasteFileBytes {
			v.store.PushToast("剪贴板图片超过 20MB 上限，已跳过", state.ToastWarning, 3200*time.Millisecond)
			v.invalidate()
			return true
		}
		name := fmt.Sprintf("clipboard-%s.png", time.Now().Format("150405"))
		v.stageAttachmentBytes(name, detectMediaType(name, imgBytes), "", imgBytes)
		v.store.PushToast("已粘贴剪贴板图片", state.ToastSuccess, 2500*time.Millisecond)
		v.invalidate()
		return true
	}
	return false
}

func (v *View) saveOrCopyMarkdown(suggestedName, content string) {
	safeName := bridge.SanitizeDownloadFilename(suggestedName)
	if !strings.HasSuffix(strings.ToLower(safeName), ".md") {
		safeName += ".md"
	}
	if err := bridge.TriggerBrowserDownload(safeName, "text/markdown;charset=utf-8", []byte(content)); err == nil {
		v.store.PushToast("已开始下载会话 Markdown："+safeName, state.ToastSuccess, 3*time.Second)
		v.invalidate()
		return
	}
	if err := bridge.WriteClipboardText(content); err != nil {
		v.store.PushToast("导出失败："+err.Error(), state.ToastError, 3500*time.Millisecond)
	} else {
		v.store.PushToast("已复制会话 Markdown："+safeName, state.ToastSuccess, 3*time.Second)
	}
	v.invalidate()
}

func (v *View) saveOrOpenImage(suggestedName, fallbackPath string, data []byte) {
	if len(data) > 0 {
		safeName := bridge.SanitizeDownloadFilename(suggestedName)
		if err := bridge.TriggerBrowserDownload(safeName, detectMediaType(safeName, data), data); err != nil {
			v.store.PushToast("保存图片失败："+err.Error(), state.ToastError, 3500*time.Millisecond)
		} else {
			v.store.PushToast("已开始下载图片："+safeName, state.ToastSuccess, 3*time.Second)
		}
		v.invalidate()
		return
	}
	if fallbackPath != "" {
		if err := bridge.WriteClipboardText(fallbackPath); err != nil {
			v.store.PushToast("复制图片路径失败："+err.Error(), state.ToastWarning, 3*time.Second)
		} else {
			v.store.PushToast("已复制图片路径："+suggestedName, state.ToastInfo, 2500*time.Millisecond)
		}
		v.invalidate()
	}
}
