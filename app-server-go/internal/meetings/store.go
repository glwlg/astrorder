package meetings

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"

	"astrorder.dev/app-server/internal/aiprovider"
	"astrorder.dev/app-server/internal/settingsapi"
	"astrorder.dev/app-server/internal/store"
)

const (
	PrefMeetingsRecords  = "meetings:records"
	PrefMeetingsSettings = "meetings:settings"
	maxStoredMeetings    = 200
)

var (
	recordsMu sync.RWMutex

	ErrMeetingNotFound    = errors.New("未找到对应会议记录")
	ErrActionItemNotFound = errors.New("未找到对应行动项")
)

func randomID(prefix string) string {
	var b [6]byte
	_, _ = rand.Read(b[:])
	return prefix + "_" + hex.EncodeToString(b[:])
}

func normalizePriority(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "high", "高", "p0", "p1":
		return "high"
	case "low", "低", "p3":
		return "low"
	default:
		return "medium"
	}
}

func normalizeStatus(raw string) string {
	if strings.EqualFold(strings.TrimSpace(raw), "done") {
		return "done"
	}
	return "open"
}

func normalizeOwnership(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "mine", "self", "me":
		return "mine"
	case "owed_to_me", "owed", "waiting":
		return "owed_to_me"
	case "others", "other", "not_mine", "out_of_scope", "archive_only":
		return "others"
	default:
		return ""
	}
}

func boolPtr(v bool) *bool {
	return &v
}

func isActionItemTrackedInInbox(it MeetingActionItem) bool {
	if it.TrackInInbox != nil {
		return *it.TrackInInbox
	}
	return !strings.EqualFold(strings.TrimSpace(it.Ownership), "others")
}

func cleanStringList(items []string) []string {
	out := make([]string, 0, len(items))
	seen := make(map[string]bool, len(items))
	for _, s := range items {
		trimmed := strings.TrimSpace(s)
		if trimmed == "" || seen[trimmed] {
			continue
		}
		seen[trimmed] = true
		out = append(out, trimmed)
	}
	return out
}

func cleanTopics(items []MeetingTopic) []MeetingTopic {
	out := make([]MeetingTopic, 0, len(items))
	for _, t := range items {
		title := strings.TrimSpace(t.Title)
		detail := strings.TrimSpace(t.Detail)
		if title == "" && detail == "" {
			continue
		}
		if title == "" {
			title = detail
			detail = ""
		}
		out = append(out, MeetingTopic{
			Timestamp: strings.TrimSpace(t.Timestamp),
			Title:     title,
			Detail:    detail,
		})
	}
	return out
}

func maskSecret(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	if len(s) <= 8 {
		return "••••"
	}
	return s[:3] + "••••••••" + s[len(s)-4:]
}

func defaultMeetingSettings() MeetingSettings {
	return MeetingSettings{
		ModelSource:              "global",
		BaseURL:                  "https://api.deepseek.com/v1",
		Model:                    "deepseek-chat",
		Reasoning:                "low",
		AutoSummarize:            true,
		AutoSummarizeIntervalSec: 30,
		SummaryStyle:             "concise",
	}
}

func normalizeMeetingSettings(in MeetingSettings) MeetingSettings {
	out := in
	switch strings.ToLower(strings.TrimSpace(out.ModelSource)) {
	case "provider":
		out.ModelSource = "provider"
	case "custom":
		out.ModelSource = "custom"
	default:
		out.ModelSource = "global"
	}
	out.ProviderID = strings.TrimSpace(out.ProviderID)
	out.BaseURL = strings.TrimSpace(out.BaseURL)
	if out.BaseURL == "" {
		out.BaseURL = "https://api.deepseek.com/v1"
	}
	out.Model = strings.TrimSpace(out.Model)
	if out.Model == "" && out.ModelSource != "provider" {
		out.Model = "deepseek-chat"
	}
	out.Reasoning = strings.TrimSpace(out.Reasoning)
	if out.Reasoning == "" {
		out.Reasoning = "low"
	}
	switch out.AutoSummarizeIntervalSec {
	case 20, 30, 60:
	default:
		out.AutoSummarizeIntervalSec = 30
	}
	switch strings.ToLower(strings.TrimSpace(out.SummaryStyle)) {
	case "detailed", "technical":
		out.SummaryStyle = strings.ToLower(strings.TrimSpace(out.SummaryStyle))
	default:
		out.SummaryStyle = "concise"
	}
	return out
}

func (h *handler) loadRawSettings(ctx context.Context) (MeetingSettings, error) {
	def := defaultMeetingSettings()
	if h.store == nil {
		return def, nil
	}
	pref, err := h.store.GetPreference(ctx, PrefMeetingsSettings)
	if err != nil {
		return def, err
	}
	if !pref.Exists || pref.Value == nil {
		return def, nil
	}
	raw, err := json.Marshal(pref.Value)
	if err != nil {
		return def, err
	}
	var saved MeetingSettings
	if err := json.Unmarshal(raw, &saved); err != nil {
		return def, nil
	}
	return normalizeMeetingSettings(saved), nil
}

func (h *handler) getPublicSettings(ctx context.Context) (MeetingSettings, error) {
	raw, err := h.loadRawSettings(ctx)
	if err != nil {
		return MeetingSettings{}, err
	}
	return h.decoratePublicSettings(ctx, raw), nil
}

func (h *handler) decoratePublicSettings(ctx context.Context, raw MeetingSettings) MeetingSettings {
	globalCfg := aiprovider.ResolveDefault(ctx, h.store)
	globalModel := strings.TrimSpace(globalCfg.Model)
	globalReady := globalCfg.IsConfigured() && (globalCfg.Protocol == "agent" || globalModel != "")
	customKey := strings.TrimSpace(raw.APIKey)

	pub := raw
	pub.APIKey = ""
	pub.APIKeyClear = false
	pub.APIKeySet = customKey != ""
	pub.APIKeyPreview = maskSecret(customKey)
	pub.GlobalModel = globalModel
	pub.GlobalProviderName = globalCfg.ProviderName
	pub.GlobalConfigured = globalReady
	pub.OwnerName = loadMeetingOwnerIdentity(ctx, h.store).OwnerName

	switch pub.ModelSource {
	case "provider":
		if resolved, ok := aiprovider.Resolve(ctx, h.store, pub.ProviderID, pub.Model); ok {
			pub.ProviderName = resolved.ProviderName
			pub.EffectiveProviderName = resolved.ProviderName
			pub.EffectiveModel = resolved.Model
			pub.EffectiveConfigured = resolved.IsConfigured() && (resolved.Protocol == "agent" || strings.TrimSpace(resolved.Model) != "")
		} else {
			pub.EffectiveModel = pub.Model
			pub.EffectiveConfigured = false
		}
	case "custom":
		// If a legacy custom base_url matches an existing AI provider, surface its name cleanly too.
		pub.EffectiveModel = pub.Model
		pub.EffectiveConfigured = customKey != ""
	default:
		pub.EffectiveModel = globalModel
		pub.EffectiveProviderName = globalCfg.ProviderName
		pub.EffectiveConfigured = globalReady
	}
	return pub
}

func (h *handler) saveSettings(ctx context.Context, incoming MeetingSettings) (MeetingSettings, error) {
	if h.store == nil {
		return MeetingSettings{}, errors.New("store unavailable")
	}
	h.mu.Lock()
	defer h.mu.Unlock()

	// Materialize legacy provider migration before mutating meetings:settings so a
	// legacy custom meeting gateway is persisted into services:ai_providers first.
	_, _ = aiprovider.LoadConfig(ctx, h.store)

	existing, err := h.loadRawSettings(ctx)
	if err != nil {
		return MeetingSettings{}, err
	}

	if strings.TrimSpace(incoming.BaseURL) == "" && strings.TrimSpace(existing.BaseURL) != "" {
		incoming.BaseURL = existing.BaseURL
	}
	next := normalizeMeetingSettings(incoming)
	if incoming.APIKeyClear {
		next.APIKey = ""
	} else if strings.TrimSpace(incoming.APIKey) != "" {
		next.APIKey = strings.TrimSpace(incoming.APIKey)
	} else {
		next.APIKey = strings.TrimSpace(existing.APIKey)
	}
	next.APIKeyClear = false
	next.APIKeySet = next.APIKey != ""
	next.APIKeyPreview = ""
	next.ProviderName = ""
	next.EffectiveModel = ""
	next.EffectiveProviderName = ""
	next.EffectiveConfigured = false
	next.GlobalModel = ""
	next.GlobalProviderName = ""
	next.GlobalConfigured = false

	if err := h.store.SetPreference(ctx, PrefMeetingsSettings, next, true); err != nil {
		return MeetingSettings{}, err
	}
	return h.decoratePublicSettings(ctx, next), nil
}

func loadMeetingsFromStore(ctx context.Context, st *store.Store) ([]MeetingRecord, error) {
	if st == nil {
		return []MeetingRecord{}, nil
	}
	pref, err := st.GetPreference(ctx, PrefMeetingsRecords)
	if err != nil {
		return nil, err
	}
	if !pref.Exists || pref.Value == nil {
		return []MeetingRecord{}, nil
	}
	raw, err := json.Marshal(pref.Value)
	if err != nil {
		return nil, err
	}
	var list []MeetingRecord
	if err := json.Unmarshal(raw, &list); err != nil {
		return []MeetingRecord{}, nil
	}
	for i := range list {
		if list[i].ActionItems == nil {
			list[i].ActionItems = []MeetingActionItem{}
		}
		if list[i].Topics == nil {
			list[i].Topics = []MeetingTopic{}
		}
		if list[i].Segments == nil {
			list[i].Segments = []MeetingTranscriptSegment{}
		}
		for j := range list[i].ActionItems {
			list[i].ActionItems[j].MeetingID = list[i].ID
			list[i].ActionItems[j].MeetingTitle = list[i].Title
			list[i].ActionItems[j].Status = normalizeStatus(list[i].ActionItems[j].Status)
			list[i].ActionItems[j].Priority = normalizePriority(list[i].ActionItems[j].Priority)
			if strings.TrimSpace(list[i].ActionItems[j].ProjectKey) == "" && strings.TrimSpace(list[i].ProjectKey) != "" {
				list[i].ActionItems[j].ProjectKey = strings.TrimSpace(list[i].ProjectKey)
			}
		}
	}
	sort.Slice(list, func(i, j int) bool {
		if list[i].UpdatedAt != list[j].UpdatedAt {
			return list[i].UpdatedAt > list[j].UpdatedAt
		}
		return list[i].MeetingDate > list[j].MeetingDate
	})
	return list, nil
}

// ListMeetings returns all stored meeting records sorted newest-first.
func ListMeetings(ctx context.Context, st *store.Store) ([]MeetingRecord, error) {
	recordsMu.RLock()
	defer recordsMu.RUnlock()
	return loadMeetingsFromStore(ctx, st)
}

// GetMeeting returns a single stored meeting record by ID.
func GetMeeting(ctx context.Context, st *store.Store, id string) (MeetingRecord, error) {
	cleanID := strings.TrimSpace(id)
	if cleanID == "" {
		return MeetingRecord{}, ErrMeetingNotFound
	}
	recordsMu.RLock()
	defer recordsMu.RUnlock()
	list, err := loadMeetingsFromStore(ctx, st)
	if err != nil {
		return MeetingRecord{}, err
	}
	for _, m := range list {
		if m.ID == cleanID {
			return m, nil
		}
	}
	return MeetingRecord{}, ErrMeetingNotFound
}

func (h *handler) loadMeetings(ctx context.Context) ([]MeetingRecord, error) {
	recordsMu.RLock()
	defer recordsMu.RUnlock()
	return loadMeetingsFromStore(ctx, h.store)
}

func (h *handler) saveMeeting(ctx context.Context, rec MeetingRecord) (MeetingRecord, error) {
	if h.store == nil {
		return MeetingRecord{}, errors.New("store unavailable")
	}
	now := time.Now().UTC().Format(time.RFC3339)
	rec.Title = strings.TrimSpace(rec.Title)
	if rec.Title == "" {
		rec.Title = "会议纪要 " + time.Now().Format("2006-01-02")
	}
	rec.MeetingDate = strings.TrimSpace(rec.MeetingDate)
	if rec.MeetingDate == "" {
		rec.MeetingDate = time.Now().Format("2006-01-02")
	}
	rec.ID = strings.TrimSpace(rec.ID)
	if rec.ID == "" {
		rec.ID = randomID("mtg")
	}
	rec.Participants = cleanStringList(rec.Participants)
	rec.ProjectKey = strings.TrimSpace(rec.ProjectKey)
	rec.Workspace = strings.TrimSpace(rec.Workspace)
	rec.Decisions = cleanStringList(rec.Decisions)
	rec.Risks = cleanStringList(rec.Risks)
	rec.Topics = cleanTopics(rec.Topics)
	rec.Summary = strings.TrimSpace(rec.Summary)
	rec.MinutesMarkdown = strings.TrimSpace(rec.MinutesMarkdown)
	if rec.CreatedAt == "" {
		rec.CreatedAt = now
	}
	rec.UpdatedAt = now

	cleanedSegs := make([]MeetingTranscriptSegment, 0, len(rec.Segments))
	for _, seg := range rec.Segments {
		txt := strings.TrimSpace(seg.Text)
		if txt == "" {
			continue
		}
		id := strings.TrimSpace(seg.ID)
		if id == "" {
			id = randomID("seg")
		}
		kind := seg.Kind
		if kind != "note" {
			kind = "speech"
		}
		cleanedSegs = append(cleanedSegs, MeetingTranscriptSegment{
			ID:         id,
			Timestamp:  strings.TrimSpace(seg.Timestamp),
			Seconds:    seg.Seconds,
			Speaker:    strings.TrimSpace(seg.Speaker),
			ClusterID:  strings.TrimSpace(seg.ClusterID),
			ProfileID:  strings.TrimSpace(seg.ProfileID),
			Track:      strings.TrimSpace(seg.Track),
			Text:       txt,
			Kind:       kind,
			Bookmarked: seg.Bookmarked,
		})
	}
	rec.Segments = cleanedSegs

	cleanedItems := make([]MeetingActionItem, 0, len(rec.ActionItems))
	for _, it := range rec.ActionItems {
		text := strings.TrimSpace(it.Text)
		if text == "" {
			continue
		}
		id := strings.TrimSpace(it.ID)
		if id == "" {
			id = randomID("act")
		}
		created := strings.TrimSpace(it.CreatedAt)
		if created == "" {
			created = now
		}
		ownership := normalizeOwnership(it.Ownership)
		trackInInbox := it.TrackInInbox
		if trackInInbox == nil && ownership == "others" {
			trackInInbox = boolPtr(false)
		}
		cleanedItems = append(cleanedItems, MeetingActionItem{
			ID:               id,
			MeetingID:        rec.ID,
			MeetingTitle:     rec.Title,
			Text:             text,
			Owner:            strings.TrimSpace(it.Owner),
			DueDate:          strings.TrimSpace(it.DueDate),
			Priority:         normalizePriority(it.Priority),
			Status:           normalizeStatus(it.Status),
			Ownership:        ownership,
			TrackInInbox:     trackInInbox,
			ProjectKey:       strings.TrimSpace(it.ProjectKey),
			Note:             strings.TrimSpace(it.Note),
			LinkedSessionKey: strings.TrimSpace(it.LinkedSessionKey),
			SourcePath:       strings.TrimSpace(it.SourcePath),
			ReminderAt:       strings.TrimSpace(it.ReminderAt),
			ReminderChannel:  strings.TrimSpace(it.ReminderChannel),
			ReminderTarget:   strings.TrimSpace(it.ReminderTarget),
			ReminderSentAt:   strings.TrimSpace(it.ReminderSentAt),
			Recurrence:       strings.TrimSpace(it.Recurrence),
			LastDecision:     strings.TrimSpace(it.LastDecision),
			LastDecisionNote: strings.TrimSpace(it.LastDecisionNote),
			LastDecisionAt:   strings.TrimSpace(it.LastDecisionAt),
			CreatedAt:        created,
			UpdatedAt:        now,
		})
	}
	rec.ActionItems = cleanedItems

	cleanedAtts := make([]MeetingAttachment, 0, len(rec.Attachments))
	seenAtt := make(map[string]bool, len(rec.Attachments))
	for _, att := range rec.Attachments {
		id := strings.TrimSpace(att.ID)
		url := strings.TrimSpace(att.URL)
		name := strings.TrimSpace(att.Name)
		if id == "" || name == "" || !strings.HasPrefix(url, "/api/v1/attachments/") || strings.Contains(url, "..") || seenAtt[id] {
			continue
		}
		seenAtt[id] = true
		created := strings.TrimSpace(att.CreatedAt)
		if created == "" {
			created = now
		}
		size := att.SizeBytes
		if size < 0 {
			size = 0
		}
		cleanedAtts = append(cleanedAtts, MeetingAttachment{
			ID:        id,
			Name:      name,
			MediaType: strings.TrimSpace(att.MediaType),
			URL:       url,
			SizeBytes: size,
			CreatedAt: created,
		})
	}
	rec.Attachments = cleanedAtts

	recordsMu.Lock()
	list, err := loadMeetingsFromStore(ctx, h.store)
	if err != nil {
		recordsMu.Unlock()
		return MeetingRecord{}, err
	}
	replaced := false
	wasCompletedWithMinutes := false
	for i := range list {
		if list[i].ID == rec.ID {
			if list[i].CreatedAt != "" {
				rec.CreatedAt = list[i].CreatedAt
			}
			existingDone := list[i].Completed != nil && *list[i].Completed
			existingSubstantive := strings.TrimSpace(list[i].Summary) != "" ||
				strings.TrimSpace(list[i].MinutesMarkdown) != "" ||
				len(list[i].ActionItems) > 0 ||
				len(list[i].Decisions) > 0
			if existingDone && existingSubstantive {
				wasCompletedWithMinutes = true
			}
			// Preserve completed=true once finalized unless caller explicitly overrides it.
			if rec.Completed == nil && existingDone {
				done := true
				rec.Completed = &done
			}
			list[i] = rec
			replaced = true
			break
		}
	}
	if !replaced {
		list = append([]MeetingRecord{rec}, list...)
	}
	sort.Slice(list, func(i, j int) bool {
		return list[i].UpdatedAt > list[j].UpdatedAt
	})
	if len(list) > maxStoredMeetings {
		list = list[:maxStoredMeetings]
	}
	if err := h.store.SetPreference(ctx, PrefMeetingsRecords, list, true); err != nil {
		recordsMu.Unlock()
		return MeetingRecord{}, err
	}
	recordsMu.Unlock()

	hasSubstantiveMinutes := rec.Summary != "" || rec.MinutesMarkdown != "" || len(rec.ActionItems) > 0 || len(rec.Decisions) > 0
	isCompleted := hasSubstantiveMinutes
	if rec.Completed != nil {
		isCompleted = *rec.Completed
	}
	if h.eventPub != nil && isCompleted && hasSubstantiveMinutes && !wasCompletedWithMinutes {
		evSummary := rec.Summary
		if evSummary == "" {
			evSummary = rec.MinutesMarkdown
		}
		if runes := []rune(evSummary); len(runes) > 600 {
			evSummary = string(runes[:600])
		}
		minutesBody := rec.MinutesMarkdown
		if runes := []rune(minutesBody); len(runes) > 2000 {
			minutesBody = string(runes[:2000])
		}
		actionLines := make([]string, 0, len(rec.ActionItems))
		for _, item := range rec.ActionItems {
			line := item.Text
			meta := make([]string, 0, 2)
			if item.Owner != "" {
				meta = append(meta, "负责人："+item.Owner)
			}
			if item.DueDate != "" {
				meta = append(meta, "截止："+item.DueDate)
			}
			if len(meta) > 0 {
				line += "（" + strings.Join(meta, "，") + "）"
			}
			actionLines = append(actionLines, line)
		}
		baseCtx := ctx
		if baseCtx == nil {
			baseCtx = context.Background()
		}
		pubCtx, pubCancel := context.WithTimeout(baseCtx, 2*time.Second)
		_ = h.eventPub.Publish(pubCtx, "meeting.completed", map[string]any{
			"meeting_id":           rec.ID,
			"id":                   rec.ID,
			"title":                rec.Title,
			"summary":              evSummary,
			"minutes_markdown":     minutesBody,
			"meeting_date":         rec.MeetingDate,
			"duration_seconds":     rec.DurationSeconds,
			"participants":         strings.Join(rec.Participants, "、"),
			"decisions":            strings.Join(rec.Decisions, "\n"),
			"risks":                strings.Join(rec.Risks, "\n"),
			"action_items_summary": strings.Join(actionLines, "\n"),
			"project_key":          rec.ProjectKey,
			"workspace":            rec.Workspace,
			"action":               "completed",
			"action_items_count":   len(rec.ActionItems),
		})
		pubCancel()
	}
	return rec, nil
}

func formatMeetingClock(sec int) string {
	if sec < 0 {
		sec = 0
	}
	h := sec / 3600
	m := (sec % 3600) / 60
	s := sec % 60
	if h > 0 {
		return fmt.Sprintf("%02d:%02d:%02d", h, m, s)
	}
	return fmt.Sprintf("%02d:%02d", m, s)
}

func buildTranscriptFromSegments(segs []MeetingTranscriptSegment) string {
	lines := make([]string, 0, len(segs))
	for _, s := range segs {
		txt := strings.TrimSpace(s.Text)
		if txt == "" {
			continue
		}
		ts := strings.TrimSpace(s.Timestamp)
		if ts == "" {
			ts = formatMeetingClock(s.Seconds)
		}
		prefix := "[" + ts + "]"
		if s.Kind == "note" {
			prefix += " [笔记]"
		}
		if s.Bookmarked {
			prefix += " [重点]"
		}
		if spk := strings.TrimSpace(s.Speaker); spk != "" {
			lines = append(lines, fmt.Sprintf("%s %s：%s", prefix, spk, txt))
		} else {
			lines = append(lines, fmt.Sprintf("%s %s", prefix, txt))
		}
	}
	return strings.Join(lines, "\n")
}

func sanitizeMeetingAttachments(atts []MeetingAttachment, now string) []MeetingAttachment {
	cleaned := make([]MeetingAttachment, 0, len(atts))
	seen := make(map[string]bool, len(atts))
	for _, att := range atts {
		id := strings.TrimSpace(att.ID)
		url := strings.TrimSpace(att.URL)
		name := strings.TrimSpace(att.Name)
		if id == "" || name == "" || !strings.HasPrefix(url, "/api/v1/attachments/") || strings.Contains(url, "..") || seen[id] {
			continue
		}
		seen[id] = true
		created := strings.TrimSpace(att.CreatedAt)
		if created == "" {
			created = now
		}
		size := att.SizeBytes
		if size < 0 {
			size = 0
		}
		cleaned = append(cleaned, MeetingAttachment{
			ID:        id,
			Name:      name,
			MediaType: strings.TrimSpace(att.MediaType),
			URL:       url,
			SizeBytes: size,
			CreatedAt: created,
		})
	}
	return cleaned
}

func mergeMeetingAttachments(existing, incoming []MeetingAttachment, now string) []MeetingAttachment {
	if len(incoming) == 0 {
		return existing
	}
	combined := make([]MeetingAttachment, 0, len(existing)+len(incoming))
	combined = append(combined, existing...)
	combined = append(combined, incoming...)
	return sanitizeMeetingAttachments(combined, now)
}

// AttachMeetingAttachment links a persisted attachment (such as a recorded WAV audio file)
// onto the canonical meeting record without clobbering transcript segments, minutes, or action items.
func AttachMeetingAttachment(ctx context.Context, st *store.Store, meetingID, title string, durationSec int, att MeetingAttachment) (MeetingRecord, error) {
	if st == nil {
		return MeetingRecord{}, errors.New("store unavailable")
	}
	if ctx == nil {
		ctx = context.Background()
	}
	now := time.Now().UTC().Format(time.RFC3339)
	cleaned := sanitizeMeetingAttachments([]MeetingAttachment{att}, now)
	if len(cleaned) == 0 {
		return MeetingRecord{}, errors.New("无效的会议附件")
	}
	return UpsertNativeRecording(ctx, st, MeetingRecord{
		ID:              meetingID,
		Title:           title,
		MeetingDate:     time.Now().Format("2006-01-02"),
		DurationSeconds: durationSec,
		Attachments:     cleaned,
	})
}

// UpsertNativeRecording merges a backend-owned native recording snapshot (live or finalized)
// into meetings:records under the canonical meeting ID without clobbering existing AI minutes,
// user-edited metadata, inline notes, or attachments.
func UpsertNativeRecording(ctx context.Context, st *store.Store, incoming MeetingRecord) (MeetingRecord, error) {
	if st == nil {
		return MeetingRecord{}, errors.New("store unavailable")
	}
	if ctx == nil {
		ctx = context.Background()
	}
	now := time.Now().UTC().Format(time.RFC3339)

	id := strings.TrimSpace(incoming.ID)
	if id == "" {
		id = randomID("mtg")
	}
	cleanedSegs := make([]MeetingTranscriptSegment, 0, len(incoming.Segments))
	for _, seg := range incoming.Segments {
		txt := strings.TrimSpace(seg.Text)
		if txt == "" {
			continue
		}
		segID := strings.TrimSpace(seg.ID)
		if segID == "" {
			segID = randomID("seg")
		}
		sec := seg.Seconds
		if sec < 0 {
			sec = 0
		}
		ts := strings.TrimSpace(seg.Timestamp)
		if ts == "" {
			ts = formatMeetingClock(sec)
		}
		kind := seg.Kind
		if kind != "note" {
			kind = "speech"
		}
		cleanedSegs = append(cleanedSegs, MeetingTranscriptSegment{
			ID:         segID,
			Timestamp:  ts,
			Seconds:    sec,
			Speaker:    strings.TrimSpace(seg.Speaker),
			ClusterID:  strings.TrimSpace(seg.ClusterID),
			ProfileID:  strings.TrimSpace(seg.ProfileID),
			Track:      strings.TrimSpace(seg.Track),
			Text:       txt,
			Kind:       kind,
			Bookmarked: seg.Bookmarked,
		})
	}
	cleanedAtts := sanitizeMeetingAttachments(incoming.Attachments, now)
	if len(cleanedSegs) == 0 && len(cleanedAtts) == 0 {
		return MeetingRecord{}, nil
	}

	inTitle := strings.TrimSpace(incoming.Title)
	if inTitle == "" {
		inTitle = "会议纪要 " + time.Now().Format("2006-01-02")
	}
	inDate := strings.TrimSpace(incoming.MeetingDate)
	if inDate == "" {
		inDate = time.Now().Format("2006-01-02")
	}

	recordsMu.Lock()
	defer recordsMu.Unlock()

	list, err := loadMeetingsFromStore(ctx, st)
	if err != nil {
		return MeetingRecord{}, err
	}

	var result MeetingRecord
	replaced := false
	for i := range list {
		if list[i].ID != id {
			continue
		}
		existing := list[i]
		if len(cleanedSegs) > 0 {
			mergedSegs := make([]MeetingTranscriptSegment, len(existing.Segments), len(existing.Segments)+len(cleanedSegs))
			copy(mergedSegs, existing.Segments)
			byID := make(map[string]int, len(mergedSegs))
			for idx, s := range mergedSegs {
				if s.ID != "" {
					byID[s.ID] = idx
				}
			}
			for _, seg := range cleanedSegs {
				if idx, ok := byID[seg.ID]; ok {
					cur := mergedSegs[idx]
					merged := seg
					if merged.Speaker == "" && cur.Speaker != "" {
						merged.Speaker = cur.Speaker
					}
					if merged.ClusterID == "" && cur.ClusterID != "" {
						merged.ClusterID = cur.ClusterID
					}
					if merged.ProfileID == "" && cur.ProfileID != "" {
						merged.ProfileID = cur.ProfileID
					}
					if cur.Bookmarked {
						merged.Bookmarked = true
					}
					mergedSegs[idx] = merged
				} else {
					byID[seg.ID] = len(mergedSegs)
					mergedSegs = append(mergedSegs, seg)
				}
			}
			existing.Segments = mergedSegs
			existing.Transcript = buildTranscriptFromSegments(mergedSegs)
		}
		if len(cleanedAtts) > 0 {
			existing.Attachments = mergeMeetingAttachments(existing.Attachments, cleanedAtts, now)
		}
		if incoming.DurationSeconds > existing.DurationSeconds {
			existing.DurationSeconds = incoming.DurationSeconds
		}
		if isGenericMeetingTitle(existing.Title) && !isGenericMeetingTitle(inTitle) {
			existing.Title = inTitle
		}
		if existing.Title == "" {
			existing.Title = inTitle
		}
		if existing.MeetingDate == "" {
			existing.MeetingDate = inDate
		}
		existing.UpdatedAt = now
		list[i] = existing
		result = existing
		replaced = true
		break
	}

	if !replaced {
		completed := false
		result = MeetingRecord{
			ID:              id,
			Title:           inTitle,
			MeetingDate:     inDate,
			DurationSeconds: incoming.DurationSeconds,
			Transcript:      buildTranscriptFromSegments(cleanedSegs),
			Segments:        cleanedSegs,
			Topics:          []MeetingTopic{},
			ActionItems:     []MeetingActionItem{},
			Attachments:     cleanedAtts,
			Completed:       &completed,
			CreatedAt:       now,
			UpdatedAt:       now,
		}
		list = append([]MeetingRecord{result}, list...)
	}

	sort.Slice(list, func(i, j int) bool {
		return list[i].UpdatedAt > list[j].UpdatedAt
	})
	if len(list) > maxStoredMeetings {
		list = list[:maxStoredMeetings]
	}
	if err := st.SetPreference(ctx, PrefMeetingsRecords, list, true); err != nil {
		return MeetingRecord{}, err
	}
	return result, nil
}

func (h *handler) deleteMeeting(ctx context.Context, id string) error {
	if h.store == nil {
		return errors.New("store unavailable")
	}
	id = strings.TrimSpace(id)
	if id == "" {
		return errors.New("缺少会议记录 id")
	}
	recordsMu.Lock()
	defer recordsMu.Unlock()
	list, err := loadMeetingsFromStore(ctx, h.store)
	if err != nil {
		return err
	}
	next := make([]MeetingRecord, 0, len(list))
	for _, rec := range list {
		if rec.ID != id {
			next = append(next, rec)
		}
	}
	return h.store.SetPreference(ctx, PrefMeetingsRecords, next, true)
}

// ListActionItems returns flattened meeting action items filtered by status ("all" | "open" | "done").
func ListActionItems(ctx context.Context, st *store.Store, statusFilter string) ([]MeetingActionItem, int, error) {
	recordsMu.RLock()
	list, err := loadMeetingsFromStore(ctx, st)
	recordsMu.RUnlock()
	if err != nil {
		return nil, 0, err
	}
	filter := strings.ToLower(strings.TrimSpace(statusFilter))
	items := make([]MeetingActionItem, 0)
	openCount := 0
	for _, m := range list {
		// Never flood personal Action Inbox or Open Loops with action items from a live
		// recording that is still in progress; wait until the meeting finishes.
		if m.Completed != nil && !*m.Completed {
			continue
		}
		for _, it := range m.ActionItems {
			if !isActionItemTrackedInInbox(it) {
				continue
			}
			stVal := normalizeStatus(it.Status)
			if stVal == "open" {
				openCount++
			}
			if filter == "open" && stVal != "open" {
				continue
			}
			if filter == "done" && stVal != "done" {
				continue
			}
			it.MeetingID = m.ID
			it.MeetingTitle = m.Title
			it.Status = stVal
			if strings.TrimSpace(it.ProjectKey) == "" && strings.TrimSpace(m.ProjectKey) != "" {
				it.ProjectKey = strings.TrimSpace(m.ProjectKey)
			}
			items = append(items, it)
		}
	}
	sort.SliceStable(items, func(i, j int) bool {
		if items[i].Status != items[j].Status {
			return items[i].Status == "open"
		}
		if items[i].DueDate != items[j].DueDate {
			if items[i].DueDate == "" {
				return false
			}
			if items[j].DueDate == "" {
				return true
			}
			return items[i].DueDate < items[j].DueDate
		}
		return items[i].UpdatedAt > items[j].UpdatedAt
	})
	return items, openCount, nil
}

func (h *handler) listActionItems(ctx context.Context, statusFilter string) ([]MeetingActionItem, int, error) {
	return ListActionItems(ctx, h.store, statusFilter)
}

// PatchActionItem updates a meeting action item by item_id (and optional meeting_id).
func PatchActionItem(ctx context.Context, st *store.Store, req ActionItemPatchRequest) (MeetingActionItem, *MeetingActionItem, error) {
	if st == nil {
		return MeetingActionItem{}, nil, errors.New("store unavailable")
	}
	meetingID := strings.TrimSpace(req.MeetingID)
	itemID := strings.TrimSpace(req.ItemID)
	if itemID == "" {
		return MeetingActionItem{}, nil, errors.New("缺少行动项 item_id")
	}
	var normReminderAt string
	if req.ReminderAt != nil {
		var err error
		normReminderAt, err = settingsapi.NormalizeTodoReminderAt(*req.ReminderAt)
		if err != nil {
			return MeetingActionItem{}, nil, err
		}
	}
	var normRecurrence string
	if req.Recurrence != nil {
		var err error
		normRecurrence, err = settingsapi.NormalizeTodoRecurrence(*req.Recurrence)
		if err != nil {
			return MeetingActionItem{}, nil, err
		}
	}

	recordsMu.Lock()
	defer recordsMu.Unlock()
	list, err := loadMeetingsFromStore(ctx, st)
	if err != nil {
		return MeetingActionItem{}, nil, err
	}
	nowTime := time.Now()
	now := nowTime.UTC().Format(time.RFC3339)
	for mi := range list {
		if meetingID != "" && list[mi].ID != meetingID {
			continue
		}
		for ai := range list[mi].ActionItems {
			if list[mi].ActionItems[ai].ID != itemID {
				continue
			}
			it := &list[mi].ActionItems[ai]
			prevStatus := normalizeStatus(it.Status)
			prevReminderAt := it.ReminderAt
			if req.Status != nil {
				it.Status = normalizeStatus(*req.Status)
			}
			if req.Text != nil && strings.TrimSpace(*req.Text) != "" {
				it.Text = strings.TrimSpace(*req.Text)
			}
			if req.Owner != nil {
				it.Owner = strings.TrimSpace(*req.Owner)
			}
			if req.DueDate != nil {
				it.DueDate = strings.TrimSpace(*req.DueDate)
			}
			if req.Priority != nil {
				it.Priority = normalizePriority(*req.Priority)
			}
			if req.Ownership != nil {
				it.Ownership = normalizeOwnership(*req.Ownership)
			}
			if req.TrackInInbox != nil {
				v := *req.TrackInInbox
				it.TrackInInbox = &v
				if v && it.Ownership == "others" {
					it.Ownership = "mine"
				} else if !v && it.Ownership == "" {
					it.Ownership = "others"
				}
			}
			if req.ProjectKey != nil {
				it.ProjectKey = strings.TrimSpace(*req.ProjectKey)
			}
			if req.Note != nil {
				it.Note = strings.TrimSpace(*req.Note)
			}
			if req.LinkedSessionKey != nil {
				it.LinkedSessionKey = strings.TrimSpace(*req.LinkedSessionKey)
			}
			if req.SourcePath != nil {
				it.SourcePath = strings.TrimSpace(*req.SourcePath)
			}
			if req.ReminderAt != nil {
				it.ReminderAt = normReminderAt
				if it.ReminderAt != prevReminderAt {
					it.ReminderSentAt = ""
				}
			}
			if req.ReminderChannel != nil {
				it.ReminderChannel = strings.TrimSpace(*req.ReminderChannel)
			}
			if req.ReminderTarget != nil {
				it.ReminderTarget = strings.TrimSpace(*req.ReminderTarget)
			}
			if req.Recurrence != nil {
				it.Recurrence = normRecurrence
			}
			it.MeetingID = list[mi].ID
			it.MeetingTitle = list[mi].Title
			it.UpdatedAt = now
			updated := *it

			var nextItem *MeetingActionItem
			if prevStatus == "open" && updated.Status == "done" && strings.TrimSpace(updated.Recurrence) != "" {
				baseDate := updated.DueDate
				if baseDate == "" {
					baseDate = nowTime.Format("2006-01-02")
				}
				nextDue := settingsapi.ComputeNextRecurrenceDate(baseDate, updated.Recurrence, nowTime)
				nextReminder := settingsapi.AdvanceReminderAt(updated.ReminderAt, baseDate, nextDue)
				spawned := MeetingActionItem{
					ID:               randomID("act"),
					MeetingID:        list[mi].ID,
					MeetingTitle:     list[mi].Title,
					Text:             updated.Text,
					Owner:            updated.Owner,
					DueDate:          nextDue,
					Priority:         updated.Priority,
					Status:           "open",
					Ownership:        updated.Ownership,
					TrackInInbox:     updated.TrackInInbox,
					ProjectKey:       updated.ProjectKey,
					Note:             updated.Note,
					LinkedSessionKey: updated.LinkedSessionKey,
					SourcePath:       updated.SourcePath,
					ReminderAt:       nextReminder,
					ReminderChannel:  updated.ReminderChannel,
					ReminderTarget:   updated.ReminderTarget,
					Recurrence:       updated.Recurrence,
					CreatedAt:        now,
					UpdatedAt:        now,
				}
				list[mi].ActionItems = append([]MeetingActionItem{spawned}, list[mi].ActionItems...)
				nextItem = &spawned
			}

			list[mi].UpdatedAt = now
			if err := st.SetPreference(ctx, PrefMeetingsRecords, list, true); err != nil {
				return MeetingActionItem{}, nil, err
			}
			return updated, nextItem, nil
		}
	}
	return MeetingActionItem{}, nil, ErrActionItemNotFound
}

func (h *handler) patchActionItem(ctx context.Context, req ActionItemPatchRequest) (MeetingActionItem, *MeetingActionItem, error) {
	return PatchActionItem(ctx, h.store, req)
}

// DeleteActionItem removes a meeting action item by item_id (and optional meeting_id).
func DeleteActionItem(ctx context.Context, st *store.Store, meetingID, itemID string) error {
	if st == nil {
		return errors.New("store unavailable")
	}
	meetingID = strings.TrimSpace(meetingID)
	itemID = strings.TrimSpace(itemID)
	if itemID == "" {
		return errors.New("缺少行动项 item_id")
	}
	recordsMu.Lock()
	defer recordsMu.Unlock()
	list, err := loadMeetingsFromStore(ctx, st)
	if err != nil {
		return err
	}
	now := time.Now().UTC().Format(time.RFC3339)
	for mi := range list {
		if meetingID != "" && list[mi].ID != meetingID {
			continue
		}
		for ai := range list[mi].ActionItems {
			if list[mi].ActionItems[ai].ID != itemID {
				continue
			}
			list[mi].ActionItems = append(list[mi].ActionItems[:ai], list[mi].ActionItems[ai+1:]...)
			list[mi].UpdatedAt = now
			return st.SetPreference(ctx, PrefMeetingsRecords, list, true)
		}
	}
	return ErrActionItemNotFound
}

func (h *handler) deleteActionItem(ctx context.Context, meetingID, itemID string) error {
	return DeleteActionItem(ctx, h.store, meetingID, itemID)
}

// FeedbackActionItem records a decision calibration on a meeting action item, updates its
// local status/priority, persists to office:todo_feedbacks, and optionally pushes silently to the command hub.
func FeedbackActionItem(
	ctx context.Context,
	st *store.Store,
	req ActionItemFeedbackRequest,
	source string,
	sessionSubmit func(context.Context, map[string]any) (map[string]any, error),
) (MeetingActionItem, settingsapi.TodoFeedbackRecord, string, string, error) {
	if st == nil {
		return MeetingActionItem{}, settingsapi.TodoFeedbackRecord{}, "", "", errors.New("store unavailable")
	}
	meetingID := strings.TrimSpace(req.MeetingID)
	itemID := strings.TrimSpace(req.ItemID)
	if itemID == "" {
		return MeetingActionItem{}, settingsapi.TodoFeedbackRecord{}, "", "", errors.New("缺少行动项 item_id")
	}
	decision, label, ok := settingsapi.NormalizeTodoDecision(req.Decision)
	if !ok {
		return MeetingActionItem{}, settingsapi.TodoFeedbackRecord{}, "", "", settingsapi.ErrTodoInvalidDecision
	}
	reason := strings.TrimSpace(req.Reason)
	if reason == "" {
		reason = strings.TrimSpace(req.Note)
	}
	applyEffect := true
	if req.ApplyTodoEffect != nil {
		applyEffect = *req.ApplyTodoEffect
	}
	cleanSource := strings.TrimSpace(source)
	if cleanSource == "" {
		cleanSource = "meeting_ui"
	}

	recordsMu.Lock()
	list, err := loadMeetingsFromStore(ctx, st)
	if err != nil {
		recordsMu.Unlock()
		return MeetingActionItem{}, settingsapi.TodoFeedbackRecord{}, "", "", err
	}
	now := time.Now().UTC().Format(time.RFC3339)
	var updated MeetingActionItem
	found := false
	for mi := range list {
		if meetingID != "" && list[mi].ID != meetingID {
			continue
		}
		for ai := range list[mi].ActionItems {
			if list[mi].ActionItems[ai].ID != itemID {
				continue
			}
			it := &list[mi].ActionItems[ai]
			it.LastDecision = decision
			it.LastDecisionNote = reason
			it.LastDecisionAt = now
			it.UpdatedAt = now
			if applyEffect {
				switch decision {
				case settingsapi.TodoDecisionFixInExecution:
					it.Priority = "low"
				case settingsapi.TodoDecisionOutOfScope:
					it.Status = "done"
				}
			}
			if reason != "" {
				tag := fmt.Sprintf("[校准·%s] %s", label, reason)
				if it.Note == "" {
					it.Note = tag
				} else if !strings.Contains(it.Note, tag) {
					it.Note = it.Note + "\n" + tag
				}
			}
			it.MeetingID = list[mi].ID
			it.MeetingTitle = list[mi].Title
			if strings.TrimSpace(it.ProjectKey) == "" && strings.TrimSpace(list[mi].ProjectKey) != "" {
				it.ProjectKey = strings.TrimSpace(list[mi].ProjectKey)
			}
			updated = *it
			list[mi].UpdatedAt = now
			found = true
			break
		}
		if found {
			break
		}
	}
	if !found {
		recordsMu.Unlock()
		return MeetingActionItem{}, settingsapi.TodoFeedbackRecord{}, "", "", ErrActionItemNotFound
	}
	if err := st.SetPreference(ctx, PrefMeetingsRecords, list, true); err != nil {
		recordsMu.Unlock()
		return MeetingActionItem{}, settingsapi.TodoFeedbackRecord{}, "", "", err
	}
	recordsMu.Unlock()

	projectLabel := updated.ProjectKey
	if projectLabel == "" && updated.MeetingTitle != "" {
		projectLabel = "会议·" + updated.MeetingTitle
	}
	fb, notified, notifyErr, fbErr := settingsapi.RecordExternalTodoFeedback(ctx, st, settingsapi.ExternalFeedbackInput{
		TodoID:           updated.ID,
		TodoText:         updated.Text,
		ProjectKey:       projectLabel,
		LinkedSessionKey: updated.LinkedSessionKey,
		SourcePath:       updated.SourcePath,
		Decision:         decision,
		Reason:           reason,
		Source:           cleanSource,
		NotifyHub:        req.NotifyHub,
		TargetSessionKey: req.TargetSessionKey,
	}, sessionSubmit)
	if fbErr != nil {
		return updated, settingsapi.TodoFeedbackRecord{}, "", "", fbErr
	}
	return updated, fb, notified, notifyErr, nil
}

func (h *handler) feedbackActionItem(ctx context.Context, req ActionItemFeedbackRequest) (MeetingActionItem, settingsapi.TodoFeedbackRecord, string, string, error) {
	return FeedbackActionItem(ctx, h.store, req, "meeting_ui", h.getSessionSubmitter())
}

// ClaimDueActionItemReminders atomically claims due open meeting action item reminders
// (marking reminder_sent_at for deduplication) so the shared reminder loop can push
// in-app and IM Bridge notifications.
func (h *handler) ClaimDueActionItemReminders(ctx context.Context, now time.Time) []settingsapi.OfficeTodoItem {
	if h == nil || h.store == nil {
		return nil
	}
	nowRFC3339 := now.UTC().Format(time.RFC3339)
	recordsMu.Lock()
	defer recordsMu.Unlock()
	list, err := loadMeetingsFromStore(ctx, h.store)
	if err != nil {
		return nil
	}
	var due []settingsapi.OfficeTodoItem
	changed := false
	for mi := range list {
		for ai := range list[mi].ActionItems {
			it := &list[mi].ActionItems[ai]
			if normalizeStatus(it.Status) != "open" || strings.TrimSpace(it.ReminderAt) == "" || strings.TrimSpace(it.ReminderSentAt) != "" {
				continue
			}
			remindAt, parseErr := time.Parse(time.RFC3339Nano, strings.TrimSpace(it.ReminderAt))
			if parseErr != nil {
				remindAt, parseErr = time.Parse(time.RFC3339, strings.TrimSpace(it.ReminderAt))
				if parseErr != nil {
					continue
				}
			}
			if !now.Before(remindAt) {
				it.ReminderSentAt = nowRFC3339
				it.UpdatedAt = nowRFC3339
				list[mi].UpdatedAt = nowRFC3339
				proj := strings.TrimSpace(it.ProjectKey)
				if proj == "" {
					proj = strings.TrimSpace(list[mi].ProjectKey)
				}
				if proj == "" && strings.TrimSpace(list[mi].Title) != "" {
					proj = "会议·" + strings.TrimSpace(list[mi].Title)
				}
				due = append(due, settingsapi.OfficeTodoItem{
					ID:               it.ID,
					Text:             it.Text,
					Status:           "open",
					Priority:         normalizePriority(it.Priority),
					DueDate:          it.DueDate,
					Owner:            it.Owner,
					ProjectKey:       proj,
					Note:             it.Note,
					LinkedSessionKey: it.LinkedSessionKey,
					SourcePath:       it.SourcePath,
					ReminderAt:       it.ReminderAt,
					ReminderChannel:  it.ReminderChannel,
					ReminderTarget:   it.ReminderTarget,
					ReminderSentAt:   it.ReminderSentAt,
					Recurrence:       it.Recurrence,
				})
				changed = true
			}
		}
	}
	if changed {
		if err := h.store.SetPreference(ctx, PrefMeetingsRecords, list, true); err != nil {
			return nil
		}
	}
	return due
}
