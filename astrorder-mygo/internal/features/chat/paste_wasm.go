//go:build js && wasm

package chat

import (
	"fmt"
	"syscall/js"
	"time"

	"github.com/egoist/mygo"

	"astrorder.dev/mygo/internal/state"
)

// installPlatformPasteHook listens to browser window "paste" events so users can
// paste screenshots and image blobs directly in Chrome/Edge WASM builds.
func (v *View) installPlatformPasteHook() {
	if v.pasteHookInstalled {
		return
	}
	v.pasteHookInstalled = true
	win := js.Global()
	if win.IsUndefined() || win.IsNull() {
		return
	}
	cb := js.FuncOf(func(_ js.Value, args []js.Value) any {
		if len(args) == 0 {
			return nil
		}
		ev := args[0]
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
			if item.Get("kind").String() != "file" {
				continue
			}
			file := item.Call("getAsFile")
			if file.IsUndefined() || file.IsNull() {
				continue
			}
			name := file.Get("name").String()
			mtype := file.Get("type").String()
			if name == "" {
				name = fmt.Sprintf("paste-%s.png", time.Now().Format("150405"))
			}
			promise := file.Call("arrayBuffer")
			var thenFn js.Func
			thenFn = js.FuncOf(func(_ js.Value, pArgs []js.Value) any {
				defer thenFn.Release()
				if len(pArgs) == 0 {
					return nil
				}
				u8 := js.Global().Get("Uint8Array").New(pArgs[0])
				buf := make([]byte, u8.Get("byteLength").Int())
				js.CopyBytesToGo(buf, u8)
				if len(buf) > 0 {
					v.stageAttachmentBytes(name, mtype, "", buf)
					v.store.PushToast("已粘贴图片附件："+name, state.ToastSuccess, 2500*time.Millisecond)
					v.invalidate()
				}
				return nil
			})
			promise.Call("then", thenFn)
		}
		return nil
	})
	win.Call("addEventListener", "paste", cb)
}

func (v *View) tryPasteMediaFromClipboard() bool {
	if imgBytes := mygo.Clipboard.ReadImage(); len(imgBytes) > 0 {
		name := fmt.Sprintf("clipboard-%s.png", time.Now().Format("150405"))
		v.stageAttachmentBytes(name, detectMediaType(name, imgBytes), "", imgBytes)
		v.store.PushToast("已粘贴剪贴板图片", state.ToastSuccess, 2500*time.Millisecond)
		v.invalidate()
		return true
	}
	return false
}

func (v *View) saveOrCopyMarkdown(suggestedName, content string) {
	mygo.Clipboard.WriteText(content)
	v.store.PushToast("已复制会话 Markdown："+suggestedName, state.ToastSuccess, 3*time.Second)
	v.invalidate()
}

func (v *View) saveOrOpenImage(suggestedName, fallbackPath string, _ []byte) {
	if fallbackPath != "" {
		mygo.Clipboard.WriteText(fallbackPath)
		v.store.PushToast("已复制图片路径："+suggestedName, state.ToastInfo, 2500*time.Millisecond)
		v.invalidate()
	}
}
