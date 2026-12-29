package shell

import (
	"sync"

	"github.com/egoist/mygo"
)

var (
	windowDropMu   sync.Mutex
	windowDropOffs = make(map[*mygo.Window]func())
)

// bindWindowFileDrop hooks win.OnFileDrop so files dropped anywhere on the main
// window (outside an element dropzone that already took them via DroppedFiles)
// route seamlessly into the active Chat / Noosphere Chat composer.
func (w *Workbench) bindWindowFileDrop(win *mygo.Window) {
	if w == nil || win == nil {
		return
	}
	windowDropMu.Lock()
	if prev := windowDropOffs[win]; prev != nil {
		prev()
		delete(windowDropOffs, win)
	}
	offDrop := win.OnFileDrop(func(e *mygo.FileDropEvent) {
		if e == nil || len(e.Paths) == 0 {
			return
		}
		w.handleWindowDroppedFiles(e.Paths)
	})
	offClosed := win.OnClosed(func() {
		windowDropMu.Lock()
		if cur := windowDropOffs[win]; cur != nil {
			delete(windowDropOffs, win)
		}
		windowDropMu.Unlock()
	})
	windowDropOffs[win] = func() {
		if offDrop != nil {
			offDrop()
		}
		if offClosed != nil {
			offClosed()
		}
	}
	windowDropMu.Unlock()
}

// handleWindowDroppedFiles forwards window-level dropped file paths into the
// active chat composer when the user is on Chat or Noosphere Chat.
func (w *Workbench) handleWindowDroppedFiles(paths []string) int {
	if w == nil || w.chatView == nil || len(paths) == 0 {
		return 0
	}
	snap := w.snapshot()
	if snap.AvatarOpen || snap.LightboxOpen || !w.isChatLayout(snap) {
		return 0
	}
	added := w.chatView.HandleDroppedFiles(paths)
	if added > 0 {
		w.Invalidate()
	}
	return added
}
