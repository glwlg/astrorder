package targetfs

import (
	"path"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

const (
	shadowCheckoutTTL        = 15 * time.Minute
	maxShadowRepos           = 64
	maxShadowEntriesPerRepo  = 16
)

type shadowCheckoutRecord struct {
	entry     WorktreeEntryWire
	expiresAt time.Time
}

type shadowCheckoutRegistry struct {
	mu    sync.Mutex
	repos map[string]map[string]shadowCheckoutRecord // repoKey -> normEntryPath -> record
}

var globalShadowCheckouts = &shadowCheckoutRegistry{
	repos: make(map[string]map[string]shadowCheckoutRecord),
}

func normalizeShadowKeyPath(p string) string {
	trimmed := strings.TrimSpace(p)
	if trimmed == "" {
		return ""
	}
	if strings.HasPrefix(trimmed, "/") {
		return path.Clean(strings.ReplaceAll(trimmed, "\\", "/"))
	}
	cleaned := filepath.Clean(trimmed)
	return strings.ToLower(strings.ReplaceAll(cleaned, "\\", "/"))
}

func shadowRepoKey(connectionID, mainRoot string) string {
	return strings.TrimSpace(connectionID) + "\x00" + normalizeShadowKeyPath(mainRoot)
}

// RegisterShadowCheckout records a verified same-repo isolated checkout (e.g. a temp git clone)
// associated with (connectionID, mainRoot) so both Git worktree perception and file fallback
// can resolve files inside it safely.
func RegisterShadowCheckout(connectionID, mainRoot string, entry WorktreeEntryWire) {
	mainNorm := normalizeShadowKeyPath(mainRoot)
	entryNorm := normalizeShadowKeyPath(entry.Path)
	if mainNorm == "" || entryNorm == "" || mainNorm == entryNorm {
		return
	}
	key := shadowRepoKey(connectionID, mainRoot)
	now := time.Now()

	globalShadowCheckouts.mu.Lock()
	defer globalShadowCheckouts.mu.Unlock()

	if len(globalShadowCheckouts.repos) >= maxShadowRepos {
		for rk, bucket := range globalShadowCheckouts.repos {
			for ek, rec := range bucket {
				if now.After(rec.expiresAt) {
					delete(bucket, ek)
				}
			}
			if len(bucket) == 0 {
				delete(globalShadowCheckouts.repos, rk)
			}
		}
	}

	bucket := globalShadowCheckouts.repos[key]
	if bucket == nil {
		bucket = make(map[string]shadowCheckoutRecord)
		globalShadowCheckouts.repos[key] = bucket
	}
	if len(bucket) >= maxShadowEntriesPerRepo {
		var oldestKey string
		var oldestTime time.Time
		for ek, rec := range bucket {
			if oldestKey == "" || rec.expiresAt.Before(oldestTime) {
				oldestKey = ek
				oldestTime = rec.expiresAt
			}
		}
		if oldestKey != "" {
			delete(bucket, oldestKey)
		}
	}
	entry.IsMain = false
	entry.IsClone = true
	bucket[entryNorm] = shadowCheckoutRecord{
		entry:     entry,
		expiresAt: now.Add(shadowCheckoutTTL),
	}
}

// UnregisterShadowCheckout removes a previously registered shadow checkout (e.g. once deleted).
func UnregisterShadowCheckout(connectionID, mainRoot, entryPath string) {
	key := shadowRepoKey(connectionID, mainRoot)
	entryNorm := normalizeShadowKeyPath(entryPath)
	if entryNorm == "" {
		return
	}
	globalShadowCheckouts.mu.Lock()
	defer globalShadowCheckouts.mu.Unlock()
	if bucket := globalShadowCheckouts.repos[key]; bucket != nil {
		delete(bucket, entryNorm)
		if len(bucket) == 0 {
			delete(globalShadowCheckouts.repos, key)
		}
	}
}

// ShadowCheckoutsForRepo returns all non-expired verified same-repo isolated checkouts
// recorded for (connectionID, mainRoot).
func ShadowCheckoutsForRepo(connectionID, mainRoot string) []WorktreeEntryWire {
	if normalizeShadowKeyPath(mainRoot) == "" {
		return nil
	}
	key := shadowRepoKey(connectionID, mainRoot)
	now := time.Now()

	globalShadowCheckouts.mu.Lock()
	defer globalShadowCheckouts.mu.Unlock()

	bucket := globalShadowCheckouts.repos[key]
	if len(bucket) == 0 {
		return nil
	}
	out := make([]WorktreeEntryWire, 0, len(bucket))
	for ek, rec := range bucket {
		if now.After(rec.expiresAt) {
			delete(bucket, ek)
			continue
		}
		out = append(out, rec.entry)
	}
	if len(bucket) == 0 {
		delete(globalShadowCheckouts.repos, key)
	}
	return out
}
