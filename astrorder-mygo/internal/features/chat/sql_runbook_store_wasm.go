//go:build js && wasm

package chat

import (
	"encoding/json"
	"sort"

	"astrorder.dev/mygo/internal/bridge"
)

const sqlFileStatusQuotaFallbackLimit = 64

func loadSQLFileStatusesPlatform(_ string) (map[string]sqlFileStatusRecord, error) {
	raw, found, err := bridge.LocalStorageGet(sqlFileStatusStorageKey)
	if err != nil {
		return nil, err
	}
	if !found || raw == "" {
		return nil, nil
	}
	var out map[string]sqlFileStatusRecord
	if err := json.Unmarshal([]byte(raw), &out); err != nil {
		return nil, err
	}
	return out, nil
}

func saveSQLFileStatusesPlatform(_ string, entries map[string]sqlFileStatusRecord) error {
	data, err := json.Marshal(entries)
	if err != nil {
		return err
	}
	if err := bridge.LocalStorageSet(sqlFileStatusStorageKey, string(data)); err != nil {
		// On QuotaExceededError, degrade gracefully by retaining only the newest
		// subset of entries and retrying once instead of crashing WASM.
		if len(entries) > sqlFileStatusQuotaFallbackLimit {
			type pair struct {
				key string
				ts  int64
			}
			list := make([]pair, 0, len(entries))
			for k, v := range entries {
				list = append(list, pair{key: k, ts: v.UpdatedAt})
			}
			sort.Slice(list, func(i, j int) bool { return list[i].ts > list[j].ts })
			slim := make(map[string]sqlFileStatusRecord, sqlFileStatusQuotaFallbackLimit)
			for i := 0; i < sqlFileStatusQuotaFallbackLimit && i < len(list); i++ {
				slim[list[i].key] = entries[list[i].key]
			}
			if slimData, mErr := json.Marshal(slim); mErr == nil {
				return bridge.LocalStorageSet(sqlFileStatusStorageKey, string(slimData))
			}
		}
		return err
	}
	return nil
}
