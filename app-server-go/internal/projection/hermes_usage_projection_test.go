package projection

import (
	"context"
	"database/sql"
	"path/filepath"
	"testing"

	"astrorder.dev/app-server/internal/store"
)

func TestHermesSessionUsageDerivesCacheAndPreservesMonotonicTotals(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "proj.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	ctx := context.Background()

	// 1. First session.usage frame (Hermes _get_usage omits cache_read, puts full prompt in "prompt").
	err = st.WithTx(ctx, func(tx *sql.Tx) error {
		_, pErr := projectHermesStreamTx(ctx, tx, "sid-1", map[string]any{
			"agent_id":   "ssh-hermes-wsl",
			"session_id": "sid-1",
			"frame": map[string]any{
				"type": "session.usage",
				"payload": map[string]any{
					"usage": map[string]any{
						"model":        "gemini-4-neon",
						"input":        int64(100000),
						"prompt":       int64(2100000), // 2,000,000 cache_read
						"output":       int64(50000),
						"reasoning":    int64(10000),
						"total":        int64(2150000),
						"context_max":  int64(1000000),
						"context_used": int64(250000),
					},
				},
			},
		})
		return pErr
	})
	if err != nil {
		t.Fatal(err)
	}

	// 2. Resumed Hermes worker starts a fresh process counter at smaller totals (300k < 2.15M) -> MUST NOT wipe 2.15M!
	err = st.WithTx(ctx, func(tx *sql.Tx) error {
		_, pErr := projectHermesStreamTx(ctx, tx, "sid-1", map[string]any{
			"agent_id":   "ssh-hermes-wsl",
			"session_id": "sid-1",
			"frame": map[string]any{
				"type": "session.usage",
				"payload": map[string]any{
					"usage": map[string]any{
						"model":        "gemini-4-neon",
						"input":        int64(20000),
						"prompt":       int64(280000),
						"output":       int64(5000),
						"reasoning":    int64(1000),
						"total":        int64(285000),
						"context_max":  int64(1000000),
						"context_used": int64(180000),
					},
				},
			},
		})
		return pErr
	})
	if err != nil {
		t.Fatal(err)
	}

	rows, err := st.QueryRows(ctx, `SELECT input_tokens, output_tokens, cached_tokens, total_tokens, last_input_tokens FROM token_metrics WHERE agent_id=? AND session_id=?`, "ssh-hermes-wsl", "sid-1")
	if err != nil || len(rows) != 1 {
		t.Fatalf("expected 1 row, err=%v rows=%v", err, rows)
	}
	r := rows[0]
	if r["cached_tokens"] != int64(2000000) || r["total_tokens"] != int64(2150000) || r["input_tokens"] != int64(100000) {
		t.Fatalf("expected cached=2000000 total=2150000 input=100000, got %v", r)
	}
	if r["last_input_tokens"] != int64(180000) {
		t.Fatalf("expected live context_used updated to 180000, got %v", r["last_input_tokens"])
	}
}
