package sessions

import (
	"context"
	"database/sql"
	"encoding/json"
	"net/http"
	"sort"
	"strings"

	"astrorder.dev/app-server/internal/store"
)

const (
	sessionReadMarkersPrefKey   = "session_read_markers"
	sessionReadMarkersEventType = "session.read_markers"
	maxSessionReadMarkers       = 2000
	maxReadMarkerKeyLen         = 512
	maxReadMarkersPerRequest    = 500
)

// SessionReadMarker records the latest acknowledged notification for one session
// so unread state stays synchronized across desktop, mobile PWA, and browser tabs.
type SessionReadMarker struct {
	NoticeKey string `json:"notice_key"`
	Cursor    int64  `json:"cursor,omitempty"`
}

func decodeSessionReadMarkers(raw any) map[string]SessionReadMarker {
	out := make(map[string]SessionReadMarker)
	obj, ok := raw.(map[string]any)
	if !ok || obj == nil {
		return out
	}
	for sessionKey, value := range obj {
		key := strings.TrimSpace(sessionKey)
		if key == "" || len(key) > maxReadMarkerKeyLen {
			continue
		}
		marker, ok := parseSessionReadMarker(value)
		if !ok {
			continue
		}
		out[key] = marker
	}
	return out
}

func parseSessionReadMarker(raw any) (SessionReadMarker, bool) {
	switch v := raw.(type) {
	case string:
		noticeKey := strings.TrimSpace(v)
		if noticeKey == "" || len(noticeKey) > maxReadMarkerKeyLen {
			return SessionReadMarker{}, false
		}
		return SessionReadMarker{NoticeKey: noticeKey}, true
	case map[string]any:
		noticeKey, _ := v["notice_key"].(string)
		noticeKey = strings.TrimSpace(noticeKey)
		if noticeKey == "" || len(noticeKey) > maxReadMarkerKeyLen {
			return SessionReadMarker{}, false
		}
		var cursor int64
		switch c := v["cursor"].(type) {
		case float64:
			if c > 0 {
				cursor = int64(c)
			}
		case int64:
			if c > 0 {
				cursor = c
			}
		case int:
			if c > 0 {
				cursor = int64(c)
			}
		case json.Number:
			if n, err := c.Int64(); err == nil && n > 0 {
				cursor = n
			}
		}
		return SessionReadMarker{NoticeKey: noticeKey, Cursor: cursor}, true
	default:
		return SessionReadMarker{}, false
	}
}

func shouldAdvanceReadMarker(cur SessionReadMarker, exists bool, inc SessionReadMarker) bool {
	if inc.NoticeKey == "" {
		return false
	}
	if !exists {
		return true
	}
	// Never regress a marker with a known newer cursor to an older cursor.
	if cur.Cursor > 0 && inc.Cursor > 0 && inc.Cursor < cur.Cursor {
		return false
	}
	// If current has a known cursor and incoming has no cursor, only skip if already different/newer.
	if cur.Cursor > 0 && inc.Cursor == 0 {
		return false
	}
	if inc.Cursor > cur.Cursor {
		return true
	}
	return inc.NoticeKey != cur.NoticeKey
}

func pruneSessionReadMarkers(markers map[string]SessionReadMarker) {
	if len(markers) <= maxSessionReadMarkers {
		return
	}
	type pair struct {
		key    string
		cursor int64
	}
	items := make([]pair, 0, len(markers))
	for k, v := range markers {
		items = append(items, pair{key: k, cursor: v.Cursor})
	}
	sort.Slice(items, func(i, j int) bool {
		if items[i].cursor != items[j].cursor {
			return items[i].cursor > items[j].cursor
		}
		return items[i].key < items[j].key
	})
	for i := maxSessionReadMarkers; i < len(items); i++ {
		delete(markers, items[i].key)
	}
}

// ReadSessionReadMarkers returns all persisted cross-device session read watermarks.
func ReadSessionReadMarkers(ctx context.Context, st *store.Store) (map[string]SessionReadMarker, error) {
	if st == nil {
		return map[string]SessionReadMarker{}, nil
	}
	pref, err := st.GetPreference(ctx, sessionReadMarkersPrefKey)
	if err != nil {
		return nil, err
	}
	if !pref.Exists || pref.Value == nil {
		return map[string]SessionReadMarker{}, nil
	}
	return decodeSessionReadMarkers(pref.Value), nil
}

// MergeSessionReadMarkers atomically merges incoming read watermarks into SQLite without
// regressing newer cursors from concurrent devices, returning the full map and changed delta.
func MergeSessionReadMarkers(ctx context.Context, st *store.Store, incoming map[string]SessionReadMarker) (map[string]SessionReadMarker, map[string]SessionReadMarker, error) {
	if st == nil {
		return map[string]SessionReadMarker{}, map[string]SessionReadMarker{}, nil
	}
	merged := make(map[string]SessionReadMarker)
	delta := make(map[string]SessionReadMarker)
	err := st.WithTx(ctx, func(tx *sql.Tx) error {
		var rawStr string
		scanErr := tx.QueryRowContext(ctx, `SELECT value FROM workspace_preferences WHERE "key"=?`, sessionReadMarkersPrefKey).Scan(&rawStr)
		if scanErr != nil && scanErr != sql.ErrNoRows {
			return scanErr
		}
		if scanErr == nil && strings.TrimSpace(rawStr) != "" {
			var decoded any
			dec := json.NewDecoder(strings.NewReader(rawStr))
			dec.UseNumber()
			if err := dec.Decode(&decoded); err == nil {
				merged = decodeSessionReadMarkers(decoded)
			}
		}

		for sessionKey, marker := range incoming {
			key := strings.TrimSpace(sessionKey)
			if key == "" || len(key) > maxReadMarkerKeyLen {
				continue
			}
			marker.NoticeKey = strings.TrimSpace(marker.NoticeKey)
			if marker.NoticeKey == "" || len(marker.NoticeKey) > maxReadMarkerKeyLen {
				continue
			}
			if marker.Cursor < 0 {
				marker.Cursor = 0
			}
			cur, exists := merged[key]
			if !shouldAdvanceReadMarker(cur, exists, marker) {
				continue
			}
			merged[key] = marker
			delta[key] = marker
		}

		if len(delta) == 0 {
			return nil
		}
		pruneSessionReadMarkers(merged)
		encoded, err := json.Marshal(merged)
		if err != nil {
			return err
		}
		_, err = tx.ExecContext(
			ctx,
			`INSERT INTO workspace_preferences("key",value) VALUES(?,?) ON CONFLICT("key") DO UPDATE SET value=excluded.value`,
			sessionReadMarkersPrefKey,
			string(encoded),
		)
		return err
	})
	if err != nil {
		return nil, nil, err
	}
	return merged, delta, nil
}

func (h *Handler) handleGetReadMarkers(w http.ResponseWriter, r *http.Request) {
	markers, err := ReadSessionReadMarkers(r.Context(), h.store)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, "Failed to read session read markers: "+err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"markers": markers})
}

func (h *Handler) handleUpsertReadMarkers(w http.ResponseWriter, r *http.Request) {
	var body map[string]any
	if err := decodeJSON(r.Body, &body); err != nil || body == nil {
		writeJSONError(w, http.StatusUnprocessableEntity, "Invalid request")
		return
	}

	incoming := make(map[string]SessionReadMarker)
	if rawMarkers, ok := body["markers"].(map[string]any); ok && rawMarkers != nil {
		if len(rawMarkers) > maxReadMarkersPerRequest {
			writeJSONError(w, http.StatusUnprocessableEntity, "Too many read markers in one request")
			return
		}
		for k, v := range rawMarkers {
			if marker, ok := parseSessionReadMarker(v); ok {
				key := strings.TrimSpace(k)
				if key != "" && len(key) <= maxReadMarkerKeyLen {
					incoming[key] = marker
				}
			}
		}
	} else if aid, okA := body["agent_id"].(string); okA {
		sid, _ := body["session_id"].(string)
		aid = strings.TrimSpace(aid)
		sid = strings.TrimSpace(sid)
		if aid != "" && sid != "" {
			if marker, ok := parseSessionReadMarker(body); ok {
				incoming[aid+"::"+sid] = marker
			}
		}
	}

	merged, delta, err := MergeSessionReadMarkers(r.Context(), h.store, incoming)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, "Failed to save session read markers: "+err.Error())
		return
	}
	if len(delta) > 0 {
		h.publishEvent(r.Context(), sessionReadMarkersEventType, map[string]any{
			"markers": delta,
		})
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"markers": merged,
		"updated": delta,
	})
}
