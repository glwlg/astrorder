package workspacewatch

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"astrorder.dev/app-server/internal/auth"
	"astrorder.dev/app-server/internal/config"
	"astrorder.dev/app-server/internal/store"
	"astrorder.dev/app-server/internal/targetfs"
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
	authorizer := auth.New(config.Config{BrowserSecret: "watch-secret"}, nil)
	svc2 := NewService(Options{
		Store:      st,
		Authorizer: authorizer,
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

	// HTTP CRUD smoke check with authenticated browser credential
	req := httptest.NewRequest(http.MethodGet, BasePath, nil)
	req.Header.Set("Authorization", "Bearer watch-secret")
	w := httptest.NewRecorder()
	svc2.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("GET %s status=%d body=%s", BasePath, w.Code, w.Body.String())
	}

	patchBody, _ := json.Marshal(map[string]any{"enabled": false})
	req = httptest.NewRequest(http.MethodPatch, BasePath+"/"+rule.ID, bytes.NewReader(patchBody))
	req.Header.Set("Authorization", "Bearer watch-secret")
	w = httptest.NewRecorder()
	svc2.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("PATCH status=%d body=%s", w.Code, w.Body.String())
	}

	req = httptest.NewRequest(http.MethodDelete, BasePath+"/"+rule.ID, nil)
	req.Header.Set("Authorization", "Bearer watch-secret")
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

func TestWorkspaceWatchServeHTTPFailClosed(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "watch-auth.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	// 1. Authorizer == nil MUST fail closed with 503 on all methods.
	noAuthSvc := NewService(Options{Store: st})
	for _, tc := range []struct {
		method string
		path   string
		body   string
	}{
		{http.MethodGet, BasePath, ""},
		{http.MethodPost, BasePath, `{"path":"/tmp"}`},
		{http.MethodPatch, BasePath + "/watch_1", `{"enabled":false}`},
		{http.MethodDelete, BasePath + "/watch_1", ""},
	} {
		req := httptest.NewRequest(tc.method, tc.path, strings.NewReader(tc.body))
		w := httptest.NewRecorder()
		noAuthSvc.ServeHTTP(w, req)
		if w.Code != http.StatusServiceUnavailable {
			t.Fatalf("%s %s with nil authorizer = %d, want 503 (body=%s)", tc.method, tc.path, w.Code, w.Body.String())
		}
	}

	// 2. Configured authorizer rejects unauthenticated requests with 401.
	authSvc := NewService(Options{
		Store:      st,
		Authorizer: auth.New(config.Config{BrowserSecret: "watch-secret"}, nil),
	})
	unauthReq := httptest.NewRequest(http.MethodGet, BasePath, nil)
	w := httptest.NewRecorder()
	authSvc.ServeHTTP(w, unauthReq)
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated GET = %d, want 401", w.Code)
	}
}

func TestWorkspaceWatchAllowedRootsSandboxAndSymlinkEscape(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(filepath.Join(t.TempDir(), "watch-sandbox.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	base := t.TempDir()
	allowedRoot := filepath.Join(base, "allowed")
	allowedSub := filepath.Join(allowedRoot, "project-a")
	outsideDir := filepath.Join(base, "outside")
	for _, dir := range []string{allowedRoot, allowedSub, outsideDir} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(outsideDir, "secret.txt"), []byte("top-secret"), 0o600); err != nil {
		t.Fatal(err)
	}

	// Symlink placed inside allowedRoot pointing outside allowedRoot.
	escapeDirLink := filepath.Join(allowedRoot, "escape-link")
	if err := os.Symlink(outsideDir, escapeDirLink); err != nil {
		t.Skipf("symlink creation unavailable: %v", err)
	}
	// Symlink file placed inside allowedSub pointing to outside secret.
	escapeFileLink := filepath.Join(allowedSub, "leaked.txt")
	if err := os.Symlink(filepath.Join(outsideDir, "secret.txt"), escapeFileLink); err != nil {
		t.Skipf("symlink creation unavailable: %v", err)
	}

	resolver := targetfs.NewResolver(targetfs.ResolverOptions{
		Store:        st,
		AllowedRoots: []string{allowedRoot},
	})
	authorizer := auth.New(config.Config{BrowserSecret: "watch-secret"}, nil)

	svc := NewService(Options{
		Store:        st,
		Authorizer:   authorizer,
		Resolver:     resolver,
		AllowedRoots: []string{allowedRoot},
	})

	// 1. Subdirectory inside AllowedRoots succeeds via HTTP POST.
	bodyOK, _ := json.Marshal(map[string]any{"path": allowedSub, "name": "Project A"})
	reqOK := httptest.NewRequest(http.MethodPost, BasePath, bytes.NewReader(bodyOK))
	reqOK.Header.Set("Authorization", "Bearer watch-secret")
	wOK := httptest.NewRecorder()
	svc.ServeHTTP(wOK, reqOK)
	if wOK.Code != http.StatusCreated {
		t.Fatalf("allowed path POST = %d body=%s", wOK.Code, wOK.Body.String())
	}
	var created struct {
		Item WatchRule `json:"item"`
	}
	if err := json.Unmarshal(wOK.Body.Bytes(), &created); err != nil {
		t.Fatal(err)
	}

	// 2. Outside dir, dot-dot traversal, and symlink escaping AllowedRoots MUST be rejected 403.
	forbiddenPaths := []struct {
		name string
		path string
	}{
		{"outside_dir", outsideDir},
		{"dotdot_traversal", allowedRoot + "/../outside"},
		{"symlink_escape", escapeDirLink},
	}
	for _, tc := range forbiddenPaths {
		t.Run("add_"+tc.name, func(t *testing.T) {
			if _, err := svc.Add(ctx, AddRequest{Path: tc.path}); !errors.Is(err, ErrWatchPathForbidden) {
				t.Fatalf("Add(%s=%q) err = %v, want ErrWatchPathForbidden", tc.name, tc.path, err)
			}
			body, _ := json.Marshal(map[string]any{"path": tc.path})
			req := httptest.NewRequest(http.MethodPost, BasePath, bytes.NewReader(body))
			req.Header.Set("Authorization", "Bearer watch-secret")
			w := httptest.NewRecorder()
			svc.ServeHTTP(w, req)
			if w.Code != http.StatusForbidden {
				t.Fatalf("POST %s = %d, want 403 (body=%s)", tc.name, w.Code, w.Body.String())
			}
		})
	}

	// 3. PATCH trying to move existing watch rule outside AllowedRoots MUST be rejected 403.
	patchBody, _ := json.Marshal(map[string]any{"path": escapeDirLink})
	patchReq := httptest.NewRequest(http.MethodPatch, BasePath+"/"+created.Item.ID, bytes.NewReader(patchBody))
	patchReq.Header.Set("Authorization", "Bearer watch-secret")
	patchW := httptest.NewRecorder()
	svc.ServeHTTP(patchW, patchReq)
	if patchW.Code != http.StatusForbidden {
		t.Fatalf("PATCH symlink escape = %d, want 403 (body=%s)", patchW.Code, patchW.Body.String())
	}

	// 4. Symlink file inside allowedSub pointing outside allowedRoot MUST be skipped during scan.
	snap, err := svc.scanLocalSnapshot(ctx, created.Item)
	if err != nil {
		t.Fatalf("scanLocalSnapshot failed: %v", err)
	}
	if _, leaked := snap["leaked.txt"]; leaked {
		t.Fatalf("symlink escaping allowedRoot leaked into snapshot: %+v", snap)
	}

	// 5. Pre-persisted out-of-scope rule in SQLite MUST NOT be scanned by ScanOnce.
	if err := st.SetPreference(ctx, PrefWorkspaceWatches, []WatchRule{{
		ID:      "watch_legacy_escape",
		Path:    outsideDir,
		Enabled: true,
	}}, true); err != nil {
		t.Fatal(err)
	}
	svc.ScanOnce(ctx)
	rules, _, _, err := svc.List(ctx)
	if err != nil || len(rules) != 1 {
		t.Fatalf("List failed: rules=%+v err=%v", rules, err)
	}
	if rules[0].LastError == "" {
		t.Fatalf("expected legacy out-of-scope rule scan to fail closed with LastError, got %+v", rules[0])
	}
}

func TestWorkspaceWatchDisabledGateBlocksHTTPAndBackgroundScan(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(filepath.Join(t.TempDir(), "watch_gate.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	watchDir := t.TempDir()
	submittedCount := 0
	enabled := false
	authenticator := auth.New(config.Config{BrowserSecret: "watch-gate-secret"}, nil)

	svc := NewService(Options{
		Store:        st,
		Authorizer:   authenticator,
		AllowedRoots: []string{watchDir},
		IsEnabled:    func(context.Context) bool { return enabled },
		SessionSubmit: func(_ context.Context, _ map[string]any) (map[string]any, error) {
			submittedCount++
			return map[string]any{"state": "accepted"}, nil
		},
	})

	// 1. Seed a rule directly in SQLite and verify ScanOnce skips scanning while disabled.
	if err := st.SetPreference(ctx, PrefWorkspaceWatches, []WatchRule{{
		ID:              "watch_disabled_test",
		Path:            watchDir,
		DebounceSeconds: 1,
		Enabled:         true,
	}}, true); err != nil {
		t.Fatal(err)
	}
	svc.ScanOnce(ctx)
	rules, _, _, err := svc.List(ctx)
	if err != nil || len(rules) != 1 {
		t.Fatalf("List failed: %+v err=%v", rules, err)
	}
	if rules[0].LastScanAt != "" {
		t.Fatalf("expected ScanOnce to skip scanning while workspace-monitor is disabled, got LastScanAt=%q", rules[0].LastScanAt)
	}

	// 2. HTTP endpoints return 403 while disabled.
	req := httptest.NewRequest(http.MethodGet, BasePath, nil)
	req.Header.Set("Authorization", "Bearer watch-gate-secret")
	rec := httptest.NewRecorder()
	svc.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 on GET %s when disabled, got %d body=%s", BasePath, rec.Code, rec.Body.String())
	}
	var errBody map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &errBody); err != nil || errBody["plugin_id"] != PluginID {
		t.Fatalf("unexpected disabled 403 body: %+v err=%v", errBody, err)
	}

	// 3. Re-enabling immediately restores HTTP & scanning.
	enabled = true
	okRec := httptest.NewRecorder()
	svc.ServeHTTP(okRec, req)
	if okRec.Code != http.StatusOK {
		t.Fatalf("expected 200 after re-enable, got %d body=%s", okRec.Code, okRec.Body.String())
	}
	svc.ScanOnce(ctx)
	rulesAfter, _, _, _ := svc.List(ctx)
	if rulesAfter[0].LastScanAt == "" {
		t.Fatalf("expected ScanOnce to run after re-enable")
	}
	if submittedCount != 0 {
		t.Fatalf("expected 0 notifications on initial baseline scan, got %d", submittedCount)
	}
}
