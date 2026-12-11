package sessions

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	pb "astrorder.dev/contracts/gen/go/astrorder/sessiond/v1"
)

const (
	hermesSwarmSyntheticPrefix = "subagent:"
	hermesNativeHistoryTimeout = 6 * time.Second
)

var (
	hermesAsyncBatchHeaderRE = regexp.MustCompile(`(?i)\[ASYNC DELEGATION(?: BATCH)? COMPLETE\s*[—–-]+\s*([A-Za-z0-9_.-]+)\]`)
	hermesAsyncModelRE       = regexp.MustCompile(`(?m)\bModel:\s*([^\s|]+)`)
	hermesAsyncTaskBlockRE   = regexp.MustCompile(`(?m)^---\s*([✓✗✘×!?\w]+)?\s*TASK\s+(\d+)/(\d+):\s*(.*)$`)
)

type hermesSubagentRecord struct {
	key            string
	subagentID     string
	childSessionID string
	delegationID   string
	taskIndex      int
	name           string
	role           string
	goal           string
	model          string
	state          string // working | waiting | stopped | killed
	lastMessage    string
	summary        string
	updatedAt      string
	depth          int
	order          int
	toolCount      int
	toolName       string
	toolPreview    string
	toolHistory    []map[string]string
	fromLiveTask   bool
}

func (h *Handler) handleGetHermesSessionSwarm(
	w http.ResponseWriter,
	r *http.Request,
	aid string,
	sid string,
	agent map[string]any,
	row map[string]any,
) {
	ctx := r.Context()
	memberConvID := strings.TrimSpace(r.URL.Query().Get("member_conversation_id"))
	memberLimit := 24
	if rawLimit := strings.TrimSpace(r.URL.Query().Get("member_limit")); rawLimit != "" {
		parsed, convErr := strconv.Atoi(rawLimit)
		if convErr != nil || parsed < 1 || parsed > 60 {
			writeJSONError(w, 422, "member_limit must be between 1 and 60")
			return
		}
		memberLimit = parsed
	}

	nativeID := stringValue(row, "source_session_id")
	if nativeID == "" {
		nativeID = sid
	}

	bypassCache := r.URL.Query().Get("refresh") == "1" || r.URL.Query().Get("refresh") == "true"
	cacheable := memberConvID == ""
	rowUpdatedAt := stringValue(row, "updated_at")
	cacheKey := "hermes\x00" + aid + "\x00" + sid + "\x00" + stringValue(row, "status") + "\x00" + stringValue(row, "title")

	if cacheable && !bypassCache {
		startFlight := func(flight *swarmResponseFlight, updatedAt string) {
			runCtx, cancel := context.WithTimeout(context.Background(), swarmFlightTimeout)
			defer cancel()
			payload := h.computeHermesSessionSwarmPayload(runCtx, aid, sid, nativeID, agent, row, "", memberLimit)
			body, _ := json.Marshal(payload)
			body = append(body, '\n')
			h.swarmCacheMu.Lock()
			if h.swarmFlights[cacheKey] == flight {
				delete(h.swarmFlights, cacheKey)
			}
			if len(body) > 0 {
				avail, _ := payload["available"].(bool)
				sessIdle := stringValue(row, "status") == "idle"
				if avail || sessIdle {
					if h.swarmCache == nil {
						h.swarmCache = make(map[string]cachedSwarmResponse)
					}
					now := time.Now()
					freshTTL := swarmActiveFreshTTL
					staleTTL := swarmActiveStaleTTL
					if sessIdle && swarmWorkingCount(payload) == 0 {
						freshTTL = swarmIdleFreshTTL
						staleTTL = swarmIdleStaleTTL
					}
					h.swarmCache[cacheKey] = cachedSwarmResponse{
						body:       body,
						updatedAt:  updatedAt,
						freshUntil: now.Add(freshTTL),
						staleUntil: now.Add(staleTTL),
					}
				}
			}
			flight.status = http.StatusOK
			flight.body = body
			close(flight.done)
			h.swarmCacheMu.Unlock()
		}

		now := time.Now()
		h.swarmCacheMu.Lock()
		if entry, ok := h.swarmCache[cacheKey]; ok && now.Before(entry.staleUntil) {
			body := entry.body
			var bgFlight *swarmResponseFlight
			if !now.Before(entry.freshUntil) || entry.updatedAt != rowUpdatedAt {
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
				go startFlight(bgFlight, rowUpdatedAt)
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

		go startFlight(flight, rowUpdatedAt)

		select {
		case <-flight.done:
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(flight.status)
			_, _ = w.Write(flight.body)
		case <-ctx.Done():
		}
		return
	}

	payload := h.computeHermesSessionSwarmPayload(ctx, aid, sid, nativeID, agent, row, memberConvID, memberLimit)
	writeJSON(w, http.StatusOK, payload)
}

func (h *Handler) computeHermesSessionSwarmPayload(
	ctx context.Context,
	aid string,
	sid string,
	nativeID string,
	agent map[string]any,
	row map[string]any,
	memberConvID string,
	memberLimit int,
) map[string]any {
	tasks, _ := h.store.ListSessionTasksBounded(ctx, aid, sid, defaultListTasksMaxTerminal)
	messages, _ := h.store.QueryRows(
		ctx,
		`SELECT id, role, kind, text, tool, created_at FROM messages WHERE agent_id=? AND session_id=? AND (COALESCE(tool,'') LIKE '%delegate_task%' OR COALESCE(text,'') LIKE '%ASYNC DELEGATION%') ORDER BY row_id ASC`,
		aid,
		sid,
	)

	// Best-effort native history probe discovers historical or CLI-initiated delegate_task runs
	// that were never mirrored into Astrorder's local messages/tasks tables.
	nativeMsgs, nativeInfo := h.queryHermesSessionMessagesBestEffort(ctx, agent, nativeID)

	records, board := collectHermesSubagents(tasks, messages, nativeMsgs, row)
	coordTitle := strings.TrimSpace(stringValue(row, "title"))
	if coordTitle == "" {
		coordTitle = strings.TrimSpace(stringValue(nativeInfo, "title"))
	}
	coordModel := strings.TrimSpace(stringValue(row, "selected_model"))
	if coordModel == "" {
		coordModel = strings.TrimSpace(stringValue(nativeInfo, "model"))
	}
	coordUpdatedAt := strings.TrimSpace(stringValue(row, "updated_at"))
	coordState := "stopped"
	if s := strings.TrimSpace(stringValue(row, "status")); s == "running" || s == "waiting_approval" {
		coordState = "working"
	}

	if len(records) == 0 {
		out := map[string]any{
			"supported":              true,
			"available":              false,
			"active":                 false,
			"kind":                   "subagents",
			"title":                  coordTitle,
			"coordinator_session_id": sid,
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
			"updated_at": coordUpdatedAt,
		}
		if memberConvID != "" {
			out["member_conversation_id"] = memberConvID
			out["member_messages"] = []any{}
		}
		return out
	}

	workingChildren := 0
	for _, rec := range records {
		if rec.state == "working" {
			workingChildren++
		}
	}
	if coordState == "stopped" && workingChildren > 0 {
		coordState = "waiting"
	}

	type memberEntry struct {
		data      map[string]any
		isCoord   bool
		origIndex int
	}
	entries := make([]memberEntry, 0, len(records)+1)
	coordMember := map[string]any{
		"name":            "Hermes",
		"role":            "主控",
		"is_coordinator":  true,
		"conversation_id": sid,
		"agent_id":        aid,
		"in_catalog":      true,
		"model":           coordModel,
		"workspace_mode":  "inherit",
		"state":           coordState,
		"title":           coordTitle,
		"updated_at":      coordUpdatedAt,
	}
	entries = append(entries, memberEntry{data: coordMember, isCoord: true, origIndex: -1})

	latestUpdated := coordUpdatedAt
	var selectedRec *hermesSubagentRecord
	for idx, rec := range records {
		convID := rec.childSessionID
		inCatalog := false
		if convID != "" {
			if found, err := h.store.GetSession(ctx, aid, convID); err == nil && found != nil {
				inCatalog = true
			}
		} else {
			idPart := rec.subagentID
			if idPart == "" {
				idPart = rec.key
			}
			convID = hermesSwarmSyntheticPrefix + idPart
		}
		if memberConvID != "" && (convID == memberConvID || (rec.subagentID != "" && memberConvID == hermesSwarmSyntheticPrefix+rec.subagentID)) {
			rCopy := rec
			selectedRec = &rCopy
		}
		if rec.updatedAt > latestUpdated {
			latestUpdated = rec.updatedAt
		}
		lastMsg := rec.lastMessage
		if lastMsg == "" && rec.toolName != "" {
			if rec.toolPreview != "" {
				lastMsg = rec.toolName + " · " + rec.toolPreview
			} else {
				lastMsg = "调用 " + rec.toolName
			}
		}
		if lastMsg == "" {
			lastMsg = rec.summary
		}
		m := map[string]any{
			"name":                   rec.name,
			"role":                   rec.role,
			"is_coordinator":         false,
			"conversation_id":        convID,
			"parent_conversation_id": sid,
			"agent_id":               aid,
			"in_catalog":             inCatalog,
			"model":                  rec.model,
			"workspace_mode":         "inherit",
			"state":                  rec.state,
			"brief":                  rec.goal,
			"title":                  rec.name,
			"last_message":           truncateSwarmText(lastMsg, 220),
			"updated_at":             rec.updatedAt,
			"spawned_by":             "Hermes",
			"nesting_depth":          rec.depth,
		}
		entries = append(entries, memberEntry{data: m, isCoord: false, origIndex: idx})
	}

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

	payload := map[string]any{
		"supported":              true,
		"available":              true,
		"active":                 summary["working"] > 0,
		"kind":                   "subagents",
		"title":                  coordTitle,
		"coordinator_session_id": sid,
		"current_session_id":     sid,
		"is_coordinator":         true,
		"summary":                summary,
		"members":                sortedMembers,
		"board":                  board,
		"updated_at":             latestUpdated,
	}

	if memberConvID != "" {
		payload["member_conversation_id"] = memberConvID
		payload["member_messages"] = h.buildHermesMemberPreviewMessages(ctx, agent, sid, memberConvID, memberLimit, selectedRec, nativeMsgs)
	}
	return payload
}

func (h *Handler) queryHermesSessionMessagesBestEffort(
	ctx context.Context,
	agent map[string]any,
	sessionID string,
) ([]map[string]any, map[string]any) {
	if h.client == nil || h.client.Runtime == nil || strings.TrimSpace(sessionID) == "" {
		return nil, nil
	}
	target, err := h.resolveRuntimeTarget(ctx, agent)
	if err != nil {
		return nil, nil
	}
	qCtx, cancel := context.WithTimeout(ctx, hermesNativeHistoryTimeout)
	defer cancel()
	resp, err := h.client.Runtime.QueryNative(qCtx, &pb.NativeQueryRequest{
		Target: target,
		Query: &pb.NativeQueryRequest_HermesSessionHistory{
			HermesSessionHistory: &pb.HermesSessionHistoryQuery{SessionId: sessionID},
		},
	})
	if err != nil || resp == nil || resp.GetResult() == nil {
		return nil, nil
	}
	var parsed map[string]any
	if err := parseNativeJSON(resp.GetResult(), &parsed); err != nil || parsed == nil {
		return nil, nil
	}
	if inner, ok := parsed["result"].(map[string]any); ok && inner != nil {
		parsed = inner
	}
	info, _ := parsed["info"].(map[string]any)
	rawMsgs, _ := parsed["messages"].([]any)
	out := make([]map[string]any, 0, len(rawMsgs))
	for _, item := range rawMsgs {
		if m, ok := item.(map[string]any); ok {
			out = append(out, m)
		}
	}
	return out, info
}

func collectHermesSubagents(
	tasks []map[string]any,
	storedMsgs []map[string]any,
	nativeMsgs []map[string]any,
	parentRow map[string]any,
) ([]hermesSubagentRecord, []any) {
	byKey := map[string]*hermesSubagentRecord{}
	bySubID := map[string]*hermesSubagentRecord{}
	byDelegSlot := map[string]*hermesSubagentRecord{}
	orderList := make([]*hermesSubagentRecord, 0)
	board := make([]any, 0)
	seenBoard := map[string]bool{}

	addBoard := func(id, kind, author string, targets []string, text, createdAt string) {
		text = strings.TrimSpace(text)
		if text == "" || seenBoard[id] {
			return
		}
		seenBoard[id] = true
		board = append(board, map[string]any{
			"id":         id,
			"kind":       kind,
			"author":     author,
			"targets":    targets,
			"text":       truncateSwarmText(text, 400),
			"created_at": createdAt,
		})
	}

	upsert := func(subID, childID, delegID string, taskIdx int) *hermesSubagentRecord {
		var rec *hermesSubagentRecord
		if subID != "" {
			rec = bySubID[subID]
		}
		slotKey := ""
		if delegID != "" {
			slotKey = fmt.Sprintf("%s:%d", delegID, taskIdx)
			if rec == nil {
				rec = byDelegSlot[slotKey]
			}
		}
		if rec == nil && childID != "" {
			rec = byKey[childID]
		}
		if rec == nil {
			key := subID
			if key == "" {
				key = childID
			}
			if key == "" {
				key = slotKey
			}
			if key == "" {
				key = fmt.Sprintf("subagent-%d", len(orderList)+1)
			}
			rec = &hermesSubagentRecord{
				key:       key,
				role:      "子代理",
				state:     "stopped",
				taskIndex: taskIdx,
				depth:     1,
				order:     len(orderList),
			}
			byKey[key] = rec
			orderList = append(orderList, rec)
		}
		if subID != "" {
			rec.subagentID = subID
			bySubID[subID] = rec
		}
		if childID != "" {
			rec.childSessionID = childID
			byKey[childID] = rec
		}
		if delegID != "" {
			rec.delegationID = delegID
			rec.taskIndex = taskIdx
			byDelegSlot[slotKey] = rec
		}
		return rec
	}

	// 1. Live & persisted subagent tasks (projected in real time from Hermes subagent.* events)
	for _, t := range tasks {
		if stringValue(t, "kind") != "subagent" {
			continue
		}
		prog, _ := t["progress"].(map[string]any)
		subID := strings.TrimSpace(stringValue(prog, "subagent_id"))
		childID := strings.TrimSpace(stringValue(prog, "child_session_id"))
		if childID == "" {
			childID = strings.TrimSpace(stringValue(t, "target_id"))
		}
		delegID := strings.TrimSpace(stringValue(prog, "delegation_id"))
		taskIdx := intFromAny(prog["task_index"])
		if subID == "" && childID == "" && delegID == "" {
			subID = strings.TrimPrefix(strings.TrimSpace(stringValue(t, "id")), "hermes:subagent:")
		}
		rec := upsert(subID, childID, delegID, taskIdx)
		rec.fromLiveTask = true
		goal := strings.TrimSpace(stringValue(prog, "goal"))
		if goal == "" {
			goal = strings.TrimSpace(stringValue(t, "title"))
		}
		if goal != "" {
			rec.goal = goal
		}
		if model := strings.TrimSpace(stringValue(prog, "model")); model != "" {
			rec.model = model
		}
		if d := intFromAny(prog["depth"]); d > 0 {
			rec.depth = d
		}
		if tc := intFromAny(prog["tool_count"]); tc > rec.toolCount {
			rec.toolCount = tc
		}
		if tn := strings.TrimSpace(stringValue(prog, "tool_name")); tn != "" {
			rec.toolName = tn
		}
		if tp := strings.TrimSpace(stringValue(prog, "tool_preview")); tp != "" {
			rec.toolPreview = tp
		}
		if sum := strings.TrimSpace(stringValue(prog, "summary")); sum != "" {
			rec.summary = sum
		}
		if txt := strings.TrimSpace(stringValue(prog, "text")); txt != "" && rec.lastMessage == "" {
			rec.lastMessage = txt
		}
		if hist := parseHermesToolHistory(prog); len(hist) > 0 {
			rec.toolHistory = hist
		}
		st := mapHermesSubagentState(stringValue(t, "status"), stringValue(prog, "native_status"))
		rec.state = st
		if up := strings.TrimSpace(stringValue(t, "updated_at")); up > rec.updatedAt {
			rec.updatedAt = up
		}
	}

	// 2. Parse delegate_task tool results & async completion batches from both native history and local messages
	parentIdle := strings.TrimSpace(stringValue(parentRow, "status")) == "idle"
	completedDelegations := map[string]hermesAsyncBatchCompletion{}
	parseCompletionText := func(text, ts string) {
		m := hermesAsyncBatchHeaderRE.FindStringSubmatch(text)
		if len(m) < 2 {
			return
		}
		delegID := strings.TrimSpace(m[1])
		comp := completedDelegations[delegID]
		comp.completed = true
		comp.updatedAt = ts
		if mm := hermesAsyncModelRE.FindStringSubmatch(text); len(mm) >= 2 {
			comp.model = strings.TrimSpace(mm[1])
		}
		if comp.tasks == nil {
			comp.tasks = map[int]hermesAsyncTaskCompletion{}
		}
		locs := hermesAsyncTaskBlockRE.FindAllStringSubmatchIndex(text, -1)
		for i, loc := range locs {
			idxStr := text[loc[4]:loc[5]]
			taskNum, _ := strconv.Atoi(idxStr)
			if taskNum <= 0 {
				continue
			}
			mark := ""
			if loc[2] >= 0 && loc[3] >= 0 {
				mark = strings.TrimSpace(text[loc[2]:loc[3]])
			}
			goalLine := ""
			if loc[8] >= 0 && loc[9] >= 0 {
				goalLine = strings.TrimSpace(text[loc[8]:loc[9]])
			}
			bodyEnd := len(text)
			if i+1 < len(locs) {
				bodyEnd = locs[i+1][0]
			}
			body := strings.TrimSpace(text[loc[1]:bodyEnd])
			st := "stopped"
			if strings.Contains(strings.ToLower(mark), "interrupt") || strings.Contains(mark, "⏹") {
				st = "killed"
			}
			comp.tasks[taskNum-1] = hermesAsyncTaskCompletion{
				goal:    goalLine,
				summary: body,
				state:   st,
			}
		}
		completedDelegations[delegID] = comp
	}

	parseDelegateJSON := func(raw string, ts string) {
		trimmed := strings.TrimSpace(raw)
		if !strings.HasPrefix(trimmed, "{") {
			return
		}
		var doc map[string]any
		if err := json.Unmarshal([]byte(trimmed), &doc); err != nil || doc == nil {
			return
		}
		delegID := strings.TrimSpace(stringValue(doc, "delegation_id"))

		// Case A: delegate_task background dispatch payload
		if strings.EqualFold(stringValue(doc, "status"), "dispatched") {
			goals := anyStringSlice(doc["goals"])
			subIDs := anyStringSlice(doc["subagent_ids"])
			count := len(goals)
			if len(subIDs) > count {
				count = len(subIDs)
			}
			if count == 0 && delegID != "" {
				count = 1
			}
			for i := 0; i < count; i++ {
				subID := ""
				if i < len(subIDs) {
					subID = subIDs[i]
				}
				rec := upsert(subID, "", delegID, i)
				if i < len(goals) && rec.goal == "" {
					rec.goal = goals[i]
				}
				if ts > rec.updatedAt {
					rec.updatedAt = ts
				}
				if !rec.fromLiveTask {
					if parentIdle && isTimestampOlderThan(ts, 15*time.Minute) {
						rec.state = "stopped"
					} else {
						rec.state = "working"
					}
				}
			}
		}

		// Case B: synchronous delegate_task results array
		if results, ok := doc["results"].([]any); ok {
			for idx, rawRes := range results {
				item, ok := rawRes.(map[string]any)
				if !ok {
					continue
				}
				taskIdx := idx
				if item["task_index"] != nil {
					taskIdx = intFromAny(item["task_index"])
				}
				subID := strings.TrimSpace(stringValue(item, "subagent_id"))
				childID := strings.TrimSpace(stringValue(item, "child_session_id"))
				if childID == "" {
					childID = strings.TrimSpace(stringValue(item, "session_id"))
				}
				rec := upsert(subID, childID, delegID, taskIdx)
				if g := strings.TrimSpace(stringValue(item, "goal")); g != "" && rec.goal == "" {
					rec.goal = g
				}
				if m := strings.TrimSpace(stringValue(item, "model")); m != "" && rec.model == "" {
					rec.model = m
				}
				if sum := strings.TrimSpace(stringValue(item, "summary")); sum != "" && rec.summary == "" {
					rec.summary = sum
				}
				if !rec.fromLiveTask {
					rec.state = mapHermesSubagentState(stringValue(item, "status"), stringValue(item, "status"))
				}
				if ts > rec.updatedAt {
					rec.updatedAt = ts
				}
			}
		}

		// Case C: delegate_task(action="list") snapshot
		if subs, ok := doc["subagents"].([]any); ok {
			for idx, rawSub := range subs {
				item, ok := rawSub.(map[string]any)
				if !ok {
					continue
				}
				subID := strings.TrimSpace(stringValue(item, "subagent_id"))
				childID := strings.TrimSpace(stringValue(item, "child_session_id"))
				dID := strings.TrimSpace(stringValue(item, "delegation_id"))
				rec := upsert(subID, childID, dID, idx)
				if g := strings.TrimSpace(stringValue(item, "goal")); g != "" && rec.goal == "" {
					rec.goal = g
				}
				if m := strings.TrimSpace(stringValue(item, "model")); m != "" && rec.model == "" {
					rec.model = m
				}
				if !rec.fromLiveTask && !parentIdle {
					rec.state = mapHermesSubagentState(stringValue(item, "status"), stringValue(item, "status"))
				}
				if ts > rec.updatedAt {
					rec.updatedAt = ts
				}
			}
		}
	}

	// Scan tool tasks named delegate_task
	for _, t := range tasks {
		if stringValue(t, "kind") != "tool" || !strings.EqualFold(stringValue(t, "title"), "delegate_task") {
			continue
		}
		prog, _ := t["progress"].(map[string]any)
		ts := strings.TrimSpace(stringValue(t, "updated_at"))
		if out := strings.TrimSpace(stringValue(prog, "output")); out != "" {
			parseDelegateJSON(out, ts)
		}
	}

	// Scan native messages (preferred) and local stored messages
	scanMessages := func(list []map[string]any) {
		for _, m := range list {
			role := strings.ToLower(strings.TrimSpace(stringValue(m, "role")))
			ts := normalizeHermesTimestamp(m)
			content := stringValue(m, "content")
			if content == "" {
				content = stringValue(m, "text")
			}
			if role == "user" || role == "system" {
				if strings.Contains(content, "ASYNC DELEGATION") {
					parseCompletionText(content, ts)
				}
				continue
			}
			toolName := strings.TrimSpace(stringValue(m, "tool_name"))
			if toolName == "" {
				switch tv := m["tool"].(type) {
				case map[string]any:
					toolName = strings.TrimSpace(stringValue(tv, "name"))
				case string:
					if strings.HasPrefix(strings.TrimSpace(tv), "{") {
						var parsedTool map[string]any
						if json.Unmarshal([]byte(tv), &parsedTool) == nil {
							toolName = strings.TrimSpace(stringValue(parsedTool, "name"))
						}
					}
				}
			}
			if strings.EqualFold(toolName, "delegate_task") {
				parseDelegateJSON(content, ts)
			}
		}
	}
	scanMessages(nativeMsgs)
	scanMessages(storedMsgs)

	// Reconcile async delegation completions back onto dispatched records
	for delegID, comp := range completedDelegations {
		matchedAny := false
		for _, rec := range orderList {
			if rec.delegationID != delegID {
				continue
			}
			matchedAny = true
			if !rec.fromLiveTask || rec.state == "working" || rec.state == "waiting" {
				rec.state = "stopped"
			}
			if comp.model != "" && rec.model == "" {
				rec.model = comp.model
			}
			if tc, ok := comp.tasks[rec.taskIndex]; ok {
				if tc.state != "" {
					rec.state = tc.state
				}
				if tc.goal != "" && rec.goal == "" {
					rec.goal = tc.goal
				}
				if tc.summary != "" && rec.summary == "" {
					rec.summary = tc.summary
				}
			}
			if comp.updatedAt > rec.updatedAt {
				rec.updatedAt = comp.updatedAt
			}
		}
		if !matchedAny {
			for idx, tc := range comp.tasks {
				rec := upsert("", "", delegID, idx)
				rec.state = tc.state
				if rec.state == "" {
					rec.state = "stopped"
				}
				rec.goal = tc.goal
				rec.summary = tc.summary
				rec.model = comp.model
				rec.updatedAt = comp.updatedAt
			}
		}
	}

	// Finalize clean names and build delegation board timeline
	out := make([]hermesSubagentRecord, 0, len(orderList))
	for i, rec := range orderList {
		rec.name = formatHermesSubagentName(rec, i)
		if rec.goal != "" {
			addBoard("brief:"+rec.key, "brief", "Hermes", []string{rec.name}, rec.goal, rec.updatedAt)
		}
		if rec.summary != "" {
			addBoard("summary:"+rec.key, "message", rec.name, []string{"Hermes"}, rec.summary, rec.updatedAt)
		}
		out = append(out, *rec)
	}
	return out, board
}

type hermesAsyncTaskCompletion struct {
	goal    string
	summary string
	state   string
}

type hermesAsyncBatchCompletion struct {
	completed bool
	model     string
	updatedAt string
	tasks     map[int]hermesAsyncTaskCompletion
}

func (h *Handler) buildHermesMemberPreviewMessages(
	ctx context.Context,
	agent map[string]any,
	parentSID string,
	memberConvID string,
	limit int,
	rec *hermesSubagentRecord,
	parentNativeMsgs []map[string]any,
) []any {
	if limit <= 0 {
		limit = 24
	}
	// 1. If previewing the coordinator session itself, use already-loaded parent messages
	if memberConvID == parentSID && len(parentNativeMsgs) > 0 {
		return formatHermesPreviewMessages(parentNativeMsgs, limit)
	}
	// 2. Real child session ID -> read-only HermesSessionHistoryQuery (never steals session lock)
	if memberConvID != "" && !strings.HasPrefix(memberConvID, hermesSwarmSyntheticPrefix) {
		childMsgs, _ := h.queryHermesSessionMessagesBestEffort(ctx, agent, memberConvID)
		if len(childMsgs) > 0 {
			return formatHermesPreviewMessages(childMsgs, limit)
		}
	}
	// 3. Fallback: synthesize clean live preview from subagent task progress & delegation summary
	if rec == nil {
		return []any{}
	}
	preview := make([]any, 0, len(rec.toolHistory)+3)
	if rec.goal != "" {
		preview = append(preview, map[string]any{
			"id":         "goal:" + rec.key,
			"role":       "user",
			"kind":       "message",
			"text":       rec.goal,
			"created_at": rec.updatedAt,
		})
	}
	for i, th := range rec.toolHistory {
		preview = append(preview, map[string]any{
			"id":          fmt.Sprintf("tool:%s:%d", rec.key, i),
			"role":        "assistant",
			"kind":        "tool",
			"tool_name":   th["tool"],
			"tool_status": "completed",
			"text":        truncateSwarmText(th["preview"], 280),
			"created_at":  rec.updatedAt,
		})
	}
	if len(rec.toolHistory) == 0 && rec.toolName != "" {
		toolStatus := "completed"
		if rec.state == "working" {
			toolStatus = "running"
		}
		preview = append(preview, map[string]any{
			"id":          "tool-last:" + rec.key,
			"role":        "assistant",
			"kind":        "tool",
			"tool_name":   rec.toolName,
			"tool_status": toolStatus,
			"text":        truncateSwarmText(rec.toolPreview, 280),
			"created_at":  rec.updatedAt,
		})
	}
	if rec.summary != "" {
		preview = append(preview, map[string]any{
			"id":         "summary:" + rec.key,
			"role":       "assistant",
			"kind":       "message",
			"text":       truncateSwarmText(rec.summary, 1200),
			"created_at": rec.updatedAt,
		})
	} else if rec.lastMessage != "" && rec.lastMessage != rec.goal {
		preview = append(preview, map[string]any{
			"id":         "last:" + rec.key,
			"role":       "assistant",
			"kind":       "message",
			"text":       truncateSwarmText(rec.lastMessage, 600),
			"created_at": rec.updatedAt,
		})
	}
	if len(preview) > limit {
		preview = preview[len(preview)-limit:]
	}
	return preview
}

func formatHermesPreviewMessages(raw []map[string]any, limit int) []any {
	out := make([]any, 0, len(raw))
	for i, m := range raw {
		role := strings.ToLower(strings.TrimSpace(stringValue(m, "role")))
		if role == "system" {
			continue
		}
		content := strings.TrimSpace(stringValue(m, "content"))
		if content == "" {
			content = strings.TrimSpace(stringValue(m, "text"))
		}
		toolName := strings.TrimSpace(stringValue(m, "tool_name"))
		kind := "message"
		if role == "tool" || toolName != "" {
			kind = "tool"
			role = "assistant"
		}
		if content == "" && toolName == "" {
			continue
		}
		id := strings.TrimSpace(stringValue(m, "id"))
		if id == "" {
			id = fmt.Sprintf("hm-%d", i)
		}
		entry := map[string]any{
			"id":         id,
			"role":       role,
			"kind":       kind,
			"text":       truncateSwarmText(content, 800),
			"created_at": normalizeHermesTimestamp(m),
		}
		if toolName != "" {
			entry["tool_name"] = toolName
			entry["tool_status"] = "completed"
		}
		out = append(out, entry)
	}
	if len(out) > limit {
		out = out[len(out)-limit:]
	}
	return out
}

func parseHermesToolHistory(prog map[string]any) []map[string]string {
	var out []map[string]string
	for _, field := range []string{"output_tail", "tool_history"} {
		items, ok := prog[field].([]any)
		if !ok || len(items) == 0 {
			continue
		}
		for _, raw := range items {
			m, ok := raw.(map[string]any)
			if !ok {
				continue
			}
			tool := strings.TrimSpace(stringValue(m, "tool"))
			if tool == "" {
				tool = strings.TrimSpace(stringValue(m, "tool_name"))
			}
			if tool == "" {
				continue
			}
			out = append(out, map[string]string{
				"tool":    tool,
				"preview": strings.TrimSpace(stringValue(m, "preview")),
			})
		}
		if len(out) > 0 {
			break
		}
	}
	return out
}

func formatHermesSubagentName(rec *hermesSubagentRecord, idx int) string {
	goal := strings.TrimSpace(rec.goal)
	if goal != "" {
		firstLine := strings.SplitN(goal, "\n", 2)[0]
		firstLine = strings.TrimSpace(firstLine)
		if runes := []rune(firstLine); len(runes) > 26 {
			return strings.TrimSpace(string(runes[:26])) + "…"
		}
		if firstLine != "" {
			return firstLine
		}
	}
	if rec.subagentID != "" {
		return rec.subagentID
	}
	return fmt.Sprintf("子代理 %d", idx+1)
}

func mapHermesSubagentState(taskStatus, nativeStatus string) string {
	s := strings.ToLower(strings.TrimSpace(nativeStatus))
	if s == "" {
		s = strings.ToLower(strings.TrimSpace(taskStatus))
	}
	switch s {
	case "running", "active", "in_progress":
		return "working"
	case "pending", "queued", "waiting":
		return "waiting"
	case "cancelled", "canceled", "interrupted", "killed", "stopped_by_user":
		return "killed"
	default:
		return "stopped"
	}
}

func anyStringSlice(v any) []string {
	raw, ok := v.([]any)
	if !ok {
		return nil
	}
	out := make([]string, 0, len(raw))
	for _, item := range raw {
		if s, ok := item.(string); ok && strings.TrimSpace(s) != "" {
			out = append(out, strings.TrimSpace(s))
		}
	}
	return out
}

func intFromAny(v any) int {
	switch n := v.(type) {
	case int:
		return n
	case int64:
		return int(n)
	case float64:
		return int(n)
	case json.Number:
		if parsed, err := n.Int64(); err == nil {
			return int(parsed)
		}
	}
	return 0
}

func normalizeHermesTimestamp(m map[string]any) string {
	if s := strings.TrimSpace(stringValue(m, "created_at")); s != "" {
		return s
	}
	switch ts := m["timestamp"].(type) {
	case string:
		return strings.TrimSpace(ts)
	case float64:
		if ts > 0 {
			return time.Unix(int64(ts), 0).UTC().Format(time.RFC3339)
		}
	case json.Number:
		if f, err := ts.Float64(); err == nil && f > 0 {
			return time.Unix(int64(f), 0).UTC().Format(time.RFC3339)
		}
	}
	return ""
}

func isTimestampOlderThan(iso string, d time.Duration) bool {
	if iso == "" {
		return false
	}
	if t, err := time.Parse(time.RFC3339, iso); err == nil {
		return time.Since(t) > d
	}
	if t, err := time.Parse(time.RFC3339Nano, iso); err == nil {
		return time.Since(t) > d
	}
	return false
}

func truncateSwarmText(s string, maxRunes int) string {
	s = strings.TrimSpace(s)
	runes := []rune(s)
	if len(runes) <= maxRunes {
		return s
	}
	return strings.TrimSpace(string(runes[:maxRunes])) + "…"
}
