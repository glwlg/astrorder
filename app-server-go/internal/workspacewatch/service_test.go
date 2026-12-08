package workspacewatch

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"astrorder.dev/app-server/internal/store"
)

func TestWorkspaceWatchDebounceIgnoreSensitivityAndRecovery(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(filepath.Join(t.TempDir(), "watch.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	// Configure default command center session
	if err := st.SetPreference(ctx, PrefOfficeCommandCenter, map[string]any{
		"enabled":     true,
		"session_key": "local-antigravity::hub-session-1",
		"silent":      true,
	}, true); err != nil {
		t.Fatal(err)
	}

	watchDir := t.TempDir()
	// Pre-existing file must NOT fire on initial baseline
	if err := os.WriteFile(filepath.Join(watchDir, "existing.md"), []byte("initial"), 0o644); err != nil {
		t.Fatal(err)
	}

	var mu sync.Mutex
	var submitted []map[string]any
	curNow := time.Date(2026, 12, 7, 10, 0, 0, 0, time.UTC)

	svc := NewService(Options{
		Store: st,
		SessionSubmit: func(_ context.Context, payload map[string]any) (map[string]any, error) {
			mu.Lock()
			submitted = append(submitted, payload)
			mu.Unlock()
			return map[string]any{"state": "accepted"}, nil
		},
	})
	svc.nowFunc = func() time.Time { return curNow }

	rule, err := svc.Add(ctx, AddRequest{
		Path:            watchDir,
		Name:            "可信空间资料库",
		ProjectName:     "可信空间",
		DebounceSeconds: 4,
	})
	if err != nil {
		t.Fatalf("Add failed: %v", err)
	}
	if rule.ID == "" || !rule.Recursive || rule.DebounceSeconds != 4 {
		t.Fatalf("unexpected watch rule: %+v", rule)
	}

	// Scan immediately: pre-existing file must produce 0 events
	svc.ScanOnce(ctx)
	if len(submitted) != 0 {
		t.Fatalf("expected 0 events for baseline files, got %d", len(submitted))
	}

	// Create ignored temp/hidden files (~$doc.docx, temp.tmp, .git/HEAD) -> must be ignored
	_ = os.MkdirAll(filepath.Join(watchDir, ".git"), 0o755)
	_ = os.WriteFile(filepath.Join(watchDir, ".git", "HEAD"), []byte("ref: main"), 0o644)
	_ = os.WriteFile(filepath.Join(watchDir, "~$方案.docx"), []byte("lock"), 0o644)
	_ = os.WriteFile(filepath.Join(watchDir, "draft.tmp"), []byte("tmp"), 0o644)

	// Create a real sensitive file inside nested subdir
	sensDir := filepath.Join(watchDir, "09_账号与凭证")
	_ = os.MkdirAll(sensDir, 0o755)
	sensFile := filepath.Join(sensDir, "生产保密协议.docx")
	if err := os.WriteFile(sensFile, []byte("v1"), 0o644); err != nil {
		t.Fatal(err)
	}

	curNow = curNow.Add(1 * time.Second)
	svc.ScanOnce(ctx)
	// Still inside 4s debounce window -> not dispatched yet
	if len(submitted) != 0 {
		t.Fatalf("expected 0 events before debounce expires, got %d", len(submitted))
	}

	// Rapid consecutive write 2 seconds later -> should coalesce into ONE "created" event!
	curNow = curNow.Add(2 * time.Second)
	if err := os.WriteFile(sensFile, []byte("v2-updated-content"), 0o644); err != nil {
		t.Fatal(err)
	}
	svc.ScanOnce(ctx)
	if len(submitted) != 0 {
		t.Fatalf("expected debounce reset on rapid write, got %d", len(submitted))
	}

	// Advance 4 seconds -> should flush exactly 1 coalesced event with hit_sensitivity=true
	curNow = curNow.Add(4 * time.Second)
	svc.ScanOnce(ctx)

	mu.Lock()
	if len(submitted) != 1 {
		mu.Unlock()
		t.Fatalf("expected 1 coalesced notification, got %d", len(submitted))
	}
	payload := submitted[0]
	mu.Unlock()

	if payload["agent_id"] != "local-antigravity" || payload["session_id"] != "hub-session-1" {
		t.Fatalf("unexpected target session: %+v", payload)
	}
	text, _ := payload["text"].(string)
	if !strings.Contains(text, "生产保密协议.docx") || !strings.Contains(text, `"event_type":"created"`) || !strings.Contains(text, `"hit_sensitivity":true`) {
		t.Fatalf("unexpected notification payload text:\n%s", text)
	}
	if strings.Contains(text, "~$方案.docx") || strings.Contains(text, "draft.tmp") || strings.Contains(text, ".git") {
		t.Fatalf("ignored temp/hidden files leaked into notification:\n%s", text)
	}

	// Simulate App Server restart: new Service instance loads persisted rules from SQLite
	svc2 := NewService(Options{
		Store: st,
		SessionSubmit: func(_ context.Context, payload map[string]any) (map[string]any, error) {
			mu.Lock()
			submitted = append(submitted, payload)
			mu.Unlock()
			return map[string]any{"state": "accepted"}, nil
		},
	})
	svc2.nowFunc = func() time.Time { return curNow }
	rules2, defSK, _, err := svc2.List(ctx)
	if err != nil || len(rules2) != 1 || rules2[0].ID != rule.ID || defSK != "local-antigravity::hub-session-1" {
		t.Fatalf("restart recovery failed: rules=%+v defSK=%q err=%v", rules2, defSK, err)
	}
	// First scan after restart establishes baseline without re-sending existing files
	svc2.ScanOnce(ctx)
	curNow = curNow.Add(10 * time.Second)
	svc2.ScanOnce(ctx)
	if len(submitted) != 1 {
		t.Fatalf("restart must not replay pre-existing files, got %d total events", len(submitted))
	}

	// HTTP CRUD smoke check
	req := httptest.NewRequest(http.MethodGet, BasePath, nil)
	w := httptest.NewRecorder()
	svc2.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("GET %s status=%d body=%s", BasePath, w.Code, w.Body.String())
	}

	patchBody, _ := json.Marshal(map[string]any{"enabled": false})
	req = httptest.NewRequest(http.MethodPatch, BasePath+"/"+rule.ID, bytes.NewReader(patchBody))
	w = httptest.NewRecorder()
	svc2.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("PATCH status=%d body=%s", w.Code, w.Body.String())
	}

	req = httptest.NewRequest(http.MethodDelete, BasePath+"/"+rule.ID, nil)
	w = httptest.NewRecorder()
	svc2.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("DELETE status=%d body=%s", w.Code, w.Body.String())
	}
	rulesAfter, _, _, _ := svc2.List(ctx)
	if len(rulesAfter) != 0 {
		t.Fatalf("expected 0 rules after delete, got %d", len(rulesAfter))
	}
}
