package chat

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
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
	"github.com/egoist/mygo/plugins/audiocapture"
	"github.com/egoist/mygo/ui"

	"astrorder.dev/mygo/internal/api"
	"astrorder.dev/mygo/internal/state"
	"astrorder.dev/mygo/internal/theme"
)

func makePCM16Sine(samples int) []byte {
	buf := make([]byte, samples*2)
	for i := 0; i < samples; i++ {
		val := int16(12000)
		if (i/16)%2 == 1 {
			val = -12000
		}
		binary.LittleEndian.PutUint16(buf[i*2:], uint16(val))
	}
	return buf
}

// [CHAT-P0-01] Real PC chat voice dictation: WS streaming transcript + RMS volume + HTTP fallback + error guards.
func TestVoiceDictationStreamingWSAndHTTPFallbackAndErrors(t *testing.T) {
	t.Run("WS streaming fills input incrementally and finalizes on stop", func(t *testing.T) {
		var receivedBinary atomic.Int32
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.URL.Path {
			case "/api/v1/ws-ticket":
				w.Header().Set("Content-Type", "application/json")
				_ = json.NewEncoder(w).Encode(map[string]any{"ticket": "tkt-voice-1"})
			case "/api/v1/audio/local-stream":
				conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{InsecureSkipVerify: true})
				if err != nil {
					return
				}
				defer conn.Close(websocket.StatusNormalClosure, "")
				ctx := r.Context()
				_ = conn.Write(ctx, websocket.MessageText, []byte(`{"type":"ready"}`))
				for {
					mt, data, err := conn.Read(ctx)
					if err != nil {
						return
					}
					if mt == websocket.MessageBinary && len(data) > 0 {
						n := receivedBinary.Add(1)
						if n == 1 {
							_ = conn.Write(ctx, websocket.MessageText, []byte(`{"type":"transcript","text":"你好"}`))
						} else if n == 2 {
							_ = conn.Write(ctx, websocket.MessageText, []byte(`{"type":"transcript","text":"你好世界"}`))
						}
					} else if mt == websocket.MessageText && strings.Contains(string(data), `"stop"`) {
						_ = conn.Write(ctx, websocket.MessageText, []byte(`{"type":"done","text":"你好世界。"}`))
						return
					}
				}
			default:
				http.NotFound(w, r)
			}
		}))
		defer srv.Close()

		st, _ := makeSeededStore()
		st.Update(func(s *state.State) {
			if s.EnabledPlugins == nil {
				s.EnabledPlugins = map[string]bool{}
			}
			s.EnabledPlugins["voice-input"] = true
			s.Composer.Input = "已有前缀"
		})
		cl := api.NewClientWithHTTP(srv.URL, "tok", srv.Client())
		v := New(st, cl, Callbacks{})
		v.inputSig.Set("已有前缀")

		var (
			cbMu    sync.Mutex
			capCB   pcVoiceCaptureCallbacks
			stopped atomic.Bool
		)
		capStarted := make(chan struct{})
		v.voiceCaptureStarter = func(cb pcVoiceCaptureCallbacks) (func(), error) {
			cbMu.Lock()
			capCB = cb
			cbMu.Unlock()
			close(capStarted)
			return func() { stopped.Store(true) }, nil
		}

		v.toggleVoiceDictation()
		select {
		case <-capStarted:
		case <-time.After(2 * time.Second):
			t.Fatal("timed out waiting for voice capture starter")
		}

		// Emit PCM frames so WS receives audio and computes RMS level.
		pcm := makePCM16Sine(640)
		cbMu.Lock()
		emit := capCB.onPCM
		cbMu.Unlock()
		emit(pcm, 0)
		time.Sleep(80 * time.Millisecond)
		emit(pcm, 0)

		deadline := time.Now().Add(3 * time.Second)
		for time.Now().Before(deadline) {
			var cur string
			st.Read(func(s *state.State) { cur = s.Composer.Input })
			status, lvl := v.voiceSnapshot()
			if status == voiceStateRecording && lvl > 0 && strings.Contains(cur, "你好世界") {
				break
			}
			time.Sleep(20 * time.Millisecond)
		}
		var midInput string
		st.Read(func(s *state.State) { midInput = s.Composer.Input })
		if !strings.Contains(midInput, "已有前缀") || !strings.Contains(midInput, "你好世界") {
			t.Fatalf("expected incremental WS transcript appended to prefix, got %q", midInput)
		}

		// Second toggle stops recording and awaits final transcript.
		v.toggleVoiceDictation()
		deadline = time.Now().Add(3 * time.Second)
		for time.Now().Before(deadline) {
			status, _ := v.voiceSnapshot()
			var cur string
			st.Read(func(s *state.State) { cur = s.Composer.Input })
			if status == voiceStateIdle && strings.Contains(cur, "你好世界。") {
				break
			}
			time.Sleep(20 * time.Millisecond)
		}
		status, _ := v.voiceSnapshot()
		var finalInput string
		st.Read(func(s *state.State) { finalInput = s.Composer.Input })
		if status != voiceStateIdle || finalInput != "已有前缀\n你好世界。" {
			t.Fatalf("expected idle + finalized transcript, got status=%q input=%q", status, finalInput)
		}
		if !stopped.Load() {
			t.Fatalf("expected audio capture stop callback to be invoked")
		}
	})

	t.Run("HTTP transcription fallback when WS unavailable", func(t *testing.T) {
		var uploadedWAV atomic.Bool
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.URL.Path {
			case "/api/v1/ws-ticket":
				w.Header().Set("Content-Type", "application/json")
				_ = json.NewEncoder(w).Encode(map[string]any{"ticket": "tkt-fb"})
			case "/api/v1/audio/local-stream":
				http.Error(w, "ws disabled", http.StatusServiceUnavailable)
			case "/api/v1/audio/transcriptions":
				if err := r.ParseMultipartForm(4 << 20); err == nil && r.MultipartForm != nil {
					if len(r.MultipartForm.File["file"]) > 0 {
						uploadedWAV.Store(true)
					}
				}
				w.Header().Set("Content-Type", "application/json")
				_ = json.NewEncoder(w).Encode(map[string]any{"text": "HTTP 兜底转写成功"})
			default:
				http.NotFound(w, r)
			}
		}))
		defer srv.Close()

		st, _ := makeSeededStore()
		st.Update(func(s *state.State) {
			s.EnabledPlugins = map[string]bool{"voice-input": true}
		})
		cl := api.NewClientWithHTTP(srv.URL, "tok", srv.Client())
		v := New(st, cl, Callbacks{})

		var (
			cbMu  sync.Mutex
			capCB pcVoiceCaptureCallbacks
		)
		ready := make(chan struct{})
		v.voiceCaptureStarter = func(cb pcVoiceCaptureCallbacks) (func(), error) {
			cbMu.Lock()
			capCB = cb
			cbMu.Unlock()
			close(ready)
			return func() {}, nil
		}

		v.toggleVoiceDictation()
		<-ready

		// Emit 0.2s of PCM16 (3200 samples = 6400 bytes) then wait briefly for WS 503 fallback flag.
		cbMu.Lock()
		emit := capCB.onPCM
		cbMu.Unlock()
		emit(makePCM16Sine(3200), 0.4)
		time.Sleep(150 * time.Millisecond)

		// Stop triggers HTTP POST /api/v1/audio/transcriptions fallback.
		v.toggleVoiceDictation()
		deadline := time.Now().Add(3 * time.Second)
		for time.Now().Before(deadline) {
			status, _ := v.voiceSnapshot()
			var cur string
			st.Read(func(s *state.State) { cur = s.Composer.Input })
			if status == voiceStateIdle && cur == "HTTP 兜底转写成功" {
				break
			}
			time.Sleep(20 * time.Millisecond)
		}
		var finalInput string
		st.Read(func(s *state.State) { finalInput = s.Composer.Input })
		if finalInput != "HTTP 兜底转写成功" || !uploadedWAV.Load() {
			t.Fatalf("expected HTTP WAV transcription fallback, got input=%q uploaded=%v", finalInput, uploadedWAV.Load())
		}
	})

	t.Run("No microphone hardware reports error and never fakes recording", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			if r.URL.Path == "/api/v1/audio/companions" {
				_ = json.NewEncoder(w).Encode(api.AudioCompanionsResponse{})
				return
			}
			http.NotFound(w, r)
		}))
		defer srv.Close()

		st, _ := makeSeededStore()
		st.Update(func(s *state.State) {
			s.EnabledPlugins = map[string]bool{"voice-input": true}
		})
		cl := api.NewClientWithHTTP(srv.URL, "tok", srv.Client())
		v := New(st, cl, Callbacks{})
		v.voiceCaptureStarter = func(_ pcVoiceCaptureCallbacks) (func(), error) {
			return nil, audiocapture.ErrNoDevice
		}

		v.toggleVoiceDictation()
		deadline := time.Now().Add(2 * time.Second)
		for time.Now().Before(deadline) {
			status, _ := v.voiceSnapshot()
			var errToast string
			st.Read(func(s *state.State) {
				for _, toast := range s.Toasts {
					if toast.Kind == state.ToastError {
						errToast = toast.Message
					}
				}
			})
			if status == voiceStateIdle && strings.Contains(errToast, "麦克风") {
				return
			}
			time.Sleep(15 * time.Millisecond)
		}
		status, _ := v.voiceSnapshot()
		t.Fatalf("expected idle + microphone error toast, got status=%q", status)
	})

	t.Run("Plugin disabled or offline refuses to fake start", func(t *testing.T) {
		st, _ := makeSeededStore()
		st.Update(func(s *state.State) {
			s.EnabledPlugins = map[string]bool{"voice-input": false}
		})
		v := New(st, nil, Callbacks{})
		v.toggleVoiceDictation()
		if status, _ := v.voiceSnapshot(); status != voiceStateIdle {
			t.Fatalf("expected idle when plugin disabled, got %q", status)
		}
		st.Update(func(s *state.State) {
			s.EnabledPlugins["voice-input"] = true
		})
		v.toggleVoiceDictation()
		if status, _ := v.voiceSnapshot(); status != voiceStateIdle {
			t.Fatalf("expected idle when client is nil, got %q", status)
		}
	})
}

// [CHAT-P0-02] Message fork calls real ForkSession / BranchSessionWithContext with TargetMessageID
// and NEVER calls CreateSession (which discards conversation history).
func TestMessageForkCallsRealForkAndContextBranch(t *testing.T) {
	var (
		mu              sync.Mutex
		forkReq         *api.ForkSessionRequest
		forkPath        string
		branchReq       *api.ContextBranchRequest
		branchPath      string
		createCalled    bool
		selectedSession string
	)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/sessions":
			mu.Lock()
			createCalled = true
			mu.Unlock()
			http.Error(w, "CreateSession must not be called for message fork!", http.StatusBadRequest)
		case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/fork"):
			var req api.ForkSessionRequest
			_ = json.NewDecoder(r.Body).Decode(&req)
			mu.Lock()
			forkPath = r.URL.Path
			forkReq = &req
			mu.Unlock()
			_ = json.NewEncoder(w).Encode(api.Session{
				ID:      "sess-forked-codex",
				AgentID: req.AgentID,
				Title:   req.Title,
			})
		case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/context-branch"):
			var req api.ContextBranchRequest
			_ = json.NewDecoder(r.Body).Decode(&req)
			mu.Lock()
			branchPath = r.URL.Path
			branchReq = &req
			mu.Unlock()
			_ = json.NewEncoder(w).Encode(api.Session{
				ID:      "sess-branched-agy",
				AgentID: req.AgentID,
				Title:   req.Title,
			})
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	st := state.NewStore()
	st.ApplyBootstrap(api.BootstrapPayload{
		Cursor: 1,
		Agents: []api.Agent{
			{ID: "ag-codex", Kind: "codex", Name: "Codex", Status: "ready"},
			{ID: "ag-agy", Kind: "antigravity", Name: "Antigravity", Status: "ready"},
		},
		Sessions: []api.Session{
			{ID: "sess-codex", AgentID: "ag-codex", Title: "主研发会话"},
			{ID: "sess-agy", AgentID: "ag-agy", Title: "架构设计会话"},
		},
	})
	st.SetActiveSession("ag-codex", "sess-codex")
	cl := api.NewClientWithHTTP(srv.URL, "tok", srv.Client())
	v := New(st, cl, Callbacks{
		OnSelectSession: func(aid, sid string) {
			mu.Lock()
			selectedSession = aid + "::" + sid
			mu.Unlock()
		},
	})

	// 1. Codex session forks via POST /api/v1/sessions/sess-codex/fork with target_message_id.
	snap := v.snapshot()
	v.executeForkSession(snap, api.Message{ID: "msg-42"}, "实验分支", true, "feat/exp-42")
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		mu.Lock()
		sel := selectedSession
		mu.Unlock()
		if sel == "ag-codex::sess-forked-codex" {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}

	mu.Lock()
	gotCreate := createCalled
	gotForkPath := forkPath
	gotForkReq := forkReq
	mu.Unlock()
	if gotCreate {
		t.Fatalf("CreateSession was called instead of ForkSession!")
	}
	if gotForkPath != "/api/v1/sessions/sess-codex/fork" || gotForkReq == nil {
		t.Fatalf("expected /fork call, got path=%q req=%+v", gotForkPath, gotForkReq)
	}
	if gotForkReq.TargetMessageID == nil || *gotForkReq.TargetMessageID != "msg-42" {
		t.Fatalf("expected TargetMessageID=msg-42, got %+v", gotForkReq.TargetMessageID)
	}
	if !gotForkReq.CreateWorktree || gotForkReq.WorktreeBranch != "feat/exp-42" || gotForkReq.Title != "实验分支" {
		t.Fatalf("unexpected fork params: %+v", gotForkReq)
	}

	// 2. Antigravity session branches via POST /api/v1/sessions/sess-agy/context-branch with target_message_id.
	st.SetActiveSession("ag-agy", "sess-agy")
	snap = v.snapshot()
	v.executeForkSession(snap, api.Message{ID: "msg-99"}, "交接分支", false, "")
	deadline = time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		mu.Lock()
		sel := selectedSession
		mu.Unlock()
		if sel == "ag-agy::sess-branched-agy" {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	mu.Lock()
	gotBranchPath := branchPath
	gotBranchReq := branchReq
	mu.Unlock()
	if gotBranchPath != "/api/v1/sessions/sess-agy/context-branch" || gotBranchReq == nil {
		t.Fatalf("expected /context-branch call for Antigravity, got path=%q req=%+v", gotBranchPath, gotBranchReq)
	}
	if gotBranchReq.TargetMessageID == nil || *gotBranchReq.TargetMessageID != "msg-99" {
		t.Fatalf("expected TargetMessageID=msg-99 on context-branch, got %+v", gotBranchReq.TargetMessageID)
	}
}

// [CHAT-P0-03] Approval decision must keep card pending + disabled while RPC is in flight,
// prevent duplicate clicks, roll back & show error on failure, and only hide on RPC success.
func TestApprovalDecisionInFlightLockAndFailureRollback(t *testing.T) {
	var (
		approveCalls atomic.Int32
		shouldFail   atomic.Bool
	)
	shouldFail.Store(true)
	inFlightEntered := make(chan struct{}, 4)
	releaseRPC := make(chan struct{})

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && r.URL.Path == "/api/v1/commands" {
			var p api.CommandPayload
			_ = json.NewDecoder(r.Body).Decode(&p)
			if p.Action == "approve" {
				n := approveCalls.Add(1)
				if n == 1 {
					inFlightEntered <- struct{}{}
					<-releaseRPC
				}
				if shouldFail.Load() {
					http.Error(w, `{"detail":"temporary 503"}`, http.StatusServiceUnavailable)
					return
				}
				w.Header().Set("Content-Type", "application/json")
				_ = json.NewEncoder(w).Encode(api.Command{ID: "cmd-ap-1", State: "done"})
				return
			}
		}
		http.NotFound(w, r)
	}))
	defer srv.Close()

	st, sess := makeSeededStore()
	ap := api.Approval{
		ID:        "ap-1",
		AgentID:   sess.AgentID,
		SessionID: sess.ID,
		Title:     "shell",
		Detail:    "go test ./...",
		State:     "pending",
	}
	st.Update(func(s *state.State) {
		s.Approvals[ap.ID] = ap
	})
	cl := api.NewClientWithHTTP(srv.URL, "tok", srv.Client())
	v := New(st, cl, Callbacks{})
	snap := v.snapshot()

	// Click 1: enters in-flight state; card MUST remain pending!
	v.handleApprovalDecision(&snap, ap, true)
	select {
	case <-inFlightEntered:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for approve RPC")
	}

	// Duplicate click while in-flight must be ignored.
	v.handleApprovalDecision(&snap, ap, true)
	st.Read(func(s *state.State) {
		if s.Approvals[ap.ID].State != "pending" {
			t.Fatalf("approval must NOT be optimistically hidden while RPC is in flight, got %q", s.Approvals[ap.ID].State)
		}
	})
	submitting, _ := v.approvalSubmitState(ap.ID)
	if submitting == "" {
		t.Fatalf("expected submittingApprovals[ap-1] non-empty while in flight")
	}

	// Release failing RPC -> card stays pending, submitting cleared, error recorded, NO success toast!
	close(releaseRPC)
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		busy, errTxt := v.approvalSubmitState(ap.ID)
		if busy == "" && errTxt != "" {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}

	if approveCalls.Load() != 1 {
		t.Fatalf("expected duplicate click deduplicated to 1 RPC, got %d", approveCalls.Load())
	}
	st.Read(func(s *state.State) {
		if s.Approvals[ap.ID].State != "pending" {
			t.Fatalf("approval must stay pending after RPC failure for retry, got %q", s.Approvals[ap.ID].State)
		}
		for _, toast := range s.Toasts {
			if toast.Kind == state.ToastSuccess {
				t.Fatalf("unexpected premature success toast on failed approval: %+v", toast)
			}
		}
	})

	// Retry when server succeeds -> transitions to approved + clears error + pushes success toast.
	shouldFail.Store(false)
	v.handleApprovalDecision(&snap, ap, true)
	deadline = time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		var curState string
		st.Read(func(s *state.State) { curState = s.Approvals[ap.ID].State })
		if curState == "approved" {
			return
		}
		time.Sleep(15 * time.Millisecond)
	}
	t.Fatalf("expected retry approval to transition state to approved")
}

// [CHAT-P0-04] Concurrent snapshot reads vs AttachFiles / stageAttachmentBytes / store updates under -race.
func TestSnapshotConcurrencyZeroDataRace(t *testing.T) {
	st, _ := makeSeededStore()
	v := New(st, nil, Callbacks{})

	tmpFile := filepath.Join(t.TempDir(), "sample.txt")
	if err := os.WriteFile(tmpFile, []byte("hello race detector"), 0o644); err != nil {
		t.Fatal(err)
	}

	var wg sync.WaitGroup
	// UI goroutine reading snapshots continuously
	wg.Add(1)
	go func() {
		defer wg.Done()
		for i := 0; i < 150; i++ {
			sp := v.snapshotPtr()
			_ = sp.HasSession
			_ = len(sp.Composer.Attachments)
			s := v.snapshot()
			_ = s.Session.ID
		}
	}()

	// Background goroutines attaching files & staging bytes & mutating store concurrently
	for g := 0; g < 4; g++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			for i := 0; i < 40; i++ {
				v.AttachFiles([]string{tmpFile})
				v.stageAttachmentBytes("note.txt", "text/plain", "", []byte("data"))
				st.Update(func(s *state.State) {
					s.Composer.Attachments = nil
				})
			}
		}(g)
	}
	wg.Wait()
}

// [CHAT-P0-06] Header & message "AI 网页台 / 问 AI 网页台" opens SidecarWebAI with PendingWebAIAsk.
func TestWebAIHeaderAndMessageAskHandoff(t *testing.T) {
	st, _ := makeSeededStore()
	st.Update(func(s *state.State) {
		s.EnabledPlugins = map[string]bool{"web-ai-panel": true}
	})
	v := New(st, nil, Callbacks{})

	// 1. Header click opens SidecarWebAI (not SidecarPreview).
	v.openWebAI("", nil, "")
	st.Read(func(s *state.State) {
		if !s.Sidecar.Open || s.Sidecar.Tab != state.SidecarWebAI {
			t.Fatalf("expected SidecarWebAI open, got open=%v tab=%q", s.Sidecar.Open, s.Sidecar.Tab)
		}
	})

	// 2. Message "问 AI 网页台" hands off prompt + target providers.
	v.openWebAI("chatgpt", []string{"chatgpt", "gemini", "grok"}, "请帮我分析这段 Go 并发代码是否有竞态")
	st.Read(func(s *state.State) {
		if s.Sidecar.Tab != state.SidecarWebAI || s.Sidecar.PendingWebAIAsk == nil {
			t.Fatalf("expected PendingWebAIAsk queued on SidecarWebAI, got %+v", s.Sidecar)
		}
		if s.Sidecar.PendingWebAIAsk.Text != "请帮我分析这段 Go 并发代码是否有竞态" || len(s.Sidecar.PendingWebAIAsk.ProviderIDs) != 3 {
			t.Fatalf("unexpected PendingWebAIAsk payload: %+v", s.Sidecar.PendingWebAIAsk)
		}
	})

	// 3. Disabled plugin pushes warning and does NOT open SidecarPreview.
	st.Update(func(s *state.State) {
		s.EnabledPlugins["web-ai-panel"] = false
		s.Sidecar.Open = false
		s.Sidecar.Tab = ""
	})
	v.openWebAI("gemini", []string{"gemini"}, "test")
	st.Read(func(s *state.State) {
		if s.Sidecar.Open || s.Sidecar.Tab == state.SidecarPreview {
			t.Fatalf("disabled web-ai-panel must not open sidecar, got %+v", s.Sidecar)
		}
	})
}

// [CHAT-P1-01] Refreshing models truly fetches ListSessionModels + GetSessionModel + GetModelQuota,
// stores capability/readonly flags, and blocks model/effort mutations when read-only.
func TestRefreshSessionModelsAndReadOnlyGuard(t *testing.T) {
	var (
		listHits   atomic.Int32
		getHits    atomic.Int32
		quotaHits  atomic.Int32
		mutateHits atomic.Int32
	)
	pctUsed18 := 18.0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/models"):
			listHits.Add(1)
			_ = json.NewEncoder(w).Encode(map[string]any{
				"models": []api.ModelChoice{
					{Provider: "antigravity", Model: "gemini-neon-high", Label: "Gemini Neon (high)"},
					{Provider: "antigravity", Model: "gemini-neon-low", Label: "Gemini Neon (low)"},
				},
			})
		case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/model"):
			getHits.Add(1)
			_ = json.NewEncoder(w).Encode(api.SessionModelBinding{
				Provider:          "antigravity",
				Model:             "gemini-neon-high",
				ReasoningEffort:   "high",
				SupportedEfforts:  []string{"low", "high"},
				ReasoningReadOnly: true,
				ModelReadOnly:     true,
				Deferred:          true,
				Detail:            "会话模型当前只读",
			})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/analytics/model-quota":
			quotaHits.Add(1)
			_ = json.NewEncoder(w).Encode(api.ModelQuotaResponse{
				Model: r.URL.Query().Get("model"),
				Accounts: []api.ModelQuotaAccount{
					{
						ID: "acc-1",
						Quota: &struct {
							WeeklyPercent *float64                `json:"weeklyPercent,omitempty"`
							ShortPercent  *float64                `json:"shortPercent,omitempty"`
							CustomWindows []api.QuotaCustomWindow `json:"customWindows,omitempty"`
						}{
							ShortPercent: &pctUsed18,
						},
					},
				},
			})
		case r.Method == http.MethodPut || r.Method == http.MethodPost:
			mutateHits.Add(1)
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true})
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	st, sess := makeSeededStore()
	cl := api.NewClientWithHTTP(srv.URL, "tok", srv.Client())
	v := New(st, cl, Callbacks{})

	v.refreshSessionModelsAsync(sess, true)

	if listHits.Load() != 1 || getHits.Load() != 1 || quotaHits.Load() < 1 {
		t.Fatalf("expected ListSessionModels(1), GetSessionModel(1), GetModelQuota(>=1); got %d/%d/%d",
			listHits.Load(), getHits.Load(), quotaHits.Load())
	}
	st.Read(func(s *state.State) {
		if !s.Composer.ModelReadOnly || !s.Composer.ReasoningReadOnly || !s.Composer.ModelDeferred {
			t.Fatalf("expected readonly/deferred flags updated from binding, got %+v", s.Composer)
		}
		if len(s.Composer.ModelGroups) != 1 || s.Composer.ModelGroups[0].QuotaPct == nil || *s.Composer.ModelGroups[0].QuotaPct < 80 {
			t.Fatalf("expected quota populated on model group, got %+v", s.Composer.ModelGroups)
		}
	})

	// Attempting to mutate model or effort while read-only must be blocked with zero RPCs.
	snap := v.snapshot()
	v.selectModelGroup(snap, snap.Composer.ModelGroups[0])
	v.selectEffort(snap, "low")
	time.Sleep(50 * time.Millisecond)
	if mutateHits.Load() != 0 {
		t.Fatalf("expected read-only model/effort guard to block mutation RPCs, got %d", mutateHits.Load())
	}
}

// [CHAT-P1-05] Opening Lightbox on one image in a multi-image message must NEVER overwrite
// other uncached gallery items' Bytes with the clicked image's bytes.
func TestLightboxGalleryDoesNotOverwriteUncachedImages(t *testing.T) {
	ui.TakeTurn(t)
	st, sess := makeSeededStore()
	msg := api.Message{
		ID:        "msg-gallery",
		AgentID:   sess.AgentID,
		SessionID: sess.ID,
		Role:      "assistant",
		Kind:      "message",
		Text:      "这是两张图片",
		Attachments: []api.Attachment{
			{ID: "att-A", Name: "first.png", MediaType: "image/png", URL: "/api/v1/attachments/att-A"},
			{ID: "att-B", Name: "second.png", MediaType: "image/png", URL: "/api/v1/attachments/att-B"},
		},
	}
	st.SetMessages(sess.AgentID, sess.ID, []api.Message{msg}, "")

	var openedGallery []state.LightboxImage
	v := New(st, nil, Callbacks{
		OnOpenLightbox: func(imgs []state.LightboxImage, _ int) {
			openedGallery = imgs
		},
	})
	// Cache bytes ONLY for att-A; leave att-B uncached!
	bytesA := []byte{0x89, 'P', 'N', 'G', 0x0d, 0x0a, 0x1a, 0x0a, 1, 2, 3, 4}
	v.imgMu.Lock()
	v.imgBytes["att-A"] = bytesA
	v.imgMu.Unlock()

	tt := ui.NewTester(func() {
		c := ui.Current()
		v.bindContexts(c)
		theme.BindWindowTheme(c, st.DarkSig())
		p := theme.For(false)
		v.renderMessageAttachments(p, msg.Attachments, false)
	}, 700, 300)
	t.Cleanup(tt.Close)
	tt.Frame()

	if err := tt.Click("first.png"); err != nil {
		t.Fatalf("click first.png: %v (texts=%v)", err, tt.Texts())
	}
	if len(openedGallery) != 2 {
		t.Fatalf("expected 2 gallery items, got %d", len(openedGallery))
	}
	if !bytes.Equal(openedGallery[0].Bytes, bytesA) {
		t.Fatalf("expected slot 0 to carry att-A bytes")
	}
	if len(openedGallery[1].Bytes) != 0 {
		t.Fatalf("slot 1 (uncached att-B) was corrupted with bytes of len %d!", len(openedGallery[1].Bytes))
	}
}

// [CHAT-P1-06 / CHAT-P1-07] submitComposer guards double-send, cleans optimistic bubble + restores
// draft on synchronous failed command, sendQueuedCommand never resurrects cancelled command,
// and AttachFiles enforces 20MB limit & directory rejection.
func TestSubmitComposerGuardsAndSyncFailureAndAttachFilesLimit(t *testing.T) {
	t.Run("Double-send guard and synchronous cmd.State==failed cleans ghost bubble and restores draft", func(t *testing.T) {
		var sendCalls atomic.Int32
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			if r.Method == http.MethodPost && r.URL.Path == "/api/v1/commands" {
				sendCalls.Add(1)
				var p api.CommandPayload
				_ = json.NewDecoder(r.Body).Decode(&p)
				_ = json.NewEncoder(w).Encode(api.Command{
					ID:        p.ID,
					AgentID:   p.AgentID,
					SessionID: p.SessionID,
					State:     "failed",
					Error:     "backend rejected command",
					Text:      p.Text,
				})
				return
			}
			http.NotFound(w, r)
		}))
		defer srv.Close()

		st, sess := makeSeededStore()
		cl := api.NewClientWithHTTP(srv.URL, "tok", srv.Client())
		v := New(st, cl, Callbacks{})
		st.Update(func(s *state.State) {
			s.Composer.Input = "重要指令不能丢"
		})
		v.inputSig.Set("重要指令不能丢")

		if ok := v.submitComposer(false); !ok {
			t.Fatalf("expected first submitComposer to be accepted")
		}
		// Immediate second submit while Sending==true must be rejected!
		if ok := v.submitComposer(false); ok {
			t.Fatalf("expected second submitComposer while Sending==true to return false")
		}

		deadline := time.Now().Add(2 * time.Second)
		for time.Now().Before(deadline) {
			var sending bool
			var input string
			st.Read(func(s *state.State) {
				sending = s.Composer.Sending
				input = s.Composer.Input
			})
			if !sending && input == "重要指令不能丢" {
				break
			}
			time.Sleep(15 * time.Millisecond)
		}

		if sendCalls.Load() != 1 {
			t.Fatalf("expected exactly 1 SendMessage RPC, got %d", sendCalls.Load())
		}
		st.Read(func(s *state.State) {
			if s.Composer.Input != "重要指令不能丢" {
				t.Fatalf("expected draft restored after sync failed command, got %q", s.Composer.Input)
			}
			for _, m := range s.Messages[sess.Key()] {
				if strings.HasPrefix(m.ID, "optimistic-") {
					t.Fatalf("ghost optimistic bubble remained after sync cmd.State==failed: %+v", m)
				}
			}
		})
	})

	t.Run("sendQueuedCommand does not resurrect cancelled command on fallback failure", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			switch {
			case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/send"):
				http.NotFound(w, r) // force legacy Cancel + SendMessage fallback path
			case r.Method == http.MethodDelete && strings.HasPrefix(r.URL.Path, "/api/v1/commands/"):
				_ = json.NewEncoder(w).Encode(map[string]any{"ok": true})
			case r.Method == http.MethodPost && r.URL.Path == "/api/v1/commands":
				http.Error(w, "send failed", http.StatusInternalServerError)
			default:
				http.NotFound(w, r)
			}
		}))
		defer srv.Close()

		st, sess := makeSeededStore()
		cl := api.NewClientWithHTTP(srv.URL, "tok", srv.Client())
		v := New(st, cl, Callbacks{})
		qCmd := api.Command{
			ID:        "cmd-q-1",
			AgentID:   sess.AgentID,
			SessionID: sess.ID,
			State:     "queued",
			Text:      "排队中的指令",
		}
		st.UpsertCommand(qCmd)

		snap := v.snapshot()
		v.sendQueuedCommand(&snap, qCmd)

		deadline := time.Now().Add(2 * time.Second)
		for time.Now().Before(deadline) {
			var input string
			st.Read(func(s *state.State) { input = s.Composer.Input })
			if strings.Contains(input, "排队中的指令") {
				break
			}
			time.Sleep(15 * time.Millisecond)
		}
		st.Read(func(s *state.State) {
			if _, exists := s.Commands[qCmd.ID]; exists {
				t.Fatalf("cancelled queued command was resurrected into st.Commands!")
			}
			if !strings.Contains(s.Composer.Input, "排队中的指令") {
				t.Fatalf("expected cancelled queued command text restored to composer, got %q", s.Composer.Input)
			}
		})
	})

	t.Run("AttachFiles enforces 20MB cap and rejects directories", func(t *testing.T) {
		st, _ := makeSeededStore()
		v := New(st, nil, Callbacks{})
		dir := t.TempDir()

		bigPath := filepath.Join(dir, "oversized.bin")
		f, err := os.Create(bigPath)
		if err != nil {
			t.Fatal(err)
		}
		if err := f.Truncate(21 << 20); err != nil {
			_ = f.Close()
			t.Fatal(err)
		}
		_ = f.Close()

		okPath := filepath.Join(dir, "small.txt")
		if err := os.WriteFile(okPath, []byte("ok"), 0o644); err != nil {
			t.Fatal(err)
		}

		v.AttachFiles([]string{dir, bigPath, okPath})

		var attCount int
		var hasSizeErr bool
		st.Read(func(s *state.State) {
			attCount = len(s.Composer.Attachments)
			for _, toast := range s.Toasts {
				if (toast.Kind == state.ToastError || toast.Kind == state.ToastWarning) &&
					(strings.Contains(toast.Message, "20") || strings.Contains(toast.Message, "超") || strings.Contains(toast.Message, "大")) {
					hasSizeErr = true
				}
			}
		})
		if attCount != 1 {
			t.Fatalf("expected only small.txt staged (dir & 21MB rejected), got %d attachments", attCount)
		}
		if !hasSizeErr {
			t.Fatalf("expected error toast for >20MB file")
		}
	})
}

// [CHAT-P1-09] Draft shelf sync surfaces errors and preserves merged local+remote drafts on 409 retry failure.
func TestDraftShelfSyncErrorAnd409PreservesLocalDrafts(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodPut && r.URL.Path == "/api/v1/draft-shelf":
			w.WriteHeader(http.StatusConflict)
			_ = json.NewEncoder(w).Encode(map[string]any{"detail": "revision conflict"})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/draft-shelf":
			_ = json.NewEncoder(w).Encode(api.DraftShelf{
				Revision: 5,
				Entries: []api.DraftShelfEntry{
					{
						ID:      "remote-draft-1",
						SavedAt: "2026-12-29T08:00:00Z",
						Draft:   api.DraftState{Text: "远端已有草稿"},
					},
				},
			})
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	st, _ := makeSeededStore()
	cl := api.NewClientWithHTTP(srv.URL, "tok", srv.Client())
	v := New(st, cl, Callbacks{})

	st.Update(func(s *state.State) {
		s.Drafts.ClickStashOrToggleWithRefs("proj-1", "测试会话", "本地新暂存草稿", nil, []state.ComposerSessionRef{
			{Key: "ag-1::ref-9", ID: "ref-9", AgentID: "ag-1", Title: "引用会话"},
		})
	})

	v.syncDraftShelfOpAsync("proj-1", "stash", "")

	deadline := time.Now().Add(2 * time.Second)
	var texts []string
	var errToast bool
	for time.Now().Before(deadline) {
		texts = nil
		errToast = false
		st.Read(func(s *state.State) {
			for _, item := range s.Drafts.List("proj-1") {
				texts = append(texts, item.Text)
			}
			for _, toast := range s.Toasts {
				if toast.Kind == state.ToastError || toast.Kind == state.ToastWarning {
					errToast = true
				}
			}
		})
		if errToast && len(texts) >= 2 {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	if !errToast {
		t.Fatalf("expected error/warning toast when 409 retry fails")
	}
	joined := strings.Join(texts, "|")
	if !strings.Contains(joined, "本地新暂存草稿") || !strings.Contains(joined, "远端已有草稿") {
		t.Fatalf("409 retry failure must preserve BOTH local and remote drafts, got %v", texts)
	}
}

// [CHAT-P1-10 / CHAT-P1-11 / CHAT-P1-12] Config rollback on RPC failure, direct SQL/Runbook send
// preserving user composer draft, and Codex UserInputCard invalidating stale SubmissionID on edit/4xx.
func TestConfigSwitchRollbackDirectSendAndUserInputCardRetry(t *testing.T) {
	t.Run("Model, effort, and rename roll back on RPC failure without fake success toast", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			http.Error(w, `{"detail":"rpc failure"}`, http.StatusInternalServerError)
		}))
		defer srv.Close()

		st, sess := makeSeededStore()
		st.SetSessionModels(
			[]api.ModelChoice{
				{Provider: "openai", Model: "gpt-5", Label: "GPT-5"},
				{Provider: "openai", Model: "gpt-5-mini", Label: "GPT-5 Mini"},
			},
			&api.SessionModelBinding{
				Provider:         "openai",
				Model:            "gpt-5",
				ReasoningEffort:  "medium",
				SupportedEfforts: []string{"low", "medium", "high"},
			},
		)
		cl := api.NewClientWithHTTP(srv.URL, "tok", srv.Client())
		v := New(st, cl, Callbacks{})
		snap := v.snapshot()

		// 1. Model switch fails -> rolls back to gpt-5
		v.selectModelGroup(snap, snap.Composer.ModelGroups[1])
		// 2. Effort switch fails -> rolls back to medium
		v.selectEffort(snap, "high")
		// 3. Rename fails -> rolls back to original title
		origTitle := sess.Title
		v.commitRename(snap, "新名字失败")

		deadline := time.Now().Add(2 * time.Second)
		for time.Now().Before(deadline) {
			var errCount int
			st.Read(func(s *state.State) {
				for _, toast := range s.Toasts {
					if toast.Kind == state.ToastError {
						errCount++
					}
				}
			})
			if errCount >= 3 {
				break
			}
			time.Sleep(15 * time.Millisecond)
		}

		st.Read(func(s *state.State) {
			if s.Composer.SelectedModel != "gpt-5" {
				t.Fatalf("expected SelectedModel rolled back to gpt-5, got %q", s.Composer.SelectedModel)
			}
			if s.Composer.SelectedEffort != "medium" {
				t.Fatalf("expected SelectedEffort rolled back to medium, got %q", s.Composer.SelectedEffort)
			}
			if s.Sessions[sess.Key()].Title != origTitle {
				t.Fatalf("expected session title rolled back to %q, got %q", origTitle, s.Sessions[sess.Key()].Title)
			}
			for _, toast := range s.Toasts {
				if toast.Kind == state.ToastSuccess {
					t.Fatalf("unexpected fake success toast on failed config RPC: %+v", toast)
				}
			}
		})
	})

	t.Run("submitDirectText preserves user draft/attachments/sessionRefs and queues when busy", func(t *testing.T) {
		var (
			mu          sync.Mutex
			sentPayload *api.CommandPayload
		)
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			if r.Method == http.MethodPost && r.URL.Path == "/api/v1/commands" {
				var p api.CommandPayload
				_ = json.NewDecoder(r.Body).Decode(&p)
				mu.Lock()
				sentPayload = &p
				mu.Unlock()
				_ = json.NewEncoder(w).Encode(api.Command{
					ID:        p.ID,
					AgentID:   p.AgentID,
					SessionID: p.SessionID,
					Action:    p.Action,
					State:     "queued",
					Text:      p.Text,
				})
				return
			}
			http.NotFound(w, r)
		}))
		defer srv.Close()

		st, sess := makeSeededStore()
		st.Update(func(s *state.State) {
			cur := s.Sessions[sess.Key()]
			cur.Status = "running" // busy session -> must queue!
			s.Sessions[sess.Key()] = cur
			s.Composer.Input = "我写了一半的草稿"
			s.Composer.Attachments = []state.ComposerAttachment{
				{Key: "att-1", Attachment: api.Attachment{ID: "srv-1", Name: "secret.csv"}},
			}
			s.Composer.SessionRefs = []state.ComposerSessionRef{
				{Key: "ag-1::ref-1", ID: "ref-1", AgentID: "ag-1", Title: "引用"},
			}
		})
		cl := api.NewClientWithHTTP(srv.URL, "tok", srv.Client())
		v := New(st, cl, Callbacks{})
		v.inputSig.Set("我写了一半的草稿")

		v.submitDirectText("SQL 执行成功：影响 3 行")
		deadline := time.Now().Add(2 * time.Second)
		for time.Now().Before(deadline) {
			mu.Lock()
			got := sentPayload
			mu.Unlock()
			if got != nil {
				break
			}
			time.Sleep(15 * time.Millisecond)
		}

		mu.Lock()
		got := sentPayload
		mu.Unlock()
		if got == nil {
			t.Fatalf("expected submitDirectText to dispatch command")
		}
		if got.Action != "enqueue" {
			t.Fatalf("expected enqueue action when session is running, got %q", got.Action)
		}
		if got.Text != "SQL 执行成功：影响 3 行" || len(got.AttachmentIDs) != 0 {
			t.Fatalf("submitDirectText leaked attachments or wrong text: %+v", got)
		}
		st.Read(func(s *state.State) {
			if s.Composer.Input != "我写了一半的草稿" || len(s.Composer.Attachments) != 1 || len(s.Composer.SessionRefs) != 1 {
				t.Fatalf("submitDirectText clobbered composer draft/attachments/refs: %+v", s.Composer)
			}
		})
	})

	t.Run("Codex UserInputCard invalidates stale SubmissionID on edit and sends new answers on retry", func(t *testing.T) {
		ui.TakeTurn(t)
		var (
			mu            sync.Mutex
			submissions   []map[string]api.UserInputAnswer
			submissionIDs []string
			failFirst     = true
		)
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			if r.Method == http.MethodPost && strings.Contains(r.URL.Path, "/user-input") {
				var body struct {
					ID      string                         `json:"id"`
					Answers map[string]api.UserInputAnswer `json:"answers"`
				}
				_ = json.NewDecoder(r.Body).Decode(&body)
				mu.Lock()
				submissions = append(submissions, body.Answers)
				submissionIDs = append(submissionIDs, body.ID)
				doFail := failFirst
				failFirst = false
				mu.Unlock()
				if doFail {
					http.Error(w, `{"detail":"temporary 503"}`, http.StatusServiceUnavailable)
					return
				}
				_ = json.NewEncoder(w).Encode(map[string]any{"accepted": true})
				return
			}
			http.NotFound(w, r)
		}))
		defer srv.Close()

		st, sess := makeSeededStore()
		ap := api.Approval{
			ID:        "ap-ui-1",
			AgentID:   sess.AgentID,
			SessionID: sess.ID,
			Title:     "需要输入",
			State:     "pending",
			Data: map[string]any{
				"method": "item/tool/requestUserInput",
				"questions": []any{
					map[string]any{
						"id":       "q1",
						"question": "选择部署环境",
						"options": []any{
							map[string]any{"label": "Staging", "description": "预发环境"},
							map[string]any{"label": "Production", "description": "生产环境"},
						},
					},
				},
			},
		}
		st.Update(func(s *state.State) {
			s.Approvals[ap.ID] = ap
		})
		cl := api.NewClientWithHTTP(srv.URL, "tok", srv.Client())
		v := New(st, cl, Callbacks{})

		tt := ui.NewTester(func() {
			c := ui.Current()
			v.bindContexts(c)
			theme.BindWindowTheme(c, st.DarkSig())
			ui.Dynamic(func() {
				v.streamRev.Track()
				p := theme.For(false)
				snap := v.snapshotPtr()
				v.renderSyncUserInputCard(p, snap, ap)
			})
		}, 700, 420)
		t.Cleanup(tt.Close)
		tt.Frame()

		// 1. Choose "Staging" and submit -> server returns 503.
		if err := tt.Click("Staging"); err != nil {
			t.Fatalf("click Staging: %v", err)
		}
		tt.Frame()
		if err := tt.Click("发送回答"); err != nil {
			t.Fatalf("click 发送回答 #1: %v", err)
		}
		deadline := time.Now().Add(2 * time.Second)
		for time.Now().Before(deadline) {
			tt.Frame()
			v.metaMu.Lock()
			cs := v.syncUserInputForms[ap.ID]
			busy := cs != nil && cs.Busy
			errTxt := ""
			if cs != nil {
				errTxt = cs.Error
			}
			v.metaMu.Unlock()
			if !busy && errTxt != "" {
				break
			}
			time.Sleep(15 * time.Millisecond)
		}

		// 2. Switch answer to "Production" and submit retry -> MUST send "Production" with fresh SubmissionID!
		if err := tt.Click("Production"); err != nil {
			t.Fatalf("click Production: %v", err)
		}
		tt.Frame()
		if err := tt.Click("发送回答"); err != nil {
			t.Fatalf("click 发送回答 #2: %v", err)
		}
		deadline = time.Now().Add(2 * time.Second)
		for time.Now().Before(deadline) {
			tt.Frame()
			mu.Lock()
			n := len(submissions)
			mu.Unlock()
			if n >= 2 {
				break
			}
			time.Sleep(15 * time.Millisecond)
		}

		mu.Lock()
		gotSubs := submissions
		gotIDs := submissionIDs
		mu.Unlock()
		if len(gotSubs) != 2 {
			t.Fatalf("expected 2 submission attempts, got %d", len(gotSubs))
		}
		if len(gotSubs[0]["q1"].Answers) != 1 || gotSubs[0]["q1"].Answers[0] != "Staging" {
			t.Fatalf("expected first submission Staging, got %+v", gotSubs[0])
		}
		if len(gotSubs[1]["q1"].Answers) != 1 || gotSubs[1]["q1"].Answers[0] != "Production" {
			t.Fatalf("expected retry submission to send NEW answer Production (not stale Staging!), got %+v", gotSubs[1])
		}
		if gotIDs[0] == gotIDs[1] {
			t.Fatalf("expected new SubmissionID after changing answer, both were %q", gotIDs[0])
		}
	})
}
