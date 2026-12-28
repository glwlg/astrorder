//go:build !js

package state

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
)

func resolveUIPrefsPath() (string, error) {
	if override := strings.TrimSpace(getUIPrefsPathOverride()); override != "" {
		return override, nil
	}
	if cfgDir, err := os.UserConfigDir(); err == nil && strings.TrimSpace(cfgDir) != "" {
		return filepath.Join(cfgDir, "Astrorder", "mygo-ui-prefs.json"), nil
	} else {
		if homeDir, hErr := os.UserHomeDir(); hErr == nil && strings.TrimSpace(homeDir) != "" {
			return filepath.Join(homeDir, ".config", "Astrorder", "mygo-ui-prefs.json"), nil
		}
		return "", err
	}
}

func loadUIPrefsPlatform() (UIPrefs, bool, error) {
	path, err := resolveUIPrefsPath()
	if err != nil {
		return UIPrefs{}, false, err
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return UIPrefs{}, false, nil
		}
		return UIPrefs{}, false, err
	}
	if len(bytes.TrimSpace(raw)) == 0 {
		return UIPrefs{}, false, nil
	}
	var prefs UIPrefs
	if err := json.Unmarshal(raw, &prefs); err != nil {
		return UIPrefs{}, false, err
	}
	return prefs, true, nil
}

func saveUIPrefsPlatform(prefs UIPrefs) error {
	path, err := resolveUIPrefsPath()
	if err != nil {
		return err
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	data, err := json.MarshalIndent(prefs, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')

	tmp, err := os.CreateTemp(dir, filepath.Base(path)+".*.tmp")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpPath)
		}
	}()

	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpPath, path); err != nil {
		return err
	}
	cleanup = false
	return nil
}
