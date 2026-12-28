package state

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"astrorder.dev/mygo/internal/api"
)

func waitForCondition(t *testing.T, timeout time.Duration, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("condition not satisfied within %v", timeout)
}

func TestComposerDraftsDisabledByDefaultInNewStore(t *testing.T) {
	draftsPath := filepath.Join(t.TempDir(), "Astrorder", "mygo-composer-drafts.json")
	restorePath := SetComposerDraftsPathForTest(draftsPath)
	defer restorePath()
	restoreDebounce := SetComposerDraftDebounceForTest(10 * time.Millisecond)
	defer restoreDebounce()

	store := NewStore()
	if store.ComposerDraftPersistenceEnabled() {
		t.Fatalf("expected ComposerDraftPersistenceEnabled()=false by default")
	}

	store.SetActiveSession("agy-1", "sess-a")
	store.Update(func(st *State) {
		st.Composer.Input = "in-memory only draft"
	})
	store.SetActiveSession("agy-1", "sess-b")
	if err := store.SaveComposerDrafts(); err != nil {
		t.Fatalf("SaveComposerDrafts when disabled: %v", err)
	}
	if err := store.FlushComposerDrafts(); err != nil {
		t.Fatalf("FlushComposerDrafts when disabled: %v", err)
	}
	if _, err := os.Stat(draftsPath); !os.IsNotExist(err) {
		t.Fatalf("expected no drafts file created when persistence is disabled, stat err=%v", err)
	}

	// Pre-populate disk file and verify LoadComposerDrafts is a no-op when disabled.
	if err := os.MkdirAll(filepath.Dir(draftsPath), 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	seed := `{"version":1,"drafts":{"agy-1::sess-a":{"text":"from disk"}}}`
	if err := os.WriteFile(draftsPath, []byte(seed), 0o600); err != nil {
		t.Fatalf("write seed drafts: %v", err)
	}

	store2 := NewStore()
	if err := store2.LoadComposerDrafts(); err != nil {
		t.Fatalf("LoadComposerDrafts when disabled: %v", err)
	}
	if _, ok := store2.ComposerDraftFor("agy-1::sess-a"); ok {
		t.Fatalf("expected LoadComposerDrafts to be a no-op when disabled")
	}
}

func TestComposerDraftsDebouncedTypingAndReloadRestore(t *testing.T) {
	draftsPath := filepath.Join(t.TempDir(), "Astrorder", "mygo-composer-drafts.json")
	restorePath := SetComposerDraftsPathForTest(draftsPath)
	defer restorePath()
	restoreDebounce := SetComposerDraftDebounceForTest(25 * time.Millisecond)
	defer restoreDebounce()

	s1 := NewStore()
	s1.EnableComposerDraftPersistence(true)
	defer s1.EnableComposerDraftPersistence(false)

	// Missing file loads cleanly without error.
	if err := s1.LoadComposerDrafts(); err != nil {
		t.Fatalf("LoadComposerDrafts on missing file: %v", err)
	}

	keyA := api.ScopeKey("agy-1", "sess-a")
	s1.SetActiveSession("agy-1", "sess-a")

	// Rapid typing should coalesce via debounce and eventually persist the latest text.
	s1.Update(func(st *State) { st.Composer.Input = "hel" })
	s1.Update(func(st *State) { st.Composer.Input = "hello " })
	s1.Update(func(st *State) { st.Composer.Input = "hello world\nline 2 " })

	waitForCondition(t, 2*time.Second, func() bool {
		raw, err := os.ReadFile(draftsPath)
		return err == nil && strings.Contains(string(raw), "hello world\\nline 2 ")
	})

	// Ensure atomic write left no .tmp files behind.
	entries, err := os.ReadDir(filepath.Dir(draftsPath))
	if err != nil {
		t.Fatalf("readdir: %v", err)
	}
	for _, ent := range entries {
		if strings.HasSuffix(ent.Name(), ".tmp") {
			t.Fatalf("found leftover temp file %q after atomic write", ent.Name())
		}
	}

	// Reload into a brand-new Store before active session is chosen, then select session A.
	s2 := NewStore()
	s2.EnableComposerDraftPersistence(true)
	defer s2.EnableComposerDraftPersistence(false)
	if err := s2.LoadComposerDrafts(); err != nil {
		t.Fatalf("LoadComposerDrafts into s2: %v", err)
	}
	if d, ok := s2.ComposerDraftFor(keyA); !ok || d.Text != "hello world\nline 2 " {
		t.Fatalf("ComposerDraftFor(%q) = (%+v, %v), want exact text", keyA, d, ok)
	}

	s2.SetActiveSession("agy-1", "sess-a")
	s2.Read(func(st *State) {
		if st.Composer.Input != "hello world\nline 2 " {
			t.Fatalf("expected restored Composer.Input, got %q", st.Composer.Input)
		}
	})

	// Also verify LoadComposerDrafts hydrates immediately if ActiveSessionKey is already selected and empty,
	// without clobbering existing non-empty in-memory drafts.
	s3 := NewStore()
	s3.EnableComposerDraftPersistence(true)
	defer s3.EnableComposerDraftPersistence(false)
	s3.SetActiveSession("agy-1", "sess-a")
	if err := s3.LoadComposerDrafts(); err != nil {
		t.Fatalf("LoadComposerDrafts into s3: %v", err)
	}
	s3.Read(func(st *State) {
		if st.Composer.Input != "hello world\nline 2 " {
			t.Fatalf("expected immediate hydration on already-active empty session, got %q", st.Composer.Input)
		}
	})

	// Non-empty in-memory draft must not be clobbered by LoadComposerDrafts.
	s4 := NewStore()
	s4.EnableComposerDraftPersistence(true)
	defer s4.EnableComposerDraftPersistence(false)
	s4.SetActiveSession("agy-1", "sess-a")
	s4.Update(func(st *State) { st.Composer.Input = "fresh unsaved text" })
	if err := s4.LoadComposerDrafts(); err != nil {
		t.Fatalf("LoadComposerDrafts into s4: %v", err)
	}
	s4.Read(func(st *State) {
		if st.Composer.Input != "fresh unsaved text" {
			t.Fatalf("LoadComposerDrafts clobbered non-empty in-memory input: got %q", st.Composer.Input)
		}
	})

	// Cold-start typing before initial SetActiveSession is preserved and bound to the new session.
	s5 := NewStore()
	s5.EnableComposerDraftPersistence(true)
	defer s5.EnableComposerDraftPersistence(false)
	if err := s5.LoadComposerDrafts(); err != nil {
		t.Fatalf("LoadComposerDrafts into s5: %v", err)
	}
	s5.Update(func(st *State) { st.Composer.Input = "typed before bootstrap" })
	s5.SetActiveSession("agy-1", "sess-a")
	s5.Read(func(st *State) {
		if st.Composer.Input != "typed before bootstrap" {
			t.Fatalf("expected cold-start typed input preserved, got %q", st.Composer.Input)
		}
	})
	if d, ok := s5.ComposerDraftFor(keyA); !ok || d.Text != "typed before bootstrap" {
		t.Fatalf("expected cold-start typed input saved under %q, got (%+v, %v)", keyA, d, ok)
	}
}

func TestComposerDraftsSwitchSessionsPreservesSeparateDraftsAndAttachments(t *testing.T) {
	draftsPath := filepath.Join(t.TempDir(), "mygo-composer-drafts.json")
	restorePath := SetComposerDraftsPathForTest(draftsPath)
	defer restorePath()
	// Use a long debounce to verify session switch flushes immediately without waiting on debounce.
	restoreDebounce := SetComposerDraftDebounceForTest(10 * time.Second)
	defer restoreDebounce()

	store := NewStore()
	store.EnableComposerDraftPersistence(true)
	defer store.EnableComposerDraftPersistence(false)

	attA := ComposerAttachment{
		Key: "att-a1",
		Attachment: api.Attachment{
			ID:        "srv-a1",
			Name:      "arch.png",
			MediaType: "image/png",
			Size:      128,
			URL:       "/api/v1/attachments/srv-a1",
		},
		RawBytes: []byte{0x89, 'P', 'N', 'G', 1, 2, 3, 4},
	}
	attB := ComposerAttachment{
		Key: "att-b1",
		Attachment: api.Attachment{
			Name:      "notes.txt",
			MediaType: "text/plain",
			Size:      11,
		},
		RawBytes: []byte("hello notes"),
	}

	// Session A: type text + stage attachment
	store.SetActiveSession("agy-1", "sess-a")
	store.Update(func(st *State) {
		st.Composer.Input = "draft for session A"
		st.Composer.Attachments = []ComposerAttachment{attA}
	})

	// Switch to Session B (has no draft yet -> composer clears, Session A is saved immediately)
	store.SetActiveSession("agy-1", "sess-b")
	store.Read(func(st *State) {
		if st.Composer.Input != "" || len(st.Composer.Attachments) != 0 {
			t.Fatalf("expected empty composer on fresh Session B, got input=%q atts=%d", st.Composer.Input, len(st.Composer.Attachments))
		}
	})

	// Type different text + attachment in Session B
	store.Update(func(st *State) {
		st.Composer.Input = "draft for session B"
		st.Composer.Attachments = []ComposerAttachment{attB}
	})

	// Switch back to Session A -> restores Session A's exact text & attachments, flushes Session B immediately
	store.SetActiveSession("agy-1", "sess-a")
	store.Read(func(st *State) {
		if st.Composer.Input != "draft for session A" {
			t.Fatalf("expected Session A input restored, got %q", st.Composer.Input)
		}
		if len(st.Composer.Attachments) != 1 || st.Composer.Attachments[0].Key != "att-a1" || st.Composer.Attachments[0].Attachment.ID != "srv-a1" {
			t.Fatalf("expected Session A attachment restored, got %+v", st.Composer.Attachments)
		}
	})

	// Switch to Session B -> restores Session B's exact text & attachments
	store.SetActiveSession("agy-1", "sess-b")
	store.Read(func(st *State) {
		if st.Composer.Input != "draft for session B" {
			t.Fatalf("expected Session B input restored, got %q", st.Composer.Input)
		}
		if len(st.Composer.Attachments) != 1 || st.Composer.Attachments[0].Key != "att-b1" || !bytes.Equal(st.Composer.Attachments[0].RawBytes, []byte("hello notes")) {
			t.Fatalf("expected Session B attachment restored, got %+v", st.Composer.Attachments)
		}
	})

	// Switch to Session C (no draft) -> clears composer
	store.SetActiveSession("agy-1", "sess-c")
	store.Read(func(st *State) {
		if st.Composer.Input != "" || len(st.Composer.Attachments) != 0 {
			t.Fatalf("expected empty composer on Session C, got input=%q atts=%d", st.Composer.Input, len(st.Composer.Attachments))
		}
	})

	// Reload into fresh Store -> BOTH Session A and Session B must already be on disk despite 10s debounce!
	reloaded := NewStore()
	reloaded.EnableComposerDraftPersistence(true)
	defer reloaded.EnableComposerDraftPersistence(false)
	if err := reloaded.LoadComposerDrafts(); err != nil {
		t.Fatalf("LoadComposerDrafts: %v", err)
	}
	if dA, ok := reloaded.ComposerDraftFor(api.ScopeKey("agy-1", "sess-a")); !ok || dA.Text != "draft for session A" || len(dA.Attachments) != 1 {
		t.Fatalf("reloaded Session A mismatch: (%+v, %v)", dA, ok)
	}
	if dB, ok := reloaded.ComposerDraftFor(api.ScopeKey("agy-1", "sess-b")); !ok || dB.Text != "draft for session B" || len(dB.Attachments) != 1 {
		t.Fatalf("reloaded Session B mismatch: (%+v, %v)", dB, ok)
	}
}

func TestComposerDraftsClearAndSendImmediatelyDeletesPersistedEntry(t *testing.T) {
	draftsPath := filepath.Join(t.TempDir(), "mygo-composer-drafts.json")
	restorePath := SetComposerDraftsPathForTest(draftsPath)
	defer restorePath()
	restoreDebounce := SetComposerDraftDebounceForTest(20 * time.Millisecond)
	defer restoreDebounce()

	store := NewStore()
	store.EnableComposerDraftPersistence(true)
	defer store.EnableComposerDraftPersistence(false)

	keyA := api.ScopeKey("agy-1", "sess-a")
	keyB := api.ScopeKey("agy-1", "sess-b")

	store.SetActiveSession("agy-1", "sess-a")
	store.Update(func(st *State) { st.Composer.Input = "keep me in A" })
	store.SetActiveSession("agy-1", "sess-b")
	store.Update(func(st *State) { st.Composer.Input = "will be sent from B" })

	if err := store.FlushComposerDrafts(); err != nil {
		t.Fatalf("FlushComposerDrafts: %v", err)
	}
	if _, ok := store.ComposerDraftFor(keyB); !ok {
		t.Fatalf("expected draft for %q before send", keyB)
	}

	// Simulate sending message: clear input and attachments in Store.Update.
	store.Update(func(st *State) {
		st.Composer.Input = ""
		st.Composer.Attachments = nil
	})

	if _, ok := store.ComposerDraftFor(keyB); ok {
		t.Fatalf("expected in-memory draft for %q deleted immediately on clear", keyB)
	}

	// Verify immediately deleted on disk (no waiting for debounce) while Session A stays intact!
	reloaded := NewStore()
	reloaded.EnableComposerDraftPersistence(true)
	defer reloaded.EnableComposerDraftPersistence(false)
	if err := reloaded.LoadComposerDrafts(); err != nil {
		t.Fatalf("LoadComposerDrafts after send: %v", err)
	}
	if _, ok := reloaded.ComposerDraftFor(keyB); ok {
		t.Fatalf("expected persisted draft for %q deleted after clear/send", keyB)
	}
	if dA, ok := reloaded.ComposerDraftFor(keyA); !ok || dA.Text != "keep me in A" {
		t.Fatalf("expected Session A draft untouched, got (%+v, %v)", dA, ok)
	}

	// Also verify typing -> clearing BEFORE debounce fires cancels the pending timer and never resurrects text.
	store.Update(func(st *State) { st.Composer.Input = "ephemeral typing" })
	store.Update(func(st *State) { st.Composer.Input = "" })
	time.Sleep(50 * time.Millisecond)

	reloaded2 := NewStore()
	reloaded2.EnableComposerDraftPersistence(true)
	defer reloaded2.EnableComposerDraftPersistence(false)
	if err := reloaded2.LoadComposerDrafts(); err != nil {
		t.Fatalf("LoadComposerDrafts after quick cancel: %v", err)
	}
	if _, ok := reloaded2.ComposerDraftFor(keyB); ok {
		t.Fatalf("expected cleared draft not resurrected after debounce interval")
	}
}

func TestComposerDraftsAttachmentsCapsAndUpdateComposerAttachment(t *testing.T) {
	draftsPath := filepath.Join(t.TempDir(), "mygo-composer-drafts.json")
	restorePath := SetComposerDraftsPathForTest(draftsPath)
	defer restorePath()
	restoreDebounce := SetComposerDraftDebounceForTest(5 * time.Second)
	defer restoreDebounce()

	store := NewStore()
	store.EnableComposerDraftPersistence(true)
	defer store.EnableComposerDraftPersistence(false)

	keyA := api.ScopeKey("agy-1", "sess-a")
	keyB := api.ScopeKey("agy-1", "sess-b")

	smallThumb := bytes.Repeat([]byte{0x42}, 1024)                 // 1 KiB (<= 256 KiB)
	largeUploaded := bytes.Repeat([]byte{0x55}, 300*1024)          // 300 KiB (> 256 KiB, uploaded)
	pendingOK := bytes.Repeat([]byte{0x77}, 512*1024)              // 512 KiB (<= 2 MiB, pending)
	pendingOversize := bytes.Repeat([]byte{0x99}, 2*1024*1024+128) // > 2 MiB, pending

	store.SetActiveSession("agy-1", "sess-a")
	store.Update(func(st *State) {
		st.Composer.Input = "with attachments"
		st.Composer.Attachments = []ComposerAttachment{
			{
				Key: "att-uploaded-thumb",
				Attachment: api.Attachment{
					ID:         "id-thumb",
					Name:       "thumb.png",
					MediaType:  "image/png",
					Size:       int64(len(smallThumb)),
					URL:        "/api/v1/attachments/id-thumb",
					SourcePath: "/tmp/thumb.png",
				},
				RawBytes: smallThumb,
			},
			{
				Key: "att-uploaded-big",
				Attachment: api.Attachment{
					ID:        "id-big",
					Name:      "big.png",
					MediaType: "image/png",
					Size:      int64(len(largeUploaded)),
					URL:       "/api/v1/attachments/id-big",
				},
				RawBytes: largeUploaded,
			},
			{
				Key: "att-pending-ok",
				Attachment: api.Attachment{
					Name:       "pending.png",
					MediaType:  "image/png",
					Size:       int64(len(pendingOK)),
					SourcePath: "/tmp/pending.png",
				},
				RawBytes: pendingOK,
			},
			{
				Key: "att-pending-oversize",
				Attachment: api.Attachment{
					Name:       "huge.bin",
					MediaType:  "application/octet-stream",
					Size:       int64(len(pendingOversize)),
					SourcePath: "/tmp/huge.bin",
				},
				RawBytes: pendingOversize,
			},
		}
	})

	// Switch to Session B while "att-pending-ok" upload finishes in the background!
	store.SetActiveSession("agy-1", "sess-b")
	store.Update(func(st *State) {
		st.Composer.Input = "active in B"
	})

	// Complete upload for Session A's pending attachment while Session B is active.
	store.UpdateComposerAttachment(keyA, "att-pending-ok", api.Attachment{
		ID:  "id-pending-uploaded",
		URL: "/api/v1/attachments/id-pending-uploaded",
	})

	// Verify inactive Session A's draft was updated in memory AND persisted immediately!
	dA, ok := store.ComposerDraftFor(keyA)
	if !ok {
		t.Fatalf("expected saved draft for inactive Session A")
	}
	var foundUpdated bool
	for _, a := range dA.Attachments {
		if a.Key == "att-pending-ok" {
			foundUpdated = true
			if a.Attachment.ID != "id-pending-uploaded" || a.Attachment.URL != "/api/v1/attachments/id-pending-uploaded" {
				t.Fatalf("expected uploaded ID/URL merged on inactive draft, got %+v", a.Attachment)
			}
			if a.Attachment.Name != "pending.png" || a.Attachment.SourcePath != "/tmp/pending.png" {
				t.Fatalf("expected existing Name/SourcePath preserved, got %+v", a.Attachment)
			}
		}
	}
	if !foundUpdated {
		t.Fatalf("att-pending-ok missing from Session A draft")
	}

	// Reload into fresh Store and verify all attachment persistence rules!
	reloaded := NewStore()
	reloaded.EnableComposerDraftPersistence(true)
	defer reloaded.EnableComposerDraftPersistence(false)
	if err := reloaded.LoadComposerDrafts(); err != nil {
		t.Fatalf("LoadComposerDrafts: %v", err)
	}
	rA, ok := reloaded.ComposerDraftFor(keyA)
	if !ok {
		t.Fatalf("expected Session A reloaded from disk")
	}
	if len(rA.Attachments) != 4 {
		t.Fatalf("expected all 4 attachments preserved (oversize must not fail save), got %d", len(rA.Attachments))
	}

	byKey := make(map[string]ComposerAttachment, len(rA.Attachments))
	for _, a := range rA.Attachments {
		byKey[a.Key] = a
	}

	// 1. Uploaded <= 256KiB preserves metadata AND RawBytes thumbnail
	if a := byKey["att-uploaded-thumb"]; a.Attachment.ID != "id-thumb" || a.Attachment.SourcePath != "/tmp/thumb.png" || !bytes.Equal(a.RawBytes, smallThumb) {
		t.Fatalf("att-uploaded-thumb mismatch: id=%q src=%q rawLen=%d", a.Attachment.ID, a.Attachment.SourcePath, len(a.RawBytes))
	}
	// 2. Uploaded > 256KiB preserves metadata, omits RawBytes
	if a := byKey["att-uploaded-big"]; a.Attachment.ID != "id-big" || a.Attachment.URL != "/api/v1/attachments/id-big" || len(a.RawBytes) != 0 {
		t.Fatalf("att-uploaded-big mismatch: id=%q url=%q rawLen=%d", a.Attachment.ID, a.Attachment.URL, len(a.RawBytes))
	}
	// 3. Previously pending attachment now uploaded (> 256KiB) has merged ID/URL and omits RawBytes
	if a := byKey["att-pending-ok"]; a.Attachment.ID != "id-pending-uploaded" || a.Attachment.Name != "pending.png" || len(a.RawBytes) != 0 {
		t.Fatalf("att-pending-ok mismatch after upload: %+v rawLen=%d", a.Attachment, len(a.RawBytes))
	}
	// 4. Pending > 2MiB keeps metadata, omits RawBytes without failing save
	if a := byKey["att-pending-oversize"]; a.Attachment.Name != "huge.bin" || a.Attachment.SourcePath != "/tmp/huge.bin" || len(a.RawBytes) != 0 {
		t.Fatalf("att-pending-oversize mismatch: %+v rawLen=%d", a.Attachment, len(a.RawBytes))
	}

	// Also verify a pending attachment <= 2MiB retains RawBytes across restart.
	pendingSmall := []byte("pending-local-file-bytes")
	reloaded.SetActiveSession("agy-1", "sess-b")
	reloaded.Update(func(st *State) {
		st.Composer.Attachments = []ComposerAttachment{{
			Key: "att-b-pending",
			Attachment: api.Attachment{
				Name:      "local.png",
				MediaType: "image/png",
				Size:      int64(len(pendingSmall)),
			},
			RawBytes: pendingSmall,
		}}
	})
	reloaded2 := NewStore()
	reloaded2.EnableComposerDraftPersistence(true)
	defer reloaded2.EnableComposerDraftPersistence(false)
	if err := reloaded2.LoadComposerDrafts(); err != nil {
		t.Fatalf("LoadComposerDrafts reloaded2: %v", err)
	}
	rB, ok := reloaded2.ComposerDraftFor(keyB)
	if !ok || len(rB.Attachments) != 1 || !bytes.Equal(rB.Attachments[0].RawBytes, pendingSmall) {
		t.Fatalf("expected pending <= 2MiB attachment RawBytes to survive restart, got (%+v, %v)", rB, ok)
	}

	// Verify UpdateComposerAttachment also updates the currently active session!
	reloaded2.SetActiveSession("agy-1", "sess-b")
	reloaded2.UpdateComposerAttachment(keyB, "att-b-pending", api.Attachment{
		ID:  "srv-b1",
		URL: "/api/v1/attachments/srv-b1",
	})
	reloaded2.Read(func(st *State) {
		if len(st.Composer.Attachments) != 1 || st.Composer.Attachments[0].Attachment.ID != "srv-b1" {
			t.Fatalf("expected active session attachment updated, got %+v", st.Composer.Attachments)
		}
	})
}

func TestComposerDraftsCapTo100MostRecentSessions(t *testing.T) {
	draftsPath := filepath.Join(t.TempDir(), "mygo-composer-drafts.json")
	restorePath := SetComposerDraftsPathForTest(draftsPath)
	defer restorePath()

	base := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)
	store := NewStore()
	store.EnableComposerDraftPersistence(true)
	defer store.EnableComposerDraftPersistence(false)

	store.Update(func(st *State) {
		for i := 0; i < 120; i++ {
			k := fmt.Sprintf("agy-1::sess-%03d", i)
			st.ComposerDrafts[k] = ComposerDraft{
				Text:      fmt.Sprintf("draft %03d", i),
				UpdatedAt: base.Add(time.Duration(i) * time.Second),
			}
		}
	})
	if err := store.SaveComposerDrafts(); err != nil {
		t.Fatalf("SaveComposerDrafts: %v", err)
	}

	reloaded := NewStore()
	reloaded.EnableComposerDraftPersistence(true)
	defer reloaded.EnableComposerDraftPersistence(false)
	if err := reloaded.LoadComposerDrafts(); err != nil {
		t.Fatalf("LoadComposerDrafts: %v", err)
	}

	reloaded.Read(func(st *State) {
		if len(st.ComposerDrafts) != 100 {
			t.Fatalf("expected capped to 100 drafts, got %d", len(st.ComposerDrafts))
		}
		// Oldest 20 (000..019) evicted; newest 100 (020..119) kept.
		if _, ok := st.ComposerDrafts["agy-1::sess-000"]; ok {
			t.Fatalf("expected oldest draft sess-000 evicted")
		}
		if _, ok := st.ComposerDrafts["agy-1::sess-019"]; ok {
			t.Fatalf("expected draft sess-019 evicted")
		}
		if d, ok := st.ComposerDrafts["agy-1::sess-020"]; !ok || d.Text != "draft 020" {
			t.Fatalf("expected draft sess-020 kept, got (%+v, %v)", d, ok)
		}
		if d, ok := st.ComposerDrafts["agy-1::sess-119"]; !ok || d.Text != "draft 119" {
			t.Fatalf("expected newest draft sess-119 kept, got (%+v, %v)", d, ok)
		}
	})
}

func TestUIPrefsLastActiveSessionAndLive2DPrefsRoundTrip(t *testing.T) {
	prefsPath := filepath.Join(t.TempDir(), "Astrorder", "mygo-ui-prefs.json")
	restore := SetUIPrefsPathForTest(prefsPath)
	defer restore()

	// Disabled by default: SetActiveSession & Live2D setters update in-memory only, no disk write.
	sDisabled := NewStore()
	sDisabled.SetActiveSession("agy-1", "sess-disabled")
	sDisabled.SetCollabStageCollapsed(true)
	sDisabled.SetLive2DSkin("bot-alpha", "haru")
	sDisabled.SetLive2DPaused(true)
	sDisabled.Read(func(st *State) {
		if st.LastActiveSessionKey != "agy-1::sess-disabled" {
			t.Fatalf("expected in-memory LastActiveSessionKey updated, got %q", st.LastActiveSessionKey)
		}
		if !st.CollabStageCollapsed || !st.Live2DPaused || st.Live2DSkins["bot-alpha"] != "haru" {
			t.Fatalf("expected in-memory collab/live2d prefs updated")
		}
	})
	if _, err := os.Stat(prefsPath); !os.IsNotExist(err) {
		t.Fatalf("expected no prefs file written when persistence disabled, stat err=%v", err)
	}

	// Enabled: SetActiveSession, SetCollabStageCollapsed, SetLive2DSkin, SetLive2DPaused persist cleanly.
	s1 := NewStore()
	s1.EnableUIPrefsPersistence(true)

	s1.SetActiveSession("agy-1", "sess-remembered")
	s1.SetCollabStageCollapsed(true)
	s1.SetLive2DSkin("bot-alpha", "hiyori")
	s1.SetLive2DSkin("bot-beta", "mao")
	s1.SetLive2DSkin("bot-temp", "natori")
	s1.SetLive2DSkin("bot-temp", "") // clear skin
	s1.SetLive2DPaused(true)

	raw, err := os.ReadFile(prefsPath)
	if err != nil {
		t.Fatalf("read prefs file: %v", err)
	}
	var diskPrefs UIPrefs
	if err := json.Unmarshal(raw, &diskPrefs); err != nil {
		t.Fatalf("unmarshal prefs: %v", err)
	}
	if diskPrefs.LastActiveSessionKey != "agy-1::sess-remembered" {
		t.Fatalf("disk LastActiveSessionKey = %q, want agy-1::sess-remembered", diskPrefs.LastActiveSessionKey)
	}
	if !diskPrefs.CollabStageCollapsed {
		t.Fatalf("disk CollabStageCollapsed = false, want true")
	}
	if !diskPrefs.Live2DPaused {
		t.Fatalf("disk Live2DPaused = false, want true")
	}
	if len(diskPrefs.Live2DSkins) != 2 || diskPrefs.Live2DSkins["bot-alpha"] != "hiyori" || diskPrefs.Live2DSkins["bot-beta"] != "mao" {
		t.Fatalf("disk Live2DSkins = %+v, want {bot-alpha:hiyori, bot-beta:mao}", diskPrefs.Live2DSkins)
	}

	// Reload into fresh Store.
	s2 := NewStore()
	s2.EnableUIPrefsPersistence(true)
	if err := s2.LoadUIPrefs(); err != nil {
		t.Fatalf("LoadUIPrefs: %v", err)
	}
	s2.Read(func(st *State) {
		if st.LastActiveSessionKey != "agy-1::sess-remembered" {
			t.Fatalf("reloaded LastActiveSessionKey = %q", st.LastActiveSessionKey)
		}
		if !st.CollabStageCollapsed {
			t.Fatalf("reloaded CollabStageCollapsed = false")
		}
		if !st.Live2DPaused {
			t.Fatalf("reloaded Live2DPaused = false")
		}
		if st.Live2DSkins["bot-alpha"] != "hiyori" || st.Live2DSkins["bot-beta"] != "mao" || len(st.Live2DSkins) != 2 {
			t.Fatalf("reloaded Live2DSkins = %+v", st.Live2DSkins)
		}
	})
}

func TestComposerDraftsConcurrencyRaceClean(t *testing.T) {
	draftsPath := filepath.Join(t.TempDir(), "race-composer-drafts.json")
	restorePath := SetComposerDraftsPathForTest(draftsPath)
	defer restorePath()
	restoreDebounce := SetComposerDraftDebounceForTest(5 * time.Millisecond)
	defer restoreDebounce()

	store := NewStore()
	store.EnableComposerDraftPersistence(true)
	defer store.EnableComposerDraftPersistence(false)

	var wg sync.WaitGroup
	for g := 0; g < 8; g++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			sessID := fmt.Sprintf("sess-%d", id%3)
			key := api.ScopeKey("agy-1", sessID)
			for i := 0; i < 20; i++ {
				store.SetActiveSession("agy-1", sessID)
				store.Update(func(st *State) {
					st.Composer.Input = fmt.Sprintf("g=%d i=%d", id, i)
					if i%4 == 0 {
						st.Composer.Attachments = []ComposerAttachment{{
							Key:        fmt.Sprintf("k-%d-%d", id, i),
							Attachment: api.Attachment{Name: "f.txt"},
							RawBytes:   []byte("abc"),
						}}
					}
				})
				store.UpdateComposerAttachment(key, fmt.Sprintf("k-%d-%d", id, i), api.Attachment{
					ID:  fmt.Sprintf("id-%d-%d", id, i),
					URL: "/att",
				})
				_, _ = store.ComposerDraftFor(key)
				if i%5 == 0 {
					_ = store.FlushComposerDrafts()
				}
			}
		}(g)
	}
	wg.Wait()

	if err := store.FlushComposerDrafts(); err != nil {
		t.Fatalf("final FlushComposerDrafts: %v", err)
	}

	verify := NewStore()
	verify.EnableComposerDraftPersistence(true)
	defer verify.EnableComposerDraftPersistence(false)
	if err := verify.LoadComposerDrafts(); err != nil {
		t.Fatalf("LoadComposerDrafts after concurrent writes failed: %v", err)
	}
}
