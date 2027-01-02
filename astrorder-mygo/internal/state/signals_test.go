package state

import (
	"encoding/json"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"astrorder.dev/mygo/internal/api"
)

func TestStoreDomainSignalIsolationAndFlush(t *testing.T) {
	ui.TakeTurn(t)

	s := NewStore()
	rev := s.RevSig()
	themeSig := s.ThemeSig()
	darkSig := s.DarkSig()
	sessionsSig := s.SessionsSig()
	activeSig := s.ActiveSessionSig()
	activeKeySig := s.ActiveSessionKeySig()
	msgsSig := s.MessagesSig()
	approvalsSig := s.ApprovalsSig()
	tasksSig := s.TasksSig()
	sidebarSig := s.SidebarSig()
	sidecarSig := s.SidecarSig()
	toastsSig := s.ToastsSig()
	nooSig := s.NoosphereSig()
	meetSig := s.MeetingsSig()
	draftsSig := s.DraftsSig()
	composerSig := s.ComposerSig()
	pluginsSig := s.PluginsSig()
	overlaySig := s.OverlaySig()
	routeSig := s.RouteSig()
	activeRouteSig := s.ActiveRouteSig()
	collabSig := s.CollabSig()
	connSig := s.ConnectionSig()
	connectedSig := s.ConnectedSig()

	// 1. SetDark bumps Theme + Dark + Rev, leaving unrelated domains untouched.
	s.SetDark(true)
	s.FlushSignals()
	if !darkSig.Peek() || themeSig.Peek() != 1 || rev.Peek() != 1 {
		t.Fatalf("after SetDark(true): dark=%v theme=%d rev=%d", darkSig.Peek(), themeSig.Peek(), rev.Peek())
	}
	if msgsSig.Peek() != 0 || sessionsSig.Peek() != 0 || approvalsSig.Peek() != 0 ||
		tasksSig.Peek() != 0 || sidebarSig.Peek() != 0 || sidecarSig.Peek() != 0 ||
		toastsSig.Peek() != 0 || nooSig.Peek() != 0 || meetSig.Peek() != 0 ||
		draftsSig.Peek() != 0 || pluginsSig.Peek() != 0 || overlaySig.Peek() != 0 {
		t.Fatalf("SetDark leaked bumps to unrelated domains")
	}

	// 2. PushToast / DismissToast bump ONLY Toasts + Rev.
	tid := s.PushToast("hello", ToastInfo, 3*time.Second)
	s.FlushSignals()
	if toastsSig.Peek() != 1 || themeSig.Peek() != 1 || msgsSig.Peek() != 0 {
		t.Fatalf("after PushToast: toasts=%d theme=%d msgs=%d", toastsSig.Peek(), themeSig.Peek(), msgsSig.Peek())
	}
	s.DismissToast(tid)
	s.FlushSignals()
	if toastsSig.Peek() != 2 {
		t.Fatalf("after DismissToast: toasts=%d, want 2", toastsSig.Peek())
	}

	// 3. OpenLightbox / CloseLightbox bump ONLY Overlay + Rev.
	s.OpenLightbox([]LightboxImage{{Name: "a.png", URL: "/a.png"}}, 0)
	s.FlushSignals()
	if overlaySig.Peek() != 1 || toastsSig.Peek() != 2 || msgsSig.Peek() != 0 {
		t.Fatalf("after OpenLightbox: overlay=%d toasts=%d msgs=%d", overlaySig.Peek(), toastsSig.Peek(), msgsSig.Peek())
	}
	s.CloseLightbox()
	s.FlushSignals()
	if overlaySig.Peek() != 2 {
		t.Fatalf("after CloseLightbox: overlay=%d, want 2", overlaySig.Peek())
	}

	// 4. OpenSidecar bumps ONLY Sidecar + Rev.
	s.OpenSidecar(SidecarFiles)
	s.FlushSignals()
	if sidecarSig.Peek() != 1 || overlaySig.Peek() != 2 || msgsSig.Peek() != 0 {
		t.Fatalf("after OpenSidecar: sidecar=%d overlay=%d msgs=%d", sidecarSig.Peek(), overlaySig.Peek(), msgsSig.Peek())
	}

	// 5. SetActiveSession bumps ActiveSession + ActiveSessionKey (+ Messages so transcript switches).
	s.SetActiveSession("ag1", "sess1")
	s.FlushSignals()
	if activeKeySig.Peek() != api.ScopeKey("ag1", "sess1") || activeSig.Peek() != 1 || msgsSig.Peek() != 1 {
		t.Fatalf("after SetActiveSession: key=%q active=%d msgs=%d", activeKeySig.Peek(), activeSig.Peek(), msgsSig.Peek())
	}

	// 6. High-frequency message.delta on active session bumps ONLY Messages + Rev (no Sidebar/Theme/Overlay churn).
	prevSidebar := sidebarSig.Peek()
	prevSessions := sessionsSig.Peek()
	prevTasks := tasksSig.Peek()
	prevMsgs := msgsSig.Peek()
	deltaPayload, _ := json.Marshal(api.Message{
		ID:        "m1",
		AgentID:   "ag1",
		SessionID: "sess1",
		Role:      "assistant",
		Text:      "hello ",
	})
	if !s.ApplyEvent(api.EventEnvelope{Type: "message.delta", AgentID: "ag1", SessionID: "sess1", Data: deltaPayload}) {
		t.Fatal("expected message.delta to apply")
	}
	s.FlushSignals()
	if msgsSig.Peek() != prevMsgs+1 {
		t.Fatalf("expected msgsSig=%d, got %d", prevMsgs+1, msgsSig.Peek())
	}
	if sidebarSig.Peek() != prevSidebar || sessionsSig.Peek() != prevSessions || tasksSig.Peek() != prevTasks || themeSig.Peek() != 1 {
		t.Fatalf("message.delta leaked to unrelated domains: sidebar=%d->%d sessions=%d->%d tasks=%d->%d",
			prevSidebar, sidebarSig.Peek(), prevSessions, sessionsSig.Peek(), prevTasks, tasksSig.Peek())
	}

	// 7. approval.upsert bumps Approvals (and not Messages).
	apData, _ := json.Marshal(api.Approval{ID: "ap1", AgentID: "ag1", SessionID: "sess1", State: "pending"})
	if !s.ApplyEvent(api.EventEnvelope{Type: "approval.upsert", Data: apData}) {
		t.Fatal("expected approval.upsert to apply")
	}
	s.FlushSignals()
	if approvalsSig.Peek() != 1 || msgsSig.Peek() != prevMsgs+1 {
		t.Fatalf("after approval.upsert: approvals=%d msgs=%d", approvalsSig.Peek(), msgsSig.Peek())
	}

	// 8. task.live bumps Tasks + Messages.
	tkData, _ := json.Marshal(api.Task{ID: "tk1", AgentID: "ag1", SessionID: "sess1", Kind: "subagent", Status: "running"})
	if !s.ApplyEvent(api.EventEnvelope{Type: "task.live", Data: tkData}) {
		t.Fatal("expected task.live to apply")
	}
	s.FlushSignals()
	if tasksSig.Peek() != prevTasks+1 || msgsSig.Peek() != prevMsgs+2 {
		t.Fatalf("after task.live: tasks=%d msgs=%d", tasksSig.Peek(), msgsSig.Peek())
	}

	// 9. concierge.state bumps Noosphere only.
	prevNoo := nooSig.Peek()
	csData, _ := json.Marshal(api.ConciergeLiveState{BoundMode: true, ActiveRealmID: "r1"})
	if !s.ApplyEvent(api.EventEnvelope{Type: "concierge.state", Data: csData}) {
		t.Fatal("expected concierge.state to apply")
	}
	s.FlushSignals()
	if nooSig.Peek() != prevNoo+1 {
		t.Fatalf("after concierge.state: noo=%d, want %d", nooSig.Peek(), prevNoo+1)
	}

	// 10. Navigate to Meetings & set MeetingRecording + Connected.
	s.Navigate(RouteMeetings, "")
	s.FlushSignals()
	if activeRouteSig.Peek() != RouteMeetings || routeSig.Peek() != 1 || meetSig.Peek() != 1 {
		t.Fatalf("after Navigate(RouteMeetings): route=%q routeSig=%d meetSig=%d", activeRouteSig.Peek(), routeSig.Peek(), meetSig.Peek())
	}
	s.UpdateDomains(DomainConnection|DomainMeetings, func(st *State) {
		st.Connected = true
		st.MeetingRecording = true
	})
	s.FlushSignals()
	if !connectedSig.Peek() || connSig.Peek() != 1 || meetSig.Peek() != 2 {
		t.Fatalf("after UpdateDomains: connected=%v conn=%d meet=%d", connectedSig.Peek(), connSig.Peek(), meetSig.Peek())
	}

	// 11. SetPluginEnabled & SetLive2DPaused.
	s.SetPluginEnabled("workspace-digest", true)
	s.SetLive2DPaused(true)
	s.FlushSignals()
	if pluginsSig.Peek() != 1 || collabSig.Peek() != 1 {
		t.Fatalf("expected plugins=1 collab=1, got plugins=%d collab=%d", pluginsSig.Peek(), collabSig.Peek())
	}

	// 12. Untagged Store.Update performing an in-place map mutation MUST NOT miss ApprovalsSig,
	// while still isolating pure scalar domains like ThemeSig / ToastsSig / OverlaySig.
	prevTheme := themeSig.Peek()
	prevToasts := toastsSig.Peek()
	prevOverlay := overlaySig.Peek()
	prevApprovals := approvalsSig.Peek()
	prevDrafts := draftsSig.Peek()
	prevComposer := composerSig.Peek()
	s.Update(func(st *State) {
		ap := st.Approvals["ap1"]
		ap.State = "approved"
		st.Approvals["ap1"] = ap
	})
	s.FlushSignals()
	if approvalsSig.Peek() != prevApprovals+1 {
		t.Fatalf("untagged Store.Update missed in-place Approvals mutation: %d -> %d", prevApprovals, approvalsSig.Peek())
	}
	if draftsSig.Peek() != prevDrafts+1 || composerSig.Peek() != prevComposer+1 {
		t.Fatalf("expected untagged Store.Update to conservatively bump mutable map domains")
	}
	if themeSig.Peek() != prevTheme || toastsSig.Peek() != prevToasts || overlaySig.Peek() != prevOverlay {
		t.Fatalf("untagged Store.Update leaked to pure scalar domains: theme=%d->%d toasts=%d->%d overlay=%d->%d",
			prevTheme, themeSig.Peek(), prevToasts, toastsSig.Peek(), prevOverlay, overlaySig.Peek())
	}
}

func TestStoreAttachUIContextMultiWindowAndConcurrentUpdates(t *testing.T) {
	ui.TakeTurn(t)

	store := NewStore()
	// Mutate BEFORE any UI Tester attaches to verify Frame 1 sync without OwnedWrites.
	store.SetDark(true)
	store.SetActiveSession("ag-1", "sess-initial")

	mainRuns := 0
	ttMain := ui.NewTester(func() {
		c := ui.Current()
		// Attach twice (nested component simulation) to verify ref-counting.
		store.BindUIContext(c)
		detachNested := store.AttachUIContext(c)
		detachNested() // nested detach must not remove window's outer ref
		detachNested() // idempotent second call

		ui.Column().Children(func() {
			ui.Text(func() string {
				if store.DarkSig().Get() {
					return "MAIN:DARK"
				}
				return "MAIN:LIGHT"
			})
			ui.Text(func() string {
				_ = store.MessagesSig().Get()
				mainRuns++
				var n int
				store.Read(func(st *State) {
					n = len(st.Messages[api.ScopeKey("ag-1", "sess-initial")])
				})
				return fmt.Sprintf("MSGS:%d", n)
			})
		})
	}, 400, 300)
	t.Cleanup(ttMain.Close)

	ttSettings := ui.NewTester(func() {
		c := ui.Current()
		store.BindUIContext(c)
		ui.Text(func() string {
			_ = store.ThemeSig().Get()
			if store.DarkSig().Get() {
				return "SETTINGS:DARK"
			}
			return "SETTINGS:LIGHT"
		})
	}, 320, 240)
	t.Cleanup(ttSettings.Close)

	ttMain.Frame()
	ttSettings.Frame()
	if !ttMain.HasText("MAIN:DARK") || !ttSettings.HasText("SETTINGS:DARK") {
		t.Fatalf("expected pre-mount dark state on both windows; main=%v settings=%v", ttMain.Texts(), ttSettings.Texts())
	}

	// Hammer Store concurrently from multiple background goroutines while both windows are attached.
	const workers = 6
	const perWorker = 15
	var wg sync.WaitGroup
	for w := 0; w < workers; w++ {
		w := w
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; i < perWorker; i++ {
				payload, _ := json.Marshal(api.Message{
					ID:        fmt.Sprintf("msg-%d-%d", w, i),
					AgentID:   "ag-1",
					SessionID: "sess-initial",
					Role:      "assistant",
					Text:      "chunk",
				})
				store.ApplyEvent(api.EventEnvelope{
					Type:      "message.upsert",
					AgentID:   "ag-1",
					SessionID: "sess-initial",
					Data:      payload,
				})
				if i%5 == 0 {
					store.PushToast(fmt.Sprintf("t-%d-%d", w, i), ToastInfo, 2*time.Second)
				}
			}
		}()
	}
	wg.Wait()

	// Toggle theme from a background goroutine too.
	doneToggle := make(chan struct{})
	go func() {
		store.SetDark(false)
		close(doneToggle)
	}()
	<-doneToggle

	ttMain.Frame()
	ttSettings.Frame()

	wantMsgs := fmt.Sprintf("MSGS:%d", workers*perWorker)
	if !ttMain.HasText(wantMsgs) || !ttMain.HasText("MAIN:LIGHT") {
		t.Fatalf("main window missed concurrent updates: want %q + MAIN:LIGHT, got %v", wantMsgs, ttMain.Texts())
	}
	if !ttSettings.HasText("SETTINGS:LIGHT") {
		t.Fatalf("settings window missed dark->light theme flip: got %v", ttSettings.Texts())
	}

	// Close settings window (triggers ui.OnCleanup detach) and verify main window still updates.
	ttSettings.Close()
	store.SetDark(true)
	ttMain.Frame()
	if !ttMain.HasText("MAIN:DARK") {
		t.Fatalf("main window failed to update after settings window closed: got %v", ttMain.Texts())
	}

	if u := ttMain.Untracked(); len(u) > 0 {
		t.Fatalf("main untracked reads: %v", u)
	}
	if ow := ttMain.OwnedWrites(); len(ow) > 0 {
		t.Fatalf("main owned writes: %v", ow)
	}
	if se := ttMain.StaticEffects(); len(se) > 0 {
		t.Fatalf("main static effects: %v", se)
	}
}

func TestStoreConcurrentHeadlessUpdatesRaceFree(t *testing.T) {
	// No UI context attached: concurrent background updates must never race on MyGo's signal graph.
	store := NewStore()
	var wg sync.WaitGroup
	for g := 0; g < 8; g++ {
		g := g
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; i < 40; i++ {
				store.Update(func(st *State) {
					st.PendingInboxCount = g*100 + i
				})
				store.SetDark(i%2 == 0)
				store.PushToast(fmt.Sprintf("msg-%d-%d", g, i), ToastInfo, time.Second)
			}
		}()
	}
	wg.Wait()

	ui.TakeTurn(t)
	store.FlushSignals()
	if store.RevSig().Peek() != store.Version() {
		t.Fatalf("RevSig=%d != Version=%d", store.RevSig().Peek(), store.Version())
	}
}

func TestLocalRevSyncAndGoroutineNotify(t *testing.T) {
	ui.TakeTurn(t)

	rev := NewLocalRev()
	var mu sync.Mutex
	label := "initial"

	tt := ui.NewTester(func() {
		c := ui.Current()
		rev.BindUIContext(c)
		ui.Column().Children(func() {
			ui.Text(func() string {
				rev.Track()
				mu.Lock()
				defer mu.Unlock()
				return label
			})
			ui.Button("Inc").OnClick(func() {
				mu.Lock()
				label = "clicked"
				mu.Unlock()
				rev.Bump()
			})
		})
	}, 300, 200)
	t.Cleanup(tt.Close)

	tt.Frame()
	if !tt.HasText("initial") {
		t.Fatalf("expected initial text, got %v", tt.Texts())
	}

	if err := tt.Click("Inc"); err != nil {
		t.Fatalf("click Inc: %v", err)
	}
	if !tt.HasText("clicked") {
		t.Fatalf("expected clicked after Bump(), got %v", tt.Texts())
	}

	// Background goroutine burst via Notify() coalesces cleanly onto UI thread.
	var wg sync.WaitGroup
	for i := 0; i < 20; i++ {
		i := i
		wg.Add(1)
		go func() {
			defer wg.Done()
			mu.Lock()
			label = fmt.Sprintf("bg-%d", i)
			mu.Unlock()
			rev.Notify()
		}()
	}
	wg.Wait()
	mu.Lock()
	label = "bg-final"
	mu.Unlock()
	rev.Notify()

	tt.Frame()
	if !tt.HasText("bg-final") {
		t.Fatalf("expected bg-final after Notify(), got %v", tt.Texts())
	}
	if u := tt.Untracked(); len(u) > 0 {
		t.Fatalf("LocalRev untracked reads: %v", u)
	}
	if ow := tt.OwnedWrites(); len(ow) > 0 {
		t.Fatalf("LocalRev owned writes: %v", ow)
	}
}
