package gitlabci

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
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

	"astrorder.dev/app-server/internal/pluginhost"
	"astrorder.dev/app-server/internal/store"
	"astrorder.dev/app-server/internal/targetfs"
)

type recordedNotification struct {
	SessionKey string
	Text       string
}

type mockSessionNotifier struct {
	mu    sync.Mutex
	items []recordedNotification
	ch    chan recordedNotification
	err   error
}

func newMockSessionNotifier() *mockSessionNotifier {
	return &mockSessionNotifier{
		ch: make(chan recordedNotification, 16),
	}
}

func (n *mockSessionNotifier) Send(_ context.Context, sessionKey, text string) error {
	rec := recordedNotification{SessionKey: sessionKey, Text: text}
	n.mu.Lock()
	n.items = append(n.items, rec)
	err := n.err
	n.mu.Unlock()
	select {
	case n.ch <- rec:
	default:
	}
	return err
}

func (n *mockSessionNotifier) waitForOne(t *testing.T, timeout time.Duration) recordedNotification {
	t.Helper()
	select {
	case rec := <-n.ch:
		return rec
	case <-time.After(timeout):
		t.Fatalf("timed out waiting for session notification after %s", timeout)
		return recordedNotification{}
	}
}

func (n *mockSessionNotifier) count() int {
	n.mu.Lock()
	defer n.mu.Unlock()
	return len(n.items)
}

func setupWatchTestService(t *testing.T, handler http.HandlerFunc) (*Service, *store.Store, string, *mockSessionNotifier, func()) {
	t.Helper()
	glServer := httptest.NewServer(handler)
	tmp := t.TempDir()
	st, err := store.Open(filepath.Join(tmp, "app.db"))
	if err != nil {
		glServer.Close()
		t.Fatal(err)
	}

	repoWS := filepath.Join(tmp, "opscore")
	if err := os.MkdirAll(filepath.Join(repoWS, ".git", "refs", "heads"), 0o755); err != nil {
		st.Close()
		glServer.Close()
		t.Fatal(err)
	}
	gitConfig := "[core]\n\trepositoryformatversion = 0\n[remote \"origin\"]\n\turl = " + glServer.URL + "/ops/opscore.git\n"
	if err := os.WriteFile(filepath.Join(repoWS, ".git", "config"), []byte(gitConfig), 0o644); err != nil {
		st.Close()
		glServer.Close()
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repoWS, ".git", "HEAD"), []byte("ref: refs/heads/master\n"), 0o644); err != nil {
		st.Close()
		glServer.Close()
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repoWS, ".git", "refs", "heads", "master"), []byte("abcdef1234567890\n"), 0o644); err != nil {
		st.Close()
		glServer.Close()
		t.Fatal(err)
	}

	resolver := targetfs.NewResolver(targetfs.ResolverOptions{
		Store:            st,
		DefaultWorkspace: repoWS,
		AllowTempDirs:    true,
		AllowedRoots:     []string{tmp},
	})
	notifier := newMockSessionNotifier()
	svc := NewService(Options{
		Store:           st,
		Authorizer:      allowBrowserAuth{},
		Resolver:        resolver,
		HTTPClient:      glServer.Client(),
		SessionNotifier: notifier,
	})
	svc.watcher.mu.Lock()
	svc.watcher.pollInterval = 20 * time.Millisecond
	svc.watcher.maxDuration = 5 * time.Second
	svc.watcher.mu.Unlock()

	if _, err := svc.registry.Create(context.Background(), CreateInstanceRequest{
		Name:      "Self-Hosted GitLab",
		BaseURL:   glServer.URL,
		Token:     "glpat-watch-test-token",
		IsDefault: true,
	}); err != nil {
		_ = svc.Close(context.Background())
		st.Close()
		glServer.Close()
		t.Fatal(err)
	}

	cleanup := func() {
		closeCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = svc.Close(closeCtx)
		st.Close()
		glServer.Close()
	}
	return svc, st, repoWS, notifier, cleanup
}

func waitUntilWatchState(t *testing.T, svc *Service, watchID, wantState string, timeout time.Duration) PipelineWatch {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if w, ok := svc.watcher.Get(watchID); ok && w.State == wantState {
			return *w
		}
		time.Sleep(15 * time.Millisecond)
	}
	w, ok := svc.watcher.Get(watchID)
	t.Fatalf("watch %s did not reach state %q (present=%v got=%+v)", watchID, wantState, ok, w)
	return PipelineWatch{}
}

func TestPipelineWatchSuccessAndNotifyOnSuccessFlag(t *testing.T) {
	var p501Polls, p502Polls atomic.Int32
	svc, _, repoWS, notifier, cleanup := setupWatchTestService(t, func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.EscapedPath(), "/pipelines/501"):
			n := p501Polls.Add(1)
			status := "running"
			dur := 15
			if n >= 3 {
				status = "success"
				dur = 72
			}
			fmt.Fprintf(w, `{"id":501,"status":%q,"ref":"master","sha":"abcdef1234567890","web_url":"http://gitlab.test/ops/opscore/-/pipelines/501","duration":%d}`, status, dur)
		case strings.HasSuffix(r.URL.EscapedPath(), "/pipelines/502"):
			n := p502Polls.Add(1)
			status := "pending"
			if n >= 3 {
				status = "success"
			}
			fmt.Fprintf(w, `{"id":502,"status":%q,"ref":"master","sha":"abcdef1234567890","web_url":"http://gitlab.test/ops/opscore/-/pipelines/502","duration":30}`, status)
		case strings.HasSuffix(r.URL.EscapedPath(), "/repository/commits/abcdef1234567890"):
			_, _ = w.Write([]byte(`{"id":"abcdef1234567890","title":"feat: auto watch wakeup","message":"feat: auto watch wakeup","author_name":"Lu Wei"}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	})
	defer cleanup()

	// 1. notify_on_success=true -> wakes target session with structured Markdown summary.
	tTrue := true
	started, err := svc.StartWatch(context.Background(), WatchPipelineRequest{
		Workspace:       repoWS,
		PipelineID:      501,
		AgentID:         "agent-go",
		SessionID:       "sess-1",
		NotifyOnSuccess: &tTrue,
	})
	if err != nil {
		t.Fatalf("StartWatch #501 failed: %v", err)
	}
	if started.Reused || started.Watch.State != WatchStateWatching {
		t.Fatalf("unexpected start resp: %+v", started)
	}

	rec := notifier.waitForOne(t, 2*time.Second)
	if rec.SessionKey != "agent-go::sess-1" {
		t.Fatalf("expected session key agent-go::sess-1, got %q", rec.SessionKey)
	}
	for _, want := range []string{"Pipeline #501", "feat: auto watch wakeup", "1m 12s", "http://gitlab.test/ops/opscore/-/pipelines/501"} {
		if !strings.Contains(rec.Text, want) {
			t.Fatalf("expected notification to contain %q, got:\n%s", want, rec.Text)
		}
	}

	completed := waitUntilWatchState(t, svc, started.Watch.ID, WatchStateCompleted, 2*time.Second)
	if !completed.Notified || completed.PipelineStatus != "success" {
		t.Fatalf("expected completed+notified watch, got %+v", completed)
	}
	pollsAtCompletion := p501Polls.Load()
	time.Sleep(80 * time.Millisecond)
	if p501Polls.Load() != pollsAtCompletion {
		t.Fatalf("watch continued polling after terminal state: before=%d after=%d", pollsAtCompletion, p501Polls.Load())
	}

	// Recent completed watch remains visible in ListWatches.recent and with include_completed=true.
	listed := svc.ListWatches(WatchFilter{Workspace: repoWS, SessionID: "sess-1"})
	if len(listed.Items) != 0 || len(listed.Recent) != 1 || listed.Recent[0].ID != started.Watch.ID {
		t.Fatalf("expected 0 active and 1 recent completed watch, got %+v", listed)
	}

	// 2. notify_on_success=false -> completes cleanly WITHOUT notifying session.
	tFalse := false
	started2, err := svc.StartWatch(context.Background(), WatchPipelineRequest{
		Workspace:       repoWS,
		PipelineID:      502,
		AgentID:         "agent-go",
		SessionID:       "sess-1",
		NotifyOnSuccess: &tFalse,
	})
	if err != nil {
		t.Fatalf("StartWatch #502 failed: %v", err)
	}
	completed2 := waitUntilWatchState(t, svc, started2.Watch.ID, WatchStateCompleted, 2*time.Second)
	if completed2.Notified {
		t.Fatalf("expected Notified=false when notify_on_success=false, got %+v", completed2)
	}
	if notifier.count() != 1 {
		t.Fatalf("expected exactly 1 total notification, got %d", notifier.count())
	}
}

func TestPipelineWatchFailedAutoFetchLogsAndScrubbing(t *testing.T) {
	var polls atomic.Int32
	var traceRequests sync.Map

	// Build a 120-line log with ANSI codes, section markers, secret tokens, and triple backticks.
	var bigLog strings.Builder
	bigLog.WriteString("section_start:1700000000:step_script\n")
	for i := 1; i <= 115; i++ {
		fmt.Fprintf(&bigLog, "step line %03d ok\n", i)
	}
	bigLog.WriteString("\x1b[31mERROR: auth failed with glpat-SuperSecretToken123456\x1b[0m\n")
	bigLog.WriteString("clone https://oauth2:mysecretpassword99@gitlab.internal/ops/opscore.git\n")
	bigLog.WriteString("PRIVATE-TOKEN: topsecretvalue987654\n")
	bigLog.WriteString("```broken-fence\n")
	bigLog.WriteString("FAIL: TestCriticalHandler assertion mismatch\n")
	bigLog.WriteString("section_end:1700000099:step_script\n")
	rawTrace := bigLog.String()

	svc, _, repoWS, notifier, cleanup := setupWatchTestService(t, func(w http.ResponseWriter, r *http.Request) {
		p := r.URL.EscapedPath()
		switch {
		case strings.HasSuffix(p, "/pipelines/610"):
			n := polls.Add(1)
			status := "running"
			if n >= 2 {
				status = "failed"
			}
			fmt.Fprintf(w, `{"id":610,"status":%q,"ref":"master","sha":"abcdef1234567890","web_url":"http://gitlab.test/ops/opscore/-/pipelines/610","duration":48}`, status)
		case strings.HasSuffix(p, "/pipelines/610/jobs"):
			// 4 failed non-bridge jobs + 1 succeeded + 1 failed bridge -> should cap at 3 failed non-bridge jobs.
			_, _ = w.Write([]byte(`[
				{"id":901,"name":"lint","stage":"lint","status":"success","duration":10,"commit":{"title":"fix: refactor router"}},
				{"id":902,"name":"unit-api","stage":"test","status":"failed","failure_reason":"script_failure","duration":19},
				{"id":903,"name":"unit-store","stage":"test","status":"failed","failure_reason":"script_failure","duration":22},
				{"id":904,"name":"build-web","stage":"build","status":"failed","failure_reason":"script_failure","duration":15},
				{"id":905,"name":"extra-4th-fail","stage":"build","status":"failed","failure_reason":"script_failure","duration":11}
			]`))
		case strings.HasSuffix(p, "/pipelines/610/bridges"):
			_, _ = w.Write([]byte(`[{"id":999,"name":"downstream-bridge","stage":"deploy","status":"failed"}]`))
		case strings.HasSuffix(p, "/jobs/902/trace"):
			traceRequests.Store(int64(902), true)
			_, _ = w.Write([]byte(rawTrace))
		case strings.HasSuffix(p, "/jobs/903/trace"):
			traceRequests.Store(int64(903), true)
			_, _ = w.Write([]byte("FAIL: store lock contention\n"))
		case strings.HasSuffix(p, "/jobs/904/trace"):
			traceRequests.Store(int64(904), true)
			_, _ = w.Write([]byte("FAIL: tsc exited with code 2\n"))
		case strings.HasSuffix(p, "/jobs/905/trace"):
			traceRequests.Store(int64(905), true)
			_, _ = w.Write([]byte("should not be fetched (4th failed job)\n"))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	})
	defer cleanup()

	started, err := svc.StartWatch(context.Background(), WatchPipelineRequest{
		Workspace:  repoWS,
		PipelineID: 610,
		AgentID:    "agent-go",
		SessionID:  "sess-debug",
	})
	if err != nil {
		t.Fatalf("StartWatch #610 failed: %v", err)
	}

	rec := notifier.waitForOne(t, 2*time.Second)
	if rec.SessionKey != "agent-go::sess-debug" {
		t.Fatalf("unexpected session key: %q", rec.SessionKey)
	}

	// Verify 3 failed jobs included, 4th excluded, tail capped to last 80 lines, secrets & ANSI scrubbed.
	for _, want := range []string{
		"Pipeline #610",
		"fix: refactor router",
		"unit-api",
		"unit-store",
		"build-web",
		"FAIL: TestCriticalHandler assertion mismatch",
		"FAIL: store lock contention",
		"FAIL: tsc exited with code 2",
		"[REDACTED_GITLAB_TOKEN]",
		"[REDACTED]",
	} {
		if !strings.Contains(rec.Text, want) {
			t.Fatalf("expected failed report to contain %q, got:\n%s", want, rec.Text)
		}
	}
	for _, forbidden := range []string{
		"glpat-SuperSecretToken123456",
		"mysecretpassword99",
		"topsecretvalue987654",
		"extra-4th-fail",
		"step line 001 ok", // trimmed by 80-line tail limit
		"\x1b[",
		"section_start:",
		"```broken-fence",
	} {
		if strings.Contains(rec.Text, forbidden) {
			t.Fatalf("failed report leaked forbidden content %q:\n%s", forbidden, rec.Text)
		}
	}
	if _, fetched4th := traceRequests.Load(int64(905)); fetched4th {
		t.Fatal("expected at most 3 failed job traces fetched, but 4th job #905 was fetched")
	}

	doneWatch := waitUntilWatchState(t, svc, started.Watch.ID, WatchStateCompleted, 2*time.Second)
	if doneWatch.FailedJobCount != 3 || !doneWatch.Notified {
		t.Fatalf("unexpected completed failed watch: %+v", doneWatch)
	}

	// Verify auto_fetch_failed_logs=false notifies failure WITHOUT fetching job traces.
	traceRequests.Range(func(k, _ any) bool { traceRequests.Delete(k); return true })
	fFalse := false
	startedNoLogs, err := svc.StartWatch(context.Background(), WatchPipelineRequest{
		Workspace:           repoWS,
		PipelineID:          610,
		AgentID:             "agent-go",
		SessionID:           "sess-nologs",
		AutoFetchFailedLogs: &fFalse,
	})
	if err != nil {
		t.Fatalf("StartWatch #610 (no logs) failed: %v", err)
	}
	if startedNoLogs.Watch.State != WatchStateCompleted || !startedNoLogs.Watch.Notified {
		t.Fatalf("expected immediate completion + notification, got %+v", startedNoLogs.Watch)
	}
	recNoLogs := notifier.waitForOne(t, 2*time.Second)
	if !strings.Contains(recNoLogs.Text, "job_log --param job_id=902") || strings.Contains(recNoLogs.Text, "FAIL: TestCriticalHandler") {
		t.Fatalf("expected hint without fetched trace when auto_fetch_failed_logs=false, got:\n%s", recNoLogs.Text)
	}
	var fetchedAny bool
	traceRequests.Range(func(_, _ any) bool { fetchedAny = true; return false })
	if fetchedAny {
		t.Fatal("expected 0 job trace requests when auto_fetch_failed_logs=false")
	}
}

func TestPipelineWatchDedupeConcurrencyLimitCancelAndHTTP(t *testing.T) {
	svc, st, repoWS, notifier, cleanup := setupWatchTestService(t, func(w http.ResponseWriter, r *http.Request) {
		p := r.URL.EscapedPath()
		switch {
		case strings.HasSuffix(p, "/projects/ops%2Fopscore/pipelines"):
			_, _ = w.Write([]byte(`[
				{"id":701,"status":"running","ref":"master","sha":"abcdef1234567890","web_url":"http://gitlab.test/ops/opscore/-/pipelines/701"},
				{"id":700,"status":"success","ref":"master","sha":"1111111122222222","web_url":"http://gitlab.test/ops/opscore/-/pipelines/700"}
			]`))
		case strings.HasSuffix(p, "/pipelines/701"):
			_, _ = w.Write([]byte(`{"id":701,"status":"running","ref":"master","sha":"abcdef1234567890","web_url":"http://gitlab.test/ops/opscore/-/pipelines/701"}`))
		case strings.HasSuffix(p, "/pipelines/702"):
			_, _ = w.Write([]byte(`{"id":702,"status":"pending","ref":"master","sha":"abcdef1234567890","web_url":"http://gitlab.test/ops/opscore/-/pipelines/702"}`))
		case strings.HasSuffix(p, "/pipelines/703"):
			_, _ = w.Write([]byte(`{"id":703,"status":"canceled","ref":"master","sha":"abcdef1234567890","web_url":"http://gitlab.test/ops/opscore/-/pipelines/703"}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	})
	defer cleanup()

	// Seed a session in store to test session_id -> agent_id resolution when agent_id is omitted.
	if _, err := st.UpsertAgent(context.Background(), map[string]any{"id": "agent-store", "name": "Store Agent", "kind": "codex", "status": "idle"}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.UpsertSession(context.Background(), map[string]any{
		"agent_id":   "agent-store",
		"id":         "sess-store-1",
		"title":      "Test Session",
		"status":     "idle",
		"workspace":  repoWS,
		"updated_at": time.Now().UTC().Format(time.RFC3339),
	}); err != nil {
		t.Fatal(err)
	}

	svc.watcher.mu.Lock()
	svc.watcher.maxConcurrent = 2
	svc.watcher.mu.Unlock()

	// Verify Matches() covers all watch HTTP routes.
	for _, tc := range []struct {
		method string
		path   string
		want   bool
	}{
		{http.MethodPost, BasePath + "/watch", true},
		{http.MethodGet, BasePath + "/watch", true},
		{http.MethodDelete, BasePath + "/watch", true},
		{http.MethodGet, BasePath + "/watch/glw_abc", true},
		{http.MethodDelete, BasePath + "/watch/glw_abc", true},
		{http.MethodPatch, BasePath + "/watch/glw_abc", false},
	} {
		if got := Matches(tc.method, tc.path); got != tc.want {
			t.Fatalf("Matches(%s, %s) = %v, want %v", tc.method, tc.path, got, tc.want)
		}
	}

	// 1. POST /api/v1/gitlab/watch without pipeline_id -> picks latest running #701 and resolves agent_id from store.
	body1, _ := json.Marshal(map[string]any{
		"workspace":  repoWS,
		"session_id": "sess-store-1",
	})
	w1 := httptest.NewRecorder()
	svc.ServeHTTP(w1, httptest.NewRequest(http.MethodPost, BasePath+"/watch", bytes.NewReader(body1)))
	if w1.Code != http.StatusCreated {
		t.Fatalf("POST /watch status=%d body=%s", w1.Code, w1.Body.String())
	}
	var start1 WatchStartResponse
	if err := json.Unmarshal(w1.Body.Bytes(), &start1); err != nil {
		t.Fatal(err)
	}
	if start1.Reused || start1.Watch.PipelineID != 701 || start1.Watch.SessionKey != "agent-store::sess-store-1" {
		t.Fatalf("unexpected start1: %+v", start1)
	}

	// 2. Duplicate POST for same workspace+pipeline+session -> dedupes and returns 200 reused=true!
	wDup := httptest.NewRecorder()
	svc.ServeHTTP(wDup, httptest.NewRequest(http.MethodPost, BasePath+"/watch", bytes.NewReader(body1)))
	if wDup.Code != http.StatusOK {
		t.Fatalf("duplicate POST /watch status=%d body=%s", wDup.Code, wDup.Body.String())
	}
	var startDup WatchStartResponse
	_ = json.Unmarshal(wDup.Body.Bytes(), &startDup)
	if !startDup.Reused || startDup.Watch.ID != start1.Watch.ID {
		t.Fatalf("expected deduped watch %s, got %+v", start1.Watch.ID, startDup)
	}

	// 3. Second distinct watch (#702) succeeds, third exceeds maxConcurrent=2 -> 409 Conflict.
	body2, _ := json.Marshal(map[string]any{
		"workspace":   repoWS,
		"pipeline_id": 702,
		"agent_id":    "agent-b",
		"session_id":  "sess-b",
	})
	w2 := httptest.NewRecorder()
	svc.ServeHTTP(w2, httptest.NewRequest(http.MethodPost, BasePath+"/watch", bytes.NewReader(body2)))
	if w2.Code != http.StatusCreated {
		t.Fatalf("POST #702 status=%d body=%s", w2.Code, w2.Body.String())
	}

	body3, _ := json.Marshal(map[string]any{
		"workspace":   repoWS,
		"pipeline_id": 701,
		"agent_id":    "agent-c",
		"session_id":  "sess-c",
	})
	w3 := httptest.NewRecorder()
	svc.ServeHTTP(w3, httptest.NewRequest(http.MethodPost, BasePath+"/watch", bytes.NewReader(body3)))
	if w3.Code != http.StatusConflict {
		t.Fatalf("expected 409 when maxConcurrent reached, got %d body=%s", w3.Code, w3.Body.String())
	}

	// 4. GET /api/v1/gitlab/watch?session_id=sess-store-1 filters cleanly.
	listW := httptest.NewRecorder()
	svc.ServeHTTP(listW, httptest.NewRequest(http.MethodGet, BasePath+"/watch?workspace="+url.QueryEscape(repoWS)+"&session_id=sess-store-1", nil))
	if listW.Code != http.StatusOK {
		t.Fatalf("GET /watch status=%d body=%s", listW.Code, listW.Body.String())
	}
	var listResp WatchListResponse
	_ = json.Unmarshal(listW.Body.Bytes(), &listResp)
	if len(listResp.Items) != 1 || listResp.Items[0].ID != start1.Watch.ID || listResp.ActiveCount != 2 {
		t.Fatalf("unexpected filtered watch list: %+v", listResp)
	}

	// 5. Status pill reflects watching=true for watched pipeline #701.
	pillW := httptest.NewRecorder()
	svc.ServeExtension(pillW, httptest.NewRequest(http.MethodGet, "/status-pill?workspace="+url.QueryEscape(repoWS)+"&session_id=sess-store-1", nil), "/status-pill")
	if pillW.Code != http.StatusOK {
		t.Fatalf("status-pill status=%d", pillW.Code)
	}
	var pill pluginhost.DeclarativePillPayload
	_ = json.Unmarshal(pillW.Body.Bytes(), &pill)
	if watching, _ := pill.PanelParams["watching"].(bool); !watching {
		t.Fatalf("expected status-pill panel_params.watching=true, got %+v", pill)
	}

	// 6. DELETE /api/v1/gitlab/watch/{id} cancels cleanly.
	delW := httptest.NewRecorder()
	svc.ServeHTTP(delW, httptest.NewRequest(http.MethodDelete, BasePath+"/watch/"+start1.Watch.ID, nil))
	if delW.Code != http.StatusOK {
		t.Fatalf("DELETE /watch/{id} status=%d body=%s", delW.Code, delW.Body.String())
	}

	// 7. DELETE by query cancels remaining watch #702.
	delQW := httptest.NewRecorder()
	svc.ServeHTTP(delQW, httptest.NewRequest(http.MethodDelete, BasePath+"/watch?workspace="+url.QueryEscape(repoWS)+"&pipeline_id=702&session_id=sess-b", nil))
	if delQW.Code != http.StatusOK {
		t.Fatalf("DELETE /watch?query status=%d body=%s", delQW.Code, delQW.Body.String())
	}

	// 8. Already-canceled pipeline (#703) completes immediately and notifies cleanly.
	bodyCanceled, _ := json.Marshal(map[string]any{
		"workspace":   repoWS,
		"pipeline_id": 703,
		"agent_id":    "agent-b",
		"session_id":  "sess-b",
	})
	wCan := httptest.NewRecorder()
	svc.ServeHTTP(wCan, httptest.NewRequest(http.MethodPost, BasePath+"/watch", bytes.NewReader(bodyCanceled)))
	if wCan.Code != http.StatusOK {
		t.Fatalf("POST already-canceled #703 status=%d body=%s", wCan.Code, wCan.Body.String())
	}
	var canResp WatchStartResponse
	_ = json.Unmarshal(wCan.Body.Bytes(), &canResp)
	if canResp.Watch.State != WatchStateCompleted || canResp.Watch.PipelineStatus != "canceled" || !canResp.Watch.Notified {
		t.Fatalf("expected immediate completion for canceled #703, got %+v", canResp.Watch)
	}
	rec := notifier.waitForOne(t, time.Second)
	if !strings.Contains(rec.Text, "已取消") {
		t.Fatalf("expected canceled notice, got %q", rec.Text)
	}
}

func TestPipelineWatchTimeoutAndPluginCapabilities(t *testing.T) {
	svc, _, repoWS, _, cleanup := setupWatchTestService(t, func(w http.ResponseWriter, r *http.Request) {
		p := r.URL.EscapedPath()
		switch {
		case strings.HasSuffix(p, "/projects/ops%2Fopscore/pipelines"):
			_, _ = w.Write([]byte(`[{"id":801,"status":"running","ref":"master","sha":"abcdef1234567890"}]`))
		case strings.HasSuffix(p, "/pipelines/801"):
			_, _ = w.Write([]byte(`{"id":801,"status":"running","ref":"master","sha":"abcdef1234567890"}`))
		case strings.HasSuffix(p, "/pipelines/802"):
			_, _ = w.Write([]byte(`{"id":802,"status":"running","ref":"master","sha":"abcdef1234567890"}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	})
	defer cleanup()

	// 1. Test plugin capabilities: watch_pipeline -> list_watches -> unwatch_pipeline.
	res, err := svc.InvokeCapability(context.Background(), "watch_pipeline", map[string]any{
		"workspace":         repoWS,
		"caller_agent_id":   "agent-cli",
		"caller_session_id": "sess-cli",
		"notify_on_success": "false",
	})
	if err != nil {
		t.Fatalf("InvokeCapability(watch_pipeline) failed: %v", err)
	}
	watchStart, ok := res.(*WatchStartResponse)
	if !ok || watchStart.Watch.PipelineID != 801 || watchStart.Watch.SessionKey != "agent-cli::sess-cli" || watchStart.Watch.NotifyOnSuccess {
		t.Fatalf("unexpected watch_pipeline result: %#v", res)
	}

	listRes, err := svc.InvokeCapability(context.Background(), "list_watches", map[string]any{
		"workspace":         repoWS,
		"caller_session_id": "sess-cli",
	})
	if err != nil {
		t.Fatalf("InvokeCapability(list_watches) failed: %v", err)
	}
	listed, ok := listRes.(WatchListResponse)
	if !ok || len(listed.Items) != 1 || listed.Items[0].ID != watchStart.Watch.ID {
		t.Fatalf("unexpected list_watches result: %#v", listRes)
	}

	unwatchRes, err := svc.InvokeCapability(context.Background(), "unwatch_pipeline", map[string]any{
		"watch_id": watchStart.Watch.ID,
	})
	if err != nil {
		t.Fatalf("InvokeCapability(unwatch_pipeline) failed: %v", err)
	}
	unwatchMap, _ := unwatchRes.(map[string]any)
	if okFlag, _ := unwatchMap["ok"].(bool); !okFlag {
		t.Fatalf("unexpected unwatch_pipeline result: %#v", unwatchRes)
	}

	// 2. Test maxDuration timeout stops watch cleanly.
	svc.watcher.mu.Lock()
	svc.watcher.maxDuration = 60 * time.Millisecond
	svc.watcher.mu.Unlock()

	startedTimeout, err := svc.StartWatch(context.Background(), WatchPipelineRequest{
		Workspace:  repoWS,
		PipelineID: 802,
		AgentID:    "agent-cli",
		SessionID:  "sess-timeout",
	})
	if err != nil {
		t.Fatalf("StartWatch timeout test failed: %v", err)
	}
	timedOut := waitUntilWatchState(t, svc, startedTimeout.Watch.ID, WatchStateTimedOut, 2*time.Second)
	if timedOut.LastError == "" {
		t.Fatalf("expected non-empty LastError on timed_out watch, got %+v", timedOut)
	}
}

func TestSetSessionNotifierFuncAndGracefulShutdown(t *testing.T) {
	var called atomic.Int32
	svc, _, repoWS, _, cleanup := setupWatchTestService(t, func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.EscapedPath(), "/pipelines/901"):
			_, _ = w.Write([]byte(`{"id":901,"status":"running","ref":"master","sha":"abcdef1234567890"}`))
		case strings.HasSuffix(r.URL.EscapedPath(), "/pipelines/902"):
			_, _ = w.Write([]byte(`{"id":902,"status":"success","ref":"master","sha":"abcdef1234567890"}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	})
	defer cleanup()

	svc.SetSessionNotifierFunc(func(_ context.Context, sessionKey, text string) error {
		if sessionKey == "a::s" && strings.Contains(text, "#902") {
			called.Add(1)
		}
		return nil
	})

	if _, err := svc.StartWatch(context.Background(), WatchPipelineRequest{
		Workspace:  repoWS,
		PipelineID: 902,
		AgentID:    "a",
		SessionID:  "s",
	}); err != nil {
		t.Fatalf("StartWatch #902 failed: %v", err)
	}
	if called.Load() != 1 {
		t.Fatalf("expected SetSessionNotifierFunc to be called once, got %d", called.Load())
	}

	// Start active watch then call Close(ctx) and ensure clean shutdown.
	active, err := svc.StartWatch(context.Background(), WatchPipelineRequest{
		Workspace:  repoWS,
		PipelineID: 901,
		AgentID:    "a",
		SessionID:  "s",
	})
	if err != nil {
		t.Fatalf("StartWatch #901 failed: %v", err)
	}
	closeCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if err := svc.Close(closeCtx); err != nil {
		t.Fatalf("Close failed: %v", err)
	}
	w, ok := svc.watcher.Get(active.Watch.ID)
	if !ok || w.State != WatchStateCanceled {
		t.Fatalf("expected watch canceled after Close, got ok=%v w=%+v", ok, w)
	}
}

func TestScrubAndTruncateJobTraceCredentialRedaction(t *testing.T) {
	raw := strings.Join([]string{
		`Header1: Authorization: Bearer eyJhbGciOiJIUzI1NiJ9.supersecret.sig`,
		`Header2: Authorization: Basic dXNlcjpwYXNz`,
		`Header3: Authorization: opaque_raw_secret_987654`,
		`Standalone: curl -H "Bearer eyJhbGciOiJIUzI1NiJ9.standaloneToken"`,
		`Quoted1: API_KEY="secret123456"`,
		`Quoted2: PASSWORD='secret123456'`,
		`JsonSecret: {"api_key": "jsonsecret999", "db_password": "pgpass777"}`,
		`Env1: POSTGRES_PASSWORD=secret123`,
		`Env2: OPENAI_API_KEY=sk-123456`,
		`Env3: GITLAB_ACCESS_TOKEN=xyz123456`,
		`Env4: PRIVATE-TOKEN: topsecretvalue987654`,
		`Pat: glpat-SuperSecretToken123456`,
		`Url: https://oauth2:mysecretpassword99@gitlab.internal/ops/opscore.git`,
		`Normal: build succeeded in 4.2s`,
	}, "\n")

	cleaned := scrubAndTruncateJobTrace(raw, 80, 8192)

	for _, leaked := range []string{
		"eyJhbGciOiJIUzI1NiJ9.supersecret.sig",
		"dXNlcjpwYXNz",
		"opaque_raw_secret_987654",
		"eyJhbGciOiJIUzI1NiJ9.standaloneToken",
		"secret123456",
		"jsonsecret999",
		"pgpass777",
		"secret123",
		"sk-123456",
		"xyz123456",
		"topsecretvalue987654",
		"glpat-SuperSecretToken123456",
		"mysecretpassword99",
	} {
		if strings.Contains(cleaned, leaked) {
			t.Fatalf("credential leaked %q in scrubbed output:\n%s", leaked, cleaned)
		}
	}

	for _, expected := range []string{
		"Authorization: Bearer [REDACTED]",
		"Authorization: Basic [REDACTED]",
		"Authorization: [REDACTED]",
		`Bearer [REDACTED]`,
		`API_KEY="[REDACTED]"`,
		`PASSWORD='[REDACTED]'`,
		`"api_key": "[REDACTED]"`,
		`POSTGRES_PASSWORD=[REDACTED]`,
		`OPENAI_API_KEY=[REDACTED]`,
		`GITLAB_ACCESS_TOKEN=[REDACTED]`,
		`[REDACTED_GITLAB_TOKEN]`,
		`https://oauth2:[REDACTED]@gitlab.internal/ops/opscore.git`,
		`Normal: build succeeded in 4.2s`,
	} {
		if !strings.Contains(cleaned, expected) {
			t.Fatalf("expected scrubbed output to contain %q, got:\n%s", expected, cleaned)
		}
	}
}

func TestPipelineWatchParentCtxCancelDuringInFlightPoll(t *testing.T) {
	var calls atomic.Int32
	inFlightPoll := make(chan struct{}, 1)

	glServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.EscapedPath(), "/pipelines/950") {
			n := calls.Add(1)
			if n == 1 {
				_, _ = w.Write([]byte(`{"id":950,"status":"running","ref":"master","sha":"abcdef1234567890"}`))
				return
			}
			// 2nd call comes from pollOnce: signal test and block until request ctx cancels.
			select {
			case inFlightPoll <- struct{}{}:
			default:
			}
			<-r.Context().Done()
			return
		}
		w.WriteHeader(http.StatusNotFound)
	}))
	defer glServer.Close()

	tmp := t.TempDir()
	st, err := store.Open(filepath.Join(tmp, "app.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	parentCtx, parentCancel := context.WithCancel(context.Background())
	defer parentCancel()

	svc := NewService(Options{
		Store:      st,
		Authorizer: allowBrowserAuth{},
		HTTPClient: glServer.Client(),
		Context:    parentCtx,
	})
	svc.watcher.mu.Lock()
	svc.watcher.pollInterval = 15 * time.Millisecond
	svc.watcher.maxDuration = 5 * time.Second
	svc.watcher.mu.Unlock()

	if _, err := svc.registry.Create(context.Background(), CreateInstanceRequest{
		Name:      "Self-Hosted GitLab",
		BaseURL:   glServer.URL,
		Token:     "glpat-cancel-inflight",
		IsDefault: true,
	}); err != nil {
		t.Fatal(err)
	}

	started, err := svc.StartWatch(context.Background(), WatchPipelineRequest{
		Project:    "ops/opscore",
		PipelineID: 950,
		AgentID:    "agent-x",
		SessionID:  "sess-x",
	})
	if err != nil {
		t.Fatalf("StartWatch #950 failed: %v", err)
	}

	// Wait until pollOnce is blocked inside fetchPipelineSummary, then cancel parentCtx directly.
	select {
	case <-inFlightPoll:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for in-flight poll")
	}
	parentCancel()

	canceled := waitUntilWatchState(t, svc, started.Watch.ID, WatchStateCanceled, 2*time.Second)
	if canceled.CompletedAt == "" {
		t.Fatalf("expected CompletedAt to be set on canceled watch: %+v", canceled)
	}
	listed := svc.ListWatches(WatchFilter{})
	if listed.ActiveCount != 0 || len(listed.Items) != 0 {
		t.Fatalf("expected dedupe slot freed (active_count=0), got %+v", listed)
	}
}

