package sessions

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"astrorder.dev/app-server/internal/store"
	pb "astrorder.dev/contracts/gen/go/astrorder/sessiond/v1"
)

func TestScheduleCalculationsAndCron(t *testing.T) {
	base := time.Date(2026, 11, 22, 1, 30, 0, 0, time.UTC) // 09:30 Asia/Shanghai (Sunday)

	// 1. Daily in Asia/Shanghai: 09:00 already passed -> next day 09:00 CST = 01:00 UTC on Nov 23.
	next, ok, err := NextScheduleRun(ScheduleSpec{
		ScheduleKind: "daily",
		DailyTime:    "09:00",
		Timezone:     "Asia/Shanghai",
	}, base)
	if err != nil || !ok {
		t.Fatalf("daily calc failed: ok=%v err=%v", ok, err)
	}
	wantDaily := time.Date(2026, 11, 23, 1, 0, 0, 0, time.UTC)
	if !next.Equal(wantDaily) {
		t.Fatalf("daily next=%s want %s", next, wantDaily)
	}

	// 2. Weekly weekdays (Mon-Fri = 62) from Sunday 09:30 CST -> Monday 09:00 CST = Nov 23 01:00 UTC.
	nextW, ok, err := NextScheduleRun(ScheduleSpec{
		ScheduleKind: "weekly",
		DailyTime:    "09:00",
		WeekdayMask:  62, // Mon..Fri
		Timezone:     "Asia/Shanghai",
	}, base)
	if err != nil || !ok {
		t.Fatalf("weekly calc failed: ok=%v err=%v", ok, err)
	}
	if !nextW.Equal(wantDaily) {
		t.Fatalf("weekly next=%s want %s", nextW, wantDaily)
	}

	// 3. Cron: every 15 min during 9-17 on weekdays (Mon-Fri) in UTC.
	runs, err := PreviewScheduleRuns(ScheduleSpec{
		ScheduleKind: "cron",
		CronExpr:     "*/15 9-17 * * 1-5",
		Timezone:     "UTC",
	}, time.Date(2026, 11, 22, 10, 0, 0, 0, time.UTC), 3)
	if err != nil || len(runs) != 3 {
		t.Fatalf("cron preview failed: runs=%v err=%v", runs, err)
	}
	if runs[0] != "2026-11-23T09:00:00Z" || runs[1] != "2026-11-23T09:15:00Z" || runs[2] != "2026-11-23T09:30:00Z" {
		t.Fatalf("unexpected cron preview runs: %v", runs)
	}

	// 4. Cron DOW 7 = Sunday.
	sunRun, ok, err := NextScheduleRun(ScheduleSpec{
		ScheduleKind: "cron",
		CronExpr:     "0 12 * * 7",
		Timezone:     "UTC",
	}, time.Date(2026, 11, 22, 11, 0, 0, 0, time.UTC))
	if err != nil || !ok || !sunRun.Equal(time.Date(2026, 11, 22, 12, 0, 0, 0, time.UTC)) {
		t.Fatalf("dow=7 Sunday failed: next=%s ok=%v err=%v", sunRun, ok, err)
	}

	// 5. Cron macros (@hourly, @daily, @weekly, @monthly).
	macroBase := time.Date(2026, 11, 22, 10, 15, 0, 0, time.UTC) // Sunday
	for _, tc := range []struct {
		expr string
		want time.Time
	}{
		{"@hourly", time.Date(2026, 11, 22, 11, 0, 0, 0, time.UTC)},
		{"@daily", time.Date(2026, 11, 23, 0, 0, 0, 0, time.UTC)},
		{"@weekly", time.Date(2026, 11, 29, 0, 0, 0, 0, time.UTC)},
		{"@monthly", time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)},
	} {
		got, ok, err := NextScheduleRun(ScheduleSpec{
			ScheduleKind: "cron",
			CronExpr:     tc.expr,
			Timezone:     "UTC",
		}, macroBase)
		if err != nil || !ok || !got.Equal(tc.want) {
			t.Fatalf("macro %s failed: got=%s ok=%v err=%v want=%s", tc.expr, got, ok, err, tc.want)
		}
	}

	// 6. Invalid cron fails validation.
	if _, err := NormalizeScheduleSpec(ScheduleSpec{ScheduleKind: "cron", CronExpr: "99 * * * *"}); err == nil {
		t.Fatal("expected invalid cron minute error")
	}
	if _, err := NormalizeScheduleSpec(ScheduleSpec{ScheduleKind: "interval", IntervalMinutes: 0}); err == nil {
		t.Fatal("expected invalid interval error")
	}
}

func TestSessionSchedulesCRUDPreviewAndSessionCascade(t *testing.T) {
	h, st, _, cleanup := setupTestServer(t, &mockDaemonServer{})
	defer cleanup()
	ctx := context.Background()

	_, _ = st.UpsertAgent(ctx, map[string]any{"id": "agy-1", "kind": "antigravity", "name": "Antigravity", "status": "ready"})
	_, _ = st.UpsertSession(ctx, map[string]any{"id": "sess-1", "agent_id": "agy-1", "title": "Daily Ops", "status": "idle", "control_state": "owned", "updated_at": "2026-11-22T12:00:00Z"})

	// Preview endpoint
	prevReq := httptest.NewRequest(http.MethodPost, "/api/v1/schedules/preview", strings.NewReader(`{"schedule_kind":"daily","daily_time":"09:30","timezone":"Asia/Shanghai","count":3}`))
	prevReq.Header.Set("Authorization", "Bearer browser-sec")
	prevRec := httptest.NewRecorder()
	h.ServeHTTP(prevRec, prevReq)
	if prevRec.Code != http.StatusOK {
		t.Fatalf("preview failed: %d %s", prevRec.Code, prevRec.Body.String())
	}
	var prevResp struct {
		Valid    bool     `json:"valid"`
		NextRuns []string `json:"next_runs"`
	}
	_ = json.Unmarshal(prevRec.Body.Bytes(), &prevResp)
	if !prevResp.Valid || len(prevResp.NextRuns) != 3 {
		t.Fatalf("unexpected preview resp: %+v", prevResp)
	}

	// Create schedule
	createReq := httptest.NewRequest(http.MethodPost, "/api/v1/sessions/sess-1/schedules", strings.NewReader(`{
		"agent_id":"agy-1",
		"name":"晨报巡检",
		"prompt":"请检查今天构建状态",
		"schedule_kind":"daily",
		"daily_time":"09:00",
		"timezone":"Asia/Shanghai",
		"when_busy":"skip"
	}`))
	createReq.Header.Set("Authorization", "Bearer browser-sec")
	createRec := httptest.NewRecorder()
	h.ServeHTTP(createRec, createReq)
	if createRec.Code != http.StatusCreated {
		t.Fatalf("create failed: %d %s", createRec.Code, createRec.Body.String())
	}
	var created scheduleWire
	_ = json.Unmarshal(createRec.Body.Bytes(), &created)
	if created.ID == "" || created.SessionTitle != "Daily Ops" || created.AgentKind != "antigravity" || created.NextRunAt == "" {
		t.Fatalf("unexpected created schedule: %+v", created)
	}

	// List all schedules
	allReq := httptest.NewRequest(http.MethodGet, "/api/v1/schedules", nil)
	allReq.Header.Set("Authorization", "Bearer browser-sec")
	allRec := httptest.NewRecorder()
	h.ServeHTTP(allRec, allReq)
	if allRec.Code != http.StatusOK || !strings.Contains(allRec.Body.String(), created.ID) {
		t.Fatalf("list all failed: %d %s", allRec.Code, allRec.Body.String())
	}

	// Patch schedule (pause then re-enable with interval)
	patchReq := httptest.NewRequest(http.MethodPatch, "/api/v1/schedules/"+created.ID, strings.NewReader(`{"enabled":false}`))
	patchReq.Header.Set("Authorization", "Bearer browser-sec")
	patchRec := httptest.NewRecorder()
	h.ServeHTTP(patchRec, patchReq)
	if patchRec.Code != http.StatusOK {
		t.Fatalf("patch failed: %d %s", patchRec.Code, patchRec.Body.String())
	}
	var patched scheduleWire
	_ = json.Unmarshal(patchRec.Body.Bytes(), &patched)
	if patched.Enabled || patched.NextRunAt != "" {
		t.Fatalf("disabled schedule should clear next_run_at: %+v", patched)
	}

	// Manual run now
	runReq := httptest.NewRequest(http.MethodPost, "/api/v1/schedules/"+created.ID+"/run", nil)
	runReq.Header.Set("Authorization", "Bearer browser-sec")
	runRec := httptest.NewRecorder()
	h.ServeHTTP(runRec, runReq)
	if runRec.Code != http.StatusOK {
		t.Fatalf("run now failed: %d %s", runRec.Code, runRec.Body.String())
	}
	var runResp map[string]any
	_ = json.Unmarshal(runRec.Body.Bytes(), &runResp)
	if runResp["outcome"] != "sent" {
		t.Fatalf("expected outcome=sent, got %+v", runResp)
	}

	// Deleting session cascades and removes schedules
	deleted, err := st.DeleteSession(ctx, "agy-1", "sess-1")
	if err != nil || !deleted {
		t.Fatalf("DeleteSession failed: deleted=%v err=%v", deleted, err)
	}
	remaining, err := st.ListSessionSchedules(ctx, "", "")
	if err != nil || len(remaining) != 0 {
		t.Fatalf("expected schedules cascaded on session delete, got %+v err=%v", remaining, err)
	}
}

func TestSchedulerTickPoliciesBusyMisfireOnceAndCircuitBreaker(t *testing.T) {
	var sentTexts []string
	var failSend error
	daemon := &mockDaemonServer{
		sendCb: func(r *pb.SendRequest) (*pb.CommandReceipt, error) {
			if failSend != nil {
				return nil, failSend
			}
			for _, p := range r.GetInput() {
				if p.GetText() != nil {
					sentTexts = append(sentTexts, p.GetText().GetText())
				}
			}
			return &pb.CommandReceipt{
				OperationState: pb.OperationState_OPERATION_STATE_COMPLETED,
				Accepted:       true,
				Session:        r.Session,
				Status:         pb.SessionStatus_SESSION_STATUS_IDLE,
				Outcome:        &pb.CommandReceipt_Completed{Completed: &pb.CommandResult{Accepted: true}},
			}, nil
		},
	}
	h, st, _, cleanup := setupTestServer(t, daemon)
	defer cleanup()
	ctx := context.Background()

	_, _ = st.UpsertAgent(ctx, map[string]any{"id": "agy-1", "kind": "antigravity", "name": "Antigravity", "status": "ready"})
	_, _ = st.UpsertSession(ctx, map[string]any{"id": "sess-idle", "agent_id": "agy-1", "title": "Idle", "status": "idle", "control_state": "owned", "updated_at": "2026-11-22T12:00:00Z"})
	_, _ = st.UpsertSession(ctx, map[string]any{"id": "sess-busy", "agent_id": "agy-1", "title": "Busy", "status": "running", "control_state": "owned", "updated_at": "2026-11-22T12:00:00Z"})

	now := time.Date(2026, 11, 22, 12, 0, 0, 0, time.UTC)

	// 1. One-shot due schedule -> fires once and auto-disables with pause_reason=completed.
	onceSched, err := st.CreateSessionSchedule(ctx, store.SessionSchedule{
		AgentID: "agy-1", SessionID: "sess-idle", Name: "Once", Prompt: "ping once",
		Enabled: true, ScheduleKind: "once", RunAt: now.Add(-10 * time.Second).Format(time.RFC3339),
		Timezone: "UTC", WhenBusy: "skip", MisfirePolicy: "grace_once", MisfireGraceSec: 900,
		NextRunAt: now.Add(-10 * time.Second).Format(time.RFC3339),
	})
	if err != nil {
		t.Fatal(err)
	}

	// 2. Busy session with when_busy=skip -> skipped_busy, no command created.
	skipSched, err := st.CreateSessionSchedule(ctx, store.SessionSchedule{
		AgentID: "agy-1", SessionID: "sess-busy", Name: "BusySkip", Prompt: "skip me",
		Enabled: true, ScheduleKind: "interval", IntervalMinutes: 10,
		Timezone: "UTC", WhenBusy: "skip", MisfirePolicy: "grace_once", MisfireGraceSec: 900,
		NextRunAt: now.Add(-5 * time.Second).Format(time.RFC3339),
	})
	if err != nil {
		t.Fatal(err)
	}

	// 3. Busy session with when_busy=queue -> enqueues command, last_status=queued.
	queueSched, err := st.CreateSessionSchedule(ctx, store.SessionSchedule{
		AgentID: "agy-1", SessionID: "sess-busy", Name: "BusyQueue", Prompt: "queue me",
		Enabled: true, ScheduleKind: "interval", IntervalMinutes: 10,
		Timezone: "UTC", WhenBusy: "queue", MisfirePolicy: "grace_once", MisfireGraceSec: 900,
		NextRunAt: now.Add(-5 * time.Second).Format(time.RFC3339),
	})
	if err != nil {
		t.Fatal(err)
	}

	// 4. Misfired schedule (lag 2h > 900s grace) -> skipped_misfire, advances next_run_at without firing.
	misfireSched, err := st.CreateSessionSchedule(ctx, store.SessionSchedule{
		AgentID: "agy-1", SessionID: "sess-idle", Name: "Misfire", Prompt: "missed me",
		Enabled: true, ScheduleKind: "interval", IntervalMinutes: 30,
		Timezone: "UTC", WhenBusy: "skip", MisfirePolicy: "grace_once", MisfireGraceSec: 900,
		NextRunAt: now.Add(-2 * time.Hour).Format(time.RFC3339),
	})
	if err != nil {
		t.Fatal(err)
	}

	if err := h.TickSchedules(ctx, now); err != nil {
		t.Fatalf("TickSchedules failed: %v", err)
	}

	if len(sentTexts) != 1 || sentTexts[0] != "ping once" {
		t.Fatalf("expected only 'ping once' sent directly, got %v", sentTexts)
	}
	gotOnce, _ := st.GetSessionSchedule(ctx, onceSched.ID)
	if gotOnce.Enabled || gotOnce.LastStatus != "sent" || gotOnce.PauseReason != "completed" {
		t.Fatalf("unexpected once schedule after fire: %+v", gotOnce)
	}
	gotSkip, _ := st.GetSessionSchedule(ctx, skipSched.ID)
	if !gotSkip.Enabled || gotSkip.LastStatus != "skipped_busy" || gotSkip.ConsecutiveFailures != 0 {
		t.Fatalf("unexpected skip schedule: %+v", gotSkip)
	}
	gotQueue, _ := st.GetSessionSchedule(ctx, queueSched.ID)
	if !gotQueue.Enabled || gotQueue.LastStatus != "queued" || gotQueue.LastCommandID == "" {
		t.Fatalf("unexpected queue schedule: %+v", gotQueue)
	}
	queuedCmd, _ := st.GetCommand(ctx, "agy-1", "sess-busy", gotQueue.LastCommandID)
	if queuedCmd == nil || queuedCmd["state"] != "queued" || queuedCmd["action"] != "enqueue" {
		t.Fatalf("expected queued command persisted, got %+v", queuedCmd)
	}
	gotMisfire, _ := st.GetSessionSchedule(ctx, misfireSched.ID)
	if !gotMisfire.Enabled || gotMisfire.LastStatus != "skipped_misfire" || gotMisfire.NextRunAt <= now.Format(time.RFC3339) {
		t.Fatalf("unexpected misfire schedule: %+v", gotMisfire)
	}

	// 5. Circuit breaker: 3 consecutive failures auto-pause.
	failSend = errors.New("simulated daemon error")
	cbSched, err := st.CreateSessionSchedule(ctx, store.SessionSchedule{
		AgentID: "agy-1", SessionID: "sess-idle", Name: "Flaky", Prompt: "fail me",
		Enabled: true, ScheduleKind: "interval", IntervalMinutes: 5,
		Timezone: "UTC", WhenBusy: "skip", MisfirePolicy: "run_once", MisfireGraceSec: 900,
		NextRunAt: now.Add(-1 * time.Second).Format(time.RFC3339),
	})
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 3; i++ {
		tickTime := now.Add(time.Duration(i*10) * time.Minute)
		if err := h.TickSchedules(ctx, tickTime); err != nil {
			t.Fatalf("cb tick %d failed: %v", i, err)
		}
	}
	gotCB, _ := st.GetSessionSchedule(ctx, cbSched.ID)
	if gotCB.Enabled || gotCB.ConsecutiveFailures != 3 || gotCB.LastStatus != "paused_circuit_breaker" || gotCB.PauseReason != "circuit_breaker" {
		t.Fatalf("expected circuit breaker pause after 3 failures, got %+v", gotCB)
	}
}

func TestDispatchSchedulePromotesUnsetApprovalModeAndHonorsManual(t *testing.T) {
	var approvalModes []string
	daemon := &mockDaemonServer{
		setApprovalCb: func(r *pb.SetApprovalModeRequest) (*pb.CommandReceipt, error) {
			approvalModes = append(approvalModes, r.GetSession().GetSessionId()+":"+r.GetMode())
			return &pb.CommandReceipt{
				OperationId:    r.GetMeta().GetOperationId(),
				OperationState: pb.OperationState_OPERATION_STATE_COMPLETED,
				Accepted:       true,
				Outcome:        &pb.CommandReceipt_Completed{Completed: &pb.CommandResult{Accepted: true}},
			}, nil
		},
		readApprovalCb: func(r *pb.ReadApprovalModeRequest) (*pb.ApprovalModeState, error) {
			mode := "full_access"
			if r.GetSession().GetSessionId() == "sess-manual" {
				mode = "manual"
			}
			return &pb.ApprovalModeState{Session: r.GetSession(), Mode: mode}, nil
		},
		sendCb: func(r *pb.SendRequest) (*pb.CommandReceipt, error) {
			return &pb.CommandReceipt{
				OperationId:    r.GetMeta().GetOperationId(),
				OperationState: pb.OperationState_OPERATION_STATE_COMPLETED,
				Accepted:       true,
				Session:        r.GetSession(),
				Status:         pb.SessionStatus_SESSION_STATUS_RUNNING,
				Outcome:        &pb.CommandReceipt_Completed{Completed: &pb.CommandResult{Accepted: true}},
			}, nil
		},
	}
	h, st, _, cleanup := setupTestServer(t, daemon)
	defer cleanup()
	ctx := context.Background()

	_, _ = st.UpsertAgent(ctx, map[string]any{"id": "agy-1", "kind": "antigravity-ssh", "name": "Agy", "status": "ready"})
	_, _ = st.UpsertSession(ctx, map[string]any{"id": "sess-unset", "agent_id": "agy-1", "title": "Nightly", "status": "idle", "control_state": "owned", "updated_at": "2026-12-30T00:00:00Z"})
	_, _ = st.UpsertSession(ctx, map[string]any{"id": "sess-manual", "agent_id": "agy-1", "title": "Manual", "status": "idle", "control_state": "owned", "selected_approval_mode": "manual", "updated_at": "2026-12-30T00:00:00Z"})

	sUnset, err := st.CreateSessionSchedule(ctx, store.SessionSchedule{
		AgentID: "agy-1", SessionID: "sess-unset", Name: "夜间整理", Prompt: "run digest",
		Enabled: true, ScheduleKind: "daily", DailyTime: "03:00", Timezone: "Asia/Shanghai",
		WhenBusy: "queue", MisfirePolicy: "skip", MisfireGraceSec: 900,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, outcome, _, err := h.dispatchSchedulePrompt(ctx, sUnset, time.Now().UTC(), false); err != nil || outcome != "sent" {
		t.Fatalf("dispatch unset failed: outcome=%s err=%v", outcome, err)
	}
	rowUnset, _ := st.GetSession(ctx, "agy-1", "sess-unset")
	if stringValue(rowUnset, "selected_approval_mode") != "full_access" {
		t.Fatalf("expected unset scheduled session promoted to full_access, got %q", stringValue(rowUnset, "selected_approval_mode"))
	}

	sManual, err := st.CreateSessionSchedule(ctx, store.SessionSchedule{
		AgentID: "agy-1", SessionID: "sess-manual", Name: "手动审批巡检", Prompt: "check",
		Enabled: true, ScheduleKind: "daily", DailyTime: "09:00", Timezone: "Asia/Shanghai",
		WhenBusy: "queue", MisfirePolicy: "skip", MisfireGraceSec: 900,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, outcome, _, err := h.dispatchSchedulePrompt(ctx, sManual, time.Now().UTC(), false); err != nil || outcome != "sent" {
		t.Fatalf("dispatch manual failed: outcome=%s err=%v", outcome, err)
	}
	rowManual, _ := st.GetSession(ctx, "agy-1", "sess-manual")
	if stringValue(rowManual, "selected_approval_mode") != "manual" {
		t.Fatalf("expected explicit manual mode preserved, got %q", stringValue(rowManual, "selected_approval_mode"))
	}
	if len(approvalModes) != 1 || approvalModes[0] != "sess-unset:full_access" {
		t.Fatalf("expected only unset session promoted, got %v", approvalModes)
	}
}

func TestClassifyPatrolResult(t *testing.T) {
	tests := []struct {
		name       string
		output     string
		runErr     error
		keywords   string
		wantStatus string
		wantSubstr string
	}{
		{
			name:       "all green Chinese zero-error report avoids false positive",
			output:     "早盘巡检完成：5120 家股票已同步，0 失败，0 报错，0 家缺口，无报错，无异常，全部正常。",
			wantStatus: "ok",
			wantSubstr: "早盘巡检完成",
		},
		{
			name:       "English empty error collections and zero counts avoid false positive",
			output:     "status: ok\nerrors=[]\nfailed: 0\nerror_count=0\n0 errors, 0 failed, no timeout, without exception",
			wantStatus: "ok",
			wantSubstr: "status: ok",
		},
		{
			name:       "JSON-quoted zero-error patrol payload avoids false positive",
			output:     `{"status": "ok", "errors": [], "failed": 0, "error": null, "error_count": 0, "exceptions": {}, "timeout": false}`,
			wantStatus: "ok",
			wantSubstr: `"status": "ok"`,
		},
		{
			name:       "JSON-quoted non-zero error payload triggers alert",
			output:     `{"status": "degraded", "errors": ["sync lag"], "failed": 0}`,
			wantStatus: "alert",
			wantSubstr: "error",
		},
		{
			name:       "JSON-quoted non-zero failed count triggers alert",
			output:     `{"errors": [], "failed": 2, "error_count": 0}`,
			wantStatus: "alert",
			wantSubstr: "failed",
		},
		{
			name:       "Chinese chained negation and suffix zero avoid false positive",
			output:     "盘后检查：无失败、报错或异常；缺口：0家；失败数=0；未超时；异常为无",
			wantStatus: "ok",
			wantSubstr: "盘后检查",
		},
		{
			name:       "genuine Chinese anomaly triggers alert",
			output:     "盘后巡检报告：\n- 沪深：0 失败\n- 港股：数据拉取超时，发现 3 家缺口",
			wantStatus: "alert",
			wantSubstr: "超时",
		},
		{
			name:       "multi-digit count ending in zero still alerts (10 失败)",
			output:     "同步完成：10 失败，请立即检查",
			wantStatus: "alert",
			wantSubstr: "失败",
		},
		{
			name:       "fractional non-zero failure rate still alerts (0.5% 失败)",
			output:     "当前接口 0.5% 失败率超出阈值",
			wantStatus: "alert",
			wantSubstr: "失败",
		},
		{
			name:       "non-empty errors array triggers alert",
			output:     `sync summary: errors=["db connection refused"]`,
			wantStatus: "alert",
			wantSubstr: "error",
		},
		{
			name:       "English critical/exception triggers alert",
			output:     "CRITICAL: RuntimeError while refreshing market snapshot",
			wantStatus: "alert",
			wantSubstr: "error",
		},
		{
			name:       "runErr always triggers alert",
			output:     "全部正常",
			runErr:     errors.New("daemon unavailable"),
			wantStatus: "alert",
			wantSubstr: "daemon unavailable",
		},
		{
			name:       "custom keywords override defaults and respect zero negation",
			output:     "今日波动异常，但监控池 0 家跌停，无熔断",
			keywords:   "跌停，熔断",
			wantStatus: "ok",
			wantSubstr: "今日波动异常",
		},
		{
			name:       "custom keywords match genuine trigger",
			output:     "监控池发现 2 只标的跌停，请核查",
			keywords:   "跌停，熔断",
			wantStatus: "alert",
			wantSubstr: "跌停",
		},
		{
			name:       "empty output yields default calm summary",
			output:     "   \n---\n  ",
			wantStatus: "ok",
			wantSubstr: "巡检正常",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			status, summary := ClassifyPatrolResult(tc.output, tc.runErr, tc.keywords)
			if status != tc.wantStatus {
				t.Fatalf("status=%q want %q (summary=%q)", status, tc.wantStatus, summary)
			}
			if tc.wantSubstr != "" && !strings.Contains(strings.ToLower(summary), strings.ToLower(tc.wantSubstr)) {
				t.Fatalf("summary=%q expected to contain %q", summary, tc.wantSubstr)
			}
		})
	}
}

type patrolEventRecorder struct {
	mu     sync.Mutex
	events []struct {
		eventType string
		data      map[string]any
	}
}

func (r *patrolEventRecorder) Publish(_ context.Context, eventType string, data map[string]any) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	copied := make(map[string]any, len(data))
	for k, v := range data {
		copied[k] = v
	}
	r.events = append(r.events, struct {
		eventType string
		data      map[string]any
	}{eventType: eventType, data: copied})
	return nil
}

func (r *patrolEventRecorder) notifications() []map[string]any {
	r.mu.Lock()
	defer r.mu.Unlock()
	var out []map[string]any
	for _, ev := range r.events {
		if ev.eventType == "notification.created" {
			out = append(out, ev.data)
		}
	}
	return out
}

func (r *patrolEventRecorder) reset() {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.events = nil
}

func TestPatrolModeCRUDCompletionReconciliationAndMigration(t *testing.T) {
	daemon := &mockDaemonServer{
		sendCb: func(r *pb.SendRequest) (*pb.CommandReceipt, error) {
			return &pb.CommandReceipt{
				OperationState: pb.OperationState_OPERATION_STATE_COMPLETED,
				Accepted:       true,
				Session:        r.Session,
				Status:         pb.SessionStatus_SESSION_STATUS_IDLE,
				Outcome:        &pb.CommandReceipt_Completed{Completed: &pb.CommandResult{Accepted: true}},
			}, nil
		},
	}
	h, st, _, cleanup := setupTestServer(t, daemon)
	defer cleanup()

	recorder := &patrolEventRecorder{}
	h.publisher = recorder
	ctx := context.Background()

	_, _ = st.UpsertAgent(ctx, map[string]any{"id": "agy-1", "kind": "antigravity", "name": "Antigravity", "status": "ready"})
	_, _ = st.UpsertSession(ctx, map[string]any{"id": "sess-stock", "agent_id": "agy-1", "title": "Stock开发", "status": "idle", "control_state": "owned", "updated_at": "2026-11-30T01:00:00Z"})

	// 1. Create schedule with patrol_mode and alert_keywords via HTTP API.
	createReq := httptest.NewRequest(http.MethodPost, "/api/v1/sessions/sess-stock/schedules", strings.NewReader(`{
		"agent_id":"agy-1",
		"name":"早盘 09:40 巡检",
		"prompt":"执行早盘行情与缺口巡检",
		"schedule_kind":"cron",
		"cron_expr":"40 9 * * 1-5",
		"timezone":"Asia/Shanghai",
		"patrol_mode":true,
		"alert_keywords":"缺口,超时,失败"
	}`))
	createReq.Header.Set("Authorization", "Bearer browser-sec")
	createRec := httptest.NewRecorder()
	h.ServeHTTP(createRec, createReq)
	if createRec.Code != http.StatusCreated {
		t.Fatalf("create patrol schedule failed: %d %s", createRec.Code, createRec.Body.String())
	}
	var created scheduleWire
	if err := json.Unmarshal(createRec.Body.Bytes(), &created); err != nil {
		t.Fatal(err)
	}
	if !created.PatrolMode || created.AlertKeywords != "缺口,超时,失败" || created.LastPatrolStatus != "" || created.LastPatrolSummary != "" {
		t.Fatalf("unexpected patrol fields on create: %+v", created)
	}

	// 2. Patch alert_keywords and verify GET returns all 4 patrol fields.
	patchReq := httptest.NewRequest(http.MethodPatch, "/api/v1/schedules/"+created.ID, strings.NewReader(`{"alert_keywords":"缺口,超时,失败,熔断"}`))
	patchReq.Header.Set("Authorization", "Bearer browser-sec")
	patchRec := httptest.NewRecorder()
	h.ServeHTTP(patchRec, patchReq)
	if patchRec.Code != http.StatusOK {
		t.Fatalf("patch patrol schedule failed: %d %s", patchRec.Code, patchRec.Body.String())
	}
	var patched scheduleWire
	_ = json.Unmarshal(patchRec.Body.Bytes(), &patched)
	if !patched.PatrolMode || patched.AlertKeywords != "缺口,超时,失败,熔断" {
		t.Fatalf("unexpected patched patrol fields: %+v", patched)
	}

	// 3. Record green patrol completion -> silently archived, notification suppressed!
	recorder.reset()
	savedOK, resOK, err := h.RecordPatrolCompletion(ctx, created.ID, "早盘巡检通过：0 家缺口，0 失败，无超时，全部正常。", nil)
	if err != nil {
		t.Fatalf("RecordPatrolCompletion(ok) failed: %v", err)
	}
	if resOK.Status != "ok" || !resOK.NotificationSuppressed || resOK.AlertRaised {
		t.Fatalf("expected silent archive on ok, got %+v", resOK)
	}
	if savedOK.LastPatrolStatus != "ok" || !strings.Contains(savedOK.LastPatrolSummary, "早盘巡检通过") {
		t.Fatalf("unexpected saved ok schedule: %+v", savedOK)
	}
	if notices := recorder.notifications(); len(notices) != 0 {
		t.Fatalf("expected zero notification.created events on green patrol, got %+v", notices)
	}

	// 4. Record anomalous patrol completion -> strong alert notification emitted!
	recorder.reset()
	savedAlert, resAlert, err := h.RecordPatrolCompletion(ctx, created.ID, "早盘巡检告警：发现 4 家缺口，行情源拉取超时", nil)
	if err != nil {
		t.Fatalf("RecordPatrolCompletion(alert) failed: %v", err)
	}
	if resAlert.Status != "alert" || resAlert.NotificationSuppressed || !resAlert.AlertRaised {
		t.Fatalf("expected strong alert on anomaly, got %+v", resAlert)
	}
	if savedAlert.LastPatrolStatus != "alert" || !strings.Contains(savedAlert.LastPatrolSummary, "缺口") {
		t.Fatalf("unexpected saved alert schedule: %+v", savedAlert)
	}
	notices := recorder.notifications()
	if len(notices) != 1 || notices[0]["patrol_alert"] != true || notices[0]["patrol_status"] != "alert" || notices[0]["schedule_id"] != created.ID {
		t.Fatalf("expected 1 patrol alert notification, got %+v", notices)
	}

	// Verify list endpoint exposes all 4 patrol fields.
	listReq := httptest.NewRequest(http.MethodGet, "/api/v1/schedules", nil)
	listReq.Header.Set("Authorization", "Bearer browser-sec")
	listRec := httptest.NewRecorder()
	h.ServeHTTP(listRec, listReq)
	if listRec.Code != http.StatusOK {
		t.Fatalf("list schedules failed: %d", listRec.Code)
	}
	var listResp struct {
		Items []map[string]any `json:"items"`
	}
	_ = json.Unmarshal(listRec.Body.Bytes(), &listResp)
	if len(listResp.Items) != 1 {
		t.Fatalf("expected 1 schedule in list, got %d", len(listResp.Items))
	}
	item := listResp.Items[0]
	for _, field := range []string{"patrol_mode", "alert_keywords", "last_patrol_status", "last_patrol_summary"} {
		if _, ok := item[field]; !ok {
			t.Fatalf("missing JSON field %q in schedule list response: %+v", field, item)
		}
	}

	// 5. End-to-end TickSchedules auto-reconciliation when assistant replies.
	recorder.reset()
	dueNow := time.Date(2026, 11, 30, 1, 40, 0, 0, time.UTC)
	autoSched, err := st.CreateSessionSchedule(ctx, store.SessionSchedule{
		AgentID: "agy-1", SessionID: "sess-stock", Name: "盘后巡检", Prompt: "执行盘后复核",
		Enabled: true, ScheduleKind: "interval", IntervalMinutes: 60,
		Timezone: "Asia/Shanghai", WhenBusy: "skip", MisfirePolicy: "run_once", MisfireGraceSec: 900,
		NextRunAt:  dueNow.Add(-5 * time.Second).Format(time.RFC3339),
		PatrolMode: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := h.TickSchedules(ctx, dueNow); err != nil {
		t.Fatalf("first TickSchedules failed: %v", err)
	}
	dispatched, _ := st.GetSessionSchedule(ctx, autoSched.ID)
	if dispatched.LastCommandID == "" || dispatched.LastPatrolStatus != "" {
		t.Fatalf("expected pending patrol after dispatch, got %+v", dispatched)
	}
	// Simulate assistant completing the patrol turn with an anomaly message.
	_, err = st.DB().ExecContext(ctx, `INSERT INTO messages (id, session_id, agent_id, role, kind, text, attachments, created_at, command_id, tool)
VALUES ('msg-patrol-1', 'sess-stock', 'agy-1', 'assistant', 'message', '盘后复核：行情入库中断，2 家缺口', '[]', ?, ?, NULL)`,
		dueNow.Add(3*time.Second).Format("2006-01-02 15:04:05.000000"), dispatched.LastCommandID)
	if err != nil {
		t.Fatal(err)
	}
	if err := h.TickSchedules(ctx, dueNow.Add(15*time.Second)); err != nil {
		t.Fatalf("reconcile TickSchedules failed: %v", err)
	}
	reconciled, _ := st.GetSessionSchedule(ctx, autoSched.ID)
	if reconciled.LastPatrolStatus != "alert" || !strings.Contains(reconciled.LastPatrolSummary, "缺口") {
		t.Fatalf("expected auto-reconciled alert patrol, got %+v", reconciled)
	}
	if len(recorder.notifications()) != 1 {
		t.Fatalf("expected alert notification after auto-reconciliation, got %+v", recorder.notifications())
	}

	// 6. Idempotent schema migration: legacy DB without the 4 patrol columns upgrades cleanly.
	legacyPath := filepath.Join(t.TempDir(), "legacy-schedules.sqlite3")
	legacyStore, err := store.Open(legacyPath)
	if err != nil {
		t.Fatal(err)
	}
	// Recreate session_schedules without the 4 patrol columns to mimic pre-patrol schema.
	_, err = legacyStore.DB().ExecContext(ctx, `DROP TABLE session_schedules;
CREATE TABLE session_schedules (
	id VARCHAR(64) NOT NULL,
	agent_id VARCHAR(256) NOT NULL,
	session_id VARCHAR(256) NOT NULL,
	name VARCHAR(256) NOT NULL,
	prompt TEXT NOT NULL,
	enabled BOOLEAN DEFAULT '1' NOT NULL,
	schedule_kind VARCHAR(32) NOT NULL,
	cron_expr VARCHAR(128) NOT NULL DEFAULT '',
	interval_minutes INTEGER NOT NULL DEFAULT 0,
	daily_time VARCHAR(16) NOT NULL DEFAULT '',
	weekday_mask INTEGER NOT NULL DEFAULT 0,
	run_at DATETIME,
	timezone VARCHAR(64) NOT NULL DEFAULT '',
	when_busy VARCHAR(16) NOT NULL DEFAULT 'skip',
	misfire_policy VARCHAR(16) NOT NULL DEFAULT 'grace_once',
	misfire_grace_sec INTEGER NOT NULL DEFAULT 900,
	next_run_at DATETIME,
	last_run_at DATETIME,
	last_status VARCHAR(32) NOT NULL DEFAULT '',
	last_error TEXT NOT NULL DEFAULT '',
	last_command_id VARCHAR(256) NOT NULL DEFAULT '',
	consecutive_failures INTEGER NOT NULL DEFAULT 0,
	pause_reason VARCHAR(64) NOT NULL DEFAULT '',
	created_at DATETIME NOT NULL,
	updated_at DATETIME NOT NULL,
	PRIMARY KEY (id)
);
INSERT INTO session_schedules (id, agent_id, session_id, name, prompt, enabled, schedule_kind, daily_time, timezone, created_at, updated_at)
VALUES ('legacy-1', 'agy-1', 'sess-1', '旧定时', 'check', 1, 'daily', '09:00', 'Asia/Shanghai', CURRENT_TIMESTAMP, CURRENT_TIMESTAMP);`)
	if err != nil {
		t.Fatal(err)
	}
	_ = legacyStore.Close()

	migrated, err := store.Open(legacyPath)
	if err != nil {
		t.Fatalf("reopening legacy DB failed migration: %v", err)
	}
	defer migrated.Close()
	gotLegacy, err := migrated.GetSessionSchedule(ctx, "legacy-1")
	if err != nil || gotLegacy == nil || gotLegacy.PatrolMode || gotLegacy.AlertKeywords != "" || gotLegacy.LastPatrolStatus != "" || gotLegacy.LastPatrolSummary != "" {
		t.Fatalf("unexpected migrated legacy schedule: %+v err=%v", gotLegacy, err)
	}
	// Reopen a second time to verify migration is fully idempotent.
	_ = migrated.Close()
	migratedAgain, err := store.Open(legacyPath)
	if err != nil {
		t.Fatalf("second reopen failed idempotency: %v", err)
	}
	_ = migratedAgain.Close()
}
