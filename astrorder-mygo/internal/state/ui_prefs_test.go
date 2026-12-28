package state

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

func TestUIPrefsDisabledByDefaultInNewStore(t *testing.T) {
	prefsPath := filepath.Join(t.TempDir(), "Astrorder", "mygo-ui-prefs.json")
	restore := SetUIPrefsPathForTest(prefsPath)
	defer restore()

	store := NewStore()
	if store.UIPrefsPersistenceEnabled() {
		t.Fatalf("expected NewStore() persistence disabled by default")
	}

	store.SetProjectCollapsed("project:local\x00proj-1", true)
	store.SetAllProjectsCollapsed([]string{"project:local\x00proj-2"}, true)
	if err := store.SaveUIPrefs(); err != nil {
		t.Fatalf("SaveUIPrefs when disabled: %v", err)
	}
	if _, err := os.Stat(prefsPath); !os.IsNotExist(err) {
		t.Fatalf("expected no prefs file created when persistence is disabled, stat err=%v", err)
	}

	// Pre-populate disk file and verify LoadUIPrefs is also a no-op when disabled.
	if err := os.MkdirAll(filepath.Dir(prefsPath), 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	if err := os.WriteFile(prefsPath, []byte(`{"sidebar_collapsed":true,"nav_folded":true}`), 0o600); err != nil {
		t.Fatalf("write seed prefs: %v", err)
	}

	store2 := NewStore()
	if err := store2.LoadUIPrefs(); err != nil {
		t.Fatalf("LoadUIPrefs when disabled: %v", err)
	}
	store2.Read(func(st *State) {
		if st.Sidebar.Collapsed || st.Sidebar.NavFolded {
			t.Fatalf("expected LoadUIPrefs no-op when disabled, got collapsed=%v navFolded=%v", st.Sidebar.Collapsed, st.Sidebar.NavFolded)
		}
	})
}

func TestUIPrefsSaveAndLoadRoundTrip(t *testing.T) {
	dir := t.TempDir()
	prefsPath := filepath.Join(dir, "Astrorder", "mygo-ui-prefs.json")
	restore := SetUIPrefsPathForTest(prefsPath)
	defer restore()

	s1 := NewStore()
	s1.EnableUIPrefsPersistence(true)

	// Loading when file does not exist yet must succeed cleanly without clobbering defaults.
	if err := s1.LoadUIPrefs(); err != nil {
		t.Fatalf("LoadUIPrefs on missing file: %v", err)
	}

	projA := "project:local\x00proj-alpha"
	projB := "workspace:connection:local\x00/work/beta"
	projC := "project:ssh-lab\x00proj-gamma"

	s1.SetProjectCollapsed(projA, true)
	s1.SetProjectCollapsed(projB, true)
	s1.SetProjectCollapsed(projC, true)
	// Expanding projC should delete the key rather than persisting explicit false.
	s1.SetProjectCollapsed(projC, false)

	s1.Update(func(st *State) {
		st.Sidebar.Collapsed = true
		st.Sidebar.BotsCollapsed = true
		st.Sidebar.HideBotProjects = true
		st.Sidebar.NavFolded = true
		st.Sidebar.ConnectionFilter = "ssh-lab"
		st.Sidebar.AgentFilter = "antigravity"
	})
	if err := s1.SaveUIPrefs(); err != nil {
		t.Fatalf("SaveUIPrefs: %v", err)
	}

	// Verify atomic write left no .tmp files behind and omitted false keys.
	entries, err := os.ReadDir(filepath.Dir(prefsPath))
	if err != nil {
		t.Fatalf("readdir: %v", err)
	}
	for _, ent := range entries {
		if strings.HasSuffix(ent.Name(), ".tmp") {
			t.Fatalf("found leftover temp file %q after atomic write", ent.Name())
		}
	}
	raw, err := os.ReadFile(prefsPath)
	if err != nil {
		t.Fatalf("read prefs file: %v", err)
	}
	var persisted UIPrefs
	if err := json.Unmarshal(raw, &persisted); err != nil {
		t.Fatalf("unmarshal persisted prefs: %v", err)
	}
	if _, hasC := persisted.CollapsedProjects[projC]; hasC {
		t.Fatalf("expected expanded project %q deleted from persisted map, got %v", projC, persisted.CollapsedProjects)
	}

	// Round-trip into a brand new Store.
	s2 := NewStore()
	s2.EnableUIPrefsPersistence(true)
	if err := s2.LoadUIPrefs(); err != nil {
		t.Fatalf("LoadUIPrefs into s2: %v", err)
	}
	s2.Read(func(st *State) {
		if !st.Sidebar.CollapsedProjects[projA] || !st.Sidebar.CollapsedProjects[projB] {
			t.Fatalf("expected projA & projB collapsed, got %v", st.Sidebar.CollapsedProjects)
		}
		if len(st.Sidebar.CollapsedProjects) != 2 {
			t.Fatalf("expected exactly 2 collapsed projects, got %v", st.Sidebar.CollapsedProjects)
		}
		if !st.Sidebar.Collapsed {
			t.Fatalf("expected Sidebar.Collapsed=true")
		}
		if !st.Sidebar.BotsCollapsed {
			t.Fatalf("expected Sidebar.BotsCollapsed=true")
		}
		if !st.Sidebar.HideBotProjects {
			t.Fatalf("expected Sidebar.HideBotProjects=true")
		}
		if !st.Sidebar.NavFolded {
			t.Fatalf("expected Sidebar.NavFolded=true")
		}
		if st.Sidebar.ConnectionFilter != "ssh-lab" {
			t.Fatalf("ConnectionFilter = %q, want ssh-lab", st.Sidebar.ConnectionFilter)
		}
		if st.Sidebar.AgentFilter != "antigravity" {
			t.Fatalf("AgentFilter = %q, want antigravity", st.Sidebar.AgentFilter)
		}
	})
}

func TestUIPrefsSetAllProjectsCollapsedAtomicAndPersisted(t *testing.T) {
	prefsPath := filepath.Join(t.TempDir(), "mygo-ui-prefs.json")
	restore := SetUIPrefsPathForTest(prefsPath)
	defer restore()

	s1 := NewStore()
	s1.EnableUIPrefsPersistence(true)

	keys := []string{
		"project:local\x00p1",
		"project:local\x00p2",
		"workspace:connection:local\x00/repo/p3",
	}

	verBefore := s1.Version()
	s1.SetAllProjectsCollapsed(keys, true)
	if got := s1.Version(); got != verBefore+1 {
		t.Fatalf("expected single atomic version bump on collapse-all: before=%d after=%d", verBefore, got)
	}

	// Verify persisted immediately via fresh Store.
	s2 := NewStore()
	s2.EnableUIPrefsPersistence(true)
	if err := s2.LoadUIPrefs(); err != nil {
		t.Fatalf("LoadUIPrefs after collapse-all: %v", err)
	}
	s2.Read(func(st *State) {
		for _, k := range keys {
			if !st.Sidebar.CollapsedProjects[k] {
				t.Fatalf("expected project %q collapsed after reload; map=%v", k, st.Sidebar.CollapsedProjects)
			}
		}
	})

	// Expand all in one atomic update and verify persisted empty state.
	verBefore = s1.Version()
	s1.SetAllProjectsCollapsed(keys, false)
	if got := s1.Version(); got != verBefore+1 {
		t.Fatalf("expected single atomic version bump on expand-all: before=%d after=%d", verBefore, got)
	}

	s3 := NewStore()
	s3.EnableUIPrefsPersistence(true)
	if err := s3.LoadUIPrefs(); err != nil {
		t.Fatalf("LoadUIPrefs after expand-all: %v", err)
	}
	s3.Read(func(st *State) {
		if len(st.Sidebar.CollapsedProjects) != 0 {
			t.Fatalf("expected all collapsed projects cleared after expand-all, got %v", st.Sidebar.CollapsedProjects)
		}
	})
}

func TestUIPrefsCorruptAndFalseEntriesAndConcurrency(t *testing.T) {
	prefsPath := filepath.Join(t.TempDir(), "mygo-ui-prefs.json")
	restore := SetUIPrefsPathForTest(prefsPath)
	defer restore()

	// Hand-edited JSON with explicit false entries should filter them out on load.
	if err := os.WriteFile(prefsPath, []byte(`{"collapsed_projects":{"keep":true,"drop":false}}`), 0o600); err != nil {
		t.Fatalf("write json: %v", err)
	}
	s := NewStore()
	s.EnableUIPrefsPersistence(true)
	if err := s.LoadUIPrefs(); err != nil {
		t.Fatalf("LoadUIPrefs: %v", err)
	}
	s.Read(func(st *State) {
		if !st.Sidebar.CollapsedProjects["keep"] {
			t.Fatalf("expected 'keep' collapsed")
		}
		if _, exists := st.Sidebar.CollapsedProjects["drop"]; exists {
			t.Fatalf("expected 'drop' omitted from CollapsedProjects")
		}
	})

	// Corrupt JSON returns an error without clobbering existing in-memory state.
	if err := os.WriteFile(prefsPath, []byte(`{not-valid-json`), 0o600); err != nil {
		t.Fatalf("write corrupt json: %v", err)
	}
	if err := s.LoadUIPrefs(); err == nil {
		t.Fatalf("expected error on corrupt JSON")
	}
	s.Read(func(st *State) {
		if !st.Sidebar.CollapsedProjects["keep"] {
			t.Fatalf("corrupt load must not clobber existing CollapsedProjects")
		}
	})

	// Concurrent SaveUIPrefs & SetProjectCollapsed must remain race-free and produce valid JSON.
	var wg sync.WaitGroup
	for i := 0; i < 12; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			key := "project:local\x00p"
			s.SetProjectCollapsed(key, idx%2 == 0)
			_ = s.SaveUIPrefs()
		}(i)
	}
	wg.Wait()

	sVerify := NewStore()
	sVerify.EnableUIPrefsPersistence(true)
	if err := sVerify.LoadUIPrefs(); err != nil {
		t.Fatalf("LoadUIPrefs after concurrent saves failed: %v", err)
	}
}

func TestWebCollapsedProjectKeyCompat(t *testing.T) {
	cases := []struct {
		mygoKey string
		webKey  string
	}{
		{mygoKey: "project:local\x00proj-1", webKey: "project:project:local\x00proj-1"},
		{mygoKey: "workspace:connection:local\x00/work/astrorder", webKey: "project:workspace:connection:local\x00/work/astrorder"},
		{mygoKey: "unmarked:local", webKey: "project:unmarked:local"},
		{mygoKey: "catalog-123", webKey: "project:catalog-123"},
	}
	for _, tc := range cases {
		if got := toWebCollapsedProjectKey(tc.mygoKey); got != tc.webKey {
			t.Errorf("toWebCollapsedProjectKey(%q) = %q, want %q", tc.mygoKey, got, tc.webKey)
		}
		if got := fromWebCollapsedProjectKey(tc.webKey); got != tc.mygoKey {
			t.Errorf("fromWebCollapsedProjectKey(%q) = %q, want %q", tc.webKey, got, tc.mygoKey)
		}
		// Raw canonical keys also survive fromWebCollapsedProjectKey unchanged.
		if got := fromWebCollapsedProjectKey(tc.mygoKey); got != tc.mygoKey {
			t.Errorf("fromWebCollapsedProjectKey(raw %q) = %q, want %q", tc.mygoKey, got, tc.mygoKey)
		}
	}
}

func TestUIPrefsHideBotProjectsRoundTrip(t *testing.T) {
	prefsPath := filepath.Join(t.TempDir(), "Astrorder", "mygo-ui-prefs.json")
	restore := SetUIPrefsPathForTest(prefsPath)
	defer restore()

	// Persistence disabled by default: SetHideBotProjects updates in-memory only.
	sDisabled := NewStore()
	sDisabled.SetHideBotProjects(true)
	sDisabled.Read(func(st *State) {
		if !st.Sidebar.HideBotProjects {
			t.Fatalf("expected in-memory HideBotProjects=true even when persistence disabled")
		}
	})
	if _, err := os.Stat(prefsPath); !os.IsNotExist(err) {
		t.Fatalf("expected no file written when persistence disabled, stat err=%v", err)
	}

	// Persistence enabled: SetHideBotProjects(true) persists atomically and reloads cleanly.
	s1 := NewStore()
	s1.EnableUIPrefsPersistence(true)
	verBefore := s1.Version()
	s1.SetHideBotProjects(true)
	if got := s1.Version(); got != verBefore+1 {
		t.Fatalf("expected single version bump on SetHideBotProjects, before=%d after=%d", verBefore, got)
	}

	raw, err := os.ReadFile(prefsPath)
	if err != nil {
		t.Fatalf("read prefs after SetHideBotProjects(true): %v", err)
	}
	if !strings.Contains(string(raw), `"hide_bot_projects": true`) {
		t.Fatalf("expected hide_bot_projects: true in JSON, got %s", string(raw))
	}

	s2 := NewStore()
	s2.EnableUIPrefsPersistence(true)
	if err := s2.LoadUIPrefs(); err != nil {
		t.Fatalf("LoadUIPrefs into s2: %v", err)
	}
	s2.Read(func(st *State) {
		if !st.Sidebar.HideBotProjects {
			t.Fatalf("expected HideBotProjects=true after reload")
		}
	})

	// Toggle back to false and verify reloaded false.
	s2.SetHideBotProjects(false)
	s3 := NewStore()
	s3.EnableUIPrefsPersistence(true)
	if err := s3.LoadUIPrefs(); err != nil {
		t.Fatalf("LoadUIPrefs into s3: %v", err)
	}
	s3.Read(func(st *State) {
		if st.Sidebar.HideBotProjects {
			t.Fatalf("expected HideBotProjects=false after toggle-off reload")
		}
	})

	// Verify localStorage boolean parsing helper used by WASM backend.
	boolCases := []struct {
		in      string
		wantVal bool
		wantOK  bool
	}{
		{"1", true, true},
		{"true", true, true},
		{" TRUE ", true, true},
		{"0", false, true},
		{"false", false, true},
		{"", false, false},
		{"invalid", false, false},
	}
	for _, tc := range boolCases {
		gotVal, gotOK := parseBoolStorageValue(tc.in)
		if gotVal != tc.wantVal || gotOK != tc.wantOK {
			t.Errorf("parseBoolStorageValue(%q) = (%v, %v), want (%v, %v)", tc.in, gotVal, gotOK, tc.wantVal, tc.wantOK)
		}
	}
}
