package concierge

import (
	"context"
	"encoding/json"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"astrorder.dev/app-server/internal/application"
	"astrorder.dev/app-server/internal/store"
)

type progressRecordingPublisher struct {
	mu       sync.Mutex
	events   []string
	progress []ProgressCueSnapshot
}

func (p *progressRecordingPublisher) Publish(_ context.Context, eventType string, data map[string]any) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.events = append(p.events, eventType)
	if eventType == "concierge.progress" {
		raw, err := json.Marshal(data)
		if err == nil {
			var cue ProgressCueSnapshot
			if json.Unmarshal(raw, &cue) == nil {
				p.progress = append(p.progress, cue)
			}
		}
	}
	return nil
}

func (p *progressRecordingPublisher) ProgressCues() []ProgressCueSnapshot {
	p.mu.Lock()
	defer p.mu.Unlock()
	out := make([]ProgressCueSnapshot, len(p.progress))
	copy(out, p.progress)
	return out
}

func waitForProgressCount(t *testing.T, pub *progressRecordingPublisher, want int, timeout time.Duration) []ProgressCueSnapshot {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		cues := pub.ProgressCues()
		if len(cues) >= want {
			return cues
		}
		time.Sleep(10 * time.Millisecond)
	}
	return pub.ProgressCues()
}

func newBoundVoiceTestService(t *testing.T, pub EventPublisher, isMeetingSilent func() bool) (*Service, *store.Store, *[]StewardTurnRequest) {
	t.Helper()
	st := openTestStore(t)
	var calls []StewardTurnRequest
	turnSeq := 0
	svc := NewService(Options{
		Store:           st,
		Publisher:       pub,
		IsMeetingSilent: isMeetingSilent,
		SendToSteward: func(_ context.Context, req StewardTurnRequest) (StewardTurnResult, error) {
			calls = append(calls, req)
			turnSeq++
			sid := "sess-vp-" + string(rune('0'+turnSeq))
			if req.ExistingSessionKey != "" && !req.ForceNewSession {
				return StewardTurnResult{
					AgentID:      "antigravity",
					SessionID:    "sess-vp-1",
					SessionKey:   req.ExistingSessionKey,
					SessionTitle: "常驻总控",
					WatchID:      "watch-" + req.OperationID,
					CreatedNew:   false,
					ProjectName:  "个人桌面",
				}, nil
			}
			return StewardTurnResult{
				AgentID:      "antigravity",
				SessionID:    sid,
				SessionKey:   "antigravity::" + sid,
				SessionTitle: "常驻总控",
				WatchID:      "watch-" + req.OperationID,
				CreatedNew:   true,
				ProjectName:  "个人桌面",
			}, nil
		},
	})
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = svc.Close(ctx)
	})

	projName, ws, aid := "个人桌面", "/workspace/desktop", "antigravity"
	svc.UpdateSettings(context.Background(), SettingsPatch{
		BoundProjectName: &projName,
		BoundWorkspace:   &ws,
		BoundAgentID:     &aid,
	})
	return svc, st, &calls
}

func TestVoiceProgressMultiStepBilibiliFlowAndCompletionCleanup(t *testing.T) {
	pub := &progressRecordingPublisher{}
	svc, _, calls := newBoundVoiceTestService(t, pub, nil)
	svc.SetVoiceProgressTimings(VoiceProgressTimings{
		FirstToolDelay:     70 * time.Millisecond,
		ThinkingOnlyDelay:  200 * time.Millisecond,
		MinStageChangeGap:  110 * time.Millisecond,
		SameStageHeartbeat: 260 * time.Millisecond,
		MaxCuesPerTurn:     4,
	})

	ctx := context.Background()
	res, err := svc.HandleUtterance(ctx, UtteranceRequest{
		Text:   "请帮我打开哔哩哔哩一下",
		Source: "holo_voice",
	})
	if err != nil || !res.OK {
		t.Fatalf("HandleUtterance failed: %v", err)
	}
	if len(*calls) != 1 || !(*calls)[0].VoiceMode {
		t.Fatalf("expected 1 voice-mode steward call, got %#v", *calls)
	}
	opID := (*calls)[0].OperationID
	watchID := "watch-" + opID
	ackReplyID := res.State.LastReply.ID
	ackReplyText := res.State.LastReply.Text

	// Step 1 (t ~10ms): fast skill read under FirstToolDelay -> coalesced, not spoken yet
	svc.OnWatchProgress(ctx, WatchActivity{
		TurnID:     opID,
		WatchID:    watchID,
		ParentKey:  ParentKeySteward,
		ChildKey:   res.State.StewardSessionKey,
		ActivityID: "call-1",
		Kind:       "tool",
		ToolName:   "read_file",
		Path:       "/home/luwei/.gemini/config/skills/astrorder-desktop-control/SKILL.md",
	})
	time.Sleep(20 * time.Millisecond)
	if got := len(pub.ProgressCues()); got != 0 {
		t.Fatalf("expected 0 cues during FirstToolDelay window, got %d", got)
	}

	// Step 2 (t ~20ms): check env replaces pending load_skill before FirstToolDelay fires
	svc.OnWatchProgress(ctx, WatchActivity{
		TurnID:     opID,
		WatchID:    watchID,
		ParentKey:  ParentKeySteward,
		ChildKey:   res.State.StewardSessionKey,
		ActivityID: "call-2",
		Kind:       "command",
		ToolName:   "run_command",
		Command:    "where chrome",
	})

	// Wait for FirstToolDelay (~70ms from start) -> should emit inspect_env cue!
	cues := waitForProgressCount(t, pub, 1, 500*time.Millisecond)
	if len(cues) != 1 {
		t.Fatalf("expected 1 cue after FirstToolDelay, got %d: %#v", len(cues), cues)
	}
	if cues[0].Stage != "inspect_env" || cues[0].Text != "正在检查电脑环境，稍等一下。" {
		t.Fatalf("unexpected cue 1: %#v", cues[0])
	}
	if !cues[0].ShouldSpeak || cues[0].MobileShouldSpeak || cues[0].Seq != 1 {
		t.Fatalf("unexpected cue 1 speak routing/seq: %#v", cues[0])
	}

	// Snapshot during busy turn exposes ProgressCue and NEVER overwrites lastReply!
	midSnap := svc.Snapshot(ctx)
	if midSnap.ProgressCue == nil || midSnap.ProgressCue.ID != cues[0].ID {
		t.Fatalf("expected Snapshot.ProgressCue during busy turn, got %#v", midSnap.ProgressCue)
	}
	if midSnap.LastReply == nil || midSnap.LastReply.ID != ackReplyID || midSnap.LastReply.Text != ackReplyText {
		t.Fatalf("progress cue must never overwrite lastReply: got %#v want id=%q", midSnap.LastReply, ackReplyID)
	}

	// Step 3 (immediately after cue 1, inside MinStageChangeGap): open bilibili -> held until cooldown
	svc.OnWatchProgress(ctx, WatchActivity{
		TurnID:     opID,
		WatchID:    watchID,
		ParentKey:  ParentKeySteward,
		ChildKey:   res.State.StewardSessionKey,
		ActivityID: "call-3",
		Kind:       "command",
		ToolName:   "run_command",
		Command:    "powershell.exe -Command Start-Process https://www.bilibili.com",
	})
	time.Sleep(35 * time.Millisecond)
	if got := len(pub.ProgressCues()); got != 1 {
		t.Fatalf("cooldown must suppress rapid back-to-back cue, got %d cues", got)
	}

	// Wait for MinStageChangeGap (~110ms after cue 1) -> emits execute_action cue for Bilibili!
	cues = waitForProgressCount(t, pub, 2, 500*time.Millisecond)
	if len(cues) != 2 {
		t.Fatalf("expected 2 cues after cooldown, got %d: %#v", len(cues), cues)
	}
	if cues[1].Stage != "execute_action" || cues[1].Text != "正在帮你打开哔哩哔哩，马上好。" || cues[1].Seq != 2 {
		t.Fatalf("unexpected cue 2: %#v", cues[1])
	}

	// Turn completes -> cancels pending heartbeat timer, clears ProgressCue, sets final spoken LastReply
	svc.OnWatchCompleted(ctx, WatchCompletion{
		WatchID:      watchID,
		ParentKey:    ParentKeySteward,
		State:        "completed",
		ChildKey:     res.State.StewardSessionKey,
		ReplySummary: "已经帮你打开哔哩哔哩首页了。",
	})

	doneSnap := svc.Snapshot(ctx)
	if doneSnap.StewardBusy {
		t.Fatalf("expected StewardBusy=false after completion")
	}
	if doneSnap.ProgressCue != nil {
		t.Fatalf("expected ProgressCue cleared on completion, got %#v", doneSnap.ProgressCue)
	}
	if doneSnap.LastReply == nil || !strings.Contains(doneSnap.LastReply.Text, "哔哩哔哩首页") || !doneSnap.LastReply.ShouldSpeak {
		t.Fatalf("expected final spoken reply, got %#v", doneSnap.LastReply)
	}

	// Ensure no phantom heartbeat fires after completion
	time.Sleep(320 * time.Millisecond)
	if got := len(pub.ProgressCues()); got != 2 {
		t.Fatalf("expected no cues after turn completion, got %d", got)
	}
}

func TestVoiceProgressFastTurnEmitsZeroCues(t *testing.T) {
	pub := &progressRecordingPublisher{}
	svc, _, calls := newBoundVoiceTestService(t, pub, nil)
	svc.SetVoiceProgressTimings(VoiceProgressTimings{
		FirstToolDelay:     150 * time.Millisecond,
		ThinkingOnlyDelay:  300 * time.Millisecond,
		MinStageChangeGap:  100 * time.Millisecond,
		SameStageHeartbeat: 400 * time.Millisecond,
		MaxCuesPerTurn:     4,
	})

	ctx := context.Background()
	res, err := svc.HandleUtterance(ctx, UtteranceRequest{
		Text:   "帮我查下当前目录",
		Source: "ble_remote",
	})
	if err != nil {
		t.Fatalf("HandleUtterance: %v", err)
	}
	opID := (*calls)[0].OperationID
	watchID := "watch-" + opID

	svc.OnWatchProgress(ctx, WatchActivity{
		TurnID:     opID,
		WatchID:    watchID,
		ParentKey:  ParentKeySteward,
		ChildKey:   res.State.StewardSessionKey,
		ActivityID: "fast-1",
		Kind:       "tool",
		ToolName:   "list_dir",
	})
	time.Sleep(30 * time.Millisecond)
	svc.OnWatchCompleted(ctx, WatchCompletion{
		WatchID:      watchID,
		ParentKey:    ParentKeySteward,
		State:        "completed",
		ChildKey:     res.State.StewardSessionKey,
		ReplySummary: "目录下有 3 个文件。",
	})

	time.Sleep(220 * time.Millisecond)
	if got := len(pub.ProgressCues()); got != 0 {
		t.Fatalf("fast turn must emit 0 cues, got %d: %#v", got, pub.ProgressCues())
	}
}

func TestVoiceProgressNonVoiceTextTurnEmitsZeroCues(t *testing.T) {
	pub := &progressRecordingPublisher{}
	svc, _, calls := newBoundVoiceTestService(t, pub, nil)
	always := VoicePolicyAlways
	svc.UpdateSettings(context.Background(), SettingsPatch{VoicePolicy: &always})
	svc.SetVoiceProgressTimings(VoiceProgressTimings{
		FirstToolDelay:     20 * time.Millisecond,
		ThinkingOnlyDelay:  40 * time.Millisecond,
		MinStageChangeGap:  20 * time.Millisecond,
		SameStageHeartbeat: 60 * time.Millisecond,
		MaxCuesPerTurn:     4,
	})

	ctx := context.Background()
	res, err := svc.HandleUtterance(ctx, UtteranceRequest{
		Text:      "帮我查一下代码结构",
		Source:    "text",
		VoiceMode: false,
	})
	if err != nil {
		t.Fatalf("HandleUtterance: %v", err)
	}
	if (*calls)[0].VoiceMode {
		t.Fatalf("expected VoiceMode=false for text source")
	}
	opID := (*calls)[0].OperationID

	svc.OnWatchProgress(ctx, WatchActivity{
		TurnID:     opID,
		WatchID:    "watch-" + opID,
		ParentKey:  ParentKeySteward,
		ChildKey:   res.State.StewardSessionKey,
		ActivityID: "txt-1",
		Kind:       "command",
		ToolName:   "run_command",
		Command:    "go test ./...",
	})
	time.Sleep(100 * time.Millisecond)
	if got := len(pub.ProgressCues()); got != 0 {
		t.Fatalf("non-voice text turn must emit 0 cues even under VoicePolicyAlways, got %d", got)
	}
}

func TestVoiceProgressMutedAndMeetingSilentSuppressCues(t *testing.T) {
	// 1. Muted before turn start
	pub1 := &progressRecordingPublisher{}
	svc1, _, calls1 := newBoundVoiceTestService(t, pub1, nil)
	muted := VoicePolicyMuted
	svc1.UpdateSettings(context.Background(), SettingsPatch{VoicePolicy: &muted})
	svc1.SetVoiceProgressTimings(VoiceProgressTimings{
		FirstToolDelay:    20 * time.Millisecond,
		ThinkingOnlyDelay: 40 * time.Millisecond,
	})
	ctx := context.Background()
	res1, err := svc1.HandleUtterance(ctx, UtteranceRequest{Text: "打开哔哩哔哩", Source: "holo_voice"})
	if err != nil {
		t.Fatalf("HandleUtterance muted: %v", err)
	}
	svc1.OnWatchProgress(ctx, WatchActivity{
		TurnID:    (*calls1)[0].OperationID,
		WatchID:   "watch-" + (*calls1)[0].OperationID,
		ParentKey: ParentKeySteward,
		ChildKey:  res1.State.StewardSessionKey,
		Kind:      "command",
		Command:   "Start-Process https://www.bilibili.com",
	})
	time.Sleep(80 * time.Millisecond)
	if got := len(pub1.ProgressCues()); got != 0 {
		t.Fatalf("muted policy must emit 0 cues, got %d", got)
	}

	// 2. Meeting silent starts mid-turn
	var meetingSilent atomic.Bool
	pub2 := &progressRecordingPublisher{}
	svc2, _, calls2 := newBoundVoiceTestService(t, pub2, func() bool { return meetingSilent.Load() })
	svc2.SetVoiceProgressTimings(VoiceProgressTimings{
		FirstToolDelay:    40 * time.Millisecond,
		ThinkingOnlyDelay: 80 * time.Millisecond,
	})
	res2, err := svc2.HandleUtterance(ctx, UtteranceRequest{Text: "打开哔哩哔哩", Source: "ble_remote"})
	if err != nil {
		t.Fatalf("HandleUtterance meeting: %v", err)
	}
	meetingSilent.Store(true)
	svc2.OnWatchProgress(ctx, WatchActivity{
		TurnID:    (*calls2)[0].OperationID,
		WatchID:   "watch-" + (*calls2)[0].OperationID,
		ParentKey: ParentKeySteward,
		ChildKey:  res2.State.StewardSessionKey,
		Kind:      "command",
		Command:   "Start-Process https://www.bilibili.com",
	})
	time.Sleep(100 * time.Millisecond)
	if got := len(pub2.ProgressCues()); got != 0 {
		t.Fatalf("meeting silent must suppress cues, got %d", got)
	}
}

func TestVoiceProgressSourceSpeakRoutingAndMobileNewSession(t *testing.T) {
	// 1. mobile_pwa with VoiceMode: true -> MobileShouldSpeak=true, ShouldSpeak=false
	pubMobile := &progressRecordingPublisher{}
	svcMobile, _, callsMobile := newBoundVoiceTestService(t, pubMobile, nil)
	svcMobile.SetVoiceProgressTimings(VoiceProgressTimings{
		FirstToolDelay:     25 * time.Millisecond,
		ThinkingOnlyDelay:  150 * time.Millisecond,
		MinStageChangeGap:  40 * time.Millisecond,
		SameStageHeartbeat: 200 * time.Millisecond,
		MaxCuesPerTurn:     4,
	})
	ctx := context.Background()
	resM, err := svcMobile.HandleUtterance(ctx, UtteranceRequest{
		Text:      "开启新会话，帮我查一下流水线状态",
		Source:    "mobile_pwa",
		VoiceMode: true,
	})
	if err != nil {
		t.Fatalf("HandleUtterance mobile new session: %v", err)
	}
	if len(*callsMobile) != 1 || !(*callsMobile)[0].VoiceMode || !(*callsMobile)[0].ForceNewSession {
		t.Fatalf("expected voice-mode new-session call preserved for mobile_pwa, got %#v", *callsMobile)
	}
	opID := (*callsMobile)[0].OperationID
	svcMobile.OnWatchProgress(ctx, WatchActivity{
		TurnID:    opID,
		WatchID:   "watch-" + opID,
		ParentKey: ParentKeySteward,
		ChildKey:  resM.State.StewardSessionKey,
		Kind:      "command",
		Command:   "astrorder-agent gitlab pipelines --status running",
	})
	cuesM := waitForProgressCount(t, pubMobile, 1, 300*time.Millisecond)
	if len(cuesM) != 1 {
		t.Fatalf("expected 1 mobile progress cue, got %d", len(cuesM))
	}
	if cuesM[0].ShouldSpeak || !cuesM[0].MobileShouldSpeak || cuesM[0].Stage != "ci_ops" {
		t.Fatalf("expected MobileShouldSpeak=true, ShouldSpeak=false, stage=ci_ops; got %#v", cuesM[0])
	}

	// Standalone session reset stops active progress tracker cleanly
	if _, err := svcMobile.HandleUtterance(ctx, UtteranceRequest{Text: "开启新会话", Source: "mobile_pwa", VoiceMode: true}); err != nil {
		t.Fatalf("reset utterance failed: %v", err)
	}
	if snap := svcMobile.Snapshot(ctx); snap.ProgressCue != nil {
		t.Fatalf("expected ProgressCue cleared on session reset, got %#v", snap.ProgressCue)
	}
	time.Sleep(240 * time.Millisecond)
	if got := len(pubMobile.ProgressCues()); got != 1 {
		t.Fatalf("expected no further cues after session reset, got %d", got)
	}

	// 2. ble_remote -> ShouldSpeak=true, MobileShouldSpeak=false
	pubBLE := &progressRecordingPublisher{}
	svcBLE, _, callsBLE := newBoundVoiceTestService(t, pubBLE, nil)
	svcBLE.SetVoiceProgressTimings(VoiceProgressTimings{
		FirstToolDelay:    25 * time.Millisecond,
		ThinkingOnlyDelay: 150 * time.Millisecond,
	})
	resB, err := svcBLE.HandleUtterance(ctx, UtteranceRequest{
		Text:   "帮我查资料",
		Source: "ble_remote",
	})
	if err != nil {
		t.Fatalf("HandleUtterance ble_remote: %v", err)
	}
	svcBLE.OnWatchProgress(ctx, WatchActivity{
		TurnID:    (*callsBLE)[0].OperationID,
		WatchID:   "watch-" + (*callsBLE)[0].OperationID,
		ParentKey: ParentKeySteward,
		ChildKey:  resB.State.StewardSessionKey,
		Kind:      "tool",
		ToolName:  "search_web",
		Query:     "Go 1.24",
	})
	cuesB := waitForProgressCount(t, pubBLE, 1, 300*time.Millisecond)
	if len(cuesB) != 1 || !cuesB[0].ShouldSpeak || cuesB[0].MobileShouldSpeak || cuesB[0].Stage != "web_search" {
		t.Fatalf("expected ShouldSpeak=true, MobileShouldSpeak=false, stage=web_search; got %#v", cuesB)
	}
}

func TestVoiceProgressApprovalImmediateAndDeduplicated(t *testing.T) {
	pub := &progressRecordingPublisher{}
	svc, _, calls := newBoundVoiceTestService(t, pub, nil)
	svc.SetVoiceProgressTimings(VoiceProgressTimings{
		FirstToolDelay:     500 * time.Millisecond, // long delay to verify approval bypasses it!
		ThinkingOnlyDelay:  800 * time.Millisecond,
		MinStageChangeGap:  500 * time.Millisecond,
		SameStageHeartbeat: 1 * time.Second,
		MaxCuesPerTurn:     4,
	})

	ctx := context.Background()
	res, err := svc.HandleUtterance(ctx, UtteranceRequest{
		Text:   "帮我清理缓存",
		Source: "holo_voice",
	})
	if err != nil {
		t.Fatalf("HandleUtterance: %v", err)
	}
	opID := (*calls)[0].OperationID
	watchID := "watch-" + opID

	svc.OnWatchProgress(ctx, WatchActivity{
		TurnID:     opID,
		WatchID:    watchID,
		ParentKey:  ParentKeySteward,
		ChildKey:   res.State.StewardSessionKey,
		ActivityID: "appr-1",
		Kind:       "approval",
		Title:      "执行删除命令",
		Summary:    "rm -rf /tmp/cache",
	})
	// Immediate emission (no waiting for FirstToolDelay!)
	cues := pub.ProgressCues()
	if len(cues) != 1 || cues[0].Stage != "approval" || cues[0].Text != "有一步操作需要你确认一下。" {
		t.Fatalf("expected immediate approval cue, got %#v", cues)
	}

	// Duplicate same approval ID is suppressed
	svc.OnWatchProgress(ctx, WatchActivity{
		TurnID:     opID,
		WatchID:    watchID,
		ParentKey:  ParentKeySteward,
		ChildKey:   res.State.StewardSessionKey,
		ActivityID: "appr-1",
		Kind:       "approval",
		Title:      "执行删除命令",
	})
	if got := len(pub.ProgressCues()); got != 1 {
		t.Fatalf("duplicate approval ID should not emit twice, got %d", got)
	}

	// Distinct approval ID bypasses cooldown once
	svc.OnWatchProgress(ctx, WatchActivity{
		TurnID:     opID,
		WatchID:    watchID,
		ParentKey:  ParentKeySteward,
		ChildKey:   res.State.StewardSessionKey,
		ActivityID: "appr-2",
		Kind:       "approval",
		Title:      "再次确认",
	})
	cues = pub.ProgressCues()
	if len(cues) != 2 {
		t.Fatalf("distinct approval ID should bypass cooldown, got %d", len(cues))
	}
	if cues[1].Text == cues[0].Text {
		t.Fatalf("must never repeat exact previous cue text verbatim: %q", cues[1].Text)
	}
}

func TestVoiceProgressPureThinkingFallback(t *testing.T) {
	pub := &progressRecordingPublisher{}
	svc, _, calls := newBoundVoiceTestService(t, pub, nil)
	svc.SetVoiceProgressTimings(VoiceProgressTimings{
		FirstToolDelay:     30 * time.Millisecond,
		ThinkingOnlyDelay:  80 * time.Millisecond,
		MinStageChangeGap:  50 * time.Millisecond,
		SameStageHeartbeat: 120 * time.Millisecond,
		MaxCuesPerTurn:     4,
	})

	ctx := context.Background()
	res, err := svc.HandleUtterance(ctx, UtteranceRequest{
		Text:   "帮我分析一下今年架构演进思路",
		Source: "holo_voice",
	})
	if err != nil {
		t.Fatalf("HandleUtterance: %v", err)
	}
	opID := (*calls)[0].OperationID
	svc.OnWatchProgress(ctx, WatchActivity{
		TurnID:    opID,
		WatchID:   "watch-" + opID,
		ParentKey: ParentKeySteward,
		ChildKey:  res.State.StewardSessionKey,
		Kind:      "thinking",
		Summary:   "思考架构演进...",
	})

	// Before ThinkingOnlyDelay -> 0 cues
	time.Sleep(35 * time.Millisecond)
	if got := len(pub.ProgressCues()); got != 0 {
		t.Fatalf("expected 0 cues before ThinkingOnlyDelay, got %d", got)
	}

	// After ThinkingOnlyDelay -> 1 gentle thinking cue
	cues := waitForProgressCount(t, pub, 1, 300*time.Millisecond)
	if len(cues) != 1 || cues[0].Stage != "thinking" || cues[0].Text != "我在整理思路，马上回答你。" {
		t.Fatalf("expected 1 gentle thinking cue, got %#v", cues)
	}

	// Wait longer than SameStageHeartbeat -> pure thinking stays at 1 cue
	time.Sleep(180 * time.Millisecond)
	if got := len(pub.ProgressCues()); got != 1 {
		t.Fatalf("pure thinking must emit only 1 cue, got %d", got)
	}
}

func TestVoiceProgressHeartbeatMaxCapAndNeverPersistedToSQLite(t *testing.T) {
	st := openTestStore(t)
	hub := application.NewEventHub(st)
	subCh, unsub := hub.Subscribe()
	defer unsub()

	var calls []StewardTurnRequest
	svc := NewService(Options{
		Store:     st,
		Publisher: hub,
		SendToSteward: func(_ context.Context, req StewardTurnRequest) (StewardTurnResult, error) {
			calls = append(calls, req)
			return StewardTurnResult{
				AgentID:     "codex",
				SessionID:   "sess-build",
				SessionKey:  "codex::sess-build",
				WatchID:     "watch-" + req.OperationID,
				CreatedNew:  true,
				ProjectName: "Astrorder",
			}, nil
		},
	})
	defer func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = svc.Close(ctx)
	}()

	projName, ws, aid := "Astrorder", "/workspace/astrorder", "codex"
	svc.UpdateSettings(context.Background(), SettingsPatch{
		BoundProjectName: &projName,
		BoundWorkspace:   &ws,
		BoundAgentID:     &aid,
	})
	svc.SetVoiceProgressTimings(VoiceProgressTimings{
		FirstToolDelay:           25 * time.Millisecond,
		ThinkingOnlyDelay:        200 * time.Millisecond,
		MinStageChangeGap:        30 * time.Millisecond,
		SameStageHeartbeat:       45 * time.Millisecond,
		MaxConsecutiveHeartbeats: 2,
		MaxCuesPerTurn:           3,
	})

	ctx := context.Background()
	res, err := svc.HandleUtterance(ctx, UtteranceRequest{
		Text:   "帮我跑一下后端构建和测试",
		Source: "holo_voice",
	})
	if err != nil {
		t.Fatalf("HandleUtterance: %v", err)
	}
	opID := calls[0].OperationID
	svc.OnWatchProgress(ctx, WatchActivity{
		TurnID:    opID,
		WatchID:   "watch-" + opID,
		ParentKey: ParentKeySteward,
		ChildKey:  res.State.StewardSessionKey,
		Kind:      "command",
		ToolName:  "run_command",
		Command:   "go test ./...",
	})

	var received []ProgressCueSnapshot
	deadline := time.After(600 * time.Millisecond)
collectLoop:
	for len(received) < 3 {
		select {
		case ev := <-subCh:
			if ev != nil && ev.Type == "concierge.progress" {
				if ev.Cursor != 0 {
					t.Fatalf("concierge.progress must be transient (cursor=0), got cursor=%d", ev.Cursor)
				}
				raw, _ := json.Marshal(ev.Data)
				var cue ProgressCueSnapshot
				_ = json.Unmarshal(raw, &cue)
				received = append(received, cue)
			}
		case <-deadline:
			break collectLoop
		}
	}
	if len(received) != 3 {
		t.Fatalf("expected exactly 3 cues (MaxCuesPerTurn=3), got %d: %#v", len(received), received)
	}
	if received[0].Text != "正在运行构建和测试，请稍候。" {
		t.Fatalf("unexpected initial build_test cue: %#v", received[0])
	}
	for i := 1; i < len(received); i++ {
		if received[i].Text == received[i-1].Text {
			t.Fatalf("consecutive cues must never repeat verbatim: [%d]=%q [%d]=%q", i-1, received[i-1].Text, i, received[i].Text)
		}
	}

	// Ensure no 4th cue arrives past MaxCuesPerTurn
	select {
	case ev := <-subCh:
		if ev != nil && ev.Type == "concierge.progress" {
			t.Fatalf("exceeded MaxCuesPerTurn cap: %#v", ev.Data)
		}
	case <-time.After(110 * time.Millisecond):
	}

	// Verify ZERO concierge.progress rows were written to SQLite!
	if !store.IsTransientEvent("concierge.progress") {
		t.Fatal("store.IsTransientEvent(\"concierge.progress\") must be true")
	}
	row, err := st.QueryRow(ctx, "SELECT count(*) AS cnt FROM events WHERE type='concierge.progress'")
	if err != nil {
		t.Fatalf("query events table: %v", err)
	}
	if cnt, ok := row["cnt"].(int64); !ok || cnt != 0 {
		t.Fatalf("concierge.progress must NEVER enter SQLite events table, got %#v", row)
	}
}

func TestVoiceProgressRealChineseSummariesAndLongMultiStepFlow(t *testing.T) {
	pub := &progressRecordingPublisher{}
	svc, _, calls := newBoundVoiceTestService(t, pub, nil)
	svc.SetVoiceProgressTimings(VoiceProgressTimings{
		FirstToolDelay:           20 * time.Millisecond,
		ThinkingOnlyDelay:        200 * time.Millisecond,
		MinStageChangeGap:        30 * time.Millisecond,
		SameStageHeartbeat:       150 * time.Millisecond,
		MaxConsecutiveHeartbeats: 1,
		MaxCuesPerTurn:           10,
	})

	ctx := context.Background()
	res, err := svc.HandleUtterance(ctx, UtteranceRequest{
		Text:   "帮我换一个主题的歌，播放一些dj音乐",
		Source: "holo_voice",
	})
	if err != nil {
		t.Fatalf("HandleUtterance: %v", err)
	}
	opID := (*calls)[0].OperationID
	watchID := "watch-" + opID

	steps := []struct {
		id      string
		cmd     string
		summary string
		want    string
	}{
		{"live:54", "astrorder-agent ext call desktop-control snapshot", "查看桌面和网易云音乐界面", "正在查看桌面和网易云音乐界面。"},
		{"live:56", "astrorder-agent ext call desktop-control app --param mode=switch", "切换到网易云音乐窗口", "正在切换到网易云音乐窗口。"},
		{"live:58", "astrorder-agent ext call desktop-control type --param text=DJ", "在网易云音乐搜索 DJ 音乐", "正在网易云音乐搜索 DJ 音乐。"},
		{"live:64", "astrorder-agent ext call desktop-control click --param loc=1996,1294", "点击播放劲爆DJ热播歌单", "正在点击播放劲爆DJ热播歌单。"},
		{"live:65", "astrorder-agent ext call desktop-control snapshot", "确认 DJ 歌单是否开始播放", "正在确认 DJ 歌单是否开始播放。"},
	}

	for i, step := range steps {
		svc.OnWatchProgress(ctx, WatchActivity{
			TurnID:     opID,
			WatchID:    watchID,
			ParentKey:  ParentKeySteward,
			ChildKey:   res.State.StewardSessionKey,
			ActivityID: step.id,
			Kind:       "command",
			ToolName:   "run_command",
			Command:    step.cmd,
			Summary:    step.summary,
			Timestamp:  time.Now().UTC(),
		})
		// Internal desktop snapshot PNG reads right after snapshot must NOT override or spam cues!
		if i == 0 || i == 2 {
			svc.OnWatchProgress(ctx, WatchActivity{
				TurnID:     opID,
				WatchID:    watchID,
				ParentKey:  ParentKeySteward,
				ChildKey:   res.State.StewardSessionKey,
				ActivityID: step.id + ":img",
				Kind:       "tool",
				ToolName:   "read_file",
				Path:       "tmp/astrorder-ext-images/desktop-control-snapshot-20261209.png",
				Timestamp:  time.Now().UTC(),
			})
		}
		time.Sleep(45 * time.Millisecond)
	}

	cues := pub.ProgressCues()
	if len(cues) != len(steps) {
		t.Fatalf("expected %d step cues (not capped at 4 or replaced by heartbeats), got %d: %#v", len(steps), len(cues), cues)
	}
	for i, step := range steps {
		if cues[i].Text != step.want {
			t.Fatalf("cue[%d] = %q, want %q", i, cues[i].Text, step.want)
		}
	}
}

func TestVoiceProgressCapsConsecutiveHeartbeatsToOne(t *testing.T) {
	pub := &progressRecordingPublisher{}
	svc, _, calls := newBoundVoiceTestService(t, pub, nil)
	svc.SetVoiceProgressTimings(VoiceProgressTimings{
		FirstToolDelay:           20 * time.Millisecond,
		ThinkingOnlyDelay:        200 * time.Millisecond,
		MinStageChangeGap:        30 * time.Millisecond,
		SameStageHeartbeat:       40 * time.Millisecond,
		MaxConsecutiveHeartbeats: 1,
		MaxCuesPerTurn:           10,
	})

	ctx := context.Background()
	res, err := svc.HandleUtterance(ctx, UtteranceRequest{
		Text:   "帮我检查一下系统状态",
		Source: "holo_voice",
	})
	if err != nil {
		t.Fatalf("HandleUtterance: %v", err)
	}
	opID := (*calls)[0].OperationID
	svc.OnWatchProgress(ctx, WatchActivity{
		TurnID:    opID,
		WatchID:   "watch-" + opID,
		ParentKey: ParentKeySteward,
		ChildKey:  res.State.StewardSessionKey,
		Kind:      "command",
		ToolName:  "run_command",
		Command:   "go test ./...",
		Summary:   "运行后端单元测试",
	})

	// Wait long enough for multiple heartbeat intervals -> should emit 1 real cue + at most 1 heartbeat!
	time.Sleep(220 * time.Millisecond)
	cues := pub.ProgressCues()
	if len(cues) != 2 {
		t.Fatalf("expected 1 real cue + at most 1 consecutive heartbeat (total 2), got %d: %#v", len(cues), cues)
	}
	if cues[0].Text != "正在运行后端单元测试。" {
		t.Fatalf("expected real summary first, got %q", cues[0].Text)
	}
}

func TestComposeVoiceProgressCueAllStagesAndCleanSpokenOutput(t *testing.T) {
	cases := []struct {
		name      string
		act       WatchActivity
		userText  string
		wantStage string
		wantText  string
	}{
		{
			name:      "approval",
			act:       WatchActivity{Kind: "approval", Title: "chmod"},
			wantStage: "approval",
			wantText:  "有一步操作需要你确认一下。",
		},
		{
			name:      "load desktop skill",
			act:       WatchActivity{Kind: "tool", ToolName: "read_file", Path: "/home/luwei/.gemini/config/skills/astrorder-desktop-control/SKILL.md"},
			wantStage: "load_skill",
			wantText:  "正在准备桌面控制工具，稍等一下。",
		},
		{
			name:      "load browser skill",
			act:       WatchActivity{Kind: "tool", ToolName: "read_file", Path: "/skills/astrorder-browser/SKILL.md"},
			wantStage: "load_skill",
			wantText:  "正在准备浏览器工具，稍等一下。",
		},
		{
			name:      "inspect env",
			act:       WatchActivity{Kind: "command", ToolName: "run_command", Command: "tasklist | findstr chrome"},
			wantStage: "inspect_env",
			wantText:  "正在检查电脑环境，稍等一下。",
		},
		{
			name:      "open bilibili via browser",
			act:       WatchActivity{Kind: "command", ToolName: "run_command", Command: "chrome.exe https://www.bilibili.com"},
			userText:  "帮我打开哔哩哔哩",
			wantStage: "execute_action",
			wantText:  "正在帮你打开哔哩哔哩，马上好。",
		},
		{
			name:      "open wechat",
			act:       WatchActivity{Kind: "command", ToolName: "run_command", Command: "Start-Process WeChat.exe"},
			wantStage: "execute_action",
			wantText:  "正在帮你打开微信，马上好。",
		},
		{
			name:      "web search",
			act:       WatchActivity{Kind: "tool", ToolName: "search_web", Query: "Go race detector"},
			wantStage: "web_search",
			wantText:  "正在帮你联网查资料，稍等一下。",
		},
		{
			name:      "ci ops",
			act:       WatchActivity{Kind: "command", ToolName: "run_command", Command: "astrorder-agent gitlab pipelines --watch"},
			wantStage: "ci_ops",
			wantText:  "正在查看流水线状态，稍等一下。",
		},
		{
			name:      "remote ops",
			act:       WatchActivity{Kind: "command", ToolName: "run_command", Command: "astrorder-agent bastion exec --host prod-1"},
			wantStage: "remote_ops",
			wantText:  "正在连接远程主机排查，稍等一下。",
		},
		{
			name:      "build test",
			act:       WatchActivity{Kind: "command", ToolName: "run_command", Command: "go test -race ./internal/concierge/..."},
			wantStage: "build_test",
			wantText:  "正在运行构建和测试，请稍候。",
		},
		{
			name:      "git ops",
			act:       WatchActivity{Kind: "command", ToolName: "run_command", Command: "git status --short"},
			wantStage: "git_ops",
			wantText:  "正在查看代码仓库状态，稍等一下。",
		},
		{
			name:      "edit files",
			act:       WatchActivity{Kind: "tool", ToolName: "edit_file", Path: "internal/concierge/engine.go"},
			wantStage: "edit_files",
			wantText:  "正在修改相关文件，稍等一下。",
		},
		{
			name:      "read context",
			act:       WatchActivity{Kind: "tool", ToolName: "read_file", Path: "internal/concierge/engine.go"},
			wantStage: "read_context",
			wantText:  "正在查看相关资料，稍等一下。",
		},
		{
			name:      "subagent",
			act:       WatchActivity{Kind: "subagent", ToolName: "invoke_subagent", SubagentRole: "Codebase Researcher"},
			wantStage: "subagent",
			wantText:  "已安排助手协助处理，稍等一下。",
		},
		{
			name:      "thinking",
			act:       WatchActivity{Kind: "thinking"},
			wantStage: "thinking",
			wantText:  "我在整理思路，马上回答你。",
		},
		{
			name:      "generic tool",
			act:       WatchActivity{Kind: "tool", ToolName: "custom_mcp_action"},
			wantStage: "run_tool",
			wantText:  "正在处理你的请求，稍等一下。",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			gotStage := classifyWatchActivityStage(tc.act)
			if gotStage != tc.wantStage {
				t.Fatalf("classifyWatchActivityStage() = %q, want %q", gotStage, tc.wantStage)
			}
			gotText := composeVoiceProgressCue(gotStage, &tc.act, tc.userText, extractVoiceUserIntent(tc.userText), "")
			if gotText != tc.wantText {
				t.Fatalf("composeVoiceProgressCue() = %q, want %q", gotText, tc.wantText)
			}
			nRunes := len([]rune(gotText))
			if nRunes < 8 || nRunes > 20 {
				t.Fatalf("cue %q length %d outside 8..20 runes", gotText, nRunes)
			}
			for _, forbidden := range []string{"**", "`", "#", "/", "\\", "--"} {
				if strings.Contains(gotText, forbidden) {
					t.Fatalf("cue %q must not contain %q", gotText, forbidden)
				}
			}
		})
	}

	if got := extractVoiceUserIntent("麻烦请帮我现在打开哔哩哔哩一下吧！"); got != "打开哔哩哔哩" {
		t.Fatalf("extractVoiceUserIntent = %q, want %q", got, "打开哔哩哔哩")
	}
}
