package shell

import (
	"fmt"
	"net/url"
	"runtime"
	"strings"
	"time"

	"github.com/egoist/mygo"

	"astrorder.dev/mygo/internal/state"
)

// Testable OS notification dispatch hook (defaults to mygo.NewNotification when App is ready).
var sendDesktopNotificationFn = func(opts mygo.NotificationOptions) error {
	if runtime.GOOS == "js" || !mygo.App.IsReady() || !mygo.NotificationsSupported() {
		return nil
	}
	n := mygo.NewNotification(opts)
	return n.Show()
}

// NotificationTarget describes a parsed deep-link destination from a native OS notification
// click, CLI --notification flag, second-instance activation, or embedded WebView navigation.
type NotificationTarget struct {
	Route     state.Route
	SubTab    string
	AgentID   string
	SessionID string
	GroupID   string
	MeetingID string
	PluginID  string
	FocusOnly bool
}

// IsEmpty reports whether the target contains no routable action.
func (t NotificationTarget) IsEmpty() bool {
	return !t.FocusOnly &&
		t.Route == "" &&
		t.AgentID == "" &&
		t.SessionID == "" &&
		t.GroupID == "" &&
		t.MeetingID == ""
}

// ExtractNotificationArg scans CLI arguments (cold launch or OnSecondInstance) for
// --notification <value>, --notification=<value>, or positional astrorder:// / astrorder-notice-*:// URIs.
func ExtractNotificationArg(args []string) string {
	for i := 0; i < len(args); i++ {
		arg := strings.TrimSpace(args[i])
		if arg == "" {
			continue
		}
		if arg == "--notification" && i+1 < len(args) {
			if val := strings.TrimSpace(args[i+1]); val != "" {
				return val
			}
			continue
		}
		if strings.HasPrefix(arg, "--notification=") {
			if val := strings.TrimSpace(strings.TrimPrefix(arg, "--notification=")); val != "" {
				return val
			}
			continue
		}
		low := strings.ToLower(arg)
		if strings.HasPrefix(low, "astrorder-notice-") || strings.HasPrefix(low, "astrorder://") {
			return arg
		}
	}
	return ""
}

// EncodeNotificationID encodes a routable notification target into a compact ID string
// suitable for mygo.NotificationOptions.ID and mygo.App.OnNotificationClick.
func EncodeNotificationID(kind, a, b string) string {
	k := strings.ToLower(strings.TrimSpace(kind))
	a = strings.TrimSpace(a)
	b = strings.TrimSpace(b)
	switch k {
	case "session", "approval":
		if a != "" && b != "" {
			return k + ":" + a + "::" + b
		}
	case "group":
		if a != "" {
			return "group:" + a
		}
	case "meeting":
		if a != "" {
			return "meeting:" + a
		}
	case "noosphere":
		return "noosphere:" + a
	case "inbox":
		return "inbox:"
	case "settings":
		return "settings:" + a
	}
	if a != "" {
		return k + ":" + a
	}
	return k
}

// ParseNotificationDeepLink parses structured notification IDs ("session:aid::sid",
// "approval:aid::sid", "group:gid", "meeting:mid", "inbox:", "noosphere:tab"),
// custom protocol URIs ("astrorder-notice-<hash>://open?path=...", "astrorder://..."),
// and relative app paths ("/chat/<sid>?agent_id=<aid>", "/groups/<gid>", "/meetings/<mid>").
func ParseNotificationDeepLink(raw string) (NotificationTarget, bool) {
	s := strings.TrimSpace(raw)
	if s == "" || len(s) > 4096 || strings.ContainsAny(s, "\r\n\x00") {
		return NotificationTarget{}, false
	}

	// 1. Custom URL scheme: astrorder-notice-<hash>://open?path=... or astrorder://<path>
	if strings.Contains(s, "://") {
		u, err := url.Parse(s)
		if err != nil {
			return NotificationTarget{}, false
		}
		scheme := strings.ToLower(strings.TrimSpace(u.Scheme))
		if strings.HasPrefix(scheme, "astrorder-notice-") {
			if p := strings.TrimSpace(u.Query().Get("path")); p != "" {
				return parseRelativeDeepLinkPath(p)
			}
			return NotificationTarget{}, false
		}
		if scheme == "astrorder" {
			if p := strings.TrimSpace(u.Query().Get("path")); p != "" {
				return parseRelativeDeepLinkPath(p)
			}
			host := strings.TrimSpace(u.Host)
			pathPart := strings.TrimPrefix(u.Path, "/")
			combined := "/" + host
			if pathPart != "" {
				if host != "" {
					combined += "/" + pathPart
				} else {
					combined = "/" + pathPart
				}
			}
			if u.RawQuery != "" {
				combined += "?" + u.RawQuery
			}
			return parseRelativeDeepLinkPath(combined)
		}
		return NotificationTarget{}, false
	}

	// 2. Relative app path ("/chat/...", "/groups/...", "/meetings/...", "/settings?tab=...")
	if strings.HasPrefix(s, "/") {
		return parseRelativeDeepLinkPath(s)
	}

	// 3. Structured notification ID ("session:aid::sid", "group:gid", "meeting:mid", etc.)
	kind, rest, hasColon := strings.Cut(s, ":")
	if !hasColon {
		return NotificationTarget{}, false
	}
	kind = strings.ToLower(strings.TrimSpace(kind))
	rest = strings.TrimSpace(rest)
	switch kind {
	case "session", "approval":
		if aid, sid, ok := strings.Cut(rest, "::"); ok && strings.TrimSpace(aid) != "" && strings.TrimSpace(sid) != "" {
			return NotificationTarget{
				Route:     state.RouteChat,
				AgentID:   strings.TrimSpace(aid),
				SessionID: strings.TrimSpace(sid),
			}, true
		}
		if kind == "approval" {
			return NotificationTarget{Route: state.RouteInbox}, true
		}
	case "group":
		if rest != "" {
			return NotificationTarget{
				Route:   state.RouteCollab,
				SubTab:  state.CollabTabGroups,
				GroupID: rest,
			}, true
		}
	case "meeting":
		return NotificationTarget{
			Route:     state.RouteMeetings,
			SubTab:    rest,
			MeetingID: rest,
		}, true
	case "inbox", "todos":
		return NotificationTarget{Route: state.RouteInbox}, true
	case "noosphere":
		tab := rest
		if tab == "" {
			tab = state.NoosphereTabPulse
		}
		return NotificationTarget{Route: state.RouteNoosphere, SubTab: tab}, true
	case "settings":
		tab := rest
		if tab == "" {
			tab = state.SettingsTabGeneral
		}
		return NotificationTarget{Route: state.RouteSettings, SubTab: tab}, true
	case "test":
		return NotificationTarget{FocusOnly: true}, true
	}
	return NotificationTarget{}, false
}

func parseRelativeDeepLinkPath(rawPath string) (NotificationTarget, bool) {
	u, err := url.Parse(strings.TrimSpace(rawPath))
	if err != nil || u.IsAbs() || u.Host != "" || strings.ContainsAny(rawPath, "\r\n\x00\\") {
		return NotificationTarget{}, false
	}
	cleanPath := strings.TrimPrefix(strings.TrimSpace(u.Path), "/")
	if cleanPath == "" {
		return NotificationTarget{Route: state.RouteChat}, true
	}
	segs := strings.Split(cleanPath, "/")
	for _, seg := range segs {
		if seg == "." || seg == ".." {
			return NotificationTarget{}, false
		}
	}
	q := u.Query()
	head := strings.ToLower(strings.TrimSpace(segs[0]))

	switch head {
	case "chat", "sessions":
		sid := ""
		if len(segs) >= 2 {
			sid = strings.TrimSpace(segs[1])
		}
		if sid == "" {
			sid = strings.TrimSpace(q.Get("session_id"))
		}
		aid := strings.TrimSpace(q.Get("agent_id"))
		return NotificationTarget{
			Route:     state.RouteChat,
			AgentID:   aid,
			SessionID: sid,
		}, true
	case "groups":
		gid := ""
		if len(segs) >= 2 {
			gid = strings.TrimSpace(segs[1])
		}
		return NotificationTarget{
			Route:   state.RouteCollab,
			SubTab:  state.CollabTabGroups,
			GroupID: gid,
		}, true
	case "meetings":
		mid := ""
		if len(segs) >= 2 {
			mid = strings.TrimSpace(segs[1])
		}
		if mid == "" {
			mid = strings.TrimSpace(q.Get("meeting_id"))
		}
		if mid == "" {
			mid = strings.TrimSpace(q.Get("id"))
		}
		return NotificationTarget{
			Route:     state.RouteMeetings,
			SubTab:    mid,
			MeetingID: mid,
		}, true
	case "inbox", "todos", "approvals":
		return NotificationTarget{Route: state.RouteInbox}, true
	case "noosphere", "mobile":
		sub := state.NoosphereTabPulse
		if head == "mobile" && len(segs) >= 2 && strings.EqualFold(segs[1], "noosphere") {
			if len(segs) >= 3 && strings.TrimSpace(segs[2]) != "" {
				sub = strings.TrimSpace(segs[2])
			}
		} else if len(segs) >= 2 && strings.TrimSpace(segs[1]) != "" {
			sub = strings.TrimSpace(segs[1])
		}
		if tab := strings.TrimSpace(q.Get("tab")); tab != "" {
			sub = tab
		}
		return NotificationTarget{Route: state.RouteNoosphere, SubTab: sub}, true
	case "settings":
		sub := strings.TrimSpace(q.Get("tab"))
		if sub == "" && len(segs) >= 2 {
			sub = strings.TrimSpace(segs[1])
		}
		if sub == "" {
			sub = state.SettingsTabGeneral
		}
		return NotificationTarget{
			Route:    state.RouteSettings,
			SubTab:   sub,
			PluginID: strings.TrimSpace(q.Get("plugin")),
		}, true
	case "collab", "bots":
		sub := state.CollabTabBots
		gid := ""
		if head == "collab" && len(segs) >= 2 {
			sub = strings.TrimSpace(segs[1])
			if sub == "groups" && len(segs) >= 3 {
				gid = strings.TrimSpace(segs[2])
			}
		}
		return NotificationTarget{Route: state.RouteCollab, SubTab: sub, GroupID: gid}, true
	case "ops", "monitor":
		sub := state.OpsTabMonitor
		if head == "ops" && len(segs) >= 2 && strings.TrimSpace(segs[1]) != "" {
			sub = strings.TrimSpace(segs[1])
		}
		return NotificationTarget{Route: state.RouteOps, SubTab: sub}, true
	case "plugins":
		return NotificationTarget{Route: state.RoutePlugins}, true
	}
	return NotificationTarget{}, false
}

// HandleNotificationClick routes a native OS notification click ID to the target workspace view.
func (w *Workbench) HandleNotificationClick(id string) bool {
	return w.HandleNotificationDeepLink(id)
}

// HandleNotificationDeepLink focuses the main window and routes any notification ID,
// --notification URI, astrorder:// deep link, or relative path to the target view.
func (w *Workbench) HandleNotificationDeepLink(raw string) bool {
	if w == nil {
		return false
	}
	target, ok := ParseNotificationDeepLink(raw)
	if !ok || target.IsEmpty() {
		return false
	}
	w.FocusMainWindow()
	w.applyNotificationTarget(target)
	return true
}

func (w *Workbench) applyNotificationTarget(target NotificationTarget) {
	if w == nil || target.IsEmpty() {
		return
	}
	if target.FocusOnly {
		w.FocusMainWindow()
		return
	}
	if target.GroupID != "" {
		w.OpenBotGroup(target.GroupID)
		return
	}
	if target.MeetingID != "" || target.Route == state.RouteMeetings {
		w.OpenMeeting(target.MeetingID)
		return
	}
	if target.SessionID != "" {
		aid := strings.TrimSpace(target.AgentID)
		if aid == "" && w.store != nil {
			// Try resolving agentID from already-hydrated sessions.
			w.store.Read(func(st *state.State) {
				for _, sess := range st.Sessions {
					if sess.ID == target.SessionID && sess.AgentID != "" {
						aid = sess.AgentID
						break
					}
				}
			})
		}
		if aid != "" {
			w.OpenSessionInChat(aid, target.SessionID)
			return
		}
		// Sessions not hydrated yet (cold launch with --notification): buffer for ensureActiveSession.
		w.navMu.Lock()
		w.pendingURLAgentID = target.AgentID
		w.pendingURLSessionID = target.SessionID
		w.navMu.Unlock()
		w.Navigate(state.RouteChat, "")
		return
	}
	if target.Route == state.RouteSettings {
		w.OpenSettings(target.SubTab)
		return
	}
	if target.Route != "" {
		w.Navigate(target.Route, target.SubTab)
	}
}

// OpenMeeting switches to the Meetings route and selects meetingID (if non-empty).
func (w *Workbench) OpenMeeting(meetingID string) {
	if w == nil {
		return
	}
	mid := strings.TrimSpace(meetingID)
	w.Navigate(state.RouteMeetings, mid)
	if mid != "" && w.meetingsPage != nil {
		w.meetingsPage.SelectMeetingByID(mid)
	}
}

func truncateRunes(s string, maxRunes int) string {
	s = strings.TrimSpace(s)
	if maxRunes <= 0 {
		return ""
	}
	r := []rune(s)
	if len(r) <= maxRunes {
		return s
	}
	if maxRunes <= 1 {
		return string(r[:maxRunes])
	}
	return string(r[:maxRunes-1]) + "…"
}

// DispatchDesktopNotification emits a native OS desktop notification (via MyGo) when
// desktop notifications are enabled, safely truncating title/body for Windows balloon limits.
func (w *Workbench) DispatchDesktopNotification(id, title, body string, urgent bool) error {
	if w == nil || !w.DesktopNotifyEnabled() {
		return nil
	}
	title = truncateRunes(title, 62)
	body = truncateRunes(body, 236)
	if title == "" {
		title = WindowTitle
	}
	if urgent {
		if win := w.mainWindow(); win != nil && !win.IsFocused() {
			win.FlashFrame(true)
		}
	}
	return sendDesktopNotificationFn(mygo.NotificationOptions{
		ID:    strings.TrimSpace(id),
		Group: "astrorder",
		Title: title,
		Body:  body,
	})
}

// SendTestDesktopNotification sends an immediate test notification (used by Settings → 常规与外观).
func (w *Workbench) SendTestDesktopNotification() error {
	if w == nil {
		return nil
	}
	if !w.DesktopNotifyEnabled() {
		return fmt.Errorf("桌面与后台通知当前处于关闭状态")
	}
	return sendDesktopNotificationFn(mygo.NotificationOptions{
		ID:    fmt.Sprintf("test:%d", time.Now().UnixMilli()),
		Group: "astrorder",
		Title: "星序桌面通知测试",
		Body:  "系统原生桌面通知通道已接通，点击通知可直接唤醒星序工作台。",
	})
}

// shouldEmitSystemNotification reports whether the main window is hidden or unfocused so
// live backend notifications should also be mirrored to OS-level desktop notifications.
func (w *Workbench) shouldEmitSystemNotification() bool {
	if w == nil || !w.DesktopNotifyEnabled() {
		return false
	}
	if runtime.GOOS == "js" || !mygo.App.IsReady() {
		return false
	}
	if !mygo.App.IsActive() {
		return true
	}
	if win := w.mainWindow(); win != nil && (!win.IsVisible() || win.IsMinimized() || !win.IsFocused()) {
		return true
	}
	return false
}
