//go:build js && wasm

package bridge

import (
	"fmt"
	"syscall/js"
)

func safeLocalStorage() (storage js.Value, ok bool) {
	defer func() {
		if recover() != nil {
			storage = js.Undefined()
			ok = false
		}
	}()
	ls := js.Global().Get("localStorage")
	if ls.IsUndefined() || ls.IsNull() {
		return js.Undefined(), false
	}
	return ls, true
}

// LocalStorageGet reads a key from browser window.localStorage with full panic
// recovery so Safari private mode, restricted iframes, and SecurityError throws
// return a Go error instead of crashing the WASM runtime.
func LocalStorageGet(key string) (val string, found bool, err error) {
	ls, ok := safeLocalStorage()
	if !ok {
		return "", false, nil
	}
	defer func() {
		if r := recover(); r != nil {
			val = ""
			found = false
			err = fmt.Errorf("localStorage.getItem(%q): %v", key, r)
		}
	}()
	raw := ls.Call("getItem", key)
	if raw.IsNull() || raw.IsUndefined() || raw.Type() != js.TypeString {
		return "", false, nil
	}
	return raw.String(), true, nil
}

// LocalStorageSet writes a key to browser window.localStorage with full panic
// recovery (e.g. QuotaExceededError / SecurityError in private browsing).
func LocalStorageSet(key, value string) (err error) {
	ls, ok := safeLocalStorage()
	if !ok {
		return nil
	}
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("localStorage.setItem(%q): %v", key, r)
		}
	}()
	ls.Call("setItem", key, value)
	return nil
}

// LocalStorageRemove removes a key from browser window.localStorage with full
// panic recovery.
func LocalStorageRemove(key string) (err error) {
	ls, ok := safeLocalStorage()
	if !ok {
		return nil
	}
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("localStorage.removeItem(%q): %v", key, r)
		}
	}()
	ls.Call("removeItem", key)
	return nil
}
