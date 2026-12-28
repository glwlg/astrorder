//go:build !js

package chat

import (
	"fmt"
	"os"
	"time"

	"github.com/egoist/mygo"

	"astrorder.dev/mygo/internal/state"
)

func (v *View) installPlatformPasteHook() {
	// Desktop handles clipboard paste directly via OnTextKey / OnPaste -> mygo.Clipboard.
}

// tryPasteMediaFromClipboard checks desktop clipboard for images or native file lists.
// Returns true if media was attached (suppressing text paste), false to let normal text paste proceed.
func (v *View) tryPasteMediaFromClipboard() bool {
	if files, err := mygo.Clipboard.ReadFiles(); err == nil && len(files) > 0 {
		v.AttachFiles(files)
		v.store.PushToast(fmt.Sprintf("已粘贴 %d 个文件附件", len(files)), state.ToastSuccess, 2500*time.Millisecond)
		return true
	}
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
	path, err := mygo.Dialog.Save(mygo.SaveDialogOptions{
		Title:       "导出会话为 Markdown",
		DefaultPath: suggestedName,
		Filters: []mygo.FileFilter{
			{Name: "Markdown", Extensions: []string{"md"}},
		},
	})
	if err == nil && path != "" {
		if wErr := os.WriteFile(path, []byte(content), 0o644); wErr == nil {
			v.store.PushToast("已导出 Markdown："+suggestedName, state.ToastSuccess, 3*time.Second)
			v.invalidate()
			return
		}
	}
	// Fallback (or when running headless / canceled dialog): copy Markdown to clipboard.
	mygo.Clipboard.WriteText(content)
	v.store.PushToast("已复制会话 Markdown 到剪贴板", state.ToastSuccess, 3*time.Second)
	v.invalidate()
}

func (v *View) saveOrOpenImage(suggestedName, fallbackPath string, data []byte) {
	if len(data) > 0 {
		savePath, err := mygo.Dialog.Save(mygo.SaveDialogOptions{
			Title:       "保存图片",
			DefaultPath: suggestedName,
			Filters: []mygo.FileFilter{
				{Name: "Images", Extensions: []string{"png", "jpg", "jpeg", "webp", "gif", "bmp"}},
			},
		})
		if err == nil && savePath != "" {
			if wErr := os.WriteFile(savePath, data, 0o644); wErr == nil {
				v.store.PushToast("已保存图片："+suggestedName, state.ToastSuccess, 3*time.Second)
				v.invalidate()
				return
			}
		}
	}
	if fallbackPath != "" {
		if err := mygo.Shell.OpenPath(fallbackPath); err == nil {
			return
		}
		mygo.Clipboard.WriteText(fallbackPath)
		v.store.PushToast("已复制图片路径："+suggestedName, state.ToastInfo, 2500*time.Millisecond)
		v.invalidate()
	}
}
