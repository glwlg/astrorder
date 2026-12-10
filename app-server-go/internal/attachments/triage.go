package attachments

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"astrorder.dev/app-server/internal/decision"
)

const (
	tagIndexFileName    = ".attachment-tags.json"
	maxPersistedTags    = 2000
	maxConcurrentTriage = 4
	triageCallTimeout   = 15 * time.Second
)

// AttachmentTagRecord stores multimodal visual classification and secret-exposure
// metadata generated asynchronously when an image attachment is saved.
type AttachmentTagRecord struct {
	AttachmentID       string  `json:"attachment_id"`
	Name               string  `json:"name"`
	MediaType          string  `json:"media_type"`
	Category           string  `json:"category"`
	CategoryLabel      string  `json:"category_label"`
	CategoryConfidence float64 `json:"category_confidence,omitempty"`
	PrivacyRisk        string  `json:"privacy_risk"`
	PrivacyConfidence  float64 `json:"privacy_confidence,omitempty"`
	HasClearSecret     bool    `json:"has_clear_secret"`
	NeedsAction        bool    `json:"needs_action"`
	Model              string  `json:"model,omitempty"`
	Channel            string  `json:"channel,omitempty"`
	TaggedAt           string  `json:"tagged_at"`
}

func isTriageableImage(mediaType string) bool {
	switch normalizeMediaType(mediaType) {
	case "image/png", "image/jpeg", "image/webp", "image/gif":
		return true
	default:
		return false
	}
}

func (h *Handler) tagIndexPath() string {
	return filepath.Join(h.root, tagIndexFileName)
}

func (h *Handler) loadTagIndex() {
	raw, err := os.ReadFile(h.tagIndexPath())
	if err != nil || len(raw) == 0 {
		return
	}
	var items []AttachmentTagRecord
	if err := json.Unmarshal(raw, &items); err != nil {
		return
	}
	h.tagsMu.Lock()
	defer h.tagsMu.Unlock()
	for _, item := range items {
		if id := strings.TrimSpace(item.AttachmentID); id != "" {
			h.tags[id] = item
		}
	}
}

func (h *Handler) persistTagRecord(rec AttachmentTagRecord) {
	h.tagsMu.Lock()
	h.tags[rec.AttachmentID] = rec
	all := make([]AttachmentTagRecord, 0, len(h.tags))
	for _, item := range h.tags {
		all = append(all, item)
	}
	sort.Slice(all, func(i, j int) bool {
		if all[i].TaggedAt != all[j].TaggedAt {
			return all[i].TaggedAt > all[j].TaggedAt
		}
		return all[i].AttachmentID > all[j].AttachmentID
	})
	if len(all) > maxPersistedTags {
		for _, drop := range all[maxPersistedTags:] {
			delete(h.tags, drop.AttachmentID)
		}
		all = all[:maxPersistedTags]
	}
	encoded, err := json.Marshal(all)
	h.tagsMu.Unlock()
	if err != nil {
		return
	}

	tmp, err := os.CreateTemp(h.root, ".attachment-tags-*.tmp")
	if err != nil {
		return
	}
	tmpName := tmp.Name()
	if _, err := tmp.Write(encoded); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
		return
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpName)
		return
	}
	_ = os.Rename(tmpName, h.tagIndexPath())
}

// GetTag returns the stored multimodal visual tag for an attachment if available.
func (h *Handler) GetTag(id string) (AttachmentTagRecord, bool) {
	h.tagsMu.RLock()
	defer h.tagsMu.RUnlock()
	rec, ok := h.tags[strings.TrimSpace(id)]
	return rec, ok
}

// ListTags returns stored visual attachment tags filtered by optional category / secret flag.
func (h *Handler) ListTags(category string, secretOnly bool, limit int) []AttachmentTagRecord {
	cat := strings.ToLower(strings.TrimSpace(category))
	if limit <= 0 {
		limit = 50
	}
	if limit > 500 {
		limit = 500
	}
	h.tagsMu.RLock()
	out := make([]AttachmentTagRecord, 0, len(h.tags))
	for _, item := range h.tags {
		if cat != "" && strings.ToLower(item.Category) != cat {
			continue
		}
		if secretOnly && !item.HasClearSecret {
			continue
		}
		out = append(out, item)
	}
	h.tagsMu.RUnlock()

	sort.Slice(out, func(i, j int) bool {
		if out[i].TaggedAt != out[j].TaggedAt {
			return out[i].TaggedAt > out[j].TaggedAt
		}
		return out[i].AttachmentID > out[j].AttachmentID
	})
	if len(out) > limit {
		out = out[:limit]
	}
	return out
}

// scheduleImageTriage launches a bounded, non-blocking background multimodal tagger
// after an image attachment has been durably saved.
func (h *Handler) scheduleImageTriage(id, name, mediaType, filePath string) {
	if h == nil || h.decisionStore == nil || !isTriageableImage(mediaType) {
		return
	}
	select {
	case h.triageSem <- struct{}{}:
	default:
		// Backpressure: skip tagging if worker pool is saturated rather than blocking uploads.
		return
	}
	go func() {
		defer func() { <-h.triageSem }()
		ctx, cancel := context.WithTimeout(context.Background(), triageCallTimeout)
		defer cancel()

		verdict, err := decision.EvaluateImageTriage(ctx, h.decisionStore, decision.ImageTriageRequest{
			Source:     "attachment",
			Channel:    "upload",
			FileName:   name,
			Images:     []decision.ImageInput{{MediaType: mediaType, FilePath: filePath}},
			HTTPClient: h.httpClient,
		})
		if err != nil || verdict == nil {
			return
		}
		rec := AttachmentTagRecord{
			AttachmentID:       id,
			Name:               name,
			MediaType:          mediaType,
			Category:           verdict.Category,
			CategoryLabel:      verdict.CategoryLabel,
			CategoryConfidence: verdict.CategoryConfidence,
			PrivacyRisk:        verdict.PrivacyRisk,
			PrivacyConfidence:  verdict.PrivacyConfidence,
			HasClearSecret:     verdict.HasClearSecret,
			NeedsAction:        verdict.NeedsAction,
			Model:              verdict.Model,
			Channel:            verdict.Channel,
			TaggedAt:           time.Now().UTC().Format(time.RFC3339Nano),
		}
		h.persistTagRecord(rec)

		if h.publisher != nil {
			_ = h.publisher.Publish(ctx, "attachment.tagged", map[string]any{
				"id":                  rec.AttachmentID,
				"name":                rec.Name,
				"media_type":          rec.MediaType,
				"category":            rec.Category,
				"category_label":      rec.CategoryLabel,
				"category_confidence": rec.CategoryConfidence,
				"privacy_risk":        rec.PrivacyRisk,
				"has_clear_secret":    rec.HasClearSecret,
				"needs_action":        rec.NeedsAction,
				"model":               rec.Model,
				"tagged_at":           rec.TaggedAt,
			})
		}
	}()
}

func (h *Handler) handleGetTag(w http.ResponseWriter, r *http.Request, id string) error {
	record, err := h.store.GetAttachment(r.Context(), id)
	if err != nil {
		return &Error{Status: 500, Detail: "Failed to read attachment metadata", Err: err}
	}
	if record == nil {
		return &Error{Status: 404, Detail: "Attachment was not found"}
	}
	tag, ok := h.GetTag(id)
	if !ok {
		writeJSON(w, http.StatusOK, map[string]any{
			"id":     id,
			"tagged": false,
		})
		return nil
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"id":     id,
		"tagged": true,
		"tag":    tag,
	})
	return nil
}

func (h *Handler) handleListTags(w http.ResponseWriter, r *http.Request) error {
	q := r.URL.Query()
	category := q.Get("category")
	secretOnly := q.Get("secret_only") == "1" || strings.EqualFold(q.Get("secret_only"), "true")
	limit := 50
	if raw := strings.TrimSpace(q.Get("limit")); raw != "" {
		if n, err := strconv.Atoi(raw); err == nil && n > 0 {
			limit = n
		}
	}
	items := h.ListTags(category, secretOnly, limit)
	writeJSON(w, http.StatusOK, map[string]any{
		"items": items,
		"count": len(items),
	})
	return nil
}
