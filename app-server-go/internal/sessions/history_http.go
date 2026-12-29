package sessions

import (
	"astrorder.dev/app-server/internal/jsoncodec"
	"astrorder.dev/app-server/internal/projection"
	"astrorder.dev/app-server/internal/store"
	pb "astrorder.dev/contracts/gen/go/astrorder/sessiond/v1"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

const (
	historyCacheRemoteFreshTTL  = 60 * time.Second
	historyCacheLocalFreshTTL   = 15 * time.Second
	historyCacheRunningFreshTTL = 3 * time.Second
	historyCacheCursorFreshTTL  = 5 * time.Minute
	historyCacheStaleTTL        = 24 * time.Hour
	historyCacheMaxEntries      = 256
	historyCacheRefreshTimeout  = 90 * time.Second
)

type historyFetchFlight struct {
	done       chan struct{}
	statusCode int
	errMsg     string
	raw        []byte
	etag       string
	stale      bool
}

type cachedHistoryPage struct {
	sessionKey string
	versionKey string
	raw        []byte
	etag       string
	storedAt   time.Time
	freshUntil time.Time
	staleUntil time.Time
}

func historyPageCacheKey(aid, sid, before string, limit int) string {
	return aid + "\x00" + sid + "\x00" + before + "\x00" + strconv.Itoa(limit)
}

func historyVersionKey(row map[string]any) string {
	return stringValue(row, "updated_at") + "\x00" + stringValue(row, "status") + "\x00" + stringValue(row, "control_state")
}

func (h *Handler) invalidateHistoryCache(aid, sid string) {
	if aid == "" || sid == "" {
		return
	}
	target := aid + "\x00" + sid
	h.historyCacheMu.Lock()
	for k, v := range h.historyCache {
		if v.sessionKey == target {
			delete(h.historyCache, k)
		}
	}
	h.historyCacheMu.Unlock()
	h.removeHistoryDiskCache(aid, sid)
}

func (h *Handler) storeHistoryCache(cacheKey, sessionKey, versionKey string, raw []byte, etag string, freshTTL time.Duration) {
	if len(raw) == 0 {
		return
	}
	if freshTTL <= 0 {
		freshTTL = historyCacheRemoteFreshTTL
	}
	now := time.Now()
	copied := append([]byte(nil), raw...)
	h.historyCacheMu.Lock()
	if h.historyCache == nil {
		h.historyCache = make(map[string]cachedHistoryPage)
	}
	if len(h.historyCache) >= historyCacheMaxEntries {
		for k, v := range h.historyCache {
			if !now.Before(v.staleUntil) {
				delete(h.historyCache, k)
			}
		}
		if len(h.historyCache) >= historyCacheMaxEntries {
			var oldestKey string
			var oldestExp time.Time
			for k, v := range h.historyCache {
				if oldestKey == "" || v.staleUntil.Before(oldestExp) {
					oldestKey = k
					oldestExp = v.staleUntil
				}
			}
			if oldestKey != "" {
				delete(h.historyCache, oldestKey)
			}
		}
	}
	h.historyCache[cacheKey] = cachedHistoryPage{
		sessionKey: sessionKey,
		versionKey: versionKey,
		raw:        copied,
		etag:       etag,
		storedAt:   now,
		freshUntil: now.Add(freshTTL),
		staleUntil: now.Add(historyCacheStaleTTL),
	}
	h.historyCacheMu.Unlock()
}

func (h *Handler) lookupHistoryCache(cacheKey string) (cachedHistoryPage, bool) {
	h.historyCacheMu.Lock()
	entry, ok := h.historyCache[cacheKey]
	h.historyCacheMu.Unlock()
	return entry, ok
}

func isTransientHistoryBackendError(err error) bool {
	if err == nil {
		return false
	}
	code := status.Code(err)
	if code == codes.Unavailable || code == codes.DeadlineExceeded {
		return true
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "daemon stream") ||
		strings.Contains(msg, "projection") ||
		strings.Contains(msg, "already being loaded") ||
		strings.Contains(msg, "session is loading")
}

func writeRawMessagesJSON(w http.ResponseWriter, r *http.Request, raw []byte, etag string, stale bool) {
	w.Header().Set("ETag", etag)
	w.Header().Set("Cache-Control", "private, no-cache")
	if stale {
		w.Header().Set("X-Astrorder-History-Stale", "1")
	}
	if strings.TrimSpace(r.Header.Get("If-None-Match")) == etag {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(raw)
}

func encodeMessagesJSON(payload map[string]any) ([]byte, string, error) {
	raw, err := jsoncodec.MarshalDeterministic(payload)
	if err != nil {
		return nil, "", err
	}
	sum := sha256.Sum256(raw)
	etag := `W/"` + hex.EncodeToString(sum[:8]) + `"`
	return raw, etag, nil
}

func writeMessagesJSON(w http.ResponseWriter, r *http.Request, payload map[string]any) {
	raw, etag, err := encodeMessagesJSON(payload)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, "Failed to encode messages")
		return
	}
	writeRawMessagesJSON(w, r, raw, etag, false)
}

func (h *Handler) handleListMessages(w http.ResponseWriter, r *http.Request, sid string) {
	ctx := r.Context()
	aid := r.URL.Query().Get("agent_id")
	if aid == "" {
		writeJSONError(w, 422, "agent_id is required")
		return
	}
	row, err := h.store.GetSession(ctx, aid, sid)
	if err != nil {
		writeJSONError(w, 500, "Session storage unavailable")
		return
	}
	if row == nil {
		writeJSONError(w, 404, "Session was not found")
		return
	}
	defer h.repairSessionTitles(ctx, []map[string]any{row})
	limit := 50
	if value := r.URL.Query().Get("limit"); value != "" {
		limit, err = strconv.Atoi(value)
		if err != nil || limit < 1 || limit > 200 {
			writeJSONError(w, 422, "limit must be between 1 and 200")
			return
		}
	}
	before := r.URL.Query().Get("before")
	if len(before) > 512 {
		writeJSONError(w, 422, "Invalid history cursor")
		return
	}
	cacheKey := historyPageCacheKey(aid, sid, before, limit)
	sessionKey := aid + "\x00" + sid
	versionKey := historyVersionKey(row)
	cachedEntry, hasCached := h.lookupHistoryCache(cacheKey)
	now := time.Now()
	isRemote := stringValue(row, "connection_id") != "" && stringValue(row, "connection_id") != "local"
	freshTTLForLookup := historyCacheLocalFreshTTL
	if before != "" {
		freshTTLForLookup = historyCacheCursorFreshTTL
	} else if isRemote {
		freshTTLForLookup = historyCacheRemoteFreshTTL
	}
	if !hasCached && before == "" {
		if diskEntry, ok := h.loadHistoryDiskCache(aid, sid, cacheKey, freshTTLForLookup); ok {
			cachedEntry = diskEntry
			hasCached = true
			if stringValue(row, "status") == "idle" && diskEntry.versionKey == versionKey && now.Before(diskEntry.staleUntil) {
				h.historyCacheMu.Lock()
				if h.historyCache == nil {
					h.historyCache = make(map[string]cachedHistoryPage)
				}
				h.historyCache[cacheKey] = diskEntry
				h.historyCacheMu.Unlock()
			}
		}
	}
	// Paginated older pages (before != "") are immutable until session reset/delete.
	if hasCached && before != "" && now.Before(cachedEntry.staleUntil) {
		writeRawMessagesJSON(w, r, cachedEntry.raw, cachedEntry.etag, false)
		return
	}
	if hasCached &&
		stringValue(row, "status") == "idle" &&
		cachedEntry.versionKey == versionKey &&
		now.Before(cachedEntry.staleUntil) {
		if !now.Before(cachedEntry.freshUntil) && h.client != nil && h.client.Runtime != nil {
			h.triggerHistoryBackgroundRefresh(aid, sid, before, limit, cacheKey, sessionKey, versionKey, row)
		}
		writeRawMessagesJSON(w, r, cachedEntry.raw, cachedEntry.etag, false)
		return
	}
	if hasCached &&
		before == "" &&
		stringValue(row, "status") == "running" &&
		cachedEntry.versionKey == versionKey &&
		!cachedEntry.storedAt.IsZero() &&
		now.Sub(cachedEntry.storedAt) < historyCacheRunningFreshTTL {
		writeRawMessagesJSON(w, r, cachedEntry.raw, cachedEntry.etag, false)
		return
	}
	if h.client == nil || h.client.Runtime == nil {
		if hasCached && now.Before(cachedEntry.staleUntil) {
			writeRawMessagesJSON(w, r, cachedEntry.raw, cachedEntry.etag, true)
			return
		}
		writeJSONError(w, 503, "Native history is unavailable")
		return
	}

	// Singleflight coalescing for concurrent cold reads of the exact same page & version.
	flightKey := cacheKey + "\x00" + versionKey
	h.historyCacheMu.Lock()
	if existing, ok := h.historyFlights[flightKey]; ok {
		h.historyCacheMu.Unlock()
		select {
		case <-existing.done:
			if existing.errMsg != "" {
				writeJSONError(w, existing.statusCode, existing.errMsg)
				return
			}
			writeRawMessagesJSON(w, r, existing.raw, existing.etag, existing.stale)
		case <-ctx.Done():
		}
		return
	}
	flight := &historyFetchFlight{done: make(chan struct{})}
	if h.historyFlights == nil {
		h.historyFlights = make(map[string]*historyFetchFlight)
	}
	h.historyFlights[flightKey] = flight
	h.historyCacheMu.Unlock()

	finishFlight := func(statusCode int, errMsg string, raw []byte, etag string, stale bool) {
		h.historyCacheMu.Lock()
		flight.statusCode = statusCode
		flight.errMsg = errMsg
		flight.raw = raw
		flight.etag = etag
		flight.stale = stale
		if h.historyFlights[flightKey] == flight {
			delete(h.historyFlights, flightKey)
		}
		close(flight.done)
		h.historyCacheMu.Unlock()
	}
	flightClosed := false
	defer func() {
		if !flightClosed {
			finishFlight(http.StatusServiceUnavailable, "Native history request aborted", nil, "", false)
		}
	}()
	respondErr := func(statusCode int, msg string) {
		flightClosed = true
		finishFlight(statusCode, msg, nil, "", false)
		writeJSONError(w, statusCode, msg)
	}
	respondRaw := func(raw []byte, etag string, stale bool) {
		flightClosed = true
		finishFlight(http.StatusOK, "", raw, etag, stale)
		writeRawMessagesJSON(w, r, raw, etag, stale)
	}
	freshTTL := historyCacheLocalFreshTTL
	if before != "" {
		freshTTL = historyCacheCursorFreshTTL
	} else if isRemote {
		freshTTL = historyCacheRemoteFreshTTL
	}

	nativeID := stringValue(row, "source_session_id")
	if nativeID == "" {
		nativeID = sid
	}
	agent, err := h.store.GetAgent(ctx, aid)
	if err != nil {
		respondErr(500, "Agent storage unavailable")
		return
	}
	resolvedConnID := stringValue(row, "connection_id")
	if resolvedConnID == "" && agent != nil {
		if agentConnID := stringValue(agent, "connection_id"); agentConnID != "" {
			resolvedConnID = agentConnID
			rowCopy := make(map[string]any, len(row)+1)
			for k, v := range row {
				rowCopy[k] = v
			}
			rowCopy["connection_id"] = resolvedConnID
			row = rowCopy
		}
	}
	// Codex history reads must never resume a dormant thread.
	unbound := strings.HasPrefix(before, unboundCursorPrefix)
	if stringValue(agent, "kind") == "codex" && before == "" {
		_, readErr := h.client.Runtime.ReadModel(ctx, &pb.ReadModelRequest{Session: buildSessionRef(aid, nativeID, resolvedConnID)})
		unbound = readErr != nil
	}
	if unbound {
		items, next, err := h.readCodexHistoryUnbound(ctx, row, nativeID, before, limit)
		if err != nil {
			respondErr(503, "Native history read failed")
			return
		}
		raw, etag, encErr := encodeMessagesJSON(map[string]any{"items": items, "next_cursor": next})
		if encErr != nil {
			respondErr(http.StatusInternalServerError, "Failed to encode messages")
			return
		}
		h.storeHistoryCache(cacheKey, sessionKey, versionKey, raw, etag, freshTTL)
		if before == "" {
			h.saveHistoryDiskCacheAsync(aid, sid, cacheKey, versionKey, etag, raw)
		}
		respondRaw(raw, etag, false)
		return
	}
	if stringValue(agent, "kind") != "codex" && before == "" {
		hasStaleFallback := hasCached && now.Before(cachedEntry.staleUntil)
		if err := h.ensureNativeBindingForHistoryWithFallback(ctx, row, hasStaleFallback); err != nil {
			if hasStaleFallback && isTransientHistoryBackendError(err) {
				if isSessionAlreadyLoadingError(ctx, err) {
					h.triggerHistoryBackgroundRefresh(aid, sid, before, limit, cacheKey, sessionKey, versionKey, row)
				}
				respondRaw(cachedEntry.raw, cachedEntry.etag, true)
				return
			}
			respondErr(503, "Native session binding unavailable: "+err.Error())
			return
		}
	}
	request := &pb.HistoryPageRequest{Session: buildSessionRef(aid, nativeID, resolvedConnID), Limit: uint32(limit)}
	if before != "" {
		request.Before = &pb.NullableString{State: &pb.NullableString_Value{Value: before}}
	}
	page, err := h.client.Runtime.GetHistoryPage(ctx, request)
	if err != nil && stringValue(agent, "kind") != "codex" && before != "" {
		if bindErr := h.ensureNativeBindingForHistory(ctx, row); bindErr == nil {
			page, err = h.client.Runtime.GetHistoryPage(ctx, request)
		}
	}
	if err != nil {
		if items, next, readErr := h.readCodexHistoryUnbound(ctx, row, nativeID, before, limit); readErr == nil {
			raw, etag, encErr := encodeMessagesJSON(map[string]any{"items": items, "next_cursor": next})
			if encErr != nil {
				respondErr(http.StatusInternalServerError, "Failed to encode messages")
				return
			}
			h.storeHistoryCache(cacheKey, sessionKey, versionKey, raw, etag, freshTTL)
			if before == "" {
				h.saveHistoryDiskCacheAsync(aid, sid, cacheKey, versionKey, etag, raw)
			}
			respondRaw(raw, etag, false)
			return
		} else {
			logUnboundHistory(row, err, readErr)
		}
		if hasCached && now.Before(cachedEntry.staleUntil) && isTransientHistoryBackendError(err) {
			respondRaw(cachedEntry.raw, cachedEntry.etag, true)
			return
		}
		respondErr(503, "Native history read failed")
		return
	}
	if page == nil || page.Session == nil || page.Session.SessionId != nativeID || page.Session.GetAgentId() != aid || page.Session.GetConnectionId() != request.Session.GetConnectionId() {
		respondErr(502, "Native history identity mismatch")
		return
	}
	source := stringValue(row, "source_id")
	if source == "" {
		source = aid
	}
	kind := stringValue(agent, "kind")
	if kind == "codex" {
		// History is chronological; restore newest child snapshots first.
		for i := len(page.Items) - 1; i >= 0; i-- {
			var item map[string]any
			if err := parseNativeJSON(page.Items[i], &item); err != nil {
				respondErr(502, "Invalid native history item")
				return
			}
			if err := h.restoreNativeTaskItem(ctx, aid, sid, item); err != nil {
				respondErr(500, "Native task projection failed")
				return
			}
		}
	}
	items, projErr := projectNativeHistoryPage(page.Items, aid, sid, nativeID, source, kind, true)
	if projErr != nil {
		respondErr(502, "Invalid native history item")
		return
	}
	if kind == "antigravity" || kind == "antigravity-ssh" {
		h.enrichAntigravityCommandAttachments(ctx, aid, sid, items, before == "" && page.NextCursor == nil)
	}
	for _, item := range items {
		if item["role"] == "user" {
			h.ensureSessionTitle(ctx, row, stringValue(item, "text"))
			break
		}
	}
	var next any
	if page.NextCursor != nil {
		if value, ok := page.NextCursor.State.(*pb.NullableString_Value); ok {
			next = value.Value
		}
	}
	raw, etag, encErr := encodeMessagesJSON(map[string]any{"items": items, "next_cursor": next})
	if encErr != nil {
		respondErr(http.StatusInternalServerError, "Failed to encode messages")
		return
	}
	h.storeHistoryCache(cacheKey, sessionKey, versionKey, raw, etag, freshTTL)
	if before == "" {
		h.saveHistoryDiskCacheAsync(aid, sid, cacheKey, versionKey, etag, raw)
	}
	respondRaw(raw, etag, false)
}

func (h *Handler) triggerHistoryBackgroundRefresh(aid, sid, before string, limit int, cacheKey, sessionKey, versionKey string, row map[string]any) {
	h.historyCacheMu.Lock()
	if h.historyRefreshing == nil {
		h.historyRefreshing = make(map[string]struct{})
	}
	if _, running := h.historyRefreshing[cacheKey]; running {
		h.historyCacheMu.Unlock()
		return
	}
	h.historyRefreshing[cacheKey] = struct{}{}
	h.historyCacheMu.Unlock()

	rowCopy := make(map[string]any, len(row))
	for k, v := range row {
		rowCopy[k] = v
	}

	go func() {
		defer func() {
			h.historyCacheMu.Lock()
			delete(h.historyRefreshing, cacheKey)
			h.historyCacheMu.Unlock()
		}()
		ctx, cancel := context.WithTimeout(context.Background(), historyCacheRefreshTimeout)
		defer cancel()
		if h.client == nil || h.client.Runtime == nil {
			return
		}
		agent, err := h.store.GetAgent(ctx, aid)
		if err != nil {
			return
		}
		if stringValue(rowCopy, "connection_id") == "" && agent != nil {
			if agentConnID := stringValue(agent, "connection_id"); agentConnID != "" {
				rowCopy["connection_id"] = agentConnID
			}
		}
		kind := stringValue(agent, "kind")
		if kind == "codex" {
			return
		}
		if (kind == "antigravity" || kind == "antigravity-ssh") && stringValue(rowCopy, "status") == "idle" {
			if pref, pErr := h.store.GetPreference(ctx, sleepPreferenceKey(aid, sid)); pErr == nil && pref.Exists {
				return
			}
		}
		nativeID := stringValue(rowCopy, "source_session_id")
		if nativeID == "" {
			nativeID = sid
		}
		if before == "" {
			if err := h.ensureNativeBindingForHistory(ctx, rowCopy); err != nil {
				return
			}
		}
		req := &pb.HistoryPageRequest{
			Session: buildSessionRef(aid, nativeID, stringValue(rowCopy, "connection_id")),
			Limit:   uint32(limit),
		}
		if before != "" {
			req.Before = &pb.NullableString{State: &pb.NullableString_Value{Value: before}}
		}
		page, err := h.client.Runtime.GetHistoryPage(ctx, req)
		if err != nil || page == nil || page.Session == nil || page.Session.SessionId != nativeID || page.Session.GetAgentId() != aid || page.Session.GetConnectionId() != req.Session.GetConnectionId() {
			return
		}
		source := stringValue(rowCopy, "source_id")
		if source == "" {
			source = aid
		}
		items, projErr := projectNativeHistoryPage(page.Items, aid, sid, nativeID, source, kind, true)
		if projErr != nil {
			return
		}
		if kind == "antigravity" || kind == "antigravity-ssh" {
			h.enrichAntigravityCommandAttachments(ctx, aid, sid, items, before == "" && page.NextCursor == nil)
		}
		var next any
		if page.NextCursor != nil {
			if value, ok := page.NextCursor.State.(*pb.NullableString_Value); ok {
				next = value.Value
			}
		}
		raw, etag, encErr := encodeMessagesJSON(map[string]any{"items": items, "next_cursor": next})
		if encErr != nil {
			return
		}
		bgFreshTTL := historyCacheLocalFreshTTL
		if before != "" {
			bgFreshTTL = historyCacheCursorFreshTTL
		} else if conn := stringValue(rowCopy, "connection_id"); conn != "" && conn != "local" {
			bgFreshTTL = historyCacheRemoteFreshTTL
		}
		h.storeHistoryCache(cacheKey, sessionKey, versionKey, raw, etag, bgFreshTTL)
		if before == "" {
			h.saveHistoryDiskCacheAsync(aid, sid, cacheKey, versionKey, etag, raw)
		}
	}()
}

// ReadRecentMessages fetches up to limit recent projected transcript items for
// (aid, sid) in read-only mode without mutating task projections or waking
// dormant Codex threads. Used by internal consumers such as Work Digest.
func (h *Handler) ReadRecentMessages(ctx context.Context, aid, sid string, limit int) ([]map[string]any, error) {
	if h == nil || h.store == nil || h.client == nil || h.client.Runtime == nil {
		return nil, nil
	}
	if limit <= 0 || limit > 100 {
		limit = 40
	}
	row, err := h.store.GetSession(ctx, aid, sid)
	if err != nil || row == nil {
		return nil, err
	}
	nativeID := stringValue(row, "source_session_id")
	if nativeID == "" {
		nativeID = sid
	}
	agent, err := h.store.GetAgent(ctx, aid)
	if err != nil {
		return nil, err
	}
	kind := stringValue(agent, "kind")
	connID := stringValue(row, "connection_id")

	// Never wake a dormant Codex thread during background digest collection.
	if kind == "codex" {
		if _, readErr := h.client.Runtime.ReadModel(ctx, &pb.ReadModelRequest{
			Session: buildSessionRef(aid, nativeID, connID),
		}); readErr != nil {
			items, _, err := h.readCodexHistoryUnbound(ctx, row, nativeID, "", limit)
			return items, err
		}
	} else {
		if err := h.ensureNativeBindingForHistory(ctx, row); err != nil {
			return nil, err
		}
	}

	page, err := h.client.Runtime.GetHistoryPage(ctx, &pb.HistoryPageRequest{
		Session: buildSessionRef(aid, nativeID, connID),
		Limit:   uint32(limit),
	})
	if err != nil {
		if kind == "codex" {
			items, _, readErr := h.readCodexHistoryUnbound(ctx, row, nativeID, "", limit)
			if readErr == nil {
				return items, nil
			}
		}
		return nil, err
	}
	if page == nil || page.Session == nil || page.Session.SessionId != nativeID || page.Session.GetAgentId() != aid {
		return nil, nil
	}
	source := stringValue(row, "source_id")
	if source == "" {
		source = aid
	}
	items, _ := projectNativeHistoryPage(page.Items, aid, sid, nativeID, source, kind, false)
	return items, nil
}

func projectNativeHistoryPage(pageItems []*pb.NativeJson, aid, sid, nativeID, source, kind string, strict bool) ([]map[string]any, error) {
	rawItems := make([]map[string]any, 0, len(pageItems))
	for _, native := range pageItems {
		var item map[string]any
		if err := parseNativeJSON(native, &item); err != nil {
			if strict {
				return nil, err
			}
			continue
		}
		rawItems = append(rawItems, item)
	}
	if kind == "hermes" || kind == "hermes-ssh" {
		backfillHermesHistoryToolArgs(rawItems)
	}
	items := make([]map[string]any, 0, len(rawItems))
	for _, item := range rawItems {
		items = append(items, projectHistoryItem(item, aid, sid, nativeID, source, kind)...)
	}
	return items, nil
}

// Hermes state.db stores tool_calls arguments on the preceding assistant row while
// the role="tool" result row carries only tool_call_id + tool_name + content.
func backfillHermesHistoryToolArgs(rawItems []map[string]any) {
	type callSpec struct {
		name string
		args map[string]any
	}
	byCallID := map[string]callSpec{}
	for _, item := range rawItems {
		rawTC := item["tool_calls"]
		if rawTC == nil {
			continue
		}
		var calls []any
		switch v := rawTC.(type) {
		case []any:
			calls = v
		case string:
			trimmed := strings.TrimSpace(v)
			if strings.HasPrefix(trimmed, "[") {
				dec := json.NewDecoder(strings.NewReader(trimmed))
				dec.UseNumber()
				_ = dec.Decode(&calls)
			}
		}
		for _, elem := range calls {
			m, ok := elem.(map[string]any)
			if !ok {
				continue
			}
			callID := stringValue(m, "id")
			if callID == "" {
				callID = stringValue(m, "call_id")
			}
			if callID == "" {
				continue
			}
			fn, _ := m["function"].(map[string]any)
			name := stringValue(fn, "name")
			if name == "" {
				name = stringValue(m, "name")
			}
			var rawArgs any = m["arguments"]
			if fn != nil && fn["arguments"] != nil {
				rawArgs = fn["arguments"]
			}
			var parsedArgs map[string]any
			switch a := rawArgs.(type) {
			case map[string]any:
				parsedArgs = a
			case string:
				trimmed := strings.TrimSpace(a)
				if strings.HasPrefix(trimmed, "{") {
					dec := json.NewDecoder(strings.NewReader(trimmed))
					dec.UseNumber()
					_ = dec.Decode(&parsedArgs)
				}
			}
			byCallID[callID] = callSpec{name: name, args: parsedArgs}
		}
	}
	if len(byCallID) == 0 {
		return
	}
	for _, item := range rawItems {
		if stringValue(item, "role") != "tool" {
			continue
		}
		callID := stringValue(item, "tool_call_id")
		spec, ok := byCallID[callID]
		if !ok {
			continue
		}
		if item["tool_name"] == nil && item["name"] == nil && spec.name != "" {
			item["tool_name"] = spec.name
		}
		existingArgs, hasMap := item["args"].(map[string]any)
		if (!hasMap || len(existingArgs) == 0) && len(spec.args) > 0 {
			item["args"] = spec.args
		}
	}
}
func historyText(value any) string {
	if text, ok := value.(string); ok {
		return text
	}
	if value == nil {
		return ""
	}
	if parts, ok := value.([]any); ok {
		var b strings.Builder
		for _, part := range parts {
			if obj, ok := part.(map[string]any); ok {
				b.WriteString(stringValue(obj, "text"))
			} else if text, ok := part.(string); ok {
				b.WriteString(text)
			}
		}
		return b.String()
	}
	raw, _ := json.Marshal(value)
	return string(raw)
}
func projectHistoryItem(item map[string]any, aid, sid, nativeID, source, agentKind string) []map[string]any {
	turnID := stringValue(item, "turnId")
	var startedAt, completedAt string
	if agentKind == "codex" || agentKind == "codex-ssh" {
		startedAt = codexMilliseconds(item["startedAtMs"])
		completedAt = codexMilliseconds(item["completedAtMs"])
	}
	if nested, ok := item["item"].(map[string]any); ok {
		item = nested
	}
	role := stringValue(item, "role")
	kind := "message"
	if agentKind == "grok" || agentKind == "grok-ssh" || agentKind == "antigravity" || agentKind == "antigravity-ssh" {
		if nativeKind := stringValue(item, "kind"); nativeKind != "" {
			kind = nativeKind
		}
	}
	if agentKind == "codex" || role == "" {
		switch stringValue(item, "type") {
		case "userMessage":
			role = "user"
		case "reasoning":
			role = "assistant"
			kind = "thinking"
		case "agentMessage", "plan":
			role = "assistant"
		case "commandExecution", "fileChange", "mcpToolCall", "webSearch", "dynamicToolCall", "collabAgentToolCall", "subAgentActivity":
			role = "tool"
			kind = "tool"
		default:
			if role == "" {
				role = "system"
			}
		}
	}
	identity := item["row_id"]
	if identity == nil {
		identity = item["message_id"]
	}
	if identity == nil {
		identity = item["id"]
	}
	if identity == nil && agentKind == "hermes" && role == "tool" {
		if callID := stringValue(item, "tool_call_id"); callID != "" {
			identity = "tool-call:" + callID
		}
	}
	if identity == nil {
		return nil
	}
	key := fmt.Sprint(identity)
	if agentKind == "hermes" {
		sum := sha256.Sum256([]byte(source + "\x00" + nativeID + "\x00" + key))
		key = "history-message-" + hex.EncodeToString(sum[:])[:48]
	}
	content := item["text"]
	if content == nil {
		content = item["content"]
	}
	if content == nil {
		content = item["context"]
	}
	text := historyText(content)
	if strings.HasPrefix(text, "\x00json:") {
		var decoded any
		d := json.NewDecoder(strings.NewReader(text[6:]))
		d.UseNumber()
		if d.Decode(&decoded) == nil {
			text = historyText(decoded)
		}
	}
	if role == "user" {
		text = visibleHandoffUserText(text)
		if agentKind == "hermes" {
			text = visibleHermesUserText(text)
		}
	}
	if role == "tool" {
		kind = "tool"
	}
	stamp := item["created_at"]
	if stamp == nil {
		stamp = item["timestamp"]
	}
	created := "1970-01-01T00:00:00Z"
	if value, ok := stamp.(string); ok && value != "" {
		created = value
	} else if value, ok := stamp.(json.Number); ok {
		if seconds, err := strconv.ParseFloat(value.String(), 64); err == nil {
			created = time.UnixMicro(int64(seconds * 1e6)).UTC().Format(time.RFC3339Nano)
		}
	}
	if startedAt != "" {
		created = startedAt
	} else if completedAt != "" {
		created = completedAt
	}
	row := map[string]any{"id": key, "agent_id": aid, "session_id": sid, "role": role, "kind": kind, "text": text, "attachments": []any{}, "created_at": created, "command_id": nil, "tool": item["tool"]}
	if (agentKind == "codex" || agentKind == "codex-ssh" || agentKind == "antigravity" || agentKind == "antigravity-ssh") && role == "assistant" {
		row["delivery"] = item["delivery"]
		row["questions"] = item["questions"]
		if item["answered"] != nil {
			row["answered"] = item["answered"]
		}
	}
	if startedAt != "" || completedAt != "" {
		row["timestamp_source"] = "native"
	}
	if completedAt != "" {
		row["completed_at"] = completedAt
	}
	if turnID != "" && (agentKind == "codex" || agentKind == "codex-ssh") {
		row["turn_id"] = turnID
	}
	if (agentKind == "codex" || agentKind == "codex-ssh") && role == "user" {
		row["attachments"] = projection.CodexUserAttachments(item["content"], sid, key)
	}
	if (agentKind == "antigravity" || agentKind == "antigravity-ssh") && role == "user" {
		if nativeAtts := sanitizeNativeHistoryAttachments(item["attachments"]); len(nativeAtts) > 0 {
			row["attachments"] = nativeAtts
		}
	}
	if agentKind == "codex" || agentKind == "codex-ssh" {
		if images := projection.CodexGeneratedImages(item, sid, key); len(images) > 0 {
			row["role"], row["kind"], row["attachments"] = "assistant", "message", images
			return []map[string]any{row}
		}
	}
	if kind == "tool" {
		if tool, output := codexToolFromItem(item); tool != nil {
			row["tool"] = tool
			if text == "" {
				row["text"] = output
			}
		} else if existingTool, ok := row["tool"].(map[string]any); ok {
			if existingTool["arguments"] == nil {
				if rawIn, hasIn := existingTool["input"]; hasIn && rawIn != nil {
					switch v := rawIn.(type) {
					case map[string]any:
						existingTool["arguments"] = v
					case string:
						trimmed := strings.TrimSpace(v)
						if strings.HasPrefix(trimmed, "{") {
							var parsed map[string]any
							dec := json.NewDecoder(strings.NewReader(trimmed))
							dec.UseNumber()
							if dec.Decode(&parsed) == nil && parsed != nil {
								existingTool["arguments"] = parsed
							}
						}
					}
				}
			}
			if row["text"] == "" {
				if out := historyText(existingTool["output"]); out != "" {
					row["text"] = out
				} else if errMsg := historyText(existingTool["error"]); errMsg != "" {
					row["text"] = errMsg
				}
			}
		}
	}
	if kind == "tool" && row["tool"] == nil {
		name := item["name"]
		if agentKind == "hermes" && name == nil {
			name = item["tool_name"]
		}
		row["tool"] = map[string]any{"name": name, "arguments": item["args"]}
	}
	if (agentKind == "antigravity" || agentKind == "antigravity-ssh") && role == "assistant" && kind == "message" {
		if thinking := stringValue(item, "thinking"); thinking != "" {
			thought := map[string]any{}
			for key, value := range row {
				thought[key] = value
			}
			thought["id"] = key + "-thinking"
			thought["kind"] = "thinking"
			thought["text"] = thinking
			return []map[string]any{thought, row}
		}
	}
	return []map[string]any{row}
}

func (h *Handler) restoreNativeTaskItem(ctx context.Context, aid, sid string, item map[string]any) error {
	var events []store.Event
	err := h.store.WithTx(ctx, func(tx *sql.Tx) error {
		var err error
		events, err = projection.RestoreNativeTaskItemTx(ctx, tx, sid, aid, item)
		return err
	})
	if err != nil {
		return err
	}
	for _, event := range events {
		h.publishEvent(ctx, event.Type, event.Data)
	}
	return nil
}

func sanitizeNativeHistoryAttachments(raw any) []any {
	var slice []any
	switch typed := raw.(type) {
	case []any:
		slice = typed
	case []map[string]any:
		slice = make([]any, len(typed))
		for i, m := range typed {
			slice[i] = m
		}
	default:
		return nil
	}
	if len(slice) == 0 {
		return nil
	}
	out := make([]any, 0, len(slice))
	for _, elem := range slice {
		m, ok := elem.(map[string]any)
		if !ok {
			continue
		}
		id := strings.TrimSpace(stringValue(m, "id"))
		name := strings.TrimSpace(stringValue(m, "name"))
		media := strings.ToLower(strings.TrimSpace(stringValue(m, "media_type")))
		href := strings.TrimSpace(stringValue(m, "url"))
		if id == "" || name == "" || media == "" || href == "" {
			continue
		}
		if !strings.HasPrefix(href, "/api/v1/attachments/") && !strings.HasPrefix(href, "data:image/") {
			continue
		}
		out = append(out, map[string]any{
			"id":         id,
			"name":       name,
			"media_type": media,
			"url":        href,
		})
	}
	return out
}

func parseHistoryFlexTime(raw any) (time.Time, bool) {
	if t, ok := raw.(time.Time); ok {
		return t.UTC(), !t.IsZero()
	}
	s := strings.TrimSpace(fmt.Sprint(raw))
	if s == "" || s == "<nil>" {
		return time.Time{}, false
	}
	for _, layout := range []string{
		time.RFC3339Nano,
		time.RFC3339,
		"2006-01-02 15:04:05.999999999Z07:00",
		"2006-01-02 15:04:05.999999999",
		"2006-01-02 15:04:05",
	} {
		if t, err := time.Parse(layout, s); err == nil {
			return t.UTC(), true
		}
	}
	return time.Time{}, false
}

func stripAttachedFilesWrapper(text string) string {
	trimmed := strings.TrimSpace(text)
	if !strings.Contains(trimmed, "# Files mentioned by the user:") {
		return trimmed
	}
	const marker = "## My request:"
	if idx := strings.Index(trimmed, marker); idx >= 0 {
		if inner := strings.TrimSpace(trimmed[idx+len(marker):]); inner != "" {
			return inner
		}
	}
	return trimmed
}

func (h *Handler) enrichAntigravityCommandAttachments(ctx context.Context, aid, sid string, items []map[string]any, singlePage bool) {
	if h.store == nil || len(items) == 0 {
		return
	}
	hasUser := false
	for _, it := range items {
		if it["role"] == "user" {
			hasUser = true
			break
		}
	}
	if !hasUser {
		return
	}
	cmdRows, err := h.store.QueryRows(ctx,
		`SELECT id, action, state, text, attachments, created_at, updated_at
		 FROM commands
		 WHERE agent_id=? AND session_id=? AND attachments IS NOT NULL AND attachments != '' AND attachments != '[]'
		 ORDER BY row_id ASC`,
		aid, sid,
	)
	if err != nil || len(cmdRows) == 0 {
		return
	}

	type cmdCand struct {
		id          string
		state       string
		normText    string
		attachments []any
		createdAt   time.Time
		hasCreated  bool
		updatedAt   time.Time
		hasUpdated  bool
		used        bool
	}
	cands := make([]cmdCand, 0, len(cmdRows))
	for _, r := range cmdRows {
		act := stringValue(r, "action")
		if act != "send" && act != "enqueue" {
			continue
		}
		st := stringValue(r, "state")
		if st == "queued" {
			continue
		}
		atts := sanitizeNativeHistoryAttachments(r["attachments"])
		if len(atts) == 0 {
			continue
		}
		cTime, hasC := parseHistoryFlexTime(r["created_at"])
		uTime, hasU := parseHistoryFlexTime(r["updated_at"])
		cands = append(cands, cmdCand{
			id:          stringValue(r, "id"),
			state:       st,
			normText:    strings.TrimSpace(visibleHandoffUserText(stringValue(r, "text"))),
			attachments: atts,
			createdAt:   cTime,
			hasCreated:  hasC,
			updatedAt:   uTime,
			hasUpdated:  hasU,
		})
	}
	if len(cands) == 0 {
		return
	}

	nowUTC := time.Now().UTC()
	for _, it := range items {
		if it["role"] != "user" {
			continue
		}
		msgText := stripAttachedFilesWrapper(stringValue(it, "text"))
		msgTime, hasMsgTime := parseHistoryFlexTime(it["created_at"])
		validMsgTime := hasMsgTime && msgTime.Year() > 1970

		bestIdx := -1
		var bestDiff time.Duration
		bestFailed := true

		for idx := range cands {
			c := &cands[idx]
			if c.used || c.normText != msgText {
				continue
			}
			isFailed := c.state == "failed"
			if validMsgTime && c.hasCreated {
				winStart := c.createdAt.Add(-90 * time.Second)
				endBase := c.createdAt
				if c.hasUpdated && c.updatedAt.After(endBase) {
					endBase = c.updatedAt
				}
				if (c.state == "running" || c.state == "accepted" || c.state == "received") && nowUTC.After(endBase) {
					endBase = nowUTC
				}
				winEnd := endBase.Add(90 * time.Second)
				if msgTime.Before(winStart) || msgTime.After(winEnd) {
					continue
				}
				diff := msgTime.Sub(c.createdAt)
				if diff < 0 {
					diff = -diff
				}
				if bestIdx == -1 || (bestFailed && !isFailed) || (bestFailed == isFailed && diff < bestDiff) {
					bestIdx = idx
					bestDiff = diff
					bestFailed = isFailed
				}
			} else if !validMsgTime && singlePage {
				if bestIdx == -1 || (bestFailed && !isFailed) {
					bestIdx = idx
					bestFailed = isFailed
				}
			}
		}

		if bestIdx >= 0 {
			cands[bestIdx].used = true
			it["attachments"] = cands[bestIdx].attachments
			if it["command_id"] == nil {
				it["command_id"] = cands[bestIdx].id
			}
		}
	}
}
