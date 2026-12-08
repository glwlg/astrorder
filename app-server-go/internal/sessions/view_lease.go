package sessions

import (
	"net"
	"net/http"
	"strings"
	"sync"
	"time"
)

// Viewing is separate from native ownership. A disappearing client expires
// naturally; one tab cannot release another tab's protection.
type viewLeases struct {
	mu           sync.Mutex
	until        map[string]time.Time
	lastKey      string
	lastAt       time.Time
	lastLocalKey string
	lastLocalAt  time.Time
}

func (v *viewLeases) touch(key string, now time.Time) {
	v.touchWithLocality(key, now, false)
}

func (v *viewLeases) touchWithLocality(key string, now time.Time, isLocal bool) {
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.until == nil {
		v.until = make(map[string]time.Time)
	}
	for k, t := range v.until {
		if !t.After(now) {
			delete(v.until, k)
		}
	}
	v.until[key] = now.Add(90 * time.Second)
	v.lastKey = key
	v.lastAt = now
	if isLocal {
		v.lastLocalKey = key
		v.lastLocalAt = now
	}
}

func (v *viewLeases) active(key string, now time.Time) bool {
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.until[key].After(now)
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
	h.views.touchWithLocality(aid+"::"+sid, time.Now(), isLoopbackClientRequest(r))
	writeJSON(w, 200, map[string]any{"ok": true, "expires_in_seconds": 90})
}
