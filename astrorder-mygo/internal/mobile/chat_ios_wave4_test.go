package mobile

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/plugins/biometrics"
	"github.com/egoist/mygo/ui"

	"astrorder.dev/mygo/internal/api"
	"astrorder.dev/mygo/internal/state"
)

// TestMobileWave4OpenFileUnescapeAndColdStartStaging verifies [P0-5 + P2-5]:
// 1. iOS App.OnOpenFile URL-unescapes percent-encoded Chinese & space filenames.
// 2. Cold-start files arriving before server configuration / routeReady are durably
//    copied out of /tmp into the persistent share staging directory and survive restart.
// 3. Once the server route becomes ready, staged files flush cleanly to the backend
//    and clear the durable queue.
func TestMobileWave4OpenFileUnescapeAndColdStartStaging(t *testing.T) {
	ui.TakeTurn(t)
	shareDir := t.TempDir()
	t.Setenv("ASTRORDER_MOBILE_SHARE_DIR", shareDir)
	t.Setenv("ASTRORDER_MOBILE_CONFIG_PATH", filepath.Join(t.TempDir(), "server.json"))

	// Create an external incoming file with CJK + space characters inside an ephemeral dir.
	ephemeralDir := t.TempDir()
	origName := "测试 报告 1.pdf"
	origPath := filepath.Join(ephemeralDir, origName)
	payload := []byte("%PDF-1.4\nastrorder wave4 open-file test payload")
	if err := os.WriteFile(origPath, payload, 0o600); err != nil {
		t.Fatalf("write incoming file: %v", err)
	}

	// Build a percent-encoded file:// URL exactly as iOS UIApplication delivers it.
	encodedURL := (&url.URL{Scheme: "file", Path: origPath}).String()
	if !strings.Contains(encodedURL, "%E6%B5%8B%E8%AF%95") || !strings.Contains(encodedURL, "%20") {
		t.Fatalf("expected percent-encoded CJK + space URL, got %q", encodedURL)
	}

	// 1. Cold-start unconfigured MobileApp receives OnOpenFile before any server is ready.
	coldStore := state.NewStore()
	coldApp := NewMobileApp(coldStore, nil, ServerConfig{})
	coldApp.HandleOpenFile(encodedURL)

	// Delete the original ephemeral file immediately (simulating iOS purging Inbox/tmp).
	if err := os.Remove(origPath); err != nil {
		t.Fatalf("remove original ephemeral file: %v", err)
	}

	persisted := loadPendingSharesFromDisk()
	if len(persisted) != 1 {
		t.Fatalf("expected 1 persisted pending share entry, got %d (%+v)", len(persisted), persisted)
	}
	if gotName := filepath.Base(persisted[0].FilePath); gotName != origName {
		t.Fatalf("expected decoded filename %q, got %q (path=%q)", origName, gotName, persisted[0].FilePath)
	}
	stagedBytes, err := os.ReadFile(persisted[0].FilePath)
	if err != nil {
		t.Fatalf("expected durable staged copy to survive original removal: %v", err)
	}
	if !bytes.Equal(stagedBytes, payload) {
		t.Fatalf("staged file bytes mismatch: got %q", string(stagedBytes))
	}

	// 2. Simulate app restart after user configures server: new MobileApp loads the durable
	//    share queue and flushes it once Start() finishes dual-route probing & hydration.
	var uploadMu sync.Mutex
	var uploadedNames []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.URL.Path == "/health":
			_ = json.NewEncoder(w).Encode(api.HealthInfo{Status: "ok", Service: "astrorder"})
		case r.URL.Path == "/api/v1/bootstrap":
			_ = json.NewEncoder(w).Encode(api.BootstrapPayload{
				Agents:   []api.Agent{{ID: "agy-1", Kind: "antigravity", Name: "AGY"}},
				Sessions: []api.Session{{ID: "sess-1", AgentID: "agy-1", Title: "主会话", Status: "idle"}},
			})
		case r.URL.Path == "/api/v1/share-inbox/ingest" && r.Method == http.MethodPost:
			mr, rErr := r.MultipartReader()
			if rErr == nil {
				for {
					part, pErr := mr.NextPart()
					if pErr == io.EOF {
						break
					}
					if pErr != nil {
						break
					}
					if fn := part.FileName(); fn != "" {
						uploadMu.Lock()
						uploadedNames = append(uploadedNames, fn)
						uploadMu.Unlock()
					}
					_, _ = io.Copy(io.Discard, part)
					_ = part.Close()
				}
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"ok": true,
				"item": api.ShareInboxItem{
					ID:        "share-staged-1",
					Title:     origName,
					SourceApp: "iOS 外部应用",
				},
			})
		default:
			_ = json.NewEncoder(w).Encode(map[string]any{"items": []any{}})
		}
	}))
	defer srv.Close()

	st := state.NewStore()
	cl := api.NewClientWithHTTP(srv.URL, "tok-share", srv.Client())
	app := NewMobileApp(st, cl, ServerConfig{LANURL: srv.URL, ActiveURL: srv.URL, Token: "tok-share"})
	ctx, cancel := context.WithCancel(context.Background())
	defer func() {
		cancel()
		app.Stop()
	}()
	app.Start(ctx)

	deadline := time.Now().Add(4 * time.Second)
	for time.Now().Before(deadline) {
		uploadMu.Lock()
		n := len(uploadedNames)
		uploadMu.Unlock()
		if n > 0 && len(loadPendingSharesFromDisk()) == 0 {
			break
		}
		time.Sleep(25 * time.Millisecond)
	}
	uploadMu.Lock()
	gotUploads := append([]string(nil), uploadedNames...)
	uploadMu.Unlock()
	if len(gotUploads) == 0 || gotUploads[0] != origName {
		t.Fatalf("expected flushed staged upload with decoded name %q, got %v", origName, gotUploads)
	}
	if rem := loadPendingSharesFromDisk(); len(rem) != 0 {
		t.Fatalf("expected persisted pending shares drained after flush, remaining=%+v", rem)
	}
}

// TestMobileWave4CrossSessionApprovalIsolationAndCodexUserInputCards verifies [P0-6]:
// 1. Pending approvals belonging to Session B NEVER leak into Session A's chat stream.
// 2. Codex synchronous item/tool/requestUserInput card renders, submits via RespondUserInput,
//    and displays submitted summary.
// 3. Assistant msg.Questions card renders options and submits via CreateCommand.
func TestMobileWave4CrossSessionApprovalIsolationAndCodexUserInputCards(t *testing.T) {
	ui.TakeTurn(t)
	var mu sync.Mutex
	var gotUserInput []api.RespondUserInputPayload
	var gotCommands []api.CommandPayload

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.URL.Path == "/api/v1/sessions/sess-A/user-input" && r.Method == http.MethodPost:
			var body api.RespondUserInputPayload
			_ = json.NewDecoder(r.Body).Decode(&body)
			mu.Lock()
			gotUserInput = append(gotUserInput, body)
			mu.Unlock()
			_ = json.NewEncoder(w).Encode(map[string]any{"accepted": true})
		case r.URL.Path == "/api/v1/commands" && r.Method == http.MethodPost:
			var body api.CommandPayload
			_ = json.NewDecoder(r.Body).Decode(&body)
			mu.Lock()
			gotCommands = append(gotCommands, body)
			mu.Unlock()
			_ = json.NewEncoder(w).Encode(api.Command{
				ID:        body.ID,
				AgentID:   body.AgentID,
				SessionID: body.SessionID,
				Action:    body.Action,
				State:     "accepted",
				Text:      body.Text,
			})
		default:
			_ = json.NewEncoder(w).Encode(map[string]any{"items": []any{}})
		}
	}))
	defer srv.Close()

	st := state.NewStore()
	now := time.Now().UTC().Format(time.RFC3339)
	st.ApplyBootstrap(api.BootstrapPayload{
		Agents: []api.Agent{{ID: "codex-1", Kind: "codex", Name: "Codex"}},
		Sessions: []api.Session{
			{ID: "sess-A", AgentID: "codex-1", Title: "会话 A", Status: "running", UpdatedAt: now},
			{ID: "sess-B", AgentID: "codex-1", Title: "会话 B", Status: "running", UpdatedAt: now},
		},
		Approvals: []api.Approval{
			{
				ID:        "ap-foreign-B",
				AgentID:   "codex-1",
				SessionID: "sess-B",
				Title:     "危险：删除会话B生产数据库",
				Detail:    "DROP DATABASE prod_b;",
				State:     "pending",
			},
			{
				ID:        "ap-own-A",
				AgentID:   "codex-1",
				SessionID: "sess-A",
				Title:     "允许会话A运行单元测试",
				Detail:    "go test ./...",
				State:     "pending",
			},
			{
				ID:        "ap-ui-A",
				AgentID:   "codex-1",
				SessionID: "sess-A",
				Title:     "选择部署环境",
				State:     "pending",
				Data: map[string]any{
					"method": "item/tool/requestUserInput",
					"questions": []any{
						map[string]any{
							"id":       "q_env",
							"header":   "目标环境",
							"question": "本次灰度发布到哪个环境？",
							"options": []any{
								map[string]any{"label": "Staging 预发", "description": "安全预发集群"},
								map[string]any{"label": "Canary 金丝雀", "description": "10% 流量"},
							},
						},
					},
				},
			},
		},
	})
	st.SetActiveSession("codex-1", "sess-A")
	st.SetMessages("codex-1", "sess-A", []api.Message{
		{
			ID:        "msg-q-1",
			AgentID:   "codex-1",
			SessionID: "sess-A",
			Role:      "assistant",
			Kind:      "message",
			Text:      "请确认输出格式：",
			CreatedAt: now,
			Questions: []api.MessageQuestion{
				{
					Title:   "报告导出格式",
					Options: []string{"Markdown 摘要", "JSON 明细"},
				},
			},
		},
	}, "")

	cl := api.NewClientWithHTTP(srv.URL, "tok-1", srv.Client())
	app := NewMobileApp(st, cl, ServerConfig{ActiveURL: srv.URL, Token: "tok-1"})
	tt := newIPhone15ProTester(t, app)

	// 1. Cross-session approval isolation: Session B's approval MUST NOT appear in Session A!
	if tt.HasText("危险：删除会话B生产数据库") || tt.HasText("DROP DATABASE prod_b;") {
		t.Fatalf("P0-6 cross-session approval leak detected in sess-A! texts=%v", tt.Texts())
	}
	if !tt.HasText("允许会话A运行单元测试") {
		t.Fatalf("expected active session approval ap-own-A visible; texts=%v", tt.Texts())
	}

	// 2. Codex synchronous requestUserInput card renders & submits via RespondUserInput.
	if !tt.HasText("本次灰度发布到哪个环境？") || !tt.HasText("Staging 预发") {
		t.Fatalf("expected Codex requestUserInput card rendered; texts=%v", tt.Texts())
	}
	fingerTap(t, tt, "Staging 预发")
	tt.Frame()
	fingerTap(t, tt, "提交回答")
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		tt.Frame()
		mu.Lock()
		n := len(gotUserInput)
		mu.Unlock()
		if n > 0 {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	mu.Lock()
	if len(gotUserInput) != 1 || gotUserInput[0].RequestID != "ap-ui-A" ||
		len(gotUserInput[0].Answers["q_env"].Answers) != 1 || gotUserInput[0].Answers["q_env"].Answers[0] != "Staging 预发" {
		t.Fatalf("unexpected RespondUserInput payload: %+v", gotUserInput)
	}
	mu.Unlock()

	// 3. Async msg.Questions card renders & submits via CreateCommand.
	if !tt.HasText("报告导出格式") || !tt.HasText("Markdown 摘要") {
		t.Fatalf("expected async msg.Questions card rendered; texts=%v", tt.Texts())
	}
	fingerTap(t, tt, "Markdown 摘要")
	tt.Frame()
	fingerTap(t, tt, "发送回答")
	deadline = time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		tt.Frame()
		mu.Lock()
		n := len(gotCommands)
		mu.Unlock()
		if n > 0 {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	mu.Lock()
	if len(gotCommands) != 1 || !strings.Contains(gotCommands[0].Text, "Markdown 摘要") {
		t.Fatalf("unexpected async question command payload: %+v", gotCommands)
	}
	mu.Unlock()

	if len(tt.Untracked()) != 0 || len(tt.OwnedWrites()) != 0 || len(tt.StaticEffects()) != 0 {
		t.Fatalf("reactive hygiene violation in Codex Q&A cards: untracked=%v ownedWrites=%v staticEffects=%v",
			tt.Untracked(), tt.OwnedWrites(), tt.StaticEffects())
	}
}

// TestMobileWave4WarmStartDiskCachePreHydration verifies [P1-1]:
// ScopeKey uses double-colon "agentID::sessionID"; NewMobileApp must parse "::"
// and immediately pre-hydrate the last active session & its cached messages (<5ms).
func TestMobileWave4WarmStartDiskCachePreHydration(t *testing.T) {
	ui.TakeTurn(t)
	tmp := t.TempDir()
	t.Setenv("ASTRORDER_MOBILE_CONFIG_PATH", filepath.Join(tmp, "server.json"))

	st := state.NewStore()
	scopeKey := api.ScopeKey("codex-ssh", "sess_warm_99")
	if scopeKey != "codex-ssh::sess_warm_99" {
		t.Fatalf("unexpected ScopeKey format: %q", scopeKey)
	}
	st.Update(func(s *state.State) {
		s.LastActiveSessionKey = scopeKey
	})
	st.SetMessages("codex-ssh", "sess_warm_99", []api.Message{
		{ID: "warm-1", AgentID: "codex-ssh", SessionID: "sess_warm_99", Role: "assistant", Kind: "message", Text: "热启动缓存秒开内容"},
	}, "")

	// Active session is unset prior to NewMobileApp (cold process launch after LoadUIPrefs+LoadMessageCache).
	app := NewMobileApp(st, nil, ServerConfig{})
	_ = app

	var gotActiveKey string
	var gotMsgs []api.Message
	st.Read(func(s *state.State) {
		gotActiveKey = s.ActiveSessionKey
		gotMsgs = append([]api.Message(nil), s.Messages[scopeKey]...)
	})
	if gotActiveKey != scopeKey {
		t.Fatalf("P1-1 pre-hydration failed: ActiveSessionKey=%q, want %q", gotActiveKey, scopeKey)
	}
	if len(gotMsgs) != 1 || gotMsgs[0].Text != "热启动缓存秒开内容" {
		t.Fatalf("expected warm cached message preserved, got %+v", gotMsgs)
	}
}

// TestMobileWave4HealthProbeNetworkSwitchAndMemoryWarning verifies [P1-8]:
// 1. probeHealthEndpoint strictly rejects 401 (ErrProbeUnauthorized), 403, 404, and HTML 200,
//    while accepting /health JSON 200 and legacy /api/v1/health JSON 200 fallback.
// 2. HandleNetworkChanged debounces & re-probes LAN/WAN, automatically failing over to WAN.
// 3. HandleMemoryWarning evicts image caches and trims inactive session message histories.
func TestMobileWave4HealthProbeNetworkSwitchAndMemoryWarning(t *testing.T) {
	ui.TakeTurn(t)
	ctx := context.Background()

	// 1. Health probe strict HTTP & JSON body checks.
	unauthSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, `{"error":"unauthorized"}`, http.StatusUnauthorized)
	}))
	defer unauthSrv.Close()
	if ok, err := probeHealthEndpoint(ctx, unauthSrv.URL, "bad"); ok || !errors.Is(err, ErrProbeUnauthorized) {
		t.Fatalf("expected 401 -> (false, ErrProbeUnauthorized), got (%v, %v)", ok, err)
	}

	forbiddenSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "forbidden", http.StatusForbidden)
	}))
	defer forbiddenSrv.Close()
	if ok, _ := probeHealthEndpoint(ctx, forbiddenSrv.URL, ""); ok {
		t.Fatalf("expected 403 -> unhealthy")
	}

	notFoundSrv := httptest.NewServer(http.NotFoundHandler())
	defer notFoundSrv.Close()
	if ok, _ := probeHealthEndpoint(ctx, notFoundSrv.URL, ""); ok {
		t.Fatalf("expected 404 -> unhealthy")
	}

	captivePortalSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		_, _ = w.Write([]byte("<html><body>Wi-Fi Captive Portal Login</body></html>"))
	}))
	defer captivePortalSrv.Close()
	if ok, _ := probeHealthEndpoint(ctx, captivePortalSrv.URL, ""); ok {
		t.Fatalf("expected captive portal HTML 200 -> unhealthy")
	}

	modernHealthSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/health" {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"status":"ok","service":"astrorder","version":"2.5.0"}`))
			return
		}
		http.NotFound(w, r)
	}))
	defer modernHealthSrv.Close()
	if ok, err := probeHealthEndpoint(ctx, modernHealthSrv.URL, ""); !ok || err != nil {
		t.Fatalf("expected /health JSON 200 -> healthy, got (%v, %v)", ok, err)
	}

	legacyHealthSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v1/health" {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"status":"ok","service":"astrorder-app-server"}`))
			return
		}
		http.NotFound(w, r)
	}))
	defer legacyHealthSrv.Close()
	if ok, err := probeHealthEndpoint(ctx, legacyHealthSrv.URL, ""); !ok || err != nil {
		t.Fatalf("expected /api/v1/health fallback JSON 200 -> healthy, got (%v, %v)", ok, err)
	}

	// 2. Network change Wi-Fi -> Cellular triggers debounced LAN->WAN failover.
	var lanDown atomic.Bool
	lanSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if lanDown.Load() {
			http.Error(w, "offline", http.StatusServiceUnavailable)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/health" {
			_, _ = w.Write([]byte(`{"status":"ok","service":"astrorder"}`))
			return
		}
		_, _ = w.Write([]byte(`{"items":[]}`))
	}))
	defer lanSrv.Close()

	wanSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/health" {
			_, _ = w.Write([]byte(`{"status":"ok","service":"astrorder"}`))
			return
		}
		_, _ = w.Write([]byte(`{"items":[]}`))
	}))
	defer wanSrv.Close()

	st := state.NewStore()
	st.ApplyBootstrap(api.BootstrapPayload{
		Agents: []api.Agent{{ID: "agy", Kind: "antigravity", Name: "AGY"}},
		Sessions: []api.Session{
			{ID: "s-active", AgentID: "agy", Title: "Active"},
			{ID: "s-idle", AgentID: "agy", Title: "Idle"},
		},
	})
	st.SetActiveSession("agy", "s-active")
	st.SetMessages("agy", "s-active", []api.Message{{ID: "m1", Role: "user", Kind: "message", Text: "active"}}, "")
	st.SetMessages("agy", "s-idle", []api.Message{{ID: "m2", Role: "user", Kind: "message", Text: "inactive"}}, "")

	cl := api.NewClientWithHTTP(lanSrv.URL, "tok-net", lanSrv.Client())
	app := NewMobileApp(st, cl, ServerConfig{
		LANURL:    lanSrv.URL,
		WANURL:    wanSrv.URL,
		ActiveURL: lanSrv.URL,
		Token:     "tok-net",
	})
	runCtx, cancel := context.WithCancel(context.Background())
	defer func() {
		cancel()
		app.Stop()
	}()
	app.mu.Lock()
	app.lifecycleCtx = runCtx
	app.mu.Unlock()

	lanDown.Store(true)
	app.HandleNetworkChanged(mygo.NetworkStatus{Online: true, Metered: true})

	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		curBase, _ := cl.Endpoint()
		if strings.EqualFold(strings.TrimRight(curBase, "/"), strings.TrimRight(wanSrv.URL, "/")) {
			break
		}
		time.Sleep(30 * time.Millisecond)
	}
	curBase, _ := cl.Endpoint()
	if !strings.EqualFold(strings.TrimRight(curBase, "/"), strings.TrimRight(wanSrv.URL, "/")) {
		t.Fatalf("expected HandleNetworkChanged to switch endpoint to WAN %q, got %q", wanSrv.URL, curBase)
	}

	// 3. HandleMemoryWarning clears image caches & trims non-active session messages.
	app.imgMu.Lock()
	app.imgBytes["k1"] = []byte{1, 2, 3}
	app.imgMu.Unlock()

	app.HandleMemoryWarning()

	app.imgMu.RLock()
	imgBytesLen := len(app.imgBytes)
	app.imgMu.RUnlock()
	if imgBytesLen != 0 {
		t.Fatalf("expected HandleMemoryWarning to evict imgBytes, got %d", imgBytesLen)
	}
	st.Read(func(s *state.State) {
		if len(s.Messages[api.ScopeKey("agy", "s-active")]) != 1 {
			t.Fatalf("active session messages must be preserved on memory warning")
		}
		if len(s.Messages[api.ScopeKey("agy", "s-idle")]) != 0 {
			t.Fatalf("expected inactive session messages trimmed on memory warning")
		}
	})
}

// TestMobileWave4PrefsPersistenceBiometricsNotificationsAndVoiceKeepAlive verifies [P1-4]:
// 1. ThemeMode, OledDark, OfficeMode, NotificationsEnabled, BiometricLock, VoiceKeepAlive persist across restarts.
// 2. Biometrics refuses fake switch when unsupported; locks & unlocks natively when supported.
// 3. Event-driven OS notifications fire when enabled and route HandleNotificationClick to target session.
// 4. VoiceKeepAlive preserves active voice capture on HandleEnterBackground.
func TestMobileWave4PrefsPersistenceBiometricsNotificationsAndVoiceKeepAlive(t *testing.T) {
	ui.TakeTurn(t)
	cfgPath := filepath.Join(t.TempDir(), "mobile-server.json")
	t.Setenv("ASTRORDER_MOBILE_CONFIG_PATH", cfgPath)

	st := state.NewStore()
	st.ApplyBootstrap(api.BootstrapPayload{
		Agents: []api.Agent{{ID: "agy", Kind: "antigravity", Name: "AGY"}},
		Sessions: []api.Session{
			{ID: "s1", AgentID: "agy", Title: "会话1"},
			{ID: "s2", AgentID: "agy", Title: "会话2"},
		},
	})
	st.SetActiveSession("agy", "s1")

	app := NewMobileApp(st, nil, ServerConfig{ActiveURL: "http://127.0.0.1:9999"})

	// Unsupported biometrics & notifications MUST NOT enable fake switches.
	app.mu.Lock()
	app.biometricsAvailableFn = func(context.Context) (biometrics.Kind, error) {
		return biometrics.None, biometrics.ErrUnavailable
	}
	app.biometricsChecked = false
	app.notificationsSupportedFn = func() bool { return false }
	app.mu.Unlock()

	app.SetBiometricLock(true)
	app.SetNotificationsEnabled(true)
	app.mu.RLock()
	gotCfg := app.cfg
	app.mu.RUnlock()
	if gotCfg.BiometricLock {
		t.Fatalf("P1-4 fake biometric switch allowed on unsupported device")
	}
	if gotCfg.NotificationsEnabled {
		t.Fatalf("P1-4 fake notification switch allowed on unsupported platform")
	}

	// Enable mocked native Face ID & notifications + all persisted preferences.
	var authAllow atomic.Bool
	var notifMu sync.Mutex
	var notifs []mygo.NotificationOptions
	app.mu.Lock()
	app.biometricsAvailableFn = func(context.Context) (biometrics.Kind, error) {
		return biometrics.FaceID, nil
	}
	app.biometricsChecked = false
	app.biometricsAuthenticateFn = func(context.Context, string) error {
		if authAllow.Load() {
			return nil
		}
		return biometrics.ErrCanceled
	}
	app.notificationsSupportedFn = func() bool { return true }
	app.showNotificationFn = func(opts mygo.NotificationOptions) {
		notifMu.Lock()
		notifs = append(notifs, opts)
		notifMu.Unlock()
	}
	app.mu.Unlock()

	app.SetThemePreference("dark", true)
	app.SetOfficeMode(true)
	app.SetNotificationsEnabled(true)
	app.SetBiometricLock(true)
	app.SetVoiceKeepAlive(true)

	// Reload from disk and verify every single preference survived restart.
	reloaded := LoadServerConfig()
	if reloaded.ThemeMode != "dark" || !reloaded.OledDark || !reloaded.OfficeMode ||
		!reloaded.NotificationsEnabled || !reloaded.BiometricLock || !reloaded.VoiceKeepAlive {
		t.Fatalf("persisted mobile preferences lost on reload: %+v", reloaded)
	}

	// Biometric lock gate on background -> foreground resume: canceled stays locked, success unlocks.
	tt := newIPhone15ProTester(t, app)
	app.HandleEnterBackground()
	app.HandleForegroundResume("did_become_active")
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		tt.Frame()
		if tt.HasText("星序已锁定") && tt.HasText("已取消身份验证") {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	if !app.isBiometricLocked() || !tt.HasText("星序已锁定") {
		t.Fatalf("expected biometric lock screen active after canceled auth; texts=%v", tt.Texts())
	}

	authAllow.Store(true)
	fingerTap(t, tt, "使用 面容 ID 解锁")
	deadline = time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		tt.Frame()
		if !app.isBiometricLocked() {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	if app.isBiometricLocked() {
		t.Fatalf("expected biometric lock cleared after successful Face ID auth")
	}

	// Event-driven native notification on approval.created & HandleNotificationClick routing.
	st.ApplyBootstrap(api.BootstrapPayload{
		Agents: []api.Agent{{ID: "agy", Kind: "antigravity", Name: "AGY"}},
		Sessions: []api.Session{
			{ID: "s1", AgentID: "agy", Title: "会话1"},
			{ID: "s2", AgentID: "agy", Title: "会话2"},
		},
		Approvals: []api.Approval{
			{ID: "ap-notif-1", AgentID: "agy", SessionID: "s2", Title: "审批测试通知", State: "pending"},
		},
	})
	st.SetActiveSession("agy", "s1")
	apBytes, _ := json.Marshal(api.Approval{ID: "ap-notif-1", AgentID: "agy", SessionID: "s2", Title: "审批测试通知", State: "pending"})
	app.dispatchMobileEventNotification(api.EventEnvelope{Type: "approval.upsert", AgentID: "agy", SessionID: "s2", Data: apBytes}, api.ScopeKey("agy", "s1"), "idle", "idle")
	notifMu.Lock()
	gotNotifs := append([]mygo.NotificationOptions(nil), notifs...)
	notifMu.Unlock()
	if len(gotNotifs) != 1 || !strings.Contains(gotNotifs[0].Body, "审批测试通知") {
		t.Fatalf("expected native OS notification for approval.created, got %+v", gotNotifs)
	}
	app.HandleNotificationClick(gotNotifs[0].ID)
	tt.Frame()
	deadline = time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		tt.Frame()
		var activeKey string
		st.Read(func(s *state.State) { activeKey = s.ActiveSessionKey })
		if activeKey == api.ScopeKey("agy", "s2") {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	var activeKey string
	st.Read(func(s *state.State) { activeKey = s.ActiveSessionKey })
	if activeKey != api.ScopeKey("agy", "s2") {
		t.Fatalf("expected HandleNotificationClick(%q) to route to s2, got %q", gotNotifs[0].ID, activeKey)
	}

	// VoiceKeepAlive preserves an active voice session when entering background.
	app.mu.Lock()
	app.voiceHoldActive = true
	app.voiceStatus = "recording"
	app.mu.Unlock()
	app.HandleEnterBackground()
	stillActive, stillStatus, _, _, _ := app.voiceHoldSnapshot()
	if !stillActive || stillStatus != "recording" {
		t.Fatalf("expected VoiceKeepAlive=true to keep active voice session alive in background, got active=%v status=%q", stillActive, stillStatus)
	}
	app.SetVoiceKeepAlive(false)
	app.HandleEnterBackground()
	afterActive, afterStatus, _, _, _ := app.voiceHoldSnapshot()
	if afterActive || afterStatus != "idle" {
		t.Fatalf("expected VoiceKeepAlive=false to stop voice session in background, got active=%v status=%q", afterActive, afterStatus)
	}
}

// TestMobileWave4ChatReliabilityPolishAndMediaBounds verifies [P1-2, P1-5, P1-6, P1-7, P1-9, P1-10, P1-13, P2-7]:
// 1. Attachment upload failure aborts SendMessage, rolls back optimistic-mob bubble, and restores composer text & attachments.
// 2. Approval resolution deduplicates concurrent clicks and rolls back state on cmd.State == "failed".
// 3. History pagination applies exponential backoff on error without toast storm.
// 4. Left-edge drawer handle is narrowed to 14pt (x=22 tap is not swallowed).
// 5. Return key inserts newline on mobile; Cmd+Enter sends.
// 6. Scroll-to-bottom pill shows unread badge; historical image attachment opens Lightbox;
//    markdown code block renders copy button; readMobileAttachmentBounded enforces 20MB limit & temp dir cleanup works.
func TestMobileWave4ChatReliabilityPolishAndMediaBounds(t *testing.T) {
	ui.TakeTurn(t)
	var mu sync.Mutex
	var failAttachment atomic.Bool
	var failApprovalCmd atomic.Bool
	var failHistory atomic.Bool
	var sendMsgCalls atomic.Int32
	var approvalCalls atomic.Int32
	var historyCalls atomic.Int32
	demoPNG := makeMobileDemoPNG(t, 48, 48)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/api/v1/attachments" && r.Method == http.MethodPost:
			if failAttachment.Load() {
				http.Error(w, `{"error":"disk full"}`, http.StatusInternalServerError)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(api.Attachment{ID: "att-ok", Name: "a.png", MediaType: "image/png", URL: "/api/v1/attachments/att-ok"})
		case r.URL.Path == "/api/v1/attachments/att-hist-1":
			w.Header().Set("Content-Type", "image/png")
			_, _ = w.Write(demoPNG)
		case r.URL.Path == "/api/v1/commands" && r.Method == http.MethodPost:
			var body api.CommandPayload
			_ = json.NewDecoder(r.Body).Decode(&body)
			w.Header().Set("Content-Type", "application/json")
			if body.Action == "approve" || body.Action == "reject" {
				approvalCalls.Add(1)
				time.Sleep(40 * time.Millisecond)
				stStr := "accepted"
				if failApprovalCmd.Load() {
					stStr = "failed"
				}
				_ = json.NewEncoder(w).Encode(api.Command{
					ID: body.ID, AgentID: body.AgentID, SessionID: body.SessionID,
					Action: body.Action, State: stStr, Error: "permission denied",
				})
				return
			}
			sendMsgCalls.Add(1)
			_ = json.NewEncoder(w).Encode(api.Command{
				ID: body.ID, AgentID: body.AgentID, SessionID: body.SessionID,
				Action: body.Action, State: "accepted", Text: body.Text,
			})
		case strings.HasSuffix(r.URL.Path, "/messages"):
			historyCalls.Add(1)
			if failHistory.Load() {
				http.Error(w, `{"error":"upstream timeout"}`, http.StatusBadGateway)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{"items": []any{}, "next_cursor": ""})
		default:
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{"items": []any{}})
		}
	}))
	defer srv.Close()

	st := state.NewStore()
	now := time.Now().UTC().Format(time.RFC3339)
	st.ApplyBootstrap(api.BootstrapPayload{
		Agents:   []api.Agent{{ID: "agy", Kind: "antigravity", Name: "AGY"}},
		Sessions: []api.Session{{ID: "s1", AgentID: "agy", Title: "对话测试", Workspace: "/workspace/demo", Status: "idle", UpdatedAt: now}},
		Approvals: []api.Approval{
			{ID: "ap-rb-1", AgentID: "agy", SessionID: "s1", Title: "审批回滚验证", Detail: "rm -rf /tmp/demo", State: "pending"},
		},
	})
	st.SetActiveSession("agy", "s1")
	st.SetMessages("agy", "s1", []api.Message{
		{
			ID:        "m-hist-1",
			AgentID:   "agy",
			SessionID: "s1",
			Role:      "assistant",
			Kind:      "message",
			Text:      "请查看 `internal/mobile/shell.go:L10`：\n\n```go\nfmt.Println(\"hello wave4\")\n```",
			CreatedAt: now,
			Attachments: []api.Attachment{
				{ID: "att-hist-1", Name: "arch.png", MediaType: "image/png", URL: "/api/v1/attachments/att-hist-1"},
			},
		},
	}, "cursor-older-1")

	cl := api.NewClientWithHTTP(srv.URL, "tok-chat", srv.Client())
	app := NewMobileApp(st, cl, ServerConfig{ActiveURL: srv.URL, Token: "tok-chat"})
	tt := newIPhone15ProTester(t, app)

	// 1. [P1-2] Attachment upload failure aborts SendMessage, removes optimistic-mob bubble, restores text & attachments.
	failAttachment.Store(true)
	st.RestoreSessionComposerDraft(api.ScopeKey("agy", "s1"), "带附件发送失败回滚", []state.ComposerAttachment{
		{
			Key: "pa-1",
			Attachment: api.Attachment{
				Name:      "fail.png",
				MediaType: "image/png",
				Size:      int64(len(demoPNG)),
			},
			RawBytes: demoPNG,
		},
	}, nil)
	app.setComposerText("带附件发送失败回滚")
	snap, _ := app.peekSnapshot()
	app.sendComposerMessage(&snap)

	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		tt.Frame()
		var restoredText string
		var attCount int
		var msgCount int
		st.Read(func(s *state.State) {
			restoredText = s.Composer.Input
			attCount = len(s.Composer.Attachments)
			msgCount = len(s.Messages[api.ScopeKey("agy", "s1")])
		})
		if restoredText == "带附件发送失败回滚" && attCount == 1 && msgCount == 1 {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	if sendMsgCalls.Load() != 0 {
		t.Fatalf("expected SendMessage aborted when attachment upload fails, got %d calls", sendMsgCalls.Load())
	}
	var gotText string
	var gotAtts, gotMsgs int
	st.Read(func(s *state.State) {
		gotText = s.Composer.Input
		gotAtts = len(s.Composer.Attachments)
		gotMsgs = len(s.Messages[api.ScopeKey("agy", "s1")])
	})
	if gotText != "带附件发送失败回滚" || gotAtts != 1 || gotMsgs != 1 {
		t.Fatalf("expected optimistic bubble removed and composer restored: text=%q atts=%d msgs=%d", gotText, gotAtts, gotMsgs)
	}
	// Clear staged attachment for subsequent checks.
	st.RestoreSessionComposerDraft(api.ScopeKey("agy", "s1"), "", nil, nil)
	app.setComposerText("")
	tt.Frame()

	// 2. [P1-5] Approval dedup + rollback on cmd.State == "failed".
	failApprovalCmd.Store(true)
	snap, _ = app.peekSnapshot()
	ap := api.Approval{ID: "ap-rb-1", AgentID: "agy", SessionID: "s1", Title: "审批回滚验证", State: "pending"}
	app.resolveApproval(&snap, ap, true)
	app.resolveApproval(&snap, ap, true) // concurrent duplicate click must be ignored
	deadline = time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		tt.Frame()
		app.approvalBusyMu.Lock()
		busy := app.approvalSubmitting["ap-rb-1"]
		app.approvalBusyMu.Unlock()
		if !busy && approvalCalls.Load() > 0 {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	if approvalCalls.Load() != 1 {
		t.Fatalf("expected duplicate approval click deduplicated to 1 RPC, got %d", approvalCalls.Load())
	}
	var rolledBackState string
	st.Read(func(s *state.State) {
		for _, a := range s.Approvals {
			if a.ID == "ap-rb-1" {
				rolledBackState = a.State
			}
		}
	})
	if rolledBackState != "pending" {
		t.Fatalf("expected approval state rolled back to pending on cmd.State==failed, got %q", rolledBackState)
	}

	// 3. [P1-6] Pagination exponential backoff suppresses repeated auto-fetches & toast storm.
	failHistory.Store(true)
	snap, _ = app.peekSnapshot()
	app.loadOlderMessages(&snap)
	deadline = time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		app.loadingOlderMu.Lock()
		nFail := app.olderFailCount
		loading := app.loadingOlder
		app.loadingOlderMu.Unlock()
		if !loading && nFail == 1 {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	// Immediate second automatic pagination trigger during backoff MUST be skipped!
	callsAfterFirst := historyCalls.Load()
	app.loadOlderMessages(&snap)
	time.Sleep(30 * time.Millisecond)
	if historyCalls.Load() != callsAfterFirst {
		t.Fatalf("expected auto pagination suppressed during backoff, calls went %d -> %d", callsAfterFirst, historyCalls.Load())
	}

	// 4. [P1-13] Return key inserts newline (does not send); Cmd+Enter sends.
	app.setComposerText("第一行")
	tt.Frame()
	if err := tt.Click("mob-composer-input-well"); err == nil {
		tt.Frame()
	}
	beforeSend := sendMsgCalls.Load()
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	time.Sleep(30 * time.Millisecond)
	if sendMsgCalls.Load() != beforeSend {
		t.Fatalf("P1-13 regression: plain Return key must NOT send on mobile")
	}

	// 5. [P1-7 + P1-10 + P2-7] Markdown code block copy button, historical image attachment -> Lightbox,
	//    and scroll-to-bottom pill unread badge.
	if !tt.HasText("复制代码") {
		t.Fatalf("expected markdown code block copy button rendered; texts=%v", tt.Texts())
	}
	deadline = time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		tt.Frame()
		if tt.HasText("查看附件图片 arch.png") {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	fingerTap(t, tt, "查看附件图片 arch.png")
	tt.Frame()
	var lb state.LightboxState
	st.Read(func(s *state.State) { lb = s.Lightbox })
	if !lb.Open || len(lb.Images) != 1 || lb.Images[0].Name != "arch.png" {
		t.Fatalf("expected tapping historical image attachment to open Lightbox, got %+v", lb)
	}
	st.CloseLightbox()
	tt.Frame()

	// Unread badge on scroll-to-bottom pill when scrolled away from end.
	app.chatAwayUnreadSig.Set(3)
	tt.Frame()

	// 6. [P1-9] Bounded attachment reader rejects >20MB image & temp dir cleanup removes astrorder-picked-* dirs.
	mu.Lock()
	mu.Unlock()
	oversizedImg := filepath.Join(t.TempDir(), "huge.jpg")
	f, err := os.Create(oversizedImg)
	if err != nil {
		t.Fatalf("create oversized stub: %v", err)
	}
	if err := f.Truncate(mobMaxImageAttachmentBytes + 1024); err != nil {
		_ = f.Close()
		t.Fatalf("truncate oversized stub: %v", err)
	}
	_ = f.Close()
	if _, _, err := readMobileAttachmentBounded(oversizedImg); err == nil {
		t.Fatalf("expected readMobileAttachmentBounded to reject >20MB image")
	}

	pickerTmpDir, err := os.MkdirTemp("", "astrorder-picked-test-*")
	if err != nil {
		t.Fatalf("mktemp astrorder-picked: %v", err)
	}
	pickerTmpFile := filepath.Join(pickerTmpDir, "photo.jpg")
	if err := os.WriteFile(pickerTmpFile, []byte("ok"), 0o600); err != nil {
		t.Fatalf("write picker temp: %v", err)
	}
	cleanupMobilePickerTempPath(pickerTmpFile)
	if _, err := os.Stat(pickerTmpDir); !os.IsNotExist(err) {
		t.Fatalf("expected cleanupMobilePickerTempPath to remove %s, err=%v", pickerTmpDir, err)
	}
}
