//go:build js && wasm

package state

import (
	"encoding/json"
	"fmt"
	"strings"
	"syscall/js"
)

const (
	wasmCollapsedProjectsStorageKey = "astrorder:collapsed-projects"
	wasmHideBotProjectsStorageKey   = "astrorder:hide-bot-projects"
	wasmWebRailHideBotProjectsKey   = "astrorder:rail-hide-bot-projects"
	wasmUIPrefsStorageKey           = "astrorder:mygo-ui-prefs"
)

func wasmLocalStorage() (storage js.Value, ok bool) {
	defer func() {
		if recover() != nil {
			ok = false
		}
	}()
	ls := js.Global().Get("localStorage")
	if ls.IsUndefined() || ls.IsNull() {
		return js.Undefined(), false
	}
	return ls, true
}

func wasmLocalStorageGet(ls js.Value, key string) (val string, found bool, err error) {
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("localStorage.getItem(%q): %v", key, r)
		}
	}()
	v := ls.Call("getItem", key)
	if v.IsUndefined() || v.IsNull() {
		return "", false, nil
	}
	return v.String(), true, nil
}

func wasmLocalStorageSet(ls js.Value, key, value string) (err error) {
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("localStorage.setItem(%q): %v", key, r)
		}
	}()
	ls.Call("setItem", key, value)
	return nil
}

func loadUIPrefsPlatform() (UIPrefs, bool, error) {
	ls, ok := wasmLocalStorage()
	if !ok {
		return UIPrefs{}, false, nil
	}

	var prefs UIPrefs
	var foundAny bool

	if rawPrefs, hasPrefs, err := wasmLocalStorageGet(ls, wasmUIPrefsStorageKey); err != nil {
		return UIPrefs{}, false, err
	} else if hasPrefs && strings.TrimSpace(rawPrefs) != "" {
		if err := json.Unmarshal([]byte(rawPrefs), &prefs); err != nil {
			return UIPrefs{}, false, err
		}
		foundAny = true
	}

	if rawCollapsed, hasCollapsed, err := wasmLocalStorageGet(ls, wasmCollapsedProjectsStorageKey); err != nil {
		return UIPrefs{}, false, err
	} else if hasCollapsed && strings.TrimSpace(rawCollapsed) != "" {
		var rawMap map[string]bool
		if err := json.Unmarshal([]byte(rawCollapsed), &rawMap); err != nil {
			return UIPrefs{}, false, err
		}
		collapsed := make(map[string]bool, len(rawMap))
		for rawKey, isCollapsed := range rawMap {
			if !isCollapsed || rawKey == "" {
				continue
			}
			key := fromWebCollapsedProjectKey(rawKey)
			if key != "" {
				collapsed[key] = true
			}
		}
		prefs.CollapsedProjects = collapsed
		foundAny = true
	}

	if rawHideBots, hasHideBots, err := wasmLocalStorageGet(ls, wasmHideBotProjectsStorageKey); err != nil {
		return UIPrefs{}, false, err
	} else if hasHideBots {
		if v, ok := parseBoolStorageValue(rawHideBots); ok {
			prefs.HideBotProjects = v
			foundAny = true
		}
	} else if rawWebHideBots, hasWebHideBots, err := wasmLocalStorageGet(ls, wasmWebRailHideBotProjectsKey); err != nil {
		return UIPrefs{}, false, err
	} else if hasWebHideBots {
		if v, ok := parseBoolStorageValue(rawWebHideBots); ok {
			prefs.HideBotProjects = v
			foundAny = true
		}
	}

	return prefs, foundAny, nil
}

func saveUIPrefsPlatform(prefs UIPrefs) error {
	ls, ok := wasmLocalStorage()
	if !ok {
		return nil
	}

	collapsedOut := make(map[string]bool, len(prefs.CollapsedProjects))
	for k, v := range prefs.CollapsedProjects {
		if k != "" && v {
			collapsedOut[toWebCollapsedProjectKey(k)] = true
		}
	}
	collapsedBytes, err := json.Marshal(collapsedOut)
	if err != nil {
		return err
	}
	if err := wasmLocalStorageSet(ls, wasmCollapsedProjectsStorageKey, string(collapsedBytes)); err != nil {
		return err
	}

	hideBotsVal := "0"
	if prefs.HideBotProjects {
		hideBotsVal = "1"
	}
	if err := wasmLocalStorageSet(ls, wasmHideBotProjectsStorageKey, hideBotsVal); err != nil {
		return err
	}
	if err := wasmLocalStorageSet(ls, wasmWebRailHideBotProjectsKey, hideBotsVal); err != nil {
		return err
	}

	rest := prefs
	rest.CollapsedProjects = nil
	restBytes, err := json.Marshal(rest)
	if err != nil {
		return err
	}
	return wasmLocalStorageSet(ls, wasmUIPrefsStorageKey, string(restBytes))
}
