package sessions

import (
	"net"
	"net/http"
	"sort"
	"strings"
	"sync"
	"time"
)

// ActiveViewer describes a live client device currently viewing a specific session,
// enabling cross-device Handoff banners between Desktop and Mobile without extra polling.
type ActiveViewer struct {
	ClientID     string `json:"client_id"`
	DeviceLabel  string `json:"device_label"`
	AgentID      string `json:"agent_id"`
	SessionID    string `json:"session_id"`
	SessionTitle string `json:"session_title,omitempty"`
	IsLocal      bool   `json:"is_local"`
	UpdatedAt    string `json:"updated_at"`
}

type viewerLeaseRecord struct {
	viewer  ActiveViewer
	expires time.Time
	touched time.Time
}

// Viewing is separate from native ownership. A disappearing client expires
// naturally; one tab cannot release another tab's protection.
type viewLeases struct {
	mu           sync.Mutex
	until        map[string]time.Time
	keyGen       map[string]uint64
	gen          uint64
	viewers      map[string]viewerLeaseRecord
	lastKey      string
	lastAt       time.Time
	lastLocalKey string
	lastLocalAt  time.Time
}

func (v *viewLeases) touch(key string, now time.Time) {
	v.touchWithLocality(key, now, false)
}

func (v *viewLeases) touchWithLocality(key string, now time.Time, isLocal bool) {
	v.touchWithDevice(key, now, isLocal, "", "", "")
}

func (v *viewLeases) touchWithDevice(key string, now time.Time, isLocal bool, clientID, deviceLabel, sessionTitle string) {
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.until == nil {
		v.until = make(map[string]time.Time)
	}
	if v.keyGen == nil {
		v.keyGen = make(map[string]uint64)
	}
	for k, t := range v.until {
		if !t.After(now) {
			delete(v.until, k)
			delete(v.keyGen, k)
		}
	}
	expires := now.Add(90 * time.Second)
	v.until[key] = expires
	v.gen++
	v.keyGen[key] = v.gen
	v.lastKey = key
	v.lastAt = now
	if isLocal {
		v.lastLocalKey = key
		v.lastLocalAt = now
	}

	cid := strings.TrimSpace(clientID)
	if cid != "" {
		if len(cid) > 96 {
			cid = cid[:96]
		}
		if v.viewers == nil {
			v.viewers = make(map[string]viewerLeaseRecord)
		}
		for k, rec := range v.viewers {
			if !rec.expires.After(now) {
				delete(v.viewers, k)
			}
		}
		parts := strings.SplitN(key, "::", 2)
		if len(parts) == 2 && strings.TrimSpace(parts[0]) != "" && strings.TrimSpace(parts[1]) != "" {
			label := strings.TrimSpace(deviceLabel)
			if label == "" {
				if isLocal {
					label = "桌面端"
				} else {
					label = "移动端"
				}
			}
			if len(label) > 64 {
				label = label[:64]
			}
			title := strings.TrimSpace(sessionTitle)
			if len(title) > 120 {
				title = title[:120]
			}
			v.viewers[cid] = viewerLeaseRecord{
				viewer: ActiveViewer{
					ClientID:     cid,
					DeviceLabel:  label,
					AgentID:      strings.TrimSpace(parts[0]),
					SessionID:    strings.TrimSpace(parts[1]),
					SessionTitle: title,
					IsLocal:      isLocal,
					UpdatedAt:    now.UTC().Format(time.RFC3339),
				},
				expires: expires,
				touched: now,
			}
		}
	}
}

func (v *viewLeases) active(key string, now time.Time) bool {
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.until[key].After(now)
}

// checkInactiveAndGen atomically verifies that key has no active lease at now
// and returns its monotonic renewal generation without holding v.mu across I/O.
func (v *viewLeases) checkInactiveAndGen(key string, now time.Time) (uint64, bool) {
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.until[key].After(now) {
		return 0, false
	}
	return v.keyGen[key], true
}

func (v *viewLeases) activeViewers(now time.Time) []ActiveViewer {
	v.mu.Lock()
	defer v.mu.Unlock()
	if len(v.viewers) == 0 {
		return nil
	}
	records := make([]viewerLeaseRecord, 0, len(v.viewers))
	for k, rec := range v.viewers {
		if !rec.expires.After(now) {
			delete(v.viewers, k)
			continue
		}
		records = append(records, rec)
	}
	if len(records) == 0 {
		return nil
	}
	sort.Slice(records, func(i, j int) bool {
		return records[i].touched.After(records[j].touched)
	})
	out := make([]ActiveViewer, 0, len(records))
	for _, rec := range records {
		out = append(out, rec.viewer)
	}
	return out
}

func (v *viewLeases) latest(now time.Time) (agentID, sessionID string, at time.Time) {
	v.mu.Lock()
	defer v.mu.Unlock()
	pick := func(key string, touched time.Time) (string, string, time.Time, bool) {
		if key == "" || !v.until[key].After(now) {
			return "", "", time.Time{}, false
		}
		parts := strings.SplitN(key, "::", 2)
		if len(parts) != 2 || strings.TrimSpace(parts[1]) == "" {
			return "", "", time.Time{}, false
		}
		return strings.TrimSpace(parts[0]), strings.TrimSpace(parts[1]), touched, true
	}
	// Prefer a live local desktop viewer over a remote mobile PWA viewer when binding local bridges.
	if aid, sid, touched, ok := pick(v.lastLocalKey, v.lastLocalAt); ok {
		return aid, sid, touched
	}
	if aid, sid, touched, ok := pick(v.lastKey, v.lastAt); ok {
		return aid, sid, touched
	}
	return "", "", time.Time{}
}

// ActiveViewingSession returns the most recently viewed chat session with an active lease.
func (h *Handler) ActiveViewingSession() (agentID, sessionID string, at time.Time) {
	return h.views.latest(time.Now())
}

func isLoopbackClientRequest(r *http.Request) bool {
	if r == nil {
		return false
	}
	if strings.TrimSpace(r.Header.Get("X-Forwarded-For")) != "" {
		return false
	}
	host := strings.TrimSpace(r.RemoteAddr)
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	ip := net.ParseIP(strings.Trim(host, "[]"))
	return ip != nil && ip.IsLoopback()
}

func (h *Handler) handleViewLease(w http.ResponseWriter, r *http.Request, sid string) {
	aid := r.URL.Query().Get("agent_id")
	if aid == "" {
		writeJSONError(w, 422, "缺少 Agent 标识")
		return
	}
	row, err := h.store.GetSession(r.Context(), aid, sid)
	if err != nil {
		writeJSONError(w, 500, "无法读取会话")
		return
	}
	if row == nil {
		writeJSONError(w, 404, "会话不存在")
		return
	}
	clientID := strings.TrimSpace(r.URL.Query().Get("client_id"))
	if clientID == "" {
		clientID = strings.TrimSpace(r.Header.Get("X-Astrorder-Client-ID"))
	}
	deviceLabel := strings.TrimSpace(r.URL.Query().Get("device_label"))
	if deviceLabel == "" {
		deviceLabel = strings.TrimSpace(r.Header.Get("X-Astrorder-Device-Label"))
	}
	sessionTitle, _ := row["title"].(string)
	h.views.touchWithDevice(aid+"::"+sid, time.Now(), isLoopbackClientRequest(r), clientID, deviceLabel, sessionTitle)
	writeJSON(w, 200, map[string]any{"ok": true, "expires_in_seconds": 90})
}
