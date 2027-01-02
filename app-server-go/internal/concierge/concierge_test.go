package concierge

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"astrorder.dev/app-server/internal/auth"
	"astrorder.dev/app-server/internal/noosphere"
	"astrorder.dev/app-server/internal/settingsapi"
	"astrorder.dev/app-server/internal/store"
	"astrorder.dev/app-server/internal/targetfs"
)

type allowAllAuth struct{}

func (allowAllAuth) AuthorizeBrowser(*http.Request) *auth.Error { return nil }

type denyAllAuth struct{}

func (denyAllAuth) AuthorizeBrowser(*http.Request) *auth.Error {
	return &auth.Error{Status: http.StatusUnauthorized, Detail: "Unauthorized"}
}

type capturePublisher struct {
	mu     sync.Mutex
	events []string
	last   map[string]any
}

func (p *capturePublisher) Publish(_ context.Context, eventType string, data map[string]any) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.events = append(p.events, eventType)
	p.last = data
	return nil
}

func openTestStore(t *testing.T) *store.Store {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "concierge-test.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	return st
}

func seedWorkAndInvestProjects(t *testing.T, st *store.Store, repo *noosphere.Repository) {
	t.Helper()
	ctx := context.Background()
	if err := repo.EnsureBootstrapped(ctx); err != nil {
		t.Fatalf("bootstrap noosphere: %v", err)
	}
	_, err := st.UpsertProject(ctx, map[string]any{
		"id":           "proj-trust",
		"project_id":   "proj-trust",
		"source_id":    "local",
		"project_name": "国联可信空间",
		"workspace":    "/work/trust-space",
		"created_at":   "2026-12-07T12:00:00Z",
		"updated_at":   "2026-12-07T12:00:00Z",
	})
	if err != nil {
		t.Fatalf("UpsertProject trust: %v", err)
	}
	_, _, _, _ = st.SetProjectTags(ctx, "proj-trust", "proj-trust", "local", "", "/work/trust-space", []string{"公司"})

	_, err = st.UpsertProject(ctx, map[string]any{
		"id":           "proj-stock",
		"project_id":   "proj-stock",
		"source_id":    "local",
		"project_name": "stock",
		"workspace":    "/personal/stock",
		"created_at":   "2026-12-07T12:00:00Z",
		"updated_at":   "2026-12-07T12:00:00Z",
	})
	if err != nil {
		t.Fatalf("UpsertProject stock: %v", err)
	}
	_, _, _, _ = st.SetProjectTags(ctx, "proj-stock", "proj-stock", "local", "", "/personal/stock", []string{"个人投资"})

	_, _ = repo.AddMemory(ctx, noosphere.Memory{
		RealmID: "realm_work",
		Kind:    "decision",
		Title:   "国联人寿监管报送口径拍板",
		Content: "明确国联人寿 11.11 监管停报前必须先走架构组数据口径复核，不得绕开审批直发。",
		Pinned:  true,
	})
}

func TestMultiRealmCompoundDispatchAndVoicePolicy(t *testing.T) {
	st := openTestStore(t)
	now := time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)
	repo := noosphere.NewRepository(st, func() time.Time { return now })
	seedWorkAndInvestProjects(t, st, repo)

	var delegated []DelegateRequest
	pub := &capturePublisher{}
	svc := NewService(Options{
		Store:     st,
		Noosphere: repo,
		Publisher: pub,
		Now:       func() time.Time { return now },
		Delegate: func(_ context.Context, req DelegateRequest) (DelegateResult, error) {
			delegated = append(delegated, req)
			return DelegateResult{
				AgentID:         "local-codex",
				SessionID:       "sess-" + req.OperationID,
				SessionKey:      "local-codex::sess-" + req.OperationID,
				WatchID:         "watch-" + req.OperationID,
				ProjectName:     req.Project,
				Workspace:       req.Workspace,
				AutoRoutedCodex: req.RealmID == "realm_work",
				SensitivityHit:  req.RealmID == "realm_work",
			}, nil
		},
	})

	ctx := context.Background()
	res, err := svc.HandleUtterance(ctx, UtteranceRequest{
		Text:   "帮我看看国联可信空间最近的进度，顺便看看个人投资那个模拟炒股项目今天情况，另外记个待办明天十点找程总对齐",
		Source: "ble_remote",
	})
	if err != nil {
		t.Fatalf("HandleUtterance: %v", err)
	}
	if !res.OK || !res.ShouldSpeak {
		t.Fatalf("expected OK & ShouldSpeak=true for ble_remote, got ok=%v speak=%v", res.OK, res.ShouldSpeak)
	}
	if len(delegated) != 2 {
		t.Fatalf("expected 2 isolated delegated jobs, got %d: %#v", len(delegated), delegated)
	}
	if delegated[0].RealmID != "realm_work" || delegated[0].Project != "国联可信空间" {
		t.Fatalf("expected first job isolated to realm_work/国联可信空间, got %#v", delegated[0])
	}
	if delegated[1].RealmID != "realm_invest" || delegated[1].Project != "stock" {
		t.Fatalf("expected second job isolated to realm_invest/stock, got %#v", delegated[1])
	}
	if res.State.AvatarState != AvatarStateWorking || res.State.Counts.ActiveJobs != 2 {
		t.Fatalf("expected working state with 2 active jobs, got state=%q active=%d", res.State.AvatarState, res.State.Counts.ActiveJobs)
	}
	todos, openCount, err := settingsapi.ListTodos(ctx, st)
	if err != nil || openCount != 1 || !strings.Contains(todos[0].Text, "明天十点找程总对齐") {
		t.Fatalf("expected 1 created todo, got count=%d todos=%#v err=%v", openCount, todos, err)
	}

	// Text source under default remote_voice_only stays silent
	resText, err := svc.HandleUtterance(ctx, UtteranceRequest{
		Text:   "国联人寿那件事我上次怎么拍板的？",
		Source: "text",
	})
	if err != nil {
		t.Fatalf("HandleUtterance text recall: %v", err)
	}
	if resText.ShouldSpeak {
		t.Fatalf("expected text source under remote_voice_only to stay silent")
	}
	if !strings.Contains(resText.SpokenReply, "国联人寿") {
		t.Fatalf("expected Noosphere memory recall in reply, got %q", resText.SpokenReply)
	}
}

func TestL3RedlineHoldAndVerbalResolution(t *testing.T) {
	st := openTestStore(t)
	now := time.Date(2026, 12, 7, 12, 10, 0, 0, time.UTC)
	repo := noosphere.NewRepository(st, func() time.Time { return now })
	seedWorkAndInvestProjects(t, st, repo)

	delegateCalls := 0
	svc := NewService(Options{
		Store:     st,
		Noosphere: repo,
		Now:       func() time.Time { return now },
		Delegate: func(_ context.Context, req DelegateRequest) (DelegateResult, error) {
			delegateCalls++
			return DelegateResult{
				AgentID:     "local-codex",
				SessionID:   "sess-l3",
				SessionKey:  "local-codex::sess-l3",
				WatchID:     "watch-l3",
				ProjectName: req.Project,
			}, nil
		},
	})

	ctx := context.Background()
	res, err := svc.HandleUtterance(ctx, UtteranceRequest{
		Text:   "帮我改生产库配置并立刻发版上线",
		Source: "ble_remote",
	})
	if err != nil {
		t.Fatalf("HandleUtterance L3: %v", err)
	}
	if delegateCalls != 0 {
		t.Fatalf("L3 redline action must NOT auto-execute, got %d calls", delegateCalls)
	}
	if res.State.AvatarState != AvatarStateApproval || len(res.State.PendingDecisions) != 1 {
		t.Fatalf("expected approval state with 1 pending decision, got state=%q len=%d", res.State.AvatarState, len(res.State.PendingDecisions))
	}

	// Verbal approval over BLE remote executes the held L3 action!
	approveRes, err := svc.HandleUtterance(ctx, UtteranceRequest{
		Text:   "同意执行吧",
		Source: "ble_remote",
	})
	if err != nil {
		t.Fatalf("HandleUtterance verbal approve: %v", err)
	}
	if delegateCalls != 1 {
		t.Fatalf("expected held L3 action to execute once after verbal approval, got %d", delegateCalls)
	}
	if len(approveRes.State.PendingDecisions) != 0 || approveRes.State.Counts.ActiveJobs != 1 {
		t.Fatalf("expected 0 pending decisions and 1 running job after approval, got %#v", approveRes.State.Counts)
	}
}

func TestWatchCompletionSilentPolicyAndMeetingSilence(t *testing.T) {
	st := openTestStore(t)
	now := time.Date(2026, 12, 7, 12, 20, 0, 0, time.UTC)
	meetingActive := false
	svc := NewService(Options{
		Store:           st,
		Now:             func() time.Time { return now },
		IsMeetingSilent: func() bool { return meetingActive },
		Delegate: func(_ context.Context, req DelegateRequest) (DelegateResult, error) {
			return DelegateResult{
				AgentID:    "local-codex",
				SessionID:  "s1",
				SessionKey: "local-codex::s1",
				WatchID:    "watch-1",
			}, nil
		},
	})
	ctx := context.Background()

	_, err := svc.HandleUtterance(ctx, UtteranceRequest{
		Text:   "帮我分析一下本周集群告警趋势",
		Source: "ble_remote",
	})
	if err != nil {
		t.Fatalf("HandleUtterance: %v", err)
	}

	// 1. Default remote_voice_only -> background completion is silent toast (ShouldSpeak == false)
	svc.OnWatchCompleted(ctx, WatchCompletion{
		WatchID:      "watch-1",
		State:        "completed",
		ChildKey:     "local-codex::s1",
		ChildTitle:   "集群告警分析",
		ReplySummary: "### 总结\n本周告警下降 32%，仅 1 个磁盘容量预警需要跟进。",
	})
	snap := svc.Snapshot(ctx)
	if snap.AvatarState != AvatarStateBriefing || len(snap.Briefings) != 1 {
		t.Fatalf("expected briefing state with 1 notice, got state=%q notices=%d", snap.AvatarState, len(snap.Briefings))
	}
	if snap.Briefings[0].ShouldSpeak {
		t.Fatalf("expected silent completion toast under remote_voice_only")
	}

	// 2. VoicePolicyAlways -> speaks when not in meeting, muted when in meeting
	always := VoicePolicyAlways
	svc.UpdateSettings(ctx, SettingsPatch{VoicePolicy: &always})
	svc.OnWatchCompleted(ctx, WatchCompletion{
		WatchID:      "watch-2",
		State:        "completed",
		ChildKey:     "local-codex::s2",
		ChildTitle:   "投资复盘",
		ReplySummary: "模拟盘今日跑赢基准 1.4%。",
	})
	snap2 := svc.Snapshot(ctx)
	if !snap2.Briefings[0].ShouldSpeak {
		t.Fatalf("expected spoken completion under VoicePolicyAlways")
	}

	meetingActive = true
	svc.OnWatchCompleted(ctx, WatchCompletion{
		WatchID:      "watch-3",
		State:        "completed",
		ChildKey:     "local-codex::s3",
		ChildTitle:   "会议中完工测试",
		ReplySummary: "会议中应静默。",
	})
	snap3 := svc.Snapshot(ctx)
	if snap3.Briefings[0].ShouldSpeak || !snap3.MeetingSilent {
		t.Fatalf("expected meeting silence to suppress TTS, got speak=%v silent=%v", snap3.Briefings[0].ShouldSpeak, snap3.MeetingSilent)
	}
}

func TestBLERemoteHookAndHTTPHandler(t *testing.T) {
	st := openTestStore(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	h := NewHandler(Options{
		Context:    ctx,
		Store:      st,
		Authorizer: allowAllAuth{},
	})
	svc := h.Service()

	if !svc.HandleRemoteVoiceEvent("recording", map[string]any{"device": "Xiaomi RC"}) {
		t.Fatal("expected Concierge to claim BLE remote event")
	}
	if got := svc.Snapshot(ctx).AvatarState; got != AvatarStateListening {
		t.Fatalf("expected listening state on recording, got %q", got)
	}
	svc.HandleRemoteVoiceEvent("transcript", map[string]any{"text": "切换管家"})
	if got := svc.Snapshot(ctx).ListeningText; got != "切换管家" {
		t.Fatalf("expected live transcript '切换管家', got %q", got)
	}
	svc.HandleRemoteVoiceEvent("done", map[string]any{"text": "切换管家"})
	if err := svc.Close(ctx); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if got := svc.GetSettings(ctx).Skin; got != SkinBot {
		t.Fatalf("expected skin switched to bot via BLE voice, got %q", got)
	}

	// Verify HTTP endpoints
	if !Matches(http.MethodGet, "/api/v1/concierge/state") || !Matches(http.MethodPost, "/api/v1/concierge/utterance") {
		t.Fatal("expected concierge routes to match")
	}
	req := httptest.NewRequest(http.MethodGet, "/api/v1/concierge/state", nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /state failed: %d %s", rec.Code, rec.Body.String())
	}
	var snap LiveState
	if err := json.Unmarshal(rec.Body.Bytes(), &snap); err != nil {
		t.Fatalf("decode LiveState: %v", err)
	}
	if snap.Settings.Skin != SkinBot {
		t.Fatalf("expected HTTP state skin=bot, got %q", snap.Settings.Skin)
	}
}

func TestBoundPersistentStewardContinueAndRotateSession(t *testing.T) {
	st := openTestStore(t)
	ctx := context.Background()
	_, _ = st.UpsertProject(ctx, map[string]any{
		"id":           "proj-pm",
		"project_id":   "proj-pm",
		"source_id":    "local",
		"project_name": "pm",
		"workspace":    "/home/luwei/workspace/glgc/pm",
		"created_at":   "2026-12-07T12:00:00Z",
		"updated_at":   "2026-12-07T12:00:00Z",
	})

	var calls []StewardTurnRequest
	turnSeq := 0
	svc := NewService(Options{
		Store: st,
		SendToSteward: func(_ context.Context, req StewardTurnRequest) (StewardTurnResult, error) {
			calls = append(calls, req)
			if req.ExistingSessionKey != "" && !req.ForceNewSession {
				return StewardTurnResult{
					AgentID:      "local-codex",
					SessionID:    "sess-1",
					SessionKey:   req.ExistingSessionKey,
					SessionTitle: "识海化身 · pm",
					WatchID:      "w-cont",
					CreatedNew:   false,
					ProjectName:  "pm",
				}, nil
			}
			turnSeq++
			sid := "sess-" + string(rune('0'+turnSeq))
			return StewardTurnResult{
				AgentID:      "local-codex",
				SessionID:    sid,
				SessionKey:   "local-codex::" + sid,
				SessionTitle: "识海化身 · pm",
				WatchID:      "w-" + sid,
				CreatedNew:   true,
				ProjectName:  "pm",
			}, nil
		},
	})

	// Verify /targets exposes project pm
	targets := svc.ListTargets(ctx)
	if len(targets.Projects) != 1 || targets.Projects[0].Name != "pm" {
		t.Fatalf("expected project pm in targets, got %#v", targets.Projects)
	}

	// Bind Steward to project pm + local-codex
	projKey, projName, ws, aid := "proj-pm", "pm", "/home/luwei/workspace/glgc/pm", "local-codex"
	svc.UpdateSettings(ctx, SettingsPatch{
		BoundProjectKey:  &projKey,
		BoundProjectName: &projName,
		BoundWorkspace:   &ws,
		BoundAgentID:     &aid,
	})

	// Turn 1: creates sticky session sess-1
	res1, err := svc.HandleUtterance(ctx, UtteranceRequest{Text: "梳理一下可信空间本周重点", Source: "ble_remote"})
	if err != nil || !res1.OK {
		t.Fatalf("turn 1 failed: %v", err)
	}
	if !res1.State.BoundMode || !res1.State.StewardBusy || res1.State.StewardSessionKey != "local-codex::sess-1" {
		t.Fatalf("unexpected turn 1 state: bound=%v busy=%v key=%q", res1.State.BoundMode, res1.State.StewardBusy, res1.State.StewardSessionKey)
	}
	if res1.ShouldSpeak {
		t.Fatalf("expected interim ack to stay quiet before real Steward reply")
	}

	// Steward Agent finishes turn 1 -> speaks real reply via TTS!
	svc.OnWatchCompleted(ctx, WatchCompletion{
		WatchID:      "w-sess-1",
		ParentKey:    ParentKeySteward,
		State:        "completed",
		ChildKey:     "local-codex::sess-1",
		ReplySummary: "本周重点是督促信创中间件压测和11.11监管停报复核。",
	})
	snapAfter1 := svc.Snapshot(ctx)
	if snapAfter1.StewardBusy || snapAfter1.LastReply == nil || !snapAfter1.LastReply.ShouldSpeak {
		t.Fatalf("expected spoken real reply after steward completion, got busy=%v reply=%#v", snapAfter1.StewardBusy, snapAfter1.LastReply)
	}
	if !strings.Contains(snapAfter1.LastReply.Text, "信创中间件") {
		t.Fatalf("expected steward answer text, got %q", snapAfter1.LastReply.Text)
	}

	// Turn 2: continues in EXACT SAME session sess-1 (does NOT open a new session!)
	_, err = svc.HandleUtterance(ctx, UtteranceRequest{Text: "把刚才第二项转成待办", Source: "ble_remote"})
	if err != nil {
		t.Fatalf("turn 2 failed: %v", err)
	}
	if len(calls) != 2 || calls[1].ExistingSessionKey != "local-codex::sess-1" || calls[1].ForceNewSession {
		t.Fatalf("expected turn 2 to continue local-codex::sess-1, got %#v", calls[1])
	}

	// Turn 3: voice command "开启新会话，帮我盘点个人投资" -> rotates to sess-2!
	res3, err := svc.HandleUtterance(ctx, UtteranceRequest{Text: "开启新会话，帮我盘点个人投资", Source: "ble_remote"})
	if err != nil {
		t.Fatalf("turn 3 failed: %v", err)
	}
	if len(calls) != 3 || !calls[2].ForceNewSession || calls[2].Prompt != "帮我盘点个人投资" {
		t.Fatalf("expected turn 3 to force new session with remainder prompt, got %#v", calls[2])
	}
	if res3.State.StewardSessionKey != "local-codex::sess-2" {
		t.Fatalf("expected rotated session key local-codex::sess-2, got %q", res3.State.StewardSessionKey)
	}

	// Standalone "开启新会话" resets sticky session cleanly
	resReset, err := svc.HandleUtterance(ctx, UtteranceRequest{Text: "开启新会话", Source: "ble_remote"})
	if err != nil {
		t.Fatalf("reset failed: %v", err)
	}
	if resReset.State.StewardSessionKey != "" || !resReset.ShouldSpeak {
		t.Fatalf("expected cleared sticky session and spoken confirmation, got key=%q speak=%v", resReset.State.StewardSessionKey, resReset.ShouldSpeak)
	}
}

func TestAgentsMDReadAppendAndPreserveExisting(t *testing.T) {
	st := openTestStore(t)
	ctx := context.Background()
	ws := t.TempDir()
	resv := targetfs.NewResolver(targetfs.ResolverOptions{})

	svc := NewService(Options{
		Store:    st,
		Resolver: resv,
	})
	projName := "项目管理"
	svc.UpdateSettings(ctx, SettingsPatch{
		BoundProjectName: &projName,
		BoundWorkspace:   &ws,
	})

	// 1. Missing initially
	doc0, err := svc.GetAgentsMD(ctx)
	if err != nil {
		t.Fatalf("GetAgentsMD initial: %v", err)
	}
	if !doc0.Bound || doc0.Exists || doc0.HasNoosphereSection {
		t.Fatalf("expected bound=true exists=false, got %#v", doc0)
	}

	// 2. Write custom user content, then append_noosphere preserves original lines!
	saved1, err := svc.SaveAgentsMD(ctx, SaveAgentsMDRequest{
		Content: "# 项目管理\n\n保留我的原有规则。\n",
	})
	if err != nil || !saved1.Exists || saved1.HasNoosphereSection {
		t.Fatalf("expected custom AGENTS.md saved without noosphere section, got %#v err=%v", saved1, err)
	}

	appended, err := svc.SaveAgentsMD(ctx, SaveAgentsMDRequest{Mode: "append_noosphere"})
	if err != nil {
		t.Fatalf("append_noosphere: %v", err)
	}
	if !appended.HasNoosphereSection || !strings.Contains(appended.Content, "保留我的原有规则") || !strings.Contains(appended.Content, "aoa mind") {
		t.Fatalf("expected both preserved user rules and noosphere guidance, got:\n%s", appended.Content)
	}
}

func TestAvatarDisplayModeAndVoiceShortcuts(t *testing.T) {
	st := openTestStore(t)
	pub := &capturePublisher{}
	ctx := context.Background()

	svc := NewService(Options{
		Store:     st,
		Publisher: pub,
	})
	var hookModes []string
	svc.SetOnAvatarDisplayChange(func(mode string) {
		hookModes = append(hookModes, mode)
	})

	// 1. Direct Agent call to mini mode in bottom_left corner
	stMini, err := svc.SetAvatarDisplayMode(ctx, AvatarDisplayRequest{
		Mode:   "mini",
		Corner: "bottom_left",
		Reason: "music playback",
		Source: "agent",
	})
	if err != nil {
		t.Fatalf("SetAvatarDisplayMode mini failed: %v", err)
	}
	if stMini.Mode != AvatarDisplayMini || stMini.Corner != AvatarCornerBottomLeft || !stMini.KeepVoice || stMini.Seq != 1 {
		t.Fatalf("unexpected mini state: %+v", stMini)
	}

	// 2. Status query returns current state without incrementing seq
	stQuery, err := svc.SetAvatarDisplayMode(ctx, AvatarDisplayRequest{Mode: "status"})
	if err != nil || stQuery.Mode != AvatarDisplayMini || stQuery.Seq != 1 {
		t.Fatalf("unexpected status query: %+v err=%v", stQuery, err)
	}

	// 3. Invalid mode returns explicit error
	if _, err := svc.SetAvatarDisplayMode(ctx, AvatarDisplayRequest{Mode: "bogus"}); err == nil {
		t.Fatalf("expected error for invalid avatar display mode")
	}

	// 4. Voice shortcuts switch between hidden, mini, and fullscreen with 0ms local reply
	resHide, err := svc.HandleUtterance(ctx, UtteranceRequest{Text: "把化身藏起来", Source: "holo_voice", VoiceMode: true})
	if err != nil || !resHide.ShouldSpeak || resHide.State.AvatarDisplayMode != AvatarDisplayHidden {
		t.Fatalf("expected hidden shortcut reply, got %+v err=%v", resHide, err)
	}
	resFull, err := svc.HandleUtterance(ctx, UtteranceRequest{Text: "回到全屏", Source: "holo_voice", VoiceMode: true})
	if err != nil || !resFull.ShouldSpeak || resFull.State.AvatarDisplayMode != AvatarDisplayFullscreen {
		t.Fatalf("expected fullscreen shortcut reply, got %+v err=%v", resFull, err)
	}
	resMini, err := svc.HandleUtterance(ctx, UtteranceRequest{Text: "缩到角落", Source: "holo_voice", VoiceMode: true})
	if err != nil || !resMini.ShouldSpeak || resMini.State.AvatarDisplayMode != AvatarDisplayMini {
		t.Fatalf("expected mini shortcut reply, got %+v err=%v", resMini, err)
	}

	if len(hookModes) != 4 || hookModes[0] != AvatarDisplayMini || hookModes[1] != AvatarDisplayHidden || hookModes[2] != AvatarDisplayFullscreen || hookModes[3] != AvatarDisplayMini {
		t.Fatalf("unexpected hook mode sequence: %v", hookModes)
	}

	// Verify transient concierge.avatar_display events were emitted.
	pub.mu.Lock()
	defer pub.mu.Unlock()
	displayEvents := 0
	for _, evType := range pub.events {
		if evType == "concierge.avatar_display" {
			displayEvents++
		}
	}
	if displayEvents != 4 {
		t.Fatalf("expected 4 concierge.avatar_display events, got %d", displayEvents)
	}
}

func TestConciergeFailedLoadNeverOverwritesPersistedSettings(t *testing.T) {
	st := openTestStore(t)
	ctx := context.Background()

	// Seed bound settings directly in SQLite as if persisted from a previous run.
	seeded := DefaultSettings()
	seeded.BoundAgentID = "ssh-antigravity-ssh-test"
	seeded.BoundWorkspace = "/home/luwei/.astrorder/noosphere-realms/work"
	seeded.StewardSessionKey = "ssh-antigravity-ssh-test::sess-work-1"
	seeded.ActiveRealmID = "realm_work"
	seeded.RealmSessionKeys = map[string]string{"realm_work": seeded.StewardSessionKey}
	if err := st.SetPreference(ctx, PrefSettings, seeded, true); err != nil {
		t.Fatalf("seed PrefSettings: %v", err)
	}

	svc := NewService(Options{Store: st})

	// Simulate an aborted first read during startup/shutdown with a canceled context.
	canceledCtx, cancel := context.WithCancel(ctx)
	cancel()
	snapErr := svc.Snapshot(canceledCtx)
	if snapErr.BoundMode {
		t.Fatalf("expected unloaded snapshot under canceled ctx, got bound=%v", snapErr.BoundMode)
	}

	// A proactive briefing arriving while unloaded must NEVER overwrite durable PrefSettings!
	svc.PushProactiveNotice(canceledCtx, "briefing", "晚间简报", "测试", "realm_work", nil)

	// Next healthy Snapshot must retry loading from SQLite and recover full bound settings!
	snapOK := svc.Snapshot(ctx)
	if !snapOK.BoundMode || snapOK.Settings.BoundAgentID != seeded.BoundAgentID || snapOK.StewardSessionKey != seeded.StewardSessionKey {
		t.Fatalf("persisted bound settings were lost or not reloaded: %+v", snapOK)
	}
	if snapOK.RealmSessionKeys["realm_work"] != seeded.StewardSessionKey {
		t.Fatalf("realm_session_keys lost: %+v", snapOK.RealmSessionKeys)
	}
}

// NS-12: Verify Concierge HTTP routes fail-closed when Authorizer is nil or rejects requests.
func TestConciergeHTTPAuthFailClosed(t *testing.T) {
	st := openTestStore(t)

	// 1. Nil Authorizer MUST return 503 Service Unavailable (never fail-open).
	hNil := NewHandler(Options{Store: st})
	for _, tc := range []struct {
		method string
		path   string
		body   string
	}{
		{http.MethodGet, BasePath + "/state", ""},
		{http.MethodGet, BasePath + "/settings", ""},
		{http.MethodPost, BasePath + "/utterance", `{"text":"hello"}`},
	} {
		rec := httptest.NewRecorder()
		hNil.ServeHTTP(rec, httptest.NewRequest(tc.method, tc.path, strings.NewReader(tc.body)))
		if rec.Code != http.StatusServiceUnavailable {
			t.Fatalf("%s %s with nil authorizer: got %d (%s), want 503", tc.method, tc.path, rec.Code, rec.Body.String())
		}
	}

	// 2. Denying Authorizer returns 401 Unauthorized.
	hDeny := NewHandler(Options{Store: st, Authorizer: denyAllAuth{}})
	recDeny := httptest.NewRecorder()
	hDeny.ServeHTTP(recDeny, httptest.NewRequest(http.MethodGet, BasePath+"/state", nil))
	if recDeny.Code != http.StatusUnauthorized {
		t.Fatalf("GET /state with deny authorizer: got %d (%s), want 401", recDeny.Code, recDeny.Body.String())
	}

	// 3. Valid Authorizer succeeds with 200 OK.
	hOK := NewHandler(Options{Store: st, Authorizer: allowAllAuth{}})
	recOK := httptest.NewRecorder()
	hOK.ServeHTTP(recOK, httptest.NewRequest(http.MethodGet, BasePath+"/state", nil))
	if recOK.Code != http.StatusOK {
		t.Fatalf("GET /state with allow authorizer: got %d (%s), want 200", recOK.Code, recOK.Body.String())
	}
}
