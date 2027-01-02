package chat

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/egoist/mygo"

	"astrorder.dev/mygo/internal/bridge"
	"astrorder.dev/mygo/internal/state"
)

// Testable hooks for file-link context menu operations.
var (
	writeClipboardFilesFunc = func(paths ...string) error { return mygo.Clipboard.WriteFiles(paths...) }
	saveFileLinkDialogFunc  = defaultSaveFileLink
)

func copyLocalFileStreaming(srcPath, dstPath string) error {
	in, err := os.Open(srcPath)
	if err != nil {
		return err
	}
	defer in.Close()

	if err := os.MkdirAll(filepath.Dir(dstPath), 0o755); err != nil {
		return err
	}
	out, err := os.Create(dstPath)
	if err != nil {
		return err
	}
	_, copyErr := io.Copy(out, in)
	closeErr := out.Close()
	if copyErr != nil {
		_ = os.Remove(dstPath)
		return copyErr
	}
	if closeErr != nil {
		_ = os.Remove(dstPath)
		return closeErr
	}
	return nil
}

// copyFileLinkToClipboard stages the referenced workspace/WSL/remote file locally and writes
// native OS file-list clipboard data (CF_HDROP on Windows, NSFilenamesPboardType on macOS)
// so users can Ctrl+V paste the file directly into Explorer, WeChat, or DingTalk.
func (v *View) copyFileLinkToClipboard(snap viewSnapshot, fullPath string) {
	fullPath = strings.TrimSpace(fullPath)
	if fullPath == "" {
		return
	}
	name := baseNameOfPath(fullPath)
	if name == "" {
		name = fullPath
	}
	v.store.PushToast("正在复制文件 "+name+"…", state.ToastInfo, 2500*time.Millisecond)
	v.invalidate()

	go func() {
		if v.client != nil {
			ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
			defer cancel()

			// 1. Stage first without server-side clipboard so desktop GUI writes CF_HDROP
			//    directly in the interactive foreground process (fastest & most reliable).
			res, err := v.client.StageFiles(ctx, []string{fullPath}, snap.Session.ID, snap.Session.ConnectionID, false)
			if err != nil {
				v.store.PushToast("复制文件失败："+err.Error(), state.ToastError, 4*time.Second)
				v.invalidate()
				return
			}
			if len(res.LocalPaths) == 0 {
				v.store.PushToast("复制文件失败：未获取到本地文件路径", state.ToastError, 4*time.Second)
				v.invalidate()
				return
			}
			if clipErr := writeClipboardFilesFunc(res.LocalPaths...); clipErr != nil {
				// 2. Fallback (e.g. Browser WASM or headless): let backend host write OS clipboard.
				fbRes, fbErr := v.client.StageFiles(ctx, []string{fullPath}, snap.Session.ID, snap.Session.ConnectionID, true)
				if fbErr != nil || !fbRes.ClipboardSet {
					errMsg := clipErr.Error()
					if fbErr != nil {
						errMsg = fbErr.Error()
					}
					v.store.PushToast("复制文件失败："+errMsg, state.ToastError, 4*time.Second)
					v.invalidate()
					return
				}
			}
			v.store.PushToast(fmt.Sprintf("已复制 %s 到剪贴板，可直接 Ctrl+V 粘贴", name), state.ToastSuccess, 3500*time.Millisecond)
			v.invalidate()
			return
		}

		if err := writeClipboardFilesFunc(fullPath); err != nil {
			v.store.PushToast("复制文件失败："+err.Error(), state.ToastError, 4*time.Second)
		} else {
			v.store.PushToast(fmt.Sprintf("已复制 %s 到剪贴板，可直接 Ctrl+V 粘贴", name), state.ToastSuccess, 3500*time.Millisecond)
		}
		v.invalidate()
	}()
}

// openFileLinkWithSystemApp opens or reveals a file link using the backend's WSL/remote-aware
// /api/v1/system/open-file endpoint first, falling back to direct mygo.Shell.OpenPath.
func (v *View) openFileLinkWithSystemApp(snap viewSnapshot, fullPath, action string) {
	fullPath = strings.TrimSpace(fullPath)
	if fullPath == "" {
		return
	}
	if action == "" {
		action = "open"
	}
	go func() {
		if v.client != nil {
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()
			if _, err := v.client.OpenSystemFile(ctx, fullPath, action, snap.Session.ID, snap.Session.ConnectionID); err == nil {
				return
			} else if action == "reveal" {
				v.store.PushToast("定位文件失败："+err.Error(), state.ToastWarning, 3500*time.Millisecond)
				v.invalidate()
				return
			}
		}
		if err := openPathFunc(fullPath); err != nil {
			v.store.PushToast("打开失败："+err.Error(), state.ToastWarning, 3500*time.Millisecond)
			v.invalidate()
		}
	}()
}

// downloadFileLink saves a copy of the linked file to a user-chosen local path.
// Prefers staging + streaming copy so large binaries (e.g. 40MB+ installers) work with minimal RAM.
func (v *View) downloadFileLink(snap viewSnapshot, fullPath string) {
	fullPath = strings.TrimSpace(fullPath)
	if fullPath == "" {
		return
	}
	name := baseNameOfPath(fullPath)
	if name == "" {
		name = "download.bin"
	}
	if runtime.GOOS == "js" {
		if v.client == nil {
			v.store.PushToast("离线模式下无法下载文件", state.ToastWarning, 3*time.Second)
			v.invalidate()
			return
		}
		baseURL, tok := v.client.Endpoint()
		dlURL := bridge.BuildRawFileDownloadURL(baseURL, fullPath, snap.Session.ID, snap.Session.ConnectionID, tok)
		if err := bridge.TriggerBrowserDownloadURL(dlURL, name); err != nil {
			v.store.PushToast("下载文件失败："+err.Error(), state.ToastError, 4*time.Second)
		} else {
			v.store.PushToast("已开始下载："+name, state.ToastSuccess, 2500*time.Millisecond)
		}
		v.invalidate()
		return
	}
	go func() {
		var stagedPath string
		var raw []byte
		var readErr error
		if v.client != nil {
			ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
			res, stageErr := v.client.StageFiles(ctx, []string{fullPath}, snap.Session.ID, snap.Session.ConnectionID, false)
			cancel()
			if stageErr == nil && len(res.LocalPaths) > 0 {
				if fi, statErr := os.Stat(res.LocalPaths[0]); statErr == nil && !fi.IsDir() {
					stagedPath = res.LocalPaths[0]
				}
			}
			if stagedPath == "" {
				rCtx, rCancel := context.WithTimeout(context.Background(), 60*time.Second)
				raw, _, readErr = v.client.ReadFileBytes(rCtx, fullPath, snap.Session.ID, snap.Session.ConnectionID, 200*1024*1024)
				rCancel()
			}
		} else {
			if fi, statErr := os.Stat(fullPath); statErr == nil && !fi.IsDir() {
				stagedPath = fullPath
			} else {
				raw, readErr = os.ReadFile(fullPath)
			}
		}
		if stagedPath == "" && readErr != nil {
			v.store.PushToast("下载文件失败："+readErr.Error(), state.ToastError, 4*time.Second)
			v.invalidate()
			return
		}
		saved, savedPath, saveErr := saveFileLinkDialogFunc("另存为", name, stagedPath, raw)
		if saveErr != nil {
			v.store.PushToast("保存文件失败："+saveErr.Error(), state.ToastError, 4*time.Second)
		} else if saved {
			v.store.PushToast("已保存到："+baseNameOfPath(savedPath), state.ToastSuccess, 3*time.Second)
		}
		v.invalidate()
	}()
}
