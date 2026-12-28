//go:build js && wasm

package state

import (
	"encoding/json"
	"fmt"
	"strings"
	"syscall/js"
)

const (
	wasmComposerDraftTextPrefix  = "astrorder:draft:"
	wasmComposerDraftsStorageKey = "astrorder:mygo-composer-drafts"
)

type wasmWebDraftPayload struct {
	Text        string   `json:"text"`
	SessionRefs []string `json:"sessionRefs"`
}

func wasmLocalStorageRemove(ls js.Value, key string) (err error) {
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("localStorage.removeItem(%q): %v", key, r)
		}
	}()
	ls.Call("removeItem", key)
	return nil
}

func wasmLocalStorageKeysWithPrefix(ls js.Value, prefix string) (keys []string) {
	defer func() {
		if recover() != nil {
			keys = nil
		}
	}()
	n := ls.Get("length").Int()
	for i := 0; i < n; i++ {
		k := ls.Call("key", i)
		if k.IsUndefined() || k.IsNull() {
			continue
		}
		ks := k.String()
		if strings.HasPrefix(ks, prefix) {
			keys = append(keys, ks)
		}
	}
	return keys
}

func loadComposerDraftsPlatform() (map[string]ComposerDraft, bool, error) {
	ls, ok := wasmLocalStorage()
	if !ok {
		return nil, false, nil
	}

	out := make(map[string]ComposerDraft)
	var foundAny bool

	if rawEnv, hasEnv, err := wasmLocalStorageGet(ls, wasmComposerDraftsStorageKey); err != nil {
		return nil, false, err
	} else if hasEnv && strings.TrimSpace(rawEnv) != "" {
		var file persistedComposerDraftsFile
		if err := json.Unmarshal([]byte(rawEnv), &file); err != nil {
			return nil, false, err
		}
		for k, d := range decodePersistedComposerDrafts(file) {
			out[k] = d
		}
		foundAny = true
	}

	// Merge web-compatible "astrorder:draft:<sessionKey>" entries (1:1 draftStorage.ts).
	for _, fullKey := range wasmLocalStorageKeysWithPrefix(ls, wasmComposerDraftTextPrefix) {
		sessionKey := strings.TrimPrefix(fullKey, wasmComposerDraftTextPrefix)
		if sessionKey == "" {
			continue
		}
		raw, has, err := wasmLocalStorageGet(ls, fullKey)
		if err != nil || !has || strings.TrimSpace(raw) == "" {
			continue
		}
		var webDraft wasmWebDraftPayload
		if err := json.Unmarshal([]byte(raw), &webDraft); err != nil {
			continue
		}
		if webDraft.Text == "" {
			continue
		}
		cur := out[sessionKey]
		cur.Text = webDraft.Text
		out[sessionKey] = cur
		foundAny = true
	}

	return out, foundAny, nil
}

func saveComposerDraftsPlatform(drafts map[string]ComposerDraft) error {
	ls, ok := wasmLocalStorage()
	if !ok {
		return nil
	}

	// Collect previously tracked session keys so cleared drafts are also removed from "astrorder:draft:<key>".
	prevKeys := make(map[string]struct{})
	if rawEnv, hasEnv, err := wasmLocalStorageGet(ls, wasmComposerDraftsStorageKey); err == nil && hasEnv && strings.TrimSpace(rawEnv) != "" {
		var prev persistedComposerDraftsFile
		if err := json.Unmarshal([]byte(rawEnv), &prev); err == nil {
			for k := range prev.Drafts {
				if k != "" {
					prevKeys[k] = struct{}{}
				}
			}
		}
	}

	env := encodePersistedComposerDrafts(drafts)

	for oldKey := range prevKeys {
		if _, keep := env.Drafts[oldKey]; !keep {
			_ = wasmLocalStorageRemove(ls, wasmComposerDraftTextPrefix+oldKey)
		}
	}

	for sessionKey, d := range env.Drafts {
		if d.Text != "" {
			webBytes, err := json.Marshal(wasmWebDraftPayload{
				Text:        d.Text,
				SessionRefs: []string{},
			})
			if err == nil {
				_ = wasmLocalStorageSet(ls, wasmComposerDraftTextPrefix+sessionKey, string(webBytes))
			}
		} else {
			_ = wasmLocalStorageRemove(ls, wasmComposerDraftTextPrefix+sessionKey)
		}
	}

	envBytes, err := json.Marshal(env)
	if err != nil {
		return err
	}
	if err := wasmLocalStorageSet(ls, wasmComposerDraftsStorageKey, string(envBytes)); err != nil {
		// Quota fallback: strip inline RawBase64 bytes so text + attachment metadata still survive reload.
		for k, d := range env.Drafts {
			for i := range d.Attachments {
				d.Attachments[i].RawBase64 = ""
			}
			env.Drafts[k] = d
		}
		if slimBytes, mErr := json.Marshal(env); mErr == nil {
			return wasmLocalStorageSet(ls, wasmComposerDraftsStorageKey, string(slimBytes))
		}
		return err
	}
	return nil
}

func registerComposerDraftUnloadPlatform(s *Store) func() {
	if s == nil {
		return nil
	}
	var unreg func()
	defer func() { _ = recover() }()
	win := js.Global().Get("window")
	if win.IsUndefined() || win.IsNull() {
		return nil
	}
	cb := js.FuncOf(func(_ js.Value, _ []js.Value) any {
		_ = s.FlushComposerDrafts()
		return nil
	})
	win.Call("addEventListener", "beforeunload", cb)
	win.Call("addEventListener", "pagehide", cb)
	unreg = func() {
		defer func() { _ = recover() }()
		win.Call("removeEventListener", "beforeunload", cb)
		win.Call("removeEventListener", "pagehide", cb)
		cb.Release()
	}
	return unreg
}
