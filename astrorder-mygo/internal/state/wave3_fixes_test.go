package state

import (
	"testing"

	"astrorder.dev/mygo/internal/api"
)

// [CHAT-P0-05] ApplyBootstrap must clear stale Tasks, ProcessSteps, and Approvals when
// the server returns empty slices (e.g. after reconnecting once mobile/web resolved them).
func TestApplyBootstrapClearsStaleTasksProcessStepsAndApprovals(t *testing.T) {
	store := NewStore()
	sess := api.Session{
		ID:      "sess-1",
		AgentID: "ag-codex",
		Title:   "Bootstrap Cleanup Test",
		Status:  "running",
	}
	sessKey := sess.Key()

	// Seed initial state at Cursor=10 with active task + pending approval.
	store.ApplyBootstrap(api.BootstrapPayload{
		Cursor:   10,
		Sessions: []api.Session{sess},
		Tasks: []api.Task{
			{
				ID:        "task-1",
				AgentID:   sess.AgentID,
				SessionID: sess.ID,
				Kind:      "background",
				Title:     "Run migrations",
				Status:    "running",
				Command:   "go run ./cmd/migrate",
			},
		},
		Approvals: []api.Approval{
			{
				ID:        "ap-1",
				AgentID:   sess.AgentID,
				SessionID: sess.ID,
				Title:     "shell",
				Detail:    "rm -rf /tmp/demo",
				State:     "pending",
			},
		},
	})

	store.Read(func(st *State) {
		if len(st.Tasks) != 1 {
			t.Fatalf("expected 1 seeded task, got %d", len(st.Tasks))
		}
		if len(st.Approvals) != 1 {
			t.Fatalf("expected 1 seeded approval, got %d", len(st.Approvals))
		}
		if len(st.ProcessSteps[sessKey]) == 0 {
			t.Fatalf("expected process steps derived from seeded task")
		}
	})

	// A stale bootstrap (Cursor < st.Cursor) must NOT wipe newer tasks/approvals.
	store.ApplyBootstrap(api.BootstrapPayload{
		Cursor:    5,
		Sessions:  []api.Session{sess},
		Tasks:     []api.Task{},
		Approvals: []api.Approval{},
	})
	store.Read(func(st *State) {
		if len(st.Tasks) != 1 || len(st.Approvals) != 1 {
			t.Fatalf("stale cursor bootstrap should not overwrite tasks/approvals: tasks=%d approvals=%d", len(st.Tasks), len(st.Approvals))
		}
	})

	// Authoritative newer bootstrap with empty Tasks & Approvals must clear both AND recompute ProcessSteps.
	store.ApplyBootstrap(api.BootstrapPayload{
		Cursor:    12,
		Sessions:  []api.Session{sess},
		Tasks:     []api.Task{},
		Approvals: []api.Approval{},
	})
	store.Read(func(st *State) {
		if len(st.Tasks) != 0 {
			t.Fatalf("expected stale tasks to be cleared on empty bootstrap, got %+v", st.Tasks)
		}
		if len(st.Approvals) != 0 {
			t.Fatalf("expected stale approvals to be cleared on empty bootstrap, got %+v", st.Approvals)
		}
		if len(st.ProcessSteps[sessKey]) != 0 {
			t.Fatalf("expected stale task-derived process steps to be cleared, got %+v", st.ProcessSteps[sessKey])
		}
	})

	// Re-seed and confirm Cursor=0 full reset also clears empty slices.
	store.ApplyBootstrap(api.BootstrapPayload{
		Cursor:   15,
		Sessions: []api.Session{sess},
		Tasks:    []api.Task{{ID: "task-2", AgentID: sess.AgentID, SessionID: sess.ID, Kind: "background", Title: "Build", Status: "running"}},
		Approvals: []api.Approval{
			{ID: "ap-2", AgentID: sess.AgentID, SessionID: sess.ID, Title: "write", State: "pending"},
		},
	})
	store.ApplyBootstrap(api.BootstrapPayload{
		Cursor:    0,
		Sessions:  []api.Session{sess},
		Tasks:     nil,
		Approvals: nil,
	})
	store.Read(func(st *State) {
		if len(st.Tasks) != 0 || len(st.Approvals) != 0 || len(st.ProcessSteps[sessKey]) != 0 {
			t.Fatalf("cursor=0 bootstrap failed to clear stale tasks/approvals/steps: tasks=%d approvals=%d steps=%d",
				len(st.Tasks), len(st.Approvals), len(st.ProcessSteps[sessKey]))
		}
	})
}

// [CHAT-P0-06] Verify SidecarWebAI tab, PendingWebAIAsk handoff queue, and per-session persistence.
func TestSidecarWebAIOpenClearAndSessionPersistence(t *testing.T) {
	store := NewStore()
	s1 := api.Session{ID: "s1", AgentID: "ag-1", Title: "Session 1"}
	s2 := api.Session{ID: "s2", AgentID: "ag-1", Title: "Session 2"}
	store.ApplyBootstrap(api.BootstrapPayload{Cursor: 1, Sessions: []api.Session{s1, s2}})
	store.SetActiveSession(s1.AgentID, s1.ID)

	store.OpenWebAI("chatgpt", []string{"chatgpt", "gemini", "grok"}, "请帮我评审这个 SQL 索引方案")
	var seq1 uint64
	store.Read(func(st *State) {
		if !st.Sidecar.Open || st.Sidecar.Tab != SidecarWebAI {
			t.Fatalf("expected Sidecar open on SidecarWebAI, got open=%v tab=%q", st.Sidecar.Open, st.Sidecar.Tab)
		}
		if st.Sidecar.PendingWebAIAsk == nil {
			t.Fatalf("expected PendingWebAIAsk to be populated")
		}
		seq1 = st.Sidecar.PendingWebAIAsk.Seq
		if seq1 == 0 || st.Sidecar.PendingWebAIAsk.Text != "请帮我评审这个 SQL 索引方案" ||
			len(st.Sidecar.PendingWebAIAsk.ProviderIDs) != 3 || st.Sidecar.PendingWebAIAsk.ProviderID != "chatgpt" {
			t.Fatalf("unexpected PendingWebAIAsk: %+v", st.Sidecar.PendingWebAIAsk)
		}
	})

	// Clearing with a wrong seq must not drop the pending request.
	store.ClearPendingWebAIAsk(seq1 + 99)
	store.Read(func(st *State) {
		if st.Sidecar.PendingWebAIAsk == nil {
			t.Fatalf("mismatched seq should not clear PendingWebAIAsk")
		}
	})

	// Switch session and switch back: s1 retains SidecarWebAI state, s2 starts clean.
	store.SetActiveSession(s2.AgentID, s2.ID)
	store.Read(func(st *State) {
		if st.Sidecar.Open || st.Sidecar.PendingWebAIAsk != nil {
			t.Fatalf("expected s2 sidecar clean, got %+v", st.Sidecar)
		}
	})
	store.SetActiveSession(s1.AgentID, s1.ID)
	store.Read(func(st *State) {
		if !st.Sidecar.Open || st.Sidecar.Tab != SidecarWebAI || st.Sidecar.PendingWebAIAsk == nil {
			t.Fatalf("expected s1 SidecarWebAI restored, got %+v", st.Sidecar)
		}
	})

	// Clear with matching seq.
	store.ClearPendingWebAIAsk(seq1)
	store.Read(func(st *State) {
		if st.Sidecar.PendingWebAIAsk != nil {
			t.Fatalf("expected PendingWebAIAsk cleared, got %+v", st.Sidecar.PendingWebAIAsk)
		}
	})
}

// [CHAT-P1-01 / CHAT-P1-10] SetSessionModels persists capability & read-only fields, and
// SetActiveSession resets stale model/effort/readonly/approval state when switching sessions.
func TestSetSessionModelsCapabilitiesAndSetActiveSessionResetsStaleConfig(t *testing.T) {
	store := NewStore()
	s1 := api.Session{ID: "s1", AgentID: "ag-1", Title: "Codex Session", SelectedModelProvider: "openai", SelectedModel: "gpt-5", SelectedApprovalMode: "manual"}
	s2 := api.Session{ID: "s2", AgentID: "ag-2", Title: "Blank Session"}
	store.ApplyBootstrap(api.BootstrapPayload{Cursor: 1, Sessions: []api.Session{s1, s2}})
	store.SetActiveSession(s1.AgentID, s1.ID)

	store.SetSessionModels(
		[]api.ModelChoice{
			{Provider: "openai", Model: "gpt-5", Label: "GPT-5"},
		},
		&api.SessionModelBinding{
			Provider:          "openai",
			Model:             "gpt-5",
			ReasoningEffort:   "high",
			SupportedEfforts:  []string{"low", "high"},
			ReasoningReadOnly: true,
			ModelReadOnly:     true,
			ReadOnly:          true,
			Deferred:          true,
			Detail:            "会话由远端托管，模型只读",
		},
	)

	store.Read(func(st *State) {
		if len(st.Composer.SupportedEfforts) != 2 || st.Composer.SupportedEfforts[0] != "low" || st.Composer.SupportedEfforts[1] != "high" {
			t.Fatalf("unexpected SupportedEfforts: %v", st.Composer.SupportedEfforts)
		}
		if !st.Composer.ReasoningReadOnly || !st.Composer.ModelReadOnly || !st.Composer.SessionModelReadOnly || !st.Composer.ModelDeferred {
			t.Fatalf("expected readonly/deferred flags preserved: %+v", st.Composer)
		}
		if st.Composer.ModelReadOnlyDetail != "会话由远端托管，模型只读" {
			t.Fatalf("unexpected ModelReadOnlyDetail: %q", st.Composer.ModelReadOnlyDetail)
		}
	})

	// Switching to s2 (which has no SelectedModel/ApprovalMode) must reset all stale s1 model & readonly state.
	store.SetActiveSession(s2.AgentID, s2.ID)
	store.Read(func(st *State) {
		if st.Composer.SelectedProvider != "" || st.Composer.SelectedModel != "" || st.Composer.SelectedEffort != "" {
			t.Fatalf("expected stale model/effort cleared on session switch, got provider=%q model=%q effort=%q",
				st.Composer.SelectedProvider, st.Composer.SelectedModel, st.Composer.SelectedEffort)
		}
		if len(st.Composer.ModelGroups) != 0 || len(st.Composer.ModelChoices) != 0 || len(st.Composer.SupportedEfforts) != 0 {
			t.Fatalf("expected stale model choices/groups/efforts cleared")
		}
		if st.Composer.ReasoningReadOnly || st.Composer.ModelReadOnly || st.Composer.SessionModelReadOnly || st.Composer.ModelDeferred || st.Composer.ModelReadOnlyDetail != "" {
			t.Fatalf("expected readonly/deferred flags cleared on session switch: %+v", st.Composer)
		}
		if st.Composer.ApprovalMode != "" {
			t.Fatalf("expected stale ApprovalMode cleared when target session has none, got %q", st.Composer.ApprovalMode)
		}
	})
}

// [CHAT-P1-09] Project Draft Shelf preserves SessionRefs on stash/restore/wire round-trip
// and never clobbers uploaded attachment Size to 0 when RawBytes is empty.
func TestDraftShelfPreservesSessionRefsAndUploadedAttachmentSize(t *testing.T) {
	mgr := NewDraftShelfManager()
	projID := "proj-alpha"
	refs := []ComposerSessionRef{
		{Key: "ag-1::sess-ref-1", ID: "sess-ref-1", AgentID: "ag-1", Title: "架构讨论"},
	}
	uploadedAtt := ComposerAttachment{
		Key: "att-1",
		Attachment: api.Attachment{
			ID:        "srv-att-99",
			Name:      "architecture.pdf",
			MediaType: "application/pdf",
			Size:      8192,
			URL:       "/api/v1/attachments/srv-att-99",
		},
		// RawBytes is intentionally empty for an already-uploaded server attachment!
	}

	// 1. Stash when ONLY SessionRefs is present must still stash (not toggle popover!).
	onlyRefRes := mgr.ClickStashOrToggleWithRefs(projID, "主会话", "", nil, refs)
	if onlyRefRes.Action != "stashed" {
		t.Fatalf("expected stash when only SessionRefs present, got %+v", onlyRefRes)
	}
	if len(onlyRefRes.NextSessionRefs) != 0 {
		t.Fatalf("expected composer SessionRefs cleared after stash, got %+v", onlyRefRes.NextSessionRefs)
	}

	// 2. Stash text + uploaded attachment + SessionRefs.
	res := mgr.ClickStashOrToggleWithRefs(projID, "主会话", "结合引用继续推进", []ComposerAttachment{uploadedAtt}, refs)
	if res.Action != "stashed" {
		t.Fatalf("expected second draft stashed, got %+v", res)
	}

	// 3. Round-trip through ToWireEntries -> Load (simulating backend SQLite persistence).
	wire := mgr.ToWireEntries(projID)
	if len(wire) != 2 {
		t.Fatalf("expected 2 wire entries, got %d", len(wire))
	}
	mgr2 := NewDraftShelfManager()
	mgr2.Load(projID, 7, wire)

	loaded := mgr2.List(projID)
	if len(loaded) != 2 {
		t.Fatalf("expected 2 loaded drafts, got %d", len(loaded))
	}
	newest := loaded[0]
	if newest.Text != "结合引用继续推进" {
		t.Fatalf("unexpected newest draft text: %q", newest.Text)
	}
	if len(newest.SessionRefs) != 1 || newest.SessionRefs[0].ID != "sess-ref-1" || newest.SessionRefs[0].Title != "架构讨论" {
		t.Fatalf("SessionRefs lost on wire round-trip: %+v", newest.SessionRefs)
	}
	if len(newest.Attachments) != 1 || newest.Attachments[0].Attachment.Size != 8192 {
		t.Fatalf("uploaded attachment Size clobbered on Load: %+v", newest.Attachments)
	}

	// 4. Restore newest draft while composer currently holds another SessionRef (swap!).
	curRefs := []ComposerSessionRef{{Key: "ag-2::sess-cur", ID: "sess-cur", AgentID: "ag-2", Title: "当前上下文"}}
	restored, ok := mgr2.RestoreDraftWithRefs(projID, newest.ID, "主会话", "当前正在编辑", nil, curRefs)
	if !ok || restored.NextText != "结合引用继续推进" {
		t.Fatalf("unexpected restore result: ok=%v res=%+v", ok, restored)
	}
	if len(restored.NextSessionRefs) != 1 || restored.NextSessionRefs[0].ID != "sess-ref-1" {
		t.Fatalf("expected restored SessionRefs, got %+v", restored.NextSessionRefs)
	}
	afterSwap := mgr2.List(projID)
	if len(afterSwap) != 2 || len(afterSwap[0].SessionRefs) != 1 || afterSwap[0].SessionRefs[0].ID != "sess-cur" {
		t.Fatalf("expected swapped draft to retain current SessionRefs, got %+v", afterSwap)
	}
}

// [CHAT-P1-06] RestoreSessionComposerDraft restores into active composer or persists off-session draft.
func TestRestoreSessionComposerDraftActiveAndInactive(t *testing.T) {
	store := NewStore()
	s1 := api.Session{ID: "s1", AgentID: "ag-1", Title: "S1"}
	s2 := api.Session{ID: "s2", AgentID: "ag-1", Title: "S2"}
	store.ApplyBootstrap(api.BootstrapPayload{Cursor: 1, Sessions: []api.Session{s1, s2}})
	store.SetActiveSession(s1.AgentID, s1.ID)

	att := ComposerAttachment{Key: "a1", Attachment: api.Attachment{ID: "att-1", Name: "doc.md", Size: 128}}
	ref := ComposerSessionRef{Key: "ag-1::ref-1", ID: "ref-1", AgentID: "ag-1", Title: "Ref"}

	// Restore for active session s1.
	store.RestoreSessionComposerDraft(s1.Key(), "失败回滚内容", []ComposerAttachment{att}, []ComposerSessionRef{ref})
	store.Read(func(st *State) {
		if st.Composer.Input != "失败回滚内容" || len(st.Composer.Attachments) != 1 || len(st.Composer.SessionRefs) != 1 {
			t.Fatalf("expected active composer restored, got %+v", st.Composer)
		}
	})

	// Clear s1 (as submitComposer does on send), switch to s2, then restore a failed send from s1:
	// must NOT clobber s2's composer and must populate s1's ComposerDrafts!
	store.Update(func(st *State) {
		st.Composer.Input = ""
		st.Composer.Attachments = nil
		st.Composer.SessionRefs = nil
	})
	store.SetActiveSession(s2.AgentID, s2.ID)
	store.Update(func(st *State) { st.Composer.Input = "s2 正在输入" })
	store.RestoreSessionComposerDraft(s1.Key(), "s1 跨会话回滚", []ComposerAttachment{att}, []ComposerSessionRef{ref})
	store.Read(func(st *State) {
		if st.Composer.Input != "s2 正在输入" {
			t.Fatalf("off-session restore clobbered active composer: %q", st.Composer.Input)
		}
		d, ok := st.ComposerDrafts[s1.Key()]
		if !ok || d.Text != "s1 跨会话回滚" || len(d.Attachments) != 1 || len(d.SessionRefs) != 1 {
			t.Fatalf("expected s1 off-session draft persisted in ComposerDrafts, got ok=%v draft=%+v", ok, d)
		}
	})
}
