package agentapi

import (
	"context"
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"astrorder.dev/app-server/internal/store"
)

const (
	defaultDigestSince            = 24 * time.Hour
	defaultDigestLimit            = 30
	maxDigestLimit                = 100
	defaultDigestMaxCharsPerSess  = 1200
	minDigestMaxCharsPerSess      = 200
	maxDigestMaxCharsPerSess      = 8000
	digestReadConcurrency         = 4
	digestPerSessionReadTimeout   = 8 * time.Second
	digestHistoryFetchMessageCap  = 40
)

var (
	reRelDurationPart = regexp.MustCompile(`(?i)(\d+)\s*([wdhm])`)
	reThinkingBlock   = regexp.MustCompile(`(?is)<(?:thinking|thought|reasoning|system-reminder|CONTEXT_SUMMARY)>.*?</(?:thinking|thought|reasoning|system-reminder|CONTEXT_SUMMARY)>`)
	reSharedPrefBlock = regexp.MustCompile(`(?s)【工作偏好与决策尺度参考】.*?【工作偏好参考结束】`)
	reFencedCodeBlock = regexp.MustCompile("(?s)```[^\\n]*\\n.*?```")
	reMultiBlankLines = regexp.MustCompile(`\n{3,}`)
)

var decisionSignalKeywords = []string{
	"确认", "拍板", "决定", "同意", "不要", "严禁", "改为", "调整", "优先", "按这个", "按上述",
	"方案", "保留", "降级", "范围", "边界", "上线", "发布", "同步", "明确", "核心", "只做",
	"l1", "l2", "l3", "p0", "p1", "p2", "confirm", "approve", "decision", "must", "never",
}

func parseDigestSince(raw string, now time.Time) (time.Time, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return now.Add(-defaultDigestSince).UTC(), nil
	}
	// Try RFC3339 / RFC3339Nano / ISO date formats first
	layouts := []string{
		time.RFC3339Nano,
		time.RFC3339,
		"2006-01-02 15:04:05Z07:00",
		"2006-01-02 15:04:05",
		"2006-01-02T15:04:05",
		"2006-01-02",
	}
	for _, layout := range layouts {
		if t, err := time.Parse(layout, s); err == nil {
			return t.UTC(), nil
		}
	}
	// Try Go duration (e.g. 24h, 30m, 1h30m)
	if d, err := time.ParseDuration(s); err == nil && d > 0 {
		return now.Add(-d).UTC(), nil
	}
	// Try relative duration with days/weeks (e.g. 7d, 2w, 1d12h)
	matches := reRelDurationPart.FindAllStringSubmatch(s, -1)
	if len(matches) > 0 {
		cleaned := strings.TrimSpace(reRelDurationPart.ReplaceAllString(s, ""))
		if cleaned == "" {
			var total time.Duration
			for _, m := range matches {
				n, err := strconv.Atoi(m[1])
				if err != nil || n < 0 {
					return time.Time{}, fmt.Errorf("invalid since duration: %s", raw)
				}
				switch strings.ToLower(m[2]) {
				case "w":
					total += time.Duration(n) * 7 * 24 * time.Hour
				case "d":
					total += time.Duration(n) * 24 * time.Hour
				case "h":
					total += time.Duration(n) * time.Hour
				case "m":
					total += time.Duration(n) * time.Minute
				}
			}
			if total > 0 {
				return now.Add(-total).UTC(), nil
			}
		}
	}
	return time.Time{}, fmt.Errorf("since must be RFC3339 timestamp or relative duration (e.g. 24h, 7d), got %q", raw)
}

func parseSessionTimestamp(raw any) time.Time {
	s, _ := raw.(string)
	s = strings.TrimSpace(s)
	if s == "" {
		return time.Time{}
	}
	layouts := []string{
		time.RFC3339Nano,
		time.RFC3339,
		"2006-01-02 15:04:05.999999999Z07:00",
		"2006-01-02 15:04:05.999999999",
		"2006-01-02 15:04:05Z07:00",
		"2006-01-02 15:04:05",
	}
	for _, layout := range layouts {
		if t, err := time.Parse(layout, s); err == nil {
			return t.UTC()
		}
	}
	return time.Time{}
}

func truncateRunes(text string, limit int) string {
	if limit <= 0 {
		return ""
	}
	runes := []rune(strings.TrimSpace(text))
	if len(runes) <= limit {
		return string(runes)
	}
	if limit <= 3 {
		return string(runes[:limit])
	}
	return strings.TrimSpace(string(runes[:limit-1])) + "…"
}

func cleanDigestText(raw string) string {
	s := reThinkingBlock.ReplaceAllString(raw, "")
	s = reSharedPrefBlock.ReplaceAllString(s, "")
	s = reFencedCodeBlock.ReplaceAllStringFunc(s, func(block string) string {
		if len([]rune(block)) >= 200 {
			return "[代码块已略]"
		}
		return block
	})
	s = strings.ReplaceAll(s, "\r\n", "\n")
	s = reMultiBlankLines.ReplaceAllString(s, "\n\n")
	return strings.TrimSpace(s)
}

func isConversationalMessage(item map[string]any) (role string, ok bool) {
	role = strings.ToLower(strings.TrimSpace(fmt.Sprintf("%v", item["role"])))
	if role != "user" && role != "assistant" {
		return "", false
	}
	kind := strings.ToLower(strings.TrimSpace(fmt.Sprintf("%v", item["kind"])))
	switch kind {
	case "", "text", "message", "markdown", "response", "reply", "final", "user", "assistant", "<nil>":
		return role, true
	default:
		// Skip tool_call, tool_result, thinking, thought, reasoning, status, event, etc.
		return "", false
	}
}

func isNoisyLine(line string) bool {
	trimmed := strings.TrimSpace(line)
	if trimmed == "" {
		return true
	}
	// Stack trace / JSON / raw log / diff / table separator noise
	if strings.HasPrefix(trimmed, "{") || strings.HasPrefix(trimmed, "}") ||
		strings.HasPrefix(trimmed, "[") || strings.HasPrefix(trimmed, "]") ||
		strings.HasPrefix(trimmed, "at ") || strings.HasPrefix(trimmed, "goroutine ") ||
		strings.HasPrefix(trimmed, "diff --git") || strings.HasPrefix(trimmed, "@@ ") ||
		strings.HasPrefix(trimmed, "| ---") || strings.HasPrefix(trimmed, "|---") ||
		strings.HasPrefix(trimmed, "Traceback ") || strings.HasPrefix(trimmed, "File \"") {
		return true
	}
	return false
}

// extractUserHighlight strips long pasted logs/JSON/tables and returns the concise
// user instruction/decision core (or "" if the turn is pure pasted noise).
func extractUserHighlight(raw string) (snippet string, score int) {
	cleaned := cleanDigestText(raw)
	if cleaned == "" {
		return "", 0
	}
	// Strip known internal auto-trigger wrappers if they dominate
	if strings.HasPrefix(cleaned, "<USER_REQUEST>") {
		cleaned = strings.TrimSpace(strings.TrimSuffix(strings.TrimPrefix(cleaned, "<USER_REQUEST>"), "</USER_REQUEST>"))
	}
	runes := []rune(cleaned)
	lines := strings.Split(cleaned, "\n")

	// Detect long pasted content (> 420 runes or > 8 lines) and keep only clean leading instruction lines
	if len(runes) > 420 || len(lines) > 8 {
		var kept []string
		keptRunes := 0
		for _, ln := range lines {
			t := strings.TrimSpace(ln)
			if t == "" || t == "[代码块已略]" {
				if len(kept) > 0 {
					break
				}
				continue
			}
			if isNoisyLine(t) {
				if len(kept) > 0 {
					break
				}
				continue
			}
			kept = append(kept, t)
			keptRunes += len([]rune(t))
			if keptRunes >= 180 || len(kept) >= 3 {
				break
			}
		}
		if len(kept) == 0 {
			return "", 0
		}
		cleaned = strings.Join(kept, " / ")
		if len([]rune(cleaned)) > 200 {
			cleaned = truncateRunes(cleaned, 200)
		}
	} else {
		// Compact short multi-line messages to readable lines
		var kept []string
		for _, ln := range lines {
			t := strings.TrimSpace(ln)
			if t == "" || isNoisyLine(t) {
				continue
			}
			kept = append(kept, t)
			if len(kept) >= 4 {
				break
			}
		}
		if len(kept) == 0 {
			return "", 0
		}
		cleaned = strings.Join(kept, " ")
	}

	cleaned = strings.TrimSpace(cleaned)
	if cleaned == "" {
		return "", 0
	}

	score = 10
	rLen := len([]rune(cleaned))
	if rLen >= 8 && rLen <= 220 {
		score += 10
	}
	low := strings.ToLower(cleaned)
	for _, kw := range decisionSignalKeywords {
		if strings.Contains(low, kw) {
			score += 15
			break
		}
	}
	return cleaned, score
}

func extractSessionDigestSignals(items []map[string]any, maxCharsPerSession int) (userHighlights []string, assistantSummary string, conversationalCount int) {
	type userCand struct {
		index int
		text  string
		score int
	}
	var userCands []userCand
	var lastAssistant string

	for idx, it := range items {
		role, ok := isConversationalMessage(it)
		if !ok {
			continue
		}
		rawText, _ := it["text"].(string)
		if strings.TrimSpace(rawText) == "" {
			continue
		}
		conversationalCount++
		if role == "user" {
			if snip, sc := extractUserHighlight(rawText); snip != "" {
				userCands = append(userCands, userCand{index: idx, text: snip, score: sc})
			}
		} else if role == "assistant" {
			cleaned := cleanDigestText(rawText)
			if cleaned != "" && cleaned != "[代码块已略]" {
				lastAssistant = cleaned
			}
		}
	}

	userBudget := maxCharsPerSession * 45 / 100
	if userBudget < 100 {
		userBudget = 100
	}
	assistantBudget := maxCharsPerSession - userBudget
	if assistantBudget < 100 {
		assistantBudget = 100
	}

	// Select up to 4 highest-signal user instructions (preferring recent + decision signals), then restore chronological order
	if len(userCands) > 0 {
		// Boost the most recent user turns slightly so latest decisions win ties
		for i := range userCands {
			if i >= len(userCands)-2 {
				userCands[i].score += 5
			}
		}
		ranked := append([]userCand(nil), userCands...)
		sort.SliceStable(ranked, func(i, j int) bool {
			if ranked[i].score != ranked[j].score {
				return ranked[i].score > ranked[j].score
			}
			return ranked[i].index > ranked[j].index
		})
		var picked []userCand
		seenText := map[string]bool{}
		usedRunes := 0
		perItemCap := userBudget / 2
		if perItemCap < 120 {
			perItemCap = 120
		}
		for _, c := range ranked {
			if len(picked) >= 4 {
				break
			}
			normKey := strings.ToLower(c.text)
			if seenText[normKey] {
				continue
			}
			seenText[normKey] = true
			remain := userBudget - usedRunes
			if remain < 30 {
				break
			}
			itemLimit := perItemCap
			if itemLimit > remain {
				itemLimit = remain
			}
			t := truncateRunes(c.text, itemLimit)
			if t == "" {
				continue
			}
			c.text = t
			picked = append(picked, c)
			usedRunes += len([]rune(t))
		}
		sort.Slice(picked, func(i, j int) bool { return picked[i].index < picked[j].index })
		userHighlights = make([]string, 0, len(picked))
		for _, p := range picked {
			userHighlights = append(userHighlights, p.text)
		}
		// Give unused user budget back to assistant summary
		if usedRunes < userBudget {
			assistantBudget += (userBudget - usedRunes)
		}
	} else {
		userHighlights = []string{}
		assistantBudget = maxCharsPerSession
	}

	if lastAssistant != "" {
		assistantSummary = truncateRunes(lastAssistant, assistantBudget)
	}
	return userHighlights, assistantSummary, conversationalCount
}

func (h *Handler) invokeSessionsDigest(ctx context.Context, payload map[string]any) (any, error) {
	now := time.Now().UTC()

	// Parse tags (e.g. --tag 公司; NEVER conflate with office_mode!)
	var filterTags []string
	if rawTag, exists := payload["tag"]; exists && rawTag != nil {
		parsed, err := parseTagsValue(rawTag)
		if err != nil {
			return nil, NewAgentApiError("invalid_input", err.Error())
		}
		filterTags = append(filterTags, parsed...)
	}
	if rawTags, exists := payload["tags"]; exists && rawTags != nil {
		parsed, err := parseTagsValue(rawTags)
		if err != nil {
			return nil, NewAgentApiError("invalid_input", err.Error())
		}
		filterTags = append(filterTags, parsed...)
	}
	filterTags = store.NormalizeProjectTags(filterTags)

	// Parse explicit project allowlist (names, project_key, project_id, or workspace)
	var filterProjects []string
	if rawProj, exists := payload["project"]; exists && rawProj != nil {
		parsed, err := parseStringListValue(rawProj, "project")
		if err != nil {
			return nil, NewAgentApiError("invalid_input", err.Error())
		}
		filterProjects = append(filterProjects, parsed...)
	}
	if rawProjs, exists := payload["projects"]; exists && rawProjs != nil {
		parsed, err := parseStringListValue(rawProjs, "projects")
		if err != nil {
			return nil, NewAgentApiError("invalid_input", err.Error())
		}
		filterProjects = append(filterProjects, parsed...)
	}

	matchMode := strings.ToLower(strings.TrimSpace(payloadString(payload, "match_mode")))
	if matchMode == "" {
		matchMode = "union"
	}
	if matchMode != "union" && matchMode != "intersect" {
		return nil, NewAgentApiError("invalid_input", "match_mode must be 'union' or 'intersect'")
	}

	sinceTime, err := parseDigestSince(payloadString(payload, "since"), now)
	if err != nil {
		return nil, NewAgentApiError("invalid_input", err.Error())
	}

	limit := defaultDigestLimit
	if rawLimit, exists := payload["limit"]; exists && rawLimit != nil {
		n, ok := parseLooseInt(rawLimit)
		if !ok || n <= 0 {
			return nil, NewAgentApiError("invalid_input", "limit must be a positive integer")
		}
		if n > maxDigestLimit {
			n = maxDigestLimit
		}
		limit = n
	}

	maxChars := defaultDigestMaxCharsPerSess
	if rawMax, exists := payload["max_chars_per_session"]; exists && rawMax != nil {
		n, ok := parseLooseInt(rawMax)
		if !ok || n <= 0 {
			return nil, NewAgentApiError("invalid_input", "max_chars_per_session must be a positive integer")
		}
		if n < minDigestMaxCharsPerSess {
			n = minDigestMaxCharsPerSess
		} else if n > maxDigestMaxCharsPerSess {
			n = maxDigestMaxCharsPerSess
		}
		maxChars = n
	}

	projects, err := h.options.Store.ListProjects(ctx)
	if err != nil {
		return nil, err
	}
	sessions, err := h.options.Store.ListSessions(ctx, "")
	if err != nil {
		return nil, err
	}
	tagsMap, officeReg, err := h.options.Store.ReadAllProjectTags(ctx)
	if err != nil {
		return nil, err
	}
	govCfg, _ := h.options.Store.ReadProjectGovernance(ctx)

	type projectMeta struct {
		key         string
		projectID   string
		projectName string
		workspace   string
		sourceID    string
		connID      string
		tags        []string
		officeMode  bool
		category    string
		sensitivity string
		row         map[string]any
		sessions    []map[string]any
	}

	projectOrder := make([]string, 0, len(projects)+8)
	projectByKey := make(map[string]*projectMeta, len(projects)+8)
	coveredScopes := map[string]bool{}
	matchedSessKeys := map[string]bool{}

	for _, row := range projects {
		id, _ := row["id"].(string)
		pid, _ := row["project_id"].(string)
		pname, _ := row["project_name"].(string)
		ws, _ := row["workspace"].(string)
		src, _ := row["source_id"].(string)
		conn, _ := row["connection_id"].(string)
		tags, officeMode := store.ResolveProjectTags(tagsMap, officeReg, id, pid, src, conn, ws)
		pm := &projectMeta{
			key:         id,
			projectID:   pid,
			projectName: pname,
			workspace:   ws,
			sourceID:    src,
			connID:      conn,
			tags:        tags,
			officeMode:  officeMode,
			category:    projectCategory(officeMode),
			sensitivity: store.ResolveProjectSensitivity(govCfg, id, src, conn, ws),
			row:         row,
		}
		projectByKey[id] = pm
		projectOrder = append(projectOrder, id)
		if wsKey := store.ProjectTagWorkspaceKey(src, conn, ws); wsKey != "" {
			coveredScopes[wsKey] = true
		}
	}

	// Assign non-ephemeral, non-archived sessions within the time window to their matching project (or synthesize implicit workspace project)
	for _, sess := range sessions {
		if eph, _ := sess["ephemeral"].(bool); eph {
			continue
		}
		if archived, _ := sess["archived"].(bool); archived {
			continue
		}
		updTime := parseSessionTimestamp(sess["updated_at"])
		if !updTime.IsZero() && updTime.Before(sinceTime) {
			continue
		}
		sAid, _ := sess["agent_id"].(string)
		sSid, _ := sess["id"].(string)
		if sAid == "" || sSid == "" {
			continue
		}
		sKey := sAid + "::" + sSid

		assigned := false
		for _, pk := range projectOrder {
			pm := projectByKey[pk]
			if pm.row != nil && sessionMatchesProjectRow(sess, pm.row) {
				pm.sessions = append(pm.sessions, sess)
				matchedSessKeys[sKey] = true
				assigned = true
				break
			}
		}
		if assigned {
			continue
		}

		ws := effectiveSessionWorkspace(sess)
		normWS := store.NormalizeWorkspaceMatchKey(ws)
		sSrc, _ := sess["source_id"].(string)
		sConn, _ := sess["connection_id"].(string)
		scope := store.MachineScope(sConn, sSrc)
		impKey := "workspace:" + scope + "\x00" + normWS
		if normWS == "" {
			impKey = "workspace:" + scope + "\x00__general__"
		}
		pm, exists := projectByKey[impKey]
		if !exists {
			pName, _ := sess["project_name"].(string)
			pName = strings.TrimSpace(pName)
			if pName == "" && ws != "" {
				parts := strings.Split(strings.TrimRight(strings.ReplaceAll(ws, "\\", "/"), "/"), "/")
				pName = parts[len(parts)-1]
			}
			if pName == "" {
				pName = "通用工作区"
			}
			pID, _ := sess["project_id"].(string)
			tags, officeMode := store.ResolveProjectTags(tagsMap, officeReg, impKey, pID, scope, sConn, ws)
			pm = &projectMeta{
				key:         impKey,
				projectID:   pID,
				projectName: pName,
				workspace:   ws,
				sourceID:    scope,
				connID:      sConn,
				tags:        tags,
				officeMode:  officeMode,
				category:    projectCategory(officeMode),
				sensitivity: store.ResolveProjectSensitivity(govCfg, impKey, scope, sConn, ws),
			}
			projectByKey[impKey] = pm
			projectOrder = append(projectOrder, impKey)
		}
		pm.sessions = append(pm.sessions, sess)
		matchedSessKeys[sKey] = true
	}

	projectMatchesTags := func(pm *projectMeta) bool {
		if len(filterTags) == 0 {
			return false
		}
		tagSet := make(map[string]bool, len(pm.tags))
		for _, t := range pm.tags {
			tagSet[strings.ToLower(t)] = true
		}
		for _, want := range filterTags {
			if !tagSet[strings.ToLower(want)] {
				return false
			}
		}
		return true
	}

	projectMatchesAllowlist := func(pm *projectMeta) bool {
		if len(filterProjects) == 0 {
			return false
		}
		normWS := normalizeProjectWorkspaceKey(pm.workspace)
		wsBase := ""
		if normWS != "" {
			parts := strings.Split(normWS, "/")
			wsBase = parts[len(parts)-1]
		}
		for _, wantRaw := range filterProjects {
			want := strings.TrimSpace(wantRaw)
			if want == "" {
				continue
			}
			if strings.EqualFold(pm.key, want) ||
				(pm.projectID != "" && strings.EqualFold(pm.projectID, want)) ||
				strings.EqualFold(strings.TrimSpace(pm.projectName), want) ||
				(wsBase != "" && strings.EqualFold(wsBase, want)) ||
				(normWS != "" && normalizeProjectWorkspaceKey(want) == normWS) {
				return true
			}
		}
		return false
	}

	type sessionWorkItem struct {
		project *projectMeta
		sess    map[string]any
		updTime time.Time
	}
	var work []sessionWorkItem
	matchedProjects := make([]string, 0)
	for _, pk := range projectOrder {
		pm := projectByKey[pk]
		include := false
		switch {
		case len(filterTags) == 0 && len(filterProjects) == 0:
			include = true
		case len(filterTags) > 0 && len(filterProjects) == 0:
			include = projectMatchesTags(pm)
		case len(filterTags) == 0 && len(filterProjects) > 0:
			include = projectMatchesAllowlist(pm)
		default:
			if matchMode == "intersect" {
				include = projectMatchesTags(pm) && projectMatchesAllowlist(pm)
			} else {
				include = projectMatchesTags(pm) || projectMatchesAllowlist(pm)
			}
		}
		if !include {
			continue
		}
		matchedProjects = append(matchedProjects, pm.projectName)
		for _, sess := range pm.sessions {
			work = append(work, sessionWorkItem{
				project: pm,
				sess:    sess,
				updTime: parseSessionTimestamp(sess["updated_at"]),
			})
		}
	}

	sort.SliceStable(work, func(i, j int) bool {
		if !work[i].updTime.Equal(work[j].updTime) {
			return work[i].updTime.After(work[j].updTime)
		}
		return sessionKey(work[i].sess) < sessionKey(work[j].sess)
	})
	if len(work) > limit {
		work = work[:limit]
	}

	type digestSessionOut struct {
		projectKey         string
		sessionKey         string
		agentID            string
		sessionID          string
		title              string
		status             string
		updatedAt          string
		userHighlights     []string
		assistantSummary   string
		messageCount       int
		historyUnavailable bool
	}

	results := make([]digestSessionOut, len(work))
	sem := make(chan struct{}, digestReadConcurrency)
	var wg sync.WaitGroup

	for i, item := range work {
		wg.Add(1)
		go func(idx int, w sessionWorkItem) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()

			aid, _ := w.sess["agent_id"].(string)
			sid, _ := w.sess["id"].(string)
			title, _ := w.sess["title"].(string)
			if strings.TrimSpace(title) == "" {
				title = "未命名会话"
			}
			statusStr, _ := w.sess["status"].(string)
			updStr, _ := w.sess["updated_at"].(string)

			entry := digestSessionOut{
				projectKey:     w.project.key,
				sessionKey:     aid + "::" + sid,
				agentID:        aid,
				sessionID:      sid,
				title:          title,
				status:         statusStr,
				updatedAt:      updStr,
				userHighlights: []string{},
			}

			readCtx, cancel := context.WithTimeout(ctx, digestPerSessionReadTimeout)
			rawRes, readErr := h.invokeSessionsRead(readCtx, map[string]any{
				"agent_id":   aid,
				"session_id": sid,
				"limit":      digestHistoryFetchMessageCap,
			})
			cancel()

			if readErr != nil {
				entry.historyUnavailable = true
				results[idx] = entry
				return
			}
			resMap, _ := rawRes.(map[string]any)
			var msgItems []map[string]any
			switch typed := resMap["items"].(type) {
			case []map[string]any:
				msgItems = typed
			case []any:
				for _, elem := range typed {
					if m, ok := elem.(map[string]any); ok {
						msgItems = append(msgItems, m)
					}
				}
			}
			uh, as, count := extractSessionDigestSignals(msgItems, maxChars)
			entry.userHighlights = uh
			entry.assistantSummary = as
			entry.messageCount = count
			results[idx] = entry
		}(i, item)
	}
	wg.Wait()

	// Group processed sessions by project preserving newest-first order
	groupedOrder := make([]string, 0)
	groupedSessions := make(map[string][]map[string]any)
	for _, r := range results {
		if _, exists := groupedSessions[r.projectKey]; !exists {
			groupedOrder = append(groupedOrder, r.projectKey)
		}
		item := map[string]any{
			"session_key":       r.sessionKey,
			"agent_id":          r.agentID,
			"session_id":        r.sessionID,
			"title":             r.title,
			"status":            r.status,
			"updated_at":        r.updatedAt,
			"user_highlights":   r.userHighlights,
			"assistant_summary": r.assistantSummary,
			"message_count":     r.messageCount,
		}
		if r.historyUnavailable {
			item["history_unavailable"] = true
		}
		groupedSessions[r.projectKey] = append(groupedSessions[r.projectKey], item)
	}

	projectGroups := make([]map[string]any, 0, len(groupedOrder))
	for _, pk := range groupedOrder {
		pm := projectByKey[pk]
		sessList := groupedSessions[pk]
		projectGroups = append(projectGroups, map[string]any{
			"project_key":   pm.key,
			"project_id":    pm.projectID,
			"project_name":  pm.projectName,
			"workspace":     pm.workspace,
			"tags":          pm.tags,
			"office_mode":   pm.officeMode,
			"category":      pm.category,
			"sensitivity":   pm.sensitivity,
			"session_count": len(sessList),
			"sessions":      sessList,
		})
	}

	return map[string]any{
		"ok":               true,
		"since":            sinceTime.Format(time.RFC3339),
		"generated_at":     now.Format(time.RFC3339),
		"match_mode":       matchMode,
		"filter": map[string]any{
			"tags":                  filterTags,
			"projects":              filterProjects,
			"limit":                 limit,
			"max_chars_per_session": maxChars,
		},
		"matched_projects": matchedProjects,
		"project_count":    len(projectGroups),
		"session_count":    len(results),
		"projects":         projectGroups,
	}, nil
}
