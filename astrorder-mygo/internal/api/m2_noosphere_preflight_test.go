package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestPreFlightLongRPCBypassesShortDefaultHTTPClientTimeout(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/v1/noosphere/preflight/pfp_slow/act":
			time.Sleep(150 * time.Millisecond)
			var req NoospherePreFlightActRequest
			_ = json.NewDecoder(r.Body).Decode(&req)
			_ = json.NewEncoder(w).Encode(map[string]any{
				"ok":           true,
				"execution_ok": true,
				"pack": NoospherePreFlightPack{
					ID:              "pfp_slow",
					Status:          "approved",
					ChosenOptionID:  req.OptionID,
					FormValues:      req.FormValues,
					ExecutionStatus: "succeeded",
				},
			})
		case "/api/v1/noosphere/preflight/pfp_fail/act":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"ok":           true,
				"execution_ok": false,
				"pack": NoospherePreFlightPack{
					ID:             "pfp_fail",
					Status:         "pending",
					ExecutionError: "Chrome 网页哨兵扩展当前离线",
				},
			})
		case "/api/v1/noosphere/preflight/pfp_slow/reevaluate":
			time.Sleep(150 * time.Millisecond)
			_ = json.NewEncoder(w).Encode(map[string]any{
				"ok": true,
				"pack": NoospherePreFlightPack{
					ID:                "pfp_slow",
					Status:            "pending",
					DetailRefreshedAt: "2026-12-29T10:50:00Z",
				},
			})
		case "/api/v1/noosphere/preflight":
			time.Sleep(150 * time.Millisecond)
			_ = json.NewEncoder(w).Encode(map[string]any{
				"ok": true,
				"pack": NoospherePreFlightPack{
					ID:     "pfp_created",
					Status: "pending",
					Title:  "slow llm eval",
				},
			})
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	// Client has an artificially short Timeout (60ms) mirroring desktop's 25s cap.
	c := NewClientWithHTTP(srv.URL, "tok", &http.Client{Timeout: 60 * time.Millisecond})

	// 1. ActOnNoospherePreFlight succeeds despite exceeding http.Client.Timeout (150ms > 60ms).
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	pack, err := c.ActOnNoospherePreFlight(ctx, "pfp_slow", NoospherePreFlightActRequest{
		OptionID:   "approve",
		FormValues: map[string]string{"影响范围": "三级"},
	})
	if err != nil {
		t.Fatalf("ActOnNoospherePreFlight failed against 60ms client timeout: %v", err)
	}
	if pack.Status != "approved" || pack.FormValues["影响范围"] != "三级" {
		t.Fatalf("unexpected pack: %+v", pack)
	}

	// 2. ReevaluateNoospherePreFlight also bypasses short http.Client.Timeout.
	reeval, err := c.ReevaluateNoospherePreFlight(ctx, "pfp_slow", "", true)
	if err != nil || reeval.DetailRefreshedAt == "" {
		t.Fatalf("ReevaluateNoospherePreFlight failed: pack=%+v err=%v", reeval, err)
	}

	// 3. CreateNoospherePreFlight also bypasses short http.Client.Timeout.
	created, err := c.CreateNoospherePreFlight(ctx, NoosphereCreatePreFlightRequest{Title: "slow llm eval", Summary: "desc"})
	if err != nil || created.ID != "pfp_created" {
		t.Fatalf("CreateNoospherePreFlight failed: pack=%+v err=%v", created, err)
	}

	// 4. execution_ok=false normalizes empty ExecutionStatus to "failed".
	failed, err := c.ActOnNoospherePreFlight(ctx, "pfp_fail", NoospherePreFlightActRequest{OptionID: "approve"})
	if err != nil {
		t.Fatalf("ActOnNoospherePreFlight execution_ok=false err: %v", err)
	}
	if failed.ExecutionStatus != "failed" {
		t.Fatalf("expected ExecutionStatus=failed when execution_ok=false, got %+v", failed)
	}

	// 5. Caller's own short ctx deadline is still respected.
	shortCtx, shortCancel := context.WithTimeout(context.Background(), 40*time.Millisecond)
	defer shortCancel()
	if _, err := c.ActOnNoospherePreFlight(shortCtx, "pfp_slow", NoospherePreFlightActRequest{OptionID: "approve"}); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("expected caller ctx DeadlineExceeded, got %v", err)
	}
}
