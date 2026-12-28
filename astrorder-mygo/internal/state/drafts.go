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
	SourceSessionTitle string
	SavedAt            time.Time
}

// DraftActionResult describes the outcome of a DraftShelfManager interaction so
// UI & Store layers can update composer text/attachments, trigger toasts, and sync SQLite.
type DraftActionResult struct {
	Action          string // "stashed" | "toggled_popover" | "restored" | "swapped" | "deleted" | "cleared" | "noop"
	PopoverOpen     bool
	NextText        string
	NextAttachments []ComposerAttachment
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

// ScopeForProject returns the backend SQLite draft-shelf scope key for a projectID.
func ScopeForProject(projectID string) string {
	pid := strings.TrimSpace(projectID)
	if pid == "" {
		return "global"
	}
	if strings.HasPrefix(pid, "project:") || strings.HasPrefix(pid, "workspace:") || strings.HasPrefix(pid, "session:") {
		return pid
	}
	return "project:" + pid
}

func draftHasContent(text string, attachments []ComposerAttachment) bool {
	return strings.TrimSpace(text) != "" || len(attachments) > 0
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
				if decoded, dErr := base64.StdEncoding.DecodeString(a.File.Data); dErr == nil {
					ca.RawBytes = decoded
					ca.Attachment.Size = int64(len(decoded))
				}
			}
			atts = append(atts, ca)
		}
		items = append(items, DraftItem{
			ID:                 e.ID,
			ProjectID:          projectID,
			Text:               e.Draft.Text,
			Attachments:        atts,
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
	if !draftHasContent(currentText, currentAttachments) {
		m.popoverOpen = !m.popoverOpen
		return DraftActionResult{
			Action:          "toggled_popover",
			PopoverOpen:     m.popoverOpen,
			NextText:        currentText,
			NextAttachments: cloneAttachments(currentAttachments),
		}
	}
	scope := ScopeForProject(projectID)
	item := DraftItem{
		ID:                 m.nextID(),
		ProjectID:          projectID,
		Text:               currentText,
		Attachments:        cloneAttachments(currentAttachments),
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
		}, false
	}

	restored := rows[idx]
	next := make([]DraftItem, 0, len(rows))
	var swapped *DraftItem
	action := "restored"
	toast := "已恢复草稿"

	if draftHasContent(currentText, currentAttachments) {
		s := DraftItem{
			ID:                 m.nextID(),
			ProjectID:          projectID,
			Text:               currentText,
			Attachments:        cloneAttachments(currentAttachments),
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
			},
		})
	}
	return out
}
