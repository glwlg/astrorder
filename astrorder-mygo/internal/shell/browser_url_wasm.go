//go:build js && wasm

package shell

import (
	"strings"
	"syscall/js"
)

func (w *Workbench) initBrowserURLSync() {
	if w == nil {
		return
	}
	win := js.Global().Get("window")
	if win.IsUndefined() || win.IsNull() {
		return
	}
	loc := win.Get("location")
	if !loc.IsUndefined() && !loc.IsNull() {
		pathname := loc.Get("pathname").String()
		search := loc.Get("search").String()
		w.applyInitialBrowserURL(pathname, search)
	}

	cb := js.FuncOf(func(_ js.Value, _ []js.Value) any {
		curLoc := js.Global().Get("location")
		if curLoc.IsUndefined() || curLoc.IsNull() {
			return nil
		}
		pathname := curLoc.Get("pathname").String()
		search := curLoc.Get("search").String()
		go func() {
			if w.applyBrowserPopState(pathname, search) {
				entry := w.captureCurrentNavEntry()
				setBrowserDocumentTitle(browserTitleForNavEntry(entry))
			}
		}()
		return nil
	})

	win.Call("addEventListener", "popstate", cb)
	w.mu.Lock()
	if prev := w.browserURLUnreg; prev != nil {
		prev()
	}
	w.browserURLUnreg = func() {
		win.Call("removeEventListener", "popstate", cb)
		cb.Release()
	}
	w.mu.Unlock()
}

func (w *Workbench) closeBrowserURLSync() {
	if w == nil {
		return
	}
	w.mu.Lock()
	unreg := w.browserURLUnreg
	w.browserURLUnreg = nil
	w.mu.Unlock()
	if unreg != nil {
		unreg()
	}
}

func (w *Workbench) syncBrowserURL(entry NavHistoryEntry, replace bool) {
	if w == nil {
		return
	}
	defer func() { _ = recover() }()

	target := navEntryToBrowserURL(entry)
	setBrowserDocumentTitle(browserTitleForNavEntry(entry))

	win := js.Global().Get("window")
	if win.IsUndefined() || win.IsNull() {
		return
	}
	top := win.Get("top")
	self := win.Get("self")
	if !top.IsUndefined() && !top.IsNull() && !self.IsUndefined() && !self.IsNull() && !self.Equal(top) {
		return
	}
	hist := win.Get("history")
	loc := win.Get("location")
	if hist.IsUndefined() || hist.IsNull() || loc.IsUndefined() || loc.IsNull() {
		return
	}

	current := strings.TrimSpace(loc.Get("pathname").String()) + strings.TrimSpace(loc.Get("search").String())
	if current == "" {
		current = "/"
	}
	if current == target {
		return
	}
	if replace {
		hist.Call("replaceState", nil, "", target)
	} else {
		hist.Call("pushState", nil, "", target)
	}
}

func setBrowserDocumentTitle(title string) {
	title = strings.TrimSpace(title)
	if title == "" {
		title = WindowTitle
	}
	doc := js.Global().Get("document")
	if doc.IsUndefined() || doc.IsNull() {
		return
	}
	if doc.Get("title").String() != title {
		doc.Set("title", title)
	}
}
