package colab

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coder/websocket"

	"astrorder.dev/app-server/internal/store"
)

type mockColabServer struct {
	server *httptest.Server

	mu                    sync.Mutex
	assignAttempts        []string
	assignResponder       func(acc string, attempt int) (int, map[string]any)
	assignments           []map[string]any
	unassigned            []string
	keepAlives            int
	remoteFiles           map[string][]byte
	executedCodes         []string
	tokenRefreshes        int
	driveRequireConsent   bool
	driveDryRunCalls      int
	driveFinalCalls       int
	driveColabRepliesRecv int
	userInfoEmail         string
}

func newMockColabServer(t *testing.T) *mockColabServer {
	t.Helper()
	m := &mockColabServer{
		remoteFiles: map[string][]byte{},
	}
	mux := http.NewServeMux()

	// OAuth2 token endpoint
	mux.HandleFunc("/oauth/token", func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		grant := r.FormValue("grant_type")
		if grant == "refresh_token" {
			m.mu.Lock()
			m.tokenRefreshes++
			m.mu.Unlock()
			writeJSON(w, http.StatusOK, map[string]any{
				"access_token": "refreshed-access-tok",
				"expires_in":   3600,
				"token_type":   "Bearer",
			})
			return
		}
		if r.FormValue("code") == "bad-code" {
			writeJSON(w, http.StatusBadRequest, map[string]any{
				"error":             "invalid_grant",
				"error_description": "Malformed auth code",
			})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"access_token":  "initial-access-tok",
			"refresh_token": "secret-refresh-tok",
			"expires_in":    3600,
			"token_type":    "Bearer",
		})
	})

	// Google userinfo endpoint
	mux.HandleFunc("/oauth/userinfo", func(w http.ResponseWriter, r *http.Request) {
		m.mu.Lock()
		email := m.userInfoEmail
		m.mu.Unlock()
		if email == "" {
			email = "ultra.user@gmail.com"
		}
		writeJSON(w, http.StatusOK, map[string]any{"email": email})
	})

	// Colab CCU info (with XSSI prefix)
	mux.HandleFunc("/tun/m/ccu-info", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(")]}'\n" + `{"currentBalance":1842.5,"consumptionRateHourly":9.6,"assignmentsCount":1}`))
	})

	// Colab PA v1/user-info
	mux.HandleFunc("/v1/user-info", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, map[string]any{
			"subscriptionTier":        "SUBSCRIPTION_TIER_PRO_PLUS",
			"paidComputeUnitsBalance": 1842.5,
			"consumptionRateHourly":   9.6,
			"assignmentsCount":        1,
			"eligibleGpus":            []string{"G4", "H100", "A100", "L4", "T4"},
		})
	})

	// Public v1beta/runtimes
	mux.HandleFunc("/v1beta/runtimes", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, map[string]any{"runtimes": []any{}})
	})

	// Tunnel assignments list
	mux.HandleFunc("/tun/m/assignments", func(w http.ResponseWriter, r *http.Request) {
		m.mu.Lock()
		items := append([]map[string]any(nil), m.assignments...)
		m.mu.Unlock()
		if items == nil {
			items = []map[string]any{}
		}
		raw, _ := json.Marshal(map[string]any{"assignments": items})
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(append([]byte(")]}'\n"), raw...))
	})

	// Tunnel assign two-step handshake
	mux.HandleFunc("/tun/m/assign", func(w http.ResponseWriter, r *http.Request) {
		acc := r.URL.Query().Get("accelerator")
		if r.Method == http.MethodGet {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(")]}'\n" + `{"token":"xsrf-assign-tok","acc":"` + acc + `","nbh":"abc","variant":"GPU"}`))
			return
		}
		if r.Header.Get(headerXSRFToken) != "xsrf-assign-tok" {
			writeJSONError(w, http.StatusForbidden, "missing xsrf token")
			return
		}
		m.mu.Lock()
		m.assignAttempts = append(m.assignAttempts, acc)
		attempt := len(m.assignAttempts)
		responder := m.assignResponder
		m.mu.Unlock()

		if responder != nil {
			status, body := responder(acc, attempt)
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(status)
			raw, _ := json.Marshal(body)
			_, _ = w.Write(append([]byte(")]}'\n"), raw...))
			return
		}
		w.Header().Set("Content-Type", "application/json")
		body, _ := json.Marshal(map[string]any{
			"accelerator": acc,
			"endpoint":    "m-s-mock-" + strings.ToLower(acc),
			"variant":     1,
			"runtimeProxyInfo": map[string]any{
				"token":                 "proxy-tok-123",
				"tokenExpiresInSeconds": 3600,
				"url":                   m.server.URL,
			},
		})
		_, _ = w.Write(append([]byte(")]}'\n"), body...))
	})

	// Tunnel unassign two-step handshake
	mux.HandleFunc("/tun/m/unassign/", func(w http.ResponseWriter, r *http.Request) {
		ep := strings.TrimPrefix(r.URL.Path, "/tun/m/unassign/")
		if r.Method == http.MethodGet {
			_, _ = w.Write([]byte(")]}'\n" + `{"token":"xsrf-unassign-tok"}`))
			return
		}
		m.mu.Lock()
		m.unassigned = append(m.unassigned, ep)
		m.mu.Unlock()
		_, _ = w.Write([]byte(")]}'\n{}"))
	})

	// Tunnel credentials-propagation for Google Drive dfs_ephemeral mount
	mux.HandleFunc("/tun/m/credentials-propagation/", func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet {
			_, _ = w.Write([]byte(")]}'\n" + `{"token":"xsrf-drive-tok"}`))
			return
		}
		if r.Header.Get(headerXSRFToken) != "xsrf-drive-tok" {
			writeJSONError(w, http.StatusForbidden, "missing drive xsrf token")
			return
		}
		isDryRun := r.URL.Query().Get("dryrun") == "true"
		m.mu.Lock()
		reqConsent := m.driveRequireConsent
		if isDryRun {
			m.driveDryRunCalls++
		} else {
			m.driveFinalCalls++
		}
		m.mu.Unlock()

		if isDryRun && reqConsent {
			_, _ = w.Write([]byte(")]}'\n" + `{"success":false,"unauthorized_redirect_uri":"https://accounts.google.com/o/oauth2/drive-consent-mock"}`))
			return
		}
		_, _ = w.Write([]byte(")]}'\n" + `{"success":true}`))
	})

	// Tunnel keep-alive
	mux.HandleFunc("/tun/m/", func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/keep-alive/") {
			if r.Header.Get(headerColabTunnel) != colabTunnelValue {
				writeJSONError(w, http.StatusForbidden, "missing tunnel header")
				return
			}
			m.mu.Lock()
			m.keepAlives++
			m.mu.Unlock()
			w.WriteHeader(http.StatusOK)
			return
		}
		http.NotFound(w, r)
	})

	// Mock Jupyter Kernel REST + WebSocket
	mux.HandleFunc("/api/kernels", func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet {
			writeJSON(w, http.StatusOK, []any{})
			return
		}
		writeJSON(w, http.StatusCreated, map[string]any{"id": "kern-1"})
	})
	mux.HandleFunc("/api/kernels/kern-1", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, map[string]any{"id": "kern-1"})
	})
	mux.HandleFunc("/api/kernels/kern-1/channels", func(w http.ResponseWriter, r *http.Request) {
		conn, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer conn.Close(websocket.StatusNormalClosure, "bye")
		ctx := r.Context()
		_, raw, err := conn.Read(ctx)
		if err != nil {
			return
		}
		var req jupyterWireMsg
		_ = json.Unmarshal(raw, &req)
		if qsSess := r.URL.Query().Get("session_id"); qsSess == "" || qsSess != req.Header["session"] {
			// Mirror real Jupyter Server ZMQChannelsWebsocketConnection behavior:
			// drop shell replies if query ?session_id= does not match header.session.
			return
		}
		code, _ := req.Content["code"].(string)
		m.mu.Lock()
		m.executedCodes = append(m.executedCodes, code)
		m.mu.Unlock()

		parent := req.Header
		streamText := "MiniMax H3 render done\n"
		if strings.Contains(code, "__ASTR_GPU__") {
			streamText = "__ASTR_GPU__NVIDIA RTX PRO 6000 Blackwell, 71200, 98304, 94\n"
		}
		sendMsg := func(msgType string, content map[string]any) {
			msg := jupyterWireMsg{
				Header:       map[string]any{"msg_type": msgType},
				ParentHeader: parent,
				Content:      content,
			}
			b, _ := json.Marshal(msg)
			_ = conn.Write(ctx, websocket.MessageText, b)
		}

		// Simulate Colab's dfs_ephemeral Drive mount handshake when drive.mount runs.
		if strings.Contains(code, "drive.mount") {
			reqMsg := jupyterWireMsg{
				Header:       map[string]any{"msg_id": "colab-req-1", "msg_type": "colab_request"},
				ParentHeader: parent,
				Metadata:     map[string]any{"colab_msg_id": "dfs-msg-99"},
				Content: map[string]any{
					"request": map[string]any{"authType": "dfs_ephemeral"},
				},
			}
			b, _ := json.Marshal(reqMsg)
			_ = conn.Write(ctx, websocket.MessageText, b)

			// Wait for input_reply with colab_reply from Astrorder Go backend!
			_, replyRaw, rErr := conn.Read(ctx)
			if rErr == nil {
				var reply jupyterWireMsg
				if json.Unmarshal(replyRaw, &reply) == nil && reply.Channel == "stdin" {
					m.mu.Lock()
					m.driveColabRepliesRecv++
					m.mu.Unlock()
				}
			}
			streamText = `__ASTR_DRIVE_SUMMARY__{"mounted":true,"mount_path":"/content/drive","cache_path":"/content/drive/MyDrive/astrorder-models","total_size_gb":51.0,"cached_models":[{"name":"minimax-h3","path":"/content/drive/MyDrive/astrorder-models/minimax-h3","size_gb":38.4},{"name":"hf","path":"/content/drive/MyDrive/astrorder-models/hf","size_gb":12.6}]}` + "\n"
		}

		sendMsg("stream", map[string]any{"name": "stdout", "text": streamText})
		sendMsg("execute_reply", map[string]any{"status": "ok"})
		sendMsg("status", map[string]any{"execution_state": "idle"})
	})

	// Mock Jupyter Contents API
	mux.HandleFunc("/api/contents/", func(w http.ResponseWriter, r *http.Request) {
		rel := strings.TrimPrefix(r.URL.Path, "/api/contents/")
		if r.Method == http.MethodPut {
			var payload struct {
				Content string `json:"content"`
				Format  string `json:"format"`
			}
			_ = json.NewDecoder(r.Body).Decode(&payload)
			raw, _ := base64.StdEncoding.DecodeString(payload.Content)
			m.mu.Lock()
			m.remoteFiles[rel] = raw
			m.mu.Unlock()
			writeJSON(w, http.StatusCreated, map[string]any{"path": rel})
			return
		}
		m.mu.Lock()
		data, ok := m.remoteFiles[rel]
		m.mu.Unlock()
		if !ok {
			writeJSONError(w, http.StatusNotFound, "not found")
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"type":    "file",
			"format":  "base64",
			"content": base64.StdEncoding.EncodeToString(data),
		})
	})

	m.server = httptest.NewServer(mux)
	t.Cleanup(m.server.Close)
	return m
}

func newTestService(t *testing.T, mock *mockColabServer, notifier SessionNotifier) (*Service, string) {
	t.Helper()
	dir := t.TempDir()
	st, err := store.Open(filepath.Join(dir, "app.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)

	svc := NewService(Options{
		Store:             st,
		Context:           ctx,
		SessionNotifier:   notifier,
		ColabDomain:       mock.server.URL,
		ColabPAAPI:        mock.server.URL,
		ColabPublicAPI:    mock.server.URL,
		OAuthTokenURI:     mock.server.URL + "/oauth/token",
		UserInfoURI:       mock.server.URL + "/oauth/userinfo",
		MinBackoff:        15 * time.Millisecond,
		KeepAliveInterval: 30 * time.Millisecond,
	})
	t.Cleanup(func() {
		closeCtx, c := context.WithTimeout(context.Background(), 2*time.Second)
		defer c()
		_ = svc.Close(closeCtx)
	})
	return svc, dir
}

func TestOAuthExchangeProbeAndEncryptedStorage(t *testing.T) {
	mock := newMockColabServer(t)
	svc, _ := newTestService(t, mock, nil)

	// Before auth, overview reports disconnected.
	ov := svc.Overview(context.Background())
	if ov.Account.Connected {
		t.Fatalf("expected disconnected before auth")
	}
	if !strings.Contains(ov.AuthURL, oauthClientID) || !strings.Contains(ov.AuthURL, "colaboratory") {
		t.Fatalf("unexpected auth url: %s", ov.AuthURL)
	}

	// Verify PKCE parameters are included in remote auth URL (mandatory to prevent Google 400 redirect_uri_mismatch).
	if !strings.Contains(ov.AuthURL, "code_challenge=") || !strings.Contains(ov.AuthURL, "code_challenge_method=S256") {
		t.Fatalf("expected PKCE params in auth url, got %s", ov.AuthURL)
	}

	// Exchange valid auth code -> triggers read-only probe (0 CU cost).
	report, err := svc.ExchangeAuthCode(context.Background(), "good-auth-code")
	if err != nil {
		t.Fatalf("ExchangeAuthCode: %v", err)
	}
	if !report.OK || report.Quota == nil || report.Quota.CurrentBalance != 1842.5 || !report.PAUserInfoOK {
		t.Fatalf("unexpected probe report: %+v", report)
	}
	if report.MaskedEmail != "ul***@gmail.com" {
		t.Fatalf("expected masked email, got %q", report.MaskedEmail)
	}

	// Verify secret is sealed (not plaintext) and never returned in Overview JSON.
	ov = svc.Overview(context.Background())
	rawJSON, _ := json.Marshal(ov)
	if strings.Contains(string(rawJSON), "secret-refresh-tok") || strings.Contains(string(rawJSON), "initial-access-tok") {
		t.Fatalf("OAuth token leaked in overview JSON!")
	}
	if !ov.Account.Connected || ov.Quota == nil || ov.Quota.CurrentBalance != 1842.5 {
		t.Fatalf("expected connected overview with quota, got %+v", ov)
	}
}

func TestJobAcquireFallbackExecuteSyncAutoStopAndWakeSession(t *testing.T) {
	mock := newMockColabServer(t)
	mock.remoteFiles["content/h3_output.mp4"] = []byte("FAKE_MP4_VIDEO_BYTES_123456")

	// First G4 attempt returns 412 (capacity full), fallback to A100 succeeds!
	mock.assignResponder = func(acc string, attempt int) (int, map[string]any) {
		if acc == "G4" {
			return http.StatusPreconditionFailed, map[string]any{"error": map[string]any{"message": "G4 capacity full"}}
		}
		return http.StatusOK, map[string]any{
			"accelerator": acc,
			"endpoint":    "m-s-a100-01",
			"variant":     1,
			"runtimeProxyInfo": map[string]any{
				"token":                 "proxy-tok-a100",
				"tokenExpiresInSeconds": 3600,
				"url":                   mock.server.URL,
			},
		}
	}

	var wakeMessages []string
	var wakeMu sync.Mutex
	notifier := SessionNotifierFunc(func(_ context.Context, sessionKey, text string) error {
		wakeMu.Lock()
		wakeMessages = append(wakeMessages, sessionKey+" => "+text)
		wakeMu.Unlock()
		return nil
	})

	svc, wsDir := newTestService(t, mock, notifier)
	if _, err := svc.ExchangeAuthCode(context.Background(), "good-code"); err != nil {
		t.Fatalf("ExchangeAuthCode: %v", err)
	}

	autoStop := true
	job, err := svc.CreateJob(context.Background(), CreateJobRequest{
		Title:              "MiniMax H3 测试渲染",
		Template:           "minimax_h3",
		GPUPriority:        []string{"G4", "A100"},
		Script:             "print('running minimax h3')",
		ArtifactPaths:      []string{"/content/h3_output.mp4"},
		OutputDir:          "output",
		Workspace:          wsDir,
		AgentID:            "gemini",
		SessionID:          "sess-42",
		AutoStopOnComplete: &autoStop,
	})
	if err != nil {
		t.Fatalf("CreateJob: %v", err)
	}

	deadline := time.Now().Add(5 * time.Second)
	var finalJob *ComputeJob
	for time.Now().Before(deadline) {
		j, err := svc.GetJob(job.ID)
		if err == nil && j.State.IsTerminal() {
			finalJob = j
			break
		}
		time.Sleep(25 * time.Millisecond)
	}
	if finalJob == nil {
		t.Fatalf("job did not complete in time")
	}
	if finalJob.State != JobStateCompleted {
		t.Fatalf("expected completed, got %s (err=%s)", finalJob.State, finalJob.LastError)
	}
	if finalJob.AssignedGPU != "A100" {
		t.Fatalf("expected fallback GPU A100, got %s", finalJob.AssignedGPU)
	}
	if len(finalJob.SyncedArtifacts) != 1 {
		t.Fatalf("expected 1 synced artifact, got %+v", finalJob.SyncedArtifacts)
	}

	// Verify artifact written atomically into workspace/output/h3_output.mp4.
	gotBytes, err := os.ReadFile(filepath.Join(wsDir, "output", "h3_output.mp4"))
	if err != nil {
		t.Fatalf("expected synced artifact in workspace: %v", err)
	}
	if !bytes.Equal(gotBytes, []byte("FAKE_MP4_VIDEO_BYTES_123456")) {
		t.Fatalf("synced artifact mismatch: %q", string(gotBytes))
	}

	// Verify auto-unassign was called to stop burning compute units!
	mock.mu.Lock()
	unassigned := append([]string(nil), mock.unassigned...)
	mock.mu.Unlock()
	if len(unassigned) != 1 || unassigned[0] != "m-s-a100-01" {
		t.Fatalf("expected auto-unassign of m-s-a100-01, got %+v", unassigned)
	}

	// Verify Agent session was woken up with artifact summary.
	wakeMu.Lock()
	msgs := append([]string(nil), wakeMessages...)
	wakeMu.Unlock()
	if len(msgs) == 0 || !strings.Contains(msgs[0], "gemini::sess-42") || !strings.Contains(msgs[0], "h3_output.mp4") {
		t.Fatalf("expected wakeup notification with artifact path, got %+v", msgs)
	}
}

func TestCircuitBreakerStopsImmediatelyOn400QuotaError(t *testing.T) {
	mock := newMockColabServer(t)
	var calls atomic.Int32
	mock.assignResponder = func(acc string, attempt int) (int, map[string]any) {
		calls.Add(1)
		return http.StatusBadRequest, map[string]any{"error": map[string]any{"message": "no entitlement for accelerator"}}
	}

	svc, _ := newTestService(t, mock, nil)
	if _, err := svc.ExchangeAuthCode(context.Background(), "good-code"); err != nil {
		t.Fatalf("ExchangeAuthCode: %v", err)
	}

	job, err := svc.CreateJob(context.Background(), CreateJobRequest{
		Title:       "无权限卡测试",
		Mode:        "interactive",
		GPUPriority: []string{"H100"},
	})
	if err != nil {
		t.Fatalf("CreateJob: %v", err)
	}

	deadline := time.Now().Add(3 * time.Second)
	var finalJob *ComputeJob
	for time.Now().Before(deadline) {
		j, err := svc.GetJob(job.ID)
		if err == nil && j.State.IsTerminal() {
			finalJob = j
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if finalJob == nil || finalJob.State != JobStateCircuitBroken {
		t.Fatalf("expected circuit_broken, got %+v", finalJob)
	}
	if calls.Load() != 1 {
		t.Fatalf("expected exactly 1 assign attempt before circuit breaking, got %d", calls.Load())
	}
}

func TestServeExtensionRoutesAndAgentCapabilities(t *testing.T) {
	mock := newMockColabServer(t)
	svc, _ := newTestService(t, mock, nil)

	// Test HTTP /auth/exchange
	req := httptest.NewRequest(http.MethodPost, "/api/v1/ext/colab-compute/auth/exchange", strings.NewReader(`{"code":"valid-code"}`))
	rec := httptest.NewRecorder()
	svc.ServeExtension(rec, req, "/auth/exchange")
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"ok":true`) {
		t.Fatalf("POST /auth/exchange status=%d body=%s", rec.Code, rec.Body.String())
	}

	// Test HTTP /status-pill
	pillReq := httptest.NewRequest(http.MethodGet, "/api/v1/ext/colab-compute/status-pill", nil)
	pillRec := httptest.NewRecorder()
	svc.ServeExtension(pillRec, pillReq, "/status-pill")
	if pillRec.Code != http.StatusOK || !strings.Contains(pillRec.Body.String(), `"visible":true`) {
		t.Fatalf("GET /status-pill status=%d body=%s", pillRec.Code, pillRec.Body.String())
	}

	// Test Agent capability `status`
	res, err := svc.InvokeCapability(context.Background(), "status", map[string]any{"refresh": true})
	if err != nil {
		t.Fatalf("InvokeCapability(status): %v", err)
	}
	ov, ok := res.(OverviewResponse)
	if !ok || !ov.Account.Connected || ov.Quota == nil || ov.Quota.CurrentBalance != 1842.5 {
		t.Fatalf("unexpected status capability result: %+v", res)
	}

	// Test embedded SKILL.md export
	skills := svc.Skills()
	if len(skills) != 1 || skills[0].Name != "astrorder-colab-compute" || !strings.Contains(skills[0].Content, "MiniMax H3") {
		t.Fatalf("unexpected skills export: %+v", skills)
	}
}

func TestMountDriveSilentAndFirstTimeConsentResume(t *testing.T) {
	// Case 1: Silent automatic Drive mount & persistent model cache takeover.
	t.Run("silent_auto_mount", func(t *testing.T) {
		mock := newMockColabServer(t)
		svc, _ := newTestService(t, mock, nil)
		if _, err := svc.ExchangeAuthCode(context.Background(), "good-code"); err != nil {
			t.Fatalf("ExchangeAuthCode: %v", err)
		}
		rt, err := svc.client.Assign(context.Background(), AssignRequest{Accelerator: "G4", HighMem: true})
		if err != nil {
			t.Fatalf("Assign: %v", err)
		}
		svc.registerManagedRuntime(rt, "")

		summary, err := svc.MountDriveOnRuntime(context.Background(), rt.Endpoint, "/MyDrive/astrorder-models", "")
		if err != nil {
			t.Fatalf("MountDriveOnRuntime: %v", err)
		}
		if !summary.Mounted || summary.TotalSizeGB != 51.0 || len(summary.CachedModels) != 2 {
			t.Fatalf("unexpected drive summary: %+v", summary)
		}
		mock.mu.Lock()
		dryCalls, finalCalls, replies := mock.driveDryRunCalls, mock.driveFinalCalls, mock.driveColabRepliesRecv
		mock.mu.Unlock()
		if dryCalls != 1 || finalCalls != 1 || replies != 1 {
			t.Fatalf("expected 1 dryrun, 1 finalize, 1 colab_reply; got dry=%d final=%d reply=%d", dryCalls, finalCalls, replies)
		}

		ov := svc.Overview(context.Background())
		if len(ov.Runtimes) != 1 || !ov.Runtimes[0].DriveMounted || ov.Runtimes[0].DriveCacheSizeGB != 51.0 {
			t.Fatalf("expected mounted drive state in overview, got %+v", ov.Runtimes)
		}
	})

	// Case 2: First-time browser Drive consent required -> expose drive_auth_url -> ConfirmDriveAuth unblocks mount.
	t.Run("first_time_consent_resume", func(t *testing.T) {
		mock := newMockColabServer(t)
		mock.driveRequireConsent = true

		svc, _ := newTestService(t, mock, nil)
		if _, err := svc.ExchangeAuthCode(context.Background(), "good-code"); err != nil {
			t.Fatalf("ExchangeAuthCode: %v", err)
		}
		rt, err := svc.client.Assign(context.Background(), AssignRequest{Accelerator: "G4", HighMem: true})
		if err != nil {
			t.Fatalf("Assign: %v", err)
		}
		svc.registerManagedRuntime(rt, "")

		doneCh := make(chan *DriveMountSummary, 1)
		errCh := make(chan error, 1)
		go func() {
			sum, mErr := svc.MountDriveOnRuntime(context.Background(), rt.Endpoint, "", "")
			if mErr != nil {
				errCh <- mErr
				return
			}
			doneCh <- sum
		}()

		// Wait until runtime surfaces unauthorized_redirect_uri to UI.
		var sawAuthURL string
		deadline := time.Now().Add(3 * time.Second)
		for time.Now().Before(deadline) {
			ov := svc.Overview(context.Background())
			if len(ov.Runtimes) == 1 && ov.Runtimes[0].DriveAuthURL != "" {
				sawAuthURL = ov.Runtimes[0].DriveAuthURL
				break
			}
			time.Sleep(15 * time.Millisecond)
		}
		if !strings.Contains(sawAuthURL, "drive-consent-mock") {
			t.Fatalf("expected drive_auth_url in overview, got %q", sawAuthURL)
		}

		// User approves in browser and clicks "我已点允许，继续挂载".
		if !svc.ConfirmDriveAuth(rt.Endpoint) {
			t.Fatalf("expected ConfirmDriveAuth to unblock pending waiter")
		}

		select {
		case err := <-errCh:
			t.Fatalf("MountDriveOnRuntime failed after confirm: %v", err)
		case sum := <-doneCh:
			if !sum.Mounted {
				t.Fatalf("expected mounted=true after confirm, got %+v", sum)
			}
		case <-time.After(3 * time.Second):
			t.Fatalf("timed out waiting for Drive mount to complete after confirm")
		}
	})
}

func TestLoopbackPKCEOAuthFlowEndToEnd(t *testing.T) {
	mock := newMockColabServer(t)
	svc, _ := newTestService(t, mock, nil)

	flow, err := svc.StartAuthFlow("loopback")
	if err != nil {
		t.Fatalf("StartAuthFlow: %v", err)
	}
	if flow.Mode != "loopback" || !strings.HasPrefix(flow.RedirectURI, "http://localhost:") {
		t.Fatalf("expected localhost loopback redirect, got %+v", flow)
	}
	if !strings.Contains(flow.AuthURL, "code_challenge=") || !strings.Contains(flow.AuthURL, "code_challenge_method=S256") {
		t.Fatalf("expected PKCE challenge in auth_url: %s", flow.AuthURL)
	}

	// Extract state from AuthURL and simulate browser redirect to localhost callback.
	stateIdx := strings.Index(flow.AuthURL, "state=")
	if stateIdx < 0 {
		t.Fatalf("missing state param in auth_url")
	}
	stateVal := flow.AuthURL[stateIdx+len("state="):]
	if amp := strings.IndexByte(stateVal, '&'); amp >= 0 {
		stateVal = stateVal[:amp]
	}

	cbResp, err := http.Get(flow.RedirectURI + "?code=loopback-code&state=" + stateVal)
	if err != nil {
		t.Fatalf("GET loopback callback: %v", err)
	}
	cbResp.Body.Close()
	if cbResp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 on loopback callback, got %d", cbResp.StatusCode)
	}

	sess := svc.ActiveAuthFlow()
	if sess == nil || sess.Status != "completed" || sess.Report == nil || !sess.Report.OK {
		t.Fatalf("expected completed loopback auth session, got %+v", sess)
	}
}

type fakeBotDispatcher struct {
	mu       sync.Mutex
	bots     []BotOption
	requests []BotDispatchRequest
}

func (f *fakeBotDispatcher) ListBots(ctx context.Context) ([]BotOption, error) {
	return f.bots, nil
}

func (f *fakeBotDispatcher) DispatchBot(ctx context.Context, req BotDispatchRequest) (*BotDispatchResult, error) {
	f.mu.Lock()
	f.requests = append(f.requests, req)
	f.mu.Unlock()
	botID := "bot-video-1"
	botName := "视频制作"
	ws := "/home/luwei/workspace/video"
	for _, b := range f.bots {
		if strings.EqualFold(b.ID, req.Bot) || strings.EqualFold(b.Slug, req.Bot) || strings.EqualFold(b.Name, req.Bot) {
			botID = b.ID
			botName = b.Name
			if b.Workspace != "" {
				ws = b.Workspace
			}
			break
		}
	}
	return &BotDispatchResult{
		BotID:        botID,
		BotName:      botName,
		BotJobID:     "job-video-999",
		SessionID:    "sess-bot-88",
		AgentID:      "antigravity",
		SessionKey:   "antigravity::sess-bot-88",
		Workspace:    ws,
		ConnectionID: "local",
	}, nil
}

func TestBotHandoffDispatchesWithFullPromptAndRejectsOrphanAgentJob(t *testing.T) {
	mock := newMockColabServer(t)
	svc, _ := newTestService(t, mock, nil)
	dispatcher := &fakeBotDispatcher{
		bots: []BotOption{
			{
				ID:             "bot-video-1",
				Slug:           "video",
				Name:           "视频制作",
				Workspace:      "/home/luwei/workspace/video",
				ConnectionID:   "local",
				DefaultAgentID: "antigravity",
				DefaultModel:   "gemini-pro",
			},
		},
	}
	svc.SetBotDispatcher(dispatcher)

	if _, err := svc.ExchangeAuthCode(context.Background(), "bot-handoff-code"); err != nil {
		t.Fatalf("ExchangeAuthCode: %v", err)
	}

	// 1. Orphan agent_managed job without target_bot_id or session_key must be rejected.
	if _, err := svc.CreateJob(context.Background(), CreateJobRequest{
		Title:       "无人接管测试",
		Mode:        "agent_managed",
		GPUPriority: []string{"G4"},
		Prompt:      "帮我生成宣传片",
	}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("expected ErrInvalid for orphan agent_managed job, got %v", err)
	}

	// 2. GET /bots returns configured specialist bots via extension route.
	rec := httptest.NewRecorder()
	svc.ServeExtension(rec, httptest.NewRequest(http.MethodGet, "/bots", nil), "/bots")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /bots status=%d body=%s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), "视频制作") {
		t.Fatalf("expected bot name in GET /bots response, got %s", rec.Body.String())
	}

	// 3. Create agent_managed job targeted at specialist Bot by slug; verify dispatch carries GPU endpoint + full prompt.
	mountDrive := false
	job, err := svc.CreateJob(context.Background(), CreateJobRequest{
		Title:       "MiniMax H3 宣传片渲染",
		Mode:        "agent_managed",
		Template:    "minimax_h3",
		TargetBotID: "video",
		GPUPriority: []string{"G4"},
		MountDrive:  &mountDrive,
		Prompt:      "使用 MiniMax H3 渲染 10 秒 1080p 宣传片，保存至 output/h3_promo.mp4 并释放 GPU",
	})
	if err != nil {
		t.Fatalf("CreateJob with TargetBotID: %v", err)
	}
	if job.TargetBotID != "bot-video-1" || job.TargetBotName != "视频制作" {
		t.Fatalf("expected resolved bot metadata, got id=%q name=%q", job.TargetBotID, job.TargetBotName)
	}

	deadline := time.Now().Add(4 * time.Second)
	for time.Now().Before(deadline) {
		cur, gErr := svc.GetJob(job.ID)
		if gErr == nil && cur.DispatchedSessionID == "sess-bot-88" {
			if cur.DispatchedBotJobID != "job-video-999" || cur.DispatchedAgentID != "antigravity" {
				t.Fatalf("unexpected dispatched metadata: %+v", cur)
			}
			dispatcher.mu.Lock()
			reqs := append([]BotDispatchRequest(nil), dispatcher.requests...)
			dispatcher.mu.Unlock()
			if len(reqs) != 1 {
				t.Fatalf("expected 1 DispatchBot call, got %d", len(reqs))
			}
			if !strings.Contains(reqs[0].Prompt, "output/h3_promo.mp4") {
				t.Fatalf("expected full user prompt in bot dispatch brief, got:\n%s", reqs[0].Prompt)
			}
			if !strings.Contains(reqs[0].Prompt, cur.Endpoint) || !strings.Contains(reqs[0].Prompt, "colab-compute stop") {
				t.Fatalf("expected GPU endpoint and stop instruction in bot dispatch brief, got:\n%s", reqs[0].Prompt)
			}
			ov := svc.Overview(context.Background())
			if len(ov.Runtimes) == 0 || ov.Runtimes[0].BoundBotName != "视频制作" || ov.Runtimes[0].BoundSessionID != "sess-bot-88" {
				t.Fatalf("expected runtime bound to dispatched bot session, got %+v", ov.Runtimes)
			}
			return
		}
		time.Sleep(25 * time.Millisecond)
	}
	cur, _ := svc.GetJob(job.ID)
	t.Fatalf("timed out waiting for bot dispatch; final job state=%+v", cur)
}

func TestNoFalseCircuitBreakAcrossRoundsAndShapeFallback(t *testing.T) {
	mock := newMockColabServer(t)

	// Record raw shape query param per accelerator call via a custom wrapper on top of mockColabServer.
	var mu sync.Mutex
	var seenShapes []string
	var a100Attempts int
	shapeCheckedServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/tun/m/assign" {
			acc := r.URL.Query().Get("accelerator")
			shape := r.URL.Query().Get("shape")
			mu.Lock()
			seenShapes = append(seenShapes, acc+":"+shape)
			mu.Unlock()
			// G4 and H100 must NEVER receive shape=hm because they are single-shape GPUs.
			if (acc == "G4" || acc == "H100") && shape == "hm" {
				w.WriteHeader(http.StatusBadRequest)
				_, _ = w.Write([]byte(`{"error":{"message":"shape=hm not supported for ` + acc + `"}}`))
				return
			}
			// Simulate the exact user scenario: G4 and H100 return 400; A100 rejects shape=hm with 400,
			// then with default shape returns 503 on round 1 and succeeds on round 2!
			if acc == "G4" || acc == "H100" {
				w.WriteHeader(http.StatusBadRequest)
				_, _ = w.Write([]byte(`{"error":{"message":"` + acc + ` temporarily rejected"}}`))
				return
			}
			if acc == "A100" {
				if shape == "hm" {
					w.WriteHeader(http.StatusBadRequest)
					_, _ = w.Write([]byte(`{"error":{"message":"invalid shape hm"}}`))
					return
				}
				mu.Lock()
				a100Attempts++
				cur := a100Attempts
				mu.Unlock()
				if cur == 1 {
					w.WriteHeader(http.StatusServiceUnavailable)
					_, _ = w.Write([]byte("pool full try later"))
					return
				}
			}
		}
		mock.server.Config.Handler.ServeHTTP(w, r)
	}))
	t.Cleanup(shapeCheckedServer.Close)

	svc, _ := newTestService(t, mock, nil)
	svc.client.domain = shapeCheckedServer.URL

	if _, err := svc.ExchangeAuthCode(context.Background(), "shape-fallback-code"); err != nil {
		t.Fatalf("ExchangeAuthCode: %v", err)
	}

	unlimited := 0
	mountDrive := false
	highMem := true
	job, err := svc.CreateJob(context.Background(), CreateJobRequest{
		Title:          "跨轮不误熔断测试",
		Mode:           "interactive",
		GPUPriority:    []string{"G4", "A100", "H100"},
		HighMem:        &highMem,
		MountDrive:     &mountDrive,
		MaxWaitMinutes: &unlimited,
	})
	if err != nil {
		t.Fatalf("CreateJob: %v", err)
	}
	if job.MaxWaitMinutes != 0 {
		t.Fatalf("expected MaxWaitMinutes=0 (unlimited), got %d", job.MaxWaitMinutes)
	}

	deadline := time.Now().Add(4 * time.Second)
	for time.Now().Before(deadline) {
		cur, gErr := svc.GetJob(job.ID)
		if gErr == nil && cur.AssignedGPU == "A100" && cur.State == JobStateRunning {
			mu.Lock()
			shapesCopy := append([]string(nil), seenShapes...)
			mu.Unlock()
			for _, entry := range shapesCopy {
				if entry == "G4:hm" || entry == "H100:hm" {
					t.Fatalf("unexpected shape=hm sent for single-shape GPU: %v", shapesCopy)
				}
			}
			return
		}
		if gErr == nil && cur.State.IsTerminal() {
			t.Fatalf("job should NOT have falsely circuit-broken/terminated while A100 was retryable: %+v", cur)
		}
		time.Sleep(25 * time.Millisecond)
	}
	cur, _ := svc.GetJob(job.ID)
	t.Fatalf("timed out waiting for round-2 A100 allocation; final job=%+v", cur)
}

func TestQueuedJobAutoResumesAcrossServiceRestartAndCleansHTMLErrors(t *testing.T) {
	// 1. Verify Google HTML 503 error page is cleaned to just its <title>.
	html503 := `<!DOCTYPE html><html lang=en><meta name=viewport content="initial-scale=1"><title>Error 503 (Service Unavailable)!!1</title><body>big page</body></html>`
	cleaned := extractColabErrorMessage(http.StatusServiceUnavailable, html503, ErrCategoryCapacity)
	if strings.Contains(cleaned, "<!DOCTYPE") || strings.Contains(cleaned, "<meta") || !strings.Contains(cleaned, "Error 503 (Service Unavailable)") {
		t.Fatalf("expected clean HTML title summary, got %q", cleaned)
	}

	// 2. Persist an in-progress queued job on a shared store, shut down svc1, and verify svc2 auto-resumes it.
	mock := newMockColabServer(t)
	dbPath := filepath.Join(t.TempDir(), "colab_resume.db")
	st, err := store.Open(dbPath)
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	// Service 1: always 503 so job stays queued across shutdown.
	mock.assignResponder = func(acc string, attempt int) (int, map[string]any) {
		return http.StatusServiceUnavailable, map[string]any{}
	}
	svc1 := NewService(Options{
		Store:             st,
		ColabDomain:       mock.server.URL,
		ColabPAAPI:        mock.server.URL,
		ColabPublicAPI:    mock.server.URL,
		OAuthTokenURI:     mock.server.URL + "/oauth/token",
		UserInfoURI:       mock.server.URL + "/oauth/userinfo",
		HTTPClient:        mock.server.Client(),
		KeepAliveInterval: 50 * time.Millisecond,
		MinBackoff:        30 * time.Millisecond,
	})
	if _, err := svc1.ExchangeAuthCode(context.Background(), "resume-code"); err != nil {
		t.Fatalf("ExchangeAuthCode: %v", err)
	}
	unlimited := 0
	mountDrive := false
	job, err := svc1.CreateJob(context.Background(), CreateJobRequest{
		Title:          "跨重启自动续排测试",
		Mode:           "interactive",
		GPUPriority:    []string{"G4", "A100"},
		MountDrive:     &mountDrive,
		MaxWaitMinutes: &unlimited,
	})
	if err != nil {
		t.Fatalf("CreateJob: %v", err)
	}
	time.Sleep(120 * time.Millisecond)
	closeCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	_ = svc1.Close(closeCtx)
	cancel()

	// Service 2: GPU becomes available now; svc2 must auto-resume the persisted queued job!
	mock.assignResponder = nil
	svc2 := NewService(Options{
		Store:             st,
		ColabDomain:       mock.server.URL,
		ColabPAAPI:        mock.server.URL,
		ColabPublicAPI:    mock.server.URL,
		OAuthTokenURI:     mock.server.URL + "/oauth/token",
		UserInfoURI:       mock.server.URL + "/oauth/userinfo",
		HTTPClient:        mock.server.Client(),
		KeepAliveInterval: 50 * time.Millisecond,
		MinBackoff:        25 * time.Millisecond,
	})
	t.Cleanup(func() {
		cctx, cc := context.WithTimeout(context.Background(), 2*time.Second)
		defer cc()
		_ = svc2.Close(cctx)
	})

	deadline := time.Now().Add(4 * time.Second)
	for time.Now().Before(deadline) {
		cur, gErr := svc2.GetJob(job.ID)
		if gErr == nil && cur.State == JobStateRunning && cur.AssignedGPU == "G4" {
			return
		}
		time.Sleep(25 * time.Millisecond)
	}
	cur, _ := svc2.GetJob(job.ID)
	t.Fatalf("expected persisted queued job to auto-resume and acquire G4 after restart; final=%+v", cur)
}

func TestIdleAutoReleaseDisabledByDefaultAndSurvivesRestart(t *testing.T) {
	if def := DefaultSettings(); def.IdleReleaseMinutes != 0 {
		t.Fatalf("expected DefaultSettings().IdleReleaseMinutes == 0, got %d", def.IdleReleaseMinutes)
	}

	mock := newMockColabServer(t)
	dbPath := filepath.Join(t.TempDir(), "colab_live_guard.db")
	st, err := store.Open(dbPath)
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	// Seed auth credentials via svc0, then write a legacy v1 persisted state with a live Bot-managed A100 job.
	svc0 := NewService(Options{
		Store:             st,
		ColabDomain:       mock.server.URL,
		ColabPAAPI:        mock.server.URL,
		ColabPublicAPI:    mock.server.URL,
		OAuthTokenURI:     mock.server.URL + "/oauth/token",
		UserInfoURI:       mock.server.URL + "/oauth/userinfo",
		HTTPClient:        mock.server.Client(),
		KeepAliveInterval: 50 * time.Millisecond,
		MinBackoff:        20 * time.Millisecond,
	})
	if _, err := svc0.ExchangeAuthCode(context.Background(), "guard-live-code"); err != nil {
		t.Fatalf("ExchangeAuthCode: %v", err)
	}
	closeCtx, cancel0 := context.WithTimeout(context.Background(), 2*time.Second)
	_ = svc0.Close(closeCtx)
	cancel0()

	legacyEndpoint := "gpu-a100-hm-live-test"
	mock.mu.Lock()
	mock.assignments = []map[string]any{
		{
			"endpoint":    legacyEndpoint,
			"accelerator": "A100",
			"variant":     1,
			"shape":       "hm",
			"runtimeProxyInfo": map[string]any{
				"url":                   mock.server.URL,
				"token":                 "proxy-token-live",
				"tokenExpiresInSeconds": 3600,
			},
		},
	}
	mock.mu.Unlock()

	legacySettings := DefaultSettings()
	legacySettings.IdleReleaseMinutes = 15
	legacyState := map[string]any{
		"version":  1,
		"settings": legacySettings,
		"jobs": []ComputeJob{
			{
				ID:                  "colab-live-bot-1",
				Title:               "MiniMax H3 视频生成任务",
				Mode:                "agent_managed",
				State:               JobStateRunning,
				Endpoint:            legacyEndpoint,
				AssignedGPU:         "A100",
				TargetBotID:         "bot-video-1",
				TargetBotName:       "视频制作",
				DispatchedSessionID: "sess-video-1",
				DispatchedAgentID:   "antigravity",
				IdleReleaseMinutes:  15,
				CreatedAt:           time.Now().UTC().Add(-5 * time.Minute).Format(time.RFC3339),
				UpdatedAt:           time.Now().UTC().Format(time.RFC3339),
			},
		},
	}
	if err := st.SetPreference(context.Background(), prefColabStateKey, legacyState, true); err != nil {
		t.Fatalf("SetPreference legacy v1: %v", err)
	}

	svc := NewService(Options{
		Store:             st,
		ColabDomain:       mock.server.URL,
		ColabPAAPI:        mock.server.URL,
		ColabPublicAPI:    mock.server.URL,
		OAuthTokenURI:     mock.server.URL + "/oauth/token",
		UserInfoURI:       mock.server.URL + "/oauth/userinfo",
		HTTPClient:        mock.server.Client(),
		KeepAliveInterval: 50 * time.Millisecond,
		MinBackoff:        20 * time.Millisecond,
	})
	t.Cleanup(func() {
		cctx, cc := context.WithTimeout(context.Background(), 2*time.Second)
		defer cc()
		_ = svc.Close(cctx)
	})

	if got := svc.Settings().IdleReleaseMinutes; got != 0 {
		t.Fatalf("expected v1 default 15m migrated to 0, got %d", got)
	}
	liveJob, err := svc.GetJob("colab-live-bot-1")
	if err != nil {
		t.Fatalf("GetJob: %v", err)
	}
	if liveJob.State != JobStateRunning {
		t.Fatalf("expected live Bot-managed job to survive restart in running state, got %s", liveJob.State)
	}
	if liveJob.IdleReleaseMinutes != 0 {
		t.Fatalf("expected live Bot-managed job idle_release_minutes migrated to 0, got %d", liveJob.IdleReleaseMinutes)
	}

	// Wait for background re-attach to pull server runtime & re-link Bot metadata with auto-guard OFF.
	deadline := time.Now().Add(4 * time.Second)
	var attached *RuntimeInstance
	for time.Now().Before(deadline) {
		ov := svc.Overview(context.Background())
		for i := range ov.Runtimes {
			if ov.Runtimes[i].Endpoint == legacyEndpoint {
				rtCopy := ov.Runtimes[i]
				attached = &rtCopy
				break
			}
		}
		if attached != nil {
			break
		}
		time.Sleep(25 * time.Millisecond)
	}
	if attached == nil {
		t.Fatalf("expected %s to auto-reattach on startup", legacyEndpoint)
	}
	if attached.AutoGuardEnabled || attached.IdleReleaseMinutes != 0 {
		t.Fatalf("expected auto_guard_enabled=false & idle_release_minutes=0, got %+v", attached)
	}
	if attached.BoundBotName != "视频制作" || attached.BoundSessionID != "sess-video-1" {
		t.Fatalf("expected bound Bot metadata restored after restart, got %+v", attached)
	}

	// Verify HTTP route POST /runtimes/{endpoint}/guard toggles auto-release on and off live.
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/runtimes/"+legacyEndpoint+"/guard", strings.NewReader(`{"idle_release_minutes":60}`))
	svc.ServeExtension(rec, req, "/runtimes/"+legacyEndpoint+"/guard")
	if rec.Code != http.StatusOK {
		t.Fatalf("POST /guard enable status=%d body=%s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), `"auto_guard_enabled":true`) || !strings.Contains(rec.Body.String(), `"idle_release_minutes":60`) {
		t.Fatalf("unexpected guard enable body: %s", rec.Body.String())
	}

	rec2 := httptest.NewRecorder()
	req2 := httptest.NewRequest(http.MethodPost, "/runtimes/"+legacyEndpoint+"/guard", strings.NewReader(`{"idle_release_minutes":0}`))
	svc.ServeExtension(rec2, req2, "/runtimes/"+legacyEndpoint+"/guard")
	if rec2.Code != http.StatusOK {
		t.Fatalf("POST /guard disable status=%d body=%s", rec2.Code, rec2.Body.String())
	}
	if !strings.Contains(rec2.Body.String(), `"auto_guard_enabled":false`) {
		t.Fatalf("unexpected guard disable body: %s", rec2.Body.String())
	}

	// Verify UpdateSettings propagates idle_release_minutes immediately to live runtimes.
	nextCfg := svc.Settings()
	nextCfg.IdleReleaseMinutes = 45
	svc.UpdateSettings(nextCfg)
	if ov := svc.Overview(context.Background()); len(ov.Runtimes) == 0 || ov.Runtimes[0].IdleReleaseMinutes != 45 || !ov.Runtimes[0].AutoGuardEnabled {
		t.Fatalf("expected UpdateSettings(45) to propagate to live runtime, got %+v", ov.Runtimes)
	}
	nextCfg.IdleReleaseMinutes = 0
	svc.UpdateSettings(nextCfg)
	if ov := svc.Overview(context.Background()); len(ov.Runtimes) == 0 || ov.Runtimes[0].IdleReleaseMinutes != 0 || ov.Runtimes[0].AutoGuardEnabled {
		t.Fatalf("expected UpdateSettings(0) to disable auto-guard on live runtime, got %+v", ov.Runtimes)
	}
}

func TestJupyterWebSocketSessionIDBusyKernelBypassAndPosixPaths(t *testing.T) {
	// 1. Verify wsHTTPClient always enforces Timeout == 0 (never inherits 90s REST timeout).
	svc, _ := newTestService(t, newMockColabServer(t), nil)
	svc.options.HTTPClient = nil
	if wsCli := svc.wsHTTPClient(); wsCli.Timeout != 0 {
		t.Fatalf("expected wsHTTPClient Timeout=0, got %s", wsCli.Timeout)
	}
	if restCli := svc.httpClient(); restCli.Timeout != 90*time.Second {
		t.Fatalf("expected REST httpClient Timeout=90s, got %s", restCli.Timeout)
	}

	// 2. Verify EnsureKernel skips a wedged/busy kernel and starts a fresh kernel, and numeric colab_msg_id is preserved.
	var (
		mu             sync.Mutex
		deletedKernels []string
		startedCount   int
		gotWSQuerySess string
		gotReplyMsgID  any
	)
	strictSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/api/kernels/kern-busy" && r.Method == http.MethodGet:
			writeJSON(w, http.StatusOK, map[string]any{"id": "kern-busy", "execution_state": "busy"})
		case r.URL.Path == "/api/kernels" && r.Method == http.MethodGet:
			writeJSON(w, http.StatusOK, []map[string]any{{"id": "kern-busy", "execution_state": "busy"}})
		case r.URL.Path == "/api/kernels" && r.Method == http.MethodPost:
			mu.Lock()
			startedCount++
			kid := "kern-fresh"
			mu.Unlock()
			writeJSON(w, http.StatusCreated, map[string]any{"id": kid, "execution_state": "idle"})
		case strings.HasPrefix(r.URL.Path, "/api/kernels/") && r.Method == http.MethodDelete:
			mu.Lock()
			deletedKernels = append(deletedKernels, strings.TrimPrefix(r.URL.Path, "/api/kernels/"))
			mu.Unlock()
			w.WriteHeader(http.StatusNoContent)
		case r.URL.Path == "/api/kernels/kern-fresh/channels":
			conn, err := websocket.Accept(w, r, nil)
			if err != nil {
				return
			}
			defer conn.Close(websocket.StatusNormalClosure, "done")
			_, raw, err := conn.Read(r.Context())
			if err != nil {
				return
			}
			var req jupyterWireMsg
			_ = json.Unmarshal(raw, &req)
			qsSess := r.URL.Query().Get("session_id")
			mu.Lock()
			gotWSQuerySess = qsSess
			mu.Unlock()
			if qsSess == "" || qsSess != req.Header["session"] {
				return
			}
			// Emit a numeric colab_msg_id=7 colab_request to verify type preservation.
			cReq := jupyterWireMsg{
				Header:       map[string]any{"msg_type": "colab_request"},
				ParentHeader: req.Header,
				Metadata:     map[string]any{"colab_msg_id": 7},
				Content:      map[string]any{"request": map[string]any{"authType": "dfs_ephemeral"}},
				Channel:      "iopub",
			}
			b, _ := json.Marshal(cReq)
			_ = conn.Write(r.Context(), websocket.MessageText, b)

			_, replyRaw, err := conn.Read(r.Context())
			if err == nil {
				var rep jupyterWireMsg
				_ = json.Unmarshal(replyRaw, &rep)
				if val, ok := rep.Content["value"].(map[string]any); ok {
					mu.Lock()
					gotReplyMsgID = val["colab_msg_id"]
					mu.Unlock()
				}
			}

			for _, frame := range []jupyterWireMsg{
				{Header: map[string]any{"msg_type": "stream"}, ParentHeader: req.Header, Content: map[string]any{"name": "stdout", "text": "ALIVE\n"}},
				{Header: map[string]any{"msg_type": "execute_reply"}, ParentHeader: req.Header, Content: map[string]any{"status": "ok"}},
				{Header: map[string]any{"msg_type": "status"}, ParentHeader: req.Header, Content: map[string]any{"execution_state": "idle"}},
			} {
				fb, _ := json.Marshal(frame)
				_ = conn.Write(r.Context(), websocket.MessageText, fb)
			}
		default:
			http.NotFound(w, r)
		}
	}))
	defer strictSrv.Close()

	jc := NewJupyterClient(strictSrv.Client)
	res, err := jc.ExecuteCodeWithOptions(context.Background(), strictSrv.URL, "tok", "kern-busy", "print('ALIVE')", ExecuteOptions{
		AllowStdin: true,
		OnColabRequest: func(_ context.Context, authType, colabMsgID string, _ jupyterWireMsg) error {
			if authType != "dfs_ephemeral" || colabMsgID != "7" {
				t.Errorf("unexpected colab_request authType=%q msgID=%q", authType, colabMsgID)
			}
			return nil
		},
	})
	if err != nil {
		t.Fatalf("ExecuteCodeWithOptions failed: %v", err)
	}
	if res.KernelID != "kern-fresh" || !strings.Contains(res.Stdout, "ALIVE") {
		t.Fatalf("expected busy kernel bypassed to kern-fresh with ALIVE output, got %+v", res)
	}
	mu.Lock()
	if gotWSQuerySess == "" || startedCount != 1 {
		t.Fatalf("expected session_id query and 1 fresh kernel start, got sess=%q starts=%d", gotWSQuerySess, startedCount)
	}
	if numID, ok := gotReplyMsgID.(float64); !ok || numID != 7 {
		t.Fatalf("expected numeric colab_msg_id=7 preserved in colab_reply, got %#v (%T)", gotReplyMsgID, gotReplyMsgID)
	}
	mu.Unlock()

	// 3. Verify POSIX remote path confinement never injects Windows backslashes.
	got, err := confineTargetPath("/home/luwei/workspace/video", "output/h3_demo.mp4", true)
	if err != nil {
		t.Fatalf("confineTargetPath posix relative: %v", err)
	}
	if got != "/home/luwei/workspace/video/output/h3_demo.mp4" || strings.Contains(got, "\\") {
		t.Fatalf("expected clean POSIX path, got %q", got)
	}
	gotAbs, err := confineTargetPath("/home/luwei/workspace/video", "/home/luwei/workspace/video/scripts/run.py", true)
	if err != nil || gotAbs != "/home/luwei/workspace/video/scripts/run.py" {
		t.Fatalf("confineTargetPath posix abs = %q, err = %v", gotAbs, err)
	}
	if _, err := confineTargetPath("/home/luwei/workspace/video", "../secret.txt", true); !errors.Is(err, ErrInvalid) {
		t.Fatalf("expected ErrInvalid for posix path escape, got %v", err)
	}
	if !isPosixTarget("ssh", "/home/luwei/workspace/video") || !isPosixTarget("wsl", "/home/luwei/workspace/video") {
		t.Fatalf("expected ssh/wsl targets to be classified as POSIX")
	}
	if isPosixTarget("local", `C:\Users\luwei\repo`) {
		t.Fatalf("expected Windows drive path not to be classified as POSIX")
	}
}

type fakeEventPublisher struct {
	mu     sync.Mutex
	events []map[string]any
}

func (f *fakeEventPublisher) Publish(_ context.Context, eventType string, data map[string]any) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	cp := map[string]any{"_type": eventType}
	for k, v := range data {
		cp[k] = v
	}
	f.events = append(f.events, cp)
	return nil
}

func TestDriveAuthPublishesSystemNoticeAndAutoContinuesOnApproval(t *testing.T) {
	mock := newMockColabServer(t)
	mock.driveRequireConsent = true
	pub := &fakeEventPublisher{}

	svc, _ := newTestService(t, mock, nil)
	svc.SetEventPublisher(pub)
	svc.options.DriveAuthPollInterval = 40 * time.Millisecond

	if _, err := svc.ExchangeAuthCode(context.Background(), "drive-auto-poll-code"); err != nil {
		t.Fatalf("ExchangeAuthCode: %v", err)
	}
	rt, err := svc.client.Assign(context.Background(), AssignRequest{Accelerator: "G4", HighMem: true})
	if err != nil {
		t.Fatalf("Assign: %v", err)
	}
	svc.registerManagedRuntime(rt, "")

	// Simulate user clicking "Allow" in browser 120ms after consent URL appears (NO manual ConfirmDriveAuth click!).
	go func() {
		time.Sleep(120 * time.Millisecond)
		mock.mu.Lock()
		mock.driveRequireConsent = false
		mock.mu.Unlock()
	}()

	summary, err := svc.MountDriveOnRuntime(context.Background(), rt.Endpoint, "/MyDrive/astrorder-models", "")
	if err != nil {
		t.Fatalf("MountDriveOnRuntime auto-poll failed: %v", err)
	}
	if summary == nil || !summary.Mounted {
		t.Fatalf("expected Drive mounted via auto-poll, got %+v", summary)
	}

	pub.mu.Lock()
	defer pub.mu.Unlock()
	sawApprovalNotice := false
	sawReadyNotice := false
	for _, ev := range pub.events {
		if ev["_type"] != "notification.created" {
			continue
		}
		if ev["kind"] == "approval_pending" && ev["target_path"] == PagePath {
			sawApprovalNotice = true
		}
		if ev["kind"] == "task_completed" && ev["target_path"] == PagePath {
			sawReadyNotice = true
		}
	}
	if !sawApprovalNotice || !sawReadyNotice {
		t.Fatalf("expected both approval_pending and task_completed system notifications, got %+v", pub.events)
	}
}

func TestHandoffRuntimeToBotCompletesOldJobPreservesGPUAndBlocksAgentStop(t *testing.T) {
	mock := newMockColabServer(t)
	pub := &fakeEventPublisher{}
	dispatcher := &fakeBotDispatcher{
		bots: []BotOption{
			{ID: "bot-video-1", Slug: "video", Name: "视频制作", Workspace: "/workspace/video", DefaultAgentID: "antigravity"},
			{ID: "bot-poster-2", Slug: "poster", Name: "海报设计", Workspace: "/workspace/poster", DefaultAgentID: "antigravity"},
		},
	}

	svc, _ := newTestService(t, mock, nil)
	svc.SetEventPublisher(pub)
	svc.SetBotDispatcher(dispatcher)
	if _, err := svc.ExchangeAuthCode(context.Background(), "relay-handoff-code"); err != nil {
		t.Fatalf("ExchangeAuthCode: %v", err)
	}

	// 1. Acquire a G4 runtime for Bot A ("视频制作").
	mountDrive := false
	jobA, err := svc.CreateJob(context.Background(), CreateJobRequest{
		Title:       "第一棒：视频生成",
		Mode:        "agent_managed",
		Template:    "minimax_h3",
		TargetBotID: "video",
		GPUPriority: []string{"G4"},
		MountDrive:  &mountDrive,
		Prompt:      "生成宣传片片段",
	})
	if err != nil {
		t.Fatalf("CreateJob: %v", err)
	}

	var endpoint string
	deadline := time.Now().Add(4 * time.Second)
	for time.Now().Before(deadline) {
		cur, gErr := svc.GetJob(jobA.ID)
		if gErr == nil && cur.DispatchedSessionID != "" && cur.Endpoint != "" {
			endpoint = cur.Endpoint
			break
		}
		time.Sleep(25 * time.Millisecond)
	}
	if endpoint == "" {
		t.Fatalf("timed out waiting for Job A dispatch")
	}
	mock.mu.Lock()
	mock.assignments = []map[string]any{
		{
			"endpoint":    endpoint,
			"accelerator": "G4",
			"variant":     1,
			"runtimeProxyInfo": map[string]any{
				"token":                 "proxy-tok-123",
				"tokenExpiresInSeconds": 3600,
				"url":                   mock.server.URL,
			},
		},
	}
	mock.mu.Unlock()

	// 2. Hand off the SAME live G4 runtime to Bot B ("海报设计") without releasing the GPU.
	res, err := svc.HandoffRuntime(context.Background(), endpoint, HandoffRuntimeRequest{
		TargetBotID: "poster",
		Title:       "第二棒：海报生图",
		Prompt:      "复用 G4 与 Z-Image-Turbo 生成 4 张宣传海报",
		OutputDir:   "posters",
	})
	if err != nil {
		t.Fatalf("HandoffRuntime: %v", err)
	}
	if !res.OK || res.PreviousJobID != jobA.ID {
		t.Fatalf("unexpected handoff result: %+v", res)
	}
	if res.Runtime.Endpoint != endpoint || res.Runtime.BoundBotName != "海报设计" || !res.Runtime.RelayProtected || res.Runtime.RelayCount != 2 {
		t.Fatalf("unexpected handed-off runtime state: %+v", res.Runtime)
	}
	if res.Job.ReusedEndpoint != endpoint || res.Job.AutoStopOnComplete || !res.Job.RelayProtected {
		t.Fatalf("unexpected handed-off job state: %+v", res.Job)
	}

	isUnassigned := func(ep string) bool {
		mock.mu.Lock()
		defer mock.mu.Unlock()
		for _, u := range mock.unassigned {
			if u == ep {
				return true
			}
		}
		return false
	}

	// Verify Job A was cleanly completed without terminating the GPU.
	updatedA, err := svc.GetJob(jobA.ID)
	if err != nil {
		t.Fatalf("GetJob A: %v", err)
	}
	if updatedA.State != JobStateCompleted {
		t.Fatalf("expected Job A completed after handoff, got %s", updatedA.State)
	}
	if isUnassigned(endpoint) {
		t.Fatalf("GPU %s must NOT be unassigned during handoff", endpoint)
	}

	// Verify Bot B received the relay brief explicitly prohibiting auto-stop.
	dispatcher.mu.Lock()
	reqs := append([]BotDispatchRequest(nil), dispatcher.requests...)
	dispatcher.mu.Unlock()
	if len(reqs) != 2 {
		t.Fatalf("expected 2 total bot dispatches, got %d", len(reqs))
	}
	if !strings.Contains(reqs[1].Prompt, "请勿释放 GPU") || !strings.Contains(reqs[1].Prompt, "第 2 棒") {
		t.Fatalf("expected relay protection instructions in Bot B brief, got:\n%s", reqs[1].Prompt)
	}

	// 3. Verify Agent/Bot `stop` capability is safely blocked while RelayProtected is true!
	stopResAny, err := svc.InvokeCapability(context.Background(), "stop", map[string]any{
		"endpoint": endpoint,
	})
	if err != nil {
		t.Fatalf("InvokeCapability(stop) should gracefully preserve protected GPU, got err: %v", err)
	}
	stopRes, _ := stopResAny.(map[string]any)
	if stopRes["released"] != false || stopRes["kept_alive"] != true || stopRes["relay_protected"] != true {
		t.Fatalf("expected protected stop response, got %+v", stopRes)
	}
	if isUnassigned(endpoint) {
		t.Fatalf("Agent stop should NOT have released relay-protected GPU %s", endpoint)
	}

	// Also verify `stop all=true` skips protected GPU.
	stopAllAny, err := svc.InvokeCapability(context.Background(), "stop", map[string]any{"all": true})
	if err != nil {
		t.Fatalf("InvokeCapability(stop all): %v", err)
	}
	stopAll, _ := stopAllAny.(map[string]any)
	if stopAll["released"] != 0 || stopAll["kept_alive"] != true {
		t.Fatalf("expected stop all to skip protected GPU, got %+v", stopAll)
	}
	if isUnassigned(endpoint) {
		t.Fatalf("Agent stop all should NOT have released relay-protected GPU %s", endpoint)
	}

	// 4. Verify human UI UnassignRuntime STILL releases the GPU cleanly!
	if err := svc.UnassignRuntime(context.Background(), endpoint); err != nil {
		t.Fatalf("UnassignRuntime (human UI stop): %v", err)
	}
	if !isUnassigned(endpoint) {
		t.Fatalf("expected UnassignRuntime to release GPU %s", endpoint)
	}
}

func TestRelayProtectionPersistsAcrossServiceRestart(t *testing.T) {
	mock := newMockColabServer(t)
	dir := t.TempDir()
	st, err := store.Open(filepath.Join(dir, "app.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	svc1 := NewService(Options{
		Store:             st,
		HTTPClient:        mock.server.Client(),
		OAuthTokenURI:     mock.server.URL + "/oauth/token",
		UserInfoURI:       mock.server.URL + "/oauth/userinfo",
		ColabDomain:       mock.server.URL,
		ColabPAAPI:        mock.server.URL,
		ColabPublicAPI:    mock.server.URL,
		MinBackoff:        5 * time.Millisecond,
		KeepAliveInterval: 50 * time.Millisecond,
	})
	defer svc1.Close(context.Background())

	if _, err := svc1.ExchangeAuthCode(context.Background(), "relay-persist-code"); err != nil {
		t.Fatalf("ExchangeAuthCode: %v", err)
	}
	rt, err := svc1.client.Assign(context.Background(), AssignRequest{Accelerator: "G4", HighMem: true})
	if err != nil {
		t.Fatalf("Assign: %v", err)
	}
	mock.mu.Lock()
	mock.assignments = []map[string]any{
		{
			"endpoint":    rt.Endpoint,
			"accelerator": "G4",
			"variant":     1,
			"runtimeProxyInfo": map[string]any{
				"token":                 "proxy-tok-123",
				"tokenExpiresInSeconds": 3600,
				"url":                   mock.server.URL,
			},
		},
	}
	mock.mu.Unlock()
	svc1.registerManagedRuntime(rt, "")
	if _, err := svc1.SetRuntimeRelayProtected(rt.Endpoint, true); err != nil {
		t.Fatalf("SetRuntimeRelayProtected: %v", err)
	}
	if err := svc1.Close(context.Background()); err != nil {
		t.Fatalf("svc1.Close: %v", err)
	}

	// Restart a fresh Service against the same Store and refresh from Colab server.
	svc2 := NewService(Options{
		Store:             st,
		HTTPClient:        mock.server.Client(),
		OAuthTokenURI:     mock.server.URL + "/oauth/token",
		UserInfoURI:       mock.server.URL + "/oauth/userinfo",
		ColabDomain:       mock.server.URL,
		ColabPAAPI:        mock.server.URL,
		ColabPublicAPI:    mock.server.URL,
		MinBackoff:        5 * time.Millisecond,
		KeepAliveInterval: 50 * time.Millisecond,
	})
	defer svc2.Close(context.Background())

	ov := svc2.Refresh(context.Background())
	if len(ov.Runtimes) != 1 {
		t.Fatalf("expected 1 live runtime after restart, got %+v", ov.Runtimes)
	}
	if !ov.Runtimes[0].RelayProtected {
		t.Fatalf("expected RelayProtected=true to survive service restart, got %+v", ov.Runtimes[0])
	}
	if ov.Runtimes[0].CreatedAt == "" {
		t.Fatalf("expected CreatedAt to survive service restart, got %+v", ov.Runtimes[0])
	}
}

func TestObservedBurnRateAutoCalibratesCatalogAndRuntime(t *testing.T) {
	mock := newMockColabServer(t)
	dir := t.TempDir()
	st, err := store.Open(filepath.Join(dir, "app.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	// Mock server /tun/m/ccu-info returns consumptionRateHourly=9.6 with 1 active G4; verify
	// live single-runtime calibration overrides baseline 11.20 with exact observed 9.60 and persists.
	svc1 := NewService(Options{
		Store:             st,
		HTTPClient:        mock.server.Client(),
		OAuthTokenURI:     mock.server.URL + "/oauth/token",
		UserInfoURI:       mock.server.URL + "/oauth/userinfo",
		ColabDomain:       mock.server.URL,
		ColabPAAPI:        mock.server.URL,
		ColabPublicAPI:    mock.server.URL,
		MinBackoff:        5 * time.Millisecond,
		KeepAliveInterval: 50 * time.Millisecond,
	})
	defer svc1.Close(context.Background())

	if _, err := svc1.ExchangeAuthCode(context.Background(), "rate-cal-code"); err != nil {
		t.Fatalf("ExchangeAuthCode: %v", err)
	}
	mock.mu.Lock()
	mock.assignments = []map[string]any{
		{
			"endpoint":    "gpu-g4-cal-1",
			"accelerator": "G4",
			"variant":     1,
			"runtimeProxyInfo": map[string]any{
				"token":                 "proxy-tok-cal",
				"tokenExpiresInSeconds": 3600,
				"url":                   mock.server.URL,
			},
		},
	}
	mock.mu.Unlock()

	ov1 := svc1.Refresh(context.Background())
	if len(ov1.Runtimes) != 1 || ov1.Runtimes[0].ApproxCUPerHour != 9.6 || !ov1.Runtimes[0].RateMeasured {
		t.Fatalf("expected live runtime rate calibrated to 9.60 (measured=true), got %+v", ov1.Runtimes)
	}
	var g4Spec *AcceleratorSpec
	for i := range ov1.Catalog {
		if ov1.Catalog[i].ID == "G4" {
			g4Spec = &ov1.Catalog[i]
			break
		}
	}
	if g4Spec == nil || g4Spec.ApproxCUPerHour != 9.6 || !g4Spec.RateMeasured {
		t.Fatalf("expected G4 catalog rate calibrated to 9.60 (measured=true), got %+v", g4Spec)
	}
	if err := svc1.Close(context.Background()); err != nil {
		t.Fatalf("svc1.Close: %v", err)
	}

	// Verify observed rate persists across restart even when 0 runtimes are currently active.
	mock.mu.Lock()
	mock.assignments = nil
	mock.mu.Unlock()
	svc2 := NewService(Options{
		Store:             st,
		HTTPClient:        mock.server.Client(),
		OAuthTokenURI:     mock.server.URL + "/oauth/token",
		UserInfoURI:       mock.server.URL + "/oauth/userinfo",
		ColabDomain:       mock.server.URL,
		ColabPAAPI:        mock.server.URL,
		ColabPublicAPI:    mock.server.URL,
		MinBackoff:        5 * time.Millisecond,
		KeepAliveInterval: 50 * time.Millisecond,
	})
	defer svc2.Close(context.Background())

	ov2 := svc2.Overview(context.Background())
	g4Spec = nil
	for i := range ov2.Catalog {
		if ov2.Catalog[i].ID == "G4" {
			g4Spec = &ov2.Catalog[i]
			break
		}
	}
	if g4Spec == nil || g4Spec.ApproxCUPerHour != 9.6 || !g4Spec.RateMeasured {
		t.Fatalf("expected persisted G4 calibrated rate 9.60 after restart, got %+v", g4Spec)
	}
}

func TestThreeLayerKeepAliveRunsTunnelAndIdleKernelHeartbeatWithoutResettingLastActiveAt(t *testing.T) {
	mock := newMockColabServer(t)
	dir := t.TempDir()
	st, err := store.Open(filepath.Join(dir, "app.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	svc := NewService(Options{
		Store:                   st,
		HTTPClient:              mock.server.Client(),
		OAuthTokenURI:           mock.server.URL + "/oauth/token",
		UserInfoURI:             mock.server.URL + "/oauth/userinfo",
		ColabDomain:             mock.server.URL,
		ColabPAAPI:              mock.server.URL,
		ColabPublicAPI:          mock.server.URL,
		MinBackoff:              5 * time.Millisecond,
		KeepAliveInterval:       40 * time.Millisecond,
		KernelHeartbeatInterval: 60 * time.Millisecond,
	})
	defer svc.Close(context.Background())

	if _, err := svc.ExchangeAuthCode(context.Background(), "three-layer-ka-code"); err != nil {
		t.Fatalf("ExchangeAuthCode: %v", err)
	}
	rt, err := svc.client.Assign(context.Background(), AssignRequest{Accelerator: "G4", HighMem: true})
	if err != nil {
		t.Fatalf("Assign: %v", err)
	}
	mock.mu.Lock()
	mock.assignments = []map[string]any{
		{
			"endpoint":    rt.Endpoint,
			"accelerator": "G4",
			"variant":     1,
			"runtimeProxyInfo": map[string]any{
				"token":                 "proxy-tok-ka",
				"tokenExpiresInSeconds": 3600,
				"url":                   mock.server.URL,
			},
		},
	}
	mock.mu.Unlock()

	svc.registerManagedRuntime(rt, "")
	origLastActive := svc.Overview(context.Background()).Runtimes[0].LastActiveAt

	deadline := time.Now().Add(3 * time.Second)
	var got RuntimeInstance
	for time.Now().Before(deadline) {
		ov := svc.Overview(context.Background())
		if len(ov.Runtimes) == 1 && ov.Runtimes[0].LastKeepAliveAt != "" && ov.Runtimes[0].LastKernelHeartbeatAt != "" && ov.Runtimes[0].KeepAliveCount >= 2 {
			got = ov.Runtimes[0]
			break
		}
		time.Sleep(25 * time.Millisecond)
	}
	if got.LastKeepAliveAt == "" || got.LastKernelHeartbeatAt == "" {
		t.Fatalf("expected both Tunnel KeepAlive and idle Kernel Heartbeat to succeed, got %+v", svc.Overview(context.Background()).Runtimes)
	}
	if got.LastActiveAt != origLastActive {
		t.Fatalf("background keep-alive must NOT reset real LastActiveAt: orig=%s got=%s", origLastActive, got.LastActiveAt)
	}
	mock.mu.Lock()
	kaCount := mock.keepAlives
	sawKernelHB := false
	for _, code := range mock.executedCodes {
		if strings.Contains(code, "_astrorder_ka") {
			sawKernelHB = true
			break
		}
	}
	mock.mu.Unlock()
	if kaCount < 2 || !sawKernelHB {
		t.Fatalf("expected >=2 tunnel keep-alives (got %d) and >=1 idle kernel heartbeat (saw=%v)", kaCount, sawKernelHB)
	}
}

func TestUpdateQueuedJobLiveChangesDeadlineAndPriority(t *testing.T) {
	mock := newMockColabServer(t)
	mock.assignResponder = func(acc string, attempt int) (int, map[string]any) {
		if strings.EqualFold(acc, "G4") {
			return http.StatusServiceUnavailable, map[string]any{"error": map[string]any{"message": "G4 pool full"}}
		}
		return http.StatusOK, map[string]any{
			"endpoint":    "m-s-a100-hotedit",
			"accelerator": acc,
			"variant":     "GPU",
			"runtimeProxyInfo": map[string]any{
				"token":                 "proxy-tok-hotedit",
				"tokenExpiresInSeconds": 3600,
				"url":                   mock.server.URL,
			},
		}
	}

	dir := t.TempDir()
	st, err := store.Open(filepath.Join(dir, "app.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	// Use a 5s backoff so the queued job stays sleeping until UpdateQueuedJob wakes it immediately.
	svc := NewService(Options{
		Store:             st,
		HTTPClient:        mock.server.Client(),
		OAuthTokenURI:     mock.server.URL + "/oauth/token",
		UserInfoURI:       mock.server.URL + "/oauth/userinfo",
		ColabDomain:       mock.server.URL,
		ColabPAAPI:        mock.server.URL,
		ColabPublicAPI:    mock.server.URL,
		MinBackoff:        5 * time.Second,
		KeepAliveInterval: 5 * time.Second,
	})
	defer svc.Close(context.Background())

	if _, err := svc.ExchangeAuthCode(context.Background(), "hot-edit-code"); err != nil {
		t.Fatalf("ExchangeAuthCode: %v", err)
	}

	mountDrive := false
	initialWait := 240
	job, err := svc.CreateJob(context.Background(), CreateJobRequest{
		Title:          "原始 G4 排队任务",
		Mode:           "interactive",
		GPUPriority:    []string{"G4"},
		MaxWaitMinutes: &initialWait,
		MountDrive:     &mountDrive,
		Prompt:         "old prompt",
	})
	if err != nil {
		t.Fatalf("CreateJob: %v", err)
	}

	// Wait until first G4 attempt completes and job is parked in queued state.
	waitQueued := time.Now().Add(3 * time.Second)
	for time.Now().Before(waitQueued) {
		cur, gErr := svc.GetJob(job.ID)
		if gErr == nil && cur.State == JobStateQueued && cur.AttemptCount >= 1 {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}

	// PATCH /jobs/{id}: switch max_wait_minutes=0 (infinite), append A100 fallback, update prompt & probe immediately.
	patchBody := `{"title":"热调整后任务","max_wait_minutes":0,"gpu_priority":["G4","A100"],"prompt":"updated prompt","relay_protected":true,"probe_now":true}`
	req := httptest.NewRequest(http.MethodPatch, "/api/v1/ext/colab-compute/jobs/"+job.ID, strings.NewReader(patchBody))
	rec := httptest.NewRecorder()
	svc.ServeExtension(rec, req, "/jobs/"+job.ID)
	if rec.Code != http.StatusOK {
		t.Fatalf("PATCH /jobs/%s status=%d body=%s", job.ID, rec.Code, rec.Body.String())
	}

	var patched ComputeJob
	if err := json.Unmarshal(rec.Body.Bytes(), &patched); err != nil {
		t.Fatalf("decode patched job: %v", err)
	}
	if patched.Title != "热调整后任务" || patched.MaxWaitMinutes != 0 || len(patched.GPUPriority) != 2 || patched.GPUPriority[1] != "A100" || patched.Prompt != "updated prompt" || !patched.RelayProtected {
		t.Fatalf("unexpected patched job fields: %+v", patched)
	}

	// Because GPU priority changed & probe_now=true, the backoff sleep must wake immediately (well under 5s)
	// and acquire A100 without canceling or recreating the job.
	waitAssigned := time.Now().Add(2500 * time.Millisecond)
	var assignedJob *ComputeJob
	for time.Now().Before(waitAssigned) {
		cur, gErr := svc.GetJob(job.ID)
		if gErr == nil && cur.State == JobStateRunning && cur.AssignedGPU == "A100" {
			assignedJob = cur
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if assignedJob == nil {
		cur, _ := svc.GetJob(job.ID)
		t.Fatalf("expected immediate wake and A100 acquisition after PATCH, got %+v", cur)
	}
	if assignedJob.Prompt != "updated prompt" || assignedJob.MaxWaitMinutes != 0 {
		t.Fatalf("expected updated metadata preserved on running job, got %+v", assignedJob)
	}

	// Once running, UpdateQueuedJob must reject edits with ErrConflict.
	newWait := 60
	if _, err := svc.UpdateQueuedJob(job.ID, UpdateJobRequest{MaxWaitMinutes: &newWait}); !errors.Is(err, ErrConflict) {
		t.Fatalf("expected ErrConflict editing running job, got %v", err)
	}

	// Verify Agent capability `update_job` works on a queued job as well.
	wait30 := 30
	job2, err := svc.CreateJob(context.Background(), CreateJobRequest{
		Title:          "Agent 调整测试",
		Mode:           "interactive",
		GPUPriority:    []string{"G4"},
		MaxWaitMinutes: &wait30,
		MountDrive:     &mountDrive,
	})
	if err != nil {
		t.Fatalf("CreateJob 2: %v", err)
	}
	res, err := svc.InvokeCapability(context.Background(), "update_job", map[string]any{
		"job_id":           job2.ID,
		"max_wait_minutes": 0,
		"title":            "Agent 已改为无限排队",
	})
	if err != nil {
		t.Fatalf("InvokeCapability(update_job): %v", err)
	}
	updated2, ok := res.(*ComputeJob)
	if !ok || updated2.MaxWaitMinutes != 0 || updated2.Title != "Agent 已改为无限排队" {
		t.Fatalf("unexpected update_job capability result: %#v", res)
	}
}

func TestDrivePreauthAllocatesTempCPUHandlesConsentAndAutoReleases(t *testing.T) {
	mock := newMockColabServer(t)
	mock.driveRequireConsent = true

	dir := t.TempDir()
	st, err := store.Open(filepath.Join(dir, "app.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	svc := NewService(Options{
		Store:                 st,
		HTTPClient:            mock.server.Client(),
		OAuthTokenURI:         mock.server.URL + "/oauth/token",
		UserInfoURI:           mock.server.URL + "/oauth/userinfo",
		ColabDomain:           mock.server.URL,
		ColabPAAPI:            mock.server.URL,
		ColabPublicAPI:        mock.server.URL,
		KeepAliveInterval:     5 * time.Second,
		DriveAuthPollInterval: 30 * time.Millisecond,
	})
	defer svc.Close(context.Background())

	if _, err := svc.ExchangeAuthCode(context.Background(), "preauth-cpu-code"); err != nil {
		t.Fatalf("ExchangeAuthCode: %v", err)
	}

	// Initially unverified.
	if ov := svc.Overview(context.Background()); ov.Account.DriveVerifiedAt != "" {
		t.Fatalf("expected DriveVerifiedAt empty initially, got %q", ov.Account.DriveVerifiedAt)
	}

	// Trigger POST /drive/preauth via ServeExtension.
	req := httptest.NewRequest(http.MethodPost, "/api/v1/ext/colab-compute/drive/preauth", strings.NewReader(`{}`))
	rec := httptest.NewRecorder()
	svc.ServeExtension(rec, req, "/drive/preauth")
	if rec.Code != http.StatusOK {
		t.Fatalf("POST /drive/preauth status=%d body=%s", rec.Code, rec.Body.String())
	}

	// Wait until waiting_consent surfaces drive_auth_url on the temporary CPU runtime.
	waitConsent := time.Now().Add(4 * time.Second)
	var waiting DrivePreauthStatus
	for time.Now().Before(waitConsent) {
		stSnap := svc.DrivePreauthState()
		if stSnap.State == "waiting_consent" && stSnap.DriveAuthURL != "" {
			waiting = stSnap
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if waiting.State != "waiting_consent" || !strings.Contains(waiting.DriveAuthURL, "drive-consent-mock") {
		t.Fatalf("expected waiting_consent with consent url, got %+v", svc.DrivePreauthState())
	}
	if waiting.ReusedRuntime || waiting.Accelerator != "NONE" {
		t.Fatalf("expected temporary CPU (NONE) runtime, got %+v", waiting)
	}

	// Simulate user clicking "Allow" in browser: Colab dry-run now returns authorized!
	mock.mu.Lock()
	mock.driveRequireConsent = false
	mock.mu.Unlock()

	// Wait until pre-auth completes and auto-releases the temporary CPU runtime.
	waitDone := time.Now().Add(4 * time.Second)
	var done DrivePreauthStatus
	for time.Now().Before(waitDone) {
		stSnap := svc.DrivePreauthState()
		if stSnap.State == "completed" {
			done = stSnap
			break
		}
		if stSnap.State == "failed" {
			t.Fatalf("preauth unexpectedly failed: %+v", stSnap)
		}
		time.Sleep(25 * time.Millisecond)
	}
	if done.State != "completed" || !done.AutoReleased {
		t.Fatalf("expected completed with auto_released=true, got %+v", svc.DrivePreauthState())
	}

	ov := svc.Overview(context.Background())
	if ov.Account.DriveVerifiedAt == "" || ov.Account.DriveVerifiedEmail != "ultra.user@gmail.com" {
		t.Fatalf("expected persisted DriveVerifiedAt for ultra.user@gmail.com, got %+v", ov.Account)
	}
	if len(ov.Runtimes) != 0 {
		t.Fatalf("expected temporary CPU runtime removed after auto-release, got %+v", ov.Runtimes)
	}
	mock.mu.Lock()
	unassigned := append([]string(nil), mock.unassigned...)
	mock.mu.Unlock()
	if len(unassigned) != 1 || unassigned[0] != waiting.Endpoint {
		t.Fatalf("expected exact temporary endpoint %q unassigned, got %v", waiting.Endpoint, unassigned)
	}

	// Switching to a different Google account must clear DriveVerifiedAt!
	mock.mu.Lock()
	mock.userInfoEmail = "switched.account@gmail.com"
	mock.mu.Unlock()
	if _, err := svc.ExchangeAuthCode(context.Background(), "switched-code"); err != nil {
		t.Fatalf("ExchangeAuthCode switched: %v", err)
	}
	ovSwitched := svc.Overview(context.Background())
	if ovSwitched.Account.Email != "switched.account@gmail.com" || ovSwitched.Account.DriveVerifiedAt != "" {
		t.Fatalf("expected DriveVerifiedAt cleared after switching Google account, got %+v", ovSwitched.Account)
	}
}

func TestDrivePreauthReusesActiveGPUWithoutReleasing(t *testing.T) {
	mock := newMockColabServer(t)
	mock.driveRequireConsent = false

	dir := t.TempDir()
	st, err := store.Open(filepath.Join(dir, "app.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	svc := NewService(Options{
		Store:             st,
		HTTPClient:        mock.server.Client(),
		OAuthTokenURI:     mock.server.URL + "/oauth/token",
		UserInfoURI:       mock.server.URL + "/oauth/userinfo",
		ColabDomain:       mock.server.URL,
		ColabPAAPI:        mock.server.URL,
		ColabPublicAPI:    mock.server.URL,
		KeepAliveInterval: 5 * time.Second,
	})
	defer svc.Close(context.Background())

	if _, err := svc.ExchangeAuthCode(context.Background(), "preauth-reuse-code"); err != nil {
		t.Fatalf("ExchangeAuthCode: %v", err)
	}

	// Register an already-online protected G4 runtime.
	existingRT := &RuntimeInstance{
		Endpoint:       "gpu-g4-existing-protected",
		Accelerator:    "G4",
		Variant:        "GPU",
		MachineShape:   "High-RAM",
		ProxyURL:       mock.server.URL,
		RelayProtected: true,
		proxyToken:     "proxy-tok-existing",
	}
	mock.mu.Lock()
	mock.assignments = []map[string]any{
		{
			"endpoint":     existingRT.Endpoint,
			"accelerator":  "G4",
			"variant":      1,
			"machineShape": 1,
			"runtimeProxyInfo": map[string]any{
				"token":                 "proxy-tok-existing",
				"tokenExpiresInSeconds": 3600,
				"url":                   mock.server.URL,
			},
		},
	}
	mock.mu.Unlock()
	svc.registerManagedRuntime(existingRT, "")

	// Invoke via Agent capability `preauth_drive` with wait_sec=5.
	res, err := svc.InvokeCapability(context.Background(), "preauth_drive", map[string]any{
		"wait_sec": 5,
	})
	if err != nil {
		t.Fatalf("InvokeCapability(preauth_drive): %v", err)
	}
	final, ok := res.(DrivePreauthStatus)
	if !ok {
		t.Fatalf("expected DrivePreauthStatus, got %T", res)
	}
	if final.State != "completed" || !final.ReusedRuntime || final.AutoReleased || final.Endpoint != existingRT.Endpoint {
		t.Fatalf("expected reused active G4 without releasing, got %+v", final)
	}

	mock.mu.Lock()
	unassigned := append([]string(nil), mock.unassigned...)
	assignCalls := append([]string(nil), mock.assignAttempts...)
	mock.mu.Unlock()
	if len(unassigned) != 0 {
		t.Fatalf("MUST NOT unassign existing active GPU during preauth, unassigned=%v", unassigned)
	}
	if len(assignCalls) != 0 {
		t.Fatalf("expected zero extra VM allocations when active GPU is idle, got %v", assignCalls)
	}
	ov := svc.Overview(context.Background())
	if len(ov.Runtimes) != 1 || !ov.Runtimes[0].DriveMounted || ov.Account.DriveVerifiedAt == "" {
		t.Fatalf("expected active GPU still alive with DriveMounted=true & DriveVerifiedAt set, got %+v", ov)
	}
}

func TestDrivePreauthCancelStillReleasesTempCPU(t *testing.T) {
	mock := newMockColabServer(t)
	mock.driveRequireConsent = true

	dir := t.TempDir()
	st, err := store.Open(filepath.Join(dir, "app.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	svc := NewService(Options{
		Store:                 st,
		HTTPClient:            mock.server.Client(),
		OAuthTokenURI:         mock.server.URL + "/oauth/token",
		UserInfoURI:           mock.server.URL + "/oauth/userinfo",
		ColabDomain:           mock.server.URL,
		ColabPAAPI:            mock.server.URL,
		ColabPublicAPI:        mock.server.URL,
		KeepAliveInterval:     5 * time.Second,
		DriveAuthPollInterval: 50 * time.Millisecond,
	})
	defer svc.Close(context.Background())

	if _, err := svc.ExchangeAuthCode(context.Background(), "preauth-cancel-code"); err != nil {
		t.Fatalf("ExchangeAuthCode: %v", err)
	}

	if _, err := svc.StartDrivePreauth(context.Background(), PreauthDriveRequest{}); err != nil {
		t.Fatalf("StartDrivePreauth: %v", err)
	}

	waitConsent := time.Now().Add(4 * time.Second)
	var ep string
	for time.Now().Before(waitConsent) {
		stSnap := svc.DrivePreauthState()
		if stSnap.State == "waiting_consent" && stSnap.Endpoint != "" {
			ep = stSnap.Endpoint
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if ep == "" {
		t.Fatalf("expected waiting_consent state with endpoint, got %+v", svc.DrivePreauthState())
	}

	// Cancel via POST /drive/preauth/cancel.
	req := httptest.NewRequest(http.MethodPost, "/api/v1/ext/colab-compute/drive/preauth/cancel", nil)
	rec := httptest.NewRecorder()
	svc.ServeExtension(rec, req, "/drive/preauth/cancel")
	if rec.Code != http.StatusOK {
		t.Fatalf("POST /drive/preauth/cancel status=%d body=%s", rec.Code, rec.Body.String())
	}

	waitCanceled := time.Now().Add(4 * time.Second)
	var final DrivePreauthStatus
	for time.Now().Before(waitCanceled) {
		stSnap := svc.DrivePreauthState()
		if stSnap.State == "canceled" {
			final = stSnap
			break
		}
		time.Sleep(25 * time.Millisecond)
	}
	if final.State != "canceled" || !final.AutoReleased {
		t.Fatalf("expected canceled with auto_released=true, got %+v", svc.DrivePreauthState())
	}
	mock.mu.Lock()
	unassigned := append([]string(nil), mock.unassigned...)
	mock.mu.Unlock()
	if len(unassigned) != 1 || unassigned[0] != ep {
		t.Fatalf("expected temp CPU %q released on cancel, got %v", ep, unassigned)
	}
}

func TestColabDisabledSkipsStartupResumeAndBlocksRequests(t *testing.T) {
	mock := newMockColabServer(t)
	dbPath := filepath.Join(t.TempDir(), "colab_gate.db")
	st, err := store.Open(dbPath)
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	// 1. Seed a connected account and a persisted queued job while enabled.
	mock.assignResponder = func(acc string, attempt int) (int, map[string]any) {
		return http.StatusServiceUnavailable, map[string]any{}
	}
	svc1 := NewService(Options{
		Store:             st,
		ColabDomain:       mock.server.URL,
		ColabPAAPI:        mock.server.URL,
		ColabPublicAPI:    mock.server.URL,
		OAuthTokenURI:     mock.server.URL + "/oauth/token",
		UserInfoURI:       mock.server.URL + "/oauth/userinfo",
		HTTPClient:        mock.server.Client(),
		KeepAliveInterval: 50 * time.Millisecond,
		MinBackoff:        30 * time.Millisecond,
	})
	if _, err := svc1.ExchangeAuthCode(context.Background(), "gate-code"); err != nil {
		t.Fatalf("ExchangeAuthCode: %v", err)
	}
	unlimited := 0
	mountDrive := false
	job, err := svc1.CreateJob(context.Background(), CreateJobRequest{
		Title:          "停用时不续排测试",
		Mode:           "interactive",
		GPUPriority:    []string{"G4"},
		MountDrive:     &mountDrive,
		MaxWaitMinutes: &unlimited,
	})
	if err != nil {
		t.Fatalf("CreateJob: %v", err)
	}
	closeCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	_ = svc1.Close(closeCtx)
	cancel()

	// 2. Restart with colab-compute DISABLED: must NOT allocate GPU, and HTTP/capability must reject!
	mock.mu.Lock()
	callsBeforeRestart := len(mock.assignAttempts)
	mock.assignResponder = nil
	mock.mu.Unlock()

	enabled := false
	svc2 := NewService(Options{
		Store:             st,
		IsEnabled:         func(context.Context) bool { return enabled },
		ColabDomain:       mock.server.URL,
		ColabPAAPI:        mock.server.URL,
		ColabPublicAPI:    mock.server.URL,
		OAuthTokenURI:     mock.server.URL + "/oauth/token",
		UserInfoURI:       mock.server.URL + "/oauth/userinfo",
		HTTPClient:        mock.server.Client(),
		KeepAliveInterval: 50 * time.Millisecond,
		MinBackoff:        25 * time.Millisecond,
	})
	t.Cleanup(func() {
		cctx, cc := context.WithTimeout(context.Background(), 2*time.Second)
		defer cc()
		_ = svc2.Close(cctx)
	})

	time.Sleep(180 * time.Millisecond)
	mock.mu.Lock()
	callsWhileDisabled := len(mock.assignAttempts)
	mock.mu.Unlock()
	if callsWhileDisabled != callsBeforeRestart {
		t.Fatalf("expected 0 GPU assign calls while colab-compute is disabled, got +%d", callsWhileDisabled-callsBeforeRestart)
	}

	// ServeExtension returns 403 while disabled.
	rec := httptest.NewRecorder()
	svc2.ServeExtension(rec, httptest.NewRequest(http.MethodGet, "/api/v1/ext/colab-compute/overview", nil), "/overview")
	if rec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 on ServeExtension while disabled, got %d body=%s", rec.Code, rec.Body.String())
	}

	// InvokeCapability returns ErrDisabled while disabled.
	if _, capErr := svc2.InvokeCapability(context.Background(), "status", map[string]any{"refresh": false}); !errors.Is(capErr, ErrDisabled) {
		t.Fatalf("expected ErrDisabled from InvokeCapability while disabled, got %v", capErr)
	}

	// 3. Re-enabling via OnEnabledChanged(ctx, true) resumes the persisted queued job!
	enabled = true
	svc2.OnEnabledChanged(context.Background(), true)
	deadline := time.Now().Add(4 * time.Second)
	for time.Now().Before(deadline) {
		cur, gErr := svc2.GetJob(job.ID)
		if gErr == nil && cur.State == JobStateRunning && cur.AssignedGPU == "G4" {
			return
		}
		time.Sleep(25 * time.Millisecond)
	}
	cur, _ := svc2.GetJob(job.ID)
	t.Fatalf("expected queued job to resume after OnEnabledChanged(true); final=%+v", cur)
}
