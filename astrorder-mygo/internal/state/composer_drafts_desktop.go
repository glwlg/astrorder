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

func resolveComposerDraftsPath() (string, error) {
	if override := strings.TrimSpace(getComposerDraftsPathOverride()); override != "" {
		return override, nil
	}
	if cfgDir, err := os.UserConfigDir(); err == nil && strings.TrimSpace(cfgDir) != "" {
		return filepath.Join(cfgDir, "Astrorder", "mygo-composer-drafts.json"), nil
	} else {
		if homeDir, hErr := os.UserHomeDir(); hErr == nil && strings.TrimSpace(homeDir) != "" {
			return filepath.Join(homeDir, ".config", "Astrorder", "mygo-composer-drafts.json"), nil
		}
		return "", err
	}
}

func loadComposerDraftsPlatform() (map[string]ComposerDraft, bool, error) {
	path, err := resolveComposerDraftsPath()
	if err != nil {
		return nil, false, err
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, false, nil
		}
		return nil, false, err
	}
	if len(bytes.TrimSpace(raw)) == 0 {
		return nil, false, nil
	}
	var file persistedComposerDraftsFile
	if err := json.Unmarshal(raw, &file); err != nil {
		return nil, false, err
	}
	return decodePersistedComposerDrafts(file), true, nil
}

func saveComposerDraftsPlatform(drafts map[string]ComposerDraft) error {
	path, err := resolveComposerDraftsPath()
	if err != nil {
		return err
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}

	payload := encodePersistedComposerDrafts(drafts)
	data, err := json.MarshalIndent(payload, "", "  ")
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

func registerComposerDraftUnloadPlatform(_ *Store) func() {
	return nil
}
