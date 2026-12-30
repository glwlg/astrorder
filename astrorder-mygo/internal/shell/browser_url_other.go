//go:build !js || !wasm

package shell

func (w *Workbench) initBrowserURLSync() {}

func (w *Workbench) closeBrowserURLSync() {}

func (w *Workbench) syncBrowserURL(_ NavHistoryEntry, _ bool) {}
