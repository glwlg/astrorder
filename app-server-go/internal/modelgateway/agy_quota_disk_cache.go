package modelgateway

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const agyQuotaDiskColdStartTTL = 24 * time.Hour

type agyQuotaDiskRecord struct {
	AgentKey string              `json:"agent_key"`
	Raw      antigravityRawQuota `json:"raw"`
	SavedAt  int64               `json:"saved_at"`
}

func (h *Handler) quotaDiskCacheDir() string {
	if h == nil || h.store == nil {
		return ""
	}
	dbPath := strings.TrimSpace(h.store.Path())
	if dbPath == "" || dbPath == ":memory:" || strings.HasPrefix(dbPath, "file::memory:") {
		return ""
	}
	return filepath.Join(filepath.Dir(dbPath), "model-quota-cache")
}

func agyQuotaDiskFilename(agentKey string) string {
	sum := sha256.Sum256([]byte("agy-quota:" + agentKey))
	return hex.EncodeToString(sum[:12]) + ".json"
}

func (h *Handler) loadAgyQuotaDiskCache(agentKey string) (cachedAgyQuotaSnapshot, bool) {
	dir := h.quotaDiskCacheDir()
	if dir == "" || agentKey == "" {
		return cachedAgyQuotaSnapshot{}, false
	}
	fullPath := filepath.Join(dir, agyQuotaDiskFilename(agentKey))
	data, err := os.ReadFile(fullPath)
	if err != nil || len(data) == 0 {
		return cachedAgyQuotaSnapshot{}, false
	}
	var rec agyQuotaDiskRecord
	if err := json.Unmarshal(data, &rec); err != nil || rec.AgentKey != agentKey {
		_ = os.Remove(fullPath)
		return cachedAgyQuotaSnapshot{}, false
	}
	savedAt := time.Unix(rec.SavedAt, 0)
	if time.Since(savedAt) > agyQuotaDiskColdStartTTL {
		_ = os.Remove(fullPath)
		return cachedAgyQuotaSnapshot{}, false
	}
	// Mark freshUntil in the past so cold-start reads serve immediately and
	// trigger a coalesced background refresh without blocking the UI.
	return cachedAgyQuotaSnapshot{
		raw:        rec.Raw,
		freshUntil: time.Time{},
		staleUntil: savedAt.Add(agyQuotaDiskColdStartTTL),
	}, true
}

func (h *Handler) saveAgyQuotaDiskCache(agentKey string, raw antigravityRawQuota, savedAt time.Time) {
	dir := h.quotaDiskCacheDir()
	if dir == "" || agentKey == "" {
		return
	}
	payload, err := json.Marshal(agyQuotaDiskRecord{
		AgentKey: agentKey,
		Raw:      raw,
		SavedAt:  savedAt.Unix(),
	})
	if err != nil {
		return
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return
	}
	tmp, err := os.CreateTemp(dir, ".quota-*.tmp")
	if err != nil {
		return
	}
	tmpPath := tmp.Name()
	_, wErr := tmp.Write(payload)
	cErr := tmp.Close()
	if wErr != nil || cErr != nil {
		_ = os.Remove(tmpPath)
		return
	}
	target := filepath.Join(dir, agyQuotaDiskFilename(agentKey))
	if err := os.Rename(tmpPath, target); err != nil {
		_ = os.Remove(tmpPath)
	}
}

func (h *Handler) clearAgyQuotaDiskCache() {
	dir := h.quotaDiskCacheDir()
	if dir == "" {
		return
	}
	matches, err := filepath.Glob(filepath.Join(dir, "*.json"))
	if err != nil {
		return
	}
	for _, p := range matches {
		_ = os.Remove(p)
	}
}
