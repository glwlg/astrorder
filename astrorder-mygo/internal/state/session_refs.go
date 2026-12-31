package state

import (
	"encoding/binary"
	"hash/fnv"
	"sort"
	"strings"

	"astrorder.dev/mygo/internal/api"
)

// ComposerSessionRef represents a session quoted/dragged into the Chat Composer,
// matching SessionRef in frontend/src/features/chat/ChatComposer.tsx.
type ComposerSessionRef struct {
	Key     string `json:"key"`
	AgentID string `json:"agent_id"`
	ID      string `json:"id"`
	Title   string `json:"title"`
}

// SessionDragPayload is the typed in-window drag value attached to session rows
// (ui.Element.Drag) and accepted by the Chat Composer (ui.DragOver / ui.Drop).
type SessionDragPayload struct {
	Key         string
	AgentID     string
	ID          string
	Title       string
	AgentKind   string
	ProjectName string
}

// ComposeOutgoingText expands @Bot:<slug> and system mentions (@群星 / @黑板 / @浏览器)
// and prepends any quoted session reference block, matching composeOutgoingText in ChatComposer.tsx:202-209.
func ComposeOutgoingText(text string, refs []ComposerSessionRef, sessionKey string) string {
	processed := ExpandSystemMentions(text, sessionKey)
	return ComposeOutgoingTextWithRefs(processed, refs)
}

// ComposeOutgoingTextWithRefs prepends the exact Astrorder session-reference block
// when sessionRefs is non-empty, matching composeOutgoingText in ChatComposer.tsx:202-209.
func ComposeOutgoingTextWithRefs(text string, refs []ComposerSessionRef) string {
	if len(refs) == 0 {
		return text
	}
	lines := make([]string, 0, len(refs))
	for _, ref := range refs {
		title := strings.TrimSpace(ref.Title)
		if title == "" {
			title = "未命名会话"
		}
		key := strings.TrimSpace(ref.Key)
		if key == "" && ref.AgentID != "" && ref.ID != "" {
			key = api.ScopeKey(ref.AgentID, ref.ID)
		}
		lines = append(lines, "- "+title+" ("+key+")")
	}
	block := "星序会话引用：\n" + strings.Join(lines, "\n") +
		"\n需要这些会话的内容时，加载 astrorder-sessions 技能，通过技能目录内的 aoa sessions read --key <会话键> 读取上列会话。"
	if strings.TrimSpace(text) != "" {
		return block + "\n\n" + text
	}
	return block
}

func cloneSessionRefs(refs []ComposerSessionRef) []ComposerSessionRef {
	if len(refs) == 0 {
		return nil
	}
	cp := make([]ComposerSessionRef, len(refs))
	copy(cp, refs)
	return cp
}

func composerSessionRefsSignature(refs []ComposerSessionRef) [16]byte {
	var sig [16]byte
	if len(refs) == 0 {
		return sig
	}
	h := fnv.New128a()
	var buf [8]byte
	writeInt := func(n int64) {
		binary.LittleEndian.PutUint64(buf[:], uint64(n))
		_, _ = h.Write(buf[:])
	}
	writeStr := func(v string) {
		writeInt(int64(len(v)))
		if v != "" {
			_, _ = h.Write([]byte(v))
		}
	}
	writeInt(int64(len(refs)))
	for _, r := range refs {
		writeStr(r.Key)
		writeStr(r.AgentID)
		writeStr(r.ID)
		writeStr(r.Title)
	}
	copy(sig[:], h.Sum(nil))
	return sig
}

// AddComposerSessionRef appends ref to the active composer's session references,
// deduplicating by Key. Returns true if newly added, false if invalid or already present.
func (s *Store) AddComposerSessionRef(ref ComposerSessionRef) bool {
	if s == nil {
		return false
	}
	ref.AgentID = strings.TrimSpace(ref.AgentID)
	ref.ID = strings.TrimSpace(ref.ID)
	ref.Key = strings.TrimSpace(ref.Key)
	if ref.Key == "" && ref.AgentID != "" && ref.ID != "" {
		ref.Key = api.ScopeKey(ref.AgentID, ref.ID)
	}
	if ref.Key == "" {
		return false
	}
	ref.Title = strings.TrimSpace(ref.Title)
	if ref.Title == "" {
		ref.Title = "未命名会话"
	}

	var added bool
	s.Update(func(st *State) {
		for _, cur := range st.Composer.SessionRefs {
			if cur.Key == ref.Key {
				return
			}
		}
		st.Composer.SessionRefs = append(st.Composer.SessionRefs, ref)
		added = true
	})
	return added
}

// RemoveComposerSessionRef removes a quoted session reference chip by its key.
func (s *Store) RemoveComposerSessionRef(key string) {
	if s == nil || strings.TrimSpace(key) == "" {
		return
	}
	s.Update(func(st *State) {
		if len(st.Composer.SessionRefs) == 0 {
			return
		}
		next := make([]ComposerSessionRef, 0, len(st.Composer.SessionRefs))
		for _, cur := range st.Composer.SessionRefs {
			if cur.Key != key {
				next = append(next, cur)
			}
		}
		st.Composer.SessionRefs = next
	})
}

// ActiveSessionDrag returns the currently dragged session payload, if any.
func (s *Store) ActiveSessionDrag() *SessionDragPayload {
	if s == nil {
		return nil
	}
	return s.activeSessionDrag.Load()
}

// SetActiveSessionDrag updates the active in-window dragged session payload without
// triggering a Store version bump (returns true if the active drag key changed).
func (s *Store) SetActiveSessionDrag(drag *SessionDragPayload) bool {
	if s == nil {
		return false
	}
	prev := s.activeSessionDrag.Load()
	if prev == nil && drag == nil {
		return false
	}
	if prev != nil && drag != nil && prev.Key == drag.Key {
		return false
	}
	if drag == nil {
		s.activeSessionDrag.Store(nil)
		return true
	}
	cp := *drag
	s.activeSessionDrag.Store(&cp)
	return true
}

// UpsertSession inserts or replaces a single session in Store.
func (s *Store) UpsertSession(sess api.Session) {
	if s == nil || strings.TrimSpace(sess.ID) == "" || strings.TrimSpace(sess.AgentID) == "" {
		return
	}
	s.Update(func(st *State) {
		if st.Sessions == nil {
			st.Sessions = make(map[string]api.Session)
		}
		st.Sessions[sess.Key()] = sess
	})
}

func normalizeOfficeWorkspaceKey(raw string) string {
	norm := strings.TrimRight(strings.ReplaceAll(strings.TrimSpace(raw), `\`, "/"), "/")
	if len(norm) >= 7 && strings.HasPrefix(strings.ToLower(norm), "//?/") && norm[5] == ':' && norm[6] == '/' {
		norm = norm[4:]
	}
	return strings.ToLower(norm)
}

// SetProjectOfficeMode enables or disables per-project office mode in Store and returns
// the updated sorted (keys, workspaces) lists for persisting to plugin config
// configs["office-workspace-mode"]["projects"].
func (s *Store) SetProjectOfficeMode(projectKey, workspace string, enabled bool) ([]string, []string) {
	var keys []string
	var workspaces []string
	normWS := normalizeOfficeWorkspaceKey(workspace)
	pk := strings.TrimSpace(projectKey)
	s.Update(func(st *State) {
		if st.OfficeProjectKeys == nil {
			st.OfficeProjectKeys = make(map[string]bool)
		}
		if st.OfficeProjectWorkspaces == nil {
			st.OfficeProjectWorkspaces = make(map[string]bool)
		}
		if enabled {
			if pk != "" {
				st.OfficeProjectKeys[pk] = true
			}
			if normWS != "" {
				st.OfficeProjectWorkspaces[normWS] = true
			}
		} else {
			if pk != "" {
				delete(st.OfficeProjectKeys, pk)
			}
			if normWS != "" {
				delete(st.OfficeProjectWorkspaces, normWS)
				for k := range st.OfficeProjectWorkspaces {
					if normalizeOfficeWorkspaceKey(k) == normWS {
						delete(st.OfficeProjectWorkspaces, k)
					}
				}
			}
		}
		keys = make([]string, 0, len(st.OfficeProjectKeys))
		for k, on := range st.OfficeProjectKeys {
			if on && strings.TrimSpace(k) != "" {
				keys = append(keys, k)
			}
		}
		sort.Strings(keys)
		workspaces = make([]string, 0, len(st.OfficeProjectWorkspaces))
		for ws, on := range st.OfficeProjectWorkspaces {
			if on && strings.TrimSpace(ws) != "" {
				workspaces = append(workspaces, ws)
			}
		}
		sort.Strings(workspaces)
	})
	return keys, workspaces
}
