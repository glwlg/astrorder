package modelgateway

import (
	"path/filepath"
	"testing"
	"time"

	"astrorder.dev/app-server/internal/store"
)

func TestAgyQuotaDiskCachePersistsAndClearsOnInvalidate(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "astrorder.sqlite3")
	st, err := store.Open(dbPath)
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	defer st.Close()

	h1 := &Handler{store: st}
	raw := antigravityRawQuota{
		Plan: "Google AI Ultra",
		AsOf: "2026-12-23T05:00:00Z",
		Groups: []antigravityUsageGroup{
			{
				Name: "Gemini",
				Buckets: []antigravityUsageBucket{
					{Name: "Gemini 3 Pro", RemainingFraction: 0.8, ResetTime: "2026-12-23T10:00:00Z"},
				},
			},
		},
	}
	h1.saveAgyQuotaDiskCache("local-antigravity", raw, time.Now())

	// Fresh Handler simulates app-server restart.
	h2 := &Handler{store: st}
	entry, ok := h2.loadAgyQuotaDiskCache("local-antigravity")
	if !ok {
		t.Fatal("expected cold-start disk quota cache hit")
	}
	if entry.raw.Plan != "Google AI Ultra" || len(entry.raw.Groups) != 1 {
		t.Fatalf("unexpected hydrated quota snapshot: %+v", entry.raw)
	}
	if !entry.freshUntil.IsZero() {
		t.Fatalf("expected cold-start entry freshUntil=zero so background refresh runs immediately, got %v", entry.freshUntil)
	}
	if !time.Now().Before(entry.staleUntil) {
		t.Fatalf("expected cold-start entry staleUntil in the future, got %v", entry.staleUntil)
	}

	h2.invalidateAnalyticsCache()
	if _, ok := h2.loadAgyQuotaDiskCache("local-antigravity"); ok {
		t.Fatal("expected invalidateAnalyticsCache to clear disk quota cache")
	}
}
