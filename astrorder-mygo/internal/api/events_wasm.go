//go:build js && wasm

package api

import (
	"context"
	"sync"
	"syscall/js"
)

const useAppLevelKeepalive = true

// startBrowserWakeSignal listens to document visibilitychange (becoming visible)
// and window online events in browser WASM builds so SubscribeEvents immediately
// probes/redials after mobile sleep, tab suspension, or network switches.
func startBrowserWakeSignal(ctx context.Context) (<-chan struct{}, func()) {
	ch := make(chan struct{}, 1)
	trigger := func() {
		select {
		case ch <- struct{}{}:
		default:
		}
	}

	var rawCleanup func()
	func() {
		defer func() { _ = recover() }()
		win := js.Global().Get("window")
		doc := js.Global().Get("document")
		if win.IsUndefined() || win.IsNull() {
			return
		}
		onlineCb := js.FuncOf(func(_ js.Value, _ []js.Value) any {
			trigger()
			return nil
		})
		win.Call("addEventListener", "online", onlineCb)

		var visCb js.Func
		visAttached := false
		if !doc.IsUndefined() && !doc.IsNull() {
			visCb = js.FuncOf(func(_ js.Value, _ []js.Value) any {
				defer func() { _ = recover() }()
				state := doc.Get("visibilityState")
				if state.Type() == js.TypeString && state.String() == "visible" {
					trigger()
				}
				return nil
			})
			doc.Call("addEventListener", "visibilitychange", visCb)
			visAttached = true
		}

		rawCleanup = func() {
			defer func() { _ = recover() }()
			win.Call("removeEventListener", "online", onlineCb)
			onlineCb.Release()
			if visAttached {
				doc.Call("removeEventListener", "visibilitychange", visCb)
				visCb.Release()
			}
		}
	}()

	if rawCleanup == nil {
		return nil, func() {}
	}
	var once sync.Once
	cleanup := func() {
		once.Do(rawCleanup)
	}
	go func() {
		<-ctx.Done()
		cleanup()
	}()
	return ch, cleanup
}
