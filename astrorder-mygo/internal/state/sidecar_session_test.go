package state

import (
	"fmt"
	"sync"
	"testing"

	"astrorder.dev/mygo/internal/api"
	"astrorder.dev/mygo/internal/theme"
)

func seedTwoSessionStore() *Store {
	store := NewStore()
	store.ApplyBootstrap(api.BootstrapPayload{
		Agents: []api.Agent{
			{ID: "agy-1", Kind: "antigravity", Name: "AGY"},
		},
		Sessions: []api.Session{
			{ID: "sess-a", AgentID: "agy-1", Title: "Session A", Workspace: "/ws/a", Status: "idle"},
			{ID: "sess-b", AgentID: "agy-1", Title: "Session B", Workspace: "/ws/b", Status: "idle"},
			{ID: "sess-c", AgentID: "agy-1", Title: "Session C", Workspace: "/ws/c", Status: "idle"},
		},
	})
	return store
}

func TestSidecarPerSessionOpenTabsAndSelectionIsolation(t *testing.T) {
	store := seedTwoSessionStore()
	keyA := api.ScopeKey("agy-1", "sess-a")
	keyB := api.ScopeKey("agy-1", "sess-b")

	// 1. Session A opens Sidecar on Files + dedicated file tab with file tree & selection.
	store.SetActiveSession("agy-1", "sess-a")
	store.OpenSidecar(SidecarFiles)
	fileTabA := SidecarTab("file:/ws/a/main.go")
	store.Update(func(st *State) {
		st.Sidecar.FileTree = api.FileTree{
			Root:  "/ws/a",
			Items: []api.FileTreeEntry{{Name: "main.go", Path: "/ws/a/main.go"}},
		}
		st.Sidecar.SelectedFilePath = "/ws/a/main.go"
		st.Sidecar.SelectedFileContent = "package main // A"
		st.Sidecar.GitStatus = api.GitStatus{
			Workspace:     "/ws/a",
			CurrentBranch: "feat/a",
			Files:         []api.GitFile{{Path: "main.go", Status: "M"}},
		}
		st.Sidecar.Loading = true
	})
	store.OpenSidecar(fileTabA)

	// 2. Switch to Session B -> Sidecar MUST be closed with clean default state!
	store.SetActiveSession("agy-1", "sess-b")
	store.Read(func(st *State) {
		if st.Sidecar.Open {
			t.Fatalf("expected Sidecar CLOSED in fresh Session B, got Open=true (tab=%q)", st.Sidecar.Tab)
		}
		if st.Sidecar.Tab != SidecarWelcome {
			t.Fatalf("expected SidecarWelcome in fresh Session B, got %q", st.Sidecar.Tab)
		}
		if len(st.Sidecar.OpenTabs) != 0 {
			t.Fatalf("expected empty OpenTabs in fresh Session B, got %v", st.Sidecar.OpenTabs)
		}
		if st.Sidecar.SelectedFilePath != "" || st.Sidecar.SelectedFileContent != "" {
			t.Fatalf("expected empty SelectedFile in fresh Session B, got %q / %q", st.Sidecar.SelectedFilePath, st.Sidecar.SelectedFileContent)
		}
		if len(st.Sidecar.FileTree.Items) != 0 || st.Sidecar.GitStatus.EffectiveBranch() != "" {
			t.Fatalf("expected clean FileTree/GitStatus in Session B, got tree=%+v git=%+v", st.Sidecar.FileTree, st.Sidecar.GitStatus)
		}
		if st.Sidecar.Loading {
			t.Fatal("expected Loading=false after switching to fresh Session B")
		}
	})

	// 3. Open Sidecar in Session B on Terminal tab.
	store.OpenSidecar(SidecarTerminal)
	store.Update(func(st *State) {
		st.Sidecar.SelectedFilePath = "/ws/b/app.go"
		st.Sidecar.SelectedFileContent = "package b"
	})

	// 4. Switch back to Session A -> Session A restores OPEN on fileTabA with its OpenTabs, FileTree, and SelectedFilePath!
	store.SetActiveSession("agy-1", "sess-a")
	store.Read(func(st *State) {
		if !st.Sidecar.Open {
			t.Fatal("expected Sidecar OPEN when returning to Session A")
		}
		if st.Sidecar.Tab != fileTabA {
			t.Fatalf("expected Session A active tab %q, got %q", fileTabA, st.Sidecar.Tab)
		}
		if len(st.Sidecar.OpenTabs) != 2 || st.Sidecar.OpenTabs[0] != SidecarFiles || st.Sidecar.OpenTabs[1] != fileTabA {
			t.Fatalf("unexpected Session A OpenTabs: %v", st.Sidecar.OpenTabs)
		}
		if st.Sidecar.SelectedFilePath != "/ws/a/main.go" || st.Sidecar.SelectedFileContent != "package main // A" {
			t.Fatalf("unexpected Session A selected file: %q / %q", st.Sidecar.SelectedFilePath, st.Sidecar.SelectedFileContent)
		}
		if st.Sidecar.FileTree.Root != "/ws/a" || len(st.Sidecar.FileTree.Items) != 1 {
			t.Fatalf("unexpected Session A FileTree: %+v", st.Sidecar.FileTree)
		}
		if st.Sidecar.GitStatus.EffectiveBranch() != "feat/a" {
			t.Fatalf("unexpected Session A GitStatus: %+v", st.Sidecar.GitStatus)
		}
		if st.Sidecar.Loading {
			t.Fatal("transient Loading flag must clear on session switch")
		}
	})

	// 5. Saved snapshots in SidecarBySession reflect both sessions cleanly.
	scA, okA := store.SidecarForSession(keyA)
	scB, okB := store.SidecarForSession(keyB)
	if !okA || !okB {
		t.Fatalf("expected saved Sidecar state for both sessions, okA=%v okB=%v", okA, okB)
	}
	if !scA.Open || scA.Tab != fileTabA {
		t.Fatalf("unexpected saved Sidecar for A: %+v", scA)
	}
	if !scB.Open || scB.Tab != SidecarTerminal || scB.SelectedFilePath != "/ws/b/app.go" {
		t.Fatalf("unexpected saved Sidecar for B: %+v", scB)
	}
}

func TestSidecarClosingInOneSessionDoesNotAffectAnother(t *testing.T) {
	store := seedTwoSessionStore()

	// Open Sidecar in Session A (Files) and Session B (Terminal).
	store.SetActiveSession("agy-1", "sess-a")
	store.OpenSidecar(SidecarFiles)
	store.SetActiveSession("agy-1", "sess-b")
	store.OpenSidecar(SidecarTerminal)

	// Switch back to A and close Sidecar via CloseSidecar().
	store.SetActiveSession("agy-1", "sess-a")
	store.CloseSidecar()
	store.Read(func(st *State) {
		if st.Sidecar.Open {
			t.Fatal("expected Session A Sidecar closed after CloseSidecar")
		}
		if st.Sidecar.Tab != SidecarFiles || len(st.Sidecar.OpenTabs) != 1 {
			t.Fatalf("CloseSidecar should preserve Session A tabs for reopen, got tab=%q openTabs=%v", st.Sidecar.Tab, st.Sidecar.OpenTabs)
		}
	})

	// Session B must still be OPEN on Terminal!
	store.SetActiveSession("agy-1", "sess-b")
	store.Read(func(st *State) {
		if !st.Sidecar.Open || st.Sidecar.Tab != SidecarTerminal {
			t.Fatalf("closing Sidecar in A must not close B; got open=%v tab=%q", st.Sidecar.Open, st.Sidecar.Tab)
		}
	})

	// Also verify direct st.Sidecar.Open = false mutation (used by sidecar/panel.go collapse button) persists!
	store.Update(func(st *State) {
		st.Sidecar.Open = false
	})
	store.SetActiveSession("agy-1", "sess-a")
	store.Read(func(st *State) {
		if st.Sidecar.Open {
			t.Fatal("Session A should still be closed")
		}
	})
	// Re-opening Session A via ToggleSidecar restores Files tab without touching Session B.
	store.ToggleSidecar()
	store.Read(func(st *State) {
		if !st.Sidecar.Open || st.Sidecar.Tab != SidecarFiles {
			t.Fatalf("ToggleSidecar in A should reopen Files tab, got open=%v tab=%q", st.Sidecar.Open, st.Sidecar.Tab)
		}
	})

	// Session B must remain CLOSED because it was directly collapsed above.
	store.SetActiveSession("agy-1", "sess-b")
	store.Read(func(st *State) {
		if st.Sidecar.Open || st.Sidecar.Tab != SidecarTerminal {
			t.Fatalf("Session B direct collapse must persist across switch, got open=%v tab=%q", st.Sidecar.Open, st.Sidecar.Tab)
		}
	})
}

func TestSidecarWidthCarriesGloballyAcrossSessions(t *testing.T) {
	store := seedTwoSessionStore()

	store.SetActiveSession("agy-1", "sess-a")
	store.OpenSidecar(SidecarFiles)
	store.SetSidecarWidth(680)

	// Unseen Session B starts closed, yet inherits global preferred width 680.
	store.SetActiveSession("agy-1", "sess-b")
	store.Read(func(st *State) {
		if st.Sidecar.Open {
			t.Fatal("Session B must start closed")
		}
		if st.Sidecar.Width != 680 {
			t.Fatalf("Session B width = %v, want 680", st.Sidecar.Width)
		}
	})

	// Resize in Session B -> carries back to already-visited Session A AND new Session C!
	store.OpenSidecar(SidecarChanges)
	store.SetSidecarWidth(740)

	store.SetActiveSession("agy-1", "sess-a")
	store.Read(func(st *State) {
		if !st.Sidecar.Open || st.Sidecar.Tab != SidecarFiles {
			t.Fatalf("Session A lost state on return: open=%v tab=%q", st.Sidecar.Open, st.Sidecar.Tab)
		}
		if st.Sidecar.Width != 740 {
			t.Fatalf("Session A width = %v, want 740", st.Sidecar.Width)
		}
	})

	store.SetActiveSession("agy-1", "sess-c")
	store.Read(func(st *State) {
		if st.Sidecar.Open {
			t.Fatal("Session C must start closed")
		}
		if st.Sidecar.Width != 740 {
			t.Fatalf("Session C width = %v, want 740", st.Sidecar.Width)
		}
	})

	// Clamping boundaries still hold.
	store.SetSidecarWidth(9999)
	store.SetActiveSession("agy-1", "sess-a")
	store.Read(func(st *State) {
		if st.Sidecar.Width != theme.SidecarMaxWidth {
			t.Fatalf("expected clamped max width %v, got %v", theme.SidecarMaxWidth, st.Sidecar.Width)
		}
	})
}

func TestSidecarTabMutatorsAndHomeChatNoosphereIsolation(t *testing.T) {
	store := seedTwoSessionStore()
	store.Update(func(st *State) {
		st.Sessions[api.ScopeKey("agy-1", "noo-realm-1")] = api.Session{
			ID: "noo-realm-1", AgentID: "agy-1", Title: "识海 · 工作", Status: "idle",
		}
		st.Sessions[api.ScopeKey("agy-1", "noo-realm-2")] = api.Session{
			ID: "noo-realm-2", AgentID: "agy-1", Title: "识海 · 投资", Status: "idle",
		}
	})

	// Session A opens Files + Changes, closes Changes -> falls back to Files, then views Welcome menu.
	store.SetActiveSession("agy-1", "sess-a")
	store.OpenSidecar(SidecarFiles)
	store.OpenSidecar(SidecarChanges)
	store.CloseSidecarTab(SidecarChanges)
	store.Read(func(st *State) {
		if st.Sidecar.Tab != SidecarFiles || len(st.Sidecar.OpenTabs) != 1 {
			t.Fatalf("after CloseSidecarTab(Changes): tab=%q openTabs=%v", st.Sidecar.Tab, st.Sidecar.OpenTabs)
		}
	})
	store.ShowSidecarWelcome()
	store.Read(func(st *State) {
		if !st.Sidecar.Open || st.Sidecar.Tab != SidecarWelcome || len(st.Sidecar.OpenTabs) != 1 {
			t.Fatalf("after ShowSidecarWelcome: open=%v tab=%q openTabs=%v", st.Sidecar.Open, st.Sidecar.Tab, st.Sidecar.OpenTabs)
		}
	})

	// Simulate ReturnChatHome with no bound Noosphere session (ActiveSessionKey cleared to "").
	store.Update(func(st *State) {
		st.ActiveSessionKey = ""
		st.Noosphere.ChatHomeActive = true
	})
	store.Read(func(st *State) {
		if st.Sidecar.Open {
			t.Fatalf("empty home scope should start with Sidecar closed, got open=true tab=%q", st.Sidecar.Tab)
		}
		if len(st.Sidecar.OpenTabs) != 0 {
			t.Fatalf("empty home scope should not inherit Session A tabs, got %v", st.Sidecar.OpenTabs)
		}
	})

	// Simulate selectNoosphereHomeSession for Realm 1 (SetActiveSession + ChatHomeActive=true).
	store.SetActiveSession("agy-1", "noo-realm-1")
	store.Update(func(st *State) { st.Noosphere.ChatHomeActive = true })
	store.OpenSidecar(SidecarBlackboard)

	// Switch to Realm 2 inside 识海对话页 -> Realm 2 starts closed, isolated from Realm 1!
	store.SetActiveSession("agy-1", "noo-realm-2")
	store.Update(func(st *State) { st.Noosphere.ChatHomeActive = true })
	store.Read(func(st *State) {
		if st.Sidecar.Open {
			t.Fatal("Realm 2 must start with Sidecar closed")
		}
	})

	// Return to Realm 1 -> Blackboard is open again!
	store.SetActiveSession("agy-1", "noo-realm-1")
	store.Update(func(st *State) { st.Noosphere.ChatHomeActive = true })
	store.Read(func(st *State) {
		if !st.Sidecar.Open || st.Sidecar.Tab != SidecarBlackboard {
			t.Fatalf("Realm 1 should restore Blackboard open, got open=%v tab=%q", st.Sidecar.Open, st.Sidecar.Tab)
		}
	})

	// Return to Session A -> Welcome view with preserved [Files] tab is restored!
	store.SetActiveSession("agy-1", "sess-a")
	store.Read(func(st *State) {
		if !st.Sidecar.Open || st.Sidecar.Tab != SidecarWelcome || len(st.Sidecar.OpenTabs) != 1 || st.Sidecar.OpenTabs[0] != SidecarFiles {
			t.Fatalf("Session A should restore Welcome + [Files], got open=%v tab=%q openTabs=%v", st.Sidecar.Open, st.Sidecar.Tab, st.Sidecar.OpenTabs)
		}
	})

	// SetSidecarTab switches tab without forcing Open=true when closed.
	store.CloseSidecar()
	store.SetSidecarTab(SidecarPreview)
	store.Read(func(st *State) {
		if st.Sidecar.Open {
			t.Fatal("SetSidecarTab must not force Open=true")
		}
		if st.Sidecar.Tab != SidecarPreview || len(st.Sidecar.OpenTabs) != 2 {
			t.Fatalf("SetSidecarTab did not update tab/openTabs: tab=%q openTabs=%v", st.Sidecar.Tab, st.Sidecar.OpenTabs)
		}
	})
}

func TestSidecarSimultaneousSessionAndSidecarUpdateAndSliceIsolation(t *testing.T) {
	store := seedTwoSessionStore()

	// Simultaneous ActiveSessionKey + Sidecar setup in one Update must preserve explicit Sidecar fields.
	store.Update(func(st *State) {
		st.ActiveSessionKey = api.ScopeKey("agy-1", "sess-a")
		st.Sidecar.Open = true
		st.Sidecar.Tab = SidecarFiles
		st.Sidecar.OpenTabs = []SidecarTab{SidecarFiles}
		st.Sidecar.Blackboard = []api.BlackboardEntry{{Key: "k1", Value: "v1"}}
	})

	// Verify detached cloning via SidecarForSession.
	snapA, ok := store.SidecarForSession(api.ScopeKey("agy-1", "sess-a"))
	if !ok || !snapA.Open || len(snapA.Blackboard) != 1 {
		t.Fatalf("unexpected snapA: ok=%v %+v", ok, snapA)
	}
	snapA.OpenTabs[0] = SidecarTerminal
	snapA.Blackboard[0].Value = "mutated"

	// Switch to B and back to A -> original A state must be uncorrupted.
	store.SetActiveSession("agy-1", "sess-b")
	store.SetActiveSession("agy-1", "sess-a")
	store.Read(func(st *State) {
		if len(st.Sidecar.OpenTabs) != 1 || st.Sidecar.OpenTabs[0] != SidecarFiles {
			t.Fatalf("OpenTabs aliased/mutated: %v", st.Sidecar.OpenTabs)
		}
		if len(st.Sidecar.Blackboard) != 1 || st.Sidecar.Blackboard[0].Value != "v1" {
			t.Fatalf("Blackboard aliased/mutated: %+v", st.Sidecar.Blackboard)
		}
	})

	// Re-selecting the already active session is a no-op for Sidecar state.
	store.SetActiveSession("agy-1", "sess-a")
	store.Read(func(st *State) {
		if !st.Sidecar.Open || st.Sidecar.Tab != SidecarFiles {
			t.Fatalf("re-selecting active session altered Sidecar: open=%v tab=%q", st.Sidecar.Open, st.Sidecar.Tab)
		}
	})
}

func TestSidecarSessionSwitchingConcurrentRaceSafe(t *testing.T) {
	store := seedTwoSessionStore()
	sessions := []string{"sess-a", "sess-b", "sess-c"}

	var wg sync.WaitGroup
	for g := 0; g < 6; g++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			for i := 0; i < 60; i++ {
				sid := sessions[(id+i)%len(sessions)]
				store.SetActiveSession("agy-1", sid)
				switch i % 5 {
				case 0:
					store.OpenSidecar(SidecarFiles)
				case 1:
					store.ToggleSidecar()
				case 2:
					store.SetSidecarWidth(float32(420 + (i%5)*40))
				case 3:
					store.OpenSidecar(SidecarTab(fmt.Sprintf("file:/ws/%s/f%d.go", sid, i%3)))
				case 4:
					store.CloseSidecar()
				}
				_, _ = store.SidecarForSession(api.ScopeKey("agy-1", sid))
				store.Read(func(st *State) {
					_ = st.Sidecar.Open
					_ = st.Sidecar.Tab
					_ = len(st.Sidecar.OpenTabs)
					_ = st.Sidecar.Width
				})
			}
		}(g)
	}
	wg.Wait()
}
