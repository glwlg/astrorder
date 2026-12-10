package sessions

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"astrorder.dev/app-server/internal/browser"
	"astrorder.dev/app-server/internal/store"
)

func TestRecordPatrolCompletionSemanticDecisionOverride(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			State map[string]any `json:"state"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		out, _ := body.State["output"].(string)

		sev := "normal_silent"
		notify := "no_suppress"
		if strings.Contains(out, "磁盘只剩 120MB") {
			sev = "needs_human_attention"
			notify = "yes_alert"
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"answers": map[string]any{
				"severity":           map[string]any{"choice": sev, "confidence": 0.94},
				"should_notify_user": map[string]any{"choice": notify, "confidence": 0.95},
			},
		})
	}))
	defer srv.Close()

	st, err := store.Open(filepath.Join(t.TempDir(), "patrol_dec.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()
	ctx := context.Background()
	_ = st.SetPreference(ctx, browser.JevConfigPreference, browser.JevConfig{
		Mode:        "official",
		CustomURL:   srv.URL,
		CustomModel: "google/gemini-decision-1",
	}, false)
	_ = st.SetPreference(ctx, "services:jev_api_key", "k", false)

	sched, err := st.CreateSessionSchedule(ctx, store.SessionSchedule{
		ID:         "sched-patrol-dec-1",
		AgentID:    "antigravity",
		SessionID:  "sess-1",
		Name:       "集群每日巡检",
		Prompt:     "检查集群健康状态",
		PatrolMode: true,
		Enabled:    true,
	})
	if err != nil {
		t.Fatalf("CreateSessionSchedule: %v", err)
	}

	h := &Handler{store: st}

	// Case 1: Regex hits "失败" in a benign/resolved sentence -> decision model suppresses false alarm (alert -> ok)!
	_, res1, err := h.RecordPatrolCompletion(ctx, sched.ID, "昨日历史失败记录已完成重试恢复，目前全部健康运行中。", nil)
	if err != nil {
		t.Fatalf("RecordPatrolCompletion false-alarm case: %v", err)
	}
	if res1.Status != patrolStatusOK || !res1.NotificationSuppressed || res1.AlertRaised {
		t.Fatalf("expected false alarm suppressed to ok, got %+v", res1)
	}

	// Case 2: Output has no default keyword ("失败"/"异常") yet describes critical low disk -> decision model upgrades (ok -> alert)!
	_, res2, err := h.RecordPatrolCompletion(ctx, sched.ID, "节点 node-3 根分区磁盘只剩 120MB，即将写满影响 Pod 调度。", nil)
	if err != nil {
		t.Fatalf("RecordPatrolCompletion subtle-anomaly case: %v", err)
	}
	if res2.Status != patrolStatusAlert || !res2.AlertRaised || res2.NotificationSuppressed {
		t.Fatalf("expected subtle anomaly upgraded to alert, got %+v", res2)
	}
}
