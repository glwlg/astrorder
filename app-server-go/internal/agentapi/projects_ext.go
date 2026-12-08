package agentapi

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"strings"
	"time"

	"astrorder.dev/app-server/internal/store"
)

func parseTagsValue(raw any) ([]string, error) {
	if raw == nil {
		return []string{}, nil
	}
	switch v := raw.(type) {
	case string:
		return store.NormalizeProjectTags([]string{v}), nil
	case []string:
		return store.NormalizeProjectTags(v), nil
	case []any:
		parts := make([]string, 0, len(v))
		for _, elem := range v {
			s, ok := elem.(string)
			if !ok {
				return nil, fmt.Errorf("tags must contain only strings")
			}
			parts = append(parts, s)
		}
		return store.NormalizeProjectTags(parts), nil
	default:
		return nil, fmt.Errorf("tags must be an array of strings or comma-separated string")
	}
}

func projectCategory(officeMode bool) string {
	if officeMode {
		return "office"
	}
	return "development"
}

func effectiveSessionWorkspace(sess map[string]any) string {
	if root, _ := sess["worktree_root_workspace"].(string); strings.TrimSpace(root) != "" {
		return strings.TrimSpace(root)
	}
	ws, _ := sess["workspace"].(string)
	return strings.TrimSpace(ws)
}

func sessionMatchesProjectRow(sess, proj map[string]any) bool {
	sessSource, _ := sess["source_id"].(string)
	sessConn, _ := sess["connection_id"].(string)
	projSource, _ := proj["source_id"].(string)
	projConn, _ := proj["connection_id"].(string)
	if !store.SameMachineScope(sessConn, sessSource, projConn, projSource) {
		return false
	}
	projPID, _ := proj["project_id"].(string)
	sessPID, _ := sess["project_id"].(string)
	if projPID != "" && projPID != "__no_project__" && sessPID == projPID {
		return true
	}
	projWS, _ := proj["workspace"].(string)
	normProjWS := store.NormalizeWorkspaceMatchKey(projWS)
	if normProjWS != "" && store.NormalizeWorkspaceMatchKey(effectiveSessionWorkspace(sess)) == normProjWS {
		return true
	}
	return false
}

func (h *Handler) invokeProjectsList(ctx context.Context, payload map[string]any) (any, error) {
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

	// Parse optional filters
	var filterTags []string
	if rawTag, ok := payload["tag"]; ok && rawTag != nil {
		parsed, err := parseTagsValue(rawTag)
		if err != nil {
			return nil, NewAgentApiError("invalid_input", err.Error())
		}
		filterTags = append(filterTags, parsed...)
	}
	if rawTags, ok := payload["tags"]; ok && rawTags != nil {
		parsed, err := parseTagsValue(rawTags)
		if err != nil {
			return nil, NewAgentApiError("invalid_input", err.Error())
		}
		filterTags = append(filterTags, parsed...)
	}
	filterTags = store.NormalizeProjectTags(filterTags)

	officeOnly := false
	if rawOffice, exists := payload["office_only"]; exists && rawOffice != nil {
		b, ok := parseLooseBool(rawOffice)
		if !ok {
			return nil, NewAgentApiError("invalid_input", "office_only must be a boolean")
		}
		officeOnly = b
	}
	if officeOnly && !store.HasOfficeTag(filterTags) {
		filterTags = append(filterTags, store.OfficeTagLabel)
	}

	queryFilter := strings.ToLower(strings.TrimSpace(payloadString(payload, "query")))
	if queryFilter == "" {
		queryFilter = strings.ToLower(strings.TrimSpace(payloadString(payload, "q")))
	}

	matchedSessionKeys := map[string]bool{}
	coveredScopes := map[string]bool{}

	buildItem := func(id, projectID, projectName, workspace, agentID, sourceID string, connID any, updatedAt string, count int, lastActiveAt string) map[string]any {
		connStr, _ := connID.(string)
		tags, officeMode := store.ResolveProjectTags(tagsMap, officeReg, id, projectID, sourceID, connStr, workspace)
		sensitivity := store.ResolveProjectSensitivity(govCfg, id, sourceID, connStr, workspace)
		ownProfiles := store.ResolveProjectOwnSharedProfiles(govCfg, id, sourceID, connStr, workspace)
		effProfiles := store.ResolveSharedProfilePaths(govCfg, id, sourceID, connStr, workspace, tags)
		return map[string]any{
			"id":                             id,
			"project_id":                     projectID,
			"project_name":                   projectName,
			"workspace":                      workspace,
			"agent_id":                       agentID,
			"source_id":                      sourceID,
			"connection_id":                  connID,
			"session_count":                  count,
			"last_active_at":                 lastActiveAt,
			"updated_at":                     updatedAt,
			"tags":                           tags,
			"office_mode":                    officeMode,
			"category":                       projectCategory(officeMode),
			"sensitivity":                    sensitivity,
			"shared_profile_paths":           ownProfiles,
			"effective_shared_profile_paths": effProfiles,
		}
	}

	allItems := make([]map[string]any, 0, len(projects))
	for _, row := range projects {
		liveCount := 0
		lastActiveAt := ""
		for _, sess := range sessions {
			if !sessionMatchesProjectRow(sess, row) {
				continue
			}
			liveCount++
			sAid, _ := sess["agent_id"].(string)
			sSid, _ := sess["id"].(string)
			matchedSessionKeys[sAid+"::"+sSid] = true
			if upd, _ := sess["updated_at"].(string); upd > lastActiveAt {
				lastActiveAt = upd
			}
		}

		rowID, _ := row["id"].(string)
		rowPID, _ := row["project_id"].(string)
		rowName, _ := row["project_name"].(string)
		rowWS, _ := row["workspace"].(string)
		rowAgent, _ := row["agent_id"].(string)
		rowSource, _ := row["source_id"].(string)
		rowConn, _ := row["connection_id"].(string)
		rowUpdated, _ := row["updated_at"].(string)
		if wsKey := store.ProjectTagWorkspaceKey(rowSource, rowConn, rowWS); wsKey != "" {
			coveredScopes[wsKey] = true
		}

		allItems = append(allItems, buildItem(rowID, rowPID, rowName, rowWS, rowAgent, rowSource, row["connection_id"], rowUpdated, liveCount, lastActiveAt))
	}

	// Also synthesize implicit workspace groups from sessions not yet covered by a row in `projects`
	type implicitGroup struct {
		id           string
		projectID    string
		projectName  string
		workspace    string
		agentID      string
		sourceID     string
		connectionID any
		count        int
		lastActiveAt string
	}
	implicitOrder := []string{}
	implicitByKey := map[string]*implicitGroup{}
	for _, sess := range sessions {
		sAid, _ := sess["agent_id"].(string)
		sSid, _ := sess["id"].(string)
		if matchedSessionKeys[sAid+"::"+sSid] {
			continue
		}
		ws := effectiveSessionWorkspace(sess)
		normWS := store.NormalizeWorkspaceMatchKey(ws)
		if normWS == "" {
			continue
		}
		sSource, _ := sess["source_id"].(string)
		sConn, _ := sess["connection_id"].(string)
		wsKey := store.ProjectTagWorkspaceKey(sSource, sConn, ws)
		if coveredScopes[wsKey] {
			continue
		}
		scope := store.MachineScope(sConn, sSource)
		grp, exists := implicitByKey[wsKey]
		if !exists {
			pName, _ := sess["project_name"].(string)
			pName = strings.TrimSpace(pName)
			if pName == "" {
				parts := strings.Split(strings.TrimRight(strings.ReplaceAll(ws, "\\", "/"), "/"), "/")
				pName = parts[len(parts)-1]
				if pName == "" {
					pName = ws
				}
			}
			pID, _ := sess["project_id"].(string)
			var connVal any = nil
			if scope != "local" {
				connVal = scope
			}
			grp = &implicitGroup{
				id:           "workspace:" + scope + "\x00" + normWS,
				projectID:    pID,
				projectName:  pName,
				workspace:    ws,
				agentID:      sAid,
				sourceID:     scope,
				connectionID: connVal,
			}
			implicitByKey[wsKey] = grp
			implicitOrder = append(implicitOrder, wsKey)
		}
		grp.count++
		if upd, _ := sess["updated_at"].(string); upd > grp.lastActiveAt {
			grp.lastActiveAt = upd
		}
		if grp.projectName == grp.workspace {
			if pn, _ := sess["project_name"].(string); strings.TrimSpace(pn) != "" {
				grp.projectName = strings.TrimSpace(pn)
			}
		}
	}
	for _, wsKey := range implicitOrder {
		g := implicitByKey[wsKey]
		allItems = append(allItems, buildItem(g.id, g.projectID, g.projectName, g.workspace, g.agentID, g.sourceID, g.connectionID, g.lastActiveAt, g.count, g.lastActiveAt))
	}

	// Apply tag / query filters
	items := make([]map[string]any, 0, len(allItems))
	for _, item := range allItems {
		if len(filterTags) > 0 {
			itemTags, _ := item["tags"].([]string)
			tagSet := map[string]bool{}
			for _, t := range itemTags {
				tagSet[strings.ToLower(t)] = true
			}
			matchedAll := true
			for _, want := range filterTags {
				if !tagSet[strings.ToLower(want)] {
					matchedAll = false
					break
				}
			}
			if !matchedAll {
				continue
			}
		}
		if queryFilter != "" {
			nameStr, _ := item["project_name"].(string)
			wsStr, _ := item["workspace"].(string)
			itemTags, _ := item["tags"].([]string)
			haystack := strings.ToLower(nameStr + "\n" + wsStr + "\n" + strings.Join(itemTags, " "))
			if !strings.Contains(haystack, queryFilter) {
				continue
			}
		}
		items = append(items, item)
	}

	return map[string]any{"items": items}, nil
}

func (h *Handler) applyProjectTagsFromPayload(ctx context.Context, projectRow map[string]any, payload map[string]any) (bool, error) {
	if projectRow == nil {
		return false, nil
	}
	_, hasTags := payload["tags"]
	_, hasAddTags := payload["add_tags"]
	_, hasRemoveTags := payload["remove_tags"]
	_, hasOfficeMode := payload["office_mode"]
	_, hasSensitivity := payload["sensitivity"]
	_, hasSharedProfiles := payload["shared_profile_paths"]

	id, _ := projectRow["id"].(string)
	pid, _ := projectRow["project_id"].(string)
	sourceID, _ := projectRow["source_id"].(string)
	connID, _ := projectRow["connection_id"].(string)
	ws, _ := projectRow["workspace"].(string)

	tagsMap, officeReg, err := h.options.Store.ReadAllProjectTags(ctx)
	if err != nil {
		return false, err
	}
	curTags, curOffice := store.ResolveProjectTags(tagsMap, officeReg, id, pid, sourceID, connID, ws)
	govCfg, _ := h.options.Store.ReadProjectGovernance(ctx)

	if !hasTags && !hasAddTags && !hasRemoveTags && !hasOfficeMode && !hasSensitivity && !hasSharedProfiles {
		projectRow["tags"] = curTags
		projectRow["office_mode"] = curOffice
		projectRow["category"] = projectCategory(curOffice)
		projectRow["sensitivity"] = store.ResolveProjectSensitivity(govCfg, id, sourceID, connID, ws)
		projectRow["shared_profile_paths"] = store.ResolveProjectOwnSharedProfiles(govCfg, id, sourceID, connID, ws)
		projectRow["effective_shared_profile_paths"] = store.ResolveSharedProfilePaths(govCfg, id, sourceID, connID, ws, curTags)
		return false, nil
	}

	var sensPtr *string
	if hasSensitivity {
		rawSens, _ := payload["sensitivity"].(string)
		normSens, ok := store.NormalizeSensitivityLevel(rawSens)
		if !ok {
			return false, NewAgentApiError("invalid_input", "sensitivity must be one of: normal, high")
		}
		sensPtr = &normSens
	}
	var profilesPtr *[]string
	if hasSharedProfiles {
		parsedPaths, pErr := parseStringListValue(payload["shared_profile_paths"], "shared_profile_paths")
		if pErr != nil {
			return false, NewAgentApiError("invalid_input", pErr.Error())
		}
		normPaths := store.NormalizeGovernancePaths(parsedPaths)
		profilesPtr = &normPaths
	}

	finalTags := curTags
	finalOffice := curOffice
	if hasTags || hasAddTags || hasRemoveTags || hasOfficeMode {
		nextTags := append([]string(nil), curTags...)
		if hasTags {
			parsed, err := parseTagsValue(payload["tags"])
			if err != nil {
				return false, NewAgentApiError("invalid_input", err.Error())
			}
			nextTags = parsed
		}
		if hasAddTags {
			parsed, err := parseTagsValue(payload["add_tags"])
			if err != nil {
				return false, NewAgentApiError("invalid_input", err.Error())
			}
			nextTags = store.NormalizeProjectTags(append(nextTags, parsed...))
		}
		if hasRemoveTags {
			parsed, err := parseTagsValue(payload["remove_tags"])
			if err != nil {
				return false, NewAgentApiError("invalid_input", err.Error())
			}
			drop := map[string]bool{}
			for _, t := range parsed {
				drop[strings.ToLower(t)] = true
			}
			kept := make([]string, 0, len(nextTags))
			for _, t := range nextTags {
				if !drop[strings.ToLower(t)] {
					kept = append(kept, t)
				}
			}
			nextTags = kept
		}
		if hasOfficeMode && payload["office_mode"] != nil {
			wantOffice, ok := parseLooseBool(payload["office_mode"])
			if !ok {
				return false, NewAgentApiError("invalid_input", "office_mode must be a boolean")
			}
			if wantOffice {
				if !store.HasOfficeTag(nextTags) {
					nextTags = append([]string{store.OfficeTagLabel}, nextTags...)
				}
			} else {
				kept := make([]string, 0, len(nextTags))
				for _, t := range nextTags {
					if store.NormalizeProjectTag(t) != store.OfficeTagLabel {
						kept = append(kept, t)
					}
				}
				nextTags = kept
			}
		}

		var officeChanged bool
		finalTags, finalOffice, officeChanged, err = h.options.Store.SetProjectTags(ctx, id, pid, sourceID, connID, ws, nextTags)
		if err != nil {
			return false, err
		}
		if officeChanged && h.options.Publisher != nil {
			_ = h.options.Publisher.Publish(ctx, "plugin_settings.changed", map[string]any{
				"plugin_id": store.OfficeWorkspaceModePluginID,
				"source":    "agent",
			})
		}
	}

	if sensPtr != nil || profilesPtr != nil {
		updatedGov, gErr := h.options.Store.SetProjectGovernanceEntry(ctx, id, sourceID, connID, ws, sensPtr, profilesPtr)
		if gErr != nil {
			return false, gErr
		}
		govCfg = updatedGov
	}

	projectRow["tags"] = finalTags
	projectRow["office_mode"] = finalOffice
	projectRow["category"] = projectCategory(finalOffice)
	projectRow["sensitivity"] = store.ResolveProjectSensitivity(govCfg, id, sourceID, connID, ws)
	projectRow["shared_profile_paths"] = store.ResolveProjectOwnSharedProfiles(govCfg, id, sourceID, connID, ws)
	projectRow["effective_shared_profile_paths"] = store.ResolveSharedProfilePaths(govCfg, id, sourceID, connID, ws, finalTags)
	return true, nil
}

func (h *Handler) invokeProjectsUpdate(ctx context.Context, payload map[string]any) (any, error) {
	rawName, hasName := payload["name"].(string)
	newName := strings.TrimSpace(rawName)
	if hasName && newName != "" {
		if len(newName) > 256 || strings.ContainsAny(newName, "\x00\r\n") {
			return nil, NewAgentApiError("invalid_input", "invalid project name")
		}
	}
	_, hasTags := payload["tags"]
	_, hasAddTags := payload["add_tags"]
	_, hasRemoveTags := payload["remove_tags"]
	_, hasOfficeMode := payload["office_mode"]
	_, hasSensitivity := payload["sensitivity"]
	_, hasSharedProfiles := payload["shared_profile_paths"]

	if newName == "" && !hasTags && !hasAddTags && !hasRemoveTags && !hasOfficeMode && !hasSensitivity && !hasSharedProfiles {
		return nil, NewAgentApiError("invalid_input", "at least one field (name, tags, add_tags, remove_tags, office_mode, sensitivity, shared_profile_paths) is required")
	}

	projectKey := strings.TrimSpace(payloadString(payload, "project_key"))
	projectID := strings.TrimSpace(payloadString(payload, "project_id"))
	projectRef := strings.TrimSpace(payloadString(payload, "project"))
	sourceID := strings.TrimSpace(payloadString(payload, "source_id"))
	connID := strings.TrimSpace(payloadString(payload, "connection_id"))
	ws := strings.TrimSpace(payloadString(payload, "workspace"))

	if projectKey == "" && projectID == "" && ws == "" && projectRef == "" {
		return nil, NewAgentApiError("invalid_input", "project_key, project_id, workspace, or project is required")
	}

	if projectRef != "" {
		if strings.HasPrefix(projectRef, "project:") || strings.HasPrefix(projectRef, "workspace:") {
			if projectKey == "" {
				projectKey = projectRef
			}
		} else if isAbsoluteProjectWorkspace(projectRef) && ws == "" {
			ws = projectRef
		}
	}

	if strings.HasPrefix(projectKey, "workspace:") {
		rest := strings.TrimPrefix(projectKey, "workspace:")
		if parts := strings.SplitN(rest, "\x00", 2); len(parts) == 2 {
			loc := strings.TrimSpace(parts[0])
			loc = strings.TrimPrefix(loc, "connection:")
			loc = strings.TrimPrefix(loc, "source:")
			if connID == "" && sourceID == "" && loc != "" && loc != "local" {
				connID = loc
				sourceID = loc
			}
			if ws == "" {
				ws = strings.TrimSpace(parts[1])
			}
		}
	} else if strings.HasPrefix(projectKey, "project:") {
		rest := strings.TrimPrefix(projectKey, "project:")
		if parts := strings.SplitN(rest, "\x00", 2); len(parts) == 2 {
			if sourceID == "" {
				sourceID = parts[0]
			}
			if projectID == "" {
				projectID = parts[1]
			}
		}
	}

	if connID == "" && sourceID == "" && projectKey == "" {
		if callerConn, _ := payload["caller_connection_id"].(string); strings.TrimSpace(callerConn) != "" {
			connID = strings.TrimSpace(callerConn)
		}
	}
	targetScope := projectLocationScope(sourceID, connID)

	projects, err := h.options.Store.ListProjects(ctx)
	if err != nil {
		return nil, err
	}
	normWS := normalizeProjectWorkspaceKey(ws)

	var matched []map[string]any
	for _, p := range projects {
		pKey, _ := p["id"].(string)
		pID, _ := p["project_id"].(string)
		pSource, _ := p["source_id"].(string)
		pConn, _ := p["connection_id"].(string)
		pWS, _ := p["workspace"].(string)
		pName, _ := p["project_name"].(string)
		pScope := projectLocationScope(pSource, pConn)

		if projectKey != "" && pKey == projectKey {
			matched = append(matched, p)
			continue
		}
		if projectID != "" && pID == projectID && (sourceID == "" || pSource == sourceID || pScope == targetScope) {
			matched = append(matched, p)
			continue
		}
		if normWS != "" && normalizeProjectWorkspaceKey(pWS) == normWS && pScope == targetScope {
			matched = append(matched, p)
			continue
		}
		if projectRef != "" && !strings.HasPrefix(projectRef, "project:") && !strings.HasPrefix(projectRef, "workspace:") {
			if strings.EqualFold(strings.TrimSpace(pName), projectRef) && (connID == "" && sourceID == "" || pScope == targetScope) {
				matched = append(matched, p)
			}
		}
	}

	// If no explicit row matched by name, check implicit sessions to promote workspace into projects table
	if len(matched) == 0 && ws == "" && projectRef != "" {
		sessions, _ := h.options.Store.ListSessions(ctx, "")
		for _, sess := range sessions {
			sName, _ := sess["project_name"].(string)
			sSource, _ := sess["source_id"].(string)
			sConn, _ := sess["connection_id"].(string)
			sScope := projectLocationScope(sSource, sConn)
			if strings.EqualFold(strings.TrimSpace(sName), projectRef) && (connID == "" && sourceID == "" || sScope == targetScope) {
				ws = effectiveSessionWorkspace(sess)
				if ws != "" {
					if sConn != "" && sConn != "local" {
						connID = sConn
						sourceID = sConn
					}
					break
				}
			}
		}
	}

	now := time.Now().UTC().Format(time.RFC3339)
	updatedRows := make([]map[string]any, 0, max(1, len(matched)))

	if len(matched) == 0 {
		if ws == "" {
			return nil, NewAgentApiError("not_found", "Project was not found")
		}
		effSource := "local"
		var connPtr any = nil
		if connID != "" && connID != "local" {
			effSource = connID
			connPtr = connID
		} else if sourceID != "" && sourceID != "local" {
			effSource = sourceID
		}
		idBytes := make([]byte, 16)
		_, _ = rand.Read(idBytes)
		newPID := hex.EncodeToString(idBytes)
		effName := newName
		if effName == "" {
			if projectRef != "" && !strings.HasPrefix(projectRef, "workspace:") && !strings.HasPrefix(projectRef, "project:") {
				effName = projectRef
			} else {
				parts := strings.Split(strings.TrimRight(strings.ReplaceAll(ws, "\\", "/"), "/"), "/")
				effName = parts[len(parts)-1]
			}
		}
		row, err := h.options.Store.UpsertProject(ctx, map[string]any{
			"project_id":    newPID,
			"project_name":  effName,
			"workspace":     ws,
			"source_id":     effSource,
			"connection_id": connPtr,
			"agent_id":      nonEmptyWatch(payloadString(payload, "agent_id"), payloadString(payload, "caller_agent_id"), "codex"),
			"session_count": 0,
			"updated_at":    now,
		})
		if err != nil {
			return nil, err
		}
		if _, err := h.applyProjectTagsFromPayload(ctx, row, payload); err != nil {
			return nil, err
		}
		if newName != "" {
			_, _ = h.options.Store.UpdateSessionsProjectName(ctx, effSource, connID, newPID, ws, newName)
		}
		if h.options.Publisher != nil {
			_ = h.options.Publisher.Publish(ctx, "project.upsert", row)
		}
		updatedRows = append(updatedRows, row)
	} else {
		for _, p := range matched {
			pName, _ := p["project_name"].(string)
			if newName != "" {
				pName = newName
			}
			row := p
			if newName != "" {
				var err error
				row, err = h.options.Store.UpsertProject(ctx, map[string]any{
					"project_id":    p["project_id"],
					"project_name":  pName,
					"workspace":     p["workspace"],
					"source_id":     p["source_id"],
					"connection_id": p["connection_id"],
					"agent_id":      p["agent_id"],
					"profile_name":  p["profile_name"],
					"session_count": p["session_count"],
					"updated_at":    now,
				})
				if err != nil {
					return nil, err
				}
				pSource, _ := row["source_id"].(string)
				pConn, _ := row["connection_id"].(string)
				pPID, _ := row["project_id"].(string)
				pWS, _ := row["workspace"].(string)
				_, _ = h.options.Store.UpdateSessionsProjectName(ctx, pSource, pConn, pPID, pWS, newName)
			}
			if _, err := h.applyProjectTagsFromPayload(ctx, row, payload); err != nil {
				return nil, err
			}
			if h.options.Publisher != nil {
				_ = h.options.Publisher.Publish(ctx, "project.upsert", row)
			}
			updatedRows = append(updatedRows, row)
		}
	}

	return map[string]any{
		"ok":       true,
		"project":  updatedRows[0],
		"projects": updatedRows,
	}, nil
}

// resolveSessionProject resolves an optional project reference (project_key, project_id,
// project_name, or matching workspace) for sessions.delegate / sessions.create so the
// created session lands under the exact target project group in the sidebar.
func (h *Handler) resolveSessionProject(ctx context.Context, projectRef string, targetAgent map[string]any, explicitWorkspace string) (projectID, projectName, resolvedWorkspace string, err error) {
	ref := strings.TrimSpace(projectRef)
	explicitWS := strings.TrimSpace(explicitWorkspace)
	if h.options.Store == nil {
		return "", ref, explicitWS, nil
	}

	targetConn, _ := targetAgent["connection_id"].(string)
	targetSource, _ := targetAgent["source_id"].(string)
	if targetSource == "" {
		targetSource, _ = targetAgent["id"].(string)
	}
	targetScope := store.MachineScope(targetConn, targetSource)

	projects, pErr := h.options.Store.ListProjects(ctx)
	if pErr != nil {
		return "", "", explicitWS, pErr
	}

	pickProject := func(candidates []map[string]any) map[string]any {
		if len(candidates) == 0 {
			return nil
		}
		for _, c := range candidates {
			cConn, _ := c["connection_id"].(string)
			cSource, _ := c["source_id"].(string)
			if store.MachineScope(cConn, cSource) == targetScope {
				return c
			}
		}
		return candidates[0]
	}

	if ref != "" {
		var exactKeyMatches, idMatches, nameMatches, wsMatches []map[string]any
		wantKey := ref
		wantPID := ref
		wantWS := normalizeProjectWorkspaceKey(ref)
		if strings.HasPrefix(ref, "project:") {
			if parts := strings.SplitN(strings.TrimPrefix(ref, "project:"), "\x00", 2); len(parts) == 2 {
				wantPID = parts[1]
			}
		} else if strings.HasPrefix(ref, "workspace:") {
			if parts := strings.SplitN(strings.TrimPrefix(ref, "workspace:"), "\x00", 2); len(parts) == 2 {
				wantWS = normalizeProjectWorkspaceKey(parts[1])
			}
		}

		for _, p := range projects {
			pKey, _ := p["id"].(string)
			pID, _ := p["project_id"].(string)
			pName, _ := p["project_name"].(string)
			pWS, _ := p["workspace"].(string)

			if pKey == wantKey {
				exactKeyMatches = append(exactKeyMatches, p)
			}
			if pID != "" && pID != "__no_project__" && pID == wantPID {
				idMatches = append(idMatches, p)
			}
			if strings.EqualFold(strings.TrimSpace(pName), ref) {
				nameMatches = append(nameMatches, p)
			}
			if wantWS != "" && normalizeProjectWorkspaceKey(pWS) == wantWS {
				wsMatches = append(wsMatches, p)
			}
		}

		var chosen map[string]any
		switch {
		case len(exactKeyMatches) > 0:
			chosen = pickProject(exactKeyMatches)
		case len(idMatches) > 0:
			chosen = pickProject(idMatches)
		case len(nameMatches) > 0:
			chosen = pickProject(nameMatches)
		case len(wsMatches) > 0:
			chosen = pickProject(wsMatches)
		}

		if chosen != nil {
			pid, _ := chosen["project_id"].(string)
			pname, _ := chosen["project_name"].(string)
			pws, _ := chosen["workspace"].(string)
			if explicitWS == "" {
				explicitWS = strings.TrimSpace(pws)
			}
			return pid, pname, explicitWS, nil
		}

		// Fallback: check existing sessions with matching project_name or workspace
		sessions, sErr := h.options.Store.ListSessions(ctx, "")
		if sErr == nil {
			var sessMatched map[string]any
			for _, sess := range sessions {
				sConn, _ := sess["connection_id"].(string)
				sSource, _ := sess["source_id"].(string)
				sName, _ := sess["project_name"].(string)
				sPID, _ := sess["project_id"].(string)
				sWS := effectiveSessionWorkspace(sess)
				matches := strings.EqualFold(strings.TrimSpace(sName), ref) ||
					(sPID != "" && sPID != "__no_project__" && sPID == wantPID) ||
					(wantWS != "" && normalizeProjectWorkspaceKey(sWS) == wantWS)
				if !matches {
					continue
				}
				if store.MachineScope(sConn, sSource) == targetScope {
					sessMatched = sess
					break
				}
				if sessMatched == nil {
					sessMatched = sess
				}
			}
			if sessMatched != nil {
				pid, _ := sessMatched["project_id"].(string)
				pname, _ := sessMatched["project_name"].(string)
				if strings.TrimSpace(pname) == "" && !strings.HasPrefix(ref, "project:") && !strings.HasPrefix(ref, "workspace:") {
					pname = ref
				}
				if explicitWS == "" {
					explicitWS = effectiveSessionWorkspace(sessMatched)
				}
				return pid, pname, explicitWS, nil
			}
		}

		if strings.HasPrefix(ref, "project:") {
			return "", "", explicitWS, NewAgentApiError("not_found", fmt.Sprintf("Project '%s' was not found", ref))
		}
		if strings.HasPrefix(ref, "workspace:") {
			if parts := strings.SplitN(strings.TrimPrefix(ref, "workspace:"), "\x00", 2); len(parts) == 2 && explicitWS == "" {
				explicitWS = strings.TrimSpace(parts[1])
			}
			return "", "", explicitWS, nil
		}
		// Plain display project name with no pre-existing catalog row yet: tag session display name directly
		return "", ref, explicitWS, nil
	}

	// No explicit --project given: if explicitWorkspace matches a catalog project on the same machine, attach its project metadata.
	if explicitWS != "" {
		normWS := normalizeProjectWorkspaceKey(explicitWS)
		for _, p := range projects {
			pConn, _ := p["connection_id"].(string)
			pSource, _ := p["source_id"].(string)
			pWS, _ := p["workspace"].(string)
			if store.MachineScope(pConn, pSource) == targetScope && normalizeProjectWorkspaceKey(pWS) == normWS {
				pid, _ := p["project_id"].(string)
				pname, _ := p["project_name"].(string)
				return pid, pname, explicitWS, nil
			}
		}
	}

	return "", "", explicitWS, nil
}
