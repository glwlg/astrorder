package state

import (
	"encoding/base64"
	"encoding/binary"
	"hash/fnv"
	"sort"
	"strings"
	"sync"
	"time"

	"astrorder.dev/mygo/internal/api"
)

const (
	defaultComposerDraftDebounce = 250 * time.Millisecond
	maxPersistedComposerDrafts   = 100
	maxPendingAttachmentBytes    = 2 * 1024 * 1024 // 2 MiB for un-uploaded local files/images
	maxUploadedThumbnailBytes    = 256 * 1024      // 256 KiB instant thumbnail cache for uploaded attachments
	composerDraftsSchemaVersion  = 1
)

// ComposerDraft holds the persisted draft text, staged attachments, and quoted session refs for a single session.
type ComposerDraft struct {
	Text        string
	Attachments []ComposerAttachment
	SessionRefs []ComposerSessionRef
	UpdatedAt   time.Time
}

type persistedComposerDraftsFile struct {
	Version int                               `json:"version"`
	Drafts  map[string]persistedComposerDraft `json:"drafts"`
}

type persistedComposerDraft struct {
	Text        string                        `json:"text,omitempty"`
	Attachments []persistedComposerAttachment `json:"attachments,omitempty"`
	SessionRefs []ComposerSessionRef          `json:"session_refs,omitempty"`
	UpdatedAt   string                        `json:"updated_at,omitempty"`
}

type persistedComposerAttachment struct {
	Key        string         `json:"key,omitempty"`
	Attachment api.Attachment `json:"attachment"`
	RawBase64  string         `json:"raw_base64,omitempty"`
}

var (
	composerDraftsPathMu       sync.RWMutex
	composerDraftsPathOverride string

	composerDraftDebounceMu sync.RWMutex
	composerDraftDebounce   = defaultComposerDraftDebounce

	composerDraftsIOMu sync.Mutex
)

// SetComposerDraftsPathForTest overrides the composer drafts persistence file path for isolated tests
// and returns a restore function that reverts the override.
func SetComposerDraftsPathForTest(path string) (restore func()) {
	composerDraftsPathMu.Lock()
	prev := composerDraftsPathOverride
	composerDraftsPathOverride = path
	composerDraftsPathMu.Unlock()

	var once sync.Once
	return func() {
		once.Do(func() {
			composerDraftsPathMu.Lock()
			composerDraftsPathOverride = prev
			composerDraftsPathMu.Unlock()
		})
	}
}

func getComposerDraftsPathOverride() string {
	composerDraftsPathMu.RLock()
	p := composerDraftsPathOverride
	composerDraftsPathMu.RUnlock()
	return p
}

// SetComposerDraftDebounceForTest overrides the typing debounce interval for isolated tests
// and returns a restore function that reverts the override.
func SetComposerDraftDebounceForTest(d time.Duration) (restore func()) {
	composerDraftDebounceMu.Lock()
	prev := composerDraftDebounce
	composerDraftDebounce = d
	composerDraftDebounceMu.Unlock()

	var once sync.Once
	return func() {
		once.Do(func() {
			composerDraftDebounceMu.Lock()
			composerDraftDebounce = prev
			composerDraftDebounceMu.Unlock()
		})
	}
}

func getComposerDraftDebounce() time.Duration {
	composerDraftDebounceMu.RLock()
	d := composerDraftDebounce
	composerDraftDebounceMu.RUnlock()
	return d
}

// EnableComposerDraftPersistence toggles disk/localStorage persistence for session-scoped composer drafts.
// Defaults to false in NewStore() so unit tests never read or pollute user config directories.
func (s *Store) EnableComposerDraftPersistence(enabled bool) {
	if s == nil {
		return
	}
	s.composerDraftsEnabled.Store(enabled)
	var unreg func()
	s.draftSaveMu.Lock()
	if enabled {
		if s.draftUnloadUnreg == nil {
			s.draftUnloadUnreg = registerComposerDraftUnloadPlatform(s)
		}
	} else {
		if s.draftSaveTimer != nil {
			s.draftSaveTimer.Stop()
			s.draftSaveTimer = nil
		}
		s.draftSaveDirty = false
		unreg = s.draftUnloadUnreg
		s.draftUnloadUnreg = nil
	}
	s.draftSaveMu.Unlock()
	if unreg != nil {
		unreg()
	}
}

// ComposerDraftPersistenceEnabled reports whether composer draft persistence is enabled on this Store.
func (s *Store) ComposerDraftPersistenceEnabled() bool {
	if s == nil {
		return false
	}
	return s.composerDraftsEnabled.Load()
}

// ComposerDraftFor returns a detached copy of the saved composer draft for sessionKey, if any.
func (s *Store) ComposerDraftFor(sessionKey string) (ComposerDraft, bool) {
	if s == nil || sessionKey == "" {
		return ComposerDraft{}, false
	}
	s.mu.RLock()
	d, ok := s.state.ComposerDrafts[sessionKey]
	if ok {
		d.Attachments = cloneAttachments(d.Attachments)
		d.SessionRefs = cloneSessionRefs(d.SessionRefs)
	}
	s.mu.RUnlock()
	return d, ok
}

// UpdateComposerAttachment merges uploaded attachment metadata into the staged attachment matching
// attKey for sessionKey—updating both the active composer (when sessionKey is active) and any
// saved draft for an inactive session (when the user switched away while upload was in flight).
func (s *Store) UpdateComposerAttachment(sessionKey, attKey string, uploaded api.Attachment) {
	if s == nil || attKey == "" {
		return
	}
	var inactiveUpdated bool
	s.updateWithDomains(DomainComposer|DomainDrafts, func(st *State) {
		targetKey := strings.TrimSpace(sessionKey)
		if targetKey == "" {
			targetKey = st.ActiveSessionKey
		}
		if targetKey == "" {
			return
		}
		if targetKey == st.ActiveSessionKey {
			for i := range st.Composer.Attachments {
				if st.Composer.Attachments[i].Key == attKey {
					mergeUploadedAttachment(&st.Composer.Attachments[i], uploaded)
					return
				}
			}
			return
		}
		if st.ComposerDrafts == nil {
			return
		}
		draft, ok := st.ComposerDrafts[targetKey]
		if !ok || len(draft.Attachments) == 0 {
			return
		}
		atts := cloneAttachments(draft.Attachments)
		updated := false
		for i := range atts {
			if atts[i].Key == attKey {
				mergeUploadedAttachment(&atts[i], uploaded)
				updated = true
				break
			}
		}
		if updated {
			draft.Attachments = atts
			draft.UpdatedAt = s.nowFunc()
			st.ComposerDrafts[targetKey] = draft
			inactiveUpdated = true
		}
	})
	if inactiveUpdated {
		s.scheduleComposerDraftSave(true)
	}
}

func mergeUploadedAttachment(existing *ComposerAttachment, uploaded api.Attachment) {
	merged := uploaded
	if merged.Name == "" {
		merged.Name = existing.Attachment.Name
	}
	if merged.Size == 0 {
		merged.Size = existing.Attachment.Size
	}
	if merged.MediaType == "" {
		merged.MediaType = existing.Attachment.MediaType
	}
	if merged.SourcePath == "" {
		merged.SourcePath = existing.Attachment.SourcePath
	}
	existing.Attachment = merged
}

// LoadComposerDrafts loads persisted session-scoped composer drafts via the platform backend,
// merges them into State.ComposerDrafts without clobbering existing non-empty in-memory drafts,
// and hydrates the active session's composer when currently empty.
// No-op when persistence has not been enabled via EnableComposerDraftPersistence(true).
func (s *Store) LoadComposerDrafts() error {
	if s == nil || !s.composerDraftsEnabled.Load() {
		return nil
	}
	composerDraftsIOMu.Lock()
	loaded, found, err := loadComposerDraftsPlatform()
	composerDraftsIOMu.Unlock()
	if err != nil || !found {
		return err
	}

	s.mu.Lock()
	if s.state.ComposerDrafts == nil {
		s.state.ComposerDrafts = make(map[string]ComposerDraft, len(loaded))
	}
	for key, draft := range loaded {
		if key == "" || (draft.Text == "" && len(draft.Attachments) == 0 && len(draft.SessionRefs) == 0) {
			continue
		}
		if existing, exists := s.state.ComposerDrafts[key]; exists && (existing.Text != "" || len(existing.Attachments) > 0 || len(existing.SessionRefs) > 0) {
			continue
		}
		s.state.ComposerDrafts[key] = ComposerDraft{
			Text:        draft.Text,
			Attachments: cloneAttachments(draft.Attachments),
			SessionRefs: cloneSessionRefs(draft.SessionRefs),
			UpdatedAt:   draft.UpdatedAt,
		}
	}
	if ak := s.state.ActiveSessionKey; ak != "" && s.state.Composer.Input == "" && len(s.state.Composer.Attachments) == 0 && len(s.state.Composer.SessionRefs) == 0 {
		if draft, ok := s.state.ComposerDrafts[ak]; ok && (draft.Text != "" || len(draft.Attachments) > 0 || len(draft.SessionRefs) > 0) {
			s.state.Composer.Input = draft.Text
			s.state.Composer.Attachments = cloneAttachments(draft.Attachments)
			s.state.Composer.SessionRefs = cloneSessionRefs(draft.SessionRefs)
		}
	}
	cbs, toPost := s.notifyDomainsLocked(DomainComposer | DomainDrafts)
	s.mu.Unlock()
	scheduleSignalFlushes(s, toPost)
	fireListeners(cbs)
	return nil
}

// SaveComposerDrafts snapshots State.ComposerDrafts and persists them atomically via the platform backend.
// No-op when persistence has not been enabled via EnableComposerDraftPersistence(true).
func (s *Store) SaveComposerDrafts() error {
	if s == nil || !s.composerDraftsEnabled.Load() {
		return nil
	}
	composerDraftsIOMu.Lock()
	defer composerDraftsIOMu.Unlock()

	s.draftSaveMu.Lock()
	if s.draftSaveTimer != nil {
		s.draftSaveTimer.Stop()
		s.draftSaveTimer = nil
	}
	s.draftSaveDirty = false
	s.draftSaveMu.Unlock()

	snap := s.snapshotComposerDrafts()
	return saveComposerDraftsPlatform(snap)
}

// FlushComposerDrafts cancels any pending debounce timer and immediately writes the current drafts.
// No-op when persistence has not been enabled via EnableComposerDraftPersistence(true).
func (s *Store) FlushComposerDrafts() error {
	if s == nil || !s.composerDraftsEnabled.Load() {
		return nil
	}
	return s.SaveComposerDrafts()
}

func (s *Store) snapshotComposerDrafts() map[string]ComposerDraft {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if len(s.state.ComposerDrafts) == 0 {
		return nil
	}
	out := make(map[string]ComposerDraft, len(s.state.ComposerDrafts))
	for k, d := range s.state.ComposerDrafts {
		if k == "" || (d.Text == "" && len(d.Attachments) == 0 && len(d.SessionRefs) == 0) {
			continue
		}
		out[k] = ComposerDraft{
			Text:        d.Text,
			Attachments: cloneAttachments(d.Attachments),
			SessionRefs: cloneSessionRefs(d.SessionRefs),
			UpdatedAt:   d.UpdatedAt,
		}
	}
	return out
}

// scheduleComposerDraftSave triggers an immediate or debounced persistence write.
// Must ONLY be called after releasing s.mu.
func (s *Store) scheduleComposerDraftSave(immediate bool) {
	if s == nil || !s.composerDraftsEnabled.Load() {
		return
	}
	if immediate {
		_ = s.SaveComposerDrafts()
		return
	}
	d := getComposerDraftDebounce()
	if d <= 0 {
		_ = s.SaveComposerDrafts()
		return
	}
	s.draftSaveMu.Lock()
	if !s.composerDraftsEnabled.Load() {
		s.draftSaveMu.Unlock()
		return
	}
	s.draftSaveDirty = true
	if s.draftSaveTimer != nil {
		s.draftSaveTimer.Stop()
	}
	s.draftSaveTimer = time.AfterFunc(d, func() {
		_ = s.flushDebouncedComposerDrafts()
	})
	s.draftSaveMu.Unlock()
}

func (s *Store) flushDebouncedComposerDrafts() error {
	if s == nil || !s.composerDraftsEnabled.Load() {
		return nil
	}
	s.draftSaveMu.Lock()
	if !s.draftSaveDirty {
		s.draftSaveMu.Unlock()
		return nil
	}
	s.draftSaveTimer = nil
	s.draftSaveDirty = false
	s.draftSaveMu.Unlock()
	return s.SaveComposerDrafts()
}

// composerAttachmentsSignature computes a fast content signature for staged composer attachments
// so Store.Update can detect additions, removals, metadata updates (ID/URL/Name/etc.), and RawBytes changes.
func composerAttachmentsSignature(atts []ComposerAttachment) [16]byte {
	var sig [16]byte
	if len(atts) == 0 {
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

	writeInt(int64(len(atts)))
	for _, a := range atts {
		writeStr(a.Key)
		writeStr(a.Attachment.ID)
		writeStr(a.Attachment.Name)
		writeStr(a.Attachment.MediaType)
		writeInt(a.Attachment.Size)
		writeStr(a.Attachment.URL)
		writeStr(a.Attachment.SourcePath)
		writeInt(int64(len(a.RawBytes)))
		if n := len(a.RawBytes); n > 0 {
			if n <= 4096 {
				_, _ = h.Write(a.RawBytes)
			} else {
				_, _ = h.Write(a.RawBytes[:512])
				mid := n / 2
				_, _ = h.Write(a.RawBytes[mid-256 : mid+256])
				_, _ = h.Write(a.RawBytes[n-512:])
			}
		}
	}
	copy(sig[:], h.Sum(nil))
	return sig
}

func encodePersistedComposerDrafts(drafts map[string]ComposerDraft) persistedComposerDraftsFile {
	file := persistedComposerDraftsFile{
		Version: composerDraftsSchemaVersion,
		Drafts:  make(map[string]persistedComposerDraft),
	}
	if len(drafts) == 0 {
		return file
	}

	type entry struct {
		key   string
		draft ComposerDraft
	}
	list := make([]entry, 0, len(drafts))
	for k, d := range drafts {
		if k == "" || (d.Text == "" && len(d.Attachments) == 0 && len(d.SessionRefs) == 0) {
			continue
		}
		list = append(list, entry{key: k, draft: d})
	}
	if len(list) > maxPersistedComposerDrafts {
		sort.Slice(list, func(i, j int) bool {
			ti := list[i].draft.UpdatedAt
			tj := list[j].draft.UpdatedAt
			if !ti.Equal(tj) {
				return ti.After(tj)
			}
			return list[i].key < list[j].key
		})
		list = list[:maxPersistedComposerDrafts]
	}

	for _, e := range list {
		pd := persistedComposerDraft{
			Text:        e.draft.Text,
			SessionRefs: cloneSessionRefs(e.draft.SessionRefs),
		}
		if !e.draft.UpdatedAt.IsZero() {
			pd.UpdatedAt = e.draft.UpdatedAt.UTC().Format(time.RFC3339Nano)
		}
		if len(e.draft.Attachments) > 0 {
			pd.Attachments = make([]persistedComposerAttachment, 0, len(e.draft.Attachments))
			for _, a := range e.draft.Attachments {
				pa := persistedComposerAttachment{
					Key:        a.Key,
					Attachment: a.Attachment,
				}
				if len(a.RawBytes) > 0 {
					pending := a.Attachment.ID == "" || a.Attachment.URL == ""
					if (pending && len(a.RawBytes) <= maxPendingAttachmentBytes) || len(a.RawBytes) <= maxUploadedThumbnailBytes {
						pa.RawBase64 = base64.StdEncoding.EncodeToString(a.RawBytes)
					}
				}
				pd.Attachments = append(pd.Attachments, pa)
			}
		}
		file.Drafts[e.key] = pd
	}
	return file
}

func decodePersistedComposerDrafts(file persistedComposerDraftsFile) map[string]ComposerDraft {
	if len(file.Drafts) == 0 {
		return map[string]ComposerDraft{}
	}
	out := make(map[string]ComposerDraft, len(file.Drafts))
	for k, pd := range file.Drafts {
		if k == "" || (pd.Text == "" && len(pd.Attachments) == 0 && len(pd.SessionRefs) == 0) {
			continue
		}
		var updatedAt time.Time
		if ts := strings.TrimSpace(pd.UpdatedAt); ts != "" {
			if parsed, err := time.Parse(time.RFC3339Nano, ts); err == nil {
				updatedAt = parsed
			} else if parsed, err := time.Parse(time.RFC3339, ts); err == nil {
				updatedAt = parsed
			}
		}
		var atts []ComposerAttachment
		if len(pd.Attachments) > 0 {
			atts = make([]ComposerAttachment, 0, len(pd.Attachments))
			for _, pa := range pd.Attachments {
				ca := ComposerAttachment{
					Key:        pa.Key,
					Attachment: pa.Attachment,
				}
				if pa.RawBase64 != "" {
					if raw, err := base64.StdEncoding.DecodeString(pa.RawBase64); err == nil && len(raw) > 0 {
						ca.RawBytes = raw
					}
				}
				atts = append(atts, ca)
			}
		}
		out[k] = ComposerDraft{
			Text:        pd.Text,
			Attachments: atts,
			SessionRefs: cloneSessionRefs(pd.SessionRefs),
			UpdatedAt:   updatedAt,
		}
	}
	return out
}
