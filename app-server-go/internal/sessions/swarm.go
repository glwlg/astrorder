package sessions

import (
	"context"
	"encoding/json"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"

	"astrorder.dev/app-server/internal/jsoncodec"
	"astrorder.dev/app-server/internal/store"
	pb "astrorder.dev/contracts/gen/go/astrorder/sessiond/v1"
)

const (
	swarmActiveFreshTTL         = 5 * time.Second
	swarmActiveStaleTTL         = 45 * time.Second
	swarmIdleFreshTTL           = 30 * time.Second
	swarmIdleStaleTTL           = 5 * time.Minute
	swarmNegativeActiveFreshTTL = 15 * time.Second
	swarmNegativeActiveStaleTTL = 60 * time.Second
	swarmNegativeIdleFreshTTL   = 60 * time.Second
	swarmNegativeIdleStaleTTL   = 5 * time.Minute
	swarmCacheMaxEntries        = 512
	swarmFlightTimeout          = 20 * time.Second
)

type cachedSwarmResponse struct {
	body       []byte
	updatedAt  string
	freshUntil time.Time
	staleUntil time.Time
}

func swarmWorkingCount(payload map[string]any) int {
	if payload == nil {
		return 0
	}
	switch sum := payload["summary"].(type) {
	case map[string]int:
		return sum["working"]
	case map[string]any:
		switch v := sum["working"].(type) {
		case int:
			return v
		case int64:
			return int(v)
		case float64:
			return int(v)
		case json.Number:
			if n, err := v.Int64(); err == nil {
				return int(n)
			}
		}
	}
	return 0
}

type swarmResponseFlight struct {
	done   chan struct{}
	status int
	body   []byte
	errMsg string
}

func (h *Handler) handleGetSessionSwarm(w http.ResponseWriter, r *http.Request, sid string) {
	ctx := r.Context()
	aid := strings.TrimSpace(r.URL.Query().Get("agent_id"))
	if aid == "" {
		writeJSONError(w, 422, "agent_id is required")
		return
	}
	agent, err := h.store.GetAgent(ctx, aid)
	if err != nil {
		writeJSONError(w, 500, "Agent storage unavailable")
		return
	}
	if agent == nil {
		writeJSONError(w, 404, "Agent was not found")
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

	kind := stringValue(agent, "kind")
	if kind == "hermes" {
		h.handleGetHermesSessionSwarm(w, r, aid, sid, agent, row)
		return
	}
	if kind != "antigravity" && kind != "antigravity-ssh" {
		writeJSON(w, http.StatusOK, map[string]any{
			"supported":              false,
			"available":              false,
			"active":                 false,
			"kind":                   "none",
			"title":                  "",
			"coordinator_session_id": "",
			"current_session_id":     sid,
			"is_coordinator":         true,
			"summary": map[string]int{
				"total":   0,
				"working": 0,
				"waiting": 0,
				"stopped": 0,
				"killed":  0,
			},
			"members":    []any{},
			"board":      []any{},
			"updated_at": "",
		})
		return
	}

	if h.client == nil || h.client.Runtime == nil {
		writeJSONError(w, 503, "Session daemon runtime query is unavailable")
		return
	}

	memberConvID := strings.TrimSpace(r.URL.Query().Get("member_conversation_id"))
	var memberLimitPtr *int32
	if rawLimit := strings.TrimSpace(r.URL.Query().Get("member_limit")); rawLimit != "" {
		parsed, convErr := strconv.Atoi(rawLimit)
		if convErr != nil || parsed < 1 || parsed > 60 {
			writeJSONError(w, 422, "member_limit must be between 1 and 60")
			return
		}
		v := int32(parsed)
		memberLimitPtr = &v
	}

	target, err := h.resolveRuntimeTarget(ctx, agent)
	if err != nil {
		writeJSONError(w, 503, err.Error())
		return
	}

	nativeID := stringValue(row, "source_session_id")
	if nativeID == "" {
		nativeID = sid
	}
	readonly := stringValue(row, "control_state") == "readonly"
	query := &pb.AntigravitySessionSwarmQuery{
		ConversationId: nativeID,
		Readonly:       &readonly,
	}
	if memberConvID != "" {
		query.MemberConversationId = &memberConvID
	}
	if memberLimitPtr != nil {
		query.MemberLimit = memberLimitPtr
	}

	bypassCache := r.URL.Query().Get("refresh") == "1" || r.URL.Query().Get("refresh") == "true"
	cacheable := memberConvID == "" && memberLimitPtr == nil
	// Keep status and title in the cache key so lifecycle/rename transitions reflect immediately,
	// while tracking updated_at inside the cache entry so frequent turn-activity timestamp ticks
	// hit stale-while-revalidate instead of causing cold blocking RPC misses.
	rowUpdatedAt := stringValue(row, "updated_at")
	cacheKey := aid + "\x00" + sid + "\x00" + stringValue(row, "status") + "\x00" + stringValue(row, "title")

	if cacheable && !bypassCache {
		startSwarmFlight := func(flight *swarmResponseFlight, updatedAt string) {
			runCtx, cancel := context.WithTimeout(context.Background(), swarmFlightTimeout)
			defer cancel()
			statusCode, payload, errMsg := h.computeSessionSwarmPayload(runCtx, aid, sid, nativeID, row, target, query)
			var body []byte
			if errMsg == "" {
				body, _ = jsoncodec.Marshal(payload)
				body = append(body, '\n')
			}
			h.swarmCacheMu.Lock()
			if h.swarmFlights[cacheKey] == flight {
				delete(h.swarmFlights, cacheKey)
			}
			if errMsg == "" && statusCode == http.StatusOK && len(body) > 0 {
				if needsUpgrade, _ := payload["needs_daemon_upgrade"].(bool); !needsUpgrade {
					avail, _ := payload["available"].(bool)
					if h.swarmCache == nil {
						h.swarmCache = make(map[string]cachedSwarmResponse)
					}
					now := time.Now()
					if len(h.swarmCache) >= swarmCacheMaxEntries {
						for k, v := range h.swarmCache {
							if !now.Before(v.staleUntil) {
								delete(h.swarmCache, k)
							}
						}
					}
					var freshTTL, staleTTL time.Duration
					if avail {
						freshTTL = swarmActiveFreshTTL
						staleTTL = swarmActiveStaleTTL
						if stringValue(row, "status") == "idle" && swarmWorkingCount(payload) == 0 {
							freshTTL = swarmIdleFreshTTL
							staleTTL = swarmIdleStaleTTL
						}
					} else {
						// Negative cache for non-swarm sessions prevents repeated 500ms+ remote RPC misses.
						freshTTL = swarmNegativeActiveFreshTTL
						staleTTL = swarmNegativeActiveStaleTTL
						if stringValue(row, "status") == "idle" {
							freshTTL = swarmNegativeIdleFreshTTL
							staleTTL = swarmNegativeIdleStaleTTL
						}
					}
					h.swarmCache[cacheKey] = cachedSwarmResponse{
						body:       body,
						updatedAt:  updatedAt,
						freshUntil: now.Add(freshTTL),
						staleUntil: now.Add(staleTTL),
					}
				}
			}
			flight.status = statusCode
			flight.body = body
			flight.errMsg = errMsg
			close(flight.done)
			h.swarmCacheMu.Unlock()
		}

		now := time.Now()
		h.swarmCacheMu.Lock()
		if entry, ok := h.swarmCache[cacheKey]; ok && now.Before(entry.staleUntil) {
			body := entry.body
			var bgFlight *swarmResponseFlight
			needsRefresh := !now.Before(entry.freshUntil) || entry.updatedAt != rowUpdatedAt
			if needsRefresh {
				if h.swarmFlights == nil {
					h.swarmFlights = make(map[string]*swarmResponseFlight)
				}
				if _, inFlight := h.swarmFlights[cacheKey]; !inFlight {
					bgFlight = &swarmResponseFlight{done: make(chan struct{})}
					h.swarmFlights[cacheKey] = bgFlight
				}
			}
			h.swarmCacheMu.Unlock()
			if bgFlight != nil {
				go startSwarmFlight(bgFlight, rowUpdatedAt)
			}
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write(body)
			return
		}
		if existing, ok := h.swarmFlights[cacheKey]; ok {
			h.swarmCacheMu.Unlock()
			select {
			case <-existing.done:
				if existing.errMsg != "" {
					writeJSONError(w, existing.status, existing.errMsg)
					return
				}
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(existing.status)
				_, _ = w.Write(existing.body)
			case <-ctx.Done():
			}
			return
		}
		flight := &swarmResponseFlight{done: make(chan struct{})}
		if h.swarmFlights == nil {
			h.swarmFlights = make(map[string]*swarmResponseFlight)
		}
		h.swarmFlights[cacheKey] = flight
		h.swarmCacheMu.Unlock()

		go startSwarmFlight(flight, rowUpdatedAt)

		select {
		case <-flight.done:
			if flight.errMsg != "" {
				writeJSONError(w, flight.status, flight.errMsg)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(flight.status)
			_, _ = w.Write(flight.body)
		case <-ctx.Done():
		}
		return
	}

	statusCode, payload, errMsg := h.computeSessionSwarmPayload(ctx, aid, sid, nativeID, row, target, query)
	if errMsg != "" {
		writeJSONError(w, statusCode, errMsg)
		return
	}
	writeJSON(w, statusCode, payload)
}

func (h *Handler) computeSessionSwarmPayload(
	ctx context.Context,
	aid string,
	sid string,
	nativeID string,
	row map[string]any,
	target *pb.RuntimeTarget,
	query *pb.AntigravitySessionSwarmQuery,
) (int, map[string]any, string) {
	resp, err := h.client.Runtime.QueryNative(ctx, &pb.NativeQueryRequest{
		Target: target,
		Query:  &pb.NativeQueryRequest_AntigravitySessionSwarm{AntigravitySessionSwarm: query},
	})
	if err != nil {
		// Gracefully degrade if the running small kernel hasn't been upgraded yet.
		if isPreUpgradeAntigravitySSHError(err) || strings.Contains(err.Error(), "unsupported Antigravity read query") || strings.Contains(err.Error(), "native query request is invalid") {
			return http.StatusOK, map[string]any{
				"supported":              true,
				"available":              false,
				"active":                 false,
				"needs_daemon_upgrade":   true,
				"kind":                   "swarm",
				"title":                  "",
				"coordinator_session_id": nativeID,
				"current_session_id":     sid,
				"is_coordinator":         true,
				"summary": map[string]int{
					"total":   0,
					"working": 0,
					"waiting": 0,
					"stopped": 0,
					"killed":  0,
				},
				"members":    []any{},
				"board":      []any{},
				"updated_at": "",
			}, ""
		}
		if strings.Contains(err.Error(), "does not belong to this Swarm") {
			return 404, nil, err.Error()
		}
		return 503, nil, "Antigravity Swarm query failed: " + err.Error()
	}

	var payload map[string]any
	if err := parseNativeJSON(resp.GetResult(), &payload); err != nil || payload == nil {
		return 502, nil, "Invalid Antigravity Swarm response"
	}

	// Enrich member rows with agent_id, live owned status reconciliation, catalog presence, and priority sorting.
	// Also mark non-coordinator Swarm/subagent child sessions ephemeral so they stay out of the main sidebar rail.
	if rawMembers, ok := payload["members"].([]any); ok {
		type memberEntry struct {
			data        map[string]any
			origIndex   int
			ownedActive bool
			isCoord     bool
		}
		entries := make([]memberEntry, 0, len(rawMembers))
		nativeWorking := 0
		coordNativeTitle := ""
		coordStoredTitle := ""

		for idx, item := range rawMembers {
			m, ok := item.(map[string]any)
			if !ok {
				continue
			}
			m["agent_id"] = aid
			cid := stringValue(m, "conversation_id")
			isCoord, _ := m["is_coordinator"].(bool)
			nativeMemberTitle := strings.TrimSpace(stringValue(m, "title"))
			if isCoord {
				coordNativeTitle = nativeMemberTitle
			}
			state := strings.TrimSpace(stringValue(m, "state"))
			if state == "working" {
				nativeWorking++
			}
			inCatalog := false
			ownedActive := false
			if cid != "" {
				var existing map[string]any
				if cid == sid || cid == nativeID {
					existing = row
					inCatalog = true
				} else if found, getErr := h.store.GetSession(ctx, aid, cid); getErr == nil && found != nil {
					existing = found
					inCatalog = true
				}
				if existing != nil {
					if isOwnedSessionRunning(existing) {
						ownedActive = true
					}
					storedTitle := strings.TrimSpace(stringValue(existing, "title"))
					if !store.IsPlaceholderSessionTitle(storedTitle, cid) {
						m["title"] = storedTitle
						if isCoord {
							coordStoredTitle = storedTitle
						}
					}
					if !isCoord {
						patch := map[string]any{}
						if existing["ephemeral"] != true {
							patch["ephemeral"] = true
						}
						memberName := strings.TrimSpace(stringValue(m, "name"))
						existingTitle := storedTitle
						if memberName != "" && store.IsPlaceholderSessionTitle(existingTitle, cid) {
							patch["title"] = "@" + memberName
						}
						if len(patch) > 0 {
							if updated, upErr := h.store.UpdateSession(ctx, aid, cid, patch); upErr == nil && updated != nil {
								h.publishEvent(ctx, "session.upsert", updated)
							}
						}
					}
				}
			}
			m["in_catalog"] = inCatalog
			entries = append(entries, memberEntry{
				data:        m,
				origIndex:   idx,
				ownedActive: ownedActive,
				isCoord:     isCoord,
			})
		}

		if coordStoredTitle != "" {
			payloadTitle := strings.TrimSpace(stringValue(payload, "title"))
			if payloadTitle == "" || payloadTitle == coordNativeTitle || store.IsPlaceholderSessionTitle(payloadTitle, sid) {
				payload["title"] = coordStoredTitle
			}
		}

		// Reconcile live owned ACP runtime state when native conversation_summaries.db lags
		// (e.g. coordinator woke up to synthesize finished subagent reports while not_fully_idle=0).
		for _, e := range entries {
			state := strings.TrimSpace(stringValue(e.data, "state"))
			if state == "killed" || state == "working" || !e.ownedActive {
				continue
			}
			if !e.isCoord || nativeWorking == 0 {
				e.data["state"] = "working"
				nativeWorking++
			}
		}

		// Sort members so running ("working") always appear first, followed by waiting, stopped, killed.
		// Within the same state, keep coordinator first, then most recently updated first.
		sort.SliceStable(entries, func(i, j int) bool {
			ri := swarmStateRank(stringValue(entries[i].data, "state"))
			rj := swarmStateRank(stringValue(entries[j].data, "state"))
			if ri != rj {
				return ri < rj
			}
			if entries[i].isCoord != entries[j].isCoord {
				return entries[i].isCoord
			}
			ui := strings.TrimSpace(stringValue(entries[i].data, "updated_at"))
			uj := strings.TrimSpace(stringValue(entries[j].data, "updated_at"))
			if ui != uj {
				return ui > uj
			}
			return entries[i].origIndex < entries[j].origIndex
		})

		summary := map[string]int{
			"total":   len(entries),
			"working": 0,
			"waiting": 0,
			"stopped": 0,
			"killed":  0,
		}
		sortedMembers := make([]any, 0, len(entries))
		for _, e := range entries {
			sortedMembers = append(sortedMembers, e.data)
			switch strings.TrimSpace(stringValue(e.data, "state")) {
			case "working":
				summary["working"]++
			case "waiting":
				summary["waiting"]++
			case "killed":
				summary["killed"]++
			default:
				summary["stopped"]++
			}
		}
		payload["members"] = sortedMembers
		payload["summary"] = summary
		available, _ := payload["available"].(bool)
		payload["active"] = available && summary["working"] > 0
	}

	return http.StatusOK, payload, ""
}

func isOwnedSessionRunning(sess map[string]any) bool {
	if sess == nil {
		return false
	}
	if strings.TrimSpace(stringValue(sess, "control_state")) != "owned" {
		return false
	}
	status := strings.TrimSpace(stringValue(sess, "status"))
	return status == "running" || status == "waiting_approval"
}

func swarmStateRank(state string) int {
	switch strings.TrimSpace(state) {
	case "working":
		return 0
	case "waiting":
		return 1
	case "stopped":
		return 2
	case "killed":
		return 3
	default:
		return 4
	}
}
