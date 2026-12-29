package state

import (
	"encoding/json"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"astrorder.dev/mygo/internal/api"
)

func TestStoreVersionAndSubscribeNoDeadlock(t *testing.T) {
	store := NewStore()
	if store.Version() != 0 {
		t.Fatalf("initial version = %d, want 0", store.Version())
	}

	var calls atomic.Int32
	unsub := store.Subscribe(func() {
		// Reading Store inside listener must not deadlock.
		_ = store.Version()
		calls.Add(1)
	})

	store.ToggleTheme()
	if store.Version() != 1 || calls.Load() != 1 {
		t.Fatalf("after ToggleTheme: ver=%d calls=%d", store.Version(), calls.Load())
	}
	unsub()
	store.TogglePerfHUD()
	if store.Version() != 2 || calls.Load() != 1 {
		t.Fatalf("after unsub: ver=%d calls=%d", store.Version(), calls.Load())
	}
}

func TestAntigravityModelGroupingAndResolution(t *testing.T) {
	choices := []api.ModelChoice{
		{Provider: "antigravity", Model: "gemini-neon-low", Label: "Gemini Neon (Low)"},
		{Provider: "antigravity", Model: "gemini-neon-high", Label: "Gemini Neon (High)"},
		{Provider: "antigravity", Model: "gemini-neon-xhigh", Label: "Gemini Neon (XHigh)"},
		{Provider: "antigravity", Model: "gemini-carbon-medium", Label: "Gemini Carbon (Medium)"},
		{Provider: "antigravity", Model: "gemini-carbon-max", Label: "Gemini Carbon (Max)"},
		{Provider: "antigravity", Model: "claude-opus-5.5-low", Label: "Claude Opus 5.5 (Low)"},
		{Provider: "antigravity", Model: "claude-opus-5.5-high", Label: "Claude Opus 5.5 (High)"},
		{Provider: "openai", Model: "gpt-5-high", Label: "GPT-5 High"}, // non-antigravity stays ungrouped
	}
	quotas := map[string]api.QuotaSummary{
		"antigravity/gemini-neon-high": {Status: "healthy", RemainingPct: 84, Label: "余84%"},
	}

	groups := GroupModels(choices, quotas)
	if len(groups) != 4 {
		t.Fatalf("got %d model groups, want 4: %+v", len(groups), groups)
	}

	neon := groups[0]
	if neon.BaseName != "Gemini Neon" || !neon.IsGrouped || len(neon.EffortLevels) != 3 {
		t.Fatalf("unexpected Neon group: %+v", neon)
	}
	if strings.Join(neon.EffortLevels, ",") != "low,high,xhigh" {
		t.Fatalf("Neon EffortLevels = %v, want [low high xhigh]", neon.EffortLevels)
	}
	if neon.DefaultVariant.Model != "gemini-neon-high" {
		t.Fatalf("Neon DefaultVariant = %s, want gemini-neon-high", neon.DefaultVariant.Model)
	}
	if neon.QuotaPct == nil || *neon.QuotaPct != 84 || neon.QuotaLabel != "余84%" {
		t.Fatalf("Neon quota not attached: %+v", neon)
	}

	// Exact effort match
	prov, modelID, eff := ResolveModelID(neon, "xhigh")
	if prov != "antigravity" || modelID != "gemini-neon-xhigh" || eff != "xhigh" {
		t.Fatalf("ResolveModelID(xhigh) = (%q, %q, %q)", prov, modelID, eff)
	}
	// Tie-breaker: medium is distance 1 from both low and high -> picks higher tier (high)
	_, modelID, eff = ResolveModelID(neon, "medium")
	if modelID != "gemini-neon-high" || eff != "high" {
		t.Fatalf("ResolveModelID(medium tie-breaker) = (%q, %q), want gemini-neon-high", modelID, eff)
	}

	// Non-antigravity remains ungrouped
	if groups[3].IsGrouped || groups[3].BaseModel != "gpt-5-high" {
		t.Fatalf("non-antigravity should not be grouped: %+v", groups[3])
	}

	// Trigger label formatting
	if got := FormatModelTriggerLabel(groups, "antigravity", "gemini-neon-xhigh", ""); got != "Gemini Neon · 超高" {
		t.Fatalf("FormatModelTriggerLabel = %q, want Gemini Neon · 超高", got)
	}
}

func TestDraftShelfClickRightClickAndSwap(t *testing.T) {
	mgr := NewDraftShelfManager()
	proj := "proj-astrorder"

	// 1. Left-click while empty toggles popover open -> closed
	res := mgr.ClickStashOrToggle(proj, "", nil)
	if res.Action != "toggled_popover" || !res.PopoverOpen || !mgr.IsPopoverOpen() {
		t.Fatalf("empty click #1 = %+v", res)
	}
	res = mgr.ClickStashOrToggle(proj, "   ", nil)
	if res.Action != "toggled_popover" || res.PopoverOpen || mgr.IsPopoverOpen() {
		t.Fatalf("empty click #2 = %+v", res)
	}

	// 2. Left-click while non-empty immediately stashes & clears composer + toast (popover closed)
	att := []ComposerAttachment{{Key: "k1", Attachment: api.Attachment{ID: "a1", Name: "img.png", MediaType: "image/png"}, RawBytes: []byte("abc")}}
	res = mgr.ClickStashOrToggle(proj, "first draft", att)
	if res.Action != "stashed" || res.NextText != "" || len(res.NextAttachments) != 0 || res.PopoverOpen || res.ToastMessage == "" {
		t.Fatalf("non-empty stash click = %+v", res)
	}
	if mgr.Count(proj) != 1 {
		t.Fatalf("count = %d, want 1", mgr.Count(proj))
	}

	// 3. Right-click OpenPopover works even when composer has new content
	mgr.OpenPopover()
	if !mgr.IsPopoverOpen() {
		t.Fatal("OpenPopover should open popover")
	}

	// 4. Restore draft while composer is non-empty -> SWAPS current composer content back into shelf!
	firstID := mgr.List(proj)[0].ID
	swapRes, ok := mgr.RestoreDraft(proj, firstID, "in-progress text", nil)
	if !ok || swapRes.Action != "swapped" || swapRes.NextText != "first draft" || len(swapRes.NextAttachments) != 1 || swapRes.PopoverOpen {
		t.Fatalf("RestoreDraft swap = %+v, ok=%v", swapRes, ok)
	}
	items := mgr.List(proj)
	if len(items) != 1 || items[0].Text != "in-progress text" {
		t.Fatalf("shelf after swap = %+v, want [in-progress text]", items)
	}

	// 5. Restore draft while composer is empty -> pure restore, shelf becomes empty
	restRes, ok := mgr.RestoreDraft(proj, items[0].ID, "", nil)
	if !ok || restRes.Action != "restored" || restRes.NextText != "in-progress text" || mgr.Count(proj) != 0 {
		t.Fatalf("RestoreDraft empty = %+v, ok=%v, count=%d", restRes, ok, mgr.Count(proj))
	}

	// 6. Wire roundtrip + delete
	mgr.ClickStashOrToggle(proj, "wire draft", att)
	wire := mgr.ToWireEntries(proj)
	if len(wire) != 1 || wire[0].Draft.Text != "wire draft" || len(wire[0].Draft.Attachments) != 1 || wire[0].Draft.Attachments[0].File == nil {
		t.Fatalf("ToWireEntries invalid: %+v", wire)
	}
	mgr2 := NewDraftShelfManager()
	mgr2.Load(proj, 5, wire)
	if mgr2.Revision(proj) != 5 || mgr2.Count(proj) != 1 || string(mgr2.List(proj)[0].Attachments[0].RawBytes) != "abc" {
		t.Fatalf("Load wire roundtrip failed: %+v", mgr2.List(proj))
	}
	if !mgr2.DeleteDraft(proj, wire[0].ID) || mgr2.Count(proj) != 0 {
		t.Fatal("DeleteDraft failed")
	}
}

func TestPickerFilteringAndKeyboardNavigation(t *testing.T) {
	p := NewPickerState()
	sources := PickerSources{
		Commands: []api.AgentCommand{
			{Name: "deploy", Description: "Deploy preview", Kind: "command"},
			{Name: "/swarm", Description: "Custom swarm desc", Kind: "skill"},
		},
		Mentions: []api.AgentMention{
			{Name: "reviewer", Description: "Code review bot", Kind: "bot"},
		},
		Skills: []api.SessionSkill{
			{Name: "magpie-image-gen", DisplayName: "Magpie Art", Description: "Generate game art"},
		},
		Files: []api.FileTreeEntry{
			{
				Name:  "internal",
				Path:  "internal",
				IsDir: true,
				Children: &[]api.FileTreeEntry{
					{Name: "store.go", Path: "internal/state/store.go", IsDir: false},
					{Name: "theme.go", Path: "internal/theme/palette.go", IsDir: false},
				},
			},
		},
	}

	// 1. Slash command filtering & deduplication
	p.UpdateFromInput("/sw", sources)
	if !p.Open || p.Mode != PickerCommand || len(p.Items) != 1 || p.Items[0].Name != "/swarm" {
		t.Fatalf("slash /sw = open:%v mode:%v items:%+v", p.Open, p.Mode, p.Items)
	}

	// 2. Full slash list + keyboard Down / Up / Enter
	p.UpdateFromInput("/", sources)
	if !p.Open || len(p.Items) < 5 {
		t.Fatalf("expected >=5 slash commands, got %d", len(p.Items))
	}
	_, handled, _ := p.HandleKey("Down", "/")
	if !handled || p.SelectedIndex != 1 {
		t.Fatalf("Down failed: handled=%v idx=%d", handled, p.SelectedIndex)
	}
	_, handled, _ = p.HandleKey("Up", "/")
	if !handled || p.SelectedIndex != 0 {
		t.Fatalf("Up failed: handled=%v idx=%d", handled, p.SelectedIndex)
	}
	newInput, handled, chosen := p.HandleKey("Enter", "/")
	if !handled || chosen == nil || newInput != chosen.InsertText || p.Open {
		t.Fatalf("Enter failed: input=%q handled=%v chosen=%+v open=%v", newInput, handled, chosen, p.Open)
	}

	// 3. @ mention filtering (files + system + bots)
	p.UpdateFromInput("check @store", sources)
	if !p.Open || p.Mode != PickerMention || len(p.Items) != 1 || p.Items[0].InsertText != "@internal/state/store.go " {
		t.Fatalf("@store mention = open:%v mode:%v items:%+v", p.Open, p.Mode, p.Items)
	}
	applied, handled, _ := p.HandleKey("Enter", "check @store")
	if !handled || applied != "check @internal/state/store.go " {
		t.Fatalf("mention Enter = %q, want %q", applied, "check @internal/state/store.go ")
	}

	// 4. Esc dismisses and stays dismissed until input changes
	p.UpdateFromInput("@", sources)
	if !p.Open {
		t.Fatal("expected @ picker open")
	}
	_, handled, _ = p.HandleKey("Esc", "@")
	if !handled || p.Open {
		t.Fatal("Esc should close picker")
	}
	p.UpdateFromInput("@", sources)
	if p.Open {
		t.Fatal("picker should stay dismissed for identical input after Esc")
	}
	p.UpdateFromInput("@黑", sources)
	if !p.Open || len(p.Items) == 0 || p.Items[0].Name != "@黑板" {
		t.Fatalf("expected @黑板 after changing input: %+v", p.Items)
	}

	// 5. Explicit skill picker
	p.OpenSkillPicker(sources, "magpie")
	if !p.Open || p.Mode != PickerSkill || len(p.Items) != 1 || p.Items[0].Name != "Magpie Art" {
		t.Fatalf("OpenSkillPicker = %+v", p.Items)
	}
}

func TestSSEReducerStreamingTimelineAndUnread(t *testing.T) {
	store := NewStore()
	now := time.Date(2026, 12, 28, 12, 0, 0, 0, time.UTC)
	store.nowFunc = func() time.Time { return now }

	store.ApplyBootstrap(api.BootstrapPayload{
		Cursor: 10,
		Agents: []api.Agent{{ID: "agy-1", Kind: "antigravity", Name: "AGY"}},
		Sessions: []api.Session{
			{ID: "s-active", AgentID: "agy-1", Title: "Active", Status: "running", UpdatedAt: now.Format(time.RFC3339)},
			{ID: "s-bg", AgentID: "agy-1", Title: "Background", Status: "running", UpdatedAt: now.Add(-2 * time.Hour).Format(time.RFC3339)},
		},
	})
	store.SetActiveSession("agy-1", "s-active")

	// 1. Streaming message.delta tokens concatenate cleanly + dedup by event ID
	ev1 := api.EventEnvelope{
		ID: "e1", Cursor: 11, Type: "message.delta", AgentID: "agy-1", SessionID: "s-active",
		Data: json.RawMessage(`{"id":"m1","session_id":"s-active","agent_id":"agy-1","role":"assistant","kind":"message","text":"Hello "}`),
	}
	ev2 := api.EventEnvelope{
		ID: "e2", Cursor: 12, Type: "message.delta", AgentID: "agy-1", SessionID: "s-active",
		Data: json.RawMessage(`{"id":"m1","session_id":"s-active","agent_id":"agy-1","role":"assistant","kind":"message","text":"World"}`),
	}
	if !store.ApplyEvent(ev1) {
		t.Fatal("ev1 should apply")
	}
	if store.ApplyEvent(ev1) {
		t.Fatal("duplicate ev1 should be ignored")
	}
	if !store.ApplyEvent(ev2) {
		t.Fatal("ev2 should apply")
	}

	// 2. Live tool & task step updates populate ProcessSteps timeline
	toolEv := api.EventEnvelope{
		ID: "e3", Cursor: 13, Type: "message.upsert", AgentID: "agy-1", SessionID: "s-active",
		Data: json.RawMessage(`{"id":"m-tool","session_id":"s-active","agent_id":"agy-1","role":"tool","kind":"tool","tool":{"name":"run_command","status":"completed","command":"go test ./..."}}`),
	}
	taskEv := api.EventEnvelope{
		ID: "e4", Cursor: 14, Type: "task.live", AgentID: "agy-1", SessionID: "s-active",
		Data: json.RawMessage(`{"id":"t1","session_id":"s-active","agent_id":"agy-1","kind":"subagent","title":"Build wasm","status":"running"}`),
	}
	store.ApplyEvent(toolEv)
	store.ApplyEvent(taskEv)

	// 3. Background session finishes -> unread dot set on s-bg, NOT on s-active
	bgDone := api.EventEnvelope{
		ID: "e5", Cursor: 15, Type: "session.upsert", AgentID: "agy-1", SessionID: "s-bg",
		Data: json.RawMessage(`{"id":"s-bg","agent_id":"agy-1","title":"Background","status":"idle","updated_at":"2026-12-28T11:55:00Z"}`),
	}
	store.ApplyEvent(bgDone)

	store.Read(func(st *State) {
		activeKey := api.ScopeKey("agy-1", "s-active")
		bgKey := api.ScopeKey("agy-1", "s-bg")
		if len(st.Messages[activeKey]) != 2 || st.Messages[activeKey][0].Text != "Hello World" {
			t.Fatalf("unexpected active messages: %+v", st.Messages[activeKey])
		}
		if !st.StreamingMessageIDs[activeKey]["m1"] {
			t.Fatal("m1 should be marked streaming")
		}
		if len(st.ProcessSteps[activeKey]) != 2 {
			t.Fatalf("expected 2 ProcessSteps (tool + task), got %+v", st.ProcessSteps[activeKey])
		}
		if st.UnreadSessions[activeKey] {
			t.Fatal("active session must not be marked unread")
		}
		if !st.UnreadSessions[bgKey] {
			t.Fatal("background session should be marked unread after finishing")
		}
	})

	// 4. Sidebar unread filter returns only s-bg
	store.Update(func(st *State) { st.Sidebar.Filter = FilterUnread })
	filtered := store.FilteredSessions(now)
	if len(filtered) != 1 || filtered[0].ID != "s-bg" {
		t.Fatalf("FilterUnread returned %+v, want [s-bg]", filtered)
	}

	// 5. Floating toast auto-expiry
	store.PushToast("Saved draft", ToastSuccess, 2*time.Second)
	if removed := store.PruneExpiredToasts(now.Add(1 * time.Second)); removed != 0 {
		t.Fatalf("toast expired early: %d", removed)
	}
	if removed := store.PruneExpiredToasts(now.Add(3 * time.Second)); removed != 1 {
		t.Fatalf("expected 1 toast expired, got %d", removed)
	}
}

func TestNoosphereArchivedHistoryAndPriorSegments(t *testing.T) {
	store := NewStore()
	msg1 := api.Message{ID: "m1", Role: "user", Text: "请总结本周项目进展"}
	msg2 := api.Message{ID: "m2", Role: "assistant", Text: "本周已完成核心重构与测试覆盖。"}

	store.ArchiveNoosphereSessionHistory("realm_work", NoospherePriorSegment{
		RealmID:    "realm_work",
		SessionKey: "ag-agy::s-old-1",
		SessionID:  "s-old-1",
		AgentID:    "ag-agy",
		AgentName:  "Antigravity",
		Title:      "识海 · 工作",
		Messages:   []api.Message{msg1, msg2},
	})

	// When ChatHomeActive is false, NoospherePriorSegments must return nil.
	store.Read(func(st *State) {
		if segs := NoospherePriorSegments(st); len(segs) != 0 {
			t.Fatalf("expected nil prior segments outside ChatHomeActive, got %+v", segs)
		}
	})

	// Enable ChatHomeActive on realm_work with a NEW active session -> prior segment returned!
	store.Update(func(st *State) {
		st.Noosphere.ChatHomeActive = true
		st.Noosphere.ActiveRealmID = "realm_work"
		st.ActiveSessionKey = "ag-agy::s-new-2"
	})
	store.Read(func(st *State) {
		segs := NoospherePriorSegments(st)
		if len(segs) != 1 || segs[0].SessionKey != "ag-agy::s-old-1" || len(segs[0].Messages) != 2 {
			t.Fatalf("expected 1 prior segment on realm_work, got %+v", segs)
		}
		// Defensive copy check
		segs[0].Messages[0].Text = "mutated"
	})
	store.Read(func(st *State) {
		segs := NoospherePriorSegments(st)
		if segs[0].Messages[0].Text != "请总结本周项目进展" {
			t.Fatalf("expected defensive copy to protect stored messages, got %q", segs[0].Messages[0].Text)
		}
	})

	// Active session itself must be excluded even if archived earlier.
	store.Update(func(st *State) {
		st.ActiveSessionKey = "ag-agy::s-old-1"
	})
	store.Read(func(st *State) {
		if segs := NoospherePriorSegments(st); len(segs) != 0 {
			t.Fatalf("active session must be excluded from prior segments, got %+v", segs)
		}
	})

	// Switching to "" (全部) sees mirrored archived history when a different session is active.
	store.Update(func(st *State) {
		st.Noosphere.ActiveRealmID = ""
		st.ActiveSessionKey = "ag-agy::s-new-2"
	})
	store.Read(func(st *State) {
		segs := NoospherePriorSegments(st)
		if len(segs) != 1 || segs[0].SessionKey != "ag-agy::s-old-1" {
			t.Fatalf("expected mirrored segment under 全部, got %+v", segs)
		}
	})

	// Deduplication & max-4 cap check.
	for i := 0; i < 6; i++ {
		store.ArchiveNoosphereSessionHistory("realm_work", NoospherePriorSegment{
			SessionKey: api.ScopeKey("ag-agy", "s-cap-"+string(rune('a'+i))),
			SessionID:  "s-cap-" + string(rune('a'+i)),
			AgentID:    "ag-agy",
			Messages:   []api.Message{{ID: "mx", Role: "user", Text: "hi"}},
		})
	}
	store.Update(func(st *State) { st.Noosphere.ActiveRealmID = "realm_work" })
	store.Read(func(st *State) {
		if segs := NoospherePriorSegments(st); len(segs) != maxNoospherePriorSegmentsPerRealm {
			t.Fatalf("expected cap of %d segments, got %d", maxNoospherePriorSegmentsPerRealm, len(segs))
		}
	})

	store.ClearNoosphereArchivedHistory("realm_work")
	store.Read(func(st *State) {
		if segs := NoospherePriorSegments(st); len(segs) != 0 {
			t.Fatalf("expected empty after ClearNoosphereArchivedHistory(realm_work), got %+v", segs)
		}
	})
}
