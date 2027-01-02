//go:build !(js && wasm)

package shell

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
)

func resolveShellPrefsFilePath() (string, error) {
	if override := strings.TrimSpace(getShellPrefsPathOverride()); override != "" {
		return override, nil
	}
	dir, err := os.UserConfigDir()
	if err != nil || strings.TrimSpace(dir) == "" {
		return "", errors.New("user config dir unavailable")
	}
	return filepath.Join(dir, "astrorder-mygo", "shell_prefs.json"), nil
}

func loadShellPrefsPlatform() (ShellPrefs, bool, error) {
	path, err := resolveShellPrefsFilePath()
	if err != nil {
		return ShellPrefs{}, false, err
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return ShellPrefs{}, false, nil
		}
		return ShellPrefs{}, false, err
	}
	prefs, err := decodeShellPrefsJSON(raw)
	if err != nil {
		return ShellPrefs{}, false, err
	}
	return prefs, true, nil
}

func saveShellPrefsPlatform(prefs ShellPrefs) error {
	path, err := resolveShellPrefsFilePath()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	data, err := encodeShellPrefsJSON(prefs)
	if err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}
