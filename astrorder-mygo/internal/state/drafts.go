package state

import (
	"encoding/base64"
	"fmt"
	"strings"
	"sync/atomic"
	"time"

	"astrorder.dev/mygo/internal/api"
)

// Exact 1:1 port of frontend/src/features/chat/DraftShelfControl.tsx state machine:
// - Left-click when composer is non-empty -> stashes immediately, clears composer, shows toast (popover stays closed).
// - Left-click when composer is empty -> toggles popover.
// - Right-click anytime -> OpenPopover() (even when composer has content!).
// - Restoring a draft when composer currently has content -> swaps current content onto the front of the shelf!

// DraftItem represents one stashed draft stored in a project's shelf.
type DraftItem struct {
	ID                 string
	ProjectID          string
	Text               string
	Attachments        []ComposerAttachment
	SessionRefs        []ComposerSessionRef
	SourceSessionTitle string
	SavedAt            time.Time
}

// DraftActionResult describes the outcome of a DraftShelfManager interaction so
// UI & Store layers can update composer text/attachments/sessionRefs, trigger toasts, and sync SQLite.
type DraftActionResult struct {
	Action          string // "stashed" | "toggled_popover" | "restored" | "swapped" | "deleted" | "cleared" | "noop"
	PopoverOpen     bool
	NextText        string
	NextAttachments []ComposerAttachment
	NextSessionRefs []ComposerSessionRef
	Stashed         *DraftItem
	Restored        *DraftItem
	ToastMessage    string
}

// DraftShelfManager manages project-scoped draft shelves and popover state.
type DraftShelfManager struct {
	shelves     map[string][]DraftItem
	revisions   map[string]int64
	popoverOpen bool
	seq         atomic.Uint64
	nowFunc     func() time.Time
}

// NewDraftShelfManager creates an empty DraftShelfManager.
func NewDraftShelfManager() *DraftShelfManager {
	return &DraftShelfManager{
		shelves:   make(map[string][]DraftItem),
		revisions: make(map[string]int64),
		nowFunc:   time.Now,
	}
}

// ScopeForProject returns the backend SQLite draft-shelf scope key for a projectID or canonical scope.
func ScopeForProject(projectID string) string {
	pid := strings.TrimSpace(projectID)
	if pid == "" {
		return "global"
	}
	if strings.HasPrefix(pid, "project-shelf:") ||
		strings.HasPrefix(pid, "project:") ||
		strings.HasPrefix(pid, "workspace:") ||
		strings.HasPrefix(pid, "session:") ||
		strings.Contains(pid, "::") {
		return pid
	}
	return "project:" + pid
}

func normalizeDraftWorkspacePath(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return ""
	}
	isWindows := (len(trimmed) >= 3 &&
		((trimmed[0] >= 'a' && trimmed[0] <= 'z') || (trimmed[0] >= 'A' && trimmed[0] <= 'Z')) &&
		trimmed[1] == ':' && (trimmed[2] == '\\' || trimmed[2] == '/')) ||
		strings.HasPrefix(trimmed, `\\`) || strings.HasPrefix(trimmed, "//")
	if !isWindows {
		cleaned := strings.TrimRight(trimmed, "/")
		if cleaned == "" {
			return "/"
		}
		return cleaned
	}
	norm := strings.ReplaceAll(trimmed, `\`, "/")
	lower := strings.ToLower(norm)
	if strings.HasPrefix(lower, "//?/unc/") {
		norm = "//" + norm[len("//?/unc/"):]
	} else if len(norm) >= 7 && strings.HasPrefix(norm, "//?/") &&
		((norm[4] >= 'a' && norm[4] <= 'z') || (norm[4] >= 'A' && norm[4] <= 'Z')) &&
		norm[5] == ':' && norm[6] == '/' {
		norm = norm[4:]
	}
	return strings.ToLower(strings.TrimRight(norm, "/"))
}

func draftWorkspaceBasename(raw string) string {
	norm := strings.TrimRight(strings.ReplaceAll(strings.TrimSpace(raw), `\`, "/"), "/")
	if norm == "" {
		return ""
	}
	if idx := strings.LastIndex(norm, "/"); idx >= 0 && idx+1 < len(norm) {
		return norm[idx+1:]
	}
	return norm
}

func firstNonEmptyDraftStr(vals ...string) string {
	for _, v := range vals {
		if t := strings.TrimSpace(v); t != "" {
			return t
		}
	}
	return ""
}

// ResolveProjectDraftShelf returns the canonical backend SQLite draft-shelf scope
// matching frontend/src/features/chat/draftShelfScope.ts (1:1 parity across Desktop,
// Web, and Mobile iOS) so all devices and sessions in the same project share one shelf.
func ResolveProjectDraftShelf(sess api.Session, proj api.Project, agent api.Agent) (scope string, label string, isProjectScoped bool) {
	conn := firstNonEmptyDraftStr(sess.ConnectionID, agent.ConnectionID, proj.ConnectionID)
	location := "connection:local"
	if conn != "" {
		location = "connection:" + conn
	}
	effectiveWS := firstNonEmptyDraftStr(sess.WorktreeRootWorkspace, sess.Workspace, proj.Workspace)
	if normWS := normalizeDraftWorkspacePath(effectiveWS); normWS != "" {
		lbl := firstNonEmptyDraftStr(sess.ProjectName, proj.ProjectName, draftWorkspaceBasename(effectiveWS), normWS)
		return "project-shelf:" + location + "::ws:" + normWS, lbl, true
	}

	pid := firstNonEmptyDraftStr(sess.ProjectID, proj.ProjectID, proj.ID)
	if pid != "" && pid != "__no_project__" {
		lbl := firstNonEmptyDraftStr(sess.ProjectName, proj.ProjectName, pid)
		return "project-shelf:" + location + "::pid:" + pid, lbl, true
	}

	pname := firstNonEmptyDraftStr(sess.ProjectName, proj.ProjectName)
	if pname != "" && !strings.EqualFold(pname, "home") {
		return "project-shelf:" + location + "::name:" + strings.ToLower(pname), pname, true
	}

	if sess.AgentID != "" && sess.ID != "" {
		return api.ScopeKey(sess.AgentID, sess.ID), "", false
	}
	return "global", "", false
}

// LegacyProjectDraftScopes returns pre-unification draft shelf scopes (such as old
// MyGo "project:<id>" or per-session "agent::session") that differ from canonical,
// allowing transparent read/migration when the canonical shelf is still empty.
func LegacyProjectDraftScopes(sess api.Session, proj api.Project, canonical string) []string {
	var out []string
	seen := map[string]bool{canonical: true, "": true}
	add := func(s string) {
		s = strings.TrimSpace(s)
		if s == "" || seen[s] {
			return
		}
		seen[s] = true
		out = append(out, s)
	}
	for _, pid := range []string{sess.ProjectID, proj.ProjectID, proj.ID} {
		pid = strings.TrimSpace(pid)
		if pid != "" && pid != "__no_project__" {
			add(ScopeForProject(pid))
		}
	}
	if ws := strings.TrimSpace(sess.Workspace); ws != "" {
		add("workspace:" + ws)
	}
	if sess.AgentID != "" && sess.ID != "" {
		add(api.ScopeKey(sess.AgentID, sess.ID))
	}
	return out
}

// MergeDraftShelfEntries combines remote and local entries by ID (newest first),
// preserving newly stashed local items on HTTP 409 conflict recovery.
func MergeDraftShelfEntries(remote, local []api.DraftShelfEntry) []api.DraftShelfEntry {
	seen := make(map[string]bool, len(remote)+len(local))
	out := make([]api.DraftShelfEntry, 0, len(remote)+len(local))
	for _, e := range local {
		if e.ID == "" || seen[e.ID] {
			continue
		}
		seen[e.ID] = true
		out = append(out, e)
	}
	for _, e := range remote {
		if e.ID == "" || seen[e.ID] {
			continue
		}
		seen[e.ID] = true
		out = append(out, e)
	}
	return out
}

func draftHasContent(text string, attachments []ComposerAttachment, refs ...ComposerSessionRef) bool {
	return strings.TrimSpace(text) != "" || len(attachments) > 0 || len(refs) > 0
}

func (m *DraftShelfManager) nextID() string {
	return fmt.Sprintf("draft-%d-%d", m.nowFunc().UnixNano(), m.seq.Add(1))
}

func cloneAttachments(atts []ComposerAttachment) []ComposerAttachment {
	if len(atts) == 0 {
		return nil
	}
	out := make([]ComposerAttachment, len(atts))
	for i, a := range atts {
		cp := a
		if len(a.RawBytes) > 0 {
			cp.RawBytes = append([]byte(nil), a.RawBytes...)
		}
		out[i] = cp
	}
	return out
}

// IsPopoverOpen reports whether the draft shelf popover is currently open.
func (m *DraftShelfManager) IsPopoverOpen() bool {
	return m.popoverOpen
}

// OpenPopover explicitly opens the draft shelf popover (e.g. on right-click, even if composer is non-empty).
func (m *DraftShelfManager) OpenPopover() {
	m.popoverOpen = true
}

// ClosePopover closes the draft shelf popover.
func (m *DraftShelfManager) ClosePopover() {
	m.popoverOpen = false
}

// Load hydrates a project's shelf from GET /api/v1/draft-shelf response entries.
func (m *DraftShelfManager) Load(projectID string, revision int64, entries []api.DraftShelfEntry) {
	scope := ScopeForProject(projectID)
	items := make([]DraftItem, 0, len(entries))
	for _, e := range entries {
		savedAt, err := time.Parse(time.RFC3339Nano, e.SavedAt)
		if err != nil {
			savedAt = m.nowFunc()
		}
		var atts []ComposerAttachment
		for _, a := range e.Draft.Attachments {
			ca := ComposerAttachment{Key: a.Key}
			if a.Attachment != nil {
				ca.Attachment = *a.Attachment
			}
			if a.File != nil {
				if ca.Attachment.Name == "" {
					ca.Attachment.Name = a.File.Name
				}
				if ca.Attachment.MediaType == "" {
					ca.Attachment.MediaType = a.File.Type
				}
				if decoded, dErr := base64.StdEncoding.DecodeString(a.File.Data); dErr == nil && len(decoded) > 0 {
					ca.RawBytes = decoded
					ca.Attachment.Size = int64(len(decoded))
				}
			}
			atts = append(atts, ca)
		}
		var refs []ComposerSessionRef
		for _, sr := range e.Draft.SessionRefs {
			ref := ComposerSessionRef{
				Key:     strings.TrimSpace(sr.Key),
				AgentID: strings.TrimSpace(sr.AgentID),
				ID:      strings.TrimSpace(sr.ID),
				Title:   strings.TrimSpace(sr.Title),
			}
			if ref.Key == "" && ref.AgentID != "" && ref.ID != "" {
				ref.Key = api.ScopeKey(ref.AgentID, ref.ID)
			}
			if ref.Key == "" {
				continue
			}
			refs = append(refs, ref)
		}
		items = append(items, DraftItem{
			ID:                 e.ID,
			ProjectID:          projectID,
			Text:               e.Draft.Text,
			Attachments:        atts,
			SessionRefs:        refs,
			SourceSessionTitle: e.SourceSessionTitle,
			SavedAt:            savedAt,
		})
	}
	m.shelves[scope] = items
	m.revisions[scope] = revision
}

// Revision returns the last known server revision for a project's draft shelf.
func (m *DraftShelfManager) Revision(projectID string) int64 {
	return m.revisions[ScopeForProject(projectID)]
}

// SetRevision updates the cached server revision after a successful PUT /api/v1/draft-shelf.
func (m *DraftShelfManager) SetRevision(projectID string, revision int64) {
	m.revisions[ScopeForProject(projectID)] = revision
}

// ClickStashOrToggle implements left-click semantics from DraftShelfControl.tsx:
//   - If composer has text or attachments: immediately stashes to the project shelf,
//     clears composer, leaves popover closed, and returns a toast message.
//   - If composer is empty: toggles popover visibility.
func (m *DraftShelfManager) ClickStashOrToggle(
	projectID string,
	currentText string,
	currentAttachments []ComposerAttachment,
) DraftActionResult {
	return m.ClickStashOrToggleWithSession(projectID, "", currentText, currentAttachments)
}

// ClickStashOrToggleWithSession behaves like ClickStashOrToggle and also records sourceSessionTitle.
func (m *DraftShelfManager) ClickStashOrToggleWithSession(
	projectID string,
	sourceSessionTitle string,
	currentText string,
	currentAttachments []ComposerAttachment,
) DraftActionResult {
	return m.ClickStashOrToggleWithRefs(projectID, sourceSessionTitle, currentText, currentAttachments, nil)
}

// ClickStashOrToggleWithRefs behaves like ClickStashOrToggleWithSession and preserves SessionRefs.
func (m *DraftShelfManager) ClickStashOrToggleWithRefs(
	projectID string,
	sourceSessionTitle string,
	currentText string,
	currentAttachments []ComposerAttachment,
	currentRefs []ComposerSessionRef,
) DraftActionResult {
	if !draftHasContent(currentText, currentAttachments, currentRefs...) {
		m.popoverOpen = !m.popoverOpen
		return DraftActionResult{
			Action:          "toggled_popover",
			PopoverOpen:     m.popoverOpen,
			NextText:        currentText,
			NextAttachments: cloneAttachments(currentAttachments),
			NextSessionRefs: cloneSessionRefs(currentRefs),
		}
	}
	scope := ScopeForProject(projectID)
	item := DraftItem{
		ID:                 m.nextID(),
		ProjectID:          projectID,
		Text:               currentText,
		Attachments:        cloneAttachments(currentAttachments),
		SessionRefs:        cloneSessionRefs(currentRefs),
		SourceSessionTitle: strings.TrimSpace(sourceSessionTitle),
		SavedAt:            m.nowFunc(),
	}
	m.shelves[scope] = append([]DraftItem{item}, m.shelves[scope]...)
	m.popoverOpen = false
	return DraftActionResult{
		Action:          "stashed",
		PopoverOpen:     false,
		NextText:        "",
		NextAttachments: nil,
		NextSessionRefs: nil,
		Stashed:         &item,
		ToastMessage:    "已暂存到项目草稿箱",
	}
}

// RestoreDraft restores draftID into the composer and closes the popover.
// If currentText or currentAttachments is non-empty, swaps the displaced composer content
// onto the front of the project shelf (exact DraftShelfControl.tsx:141 swap contract!).
func (m *DraftShelfManager) RestoreDraft(
	projectID string,
	draftID string,
	currentText string,
	currentAttachments []ComposerAttachment,
) (DraftActionResult, bool) {
	return m.RestoreDraftWithSession(projectID, draftID, "", currentText, currentAttachments)
}

// RestoreDraftWithSession behaves like RestoreDraft and records sourceSessionTitle on any swapped draft.
func (m *DraftShelfManager) RestoreDraftWithSession(
	projectID string,
	draftID string,
	sourceSessionTitle string,
	currentText string,
	currentAttachments []ComposerAttachment,
) (DraftActionResult, bool) {
	return m.RestoreDraftWithRefs(projectID, draftID, sourceSessionTitle, currentText, currentAttachments, nil)
}

// RestoreDraftWithRefs behaves like RestoreDraftWithSession and preserves SessionRefs on both
// the restored draft and any swapped composer content.
func (m *DraftShelfManager) RestoreDraftWithRefs(
	projectID string,
	draftID string,
	sourceSessionTitle string,
	currentText string,
	currentAttachments []ComposerAttachment,
	currentRefs []ComposerSessionRef,
) (DraftActionResult, bool) {
	scope := ScopeForProject(projectID)
	rows := m.shelves[scope]
	idx := -1
	for i, r := range rows {
		if r.ID == draftID {
			idx = i
			break
		}
	}
	if idx < 0 {
		return DraftActionResult{
			Action:          "noop",
			PopoverOpen:     m.popoverOpen,
			NextText:        currentText,
			NextAttachments: cloneAttachments(currentAttachments),
			NextSessionRefs: cloneSessionRefs(currentRefs),
		}, false
	}

	restored := rows[idx]
	next := make([]DraftItem, 0, len(rows))
	var swapped *DraftItem
	action := "restored"
	toast := "已恢复草稿"

	if draftHasContent(currentText, currentAttachments, currentRefs...) {
		s := DraftItem{
			ID:                 m.nextID(),
			ProjectID:          projectID,
			Text:               currentText,
			Attachments:        cloneAttachments(currentAttachments),
			SessionRefs:        cloneSessionRefs(currentRefs),
			SourceSessionTitle: strings.TrimSpace(sourceSessionTitle),
			SavedAt:            m.nowFunc(),
		}
		swapped = &s
		next = append(next, s)
		action = "swapped"
		toast = "已互换并恢复草稿"
	}

	for i, r := range rows {
		if i == idx {
			continue
		}
		next = append(next, r)
	}
	m.shelves[scope] = next
	m.popoverOpen = false

	// Assign fresh keys to restored attachments to mirror DraftShelfControl.tsx:142.
	restoredAtts := cloneAttachments(restored.Attachments)
	for i := range restoredAtts {
		restoredAtts[i].Key = m.nextID()
	}

	return DraftActionResult{
		Action:          action,
		PopoverOpen:     false,
		NextText:        restored.Text,
		NextAttachments: restoredAtts,
		NextSessionRefs: cloneSessionRefs(restored.SessionRefs),
		Stashed:         swapped,
		Restored:        &restored,
		ToastMessage:    toast,
	}, true
}

// DeleteDraft removes a single draft by ID from the project shelf.
func (m *DraftShelfManager) DeleteDraft(projectID, draftID string) bool {
	scope := ScopeForProject(projectID)
	rows := m.shelves[scope]
	next := make([]DraftItem, 0, len(rows))
	deleted := false
	for _, r := range rows {
		if r.ID == draftID {
			deleted = true
			continue
		}
		next = append(next, r)
	}
	if deleted {
		m.shelves[scope] = next
	}
	return deleted
}

// ClearProject empties all stashed drafts for a project.
func (m *DraftShelfManager) ClearProject(projectID string) {
	scope := ScopeForProject(projectID)
	m.shelves[scope] = nil
}

// List returns a copy of all stashed drafts for a project (newest first).
func (m *DraftShelfManager) List(projectID string) []DraftItem {
	rows := m.shelves[ScopeForProject(projectID)]
	if len(rows) == 0 {
		return nil
	}
	out := make([]DraftItem, len(rows))
	for i, r := range rows {
		cp := r
		cp.Attachments = cloneAttachments(r.Attachments)
		cp.SessionRefs = cloneSessionRefs(r.SessionRefs)
		out[i] = cp
	}
	return out
}

// Count returns the number of stashed drafts for a project.
func (m *DraftShelfManager) Count(projectID string) int {
	return len(m.shelves[ScopeForProject(projectID)])
}

// ToWireEntries converts a project's drafts into server-validated api.DraftShelfEntry payloads
// ready for PUT /api/v1/draft-shelf?scope=...
func (m *DraftShelfManager) ToWireEntries(projectID string) []api.DraftShelfEntry {
	rows := m.shelves[ScopeForProject(projectID)]
	out := make([]api.DraftShelfEntry, 0, len(rows))
	for _, r := range rows {
		atts := make([]api.DraftAttachment, 0, len(r.Attachments))
		for _, a := range r.Attachments {
			name := a.Attachment.Name
			if name == "" {
				name = "attachment"
			}
			var attPtr *api.Attachment
			if a.Attachment.ID != "" || a.Attachment.URL != "" {
				cp := a.Attachment
				attPtr = &cp
			}
			atts = append(atts, api.DraftAttachment{
				Key:        a.Key,
				Attachment: attPtr,
				File: &api.DraftStoredFile{
					Name:         name,
					Type:         a.Attachment.MediaType,
					LastModified: r.SavedAt.UnixMilli(),
					Data:         base64.StdEncoding.EncodeToString(a.RawBytes),
				},
			})
		}
		var wireRefs []api.DraftSessionRef
		for _, sr := range r.SessionRefs {
			key := strings.TrimSpace(sr.Key)
			if key == "" && sr.AgentID != "" && sr.ID != "" {
				key = api.ScopeKey(sr.AgentID, sr.ID)
			}
			if key == "" {
				continue
			}
			wireRefs = append(wireRefs, api.DraftSessionRef{
				Key:     key,
				AgentID: strings.TrimSpace(sr.AgentID),
				ID:      strings.TrimSpace(sr.ID),
				Title:   strings.TrimSpace(sr.Title),
			})
		}
		ts := r.SavedAt
		if ts.IsZero() {
			ts = m.nowFunc()
		}
		out = append(out, api.DraftShelfEntry{
			ID:                 r.ID,
			SavedAt:            ts.UTC().Format(time.RFC3339Nano),
			SourceSessionTitle: r.SourceSessionTitle,
			Draft: api.DraftState{
				Text:        r.Text,
				Attachments: atts,
				SessionRefs: wireRefs,
			},
		})
	}
	return out
}
