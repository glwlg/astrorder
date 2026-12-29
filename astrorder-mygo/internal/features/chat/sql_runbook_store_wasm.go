//go:build js && wasm

package chat

import (
	"encoding/json"
	"syscall/js"
)

func loadSQLFileStatusesPlatform(_ string) (map[string]sqlFileStatusRecord, error) {
	ls := js.Global().Get("localStorage")
	if ls.IsUndefined() || ls.IsNull() {
		return nil, nil
	}
	raw := ls.Call("getItem", sqlFileStatusStorageKey)
	if raw.IsNull() || raw.IsUndefined() || raw.Type() != js.TypeString {
		return nil, nil
	}
	var out map[string]sqlFileStatusRecord
	if err := json.Unmarshal([]byte(raw.String()), &out); err != nil {
		return nil, err
	}
	return out, nil
}

func saveSQLFileStatusesPlatform(_ string, entries map[string]sqlFileStatusRecord) error {
	ls := js.Global().Get("localStorage")
	if ls.IsUndefined() || ls.IsNull() {
		return nil
	}
	data, err := json.Marshal(entries)
	if err != nil {
		return err
	}
	ls.Call("setItem", sqlFileStatusStorageKey, string(data))
	return nil
}
