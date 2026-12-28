package state

import (
	"fmt"
	"path/filepath"
	"testing"
	"time"

	"astrorder.dev/mygo/internal/api"
)

func TestMessageCachePersistenceAndHydration(t *testing.T) {
	tmp := filepath.Join(t.TempDir(), "mygo-message-cache.json")
	restorePath := SetMessageCachePathForTest(tmp)
	defer restorePath()
	restoreDeb := SetMessageCacheDebounceForTest(20 * time.Millisecond)
	defer restoreDeb()

	s1 := NewStore()
	s1.EnableMessageCachePersistence(true)
	s1.SetMessages("agy-1", "sess-dormant", []api.Message{
		{ID: "m1", AgentID: "agy-1", SessionID: "sess-dormant", Role: "user", Kind: "message", Text: "历史问题"},
		{ID: "m2", AgentID: "agy-1", SessionID: "sess-dormant", Role: "assistant", Kind: "message", Text: "历史答复"},
	}, "cursor-older")
	if err := s1.FlushMessageCache(); err != nil {
		t.Fatalf("FlushMessageCache: %v", err)
	}

	// Fresh Store after restart: LoadMessageCache loads index without bloating st.Messages.
	s2 := NewStore()
	s2.EnableMessageCachePersistence(true)
	if err := s2.LoadMessageCache(); err != nil {
		t.Fatalf("LoadMessageCache: %v", err)
	}
	key := api.ScopeKey("agy-1", "sess-dormant")
	s2.Read(func(st *State) {
		if len(st.Messages[key]) != 0 {
			t.Fatalf("expected lazy hydration (0 in st.Messages before select), got %d", len(st.Messages[key]))
		}
	})
	if !s2.HasCachedMessages("agy-1", "sess-dormant") {
		t.Fatalf("expected HasCachedMessages=true after LoadMessageCache")
	}

	// HydrateCachedMessages populates st.Messages instantly on session switch.
	if !s2.HydrateCachedMessages("agy-1", "sess-dormant") {
		t.Fatalf("expected HydrateCachedMessages=true")
	}
	s2.Read(func(st *State) {
		if !st.MessagesLoaded[key] {
			t.Fatalf("expected MessagesLoaded=true after hydrate")
		}
		if len(st.Messages[key]) != 2 || st.Messages[key][1].Text != "历史答复" {
			t.Fatalf("unexpected hydrated messages: %+v", st.Messages[key])
		}
		if st.MessageNextCursor[key] != "cursor-older" {
			t.Fatalf("expected cursor-older, got %q", st.MessageNextCursor[key])
		}
	})
}

func TestStoreInMemoryMessageLRUEviction(t *testing.T) {
	s := NewStore()
	s.Update(func(st *State) {
		st.Sessions[api.ScopeKey("ag", "s-running")] = api.Session{ID: "s-running", AgentID: "ag", Status: "running"}
		st.Sessions[api.ScopeKey("ag", "s-active")] = api.Session{ID: "s-active", AgentID: "ag", Status: "idle"}
		st.ActiveSessionKey = api.ScopeKey("ag", "s-active")
	})

	s.SetMessages("ag", "s-active", []api.Message{{ID: "m-act", Role: "user", Text: "active"}}, "")
	s.SetMessages("ag", "s-running", []api.Message{{ID: "m-run", Role: "user", Text: "running"}}, "")

	for i := 0; i < maxInMemoryMessageSessions+10; i++ {
		sid := fmt.Sprintf("s-idle-%02d", i)
		s.SetMessages("ag", sid, []api.Message{{ID: "m-" + sid, Role: "user", Text: sid}}, "")
	}

	s.Read(func(st *State) {
		if len(st.Messages) > maxInMemoryMessageSessions {
			t.Fatalf("expected in-memory Messages <= %d, got %d", maxInMemoryMessageSessions, len(st.Messages))
		}
		if _, ok := st.Messages[api.ScopeKey("ag", "s-active")]; !ok {
			t.Fatalf("active session messages must never be evicted")
		}
		if _, ok := st.Messages[api.ScopeKey("ag", "s-running")]; !ok {
			t.Fatalf("running session messages must never be evicted")
		}
		if _, ok := st.Messages[api.ScopeKey("ag", "s-idle-00")]; ok {
			t.Fatalf("oldest idle session s-idle-00 should have been evicted")
		}
	})
}
