package shell

import (
	"runtime"
	"strings"

	"github.com/egoist/mygo/ui"

	"astrorder.dev/mygo/internal/api"
	"astrorder.dev/mygo/internal/state"
)

const maxNavHistoryEntries = 100

// NavHistoryEntry captures one canonical visited workbench destination for
// browser-style Back / Forward history navigation (mouse side buttons + shortcuts).
type NavHistoryEntry struct {
	Route          state.Route
	SubTab         string
	SessionAgentID string
	SessionID      string
	ChatHomeActive bool
	RealmID        string
	PluginPage     state.ActivePluginPage
}

// normalizeNavEntry canonicalizes route aliases and strips irrelevant fields so
// equivalent states compare equal and never create duplicate history entries.
func normalizeNavEntry(e NavHistoryEntry) NavHistoryEntry {
	if e.Route == "" {
		e.Route = state.RouteChat
	}
	e.SubTab = strings.TrimSpace(e.SubTab)
	e.SessionAgentID = strings.TrimSpace(e.SessionAgentID)
	e.SessionID = strings.TrimSpace(e.SessionID)
	e.RealmID = strings.TrimSpace(e.RealmID)
	e.PluginPage = state.ActivePluginPage{
		PluginID: strings.TrimSpace(e.PluginPage.PluginID),
		PageID:   strings.TrimSpace(e.PluginPage.PageID),
		Title:    strings.TrimSpace(e.PluginPage.Title),
		URL:      strings.TrimSpace(e.PluginPage.URL),
	}

	if e.SubTab == "" {
		e.SubTab = state.DefaultSubTab(e.Route)
	}
	if e.Route == state.RouteNoosphere && strings.EqualFold(e.SubTab, state.NoosphereTabSelf) {
		e.SubTab = state.NoosphereTabFlow
	}

	switch {
	case e.Route == state.RouteChat:
		e.PluginPage = state.ActivePluginPage{}
		if e.ChatHomeActive {
			// Identity of 识海对话页 is ChatHomeActive + RealmID; clear transient
			// ActiveSessionKey so async realm session resolution never pushes a duplicate.
			e.SessionAgentID = ""
			e.SessionID = ""
		} else {
			e.RealmID = ""
		}
	case e.Route == state.RouteNoosphere && e.SubTab == state.NoosphereTabChat:
		e.ChatHomeActive = false
		e.RealmID = ""
		e.PluginPage = state.ActivePluginPage{}
	case e.Route == state.RoutePluginPage:
		e.SessionAgentID = ""
		e.SessionID = ""
		e.ChatHomeActive = false
		e.RealmID = ""
	default:
		e.SessionAgentID = ""
		e.SessionID = ""
		e.ChatHomeActive = false
		e.RealmID = ""
		e.PluginPage = state.ActivePluginPage{}
	}
	return e
}

// historyStack implements a bounded browser-like Back / Forward stack.
type historyStack[T comparable] struct {
	items []T
	index int
	max   int
}

func newHistoryStack[T comparable](maxEntries int) historyStack[T] {
	if maxEntries <= 0 {
		maxEntries = maxNavHistoryEntries
	}
	return historyStack[T]{
		index: -1,
		max:   maxEntries,
	}
}

func (h *historyStack[T]) Record(item T, replace func(cur, next T, isOnlyEntry bool) bool) bool {
	changed, _ := h.RecordWithMode(item, replace)
	return changed
}

func (h *historyStack[T]) RecordWithMode(item T, replace func(cur, next T, isOnlyEntry bool) bool) (changed bool, replaced bool) {
	if h.max <= 0 {
		h.max = maxNavHistoryEntries
	}
	if len(h.items) == 0 || h.index < 0 {
		h.items = []T{item}
		h.index = 0
		return true, true
	}
	cur := h.items[h.index]
	if cur == item {
		return false, false
	}
	if replace != nil && replace(cur, item, h.index == 0 && len(h.items) == 1) {
		h.items[h.index] = item
		return true, true
	}
	// Truncate forward stack when navigating to a new destination after going Back.
	if h.index+1 < len(h.items) {
		h.items = h.items[:h.index+1]
	}
	h.items = append(h.items, item)
	h.index = len(h.items) - 1
	if len(h.items) > h.max {
		drop := len(h.items) - h.max
		h.items = append([]T(nil), h.items[drop:]...)
		h.index -= drop
		if h.index < 0 {
			h.index = 0
		}
	}
	return true, false
}

func (h *historyStack[T]) CanBack() bool {
	return h.index > 0 && h.index < len(h.items)
}

func (h *historyStack[T]) CanForward() bool {
	return h.index >= 0 && h.index+1 < len(h.items)
}

func (h *historyStack[T]) Back() (T, bool) {
	var zero T
	if !h.CanBack() {
		return zero, false
	}
	h.index--
	return h.items[h.index], true
}

func (h *historyStack[T]) Forward() (T, bool) {
	var zero T
	if !h.CanForward() {
		return zero, false
	}
	h.index++
	return h.items[h.index], true
}

func (h *historyStack[T]) Current() (T, bool) {
	var zero T
	if h.index < 0 || h.index >= len(h.items) {
		return zero, false
	}
	return h.items[h.index], true
}

func (h *historyStack[T]) Snapshot() ([]T, int) {
	cp := append([]T(nil), h.items...)
	return cp, h.index
}

// registerNavShortcuts binds browser-like Back / Forward triggers for the lifetime
// of the calling mounted component:
//   - Mouse Back / Forward side buttons (Windows WM_XBUTTONUP / WM_APPCOMMAND,
//     macOS buttons 3/4, Linux buttons 8/9 & XF86Back/Forward, WASM BrowserBack/Forward)
//     which MyGo normalizes to ui.KeyBack and ui.KeyForward.
//   - Keyboard equivalents: Alt+Left / Alt+Right (Windows/Linux/WASM) and
//     Cmd+[ / Cmd+] (macOS).
func registerNavShortcuts(onBack, onForward func()) {
	if onBack != nil {
		backFn := func() {
			if c := ui.Current(); c != nil && c.ShortcutRepeated() {
				return
			}
			onBack()
		}
		ui.Shortcut(0, ui.KeyBack, backFn)
		if runtime.GOOS == "darwin" {
			ui.Shortcut(ui.Cmd, ui.KeyBracketLeft, backFn)
		} else {
			ui.Shortcut(ui.Alt, ui.KeyLeft, backFn)
		}
	}
	if onForward != nil {
		fwdFn := func() {
			if c := ui.Current(); c != nil && c.ShortcutRepeated() {
				return
			}
			onForward()
		}
		ui.Shortcut(0, ui.KeyForward, fwdFn)
		if runtime.GOOS == "darwin" {
			ui.Shortcut(ui.Cmd, ui.KeyBracketRight, fwdFn)
		} else {
			ui.Shortcut(ui.Alt, ui.KeyRight, fwdFn)
		}
	}
}

func parseSessionScopeKey(key string) (agentID, sessionID string) {
	key = strings.TrimSpace(key)
	if key == "" {
		return "", ""
	}
	if idx := strings.Index(key, "::"); idx >= 0 {
		return strings.TrimSpace(key[:idx]), strings.TrimSpace(key[idx+2:])
	}
	return "", ""
}

func shouldReplaceNavEntry(cur, next NavHistoryEntry, isOnlyEntry bool) bool {
	// 1. Cold-start placeholder (RouteChat with no session yet) replaced seamlessly
	//    once Bootstrap or initial selection activates the first real session.
	if isOnlyEntry &&
		cur.Route == state.RouteChat && !cur.ChatHomeActive && cur.SessionID == "" &&
		next.Route == state.RouteChat && !next.ChatHomeActive && next.SessionID != "" {
		return true
	}
	// 2. 识海对话页 initial empty RealmID hydrated once Glance/Overview arrives.
	if cur.Route == state.RouteChat && cur.ChatHomeActive && cur.RealmID == "" &&
		next.Route == state.RouteChat && next.ChatHomeActive && next.RealmID != "" {
		return true
	}
	// 3. Deep-linked /chat/<sessionID> (without agent_id) hydrated once Bootstrap resolves its agent_id.
	if cur.Route == state.RouteChat && !cur.ChatHomeActive && cur.SessionID != "" && cur.SessionAgentID == "" &&
		next.Route == state.RouteChat && !next.ChatHomeActive && next.SessionID == cur.SessionID && next.SessionAgentID != "" {
		return true
	}
	// 4. Deep-linked /integrations/<id> hydrated once ListIntegrations fills in its URL/Title.
	if cur.Route == state.RoutePluginPage && next.Route == state.RoutePluginPage &&
		cur.PluginPage.PluginID != "" && cur.PluginPage.PluginID == next.PluginPage.PluginID &&
		cur.PluginPage.URL == "" && next.PluginPage.URL != "" {
		return true
	}
	return false
}

func (w *Workbench) beginNavBatch() {
	if w == nil {
		return
	}
	w.navMu.Lock()
	w.navBatchDepth++
	w.navMu.Unlock()
}

func (w *Workbench) endNavBatch() {
	if w == nil {
		return
	}
	w.navMu.Lock()
	if w.navBatchDepth > 0 {
		w.navBatchDepth--
	}
	depth := w.navBatchDepth
	w.navMu.Unlock()
	if depth == 0 {
		w.syncNavHistory()
	}
}

func (w *Workbench) captureCurrentNavEntry() NavHistoryEntry {
	var entry NavHistoryEntry
	if w == nil || w.store == nil {
		return normalizeNavEntry(entry)
	}
	w.store.Read(func(st *state.State) {
		entry.Route = st.ActiveRoute
		entry.SubTab = st.ActiveSubTab
		entry.ChatHomeActive = st.Noosphere.ChatHomeActive
		entry.RealmID = strings.TrimSpace(st.Noosphere.ActiveRealmID)
		if entry.RealmID == "" {
			entry.RealmID = strings.TrimSpace(st.Noosphere.Glance.ActiveRealmID)
		}
		entry.PluginPage = st.ActivePluginPage
		if st.ActiveSessionKey != "" {
			if sess, ok := st.Sessions[st.ActiveSessionKey]; ok {
				entry.SessionAgentID = sess.AgentID
				entry.SessionID = sess.ID
			} else {
				entry.SessionAgentID, entry.SessionID = parseSessionScopeKey(st.ActiveSessionKey)
			}
		}
	})
	if entry.SessionID == "" && ((entry.Route == state.RouteChat && !entry.ChatHomeActive) || (entry.Route == state.RouteNoosphere && entry.SubTab == state.NoosphereTabChat)) {
		w.mu.Lock()
		if w.pendingURLSessionID != "" {
			entry.SessionID = w.pendingURLSessionID
			entry.SessionAgentID = w.pendingURLAgentID
		}
		w.mu.Unlock()
	}
	return normalizeNavEntry(entry)
}

// syncNavHistory records the current canonical workbench location into the
// browser-style Back / Forward history stack unless suppressed by an active
// Back/Forward restoration or compound navigation batch.
func (w *Workbench) syncNavHistory() {
	if w == nil || w.store == nil {
		return
	}
	w.navMu.Lock()
	if w.navApplying || w.navBatchDepth > 0 {
		w.navMu.Unlock()
		return
	}
	w.navMu.Unlock()

	entry := w.captureCurrentNavEntry()

	var (
		changed  bool
		replaced bool
	)
	w.navMu.Lock()
	if !w.navApplying && w.navBatchDepth == 0 {
		changed, replaced = w.navHist.RecordWithMode(entry, shouldReplaceNavEntry)
	}
	w.navMu.Unlock()

	if changed {
		w.syncBrowserURL(entry, replaced)
	}
}

// CanGoBack reports whether a previous destination exists in the workbench history stack.
func (w *Workbench) CanGoBack() bool {
	if w == nil {
		return false
	}
	w.syncNavHistory()
	w.navMu.Lock()
	defer w.navMu.Unlock()
	return w.navHist.CanBack()
}

// CanGoForward reports whether a forward destination exists in the workbench history stack.
func (w *Workbench) CanGoForward() bool {
	if w == nil {
		return false
	}
	w.syncNavHistory()
	w.navMu.Lock()
	defer w.navMu.Unlock()
	return w.navHist.CanForward()
}

// NavHistorySnapshot returns a copy of the workbench history entries and current cursor
// for diagnostics and deterministic unit testing.
func (w *Workbench) NavHistorySnapshot() ([]NavHistoryEntry, int) {
	if w == nil {
		return nil, -1
	}
	w.syncNavHistory()
	w.navMu.Lock()
	defer w.navMu.Unlock()
	return w.navHist.Snapshot()
}

// GoBack navigates to the previous visited workbench page or session (like browser Back).
func (w *Workbench) GoBack() bool {
	return w.stepNavHistory(-1)
}

// GoForward navigates to the next visited workbench page or session (like browser Forward).
func (w *Workbench) GoForward() bool {
	return w.stepNavHistory(1)
}

func (w *Workbench) isNavEntrySessionMissing(entry NavHistoryEntry) bool {
	if w == nil || w.store == nil {
		return false
	}
	if entry.Route != state.RouteChat || entry.ChatHomeActive || entry.SessionID == "" || entry.SessionAgentID == "" {
		return false
	}
	key := api.ScopeKey(entry.SessionAgentID, entry.SessionID)
	var missing bool
	w.store.Read(func(st *state.State) {
		if len(st.Sessions) > 0 {
			_, exists := st.Sessions[key]
			missing = !exists
		}
	})
	return missing
}

func (w *Workbench) stepNavHistory(delta int) bool {
	if w == nil || w.store == nil || delta == 0 {
		return false
	}
	// Capture any recent direct store route/session mutation before stepping.
	w.syncNavHistory()

	w.navMu.Lock()
	if w.navApplying {
		w.navMu.Unlock()
		return false
	}
	origIdx := w.navHist.index
	w.navApplying = true
	w.navMu.Unlock()

	defer func() {
		w.navMu.Lock()
		w.navApplying = false
		w.navMu.Unlock()
	}()

	var target NavHistoryEntry
	var found bool
	for {
		w.navMu.Lock()
		var ok bool
		if delta < 0 {
			target, ok = w.navHist.Back()
		} else {
			target, ok = w.navHist.Forward()
		}
		w.navMu.Unlock()
		if !ok {
			break
		}
		if w.isNavEntrySessionMissing(target) {
			// Skip deleted sessions automatically if another valid destination exists.
			continue
		}
		found = true
		break
	}

	if !found {
		w.navMu.Lock()
		w.navHist.index = origIdx
		w.navMu.Unlock()
		return false
	}

	w.applyNavEntry(target)
	w.syncBrowserURL(target, true)
	return true
}

func (w *Workbench) isChatRoutePair(route state.Route, subTab string) bool {
	if route == "" || route == state.RouteChat {
		return true
	}
	return route == state.RouteNoosphere && strings.TrimSpace(subTab) == state.NoosphereTabChat
}

func (w *Workbench) applyNavEntry(entry NavHistoryEntry) {
	entry = normalizeNavEntry(entry)

	curRoute, curSub := w.store.CurrentRoute()
	if curRoute == state.RoutePluginPage && entry.Route != state.RoutePluginPage {
		w.releasePluginWebView()
	}
	if w.isChatRoutePair(curRoute, curSub) && !w.isChatRoutePair(entry.Route, entry.SubTab) && w.sidecar != nil {
		if entry.Route == state.RoutePluginPage {
			w.sidecar.ClearPreviewActive()
		} else {
			w.sidecar.ReleasePreview()
		}
	}

	if entry.Route != state.RoutePluginPage {
		w.mu.Lock()
		w.prevNonPluginRt = entry.Route
		w.prevNonPluginSub = entry.SubTab
		if entry.Route != state.RouteSettings {
			w.prevNonSettingsRt = entry.Route
			w.prevNonSettingsSub = entry.SubTab
		}
		w.mu.Unlock()
	}

	switch entry.Route {
	case state.RoutePluginPage:
		if w.sidecar != nil {
			w.sidecar.ClearPreviewActive()
		}
		w.store.OpenPluginPage(
			entry.PluginPage.PluginID,
			entry.PluginPage.PageID,
			entry.PluginPage.Title,
			entry.PluginPage.URL,
		)

	case state.RouteChat:
		if entry.ChatHomeActive {
			if entry.RealmID != "" {
				w.store.Update(func(st *state.State) {
					st.Noosphere.ActiveRealmID = entry.RealmID
				})
			}
			w.ReturnChatHome()
			return
		}
		w.store.Update(func(st *state.State) {
			st.ActiveRoute = state.RouteChat
			st.ActiveSubTab = ""
			st.Noosphere.ActiveView = state.NoosphereTabChat
			st.Noosphere.ChatHomeActive = false
			st.Noosphere.ChatHomeSelfInbox = false
			if entry.SessionID == "" {
				st.ActiveSessionKey = ""
			}
		})
		if entry.SessionAgentID != "" && entry.SessionID != "" {
			w.SelectSession(entry.SessionAgentID, entry.SessionID)
		}

	case state.RouteSettings:
		sub := entry.SubTab
		if sub == "" {
			sub = state.SettingsTabGeneral
		}
		w.store.OpenSettings(sub)
		if w.settingsPage != nil {
			w.settingsPage.SetTab(sub)
		}

	default:
		w.store.Navigate(entry.Route, entry.SubTab)
		w.syncPageSubTab(entry.Route, entry.SubTab)
		if entry.Route == state.RouteNoosphere && entry.SubTab == state.NoosphereTabChat &&
			entry.SessionAgentID != "" && entry.SessionID != "" {
			w.SelectSession(entry.SessionAgentID, entry.SessionID)
		}
	}

	w.Invalidate()
}
