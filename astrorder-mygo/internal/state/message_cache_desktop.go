//go:build !js

package state

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

func resolveMessageCachePath() (string, error) {
	if override := strings.TrimSpace(getMessageCachePathOverride()); override != "" {
		return override, nil
	}
	if cfgDir, err := os.UserConfigDir(); err == nil && strings.TrimSpace(cfgDir) != "" {
		return filepath.Join(cfgDir, "Astrorder", "mygo-message-cache.json"), nil
	} else {
		if homeDir, hErr := os.UserHomeDir(); hErr == nil && strings.TrimSpace(homeDir) != "" {
			return filepath.Join(homeDir, ".config", "Astrorder", "mygo-message-cache.json"), nil
		}
		return "", err
	}
}

func loadMessageCachePlatform() (map[string]CachedSessionMessages, bool, error) {
	path, err := resolveMessageCachePath()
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
	var file persistedMessageCacheFile
	if err := json.Unmarshal(raw, &file); err != nil {
		return nil, false, err
	}
	return decodePersistedMessageCache(file), true, nil
}

func saveMessageCachePlatform(entries map[string]CachedSessionMessages) error {
	path, err := resolveMessageCachePath()
	if err != nil {
		return err
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}

	// Enforce the 12 MiB hard byte budget by evicting oldest sessions if needed.
	working := make(map[string]CachedSessionMessages, len(entries))
	for k, v := range entries {
		working[k] = v
	}
	pruneDiskMessageCacheLocked(working)

	var data []byte
	for {
		payload := encodePersistedMessageCache(working)
		data, err = json.Marshal(payload)
		if err != nil {
			return err
		}
		if len(data) <= maxPersistedMessageCacheBytes || len(working) <= 1 {
			break
		}
		// Evict oldest 25% (at least 1) and retry.
		type item struct {
			key string
			at  time.Time
		}
		list := make([]item, 0, len(working))
		for k, v := range working {
			list = append(list, item{key: k, at: v.CachedAt})
		}
		sort.Slice(list, func(i, j int) bool {
			if !list[i].at.Equal(list[j].at) {
				return list[i].at.Before(list[j].at)
			}
			return list[i].key < list[j].key
		})
		drop := max(1, len(list)/4)
		for i := 0; i < drop; i++ {
			delete(working, list[i].key)
		}
	}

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
