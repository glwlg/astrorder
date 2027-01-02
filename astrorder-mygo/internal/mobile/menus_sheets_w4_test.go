package mobile

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"astrorder.dev/mygo/internal/api"
	"astrorder.dev/mygo/internal/state"
)

func w4TinyPNGDataURL(t *testing.T) string {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 4, 4))
	for y := 0; y < 4; y++ {
		for x := 0; x < 4; x++ {
			img.Set(x, y, color.RGBA{R: 234, G: 88, B: 12, A: 255})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatalf("png.Encode: %v", err)
	}
	return "data:image/png;base64," + base64.StdEncoding.EncodeToString(buf.Bytes())
}

func w4WaitUntil(t *testing.T, timeout time.Duration, cond func() bool, desc string) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", desc)
}

func TestW4CheckpointsAndHandoffContextAPIRoundtrip(t *testing.T) {
	var mu sync.Mutex
	var hits []string

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		hits = append(hits, r.Method+" "+r.URL.RequestURI())
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")

		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/sessions/s1/checkpoints":
			var req api.CreateSessionCheckpointRequest
			_ = json.NewDecoder(r.Body).Decode(&req)
			_ = json.NewEncoder(w).Encode(api.CreateSessionCheckpointResponse{
				Created: true,
				Checkpoint: api.SessionCheckpoint{
					ID:          "cp-1",
					Label:       req.Label,
					TreeSHA:     "tree-new",
					PrevTreeSHA: "tree-old",
				},
			})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/sessions/s1/checkpoints/diff":
			_ = json.NewEncoder(w).Encode(api.SessionCheckpointDiff{
				FromTree:     r.URL.Query().Get("from"),
				ToTree:       r.URL.Query().Get("to"),
				FilesChanged: 1,
				Diff:         "@@ -1 +1 @@\n-old\n+new\n",
				Files:        []api.SessionCheckpointFile{{Path: "main.go", Status: "M"}},
			})
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/sessions/s1/checkpoints/cp-1/restore":
			_ = json.NewEncoder(w).Encode(api.SessionCheckpointRestoreResponse{
				OK:       true,
				Restored: api.SessionCheckpoint{ID: "cp-1"},
				Backup:   &api.SessionCheckpoint{ID: "cp-pre-restore"},
			})
		case r.Method == http.MethodDelete && r.URL.Path == "/api/v1/sessions/s1/checkpoints/cp-1":
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/sessions/s1/handoff-context":
			_ = json.NewEncoder(w).Encode(api.SessionHandoffContext{
				Available:       true,
				Mode:            "summary",
				SourceSessionID: "s0",
				SourceAgentID:   "agy-1",
				Consumed:        false,
				Summary:         "## Handoff Summary\nReady.",
			})
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	cl := api.NewClientWithHTTP(srv.URL, "tok-w4", srv.Client())
	ctx := context.Background()

	created, err := cl.CreateSessionCheckpoint(ctx, "s1", api.CreateSessionCheckpointRequest{
		AgentID: "codex-1",
		Label:   "before refactor",
	})
	if err != nil || !created.Created || created.Checkpoint.ID != "cp-1" {
		t.Fatalf("CreateSessionCheckpoint = (%+v, %v)", created, err)
	}

	diff, err := cl.DiffSessionCheckpoint(ctx, "s1", "codex-1", "tree-old", "tree-new", "main.go")
	if err != nil || diff.FilesChanged != 1 || !strings.Contains(diff.Diff, "+new") {
		t.Fatalf("DiffSessionCheckpoint = (%+v, %v)", diff, err)
	}

	restored, err := cl.RestoreSessionCheckpoint(ctx, "s1", "cp-1", "codex-1", "")
	if err != nil || !restored.OK || restored.Backup == nil || restored.Backup.ID != "cp-pre-restore" {
		t.Fatalf("RestoreSessionCheckpoint = (%+v, %v)", restored, err)
	}

	if err := cl.DeleteSessionCheckpoint(ctx, "s1", "cp-1", "codex-1"); err != nil {
		t.Fatalf("DeleteSessionCheckpoint: %v", err)
	}

	hc, err := cl.GetSessionHandoffContext(ctx, "s1", "codex-1")
	if err != nil || !hc.Available || hc.SourceSessionID != "s0" || !strings.Contains(hc.Summary, "Handoff Summary") {
		t.Fatalf("GetSessionHandoffContext = (%+v, %v)", hc, err)
	}
}

func TestW4QRLoginParseAndTwoStepApproval(t *testing.T) {
	hexID := strings.Repeat("a", 64)
	hexSecret := strings.Repeat("b", 64)

	var mu sync.Mutex
	var inspectPayload map[string]any
	var approvePayload map[string]any

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/v1/auth/qr/inspect":
			_ = json.NewDecoder(r.Body).Decode(&inspectPayload)
			mu.Lock()
			mu.Unlock()
			_ = json.NewEncoder(w).Encode(api.QRLoginInspectResponse{
				Status:           "pending",
				ConfirmationCode: "654321",
				Device:           "Chrome on Windows",
				ExpiresAt:        time.Now().Add(2 * time.Minute).UTC().Format(time.RFC3339),
			})
		case "/api/v1/auth/qr/approve":
			mu.Lock()
			_ = json.NewDecoder(r.Body).Decode(&approvePayload)
			mu.Unlock()
			_ = json.NewEncoder(w).Encode(map[string]any{"status": "approved"})
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	cl := api.NewClientWithHTTP(srv.URL, "tok-qr", srv.Client())
	app := NewMobileApp(state.NewStore(), cl, ServerConfig{ActiveURL: srv.URL, Token: "tok-qr"})

	// Validation rejections
	if _, err := app.parseMobileQRPayload("https://evil.example/auth/qr#id=" + hexID + "&scan_secret=" + hexSecret); err == nil {
		t.Fatal("expected mismatched origin QR URL to be rejected")
	}
	if _, err := app.parseMobileQRPayload(srv.URL + "/auth/qr?token=secret#id=" + hexID + "&scan_secret=" + hexSecret); err == nil {
		t.Fatal("expected QR URL with ?token= query param to be rejected")
	}
	if _, err := app.parseMobileQRPayload(srv.URL + "/auth/qr#id=short&scan_secret=bad"); err == nil {
		t.Fatal("expected short hex id/secret to be rejected")
	}
	if p, err := app.parseMobileQRPayload("astrorder://connect?url=" + srv.URL); err != nil || p.Kind != "deeplink" {
		t.Fatalf("expected astrorder:// deeplink accepted, got (%+v, %v)", p, err)
	}

	// Step 1: Submit valid QR URL -> inspect
	validURL := srv.URL + "/auth/qr#id=" + hexID + "&scan_secret=" + hexSecret
	app.submitMobileQRPayload(validURL)
	ext := app.menusExt()
	w4WaitUntil(t, 2*time.Second, func() bool {
		app.mu.RLock()
		defer app.mu.RUnlock()
		return ext.qrStep == "confirm" && ext.qrInspect != nil && ext.qrInspect.ConfirmationCode == "654321"
	}, "QR inspect confirmation step")

	// Step 2: Approve -> strict payload & done status
	app.decideMobileQRLoginAsync("approve")
	w4WaitUntil(t, 2*time.Second, func() bool {
		app.mu.RLock()
		defer app.mu.RUnlock()
		return ext.qrStep == "done" && strings.Contains(ext.qrStatusMsg, "已授权")
	}, "QR approval completion")

	mu.Lock()
	defer mu.Unlock()
	if approvePayload["decision"] != "approve" || approvePayload["id"] != hexID || approvePayload["scan_secret"] != hexSecret {
		t.Fatalf("unexpected approve payload: %+v", approvePayload)
	}
	if len(approvePayload) != 3 {
		t.Fatalf("approve payload should not contain unknown fields: %+v", approvePayload)
	}
}

func TestW4HandoffCrossEngineResetAndFiltering(t *testing.T) {
	var mu sync.Mutex
	var handoffReq api.HandoffSessionRequest
	var cancelledOp string

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/sessions/__probe__/models":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"models": []api.ModelChoice{
					{Provider: "openai", Model: "gpt-5.4", Label: "GPT-5.4"},
				},
			})
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/sessions/s-agy/handoff":
			mu.Lock()
			_ = json.NewDecoder(r.Body).Decode(&handoffReq)
			mu.Unlock()
			_ = json.NewEncoder(w).Encode(api.HandoffSessionResponse{
				Session: api.Session{
					ID:      "s-codex-new",
					AgentID: "codex-local",
					Title:   "Handed Off Session",
					Status:  "idle",
				},
				MigratedSchedulesCount: 2,
			})
		case r.Method == http.MethodPost && strings.HasPrefix(r.URL.Path, "/api/v1/handoffs/") && strings.HasSuffix(r.URL.Path, "/cancel"):
			mu.Lock()
			cancelledOp = r.URL.Path
			mu.Unlock()
			_ = json.NewEncoder(w).Encode(map[string]any{"cancelled": true})
		default:
			_ = json.NewEncoder(w).Encode(map[string]any{})
		}
	}))
	defer srv.Close()

	st := state.NewStore()
	cl := api.NewClientWithHTTP(srv.URL, "tok-ho", srv.Client())
	app := NewMobileApp(st, cl, ServerConfig{ActiveURL: srv.URL})

	snap := &mobileSnap{
		HasSession:       true,
		ActiveSessionKey: api.ScopeKey("agy-local", "s-agy"),
		Session: api.Session{
			ID:           "s-agy",
			AgentID:      "agy-local",
			Status:       "idle",
			ConnectionID: "local",
		},
		Agent: api.Agent{ID: "agy-local", Kind: "antigravity", ConnectionID: "local", Status: "ready"},
		Agents: []api.Agent{
			{ID: "agy-local", Kind: "antigravity", ConnectionID: "local", Status: "ready"},
			{ID: "codex-local", Kind: "codex", Name: "Codex Local", ConnectionID: "local", Status: "ready"},
			{ID: "codex-ssh", Kind: "codex", ConnectionID: "ssh-prod", Status: "ready"},
			{ID: "bot:helper", Kind: "bot", ConnectionID: "local", Status: "ready"},
			{ID: "hermes-down", Kind: "hermes", ConnectionID: "local", Status: "disconnected"},
		},
	}

	targets := app.eligibleMobileHandoffTargets(snap)
	if len(targets) != 1 || targets[0].ID != "codex-local" {
		t.Fatalf("expected only codex-local eligible, got %+v", targets)
	}

	// Selecting codex target from antigravity resets model/effort to compatible defaults
	ext := app.menusExt()
	app.mu.Lock()
	ext.handoffProvider = "google"
	ext.handoffModel = "gemini-old"
	ext.handoffEffort = ""
	app.mu.Unlock()

	app.selectMobileHandoffTarget(snap, targets[0])
	w4WaitUntil(t, 2*time.Second, func() bool {
		app.mu.RLock()
		defer app.mu.RUnlock()
		return !ext.handoffModelsLoading && ext.handoffModel == "gpt-5.4" && ext.handoffEffort == "medium"
	}, "handoff target models and default effort hydration")

	app.handoffMobileSessionAsync(snap, targets[0])
	w4WaitUntil(t, 2*time.Second, func() bool {
		activeKey := ""
		st.Read(func(s *state.State) { activeKey = s.ActiveSessionKey })
		return activeKey == api.ScopeKey("codex-local", "s-codex-new")
	}, "handoff completion and active session switch")

	mu.Lock()
	req := handoffReq
	mu.Unlock()
	if req.TargetAgentID != "codex-local" || req.Model != "gpt-5.4" || req.Effort != "medium" || !req.ArchiveSource || !req.MigrateSchedules {
		t.Fatalf("unexpected handoff request: %+v", req)
	}

	// Cancel in-flight operation endpoint check
	app.mu.Lock()
	ext.handoffOpID = "op-cancel-test"
	app.mu.Unlock()
	app.cancelMobileHandoffAsync()
	w4WaitUntil(t, 2*time.Second, func() bool {
		mu.Lock()
		defer mu.Unlock()
		return strings.Contains(cancelledOp, "op-cancel-test")
	}, "cancel handoff API call")
}

func TestW4BrowserMirrorScreenshotNavigateInteractAndTabs(t *testing.T) {
	pngData := w4TinyPNGDataURL(t)
	var mu sync.Mutex
	var actions []string

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/v1/browser/screenshot":
			_ = json.NewEncoder(w).Encode(api.BrowserSnapshot{
				URL:            "https://example.com",
				Title:          "Example",
				Screenshot:     pngData,
				TargetID:       "tab-1",
				ActiveTargetID: "tab-1",
				Tabs:           []api.BrowserTab{{ID: "tab-1", Title: "Example", URL: "https://example.com", Active: true}},
			})
		case "/api/v1/browser/engine":
			_ = json.NewEncoder(w).Encode(map[string]any{"mode": "chromium", "status": "ready"})
		case "/api/v1/browser/tabs/unowned":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"tabs": []api.BrowserTab{{ID: "tab-orphan", Title: "Orphan Tab", URL: "https://docs.example.com"}},
			})
		case "/api/v1/browser/navigate":
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			mu.Lock()
			actions = append(actions, "navigate:"+mobAnyStr(body["url"]))
			mu.Unlock()
			_ = json.NewEncoder(w).Encode(api.BrowserSnapshot{
				URL:        mobAnyStr(body["url"]),
				Title:      "Navigated",
				Screenshot: pngData,
				TargetID:   "tab-1",
			})
		case "/api/v1/browser/interact":
			var body api.BrowserInteractRequest
			_ = json.NewDecoder(r.Body).Decode(&body)
			mu.Lock()
			actions = append(actions, "interact:"+body.Action)
			mu.Unlock()
			_ = json.NewEncoder(w).Encode(api.BrowserSnapshot{
				URL:        "https://example.com/clicked",
				Title:      "Clicked",
				Screenshot: pngData,
				TargetID:   "tab-1",
			})
		case "/api/v1/browser/diagnostics":
			_ = json.NewEncoder(w).Encode(api.BrowserDiagnostics{
				Logs: []api.BrowserLogEntry{{Type: "console.error", Text: "boom"}},
			})
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	cl := api.NewClientWithHTTP(srv.URL, "", srv.Client())
	app := NewMobileApp(state.NewStore(), cl, ServerConfig{ActiveURL: srv.URL})
	snap := &mobileSnap{
		HasSession:       true,
		ActiveSessionKey: api.ScopeKey("codex-1", "s1"),
		Session:          api.Session{ID: "s1", AgentID: "codex-1"},
	}

	app.loadMobileBrowserAsync(snap, true)
	ext := app.menusExt()
	w4WaitUntil(t, 2*time.Second, func() bool {
		app.mu.RLock()
		defer app.mu.RUnlock()
		return !app.browserLoading && ext.browserBmp != nil && len(ext.browserUnowned) == 1
	}, "browser screenshot decoded into bitmap")

	app.navigateMobileBrowserAsync(snap, "astrorder.dev")
	w4WaitUntil(t, 2*time.Second, func() bool {
		app.mu.RLock()
		defer app.mu.RUnlock()
		return !ext.browserBusy && ext.browserSnap != nil && ext.browserSnap.URL == "https://astrorder.dev"
	}, "browser navigate completion")

	rx, ry := 0.5, 0.25
	app.interactMobileBrowserAsync(snap, api.BrowserInteractRequest{Action: "click", RatioX: &rx, RatioY: &ry})
	w4WaitUntil(t, 2*time.Second, func() bool {
		app.mu.RLock()
		defer app.mu.RUnlock()
		return !ext.browserBusy && ext.browserSnap != nil && ext.browserSnap.URL == "https://example.com/clicked"
	}, "browser interact completion")

	app.loadMobileBrowserDiagnosticsAsync(snap)
	w4WaitUntil(t, 2*time.Second, func() bool {
		app.mu.RLock()
		defer app.mu.RUnlock()
		return len(ext.browserDiag) == 1
	}, "browser diagnostics loaded")

	mu.Lock()
	defer mu.Unlock()
	joined := strings.Join(actions, ",")
	if !strings.Contains(joined, "navigate:https://astrorder.dev") || !strings.Contains(joined, "interact:click") {
		t.Fatalf("unexpected browser actions: %v", actions)
	}
}

func TestW4Plugins409PermissionConsentAndMenuGating(t *testing.T) {
	var mu sync.Mutex
	var grantedPerms []string
	var builtinPatched map[string]bool

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/extensions":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"items": []api.PluginSummary{
					{ID: "ext-demo", Name: "Demo Extension", Source: "extension", Enabled: false},
				},
			})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/plugins/settings":
			_ = json.NewEncoder(w).Encode(api.PluginSettingsView{
				Enabled: map[string]bool{
					"blackboard-viewer":     false,
					"browser-mirror-viewer": false,
				},
			})
		case r.Method == http.MethodPut && r.URL.Path == "/api/v1/plugins/settings":
			var patch api.PluginSettingsPatch
			_ = json.NewDecoder(r.Body).Decode(&patch)
			mu.Lock()
			builtinPatched = patch.Enabled
			mu.Unlock()
			_ = json.NewEncoder(w).Encode(api.PluginSettingsView{Enabled: patch.Enabled})
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/extensions/ext-demo/enable":
			var body struct {
				Enabled          bool     `json:"enabled"`
				GrantPermissions []string `json:"grant_permissions"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			if body.Enabled && len(body.GrantPermissions) == 0 {
				w.WriteHeader(http.StatusConflict)
				_ = json.NewEncoder(w).Encode(map[string]any{
					"detail":              "permission_consent_required",
					"pending_permissions": []string{"fs:read", "net:outbound"},
				})
				return
			}
			mu.Lock()
			grantedPerms = body.GrantPermissions
			mu.Unlock()
			_ = json.NewEncoder(w).Encode(api.SetExtensionEnabledResult{
				Item: &api.PluginSummary{ID: "ext-demo", Name: "Demo Extension", Enabled: body.Enabled},
			})
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	st := state.NewStore()
	cl := api.NewClientWithHTTP(srv.URL, "", srv.Client())
	app := NewMobileApp(st, cl, ServerConfig{ActiveURL: srv.URL})

	// P0-8: Default-disabled plugins must report disabled until explicitly enabled
	if app.isMobilePluginEnabled("blackboard-viewer") || app.isMobilePluginEnabled("browser-mirror-viewer") || app.isMobilePluginEnabled("workspace-analytics-gateway") {
		t.Fatal("default-disabled plugins must not be enabled before user enables them")
	}

	app.loadMobilePluginsAsync()
	w4WaitUntil(t, 2*time.Second, func() bool {
		app.mu.RLock()
		defer app.mu.RUnlock()
		return !app.pluginsLoading && len(app.plugins) >= 10
	}, "merged builtin + extension plugins loaded")

	// P0-5: Enabling extension that returns HTTP 409 must NOT stay enabled and must open permission consent
	app.toggleMobilePluginAsync("ext-demo", false, true)
	ext := app.menusExt()
	w4WaitUntil(t, 2*time.Second, func() bool {
		app.mu.RLock()
		defer app.mu.RUnlock()
		return ext.pluginPendingPermID == "ext-demo" && len(ext.pluginPendingPerms) == 2
	}, "HTTP 409 permission consent pending state")

	if st.IsPluginEnabled("ext-demo") {
		t.Fatal("ext-demo must remain disabled in store while awaiting 409 permission consent")
	}

	// Confirming permission grant enables the extension and syncs store
	app.grantAndEnableMobilePluginAsync("ext-demo", []string{"fs:read", "net:outbound"})
	w4WaitUntil(t, 2*time.Second, func() bool {
		return st.IsPluginEnabled("ext-demo")
	}, "ext-demo enabled after permission grant")

	mu.Lock()
	if len(grantedPerms) != 2 {
		t.Fatalf("expected 2 granted permissions, got %v", grantedPerms)
	}
	mu.Unlock()

	// Built-in plugin toggle uses PUT /api/v1/plugins/settings and syncs store
	app.toggleMobilePluginAsync("blackboard-viewer", true, true)
	w4WaitUntil(t, 2*time.Second, func() bool {
		mu.Lock()
		defer mu.Unlock()
		return builtinPatched != nil && builtinPatched["blackboard-viewer"]
	}, "builtin plugin settings PUT")
	if !st.IsPluginEnabled("blackboard-viewer") {
		t.Fatal("blackboard-viewer should be synced to enabled in store")
	}
}

func TestW4WebOverlayMobileViewAndNoTokenLeak(t *testing.T) {
	cl := api.NewClient(api.Config{BaseURL: "https://hub.example.com:8443", Token: "super-secret-token"})
	st := state.NewStore()
	st.SetDark(true)
	app := NewMobileApp(st, cl, ServerConfig{ActiveURL: "https://hub.example.com:8443", Token: "super-secret-token"})

	got := app.resolveMobileWebURL("/mobile/digest?embed=1&token=leakme", true, nil)
	if !strings.Contains(got, "view=mobile") || !strings.Contains(got, "embed=1") || !strings.Contains(got, "theme=dark") {
		t.Fatalf("resolveMobileWebURL missing mobile/embed/theme params: %q", got)
	}
	if strings.Contains(got, "token=") || strings.Contains(got, "super-secret-token") || strings.Contains(got, "leakme") {
		t.Fatalf("resolveMobileWebURL leaked plaintext token in URL: %q", got)
	}

	// Third-party URL must not be rewritten or receive view=mobile/token
	thirdParty := "https://external.vendor.test/docs?a=1"
	if out := app.resolveMobileWebURL(thirdParty, true, nil); out != thirdParty {
		t.Fatalf("third-party URL was unexpectedly rewritten: got %q want %q", out, thirdParty)
	}
	// Non-http(s) scheme must pass through safely untouched
	if out := app.resolveMobileWebURL("mailto:test@example.com", true, nil); out != "mailto:test@example.com" {
		t.Fatalf("non-http URL unexpectedly altered: %q", out)
	}
}

func TestW4KernelsTypedJSONParsingAndSafetyBoundary(t *testing.T) {
	cards, hasApp, updAvail := parseMobileKernelCards(map[string]any{
		"app": map[string]any{
			"healthy": false,
			"state":   "degraded",
			"version": "2.4.0",
			"process": map[string]any{"pid": float64(4242)},
		},
		"daemon": map[string]any{
			"status":          "running",
			"version":         "2.4.0",
			"process":         map[string]any{"pid": float64(5151)},
			"active_sessions": map[string]any{"s1": true, "s2": true},
		},
		"update": map[string]any{
			"update_available": true,
			"current_version":  "2.4.0",
			"staged_version":   "2.5.0",
		},
	})
	if !hasApp || !updAvail || len(cards) != 3 {
		t.Fatalf("parseMobileKernelCards unexpected summary: hasApp=%v updAvail=%v cards=%+v", hasApp, updAvail, cards)
	}
	if cards[0].Key != "app" || cards[0].Tone != "error" || !strings.Contains(strings.Join(cards[0].Details, " "), "PID 4242") {
		t.Fatalf("app card should report error tone and nested PID 4242: %+v", cards[0])
	}
	if cards[1].Key != "daemon" || cards[1].Tone != "healthy" || !strings.Contains(strings.Join(cards[1].Details, " "), "活跃会话 2") {
		t.Fatalf("daemon card should report healthy tone and 2 active sessions: %+v", cards[1])
	}
	if cards[2].Key != "update" || cards[2].Tone != "warn" || cards[2].StatusText == "running" {
		t.Fatalf("update card must report warn tone when update_available=true, never running: %+v", cards[2])
	}
}

func TestW4SessionSheetsCrossSessionCacheIsolation(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if strings.Contains(r.URL.Path, "/sB/") || strings.Contains(r.URL.RawQuery, "sB") {
			// Return empty lists for Session B
			switch {
			case strings.HasSuffix(r.URL.Path, "/checkpoints"):
				_ = json.NewEncoder(w).Encode(map[string]any{"items": []api.SessionCheckpoint{}})
			case strings.HasSuffix(r.URL.Path, "/schedules"):
				_ = json.NewEncoder(w).Encode(map[string]any{"items": []api.SessionSchedule{}})
			case strings.HasSuffix(r.URL.Path, "/tasks"):
				_ = json.NewEncoder(w).Encode(map[string]any{"items": []api.Task{}})
			default:
				_ = json.NewEncoder(w).Encode(map[string]any{})
			}
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{})
	}))
	defer srv.Close()

	cl := api.NewClientWithHTTP(srv.URL, "", srv.Client())
	app := NewMobileApp(state.NewStore(), cl, ServerConfig{ActiveURL: srv.URL})
	ext := app.menusExt()

	// Seed stale data from Session A
	keyA := api.ScopeKey("codex-1", "sA")
	app.mu.Lock()
	app.cpSessionKey = keyA
	app.checkpoints = []api.SessionCheckpoint{{ID: "cp-from-A"}}
	app.schedSessionKey = keyA
	app.sessionSchedules = []api.SessionSchedule{{ID: "sc-from-A"}}
	app.swarmSessionKey = keyA
	app.swarmTasks = []api.Task{{ID: "tk-from-A"}}
	app.bbSessionKey = keyA
	app.blackboard = []api.BlackboardEntry{{Key: "k-from-A", Value: "v"}}
	ext.goalSessionKey = keyA
	ext.goalTask = &api.Task{ID: "goal-from-A"}
	app.mu.Unlock()

	snapB := &mobileSnap{
		HasSession:       true,
		ActiveSessionKey: api.ScopeKey("codex-1", "sB"),
		Session:          api.Session{ID: "sB", AgentID: "codex-1"},
		Agent:            api.Agent{ID: "codex-1", Kind: "codex"},
	}

	app.loadMobileCheckpointsAsync(snapB)
	app.loadMobileSchedulesAsync(snapB)
	app.loadMobileSwarmAsync(snapB)
	app.loadMobileBlackboardAsync(snapB)
	app.loadMobileGoalAsync(snapB)

	// Immediately after calling loaders for Session B, stale Session A caches must ALREADY be cleared!
	app.mu.RLock()
	if len(app.checkpoints) != 0 || len(app.sessionSchedules) != 0 || len(app.swarmTasks) != 0 || len(app.blackboard) != 0 || ext.goalTask != nil {
		app.mu.RUnlock()
		t.Fatal("stale Session A cache leaked after switching to Session B")
	}
	app.mu.RUnlock()
}

func TestW4GoalEngineGateAndReadback(t *testing.T) {
	if !mobGoalSupportedForKind("codex") || !mobGoalSupportedForKind("hermes") {
		t.Fatal("codex and hermes must support Goal Mode")
	}
	if mobGoalSupportedForKind("antigravity") || mobGoalSupportedForKind("grok") {
		t.Fatal("antigravity and grok must NOT support Goal Mode writes")
	}

	var mu sync.Mutex
	var lastStatus string
	var cleared bool

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/sessions/s-goal/tasks":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"items": []api.Task{
					{
						ID:     "goal-1",
						Kind:   "background",
						Title:  "Ship Wave 4",
						Status: "running",
						Progress: map[string]any{
							"type":        "goal",
							"objective":   "Ship Wave 4 mobile parity",
							"goal_status": "active",
						},
					},
				},
			})
		case r.Method == http.MethodPut && r.URL.Path == "/api/v1/sessions/s-goal/goal":
			var body map[string]string
			_ = json.NewDecoder(r.Body).Decode(&body)
			mu.Lock()
			if body["status"] != "" {
				lastStatus = body["status"]
			}
			mu.Unlock()
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true})
		case r.Method == http.MethodDelete && r.URL.Path == "/api/v1/sessions/s-goal/goal":
			mu.Lock()
			cleared = true
			mu.Unlock()
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true})
		default:
			_ = json.NewEncoder(w).Encode(map[string]any{})
		}
	}))
	defer srv.Close()

	cl := api.NewClientWithHTTP(srv.URL, "", srv.Client())
	app := NewMobileApp(state.NewStore(), cl, ServerConfig{ActiveURL: srv.URL})
	snap := &mobileSnap{
		HasSession:       true,
		ActiveSessionKey: api.ScopeKey("codex-1", "s-goal"),
		Session:          api.Session{ID: "s-goal", AgentID: "codex-1", Status: "idle"},
		Agent:            api.Agent{ID: "codex-1", Kind: "codex"},
	}

	app.loadMobileGoalAsync(snap)
	ext := app.menusExt()
	w4WaitUntil(t, 2*time.Second, func() bool {
		app.mu.RLock()
		defer app.mu.RUnlock()
		return ext.goalTask != nil && mobGoalObjective(ext.goalTask) == "Ship Wave 4 mobile parity"
	}, "existing goal readback from tasks")

	app.setMobileGoalStatusAsync(snap, "paused")
	w4WaitUntil(t, 2*time.Second, func() bool {
		mu.Lock()
		defer mu.Unlock()
		return lastStatus == "paused"
	}, "goal pause status call")

	app.clearMobileGoalAsync(snap)
	w4WaitUntil(t, 2*time.Second, func() bool {
		mu.Lock()
		defer mu.Unlock()
		return cleared
	}, "goal clear call")
}

func TestW4QuickPromptPreservesDraftAndRenameRollbackAndBlackboardDraft(t *testing.T) {
	var mu sync.Mutex
	var cmdPayloads []api.CommandPayload

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/commands":
			var p api.CommandPayload
			_ = json.NewDecoder(r.Body).Decode(&p)
			mu.Lock()
			cmdPayloads = append(cmdPayloads, p)
			mu.Unlock()
			_ = json.NewEncoder(w).Encode(api.Command{ID: p.ID, Action: p.Action, State: "accepted"})
		case r.Method == http.MethodPatch && strings.HasPrefix(r.URL.Path, "/api/v1/sessions/"):
			w.WriteHeader(http.StatusInternalServerError)
			_ = json.NewEncoder(w).Encode(map[string]any{"detail": "rename rejected"})
		case r.Method == http.MethodPut && strings.Contains(r.URL.Path, "/api/v1/blackboard/"):
			w.WriteHeader(http.StatusBadRequest)
			_ = json.NewEncoder(w).Encode(map[string]any{"detail": "blackboard write failed"})
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	st := state.NewStore()
	key := api.ScopeKey("codex-1", "s-draft")
	st.Update(func(s *state.State) {
		s.Sessions[key] = api.Session{ID: "s-draft", AgentID: "codex-1", Title: "Original Title", Status: "idle"}
		s.ActiveSessionKey = key
		s.Composer.Input = "my unsent user draft"
		s.Composer.Attachments = []state.ComposerAttachment{{Key: "att-1"}}
	})

	cl := api.NewClientWithHTTP(srv.URL, "", srv.Client())
	app := NewMobileApp(st, cl, ServerConfig{ActiveURL: srv.URL})
	app.setComposerText("my unsent user draft")

	snap, _ := app.peekSnapshot()
	app.sendQuickPrompt(&snap, "继续")

	w4WaitUntil(t, 2*time.Second, func() bool {
		mu.Lock()
		defer mu.Unlock()
		return len(cmdPayloads) == 1 && cmdPayloads[0].Text == "继续"
	}, "quick prompt sent")

	// Composer draft and attachments MUST remain completely intact (P1-13)
	if app.composerText() != "my unsent user draft" {
		t.Fatalf("sendQuickPrompt overwrote composerInput: got %q", app.composerText())
	}
	st.Read(func(s *state.State) {
		if s.Composer.Input != "my unsent user draft" || len(s.Composer.Attachments) != 1 {
			t.Fatalf("sendQuickPrompt mutated store composer draft/attachments: %+v", s.Composer)
		}
	})

	// Rename failure must roll back title to "Original Title" (P1-16)
	app.commitRenameActiveSession(&snap, "New Bad Title")
	w4WaitUntil(t, 2*time.Second, func() bool {
		title := ""
		st.Read(func(s *state.State) { title = s.Sessions[key].Title })
		return title == "Original Title"
	}, "rename failure rollback")

	// Blackboard write failure must NOT wipe typed key/value signals (P1-16)
	keySig := ui.NewSignal("arch_decision").OwnedWrite()
	valSig := ui.NewSignal("keep_draft_on_fail").OwnedWrite()
	app.writeMobileBlackboardAsync(&snap, "arch_decision", "keep_draft_on_fail", keySig, valSig)
	w4WaitUntil(t, 2*time.Second, func() bool {
		hasErrToast := false
		st.Read(func(s *state.State) {
			for _, ts := range s.Toasts {
				if strings.Contains(ts.Message, "写入黑板失败") {
					hasErrToast = true
				}
			}
		})
		return hasErrToast
	}, "blackboard failure toast")
	if keySig.Peek() != "arch_decision" || valSig.Peek() != "keep_draft_on_fail" {
		t.Fatalf("blackboard failure unexpectedly cleared draft inputs: (%q, %q)", keySig.Peek(), valSig.Peek())
	}

	// Responsive sheet height shrinks when keyboard / landscape reduces viewport (P2-1)
	portrait := mobSheetScrollMaxHeight(&mobileSnap{ViewportH: 844, SafeTop: 47, SafeBottom: 34}, 80)
	keyboardUp := mobSheetScrollMaxHeight(&mobileSnap{ViewportH: 844, SafeTop: 47, SafeBottom: 330}, 80)
	if !(keyboardUp < portrait && keyboardUp >= 120) {
		t.Fatalf("expected responsive sheet height to shrink with keyboard: portrait=%v keyboardUp=%v", portrait, keyboardUp)
	}
}

func TestW4UIMenusPluginGatingKernelsConfirmAndExpandedStash(t *testing.T) {
	st := state.NewStore()
	key := api.ScopeKey("codex-local", "sess-ui-1")
	st.Update(func(s *state.State) {
		s.Connected = true
		s.Agents["codex-local"] = api.Agent{ID: "codex-local", Name: "Codex Local", Kind: "codex", Status: "ready", Capabilities: []string{"chat", "stop"}}
		s.Sessions[key] = api.Session{
			ID:      "sess-ui-1",
			AgentID: "codex-local",
			Title:   "UI Gate Test",
			Status:  "idle",
		}
		s.ActiveSessionKey = key
		s.Approvals["ap-ui-1"] = api.Approval{ID: "ap-ui-1", AgentID: "codex-local", SessionID: "sess-ui-1", Title: "Run go test", State: "pending"}
	})
	app := NewMobileApp(st, nil, ServerConfig{ActiveURL: "http://127.0.0.1:18080"})
	tt := newIPhone15ProTester(t, app)

	// 1. P0-8: Global menu hides default-disabled "模型网关" until enabled
	app.globalMenuOpen = true
	app.notifySheet()
	tt.Frame()
	if _, ok := tt.Find("模型网关"); ok {
		t.Fatal("global menu must hide 模型网关 when workspace-analytics-gateway is disabled")
	}
	st.SetPluginEnabled("workspace-analytics-gateway", true)
	app.notifySheet()
	tt.Frame()
	if _, ok := tt.Find("模型网关"); !ok {
		t.Fatalf("global menu should show 模型网关 once enabled, texts=%v", tt.Texts())
	}
	app.globalMenuOpen = false

	// 2. P0-8: Session menu hides default-disabled "黑板" & "浏览器镜像" until enabled
	app.sessionMenuOpen = true
	app.notifySheet()
	tt.Frame()
	if _, ok := tt.Find("黑板"); ok {
		t.Fatal("session menu must hide 黑板 when blackboard-viewer is disabled")
	}
	if _, ok := tt.Find("浏览器镜像"); ok {
		t.Fatal("session menu must hide 浏览器镜像 when browser-mirror-viewer is disabled")
	}
	st.SetPluginEnabled("blackboard-viewer", true)
	st.SetPluginEnabled("browser-mirror-viewer", true)
	app.notifySheet()
	tt.Frame()
	if _, ok := tt.Find("黑板"); !ok {
		t.Fatalf("session menu should show 黑板 once enabled, texts=%v", tt.Texts())
	}
	if _, ok := tt.Find("浏览器镜像"); !ok {
		t.Fatalf("session menu should show 浏览器镜像 once enabled, texts=%v", tt.Texts())
	}
	app.sessionMenuOpen = false

	// 3. P1-2 + AGENTS.md: Kernels sheet displays red/warn badges, NO daemon restart button, 2-step app restart confirm
	app.mu.Lock()
	app.kernelsStatus = map[string]any{
		"app":    map[string]any{"healthy": false, "state": "degraded", "process": map[string]any{"pid": float64(777)}},
		"daemon": map[string]any{"status": "running", "process": map[string]any{"pid": float64(888)}},
		"update": map[string]any{"update_available": true, "staged_version": "2.6.0"},
	}
	app.mu.Unlock()
	app.activeSessionSheet = "kernels"
	app.notifySheet()
	tt.Frame()
	if _, ok := tt.Find("双内核运维边界说明"); !ok {
		t.Fatalf("kernels sheet missing AGENTS.md safety notice, texts=%v", tt.Texts())
	}
	for _, txt := range tt.Texts() {
		if strings.Contains(txt, "重启小内核") || strings.Contains(txt, "激活小内核") {
			t.Fatalf("AGENTS.md violation: kernels sheet must NEVER expose small kernel restart/activate button: %q", txt)
		}
	}
	fingerTap(t, tt, "受控重启大内核")
	if _, ok := tt.Find("确认受控重启大内核 (app-server)？"); !ok {
		t.Fatalf("tapping app restart should open 2-step confirmation dialog, texts=%v", tt.Texts())
	}

	// 4. P1-16: Expanded editor empty stash opens draft-shelf without closing it
	app.setComposerText("")
	app.activeSessionSheet = "expanded-editor"
	app.notifySheet()
	tt.Frame()
	fingerTap(t, tt, "草稿箱")
	if app.activeSessionSheet != "draft-shelf" {
		t.Fatalf("empty stash from expanded-editor should open draft-shelf, got %q", app.activeSessionSheet)
	}

	// 5. P2-8: Status sheet renders inline current-session approval actions & model+approval button
	app.activeSessionSheet = "status"
	app.notifySheet()
	tt.Frame()
	if _, ok := tt.Find("批准审批"); !ok {
		t.Fatalf("status sheet should render inline approval action, texts=%v", tt.Texts())
	}
	if _, ok := tt.Find("切换模型"); !ok {
		t.Fatalf("status sheet should render model switch action, texts=%v", tt.Texts())
	}

	// 6. P1-13: Confirm stop-all sheet renders 2-step confirmation
	app.activeSessionSheet = "confirm-stop-all"
	app.notifySheet()
	tt.Frame()
	if _, ok := tt.Find("确认终止全部任务"); !ok {
		t.Fatalf("confirm-stop-all sheet missing confirmation CTA, texts=%v", tt.Texts())
	}
}
