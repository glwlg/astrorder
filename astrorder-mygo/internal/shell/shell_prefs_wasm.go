//go:build js && wasm

package shell

import (
	"strings"

	"astrorder.dev/mygo/internal/bridge"
)

const shellPrefsStorageKey = "astrorder:mygo:shell-prefs:v1"

func loadShellPrefsPlatform() (ShellPrefs, bool, error) {
	raw, found, err := bridge.LocalStorageGet(shellPrefsStorageKey)
	if err != nil || !found || strings.TrimSpace(raw) == "" {
		return ShellPrefs{}, false, err
	}
	prefs, err := decodeShellPrefsJSON([]byte(raw))
	if err != nil {
		return ShellPrefs{}, false, err
	}
	return prefs, true, nil
}

func saveShellPrefsPlatform(prefs ShellPrefs) error {
	data, err := encodeShellPrefsJSON(prefs)
	if err != nil {
		return err
	}
	return bridge.LocalStorageSet(shellPrefsStorageKey, string(data))
}
